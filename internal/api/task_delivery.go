package api

import (
	"fmt"
	"log/slog"
	"strings"

	"keryx-server/internal/store"
)

// Task result delivery, unified across kinds (check_back, manual,
// follow-up, scheduled/automation, delegated settlements):
//
//   - The destination set is chosen at creation time and stored on the
//     task (Delivery tokens: "chat", "inbox", "telegram") — never parsed
//     back out of prose instructions at fire time. The model may request
//     Telegram delivery at scheduling time (deliver_to) only when the
//     user or the instruction explicitly asks for it; the system then
//     delivers the run's final answer itself.
//   - Origin routing: a task that originated from Telegram ("telegram")
//     delivers to Telegram by default; web-originated tasks deliver to
//     their chat (the final answer is already persisted there by the
//     runner) plus an Inbox copy for proactive returns.
//   - Delegated tasks are the exception: their result goes to the parent
//     chat (wake/steer) and Telegram is only the legacy fallback notice
//     when the parent could not be woken (handled by the caller).
//   - Every successful destination is recorded in the task's
//     DeliveryReceipt so a retry never duplicates a delivery.

type taskDelivery struct {
	chat     bool
	inbox    bool
	telegram bool
	// explicit is true when the destination set was chosen at creation
	// (task.Delivery non-empty): an explicit telegram token sends the
	// final answer itself and bypasses the NotifyTasks notice setting.
	explicit bool
}

func parseDeliveryTokens(delivery string) taskDelivery {
	var d taskDelivery
	for _, tok := range strings.Split(delivery, ",") {
		switch strings.TrimSpace(tok) {
		case "chat":
			d.chat = true
		case "inbox":
			d.inbox = true
		case "telegram":
			d.telegram = true
		}
	}
	if strings.TrimSpace(delivery) != "" {
		d.explicit = true
	}
	return d
}

// normalizeDeliverTo maps a tool's deliver_to parameter to stored
// tokens. "" means "route by origin" (resolved by the caller).
func normalizeDeliverTo(v string) (string, bool) {
	switch strings.TrimSpace(v) {
	case "":
		return "", true
	case "chat":
		return "chat", true
	case "inbox":
		return "inbox", true
	case "telegram":
		return "telegram", true
	case "chat_inbox":
		return "chat,inbox", true
	case "telegram_inbox":
		return "telegram,inbox", true
	}
	return "", false
}

// resolveTaskDelivery computes the destinations for a finished task.
// auto is non-nil for automation runs (its Delivery field, copied onto
// the task at creation, wins when set).
func resolveTaskDelivery(task store.AgentTask, auto *store.Automation) taskDelivery {
	if d := parseDeliveryTokens(task.Delivery); d.explicit {
		return d
	}
	if auto != nil {
		if d := parseDeliveryTokens(auto.Delivery); d.explicit {
			return d
		}
		// Automations report into their source chat by default (the
		// assistant bot line written by the caller); no Inbox copy and
		// no Telegram unless explicitly configured.
		return taskDelivery{chat: true}
	}
	switch task.Kind {
	case store.TaskKindCheckback:
		if task.OriginChannel == "telegram" {
			return taskDelivery{telegram: true}
		}
		return taskDelivery{chat: true, inbox: true}
	case store.TaskKindManual:
		if task.OriginChannel == "telegram" {
			return taskDelivery{chat: true, telegram: true, explicit: true}
		}
		return taskDelivery{chat: true}
	case store.TaskKindFollowup:
		if task.OriginChannel == "telegram" {
			return taskDelivery{chat: true, telegram: true, explicit: true}
		}
		return taskDelivery{chat: true}
	case store.TaskKindScheduled:
		return taskDelivery{chat: true}
	default:
		return taskDelivery{chat: true}
	}
}

// deliverTaskToInbox copies a finished task's final answer into the
// owner's Inbox (the proactive surface for results lands while the
// user is elsewhere). Returns the notification id.
func (s *Server) deliverTaskToInbox(task store.AgentTask, text string) (string, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", false
	}
	notif, err := s.Store.CreateNotification(&store.Notification{
		RecipientKind: store.NotificationToUser,
		AgentID:       task.AgentID,
		ChatID:        task.ChatID,
		Kind:          "task_result",
		Text:          truncateRunes(text, 2000),
	}, task.OwnerID)
	if err != nil {
		slog.Warn("task delivery: failed to create notification", "task", task.ID, "err", err)
		return "", false
	}
	return notif.ID, true
}

// receiptPart formats one delivery receipt entry.
func receiptPart(dest, detail string) string {
	if detail != "" {
		return fmt.Sprintf("%s:ok#%s", dest, detail)
	}
	return dest + ":ok"
}

func joinReceipt(parts []string) string {
	return strings.Join(parts, "; ")
}
