import {
  CheckIcon,
  ChevronDownIcon,
  FlaskConicalIcon,
  FolderIcon,
  GlobeIcon,
  PaperclipIcon,
  PlugIcon,
  PlusIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  SquareIcon,
  XIcon,
} from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import {
  filterSkills,
  parseSkillTrigger,
  removeSkillTrigger,
} from "#/components/chat/skill-slash-mention";
import { SkillSlashPicker } from "#/components/chat/skill-slash-picker";
import type {
  ChatProject,
  PendingAttachment,
  PublicModelPreset,
} from "#/components/chat/types";
import { McpServerIcon } from "#/components/mcp/mcp-server-icon";
import { Attachment, AttachmentMedia } from "#/components/ui/attachment";
import { Button } from "#/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "#/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "#/components/ui/dropdown-menu";
import { Input } from "#/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupTextarea,
} from "#/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "#/components/ui/select";
import { Spinner } from "#/components/ui/spinner";
import { useI18n } from "#/i18n";
import {
  convertToMarkdown,
  isConvertible,
} from "#/services/document-conversion";
import { listMcpServers, type McpServerInfo } from "#/services/plugins";
import { listSkills, type SkillInfo } from "#/services/skills";

const DOCUMENT_ACCEPT =
  ".pdf,.txt,.md,.doc,.docx,.docm,.odt,.ods,.odp,.ppt,.pptx,.pptm,.ppsx,.ppsm,.xls,.xlsx,.xlsm,.rtf,.epub,.csv,.json,.xml,.html,.css,.js,.ts,.py,.java,.cpp,.go,.rs";

const MAX_FILES = 3;

/** Mirrors the backend limit on pinned skills per message (maxPinnedSkills
 * in internal/api/router_chats.go); the API rejects more than this. */
const MAX_PINNED_SKILLS = 5;

const PRESET_DESCRIPTION_KEYS: Record<
  string,
  { title: string; subtitle: string }
> = {
  fast: { title: "chat.presetFast", subtitle: "chat.presetFastDesc" },
  reflect: { title: "chat.presetReflect", subtitle: "chat.presetReflectDesc" },
  extended_context: {
    title: "chat.presetExtended",
    subtitle: "chat.presetExtendedDesc",
  },
};

/**
 * Search box pinned at the top of a `+` submenu (skills/plugins). It
 * lives inside a Base UI menu popup, whose own keyboard handling
 * (typeahead, arrows) listens on the popup and would otherwise swallow
 * the typed query. A capture-phase native listener on the input stops
 * those keys from bubbling to the menu (Escape still closes it), and the
 * input grabs focus once the submenu mounts so typing filters at once.
 */
function MenuSearchInput({
  value,
  onChange,
  placeholder,
  ariaLabel,
}: {
  value: string;
  onChange: (value: string) => void;
  placeholder: string;
  ariaLabel: string;
}) {
  const inputRef = React.useRef<HTMLInputElement>(null);

  React.useEffect(() => {
    const el = inputRef.current;
    if (!el) return undefined;
    const stopMenuKeys = (event: KeyboardEvent) => {
      if (event.key !== "Escape") event.stopPropagation();
    };
    el.addEventListener("keydown", stopMenuKeys, true);
    const raf = requestAnimationFrame(() => el.focus());
    return () => {
      el.removeEventListener("keydown", stopMenuKeys, true);
      cancelAnimationFrame(raf);
    };
  }, []);

  return (
    <div className="relative">
      <SearchIcon
        aria-hidden
        className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground"
      />
      <Input
        ref={inputRef}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        aria-label={ariaLabel}
        className="h-9 border-0 bg-transparent pr-2 pl-8 shadow-none focus-visible:ring-0"
      />
    </div>
  );
}

export interface ChatPromptInputProps {
  status: "ready" | "streaming" | "submitted" | "error";
  preset: string;
  presets: PublicModelPreset[];
  webSearch?: boolean;
  webSearchGloballyEnabled?: boolean;
  projects?: ChatProject[];
  projectId?: string | null;
  /** Agent of this chat, when any: the skill picker then lists that
   * agent's effective skills (private + assigned) for pinning. */
  agentId?: string;
  /**
   * Request from the parent to set the composer text (starter prompt
   * chips). The nonce makes each request unique.
   */
  prefill?: { text: string; nonce: number } | null;
  /** Called when the user sends a message while a run is streaming (steering). */
  onSteer?: (text: string) => void;
  /**
   * The chat's persisted permission choice ("ask" | "full"). Controlled
   * when the parent passes it (it persists it per chat, like the preset);
   * without a prop the composer keeps its own state for the session.
   */
  approvalMode?: string;
  onApprovalModeChange?: (mode: string) => void;
  /**
   * The chat's persisted pinned plugin selection (MCP server
   * ids). Controlled when the parent passes them (it persists every
   * change per chat); without props the composer keeps its own state.
   */
  pinnedPlugins?: string[];
  onPinnedPluginsChange?: (plugins: string[]) => void;
  onSubmit: (payload: {
    text: string;
    files: PendingAttachment[];
    webSearch: boolean;
    pinnedSkills: string[];
    pinnedPlugins: string[];
    /** The chat's approval choice: "ask" (default) or "full". */
    approvalMode: string;
  }) => void;
  onStop: () => void;
  onPresetChange: (preset: string) => void;
  onProjectChange: (projectId: string | null) => void;
  onCreateProject: () => void;
}

export function ChatPromptInput({
  status,
  preset,
  presets,
  webSearch,
  webSearchGloballyEnabled,
  projects,
  projectId,
  agentId,
  prefill,
  approvalMode: approvalModeProp,
  onApprovalModeChange,
  pinnedPlugins: pinnedPluginsProp,
  onPinnedPluginsChange,
  onSubmit,
  onSteer,
  onStop,
  onPresetChange,
  onProjectChange,
  onCreateProject,
}: ChatPromptInputProps) {
  const { t } = useI18n();
  const [text, setText] = React.useState("");
  const [files, setFiles] = React.useState<PendingAttachment[]>([]);
  const [useWebSearch, setUseWebSearch] = React.useState(webSearch ?? false);
  // Skills are fetched once and cached. Pinned skills are per-message:
  // they ride the next send, are stamped on that user message, and clear
  // afterwards. (Plugins below persist per chat instead.)
  const [skills, setSkills] = React.useState<SkillInfo[]>([]);
  const [pinnedSkills, setPinnedSkills] = React.useState<string[]>([]);
  // Configured MCP servers (plugins), fetched once like the skills. Only
  // enabled ones are offered; Telegram is a builtin plugin with its own
  // config endpoint (not an MCP server), so it never appears here.
  const [plugins, setPlugins] = React.useState<McpServerInfo[]>([]);
  const [uncontrolledPinnedPlugins, setUncontrolledPinnedPlugins] =
    React.useState<string[]>([]);
  const pinnedPlugins = pinnedPluginsProp ?? uncontrolledPinnedPlugins;
  function pickPinnedPlugins(next: string[]) {
    setUncontrolledPinnedPlugins(next);
    onPinnedPluginsChange?.(next);
  }
  // Permission choice, offered only while a plugin is pinned (below).
  // It persists per chat (the parent owns the persisted value via the
  // approvalMode prop, like the preset); the internal state is only the
  // fallback for uncontrolled use.
  const [uncontrolledApprovalMode, setUncontrolledApprovalMode] =
    React.useState<"ask" | "full">("ask");
  const approvalMode: "ask" | "full" =
    approvalModeProp === "full" || approvalModeProp === "ask"
      ? approvalModeProp
      : uncontrolledApprovalMode;
  function pickApprovalMode(mode: "ask" | "full") {
    setUncontrolledApprovalMode(mode);
    onApprovalModeChange?.(mode);
  }
  // Search text inside the `+` menu's skills/plugins submenus.
  const [skillQuery, setSkillQuery] = React.useState("");
  const [pluginQuery, setPluginQuery] = React.useState("");
  // Slash skill picker: the caret position drives the `/query` trigger
  // parse; Escape/blur dismiss it for the current trigger signature.
  const [caret, setCaret] = React.useState(0);
  const [activeSkillIndex, setActiveSkillIndex] = React.useState(0);
  const [dismissedTrigger, setDismissedTrigger] = React.useState<string | null>(
    null,
  );
  const textareaRef = React.useRef<HTMLTextAreaElement>(null);
  const pendingCaretRef = React.useRef<number | null>(null);
  const skillPickerId = React.useId();
  const [isDragging, setIsDragging] = React.useState(false);
  const [unsupportedImageOpen, setUnsupportedImageOpen] = React.useState(false);
  const fileInputRef = React.useRef<HTMLInputElement>(null);
  const prefillNonceRef = React.useRef(0);

  React.useEffect(() => {
    if (!prefill || prefill.nonce === prefillNonceRef.current) return;
    prefillNonceRef.current = prefill.nonce;
    setText(prefill.text);
  }, [prefill]);

  React.useEffect(() => {
    let cancelled = false;
    void listSkills(agentId)
      .then((list) => {
        if (!cancelled) setSkills(list);
      })
      .catch(() => {
        // Without the catalog the slash picker simply never opens.
        if (!cancelled) setSkills([]);
      });
    return () => {
      cancelled = true;
    };
  }, [agentId]);

  React.useEffect(() => {
    let cancelled = false;
    void listMcpServers()
      .then((list) => {
        if (!cancelled) setPlugins(list.filter((server) => server.enabled));
      })
      .catch(() => {
        // Without the catalog the Plugins submenu simply never appears.
        if (!cancelled) setPlugins([]);
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const selectedPreset = presets.find((p) => p.preset === preset);
  // The trigger shows the readable label of the selected preset.
  const presetItems = React.useMemo(
    () => Object.fromEntries(presets.map((p) => [p.preset, p.label])),
    [presets],
  );
  const modelSupportsImages = selectedPreset?.supportsImages ?? true;
  const selectedProject = projects?.find((p) => p.id === projectId) ?? null;

  const activePresetTitle = selectedPreset
    ? PRESET_DESCRIPTION_KEYS[preset]?.title
      ? t(PRESET_DESCRIPTION_KEYS[preset].title)
      : selectedPreset.label
    : preset;

  const isBusy = status === "streaming" || status === "submitted";
  const isConverting = files.some((file) => file.converting);

  // `/` trigger at the caret and the skills it matches. The picker hides
  // while busy and after Escape/blur until the typed trigger changes.
  const skillTrigger = skills.length ? parseSkillTrigger(text, caret) : null;
  const skillMatches = skillTrigger
    ? filterSkills(skills, skillTrigger.query)
    : [];
  const triggerSignature = skillTrigger
    ? `${skillTrigger.start}:${skillTrigger.query}`
    : null;
  const isSkillPickerOpen =
    skillTrigger !== null && !isBusy && dismissedTrigger !== triggerSignature;
  const safeActiveSkillIndex =
    skillMatches.length === 0
      ? 0
      : Math.min(activeSkillIndex, skillMatches.length - 1);

  // Highlight the first match whenever the query changes (state adjusted
  // during render, per the React docs pattern for derived state resets).
  const [prevTriggerSignature, setPrevTriggerSignature] =
    React.useState(triggerSignature);
  if (triggerSignature !== prevTriggerSignature) {
    setPrevTriggerSignature(triggerSignature);
    setActiveSkillIndex(0);
  }

  // After a pick removes the `/query` token, restore the caret where the
  // token started once React has applied the new text.
  React.useEffect(() => {
    if (pendingCaretRef.current === null) return;
    const position = pendingCaretRef.current;
    pendingCaretRef.current = null;
    const textarea = textareaRef.current;
    if (!textarea) return;
    textarea.focus();
    textarea.setSelectionRange(position, position);
    setCaret(position);
  }, [text]);

  /**
   * Starts the client-side document conversion. The attachment stays
   * visible with a spinner meanwhile; a failed conversion removes it,
   * because a document without a text layer cannot be attached.
   */
  const startConversion = React.useCallback(
    (attachment: PendingAttachment) => {
      if (!isConvertible(attachment.filename)) return;

      setFiles((current) =>
        current.map((f) =>
          f.id === attachment.id ? { ...f, converting: true } : f,
        ),
      );

      void convertToMarkdown(attachment.file)
        .then((markdown) => {
          setFiles((current) =>
            current.map((f) =>
              f.id === attachment.id
                ? { ...f, convertedMarkdown: markdown }
                : f,
            ),
          );
        })
        .catch((code: string) => {
          setFiles((current) => current.filter((f) => f.id !== attachment.id));
          toast.error(
            code === "needsOcr"
              ? t("chat.attachmentNoTextLayer")
              : t("chat.attachmentConvertError"),
          );
        })
        .finally(() => {
          setFiles((current) =>
            current.map((f) =>
              f.id === attachment.id ? { ...f, converting: false } : f,
            ),
          );
        });
    },
    [t],
  );

  const addFiles = React.useCallback(
    (fileList: FileList | null | File[]) => {
      if (!fileList) return;
      let incoming = Array.from(fileList);

      // The model does not accept images: reject them with an explanation
      // and keep the rest of the drop.
      const hasImage = incoming.some((file) => file.type.startsWith("image/"));
      if (hasImage && !modelSupportsImages) {
        setUnsupportedImageOpen(true);
        incoming = incoming.filter((file) => !file.type.startsWith("image/"));
        if (!incoming.length) return;
      }

      setFiles((current) => {
        const room = Math.max(0, MAX_FILES - current.length);
        const next: PendingAttachment[] = incoming
          .slice(0, room)
          .map((file, index) => ({
            id: `${file.name}-${file.size}-${Date.now()}-${index}`,
            file,
            filename: file.name,
            mediaType: file.type || "application/octet-stream",
          }));
        // Documents that need converting start right away.
        for (const attachment of next) startConversion(attachment);
        return [...current, ...next];
      });
    },
    [modelSupportsImages, startConversion],
  );

  function removeFile(id: string) {
    setFiles((current) => current.filter((f) => f.id !== id));
  }

  /** Pins a skill for the next message, enforcing the backend limit. */
  function addPinnedSkill(name: string): boolean {
    if (pinnedSkills.includes(name)) return true;
    if (pinnedSkills.length >= MAX_PINNED_SKILLS) {
      toast.error(t("chat.skills.maxReached", { max: MAX_PINNED_SKILLS }));
      return false;
    }
    setPinnedSkills((current) =>
      current.includes(name) ? current : [...current, name],
    );
    return true;
  }

  /** Toggles a skill from the `+` menu, enforcing the backend limit. */
  function togglePinnedSkill(name: string) {
    if (pinnedSkills.includes(name)) {
      setPinnedSkills((current) => current.filter((skill) => skill !== name));
      return;
    }
    addPinnedSkill(name);
  }

  /** Toggles a plugin (MCP server id) from the `+` menu. */
  function togglePinnedPlugin(id: string) {
    pickPinnedPlugins(
      pinnedPlugins.includes(id)
        ? pinnedPlugins.filter((plugin) => plugin !== id)
        : [...pinnedPlugins, id],
    );
  }

  // `+` menu search results (the slash picker filters separately).
  const menuSkills = React.useMemo(
    () => filterSkills(skills, skillQuery),
    [skills, skillQuery],
  );
  const menuPlugins = React.useMemo(() => {
    const needle = pluginQuery.trim().toLowerCase();
    return needle
      ? plugins.filter((server) => server.name.toLowerCase().includes(needle))
      : plugins;
  }, [plugins, pluginQuery]);

  /** Pins the picked skill and removes the `/query` token from the text. */
  function selectSkill(skill: SkillInfo) {
    if (!skillTrigger || !addPinnedSkill(skill.name)) return;
    pendingCaretRef.current = skillTrigger.start;
    setText(removeSkillTrigger(text, skillTrigger));
  }

  function handleSubmit() {
    const trimmed = text.trim();
    if (!trimmed && files.length === 0) return;
    if (isBusy && onSteer && trimmed && files.length === 0) {
      onSteer(trimmed);
      setText("");
      return;
    }
    if (isBusy || isConverting) return;

    onSubmit({
      text: trimmed,
      files,
      webSearch: useWebSearch,
      pinnedSkills,
      pinnedPlugins,
      // The chat's persisted permission choice rides every send.
      approvalMode,
    });
    setText("");
    setFiles([]);
    // Pinned skills are per-message (stamped on the sent message);
    // pinned plugins and the permission choice persist for the chat.
    setPinnedSkills([]);
  }

  function handlePresetChange(value: string) {
    onPresetChange(value);
    const next = presets.find((p) => p.preset === value);
    if (next && !next.supportsSearch) {
      setUseWebSearch(false);
    }
  }

  // Drag & drop anywhere on the document.
  React.useEffect(() => {
    const onDragOver = (event: DragEvent) => {
      if (!event.dataTransfer?.types.includes("Files")) return;
      event.preventDefault();
      setIsDragging(true);
    };
    const onDragLeave = (event: DragEvent) => {
      if (event.relatedTarget) return;
      setIsDragging(false);
    };
    const onDrop = (event: DragEvent) => {
      if (!event.dataTransfer?.files.length) return;
      event.preventDefault();
      setIsDragging(false);
      addFiles(event.dataTransfer.files);
    };

    window.addEventListener("dragover", onDragOver);
    window.addEventListener("dragleave", onDragLeave);
    window.addEventListener("drop", onDrop);
    return () => {
      window.removeEventListener("dragover", onDragOver);
      window.removeEventListener("dragleave", onDragLeave);
      window.removeEventListener("drop", onDrop);
    };
  }, [addFiles]);

  return (
    <div className="bg-background px-4 pt-2 pb-[max(env(safe-area-inset-bottom),1rem)]">
      <div
        className={`relative mx-auto max-w-3xl transition-shadow ${
          isDragging ? "ring-2 ring-primary/50" : ""
        }`}
      >
        <InputGroup className="overflow-hidden rounded-2xl border border-border bg-card shadow-sm focus-within:border-primary/30 focus-within:shadow-md focus-within:ring-2 focus-within:ring-primary/10">
          {/* Attachments row */}
          {files.length > 0 ? (
            <InputGroupAddon
              align="block-start"
              className="flex-wrap px-3 pt-3"
            >
              {files.map((file) => (
                <Attachment key={file.id} size="sm">
                  <AttachmentMedia variant="icon">
                    {file.converting ? <Spinner /> : <PaperclipIcon />}
                  </AttachmentMedia>
                  <span className="max-w-40 truncate text-xs">
                    {file.filename}
                  </span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t("chat.removeAttachment")}
                    onClick={() => removeFile(file.id)}
                  >
                    <XIcon />
                  </Button>
                </Attachment>
              ))}
            </InputGroupAddon>
          ) : null}

          <InputGroupTextarea
            ref={(el) => {
              textareaRef.current = el;
            }}
            value={text}
            onChange={(event) => {
              setText(event.target.value);
              setCaret(
                event.target.selectionStart ?? event.target.value.length,
              );
            }}
            onSelect={(event) =>
              setCaret(event.currentTarget.selectionStart ?? 0)
            }
            onBlur={() => {
              if (triggerSignature) setDismissedTrigger(triggerSignature);
            }}
            aria-expanded={isSkillPickerOpen}
            aria-controls={isSkillPickerOpen ? skillPickerId : undefined}
            aria-activedescendant={
              isSkillPickerOpen && skillMatches[safeActiveSkillIndex]
                ? `${skillPickerId}-option-${safeActiveSkillIndex}`
                : undefined
            }
            onKeyDown={(event) => {
              // While the skill picker is open, it owns the navigation
              // keys: arrows move, Enter/Tab pick, Escape dismisses.
              if (isSkillPickerOpen && !event.nativeEvent.isComposing) {
                if (event.key === "ArrowDown") {
                  event.preventDefault();
                  if (skillMatches.length > 0) {
                    setActiveSkillIndex(
                      (safeActiveSkillIndex + 1) % skillMatches.length,
                    );
                  }
                  return;
                }
                if (event.key === "ArrowUp") {
                  event.preventDefault();
                  if (skillMatches.length > 0) {
                    setActiveSkillIndex(
                      (safeActiveSkillIndex - 1 + skillMatches.length) %
                        skillMatches.length,
                    );
                  }
                  return;
                }
                if (event.key === "Escape") {
                  event.preventDefault();
                  setDismissedTrigger(triggerSignature);
                  return;
                }
                const picked =
                  (event.key === "Enter" && !event.shiftKey) ||
                  event.key === "Tab"
                    ? skillMatches[safeActiveSkillIndex]
                    : undefined;
                if (picked) {
                  event.preventDefault();
                  selectSkill(picked);
                  return;
                }
              }
              if (
                event.key === "Enter" &&
                !event.shiftKey &&
                !event.nativeEvent.isComposing
              ) {
                event.preventDefault();
                handleSubmit();
                return;
              }
              // Backspace on an empty input removes the last attachment.
              if (event.key === "Backspace" && !text && files.length > 0) {
                event.preventDefault();
                removeFile(files[files.length - 1]!.id);
              }
            }}
            onPaste={(event) => {
              const pasted = Array.from(event.clipboardData.files);
              if (pasted.length) {
                event.preventDefault();
                addFiles(pasted);
              }
            }}
            placeholder={t("chat.inputPlaceholder")}
            aria-label={t("chat.inputPlaceholder")}
            className="min-h-12 resize-none p-3"
          />

          {/* Toolbar: left tools, then right-aligned controls, in one row. */}
          <InputGroupAddon align="block-end" className="px-2 pb-2">
            <DropdownMenu
              onOpenChange={(open) => {
                if (!open) {
                  setSkillQuery("");
                  setPluginQuery("");
                }
              }}
            >
              <DropdownMenuTrigger
                render={
                  <Button
                    variant="ghost"
                    size="icon-xs"
                    aria-label={t("chat.addTools")}
                    className={isBusy ? "pointer-events-none opacity-50" : ""}
                  />
                }
              >
                <PlusIcon className="size-4" />
              </DropdownMenuTrigger>
              <DropdownMenuContent align="start" className="w-64">
                <DropdownMenuItem onClick={() => fileInputRef.current?.click()}>
                  <PaperclipIcon className="mr-2 size-4" />
                  {t("chat.attachFiles")}
                </DropdownMenuItem>

                {projects?.length || skills.length > 0 || plugins.length > 0 ? (
                  <DropdownMenuSeparator />
                ) : null}

                {/* Projects: single-select submenu (also creates chats
                    inside the project workspace). Hidden when empty. */}
                {projects && projects.length > 0 ? (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <FolderIcon className="mr-2 size-4 shrink-0" />
                      {t("chat.project.menuLabel")}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="w-64">
                      {projects.map((project) => (
                        <DropdownMenuItem
                          key={project.id}
                          onClick={() => onProjectChange(project.id)}
                        >
                          <FolderIcon className="mr-2 size-4 shrink-0 text-muted-foreground" />
                          <span className="truncate">{project.name}</span>
                          {projectId === project.id ? (
                            <CheckIcon className="ms-auto size-4 shrink-0" />
                          ) : null}
                        </DropdownMenuItem>
                      ))}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem onClick={onCreateProject}>
                        <PlusIcon className="mr-2 size-4" />
                        {t("chat.project.createItem")}
                      </DropdownMenuItem>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                ) : null}

                {/* Skills: multi-select submenu with search; pinned skills
                    ride the next message (same as the `/` picker). The
                    menu stays open on toggle so several can be picked. */}
                {skills.length > 0 ? (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <FlaskConicalIcon className="mr-2 size-4 shrink-0" />
                      {t("chat.skills.menuLabel")}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="w-72 p-0">
                      <div className="border-b border-border px-2 py-1.5">
                        <MenuSearchInput
                          value={skillQuery}
                          onChange={setSkillQuery}
                          placeholder={t("chat.search")}
                          ariaLabel={t("chat.search")}
                        />
                      </div>
                      <div className="max-h-64 overflow-y-auto p-1">
                        {menuSkills.length === 0 ? (
                          <p className="px-2 py-3 text-sm text-muted-foreground">
                            {t("chat.skills.noMatches", { query: skillQuery })}
                          </p>
                        ) : (
                          menuSkills.map((skill) => {
                            const pinned = pinnedSkills.includes(skill.name);
                            return (
                              <DropdownMenuItem
                                key={skill.name}
                                closeOnClick={false}
                                onClick={() => togglePinnedSkill(skill.name)}
                              >
                                <FlaskConicalIcon className="mr-2 size-4 shrink-0 text-muted-foreground" />
                                <span className="truncate">{skill.name}</span>
                                {pinned ? (
                                  <CheckIcon className="ms-auto size-4 shrink-0" />
                                ) : (
                                  <PlusIcon className="ms-auto size-4 shrink-0 text-muted-foreground" />
                                )}
                              </DropdownMenuItem>
                            );
                          })
                        )}
                      </div>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                ) : null}

                {/* Plugins: multi-select submenu with search, listing only
                    the caller's enabled MCP servers (Telegram is builtin
                    and never listed). Pinned ids ride the next message so
                    only those servers' tools reach the model. */}
                {plugins.length > 0 ? (
                  <DropdownMenuSub>
                    <DropdownMenuSubTrigger>
                      <PlugIcon className="mr-2 size-4 shrink-0" />
                      {t("chat.plugins.menuLabel")}
                    </DropdownMenuSubTrigger>
                    <DropdownMenuSubContent className="w-72 p-0">
                      <div className="border-b border-border px-2 py-1.5">
                        <MenuSearchInput
                          value={pluginQuery}
                          onChange={setPluginQuery}
                          placeholder={t("chat.search")}
                          ariaLabel={t("chat.search")}
                        />
                      </div>
                      <div className="max-h-64 overflow-y-auto p-1">
                        {menuPlugins.length === 0 ? (
                          <p className="px-2 py-3 text-sm text-muted-foreground">
                            {t("chat.plugins.noMatches", {
                              query: pluginQuery,
                            })}
                          </p>
                        ) : (
                          menuPlugins.map((server) => {
                            const pinned = pinnedPlugins.includes(server.id);
                            return (
                              <DropdownMenuItem
                                key={server.id}
                                closeOnClick={false}
                                onClick={() => togglePinnedPlugin(server.id)}
                              >
                                <PlugIcon className="mr-2 size-4 shrink-0 text-muted-foreground" />
                                <span className="truncate">{server.name}</span>
                                {pinned ? (
                                  <CheckIcon className="ms-auto size-4 shrink-0" />
                                ) : (
                                  <PlusIcon className="ms-auto size-4 shrink-0 text-muted-foreground" />
                                )}
                              </DropdownMenuItem>
                            );
                          })
                        )}
                      </div>
                    </DropdownMenuSubContent>
                  </DropdownMenuSub>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>

            {webSearchGloballyEnabled ? (
              <Button
                type="button"
                variant={useWebSearch ? "default" : "ghost"}
                size="xs"
                className={isBusy ? "pointer-events-none opacity-50" : ""}
                onClick={() => setUseWebSearch((value) => !value)}
              >
                <GlobeIcon className="size-4" />
                {t("chat.search")}
              </Button>
            ) : null}

            {/* Permission choice for this chat — only offered while a
                plugin is pinned, like the toggle in other composers.
                "full" auto-approves the gated tools (project writes,
                destructive MCP) in this chat until the user changes it
                back; the parents persist it per chat like the preset. */}
            {pinnedPlugins.length > 0 ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="xs"
                      className={isBusy ? "pointer-events-none opacity-50" : ""}
                    />
                  }
                >
                  {approvalMode === "full" ? (
                    <ShieldCheckIcon className="size-4" />
                  ) : (
                    <ShieldAlertIcon className="size-4" />
                  )}
                  {t(
                    approvalMode === "full"
                      ? "chat.approval.full"
                      : "chat.approval.ask",
                  )}
                  <ChevronDownIcon className="size-3" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-64">
                  <DropdownMenuItem onClick={() => pickApprovalMode("ask")}>
                    <ShieldAlertIcon className="mr-2 size-4 shrink-0" />
                    <span className="flex min-w-0 flex-col">
                      <span>{t("chat.approval.ask")}</span>
                      <span className="text-xs text-muted-foreground">
                        {t("chat.approval.askDesc")}
                      </span>
                    </span>
                    {approvalMode === "ask" ? (
                      <CheckIcon className="ms-auto size-4 shrink-0" />
                    ) : null}
                  </DropdownMenuItem>
                  <DropdownMenuItem onClick={() => pickApprovalMode("full")}>
                    <ShieldCheckIcon className="mr-2 size-4 shrink-0" />
                    <span className="flex min-w-0 flex-col">
                      <span>{t("chat.approval.full")}</span>
                      <span className="text-xs text-muted-foreground">
                        {t("chat.approval.fullDesc")}
                      </span>
                    </span>
                    {approvalMode === "full" ? (
                      <CheckIcon className="ms-auto size-4 shrink-0" />
                    ) : null}
                  </DropdownMenuItem>
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}

            {/* Selections for the next message ride in this existing
                toolbar line — shaded mention tokens — so picking a
                project, skills or plugins never stretches the composer
                taller or distorts the writing area. Skills/plugins are
                next-message-only; the project persists on the chat. */}
            {selectedProject ||
            pinnedSkills.length > 0 ||
            pinnedPlugins.length > 0 ? (
              <div
                data-slot="composer-selection-chips"
                className="flex min-w-0 flex-wrap items-center gap-1.5"
              >
                {selectedProject ? (
                  <span
                    title={selectedProject.name}
                    className="inline-flex max-w-full items-center gap-1 rounded-md bg-primary/10 py-0.5 pr-1.5 pl-2"
                  >
                    <FolderIcon
                      aria-hidden
                      className="size-3.5 shrink-0 text-primary"
                    />
                    <span className="max-w-24 truncate text-xs leading-4 font-semibold text-foreground sm:max-w-32">
                      {selectedProject.name}
                    </span>
                    <button
                      type="button"
                      aria-label={t("chat.project.clear")}
                      className="-mr-0.5 flex shrink-0 items-center justify-center rounded-full p-0.5 text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground"
                      onClick={() => onProjectChange(null)}
                    >
                      <XIcon className="size-3" />
                    </button>
                  </span>
                ) : null}
                {pinnedSkills.map((name) => (
                  <span
                    key={name}
                    title={name}
                    className="inline-flex max-w-full items-center gap-1 rounded-md bg-primary/10 py-0.5 pr-1.5 pl-2"
                  >
                    <FlaskConicalIcon
                      aria-hidden
                      className="size-3.5 shrink-0 text-primary"
                    />
                    <span className="max-w-24 truncate text-xs leading-4 font-semibold text-foreground sm:max-w-32">
                      {name}
                    </span>
                    <button
                      type="button"
                      aria-label={t("chat.skills.remove")}
                      className="-mr-0.5 flex shrink-0 items-center justify-center rounded-full p-0.5 text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground"
                      onClick={() =>
                        setPinnedSkills((current) =>
                          current.filter((skill) => skill !== name),
                        )
                      }
                    >
                      <XIcon className="size-3" />
                    </button>
                  </span>
                ))}
                {pinnedPlugins.map((id) => {
                  const server = plugins.find((s) => s.id === id);
                  if (!server) return null;
                  return (
                    <span
                      key={id}
                      title={server.name}
                      className="inline-flex max-w-full items-center gap-1 rounded-md bg-primary/10 py-0.5 pr-1.5 pl-2"
                    >
                      <McpServerIcon
                        url={server.iconUrl}
                        className="size-3.5 shrink-0"
                      />
                      <span className="max-w-24 truncate text-xs leading-4 font-semibold text-foreground sm:max-w-32">
                        {server.name}
                      </span>
                      <button
                        type="button"
                        aria-label={t("chat.plugins.remove")}
                        className="-mr-0.5 flex shrink-0 items-center justify-center rounded-full p-0.5 text-muted-foreground transition-colors hover:bg-primary/10 hover:text-foreground"
                        onClick={() => togglePinnedPlugin(id)}
                      >
                        <XIcon className="size-3" />
                      </button>
                    </span>
                  );
                })}
              </div>
            ) : null}

            {/* Right-aligned controls */}
            <div className="ms-auto flex min-w-0 flex-wrap items-center gap-2">
              <Select
                items={presetItems}
                value={preset}
                onValueChange={(value) => handlePresetChange(String(value))}
              >
                <SelectTrigger
                  size="sm"
                  className={`h-8 max-w-full min-w-0 px-3 text-xs ${
                    isBusy ? "pointer-events-none opacity-50" : ""
                  }`}
                >
                  <SelectValue placeholder={activePresetTitle} />
                </SelectTrigger>
                {/* alignItemWithTrigger off + align=end: the trigger sits at
                    the composer's right edge, so the popup must grow leftward
                    (and flip above the composer) instead of overlaying the
                    trigger and spilling past the right edge. w-max/min-w-56:
                    the popup width must fit the longest preset label, not
                    the short selected one the trigger happens to show. */}
                <SelectContent
                  align="end"
                  alignItemWithTrigger={false}
                  className="w-max max-w-[calc(100vw-2rem)] min-w-56"
                >
                  {presets.map((p) => (
                    <SelectItem
                      key={p.preset}
                      value={p.preset}
                      className="py-2"
                    >
                      {p.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              {isBusy ? (
                <InputGroupButton
                  type="button"
                  size="icon-sm"
                  variant="outline"
                  aria-label={t("chat.stop")}
                  onClick={onStop}
                >
                  <SquareIcon className="size-4 fill-current" />
                </InputGroupButton>
              ) : (
                <InputGroupButton
                  type="submit"
                  size="icon-sm"
                  aria-label={t("chat.send")}
                  disabled={isConverting}
                  onClick={handleSubmit}
                >
                  <span aria-hidden>↑</span>
                </InputGroupButton>
              )}
            </div>
          </InputGroupAddon>
        </InputGroup>

        {isDragging ? (
          <p className="pointer-events-none absolute inset-0 flex items-center justify-center text-sm font-medium text-primary">
            {t("chat.dropFiles")}
          </p>
        ) : null}

        {/* Slash skill picker, floating above the composer. */}
        {isSkillPickerOpen && skillTrigger ? (
          <div className="absolute inset-x-0 bottom-full z-20 pb-2">
            <SkillSlashPicker
              id={skillPickerId}
              skills={skillMatches}
              query={skillTrigger.query}
              activeIndex={safeActiveSkillIndex}
              pinnedSkills={pinnedSkills}
              onSelect={selectSkill}
              onActiveChange={setActiveSkillIndex}
            />
          </div>
        ) : null}
      </div>

      <input
        ref={fileInputRef}
        type="file"
        multiple
        className="sr-only"
        accept={modelSupportsImages ? undefined : DOCUMENT_ACCEPT}
        onChange={(event) => {
          addFiles(event.target.files);
          event.target.value = "";
        }}
      />

      {/* The model does not accept images. */}
      <Dialog
        open={unsupportedImageOpen}
        onOpenChange={setUnsupportedImageOpen}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("chat.unsupportedImageTitle")}</DialogTitle>
            <DialogDescription>
              {t("chat.unsupportedImageDescription")}
            </DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <Button onClick={() => setUnsupportedImageOpen(false)}>
              {t("app.confirm")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
