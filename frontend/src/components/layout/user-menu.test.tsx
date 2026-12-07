import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { UserMenu } from "./user-menu";

const { navigateMock } = vi.hoisted(() => ({
  navigateMock: vi.fn<() => void>(),
}));

vi.mock("@tanstack/react-router", () => ({
  useNavigate: () => navigateMock,
}));

vi.mock("#/stores/auth", () => ({
  useAuth: () => ({
    session: { user: { role: "admin" } },
    userName: "Admin",
    userEmail: "admin@keryx.app",
    avatarUrl: null,
    logout: vi.fn<() => Promise<void>>(async () => {}),
  }),
}));

vi.mock("#/i18n", () => ({
  useI18n: () => ({
    t: (key: string) => key,
    locale: "en",
    toggleLocale: vi.fn<() => void>(),
  }),
}));

vi.mock("#/composables/use-theme", () => ({
  useTheme: () => ({
    theme: "light",
    setTheme: vi.fn<() => void>(),
  }),
}));

// Regression check: opening the menu must not throw Base UI error #31
// ("MenuGroupContext is missing"), which happened when DropdownMenuLabel
// was rendered outside a DropdownMenuGroup and crashed the whole app.
describe("UserMenu", () => {
  beforeEach(() => {
    navigateMock.mockClear();
  });

  it("opens the dropdown without crashing", async () => {
    const user = userEvent.setup();

    render(<UserMenu onOpenSettings={() => {}} onOpenAdmin={() => {}} />);

    await user.click(screen.getByRole("button", { name: "User menu" }));

    expect(
      await screen.findByRole("menuitem", { name: "Settings" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Admin" })).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Log out" }),
    ).toBeInTheDocument();
  });

  it("navigates to Skills & plugins from the menu", async () => {
    const user = userEvent.setup();

    render(<UserMenu onOpenSettings={() => {}} onOpenAdmin={() => {}} />);

    await user.click(screen.getByRole("button", { name: "User menu" }));

    await user.click(
      await screen.findByRole("menuitem", { name: "sidebar.skillsPlugins" }),
    );

    expect(navigateMock).toHaveBeenCalledWith({ to: "/skills" });
  });

  it("lists workspaces in a submenu, new space first, and selects on click", async () => {
    const user = userEvent.setup();
    const onSelectSpace = vi.fn<(id: string) => void>();
    const onOpenSpaceDialog = vi.fn<() => void>();

    render(
      <UserMenu
        onOpenSettings={() => {}}
        spaces={[
          { id: "space-1", name: "Personal" },
          { id: "space-2", name: "Work" },
        ]}
        activeSpaceId="space-1"
        onSelectSpace={onSelectSpace}
        onOpenSpaceDialog={onOpenSpaceDialog}
      />,
    );

    await user.click(screen.getByRole("button", { name: "User menu" }));

    const trigger = await screen.findByRole("menuitem", {
      name: /sidebar\.workspaces/,
    });
    await user.hover(trigger);

    const newSpace = await screen.findByRole("menuitem", {
      name: "sidebar.newSpace",
    });
    expect(
      screen.getByRole("menuitem", { name: "sidebar.noSpace" }),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("menuitem", { name: "Personal" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Work" })).toBeInTheDocument();

    // "New space" is the first entry of the submenu.
    const items = screen.getAllByRole("menuitem");
    expect(items.indexOf(newSpace)).toBeLessThan(
      items.findIndex((item) => item.textContent?.trim() === "Personal"),
    );

    // fireEvent: jsdom reports pointer-events from Base UI's positioning.
    fireEvent.click(screen.getByRole("menuitem", { name: "Work" }));
    expect(onSelectSpace).toHaveBeenCalledWith("space-2");
  });

  it("opens the space dialog from the new-space entry", async () => {
    const user = userEvent.setup();
    const onOpenSpaceDialog = vi.fn<() => void>();

    render(
      <UserMenu
        onOpenSettings={() => {}}
        spaces={[]}
        activeSpaceId=""
        onSelectSpace={() => {}}
        onOpenSpaceDialog={onOpenSpaceDialog}
      />,
    );

    await user.click(screen.getByRole("button", { name: "User menu" }));

    await user.hover(
      await screen.findByRole("menuitem", { name: /sidebar\.workspaces/ }),
    );

    // fireEvent: jsdom reports pointer-events from Base UI's positioning.
    fireEvent.click(
      await screen.findByRole("menuitem", { name: "sidebar.newSpace" }),
    );
    expect(onOpenSpaceDialog).toHaveBeenCalledTimes(1);
  });
});
