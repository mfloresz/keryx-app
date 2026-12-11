package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"keryx-server/internal/store"
)

// The usage badge limit is the model's full window, while the loop
// budget deducts the output reserve (a tenth of the window when the
// catalog lists no MaxOutput).
func TestContextWindowTokensVsBudget(t *testing.T) {
	const model = "openrouter/meta/muse-ember-1.1:free" // MaxContext 524288
	if got := contextWindowTokensFor(model); got != 524288 {
		t.Fatalf("window tokens = %d, want 524288", got)
	}
	wantBudget := (524288 - 524288/10) * 4
	if got := contextBudgetFor(model); got != wantBudget {
		t.Fatalf("budget chars = %d, want %d (window minus reserve)", got, wantBudget)
	}
	if got := contextWindowTokensFor("no/such-model"); got != 100_000 {
		t.Fatalf("unknown model window = %d, want default 100000", got)
	}
	if got := contextBudgetFor("no/such-model"); got != 360_000 {
		t.Fatalf("unknown model budget = %d, want 360000 (default minus reserve)", got)
	}
	p := &chatRunParams{contextBudget: wantBudget, contextWindowTokens: 524288}
	if got := p.contextLimitTokens(); got != 524288 {
		t.Fatalf("contextLimitTokens = %d, want full window 524288", got)
	}
	p.contextWindowTokens = 0
	if got := p.contextLimitTokens(); got != wantBudget/4 {
		t.Fatalf("contextLimitTokens fallback = %d, want %d", got, wantBudget/4)
	}
}

func TestContextPolicyAdminSetting(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "ctxpolicy-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	plain := testUser(t, env, "ctxpolicy-user@example.com")

	// Default is 80% before anything is configured.
	rec := doJSONRequest(t, env.handler, "GET", "/api/admin/context-policy", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var got struct {
		ThresholdPct int `json:"thresholdPct"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ThresholdPct != 80 {
		t.Fatalf("default thresholdPct = %d, want 80", got.ThresholdPct)
	}

	// Non-admin cannot set it.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/context-policy", plain.Token,
		map[string]any{"thresholdPct": 70})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin PUT: expected 403, got %d: %s", rec.Code, rec.Body.String())
	}

	// Out-of-range values are rejected.
	for _, pct := range []int{49, 96} {
		rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/context-policy", admin.Token,
			map[string]any{"thresholdPct": pct})
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("PUT %d: expected 400, got %d", pct, rec.Code)
		}
	}

	// Admin sets 70; it persists and drives compactionThreshold().
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/context-policy", admin.Token,
		map[string]any{"thresholdPct": 70})
	assertStatus(t, rec, http.StatusOK)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got.ThresholdPct != 70 {
		t.Fatalf("saved thresholdPct = %d, want 70", got.ThresholdPct)
	}
	if threshold := env.server.compactionThreshold(); threshold != 0.7 {
		t.Fatalf("compactionThreshold() = %v, want 0.7", threshold)
	}
}
