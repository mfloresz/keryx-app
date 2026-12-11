import * as React from "react";
import { createFileRoute, useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";

import {
  AgentIdentityFields,
  GenerationSection,
  PromptTagsRow,
  McpSection,
  SkillsSection,
  StarterPromptsSection,
  ToolsSection,
  type PrivateSkillDraft,
} from "#/components/agents/agent-form-sections";
import { createSkill } from "#/services/capabilities";
import { Button } from "#/components/ui/button";
import { Label } from "#/components/ui/label";
import { useI18n } from "#/i18n";
import { useAgentsStore } from "#/stores/agents";
import { getActiveSpaceId } from "#/services/workspaces";

export const Route = createFileRoute("/agents/new")({
  component: NewAgentPage,
});

function NewAgentPage() {
  const { t } = useI18n();
  const navigate = useNavigate();
  const { createAgent } = useAgentsStore();

  const [name, setName] = React.useState("");
  const [description, setDescription] = React.useState("");
  const [icon, setIcon] = React.useState("");
  const [systemPrompt, setSystemPrompt] = React.useState("");
  const [tools, setTools] = React.useState<string[]>([]);
  const [mcpRestricted, setMcpRestricted] = React.useState(false);
  const [mcpServerIds, setMcpServerIds] = React.useState<string[]>([]);
  const [skills, setSkills] = React.useState<string[]>([]);
  const [privateSkillDrafts, setPrivateSkillDrafts] = React.useState<
    PrivateSkillDraft[]
  >([]);
  const [starterPrompts, setStarterPrompts] = React.useState<string[]>([]);
  const [modelId, setModelId] = React.useState("");
  const [temperature, setTemperature] = React.useState("");
  const [maxSteps, setMaxSteps] = React.useState("");
  const [approvalMode, setApprovalMode] = React.useState("ask");

  const PRESETS = [
    {
      key: "reviewer",
      nameKey: "agents.presetReviewerName",
      descKey: "agents.presetReviewerDesc",
      promptKey: "agents.presetReviewerPrompt",
      icon: "code",
      tools: ["fetch_url"],
    },
    {
      key: "researcher",
      nameKey: "agents.presetResearcherName",
      descKey: "agents.presetResearcherDesc",
      promptKey: "agents.presetResearcherPrompt",
      icon: "sparkles",
      tools: ["web_search", "fetch_url"],
    },
    {
      key: "writer",
      nameKey: "agents.presetWriterName",
      descKey: "agents.presetWriterDesc",
      promptKey: "agents.presetWriterPrompt",
      icon: "pen-line",
      tools: ["update_artifact"],
    },
  ] as const;

  function applyPreset(preset: (typeof PRESETS)[number]) {
    setName(t(preset.nameKey));
    setDescription(t(preset.descKey));
    setSystemPrompt(t(preset.promptKey));
    setIcon(preset.icon);
    setTools([...preset.tools]);
  }
  const [isSaving, setIsSaving] = React.useState(false);

  async function handleSubmit(event: React.FormEvent) {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed || !systemPrompt.trim()) return;

    setIsSaving(true);
    try {
      const created = await createAgent({
        name: trimmed,
        description: description.trim(),
        icon: icon.trim() || undefined,
        systemPrompt,
        tools,
        mcpRestricted,
        mcpServerIds,
        skills,
        starterPrompts: starterPrompts
          .map((prompt) => prompt.trim())
          .filter(Boolean),
        modelId: modelId.trim() || undefined,
        temperature:
          temperature.trim() === "" ? undefined : Number(temperature),
        maxSteps: maxSteps.trim() === "" ? undefined : Number(maxSteps),
        approvalMode,
        spaceId: getActiveSpaceId() || undefined,
      });
      // Persist the private-skill drafts now that the agent exists. A
      // failure here does not roll the agent back: the user can add the
      // skill again from the agent's edit form.
      const drafts = privateSkillDrafts.filter(
        (d) => d.name.trim() && d.instructions.trim(),
      );
      for (const draft of drafts) {
        try {
          await createSkill({
            name: draft.name.trim(),
            description: draft.description.trim(),
            instructions: draft.instructions.trim(),
            enabled: true,
            agentId: created.id,
          });
        } catch (err) {
          toast.error(
            err instanceof Error
              ? err.message
              : t("agents.skillsSection.privateDraftFailed"),
          );
        }
      }
      void navigate({ to: "/agents/$id", params: { id: created.id } });
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : t("agents.createFailed"),
      );
    } finally {
      setIsSaving(false);
    }
  }

  return (
    <div className="min-h-0 flex-1 overflow-y-auto">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          void handleSubmit(event);
        }}
        className="mx-auto w-full max-w-3xl space-y-6 px-4 py-6 sm:px-6"
      >
        <div>
          <h1 className="text-xl font-semibold tracking-tight">
            {t("agents.create")}
          </h1>
          <p className="mt-1 text-sm text-muted-foreground">
            {t("agents.subtitle")}
          </p>
        </div>

        <div className="space-y-1.5">
          <Label>{t("agents.presetsLabel")}</Label>
          <div className="flex flex-wrap gap-2">
            {PRESETS.map((preset) => (
              <Button
                key={preset.key}
                type="button"
                variant="outline"
                size="sm"
                onClick={() => applyPreset(preset)}
              >
                {t(preset.nameKey)}
              </Button>
            ))}
          </div>
        </div>

        <AgentIdentityFields
          name={name}
          onName={setName}
          description={description}
          onDescription={setDescription}
          icon={icon}
          onIcon={setIcon}
          agentKey={name.trim() || "new-agent"}
        />

        <div className="space-y-1.5">
          <Label htmlFor="agent-prompt">
            {t("admin.agents.promptLabel")}
          </Label>
          <textarea
            id="agent-prompt"
            value={systemPrompt}
            onChange={(event) => setSystemPrompt(event.target.value)}
            rows={12}
            required
            className="w-full resize-y rounded-md border border-input bg-transparent px-3 py-2 text-sm shadow-sm focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring"
          />
          <PromptTagsRow targetId="agent-prompt" onChange={setSystemPrompt} />
        </div>

        <ToolsSection selected={tools} onChange={setTools} />

        <McpSection
          restricted={mcpRestricted}
          serverIds={mcpServerIds}
          onChange={(restricted, ids) => {
            setMcpRestricted(restricted);
            setMcpServerIds(ids);
          }}
        />

        <GenerationSection
          modelId={modelId}
          onModelIdChange={setModelId}
          temperature={temperature}
          onTemperatureChange={setTemperature}
          maxSteps={maxSteps}
          onMaxStepsChange={setMaxSteps}
          approvalMode={approvalMode}
          onApprovalModeChange={setApprovalMode}
        />

        <SkillsSection
          selected={skills}
          onChange={setSkills}
          draftPrivateSkills={privateSkillDrafts}
          onDraftPrivateSkillsChange={setPrivateSkillDrafts}
        />

        <StarterPromptsSection
          prompts={starterPrompts}
          onChange={setStarterPrompts}
        />

        <div className="flex gap-2">
          <Button type="submit" disabled={isSaving}>
            {isSaving ? t("app.loading") : t("app.save")}
          </Button>
          <Button
            type="button"
            variant="outline"
            onClick={() => void navigate({ to: "/agents" })}
          >
            {t("app.cancel")}
          </Button>
        </div>
      </form>
    </div>
  );
}
