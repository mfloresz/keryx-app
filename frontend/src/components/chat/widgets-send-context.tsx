import * as React from "react";

/**
 * Sends a Generative Markdown reader's message (a `send("…")` action) to the
 * model. Null where there is no host to send to (a shared chat, an artifact
 * preview), so reader actions are simply dropped there.
 */
export type WidgetsSend = (text: string) => void;

const WidgetsSendContext = React.createContext<WidgetsSend | null>(null);

/** Provides the host's send handler to the replies rendered under it. */
export const WidgetsSendProvider = WidgetsSendContext.Provider;

/** The reader-action send handler, or null when there is no host. */
export function useWidgetsSend(): WidgetsSend | null {
  return React.useContext(WidgetsSendContext);
}
