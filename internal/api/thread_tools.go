package api

import (
	"encoding/json"
	"fmt"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// Thread tools (modeled on OpenMausBot): list/close/rename threads,
// set the main (home) thread, start a thread on yourself (optionally on
// another model), burst parallel self-threads, and assignment_status to
// read back delegated work. Agent runs only.

const listThreadsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const closeThreadInputSchema = `{
  "type": "object",
  "properties": {
    "thread_id": {"type": "string", "description": "ID of the thread (chat) to close; from list_threads"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["thread_id"]
}`

const renameThreadInputSchema = `{
  "type": "object",
  "properties": {
    "thread_id": {"type": "string", "description": "ID of the thread (chat) to rename"},
    "title": {"type": "string", "description": "New title (max 500 chars)"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["thread_id", "title"]
}`

const setMainThreadInputSchema = `{
  "type": "object",
  "properties": {
    "thread_id": {"type": "string", "description": "ID of your thread to make your main (home) conversation. Omit to use the current chat."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const startThreadInputSchema = `{
  "type": "object",
  "properties": {
    "prompt": {"type": "string", "description": "Complete self-contained instruction for the new thread (it does not see this conversation)"},
    "title": {"type": "string", "description": "Optional short title for the new thread"},
    "model_selection": {"type": "string", "description": "Optional model preset id (from list_models) for this thread only"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["prompt"]
}`

const burstInputSchema = `{
  "type": "object",
  "properties": {
    "items": {
      "type": "array",
      "maxItems": 8,
      "items": {
        "type": "object",
        "properties": {
          "prompt": {"type": "string"},
          "title": {"type": "string"},
          "model_selection": {"type": "string"}
        },
        "required": ["prompt"]
      },
      "description": "Independent parts to run in parallel threads of yours; one merged result wakes you back here"
    },
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["items"]
}`

const assignmentStatusInputSchema = `{
  "type": "object",
  "properties": {
    "task_id": {"type": "string", "description": "A delegated task id (from a delegate receipt). Omit to list everything this conversation delegated and still waits on."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

func buildThreadToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "list_threads", Description: "List your threads (conversations) and threads delegated from this chat: id, title, state (running/queued/idle/closed). Use before close/rename/set_main or to find a thread id.", InputSchema: listThreadsInputSchema},
		{Name: "close_thread", Description: "Mark one of your threads finished: it leaves the person's chat lists (history kept, direct links still work). Only for threads you opened or your own; never the main thread.", InputSchema: closeThreadInputSchema},
		{Name: "rename_thread", Description: "Rename one of your threads (max 500 chars).", InputSchema: renameThreadInputSchema},
		{Name: "set_main_thread", Description: "Make a thread (default: this chat) your main/home conversation — the one that opens for your agent by default.", InputSchema: setMainThreadInputSchema},
		{Name: "start_thread", Description: "Open a separate job on YOURSELF: a new conversation with its own history and run, shown to the person as a thread under you. This is not a delegation to a teammate. Optionally on another model (preset id from list_models). The result wakes you back here.", InputSchema: startThreadInputSchema},
		{Name: "burst", Description: "Run many independent parts in parallel threads of yours (max 8), with one merged result back here. Use when the person asks to burst/parallelize or the work splits cleanly.", InputSchema: burstInputSchema},
		{Name: "assignment_status", Description: "Read-only: one delegated task's status/outcome by id, or (no id) everything this conversation delegated and still waits on.", InputSchema: assignmentStatusInputSchema},
	}
}

// buildThreadPromptSection accompanies the thread tools in agent runs.
func buildThreadPromptSection() string {
	return "\n\n### Threads\n" +
		"You manage your own conversations with the thread tools: start_thread/burst open parallel jobs on yourself (result wakes you back here), list_threads/close_thread/rename_thread/set_main_thread organize them, and assignment_status reads back delegated work without waiting blindly."
}

func (s *Server) threadRunAgent(p *chatRunParams) (*store.Agent, string) {
	if p.agentID == "" {
		return nil, "threads: only available inside an agent chat"
	}
	ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
	if err != nil || ag == nil {
		return nil, "threads: current agent is not available"
	}
	return ag, ""
}

func (s *Server) loadOwnThread(p *chatRunParams, runAg *store.Agent, threadID string) (*store.ChatRecord, string) {
	chat, err := s.Store.GetChat(strings.TrimSpace(threadID), p.userID)
	if err != nil || chat == nil {
		return nil, "threads: thread not found"
	}
	if chat.AgentID != runAg.ID && !runAg.IsPrincipal {
		return nil, "threads: that is not one of your threads"
	}
	return chat, ""
}

func (s *Server) threadState(chat *store.ChatRecord) string {
	if chat.Closed {
		return "closed"
	}
	if active := s.activeStreams.get(chat.ID); active != nil && !active.isDone() {
		return "running"
	}
	if task, err := s.Store.GetTaskByChatID(chat.OwnerID, chat.ID); err == nil && task != nil {
		switch task.Status {
		case store.TaskStatusRunning:
			return "running"
		case store.TaskStatusQueued:
			return "queued"
		}
	}
	return "idle"
}

func (s *Server) execListThreadsTool(p *chatRunParams) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	chats, err := s.Store.ListChatsByAgent(p.userID, runAg.ID, 50)
	if err != nil {
		return "", fmt.Errorf("list_threads: %w", err)
	}
	var b strings.Builder
	for i := range chats {
		fmt.Fprintf(&b, "- %s (%s) [%s] %q\n", chats[i].ID, chats[i].Kind, s.threadState(&chats[i]), firstLineOf(chats[i].Title, 80))
	}
	if children, cerr := s.Store.ListTasksByParentChat(p.userID, p.chatID); cerr == nil {
		for _, t := range children {
			fmt.Fprintf(&b, "- delegated task %s -> chat %s [%s] %q\n", t.ID, t.ChatID, t.Status, firstLineOf(t.Title, 80))
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "No threads yet in this scope.", nil
	}
	return out, nil
}

func (s *Server) execCloseThreadTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		ThreadID string `json:"thread_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid close_thread params: %w", err)
	}
	chat, refuse := s.loadOwnThread(p, runAg, params.ThreadID)
	if refuse != "" {
		return refuse, nil
	}
	if chat.Kind == store.ChatKindHome {
		return "close_thread: the main thread cannot be closed; set_main_thread another thread first", nil
	}
	chat.Closed = true
	if _, err := s.Store.SaveChat(chat, p.userID); err != nil {
		return "", fmt.Errorf("close_thread: %w", err)
	}
	return fmt.Sprintf("Thread %s (%q) closed. It leaves the chat lists; history is kept.", chat.ID, firstLineOf(chat.Title, 80)), nil
}

func (s *Server) execRenameThreadTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		ThreadID string `json:"thread_id"`
		Title    string `json:"title"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid rename_thread params: %w", err)
	}
	title := strings.TrimSpace(params.Title)
	if title == "" || len(title) > 500 {
		return "rename_thread: title is required (max 500 chars)", nil
	}
	chat, refuse := s.loadOwnThread(p, runAg, params.ThreadID)
	if refuse != "" {
		return refuse, nil
	}
	chat.Title = title
	if _, err := s.Store.SaveChat(chat, p.userID); err != nil {
		return "", fmt.Errorf("rename_thread: %w", err)
	}
	return fmt.Sprintf("Thread %s renamed to %q.", chat.ID, title), nil
}

func (s *Server) execSetMainThreadTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		ThreadID string `json:"thread_id"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &params); err != nil {
			return "", fmt.Errorf("invalid set_main_thread params: %w", err)
		}
	}
	threadID := strings.TrimSpace(params.ThreadID)
	if threadID == "" {
		threadID = p.chatID
	}
	chat, refuse := s.loadOwnThread(p, runAg, threadID)
	if refuse != "" {
		return refuse, nil
	}
	// Demote the previous home thread of this agent, promote the target.
	if prev, ferr := s.Store.FindAgentHomeChat(p.userID, chat.AgentID); ferr == nil && prev != nil && prev.ID != chat.ID {
		prev.Kind = store.ChatKindThread
		if _, serr := s.Store.SaveChat(prev, p.userID); serr != nil {
			return "", fmt.Errorf("set_main_thread: %w", serr)
		}
	}
	chat.Kind = store.ChatKindHome
	chat.Closed = false
	if _, err := s.Store.SaveChat(chat, p.userID); err != nil {
		return "", fmt.Errorf("set_main_thread: %w", err)
	}
	return fmt.Sprintf("Thread %s (%q) is now your main conversation.", chat.ID, firstLineOf(chat.Title, 80)), nil
}

type startThreadItem struct {
	Prompt         string `json:"prompt"`
	Title          string `json:"title"`
	ModelSelection string `json:"model_selection"`
}

func (s *Server) spawnSelfThread(p *chatRunParams, runAg *store.Agent, item startThreadItem) (string, string, string) {
	prompt := strings.TrimSpace(item.Prompt)
	if prompt == "" {
		return "", "", "prompt is required"
	}
	// The store bounds task prompts to 20000 BYTES (validateTaskInput);
	// a rune cap would let multibyte prompts through here and fail there.
	prompt = truncateBytes(prompt, 20000)
	preset := strings.TrimSpace(item.ModelSelection)
	if preset != "" {
		if _, err := s.Store.GetModelPreset(preset); err != nil && !strings.Contains(preset, "/") {
			return "", "", fmt.Sprintf("unknown model_selection %q (see list_models)", preset)
		}
	}
	title := strings.TrimSpace(item.Title)
	taskID, chatID, soft := s.spawnChildTask(p, runAg, prompt, spawnOpts{
		Preset: preset,
		Title:  title,
	})
	if soft != "" {
		return "", "", soft
	}
	return taskID, chatID, ""
}

func (s *Server) execStartThreadTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	if p.delegateDepth >= maxDelegateDepth {
		return "start_thread: maximum delegation depth reached", nil
	}
	var params startThreadItem
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid start_thread params: %w", err)
	}
	taskID, chatID, soft := s.spawnSelfThread(p, runAg, params)
	if soft != "" {
		return "start_thread: " + soft, nil
	}
	return fmt.Sprintf("Started thread %s on yourself (task %s). It runs now; its result will wake you back here.", chatID, taskID), nil
}

func (s *Server) execBurstTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.threadRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	if p.delegateDepth >= maxDelegateDepth {
		return "burst: maximum delegation depth reached", nil
	}
	var params struct {
		Items []startThreadItem `json:"items"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid burst params: %w", err)
	}
	if len(params.Items) == 0 || len(params.Items) > 8 {
		return "burst: provide 1..8 items", nil
	}
	var b strings.Builder
	for i, item := range params.Items {
		taskID, chatID, soft := s.spawnSelfThread(p, runAg, item)
		if soft != "" {
			fmt.Fprintf(&b, "- item %d failed: %s\n", i+1, soft)
			continue
		}
		fmt.Fprintf(&b, "- item %d: thread %s (task %s)\n", i+1, chatID, taskID)
	}
	b.WriteString("All burst threads are running now; their results will wake you back here merged into this conversation. End your turn after bursting.")
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execAssignmentStatusTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		TaskID string `json:"task_id"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &params); err != nil {
			return "", fmt.Errorf("invalid assignment_status params: %w", err)
		}
	}
	if strings.TrimSpace(params.TaskID) != "" {
		task, err := s.Store.GetTask(strings.TrimSpace(params.TaskID), p.userID)
		if err != nil || task == nil {
			return "assignment_status: task not found", nil
		}
		agentName := task.AgentID
		if ag, aerr := s.Store.GetAgentForStream(task.AgentID, p.userID); aerr == nil && ag != nil {
			agentName = ag.Name
		}
		return fmt.Sprintf("Task %s (%q) for agent %s: status=%s chat=%s summary=%q error=%q",
			task.ID, firstLineOf(task.Title, 80), agentName, task.Status, task.ChatID,
			firstLineOf(task.Summary, 300), firstLineOf(task.LastError, 200)), nil
	}
	children, err := s.Store.ListTasksByParentChat(p.userID, p.chatID)
	if err != nil {
		return "", fmt.Errorf("assignment_status: %w", err)
	}
	if len(children) == 0 {
		return "Nothing delegated from this conversation is outstanding.", nil
	}
	var b strings.Builder
	for _, t := range children {
		fmt.Fprintf(&b, "- task %s chat=%s status=%s %q\n", t.ID, t.ChatID, t.Status, firstLineOf(t.Title, 80))
	}
	return strings.TrimSpace(b.String()), nil
}
