import {
  createMemoryHistory,
  createRoute,
  createRouter,
  RouterProvider,
} from "@tanstack/react-router";
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Route as RootRoute } from "#/routes/__root";
import { getAuthAdapter } from "#/services/runtime";
import { AuthProvider, useAuth } from "#/stores/auth";

vi.mock("#/components/layout/app-sidebar", () => ({
  AppSidebar: () => null,
}));

vi.mock("#/components/layout/mobile-header", () => ({
  MobileHeader: () => null,
}));

vi.mock("#/stores/chat", () => ({
  useChatStore: () => ({
    fetchChats: vi.fn<() => Promise<boolean>>(async () => true),
  }),
}));

// jsdom has no matchMedia, which SidebarProvider's use-mobile hook calls.
Object.defineProperty(window, "matchMedia", {
  writable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }),
});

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
 * GET /api/auth/me until `resolveDeferredMe` is called: it models a session
 * fetch (e.g. from a route preload running the root beforeLoad) that the
 * server processed before the logout revoked the token, but that resolves
 * in the browser only after the logout has completed.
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
    if (url === "/api/auth/setup-status") {
      return json(200, { needsSetup: false });
    }
    return json(404, { message: "Not found" });
  });
  vi.stubGlobal("fetch", fetchMock);

  return {
    deferNextMe: () => {
      deferNextMe = true;
    },
    resolveDeferredMe: () => {
      resolveDeferred?.(json(200, USER));
      resolveDeferred = null;
    },
    isLoggedOut: () => !loggedIn,
  };
}

/** Runs only the store logout, without the navigation the user menu adds. */
function HomePage() {
  const { logout } = useAuth();
  return (
    <div>
      <p>Home page</p>
      <button type="button" onClick={() => void logout()}>
        logout-only
      </button>
    </div>
  );
}

const indexRoute = createRoute({
  getParentRoute: () => RootRoute,
  path: "/",
  component: HomePage,
});

const loginRoute = createRoute({
  getParentRoute: () => RootRoute,
  path: "/login",
  component: () => <div>Login page</div>,
});

const routeTree = RootRoute.addChildren([indexRoute, loginRoute]);

describe("AppShell logout flow", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("lands on /login when a pre-logout session fetch resolves after logout", async () => {
    const server = stubAuthFetch();

    // Expire the adapter's 30s session cache so the "preload" fetch below
    // really goes to the network instead of hitting the cache.
    const realNow = Date.now;
    let nowOffset = 0;
    vi.spyOn(Date, "now").mockImplementation(() => realNow() + nowOffset);

    const router = createRouter({
      routeTree,
      history: createMemoryHistory({ initialEntries: ["/"] }),
    });

    render(
      <AuthProvider>
        <RouterProvider router={router} />
      </AuthProvider>,
    );

    expect(await screen.findByText("Home page")).toBeInTheDocument();

    nowOffset += 31_000;
    server.deferNextMe();
    const auth = await getAuthAdapter();
    const staleFetch = auth.getSession();

    // Log out while the session fetch above is still in flight, wait for
    // the logout to land, and only then let the pre-logout fetch resolve
    // with the old session.
    fireEvent.click(screen.getByRole("button", { name: "logout-only" }));
    await waitFor(() => expect(server.isLoggedOut()).toBe(true));
    await act(async () => {});
    server.resolveDeferredMe();
    await staleFetch;

    // Mirror the user menu: after logout, navigate to /login.
    await act(async () => {
      await router.navigate({ to: "/login" });
    });

    expect(await screen.findByText("Login page")).toBeInTheDocument();
    expect(screen.queryByText("Loading…")).not.toBeInTheDocument();
    expect(router.state.location.pathname).toBe("/login");
  });
});
