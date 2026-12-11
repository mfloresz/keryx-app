package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// executeWorkRun is the shared execution core for durable agent work:
// scheduled automation runs and manual agent tasks both land here. It
// resolves model/provider, builds the agent system prompt (bundle, skills,
// knowledge, memory, workspace, delegation, output schema), assembles the
// tool set under the run's write policy, and drives the shared chat runner
// synchronously. Bookkeeping (task status, automation run records,
// webhooks) is the caller's job.

// workRun carries one durable execution.
type workRun struct {
	ownerID       string
	ag            *store.Agent
	chat          *store.ChatRecord
	messages      []ai.ChatMessage
	userMessageID string
	allowWrite    bool
	outputSchema  string
	// interactive runs (manual tasks) get the approval hook for writes and
	// destructive MCP tools; unattended runs (scheduled) deny writes
	// unless allowWrite and never include destructive MCP tools.
	interactive bool
	depth       int
	// consult strips state-changing tools (delegated question runs).
	consult bool
	// timeoutMinutes caps this run (0 = default task timeout).
	timeoutMinutes int
	// originChannel is where the requesting turn came from ("web",
	// "telegram", "" for system runs); turnKind is "user" for a direct
	// user turn executed through the work machinery (Telegram) and
	// "work" otherwise. Scheduling eligibility keys off these.
	originChannel string
	turnKind      string
	// runKind is the durable task kind when running as a task ("", for
	// direct turns). Eligibility checks distinguish unattended runs.
	runKind string
	// parentApprovalMode flows down from the delegating run.
	parentApprovalMode string
}

func (s *Server) executeWorkRun(ctx context.Context, w workRun) (ai.ChatStreamResult, string, error) {
	chat := w.chat
	ag := w.ag
	chatID := chat.ID

	modelID, ok := s.automationModelID(chat)
	if !ok {
		return ai.ChatStreamResult{}, "", fmt.Errorf("no model preset configured")
	}
	if ag.ModelID != "" {
		if pub, rok := s.resolveAgentPublicModelID(ag.ModelID); rok {
			modelID = pub
		}
	}
	provider, resolvedModel, err := s.getProviderForModel(modelID, ai.SessionForChat(chatID))
	if err != nil {
		return ai.ChatStreamResult{}, "", fmt.Errorf("provider unavailable: %w", err)
	}

	systemPrompt := ag.SystemPrompt
	// The agent's allowlist (private + assigned panel skills) gates preload,
	// discovery and load_skill for durable runs too (delegated children
	// inherit this path with their own allowlist).
	allowedSkills := s.agentAllowedSkills(w.ownerID, ag)
	systemPrompt += renderSkillSections(allowedSkills, skillHeaderBound)
	agentKnowledge := s.loadAgentKnowledge(ag.Knowledge, w.ownerID)
	systemPrompt += buildKnowledgeSection(capKnowledgeFiles(agentKnowledge, knowledgeBudgetChars))
	systemPrompt += s.Store.UserMemoryPromptSection(w.ownerID, ag.ID)
	systemPrompt += s.agentLogPromptSection(w.ownerID, ag.ID)
	webSearchActive, braveAPIKey := s.webSearchAvailabilityFor(ag.Tools)
	fetchActive := webSearchActive || slices.Contains(ag.Tools, store.AgentToolFetchURL)
	if webSearchActive {
		systemPrompt += s.buildSearchSystemPrompt()
	} else if fetchActive {
		systemPrompt += s.buildFetchSystemPrompt()
	}
	if chat.Summary != "" {
		systemPrompt += "\n\n---\n\n### Conversation Summary (earlier messages)\n" + ai.TruncateText(chat.Summary, 20000)
	}
	var project *store.Project
	if chat.ProjectID != "" {
		if p, pErr := s.Store.GetProjectForOwner(chat.ProjectID, w.ownerID); pErr == nil {
			project = p
		}
	}
	skills := allowedSkills
	if len(skills) > 0 {
		systemPrompt += s.buildSkillsPromptWithResources(skills)
	}
	delegateActive := agentToolAllowed(store.AgentToolDelegate, ag.Tools)
	if delegateActive {
		systemPrompt += s.buildDelegationPrompt(w.ownerID)
	}
	// Durable runs carry the same trigger tools (an automation run may
	// set up follow-up routines of its own).
	systemPrompt += buildTriggerPromptSection()
	systemPrompt += buildThreadPromptSection()
	if tgCfg, tgErr := s.Store.GetTelegramConfigForUser(w.ownerID); tgErr == nil {
		systemPrompt += buildTelegramPromptSection(tgCfg)
	}
	if ag.IsPrincipal {
		systemPrompt += buildChiefPromptSection()
	}
	if strings.TrimSpace(w.outputSchema) != "" {
		systemPrompt += "\n\n### Output format\nReply with ONLY a JSON value matching this JSON Schema, no prose before or after:\n" + w.outputSchema
	}
	if project != nil {
		files, fErr := s.Store.ListProjectFiles(project.ID, w.ownerID)
		if fErr != nil {
			files = nil
		}
		systemPrompt += buildProjectWorkspacePrompt(project, files)
	}
	systemPrompt = s.applyUserContext(systemPrompt, "", "", "", "", w.ownerID)

	var projectExec ai.ToolExecFunc
	if project != nil {
		projectExec = projectToolExec(s, project.ID, w.ownerID)
		if !w.interactive && !w.allowWrite {
			projectExec = guardWriteTools(projectExec, false)
		}
	}
	assistantMessageID := generateID()
	mode := approvalModeOf(ag)
	if w.parentApprovalMode != "" {
		mode = strongerApprovalMode(w.parentApprovalMode, mode)
	}
	includeDestructive := w.interactive && mode != "auto"
	// Agent/automation work has no composer selection: nil keeps every
	// enabled server (the agent's own configuration is its opt-in).
	mcpDefs, mcpRefs := s.mcpToolSet(ctx, w.ownerID, includeDestructive, agentMcpScope(ag, nil))
	if len(mcpDefs) > 0 {
		systemPrompt += buildMcpSystemPrompt()
		systemPrompt += s.mcpServerInstructionsSection(w.ownerID, mcpRefs)
	}
	budget := contextBudgetFor(modelID)
	params := chatRunParams{
		chatID:              chatID,
		userID:              w.ownerID,
		model:               resolvedModel,
		messages:            ai.FitMessagesToBudget(w.messages, budget),
		fullMessages:        w.messages,
		contextBudget:       budget,
		contextWindowTokens: contextWindowTokensFor(modelID),
		compactionThreshold: s.compactionThreshold(),
		systemPrompt:        systemPrompt,
		tools: chatToolSet(chatToolOptions{
			webSearchActive: webSearchActive,
			fetchURL:        fetchActive,
			delegate:        delegateActive,
			searchKnowledge: knowledgeOverflowsPrompt(agentKnowledge),
			remember:        true,
			project:         project != nil,
			loadSkill:       len(skills) > 0,
			createBot:       ag.IsPrincipal,
			triggers:        true,
			infoTools:       true,
			waits:           true,
			threadTools:     true,
			chiefTools:      ag.IsPrincipal,
			inboxTools:      true,
			agentTools:      ag.Tools,
			mcpDefs:         mcpDefs,
		}),
		temperature:    ag.Temperature,
		maxSteps:       taskStepsFor(ag),
		timeout:        taskTimeoutFor(w.timeoutMinutes),
		responseSchema: w.outputSchema,
		mcpRefs:        mcpRefs,
		extraUsage:     &ai.Usage{},
		knowledgeFiles: agentKnowledge,
		agentID:        ag.ID,
		approvalMode:   mode,
		projectID:      chat.ProjectID,
		delegateDepth:  w.depth,
		originChannel:  w.originChannel,
		turnKind:       w.turnKind,
		runKind:        w.runKind,
		steerDrain: func() []string {
			return s.drainSteer(chatID)
		},
		projectExec:        projectExec,
		webSearchActive:    webSearchActive,
		braveAPIKey:        braveAPIKey,
		provider:           provider,
		providerID:         providerIDForModel(modelID),
		userMessageID:      w.userMessageID,
		assistantMessageID: assistantMessageID,
		titleChat:          nil,
	}
	if w.consult {
		params.tools = filterConsultTools(params.tools)
	}
	if w.interactive && mode == "ask" && !w.allowWrite {
		params.approvalHook = func(active *activeStream) ai.ToolApprovalFunc {
			return s.toolApprovalHook(chatID, active, mcpRefs)
		}
	}
	// Usage is recorded by streamChatRun (it owns the totals).
	result, runErr := s.executeChatRun(ctx, params)
	if runErr == nil && strings.TrimSpace(w.outputSchema) != "" && !isValidJSONOutput(result.Text) {
		runErr = fmt.Errorf("output is not valid JSON matching the configured schema")
	}
	return result, assistantMessageID, runErr
}

// taskRunTimeout bounds one durable task execution end to end. Tasks have
// no step cap (deep research can need 100+ turns), so time is the bound
// together with the daily token quota.
const taskRunTimeout = 2 * time.Hour

func taskTimeoutFor(minutes int) time.Duration {
	if minutes > 0 {
		return time.Duration(minutes) * time.Minute
	}
	return taskRunTimeout
}

// approvalModeOf resolves an agent's approval mode ("" = ask).
func approvalModeOf(ag *store.Agent) string {
	if ag == nil || ag.ApprovalMode == "" {
		return "ask"
	}
	return ag.ApprovalMode
}

// taskStepsFor resolves the step cap for a durable run: the agent's own
// explicit setting wins; otherwise the run is unlimited (-1).
func taskStepsFor(ag *store.Agent) int {
	if ag != nil && ag.MaxSteps > 0 {
		return ag.MaxSteps
	}
	return -1
}

// chatHistoryMessages converts a chat's stored UI messages into provider
// messages (text parts only), returning the last user message id for the
// run's start event. Tool-call parts are not reconstructed in v1 — the
// summary plus message texts carry the continuity.
func (s *Server) chatHistoryMessages(chatID string) ([]ai.ChatMessage, string) {
	stored, err := s.Store.ChatMessages(chatID)
	if err != nil {
		return nil, ""
	}
	var out []ai.ChatMessage
	lastUserID := ""
	for _, m := range stored {
		role, _ := m["role"].(string)
		if role != "user" && role != "assistant" {
			continue
		}
		text := strings.TrimSpace(uiMessageText(m))
		if text == "" {
			continue
		}
		out = append(out, ai.ChatMessage{Role: role, Content: text})
		if role == "user" {
			if id, _ := m["id"].(string); id != "" {
				lastUserID = id
			}
		}
	}
	return out, lastUserID
}

// persistTaskUserMessage appends a user text message to a chat and returns
// its id (the same UI-message shape automations persist).
func (s *Server) persistTaskUserMessage(chatID, text string) (string, error) {
	id := generateID()
	msg := map[string]any{
		"id":        id,
		"role":      "user",
		"createdAt": time.Now().UTC().Format(time.RFC3339),
		"parts":     []any{map[string]any{"type": "text", "text": text}},
	}
	if err := s.Store.UpsertChatMessage(chatID, msg); err != nil {
		return "", err
	}
	return id, nil
}

// persistAssistantTextMessage appends a plain assistant text message
// to a chat: the visible surface for system-originated lines that are
// NOT user input (automation reports in the source chat, delegated
// settlements that could not wake the parent, wait-fired notices) —
// OpenMausBot's bot/text lines. The agent's own next turn sees it in
// history as prior assistant output.
func (s *Server) persistAssistantTextMessage(chatID, text string) (string, error) {
	id := generateID()
	msg := map[string]any{
		"id":        id,
		"role":      "assistant",
		"createdAt": time.Now().UTC().Format(time.RFC3339),
		"parts":     []any{map[string]any{"type": "text", "text": text}},
	}
	if err := s.Store.UpsertChatMessage(chatID, msg); err != nil {
		return "", err
	}
	return id, nil
}

// linkChatTask stamps the task id onto its chat (chat.task_id).
func (s *Server) linkChatTask(chatID, ownerID, taskID string) {
	chat, err := s.Store.GetChat(chatID, ownerID)
	if err != nil {
		slog.Warn("link chat task: failed to load chat", "error", err, "chat", chatID, "task", taskID)
		return
	}
	chat.TaskID = taskID
	if _, err := s.Store.SaveChat(chat, ownerID); err != nil {
		slog.Warn("link chat task: failed to save chat", "error", err, "chat", chatID, "task", taskID)
	}
}

// firstLineOf collapses text to a single line capped at max runes.
func firstLineOf(text string, maxRunes int) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	line = strings.Join(strings.Fields(line), " ")
	return truncateRunes(line, maxRunes)
}
