package api

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// Board tools (modeled on OpenMausBot's team board): shared work items in
// a room (group) with simple dependencies. Ready items are claimed by the
// scheduler: a free member agent (or the item's `for` agent) gets a task
// in its own chat; settling marks the item done/failed and unblocks
// dependents. Membership authority: the run agent must belong to the
// room, or be the principal.

const boardAddInputSchema = `{
  "type": "object",
  "properties": {
    "group_id": {"type": "string", "description": "Room (group) id from list_rooms. Defaults to the current chat's group."},
    "items": {
      "type": "array",
      "maxItems": 15,
      "description": "Work items to add. Each runs on its own thread when ready.",
      "items": {
        "type": "object",
        "properties": {
          "key": {"type": "string", "description": "Short key other items reference in needs"},
          "title": {"type": "string", "description": "Item title (max 120 chars)"},
          "brief": {"type": "string", "description": "What to do and what done means (complete, self-contained)"},
          "needs": {"type": "array", "items": {"type": "string"}, "description": "Keys or ids of items that must finish first"},
          "for": {"type": "string", "description": "Optional agent id to assign this item to (default: first free member)"}
        },
        "required": ["key", "title"]
      }
    },
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["items"]
}`

const boardListInputSchema = `{
  "type": "object",
  "properties": {
    "group_id": {"type": "string", "description": "Room id (defaults to current chat's group)"},
    "state": {"type": "string", "enum": ["waiting", "ready", "working", "needs_person", "done", "failed", "cancelled"], "description": "Optional state filter"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const boardUpdateInputSchema = `{
  "type": "object",
  "properties": {
    "item_id": {"type": "string", "description": "Board item id from board_list"},
    "state": {"type": "string", "enum": ["waiting", "ready", "working", "needs_person", "done", "failed", "cancelled"], "description": "New state. 'working' without a holder claims the item for you."},
    "holder_agent_id": {"type": "string", "description": "Optional agent id to hold the item"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["item_id"]
}`

func buildBoardToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "board_add", Description: "Split work into board items in a room, each on its own thread when ready; free member bots take the ready ones automatically. items need keys + titles; needs lists keys that must finish first. Member agents (or the principal) only.", InputSchema: boardAddInputSchema},
		{Name: "board_list", Description: "List a room's board items: state, holder, needs. Refreshes waiting->ready transitions first.", InputSchema: boardListInputSchema},
		{Name: "board_update", Description: "Update one board item's state (waiting/ready/working/needs_person/done/failed/cancelled) and optionally its holder. 'working' without a holder claims it for you.", InputSchema: boardUpdateInputSchema},
	}
}

// boardGroupForRun resolves the target group (explicit id or the current
// chat's group) and enforces membership/principal authority.
func (s *Server) boardGroupForRun(p *chatRunParams, runAg *store.Agent, groupID string) (*store.BotGroup, string) {
	groupID = strings.TrimSpace(groupID)
	if groupID == "" {
		if chat, cerr := s.Store.GetChat(p.chatID, p.userID); cerr == nil && chat != nil {
			groupID = chat.GroupID
		}
	}
	if groupID == "" {
		return nil, "board: no group_id given and this chat is not in a room (see list_rooms)"
	}
	group, err := s.Store.GetBotGroup(groupID, p.userID)
	if err != nil || group == nil {
		return nil, "board: room not found (see list_rooms)"
	}
	if !runAg.IsPrincipal {
		member := false
		for _, id := range group.MemberIDs {
			if id == runAg.ID {
				member = true
			}
		}
		if !member {
			return nil, "board: you are not a member of that room"
		}
	}
	return group, ""
}

func boardItemLine(it *store.BoardItem) string {
	if it == nil {
		return "(board item unavailable)"
	}
	holder := it.HolderAgentID
	if holder == "" {
		holder = "-"
	}
	needs := "-"
	if len(it.Needs) > 0 {
		needs = strings.Join(it.Needs, ",")
	}
	return fmt.Sprintf("- [%s] %s (%s) holder=%s needs=%s task=%s", it.State, it.Title, it.Key, holder, needs, it.TaskID)
}

type boardAddInput struct {
	GroupID string `json:"group_id"`
	Items   []struct {
		Key   string   `json:"key"`
		Title string   `json:"title"`
		Brief string   `json:"brief"`
		Needs []string `json:"needs"`
		For   string   `json:"for"`
	} `json:"items"`
}

func (s *Server) execBoardAddTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params boardAddInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid board_add params: %w", err)
	}
	group, refuse := s.boardGroupForRun(p, runAg, params.GroupID)
	if refuse != "" {
		return refuse, nil
	}
	items := make([]store.BoardItem, 0, len(params.Items))
	for _, it := range params.Items {
		items = append(items, store.BoardItem{
			Key: it.Key, Title: it.Title, Brief: it.Brief, Needs: it.Needs, ForAgentID: strings.TrimSpace(it.For),
		})
	}
	created, err := s.Store.CreateBoardItems(p.userID, group.ID, items)
	if err != nil {
		return "board_add: invalid items (1-15, each needs key + title, brief max 20000)", nil
	}
	if _, err := s.Store.RefreshBoardStates(p.userID, group.ID); err == nil {
		s.assignReadyBoardItems()
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Added %d item(s) to room %q:\n", len(created), group.Name)
	if refreshed, rerr := s.Store.ListBoardItems(p.userID, group.ID, ""); rerr == nil {
		for _, it := range refreshed {
			for _, c := range created {
				if it.ID == c.ID {
					b.WriteString(boardItemLine(&it) + "\n")
				}
			}
		}
	}
	b.WriteString("Ready items are being assigned to free member bots now; results come back to the room chat.")
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execBoardListTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		GroupID string `json:"group_id"`
		State   string `json:"state"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &params); err != nil {
			return "", fmt.Errorf("invalid board_list params: %w", err)
		}
	}
	group, refuse := s.boardGroupForRun(p, runAg, params.GroupID)
	if refuse != "" {
		return refuse, nil
	}
	items, err := s.Store.RefreshBoardStates(p.userID, group.ID)
	if err != nil {
		return "", fmt.Errorf("board_list: %w", err)
	}
	state := strings.TrimSpace(params.State)
	var b strings.Builder
	for i := range items {
		if state != "" && items[i].State != state {
			continue
		}
		b.WriteString(boardItemLine(&items[i]) + "\n")
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "No board items in that state in this room.", nil
	}
	return out, nil
}

func (s *Server) execBoardUpdateTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		ItemID        string `json:"item_id"`
		State         string `json:"state"`
		HolderAgentID string `json:"holder_agent_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid board_update params: %w", err)
	}
	item, err := s.Store.GetBoardItem(strings.TrimSpace(params.ItemID), p.userID)
	if err != nil || item == nil {
		return "board_update: item not found", nil
	}
	group, err := s.Store.GetBotGroup(item.GroupID, p.userID)
	if err != nil || group == nil {
		return "board_update: room not found", nil
	}
	if _, refuse := s.boardGroupForRun(p, runAg, group.ID); refuse != "" {
		return refuse, nil
	}
	state := strings.TrimSpace(params.State)
	if state == "" {
		state = item.State
	}
	holder := strings.TrimSpace(params.HolderAgentID)
	if holder == "" {
		holder = item.HolderAgentID
	}
	if state == store.BoardStateWorking && holder == "" {
		holder = runAg.ID
	}
	if err := s.Store.SetBoardItemStateAndHolder(item.ID, p.userID, state, holder); err != nil {
		slog.Warn("board_update: failed to set state", "item", item.ID, "err", err)
		return "board_update: invalid state", nil
	}
	if _, rerr := s.Store.RefreshBoardStates(p.userID, group.ID); rerr == nil {
		s.assignReadyBoardItems()
	} else {
		slog.Warn("board_update: failed to refresh board states", "group", group.ID, "err", rerr)
	}
	updated, uerr := s.Store.GetBoardItem(item.ID, p.userID)
	if uerr != nil || updated == nil {
		slog.Warn("board_update: failed to reload item", "item", item.ID, "err", uerr)
		return fmt.Sprintf("board item %s updated (state=%s)", item.Key, state), nil
	}
	return boardItemLine(updated), nil
}

// assignReadyBoardItems claims ready items for member agents and spawns
// their tasks (parent = room chat, so results wake the master there).
// Called from the scheduler tick and after board mutations.
func (s *Server) assignReadyBoardItems() {
	ready, err := s.Store.ListReadyBoardItemsAll()
	if err != nil || len(ready) == 0 {
		return
	}
	// Refresh dependencies first (items may have become ready).
	groupsSeen := map[string]bool{}
	for _, it := range ready {
		key := it.OwnerID + "|" + it.GroupID
		if !groupsSeen[key] {
			groupsSeen[key] = true
			if _, rerr := s.Store.RefreshBoardStates(it.OwnerID, it.GroupID); rerr != nil {
				slog.Warn("board: failed to refresh states", "group", it.GroupID, "err", rerr)
			}
		}
	}
	ready, err = s.Store.ListReadyBoardItemsAll()
	if err != nil {
		return
	}
	for _, item := range ready {
		if item.HolderAgentID != "" || item.TaskID != "" {
			continue
		}
		group, gerr := s.Store.GetBotGroup(item.GroupID, item.OwnerID)
		if gerr != nil || group == nil {
			continue
		}
		target := s.boardTargetAgent(item.OwnerID, group, &item)
		if target == nil {
			continue
		}
		// Claim first so a concurrent tick/tool cannot double-spawn.
		if cerr := s.Store.SetBoardItemStateAndHolder(item.ID, item.OwnerID, store.BoardStateWorking, target.ID); cerr != nil {
			continue
		}
		chat, _ := s.Store.GetChat(group.ChatID, item.OwnerID)
		projectID := ""
		if chat != nil {
			projectID = chat.ProjectID
		}
		p2 := &chatRunParams{
			chatID:    group.ChatID,
			userID:    item.OwnerID,
			agentID:   group.MasterAgentID,
			projectID: projectID,
		}
		prompt := fmt.Sprintf("Board item %s: %s\n\n%s", item.Key, item.Title, item.Brief)
		if strings.TrimSpace(item.Brief) == "" {
			prompt = fmt.Sprintf("Board item %s: %s", item.Key, item.Title)
		}
		taskID, _, soft := s.spawnChildTask(p2, target, prompt, spawnOpts{
			BoardItemID:  item.ID,
			ParentChatID: group.ChatID,
			Title:        item.Title,
		})
		if soft != "" {
			if rerr := s.Store.SetBoardItemStateAndHolder(item.ID, item.OwnerID, store.BoardStateReady, ""); rerr != nil {
				slog.Warn("board: failed to release claimed item", "item", item.ID, "err", rerr)
			}
			continue
		}
		if terr := s.Store.SetBoardItemTask(item.ID, item.OwnerID, taskID, store.BoardStateWorking); terr != nil {
			slog.Warn("board: failed to link task to item", "item", item.ID, "task", taskID, "err", terr)
		}
	}
}

func (s *Server) boardTargetAgent(ownerID string, group *store.BotGroup, item *store.BoardItem) *store.Agent {
	if item.ForAgentID != "" {
		if ag, err := s.Store.GetAgentForStream(item.ForAgentID, ownerID); err == nil && ag != nil {
			return ag
		}
		return nil
	}
	// First free member: prefer non-master members in listed order, then master.
	ordered := append([]string{}, group.MemberIDs...)
	// Stable rotation: members are stored master-first; rotate master last.
	var candidates []string
	for _, id := range ordered {
		if id != group.MasterAgentID {
			candidates = append(candidates, id)
		}
	}
	candidates = append(candidates, group.MasterAgentID)
	for _, id := range candidates {
		if ag, err := s.Store.GetAgentForStream(id, ownerID); err == nil && ag != nil {
			return ag
		}
	}
	return nil
}

// settleBoardItemTask updates a board item from its task outcome and
// unblocks dependents (called from runTaskExecution settlement).
func (s *Server) settleBoardItemTask(task *store.AgentTask, status string) {
	if task.BoardItemID == "" {
		return
	}
	item, err := s.Store.GetBoardItem(task.BoardItemID, task.OwnerID)
	if err != nil || item == nil {
		return
	}
	switch status {
	case store.TaskStatusSucceeded:
		if err := s.Store.SetBoardItemStateAndHolder(item.ID, task.OwnerID, store.BoardStateDone, item.HolderAgentID); err != nil {
			slog.Warn("board: failed to settle item done", "item", item.ID, "err", err)
		}
	case store.TaskStatusFailed, store.TaskStatusInterrupted:
		if err := s.Store.SetBoardItemStateAndHolder(item.ID, task.OwnerID, store.BoardStateFailed, item.HolderAgentID); err != nil {
			slog.Warn("board: failed to settle item failed", "item", item.ID, "err", err)
		}
	case store.TaskStatusCancelled:
		if err := s.Store.SetBoardItemStateAndHolder(item.ID, task.OwnerID, store.BoardStateReady, ""); err != nil {
			slog.Warn("board: failed to release cancelled item", "item", item.ID, "err", err)
		}
		return
	default:
		return
	}
	if _, err := s.Store.RefreshBoardStates(task.OwnerID, item.GroupID); err != nil {
		slog.Warn("board: failed to refresh states after settle", "group", item.GroupID, "err", err)
	}
	s.assignReadyBoardItems()
}
