import type { LanguageModelUsage } from "ai";

/**
 * Minimal shape of a persisted chat message as served by the API.
 * Message parts stay opaque (`unknown[]`): the AI SDK's `UIMessage` is
 * the render-time type, this is the storage-time contract. Extra fields
 * sent by the server are preserved by the index signature.
 */
export interface StoredMessage {
  id: string;
  role?: string;
  parts: unknown[];
  createdAt?: string;
  metadata?: Record<string, unknown>;
  [key: string]: unknown;
}

export interface ChatBranchSnapshot {
  id: string;
  label: string;
  createdAt: string;
  messages: StoredMessage[];
}

export interface ChatBranchState {
  rootMessageId: string;
  includeRoot: boolean;
  currentSnapshotId: string;
  snapshots: ChatBranchSnapshot[];
}

export interface ChatRecord {
  id: string;
  title: string | null;
  visibility: "public" | "private";
  createdAt: string;
  messages: StoredMessage[];
  votes: unknown[];
  webSearch?: boolean;
  agentId?: string | null;
  preset?: string | null;
  projectId?: string | null;
  /** Persisted composer permission choice for this chat: "ask" | "full". */
  approvalMode?: string | null;
  /** Persisted pinned MCP server ids for this chat. */
  pinnedPlugins?: string[] | null;
  lastUsage?: LanguageModelUsage;
  branches?: Record<string, ChatBranchState>;
  kind?: string;
  taskId?: string;
  groupId?: string;
  spaceId?: string;
}

export interface ChatIndexEntry {
  id: string;
  title: string | null;
  visibility: "public" | "private";
  createdAt: string;
  agentId?: string;
  kind?: string;
  taskId?: string;
  groupId?: string;
  spaceId?: string;
}

/** Read-only view of a shared chat, served to unauthenticated visitors. */
export interface PublicChatRecord {
  id: string;
  title: string;
  messages: StoredMessage[];
  createdAt: string;
}

export interface FavoriteMessageEntry {
  chatId: string;
  chatTitle: string | null;
  chatCreatedAt: string;
  messageId: string;
  messagePreview: string;
  messageCreatedAt: string;
}

export interface AttachmentReference {
  id: string;
  filename: string;
  mediaType: string;
  size: number;
}

/** A knowledge file attached to an agent on the backend; same wire shape
 * as AttachmentReference (store.AttachmentInfo on the Go side). */
export type AgentKnowledge = AttachmentReference;

export interface ChatAgent {
  id: string;
  builtinId?: string;
  ownerId?: string;
  name: string;
  description?: string;
  icon?: string;
  systemPrompt: string;
  source: "builtin" | "override" | "global_custom" | "user_custom";
  /** Extra tools the agent may use: "web_search" | "fetch_url" |
   * "update_artifact" | "delegate". */
  tools?: string[];
  /** Pinned model preset id or full public model ID; empty = chat preset. */
  modelId?: string;
  /** Sampling temperature; absent = provider default. */
  temperature?: number;
  /** Cap on model-tool loop iterations; absent/0 = server default. */
  maxSteps?: number;
  approvalMode?: string;
  spaceId?: string;
  /** Skills the agent has access to (configured by the admin). */
  skills?: string[];
  /** Suggested first messages shown on an empty conversation. */
  starterPrompts?: string[];
  /** Files the agent can consult (edit page only). */
  knowledge?: AgentKnowledge[];
}

export interface ChatListItem {
  id: string;
  label: string;
  to: string;
  createdAt: string;
  /** Sharing state; undefined is treated as private. */
  visibility?: "public" | "private";
  kind?: string;
  agentId?: string;
  groupId?: string;
  spaceId?: string;
}
