/**
 * Capabilities API client: the skills gallery (user view + admin
 * management, SKILL.md import) and the plugins (MCP) catalog.
 */
import { apiFetch, readJson } from "#/services/http";
import type { SkillSummary } from "#/services/skills";

export type { SkillSummary };

export interface GallerySkill {
  id: string;
  name: string;
  description: string;
  instructions?: string;
  allowedTools?: string[];
  enabled?: boolean;
  shared?: boolean;
  mine?: boolean;
  active?: boolean;
  agentId?: string;
  agentName?: string;
}

export interface SkillFileInfo {
  id: string;
  skillId: string;
  path: string;
  content?: string;
}

const capFetch = apiFetch;

/** Every skill visible to the caller (own + shared) with its effective
 * state for them: mine/shared/active flags for the capabilities page. */
export const listSkillsCatalog = () =>
  capFetch("/api/skills/catalog").then((r) => readJson<GallerySkill[]>(r));

/** The caller's personal on/off choice for one visible skill. */
export const setSkillActivation = (id: string, enabled: boolean) =>
  capFetch(`/api/skills/${id}/activation`, {
    method: "PUT",
    body: JSON.stringify({ enabled }),
  }).then((r) => readJson<{ success: boolean; active: boolean }>(r));

export const createSkill = (payload: {
  name: string;
  description: string;
  instructions: string;
  allowedTools?: string[];
  enabled: boolean;
  shared?: boolean;
  /** Bind the skill privately to one of the caller's agents. */
  agentId?: string;
}) =>
  capFetch("/api/skills", {
    method: "POST",
    body: JSON.stringify(payload),
  }).then((r) => readJson<GallerySkill>(r));

export const updateSkill = (
  id: string,
  payload: Partial<{
    name: string;
    description: string;
    instructions: string;
    allowedTools: string[];
    enabled: boolean;
    shared: boolean;
  }>,
) =>
  capFetch(`/api/skills/${id}`, {
    method: "PUT",
    body: JSON.stringify(payload),
  }).then((r) => readJson<GallerySkill>(r));

export const deleteSkill = (id: string) =>
  capFetch(`/api/skills/${id}`, { method: "DELETE" }).then((r) =>
    readJson<{ success: boolean }>(r),
  );

/** Import a SKILL.md document pasted as text (owned by the caller). */
export const importSkillMarkdown = (
  content: string,
  shared = false,
  agentId?: string,
) =>
  capFetch("/api/skills/import", {
    method: "POST",
    body: JSON.stringify({ content, shared, agentId }),
  }).then((r) => readJson<GallerySkill>(r));

/** Import a SKILL.md document from an http(s) URL (SSRF-guarded server-side). */
export const importSkillFromURL = (url: string, shared = false, agentId?: string) =>
  capFetch("/api/skills/import-url", {
    method: "POST",
    body: JSON.stringify({ url, shared, agentId }),
  }).then((r) => readJson<GallerySkill>(r));

/** One bundled text file of a folder-shaped skill import. */
export interface SkillBundleFileInput {
  path: string;
  content: string;
}

/** Import a folder-shaped skill sent as a file list (SKILL.md may be one of
 * the files or the separate content; the common top-folder prefix, if any,
 * is stripped server-side and the rest become bundled skill files). */
export const importSkillBundleFiles = (
  files: SkillBundleFileInput[],
  shared = false,
  agentId?: string,
) =>
  capFetch("/api/skills/import-bundle", {
    method: "POST",
    body: JSON.stringify({ files, shared, agentId }),
  }).then((r) => readJson<GallerySkill>(r));

/** Import a folder-shaped skill uploaded as a .zip archive of the folder. */
export const importSkillBundleZip = (file: File, agentId?: string) => {
  const form = new FormData();
  form.append("bundle", file);
  if (agentId) form.append("agentId", agentId);
  return capFetch("/api/skills/import-bundle", {
    method: "POST",
    body: form,
  }).then((r) => readJson<GallerySkill>(r));
};

export const listSkillFiles = (skillId: string) =>
  capFetch(`/api/skills/${skillId}/files`).then((r) =>
    readJson<SkillFileInfo[]>(r),
  );

export const upsertSkillFile = (
  skillId: string,
  path: string,
  content: string,
) =>
  capFetch(`/api/skills/${skillId}/files`, {
    method: "PUT",
    body: JSON.stringify({ path, content }),
  }).then((r) => readJson<SkillFileInfo>(r));

export const deleteSkillFile = (skillId: string, fileId: string) =>
  capFetch(`/api/skills/${skillId}/files/${fileId}`, {
    method: "DELETE",
  }).then((r) => readJson<{ success: boolean }>(r));

