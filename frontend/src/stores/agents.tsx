import * as React from "react";

import type { ChatAgent } from "#/domain/chat/types";
import { translateCurrent } from "#/i18n";
import { apiFetch } from "#/services/http";

export type Agent = ChatAgent;

/** Fields the create/update agent endpoints accept. */
interface AgentPayload {
  mcpRestricted?: boolean;
  mcpServerIds?: string[];
  name: string;
  description?: string;
  icon?: string;
  systemPrompt: string;
  tools?: string[];
  skills?: string[];
  starterPrompts?: string[];
  modelId?: string;
  temperature?: number | null;
  maxSteps?: number;
  approvalMode?: string;
  spaceId?: string;
}

interface AgentsContextValue {
  agents: Agent[];
  mine: Agent[];
  shared: Agent[];
  all: Agent[];
  isLoading: boolean;
  error: string | null;
  fetchAgents: () => Promise<void>;
  getAgent: (id: string) => Promise<Agent | null>;
  createAgent: (payload: AgentPayload) => Promise<Agent>;
  updateAgent: (id: string, payload: Partial<AgentPayload>) => Promise<Agent>;
  deleteAgent: (id: string) => Promise<void>;
  archiveAgent: (id: string, archived: boolean) => Promise<void>;
  duplicateAgent: (id: string) => Promise<Agent>;
}

const AgentsContext = React.createContext<AgentsContextValue | null>(null);

export function AgentsProvider({ children }: { children: React.ReactNode }) {
  const [agents, setAgents] = React.useState<Agent[]>([]);
  const [isLoading, setIsLoading] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);

  const fetchAgents = React.useCallback(async () => {
    setIsLoading(true);
    setError(null);
    try {
      const res = await apiFetch("/api/agents");
      if (!res.ok) {
        const payload = await res.json().catch(() => null);
        throw new Error(
          payload?.message ||
          translateCurrent("agents.loadFailedWithStatus", {
            status: res.status,
          }),
        );
      }
      const data = (await res.json()) as Agent[];
      // Sort: principal first, then by name. Every agent is owned by the
      // caller (there are no shared/global agents anymore).
      setAgents(
        [...data].sort((a, b) => {
          if (a.isPrincipal && !b.isPrincipal) return -1;
          if (!a.isPrincipal && b.isPrincipal) return 1;
          return a.name.localeCompare(b.name);
        }),
      );
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
      if (import.meta.env.DEV) console.error("[agents] fetch failed", err);
    } finally {
      setIsLoading(false);
    }
  }, []);

  const getAgent = React.useCallback(async (id: string): Promise<Agent | null> => {
    try {
      const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}`);
      if (res.status === 404) return null;
      if (!res.ok) throw new Error(translateCurrent("agents.getFailed"));
      const data = (await res.json()) as Agent;
      setAgents((current) => {
        const index = current.findIndex((a) => a.id === data.id);
        if (index >= 0) {
          const next = [...current];
          next[index] = data;
          return next;
        }
        return [...current, data];
      });
      return data;
    } catch {
      return null;
    }
  }, []);

  const createAgent = React.useCallback(
    async (payload: AgentPayload): Promise<Agent> => {
      const res = await apiFetch("/api/agents", {
        method: "POST",
        body: JSON.stringify(payload),
      });
      if (!res.ok) {
        const payloadError = await res.json().catch(() => null);
        throw new Error(
          payloadError?.message ||
          translateCurrent("agents.createFailedWithStatus", {
            status: res.status,
          }),
        );
      }
      const created = (await res.json()) as Agent;
      setAgents((current) => [created, ...current]);
      return created;
    },
    [],
  );

  const updateAgent = React.useCallback(
    async (id: string, payload: Partial<AgentPayload>): Promise<Agent> => {
      const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}`, {
        method: "PUT",
        body: JSON.stringify(payload),
      });
      if (!res.ok) {
        const payloadError = await res.json().catch(() => null);
        throw new Error(
          payloadError?.message ||
          translateCurrent("agents.updateFailedWithStatus", {
            status: res.status,
          }),
        );
      }
      const updated = (await res.json()) as Agent;
      setAgents((current) =>
        current.map((a) => (a.id === id ? { ...a, ...updated } : a)),
      );
      return updated;
    },
    [],
  );

  const deleteAgent = React.useCallback(async (id: string) => {
    const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}`, {
      method: "DELETE",
    });
    if (!res.ok) {
      const payload = await res.json().catch(() => null);
      throw new Error(
        payload?.message ||
        translateCurrent("agents.deleteFailedWithStatus", {
          status: res.status,
        }),
      );
    }
    setAgents((current) => current.filter((a) => a.id !== id));
  }, []);

  const archiveAgent = React.useCallback(
    async (id: string, archived: boolean) => {
      const res = await apiFetch(`/api/agents/${encodeURIComponent(id)}/archive`, {
        method: "POST",
        body: JSON.stringify({ archived }),
      });
      if (!res.ok) {
        const payloadError = await res.json().catch(() => null);
        throw new Error(
          payloadError?.message ||
            translateCurrent("agents.archiveFailedWithStatus", {
              status: res.status,
            }),
        );
      }
      const updated = (await res.json()) as Agent;
      setAgents((current) =>
        current.map((a) => (a.id === id ? { ...a, ...updated } : a)),
      );
    },
    [],
  );

  const duplicateAgent = React.useCallback(
    async (id: string): Promise<Agent> => {
      const res = await apiFetch(
        `/api/agents/${encodeURIComponent(id)}/duplicate`,
        { method: "POST" },
      );
      if (!res.ok) {
        const payload = await res.json().catch(() => null);
        throw new Error(
          payload?.message ||
          translateCurrent("agents.duplicateFailedWithStatus", {
            status: res.status,
          }),
        );
      }
      const created = (await res.json()) as Agent;
      setAgents((current) => [created, ...current]);
      return created;
    },
    [],
  );

  const value = React.useMemo<AgentsContextValue>(
    () => ({
      agents,
      mine: agents,
      shared: [],
      all: agents,
      isLoading,
      error,
      fetchAgents,
      getAgent,
      createAgent,
      updateAgent,
      deleteAgent,
      archiveAgent,
      duplicateAgent,
    }),
    [
      agents,
      isLoading,
      error,
      fetchAgents,
      getAgent,
      createAgent,
      updateAgent,
      deleteAgent,
      archiveAgent,
      duplicateAgent,
    ],
  );

  return (
    <AgentsContext.Provider value={value}>{children}</AgentsContext.Provider>
  );
}

export function useAgentsStore(): AgentsContextValue {
  const context = React.useContext(AgentsContext);
  if (!context) {
    throw new Error("useAgentsStore must be used inside an AgentsProvider");
  }
  return context;
}
