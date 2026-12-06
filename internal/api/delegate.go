package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// delegate tool: run another agent as a sub-agent for one subtask. The
// child run reuses the parent provider/tools plumbing but is never
// persisted as chat messages (its result comes back as the tool output),
// denies workspace writes, has no MCP tools, and is depth-capped.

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

// delegateStepsFor resolves a delegated sub-agent's step cap: the child
// agent's own setting wins; otherwise the subtask is unlimited like other
// agent work (the parent run's timeout still bounds the whole tree).
func delegateStepsFor(child *store.Agent) int {
	if child.MaxSteps > 0 {
		return child.MaxSteps
	}
	return -1
}

type delegateInput struct {
	AgentID string `json:"agent_id"`
	Task    string `json:"task"`
}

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

	systemPrompt := child.SystemPrompt
	systemPrompt += renderSkillSections(s.resolveAgentSkills(child.Skills), skillHeaderBound)
	childKnowledge := s.loadAgentKnowledge(child.Knowledge, p.userID)
	systemPrompt += buildKnowledgeSection(capKnowledgeFiles(childKnowledge, knowledgeBudgetChars))
	webSearchActive, braveAPIKey := s.webSearchAvailabilityFor(child.Tools)
	childFetch := webSearchActive || slices.Contains(child.Tools, store.AgentToolFetchURL)
	if webSearchActive {
		systemPrompt += s.buildSearchSystemPrompt()
	} else if childFetch {
		systemPrompt += s.buildFetchSystemPrompt()
	}
	skills, sErr := s.Store.ListEnabledSkills()
	if sErr != nil {
		skills = nil
	}
	if len(skills) > 0 {
		systemPrompt += s.buildSkillsPromptWithResources(skills)
	}
	systemPrompt = s.applyUserContext(systemPrompt, "", "", "", "", p.userID)

	provider := p.provider
	model := p.model
	if pub, ok := s.resolveAgentPublicModelID(child.ModelID); ok {
		if err := s.Store.AssertModelAllowed(p.userID, pub); err != nil {
			return fmt.Sprintf("delegate: model %q is not allowed for your account", pub), nil
		}
		prov, upstream, perr := s.getProviderForModel(pub, ai.SessionForChat(p.chatID))
		if perr != nil {
			return fmt.Sprintf("delegate: provider unavailable for model %q: %v", pub, perr), nil
		}
		provider, model = prov, upstream
	}

	var projectExec ai.ToolExecFunc
	if p.projectExec != nil {
		projectExec = guardWriteTools(p.projectExec, false)
	}
	childParams := chatRunParams{
		chatID:          p.chatID,
		userID:          p.userID,
		model:           model,
		provider:        provider,
		providerID:      p.providerID,
		braveAPIKey:     braveAPIKey,
		webSearchActive: webSearchActive,
		projectExec:     projectExec,
		delegateDepth:   p.delegateDepth + 1,
		knowledgeFiles:  childKnowledge,
		active:          p.active,
		extraUsage:      p.extraUsage,
		// The child's sources/artifacts are recorded on the parent's
		// timeline (at the delegate step's position) instead of local
		// slices that were discarded, so they survive a reload.
		timeline: p.timeline,
	}
	childExec := s.chatToolExec(&childParams, p.active)
	tools := chatToolSet(chatToolOptions{
		webSearchActive: webSearchActive,
		fetchURL:        childFetch,
		delegate:        p.delegateDepth+1 < maxDelegateDepth,
		searchKnowledge: knowledgeOverflowsPrompt(childKnowledge),
		project:         p.projectExec != nil,
		loadSkill:       len(skills) > 0,
		agentTools:      child.Tools,
	})

	result, err := provider.ChatStream(ctx, ai.ChatRequest{
		Model:        model,
		Messages:     []ai.ChatMessage{{Role: "user", Content: params.Task}},
		System:       systemPrompt,
		Temperature:  child.Temperature,
		MaxToolSteps: delegateStepsFor(child),
		Tools:        tools,
		ToolExec:     childExec,
	}, nil)
	if p.extraUsage != nil {
		p.extraUsage.Add(result.Usage)
	}
	if err != nil {
		partial := ai.TruncateText(strings.TrimSpace(result.Text), 4000)
		return fmt.Sprintf("Delegated agent %q failed: %v\nPartial result:\n%s", child.Name, err, partial), nil
	}
	return fmt.Sprintf("Result from agent %q:\n%s", child.Name, ai.TruncateText(strings.TrimSpace(result.Text), 60_000)), nil
}
