package api

import (
	"net/http"
	"strings"
)

// Mid-task steering: while a run is streaming, the user can send another
// message that is queued and injected into the model loop between steps
// (rakazo-style steering), instead of cancelling the run. The message is
// also persisted immediately, so it is part of the transcript on reload.

func (s *Server) queueSteer(chatID, text string) {
	s.steerMu.Lock()
	defer s.steerMu.Unlock()
	if s.steerQueues == nil {
		s.steerQueues = make(map[string][]string)
	}
	s.steerQueues[chatID] = append(s.steerQueues[chatID], text)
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
	s.queueSteer(chatID, req.Text)
	active := s.activeStreams.get(chatID) != nil
	jsonResponse(w, map[string]any{"ok": true, "active": active}, http.StatusOK)
}
