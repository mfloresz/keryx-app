import * as React from "react";
import {
  BotIcon,
  CheckIcon,
  FileTextIcon,
  GlobeIcon,
  Link2Icon,
  PaletteIcon,
  PaperclipIcon,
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
import { listSkills, type SkillInfo } from "#/services/skills";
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

/**
 * Multi-select over the skills the admin enabled. When no skill exists the
 * section collapses to a subtle hint so users don't think it's broken.
 */
export function SkillsSection({
  selected,
  onChange,
}: {
  selected: string[];
  onChange: (skills: string[]) => void;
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

  if (skills !== null && skills.length === 0) {
    return (
      <p className="text-xs text-muted-foreground">
        {t("agents.skillsSection.emptyHint")}
      </p>
    );
  }

  if (skills === null) {
    return (
      <div className="space-y-1.5">
        <Label>{t("agents.skillsSection.label")}</Label>
        <Spinner />
      </div>
    );
  }

  return (
    <div className="space-y-1.5">
      <Label>{t("agents.skillsSection.label")}</Label>
      <div className="grid gap-1.5 sm:grid-cols-2">
        {skills.map((skill) => {
          const active = selected.includes(skill.name);
          return (
            <button
              key={skill.name}
              type="button"
              aria-pressed={active}
              onClick={() =>
                onChange(
                  active
                    ? selected.filter((name) => name !== skill.name)
                    : [...selected, skill.name],
                )
              }
              className={cn(
                "flex items-start gap-2 rounded-md border px-3 py-2 text-left text-sm transition-colors focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring",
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
