import { describe, expect, it } from "vitest";

import { createTranslator } from "#/i18n";
import {
  describeToolCall,
  findRunningToolLabel,
  toolInputRecord,
} from "#/utils/tool-labels";

const t = createTranslator("es");

describe("describeToolCall", () => {
  it("derives a search label from the query, per phase", () => {
    const base = {
      toolName: "web_search",
      input: { query: "natalicio de Benito Juárez" },
      t,
    };
    expect(describeToolCall({ ...base, phase: "running" })).toContain(
      "Buscando",
    );
    expect(describeToolCall({ ...base, phase: "running" })).toContain(
      "natalicio de Benito Juárez",
    );
    expect(describeToolCall({ ...base, phase: "done" })).toContain("Buscó");
    expect(describeToolCall({ ...base, phase: "failed" })).toContain(
      "Falló: buscó",
    );
  });

  it("prefers the model's label over the derived one", () => {
    const label = describeToolCall({
      toolName: "read_file",
      input: {
        path: "personajes/ana.md",
        label: "Revisando el capítulo de Ana",
      },
      phase: "running",
      t,
    });
    expect(label).toBe("Revisando el capítulo de Ana");
  });

  it("never exposes the remember content or label", () => {
    const secret = "Su equipo favorito es el América";
    const label = describeToolCall({
      toolName: "remember",
      input: { content: secret, label: secret },
      phase: "running",
      t,
    });
    expect(label).not.toContain(secret);
    expect(label).toContain("recuerdo");
  });

  it("labels artifacts and files from their title/path", () => {
    expect(
      describeToolCall({
        toolName: "update_artifact",
        input: { title: "Resumen" },
        phase: "running",
        t,
      }),
    ).toContain("Creando el documento «Resumen»");
    expect(
      describeToolCall({
        toolName: "update_artifact",
        input: { title: "Resumen" },
        phase: "done",
        t,
      }),
    ).toContain("Editó el documento «Resumen»");
    // Before the title fragment lands (arguments still streaming) the
    // running label falls back to the generic creating wording.
    expect(
      describeToolCall({
        toolName: "update_artifact",
        input: {},
        phase: "running",
        t,
      }),
    ).toBe("Creando un documento…");
    // The model's own motive wins as soon as its label fragment lands.
    expect(
      describeToolCall({
        toolName: "update_artifact",
        input: {
          label: "Creando una presentación sobre la revolución mexicana",
          title: "Revolución Mexicana",
        },
        phase: "running",
        t,
      }),
    ).toBe("Creando una presentación sobre la revolución mexicana");
    expect(
      describeToolCall({
        toolName: "edit_file",
        input: { path: "outline.md" },
        phase: "done",
        t,
      }),
    ).toContain("Editó outline.md");
  });

  it("labels fetch_url by hostname", () => {
    expect(
      describeToolCall({
        toolName: "fetch_url",
        input: { url: "https://es.wikipedia.org/wiki/Benito_Juárez" },
        phase: "running",
        t,
      }),
    ).toContain("es.wikipedia.org");
  });

  it("accepts JSON-string inputs and truncates long values", () => {
    const label = describeToolCall({
      toolName: "grep",
      input: JSON.stringify({ pattern: "x".repeat(200) }),
      phase: "running",
      t,
    });
    expect(label).toContain("Buscando");
    expect(label.length).toBeLessThan(160);
  });

  it("falls back to the raw tool name for unknown (MCP) tools", () => {
    expect(
      describeToolCall({ toolName: "mcp_notes_search", phase: "done", t }),
    ).toBe("mcp_notes_search");
    expect(
      describeToolCall({ toolName: "mcp_notes_search", phase: "running", t }),
    ).toContain("mcp_notes_search");
  });
});

describe("toolInputRecord", () => {
  it("keeps objects, parses JSON strings, tolerates junk", () => {
    expect(toolInputRecord({ a: 1 })).toEqual({ a: 1 });
    expect(toolInputRecord('{"a":1}')).toEqual({ a: 1 });
    expect(toolInputRecord("not json")).toEqual({});
    expect(toolInputRecord(undefined)).toEqual({});
  });
});

describe("findRunningToolLabel", () => {
  it("returns the running tool's label", () => {
    const label = findRunningToolLabel(
      [
        { type: "reasoning", text: "pensando" },
        {
          type: "tool-web_search",
          toolCallId: "c1",
          state: "input-available",
          input: { query: "clima en CDMX" },
        },
      ],
      t,
    );
    expect(label).toContain("clima en CDMX");
  });

  it("returns null when the last tool already finished", () => {
    expect(
      findRunningToolLabel(
        [
          {
            type: "dynamic-tool",
            toolName: "web_search",
            state: "output-available",
            input: { query: "clima" },
          },
        ],
        t,
      ),
    ).toBeNull();
  });
});
