import { cn } from "cn";

import { Button } from "#/components/ui/button";
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from "#/components/ui/hover-card";
import { Progress } from "#/components/ui/progress";
import type { ChatUsage } from "#/domain/chat/types";
import { useI18n } from "#/i18n";

/**
 * Backend default when a run's model lists no context limit
 * (DefaultContextBudgetChars ≈ 100k tokens). Usage recorded before the
 * limit was persisted falls back to it.
 */
const FALLBACK_CONTEXT_LIMIT_TOKENS = 100_000;

function tokenCount(value: number | undefined): number {
  return typeof value === "number" && Number.isFinite(value)
    ? Math.max(0, value)
    : 0;
}

function formatCompact(value: number, locale: string): string {
  return new Intl.NumberFormat(locale, {
    notation: "compact",
    maximumFractionDigits: 1,
  }).format(value);
}

function formatExact(value: number, locale: string): string {
  return new Intl.NumberFormat(locale).format(value);
}

/**
 * Title-bar context indicator, following the shadcn Context pattern:
 * a trigger showing the percent of the model's context window the
 * conversation currently occupies, opening a hover card with the
 * used/limit figures, a progress bar, and the input/output/reasoning/
 * cache split.
 *
 * Occupancy is the final model step of the last turn — its prompt is
 * what filled the window and its completion is the newest part of the
 * conversation — not the turn's summed steps (that counts the same
 * growing history once per step and saturates on tool-heavy turns).
 * Records persisted before the last step was tracked fall back to the
 * summed totals. Near the limit the trigger turns destructive so the
 * approaching threshold is visible at a glance. Before the first run
 * — or when the provider reports no usage — it says so instead of
 * showing a misleading zero.
 */
export function ContextUsageBadge({ usage }: { usage?: ChatUsage }) {
  const { t, locale } = useI18n();

  const lastInput = tokenCount(usage?.lastInputTokens);
  const lastOutput = tokenCount(usage?.lastOutputTokens);
  const hasLastStep = lastInput + lastOutput > 0;

  const input = hasLastStep ? lastInput : tokenCount(usage?.inputTokens);
  const output = hasLastStep ? lastOutput : tokenCount(usage?.outputTokens);
  const used = input + output;

  if (used <= 0) {
    return (
      <span className="hidden shrink-0 items-center rounded-full border px-2.5 py-1 text-xs text-muted-foreground sm:inline-flex">
        {t("chat.contextNoUsage")}
      </span>
    );
  }

  const limit =
    tokenCount(usage?.contextLimitTokens) || FALLBACK_CONTEXT_LIMIT_TOKENS;
  const percent = Math.min(100, Math.round((used / limit) * 100));
  const nearLimit = percent >= 90;

  const reasoning = tokenCount(
    hasLastStep ? usage?.lastReasoningTokens : usage?.reasoningTokens,
  );
  const cacheRead = tokenCount(
    hasLastStep ? usage?.lastCacheReadTokens : usage?.cacheReadTokens,
  );
  const cacheWrite = tokenCount(
    hasLastStep ? usage?.lastCacheWriteTokens : usage?.cacheWriteTokens,
  );
  const cache = cacheRead + cacheWrite;

  const rows = [
    { label: t("chat.contextInput"), value: input },
    { label: t("chat.contextOutput"), value: output },
    ...(reasoning > 0
      ? [{ label: t("chat.contextReasoning"), value: reasoning }]
      : []),
    ...(cache > 0 ? [{ label: t("chat.contextCache"), value: cache }] : []),
  ];

  return (
    <HoverCard>
      <HoverCardTrigger
        delay={10}
        closeDelay={100}
        render={
          <Button
            variant="outline"
            size="sm"
            className={cn(
              "rounded-full tabular-nums",
              nearLimit &&
                "border-destructive/60 text-destructive hover:text-destructive",
            )}
            aria-label={`${percent}% ${t("chat.context")}`}
          />
        }
      >
        {percent}% {t("chat.context")}
      </HoverCardTrigger>
      <HoverCardContent align="end" className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-3 text-sm">
          <span className="font-medium">{t("chat.contextUsed")}</span>
          <span className="text-muted-foreground tabular-nums">
            {formatCompact(used, locale)} / {formatCompact(limit, locale)}
          </span>
        </div>
        <Progress value={percent} aria-label={t("chat.contextUsed")} />
        <div className="flex flex-col gap-1.5 text-sm">
          {rows.map((row) => (
            <div
              key={row.label}
              className="flex items-center justify-between gap-6"
            >
              <span className="text-muted-foreground">{row.label}</span>
              <span className="tabular-nums">
                {formatExact(row.value, locale)}
              </span>
            </div>
          ))}
        </div>
      </HoverCardContent>
    </HoverCard>
  );
}
