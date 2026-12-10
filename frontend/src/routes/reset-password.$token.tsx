import { createFileRoute } from "@tanstack/react-router";

import { PasswordResetPage } from "#/components/auth/password-reset-page";

export const Route = createFileRoute("/reset-password/$token")({
  component: ResetPasswordTokenPage,
});

function ResetPasswordTokenPage() {
  const { token } = Route.useParams();
  return <PasswordResetPage initialToken={token} />;
}
