/**
 * Agent tasks API client: durable work units owned by an agent. Each task
 * has its own chat, lifecycle status, and can be cancelled/retried.
 */
import { apiFetch, readJson } from "#/services/http";

export type TaskStatus =
  | "queued"
  | "running"
  | "succeeded"
  | "failed"
  | "cancelled"
  | "interrupted";

export interface AgentTask {
  id: string;
  agentId: string;
  chatId?: string;
  automationId?: string;
  kind: "manual" | "scheduled" | "delegated";
  title: string;
  taskPrompt: string;
  status: TaskStatus;
  allowWriteTools: boolean;
  outputSchema?: string;
  tokens: number;
  attempts: number;
  lastError?: string;
  summary?: string;
  startedAt?: string;
  finishedAt?: string;
  createdAt?: string;
}

const tasksFetch = apiFetch;

export const listAllTasks = () =>
  tasksFetch("/api/tasks").then((r) => readJson<AgentTask[]>(r));

export const listAgentTasks = (agentId: string) =>
  tasksFetch(`/api/agents/${encodeURIComponent(agentId)}/tasks`).then((r) =>
    readJson<AgentTask[]>(r),
  );

export const createAgentTask = (
  agentId: string,
  payload: {
    taskPrompt: string;
    projectId?: string;
    allowWriteTools?: boolean;
    outputSchema?: string;
  },
) =>
  tasksFetch(`/api/agents/${encodeURIComponent(agentId)}/tasks`, {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<AgentTask>(r));

export const cancelAgentTask = (taskId: string) =>
  tasksFetch(`/api/tasks/${encodeURIComponent(taskId)}/cancel`, {
    method: "POST",
  }).then((r) => readJson<AgentTask>(r));

export const retryAgentTask = (taskId: string) =>
  tasksFetch(`/api/tasks/${encodeURIComponent(taskId)}/retry`, {
    method: "POST",
  }).then((r) => readJson<AgentTask>(r));

/** Starts a new bot conversation thread (chat bound to the agent). */
export const createAgentThread = (agentId: string) =>
  tasksFetch(`/api/agents/${encodeURIComponent(agentId)}/threads`, {
    method: "POST",
  }).then((r) => readJson<{ chatId: string }>(r));

/** Opens (creating on first use) the agent's main conversation. */
export const openAgentHomeChat = (agentId: string) =>
  tasksFetch(`/api/agents/${encodeURIComponent(agentId)}/home-chat`, {
    method: "POST",
  }).then((r) => readJson<{ chatId: string; created: boolean }>(r));
