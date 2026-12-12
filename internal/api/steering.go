package api

import (
	"net/http"
	"strings"
)

// Mid-task steering: while a run is streaming, the user can send another
// message that is queued and injected into the model loop between steps
// (rakazo-style steering), instead of cancelling the run. The message is
// also persisted immediately, so it is part of the transcript on reload.

// maxSteerQueuePerChat bounds queued steering messages per chat so a
// runaway client cannot grow process memory with messages nobody drains.
const maxSteerQueuePerChat = 20

// queueSteer appends text to the chat's steering queue, reporting false
// when the queue is already full (the caller should fall back to a
// durable follow-up instead of claiming the wake landed).
func (s *Server) queueSteer(chatID, text string) bool {
	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	if s.steerQueues == nil {
		s.steerQueues = make(map[string][]string)
	}
	if len(s.steerQueues[chatID]) >= maxSteerQueuePerChat {
		return false
	}
	s.steerQueues[chatID] = append(s.steerQueues[chatID], text)
	return true
}

func (s *Server) drainSteer(chatID string) []string {
	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	queued := s.steerQueues[chatID]
	delete(s.steerQueues, chatID)
	return queued
}

// handleSteerChat queues a user message into the chat's active run.
func (s *Server) handleSteerChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")
	if _, err := s.Store.GetChat(chatID, userID); err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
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
		errorResponse(w, "Invalid steering message (1..4000 chars)", http.StatusBadRequest)
		return
	}
	if _, err := s.persistTaskUserMessage(chatID, req.Text); err != nil {
		internalError(w, r, "Failed to persist steering message", err)
		return
	}
	// Only queue when a run is actually streaming (not done) to drain it;
	// without one the persisted message simply rides the next turn's
	// history. A full queue is NOT an error after the persist above: the
	// message is saved either way, so report success (queued=false) rather
	// than training the user to re-send and duplicate the message.
	stream := s.activeStreams.get(chatID)
	active := stream != nil && !stream.isDone()
	queued := false
	if active {
		queued = s.queueSteer(chatID, req.Text)
	}
	jsonResponse(w, map[string]any{"ok": true, "active": active, "queued": queued}, http.StatusOK)
}
