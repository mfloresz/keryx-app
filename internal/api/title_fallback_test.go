package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// titleFallbackStub is a Provider whose GenerateTitle behavior is scripted
// per test: canned title/error, or block until the attempt context ends.
type titleFallbackStub struct {
	title string
	err   error
	block bool
	calls int
}

func (p *titleFallbackStub) Chat(ctx context.Context, req ai.ChatRequest) (string, error) {
	return "", nil
}

func (p *titleFallbackStub) ChatStream(ctx context.Context, req ai.ChatRequest, onChunk func(ai.StreamChunk)) (ai.ChatStreamResult, error) {
	return ai.ChatStreamResult{}, nil
}

func (p *titleFallbackStub) GenerateTitle(ctx context.Context, systemPrompt, userMessage, language string) (string, error) {
	p.calls++
	if p.block {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return p.title, p.err
}

func TestGenerateTitleWithFallbackOrder(t *testing.T) {
	failing := &titleFallbackStub{err: errors.New("boom")}
	empty := &titleFallbackStub{title: "   "}
	ok := &titleFallbackStub{title: "  Título  "}
	never := &titleFallbackStub{title: "unreached"}

	targets := []titleGenerationTarget{
		{provider: failing, modelID: "a/fails"},
		{provider: empty, modelID: "b/empty"},
		{provider: ok, modelID: "c/ok"},
		{provider: never, modelID: "d/never"},
	}
	got, err := generateTitleWithFallback(context.Background(), targets, "sys", "hola", "es", time.Second, 5*time.Second)
	if err != nil {
		t.Fatalf("expected success via fallback, got error: %v", err)
	}
	if got != "Título" {
		t.Fatalf("expected trimmed title %q, got %q", "Título", got)
	}
	for name, stub := range map[string]*titleFallbackStub{"failing": failing, "empty": empty, "ok": ok} {
		if stub.calls != 1 {
			t.Fatalf("%s stub called %d times, want 1", name, stub.calls)
		}
	}
	if never.calls != 0 {
		t.Fatalf("stub after the successful one was called %d times, want 0", never.calls)
	}
}

func TestGenerateTitleWithFallbackBudget(t *testing.T) {
	stubs := []*titleFallbackStub{{block: true}, {block: true}, {block: true}, {block: true}}
	targets := make([]titleGenerationTarget, len(stubs))
	for i, stub := range stubs {
		targets[i] = titleGenerationTarget{provider: stub, modelID: "m/model"}
	}

	start := time.Now()
	_, err := generateTitleWithFallback(context.Background(), targets, "sys", "hola", "es", 30*time.Millisecond, 70*time.Millisecond)
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("expected error when every attempt times out")
	}
	if elapsed > 2*time.Second {
		t.Fatalf("fallback chain took %v, want it capped near the 70ms budget", elapsed)
	}
	if stubs[3].calls != 0 {
		t.Fatalf("4th model was tried (%d calls) after the total budget ran out", stubs[3].calls)
	}
	total := 0
	for _, stub := range stubs {
		total += stub.calls
	}
	if total == 0 || total > 3 {
		t.Fatalf("expected 1-3 attempts within the budget, got %d", total)
	}
}

const (
	titleTestGemma = "chutes/gemma-4-31B-turbo-TEE"
	titleTestQwen  = "chutes/Qwen/Qwen3.6-27B-TEE"
	titleTestMuse  = "openrouter/meta/muse-spark-1.3-contributor"
)

func TestTitleTargetsForChain(t *testing.T) {
	env := newAPITestEnv(t)
	env.server.Cfg.ChutesAPIKey = "test-chutes-key"
	env.server.Cfg.OpenRouterAPIKey = "test-openrouter-key"

	// Seeded presets: fast=gemma, reflect=qwen, extended_context=muse.
	// Primary title model = qwen, configured fallback = gemma, so the
	// reflect preset (qwen) and the fast preset (gemma) must be deduped.
	if _, err := env.store.SetTitleGenerationPolicy(&store.TitleGenerationPolicy{
		Mode:            store.TitleModeCustom,
		ModelID:         titleTestQwen,
		FallbackModelID: titleTestGemma,
	}); err != nil {
		t.Fatalf("set title policy: %v", err)
	}
	policy, err := env.store.GetTitleGenerationPolicy()
	if err != nil {
		t.Fatalf("get title policy: %v", err)
	}
	if policy.FallbackModelID != titleTestGemma {
		t.Fatalf("policy fallback = %q, want %q", policy.FallbackModelID, titleTestGemma)
	}

	primary := env.server.titleTargetFor("chat1", nil)
	targets := env.server.titleTargetsFor("chat1", primary)
	wantIDs := []string{titleTestQwen, titleTestGemma, titleTestMuse}
	if len(targets) != len(wantIDs) {
		t.Fatalf("chain length = %d, want %d (%v)", len(targets), len(wantIDs), wantIDs)
	}
	for i, want := range wantIDs {
		if targets[i].modelID != want {
			t.Fatalf("targets[%d].modelID = %q, want %q", i, targets[i].modelID, want)
		}
		provider, ok := targets[i].provider.(*ai.OpenAIProvider)
		if !ok {
			t.Fatalf("targets[%d] provider is %T, want *ai.OpenAIProvider", i, targets[i].provider)
		}
		_, upstream, err := ai.ResolveModel(want)
		if err != nil {
			t.Fatalf("resolve %q: %v", want, err)
		}
		if provider.Model != upstream {
			t.Fatalf("targets[%d].provider.Model = %q, want upstream %q", i, provider.Model, upstream)
		}
	}
}

func TestTitleTargetsForChatModelPrimary(t *testing.T) {
	env := newAPITestEnv(t)
	env.server.Cfg.ChutesAPIKey = "test-chutes-key"
	env.server.Cfg.OpenRouterAPIKey = "test-openrouter-key"

	if _, err := env.store.SetTitleGenerationPolicy(&store.TitleGenerationPolicy{
		Mode: store.TitleModeChatModel,
	}); err != nil {
		t.Fatalf("set title policy: %v", err)
	}

	// Chat runs on the fast preset model (gemma): the fast preset must not
	// be retried after the primary, leaving [gemma, reflect=qwen, muse].
	info, upstream, err := ai.ResolveModel(titleTestGemma)
	if err != nil {
		t.Fatalf("resolve gemma: %v", err)
	}
	primary := titleGenerationTarget{
		provider: &titleFallbackStub{},
		modelKey: info.ID + "/" + upstream,
	}
	targets := env.server.titleTargetsFor("chat1", primary)
	if len(targets) != 3 {
		t.Fatalf("chain length = %d, want 3", len(targets))
	}
	if targets[1].modelID != titleTestQwen || targets[2].modelID != titleTestMuse {
		t.Fatalf("preset order = [%q %q], want [%q %q]",
			targets[1].modelID, targets[2].modelID, titleTestQwen, titleTestMuse)
	}
}

func TestAdminTitlePolicyFallbackModel(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "title-policy-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}

	rec := doJSONRequest(t, env.handler, "PUT", "/api/admin/title-generation-policy", admin.Token, map[string]any{
		"mode":            "custom",
		"modelId":         titleTestQwen,
		"fallbackModelId": titleTestGemma,
	})
	assertStatus(t, rec, http.StatusOK)

	rec = doJSONRequest(t, env.handler, "GET", "/api/admin/title-generation-policy", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var body struct {
		Policy struct {
			Mode            string `json:"mode"`
			ModelID         string `json:"modelId"`
			FallbackModelID string `json:"fallbackModelId"`
		} `json:"policy"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode policy response: %v", err)
	}
	if body.Policy.FallbackModelID != titleTestGemma {
		t.Fatalf("saved fallbackModelId = %q, want %q", body.Policy.FallbackModelID, titleTestGemma)
	}

	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/title-generation-policy", admin.Token, map[string]any{
		"mode":            "chat_model",
		"fallbackModelId": "unknown/model",
	})
	assertStatus(t, rec, http.StatusBadRequest)
}
