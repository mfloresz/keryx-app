/* oxlint-disable jsx-a11y/prefer-tag-over-role -- the toggle groups view
   buttons outside any form, so a fieldset would misrepresent it; the div
   carries the group role explicitly. */
import { cn } from "cn";
import { BotIcon, MessageSquareIcon } from "lucide-react";

import type { SidebarView } from "#/components/layout/sidebar-view";
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "#/components/ui/tooltip";

interface SidebarViewToggleProps {
  value: SidebarView;
  onValueChange: (view: SidebarView) => void;
  chatLabel: string;
  agentsLabel: string;
  groupLabel: string;
  /** Icon-only vertical toggle for the collapsed (icon) sidebar. */
  collapsed?: boolean;
}

const OPTIONS = [
  { value: "chat", Icon: MessageSquareIcon },
  { value: "agents", Icon: BotIcon },
] as const;

function labelFor(view: SidebarView, chatLabel: string, agentsLabel: string) {
  return view === "chat" ? chatLabel : agentsLabel;
}

/**
 * Segmented Chat | Agents switch pinned to the top of the sidebar. It is a
 * view-mode toggle (not page navigation), so each option is a native button
 * carrying aria-pressed, and the selected segment also differs by shape
 * (raised pill), never by colour alone.
 */
export function SidebarViewToggle({
  value,
  onValueChange,
  chatLabel,
  agentsLabel,
  groupLabel,
  collapsed = false,
}: SidebarViewToggleProps) {
  if (collapsed) {
    return (
      <div
        role="group"
        aria-label={groupLabel}
        className="flex flex-col items-center gap-1"
      >
        {OPTIONS.map(({ value: view, Icon }) => {
          const label = labelFor(view, chatLabel, agentsLabel);
          const selected = value === view;
          return (
            <Tooltip key={view}>
              <TooltipTrigger
                type="button"
                aria-label={label}
                aria-pressed={selected}
                onClick={() => onValueChange(view)}
                className={cn(
                  "flex size-8 items-center justify-center rounded-md transition-colors outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring",
                  selected
                    ? "bg-sidebar-accent text-sidebar-accent-foreground shadow-sm"
                    : "text-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground",
                )}
              >
                <Icon className="size-4" aria-hidden="true" />
              </TooltipTrigger>
              <TooltipContent side="right">{label}</TooltipContent>
            </Tooltip>
          );
        })}
      </div>
    );
  }

  return (
    <div
      role="group"
      aria-label={groupLabel}
      className="flex w-full items-center gap-0.5 rounded-lg bg-muted p-0.75 text-muted-foreground"
    >
      {OPTIONS.map(({ value: view }) => {
        const selected = value === view;
        return (
          <button
            key={view}
            type="button"
            aria-pressed={selected}
            onClick={() => onValueChange(view)}
            className={cn(
              "flex h-7 flex-1 items-center justify-center rounded-md px-2 text-sm whitespace-nowrap transition-colors outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring",
              selected
                ? "bg-background font-medium text-foreground shadow-sm dark:bg-input/30"
                : "text-muted-foreground hover:text-foreground",
            )}
          >
            {labelFor(view, chatLabel, agentsLabel)}
          </button>
        );
      })}
    </div>
  );
}
