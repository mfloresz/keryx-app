/**
 * Bot groups + personal spaces API client, and the active-space helper
 * (persisted in localStorage; "" means the default unscoped bucket).
 */
import { getAuthAdapter } from "#/services/runtime";

export interface BotGroup {
  id: string;
  name: string;
  masterAgentId: string;
  memberAgentIds?: string[];
  chatId?: string;
  createdAt?: string;
}

export interface Space {
  id: string;
  name: string;
  createdAt?: string;
}

const SPACE_KEY = "keryx-active-space";

export function getActiveSpaceId(): string {
  try {
    return localStorage.getItem(SPACE_KEY) ?? "";
  } catch {
    return "";
  }
}

export function setActiveSpaceId(id: string): void {
  try {
    if (id) localStorage.setItem(SPACE_KEY, id);
    else localStorage.removeItem(SPACE_KEY);
  } catch {
    // Storage unavailable; the switcher simply will not persist.
  }
}

async function wsFetch(path: string, init?: RequestInit): Promise<Response> {
  const auth = await getAuthAdapter();
  const headers: Record<string, string> = {
    "content-type": "application/json",
    ...(await auth.getAuthorizationHeaders()),
    ...(init?.headers as Record<string, string> | undefined),
  };
  return fetch(path, { ...init, headers });
}

async function readJson<T>(response: Response): Promise<T> {
  if (!response.ok) {
    const payload = await response.json().catch(() => null);
    throw new Error(
      typeof payload?.message === "string"
        ? payload.message
        : `Request failed: ${response.status}`,
    );
  }
  return (await response.json()) as T;
}

export const listBotGroups = () =>
  wsFetch("/api/groups").then((r) => readJson<BotGroup[]>(r));

export const createBotGroup = (payload: {
  name: string;
  masterAgentId: string;
  memberAgentIds: string[];
  spaceId?: string;
}) =>
  wsFetch("/api/groups", {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<BotGroup>(r));

export const deleteBotGroup = (id: string) =>
  wsFetch(`/api/groups/${id}`, { method: "DELETE" }).then((r) =>
    readJson<{ success: boolean }>(r),
  );

export const listSpaces = () =>
  wsFetch("/api/spaces").then((r) => readJson<Space[]>(r));

export const createSpace = (name: string) =>
  wsFetch("/api/spaces", {
    method: "POST",
    body: JSON.stringify({ name }),
  }).then((r) => readJson<Space>(r));

export const deleteSpace = (id: string) =>
  wsFetch(`/api/spaces/${id}`, { method: "DELETE" }).then((r) =>
    readJson<{ success: boolean }>(r),
  );
