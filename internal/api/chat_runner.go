package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// chatRunParams carries everything a chat generation needs. The HTTP handler
// builds it after all synchronous validation; automations build the same
// struct with a different write policy and no approval hook.
type chatRunParams struct {
	chatID, userID string
	// model is the upstream model id already resolved by the provider.
	model    string
	messages []ai.ChatMessage
	// fullMessages is the pre-trim conversation, kept for the background
	// summarizer.
	fullMessages []ai.ChatMessage
	// contextBudget is the model's character budget (see contextBudgetFor);
	// it sizes the background summarizer's trigger window.
	contextBudget int
	// contextWindowTokens is the model's full context window in tokens,
	// used only for usage display (the badge limit). Unlike
	// contextBudget it carries no output reserve. 0 falls back to
	// contextBudget/4.
	contextWindowTokens int
	// compactionThreshold is the fraction of contextBudget at which the
	// loop compacts (see Server.compactionThreshold).
	compactionThreshold float64
	systemPrompt        string
	tools               []ai.ToolDefinition
	// projectExec dispatches project workspace tools; nil without a project.
	// Unattended runs wrap it with guardWriteTools.
	projectExec     ai.ToolExecFunc
	webSearchActive bool
	braveAPIKey     string
	provider        ai.Provider
	// providerID is the catalog id behind model (e.g. "chutes"); used to
	// tell whether the title model runs on a different provider.
	providerID         string
	userMessageID      string
	assistantMessageID string
	// titleChat is the chat as loaded at request time; title generation runs
	// when it still has no title. Nil for automations.
	titleChat *store.ChatRecord
	language  string
	// approvalHook builds the interactive tool-approval hook from the
	// registered activeStream (HTTP path: write tools wait for the user).
	// Nil for unattended runs, which execute every allowed tool.
	approvalHook func(*activeStream) ai.ToolApprovalFunc
	// Generation knobs from the agent bundle (nil/zero = provider defaults).
	temperature    *float64
	maxSteps       int
	timeout        time.Duration
	responseSchema string
	// mcpRefs dispatches exposed MCP tool names to their servers.
	mcpRefs map[string]mcpToolRef
	// delegateDepth is the delegation nesting level of this run (0 = direct
	// user/automation run); execDelegateTool refuses beyond the cap.
	delegateDepth int
	// agentID is the effective agent of this run ("" for plain chats);
	// used to scope memories and delegated task chats.
	agentID string
	// approvalMode is this run's effective approval mode ("ask"|"auto"|
	// "never"); delegate flows it down to children.
	approvalMode string
	// originChannel records where the requesting turn came from ("web"
	// for the HTTP chat path, "telegram" for Telegram turns, "" for
	// system/work runs). turnKind is "user" for direct user turns and
	// "work" for durable-task executions; "" on legacy/internal callers
	// is treated as a direct user turn. runKind is the task kind for
	// work runs ("" for direct turns).
	originChannel string
	turnKind      string
	runKind       string
	projectID     string
	// steerDrain returns queued mid-run steering messages for this chat.
	steerDrain func() []string
	// extraUsage accumulates sub-agent (delegate) token usage so the run's
	// total can be accounted against the user quota.
	extraUsage *ai.Usage
	// knowledgeFiles is the agent's full knowledge corpus for
	// search_knowledge (the prompt section only carries the capped part).
	knowledgeFiles []knowledgeFile
	// active is the run's stream registry entry (set by streamChatRun);
	// delegated runs broadcast sources/artifacts through the parent's.
	active *activeStream
	// timeline accumulates the run's process parts in production order
	// (set by streamChatRun before the provider call). Delegated child
	// runs inherit the parent's timeline, so the sources/artifacts they
	// produce land in the parent message at the delegate step's position.
	timeline *processTimeline
}

// chatToolOptions are the inputs of chatToolSet.
type chatToolOptions struct {
	webSearchActive bool
	fetchURL        bool
	delegate        bool
	searchKnowledge bool
	remember        bool
	// delegateForced lets group chats delegate even when the master
	// agent's whitelist does not list the delegate tool.
	delegateForced bool
	project        bool
	loadSkill      bool
	// createBot registers the create_bot tool (principal agent runs only;
	// execCreateBotTool re-checks).
	createBot bool
	// triggers registers trigger_info/trigger/delete_trigger (agent runs
	// only; exec re-checks agent + authority).
	triggers bool
	// infoTools registers the introspection/self tools (usage, models,
	// session search, decide/extract, memory log, team memory, skills).
	infoTools bool
	// waits registers check_back/wait_until/list_waits/cancel_wait
	// (agent runs only).
	waits bool
	// threadTools registers thread management + self-threads (agent
	// runs only).
	threadTools bool
	// chiefTools registers principal-only team tools (principal runs
	// only; exec re-checks).
	chiefTools bool
	// inboxTools registers message_person/list_unread_notifications
	// (agent runs only).
	inboxTools bool
	// mcpDefs are the discovered MCP tool definitions for this run.
	mcpDefs []ai.ToolDefinition
	// agentTools is the agent bundle's Tools whitelist (empty = defaults).
	agentTools []string
}

// chatToolSet assembles the final tool list for a chat run: update_artifact
// (default-on, whitelist-gated), web_search (only when the instance feature
// is active AND whitelisted), project tools (follow the chat's project, never
// agent-selectable), load_skill (when allowed skills exist) and create_bot
// (principal runs only).
func chatToolSet(o chatToolOptions) []ai.ToolDefinition {
	tools := []ai.ToolDefinition{}
	if agentToolAllowed(store.AgentToolUpdateArtifact, o.agentTools) {
		tools = append(tools, buildArtifactToolDefinition())
	}
	if o.webSearchActive && agentToolAllowed(store.AgentToolWebSearch, o.agentTools) {
		tools = append(tools, buildSearchToolDefinition()...)
	}
	if o.project {
		tools = append(tools, buildProjectToolDefinitions()...)
	}
	if o.loadSkill {
		tools = append(tools, buildLoadSkillToolDefinition())
	}
	if o.fetchURL && agentToolAllowed(store.AgentToolFetchURL, o.agentTools) {
		tools = append(tools, buildFetchURLToolDefinition())
	}
	if o.delegate && (o.delegateForced || agentToolAllowed(store.AgentToolDelegate, o.agentTools)) {
		tools = append(tools, buildDelegateToolDefinition())
	}
	if o.createBot {
		tools = append(tools, buildCreateBotToolDefinition())
	}
	if o.triggers {
		tools = append(tools, buildTriggerInfoToolDefinition(), buildTriggerToolDefinition(), buildDeleteTriggerToolDefinition())
	}
	if o.infoTools {
		tools = append(tools, buildInfoToolDefinitions()...)
		tools = append(tools, buildSkillManageToolDefinition())
	}
	if o.waits {
		tools = append(tools, buildWaitToolDefinitions()...)
	}
	if o.threadTools {
		tools = append(tools, buildThreadToolDefinitions()...)
		tools = append(tools, buildSelfManageToolDefinitions()...)
		tools = append(tools, buildRoomToolDefinitions()...)
		tools = append(tools, buildBoardToolDefinitions()...)
	}
	if o.chiefTools {
		tools = append(tools, buildChiefToolDefinitions()...)
	}
	if o.inboxTools {
		tools = append(tools, buildNotificationToolDefinitions()...)
	}
	if o.searchKnowledge {
		tools = append(tools, buildSearchKnowledgeToolDefinition())
	}
	if o.remember {
		tools = append(tools, buildRememberToolDefinition(), buildRecallMemoryToolDefinition())
	}
	tools = append(tools, o.mcpDefs...)
	return tools
}

// chatToolExec builds the tool dispatcher for a run. The web_search citation
// callback and the update_artifact broadcast need the activeStream, so the
// dispatcher is constructed after registration, inside the run. Citations
// and artifacts are recorded on the run's process timeline (p.timeline) at
// the moment they are produced — during the tool's execution, right after
// its placeholder — so they persist in production order.
func (s *Server) chatToolExec(p *chatRunParams, active *activeStream) ai.ToolExecFunc {
	return func(ctx context.Context, toolName string, input json.RawMessage) (string, error) {
		switch toolName {
		case "web_search":
			// Each citation is streamed to the clients so the answer
			// can carry a clickable source list.
			return execWebSearchTool(ctx, s.braveSearchGate(), p.braveAPIKey, p.chatID, p.userID, input, func(title, url string) {
				extra := map[string]string{
					"title": title,
					"url":   url,
				}
				active.broadcast("source", extra)
				// Persisted with the assistant message so the sources
				// survive a reload.
				p.timeline.appendSource(title, url)
				active.setProcessParts(p.timeline.partsSnapshot())
			})
		case "update_artifact":
			// The artifact is versioned in the store and broadcast so
			// the client can render it live; the part is persisted with
			// the assistant message so it survives a reload.
			return s.execUpdateArtifactTool(p.chatID, input, func(upd artifactUpdate) {
				active.broadcast("artifact", map[string]string{
					"artifactId":   upd.ArtifactID,
					"title":        upd.Title,
					"artifactType": upd.ArtifactType,
					"version":      strconv.Itoa(upd.Version),
				})
				p.timeline.appendArtifact(upd)
				active.setProcessParts(p.timeline.partsSnapshot())
			})
		case "load_skill":
			return s.execLoadSkillTool(p.userID, p.agentID, input)
		case "create_bot":
			return s.execCreateBotTool(p, input)
		case "trigger_info":
			return s.execTriggerInfoTool(p, input)
		case "trigger":
			return s.execTriggerTool(p, input)
		case "delete_trigger":
			return s.execDeleteTriggerTool(p, input)
		case "usage_limits":
			return s.execUsageLimitsTool(p)
		case "list_models":
			return s.execListModelsTool(p)
		case "session_search":
			return s.execSessionSearchTool(p, input)
		case "decide":
			return s.execDecideTool(ctx, p, input)
		case "extract":
			return s.execExtractTool(ctx, p, input)
		case "memory_log":
			return s.execMemoryLogTool(p, input)
		case "propose_team_memory":
			return s.execTeamMemoryTool(p, input)
		case "skills_list":
			return s.execSkillsListTool(p, input)
		case "skill_manage":
			return s.execSkillManageTool(p, input)
		case "check_back":
			return s.execCheckBackTool(p, input)
		case "wait_until":
			return s.execWaitUntilTool(p, input)
		case "list_waits":
			return s.execListWaitsTool(p)
		case "cancel_wait":
			return s.execCancelWaitTool(p, input)
		case "list_threads":
			return s.execListThreadsTool(p)
		case "close_thread":
			return s.execCloseThreadTool(p, input)
		case "rename_thread":
			return s.execRenameThreadTool(p, input)
		case "set_main_thread":
			return s.execSetMainThreadTool(p, input)
		case "start_thread":
			return s.execStartThreadTool(p, input)
		case "burst":
			return s.execBurstTool(p, input)
		case "assignment_status":
			return s.execAssignmentStatusTool(p, input)
		case "propose_profile":
			return s.execProposeProfileTool(p, input)
		case "propose_model":
			return s.execProposeModelTool(p, input)
		case "propose_bot_deletion":
			return s.execProposeBotDeletionTool(p, input)
		case "retry_thread":
			return s.execRetryThreadTool(p, input)
		case "propose_team_setup":
			return s.execProposeTeamSetupTool(p, input)
		case "list_team_library":
			return s.execListTeamLibraryTool(p)
		case "list_rooms":
			return s.execListRoomsTool(p)
		case "post_to_room":
			return s.execPostToRoomTool(p, input)
		case "manage_room":
			return s.execManageRoomTool(p, input)
		case "message_person":
			return s.execMessagePersonTool(p, input)
		case "list_unread_notifications":
			return s.execListUnreadNotificationsTool(p)
		case "board_add":
			return s.execBoardAddTool(p, input)
		case "board_list":
			return s.execBoardListTool(p, input)
		case "board_update":
			return s.execBoardUpdateTool(p, input)
		case "fetch_url":
			return execFetchURLTool(ctx, input, func(title, rawURL string) {
				active.broadcast("source", map[string]string{
					"title": title,
					"url":   rawURL,
				})
				p.timeline.appendSource(title, rawURL)
				active.setProcessParts(p.timeline.partsSnapshot())
			})
		case "delegate":
			return s.execDelegateTool(ctx, p, input)
		case "search_knowledge":
			return execSearchKnowledgeTool(p.knowledgeFiles, input)
		case "remember":
			return s.execRememberTool(p, input)
		case "recall_memory":
			return s.execRecallMemoryTool(p, input)
		}
		if _, isMcp := p.mcpRefs[toolName]; isMcp {
			return s.execMCPTool(ctx, p, p.mcpRefs, toolName, input)
		}
		if p.projectExec != nil {
			return p.projectExec(ctx, toolName, input)
		}
		return "", fmt.Errorf("unknown tool: %s", toolName)
	}
}

// startChatRun registers the activeStream, hands it to onActive (the HTTP
// handler subscribes there, BEFORE the goroutine starts, so no event can slip
// between registration and subscription), and spawns the detached generation
// goroutine. Callers that need the run's outcome use executeChatRun instead.
func (s *Server) startChatRun(p chatRunParams, onActive func(*activeStream)) *activeStream {
	// The generation runs on its own context, detached from the HTTP
	// request: a browser reload or navigation drops the observer without
	// killing the model run, which keeps streaming and can be rejoined via
	// GET /api/chats/{id}/stream. If the process exits mid-generation, the
	// periodic partial persistence inside the run bounds the loss to ~1.5s
	// of output.
	runCtx, runCancel := context.WithCancel(context.Background())
	active := s.activeStreams.register(p.chatID, p.assistantMessageID, runCancel)
	if onActive != nil {
		onActive(active)
	}
	go func() {
		defer runCancel()
		defer s.activeStreams.remove(p.chatID, active)
		s.streamChatRun(runCtx, p, active)
	}()
	return active
}

// contextLimitTokens returns the full context window in tokens for
// usage display, falling back to the reserved budget when the caller
// did not provide the window.
func (p *chatRunParams) contextLimitTokens() int {
	if p.contextWindowTokens > 0 {
		return p.contextWindowTokens
	}
	return p.contextBudget / 4
}

// executeChatRun runs a chat generation synchronously on ctx, registering an
// activeStream anyway so a user opening the chat mid-run can watch via
// GET /stream (broadcasts to zero subscribers are free). Automations use it
// to wait for the result.
func (s *Server) executeChatRun(ctx context.Context, p chatRunParams) (ai.ChatStreamResult, error) {
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()
	active := s.activeStreams.register(p.chatID, p.assistantMessageID, runCancel)
	defer s.activeStreams.remove(p.chatID, active)
	return s.streamChatRun(runCtx, p, active)
}

// streamChatRun is the shared generation body: stream from the provider,
// broadcast through the activeStream, persist the (possibly partial)
// assistant message on every exit path, then run the async title/summary
// hooks. Returns the accumulated result and the generation error, if any.
func (s *Server) streamChatRun(ctx context.Context, p chatRunParams, active *activeStream) (ai.ChatStreamResult, error) {
	p.active = active
	// Accumulate partial output locally so an error or cancel can still
	// persist whatever was generated so far. The process parts (reasoning
	// segments, tool calls, sources, artifacts) go into one ordered
	// timeline — see processTimeline — instead of separate buckets that
	// were persisted grouped by type and lost their interleaving.
	timeline := &processTimeline{}
	p.timeline = timeline
	state := &streamRunState{lastPersist: time.Now()}

	titleTargets, titleParallel := s.titleTargetsForRun(p)

	toolExec := s.chatToolExec(&p, active)
	var approval ai.ToolApprovalFunc
	if p.approvalHook != nil {
		approval = p.approvalHook(active)
	}

	streamResult, err := p.provider.ChatStream(ctx, ai.ChatRequest{
		Model:               p.model,
		Messages:            p.messages,
		System:              p.systemPrompt,
		Temperature:         p.temperature,
		MaxToolSteps:        p.maxSteps,
		Timeout:             p.timeout,
		ContextBudgetChars:  p.contextBudget,
		CompactionThreshold: p.compactionThreshold,
		SteerFunc: func() []string {
			if p.steerDrain == nil {
				return nil
			}
			return p.steerDrain()
		},
		ResponseSchema: p.responseSchema,
		// Stable per-chat grouping key for prompt-cache affinity
		// (prompt_cache_key on OpenAI-compat, session_id on OpenRouter).
		CacheKey: ai.SessionForChat(p.chatID),
		Tools:    p.tools,
		ToolExec: toolExec,
		// Tools that change the workspace wait for the user's approval
		// (nil for unattended runs).
		ToolApproval: approval,
	}, func(chunk ai.StreamChunk) {
		state.onChunk(s, p, active, timeline, chunk)
	})

	totalUsage := func() ai.Usage {
		u := streamResult.Usage
		if p.extraUsage != nil {
			u.Add(*p.extraUsage)
		}
		return u
	}

	fullText := streamResult.Text
	fullReasoning := streamResult.Reasoning
	if fullText == "" {
		fullText = state.partialText.String()
	}
	if fullReasoning == "" {
		fullReasoning = timeline.reasoningText()
	}
	// The non-streaming provider path returns the aggregate reasoning
	// without emitting chunks, so the timeline never saw it; seed one
	// reasoning segment so it is not lost.
	if !timeline.hasParts() && fullReasoning != "" {
		timeline.appendReasoning(fullReasoning)
	}

	if err != nil {
		// Persist the partial assistant response (if any) instead of losing it.
		hasOutput := strings.TrimSpace(fullText) != "" || timeline.hasParts()
		if ctx.Err() != nil {
			// The run itself was cancelled (Stop button, superseded by a
			// newer generation for this chat): a clean terminal state, not
			// a provider failure. Superseded subscribers were already
			// released by register(); Stop observers get a finish event.
			if hasOutput {
				s.appendAssistantMessageOrdered(p.chatID, p.userID, p.assistantMessageID, fullText, timeline.partsSnapshot())
			} else {
				s.restorePreviousBranchAfterEmptyRegeneration(p.chatID, p.userID)
			}
			active.broadcastFinish("finish", nil)
			s.recordRunUsage(p.chatID, p.userID, totalUsage(), p.contextLimitTokens())
			return streamResult, err
		}

		// A real failure must be durable. A toast vanishes on reload and the
		// empty assistant bubble left behind gives the user no explanation
		// and no working regenerate button. Persist a visible error part on
		// the assistant message (alongside any partial output) so the
		// transcript explains itself and can be retried after a reload.
		code := streamErrorCode(err)
		message := streamErrorMessage(err)
		s.appendAssistantMessageOrderedWithError(p.chatID, p.userID, p.assistantMessageID, fullText, timeline.partsSnapshot(), code, message)
		state.broadcastStart(p, active)
		slog.Error("chat stream failed", "err", err, "chat", p.chatID, "user", p.userID, "model", p.model)
		active.broadcastFinish("error", map[string]string{
			"error":              message,
			"code":               code,
			"assistantMessageId": p.assistantMessageID,
		})
		s.recordRunUsage(p.chatID, p.userID, totalUsage(), p.contextLimitTokens())
		return streamResult, err
	}

	// An upstream can finish successfully without emitting any usable content.
	// That is just as confusing as a failure: the user would see an empty
	// bubble (or, after a reload, nothing at all). Persist the same retryable
	// error card instead of silently restoring the previous branch.
	if strings.TrimSpace(fullText) == "" && !timeline.hasParts() {
		code := "empty_response"
		message := streamErrorMessage(ai.ErrEmptyResponse)
		s.appendAssistantMessageOrderedWithError(p.chatID, p.userID, p.assistantMessageID, fullText, timeline.partsSnapshot(), code, message)
		state.broadcastStart(p, active)
		active.broadcastFinish("error", map[string]string{
			"error":              message,
			"code":               code,
			"assistantMessageId": p.assistantMessageID,
		})
		s.recordRunUsage(p.chatID, p.userID, totalUsage(), p.contextLimitTokens())
		return streamResult, nil
	}

	// The title (when the chat has none yet) is generated asynchronously after
	// the finish event, so the client no longer waits on it. Parallel runs
	// already started it above.
	savedTitle := s.appendAssistantMessageOrdered(p.chatID, p.userID, p.assistantMessageID, fullText, timeline.partsSnapshot())

	var finishExtra map[string]string
	if savedTitle != "" {
		finishExtra = map[string]string{"title": savedTitle}
	}
	active.broadcastFinish("finish", finishExtra)

	if len(titleTargets) > 0 && !titleParallel {
		s.generateTitleAsync(p.chatID, p.userID, p.language, p.messages, titleTargets)
	}
	// Background memory: fold older history into the chat's summary once
	// the conversation grows past half the default context budget.
	s.maybeSummarizeAsync(p.chatID, p.userID, p.provider, p.fullMessages, p.contextBudget)
	s.maybeConsolidateAsync(p.chatID, p.userID, p.provider, p.fullMessages, p.contextBudget, p.agentID)
	streamResult.Usage = totalUsage()
	s.recordRunUsage(p.chatID, p.userID, streamResult.Usage, p.contextLimitTokens())
	return streamResult, nil
}

// streamRunState tracks the mutable state of one streaming run: whether
// the start event was announced, the accumulated text fallback and the
// partial-persist throttle.
type streamRunState struct {
	started     bool
	partialText strings.Builder
	lastPersist time.Time
}

// broadcastStart announces the assistant message id exactly once (the
// client adopts it as the persisted message id regeneration targets).
func (st *streamRunState) broadcastStart(p chatRunParams, active *activeStream) {
	if st.started {
		return
	}
	active.broadcast("start", map[string]string{
		"userMessageId":      p.userMessageID,
		"assistantMessageId": p.assistantMessageID,
	})
	st.started = true
}

// persistPartial periodically persists the partial assistant message
// while streaming, so a client that (re)loads the chat mid-generation
// sees the text generated so far instead of nothing. The final append
// after the stream ends remains authoritative.
func (st *streamRunState) persistPartial(s *Server, p chatRunParams, active *activeStream, timeline *processTimeline) {
	if time.Since(st.lastPersist) < 1500*time.Millisecond {
		return
	}
	st.lastPersist = time.Now()
	text, _ := active.snapshot()
	if strings.TrimSpace(text) != "" || timeline.hasParts() {
		s.appendAssistantMessageOrdered(p.chatID, p.userID, p.assistantMessageID, text, timeline.partsSnapshot())
	}
}

// onChunk folds one provider chunk into the timeline and broadcasts it
// to subscribers.
func (st *streamRunState) onChunk(s *Server, p chatRunParams, active *activeStream, timeline *processTimeline, chunk ai.StreamChunk) {
	// Send the start event only when the first chunk actually arrives
	// from the provider, so the frontend doesn't create an empty
	// assistant message before the model starts generating.
	if !st.started {
		active.broadcast("start", map[string]string{
			"userMessageId":      p.userMessageID,
			"assistantMessageId": p.assistantMessageID,
		})
		st.started = true
	}

	switch chunk.Kind {
	case ai.StreamChunkReasoning:
		timeline.appendReasoning(chunk.Text)
		active.append("reasoning", chunk.Text)
	case ai.StreamChunkToolCallStart:
		// The model started generating this call's arguments (for
		// update_artifact, the whole document): open its timeline
		// slot now so the chain of thought shows the running step
		// instead of popping in only once the call completes.
		timeline.startTool(chunk.ToolCallID, chunk.ToolName)
		timeline.setToolMeta(chunk.ToolCallID, mcpMetaMap(p.mcpRefs, chunk.ToolName))
		active.broadcast("tool_call_start", mergeMCPMeta(map[string]string{
			"name":       chunk.ToolName,
			"toolCallId": chunk.ToolCallID,
		}, p.mcpRefs, chunk.ToolName))
	case ai.StreamChunkToolCallDelta:
		// Argument fragments are relayed live (the client derives
		// the step label from the partial input, e.g. an artifact
		// title) but not accumulated in the timeline: the completed
		// arguments land via openTool, and the placeholder stays
		// light in the persisted partial message.
		active.broadcast("tool_call_delta", mergeMCPMeta(map[string]string{
			"name":       chunk.ToolName,
			"toolCallId": chunk.ToolCallID,
			"delta":      chunk.Input,
		}, p.mcpRefs, chunk.ToolName))
	case ai.StreamChunkToolCall:
		// Surface live tool activity: the execution stays server-side,
		// the client only learns that a tool was invoked and with what
		// arguments. The placeholder opens the tool's timeline slot;
		// sources/artifacts produced while it runs land right after it.
		timeline.openTool(chunk.ToolCallID, chunk.ToolName, chunk.Input)
		timeline.setToolMeta(chunk.ToolCallID, mcpMetaMap(p.mcpRefs, chunk.ToolName))
		active.broadcast("tool_call", mergeMCPMeta(map[string]string{
			"name":       chunk.ToolName,
			"toolCallId": chunk.ToolCallID,
			"input":      chunk.Input,
		}, p.mcpRefs, chunk.ToolName))
	case ai.StreamChunkToolResult:
		timeline.completeTool(chunk.ToolCallID, chunk.ToolName, chunk.Input, chunk.Output)
		timeline.setToolMeta(chunk.ToolCallID, mcpMetaMap(p.mcpRefs, chunk.ToolName))
		active.broadcast("tool_result", mergeMCPMeta(map[string]string{
			"name":       chunk.ToolName,
			"toolCallId": chunk.ToolCallID,
			"output":     chunk.Output,
		}, p.mcpRefs, chunk.ToolName))
	default:
		st.partialText.WriteString(chunk.Text)
		// Record the text as its own timeline segment: a chunk
		// landing after a tool result opens the candidate final
		// answer, while narration emitted before a tool call
		// stays an intermediate segment in place — never glued
		// onto whatever text comes after the tool.
		timeline.appendText(chunk.Text)
		active.append("text", chunk.Text)
	}
	// Refresh the registry's timeline snapshot on every chunk (before
	// persistPartial's throttle) so a client reconnecting mid-run can
	// rebuild the steps even if the seq ring has trimmed them.
	active.setProcessParts(timeline.partsSnapshot())
	st.persistPartial(s, p, active, timeline)
}

// titleTargetsForRun resolves the title-generation targets for a run
// whose chat has no title yet. The admin-configured title model may
// live on a different provider than the chat model: when it does, both
// requests can run at the same time (there is no prompt cache to share)
// and the title generation starts immediately (parallel=true); with the
// same provider the title keeps running after the finish event.
func (s *Server) titleTargetsForRun(p chatRunParams) ([]titleGenerationTarget, bool) {
	if p.titleChat == nil || p.titleChat.Title != "" {
		return nil, false
	}
	primary := s.titleTargetFor(p.chatID, p.provider)
	if primary.providerID == "" && p.providerID != "" && p.model != "" {
		// Chat's own provider: key it by provider/model so a preset
		// pointing at the same model is not tried twice.
		primary.modelKey = p.providerID + "/" + p.model
	}
	targets := s.titleTargetsFor(p.chatID, primary)
	parallel := primary.providerID != "" && primary.providerID != p.providerID
	if parallel {
		s.generateTitleAsync(p.chatID, p.userID, p.language, p.messages, targets)
	}
	return targets, parallel
}
