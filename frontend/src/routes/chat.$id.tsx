import { useChat } from "@ai-sdk/react";
import { useAISDKRuntime } from "@assistant-ui/ai-sdk";
import { AssistantRuntimeProvider } from "@assistant-ui/react";
import {
  createFileRoute,
  useLocation,
  useNavigate,
} from "@tanstack/react-router";
import type { FileUIPart, UIMessage } from "ai";
import { PanelRightIcon } from "lucide-react";
import * as React from "react";
import { toast } from "sonner";

import { AgentPanelBody } from "#/components/agents/agent-panel";
import { ArtifactPanel } from "#/components/artifacts/artifact-panel";
import { ChatMessageItem } from "#/components/chat/chat-message-item";
import { ChatPromptInput } from "#/components/chat/chat-prompt-input";
import { ThinkingIndicator } from "#/components/chat/thinking-indicator";
import type { PendingAttachment } from "#/components/chat/types";
import { WidgetsSendProvider } from "#/components/chat/widgets-send-context";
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
import {
  MessageScroller,
  MessageScrollerButton,
  MessageScrollerContent,
  MessageScrollerItem,
  MessageScrollerProvider,
  MessageScrollerViewport,
} from "#/components/ui/message-scroller";
import { Sheet, SheetContent, SheetTitle } from "#/components/ui/sheet";
import { Spinner } from "#/components/ui/spinner";
import type { ChatBranchState, ChatUsage } from "#/domain/chat/types";
import { useChatBootstrap } from "#/hooks/use-chat-bootstrap";
import { useI18n } from "#/i18n";
import {
  cancelChatStream,
  steerChat,
  getChatStreamApi,
  getChatTransportHeaders,
} from "#/services/chat-transport";
import { KeryxChatTransport } from "#/services/keryx-chat-transport";
import { getAttachmentRepository, getChatRepository } from "#/services/runtime";
import { watchChatTitle } from "#/services/title-watcher";
import { respondToToolApproval } from "#/services/tool-approval";
import {
  annotateBranchMetadata,
  hasRenderableContent,
} from "#/shared/chat-core";
import { useArtifactStore } from "#/stores/artifact";
import { useAuth } from "#/stores/auth";
import { useChatStore } from "#/stores/chat";
import { useProjectsStore } from "#/stores/projects";
import { getUserFacingChatError } from "#/utils/chat-errors";
import { buildChatRequestBody } from "#/utils/chat-request";
import {
  extractHtmlArtifacts,
  extractModelArtifacts,
} from "#/utils/html-artifacts";
import { findRunningToolLabel } from "#/utils/tool-labels";

export const Route = createFileRoute("/chat/$id")({
  component: ChatPage,
});

/**
 * Parts for an outgoing user message. Skills pinned for this turn ride as a
 * leading `data-skill` part so the bubble shows which skills the message
 * used (and the part persists verbatim with the message). The transport
 * builds model content from text/file parts only, so the marker never
 * reaches the provider as content. Without pinned skills the parts are
 * exactly what the `{text, files}` shorthand produced.
 */
function userMessageParts(
  text: string,
  files: FileUIPart[],
  pinnedSkills: string[],
): UIMessage["parts"] {
  return [
    ...(pinnedSkills.length
      ? [
          {
            type: "data-skill" as const,
            data: { skills: pinnedSkills },
          },
        ]
      : []),
    ...files,
    { type: "text" as const, text },
  ];
}

interface LoadedChat {
  messages: UIMessage[];
  preset: string | null;
  agentId: string | null;
  projectId: string | null;
  approvalMode: string | null;
  pinnedPlugins: string[];
  votes: Record<string, boolean | null>;
  /** Branch snapshots for non-destructive regeneration. */
  branches: Record<string, ChatBranchState> | undefined;
  /** True when the server has not generated a title yet. */
  titleIsEmpty: boolean;
  /** Token accounting of the most recent run, for the title bar. */
  lastUsage?: ChatUsage;
  /** "" for quick chats, "agent_home" for a bot's main thread, "task" for a task thread. */
  kind: string;
}

/**
 * How many trailing messages render by default; "Show earlier messages"
 * extends the window by the same amount per click.
 */
const MESSAGE_WINDOW = 30;

/**
 * Outer component: resolves the chat before the conversation mounts.
 *
 * `useChat` takes its transcript as an initial value, so the messages have
 * to be in hand before it is created — otherwise the first render starts
 * from an empty thread and the hydration races the stream.
 */
function ChatPage() {
  const { id: chatId } = Route.useParams();
  const { t } = useI18n();
  const navigate = useNavigate();
  const chatRepository = React.useMemo(() => getChatRepository(), []);

  const [loaded, setLoaded] = React.useState<LoadedChat | null>(null);
  const [isLoadingChat, setIsLoadingChat] = React.useState(true);
  const [loadError, setLoadError] = React.useState<string | null>(null);

  React.useEffect(() => {
    let cancelled = false;

    void (async () => {
      // Reset inside the async body: setting state synchronously in an
      // effect triggers a cascading render.
      setIsLoadingChat(true);
      setLoadError(null);
      try {
        const repo = await chatRepository;
        const chat = await repo.getChat(chatId);
        if (cancelled) return;
        if (!chat) throw new Error("Chat not found");

        let votes: Record<string, boolean | null> = {};
        try {
          const voteList = await repo.getVotes(chatId);
          votes = voteList.reduce<Record<string, boolean | null>>((acc, v) => {
            acc[v.messageId] = v.isUpvoted;
            return acc;
          }, {});
        } catch {
          // Vote load failures are non-fatal.
        }

        if (!cancelled) {
          setLoaded({
            messages: (chat.messages ?? []) as UIMessage[],
            preset: chat.preset ?? null,
            agentId: chat.agentId ?? null,
            projectId: chat.projectId ?? null,
            approvalMode: chat.approvalMode ?? null,
            pinnedPlugins: Array.isArray(chat.pinnedPlugins)
              ? chat.pinnedPlugins
              : [],
            votes,
            branches: chat.branches ?? undefined,
            titleIsEmpty: !chat.title,
            lastUsage: chat.lastUsage,
            kind: chat.kind ?? "",
          });
        }
      } catch (err) {
        if (!cancelled) {
          setLoadError(
            err instanceof Error
              ? getUserFacingChatError(err.message, t)
              : t("chat.errors.unexpected"),
          );
        }
      } finally {
        if (!cancelled) setIsLoadingChat(false);
      }
    })();

    return () => {
      cancelled = true;
    };
  }, [chatId, chatRepository, t]);

  if (loadError) {
    return (
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="max-w-md text-center">
          <h2 className="font-heading text-lg font-semibold">
            {t("chat.notFoundTitle")}
          </h2>
          <p className="mt-2 text-sm text-muted-foreground">{loadError}</p>
          <Button className="mt-4" onClick={() => void navigate({ to: "/" })}>
            {t("chat.startNewChat")}
          </Button>
        </div>
      </div>
    );
  }

  if (isLoadingChat || !loaded) {
    return (
      <div className="flex flex-1 items-center justify-center p-6">
        <Spinner />
      </div>
    );
  }

  return <ChatConversation chatId={chatId} loaded={loaded} />;
}

function ChatConversation({
  chatId,
  loaded,
}: {
  chatId: string;
  loaded: LoadedChat;
}) {
  const location = useLocation();
  const { t, locale } = useI18n();
  const navigate = useNavigate();
  const { userName, userEmail } = useAuth();
  const chatStore = useChatStore();
  const projectsStore = useProjectsStore();
  const artifactStore = useArtifactStore();

  const { presets, agents, webSearchGloballyEnabled } = useChatBootstrap(t);
  // The persisted chat record is the source of truth for preset/agent/
  // project; the URL carries none of them. The watchers below persist
  // any change the user makes in the composer.
  const [selectedPreset, setSelectedPreset] = React.useState(
    loaded.preset ?? "fast",
  );
  const [selectedAgentId] = React.useState<string | null>(loaded.agentId);
  const [selectedProjectId, setSelectedProjectId] = React.useState<
    string | null
  >(loaded.projectId);
  // The chat's persisted permission choice ("ask" | "full"), saved again
  // on every change below like the preset.
  const [selectedApprovalMode, setSelectedApprovalMode] = React.useState(
    loaded.approvalMode === "full" ? "full" : "ask",
  );
  // The chat's persisted pinned plugin selection, shown as chips and
  // sent with every message of this chat until the user removes it.
  // (Pinned skills stay per-message and are not loaded here.)
  const [selectedPinnedPlugins, setSelectedPinnedPlugins] = React.useState(
    () => [...loaded.pinnedPlugins],
  );
  const [votes, setVotes] = React.useState<Record<string, boolean | null>>(
    loaded.votes,
  );
  // Rakazo-style agent panel: open by default on wide screens for bot
  // threads (home/task chats), toggled by the floating bot pill.
  const [agentPanelOpen, setAgentPanelOpen] = React.useState(
    () =>
      loaded.kind !== "" &&
      typeof window !== "undefined" &&
      window.matchMedia("(min-width: 1024px)").matches,
  );
  const [isWide, setIsWide] = React.useState(
    () =>
      typeof window !== "undefined" &&
      window.matchMedia("(min-width: 1024px)").matches,
  );
  React.useEffect(() => {
    const mq = window.matchMedia("(min-width: 1024px)");
    const onChange = (event: MediaQueryListEvent) => setIsWide(event.matches);
    setIsWide(mq.matches);
    mq.addEventListener("change", onChange);
    return () => mq.removeEventListener("change", onChange);
  }, []);

  const [editMessage, setEditMessage] = React.useState<UIMessage | null>(null);
  const [editText, setEditText] = React.useState("");
  // Starter prompt chips fill the composer on click; the nonce makes each
  // click unique so re-clicking the same chip still re-fills the text.
  const [prefill, setPrefill] = React.useState<{
    text: string;
    nonce: number;
  } | null>(null);
  const [createProjectOpen, setCreateProjectOpen] = React.useState(false);
  const [newProjectName, setNewProjectName] = React.useState("");
  const [newProjectDescription, setNewProjectDescription] = React.useState("");
  const [isCreatingProject, setIsCreatingProject] = React.useState(false);

  const chatRepository = React.useMemo(() => getChatRepository(), []);

  // The project list backs the composer's project picker. Without it the
  // picker is empty after a reload, so the attached project looks lost.
  React.useEffect(() => {
    void projectsStore.fetchProjects();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // A message sent from the new-chat screen arrives in the history state.
  // Capture it at mount: the "consume" navigation below clears it, and the
  // value is also what decides whether a reconnect probe makes sense here.
  const initialPending = React.useRef(
    location.state as
      | {
          pendingText?: string;
          pendingWebSearch?: boolean;
          pendingFiles?: unknown[];
          pendingPinnedSkills?: string[];
          pendingPinnedPlugins?: string[];
          pendingApprovalMode?: string;
        }
      | undefined,
  );

  // ---- The chat session ----
  // A page reload no longer cancels a server-side generation: on resume
  // the transport asks the backend to replay the run's event log from the
  // start (sinceSeq=0), so the rebuilt message keeps every step —
  // reasoning, tool calls, artifacts — in order. (The previous
  // char-length `since` cursor only replayed accumulated text/reasoning
  // and dropped the pre-reload tool calls.)
  const transport = React.useMemo(
    () =>
      new KeryxChatTransport({
        api: getChatStreamApi(chatId),
        headers: getChatTransportHeaders,
      }),
    [chatId],
  );

  const chat = useChat<UIMessage>({
    id: chatId,
    messages: loaded.messages,
    transport,
    // Opt-in to automatic reconnection on mount when a server-side run is
    // still streaming (the transport implements reconnectToStream). Skip it
    // for the pending-message flow: this mount sends immediately, and a
    // no-active-stream 204 from the probe would otherwise set the SDK back
    // to "ready" and hide the thinking placeholder until the first chunk.
    resume: !initialPending.current?.pendingText,
    onError(error) {
      let message = error.message;
      if (typeof message === "string" && message[0] === "{") {
        try {
          message = JSON.parse(message).message || message;
        } catch {
          // Keep the original message.
        }
      }
      toast.error(getUserFacingChatError(message, t));
    },
  });
  const {
    messages,
    sendMessage,
    status,
    setMessages,
    clearError,
    addToolApprovalResponse,
  } = chat;

  // assistant-ui runtime over the AI SDK chat. The transport remains the
  // single streaming path; the runtime lends its cancel bookkeeping and
  // branch-aware regeneration (startRun) to the existing UI below. The
  // provider also makes assistant-ui primitives available for incremental
  // adoption in the message rows.
  const runtime = useAISDKRuntime(chat);

  const isBusy = status === "streaming" || status === "submitted";

  // The server creates branch snapshots when a message is regenerated, so
  // the branches have to be re-read after every regeneration.
  const [branches, setBranches] = React.useState(loaded.branches);
  const refreshBranches = React.useCallback(async () => {
    try {
      const repo = await chatRepository;
      const updated = await repo.getChat(chatId);
      setBranches(updated?.branches ?? undefined);
    } catch {
      // Non-fatal: the navigator simply stays hidden.
    }
  }, [chatRepository, chatId]);

  // Annotated messages carry the branch metadata the server persists for
  // non-destructive regeneration, so the navigator can be rendered.
  const annotatedMessages = React.useMemo<UIMessage[]>(() => {
    if (!branches) return messages;
    try {
      const annotated = annotateBranchMetadata({ messages, branches });
      return annotated.messages as UIMessage[];
    } catch {
      return messages;
    }
  }, [messages, branches]);

  // Artifacts are derived from the message text and the data-artifact
  // parts, so they stay consistent with the transcript as it streams.
  React.useEffect(() => {
    artifactStore.syncItems(
      extractHtmlArtifacts(annotatedMessages),
      extractModelArtifacts(annotatedMessages),
    );
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [annotatedMessages]);

  // The server may generate the title after the stream ends; poll until it
  // lands so the sidebar stops showing "Untitled" without a reload.
  React.useEffect(() => {
    if (!loaded.titleIsEmpty) return;
    const timer = setTimeout(() => {
      watchChatTitle(chatId, () => chatStore.chats, chatStore.updateChat);
    }, 500);
    return () => clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chatId, loaded.titleIsEmpty]);

  // A message sent from the new-chat screen arrives through the router
  // state: the chat and its first user message already exist, so all that
  // is left is to run the stream. The state is consumed exactly once.
  const pending = initialPending.current;
  const pendingSent = React.useRef(false);

  React.useEffect(() => {
    const text = pending?.pendingText;
    if (!text || pendingSent.current) return;
    pendingSent.current = true;

    void sendMessage(
      {
        parts: userMessageParts(
          text,
          (pending.pendingFiles ?? []) as FileUIPart[],
          pending.pendingPinnedSkills ?? [],
        ),
      },
      {
        body: buildRequestBody(
          pending.pendingWebSearch ?? false,
          pending.pendingPinnedSkills ?? [],
          pending.pendingPinnedPlugins ?? [],
          pending.pendingApprovalMode ?? "ask",
        ),
      },
    );

    // The pending message lives in the history entry's state, which the
    // browser restores on a reload — and a fresh mount resets the ref
    // above, so the send would replay. Replacing the entry with empty
    // state consumes the message for good.
    void navigate({
      to: "/chat/$id",
      params: { id: chatId },
      search: {},
      replace: true,
      state: {},
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [pending?.pendingText]);

  // Seed the title bar's context display from the loaded record: the
  // chat list's index entry can lag behind another session's run.
  React.useEffect(() => {
    if (!loaded.lastUsage) return;
    chatStore.updateChat(chatId, { lastUsage: loaded.lastUsage });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [chatId, loaded.lastUsage]);

  // Refresh the title and usage after a stream completes, without
  // re-hydrating the conversation (which would make it flicker).
  const previousStatus = React.useRef(status);
  React.useEffect(() => {
    const wasBusy =
      previousStatus.current === "streaming" ||
      previousStatus.current === "submitted";
    previousStatus.current = status;
    if (!wasBusy || status !== "ready") return;

    const timer = setTimeout(() => {
      void (async () => {
        try {
          const repo = await chatRepository;
          const updated = await repo.getChat(chatId);
          if (updated) {
            chatStore.updateChat(chatId, {
              label: updated.title || "Untitled",
              lastUsage: updated.lastUsage,
            });
          }
        } catch {
          // Ignore refresh errors after streaming.
        }
      })();
    }, 0);
    return () => clearTimeout(timer);
  }, [status, chatId, chatRepository, chatStore]);

  // ---- Persistence of the per-chat selectors ----
  React.useEffect(() => {
    if (!selectedAgentId) return;
    void (async () => {
      try {
        const repo = await chatRepository;
        await repo.updateAgent(chatId, selectedAgentId);
      } catch {
        // Non-fatal: the selection stays local for this session.
      }
    })();
  }, [selectedAgentId, chatId, chatRepository]);

  React.useEffect(() => {
    void (async () => {
      try {
        const repo = await chatRepository;
        await repo.updatePreset(chatId, selectedPreset);
      } catch {
        // Non-fatal: the selection stays local for this session.
      }
    })();
  }, [selectedPreset, chatId, chatRepository]);

  React.useEffect(() => {
    void (async () => {
      try {
        const repo = await chatRepository;
        await repo.updateProject(chatId, selectedProjectId);
      } catch {
        // Non-fatal: the selection stays local for this session.
      }
    })();
  }, [selectedProjectId, chatId, chatRepository]);

  // Persist pinned-plugin changes only (skip the mount echo): opening
  // a chat must not rewrite its stored selection, but every user change
  // (pin/unpin in the composer) is saved again, like the preset above.
  const prevPinnedPluginsRef = React.useRef(selectedPinnedPlugins.join("\n"));
  React.useEffect(() => {
    const key = selectedPinnedPlugins.join("\n");
    if (prevPinnedPluginsRef.current === key) return;
    prevPinnedPluginsRef.current = key;
    void (async () => {
      try {
        const repo = await chatRepository;
        await repo.updatePinnedPlugins(chatId, selectedPinnedPlugins);
      } catch {
        // Non-fatal: the selection stays local for this session.
      }
    })();
  }, [selectedPinnedPlugins, chatId, chatRepository]);

  // Persist permission changes only (skip the mount echo): opening a
  // chat must not rewrite its stored choice, but every user change is
  // saved again, exactly like the preset above.
  const prevApprovalModeRef = React.useRef(selectedApprovalMode);
  React.useEffect(() => {
    if (prevApprovalModeRef.current === selectedApprovalMode) return;
    prevApprovalModeRef.current = selectedApprovalMode;
    void (async () => {
      try {
        const repo = await chatRepository;
        await repo.updateApprovalMode(chatId, selectedApprovalMode);
      } catch {
        // Non-fatal: the selection stays local for this session.
      }
    })();
  }, [selectedApprovalMode, chatId, chatRepository]);

  // ---- Tool approvals ----
  // The backend holds the stream open while a write is pending approval.
  // Answering resumes it; the SDK then continues the model turn.
  // Stabilized with useCallback: the callback is a prop of every message
  // row, and a new identity would break ChatMessageItem's memoization on
  // every streamed token.
  const handleToolApproval = React.useCallback(
    (payload: { approvalId: string; approved: boolean }) => {
      void (async () => {
        try {
          await respondToToolApproval(chatId, payload);
          await addToolApprovalResponse({
            id: payload.approvalId,
            approved: payload.approved,
          });
        } catch (err) {
          toast.error(
            getUserFacingChatError(
              err instanceof Error ? err.message : null,
              t,
            ),
          );
        }
      })();
    },
    [chatId, addToolApprovalResponse, t],
  );

  // ---- Request body shared by submit, edit and regenerate ----
  const buildRequestBody = React.useCallback(
    (
      webSearch: boolean,
      pinnedSkills: string[] = [],
      pinnedPlugins: string[] = selectedPinnedPlugins,
      approvalMode: string = selectedApprovalMode,
    ) =>
      buildChatRequestBody({
        preset: selectedPreset,
        webSearch,
        language: locale,
        username: userName || userEmail || "",
        agentId: selectedAgentId,
        projectId: selectedProjectId,
        pinnedSkills,
        pinnedPlugins,
        approvalMode,
      }),
    [
      selectedPreset,
      locale,
      userName,
      userEmail,
      selectedAgentId,
      selectedProjectId,
      selectedApprovalMode,
      selectedPinnedPlugins,
    ],
  );

  // All handlers below are message-row props: stable identities are what
  // let React.memo skip re-rendering every message on each streamed token.
  const handleSubmit = React.useCallback(
    ({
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
    }) => {
      void (async () => {
        try {
          // Files are uploaded against the chat, then referenced by storage
          // key: the transport maps the parts to attachment references and the
          // backend resolves the bytes.
          let fileParts: FileUIPart[] = [];

          if (files.length) {
            const attachmentRepo = await getAttachmentRepository();
            const uploaded = await attachmentRepo.persistFiles(
              chatId,
              files.map((file) => ({
                file: file.file,
                filename: file.filename,
                mediaType: file.mediaType,
                convertedMarkdown: file.convertedMarkdown,
              })),
            );
            fileParts = uploaded as typeof fileParts;
          }

          // A previous failure leaves the chat in the "error" state; clearing
          // it lets the user retry without reloading the page.
          if (status === "error") clearError();

          void sendMessage(
            { parts: userMessageParts(text, fileParts, pinnedSkills) },
            {
              body: buildRequestBody(
                webSearch,
                pinnedSkills,
                pinnedPlugins,
                approvalMode,
              ),
            },
          );
        } catch (err) {
          toast.error(
            getUserFacingChatError(
              err instanceof Error ? err.message : null,
              t,
            ),
          );
        }
      })();
    },
    [chatId, status, clearError, sendMessage, buildRequestBody, t],
  );

  // A Generative Markdown reader action (a `send("…")` button) arrives here:
  // send the reader's text as a new turn, reusing the current web-search setting.
  const handleWidgetSend = React.useCallback(
    (text: string) =>
      handleSubmit({
        text,
        files: [],
        webSearch: webSearchGloballyEnabled,
        pinnedSkills: [],
        pinnedPlugins: selectedPinnedPlugins,
        // Widget sends ride the chat's persisted plugin selection and
        // permission choice too.
        approvalMode: selectedApprovalMode,
      }),
    [
      handleSubmit,
      webSearchGloballyEnabled,
      selectedApprovalMode,
      selectedPinnedPlugins,
    ],
  );

  const handleRegenerate = React.useCallback(
    (message: UIMessage) => {
      void (async () => {
        try {
          // A failed run leaves the chat in "error" state; clear it before
          // retrying so the regenerated answer starts from a clean state.
          clearError();
          const repo = await chatRepository;
          await repo.deleteMessage(chatId, {
            messageId: message.id,
            type: "regenerate",
          });
        } catch (err) {
          toast.error(
            err instanceof Error && err.message
              ? `${t("chat.failedRegenerate")}: ${err.message}`
              : t("chat.failedRegenerate"),
          );
          return;
        }
        // Regenerate runs through the runtime so the replaced response is
        // recorded as a branch instead of a foreign delete. The parent (the
        // turn the response answers) is read from the runtime state — not
        // the messages prop — so the callback identity stays stable across
        // streamed tokens. The request config travels as runConfig, which
        // the transport picks up from metadata.
        const threadMessages = runtime.thread.getState().messages;
        const index = threadMessages.findIndex((m) => m.id === message.id);
        const parentId = index > 0 ? threadMessages[index - 1]!.id : null;
        runtime.thread.startRun({
          parentId,
          runConfig: { custom: buildRequestBody(false) },
        });
        // The branch snapshot is written server-side; pick it up once the
        // regeneration has settled.
        setTimeout(() => void refreshBranches(), 800);
      })();
    },
    [
      chatRepository,
      chatId,
      t,
      buildRequestBody,
      refreshBranches,
      runtime,
      clearError,
    ],
  );

  const handleEdit = React.useCallback((message: UIMessage) => {
    const text = message.parts
      .filter((p) => p.type === "text")
      .map((p) => ("text" in p ? p.text : ""))
      .join("\n\n");
    setEditMessage(message);
    setEditText(text);
  }, []);

  async function confirmEdit() {
    if (!editMessage) return;
    const text = editText.trim();
    if (!text || text.length > 10000) return;

    try {
      const repo = await chatRepository;
      await repo.deleteMessage(chatId, {
        messageId: editMessage.id,
        type: "edit",
      });
    } catch (err) {
      toast.error(
        err instanceof Error && err.message
          ? `${t("chat.failedEdit")}: ${err.message}`
          : t("chat.failedEdit"),
      );
      return;
    }

    setEditMessage(null);
    void sendMessage(
      { text, messageId: editMessage.id },
      { body: buildRequestBody(false) },
    );
  }

  const loadVotes = React.useCallback(async () => {
    try {
      const repo = await chatRepository;
      const voteList = await repo.getVotes(chatId);
      setVotes(
        voteList.reduce<Record<string, boolean | null>>((acc, v) => {
          acc[v.messageId] = v.isUpvoted;
          return acc;
        }, {}),
      );
    } catch {
      // Vote load failures are non-fatal.
    }
  }, [chatRepository, chatId]);

  const handleBranchChange = React.useCallback(
    (payload: { rootMessageId: string; snapshotId: string }) => {
      void (async () => {
        try {
          const repo = await chatRepository;
          const updated = await repo.switchBranch(chatId, payload);
          setMessages((updated.messages ?? []) as UIMessage[]);
          // The active snapshot moved, so the navigator has to follow.
          setBranches(updated?.branches ?? undefined);
          await loadVotes();
        } catch {
          toast.error(t("chat.failedSwitchBranch"));
        }
      })();
    },
    [chatRepository, chatId, setMessages, loadVotes, t],
  );

  const handleFork = React.useCallback(
    (message: UIMessage) => {
      void (async () => {
        try {
          const repo = await chatRepository;
          const newChat = await repo.forkChat(chatId, message.id);
          chatStore.addChat({
            id: newChat.id,
            label: newChat.title || "Untitled",
            to: `/chat/${newChat.id}`,
            createdAt: newChat.createdAt || new Date().toISOString(),
          });
          void navigate({ to: "/chat/$id", params: { id: newChat.id } });
        } catch {
          toast.error(t("chat.failedFork"));
        }
      })();
    },
    [chatRepository, chatId, chatStore, navigate, t],
  );

  const handleVote = React.useCallback(
    (message: UIMessage, isUpvoted: boolean) => {
      void (async () => {
        try {
          const repo = await chatRepository;
          await repo.saveVote(chatId, {
            messageId: message.id,
            isUpvoted,
          });
          setVotes((current) => ({ ...current, [message.id]: isUpvoted }));
        } catch {
          // Vote failures are non-fatal.
        }
      })();
    },
    [chatRepository, chatId],
  );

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

  const lastMessage = messages.at(-1);
  // The placeholder covers the whole window before the assistant has
  // anything to show: the run just submitted (last message is the user's),
  // and the assistant message exists but only carries an empty text part.
  const showThinking =
    isBusy &&
    (lastMessage?.role !== "assistant" || !hasRenderableContent(lastMessage));
  // When the running step is a tool, the placeholder names the action
  // ("Buscando «…»") instead of a rotating generic phrase.
  const runningToolLabel =
    showThinking && lastMessage?.role === "assistant"
      ? findRunningToolLabel(lastMessage.parts, t)
      : null;

  // Starter prompt chips: only when the selected agent suggests them and
  // the conversation is still empty. Clicking fills the composer.
  const selectedAgent = agents.find((a) => a.id === selectedAgentId) ?? null;
  const starterPrompts =
    messages.length === 0
      ? (selectedAgent?.starterPrompts ?? []).filter(Boolean)
      : [];

  // ChatGPT-style windowing: only the last WINDOW_STEP messages render.
  // Long transcripts would otherwise mount every markdown document at once.
  // The route remounts on chat switch, so the window needs no reset.
  const [visibleCount, setVisibleCount] = React.useState(MESSAGE_WINDOW);
  const visibleMessages = React.useMemo(
    () => annotatedMessages.slice(-visibleCount),
    [annotatedMessages, visibleCount],
  );
  const hiddenCount = annotatedMessages.length - visibleMessages.length;

  return (
    <AssistantRuntimeProvider runtime={runtime}>
      <div className="flex min-h-0 flex-1 overflow-hidden">
        {/* Thread and composer */}
        <div className="relative flex min-w-0 flex-1 flex-col overflow-hidden">
          {selectedAgent ? (
            <button
              type="button"
              aria-expanded={agentPanelOpen}
              aria-label={t("agents.panel.openPanel")}
              title={t("agents.panel.openPanel")}
              onClick={() => setAgentPanelOpen((current) => !current)}
              className="absolute top-14 right-3 z-20 flex size-9 items-center justify-center rounded-full border bg-background/85 shadow-sm backdrop-blur transition-colors hover:bg-accent lg:top-3"
            >
              <PanelRightIcon className="size-4" />
            </button>
          ) : null}
          <MessageScrollerProvider autoScroll>
            <MessageScroller className="min-h-0 flex-1">
              <MessageScrollerViewport>
                <MessageScrollerContent className="mx-auto flex w-full max-w-3xl flex-col gap-6 px-4 py-6">
                  {hiddenCount > 0 ? (
                    <MessageScrollerItem messageId="show-earlier">
                      <Button
                        variant="outline"
                        size="sm"
                        className="mx-auto"
                        onClick={() =>
                          setVisibleCount((count) => count + MESSAGE_WINDOW)
                        }
                      >
                        {t("chat.showEarlier")}
                      </Button>
                    </MessageScrollerItem>
                  ) : null}

                  {starterPrompts.length > 0 ? (
                    <MessageScrollerItem messageId="starter-prompts">
                      <div className="flex flex-wrap justify-center gap-2">
                        {starterPrompts.map((prompt) => (
                          <Button
                            key={prompt}
                            variant="outline"
                            size="sm"
                            onClick={() =>
                              setPrefill((current) => ({
                                text: prompt,
                                nonce: (current?.nonce ?? 0) + 1,
                              }))
                            }
                          >
                            {prompt}
                          </Button>
                        ))}
                      </div>
                    </MessageScrollerItem>
                  ) : null}

                  {visibleMessages.map((message) => (
                    <MessageScrollerItem
                      key={message.id}
                      messageId={message.id}
                      scrollAnchor={message.role === "user"}
                    >
                      <WidgetsSendProvider value={handleWidgetSend}>
                        <ChatMessageItem
                          message={message}
                          isStreaming={isBusy && message.id === lastMessage?.id}
                          vote={votes[message.id] ?? null}
                          onEdit={handleEdit}
                          onRegenerate={handleRegenerate}
                          onFork={handleFork}
                          onVote={handleVote}
                          onBranchChange={handleBranchChange}
                          onToolApproval={handleToolApproval}
                        />
                      </WidgetsSendProvider>
                    </MessageScrollerItem>
                  ))}

                  {showThinking ? (
                    <MessageScrollerItem messageId="thinking">
                      <ThinkingIndicator
                        status={status}
                        toolLabel={runningToolLabel}
                      />
                    </MessageScrollerItem>
                  ) : null}
                </MessageScrollerContent>
              </MessageScrollerViewport>
              <MessageScrollerButton />
            </MessageScroller>
          </MessageScrollerProvider>

          <ChatPromptInput
            status={status}
            preset={selectedPreset}
            presets={presets}
            webSearchGloballyEnabled={webSearchGloballyEnabled}
            projects={projectsStore.projects}
            projectId={selectedProjectId}
            agentId={selectedAgentId || undefined}
            approvalMode={selectedApprovalMode}
            onApprovalModeChange={setSelectedApprovalMode}
            pinnedPlugins={selectedPinnedPlugins}
            onPinnedPluginsChange={setSelectedPinnedPlugins}
            prefill={prefill}
            onSubmit={handleSubmit}
            onSteer={(text) => {
              void (async () => {
                try {
                  await steerChat(chatId, text);
                  toast.success(t("chat.steerSent"));
                } catch (err) {
                  toast.error(
                    err instanceof Error && err.message
                      ? `${t("chat.steerFailed")}: ${err.message}`
                      : t("chat.steerFailed"),
                  );
                }
              })();
            }}
            onStop={() => {
              // Server-side cancel first (the local abort only stops the UI);
              // the runtime's cancelRun performs the local abort plus the
              // cancelled-message bookkeeping.
              void cancelChatStream(chatId);
              runtime.thread.cancelRun();
            }}
            onPresetChange={setSelectedPreset}
            onProjectChange={setSelectedProjectId}
            onCreateProject={() => setCreateProjectOpen(true)}
          />
        </div>

        {/* Agent panel (bot conversations): right sidebar on wide screens. */}
        {selectedAgentId && agentPanelOpen && isWide ? (
          <aside className="flex min-h-0 w-[380px] shrink-0 flex-col border-l bg-background">
            <AgentPanelBody
              agentId={selectedAgentId}
              currentChatId={chatId}
              onClose={() => setAgentPanelOpen(false)}
            />
          </aside>
        ) : null}

        {/* The artifact panel sits beside the thread on wide screens. */}
        <ArtifactPanel chatId={chatId} />

        {/* Agent panel as an overlay on narrow screens. */}
        {selectedAgentId && agentPanelOpen && !isWide ? (
          <Sheet
            open
            onOpenChange={(open) => !open && setAgentPanelOpen(false)}
          >
            <SheetContent
              side="right"
              showCloseButton={false}
              className="flex flex-col p-0 sm:max-w-md"
            >
              <SheetTitle className="sr-only">
                {selectedAgent?.name ?? ""}
              </SheetTitle>
              <AgentPanelBody
                agentId={selectedAgentId}
                currentChatId={chatId}
                onClose={() => setAgentPanelOpen(false)}
              />
            </SheetContent>
          </Sheet>
        ) : null}

        {/* Edit message */}
        <Dialog
          open={editMessage !== null}
          onOpenChange={(open) => !open && setEditMessage(null)}
        >
          <DialogContent>
            <DialogHeader>
              <DialogTitle>{t("message.edit")}</DialogTitle>
              <DialogDescription>
                {t("message.editDescription")}
              </DialogDescription>
            </DialogHeader>
            <textarea
              value={editText}
              onChange={(event) => setEditText(event.target.value)}
              rows={6}
              className="w-full resize-none rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:ring-1 focus-visible:ring-ring focus-visible:outline-none"
            />
            <DialogFooter>
              <Button variant="outline" onClick={() => setEditMessage(null)}>
                {t("app.cancel")}
              </Button>
              <Button onClick={() => void confirmEdit()}>
                {t("app.save")}
              </Button>
            </DialogFooter>
          </DialogContent>
        </Dialog>

        {/* Create project */}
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
                  onChange={(event) =>
                    setNewProjectDescription(event.target.value)
                  }
                />
              </div>
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setCreateProjectOpen(false)}
              >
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
    </AssistantRuntimeProvider>
  );
}
