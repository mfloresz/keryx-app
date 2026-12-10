import { useNavigate } from "@tanstack/react-router";
import * as React from "react";
import { toast } from "sonner";

import { AuthShell } from "#/components/auth/auth-shell";
import { AppIcon } from "#/components/layout/app-icon";
import { Button } from "#/components/ui/button";
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { useI18n } from "#/i18n";
import { getAuthAdapter } from "#/services/runtime";
import { useAuth } from "#/stores/auth";

interface PasswordResetPayload {
  valid: boolean;
  email?: string;
  expiresAt?: string;
}

/** Extracts the raw token from a pasted reset link (or returns the trimmed input as-is). */
function extractToken(input: string): string {
  const trimmed = input.trim();
  const marker = "/reset-password/";
  const idx = trimmed.indexOf(marker);
  if (idx >= 0) {
    return trimmed.slice(idx + marker.length).replace(/\/+$/, "");
  }
  return trimmed;
}

/**
 * Public password-reset screen, shared by /reset-password (paste a link)
 * and /reset-password/$token (link issued by an admin). Mirrors the
 * invitation flow: validate first, then choose a new password.
 */
export function PasswordResetPage({ initialToken }: { initialToken: string }) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { setSession } = useAuth();

  const [token, setToken] = React.useState(initialToken);
  const [manualLink, setManualLink] = React.useState("");
  const [validation, setValidation] =
    React.useState<PasswordResetPayload | null>(null);
  const [password, setPassword] = React.useState("");
  const [confirmPassword, setConfirmPassword] = React.useState("");
  const [error, setError] = React.useState("");
  const [isSubmitting, setIsSubmitting] = React.useState(false);
  const [isLoading, setIsLoading] = React.useState(false);
  const [loadError, setLoadError] = React.useState("");

  React.useEffect(() => {
    if (!token) return;
    const controller = new AbortController();
    const timeoutId = setTimeout(() => controller.abort(), 15000);

    void (async () => {
      setIsLoading(true);
      setLoadError("");
      setValidation(null);
      try {
        const response = await fetch("/api/auth/password-reset/validate", {
          method: "POST",
          headers: { "content-type": "application/json" },
          body: JSON.stringify({ token }),
          signal: controller.signal,
        });
        if (!response.ok) {
          const payload = await response.json().catch(() => null);
          throw new Error(
            typeof payload?.message === "string"
              ? payload.message
              : t("auth.passwordReset.loadError"),
          );
        }
        setValidation((await response.json()) as PasswordResetPayload);
      } catch (err) {
        if (err instanceof DOMException && err.name === "AbortError") {
          setLoadError(t("auth.passwordReset.requestTimedOut"));
        } else {
          setLoadError(
            err instanceof Error
              ? err.message
              : t("auth.passwordReset.loadError"),
          );
        }
      } finally {
        clearTimeout(timeoutId);
        setIsLoading(false);
      }
    })();

    return () => controller.abort();
  }, [token, t]);

  function resetToManual() {
    setToken("");
    setValidation(null);
    setPassword("");
    setConfirmPassword("");
    setError("");
    setLoadError("");
  }

  function handleValidateManual() {
    if (isSubmitting) return;
    setError("");
    const extracted = extractToken(manualLink);
    if (!extracted) {
      setError(t("auth.passwordReset.linkRequired"));
      return;
    }
    setToken(extracted);
  }

  async function handleAccept() {
    if (isSubmitting) return;
    setError("");

    if (!password.trim()) {
      setError(t("auth.passwordReset.passwordRequired"));
      return;
    }
    if (!confirmPassword.trim()) {
      setError(t("auth.passwordReset.confirmPasswordRequired"));
      return;
    }
    if (password.length < 8) {
      setError(t("auth.passwordReset.passwordMinLength"));
      return;
    }
    if (password !== confirmPassword) {
      setError(t("auth.passwordReset.passwordsDoNotMatch"));
      return;
    }

    setIsSubmitting(true);
    try {
      const response = await fetch("/api/auth/password-reset/accept", {
        method: "POST",
        headers: { "content-type": "application/json" },
        body: JSON.stringify({ token, password }),
      });
      const payload = await response.json().catch(() => null);
      if (!response.ok) {
        throw new Error(
          typeof payload?.message === "string"
            ? payload.message
            : t("auth.passwordReset.error"),
        );
      }

      // The server revoked every session token, including any local one:
      // drop the local session (adapter cache included) so the redirect
      // to /login is not bounced back to / by the route guard.
      const auth = await getAuthAdapter();
      await auth.logout();
      setSession(null);
      toast.success(t("auth.passwordReset.success"));
      void navigate({ to: "/login" });
    } catch (err) {
      setError(
        err instanceof Error ? err.message : t("auth.passwordReset.error"),
      );
    } finally {
      setIsSubmitting(false);
    }
  }

  return (
    <AuthShell
      imageAlt={t("auth.login.heroAlt")}
      imageSrc="/auth/login-hero.webp"
    >
      <div className="space-y-7">
        <div className="space-y-2 text-center md:text-left">
          <div className="flex items-center justify-center gap-2.5 md:justify-start">
            <AppIcon className="size-8" />
            <p className="text-xs font-semibold tracking-[0.32em] text-muted-foreground uppercase">
              Keryx
            </p>
          </div>
          <h1 className="font-heading text-2xl font-semibold tracking-tight">
            {t("auth.passwordReset.title")}
          </h1>
          <p className="text-sm text-muted-foreground">
            {t("auth.passwordReset.subtitle")}
          </p>
        </div>

        {!token ? (
          <div className="space-y-4">
            <div className="space-y-2 rounded-lg border bg-muted/40 p-4">
              <p className="text-sm font-medium">
                {t("auth.passwordReset.manualTitle")}
              </p>
              <ol className="list-decimal space-y-1 pl-5 text-sm text-muted-foreground">
                <li>{t("auth.passwordReset.manualStep1")}</li>
                <li>{t("auth.passwordReset.manualStep2")}</li>
                <li>{t("auth.passwordReset.manualStep3")}</li>
              </ol>
            </div>

            {error ? (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            ) : null}

            <div className="space-y-2">
              <Label htmlFor="reset-link">
                {t("auth.passwordReset.linkLabel")}
              </Label>
              <Input
                id="reset-link"
                value={manualLink}
                placeholder={t("auth.passwordReset.linkPlaceholder")}
                onChange={(event) => setManualLink(event.target.value)}
                onKeyDown={(event) => {
                  if (event.key === "Enter") {
                    event.preventDefault();
                    handleValidateManual();
                  }
                }}
              />
            </div>

            <Button
              type="button"
              className="w-full"
              disabled={isSubmitting}
              onClick={handleValidateManual}
            >
              {t("auth.passwordReset.validateButton")}
            </Button>
          </div>
        ) : isLoading ? (
          <p className="text-sm text-muted-foreground">{t("app.loading")}</p>
        ) : loadError ? (
          <p role="alert" className="text-sm text-destructive">
            {loadError}
          </p>
        ) : validation && !validation.valid ? (
          <div className="space-y-4">
            <p role="alert" className="text-sm text-destructive">
              {t("auth.passwordReset.invalidLink")}
            </p>
            <p className="text-sm text-muted-foreground">
              {t("auth.passwordReset.invalidHint")}
            </p>
            <Button
              type="button"
              variant="outline"
              className="w-full"
              onClick={resetToManual}
            >
              {t("auth.passwordReset.useAnotherLink")}
            </Button>
          </div>
        ) : (
          <form
            onSubmit={(event) => {
              event.preventDefault();
              void handleAccept();
            }}
            className="space-y-4"
          >
            {validation?.email ? (
              <p className="text-sm">
                {t("auth.passwordReset.emailLine", {
                  email: validation.email,
                })}
              </p>
            ) : null}
            <p className="text-sm text-muted-foreground">
              {t("auth.passwordReset.sessionsWarning")}
            </p>

            {error ? (
              <p role="alert" className="text-sm text-destructive">
                {error}
              </p>
            ) : null}

            <div className="space-y-2">
              <Label htmlFor="reset-password">
                {t("auth.passwordReset.password")}
              </Label>
              <Input
                id="reset-password"
                type="password"
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                autoComplete="new-password"
              />
            </div>

            <div className="space-y-2">
              <Label htmlFor="reset-confirm-password">
                {t("auth.passwordReset.confirmPassword")}
              </Label>
              <Input
                id="reset-confirm-password"
                type="password"
                value={confirmPassword}
                onChange={(event) => setConfirmPassword(event.target.value)}
                autoComplete="new-password"
              />
            </div>

            <Button type="submit" className="w-full" disabled={isSubmitting}>
              {isSubmitting
                ? t("app.loading")
                : t("auth.passwordReset.submitButton")}
            </Button>
          </form>
        )}

        <div className="text-center md:text-left">
          <Button
            type="button"
            variant="link"
            className="h-auto p-0 text-sm"
            onClick={() => void navigate({ to: "/login" })}
          >
            {t("auth.passwordReset.backToLogin")}
          </Button>
        </div>
      </div>
    </AuthShell>
  );
}
