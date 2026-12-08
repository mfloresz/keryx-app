package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"keryx-server/internal/ai"
	"keryx-server/internal/store"
)

// Agent tasks: durable work units (OpenMausBot threads / background runs).
// A task owns one chat (its session), runs in a bounded worker pool, can be
// cancelled by id, retried, and is reconciled on boot (queued re-enqueued,
// running marked interrupted). Manual tasks are interactive (approval
// cards land in the task chat); scheduled tasks are unattended.

// taskSemChan returns the shared execution semaphore (max 2 concurrent).
func (s *Server) taskSemChan() chan struct{} {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	if s.taskSem == nil {
		s.taskSem = make(chan struct{}, 2)
	}
	return s.taskSem
}

func (s *Server) registerTaskCancel(id string, cancel context.CancelFunc) {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	if s.taskCancels == nil {
		s.taskCancels = make(map[string]context.CancelFunc)
	}
	s.taskCancels[id] = cancel
}

func (s *Server) unregisterTaskCancel(id string) {
	s.taskMu.Lock()
	defer s.taskMu.Unlock()
	delete(s.taskCancels, id)
}

// enqueueTask schedules a task execution in the background worker pool.
func (s *Server) enqueueTask(taskID string) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("task run panicked", "task", taskID, "panic", r)
				// A panic must not leave the task in queued/running forever:
				// mark it failed unless it already reached a terminal state
				// (the panic may have happened after the final status write).
				if task, gErr := s.Store.GetTaskByIDOnly(taskID); gErr != nil {
					slog.Error("task run panicked: failed to load task to mark failed", "task", taskID, "error", gErr)
				} else if task.Status == store.TaskStatusQueued || task.Status == store.TaskStatusRunning {
					if uErr := s.Store.UpdateTaskStatus(taskID, store.TaskStatusFailed, func(t *store.AgentTask) {
						t.Summary = truncateRunes("task run panicked", 2000)
						t.LastError = truncateRunes("task run panicked", 1000)
					}); uErr != nil {
						slog.Error("task run panicked: failed to mark task failed", "task", taskID, "error", uErr)
					}
				}
			}
		}()
		sem := s.taskSemChan()
		sem <- struct{}{}
		defer func() { <-sem }()
		task, err := s.Store.GetTaskByIDOnly(taskID)
		if err != nil {
			slog.Error("task run: failed to load task", "task", taskID, "error", err)
			return
		}
		if task.Status == store.TaskStatusCancelled {
			return
		}
		s.runTaskExecution(*task, nil, time.Time{}, nil)
	}()
}

// RecoverTasks reconciles durable tasks after a restart: running tasks are
// marked interrupted; queued tasks are re-enqueued. Called from main next
// to StartScheduler.
func (s *Server) RecoverTasks() {
	queued, err := s.Store.RecoverTasksOnBoot()
	if err != nil {
		slog.Error("task recovery failed", "error", err)
		return
	}
	for _, t := range queued {
		s.enqueueTask(t.ID)
	}
	if len(queued) > 0 {
		slog.Info("tasks re-enqueued after restart", "count", len(queued))
	}
}

// runTaskExecution executes one task end to end and records its lifecycle.
// auto/nextRun are set for scheduled tasks (automation bookkeeping);
// manual tasks pass auto=nil. outcomeRecorded guards the automation
// outcome against double-recording; nil disables the guard.
func (s *Server) runTaskExecution(task store.AgentTask, auto *store.Automation, nextRun time.Time, outcomeRecorded *atomic.Bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.registerTaskCancel(task.ID, cancel)
	defer s.unregisterTaskCancel(task.ID)

	fail := func(summary string, tokens int64) {
		if err := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusFailed, func(t *store.AgentTask) {
			t.Tokens = tokens
			t.Summary = truncateRunes(summary, 2000)
			t.LastError = truncateRunes(summary, 1000)
		}); err != nil {
			slog.Error("task: failed to mark task failed", "task", task.ID, "error", err)
		}
		if auto != nil {
			s.recordAutomationOutcomeOnce(outcomeRecorded, *auto, false, truncateRunes(summary, 500), "", int(tokens), nextRun)
		}
	}

	ag, err := s.Store.GetAgentForStream(task.AgentID, task.OwnerID)
	if err != nil {
		fail("agent unavailable", 0)
		return
	}
	if s.dailyQuotaExceeded(task.OwnerID) {
		fail("daily token quota exceeded", 0)
		return
	}
	chat, err := s.Store.GetChat(task.ChatID, task.OwnerID)
	if err != nil {
		fail("task chat unavailable", 0)
		return
	}

	if err := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusRunning, nil); err != nil {
		slog.Error("task: failed to mark task running", "task", task.ID, "error", err)
	}
	messages, lastUserID := s.chatHistoryMessages(task.ChatID)
	if len(messages) == 0 {
		messages = []ai.ChatMessage{{Role: "user", Content: task.TaskPrompt}}
	}
	result, assistantID, runErr := s.executeWorkRun(ctx, workRun{
		ownerID:       task.OwnerID,
		ag:            ag,
		chat:          chat,
		messages:      messages,
		userMessageID: lastUserID,
		allowWrite:    task.AllowWriteTools,
		outputSchema:  task.OutputSchema,
		interactive: task.Kind == store.TaskKindManual || task.Kind == store.TaskKindDelegated ||
			task.Kind == store.TaskKindFollowup,
		depth: task.Depth,
	})

	summary := result.Text
	if runErr != nil && summary == "" {
		summary = runErr.Error()
	}
	status := store.TaskStatusSucceeded
	if ctx.Err() != nil {
		status = store.TaskStatusCancelled
	} else if runErr != nil {
		status = store.TaskStatusFailed
	}
	tokens := int64(result.Usage.InputTokens + result.Usage.OutputTokens)
	if err := s.Store.UpdateTaskStatus(task.ID, status, func(t *store.AgentTask) {
		t.Tokens = tokens
		t.Summary = truncateRunes(summary, 2000)
		if runErr != nil {
			t.LastError = truncateRunes(runErr.Error(), 1000)
		} else {
			t.LastError = ""
		}
	}); err != nil {
		slog.Error("task: failed to persist final task status", "task", task.ID, "status", status, "error", err)
	}

	// Delegated results land back in the parent conversation and wake the
	// parent agent to integrate them (see wakeParentAfterDelegated).
	parentWoken := false
	if task.ParentChatID != "" {
		body := truncateRunes(strings.TrimSpace(result.Text), 4000)
		if body == "" && runErr != nil {
			body = runErr.Error()
		}
		parentWoken = s.wakeParentAfterDelegated(task, ag.Name, status, body)
	}

	if auto != nil {
		s.recordAutomationOutcomeOnce(outcomeRecorded, *auto, runErr == nil && ctx.Err() == nil, truncateRunes(summary, 500), assistantID, result.Usage.OutputTokens, nextRun)
		ws := store.AutomationRunStatusSuccess
		if runErr != nil || ctx.Err() != nil {
			ws = store.AutomationRunStatusError
		}
		s.postAutomationWebhook(*auto, ws, truncateRunes(summary, 500), task.ChatID)
	} else if task.WebhookOutURL != "" {
		ws := store.AutomationRunStatusSuccess
		if runErr != nil || ctx.Err() != nil {
			ws = store.AutomationRunStatusError
		}
		s.postWebhookOut(task.ID, task.AgentID, task.WebhookOutURL, ws, truncateRunes(summary, 500), task.ChatID)
	}
	// When the parent was woken, its own final answer (steered live run) or
	// the follow-up task's notification carries the integrated result; a
	// separate raw "child done" ping would only duplicate it.
	if !parentWoken {
		s.notifyTelegramTaskDone(&task, status, summary)
	}
	slog.Info("task finished", "task", task.ID, "status", status, "chat", task.ChatID)
}

// ---- HTTP handlers ----

type taskRequest struct {
	TaskPrompt      string `json:"taskPrompt"`
	ProjectID       string `json:"projectId"`
	AllowWriteTools bool   `json:"allowWriteTools"`
	OutputSchema    string `json:"outputSchema"`
	WebhookOutURL   string `json:"webhookOutUrl"`
}

// handleCreateTask starts a manual durable task for an agent: it creates
// the task's own chat, persists the task prompt as the first message, and
// enqueues the execution.
func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	agentID := r.PathValue("id")
	ag, err := s.Store.GetAgentForStream(agentID, userID)
	if err != nil {
		errorResponse(w, "Agent not found or not visible", http.StatusBadRequest)
		return
	}
	var req taskRequest
	if err := readJSONBody(r, &req); err != nil {
		errorResponse(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	req.TaskPrompt = strings.TrimSpace(req.TaskPrompt)
	if req.TaskPrompt == "" || len(req.TaskPrompt) > 20000 {
		errorResponse(w, "Invalid task (taskPrompt required, max 20000)", http.StatusBadRequest)
		return
	}
	if req.ProjectID != "" {
		if _, pErr := s.Store.GetProjectForOwner(req.ProjectID, userID); pErr != nil {
			errorResponse(w, "Project not found", http.StatusBadRequest)
			return
		}
	}
	if s.dailyQuotaExceeded(userID) {
		errorResponse(w, "Daily token quota exceeded", http.StatusTooManyRequests)
		return
	}

	title := ag.Name + " ⚡ " + firstLineOf(req.TaskPrompt, 60)
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:     title,
		AgentID:   ag.ID,
		ProjectID: req.ProjectID,
		Kind:      store.ChatKindTask,
	}, userID)
	if cErr != nil {
		internalError(w, r, "Failed to create task chat", cErr)
		return
	}
	if _, pErr := s.persistTaskUserMessage(saved.ID, req.TaskPrompt); pErr != nil {
		internalError(w, r, "Failed to persist task prompt", pErr)
		return
	}
	task, tErr := s.Store.CreateTask(&store.AgentTask{
		AgentID:         ag.ID,
		ChatID:          saved.ID,
		Kind:            store.TaskKindManual,
		Title:           title,
		TaskPrompt:      req.TaskPrompt,
		AllowWriteTools: req.AllowWriteTools,
		OutputSchema:    req.OutputSchema,
		WebhookOutURL:   req.WebhookOutURL,
		ProjectID:       req.ProjectID,
	}, userID)
	if tErr != nil {
		errorResponse(w, "Invalid task data", http.StatusBadRequest)
		return
	}
	s.linkChatTask(saved.ID, userID, task.ID)
	s.enqueueTask(task.ID)
	auditLog(r, "agent_task.create", task.ID, "agent", ag.ID, "chat", saved.ID)
	jsonResponse(w, task, http.StatusCreated)
}

func (s *Server) handleListAgentTasks(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	tasks, err := s.Store.ListTasks(userID, r.PathValue("id"))
	if err != nil {
		internalError(w, r, "Failed to list tasks", err)
		return
	}
	if tasks == nil {
		tasks = []store.AgentTask{}
	}
	jsonResponse(w, tasks, http.StatusOK)
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	task, err := s.Store.GetTask(r.PathValue("id"), userID)
	if err != nil {
		errorResponse(w, "Task not found", http.StatusNotFound)
		return
	}
	jsonResponse(w, task, http.StatusOK)
}

// handleCancelTask cancels a queued or running task by id.
func (s *Server) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	task, err := s.Store.GetTask(r.PathValue("id"), userID)
	if err != nil {
		errorResponse(w, "Task not found", http.StatusNotFound)
		return
	}
	s.taskMu.Lock()
	cancel, ok := s.taskCancels[task.ID]
	s.taskMu.Unlock()
	if ok {
		cancel()
	} else if task.Status == store.TaskStatusQueued {
		if err := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusCancelled, nil); err != nil {
			slog.Error("task cancel: failed to mark task cancelled", "task", task.ID, "error", err)
		}
	} else {
		errorResponse(w, "Task is not cancellable in its current state", http.StatusConflict)
		return
	}
	updated, _ := s.Store.GetTask(task.ID, userID)
	if updated != nil {
		task = updated
	}
	jsonResponse(w, task, http.StatusOK)
}

// handleRetryTask re-enqueues a failed/interrupted/cancelled task in its
// own chat (conversation history carries over).
func (s *Server) handleRetryTask(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	task, err := s.Store.GetTask(r.PathValue("id"), userID)
	if err != nil {
		errorResponse(w, "Task not found", http.StatusNotFound)
		return
	}
	switch task.Status {
	case store.TaskStatusFailed, store.TaskStatusInterrupted, store.TaskStatusCancelled:
	default:
		errorResponse(w, "Only failed, interrupted or cancelled tasks can be retried", http.StatusConflict)
		return
	}
	if _, pErr := s.persistTaskUserMessage(task.ChatID, "Retry: continue the previous task from where it left off."); pErr != nil {
		internalError(w, r, "Failed to persist retry prompt", pErr)
		return
	}
	if uErr := s.Store.UpdateTaskStatus(task.ID, store.TaskStatusQueued, func(t *store.AgentTask) {
		t.LastError = ""
	}); uErr != nil {
		internalError(w, r, "Failed to requeue task", uErr)
		return
	}
	s.enqueueTask(task.ID)
	updated, _ := s.Store.GetTask(task.ID, userID)
	jsonResponse(w, updated, http.StatusOK)
}

// handleAgentHomeChat returns (creating on first use) the agent's main
// thread: its permanent conversation, like a contact in a messaging app.
func (s *Server) handleAgentHomeChat(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	ag, err := s.Store.GetAgentForStream(r.PathValue("id"), userID)
	if err != nil {
		errorResponse(w, "Agent not found or not visible", http.StatusNotFound)
		return
	}
	if existing, fErr := s.Store.FindAgentHomeChat(userID, ag.ID); fErr == nil && existing != nil {
		jsonResponse(w, map[string]any{"chatId": existing.ID, "created": false}, http.StatusOK)
		return
	}
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:   ag.Name,
		AgentID: ag.ID,
		Kind:    store.ChatKindHome,
	}, userID)
	if cErr != nil {
		internalError(w, r, "Failed to create agent conversation", cErr)
		return
	}
	auditLog(r, "agent.home_chat.create", ag.ID, "chat", saved.ID)
	jsonResponse(w, map[string]any{"chatId": saved.ID, "created": true}, http.StatusCreated)
}

// handleListAllTasks returns the owner's most recent tasks across agents
// (sidebar roster status + agents page badges).
func (s *Server) handleListAllTasks(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	tasks, err := s.Store.ListTasks(userID, "")
	if err != nil {
		internalError(w, r, "Failed to list tasks", err)
		return
	}
	if tasks == nil {
		tasks = []store.AgentTask{}
	}
	jsonResponse(w, tasks, http.StatusOK)
}

// handleListPlugins lists enabled MCP servers and their discovered tools
// for the capabilities gallery (no secrets, no URLs beyond the server name).
func (s *Server) handleListPlugins(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	defs, refs := s.mcpToolSet(r.Context(), userID, true, nil)
	type pluginTool struct {
		Name        string `json:"name"`
		RemoteName  string `json:"remoteName"`
		Description string `json:"description"`
		Destructive bool   `json:"destructive"`
	}
	type pluginServer struct {
		Name  string       `json:"name"`
		Tools []pluginTool `json:"tools"`
	}
	byServer := map[string]*pluginServer{}
	order := []string{}
	for _, def := range defs {
		ref, ok := refs[def.Name]
		if !ok {
			continue
		}
		ps, seen := byServer[ref.serverName]
		if !seen {
			ps = &pluginServer{Name: ref.serverName, Tools: []pluginTool{}}
			byServer[ref.serverName] = ps
			order = append(order, ref.serverName)
		}
		desc := strings.TrimPrefix(def.Description, "[MCP "+ref.serverName+"] ")
		ps.Tools = append(ps.Tools, pluginTool{
			Name:        def.Name,
			RemoteName:  ref.remoteName,
			Description: desc,
			Destructive: ref.destructive,
		})
	}
	out := make([]pluginServer, 0, len(order))
	for _, name := range order {
		out = append(out, *byServer[name])
	}
	jsonResponse(w, out, http.StatusOK)
}

// handleCreateAgentThread starts a new bot conversation thread: a fresh
// chat bound to the agent (kind=thread), living in the agent panel's
// conversation list rather than the generic recent-chats list.
func (s *Server) handleCreateAgentThread(w http.ResponseWriter, r *http.Request) {
	userID, _ := userIDFromContext(r)
	ag, err := s.Store.GetAgentForStream(r.PathValue("id"), userID)
	if err != nil {
		errorResponse(w, "Agent not found or not visible", http.StatusNotFound)
		return
	}
	saved, cErr := s.Store.SaveChat(&store.ChatRecord{
		Title:   "",
		AgentID: ag.ID,
		Kind:    store.ChatKindThread,
	}, userID)
	if cErr != nil {
		internalError(w, r, "Failed to create thread", cErr)
		return
	}
	auditLog(r, "agent.thread.create", ag.ID, "chat", saved.ID)
	jsonResponse(w, map[string]any{"chatId": saved.ID}, http.StatusCreated)
}
