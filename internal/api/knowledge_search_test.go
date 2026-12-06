package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestChunkAndSearchKnowledge(t *testing.T) {
	files := []knowledgeFile{
		{Filename: "install.md", MediaType: "text/markdown", Text: strings.Repeat("Instalar el servidor paso a paso con el paquete oficial. ", 60)},
		{Filename: "cooking.md", MediaType: "text/markdown", Text: strings.Repeat("Precalentar el horno y mezclar los ingredientes. ", 20)},
	}
	chunks := chunkKnowledgeFiles(files)
	if len(chunks) < 3 {
		t.Fatalf("expected chunking, got %d chunks", len(chunks))
	}
	for _, c := range chunks {
		if len(c.Text) > knowledgeChunkChars+256 {
			t.Fatalf("chunk too large: %d", len(c.Text))
		}
	}

	hits := searchKnowledgeChunks(files, "instalar servidor", 5)
	if len(hits) == 0 || hits[0].Filename != "install.md" {
		t.Fatalf("expected install.md first, got %+v", hits)
	}
	if hits := searchKnowledgeChunks(files, "zzqqxx inexistente", 5); len(hits) != 0 {
		t.Fatalf("expected no hits, got %+v", hits)
	}

	out, err := execSearchKnowledgeTool(files, json.RawMessage(`{"query":"instalar servidor"}`))
	if err != nil {
		t.Fatalf("exec: %v", err)
	}
	if !strings.Contains(out, "install.md") {
		t.Fatalf("output missing source file:\n%s", out)
	}
}

func TestMemoryToolsRoundTrip(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "memory@example.com")
	p := &chatRunParams{userID: u.User.ID, chatID: "chat-9"}

	out, err := env.server.execRememberTool(p, json.RawMessage(`{"content":"Prefers dark mode and shops at Mercadona"}`))
	if err != nil || !strings.Contains(out, "Remembered") {
		t.Fatalf("remember: %q, %v", out, err)
	}

	if section := env.store.UserMemoryPromptSection(u.User.ID, ""); !strings.Contains(section, "Mercadona") {
		t.Fatalf("prompt section missing memory:\n%s", section)
	}

	out, err = env.server.execRecallMemoryTool(p, json.RawMessage(`{"query":"Mercadona"}`))
	if err != nil || !strings.Contains(out, "Mercadona") {
		t.Fatalf("recall: %q, %v", out, err)
	}

	memories, err := env.store.ListUserMemories(u.User.ID)
	if err != nil || len(memories) != 1 {
		t.Fatalf("list: %v (%v)", memories, err)
	}
	if err := env.store.DeleteUserMemory(memories[0].ID, u.User.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if section := env.store.UserMemoryPromptSection(u.User.ID, ""); section != "" {
		t.Fatalf("memory should be gone:\n%s", section)
	}
}
