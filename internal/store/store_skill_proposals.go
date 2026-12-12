package store

import (
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Skill proposals: staged skill writes authored by an agent (skill_manage
// tool). Nothing applies until the user approves the proposal in the UI
// (agent ficha); applying binds a create/update/delete on a private skill
// of the target agent.

const (
	SkillProposalPending  = "pending"
	SkillProposalApplied  = "applied"
	SkillProposalRejected = "rejected"

	SkillProposalCreate = "create"
	SkillProposalUpdate = "update"
	SkillProposalDelete = "delete"
)

// SkillProposal is a staged skill change awaiting user approval.
type SkillProposal struct {
	ID           string   `json:"id"`
	OwnerID      string   `json:"ownerId,omitempty"`
	AgentID      string   `json:"agentId"` // target agent
	SkillID      string   `json:"skillId,omitempty"`
	Action       string   `json:"action"` // create | update | delete
	Name         string   `json:"name"`
	Description  string   `json:"description"`
	Instructions string   `json:"instructions"`
	AllowedTools []string `json:"allowedTools,omitempty"`
	Warnings     []string `json:"warnings,omitempty"`
	Status       string   `json:"status"`
	CreatedAt    string   `json:"createdAt,omitempty"`
}

func (s *Store) ensureSkillProposalsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(SkillProposalsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(SkillProposalsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "skill_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "action", Max: 20})
	c.Fields.Add(&core.TextField{Name: "name", Max: 120})
	c.Fields.Add(&core.TextField{Name: "description", Max: 500})
	c.Fields.Add(&core.TextField{Name: "instructions", Max: maxLongTextChars})
	c.Fields.Add(&core.JSONField{Name: "allowed_tools"})
	c.Fields.Add(&core.JSONField{Name: "warnings"})
	c.Fields.Add(&core.TextField{Name: "status", Max: 20})
	addSystemDateFields(c)
	c.AddIndex("idx_skill_proposals_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func skillProposalFromRecord(r *core.Record) *SkillProposal {
	return &SkillProposal{
		ID:           r.Id,
		OwnerID:      r.GetString("owner"),
		AgentID:      r.GetString("agent_id"),
		SkillID:      r.GetString("skill_id"),
		Action:       r.GetString("action"),
		Name:         r.GetString("name"),
		Description:  r.GetString("description"),
		Instructions: r.GetString("instructions"),
		AllowedTools: recordStringSlice(r, "allowed_tools"),
		Warnings:     recordStringSlice(r, "warnings"),
		Status:       r.GetString("status"),
		CreatedAt:    r.GetString("created"),
	}
}

// CreateSkillProposal stages a skill change for ownerID.
func (s *Store) CreateSkillProposal(p *SkillProposal, ownerID string) (*SkillProposal, error) {
	p.Name = strings.TrimSpace(p.Name)
	if ownerID == "" || p.AgentID == "" {
		return nil, ErrInvalid
	}
	switch p.Action {
	case SkillProposalCreate, SkillProposalUpdate, SkillProposalDelete:
	default:
		return nil, ErrInvalid
	}
	if p.Action != SkillProposalDelete && (p.Name == "" || strings.TrimSpace(p.Instructions) == "") {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(SkillProposalsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("agent_id", p.AgentID)
	record.Set("skill_id", p.SkillID)
	record.Set("action", p.Action)
	record.Set("name", p.Name)
	record.Set("description", strings.TrimSpace(p.Description))
	record.Set("instructions", p.Instructions)
	record.Set("allowed_tools", jsonFieldString(p.AllowedTools))
	record.Set("warnings", jsonFieldString(p.Warnings))
	record.Set("status", SkillProposalPending)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return skillProposalFromRecord(record), nil
}

// ListSkillProposals lists proposals filtered by agent and status.
func (s *Store) ListSkillProposals(ownerID, agentID, status string) ([]SkillProposal, error) {
	filter := "owner = {:o} && agent_id = {:a}"
	params := dbx.Params{"o": ownerID, "a": agentID}
	if status != "" {
		filter += " && status = {:s}"
		params["s"] = status
	}
	records, err := s.App.FindRecordsByFilter(SkillProposalsCollection, filter, "-created", 100, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]SkillProposal, 0, len(records))
	for _, r := range records {
		out = append(out, *skillProposalFromRecord(r))
	}
	return out, nil
}

// GetSkillProposal returns one proposal by id for its owner.
func (s *Store) GetSkillProposal(id, ownerID string) (*SkillProposal, error) {
	record, err := s.App.FindFirstRecordByFilter(SkillProposalsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return nil, ErrNotFound
	}
	return skillProposalFromRecord(record), nil
}

// DecideSkillProposal records a proposal's decision (applied or rejected).
func (s *Store) DecideSkillProposal(id, ownerID, status string) error {
	if status != SkillProposalApplied && status != SkillProposalRejected {
		return ErrInvalid
	}
	record, err := s.App.FindFirstRecordByFilter(SkillProposalsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	record.Set("status", status)
	return s.App.Save(record)
}

// DeleteSkillProposal removes a proposal.
func (s *Store) DeleteSkillProposal(id, ownerID string) error {
	record, err := s.App.FindFirstRecordByFilter(SkillProposalsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}
