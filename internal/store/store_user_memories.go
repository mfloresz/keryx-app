package store

import (
	"cmp"
	"log/slog"
	"slices"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Durable per-user memories: facts/preferences the agent keeps across
// chats. Written through the remember tool (approval-gated in interactive
// runs), injected into the system prompt, and deletable by the user.

const (
	maxUserMemories       = 200
	maxUserMemoryChars    = 2000
	userMemoryPromptChars = 8000
)

// UserMemory is a durable fact/preference remembered for a user.
type UserMemory struct {
	ID      string `json:"id"`
	Content string `json:"content"`
	ChatID  string `json:"chatId,omitempty"`
	// AgentID scopes the memory to one bot ("" = global user memory).
	AgentID   string `json:"agentId,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
}

func (s *Store) ensureUserMemoriesCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UserMemoriesCollection); err == nil {
		if err := s.ensureField(existing, &core.TextField{Name: "scope_agent_id", Max: 80}); err != nil {
			return nil, err
		}
		if err := s.ensureIndex(existing, "idx_user_memories_owner_created", false, "owner, created", ""); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(UserMemoriesCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "content", Required: true, Max: maxUserMemoryChars})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "scope_agent_id", Max: 80})
	addSystemDateFields(c)
	c.AddIndex("idx_user_memories_owner_created", false, "owner, created", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func userMemoryFromRecord(r *core.Record) UserMemory {
	return UserMemory{
		ID:        r.Id,
		Content:   r.GetString("content"),
		ChatID:    r.GetString("chat_id"),
		AgentID:   r.GetString("scope_agent_id"),
		CreatedAt: r.GetString("created"),
	}
}

// ListUserMemories returns the user's memories, oldest first.
func (s *Store) ListUserMemories(userID string) ([]UserMemory, error) {
	records, err := s.App.FindRecordsByFilter(
		UserMemoriesCollection, "owner = {:o}", "created", 0, 0,
		dbx.Params{"o": userID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]UserMemory, 0, len(records))
	for _, r := range records {
		out = append(out, userMemoryFromRecord(r))
	}
	return out, nil
}

// AddUserMemory stores one memory (deduplicated by exact content+scope,
// capped per user: oldest memories are dropped beyond the cap). agentID
// scopes the memory to one bot; "" means global user memory.
func (s *Store) AddUserMemory(userID, content, chatID, agentID string) (*UserMemory, error) {
	content = strings.TrimSpace(content)
	if userID == "" || content == "" || len(content) > maxUserMemoryChars {
		return nil, ErrInvalid
	}
	existing, err := s.App.FindFirstRecordByFilter(
		UserMemoriesCollection,
		"owner = {:o} && content = {:c} && scope_agent_id = {:a}",
		dbx.Params{"o": userID, "c": content, "a": agentID},
	)
	if err == nil && existing != nil {
		m := userMemoryFromRecord(existing)
		return &m, nil
	}
	collection, err := s.App.FindCollectionByNameOrId(UserMemoriesCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", userID)
	record.Set("content", content)
	record.Set("chat_id", chatID)
	record.Set("scope_agent_id", agentID)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	// Trim oldest beyond the cap.
	all, lerr := s.ListUserMemories(userID)
	if lerr != nil {
		slog.Warn("user memories: failed to list for trim", "err", lerr, "user", userID)
	} else if len(all) > maxUserMemories {
		for _, old := range all[:len(all)-maxUserMemories] {
			if derr := s.DeleteUserMemory(old.ID, userID); derr != nil {
				slog.Warn("user memories: failed to trim oldest", "err", derr, "memory", old.ID)
			}
		}
	}
	m := userMemoryFromRecord(record)
	return &m, nil
}

// DeleteUserMemory deletes one remembered fact for its owner.
func (s *Store) DeleteUserMemory(id, userID string) error {
	rec, err := s.App.FindFirstRecordByFilter(
		UserMemoriesCollection,
		"id = {:id} && owner = {:o}",
		dbx.Params{"id": id, "o": userID},
	)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(rec)
}

// SearchUserMemories ranks memories by lexical overlap with query,
// considering global memories plus those scoped to agentID.
func (s *Store) SearchUserMemories(userID, query, agentID string) ([]UserMemory, error) {
	all, err := s.ListUserMemories(userID)
	if err != nil {
		return nil, err
	}
	all = filterMemoriesByScope(all, agentID)
	terms := map[string]bool{}
	for t := range strings.FieldsSeq(strings.ToLower(query)) {
		terms[strings.Trim(t, ".,;:!?\"'()[]{}")] = true
	}
	type scored struct {
		mem   UserMemory
		score int
	}
	var hits []scored
	for _, m := range all {
		low := strings.ToLower(m.Content)
		score := 0
		for t := range terms {
			if t != "" && strings.Contains(low, t) {
				score++
			}
		}
		if score > 0 {
			hits = append(hits, scored{m, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b scored) int { return cmp.Compare(b.score, a.score) })
	out := make([]UserMemory, 0, len(hits))
	for _, h := range hits {
		out = append(out, h.mem)
	}
	return out, nil
}

func filterMemoriesByScope(all []UserMemory, agentID string) []UserMemory {
	out := all[:0]
	for _, m := range all {
		if m.AgentID == "" || m.AgentID == agentID {
			out = append(out, m)
		}
	}
	return out
}

// UserMemoryPromptSection renders the user's memories (global + this
// bot's) for prompt injection within a character budget (newest kept
// when trimming).
func (s *Store) UserMemoryPromptSection(userID, agentID string) string {
	all, err := s.ListUserMemories(userID)
	if err != nil || len(all) == 0 {
		return ""
	}
	all = filterMemoriesByScope(all, agentID)
	if len(all) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n### User memory\nDurable facts and preferences the user asked you (in earlier chats) to remember:\n")
	used := 0
	for _, a := range slices.Backward(all) {
		line := "- " + a.Content + "\n"
		if used+len(line) > userMemoryPromptChars {
			continue
		}
		used += len(line)
		b.WriteString(line)
	}
	if used == 0 {
		return ""
	}
	return b.String()
}
