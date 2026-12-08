import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import type { ChatListItem } from "#/stores/chat";

import { SidebarRecentsPopover } from "./sidebar-recents-popover";

function chat(id: string, label: string): ChatListItem {
  return { id, label, to: `/chat/${id}`, createdAt: "2026-01-01T00:00:00Z" };
}

function renderPopover(
  items: ChatListItem[],
  props: Partial<React.ComponentProps<typeof SidebarRecentsPopover>> = {},
) {
  const onSelect = vi.fn<(chatId: string) => void>();
  const utils = render(
    <SidebarRecentsPopover
      items={items}
      currentChatId={null}
      title="Recent chats"
      emptyLabel="No chats yet"
      onSelect={onSelect}
      {...props}
    />,
  );
  return { onSelect, ...utils };
}

describe("SidebarRecentsPopover", () => {
  it("lists at most the 10 most recent chats and selects on click", async () => {
    const user = userEvent.setup();
    const items = Array.from({ length: 12 }, (_, i) =>
      chat(`chat-${i + 1}`, `Chat ${i + 1}`),
    );
    const { onSelect } = renderPopover(items);

    await user.click(screen.getByRole("button", { name: "Recent chats" }));

    expect(await screen.findByText("Chat 1")).toBeInTheDocument();
    expect(screen.getByText("Chat 10")).toBeInTheDocument();
    expect(screen.queryByText("Chat 11")).not.toBeInTheDocument();
    expect(screen.queryByText("Chat 12")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Chat 3" }));
    expect(onSelect).toHaveBeenCalledWith("chat-3");
  });

  it("marks the current chat as the current page", async () => {
    const user = userEvent.setup();
    renderPopover([chat("a", "Alpha"), chat("b", "Beta")], {
      currentChatId: "b",
    });

    await user.click(screen.getByRole("button", { name: "Recent chats" }));

    const beta = await screen.findByRole("button", { name: "Beta" });
    expect(beta).toHaveAttribute("aria-current", "page");
    expect(screen.getByRole("button", { name: "Alpha" })).not.toHaveAttribute(
      "aria-current",
    );
  });

  it("shows the empty label when there are no chats", async () => {
    const user = userEvent.setup();
    renderPopover([]);

    await user.click(screen.getByRole("button", { name: "Recent chats" }));

    expect(await screen.findByText("No chats yet")).toBeInTheDocument();
  });
});
