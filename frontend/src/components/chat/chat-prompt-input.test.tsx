import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import {
  ChatPromptInput,
  type ChatPromptInputProps,
} from "#/components/chat/chat-prompt-input";
import { I18nProvider } from "#/i18n";
import type { SkillInfo } from "#/services/skills";

vi.mock("#/services/skills", () => ({
  listSkills: (): Promise<SkillInfo[]> =>
    Promise.resolve([
      { id: "1", name: "api-design", description: "REST API design patterns" },
      {
        id: "2",
        name: "api-design-principles",
        description: "REST and GraphQL",
      },
      { id: "3", name: "banner-design", description: "Design banners" },
    ]),
}));

function renderComposer() {
  const onSubmit = vi.fn<ChatPromptInputProps["onSubmit"]>();
  const utils = render(
    <I18nProvider>
      <ChatPromptInput
        status="ready"
        preset="fast"
        presets={[
          {
            preset: "fast",
            label: "Fast",
            supportsImages: true,
            supportsSearch: true,
          },
        ]}
        onSubmit={onSubmit}
        onStop={vi.fn<ChatPromptInputProps["onStop"]>()}
        onPresetChange={vi.fn<ChatPromptInputProps["onPresetChange"]>()}
        onProjectChange={vi.fn<ChatPromptInputProps["onProjectChange"]>()}
        onCreateProject={vi.fn<ChatPromptInputProps["onCreateProject"]>()}
      />
    </I18nProvider>,
  );
  return { onSubmit, ...utils };
}

describe("ChatPromptInput slash skill picker", () => {
  it("filters skills as you type after / and pins the highlighted one with Enter", async () => {
    const user = userEvent.setup();
    const { onSubmit } = renderComposer();
    const input = screen.getByRole("textbox");

    await user.type(input, "/api");

    expect(screen.getByRole("listbox")).toBeInTheDocument();
    expect(screen.getByText("/api-design")).toBeInTheDocument();
    expect(screen.getByText("/api-design-principles")).toBeInTheDocument();
    expect(screen.queryByText("/banner-design")).not.toBeInTheDocument();

    // Keep typing: the list keeps narrowing.
    await user.type(input, "-design-p");
    expect(screen.queryByText("/api-design")).not.toBeInTheDocument();
    expect(screen.getByText("/api-design-principles")).toBeInTheDocument();

    await user.keyboard("{Enter}");
    // The token is gone and the skill is pinned as a chip.
    expect(input).toHaveValue("");
    expect(screen.getByText("api-design-principles")).toBeInTheDocument();
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();

    await user.type(input, "hola{Enter}");
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "hola",
        pinnedSkills: ["api-design-principles"],
      }),
    );
  });

  it("pins several skills and sends them all with the message", async () => {
    const user = userEvent.setup();
    const { onSubmit } = renderComposer();
    const input = screen.getByRole("textbox");

    await user.type(input, "/api{Enter}");
    await user.type(input, "/banner{Enter}");

    // Both skills show as tokens side by side above the composer.
    expect(screen.getByText("api-design")).toBeInTheDocument();
    expect(screen.getByText("banner-design")).toBeInTheDocument();

    await user.type(input, "hola{Enter}");
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "hola",
        pinnedSkills: ["api-design", "banner-design"],
      }),
    );
  });

  it("moves the highlight with the arrow keys", async () => {
    const user = userEvent.setup();
    renderComposer();
    const input = screen.getByRole("textbox");

    await user.type(input, "/api{ArrowDown}{Enter}");

    expect(screen.getByText("api-design-principles")).toBeInTheDocument();
    expect(input).toHaveValue("");
  });

  it("shows the empty state and closes with Escape", async () => {
    const user = userEvent.setup();
    renderComposer();
    const input = screen.getByRole("textbox");

    await user.type(input, "/zzz");
    expect(screen.getByText(/No skills match/)).toBeInTheDocument();

    await user.keyboard("{Escape}");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(input).toHaveValue("/zzz");
  });

  it("does not open inside a URL", async () => {
    const user = userEvent.setup();
    renderComposer();
    const input = screen.getByRole("textbox");

    await user.type(input, "https://");
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
  });

  it("does not render a Skills button (skills are picked via /)", async () => {
    const user = userEvent.setup();
    renderComposer();

    expect(
      screen.queryByRole("button", { name: "Skills" }),
    ).not.toBeInTheDocument();

    // The slash picker still offers the catalog.
    const input = screen.getByRole("textbox");
    await user.type(input, "/api");
    expect(screen.getByRole("listbox")).toBeInTheDocument();
  });

  it("does not offer agents in the add-tools menu", async () => {
    const user = userEvent.setup();
    renderComposer();

    const trigger = screen.getByRole("button", { name: "Add tools" });
    trigger.focus();
    await user.keyboard("{Enter}");

    expect(screen.getByText("Attach files")).toBeInTheDocument();
    expect(screen.queryByText("Agents")).not.toBeInTheDocument();
  });
});
