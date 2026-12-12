package api

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// skill_manage tool (modeled on OpenMausBot): an agent improves its own
// skills over time. Writes that change skill CONTENT are staged as
// proposals the user approves in the agent form (secrets redacted,
// warnings scanned); enable/disable of its private skills and space
// grants apply at once. The principal may manage any of the user's
// agents' skills; a mate only its own.

const skillManageInputSchema = `{
  "type": "object",
  "properties": {
    "action": {"type": "string", "enum": ["create", "update", "delete", "enable", "disable", "grant_space", "revoke_space", "opt_out", "opt_in"], "description": "create/update/delete: stage a proposal for user approval (private skills of the target agent). enable/disable: toggle one of the target's private skills now. grant_space/revoke_space: share/unshare a panel skill with a space. opt_out/opt_in: this agent stops/starts using a space-granted skill."},
    "skill_id": {"type": "string", "description": "Skill id (update/delete/enable/disable/grant/opt_out/opt_in). See skills_list."},
    "for_agent_id": {"type": "string", "description": "Optional target agent (default: you). Only the principal may set another agent."},
    "space_id": {"type": "string", "description": "grant_space/revoke_space: the space id"},
    "name": {"type": "string", "description": "create/update proposal: skill name (max 120)"},
    "description": {"type": "string", "description": "create/update proposal: one-line description (max 500)"},
    "instructions": {"type": "string", "description": "create/update proposal: full skill instructions (procedure, format, steps)"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["action"]
}`

func buildSkillManageToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "skill_manage",
		Description: "Manage skills: capture a lasting procedure the user taught you as a new private skill (create), refine one (update), or remove one (delete) — those are STAGED as proposals the user approves in the agent form before they apply, never silently. enable/disable toggles one of your private skills now. grant_space shares one of your panel skills with all agents in a space; opt_out/opt_in stops/starts using a space-granted skill for this agent. Use skills_list first to see ids. Secrets in staged content are redacted automatically.",
		InputSchema: skillManageInputSchema,
	}
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)\b(api[_-]?key|secret|password|passwd|token|authorization)\b\s*[:=]\s*\S+`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{8,}\b`),
	regexp.MustCompile(`\bBearer\s+\S+`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{8,}\b`),
}

var longBase64Pattern = regexp.MustCompile(`[A-Za-z0-9+/=]{200,}`)

// redactSecrets scrubs credential-shaped strings from agent-authored
// skill content before it is staged for review.
func redactSecrets(text string) string {
	out := text
	for _, re := range secretPatterns {
		out = re.ReplaceAllString(out, "[REDACTED]")
	}
	return out
}

// scanSkillWarnings flags suspicious content (warnings, not blocks).
func scanSkillWarnings(text string) []string {
	var warnings []string
	lower := strings.ToLower(text)
	if strings.Contains(lower, "curl") && (strings.Contains(lower, "| sh") || strings.Contains(lower, "|sh") || strings.Contains(lower, "| bash") || strings.Contains(lower, "|bash")) {
		warnings = append(warnings, "contains a curl pipe-to-shell command")
	}
	if longBase64Pattern.MatchString(text) {
		warnings = append(warnings, "contains a long base64-like blob")
	}
	for _, r := range text {
		if (r >= '\u200b' && r <= '\u200f') || (r >= '\u202a' && r <= '\u202e') || r == '\ufeff' {
			warnings = append(warnings, "contains invisible/bidi unicode characters")
			break
		}
	}
	return warnings
}

type skillManageInput struct {
	Action       string `json:"action"`
	SkillID      string `json:"skill_id"`
	ForAgentID   string `json:"for_agent_id"`
	SpaceID      string `json:"space_id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
}

func (s *Server) execSkillManageTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.triggerRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params skillManageInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid skill_manage params: %w", err)
	}
	target, refuse := s.chiefTargetAgent(p, runAg, params.ForAgentID)
	if refuse != "" {
		return "skill_manage: " + refuse, nil
	}
	switch strings.TrimSpace(params.Action) {
	case "create", "update", "delete":
		return s.skillManageStage(p, target, &params)
	case "enable", "disable":
		return s.skillManageToggle(p, target, &params)
	case "grant_space", "revoke_space":
		return s.skillManageGrant(p, runAg, target, &params)
	case "opt_out", "opt_in":
		return s.skillManageOptOut(p, target, &params)
	default:
		return "skill_manage: action must be create, update, delete, enable, disable, grant_space, revoke_space, opt_out or opt_in", nil
	}
}

func (s *Server) skillManageStage(p *chatRunParams, target *store.Agent, params *skillManageInput) (string, error) {
	if pending, err := s.Store.ListSkillProposals(p.userID, target.ID, store.SkillProposalPending); err == nil && len(pending) >= 20 {
		return "skill_manage: too many pending proposals for this agent (20); ask the user to review them first", nil
	}
	action := strings.TrimSpace(params.Action)
	proposal := &store.SkillProposal{
		AgentID: target.ID,
		Action:  action,
	}
	if action == "update" || action == "delete" {
		sk, err := s.Store.GetSkillByID(strings.TrimSpace(params.SkillID))
		if err != nil || sk == nil || sk.AgentID != target.ID {
			return "skill_manage: skill_id must be a private skill of the target agent (see skills_list)", nil
		}
		proposal.SkillID = sk.ID
		proposal.Name = sk.Name
		proposal.Description = sk.Description
		proposal.Instructions = sk.Instructions
		proposal.AllowedTools = sk.AllowedTools
	}
	if action == "create" || action == "update" {
		name := strings.TrimSpace(params.Name)
		if name == "" {
			name = proposal.Name
		}
		instructions := redactSecrets(params.Instructions)
		if strings.TrimSpace(instructions) == "" {
			return "skill_manage: instructions are required for create/update", nil
		}
		if utf8.RuneCountInString(name) > 120 {
			return "skill_manage: name must be at most 120 characters", nil
		}
		proposal.Name = name
		proposal.Description = redactSecrets(strings.TrimSpace(params.Description))
		proposal.Instructions = instructions
		proposal.Warnings = scanSkillWarnings(instructions)
	}
	if _, err := s.Store.CreateSkillProposal(proposal, p.userID); err != nil {
		return "", fmt.Errorf("skill_manage: %w", err)
	}
	warnText := ""
	if len(proposal.Warnings) > 0 {
		warnText = " Warnings: " + strings.Join(proposal.Warnings, "; ") + "."
	}
	return fmt.Sprintf("Staged %s proposal for skill %q on agent %q. It applies only after the user approves it in the agent form.%s Tell the user in one line what you proposed.", action, proposal.Name, target.Name, warnText), nil
}

func (s *Server) skillManageToggle(p *chatRunParams, target *store.Agent, params *skillManageInput) (string, error) {
	sk, err := s.Store.GetSkillByID(strings.TrimSpace(params.SkillID))
	if err != nil || sk == nil || sk.AgentID != target.ID {
		return "skill_manage: enable/disable needs a private skill of the target agent (see skills_list); panel skills toggle via opt_out/opt_in or the Skills page", nil
	}
	sk.Enabled = strings.TrimSpace(params.Action) == "enable"
	if _, err := s.Store.UpdateSkill(sk.ID, sk); err != nil {
		return "", fmt.Errorf("skill_manage: %w", err)
	}
	state := "disabled"
	if sk.Enabled {
		state = "enabled"
	}
	return fmt.Sprintf("Skill %q %s for agent %q.", sk.Name, state, target.Name), nil
}

func (s *Server) skillManageGrant(p *chatRunParams, runAg, target *store.Agent, params *skillManageInput) (string, error) {
	if target.ID != runAg.ID && !runAg.IsPrincipal {
		return "skill_manage: grants are managed by the skill's owner or the principal", nil
	}
	sk, err := s.Store.GetSkillByID(strings.TrimSpace(params.SkillID))
	if err != nil || sk == nil || sk.AgentID != "" {
		return "skill_manage: grant_space needs a panel skill id (see skills_list)", nil
	}
	if sk.OwnerID != p.userID && !sk.Shared {
		return "skill_manage: that skill is not available to you", nil
	}
	spaceID := strings.TrimSpace(params.SpaceID)
	if spaceID == "" {
		return "skill_manage: space_id is required", nil
	}
	spaces, err := s.Store.ListSpaces(p.userID)
	if err != nil {
		return "", fmt.Errorf("skill_manage: %w", err)
	}
	found := false
	for _, sp := range spaces {
		if sp.ID == spaceID {
			found = true
		}
	}
	if !found {
		return "skill_manage: space not found (list spaces in the Workspaces UI)", nil
	}
	if params.Action == "grant_space" {
		if err := s.Store.GrantSkillToSpace(p.userID, sk.ID, spaceID); err != nil {
			return "", fmt.Errorf("skill_manage: %w", err)
		}
		return fmt.Sprintf("Skill %q is now available to every agent in that space (agents can opt out individually).", sk.Name), nil
	}
	if err := s.Store.RevokeSkillFromSpace(p.userID, sk.ID, spaceID); err != nil {
		return "skill_manage: grant not found", nil
	}
	return fmt.Sprintf("Skill %q is no longer granted to that space.", sk.Name), nil
}

func (s *Server) skillManageOptOut(p *chatRunParams, target *store.Agent, params *skillManageInput) (string, error) {
	skillID := strings.TrimSpace(params.SkillID)
	if skillID == "" {
		return "skill_manage: skill_id is required", nil
	}
	// Explicit assignment wins over opt-out; opt-out only affects grants.
	if params.Action == "opt_out" {
		if err := s.Store.OptOutAgentSkill(p.userID, target.ID, skillID); err != nil {
			return "", fmt.Errorf("skill_manage: %w", err)
		}
		return fmt.Sprintf("Agent %q opted out of that space-granted skill. An explicit assignment by ID would still apply.", target.Name), nil
	}
	if err := s.Store.OptInAgentSkill(p.userID, target.ID, skillID); err != nil {
		return "skill_manage: no opt-out recorded for that skill", nil
	}
	return fmt.Sprintf("Agent %q opted back in.", target.Name), nil
}
