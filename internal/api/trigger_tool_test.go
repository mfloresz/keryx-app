package api

import (
	"strings"
	"testing"
	"time"

	"keryx-server/internal/store"
)

func triggerP(agentID, userID string) *chatRunParams {
	return &chatRunParams{agentID: agentID, userID: userID}
}

func extractAutomationID(t *testing.T, out string) string {
	t.Helper()
	i := strings.Index(out, "(id ")
	if i < 0 {
		t.Fatalf("no automation id in %q", out)
	}
	rest := out[i+len("(id "):]
	end := strings.IndexAny(rest, "),")
	if end < 0 {
		t.Fatalf("malformed automation id in %q", out)
	}
	return rest[:end]
}

// TestTriggerToolsCreateAndAuthority: any agent creates its own routines
// from chat; only the principal may create for another agent; general
// chats cannot schedule at all.
func TestTriggerToolsCreateAndAuthority(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "trigger-owner@example.com")
	principal, err := env.store.EnsurePrincipalAgent(owner.User.ID)
	if err != nil {
		t.Fatalf("ensure principal: %v", err)
	}
	mate := createTestAgent(t, env, owner.User.ID, "TriggerMate")

	create := func(p *chatRunParams, extra string) (string, error) {
		return env.server.execTriggerTool(p, []byte(`{"action":"create","name":"Morning brief","instructions":"Summarize the news.","schedule":"daily:09:00"`+extra+`}`))
	}

	// Mate creates its own.
	out, err := create(triggerP(mate, owner.User.ID), "")
	if err != nil {
		t.Fatalf("mate create: %v (%q)", err, out)
	}
	mateAutoID := extractAutomationID(t, out)
	mateAuto, err := env.store.GetAutomation(mateAutoID, owner.User.ID)
	if err != nil {
		t.Fatalf("get created: %v", err)
	}
	if mateAuto.Name != "Morning brief" || mateAuto.AgentID != mate || !mateAuto.Enabled || mateAuto.NextRun == "" {
		t.Fatalf("created automation = %+v", mateAuto)
	}
	if next, perr := time.Parse(time.RFC3339, mateAuto.NextRun); perr != nil || !next.After(time.Now()) {
		t.Fatalf("next_run not seeded in future: %q (%v)", mateAuto.NextRun, perr)
	}

	// Duplicate (same agent/instructions/schedule) is refused with a pointer.
	out, _ = create(triggerP(mate, owner.User.ID), "")
	if !strings.Contains(out, "already exists") {
		t.Fatalf("duplicate create = %q", out)
	}

	// Mate cannot create for the principal.
	out, _ = create(triggerP(mate, owner.User.ID), `,"for_agent_id":"`+principal.ID+`"`)
	if !strings.Contains(out, "only create automations for yourself") {
		t.Fatalf("mate create-for-principal = %q", out)
	}

	// Principal creates for the mate and for itself.
	out, _ = create(triggerP(principal.ID, owner.User.ID), `,"for_agent_id":"`+mate+`"`)
	if extractAutomationID(t, out) == "" {
		t.Fatalf("principal create-for-mate = %q", out)
	}
	out, _ = env.server.execTriggerTool(triggerP(principal.ID, owner.User.ID),
		[]byte(`{"action":"create","name":"Chief check","instructions":"Check goals.","schedule":"every:6h"}`))
	if err != nil {
		t.Fatalf("principal create: %v (%q)", err, out)
	}
	chiefAutoID := extractAutomationID(t, out)

	// General chat (no agent) cannot schedule.
	out, _ = create(triggerP("", owner.User.ID), "")
	if !strings.Contains(out, "only available inside an agent chat") {
		t.Fatalf("general chat create = %q", out)
	}

	// Invalid schedule is a soft error.
	out, _ = env.server.execTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"action":"create","name":"Bad","instructions":"x","schedule":"hourly"}`))
	if !strings.Contains(out, "invalid schedule") {
		t.Fatalf("bad schedule = %q", out)
	}

	// trigger_info scope: mate sees only its own; principal sees all.
	out, err = env.server.execTriggerInfoTool(triggerP(mate, owner.User.ID), []byte(`{}`))
	if err != nil {
		t.Fatalf("mate info: %v", err)
	}
	if !strings.Contains(out, "Morning brief") || strings.Contains(out, "Chief check") {
		t.Fatalf("mate info scope wrong:\n%s", out)
	}
	if !strings.Contains(out, "Now:") {
		t.Fatalf("info missing now header:\n%s", out)
	}
	out, _ = env.server.execTriggerInfoTool(triggerP(principal.ID, owner.User.ID), []byte(`{}`))
	if !strings.Contains(out, "Morning brief") || !strings.Contains(out, "Chief check") {
		t.Fatalf("principal info scope wrong:\n%s", out)
	}

	// Detail mode shows runs section header without error for own automation.
	out, _ = env.server.execTriggerInfoTool(triggerP(mate, owner.User.ID),
		[]byte(`{"automation_id":"`+mateAutoID+`"}`))
	if !strings.Contains(out, "Morning brief") {
		t.Fatalf("detail info = %q", out)
	}

	// Pause/resume/update by owner agent.
	out, _ = env.server.execTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"action":"pause","automation_id":"`+mateAutoID+`"}`))
	if got, _ := env.store.GetAutomation(mateAutoID, owner.User.ID); got.Enabled {
		t.Fatalf("pause did not disable: %+v (%q)", got, out)
	}
	out, _ = env.server.execTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"action":"resume","automation_id":"`+mateAutoID+`"}`))
	if got, _ := env.store.GetAutomation(mateAutoID, owner.User.ID); !got.Enabled || got.NextRun == "" {
		t.Fatalf("resume = %+v (%q)", got, out)
	}
	out, _ = env.server.execTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"action":"update","automation_id":"`+mateAutoID+`","schedule":"every:1h"}`))
	if got, _ := env.store.GetAutomation(mateAutoID, owner.User.ID); got.Schedule != "every:1h" {
		t.Fatalf("update schedule = %+v (%q)", got, out)
	}

	// run_now fires a real run in the background (stub provider).
	env.server.AIProviders["chutes"] = &stubProvider{text: "trigger output"}
	out, _ = env.server.execTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"action":"run_now","automation_id":"`+mateAutoID+`"}`))
	if !strings.Contains(out, "Started automation") {
		t.Fatalf("run_now = %q", out)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		runs, _ := env.store.ListAutomationRuns(mateAutoID, 10)
		if len(runs) > 0 {
			if runs[0].Status != store.AutomationRunStatusSuccess {
				t.Fatalf("run_now run status = %+v", runs[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run_now produced no run within deadline")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Delete authority: mate cannot delete the principal's; principal can delete the mate's.
	out, _ = env.server.execDeleteTriggerTool(triggerP(mate, owner.User.ID),
		[]byte(`{"automation_id":"`+chiefAutoID+`"}`))
	if !strings.Contains(out, "only the agent this automation belongs to") {
		t.Fatalf("mate delete chief automation = %q", out)
	}
	out, _ = env.server.execDeleteTriggerTool(triggerP(principal.ID, owner.User.ID),
		[]byte(`{"automation_id":"`+mateAutoID+`"}`))
	if !strings.Contains(out, "Deleted automation") {
		t.Fatalf("principal delete = %q", out)
	}
	if _, err := env.store.GetAutomation(mateAutoID, owner.User.ID); err == nil {
		t.Fatalf("automation still exists after delete")
	}
}

// TestTriggerCreateLongInstructions: the instructions cap matches
// OpenMausBot routines (20000 chars), beyond the old 8000 store limit.
func TestTriggerCreateLongInstructions(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "trigger-long@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "LongMate")

	longPrompt := strings.Repeat("step. ", 2500) // 15000 chars > old 8000 cap
	out, err := env.server.execTriggerTool(triggerP(mate, owner.User.ID), []byte(
		`{"action":"create","name":"Long routine","instructions":"`+longPrompt+`","schedule":"every:24h"}`))
	if err != nil {
		t.Fatalf("create long: %v (%q)", err, out)
	}
	id := extractAutomationID(t, out)
	got, err := env.store.GetAutomation(id, owner.User.ID)
	if err != nil || len(got.TaskPrompt) <= 8000 {
		t.Fatalf("long automation = %d chars, %v; want >8000 (20000 cap)", len(got.TaskPrompt), err)
	}
}

// TestInfoTools: usage/models/memory-log/team-memory/skills-list/session
// scope + decide/extract against the stub provider.
func TestInfoTools(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "info-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "InfoMate")
	p := triggerP(mate, owner.User.ID)
	p.provider = &stubProvider{text: `{"answer":"yes","probability":0.9}`}
	p.model = "chutes/test-model"

	out, err := env.server.execUsageLimitsTool(p)
	if err != nil || !strings.Contains(out, "Automations:") || !strings.Contains(out, "Agents:") {
		t.Fatalf("usage_limits = %q, %v", out, err)
	}
	out, err = env.server.execListModelsTool(p)
	if err != nil || !strings.Contains(out, "Current run model:") {
		t.Fatalf("list_models = %q, %v", out, err)
	}
	out, err = env.server.execDecideTool(t.Context(), p, []byte(`{"state":"sky is blue","questions":{"clear":{"type":"yesno","instructions":"Is it clear?"}}}`))
	if err != nil || !strings.Contains(out, "yes") {
		t.Fatalf("decide = %q, %v", out, err)
	}
	out, err = env.server.execExtractTool(t.Context(), p, []byte(`{"fields":{"x":{"type":"string"}},"text":"x is y"}`))
	if err != nil || !strings.Contains(out, "yes") {
		t.Fatalf("extract = %q, %v", out, err)
	}

	// memory_log: agent-only, persists and shows in the prompt section.
	out, err = env.server.execMemoryLogTool(p, []byte(`{"text":"Deployed the fix"}`))
	if err != nil || !strings.Contains(out, "Logged") {
		t.Fatalf("memory_log = %q, %v", out, err)
	}
	if sec := env.server.agentLogPromptSection(owner.User.ID, mate); !strings.Contains(sec, "Deployed the fix") {
		t.Fatalf("log prompt section = %q", sec)
	}
	out, _ = env.server.execMemoryLogTool(triggerP("", owner.User.ID), []byte(`{"text":"x"}`))
	if !strings.Contains(out, "agent chat") {
		t.Fatalf("general memory_log = %q", out)
	}

	// Team memory: user-scope (visible to every agent) + forget.
	out, err = env.server.execTeamMemoryTool(p, []byte(`{"action":"save","content":"Release day is Friday"}`))
	if err != nil || !strings.Contains(out, "Shared with all your agents") {
		t.Fatalf("team memory save = %q, %v", out, err)
	}
	memories, _ := env.store.ListUserMemories(owner.User.ID)
	foundTeam := false
	for _, m := range memories {
		if m.Content == "Release day is Friday" && m.AgentID == "" {
			foundTeam = true
			out, _ = env.server.execTeamMemoryTool(p, []byte(`{"action":"forget","memory_id":"`+m.ID+`"}`))
			if !strings.Contains(out, "forgotten") {
				t.Fatalf("team memory forget = %q", out)
			}
		}
	}
	if !foundTeam {
		t.Fatalf("team memory not stored user-scoped: %+v", memories)
	}

	// skills_list includes the agent's private skill, enabled state shown.
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, AgentID: mate, Name: "mate-priv", Instructions: "i", Enabled: true}); err != nil {
		t.Fatalf("private skill: %v", err)
	}
	out, err = env.server.execSkillsListTool(p, []byte(`{}`))
	if err != nil || !strings.Contains(out, "mate-priv") || !strings.Contains(out, "private") {
		t.Fatalf("skills_list = %q, %v", out, err)
	}
}

// TestCheckBackAndWaits: check_back creates a delayed same-chat task the
// scheduler fires when due; timer/task waits resolve and wake the chat
// with a follow-up task.
func TestCheckBackAndWaits(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "waits-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "WaitMate")
	env.server.AIProviders["chutes"] = &stubProvider{text: "waiting output"}

	chat, err := env.store.SaveChat(&store.ChatRecord{Title: "main", AgentID: mate, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}
	p := &chatRunParams{chatID: chat.ID, userID: owner.User.ID, agentID: mate}

	// General chat cannot check back.
	out, _ := env.server.execCheckBackTool(&chatRunParams{chatID: chat.ID, userID: owner.User.ID}, []byte(`{"delay_minutes":5,"note":"n"}`))
	if !strings.Contains(out, "agent chat") {
		t.Fatalf("general check_back = %q", out)
	}

	// Future check-back stays queued (not executed early).
	out, err = env.server.execCheckBackTool(p, []byte(`{"delay_minutes":120,"note":"future thing"}`))
	if err != nil || !strings.Contains(out, "Will check back") {
		t.Fatalf("check_back = %q, %v", out, err)
	}
	tasks, _ := env.store.ListTasks(owner.User.ID, mate)
	var cb *store.AgentTask
	for i := range tasks {
		if tasks[i].Kind == store.TaskKindCheckback {
			cb = &tasks[i]
		}
	}
	if cb == nil || cb.RunAt == "" || cb.ChatID != chat.ID {
		t.Fatalf("checkback task = %+v", cb)
	}
	env.server.schedulerTick()
	if got, _ := env.store.GetTask(cb.ID, owner.User.ID); got.Status != store.TaskStatusQueued {
		t.Fatalf("future checkback ran early: %+v", got)
	}

	// Due check-back executes via the scheduler tick. Creation must
	// not persist a fake user message into the conversation.
	out, err = env.server.execCheckBackTool(p, []byte(`{"delay_minutes":1,"note":"report now"}`))
	if err != nil || !strings.Contains(out, "Will check back") {
		t.Fatalf("due check_back: %v (%q)", err, out)
	}
	{
		stored, _ := env.store.ChatMessages(chat.ID)
		for _, m := range stored {
			if role, _ := m["role"].(string); role == "user" && strings.Contains(uiMessageText(m), "report now") {
				t.Fatalf("check_back persisted a fake user message: %v", m)
			}
		}
		var dueTask *store.AgentTask
		all, _ := env.store.ListTasks(owner.User.ID, mate)
		for i := range all {
			if all[i].Kind == store.TaskKindCheckback && all[i].ID != cb.ID {
				dueTask = &all[i]
			}
		}
		if dueTask == nil {
			t.Fatalf("due checkback task not found in %+v", all)
		}
		pastDue := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
		if uErr := env.store.UpdateTaskStatus(dueTask.ID, store.TaskStatusQueued, func(t *store.AgentTask) { t.RunAt = pastDue }); uErr != nil {
			t.Fatalf("force due: %v", uErr)
		}
	}
	env.server.schedulerTick()
	deadline := time.Now().Add(10 * time.Second)
	for {
		got, _ := env.store.GetTaskByIDOnly(cb.ID)
		_ = got
		tasksNow, _ := env.store.ListTasks(owner.User.ID, mate)
		done := false
		for _, tk := range tasksNow {
			if tk.Kind == store.TaskKindCheckback && tk.Status == store.TaskStatusSucceeded {
				done = true
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("checkback never executed: %+v", tasksNow)
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Timer wait already due -> evaluateWaits resolves + wakes with followup.
	past := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	wait, err := env.store.CreateWait(&store.Wait{
		AgentID: mate, ChatID: chat.ID, Kind: store.WaitKindTimer,
		Params: `{"due_at":"` + past + `"}`, Note: "timer fired note",
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create wait: %v", err)
	}
	env.server.evaluateWaits()
	gotWait, _ := env.store.GetWait(wait.ID, owner.User.ID)
	if gotWait.Status != store.WaitStatusDone {
		t.Fatalf("wait status = %+v, want done", gotWait)
	}
	foundFollowup := false
	for _, tk := range func() []store.AgentTask { ts, _ := env.store.ListTasks(owner.User.ID, mate); return ts }() {
		if tk.Kind == store.TaskKindFollowup && tk.ChatID == chat.ID {
			foundFollowup = true
		}
	}
	if !foundFollowup {
		t.Fatalf("no followup task woke the chat")
	}
	// Drain the async follow-up execution before the env is torn down
	// (its goroutine would otherwise touch the closed test store).
	deadline2 := time.Now().Add(10 * time.Second)
	for {
		all, _ := env.store.ListTasks(owner.User.ID, mate)
		running := false
		for _, tk := range all {
			if tk.Kind == store.TaskKindFollowup && tk.Status == store.TaskStatusRunning {
				running = true
			}
		}
		if !running || time.Now().After(deadline2) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Task wait: resolves when the watched task terminates.
	watched, err := env.store.CreateTask(&store.AgentTask{
		AgentID: mate, ChatID: chat.ID, Kind: store.TaskKindManual,
		Title: "watched", TaskPrompt: "do watched thing",
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create watched task: %v", err)
	}
	_ = env.store.UpdateTaskStatus(watched.ID, store.TaskStatusSucceeded, nil)
	tw, err := env.store.CreateWait(&store.Wait{
		AgentID: mate, ChatID: chat.ID, Kind: store.WaitKindTask,
		Params: `{"task_id":"` + watched.ID + `"}`,
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create task wait: %v", err)
	}
	env.server.evaluateWaits()
	if gotW, _ := env.store.GetWait(tw.ID, owner.User.ID); gotW.Status != store.WaitStatusDone {
		t.Fatalf("task wait status = %+v, want done", gotW)
	}

	// cancel_wait works and blocks a later resolution.
	cw, _ := env.store.CreateWait(&store.Wait{
		AgentID: mate, ChatID: chat.ID, Kind: store.WaitKindTimer,
		Params: `{"due_at":"` + past + `"}`,
	}, owner.User.ID)
	out, _ = env.server.execCancelWaitTool(p, []byte(`{"wait_id":"`+cw.ID+`"}`))
	if !strings.Contains(out, "Cancelled") {
		t.Fatalf("cancel_wait = %q", out)
	}
	env.server.evaluateWaits()
	if gotW, _ := env.store.GetWait(cw.ID, owner.User.ID); gotW.Status != store.WaitStatusCancelled {
		t.Fatalf("cancelled wait resolved anyway: %+v", gotW)
	}
	// Drain any wake follow-ups from the task-wait resolution too.
	deadline3 := time.Now().Add(10 * time.Second)
	for {
		all, _ := env.store.ListTasks(owner.User.ID, mate)
		running := false
		for _, tk := range all {
			if tk.Kind == store.TaskKindFollowup && tk.Status == store.TaskStatusRunning {
				running = true
			}
		}
		if !running || time.Now().After(deadline3) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestAutomationChecksDeliverySameConversation: pre-AI checks skip the
// model turn when nothing is new, reports post back to the source chat,
// and sameConversation reuses one chat across runs.
func TestAutomationChecksDeliverySameConversation(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "routine-up-owner@example.com")
	agentID := createTestAgent(t, env, owner.User.ID, "RoutineBot")
	env.server.AIProviders["chutes"] = &stubProvider{text: "daily report here"}

	source, err := env.store.SaveChat(&store.ChatRecord{Title: "source", AgentID: agentID, Kind: store.ChatKindThread}, owner.User.ID)
	if err != nil {
		t.Fatalf("source chat: %v", err)
	}

	// Checks gate: last run just happened, no failures since -> skipped.
	checked, err := env.store.CreateAutomation(&store.Automation{
		AgentID: agentID, Name: "checked", TaskPrompt: "check failures", Schedule: "every:1h",
		Checks: "task_failures",
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create checked: %v", err)
	}
	if err := env.store.MarkAutomationRan(checked.ID, true, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("seed last run: %v", err)
	}
	tasksBefore, _ := env.store.ListTasks(owner.User.ID, agentID)
	checkedFresh, _ := env.store.GetAutomation(checked.ID, owner.User.ID)
	env.server.runAutomationOnce(*checkedFresh, "schedule", nil)
	runs, _ := env.store.ListAutomationRuns(checked.ID, 5)
	if len(runs) == 0 || !strings.Contains(runs[0].Summary, "NOTHING NEW") {
		t.Fatalf("checks skip runs = %+v", runs)
	}
	tasksAfter, _ := env.store.ListTasks(owner.User.ID, agentID)
	if len(tasksAfter) != len(tasksBefore) {
		t.Fatalf("checks skip still executed a task: before=%d after=%d", len(tasksBefore), len(tasksAfter))
	}

	// Delivery to the source chat.
	deliver, err := env.store.CreateAutomation(&store.Automation{
		AgentID: agentID, Name: "Deliverable", TaskPrompt: "report", Schedule: "every:1h",
		SourceChatID: source.ID,
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create deliver: %v", err)
	}
	env.server.runAutomationOnce(*deliver, "schedule", nil)
	msgs, _ := env.store.ChatMessages(source.ID)
	found := false
	for _, m := range msgs {
		raw := ""
		if parts, ok := m["parts"].([]any); ok {
			for _, part := range parts {
				if pm, ok := part.(map[string]any); ok {
					if tx, ok := pm["text"].(string); ok {
						raw += tx
					}
				}
			}
		}
		if strings.Contains(raw, "Automation") && strings.Contains(raw, "daily report here") {
			found = true
		}
	}
	if !found {
		t.Fatalf("report not delivered to source chat: %v", msgs)
	}

	// Same conversation: two runs share one chat.
	same, err := env.store.CreateAutomation(&store.Automation{
		AgentID: agentID, Name: "sticky", TaskPrompt: "again", Schedule: "every:1h",
		SameConversation: true,
	}, owner.User.ID)
	if err != nil {
		t.Fatalf("create same: %v", err)
	}
	env.server.runAutomationOnce(*same, "schedule", nil)
	first, _ := env.store.GetAutomation(same.ID, owner.User.ID)
	env.server.runAutomationOnce(*first, "schedule", nil)
	second, _ := env.store.GetAutomation(same.ID, owner.User.ID)
	if first.ChatID == "" || second.ChatID != first.ChatID {
		t.Fatalf("sameConversation chats differ: %q vs %q", first.ChatID, second.ChatID)
	}
	msgs, _ = env.store.ChatMessages(first.ChatID)
	if len(msgs) < 4 {
		t.Fatalf("expected two runs in one chat, got %d messages", len(msgs))
	}
}
