import { MessageCircleIcon } from "lucide-react";
import * as React from "react";

import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "#/components/ui/popover";
import { cn } from "#/lib/utils";
import type { ChatListItem } from "#/stores/chat";

/** How many recent chats the collapsed-rail popover lists. */
const RECENT_LIMIT = 10;

interface SidebarRecentsPopoverProps {
  /** Recent chats, most recent first (already filtered to the active space). */
  items: ChatListItem[];
  /** Chat currently open, if any; its row is highlighted in the popover. */
  currentChatId: string | null;
  /** Accessible name for the trigger and heading inside the popover. */
  title: string;
  emptyLabel: string;
  onSelect: (chatId: string) => void;
}

/**
 * Collapsed-rail stand-in for the recent-chats list: a single chat-bubble
 * icon button that opens a popover with the most recent chats, since the
 * full list has no room to render at icon width.
 */
export function SidebarRecentsPopover({
  items,
  currentChatId,
  title,
  emptyLabel,
  onSelect,
}: SidebarRecentsPopoverProps) {
  const [open, setOpen] = React.useState(false);
  const recent = items.slice(0, RECENT_LIMIT);

  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={
          <button
            type="button"
            aria-label={title}
            className={cn(
              "flex size-8 items-center justify-center rounded-md transition-colors outline-none hover:bg-sidebar-accent hover:text-sidebar-accent-foreground focus-visible:ring-2 focus-visible:ring-sidebar-ring data-popup-open:bg-sidebar-accent data-popup-open:text-sidebar-accent-foreground",
              currentChatId
                ? "bg-sidebar-accent text-sidebar-accent-foreground"
                : "text-sidebar-foreground",
            )}
          />
        }
      >
        <MessageCircleIcon className="size-4" aria-hidden="true" />
      </PopoverTrigger>
      <PopoverContent
        side="right"
        align="start"
        sideOffset={8}
        className="w-72 max-w-[calc(100vw-4rem)] p-1.5"
      >
        <p className="px-2 py-1.5 text-sm text-muted-foreground">{title}</p>
        {recent.length > 0 ? (
          <div className="max-h-[50vh] overflow-y-auto">
            {recent.map((item) => {
              const active = item.id === currentChatId;
              return (
                <button
                  key={item.id}
                  type="button"
                  aria-current={active ? "page" : undefined}
                  onClick={() => {
                    setOpen(false);
                    onSelect(item.id);
                  }}
                  className={cn(
                    "flex w-full items-center rounded-md px-2 py-2 text-left text-sm transition-colors outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring",
                    active ? "bg-accent font-medium" : "font-normal",
                  )}
                >
                  <span className="min-w-0 flex-1 truncate">{item.label}</span>
                </button>
              );
            })}
          </div>
        ) : (
          <p className="px-2 py-2 text-sm text-muted-foreground">
            {emptyLabel}
          </p>
        )}
      </PopoverContent>
    </Popover>
  );
}
