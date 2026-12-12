package store

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// ListChats returns the owner's open chats for list views (newest first).
func (s *Store) ListChats(ownerID string) ([]ChatIndexEntry, error) {
	records, err := s.App.FindRecordsByFilter(
		ChatsCollection,
		"owner = {:owner} && closed = false",
		"-created",
		200, 0,
		dbx.Params{"owner": ownerID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]ChatIndexEntry, 0, len(records))
	for _, r := range records {
		entry := ChatIndexEntry{
			ID:         r.Id,
			Title:      r.GetString("title"),
			Visibility: r.GetString("visibility"),
			CreatedAt:  r.GetString("created"),
			AgentID:    r.GetString("agent_id"),
			Kind:       r.GetString("kind"),
			TaskID:     r.GetString("task_id"),
			GroupID:    r.GetString("group_id"),
			SpaceID:    r.GetString("space_id"),
		}
		if usage := r.GetString("last_usage"); usage != "" {
			entry.LastUsage = json.RawMessage(usage)
		}
		out = append(out, entry)
	}
	return out, nil
}

// GetChat returns a chat with its assembled message history.
func (s *Store) GetChat(chatID, ownerID string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	chat := chatFromRecord(record)
	// Messages live in chat_messages rows, not the legacy chats blob.
	msgs, err := s.ChatMessages(record.Id)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		chat.Messages = json.RawMessage("[]")
	} else {
		raw, err := json.Marshal(msgs)
		if err != nil {
			return nil, err
		}
		chat.Messages = raw
	}
	return chat, nil
}

// GetPublicChat loads a chat with visibility = "public" without owner scoping.
func (s *Store) GetPublicChat(chatID string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && visibility = {:visibility}",
		dbx.Params{"id": chatID, "visibility": VisibilityPublic},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	chat := chatFromRecord(record)
	msgs, err := s.ChatMessages(record.Id)
	if err != nil {
		return nil, err
	}
	if len(msgs) == 0 {
		chat.Messages = json.RawMessage("[]")
	} else {
		raw, err := json.Marshal(msgs)
		if err != nil {
			return nil, err
		}
		chat.Messages = raw
	}
	return chat, nil
}

// SaveChat creates or updates a chat record. For new records, PocketBase
// auto-generates a short ID (ignoring any long ID sent by the client).
// Returns the saved chat with the actual record ID.
func (s *Store) SaveChat(chat *ChatRecord, ownerID string) (*ChatRecord, error) {
	collection, err := s.App.FindCollectionByNameOrId(ChatsCollection)
	if err != nil {
		return nil, err
	}

	var record *core.Record
	existing, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chat.ID, "owner": ownerID},
	)
	if err != nil {
		record = core.NewRecord(collection)
		record.Set("owner", ownerID)
		// Do NOT set custom ID — let PocketBase auto-generate a short one
	} else {
		record = existing
	}

	record.Set("title", chat.Title)
	record.Set("visibility", defaultString(chat.Visibility, VisibilityPrivate))
	record.Set("web_search", chat.WebSearch)
	if v := record.Collection().Fields.GetByName("agent_id"); v != nil {
		record.Set("agent_id", chat.AgentID)
	}
	if v := record.Collection().Fields.GetByName("preset"); v != nil {
		record.Set("preset", chat.Preset)
	}
	if v := record.Collection().Fields.GetByName("project_id"); v != nil {
		record.Set("project_id", chat.ProjectID)
	}
	if v := record.Collection().Fields.GetByName("approval_mode"); v != nil {
		record.Set("approval_mode", chat.ApprovalMode)
	}
	if v := record.Collection().Fields.GetByName("pinned_plugins"); v != nil && chat.PinnedPlugins != nil {
		record.Set("pinned_plugins", marshalStringList(chat.PinnedPlugins))
	}
	if v := record.Collection().Fields.GetByName("summary"); v != nil {
		record.Set("summary", chat.Summary)
	}
	if v := record.Collection().Fields.GetByName("summary_through"); v != nil {
		record.Set("summary_through", chat.SummaryThrough)
	}
	if v := record.Collection().Fields.GetByName("kind"); v != nil {
		record.Set("kind", chat.Kind)
	}
	if v := record.Collection().Fields.GetByName("closed"); v != nil {
		record.Set("closed", chat.Closed)
	}
	if v := record.Collection().Fields.GetByName("task_id"); v != nil {
		record.Set("task_id", chat.TaskID)
	}
	if v := record.Collection().Fields.GetByName("group_id"); v != nil {
		record.Set("group_id", chat.GroupID)
	}
	if v := record.Collection().Fields.GetByName("space_id"); v != nil {
		record.Set("space_id", chat.SpaceID)
	}

	// Messages now live in the chat_messages collection — never persist the
	// legacy `messages` column (kept in the schema only for rollback).
	if chat.Votes != nil {
		record.Set("votes", string(chat.Votes))
	}
	if chat.Branches != nil {
		record.Set("branches", string(chat.Branches))
	}
	if chat.LastUsage != nil {
		record.Set("last_usage", string(chat.LastUsage))
	}

	if err := s.App.Save(record); err != nil {
		return nil, err
	}

	return chatFromRecord(record), nil
}

// UpdateChatTitle sets a chat's title.
func (s *Store) UpdateChatTitle(chatID, ownerID, title string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("title", title)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// UpdateChatLastUsage persists the token accounting of the chat's most
// recent run (JSON object, see ai.Usage) so the title bar can show the
// context the last turn used. A field-targeted update: a run finishing
// must not clobber the record a concurrent save (title, messages) wrote.
func (s *Store) UpdateChatLastUsage(chatID, ownerID string, usage json.RawMessage) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("last_usage", string(usage))
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// UpdateChatVisibility sets a chat's visibility (public/private).
func (s *Store) UpdateChatVisibility(chatID, ownerID, visibility string) (*ChatRecord, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	record.Set("visibility", visibility)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return chatFromRecord(record), nil
}

// DeleteChat deletes a chat and its messages.
func (s *Store) DeleteChat(chatID, ownerID string) error {
	record, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"id = {:id} && owner = {:owner}",
		dbx.Params{"id": chatID, "owner": ownerID},
	)
	if err != nil {
		return ErrNotFound
	}
	if err := s.DeleteChatAttachments(chatID, ownerID); err != nil {
		return err
	}
	return s.App.Delete(record)
}

// DeleteAllChats deletes every chat of the owner.
func (s *Store) DeleteAllChats(ownerID string) error {
	records, err := s.App.FindRecordsByFilter(
		ChatsCollection,
		"owner = {:owner}",
		"",
		200, 0,
		dbx.Params{"owner": ownerID},
	)
	if err != nil {
		return err
	}
	for _, r := range records {
		if err := s.DeleteChatAttachments(r.Id, ownerID); err != nil {
			return err
		}
		if err := s.App.Delete(r); err != nil {
			return err
		}
	}
	return nil
}

// ListFavorites returns the owner's upvoted messages across chats.
func (s *Store) ListFavorites(ownerID string) ([]FavoriteMessageEntry, error) {
	records, err := s.App.FindRecordsByFilter(
		ChatsCollection,
		"owner = {:owner}",
		"-created",
		200, 0,
		dbx.Params{"owner": ownerID},
	)
	if err != nil {
		return nil, err
	}

	// Batch-fetch every message of these chats in one query (instead of
	// a ChatMessages round-trip per chat), grouped by chat id.
	msgsByChat := make(map[string][]map[string]any, len(records))
	if len(records) > 0 {
		conds := make([]string, len(records))
		params := make(dbx.Params, len(records))
		for i, r := range records {
			key := fmt.Sprintf("c%d", i)
			conds[i] = "chat = {:" + key + "}"
			params[key] = r.Id
		}
		filter := strings.Join(conds, " || ")
		mrecords, err := s.App.FindRecordsByFilter(ChatMessagesCollection, filter, "seq", 0, 0, params)
		if err != nil {
			return nil, fmt.Errorf("list favorites messages: %w", err)
		}
		for _, mr := range mrecords {
			var msg map[string]any
			if err := json.Unmarshal([]byte(mr.GetString("data")), &msg); err != nil {
				// One corrupt row must not fail the whole favorites list:
				// skip that message (matching the old per-chat degrade).
				slog.Warn("list favorites: skipping undecodable message", "message", mr.Id, "err", err)
				continue
			}
			cid := mr.GetString("chat")
			msgsByChat[cid] = append(msgsByChat[cid], msg)
		}
	}

	var favorites []FavoriteMessageEntry
	for _, r := range records {
		for _, msg := range msgsByChat[r.Id] {
			votes, _ := msg["votes"].([]any)
			isFavorite := false
			for _, v := range votes {
				if vm, ok := v.(map[string]any); ok {
					if vm["isUpvoted"] == true {
						isFavorite = true
						break
					}
				}
			}
			if !isFavorite {
				continue
			}

			preview := ""
			if parts, ok := msg["parts"].([]any); ok && len(parts) > 0 {
				if first, ok := parts[0].(map[string]any); ok {
					if text, ok := first["text"].(string); ok {
						preview = text
						if runes := []rune(preview); len(runes) > 200 {
							preview = string(runes[:200])
						}
					}
				}
			}

			msgID, _ := msg["id"].(string)
			createdAt, _ := msg["createdAt"].(string)

			favorites = append(favorites, FavoriteMessageEntry{
				ChatID:           r.Id,
				ChatTitle:        r.GetString("title"),
				ChatCreatedAt:    r.GetString("created"),
				MessageID:        msgID,
				MessagePreview:   preview,
				MessageCreatedAt: createdAt,
			})
		}
	}
	return favorites, nil
}

// marshalStringList renders a string slice as the JSON text the
// pinned_plugins column stores.
func marshalStringList(list []string) string {
	b, err := json.Marshal(list)
	if err != nil {
		return "[]"
	}
	return string(b)
}

// stringListFromJSON parses a pinned_* column back into a slice; empty or
// malformed values stay nil (unset).
func stringListFromJSON(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var list []string
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		return nil
	}
	return list
}

func chatFromRecord(r *core.Record) *ChatRecord {
	c := &ChatRecord{
		ID:             r.Id,
		OwnerID:        r.GetString("owner"),
		Title:          r.GetString("title"),
		Visibility:     r.GetString("visibility"),
		WebSearch:      r.GetBool("web_search"),
		AgentID:        r.GetString("agent_id"),
		Preset:         r.GetString("preset"),
		ProjectID:      r.GetString("project_id"),
		ApprovalMode:   r.GetString("approval_mode"),
		PinnedPlugins:  stringListFromJSON(r.GetString("pinned_plugins")),
		Summary:        r.GetString("summary"),
		SummaryThrough: r.GetString("summary_through"),
		Kind:           r.GetString("kind"),
		Closed:         r.GetBool("closed"),
		TaskID:         r.GetString("task_id"),
		GroupID:        r.GetString("group_id"),
		SpaceID:        r.GetString("space_id"),
		CreatedAt:      r.GetString("created"),
		UpdatedAt:      r.GetString("updated"),
	}

	if msg := r.GetString("messages"); msg != "" {
		c.Messages = json.RawMessage(msg)
	} else {
		c.Messages = json.RawMessage("[]")
	}
	if votes := r.GetString("votes"); votes != "" {
		c.Votes = json.RawMessage(votes)
	} else {
		c.Votes = json.RawMessage("[]")
	}
	if branches := r.GetString("branches"); branches != "" {
		c.Branches = json.RawMessage(branches)
	} else {
		c.Branches = json.RawMessage("{}")
	}
	if usage := r.GetString("last_usage"); usage != "" {
		c.LastUsage = json.RawMessage(usage)
	}
	return c
}

func defaultString(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// ListChatsByAgent returns an agent's chats (newest first, closed
// excluded), for the list_threads tool and agent-panel thread lists.
func (s *Store) ListChatsByAgent(ownerID, agentID string, limit int) ([]ChatRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	records, err := s.App.FindRecordsByFilter(
		ChatsCollection,
		"owner = {:owner} && agent_id = {:agent} && closed = false",
		"-created", limit, 0,
		dbx.Params{"owner": ownerID, "agent": agentID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]ChatRecord, 0, len(records))
	for _, r := range records {
		out = append(out, *chatFromRecord(r))
	}
	return out, nil
}
