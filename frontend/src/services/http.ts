import { translateCurrent } from "#/i18n";
import { resolveInitialLocale } from "#/i18n/locale";

/** Normalizes a HeadersInit into a plain record so it can be spread. */
function toHeaderRecord(headers?: HeadersInit): Record<string, string> {
  if (!headers) return {};
  if (headers instanceof Headers) return Object.fromEntries(headers.entries());
  if (Array.isArray(headers)) return Object.fromEntries(headers);
  return headers as Record<string, string>;
}

async function authHeaders(): Promise<Record<string, string>> {
  // Dynamic import keeps the auth adapter in its own chunk (same lazy
  // boundary as services/runtime.getAuthAdapter); a static import here
  // would pull it into the main bundle via every apiFetch consumer.
  const { apiAuthAdapter } = await import("#/adapters/api/api-auth-adapter");
  return await apiAuthAdapter.getAuthorizationHeaders();
}

/**
 * Shared JSON fetch for the same-origin API: JSON content-type by default,
 * auth headers from the adapter, caller headers win. FormData bodies get
 * no content-type so the browser sets the multipart boundary.
 */
export async function apiFetch(
  path: string,
  init?: RequestInit,
): Promise<Response> {
  const isFormData =
    typeof FormData !== "undefined" && init?.body instanceof FormData;
  const headers: Record<string, string> = {
    // Carry the in-app language so server-rendered pages (e.g. the MCP
    // OAuth callback) match the language chosen in Settings.
    "accept-language": resolveInitialLocale(),
    ...(isFormData ? {} : { "content-type": "application/json" }),
    ...(await authHeaders()),
    ...toHeaderRecord(init?.headers),
  };
  return fetch(path, { ...init, headers });
}

export async function readJson<T>(response: Response): Promise<T> {
  if (!response.ok) {
    const payload = await response.json().catch(() => null);
    throw new Error(
      typeof payload?.message === "string"
        ? payload.message
        : translateCurrent("errors.requestFailed", {
            status: response.status,
          }),
    );
  }
  return (await response.json()) as T;
}

export async function readError(
  res: Response,
  fallback: string,
): Promise<Error> {
  const body = await res.json().catch(() => null);
  return new Error(body?.message || fallback);
}
