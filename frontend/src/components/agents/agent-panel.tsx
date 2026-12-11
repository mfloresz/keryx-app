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

  function conversationRow(
    item: (typeof agentChats)[number],
    labelOverride?: string,
  ) {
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
        <span className="min-w-0 flex-1 truncate">
          {labelOverride ?? item.label}
        </span>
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
          {/* No name here: the sidebar selection and the chat header
              already show it; the panel is identified by its avatar. */}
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
          {/* Raw knobs (model/temp/steps/tools/skills) live on the agent
              edit page; the panel stays conversational. */}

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
                      toast.error(t("agents.tasks.homeFailed"));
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
                {/* No section header: the (first) main row itself carries
                    the "main conversation" label instead of repeating
                    the agent name the sidebar/header already show. */}
                {mainChats.map((item, index) =>
                  conversationRow(
                    item,
                    index === 0 ? t("agents.panel.mainThread") : undefined,
                  ),
                )}
              </div>
            ) : null}
            {taskChats.length > 0 ? (
              <div>
                <p className="px-2 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  {t("agents.tasks.title")}
                </p>
                {taskChats.slice(0, 8).map((item) => conversationRow(item))}
              </div>
            ) : null}
            {otherChats.length > 0 ? (
              <div>
                <p className="px-2 pt-1 text-[11px] font-medium tracking-wide text-muted-foreground uppercase">
                  {t("agents.panel.otherThreads")}
                </p>
                {otherChats.slice(0, 8).map((item) =>
                  conversationRow(item),
                )}
              </div>
            ) : null}
          </div>

          <AgentTasksSection agentId={agent.id} />

          {/* Every agent in the panel belongs to the caller (principal
              included), so automations always apply. */}
          <AgentAutomationsSection agentId={agent.id} />
        </div>
      </ScrollArea>

      <div className="border-t p-3">
        <Button
          type="button"
          variant="outline"
          className="w-full"
          onClick={() =>
            void navigate({ to: "/agents/$id", params: { id: agent.id } })
          }
        >
          {t("agents.panel.editAgent")}
        </Button>
      </div>
    </div>
  );
}
