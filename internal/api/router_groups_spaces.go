package api

import (
	"log/slog"
	"net/http"
	"strings"

	"keryx-server/internal/store"
)

// ---- Bot groups (master bot + members) ----

func (s *Server) handleCreateBotGroup(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Name           string   `json:"name"`
		MasterAgentID  string   `json:"masterAgentId"`
		MemberAgentIDs []string `json:"memberAgentIds"`
		SpaceID        string   `json:"spaceId"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if req.Name == "" || req.MasterAgentID == "" {
		errorResponse(w, "Invalid group (name and masterAgentId required)", http.StatusBadRequest)
		return
	}
	master, err := s.Store.GetAgentForStream(req.MasterAgentID, userID)
	if err != nil {
		errorResponse(w, "Master agent not found or not visible", http.StatusBadRequest)
		return
	}
	members := []string{master.ID}
	for _, id := range req.MemberAgentIDs {
		id = strings.TrimSpace(id)
		if id == "" || id == master.ID {
			continue
		}
		member, merr := s.Store.GetAgentForStream(id, userID)
		if merr != nil {
			errorResponse(w, "Member agent not found or not visible: "+id, http.StatusBadRequest)
			return
		}
		members = append(members, member.ID)
	}
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:   req.Name,
		AgentID: master.ID,
		Kind:    store.ChatKindGroup,
		SpaceID: req.SpaceID,
	}, userID)
	if cErr != nil {
		internalError(w, r, "Failed to create group chat", cErr)
		return
	}
	group, gErr := s.Store.CreateBotGroup(&store.BotGroup{
		Name:          req.Name,
		MasterAgentID: master.ID,
		MemberIDs:     members,
		ChatID:        saved.ID,
	}, userID)
	if gErr != nil {
		errorResponse(w, "Failed to create group", http.StatusBadRequest)
		return
	}
	s.linkGroupChat(saved.ID, userID, group.ID)
	group.ChatID = saved.ID
	auditLog(r, "bot_group.create", group.ID, "master", master.ID, "chat", saved.ID)
	jsonResponse(w, group, http.StatusCreated)
}

func (s *Server) linkGroupChat(chatID, ownerID, groupID string) {
	chat, err := s.Store.GetChat(chatID, ownerID)
	if err != nil {
		slog.Warn("link group chat: failed to load chat", "chat", chatID, "err", err)
		return
	}
	chat.GroupID = groupID
	if _, err := s.Store.SaveChat(chat, ownerID); err != nil {
		slog.Warn("link group chat: failed to save chat", "chat", chatID, "err", err)
	}
}

func (s *Server) handleListBotGroups(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	groups, err := s.Store.ListBotGroups(userID)
	if err != nil {
		internalError(w, r, "Failed to list groups", err)
		return
	}
	if groups == nil {
		groups = []store.BotGroup{}
	}
	jsonResponse(w, groups, http.StatusOK)
}

func (s *Server) handleDeleteBotGroup(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	if err := s.Store.DeleteBotGroup(r.PathValue("id"), userID); err != nil {
		errorResponse(w, "Group not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

// buildGroupPromptSection renders the group-coordination section for a
// group chat: the master bot sees its members and delegates subtasks.
func (s *Server) buildGroupPromptSection(group *store.BotGroup, userID string) string {
	if group == nil || len(group.MemberIDs) == 0 {
		return ""
	}
	agents, err := s.Store.ListEffectiveAgents(userID)
	if err != nil {
		return ""
	}
	byID := map[string]store.Agent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	var b strings.Builder
	b.WriteString("\n\n### Group: " + group.Name + "\nYou are the coordinator (master) of this group. You talk to the user, break the work down, and delegate subtasks to member bots with the delegate tool. Member bots run asynchronously in their own chats; their results are posted back into this conversation. Integrate their results into your final answer.\nMembers:\n")
	for _, id := range group.MemberIDs {
		member, ok := byID[id]
		if !ok {
			continue
		}
		role := "member"
		if id == group.MasterAgentID {
			role = "master (you)"
		}
		desc := strings.TrimSpace(member.Description)
		if len([]rune(desc)) > 120 {
			desc = truncateRunes(desc, 120) + "…"
		}
		b.WriteString("- " + id + " (" + member.Name + ", " + role + "): " + desc + "\n")
	}
	return b.String()
}

// ---- Spaces ----

func (s *Server) handleCreateSpace(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Name string `json:"name"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	space, err := s.Store.CreateSpace(userID, req.Name)
	if err != nil {
		errorResponse(w, "Invalid space (name required and unique per user)", http.StatusBadRequest)
		return
	}
	jsonResponse(w, space, http.StatusCreated)
}

func (s *Server) handleListSpaces(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	spaces, err := s.Store.ListSpaces(userID)
	if err != nil {
		internalError(w, r, "Failed to list spaces", err)
		return
	}
	if spaces == nil {
		spaces = []store.Space{}
	}
	jsonResponse(w, spaces, http.StatusOK)
}

func (s *Server) handleDeleteSpace(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	if err := s.Store.DeleteSpace(r.PathValue("id"), userID); err != nil {
		errorResponse(w, "Space not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}
