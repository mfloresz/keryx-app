import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it } from "vitest";

import { ContextUsageBadge } from "#/components/layout/context-usage-badge";
import type { ChatUsage } from "#/domain/chat/types";
import { I18nProvider, STORAGE_KEY } from "#/i18n";

function renderBadge(usage?: ChatUsage) {
  return render(
    <I18nProvider>
      <ContextUsageBadge usage={usage} />
    </I18nProvider>,
  );
}

describe("ContextUsageBadge", () => {
  beforeEach(() => {
    localStorage.clear();
    localStorage.setItem(STORAGE_KEY, "es");
  });

  it("shows the percent of the context window the last turn used", () => {
    renderBadge({
      inputTokens: 1234,
      outputTokens: 56,
      reasoningTokens: 7,
      cacheReadTokens: 8,
      cacheWriteTokens: 9,
      lastInputTokens: 1000,
      lastOutputTokens: 290,
      lastReasoningTokens: 7,
      lastCacheReadTokens: 10,
      lastCacheWriteTokens: 7,
      contextLimitTokens: 12_900,
    });

    // Occupancy is the last step: (1000 + 290) / 12900 = 10%.
    expect(screen.getByRole("button", { name: "10% Contexto" })).toBeVisible();
  });

  it("measures occupancy from the last step, not the summed turn", () => {
    renderBadge({
      // A tool-heavy turn whose steps re-sent the growing history:
      inputTokens: 90_000,
      outputTokens: 10_000,
      // …but whose final prompt + answer only occupy 20k of the window.
      lastInputTokens: 15_000,
      lastOutputTokens: 5_000,
      contextLimitTokens: 200_000,
    });

    expect(screen.getByRole("button", { name: "10% Contexto" })).toBeVisible();
  });

  it("flags the trigger when occupancy approaches the limit", () => {
    renderBadge({
      lastInputTokens: 180_000,
      lastOutputTokens: 10_000,
      contextLimitTokens: 200_000,
    });

    const trigger = screen.getByRole("button", { name: "95% Contexto" });
    expect(trigger.className).toContain("text-destructive");
  });

  it("breaks the total down in the hover card, with a progress bar", async () => {
    const user = userEvent.setup();
    renderBadge({
      inputTokens: 1234,
      outputTokens: 56,
      reasoningTokens: 7,
      cacheReadTokens: 8,
      cacheWriteTokens: 9,
      lastInputTokens: 1000,
      lastOutputTokens: 290,
      lastReasoningTokens: 7,
      lastCacheReadTokens: 10,
      lastCacheWriteTokens: 7,
      contextLimitTokens: 12_900,
    });

    await user.hover(screen.getByRole("button"));

    expect(await screen.findByText("Contexto usado")).toBeInTheDocument();
    expect(screen.getByText("Entrada")).toBeInTheDocument();
    expect(screen.getByText("Salida")).toBeInTheDocument();
    expect(screen.getByText("Razonamiento")).toBeInTheDocument();
    expect(screen.getByText("Cache")).toBeInTheDocument();
    // Rows describe the final step, summing to the header occupancy.
    expect(
      screen.getByText(new Intl.NumberFormat("es").format(1000)),
    ).toBeInTheDocument();
    expect(screen.getByText("290")).toBeInTheDocument();
    // Cache sums the last step's read + write hits.
    expect(screen.getAllByText("17").length).toBeGreaterThan(0);
    // Header figures and the progress bar track the same 10%.
    expect(document.body.textContent).toMatch(/1,3/);
    expect(document.body.textContent).toMatch(/12,9/);
    expect(screen.getByRole("progressbar")).toHaveAttribute(
      "aria-valuenow",
      "10",
    );
  });

  it("omits reasoning and cache rows the provider did not report", async () => {
    const user = userEvent.setup();
    renderBadge({ inputTokens: 10, outputTokens: 5 });

    await user.hover(screen.getByRole("button"));

    expect(await screen.findByText("Entrada")).toBeInTheDocument();
    expect(screen.queryByText("Razonamiento")).not.toBeInTheDocument();
    expect(screen.queryByText("Cache")).not.toBeInTheDocument();
  });

  it("reports missing usage instead of a zero percent", () => {
    renderBadge(undefined);
    expect(screen.getByText("Aún no hay datos de uso")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
  });

  it("treats an all-zero usage report as no usage yet", () => {
    renderBadge({ inputTokens: 0, outputTokens: 0 });
    expect(screen.getByText("Aún no hay datos de uso")).toBeInTheDocument();
  });
});
