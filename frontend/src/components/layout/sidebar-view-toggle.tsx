/* oxlint-disable jsx-a11y/prefer-tag-over-role -- the toggle groups view
   buttons outside any form, so a fieldset would misrepresent it; the div
   carries the group role explicitly. */
import { cn } from "cn";

import type { SidebarView } from "#/components/layout/sidebar-view";

interface SidebarViewToggleProps {
  value: SidebarView;
  onValueChange: (view: SidebarView) => void;
  chatLabel: string;
  agentsLabel: string;
  groupLabel: string;
}

function labelFor(view: SidebarView, chatLabel: string, agentsLabel: string) {
  return view === "chat" ? chatLabel : agentsLabel;
}

const OPTIONS = ["chat", "agents"] as const;

/**
 * Segmented Chat | Agents switch pinned to the top of the sidebar. It is a
 * view-mode toggle (not page navigation), so each option is a native button
 * carrying aria-pressed, and the selected segment also differs by shape
 * (raised pill), never by colour alone. The collapsed (icon) sidebar hides
 * it entirely — there is no room to switch views at icon width.
 */
export function SidebarViewToggle({
  value,
  onValueChange,
  chatLabel,
  agentsLabel,
  groupLabel,
}: SidebarViewToggleProps) {
  return (
    <div
      role="group"
      aria-label={groupLabel}
      className="flex w-full items-center gap-0.5 rounded-lg bg-muted p-0.75 text-muted-foreground"
    >
      {OPTIONS.map((view) => {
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
