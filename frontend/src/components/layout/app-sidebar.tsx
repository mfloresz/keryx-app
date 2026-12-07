import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import {
  BotIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  FolderIcon,
  MoreHorizontalIcon,
  PencilIcon,
  PlusIcon,
  SearchIcon,
  Share2Icon,
  SparklesIcon,
  StarIcon,
  Trash2Icon,
  ZapIcon,
} from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import {
  AGENT_ICON_MAP,
  getAgentHeaderColor,
} from "#/components/agents/agent-card";
import { CommandPalette } from "#/components/layout/command-palette";
import {
  getSidebarViewDestination,
  resolveInitialSidebarView,
  storeSidebarView,
  type SidebarView,
} from "#/components/layout/sidebar-view";
import { SidebarViewToggle } from "#/components/layout/sidebar-view-toggle";
import { UserMenu } from "#/components/layout/user-menu";
import { SettingsDialog } from "#/components/settings/settings-dialog";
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
  const { t } = useI18n();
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

  const activeSpace = spaces.find((space) => space.id === activeSpaceId);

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

  const agentNameById = React.useMemo(() => {
    const map = new Map<string, string>();
    for (const agent of allAgents) map.set(agent.id, agent.name);
    return map;
  }, [allAgents]);

  const visibleAgents = React.useMemo(
    () =>
      allAgents.filter(
        (agent) => !agent.spaceId || agent.spaceId === activeSpaceId,
      ),
    [allAgents, activeSpaceId],
  );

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

  // The active space filters both chats and agents, so the switcher is
  // shared by the two sidebar views.
  const spaceMenuItem = (
    <SidebarMenuItem>
      <SidebarMenuButton
        onClick={() => setSpaceDialogOpen(true)}
        tooltip={t("sidebar.activeSpace")}
      >
        <FolderIcon className="size-4 opacity-70" />
        <span className="min-w-0 flex-1 truncate">
          {activeSpace ? activeSpace.name : t("sidebar.noSpace")}
        </span>
        <ChevronDownIcon className="size-3.5 shrink-0 opacity-70" />
      </SidebarMenuButton>
    </SidebarMenuItem>
  );

  return (
    <Sidebar collapsible="icon">
      <SidebarHeader>
        <SidebarViewToggle
          value={sidebarView}
          onValueChange={changeSidebarView}
          chatLabel={t("sidebar.chats")}
          agentsLabel={t("sidebar.agents")}
          groupLabel={t("sidebar.viewLabel")}
          collapsed={sidebarState === "collapsed" && !isMobile}
        />
        {sidebarView === "chat" ? (
          <SidebarMenu>
            <SidebarMenuItem>
              <SidebarMenuButton
                size="lg"
                onClick={() => void navigate({ to: "/" })}
                tooltip={t("sidebar.newChat")}
              >
                <PlusIcon className="size-4" />
                <span className="font-medium">{t("sidebar.newChat")}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>
            <SidebarMenuItem>
              <SidebarMenuButton
                onClick={() => setSearchOpen(true)}
                tooltip={t("sidebar.search")}
              >
                <SearchIcon className="size-4" />
                <span>{t("sidebar.search")}</span>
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
                {spaceMenuItem}
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/skills")}
                    onClick={() => void navigate({ to: "/skills" })}
                    tooltip={t("sidebar.skillsPlugins")}
                  >
                    <SparklesIcon className="size-4 opacity-70" />
                    <span>{t("sidebar.skillsPlugins")}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/projects")}
                    onClick={() => void navigate({ to: "/projects" })}
                    tooltip={t("sidebar.projects")}
                  >
                    <FolderIcon className="size-4 opacity-70" />
                    <span>{t("sidebar.projects")}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/favorites")}
                    onClick={() => void navigate({ to: "/favorites" })}
                    tooltip={t("sidebar.favorites")}
                  >
                    <StarIcon className="size-4 opacity-70" />
                    <span>{t("sidebar.favorites")}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        ) : (
          <SidebarGroup>
            <SidebarGroupContent>
              <SidebarMenu>
                {spaceMenuItem}
                <SidebarMenuItem>
                  <SidebarMenuButton
                    isActive={pathname.startsWith("/agents")}
                    onClick={() => void navigate({ to: "/agents" })}
                    tooltip={t("sidebar.manageAgents")}
                  >
                    <BotIcon className="size-4 opacity-70" />
                    <span>{t("sidebar.manageAgents")}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              </SidebarMenu>
            </SidebarGroupContent>
          </SidebarGroup>
        )}

        {sidebarView === "agents" ? (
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

        {sidebarView === "chat" ? (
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
                                  <span className="sr-only">Actions</span>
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
          <div className="flex items-center gap-2 border-t pt-3">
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
