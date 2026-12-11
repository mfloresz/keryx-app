import { afterEach, describe, expect, it, vi } from "vitest";

import { apiChatRepository } from "#/adapters/api/api-chat-repository";

function stubFetchJson(payload: unknown, status = 200) {
  const fetchMock = vi.fn(async () => {
    return new Response(JSON.stringify(payload), {
      status,
      headers: { "content-type": "application/json" },
    });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const baseChat = {
  id: "chat1",
  title: "t",
  visibility: "private",
  createdAt: "2026-01-01T00:00:00Z",
  votes: [],
};

describe("apiChatRepository.getChat message validation", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("drops malformed messages and keeps the valid ones", async () => {
    stubFetchJson({
      ...baseChat,
      messages: [
        { id: "ok1", role: "user", parts: [{ type: "text", text: "hi" }] },
        { role: "user", parts: [] },
        "junk",
        null,
        { id: 42, role: "user", parts: [] },
        { id: "ok2", role: "assistant", parts: [] },
      ],
    });

    const chat = await apiChatRepository.getChat("chat1");

    expect(chat?.messages.map((m) => m.id)).toEqual(["ok1", "ok2"]);
  });

  it("degrades a non-array messages field to an empty transcript", async () => {
    stubFetchJson({ ...baseChat, messages: "nope" });

    const chat = await apiChatRepository.getChat("chat1");

    expect(chat?.messages).toEqual([]);
  });

  it("degrades a missing messages field to an empty transcript", async () => {
    stubFetchJson({ ...baseChat });

    const chat = await apiChatRepository.getChat("chat1");

    expect(chat?.messages).toEqual([]);
  });

  it("normalizes a missing/non-array parts field to an empty array", async () => {
    stubFetchJson({
      ...baseChat,
      messages: [
        { id: "noparts", role: "user" },
        { id: "badparts", role: "assistant", parts: "nope" },
        { id: "ok", role: "user", parts: [{ type: "text", text: "hi" }] },
      ],
    });

    const chat = await apiChatRepository.getChat("chat1");

    expect(chat?.messages).toEqual([
      { id: "noparts", role: "user", parts: [] },
      { id: "badparts", role: "assistant", parts: [] },
      { id: "ok", role: "user", parts: [{ type: "text", text: "hi" }] },
    ]);
  });

  it("sanitizes public chats the same way", async () => {
    stubFetchJson({
      id: "pub1",
      title: "t",
      createdAt: "2026-01-01T00:00:00Z",
      messages: [
        { id: "ok", role: "user", parts: [] },
        { role: "user", parts: [] },
        "junk",
      ],
    });

    const chat = await apiChatRepository.getPublicChat("pub1");

    expect(chat?.messages.map((m) => m.id)).toEqual(["ok"]);
  });

  it("returns null on 404", async () => {
    stubFetchJson({ message: "not found" }, 404);

    await expect(apiChatRepository.getChat("missing")).resolves.toBeNull();
  });
});

describe("apiChatRepository.regenerateTitle", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("posts to the regenerate-title endpoint with the language", async () => {
    const fetchMock = stubFetchJson({
      ...baseChat,
      title: "El amor de Dios",
      messages: [],
    });

    const chat = await apiChatRepository.regenerateTitle("chat1", "es");

    expect(chat.title).toBe("El amor de Dios");
    const [url, init] = fetchMock.mock.calls[0] as unknown as [
      string,
      RequestInit,
    ];
    expect(url).toContain("/api/chats/chat1/regenerate-title");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ language: "es" });
  });
});
