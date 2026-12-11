import { PlugIcon } from "lucide-react";
import * as React from "react";

/**
 * Brand icon for an MCP server: the favicon the backend fetched from the
 * server URL's origin (`iconUrl`), falling back to a generic plug glyph
 * when there is none (stdio, localhost, a site with no favicon, or a
 * broken/unauthorized image). Shared by the plugins gallery, the chat
 * composer's pinned-plugin chips, and tool-call steps in the transcript.
 */
export function McpServerIcon({
  url,
  className = "size-4",
}: {
  url?: string;
  className?: string;
}) {
  const [failed, setFailed] = React.useState(false);
  if (!url || failed) {
    return <PlugIcon className={`${className} text-muted-foreground`} />;
  }
  return (
    <img
      src={url}
      alt=""
      className={`${className} object-contain`}
      onError={() => setFailed(true)}
    />
  );
}
