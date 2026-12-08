package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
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
	Enabled      bool    `json:"enabled"`
	Configured   bool    `json:"configured"`
	MainAgentID  string  `json:"mainAgentId"`
	AllowedIDs   []int64 `json:"allowedIds"`
	NotifyChatID int64   `json:"notifyChatId"`
	NotifyTasks  bool    `json:"notifyTasks"`
}

func telegramConfigView(cfg *store.TelegramConfig) telegramConfigJSON {
	view := telegramConfigJSON{Configured: cfg.BotToken != ""}
	if cfg != nil {
		view.Enabled = cfg.Enabled
		view.MainAgentID = cfg.MainAgentID
		view.AllowedIDs = cfg.AllowedIDs
		view.NotifyChatID = cfg.NotifyChatID
		view.NotifyTasks = cfg.NotifyTasks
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
		Enabled      bool    `json:"enabled"`
		BotToken     string  `json:"botToken"`
		MainAgentID  string  `json:"mainAgentId"`
		AllowedIDs   []int64 `json:"allowedIds"`
		NotifyChatID int64   `json:"notifyChatId"`
		NotifyTasks  bool    `json:"notifyTasks"`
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
	}
	if err := s.Store.UpsertTelegramConfig(cfg); err != nil {
		internalError(w, r, "Failed to save telegram config", err)
		return
	}
	auditLog(r, "telegram_config.set", "", "enabled", req.Enabled, "mainAgent", req.MainAgentID)
	// Restart this user's poller so changes apply without a server restart.
	s.restartTelegramBotForUser(userID)
	saved, _ := s.Store.GetTelegramConfigForUser(userID)
	jsonResponse(w, telegramConfigView(saved), http.StatusOK)
}

func telegramValidateToken(token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf(telegramAPIBase+"getMe", token), nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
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

func telegramSend(token string, chatID int64, text string) {
	if token == "" || chatID == 0 || strings.TrimSpace(text) == "" {
		return
	}
	payload, _ := json.Marshal(map[string]any{"chat_id": chatID, "text": text})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf(telegramAPIBase+"sendMessage", token), bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		slog.Warn("telegram send failed", "error", err)
		return
	}
	resp.Body.Close()
}

// notifyTelegramTaskDone posts a completion notice through the task
// owner's Telegram plugin when configured.
func (s *Server) notifyTelegramTaskDone(task *store.AgentTask, status, summary string) {
	cfg, err := s.Store.GetTelegramConfigForUser(task.OwnerID)
	if err != nil || cfg == nil || !cfg.Enabled || !cfg.NotifyTasks || cfg.BotToken == "" {
		return
	}
	chatID := cfg.NotifyChatID
	if chatID == 0 && len(cfg.AllowedIDs) > 0 {
		chatID = cfg.AllowedIDs[0]
	}
	if chatID == 0 {
		return
	}
	emoji := "✅"
	if status != store.TaskStatusSucceeded {
		emoji = "⚠️"
	}
	text := fmt.Sprintf("%s Task %s finished (%s)\n%s", emoji, task.ID, status, truncateRunes(summary, 1500))
	telegramSend(cfg.BotToken, chatID, text)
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
		slog.Warn("telegram: failed to list configs", "error", err)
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
	slog.Info("telegram bot polling started", "owner", cfg.OwnerUserID, "mainAgent", cfg.MainAgentID)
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
			slog.Error("telegram poll: failed to build getUpdates request; stopping poll loop", "error", err)
			return
		}
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			slog.Warn("telegram getUpdates failed", "error", err)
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
			slog.Warn("telegram getUpdates returned non-OK or undecodable response", "status", respStatus, "error", decodeErr)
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
			slog.Warn("telegram: failed to list tasks", "error", err, "owner", ownerID)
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
			slog.Warn("telegram: failed to list tasks", "error", err, "owner", ownerID)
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
	telegramSend(token, chatID, truncateRunes(reply, 3800))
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
			slog.Error("task cancel: failed to mark task cancelled", "task", task.ID, "error", err)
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
		Title:   ag.Name,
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
		AgentID:    ag.ID,
		ChatID:     saved.ID,
		Kind:       store.TaskKindManual,
		Title:      title,
		TaskPrompt: prompt,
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
	result, _, runErr := s.executeWorkRun(context.Background(), workRun{
		ownerID:       ownerID,
		ag:            ag,
		chat:          chat,
		messages:      messages,
		userMessageID: userMsgID,
		interactive:   false,
	})
	if runErr != nil && strings.TrimSpace(result.Text) == "" {
		return "⚠️ " + runErr.Error()
	}
	return strings.TrimSpace(result.Text)
}
