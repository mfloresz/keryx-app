/**
 * Token accounting of a chat's most recent run, as persisted by the
 * server (`lastUsage`), overwritten on every finished turn. The plain
 * fields sum the turn's model→tool steps (what the turn cost); the
 * `last*` fields mirror only the final step — its prompt is what
 * actually occupied the context window, so occupancy is computed from
 * those. Fields mirror the Go `ai.Usage` JSON shape; any of them may
 * be absent when a provider does not report it, and `last*` is absent
 * on usage recorded before it was tracked.
 */
export interface ChatUsage {
  inputTokens?: number;
  outputTokens?: number;
  reasoningTokens?: number;
  cacheReadTokens?: number;
  cacheWriteTokens?: number;
  /** Final step's prompt tokens (window occupancy basis). */
  lastInputTokens?: number;
  /** Final step's completion tokens (window occupancy basis). */
  lastOutputTokens?: number;
  lastReasoningTokens?: number;
  lastCacheReadTokens?: number;
  lastCacheWriteTokens?: number;
  /** Context window size (tokens) of the model that produced the usage. */
  contextLimitTokens?: number;
}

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
  lastUsage?: ChatUsage;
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
  /** Token accounting of the chat's most recent run, when reported. */
  lastUsage?: ChatUsage;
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
  /** True for the user's single system-seeded principal agent. */
  isPrincipal?: boolean;
  ownerId?: string;
  name: string;
  description?: string;
  icon?: string;
  systemPrompt: string;
  source: "principal" | "user_custom";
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
  /** Archived agents are hidden everywhere except the agents page. */
  archived?: boolean;
  /** MCP restriction: false = unrestricted; true = only mcpServerIds. */
  mcpRestricted?: boolean;
  mcpServerIds?: string[];
  /** Panel skill IDs assigned to this agent (its private skills are
   * bound by agentId on the skill itself and always available to it). */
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
  /** Token accounting of the chat's most recent run (title bar display). */
  lastUsage?: ChatUsage;
  /** Sharing state; undefined is treated as private. */
  visibility?: "public" | "private";
  kind?: string;
  agentId?: string;
  groupId?: string;
  spaceId?: string;
}
