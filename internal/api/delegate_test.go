package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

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
	}, u.User.ID)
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
	}, u.User.ID)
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

// waitFollowup polls until a follow-up task appears for the parent agent.
func waitFollowup(t *testing.T, env *apiTestEnv, ownerID, parentAgentID string) *store.AgentTask {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if tasks, err := env.store.ListTasks(ownerID, parentAgentID); err == nil {
			for _, task := range tasks {
				if task.Kind == store.TaskKindFollowup {
					return &task
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no follow-up task appeared for the idle parent")
	return nil
}

// TestDelegatedTaskWakesIdleParent: a delegated task settling while the
// parent chat is idle enqueues a durable follow-up in the parent chat, and
// the parent agent actually runs an integration turn over the settlement.
func TestDelegatedTaskWakesIdleParent(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "wake-idle@example.com")

	parent, err := env.store.CreateAgent(&store.Agent{Name: "Boss", SystemPrompt: "Coordinate."}, u.User.ID)
	if err != nil {
		t.Fatalf("create parent agent: %v", err)
	}
	child, err := env.store.CreateAgent(&store.Agent{Name: "Kid", SystemPrompt: "Be a kid."}, u.User.ID)
	if err != nil {
		t.Fatalf("create child agent: %v", err)
	}
	parentChat, err := env.store.SaveChat(&store.ChatRecord{
		Title:   "Parent",
		AgentID: parent.ID,
	}, u.User.ID)
	if err != nil {
		t.Fatalf("save parent chat: %v", err)
	}

	env.server.AIProviders["chutes"] = fakeDelegateProvider{}
	params := chatRunParams{
		chatID: parentChat.ID, userID: u.User.ID,
		provider: fakeDelegateProvider{}, model: "parent-model",
	}
	if _, err := env.server.execDelegateTool(context.Background(), &params,
		json.RawMessage(`{"agent_id":"`+child.ID+`","task":"say hi"}`)); err != nil {
		t.Fatalf("delegate: %v", err)
	}
	childTasks, err := env.store.ListTasks(u.User.ID, child.ID)
	if err != nil || len(childTasks) != 1 {
		t.Fatalf("expected one delegated task, got %v (%v)", childTasks, err)
	}

	follow := waitFollowup(t, env, u.User.ID, parent.ID)
	if follow.ChatID != parentChat.ID || follow.ParentChatID != "" || follow.Depth != 1 {
		t.Fatalf("follow-up linkage wrong: %+v", follow)
	}
	follow = waitTaskStatus(t, env, follow.ID, u.User.ID, store.TaskStatusSucceeded)

	parentAfter, err := env.store.GetChat(parentChat.ID, u.User.ID)
	if err != nil {
		t.Fatalf("get parent chat: %v", err)
	}
	msgs := string(parentAfter.Messages)
	if !strings.Contains(msgs, "child answer for: say hi") {
		t.Fatalf("parent chat missing settlement: %s", msgs)
	}
	// The follow-up's integration turn answered over the settlement message.
	if !strings.Contains(msgs, "child answer for: [Delegated task") {
		t.Fatalf("parent chat missing follow-up integration turn (followup=%s): %s", follow.ID, msgs)
	}
}

// TestDelegatedTaskSteersActiveParent: a delegated task settling while the
// parent run is live lands as steering, not as a competing follow-up run
// (a second run on the same chat would supersede/cancel the live one).
func TestDelegatedTaskSteersActiveParent(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "wake-steer@example.com")

	parent, err := env.store.CreateAgent(&store.Agent{Name: "Boss", SystemPrompt: "Coordinate."}, u.User.ID)
	if err != nil {
		t.Fatalf("create parent agent: %v", err)
	}
	child, err := env.store.CreateAgent(&store.Agent{Name: "Kid", SystemPrompt: "Be a kid."}, u.User.ID)
	if err != nil {
		t.Fatalf("create child agent: %v", err)
	}
	parentChat, err := env.store.SaveChat(&store.ChatRecord{
		Title:   "Parent",
		AgentID: parent.ID,
	}, u.User.ID)
	if err != nil {
		t.Fatalf("save parent chat: %v", err)
	}
	cancel := func() {}
	active := env.server.activeStreams.register(parentChat.ID, "assistant-live", cancel)
	defer func() {
		env.server.activeStreams.remove(parentChat.ID, active)
		cancel()
	}()

	env.server.AIProviders["chutes"] = fakeDelegateProvider{}
	params := chatRunParams{
		chatID: parentChat.ID, userID: u.User.ID,
		provider: fakeDelegateProvider{}, model: "parent-model",
	}
	if _, err := env.server.execDelegateTool(context.Background(), &params,
		json.RawMessage(`{"agent_id":"`+child.ID+`","task":"say hi"}`)); err != nil {
		t.Fatalf("delegate: %v", err)
	}
	childTasks, err := env.store.ListTasks(u.User.ID, child.ID)
	if err != nil || len(childTasks) != 1 {
		t.Fatalf("expected one delegated task, got %v (%v)", childTasks, err)
	}
	waitTaskStatus(t, env, childTasks[0].ID, u.User.ID, store.TaskStatusSucceeded)

	// The settlement must arrive as a steering message for the live run.
	deadline := time.Now().Add(10 * time.Second)
	var steered []string
	for time.Now().Before(deadline) {
		if steered = env.server.drainSteer(parentChat.ID); len(steered) > 0 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(steered) != 1 || !strings.Contains(steered[0], childTasks[0].ID) {
		t.Fatalf("expected settlement steering for task %s, got %v", childTasks[0].ID, steered)
	}

	tasks, err := env.store.ListTasks(u.User.ID, parent.ID)
	if err != nil {
		t.Fatalf("list parent tasks: %v", err)
	}
	for _, task := range tasks {
		if task.Kind == store.TaskKindFollowup {
			t.Fatalf("active parent must be steered, not given a follow-up task: %+v", task)
		}
	}
}

// TestWakeParentCoalescesPendingFollowup: a second settlement while a
// follow-up is already queued does not spawn a duplicate run — the pending
// one's history snapshot includes both settlements.
func TestWakeParentCoalescesPendingFollowup(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "wake-coalesce@example.com")

	parent, err := env.store.CreateAgent(&store.Agent{Name: "Boss", SystemPrompt: "Coordinate."}, u.User.ID)
	if err != nil {
		t.Fatalf("create parent agent: %v", err)
	}
	parentChat, err := env.store.SaveChat(&store.ChatRecord{
		Title:   "Parent",
		AgentID: parent.ID,
	}, u.User.ID)
	if err != nil {
		t.Fatalf("save parent chat: %v", err)
	}
	pending, err := env.store.CreateTask(&store.AgentTask{
		AgentID:    parent.ID,
		ChatID:     parentChat.ID,
		Kind:       store.TaskKindFollowup,
		Title:      "pending integration",
		TaskPrompt: "integrate earlier settlement",
		Depth:      1,
	}, u.User.ID)
	if err != nil {
		t.Fatalf("create pending follow-up: %v", err)
	}

	childTask := store.AgentTask{
		ID:           "childtask1234567",
		OwnerID:      u.User.ID,
		AgentID:      parent.ID,
		ChatID:       "childchat1234567",
		Kind:         store.TaskKindDelegated,
		ParentChatID: parentChat.ID,
		Depth:        1,
	}
	if !env.server.wakeParentAfterDelegated(childTask, "Kid", store.TaskStatusSucceeded, "result body") {
		t.Fatal("expected wake-up to coalesce into the pending follow-up")
	}

	tasks, err := env.store.ListTasks(u.User.ID, parent.ID)
	if err != nil {
		t.Fatalf("list parent tasks: %v", err)
	}
	followups := 0
	for _, task := range tasks {
		if task.Kind == store.TaskKindFollowup {
			followups++
			if task.ID != pending.ID {
				t.Fatalf("unexpected second follow-up created: %+v", task)
			}
		}
	}
	if followups != 1 {
		t.Fatalf("expected exactly the pre-existing follow-up, got %d", followups)
	}

	// New semantics: the settlement is appended to the pending
	// follow-up's prompt (ephemeral wake), never persisted as a user
	// message in the parent chat.
	pendingAfter, err := env.store.GetTask(pending.ID, u.User.ID)
	if err != nil {
		t.Fatalf("get pending follow-up: %v", err)
	}
	if !strings.Contains(pendingAfter.TaskPrompt, "[Delegated task childtask1234567 by Kid") {
		t.Fatalf("settlement not appended to follow-up prompt: %q", pendingAfter.TaskPrompt)
	}
	parentAfter, err := env.store.GetChat(parentChat.ID, u.User.ID)
	if err != nil {
		t.Fatalf("get parent chat: %v", err)
	}
	if strings.Contains(string(parentAfter.Messages), "[Delegated task childtask1234567 by Kid") {
		t.Fatalf("settlement persisted as fake user message: %s", parentAfter.Messages)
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
