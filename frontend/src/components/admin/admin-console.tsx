import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  BotIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SaveIcon,
  Trash2Icon,
} from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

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
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "#/components/ui/select";
import { Switch } from "#/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "#/components/ui/tabs";
import { Textarea } from "#/components/ui/textarea";
import { useI18n } from "#/i18n";
import {
  createAdminAgent,
  createAdminInvitation,
  createMcpServer,
  deleteAdminAgent,
  deleteAdminInvitation,
  deleteMcpServer,
  deleteProviderKey,
  disconnectMcpOAuth,
  getDailyQuota,
  getMcpOAuthStatus,
  getTelegramConfig,
  deletePromptOverride,
  getModelPresets,
  getPromptOverrides,
  getTitleGenerationPolicy,
  getWebSearchConfig,
  listAdminAgents,
  listAdminInvitations,
  listAdminModels,
  listAdminUsers,
  listMcpServers,
  listProviderKeys,
  sendAdminInvitation,
  setModelPreset,
  setPromptOverride,
  setTitleGenerationPolicy,
  setDailyQuota,
  setTelegramConfig,
  setWebSearchConfig,
  startMcpOAuthLogin,
  testMcpServer,
  updateAdminAgent,
  updateMcpServer,
  updateAdminModel,
  updateAdminUserRole,
  upsertProviderKey,
  type CatalogModel,
  type DailyQuota,
  type TelegramConfig,
  type McpServerInfo,
  type McpServerPayload,
  type GlobalAgent,
  type ModelPreset,
  type PromptOverride,
  type ProviderKey,
  type TitleGenerationPolicy,
  type WebSearchConfig,
} from "#/services/admin-api";

type AdminTab = "access" | "connections" | "models" | "behavior";

const PROMPT_TAGS = ["{username}", "{date}", "{datetime}", "{language}"];

export function AdminConsole() {
  const { t } = useI18n();
  const queryClient = useQueryClient();
  const [tab, setTab] = React.useState<AdminTab>("access");

  const users = useQuery({
    queryKey: ["admin", "users"],
    queryFn: listAdminUsers,
  });
  const invitations = useQuery({
    queryKey: ["admin", "invitations"],
    queryFn: listAdminInvitations,
  });
  const models = useQuery({
    queryKey: ["admin", "models"],
    queryFn: listAdminModels,
  });
  const providerKeys = useQuery({
    queryKey: ["admin", "provider-keys"],
    queryFn: listProviderKeys,
  });
  const webSearch = useQuery({
    queryKey: ["admin", "web-search"],
    queryFn: getWebSearchConfig,
  });
  const titlePolicy = useQuery({
    queryKey: ["admin", "title-policy"],
    queryFn: getTitleGenerationPolicy,
  });
  const modelPresets = useQuery({
    queryKey: ["admin", "model-presets"],
    queryFn: getModelPresets,
  });
  const prompts = useQuery({
    queryKey: ["admin", "prompts"],
    queryFn: getPromptOverrides,
  });
  const telegramCfg = useQuery({
    queryKey: ["admin", "telegram-config"],
    queryFn: getTelegramConfig,
  });
  const dailyQuota = useQuery({
    queryKey: ["admin", "daily-quota"],
    queryFn: getDailyQuota,
  });
  const mcpServers = useQuery({
    queryKey: ["admin", "mcp-servers"],
    queryFn: listMcpServers,
  });
  const globalAgents = useQuery({
    queryKey: ["admin", "agents"],
    queryFn: listAdminAgents,
  });

  const isLoading =
    users.isLoading ||
    invitations.isLoading ||
    models.isLoading ||
    providerKeys.isLoading;

  const adminCount = (users.data ?? []).filter(
    (u) => u.role === "admin",
  ).length;

  /** Invalidates the given query keys, e.g. invalidate([["admin", "users"]]). */
  async function invalidate(keys: string[][]) {
    for (const key of keys) {
      await queryClient.invalidateQueries({ queryKey: key });
    }
  }

  return (
    <Tabs value={tab} onValueChange={(value) => setTab(value as AdminTab)}>
      <TabsList>
        <TabsTrigger value="access">{t("admin.dashboard.users")}</TabsTrigger>
        <TabsTrigger value="connections">
          {t("admin.connections.title")}
        </TabsTrigger>
        <TabsTrigger value="models">{t("admin.dashboard.models")}</TabsTrigger>
        <TabsTrigger value="behavior">{t("admin.behavior.title")}</TabsTrigger>
      </TabsList>

      {/* ---- Access: users + invitations ---- */}
      <TabsContent value="access" className="mt-4 space-y-6">
        <section className="space-y-3">
          <div>
            <h2 className="font-medium">{t("admin.dashboard.users")}</h2>
            <p className="text-sm text-muted-foreground">
              {t("admin.dashboard.usersDescription")}
            </p>
          </div>
          {isLoading ? (
            <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
          ) : (
            <div className="divide-y rounded-lg border">
              {(users.data ?? []).map((user) => (
                <div
                  key={user.id}
                  className="flex items-center justify-between gap-4 px-4 py-3"
                >
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium">
                      {user.name || user.email}
                    </p>
                    <p className="truncate text-xs text-muted-foreground">
                      {user.email}
                    </p>
                  </div>
                  <Select
                    items={{
                      user: t("admin.shared.roleUser"),
                      admin: t("admin.shared.roleAdmin"),
                    }}
                    value={user.role}
                    onValueChange={async (value) => {
                      try {
                        await updateAdminUserRole(user.id, String(value));
                        await invalidate([["admin", "users"]]);
                      } catch (err) {
                        toast.error(
                          err instanceof Error
                            ? err.message
                            : t("admin.shared.loadError"),
                        );
                      }
                    }}
                    disabled={user.role === "admin" && adminCount === 1}
                  >
                    <SelectTrigger size="sm" className="w-32">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="user">
                        {t("admin.shared.roleUser")}
                      </SelectItem>
                      <SelectItem value="admin">
                        {t("admin.shared.roleAdmin")}
                      </SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              ))}
            </div>
          )}
        </section>

        <InvitationsCard
          invitations={invitations.data ?? []}
          isLoading={invitations.isLoading}
          onChanged={() => invalidate([["admin", "invitations"]])}
        />
      </TabsContent>

      {/* ---- Connections: provider keys + web search ---- */}
      <TabsContent value="connections" className="mt-4 space-y-6">
        <ProviderKeysCard
          keys={providerKeys.data ?? []}
          isLoading={providerKeys.isLoading}
          onChanged={() => invalidate([["admin", "provider-keys"]])}
        />
        <WebSearchCard
          config={webSearch.data}
          isLoading={webSearch.isLoading}
          onChanged={() => invalidate([["admin", "web-search"]])}
        />
        <McpServersCard
          servers={mcpServers.data ?? []}
          isLoading={mcpServers.isLoading}
          onChanged={() => invalidate([["admin", "mcp-servers"]])}
        />
        <DailyQuotaCard
          quota={dailyQuota.data}
          isLoading={dailyQuota.isLoading}
          onChanged={() => invalidate([["admin", "daily-quota"]])}
        />
        <TelegramCard
          config={telegramCfg.data}
          isLoading={telegramCfg.isLoading}
          agents={globalAgents.data ?? []}
          onChanged={() => invalidate([["admin", "telegram-config"]])}
        />
      </TabsContent>

      {/* ---- Models: title policy, presets, catalog ---- */}
      <TabsContent value="models" className="mt-4 space-y-6">
        <TitlePolicyCard
          policy={titlePolicy.data?.policy}
          catalog={titlePolicy.data?.catalog ?? []}
          isLoading={titlePolicy.isLoading}
          onChanged={() => invalidate([["admin", "title-policy"]])}
        />
        <ModelPresetsCard
          presets={modelPresets.data?.presets ?? []}
          catalog={modelPresets.data?.catalog ?? []}
          isLoading={modelPresets.isLoading}
          onChanged={() => invalidate([["admin", "model-presets"]])}
        />
        <section className="space-y-3">
          <div>
            <h2 className="font-medium">{t("admin.models.title")}</h2>
            <p className="text-sm text-muted-foreground">
              {t("admin.dashboard.modelsDescription")}
            </p>
          </div>
          {models.isLoading ? (
            <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
          ) : (
            <div className="divide-y rounded-lg border">
              {(models.data ?? []).map((model) => (
                <div
                  key={model.id}
                  className="flex items-center justify-between gap-4 px-4 py-3"
                >
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium">
                      {model.displayName || model.id}
                    </p>
                    <p className="truncate text-xs text-muted-foreground">
                      {model.provider} · {model.id}
                    </p>
                  </div>
                  <Switch
                    checked={model.enabled}
                    aria-label={t("admin.models.enabledForUserColumn")}
                    onCheckedChange={async (checked) => {
                      try {
                        await updateAdminModel(model.id, checked);
                        await invalidate([["admin", "models"]]);
                      } catch (err) {
                        toast.error(
                          err instanceof Error
                            ? err.message
                            : t("admin.shared.loadError"),
                        );
                      }
                    }}
                  />
                </div>
              ))}
            </div>
          )}
        </section>
      </TabsContent>

      {/* ---- Behavior: prompts + global agents ---- */}
      <TabsContent value="behavior" className="mt-4 space-y-6">
        <PromptsCard
          prompts={prompts.data}
          isLoading={prompts.isLoading}
          onChanged={() => invalidate([["admin", "prompts"]])}
        />
        <GlobalAgentsCard
          agents={globalAgents.data ?? []}
          isLoading={globalAgents.isLoading}
          onChanged={() => invalidate([["admin", "agents"]])}
        />
      </TabsContent>
    </Tabs>
  );
}

// ---------------------------------------------------------------------------
// Invitations
// ---------------------------------------------------------------------------

function InvitationsCard({
  invitations,
  isLoading,
  onChanged,
}: {
  invitations: import("#/services/admin-api").AdminInvitation[];
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [open, setOpen] = React.useState(false);
  const [email, setEmail] = React.useState("");
  const [role, setRole] = React.useState("user");
  const [error, setError] = React.useState("");
  const [isCreating, setIsCreating] = React.useState(false);
  const [createdLink, setCreatedLink] = React.useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = React.useState<string | null>(null);

  async function handleCreate() {
    const trimmed = email.trim();
    if (!trimmed) {
      setError(t("admin.invitations.emailRequired"));
      return;
    }
    if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmed)) {
      setError(t("admin.invitations.emailInvalid"));
      return;
    }
    setIsCreating(true);
    setError("");
    try {
      const result = await createAdminInvitation(trimmed, role);
      const link =
        result.url ?? `${window.location.origin}/invite/${result.token ?? ""}`;
      setCreatedLink(link);
      setCreatedToken(result.token ?? null);
      await onChanged();
      toast.success(t("admin.invitations.createSuccess"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.invitations.createError"),
      );
    } finally {
      setIsCreating(false);
    }
  }

  async function handleSend() {
    if (!createdToken) return;
    try {
      await sendAdminInvitation(email.trim(), createdToken);
      toast.success(t("admin.invitations.sendSuccess"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.invitations.sendError"),
      );
    }
  }

  return (
    <section className="space-y-3">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="font-medium">{t("admin.dashboard.invitations")}</h2>
          <p className="text-sm text-muted-foreground">
            {t("admin.dashboard.invitationsDescription")}
          </p>
        </div>
        <Button
          onClick={() => {
            setEmail("");
            setRole("user");
            setError("");
            setCreatedLink(null);
            setOpen(true);
          }}
        >
          {t("admin.invitations.createButton")}
        </Button>
      </div>

      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : invitations.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("admin.invitations.noInvitations")}
        </p>
      ) : (
        <div className="divide-y rounded-lg border">
          {invitations.map((invitation) => (
            <div
              key={invitation.id}
              className="flex items-center justify-between gap-4 px-4 py-3"
            >
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">
                  {invitation.email}
                </p>
                <p className="text-xs text-muted-foreground">
                  {invitation.role} ·{" "}
                  {invitation.usedAt
                    ? t("admin.invitations.statusUsed")
                    : t("admin.invitations.statusPending")}
                </p>
              </div>
              <Button
                variant="ghost"
                size="sm"
                className="text-destructive"
                onClick={() => setDeleteTarget(invitation.id)}
              >
                {t("sidebar.delete")}
              </Button>
            </div>
          ))}
        </div>
      )}

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("admin.invitations.createTitle")}</DialogTitle>
            <DialogDescription>
              {t("admin.invitations.singleUseDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="invite-email">
                {t("admin.invitations.email")}
              </Label>
              <Input
                id="invite-email"
                type="email"
                value={email}
                aria-invalid={Boolean(error)}
                onChange={(event) => setEmail(event.target.value)}
              />
              {error ? (
                <p className="text-xs text-destructive">{error}</p>
              ) : null}
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="invite-role">{t("admin.invitations.role")}</Label>
              <Select
                items={{
                  user: t("admin.shared.roleUser"),
                  admin: t("admin.shared.roleAdmin"),
                }}
                value={role}
                onValueChange={(v) => setRole(String(v))}
              >
                <SelectTrigger id="invite-role" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="user">
                    {t("admin.shared.roleUser")}
                  </SelectItem>
                  <SelectItem value="admin">
                    {t("admin.shared.roleAdmin")}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            {createdLink ? (
              <div className="space-y-1.5">
                <Label>Link</Label>
                <div className="flex gap-2">
                  <Input readOnly value={createdLink} />
                  <Button
                    variant="outline"
                    onClick={() => {
                      void navigator.clipboard.writeText(createdLink);
                      toast.success(t("admin.invitations.copySuccess"));
                    }}
                  >
                    {t("admin.invitations.copyLink")}
                  </Button>
                </div>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => void handleSend()}
                >
                  {t("admin.invitations.sendButton")}
                </Button>
              </div>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setOpen(false)}>
              {t("app.cancel")}
            </Button>
            <Button disabled={isCreating} onClick={() => void handleCreate()}>
              {isCreating
                ? t("admin.invitations.creating")
                : t("admin.invitations.createButton")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t("admin.invitations.title")}
        confirmLabel={t("app.delete")}
        destructive
        onConfirm={async () => {
          const id = deleteTarget;
          setDeleteTarget(null);
          if (!id) return;
          try {
            await deleteAdminInvitation(id);
            await onChanged();
            toast.success(t("admin.invitations.deleteSuccess"));
          } catch (err) {
            toast.error(
              err instanceof Error
                ? err.message
                : t("admin.invitations.deleteError"),
            );
          }
        }}
      />
    </section>
  );
}

// ---------------------------------------------------------------------------
// Provider keys
// ---------------------------------------------------------------------------

function ProviderKeysCard({
  keys,
  isLoading,
  onChanged,
}: {
  keys: ProviderKey[];
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [target, setTarget] = React.useState<ProviderKey | null>(null);
  const [apiKey, setApiKey] = React.useState("");
  const [isSaving, setIsSaving] = React.useState(false);

  async function handleSave() {
    if (!target) return;
    setIsSaving(true);
    try {
      await upsertProviderKey(target.provider, apiKey.trim());
      setTarget(null);
      setApiKey("");
      await onChanged();
      toast.success(t("admin.connections.saved"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3">
      <div>
        <h2 className="font-medium">{t("admin.connections.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.connections.description")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="divide-y rounded-lg border">
          {keys.map((key) => (
            <div
              key={key.provider}
              className="flex items-center justify-between gap-4 px-4 py-3"
            >
              <div className="min-w-0">
                <p className="truncate text-sm font-medium">{key.label}</p>
                <p className="text-xs text-muted-foreground">
                  {key.configured
                    ? `${t("admin.connections.configured")}${
                        key.updatedAt
                          ? ` · ${t("admin.connections.updatedAt", {
                              date: new Date(key.updatedAt).toLocaleString(),
                            })}`
                          : ""
                      }`
                    : t("admin.connections.notConfigured")}
                </p>
              </div>
              <div className="flex gap-2">
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => {
                    setTarget(key);
                    setApiKey("");
                  }}
                >
                  {key.configured
                    ? t("admin.connections.update")
                    : t("admin.connections.saveKey")}
                </Button>
                {key.configured ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    className="text-destructive"
                    onClick={async () => {
                      try {
                        await deleteProviderKey(key.provider);
                        await onChanged();
                      } catch (err) {
                        toast.error(
                          err instanceof Error
                            ? err.message
                            : t("admin.shared.loadError"),
                        );
                      }
                    }}
                  >
                    {t("admin.connections.deleteKey")}
                  </Button>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      )}

      <Dialog
        open={target !== null}
        onOpenChange={(open) => !open && setTarget(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("admin.connections.setKey")}</DialogTitle>
            <DialogDescription>
              {target?.label} — {t("admin.connections.keyNeverShown")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-1.5">
            <Label htmlFor="provider-key">API Key</Label>
            <Input
              id="provider-key"
              type="password"
              value={apiKey}
              onChange={(event) => setApiKey(event.target.value)}
            />
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setTarget(null)}>
              {t("app.cancel")}
            </Button>
            <Button
              disabled={isSaving || !apiKey.trim()}
              onClick={() => void handleSave()}
            >
              {t("admin.connections.saveKey")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </section>
  );
}

// ---------------------------------------------------------------------------
// Web search
// ---------------------------------------------------------------------------

function WebSearchCard({
  config,
  isLoading,
  onChanged,
}: {
  config: WebSearchConfig | undefined;
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [apiKey, setApiKey] = React.useState("");
  const [enabled, setEnabled] = React.useState(false);
  const [isSaving, setIsSaving] = React.useState(false);
  const [dirty, setDirty] = React.useState(false);

  React.useEffect(() => {
    if (config && !dirty) setEnabled(config.enabled);
  }, [config, dirty]);

  async function handleSave() {
    setIsSaving(true);
    try {
      await setWebSearchConfig(apiKey.trim(), enabled);
      setApiKey("");
      setDirty(false);
      await onChanged();
      toast.success(t("admin.connections.saved"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3">
      <div>
        <h2 className="font-medium">{t("admin.connections.webSearch")}</h2>
        <p className="text-sm text-muted-foreground">
          {config?.configured
            ? t("admin.connections.configured")
            : t("admin.connections.notConfigured")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-3 rounded-lg border p-4">
          <div className="space-y-1.5">
            <Label htmlFor="web-search-key">
              {t("admin.connections.braveKey")}
            </Label>
            <Input
              id="web-search-key"
              type="password"
              value={apiKey}
              placeholder={
                config?.configured
                  ? t("admin.connections.keyNeverShown")
                  : undefined
              }
              onChange={(event) => {
                setApiKey(event.target.value);
                setDirty(true);
              }}
            />
          </div>
          <label className="flex items-center gap-2 text-sm">
            <Switch
              checked={enabled}
              onCheckedChange={(checked) => {
                setEnabled(checked);
                setDirty(true);
              }}
            />
            {t("admin.connections.enableWebSearch")}
          </label>
          <Button
            size="sm"
            disabled={!dirty || isSaving}
            onClick={() => void handleSave()}
          >
            {t("app.save")}
          </Button>
        </div>
      )}
    </section>
  );
}

// ---------------------------------------------------------------------------
// Title generation policy
// ---------------------------------------------------------------------------

function TitlePolicyCard({
  policy,
  catalog,
  isLoading,
  onChanged,
}: {
  policy: TitleGenerationPolicy | undefined;
  catalog: CatalogModel[];
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [mode, setMode] =
    React.useState<TitleGenerationPolicy["mode"]>("chat_model");
  const [modelId, setModelId] = React.useState("");
  const [isSaving, setIsSaving] = React.useState(false);
  const [dirty, setDirty] = React.useState(false);

  React.useEffect(() => {
    if (policy && !dirty) {
      setMode(policy.mode);
      setModelId(policy.modelId ?? "");
    }
  }, [policy, dirty]);

  async function handleSave() {
    setIsSaving(true);
    try {
      await setTitleGenerationPolicy(mode, modelId);
      setDirty(false);
      await onChanged();
      toast.success(t("app.save"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3">
      <div>
        <h2 className="font-medium">{t("admin.models.titleGeneration")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.models.titleGenerationDescription")}
        </p>
      </div>
      {isLoading || !policy ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-3 rounded-lg border p-4">
          <label className="flex items-center gap-2 text-sm">
            <input
              type="radio"
              name="title-mode"
              checked={mode === "chat_model"}
              onChange={() => {
                setMode("chat_model");
                setDirty(true);
              }}
            />
            {t("admin.models.useChatModel")}
          </label>
          <label className="flex items-center gap-2 text-sm">
            <input
              type="radio"
              name="title-mode"
              checked={mode === "custom"}
              onChange={() => {
                setMode("custom");
                setDirty(true);
              }}
            />
            {t("admin.models.useDedicatedModel")}
          </label>
          {mode === "custom" ? (
            <Select
              items={Object.fromEntries(
                catalog.map((model) => [
                  model.id,
                  `${model.displayName} · ${model.provider}`,
                ]),
              )}
              value={modelId}
              onValueChange={(value) => {
                setModelId(String(value));
                setDirty(true);
              }}
            >
              <SelectTrigger className="w-full">
                <SelectValue placeholder={t("admin.models.chooseModel")} />
              </SelectTrigger>
              <SelectContent>
                {catalog.map((model) => (
                  <SelectItem key={model.id} value={model.id}>
                    {model.displayName} · {model.provider}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          ) : null}
          <Button
            size="sm"
            disabled={!dirty || isSaving}
            onClick={() => void handleSave()}
          >
            {t("app.save")}
          </Button>
        </div>
      )}
    </section>
  );
}

// ---------------------------------------------------------------------------
// Model presets
// ---------------------------------------------------------------------------

function ModelPresetsCard({
  presets,
  catalog,
  isLoading,
  onChanged,
}: {
  presets: ModelPreset[];
  catalog: CatalogModel[];
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [drafts, setDrafts] = React.useState<Record<string, string>>({});
  const [isSaving, setIsSaving] = React.useState(false);

  const dirty = Object.keys(drafts).length > 0;

  async function handleSave() {
    setIsSaving(true);
    try {
      for (const [presetId, modelId] of Object.entries(drafts)) {
        await setModelPreset(presetId, modelId);
      }
      setDrafts({});
      await onChanged();
      toast.success(t("app.save"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3">
      <div>
        <h2 className="font-medium">{t("admin.models.modelPresets")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.models.modelPresetsDescription")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-3 rounded-lg border p-4">
          {presets.map((preset) => (
            <div
              key={preset.presetId}
              className="flex items-center justify-between gap-4"
            >
              <span className="text-sm">{preset.label}</span>
              <Select
                items={Object.fromEntries(
                  catalog.map((model) => [
                    model.id,
                    `${model.displayName} · ${model.provider}`,
                  ]),
                )}
                value={drafts[preset.presetId] ?? preset.modelId}
                onValueChange={(value) =>
                  setDrafts((current) => ({
                    ...current,
                    [preset.presetId]: String(value),
                  }))
                }
              >
                <SelectTrigger size="sm" className="w-64">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {catalog.map((model) => (
                    <SelectItem key={model.id} value={model.id}>
                      {model.displayName} · {model.provider}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
          ))}
          <Button
            size="sm"
            disabled={!dirty || isSaving}
            onClick={() => void handleSave()}
          >
            {t("app.save")}
          </Button>
        </div>
      )}
    </section>
  );
}

// ---------------------------------------------------------------------------
// Prompt overrides
// ---------------------------------------------------------------------------

function PromptsCard({
  prompts,
  isLoading,
  onChanged,
}: {
  prompts: { base: PromptOverride; title: PromptOverride } | undefined;
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [drafts, setDrafts] = React.useState<Record<string, string>>({});
  const [isSaving, setIsSaving] = React.useState(false);
  const [resetKey, setResetKey] = React.useState<string | null>(null);

  async function handleSave(key: string) {
    const value = drafts[key];
    if (value === undefined) return;
    setIsSaving(true);
    try {
      await setPromptOverride(key, value);
      setDrafts((current) => {
        const next = { ...current };
        delete next[key];
        return next;
      });
      await onChanged();
      toast.success(t("app.save"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  if (isLoading || !prompts) {
    return (
      <section className="space-y-3">
        <h2 className="font-medium">{t("admin.prompts.title")}</h2>
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      </section>
    );
  }

  const entries: Array<{
    key: string;
    label: string;
    override: PromptOverride;
  }> = [
    { key: "base", label: t("admin.prompts.base"), override: prompts.base },
    {
      key: "title",
      label: t("admin.prompts.titlePrompt"),
      override: prompts.title,
    },
  ];

  return (
    <section className="space-y-4">
      <div>
        <h2 className="font-medium">{t("admin.prompts.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.prompts.description")}
        </p>
      </div>
      {entries.map((entry) => {
        const value = drafts[entry.key] ?? entry.override.prompt;
        const changed = drafts[entry.key] !== undefined;
        return (
          <div key={entry.key} className="space-y-2 rounded-lg border p-4">
            <div className="flex items-center justify-between gap-2">
              <Label>{entry.label}</Label>
              <span className="text-[11px] text-muted-foreground">
                {entry.override.source === "override"
                  ? t("admin.prompts.override")
                  : t("admin.prompts.embedded")}
              </span>
            </div>
            <div className="flex flex-wrap gap-1">
              {PROMPT_TAGS.map((tag) => (
                <button
                  key={tag}
                  type="button"
                  className="rounded border bg-muted px-1.5 py-0.5 font-mono text-[11px] hover:bg-accent"
                  onClick={() =>
                    setDrafts((current) => ({
                      ...current,
                      [entry.key]: (current[entry.key] ?? entry.override.prompt)
                        .replace("{username}", "Test")
                        .replace("{date}", "2026-01-01")
                        .replace("{datetime}", "2026-01-01 12:00")
                        .replace("{language}", "en"),
                    }))
                  }
                >
                  {tag}
                </button>
              ))}
            </div>
            <textarea
              value={value}
              onChange={(event) =>
                setDrafts((current) => ({
                  ...current,
                  [entry.key]: event.target.value,
                }))
              }
              rows={8}
              className="w-full resize-y rounded-md border border-input bg-transparent p-3 font-mono text-xs shadow-sm focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
            />
            <div className="flex items-center gap-2">
              <span className="text-[11px] text-muted-foreground">
                {value.length}/20000
              </span>
              <Button
                size="sm"
                disabled={!changed || isSaving || !value.trim()}
                onClick={() => void handleSave(entry.key)}
              >
                <SaveIcon className="mr-2 size-4" />
                {t("app.save")}
              </Button>
              {entry.override.source === "override" ? (
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setResetKey(entry.key)}
                >
                  <RefreshCwIcon className="mr-2 size-4" />
                  {t("admin.prompts.reset")}
                </Button>
              ) : null}
            </div>
          </div>
        );
      })}

      <ConfirmDialog
        open={resetKey !== null}
        onOpenChange={(open) => !open && setResetKey(null)}
        title={t("admin.prompts.reset")}
        description={t("admin.prompts.resetDescription")}
        confirmLabel={t("admin.prompts.reset")}
        destructive
        onConfirm={async () => {
          const key = resetKey;
          setResetKey(null);
          if (!key) return;
          try {
            await deletePromptOverride(key);
            await onChanged();
          } catch (err) {
            toast.error(
              err instanceof Error ? err.message : t("admin.shared.loadError"),
            );
          }
        }}
      />
    </section>
  );
}

// ---------------------------------------------------------------------------
// Global agents
// ---------------------------------------------------------------------------

function GlobalAgentsCard({
  agents,
  isLoading,
  onChanged,
}: {
  agents: GlobalAgent[];
  isLoading: boolean;
  onChanged: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [editing, setEditing] = React.useState<GlobalAgent | null>(null);
  const [creating, setCreating] = React.useState(false);
  const [deleteTarget, setDeleteTarget] = React.useState<GlobalAgent | null>(
    null,
  );

  return (
    <section className="space-y-3">
      <div className="flex items-start justify-between gap-4">
        <div>
          <h2 className="font-medium">{t("admin.agents.title")}</h2>
          <p className="text-sm text-muted-foreground">
            {t("admin.agents.description")}
          </p>
        </div>
        <Button onClick={() => setCreating(true)}>
          <PlusIcon className="mr-2 size-4" />
          {t("admin.agents.create")}
        </Button>
      </div>

      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : agents.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {t("admin.agents.empty")}
        </p>
      ) : (
        <div className="divide-y rounded-lg border">
          {agents.map((agent) => (
            <div
              key={agent.id + ":" + agent.source}
              className="flex items-center justify-between gap-4 px-4 py-3"
            >
              <div className="flex min-w-0 items-center gap-2">
                <BotIcon className="size-4 shrink-0 text-muted-foreground" />
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">{agent.name}</p>
                  {agent.description ? (
                    <p className="truncate text-xs text-muted-foreground">
                      {agent.description}
                    </p>
                  ) : null}
                </div>
                <span className="shrink-0 text-[11px] text-muted-foreground">
                  {agent.source === "builtin"
                    ? t("agents.byCatalog")
                    : agent.source === "user_custom"
                      ? t("agents.byMe")
                      : t("agents.byGlobal")}
                </span>
              </div>
              <div className="flex shrink-0 gap-1">
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("admin.agents.edit")}
                  onClick={() => setEditing(agent)}
                >
                  <PencilIcon />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("admin.agents.delete")}
                  className="text-destructive"
                  onClick={() => setDeleteTarget(agent)}
                >
                  <Trash2Icon />
                </Button>
              </div>
            </div>
          ))}
        </div>
      )}

      <GlobalAgentDialog
        open={creating || editing !== null}
        agent={editing}
        onOpenChange={(open) => {
          if (!open) {
            setCreating(false);
            setEditing(null);
          }
        }}
        onSaved={async () => {
          setCreating(false);
          setEditing(null);
          await onChanged();
        }}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
        title={t("admin.agents.delete")}
        description={deleteTarget?.name}
        confirmLabel={t("app.delete")}
        destructive
        onConfirm={async () => {
          const target = deleteTarget;
          setDeleteTarget(null);
          if (!target) return;
          try {
            await deleteAdminAgent(target.id);
            await onChanged();
          } catch (err) {
            toast.error(
              err instanceof Error ? err.message : t("admin.shared.loadError"),
            );
          }
        }}
      />
    </section>
  );
}

function GlobalAgentDialog({
  open,
  agent,
  onOpenChange,
  onSaved,
}: {
  open: boolean;
  agent: GlobalAgent | null;
  onOpenChange: (open: boolean) => void;
  onSaved: () => Promise<unknown>;
}) {
  const { t } = useI18n();
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [icon, setIcon] = React.useState("");
  const [systemPrompt, setSystemPrompt] = React.useState("");
  const [isSaving, setIsSaving] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setName(agent?.name ?? "");
    setDescription(agent?.description ?? "");
    setIcon(agent?.icon ?? "");
    setSystemPrompt(agent?.systemPrompt ?? "");
  }, [open, agent]);

  async function handleSave() {
    if (!name.trim() || !systemPrompt.trim()) return;
    setIsSaving(true);
    try {
      if (agent) {
        await updateAdminAgent(agent.id, {
          name: name.trim(),
          description: description.trim(),
          icon: icon.trim(),
          systemPrompt,
        });
      } else {
        await createAdminAgent({
          name: name.trim(),
          description: description.trim(),
          icon: icon.trim(),
          systemPrompt,
        });
      }
      await onSaved();
      toast.success(t("app.save"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.shared.loadError"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>
            {agent ? t("admin.agents.edit") : t("admin.agents.create")}
          </DialogTitle>
        </DialogHeader>
        <div className="space-y-3">
          <div className="space-y-1.5">
            <Label htmlFor="agent-name">Name</Label>
            <Input
              id="agent-name"
              maxLength={80}
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="agent-desc">Description</Label>
            <Input
              id="agent-desc"
              maxLength={300}
              value={description}
              onChange={(event) => setDescription(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="agent-icon">Icon</Label>
            <Input
              id="agent-icon"
              maxLength={40}
              value={icon}
              onChange={(event) => setIcon(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="agent-prompt">System Prompt</Label>
            <textarea
              id="agent-prompt"
              value={systemPrompt}
              onChange={(event) => setSystemPrompt(event.target.value)}
              rows={8}
              className="w-full resize-y rounded-md border border-input bg-transparent p-3 font-mono text-xs shadow-sm focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
            />
          </div>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            {t("app.cancel")}
          </Button>
          <Button
            disabled={isSaving || !name.trim() || !systemPrompt.trim()}
            onClick={() => void handleSave()}
          >
            {t("app.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** MCP servers card (connections tab): CRUD + connection test. */
function McpServersCard({
  servers,
  isLoading,
  onChanged,
}: {
  servers: McpServerInfo[];
  isLoading: boolean;
  onChanged: () => void | Promise<void>;
}) {
  const { t } = useI18n();
  const [name, setName] = React.useState("");
  const [transport, setTransport] = React.useState<"http" | "stdio">("http");
  const [auth, setAuth] = React.useState<"none" | "oauth">("none");
  const [url, setUrl] = React.useState("");
  const [headers, setHeaders] = React.useState("");
  const [command, setCommand] = React.useState("");
  const [argsText, setArgsText] = React.useState("");
  const [envText, setEnvText] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [isAdding, setIsAdding] = React.useState(false);
  const [testResults, setTestResults] = React.useState<Record<string, string>>(
    {},
  );
  const [oauthPending, setOAuthPending] = React.useState<
    Record<string, boolean>
  >({});
  const [instructionsText, setInstructionsText] = React.useState("");
  const [expandedTools, setExpandedTools] = React.useState<
    Record<string, boolean>
  >({});
  const [toolsByServer, setToolsByServer] = React.useState<
    Record<string, { name: string; description: string }[]>
  >({});
  const [toolsLoading, setToolsLoading] = React.useState<
    Record<string, boolean>
  >({});
  const [toolsErrors, setToolsErrors] = React.useState<Record<string, string>>(
    {},
  );
  const [instructionsDraft, setInstructionsDraft] = React.useState<
    Record<string, string>
  >({});

  // Full update payload carrying the server's current fields, so partial
  // edits (enabled toggle, tool opt-out, instructions) never clobber the
  // transport/auth/headers/env configuration. Instructions are only sent
  // when explicitly edited (the backend preserves them otherwise).
  function preservePayload(
    server: McpServerInfo,
    extra?: Partial<McpServerPayload>,
  ): McpServerPayload {
    return {
      name: server.name,
      transport: server.transport ?? "http",
      auth: server.auth ?? "none",
      url: server.url ?? "",
      command: server.command ?? "",
      args: server.args,
      enabled: server.enabled,
      ...(server.disabledTools ? { disabledTools: server.disabledTools } : {}),
      ...extra,
    };
  }

  function parseJsonStringMap(text: string): Record<string, string> {
    const value = JSON.parse(text) as Record<string, unknown>;
    const out: Record<string, string> = {};
    for (const [k, v] of Object.entries(value)) {
      if (typeof v !== "string") throw new Error("not strings");
      out[k] = v;
    }
    return out;
  }

  function parseJsonStringArray(text: string): string[] {
    const value = JSON.parse(text) as unknown;
    if (!Array.isArray(value) || value.some((v) => typeof v !== "string")) {
      throw new Error("not strings");
    }
    return value as string[];
  }

  async function handleAdd() {
    const isStdio = transport === "stdio";
    let parsedHeaders: Record<string, string> | undefined;
    let parsedArgs: string[] | undefined;
    let parsedEnv: Record<string, string> | undefined;
    if (!isStdio && auth !== "oauth" && headers.trim()) {
      try {
        parsedHeaders = parseJsonStringMap(headers);
      } catch {
        toast.error(t("admin.mcp.headersInvalid"));
        return;
      }
    }
    if (isStdio) {
      if (argsText.trim()) {
        try {
          parsedArgs = parseJsonStringArray(argsText);
        } catch {
          toast.error(t("admin.mcp.argsInvalid"));
          return;
        }
      }
      if (envText.trim()) {
        try {
          parsedEnv = parseJsonStringMap(envText);
        } catch {
          toast.error(t("admin.mcp.envInvalid"));
          return;
        }
      }
    }
    setIsAdding(true);
    try {
      await createMcpServer(
        isStdio
          ? {
              name: name.trim(),
              transport: "stdio",
              command: command.trim(),
              args: parsedArgs,
              env: parsedEnv,
              enabled,
              instructions: instructionsText.trim(),
            }
          : {
              name: name.trim(),
              transport: "http",
              auth,
              url: url.trim(),
              enabled,
              headers: parsedHeaders,
              instructions: instructionsText.trim(),
            },
      );
      toast.success(t("admin.mcp.addSuccess"));
      setName("");
      setUrl("");
      setHeaders("");
      setCommand("");
      setArgsText("");
      setEnvText("");
      setInstructionsText("");
      setAuth("none");
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.addFailed"),
      );
    } finally {
      setIsAdding(false);
    }
  }

  async function handleToggle(server: McpServerInfo, next: boolean) {
    try {
      await updateMcpServer(
        server.id,
        preservePayload(server, { enabled: next }),
      );
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.updateFailed"),
      );
    }
  }

  async function handleToggleToolsPanel(server: McpServerInfo) {
    const opening = !expandedTools[server.id];
    setExpandedTools((current) => ({ ...current, [server.id]: opening }));
    if (!opening) return;
    setInstructionsDraft((current) =>
      current[server.id] !== undefined
        ? current
        : { ...current, [server.id]: server.instructions ?? "" },
    );
    if (toolsByServer[server.id]) return;
    setToolsLoading((current) => ({ ...current, [server.id]: true }));
    try {
      const { tools } = await testMcpServer(server.id);
      setToolsByServer((current) => ({ ...current, [server.id]: tools }));
      setToolsErrors((current) => ({ ...current, [server.id]: "" }));
    } catch (err) {
      setToolsErrors((current) => ({
        ...current,
        [server.id]:
          err instanceof Error ? err.message : t("admin.mcp.testFailed"),
      }));
    } finally {
      setToolsLoading((current) => ({ ...current, [server.id]: false }));
    }
  }

  async function handleToolToggle(
    server: McpServerInfo,
    toolName: string,
    enabledNext: boolean,
  ) {
    const disabled = new Set(server.disabledTools ?? []);
    if (enabledNext) {
      disabled.delete(toolName);
    } else {
      disabled.add(toolName);
    }
    try {
      await updateMcpServer(
        server.id,
        preservePayload(server, { disabledTools: [...disabled] }),
      );
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.toolUpdateFailed"),
      );
    }
  }

  async function handleSaveInstructions(server: McpServerInfo) {
    try {
      await updateMcpServer(
        server.id,
        preservePayload(server, {
          instructions: instructionsDraft[server.id] ?? "",
        }),
      );
      toast.success(t("admin.mcp.instructionsSaved"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.instructionsFailed"),
      );
    }
  }

  async function handleOAuthLogin(server: McpServerInfo) {
    setOAuthPending((current) => ({ ...current, [server.id]: true }));
    const clearPending = () =>
      setOAuthPending((current) => ({ ...current, [server.id]: false }));
    // Open the tab synchronously within the click gesture (popup blockers
    // reject window.open after an await); navigate it once the backend
    // returns the authorization URL.
    const popup = window.open("", "_blank");
    try {
      const started = await startMcpOAuthLogin(server.id);
      if (started.connected) {
        popup?.close();
        toast.success(t("admin.mcp.oauthSuccess"));
        await onChanged();
        return;
      }
      let opened = false;
      const openOnce = (authUrl?: string) => {
        if (authUrl && !opened) {
          opened = true;
          if (popup && !popup.closed) {
            popup.location.href = authUrl;
          } else {
            window.open(authUrl, "_blank", "noopener,noreferrer");
          }
          toast.info(t("admin.mcp.oauthWaiting"));
        }
      };
      openOnce(started.authorizationUrl);
      // Poll the flow status (2s x 90 ≈ 3 min) until the browser callback
      // lands and the backend persisted the tokens.
      for (let attempt = 0; attempt < 90; attempt++) {
        await new Promise((resolve) => setTimeout(resolve, 2000));
        let status;
        try {
          status = await getMcpOAuthStatus(server.id);
        } catch {
          continue;
        }
        if (status.oauthConnected) {
          toast.success(t("admin.mcp.oauthSuccess"));
          await onChanged();
          return;
        }
        openOnce(status.authorizationUrl);
        if (status.error) {
          toast.error(status.error);
          return;
        }
        if (!status.pending && attempt > 2) {
          toast.error(t("admin.mcp.oauthFailed"));
          return;
        }
      }
      toast.error(t("admin.mcp.oauthFailed"));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.oauthFailed"),
      );
    } finally {
      clearPending();
      void onChanged();
    }
  }

  async function handleOAuthDisconnect(server: McpServerInfo) {
    try {
      await disconnectMcpOAuth(server.id);
      toast.success(t("admin.mcp.oauthDisconnectSuccess"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error
          ? err.message
          : t("admin.mcp.oauthDisconnectFailed"),
      );
    }
  }

  async function handleDelete(server: McpServerInfo) {
    try {
      await deleteMcpServer(server.id);
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.deleteFailed"),
      );
    }
  }

  async function handleTest(server: McpServerInfo) {
    try {
      const { tools } = await testMcpServer(server.id);
      setTestResults((current) => ({
        ...current,
        [server.id]: `${t("admin.mcp.toolsFound")}: ${tools
          .map((tool) => tool.name)
          .join(", ")}`,
      }));
    } catch (err) {
      setTestResults((current) => ({
        ...current,
        [server.id]: `${t("admin.mcp.testFailed")}: ${
          err instanceof Error ? err.message : ""
        }`,
      }));
    }
  }

  return (
    <section className="space-y-3 rounded-lg border p-4">
      <div>
        <h2 className="font-medium">{t("admin.mcp.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.mcp.description")}
        </p>
      </div>

      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : servers.length === 0 ? (
        <p className="text-sm text-muted-foreground">{t("admin.mcp.empty")}</p>
      ) : (
        <div className="divide-y rounded-lg border">
          {servers.map((server) => (
            <div key={server.id} className="px-4 py-3">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0">
                  <p className="truncate text-sm font-medium">{server.name}</p>
                  <p className="truncate text-xs text-muted-foreground">
                    {server.transport === "stdio"
                      ? `${server.command ?? ""} ${(server.args ?? []).join(" ")}`.trim()
                      : server.url}
                    {server.headerNames?.length
                      ? ` · ${server.headerNames.join(", ")}`
                      : ""}
                    {server.envNames?.length
                      ? ` · ${server.envNames.join(", ")}`
                      : ""}
                    {server.auth === "oauth"
                      ? ` · OAuth (${server.oauthConnected ? t("admin.mcp.oauthConnected") : t("admin.mcp.oauthNotConnected")})`
                      : ""}
                  </p>
                  {testResults[server.id] ? (
                    <p className="mt-1 text-xs">{testResults[server.id]}</p>
                  ) : null}
                </div>
                <div className="flex items-center gap-2">
                  <Switch
                    checked={server.enabled}
                    onCheckedChange={(next) => void handleToggle(server, next)}
                    aria-label={t("admin.mcp.enabled")}
                  />
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => void handleTest(server)}
                  >
                    {t("admin.mcp.test")}
                  </Button>
                  {server.auth === "oauth" &&
                    (server.oauthConnected ? (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={!!oauthPending[server.id]}
                        onClick={() => void handleOAuthDisconnect(server)}
                      >
                        {t("admin.mcp.oauthDisconnect")}
                      </Button>
                    ) : (
                      <Button
                        type="button"
                        variant="outline"
                        size="sm"
                        disabled={!!oauthPending[server.id]}
                        onClick={() => void handleOAuthLogin(server)}
                      >
                        {oauthPending[server.id]
                          ? t("admin.mcp.oauthConnecting")
                          : t("admin.mcp.oauthConnect")}
                      </Button>
                    ))}
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    aria-expanded={!!expandedTools[server.id]}
                    onClick={() => void handleToggleToolsPanel(server)}
                  >
                    {t("admin.mcp.tools")}
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("app.delete")}
                    className="text-destructive"
                    onClick={() => void handleDelete(server)}
                  >
                    <Trash2Icon className="size-4" />
                  </Button>
                </div>
              </div>
              {expandedTools[server.id] ? (
                <div className="mt-3 space-y-3 border-t pt-3">
                  {toolsLoading[server.id] ? (
                    <p className="text-xs text-muted-foreground">
                      {t("admin.mcp.toolsLoading")}
                    </p>
                  ) : toolsErrors[server.id] ? (
                    <p className="text-xs text-destructive">
                      {toolsErrors[server.id]}
                    </p>
                  ) : toolsByServer[server.id] ? (
                    toolsByServer[server.id].length === 0 ? (
                      <p className="text-xs text-muted-foreground">
                        {t("admin.mcp.toolsEmpty")}
                      </p>
                    ) : (
                      <div className="divide-y rounded-lg border">
                        {toolsByServer[server.id].map((tool) => (
                          <div
                            key={tool.name}
                            className="flex items-center justify-between gap-3 px-3 py-2"
                          >
                            <div className="min-w-0">
                              <p className="truncate font-mono text-sm">
                                {tool.name}
                              </p>
                              <p className="truncate text-xs text-muted-foreground">
                                {tool.description}
                              </p>
                            </div>
                            <Switch
                              checked={
                                !(server.disabledTools ?? []).includes(
                                  tool.name,
                                )
                              }
                              onCheckedChange={(next) =>
                                void handleToolToggle(server, tool.name, next)
                              }
                              aria-label={t("admin.mcp.toolEnable")}
                            />
                          </div>
                        ))}
                      </div>
                    )
                  ) : null}
                  <div className="space-y-1.5">
                    <Label htmlFor={`mcp-instructions-${server.id}`}>
                      {t("admin.mcp.instructionsLabel")}
                    </Label>
                    <Textarea
                      id={`mcp-instructions-${server.id}`}
                      rows={3}
                      value={instructionsDraft[server.id] ?? ""}
                      onChange={(event) =>
                        setInstructionsDraft((current) => ({
                          ...current,
                          [server.id]: event.target.value,
                        }))
                      }
                      placeholder={t("admin.mcp.instructionsPlaceholder")}
                    />
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => void handleSaveInstructions(server)}
                    >
                      {t("admin.mcp.instructionsSave")}
                    </Button>
                  </div>
                </div>
              ) : null}
            </div>
          ))}
        </div>
      )}

      <div className="grid gap-3 sm:grid-cols-2">
        <div className="space-y-1.5">
          <Label htmlFor="mcp-name">{t("admin.mcp.name")}</Label>
          <Input
            id="mcp-name"
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        </div>
        <div className="space-y-1.5">
          <Label>{t("admin.mcp.transport")}</Label>
          <Select
            items={{
              http: t("admin.mcp.transportHttp"),
              stdio: t("admin.mcp.transportStdio"),
            }}
            value={transport}
            onValueChange={(v) => setTransport(String(v) as "http" | "stdio")}
          >
            <SelectTrigger id="mcp-transport" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="http">
                {t("admin.mcp.transportHttp")}
              </SelectItem>
              <SelectItem value="stdio">
                {t("admin.mcp.transportStdio")}
              </SelectItem>
            </SelectContent>
          </Select>
        </div>
        {transport === "http" ? (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="mcp-url">{t("admin.mcp.url")}</Label>
              <Input
                id="mcp-url"
                type="url"
                value={url}
                onChange={(event) => setUrl(event.target.value)}
                placeholder="https://api.krea.ai/mcp"
              />
            </div>
            <div className="space-y-1.5">
              <Label>{t("admin.mcp.auth")}</Label>
              <Select
                items={{
                  none: t("admin.mcp.authNone"),
                  oauth: t("admin.mcp.authOAuth"),
                }}
                value={auth}
                onValueChange={(v) => setAuth(String(v) as "none" | "oauth")}
              >
                <SelectTrigger id="mcp-auth" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="none">
                    {t("admin.mcp.authNone")}
                  </SelectItem>
                  <SelectItem value="oauth">
                    {t("admin.mcp.authOAuth")}
                  </SelectItem>
                </SelectContent>
              </Select>
            </div>
            {auth === "none" ? (
              <div className="space-y-1.5 sm:col-span-2">
                <Label htmlFor="mcp-headers">{t("admin.mcp.headers")}</Label>
                <Input
                  id="mcp-headers"
                  value={headers}
                  onChange={(event) => setHeaders(event.target.value)}
                  placeholder={t("admin.mcp.headersPlaceholder")}
                  className="font-mono text-xs"
                />
              </div>
            ) : null}
          </>
        ) : (
          <>
            <div className="space-y-1.5">
              <Label htmlFor="mcp-command">{t("admin.mcp.command")}</Label>
              <Input
                id="mcp-command"
                value={command}
                onChange={(event) => setCommand(event.target.value)}
                placeholder="/usr/bin/my-mcp-server"
                className="font-mono text-xs"
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="mcp-args">{t("admin.mcp.args")}</Label>
              <Input
                id="mcp-args"
                value={argsText}
                onChange={(event) => setArgsText(event.target.value)}
                placeholder={t("admin.mcp.argsPlaceholder")}
                className="font-mono text-xs"
              />
            </div>
            <div className="space-y-1.5 sm:col-span-2">
              <Label htmlFor="mcp-env">{t("admin.mcp.env")}</Label>
              <Input
                id="mcp-env"
                value={envText}
                onChange={(event) => setEnvText(event.target.value)}
                placeholder={t("admin.mcp.envPlaceholder")}
                className="font-mono text-xs"
              />
            </div>
          </>
        )}
        <div className="space-y-1.5 sm:col-span-2">
          <Label htmlFor="mcp-instructions-new">
            {t("admin.mcp.instructionsLabel")}
          </Label>
          <Textarea
            id="mcp-instructions-new"
            rows={3}
            value={instructionsText}
            onChange={(event) => setInstructionsText(event.target.value)}
            placeholder={t("admin.mcp.instructionsPlaceholder")}
          />
        </div>
      </div>

      <div className="flex items-center gap-3">
        <Switch checked={enabled} onCheckedChange={setEnabled} />
        <span className="text-sm">{t("admin.mcp.enabled")}</span>
        <Button
          type="button"
          disabled={
            isAdding ||
            !name.trim() ||
            (transport === "http" ? !url.trim() : !command.trim())
          }
          onClick={() => void handleAdd()}
        >
          <PlusIcon className="size-4" />
          {isAdding ? t("app.loading") : t("admin.mcp.add")}
        </Button>
      </div>
    </section>
  );
}

/** Daily token quota card (connections tab): persisted setting with env fallback. */
function DailyQuotaCard({
  quota,
  isLoading,
  onChanged,
}: {
  quota: DailyQuota | undefined;
  isLoading: boolean;
  onChanged: () => void | Promise<void>;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = React.useState("");
  const [isSaving, setIsSaving] = React.useState(false);

  React.useEffect(() => {
    if (quota) setDraft(String(quota.tokens));
  }, [quota?.tokens, quota?.source]);

  async function handleSave() {
    const tokens = Number(draft);
    if (!Number.isInteger(tokens) || tokens < 0) {
      toast.error(t("admin.dailyQuota.invalid"));
      return;
    }
    setIsSaving(true);
    try {
      await setDailyQuota(tokens);
      toast.success(t("admin.dailyQuota.saved"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.dailyQuota.saveFailed"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3 rounded-lg border p-4">
      <div>
        <h2 className="font-medium">{t("admin.dailyQuota.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.dailyQuota.description")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-2">
            <Label htmlFor="daily-quota-tokens">
              {t("admin.dailyQuota.tokensLabel")}
            </Label>
            <Input
              id="daily-quota-tokens"
              type="number"
              min={0}
              step={1000}
              value={draft}
              onChange={(event) => setDraft(event.target.value)}
              className="w-44"
            />
            <Button
              type="button"
              disabled={isSaving}
              onClick={() => void handleSave()}
            >
              {isSaving ? t("app.loading") : t("admin.dailyQuota.save")}
            </Button>
          </div>
          <p className="text-xs text-muted-foreground">
            {quota?.source === "database"
              ? t("admin.dailyQuota.sourceDatabase")
              : t("admin.dailyQuota.sourceEnv", {
                  tokens: quota?.envTokens ?? 0,
                })}
          </p>
        </div>
      )}
    </section>
  );
}

/** Telegram bot card (connections tab): main bot, allowed ids, task notices. */
function TelegramCard({
  config,
  isLoading,
  agents,
  onChanged,
}: {
  config: TelegramConfig | undefined;
  isLoading: boolean;
  agents: GlobalAgent[];
  onChanged: () => void | Promise<void>;
}) {
  const { t } = useI18n();
  const [enabled, setEnabled] = React.useState(false);
  const [token, setToken] = React.useState("");
  const [mainAgentId, setMainAgentId] = React.useState("");
  const [allowedIds, setAllowedIds] = React.useState("");
  const [notifyTasks, setNotifyTasks] = React.useState(true);
  const [isSaving, setIsSaving] = React.useState(false);

  React.useEffect(() => {
    if (!config) return;
    setEnabled(config.enabled);
    setMainAgentId(config.mainAgentId ?? "");
    setAllowedIds((config.allowedIds ?? []).join(", "));
    setNotifyTasks(config.notifyTasks);
  }, [config?.enabled, config?.mainAgentId, config?.notifyTasks]);

  async function handleSave() {
    const ids = allowedIds
      .split(/[\s,]+/)
      .map((part) => Number(part.trim()))
      .filter((n) => Number.isInteger(n) && n !== 0);
    setIsSaving(true);
    try {
      await setTelegramConfig({
        enabled,
        botToken: token.trim() || undefined,
        mainAgentId,
        allowedIds: ids,
        notifyChatId: ids[0] ?? 0,
        notifyTasks,
      });
      setToken("");
      toast.success(t("admin.telegram.saved"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.telegram.saveFailed"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3 rounded-lg border p-4">
      <div>
        <h2 className="font-medium">{t("admin.telegram.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.telegram.description")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-3">
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={enabled} onCheckedChange={setEnabled} />
            {t("admin.telegram.enabled")}
          </label>
          <div className="grid gap-3 sm:grid-cols-2">
            <div className="space-y-1.5">
              <Label htmlFor="telegram-token">
                {t("admin.telegram.token")}
              </Label>
              <Input
                id="telegram-token"
                type="password"
                value={token}
                onChange={(event) => setToken(event.target.value)}
                placeholder={
                  config?.configured
                    ? t("admin.telegram.tokenConfigured")
                    : t("admin.telegram.tokenPlaceholder")
                }
                autoComplete="off"
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="telegram-main-agent">
                {t("admin.telegram.mainAgent")}
              </Label>
              <select
                id="telegram-main-agent"
                value={mainAgentId}
                onChange={(event) => setMainAgentId(event.target.value)}
                className="h-9 w-full rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
              >
                <option value="">{t("admin.telegram.noMainAgent")}</option>
                {agents.map((agent) => (
                  <option key={agent.id} value={agent.id}>
                    {agent.name}
                  </option>
                ))}
              </select>
            </div>
            <div className="space-y-1.5 sm:col-span-2">
              <Label htmlFor="telegram-allowed">
                {t("admin.telegram.allowedIds")}
              </Label>
              <Input
                id="telegram-allowed"
                value={allowedIds}
                onChange={(event) => setAllowedIds(event.target.value)}
                placeholder={t("admin.telegram.allowedIdsPlaceholder")}
                className="font-mono text-xs"
              />
              <p className="text-xs text-muted-foreground">
                {t("admin.telegram.allowedIdsHint")}
              </p>
            </div>
          </div>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={notifyTasks} onCheckedChange={setNotifyTasks} />
            {t("admin.telegram.notifyTasks")}
          </label>
          <Button
            type="button"
            disabled={isSaving}
            onClick={() => void handleSave()}
          >
            {isSaving ? t("app.loading") : t("admin.telegram.save")}
          </Button>
        </div>
      )}
    </section>
  );
}
