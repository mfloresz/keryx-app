import { describe, expect, it } from "vitest";

import { createTranslator } from "#/i18n";
import { getChatErrorText, getUserFacingChatError } from "#/utils/chat-errors";

describe("chat errors", () => {
  it("treats a provider 503 as model unavailable, not a generic server error", () => {
    const t = createTranslator("en");
    expect(
      getUserFacingChatError(
        "chat stream: error, status code: 503, body: No instances available",
        t,
      ),
    ).toBe(t("chat.errors.unavailable"));
  });

  it("renders a persisted error code in the user's language", () => {
    const es = createTranslator("es");
    expect(getChatErrorText("unavailable", "English fallback", es)).toBe(
      es("chat.errors.unavailable"),
    );
  });

  it("falls back to the persisted message when no code is present", () => {
    const es = createTranslator("es");
    expect(getChatErrorText(undefined, "raw message", es)).toBe("raw message");
    expect(getChatErrorText(undefined, undefined, es)).toBe(
      es("chat.errors.unexpected"),
    );
  });
});
