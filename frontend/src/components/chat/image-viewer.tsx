import { DownloadIcon, XIcon } from "lucide-react";
import * as React from "react";
import { createPortal } from "react-dom";

import { useI18n } from "#/i18n";
import {
  ensureAttachmentResolved,
  isBackendAttachmentUrl,
  onAttachmentResolved,
  resolvedAttachmentUrl,
} from "#/utils/attachment-url";

/**
 * Downloads an image to the user's device. Remote images are fetched into a
 * blob so the `download` filename applies cross-origin; when the fetch is
 * blocked (CORS) it falls back to opening the image in a new tab.
 */
export async function downloadImage(src: string, alt?: string): Promise<void> {
  try {
    const resp = await fetch(src);
    if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
    const blob = await resp.blob();
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = imageFilename(src, alt, blob.type);
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  } catch {
    window.open(src, "_blank", "noopener,noreferrer");
  }
}

function imageFilename(src: string, alt?: string, mime?: string): string {
  try {
    const parsed = new URL(src, window.location.href);
    const segment = parsed.pathname.split("/").filter(Boolean).pop();
    if (segment && /\.[a-z0-9]{2,5}$/i.test(segment)) {
      return decodeURIComponent(segment);
    }
  } catch {
    // Fall through to the alt-derived name.
  }
  const ext = mime?.includes("jpeg")
    ? ".jpg"
    : mime?.includes("png")
      ? ".png"
      : mime?.includes("webp")
        ? ".webp"
        : mime?.includes("svg")
          ? ".svg"
          : ".png";
  const slug = (alt ?? "")
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, "-")
    .replace(/^-+|-+$/g, "");
  return `${slug || "image"}${ext}`;
}

const overlayButtonClass =
  "flex size-9 shrink-0 items-center justify-center rounded-full bg-black/60 text-white backdrop-blur transition-colors hover:bg-black/80 focus-visible:opacity-100";

/**
 * Markdown `<img>` override for chat replies (e.g. images generated through
 * MCP tools). Clicking opens a full-screen viewer (click the image inside
 * to toggle zoom, Escape/backdrop to close); the download button pinned to
 * the bottom-right corner downloads without opening the viewer.
 */
export function ChatImage(
  props: React.ComponentProps<"img"> & { node?: unknown },
) {
  const { node: _node, src, alt, title, className, ...rest } = props;
  const { t } = useI18n();
  const [open, setOpen] = React.useState(false);
  const [zoomed, setZoomed] = React.useState(false);
  // Backend attachment URLs (/api/attachments/…) need the auth header, which
  // <img> cannot send: resolve them to object URLs (MCP-generated images are
  // persisted there server-side). External URLs render directly.
  const [resolvedSrc, setResolvedSrc] = React.useState<string | undefined>(() =>
    resolvedAttachmentUrl(src),
  );
  React.useEffect(() => {
    if (!isBackendAttachmentUrl(src)) return;
    ensureAttachmentResolved(src);
    setResolvedSrc(resolvedAttachmentUrl(src));
    return onAttachmentResolved(src as string, () =>
      setResolvedSrc(resolvedAttachmentUrl(src)),
    );
  }, [src]);

  React.useEffect(() => {
    if (!open) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setOpen(false);
    };
    window.addEventListener("keydown", onKey);
    const previousOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    return () => {
      window.removeEventListener("keydown", onKey);
      document.body.style.overflow = previousOverflow;
    };
  }, [open]);

  if (typeof src !== "string" || !src) return null;
  const imgAlt = alt ?? "";
  const displaySrc = isBackendAttachmentUrl(src) ? resolvedSrc : src;
  if (isBackendAttachmentUrl(src) && !displaySrc) {
    return (
      <span
        aria-hidden="true"
        className="my-2 block h-32 w-48 max-w-full animate-pulse rounded-lg bg-muted"
      />
    );
  }

  return (
    <>
      <span className="group/chat-image relative my-2 block w-fit max-w-full">
        <img
          {...rest}
          src={displaySrc}
          alt={imgAlt}
          loading={rest.loading ?? "lazy"}
          onClick={(event) => {
            event.preventDefault();
            setZoomed(false);
            setOpen(true);
          }}
          className={`h-auto max-w-full cursor-zoom-in rounded-lg ${className ?? ""}`}
        />
        <button
          type="button"
          aria-label={t("chat.image.download")}
          title={t("chat.image.download")}
          onClick={(event) => {
            event.preventDefault();
            event.stopPropagation();
            void downloadImage(displaySrc as string, imgAlt);
          }}
          className={`absolute right-2 bottom-2 opacity-100 transition-opacity hover:bg-black/80 focus-visible:opacity-100 sm:opacity-0 sm:group-hover/chat-image:opacity-100 ${overlayButtonClass}`}
        >
          <DownloadIcon className="size-4" />
        </button>
      </span>
      {open
        ? createPortal(
            <div
              role="dialog"
              aria-modal="true"
              aria-label={title || imgAlt || t("chat.image.preview")}
              className="fixed inset-0 z-50 flex flex-col items-center justify-center gap-3 bg-black/85 p-4"
              onClick={() => setOpen(false)}
            >
              <div
                className="absolute top-3 right-3 flex gap-2"
                onClick={(event) => event.stopPropagation()}
              >
                <button
                  type="button"
                  aria-label={t("chat.image.download")}
                  title={t("chat.image.download")}
                  className={overlayButtonClass}
                  onClick={() =>
                    void downloadImage(displaySrc as string, imgAlt)
                  }
                >
                  <DownloadIcon className="size-4" />
                </button>
                <button
                  type="button"
                  aria-label={t("chat.image.close")}
                  title={t("chat.image.close")}
                  className={overlayButtonClass}
                  onClick={() => setOpen(false)}
                >
                  <XIcon className="size-4" />
                </button>
              </div>
              <div
                className="max-h-full max-w-full overflow-auto"
                onClick={(event) => event.stopPropagation()}
              >
                <img
                  src={displaySrc}
                  alt={imgAlt}
                  onClick={() => setZoomed((z) => !z)}
                  className={
                    zoomed
                      ? "max-w-none cursor-zoom-out rounded-lg"
                      : "max-h-[85vh] w-auto max-w-[94vw] cursor-zoom-in rounded-lg object-contain"
                  }
                />
              </div>
              {title ? (
                <p className="max-w-2xl text-center text-sm text-white/80">
                  {title}
                </p>
              ) : null}
            </div>,
            document.body,
          )
        : null}
    </>
  );
}
