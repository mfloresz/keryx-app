/**
 * Automations API client.
 *
 * An automation runs an agent's task prompt on a schedule (or via webhook),
 * in its own chat. Follows the admin-api.ts fetch pattern.
 */
import { apiFetch, readJson } from "#/services/http";

/**
 * Schedule spec: "every:15m" | "every:30m" | "every:1h" | "every:6h" |
 * "every:12h" | "every:24h" | "daily:HH:MM".
 */
export type ScheduleSpec = string;

export interface Automation {
  id: string;
  agentId: string;
  /** Optional human label (set by agent-created routines). */
  name?: string;
  checks?: string;
  overlap?: string;
  timeoutMinutes?: number;
  sameConversation?: boolean;
  delivery?: string;
  sourceChatId?: string;
  taskPrompt: string;
  schedule: ScheduleSpec;
  webhookOutUrl: string | null;
  outputSchema?: string | null;
  allowWriteTools: boolean;
  enabled: boolean;
  /** Chat where automation runs land; null until the first run. */
  chatId: string | null;
  lastRun: string | null;
  nextRun: string | null;
  consecutiveFailures: number;
  createdAt: string;
}


const automationsFetch = apiFetch;

export const listAutomations = () =>
  automationsFetch("/api/automations").then((r) => readJson<Automation[]>(r));

export const createAutomation = (payload: {
  agentId: string;
  name?: string;
  checks?: string;
  overlap?: string;
  timeoutMinutes?: number;
  sameConversation?: boolean;
  delivery?: string;
  taskPrompt: string;
  schedule: ScheduleSpec;
  webhookOutUrl?: string;
  outputSchema?: string;
  allowWriteTools: boolean;
}) =>
  automationsFetch("/api/automations", {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<Automation>(r));

export const updateAutomation = (
  id: string,
  payload: Partial<{
    name: string;
    checks: string;
    overlap: string;
    timeoutMinutes: number;
    sameConversation: boolean;
    delivery: string;
    taskPrompt: string;
    schedule: ScheduleSpec;
    webhookOutUrl: string | null;
    outputSchema: string | null;
    allowWriteTools: boolean;
    enabled: boolean;
  }>,
) =>
  automationsFetch(`/api/automations/${encodeURIComponent(id)}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<Automation>(r));

export const deleteAutomation = (id: string) =>
  automationsFetch(`/api/automations/${encodeURIComponent(id)}`, {
    method: "DELETE",
  }).then((r) => readJson<{ success: boolean }>(r));

/** Triggers a run; the run itself fires asynchronously. */
export const triggerAutomation = (id: string) =>
  automationsFetch(`/api/automations/${encodeURIComponent(id)}/trigger`, {
    method: "POST",
  }).then((r) => readJson<{ success: boolean }>(r));

