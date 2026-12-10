import { useNavigate } from "@tanstack/react-router";
import {
  CheckIcon,
  FolderIcon,
  LogOutIcon,
  MonitorIcon,
  MoonIcon,
  PlusIcon,
  SettingsIcon,
  ShieldIcon,
  SparklesIcon,
  SunIcon,
} from "lucide-react";

import { Avatar, AvatarFallback, AvatarImage } from "#/components/ui/avatar";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from "#/components/ui/dropdown-menu";
import { useTheme, type Theme } from "#/composables/use-theme";
import { useIsMobile } from "#/hooks/use-mobile";
import { useI18n } from "#/i18n";
import type { Space } from "#/services/workspaces";
import { useAuth } from "#/stores/auth";

interface UserMenuProps {
  onOpenSettings: () => void;
  onOpenAdmin?: () => void;
  /** Existing workspaces (spaces), listed in the Workspaces submenu. */
  spaces?: Space[];
  /** Currently active space id; "" means the default bucket. */
  activeSpaceId?: string;
  onSelectSpace?: (id: string) => void;
  /** Opens the space dialog (create/delete), from "New space". */
  onOpenSpaceDialog?: () => void;
}

const EMPTY_SPACES: Space[] = [];

const THEME_OPTIONS: Array<{
  value: Theme;
  icon: typeof SunIcon;
  labelKey: string;
}> = [
  { value: "light", icon: SunIcon, labelKey: "settings.themeLight" },
  { value: "dark", icon: MoonIcon, labelKey: "settings.themeDark" },
  { value: "system", icon: MonitorIcon, labelKey: "settings.themeSystem" },
];

export function UserMenu({
  onOpenSettings,
  onOpenAdmin,
  spaces = EMPTY_SPACES,
  activeSpaceId = "",
  onSelectSpace,
  onOpenSpaceDialog,
}: UserMenuProps) {
  const { session, userName, userEmail, avatarUrl, logout } = useAuth();
  const { theme, setTheme } = useTheme();
  const { t } = useI18n();
  const isMobile = useIsMobile();
  const navigate = useNavigate();

  const displayName =
    userName || (userEmail ? userEmail.split("@")[0] : "") || t("sidebar.user");
  const initial = displayName.charAt(0).toUpperCase();
  const activeSpaceLabel =
    spaces.find((space) => space.id === activeSpaceId)?.name ??
    t("sidebar.noSpace");

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <button
            type="button"
            aria-label={t("sidebar.userMenu")}
            className="group flex w-full items-center gap-2.5 rounded-md p-2 text-left transition-colors group-data-[collapsible=icon]:justify-center group-data-[collapsible=icon]:p-0 hover:bg-sidebar-accent focus-visible:ring-1 focus-visible:ring-sidebar-ring focus-visible:outline-none"
          />
        }
      >
        <Avatar className="size-8 shrink-0">
          {avatarUrl ? <AvatarImage src={avatarUrl} alt="" /> : null}
          <AvatarFallback className="text-xs">{initial}</AvatarFallback>
        </Avatar>
        <span className="min-w-0 flex-1 leading-tight group-data-[collapsible=icon]:hidden">
          <span className="block truncate text-sm font-medium">
            {displayName}
          </span>
          <span className="block truncate text-xs text-muted-foreground">
            {userEmail}
          </span>
        </span>
      </DropdownMenuTrigger>

      {/* On mobile the trigger sits at the bottom-left of the sheet, so
          "right" pushes the menu past the viewport edge (and off-click);
          open upwards instead. Desktop keeps the fly-out to the right. */}
      <DropdownMenuContent
        side={isMobile ? "top" : "right"}
        align="start"
        className="w-64"
      >
        <DropdownMenuGroup>
          <DropdownMenuLabel className="flex items-center gap-2.5 font-normal">
            <Avatar className="size-9 shrink-0">
              {avatarUrl ? <AvatarImage src={avatarUrl} alt="" /> : null}
              <AvatarFallback className="text-xs">{initial}</AvatarFallback>
            </Avatar>
            <span className="min-w-0 leading-tight">
              <span className="block truncate text-sm font-medium">
                {displayName}
              </span>
              <span className="block truncate text-xs text-muted-foreground">
                {userEmail}
              </span>
            </span>
          </DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuSeparator />

        <DropdownMenuItem onClick={onOpenSettings}>
          <SettingsIcon className="mr-2 size-4" />
          {t("sidebar.settings")}
        </DropdownMenuItem>
        {onOpenAdmin ? (
          <DropdownMenuItem onClick={onOpenAdmin}>
            <ShieldIcon className="mr-2 size-4" />
            Admin
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem onClick={() => void navigate({ to: "/skills" })}>
          <SparklesIcon className="mr-2 size-4" />
          {t("sidebar.skillsPlugins")}
        </DropdownMenuItem>
        {onSelectSpace ? (
          <DropdownMenuSub>
            <DropdownMenuSubTrigger>
              <FolderIcon className="mr-2 size-4 shrink-0" />
              <span>{t("sidebar.workspaces")}</span>
              <span className="ml-2 min-w-0 flex-1 truncate text-xs text-muted-foreground">
                {activeSpaceLabel}
              </span>
            </DropdownMenuSubTrigger>
            <DropdownMenuSubContent
              side={isMobile ? "bottom" : "right"}
              className="w-56"
            >
              {onOpenSpaceDialog ? (
                <DropdownMenuItem onClick={onOpenSpaceDialog}>
                  <PlusIcon className="mr-2 size-4" />
                  {t("sidebar.newSpace")}
                </DropdownMenuItem>
              ) : null}
              <DropdownMenuSeparator />
              <DropdownMenuItem onClick={() => onSelectSpace("")}>
                <span className="min-w-0 flex-1 truncate">
                  {t("sidebar.noSpace")}
                </span>
                {activeSpaceId === "" ? (
                  <CheckIcon className="ml-auto size-4 shrink-0" />
                ) : null}
              </DropdownMenuItem>
              {spaces.map((space) => (
                <DropdownMenuItem
                  key={space.id}
                  onClick={() => onSelectSpace(space.id)}
                >
                  <FolderIcon className="mr-2 size-4 shrink-0" />
                  <span className="min-w-0 flex-1 truncate">{space.name}</span>
                  {activeSpaceId === space.id ? (
                    <CheckIcon className="ml-auto size-4 shrink-0" />
                  ) : null}
                </DropdownMenuItem>
              ))}
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        ) : null}
        <DropdownMenuItem
          className="text-destructive focus:text-destructive"
          onClick={() => {
            void logout().then(() => navigate({ to: "/login" }));
          }}
        >
          <LogOutIcon className="mr-2 size-4" />
          {t("sidebar.logout")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />

        <div className="flex items-center justify-center gap-1 p-1.5">
          {THEME_OPTIONS.map((option) => (
            <button
              key={option.value}
              type="button"
              title={t(option.labelKey)}
              aria-label={t(option.labelKey)}
              aria-pressed={theme === option.value}
              onClick={() => setTheme(option.value)}
              className={
                theme === option.value
                  ? "flex size-8 items-center justify-center rounded-md bg-muted text-foreground shadow-sm"
                  : "flex size-8 items-center justify-center rounded-md text-muted-foreground hover:bg-muted/50 hover:text-foreground"
              }
            >
              <option.icon className="size-4" />
            </button>
          ))}
        </div>
        <span className="sr-only">{session?.user.role}</span>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
