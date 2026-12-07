import { cn } from "#/lib/utils";

/**
 * Keryx app icon (public/app.svg, also the favicon). Decorative wherever
 * the adjacent "Keryx" wordmark already names the app, so it is hidden
 * from assistive tech.
 */
export function AppIcon({ className }: { className?: string }) {
  return (
    <img
      src="/app.svg"
      alt=""
      aria-hidden="true"
      draggable={false}
      className={cn("shrink-0", className)}
    />
  );
}
