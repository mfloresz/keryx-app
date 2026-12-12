package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Bot groups (rakazo-style rooms): a master bot coordinates a set of
// member bots in one shared conversation. The group chat's agent_id is
// the master's effective id; members are reached via the delegate tool.

// BotGroup is a team room: a master agent plus member agents sharing a board.
type BotGroup struct {
	ID            string   `json:"id"`
	OwnerID       string   `json:"ownerId,omitempty"`
	Name          string   `json:"name"`
	MasterAgentID string   `json:"masterAgentId"`
	MemberIDs     []string `json:"memberAgentIds,omitempty"`
	ChatID        string   `json:"chatId,omitempty"`
	CreatedAt     string   `json:"createdAt,omitempty"`
}

func (s *Store) ensureBotGroupsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(BotGroupsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(BotGroupsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 120})
	c.Fields.Add(&core.TextField{Name: "master_agent_id", Required: true, Max: 80})
	c.Fields.Add(&core.JSONField{Name: "member_ids"})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	addSystemDateFields(c)
	c.AddIndex("idx_bot_groups_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func groupFromRecord(r *core.Record) *BotGroup {
	return &BotGroup{
		ID:            r.Id,
		OwnerID:       r.GetString("owner"),
		Name:          r.GetString("name"),
		MasterAgentID: r.GetString("master_agent_id"),
		MemberIDs:     recordStringSlice(r, "member_ids"),
		ChatID:        r.GetString("chat_id"),
		CreatedAt:     r.GetString("created"),
	}
}

// CreateBotGroup creates a bot group owned by ownerID.
func (s *Store) CreateBotGroup(g *BotGroup, ownerID string) (*BotGroup, error) {
	if ownerID == "" || g.Name == "" || g.MasterAgentID == "" || len(g.MemberIDs) == 0 {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(BotGroupsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("name", g.Name)
	record.Set("master_agent_id", g.MasterAgentID)
	record.Set("member_ids", jsonFieldString(dedupStrings(g.MemberIDs)))
	record.Set("chat_id", g.ChatID)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return groupFromRecord(record), nil
}

// GetBotGroup returns a bot group by id for its owner.
func (s *Store) GetBotGroup(id, ownerID string) (*BotGroup, error) {
	rec, err := s.App.FindFirstRecordByFilter(
		BotGroupsCollection,
		"id = {:id} && owner = {:o}",
		dbx.Params{"id": id, "o": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return groupFromRecord(rec), nil
}

// ListBotGroups lists the owner's bot groups.
func (s *Store) ListBotGroups(ownerID string) ([]BotGroup, error) {
	records, err := s.App.FindRecordsByFilter(BotGroupsCollection, "owner = {:o}", "-created", 100, 0, dbx.Params{"o": ownerID})
	if err != nil {
		return nil, err
	}
	out := make([]BotGroup, 0, len(records))
	for _, r := range records {
		out = append(out, *groupFromRecord(r))
	}
	return out, nil
}

// DeleteBotGroup deletes a bot group.
func (s *Store) DeleteBotGroup(id, ownerID string) error {
	rec, err := s.App.FindFirstRecordByFilter(
		BotGroupsCollection,
		"id = {:id} && owner = {:o}",
		dbx.Params{"id": id, "o": ownerID},
	)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(rec)
}
