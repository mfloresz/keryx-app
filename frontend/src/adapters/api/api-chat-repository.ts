import type { ChatRepository, ChatVote } from "#/domain/chat/ports";
import type {
  ChatRecord,
  PublicChatRecord,
  StoredMessage,
} from "#/domain/chat/types";
import { apiFetch, readJson } from "#/services/http";

/**
 * Runtime validation at the fetch boundary: the server payload is
 * untrusted JSON, so messages are narrowed to StoredMessage here (the
 * only place this cast lives) instead of being asserted in components.
 * Malformed entries are dropped and kept entries get a guaranteed
 * `parts` array; a non-array messages field degrades to an empty
 * transcript rather than crashing the chat screen.
 */
function sanitizeChatMessages<T extends { messages: unknown }>(chat: T): T {
  const raw: unknown = chat.messages;
  if (!Array.isArray(raw)) return { ...chat, messages: [] };
  const messages: StoredMessage[] = [];
  let changed = false;
  for (const m of raw) {
    if (
      typeof m !== "object" ||
      m === null ||
      typeof (m as { id?: unknown }).id !== "string"
    ) {
      changed = true;
      continue;
    }
    const message = m as StoredMessage;
    if (Array.isArray(message.parts)) {
      messages.push(message);
    } else {
      changed = true;
      messages.push({ ...message, parts: [] });
    }
  }
  return changed ? ({ ...chat, messages } as T) : chat;
}

export const apiChatRepository: ChatRepository = {
  async listChats() {
    return readJson(await apiFetch("/api/chats"));
  },

  async createChat(chat) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch("/api/chats", {
          method: "POST",
          body: JSON.stringify(chat),
        }),
      ),
    );
  },

  async getChat(chatId) {
    const response = await apiFetch(`/api/chats/${chatId}`);
    if (response.status === 404) return null;
    return sanitizeChatMessages(await readJson<ChatRecord>(response));
  },

  async getPublicChat(chatId) {
    // No auth headers: this endpoint is readable by anonymous visitors.
    const response = await fetch(`/api/public/chats/${chatId}`);
    if (response.status === 404) return null;
    return sanitizeChatMessages(
      await readJson<PublicChatRecord>(response),
    );
  },

  async deleteChat(chatId) {
    await readJson(
      await apiFetch(`/api/chats/${chatId}`, { method: "DELETE" }),
    );
  },

  async deleteAllChats() {
    await readJson(await apiFetch("/api/chats", { method: "DELETE" }));
  },

  async updateTitle(chatId, title) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/title`, {
          method: "PATCH",
          body: JSON.stringify({ title }),
        }),
      ),
    );
  },

  async regenerateTitle(chatId, language) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/regenerate-title`, {
          method: "POST",
          body: JSON.stringify({ language }),
        }),
      ),
    );
  },

  async updateVisibility(chatId, visibility) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/visibility`, {
          method: "PATCH",
          body: JSON.stringify({ visibility }),
        }),
      ),
    );
  },

  async deleteMessage(chatId, payload) {
    await readJson(
      await apiFetch(`/api/chats/${chatId}/messages`, {
        method: "DELETE",
        body: JSON.stringify(payload),
      }),
    );
  },

  async switchBranch(chatId, payload) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/branches`, {
          method: "POST",
          body: JSON.stringify(payload),
        }),
      ),
    );
  },

  async forkChat(chatId, messageId) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/fork`, {
          method: "POST",
          body: JSON.stringify({ messageId }),
        }),
      ),
    );
  },

  async updatePreset(chatId, preset) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/preset`, {
          method: "PATCH",
          body: JSON.stringify({ preset }),
        }),
      ),
    );
  },

  async updateAgent(chatId, agentId) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/agent`, {
          method: "PATCH",
          body: JSON.stringify({ agentId }),
        }),
      ),
    );
  },

  async updateProject(chatId, projectId) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/project`, {
          method: "PATCH",
          body: JSON.stringify({ projectId }),
        }),
      ),
    );
  },

  async updateApprovalMode(chatId, approvalMode) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/approval-mode`, {
          method: "PATCH",
          body: JSON.stringify({ approvalMode }),
        }),
      ),
    );
  },

  async updatePinnedPlugins(chatId, pinnedPlugins) {
    return sanitizeChatMessages(
      await readJson<ChatRecord>(
        await apiFetch(`/api/chats/${chatId}/pinned-plugins`, {
          method: "PATCH",
          body: JSON.stringify({ pinnedPlugins }),
        }),
      ),
    );
  },

  async listFavorites() {
    return readJson(await apiFetch("/api/favorites"));
  },

  async getVotes(chatId) {
    return readJson<ChatVote[]>(await apiFetch(`/api/chats/${chatId}/votes`));
  },

  async saveVote(chatId, payload) {
    return readJson(
      await apiFetch(`/api/chats/${chatId}/votes`, {
        method: "POST",
        body: JSON.stringify(payload),
      }),
    );
  },
};
