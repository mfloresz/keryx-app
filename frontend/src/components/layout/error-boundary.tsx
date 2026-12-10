import type { ErrorComponentProps } from "@tanstack/react-router";
import { AlertTriangleIcon } from "lucide-react";

import { Button } from "#/components/ui/button";
import { useI18n } from "#/i18n";

export function ErrorBoundary({ error }: ErrorComponentProps) {
  const { t } = useI18n();
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-4 p-6 text-center">
      <AlertTriangleIcon className="size-8 text-destructive" aria-hidden />
      <h1 className="font-heading text-xl font-semibold">
        {t("app.somethingWentWrong")}
      </h1>
      <p className="max-w-md text-sm text-muted-foreground">
        {typeof error === "object" && error && "message" in error
          ? String((error as { message: unknown }).message)
          : t("app.unknownError")}
      </p>
      <Button onClick={() => window.location.reload()}>{t("app.reload")}</Button>
    </div>
  );
}
