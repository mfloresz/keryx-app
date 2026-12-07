import { cn } from "cn";
/* oxlint-disable jsx-a11y/prefer-tag-over-role -- ARIA combobox pattern:
   focus stays in the textarea while the options are virtual (pointed to by
   aria-activedescendant), so native select/option elements cannot be used. */
import { CheckIcon, SparklesIcon } from "lucide-react";
import * as React from "react";

import { Badge } from "#/components/ui/badge";
import { useI18n } from "#/i18n";
import type { SkillInfo } from "#/services/skills";

export interface SkillSlashPickerProps {
  /** Listbox id; option ids are `${id}-option-${index}`. */
  id: string;
  /** Skills matching the current query (already filtered). */
  skills: SkillInfo[];
  /** The query typed after `/`, for the empty state. */
  query: string;
  /** Index of the highlighted option. */
  activeIndex: number;
  /** Names of the skills already pinned for the next message. */
  pinnedSkills: string[];
  onSelect: (skill: SkillInfo) => void;
  onActiveChange: (index: number) => void;
}

/**
 * Floating listbox rendered above the composer while the user types a
 * `/skill` trigger. Keyboard navigation is owned by the textarea (the focus
 * never leaves it); the highlighted option is exposed through
 * `aria-activedescendant`.
 */
export function SkillSlashPicker({
  id,
  skills,
  query,
  activeIndex,
  pinnedSkills,
  onSelect,
  onActiveChange,
}: SkillSlashPickerProps) {
  const { t } = useI18n();
  const optionRefs = React.useRef<Array<HTMLDivElement | null>>([]);

  React.useEffect(() => {
    optionRefs.current[activeIndex]?.scrollIntoView?.({ block: "nearest" });
  }, [activeIndex]);

  return (
    <div
      id={id}
      role="listbox"
      aria-label={t("chat.skills.menuLabel")}
      className="max-h-80 overflow-y-auto rounded-xl border bg-popover p-1 text-popover-foreground shadow-lg"
    >
      {skills.length === 0 ? (
        <p className="px-3 py-6 text-center text-sm text-muted-foreground">
          {t("chat.skills.noMatches", { query })}
        </p>
      ) : (
        skills.map((skill, index) => {
          const pinned = pinnedSkills.includes(skill.name);
          return (
            <div
              key={skill.name}
              ref={(el) => {
                optionRefs.current[index] = el;
              }}
              id={`${id}-option-${index}`}
              role="option"
              tabIndex={-1}
              aria-selected={index === activeIndex}
              className={cn(
                "flex cursor-pointer items-center gap-2 rounded-md px-2 py-1.5 text-sm select-none",
                index === activeIndex && "bg-muted",
              )}
              onMouseEnter={() => onActiveChange(index)}
              onMouseDown={(event) => {
                // Keep the caret (and the picker state) in the textarea.
                event.preventDefault();
                onSelect(skill);
              }}
            >
              <SparklesIcon className="size-4 shrink-0 text-muted-foreground" />
              <span className="min-w-0 truncate font-medium">
                /{skill.name}
              </span>
              {skill.description ? (
                <span className="min-w-0 flex-1 truncate text-muted-foreground">
                  {skill.description}
                </span>
              ) : null}
              {pinned ? <CheckIcon className="size-4 shrink-0" /> : null}
              <Badge variant="secondary" className="ms-auto shrink-0">
                {t("chat.skills.badge")}
              </Badge>
            </div>
          );
        })
      )}
    </div>
  );
}
