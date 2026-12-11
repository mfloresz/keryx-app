import * as React from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";

import { AgentCard } from "#/components/agents/agent-card";
import { Button } from "#/components/ui/button";
import { ConfirmDialog } from "#/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "#/components/ui/dialog";
import { Tabs, TabsList, TabsTrigger } from "#/components/ui/tabs";
import { useI18n } from "#/i18n";
import { useAgentsStore, type Agent } from "#/stores/agents";
import { listAllTasks, openAgentHomeChat } from "#/services/tasks";
import {
  createBotGroup,
  deleteBotGroup,
  getActiveSpaceId,
  listBotGroups,
  type BotGroup,
} from "#/services/workspaces";
import { Input } from "#/components/ui/input";
import { AgentDefaultsDialog } from "#/components/agents/agent-defaults-dialog";
import { apiFetch } from "#/services/http";
import { Label } from "#/components/ui/label";
import { toast } from "sonner";

export const Route = createFileRoute("/agents/")({
  component: AgentsPage,
});

function AgentsPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { all, mine, isLoading, fetchAgents, deleteAgent, archiveAgent } =
    useAgentsStore();

  const [tab, setTab] = React.useState<"all" | "mine">("all");
  const [defaultsOpen, setDefaultsOpen] = React.useState(false);
  const importInputRef = React.useRef<HTMLInputElement>(null);

  async function handleArchiveToggle(agent: Agent) {
    try {
      await archiveAgent(agent.id, !agent.archived);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.archiveFailedWithStatus", { status: "" }),
      );
    }
  }

  async function handleImportPackage(fileList: FileList | null) {
    const file = fileList?.[0];
    if (!file) return;
    try {
      const pkg = JSON.parse(await file.text());
      const res = await apiFetch("/api/agents/import-package", {
        method: "POST",
        body: JSON.stringify({ package: pkg }),
      });
      if (!res.ok) throw new Error("import failed");
      await fetchAgents();
      toast.success(t("agents.saved"));
    } catch (err) {
      toast.error(err instanceof Error ? err.message : t("agents.createFailed"));
    }
  }
  const [preview, setPreview] = React.useState<Agent | null>(null);
  const [agentToDelete, setAgentToDelete] = React.useState<Agent | null>(null);
  const [isDeleting, setIsDeleting] = React.useState(false);
  const [runningByAgent, setRunningByAgent] = React.useState<
    Map<string, number>
  >(new Map());

  // Every agent belongs to the caller; only the principal is undeletable.
  function canManage(agent: Agent): boolean {
    return !agent.isPrincipal;
  }

  async function confirmDelete() {
    if (!agentToDelete) return;
    setIsDeleting(true);
    try {
      await deleteAgent(agentToDelete.id);
      setAgentToDelete(null);
    } finally {
      setIsDeleting(false);
    }
  }

  React.useEffect(() => {
    void fetchAgents();
  }, [fetchAgents]);

  React.useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const tasks = await listAllTasks();
        if (cancelled) return;
        const counts = new Map<string, number>();
        for (const task of tasks) {
          if (task.status === "running" || task.status === "queued") {
            counts.set(task.agentId, (counts.get(task.agentId) ?? 0) + 1);
          }
        }
        setRunningByAgent(counts);
      } catch {
        // Badges are decorative; ignore failures.
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const archivedAgents = React.useMemo(
    () => all.filter((a) => a.archived),
    [all],
  );
  const displayed = (tab === "mine" ? mine : all).filter((a) => !a.archived);

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
      <div className="flex flex-1 flex-col overflow-y-auto">
        <div className="mx-auto w-full max-w-6xl px-4 py-6 sm:px-6 lg:px-8">
          <div className="flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between">
            <div>
              <h1 className="text-xl font-semibold tracking-tight">
                {t("agents.title")}
              </h1>
              <p className="mt-1 text-sm text-muted-foreground">
                {t("agents.subtitle")}
              </p>
            </div>
            <div className="flex shrink-0 gap-2">
              <Button
                variant="outline"
                className="rounded-full px-4"
                onClick={() => setDefaultsOpen(true)}
              >
                {t("agents.defaults")}
              </Button>
              <Button
                variant="outline"
                className="rounded-full px-4"
                onClick={() => importInputRef.current?.click()}
              >
                {t("agents.importPackage")}
              </Button>
              <input
                ref={importInputRef}
                type="file"
                accept="application/json,.json"
                className="sr-only"
                onChange={(event) => {
                  void handleImportPackage(event.target.files);
                  event.target.value = "";
                }}
              />
              <Button
                className="rounded-full px-5"
                onClick={() => void navigate({ to: "/agents/new" })}
              >
                {t("agents.create")}
              </Button>
            </div>
          </div>

          <div className="mt-6">
            <Tabs
              value={tab}
              onValueChange={(value) => setTab(value as "all" | "mine")}
            >
              <TabsList className="h-auto gap-2 bg-transparent p-0">
                <TabsTrigger
                  value="all"
                  className="rounded-full bg-muted px-4 py-1.5 text-sm data-active:bg-foreground data-active:text-background data-active:shadow-sm"
                >
                  {t("agents.tabsAll")}
                </TabsTrigger>
                <TabsTrigger
                  value="mine"
                  className="rounded-full bg-muted px-4 py-1.5 text-sm data-active:bg-foreground data-active:text-background data-active:shadow-sm"
                >
                  {t("agents.tabsMine")}
                </TabsTrigger>
              </TabsList>
            </Tabs>
          </div>

          {isLoading && all.length === 0 ? (
            <div className="mt-8 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              {Array.from({ length: 6 }).map((_, index) => (
                <div
                  key={index}
                  className="h-52 animate-pulse rounded-xl border bg-muted/50"
                />
              ))}
            </div>
          ) : displayed.length === 0 ? (
            <div className="mt-16 flex flex-col items-center justify-center text-center">
              <div className="max-w-sm space-y-2">
                <h3 className="text-base font-medium">
                  {tab === "all"
                    ? t("agents.emptyTitle")
                    : t("agents.noResults")}
                </h3>
                {tab === "all" ? (
                  <>
                    <p className="text-sm text-muted-foreground">
                      {t("agents.emptyDescription")}
                    </p>
                    <Button
                      className="mt-4"
                      onClick={() => void navigate({ to: "/agents/new" })}
                    >
                      {t("agents.create")}
                    </Button>
                  </>
                ) : null}
              </div>
            </div>
          ) : (
            <div className="mt-6 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
              {displayed.map((agent) => (
                <AgentCard
                  key={agent.id + ":" + agent.source}
                  agent={agent}
                  onSelect={setPreview}
                  onDelete={canManage(agent) ? setAgentToDelete : undefined}
                  onArchive={
                    agent.isPrincipal ? undefined : handleArchiveToggle
                  }
                  runningTasks={runningByAgent.get(agent.id) ?? 0}
                />
              ))}
            </div>
          )}

          {archivedAgents.length > 0 ? (
            <div className="mt-10">
              <h2 className="text-sm font-medium text-muted-foreground">
                {t("agents.archivedTitle")}
              </h2>
              <div className="mt-4 grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
                {archivedAgents.map((agent) => (
                  <AgentCard
                    key={agent.id + ":" + agent.source}
                    agent={agent}
                    onSelect={setPreview}
                    onArchive={handleArchiveToggle}
                    runningTasks={0}
                  />
                ))}
              </div>
            </div>
          ) : null}

          <GroupsSection agents={all.filter((a) => !a.archived)} />

          <AgentDefaultsDialog open={defaultsOpen} onOpenChange={setDefaultsOpen} />
        </div>
      </div>

      <Dialog open={preview !== null} onOpenChange={(open) => !open && setPreview(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{preview?.name}</DialogTitle>
            <DialogDescription>
              {preview?.description || t("agents.emptyDescription")}
            </DialogDescription>
          </DialogHeader>
          {preview?.systemPrompt ? (
            <pre className="max-h-64 overflow-auto rounded-md border bg-muted/40 p-3 text-xs whitespace-pre-wrap">
              {preview.systemPrompt}
            </pre>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setPreview(null)}>
              {t("app.cancel")}
            </Button>
            <Button
              variant="outline"
              onClick={() => {
                if (!preview) return;
                setPreview(null);
                void navigate({
                  to: "/agents/$id",
                  params: { id: preview.id },
                });
              }}
            >
              {t("agents.tasks.title")}
            </Button>
            <Button
              onClick={() => {
                if (!preview) return;
                const agentId = preview.id;
                setPreview(null);
                void (async () => {
                  try {
                    const { chatId } = await openAgentHomeChat(agentId);
                    void navigate({
                      to: "/chat/$id",
                      params: { id: chatId },
                    });
                  } catch {
                    void navigate({
                      to: "/agents/$id",
                      params: { id: agentId },
                    });
                  }
                })();
              }}
            >
              {t("agents.preview")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={agentToDelete !== null}
        onOpenChange={(open) => {
          if (!open && !isDeleting) setAgentToDelete(null);
        }}
        title={t("agents.deleteTitle")}
        description={t("agents.deleteDescription")}
        confirmLabel={isDeleting ? t("app.loading") : t("app.delete")}
        cancelLabel={t("app.cancel")}
        destructive
        onConfirm={() => void confirmDelete()}
      />
    </div>
  );
}

/**
 * Bot groups (master + members): the master coordinates the conversation
 * and delegates subtasks to members.
 */
function GroupsSection({ agents }: { agents: Agent[] }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const [groups, setGroups] = React.useState<BotGroup[] | null>(null);
  const [name, setName] = React.useState("");
  const [masterId, setMasterId] = React.useState("");
  const [members, setMembers] = React.useState<Set<string>>(new Set());
  const [busy, setBusy] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      setGroups(await listBotGroups());
    } catch {
      setGroups([]);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  React.useEffect(() => {
    if (!masterId && agents.length > 0) setMasterId(agents[0].id);
  }, [agents, masterId]);

  const agentName = React.useCallback(
    (id: string) => agents.find((a) => a.id === id)?.name ?? id,
    [agents],
  );

  function toggleMember(id: string) {
    setMembers((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }

  async function handleCreate() {
    if (!name.trim() || !masterId || busy) return;
    setBusy(true);
    try {
      const group = await createBotGroup({
        name: name.trim(),
        masterAgentId: masterId,
        memberAgentIds: [...members].filter((id) => id !== masterId),
        spaceId: getActiveSpaceId() || undefined,
      });
      setName("");
      setMembers(new Set());
      setGroups((current) => [group, ...(current ?? [])]);
      if (group.chatId) {
        void navigate({ to: "/chat/$id", params: { id: group.chatId } });
      }
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.groups.createFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  async function handleDelete(group: BotGroup) {
    try {
      await deleteBotGroup(group.id);
      setGroups((current) => (current ?? []).filter((g) => g.id !== group.id));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.groups.deleteFailed"),
      );
    }
  }

  const selectClass =
    "h-9 rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring";

  return (
    <section className="mt-10 space-y-3">
      <div>
        <h2 className="text-lg font-semibold tracking-tight">
          {t("agents.groups.title")}
        </h2>
        <p className="mt-1 text-sm text-muted-foreground">
          {t("agents.groups.description")}
        </p>
      </div>

      <div className="space-y-3 rounded-xl border p-4">
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="group-name">{t("agents.groups.name")}</Label>
            <Input
              id="group-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t("agents.groups.namePlaceholder")}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="group-master">{t("agents.groups.master")}</Label>
            <select
              id="group-master"
              value={masterId}
              onChange={(event) => setMasterId(event.target.value)}
              className={selectClass + " w-full"}
            >
              {agents.map((agent) => (
                <option key={agent.id} value={agent.id}>
                  {agent.name}
                </option>
              ))}
            </select>
          </div>
        </div>
        <div className="space-y-1.5">
          <Label>{t("agents.groups.members")}</Label>
          <div className="flex flex-wrap gap-1.5">
            {agents
              .filter((agent) => agent.id !== masterId)
              .map((agent) => {
                const active = members.has(agent.id);
                return (
                  <button
                    key={agent.id}
                    type="button"
                    aria-pressed={active}
                    onClick={() => toggleMember(agent.id)}
                    className={
                      "rounded-full border px-2.5 py-1 text-xs transition-colors " +
                      (active ? "bg-foreground text-background" : "hover:bg-accent")
                    }
                  >
                    {agent.name}
                  </button>
                );
              })}
          </div>
        </div>
        <Button
          type="button"
          disabled={busy || !name.trim() || !masterId}
          onClick={() => void handleCreate()}
        >
          {busy ? t("app.loading") : t("agents.groups.create")}
        </Button>
      </div>

      {groups === null ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : groups.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("agents.groups.empty")}</p>
      ) : (
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {groups.map((group) => (
            <div
              key={group.id}
              className="flex flex-col gap-1 rounded-xl border bg-card p-4 shadow-sm"
            >
              <p className="truncate font-medium">{group.name}</p>
              <p className="text-xs text-muted-foreground">
                {t("agents.groups.masterLabel")}: {agentName(group.masterAgentId)} ·{" "}
                {(group.memberAgentIds?.length ?? 0).toString()}
              </p>
              <div className="mt-auto flex items-center gap-2 pt-2">
                {group.chatId ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() =>
                      void navigate({
                        to: "/chat/$id",
                        params: { id: group.chatId as string },
                      })
                    }
                  >
                    {t("agents.groups.open")}
                  </Button>
                ) : null}
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="text-destructive"
                  onClick={() => void handleDelete(group)}
                >
                  {t("app.delete")}
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}
    </section>
  );
}
