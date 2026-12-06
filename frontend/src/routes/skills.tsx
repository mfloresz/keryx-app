import { createFileRoute } from "@tanstack/react-router";

import { CapabilitiesPage } from "#/components/capabilities/capabilities-page";

export const Route = createFileRoute("/skills")({
  component: CapabilitiesPage,
});
