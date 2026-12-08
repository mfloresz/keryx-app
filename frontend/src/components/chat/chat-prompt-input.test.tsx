import { fireEvent, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  ChatPromptInput,
  type ChatPromptInputProps,
} from "#/components/chat/chat-prompt-input";
import { I18nProvider } from "#/i18n";
import type { McpServerInfo } from "#/services/plugins";
import type { SkillInfo } from "#/services/skills";

const defaultSkills: SkillInfo[] = [
  { id: "1", name: "api-design", description: "REST API design patterns" },
  {
    id: "2",
    name: "api-design-principles",
    description: "REST and GraphQL",
  },
  { id: "3", name: "banner-design", description: "Design banners" },
];

const defaultPlugins: McpServerInfo[] = [
  { id: "srv-github", name: "GitHub", enabled: true },
  { id: "srv-box", name: "Box", enabled: true },
  { id: "srv-disabled", name: "DisabledSV", enabled: false },
];

// Mutable catalogs so individual tests can simulate "nothing configured".
const catalogs = vi.hoisted(() => ({
  skills: [] as SkillInfo[],
  plugins: [] as McpServerInfo[],
}));

vi.mock("#/services/skills", () => ({
  listSkills: (): Promise<SkillInfo[]> => Promise.resolve(catalogs.skills),
}));

vi.mock("#/services/plugins", () => ({
  listMcpServers: (): Promise<McpServerInfo[]> =>
    Promise.resolve(catalogs.plugins),
}));

beforeEach(() => {
  catalogs.skills = [...defaultSkills];
  catalogs.plugins = [...defaultPlugins];
});

function renderComposer(
  overrides: {
    projects?: ChatPromptInputProps["projects"];
    projectId?: ChatPromptInputProps["projectId"];
  } = {},
) {
  const onSubmit = vi.fn<ChatPromptInputProps["onSubmit"]>();
  const onProjectChange = vi.fn<ChatPromptInputProps["onProjectChange"]>();
  const onCreateProject = vi.fn<ChatPromptInputProps["onCreateProject"]>();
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
        projects={overrides.projects}
        projectId={overrides.projectId}
        onSubmit={onSubmit}
        onStop={vi.fn<ChatPromptInputProps["onStop"]>()}
        onPresetChange={vi.fn<ChatPromptInputProps["onPresetChange"]>()}
        onProjectChange={onProjectChange}
        onCreateProject={onCreateProject}
      />
    </I18nProvider>,
  );
  return { onSubmit, onProjectChange, onCreateProject, ...utils };
}

/** Opens the `+` (add tools) menu with the keyboard, like a real user. */
async function openAddMenu(user: ReturnType<typeof userEvent.setup>) {
  const trigger = screen.getByRole("button", { name: "Add tools" });
  trigger.focus();
  await user.keyboard("{Enter}");
  return screen.findByText("Attach files");
}

/** The toolbar line holding the project/skill/plugin selection chips. */
function selectionChips() {
  return document.querySelector<HTMLElement>(
    '[data-slot="composer-selection-chips"]',
  );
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

describe("ChatPromptInput add-tools menu", () => {
  it("shows Projects, Skills and Plugins entries and selects a project", async () => {
    const user = userEvent.setup();
    const { onProjectChange } = renderComposer({
      projects: [
        { id: "p1", name: "Novel" },
        { id: "p2", name: "Docs" },
      ],
    });

    await openAddMenu(user);
    expect(screen.getByText("Projects")).toBeInTheDocument();
    expect(screen.getByText("Skills")).toBeInTheDocument();
    expect(screen.getByText("Plugins")).toBeInTheDocument();

    await user.hover(screen.getByRole("menuitem", { name: /Projects/ }));
    // fireEvent: jsdom reports pointer-events from Base UI's positioning.
    fireEvent.click(await screen.findByRole("menuitem", { name: "Novel" }));

    expect(onProjectChange).toHaveBeenCalledWith("p1");
  });

  it("hides entries with nothing configured behind them", async () => {
    catalogs.skills = [];
    catalogs.plugins = [];
    const user = userEvent.setup();
    renderComposer();

    await openAddMenu(user);

    expect(screen.queryByText("Projects")).not.toBeInTheDocument();
    expect(screen.queryByText("Skills")).not.toBeInTheDocument();
    expect(screen.queryByText("Plugins")).not.toBeInTheDocument();
  });

  it("pins skills from the Skills submenu with search and sends them", async () => {
    const user = userEvent.setup();
    const { onSubmit } = renderComposer();

    await openAddMenu(user);
    await user.hover(screen.getByRole("menuitem", { name: /Skills/ }));

    const search = await screen.findByPlaceholderText("Search");
    search.focus();
    await user.keyboard("banner");
    expect(screen.queryByText("api-design")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("menuitem", { name: /banner-design/ }));
    // The selection shows as a chip in the toolbar line right away.
    expect(selectionChips()).toHaveTextContent("banner-design");

    await user.type(
      screen.getByRole("textbox", { name: /would you like/ }),
      "hola{Enter}",
    );
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "hola",
        pinnedSkills: ["banner-design"],
        pinnedPlugins: [],
      }),
    );
  });

  it("pins plugins from the Plugins submenu (enabled only) and sends their ids", async () => {
    const user = userEvent.setup();
    const { onSubmit } = renderComposer();

    await openAddMenu(user);
    await user.hover(screen.getByRole("menuitem", { name: /Plugins/ }));

    expect(await screen.findByText("GitHub")).toBeInTheDocument();
    expect(screen.getByText("Box")).toBeInTheDocument();
    // Disabled servers are not offered; Telegram (builtin) never is.
    expect(screen.queryByText("DisabledSV")).not.toBeInTheDocument();
    expect(screen.queryByText("Telegram")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("menuitem", { name: /GitHub/ }));
    expect(selectionChips()).toHaveTextContent("GitHub");

    await user.type(
      screen.getByRole("textbox", { name: /would you like/ }),
      "hola{Enter}",
    );
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "hola",
        pinnedSkills: [],
        pinnedPlugins: ["srv-github"],
        approvalMode: "ask",
      }),
    );
  });

  it("offers the permission toggle only with a plugin pinned and sends full access", async () => {
    const user = userEvent.setup();
    const { onSubmit } = renderComposer();

    // No plugin pinned: no permission control anywhere.
    expect(
      screen.queryByRole("button", { name: /Always ask/ }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: /Full access/ }),
    ).not.toBeInTheDocument();

    await openAddMenu(user);
    await user.hover(screen.getByRole("menuitem", { name: /Plugins/ }));
    fireEvent.click(await screen.findByRole("menuitem", { name: /GitHub/ }));
    await user.keyboard("{Escape}");

    // With the plugin pinned the toggle appears, defaulting to ask.
    const trigger = await screen.findByRole("button", { name: /Always ask/ });
    await user.click(trigger);
    await user.click(
      await screen.findByRole("menuitem", { name: /Full access/ }),
    );
    expect(
      screen.getByRole("button", { name: /Full access/ }),
    ).toBeInTheDocument();

    await user.type(
      screen.getByRole("textbox", { name: /would you like/ }),
      "hola{Enter}",
    );
    expect(onSubmit).toHaveBeenCalledWith(
      expect.objectContaining({
        text: "hola",
        pinnedPlugins: ["srv-github"],
        approvalMode: "full",
      }),
    );

    // Pins and permission choice persist for the chat (like the
    // preset): after sending, the plugin chip and the toggle are still
    // there, and the next send carries both without re-pinning.
    expect(selectionChips()).toHaveTextContent("GitHub");
    expect(
      screen.getByRole("button", { name: /Full access/ }),
    ).toBeInTheDocument();

    await user.type(
      screen.getByRole("textbox", { name: /would you like/ }),
      "otro{Enter}",
    );
    expect(onSubmit).toHaveBeenLastCalledWith(
      expect.objectContaining({
        text: "otro",
        pinnedPlugins: ["srv-github"],
        approvalMode: "full",
      }),
    );
  });

  it("shows the selected project in the same line as skills and plugins", async () => {
    const user = userEvent.setup();
    renderComposer({
      projects: [{ id: "p1", name: "Novel" }],
      projectId: "p1",
    });

    await openAddMenu(user);
    await user.hover(screen.getByRole("menuitem", { name: /Skills/ }));
    fireEvent.click(
      await screen.findByRole("menuitem", { name: "api-design" }),
    );

    const chips = selectionChips();
    expect(chips).not.toBeNull();
    if (!chips) throw new Error("selection chips not rendered");
    expect(within(chips).getByText("Novel")).toBeInTheDocument();
    expect(within(chips).getByText("api-design")).toBeInTheDocument();
  });

  it("filters plugins by the submenu search text", async () => {
    const user = userEvent.setup();
    renderComposer();

    await openAddMenu(user);
    await user.hover(screen.getByRole("menuitem", { name: /Plugins/ }));

    const search = await screen.findByPlaceholderText("Search");
    search.focus();
    await user.keyboard("git");
    expect(screen.getByText("GitHub")).toBeInTheDocument();
    expect(screen.queryByText("Box")).not.toBeInTheDocument();
  });
});
