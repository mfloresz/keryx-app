/**
 * Builds the body sent with every chat stream request (submit, edit,
 * regenerate). Pure so the contract with the backend is testable.
 */

export interface ChatRequestBodyParams {
  preset: string;
  webSearch: boolean;
  language: string;
  /** Dynamic user context the backend injects into its system prompt. */
  username: string;
  agentId?: string | null;
  projectId?: string | null;
  /** Skills the user manually pinned for this message only. */
  pinnedSkills?: string[];
  /**
   * MCP server ids the user manually pinned for this message only. MCP
   * tools are opt-in: absent/empty means the backend offers no plugin
   * tools at all for the run.
   */
  pinnedPlugins?: string[];
  /**
   * Per-message approval choice from the composer: "ask" (default) or
   * "full" (run without asking). Only sent when "full"; the backend can
   * still tighten it when an agent configured a stricter mode.
   */
  approvalMode?: string;
  /** Injectable for tests; defaults to now. */
  now?: () => Date;
  timezone?: string;
}

export function buildChatRequestBody(params: ChatRequestBodyParams): {
  preset: string;
  webSearch: boolean;
  language: string;
  username: string;
  datetime: string;
  timezone: string;
  agentId?: string;
  projectId?: string;
  pinnedSkills?: string[];
  pinnedPlugins?: string[];
  approvalMode?: string;
} {
  const body = {
    preset: params.preset,
    webSearch: params.webSearch,
    language: params.language,
    username: params.username,
    datetime: (params.now ?? (() => new Date()))().toISOString(),
    timezone:
      params.timezone ??
      (Intl.DateTimeFormat().resolvedOptions().timeZone || ""),
    ...(params.agentId ? { agentId: params.agentId } : {}),
    ...(params.projectId ? { projectId: params.projectId } : {}),
    // Skills are per-message: omitted when empty. Plugin presence
    // matters: an explicit list (even empty) is the chat's current
    // selection; omitting it lets the backend fall back to the
    // selection persisted on the chat.
    ...(params.pinnedSkills?.length
      ? { pinnedSkills: params.pinnedSkills }
      : {}),
    ...(params.pinnedPlugins !== undefined
      ? { pinnedPlugins: params.pinnedPlugins }
      : {}),
    // Only "full" travels: "ask" is the backend default (and an agent's
    // configured mode still applies when the field is absent).
    ...(params.approvalMode === "full"
      ? { approvalMode: params.approvalMode }
      : {}),
  };
  return body;
}
