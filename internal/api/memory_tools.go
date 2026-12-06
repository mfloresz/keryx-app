package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// remember / recall_memory tools: the model manages durable user memory
// during a chat. remember requires approval in interactive runs (it is in
// toolsRequiringApproval); recall is a read.

const rememberToolInputSchema = `{
  "type": "object",
  "properties": {
    "content": {
      "type": "string",
      "description": "One durable fact or preference to remember about the user (not transient chat details)"
    }
  },
  "required": ["content"]
}`

const recallMemoryToolInputSchema = `{
  "type": "object",
  "properties": {
    "query": {
      "type": "string",
      "description": "Search terms for memories about a topic"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["query"]
}`

// Note: remember deliberately has no "label" property — a user-visible
// summary there would invite leaking the private fact being saved into
// the timeline. The UI always shows a generic label for it.

func buildRememberToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "remember",
		Description: "Save one durable fact or preference about the user so future chats can use it (e.g. name, language preference, ongoing projects, tooling). The user approves each save. Do not store secrets, passwords, or one-off chat details.",
		InputSchema: rememberToolInputSchema,
	}
}

func buildRecallMemoryToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "recall_memory",
		Description: "Recall durable memories about the user matching a query. The most relevant memories are already listed in the User memory prompt section; use this only to search beyond that excerpt.",
		InputSchema: recallMemoryToolInputSchema,
	}
}

func (s *Server) execRememberTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Content string `json:"content"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid remember params: %w", err)
	}
	params.Content = strings.TrimSpace(params.Content)
	if params.Content == "" {
		return "remember: content is required", nil
	}
	mem, err := s.Store.AddUserMemory(p.userID, params.Content, p.chatID, p.agentID)
	if err != nil {
		return fmt.Sprintf("remember failed: %v", err), nil
	}
	return fmt.Sprintf("Remembered (id %s): %s", mem.ID, mem.Content), nil
}

func (s *Server) execRecallMemoryTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid recall_memory params: %w", err)
	}
	hits, err := s.Store.SearchUserMemories(p.userID, params.Query, p.agentID)
	if err != nil {
		return fmt.Sprintf("recall_memory failed: %v", err), nil
	}
	if len(hits) == 0 {
		return "No memories match that query.", nil
	}
	var b strings.Builder
	for _, m := range hits {
		fmt.Fprintf(&b, "- (id %s) %s\n", m.ID, m.Content)
	}
	return strings.TrimSpace(b.String()), nil
}

// ---- User-facing memory management (/api/memories) ----

func (s *Server) handleListMemories(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	memories, err := s.Store.ListUserMemories(userID)
	if err != nil {
		internalError(w, r, "Failed to list memories", err)
		return
	}
	if memories == nil {
		memories = []store.UserMemory{}
	}
	jsonResponse(w, memories, http.StatusOK)
}

func (s *Server) handleDeleteMemory(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	if err := s.Store.DeleteUserMemory(r.PathValue("id"), userID); err != nil {
		errorResponse(w, "Memory not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// handleListMemoryProposals returns pending consolidation proposals.
func (s *Server) handleListMemoryProposals(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	proposals, err := s.Store.ListMemoryProposals(userID, store.MemoryProposalPending)
	if err != nil {
		internalError(w, r, "Failed to list memory proposals", err)
		return
	}
	if proposals == nil {
		proposals = []store.MemoryProposal{}
	}
	jsonResponse(w, proposals, http.StatusOK)
}

// handleReviewMemoryProposal accepts or rejects one proposal.
func (s *Server) handleReviewMemoryProposal(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Accept bool `json:"accept"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if err := s.Store.ReviewMemoryProposal(r.PathValue("id"), userID, req.Accept); err != nil {
		errorResponse(w, "Proposal not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}
