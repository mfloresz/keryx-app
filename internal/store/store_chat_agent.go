package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
)

// UpdateChatAgent persists (or clears) the selected agent for a chat.
// agentID empty string clears the selection.
func (s *Store) UpdateChatAgent(chatID, ownerID, agentID string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("agent_id", agentID)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// UpdateChatApprovalMode persists the chat's composer permission choice
// ("ask" | "full"; empty clears back to the agent/default mode).
func (s *Store) UpdateChatApprovalMode(chatID, ownerID, mode string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("approval_mode", mode)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// updateChatPinnedList persists one of the chat's pinned_* JSON columns.
func (s *Store) updateChatPinnedList(chatID, ownerID, field string, list []string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set(field, marshalStringList(list))
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// UpdateChatPinnedPlugins persists the chat's pinned MCP server ids.
func (s *Store) UpdateChatPinnedPlugins(chatID, ownerID string, plugins []string) (*ChatRecord, error) {
	return s.updateChatPinnedList(chatID, ownerID, "pinned_plugins", plugins)
}

// UpdateChatPreset persists the selected model preset for a chat.
// preset empty string clears back to the default.
func (s *Store) UpdateChatPreset(chatID, ownerID, preset string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("preset", preset)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}
