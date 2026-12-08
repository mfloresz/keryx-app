import { fireEvent, render, screen } from "@testing-library/react";
/**
 * Pins the streaming behaviour the chat relies on: an unfinished reply is
 * completed instead of flashing its raw Markdown, and the final text is
 * rendered as written.
 */
import { describe, expect, it } from "vitest";

import { Markdown } from "#/components/chat/markdown";
import { I18nProvider } from "#/i18n";

function renderMarkdown(text: string, streaming: boolean) {
  return render(
    <I18nProvider>
      <Markdown streaming={streaming}>{text}</Markdown>
    </I18nProvider>,
  );
}

describe("Markdown", () => {
  it("completes an unfinished emphasis span while streaming", () => {
    const { container } = renderMarkdown("**bo", true);

    expect(container.textContent).toContain("bo");
    expect(container.textContent).not.toContain("**");
    expect(container.querySelector(".flowdown")).not.toBeNull();
  });

  it("renders the final text as written once streaming ends", () => {
    const { container } = renderMarkdown("**bo", false);

    expect(container.textContent).toContain("**bo");
  });

  it("opens a viewer when a generated image is clicked", () => {
    renderMarkdown("![a desk](https://example.com/desk.png)", false);

    const img = screen.getByRole("img", { name: "a desk" });
    expect(img.getAttribute("src")).toBe("https://example.com/desk.png");
    // Inline download affordance pinned to the image corner.
    expect(
      screen.getByRole("button", { name: /descargar|download/i }),
    ).toBeTruthy();

    fireEvent.click(img);
    const dialog = screen.getByRole("dialog");
    expect(dialog).toBeTruthy();
    // Portaled to <body> so transformed ancestors cannot confine the
    // fixed overlay to the chat column.
    expect(dialog.parentElement).toBe(document.body);
    expect(screen.getByRole("button", { name: /cerrar|close/i })).toBeTruthy();

    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog")).toBeNull();
  });
});
