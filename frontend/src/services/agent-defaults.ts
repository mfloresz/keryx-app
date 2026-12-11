/** Agent creation defaults API client (templates for new agents). */
import { apiFetch, readJson } from "#/services/http";

export interface AutomationTemplate {
  name: string;
  instructions: string;
  schedule: string;
  checks?: string;
  enabled: boolean;
}

export interface AgentDefaults {
  ownerId?: string;
  skillIds?: string[];
  routines?: AutomationTemplate[];
  modelId?: string;
}

export const getAgentDefaults = () =>
  apiFetch("/api/agent-defaults").then((r) => readJson<AgentDefaults>(r));

export const setAgentDefaults = (payload: AgentDefaults) =>
  apiFetch("/api/agent-defaults", {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<AgentDefaults>(r));
