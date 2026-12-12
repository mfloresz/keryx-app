package api

import (
	"errors"
	"log/slog"
	"net/http"

	"keryx-server/internal/store"
)

// isRequestAdmin reports whether the authenticated user has the admin role.
func (s *Server) isRequestAdmin(r *http.Request) bool {
	role, _ := r.Context().Value(contextKeyUserRole).(string)
	return role == store.RoleAdmin
}

// agentVisibilityError maps store errors to HTTP responses.
func agentErrorResponse(w http.ResponseWriter, err error, fallback string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		errorResponse(w, "Agent not found", http.StatusNotFound)
	case errors.Is(err, store.ErrInvalid):
		errorResponse(w, "Invalid agent data (check lengths: name 1-80, prompt 1-10000)", http.StatusBadRequest)
	case errors.Is(err, store.ErrLimitReached):
		errorResponse(w, "Agent limit reached (50)", http.StatusBadRequest)
	case errors.Is(err, store.ErrForbidden):
		errorResponse(w, "Not allowed", http.StatusForbidden)
	default:
		slog.Error(fallback, "err", err)
		writeError(w, fallback, http.StatusInternalServerError)
	}
}

// canManageAgent reports whether userID may update/delete the record.
// Agents are strictly per-user: only the owner manages an agent — admins
// have no special access to other users' agents.
func canManageAgent(record *store.AgentRecordView, userID string) bool {
	return record.OwnerID == userID && userID != ""
}

// ---- User routes (/api/agents) ----

func (s *Server) handleListAgents(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	agents, err := s.Store.ListAllAgents(userID)
	if err != nil {
		agentErrorResponse(w, err, "Failed to list agents")
		return
	}
	out := make([]agentJSON, 0, len(agents))
	for i := range agents {
		out = append(out, s.agentResponse(&agents[i], userID))
	}
	jsonResponse(w, out, http.StatusOK)
}

func (s *Server) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")
	ag, err := s.Store.GetAgentForStream(id, userID)
	if err != nil {
		agentErrorResponse(w, err, "Failed to get agent")
		return
	}
	jsonResponse(w, s.agentResponse(ag, userID), http.StatusOK)
}

// agentBundleFields is the bundle part of the agent create/update bodies.
// Store.CreateAgent/UpdateAgent validate the values (allowed tools, sizes,
// caps) and reject violations with store.ErrInvalid.
type agentBundleFields struct {
	MCPRestricted  bool     `json:"mcpRestricted"`
	MCPServerIDs   []string `json:"mcpServerIds"`
	Tools          []string `json:"tools"`
	Skills         []string `json:"skills"`
	Knowledge      []string `json:"knowledge"`
	StarterPrompts []string `json:"starterPrompts"`
	ModelID        string   `json:"modelId"`
	Temperature    *float64 `json:"temperature"`
	MaxSteps       int      `json:"maxSteps"`
	ApprovalMode   string   `json:"approvalMode"`
	SpaceID        string   `json:"spaceId"`
}

func (s *Server) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Name         string `json:"name"`
		Description  string `json:"description"`
		SystemPrompt string `json:"systemPrompt"`
		Icon         string `json:"icon"`
		agentBundleFields
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	ag, err := s.Store.CreateAgent(&store.Agent{
		Name:           req.Name,
		Description:    req.Description,
		Icon:           req.Icon,
		SystemPrompt:   req.SystemPrompt,
		MCPRestricted:  req.MCPRestricted,
		MCPServerIDs:   req.MCPServerIDs,
		Tools:          req.Tools,
		Skills:         req.Skills,
		Knowledge:      req.Knowledge,
		StarterPrompts: req.StarterPrompts,
		ModelID:        req.ModelID,
		Temperature:    req.Temperature,
		MaxSteps:       req.MaxSteps,
		ApprovalMode:   req.ApprovalMode,
		SpaceID:        req.SpaceID,
	}, userID)
	if err != nil {
		agentErrorResponse(w, err, "Failed to create agent")
		return
	}
	ag = s.applyAgentDefaults(userID, ag)
	auditLog(r, "agent.create", ag.ID, "owner", userID)
	jsonResponse(w, s.agentResponse(ag, userID), http.StatusCreated)
}

func (s *Server) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")

	record, err := s.Store.GetAgentRecord(id)
	if err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	view := &store.AgentRecordView{
		ID:          record.Id,
		OwnerID:     record.GetString("owner"),
		IsPrincipal: record.GetBool("is_principal"),
	}
	if !canManageAgent(view, userID) {
		errorResponse(w, "Not allowed", http.StatusForbidden)
		return
	}

	var req struct {
		Name string `json:"name"`
		// Description/Icon are pointers so an explicit empty value
		// clears the field while an omitted field keeps the stored one.
		Description  *string `json:"description"`
		SystemPrompt string  `json:"systemPrompt"`
		Icon         *string `json:"icon"`
		// Bundle fields are pointers so an omitted field keeps the stored
		// value while an explicit list (even empty) replaces it.
		MCPRestricted  *bool     `json:"mcpRestricted"`
		MCPServerIDs   *[]string `json:"mcpServerIds"`
		Tools          *[]string `json:"tools"`
		Skills         *[]string `json:"skills"`
		Knowledge      *[]string `json:"knowledge"`
		StarterPrompts *[]string `json:"starterPrompts"`
		ModelID        *string   `json:"modelId"`
		MaxSteps       *int      `json:"maxSteps"`
		ApprovalMode   *string   `json:"approvalMode"`
		SpaceID        *string   `json:"spaceId"`
		// Temperature is a double pointer so an explicit null clears it.
		Temperature **float64 `json:"temperature"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	updated, err := s.Store.UpdateAgent(id, func(cur *store.Agent) (*store.Agent, error) {
		next := *cur
		if req.Name != "" {
			next.Name = req.Name
		}
		if req.Description != nil {
			next.Description = *req.Description
		}
		if req.Icon != nil {
			next.Icon = *req.Icon
		}
		if req.SystemPrompt != "" {
			next.SystemPrompt = req.SystemPrompt
		}
		if req.MCPRestricted != nil {
			next.MCPRestricted = *req.MCPRestricted
		}
		if req.MCPServerIDs != nil {
			next.MCPServerIDs = *req.MCPServerIDs
			if req.MCPRestricted == nil {
				next.MCPRestricted = true
			}
		}
		if req.Tools != nil {
			next.Tools = *req.Tools
		}
		if req.Skills != nil {
			next.Skills = *req.Skills
		}
		if req.Knowledge != nil {
			next.Knowledge = *req.Knowledge
		}
		if req.StarterPrompts != nil {
			next.StarterPrompts = *req.StarterPrompts
		}
		if req.ModelID != nil {
			next.ModelID = *req.ModelID
		}
		if req.MaxSteps != nil {
			next.MaxSteps = *req.MaxSteps
		}
		if req.ApprovalMode != nil {
			next.ApprovalMode = *req.ApprovalMode
		}
		if req.SpaceID != nil {
			next.SpaceID = *req.SpaceID
		}
		if req.Temperature != nil {
			if *req.Temperature == nil {
				next.Temperature = nil
			} else {
				v := **req.Temperature
				next.Temperature = &v
			}
		}
		return &next, nil
	})
	if err != nil {
		agentErrorResponse(w, err, "Failed to update agent")
		return
	}
	auditLog(r, "agent.update", id, "owner", view.OwnerID)
	jsonResponse(w, s.agentResponse(updated, userID), http.StatusOK)
}

func (s *Server) handleDeleteAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")

	record, err := s.Store.GetAgentRecord(id)
	if err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	view := &store.AgentRecordView{
		ID:          record.Id,
		OwnerID:     record.GetString("owner"),
		IsPrincipal: record.GetBool("is_principal"),
	}
	if !canManageAgent(view, userID) {
		errorResponse(w, "Not allowed", http.StatusForbidden)
		return
	}
	if view.IsPrincipal {
		errorResponse(w, "The principal agent cannot be deleted", http.StatusConflict)
		return
	}

	if err := s.Store.DeleteAgent(id); err != nil {
		agentErrorResponse(w, err, "Failed to delete agent")
		return
	}
	auditLog(r, "agent.delete", id, "owner", view.OwnerID)
	jsonResponse(w, map[string]bool{"success": true}, http.StatusOK)
}

func (s *Server) handleDuplicateAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")
	ag, err := s.Store.DuplicateAgent(id, userID)
	if err != nil {
		agentErrorResponse(w, err, "Failed to duplicate agent")
		return
	}
	auditLog(r, "agent.duplicate", id, "new_id", ag.ID, "owner", userID)
	jsonResponse(w, ag, http.StatusCreated)
}

// agentSkillItem is one entry of GET /api/agents/{id}/skills: a skill of
// the agent annotated with its origin and effective state for the caller.
type agentSkillItem struct {
	store.Skill
	Origin string `json:"origin"` // "private" | "assigned"
	Active bool   `json:"active"`
}

// handleListAgentSkills returns the merged skill list of one of the
// caller's agents: its private skills (full record, their owner is the
// caller) and its assigned panel skills, each with origin/Active. Panel
// skills assigned by name but missing/invisible are omitted.
func (s *Server) handleListAgentSkills(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	agentID := r.PathValue("id")
	ag, err := s.Store.GetAgentForStream(agentID, userID)
	if err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	out := []agentSkillItem{}
	seenNames := make(map[string]bool)
	if privates, perr := s.Store.ListSkillsForAgent(agentID); perr == nil {
		for _, sk := range privates {
			active, aerr := s.Store.SkillActiveForUser(userID, &sk)
			out = append(out, agentSkillItem{Skill: sk, Origin: "private", Active: aerr == nil && active})
			seenNames[sk.Name] = true
		}
	}
	// Assigned panel skills are bound by ID (ag.Skills); a private skill
	// with the same name shadows the panel one here too. Listed regardless
	// of active state (the Active flag reports it).
	for _, id := range ag.Skills {
		sk, serr := s.Store.GetSkillByID(id)
		if serr != nil || sk.AgentID != "" {
			continue
		}
		if sk.OwnerID != userID && !sk.Shared {
			continue
		}
		if seenNames[sk.Name] {
			continue
		}
		active, aerr := s.Store.SkillActiveForUser(userID, sk)
		out = append(out, agentSkillItem{Skill: *sk, Origin: "assigned", Active: aerr == nil && active})
		seenNames[sk.Name] = true
	}
	jsonResponse(w, out, http.StatusOK)
}

// handleArchiveAgent archives/unarchives a mate (principal excluded in
// store). Archived agents disappear from lists, delegation and runs.
func (s *Server) handleArchiveAgent(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	id := r.PathValue("id")
	record, err := s.Store.GetAgentRecord(id)
	if err != nil {
		errorResponse(w, "Agent not found", http.StatusNotFound)
		return
	}
	view := &store.AgentRecordView{
		ID:          record.Id,
		OwnerID:     record.GetString("owner"),
		IsPrincipal: record.GetBool("is_principal"),
	}
	if !canManageAgent(view, userID) {
		errorResponse(w, "Not allowed", http.StatusForbidden)
		return
	}
	var req struct {
		Archived bool `json:"archived"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if err := s.Store.SetAgentArchived(id, userID, req.Archived); err != nil {
		if errors.Is(err, store.ErrForbidden) {
			errorResponse(w, "The principal agent cannot be archived", http.StatusConflict)
			return
		}
		agentErrorResponse(w, err, "Failed to archive agent")
		return
	}
	ag, _ := s.Store.GetAgentForStream(id, userID)
	if ag == nil {
		// Archived just now (or otherwise unresolvable for streaming):
		// echo the record with the flag set instead of dereferencing nil.
		all, _ := s.Store.ListAllAgents(userID)
		for i := range all {
			if all[i].ID == id {
				jsonResponse(w, s.agentResponse(&all[i], userID), http.StatusOK)
				return
			}
		}
		ag = &store.Agent{
			ID:       id,
			OwnerID:  record.GetString("owner"),
			Name:     record.GetString("name"),
			Archived: req.Archived,
		}
	}
	jsonResponse(w, s.agentResponse(ag, userID), http.StatusOK)
}
