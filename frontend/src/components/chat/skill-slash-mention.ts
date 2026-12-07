import type { SkillInfo } from "#/services/skills";

/**
 * Slash-trigger parsing and matching for the skill picker in the chat
 * composer. Typing `/` (at the start of the input or after whitespace)
 * opens the picker; continuing to type filters the skills live. Selecting
 * one pins it for the next message (see `pinnedSkills` in
 * chat-prompt-input.tsx) and removes the `/query` token from the text.
 */
export interface SkillTrigger {
  /** Index of the `/` that opened the picker. */
  start: number;
  /** Index one past the last query character (the caret position). */
  end: number;
  /** Text typed after the `/`, up to the caret. */
  query: string;
}

/**
 * Finds the skill trigger ending at `caret`, if any. The `/` must start the
 * input or follow whitespace, so URLs (`https://…`) and mid-word slashes
 * never open the picker, and the query stops at the first space.
 */
export function parseSkillTrigger(
  text: string,
  caret: number,
): SkillTrigger | null {
  const clamped = Math.max(0, Math.min(caret, text.length));
  const before = text.slice(0, clamped);
  const match = /\/([^\s/]*)$/.exec(before);
  if (!match) return null;
  const start = before.length - match[0].length;
  if (start > 0 && !/\s/.test(before[start - 1])) return null;
  return { start, end: clamped, query: match[1] };
}

/**
 * Removes the `/query` token described by `trigger` from `text`, keeping
 * whatever surrounds it.
 */
export function removeSkillTrigger(text: string, trigger: SkillTrigger) {
  return text.slice(0, trigger.start) + text.slice(trigger.end);
}

/** Lowercases and folds `_`/`-` together, so `api_des` matches `api-design`. */
function normalize(value: string) {
  return value.toLowerCase().replace(/_/g, "-");
}

/**
 * Filters `skills` by `query` (case-insensitive): name prefix first, then
 * name substring, then description substring. The catalog order (sorted by
 * name on the server) is preserved within each rank. An empty query matches
 * every skill.
 */
export function filterSkills(skills: SkillInfo[], query: string): SkillInfo[] {
  const needle = normalize(query.trim());
  if (!needle) return [...skills];

  const ranked: Array<{ skill: SkillInfo; rank: number; index: number }> = [];
  skills.forEach((skill, index) => {
    const name = normalize(skill.name);
    let rank = -1;
    if (name.startsWith(needle)) rank = 0;
    else if (name.includes(needle)) rank = 1;
    else if (normalize(skill.description ?? "").includes(needle)) rank = 2;
    if (rank >= 0) ranked.push({ skill, rank, index });
  });

  return ranked
    .toSorted((a, b) => a.rank - b.rank || a.index - b.index)
    .map(({ skill }) => skill);
}
