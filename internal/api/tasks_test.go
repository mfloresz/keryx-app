package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"keryx-server/internal/store"
)

func waitTaskStatus(t *testing.T, env *apiTestEnv, taskID, ownerID, want string) *store.AgentTask {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		task, err := env.store.GetTask(taskID, ownerID)
		if err == nil && task.Status == want {
			return task
		}
		time.Sleep(50 * time.Millisecond)
	}
	task, _ := env.store.GetTask(taskID, ownerID)
	t.Fatalf("task %s never reached %q (status=%v lastError=%q)", taskID, want, taskStatusOf(task), taskErrorOf(task))
	return nil
}

func taskStatusOf(tk *store.AgentTask) string {
	if tk == nil {
		return "<nil>"
	}
	return tk.Status
}

func taskErrorOf(tk *store.AgentTask) string {
	if tk == nil {
		return ""
	}
	return tk.LastError
}

// TestAgentTaskLifecycle: create (own chat) -> queued -> succeeded, with
// the task's chat carrying kind=task and the user/assistant exchange.
func TestAgentTaskLifecycle(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "task@example.com")
	agentID := createTestAgent(t, env, u.User.ID, "Worker Bot")
	env.server.AIProviders["chutes"] = &stubProvider{text: "task output"}

	rec := doJSONRequest(t, env.handler, "POST", "/api/agents/"+agentID+"/tasks", u.Token, map[string]any{
		"taskPrompt": "Write the report for {date}",
	})
	assertStatus(t, rec, http.StatusCreated)
	var task store.AgentTask
	if err := json.Unmarshal(rec.Body.Bytes(), &task); err != nil {
		t.Fatalf("decode task: %v", err)
	}
	if task.ChatID == "" || task.Status != store.TaskStatusQueued {
		t.Fatalf("expected queued task with chat, got %+v", task)
	}

	done := waitTaskStatus(t, env, task.ID, u.User.ID, store.TaskStatusSucceeded)
	if done.Attempts != 1 {
		t.Errorf("expected 1 attempt, got %d", done.Attempts)
	}

	chat, err := env.store.GetChat(task.ChatID, u.User.ID)
	if err != nil {
		t.Fatalf("get task chat: %v", err)
	}
	if chat.Kind != store.ChatKindTask || chat.TaskID != task.ID {
		t.Errorf("chat kind/task=%q/%q, want task/%s", chat.Kind, chat.TaskID, task.ID)
	}
	var messages []map[string]any
	if err := json.Unmarshal(chat.Messages, &messages); err != nil || len(messages) != 2 {
		t.Fatalf("expected 2 messages, got %v (%v)", len(messages), err)
	}
	if text := uiMessageText(messages[1]); text != "task output" {
		t.Errorf("expected assistant output, got %q", text)
	}
}

// TestAgentHomeChatIdempotent: the home-chat endpoint creates once and
// returns the same conversation afterwards.
func TestAgentHomeChatIdempotent(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "home@example.com")
	agentID := createTestAgent(t, env, u.User.ID, "Ada")

	rec := doJSONRequest(t, env.handler, "POST", "/api/agents/"+agentID+"/home-chat", u.Token, nil)
	assertStatus(t, rec, http.StatusCreated)
	var first struct {
		ChatID string `json:"chatId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &first); err != nil || first.ChatID == "" {
		t.Fatalf("decode first: %v (%s)", err, rec.Body.String())
	}

	rec2 := doJSONRequest(t, env.handler, "POST", "/api/agents/"+agentID+"/home-chat", u.Token, nil)
	assertStatus(t, rec2, http.StatusOK)
	var second struct {
		ChatID string `json:"chatId"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &second); err != nil {
		t.Fatalf("decode second: %v", err)
	}
	if second.ChatID != first.ChatID {
		t.Fatalf("home chat changed: %s -> %s", first.ChatID, second.ChatID)
	}

	chat, err := env.store.GetChat(first.ChatID, u.User.ID)
	if err != nil {
		t.Fatalf("get home chat: %v", err)
	}
	if chat.Kind != store.ChatKindHome || chat.AgentID != agentID {
		t.Errorf("home chat kind/agent=%q/%q", chat.Kind, chat.AgentID)
	}
}

// TestTaskRetryAfterFailure: a failed task can be retried and succeeds in
// the same chat.
func TestTaskRetryAfterFailure(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "retry@example.com")
	agentID := createTestAgent(t, env, u.User.ID, "Retry Bot")
	env.server.AIProviders["chutes"] = &stubProvider{text: "second try output"}

	chatSaved, err := env.store.SaveChat(&store.ChatRecord{
		Title:   "Retry Bot task",
		AgentID: agentID,
		Kind:    store.ChatKindTask,
	}, u.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}
	if _, err := env.server.persistTaskUserMessage(chatSaved.ID, "Do the thing"); err != nil {
		t.Fatalf("persist: %v", err)
	}
	task, err := env.store.CreateTask(&store.AgentTask{
		AgentID:    agentID,
		ChatID:     chatSaved.ID,
		Kind:       store.TaskKindManual,
		Title:      "t",
		TaskPrompt: "Do the thing",
	}, u.User.ID)
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if err := env.store.UpdateTaskStatus(task.ID, store.TaskStatusFailed, func(tk *store.AgentTask) {
		tk.Attempts = 1 // simulate the first (failed) execution
		tk.LastError = "boom"
	}); err != nil {
		t.Fatalf("fail task: %v", err)
	}

	rec := doJSONRequest(t, env.handler, "POST", "/api/tasks/"+task.ID+"/retry", u.Token, nil)
	assertStatus(t, rec, http.StatusOK)

	done := waitTaskStatus(t, env, task.ID, u.User.ID, store.TaskStatusSucceeded)
	if done.Attempts != 2 {
		t.Errorf("expected 2 attempts after retry, got %d", done.Attempts)
	}
	if !strings.Contains(done.Summary, "second try output") {
		t.Errorf("expected summary from retry, got %q", done.Summary)
	}
}

// TestAgentThreadCreation: a bot thread is a chat bound to the agent with
// kind=thread (it lives in the agent panel, not generic recents).
func TestAgentThreadCreation(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "thread@example.com")
	agentID := createTestAgent(t, env, u.User.ID, "Thread Bot")

	rec := doJSONRequest(t, env.handler, "POST", "/api/agents/"+agentID+"/threads", u.Token, nil)
	assertStatus(t, rec, http.StatusCreated)
	var created struct {
		ChatID string `json:"chatId"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || created.ChatID == "" {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
	chat, err := env.store.GetChat(created.ChatID, u.User.ID)
	if err != nil {
		t.Fatalf("get thread chat: %v", err)
	}
	if chat.Kind != store.ChatKindThread || chat.AgentID != agentID {
		t.Errorf("thread kind/agent=%q/%q", chat.Kind, chat.AgentID)
	}
}

// TestClearChatResetsConversation: clear deletes all messages and wipes
// the rolling summary so deleted history cannot be re-injected.
func TestClearChatResetsConversation(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "clear@example.com")

	saved, err := env.store.SaveChat(&store.ChatRecord{Title: "To clear"}, u.User.ID)
	if err != nil {
		t.Fatalf("save chat: %v", err)
	}
	if _, err := env.server.persistTaskUserMessage(saved.ID, "hello"); err != nil {
		t.Fatalf("persist: %v", err)
	}
	// Seed a summary as if a long conversation had been compacted.
	loaded, err := env.store.GetChat(saved.ID, u.User.ID)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	loaded.Summary = "old summary of deleted things"
	loaded.SummaryThrough = "x"
	if _, err := env.store.SaveChat(loaded, u.User.ID); err != nil {
		t.Fatalf("seed summary: %v", err)
	}

	rec := doJSONRequest(t, env.handler, "POST", "/api/chats/"+saved.ID+"/clear", u.Token, nil)
	assertStatus(t, rec, http.StatusOK)

	msgs, err := env.store.ChatMessages(saved.ID)
	if err != nil {
		t.Fatalf("list messages: %v", err)
	}
	if len(msgs) != 0 {
		t.Fatalf("expected 0 messages after clear, got %d", len(msgs))
	}
	after, err := env.store.GetChat(saved.ID, u.User.ID)
	if err != nil {
		t.Fatalf("reload after: %v", err)
	}
	if after.Summary != "" || after.SummaryThrough != "" {
		t.Errorf("summary not reset: summary=%q through=%q", after.Summary, after.SummaryThrough)
	}
	if after.Title != "To clear" {
		t.Errorf("title should survive clear, got %q", after.Title)
	}
}
