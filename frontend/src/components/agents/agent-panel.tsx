import * as React from "react";
import { useNavigate } from "@tanstack/react-router";
import { BotIcon, MessageSquareIcon, PlusIcon, XIcon, ZapIcon } from "lucide-react";

import { AgentAutomationsSection } from "#/components/agents/agent-automations";
import { AgentTasksSection } from "#/components/agents/agent-tasks";
import {
  AGENT_ICON_MAP,
  getAgentHeaderColor,
} from "#/components/agents/agent-card";
import { Button } from "#/components/ui/button";
import { ScrollArea } from "#/components/ui/scroll-area";
import { useI18n } from "#/i18n";
import { useAgentsStore } from "#/stores/agents";
import { useChatStore } from "#/stores/chat";
import {
  createAgentThread,
  listAgentTasks,
  type AgentTask,
} from "#/services/tasks";
import { clearChatMessages } from "#/services/chat-transport";
import { ConfirmDialog } from "#/components/ui/confirm-dialog";
import { toast } from "sonner";
import { cn } from "cn";

/**
 * The agent panel (rakazo-style right sidebar): everything about one bot
 * living beside its conversation — its profile and knobs, all of its
 * conversations (main thread, task threads, other threads), durable tasks
 * and routines. Rendered inline beside the thread on wide screens and as
 * a sheet on narrow ones; collapsible either way.
 */
export function AgentPanelBody({
  agentId,
  currentChatId,
  onClose,
}: {
  agentId: string;
  currentChatId: string;
  onClose?: () => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { all: allAgents, getAgent } = useAgentsStore();
  const { chats, fetchChats } = useChatStore();
  const [tasks, setTasks] = React.useState<AgentTask[]>([]);
  const [clearOpen, setClearOpen] = React.useState(false);
  const [isClearing, setIsClearing] = React.useState(false);

  React.useEffect(() => {
    void fetchChats();
    void getAgent(agentId);
  }, [agentId, fetchChats, getAgent]);

  React.useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const list = await listAgentTasks(agentId);
        if (!cancelled) setTasks(list);
      } catch {
        // Status dots are decorative; ignore failures.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [agentId]);

  const agent = allAgents.find((item) => item.id === agentId);
  const statusByChat = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const task of tasks) {
      if (task.chatId) map.set(task.chatId, task.status);
    }
    return map;
  }, [tasks]);
  const runningCount = tasks.filter(
    (task) => task.status === "running" || task.status === "queued",
  ).length;

  if (!agent) {
    return (
      <div className="flex h-full items-center justify-center p-6 text-sm text-muted-foreground">
        {t("app.loading")}
      </div>
    );
  }

  const Icon =
    AGENT_ICON_MAP[(agent.icon ?? "").toLowerCase().trim()] ?? BotIcon;
  const agentChats = chats.filter((item) => item.agentId === agent.id);
  const mainChats = agentChats.filter((item) => item.kind === "agent_home");
  const taskChats = agentChats.filter((item) => item.kind === "task");
  const otherChats = agentChats.filter(
    (item) => item.kind !== "agent_home" && item.kind !== "task",
  );

  function conversationRow(item: (typeof agentChats)[number]) {
    const active = item.id === currentChatId;
    const status = statusByChat.get(item.id);
    return (
      <button
        key={item.id}
        type="button"
        onClick={() =>
          void navigate({ to: "/chat/$id", params: { id: item.id } })
        }
        className={cn(
          "flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left text-sm transition-colors hover:bg-accent",
          active && "bg-accent font-medium",
        )}
      >
        {item.kind === "task" ? (
          <ZapIcon className="size-3.5 shrink-0 opacity-70" />
        ) : item.kind === "agent_home" ? (
          <BotIcon className="size-3.5 shrink-0 opacity-70" />
        ) : (
          <MessageSquareIcon className="size-3.5 shrink-0 opacity-70" />
        )}
        <span className="min-w-0 flex-1 truncate">{item.label}</span>
        {status === "running" || status === "queued" ? (
          <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-amber-500" />
        ) : status === "failed" ? (
          <span className="size-1.5 shrink-0 rounded-full bg-destructive" />
        ) : status === "succeeded" ? (
          <span className="size-1.5 shrink-0 rounded-full bg-emerald-500" />
        ) : null}
      </button>
    );
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-start gap-3 border-b px-4 py-3">
        <span
          className="flex size-10 shrink-0 items-center justify-center rounded-full"
          style={{
            backgroundColor: getAgentHeaderColor(agent.id, agent.source),
          }}
        >
          <Icon className="size-5" />
        </span>
        <div className="min-w-0 flex-1">
          <p className="truncate font-medium">{agent.name}</p>
          {agent.description ? (
            <p className="line-clamp-2 text-xs text-muted-foreground">
              {agent.description}
            </p>
          ) : null}
          {runningCount > 0 ? (
            <p className="mt-0.5 flex items-center gap-1.5 text-xs text-amber-600">
              <span className="size-1.5 animate-pulse rounded-full bg-amber-500" />
              {t("agents.tasks.statusRunning")}
            </p>
          ) : null}
        </div>
        {onClose ? (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("agents.panel.close")}
            onClick={onClose}
          >
            <XIcon className="size-4" />
          </Button>
        ) : null}
      </div>

      <ScrollArea className="min-h-0 flex-1">
        <div className="space-y-6 px-4 py-4">
          <div className="flex flex-wrap gap-1.5">
            {agent.modelId ? (
              <span className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px]">
                {agent.modelId}
              </span>
            ) : null}
            {agent.temperature != null ? (
              <span className="rounded-md bg-muted px-1.5 py-0.5 text-[11px]">
                temp {agent.temperature}
              </span>
            ) : null}
            {agent.maxSteps ? (
              <span className="rounded-md bg-muted px-1.5 py-0.5 text-[11px]">
                steps {agent.maxSteps}
              </span>
            ) : null}
            {(agent.tools ?? []).map((tool) => (
              <span
                key={tool}
                className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px]"
              >
                {tool}
              </span>
            ))}
            {(agent.skills ?? []).map((skill) => (
              <span
                key={skill}
                className="rounded-md bg-muted px-1.5 py-0.5 text-[11px]"
              >
                {skill}
              </span>
            ))}
          </div>

          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <h3 className="text-sm font-medium">
                {t("agents.panel.conversations")}
              </h3>
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() =>
                  void (async () => {
                    try {
                      const { chatId } = await createAgentThread(agent.id);
                      void fetchChats();
                      void navigate({
                        to: "/chat/$id",
                        params: { id: chatId },
                      });
                    } catch {
                      void navigate({
                        to: "/",
                        search: { agentId: agent.id },
                      });
                    }
                  })()
                }
              >
                <PlusIcon className="size-3.5" />
                {t("agents.panel.newConversation")}
              </Button>
            </div>
            {mainChats.length > 0 ? (
              <div>
                <p className="px-2 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  {t("agents.panel.mainThread")}
                </p>
                {mainChats.map(conversationRow)}
              </div>
            ) : null}
            {taskChats.length > 0 ? (
              <div>
                <p className="px-2 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  {t("agents.tasks.title")}
                </p>
                {taskChats.slice(0, 8).map(conversationRow)}
              </div>
            ) : null}
            <div>
              <p className="px-2 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                {t("agents.panel.otherThreads")}
              </p>
              {otherChats.length === 0 ? (
                <p className="px-2 py-1 text-xs text-muted-foreground">
                  {t("agents.panel.noOtherThreads")}
                </p>
              ) : (
                otherChats.slice(0, 8).map(conversationRow)
              )}
            </div>
          </div>

          <AgentTasksSection agentId={agent.id} />

          {agent.source === "user_custom" ? (
            <AgentAutomationsSection agentId={agent.id} />
          ) : null}
        </div>
      </ScrollArea>

      <div className="space-y-2 border-t p-3">
        <div className="flex gap-2">
          <Button
            type="button"
            variant="outline"
            className="flex-1 text-destructive hover:text-destructive"
            onClick={() => setClearOpen(true)}
          >
            {t("agents.panel.clearConversation")}
          </Button>
          <Button
            type="button"
            variant="outline"
            className="flex-1"
            onClick={() =>
              void navigate({ to: "/agents/$id", params: { id: agent.id } })
            }
          >
            {t("agents.panel.editAgent")}
          </Button>
        </div>
      </div>

      <ConfirmDialog
        open={clearOpen}
        onOpenChange={(open) => {
          if (!open && !isClearing) setClearOpen(false);
        }}
        title={t("agents.panel.clearTitle")}
        description={t("agents.panel.clearDescription")}
        confirmLabel={isClearing ? t("app.loading") : t("agents.panel.clearConversation")}
        cancelLabel={t("app.cancel")}
        destructive
        onConfirm={() => {
          setIsClearing(true);
          void (async () => {
            try {
              await clearChatMessages(currentChatId);
              toast.success(t("agents.panel.cleared"));
              window.location.reload();
            } catch {
              toast.error(t("agents.panel.clearFailed"));
              setIsClearing(false);
              setClearOpen(false);
            }
          })();
        }}
      />
    </div>
  );
}
