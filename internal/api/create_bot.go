package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// create_bot tool: the principal agent creates a new specialist agent
// ("mate") owned by the same user, mid-conversation. Mirrors OpenMausBot's
// chief-only create_bot: the mate is a regular user_custom agent the user
// can edit or delete afterwards, and the principal can delegate work to it
// immediately (delegate resolves by ID, not by the stale delegation list).
// Registration is principal-only (chatToolOptions.createBot) and execution
// re-checks, so a mate can never create agents.

const createBotToolInputSchema = `{
  "type": "object",
  "properties": {
    "name": {
      "type": "string",
      "description": "Short name for the new agent (1-80 chars), e.g. 'Contable' or 'Revisor de contratos'"
    },
    "instructions": {
      "type": "string",
      "description": "The new agent's full system prompt: role, directives, and output expectations. Self-contained — the mate does not share this conversation."
    },
    "description": {
      "type": "string",
      "description": "Optional one-line summary of what this agent is for (shown in the delegation list)"
    },
    "icon": {
      "type": "string",
      "description": "Optional lucide icon name for the agent avatar"
    },
    "tools": {
      "type": "array",
      "items": {"type": "string", "enum": ["web_search", "fetch_url", "update_artifact", "delegate"]},
      "description": "Optional extra tools for the new agent. Omit to keep the defaults (delegate included)."
    },
    "mcp_server_ids": {
      "type": "array",
      "items": {"type": "string"},
      "description": "Optional MCP server ids (from the plugins gallery) this agent may use. Omit for unrestricted (all enabled); [] for none."
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["name", "instructions"]
}`

func buildCreateBotToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "create_bot",
		Description: "Create a new specialist agent (owned by your user) when no existing agent fits a recurring specialized job. Give it a name and complete instructions as its system prompt. Returns the new agent's ID, which you can delegate to right away with the delegate tool. The user can edit or delete the agent afterwards; tell them in one line that you created it.",
		InputSchema: createBotToolInputSchema,
	}
}

type createBotInput struct {
	Name         string    `json:"name"`
	Instructions string    `json:"instructions"`
	Description  string    `json:"description"`
	Icon         string    `json:"icon"`
	Tools        []string  `json:"tools"`
	MCPServerIDs *[]string `json:"mcp_server_ids"`
}

func (s *Server) execCreateBotTool(p *chatRunParams, input json.RawMessage) (string, error) {
	ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
	if err != nil || ag == nil || !ag.IsPrincipal {
		return "create_bot: only the principal agent can create agents", nil
	}
	var params createBotInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid create_bot params: %w", err)
	}
	params.Name = strings.TrimSpace(params.Name)
	params.Instructions = strings.TrimSpace(params.Instructions)
	if params.Name == "" || params.Instructions == "" {
		return "create_bot: name and instructions are required", nil
	}
	mcpRestricted := false
	var mcpIDs []string
	if params.MCPServerIDs != nil {
		mcpRestricted = true
		mcpIDs = *params.MCPServerIDs
		owned, oerr := s.Store.ListMCPServersForUser(p.userID)
		if oerr != nil {
			// Fail closed: without the ownership check we cannot tell
			// which requested MCP servers belong to this user.
			return "", fmt.Errorf("create_bot: failed to verify MCP servers: %w", oerr)
		}
		known := map[string]bool{}
		for _, srv := range owned {
			known[srv.ID] = true
		}
		filtered := make([]string, 0, len(mcpIDs))
		for _, id := range mcpIDs {
			if known[id] {
				filtered = append(filtered, id)
			}
		}
		mcpIDs = filtered
	}
	created, err := s.Store.CreateAgent(&store.Agent{
		Name:          params.Name,
		Description:   strings.TrimSpace(params.Description),
		Icon:          strings.TrimSpace(params.Icon),
		SystemPrompt:  params.Instructions,
		Tools:         params.Tools,
		MCPRestricted: mcpRestricted,
		MCPServerIDs:  mcpIDs,
	}, p.userID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrLimitReached):
			return "create_bot: agent limit reached (50 per user); ask the user to delete an agent first", nil
		case errors.Is(err, store.ErrInvalid):
			return "create_bot: invalid agent data (name 1-80 chars, instructions 1-10000 chars, tools must be web_search/fetch_url/update_artifact/delegate)", nil
		default:
			return "", fmt.Errorf("create_bot: %w", err)
		}
	}
	created = s.applyAgentDefaults(p.userID, created)
	return fmt.Sprintf("Created agent %q (id %s). You can delegate work to it now with the delegate tool using that ID. Tell the user in one line that you created it; they can edit or delete it anytime.", created.Name, created.ID), nil
}
