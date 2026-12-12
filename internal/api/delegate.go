package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// delegate tool: run another agent as an asynchronous sub-agent for one
// subtask. The child runs as a durable background task in its own chat;
// its result is posted back into the parent chat when it finishes.

const maxDelegateDepth = 2

const delegateToolInputSchema = `{
  "type": "object",
  "properties": {
    "agent_id": {
      "type": "string",
      "description": "ID of the agent to delegate to, exactly as listed in the Delegation section"
    },
    "task": {
      "type": "string",
      "description": "The self-contained subtask for that agent, including all context it needs"
    },
    "consult": {
      "type": "boolean",
      "description": "True to ask a question instead of handing off work: the agent answers read-only (write tools stripped) and returns its judgement"
    },
    "file_ids": {
      "type": "array",
      "items": {"type": "string"},
      "description": "Optional attachment ids (from this conversation) to include in the subtask"
    },
    "reply": {
      "type": "string",
      "enum": ["resume", "none"],
      "description": "resume (default): you are woken with the result. none: one-way notice — the result is posted in this chat but you are NOT woken"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters (e.g. 'Delegando la revisión del capítulo'). Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["agent_id", "task"]
}`

func buildDelegateToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "delegate",
		Description: "Delegate a self-contained subtask to another agent (researcher, writer, reviewer...). The delegated agent runs with its own instructions, tools and skills and returns its result as text. Use it to parallelize independent research or to get a specialized pass on part of the work. Workspace writes and destructive tools are disabled inside delegated runs. consult=true asks a read-only question; reply=none sends a one-way notice (you are not woken with its result). You cannot delegate back to an ancestor agent — results return automatically.",
		InputSchema: delegateToolInputSchema,
	}
}

// buildDelegationPrompt lists the agents the current user may delegate to,
// for the system prompt of a run whose agent enables the delegate tool.
func (s *Server) buildDelegationPrompt(userID string) string {
	agents, err := s.Store.ListEffectiveAgents(userID)
	if err != nil || len(agents) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n### Delegation\nYou can delegate a self-contained subtask to another agent with the delegate tool. Available agents:\n")
	for _, ag := range agents {
		desc := strings.TrimSpace(ag.Description)
		if len(desc) > 160 {
			desc = desc[:160] + "…"
		}
		fmt.Fprintf(&b, "- %s (%s): %s\n", ag.ID, ag.Name, desc)
	}
	return b.String()
}

// resolveAgentPublicModelID maps an agent's configured model to a public
// model ID: a preset id resolves through the preset table, a full
// "provider/model" id passes through.
func (s *Server) resolveAgentPublicModelID(id string) (string, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "", false
	}
	if preset, err := s.Store.GetModelPreset(id); err == nil && preset.ModelID != "" {
		return preset.ModelID, true
	}
	if strings.Contains(id, "/") {
		return id, true
	}
	return "", false
}

type delegateInput struct {
	AgentID string   `json:"agent_id"`
	Task    string   `json:"task"`
	Consult bool     `json:"consult"`
	FileIDs []string `json:"file_ids"`
	Reply   string   `json:"reply"`
}

// spawnOpts carries the delegation variants shared by delegate,
// start_thread/burst and board assignments.
type spawnOpts struct {
	Consult        bool
	NoWake         bool
	ParentApproval string
	BoardItemID    string
	Preset         string
	Kind           string // task kind; "" = delegated
	ParentChatID   string // "" = use the run's chat
	Title          string // "" = "<agent> ⚡ <first line>"
}

// spawnChildTask creates the child chat + durable task and enqueues it.
// Returns (taskID, chatID, softError).
func (s *Server) spawnChildTask(p *chatRunParams, child *store.Agent, taskText string, opts spawnOpts) (string, string, string) {
	title := opts.Title
	if title == "" {
		title = child.Name + " \u26a1 " + firstLineOf(taskText, 60)
	}
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:     title,
		AgentID:   child.ID,
		Preset:    opts.Preset,
		ProjectID: p.projectID,
		Kind:      store.ChatKindTask,
	}, p.userID)
	if cErr != nil {
		return "", "", fmt.Sprintf("failed to create subtask chat: %v", cErr)
	}
	if _, pErr := s.persistTaskUserMessage(saved.ID, taskText); pErr != nil {
		return "", "", fmt.Sprintf("failed to persist subtask: %v", pErr)
	}
	kind := opts.Kind
	if kind == "" {
		kind = store.TaskKindDelegated
	}
	parentChatID := opts.ParentChatID
	if parentChatID == "" {
		parentChatID = p.chatID
	}
	origin := p.originChannel
	if origin == "" {
		origin = "web"
	}
	task, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:            child.ID,
		ChatID:             saved.ID,
		Kind:               kind,
		Title:              title,
		TaskPrompt:         taskText,
		ParentChatID:       parentChatID,
		OriginChannel:      origin,
		Depth:              p.delegateDepth + 1,
		ProjectID:          p.projectID,
		Consult:            opts.Consult,
		NoWake:             opts.NoWake,
		ParentApprovalMode: opts.ParentApproval,
		BoardItemID:        opts.BoardItemID,
	}, p.userID)
	if tErr != nil {
		return "", "", fmt.Sprintf("failed to create subtask: %v", tErr)
	}
	s.linkChatTask(saved.ID, p.userID, task.ID)
	s.enqueueTask(task.ID)
	return task.ID, saved.ID, ""
}

// isAncestorAgent walks the delegation chain above fromChatID and reports
// whether targetAgentID already appears as an ancestor agent (results
// return automatically, so delegating back up would loop).
func (s *Server) isAncestorAgent(ownerID, fromChatID, targetAgentID string) bool {
	chatID := fromChatID
	for hops := 0; hops < 10; hops++ {
		task, err := s.Store.GetTaskByChatID(ownerID, chatID)
		if err != nil || task == nil || task.ParentChatID == "" {
			return false
		}
		parent, err := s.Store.GetTaskByChatID(ownerID, task.ParentChatID)
		if err != nil || parent == nil {
			return false
		}
		if parent.AgentID == targetAgentID {
			return true
		}
		chatID = task.ParentChatID
	}
	return false
}

// strongerApprovalMode merges parent/child approval modes: the more
// permissive wins (ask < auto < never), mirroring OpenMausBot's delegated
// approval flow-down.
func strongerApprovalMode(a, b string) string {
	rank := func(m string) int {
		switch m {
		case "never":
			return 2
		case "auto":
			return 1
		default:
			return 0
		}
	}
	if rank(a) >= rank(b) {
		if a == "" {
			return "ask"
		}
		return a
	}
	if b == "" {
		return "ask"
	}
	return b
}

// filterConsultTools strips state-changing tools from a consult run.
func filterConsultTools(defs []ai.ToolDefinition) []ai.ToolDefinition {
	blocked := map[string]bool{
		"update_artifact": true, "remember": true, "create_bot": true,
		"trigger": true, "delete_trigger": true, "write_file": true,
		"edit_file": true, "delegate": true, "check_back": true,
		"wait_until": true, "cancel_wait": true, "memory_log": true,
		"propose_team_memory": true,
	}
	out := make([]ai.ToolDefinition, 0, len(defs))
	for _, d := range defs {
		if !blocked[d.Name] {
			out = append(out, d)
		}
	}
	return out
}

// execDelegateTool launches the subtask as a durable background task
// (rakazo-style async subagents): it returns immediately, the child runs
// in its own chat with its own lifecycle, and its result is posted back
// into the parent chat when it finishes (see runTaskExecution).
func (s *Server) execDelegateTool(ctx context.Context, p *chatRunParams, input json.RawMessage) (string, error) {
	if p.delegateDepth >= maxDelegateDepth {
		return "delegate: maximum delegation depth reached", nil
	}
	var params delegateInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid delegate params: %w", err)
	}
	params.AgentID = strings.TrimSpace(params.AgentID)
	params.Task = strings.TrimSpace(params.Task)
	if params.AgentID == "" || params.Task == "" {
		return "delegate: agent_id and task are required", nil
	}
	params.Task = truncateRunes(params.Task, 8000)
	child, err := s.Store.GetAgentForStream(params.AgentID, p.userID)
	if err != nil {
		return fmt.Sprintf("delegate: agent %q is not available to you", params.AgentID), nil
	}
	if pub, ok := s.resolveAgentPublicModelID(child.ModelID); ok {
		if err := s.Store.AssertModelAllowed(p.userID, pub); err != nil {
			return fmt.Sprintf("delegate: model %q is not allowed for your account", pub), nil
		}
	}
	if s.isAncestorAgent(p.userID, p.chatID, child.ID) {
		return "delegate: that agent is an ancestor in this delegation chain — its result returns here automatically; do not delegate back up", nil
	}

	taskText := params.Task
	if len(params.FileIDs) > 0 {
		files := s.loadAgentKnowledge(params.FileIDs, p.userID)
		for _, f := range files {
			taskText += "\n\n" + formatFileBlock(f.Filename, f.MediaType, ai.TruncateText(f.Text, 8000))
		}
	}
	parentApproval := p.approvalMode
	if parentApproval == "" && p.agentID != "" {
		if runAg, aerr := s.Store.GetAgentForStream(p.agentID, p.userID); aerr == nil && runAg != nil {
			parentApproval = approvalModeOf(runAg)
		}
	}
	taskID, chatID, soft := s.spawnChildTask(p, child, taskText, spawnOpts{
		Consult:        params.Consult,
		NoWake:         strings.TrimSpace(params.Reply) == "none",
		ParentApproval: parentApproval,
	})
	if soft != "" {
		return "delegate: " + soft, nil
	}
	if strings.TrimSpace(params.Reply) == "none" {
		return fmt.Sprintf("Notice sent to %q as background task %s (chat %s). You will not be woken with its result (reply=none).", child.Name, taskID, chatID), nil
	}
	return fmt.Sprintf("Delegated to %q as background task %s (chat %s). It is running now; when it finishes its result will be posted in this chat and you will be woken up to integrate it. Continue working on other parts meanwhile.", child.Name, taskID, chatID), nil
}

// wakeChatWithTaskPrompt wakes a chat's agent with a system-generated
// prompt WITHOUT persisting it as a user message (OpenMausBot
// cardContinuation shape; go-bot schedule/agent-message sources are
// likewise invisible in the public transcript): steering a live run
// when one is active, otherwise enqueueing a durable follow-up task
// whose TaskPrompt carries the instruction ephemerally. A second wake
// while a follow-up is pending appends to that follow-up's prompt
// instead of being lost. Returns false when no wake was possible —
// callers that need a visible trace persist their own notice line.
func (s *Server) wakeChatWithTaskPrompt(ownerID, chatID, agentID, prompt string) bool {
	// Per-chat lock (not a global wake mutex): the steer-vs-follow-up
	// decision only needs serialization within this chat, so wakes for
	// different chats no longer block each other behind DB I/O.
	unlock := s.lockChat(chatID)
	defer unlock()
	if active := s.activeStreams.get(chatID); active != nil && !active.isDone() {
		if s.queueSteer(chatID, prompt) {
			return true
		}
		// Queue full: do NOT fall through to a follow-up task — starting
		// one registers a new stream that supersedes/cancels this run.
		slog.Warn("wake: steering queue full, prompt not delivered", "chat", chatID)
		return false
	}
	if agentID == "" {
		return false
	}
	ag, err := s.Store.GetAgentForStream(agentID, ownerID)
	if err != nil || ag == nil {
		return false
	}
	if s.dailyQuotaExceeded(ownerID) {
		return false
	}
	if pending, pErr := s.Store.FindPendingFollowupTask(ownerID, chatID); pErr == nil && pending != nil {
		if aErr := s.Store.AppendTaskPrompt(pending.ID, prompt); aErr == nil {
			return true
		}
		// The follow-up started between find and append: fall through
		// and enqueue a fresh one carrying this prompt, rather than
		// reporting a wake that lost the prompt.
	}
	chat, cerr := s.Store.GetChat(chatID, ownerID)
	projectID := ""
	if cerr == nil && chat != nil {
		projectID = chat.ProjectID
	}
	follow, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:       ag.ID,
		ChatID:        chatID,
		Kind:          store.TaskKindFollowup,
		Title:         truncateRunes(ag.Name+" ↩ "+firstLineOf(prompt, 60), 480),
		TaskPrompt:    prompt,
		ProjectID:     projectID,
		OriginChannel: "system",
	}, ownerID)
	if tErr != nil {
		slog.Warn("failed to enqueue wake follow-up", "chat", chatID, "err", tErr)
		return false
	}
	s.enqueueTask(follow.ID)
	return true
}

// wakeChatWithMessage persists a message into a chat and wakes its agent:
// steering a live run when one is active, otherwise enqueueing a durable
// follow-up task in that chat (coalescing with a pending one). agentID
// may be "" for general chats (persist only, no wake-up possible).
// Reserved for messages that ARE the user's own words (Inbox replies);
// system-generated wakes use wakeChatWithTaskPrompt instead.
func (s *Server) wakeChatWithMessage(ownerID, chatID, agentID, msg string) bool {
	unlock := s.lockChat(chatID)
	defer unlock()
	if _, pErr := s.persistTaskUserMessage(chatID, msg); pErr != nil {
		slog.Warn("failed to post message to chat", "chat", chatID, "err", pErr)
		return false
	}
	if active := s.activeStreams.get(chatID); active != nil && !active.isDone() {
		if s.queueSteer(chatID, msg) {
			return true
		}
		// Queue full: the message is already persisted and rides the next
		// turn; a follow-up task would cancel the active run instead.
		slog.Warn("wake: steering queue full, message saved for next turn", "chat", chatID)
		return false
	}
	if agentID == "" {
		return false
	}
	ag, err := s.Store.GetAgentForStream(agentID, ownerID)
	if err != nil || ag == nil {
		return false
	}
	if s.dailyQuotaExceeded(ownerID) {
		return false
	}
	if pending, pErr := s.Store.HasPendingFollowupTask(ownerID, chatID); pErr == nil && pending {
		return true
	}
	chat, cerr := s.Store.GetChat(chatID, ownerID)
	projectID := ""
	if cerr == nil && chat != nil {
		projectID = chat.ProjectID
	}
	follow, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:    ag.ID,
		ChatID:     chatID,
		Kind:       store.TaskKindFollowup,
		Title:      truncateRunes(ag.Name+" ↩ "+firstLineOf(msg, 60), 480),
		TaskPrompt: msg,
		ProjectID:  projectID,
	}, ownerID)
	if tErr != nil {
		slog.Warn("failed to enqueue wake follow-up", "chat", chatID, "err", tErr)
		return false
	}
	s.enqueueTask(follow.ID)
	return true
}

// wakeParentAfterDelegated delivers a finished delegated task's result to its
// parent chat and wakes the parent agent (settlement pattern, OpenMausBot
// composeReport shape: the child final text only, as an ephemeral
// resume prompt — never persisted as a user message):
//
//   - parent run active: the result is queued as steering and drained between
//     steps of the live run;
//   - parent idle: a durable follow-up task is enqueued in the parent chat so
//     the parent agent integrates the result in a new turn. The follow-up is
//     a normal task row (queued recovery on restart applies); concurrent
//     settlements append to an already pending follow-up's prompt.
//
// Only when no wake-up is possible (no parent agent bound to the chat,
// quota exhausted) is the settlement persisted visibly, as an assistant
// bot line, so the result is still part of the conversation. Returns
// true when the parent was woken (steered or follow-up pending) — the
// caller then suppresses its own "task done" notification, since the
// parent's final answer carries the result.
func (s *Server) wakeParentAfterDelegated(task store.AgentTask, childName, status, body string) bool {
	parentChatID := task.ParentChatID
	msg := "[Delegated task " + task.ID + " by " + childName + " — " + status + "]\n" + body

	// Serialize the steer-vs-follow-up decision with follow-up creation so
	// two settlements finishing together cannot both spawn a follow-up, and
	// a settlement cannot slip between the active-stream check and enqueue.
	// Per-chat lock: settlements for different parents proceed in parallel.
	unlock := s.lockChat(parentChatID)
	defer unlock()

	visibleFallback := func() bool {
		if _, pErr := s.persistAssistantTextMessage(parentChatID, msg); pErr != nil {
			slog.Warn("failed to post delegated result to parent chat", "task", task.ID, "err", pErr)
		}
		return false
	}

	if active := s.activeStreams.get(parentChatID); active != nil && !active.isDone() {
		if s.queueSteer(parentChatID, msg) {
			slog.Info("delegated result steered into active parent run", "task", task.ID, "parent_chat", parentChatID)
			return true
		}
		// Queue full: a follow-up task would cancel the active parent run.
		// Persist the settlement visibly instead of losing it.
		slog.Warn("delegated settlement: steering queue full, persisting visibly", "task", task.ID, "parent_chat", parentChatID)
		return visibleFallback()
	}

	parentChat, err := s.Store.GetChat(parentChatID, task.OwnerID)
	if err != nil || parentChat.AgentID == "" {
		return visibleFallback()
	}
	parentAg, err := s.Store.GetAgentForStream(parentChat.AgentID, task.OwnerID)
	if err != nil {
		slog.Warn("delegated settlement: parent agent unavailable, no wake-up", "task", task.ID, "err", err)
		return visibleFallback()
	}
	if s.dailyQuotaExceeded(task.OwnerID) {
		return visibleFallback()
	}
	if pending, pErr := s.Store.FindPendingFollowupTask(task.OwnerID, parentChatID); pErr == nil && pending != nil {
		if aErr := s.Store.AppendTaskPrompt(pending.ID, msg); aErr == nil {
			slog.Info("delegated result coalesced into pending follow-up", "task", task.ID, "parent_chat", parentChatID)
			return true
		}
		// Follow-up started between find and append: fall through and
		// enqueue a fresh follow-up carrying this settlement.
	}

	follow, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:    parentAg.ID,
		ChatID:     parentChatID,
		Kind:       store.TaskKindFollowup,
		Title:      truncateRunes(parentAg.Name+" ↩ "+task.Title, 480),
		TaskPrompt: msg,
		ProjectID:  parentChat.ProjectID,
		// Ratchet: the follow-up inherits the child's depth, so repeated
		// delegate → settle → integrate cycles climb to maxDelegateDepth
		// and stop instead of ping-ponging forever.
		Depth:         task.Depth,
		OriginChannel: task.OriginChannel,
	}, task.OwnerID)
	if tErr != nil {
		slog.Warn("delegated settlement: failed to create follow-up task", "task", task.ID, "err", tErr)
		return visibleFallback()
	}
	// Deliberately no linkChatTask: the follow-up lives in the parent chat,
	// whose task_id (if any) belongs to the parent's own task.
	s.enqueueTask(follow.ID)
	slog.Info("delegated result follow-up enqueued", "task", task.ID, "followup", follow.ID, "parent_chat", parentChatID)
	return true
}
