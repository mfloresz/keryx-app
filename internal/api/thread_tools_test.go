package api

import (
	"strings"
	"testing"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

func drainAgentTasks(t *testing.T, env *apiTestEnv, ownerID, agentID string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		tasks, _ := env.store.ListTasks(ownerID, agentID)
		running := false
		for _, tk := range tasks {
			if tk.Status == store.TaskStatusRunning {
				running = true
			}
			if tk.Status == store.TaskStatusQueued && tk.RunAt == "" {
				running = true
			}
		}
		if !running || time.Now().After(deadline) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestThreadToolsLifecycle(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "threads-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "ThreadMate")

	chatA, err := env.store.SaveChat(&store.ChatRecord{Title: "alpha", AgentID: mate, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("save chatA: %v", err)
	}
	chatB, err := env.store.SaveChat(&store.ChatRecord{Title: "beta", AgentID: mate, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("save chatB: %v", err)
	}
	p := &chatRunParams{chatID: chatA.ID, userID: owner.User.ID, agentID: mate}

	out, err := env.server.execListThreadsTool(p)
	if err != nil || !strings.Contains(out, "alpha") || !strings.Contains(out, chatA.ID) {
		t.Fatalf("list_threads = %q, %v", out, err)
	}

	out, err = env.server.execRenameThreadTool(p, []byte(`{"thread_id":"`+chatB.ID+`","title":"gamma"}`))
	if err != nil || !strings.Contains(out, "gamma") {
		t.Fatalf("rename = %q, %v", out, err)
	}
	if got, _ := env.store.GetChat(chatB.ID, owner.User.ID); got.Title != "gamma" {
		t.Fatalf("renamed title = %q", got.Title)
	}

	// set_main_thread promotes chatB and demotes any previous home.
	out, err = env.server.execSetMainThreadTool(p, []byte(`{"thread_id":"`+chatB.ID+`"}`))
	if err != nil {
		t.Fatalf("set_main: %v (%q)", err, out)
	}
	home, ferr := env.store.FindAgentHomeChat(owner.User.ID, mate)
	if ferr != nil || home.ID != chatB.ID {
		t.Fatalf("home chat = %+v, %v", home, ferr)
	}

	// close_thread refuses the home thread, closes others.
	out, _ = env.server.execCloseThreadTool(p, []byte(`{"thread_id":"`+chatB.ID+`"}`))
	if !strings.Contains(out, "main thread cannot be closed") {
		t.Fatalf("close home = %q", out)
	}
	out, err = env.server.execCloseThreadTool(p, []byte(`{"thread_id":"`+chatA.ID+`"}`))
	if err != nil || !strings.Contains(out, "closed") {
		t.Fatalf("close = %q, %v", out, err)
	}
	listed, _ := env.store.ListChatsByAgent(owner.User.ID, mate, 10)
	for _, c := range listed {
		if c.ID == chatA.ID {
			t.Fatalf("closed thread still listed")
		}
	}
	// General chat has no thread tools.
	out, _ = env.server.execListThreadsTool(&chatRunParams{userID: owner.User.ID})
	if !strings.Contains(out, "agent chat") {
		t.Fatalf("general list_threads = %q", out)
	}
}

func TestStartThreadBurstAndStatus(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "burst-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "BurstMate")
	env.server.AIProviders["chutes"] = &stubProvider{text: "thread output"}

	chat, err := env.store.SaveChat(&store.ChatRecord{Title: "main", AgentID: mate, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}
	p := &chatRunParams{chatID: chat.ID, userID: owner.User.ID, agentID: mate}

	out, err := env.server.execStartThreadTool(p, []byte(`{"prompt":"research x","title":"x-job"}`))
	if err != nil || !strings.Contains(out, "Started thread") {
		t.Fatalf("start_thread = %q, %v", out, err)
	}
	out, err = env.server.execBurstTool(p, []byte(`{"items":[{"prompt":"part one"},{"prompt":"part two"}]}`))
	if err != nil || !strings.Contains(out, "item 1") || !strings.Contains(out, "item 2") {
		t.Fatalf("burst = %q, %v", out, err)
	}

	// assignment_status: children of this chat listed; by-id works too.
	out, err = env.server.execAssignmentStatusTool(p, []byte(`{}`))
	if err != nil || !strings.Contains(out, "status=") {
		t.Fatalf("assignment_status list = %q, %v", out, err)
	}
	children, _ := env.store.ListTasksByParentChat(owner.User.ID, chat.ID)
	if len(children) != 3 {
		t.Fatalf("spawned children = %d, want 3", len(children))
	}
	out, err = env.server.execAssignmentStatusTool(p, []byte(`{"task_id":"`+children[0].ID+`"}`))
	if err != nil || !strings.Contains(out, children[0].ID) {
		t.Fatalf("assignment_status by id = %q, %v", out, err)
	}

	drainAgentTasks(t, env, owner.User.ID, mate)
	got, _ := env.store.GetTask(children[0].ID, owner.User.ID)
	if got.Status != store.TaskStatusSucceeded {
		t.Fatalf("spawned task status = %+v", got)
	}

	// Depth cap refuses further spawning.
	deep := &chatRunParams{chatID: chat.ID, userID: owner.User.ID, agentID: mate, delegateDepth: maxDelegateDepth}
	out, _ = env.server.execStartThreadTool(deep, []byte(`{"prompt":"too deep"}`))
	if !strings.Contains(out, "maximum delegation depth") {
		t.Fatalf("deep start_thread = %q", out)
	}
}

func TestDelegateUpgrades(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "delegate-up-owner@example.com")
	mateA := createTestAgent(t, env, owner.User.ID, "UpA")
	mateB := createTestAgent(t, env, owner.User.ID, "UpB")
	env.server.AIProviders["chutes"] = &stubProvider{text: "delegate output"}

	// Build ancestry: chat1 (task by A) <- chat2 (task by B, parent chat1).
	chat1, _ := env.store.SaveChat(&store.ChatRecord{Title: "c1", AgentID: mateA, Kind: store.ChatKindThread}, owner.User.ID)
	if _, err := env.store.CreateTask(&store.AgentTask{AgentID: mateA, ChatID: chat1.ID, Kind: store.TaskKindManual, Title: "t1", TaskPrompt: "root"}, owner.User.ID); err != nil {
		t.Fatalf("task1: %v", err)
	}
	chat2, _ := env.store.SaveChat(&store.ChatRecord{Title: "c2", AgentID: mateB, Kind: store.ChatKindThread}, owner.User.ID)
	if _, err := env.store.CreateTask(&store.AgentTask{AgentID: mateB, ChatID: chat2.ID, Kind: store.TaskKindDelegated, Title: "t2", TaskPrompt: "child", ParentChatID: chat1.ID}, owner.User.ID); err != nil {
		t.Fatalf("task2: %v", err)
	}
	p := &chatRunParams{chatID: chat2.ID, userID: owner.User.ID, agentID: mateB, approvalMode: "auto"}

	// Delegating back to ancestor A is refused.
	out, _ := env.server.execDelegateTool(t.Context(), p, []byte(`{"agent_id":"`+mateA+`","task":"loop back"}`))
	if !strings.Contains(out, "ancestor") {
		t.Fatalf("ancestor delegate = %q", out)
	}

	// Consult + reply=none spawn flagged tasks.
	out, err := env.server.execDelegateTool(t.Context(), p, []byte(`{"agent_id":"`+mateB+`","task":"advise me","consult":true}`))
	if err != nil || !strings.Contains(out, "Delegated") {
		t.Fatalf("consult delegate = %q, %v", out, err)
	}
	children, _ := env.store.ListTasksByParentChat(owner.User.ID, chat2.ID)
	if len(children) != 1 || !children[0].Consult || children[0].ParentApprovalMode != "auto" {
		t.Fatalf("consult task = %+v", children)
	}
	out, err = env.server.execDelegateTool(t.Context(), p, []byte(`{"agent_id":"`+mateB+`","task":"fyi","reply":"none"}`))
	if err != nil || !strings.Contains(out, "not be woken") {
		t.Fatalf("none delegate = %q, %v", out, err)
	}

	// Approval merge + consult tool filter (pure units).
	if got := strongerApprovalMode("auto", "ask"); got != "auto" {
		t.Errorf("stronger(auto,ask) = %q", got)
	}
	if got := strongerApprovalMode("ask", "never"); got != "never" {
		t.Errorf("stronger(ask,never) = %q", got)
	}
	defs := []ai.ToolDefinition{{Name: "load_skill"}, {Name: "write_file"}, {Name: "delegate"}, {Name: "remember"}, {Name: "web_search"}}
	filtered := filterConsultTools(defs)
	names := []string{}
	for _, d := range filtered {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "load_skill,web_search" {
		t.Errorf("consult filter = %v", names)
	}

	drainAgentTasks(t, env, owner.User.ID, mateA)
	drainAgentTasks(t, env, owner.User.ID, mateB)
}
