package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"keryx-server/internal/ai"
)

// regenerateTitleStub records the title-generation call and returns a
// canned title.
type regenerateTitleStub struct {
	title       string
	gotMessage  string
	gotLanguage string
}

func (p *regenerateTitleStub) Chat(ctx context.Context, req ai.ChatRequest) (string, error) {
	return "", nil
}

func (p *regenerateTitleStub) ChatStream(ctx context.Context, req ai.ChatRequest, onChunk func(ai.StreamChunk)) (ai.ChatStreamResult, error) {
	return ai.ChatStreamResult{}, nil
}

func (p *regenerateTitleStub) GenerateTitle(ctx context.Context, systemPrompt, userMessage, language string) (string, error) {
	p.gotMessage = userMessage
	p.gotLanguage = language
	return p.title, nil
}

func TestRegenerateChatTitle(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "regen-owner@example.com")
	other := testUser(t, env, "regen-other@example.com")

	// The default "fast" preset resolves to a chutes model; seeding the
	// provider cache for chutes makes getProviderForModel return the stub
	// (the default title policy is chat_model, so the chat's own provider
	// is the fallback).
	stub := &regenerateTitleStub{title: "El amor de Dios"}
	env.server.AIProviders["chutes"] = stub

	createChat := func(token, title string) string {
		t.Helper()
		rec := doJSONRequest(t, env.handler, "POST", "/api/chats", token, map[string]any{
			"title": title, "preset": "fast",
		})
		assertStatus(t, rec, http.StatusOK)
		var chat struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &chat); err != nil {
			t.Fatalf("decode created chat: %v", err)
		}
		return chat.ID
	}

	chatID := createChat(owner.Token, "Old title")
	if err := env.store.UpsertChatMessage(chatID, map[string]any{
		"id": "m1", "role": "user",
		"parts": []any{map[string]any{"type": "text", "text": "Cuéntame sobre Juan 3:16"}},
	}); err != nil {
		t.Fatalf("upsert message: %v", err)
	}

	// Regeneration overwrites the existing title and returns the new one.
	rec := doJSONRequest(t, env.handler, "POST", "/api/chats/"+chatID+"/regenerate-title", owner.Token, map[string]any{"language": "es"})
	assertStatus(t, rec, http.StatusOK)
	var updated struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode regenerate response: %v", err)
	}
	if updated.Title != "El amor de Dios" {
		t.Fatalf("expected regenerated title in response, got %q", updated.Title)
	}
	if !strings.Contains(stub.gotMessage, "Juan 3:16") {
		t.Fatalf("stub got user message %q, want it to mention Juan 3:16", stub.gotMessage)
	}
	if stub.gotLanguage != "es" {
		t.Fatalf("stub got language %q, want es", stub.gotLanguage)
	}

	// The new title is persisted.
	got, err := env.store.GetChat(chatID, owner.User.ID)
	if err != nil {
		t.Fatalf("get chat: %v", err)
	}
	if got.Title != "El amor de Dios" {
		t.Fatalf("expected persisted title %q, got %q", "El amor de Dios", got.Title)
	}

	// Another user's chat is not found.
	rec = doJSONRequest(t, env.handler, "POST", "/api/chats/"+chatID+"/regenerate-title", other.Token, map[string]any{"language": "es"})
	assertStatus(t, rec, http.StatusNotFound)

	// A chat without user messages has nothing to title from.
	emptyID := createChat(owner.Token, "")
	rec = doJSONRequest(t, env.handler, "POST", "/api/chats/"+emptyID+"/regenerate-title", owner.Token, map[string]any{"language": "es"})
	assertStatus(t, rec, http.StatusBadRequest)
}
