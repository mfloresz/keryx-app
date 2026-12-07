/** Which sidebar panel is shown: the chat history or the agents roster. */
export type SidebarView = "chat" | "agents";

const SIDEBAR_VIEW_KEY = "keryx-sidebar-view";

function isSidebarView(value: unknown): value is SidebarView {
  return value === "chat" || value === "agents";
}

/** Last view the user picked, or null when none was stored yet. */
export function getStoredSidebarView(): SidebarView | null {
  try {
    const stored = localStorage.getItem(SIDEBAR_VIEW_KEY);
    return isSidebarView(stored) ? stored : null;
  } catch {
    return null;
  }
}

export function storeSidebarView(view: SidebarView): void {
  try {
    localStorage.setItem(SIDEBAR_VIEW_KEY, view);
  } catch {
    // Storage unavailable; the toggle simply will not persist.
  }
}

/**
 * Initial view on first load: the stored choice wins, otherwise the
 * agents panel opens on agent routes and the chats panel elsewhere.
 */
export function resolveInitialSidebarView(pathname: string): SidebarView {
  const stored = getStoredSidebarView();
  if (stored) return stored;
  return pathname.startsWith("/agents") ? "agents" : "chat";
}

/**
 * Destination when the user switches views: the selector is a mode switch,
 * so it also moves the main view — Chat goes to a fresh generic chat and
 * Agents to the agents page. Re-selecting the active view is a no-op.
 */
export function getSidebarViewDestination(
  current: SidebarView,
  next: SidebarView,
): "/" | "/agents" | null {
  if (next === current) return null;
  return next === "agents" ? "/agents" : "/";
}
