package store

import (
	"log/slog"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Personal spaces (rakazo-style): a lightweight partition of one user's
// chats, agents and tasks. Membership/sharing is out of scope — spaces
// belong to their owner only, like rakazo's personal spaces.

// Space is a shared skill space whose granted skills are available to member agents.
type Space struct {
	ID        string `json:"id"`
	OwnerID   string `json:"ownerId,omitempty"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt,omitempty"`
}

func (s *Store) ensureSpacesCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(SpacesCollection); err == nil {
		s.ensureIndexBestEffort(existing, "idx_spaces_owner_name", true, "owner, name", "")
		return existing, nil
	}
	c := core.NewBaseCollection(SpacesCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 80})
	addSystemDateFields(c)
	c.AddIndex("idx_spaces_owner_name", true, "owner, name", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func spaceFromRecord(r *core.Record) *Space {
	return &Space{ID: r.Id, OwnerID: r.GetString("owner"), Name: r.GetString("name"), CreatedAt: r.GetString("created")}
}

// CreateSpace creates a space for ownerID.
func (s *Store) CreateSpace(ownerID, name string) (*Space, error) {
	name = strings.TrimSpace(name)
	if ownerID == "" || name == "" || len(name) > 80 {
		return nil, ErrInvalid
	}
	if _, err := s.App.FindFirstRecordByFilter(SpacesCollection, "owner = {:o} && name = {:n}", dbx.Params{"o": ownerID, "n": name}); err == nil {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(SpacesCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("name", name)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return spaceFromRecord(record), nil
}

// ListSpaces lists the owner's spaces.
func (s *Store) ListSpaces(ownerID string) ([]Space, error) {
	records, err := s.App.FindRecordsByFilter(SpacesCollection, "owner = {:o}", "created", 100, 0, dbx.Params{"o": ownerID})
	if err != nil {
		return nil, err
	}
	out := make([]Space, 0, len(records))
	for _, r := range records {
		out = append(out, *spaceFromRecord(r))
	}
	return out, nil
}

// DeleteSpace removes the space and unassigns its chats and user agents
// (they fall back to the default, unscoped bucket).
func (s *Store) DeleteSpace(id, ownerID string) error {
	rec, err := s.App.FindFirstRecordByFilter(SpacesCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	chats, err := s.App.FindRecordsByFilter(ChatsCollection, "owner = {:o} && space_id = {:s}", "", 0, 0, dbx.Params{"o": ownerID, "s": id})
	if err != nil {
		slog.Warn("delete space: failed to list chats to unassign", "err", err, "space", id, "owner", ownerID)
	} else {
		for _, chat := range chats {
			chat.Set("space_id", "")
			if err := s.App.Save(chat); err != nil {
				slog.Warn("delete space: failed to unassign chat", "err", err, "space", id, "chat", chat.Id)
			}
		}
	}
	agents, err := s.App.FindRecordsByFilter(AgentsCollection, "owner = {:o} && space_id = {:s}", "", 0, 0, dbx.Params{"o": ownerID, "s": id})
	if err != nil {
		slog.Warn("delete space: failed to list agents to unassign", "err", err, "space", id, "owner", ownerID)
	} else {
		for _, agent := range agents {
			agent.Set("space_id", "")
			if err := s.App.Save(agent); err != nil {
				slog.Warn("delete space: failed to unassign agent", "err", err, "space", id, "agent", agent.Id)
			}
		}
	}
	return s.App.Delete(rec)
}
