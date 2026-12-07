import { isToolUIPart, type UIMessage } from "ai";

export type Part = UIMessage["parts"][number];

type TextPart = Extract<Part, { type: "text" }>;

/**
 * An internal step is a reasoning segment or a tool call. `step-start`
 * parts are boundaries only — never steps — and a text part is a step
 * solely by position: everything up to and including the last internal
 * part belongs to the chain of thought (intermediate narration included),
 * and the non-empty text parts after it are the final answer.
 *
 * This mirrors the shadcn Chain of Thought AI SDK pattern
 * (https://ui.shadcn.com/docs/ai-elements/base/chain-of-thought): the
 * answer is defined by position, not by type, because a text segment
 * emitted before a tool call is work narration while the one emitted
 * after the last tool result is the reply.
 */
export const isInternalPart = (part: Part): boolean =>
  part.type === "reasoning" || isToolUIPart(part);

/** Index of the last internal step, or -1 when the message has none. */
export function findLastInternalIndex(parts: Part[]): number {
  let last = -1;
  parts.forEach((part, index) => {
    if (isInternalPart(part)) last = index;
  });
  return last;
}

export function partitionParts(parts: Part[]): {
  trace: Part[];
  answer: TextPart[];
} {
  const lastInternal = findLastInternalIndex(parts);
  const trace = parts
    .slice(0, lastInternal + 1)
    .filter((part) => part.type !== "step-start");
  const answer = parts
    .slice(lastInternal + 1)
    .filter(
      (part): part is TextPart =>
        part.type === "text" && part.text.trim().length > 0,
    );
  return { trace, answer };
}
