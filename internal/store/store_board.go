package store

import (
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Board items: shared work items inside a bot group (room), with simple
// dependencies (needs = keys or ids that must be done first). Free member
// agents claim ready items via the scheduler tick (see api board tool).

const (
	BoardStateWaiting     = "waiting"
	BoardStateReady       = "ready"
	BoardStateWorking     = "working"
	BoardStateNeedsPerson = "needs_person"
	BoardStateDone        = "done"
	BoardStateFailed      = "failed"
	BoardStateCancelled   = "cancelled"
)

// BoardItem is one shared work item on a team board.
type BoardItem struct {
	ID            string   `json:"id"`
	OwnerID       string   `json:"ownerId,omitempty"`
	GroupID       string   `json:"groupId"`
	Key           string   `json:"key"`
	Title         string   `json:"title"`
	Brief         string   `json:"brief"`
	State         string   `json:"state"`
	HolderAgentID string   `json:"holderAgentId,omitempty"`
	Needs         []string `json:"needs,omitempty"`
	ForAgentID    string   `json:"forAgentId,omitempty"`
	TaskID        string   `json:"taskId,omitempty"`
	CreatedAt     string   `json:"createdAt,omitempty"`
	UpdatedAt     string   `json:"updatedAt,omitempty"`
}

func (s *Store) ensureBoardItemsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(BoardItemsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(BoardItemsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "group_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "item_key", Max: 80})
	c.Fields.Add(&core.TextField{Name: "title", Max: 500})
	c.Fields.Add(&core.TextField{Name: "brief", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "state", Max: 20})
	c.Fields.Add(&core.TextField{Name: "holder_agent_id", Max: 80})
	c.Fields.Add(&core.JSONField{Name: "needs"})
	c.Fields.Add(&core.TextField{Name: "for_agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "task_id", Max: 30})
	addSystemDateFields(c)
	c.AddIndex("idx_board_owner_group", false, "owner, group_id", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func boardItemFromRecord(r *core.Record) *BoardItem {
	return &BoardItem{
		ID:            r.Id,
		OwnerID:       r.GetString("owner"),
		GroupID:       r.GetString("group_id"),
		Key:           r.GetString("item_key"),
		Title:         r.GetString("title"),
		Brief:         r.GetString("brief"),
		State:         r.GetString("state"),
		HolderAgentID: r.GetString("holder_agent_id"),
		Needs:         recordStringSlice(r, "needs"),
		ForAgentID:    r.GetString("for_agent_id"),
		TaskID:        r.GetString("task_id"),
		CreatedAt:     r.GetString("created"),
		UpdatedAt:     r.GetString("updated"),
	}
}

func validBoardState(state string) bool {
	switch state {
	case BoardStateWaiting, BoardStateReady, BoardStateWorking, BoardStateNeedsPerson, BoardStateDone, BoardStateFailed, BoardStateCancelled:
		return true
	}
	return false
}

// boardNeedsSatisfied reports whether every need (key or id) is done.
func boardNeedsSatisfied(needs []string, byKeyOrID map[string]*BoardItem) bool {
	for _, n := range needs {
		it, ok := byKeyOrID[strings.TrimSpace(n)]
		if !ok || it.State != BoardStateDone {
			return false
		}
	}
	return true
}

// RefreshBoardStates recomputes waiting -> ready transitions inside a group
// (needs all done) and persists changes. Returns the refreshed items.
func (s *Store) RefreshBoardStates(ownerID, groupID string) ([]BoardItem, error) {
	items, err := s.ListBoardItems(ownerID, groupID, "")
	if err != nil {
		return nil, err
	}
	byKeyOrID := make(map[string]*BoardItem, len(items)*2)
	for i := range items {
		byKeyOrID[items[i].Key] = &items[i]
		byKeyOrID[items[i].ID] = &items[i]
	}
	for i := range items {
		it := &items[i]
		if it.State != BoardStateWaiting && it.State != BoardStateReady {
			continue
		}
		want := BoardStateWaiting
		if boardNeedsSatisfied(it.Needs, byKeyOrID) {
			want = BoardStateReady
		}
		if want != it.State {
			if uerr := s.UpdateBoardItemState(it.ID, ownerID, want, it.HolderAgentID); uerr == nil {
				it.State = want
			}
		}
	}
	return items, nil
}

// CreateBoardItems inserts board items into a group board.
func (s *Store) CreateBoardItems(ownerID, groupID string, items []BoardItem) ([]BoardItem, error) {
	if ownerID == "" || groupID == "" || len(items) == 0 || len(items) > 15 {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(BoardItemsCollection)
	if err != nil {
		return nil, err
	}
	out := make([]BoardItem, 0, len(items))
	for _, it := range items {
		it.Key = strings.TrimSpace(it.Key)
		it.Title = strings.TrimSpace(it.Title)
		if it.Key == "" || it.Title == "" || len(it.Title) > 500 || len(it.Brief) > 20000 {
			return nil, ErrInvalid
		}
		record := core.NewRecord(collection)
		record.Set("owner", ownerID)
		record.Set("group_id", groupID)
		record.Set("item_key", it.Key)
		record.Set("title", it.Title)
		record.Set("brief", it.Brief)
		record.Set("state", BoardStateWaiting)
		record.Set("needs", jsonFieldString(it.Needs))
		record.Set("for_agent_id", it.ForAgentID)
		if err := s.App.Save(record); err != nil {
			return nil, err
		}
		out = append(out, *boardItemFromRecord(record))
	}
	return out, nil
}

// ListBoardItems lists board items of a group, optionally filtered by state.
func (s *Store) ListBoardItems(ownerID, groupID, state string) ([]BoardItem, error) {
	filter := "owner = {:o} && group_id = {:g}"
	params := dbx.Params{"o": ownerID, "g": groupID}
	if state != "" {
		filter += " && state = {:s}"
		params["s"] = state
	}
	records, err := s.App.FindRecordsByFilter(BoardItemsCollection, filter, "created", 200, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]BoardItem, 0, len(records))
	for _, r := range records {
		out = append(out, *boardItemFromRecord(r))
	}
	return out, nil
}

// GetBoardItem returns one board item owned by ownerID.
func (s *Store) GetBoardItem(id, ownerID string) (*BoardItem, error) {
	record, err := s.App.FindFirstRecordByFilter(BoardItemsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return nil, ErrNotFound
	}
	return boardItemFromRecord(record), nil
}

// UpdateBoardItemState sets a board item's state and holder agent.
func (s *Store) UpdateBoardItemState(id, ownerID, state, holderAgentID string) error {
	if !validBoardState(state) {
		return ErrInvalid
	}
	record, err := s.App.FindFirstRecordByFilter(BoardItemsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	record.Set("state", state)
	if holderAgentID != "" {
		record.Set("holder_agent_id", holderAgentID)
	}
	return s.App.Save(record)
}

// SetBoardItemTask links a board item to its executing task and state.
func (s *Store) SetBoardItemTask(id, ownerID, taskID, state string) error {
	record, err := s.App.FindFirstRecordByFilter(BoardItemsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	if taskID != "" {
		record.Set("task_id", taskID)
	}
	if state != "" && validBoardState(state) {
		record.Set("state", state)
	}
	return s.App.Save(record)
}

// DeleteBoardItem removes a board item.
func (s *Store) DeleteBoardItem(id, ownerID string) error {
	record, err := s.App.FindFirstRecordByFilter(BoardItemsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}

// SetBoardItemStateAndHolder sets state and holder explicitly (holder ""
// clears it — UpdateBoardItemState only ever sets a non-empty holder).
func (s *Store) SetBoardItemStateAndHolder(id, ownerID, state, holderAgentID string) error {
	if !validBoardState(state) {
		return ErrInvalid
	}
	record, err := s.App.FindFirstRecordByFilter(BoardItemsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	record.Set("state", state)
	record.Set("holder_agent_id", holderAgentID)
	return s.App.Save(record)
}

// ListReadyBoardItemsAll returns every ready board item across owners
// (scheduler auto-assignment).
func (s *Store) ListReadyBoardItemsAll() ([]BoardItem, error) {
	records, err := s.App.FindRecordsByFilter(BoardItemsCollection, "state = {:s}", "created", 200, 0, dbx.Params{"s": BoardStateReady})
	if err != nil {
		return nil, err
	}
	out := make([]BoardItem, 0, len(records))
	for _, r := range records {
		out = append(out, *boardItemFromRecord(r))
	}
	return out, nil
}
