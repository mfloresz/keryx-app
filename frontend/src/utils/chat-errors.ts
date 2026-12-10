import type { Translate } from "#/i18n";

export type ErrorCategory =
  | "network"
  | "auth"
  | "rate_limit"
  | "timeout"
  | "server"
  | "provider"
  | "unknown";

interface ErrorPattern {
  category: ErrorCategory;
  patterns: RegExp[];
  i18nKey: string;
}

const ERROR_PATTERNS: ErrorPattern[] = [
  {
    category: "unknown",
    patterns: [/not found/i],
    i18nKey: "errors.notFound",
  },
  {
    category: "network",
    patterns: [
      /fetch/i,
      /network/i,
      /Failed to fetch/i,
      /load failed/i,
      /ERR_NAME_NOT_RESOLVED/i,
      /ERR_CONNECTION_REFUSED/i,
      /ERR_INTERNET_DISCONNECTED/i,
    ],
    i18nKey: "chat.errors.network",
  },
  {
    category: "auth",
    patterns: [/401/i, /Unauthorized/i, /auth/i, /api key/i, /token/i],
    i18nKey: "chat.errors.auth",
  },
  {
    category: "rate_limit",
    patterns: [/429/i, /rate limit/i, /too many requests/i],
    i18nKey: "chat.errors.rate_limit",
  },
  {
    category: "timeout",
    patterns: [/timeout/i, /timed out/i, /abort/i],
    i18nKey: "chat.errors.timeout",
  },
  {
    // A 503 from a model provider means no instance is ready for that
    // model, not a generic server outage. Check it before the 5xx rule.
    category: "provider",
    patterns: [
      /model is unavailable/i,
      /No instances available/i,
      /status code: 503/i,
    ],
    i18nKey: "chat.errors.unavailable",
  },
  {
    category: "server",
    patterns: [/500/i, /503/i, /server error/i, /internal server/i],
    i18nKey: "chat.errors.server",
  },
  {
    category: "provider",
    patterns: [
      /opencode/i,
      /ai-gateway/i,
      /model not found/i,
      /model provider returned an error/i,
      /insufficient_quota/i,
    ],
    i18nKey: "chat.errors.provider",
  },
];

export function getUserFacingChatError(
  message: string | null | undefined,
  t: Translate,
): string {
  if (!message) {
    return t("chat.errors.unexpected");
  }

  for (const { patterns, i18nKey } of ERROR_PATTERNS) {
    for (const pattern of patterns) {
      if (pattern.test(message)) {
        return t(i18nKey);
      }
    }
  }

  return `${t("chat.errors.unknown")}: ${message}`;
}

/**
 * Stable codes sent by the backend with a stream failure and persisted in the
 * assistant message. Mapping them to i18n keys keeps the error card identical
 * live and after a reload, in the user's language.
 */
const ERROR_CODE_KEYS: Record<string, string> = {
  unavailable: "chat.errors.unavailable",
  network: "chat.errors.network",
  auth: "chat.errors.auth",
  rate_limit: "chat.errors.rate_limit",
  timeout: "chat.errors.timeout",
  server: "chat.errors.server",
  provider: "chat.errors.provider",
  output_limit: "chat.errors.outputLimit",
  content_filter: "chat.errors.contentFilter",
  empty_response: "chat.errors.emptyResponse",
  truncated: "chat.errors.truncated",
};

export function getChatErrorText(
  code: string | undefined,
  message: string | undefined,
  t: Translate,
): string {
  const key = code ? ERROR_CODE_KEYS[code] : undefined;
  if (key) return t(key);
  if (message) return message;
  return t("chat.errors.unexpected");
}
