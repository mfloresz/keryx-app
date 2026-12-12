package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// message_person + inbox (modeled on OpenMausBot): an agent reaches the
// user proactively outside the current chat; the user's reply lands back
// in the originating conversation and wakes the agent.

const messagePersonInputSchema = `{
  "type": "object",
  "properties": {
    "message": {"type": "string", "description": "Complete message for the user (standalone: they may read it hours later, in their Inbox). Max 2000 chars."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["message"]
}`

const listUnreadNotificationsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

func buildNotificationToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "message_person", Description: "Send the user a message in their Inbox — news they may miss, or when asked to tell them something outside this chat. Never use it to reach another bot (delegate/coordinate instead) or for routine replies inside this conversation. The user's answer comes back to this conversation. Agent chats only.", InputSchema: messagePersonInputSchema},
		{Name: "list_unread_notifications", Description: "List messages the user sent you (replies to your inbox messages) that you have not read yet, and mark them read. Agent chats only.", InputSchema: listUnreadNotificationsInputSchema},
	}
}

func (s *Server) execMessagePersonTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return "message_person: " + refuse, nil
	}
	var params struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid message_person params: %w", err)
	}
	params.Message = strings.TrimSpace(params.Message)
	if params.Message == "" {
		return "message_person: message is required", nil
	}
	params.Message = truncateRunes(params.Message, 2000)
	notif, err := s.Store.CreateNotification(&store.Notification{
		RecipientKind: store.NotificationToUser,
		AgentID:       runAg.ID,
		ChatID:        p.chatID,
		Kind:          "person_message",
		Text:          params.Message,
	}, p.userID)
	if err != nil {
		return "", fmt.Errorf("message_person: %w", err)
	}
	return fmt.Sprintf("Passed on to the user's Inbox (id %s). Their answer will come back in this conversation.", notif.ID), nil
}

func (s *Server) execListUnreadNotificationsTool(p *chatRunParams) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return "list_unread_notifications: " + refuse, nil
	}
	items, err := s.Store.ListNotifications(p.userID, store.NotificationToAgent, runAg.ID, true, 50)
	if err != nil {
		return "", fmt.Errorf("list_unread_notifications: %w", err)
	}
	if len(items) == 0 {
		return "No unread messages from the user.", nil
	}
	var b strings.Builder
	for _, n := range items {
		fmt.Fprintf(&b, "- (id %s, chat %s) %s\n", n.ID, n.ChatID, firstLineOf(n.Text, 500))
	}
	if err := s.Store.MarkNotificationsRead(p.userID, store.NotificationToAgent, runAg.ID); err != nil {
		slog.Warn("failed to mark notifications read", "err", err, "user", p.userID)
	}
	return strings.TrimSpace(b.String()), nil
}

// ---- Inbox HTTP API (/api/notifications) ----

func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	unreadOnly := r.URL.Query().Get("unread") == "1"
	items, err := s.Store.ListNotifications(userID, store.NotificationToUser, "", unreadOnly, 100)
	if err != nil {
		internalError(w, r, "Failed to list notifications", err)
		return
	}
	if items == nil {
		items = []store.Notification{}
	}
	jsonResponse(w, items, http.StatusOK)
}

func (s *Server) handleMarkNotificationRead(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	if err := s.Store.MarkNotificationRead(r.PathValue("id"), userID); err != nil {
		errorResponse(w, "Notification not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// handleReplyNotification records the user's reply: it becomes an
// agent-addressed notification and wakes the originating agent in its
// chat (steer or follow-up), so the answer comes back to that conversation.
func (s *Server) handleReplyNotification(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	notif, err := s.Store.GetNotification(r.PathValue("id"), userID)
	if err != nil || notif == nil || notif.RecipientKind != store.NotificationToUser {
		errorResponse(w, "Notification not found", http.StatusNotFound)
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.Text = strings.TrimSpace(req.Text)
	if req.Text == "" || len(req.Text) > 4000 {
		errorResponse(w, "Invalid reply (text required, max 4000)", http.StatusBadRequest)
		return
	}
	if _, err := s.Store.CreateNotification(&store.Notification{
		RecipientKind: store.NotificationToAgent,
		AgentID:       notif.AgentID,
		ChatID:        notif.ChatID,
		Kind:          "person_reply",
		Text:          req.Text,
	}, userID); err != nil {
		internalError(w, r, "Failed to record reply", err)
		return
	}
	if err := s.Store.MarkNotificationRead(notif.ID, userID); err != nil {
		slog.Warn("failed to mark notification read after reply", "err", err, "notification", notif.ID)
	}
	if notif.ChatID != "" {
		s.wakeChatWithMessage(userID, notif.ChatID, notif.AgentID, "[User reply via Inbox] "+req.Text)
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}
