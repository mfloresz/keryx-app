import { PlusIcon, SparklesIcon, Trash2Icon, UploadIcon } from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import { PluginsTab } from "#/components/capabilities/plugins-tab";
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
import { Switch } from "#/components/ui/switch";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "#/components/ui/tabs";
import { Textarea } from "#/components/ui/textarea";
import { useI18n } from "#/i18n";
import {
  createSkill,
  deleteSkill,
  deleteSkillFile,
  importSkillBundleFiles,
  importSkillBundleZip,
  importSkillFromURL,
  importSkillMarkdown,
  listSkillFiles,
  listSkillsCatalog,
  setSkillActivation,
  updateSkill,
  upsertSkillFile,
  type GallerySkill,
  type SkillBundleFileInput,
  type SkillFileInfo,
} from "#/services/capabilities";
import { useAuth } from "#/stores/auth";

/**
 * Capabilities page: skills gallery (picoclaw-style cards, search, detail)
 * and the plugins catalog (MCP servers + tools). The page itself shows no
 * forms: creating or importing a skill happens in modals opened from the
 * gallery toolbar, mirroring the plugins tab.
 */
export function CapabilitiesPage() {
  const { t } = useI18n();
  const { user } = useAuth();
  const isAdmin = user?.role === "admin";
  const [tab, setTab] = React.useState<"skills" | "plugins">("skills");

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <div className="mx-auto w-full max-w-6xl space-y-6 px-4 py-6 sm:px-6">
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t("capabilities.title")}
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("capabilities.subtitle")}
          </p>
        </div>

        <Tabs
          value={tab}
          onValueChange={(value) => setTab(value as "skills" | "plugins")}
        >
          <TabsList className="h-auto gap-2 bg-transparent p-0">
            <TabsTrigger
              value="skills"
              className="rounded-full bg-muted px-4 py-1.5 text-sm data-active:bg-foreground data-active:text-background data-active:shadow-sm"
            >
              {t("capabilities.tabSkills")}
            </TabsTrigger>
            <TabsTrigger
              value="plugins"
              className="rounded-full bg-muted px-4 py-1.5 text-sm data-active:bg-foreground data-active:text-background data-active:shadow-sm"
            >
              {t("capabilities.tabPlugins")}
            </TabsTrigger>
          </TabsList>
        </Tabs>

        {tab === "skills" ? (
          <SkillsGallery isAdmin={isAdmin} />
        ) : (
          <PluginsTab />
        )}
      </div>
    </div>
  );
}

/** Catalog entries: every skill visible to the caller (own + shared) with
 * its effective state (active/mine/shared) for this user. */
type SkillListItem = GallerySkill;

function SkillsGallery({ isAdmin }: { isAdmin: boolean }) {
  const { t } = useI18n();
  const [skills, setSkills] = React.useState<SkillListItem[] | null>(null);
  const [query, setQuery] = React.useState("");
  const [detail, setDetail] = React.useState<SkillListItem | null>(null);
  const [createOpen, setCreateOpen] = React.useState(false);
  const [importOpen, setImportOpen] = React.useState(false);
  const [toDelete, setToDelete] = React.useState<SkillListItem | null>(null);
  const [isDeleting, setIsDeleting] = React.useState(false);

  const load = React.useCallback(async () => {
    try {
      setSkills(await listSkillsCatalog());
    } catch {
      setSkills([]);
    }
  }, []);

  React.useEffect(() => {
    void load();
  }, [load]);

  const filtered = (skills ?? []).filter((skill) => {
    const q = query.trim().toLowerCase();
    if (!q) return true;
    return (
      skill.name.toLowerCase().includes(q) ||
      (skill.description ?? "").toLowerCase().includes(q)
    );
  });
  const enabledCount = (skills ?? []).filter((s) => s.active !== false).length;

  // The card switch is the caller's personal activation choice.
  async function handleToggle(skill: SkillListItem, next: boolean) {
    try {
      const res = await setSkillActivation(skill.id, next);
      setSkills((current) =>
        (current ?? []).map((s) =>
          s.id === skill.id ? { ...s, active: res.active } : s,
        ),
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    }
  }

  async function handleDelete() {
    if (!toDelete) return;
    setIsDeleting(true);
    try {
      await deleteSkill(toDelete.id);
      setSkills((current) =>
        (current ?? []).filter((s) => s.id !== toDelete.id),
      );
      setToDelete(null);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.deleteFailed"),
      );
    } finally {
      setIsDeleting(false);
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <Input
          value={query}
          onChange={(event) => setQuery(event.target.value)}
          placeholder={t("capabilities.searchPlaceholder")}
          className="max-w-sm"
          aria-label={t("capabilities.searchPlaceholder")}
        />
        {skills !== null ? (
          <p className="text-xs text-muted-foreground">
            {t("capabilities.stats", {
              total: skills.length,
              enabled: enabledCount,
            })}
          </p>
        ) : null}
        <span className="ml-auto flex items-center gap-2">
          <Button
            type="button"
            variant="outline"
            onClick={() => setImportOpen(true)}
          >
            <UploadIcon className="size-4" />
            {t("capabilities.importButton")}
          </Button>
          <Button type="button" onClick={() => setCreateOpen(true)}>
            <PlusIcon className="size-4" />
            {t("capabilities.createButton")}
          </Button>
        </span>
      </div>

      <p className="text-xs text-muted-foreground">
        {t("capabilities.userHint")}
      </p>

      {skills === null ? (
        <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
      ) : filtered.length === 0 ? (
        <div className="flex flex-col items-center gap-2 py-12 text-center">
          <SparklesIcon className="size-8 text-muted-foreground" />
          <p className="text-sm font-medium">{t("capabilities.noResults")}</p>
          {skills.length === 0 ? (
            <span className="mt-1 flex items-center gap-2">
              <Button
                type="button"
                variant="outline"
                onClick={() => setImportOpen(true)}
              >
                <UploadIcon className="size-4" />
                {t("capabilities.importButton")}
              </Button>
              <Button type="button" onClick={() => setCreateOpen(true)}>
                <PlusIcon className="size-4" />
                {t("capabilities.createButton")}
              </Button>
            </span>
          ) : null}
        </div>
      ) : (
        <div className="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {filtered.map((skill) => (
            <div
              key={skill.id}
              className="flex flex-col gap-2 rounded-xl border bg-card p-4 shadow-sm transition-shadow hover:shadow-md"
            >
              <div className="flex items-start justify-between gap-2">
                <button
                  type="button"
                  className="min-w-0 text-left"
                  onClick={() => setDetail(skill)}
                >
                  <span className="block truncate font-medium">
                    {skill.name}
                  </span>
                </button>
                <span className="flex shrink-0 items-center gap-1">
                  <Switch
                    checked={skill.active !== false}
                    onCheckedChange={(next) => void handleToggle(skill, next)}
                    aria-label={t("capabilities.enabled")}
                  />
                  {skill.mine || (isAdmin && skill.shared) ? (
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="text-destructive"
                      aria-label={t("app.delete")}
                      onClick={() => setToDelete(skill)}
                    >
                      <Trash2Icon className="size-4" />
                    </Button>
                  ) : null}
                </span>
              </div>
              <div className="flex gap-1">
                {skill.mine ? (
                  <span className="rounded bg-primary/10 px-1.5 py-0.5 text-[10px] font-medium text-primary">
                    {t("capabilities.skillMine")}
                  </span>
                ) : null}
                {skill.shared ? (
                  <span className="rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium text-muted-foreground">
                    {t("capabilities.skillShared")}
                  </span>
                ) : null}
                {skill.agentId ? (
                  <span className="rounded bg-primary/10 px-1.5 py-0.5 text-xs font-medium text-primary">
                    {t("capabilities.skillPrivate", {
                      agent: skill.agentName || "?",
                    })}
                  </span>
                ) : null}
              </div>
              <p className="line-clamp-2 text-sm text-muted-foreground">
                {skill.description || t("capabilities.noDescription")}
              </p>
              {skill.allowedTools?.length ? (
                <div className="flex flex-wrap gap-1">
                  {skill.allowedTools.slice(0, 4).map((tool) => (
                    <span
                      key={tool}
                      className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px]"
                    >
                      {tool}
                    </span>
                  ))}
                  {skill.allowedTools.length > 4 ? (
                    <span className="text-[11px] text-muted-foreground">
                      +{skill.allowedTools.length - 4}
                    </span>
                  ) : null}
                </div>
              ) : null}
            </div>
          ))}
        </div>
      )}

      <CreateSkillDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onChanged={load}
      />

      <ImportSkillDialog
        open={importOpen}
        onOpenChange={setImportOpen}
        onChanged={load}
      />

      {detail ? (
        <SkillDetailDialog
          skill={detail}
          canEdit={Boolean(detail.mine || (isAdmin && detail.shared))}
          onChanged={load}
          onClose={() => setDetail(null)}
        />
      ) : null}

      <ConfirmDialog
        open={toDelete !== null}
        onOpenChange={(open) => {
          if (!open && !isDeleting) setToDelete(null);
        }}
        title={t("capabilities.deleteTitle")}
        description={t("capabilities.deleteDescription", {
          name: toDelete?.name ?? "",
        })}
        confirmLabel={isDeleting ? t("app.loading") : t("app.delete")}
        cancelLabel={t("app.cancel")}
        destructive
        onConfirm={() => void handleDelete()}
      />
    </div>
  );
}

function CreateSkillDialog({
  open,
  onOpenChange,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged: () => Promise<void>;
}) {
  const { t } = useI18n();
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [instructions, setInstructions] = React.useState("");
  const [enabled, setEnabled] = React.useState(true);
  const [shared, setShared] = React.useState(false);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setName("");
    setDescription("");
    setInstructions("");
    setEnabled(true);
    setShared(false);
  }, [open]);

  async function handleCreate() {
    setBusy(true);
    try {
      await createSkill({
        name: name.trim(),
        description: description.trim(),
        instructions,
        enabled,
        shared,
      });
      toast.success(t("capabilities.createSuccess"));
      onOpenChange(false);
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.createFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("capabilities.createButton")}</DialogTitle>
          <DialogDescription>
            {t("capabilities.createDialogDescription")}
          </DialogDescription>
        </DialogHeader>
        <div className="grid gap-3 sm:grid-cols-2">
          <div className="space-y-1.5">
            <Label htmlFor="skill-name">{t("capabilities.name")}</Label>
            <Input
              id="skill-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <Label htmlFor="skill-description">
              {t("capabilities.description")}
            </Label>
            <Input
              id="skill-description"
              value={description}
              onChange={(event) => setDescription(event.target.value)}
            />
          </div>
          <div className="space-y-1.5 sm:col-span-2">
            <Label htmlFor="skill-instructions">
              {t("capabilities.instructions")}
            </Label>
            <Textarea
              id="skill-instructions"
              value={instructions}
              onChange={(event) => setInstructions(event.target.value)}
              rows={6}
            />
          </div>
        </div>
        <div className="flex flex-wrap gap-4">
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={enabled} onCheckedChange={setEnabled} />
            {t("capabilities.enabled")}
          </label>
          <label className="flex items-center gap-2 text-sm">
            <Switch checked={shared} onCheckedChange={setShared} />
            {t("capabilities.sharedSkill")}
          </label>
        </div>
        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            disabled={busy}
            onClick={() => onOpenChange(false)}
          >
            {t("app.cancel")}
          </Button>
          <Button
            type="button"
            disabled={busy || !name.trim() || !instructions.trim()}
            onClick={() => void handleCreate()}
          >
            <PlusIcon className="size-4" />
            {busy ? t("app.loading") : t("capabilities.createButton")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ImportSkillDialog({
  open,
  onOpenChange,
  onChanged,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onChanged: () => Promise<void>;
}) {
  const { t } = useI18n();
  const [tab, setTab] = React.useState<"paste" | "url" | "bundle">("paste");
  const [shared, setShared] = React.useState(false);
  const [markdown, setMarkdown] = React.useState("");
  const [url, setUrl] = React.useState("");
  const [bundleFile, setBundleFile] = React.useState<File | null>(null);
  const [folderFiles, setFolderFiles] = React.useState<SkillBundleFileInput[]>(
    [],
  );
  // Bumping this key remounts the file inputs so their selection clears.
  const [bundleResetKey, setBundleResetKey] = React.useState(0);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    setTab("paste");
    setShared(false);
    setMarkdown("");
    setUrl("");
    setBundleFile(null);
    setFolderFiles([]);
    setBundleResetKey((key) => key + 1);
  }, [open]);

  async function handleFolderChange(
    event: React.ChangeEvent<HTMLInputElement>,
  ) {
    const picked = Array.from(event.target.files ?? []).filter(
      (f) =>
        f.size <= 1_000_000 &&
        !f.name.startsWith(".") &&
        !/\.(png|jpe?g|gif|webp|avif|ico|pdf|zip|gz|woff2?|ttf|mp[34])$/i.test(
          f.name,
        ),
    );
    const files = await Promise.all(
      picked.map(async (f) => ({
        path: f.webkitRelativePath || f.name,
        content: await f.text(),
      })),
    );
    setFolderFiles(files);
  }

  async function run(action: () => Promise<unknown>) {
    setBusy(true);
    try {
      await action();
      toast.success(t("capabilities.importSuccess"));
      onOpenChange(false);
      await onChanged();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.importFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("capabilities.importTitle")}</DialogTitle>
          <DialogDescription>
            {t("capabilities.importDialogDescription")}
          </DialogDescription>
        </DialogHeader>
        <label className="flex items-center gap-2 text-sm">
          <Switch checked={shared} onCheckedChange={setShared} />
          {t("capabilities.sharedSkill")}
        </label>
        <Tabs
          value={tab}
          onValueChange={(value) => {
            if (value === "paste" || value === "url" || value === "bundle") {
              setTab(value);
            }
          }}
        >
          <TabsList>
            <TabsTrigger value="paste">
              {t("capabilities.importTabPaste")}
            </TabsTrigger>
            <TabsTrigger value="url">
              {t("capabilities.importTabUrl")}
            </TabsTrigger>
            <TabsTrigger value="bundle">
              {t("capabilities.importTabBundle")}
            </TabsTrigger>
          </TabsList>
          <TabsContent value="paste" className="space-y-3 pt-3">
            <Textarea
              value={markdown}
              onChange={(event) => setMarkdown(event.target.value)}
              rows={10}
              placeholder="---&#10;name: my-skill&#10;description: ...&#10;---"
              aria-label={t("capabilities.importTabPaste")}
              className="font-mono text-xs"
            />
            <div className="flex justify-end">
              <Button
                type="button"
                disabled={busy || !markdown.trim()}
                onClick={() =>
                  void run(() => importSkillMarkdown(markdown, shared))
                }
              >
                <UploadIcon className="size-4" />
                {busy ? t("app.loading") : t("capabilities.importPaste")}
              </Button>
            </div>
          </TabsContent>
          <TabsContent value="url" className="space-y-3 pt-3">
            <div className="space-y-1.5">
              <Label htmlFor="skill-import-url">
                {t("capabilities.importUrlLabel")}
              </Label>
              <Input
                id="skill-import-url"
                value={url}
                onChange={(event) => setUrl(event.target.value)}
                placeholder="https://…/SKILL.md"
              />
            </div>
            <div className="flex justify-end">
              <Button
                type="button"
                disabled={busy || !url.trim()}
                onClick={() =>
                  void run(() => importSkillFromURL(url.trim(), shared))
                }
              >
                <UploadIcon className="size-4" />
                {busy ? t("app.loading") : t("capabilities.importUrl")}
              </Button>
            </div>
          </TabsContent>
          <TabsContent value="bundle" className="space-y-3 pt-3">
            <p className="text-xs text-muted-foreground">
              {t("capabilities.importBundleHint")}
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <Input
                key={`zip-${bundleResetKey}`}
                type="file"
                accept=".zip,application/zip,application/x-zip-compressed"
                aria-label={t("capabilities.importBundleZip")}
                className="max-w-xs"
                onChange={(event) =>
                  setBundleFile(event.target.files?.[0] ?? null)
                }
              />
              <Button
                type="button"
                variant="outline"
                disabled={busy || !bundleFile}
                onClick={() => {
                  if (!bundleFile) return;
                  void run(() => importSkillBundleZip(bundleFile));
                }}
              >
                {t("capabilities.importBundleZip")}
              </Button>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <input
                key={`folder-${bundleResetKey}`}
                type="file"
                ref={(el) => {
                  el?.setAttribute("webkitdirectory", "");
                  el?.setAttribute("directory", "");
                }}
                aria-label={t("capabilities.importFolder")}
                onChange={(event) => void handleFolderChange(event)}
                className="h-9 w-full max-w-xs rounded-md border border-input bg-transparent px-2.5 py-1.5 text-sm file:mr-2 file:border-0 file:bg-transparent file:text-sm file:font-medium"
              />
              <Button
                type="button"
                variant="outline"
                disabled={busy || folderFiles.length === 0}
                onClick={() =>
                  void run(() => importSkillBundleFiles(folderFiles, shared))
                }
              >
                {t("capabilities.importFolder")}
              </Button>
              {folderFiles.length > 0 ? (
                <span className="text-xs text-muted-foreground">
                  {t("capabilities.importFolderFiles", {
                    count: folderFiles.length,
                  })}
                </span>
              ) : null}
            </div>
          </TabsContent>
        </Tabs>
      </DialogContent>
    </Dialog>
  );
}

function SkillDetailDialog({
  skill,
  canEdit,
  onChanged,
  onClose,
}: {
  skill: SkillListItem;
  canEdit: boolean;
  onChanged: () => Promise<void>;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const instructions = skill.instructions;
  const [files, setFiles] = React.useState<SkillFileInfo[] | null>(null);
  const [filePath, setFilePath] = React.useState("");
  const [fileContent, setFileContent] = React.useState("");
  const [shared, setShared] = React.useState(Boolean(skill.shared));
  const [globalEnabled, setGlobalEnabled] = React.useState(
    skill.enabled !== false,
  );

  const loadFiles = React.useCallback(async () => {
    if (!canEdit) return;
    try {
      setFiles(await listSkillFiles(skill.id));
    } catch {
      setFiles([]);
    }
  }, [canEdit, skill.id]);

  async function handleSharedToggle(next: boolean) {
    setShared(next);
    try {
      await updateSkill(skill.id, {
        name: skill.name,
        description: skill.description,
        instructions: skill.instructions ?? "",
        allowedTools: skill.allowedTools ?? [],
        enabled: globalEnabled,
        shared: next,
      });
      await onChanged();
    } catch (err) {
      setShared(!next);
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    }
  }

  async function handleGlobalToggle(next: boolean) {
    setGlobalEnabled(next);
    try {
      await updateSkill(skill.id, {
        name: skill.name,
        description: skill.description,
        instructions: skill.instructions ?? "",
        allowedTools: skill.allowedTools ?? [],
        enabled: next,
        shared,
      });
      await onChanged();
    } catch (err) {
      setGlobalEnabled(!next);
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    }
  }

  React.useEffect(() => {
    void loadFiles();
  }, [loadFiles]);

  async function handleAddFile() {
    try {
      await upsertSkillFile(skill.id, filePath.trim(), fileContent);
      setFilePath("");
      setFileContent("");
      await loadFiles();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.fileFailed"),
      );
    }
  }

  async function handleDeleteFile(file: SkillFileInfo) {
    try {
      await deleteSkillFile(skill.id, file.id);
      await loadFiles();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.fileFailed"),
      );
    }
  }

  return (
    <Dialog open onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="max-h-[85vh] overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{skill.name}</DialogTitle>
          <DialogDescription>
            {skill.description || t("capabilities.noDescription")}
          </DialogDescription>
        </DialogHeader>
        {skill.allowedTools?.length ? (
          <div className="space-y-1.5">
            <Label>{t("capabilities.toolsLabel")}</Label>
            <div className="flex flex-wrap gap-1">
              {skill.allowedTools.map((tool) => (
                <span
                  key={tool}
                  className="rounded-md bg-muted px-1.5 py-0.5 font-mono text-[11px]"
                >
                  {tool}
                </span>
              ))}
            </div>
          </div>
        ) : null}
        <div className="space-y-1.5">
          <Label>{t("capabilities.instructions")}</Label>
          {instructions ? (
            <pre className="max-h-64 overflow-auto rounded-md border bg-muted/40 p-3 text-xs whitespace-pre-wrap">
              {instructions}
            </pre>
          ) : (
            <p className="text-xs text-muted-foreground">
              {t("capabilities.noInstructions")}
            </p>
          )}
        </div>
        {canEdit ? (
          <div className="flex flex-wrap gap-4">
            <label className="flex items-center gap-2 text-sm">
              <Switch
                checked={globalEnabled}
                onCheckedChange={(next) => void handleGlobalToggle(next)}
              />
              {t("capabilities.enabled")}
            </label>
            {!skill.agentId ? (
              <label className="flex items-center gap-2 text-sm">
                <Switch
                  checked={shared}
                  onCheckedChange={(next) => void handleSharedToggle(next)}
                />
                {t("capabilities.sharedSkill")}
              </label>
            ) : null}
          </div>
        ) : null}
        {canEdit ? (
          <div className="space-y-2">
            <Label>{t("capabilities.filesTitle")}</Label>
            {files === null ? (
              <p className="text-xs text-muted-foreground">
                {t("app.loading")}
              </p>
            ) : files.length === 0 ? (
              <p className="text-xs text-muted-foreground">
                {t("capabilities.noFiles")}
              </p>
            ) : (
              <div className="divide-y rounded-md border">
                {files.map((file) => (
                  <div
                    key={file.id}
                    className="flex items-center justify-between gap-2 px-3 py-1.5"
                  >
                    <span className="truncate font-mono text-xs">
                      {file.path}
                    </span>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon"
                      className="shrink-0 text-destructive"
                      aria-label={t("app.delete")}
                      onClick={() => void handleDeleteFile(file)}
                    >
                      <Trash2Icon className="size-3.5" />
                    </Button>
                  </div>
                ))}
              </div>
            )}
            <div className="grid gap-2 sm:grid-cols-[1fr_auto]">
              <Input
                value={filePath}
                onChange={(event) => setFilePath(event.target.value)}
                placeholder={t("capabilities.filePathPlaceholder")}
                aria-label={t("capabilities.filePath")}
                className="font-mono text-xs"
              />
              <Button
                type="button"
                variant="outline"
                size="sm"
                disabled={!filePath.trim()}
                onClick={() => void handleAddFile()}
              >
                {t("capabilities.addFile")}
              </Button>
            </div>
            <textarea
              value={fileContent}
              onChange={(event) => setFileContent(event.target.value)}
              rows={3}
              placeholder={t("capabilities.fileContentPlaceholder")}
              aria-label={t("capabilities.fileContentPlaceholder")}
              className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 font-mono text-xs shadow-sm focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
            />
          </div>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}
