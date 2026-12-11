import { translateCurrent } from "#/i18n";
import { getAuthAdapter } from "#/services/runtime";

/** Public shape of GET /api/skills (Go: skillSummary in
 * internal/api/router_admin_skills.go). */
export interface SkillSummary {
  id: string;
  name: string;
  description: string;
  allowedTools?: string[];
  agentId?: string;
}

/** One entry of GET /api/agents/{id}/skills: a skill of that agent,
 * annotated with where it comes from and its effective state. */
export interface AgentSkillItem extends SkillSummary {
  instructions?: string;
  enabled?: boolean;
  shared?: boolean;
  origin: "private" | "assigned";
  active?: boolean;
}

/** Name existing consumers use for the same wire shape. */
export type SkillInfo = SkillSummary;

/** Lists the skills effectively active for the caller (GET /api/skills):
 * own + shared panel skills, minus the ones they deactivated themselves.
 * With agentId, that agent's effective skills instead (private +
 * assigned) — what the composer of an agent chat may pin. */
export async function listSkills(agentId?: string): Promise<SkillSummary[]> {
  const auth = await getAuthAdapter();
  const url = agentId
    ? `/api/skills?agentId=${encodeURIComponent(agentId)}`
    : "/api/skills";
  const res = await fetch(url, {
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

export interface SkillProposalItem {
  id: string;
  agentId: string;
  skillId?: string;
  action: "create" | "update" | "delete";
  name: string;
  description?: string;
  instructions?: string;
  allowedTools?: string[];
  warnings?: string[];
  status: "pending" | "applied" | "rejected";
  createdAt?: string;
}

export async function listSkillProposals(
  agentId: string,
  status = "pending",
): Promise<SkillProposalItem[]> {
  const auth = await getAuthAdapter();
  const res = await fetch(
    `/api/agents/${encodeURIComponent(agentId)}/skills/proposals?status=${encodeURIComponent(status)}`,
    { headers: await auth.getAuthorizationHeaders() },
  );
  if (!res.ok) throw new Error("Failed to load skill proposals");
  return (await res.json()) as SkillProposalItem[];
}

export async function decideSkillProposal(
  agentId: string,
  proposalId: string,
  accept: boolean,
): Promise<void> {
  const auth = await getAuthAdapter();
  const res = await fetch(
    `/api/agents/${encodeURIComponent(agentId)}/skills/proposals/${encodeURIComponent(proposalId)}/decide`,
    {
      method: "POST",
      headers: {
        ...(await auth.getAuthorizationHeaders()),
        "Content-Type": "application/json",
      },
      body: JSON.stringify({ accept }),
    },
  );
  if (!res.ok) throw new Error("Failed to decide skill proposal");
}

/** Merged skill list of one agent (private + assigned panel skills with
 * origin/active flags): GET /api/agents/{id}/skills. */
export async function listAgentSkills(
  agentId: string,
): Promise<AgentSkillItem[]> {
  const auth = await getAuthAdapter();
  const res = await fetch(`/api/agents/${encodeURIComponent(agentId)}/skills`, {
    headers: await auth.getAuthorizationHeaders(),
  });
  if (!res.ok) {
    throw new Error(
      translateCurrent("capabilities.loadSkillsFailed", {
        status: res.status,
      }),
    );
  }
  return (await res.json()) as AgentSkillItem[];
}
