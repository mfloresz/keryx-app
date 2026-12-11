/**
 * Plugins API client: the caller's own MCP servers (per-user), their OAuth
 * login flow, and the per-user Telegram plugin configuration.
 */
import { apiFetch, readJson } from "#/services/http";

export interface McpServerInfo {
  id: string;
  ownerId?: string;
  name: string;
  transport?: string;
  auth?: string;
  url?: string;
  command?: string;
  args?: string[];
  enabled: boolean;
  headerNames?: string[];
  envNames?: string[];
  oauthConnected?: boolean;
  /** Favicon fetched by the backend from the server URL's origin, when found. */
  iconUrl?: string;
  instructions?: string;
  disabledTools?: string[];
}

export interface McpServerPayload {
  name: string;
  transport?: string;
  auth?: string;
  url?: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  enabled: boolean;
  headers?: Record<string, string>;
  instructions?: string;
  disabledTools?: string[];
}

export interface McpOAuthLoginResponse {
  connected: boolean;
  pending?: boolean;
  authorizationUrl?: string;
}

export interface McpOAuthStatus {
  auth: string;
  oauthConnected: boolean;
  pending: boolean;
  authorizationUrl?: string;
  error?: string;
}

export const startMcpOAuthLogin = (id: string) =>
  apiFetch(`/api/mcp-servers/${id}/oauth/login`, {
    method: "POST",
  }).then((r) => readJson<McpOAuthLoginResponse>(r));

export const getMcpOAuthStatus = (id: string) =>
  apiFetch(`/api/mcp-servers/${id}/oauth/status`).then((r) =>
    readJson<McpOAuthStatus>(r),
  );

export const disconnectMcpOAuth = (id: string) =>
  apiFetch(`/api/mcp-servers/${id}/oauth/disconnect`, {
    method: "POST",
  }).then((r) => readJson<Record<string, unknown>>(r));

export const listMcpServers = () =>
  apiFetch("/api/mcp-servers").then((r) => readJson<McpServerInfo[]>(r));

export const createMcpServer = (payload: McpServerPayload) =>
  apiFetch("/api/mcp-servers", {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<McpServerInfo>(r));

export const updateMcpServer = (id: string, payload: McpServerPayload) =>
  apiFetch(`/api/mcp-servers/${id}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<McpServerInfo>(r));

export const deleteMcpServer = (id: string) =>
  apiFetch(`/api/mcp-servers/${id}`, { method: "DELETE" }).then((r) =>
    readJson<Record<string, unknown>>(r),
  );

export const testMcpServer = (id: string) =>
  apiFetch(`/api/mcp-servers/${id}/test`, { method: "POST" }).then((r) =>
    readJson<{ tools: { name: string; description: string }[] }>(r),
  );

export interface TelegramConfig {
  enabled: boolean;
  configured: boolean;
  mainAgentId: string;
  allowedIds: number[];
  notifyChatId: number;
  notifyTasks: boolean;
  useMarkdownV2: boolean;
}

export const getTelegramConfig = () =>
  apiFetch("/api/telegram/config").then((r) => readJson<TelegramConfig>(r));

export const setTelegramConfig = (payload: {
  enabled: boolean;
  botToken?: string;
  mainAgentId: string;
  allowedIds: number[];
  notifyChatId: number;
  notifyTasks: boolean;
  useMarkdownV2: boolean;
}) =>
  apiFetch("/api/telegram/config", {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<TelegramConfig>(r));

/** One-click catalog entries (MCP servers prefilled; Telegram is builtin). */
export interface McpPreset {
  id: string;
  name: string;
  url: string;
  instructions: string;
  /** Local brand SVG (frontend/public/icons), shown on the preset card. */
  icon?: string;
}

export const MCP_PRESETS: McpPreset[] = [
  {
    id: "canva",
    name: "Canva",
    url: "https://mcp.canva.com/mcp",
    icon: "/icons/canva.svg",
    instructions:
      "Canva design workflows are often asynchronous: when a tool returns a job id, poll its status tool until the job reaches a terminal state. Once a design exists, reply with its edit URL so the user can open it in Canva. Exported/thumbnail URLs are signed and expire quickly — surface them promptly.",
  },
  {
    id: "krea",
    name: "Krea",
    url: "https://api.krea.ai/mcp",
    instructions:
      "Krea generation is asynchronous: when a tool returns a job id, poll its status/result tool a few seconds apart until the job completes, then show the finished asset in your reply. Never announce completion before the job reports it.",
  },
];
