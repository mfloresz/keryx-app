package store

import (
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Waits: condition waits an agent sets on its own chat (wait_until tool).
// Kinds: timer (after_minutes), url (fetch contains substring), task
// (a task id reaches a terminal state). The scheduler tick evaluates
// pending waits; a satisfied wait wakes the agent in its chat with a
// follow-up task carrying the note.

const (
	WaitKindTimer = "timer"
	WaitKindURL   = "url"
	WaitKindTask  = "task"

	WaitStatusPending   = "pending"
	WaitStatusDone      = "done"
	WaitStatusCancelled = "cancelled"
)

// Wait is a pending agent wait (timer, URL content or task completion).
type Wait struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId,omitempty"`
	AgentID   string `json:"agentId"`
	ChatID    string `json:"chatId"`
	Kind      string `json:"kind"`
	Params    string `json:"params"` // JSON per kind
	Note      string `json:"note,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt,omitempty"`
}

func (s *Store) ensureWaitsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(WaitsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(WaitsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "kind", Max: 20})
	c.Fields.Add(&core.TextField{Name: "params", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "note", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "status", Max: 20})
	addSystemDateFields(c)
	c.AddIndex("idx_waits_owner_status", false, "owner, status", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func waitFromRecord(r *core.Record) *Wait {
	return &Wait{
		ID:        r.Id,
		OwnerID:   r.GetString("owner"),
		AgentID:   r.GetString("agent_id"),
		ChatID:    r.GetString("chat_id"),
		Kind:      r.GetString("kind"),
		Params:    r.GetString("params"),
		Note:      r.GetString("note"),
		Status:    r.GetString("status"),
		CreatedAt: r.GetString("created"),
	}
}

// CreateWait registers a new wait for ownerID.
func (s *Store) CreateWait(w *Wait, ownerID string) (*Wait, error) {
	switch w.Kind {
	case WaitKindTimer, WaitKindURL, WaitKindTask:
	default:
		return nil, ErrInvalid
	}
	if ownerID == "" || w.ChatID == "" || strings.TrimSpace(w.Params) == "" {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(WaitsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("agent_id", w.AgentID)
	record.Set("chat_id", w.ChatID)
	record.Set("kind", w.Kind)
	record.Set("params", w.Params)
	record.Set("note", w.Note)
	record.Set("status", WaitStatusPending)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return waitFromRecord(record), nil
}

// ListWaits lists waits filtered by agent and status.
func (s *Store) ListWaits(ownerID, agentID, status string) ([]Wait, error) {
	filter := "owner = {:o}"
	params := dbx.Params{"o": ownerID}
	if agentID != "" {
		filter += " && agent_id = {:a}"
		params["a"] = agentID
	}
	if status != "" {
		filter += " && status = {:s}"
		params["s"] = status
	}
	records, err := s.App.FindRecordsByFilter(WaitsCollection, filter, "-created", 100, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]Wait, 0, len(records))
	for _, r := range records {
		out = append(out, *waitFromRecord(r))
	}
	return out, nil
}

// GetWait returns one wait by id for its owner.
func (s *Store) GetWait(id, ownerID string) (*Wait, error) {
	record, err := s.App.FindFirstRecordByFilter(WaitsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return nil, ErrNotFound
	}
	return waitFromRecord(record), nil
}

// SetWaitStatus updates a wait's status.
func (s *Store) SetWaitStatus(id, ownerID, status string) error {
	record, err := s.App.FindFirstRecordByFilter(WaitsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	record.Set("status", status)
	return s.App.Save(record)
}

// ListPendingWaits returns every pending wait across owners (scheduler).
func (s *Store) ListPendingWaits() ([]Wait, error) {
	records, err := s.App.FindRecordsByFilter(WaitsCollection, "status = {:s}", "+created", 200, 0, dbx.Params{"s": WaitStatusPending})
	if err != nil {
		return nil, err
	}
	out := make([]Wait, 0, len(records))
	for _, r := range records {
		out = append(out, *waitFromRecord(r))
	}
	return out, nil
}
