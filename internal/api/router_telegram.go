package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"keryx-server/internal/store"
)

// Telegram bot: the owner talks to the main bot from Telegram — plain
// messages run a conversational turn in the main agent's home thread,
// /tarea launches a durable task, /tareas lists recent task statuses,
// /stop cancels one. Task completions can notify back to Telegram.
// (Rakazo reaches the same shape via linked messaging identities; picoclaw
// via its channels gateway. Here it is a minimal long-polling client.)

const telegramAPIBase = "https://api.telegram.org/bot%s/"

type telegramConfigJSON struct {
	Enabled       bool    `json:"enabled"`
	Configured    bool    `json:"configured"`
	MainAgentID   string  `json:"mainAgentId"`
	AllowedIDs    []int64 `json:"allowedIds"`
	NotifyChatID  int64   `json:"notifyChatId"`
	NotifyTasks   bool    `json:"notifyTasks"`
	UseMarkdownV2 bool    `json:"useMarkdownV2"`
}

func telegramConfigView(cfg *store.TelegramConfig) telegramConfigJSON {
	view := telegramConfigJSON{}
	if cfg != nil {
		view.Configured = cfg.BotToken != ""
		view.Enabled = cfg.Enabled
		view.MainAgentID = cfg.MainAgentID
		view.AllowedIDs = cfg.AllowedIDs
		view.NotifyChatID = cfg.NotifyChatID
		view.NotifyTasks = cfg.NotifyTasks
		view.UseMarkdownV2 = cfg.UseMarkdownV2
	}
	if view.AllowedIDs == nil {
		view.AllowedIDs = []int64{}
	}
	return view
}

func (s *Server) handleGetTelegramConfig(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	cfg, err := s.Store.GetTelegramConfigForUser(userID)
	if err != nil {
		internalError(w, r, "Failed to load telegram config", err)
		return
	}
	jsonResponse(w, telegramConfigView(cfg), http.StatusOK)
}

func (s *Server) handleSetTelegramConfig(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	var req struct {
		Enabled       bool    `json:"enabled"`
		BotToken      string  `json:"botToken"`
		MainAgentID   string  `json:"mainAgentId"`
		AllowedIDs    []int64 `json:"allowedIds"`
		NotifyChatID  int64   `json:"notifyChatId"`
		NotifyTasks   bool    `json:"notifyTasks"`
		UseMarkdownV2 bool    `json:"useMarkdownV2"`
	}
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	existing, _ := s.Store.GetTelegramConfigForUser(userID)
	token := req.BotToken
	if strings.TrimSpace(token) != "" {
		if err := telegramValidateToken(token); err != nil {
			errorResponse(w, "Invalid bot token: "+err.Error(), http.StatusBadRequest)
			return
		}
	} else if existing != nil {
		token = existing.BotToken
	}
	if req.Enabled && token == "" {
		errorResponse(w, "A bot token is required to enable Telegram", http.StatusBadRequest)
		return
	}
	cfg := &store.TelegramConfig{
		Enabled: req.Enabled, BotToken: token, MainAgentID: req.MainAgentID,
		OwnerUserID: userID, AllowedIDs: req.AllowedIDs,
		NotifyChatID: req.NotifyChatID, NotifyTasks: req.NotifyTasks,
		UseMarkdownV2: req.UseMarkdownV2,
	}
	if err := s.Store.UpsertTelegramConfig(cfg); err != nil {
		internalError(w, r, "Failed to save telegram config", err)
		return
	}
	auditLog(r, "telegram_config.set", "", "enabled", req.Enabled, "main_agent", req.MainAgentID)
	// Restart this user's poller so changes apply without a server restart.
	s.restartTelegramBotForUser(userID)
	saved, _ := s.Store.GetTelegramConfigForUser(userID)
	jsonResponse(w, telegramConfigView(saved), http.StatusOK)
}

// sanitizeTelegramErr strips the request URL (which embeds the bot
// token) from transport errors before they reach logs or callers.
func sanitizeTelegramErr(err error) error {
	if err == nil {
		return nil
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("telegram request failed: %w", urlErr.Err)
	}
	return fmt.Errorf("telegram request failed")
}

func telegramValidateToken(token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(telegramAPIBase+"getMe", token), nil)
	if err != nil {
		return sanitizeTelegramErr(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return sanitizeTelegramErr(err)
	}
	defer resp.Body.Close()
	var out struct {
		OK bool `json:"ok"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&out); err != nil || !out.OK {
		return fmt.Errorf("Telegram rejected the token")
	}
	return nil
}

// telegramSendAPI posts one sendMessage call and reports the Telegram
// message id. The response body is inspected: a parse failure must be
// visible (logged, and by callers retried as plain text) instead of
// silently dropping the user's message.
func telegramSendAPI(token string, chatID int64, text, parseMode string) (int64, error) {
	if token == "" || chatID == 0 || strings.TrimSpace(text) == "" {
		return 0, fmt.Errorf("telegram send: empty target or text")
	}
	fields := map[string]any{"chat_id": chatID, "text": text}
	if parseMode != "" {
		fields["parse_mode"] = parseMode
	}
	payload, _ := json.Marshal(fields)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf(telegramAPIBase+"sendMessage", token), bytes.NewReader(payload))
	if err != nil {
		return 0, sanitizeTelegramErr(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, sanitizeTelegramErr(err)
	}
	defer resp.Body.Close()
	var out struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Result      struct {
			MessageID int64 `json:"message_id"`
		} `json:"result"`
	}
	if derr := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&out); derr != nil || !out.OK {
		desc := out.Description
		if desc == "" {
			desc = fmt.Sprintf("http %s", resp.Status)
		}
		return 0, fmt.Errorf("telegram sendMessage: %s", desc)
	}
	return out.Result.MessageID, nil
}

// telegramSend is the plain-text sender for bot system messages.
func telegramSend(token string, chatID int64, text string) {
	if _, err := telegramSendAPI(token, chatID, text, ""); err != nil {
		slog.Warn("telegram send failed", "err", err)
	}
}

// telegramSendFormatted converts model markdown for Telegram (HTML by
// default, MarkdownV2 when configured), splits it so every converted
// chunk fits the 4096 limit, and falls back to the plain source chunk
// when Telegram rejects the parse mode — the message always lands.
// Returns the delivered message ids (one per chunk).
func telegramSendFormatted(token string, chatID int64, markdown string, useMarkdownV2 bool) []int64 {
	var ids []int64
	for _, chunk := range splitForTelegram(markdown, useMarkdownV2, 4096) {
		converted := convertForTelegram(chunk, useMarkdownV2)
		id, err := telegramSendAPI(token, chatID, converted, telegramParseModeFor(useMarkdownV2))
		if err != nil {
			slog.Warn("telegram formatted send failed, falling back to plain text",
				"err", err, "parse_mode", telegramParseModeFor(useMarkdownV2))
			id, err = telegramSendAPI(token, chatID, chunk, "")
			if err != nil {
				slog.Warn("telegram plain fallback send failed", "err", err)
				continue
			}
		}
		ids = append(ids, id)
	}
	return ids
}

// telegramDeliveryAvailable reports whether a proactive Telegram
// delivery can be made for this owner right now (enabled, token, and
// a resolved destination chat).
func (s *Server) telegramDeliveryAvailable(ownerID string) bool {
	cfg, err := s.Store.GetTelegramConfigForUser(ownerID)
	return err == nil && cfg != nil && cfg.Enabled && cfg.BotToken != "" && telegramTargetChat(cfg) != 0
}

// telegramTargetChat resolves the chat a proactive Telegram delivery
// goes to: the configured notify chat, else the first allowed id.
func telegramTargetChat(cfg *store.TelegramConfig) int64 {
	if cfg.NotifyChatID != 0 {
		return cfg.NotifyChatID
	}
	if len(cfg.AllowedIDs) > 0 {
		return cfg.AllowedIDs[0]
	}
	return 0
}

// buildTelegramPromptSection tells agent runs that Telegram is linked
// for this account and how future deliveries are routed. There is
// deliberately no Telegram send tool: delivery is done by the system
// from the run's final answer, so intermediate narration never leaks
// and the destination is the owner's configured chat, never model-chosen.
func buildTelegramPromptSection(cfg *store.TelegramConfig) string {
	if cfg == nil || !cfg.Enabled || cfg.BotToken == "" {
		return ""
	}
	return "\n\n### Telegram linked\n" +
		"The owner has Telegram linked to this account. Messages that arrive from Telegram are answered there automatically. " +
		"For delayed or scheduled deliveries, set deliver_to=telegram on check_back or trigger ONLY when the user or the instruction explicitly asks for delivery via Telegram; in every other case the result lands in this chat and the owner's Inbox. " +
		"There is no Telegram send tool: the system delivers your final answer itself.\n"
}

// notifyTelegramTaskDone posts a completion notice through the task
// owner's Telegram plugin when configured. The summary is the run's
// final answer text (already extracted by the caller), sent formatted.
// Returns true when a message was delivered.
func (s *Server) notifyTelegramTaskDone(task *store.AgentTask, status, summary string) bool {
	cfg, err := s.Store.GetTelegramConfigForUser(task.OwnerID)
	if err != nil || cfg == nil || !cfg.Enabled || !cfg.NotifyTasks || cfg.BotToken == "" {
		return false
	}
	chatID := telegramTargetChat(cfg)
	if chatID == 0 {
		return false
	}
	emoji := "✅"
	if status != store.TaskStatusSucceeded {
		emoji = "⚠️"
	}
	text := fmt.Sprintf("%s Task %s finished (%s)\n%s", emoji, task.ID, status, truncateRunes(summary, 1500))
	ids := telegramSendFormatted(cfg.BotToken, chatID, text, cfg.UseMarkdownV2)
	return len(ids) > 0
}

// deliverTelegramFinal sends a run's final answer text to the owner's
// Telegram destination (no task header), returning the message ids.
// ok is false when Telegram is not configured for the owner.
func (s *Server) deliverTelegramFinal(ownerID, text string) (ids []int64, ok bool) {
	cfg, err := s.Store.GetTelegramConfigForUser(ownerID)
	if err != nil || cfg == nil || !cfg.Enabled || cfg.BotToken == "" {
		return nil, false
	}
	chatID := telegramTargetChat(cfg)
	if chatID == 0 {
		return nil, false
	}
	ids = telegramSendFormatted(cfg.BotToken, chatID, text, cfg.UseMarkdownV2)
	return ids, len(ids) > 0
}

// ---- Poller ----

func (s *Server) restartTelegramBotForUser(ownerID string) {
	s.telegramMu.Lock()
	if s.telegramCancels != nil {
		if cancel, ok := s.telegramCancels[ownerID]; ok {
			cancel()
			delete(s.telegramCancels, ownerID)
		}
	}
	s.telegramMu.Unlock()
	cfg, err := s.Store.GetTelegramConfigForUser(ownerID)
	if err != nil || cfg == nil {
		return
	}
	s.startTelegramForConfig(*cfg)
}

// StartTelegramBots launches one long-polling loop per enabled user plugin.
func (s *Server) StartTelegramBots() {
	cfgs, err := s.Store.ListEnabledTelegramConfigs()
	if err != nil {
		slog.Warn("telegram: failed to list configs", "err", err)
		return
	}
	for _, cfg := range cfgs {
		s.startTelegramForConfig(cfg)
	}
}

func (s *Server) startTelegramForConfig(cfg store.TelegramConfig) {
	if !cfg.Enabled || cfg.BotToken == "" || cfg.OwnerUserID == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.telegramMu.Lock()
	if s.telegramCancels == nil {
		s.telegramCancels = make(map[string]context.CancelFunc)
	}
	if prev, ok := s.telegramCancels[cfg.OwnerUserID]; ok {
		prev()
	}
	s.telegramCancels[cfg.OwnerUserID] = cancel
	s.telegramMu.Unlock()
	go s.telegramPollLoop(ctx, cfg)
	slog.Info("telegram bot polling started", "owner", cfg.OwnerUserID, "main_agent", cfg.MainAgentID)
}

type telegramUpdate struct {
	UpdateID int64 `json:"update_id"`
	Message  *struct {
		Text string `json:"text"`
		Chat struct {
			ID int64 `json:"id"`
		} `json:"chat"`
		From struct {
			ID        int64  `json:"id"`
			FirstName string `json:"first_name"`
		} `json:"from"`
	} `json:"message"`
}

func (s *Server) telegramPollLoop(ctx context.Context, cfg store.TelegramConfig) {
	offset := int64(0)
	client := &http.Client{Timeout: 40 * time.Second}
	for {
		select {
		case <-ctx.Done():
			return
		default:
		}
		url := fmt.Sprintf(telegramAPIBase+"getUpdates?timeout=25&offset=%d", cfg.BotToken, offset)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			slog.Error("telegram poll: failed to build getUpdates request; stopping poll loop", "err", sanitizeTelegramErr(err))
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("telegram getUpdates failed", "err", sanitizeTelegramErr(err))
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		var out struct {
			OK     bool             `json:"ok"`
			Result []telegramUpdate `json:"result"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out)
		respStatus := resp.Status
		resp.Body.Close()
		if decodeErr != nil || !out.OK {
			slog.Warn("telegram getUpdates returned non-OK or undecodable response", "status", respStatus, "err", decodeErr)
			select {
			case <-ctx.Done():
				return
			case <-time.After(3 * time.Second):
			}
			continue
		}
		for _, upd := range out.Result {
			if upd.UpdateID >= offset {
				offset = upd.UpdateID + 1
			}
			if upd.Message == nil || strings.TrimSpace(upd.Message.Text) == "" {
				continue
			}
			func() {
				defer func() {
					if rec := recover(); rec != nil {
						slog.Error("telegram update panicked", "panic", rec)
					}
				}()
				s.handleTelegramMessage(cfg, upd)
			}()
		}
	}
}

func (s *Server) handleTelegramMessage(cfg store.TelegramConfig, upd telegramUpdate) {
	msg := upd.Message
	fromID := msg.From.ID
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)
	token := cfg.BotToken

	if strings.HasPrefix(text, "/id") {
		telegramSend(token, chatID, fmt.Sprintf("Your Telegram user id is %d. Add it to the allowed ids in Plugins → Telegram.", fromID))
		return
	}
	if !slices.Contains(cfg.AllowedIDs, fromID) {
		telegramSend(token, chatID, fmt.Sprintf("This Keryx instance has not authorized your Telegram id (%d) yet.", fromID))
		return
	}
	ownerID := cfg.OwnerUserID
	if ownerID == "" {
		telegramSend(token, chatID, "Telegram is not fully configured (no owner). Save the config again in Plugins → Telegram.")
		return
	}

	switch {
	case strings.HasPrefix(text, "/start") || strings.HasPrefix(text, "/help"):
		telegramSend(token, chatID, "Keryx main bot.\n- Send any message to talk to the configured main agent.\n- /tarea <prompt> — launch a durable background task\n- /tareas — recent tasks and their status\n- /stop <task-id> — cancel a task\n- /id — your Telegram user id")
		return
	case strings.HasPrefix(text, "/tareas"):
		tasks, err := s.Store.ListTasks(ownerID, "")
		if err != nil {
			slog.Warn("telegram: failed to list tasks", "err", err, "owner", ownerID)
		}
		if len(tasks) == 0 {
			telegramSend(token, chatID, "No tasks yet.")
			return
		}
		var b strings.Builder
		for _, task := range tasks[:min(5, len(tasks))] {
			fmt.Fprintf(&b, "• [%s] %s (%s)\n", task.Status, truncateRunes(task.Title, 60), task.ID)
		}
		telegramSend(token, chatID, strings.TrimSpace(b.String()))
		return
	case strings.HasPrefix(text, "/tarea"):
		prompt := strings.TrimSpace(strings.TrimPrefix(text, "/tarea"))
		if prompt == "" {
			telegramSend(token, chatID, "Usage: /tarea <what the agent should do>")
			return
		}
		task, err := s.launchTelegramTask(cfg, ownerID, prompt)
		if err != nil {
			telegramSend(token, chatID, "Failed to launch task: "+err.Error())
			return
		}
		telegramSend(token, chatID, fmt.Sprintf("Task %s queued. I will notify you here when it finishes.", task.ID))
		return
	case strings.HasPrefix(text, "/stop"):
		id := strings.TrimSpace(strings.TrimPrefix(text, "/stop"))
		tasks, err := s.Store.ListTasks(ownerID, "")
		if err != nil {
			slog.Warn("telegram: failed to list tasks", "err", err, "owner", ownerID)
		}
		for _, task := range tasks {
			if strings.HasPrefix(task.ID, id) && id != "" {
				s.cancelTask(context.Background(), task)
				telegramSend(token, chatID, "Stop requested for task "+task.ID)
				return
			}
		}
		telegramSend(token, chatID, "Task not found: "+id)
		return
	}

	// Plain message: conversational turn with the main agent in its home thread.
	reply := s.telegramConversationalTurn(cfg, ownerID, text)
	if reply == "" {
		reply = "(empty response)"
	}
	telegramSendFormatted(token, chatID, reply, cfg.UseMarkdownV2)
}

// cancelTask requests cancellation of a running/queued task (best effort).
func (s *Server) cancelTask(_ context.Context, task store.AgentTask) {
	s.taskMu.Lock()
	cancel, ok := s.taskCancels[task.ID]
	s.taskMu.Unlock()
	if ok {
		cancel()
		return
	}
	if task.Status == store.TaskStatusQueued {
		if err := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusCancelled, nil); err != nil {
			slog.Error("task cancel: failed to mark task cancelled", "task", task.ID, "err", err)
		}
	}
}

func (s *Server) telegramMainAgent(cfg store.TelegramConfig, ownerID string) (*store.Agent, string, error) {
	if cfg.MainAgentID == "" {
		return nil, "", fmt.Errorf("no main agent configured (Plugins → Telegram)")
	}
	ag, err := s.Store.GetAgentForStream(cfg.MainAgentID, ownerID)
	if err != nil {
		return nil, "", fmt.Errorf("main agent unavailable")
	}
	return ag, ag.ID, nil
}

// telegramHomeChat returns (creating if needed) the main agent's home chat.
func (s *Server) telegramHomeChat(ownerID string, ag *store.Agent) (*store.ChatRecord, error) {
	if existing, err := s.Store.FindAgentHomeChat(ownerID, ag.ID); err == nil && existing != nil {
		return existing, nil
	}
	return s.Store.SaveChat(&store.ChatRecord{
		AgentID: ag.ID,
		Kind:    store.ChatKindHome,
	}, ownerID)
}

func (s *Server) launchTelegramTask(cfg store.TelegramConfig, ownerID, prompt string) (*store.AgentTask, error) {
	ag, _, err := s.telegramMainAgent(cfg, ownerID)
	if err != nil {
		return nil, err
	}
	if s.dailyQuotaExceeded(ownerID) {
		return nil, fmt.Errorf("daily token quota exceeded")
	}
	title := ag.Name + " ⚡ " + firstLineOf(prompt, 60)
	saved, err := s.Store.SaveChat(&store.ChatRecord{
		Title:   title,
		AgentID: ag.ID,
		Kind:    store.ChatKindTask,
	}, ownerID)
	if err != nil {
		return nil, err
	}
	if _, err := s.persistTaskUserMessage(saved.ID, prompt); err != nil {
		return nil, err
	}
	task, err := s.Store.CreateTask(&store.AgentTask{
		AgentID:       ag.ID,
		ChatID:        saved.ID,
		Kind:          store.TaskKindManual,
		Title:         title,
		TaskPrompt:    prompt,
		OriginChannel: "telegram",
		Delivery:      "telegram",
	}, ownerID)
	if err != nil {
		return nil, err
	}
	s.linkChatTask(saved.ID, ownerID, task.ID)
	s.enqueueTask(task.ID)
	return task, nil
}

func (s *Server) telegramConversationalTurn(cfg store.TelegramConfig, ownerID, text string) string {
	ag, _, err := s.telegramMainAgent(cfg, ownerID)
	if err != nil {
		return "⚠️ " + err.Error()
	}
	chat, err := s.telegramHomeChat(ownerID, ag)
	if err != nil {
		return "⚠️ Failed to open the main agent conversation."
	}
	userMsgID, err := s.persistTaskUserMessage(chat.ID, text)
	if err != nil {
		return "⚠️ Failed to save your message."
	}
	messages, _ := s.chatHistoryMessages(chat.ID)
	result, assistantID, runErr := s.executeWorkRun(context.Background(), workRun{
		ownerID:       ownerID,
		ag:            ag,
		chat:          chat,
		messages:      messages,
		userMessageID: userMsgID,
		interactive:   false,
		originChannel: "telegram",
		turnKind:      "user",
	})
	// Only the final answer segment goes to Telegram: intermediate
	// narration before tool calls stays in the web chain of thought.
	finalText := s.finalTextForMessage(chat.ID, assistantID, result.Text)
	if runErr != nil && finalText == "" {
		return "⚠️ " + runErr.Error()
	}
	return finalText
}
