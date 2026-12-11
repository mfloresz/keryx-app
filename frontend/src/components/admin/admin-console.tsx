import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  CopyIcon,
  KeyRoundIcon,
  RefreshCwIcon,
  SaveIcon,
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
import { useI18n } from "#/i18n";
import {
  createAdminInvitation,
  createAdminPasswordReset,
  deleteAdminInvitation,
  deleteProviderKey,
  getContextPolicy,
  getDailyQuota,
  deletePromptOverride,
  getModelPresets,
  getPromptOverrides,
  getTitleGenerationPolicy,
  getWebSearchConfig,
  listAdminInvitations,
  listAdminModels,
  listAdminUsers,
  listProviderKeys,
  setModelPreset,
  setPromptOverride,
  setTitleGenerationPolicy,
  setContextPolicy,
  setDailyQuota,
  setWebSearchConfig,
  updateAdminModel,
  updateAdminUserRole,
  upsertProviderKey,
  type CatalogModel,
  type ContextPolicy,
  type DailyQuota,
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
  const dailyQuota = useQuery({
    queryKey: ["admin", "daily-quota"],
    queryFn: getDailyQuota,
  });
  const contextPolicy = useQuery({
    queryKey: ["admin", "context-policy"],
    queryFn: getContextPolicy,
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

  // Admin-issued password reset links, keyed by user id. The plaintext URL
  // is only returned once at creation, so it is kept in state for the admin
  // to copy and share out of band.
  const [resetLinks, setResetLinks] = React.useState<Record<string, string>>(
    {},
  );
  const [resetBusyId, setResetBusyId] = React.useState<string | null>(null);

  async function handleCreateResetLink(userId: string) {
    setResetBusyId(userId);
    try {
      const result = await createAdminPasswordReset(userId);
      setResetLinks((prev) => ({ ...prev, [userId]: result.resetUrl }));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.users.resetLinkFailed"),
      );
    } finally {
      setResetBusyId(null);
    }
  }

  async function handleCopyResetLink(url: string) {
    try {
      await navigator.clipboard.writeText(url);
      toast.success(t("admin.users.resetLinkCopied"));
    } catch {
      toast.error(t("admin.users.resetLinkCopyFailed"));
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
                <div key={user.id} className="px-4 py-3">
                  <div className="flex items-center justify-between gap-4">
                    <div className="min-w-0">
                      <p className="truncate text-sm font-medium">
                        {user.name || user.email}
                      </p>
                      <p className="truncate text-xs text-muted-foreground">
                        {user.email}
                      </p>
                    </div>
                    <div className="flex items-center gap-2">
                      <Button
                        variant="outline"
                        size="sm"
                        disabled={resetBusyId === user.id}
                        onClick={() => void handleCreateResetLink(user.id)}
                      >
                        <KeyRoundIcon className="size-3.5" />
                        {t("admin.users.resetPassword")}
                      </Button>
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
                  </div>
                  {resetLinks[user.id] ? (
                    <div className="mt-3 flex items-center gap-2">
                      <Input
                        readOnly
                        value={resetLinks[user.id]}
                        aria-label={t("admin.users.resetLinkLabel")}
                        className="flex-1 text-xs"
                      />
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() =>
                          void handleCopyResetLink(resetLinks[user.id])
                        }
                      >
                        <CopyIcon className="size-3.5" />
                        {t("admin.users.copyResetLink")}
                      </Button>
                    </div>
                  ) : null}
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
        <DailyQuotaCard
          quota={dailyQuota.data}
          isLoading={dailyQuota.isLoading}
          onChanged={() => invalidate([["admin", "daily-quota"]])}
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

      {/* ---- Behavior: context policy + prompts ---- */}
      <TabsContent value="behavior" className="mt-4 space-y-6">
        <ContextPolicyCard
          policy={contextPolicy.data}
          isLoading={contextPolicy.isLoading}
          onChanged={() => invalidate([["admin", "context-policy"]])}
        />
        <PromptsCard
          prompts={prompts.data}
          isLoading={prompts.isLoading}
          onChanged={() => invalidate([["admin", "prompts"]])}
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
      if (!result.invitationUrl) {
        throw new Error(t("admin.invitations.createError"));
      }
      setCreatedLink(result.invitationUrl);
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
                <Label>{t("admin.invitations.linkLabel")}</Label>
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
  const { t, locale } = useI18n();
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
                              date: new Date(key.updatedAt).toLocaleString(
                                locale,
                              ),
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
            <Label htmlFor="provider-key">
              {t("admin.providerKeys.keyLabel")}
            </Label>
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

// Sentinel select value for "no configured fallback model" (empty string
// is not a valid Select item value in every implementation).
const NO_FALLBACK_MODEL = "__none__";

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
  const [fallbackModelId, setFallbackModelId] = React.useState("");
  const [isSaving, setIsSaving] = React.useState(false);
  const [dirty, setDirty] = React.useState(false);

  React.useEffect(() => {
    if (policy && !dirty) {
      setMode(policy.mode);
      setModelId(policy.modelId ?? "");
      setFallbackModelId(policy.fallbackModelId ?? "");
    }
  }, [policy, dirty]);

  async function handleSave() {
    setIsSaving(true);
    try {
      await setTitleGenerationPolicy(mode, modelId, fallbackModelId);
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
          <div className="space-y-1.5">
            <span className="text-sm font-medium">
              {t("admin.models.fallbackModel")}
            </span>
            <Select
              items={{
                [NO_FALLBACK_MODEL]: t("admin.models.noFallbackModel"),
                ...Object.fromEntries(
                  catalog.map((model) => [
                    model.id,
                    `${model.displayName} · ${model.provider}`,
                  ]),
                ),
              }}
              value={fallbackModelId === "" ? NO_FALLBACK_MODEL : fallbackModelId}
              onValueChange={(value) => {
                const selected = String(value);
                setFallbackModelId(
                  selected === NO_FALLBACK_MODEL ? "" : selected,
                );
                setDirty(true);
              }}
            >
              <SelectTrigger className="w-full">
                <SelectValue placeholder={t("admin.models.chooseModel")} />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_FALLBACK_MODEL}>
                  {t("admin.models.noFallbackModel")}
                </SelectItem>
                {catalog.map((model) => (
                  <SelectItem key={model.id} value={model.id}>
                    {model.displayName} · {model.provider}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <p className="text-xs text-muted-foreground">
              {t("admin.models.fallbackModelDescription")}
            </p>
          </div>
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

function ContextPolicyCard({
  policy,
  isLoading,
  onChanged,
}: {
  policy: ContextPolicy | undefined;
  isLoading: boolean;
  onChanged: () => void | Promise<void>;
}) {
  const { t } = useI18n();
  const [draft, setDraft] = React.useState(80);
  const [isSaving, setIsSaving] = React.useState(false);

  React.useEffect(() => {
    if (policy) setDraft(policy.thresholdPct);
  }, [policy?.thresholdPct]);

  async function handleSave() {
    if (!Number.isInteger(draft) || draft < 50 || draft > 95) {
      toast.error(t("admin.contextPolicy.invalid"));
      return;
    }
    setIsSaving(true);
    try {
      await setContextPolicy(draft);
      toast.success(t("admin.contextPolicy.saved"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.contextPolicy.saveFailed"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <section className="space-y-3 rounded-lg border p-4">
      <div>
        <h2 className="font-medium">{t("admin.contextPolicy.title")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("admin.contextPolicy.description")}
        </p>
      </div>
      {isLoading ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : (
        <div className="space-y-2">
          <div className="flex flex-wrap items-center gap-3">
            <Label htmlFor="context-policy-threshold">
              {t("admin.contextPolicy.thresholdLabel")}
            </Label>
            <input
              id="context-policy-threshold"
              type="range"
              min={50}
              max={95}
              step={1}
              value={draft}
              onChange={(event) => setDraft(Number(event.target.value))}
              className="w-56"
            />
            <span className="w-12 text-sm font-medium">{draft}%</span>
            <Button
              type="button"
              disabled={isSaving}
              onClick={() => void handleSave()}
            >
              {isSaving ? t("app.loading") : t("admin.contextPolicy.save")}
            </Button>
          </div>
        </div>
      )}
    </section>
  );
}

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
