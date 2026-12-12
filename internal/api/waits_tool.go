package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// check_back + waits (modeled on OpenMausBot): an agent schedules a return
// to THIS conversation later (check_back: delayed task in the same chat),
// or waits on a condition (timer / URL content / task completion) and gets
// woken in the chat when it holds. No AI runs while waiting.

const checkBackInputSchema = `{
  "type": "object",
  "properties": {
    "delay_minutes": {"type": "integer", "description": "Minutes from now to come back (1..129600). Ignored when 'at' is set."},
    "at": {"type": "string", "description": "Absolute RFC3339 time (with offset) to come back, instead of delay_minutes"},
    "note": {"type": "string", "description": "What to do/check when you return — complete instruction for your future self (this conversation's history will be visible)"},
    "if": {"type": "string", "description": "Optional condition to verify when you return (e.g. 'only report if the deploy finished')"},
    "deliver_to": {"type": "string", "enum": ["chat", "inbox", "telegram", "chat_inbox", "telegram_inbox"], "description": "Where the result should land. Omit to route by origin (Telegram-originated turns answer on Telegram; web turns land in this chat + Inbox). Use telegram ONLY when the user or the instruction explicitly asks for delivery via Telegram."},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["note"]
}`

const waitUntilInputSchema = `{
  "type": "object",
  "properties": {
    "kind": {"type": "string", "enum": ["timer", "url", "task"], "description": "timer: after_minutes elapsed. url: GET url returns content containing 'contains'. task: task_id reaches a terminal state."},
    "after_minutes": {"type": "integer", "description": "timer only: minutes to wait (1..10080)"},
    "url": {"type": "string", "description": "url only: public http(s) URL to poll"},
    "contains": {"type": "string", "description": "url only: substring that must appear in the response body"},
    "task_id": {"type": "string", "description": "task only: id of the task to watch (from a delegate receipt)"},
    "note": {"type": "string", "description": "Optional: what to do when the condition holds (your future self wakes in this chat with it)"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["kind"]
}`

const listWaitsInputSchema = `{
  "type": "object",
  "properties": {
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  }
}`

const cancelWaitInputSchema = `{
  "type": "object",
  "properties": {
    "wait_id": {"type": "string", "description": "ID from wait_until/list_waits"},
    "label": {"type": "string", "description": "Optional short user-visible summary, in the user's language, present tense, under 80 characters. Shown in the activity timeline; omit it if unsure."}
  },
  "required": ["wait_id"]
}`

// isDirectUserTurn reports whether this run is a direct user turn
// (web chat or Telegram), as opposed to a durable work run. Legacy
// callers that never set turnKind are treated as direct turns.
func (p *chatRunParams) isDirectUserTurn() bool {
	return p.turnKind == "" || p.turnKind == "user"
}

// isGroupChatRun reports whether this run is in a group chat. Waits and
// check-backs are not offered in group conversations (OpenMausBot rooms
// exclude the wait tools entirely).
func (s *Server) isGroupChatRun(p *chatRunParams) bool {
	if p == nil || p.chatID == "" {
		return false
	}
	chat, err := s.Store.GetChat(p.chatID, p.userID)
	return err == nil && chat != nil && chat.Kind == store.ChatKindGroup
}

// isPrincipalRun reports whether the running agent is the principal.
func (s *Server) isPrincipalRun(p *chatRunParams) bool {
	if p == nil || p.agentID == "" {
		return false
	}
	ag, err := s.Store.GetAgentForStream(p.agentID, p.userID)
	return err == nil && ag != nil && ag.IsPrincipal
}

// checkBackRunPrompt builds the instruction a due check-back executes
// with, generated at fire time (OpenMausBot shape): what to check, the
// condition, and a late note when the run starts well past due. It is
// injected ephemerally into the run, never persisted as a user message.
func checkBackRunPrompt(task store.AgentTask) string {
	note := strings.TrimSpace(strings.TrimPrefix(task.TaskPrompt, "[Scheduled check-back]"))
	late := ""
	if task.RunAt != "" {
		if due, err := time.Parse(time.RFC3339, task.RunAt); err == nil && time.Since(due) > 2*time.Minute {
			late = fmt.Sprintf(" It was due at %s; this server was asleep or stopped, so it runs now, once, late.", due.Format(time.RFC3339))
		}
	}
	return fmt.Sprintf("[Check back: you set this to come back now. What to check: %s.%s Check it now and carry on the work here; tell the person what you found in a sentence or two. Use check_back again only if it still needs a later look.]", note, late)
}

func buildWaitToolDefinitions() []ai.ToolDefinition {
	return []ai.ToolDefinition{
		{Name: "check_back", Description: "Come back to THIS conversation later on your own at a chosen time (delayed run in this same chat, with full history). Use when you or the user say 'check again in X' / 'remind yourself later'. Not for recurring work — that is trigger. Agent chats only.", InputSchema: checkBackInputSchema},
		{Name: "wait_until", Description: "Wait on a condition without burning a run: timer (after_minutes), url (response contains substring), or task (a task finishes). You will be woken in this chat when it holds. No AI runs while you wait. Agent chats only.", InputSchema: waitUntilInputSchema},
		{Name: "list_waits", Description: "List your pending waits in this chat.", InputSchema: listWaitsInputSchema},
		{Name: "cancel_wait", Description: "Cancel a pending wait by id (you will no longer be woken for it).", InputSchema: cancelWaitInputSchema},
	}
}

// OpenMausBot check-back limits, adopted: at most 10 pending per
// conversation and 50 per bot, no sooner than a minute out, no later
// than 90 days (use a trigger/automation beyond that).
const (
	checkBackPerConversation = 10
	checkBackPerBot          = 50
	checkBackMinDelay        = time.Minute
	checkBackMaxDelay        = 90 * 24 * time.Hour
)

func (s *Server) execCheckBackTool(p *chatRunParams, input json.RawMessage) (string, error) {
	if p.agentID == "" {
		return "check_back: only available inside an agent chat", nil
	}
	if s.isGroupChatRun(p) {
		return "check_back: not available in group chats", nil
	}
	// Eligibility (OpenMausBot): only a turn the person started in their
	// own chat may set a check-back. Handed/delegated work and routine
	// runs finish in their own turn (wait_until is their only wait).
	if !p.isDirectUserTurn() {
		switch p.runKind {
		case store.TaskKindDelegated, store.TaskKindFollowup:
			return "check_back: delegated work cannot set check-backs; use wait_until (once) to be woken in this chat, or finish in this turn", nil
		case store.TaskKindScheduled:
			return "check_back: scheduled runs cannot set check-backs; finish in this turn", nil
		default:
			return "check_back: only a direct user turn can set a check-back; finish in this turn", nil
		}
	}
	var params struct {
		DelayMinutes int    `json:"delay_minutes"`
		At           string `json:"at"`
		Note         string `json:"note"`
		If           string `json:"if"`
		DeliverTo    string `json:"deliver_to"`
		Label        string `json:"label"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid check_back params: %w", err)
	}
	params.Note = strings.TrimSpace(params.Note)
	if params.Note == "" {
		return "check_back: note is required", nil
	}
	var runAt time.Time
	if strings.TrimSpace(params.At) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(params.At))
		if err != nil {
			return "check_back: 'at' must be RFC3339 with offset", nil
		}
		runAt = at
	} else {
		if params.DelayMinutes < 1 || params.DelayMinutes > 129600 {
			return "check_back: delay_minutes must be 1..129600", nil
		}
		runAt = time.Now().Add(time.Duration(params.DelayMinutes) * time.Minute)
	}
	if until := time.Until(runAt); until < checkBackMinDelay-time.Second {
		return "check_back: less than a minute away — do it now in this turn instead", nil
	} else if until > checkBackMaxDelay {
		return "check_back: more than 90 days away — use a trigger/automation instead", nil
	}
	if n, cErr := s.Store.CountPendingCheckbacks(p.userID, p.agentID, p.chatID); cErr == nil && n >= checkBackPerConversation {
		return fmt.Sprintf("check_back: this conversation already has %d check-backs waiting, the most it may. Cancel one first.", checkBackPerConversation), nil
	}
	if n, cErr := s.Store.CountPendingCheckbacks(p.userID, p.agentID, ""); cErr == nil && n >= checkBackPerBot {
		return fmt.Sprintf("check_back: you already have %d check-backs waiting across your conversations, the most a bot may.", checkBackPerBot), nil
	}
	delivery, ok := normalizeDeliverTo(params.DeliverTo)
	if !ok {
		return "check_back: deliver_to must be chat, inbox, telegram, chat_inbox or telegram_inbox", nil
	}
	origin := p.originChannel
	if origin == "" {
		origin = "web"
	}
	if delivery == "" {
		if origin == "telegram" {
			delivery = "telegram"
		} else {
			delivery = "chat,inbox"
		}
	}
	if strings.Contains(delivery, "telegram") {
		cfg, tgErr := s.Store.GetTelegramConfigForUser(p.userID)
		if tgErr != nil || cfg == nil || !cfg.Enabled || cfg.BotToken == "" || telegramTargetChat(cfg) == 0 {
			return "check_back: Telegram is not linked for this account, so I cannot deliver there. Link it in Plugins → Telegram, or schedule without deliver_to=telegram.", nil
		}
	}
	prompt := params.Note
	if strings.TrimSpace(params.If) != "" {
		prompt += " (Only if this holds: " + strings.TrimSpace(params.If) + ". If it does not, end with one short line saying nothing was needed.)"
	}
	// No fake user message is persisted into the conversation: the
	// instruction lives only on the task record and is injected at
	// fire time (see checkBackRunPrompt). The check_back tool call in
	// the activity timeline is the visible trace.
	title := "Check back: " + firstLineOf(params.Note, 60)
	if label := strings.TrimSpace(params.Label); label != "" {
		title = "Check back: " + firstLineOf(label, 60)
	}
	task, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:       p.agentID,
		ChatID:        p.chatID,
		Kind:          store.TaskKindCheckback,
		Title:         title,
		TaskPrompt:    "[Scheduled check-back] " + prompt,
		RunAt:         runAt.UTC().Format(time.RFC3339),
		Depth:         p.delegateDepth,
		OriginChannel: origin,
		Delivery:      delivery,
	}, p.userID)
	if tErr != nil {
		return "", fmt.Errorf("check_back: %w", tErr)
	}
	return fmt.Sprintf("Will check back at %s in this conversation (task %s, delivery: %s): %s", runAt.Format("2006-01-02 15:04 -0700"), task.ID, delivery, params.Note), nil
}

type waitParams struct {
	DueAt    string `json:"due_at,omitempty"`
	URL      string `json:"url,omitempty"`
	Contains string `json:"contains,omitempty"`
	TaskID   string `json:"task_id,omitempty"`
}

func (s *Server) execWaitUntilTool(p *chatRunParams, input json.RawMessage) (string, error) {
	if p.agentID == "" {
		return "wait_until: only available inside an agent chat", nil
	}
	if s.isGroupChatRun(p) {
		return "wait_until: not available in group chats", nil
	}
	// Eligibility (OpenMausBot): scheduled/automation runs cannot wait;
	// handed work (delegated, manual task, follow-up) may hold ONE
	// pending wait in its chat and then finish its turn.
	if p.runKind == store.TaskKindScheduled {
		return "wait_until: scheduled runs cannot set waits; finish in this turn", nil
	}
	if !p.isDirectUserTurn() {
		if pending, pErr := s.Store.ListWaits(p.userID, p.agentID, store.WaitStatusPending); pErr == nil {
			count := 0
			for _, w := range pending {
				if w.ChatID == p.chatID {
					count++
				}
			}
			if count >= 1 {
				return "wait_until: handed work may hold only one wait in this chat; finish in this turn (the principal can manage waits)", nil
			}
		}
	}
	var params struct {
		Kind         string `json:"kind"`
		AfterMinutes int    `json:"after_minutes"`
		URL          string `json:"url"`
		Contains     string `json:"contains"`
		TaskID       string `json:"task_id"`
		Note         string `json:"note"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid wait_until params: %w", err)
	}
	wp := waitParams{}
	switch strings.TrimSpace(params.Kind) {
	case store.WaitKindTimer:
		if params.AfterMinutes < 1 || params.AfterMinutes > 10080 {
			return "wait_until timer: after_minutes must be 1..10080", nil
		}
		wp.DueAt = time.Now().Add(time.Duration(params.AfterMinutes) * time.Minute).UTC().Format(time.RFC3339)
	case store.WaitKindURL:
		if strings.TrimSpace(params.URL) == "" || strings.TrimSpace(params.Contains) == "" {
			return "wait_until url: url and contains are required", nil
		}
		if _, err := validateFetchURL(params.URL); err != nil {
			return "wait_until url: blocked URL: " + err.Error(), nil
		}
		wp.URL = strings.TrimSpace(params.URL)
		wp.Contains = params.Contains
	case store.WaitKindTask:
		if strings.TrimSpace(params.TaskID) == "" {
			return "wait_until task: task_id is required", nil
		}
		wp.TaskID = strings.TrimSpace(params.TaskID)
	default:
		return "wait_until: kind must be timer, url or task", nil
	}
	raw, merr := json.Marshal(wp)
	if merr != nil {
		return "", fmt.Errorf("wait_until: %w", merr)
	}
	wait, err := s.Store.CreateWait(&store.Wait{
		AgentID: p.agentID,
		ChatID:  p.chatID,
		Kind:    strings.TrimSpace(params.Kind),
		Params:  string(raw),
		Note:    strings.TrimSpace(params.Note),
	}, p.userID)
	if err != nil {
		return "", fmt.Errorf("wait_until: %w", err)
	}
	return fmt.Sprintf("Waiting (%s, id %s). You will be woken in this chat when it holds; no AI runs meanwhile.", wait.Kind, wait.ID), nil
}

func (s *Server) execListWaitsTool(p *chatRunParams) (string, error) {
	if p.agentID == "" {
		return "list_waits: only available inside an agent chat", nil
	}
	waits, err := s.Store.ListWaits(p.userID, p.agentID, store.WaitStatusPending)
	if err != nil {
		return "", fmt.Errorf("list_waits: %w", err)
	}
	var b strings.Builder
	for _, w := range waits {
		if w.ChatID != p.chatID {
			continue
		}
		fmt.Fprintf(&b, "- %s (%s, id=%s) %s\n", w.Kind, w.CreatedAt, w.ID, firstLineOf(w.Params, 160))
	}
	out := strings.TrimSpace(b.String())
	if out == "" {
		return "No pending waits in this chat.", nil
	}
	return out, nil
}

func (s *Server) execCancelWaitTool(p *chatRunParams, input json.RawMessage) (string, error) {
	var params struct {
		WaitID string `json:"wait_id"`
	}
	if err := json.Unmarshal(input, &params); err != nil {
		return "", fmt.Errorf("invalid cancel_wait params: %w", err)
	}
	w, err := s.Store.GetWait(strings.TrimSpace(params.WaitID), p.userID)
	if err != nil || w == nil {
		return "cancel_wait: wait not found", nil
	}
	// Handed work cannot cancel its wait (OpenMausBot); the principal can.
	if !p.isDirectUserTurn() && !s.isPrincipalRun(p) {
		return "cancel_wait: handed work cannot cancel its wait; only the principal can", nil
	}
	if w.AgentID != p.agentID {
		if ag, aerr := s.Store.GetAgentForStream(p.agentID, p.userID); aerr != nil || ag == nil || !ag.IsPrincipal {
			return "cancel_wait: only the waiting agent (or the principal) can cancel it", nil
		}
	}
	if err := s.Store.SetWaitStatus(w.ID, p.userID, store.WaitStatusCancelled); err != nil {
		return "", fmt.Errorf("cancel_wait: %w", err)
	}
	return fmt.Sprintf("Cancelled wait %s (%s).", w.ID, w.Kind), nil
}

// evaluateWaits runs one scheduler pass over pending waits: satisfied
// waits are resolved and wake their agent in the wait's chat. URL waits
// block up to 10s each, so evaluation runs with bounded parallelism;
// resolution (status change, notice, wake) stays sequential in list
// order to preserve the existing at-most-once semantics.
func (s *Server) evaluateWaits() {
	waits, err := s.Store.ListPendingWaits()
	if err != nil {
		return
	}
	type waitResult struct {
		satisfied bool
		detail    string
	}
	results := make([]waitResult, len(waits))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for i := range waits {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			satisfied, detail := s.evalWait(&waits[i])
			results[i] = waitResult{satisfied: satisfied, detail: detail}
		}(i)
	}
	wg.Wait()
	for i, w := range waits {
		satisfied, detail := results[i].satisfied, results[i].detail
		if !satisfied {
			continue
		}
		if err := s.Store.SetWaitStatus(w.ID, w.OwnerID, store.WaitStatusDone); err != nil {
			// Skip the notice/wake: without the status change the next
			// pass would repeat them, duplicating notifications.
			slog.Warn("waits: failed to mark wait done", "wait", w.ID, "err", err)
			continue
		}
		// Visible notice line (OpenMausBot bot/text wait line), not a
		// fake user message. The follow-up instruction, when present,
		// wakes the agent ephemerally (no persisted user prompt).
		notice := fmt.Sprintf("⏰ Wait (%s) done: %s", w.Kind, detail)
		if _, perr := s.persistAssistantTextMessage(w.ChatID, notice); perr != nil {
			slog.Warn("waits: failed to persist notice", "wait", w.ID, "err", perr)
		}
		if _, nerr := s.Store.CreateNotification(&store.Notification{
			RecipientKind: store.NotificationToUser,
			AgentID:       w.AgentID,
			ChatID:        w.ChatID,
			Kind:          "wait",
			Text:          truncateRunes(notice, 2000),
		}, w.OwnerID); nerr != nil {
			slog.Warn("waits: failed to create notification", "wait", w.ID, "err", nerr)
		}
		if w.Note != "" {
			prompt := fmt.Sprintf("[Wait finished: %s] %s (%s)", w.Kind, w.Note, detail)
			s.wakeChatWithTaskPrompt(w.OwnerID, w.ChatID, w.AgentID, prompt)
		}
	}
}

func (s *Server) evalWait(w *store.Wait) (bool, string) {
	var wp waitParams
	if err := json.Unmarshal([]byte(w.Params), &wp); err != nil {
		return false, ""
	}
	switch w.Kind {
	case store.WaitKindTimer:
		due, err := time.Parse(time.RFC3339, wp.DueAt)
		if err != nil {
			return false, ""
		}
		if time.Now().Before(due) {
			return false, ""
		}
		return true, "the timer elapsed"
	case store.WaitKindURL:
		target, err := validateFetchURL(wp.URL)
		if err != nil {
			return false, ""
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return false, ""
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; KeryxBot/1.0; wait-check)")
		resp, err := fetchHTTPClient().Do(req)
		if err != nil {
			return false, ""
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return false, ""
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 256_000))
		if err != nil {
			return false, ""
		}
		if strings.Contains(string(body), wp.Contains) {
			return true, fmt.Sprintf("%s now contains %q", wp.URL, firstLineOf(wp.Contains, 60))
		}
		return false, ""
	case store.WaitKindTask:
		task, err := s.Store.GetTaskByIDOnly(wp.TaskID)
		if err != nil || task == nil || task.OwnerID != w.OwnerID {
			return false, ""
		}
		switch task.Status {
		case store.TaskStatusSucceeded, store.TaskStatusFailed, store.TaskStatusCancelled, store.TaskStatusInterrupted:
			return true, fmt.Sprintf("task %s finished (%s): %s", task.ID, task.Status, firstLineOf(task.Summary, 160))
		}
		return false, ""
	}
	return false, ""
}
