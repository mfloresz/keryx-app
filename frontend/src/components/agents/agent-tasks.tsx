import * as React from "react";
import { useNavigate } from "@tanstack/react-router";
import {
  MessageSquareIcon,
  OctagonXIcon,
  PlayIcon,
  RotateCcwIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Button } from "#/components/ui/button";
import { Label } from "#/components/ui/label";
import { Switch } from "#/components/ui/switch";
import { useI18n } from "#/i18n";
import { getAuthAdapter } from "#/services/runtime";
import {
  cancelAgentTask,
  createAgentTask,
  listAgentTasks,
  openAgentHomeChat,
  retryAgentTask,
  type AgentTask,
  type TaskStatus,
} from "#/services/tasks";
import { cn } from "cn";

interface ProjectOption {
  id: string;
  name: string;
}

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

/**
 * Durable tasks section of the agent editor: launch long-running work in
 * its own chat (thread), watch its lifecycle, stop/retry it, and jump to
 * the agent's main conversation.
 */
export function AgentTasksSection({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [tasks, setTasks] = React.useState<AgentTask[] | null>(null);
  const [prompt, setPrompt] = React.useState("");
  const [projectId, setProjectId] = React.useState("");
  const [projects, setProjects] = React.useState<ProjectOption[]>([]);
  const [allowWrite, setAllowWrite] = React.useState(false);
  const [isCreating, setIsCreating] = React.useState(false);
  const [isOpeningHome, setIsOpeningHome] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      setTasks(await listAgentTasks(agentId));
    } catch {
      setTasks((current) => current ?? []);
    }
  }, [agentId]);

  React.useEffect(() => {
    void load();
  }, [load]);

  // Poll while anything is queued/running so the lifecycle stays live.
  const hasActive = (tasks ?? []).some(
    (task) => task.status === "queued" || task.status === "running",
  );
  React.useEffect(() => {
    if (!hasActive) return;
    const timer = setInterval(() => void load(), 4000);
    return () => clearInterval(timer);
  }, [hasActive, load]);

  React.useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const auth = await getAuthAdapter();
        const res = await fetch("/api/projects", {
          headers: await auth.getAuthorizationHeaders(),
        });
        if (!res.ok) throw new Error("projects");
        const list = (await res.json()) as ProjectOption[];
        if (!cancelled) setProjects(list);
      } catch {
        if (!cancelled) setProjects([]);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  async function handleCreate() {
    const text = prompt.trim();
    if (!text || isCreating) return;
    setIsCreating(true);
    try {
      const task = await createAgentTask(agentId, {
        taskPrompt: text,
        projectId: projectId || undefined,
        allowWriteTools: allowWrite,
      });
      setPrompt("");
      setTasks((current) => [task, ...(current ?? [])]);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.tasks.createFailed"),
      );
    } finally {
      setIsCreating(false);
    }
  }

  async function handleOpenHome() {
    setIsOpeningHome(true);
    try {
      const { chatId } = await openAgentHomeChat(agentId);
      void navigate({ to: "/chat/$id", params: { id: chatId } });
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.tasks.homeFailed"),
      );
    } finally {
      setIsOpeningHome(false);
    }
  }

  async function handleCancel(task: AgentTask) {
    try {
      const updated = await cancelAgentTask(task.id);
      setTasks((current) =>
        (current ?? []).map((item) => (item.id === task.id ? updated : item)),
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.tasks.cancelFailed"),
      );
    }
  }

  async function handleRetry(task: AgentTask) {
    try {
      const updated = await retryAgentTask(task.id);
      setTasks((current) =>
        (current ?? []).map((item) => (item.id === task.id ? updated : item)),
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.tasks.retryFailed"),
      );
    }
  }

  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-sm font-medium">{t("agents.tasks.title")}</h2>
          <p className="text-xs text-muted-foreground">
            {t("agents.tasks.description")}
          </p>
        </div>
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={isOpeningHome}
          onClick={() => void handleOpenHome()}
        >
          <MessageSquareIcon className="size-4" />
          {t("agents.tasks.openConversation")}
        </Button>
      </div>

      <div className="space-y-2 rounded-lg border p-3">
        <div className="space-y-1.5">
          <Label htmlFor="agent-task-prompt">
            {t("agents.tasks.newPrompt")}
          </Label>
          <textarea
            id="agent-task-prompt"
            value={prompt}
            onChange={(event) => setPrompt(event.target.value)}
            rows={3}
            placeholder={t("agents.tasks.newPromptPlaceholder")}
            className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          />
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <select
            aria-label={t("agents.tasks.project")}
            value={projectId}
            onChange={(event) => setProjectId(event.target.value)}
            className="h-9 rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          >
            <option value="">{t("agents.tasks.noProject")}</option>
            {projects.map((project) => (
              <option key={project.id} value={project.id}>
                {project.name}
              </option>
            ))}
          </select>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={allowWrite} onCheckedChange={setAllowWrite} />
            {t("agents.tasks.allowWrite")}
          </label>
          <Button
            type="button"
            size="sm"
            disabled={!prompt.trim() || isCreating}
            onClick={() => void handleCreate()}
          >
            <PlayIcon className="size-4" />
            {isCreating ? t("app.loading") : t("agents.tasks.launch")}
          </Button>
        </div>
      </div>

      {tasks === null ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : tasks.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("agents.tasks.empty")}
        </p>
      ) : (
        <div className="divide-y rounded-lg border">
          {tasks.map((task) => (
            <div
              key={task.id}
              className="flex flex-wrap items-center justify-between gap-2 px-3 py-2"
            >
              <div className="min-w-0">
                <p className="flex items-center gap-2 text-sm">
                  <span
                    className={cn(
                      "size-2 shrink-0 rounded-full",
                      STATUS_DOT[task.status],
                    )}
                  />
                  <span className="truncate font-medium">{task.title}</span>
                  <span className="shrink-0 text-xs text-muted-foreground">
                    {t(STATUS_KEYS[task.status])}
                  </span>
                </p>
                {task.status === "failed" && task.lastError ? (
                  <p className="mt-0.5 truncate text-xs text-destructive">
                    {task.lastError}
                  </p>
                ) : task.summary ? (
                  <p className="mt-0.5 truncate text-xs text-muted-foreground">
                    {task.summary}
                  </p>
                ) : null}
              </div>
              <div className="flex shrink-0 items-center gap-1">
                {task.chatId ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() =>
                      void navigate({
                        to: "/chat/$id",
                        params: { id: task.chatId as string },
                      })
                    }
                  >
                    {t("agents.tasks.openChat")}
                  </Button>
                ) : null}
                {task.status === "running" || task.status === "queued" ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("agents.tasks.stop")}
                    className="text-destructive"
                    onClick={() => void handleCancel(task)}
                  >
                    <OctagonXIcon className="size-4" />
                  </Button>
                ) : task.status === "failed" ||
                  task.status === "interrupted" ||
                  task.status === "cancelled" ? (
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("agents.tasks.retry")}
                    onClick={() => void handleRetry(task)}
                  >
                    <RotateCcwIcon className="size-4" />
                  </Button>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
