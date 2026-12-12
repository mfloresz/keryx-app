package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// trigger tools: agent-managed automations (scheduled agent runs), modeled
// on OpenMausBot's trigger trio. Any agent can create and manage its OWN
// automations from chat, without asking first — the change applies at once
// and the tool result tells the model to report it to the user in one
// line. The principal agent (Keryx's chief analog) may additionally create
// and manage automations for any of the user's other agents; a mate may
// never touch another agent's automations. automations are owner-scoped
// through the store, so nothing here can cross users.

const triggerInfoInputSchema = `{
  "type": "object",
  "properties": {
    "automation_id": {
      "type": "string",
      "description": "Optional automation ID (from a previous trigger_info listing) to inspect in detail, including its last runs"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  }
}`

const triggerInputSchema = `{
  "type": "object",
  "properties": {
    "action": {
      "type": "string",
      "enum": ["create", "update", "pause", "resume", "run_now"],
      "description": "create: new automation (needs name, instructions, schedule). update: change name/instructions/schedule of automation_id. pause/resume: disable/enable automation_id. run_now: fire automation_id once immediately"
    },
    "automation_id": {
      "type": "string",
      "description": "ID of an existing automation (required for update/pause/resume/run_now); list with trigger_info"
    },
    "for_agent_id": {
      "type": "string",
      "description": "create only: agent the automation runs as (defaults to you). Only the principal agent may set another agent here; everyone else creates for themselves"
    },
    "name": {
      "type": "string",
      "description": "Short human name for the automation (create/update), max 80 chars, e.g. 'Morning briefing'"
    },
    "instructions": {
      "type": "string",
      "description": "Complete, self-contained task for the scheduled run: exact steps, sources to check, and what to report back. The run does NOT see this conversation, max 20000 chars"
    },
    "checks": {
      "type": "string",
      "description": "Optional pre-run gate (comma list): notifications | proposals | task_failures. When set, the run is skipped (NOTHING NEW recorded, no model turn) unless new evidence arrived since the last run."
    },
    "overlap": {
      "type": "string",
      "enum": ["skip", "queue"],
      "description": "What happens when run_now fires while a run is active: skip (default) drops it as skipped; queue runs once more after"
    },
    "timeout_minutes": {
      "type": "integer",
      "description": "Optional per-run timeout in minutes (5..1440; default = server task timeout)"
    },
    "same_conversation": {
      "type": "boolean",
      "description": "True to reuse one chat across runs (continuity) instead of a fresh task chat per run"
    },
    "deliver_to": {
      "type": "string",
      "enum": ["chat", "inbox", "telegram", "chat_inbox", "telegram_inbox"],
      "description": "Where each run's result lands. Omit for the source chat. Use telegram ONLY when the user explicitly asks for delivery via Telegram."
    },
    "schedule": {
      "type": "string",
      "description": "When to run: \"daily:HH:MM\" (24h, server local time, e.g. daily:09:00), an interval \"every:15m\" | \"every:30m\" | \"every:1h\" | \"every:6h\" | \"every:12h\" | \"every:24h\" (15m..168h), one-shot \"once:<RFC3339 with offset>\", or cron \"cron:<5 fields>@<IANA tz>\" (e.g. cron:0 9 * * 1-5@Europe/Madrid)"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["action"]
}`

const deleteTriggerInputSchema = `{
  "type": "object",
  "properties": {
    "automation_id": {
      "type": "string",
      "description": "ID of the automation to delete (list with trigger_info)"
    },
    "label": {
      "type": "string",
      "description": "Optional short user-visible summary of what you are doing and why, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."
    }
  },
  "required": ["automation_id"]
}`

func buildTriggerInfoToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "trigger_info",
		Description: "List the automations in scope (your own; all of the user's if you are the principal agent) with schedule, enabled state and next/last runs, plus the current server time and timezone. With automation_id, show one automation in detail with its last runs. Check this before creating to avoid duplicates.",
		InputSchema: triggerInfoInputSchema,
	}
}

func buildTriggerToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "trigger",
		Description: "Create, update, pause, resume or run an automation (a recurring scheduled run of an agent). Create it in this turn, without asking to confirm, whenever the person describes recurring or scheduled work ('every day at 9...', 'check X every hour'). Instructions must be complete and self-contained: the scheduled run does not see this conversation. Schedules: daily:HH:MM or every:15m|30m|1h|6h|12h|24h (server local time), once:RFC3339, or cron:<expr>@<IANA tz>. By default the automation runs as you; only the principal agent may create one for another agent (for_agent_id). After creating, tell the person in one line what you set up and when it runs next.",
		InputSchema: triggerInputSchema,
	}
}

func buildDeleteTriggerToolDefinition() ai.ToolDefinition {
	return ai.ToolDefinition{
		Name:        "delete_trigger",
		Description: "Delete an automation permanently. Only do this when the person asks to remove/stop it for good (pause it instead if they might want it back). You may only delete your own automations, or any of the user's if you are the principal agent.",
		InputSchema: deleteTriggerInputSchema,
	}
}

// buildTriggerPromptSection reinforces the trigger tools (registered only
// in agent runs) the way OpenMausBot's TRIGGER_PROMPT does.
func buildTriggerPromptSection() string {
	return "\n\n### Automations (recurring work)\n" +
		"You can turn recurring or scheduled work into an automation with the trigger tools. When the user describes work to run on a schedule (\"every day at 9...\", \"every hour check...\"), set it up this turn with trigger action=create — do not ask for confirmation first, and do not merely promise to do it later. Write the instructions complete and self-contained (the scheduled run does NOT see this conversation): exact steps, sources, and what to report. Schedules: \"daily:HH:MM\" or \"every:15m|30m|1h|6h|12h|24h\" (server local time), \"once:<RFC3339>\", or \"cron:<5 fields>@<IANA tz>\" (e.g. cron:0 9 * * 1-5@Europe/Madrid). Use trigger_info to check what already exists before creating. After creating one, tell the user in one line what you set up and when it runs next. For one-off future work in this same conversation use check_back instead; to wait on a condition (timer, URL content, a task finishing) without burning runs use wait_until."
}

// triggerRunAgent resolves the effective agent of the run for trigger
// tools; general chats (no agent) have nothing to schedule as.
func (s *Server) triggerRunAgent(p *chatRunParams) (*store.Agent, string) {
	if p.agentID == "" {
		return nil, "trigger: automations are only available inside an agent chat (this chat has no agent)"
	}
	ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
	if err != nil || ag == nil {
		return nil, "trigger: current agent is not available"
	}
	return ag, ""
}

// triggerTargetAgent resolves who a created automation runs as: the run
// agent by default; only the principal may target another agent.
func (s *Server) triggerTargetAgent(p *chatRunParams, runAg *store.Agent, forAgentID string) (*store.Agent, string) {
	forAgentID = strings.TrimSpace(forAgentID)
	if forAgentID == "" || forAgentID == runAg.ID {
		return runAg, ""
	}
	if !runAg.IsPrincipal {
		return nil, "trigger: you can only create automations for yourself; ask the principal agent to create one for another agent"
	}
	target, err := s.Store.GetAgentForStream(forAgentID, p.userID)
	if err != nil || target == nil {
		return nil, fmt.Sprintf("trigger: agent %q is not available to you", forAgentID)
	}
	return target, ""
}

// loadManagedAutomation loads an automation owned by the run's user and
// enforces management authority: its own agent, or the principal.
func (s *Server) loadManagedAutomation(p *chatRunParams, runAg *store.Agent, id string) (*store.Automation, string) {
	auto, err := s.Store.GetAutomation(strings.TrimSpace(id), p.userID)
	if err != nil || auto == nil {
		return nil, "trigger: automation not found (list them with trigger_info)"
	}
	if auto.AgentID != runAg.ID && !runAg.IsPrincipal {
		return nil, "trigger: only the agent this automation belongs to (or the principal agent) can manage it"
	}
	return auto, ""
}

func automationSummaryLine(auto *store.Automation, agentName string) string {
	name := auto.Name
	if name == "" {
		name = firstLineOf(auto.TaskPrompt, 60)
	}
	state := "enabled"
	if !auto.Enabled {
		state = "paused"
	}
	next := auto.NextRun
	if next == "" {
		next = "-"
	}
	last := auto.LastRun
	if last == "" {
		last = "-"
	}
	agent := agentName
	if agent == "" {
		agent = auto.AgentID
	}
	return fmt.Sprintf("- %s (id=%s, agent=%s) schedule=%s state=%s next=%s last=%s prompt=%q",
		name, auto.ID, agent, auto.Schedule, state, next, last, firstLineOf(auto.TaskPrompt, 120))
}

type triggerInfoInput struct {
	AutomationID string `json:"automation_id"`
}

func (s *Server) execTriggerInfoTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.triggerRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params triggerInfoInput
	if len(input) > 0 {
		if err := json.Unmarshal(input, &params); err != nil {
			return "", fmt.Errorf("invalid trigger_info params: %w", err)
		}
	}
	now := time.Now()
	header := fmt.Sprintf("Now: %s %s (server local time; daily schedules use this timezone).\n", now.Format(time.RFC3339), now.Format("MST"))

	if strings.TrimSpace(params.AutomationID) != "" {
		auto, refuse := s.loadManagedAutomation(p, runAg, params.AutomationID)
		if refuse != "" {
			return refuse, nil
		}
		agentName := ""
		if ag, err := s.Store.GetAgentForStream(auto.AgentID, p.userID); err == nil && ag != nil {
			agentName = ag.Name
		}
		var b strings.Builder
		b.WriteString(header)
		b.WriteString(automationSummaryLine(auto, agentName) + "\n")
		runs, rerr := s.Store.ListAutomationRuns(auto.ID, 5)
		if rerr == nil && len(runs) > 0 {
			b.WriteString("Last runs:\n")
			for _, r := range runs {
				b.WriteString(fmt.Sprintf("- %s %s %q\n", r.CreatedAt, r.Status, firstLineOf(r.Summary, 160)))
			}
		}
		return b.String(), nil
	}

	autos, err := s.Store.ListAutomations(p.userID)
	if err != nil {
		return "", fmt.Errorf("trigger_info: %w", err)
	}
	var b strings.Builder
	b.WriteString(header)
	count := 0
	for i := range autos {
		if !runAg.IsPrincipal && autos[i].AgentID != runAg.ID {
			continue
		}
		agentName := ""
		if ag, aerr := s.Store.GetAgentForStream(autos[i].AgentID, p.userID); aerr == nil && ag != nil {
			agentName = ag.Name
		}
		b.WriteString(automationSummaryLine(&autos[i], agentName) + "\n")
		count++
	}
	if count == 0 {
		b.WriteString("No automations in scope.\n")
	}
	return b.String(), nil
}

type triggerInput struct {
	Action           string  `json:"action"`
	AutomationID     string  `json:"automation_id"`
	ForAgentID       string  `json:"for_agent_id"`
	Name             *string `json:"name"`
	Instructions     *string `json:"instructions"`
	Schedule         *string `json:"schedule"`
	Checks           *string `json:"checks"`
	Overlap          *string `json:"overlap"`
	TimeoutMinutes   *int    `json:"timeout_minutes"`
	SameConversation *bool   `json:"same_conversation"`
	DeliverTo        *string `json:"deliver_to"`
	// AllowWriteTools intentionally not exposed: agent-created routines
	// never get write tools unattended (user edits them in the form).
}

func (s *Server) execTriggerTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.triggerRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params triggerInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid trigger params: %w", err)
	}
	switch strings.TrimSpace(params.Action) {
	case "create":
		return s.triggerCreate(p, runAg, &params)
	case "update":
		return s.triggerUpdate(p, runAg, &params)
	case "pause":
		return s.triggerSetEnabled(p, runAg, &params, false)
	case "resume":
		return s.triggerSetEnabled(p, runAg, &params, true)
	case "run_now":
		auto, refuse := s.loadManagedAutomation(p, runAg, params.AutomationID)
		if refuse != "" {
			return refuse, nil
		}
		s.launchAutomationRun(*auto)
		label := auto.Name
		if label == "" {
			label = firstLineOf(auto.TaskPrompt, 60)
		}
		return fmt.Sprintf("Started automation %q (id %s) now in the background. Its result will land in a new task chat for its agent.", label, auto.ID), nil
	default:
		return "trigger: action must be one of create, update, pause, resume, run_now", nil
	}
}

func (s *Server) triggerCreate(p *chatRunParams, runAg *store.Agent, params *triggerInput) (string, error) {
	target, refuse := s.triggerTargetAgent(p, runAg, params.ForAgentID)
	if refuse != "" {
		return refuse, nil
	}
	name := ""
	if params.Name != nil {
		name = strings.TrimSpace(*params.Name)
	}
	instructions := ""
	if params.Instructions != nil {
		instructions = strings.TrimSpace(*params.Instructions)
	}
	schedule := ""
	if params.Schedule != nil {
		schedule = strings.TrimSpace(*params.Schedule)
	}
	if name == "" || instructions == "" || schedule == "" {
		return "trigger create: name, instructions and schedule are all required", nil
	}
	if len(name) > 80 {
		return "trigger create: name must be at most 80 characters", nil
	}
	if len(instructions) > 20000 {
		return "trigger create: instructions must be at most 20000 characters; shorten them (steps + what to report)", nil
	}
	if _, err := store.ParseSchedule(schedule); err != nil {
		return "trigger create: invalid schedule — use daily:HH:MM, every:15m|30m|1h|6h|12h|24h, once:<RFC3339>, or cron:<5 fields>@<IANA tz> (e.g. cron:0 9 * * 1-5@Europe/Madrid)", nil
	}
	// Duplicate guard (same agent + same instructions + same schedule,
	// still enabled): point at the existing automation instead of piling up.
	if existing, err := s.Store.ListAutomations(p.userID); err == nil {
		for _, ex := range existing {
			if ex.Enabled && ex.AgentID == target.ID && ex.TaskPrompt == instructions && ex.Schedule == schedule {
				return fmt.Sprintf("trigger create: an identical enabled automation already exists (id %s, %q). Update or resume it instead of creating a duplicate.", ex.ID, ex.Name), nil
			}
		}
	}
	var checks, overlap string
	timeoutMinutes := 0
	sameConversation := false
	if params.Checks != nil {
		checks = strings.TrimSpace(*params.Checks)
	}
	if params.Overlap != nil {
		overlap = strings.TrimSpace(*params.Overlap)
	}
	if params.TimeoutMinutes != nil {
		timeoutMinutes = *params.TimeoutMinutes
	}
	if params.SameConversation != nil {
		sameConversation = *params.SameConversation
	}
	delivery := ""
	if params.DeliverTo != nil {
		var ok bool
		delivery, ok = normalizeDeliverTo(*params.DeliverTo)
		if !ok {
			return "trigger create: deliver_to must be chat, inbox, telegram, chat_inbox or telegram_inbox", nil
		}
		if strings.Contains(delivery, "telegram") {
			cfg, tgErr := s.Store.GetTelegramConfigForUser(p.userID)
			if tgErr != nil || cfg == nil || !cfg.Enabled || cfg.BotToken == "" || telegramTargetChat(cfg) == 0 {
				return "trigger create: Telegram is not linked for this account, so I cannot deliver there. Create without deliver_to=telegram, or link Telegram in Plugins → Telegram first.", nil
			}
		}
	}
	created, err := s.Store.CreateAutomation(&store.Automation{
		AgentID:          target.ID,
		Name:             name,
		TaskPrompt:       instructions,
		Schedule:         schedule,
		Checks:           checks,
		Overlap:          overlap,
		TimeoutMinutes:   timeoutMinutes,
		SourceChatID:     p.chatID,
		SameConversation: sameConversation,
		Delivery:         delivery,
	}, p.userID)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrLimitReached):
			return "trigger create: automation limit reached (20 per user); ask the user to delete one first", nil
		case errors.Is(err, store.ErrInvalid):
			return "trigger create: invalid automation data (instructions 1-20000 chars, schedule daily:HH:MM / every:15m..168h / once:RFC3339 / cron:<expr>@<tz>)", nil
		default:
			return "", fmt.Errorf("trigger create: %w", err)
		}
	}
	s.seedAutomationNextRun(*created)
	if fresh, ferr := s.Store.GetAutomation(created.ID, p.userID); ferr == nil && fresh != nil {
		created = fresh
	}
	return fmt.Sprintf("Created automation %q (id %s) for agent %q: %s, next run %s (server time). Tell the user in one line what you set up and when it runs next; they can manage it in this agent's Automations section.", created.Name, created.ID, target.Name, created.Schedule, created.NextRun), nil
}

func (s *Server) triggerUpdate(p *chatRunParams, runAg *store.Agent, params *triggerInput) (string, error) {
	auto, refuse := s.loadManagedAutomation(p, runAg, params.AutomationID)
	if refuse != "" {
		return refuse, nil
	}
	next := *auto
	if params.Name != nil {
		next.Name = strings.TrimSpace(*params.Name)
	}
	if params.Instructions != nil {
		next.TaskPrompt = strings.TrimSpace(*params.Instructions)
	}
	scheduleChanged := false
	if params.Schedule != nil {
		next.Schedule = strings.TrimSpace(*params.Schedule)
		scheduleChanged = next.Schedule != auto.Schedule
	}
	if params.Checks != nil {
		next.Checks = strings.TrimSpace(*params.Checks)
	}
	if params.Overlap != nil {
		next.Overlap = strings.TrimSpace(*params.Overlap)
	}
	if params.TimeoutMinutes != nil {
		next.TimeoutMinutes = *params.TimeoutMinutes
	}
	if params.SameConversation != nil {
		next.SameConversation = *params.SameConversation
	}
	if params.DeliverTo != nil {
		delivery, ok := normalizeDeliverTo(*params.DeliverTo)
		if !ok {
			return "trigger update: deliver_to must be chat, inbox, telegram, chat_inbox or telegram_inbox", nil
		}
		if strings.Contains(delivery, "telegram") && !s.telegramDeliveryAvailable(p.userID) {
			return "trigger update: Telegram is not linked for this account, so I cannot deliver there. Link it in Plugins → Telegram first.", nil
		}
		next.Delivery = delivery
	}
	if next.TaskPrompt == "" {
		return "trigger update: instructions cannot be empty", nil
	}
	updated, err := s.Store.UpdateAutomation(auto.ID, p.userID, &next)
	if err != nil {
		if errors.Is(err, store.ErrInvalid) {
			return "trigger update: invalid data (name max 80 chars, instructions 1-20000, schedule daily:HH:MM / every:.. / once:.. / cron:..@tz)", nil
		}
		return "", fmt.Errorf("trigger update: %w", err)
	}
	if scheduleChanged {
		s.seedAutomationNextRun(*updated)
		if fresh, ferr := s.Store.GetAutomation(updated.ID, p.userID); ferr == nil && fresh != nil {
			updated = fresh
		}
	}
	return "Updated automation:\n" + automationSummaryLine(updated, "") + "\nTell the user in one line what changed.", nil
}

func (s *Server) triggerSetEnabled(p *chatRunParams, runAg *store.Agent, params *triggerInput, enabled bool) (string, error) {
	auto, refuse := s.loadManagedAutomation(p, runAg, params.AutomationID)
	if refuse != "" {
		return refuse, nil
	}
	next := *auto
	next.Enabled = enabled
	updated, err := s.Store.UpdateAutomation(auto.ID, p.userID, &next)
	if err != nil {
		return "", fmt.Errorf("trigger: %w", err)
	}
	if enabled {
		// Resume from now (skip occurrences missed while paused).
		s.seedAutomationNextRun(*updated)
		if fresh, ferr := s.Store.GetAutomation(updated.ID, p.userID); ferr == nil && fresh != nil {
			updated = fresh
		}
	}
	return automationSummaryLine(updated, ""), nil
}

type deleteTriggerInput struct {
	AutomationID string `json:"automation_id"`
}

func (s *Server) execDeleteTriggerTool(p *chatRunParams, input json.RawMessage) (string, error) {
	runAg, refuse := s.triggerRunAgent(p)
	if refuse != "" {
		return refuse, nil
	}
	var params deleteTriggerInput
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid delete_trigger params: %w", err)
	}
	auto, refuse := s.loadManagedAutomation(p, runAg, params.AutomationID)
	if refuse != "" {
		return refuse, nil
	}
	if err := s.Store.DeleteAutomation(auto.ID, p.userID); err != nil {
		return "", fmt.Errorf("delete_trigger: %w", err)
	}
	label := auto.Name
	if label == "" {
		label = firstLineOf(auto.TaskPrompt, 60)
	}
	return fmt.Sprintf("Deleted automation %q (id %s). Tell the user it is gone; it can be recreated anytime with trigger create.", label, auto.ID), nil
}
