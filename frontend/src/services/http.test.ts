import { afterEach, describe, expect, it, vi } from "vitest";

import { apiFetch, readJson } from "#/services/http";

function stubFetchOk() {
  const fetchMock = vi.fn<
    (input: string, init?: RequestInit) => Promise<Response>
  >(async () => new Response("{}", { status: 200 }));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

function lastInit(fetchMock: ReturnType<typeof stubFetchOk>): RequestInit {
  return fetchMock.mock.calls.at(-1)![1]!;
}

function lastHeaders(
  fetchMock: ReturnType<typeof stubFetchOk>,
): Record<string, string> {
  return lastInit(fetchMock).headers as Record<string, string>;
}

describe("apiFetch headers", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("defaults to JSON content-type and preserves object headers", async () => {
    const fetchMock = stubFetchOk();
    await apiFetch("/api/x", { headers: { "x-custom": "1" } });
    const headers = lastHeaders(fetchMock);
    expect(headers["content-type"]).toBe("application/json");
    expect(headers["x-custom"]).toBe("1");
  });

  it("preserves Headers instances and header arrays", async () => {
    const fetchMock = stubFetchOk();
    await apiFetch("/api/x", {
      headers: new Headers({ "x-from-headers": "a" }),
    });
    let headers = lastHeaders(fetchMock);
    expect(headers["x-from-headers"]).toBe("a");

    await apiFetch("/api/x", { headers: [["x-from-array", "b"]] });
    headers = lastHeaders(fetchMock);
    expect(headers["x-from-array"]).toBe("b");
  });

  it("lets caller headers override the default content-type", async () => {
    const fetchMock = stubFetchOk();
    await apiFetch("/api/x", { headers: { "content-type": "text/plain" } });
    const headers = lastHeaders(fetchMock);
    expect(headers["content-type"]).toBe("text/plain");
  });

  it("does not set a JSON content-type for FormData bodies", async () => {
    const fetchMock = stubFetchOk();
    const form = new FormData();
    form.append("file", new Blob(["hi"]), "hi.txt");
    await apiFetch("/api/upload", { method: "POST", body: form });
    const init = lastInit(fetchMock);
    const headers = lastHeaders(fetchMock);
    expect(headers["content-type"]).toBeUndefined();
    expect(init.body).toBe(form);
  });
});

describe("readJson", () => {
  it("parses ok responses", async () => {
    const res = new Response(JSON.stringify({ hello: "world" }), {
      status: 200,
    });
    await expect(readJson(res)).resolves.toEqual({ hello: "world" });
  });

  it("throws the server message when present", async () => {
    const res = new Response(JSON.stringify({ message: "boom" }), {
      status: 400,
    });
    await expect(readJson(res)).rejects.toThrow("boom");
  });

  it("falls back to the status when there is no message", async () => {
    const res = new Response(JSON.stringify({}), { status: 503 });
    await expect(readJson(res)).rejects.toThrow("Request failed: 503");
  });
});
