package store

import (
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Notifications: the inbox that lets agents reach the user proactively
// (message_person) and the user reply back into an agent's chat
// (recipient_kind=agent, consumed via list_unread_notifications).

const (
	NotificationToUser  = "user"
	NotificationToAgent = "agent"
)

// Notification is an in-app notification for a user or an agent.
type Notification struct {
	ID            string `json:"id"`
	OwnerID       string `json:"ownerId,omitempty"`
	RecipientKind string `json:"recipientKind"` // user | agent
	AgentID       string `json:"agentId,omitempty"`
	ChatID        string `json:"chatId,omitempty"`
	Kind          string `json:"kind"`
	Text          string `json:"text"`
	Read          bool   `json:"read"`
	CreatedAt     string `json:"createdAt,omitempty"`
}

func (s *Store) ensureNotificationsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(NotificationsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(NotificationsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.TextField{Name: "recipient_kind", Max: 10})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "chat_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "kind", Max: 40})
	c.Fields.Add(&core.TextField{Name: "body", Max: maxLongTextChars})
	c.Fields.Add(&core.BoolField{Name: "read_flag"})
	addSystemDateFields(c)
	c.AddIndex("idx_notifications_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func notificationFromRecord(r *core.Record) *Notification {
	return &Notification{
		ID:            r.Id,
		OwnerID:       r.GetString("owner"),
		RecipientKind: r.GetString("recipient_kind"),
		AgentID:       r.GetString("agent_id"),
		ChatID:        r.GetString("chat_id"),
		Kind:          r.GetString("kind"),
		Text:          r.GetString("body"),
		Read:          r.GetBool("read_flag"),
		CreatedAt:     r.GetString("created"),
	}
}

// CreateNotification stores a notification for ownerID.
func (s *Store) CreateNotification(n *Notification, ownerID string) (*Notification, error) {
	n.Text = strings.TrimSpace(n.Text)
	if ownerID == "" || n.Text == "" || len(n.Text) > 20000 {
		return nil, ErrInvalid
	}
	if n.RecipientKind != NotificationToAgent {
		n.RecipientKind = NotificationToUser
	}
	collection, err := s.App.FindCollectionByNameOrId(NotificationsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", ownerID)
	record.Set("recipient_kind", n.RecipientKind)
	record.Set("agent_id", n.AgentID)
	record.Set("chat_id", n.ChatID)
	record.Set("kind", n.Kind)
	record.Set("body", n.Text)
	record.Set("read_flag", false)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return notificationFromRecord(record), nil
}

// ListNotifications lists notifications, optionally unread-only and agent-filtered.
func (s *Store) ListNotifications(ownerID, recipientKind, agentID string, unreadOnly bool, limit int) ([]Notification, error) {
	if limit <= 0 {
		limit = 100
	}
	filter := "owner = {:o} && recipient_kind = {:k}"
	params := dbx.Params{"o": ownerID, "k": recipientKind}
	if agentID != "" {
		filter += " && agent_id = {:a}"
		params["a"] = agentID
	}
	if unreadOnly {
		filter += " && read_flag = false"
	}
	records, err := s.App.FindRecordsByFilter(NotificationsCollection, filter, "-created", limit, 0, params)
	if err != nil {
		return nil, err
	}
	out := make([]Notification, 0, len(records))
	for _, r := range records {
		out = append(out, *notificationFromRecord(r))
	}
	return out, nil
}

// CountUnreadNotifications counts unread notifications matching the filter.
func (s *Store) CountUnreadNotifications(ownerID, recipientKind, agentID string) (int, error) {
	items, err := s.ListNotifications(ownerID, recipientKind, agentID, true, 500)
	if err != nil {
		return 0, err
	}
	return len(items), nil
}

// MarkNotificationRead marks one notification as read.
func (s *Store) MarkNotificationRead(id, ownerID string) error {
	record, err := s.App.FindFirstRecordByFilter(NotificationsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return ErrNotFound
	}
	record.Set("read_flag", true)
	return s.App.Save(record)
}

// MarkNotificationsRead marks every matching unread notification as read.
func (s *Store) MarkNotificationsRead(ownerID, recipientKind, agentID string) error {
	// One query for the unread records, then save each (PocketBase has
	// no bulk update): avoids a FindFirst per notification.
	filter := "owner = {:o} && recipient_kind = {:k} && read_flag = false"
	params := dbx.Params{"o": ownerID, "k": recipientKind}
	if agentID != "" {
		filter += " && agent_id = {:a}"
		params["a"] = agentID
	}
	records, err := s.App.FindRecordsByFilter(NotificationsCollection, filter, "-created", 500, 0, params)
	if err != nil {
		return err
	}
	var firstErr error
	for _, record := range records {
		record.Set("read_flag", true)
		if err := s.App.Save(record); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// GetNotification returns one notification by id for its owner.
func (s *Store) GetNotification(id, ownerID string) (*Notification, error) {
	record, err := s.App.FindFirstRecordByFilter(NotificationsCollection, "id = {:id} && owner = {:o}", dbx.Params{"id": id, "o": ownerID})
	if err != nil {
		return nil, ErrNotFound
	}
	return notificationFromRecord(record), nil
}
