import { type UIMessage } from "ai";
import {
  AlertTriangleIcon,
  BotIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  CopyIcon,
  EyeIcon,
  FileCode2Icon,
  FileTextIcon,
  FlaskConicalIcon,
  GitForkIcon,
  LinkIcon,
  PaperclipIcon,
  PencilIcon,
  RefreshCwIcon,
  ThumbsDownIcon,
  ThumbsUpIcon,
  WrenchIcon,
} from "lucide-react";
import * as React from "react";

import { Markdown } from "#/components/chat/markdown";
import { McpServerIcon } from "#/components/mcp/mcp-server-icon";
import {
  Attachment,
  AttachmentContent,
  AttachmentDescription,
  AttachmentGroup,
  AttachmentMedia,
  AttachmentTitle,
} from "#/components/ui/attachment";
import { Badge } from "#/components/ui/badge";
import { Bubble, BubbleContent } from "#/components/ui/bubble";
import { Button } from "#/components/ui/button";
import {
  Message,
  MessageAvatar,
  MessageContent,
  MessageFooter,
} from "#/components/ui/message";
import {
  Trace,
  TraceCollapsible,
  TraceCollapsibleContent,
  TraceCollapsibleTrigger,
  TraceDescription,
  TraceIcon,
  TraceLine,
  TraceTitle,
} from "#/components/ui/trace";
import { useI18n } from "#/i18n";
import { useArtifactStore } from "#/stores/artifact";
import {
  ensureAttachmentResolved,
  resolvedAttachmentUrl,
} from "#/utils/attachment-url";
import { getChatErrorText } from "#/utils/chat-errors";
import {
  extractModelArtifacts,
  modelArtifactFromPart,
  type ModelArtifact,
} from "#/utils/html-artifacts";
import { findLastInternalIndex } from "#/utils/partition-parts";
import {
  describeToolCall,
  readToolMeta,
  readToolName,
  type ToolLabelPhase,
  type ToolMeta,
} from "#/utils/tool-labels";

export interface ChatMessageItemProps {
  message: UIMessage;
  isStreaming?: boolean;
  vote?: boolean | null;
  onEdit?: (message: UIMessage) => void;
  onRegenerate?: (message: UIMessage) => void;
  onFork?: (message: UIMessage) => void;
  onVote?: (message: UIMessage, isUpvoted: boolean) => void;
  onBranchChange?: (payload: {
    rootMessageId: string;
    snapshotId: string;
  }) => void;
  onToolApproval?: (payload: { approvalId: string; approved: boolean }) => void;
}

/** Branch metadata attached by the server for non-destructive regeneration. */
interface BranchMetadata {
  rootMessageId: string;
  currentSnapshotId: string;
  currentIndex: number;
  snapshotCount: number;
  snapshots: Array<{ id: string; label: string; createdAt: string }>;
}

function getBranchMetadata(message: UIMessage): BranchMetadata | null {
  const metadata = (message as { metadata?: { keryxBranch?: BranchMetadata } })
    .metadata;
  const branch = metadata?.keryxBranch;
  if (!branch || branch.snapshotCount <= 1) return null;
  return branch;
}

function getMessageText(message: UIMessage): string {
  if (!Array.isArray(message.parts)) return "";
  return message.parts
    .filter((p) => p.type === "text")
    .map((p) => ("text" in p ? p.text : ""))
    .join("");
}

/**
 * Skill names pinned for a user turn, from its `data-skill` part (sent by
 * the client and stamped by the backend from the same pinnedSkills field).
 * Accepts both the `{skills: [...]}` payload and a bare array; deduped in
 * first-seen order.
 */
function readPinnedSkillNames(message: UIMessage): string[] {
  const names: string[] = [];
  const seen = new Set<string>();
  for (const part of Array.isArray(message.parts) ? message.parts : []) {
    if (part.type !== "data-skill" || !("data" in part)) continue;
    const data: unknown = part.data;
    const list: unknown[] = Array.isArray(data)
      ? data
      : data &&
          typeof data === "object" &&
          "skills" in data &&
          Array.isArray((data as { skills: unknown }).skills)
        ? (data as { skills: unknown[] }).skills
        : [];
    for (const name of list) {
      if (typeof name === "string" && name !== "" && !seen.has(name)) {
        seen.add(name);
        names.push(name);
      }
    }
  }
  return names;
}

/** Mention-style skill tokens shown on the user bubble that used them. */
function UserSkillBadges({ names }: { names: string[] }) {
  return (
    <div data-slot="user-message-skills" className="flex flex-wrap gap-1.5">
      {names.map((name) => (
        <span
          key={name}
          title={name}
          className="inline-flex max-w-full items-center gap-1.5 rounded-md bg-primary/10 py-1 pr-2 pl-2.5"
        >
          <FlaskConicalIcon
            aria-hidden
            className="size-3.5 shrink-0 text-primary"
          />
          <span className="truncate text-sm font-semibold">{name}</span>
        </span>
      ))}
    </div>
  );
}

/** Safely reads the payload of a `data-error` part from a loaded transcript. */
function readErrorData(
  part: unknown,
): { code?: string; message?: string } | null {
  if (!part || typeof part !== "object" || !("data" in part)) return null;
  const data = part.data;
  if (!data || typeof data !== "object") return null;
  const result: { code?: string; message?: string } = {};
  if ("code" in data && typeof data.code === "string") result.code = data.code;
  if ("message" in data && typeof data.message === "string") {
    result.message = data.message;
  }
  return result;
}

/**
 * One step of the chain of thought: a reasoning segment, an intermediate
 * text segment, a tool call, or an artifact announcement, in the order
 * the model produced them. Intermediate text is any text segment emitted
 * at or before the last internal step (see partition-parts) — narration
 * the model wrote while working, kept inside the chain instead of being
 * glued onto the final answer below it.
 */
type ToolStepData = {
  toolCallId?: string;
  toolName: string;
  state: string;
  input?: unknown;
  output?: unknown;
  approval?: {
    id: string;
    approved?: boolean;
    requestReason?: string;
  };
  /** Citations that followed this tool part (search/fetch steps). */
  sources: Array<{ key: string; title: string; url?: string }>;
  /** MCP server display metadata (icon/title), when the part carries any. */
  meta?: ToolMeta;
};

type ProcessStep =
  | { kind: "reasoning"; key: string; text: string }
  | { kind: "text"; key: string; text: string }
  | { kind: "tool"; key: string; tool: ToolStepData }
  | { kind: "artifact"; key: string; artifact: ModelArtifact };

function toolStepStatus(tool: ToolStepData): "running" | "error" | "done" {
  if (tool.state === "output-error") return "error";
  if (tool.state === "output-available" || tool.approval?.approved === false) {
    return "done";
  }
  return "running";
}

function hostnameOf(url?: string): string | null {
  if (!url) return null;
  try {
    return new URL(url).hostname || null;
  } catch {
    return null;
  }
}

function ToolPart({
  toolName,
  state,
  input,
  output,
  approval,
  sources,
  running,
  onApproval,
  meta,
}: {
  toolName: string;
  state: string;
  input?: unknown;
  output?: unknown;
  approval?: {
    id: string;
    approved?: boolean;
    requestReason?: string;
  };
  sources?: Array<{ key: string; title: string; url?: string }>;
  /** Whether the run is still streaming this step (see isStepRunning). */
  running?: boolean;
  onApproval?: (payload: { approvalId: string; approved: boolean }) => void;
  /** MCP display metadata (server icon/title) for MCP tool steps. */
  meta?: ToolMeta;
}) {
  const { t } = useI18n();
  const isError = state === "output-error";
  const isDone = state === "output-available";
  // The tool is waiting for the user to approve it.
  const needsApproval = state === "approval-requested" && !approval?.approved;
  // The user refused: the SDK records the refusal on the approval, so the
  // state can be "approval-responded" or already carry the denial output.
  const wasDenied = approval?.approved === false;
  // Interrupted: the run ended (stopped or died) while this call was
  // still pending or generating its arguments. It must read as a failure,
  // not as completed work — and never keep spinning once streaming ends.
  // `running === false` reaches here only when the step cannot be live:
  // isStepRunning requires an active stream, and output/error states are
  // excluded above.
  const interrupted =
    running === false &&
    !needsApproval &&
    !wasDenied &&
    (state === "input-streaming" || state === "input-available");
  // Descriptive, input-derived wording ("Buscando «…»", "Leyó a.md") in
  // the matching tense; approval/denial keep the raw tool name because
  // their templates read as "{name} needs approval" / "{name} denied".
  const phase: ToolLabelPhase =
    isError || interrupted
      ? "failed"
      : isDone || running === false
        ? "done"
        : "running";

  // Human-readable name for the approval templates, which read better with
  // the server-provided title than the raw synthetic MCP name.
  const displayName = meta
    ? describeToolCall({ toolName, input, phase: "done", t, meta })
    : toolName;

  // Elapsed seconds beside the step title while the call runs (and frozen
  // once it lands, for as long as this mounted step survives). ponytail:
  // counts from mount, which is when the call was announced — close enough
  // to the server-side start; a persisted timestamp would be exact but
  // needs the part shape to change.
  const [elapsedSec, setElapsedSec] = React.useState<number | null>(null);
  const isRunningPhase = phase === "running";
  React.useEffect(() => {
    if (!isRunningPhase) return undefined;
    const startedAt = Date.now();
    setElapsedSec(0);
    const id = setInterval(() => {
      setElapsedSec(Math.round((Date.now() - startedAt) / 1000));
    }, 1000);
    return () => clearInterval(id);
  }, [isRunningPhase]);

  return (
    <Trace>
      <TraceLine
        status={
          isError || interrupted
            ? "error"
            : isDone || wasDenied || running === false
              ? undefined
              : "running"
        }
      >
        <TraceIcon>
          {meta ? <McpServerIcon url={meta.iconUrl} /> : <WrenchIcon />}
        </TraceIcon>
        <TraceTitle>
          {needsApproval
            ? t("chat.tools.awaitingApproval", { name: displayName })
            : wasDenied
              ? t("chat.tools.denied", { name: displayName })
              : describeToolCall({ toolName, input, phase, t, meta })}
        </TraceTitle>
        {elapsedSec !== null ? (
          <TraceDescription>{elapsedSec}s</TraceDescription>
        ) : null}
      </TraceLine>

      {needsApproval ? (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-xs text-muted-foreground">
            {approval?.requestReason ??
              t("chat.tools.approvalDescription", { name: displayName })}
          </p>
          <div className="ms-auto flex items-center gap-1">
            <Button
              size="xs"
              onClick={() =>
                onApproval?.({ approvalId: approval!.id, approved: true })
              }
            >
              {t("chat.tools.approve")}
            </Button>
            <Button
              size="xs"
              variant="outline"
              onClick={() =>
                onApproval?.({ approvalId: approval!.id, approved: false })
              }
            >
              {t("chat.tools.deny")}
            </Button>
          </div>
        </div>
      ) : null}

      {output !== undefined ? (
        <TraceCollapsible>
          <TraceCollapsibleTrigger>
            <TraceLine>
              <TraceTitle>{t("chat.tools.result")}</TraceTitle>
            </TraceLine>
          </TraceCollapsibleTrigger>
          <TraceCollapsibleContent>
            <pre className="overflow-x-auto text-xs">
              {typeof output === "string"
                ? output
                : JSON.stringify(output, null, 2)}
            </pre>
          </TraceCollapsibleContent>
        </TraceCollapsible>
      ) : null}
      {input !== undefined &&
      output === undefined &&
      state !== "input-streaming" &&
      toolName !== "update_artifact" ? (
        // Partial inputs and artifact payloads are never dumped raw: they
        // are (potentially huge) documents still being generated, and the
        // step title already carries the human label.
        <pre className="overflow-x-auto text-xs text-muted-foreground">
          {typeof input === "string" ? input : JSON.stringify(input, null, 2)}
        </pre>
      ) : null}
      {sources && sources.length > 0 ? (
        <div className="flex flex-wrap gap-1.5" data-slot="tool-sources">
          {sources.map((source) => (
            <Badge key={source.key} variant="secondary">
              {hostnameOf(source.url) ?? source.title}
            </Badge>
          ))}
        </div>
      ) : null}
      <span className="sr-only">{t("chat.tools.label")}</span>
    </Trace>
  );
}

/**
 * A reasoning segment as its own collapsible step, like the blocks before
 * the chain of thought existed: two expansions to read it (the CoT, then
 * this step). Always collapsed by default — including the segment that
 * is streaming right now, whose shimmering "Thinking…" title shows it is
 * live without dumping paragraphs into the transcript. `keepMounted`
 * preserves the user's own toggle when the CoT summary closes/reopens.
 */
function ReasoningStep({ text, running }: { text: string; running: boolean }) {
  const { t } = useI18n();
  const [userOpen, setUserOpen] = React.useState<boolean | null>(null);
  const open = userOpen ?? false;

  return (
    <TraceCollapsible open={open} onOpenChange={setUserOpen}>
      <TraceCollapsibleTrigger>
        <TraceLine status={running ? "running" : undefined}>
          <TraceIcon>
            <BotIcon />
          </TraceIcon>
          <TraceTitle>
            {running ? t("chat.thinking") : t("message.thought")}
          </TraceTitle>
        </TraceLine>
      </TraceCollapsibleTrigger>
      <TraceCollapsibleContent
        keepMounted
        className="text-sm whitespace-pre-wrap text-muted-foreground"
      >
        {text}
      </TraceCollapsibleContent>
    </TraceCollapsible>
  );
}

/**
 * Intermediate narration as its own step inside the chain: the text the
 * model wrote while working, before a tool call. Rendered as body text
 * (never as a step title — a paragraph makes a terrible title), muted so
 * it reads as progress rather than as the answer. Memoized on the text:
 * a closed segment never changes, so streaming deltas elsewhere in the
 * message do not re-parse it.
 */
const IntermediateTextStep = React.memo(function IntermediateTextStep({
  text,
}: {
  text: string;
}) {
  return (
    <div
      data-slot="chain-intermediate-text"
      className="text-sm text-muted-foreground [&_p]:my-1 [&_p:first-child]:mt-0 [&_p:last-child]:mb-0"
    >
      <Markdown>{text}</Markdown>
    </div>
  );
});

/**
 * One step line inside the chain of thought. Reasoning steps are nested
 * collapsibles (ReasoningStep); intermediate text renders as body text;
 * tool steps reuse ToolPart; artifact steps announce the published
 * document (the actionable card still renders below the CoT).
 */
function ChainStep({
  step,
  running,
  onToolApproval,
}: {
  step: ProcessStep;
  running: boolean;
  onToolApproval?: ChatMessageItemProps["onToolApproval"];
}) {
  const { t } = useI18n();

  if (step.kind === "reasoning") {
    return <ReasoningStep text={step.text} running={running} />;
  }

  if (step.kind === "text") {
    return <IntermediateTextStep text={step.text} />;
  }

  if (step.kind === "artifact") {
    const Icon =
      step.artifact.type === "markdown" ? FileTextIcon : FileCode2Icon;
    const label = t("chat.tools.editedArtifact", {
      title: step.artifact.title,
    });
    return (
      <TraceLine>
        <TraceIcon>
          <Icon />
        </TraceIcon>
        <TraceTitle title={`${label} · v${step.artifact.version}`}>
          {label} · v{step.artifact.version}
        </TraceTitle>
      </TraceLine>
    );
  }

  return (
    <ToolPart
      toolName={step.tool.toolName}
      state={step.tool.state}
      input={step.tool.input}
      output={step.tool.output}
      approval={step.tool.approval}
      sources={step.tool.sources}
      running={running}
      onApproval={onToolApproval}
      meta={step.tool.meta}
    />
  );
}

/**
 * Chain of thought: one collapsible summary over every process step the
 * model took (reasoning, intermediate text, tool calls, artifacts), in
 * production order.
 *
 * Open while the agent works, closed when the final answer starts —
 * the shadcn AI SDK pattern (`open ?? running` with
 * `running = streaming && !answering`; see
 * https://ui.shadcn.com/docs/ai-elements/base/chain-of-thought). The
 * toggle starts `undefined` so the automatic state applies until the
 * user picks a side, and the user's own choice then sticks. A tool
 * waiting for approval always forces it open (the approve/deny buttons
 * live inside and the run is blocked on them). `keepMounted` keeps each
 * step's own open state (e.g. a tool result) when the summary closes.
 *
 * "answering" is delayed by the parent (~600 ms) on purpose: a text
 * segment is only known to be final once the stream ends, so collapsing
 * the instant provisional text appears would fold the chain, and a tool
 * call right after would reopen it with the text jumping inside.
 *
 * "Finished" is a property of the stream, not of the steps: between a
 * tool result landing and the model's next chunk there is a pause where
 * every step is done but the run is still going (no final text yet, no
 * interruption). Those pauses must keep the running state — a generic
 * "Working…" — instead of flashing the checkmark and a step count.
 */
function ChainOfThought({
  steps,
  isStreaming,
  answering,
  hasAnswerText,
  onToolApproval,
}: {
  steps: ProcessStep[];
  isStreaming?: boolean;
  /** Fold gate: revealed final segment, closed or stream ended. */
  answering: boolean;
  /** A trailing answer segment exists at all (even if still streaming). */
  hasAnswerText: boolean;
  onToolApproval?: ChatMessageItemProps["onToolApproval"];
}) {
  const { t } = useI18n();
  // Undefined until the user toggles: the automatic state below applies.
  const [userOpen, setUserOpen] = React.useState<boolean>();

  const isStepRunning = (step: ProcessStep, index: number): boolean => {
    if (step.kind === "tool") {
      // Running is a property of the stream, not of the part: a persisted
      // input-streaming/input-available placeholder (run stopped or died
      // mid-call) must not keep showing as running once streaming ended.
      return Boolean(isStreaming) && toolStepStatus(step.tool) === "running";
    }
    if (step.kind === "reasoning") {
      // Reasoning is done the moment trailing answer text exists, even
      // while that segment is still streaming (answering may lag it).
      return (
        Boolean(isStreaming) && !hasAnswerText && index === steps.length - 1
      );
    }
    return false;
  };

  const anyRunning = steps.some(isStepRunning);
  // A call left pending when the stream ended is an interrupted step,
  // shown as failed alongside explicit output errors.
  const isInterruptedTool = (step: ProcessStep): boolean =>
    step.kind === "tool" &&
    !isStreaming &&
    (step.tool.state === "input-streaming" ||
      step.tool.state === "input-available");
  const anyFailed = steps.some(
    (step) =>
      step.kind === "tool" &&
      (toolStepStatus(step.tool) === "error" || isInterruptedTool(step)),
  );
  const awaitingApproval = steps.some(
    (step) =>
      step.kind === "tool" &&
      step.tool.state === "approval-requested" &&
      !step.tool.approval?.approved,
  );
  // Still generating the work phase: streaming and the final answer has
  // not (yet) started. Covers the pauses between steps where no step is
  // individually running (see the component doc above). This is the
  // shadcn `running` flag: open while true, closed once answering.
  const running = Boolean(isStreaming) && !answering;
  const inProgress = anyRunning || running;
  // Intermediate narration is a step to read, not a step to count: the
  // "Realizó N pasos" summary counts only process steps, as before.
  const processStepCount = steps.filter((step) => step.kind !== "text").length;

  // The summary says what is happening: the last running step's action,
  // or — when finished — how many steps the run took.
  let summary: string;
  if (anyRunning) {
    let runningStep: ProcessStep | undefined;
    for (let i = steps.length - 1; i >= 0; i--) {
      if (isStepRunning(steps[i]!, i)) {
        runningStep = steps[i];
        break;
      }
    }
    if (runningStep?.kind === "tool") {
      summary =
        runningStep.tool.state === "approval-requested" &&
        !runningStep.tool.approval?.approved
          ? t("chat.tools.awaitingApproval", {
              name: runningStep.tool.meta
                ? describeToolCall({
                    toolName: runningStep.tool.toolName,
                    input: runningStep.tool.input,
                    phase: "done",
                    t,
                    meta: runningStep.tool.meta,
                  })
                : runningStep.tool.toolName,
            })
          : describeToolCall({
              toolName: runningStep.tool.toolName,
              input: runningStep.tool.input,
              phase: "running",
              t,
              meta: runningStep.tool.meta,
            });
    } else {
      summary = t("chat.thinking");
    }
  } else if (running) {
    // Pause between steps: the last tool answered and the model has not
    // spoken yet. Still working — not done, and nothing failed.
    summary = t("chat.working");
  } else if (anyFailed) {
    summary =
      processStepCount === 1
        ? t("message.stepFailedOne")
        : t("message.stepsFailed", { count: processStepCount });
  } else {
    summary =
      processStepCount === 1
        ? t("message.stepDoneOne")
        : t("message.stepsDone", { count: processStepCount });
  }

  const open = awaitingApproval || (userOpen ?? running);
  const SummaryIcon = inProgress
    ? BotIcon
    : anyFailed
      ? AlertTriangleIcon
      : CheckIcon;

  return (
    <Trace data-slot="chain-of-thought">
      <TraceCollapsible open={open} onOpenChange={setUserOpen}>
        <TraceCollapsibleTrigger>
          <TraceLine
            status={inProgress ? "running" : anyFailed ? "error" : undefined}
          >
            <TraceIcon>
              <SummaryIcon />
            </TraceIcon>
            <TraceTitle>{summary}</TraceTitle>
          </TraceLine>
        </TraceCollapsibleTrigger>
        <TraceCollapsibleContent keepMounted>
          <Trace>
            {steps.map((step, index) => (
              <ChainStep
                key={step.key}
                step={step}
                running={isStepRunning(step, index)}
                onToolApproval={onToolApproval}
              />
            ))}
          </Trace>
        </TraceCollapsibleContent>
      </TraceCollapsible>
    </Trace>
  );
}

/**
 * Card for a model artifact published via `update_artifact`.
 *
 * The content lives in the backend (it is versioned there), so the card only
 * announces it and opens the artifact panel, which fetches the content.
 */
function ArtifactPart({ artifact }: { artifact: ModelArtifact }) {
  const { t } = useI18n();
  const { openModelArtifact } = useArtifactStore();
  const Icon = artifact.type === "markdown" ? FileTextIcon : FileCode2Icon;

  return (
    <div
      data-slot="artifact-card"
      className="flex items-center gap-3 rounded-md border bg-card px-3 py-2"
    >
      <Icon className="size-4 shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{artifact.title}</p>
        <p className="text-xs text-muted-foreground">
          {artifact.type === "markdown" ? "Markdown" : "HTML"} · v
          {artifact.version}
        </p>
      </div>
      <Button
        size="xs"
        variant="outline"
        onClick={() => openModelArtifact(artifact)}
      >
        <EyeIcon className="size-3.5" />
        {t("message.preview")}
      </Button>
    </div>
  );
}

/**
 * Failure card for a generation that did not produce an answer. The backend
 * persists the same `data-error` part on the assistant message, so this card
 * is what the user sees both live and after a reload — unlike a toast, which
 * disappears and leaves no trace of what went wrong.
 */
function ErrorPart({
  error,
  onRetry,
}: {
  error: { code?: string; message?: string };
  onRetry?: () => void;
}) {
  const { t } = useI18n();

  return (
    <div
      data-slot="chat-error"
      role="alert"
      className="flex flex-wrap items-start gap-3 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-sm text-destructive"
    >
      <AlertTriangleIcon className="mt-0.5 size-4 shrink-0" aria-hidden />
      <p className="min-w-0 flex-1 whitespace-pre-wrap">
        {getChatErrorText(error.code, error.message, t)}
      </p>
      {onRetry ? (
        <Button size="xs" variant="outline" onClick={onRetry}>
          <RefreshCwIcon className="size-3.5" />
          {t("message.retry")}
        </Button>
      ) : null}
    </div>
  );
}

function SourcesList({
  sources,
}: {
  sources: Array<{ key: string; title: string; url?: string }>;
}) {
  const { t } = useI18n();
  const [open, setOpen] = React.useState(false);

  return (
    <div className="text-xs">
      <Button
        variant="ghost"
        size="xs"
        aria-expanded={open}
        onClick={() => setOpen((value) => !value)}
      >
        <LinkIcon className="size-3.5" />
        {sources.length}
        {t("message.sources")}
      </Button>
      {open ? (
        <ul className="mt-1 space-y-1 ps-6">
          {sources.map((source) => (
            <li key={source.key}>
              {source.url ? (
                <a
                  href={source.url}
                  target="_blank"
                  rel="noreferrer noopener"
                  className="underline underline-offset-4"
                >
                  {source.title}
                </a>
              ) : (
                <span>{source.title}</span>
              )}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  );
}

/** User bubbles collapse past this many lines; expanding reveals the rest. */
const USER_MESSAGE_LINE_LIMIT = 20;

/**
 * A user message that stays out of the way of scrolling the transcript.
 *
 * Two kinds of "line" can make a bubble tall, and both are capped at
 * `USER_MESSAGE_LINE_LIMIT` while collapsed:
 *
 * - Explicit lines (`\n` in the text, e.g. a pasted block): only the first
 *   20 are rendered, so the hidden tail is not even in the DOM.
 * - Wrapped lines (a long paragraph flowing over many visual rows): the
 *   full text is rendered but capped at `20lh` with `overflow-hidden`, and
 *   a measurement pass (layout effect + `ResizeObserver`, so window
 *   resizes that re-wrap the text are picked up) latches whether anything
 *   is actually clipped. That latch is what decides whether the toggle
 *   shows for this case — in environments without layout (jsdom) it simply
 *   stays false and the explicit-line rule still applies.
 *
 * Exactly 20 lines of either kind shows no toggle. The expanded state
 * resets when the text itself changes (an edited message starts collapsed
 * again), and the latch is kept while expanded so "Show less" stays put.
 */
function UserMessageText({ text }: { text: string }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = React.useState(false);
  const [isVisuallyClipped, setIsVisuallyClipped] = React.useState(false);
  const [previousText, setPreviousText] = React.useState(text);
  const textRef = React.useRef<HTMLSpanElement>(null);
  const textId = React.useId();

  if (text !== previousText) {
    setPreviousText(text);
    setExpanded(false);
    setIsVisuallyClipped(false);
  }

  const lines = React.useMemo(() => text.split(/\r\n|\r|\n/), [text]);
  const isLongText = lines.length > USER_MESSAGE_LINE_LIMIT;
  const visibleText =
    expanded || !isLongText
      ? text
      : lines.slice(0, USER_MESSAGE_LINE_LIMIT).join("\n");
  const showToggle = expanded || isLongText || isVisuallyClipped;

  React.useLayoutEffect(() => {
    let cancelled = false;
    let observer: ResizeObserver | undefined;
    const element = textRef.current;
    if (!expanded && element) {
      const measure = () => {
        if (cancelled) return;
        const clipped = element.scrollHeight > element.clientHeight + 1;
        setIsVisuallyClipped((prev) => (prev === clipped ? prev : clipped));
      };
      measure();
      // A font swap can re-wrap the text without resizing the capped box,
      // so re-measure once webfonts settle too.
      void document.fonts?.ready.then(measure, () => undefined);
      if (typeof ResizeObserver !== "undefined") {
        observer = new ResizeObserver(measure);
        observer.observe(element);
      }
    }
    return () => {
      cancelled = true;
      observer?.disconnect();
    };
  }, [expanded, visibleText]);

  return (
    <>
      <span
        ref={textRef}
        id={textId}
        data-slot="user-message-text"
        className={
          expanded
            ? "block whitespace-pre-wrap"
            : "block max-h-[20lh] overflow-hidden whitespace-pre-wrap"
        }
      >
        {visibleText}
      </span>
      {showToggle ? (
        <Button
          type="button"
          variant="ghost"
          size="xs"
          aria-expanded={expanded}
          aria-controls={textId}
          onClick={() => setExpanded((value) => !value)}
          className="-ms-1 mt-1 text-muted-foreground hover:text-foreground"
        >
          {expanded ? t("message.showLess") : t("message.showMore")}
          <ChevronDownIcon
            className={expanded ? "rotate-180" : undefined}
            aria-hidden
          />
        </Button>
      ) : null}
    </>
  );
}

export const ChatMessageItem = React.memo(function ChatMessageItem({
  message,
  isStreaming,
  vote,
  onEdit,
  onRegenerate,
  onFork,
  onVote,
  onBranchChange,
  onToolApproval,
}: ChatMessageItemProps) {
  const { t } = useI18n();
  const isUser = message.role === "user";
  const [copied, setCopied] = React.useState(false);

  const text = getMessageText(message);
  const allParts = Array.isArray(message.parts) ? message.parts : [];
  // One pass over the parts, in production order: the model can think,
  // call a tool, think again and call another tool, and the chain of
  // thought must keep that interleaving — grouping by type here is what
  // used to reorder every thinking block above every tool call. Sources
  // that directly follow a search/fetch step are badged under it; any
  // other source (e.g. legacy persisted order, sources before tools)
  // keeps the standalone list below the answer.
  const steps: ProcessStep[] = [];
  const legacySources: Array<{ key: string; title: string; url?: string }> = [];
  // Chronological partition (see partition-parts): text at or before the
  // last internal step (reasoning/tool) is intermediate narration that
  // belongs inside the chain; text after it is the final answer. Grouping
  // every text part into the answer — the old behavior — glued the
  // narration onto the reply with no separator at all.
  const lastInternalIndex = isUser ? -1 : findLastInternalIndex(allParts);
  const answerTextParts: string[] = [];
  let answerSegmentStreaming = false;
  allParts.forEach((part, index) => {
    if (part.type === "text") {
      if (isUser) return;
      const partText = "text" in part ? (part.text ?? "") : "";
      if (partText.trim().length === 0) return;
      if (index <= lastInternalIndex) {
        steps.push({ kind: "text", key: `text-${index}`, text: partText });
      } else {
        answerTextParts.push(partText);
        if ("state" in part && part.state === "streaming") {
          answerSegmentStreaming = true;
        }
      }
      return;
    }
    if (part.type === "reasoning") {
      const reasoningText = "text" in part ? (part.text ?? "") : "";
      if (reasoningText.trim().length > 0) {
        steps.push({
          kind: "reasoning",
          key: `reasoning-${index}`,
          text: reasoningText,
        });
      }
      return;
    }
    if (part.type === "dynamic-tool" || part.type.startsWith("tool-")) {
      const tool = part as {
        toolCallId?: string;
        state?: string;
        input?: unknown;
        output?: unknown;
        approval?: ToolStepData["approval"];
      };
      steps.push({
        kind: "tool",
        key: tool.toolCallId ?? `tool-${index}`,
        tool: {
          toolCallId: tool.toolCallId,
          toolName: readToolName(part),
          state: tool.state ?? "input-available",
          input: tool.input,
          output: tool.output,
          approval: tool.approval,
          sources: [],
          meta: readToolMeta(part),
        },
      });
      return;
    }
    if (part.type === "data-artifact") {
      const artifact = modelArtifactFromPart(part);
      if (artifact) {
        steps.push({
          kind: "artifact",
          key: `artifact-${index}-${artifact.key}-v${artifact.version}`,
          artifact,
        });
      }
      return;
    }
    if (part.type === "source-url" || part.type === "source-document") {
      const source = part as {
        sourceId: string;
        url?: string;
        title?: string;
        filename?: string;
      };
      const entry = {
        key: source.sourceId,
        title: source.title ?? source.filename ?? source.sourceId,
        url: source.url,
      };
      const last = steps[steps.length - 1];
      if (
        last?.kind === "tool" &&
        (last.tool.toolName === "web_search" ||
          last.tool.toolName === "fetch_url")
      ) {
        last.tool.sources.push(entry);
      } else {
        legacySources.push(entry);
      }
    }
  });
  const files = allParts.filter((p) => p.type === "file");
  // Artifacts the model published with update_artifact. Their content is
  // versioned in the backend, so the message only carries the announcement.
  // Deduped by artifactId (keeping the newest version): a run that calls
  // update_artifact twice for the same artifact — e.g. to fix the content it
  // just published — must show one card, not a "Vista previa" button per call.
  // Earlier versions stay reachable from the panel's version selector.
  const artifacts = extractModelArtifacts([
    { id: message.id, parts: message.parts },
  ]);
  const errors = allParts
    .filter((p) => p.type === "data-error")
    .map(readErrorData)
    .filter((data): data is { code?: string; message?: string } =>
      Boolean(data),
    );
  const branch = getBranchMetadata(message);
  const skillNames = isUser ? readPinnedSkillNames(message) : [];

  // Final answer text: the trailing segment(s) after the last internal
  // step, joined as separate blocks. (Joining every text part of the
  // message with "" is what produced "…contadores animados.La página…".)
  const answerText = answerTextParts.reduce((joined, segment) => {
    if (!joined) return segment;
    return /(?:\n|\s)$/.test(joined) || /^\s/.test(segment)
      ? joined + segment
      : `${joined}\n\n${segment}`;
  }, "");
  const hasAnswerText = !isUser && answerText.trim().length > 0;

  // Delayed answering: while streaming, a trailing text segment is only
  // *provisional* — it becomes final only when the stream ends without
  // another tool call. Holding it back for ~600 ms keeps the chain open
  // (and the segment unrendered outside) long enough for a following tool
  // call to reclassify it as intermediate inside the chain, instead of
  // collapsing and reopening with the text visibly jumping. When the run
  // is not streaming the answer shows immediately.
  // Each false→true flip of hasAnswerText is a new provisional-answer
  // episode that must re-earn visibility; the episode counter is adjusted
  // during render (the UserMessageText pattern above), and the effect
  // below only runs the 600 ms timer for the current episode.
  const [answerEpisode, setAnswerEpisode] = React.useState(0);
  const [visibleEpisode, setVisibleEpisode] = React.useState(0);
  const [prevHasAnswer, setPrevHasAnswer] = React.useState(false);
  if (hasAnswerText !== prevHasAnswer) {
    setPrevHasAnswer(hasAnswerText);
    if (hasAnswerText) setAnswerEpisode((episode) => episode + 1);
  }
  React.useEffect(() => {
    if (!hasAnswerText || !isStreaming) return undefined;
    const episode = answerEpisode;
    const timer = setTimeout(() => setVisibleEpisode(episode), 600);
    return () => clearTimeout(timer);
  }, [hasAnswerText, isStreaming, answerEpisode]);
  const answerRevealed =
    hasAnswerText && (!isStreaming || visibleEpisode === answerEpisode);
  // Folding is stricter than revealing: while the provisional segment is
  // still actively streaming, the chain stays open even after the reveal
  // delay. Otherwise the 600 ms timer folds the chain mid-sentence during
  // a pause (e.g. while the model is about to announce the next fetch),
  // and the following tool call — which reclassifies the segment as
  // intermediate — reopens it. The fold happens when the segment closes
  // (done, still trailing) or when the stream ends.
  const answering = answerRevealed && (!isStreaming || !answerSegmentStreaming);
  const visibleAnswerText = answerRevealed ? answerText : "";

  // Parsing markdown is the expensive part of rendering a message. Memoizing
  // on the text lets renders with identical text (reasoning-only updates,
  // vote changes, sibling streaming) skip the re-parse entirely. The
  // assistant renders only the final segment(s); intermediate narration
  // lives inside the chain (IntermediateTextStep).
  const displayText = isUser ? text : visibleAnswerText;
  const renderedMarkdown = React.useMemo(
    () => (
      <Markdown streaming={Boolean(isStreaming)} reply={message.id}>
        {displayText}
      </Markdown>
    ),
    [displayText, isStreaming, message.id],
  );

  async function handleCopy() {
    // Copy the final answer, not the glued whole: intermediate narration
    // stays available inside the chain. Fall back to all text when there
    // is no answer segment (run stopped mid-work).
    const copyText = isUser ? text : answerText || text;
    if (!copyText) return;
    await navigator.clipboard.writeText(copyText);
    setCopied(true);
    setTimeout(() => setCopied(false), 2000);
  }

  return (
    <Message align={isUser ? "end" : "start"}>
      {!isUser ? (
        <MessageAvatar>
          <BotIcon className="size-4" />
        </MessageAvatar>
      ) : null}

      <MessageContent>
        {steps.length > 0 ? (
          <ChainOfThought
            steps={steps}
            isStreaming={isStreaming}
            answering={answering}
            hasAnswerText={hasAnswerText}
            onToolApproval={onToolApproval}
          />
        ) : null}

        {artifacts.length > 0 ? (
          <div className="space-y-2">
            {artifacts.map((artifact) => (
              <ArtifactPart key={artifact.key} artifact={artifact} />
            ))}
          </div>
        ) : null}

        {files.length > 0 ? (
          <AttachmentGroup>
            {files.map((part, index) => {
              const file = part as {
                url?: string;
                filename?: string;
                mediaType?: string;
              };
              const url = file.url;
              const isImage = (file.mediaType ?? "").startsWith("image/");
              // Backend attachments need the auth header, so the bytes are
              // fetched into an object URL for the preview to render.
              ensureAttachmentResolved(url);
              const previewUrl = resolvedAttachmentUrl(url) ?? url;

              return (
                <Attachment
                  key={index}
                  size="sm"
                  className="cursor-pointer"
                  onClick={() => {
                    if (previewUrl) {
                      window.open(previewUrl, "_blank", "noopener");
                    }
                  }}
                >
                  <AttachmentMedia variant={isImage ? "image" : "icon"}>
                    {isImage && previewUrl ? (
                      <img src={previewUrl} alt={file.filename ?? ""} />
                    ) : (
                      <PaperclipIcon />
                    )}
                  </AttachmentMedia>
                  <AttachmentContent>
                    <AttachmentTitle>
                      {file.filename ?? file.mediaType ?? "attachment"}
                    </AttachmentTitle>
                    <AttachmentDescription>
                      {file.mediaType ?? ""}
                    </AttachmentDescription>
                  </AttachmentContent>
                </Attachment>
              );
            })}
          </AttachmentGroup>
        ) : null}

        {/* A turn sent with only attachments (no text) has no bubble, so its
            skill tokens render standalone above where the bubble would be. */}
        {!text && skillNames.length > 0 ? (
          <UserSkillBadges names={skillNames} />
        ) : null}

        {(isUser ? text : visibleAnswerText) ? (
          isUser ? (
            <Bubble align="end" variant="muted">
              <BubbleContent>
                {skillNames.length > 0 ? (
                  <div className="mb-1.5">
                    <UserSkillBadges names={skillNames} />
                  </div>
                ) : null}
                <UserMessageText text={text} />
              </BubbleContent>
            </Bubble>
          ) : (
            <div className="max-w-none">{renderedMarkdown}</div>
          )
        ) : null}

        {errors.map((error, index) => (
          <ErrorPart
            key={`error-${index}`}
            error={error}
            onRetry={onRegenerate ? () => onRegenerate(message) : undefined}
          />
        ))}

        {legacySources.length > 0 ? (
          <SourcesList sources={legacySources} />
        ) : null}

        {branch ? (
          <div className="flex items-center gap-1 text-xs text-muted-foreground">
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={t("message.previousBranch")}
              onClick={() => {
                const count = branch.snapshotCount;
                const next = (branch.currentIndex - 1 + count) % count;
                const target = branch.snapshots[next];
                if (target) {
                  onBranchChange?.({
                    rootMessageId: branch.rootMessageId,
                    snapshotId: target.id,
                  });
                }
              }}
            >
              <ChevronLeftIcon />
            </Button>
            <span>
              {branch.currentIndex + 1} of {branch.snapshotCount}
            </span>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={t("message.nextBranch")}
              onClick={() => {
                const count = branch.snapshotCount;
                const next = (branch.currentIndex + 1) % count;
                const target = branch.snapshots[next];
                if (target) {
                  onBranchChange?.({
                    rootMessageId: branch.rootMessageId,
                    snapshotId: target.id,
                  });
                }
              }}
            >
              <ChevronRightIcon />
            </Button>
          </div>
        ) : null}

        {!isUser && !isStreaming ? (
          <MessageFooter>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={t("message.copy")}
              onClick={() => void handleCopy()}
            >
              {copied ? <CheckIcon /> : <CopyIcon />}
            </Button>
            {onRegenerate ? (
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={t("message.regenerate")}
                onClick={() => onRegenerate(message)}
              >
                <RefreshCwIcon />
              </Button>
            ) : null}
            {onEdit ? (
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={t("message.edit")}
                onClick={() => onEdit(message)}
              >
                <PencilIcon />
              </Button>
            ) : null}
            {onFork ? (
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label={t("message.fork")}
                onClick={() => onFork(message)}
              >
                <GitForkIcon />
              </Button>
            ) : null}
            {onVote ? (
              <>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("message.goodResponse")}
                  aria-pressed={vote === true}
                  className={vote === true ? "text-primary" : undefined}
                  onClick={() => onVote(message, true)}
                >
                  <ThumbsUpIcon />
                </Button>
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={t("message.badResponse")}
                  aria-pressed={vote === false}
                  className={vote === false ? "text-destructive" : undefined}
                  onClick={() => onVote(message, false)}
                >
                  <ThumbsDownIcon />
                </Button>
              </>
            ) : null}
          </MessageFooter>
        ) : null}
      </MessageContent>
    </Message>
  );
});
