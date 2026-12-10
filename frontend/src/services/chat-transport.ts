import { translateCurrent } from "#/i18n";
import { getAuthAdapter } from "#/services/runtime";

export function getChatStreamApi(chatId: string): string {
  return `/api/chats/${chatId}/stream`;
}

export async function getChatTransportHeaders(): Promise<Record<string, string>> {
  const auth = await getAuthAdapter();
  return await auth.getAuthorizationHeaders();
}

/**
 * Asks the backend to stop the active generation for this chat. The
 * browser-side abort no longer cancels server-side runs, so the stop
 * button must call this explicitly alongside the local `stop()`.
 */
export async function cancelChatStream(chatId: string): Promise<void> {
  try {
    await fetch(`/api/chats/${chatId}/cancel`, {
      method: "POST",
      headers: await getChatTransportHeaders(),
    });
  } catch {
    // Fire-and-forget: the local abort already stopped the UI.
  }
}

/**
 * Queue a steering message into the chat's active run (it is injected
 * between model steps; the run keeps going instead of being cancelled).
 */
export async function steerChat(chatId: string, text: string): Promise<void> {
  const res = await fetch(`/api/chats/${chatId}/steer`, {
    method: "POST",
    headers: {
      "content-type": "application/json",
      ...(await getChatTransportHeaders()),
    },
    body: JSON.stringify({ text }),
  });
  if (!res.ok) {
    throw new Error(
      translateCurrent("errors.requestFailed", { status: res.status }),
    );
  }
}

/**
 * Clear a conversation (rakazo clearThread): cancels any active run,
 * deletes all messages and resets the rolling summary server-side.
 */
export async function clearChatMessages(chatId: string): Promise<void> {
  const res = await fetch(`/api/chats/${chatId}/clear`, {
    method: "POST",
    headers: await getChatTransportHeaders(),
  });
  if (!res.ok) {
    throw new Error(
      translateCurrent("errors.requestFailed", { status: res.status }),
    );
  }
}
