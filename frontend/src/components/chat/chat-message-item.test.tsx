import { act, fireEvent, render } from "@testing-library/react";
/**
 * Render tests for the assistant message.
 *
 * These pin the two regressions that were found during the migration audit:
 * a live tool call showed up as an unnamed "tool", and a finished reasoning
 * block stayed expanded forever.
 */
import { describe, expect, it, vi } from "vitest";

import { ChatMessageItem } from "#/components/chat/chat-message-item";
import { I18nProvider } from "#/i18n";
import { ArtifactProvider, useArtifactStore } from "#/stores/artifact";

function renderMessage(
  parts: unknown[],
  options: { isStreaming?: boolean; role?: string } = {},
) {
  return render(
    <I18nProvider>
      <ChatMessageItem
        message={
          { id: "m1", role: options.role ?? "assistant", parts } as never
        }
        isStreaming={options.isStreaming ?? false}
      />
    </I18nProvider>,
  );
}

function numberedLines(count: number): string {
  return Array.from({ length: count }, (_, i) => `Line ${i + 1}`).join("\n");
}

describe("ChatMessageItem", () => {
  it("describes a live (static) tool part from its input", () => {
    // The SDK represents live tool calls as "tool-<name>" parts. The step
    // line derives its wording from the input ("Read a.md"), not the raw
    // tool name.
    const { container } = renderMessage([
      {
        type: "tool-read_file",
        toolCallId: "c1",
        state: "output-available",
        input: { path: "a.md" },
        output: "contenido",
      },
    ]);

    expect(container.textContent).toContain("Read a.md");
    expect(container.textContent).not.toContain("toolrunning");
  });

  it("describes a persisted (dynamic) tool part from its input", () => {
    const { container } = renderMessage([
      {
        type: "dynamic-tool",
        toolCallId: "c2",
        toolName: "read_file",
        state: "output-available",
        input: { path: "a.md" },
        output: "contenido",
      },
    ]);

    expect(container.textContent).toContain("Read a.md");
  });

  it("shows the pinned skill badges on the user bubble", () => {
    const { container } = renderMessage(
      [
        {
          type: "data-skill",
          data: { skills: ["estudio-biblia", "feynman"] },
        },
        // Bare-array payload and duplicates are tolerated and deduped.
        { type: "data-skill", data: ["feynman", "socratic"] },
        { type: "text", text: "Explica sobre Juan 3:16" },
      ],
      { role: "user" },
    );

    const badges = container.querySelector("[data-slot=user-message-skills]");
    expect(badges).not.toBeNull();
    expect(badges?.textContent).toContain("estudio-biblia");
    expect(badges?.textContent).toContain("feynman");
    expect(badges?.textContent).toContain("socratic");
    // The duplicate feynman mention does not render a second badge.
    expect(badges?.querySelectorAll("span>span")).toHaveLength(3);
    expect(container.textContent).toContain("Explica sobre Juan 3:16");
  });

  it("keeps the reasoning collapsed once the model stops thinking", async () => {
    const { container, rerender } = render(
      <I18nProvider>
        <ChatMessageItem
          message={
            {
              id: "m1",
              role: "assistant",
              parts: [
                { type: "reasoning", text: "Pensando...", state: "streaming" },
              ],
            } as never
          }
          isStreaming={true}
        />
      </I18nProvider>,
    );

    // While streaming the reasoning is visible.
    expect(container.textContent).toContain("Pensando...");

    rerender(
      <I18nProvider>
        <ChatMessageItem
          message={
            {
              id: "m1",
              role: "assistant",
              parts: [
                { type: "reasoning", text: "Pensando...", state: "done" },
                { type: "text", text: "Respuesta", state: "done" },
              ],
            } as never
          }
          isStreaming={false}
        />
      </I18nProvider>,
    );

    // The summary switches to the finished wording and the chain folds.
    expect(container.textContent).toContain("Completed 1 step");
  });

  it("renders each reasoning block as its own step inside one chain", async () => {
    const { container } = renderMessage([
      { type: "reasoning", text: "primera reflexion", state: "done" },
      { type: "reasoning", text: "segunda reflexion", state: "done" },
      { type: "text", text: "Respuesta", state: "done" },
    ]);

    // A single chain-of-thought collapsible, not one row per block.
    const chain = container.querySelector("[data-slot=chain-of-thought]");
    expect(chain).not.toBeNull();
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    expect(trigger.textContent).toContain("Completed 2 steps");

    // Expanding reveals both blocks, in order, as separate steps.
    fireEvent.click(trigger);
    const expanded = chain?.querySelector(
      "[data-slot=trace-collapsible-content]",
    );
    const text = expanded?.textContent ?? "";
    expect(text.indexOf("primera reflexion")).toBeLessThan(
      text.indexOf("segunda reflexion"),
    );
  });

  it("keeps thinking and tool calls interleaved in production order", () => {
    const { container } = renderMessage([
      { type: "reasoning", text: "primera reflexion", state: "done" },
      {
        type: "tool-web_search",
        toolCallId: "c1",
        state: "output-available",
        input: { query: "natalicio de Benito Juárez" },
        output: "resultados",
      },
      { type: "reasoning", text: "segunda reflexion", state: "done" },
      {
        type: "tool-fetch_url",
        toolCallId: "c2",
        state: "output-available",
        input: { url: "https://es.wikipedia.org/wiki/Benito_Juárez" },
        output: "contenido",
      },
      { type: "text", text: "Respuesta final", state: "done" },
    ]);

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    // Collapsed by default once finished, with the step count as summary.
    expect(trigger.textContent).toContain("Completed 4 steps");
    expect(trigger.getAttribute("aria-expanded")).not.toBe("true");

    fireEvent.click(trigger);
    const expanded = chain?.querySelector(
      "[data-slot=trace-collapsible-content]",
    );
    const text = expanded?.textContent ?? "";
    const order = [
      text.indexOf("primera reflexion"),
      text.indexOf("natalicio de Benito Juárez"),
      text.indexOf("segunda reflexion"),
      text.indexOf("es.wikipedia.org"),
    ];
    expect(order.every((i) => i >= 0)).toBe(true);
    expect([...order].sort((a, b) => a - b)).toEqual(order);
  });

  it("names the running action in the summary while streaming", () => {
    const { container } = renderMessage(
      [
        { type: "reasoning", text: "pensando", state: "done" },
        {
          type: "tool-web_search",
          toolCallId: "c1",
          state: "input-available",
          input: { query: "natalicio de Benito Juárez" },
        },
      ],
      { isStreaming: true },
    );

    const trigger = container.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    );
    expect(trigger?.textContent).toContain("natalicio de Benito Juárez");
    expect(trigger?.textContent).toContain("Searching");
  });

  it("names the artifact being created while its arguments stream", () => {
    // input-streaming: the model is still generating the document, so the
    // collapsed summary already names it from the partial title — and the
    // partial content is never dumped raw into the step.
    const { container } = renderMessage(
      [
        { type: "text", text: "Voy a construirla.", state: "done" },
        {
          type: "tool-update_artifact",
          toolCallId: "c1",
          state: "input-streaming",
          input: {
            title: "Revolución Mexicana",
            content: "<html>partial content</html>",
          },
        },
      ],
      { isStreaming: true },
    );

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    expect(trigger.textContent).toContain("Creating the document");
    expect(trigger.textContent).toContain("Revolución Mexicana");
    // While the agent is still working the chain is open (shadcn
    // `open ?? running`), and the narration before the call is an
    // intermediate step inside it — not answer text below it.
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(chain?.textContent).toContain("Voy a construirla.");
    expect(chain?.textContent).toContain("Creating the document");
    expect(chain?.textContent).not.toContain("partial content");
  });

  it("shows the MCP server icon, human title, and elapsed while running", () => {
    // Live shape: the transport stamps title/toolMetadata at
    // tool-input-start, so the step already carries the brand from the
    // first streaming instant — before any result exists.
    const { container } = renderMessage(
      [
        {
          type: "tool-mcp_erank_get_bulk_keyword_stats",
          toolCallId: "c1",
          state: "input-streaming",
          title: "Get Bulk Keyword Stats",
          toolMetadata: {
            mcpServerId: "srv_erank",
            mcpServerName: "erank",
            mcpIconUrl: "/api/mcp-servers/srv_erank/icon",
          },
        },
      ],
      { isStreaming: true },
    );

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    );
    expect(trigger?.textContent).toContain("Get Bulk Keyword Stats");
    expect(trigger?.textContent).not.toContain("mcp_erank");
    // The elapsed counter lives on the step line inside the open chain.
    expect(chain?.textContent).toContain("0s");
    const img = container.querySelector("img");
    expect(img?.getAttribute("src")).toBe("/api/mcp-servers/srv_erank/icon");
  });

  it("shows the MCP icon and title on a persisted (dynamic) tool part", () => {
    // Reload shape: the backend persists the MCP meta on the dynamic-tool
    // part, so finished steps keep their brand and readable name.
    const { container } = renderMessage([
      {
        type: "dynamic-tool",
        toolCallId: "c1",
        toolName: "mcp_erank_get_bulk_keyword_stats",
        state: "output-available",
        input: { keywords: ["hola"] },
        output: "ok",
        mcpServerId: "srv_erank",
        mcpServerName: "erank",
        mcpIconUrl: "/api/mcp-servers/srv_erank/icon",
        title: "Get Bulk Keyword Stats",
      },
    ]);

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    expect(chain?.textContent).toContain("Get Bulk Keyword Stats");
    expect(chain?.textContent).not.toContain("mcp_erank_get_bulk");
    const img = container.querySelector("img");
    expect(img?.getAttribute("src")).toBe("/api/mcp-servers/srv_erank/icon");
  });

  it("stays in the working state during pauses between steps", () => {
    // Every step is done and the final answer has not started, but the
    // stream is still live (the model is about to speak again): the
    // summary must not flash the finished checkmark/step count. The
    // chain stays open while working — it folds when the answer starts.
    const { container } = renderMessage(
      [
        { type: "reasoning", text: "pensando", state: "done" },
        {
          type: "tool-web_search",
          toolCallId: "c1",
          state: "output-available",
          input: { query: "clima" },
          output: "resultados",
        },
      ],
      { isStreaming: true },
    );

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    expect(trigger.textContent).toContain("Working…");
    expect(trigger.textContent).not.toContain("Completed");
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    const line = trigger.querySelector("[data-slot=trace-line]");
    expect(line?.getAttribute("data-status")).toBe("running");
  });

  it("folds pre-tool narration into the chain and shows only trailing text as the answer", () => {
    // The screenshot bug: pre-tool narration and the final answer were
    // rendered as one glued text ("…animados.La página está lista.").
    const { container } = renderMessage([
      { type: "text", text: "Voy a crear la página.", state: "done" },
      {
        type: "tool-update_artifact",
        toolCallId: "c1",
        state: "output-available",
        input: { title: "Demo" },
        output: "saved",
      },
      { type: "text", text: "La página está lista.", state: "done" },
    ]);

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    // Finished messages stay folded with the step count as summary.
    expect(trigger.getAttribute("aria-expanded")).not.toBe("true");

    // The narration lives inside the chain; the answer lives outside it.
    const intermediate = chain?.querySelector(
      "[data-slot=chain-intermediate-text]",
    );
    expect(intermediate?.textContent).toContain("Voy a crear la página.");
    expect(chain?.textContent).not.toContain("La página está lista.");
    expect(container.textContent).not.toContain("página.La página");
    expect(
      container.textContent?.indexOf("La página está lista."),
    ).toBeGreaterThan(
      container.textContent?.indexOf("Voy a crear la página.") ?? -1,
    );
  });

  it("keeps the chain open between tools and respects a manual close", () => {
    const { container } = renderMessage(
      [
        {
          type: "tool-web_search",
          toolCallId: "c1",
          state: "output-available",
          input: { query: "clima" },
          output: "resultados",
        },
        { type: "text", text: "Ahora consulto la fuente.", state: "done" },
        {
          type: "tool-fetch_url",
          toolCallId: "c2",
          state: "output-available",
          input: { url: "https://example.com/a" },
          output: "contenido",
        },
      ],
      { isStreaming: true },
    );

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const trigger = chain?.querySelector(
      "[data-slot=trace-collapsible-trigger]",
    ) as HTMLButtonElement;
    // Still working (no trailing answer): open, narration inside.
    expect(trigger.getAttribute("aria-expanded")).toBe("true");
    expect(
      chain?.querySelector("[data-slot=chain-intermediate-text]")?.textContent,
    ).toContain("Ahora consulto la fuente.");

    // The user's own toggle wins over the automatic state.
    fireEvent.click(trigger);
    expect(trigger.getAttribute("aria-expanded")).toBe("false");
  });

  it("delays the provisional final answer while streaming, then folds the chain", () => {
    vi.useFakeTimers();
    try {
      const { container } = renderMessage(
        [
          {
            type: "tool-web_search",
            toolCallId: "c1",
            state: "output-available",
            input: { query: "clima" },
            output: "resultados",
          },
          { type: "text", text: "Respuesta final.", state: "done" },
        ],
        { isStreaming: true },
      );

      const chain = container.querySelector("[data-slot=chain-of-thought]");
      const trigger = chain?.querySelector(
        "[data-slot=trace-collapsible-trigger]",
      ) as HTMLButtonElement;
      // Not yet known to be final: held back, chain still open.
      expect(trigger.getAttribute("aria-expanded")).toBe("true");
      expect(container.textContent).not.toContain("Respuesta final.");

      act(() => {
        vi.advanceTimersByTime(600);
      });
      expect(container.textContent).toContain("Respuesta final.");
      expect(trigger.getAttribute("aria-expanded")).toBe("false");

      // A manual reopen sticks.
      fireEvent.click(trigger);
      expect(trigger.getAttribute("aria-expanded")).toBe("true");
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not fold the chain while the trailing segment is still streaming", () => {
    // Regression: the 600 ms reveal timer alone folded the chain
    // mid-sentence during pauses (while the model was about to announce
    // the next tool call), and the tool's arrival reopened it. An
    // actively streaming segment must keep the chain open regardless.
    vi.useFakeTimers();
    try {
      const message = (state: string) =>
        ({
          id: "m1",
          role: "assistant",
          parts: [
            {
              type: "tool-web_search",
              toolCallId: "c1",
              state: "output-available",
              input: { query: "clima" },
              output: "resultados",
            },
            { type: "text", text: "Respuesta en curso.", state },
          ],
        }) as never;
      const { container, rerender } = render(
        <I18nProvider>
          <ChatMessageItem message={message("streaming")} isStreaming />
        </I18nProvider>,
      );
      const trigger = container.querySelector(
        "[data-slot=trace-collapsible-trigger]",
      ) as HTMLButtonElement;

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      // Revealed (visible below the chain) but not folded.
      expect(container.textContent).toContain("Respuesta en curso.");
      expect(trigger.getAttribute("aria-expanded")).toBe("true");

      // Once the segment closes and is still trailing, the fold applies.
      rerender(
        <I18nProvider>
          <ChatMessageItem message={message("done")} isStreaming />
        </I18nProvider>,
      );
      expect(trigger.getAttribute("aria-expanded")).toBe("false");
    } finally {
      vi.useRealTimers();
    }
  });

  it("reclassifies a streaming segment as intermediate without folding first", () => {
    vi.useFakeTimers();
    try {
      const before = {
        id: "m1",
        role: "assistant",
        parts: [
          {
            type: "tool-web_search",
            toolCallId: "c1",
            state: "output-available",
            input: { query: "clima" },
            output: "resultados",
          },
          {
            type: "text",
            text: "Ahora consulto la fuente.",
            state: "streaming",
          },
        ],
      } as never;
      const after = {
        id: "m1",
        role: "assistant",
        parts: [
          {
            type: "tool-web_search",
            toolCallId: "c1",
            state: "output-available",
            input: { query: "clima" },
            output: "resultados",
          },
          { type: "text", text: "Ahora consulto la fuente.", state: "done" },
          {
            type: "tool-fetch_url",
            toolCallId: "c2",
            state: "input-streaming",
            input: { url: "https://example.com/a" },
          },
        ],
      } as never;
      const { container, rerender } = render(
        <I18nProvider>
          <ChatMessageItem message={before} isStreaming />
        </I18nProvider>,
      );
      const trigger = container.querySelector(
        "[data-slot=trace-collapsible-trigger]",
      ) as HTMLButtonElement;

      act(() => {
        vi.advanceTimersByTime(1000);
      });
      expect(trigger.getAttribute("aria-expanded")).toBe("true");

      // The fetch arrives: the segment moves inside the chain and the
      // chain has stayed open the whole time (no collapse/reopen cycle).
      rerender(
        <I18nProvider>
          <ChatMessageItem message={after} isStreaming />
        </I18nProvider>,
      );
      expect(trigger.getAttribute("aria-expanded")).toBe("true");
      expect(
        container.querySelector("[data-slot=chain-intermediate-text]")
          ?.textContent,
      ).toContain("Ahora consulto la fuente.");
    } finally {
      vi.useRealTimers();
    }
  });

  it("marks a tool left pending when the stream ends as error, not running", () => {
    const { container } = renderMessage([
      {
        type: "tool-read_file",
        toolCallId: "c1",
        state: "input-streaming",
        input: { path: "a.md" },
      },
    ]);

    expect(
      container.querySelector("[data-slot=trace-line][data-status=error]"),
    ).not.toBeNull();
    expect(
      container.querySelector("[data-slot=trace-line][data-status=running]"),
    ).toBeNull();
  });

  it("copies only the final answer, not the intermediate narration", () => {
    const writeText = vi
      .fn<(text: string) => Promise<void>>()
      .mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", {
      value: { writeText },
      configurable: true,
    });
    try {
      const { getByRole } = renderMessage([
        { type: "text", text: "Voy a crear la página.", state: "done" },
        {
          type: "tool-update_artifact",
          toolCallId: "c1",
          state: "output-available",
          input: { title: "Demo" },
          output: "saved",
        },
        { type: "text", text: "La página está lista.", state: "done" },
      ]);

      fireEvent.click(getByRole("button", { name: /copy/i }));
      expect(writeText).toHaveBeenCalledWith("La página está lista.");
    } finally {
      Object.defineProperty(navigator, "clipboard", {
        value: undefined,
        configurable: true,
      });
    }
  });

  it("hides message actions while the answer is still streaming", () => {
    const parts = [
      {
        type: "tool-web_search",
        toolCallId: "c1",
        state: "output-available",
        input: { query: "clima" },
        output: "resultados",
      },
      { type: "text", text: "Respuesta.", state: "done" },
    ] as never[];
    const { container, rerender, queryByRole } = render(
      <I18nProvider>
        <ChatMessageItem
          message={{ id: "m1", role: "assistant", parts } as never}
          isStreaming
        />
      </I18nProvider>,
    );
    expect(queryByRole("button", { name: /copy/i })).toBeNull();

    rerender(
      <I18nProvider>
        <ChatMessageItem
          message={{ id: "m1", role: "assistant", parts } as never}
          isStreaming={false}
        />
      </I18nProvider>,
    );
    expect(container.querySelectorAll("button").length).toBeGreaterThan(0);
    expect(queryByRole("button", { name: /copy/i })).not.toBeNull();
  });

  it("renders no chain for a plain text answer", () => {
    const { container } = renderMessage([
      { type: "text", text: "Solo texto.", state: "done" },
    ]);

    expect(container.querySelector("[data-slot=chain-of-thought]")).toBeNull();
    expect(container.textContent).toContain("Solo texto.");
  });

  it("collapses each reasoning step inside the expanded chain", () => {
    const { container } = renderMessage([
      { type: "reasoning", text: "reflexion larga", state: "done" },
      { type: "text", text: "Respuesta", state: "done" },
    ]);

    const chain = container.querySelector("[data-slot=chain-of-thought]");
    const triggers = chain?.querySelectorAll(
      "[data-slot=trace-collapsible-trigger]",
    );
    // Header first, then the reasoning step's own trigger.
    const header = triggers?.[0] as HTMLButtonElement;
    const reasoningTrigger = triggers?.[1] as HTMLButtonElement;
    expect(header).toBeDefined();
    expect(reasoningTrigger).toBeDefined();

    fireEvent.click(header);
    expect(reasoningTrigger.getAttribute("aria-expanded")).toBe("false");

    fireEvent.click(reasoningTrigger);
    expect(reasoningTrigger.getAttribute("aria-expanded")).toBe("true");
  });

  it("badges the sources a search step produced, inside the step", () => {
    const { container } = renderMessage([
      {
        type: "dynamic-tool",
        toolCallId: "c1",
        toolName: "web_search",
        state: "output-available",
        input: { query: "clima" },
        output: "resultados",
      },
      {
        type: "source-url",
        sourceId: "src_1",
        url: "https://example.com/clima",
        title: "Clima hoy",
      },
      { type: "text", text: "Respuesta", state: "done" },
    ]);

    const badges = container.querySelector("[data-slot=tool-sources]");
    expect(badges?.textContent).toContain("example.com");
    // Not duplicated in the standalone sources list below the answer.
    expect(container.textContent?.match(/example\.com/g)).toHaveLength(1);
  });

  it("prefers the model-provided label for a step", () => {
    const { container } = renderMessage([
      {
        type: "dynamic-tool",
        toolCallId: "c1",
        toolName: "read_file",
        state: "output-available",
        input: {
          path: "personajes/ana.md",
          label: "Revisando el capítulo de Ana",
        },
        output: "contenido",
      },
      { type: "text", text: "Respuesta", state: "done" },
    ]);

    expect(container.textContent).toContain("Revisando el capítulo de Ana");
  });

  it("shows the approval prompt for a tool awaiting consent", () => {
    const { container } = renderMessage([
      {
        type: "tool-write_file",
        toolCallId: "c3",
        state: "approval-requested",
        input: { path: "a.md" },
        approval: {
          id: "appr_1",
          requestReason: "The agent wants to write a.md in the workspace.",
        },
      },
    ]);

    expect(container.textContent).toContain("write_file");
    expect(container.textContent).toContain("a.md");
  });

  it("renders an attachment with its filename and media type", () => {
    const { container } = renderMessage([
      {
        type: "file",
        url: "https://example.com/doc.pdf",
        filename: "doc.pdf",
        mediaType: "application/pdf",
      },
    ]);

    expect(container.textContent).toContain("doc.pdf");
    expect(container.textContent).toContain("application/pdf");
  });

  it("renders an image attachment with a preview", () => {
    const { container } = renderMessage([
      {
        type: "file",
        url: "https://example.com/pic.png",
        filename: "pic.png",
        mediaType: "image/png",
      },
    ]);

    const img = container.querySelector("img");
    expect(img).not.toBeNull();
    expect(img?.getAttribute("src")).toBe("https://example.com/pic.png");
  });

  it("renders a card for an artifact published with update_artifact", () => {
    const { container } = render(
      <I18nProvider>
        <ArtifactProvider>
          <ChatMessageItem
            message={
              {
                id: "m1",
                role: "assistant",
                parts: [
                  {
                    type: "data-artifact",
                    id: "artpart-art_1-v2",
                    data: {
                      artifactId: "art_1",
                      title: "Demo page",
                      artifactType: "html",
                      version: 2,
                    },
                  },
                ],
              } as never
            }
          />
        </ArtifactProvider>
      </I18nProvider>,
    );

    const card = container.querySelector("[data-slot=artifact-card]");
    expect(card).not.toBeNull();
    expect(card?.textContent).toContain("Demo page");
    expect(card?.textContent).toContain("v2");
  });

  it("renders a single card when the same artifact is announced twice in one message", () => {
    // A run that publishes an artifact and immediately fixes it calls
    // update_artifact twice, so the message carries v1 and v2 parts for the
    // same artifact. Only the newest version gets a card/button; the older
    // versions remain available from the panel's version selector.
    const { container } = render(
      <I18nProvider>
        <ArtifactProvider>
          <ChatMessageItem
            message={
              {
                id: "m1",
                role: "assistant",
                parts: [
                  {
                    type: "data-artifact",
                    id: "artpart-art_1-v1",
                    data: {
                      artifactId: "art_1",
                      title: "Demo page",
                      artifactType: "html",
                      version: 1,
                    },
                  },
                  {
                    type: "data-artifact",
                    id: "artpart-art_1-v2",
                    data: {
                      artifactId: "art_1",
                      title: "Demo page",
                      artifactType: "html",
                      version: 2,
                    },
                  },
                  {
                    type: "data-artifact",
                    id: "artpart-art_2-v1",
                    data: {
                      artifactId: "art_2",
                      title: "Second page",
                      artifactType: "html",
                      version: 1,
                    },
                  },
                ],
              } as never
            }
          />
        </ArtifactProvider>
      </I18nProvider>,
    );

    const cards = container.querySelectorAll("[data-slot=artifact-card]");
    expect(cards).toHaveLength(2);
    expect(cards[0]?.textContent).toContain("Demo page");
    expect(cards[0]?.textContent).toContain("v2");
    expect(cards[1]?.textContent).toContain("Second page");
  });

  it("opens the artifact panel from the message card", () => {
    function StoreProbe() {
      const { isOpen, activeKey } = useArtifactStore();
      return <span data-testid="probe">{isOpen ? activeKey : "closed"}</span>;
    }

    const { getByRole, getByTestId } = render(
      <I18nProvider>
        <ArtifactProvider>
          <ChatMessageItem
            message={
              {
                id: "m1",
                role: "assistant",
                parts: [
                  {
                    type: "data-artifact",
                    id: "artpart-art_1-v1",
                    data: {
                      artifactId: "art_1",
                      title: "Demo page",
                      artifactType: "markdown",
                      version: 1,
                    },
                  },
                ],
              } as never
            }
          />
          <StoreProbe />
        </ArtifactProvider>
      </I18nProvider>,
    );

    expect(getByTestId("probe").textContent).toBe("closed");

    // The card registers the artifact and opens the panel even before the
    // transcript sync effect has run.
    fireEvent.click(getByRole("button", { name: /preview/i }));

    expect(getByTestId("probe").textContent).toBe("art_1");
  });

  it("renders a persisted failure with a retry action", () => {
    let retried = 0;
    const { container, getByRole } = render(
      <I18nProvider>
        <ChatMessageItem
          message={
            {
              id: "m1",
              role: "assistant",
              parts: [
                {
                  type: "data-error",
                  id: "err_1",
                  data: {
                    code: "unavailable",
                    message: "The model is unavailable right now.",
                  },
                },
              ],
            } as never
          }
          onRegenerate={() => {
            retried += 1;
          }}
        />
      </I18nProvider>,
    );

    const card = container.querySelector("[data-slot=chat-error]");
    expect(card).not.toBeNull();
    expect(card?.getAttribute("role")).toBe("alert");
    expect(card?.textContent).toContain("unavailable");

    fireEvent.click(getByRole("button", { name: /retry/i }));
    expect(retried).toBe(1);
  });

  it("keeps partial text above the failure card", () => {
    const { container } = renderMessage([
      { type: "text", text: "Partial answer" },
      {
        type: "data-error",
        id: "err_2",
        data: { code: "truncated", message: "ended early" },
      },
    ]);

    expect(container.textContent).toContain("Partial answer");
    expect(container.textContent).toContain("ended unexpectedly");
  });

  it("collapses a user message over 20 lines behind a show-more toggle", () => {
    const { container, getByRole } = renderMessage(
      [{ type: "text", text: numberedLines(25) }],
      { role: "user" },
    );

    const bubbleText = container.querySelector("[data-slot=user-message-text]");
    expect(bubbleText?.textContent).toContain("Line 20");
    expect(bubbleText?.textContent).not.toContain("Line 21");

    const toggle = getByRole("button", { name: /show more/i });
    expect(toggle.getAttribute("aria-expanded")).toBe("false");

    fireEvent.click(toggle);
    expect(bubbleText?.textContent).toContain("Line 25");
    const collapseToggle = getByRole("button", { name: /show less/i });
    expect(collapseToggle.getAttribute("aria-expanded")).toBe("true");

    fireEvent.click(collapseToggle);
    expect(bubbleText?.textContent).not.toContain("Line 21");
    expect(
      getByRole("button", { name: /show more/i }).getAttribute("aria-expanded"),
    ).toBe("false");
  });

  it("shows a user message of exactly 20 lines in full, with no toggle", () => {
    const text = numberedLines(20);
    const { container, queryByRole } = renderMessage([{ type: "text", text }], {
      role: "user",
    });

    const bubbleText = container.querySelector("[data-slot=user-message-text]");
    expect(bubbleText?.textContent).toBe(text);
    expect(queryByRole("button", { name: /show more/i })).toBeNull();
  });

  it("does not truncate a long assistant message", () => {
    const { container, queryByRole } = renderMessage([
      { type: "text", text: numberedLines(25) },
    ]);

    expect(container.textContent).toContain("Line 25");
    expect(queryByRole("button", { name: /show more/i })).toBeNull();
  });
});
