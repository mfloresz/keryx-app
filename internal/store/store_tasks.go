package store

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Agent tasks: durable units of work for an agent (the equivalent of
// OpenMausBot threads / pi-durable tasks / background runs). Each task owns
// exactly one chat (its session), has its own lifecycle, and survives
// restarts: queued tasks are re-enqueued on boot, running ones are marked
// interrupted for a manual retry.

// Task statuses.
const (
	TaskStatusQueued      = "queued"
	TaskStatusRunning     = "running"
	TaskStatusSucceeded   = "succeeded"
	TaskStatusFailed      = "failed"
	TaskStatusCancelled   = "cancelled"
	TaskStatusInterrupted = "interrupted"
)

// Task kinds.
const (
	TaskKindManual    = "manual"
	TaskKindScheduled = "scheduled"
	TaskKindDelegated = "delegated"
	// TaskKindFollowup is a system-created integration run in a parent chat:
	// enqueued when a delegated task settles while the parent is idle, so the
	// parent agent wakes up and integrates the result on its own.
	TaskKindFollowup = "followup"
	// TaskKindCheckback is a delayed run in the SAME chat, created by the
	// check_back tool: executes the note in that conversation at RunAt.
	TaskKindCheckback = "checkback"
)

// AgentTask is a durable unit of agent work with its own chat and lifecycle.
type AgentTask struct {
	ID              string `json:"id"`
	OwnerID         string `json:"ownerId,omitempty"`
	AgentID         string `json:"agentId"`
	ChatID          string `json:"chatId,omitempty"`
	AutomationID    string `json:"automationId,omitempty"`
	Kind            string `json:"kind"`
	Title           string `json:"title"`
	TaskPrompt      string `json:"taskPrompt"`
	Status          string `json:"status"`
	AllowWriteTools bool   `json:"allowWriteTools"`
	OutputSchema    string `json:"outputSchema,omitempty"`
	WebhookOutURL   string `json:"webhookOutUrl,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	// ParentChatID is set for delegated tasks: the result is posted there
	// when the subtask finishes.
	ParentChatID string `json:"parentChatId,omitempty"`
	// RunAt (RFC3339) delays execution: queued tasks with a future RunAt
	// are only enqueued by the scheduler tick once due (check_back).
	RunAt string `json:"runAt,omitempty"`
	// Consult marks a delegated read-mostly question run (write tools
	// stripped) as opposed to a handed-off work task.
	Consult bool `json:"consult,omitempty"`
	// ParentApprovalMode is the delegating run's approval mode, flowing
	// down the delegation chain (effective mode = more permissive of
	// parent/child, never exceeding the child's own ceiling... see
	// executeWorkRun: stronger of the two wins).
	ParentApprovalMode string `json:"parentApprovalMode,omitempty"`
	// BoardItemID links a board-claimed task back to its board item.
	BoardItemID string `json:"boardItemId,omitempty"`
	// NoWake marks a one-way delegated notice (reply:"none"): the result
	// is persisted into the parent chat but the parent agent is not woken.
	NoWake bool `json:"noWake,omitempty"`
	// Delivery is the comma-separated set of result destinations chosen at
	// creation ("chat", "inbox", "telegram"; empty = legacy default by
	// kind/origin, resolved at delivery time in the API layer).
	Delivery string `json:"delivery,omitempty"`
	// OriginChannel records where the requesting turn came from
	// ("web", "telegram", "system") for delivery routing and eligibility.
	OriginChannel string `json:"originChannel,omitempty"`
	// DeliveryReceipt records what was actually delivered and when
	// (e.g. "telegram:ok#123; inbox:ok#abc"), so a retry never duplicates
	// a destination that already succeeded (go-bot LastDelivery shape).
	DeliveryReceipt string `json:"deliveryReceipt,omitempty"`
	// Depth is the delegation nesting level (0 = directly launched).
	Depth      int    `json:"depth"`
	Tokens     int64  `json:"tokens"`
	Attempts   int    `json:"attempts"`
	LastError  string `json:"lastError,omitempty"`
	Summary    string `json:"summary,omitempty"`
	StartedAt  string `json:"startedAt,omitempty"`
	FinishedAt string `json:"finishedAt,omitempty"`
	CreatedAt  string `json:"createdAt,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

func (s *Store) ensureAgentTasksCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(AgentTasksCollection); err == nil {
		if err := s.migrateAgentTasksCollection(existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(AgentTasksCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "automation_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "kind", Max: 20})
	c.Fields.Add(&core.TextField{Name: "title", Max: 500})
	c.Fields.Add(&core.TextField{Name: "task_prompt", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "status", Max: 20})
	c.Fields.Add(&core.BoolField{Name: "allow_write_tools"})
	c.Fields.Add(&core.TextField{Name: "output_schema", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "webhook_out_url", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "project_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "parent_chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "run_at", Max: 40})
	c.Fields.Add(&core.BoolField{Name: "consult"})
	c.Fields.Add(&core.TextField{Name: "parent_approval_mode", Max: 10})
	c.Fields.Add(&core.TextField{Name: "board_item_id", Max: 30})
	c.Fields.Add(&core.BoolField{Name: "no_wake"})
	c.Fields.Add(&core.TextField{Name: "delivery", Max: 80})
	c.Fields.Add(&core.TextField{Name: "origin_channel", Max: 20})
	c.Fields.Add(&core.TextField{Name: "delivery_receipt", Max: 500})
	c.Fields.Add(&core.NumberField{Name: "depth", OnlyInt: true})
	c.Fields.Add(&core.NumberField{Name: "tokens", OnlyInt: true})
	c.Fields.Add(&core.NumberField{Name: "attempts", OnlyInt: true})
	c.Fields.Add(&core.TextField{Name: "last_error", Max: 1000})
	c.Fields.Add(&core.TextField{Name: "summary", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "started_at", Max: 40})
	c.Fields.Add(&core.TextField{Name: "finished_at", Max: 40})
	addSystemDateFields(c)
	c.AddIndex("idx_agent_tasks_owner", false, "owner", "")
	c.AddIndex("idx_agent_tasks_owner_status", false, "owner, status", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateAgentTasksCollection(c *core.Collection) error {
	if err := s.ensureField(c, &core.TextField{Name: "parent_chat_id", Max: 30}); err != nil {
		return err
	}
	for _, f := range []core.Field{
		&core.TextField{Name: "run_at", Max: 40},
		&core.BoolField{Name: "consult"},
		&core.TextField{Name: "parent_approval_mode", Max: 10},
		&core.TextField{Name: "board_item_id", Max: 30},
		&core.BoolField{Name: "no_wake"},
		&core.TextField{Name: "delivery", Max: 80},
		&core.TextField{Name: "origin_channel", Max: 20},
		&core.TextField{Name: "delivery_receipt", Max: 500},
	} {
		if err := s.ensureField(c, f); err != nil {
			return err
		}
	}
	if err := s.ensureField(c, &core.NumberField{Name: "depth", OnlyInt: true}); err != nil {
		return err
	}
	return s.ensureIndex(c, "idx_agent_tasks_owner_status", false, "owner, status", "")
}

func taskFromRecord(r *core.Record) *AgentTask {
	return &AgentTask{
		ID:                 r.Id,
		OwnerID:            r.GetString("owner"),
		AgentID:            r.GetString("agent_id"),
		ChatID:             r.GetString("chat_id"),
		AutomationID:       r.GetString("automation_id"),
		Kind:               r.GetString("kind"),
		Title:              r.GetString("title"),
		TaskPrompt:         r.GetString("task_prompt"),
		Status:             r.GetString("status"),
		AllowWriteTools:    r.GetBool("allow_write_tools"),
		OutputSchema:       r.GetString("output_schema"),
		WebhookOutURL:      r.GetString("webhook_out_url"),
		ProjectID:          r.GetString("project_id"),
		ParentChatID:       r.GetString("parent_chat_id"),
		RunAt:              r.GetString("run_at"),
		Consult:            r.GetBool("consult"),
		ParentApprovalMode: r.GetString("parent_approval_mode"),
		BoardItemID:        r.GetString("board_item_id"),
		NoWake:             r.GetBool("no_wake"),
		Delivery:           r.GetString("delivery"),
		OriginChannel:      r.GetString("origin_channel"),
		DeliveryReceipt:    r.GetString("delivery_receipt"),
		Depth:              int(r.GetFloat("depth")),
		Tokens:             int64(r.GetFloat("tokens")),
		Attempts:           int(r.GetFloat("attempts")),
		LastError:          r.GetString("last_error"),
		Summary:            r.GetString("summary"),
		StartedAt:          r.GetString("started_at"),
		FinishedAt:         r.GetString("finished_at"),
		CreatedAt:          r.GetString("created"),
		UpdatedAt:          r.GetString("updated"),
	}
}

// ValidDeliveryTokens reports whether every comma token is a known
// delivery destination ("chat", "inbox", "telegram"). Empty is valid
// (legacy default routing resolved in the API layer).
func ValidDeliveryTokens(delivery string) bool {
	for _, tok := range strings.Split(delivery, ",") {
		switch strings.TrimSpace(tok) {
		case "", "chat", "inbox", "telegram":
		default:
			return false
		}
	}
	return true
}

func validateTaskInput(t *AgentTask) error {
	if !ValidDeliveryTokens(t.Delivery) {
		return ErrInvalid
	}
	if strings.TrimSpace(t.TaskPrompt) == "" || len(t.TaskPrompt) > 20000 {
		return ErrInvalid
	}
	if len(t.OutputSchema) > 20000 {
		return ErrInvalid
	}
	return nil
}

// CreateTask inserts a new queued task.
func (s *Store) CreateTask(t *AgentTask, ownerID string) (*AgentTask, error) {
	if ownerID == "" {
		return nil, ErrInvalid
	}
	if err := validateTaskInput(t); err != nil {
		return nil, err
	}
	collection, err := s.App.FindCollectionByNameOrId(AgentTasksCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("agent_id", t.AgentID)
	record.Set("chat_id", t.ChatID)
	record.Set("automation_id", t.AutomationID)
	record.Set("kind", t.Kind)
	record.Set("title", t.Title)
	record.Set("task_prompt", t.TaskPrompt)
	record.Set("status", TaskStatusQueued)
	record.Set("allow_write_tools", t.AllowWriteTools)
	record.Set("output_schema", t.OutputSchema)
	record.Set("webhook_out_url", t.WebhookOutURL)
	record.Set("project_id", t.ProjectID)
	record.Set("parent_chat_id", t.ParentChatID)
	record.Set("run_at", t.RunAt)
	record.Set("consult", t.Consult)
	record.Set("parent_approval_mode", t.ParentApprovalMode)
	record.Set("board_item_id", t.BoardItemID)
	record.Set("no_wake", t.NoWake)
	record.Set("delivery", t.Delivery)
	record.Set("origin_channel", t.OriginChannel)
	record.Set("delivery_receipt", t.DeliveryReceipt)
	record.Set("depth", t.Depth)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return taskFromRecord(record), nil
}

// HasPendingFollowupTask reports whether a follow-up integration run for the
// chat is already queued or running, so concurrent delegated settlements can
// coalesce into the same wake-up instead of spawning duplicate runs.
func (s *Store) HasPendingFollowupTask(ownerID, chatID string) (bool, error) {
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection,
		"owner = {:o} && chat_id = {:c} && kind = {:k} && (status = 'queued' || status = 'running')",
		"created", 1, 0, dbx.Params{"o": ownerID, "c": chatID, "k": TaskKindFollowup})
	if err != nil {
		return false, err
	}
	return len(records) > 0, nil
}

// GetTaskByIDOnly loads a task without owner scoping (internal runner use).
func (s *Store) GetTaskByIDOnly(id string) (*AgentTask, error) {
	rec, err := s.App.FindRecordById(AgentTasksCollection, id)
	if err != nil {
		return nil, ErrNotFound
	}
	return taskFromRecord(rec), nil
}

// GetTask returns one task by id for its owner.
func (s *Store) GetTask(id, ownerID string) (*AgentTask, error) {
	rec, err := s.App.FindFirstRecordByFilter(
		AgentTasksCollection,
		"id = {:id} && owner = {:o}",
		dbx.Params{"id": id, "o": ownerID},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return taskFromRecord(rec), nil
}

// ListTasks returns the owner's tasks, newest first. Empty agentID lists all.
func (s *Store) ListTasks(ownerID, agentID string) ([]AgentTask, error) {
	filter := "owner = {:o}"
	params := dbx.Params{"o": ownerID}
	if agentID != "" {
		filter += " && agent_id = {:a}"
		params["a"] = agentID
	}
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection, filter, "-created", 100, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]AgentTask, 0, len(records))
	for _, r := range records {
		out = append(out, *taskFromRecord(r))
	}
	return out, nil
}

// UpdateTaskStatus transitions a task, stamping started/finished times and
// (when non-empty) the error/summary/token accounting.
func (s *Store) UpdateTaskStatus(id, status string, mut func(t *AgentTask)) error {
	rec, err := s.App.FindRecordById(AgentTasksCollection, id)
	if err != nil {
		return ErrNotFound
	}
	t := taskFromRecord(rec)
	t.Status = status
	now := time.Now().UTC().Format(time.RFC3339)
	switch status {
	case TaskStatusQueued:
		t.FinishedAt = ""
	case TaskStatusRunning:
		t.StartedAt = now
		t.Attempts++
		t.FinishedAt = ""
	case TaskStatusSucceeded, TaskStatusFailed, TaskStatusCancelled, TaskStatusInterrupted:
		t.FinishedAt = now
	}
	if mut != nil {
		mut(t)
	}
	rec.Set("status", t.Status)
	rec.Set("attempts", t.Attempts)
	rec.Set("tokens", t.Tokens)
	rec.Set("last_error", t.LastError)
	rec.Set("summary", t.Summary)
	rec.Set("started_at", t.StartedAt)
	rec.Set("finished_at", t.FinishedAt)
	rec.Set("run_at", t.RunAt)
	rec.Set("delivery", t.Delivery)
	rec.Set("origin_channel", t.OriginChannel)
	rec.Set("delivery_receipt", t.DeliveryReceipt)
	return s.App.Save(rec)
}

// RecoverTasksOnBoot reconciles tasks left over by a process exit: running
// tasks become interrupted (manual retry), queued ones stay queued for
// re-enqueue by the caller.
func (s *Store) RecoverTasksOnBoot() (queued []AgentTask, err error) {
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection, "status = 'running' || status = 'queued'", "-created", 500, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		if r.GetString("status") == "running" {
			if err := s.UpdateTaskStatus(r.Id, TaskStatusInterrupted, func(t *AgentTask) {
				t.LastError = "interrupted by server restart"
			}); err != nil {
				slog.Warn("failed to mark task interrupted on boot", "task", r.Id, "err", err)
			}
			continue
		}
		queued = append(queued, *taskFromRecord(r))
	}
	return queued, nil
}

// FindAgentHomeChat returns the owner's home-thread chat for an agent: the
// oldest chat with kind=agent_home for that agent, if any.
func (s *Store) FindAgentHomeChat(ownerID, agentID string) (*ChatRecord, error) {
	rec, err := s.App.FindFirstRecordByFilter(
		ChatsCollection,
		"owner = {:o} && agent_id = {:a} && kind = {:k}",
		dbx.Params{"o": ownerID, "a": agentID, "k": ChatKindHome},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return chatFromRecord(rec), nil
}

// GetTaskByChatID returns the most recent task owning a chat (delegation
// ancestry walks use it: task -> ParentChatID -> that chat's task ...).
func (s *Store) GetTaskByChatID(ownerID, chatID string) (*AgentTask, error) {
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection,
		"owner = {:o} && chat_id = {:c}", "-created", 1, 0,
		dbx.Params{"o": ownerID, "c": chatID})
	if err != nil {
		return nil, fmt.Errorf("get task by chat: %w", err)
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	return taskFromRecord(records[0]), nil
}

// ListTasksByParentChat returns tasks delegated from a parent chat.
func (s *Store) ListTasksByParentChat(ownerID, parentChatID string) ([]AgentTask, error) {
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection,
		"owner = {:o} && parent_chat_id = {:p}", "-created", 100, 0,
		dbx.Params{"o": ownerID, "p": parentChatID})
	if err != nil {
		return nil, err
	}
	out := make([]AgentTask, 0, len(records))
	for _, r := range records {
		out = append(out, *taskFromRecord(r))
	}
	return out, nil
}

// ListDueDelayedTasks returns queued tasks whose RunAt is at or before now
// (check_back runs). Immediate tasks (RunAt empty) are enqueued at create
// time and never appear here.
func (s *Store) ListDueDelayedTasks(now time.Time) ([]AgentTask, error) {
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection,
		"status = 'queued' && run_at != ''", "+created", 200, 0)
	if err != nil {
		return nil, err
	}
	var out []AgentTask
	for _, r := range records {
		t, perr := time.Parse(time.RFC3339, r.GetString("run_at"))
		if perr != nil || t.After(now) {
			continue
		}
		out = append(out, *taskFromRecord(r))
	}
	return out, nil
}

// CountPendingCheckbacks counts a bot's queued check-back tasks (per-bot
// cap) and, when chatID is set, only those in that conversation (per-chat
// cap). OpenMausBot limits: 50 per bot, 10 per conversation.
func (s *Store) CountPendingCheckbacks(ownerID, agentID, chatID string) (int, error) {
	filter := "owner = {:o} && agent_id = {:a} && kind = {:k} && status = 'queued'"
	params := dbx.Params{"o": ownerID, "a": agentID, "k": TaskKindCheckback}
	if chatID != "" {
		filter += " && chat_id = {:c}"
		params["c"] = chatID
	}
	records, err := s.App.FindRecordsByFilter(AgentTasksCollection, filter, "", 0, 0, params)
	if err != nil {
		return 0, err
	}
	return len(records), nil
}

// FindPendingFollowupTask returns the oldest queued/running follow-up
// task for a chat (the coalescing target for wake settlements), or
// ErrNotFound when none is pending.
func (s *Store) FindPendingFollowupTask(ownerID, chatID string) (*AgentTask, error) {
	rec, err := s.App.FindFirstRecordByFilter(AgentTasksCollection,
		"owner = {:o} && chat_id = {:c} && kind = {:k} && (status = 'queued' || status = 'running')",
		dbx.Params{"o": ownerID, "c": chatID, "k": TaskKindFollowup})
	if err != nil {
		return nil, ErrNotFound
	}
	return taskFromRecord(rec), nil
}

// AppendTaskPrompt extends a queued task's prompt with additional wake
// content, so coalesced settlements (follow-up already pending) are not
// lost when the follow-up starts: its run assembly reads the full prompt.
func (s *Store) AppendTaskPrompt(id, extra string) error {
	rec, err := s.App.FindRecordById(AgentTasksCollection, id)
	if err != nil {
		return ErrNotFound
	}
	if rec.GetString("status") != TaskStatusQueued {
		return ErrInvalid
	}
	combined := rec.GetString("task_prompt") + "\n\n" + extra
	if len(combined) > maxLongTextChars {
		combined = combined[:maxLongTextChars]
	}
	rec.Set("task_prompt", combined)
	return s.App.Save(rec)
}

// ListFailedTasksSince returns tasks that reached a terminal failure state
// after `since` (automation "task_failures" pre-AI check).
func (s *Store) ListFailedTasksSince(ownerID string, since time.Time) ([]AgentTask, error) {
	tasks, err := s.ListTasks(ownerID, "")
	if err != nil {
		return nil, err
	}
	var out []AgentTask
	for _, t := range tasks {
		if t.Status != TaskStatusFailed && t.Status != TaskStatusInterrupted {
			continue
		}
		ft, perr := time.Parse(time.RFC3339, t.FinishedAt)
		if perr == nil && ft.After(since) {
			out = append(out, t)
		}
	}
	return out, nil
}
