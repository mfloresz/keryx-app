/** Inbox API client: agent→user notifications and replies back. */
import { apiFetch, readJson } from "#/services/http";

export interface NotificationItem {
  id: string;
  recipientKind: "user" | "agent";
  agentId?: string;
  chatId?: string;
  kind: string;
  text: string;
  read: boolean;
  createdAt?: string;
}

export const listNotifications = (unreadOnly = false) =>
  apiFetch(`/api/notifications${unreadOnly ? "?unread=1" : ""}`).then((r) =>
    readJson<NotificationItem[]>(r),
  );

export const markNotificationRead = (id: string) =>
  apiFetch(`/api/notifications/${encodeURIComponent(id)}/read`, {
    method: "POST",
  }).then((r) => readJson<{ success: boolean }>(r));

export const replyNotification = (id: string, text: string) =>
  apiFetch(`/api/notifications/${encodeURIComponent(id)}/reply`, {
    method: "POST",
    body: JSON.stringify({ text }),
  }).then((r) => readJson<{ success: boolean }>(r));
