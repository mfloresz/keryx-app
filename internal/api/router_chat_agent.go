package api

import (
	"net/http"
	"strings"
)

// handleUpdateChatAgent persists (or clears) the agent selection for a chat.
// Body: {"agentId": string|null}. Owner-only, same pattern as visibility/title.
func (s *Server) handleUpdateChatAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		AgentID *string `json:"agentId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	agentID := ""
	if req.AgentID != nil {
		agentID = *req.AgentID
		if agentID != "" {
			// Validate the agent is visible to the chat owner before persisting.
			if _, err := s.Store.GetAgentForStream(agentID, userID); err != nil {
				errorResponse(w, "Agent not found or not visible", http.StatusBadRequest)
				return
			}
		}
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.UpdateChatAgent(chatID, userID, agentID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]any{"success": true, "agentId": chat.AgentID}, http.StatusOK)
}

// handleUpdateChatPreset persists the model preset selection for a chat.
// Body: {"preset": string}. Owner-only, same pattern as agent/title.
func (s *Server) handleUpdateChatPreset(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		Preset string `json:"preset"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Preset != "" {
		if _, err := s.Store.GetModelPreset(req.Preset); err != nil {
			errorResponse(w, "Invalid preset", http.StatusBadRequest)
			return
		}
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.UpdateChatPreset(chatID, userID, req.Preset)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]any{"success": true, "preset": chat.Preset}, http.StatusOK)
}

// handleUpdateChatApprovalMode persists the chat's composer permission
// choice. Body: {"approvalMode": "ask"|"full"|""}. Owner-only, same
// pattern as preset/agent. Empty clears back to unset (agent/default).
func (s *Server) handleUpdateChatApprovalMode(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		ApprovalMode string `json:"approvalMode"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	mode := strings.TrimSpace(req.ApprovalMode)
	switch mode {
	case "", "ask", "full":
	default:
		errorResponse(w, "Invalid approval mode", http.StatusBadRequest)
		return
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.UpdateChatApprovalMode(chatID, userID, mode)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]any{"success": true, "approvalMode": chat.ApprovalMode}, http.StatusOK)
}

// normalizePinnedList trims entries, drops empties and duplicates.
func normalizePinnedList(list []string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, item := range list {
		item = strings.TrimSpace(item)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
	}
	return out
}

// handleUpdateChatPinnedPlugins persists the chat's pinned MCP server ids.
// Body: {"pinnedPlugins": string[]}. Owner-only, same pattern as preset.
func (s *Server) handleUpdateChatPinnedPlugins(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		PinnedPlugins []string `json:"pinnedPlugins"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	pinned := normalizePinnedList(req.PinnedPlugins)

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.UpdateChatPinnedPlugins(chatID, userID, pinned)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]any{"success": true, "pinnedPlugins": chat.PinnedPlugins}, http.StatusOK)
}

// handleUpdateChatProject persists (or clears) the project workspace
// attached to a chat. Body: {"projectId": string|null}. Owner-only, same
// pattern as agent/preset. A non-empty projectId must be owned by the user.
func (s *Server) handleUpdateChatProject(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	chatID := r.PathValue("id")

	var req struct {
		ProjectID *string `json:"projectId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	projectID := ""
	if req.ProjectID != nil {
		projectID = *req.ProjectID
		if projectID != "" {
			if _, err := s.Store.GetProjectForOwner(projectID, userID); err != nil {
				errorResponse(w, "Project not found", http.StatusBadRequest)
				return
			}
		}
	}

	unlock := s.lockChat(chatID)
	defer unlock()

	chat, err := s.Store.UpdateChatProject(chatID, userID, projectID)
	if err != nil {
		errorResponse(w, "Chat not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]any{"success": true, "projectId": chat.ProjectID}, http.StatusOK)
}
