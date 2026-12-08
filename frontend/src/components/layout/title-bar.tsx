import { useRouterState } from "@tanstack/react-router";

import { AppIcon } from "#/components/layout/app-icon";
import { ContextUsageBadge } from "#/components/layout/context-usage-badge";
import { SidebarTrigger } from "#/components/ui/sidebar";
import { useChatStore } from "#/stores/chat";

/**
 * App title bar, shown only on created-chat routes (`/chat/:id`):
 * sidebar trigger, the active chat's title, and the token context the
 * last turn used. The title and usage come from the chat store, which
 * the chat page refreshes when a stream completes, so both update live
 * without a reload.
 *
 * Outside chat routes (new chat, agents, projects, …) there is no
 * title bar — those pages carry their own headings. On mobile a bare
 * trigger row remains (no title, no border) so the sidebar sheet stays
 * reachable; on desktop nothing renders.
 */
export function TitleBar() {
  const routerState = useRouterState();
  const { chats } = useChatStore();

  const chatId =
    routerState.location.pathname.match(/^\/chat\/([^/]+)/)?.[1] ?? null;
  const chat = chatId ? chats.find((c) => c.id === chatId) : undefined;

  if (!chatId) {
    return (
      <header className="flex items-center gap-2 px-3 py-2 md:hidden">
        {/* Desktop collapse/expand lives at the top of the sidebar rail;
            this trigger only opens the mobile sheet. */}
        <SidebarTrigger className="-ml-1" />
        <AppIcon className="size-7" />
      </header>
    );
  }

  const title = chat?.label ?? "Untitled";

  return (
    <header className="flex h-12 shrink-0 items-center gap-2 border-b bg-background px-3 md:px-4">
      {/* Desktop collapse/expand lives at the top of the sidebar rail;
          this trigger only opens the mobile sheet. */}
      <SidebarTrigger className="-ml-1 md:hidden" />
      <AppIcon className="size-7 md:hidden" />
      <span
        className="min-w-0 flex-1 truncate text-sm font-medium"
        title={title}
      >
        {title}
      </span>
      <ContextUsageBadge usage={chat?.lastUsage} />
    </header>
  );
}
