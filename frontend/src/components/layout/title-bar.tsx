import { useRouterState } from "@tanstack/react-router";

import { AppIcon } from "#/components/layout/app-icon";
import { ContextUsageBadge } from "#/components/layout/context-usage-badge";
import { SidebarTrigger } from "#/components/ui/sidebar";
import { useChatStore } from "#/stores/chat";

/**
 * App title bar pinned above every page (replaces the mobile-only
 * header, so desktop gets the same chrome): sidebar trigger, the
 * active chat's title — or the app name outside chat routes — and, on
 * chat routes, the token context the last turn used. The title and
 * usage come from the chat store, which the chat page refreshes when a
 * stream completes, so both update live without a reload.
 */
export function TitleBar() {
  const routerState = useRouterState();
  const { chats } = useChatStore();

  const chatId =
    routerState.location.pathname.match(/^\/chat\/([^/]+)/)?.[1] ?? null;
  const chat = chatId ? chats.find((c) => c.id === chatId) : undefined;

  const title = chatId ? (chat?.label ?? "Untitled") : "Keryx";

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
      {chatId ? <ContextUsageBadge usage={chat?.lastUsage} /> : null}
    </header>
  );
}
