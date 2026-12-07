import {
  CheckIcon,
  FlaskConicalIcon,
  FolderIcon,
  GlobeIcon,
  PaperclipIcon,
  PlusIcon,
  SparklesIcon,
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
  DropdownMenuTrigger,
} from "#/components/ui/dropdown-menu";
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

export interface ChatPromptInputProps {
  status: "ready" | "streaming" | "submitted" | "error";
  preset: string;
  presets: PublicModelPreset[];
  webSearch?: boolean;
  webSearchGloballyEnabled?: boolean;
  projects?: ChatProject[];
  projectId?: string | null;
  /**
   * Request from the parent to set the composer text (starter prompt
   * chips). The nonce makes each request unique.
   */
  prefill?: { text: string; nonce: number } | null;
  /** Called when the user sends a message while a run is streaming (steering). */
  onSteer?: (text: string) => void;
  onSubmit: (payload: {
    text: string;
    files: PendingAttachment[];
    webSearch: boolean;
    pinnedSkills: string[];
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
  prefill,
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
  // Skills are fetched once and cached; pinned ones apply to the next
  // message only and are cleared after each send.
  const [skills, setSkills] = React.useState<SkillInfo[]>([]);
  const [pinnedSkills, setPinnedSkills] = React.useState<string[]>([]);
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
    void listSkills()
      .then((list) => {
        if (!cancelled) setSkills(list);
      })
      .catch(() => {
        // Without the catalog the skills button simply stays hidden.
        if (!cancelled) setSkills([]);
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
  // while busy (like the Skills button) and after Escape/blur until the
  // typed trigger changes.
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
    });
    setText("");
    setFiles([]);
    // Pinned skills apply to the next message only.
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
            <DropdownMenu>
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

                {projects && projects.length > 0 ? (
                  <>
                    <DropdownMenuSeparator />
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
                    <DropdownMenuItem
                      className="border-t border-border"
                      onClick={onCreateProject}
                    >
                      <PlusIcon className="mr-2 size-4" />
                      {t("chat.project.createItem")}
                    </DropdownMenuItem>
                  </>
                ) : null}
              </DropdownMenuContent>
            </DropdownMenu>

            {skills.length > 0 ? (
              <DropdownMenu>
                <DropdownMenuTrigger
                  render={
                    <Button
                      variant={pinnedSkills.length ? "default" : "ghost"}
                      size="xs"
                      aria-label={t("chat.skills.menuLabel")}
                      className={isBusy ? "pointer-events-none opacity-50" : ""}
                    />
                  }
                >
                  <SparklesIcon className="size-4" />
                  <span className="hidden sm:inline">
                    {t("chat.skills.menuLabel")}
                  </span>
                </DropdownMenuTrigger>
                <DropdownMenuContent align="start" className="w-64">
                  {skills.map((skill) => {
                    const pinned = pinnedSkills.includes(skill.name);
                    return (
                      <DropdownMenuItem
                        key={skill.name}
                        onClick={() => {
                          if (pinned) {
                            setPinnedSkills((current) =>
                              current.filter((s) => s !== skill.name),
                            );
                          } else {
                            addPinnedSkill(skill.name);
                          }
                        }}
                      >
                        <SparklesIcon className="mr-2 size-4 shrink-0 text-muted-foreground" />
                        <span className="min-w-0">
                          <span className="block truncate">{skill.name}</span>
                          {skill.description ? (
                            <span className="block truncate text-xs text-muted-foreground">
                              {skill.description}
                            </span>
                          ) : null}
                        </span>
                        {pinned ? (
                          <CheckIcon className="ms-auto size-4 shrink-0" />
                        ) : null}
                      </DropdownMenuItem>
                    );
                  })}
                </DropdownMenuContent>
              </DropdownMenu>
            ) : null}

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

            {/* Pinned skills (apply to the next message only) ride in this
                existing toolbar line — shaded mention tokens with a flask
                icon and bold name — so selecting skills never stretches
                the composer taller or distorts the writing area. */}
            {pinnedSkills.length > 0 ? (
              <div
                data-slot="pinned-skill-badges"
                className="flex min-w-0 flex-wrap items-center gap-1.5"
              >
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
              </div>
            ) : null}

            {/* Right-aligned controls */}
            <div className="ms-auto flex min-w-0 flex-wrap items-center gap-2">
              {selectedProject ? (
                <span className="group flex max-w-full items-center gap-1.5 rounded-full border bg-muted px-3 py-1 text-xs">
                  <FolderIcon className="size-3 shrink-0" />
                  <span className="max-w-30 truncate">
                    {selectedProject.name}
                  </span>
                  <button
                    type="button"
                    aria-label={t("chat.project.clear")}
                    className="opacity-0 transition-opacity group-hover:opacity-100"
                    onClick={() => onProjectChange(null)}
                  >
                    <XIcon className="size-3" />
                  </button>
                </span>
              ) : null}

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
                <SelectContent>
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
