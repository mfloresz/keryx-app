/**
 * Capabilities API client: the skills gallery (user view + admin
 * management, SKILL.md import) and the plugins (MCP) catalog.
 */
import { getAuthAdapter } from "#/services/runtime";

export interface GallerySkill {
  id: string;
  name: string;
  description: string;
  instructions?: string;
  allowedTools?: string[];
  enabled?: boolean;
}

export interface PluginTool {
  name: string;
  remoteName: string;
  description: string;
  destructive: boolean;
}

export interface PluginServer {
  name: string;
  tools: PluginTool[];
}

export interface SkillFileInfo {
  id: string;
  skillId: string;
  path: string;
  content?: string;
}

async function capFetch(path: string, init?: RequestInit): Promise<Response> {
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

/** Enabled skills visible to any signed-in user (gallery + pinning). */
export const listGallerySkills = () =>
  capFetch("/api/skills").then((r) => readJson<GallerySkill[]>(r));

/** All skills incl. disabled + instructions (admin). */
export const listAdminSkills = () =>
  capFetch("/api/admin/skills").then((r) => readJson<GallerySkill[]>(r));

export const createAdminSkill = (payload: {
  name: string;
  description: string;
  instructions: string;
  allowedTools?: string[];
  enabled: boolean;
}) =>
  capFetch("/api/admin/skills", {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<GallerySkill>(r));

export const updateAdminSkill = (
  id: string,
  payload: Partial<{
    name: string;
    description: string;
    instructions: string;
    allowedTools: string[];
    enabled: boolean;
  }>,
) =>
  capFetch(`/api/admin/skills/${id}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<GallerySkill>(r));

export const deleteAdminSkill = (id: string) =>
  capFetch(`/api/admin/skills/${id}`, { method: "DELETE" }).then((r) =>
    readJson<{ success: boolean }>(r),
  );

/** Import a SKILL.md document pasted as text. */
export const importSkillMarkdown = (content: string) =>
  capFetch("/api/admin/skills/import", {
    method: "POST",
    body: JSON.stringify({ content }),
  }).then((r) => readJson<GallerySkill>(r));

/** Import a SKILL.md document from an http(s) URL (SSRF-guarded server-side). */
export const importSkillFromURL = (url: string) =>
  capFetch("/api/admin/skills/import-url", {
    method: "POST",
    body: JSON.stringify({ url }),
  }).then((r) => readJson<GallerySkill>(r));

export const listSkillFiles = (skillId: string) =>
  capFetch(`/api/admin/skills/${skillId}/files`).then((r) =>
    readJson<SkillFileInfo[]>(r),
  );

export const upsertSkillFile = (
  skillId: string,
  path: string,
  content: string,
) =>
  capFetch(`/api/admin/skills/${skillId}/files`, {
    method: "PUT",
    body: JSON.stringify({ path, content }),
  }).then((r) => readJson<SkillFileInfo>(r));

export const deleteSkillFile = (skillId: string, fileId: string) =>
  capFetch(`/api/admin/skills/${skillId}/files/${fileId}`, {
    method: "DELETE",
  }).then((r) => readJson<{ success: boolean }>(r));

/** Enabled MCP plugin servers and their discovered tools. */
export const listPlugins = () =>
  capFetch("/api/plugins").then((r) => readJson<PluginServer[]>(r));
