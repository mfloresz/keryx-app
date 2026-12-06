package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

type fakeDelegateProvider struct{}

func (fakeDelegateProvider) Chat(_ context.Context, _ ai.ChatRequest) (string, error) {
	return "child answer", nil
}

func (fakeDelegateProvider) ChatStream(_ context.Context, req ai.ChatRequest, _ func(ai.StreamChunk)) (ai.ChatStreamResult, error) {
	return ai.ChatStreamResult{
		Text:  "child answer for: " + req.Messages[len(req.Messages)-1].Content,
		Usage: ai.Usage{InputTokens: 5, OutputTokens: 7},
	}, nil
}

func (fakeDelegateProvider) GenerateTitle(_ context.Context, _, _, _ string) (string, error) {
	return "", nil
}

func TestExecDelegateTool(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "delegate@example.com")

	child, err := env.store.CreateAgent(&store.Agent{
		Name:         "Kid",
		SystemPrompt: "Be a kid.",
	}, u.User.ID, "")
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	// Generation knobs round-trip through the store.
	temp := 0.5
	gen, err := env.store.CreateAgent(&store.Agent{
		Name:         "Gen",
		SystemPrompt: "Gen.",
		ModelID:      "lmstudio/local-model",
		Temperature:  &temp,
		MaxSteps:     3,
	}, u.User.ID, "")
	if err != nil {
		t.Fatalf("create gen agent: %v", err)
	}
	got, err := env.store.GetAgentForStream(gen.ID, u.User.ID)
	if err != nil {
		t.Fatalf("get agent: %v", err)
	}
	if got.ModelID != "lmstudio/local-model" || got.MaxSteps != 3 || got.Temperature == nil || *got.Temperature != 0.5 {
		t.Fatalf("generation fields lost: %+v temperature=%v", got, got.Temperature)
	}

	parentChat, err := env.store.SaveChat(&store.ChatRecord{Title: "Parent"}, u.User.ID)
	if err != nil {
		t.Fatalf("save parent chat: %v", err)
	}
	env.server.AIProviders["chutes"] = fakeDelegateProvider{}
	params := chatRunParams{
		chatID:        parentChat.ID,
		userID:        u.User.ID,
		provider:      fakeDelegateProvider{},
		model:         "parent-model",
		delegateDepth: 0,
	}
	out, err := env.server.execDelegateTool(context.Background(), &params,
		json.RawMessage(`{"agent_id":"`+child.ID+`","task":"say hi"}`))
	if err != nil {
		t.Fatalf("delegate: %v", err)
	}
	if !strings.Contains(out, "background task") {
		t.Fatalf("expected immediate async acknowledgement, got: %s", out)
	}

	// The subtask runs in the background in its own chat; its result is
	// posted back into the parent chat when it finishes.
	tasks, err := env.store.ListTasks(u.User.ID, child.ID)
	if err != nil || len(tasks) != 1 {
		t.Fatalf("expected one delegated task, got %v (%v)", tasks, err)
	}
	done := waitTaskStatus(t, env, tasks[0].ID, u.User.ID, store.TaskStatusSucceeded)
	if done.ParentChatID != parentChat.ID || done.Depth != 1 {
		t.Errorf("delegated task linkage wrong: parent=%q depth=%d", done.ParentChatID, done.Depth)
	}
	parent, err := env.store.GetChat(parentChat.ID, u.User.ID)
	if err != nil {
		t.Fatalf("get parent chat: %v", err)
	}
	if !strings.Contains(string(parent.Messages), "child answer for: say hi") {
		t.Fatalf("parent chat missing delegated result: %s", parent.Messages)
	}

	// Depth cap.
	params.delegateDepth = maxDelegateDepth
	out, err = env.server.execDelegateTool(context.Background(), &params,
		json.RawMessage(`{"agent_id":"`+child.ID+`","task":"again"}`))
	if err != nil || !strings.Contains(out, "maximum delegation depth") {
		t.Fatalf("expected depth cap, got %q, %v", out, err)
	}

	// Unknown agent degrades softly.
	params.delegateDepth = 0
	out, err = env.server.execDelegateTool(context.Background(), &params,
		json.RawMessage(`{"agent_id":"nope","task":"x"}`))
	if err != nil || !strings.Contains(out, "not available") {
		t.Fatalf("expected soft not-available, got %q, %v", out, err)
	}
}

func TestRenderSkillSectionsBudget(t *testing.T) {
	huge := strings.Repeat("x", skillInstructionsBudgetChars)
	out := renderSkillSections([]store.Skill{
		{Name: "big", Instructions: huge},
		{Name: "later", Instructions: "must be dropped"},
	}, skillHeaderBound)
	if len(out) > skillInstructionsBudgetChars+128 {
		t.Fatalf("budget exceeded: %d > %d", len(out), skillInstructionsBudgetChars)
	}
	if strings.Contains(out, "must be dropped") {
		t.Fatal("skills beyond the budget must be dropped")
	}
	if !strings.Contains(out, "[truncated]") {
		t.Fatal("expected a truncation marker")
	}
}
