package api

import (
	"errors"
	"net/http"

	"keryx-server/internal/store"
)

// Skill proposals API: staged agent-authored skill writes awaiting the
// user's decision in the agent form (approve applies, reject drops).

func (s *Server) handleListSkillProposals(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	agentID := r.PathValue("id")
	if _, err := s.Store.GetAgentForStream(agentID, userID); err != nil {
		// Also allow archived agents' proposals to be reviewed/cleared.
		if _, aerr := s.Store.ListAllAgents(userID); aerr != nil {
			errorResponse(w, "Agent not found", http.StatusNotFound)
			return
		}
		found := false
		if all, lerr := s.Store.ListAllAgents(userID); lerr == nil {
			for _, a := range all {
				if a.ID == agentID {
					found = true
				}
			}
		}
		if !found {
			errorResponse(w, "Agent not found", http.StatusNotFound)
			return
		}
	}
	status := r.URL.Query().Get("status")
	proposals, err := s.Store.ListSkillProposals(userID, agentID, status)
	if err != nil {
		internalError(w, r, "Failed to list skill proposals", err)
		return
	}
	if proposals == nil {
		proposals = []store.SkillProposal{}
	}
	jsonResponse(w, proposals, http.StatusOK)
}

func (s *Server) handleDecideSkillProposal(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	agentID := r.PathValue("id")
	proposalID := r.PathValue("pid")

	proposal, err := s.Store.GetSkillProposal(proposalID, userID)
	if err != nil || proposal.AgentID != agentID {
		errorResponse(w, "Proposal not found", http.StatusNotFound)
		return
	}
	if proposal.Status != store.SkillProposalPending {
		errorResponse(w, "Proposal already decided", http.StatusConflict)
		return
	}
	var req struct {
		Accept *bool `json:"accept"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	if req.Accept == nil {
		// An absent accept must not silently mean "reject".
		errorResponse(w, "Missing accept field", http.StatusBadRequest)
		return
	}
	if !*req.Accept {
		if err := s.Store.DecideSkillProposal(proposalID, userID, store.SkillProposalRejected); err != nil {
			internalError(w, r, "Failed to reject proposal", err)
			return
		}
		auditLog(r, "skill.proposal.reject", proposalID, "agent", agentID, "action", proposal.Action)
		jsonResponse(w, map[string]any{"success": true, "status": store.SkillProposalRejected}, http.StatusOK)
		return
	}

	// Apply the staged change.
	switch proposal.Action {
	case store.SkillProposalCreate:
		if _, err := s.Store.CreateSkill(&store.Skill{
			OwnerID:      userID,
			AgentID:      agentID,
			Name:         proposal.Name,
			Description:  proposal.Description,
			Instructions: proposal.Instructions,
			AllowedTools: proposal.AllowedTools,
			Enabled:      true,
		}); err != nil {
			if errors.Is(err, store.ErrInvalid) {
				errorResponse(w, "Cannot apply proposal (name may already exist for this agent)", http.StatusBadRequest)
				return
			}
			internalError(w, r, "Failed to apply proposal", err)
			return
		}
	case store.SkillProposalUpdate:
		existing, err := s.Store.GetSkillByID(proposal.SkillID)
		if err != nil || existing == nil || existing.AgentID != agentID {
			errorResponse(w, "Cannot apply proposal (skill no longer exists for this agent)", http.StatusBadRequest)
			return
		}
		if _, err := s.Store.UpdateSkill(existing.ID, &store.Skill{
			Name:         proposal.Name,
			Description:  proposal.Description,
			Instructions: proposal.Instructions,
			AllowedTools: proposal.AllowedTools,
			Enabled:      existing.Enabled,
			Shared:       false,
		}); err != nil {
			if errors.Is(err, store.ErrInvalid) {
				errorResponse(w, "Cannot apply proposal (invalid data)", http.StatusBadRequest)
				return
			}
			internalError(w, r, "Failed to apply proposal", err)
			return
		}
	case store.SkillProposalDelete:
		existing, err := s.Store.GetSkillByID(proposal.SkillID)
		if err != nil || existing == nil || existing.AgentID != agentID {
			errorResponse(w, "Cannot apply proposal (skill no longer exists for this agent)", http.StatusBadRequest)
			return
		}
		if err := s.Store.DeleteSkill(existing.ID); err != nil {
			internalError(w, r, "Failed to apply proposal", err)
			return
		}
	default:
		errorResponse(w, "Unknown proposal action", http.StatusBadRequest)
		return
	}
	if err := s.Store.DecideSkillProposal(proposalID, userID, store.SkillProposalApplied); err != nil {
		internalError(w, r, "Failed to record proposal decision", err)
		return
	}
	auditLog(r, "skill.proposal.apply", proposalID, "agent", agentID, "action", proposal.Action)
	jsonResponse(w, map[string]any{"success": true, "status": store.SkillProposalApplied}, http.StatusOK)
}
