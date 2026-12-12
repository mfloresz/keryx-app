package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// maxUserMessageBytes caps the client-sent user message blob persisted
// verbatim into the chat record.
const maxUserMessageBytes = 1 << 20 // 1 MiB

// noStepCap is the maxSteps sentinel for agent chats: no step cap
// (the run is bounded by time and quota instead).
const noStepCap = -1

func (s *Server) handleListChats(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chats, err := s.Store.ListChats(userID)
	if err != nil {
		errorResponse(w, "Failed to list chats", http.StatusInternalServerError)
		return
	}
	// Display fallback only: home chats created without a seeded title
	// (topic title pending) list under their agent's name. The stored
	// title stays empty so topic generation still runs.
	agentNames := map[string]string{}
	for i := range chats {
		if chats[i].Kind != store.ChatKindHome || strings.TrimSpace(chats[i].Title) != "" || chats[i].AgentID == "" {
			continue
		}
		name, seen := agentNames[chats[i].AgentID]
		if !seen {
			if ag, aErr := s.Store.GetAgentForStream(chats[i].AgentID, userID); aErr == nil && ag != nil {
				name = ag.Name
			}
			agentNames[chats[i].AgentID] = name
		}
		if name != "" {
			chats[i].Title = name
		}
	}
	jsonResponse(w, chats, http.StatusOK)
}

func (s *Server) handleSaveChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var chat store.ChatRecord
	if err := readJSONBody(r, &chat); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// SaveChat ignores the Messages field (messages live in the
	// chat_messages collection), so remember whether this is a new chat and
	// import the client-sent messages after the row exists.
	isNew := chat.ID == "" || nilChatForOwner(s, chat.ID, userID)

	saved, err := s.Store.SaveChat(&chat, userID)
	if err != nil {
		internalError(w, r, "Failed to save chat", err)
		return
	}

	if isNew && len(chat.Messages) > 0 {
		var msgs []map[string]any
		if err := json.Unmarshal(chat.Messages, &msgs); err == nil && len(msgs) > 0 {
			if err := s.Store.UpsertChatMessages(saved.ID, msgs); err != nil {
				internalError(w, r, "Failed to save chat messages", err)
				return
			}
		}
	}
	jsonResponse(w, saved, http.StatusOK)
}

// nilChatForOwner reports whether no chat with the given ID exists for the
// owner, i.e. SaveChat will create a new record (PocketBase then assigns its
// own ID, even when the client sent one).
func nilChatForOwner(s *Server, chatID, userID string) bool {
	if chatID == "" {
		return true
	}
	_, err := s.Store.GetChat(chatID, userID)
	return err != nil
}

func (s *Server) handleGetChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, chat, http.StatusOK)
}

// publicChatResponse is the read-only shape served to anonymous visitors:
// the owner identity, votes and the private summary are never exposed.
type publicChatResponse struct {
	ID        string          `json:"id"`
	Title     string          `json:"title"`
	Messages  json.RawMessage `json:"messages"`
	CreatedAt string          `json:"createdAt"`
}

func (s *Server) handleGetPublicChat(w http.ResponseWriter, r *http.Request) {
	chatID := r.PathValue("id")
	chat, err := s.Store.GetPublicChat(chatID)
	if err != nil {
		errorResponse(w, "Public chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, publicChatResponse{
		ID:        chat.ID,
		Title:     chat.Title,
		Messages:  chat.Messages,
		CreatedAt: chat.CreatedAt,
	}, http.StatusOK)
}

func (s *Server) handleSearchChatMessages(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	q := r.URL.Query().Get("q")
	results, err := s.Store.SearchChatMessages(userID, q, 30)
	if err != nil {
		internalError(w, r, "Search failed", err)
		return
	}
	jsonResponse(w, results, http.StatusOK)
}

func (s *Server) handleDeleteChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	if err := s.Store.DeleteChat(chatID, userID); err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

func (s *Server) handleDeleteAllChats(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	if err := s.Store.DeleteAllChats(userID); err != nil {
		errorResponse(w, "Failed to delete chats", http.StatusInternalServerError)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

func (s *Server) handleUpdateChatTitle(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		Title string `json:"title"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	chat, err := s.Store.UpdateChatTitle(chatID, userID, req.Title)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, chat, http.StatusOK)
}

// handleRegenerateChatTitle re-runs AI title generation for a chat on
// demand, overwriting whatever title it currently has (including a manual
// rename). Unlike the automatic generation after a stream — which only
// fills an empty title — this is an explicit user action, so the result is
// persisted unconditionally, unless the title changed while the provider
// call was in flight (e.g. a concurrent rename), in which case the newer
// title wins. The call is synchronous: the response carries the updated
// chat so the client can refresh its list without polling.
func (s *Server) handleRegenerateChatTitle(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		Language string `json:"language"`
	}
	if r.ContentLength != 0 {
		if err := readJSONBody(r, &req); err != nil {
			errorResponse(w, "Invalid request body", http.StatusBadRequest)
			return
		}
	}

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	messages, err := s.Store.ChatMessages(chatID)
	if err != nil {
		internalError(w, r, "Failed to load chat messages", err)
		return
	}
	titleMsg := firstUserMessageText(messages)
	if titleMsg == "" {
		errorResponse(w, "Chat has no user messages to generate a title from", http.StatusBadRequest)
		return
	}

	// Same provider the automatic generation would use: the admin's
	// dedicated title model when configured, otherwise the model this
	// chat runs on. The chat record persists preset/agent but not the raw
	// model, so the fallback resolves through those (see
	// chatModelIDForTitle).
	primary := s.titleTargetFor(chatID, nil)
	if primary.provider == nil {
		if modelID := s.chatModelIDForTitle(chat, userID); modelID != "" {
			if p, _, pErr := s.getProviderForModel(modelID, ai.SessionForChat(chatID)); pErr == nil {
				primary = titleGenerationTarget{provider: p, modelID: modelID}
				if info, upstream, err := ai.ResolveModel(modelID); err == nil {
					primary.modelKey = info.ID + "/" + upstream
				}
			}
		}
	}
	targets := s.titleTargetsFor(chatID, primary)
	if len(targets) == 0 {
		errorResponse(w, "Title generation model unavailable", http.StatusBadGateway)
		return
	}

	titlePrompt, lang := s.titlePromptFor(req.Language)
	title, err := generateTitleWithFallback(r.Context(), targets, titlePrompt, ai.TitleUserMessage(ai.ChatMessage{Role: "user", Content: titleMsg}, ai.TextAttachmentBudget), lang, titleAttemptTimeout, titleTotalBudget)
	if err != nil || strings.TrimSpace(title) == "" {
		if err != nil {
			slog.Warn("failed to regenerate title", "chat", chatID, "err", err)
		}
		errorResponse(w, "Failed to generate title", http.StatusBadGateway)
		return
	}
	title = strings.TrimSpace(title)

	unlock := s.lockChat(chatID)
	defer unlock()
	current, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	if current.Title != chat.Title {
		// Retitled while the provider call ran: the newer title wins over
		// the stale regeneration.
		jsonResponse(w, current, http.StatusOK)
		return
	}
	updated, err := s.Store.UpdateChatTitle(chatID, userID, title)
	if err != nil {
		internalError(w, r, "Failed to save regenerated title", err)
		return
	}
	jsonResponse(w, updated, http.StatusOK)
}

func (s *Server) handleUpdateChatVisibility(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		Visibility string `json:"visibility"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Visibility != store.VisibilityPublic && req.Visibility != store.VisibilityPrivate {
		errorResponse(w, "Invalid visibility value", http.StatusBadRequest)
		return
	}

	chat, err := s.Store.UpdateChatVisibility(chatID, userID, req.Visibility)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, chat, http.StatusOK)
}

func (s *Server) handleDeleteMessages(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		MessageID string `json:"messageId"`
		Type      string `json:"type"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	// Messages live in the chat_messages collection; the branch snapshot
	// logic below operates on the loaded array.
	messages, err := s.Store.ChatMessages(chatID)
	if err != nil {
		errorResponse(w, "Failed to load messages", http.StatusInternalServerError)
		return
	}

	targetIndex := -1
	for i, msg := range messages {
		id, _ := msg["id"].(string)
		if id == req.MessageID {
			targetIndex = i
			break
		}
	}
	if targetIndex == -1 {
		errorResponse(w, "Message not found", http.StatusNotFound)
		return
	}

	targetRole, _ := messages[targetIndex]["role"].(string)
	if req.Type == "edit" && targetRole != "user" {
		errorResponse(w, "Can only edit user messages", http.StatusBadRequest)
		return
	}
	if req.Type == "regenerate" && targetRole != "assistant" {
		errorResponse(w, "Can only regenerate assistant messages", http.StatusBadRequest)
		return
	}

	if req.Type == "regenerate" {
		// Non-destructive regenerate: preserve previous response (and tail)
		// as a branch snapshot instead of discarding it. Corrupt legacy
		// branch entries are dropped rather than blocking the regenerate.
		branches := decodeBranchesLenient(chat.Branches)

		// Sync current snapshots to latest messages before branching
		if err := syncBranchSnapshots(messages, branches); err != nil {
			internalError(w, r, "Failed to sync chat branches", err)
			return
		}

		if targetIndex == 0 {
			errorResponse(w, "Cannot regenerate first message", http.StatusBadRequest)
			return
		}
		rootMsg := messages[targetIndex-1]
		rootID, _ := rootMsg["id"].(string)
		if rootID == "" {
			errorResponse(w, "Invalid branch root", http.StatusInternalServerError)
			return
		}

		// Ensure branch state for this regeneration point.
		branchState, hasBranch := branches[rootID]
		if !hasBranch {
			// Create branch state with "Original" snapshot containing previous tail
			originalID := generateID()
			oldTail, err := rawMessages(messages[targetIndex:])
			if err != nil {
				internalError(w, r, "Failed to snapshot chat messages", err)
				return
			}
			branchState = BranchState{
				RootMessageID:     rootID,
				IncludeRoot:       false,
				CurrentSnapshotID: originalID,
				Snapshots: []BranchSnapshot{
					{
						ID:        originalID,
						Label:     "Original",
						CreatedAt: time.Now().UTC().Format(time.RFC3339),
						Messages:  oldTail,
					},
				},
			}
		}

		// Create new empty snapshot for the regeneration variant
		newID := generateID()
		nextNum := len(branchState.Snapshots) + 1
		branchState.Snapshots = append(branchState.Snapshots, BranchSnapshot{
			ID:        newID,
			Label:     fmt.Sprintf("Regeneration %d", nextNum),
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
			Messages:  []json.RawMessage{},
		})
		branchState.CurrentSnapshotID = newID
		branches[rootID] = branchState

		// Truncate messages to before the assistant message being regenerated:
		// the message itself and everything after it is deleted (inclusive).
		messages = messages[:targetIndex]
		encoded, err := encodeBranches(branches)
		if err != nil {
			internalError(w, r, "Failed to encode chat branches", err)
			return
		}
		chat.Branches = encoded
		if err := s.Store.DeleteChatMessagesAfter(chatID, req.MessageID, true); err != nil {
			errorResponse(w, "Failed to delete messages", http.StatusInternalServerError)
			return
		}
	} else {
		targetID, _ := messages[targetIndex]["id"].(string)
		messages = messages[:targetIndex+1]
		// Keep branches in sync after truncation for edit flow
		if len(chat.Branches) > 0 {
			branches := decodeBranchesLenient(chat.Branches)
			if err := syncBranchSnapshots(messages, branches); err != nil {
				internalError(w, r, "Failed to sync chat branches", err)
				return
			}
			encoded, err := encodeBranches(branches)
			if err != nil {
				internalError(w, r, "Failed to encode chat branches", err)
				return
			}
			chat.Branches = encoded
		}
		// Delete everything strictly after the kept target message.
		if err := s.Store.DeleteChatMessagesAfter(chatID, targetID, false); err != nil {
			errorResponse(w, "Failed to delete messages", http.StatusInternalServerError)
			return
		}
	}

	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		errorResponse(w, "Failed to save chat", http.StatusInternalServerError)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

func (s *Server) handleSwitchBranch(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		RootMessageID string `json:"rootMessageId"`
		SnapshotID    string `json:"snapshotId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	// Corrupt entries are dropped: switching to a healthy branch still
	// works, and switching to the corrupt one reports "not found".
	branches := decodeBranchesLenient(chat.Branches)

	var messages []map[string]any
	json.Unmarshal(chat.Messages, &messages)

	// Sync current snapshot before switching, so the tail being left behind is preserved
	if err := syncBranchSnapshots(messages, branches); err != nil {
		internalError(w, r, "Failed to sync chat branches", err)
		return
	}

	branchState, ok := branches[req.RootMessageID]
	if !ok {
		errorResponse(w, "Branch not found", http.StatusNotFound)
		return
	}

	var snapshot *BranchSnapshot
	for i := range branchState.Snapshots {
		if branchState.Snapshots[i].ID == req.SnapshotID {
			snapshot = &branchState.Snapshots[i]
			break
		}
	}
	if snapshot == nil {
		errorResponse(w, "Snapshot not found", http.StatusNotFound)
		return
	}

	snapshotMessages, err := messageMaps(snapshot.Messages)
	if err != nil {
		internalError(w, r, "Failed to decode branch snapshot messages", err)
		return
	}

	rootIndex := -1
	for i, msg := range messages {
		id, _ := msg["id"].(string)
		if id == req.RootMessageID {
			rootIndex = i
			break
		}
	}
	if rootIndex == -1 {
		errorResponse(w, "Branch root not found", http.StatusNotFound)
		return
	}

	includeRoot := branchState.IncludeRoot
	startIndex := rootIndex
	if !includeRoot {
		startIndex = rootIndex + 1
	}

	newMessages := messages[:startIndex]
	newMessages = append(newMessages, snapshotMessages...)
	branchState.CurrentSnapshotID = req.SnapshotID
	branches[req.RootMessageID] = branchState
	encoded, err := encodeBranches(branches)
	if err != nil {
		internalError(w, r, "Failed to encode chat branches", err)
		return
	}
	chat.Branches = encoded

	// Messages live in the chat_messages collection: replace them wholesale,
	// then persist the branch bookkeeping on the chat row.
	if err := s.Store.ReplaceChatMessages(chatID, newMessages); err != nil {
		errorResponse(w, "Failed to switch branch", http.StatusInternalServerError)
		return
	}
	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		errorResponse(w, "Failed to save chat", http.StatusInternalServerError)
		return
	}

	// Re-fetch so the response carries the messages as now stored.
	if updated, err := s.Store.GetChat(chatID, userID); err == nil {
		chat = updated
	}
	jsonResponse(w, chat, http.StatusOK)
}

// restorePreviousBranchAfterEmptyRegeneration reactivates the previous
// snapshot when the selected regeneration produced no content. Regeneration
// removes the old answer from the live transcript before calling the model;
// without this rollback, a reload would show only the user message while the
// previous answer remained hidden in its branch snapshot.
func (s *Server) restorePreviousBranchAfterEmptyRegeneration(chatID, userID string) {
	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		return
	}
	var messages []map[string]any
	if err := json.Unmarshal(chat.Messages, &messages); err != nil || len(messages) == 0 {
		return
	}
	branches, err := decodeBranches(chat.Branches)
	if err != nil {
		slog.Error("decode chat branches for regeneration rollback", "err", err, "chat", chatID)
		return
	}

	// A regenerated assistant answer is rooted at the last live message after
	// the server truncates the transcript. Match that root so unrelated branch
	// histories in the same chat are left untouched.
	rootID, _ := messages[len(messages)-1]["id"].(string)
	if rootID == "" {
		return
	}
	state, ok := branches[rootID]
	if !ok {
		return
	}
	currentID := state.CurrentSnapshotID
	currentIndex := -1
	for i := range state.Snapshots {
		if state.Snapshots[i].ID == currentID {
			currentIndex = i
			break
		}
	}
	if currentIndex <= 0 {
		return
	}
	if len(state.Snapshots[currentIndex].Messages) != 0 {
		return
	}
	previous := state.Snapshots[currentIndex-1]
	if previous.ID == "" {
		return
	}
	previousMessages, err := messageMaps(previous.Messages)
	if err != nil {
		slog.Error("decode previous branch snapshot messages for regeneration rollback", "err", err, "chat", chatID)
		return
	}

	rootIndex := len(messages) - 1
	startIndex := rootIndex + 1
	if state.IncludeRoot {
		startIndex = rootIndex
	}
	restored := append([]map[string]any(nil), messages[:startIndex]...)
	restored = append(restored, previousMessages...)

	state.CurrentSnapshotID = previous.ID
	state.Snapshots = append(state.Snapshots[:currentIndex], state.Snapshots[currentIndex+1:]...)
	branches[rootID] = state
	chat.Branches, err = encodeBranches(branches)
	if err != nil {
		slog.Error("encode chat branches for regeneration rollback", "err", err, "chat", chatID)
		return
	}
	if err := s.Store.ReplaceChatMessages(chatID, restored); err != nil {
		return
	}
	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		slog.Error("failed to restore previous chat branch after empty regeneration", "err", err, "chat", chatID)
	}
}

func (s *Server) handleGetVotes(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	var votes []any
	if chat.Votes != nil {
		json.Unmarshal(chat.Votes, &votes)
	}
	if votes == nil {
		votes = make([]any, 0)
	}
	jsonResponse(w, votes, http.StatusOK)
}

func (s *Server) handleSaveVote(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		MessageID string `json:"messageId"`
		IsUpvoted *bool  `json:"isUpvoted"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	messages, err := s.Store.ChatMessages(chatID)
	if err != nil {
		errorResponse(w, "Failed to load messages", http.StatusInternalServerError)
		return
	}

	found := false
	for _, msg := range messages {
		id, _ := msg["id"].(string)
		if id == req.MessageID {
			role, _ := msg["role"].(string)
			if role != "assistant" {
				errorResponse(w, "Can only vote on assistant messages", http.StatusBadRequest)
				return
			}
			found = true
			break
		}
	}
	if !found {
		errorResponse(w, "Message not found", http.StatusNotFound)
		return
	}

	var votes []map[string]any
	json.Unmarshal(chat.Votes, &votes)
	if votes == nil {
		votes = make([]map[string]any, 0)
	}

	if req.IsUpvoted == nil {
		var newVotes []map[string]any
		for _, v := range votes {
			if v["messageId"] != req.MessageID {
				newVotes = append(newVotes, v)
			}
		}
		votes = newVotes
	} else {
		existing := false
		for i, v := range votes {
			if v["messageId"] == req.MessageID {
				votes[i]["isUpvoted"] = *req.IsUpvoted
				existing = true
				break
			}
		}
		if !existing {
			votes = append(votes, map[string]any{
				"chatId":    chatID,
				"messageId": req.MessageID,
				"isUpvoted": *req.IsUpvoted,
			})
		}
	}

	votesJSON, merr := json.Marshal(votes)
	if merr != nil {
		internalError(w, r, "Failed to save vote", merr)
		return
	}
	chat.Votes = votesJSON
	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		errorResponse(w, "Failed to save vote", http.StatusInternalServerError)
		return
	}
	jsonResponse(w, map[string]any{
		"chatId":    chatID,
		"messageId": req.MessageID,
		"isUpvoted": req.IsUpvoted,
	}, http.StatusOK)
}

func (s *Server) handleListFavorites(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	favorites, err := s.Store.ListFavorites(userID)
	if err != nil {
		errorResponse(w, "Failed to list favorites", http.StatusInternalServerError)
		return
	}
	jsonResponse(w, favorites, http.StatusOK)
}

// handleChatStream handles streaming chat completions via SSE.
// chatStreamRequest is the POST /api/chats/{id}/stream body.
type chatStreamRequest struct {
	Model        string           `json:"model"`
	Preset       string           `json:"preset"`
	Messages     []ai.ChatMessage `json:"messages"`
	WebSearch    bool             `json:"webSearch"`
	SearchEngine string           `json:"searchEngine"`
	Language     string           `json:"language"`
	Username     string           `json:"username"`
	Datetime     string           `json:"datetime"`
	Timezone     string           `json:"timezone"`
	// UserMessage is the full client-side UI message object for the new
	// user message (id, role, createdAt, parts). The backend persists it
	// verbatim before streaming so it survives failed/aborted streams.
	UserMessage json.RawMessage `json:"userMessage"`
	// AgentID selects an Agent whose system prompt fully overrides the
	// base prompt. Empty = use base.
	AgentID string `json:"agentId"`
	// ProjectID attaches a project workspace: file tools become
	// available and a workspace section is appended to the prompt.
	// Empty = plain chat (no workspace tools).
	ProjectID string `json:"projectId"`
	// PinnedSkills requests up to maxPinnedSkills skills whose full
	// instructions are preloaded into this run's prompt.
	PinnedSkills []string `json:"pinnedSkills"`
	// PinnedPlugins lists the MCP server ids the user selected in the
	// composer for this run. MCP tools are opt-in: absent/empty means
	// no plugin tools are offered to the model at all (saving tokens);
	// unknown ids are ignored by the tool-set filter.
	PinnedPlugins []string `json:"pinnedPlugins"`
	// ApprovalMode is the composer's per-message permission choice
	// ("ask" | "full"); empty/invalid keeps the agent's configured
	// mode. It can tighten but never loosen beyond that mode (see
	// effectiveApprovalMode).
	ApprovalMode string `json:"approvalMode"`
}

func (s *Server) handleChatStream(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	req, ok := s.parseChatStreamRequest(w, r, userID)
	if !ok {
		return
	}

	ag, effectiveModelID := s.resolveStreamAgent(userID, chatID, req)

	// Keep the full (pre-trim) conversation for the background summarizer,
	// then apply the model's context budget: keep the newest messages that
	// fit the model's window (~4 chars/token), so long conversations stay
	// under the provider's prompt limit instead of failing outright.
	fullMessages := req.Messages
	req.Messages = ai.FitMessagesToBudget(req.Messages, contextBudgetFor(effectiveModelID))

	if err := s.Store.AssertModelAllowed(userID, effectiveModelID); err != nil {
		errorResponse(w, "Model not allowed", http.StatusForbidden)
		return
	}

	if s.dailyQuotaExceeded(userID) {
		errorResponse(w, "Daily token quota exceeded", http.StatusTooManyRequests)
		return
	}

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	// Resolve the project workspace. An invalid project degrades gracefully
	// to a plain chat (same policy as missing agents) so an old selection
	// never breaks the stream.
	var project *store.Project
	if req.ProjectID != "" {
		if p, pErr := s.Store.GetProjectForOwner(req.ProjectID, userID); pErr == nil {
			project = p
		} else {
			slog.Warn("project not found, streaming without workspace", "project_id", req.ProjectID, "chat", chatID, "user", userID)
			// Don't persist an invalid selection.
			req.ProjectID = ""
		}
	}

	// Resolve the Brave API key for web search. The feature only activates when
	// the admin both configured a key and enabled it; otherwise we silently
	// degrade to a normal chat (the tool and its prompt section are skipped).
	webSearchActive := false
	var braveAPIKey string
	if req.WebSearch {
		wc, err := s.Store.GetWebSearchConfig()
		if err == nil && wc != nil && wc.Enabled && wc.APIKey != "" {
			braveAPIKey = wc.APIKey
			webSearchActive = true
		} else {
			slog.Warn("Web search requested but not active (disabled or missing API key)", "chat", chatID, "user", userID)
		}
	}

	// Skills stay per-message (stamped on the user message); plugins
	// resolve per chat: an explicit list in the request (even empty)
	// wins, an absent field falls back to the chat's persisted
	// selection, so a pinned MCP stays usable across messages of the
	// same chat until the user removes it in the composer.
	pinnedSkills := req.PinnedSkills
	pinnedPlugins := req.PinnedPlugins
	if pinnedPlugins == nil {
		pinnedPlugins = chat.PinnedPlugins
	}
	if pinnedPlugins == nil {
		pinnedPlugins = []string{}
	}

	// Persist the new user message and the web-search flag BEFORE streaming,
	// so the user's input is durable even if the stream fails or the client
	// disconnects mid-response. Upsert by message id keeps edit/regenerate
	// flows from duplicating the message. Preset and agent selection travel
	// with every stream so closing/reopening a chat restores them.
	userMessageID := s.persistUserMessage(chatID, userID, req.UserMessage, req.WebSearch, req.Preset, req.AgentID, req.ProjectID, pinnedSkills, req.ApprovalMode, pinnedPlugins)
	assistantMessageID := generateID()

	// The OpenCode session groups a chat's requests for prompt-cache
	// optimization. Stable per chat (including retries); a fork gets a fresh
	// session via its new chat ID. Restarts must create a new chat.
	provider, resolvedModel, err := s.getProviderForModel(effectiveModelID, ai.SessionForChat(chatID))
	if err != nil {
		// getProviderForModel errors are operator-facing configuration
		// issues (e.g. missing API key): the generic message reaches the
		// client, the detail stays in the server log.
		internalError(w, r, "Failed to get provider", err)
		return
	}

	parts := s.buildStreamSystemPrompt(streamPromptInput{
		userID:          userID,
		chat:            chat,
		ag:              ag,
		project:         project,
		pinnedSkills:    pinnedSkills,
		webSearchActive: webSearchActive,
		req:             req,
	})
	systemPrompt := parts.systemPrompt

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	flusher, ok := w.(http.Flusher)
	if !ok {
		errorResponse(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	var agentTools []string
	if ag != nil {
		agentTools = ag.Tools
	}
	var projectExec ai.ToolExecFunc
	if project != nil {
		projectExec = projectToolExec(s, project.ID, userID)
	}

	// The run's parameters: the tool set and dispatcher are finalized inside
	// startChatRun, where the activeStream exists (citations, artifacts and
	// the approval hook broadcast through it).
	// Approval precedence in interactive chats: the composer's current
	// choice, then the chat's persisted choice, then the agent's mode.
	// The per-chat choice is the owner's explicit permission for this
	// conversation, so "full" works in agent chats too.
	agentApprovalMode := ""
	if ag != nil {
		agentApprovalMode = ag.ApprovalMode
	}
	chatMode := effectiveApprovalMode(req.ApprovalMode, chat.ApprovalMode, agentApprovalMode)
	// MCP tools are opt-in per chat: only the servers pinned in the
	// composer (request or persisted selection) are offered (none
	// pinned = no MCP tools for the model, no token cost).
	mcpDefs, mcpRefs := s.mcpToolSet(r.Context(), userID, chatMode != "auto", agentMCPScope(ag, pinnedPlugins))
	if len(mcpDefs) > 0 {
		systemPrompt += buildMCPSystemPrompt()
		systemPrompt += s.mcpServerInstructionsSection(userID, mcpRefs)
	}
	extraUsage := &ai.Usage{}
	params := chatRunParams{
		chatID:              chatID,
		userID:              userID,
		model:               resolvedModel,
		messages:            req.Messages,
		fullMessages:        fullMessages,
		contextBudget:       contextBudgetFor(effectiveModelID),
		contextWindowTokens: contextWindowTokensFor(effectiveModelID),
		compactionThreshold: s.compactionThreshold(),
		systemPrompt:        systemPrompt,
		tools: chatToolSet(chatToolOptions{
			webSearchActive: webSearchActive,
			fetchURL:        parts.fetchActive,
			delegate:        parts.delegateActive,
			delegateForced:  parts.isGroupChat,
			searchKnowledge: knowledgeOverflowsPrompt(parts.agentKnowledge),
			remember:        true,
			project:         project != nil,
			loadSkill:       len(parts.skills) > 0,
			createBot:       ag != nil && ag.IsPrincipal,
			triggers:        parts.triggersActive,
			infoTools:       true,
			waits:           parts.triggersActive,
			threadTools:     parts.triggersActive,
			chiefTools:      parts.chiefActive,
			inboxTools:      parts.triggersActive,
			agentTools:      agentTools,
			mcpDefs:         mcpDefs,
		}),
		knowledgeFiles: parts.agentKnowledge,
		steerDrain: func() []string {
			return s.drainSteer(chatID)
		},
		projectExec:        projectExec,
		webSearchActive:    webSearchActive,
		braveAPIKey:        braveAPIKey,
		provider:           provider,
		providerID:         providerIDForModel(effectiveModelID),
		userMessageID:      userMessageID,
		assistantMessageID: assistantMessageID,
		titleChat:          chat,
		language:           req.Language,
		mcpRefs:            mcpRefs,
		extraUsage:         extraUsage,
		approvalMode:       chatMode,
		originChannel:      "web",
		turnKind:           "user",
		approvalHook: func(active *activeStream) ai.ToolApprovalFunc {
			return s.toolApprovalHook(chatID, active, mcpRefs)
		},
	}
	if ag != nil {
		params.agentID = ag.ID
	}
	params.projectID = chat.ProjectID
	if chatMode != "ask" {
		params.approvalHook = nil
	}
	if ag != nil {
		params.temperature = ag.Temperature
		params.maxSteps = ag.MaxSteps
		if params.maxSteps <= 0 {
			params.maxSteps = noStepCap
		}
		params.timeout = 30 * time.Minute
	}

	// Register the stream so clients that navigate away or reload can
	// reconnect to it via GET /api/chats/{id}/stream. The run goroutine
	// removes the entry on every exit path. This request becomes an SSE
	// observer: it subscribes (via onActive) BEFORE the run goroutine starts
	// so no event can slip between registration and subscription.
	var events chan streamEvent
	active := s.startChatRun(params, func(a *activeStream) {
		events, _ = a.subscribe()
	})
	defer active.unsubscribe(events)

	// Forward the run's events to this request's observer until the run
	// finishes or the client disconnects. All client-facing emission goes
	// through the activeStream; nothing writes to w directly.
	followStream(w, flusher, r, active, events)
}

// parseChatStreamRequest reads and validates the stream request body:
// pinned-skill count, preset resolution, required model/messages and
// attachment resolution. It writes the error response itself on failure.
func (s *Server) parseChatStreamRequest(w http.ResponseWriter, r *http.Request, userID string) (chatStreamRequest, bool) {
	var req chatStreamRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return req, false
	}

	if len(req.PinnedSkills) > maxPinnedSkills {
		errorResponse(w, fmt.Sprintf("Too many pinned skills (max %d)", maxPinnedSkills), http.StatusBadRequest)
		return req, false
	}

	// Resolve preset to model ID if provided.
	if req.Preset != "" {
		preset, err := s.Store.GetModelPreset(req.Preset)
		if err != nil {
			errorResponse(w, "Invalid preset", http.StatusBadRequest)
			return req, false
		}
		req.Model = preset.ModelID
	}

	if req.Model == "" {
		errorResponse(w, "Missing model", http.StatusBadRequest)
		return req, false
	}

	if len(req.Messages) == 0 {
		errorResponse(w, "Missing messages", http.StatusBadRequest)
		return req, false
	}
	var filtered []ai.ChatMessage
	for _, m := range req.Messages {
		if m.Role != "user" && m.Role != "assistant" {
			errorResponse(w, fmt.Sprintf("Invalid message role: %q", m.Role), http.StatusBadRequest)
			return req, false
		}
		if strings.TrimSpace(m.Content) == "" && len(m.Attachments) == 0 && len(m.ToolCalls) == 0 {
			continue
		}
		resolved, err := s.resolveAttachments(userID, m)
		if err != nil {
			errorResponse(w, "Failed to load attachments", http.StatusBadRequest)
			return req, false
		}
		filtered = append(filtered, resolved)
	}
	if len(filtered) == 0 || filtered[len(filtered)-1].Role != "user" {
		errorResponse(w, "Last message must be a non-empty user message", http.StatusBadRequest)
		return req, false
	}
	req.Messages = filtered
	return req, true
}

// resolveStreamAgent resolves the request's agent (if any) and the
// effective model ID: the agent's pinned model replaces the chat model
// so allowance, quota, context budget and provider resolution below all
// see the effective model.
func (s *Server) resolveStreamAgent(userID, chatID string, req chatStreamRequest) (*store.Agent, string) {
	// Resolve the agent early: its pinned model (when configured) replaces
	// the chat model for this run, so allowance, quota, context budget and
	// provider resolution below all see the effective model.
	var ag *store.Agent
	if req.AgentID != "" {
		if resolved, agErr := s.Store.GetAgentForStream(req.AgentID, userID); agErr == nil {
			ag = resolved
			slog.Debug("stream agent", "agent_id", ag.ID, "source", string(ag.Source), "chat", chatID)
		} else {
			slog.Warn("agent not found, fallback to base", "agent_id", req.AgentID, "chat", chatID)
		}
	}
	effectiveModelID := req.Model
	if ag != nil && ag.ModelID != "" {
		if pub, ok := s.resolveAgentPublicModelID(ag.ModelID); ok {
			effectiveModelID = pub
		} else {
			slog.Warn("agent model_id unresolved, using chat model", "agent_id", ag.ID, "model_id", ag.ModelID, "chat", chatID)
		}
	}

	return ag, effectiveModelID
}

// streamPromptInput carries everything buildStreamSystemPrompt needs.
type streamPromptInput struct {
	userID          string
	chat            *store.ChatRecord
	ag              *store.Agent
	project         *store.Project
	pinnedSkills    []string
	webSearchActive bool
	req             chatStreamRequest
}

// streamPromptParts is the assembled system prompt plus the run flags
// and catalogs derived while building it.
type streamPromptParts struct {
	systemPrompt   string
	agentKnowledge []knowledgeFile
	allowedSkills  []store.Skill
	skills         []store.Skill
	fetchActive    bool
	delegateActive bool
	triggersActive bool
	chiefActive    bool
	isGroupChat    bool
}

// buildStreamSystemPrompt assembles the full system prompt for a chat
// run: agent/base prompt, bound+pinned skills, knowledge, memory,
// workspace, skills catalog, group/delegation/trigger/chief sections
// and the dynamic user context.
func (s *Server) buildStreamSystemPrompt(in streamPromptInput) streamPromptParts {
	ag := in.ag
	chat := in.chat
	project := in.project
	pinnedSkills := in.pinnedSkills
	webSearchActive := in.webSearchActive
	req := in.req
	userID := in.userID
	// System prompt resolution: agent > base. No client-supplied system
	// prompt is accepted: letting callers inject one would bypass the
	// admin-configured base prompt.
	var systemPrompt string
	if ag != nil {
		systemPrompt = ag.SystemPrompt
	} else {
		systemPrompt = s.Store.GetEffectiveBasePrompt(s.Cfg.BaseSystemPrompt).Prompt
	}
	// Agent bundle: bound skills (instructions preloaded) and knowledge files
	// are appended right after the agent's own prompt; unresolvable names are
	// skipped. allowedSkills is the agent's hard allowlist for this run
	// (private skills + assigned panel skills); it gates preload, pinned
	// skills, discovery and load_skill below.
	var agentKnowledge []knowledgeFile
	var allowedSkills []store.Skill
	if ag != nil {
		allowedSkills = s.agentAllowedSkills(userID, ag)
		systemPrompt += renderSkillSections(allowedSkills, skillHeaderBound)
		agentKnowledge = s.loadAgentKnowledge(ag.Knowledge, userID)
		systemPrompt += buildKnowledgeSection(capKnowledgeFiles(agentKnowledge, knowledgeBudgetChars))
	}
	// Durable user memory rides along in every chat of this user.
	{
		scopeID := ""
		if ag != nil {
			scopeID = ag.ID
		}
		systemPrompt += s.Store.UserMemoryPromptSection(userID, scopeID)
	}
	if ag != nil {
		systemPrompt += s.agentLogPromptSection(userID, ag.ID)
	}
	// Client-pinned skills for this message: preloads. In an agent run they
	// must belong to the agent's allowlist and are not repeated when the
	// skill is already preloaded as bound.
	if len(pinnedSkills) > 0 {
		if ag != nil {
			byName := make(map[string]store.Skill, len(allowedSkills))
			for _, sk := range allowedSkills {
				byName[sk.Name] = sk
			}
			var pinnedResolved []store.Skill
			for _, name := range pinnedSkills {
				if sk, ok := byName[name]; ok {
					pinnedResolved = append(pinnedResolved, sk)
					delete(byName, name)
				}
			}
			systemPrompt += renderSkillSections(pinnedResolved, skillHeaderPinned)
		} else {
			systemPrompt += renderSkillSections(s.resolveAgentSkills(userID, pinnedSkills), skillHeaderPinned)
		}
	}
	fetchActive := webSearchActive || (ag != nil && slices.Contains(ag.Tools, store.AgentToolFetchURL))
	if webSearchActive {
		systemPrompt += s.buildSearchSystemPrompt()
	} else if fetchActive {
		systemPrompt += s.buildFetchSystemPrompt()
	}

	// Conversation summary memory: remind the model of the older part of the
	// conversation that no longer fits the recent window (maintained by
	// maybeSummarizeAsync below).
	if chat.Summary != "" {
		systemPrompt += "\n\n---\n\n### Conversation Summary (earlier messages)\n" + ai.TruncateText(chat.Summary, 20000)
	}

	// Workspace prompt section, active only with a valid project (the tools
	// themselves are assembled in chatToolSet below).
	if project != nil {
		files, err := s.Store.ListProjectFiles(project.ID, userID)
		if err != nil {
			files = nil
		}
		systemPrompt += buildProjectWorkspacePrompt(project, files)
	}

	// Skills (progressive disclosure): names + descriptions go into the
	// prompt, full instructions are loaded on demand via load_skill. A store
	// error degrades to no skills. Agent runs advertise only their
	// allowlist; general chats (no agent) keep the full panel catalog.
	var skills []store.Skill
	if ag != nil {
		skills = allowedSkills
	} else if list, lerr := s.Store.ListEnabledSkillsForUser(userID); lerr == nil {
		skills = list
	}
	if len(skills) > 0 {
		systemPrompt += s.buildSkillsPromptWithResources(skills)
	}

	// Group chats: the master coordinates member bots via delegation.
	isGroupChat := chat.Kind == store.ChatKindGroup && chat.GroupID != ""
	if isGroupChat {
		if group, gErr := s.Store.GetBotGroup(chat.GroupID, userID); gErr == nil {
			systemPrompt += s.buildGroupPromptSection(group, userID)
		}
	}
	// Delegation: list the agents this run may delegate subtasks to.
	delegateActive := (ag != nil && agentToolAllowed(store.AgentToolDelegate, ag.Tools)) || isGroupChat
	if delegateActive {
		systemPrompt += s.buildDelegationPrompt(userID)
	}
	// Automations: agent runs may create/manage their own routines from
	// chat (general chats have no agent to schedule as).
	triggersActive := ag != nil
	if triggersActive {
		systemPrompt += buildTriggerPromptSection()
		systemPrompt += buildThreadPromptSection()
		if tgCfg, tgErr := s.Store.GetTelegramConfigForUser(userID); tgErr == nil {
			systemPrompt += buildTelegramPromptSection(tgCfg)
		}
	}
	chiefActive := ag != nil && ag.IsPrincipal
	if chiefActive {
		systemPrompt += buildChiefPromptSection()
	}

	// Inject the dynamic user context (preferred name, current datetime,
	// response language) into the system prompt. Values come from the chat
	// request; the backend falls back to the stored profile / server time
	// when the client sends none.
	systemPrompt = s.applyUserContext(systemPrompt, req.Username, req.Datetime, req.Language, req.Timezone, userID)
	return streamPromptParts{
		systemPrompt:   systemPrompt,
		agentKnowledge: agentKnowledge,
		allowedSkills:  allowedSkills,
		skills:         skills,
		fetchActive:    fetchActive,
		delegateActive: delegateActive,
		triggersActive: triggersActive,
		chiefActive:    chiefActive,
		isGroupChat:    isGroupChat,
	}
}

// isModelUnavailable reports whether err is an upstream capacity error (the
// provider has no instance ready for the requested model). These are common
// and transient, and deserve a clearer message than a generic provider error.
func isModelUnavailable(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "status code: 503") ||
		strings.Contains(msg, "Service Unavailable") ||
		strings.Contains(msg, "No instances available")
}

// streamErrorMessage maps a generation error to a user-facing message. The ai
// sentinel errors get specific copy; anything else stays generic so provider
// internals never leak to the client.
func streamErrorMessage(err error) string {
	switch {
	case errors.Is(err, ai.ErrOutputLimit):
		return "The response hit the model's output limit before completing. Try again or switch to a model with a higher output budget."
	case errors.Is(err, ai.ErrContentFilter):
		return "The response was blocked by the provider's content filter."
	case errors.Is(err, ai.ErrEmptyResponse):
		return "The model finished its reasoning without producing an answer. Please try again."
	case errors.Is(err, ai.ErrIdleTimeout):
		return "The model stopped sending data before finishing. Please try again."
	case errors.Is(err, ai.ErrTruncated):
		return "The response ended unexpectedly. Please try again."
	case isModelUnavailable(err):
		return "The model is unavailable right now. Please try again or choose a different model."
	default:
		return "The model provider returned an error. Please try again."
	}
}

// streamErrorCode maps a generation error to a stable code the UI can
// translate. The code travels both in the SSE error event and in the
// persisted assistant message, so the user sees the same explanation live
// and after a reload.
func streamErrorCode(err error) string {
	switch {
	case errors.Is(err, ai.ErrOutputLimit):
		return "output_limit"
	case errors.Is(err, ai.ErrContentFilter):
		return "content_filter"
	case errors.Is(err, ai.ErrEmptyResponse):
		return "empty_response"
	case errors.Is(err, ai.ErrIdleTimeout):
		return "timeout"
	case errors.Is(err, ai.ErrTruncated):
		return "truncated"
	}
	if isModelUnavailable(err) {
		return "unavailable"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "status code: 429"), strings.Contains(msg, "rate limit"):
		return "rate_limit"
	case strings.Contains(msg, "status code: 401"), strings.Contains(msg, "status code: 403"), strings.Contains(msg, "Unauthorized"):
		return "auth"
	case strings.Contains(msg, "status code: 5"):
		return "server"
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	default:
		return "provider"
	}
}

// contextBudgetFor returns the character budget for a model's context window
// (~4 chars per token), falling back to the package default when the catalog
// lists no limit for the model. The budget reserves room for the response:
// the model's MaxOutput when known, otherwise a tenth of the window, so a
// prompt fitted to the budget never leaves zero tokens to answer with.
func contextBudgetFor(modelID string) int {
	if mi, ok := lookupModelInfo(modelID); ok && mi.MaxContext > 0 {
		reserve := mi.MaxOutput
		if reserve <= 0 || reserve >= mi.MaxContext {
			reserve = mi.MaxContext / 10
		}
		return (mi.MaxContext - reserve) * 4
	}
	return ai.DefaultContextBudgetChars * 9 / 10
}

// contextWindowTokensFor returns the model's full context window in
// tokens (no output reserve deducted), for usage display. Falls back to
// the package default when the catalog lists no limit.
func contextWindowTokensFor(modelID string) int {
	if mi, ok := lookupModelInfo(modelID); ok && mi.MaxContext > 0 {
		return mi.MaxContext
	}
	return ai.DefaultContextBudgetChars / 4
}

// lookupModelInfo finds a model's catalog entry, first within its
// resolved provider, then across the whole catalog (model IDs are
// globally unique).
func lookupModelInfo(modelID string) (ai.ModelInfo, bool) {
	if info, _, err := ai.ResolveModel(modelID); err == nil {
		for _, mi := range info.Models {
			if mi.ID == modelID {
				return mi, true
			}
		}
	}
	for _, mi := range ai.ModelCatalog() {
		if mi.ID == modelID {
			return mi, true
		}
	}
	return ai.ModelInfo{}, false
}

// Title generation attempts: each model gets titleAttemptTimeout, and the
// whole fallback chain is capped at titleTotalBudget.
const (
	titleAttemptTimeout = 20 * time.Second
	titleTotalBudget    = 60 * time.Second
)

// titlePresetFallbackIDs is the fixed preset order tried after the primary
// title model and the admin-configured fallback model.
var titlePresetFallbackIDs = []string{"fast", "reflect", "extended_context"}

// titleGenerationTarget is one resolved candidate for a title request: a
// provider plus the catalog id it came from (empty when the chat's own
// provider is reused).
type titleGenerationTarget struct {
	provider ai.Provider
	// providerID is the title provider's catalog id; empty when the chat's
	// own provider is used, so callers can tell a custom model apart.
	providerID string
	// modelID is the public catalog model id, when known. modelKey is the
	// providerID/upstream-model pair used to deduplicate the chain; one of
	// the two is set whenever the candidate's model is known.
	modelID  string
	modelKey string
}

func (t titleGenerationTarget) dedupKey() string {
	if t.modelKey != "" {
		return t.modelKey
	}
	if t.modelID != "" {
		return "model:" + t.modelID
	}
	return ""
}

func (t titleGenerationTarget) logModel() string {
	if t.modelID != "" {
		return t.modelID
	}
	if t.modelKey != "" {
		return t.modelKey
	}
	if t.providerID != "" {
		return t.providerID
	}
	return "chat model"
}

// generateTitleWithFallback tries each target in order until one returns a
// non-empty title. Every attempt is capped at perAttempt and the whole
// chain at total; a failure (error or empty title) moves to the next model.
func generateTitleWithFallback(ctx context.Context, targets []titleGenerationTarget, systemPrompt, userMessage, language string, perAttempt, total time.Duration) (string, error) {
	if len(targets) == 0 {
		return "", errors.New("no title generation model available")
	}
	ctx, cancel := context.WithTimeout(ctx, total)
	defer cancel()

	var lastErr error
	for _, target := range targets {
		if target.provider == nil {
			continue
		}
		if err := ctx.Err(); err != nil {
			lastErr = err
			break
		}
		attemptCtx, attemptCancel := context.WithTimeout(ctx, perAttempt)
		title, err := target.provider.GenerateTitle(attemptCtx, systemPrompt, userMessage, language)
		attemptCancel()
		if err == nil {
			if trimmed := strings.TrimSpace(title); trimmed != "" {
				return trimmed, nil
			}
			err = errors.New("empty title from model")
		}
		lastErr = err
		slog.Warn("title generation attempt failed", "model", target.logModel(), "err", err)
	}
	if lastErr == nil {
		lastErr = errors.New("no title generation model available")
	}
	return "", lastErr
}

// generateTitleAsync generates the chat title in the background. The title is
// persisted under the chat lock only if the chat still has none; if the
// process dies before it lands, the next message regenerates it (same
// condition as when title generation was synchronous).
func (s *Server) generateTitleAsync(chatID, userID, language string, messages []ai.ChatMessage, targets []titleGenerationTarget) {
	var firstUserMsg *ai.ChatMessage
	for i := range messages {
		if messages[i].Role == "user" {
			firstUserMsg = &messages[i]
			break
		}
	}
	if firstUserMsg == nil || len(targets) == 0 {
		return
	}
	titleMsg := ai.TitleUserMessage(*firstUserMsg, ai.TextAttachmentBudget)
	if titleMsg == "" {
		return
	}
	go func() {
		titlePrompt, lang := s.titlePromptFor(language)
		title, err := generateTitleWithFallback(context.Background(), targets, titlePrompt, titleMsg, lang, titleAttemptTimeout, titleTotalBudget)
		if err != nil || title == "" {
			if err != nil {
				slog.Warn("failed to generate title", "chat", chatID, "err", err)
			}
			return
		}

		unlock := s.lockChat(chatID)
		defer unlock()
		chat, err := s.Store.GetChat(chatID, userID)
		if err != nil || chat.Title != "" {
			return
		}
		chat.Title = title
		if _, err := s.Store.SaveChat(chat, userID); err != nil {
			slog.Warn("failed to persist generated title", "chat", chatID, "err", err)
		}
	}()
}

// titlePromptFor resolves the effective title system prompt and language
// (defaulting to English) for a title generation call.
func (s *Server) titlePromptFor(language string) (string, string) {
	lang := language
	if lang == "" {
		lang = "en"
	}
	prompt := s.Store.GetEffectiveTitlePrompt(s.Cfg.TitleGenerationSystemPrompt).Prompt
	prompt = strings.ReplaceAll(prompt, "{language}", languageName(lang))
	return prompt, lang
}

// firstUserMessageText returns the text of the first user message in a
// stored transcript (the UI message shape: parts[].text, with converted
// file markdown under parts[].markdown), which is what title generation
// summarizes. Empty when the chat has no user text yet.
func firstUserMessageText(messages []map[string]any) string {
	for _, m := range messages {
		if role, _ := m["role"].(string); role != "user" {
			continue
		}
		parts, _ := m["parts"].([]any)
		var b strings.Builder
		for _, p := range parts {
			part, _ := p.(map[string]any)
			if part == nil {
				continue
			}
			if text, _ := part["text"].(string); text != "" {
				b.WriteString(text)
				continue
			}
			if md, _ := part["markdown"].(string); md != "" {
				b.WriteString(md)
			}
		}
		if text := strings.TrimSpace(b.String()); text != "" {
			return text
		}
	}
	return ""
}

// chatModelIDForTitle resolves the model a chat runs on, for title
// regeneration when no dedicated title model is configured. Mirrors the
// stream's resolution order: the agent's pinned model wins over the
// chat's preset. Empty when neither resolves.
func (s *Server) chatModelIDForTitle(chat *store.ChatRecord, userID string) string {
	if chat.AgentID != "" {
		if ag, err := s.Store.GetAgentForStream(chat.AgentID, userID); err == nil && ag.ModelID != "" {
			if pub, ok := s.resolveAgentPublicModelID(ag.ModelID); ok {
				return pub
			}
		}
	}
	if chat.Preset != "" {
		if preset, err := s.Store.GetModelPreset(chat.Preset); err == nil {
			return preset.ModelID
		}
	}
	return ""
}

// titleTargetForModel builds a fresh provider for one catalog model. A
// fresh instance is required (not the cached chat provider): GenerateTitle
// sends no per-request model, so the provider's own Model is the one used.
func (s *Server) titleTargetForModel(chatID, modelID string) (titleGenerationTarget, error) {
	info, upstreamModel, err := ai.ResolveModel(modelID)
	if err != nil {
		return titleGenerationTarget{}, err
	}
	apiKey, err := s.apiKeyForProvider(info.ID)
	if err != nil {
		return titleGenerationTarget{}, err
	}
	// Titles share the chat's OpenCode session so they hit the same
	// prompt-cache grouping.
	session := ""
	if ai.IsOpencodeProvider(info.ID) {
		session = ai.SessionForChat(chatID)
	}
	return titleGenerationTarget{
		provider: &ai.OpenAIProvider{
			APIKey:     apiKey,
			BaseURL:    info.BaseURL,
			Model:      upstreamModel,
			Timeout:    120 * time.Second,
			Options:    info.Options,
			SessionID:  session,
			OpenRouter: info.ID == "openrouter",
		},
		providerID: info.ID,
		modelID:    modelID,
		modelKey:   info.ID + "/" + upstreamModel,
	}, nil
}

// titleTargetFor resolves the primary provider for title generation: the
// admin-configured lightweight model when set, otherwise the chat's provider.
func (s *Server) titleTargetFor(chatID string, fallback ai.Provider) titleGenerationTarget {
	policy, err := s.Store.GetTitleGenerationPolicy()
	if err != nil || policy.Mode != store.TitleModeCustom || policy.ModelID == "" {
		return titleGenerationTarget{provider: fallback}
	}
	if target, err := s.titleTargetForModel(chatID, policy.ModelID); err == nil {
		return target
	}
	return titleGenerationTarget{provider: fallback}
}

// titleTargetsFor builds the full ordered fallback chain for a title
// request: the primary target first, then the admin-configured fallback
// model, then the fast/reflect/extended_context preset models. Candidates
// that do not resolve (unknown model, missing API key) are skipped, as are
// duplicates of a model already in the chain.
func (s *Server) titleTargetsFor(chatID string, primary titleGenerationTarget) []titleGenerationTarget {
	targets := make([]titleGenerationTarget, 0, len(titlePresetFallbackIDs)+2)
	seen := make(map[string]bool)
	add := func(t titleGenerationTarget) {
		if t.provider == nil {
			return
		}
		if key := t.dedupKey(); key != "" {
			if seen[key] {
				return
			}
			seen[key] = true
		}
		targets = append(targets, t)
	}
	add(primary)

	policy, err := s.Store.GetTitleGenerationPolicy()
	modelIDs := make([]string, 0, len(titlePresetFallbackIDs)+1)
	if err == nil && policy != nil && policy.FallbackModelID != "" {
		modelIDs = append(modelIDs, policy.FallbackModelID)
	}
	for _, presetID := range titlePresetFallbackIDs {
		if preset, err := s.Store.GetModelPreset(presetID); err == nil && preset.ModelID != "" {
			modelIDs = append(modelIDs, preset.ModelID)
		}
	}
	for _, modelID := range modelIDs {
		if modelID == primary.modelID {
			continue
		}
		target, err := s.titleTargetForModel(chatID, modelID)
		if err != nil {
			continue
		}
		add(target)
	}
	return targets
}

// titleProviderFor returns only the provider half of titleTargetFor.
func (s *Server) titleProviderFor(chatID string, fallback ai.Provider) ai.Provider {
	return s.titleTargetFor(chatID, fallback).provider
}

// providerIDForModel returns the catalog provider id behind a public model id,
// or "" when it can't be resolved.
func providerIDForModel(modelID string) string {
	info, _, err := ai.ResolveModel(modelID)
	if err != nil {
		return ""
	}
	return info.ID
}

// applyUserContext replaces the {username}, {date}, {datetime} and
// {language} placeholders in the system prompt with values from the chat
// request. Falls back to the stored user profile / server time when the
// client sends empty values, so the prompt stays valid for any client.
// {date} is day granularity so the cached system prefix stays stable all
// day; {datetime} keeps full timestamp resolution for prompts that need it.
func (s *Server) applyUserContext(prompt, username, datetime, language, timezone, userID string) string {
	username = strings.TrimSpace(username)
	if username == "" {
		if u, err := s.Store.GetUserByID(userID); err == nil {
			username = strings.TrimSpace(u.Name)
			if username == "" {
				username = strings.TrimSpace(u.Email)
			}
		}
		if username == "" {
			username = "User"
		}
	}

	// Resolve the user's timezone (IANA name, e.g. "America/Mexico_City")
	// provided by the browser; fall back to UTC when invalid or absent.
	loc := time.UTC
	if timezone = strings.TrimSpace(timezone); timezone != "" {
		if l, err := time.LoadLocation(timezone); err == nil {
			loc = l
		}
	}

	// Prefer the client-sent instant (UTC ISO 8601), localized to the
	// user's timezone; fall back to the server clock.
	instant := time.Now().In(loc)
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(datetime)); err == nil {
		instant = t.In(loc)
	}
	datetime = instant.Format("2006-01-02 15:04:05") + " " + loc.String()
	date := instant.Format("2006-01-02")

	langName := languageName(language)

	prompt = strings.ReplaceAll(prompt, "{username}", username)
	prompt = strings.ReplaceAll(prompt, "{datetime}", datetime)
	prompt = strings.ReplaceAll(prompt, "{date}", date)
	prompt = strings.ReplaceAll(prompt, "{language}", langName)
	return prompt
}

// languageName maps a language code to a human-readable name for use in
// prompts. Unknown codes pass through unchanged; empty defaults to English.
func languageName(lang string) string {
	switch lang {
	case "", "en":
		return "English"
	case "es":
		return "Spanish"
	}
	return lang
}

// persistUserMessage upserts the client-provided user message into the chat
// and records the web-search flag, model preset, agent and project
// selection. Returns the persisted message id (empty when nothing was
// persisted). Serialized per chat via the chat lock.
func (s *Server) persistUserMessage(chatID, userID string, raw json.RawMessage, webSearch bool, preset, agentID, projectID string, pinnedSkills []string, approvalMode string, pinnedPlugins []string) string {
	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		slog.Error("persist user message: failed to load chat", "chat", chatID, "err", err)
		return ""
	}
	chat.WebSearch = webSearch
	if preset != "" {
		chat.Preset = preset
	}
	// Persist the agent only when it is visible to the owner; a deleted or
	// foreign agent falls back to the base prompt for this stream without
	// overwriting the stored selection (the UI clears it explicitly via
	// PATCH /api/chats/{id}/agent once it detects the missing agent).
	if agentID != "" {
		if _, err := s.Store.GetAgentForStream(agentID, userID); err == nil {
			chat.AgentID = agentID
		}
	} else {
		chat.AgentID = ""
	}
	// The project selection is persisted only when valid (checked by the
	// caller); an invalid one degrades to a plain chat for the stream.
	chat.ProjectID = projectID
	// The composer's permission choice persists per chat (like preset):
	// only valid values overwrite, absent keeps the stored choice.
	if approvalMode == "ask" || approvalMode == "full" {
		chat.ApprovalMode = approvalMode
	}
	// The plugin selection persists per chat: a non-nil resolved list
	// (explicit request wins, absent field resolved to the stored one by
	// the caller) overwrites; deduped so retries cannot double it.
	// (Skills are not persisted: they ride each message and are stamped
	// onto it below.)
	if pinnedPlugins != nil {
		chat.PinnedPlugins = normalizePinnedList(pinnedPlugins)
	}

	messageID := ""
	if len(raw) > 0 {
		// The client controls this blob and it is persisted verbatim into
		// the chat record, so bound its size: an oversized payload is
		// rejected outright.
		if len(raw) > maxUserMessageBytes {
			return ""
		}
		var um map[string]any
		if err := json.Unmarshal(raw, &um); err == nil && um["role"] == "user" {
			// parts, when present, must be a JSON array: the UI renders it
			// verbatim and any other shape would corrupt the chat on load.
			if parts, ok := um["parts"]; ok && parts != nil {
				if _, isArray := parts.([]any); !isArray {
					return ""
				}
			}
			// Stamp the skills pinned for this turn as a data-skill part so
			// the transcript can show which skills the message used. The
			// client normally sends the same part (so it renders live);
			// replacing any existing one keeps the persisted copy in sync
			// with pinnedSkills without duplicating it on retries. The
			// part carries no text/file content, so history conversion
			// (text parts only) ignores it for the model.
			if arr, ok := um["parts"].([]any); ok {
				var skills []string
				seen := map[string]bool{}
				for _, name := range pinnedSkills {
					name = strings.TrimSpace(name)
					if name == "" || seen[name] {
						continue
					}
					seen[name] = true
					skills = append(skills, name)
				}
				if len(skills) > 0 {
					filtered := make([]any, 0, len(arr))
					for _, p := range arr {
						if pm, isMap := p.(map[string]any); isMap && pm["type"] == "data-skill" {
							continue
						}
						filtered = append(filtered, p)
					}
					um["parts"] = append([]any{map[string]any{
						"type": "data-skill",
						"data": map[string]any{"skills": skills},
					}}, filtered...)
				}
			}
			messageID, _ = um["id"].(string)
			if messageID == "" {
				messageID = generateID()
				um["id"] = messageID
			}
			// Messages live in the chat_messages collection: upsert by
			// message id (edit/regenerate reuse the id, so no duplicate).
			if err := s.Store.UpsertChatMessage(chatID, um); err != nil {
				slog.Error("persist user message: failed to upsert message", "chat", chatID, "err", err)
				return ""
			}
			// Keep branch snapshots in sync with the new tail. On corrupt
			// stored branches, leave chat.Branches untouched so SaveChat
			// below rewrites the original bytes instead of clobbering them.
			msgs, mErr := s.Store.ChatMessages(chatID)
			if mErr == nil && len(chat.Branches) > 0 {
				branches, err := decodeBranches(chat.Branches)
				if err != nil {
					slog.Error("decode chat branches while persisting user message", "err", err, "chat", chatID)
				} else if err := syncBranchSnapshots(msgs, branches); err != nil {
					slog.Error("sync chat branches while persisting user message", "err", err, "chat", chatID)
				} else if encoded, err := encodeBranches(branches); err != nil {
					slog.Error("encode chat branches while persisting user message", "err", err, "chat", chatID)
				} else {
					chat.Branches = encoded
				}
			}
		}
	}

	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		slog.Error("persist user message: failed to save chat", "chat", chatID, "err", err)
		return ""
	}
	return messageID
}

// assistantErrorPart is the payload of the custom `data-error` message part.
// The code is stable and translated by the client; the English message is a
// fallback for older clients and for logs.
type assistantErrorPart struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// appendAssistantMessageOrdered persists an assistant message whose
// process parts (reasoning segments, text segments, tool calls, sources,
// artifacts) are already in the order the provider produced them —
// including intermediate text segments, so the UI can fold everything
// before the last process step into the chain of thought and show only
// the trailing text segment as the answer.
func (s *Server) appendAssistantMessageOrdered(chatID, userID, messageID, text string, processParts []map[string]any, titleOverride ...string) string {
	return s.persistAssistantMessageParts(chatID, userID, messageID, text, processParts, nil, titleOverride...)
}

// appendAssistantMessageOrderedWithError is the ordered failure path: same
// timeline plus a `data-error` part so the failure survives a reload.
func (s *Server) appendAssistantMessageOrderedWithError(chatID, userID, messageID, text string, processParts []map[string]any, code, message string) string {
	return s.persistAssistantMessageParts(chatID, userID, messageID, text, processParts, &assistantErrorPart{Code: code, Message: message})
}

// persistAssistantMessageParts upserts the assistant message built from
// processParts (in order) and an optional error part. The timeline now
// carries its own text segments in place; the accumulated `text` string
// is only a fallback for runs whose timeline never saw a text chunk
// (non-streaming provider paths that return the aggregate), where it is
// appended once at the end instead of duplicating every segment.
func (s *Server) persistAssistantMessageParts(chatID, userID, messageID, text string, processParts []map[string]any, errPart *assistantErrorPart, titleOverride ...string) string {
	unlock := s.lockChat(chatID)
	defer unlock()

	parts := make([]map[string]any, 0, len(processParts)+2)
	parts = append(parts, processParts...)
	hasTextPart := false
	for _, part := range processParts {
		if part["type"] == "text" {
			hasTextPart = true
			break
		}
	}
	if !hasTextPart && text != "" {
		parts = append(parts, map[string]any{"type": "text", "text": text})
	}
	if errPart != nil {
		parts = append(parts, map[string]any{"type": "data-error", "data": errPart})
	}
	assistantMsg := map[string]any{
		"id":        messageID,
		"role":      "assistant",
		"createdAt": time.Now().UTC().Format(time.RFC3339),
		"parts":     parts,
	}

	// Upsert by message id: an insert appends, a repeat (retry) replaces in
	// place. SaveChat below ignores Messages — only branch snapshots and the
	// optional title override travel with the chat row.
	if err := s.Store.UpsertChatMessage(chatID, assistantMsg); err != nil {
		slog.Error("persist assistant message: failed to upsert message", "chat", chatID, "err", err)
		return ""
	}

	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		slog.Error("persist assistant message: failed to load chat", "chat", chatID, "err", err)
		return ""
	}

	// Keep branch current snapshots in sync after appending new assistant message.
	// On corrupt stored branches, leave chat.Branches untouched so SaveChat
	// below rewrites the original bytes instead of clobbering them.
	var messages []map[string]any
	json.Unmarshal(chat.Messages, &messages)
	if len(chat.Branches) > 0 {
		branches, err := decodeBranches(chat.Branches)
		if err != nil {
			slog.Error("decode chat branches while persisting assistant message", "err", err, "chat", chatID)
		} else if err := syncBranchSnapshots(messages, branches); err != nil {
			slog.Error("sync chat branches while persisting assistant message", "err", err, "chat", chatID)
		} else if encoded, err := encodeBranches(branches); err != nil {
			slog.Error("encode chat branches while persisting assistant message", "err", err, "chat", chatID)
		} else {
			chat.Branches = encoded
		}
	}

	if len(titleOverride) > 0 && titleOverride[0] != "" {
		chat.Title = titleOverride[0]
	}

	saved, err := s.Store.SaveChat(chat, userID)
	if err != nil {
		slog.Error("persist assistant message: failed to save chat", "chat", chatID, "err", err)
		return ""
	}
	return saved.Title
}

// handleReconnectStream lets a client rejoin an in-progress chat stream
// (after navigating away, reloading the page, or opening the chat in
// another tab). A client with a seq cursor (or a fresh one asking for
// sinceSeq=0) gets the ordered event log replayed — every step, in
// order — then live chunks until the stream finishes. Clients on the
// legacy char cursor get a snapshot prologue synthesized from the
// process timeline (or, failing that, the aggregated text/reasoning).
// Responds 204 when no active stream exists for the chat, so the client
// knows to just load the persisted messages.
func (s *Server) handleReconnectStream(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	// Verify ownership before revealing anything about the stream.
	if _, err := s.Store.GetChat(chatID, userID); err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	active := s.activeStreams.get(chatID)
	if active == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		errorResponse(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	// `since` is how many characters of the assistant text the client
	// already has (from the incremental persistence). Only the remainder
	// is replayed, which avoids duplicating text the client loaded from
	// the store. `sinceSeq` is the alternative resume mechanism: the client
	// replays the stream's seq-numbered event log from where it left off.
	// An explicit `sinceSeq=0` means "from the start of the run": a fresh
	// page load has no seq cursor, and replaying the whole log (reasoning
	// segments, tool calls and results, sources, artifacts, text — in
	// order) is what rebuilds the steps that happened before the reload.
	// The AI SDK discards the store-loaded message on resume unless a tool
	// part is in a resumable state, so the char-snapshot path alone lost
	// every pre-reload tool call. Replay-from-start is only faithful while
	// the ring has not trimmed the earliest events; past that, the client
	// falls through to the snapshot path below, whose prologue is now
	// synthesized from the process timeline instead of the aggregated
	// reasoning string.
	since := 0
	if v := r.URL.Query().Get("since"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			since = n
		}
	}
	sinceSeq := int64(0)
	_, hasSinceSeq := r.URL.Query()["sinceSeq"]
	if v := r.URL.Query().Get("sinceSeq"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			sinceSeq = n
		}
	}
	useReplay := hasSinceSeq && (sinceSeq > 0 || active.ringIsComplete())

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	// sinceSeq path: replay the seq-numbered event log from where the client
	// left off (or from the start, for sinceSeq=0), then hand over to the
	// shared live follow. Events emitted after the subscribe above carry a
	// seq greater than the captured high-water mark and arrive through the
	// channel instead, so there is no gap and no overlap.
	if useReplay {
		events, highWater := active.subscribe()
		defer active.unsubscribe(events)

		// Prologue: let the client adopt the assistant message id. Seq 0 →
		// no id line, never replayed.
		writeSSEEvent(w, "start", map[string]string{
			"assistantMessageId": active.AssistantMessageID,
		})
		for _, ev := range active.replaySince(sinceSeq) {
			if ev.seq > highWater {
				break
			}
			writeSSEEventAt(w, ev.seq, ev.event, ev.extra)
		}
		flusher.Flush()

		// If the stream finished between the get() and the replay above, the
		// client already has everything; tell it we're done.
		select {
		case <-active.done:
			writeSSEEvent(w, "finish", nil)
			flusher.Flush()
			return
		default:
		}

		followStream(w, flusher, r, active, events)
		return
	}

	// Legacy chars-snapshot path (mount resume): subscribe BEFORE taking the
	// snapshot: any chunk emitted from now on is buffered in the channel, so
	// nothing is lost between snapshot and live forwarding.
	events, _ := active.subscribe()
	defer active.unsubscribe(events)

	// Replay: start event with the assistant message id (so the client
	// adopts it), followed by whatever part of the accumulated content the
	// client is missing.
	writeSSEEvent(w, "start", map[string]string{
		"assistantMessageId": active.AssistantMessageID,
	})
	text, reasoning := active.snapshot()
	// since is a character cursor: slice by runes so a multi-byte
	// character at the boundary is never split.
	if runes := []rune(text); since >= 0 && since < len(runes) {
		text = string(runes[since:])
	} else {
		text = ""
	}
	// Prologue from the ordered process timeline when available (fresh
	// clients only, since == 0 — same guard the reasoning snapshot always
	// had): reasoning segments and tool calls replay in production order
	// instead of one aggregated reasoning blob with every tool dropped.
	// Subscribed-before-snapshot ordering keeps the cut consistent: parts
	// included here predate the snapshot, anything after arrives live.
	useTimeline := false
	prologueHasText := false
	if since == 0 {
		if processParts := active.processPartsSnapshot(); len(processParts) > 0 {
			for _, ev := range timelinePrologueEvents(processParts) {
				writeSSEEvent(w, ev.event, ev.extra)
			}
			useTimeline = true
			for _, part := range processParts {
				if part["type"] == "text" {
					if segment, ok := part["text"].(string); ok && segment != "" {
						prologueHasText = true
					}
				}
			}
		}
	}
	if !useTimeline {
		// A client that already has text implicitly has all reasoning
		// emitted before it, so only replay reasoning for fresh clients.
		if since == 0 && reasoning != "" {
			writeSSEEvent(w, "reasoning_snapshot", map[string]string{"text": reasoning})
		}
	}
	// When the prologue replayed the timeline's text segments in order,
	// the accumulated snapshot would only duplicate them (gluing an
	// intermediate segment onto the final answer a second time).
	if text != "" && !prologueHasText {
		writeSSEEvent(w, "text_snapshot", map[string]string{"text": text})
	}
	flusher.Flush()

	// If the stream finished between the get() and the replay above, the
	// client already has the full content; tell it we're done.
	select {
	case <-active.done:
		writeSSEEvent(w, "finish", nil)
		flusher.Flush()
		return
	default:
	}

	// Live phase: shared with POST /api/chats/{id}/stream, whose observer
	// subscribes before the run starts and follows the same loop.
	followStream(w, flusher, r, active, events)
}

// timelinePrologueEvents converts the persisted process timeline into the
// SSE events that rebuild it on a reconnecting client, in order: a
// reasoning segment becomes one reasoning event (the transport closes it
// at the next tool_call, preserving segmentation), a text segment becomes
// one text event at its own position (the transport closes it at the next
// reasoning/tool boundary, so intermediate narration lands back inside the
// chain of thought instead of after every tool), a completed tool
// becomes a tool_call/tool_result pair, a running one just the call, a
// still-streaming one a tool_call_start (plus its persisted input
// fragment, if any), and sources/artifacts become their announcement
// events. The events carry no
// seq (written without an id line): the live follow that appends them
// carries the real seqs the ring replay relies on.
func timelinePrologueEvents(parts []map[string]any) []streamEvent {
	events := make([]streamEvent, 0, len(parts))
	// Tool results are deferred until the next reasoning/tool boundary:
	// sources and artifacts produced during a tool's execution sit between
	// its call and its result in the timeline (and on the live wire), so
	// emitting the result immediately would reorder them.
	var pendingResults []streamEvent
	flushResults := func() {
		events = append(events, pendingResults...)
		pendingResults = nil
	}
	for _, part := range parts {
		switch part["type"] {
		case "text":
			if text, ok := part["text"].(string); ok && text != "" {
				flushResults()
				events = append(events, streamEvent{
					event: "text",
					extra: map[string]string{"text": text},
				})
			}
		case "reasoning":
			if text, ok := part["text"].(string); ok && text != "" {
				flushResults()
				events = append(events, streamEvent{
					event: "reasoning",
					extra: map[string]string{"text": text},
				})
			}
		case "dynamic-tool":
			flushResults()
			extra := map[string]string{
				"name":       prologueStringField(part, "toolName"),
				"toolCallId": prologueStringField(part, "toolCallId"),
				"input":      prologueValueString(part["input"]),
			}
			for k, v := range prologueMCPMeta(part) {
				extra[k] = v
			}
			if part["state"] == "input-streaming" {
				// Still generating arguments: rebuild the streaming
				// placeholder (start, plus whatever input fragment was
				// persisted) so the live deltas that follow have a
				// partial call to append to.
				startExtra := map[string]string{
					"name":       extra["name"],
					"toolCallId": extra["toolCallId"],
				}
				for k, v := range prologueMCPMeta(part) {
					startExtra[k] = v
				}
				events = append(events, streamEvent{event: "tool_call_start", extra: startExtra})
				if extra["input"] != "" {
					deltaExtra := map[string]string{
						"name":       extra["name"],
						"toolCallId": extra["toolCallId"],
						"delta":      extra["input"],
					}
					for k, v := range prologueMCPMeta(part) {
						deltaExtra[k] = v
					}
					events = append(events, streamEvent{event: "tool_call_delta", extra: deltaExtra})
				}
				continue
			}
			events = append(events, streamEvent{event: "tool_call", extra: extra})
			if output, ok := part["output"]; ok && output != nil {
				resultExtra := map[string]string{
					"name":       extra["name"],
					"toolCallId": extra["toolCallId"],
					"output":     prologueValueString(output),
				}
				for k, v := range prologueMCPMeta(part) {
					resultExtra[k] = v
				}
				pendingResults = append(pendingResults, streamEvent{
					event: "tool_result",
					extra: resultExtra,
				})
			}
		case "source-url":
			events = append(events, streamEvent{
				event: "source",
				extra: map[string]string{
					"title":    prologueStringField(part, "title"),
					"url":      prologueStringField(part, "url"),
					"sourceId": prologueStringField(part, "sourceId"),
				},
			})
		case "data-artifact":
			data, _ := part["data"].(map[string]any)
			version := prologueValueString(data["version"])
			if version == "" {
				version = "1"
			}
			events = append(events, streamEvent{
				event: "artifact",
				extra: map[string]string{
					"artifactId":   prologueStringField(data, "artifactId"),
					"title":        prologueStringField(data, "title"),
					"artifactType": prologueStringField(data, "artifactType"),
					"version":      version,
				},
			})
		}
	}
	flushResults()
	return events
}

// prologueMCPMeta extracts the MCP display metadata persisted on a tool
// part (see processTimeline.setToolMeta) so reconnect prologue events carry
// the same server icon/title the live broadcast sent.
func prologueMCPMeta(part map[string]any) map[string]string {
	meta := map[string]string{}
	for _, key := range []string{"mcpServerId", "mcpServerName", "mcpIconUrl", "title"} {
		if v := prologueStringField(part, key); v != "" {
			meta[key] = v
		}
	}
	return meta
}

func prologueStringField(part map[string]any, key string) string {
	if part == nil {
		return ""
	}
	if value, ok := part[key].(string); ok {
		return value
	}
	return ""
}

// prologueValueString renders a timeline value the way the live stream
// would have carried it: strings verbatim (tool outputs and inputs are
// text on the wire; the transport re-parses JSON inputs), everything else
// as JSON (structured inputs, artifact versions).
func prologueValueString(v any) string {
	switch value := v.(type) {
	case nil:
		return ""
	case string:
		return value
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return fmt.Sprint(value)
		}
		return string(encoded)
	}
}

// followStream forwards live stream events to an SSE observer until the run
// finishes or the observer disconnects. It is the shared tail of both
// POST /api/chats/{id}/stream (which subscribes before the run starts) and
// GET /api/chats/{id}/stream (which first replays a snapshot prologue). The
// caller must already have subscribed and set the SSE headers.
func followStream(w http.ResponseWriter, flusher http.Flusher, r *http.Request, active *activeStream, events chan streamEvent) {
	// Pending-approval replay: a client that subscribes while a tool approval
	// is waiting must see the prompt again, or the run blocks forever with
	// nobody able to answer. Known race: if the approval is answered between
	// this replay and the client's answer, the answer endpoint returns 404
	// and the UI surfaces a toast — acceptable.
	if extra, ok := active.pendingApprovalEvent(); ok && !active.isDone() {
		writeSSEEvent(w, "tool_approval", extra)
		flusher.Flush()
	}

	writeEvent := func(ev streamEvent) {
		switch ev.event {
		case "error":
			e := "Unknown error"
			if ev.extra != nil {
				if v, ok := ev.extra["error"]; ok && v != "" {
					e = v
				}
			}
			if e == "superseded" {
				// This stream was replaced by a new generation; the client
				// should reload messages rather than show an error.
				return
			}
			// Keep the error code and the persisted message id: the client
			// uses them to render the visible error card and to make a
			// regeneration target the right assistant message.
			extra := map[string]string{"error": e}
			for _, key := range []string{"code", "assistantMessageId"} {
				if v := ev.extra[key]; v != "" {
					extra[key] = v
				}
			}
			writeSSEEventAt(w, ev.seq, "error", extra)
		case "finish":
			// Handled via the done channel; ignore duplicates here.
			return
		default:
			writeSSEEventAt(w, ev.seq, ev.event, ev.extra)
		}
		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-events:
			writeEvent(ev)
		case <-active.done:
			// The terminal event is emitted before done is closed, but a
			// select may still pick done first. Drain what is already queued
			// so a failure event is never replaced by a clean finish.
			for {
				select {
				case ev := <-events:
					writeEvent(ev)
				default:
					writeSSEEvent(w, "finish", nil)
					flusher.Flush()
					return
				}
			}
		}
	}
}

// clearWaitTimeout bounds how long handleClearChat waits for a cancelled
// run to finish persisting before giving up with 409. Cancelling normally
// unblocks the provider call and any pending approval promptly; the bound
// only guards against a goroutine stuck past cancellation.
const clearWaitTimeout = 30 * time.Second

// waitStreamDone polls until the stream finishes or the timeout elapses.
func waitStreamDone(active *activeStream, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for !active.isDone() {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

// handleClearChat resets a conversation (rakazo clearThread semantics):
// cancels any active run, deletes all messages, and clears the rolling
// summary cursor so deleted history is never re-summarized or re-injected.
// The chat row itself (title, agent, project) survives.
func (s *Server) handleClearChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")
	if _, err := s.Store.GetChat(chatID, userID); err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	// Cancel any active run and wait for its goroutine to finish
	// persisting, so a late partial assistant message cannot resurrect
	// cleared content. If it does not finish in time, refuse the clear
	// (409) instead of racing it. The wait happens without the chat lock:
	// the finishing run needs the lock to persist its final message.
	for range 3 {
		if active := s.activeStreams.get(chatID); active != nil && !active.isDone() {
			active.Cancel()
			if !waitStreamDone(active, clearWaitTimeout) {
				errorResponse(w, "A generation is still finishing; retry clearing", http.StatusConflict)
				return
			}
		}

		unlock := s.lockChat(chatID)
		// A run may have started between the wait above and acquiring the
		// lock. Release and cancel/wait it on the next pass rather than
		// clearing underneath it.
		if active := s.activeStreams.get(chatID); active != nil && !active.isDone() {
			unlock()
			continue
		}
		s.clearChatLocked(w, r, chatID, userID)
		unlock()
		return
	}
	errorResponse(w, "A generation is still finishing; retry clearing", http.StatusConflict)
}

// clearChatLocked performs the clear itself; the caller holds the chat lock.
func (s *Server) clearChatLocked(w http.ResponseWriter, r *http.Request, chatID, userID string) {
	chat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	// Reset the summary/branches/votes first: if this fails, the messages
	// are still intact and the clear is retryable. The reverse order
	// would leave a stale summary to be re-injected into the next turn.
	chat.Summary = ""
	chat.SummaryThrough = ""
	chat.Branches = json.RawMessage("{}")
	chat.Votes = json.RawMessage("[]")
	if _, err := s.Store.SaveChat(chat, userID); err != nil {
		internalError(w, r, "Failed to reset chat", err)
		return
	}
	if err := s.Store.ReplaceChatMessages(chatID, nil); err != nil {
		internalError(w, r, "Failed to clear chat messages", err)
		return
	}
	if err := s.Store.DeleteChatArtifacts(chatID); err != nil {
		slog.Warn("clear: failed to delete chat artifacts", "chat", chatID, "err", err)
	}
	if err := s.Store.DeleteChatAttachments(chatID, userID); err != nil {
		slog.Warn("clear: failed to delete chat attachments", "chat", chatID, "err", err)
	}
	slog.Info("chat cleared", "chat", chatID, "user", userID, "kind", chat.Kind)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// handleCancelStream stops an in-progress chat generation (the Stop button).
// Idempotent: with no active stream it still succeeds, so a stale or
// duplicated Stop press is harmless.
func (s *Server) handleCancelStream(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	// Same ownership check as the reconnect endpoint: cancelling another
	// user's generation must not even reveal whether one is running.
	if _, err := s.Store.GetChat(chatID, userID); err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	if active := s.activeStreams.get(chatID); active != nil {
		active.Cancel()
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// resolveAttachments loads attachment bytes for any message whose attachment
// refs carry an ID. Metadata sent by the client is trusted only for display;
// server-side data always wins for filename/mediaType. When the attachment
// has a stored Markdown conversion, up to ai.MarkdownAttachmentBudget chars
// are loaded for LLM context; a missing or unreadable conversion degrades to
// the raw-bytes behavior.
func (s *Server) resolveAttachments(userID string, m ai.ChatMessage) (ai.ChatMessage, error) {
	for i, a := range m.Attachments {
		if a.ID == "" || a.Data != nil {
			continue
		}
		info, data, err := s.Store.GetAttachmentData(a.ID, userID)
		if err != nil {
			return m, fmt.Errorf("attachment %s: %w", a.ID, err)
		}
		m.Attachments[i].Data = data
		m.Attachments[i].Filename = info.Filename
		m.Attachments[i].MediaType = info.MediaType
		if md, err := s.Store.GetAttachmentMarkdown(a.ID, userID, ai.MarkdownAttachmentBudget*utf8.UTFMax); err == nil {
			m.Attachments[i].Markdown = ai.TruncateText(md, ai.MarkdownAttachmentBudget)
		}
	}
	return m, nil
}

// writeSSEEvent writes a single SSE data frame with a JSON payload of the
// form {"type": <event>, ...extra} and no seq (prologue events).
func writeSSEEvent(w http.ResponseWriter, event string, extra map[string]string) {
	writeSSEEventAt(w, 0, event, extra)
}

// writeSSEEventAt writes a single SSE data frame; when seq > 0 it emits an
// "id: <seq>" line before "data:" and includes "seq" in the JSON payload so
// sinceSeq reconnects can resume without gaps. Payload fields are marshaled
// with encoding/json so special characters (newlines, quotes) are escaped
// exactly once.
func writeSSEEventAt(w http.ResponseWriter, seq int64, event string, extra map[string]string) {
	payload := map[string]string{"type": event}
	maps.Copy(payload, extra)
	if seq > 0 {
		payload["seq"] = strconv.FormatInt(seq, 10)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	if seq > 0 {
		fmt.Fprintf(w, "id: %d\n", seq)
	}
	fmt.Fprintf(w, "data: %s\n\n", data)
}

func generateID() string {
	return "msg_" + uuid.NewString()
}

// handleForkChat creates a new chat by forking from a specific message.
// Standard "New chat from here" behavior: copies messages[0..index] into a new chat.
func (s *Server) handleForkChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		MessageID string `json:"messageId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if req.MessageID == "" {
		errorResponse(w, "Missing messageId", http.StatusBadRequest)
		return
	}

	// Lock source chat for consistent read
	unlock := s.lockChat(chatID)
	defer unlock()

	srcChat, err := s.Store.GetChat(chatID, userID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}

	var messages []map[string]any
	if err := json.Unmarshal(srcChat.Messages, &messages); err != nil {
		errorResponse(w, "Failed to parse messages", http.StatusInternalServerError)
		return
	}

	targetIndex := -1
	for i, msg := range messages {
		if id, _ := msg["id"].(string); id == req.MessageID {
			targetIndex = i
			break
		}
	}
	if targetIndex == -1 {
		errorResponse(w, "Message not found", http.StatusNotFound)
		return
	}

	// Slice up to and including the target message
	newMessages := messages[:targetIndex+1]

	// Prepare new chat record (let PocketBase auto-generate ID). SaveChat
	// ignores the Messages field — the forked messages are imported into the
	// chat_messages collection right after.
	newChat := &store.ChatRecord{
		Title:         srcChat.Title,
		Visibility:    store.VisibilityPrivate,
		WebSearch:     srcChat.WebSearch,
		AgentID:       srcChat.AgentID,
		Preset:        srcChat.Preset,
		ApprovalMode:  srcChat.ApprovalMode,
		PinnedPlugins: srcChat.PinnedPlugins,
		Votes:         json.RawMessage("[]"),
		Branches:      json.RawMessage("{}"),
	}

	saved, err := s.Store.SaveChat(newChat, userID)
	if err != nil {
		internalError(w, r, "Failed to fork chat", err)
		return
	}
	if err := s.Store.UpsertChatMessages(saved.ID, newMessages); err != nil {
		internalError(w, r, "Failed to fork chat messages", err)
		return
	}

	// Duplicate attachments referenced in the forked messages (best-effort)
	// If source messages referenced attachments by ID, those files remain
	// associated with the original chat. Forked chat copies the message
	// parts verbatim; attachment resolution by owner still works, but the
	// files are logically shared. No physical copy needed.

	jsonResponse(w, saved, http.StatusOK)
}
