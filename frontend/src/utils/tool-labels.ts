import { getToolName } from "ai";

import type { Translate } from "#/i18n";

/**
 * Human labels for tool calls in the chain-of-thought timeline.
 *
 * Two sources, in order:
 *  1. The model's optional `label` input (advertised in the first-party
 *     tool schemas): a short present-tense summary of what it is doing
 *     and why. Used verbatim — except `remember`, whose label is never
 *     shown because it could leak the private fact being saved.
 *  2. A deterministic derivation from the tool's semantic input (query,
 *     path, title, pattern, url — all required by their schemas), so
 *     labels work even when the model omits `label`, for MCP tools with
 *     no label at all, and for messages persisted before labels existed.
 */

export type ToolLabelPhase = "running" | "done" | "failed";

/**
 * MCP display metadata attached to a tool part by the transport/backend:
 * the owning server (its brand icon renders beside the step) and the
 * server-provided human tool title. Live parts carry it in `toolMetadata`
 * (plus the SDK `title` field); persisted parts carry the same fields at
 * the top level.
 */
export interface ToolMeta {
  serverId?: string;
  serverName?: string;
  iconUrl?: string;
  title?: string;
}

function metaString(record: Record<string, unknown>, key: string): string | undefined {
  const value = record[key];
  return typeof value === "string" && value !== "" ? value : undefined;
}

/** Reads {@link ToolMeta} from a live or persisted tool part, if present. */
export function readToolMeta(part: unknown): ToolMeta | undefined {
  if (!part || typeof part !== "object") return undefined;
  const record = part as Record<string, unknown>;
  const metaRecord =
    record.toolMetadata && typeof record.toolMetadata === "object"
      ? (record.toolMetadata as Record<string, unknown>)
      : {};
  const serverId = metaString(metaRecord, "mcpServerId") ?? metaString(record, "mcpServerId");
  const serverName =
    metaString(metaRecord, "mcpServerName") ?? metaString(record, "mcpServerName");
  const iconUrl = metaString(metaRecord, "mcpIconUrl") ?? metaString(record, "mcpIconUrl");
  const title = metaString(metaRecord, "title") ?? metaString(record, "title");
  if (!serverId && !serverName && !iconUrl && !title) return undefined;
  return { serverId, serverName, iconUrl, title };
}

/**
 * Human-readable fallback name for an MCP tool when the server provides no
 * title: the exposed `mcp_<server>_<tool>` name minus its prefixes, with
 * snake/kebab segments split and capitalized ("Get Bulk Keyword Stats").
 * Without the server name the server segment stays in — still far more
 * readable than the raw synthetic name.
 */
function humanizeMcpToolName(toolName: string, serverName?: string): string {
  let rest = toolName.startsWith("mcp_") ? toolName.slice(4) : toolName;
  if (serverName) {
    const prefix = serverName.replace(/[^A-Za-z0-9_-]/g, "_") + "_";
    if (rest.startsWith(prefix)) rest = rest.slice(prefix.length);
  }
  return rest
    .split(/[_-]+/)
    .filter(Boolean)
    .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
    .join(" ");
}

const MAX_LABEL_VALUE = 80;

function truncate(value: string): string {
  const trimmed = value.trim().replace(/\s+/g, " ");
  return trimmed.length > MAX_LABEL_VALUE
    ? `${trimmed.slice(0, MAX_LABEL_VALUE - 1).trimEnd()}…`
    : trimmed;
}

function stringField(record: Record<string, unknown>, key: string): string {
  const value = record[key];
  return typeof value === "string" ? truncate(value) : "";
}

/** Tool inputs arrive as an object, or (persisted/live edge cases) JSON text. */
export function toolInputRecord(input: unknown): Record<string, unknown> {
  if (typeof input === "string") {
    try {
      const parsed: unknown = JSON.parse(input);
      if (parsed && typeof parsed === "object") {
        return parsed as Record<string, unknown>;
      }
    } catch {
      // Not JSON: no fields to derive a label from.
    }
    return {};
  }
  if (input && typeof input === "object") {
    return input as Record<string, unknown>;
  }
  return {};
}

/**
 * Reads the tool name from a tool part.
 *
 * The SDK stores live tool calls as static parts ("tool-read_file"), where
 * the name lives in the type, and persisted calls as dynamic parts, where
 * it lives in the toolName field. The SDK helper covers both shapes.
 */
export function readToolName(part: unknown): string {
  const tool = part as Parameters<typeof getToolName>[0];
  try {
    return getToolName(tool);
  } catch {
    return "tool";
  }
}

/** Hostname for a URL input, falling back to the raw (truncated) value. */
function hostOf(rawUrl: string): string {
  try {
    return new URL(rawUrl).hostname || truncate(rawUrl);
  } catch {
    return truncate(rawUrl);
  }
}

function lowercaseFirst(text: string): string {
  return text ? text.charAt(0).toLowerCase() + text.slice(1) : text;
}

/**
 * Describes one tool call for the timeline summary and its step line.
 * `failed` composes from the done wording ("Falló: buscó «…»") for tools
 * with a derived label, and keeps the legacy "{name} falló" otherwise.
 */
export function describeToolCall({
  toolName,
  input,
  phase,
  t,
  meta,
}: {
  toolName: string;
  input?: unknown;
  phase: ToolLabelPhase;
  t: Translate;
  /** MCP display metadata (server name/title), when the part carries any. */
  meta?: ToolMeta;
}): string {
  const record = toolInputRecord(input);

  // The model's own summary wins (never for remember: see file header).
  const modelLabel =
    toolName !== "remember" ? stringField(record, "label") : "";
  if (modelLabel) {
    return phase === "failed"
      ? t("chat.tools.failedAction", { action: lowercaseFirst(modelLabel) })
      : modelLabel;
  }

  // MCP tools have no input-derived wording of their own: show the
  // server-provided human title when there is one, else a humanized form
  // of the exposed name — in every phase, so the step reads the same while
  // running and when done (never the raw `mcp_<server>_<tool>` name).
  if (toolName.startsWith("mcp_")) {
    const display =
      meta?.title?.trim() || humanizeMcpToolName(toolName, meta?.serverName);
    if (display) {
      return phase === "failed"
        ? t("chat.tools.failed", { name: display })
        : display;
    }
  }

  const pick = (running: string, done: string): string => {
    if (phase === "running") return running;
    if (phase === "failed")
      return t("chat.tools.failedAction", { action: lowercaseFirst(done) });
    return done;
  };
  const generic = (): string =>
    phase === "running"
      ? t("chat.tools.running", { name: toolName })
      : phase === "failed"
        ? t("chat.tools.failed", { name: toolName })
        : toolName;

  switch (toolName) {
    case "web_search": {
      const query = stringField(record, "query");
      return query
        ? pick(
            t("chat.tools.searchingFor", { query }),
            t("chat.tools.searchedFor", { query }),
          )
        : generic();
    }
    case "search_knowledge": {
      const query = stringField(record, "query");
      return query
        ? pick(
            t("chat.tools.searchingKnowledgeFor", { query }),
            t("chat.tools.searchedKnowledgeFor", { query }),
          )
        : generic();
    }
    case "fetch_url": {
      const url = stringField(record, "url");
      return url
        ? pick(
            t("chat.tools.openingSource", { host: hostOf(url) }),
            t("chat.tools.openedSource", { host: hostOf(url) }),
          )
        : generic();
    }
    case "update_artifact": {
      // While streaming, the input is partial: the title (and the model's
      // label, when it arrives) may already be there — name the document
      // being created instead of the raw tool name. Before the title
      // lands, fall back to the generic creating wording.
      const title = stringField(record, "title");
      return title
        ? pick(
            t("chat.tools.creatingArtifact", { title }),
            t("chat.tools.editedArtifact", { title }),
          )
        : pick(
            t("chat.tools.creatingArtifactGeneric"),
            t("chat.tools.editedArtifactGeneric"),
          );
    }
    case "read_file": {
      const path = stringField(record, "path");
      return path
        ? pick(
            t("chat.tools.readingFile", { path }),
            t("chat.tools.readFile", { path }),
          )
        : generic();
    }
    case "write_file": {
      const path = stringField(record, "path");
      return path
        ? pick(
            t("chat.tools.writingFile", { path }),
            t("chat.tools.wroteFile", { path }),
          )
        : generic();
    }
    case "edit_file": {
      const path = stringField(record, "path");
      return path
        ? pick(
            t("chat.tools.editingFile", { path }),
            t("chat.tools.editedFile", { path }),
          )
        : generic();
    }
    case "ls":
      return pick(t("chat.tools.listingFiles"), t("chat.tools.listedFiles"));
    case "glob": {
      const pattern = stringField(record, "pattern");
      return pattern
        ? pick(
            t("chat.tools.globbingFiles", { pattern }),
            t("chat.tools.globbedFiles", { pattern }),
          )
        : generic();
    }
    case "grep": {
      const pattern = stringField(record, "pattern");
      return pattern
        ? pick(
            t("chat.tools.searchingInProject", { pattern }),
            t("chat.tools.searchedInProject", { pattern }),
          )
        : generic();
    }
    case "load_skill": {
      const name = stringField(record, "name");
      const path = stringField(record, "path");
      if (!name && !path) return generic();
      const label = path || name;
      return pick(
        t("chat.tools.loadingSkill", { name: label }),
        t("chat.tools.loadedSkill", { name: label }),
      );
    }
    case "delegate": {
      const agent = stringField(record, "agent_id");
      return agent
        ? pick(
            t("chat.tools.delegatingTo", { agent }),
            t("chat.tools.delegatedTo", { agent }),
          )
        : generic();
    }
    case "remember":
      // Never the content (private fact) and never a model label.
      return pick(t("chat.tools.remembering"), t("chat.tools.remembered"));
    case "recall_memory":
      return pick(
        t("chat.tools.recallingMemory"),
        t("chat.tools.recalledMemory"),
      );
    default:
      return generic();
  }
}

/**
 * Label of the tool currently running in a message's parts, if any.
 * Used by the thinking placeholder shown before the first renderable
 * part lands, so it can say what is happening instead of a generic phrase.
 */
export function findRunningToolLabel(
  parts: unknown[] | undefined,
  t: Translate,
): string | null {
  if (!Array.isArray(parts)) return null;
  for (let i = parts.length - 1; i >= 0; i--) {
    const part = parts[i] as {
      type?: string;
      state?: string;
      input?: unknown;
    } | null;
    if (!part || typeof part.type !== "string") continue;
    if (part.type !== "dynamic-tool" && !part.type.startsWith("tool-")) {
      continue;
    }
    // The last tool part decides: finished tools mean the model has
    // moved on (thinking or answering), so there is nothing running.
    if (
      part.state === "output-available" ||
      part.state === "output-error" ||
      part.state === "approval-responded"
    ) {
      return null;
    }
    return describeToolCall({
      toolName: readToolName(part),
      input: part.input,
      phase: "running",
      t,
      meta: readToolMeta(part),
    });
  }
  return null;
}
