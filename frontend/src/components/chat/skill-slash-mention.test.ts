import { describe, expect, it } from "vitest";

import {
  filterSkills,
  parseSkillTrigger,
  removeSkillTrigger,
} from "#/components/chat/skill-slash-mention";
import type { SkillInfo } from "#/services/skills";

const skills: SkillInfo[] = [
  { id: "1", name: "api-design", description: "REST API design patterns" },
  { id: "2", name: "api-design-principles", description: "REST and GraphQL" },
  { id: "3", name: "banner-design", description: "Design banners" },
  { id: "4", name: "pdf", description: "Extract text from API docs" },
];

describe("parseSkillTrigger", () => {
  it("opens at the start of the input", () => {
    expect(parseSkillTrigger("/", 1)).toEqual({
      start: 0,
      end: 1,
      query: "",
    });
    expect(parseSkillTrigger("/api", 4)?.query).toBe("api");
  });

  it("opens after whitespace, keeping the query up to the caret", () => {
    const text = "hola /api-design y más";
    expect(parseSkillTrigger(text, 9)).toEqual({
      start: 5,
      end: 9,
      query: "api",
    });
  });

  it("does not open mid-word or inside URLs", () => {
    expect(parseSkillTrigger("hola/api", 8)).toBeNull();
    expect(parseSkillTrigger("https://example.com", 19)).toBeNull();
  });

  it("closes when a space ends the query", () => {
    expect(parseSkillTrigger("/api design", 11)).toBeNull();
  });

  it("ignores a caret before the slash", () => {
    expect(parseSkillTrigger("/api", 0)).toBeNull();
  });
});

describe("removeSkillTrigger", () => {
  it("removes only the /query token", () => {
    const text = "hola /api y más";
    const trigger = parseSkillTrigger(text, 9)!;
    expect(removeSkillTrigger(text, trigger)).toBe("hola  y más");
  });
});

describe("filterSkills", () => {
  it("returns everything for an empty query", () => {
    expect(filterSkills(skills, "").map((s) => s.name)).toEqual([
      "api-design",
      "api-design-principles",
      "banner-design",
      "pdf",
    ]);
  });

  it("ranks name prefixes before name substrings before descriptions", () => {
    expect(filterSkills(skills, "api").map((s) => s.name)).toEqual([
      "api-design",
      "api-design-principles",
      "pdf",
    ]);
    expect(filterSkills(skills, "design").map((s) => s.name)).toEqual([
      "api-design",
      "api-design-principles",
      "banner-design",
    ]);
  });

  it("is case-insensitive and folds _ and -", () => {
    expect(filterSkills(skills, "API_DES").map((s) => s.name)).toEqual([
      "api-design",
      "api-design-principles",
    ]);
  });

  it("returns nothing when nothing matches", () => {
    expect(filterSkills(skills, "zzz")).toEqual([]);
  });
});
