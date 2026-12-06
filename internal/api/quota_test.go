package api

import (
	"encoding/json"
	"net/http"
	"testing"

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
