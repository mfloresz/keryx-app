package api

import (
	"context"
	"encoding/json"
	"fmt"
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
	return fmt.Sprintf("Delegated to %q as background task %s (chat %s). It is running now; its result will be posted in this chat when it finishes. Continue working on other parts meanwhile.", child.Name, task.ID, saved.ID), nil
}
