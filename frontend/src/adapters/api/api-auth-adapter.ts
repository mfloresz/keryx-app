import type { AuthAdapter } from "#/domain/auth/ports";
import type { AuthSession } from "#/domain/auth/types";
import { translateCurrent } from "#/i18n";

const SESSION_CACHE_TTL_MS = 30_000;

let cachedSession: AuthSession | null = null;
let cachedSessionAt = 0;
// Bumped whenever the session is invalidated or replaced (logout, login,
// profile update). A getSession() fetch that started before the bump
// describes the old session, so its result is discarded on arrival
// instead of resurrecting a cache entry the logout just cleared.
let sessionGeneration = 0;
let inFlightSession: Promise<AuthSession | null> | null = null;

function clearStoredSession(): void {
  cachedSession = null;
  cachedSessionAt = 0;
}

function invalidateSession(): void {
  sessionGeneration += 1;
  inFlightSession = null;
  clearStoredSession();
}

function cacheSession(session: AuthSession): void {
  cachedSession = session;
  cachedSessionAt = Date.now();
}

// The session lives in an HttpOnly cookie (keryx_session) set by the server
// on login/register. Fetch defaults to credentials: "same-origin", so the
// browser attaches it automatically to our same-origin API calls and no JS
// can read the token.
async function fetchAppSession(): Promise<AuthSession | null> {
  try {
    const response = await fetch("/api/auth/me");
    if (!response.ok) return null;
    const payload = await response.json();
    return userFromPayload(payload);
  } catch {
    return null;
  }
}

function userFromPayload(payload: any): AuthSession {
  return {
    accessToken: null,
    user: {
      id: String(payload.id ?? payload.user?.id ?? ""),
      email:
        typeof payload.email === "string"
          ? payload.email
          : (payload.user?.email ?? null),
      name: payload.name ?? payload.user?.name ?? "",
      role: (payload.role ?? payload.user?.role) === "admin" ? "admin" : "user",
      avatarUrl: payload.avatarUrl ?? payload.user?.avatarUrl ?? null,
    },
  };
}

export const apiAuthAdapter: AuthAdapter = {
  async getSession() {
    const now = Date.now();
    if (cachedSession && now - cachedSessionAt < SESSION_CACHE_TTL_MS) {
      return cachedSession;
    }

    // Concurrent callers (router guard, preloads, the auth store) share a
    // single in-flight request instead of racing several fetches.
    if (inFlightSession) {
      return inFlightSession;
    }

    const generation = sessionGeneration;
    const request = (async () => {
      const session = await fetchAppSession();
      if (generation !== sessionGeneration) {
        return null;
      }
      if (session) {
        cacheSession(session);
        return session;
      }

      clearStoredSession();
      return null;
    })();
    inFlightSession = request;
    const settle = () => {
      if (inFlightSession === request) {
        inFlightSession = null;
      }
    };
    void request.then(settle, settle);
    return request;
  },

  async getSetupStatus() {
    try {
      const response = await fetch("/api/auth/setup-status");
      if (!response.ok) return false;
      const payload = await response.json().catch(() => null);
      return payload?.needsSetup === true;
    } catch {
      return false;
    }
  },

  async login(email, password) {
    invalidateSession();
    const response = await fetch("/api/auth/login", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ email, password }),
    });

    const payload = await response.json().catch(() => null);
    if (!response.ok || !payload) {
      const message =
        typeof payload?.message === "string"
          ? payload.message
          : translateCurrent("auth.login.error");
      throw new Error(message);
    }

    const session = userFromPayload(payload.user);

    const verifiedSession = await fetchAppSession();
    const finalSession = verifiedSession ?? session;
    cacheSession(finalSession);
    return finalSession;
  },

  async register(email, password, name, setupToken) {
    invalidateSession();
    const response = await fetch("/api/auth/register", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        email,
        password,
        name: name ?? "",
        setupToken: setupToken ?? "",
      }),
    });

    const payload = await response.json().catch(() => null);
    if (!response.ok || !payload) {
      const message =
        typeof payload?.message === "string"
          ? payload.message
          : translateCurrent("auth.setup.error");
      throw new Error(message);
    }

    const session = userFromPayload(payload.user);

    const verifiedSession = await fetchAppSession();
    const finalSession = verifiedSession ?? session;
    cacheSession(finalSession);
    return finalSession;
  },

  async logout() {
    // Invalidate before the request as well as after it: session fetches
    // already in flight must not repopulate the cache when they resolve
    // after the server revoked the session, and callers during the
    // request must not join those stale fetches.
    invalidateSession();
    try {
      await fetch("/api/auth/logout", { method: "POST" });
    } catch {
      // Best effort: clear local state even if the request fails.
    }
    invalidateSession();
  },

  async getAuthorizationHeaders() {
    // Authentication is cookie-based; no Authorization header needed.
    return {};
  },

  async updateProfile(data) {
    const formData = new FormData();
    if (data.name !== undefined) {
      formData.append("name", data.name);
    }
    if (data.avatar) {
      formData.append("avatar", data.avatar);
    }
    if (data.removeAvatar) {
      formData.append("removeAvatar", "true");
    }

    const response = await fetch("/api/auth/profile", {
      method: "PATCH",
      body: formData,
    });

    if (!response.ok) {
      const err = await response.json().catch(() => ({
        message: translateCurrent("settings.account.profileUpdateFailed"),
      }));
      throw new Error(err.message);
    }

    const payload = await response.json();
    const session = userFromPayload(payload);
    invalidateSession();
    cacheSession(session);
    return session;
  },

  async changePassword(currentPassword, newPassword, newPasswordConfirm) {
    const response = await fetch("/api/auth/password", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({
        currentPassword,
        newPassword,
        newPasswordConfirm,
      }),
    });

    if (!response.ok) {
      const err = await response.json().catch(() => ({
        message: translateCurrent("settings.account.passwordChangeFailed"),
      }));
      throw new Error(err.message);
    }
  },
};
