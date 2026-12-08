import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import { TitleBar } from "./title-bar";

const state = vi.hoisted(() => ({ pathname: "/" }));

vi.mock("@tanstack/react-router", () => ({
  useRouterState: () => ({ location: { pathname: state.pathname } }),
}));

vi.mock("#/stores/chat", () => ({
  useChatStore: () => ({
    chats: [{ id: "abc", label: "Hola", lastUsage: undefined }],
  }),
}));

vi.mock("#/components/ui/sidebar", () => ({
  SidebarTrigger: () => (
    <button type="button" aria-label="Toggle sidebar">
      toggle
    </button>
  ),
}));

vi.mock("#/components/layout/app-icon", () => ({
  AppIcon: () => null,
}));

vi.mock("#/components/layout/context-usage-badge", () => ({
  ContextUsageBadge: () => null,
}));

describe("TitleBar", () => {
  it("shows no title bar on the new-chat view, only the mobile trigger row", () => {
    state.pathname = "/";
    const { container } = render(<TitleBar />);

    expect(screen.queryByText("Keryx")).not.toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Toggle sidebar" }),
    ).toBeInTheDocument();
    expect(container.querySelector("header")?.className).toContain("md:hidden");
    expect(container.querySelector("header")?.className).not.toContain(
      "border-b",
    );
  });

  it("shows no title bar outside chat routes", () => {
    state.pathname = "/agents";
    render(<TitleBar />);

    expect(screen.queryByText("Keryx")).not.toBeInTheDocument();
  });

  it("shows the created chat's title on chat routes", () => {
    state.pathname = "/chat/abc";
    const { container } = render(<TitleBar />);

    expect(screen.getByText("Hola")).toBeInTheDocument();
    expect(container.querySelector("header")?.className).toContain("border-b");
  });
});
