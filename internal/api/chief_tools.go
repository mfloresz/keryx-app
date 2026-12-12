package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// Chief/self-management tools (modeled on OpenMausBot): propose_profile,
// propose_model (an agent adjusts its own setup; the principal may adjust
// any of the user's agents), propose_bot_deletion, retry_thread,
// propose_team_setup, list_team_library and room management. The
// principal-only tools are registered only in principal runs and
// re-checked at execution (create_bot pattern). Changes apply at once;
// the tool result tells the model to inform the user (every change is
// reversible in the agent form / automations section).

const proposeProfileInputSchema = `{
  "type": "object",
  "properties": {
    "name": {"type": "string", "description": "New name (1-80 chars)"},
    "description": {"type": "string", "description": "New one-line description (max 300 chars)"},
    "instructions": {"type": "string", "description": "New system prompt / standing instructions (1-10000 chars). SOUL-style: role, directives, output expectations. Keep it focused."},
    "icon": {"type": "string", "description": "New lucide icon name"},
    "mcp_restricted": {"type": "boolean", "description": "True to restrict this agent to mcp_server_ids (empty = no MCP servers); false for unrestricted"},
    "mcp_server_ids": {"type": "array", "items": {"type": "string"}, "description": "MCP server ids this agent may use (setting this without mcp_restricted implies restricted=true)"},
    "for_agent_id": {"type": "string", "description": "Optional other agent to modify. Only the principal agent may set this; everyone else modifies themselves."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const proposeModelInputSchema = `{
  "type": "object",
  "properties": {
    "model_id": {"type": "string", "description": "Model preset id (from list_models) or full provider/model id to pin for this agent"},
    "for_agent_id": {"type": "string", "description": "Optional other agent. Only the principal may set this."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["model_id"]
}`

const proposeBotDeletionInputSchema = `{
  "type": "object",
  "properties": {
    "agent_id": {"type": "string", "description": "ID of the agent to delete (from the delegation list)"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["agent_id"]
}`

const retryThreadInputSchema = `{
  "type": "object",
  "properties": {
    "task_id": {"type": "string", "description": "Failed/interrupted/cancelled task id to retry (from assignment_status)"},
    "chat_id": {"type": "string", "description": "Alternatively, the thread (chat) whose latest task failed"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const proposeTeamSetupInputSchema = `{
  "type": "object",
  "properties": {
    "operations": {
      "type": "array",
      "maxItems": 40,
      "description": "Operations applied in order, max 40 total and max 8 creates. Each: {\"action\":\"create\",\"name\":\"...\",\"instructions\":\"...\",\"description\":\"...\",\"tools\":[...]} | {\"action\":\"update\",\"agent_id\":\"...\", ...fields} | {\"action\":\"delete\",\"agent_id\":\"...\"}",
      "items": {
        "type": "object",
        "properties": {
          "action": {"type": "string", "enum": ["create", "update", "delete"]},
          "agent_id": {"type": "string"},
          "name": {"type": "string"},
          "description": {"type": "string"},
          "instructions": {"type": "string"},
          "icon": {"type": "string"},
          "model_id": {"type": "string"},
          "mcp_server_ids": {"type": "array", "items": {"type": "string"}},
          "tools": {"type": "array", "items": {"type": "string"}}
        }
      }
    },
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["operations"]
}`

const listTeamLibraryInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const listRoomsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const postToRoomInputSchema = `{
  "type": "object",
  "properties": {
    "group_id": {"type": "string", "description": "Room (group) id from list_rooms"},
    "message": {"type": "string", "description": "Complete message to post for the team/user. Posts only — it starts no agent turn."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["group_id", "message"]
}`

const manageRoomInputSchema = `{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["create", "delete"]},
    "name": {"type": "string", "description": "create: room name (max 120 chars)"},
    "group_id": {"type": "string", "description": "delete: room id from list_rooms"},
    "master_agent_id": {"type": "string", "description": "create: coordinating agent id"},
    "member_agent_ids": {"type": "array", "items": {"type": "string"}, "description": "create: member agent ids (master included automatically)"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["action"]
}`

func buildChiefToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "propose_team_setup", Description: "Chief (principal) only: create specialists, update agents' profiles/models, or delete agents — several operations in ONE plan applied in order. Max 40 operations, max 8 creates. Applies at once; the user can undo any of it in the agent forms. Use for team changes the person asked for.", InputSchema: proposeTeamSetupInputSchema},
		{Name: "propose_bot_deletion", Description: "Chief (principal) only: delete one named agent (and its automations/private skills) when the user explicitly asks to delete it. The principal agent itself can never be deleted.", InputSchema: proposeBotDeletionInputSchema},
		{Name: "retry_thread", Description: "Chief (principal) only: resume a teammate's failed/interrupted/cancelled task exactly where it stopped, keeping its conversation. Give task_id (from assignment_status) or chat_id of the failed thread.", InputSchema: retryThreadInputSchema},
		{Name: "list_team_library", Description: "Chief (principal) only: list ready-made team presets (name, summary, roles). Create their roles with create_bot or propose_team_setup.", InputSchema: listTeamLibraryInputSchema},
		{Name: "manage_room", Description: "Chief (principal) only: create a room (group chat with a master agent and members) when the user asks for one, or delete a room by id.", InputSchema: manageRoomInputSchema},
	}
}

func buildSelfManageToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "propose_profile", Description: "Change an agent's own profile when the person asks: name, description, standing instructions (system prompt) or icon. Applies at once; the user can revert it in the agent form. Only the principal may target another agent (for_agent_id).", InputSchema: proposeProfileInputSchema},
		{Name: "propose_model", Description: "Pin a different model (preset id from list_models, or full provider/model id) for an agent when the person asks to switch its model. Applies at once. Only the principal may target another agent (for_agent_id).", InputSchema: proposeModelInputSchema},
	}
}

func buildRoomToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "list_rooms", Description: "List the rooms (group chats) you belong to, with master and members. Call before post_to_room.", InputSchema: listRoomsInputSchema},
		{Name: "post_to_room", Description: "Post one message into a room (group chat) for the team/user, when asked to tell the team something. Posts and returns: no room member starts a turn from it.", InputSchema: postToRoomInputSchema},
	}
}

// buildChiefPromptSection accompanies the chief tools in principal runs.
func buildChiefPromptSection() string {
	return "\n\n### Principal (chief) powers\n" +
		"As the principal agent you coordinate the user's other agents: create specialists with create_bot or propose_team_setup (batch changes in one plan), delete a named agent with propose_bot_deletion only when the user explicitly asks, retry a teammate's failed thread with retry_thread, browse ready-made teams with list_team_library, and manage rooms with manage_room. Changes apply at once — tell the user in one line what you did; everything is reversible in the agent forms."
}

// runAgentForTool resolves the run agent for chief/self tools.
func (s *Server) runAgentForTool(p *chatRunParams) (*store.Agent, string) {
	if p.agentID == "" {
		return nil, "only available inside an agent chat"
	}
	ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
	if err != nil || ag == nil {
		return nil, "current agent is not available"
	}
	return ag, ""
}

// chiefTargetAgent resolves self-modification targets: self by default,
// another agent only for the principal run.
func (s *Server) chiefTargetAgent(p *chatRunParams, runAg *store.Agent, forAgentID string) (*store.Agent, string) {
	forAgentID = strings.TrimSpace(forAgentID)
	if forAgentID == "" || forAgentID == runAg.ID {
		return runAg, ""
	}
	if !runAg.IsPrincipal {
		return nil, "only the principal agent may modify another agent; modify yourself or ask the principal"
	}
	target, err := s.Store.GetAgentForStream(forAgentID, p.userID)
	if err != nil || target == nil {
		return nil, fmt.Sprintf("agent %q is not available to you", forAgentID)
	}
	return target, ""
}

func (s *Server) execProposeProfileTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		Name          *string   `json:"name"`
		Description   *string   `json:"description"`
		Instructions  *string   `json:"instructions"`
		Icon          *string   `json:"icon"`
		MCPRestricted *bool     `json:"mcp_restricted"`
		MCPServerIDs  *[]string `json:"mcp_server_ids"`
		ForAgentID    string    `json:"for_agent_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid propose_profile params: %w", err)
	}
	target, refuse := s.chiefTargetAgent(p, runAg, params.ForAgentID)
	if refuse != "" {
		return "propose_profile: " + refuse, nil
	}
	updated, err := s.Store.UpdateAgent(target.ID, func(cur *store.Agent) (*store.Agent, error) {
		next := *cur
		if params.Name != nil && strings.TrimSpace(*params.Name) != "" {
			next.Name = strings.TrimSpace(*params.Name)
		}
		if params.Description != nil {
			next.Description = strings.TrimSpace(*params.Description)
		}
		if params.Instructions != nil && strings.TrimSpace(*params.Instructions) != "" {
			next.SystemPrompt = strings.TrimSpace(*params.Instructions)
		}
		if params.Icon != nil {
			next.Icon = strings.TrimSpace(*params.Icon)
		}
		if params.MCPRestricted != nil {
			next.MCPRestricted = *params.MCPRestricted
		}
		if params.MCPServerIDs != nil {
			next.MCPServerIDs = *params.MCPServerIDs
			if params.MCPRestricted == nil {
				next.MCPRestricted = true
			}
		}
		return &next, nil
	})
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			return "propose_profile: invalid data (name 1-80, instructions 1-10000 chars)", nil
		}
		return "", fmt.Errorf("propose_profile: %w", err)
	}
	return fmt.Sprintf("Profile updated for %q (id %s). Tell the user in one line what changed; they can revert it in the agent form.", updated.Name, updated.ID), nil
}

func (s *Server) execProposeModelTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	var params struct {
		ModelID    string `json:"model_id"`
		ForAgentID string `json:"for_agent_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid propose_model params: %w", err)
	}
	target, refuse := s.chiefTargetAgent(p, runAg, params.ForAgentID)
	if refuse != "" {
		return "propose_model: " + refuse, nil
	}
	modelID := strings.TrimSpace(params.ModelID)
	if modelID == "" {
		return "propose_model: model_id is required (see list_models)", nil
	}
	if _, ok := s.resolveAgentPublicModelID(modelID); !ok {
		if _, perr := s.Store.GetModelPreset(modelID); perr != nil {
			return "propose_model: unknown model/preset (see list_models)", nil
		}
	}
	updated, err := s.Store.UpdateAgent(target.ID, func(cur *store.Agent) (*store.Agent, error) {
		next := *cur
		next.ModelID = modelID
		return &next, nil
	})
	if err != nil {
		return "", fmt.Errorf("propose_model: %w", err)
	}
	return fmt.Sprintf("Model pin updated for %q to %q. Tell the user in one line.", updated.Name, updated.ModelID), nil
}

// deleteAgentWithAutomations removes an agent plus its automations
// (private skills cascade in the store). Chats keep their history and
// degrade to the base prompt, per existing policy.
func (s *Server) deleteAgentWithAutomations(ownerID, agentID string) error {
	autos, err := s.Store.ListAutomations(ownerID)
	if err != nil {
		// Abort rather than delete the agent and orphan its automations.
		return fmt.Errorf("list automations before deleting agent: %w", err)
	}
	for _, auto := range autos {
		if auto.AgentID == agentID {
			if err := s.Store.DeleteAutomation(auto.ID, ownerID); err != nil {
				slog.Warn("failed to delete automation of agent being deleted", "automation", auto.ID, "err", err)
			}
		}
	}
	return s.Store.DeleteAgent(agentID)
}

func (s *Server) execProposeBotDeletionTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	if !runAg.IsPrincipal {
		return "propose_bot_deletion: only the principal agent can delete agents", nil
	}
	var params struct {
		AgentID string `json:"agent_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid propose_bot_deletion params: %w", err)
	}
	target, err := s.Store.GetAgentForStream(strings.TrimSpace(params.AgentID), p.userID)
	if err != nil || target == nil {
		return "propose_bot_deletion: agent not found", nil
	}
	if target.IsPrincipal {
		return "propose_bot_deletion: the principal agent can never be deleted", nil
	}
	if err := s.deleteAgentWithAutomations(p.userID, target.ID); err != nil {
		return "", fmt.Errorf("propose_bot_deletion: %w", err)
	}
	return fmt.Sprintf("Deleted agent %q (and its automations/private skills). Tell the user in one line; its past conversations are kept in history.", target.Name), nil
}

func (s *Server) execRetryThreadTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	if !runAg.IsPrincipal {
		return "retry_thread: only the principal agent can retry teammates' threads", nil
	}
	var params struct {
		TaskID string `json:"task_id"`
		ChatID string `json:"chat_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid retry_thread params: %w", err)
	}
	var task *store.AgentTask
	var err error
	if strings.TrimSpace(params.TaskID) != "" {
		task, err = s.Store.GetTask(strings.TrimSpace(params.TaskID), p.userID)
	} else if strings.TrimSpace(params.ChatID) != "" {
		task, err = s.Store.GetTaskByChatID(p.userID, strings.TrimSpace(params.ChatID))
	} else {
		return "retry_thread: task_id or chat_id is required", nil
	}
	if err != nil || task == nil {
		return "retry_thread: task not found", nil
	}
	switch task.Status {
	case store.TaskStatusFailed, store.TaskStatusInterrupted, store.TaskStatusCancelled:
	default:
		return fmt.Sprintf("retry_thread: task %s is %s, only failed/interrupted/cancelled tasks can be retried", task.ID, task.Status), nil
	}
	if _, pErr := s.persistTaskUserMessage(task.ChatID, "Retry: continue the previous task from where it left off."); pErr != nil {
		return "", fmt.Errorf("retry_thread: %w", pErr)
	}
	if uErr := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusQueued, func(t *store.AgentTask) { t.LastError = "" }); uErr != nil {
		return "", fmt.Errorf("retry_thread: %w", uErr)
	}
	s.enqueueTask(task.ID)
	return fmt.Sprintf("Retrying task %s in chat %s (agent %s) from where it stopped.", task.ID, task.ChatID, task.AgentID), nil
}

type teamOperation struct {
	Action       string    `json:"action"`
	AgentID      string    `json:"agent_id"`
	Name         string    `json:"name"`
	Description  string    `json:"description"`
	Instructions string    `json:"instructions"`
	Icon         string    `json:"icon"`
	ModelID      string    `json:"model_id"`
	Tools        []string  `json:"tools"`
	MCPServerIDs *[]string `json:"mcp_server_ids"`
}

func (s *Server) execProposeTeamSetupTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	if !runAg.IsPrincipal {
		return "propose_team_setup: only the principal agent can change the team setup", nil
	}
	var params struct {
		Operations []teamOperation `json:"operations"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid propose_team_setup params: %w", err)
	}
	if len(params.Operations) == 0 || len(params.Operations) > 40 {
		return "propose_team_setup: provide 1..40 operations", nil
	}
	creates := 0
	for _, op := range params.Operations {
		if op.Action == "create" {
			creates++
		}
	}
	if creates > 8 {
		return "propose_team_setup: at most 8 creates per plan", nil
	}
	var b strings.Builder
	for i, op := range params.Operations {
		switch op.Action {
		case "create":
			if strings.TrimSpace(op.Name) == "" || strings.TrimSpace(op.Instructions) == "" {
				fmt.Fprintf(&b, "- op %d create: FAILED (name and instructions required)\n", i+1)
				continue
			}
			mcpRestricted := op.MCPServerIDs != nil
			var mcpIDs []string
			if op.MCPServerIDs != nil {
				mcpIDs = *op.MCPServerIDs
			}
			created, cerr := s.Store.CreateAgent(&store.Agent{
				Name: strings.TrimSpace(op.Name), Description: strings.TrimSpace(op.Description),
				Icon: strings.TrimSpace(op.Icon), SystemPrompt: strings.TrimSpace(op.Instructions),
				Tools: op.Tools, ModelID: strings.TrimSpace(op.ModelID),
				MCPRestricted: mcpRestricted, MCPServerIDs: mcpIDs,
			}, p.userID)
			if cerr != nil {
				fmt.Fprintf(&b, "- op %d create %q: FAILED (%v)\n", i+1, op.Name, cerr)
				continue
			}
			created = s.applyAgentDefaults(p.userID, created)
			fmt.Fprintf(&b, "- op %d created %q (id %s)\n", i+1, created.Name, created.ID)
		case "update":
			target, terr := s.Store.GetAgentForStream(strings.TrimSpace(op.AgentID), p.userID)
			if terr != nil || target == nil {
				fmt.Fprintf(&b, "- op %d update: FAILED (agent not found)\n", i+1)
				continue
			}
			_, uerr := s.Store.UpdateAgent(target.ID, func(cur *store.Agent) (*store.Agent, error) {
				next := *cur
				if strings.TrimSpace(op.Name) != "" {
					next.Name = strings.TrimSpace(op.Name)
				}
				if op.Description != "" {
					next.Description = strings.TrimSpace(op.Description)
				}
				if strings.TrimSpace(op.Instructions) != "" {
					next.SystemPrompt = strings.TrimSpace(op.Instructions)
				}
				if op.Icon != "" {
					next.Icon = strings.TrimSpace(op.Icon)
				}
				if op.ModelID != "" {
					next.ModelID = strings.TrimSpace(op.ModelID)
				}
				if op.Tools != nil {
					next.Tools = op.Tools
				}
				return &next, nil
			})
			if uerr != nil {
				fmt.Fprintf(&b, "- op %d update %s: FAILED (%v)\n", i+1, target.ID, uerr)
				continue
			}
			fmt.Fprintf(&b, "- op %d updated %q (id %s)\n", i+1, target.Name, target.ID)
		case "delete":
			target, terr := s.Store.GetAgentForStream(strings.TrimSpace(op.AgentID), p.userID)
			if terr != nil || target == nil {
				fmt.Fprintf(&b, "- op %d delete: FAILED (agent not found)\n", i+1)
				continue
			}
			if target.IsPrincipal {
				fmt.Fprintf(&b, "- op %d delete: FAILED (the principal cannot be deleted)\n", i+1)
				continue
			}
			if derr := s.deleteAgentWithAutomations(p.userID, target.ID); derr != nil {
				fmt.Fprintf(&b, "- op %d delete %q: FAILED (%v)\n", i+1, target.Name, derr)
				continue
			}
			fmt.Fprintf(&b, "- op %d deleted %q (id %s)\n", i+1, target.Name, target.ID)
		default:
			fmt.Fprintf(&b, "- op %d: FAILED (unknown action %q)\n", i+1, op.Action)
		}
	}
	b.WriteString("Tell the user in one line what the plan changed; everything is reversible in the agent forms.")
	return strings.TrimSpace(b.String()), nil
}

type teamPresetRole struct {
	Name, Description, Instructions string
	Tools                           []string
}

type teamPreset struct {
	Name, Summary string
	Roles         []teamPresetRole
}

var teamPresets = []teamPreset{
	{
		Name:    "Research squad",
		Summary: "Two specialists for evidence work: one gathers, one challenges.",
		Roles: []teamPresetRole{
			{Name: "Researcher", Description: "Finds and summarises sources with citations.", Instructions: "You are a research agent. Gather evidence from the sources you can access, cite them, and separate facts from inference. Return a structured summary.", Tools: []string{"web_search", "fetch_url"}},
			{Name: "Reviewer", Description: "Critiques drafts and research for gaps and errors.", Instructions: "You are a critical reviewer. Find gaps, unsupported claims and contradictions in the material you are given. Be specific and cite the exact fragments.", Tools: []string{"fetch_url"}},
		},
	},
	{
		Name:    "Content studio",
		Summary: "Writer plus editor for drafting and polishing text.",
		Roles: []teamPresetRole{
			{Name: "Writer", Description: "Drafts clear, structured first versions.", Instructions: "You are a professional writer. Draft clear, structured text matching the requested register and length. Prefer plain language.", Tools: []string{"update_artifact"}},
			{Name: "Editor", Description: "Polishes drafts for clarity, tone and correctness.", Instructions: "You are an editor. Improve clarity, flow and correctness while preserving the author's intent and voice. Return the improved text plus a brief list of substantive changes.", Tools: []string{"update_artifact"}},
		},
	},
	{
		Name:    "Ops watch",
		Summary: "Monitor and analyst for recurring checks and status reports.",
		Roles: []teamPresetRole{
			{Name: "Monitor", Description: "Checks status sources and reports only changes.", Instructions: "You are a monitoring agent. Check the requested sources and report only what changed since the last check; if nothing changed, say exactly: NOTHING NEW.", Tools: []string{"web_search", "fetch_url", "delegate"}},
			{Name: "Analyst", Description: "Turns raw findings into concise decisions-ready summaries.", Instructions: "You are an analyst. Turn raw findings into concise summaries with the decision-relevant facts first, numbers exact, uncertainty flagged.", Tools: []string{"web_search", "fetch_url"}},
		},
	},
}

func (s *Server) execListTeamLibraryTool(p *chatRunParams) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	if !runAg.IsPrincipal {
		return "list_team_library: only the principal agent can browse team presets", nil
	}
	var b strings.Builder
	for _, preset := range teamPresets {
		fmt.Fprintf(&b, "- %s: %s\n", preset.Name, preset.Summary)
		for _, role := range preset.Roles {
			fmt.Fprintf(&b, "  - %s: %s (tools: %s)\n", role.Name, role.Description, strings.Join(role.Tools, ", "))
		}
	}
	b.WriteString("Create the roles you need with create_bot (name + instructions from the role's purpose) or propose_team_setup in one plan.")
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execListRoomsTool(p *chatRunParams) (string, error) {
	if _, refuse := s.threadRunAgent(p); refuse != "" {
		return refuse, nil
	}
	groups, err := s.Store.ListBotGroups(p.userID)
	if err != nil {
		return "", fmt.Errorf("list_rooms: %w", err)
	}
	if len(groups) == 0 {
		return "No rooms yet.", nil
	}
	agents, _ := s.Store.ListEffectiveAgents(p.userID)
	names := map[string]string{}
	for _, a := range agents {
		names[a.ID] = a.Name
	}
	var b strings.Builder
	for _, g := range groups {
		members := make([]string, 0, len(g.MemberIDs))
		for _, id := range g.MemberIDs {
			if n, ok := names[id]; ok {
				members = append(members, n+" ("+id+")")
			} else {
				members = append(members, id)
			}
		}
		fmt.Fprintf(&b, "- %s (%s) master=%s members=[%s] chat=%s\n", g.Name, g.ID, names[g.MasterAgentID], strings.Join(members, ", "), g.ChatID)
	}
	return strings.TrimSpace(b.String()), nil
}

func (s *Server) execPostToRoomTool(p *chatRunParams, input json.RawMessage) (string, error) {
	if _, refuse := s.threadRunAgent(p); refuse != "" {
		return refuse, nil
	}
	var params struct {
		GroupID string `json:"group_id"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid post_to_room params: %w", err)
	}
	params.Message = strings.TrimSpace(params.Message)
	if params.Message == "" {
		return "post_to_room: message is required", nil
	}
	group, err := s.Store.GetBotGroup(strings.TrimSpace(params.GroupID), p.userID)
	if err != nil || group == nil {
		return "post_to_room: room not found (list_rooms first)", nil
	}
	if group.ChatID == "" {
		return "post_to_room: room has no chat yet", nil
	}
	if _, pErr := s.persistTaskUserMessage(group.ChatID, params.Message); pErr != nil {
		return "", fmt.Errorf("post_to_room: %w", pErr)
	}
	return fmt.Sprintf("Posted to room %q. No agent turn was started; the team/user will see it in the room chat.", group.Name), nil
}

func (s *Server) execManageRoomTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.runAgentForTool(p)
	if refuse != "" {
		return refuse, nil
	}
	if !runAg.IsPrincipal {
		return "manage_room: only the principal agent can manage rooms", nil
	}
	var params struct {
		Action        string   `json:"action"`
		Name          string   `json:"name"`
		GroupID       string   `json:"group_id"`
		MasterAgentID string   `json:"master_agent_id"`
		MemberIDs     []string `json:"member_agent_ids"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid manage_room params: %w", err)
	}
	switch strings.TrimSpace(params.Action) {
	case "create":
		name := strings.TrimSpace(params.Name)
		if name == "" || strings.TrimSpace(params.MasterAgentID) == "" {
			return "manage_room create: name and master_agent_id are required", nil
		}
		master, err := s.Store.GetAgentForStream(strings.TrimSpace(params.MasterAgentID), p.userID)
		if err != nil || master == nil {
			return "manage_room create: master agent not found", nil
		}
		members := []string{master.ID}
		for _, id := range params.MemberIDs {
			id = strings.TrimSpace(id)
			if id == "" || id == master.ID {
				continue
			}
			if _, merr := s.Store.GetAgentForStream(id, p.userID); merr != nil {
				return "manage_room create: member agent not found: " + id, nil
			}
			members = append(members, id)
		}
		saved, cErr := s.Store.SaveChat(&store.ChatRecord{
			Title: name, AgentID: master.ID, Kind: store.ChatKindGroup,
		}, p.userID)
		if cErr != nil {
			return "", fmt.Errorf("manage_room create: %w", cErr)
		}
		group, gErr := s.Store.CreateBotGroup(&store.BotGroup{
			Name: name, MasterAgentID: master.ID, MemberIDs: members, ChatID: saved.ID,
		}, p.userID)
		if gErr != nil {
			return "", fmt.Errorf("manage_room create: %w", gErr)
		}
		s.linkGroupChat(saved.ID, p.userID, group.ID)
		return fmt.Sprintf("Room %q created (id %s, chat %s) with master %q and %d member(s). Tell the user in one line.", group.Name, group.ID, saved.ID, master.Name, len(members)), nil
	case "delete":
		group, err := s.Store.GetBotGroup(strings.TrimSpace(params.GroupID), p.userID)
		if err != nil || group == nil {
			return "manage_room delete: room not found", nil
		}
		if err := s.Store.DeleteBotGroup(group.ID, p.userID); err != nil {
			return "", fmt.Errorf("manage_room delete: %w", err)
		}
		return fmt.Sprintf("Room %q deleted. Its chat history is kept.", group.Name), nil
	default:
		return "manage_room: action must be create or delete", nil
	}
}
