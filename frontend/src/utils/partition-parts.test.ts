import { describe, expect, it } from "vitest";

import { partitionParts } from "#/utils/partition-parts";

describe("partitionParts", () => {
  it("puts text before the last tool inside the trace and the trailing text in the answer", () => {
    const { trace, answer } = partitionParts([
      { type: "text", text: "Voy a crear la página." } as never,
      {
        type: "tool-update_artifact",
        toolCallId: "c1",
        state: "output-available",
        input: {},
        output: "saved",
      } as never,
      { type: "text", text: "La página está lista." } as never,
    ]);

    expect(trace.map((p) => p.type)).toEqual(["text", "tool-update_artifact"]);
    expect(answer).toHaveLength(1);
    expect(answer[0]?.text).toBe("La página está lista.");
  });

  it("treats reasoning as an internal step", () => {
    const { trace, answer } = partitionParts([
      { type: "reasoning", text: "pensando", state: "done" } as never,
      { type: "text", text: "Respuesta" } as never,
    ]);

    expect(trace).toHaveLength(1);
    expect(answer).toHaveLength(1);
  });

  it("returns only answer text when there are no internal steps", () => {
    const { trace, answer } = partitionParts([
      { type: "text", text: "Hola" } as never,
      { type: "text", text: "  " } as never,
    ]);

    expect(trace).toEqual([]);
    expect(answer.map((p) => p.text)).toEqual(["Hola"]);
  });

  it("discards step-start boundaries from the trace", () => {
    const { trace } = partitionParts([
      { type: "step-start" } as never,
      { type: "reasoning", text: "pensando", state: "done" } as never,
      { type: "text", text: "Respuesta" } as never,
    ]);

    expect(trace.map((p) => p.type)).toEqual(["reasoning"]);
  });
});
