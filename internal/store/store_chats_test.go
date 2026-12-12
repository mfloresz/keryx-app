package store

import (
	"encoding/json"
	"testing"
)

func TestSaveChatDoesNotWriteMessagesColumn(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	chat, err := s.SaveChat(&ChatRecord{
		Title:          "colcheck",
		Messages:       json.RawMessage(`[{"id":"m1"}]`),
		Summary:        "a summary",
		SummaryThrough: "m1",
	}, alice)
	if err != nil {
		t.Fatalf("SaveChat: %v", err)
	}

	// The legacy messages column must stay empty even when ChatRecord.Messages
	// is set — messages live in chat_messages now.
	record, err := s.App.FindRecordById(ChatsCollection, chat.ID)
	if err != nil {
		t.Fatalf("find chat: %v", err)
	}
	if got := record.GetString("messages"); !isEmptyJSONValue(got) {
		t.Fatalf("messages column written: %q", got)
	}
	// Summary fields persist normally.
	if record.GetString("summary") != "a summary" || record.GetString("summary_through") != "m1" {
		t.Fatalf("summary fields = %q / %q", record.GetString("summary"), record.GetString("summary_through"))
	}

	// GetChat still returns messages — assembled from chat_messages.
	if err := s.UpsertChatMessage(chat.ID, msgOf("m1", "user", "hello")); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	got, err := s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	var msgs []map[string]any
	if err := json.Unmarshal(got.Messages, &msgs); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgs) != 1 || msgs[0]["id"] != "m1" {
		t.Fatalf("GetChat messages = %v; want m1", msgs)
	}
	if got.Summary != "a summary" || got.SummaryThrough != "m1" {
		t.Fatalf("GetChat summary = %q / %q", got.Summary, got.SummaryThrough)
	}

	// A chat without messages reports [].
	empty, err := s.SaveChat(&ChatRecord{Title: "empty"}, alice)
	if err != nil {
		t.Fatalf("SaveChat empty: %v", err)
	}
	gotEmpty, err := s.GetChat(empty.ID, alice)
	if err != nil || string(gotEmpty.Messages) != "[]" {
		t.Fatalf("GetChat(empty) messages = %q, %v", gotEmpty.Messages, err)
	}
}

// The chat's approval mode persists like the preset: written at creation,
// round-trips through GetChat, and updates in place.
func TestChatApprovalModePersists(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser02"
	s.createTestUser(t, alice, "alice2@test.local")

	chat, err := s.SaveChat(&ChatRecord{Title: "permcheck", ApprovalMode: "full"}, alice)
	if err != nil {
		t.Fatalf("SaveChat: %v", err)
	}
	got, err := s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if got.ApprovalMode != "full" {
		t.Fatalf("approval mode = %q, want full", got.ApprovalMode)
	}

	updated, err := s.UpdateChatApprovalMode(chat.ID, alice, "ask")
	if err != nil {
		t.Fatalf("UpdateChatApprovalMode: %v", err)
	}
	if updated.ApprovalMode != "ask" {
		t.Fatalf("updated approval mode = %q, want ask", updated.ApprovalMode)
	}
	got, err = s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat after update: %v", err)
	}
	if got.ApprovalMode != "ask" {
		t.Fatalf("approval mode after update = %q, want ask", got.ApprovalMode)
	}
}

// The composer's pinned plugin selection persists per chat like the
// preset: written at creation, round-tripped, updated and cleared in
// place. (Skills stay per-message and are not stored on the chat.)
func TestChatPinnedPluginsPersist(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser03"
	s.createTestUser(t, alice, "alice3@test.local")

	chat, err := s.SaveChat(&ChatRecord{
		Title:         "pincheck",
		PinnedPlugins: []string{"srv-canva"},
	}, alice)
	if err != nil {
		t.Fatalf("SaveChat: %v", err)
	}
	got, err := s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if len(got.PinnedPlugins) != 1 || got.PinnedPlugins[0] != "srv-canva" {
		t.Fatalf("pinned plugins = %v, want [srv-canva]", got.PinnedPlugins)
	}

	if _, err := s.UpdateChatPinnedPlugins(chat.ID, alice, []string{"srv-box", "srv-canva"}); err != nil {
		t.Fatalf("UpdateChatPinnedPlugins: %v", err)
	}
	got, err = s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat after update: %v", err)
	}
	if len(got.PinnedPlugins) != 2 || got.PinnedPlugins[0] != "srv-box" {
		t.Fatalf("pinned plugins after update = %v, want [srv-box srv-canva]", got.PinnedPlugins)
	}

	if _, err := s.UpdateChatPinnedPlugins(chat.ID, alice, []string{}); err != nil {
		t.Fatalf("UpdateChatPinnedPlugins clear: %v", err)
	}
	got, err = s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat after clear: %v", err)
	}
	if len(got.PinnedPlugins) != 0 {
		t.Fatalf("pinned plugins after clear = %v, want empty", got.PinnedPlugins)
	}
}

// The last run's token accounting persists on the chat and rides the
// list index, so the title bar can show the context the last turn used
// without a per-chat fetch.
func TestChatLastUsagePersists(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser04"
	s.createTestUser(t, alice, "alice4@test.local")

	chat, err := s.SaveChat(&ChatRecord{Title: "usagecheck"}, alice)
	if err != nil {
		t.Fatalf("SaveChat: %v", err)
	}

	usage := json.RawMessage(`{"inputTokens":1234,"outputTokens":56,"reasoningTokens":7,"cacheReadTokens":8,"cacheWriteTokens":9}`)
	updated, err := s.UpdateChatLastUsage(chat.ID, alice, usage)
	if err != nil {
		t.Fatalf("UpdateChatLastUsage: %v", err)
	}
	if string(updated.LastUsage) != string(usage) {
		t.Fatalf("last usage after update = %s, want %s", updated.LastUsage, usage)
	}

	got, err := s.GetChat(chat.ID, alice)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	if string(got.LastUsage) != string(usage) {
		t.Fatalf("last usage = %s, want %s", got.LastUsage, usage)
	}

	index, err := s.ListChats(alice)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	found := false
	for _, entry := range index {
		if entry.ID == chat.ID {
			found = true
			if string(entry.LastUsage) != string(usage) {
				t.Fatalf("index last usage = %s, want %s", entry.LastUsage, usage)
			}
		}
	}
	if !found {
		t.Fatalf("chat %s missing from list index %v", chat.ID, index)
	}

	// Unknown or foreign chats are not found, never created.
	if _, err := s.UpdateChatLastUsage("nosuchchat0000", alice, usage); err == nil {
		t.Fatalf("UpdateChatLastUsage on missing chat succeeded, want ErrNotFound")
	}
	if _, err := s.UpdateChatLastUsage(chat.ID, "aliceotheruser0", usage); err == nil {
		t.Fatalf("UpdateChatLastUsage for another owner succeeded, want ErrNotFound")
	}
}

func TestListFavoritesBatch(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	chatA := createTestChat(t, s, alice, "A")
	chatB := createTestChat(t, s, alice, "B")
	fav := msgOf("m-fav", "assistant", "favorite text")
	fav["votes"] = []any{map[string]any{"isUpvoted": true}}
	plain := msgOf("m-plain", "assistant", "plain text")
	for chatID, msgs := range map[string][]map[string]any{
		chatA.ID: {plain, fav},
		chatB.ID: {msgOf("m-b", "user", "other chat")},
	} {
		for _, m := range msgs {
			if err := s.UpsertChatMessage(chatID, m); err != nil {
				t.Fatalf("upsert %s: %v", chatID, err)
			}
		}
	}

	favorites, err := s.ListFavorites(alice)
	if err != nil {
		t.Fatalf("ListFavorites: %v", err)
	}
	if len(favorites) != 1 {
		t.Fatalf("favorites = %v, want exactly the upvoted message", favorites)
	}
	got := favorites[0]
	if got.ChatID != chatA.ID || got.MessageID != "m-fav" || got.MessagePreview != "favorite text" {
		t.Fatalf("favorite = %+v, want chat A / m-fav / preview", got)
	}
}
