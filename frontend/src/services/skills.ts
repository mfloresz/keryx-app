import { translateCurrent } from "#/i18n";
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

/** Lists the skills effectively active for the caller (GET /api/skills):
 * own + shared, minus the ones they deactivated themselves. */
export async function listSkills(): Promise<SkillSummary[]> {
  const auth = await getAuthAdapter();
  const res = await fetch("/api/skills", {
    headers: await auth.getAuthorizationHeaders(),
  });
  if (!res.ok) {
    throw new Error(
      translateCurrent("capabilities.loadSkillsFailed", {
        status: res.status,
      }),
    );
  }
  return (await res.json()) as SkillSummary[];
}
