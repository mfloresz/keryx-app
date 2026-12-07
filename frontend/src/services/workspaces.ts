/**
 * Bot groups + personal spaces API client, and the active-space helper
 * (persisted in localStorage; "" means the default unscoped bucket).
 */
import { apiFetch, readJson } from "#/services/http";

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

const wsFetch = apiFetch;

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
