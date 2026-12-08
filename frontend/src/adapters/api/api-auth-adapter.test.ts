import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const USER = {
  id: "user-1",
  email: "admin@keryx.app",
  name: "Admin",
  role: "admin",
  avatarUrl: null,
};

function json(status: number, body: unknown): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
}

/**
 * Stateful stand-in for the session endpoints. `deferNextMe` parks the next
 * GET /api/auth/me until `resolveDeferredMe` is called, simulating a request
 * (e.g. a route preload running the root beforeLoad) that is still in flight
 * while the user logs out.
 */
function stubAuthFetch() {
  let loggedIn = true;
  let deferNextMe = false;
  let resolveDeferred: ((response: Response) => void) | null = null;

  const fetchMock = vi.fn<
    (input: string, init?: RequestInit) => Promise<Response>
  >(async (input) => {
    const url = input;
    if (url === "/api/auth/me") {
      if (deferNextMe) {
        deferNextMe = false;
        return new Promise<Response>((resolve) => {
          resolveDeferred = resolve;
        });
      }
      return loggedIn
        ? json(200, USER)
        : json(401, { message: "Unauthorized" });
    }
    if (url === "/api/auth/logout") {
      loggedIn = false;
      return json(200, { ok: true });
    }
    return json(404, { message: "Not found" });
  });
  vi.stubGlobal("fetch", fetchMock);

  return {
    fetchMock,
    deferNextMe: () => {
      deferNextMe = true;
    },
    resolveDeferredMe: () => {
      // The deferred request was processed by the server before the logout
      // revoked the token, so it still resolves with the pre-logout session.
      resolveDeferred?.(json(200, USER));
      resolveDeferred = null;
    },
    meCallCount: () =>
      fetchMock.mock.calls.filter(([input]) => input === "/api/auth/me").length,
  };
}

async function loadAdapter() {
  const { apiAuthAdapter } = await import("./api-auth-adapter");
  return apiAuthAdapter;
}

describe("apiAuthAdapter session cache", () => {
  beforeEach(() => {
    vi.resetModules();
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("does not resurrect a session whose fetch resolves after logout", async () => {
    const server = stubAuthFetch();
    const auth = await loadAdapter();

    // A preload (or any other caller) starts fetching the session...
    server.deferNextMe();
    const stale = auth.getSession();

    // ...the user logs out while that fetch is still in flight...
    await auth.logout();

    // ...and only then does the pre-logout fetch resolve, with a session.
    server.resolveDeferredMe();

    // The stale fetch must not repopulate the cache cleared by logout:
    // otherwise the router guard sees a phantom session on /login and
    // redirects back to /, where the app is stuck on its loading screen.
    await expect(stale).resolves.toBeNull();
    await expect(auth.getSession()).resolves.toBeNull();
    expect(server.meCallCount()).toBe(2);
  });

  it("deduplicates concurrent getSession calls into one request", async () => {
    const server = stubAuthFetch();
    const auth = await loadAdapter();

    server.deferNextMe();
    const first = auth.getSession();
    const second = auth.getSession();
    server.resolveDeferredMe();

    const [a, b] = await Promise.all([first, second]);
    expect(a?.user.email).toBe(USER.email);
    expect(b?.user.email).toBe(USER.email);
    expect(server.meCallCount()).toBe(1);
  });

  it("caches the session within the TTL and refetches after logout", async () => {
    const server = stubAuthFetch();
    const auth = await loadAdapter();

    await expect(auth.getSession()).resolves.toMatchObject({
      user: { email: USER.email },
    });
    await expect(auth.getSession()).resolves.toMatchObject({
      user: { email: USER.email },
    });
    expect(server.meCallCount()).toBe(1);

    await auth.logout();

    await expect(auth.getSession()).resolves.toBeNull();
    expect(server.meCallCount()).toBe(2);
  });
});
