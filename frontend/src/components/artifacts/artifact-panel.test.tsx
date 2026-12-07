import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ArtifactPanel } from "#/components/artifacts/artifact-panel";
import { I18nProvider } from "#/i18n";
import { ArtifactProvider, useArtifactStore } from "#/stores/artifact";
import type { ModelArtifact } from "#/utils/html-artifacts";

vi.mock("#/services/artifact-service", () => ({
  fetchChatArtifact: async (
    _chatId: string,
    artifactId: string,
    version?: number,
  ) => ({
    artifactId,
    title: "Second page",
    type: "html" as const,
    version: version ?? 2,
    content: "<p>second</p>",
    createdAt: "",
  }),
  publishArtifact: async () => ({
    token: "tok",
    url: "https://example.com/preview",
  }),
}));

const first: ModelArtifact = {
  key: "art_1",
  artifactId: "art_1",
  title: "First page",
  type: "html",
  version: 1,
};
const second: ModelArtifact = {
  key: "art_2",
  artifactId: "art_2",
  title: "Second page",
  type: "html",
  version: 2,
};

function Seed() {
  const { syncItems, openModelArtifact } = useArtifactStore();
  return (
    <button
      onClick={() => {
        syncItems([], [first, second]);
        openModelArtifact(second);
      }}
    >
      seed artifacts
    </button>
  );
}

describe("ArtifactPanel", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("shows one selector per axis and no duplicated header buttons", async () => {
    const user = userEvent.setup();
    // The panel verifies the published preview URL answers before
    // mounting the iframe.
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => new Response(null, { status: 200 })),
    );
    const { container } = render(
      <I18nProvider>
        <ArtifactProvider>
          <Seed />
          <ArtifactPanel chatId="chat_1" />
        </ArtifactProvider>
      </I18nProvider>,
    );

    await user.click(screen.getByRole("button", { name: "seed artifacts" }));

    // Two artifacts (title selector) and two versions of the active one
    // (version selector): exactly one control per axis, no chevron pagers
    // in front of them and no "n / m" counters.
    expect(
      container.querySelectorAll("[data-slot=select-trigger]"),
    ).toHaveLength(2);
    expect(screen.getByLabelText("Artifact version")).toBeInTheDocument();
    expect(container.textContent).not.toContain("v2 / 2");
    expect(
      screen.queryByRole("button", { name: "Previous artifact" }),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: "Next artifact" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Previous version" }),
    ).toBeNull();
    expect(screen.queryByRole("button", { name: "Next version" })).toBeNull();

    // The Preview/Code tabs own the view toggle: the header must not repeat
    // it as an icon-only Code button.
    expect(screen.getAllByRole("button", { name: "Code" })).toHaveLength(1);

    // The remaining header actions stay.
    expect(
      screen.getByRole("button", { name: "Download HTML" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Close" })).toBeInTheDocument();
  });

  it("shows the publish error with retry when the preview URL never answers", async () => {
    const user = userEvent.setup();
    // Verification GET fails (404): the token died server-side (restart /
    // TTL), so the panel must surface the retryable error instead of
    // mounting a dead iframe.
    const fetchMock = vi.fn(async () => new Response(null, { status: 404 }));
    vi.stubGlobal("fetch", fetchMock);
    render(
      <I18nProvider>
        <ArtifactProvider>
          <Seed />
          <ArtifactPanel chatId="chat_1" />
        </ArtifactProvider>
      </I18nProvider>,
    );

    await user.click(screen.getByRole("button", { name: "seed artifacts" }));

    await waitFor(() =>
      expect(
        screen.getByText("Could not publish the preview."),
      ).toBeInTheDocument(),
    );
    // One initial publish + one republish, each verified once.
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
