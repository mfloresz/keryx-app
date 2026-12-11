import { createFileRoute, useNavigate } from "@tanstack/react-router";
import * as React from "react";

import { AuthShell } from "#/components/auth/auth-shell";
import { AppIcon } from "#/components/layout/app-icon";
import { Button } from "#/components/ui/button";
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { useI18n } from "#/i18n";
import { getAuthAdapter } from "#/services/runtime";
import { useAuth } from "#/stores/auth";

export const Route = createFileRoute("/login")({
  component: LoginPage,
});

function LoginPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { setSession } = useAuth();

  const [needsSetup, setNeedsSetup] = React.useState(false);
  const [email, setEmail] = React.useState("");
  const [name, setName] = React.useState("");
  const [password, setPassword] = React.useState("");
  const [confirmPassword, setConfirmPassword] = React.useState("");
  const [setupToken, setSetupToken] = React.useState("");
  const [isSubmitting, setIsSubmitting] = React.useState(false);
  const [error, setError] = React.useState("");
  const [fieldErrors, setFieldErrors] = React.useState<{
    email?: string;
    password?: string;
    confirmPassword?: string;
    setupToken?: string;
  }>({});

  React.useEffect(() => {
    void (async () => {
      const auth = await getAuthAdapter();
      setNeedsSetup(await auth.getSetupStatus());
    })();
  }, []);

  function validate(): boolean {
    const errors: typeof fieldErrors = {};
    const trimmed = email.trim();

    if (!trimmed) {
      errors.email = t("auth.validation.emailRequired");
    } else if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(trimmed)) {
      errors.email = t("auth.validation.emailInvalid");
    }

    if (!password) {
      errors.password = t("auth.validation.passwordRequired");
    } else if (needsSetup) {
      if (password.length < 8) {
        errors.password = t("auth.setup.passwordMinLength");
      } else if (password !== confirmPassword) {
        errors.confirmPassword = t("auth.setup.passwordsDoNotMatch");
      }
    }

    if (needsSetup && !setupToken.trim()) {
      errors.setupToken = t("auth.setup.setupTokenRequired");
    }

    setFieldErrors(errors);
    return Object.keys(errors).length === 0;
  }

  async function handleSubmit() {
    if (isSubmitting) return;
    if (!validate()) return;

    setIsSubmitting(true);
    setError("");

    try {
      const auth = await getAuthAdapter();
      const session = needsSetup
        ? await auth.register(
            email.trim(),
            password,
            name.trim(),
            setupToken.trim(),
          )
        : await auth.login(email.trim(), password);
      setSession(session);
      void navigate({ to: "/" });
    } catch (err) {
      setError(
        err instanceof Error
          ? err.message
          : t(needsSetup ? "auth.setup.error" : "auth.login.error"),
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
      <form
        onSubmit={(event) => {
          event.preventDefault();
          void handleSubmit();
        }}
        className={needsSetup ? "space-y-3" : "space-y-7"}
      >
        <div className="space-y-2 text-center md:text-left">
          <div className="flex items-center justify-center gap-2.5 md:justify-start">
            <AppIcon className="size-8" />
            <p className="text-xs font-semibold tracking-[0.32em] text-muted-foreground uppercase">
              Keryx
            </p>
          </div>
          <h1 className="font-heading text-2xl font-semibold tracking-tight">
            {needsSetup ? t("auth.setup.title") : t("auth.login.welcome")}
          </h1>
          <p className="text-sm text-muted-foreground">
            {needsSetup
              ? t("auth.setup.subtitle", { appName: "Keryx" })
              : t("auth.login.subtitle", { appName: "Keryx" })}
          </p>
        </div>

        {error ? (
          <p role="alert" className="text-sm text-destructive">
            {error}
          </p>
        ) : null}

        {needsSetup ? (
          <div className="space-y-2">
            <Label htmlFor="login-name">{t("auth.setup.name")}</Label>
            <Input
              id="login-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              autoComplete="name"
            />
          </div>
        ) : null}

        <div className="space-y-2">
          <Label htmlFor="login-email">{t("auth.login.email")}</Label>
          <Input
            id="login-email"
            type="email"
            value={email}
            onChange={(event) => setEmail(event.target.value)}
            autoComplete="email"
            aria-invalid={Boolean(fieldErrors.email)}
          />
          {fieldErrors.email ? (
            <p className="text-xs text-destructive">{fieldErrors.email}</p>
          ) : null}
        </div>

        <div className="space-y-2">
          <Label htmlFor="login-password">{t("auth.login.password")}</Label>
          <Input
            id="login-password"
            type="password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            autoComplete={needsSetup ? "new-password" : "current-password"}
            minLength={needsSetup ? 8 : 1}
            aria-invalid={Boolean(fieldErrors.password)}
          />
          {fieldErrors.password ? (
            <p className="text-xs text-destructive">{fieldErrors.password}</p>
          ) : null}
        </div>

        {needsSetup ? (
          <div className="space-y-2">
            <Label htmlFor="login-confirm-password">
              {t("auth.setup.confirmPassword")}
            </Label>
            <Input
              id="login-confirm-password"
              type="password"
              value={confirmPassword}
              onChange={(event) => setConfirmPassword(event.target.value)}
              autoComplete="new-password"
              aria-invalid={Boolean(fieldErrors.confirmPassword)}
            />
            {fieldErrors.confirmPassword ? (
              <p className="text-xs text-destructive">
                {fieldErrors.confirmPassword}
              </p>
            ) : null}
          </div>
        ) : null}

        {needsSetup ? (
          <div className="space-y-2">
            <Label htmlFor="login-setup-token">
              {t("auth.setup.setupToken")}
            </Label>
            <Input
              id="login-setup-token"
              type="password"
              value={setupToken}
              onChange={(event) => setSetupToken(event.target.value)}
              autoComplete="off"
              aria-invalid={Boolean(fieldErrors.setupToken)}
            />
            <p className="text-xs text-muted-foreground">
              {t("auth.setup.setupTokenHint")}
            </p>
            {fieldErrors.setupToken ? (
              <p className="text-xs text-destructive">
                {fieldErrors.setupToken}
              </p>
            ) : null}
          </div>
        ) : null}

        <Button type="submit" className="w-full" disabled={isSubmitting}>
          {isSubmitting
            ? needsSetup
              ? t("auth.setup.creatingAccount")
              : t("auth.login.signingIn")
            : needsSetup
              ? t("auth.setup.button")
              : t("auth.login.button")}
        </Button>
      </form>
    </AuthShell>
  );
}
