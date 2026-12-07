import * as React from "react";

import type { ChatAgent, PublicModelPreset } from "#/components/chat/types";
import { getAuthAdapter } from "#/services/runtime";

function buildFallbackPresets(t: (key: string) => string): PublicModelPreset[] {
  return [
    {
      preset: "fast",
      label: t("chat.presetFast"),
      description: t("chat.presetFastDesc"),
      supportsImages: true,
      supportsSearch: false,
    },
    {
      preset: "reflect",
      label: t("chat.presetReflect"),
      description: t("chat.presetReflectDesc"),
      supportsImages: false,
      supportsSearch: false,
    },
    {
      preset: "extended_context",
      label: t("chat.presetExtended"),
      description: t("chat.presetExtendedDesc"),
      supportsImages: false,
      supportsSearch: false,
    },
  ];
}

/**
 * Loads the composer's bootstrap data shared by the new-chat and chat
 * routes: model presets (with built-in fallback), agents, and whether
 * web search is globally enabled.
 */
export function useChatBootstrap(t: (key: string) => string) {
  const [presets, setPresets] = React.useState<PublicModelPreset[]>([]);
  const [agents, setAgents] = React.useState<ChatAgent[]>([]);
  const [webSearchGloballyEnabled, setWebSearchGloballyEnabled] =
    React.useState(false);

  React.useEffect(() => {
    let cancelled = false;

    void (async () => {
      try {
        const res = await fetch("/api/web-search/config");
        if (res.ok && !cancelled) {
          const data = await res.json();
          setWebSearchGloballyEnabled(data.enabled === true);
        }
      } catch {
        // Silently ignore — the toggle simply won't appear.
      }

      try {
        const res = await fetch("/api/agents", {
          headers: await (await getAuthAdapter()).getAuthorizationHeaders(),
        });
        if (res.ok && !cancelled) {
          setAgents((await res.json()) as ChatAgent[]);
        }
      } catch {
        if (!cancelled) setAgents([]);
      }

      try {
        const res = await fetch("/api/models/presets");
        if (res.ok) {
          const data = (await res.json()) as PublicModelPreset[];
          if (data.length) {
            if (!cancelled) setPresets(data);
            return;
          }
        }
      } catch {
        // Fall through to the built-in presets.
      }
      if (!cancelled) setPresets(buildFallbackPresets(t));
    })();

    return () => {
      cancelled = true;
    };
  }, [t]);

  return { presets, agents, webSearchGloballyEnabled };
}
