import type { ChatBranchState } from "#/domain/chat/types";

function cloneJson<T>(value: T): T {
  return JSON.parse(JSON.stringify(value));
}

/**
 * Minimal chat shape branch annotation needs: messages plus branches.
 * The message element is structural (`id` + opaque `metadata`) rather
 * than StoredMessage because callers pass live UIMessage values whose
 * `metadata` is `unknown` in ai v7, while StoredMessage (the storage
 * contract) types it as Record<string, unknown>. Both satisfy this.
 */
export interface BranchAnnotatedChat {
  messages: Array<{ id: string; metadata?: unknown }>;
  branches?: Record<string, ChatBranchState>;
}

export function annotateBranchMetadata(
  chat: BranchAnnotatedChat,
): BranchAnnotatedChat {
  const annotated = cloneJson(chat);
  const branchStates = Object.values(annotated.branches ?? {});

  branchStates.forEach((state) => {
    if (state.snapshots.length <= 1) return;

    const rootIndex = annotated.messages.findIndex(
      (message) => message.id === state.rootMessageId,
    );
    if (rootIndex === -1) return;

    const targetIndex = state.includeRoot ? rootIndex : rootIndex + 1;
    const targetMessage = annotated.messages[targetIndex];
    if (!targetMessage) return;

    const currentIndex = state.snapshots.findIndex(
      (snapshot) => snapshot.id === state.currentSnapshotId,
    );

    const existingMetadata = targetMessage.metadata;
    targetMessage.metadata = {
      ...(typeof existingMetadata === "object" && existingMetadata !== null
        ? existingMetadata
        : {}),
      keryxBranch: {
        rootMessageId: state.rootMessageId,
        currentSnapshotId: state.currentSnapshotId,
        currentIndex,
        snapshotCount: state.snapshots.length,
        snapshots: state.snapshots.map((snapshot) => ({
          id: snapshot.id,
          label: snapshot.label,
          createdAt: snapshot.createdAt,
        })),
      },
    };
  });

  return annotated;
}


/**
 * True when a message has anything the transcript will actually display.
 *
 * Used to decide whether the "thinking" placeholder is still needed: an
 * assistant message that only carries an empty text part (the transport
 * opens one as soon as the run starts) is not renderable yet. The same
 * applies to an empty reasoning part: `ChatMessageItem` drops reasoning
 * blocks whose text is blank, so counting one as output would hide the
 * placeholder while the screen still shows nothing.
 */
export function hasRenderableContent(
  message: { parts?: unknown[] | null } | null | undefined,
): boolean {
  if (!message || !Array.isArray(message.parts)) return false;

  return message.parts.some((part) => {
    if (!part || typeof part !== "object") return false;
    const candidate = part as { type?: unknown; text?: unknown };
    const type = candidate.type;

    // Both text and reasoning only reach the screen when they contain
    // non-blank text. A reasoning part can exist with an empty/whitespace
    // string for seconds (the SDK opens it on `reasoning-start`, and the
    // provider may stream just a newline), so checking the type alone
    // would make the placeholder disappear too early.
    if (type === "text" || type === "reasoning") {
      return (
        typeof candidate.text === "string" && candidate.text.trim().length > 0
      );
    }
    if (type === "file") return true;
    if (typeof type !== "string") return false;

    // Tool, source and data parts render a row of their own. Structural
    // parts such as `step-start` are deliberately excluded: they carry no
    // visible output and would hide the placeholder too early.
    return (
      type === "dynamic-tool" ||
      type.startsWith("tool-") ||
      type.startsWith("source-") ||
      type.startsWith("data-")
    );
  });
}
