package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"keryx-server/internal/ai"
)

// Info/self tools (modeled on OpenMausBot core tools): usage_limits,
// list_models, session_search, decide, extract, memory_log,
// propose_team_memory, skills_list. Registered together in agent and
// general runs (infoTools); agent-scoped ones refuse in general chats.

const usageLimitsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit if unsure."}
  }
}`

const listModelsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit if unsure."}
  }
}`

const sessionSearchInputSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "description": "Search terms for earlier conversations"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["query"]
}`

const decideInputSchema = `{
  "type": "object",
  "properties": {
    "state": {"type": "string", "description": "What to judge: text or JSON describing the state"},
    "questions": {
      "type": "object",
      "description": "Up to 8 questions. Each: id -> {\"type\":\"choice\",\"instructions\":\"...\",\"options\":{\"key\":\"meaning\"}} | {\"type\":\"yesno\",\"instructions\":\"...\"} | {\"type\":\"score\",\"instructions\":\"...\",\"levels\":[\"lowest\",...]}"
    },
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["state", "questions"]
}`

const extractInputSchema = `{
  "type": "object",
  "properties": {
    "fields": {
      "type": "object",
      "description": "Up to 30 fields: name -> {\"type\":\"string|number|date|boolean|enum\",\"description\":\"...\",\"options\":[...]}. Missing values must be null."
    },
    "text": {"type": "string", "description": "Text (or JSON) to read the fields out of"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["fields", "text"]
}`

const memoryLogInputSchema = `{
  "type": "object",
  "properties": {
    "text": {"type": "string", "description": "One line: what just happened (an event worth tracing), not a durable fact — facts go in remember. Max 500 chars."}
  },
  "required": ["text"]
}`

const teamMemoryInputSchema = `{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["save", "forget"], "description": "save: store a fact shared by ALL of the user's agents. forget: delete by memory_id"},
    "content": {"type": "string", "description": "save: the fact/decision to share with every agent (not a secret)"},
    "memory_id": {"type": "string", "description": "forget: id of the shared memory to delete"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["action"]
}`

const skillsListInputSchema = `{
  "type": "object",
  "properties": {
    "query": {"type": "string", "description": "Optional filter: only skills whose name/description contains this"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

func buildInfoToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "usage_limits", Description: "Show the user's usage limits and current consumption: today's tokens vs daily quota, automations count (max 20), agents count (max 50).", InputSchema: usageLimitsInputSchema},
		{Name: "list_models", Description: "List the model presets configured for this user (ids usable as model_selection / agent model pins) and the current run's model. Use before proposing a model change or starting a thread on another model.", InputSchema: listModelsInputSchema},
		{Name: "session_search", Description: "Search earlier conversations (your own chats as this agent, or general chats in a general run) by keywords. Returns matching message snippets with chat titles. Other agents' private history is excluded.", InputSchema: sessionSearchInputSchema},
		{Name: "decide", Description: "Ask a decision model typed questions about a state; it answers with probabilities/choices and cannot act. Use for judging state, not for doing work.", InputSchema: decideInputSchema},
		{Name: "extract", Description: "Read typed values out of text into a JSON object (null where absent). Not for long sums or table totals.", InputSchema: extractInputSchema},
		{Name: "memory_log", Description: "Write one line to your activity log: what just happened and when, worth tracing later. Durable facts about the user belong in remember, not here. Agent chats only.", InputSchema: memoryLogInputSchema},
		{Name: "propose_team_memory", Description: "Save (or forget) a fact shared by ALL of the user's agents — a team fact or decision everyone should know. Applies at once; the user can delete it anytime in Memories settings. Never store secrets.", InputSchema: teamMemoryInputSchema},
		{Name: "skills_list", Description: "List this agent's skills (private + assigned, enabled and disabled) or, in a general chat, the panel skills. Pass query to find a skill for a task before load_skill.", InputSchema: skillsListInputSchema},
	}
}

func (s *Server) execUsageLimitsTool(p *chatRunParams) (string, error) {
	used, uerr := s.Store.GetUserTokensToday(p.userID)
	if uerr != nil {
		slog.Warn("usage_limits: failed to read today's tokens", "err", uerr, "user", p.userID)
	}
	quota := s.dailyQuotaLimit()
	var b strings.Builder
	if quota > 0 {
		fmt.Fprintf(&b, "Daily token quota: %d used today of %d (%.0f%%).\n", used, quota, float64(used)*100/float64(quota))
	} else {
		fmt.Fprintf(&b, "Daily token quota: unlimited (%d tokens used today).\n", used)
	}
	if autos, err := s.Store.ListAutomations(p.userID); err == nil {
		fmt.Fprintf(&b, "Automations: %d of 20.\n", len(autos))
	}
	if agents, err := s.Store.ListEffectiveAgents(p.userID); err == nil {
		fmt.Fprintf(&b, "Agents: %d of 50.\n", len(agents))
	}
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execListModelsTool(p *chatRunParams) (string, error) {
	presets, err := s.Store.GetModelPresets()
	if err != nil {
		return "", fmt.Errorf("list_models: %w", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Current run model: %s\n", p.model)
	if p.agentID != "" {
		if ag, aerr := s.Store.GetAgentForStream(p.agentID, p.userID); aerr == nil && ag != nil && ag.ModelID != "" {
			fmt.Fprintf(&b, "This agent's pinned model: %s\n", ag.ModelID)
		}
	}
	b.WriteString("Presets (id — label — model):\n")
	for _, pr := range presets {
		fmt.Fprintf(&b, "- %s — %s — %s\n", pr.PresetID, pr.Label, pr.ModelID)
	}
	if len(presets) == 0 {
		b.WriteString("- (none configured)\n")
	}
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execSessionSearchTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid session_search params: %w", err)
	}
	params.Query = strings.TrimSpace(params.Query)
	if params.Query == "" {
		return "session_search: query is required", nil
	}
	hits, err := s.Store.SearchChatMessages(p.userID, params.Query, 50)
	if err != nil {
		return "", fmt.Errorf("session_search: %w", err)
	}
	var b strings.Builder
	shown := 0
	for _, h := range hits {
		chat, cerr := s.Store.GetChat(h.ChatID, p.userID)
		if cerr != nil {
			continue
		}
		// Scope: an agent run only sees its own chats; a general run only
		// general chats. (Group chats carry the master agent id.)
		if chat.AgentID != p.agentID {
			continue
		}
		fmt.Fprintf(&b, "- [%s] %s (%s, %s): %s\n", h.ChatTitle, h.ChatID, h.Role, h.CreatedAt, firstLineOf(h.Snippet, 200))
		shown++
		if shown >= 20 {
			break
		}
	}
	if shown == 0 {
		return "No earlier conversations match that query in this scope.", nil
	}
	return strings.TrimSpace(b.String()), nil
}

// helperModelAnswer runs one non-streaming completion on the run's model
// (decide/extract helpers). Returns the raw text.
func (s *Server) helperModelAnswer(ctx context.Context, p *chatRunParams, system, prompt string) (string, error) {
	if p.provider == nil {
		return "", fmt.Errorf("no model available for helper call")
	}
	text, err := p.provider.Chat(ctx, ai.ChatRequest{
		Model:  p.model,
		System: system,
		Messages: []ai.ChatMessage{
			{Role: "user", Content: prompt},
		},
	})
	if err != nil {
		return "", err
	}
	return ai.TruncateText(strings.TrimSpace(text), 8000), nil
}

func (s *Server) execDecideTool(ctx context.Context, p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		State     string          `json:"state"`
		Questions json.RawMessage `json:"questions"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid decide params: %w", err)
	}
	if strings.TrimSpace(params.State) == "" || len(params.Questions) == 0 {
		return "decide: state and questions are required", nil
	}
	prompt := fmt.Sprintf("State:\n%s\n\nQuestions (JSON):\n%s\n\nAnswer with JSON only: an object mapping each question id to {\"answer\": <choice key | true/false | level>, \"probability\": <0..1>}. Judge only from the state; you cannot act.", params.State, string(params.Questions))
	return s.helperModelAnswer(ctx, p, "You are a precise decision model. Reply with JSON only, no prose.", prompt)
}

func (s *Server) execExtractTool(ctx context.Context, p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Fields json.RawMessage `json:"fields"`
		Text   string          `json:"text"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid extract params: %w", err)
	}
	if len(params.Fields) == 0 || strings.TrimSpace(params.Text) == "" {
		return "extract: fields and text are required", nil
	}
	prompt := fmt.Sprintf("Fields to read (JSON):\n%s\n\nText:\n%s\n\nReply with JSON only: an object with exactly those field names; use null where a value is absent. Types: string|number|date|boolean|enum (enum must be one of the listed options).", string(params.Fields), params.Text)
	return s.helperModelAnswer(ctx, p, "You are a precise extraction model. Reply with JSON only, no prose.", prompt)
}

func (s *Server) execMemoryLogTool(p *chatRunParams, input json.RawMessage) (string, error) {
	if p.agentID == "" {
		return "memory_log: only available inside an agent chat", nil
	}
	var params struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid memory_log params: %w", err)
	}
	params.Text = strings.TrimSpace(params.Text)
	if params.Text == "" {
		return "memory_log: text is required", nil
	}
	params.Text = truncateRunes(params.Text, 500)
	entry, err := s.Store.AppendAgentLog(p.userID, p.agentID, params.Text)
	if err != nil {
		return fmt.Sprintf("memory_log failed: %v", err), nil
	}
	return fmt.Sprintf("Logged (id %s, %s): %s", entry.ID, entry.CreatedAt, entry.Text), nil
}

func (s *Server) execTeamMemoryTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Action   string `json:"action"`
		Content  string `json:"content"`
		MemoryID string `json:"memory_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid propose_team_memory params: %w", err)
	}
	switch strings.TrimSpace(params.Action) {
	case "save":
		params.Content = strings.TrimSpace(params.Content)
		if params.Content == "" {
			return "propose_team_memory save: content is required", nil
		}
		mem, err := s.Store.AddUserMemory(p.userID, params.Content, p.chatID, "")
		if err != nil {
			return fmt.Sprintf("propose_team_memory failed: %v", err), nil
		}
		return fmt.Sprintf("Shared with all your agents (memory id %s): %s. The user can delete it anytime in Memories settings.", mem.ID, mem.Content), nil
	case "forget":
		if strings.TrimSpace(params.MemoryID) == "" {
			return "propose_team_memory forget: memory_id is required", nil
		}
		if err := s.Store.DeleteUserMemory(strings.TrimSpace(params.MemoryID), p.userID); err != nil {
			return "propose_team_memory forget: memory not found", nil
		}
		return "Shared memory forgotten.", nil
	default:
		return "propose_team_memory: action must be save or forget", nil
	}
}

func (s *Server) execSkillsListTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		Query string `json:"query"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &params); err != nil {
			return "", fmt.Errorf("invalid skills_list params: %w", err)
		}
	}
	query := strings.ToLower(strings.TrimSpace(params.Query))
	match := func(name, desc string) bool {
		return query == "" || strings.Contains(strings.ToLower(name), query) || strings.Contains(strings.ToLower(desc), query)
	}
	var b strings.Builder
	if p.agentID != "" {
		ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
		if err != nil || ag == nil {
			return "skills_list: current agent is not available", nil
		}
		seen := make(map[string]bool)
		if privates, perr := s.Store.ListSkillsForAgent(p.agentID); perr == nil {
			for _, sk := range privates {
				if match(sk.Name, sk.Description) {
					fmt.Fprintf(&b, "- %s [private, enabled=%v]: %s\n", sk.Name, sk.Enabled, sk.Description)
				}
				seen[sk.ID] = true
			}
		}
		for _, id := range ag.Skills {
			if seen[id] {
				continue
			}
			sk, serr := s.Store.GetSkillByID(id)
			if serr != nil || sk.AgentID != "" {
				continue
			}
			if sk.OwnerID != p.userID && !sk.Shared {
				continue
			}
			if match(sk.Name, sk.Description) {
				fmt.Fprintf(&b, "- %s [assigned, enabled=%v]: %s\n", sk.Name, sk.Enabled, sk.Description)
			}
			seen[id] = true
		}
		// Space-granted panel skills are part of the effective set too.
		if ag.SpaceID != "" {
			if grants, gerr := s.Store.ListSpaceSkillIDs(p.userID, ag.SpaceID); gerr == nil {
				optouts := map[string]bool{}
				if outs, oerr := s.Store.ListAgentSkillOptouts(p.userID, p.agentID); oerr == nil {
					for _, oid := range outs {
						optouts[oid] = true
					}
				}
				for _, gid := range grants {
					if seen[gid] || optouts[gid] {
						continue
					}
					sk, serr := s.Store.GetSkillByID(gid)
					if serr != nil || sk.AgentID != "" {
						continue
					}
					if match(sk.Name, sk.Description) {
						fmt.Fprintf(&b, "- %s [space-granted, enabled=%v]: %s\n", sk.Name, sk.Enabled, sk.Description)
					}
					seen[gid] = true
				}
			}
		}
	} else {
		panel, err := s.Store.ListSkillsForUser(p.userID)
		if err != nil {
			return "", fmt.Errorf("skills_list: %w", err)
		}
		for _, sk := range panel {
			if match(sk.Name, sk.Description) {
				fmt.Fprintf(&b, "- %s [panel, enabled=%v]: %s\n", sk.Name, sk.Enabled, sk.Description)
			}
		}
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "No skills match.", nil
	}
	return out, nil
}

// agentLogPromptSection renders the agent's recent activity-log lines for
// prompt injection (oldest first), bounded.
func (s *Server) agentLogPromptSection(userID, agentID string) string {
	if agentID == "" {
		return ""
	}
	entries, err := s.Store.ListAgentLogs(userID, agentID, 10)
	if err != nil || len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n### Activity log (recent)\n")
	for i := len(entries) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "- (%s) %s\n", entries[i].CreatedAt, firstLineOf(entries[i].Text, 200))
	}
	return b.String()
}
