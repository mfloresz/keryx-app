import { describe, expect, it } from "vitest";

import { buildChatRequestBody } from "#/utils/chat-request";

const base = {
  preset: "fast",
  webSearch: false,
  language: "es",
  username: "ana",
};

describe("buildChatRequestBody", () => {
  it("carries the shared context fields", () => {
    const body = buildChatRequestBody({
      ...base,
      now: () => new Date("2026-01-02T03:04:05Z"),
      timezone: "Europe/Madrid",
    });
    expect(body.preset).toBe("fast");
    expect(body.webSearch).toBe(false);
    expect(body.language).toBe("es");
    expect(body.username).toBe("ana");
    expect(body.datetime).toBe("2026-01-02T03:04:05.000Z");
    expect(body.timezone).toBe("Europe/Madrid");
  });

  it("omits agent/project when unset", () => {
    const body = buildChatRequestBody(base);
    expect("agentId" in body).toBe(false);
    expect("projectId" in body).toBe(false);
  });

  it("includes agentId and projectId when set", () => {
    const body = buildChatRequestBody({
      ...base,
      agentId: "agent-1",
      projectId: "project-1",
    });
    expect(body.agentId).toBe("agent-1");
    expect(body.projectId).toBe("project-1");
  });

  it("omits pinnedSkills when empty (per-message selection)", () => {
    const body = buildChatRequestBody({ ...base, pinnedSkills: [] });
    expect("pinnedSkills" in body).toBe(false);
  });

  it("includes pinnedSkills when the user pinned skills", () => {
    const body = buildChatRequestBody({
      ...base,
      pinnedSkills: ["summarize", "translate"],
    });
    expect(body.pinnedSkills).toEqual(["summarize", "translate"]);
  });

  it("omits pinnedPlugins when unspecified, sends it when explicitly empty", () => {
    expect("pinnedPlugins" in buildChatRequestBody(base)).toBe(false);
    const body = buildChatRequestBody({ ...base, pinnedPlugins: [] });
    expect(body.pinnedPlugins).toEqual([]);
  });

  it("omits approvalMode unless it is full", () => {
    expect("approvalMode" in buildChatRequestBody(base)).toBe(false);
    expect(
      "approvalMode" in buildChatRequestBody({ ...base, approvalMode: "ask" }),
    ).toBe(false);
  });

  it("includes approvalMode when full access was chosen", () => {
    const body = buildChatRequestBody({ ...base, approvalMode: "full" });
    expect(body.approvalMode).toBe("full");
  });

  it("includes pinnedPlugins when the user pinned plugins", () => {
    const body = buildChatRequestBody({
      ...base,
      pinnedPlugins: ["srv-github", "srv-box"],
    });
    expect(body.pinnedPlugins).toEqual(["srv-github", "srv-box"]);
  });
});
