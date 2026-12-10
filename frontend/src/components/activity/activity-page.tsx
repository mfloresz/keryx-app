import * as React from "react";
import { useNavigate } from "@tanstack/react-router";

import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { useI18n } from "#/i18n";
import { useAgentsStore } from "#/stores/agents";
import { listAllTasks, type AgentTask, type TaskStatus } from "#/services/tasks";
import { cn } from "cn";

const STATUS_KEYS: Record<TaskStatus, string> = {
  queued: "agents.tasks.statusQueued",
  running: "agents.tasks.statusRunning",
  succeeded: "agents.tasks.statusSucceeded",
  failed: "agents.tasks.statusFailed",
  cancelled: "agents.tasks.statusCancelled",
  interrupted: "agents.tasks.statusInterrupted",
};

const STATUS_DOT: Record<TaskStatus, string> = {
  queued: "bg-muted-foreground",
  running: "bg-amber-500 animate-pulse",
  succeeded: "bg-emerald-500",
  failed: "bg-destructive",
  cancelled: "bg-muted-foreground",
  interrupted: "bg-orange-500",
};

function dayLabel(
  iso: string | undefined,
  t: ReturnType<typeof useI18n>["t"],
  locale: string,
): string {
  if (!iso) return t("activity.older");
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return t("activity.older");
  const startOf = (d: Date) =>
    new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
  const today = startOf(new Date());
  const day = startOf(date);
  if (day === today) return t("activity.today");
  if (day === today - 86_400_000) return t("activity.yesterday");
  return date.toLocaleDateString(locale, {
    day: "numeric",
    month: "long",
    year: "numeric",
  });
}

/**
 * Activity view (rakazo-style): every agent run across the workspace,
 * filterable by status/agent/text and grouped by day. Clicking a run
 * opens its task chat.
 */
export function ActivityPage() {
  const { t, locale } = useI18n();
  const navigate = useNavigate();
  const { all: agents, fetchAgents } = useAgentsStore();
  const [tasks, setTasks] = React.useState<AgentTask[] | null>(null);
  const [status, setStatus] = React.useState<string>("");
  const [agentId, setAgentId] = React.useState<string>("");
  const [query, setQuery] = React.useState("");

  const load = React.useCallback(async () => {
    try {
      setTasks(await listAllTasks());
    } catch {
      setTasks((current) => current ?? []);
    }
  }, []);

  React.useEffect(() => {
    void load();
    void fetchAgents();
  }, [load, fetchAgents]);

  const hasActive = (tasks ?? []).some(
    (task) => task.status === "running" || task.status === "queued",
  );
  React.useEffect(() => {
    if (!hasActive) return;
    const timer = setInterval(() => void load(), 4000);
    return () => clearInterval(timer);
  }, [hasActive, load]);

  const agentName = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const agent of agents) map.set(agent.id, agent.name);
    return map;
  }, [agents]);

  const filtered = (tasks ?? []).filter((task) => {
    if (status && task.status !== status) return false;
    if (agentId && task.agentId !== agentId) return false;
    const q = query.trim().toLowerCase();
    if (q && !task.title.toLowerCase().includes(q)) return false;
    return true;
  });

  const groups = React.useMemo(() => {
    const map = new Map<string, AgentTask[]>();
    for (const task of filtered) {
      const key = task.createdAt
        ? new Date(task.createdAt).toDateString()
        : "older";
      const list = map.get(key) ?? [];
      list.push(task);
      map.set(key, list);
    }
    return [...map.values()];
  }, [filtered]);

  const selectClass =
    "h-9 rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring";

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto w-full max-w-4xl space-y-5 px-4 py-6 sm:px-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t("activity.title")}
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("activity.subtitle")}
          </p>
        </div>

        <div className="flex flex-wrap items-end gap-3">
          <div className="space-y-1.5">
            <Label htmlFor="activity-status">{t("activity.status")}</Label>
            <select
              id="activity-status"
              value={status}
              onChange={(event) => setStatus(event.target.value)}
              className={selectClass}
            >
              <option value="">{t("activity.allStatuses")}</option>
              {Object.entries(STATUS_KEYS).map(([value, key]) => (
                <option key={value} value={value}>
                  {t(key)}
                </option>
              ))}
            </select>
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="activity-agent">{t("activity.agent")}</Label>
            <select
              id="activity-agent"
              value={agentId}
              onChange={(event) => setAgentId(event.target.value)}
              className={selectClass}
            >
              <option value="">{t("activity.allAgents")}</option>
              {agents.map((agent) => (
                <option key={agent.id} value={agent.id}>
                  {agent.name}
                </option>
              ))}
            </select>
          </div>
          <div className="min-w-48 flex-1 space-y-1.5">
            <Label htmlFor="activity-search">{t("activity.search")}</Label>
            <Input
              id="activity-search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("activity.searchPlaceholder")}
            />
          </div>
        </div>

        {tasks === null ? (
          <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
        ) : filtered.length === 0 ? (
          <p className="py-10 text-center text-sm text-muted-foreground">
            {t("activity.empty")}
          </p>
        ) : (
          groups.map((group) => (
            <section key={group[0]?.createdAt ?? "group"} className="space-y-1">
              <h2 className="px-1 pb-1 text-xs font-medium tracking-wide text-muted-foreground uppercase">
                {dayLabel(group[0]?.createdAt, t, locale)}
              </h2>
              <div className="divide-y rounded-lg border">
                {group.map((task) => (
                  <button
                    key={task.id}
                    type="button"
                    onClick={() => {
                      if (task.chatId) {
                        void navigate({
                          to: "/chat/$id",
                          params: { id: task.chatId },
                        });
                      }
                    }}
                    className="flex w-full items-center gap-2.5 px-3 py-2 text-left text-sm transition-colors hover:bg-accent"
                  >
                    <span
                      className={cn(
                        "size-2 shrink-0 rounded-full",
                        STATUS_DOT[task.status],
                      )}
                    />
                    <span className="min-w-0 flex-1">
                      <span className="block truncate">
                        <span className="font-medium">
                          {agentName.get(task.agentId) ?? task.agentId}
                        </span>{" "}
                        · {task.title}
                      </span>
                      {task.lastError ? (
                        <span className="block truncate text-xs text-muted-foreground">
                          {task.lastError}
                        </span>
                      ) : null}
                    </span>
                    <span className="shrink-0 text-xs text-muted-foreground">
                      {t(STATUS_KEYS[task.status])}
                      {task.attempts > 1
                        ? ` · ×${task.attempts}`
                        : ""}
                      {task.tokens > 0
                        ? ` · ${task.tokens.toLocaleString(locale)}`
                        : ""}
                    </span>
                  </button>
                ))}
              </div>
            </section>
          ))
        )}
      </div>
    </div>
  );
}
