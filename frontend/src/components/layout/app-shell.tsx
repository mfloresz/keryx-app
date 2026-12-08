import { useNavigate, useRouterState } from "@tanstack/react-router";
import * as React from "react";

import { AppSidebar } from "#/components/layout/app-sidebar";
import { MobileHeader } from "#/components/layout/mobile-header";
import {
  SidebarInset,
  SidebarProvider,
  SidebarTrigger,
} from "#/components/ui/sidebar";
import { TooltipProvider } from "#/components/ui/tooltip";
import { useAuth } from "#/stores/auth";
import { useChatStore } from "#/stores/chat";

export function AppShell({ children }: { children: React.ReactNode }) {
  const { session, isLoading, loadSession } = useAuth();
  const { fetchChats } = useChatStore();
  const routerState = useRouterState();
  const pathname = routerState.location.pathname;
  const navigate = useNavigate();

  // Public routes (login, invite, shared chats) render without the app chrome.
  const isPublic =
    pathname === "/login" ||
    pathname.startsWith("/invite/") ||
    pathname.startsWith("/share/");

  // The router guard already resolved the session, but the auth store owns
  // it for the rest of the app — load it once on mount.
  const bootstrapped = React.useRef(false);
  React.useEffect(() => {
    if (bootstrapped.current) return;
    bootstrapped.current = true;
    void loadSession();
  }, [loadSession]);

  // Self-heal a desync between the router guard and the auth store. The
  // guard reads the session through the adapter cache while this shell
  // reads the store copy, and the mount-time loadSession() above never
  // runs again — so if a stale session lets the guard commit a private
  // route while the store has none (e.g. a session fetch that resolved
  // after logout), the shell would show "Loading…" forever. Re-check the
  // session once per pathname, then bounce to /login (once per pathname,
  // so a misbehaving guard cannot loop us) instead of deadlocking.
  const sessionRecheckedFor = React.useRef<string | null>(null);
  const loginBounceFor = React.useRef<string | null>(null);
  React.useEffect(() => {
    if (isPublic) return;
    if (session) {
      sessionRecheckedFor.current = null;
      loginBounceFor.current = null;
      return;
    }
    if (isLoading) return;
    if (sessionRecheckedFor.current !== pathname) {
      sessionRecheckedFor.current = pathname;
      void loadSession();
      return;
    }
    if (loginBounceFor.current !== pathname) {
      loginBounceFor.current = pathname;
      void navigate({ to: "/login", replace: true });
    }
  }, [isPublic, session, isLoading, loadSession, navigate, pathname]);

  const chatsLoaded = React.useRef(false);
  React.useEffect(() => {
    if (isPublic || chatsLoaded.current) return;
    if (!session) return;
    chatsLoaded.current = true;
    void fetchChats();
  }, [session, isPublic, fetchChats]);

  if (isPublic) {
    return <>{children}</>;
  }

  if (isLoading || !session) {
    return (
      <div className="flex min-h-svh items-center justify-center">
        <p className="text-sm text-muted-foreground">Loading…</p>
      </div>
    );
  }

  return (
    <TooltipProvider>
      <SidebarProvider>
        <AppSidebar />
        {/* The inset is a fixed-height column: the chat thread scrolls inside
            it and the composer stays pinned to the bottom of the viewport.
            Without the height cap, the message scroller grows with its
            content and pushes the composer off screen. */}
        <SidebarInset className="h-svh min-w-0 overflow-hidden">
          <MobileHeader />
          {children}
        </SidebarInset>
      </SidebarProvider>
    </TooltipProvider>
  );
}

export { SidebarTrigger };
