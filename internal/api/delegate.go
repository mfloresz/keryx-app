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
		Description: "Delegate a self-contained subtask to another agent (researcher, writer, reviewer...). The delegated agent runs with its own instructions, tools and skills and returns its result as text. Use it to parallelize independent research or to get a specialized pass on part of the work. Workspace writes and destructive tools are disabled inside delegated runs.",
		InputSchema: delegateToolInputSchema,
	}
}

// buildDelegationPrompt lists the agents the current user may delegate to,
// for the system prompt of a run whose agent enables the delegate tool.
func (s *Server) buildDelegationPrompt(userID string) string {
	agents, err := s.Store.ListEffectiveAgents(userID, false)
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
	AgentID string `json:"agent_id"`
	Task    string `json:"task"`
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
	if len(params.Task) > 8000 {
		params.Task = params.Task[:8000]
	}
	child, err := s.Store.GetAgentForStream(params.AgentID, p.userID)
	if err != nil {
		return fmt.Sprintf("delegate: agent %q is not available to you", params.AgentID), nil
	}
	if pub, ok := s.resolveAgentPublicModelID(child.ModelID); ok {
		if err := s.Store.AssertModelAllowed(p.userID, pub); err != nil {
			return fmt.Sprintf("delegate: model %q is not allowed for your account", pub), nil
		}
	}

	title := child.Name + " \u26a1 " + firstLineOf(params.Task, 60)
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:     title,
		AgentID:   child.ID,
		ProjectID: p.projectID,
		Kind:      store.ChatKindTask,
	}, p.userID)
	if cErr != nil {
		return fmt.Sprintf("delegate: failed to create subtask chat: %v", cErr), nil
	}
	if _, pErr := s.persistTaskUserMessage(saved.ID, params.Task); pErr != nil {
		return fmt.Sprintf("delegate: failed to persist subtask: %v", pErr), nil
	}
	task, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:      child.ID,
		ChatID:       saved.ID,
		Kind:         store.TaskKindDelegated,
		Title:        title,
		TaskPrompt:   params.Task,
		ParentChatID: p.chatID,
		Depth:        p.delegateDepth + 1,
		ProjectID:    p.projectID,
	}, p.userID)
	if tErr != nil {
		return fmt.Sprintf("delegate: failed to create subtask: %v", tErr), nil
	}
	s.linkChatTask(saved.ID, p.userID, task.ID)
	s.enqueueTask(task.ID)
	return fmt.Sprintf("Delegated to %q as background task %s (chat %s). It is running now; when it finishes its result will be posted in this chat and you will be woken up to integrate it. Continue working on other parts meanwhile.", child.Name, task.ID, saved.ID), nil
}

// wakeParentAfterDelegated delivers a finished delegated task's result to its
// parent chat and wakes the parent agent (settlement pattern):
//
//   - parent run active: the result is queued as steering and drained between
//     steps of the live run;
//   - parent idle: a durable follow-up task is enqueued in the parent chat so
//     the parent agent integrates the result in a new turn. The follow-up is
//     a normal task row (queued recovery on restart applies); concurrent
//     settlements coalesce into an already pending follow-up, whose history
//     snapshot includes every settlement posted before it starts.
//
// The settlement message is always persisted first, so even when no wake-up
// is possible (no parent agent bound to the chat, quota exhausted) the result
// is part of the conversation and the next user turn sees it. Returns true
// when the parent was woken (steered or follow-up pending) — the caller then
// suppresses its own "task done" notification, since the parent's final
// answer (or the follow-up's notification) carries the result.
func (s *Server) wakeParentAfterDelegated(task store.AgentTask, childName, status, body string) bool {
	parentChatID := task.ParentChatID
	msg := "[Delegated task " + task.ID + " by " + childName + " — " + status + "]\n" + body

	// Serialize the steer-vs-follow-up decision with follow-up creation so
	// two settlements finishing together cannot both spawn a follow-up, and
	// a settlement cannot slip between the active-stream check and enqueue.
	s.wakeMu.Lock()
	defer s.wakeMu.Unlock()

	if _, pErr := s.persistTaskUserMessage(parentChatID, msg); pErr != nil {
		slog.Warn("failed to post delegated result to parent chat", "task", task.ID, "error", pErr)
		return false
	}

	if active := s.activeStreams.get(parentChatID); active != nil && !active.isDone() {
		s.queueSteer(parentChatID, msg)
		slog.Info("delegated result steered into active parent run", "task", task.ID, "parentChat", parentChatID)
		return true
	}

	parentChat, err := s.Store.GetChat(parentChatID, task.OwnerID)
	if err != nil || parentChat.AgentID == "" {
		return false
	}
	parentAg, err := s.Store.GetAgentForStream(parentChat.AgentID, task.OwnerID)
	if err != nil {
		slog.Warn("delegated settlement: parent agent unavailable, no wake-up", "task", task.ID, "error", err)
		return false
	}
	if s.dailyQuotaExceeded(task.OwnerID) {
		return false
	}
	if pending, pErr := s.Store.HasPendingFollowupTask(task.OwnerID, parentChatID); pErr == nil && pending {
		slog.Info("delegated result coalesced into pending follow-up", "task", task.ID, "parentChat", parentChatID)
		return true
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
		Depth: task.Depth,
	}, task.OwnerID)
	if tErr != nil {
		slog.Warn("delegated settlement: failed to create follow-up task", "task", task.ID, "error", tErr)
		return false
	}
	// Deliberately no linkChatTask: the follow-up lives in the parent chat,
	// whose task_id (if any) belongs to the parent's own task.
	s.enqueueTask(follow.ID)
	slog.Info("delegated result follow-up enqueued", "task", task.ID, "followup", follow.ID, "parentChat", parentChatID)
	return true
}
