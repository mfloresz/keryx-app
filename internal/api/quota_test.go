package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

func TestDailyQuotaAdminSetting(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "quota-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	plain := testUser(t, env, "quota-user@example.com")

	// Non-admin cannot SET the quota.
	rec := doJSONRequest(t, env.handler, "PUT", "/api/admin/daily-quota", plain.Token,
		map[string]any{"tokens": 5000})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin PUT: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}

	// Negative values are rejected.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/daily-quota", admin.Token,
		map[string]any{"tokens": -1})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("negative PUT: expected 400, got %d", rec.Code)
	}

	// Admin sets 12345; it becomes effective for usage reporting.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/daily-quota", admin.Token,
		map[string]any{"tokens": 12345})
	assertStatus(t, rec, http.StatusOK)
	var saved struct {
		Tokens int64  `json:"tokens"`
		Source string `json:"source"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if saved.Tokens != 12345 || saved.Source != "database" {
		t.Fatalf("unexpected saved quota: %+v", saved)
	}

	rec = doJSONRequest(t, env.handler, "GET", "/api/usage/today", plain.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var usage struct {
		Tokens int64 `json:"tokens"`
		Quota  int64 `json:"quota"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &usage); err != nil {
		t.Fatalf("decode usage: %v", err)
	}
	if usage.Quota != 12345 {
		t.Fatalf("expected effective quota 12345, got %d", usage.Quota)
	}
}

// A finished run's accounting lands on its chat as lastUsage (the title
// bar's context display) in the frontend's camelCase shape, on top of
// the daily quota total. A zero-token report leaves the stored usage
// untouched instead of replacing it with zeros.
func TestRecordRunUsageStoresChatLastUsage(t *testing.T) {
	env := newAPITestEnv(t)
	user := testUser(t, env, "usage-chat@example.com")

	chat, err := env.store.SaveChat(&store.ChatRecord{Title: "ctxcheck"}, user.User.ID)
	if err != nil {
		t.Fatalf("SaveChat: %v", err)
	}

	env.server.recordRunUsage(chat.ID, user.User.ID, ai.Usage{
		InputTokens: 1234, OutputTokens: 56, ReasoningTokens: 7,
		CacheReadTokens: 8, CacheWriteTokens: 9,
		LastInputTokens: 1000, LastOutputTokens: 29, LastReasoningTokens: 3,
		LastCacheReadTokens: 4, LastCacheWriteTokens: 5,
	}, 200_000)

	got, err := env.store.GetChat(chat.ID, user.User.ID)
	if err != nil {
		t.Fatalf("GetChat: %v", err)
	}
	var usage struct {
		InputTokens          int `json:"inputTokens"`
		OutputTokens         int `json:"outputTokens"`
		ReasoningTokens      int `json:"reasoningTokens"`
		CacheReadTokens      int `json:"cacheReadTokens"`
		CacheWriteTokens     int `json:"cacheWriteTokens"`
		LastInputTokens      int `json:"lastInputTokens"`
		LastOutputTokens     int `json:"lastOutputTokens"`
		LastReasoningTokens  int `json:"lastReasoningTokens"`
		LastCacheReadTokens  int `json:"lastCacheReadTokens"`
		LastCacheWriteTokens int `json:"lastCacheWriteTokens"`
		ContextLimitTokens   int `json:"contextLimitTokens"`
	}
	if err := json.Unmarshal(got.LastUsage, &usage); err != nil {
		t.Fatalf("decode last usage %s: %v", got.LastUsage, err)
	}
	if usage.InputTokens != 1234 || usage.OutputTokens != 56 || usage.ReasoningTokens != 7 ||
		usage.CacheReadTokens != 8 || usage.CacheWriteTokens != 9 ||
		usage.LastInputTokens != 1000 || usage.LastOutputTokens != 29 || usage.LastReasoningTokens != 3 ||
		usage.LastCacheReadTokens != 4 || usage.LastCacheWriteTokens != 5 ||
		usage.ContextLimitTokens != 200_000 {
		t.Fatalf("last usage = %+v, want totals {1234 56 7 8 9}, last {1000 29 3 4 5}, limit 200000", usage)
	}

	used, err := env.store.GetUserTokensToday(user.User.ID)
	if err != nil {
		t.Fatalf("GetUserTokensToday: %v", err)
	}
	if used != 1290 {
		t.Fatalf("daily tokens = %d, want 1290", used)
	}

	env.server.recordRunUsage(chat.ID, user.User.ID, ai.Usage{}, 200_000)
	gotAfter, err := env.store.GetChat(chat.ID, user.User.ID)
	if err != nil {
		t.Fatalf("GetChat after zero-usage run: %v", err)
	}
	if string(gotAfter.LastUsage) != string(got.LastUsage) {
		t.Fatalf("zero-usage run overwrote last usage: %s -> %s", got.LastUsage, gotAfter.LastUsage)
	}

	// The list index carries the same usage for the title bar.
	index, err := env.store.ListChats(user.User.ID)
	if err != nil {
		t.Fatalf("ListChats: %v", err)
	}
	found := false
	for _, entry := range index {
		if entry.ID == chat.ID {
			found = true
			if string(entry.LastUsage) != string(got.LastUsage) {
				t.Fatalf("index last usage = %s, want %s", entry.LastUsage, got.LastUsage)
			}
		}
	}
	if !found {
		t.Fatalf("chat %s missing from list index", chat.ID)
	}
}
