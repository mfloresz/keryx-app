import { Link } from "@tanstack/react-router";

import { buttonVariants } from "#/components/ui/button";
import { useI18n } from "#/i18n";

export function NotFound() {
  const { t } = useI18n();
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-4 p-6 text-center">
      <h1 className="font-heading text-2xl font-semibold">
        {t("app.pageNotFound")}
      </h1>
      <p className="text-sm text-muted-foreground">
        {t("app.pageNotFoundDescription")}
      </p>
      <Link to="/" className={buttonVariants()}>
        {t("app.backToChat")}
      </Link>
    </div>
  );
}
