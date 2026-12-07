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

const capFetch = apiFetch;

/** Enabled skills visible to any signed-in user (gallery + pinning).
 * Wire shape: SkillSummary (no instructions/enabled — admin only). */
export const listGallerySkills = () =>
  capFetch("/api/skills").then((r) => readJson<SkillSummary[]>(r));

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

/** One bundled text file of a folder-shaped skill import. */
export interface SkillBundleFileInput {
  path: string;
  content: string;
}

/** Import a folder-shaped skill sent as a file list (SKILL.md may be one of
 * the files or the separate content; the common top-folder prefix, if any,
 * is stripped server-side and the rest become bundled skill files). */
export const importSkillBundleFiles = (files: SkillBundleFileInput[]) =>
  capFetch("/api/admin/skills/import-bundle", {
    method: "POST",
    body: JSON.stringify({ files }),
  }).then((r) => readJson<GallerySkill>(r));

/** Import a folder-shaped skill uploaded as a .zip archive of the folder. */
export const importSkillBundleZip = (file: File) => {
  const form = new FormData();
  form.append("bundle", file);
  return capFetch("/api/admin/skills/import-bundle", {
    method: "POST",
    body: form,
  }).then((r) => readJson<GallerySkill>(r));
};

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
