import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  BotIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  FolderIcon,
  InboxIcon,
  Loader2Icon,
  MoreHorizontalIcon,
  PanelLeftIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  Share2Icon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import {
  AGENT_ICON_MAP,
  getAgentHeaderColor,
} from "#/components/agents/agent-card";
import { AppIcon } from "#/components/layout/app-icon";
import { CommandPalette } from "#/components/layout/command-palette";
import { SidebarRecentsPopover } from "#/components/layout/sidebar-recents-popover";
import {
  getSidebarViewDestination,
  resolveInitialSidebarView,
  storeSidebarView,
  type SidebarView,
} from "#/components/layout/sidebar-view";
import { SidebarViewToggle } from "#/components/layout/sidebar-view-toggle";
import { UserMenu } from "#/components/layout/user-menu";
import { SettingsDialog } from "#/components/settings/settings-dialog";
import { listNotifications } from "#/services/notifications";
import { Button } from "#/components/ui/button";
import { ConfirmDialog } from "#/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "#/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "#/components/ui/dropdown-menu";
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { ScrollArea } from "#/components/ui/scroll-area";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupContent,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarTrigger,
  useSidebar,
} from "#/components/ui/sidebar";
import { useI18n } from "#/i18n";
import { getChatRepository } from "#/services/runtime";
import {
  listAllTasks,
  openAgentHomeChat,
  type AgentTask,
} from "#/services/tasks";
import {
  createSpace,
  deleteSpace,
  getActiveSpaceId,
  listSpaces,
  setActiveSpaceId,
  type Space,
} from "#/services/workspaces";
import { useAgentsStore } from "#/stores/agents";
import { useAuth } from "#/stores/auth";
import { useChatStore, type ChatListItem } from "#/stores/chat";

export function AppSidebar() {
  const { t, locale } = useI18n();
  const { chats, groups, isLoading, updateChat, removeChat, fetchChats } =
    useChatStore();
  const { all: allAgents, fetchAgents } = useAgentsStore();
  const [agentTasks, setAgentTasks] = React.useState<AgentTask[]>([]);
  const [expandedAgents, setExpandedAgents] = React.useState<Set<string>>(
    new Set(),
  );
  const [spaces, setSpaces] = React.useState<Space[]>([]);
  const [activeSpaceId, setActiveSpaceIdState] = React.useState(() =>
    getActiveSpaceId(),
  );
  const [spaceDialogOpen, setSpaceDialogOpen] = React.useState(false);
  const [newSpaceName, setNewSpaceName] = React.useState("");
  const { session } = useAuth();
  const navigate = useNavigate();
  const routerState = useRouterState();
  const pathname = routerState.location.pathname;
  const { state: sidebarState, isMobile } = useSidebar();
  const isCollapsed = sidebarState === "collapsed" && !isMobile;
  const [sidebarView, setSidebarView] = React.useState<SidebarView>(() =>
    resolveInitialSidebarView(pathname),
  );

  function changeSidebarView(view: SidebarView) {
    const destination = getSidebarViewDestination(sidebarView, view);
    // Re-selecting the active segment does nothing; switching modes also
    // moves the main view (fresh chat, or the agents page) so the content
    // never stays showing the other mode.
    if (!destination) return;
    setSidebarView(view);
    storeSidebarView(view);
    void navigate({ to: destination });
  }

  const [searchOpen, setSearchOpen] = React.useState(false);
  const [settingsOpen, setSettingsOpen] = React.useState(false);
  const [chatToDelete, setChatToDelete] = React.useState<string | null>(null);
  const [chatToRename, setChatToRename] = React.useState<string | null>(null);
  const [renameValue, setRenameValue] = React.useState("");
  const [regeneratingTitleId, setRegeneratingTitleId] =
    React.useState<string | null>(null);

  const isAdmin = session?.user.role === "admin";

  React.useEffect(() => {
    void fetchAgents();
  }, [fetchAgents]);

  React.useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const list = await listSpaces();
        if (!cancelled) setSpaces(list);
      } catch {
        // Space switcher stays in the default bucket on failure.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  function selectSpace(id: string) {
    setActiveSpaceId(id);
    setActiveSpaceIdState(id);
    setSpaceDialogOpen(false);
    void fetchChats();
  }

  async function handleCreateSpace() {
    const name = newSpaceName.trim();
    if (!name) return;
    try {
      const space = await createSpace(name);
      setSpaces((current) => [...current, space]);
      setNewSpaceName("");
      selectSpace(space.id);
    } catch {
      // Keep the dialog open so the user can retry.
    }
  }

  async function handleDeleteSpace(id: string) {
    try {
      await deleteSpace(id);
      setSpaces((current) => current.filter((space) => space.id !== id));
      if (activeSpaceId === id) selectSpace("");
    } catch {
      // Non-fatal.
    }
  }

  React.useEffect(() => {
    let cancelled = false;
    const loadTasks = async () => {
      try {
        const list = await listAllTasks();
        if (!cancelled) setAgentTasks(list);
      } catch {
        // Roster status is decorative; keep the last known state.
      }
    };
    void loadTasks();
    const timer = setInterval(() => void loadTasks(), 20000);
    return () => {
      cancelled = true;
      clearInterval(timer);
    };
  }, []);

  const currentChatId = React.useMemo(() => {
    const match = pathname.match(/^\/chat\/([^/]+)/);
    return match ? match[1] : null;
  }, [pathname]);
  const currentAgentId = React.useMemo(() => {
    if (currentChatId) {
      return chats.find((item) => item.id === currentChatId)?.agentId;
    }
    const editorMatch = pathname.match(/^\/agents\/([^/]+)$/);
    if (editorMatch && editorMatch[1] !== "new") return editorMatch[1];
    return undefined;
  }, [chats, currentChatId, pathname]);

  const runningByAgent = React.useMemo(() => {
    const counts = new Map<string, number>();
    for (const task of agentTasks) {
      if (task.status === "running" || task.status === "queued") {
        counts.set(task.agentId, (counts.get(task.agentId) ?? 0) + 1);
      }
    }
    return counts;
  }, [agentTasks]);

  const taskStatusByChat = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const task of agentTasks) {
      if (task.chatId) map.set(task.chatId, task.status);
    }
    return map;
  }, [agentTasks]);

  // Every bot conversation (home thread, task threads, other threads)
  // lives under its agent (roster + Activity + agent panel), not in the
  // generic recent-chats list — same split as rakazo: quick chats stay
  // separate below.
  const visibleGroups = React.useMemo(
    () =>
      groups
        .map((group) => ({
          ...group,
          items: group.items.filter(
            (item) =>
              !item.agentId &&
              (activeSpaceId === ""
                ? !item.spaceId
                : item.spaceId === activeSpaceId),
          ),
        }))
        .filter((group) => group.items.length > 0),
    [groups, activeSpaceId],
  );

  // Most-recent-first flat list for the collapsed rail's recents popover.
  const recentChats = React.useMemo(
    () => visibleGroups.flatMap((group) => group.items),
    [visibleGroups],
  );

  const agentNameById = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const agent of allAgents) map.set(agent.id, agent.name);
    return map;
  }, [allAgents]);

  const visibleAgents = React.useMemo(
    () =>
      allAgents.filter(
        (agent) =>
          !agent.archived &&
          (!agent.spaceId || agent.spaceId === activeSpaceId),
      ),
    [allAgents, activeSpaceId],
  );

  const [unreadCount, setUnreadCount] = React.useState(0);
  React.useEffect(() => {
    let cancelled = false;
    void listNotifications(true)
      .then((items) => {
        if (!cancelled) setUnreadCount(items.length);
      })
      .catch(() => {
        if (!cancelled) setUnreadCount(0);
      });
    return () => {
      cancelled = true;
    };
  }, [pathname]);

  async function openAgentHome(agentId: string) {
    try {
      const { chatId, created } = await openAgentHomeChat(agentId);
      if (created) void fetchChats();
      void navigate({ to: "/chat/$id", params: { id: chatId } });
    } catch {
      // Non-fatal: the roster row simply does not navigate.
    }
  }

  function toggleAgentExpanded(agentId: string) {
    setExpandedAgents((current) => {
      const next = new Set(current);
      if (next.has(agentId)) next.delete(agentId);
      else next.add(agentId);
      return next;
    });
  }

  React.useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setSearchOpen((open) => !open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  async function confirmRename() {
    const id = chatToRename;
    const title = renameValue.trim();
    setChatToRename(null);
    if (!id || !title) return;
    try {
      const repo = await getChatRepository();
      await repo.updateTitle(id, title);
      updateChat(id, { label: title });
    } catch {
      // Non-fatal: the title stays as it was.
    }
  }

  async function regenerateTitle(chat: ChatListItem) {
    if (regeneratingTitleId === chat.id) return;
    setRegeneratingTitleId(chat.id);
    try {
      const repo = await getChatRepository();
      const updated = await repo.regenerateTitle(chat.id, locale);
      const label = updated.title?.trim() ? updated.title : chat.label;
      updateChat(chat.id, { label });
      toast.success(t("sidebar.regenerateTitleSuccess"));
    } catch {
      toast.error(t("sidebar.regenerateTitleFailed"));
    } finally {
      setRegeneratingTitleId(null);
    }
  }

  async function confirmDelete() {
    const id = chatToDelete;
    setChatToDelete(null);
    if (!id) return;
    try {
      const repo = await getChatRepository();
      await repo.deleteChat(id);
      removeChat(id);
      if (pathname === `/chat/${id}`) {
        void navigate({ to: "/" });
      }
    } catch {
      // Non-fatal: the chat stays in the list.
    }
  }

  async function toggleShare(chat: ChatListItem) {
    const isPublic = chat.visibility === "public";
    try {
      const repo = await getChatRepository();
      const updated = await repo.updateVisibility(
        chat.id,
        isPublic ? "private" : "public",
      );
      updateChat(chat.id, {
        visibility: updated.visibility as ChatListItem["visibility"],
      });
      if (!isPublic) {
        const url = `${window.location.origin}/share/${chat.id}`;
        await navigator.clipboard.writeText(url);
        toast.success(t("chat.shareLinkCopied"));
      }
    } catch {
      toast.error(t("chat.failedShare"));
    }
  }

  const groupLabel = (group: {
    id: string;
    labelKey?: string;
    label?: string;
  }) => (group.labelKey ? t(group.labelKey) : (group.label ?? group.id));

  // Search lives in the sidebar header (top-right icon button, like the
  // reference layout) instead of a menu entry under New Chat. It still
  // only exists in the chat view — the palette searches chats.
  const searchButton =
    sidebarView === "chat" ? (
      <Button
        variant="ghost"
        size="icon-sm"
        onClick={() => setSearchOpen(true)}
        aria-label={t("sidebar.search")}
        title={t("sidebar.search")}
      >
        <SearchIcon />
      </Button>
    ) : null;

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        {isCollapsed ? (
          <div className="flex flex-col items-center gap-1">
            {/* Collapsed: the app icon occupies the trigger spot; hovering
                (or keyboard-focusing) it swaps to the panel icon, and the
                same button expands the sidebar. */}
            <SidebarTrigger title={t("sidebar.expand")} className="relative">
              <AppIcon className="size-6 transition-opacity group-hover/button:opacity-0 group-focus-visible/button:opacity-0" />
              <PanelLeftIcon className="absolute inset-0 m-auto size-4 opacity-0 transition-opacity group-hover/button:opacity-100 group-focus-visible/button:opacity-100" />
            </SidebarTrigger>
            {searchButton}
          </div>
        ) : (
          <div className="flex items-center justify-between gap-2 px-2">
            <div className="flex min-w-0 items-center gap-2">
              <AppIcon className="size-6" />
              <span className="truncate text-base font-semibold">Keryx</span>
            </div>
            <div className="flex shrink-0 items-center gap-1">
              {searchButton}
              <SidebarTrigger title={t("sidebar.collapse")} />
            </div>
          </div>
        )}
        {isCollapsed ? null : (
          <SidebarViewToggle
            value={sidebarView}
            onValueChange={changeSidebarView}
            chatLabel={t("sidebar.chats")}
            agentsLabel={t("sidebar.agents")}
            groupLabel={t("sidebar.viewLabel")}
          />
        )}
        {sidebarView === "chat" ? (
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton
                size="lg"
                className="group-data-[collapsible=icon]:justify-center"
                onClick={() => void navigate({ to: "/" })}
                tooltip={t("sidebar.newChat")}
              >
                <PlusIcon className="size-4" />
                {isCollapsed ? null : (
                  <span className="font-medium">{t("sidebar.newChat")}</span>
                )}
              </SidebarMenuButton>
            </SidebarMenuItem>
          </SidebarMenu>
        ) : null}
      </SidebarHeader>

      <SidebarContent className="overflow-hidden">
        {sidebarView === "chat" ? (
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/inbox")}
                    onClick={() => void navigate({ to: "/inbox" })}
                    tooltip={t("sidebar.inbox")}
                  >
                    <InboxIcon className="size-4 opacity-70" />
                    {isCollapsed ? null : (
                      <span className="flex flex-1 items-center justify-between">
                        <span>{t("sidebar.inbox")}</span>
                        {unreadCount > 0 ? (
                          <span className="rounded-full bg-primary px-1.5 text-[11px] font-medium text-primary-foreground">
                            {unreadCount}
                          </span>
                        ) : null}
                      </span>
                    )}
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/projects")}
                    onClick={() => void navigate({ to: "/projects" })}
                    tooltip={t("sidebar.projects")}
                  >
                    <FolderIcon className="size-4 opacity-70" />
                    {isCollapsed ? null : <span>{t("sidebar.projects")}</span>}
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ) : (
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/agents")}
                    onClick={() => void navigate({ to: "/agents" })}
                    tooltip={t("sidebar.manageAgents")}
                  >
                    <BotIcon className="size-4 opacity-70" />
                    {isCollapsed ? null : (
                      <span>{t("sidebar.manageAgents")}</span>
                    )}
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        )}

        {sidebarView === "agents" && !isCollapsed ? (
          <ScrollArea className="min-h-0 flex-1">
            {visibleAgents.length > 0 ? (
              <SidebarGroup>
                <SidebarGroupLabel>{t("sidebar.myAgents")}</SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarMenu>
                    {visibleAgents.slice(0, 12).map((agent) => {
                      const Icon =
                        AGENT_ICON_MAP[
                          (agent.icon ?? "").toLowerCase().trim()
                        ] ?? BotIcon;
                      const running = runningByAgent.get(agent.id) ?? 0;
                      const expanded = expandedAgents.has(agent.id);
                      const agentTaskChats = chats.filter(
                        (item) =>
                          item.kind === "task" && item.agentId === agent.id,
                      );
                      return (
                        <SidebarMenuItem key={agent.id}>
                          <div className="flex items-center">
                            <SidebarMenuButton
                              isActive={currentAgentId === agent.id}
                              onClick={() => void openAgentHome(agent.id)}
                              tooltip={agent.name}
                              className="min-w-0 flex-1"
                            >
                              <span
                                className="flex size-6 shrink-0 items-center justify-center rounded-full"
                                style={{
                                  backgroundColor: getAgentHeaderColor(
                                    agent.id,
                                    agent.source,
                                  ),
                                }}
                              >
                                <Icon className="size-3.5" />
                              </span>
                              <span className="flex min-w-0 flex-1 flex-col">
                                <span className="truncate">{agent.name}</span>
                                {running > 0 ? (
                                  <span className="text-[11px] text-amber-600">
                                    {t("agents.tasks.statusRunning")}
                                  </span>
                                ) : null}
                              </span>
                              {running > 0 ? (
                                <span
                                  className="size-2 shrink-0 animate-pulse rounded-full bg-amber-500"
                                  title={t("agents.tasks.statusRunning")}
                                />
                              ) : null}
                            </SidebarMenuButton>
                            {agentTaskChats.length > 0 ? (
                              <button
                                type="button"
                                aria-label={agent.name}
                                aria-expanded={expanded}
                                onClick={() => toggleAgentExpanded(agent.id)}
                                className="shrink-0 rounded-md p-1 text-muted-foreground hover:bg-sidebar-accent"
                              >
                                {expanded ? (
                                  <ChevronDownIcon className="size-3.5" />
                                ) : (
                                  <ChevronRightIcon className="size-3.5" />
                                )}
                              </button>
                            ) : null}
                          </div>
                          {expanded && agentTaskChats.length > 0 ? (
                            <div className="ml-9 space-y-0.5 py-1">
                              {agentTaskChats.slice(0, 5).map((item) => (
                                <Link
                                  key={item.id}
                                  to="/chat/$id"
                                  params={{ id: item.id }}
                                  activeProps={{
                                    className:
                                      "bg-accent font-medium text-sidebar-accent-foreground",
                                  }}
                                  className="flex items-center gap-1.5 truncate rounded-md px-2 py-1 text-xs text-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-foreground"
                                >
                                  <ZapIcon className="size-3 shrink-0" />
                                  <span className="truncate">{item.label}</span>
                                  {taskStatusByChat.get(item.id) ===
                                  "running" ? (
                                    <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-amber-500" />
                                  ) : null}
                                </Link>
                              ))}
                            </div>
                          ) : null}
                        </SidebarMenuItem>
                      );
                    })}
                  </SidebarMenu>
                </SidebarGroupContent>
              </SidebarGroup>
            ) : (
              <p className="px-2 py-4 text-center text-sm text-muted-foreground">
                {t("sidebar.noAgents")}
              </p>
            )}

            {agentTasks.length > 0 ? (
              <SidebarGroup>
                <SidebarGroupLabel>
                  <button
                    type="button"
                    className="text-left hover:text-sidebar-foreground"
                    onClick={() => void navigate({ to: "/activity" })}
                  >
                    {t("sidebar.activity")}
                  </button>
                </SidebarGroupLabel>
                <SidebarGroupContent>
                  <SidebarMenu>
                    {agentTasks.slice(0, 8).map((task) => (
                      <SidebarMenuItem key={task.id}>
                        <SidebarMenuButton
                          isActive={task.chatId === currentChatId}
                          tooltip={task.title}
                          onClick={() => {
                            if (task.chatId) {
                              void navigate({
                                to: "/chat/$id",
                                params: { id: task.chatId },
                              });
                            }
                          }}
                        >
                          <span
                            className={
                              task.status === "running" ||
                              task.status === "queued"
                                ? "size-2 shrink-0 animate-pulse rounded-full bg-amber-500"
                                : task.status === "succeeded"
                                  ? "size-2 shrink-0 rounded-full bg-emerald-500"
                                  : task.status === "failed"
                                    ? "size-2 shrink-0 rounded-full bg-destructive"
                                    : "size-2 shrink-0 rounded-full bg-muted-foreground"
                            }
                          />
                          <span className="min-w-0 flex-1 truncate">
                            {agentNameById.get(task.agentId) ?? task.agentId} ·{" "}
                            {task.title}
                          </span>
                        </SidebarMenuButton>
                      </SidebarMenuItem>
                    ))}
                  </SidebarMenu>
                </SidebarGroupContent>
              </SidebarGroup>
            ) : null}
          </ScrollArea>
        ) : null}

        {sidebarView === "chat" && isCollapsed ? (
          <SidebarGroup>
            <SidebarGroupContent className="flex justify-center">
              <SidebarRecentsPopover
                items={recentChats}
                currentChatId={currentChatId}
                title={t("sidebar.recentChats")}
                emptyLabel={t("sidebar.noChats")}
                onSelect={(id) =>
                  void navigate({ to: "/chat/$id", params: { id } })
                }
              />
            </SidebarGroupContent>
          </SidebarGroup>
        ) : null}

        {sidebarView === "chat" && !isCollapsed ? (
          <SidebarGroup className="min-h-0 flex-1">
            <SidebarGroupLabel>{t("sidebar.recentChats")}</SidebarGroupLabel>
            <SidebarGroupContent className="min-h-0 flex-1">
              <ScrollArea className="h-full">
                {isLoading && !chats.length ? (
                  <p className="px-2 py-4 text-center text-sm text-muted-foreground">
                    {t("app.loading")}
                  </p>
                ) : !chats.length ? (
                  <p className="px-2 py-4 text-center text-sm text-muted-foreground">
                    {t("sidebar.noChats")}
                  </p>
                ) : (
                  <div className="space-y-4">
                    {visibleGroups.map((group) => (
                      <div key={group.id}>
                        <div className="px-2 pt-3 pb-1.5 text-[11px] font-semibold tracking-widest text-muted-foreground/60 uppercase">
                          {groupLabel(group)}
                        </div>
                        <div className="space-y-0.5">
                          {group.items.map((item) => (
                            <div key={item.id} className="group/item relative">
                              <Link
                                to="/chat/$id"
                                params={{ id: item.id }}
                                className="flex items-center gap-2 rounded-lg px-2.5 py-2 text-sm transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground"
                                activeProps={{
                                  className:
                                    "bg-foreground font-medium text-background shadow-sm hover:bg-foreground hover:text-background",
                                }}
                              >
                                {item.kind === "task" ? (
                                  <ZapIcon
                                    className={
                                      taskStatusByChat.get(item.id) ===
                                      "running"
                                        ? "size-3.5 shrink-0 animate-pulse text-amber-500"
                                        : "size-3.5 shrink-0 opacity-70"
                                    }
                                  />
                                ) : item.kind === "agent_home" ? (
                                  <BotIcon className="size-3.5 shrink-0 opacity-70" />
                                ) : null}
                                <span className="truncate">{item.label}</span>
                              </Link>
                              <DropdownMenu>
                                <DropdownMenuTrigger
                                  render={
                                    <Button
                                      variant="ghost"
                                      size="icon"
                                      aria-label={t("sidebar.actions")}
                                      className="absolute top-1/2 right-1 size-6 -translate-y-1/2 opacity-0 transition-opacity group-hover/item:opacity-100 data-[popup-open]:opacity-100"
                                    />
                                  }
                                >
                                  <MoreHorizontalIcon className="size-3" />
                                  <span className="sr-only">
                                    {t("sidebar.actions")}
                                  </span>
                                </DropdownMenuTrigger>
                                <DropdownMenuContent align="end">
                                  <DropdownMenuItem
                                    onClick={() => {
                                      setChatToRename(item.id);
                                      setRenameValue(
                                        item.label === "Untitled"
                                          ? ""
                                          : item.label,
                                      );
                                    }}
                                  >
                                    <PencilIcon className="mr-2 size-3.5" />
                                    {t("sidebar.rename")}
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    disabled={regeneratingTitleId === item.id}
                                    onClick={() => void regenerateTitle(item)}
                                  >
                                    {regeneratingTitleId === item.id ? (
                                      <Loader2Icon className="mr-2 size-3.5 animate-spin" />
                                    ) : (
                                      <RefreshCwIcon className="mr-2 size-3.5" />
                                    )}
                                    {t("sidebar.regenerateTitle")}
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    onClick={() => void toggleShare(item)}
                                  >
                                    <Share2Icon className="mr-2 size-3.5" />
                                    {item.visibility === "public"
                                      ? t("chat.unshare")
                                      : t("chat.share")}
                                  </DropdownMenuItem>
                                  <DropdownMenuItem
                                    className="text-destructive focus:text-destructive"
                                    onClick={() => setChatToDelete(item.id)}
                                  >
                                    <Trash2Icon className="mr-2 size-3.5" />
                                    {t("sidebar.delete")}
                                  </DropdownMenuItem>
                                </DropdownMenuContent>
                              </DropdownMenu>
                            </div>
                          ))}
                        </div>
                      </div>
                    ))}
                  </div>
                )}
              </ScrollArea>
            </SidebarGroupContent>
          </SidebarGroup>
        ) : null}
      </SidebarContent>

      <SidebarFooter>
        <UserMenu
          onOpenSettings={() => setSettingsOpen(true)}
          onOpenAdmin={
            isAdmin ? () => void navigate({ to: "/admin" }) : undefined
          }
          spaces={spaces}
          activeSpaceId={activeSpaceId}
          onSelectSpace={selectSpace}
          onOpenSpaceDialog={() => setSpaceDialogOpen(true)}
        />
      </SidebarFooter>

      <CommandPalette open={searchOpen} onOpenChange={setSearchOpen} />
      <SettingsDialog open={settingsOpen} onOpenChange={setSettingsOpen} />

      <Dialog open={spaceDialogOpen} onOpenChange={setSpaceDialogOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("sidebar.activeSpace")}</DialogTitle>
            <DialogDescription>{t("sidebar.spaceHint")}</DialogDescription>
          </DialogHeader>
          <div className="flex items-center gap-2 border-b pb-3">
            <div className="min-w-0 flex-1 space-y-1">
              <Label htmlFor="new-space-name" className="sr-only">
                {t("sidebar.newSpace")}
              </Label>
              <Input
                id="new-space-name"
                value={newSpaceName}
                onChange={(event) => setNewSpaceName(event.target.value)}
                placeholder={t("sidebar.newSpacePlaceholder")}
              />
            </div>
            <Button
              type="button"
              disabled={!newSpaceName.trim()}
              onClick={() => void handleCreateSpace()}
            >
              {t("sidebar.createSpace")}
            </Button>
          </div>
          <div className="space-y-1">
            <button
              type="button"
              onClick={() => selectSpace("")}
              className={
                "flex w-full items-center justify-between rounded-md px-3 py-2 text-left text-sm hover:bg-accent " +
                (activeSpaceId === "" ? "bg-accent font-medium" : "")
              }
            >
              {t("sidebar.noSpace")}
            </button>
            {spaces.map((space) => (
              <div
                key={space.id}
                className={
                  "flex items-center gap-1 rounded-md px-1 hover:bg-accent " +
                  (activeSpaceId === space.id ? "bg-accent" : "")
                }
              >
                <button
                  type="button"
                  onClick={() => selectSpace(space.id)}
                  className="min-w-0 flex-1 truncate px-2 py-2 text-left text-sm font-medium"
                >
                  {space.name}
                </button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  className="shrink-0 text-destructive"
                  aria-label={t("app.delete")}
                  onClick={() => void handleDeleteSpace(space.id)}
                >
                  <Trash2Icon className="size-4" />
                </Button>
              </div>
            ))}
          </div>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={chatToDelete !== null}
        onOpenChange={(open) => !open && setChatToDelete(null)}
        title={t("message.deleteTitle")}
        description={t("message.deleteDescription")}
        confirmLabel={t("app.delete")}
        destructive
        onConfirm={() => void confirmDelete()}
      />

      <ConfirmDialog
        open={chatToRename !== null}
        onOpenChange={(open) => !open && setChatToRename(null)}
        title={t("sidebar.rename")}
        confirmLabel={t("app.save")}
        onConfirm={() => void confirmRename()}
      >
        <input
          value={renameValue}
          onChange={(event) => setRenameValue(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter") {
              event.preventDefault();
              void confirmRename();
            }
          }}
          placeholder={t("sidebar.rename")}
          aria-label={t("sidebar.rename")}
          className="flex h-9 w-full rounded-md border border-input bg-transparent px-3 py-1 text-sm shadow-sm transition-colors placeholder:text-muted-foreground focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
        />
      </ConfirmDialog>
    </Sidebar>
  );
}
