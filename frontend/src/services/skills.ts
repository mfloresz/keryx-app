import { getAuthAdapter } from "#/services/runtime";

/** Public shape of GET /api/skills (Go: skillSummary in
 * internal/api/router_admin_skills.go). */
export interface SkillSummary {
  id: string;
  name: string;
  description: string;
  allowedTools?: string[];
}

/** Name existing consumers use for the same wire shape. */
export type SkillInfo = SkillSummary;

/** Lists the skills the admin has enabled (GET /api/skills). */
export async function listSkills(): Promise<SkillSummary[]> {
  const auth = await getAuthAdapter();
  const res = await fetch("/api/skills", {
    headers: await auth.getAuthorizationHeaders(),
  });
  if (!res.ok) {
    throw new Error(`Failed to load skills: ${res.status}`);
  }
  return (await res.json()) as SkillSummary[];
}
