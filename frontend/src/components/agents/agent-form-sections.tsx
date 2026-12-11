import * as React from "react";
import {
  BotIcon,
  CheckIcon,
  FileTextIcon,
  GlobeIcon,
  Link2Icon,
  PaletteIcon,
  PaperclipIcon,
  PencilIcon,
  PlusIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import type { AgentKnowledge } from "#/components/chat/types";
import { Attachment, AttachmentMedia } from "#/components/ui/attachment";
import { Button } from "#/components/ui/button";
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { Spinner } from "#/components/ui/spinner";
import { useI18n } from "#/i18n";
import {
  deleteAgentKnowledge,
  uploadAgentKnowledge,
} from "#/services/agent-knowledge";
import { listMcpServers, type McpServerInfo } from "#/services/plugins";
import {
  decideSkillProposal,
  listAgentSkills,
  listSkillProposals,
  listSkills,
  type AgentSkillItem,
  type SkillInfo,
  type SkillProposalItem,
} from "#/services/skills";
import {
  createSkill,
  deleteSkill,
  importSkillMarkdown,
  updateSkill,
} from "#/services/capabilities";
import { Switch } from "#/components/ui/switch";
import { getAuthAdapter } from "#/services/runtime";
import {
  AGENT_ICON_MAP,
  getAgentHeaderColor,
} from "#/components/agents/agent-card";
import { cn } from "cn";

const MAX_STARTER_PROMPTS = 4;

const TOOLS = [
  {
    id: "web_search",
    icon: GlobeIcon,
    labelKey: "agents.toolsSection.webSearch",
  },
  {
    id: "fetch_url",
    icon: Link2Icon,
    labelKey: "agents.toolsSection.fetchUrl",
  },
  {
    id: "update_artifact",
    icon: PaletteIcon,
    labelKey: "agents.toolsSection.updateArtifact",
  },
  {
    id: "delegate",
    icon: BotIcon,
    labelKey: "agents.toolsSection.delegate",
  },
] as const;

/** Toggle chips for the extra tools the agent may use. */
export function ToolsSection({
  selected,
  onChange,
}: {
  selected: string[];
  onChange: (tools: string[]) => void;
}) {
  const { t } = useI18n();

  return (
    <div className="space-y-1.5">
      <Label>{t("agents.toolsSection.label")}</Label>
      <div className="flex flex-wrap gap-2">
        {TOOLS.map((tool) => {
          const active = selected.includes(tool.id);
          return (
            <Button
              key={tool.id}
              type="button"
              variant={active ? "default" : "outline"}
              size="sm"
              aria-pressed={active}
              onClick={() =>
                onChange(
                  active
                    ? selected.filter((id) => id !== tool.id)
                    : [...selected, tool.id],
                )
              }
            >
              {active ? (
                <CheckIcon className="size-4" />
              ) : (
                <tool.icon className="size-4" />
              )}
              {t(tool.labelKey)}
            </Button>
          );
        })}
      </div>
      <p className="text-xs text-muted-foreground">
        {t("agents.toolsSection.hint")}
      </p>
    </div>
  );
}

/** Per-agent MCP restriction: unrestricted (default) or an explicit
 * allowlist of the owner's MCP servers (empty allowlist = no MCPs). */
export function McpSection({
  restricted,
  serverIds,
  onChange,
}: {
  restricted: boolean;
  serverIds: string[];
  onChange: (restricted: boolean, serverIds: string[]) => void;
}) {
  const { t } = useI18n();
  const [servers, setServers] = React.useState<McpServerInfo[] | null>(null);

  React.useEffect(() => {
    let cancelled = false;
    void listMcpServers()
      .then((list) => {
        if (!cancelled) setServers(list);
      })
      .catch(() => {
        if (!cancelled) setServers([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  function toggle(id: string) {
    onChange(
      restricted,
      serverIds.includes(id)
        ? serverIds.filter((s) => s !== id)
        : [...serverIds, id],
    );
  }

  return (
    <div className="space-y-1.5">
      <div className="flex items-center justify-between gap-3">
        <Label>{t("agents.mcpSection.label")}</Label>
        <label className="flex items-center gap-2 text-sm">
          <Switch
            checked={restricted}
            onCheckedChange={(next) => onChange(next, serverIds)}
            aria-label={t("agents.mcpSection.restrict")}
          />
          {t("agents.mcpSection.restrict")}
        </label>
      </div>
      <p className="text-xs text-muted-foreground">
        {t("agents.mcpSection.hint")}
      </p>
      {servers === null ? (
        <Spinner />
      ) : servers.length === 0 ? (
        <p className="text-xs text-muted-foreground">
          {t("agents.mcpSection.empty")}
        </p>
      ) : (
        <div className="grid gap-1.5 sm:grid-cols-2">
          {servers.map((server) => {
            const active = serverIds.includes(server.id);
            return (
              <button
                key={server.id}
                type="button"
                aria-pressed={active}
                disabled={!restricted}
                onClick={() => toggle(server.id)}
                className={cn(
                  "flex items-start gap-2 rounded-md border px-3 py-2 text-left text-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:opacity-50",
                  active ? "border-primary/40 bg-primary/5" : "hover:bg-muted/50",
                )}
              >
                <span
                  className={cn(
                    "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded border",
                    active
                      ? "border-primary bg-primary text-primary-foreground"
                      : "border-input",
                  )}
                >
                  {active ? <CheckIcon className="size-3" /> : null}
                </span>
                <span className="min-w-0">
                  <span className="block truncate font-medium">
                    {server.name}
                  </span>
                  {!server.enabled ? (
                    <span className="block text-xs text-muted-foreground">
                      {t("agents.mcpSection.disabled")}
                    </span>
                  ) : null}
                </span>
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}

interface PresetOption {
  preset: string;
  label: string;
}

/**
 * Generation knobs pinned by the agent: model preset, sampling
 * temperature and the tool-loop step cap. Empty values keep the chat /
 * provider defaults.
 */
export function GenerationSection({
  modelId,
  onModelIdChange,
  temperature,
  onTemperatureChange,
  maxSteps,
  onMaxStepsChange,
  approvalMode = "ask",
  onApprovalModeChange,
}: {
  modelId: string;
  onModelIdChange: (value: string) => void;
  temperature: string;
  onTemperatureChange: (value: string) => void;
  maxSteps: string;
  onMaxStepsChange: (value: string) => void;
  approvalMode?: string;
  onApprovalModeChange?: (value: string) => void;
}) {
  const { t } = useI18n();
  const [presets, setPresets] = React.useState<PresetOption[] | null>(null);

  React.useEffect(() => {
    let cancelled = false;
    void (async () => {
      try {
        const auth = await getAuthAdapter();
        const res = await fetch("/api/models/presets", {
          headers: await auth.getAuthorizationHeaders(),
        });
        if (!res.ok) throw new Error("presets");
        const list = (await res.json()) as PresetOption[];
        if (!cancelled) setPresets(list);
      } catch {
        if (!cancelled) setPresets([]);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, []);

  const knownPreset = presets?.some((p) => p.preset === modelId);

  return (
    <div className="space-y-3">
      <Label>{t("agents.generation.label")}</Label>
      <div className="grid gap-3 sm:grid-cols-3">
        <div className="space-y-1.5">
          <Label htmlFor="agent-model">{t("agents.generation.model")}</Label>
          <select
            id="agent-model"
            value={modelId}
            onChange={(event) => onModelIdChange(event.target.value)}
            className="h-9 w-full rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          >
            <option value="">{t("agents.generation.modelDefault")}</option>
            {presets?.map((preset) => (
              <option key={preset.preset} value={preset.preset}>
                {preset.label}
              </option>
            ))}
            {modelId && !knownPreset && presets !== null ? (
              <option value={modelId}>{modelId}</option>
            ) : null}
          </select>
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="agent-temperature">
            {t("agents.generation.temperature")}
          </Label>
          <Input
            id="agent-temperature"
            type="number"
            min={0}
            max={2}
            step={0.1}
            value={temperature}
            onChange={(event) => onTemperatureChange(event.target.value)}
            placeholder={t("agents.generation.temperaturePlaceholder")}
          />
        </div>
        <div className="space-y-1.5">
          <Label htmlFor="agent-max-steps">
            {t("agents.generation.maxSteps")}
          </Label>
          <Input
            id="agent-max-steps"
            type="number"
            min={1}
            max={64}
            step={1}
            value={maxSteps}
            onChange={(event) => onMaxStepsChange(event.target.value)}
            placeholder={t("agents.generation.maxStepsPlaceholder")}
          />
        </div>
      </div>
      {onApprovalModeChange ? (
        <div className="max-w-xs space-y-1.5">
          <Label htmlFor="agent-approval-mode">
            {t("agents.generation.approvalLabel")}
          </Label>
          <select
            id="agent-approval-mode"
            value={approvalMode}
            onChange={(event) => onApprovalModeChange(event.target.value)}
            className="h-9 w-full rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          >
            <option value="ask">{t("agents.generation.approvalAsk")}</option>
            <option value="auto">{t("agents.generation.approvalAuto")}</option>
            <option value="never">
              {t("agents.generation.approvalNever")}
            </option>
          </select>
          <p className="text-xs text-muted-foreground">
            {t("agents.generation.approvalHint")}
          </p>
        </div>
      ) : null}
      <p className="text-xs text-muted-foreground">
        {t("agents.generation.hint")}
      </p>
    </div>
  );
}

/** A not-yet-created private skill drafted in the agent create form; the
 * form creates the agent first, then persists each draft bound to it. */
export interface PrivateSkillDraft {
  name: string;
  description: string;
  instructions: string;
}

/**
 * Skills of an agent, in two groups:
 * - Panel skills: multi-select over the caller's panel catalog (own +
 *   shared), bound by skill ID in the agent's skills list (preloaded and
 *   loadable in its runs).
 * - Private skills: bound to this agent alone (agentId set server-side).
 *   On the edit form (agentId given) they are listed with enable/delete
 *   and can be added manually or by pasting a SKILL.md. On the create
 *   form they are local drafts persisted right after the agent exists.
 * When no panel skill exists the panel group collapses to a hint, but the
 * private group still renders.
 */
export function SkillsSection({
  selected,
  onChange,
  agentId,
  draftPrivateSkills,
  onDraftPrivateSkillsChange,
}: {
  selected: string[];
  onChange: (skills: string[]) => void;
  agentId?: string;
  draftPrivateSkills?: PrivateSkillDraft[];
  onDraftPrivateSkillsChange?: (drafts: PrivateSkillDraft[]) => void;
}) {
  const { t } = useI18n();
  const [skills, setSkills] = React.useState<SkillInfo[] | null>(null);

  React.useEffect(() => {
    let cancelled = false;
    void listSkills()
      .then((list) => {
        if (!cancelled) setSkills(list);
      })
      .catch(() => {
        // A failed load renders the same hint as an empty catalog.
        if (!cancelled) setSkills([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const drafts = draftPrivateSkills ?? [];

  function updateDraft(index: number, patch: Partial<PrivateSkillDraft>) {
    onDraftPrivateSkillsChange?.(
      drafts.map((d, i) => (i === index ? { ...d, ...patch } : d)),
    );
  }

  return (
    <div className="space-y-4">
      <div className="space-y-1.5">
        <Label>{t("agents.skillsSection.label")}</Label>
        {skills === null ? (
          <Spinner />
        ) : skills.length === 0 ? (
          <p className="text-xs text-muted-foreground">
            {t("agents.skillsSection.emptyHint")}
          </p>
        ) : (
          <div className="grid gap-1.5 sm:grid-cols-2">
            {skills.map((skill) => {
              // Bindings are by skill ID: renaming a panel skill can never
              // break an agent's assignment.
              const active = selected.includes(skill.id);
              return (
                <button
                  key={skill.id}
                  type="button"
                  aria-pressed={active}
                  onClick={() =>
                    onChange(
                      active
                        ? selected.filter((id) => id !== skill.id)
                        : [...selected, skill.id],
                    )
                  }
                  className={cn(
                    "flex items-start gap-2 rounded-md border px-3 py-2 text-left text-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring",
                    active
                      ? "border-primary/40 bg-primary/5"
                      : "hover:bg-muted/50",
                  )}
                >
                  <span
                    className={cn(
                      "mt-0.5 flex size-4 shrink-0 items-center justify-center rounded border",
                      active
                        ? "border-primary bg-primary text-primary-foreground"
                        : "border-input",
                    )}
                  >
                    {active ? <CheckIcon className="size-3" /> : null}
                  </span>
                  <span className="min-w-0">
                    <span className="block truncate font-medium">
                      {skill.name}
                    </span>
                    {skill.description ? (
                      <span className="block truncate text-xs text-muted-foreground">
                        {skill.description}
                      </span>
                    ) : null}
                  </span>
                </button>
              );
            })}
          </div>
        )}
      </div>

      {agentId ? (
        <PrivateSkillsManager agentId={agentId} />
      ) : onDraftPrivateSkillsChange ? (
        <div className="space-y-2">
          <Label>{t("agents.skillsSection.privateLabel")}</Label>
          <p className="text-xs text-muted-foreground">
            {t("agents.skillsSection.privateDraftHint")}
          </p>
          {drafts.map((draft, index) => (
            <div key={index} className="space-y-1.5 rounded-md border p-3">
              <div className="flex gap-2">
                <Input
                  value={draft.name}
                  onChange={(e) => updateDraft(index, { name: e.target.value })}
                  placeholder={t("agents.skillsSection.privateName")}
                  aria-label={t("agents.skillsSection.privateName")}
                  maxLength={120}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon"
                  aria-label={t("app.delete")}
                  className="shrink-0"
                  onClick={() =>
                    onDraftPrivateSkillsChange(
                      drafts.filter((_, i) => i !== index),
                    )
                  }
                >
                  <XIcon />
                </Button>
              </div>
              <Input
                value={draft.description}
                onChange={(e) =>
                  updateDraft(index, { description: e.target.value })
                }
                placeholder={t("agents.skillsSection.privateDescription")}
                aria-label={t("agents.skillsSection.privateDescription")}
                maxLength={500}
              />
              <textarea
                value={draft.instructions}
                onChange={(e) =>
                  updateDraft(index, { instructions: e.target.value })
                }
                placeholder={t("agents.skillsSection.privateInstructions")}
                aria-label={t("agents.skillsSection.privateInstructions")}
                rows={4}
                className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
              />
            </div>
          ))}
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={() =>
              onDraftPrivateSkillsChange([
                ...drafts,
                { name: "", description: "", instructions: "" },
              ])
            }
          >
            <PlusIcon className="size-4" />
            {t("agents.skillsSection.addPrivate")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

/** Private (agent-bound) skills of an existing agent: list with
 * enable/delete, manual create, and SKILL.md paste import. */
function PrivateSkillsManager({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const [privates, setPrivates] = React.useState<AgentSkillItem[] | null>(null);
  const [proposals, setProposals] = React.useState<SkillProposalItem[]>([]);
  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [instructions, setInstructions] = React.useState("");
  const [importText, setImportText] = React.useState("");
  const [busy, setBusy] = React.useState(false);
  // Inline edit of one private skill (name/desc/instructions); the agent
  // binding is immutable server-side, so this edits content only.
  const [editingId, setEditingId] = React.useState<string | null>(null);
  const [editName, setEditName] = React.useState("");
  const [editDescription, setEditDescription] = React.useState("");
  const [editInstructions, setEditInstructions] = React.useState("");

  const reload = React.useCallback(async () => {
    try {
      const items = await listAgentSkills(agentId);
      setPrivates(items.filter((item) => item.origin === "private"));
    } catch {
      setPrivates([]);
    }
  }, [agentId]);

  const reloadProposals = React.useCallback(async () => {
    try {
      setProposals(await listSkillProposals(agentId, "pending"));
    } catch {
      setProposals([]);
    }
  }, [agentId]);

  React.useEffect(() => {
    void reloadProposals();
  }, [reloadProposals]);

  React.useEffect(() => {
    let cancelled = false;
    void listAgentSkills(agentId)
      .then((items) => {
        if (!cancelled)
          setPrivates(items.filter((item) => item.origin === "private"));
      })
      .catch(() => {
        if (!cancelled) setPrivates([]);
      });
    return () => {
      cancelled = true;
    };
  }, [agentId]);

  async function handleAdd() {
    if (!name.trim() || !instructions.trim()) return;
    setBusy(true);
    try {
      await createSkill({
        name: name.trim(),
        description: description.trim(),
        instructions: instructions.trim(),
        enabled: true,
        agentId,
      });
      setName("");
      setDescription("");
      setInstructions("");
      await reload();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.createFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  async function handleImport() {
    if (!importText.trim()) return;
    setBusy(true);
    try {
      await importSkillMarkdown(importText, false, agentId);
      setImportText("");
      await reload();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.importFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  async function handleToggle(item: AgentSkillItem, enabled: boolean) {
    try {
      await updateSkill(item.id, {
        name: item.name,
        description: item.description ?? "",
        instructions: item.instructions ?? "",
        allowedTools: item.allowedTools ?? [],
        enabled,
        shared: false,
      });
      setPrivates((current) =>
        (current ?? []).map((p) =>
          p.id === item.id ? { ...p, enabled, active: enabled } : p,
        ),
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    }
  }

  function startEdit(item: AgentSkillItem) {
    setEditingId(item.id);
    setEditName(item.name);
    setEditDescription(item.description ?? "");
    setEditInstructions(item.instructions ?? "");
  }

  async function handleEditSave(item: AgentSkillItem) {
    if (!editName.trim() || !editInstructions.trim()) return;
    setBusy(true);
    try {
      await updateSkill(item.id, {
        name: editName.trim(),
        description: editDescription.trim(),
        instructions: editInstructions.trim(),
        allowedTools: item.allowedTools ?? [],
        enabled: item.enabled !== false,
        shared: false,
      });
      setEditingId(null);
      await reload();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  async function handleDecide(proposal: SkillProposalItem, accept: boolean) {
    try {
      await decideSkillProposal(agentId, proposal.id, accept);
      await reloadProposals();
      if (accept) await reload();
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.updateFailed"),
      );
    }
  }

  async function handleDelete(item: AgentSkillItem) {
    try {
      await deleteSkill(item.id);
      setPrivates((current) =>
        (current ?? []).filter((p) => p.id !== item.id),
      );
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("capabilities.deleteFailed"),
      );
    }
  }

  return (
    <div className="space-y-2">
      <Label>{t("agents.skillsSection.privateLabel")}</Label>
      <p className="text-xs text-muted-foreground">
        {t("agents.skillsSection.privateHint")}
      </p>

      {privates === null ? (
        <Spinner />
      ) : privates.length > 0 ? (
        <div className="space-y-1.5">
          {privates.map((item) => (
            <div key={item.id} className="rounded-md border px-3 py-2">
              <div className="flex items-center gap-2">
                <span className="min-w-0 flex-1">
                  <span className="block truncate text-sm font-medium">
                    {item.name}
                  </span>
                  {item.description ? (
                    <span className="block truncate text-xs text-muted-foreground">
                      {item.description}
                    </span>
                  ) : null}
                </span>
                <Switch
                  checked={item.enabled !== false}
                  onCheckedChange={(next) => void handleToggle(item, next)}
                  aria-label={t("capabilities.enabled")}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("agents.skillsSection.editPrivate")}
                  onClick={() =>
                    editingId === item.id ? setEditingId(null) : startEdit(item)
                  }
                >
                  <PencilIcon />
                </Button>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("app.delete")}
                  className="text-destructive"
                  onClick={() => void handleDelete(item)}
                >
                  <XIcon />
                </Button>
              </div>
              {editingId === item.id ? (
                <div className="mt-2 space-y-1.5 border-t pt-2">
                  <Input
                    value={editName}
                    onChange={(e) => setEditName(e.target.value)}
                    placeholder={t("agents.skillsSection.privateName")}
                    aria-label={t("agents.skillsSection.privateName")}
                    maxLength={120}
                  />
                  <Input
                    value={editDescription}
                    onChange={(e) => setEditDescription(e.target.value)}
                    placeholder={t("agents.skillsSection.privateDescription")}
                    aria-label={t("agents.skillsSection.privateDescription")}
                    maxLength={500}
                  />
                  <textarea
                    value={editInstructions}
                    onChange={(e) => setEditInstructions(e.target.value)}
                    placeholder={t("agents.skillsSection.privateInstructions")}
                    aria-label={t("agents.skillsSection.privateInstructions")}
                    rows={5}
                    className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                  />
                  <div className="flex gap-2">
                    <Button
                      type="button"
                      size="sm"
                      disabled={
                        busy || !editName.trim() || !editInstructions.trim()
                      }
                      onClick={() => void handleEditSave(item)}
                    >
                      {t("app.save")}
                    </Button>
                    <Button
                      type="button"
                      variant="outline"
                      size="sm"
                      disabled={busy}
                      onClick={() => setEditingId(null)}
                    >
                      {t("app.cancel")}
                    </Button>
                  </div>
                </div>
              ) : null}
            </div>
          ))}
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          {t("agents.skillsSection.noPrivate")}
        </p>
      )}

      {proposals.length > 0 ? (
        <div className="space-y-1.5">
          <Label>{t("agents.skillsSection.proposalsLabel")}</Label>
          {proposals.map((proposal) => (
            <div
              key={proposal.id}
              className="rounded-md border border-amber-500/40 bg-amber-500/5 px-3 py-2"
            >
              <p className="text-sm">
                <span className="font-medium">
                  {proposal.action} · {proposal.name}
                </span>
              </p>
              {proposal.warnings?.map((warning) => (
                <p key={warning} className="text-xs text-amber-600">
                  {t("agents.skillsSection.proposalWarning")}: {warning}
                </p>
              ))}
              {proposal.instructions ? (
                <pre className="mt-1 max-h-32 overflow-auto rounded-md bg-muted/40 p-2 text-xs whitespace-pre-wrap">
                  {proposal.instructions}
                </pre>
              ) : null}
              <div className="mt-2 flex gap-2">
                <Button
                  type="button"
                  size="sm"
                  onClick={() => void handleDecide(proposal, true)}
                >
                  {t("agents.skillsSection.proposalApprove")}
                </Button>
                <Button
                  type="button"
                  variant="outline"
                  size="sm"
                  onClick={() => void handleDecide(proposal, false)}
                >
                  {t("agents.skillsSection.proposalReject")}
                </Button>
              </div>
            </div>
          ))}
        </div>
      ) : null}

      <div className="space-y-1.5 rounded-md border p-3">
        <Input
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder={t("agents.skillsSection.privateName")}
          aria-label={t("agents.skillsSection.privateName")}
          maxLength={120}
        />
        <Input
          value={description}
          onChange={(e) => setDescription(e.target.value)}
          placeholder={t("agents.skillsSection.privateDescription")}
          aria-label={t("agents.skillsSection.privateDescription")}
          maxLength={500}
        />
        <textarea
          value={instructions}
          onChange={(e) => setInstructions(e.target.value)}
          placeholder={t("agents.skillsSection.privateInstructions")}
          aria-label={t("agents.skillsSection.privateInstructions")}
          rows={4}
          className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || !name.trim() || !instructions.trim()}
          onClick={() => void handleAdd()}
        >
          <PlusIcon className="size-4" />
          {t("agents.skillsSection.addPrivate")}
        </Button>
      </div>

      <div className="space-y-1.5">
        <textarea
          value={importText}
          onChange={(e) => setImportText(e.target.value)}
          placeholder={t("agents.skillsSection.privateImportPlaceholder")}
          aria-label={t("agents.skillsSection.privateImportPlaceholder")}
          rows={3}
          className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 font-mono text-xs shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
        />
        <Button
          type="button"
          variant="outline"
          size="sm"
          disabled={busy || !importText.trim()}
          onClick={() => void handleImport()}
        >
          {t("agents.skillsSection.privateImportButton")}
        </Button>
      </div>
    </div>
  );
}

/** Dynamic list of first-message suggestions (max 4). */
export function StarterPromptsSection({
  prompts,
  onChange,
}: {
  prompts: string[];
  onChange: (prompts: string[]) => void;
}) {
  const { t } = useI18n();

  function updatePrompt(index: number, value: string) {
    onChange(prompts.map((p, i) => (i === index ? value : p)));
  }

  return (
    <div className="space-y-1.5">
      <Label>{t("agents.starterPrompts.label")}</Label>
      {prompts.map((prompt, index) => (
        <div key={index} className="flex gap-2">
          <Input
            value={prompt}
            onChange={(event) => updatePrompt(index, event.target.value)}
            placeholder={t("agents.starterPrompts.placeholder")}
            maxLength={200}
          />
          <Button
            type="button"
            variant="ghost"
            size="icon"
            aria-label={t("app.delete")}
            className="shrink-0"
            onClick={() =>
              onChange(prompts.filter((_, i) => i !== index))
            }
          >
            <XIcon />
          </Button>
        </div>
      ))}
      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={prompts.length >= MAX_STARTER_PROMPTS}
        onClick={() => onChange([...prompts, ""])}
      >
        <PlusIcon className="size-4" />
        {t("agents.starterPrompts.add")}
      </Button>
    </div>
  );
}

function formatBytes(size: number): string {
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(0)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

/**
 * Knowledge files for the agent (edit page only, the agent needs an id).
 * Uploads use the same multipart shape as chat attachments.
 */
export function KnowledgeSection({
  agentId,
  knowledge,
  onKnowledgeChange,
}: {
  agentId: string;
  knowledge: AgentKnowledge[];
  onKnowledgeChange: (knowledge: AgentKnowledge[]) => void;
}) {
  const { t } = useI18n();
  const [isUploading, setIsUploading] = React.useState(false);
  const [deletingId, setDeletingId] = React.useState<string | null>(null);
  const fileInputRef = React.useRef<HTMLInputElement>(null);

  async function handleFiles(fileList: FileList | null) {
    const files = Array.from(fileList ?? []);
    if (!files.length) return;
    setIsUploading(true);
    try {
      const uploaded = await uploadAgentKnowledge(agentId, files);
      onKnowledgeChange([...knowledge, ...uploaded]);
    } catch (err) {
      toast.error(
        err instanceof Error
          ? err.message
          : t("agents.knowledge.uploadFailed"),
      );
    } finally {
      setIsUploading(false);
    }
  }

  async function handleDelete(file: AgentKnowledge) {
    setDeletingId(file.id);
    try {
      await deleteAgentKnowledge(agentId, file.id);
      onKnowledgeChange(knowledge.filter((f) => f.id !== file.id));
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.knowledge.deleteFailed"),
      );
    } finally {
      setDeletingId(null);
    }
  }

  return (
    <div className="space-y-1.5">
      <Label>{t("agents.knowledge.label")}</Label>
      <p className="text-xs text-muted-foreground">
        {t("agents.knowledge.hint")}
      </p>

      {knowledge.length > 0 ? (
        <div className="flex flex-wrap gap-2">
          {knowledge.map((file) => (
            <Attachment key={file.id} size="sm">
              <AttachmentMedia variant="icon">
                <FileTextIcon />
              </AttachmentMedia>
              <span className="max-w-40 truncate text-xs">
                {file.filename}
              </span>
              <span className="text-xs text-muted-foreground">
                {formatBytes(file.size)}
              </span>
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                aria-label={t("app.delete")}
                disabled={deletingId === file.id}
                onClick={() => void handleDelete(file)}
              >
                {deletingId === file.id ? <Spinner /> : <XIcon />}
              </Button>
            </Attachment>
          ))}
        </div>
      ) : null}

      <Button
        type="button"
        variant="outline"
        size="sm"
        disabled={isUploading}
        onClick={() => fileInputRef.current?.click()}
      >
        {isUploading ? (
          <Spinner className="size-4" />
        ) : (
          <PaperclipIcon className="size-4" />
        )}
        {isUploading
          ? t("agents.knowledge.uploading")
          : t("agents.knowledge.add")}
      </Button>

      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="sr-only"
        onChange={(event) => {
          void handleFiles(event.target.files);
          event.target.value = "";
        }}
      />
    </div>
  );
}

const ICON_OPTIONS: Array<{ value: string; icon: typeof BotIcon }> = [
  { value: "", icon: BotIcon },
  ...Object.entries(AGENT_ICON_MAP).map(([value, icon]) => ({ value, icon })),
];

/**
 * Identity block for the agent forms (rakazo create-bot style): a large
 * live avatar preview, a centered name field, description, and a visual
 * icon picker instead of a free-text icon name.
 */
export function AgentIdentityFields({
  name,
  onName,
  description,
  onDescription,
  icon,
  onIcon,
  agentKey,
}: {
  name: string;
  onName: (value: string) => void;
  description: string;
  onDescription: (value: string) => void;
  icon: string;
  onIcon: (value: string) => void;
  agentKey: string;
}) {
  const { t } = useI18n();
  const PreviewIcon = AGENT_ICON_MAP[icon.toLowerCase().trim()] ?? BotIcon;

  return (
    <div className="flex flex-col items-center gap-4 rounded-xl border bg-card p-5">
      <span
        className="flex size-24 items-center justify-center rounded-full shadow-sm"
        style={{
          backgroundColor: getAgentHeaderColor(
            agentKey || "new-agent",
            "user_custom",
          ),
        }}
      >
        <PreviewIcon className="size-12 text-background drop-shadow-sm" />
      </span>
      <div className="w-full max-w-sm space-y-1.5">
        <Label htmlFor="agent-name" className="sr-only">
          {t("agents.identity.name")}
        </Label>
        <Input
          id="agent-name"
          value={name}
          onChange={(event) => onName(event.target.value)}
          placeholder={t("agents.identity.namePlaceholder")}
          required
          maxLength={80}
          className="text-center text-lg"
        />
      </div>
      <Input
        value={description}
        onChange={(event) => onDescription(event.target.value)}
        placeholder={t("agents.identity.descriptionPlaceholder")}
        aria-label={t("agents.identity.description")}
        maxLength={300}
        className="max-w-md text-center"
      />
      <div className="space-y-1.5">
        <Label className="block text-center">
          {t("agents.identity.icon")}
        </Label>
        <div className="flex flex-wrap justify-center gap-1.5">
          {ICON_OPTIONS.map((option) => {
            const OptionIcon = option.icon;
            const active = icon === option.value;
            return (
              <button
                key={option.value || "default"}
                type="button"
                aria-pressed={active}
                aria-label={option.value || t("agents.identity.icon")}
                onClick={() => onIcon(option.value)}
                className={cn(
                  "flex size-10 items-center justify-center rounded-full border transition-colors hover:bg-accent",
                  active && "bg-accent ring-2 ring-primary",
                )}
              >
                <OptionIcon className="size-5" />
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}

const PROMPT_TAGS = ["{username}", "{date}", "{datetime}", "{language}"];

/** Insertable prompt tags ({username}, {date}, …) for the system prompt. */
export function PromptTagsRow({
  targetId,
  onChange,
}: {
  targetId: string;
  onChange: (value: string) => void;
}) {
  const { t } = useI18n();

  function insert(tag: string) {
    const el = document.getElementById(
      targetId,
    ) as HTMLTextAreaElement | null;
    if (!el) return;
    const start = el.selectionStart ?? el.value.length;
    const end = el.selectionEnd ?? start;
    onChange(el.value.slice(0, start) + tag + el.value.slice(end));
    requestAnimationFrame(() => {
      el.focus();
      const pos = start + tag.length;
      el.setSelectionRange(pos, pos);
    });
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-xs text-muted-foreground">
        {t("admin.prompts.availableTags")}
      </span>
      {PROMPT_TAGS.map((tag) => (
        <button
          key={tag}
          type="button"
          onClick={() => insert(tag)}
          className="rounded-md border bg-muted px-1.5 py-0.5 font-mono text-[11px] transition-colors hover:bg-accent"
        >
          {tag}
        </button>
      ))}
    </div>
  );
}
