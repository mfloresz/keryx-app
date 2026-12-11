import * as React from "react";
import { createFileRoute } from "@tanstack/react-router";
import { toast } from "sonner";

import { Button } from "#/components/ui/button";
import { Spinner } from "#/components/ui/spinner";
import { useI18n } from "#/i18n";
import { useAgentsStore } from "#/stores/agents";
import {
  listNotifications,
  markNotificationRead,
  replyNotification,
  type NotificationItem,
} from "#/services/notifications";

export const Route = createFileRoute("/inbox")({
  component: InboxPage,
});

function InboxPage() {
  const { t } = useI18n();
  const { all } = useAgentsStore();
  const [items, setItems] = React.useState<NotificationItem[] | null>(null);
  const [replyingId, setReplyingId] = React.useState<string | null>(null);
  const [draft, setDraft] = React.useState("");
  const [busy, setBusy] = React.useState(false);

  const agentName = React.useCallback(
    (id?: string) => all.find((a) => a.id === id)?.name ?? id ?? "",
    [all],
  );

  const load = React.useCallback(async () => {
    try {
      setItems(await listNotifications(false));
    } catch {
      setItems([]);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  async function handleReply(item: NotificationItem) {
    const text = draft.trim();
    if (!text) return;
    setBusy(true);
    try {
      await replyNotification(item.id, text);
      setReplyingId(null);
      setDraft("");
      await load();
      toast.success(t("agents.inboxReply"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("agents.inboxReply"));
    } finally {
      setBusy(false);
    }
  }

  async function handleRead(item: NotificationItem) {
    try {
      await markNotificationRead(item.id);
      setItems((current) =>
        (current ?? []).map((n) => (n.id === item.id ? { ...n, read: true } : n)),
      );
    } catch {
      // Best-effort: the row simply stays unread.
    }
  }

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto w-full max-w-3xl space-y-4 px-4 py-6 sm:px-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t("agents.inboxTitle")}
          </h1>
        </div>
        {items === null ? (
          <div className="flex justify-center py-10">
            <Spinner />
          </div>
        ) : items.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted-foreground">
            {t("agents.inboxEmpty")}
          </p>
        ) : (
          <ul className="space-y-2">
            {items.map((item) => (
              <li
                key={item.id}
                className="rounded-lg border bg-card px-4 py-3 shadow-sm"
              >
                <div className="flex items-start justify-between gap-3">
                  <div className="min-w-0">
                    <p className="text-xs text-muted-foreground">
                      {t("agents.inboxFrom", { agent: agentName(item.agentId) })}
                      {item.createdAt ? ` · ${item.createdAt}` : ""}
                      {!item.read ? " · ●" : ""}
                    </p>
                    <p className="mt-1 text-sm whitespace-pre-wrap">{item.text}</p>
                  </div>
                  <div className="flex shrink-0 gap-1">
                    {!item.read ? (
                      <Button
                        type="button"
                        variant="ghost"
                        size="sm"
                        onClick={() => void handleRead(item)}
                      >
                        {t("agents.inboxMarkRead")}
                      </Button>
                    ) : null}
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setReplyingId(replyingId === item.id ? null : item.id);
                        setDraft("");
                      }}
                    >
                      {t("agents.inboxReply")}
                    </Button>
                  </div>
                </div>
                {replyingId === item.id ? (
                  <div className="mt-2 flex gap-2">
                    <textarea
                      value={draft}
                      onChange={(e) => setDraft(e.target.value)}
                      rows={3}
                      maxLength={4000}
                      className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                    />
                    <Button
                      type="button"
                      size="sm"
                      disabled={busy || !draft.trim()}
                      onClick={() => void handleReply(item)}
                    >
                      {t("agents.inboxReply")}
                    </Button>
                  </div>
                ) : null}
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  );
}
