import * as React from "react";
import { createFileRoute, useLocation, useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import { ChatPromptInput } from "#/components/chat/chat-prompt-input";
import type { PendingAttachment } from "#/components/chat/types";
import { Button } from "#/components/ui/button";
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
import { useChatBootstrap } from "#/hooks/use-chat-bootstrap";
import { useI18n } from "#/i18n";
import {
  getAttachmentRepository,
  getChatRepository,
} from "#/services/runtime";
import { getActiveSpaceId } from "#/services/workspaces";
import { useAuth } from "#/stores/auth";
import { useChatStore } from "#/stores/chat";
import { useProjectsStore } from "#/stores/projects";
import { getUserFacingChatError } from "#/utils/chat-errors";
import { randomUUID } from "#/shared/uuid";

export const Route = createFileRoute("/")({
  component: NewChat,
});


function NewChat() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const location = useLocation();
  const { userName, userEmail } = useAuth();
  const chatStore = useChatStore();
  const projectsStore = useProjectsStore();

  const { presets, webSearchGloballyEnabled } = useChatBootstrap(t);
  const [selectedPreset, setSelectedPreset] = React.useState("fast");
  // The permission choice persists onto the created chat (like the
  // preset, it is saved again whenever the user changes it in the chat).
  const [selectedApprovalMode, setSelectedApprovalMode] =
    React.useState("ask");
  // The pinned plugin selection starts empty and persists onto the chat.
  const [selectedPinnedPlugins, setSelectedPinnedPlugins] = React.useState<
    string[]
  >([]);
  // "Ask about project" arrives via router state, not the URL: the
  // selection is transient entry intent, and the created chat persists
  // it in DB (baseChat.projectId below).
  const [selectedProjectId, setSelectedProjectId] = React.useState<string | null>(
    location.state?.projectId ?? null,
  );
  const [isSubmitting, setIsSubmitting] = React.useState(false);
  const [createProjectOpen, setCreateProjectOpen] = React.useState(false);
  const [newProjectName, setNewProjectName] = React.useState("");
  const [newProjectDescription, setNewProjectDescription] = React.useState("");
  const [isCreatingProject, setIsCreatingProject] = React.useState(false);


  React.useEffect(() => {
    if (selectedProjectId) {
      void projectsStore.fetchProjects();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  async function handleSubmit({
    text,
    files,
    webSearch,
    pinnedSkills,
    pinnedPlugins,
    approvalMode,
  }: {
    text: string;
    files: PendingAttachment[];
    webSearch: boolean;
    pinnedSkills: string[];
    pinnedPlugins: string[];
    approvalMode: string;
  }) {
    if (isSubmitting) return;
    setIsSubmitting(true);

    // Persisted attachment parts, carried over to the conversation route.
    let pendingFiles: unknown[] = [];

    try {
      const repo = await getChatRepository();
      // The chat starts empty. The first user message is persisted by the
      // stream endpoint, which upserts it by id — persisting it here too
      // would show it twice.
      const baseChat = {
        id: randomUUID(),
        title: "" as string | null,
        visibility: "private" as const,
        createdAt: new Date().toISOString(),
        messages: [],
        votes: [],
        webSearch: Boolean(webSearch),
        preset: selectedPreset,
        projectId: selectedProjectId ?? undefined,
        approvalMode,
        pinnedPlugins,
        spaceId: getActiveSpaceId() || undefined,
      };
      const saved = await repo.createChat(baseChat);
      const chatId = saved.id;

      // Attachments are uploaded against the real chat ID; the stream
      // request then references them by storage key.
      if (files.length) {
        const attachmentRepo = await getAttachmentRepository();
        const cleanFiles = await attachmentRepo.persistFiles(
          chatId,
          files.map((file) => ({
            file: file.file,
            filename: file.filename,
            mediaType: file.mediaType,
            convertedMarkdown: file.convertedMarkdown,
          })),
        );
        if (cleanFiles.length) {
          pendingFiles = cleanFiles;
        }
      }

      chatStore.addChat({
        id: chatId,
        label: baseChat.title || "Untitled",
        to: `/chat/${chatId}`,
        createdAt: baseChat.createdAt,
      });

      // The chat is created with the user message already persisted, so the
      // conversation route only has to run the stream — the message itself
      // is handed over through the router state.
      void navigate({
        to: "/chat/$id",
        params: { id: chatId },
        state: {
          pendingText: text,
          pendingWebSearch: Boolean(webSearch),
          pendingFiles,
          pendingPinnedSkills: pinnedSkills,
          pendingPinnedPlugins: pinnedPlugins,
          pendingApprovalMode: approvalMode,
        },
      });
    } catch (err) {
      toast.error(
        getUserFacingChatError(
          err instanceof Error ? err.message : null,
          t,
        ),
      );
    } finally {
      setIsSubmitting(false);
    }
  }

  async function confirmCreateProject() {
    const name = newProjectName.trim();
    if (!name || isCreatingProject) return;
    setIsCreatingProject(true);
    try {
      const created = await projectsStore.createProject({
        name,
        description: newProjectDescription.trim(),
      });
      setSelectedProjectId(created.id);
      setCreateProjectOpen(false);
      setNewProjectName("");
      setNewProjectDescription("");
    } catch {
      toast.error(t("chat.project.createFailed"));
    } finally {
      setIsCreatingProject(false);
    }
  }

  const displayName = userName || userEmail?.split("@")[0] || "";

  return (
    <div className="flex min-h-0 flex-1 flex-col overflow-hidden bg-background">
      <div className="flex flex-1 flex-col items-center justify-center px-4 py-8">
        <div className="w-full max-w-3xl min-w-0">
          <div className="mb-8 px-1">
            <h1 className="font-heading text-3xl font-semibold tracking-tight text-foreground">
              {displayName
                ? t("chat.greeting", { name: displayName })
                : t("chat.welcomeTitle")}
            </h1>
            <p className="mt-1.5 text-sm text-muted-foreground">
              {t("chat.inputPlaceholder")}
            </p>
          </div>

          <ChatPromptInput
            status={isSubmitting ? "submitted" : "ready"}
            preset={selectedPreset}
            presets={presets}
            webSearchGloballyEnabled={webSearchGloballyEnabled}
            projects={projectsStore.projects}
            projectId={selectedProjectId}
            approvalMode={selectedApprovalMode}
            onApprovalModeChange={setSelectedApprovalMode}
            pinnedPlugins={selectedPinnedPlugins}
            onPinnedPluginsChange={setSelectedPinnedPlugins}
            onSubmit={(payload) => void handleSubmit(payload)}
            onStop={() => {}}
            onPresetChange={setSelectedPreset}
            onProjectChange={setSelectedProjectId}
            onCreateProject={() => setCreateProjectOpen(true)}
          />
        </div>
      </div>

      <Dialog open={createProjectOpen} onOpenChange={setCreateProjectOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t("chat.project.createTitle")}</DialogTitle>
            <DialogDescription>
              {t("chat.project.createDescription")}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-3">
            <div className="space-y-1.5">
              <Label htmlFor="new-project-name">
                {t("projects.nameLabel")}
              </Label>
              <Input
                id="new-project-name"
                value={newProjectName}
                onChange={(event) => setNewProjectName(event.target.value)}
              />
            </div>
            <div className="space-y-1.5">
              <Label htmlFor="new-project-description">
                {t("projects.descriptionLabel")}
              </Label>
              <Input
                id="new-project-description"
                value={newProjectDescription}
                onChange={(event) => setNewProjectDescription(event.target.value)}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateProjectOpen(false)}>
              {t("app.cancel")}
            </Button>
            <Button
              disabled={isCreatingProject || !newProjectName.trim()}
              onClick={() => void confirmCreateProject()}
            >
              {t("app.save")}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
