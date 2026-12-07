import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { TooltipProvider } from "#/components/ui/tooltip";

import {
  getSidebarViewDestination,
  getStoredSidebarView,
  resolveInitialSidebarView,
  storeSidebarView,
  type SidebarView,
} from "./sidebar-view";
import { SidebarViewToggle } from "./sidebar-view-toggle";

function renderToggle(
  props: Partial<React.ComponentProps<typeof SidebarViewToggle>> = {},
) {
  const onValueChange = vi.fn<(view: SidebarView) => void>();
  const utils = render(
    <TooltipProvider>
      <SidebarViewToggle
        value="chat"
        onValueChange={onValueChange}
        chatLabel="Chat"
        agentsLabel="Agents"
        groupLabel="Sidebar view"
        {...props}
      />
    </TooltipProvider>,
  );
  return { onValueChange, ...utils };
}

describe("SidebarViewToggle", () => {
  it("marks the current view as pressed and switches on click", async () => {
    const user = userEvent.setup();
    const { onValueChange } = renderToggle();

    const chat = screen.getByRole("button", { name: "Chat" });
    const agents = screen.getByRole("button", { name: "Agents" });
    expect(chat).toHaveAttribute("aria-pressed", "true");
    expect(agents).toHaveAttribute("aria-pressed", "false");

    await user.click(agents);
    expect(onValueChange).toHaveBeenCalledWith("agents");

    await user.click(chat);
    expect(onValueChange).toHaveBeenCalledWith("chat");
  });

  it("renders icon-only buttons with accessible names when collapsed", () => {
    renderToggle({ collapsed: true, value: "agents" });

    const chat = screen.getByRole("button", { name: "Chat" });
    const agents = screen.getByRole("button", { name: "Agents" });
    expect(chat).toHaveAttribute("aria-pressed", "false");
    expect(agents).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("group", { name: "Sidebar view" })).toBeVisible();
  });
});

describe("sidebar view persistence", () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it("stores and reads back the chosen view", () => {
    expect(getStoredSidebarView()).toBeNull();

    storeSidebarView("agents");
    expect(getStoredSidebarView()).toBe("agents");

    storeSidebarView("chat");
    expect(getStoredSidebarView()).toBe("chat");
  });

  it("ignores stored values that are not sidebar views", () => {
    localStorage.setItem("keryx-sidebar-view", "settings");
    expect(getStoredSidebarView()).toBeNull();
  });

  it("prefers the stored view over the route", () => {
    storeSidebarView("chat");
    expect(resolveInitialSidebarView("/agents")).toBe("chat");

    storeSidebarView("agents");
    expect(resolveInitialSidebarView("/")).toBe("agents");
  });

  it("navigates to the mode home when switching views", () => {
    expect(getSidebarViewDestination("agents", "chat")).toBe("/");
    expect(getSidebarViewDestination("chat", "agents")).toBe("/agents");
  });

  it("does not navigate when re-selecting the active view", () => {
    expect(getSidebarViewDestination("chat", "chat")).toBeNull();
    expect(getSidebarViewDestination("agents", "agents")).toBeNull();
  });

  it("defaults to the agents view on agent routes, chats elsewhere", () => {
    expect(resolveInitialSidebarView("/agents")).toBe("agents");
    expect(resolveInitialSidebarView("/agents/new")).toBe("agents");
    expect(resolveInitialSidebarView("/chat/123")).toBe("chat");
    expect(resolveInitialSidebarView("/")).toBe("chat");
  });
});
