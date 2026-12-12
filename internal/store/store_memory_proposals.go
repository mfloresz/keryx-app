package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Memory proposals: facts a background consolidation pass extracted from a
// conversation, awaiting user review before becoming durable memories
// (agent-sdk-go style — never silently written).

const (
	MemoryProposalPending  = "pending"
	MemoryProposalAccepted = "accepted"
	MemoryProposalRejected = "rejected"
)

// MemoryProposal is a staged user-memory change awaiting user review.
type MemoryProposal struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	AgentID   string `json:"agentId,omitempty"`
	ChatID    string `json:"chatId,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt,omitempty"`
}

func (s *Store) ensureMemoryProposalsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(MemoryProposalsCollection); err == nil {
		if err := s.ensureIndex(existing, "idx_memory_proposals_owner_status", false, "owner, status", ""); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(MemoryProposalsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "content", Required: true, Max: maxUserMemoryChars})
	c.Fields.Add(&core.TextField{Name: "scope_agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "status", Max: 20})
	addSystemDateFields(c)
	c.AddIndex("idx_memory_proposals_owner_status", false, "owner, status", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func proposalFromRecord(r *core.Record) *MemoryProposal {
	return &MemoryProposal{
		ID:        r.Id,
		Content:   r.GetString("content"),
		AgentID:   r.GetString("scope_agent_id"),
		ChatID:    r.GetString("chat_id"),
		Status:    r.GetString("status"),
		CreatedAt: r.GetString("created"),
	}
}

// CreateMemoryProposal records a pending proposal, deduplicated against
// pending proposals and existing memories (same scope).
func (s *Store) CreateMemoryProposal(userID, content, chatID, agentID string) (*MemoryProposal, bool, error) {
	if dup, err := s.App.FindFirstRecordByFilter(
		MemoryProposalsCollection,
		"owner = {:o} && content = {:c} && scope_agent_id = {:a} && status = {:st}",
		dbx.Params{"o": userID, "c": content, "a": agentID, "st": MemoryProposalPending},
	); err == nil && dup != nil {
		return proposalFromRecord(dup), false, nil
	}
	for _, m := range filterMemoriesByScope(mustListMemories(s, userID), agentID) {
		if m.Content == content {
			return nil, false, nil
		}
	}
	collection, err := s.App.FindCollectionByNameOrId(MemoryProposalsCollection)
	if err != nil {
		return nil, false, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", userID)
	record.Set("content", content)
	record.Set("scope_agent_id", agentID)
	record.Set("chat_id", chatID)
	record.Set("status", MemoryProposalPending)
	if err := s.App.Save(record); err != nil {
		return nil, false, err
	}
	return proposalFromRecord(record), true, nil
}

func mustListMemories(s *Store, userID string) []UserMemory {
	all, err := s.ListUserMemories(userID)
	if err != nil {
		return nil
	}
	return all
}

// ListMemoryProposals returns the user's proposals, newest first.
func (s *Store) ListMemoryProposals(userID, status string) ([]MemoryProposal, error) {
	filter := "owner = {:o}"
	params := dbx.Params{"o": userID}
	if status != "" {
		filter += " && status = {:st}"
		params["st"] = status
	}
	records, err := s.App.FindRecordsByFilter(MemoryProposalsCollection, filter, "-created", 100, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]MemoryProposal, 0, len(records))
	for _, r := range records {
		out = append(out, *proposalFromRecord(r))
	}
	return out, nil
}

// ReviewMemoryProposal accepts (promoting to a durable memory) or rejects.
func (s *Store) ReviewMemoryProposal(id, userID string, accept bool) error {
	rec, err := s.App.FindFirstRecordByFilter(
		MemoryProposalsCollection,
		"id = {:id} && owner = {:o}",
		dbx.Params{"id": id, "o": userID},
	)
	if err != nil {
		return ErrNotFound
	}
	if accept {
		if _, err := s.AddUserMemory(userID, rec.GetString("content"), rec.GetString("chat_id"), rec.GetString("scope_agent_id")); err != nil {
			return err
		}
		rec.Set("status", MemoryProposalAccepted)
	} else {
		rec.Set("status", MemoryProposalRejected)
	}
	return s.App.Save(rec)
}
