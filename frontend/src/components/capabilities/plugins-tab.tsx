import {
  PlugIcon,
  PlusIcon,
  Settings2Icon,
  SparklesIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import { Button } from "#/components/ui/button";
import { ConfirmDialog } from "#/components/ui/confirm-dialog";
import {
  Dialog,
  DialogContent,
  DialogDescription,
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
import { Textarea } from "#/components/ui/textarea";
import { useI18n } from "#/i18n";
import {
  MCP_PRESETS,
  createMcpServer,
  deleteMcpServer,
  disconnectMcpOAuth,
  getMcpOAuthStatus,
  getTelegramConfig,
  listMcpServers,
  setTelegramConfig,
  startMcpOAuthLogin,
  testMcpServer,
  updateMcpServer,
  type McpPreset,
  type McpServerInfo,
  type McpServerPayload,
  type TelegramConfig,
} from "#/services/plugins";
import { useAgentsStore } from "#/stores/agents";
import { useAuth } from "#/stores/auth";

/**
 * Plugins tab: one unified card grid — catalog presets (Canva/Krea OAuth,
 * Telegram builtin), plus the caller's custom MCP servers as they are
 * added. The page itself shows no forms: configuration happens in modals
 * (add-custom, per-plugin settings gear with tools + instructions, and the
 * Telegram config dialog). Everything is scoped to the signed-in user.
 */
export function PluginsTab() {
  const { t } = useI18n();
  const [servers, setServers] = React.useState<McpServerInfo[] | null>(null);
  const [telegramCfg, setTelegramCfg] = React.useState<TelegramConfig | null>(
    null,
  );
  const [installingId, setInstallingId] = React.useState<string | null>(null);
  const [oauthPending, setOAuthPending] = React.useState<
    Record<string, boolean>
  >({});
  const [addOpen, setAddOpen] = React.useState(false);
  const [telegramOpen, setTelegramOpen] = React.useState(false);
  const [settingsServer, setSettingsServer] =
    React.useState<McpServerInfo | null>(null);
  const [uninstallTarget, setUninstallTarget] =
    React.useState<McpServerInfo | null>(null);
  const [isUninstalling, setIsUninstalling] = React.useState(false);

  const loadServers = React.useCallback(async () => {
    try {
      const list = await listMcpServers();
      setServers(list);
      // Keep an open settings modal pointing at the freshest server data.
      setSettingsServer((current) =>
        current ? (list.find((s) => s.id === current.id) ?? null) : current,
      );
    } catch {
      setServers([]);
    }
  }, []);

  const loadTelegram = React.useCallback(async () => {
    try {
      setTelegramCfg(await getTelegramConfig());
    } catch {
      setTelegramCfg(null);
    }
  }, []);

  React.useEffect(() => {
    void loadServers();
    void loadTelegram();
  }, [loadServers, loadTelegram]);

  // Runs the browser OAuth flow for one server: opens/navigates the popup,
  // polls status until connected, and refreshes the list. `popup` may be a
  // tab opened synchronously in the click gesture before other awaits.
  async function runOAuthLogin(
    server: McpServerInfo,
    popup?: Window | null,
    hooks?: { onStarted?: () => void },
  ) {
    setOAuthPending((current) => ({ ...current, [server.id]: true }));
    const popupWindow = popup ?? window.open("", "_blank");
    let opened = false;
    const openOnce = (authUrl?: string) => {
      if (authUrl && !opened) {
        opened = true;
        hooks?.onStarted?.();
        if (popupWindow && !popupWindow.closed) {
          popupWindow.location.href = authUrl;
        } else {
          window.open(authUrl, "_blank", "noopener,noreferrer");
        }
        toast.info(t("admin.mcp.oauthWaiting"));
      }
    };
    try {
      const started = await startMcpOAuthLogin(server.id);
      if (started.connected) {
        popupWindow?.close();
        toast.success(t("admin.mcp.oauthSuccess"));
        await loadServers();
        return;
      }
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
          hooks?.onStarted?.();
          toast.success(t("admin.mcp.oauthSuccess"));
          await loadServers();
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
      setOAuthPending((current) => ({ ...current, [server.id]: false }));
      void loadServers();
    }
  }

  // Catalog OAuth presets have nothing to fill in: install creates the
  // server and immediately launches its OAuth flow.
  async function handleInstallPreset(preset: McpPreset) {
    const popup = window.open("", "_blank");
    setInstallingId(preset.id);
    try {
      const created = await createMcpServer({
        name: preset.name,
        transport: "http",
        auth: "oauth",
        url: preset.url,
        enabled: true,
        instructions: preset.instructions,
      });
      await loadServers();
      await runOAuthLogin(created, popup, {
        onStarted: () => setInstallingId(null),
      });
    } catch (err) {
      popup?.close();
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.addFailed"),
      );
    } finally {
      setInstallingId(null);
    }
  }

  async function handleCreatedCustom(
    created: McpServerInfo,
    popup: Window | null,
  ) {
    setAddOpen(false);
    await loadServers();
    if (created.auth === "oauth") {
      await runOAuthLogin(created, popup);
    } else {
      popup?.close();
    }
  }

  async function handleUninstall() {
    if (!uninstallTarget) return;
    setIsUninstalling(true);
    try {
      await deleteMcpServer(uninstallTarget.id);
      toast.success(t("capabilities.presetUninstalled"));
      setSettingsServer((current) =>
        current?.id === uninstallTarget.id ? null : current,
      );
      setUninstallTarget(null);
      await loadServers();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.deleteFailed"),
      );
    } finally {
      setIsUninstalling(false);
    }
  }

  async function handleToggleEnabled(server: McpServerInfo, next: boolean) {
    try {
      await updateMcpServer(
        server.id,
        preservePayload(server, { enabled: next }),
      );
      await loadServers();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.updateFailed"),
      );
    }
  }

  if (servers === null) {
    return <p className="text-sm text-muted-foreground">{t("app.loading")}</p>;
  }

  // The first server matching a preset URL *is* that preset's card.
  const presetServerIds = new Set<string>();
  const presetServers = new Map<string, McpServerInfo>();
  for (const preset of MCP_PRESETS) {
    const found = servers.find((s) => s.url === preset.url);
    if (found) {
      presetServers.set(preset.id, found);
      presetServerIds.add(found.id);
    }
  }
  const customServers = servers.filter((s) => !presetServerIds.has(s.id));

  return (
    <div className="space-y-3">
      <div>
        <h2 className="font-medium">{t("capabilities.catalogTitle")}</h2>
        <p className="text-sm text-muted-foreground">
          {t("capabilities.catalogHint")}
        </p>
      </div>

      <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {MCP_PRESETS.map((preset) => {
          const installed = presetServers.get(preset.id);
          return (
            <PluginCard
              key={preset.id}
              title={preset.name}
              icon={
                preset.icon ? (
                  <img src={preset.icon} alt="" className="size-4" />
                ) : (
                  <SparklesIcon className="size-4 text-muted-foreground" />
                )
              }
              description={t(
                `capabilities.preset${preset.id === "canva" ? "Canva" : "Krea"}Desc`,
              )}
              meta={preset.url}
              installedBadge={
                installed
                  ? installed.oauthConnected
                    ? t("capabilities.presetConfiguredBadge")
                    : t("capabilities.presetInstalled")
                  : undefined
              }
              enabled={installed?.enabled}
              onToggleEnabled={
                installed
                  ? (next) => void handleToggleEnabled(installed, next)
                  : undefined
              }
              onSettings={
                installed ? () => setSettingsServer(installed) : undefined
              }
              primaryAction={
                installed ? (
                  <Button
                    type="button"
                    size="sm"
                    variant="outline"
                    className="text-destructive hover:text-destructive"
                    disabled={!!oauthPending[installed.id]}
                    onClick={() => setUninstallTarget(installed)}
                  >
                    {t("capabilities.presetUninstall")}
                  </Button>
                ) : (
                  <Button
                    type="button"
                    size="sm"
                    disabled={installingId === preset.id}
                    onClick={() => void handleInstallPreset(preset)}
                  >
                    <PlusIcon className="size-3.5" />
                    {installingId === preset.id
                      ? t("app.loading")
                      : t("capabilities.presetInstall")}
                  </Button>
                )
              }
            />
          );
        })}

        <PluginCard
          title="Telegram"
          icon={<img src="/icons/telegram.svg" alt="" className="size-4" />}
          description={t("capabilities.presetTelegramDesc")}
          meta={
            telegramCfg?.configured
              ? telegramCfg.enabled
                ? t("capabilities.presetTelegramActive")
                : t("capabilities.presetTelegramConfigured")
              : t("capabilities.presetTelegramMissing")
          }
          installedBadge={
            telegramCfg?.configured
              ? t("capabilities.presetConfiguredBadge")
              : undefined
          }
          primaryAction={
            <Button
              type="button"
              size="sm"
              variant="outline"
              onClick={() => setTelegramOpen(true)}
            >
              {t("capabilities.presetTelegramConfigure")}
            </Button>
          }
          onSettings={() => setTelegramOpen(true)}
        />

        {customServers.map((server) => (
          <PluginCard
            key={server.id}
            title={server.name}
            icon={<McpServerIcon url={server.iconUrl} />}
            description={
              server.transport === "stdio"
                ? `${server.command ?? ""}`
                : (server.url ?? "")
            }
            meta={
              server.auth === "oauth"
                ? `OAuth (${server.oauthConnected ? t("admin.mcp.oauthConnected") : t("admin.mcp.oauthNotConnected")})`
                : t("admin.mcp.transportHttp")
            }
            installedBadge={
              server.oauthConnected
                ? t("capabilities.presetConfiguredBadge")
                : undefined
            }
            enabled={server.enabled}
            onToggleEnabled={(next) => void handleToggleEnabled(server, next)}
            onSettings={() => setSettingsServer(server)}
            primaryAction={
              <span className="flex items-center gap-1">
                {server.auth === "oauth" && !server.oauthConnected ? (
                  <Button
                    type="button"
                    size="sm"
                    disabled={!!oauthPending[server.id]}
                    onClick={() => void runOAuthLogin(server)}
                  >
                    {oauthPending[server.id]
                      ? t("admin.mcp.oauthConnecting")
                      : t("admin.mcp.oauthConnect")}
                  </Button>
                ) : null}
                <Button
                  type="button"
                  size="sm"
                  variant="ghost"
                  className="text-destructive hover:text-destructive"
                  aria-label={t("capabilities.presetUninstall")}
                  onClick={() => setUninstallTarget(server)}
                >
                  <Trash2Icon className="size-4" />
                </Button>
              </span>
            }
          />
        ))}

        <button
          type="button"
          onClick={() => setAddOpen(true)}
          className="flex min-h-40 flex-col items-center justify-center gap-2 rounded-xl border border-dashed bg-card p-4 text-center shadow-sm transition-shadow hover:shadow-md"
        >
          <PlusIcon className="size-6 text-muted-foreground" />
          <span className="font-medium">
            {t("capabilities.presetCustomName")}
          </span>
          <span className="text-sm text-muted-foreground">
            {t("capabilities.presetCustomDesc")}
          </span>
        </button>
      </div>

      <AddCustomMcpDialog
        open={addOpen}
        onOpenChange={setAddOpen}
        onCreated={handleCreatedCustom}
      />

      <TelegramPluginDialog
        open={telegramOpen}
        onOpenChange={setTelegramOpen}
        config={telegramCfg ?? undefined}
        onChanged={loadTelegram}
      />

      <McpSettingsDialog
        server={settingsServer}
        onClose={() => setSettingsServer(null)}
        onChanged={loadServers}
        onUninstall={(server) => setUninstallTarget(server)}
        onConnect={(server) => void runOAuthLogin(server)}
        onDisconnect={async (server) => {
          try {
            await disconnectMcpOAuth(server.id);
            await loadServers();
          } catch (err) {
            toast.error(
              err instanceof Error
                ? err.message
                : t("admin.mcp.oauthDisconnectFailed"),
            );
          }
        }}
      />

      <ConfirmDialog
        open={uninstallTarget !== null}
        onOpenChange={(open) => !open && setUninstallTarget(null)}
        title={t("capabilities.uninstallTitle", {
          name: uninstallTarget?.name ?? "",
        })}
        description={t("capabilities.uninstallDescription")}
        confirmLabel={
          isUninstalling ? t("app.loading") : t("capabilities.presetUninstall")
        }
        cancelLabel={t("app.cancel")}
        destructive
        onConfirm={() => void handleUninstall()}
      />
    </div>
  );
}

/** Full update payload preserving a server's current fields, so partial
 * edits (enabled toggle, tool opt-out, instructions) never clobber the
 * transport/auth/headers/env configuration. */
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

/** One name/value row of a string-map editor (headers or env vars). */
interface StringMapEntry {
  id: number;
  key: string;
  value: string;
}

let nextStringMapEntryId = 0;
function newStringMapEntry(): StringMapEntry {
  nextStringMapEntryId += 1;
  return { id: nextStringMapEntryId, key: "", value: "" };
}

/**
 * Collapses the editor rows into the wire map. Completely empty rows are
 * ignored; a row with only one side filled, or a repeated name, throws so
 * the caller can surface its invalid-input toast. Header names are matched
 * case-insensitively (HTTP semantics); env names stay case-sensitive.
 */
function stringMapFromEntries(
  entries: StringMapEntry[],
  caseInsensitiveKeys = false,
): Record<string, string> | undefined {
  const out: Record<string, string> = {};
  const seen = new Set<string>();
  for (const entry of entries) {
    const key = entry.key.trim();
    const value = entry.value.trim();
    if (!key && !value) continue;
    if (!key || !value) throw new Error("incomplete entry");
    const dedupeKey = caseInsensitiveKeys ? key.toLowerCase() : key;
    if (seen.has(dedupeKey)) throw new Error("duplicate entry");
    seen.add(dedupeKey);
    out[key] = value;
  }
  return Object.keys(out).length > 0 ? out : undefined;
}

/**
 * Key/value row editor for string maps (static headers, stdio env). With no
 * rows it shows only the add button; adding a row reveals its two inputs
 * plus a remove button, and the add button stays available to append more
 * rows — the common "Authorization: Bearer …" case needs no JSON syntax.
 */
function StringMapEntriesEditor({
  idPrefix,
  entries,
  onChange,
  addLabel,
  removeLabel,
  nameLabel,
  valueLabel,
  namePlaceholder,
  valuePlaceholder,
}: {
  idPrefix: string;
  entries: StringMapEntry[];
  onChange: (entries: StringMapEntry[]) => void;
  addLabel: string;
  removeLabel: string;
  nameLabel: string;
  valueLabel: string;
  namePlaceholder: string;
  valuePlaceholder: string;
}) {
  const addEntry = () => onChange([...entries, newStringMapEntry()]);
  const addButton = (
    <Button
      type="button"
      variant="outline"
      className="w-full justify-start"
      onClick={addEntry}
    >
      <PlusIcon />
      {addLabel}
    </Button>
  );
  if (entries.length === 0) return addButton;
  return (
    <div className="space-y-2">
      {entries.map((entry, index) => (
        <div key={entry.id} className="flex items-center gap-2">
          <div className="grid min-w-0 flex-1 grid-cols-2 gap-2">
            <Input
              id={`${idPrefix}-name-${index}`}
              aria-label={nameLabel}
              placeholder={namePlaceholder}
              value={entry.key}
              onChange={(event) =>
                onChange(
                  entries.map((current, i) =>
                    i === index
                      ? { ...current, key: event.target.value }
                      : current,
                  ),
                )
              }
              className="font-mono text-xs"
            />
            <Input
              id={`${idPrefix}-value-${index}`}
              aria-label={valueLabel}
              placeholder={valuePlaceholder}
              value={entry.value}
              onChange={(event) =>
                onChange(
                  entries.map((current, i) =>
                    i === index
                      ? { ...current, value: event.target.value }
                      : current,
                  ),
                )
              }
              className="font-mono text-xs"
            />
          </div>
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={removeLabel}
            onClick={() => onChange(entries.filter((_, i) => i !== index))}
          >
            <XIcon className="size-4" />
          </Button>
        </div>
      ))}
      {addButton}
    </div>
  );
}

/** Card icon for a custom MCP server: the favicon the backend fetched
 * from the server URL's origin, falling back to a generic plug glyph when
 * there is none (stdio, localhost, or a site with no favicon). */
function McpServerIcon({ url }: { url?: string }) {
  const [failed, setFailed] = React.useState(false);
  if (!url || failed) {
    return <PlugIcon className="size-4 text-muted-foreground" />;
  }
  return (
    <img
      src={url}
      alt=""
      className="size-4 object-contain"
      onError={() => setFailed(true)}
    />
  );
}

/** One plugin card: icon, name, status badge, and its actions
 * (install/uninstall, settings gear, enable switch). Configuration lives
 * in dialogs. */
function PluginCard({
  title,
  description,
  meta,
  icon,
  installedBadge,
  enabled,
  onToggleEnabled,
  onSettings,
  primaryAction,
}: {
  title: string;
  description: string;
  meta?: string;
  icon?: React.ReactNode;
  installedBadge?: string;
  enabled?: boolean;
  onToggleEnabled?: (next: boolean) => void;
  onSettings?: () => void;
  primaryAction: React.ReactNode;
}) {
  const { t } = useI18n();
  return (
    <div className="flex flex-col gap-2 rounded-xl border bg-card p-4 shadow-sm transition-shadow hover:shadow-md">
      <div className="flex items-start justify-between gap-2">
        <div className="flex min-w-0 items-center gap-2.5">
          {icon ? (
            <span className="flex size-8 shrink-0 items-center justify-center rounded-md border bg-muted/50">
              {icon}
            </span>
          ) : null}
          <p className="min-w-0 truncate font-medium">{title}</p>
        </div>
        <span className="flex shrink-0 items-center gap-1.5">
          {installedBadge ? (
            <span className="rounded-full bg-emerald-500/15 px-2 py-0.5 text-[10px] font-semibold text-emerald-700 dark:text-emerald-400">
              {installedBadge}
            </span>
          ) : null}
          {onToggleEnabled ? (
            <Switch
              checked={enabled !== false}
              onCheckedChange={onToggleEnabled}
              aria-label={t("admin.mcp.enabled")}
            />
          ) : null}
          {onSettings ? (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              className="size-7"
              aria-label={t("capabilities.pluginSettings")}
              onClick={onSettings}
            >
              <Settings2Icon className="size-4" />
            </Button>
          ) : null}
        </span>
      </div>
      <p className="line-clamp-3 flex-1 text-sm text-muted-foreground">
        {description}
      </p>
      {meta ? (
        <p className="truncate font-mono text-[11px] text-muted-foreground">
          {meta}
        </p>
      ) : null}
      <div>{primaryAction}</div>
    </div>
  );
}

/** Add-custom-MCP modal: shown only when the user adds a server by hand. */
function AddCustomMcpDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (
    created: McpServerInfo,
    popup: Window | null,
  ) => void | Promise<void>;
}) {
  const { t } = useI18n();
  const { user } = useAuth();
  const isAdmin = user?.role === "admin";
  const [name, setName] = React.useState("");
  const [transport, setTransport] = React.useState<"http" | "stdio">("http");
  const [auth, setAuth] = React.useState<"none" | "oauth">("none");
  const [url, setUrl] = React.useState("");
  const [headerEntries, setHeaderEntries] = React.useState<StringMapEntry[]>(
    [],
  );
  const [command, setCommand] = React.useState("");
  const [argsText, setArgsText] = React.useState("");
  const [envEntries, setEnvEntries] = React.useState<StringMapEntry[]>([]);
  const [instructionsText, setInstructionsText] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [isAdding, setIsAdding] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setName("");
    setTransport("http");
    setAuth("none");
    setUrl("");
    setHeaderEntries([]);
    setCommand("");
    setArgsText("");
    setEnvEntries([]);
    setInstructionsText("");
    setEnabled(true);
  }, [open]);

  function parseJsonStringArray(text: string): string[] {
    const value = JSON.parse(text) as unknown;
    if (!Array.isArray(value) || value.some((v) => typeof v !== "string")) {
      throw new Error("not strings");
    }
    return value as string[];
  }

  async function handleAdd() {
    // Open the OAuth popup tab synchronously in the click gesture; it is
    // handed to the created-server flow when auth is OAuth.
    const popup = window.open("", "_blank");
    const isStdio = transport === "stdio";
    let parsedHeaders: Record<string, string> | undefined;
    let parsedArgs: string[] | undefined;
    let parsedEnv: Record<string, string> | undefined;
    if (!isStdio && auth !== "oauth") {
      try {
        parsedHeaders = stringMapFromEntries(headerEntries, true);
      } catch {
        popup?.close();
        toast.error(t("admin.mcp.headersInvalid"));
        return;
      }
    }
    if (isStdio) {
      if (argsText.trim()) {
        try {
          parsedArgs = parseJsonStringArray(argsText);
        } catch {
          popup?.close();
          toast.error(t("admin.mcp.argsInvalid"));
          return;
        }
      }
      try {
        parsedEnv = stringMapFromEntries(envEntries);
      } catch {
        popup?.close();
        toast.error(t("admin.mcp.envInvalid"));
        return;
      }
    }
    setIsAdding(true);
    try {
      const created = await createMcpServer(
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
      await onCreated(created, popup);
    } catch (err) {
      popup?.close();
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.addFailed"),
      );
    } finally {
      setIsAdding(false);
    }
  }

  const transportItems = isAdmin
    ? {
        http: t("admin.mcp.transportHttp"),
        stdio: t("admin.mcp.transportStdio"),
      }
    : { http: t("admin.mcp.transportHttp") };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("capabilities.addCustomTitle")}</DialogTitle>
          <DialogDescription>{t("admin.mcp.description")}</DialogDescription>
        </DialogHeader>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="mcp-add-name">{t("admin.mcp.name")}</Label>
            <Input
              id="mcp-add-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label>{t("admin.mcp.transport")}</Label>
            <Select
              items={transportItems}
              value={transport}
              onValueChange={(v) => setTransport(String(v) as "http" | "stdio")}
            >
              <SelectTrigger id="mcp-add-transport" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="http">
                  {t("admin.mcp.transportHttp")}
                </SelectItem>
                {isAdmin ? (
                  <SelectItem value="stdio">
                    {t("admin.mcp.transportStdio")}
                  </SelectItem>
                ) : null}
              </SelectContent>
            </Select>
            {!isAdmin ? (
              <p className="text-xs text-muted-foreground">
                {t("capabilities.stdioAdminHint")}
              </p>
            ) : null}
          </div>
          {transport === "http" ? (
            <>
              <div className="space-y-1.5">
                <Label htmlFor="mcp-add-url">{t("admin.mcp.url")}</Label>
                <Input
                  id="mcp-add-url"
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
                  <SelectTrigger id="mcp-add-auth" className="w-full">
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
                  <Label>{t("admin.mcp.headers")}</Label>
                  <StringMapEntriesEditor
                    idPrefix="mcp-add-header"
                    entries={headerEntries}
                    onChange={setHeaderEntries}
                    addLabel={t("admin.mcp.headersAdd")}
                    removeLabel={t("admin.mcp.headersRemove")}
                    nameLabel={t("admin.mcp.headerName")}
                    valueLabel={t("admin.mcp.headerValue")}
                    namePlaceholder="Authorization"
                    valuePlaceholder="Bearer …"
                  />
                </div>
              ) : null}
            </>
          ) : (
            <>
              <div className="space-y-1.5">
                <Label htmlFor="mcp-add-command">
                  {t("admin.mcp.command")}
                </Label>
                <Input
                  id="mcp-add-command"
                  value={command}
                  onChange={(event) => setCommand(event.target.value)}
                  placeholder="/usr/bin/my-mcp-server"
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5">
                <Label htmlFor="mcp-add-args">{t("admin.mcp.args")}</Label>
                <Input
                  id="mcp-add-args"
                  value={argsText}
                  onChange={(event) => setArgsText(event.target.value)}
                  placeholder={t("admin.mcp.argsPlaceholder")}
                  className="font-mono text-xs"
                />
              </div>
              <div className="space-y-1.5 sm:col-span-2">
                <Label>{t("admin.mcp.env")}</Label>
                <StringMapEntriesEditor
                  idPrefix="mcp-add-env"
                  entries={envEntries}
                  onChange={setEnvEntries}
                  addLabel={t("admin.mcp.envAdd")}
                  removeLabel={t("admin.mcp.envRemove")}
                  nameLabel={t("admin.mcp.envName")}
                  valueLabel={t("admin.mcp.envValue")}
                  namePlaceholder="TOKEN"
                  valuePlaceholder="…"
                />
              </div>
            </>
          )}
          <div className="space-y-1.5 sm:col-span-2">
            <Label htmlFor="mcp-add-instructions">
              {t("admin.mcp.instructionsLabel")}
            </Label>
            <Textarea
              id="mcp-add-instructions"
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
      </DialogContent>
    </Dialog>
  );
}

/** Per-plugin settings modal (gear): the server's tools with on/off
 * toggles, its custom instructions, and its OAuth connection state. */
function McpSettingsDialog({
  server,
  onClose,
  onChanged,
  onUninstall,
  onConnect,
  onDisconnect,
}: {
  server: McpServerInfo | null;
  onClose: () => void;
  onChanged: () => void | Promise<void>;
  onUninstall: (server: McpServerInfo) => void;
  onConnect: (server: McpServerInfo) => void;
  onDisconnect: (server: McpServerInfo) => void | Promise<void>;
}) {
  const { t } = useI18n();
  const [tools, setTools] = React.useState<
    { name: string; description: string }[] | null
  >(null);
  const [toolsError, setToolsError] = React.useState("");
  const [instructionsDraft, setInstructionsDraft] = React.useState("");

  React.useEffect(() => {
    if (!server) return;
    setInstructionsDraft(server.instructions ?? "");
    let cancelled = false;
    setTools(null);
    setToolsError("");
    void (async () => {
      try {
        const { tools } = await testMcpServer(server.id);
        if (!cancelled) setTools(tools);
      } catch (err) {
        if (!cancelled) {
          setToolsError(
            err instanceof Error ? err.message : t("admin.mcp.testFailed"),
          );
        }
      }
    })();
    return () => {
      cancelled = true;
    };
    // Load once per server opening; draft syncs from that snapshot.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [server?.id]);

  async function handleToolToggle(toolName: string, enabledNext: boolean) {
    if (!server) return;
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

  async function handleSaveInstructions() {
    if (!server) return;
    try {
      await updateMcpServer(
        server.id,
        preservePayload(server, { instructions: instructionsDraft }),
      );
      toast.success(t("admin.mcp.instructionsSaved"));
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.mcp.instructionsFailed"),
      );
    }
  }

  return (
    <Dialog open={server !== null} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="grid max-h-[90vh] grid-rows-[auto_minmax(0,1fr)_auto_auto] sm:max-w-2xl">
        {server ? (
          <>
            <DialogHeader>
              <DialogTitle>{server.name}</DialogTitle>
              <DialogDescription>
                {server.transport === "stdio"
                  ? `${server.command ?? ""} ${(server.args ?? []).join(" ")}`.trim()
                  : (server.url ?? "")}
                {server.auth === "oauth"
                  ? ` · OAuth (${server.oauthConnected ? t("admin.mcp.oauthConnected") : t("admin.mcp.oauthNotConnected")})`
                  : ""}
              </DialogDescription>
            </DialogHeader>

            <div className="flex min-h-0 flex-col gap-1.5">
              <Label>{t("admin.mcp.tools")}</Label>
              {tools === null && !toolsError ? (
                <p className="text-xs text-muted-foreground">
                  {t("admin.mcp.toolsLoading")}
                </p>
              ) : toolsError ? (
                <p className="text-xs text-destructive">{toolsError}</p>
              ) : tools && tools.length === 0 ? (
                <p className="text-xs text-muted-foreground">
                  {t("admin.mcp.toolsEmpty")}
                </p>
              ) : (
                <div className="min-h-0 overflow-y-auto pr-1">
                  <div className="divide-y rounded-lg border">
                    {(tools ?? []).map((tool) => (
                      <div
                        key={tool.name}
                        className="grid grid-cols-[minmax(0,1fr)_auto] items-start gap-3 px-3 py-2"
                      >
                        <div className="min-w-0">
                          <p className="font-mono text-sm break-words">
                            {tool.name}
                          </p>
                          {tool.description ? (
                            <p
                              className="line-clamp-3 text-xs break-words text-muted-foreground"
                              title={tool.description}
                            >
                              {tool.description}
                            </p>
                          ) : null}
                        </div>
                        <span className="shrink-0 pt-0.5">
                          <Switch
                            checked={
                              !(server.disabledTools ?? []).includes(tool.name)
                            }
                            onCheckedChange={(next) =>
                              void handleToolToggle(tool.name, next)
                            }
                            aria-label={t("admin.mcp.toolEnable")}
                          />
                        </span>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </div>

            <div className="space-y-1.5">
              <Label htmlFor={`mcp-instructions-${server.id}`}>
                {t("admin.mcp.instructionsLabel")}
              </Label>
              <Textarea
                id={`mcp-instructions-${server.id}`}
                rows={3}
                value={instructionsDraft}
                onChange={(event) => setInstructionsDraft(event.target.value)}
                placeholder={t("admin.mcp.instructionsPlaceholder")}
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                onClick={() => void handleSaveInstructions()}
              >
                {t("admin.mcp.instructionsSave")}
              </Button>
            </div>

            <div className="flex flex-wrap items-center gap-2 border-t pt-3">
              {server.auth === "oauth" ? (
                server.oauthConnected ? (
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => void onDisconnect(server)}
                  >
                    {t("admin.mcp.oauthDisconnect")}
                  </Button>
                ) : (
                  <Button
                    type="button"
                    size="sm"
                    onClick={() => onConnect(server)}
                  >
                    {t("admin.mcp.oauthConnect")}
                  </Button>
                )
              ) : null}
              <span className="flex-1" />
              <Button
                type="button"
                variant="outline"
                size="sm"
                className="text-destructive hover:text-destructive"
                onClick={() => onUninstall(server)}
              >
                {t("capabilities.presetUninstall")}
              </Button>
            </div>
          </>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

/** Telegram plugin config modal: the caller's own bot (token, main agent,
 * allowed ids, task notices). Polling runs per user on the server. */
function TelegramPluginDialog({
  open,
  onOpenChange,
  config,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  config: TelegramConfig | undefined;
  onChanged: () => void | Promise<void>;
}) {
  const { t } = useI18n();
  const { all: agents, fetchAgents } = useAgentsStore();
  const [enabled, setEnabled] = React.useState(false);
  const [token, setToken] = React.useState("");
  const [mainAgentId, setMainAgentId] = React.useState("");
  const [allowedIds, setAllowedIds] = React.useState("");
  const [notifyTasks, setNotifyTasks] = React.useState(true);
  const [useMarkdownV2, setUseMarkdownV2] = React.useState(false);
  const [isSaving, setIsSaving] = React.useState(false);

  React.useEffect(() => {
    if (open) void fetchAgents();
  }, [open, fetchAgents]);

  React.useEffect(() => {
    if (!open || !config) return;
    setEnabled(config.enabled);
    setToken("");
    setMainAgentId(config.mainAgentId ?? "");
    setAllowedIds((config.allowedIds ?? []).join(", "));
    setNotifyTasks(config.notifyTasks);
    setUseMarkdownV2(config.useMarkdownV2 ?? false);
  }, [open, config?.enabled, config?.mainAgentId, config?.notifyTasks, config?.useMarkdownV2]);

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
        useMarkdownV2,
      });
      toast.success(t("admin.telegram.saved"));
      await onChanged();
      onOpenChange(false);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("admin.telegram.saveFailed"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{t("admin.telegram.title")}</DialogTitle>
          <DialogDescription>
            {t("admin.telegram.description")}
          </DialogDescription>
        </DialogHeader>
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
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={useMarkdownV2} onCheckedChange={setUseMarkdownV2} />
            {t("admin.telegram.useMarkdownV2")}
          </label>
          <Button
            type="button"
            disabled={isSaving}
            onClick={() => void handleSave()}
          >
            {isSaving ? t("app.loading") : t("admin.telegram.save")}
          </Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
