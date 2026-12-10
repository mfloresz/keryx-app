import { createFileRoute } from "@tanstack/react-router";

import { PasswordResetPage } from "#/components/auth/password-reset-page";

export const Route = createFileRoute("/reset-password/")({
  component: ResetPasswordIndexPage,
});

function ResetPasswordIndexPage() {
  return <PasswordResetPage initialToken="" />;
}
