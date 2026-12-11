import * as React from "react";
import { PlusIcon, XIcon } from "lucide-react";
import { toast } from "sonner";

import { Button } from "#/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "#/components/ui/dialog";
import { Input } from "#/components/ui/input";
import { Label } from "#/components/ui/label";
import { Switch } from "#/components/ui/switch";
import { useI18n } from "#/i18n";
import {
  getAgentDefaults,
  setAgentDefaults,
  type AutomationTemplate,
} from "#/services/agent-defaults";
import { listSkills, type SkillInfo } from "#/services/skills";
import { getAuthAdapter } from "#/services/runtime";
import { cn } from "cn";

interface PresetOption {
  preset: string;
  label: string;
}

/** Defaults applied to every newly created agent: panel skills (by ID),
 * a model pin, and routine templates. */
export function AgentDefaultsDialog({
  open,
  onOpenChange,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useI18n();
  const [skillIds, setSkillIds] = React.useState<string[]>([]);
  const [panelSkills, setPanelSkills] = React.useState<SkillInfo[]>([]);
  const [modelId, setModelId] = React.useState("");
  const [presets, setPresets] = React.useState<PresetOption[] | null>(null);
  const [routines, setRoutines] = React.useState<AutomationTemplate[]>([]);
  const [busy, setBusy] = React.useState(false);

  React.useEffect(() => {
    if (!open) return;
    let cancelled = false;
    void (async () => {
      try {
        const [defs, skills] = await Promise.all([
          getAgentDefaults(),
          listSkills(),
        ]);
        if (cancelled) return;
        setSkillIds(defs.skillIds ?? []);
        setPanelSkills(skills);
        setModelId(defs.modelId ?? "");
        setRoutines(defs.routines ?? []);
      } catch {
        if (!cancelled) {
          setPanelSkills([]);
          setRoutines([]);
        }
      }
      try {
        const auth = await getAuthAdapter();
        const res = await fetch("/api/models/presets", {
          headers: await auth.getAuthorizationHeaders(),
        });
        if (!res.ok) throw new Error("presets");
        const list = (await res.json()) as PresetOption[];
        if (!cancelled) setPresets(list);
      } catch {
        if (!cancelled) setPresets([]);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [open]);

  function toggleSkill(id: string) {
    setSkillIds((current) =>
      current.includes(id)
        ? current.filter((s) => s !== id)
        : [...current, id],
    );
  }

  function updateRoutine(index: number, patch: Partial<AutomationTemplate>) {
    setRoutines((current) =>
      current.map((r, i) => (i === index ? { ...r, ...patch } : r)),
    );
  }

  async function handleSave() {
    setBusy(true);
    try {
      await setAgentDefaults({
        skillIds,
        modelId: modelId.trim() || undefined,
        routines: routines.filter(
          (r) => r.instructions.trim() && r.schedule.trim(),
        ),
      });
      toast.success(t("agents.saved"));
      onOpenChange(false);
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.updateFailed"),
      );
    } finally {
      setBusy(false);
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>{t("agents.defaultsTitle")}</DialogTitle>
          <DialogDescription>{t("agents.defaultsHint")}</DialogDescription>
        </DialogHeader>

        <div className="space-y-4">
          <div className="space-y-1.5">
            <Label>{t("agents.defaultsSkills")}</Label>
            {panelSkills.length === 0 ? (
              <p className="text-xs text-muted-foreground">
                {t("agents.skillsSection.emptyHint")}
              </p>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {panelSkills.map((skill) => {
                  const active = skillIds.includes(skill.id);
                  return (
                    <Button
                      key={skill.id}
                      type="button"
                      variant={active ? "default" : "outline"}
                      size="sm"
                      aria-pressed={active}
                      onClick={() => toggleSkill(skill.id)}
                    >
                      {skill.name}
                    </Button>
                  );
                })}
              </div>
            )}
          </div>

          <div className="max-w-xs space-y-1.5">
            <Label htmlFor="defaults-model">{t("agents.defaultsModel")}</Label>
            <select
              id="defaults-model"
              value={modelId}
              onChange={(e) => setModelId(e.target.value)}
              className="h-9 w-full rounded-md border border-input bg-transparent px-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
            >
              <option value="">{t("agents.defaultsModelDefault")}</option>
              {presets?.map((preset) => (
                <option key={preset.preset} value={preset.preset}>
                  {preset.label}
                </option>
              ))}
              {modelId && presets && !presets.some((p) => p.preset === modelId) ? (
                <option value={modelId}>{modelId}</option>
              ) : null}
            </select>
          </div>

          <div className="space-y-2">
            <Label>{t("agents.defaultsRoutines")}</Label>
            {routines.map((routine, index) => (
              <div key={index} className="space-y-1.5 rounded-md border p-3">
                <div className="flex gap-2">
                  <Input
                    value={routine.name}
                    onChange={(e) =>
                      updateRoutine(index, { name: e.target.value })
                    }
                    placeholder={t("agents.defaultsRoutineName")}
                    aria-label={t("agents.defaultsRoutineName")}
                    maxLength={80}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon"
                    aria-label={t("app.delete")}
                    className="shrink-0"
                    onClick={() =>
                      setRoutines((current) =>
                        current.filter((_, i) => i !== index),
                      )
                    }
                  >
                    <XIcon />
                  </Button>
                </div>
                <Input
                  value={routine.schedule}
                  onChange={(e) =>
                    updateRoutine(index, { schedule: e.target.value })
                  }
                  placeholder={t("agents.defaultsRoutineSchedule")}
                  aria-label={t("agents.defaultsRoutineSchedule")}
                  className={cn("font-mono text-xs")}
                />
                <textarea
                  value={routine.instructions}
                  onChange={(e) =>
                    updateRoutine(index, { instructions: e.target.value })
                  }
                  placeholder={t("agents.defaultsRoutinePrompt")}
                  aria-label={t("agents.defaultsRoutinePrompt")}
                  rows={3}
                  className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
                />
                <label className="flex items-center gap-2 text-sm">
                  <Switch
                    checked={routine.enabled}
                    onCheckedChange={(next) =>
                      updateRoutine(index, { enabled: next })
                    }
                  />
                  {t("agents.defaultsEnabled")}
                </label>
              </div>
            ))}
            <Button
              type="button"
              variant="outline"
              size="sm"
              onClick={() =>
                setRoutines((current) => [
                  ...current,
                  { name: "", instructions: "", schedule: "", enabled: true },
                ])
              }
            >
              <PlusIcon className="size-4" />
              {t("agents.defaultsAddRoutine")}
            </Button>
          </div>
        </div>

        <DialogFooter>
          <Button
            type="button"
            variant="outline"
            onClick={() => onOpenChange(false)}
          >
            {t("app.cancel")}
          </Button>
          <Button type="button" disabled={busy} onClick={() => void handleSave()}>
            {busy ? t("app.loading") : t("app.save")}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
