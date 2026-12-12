package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// processTimeline accumulates the parts of an assistant message
// (reasoning segments, text segments, tool calls, sources, artifacts) in
// the exact order the provider produced them.
//
// The persisted message used to store one merged reasoning string first,
// then every tool, so a run that thought, called a tool, thought again and
// called another tool was reordered on reload. Keeping a single ordered
// timeline preserves the interleaving: consecutive reasoning chunks merge
// into one segment until a tool/source/artifact boundary starts a new one,
// and a tool result updates its placeholder in place instead of moving it.
//
// Text segments follow the same rule (appendText): consecutive text chunks
// merge until a non-text boundary closes the segment. That boundary is
// what keeps an intermediate narration ("Voy a crear…") from being glued
// onto the final answer ("La página está lista…") when both are persisted
// as parts of one message — the UI folds every segment before the last
// process step into the chain of thought and shows only the trailing
// segment as the answer.
type processTimeline struct {
	mu    sync.Mutex
	parts []map[string]any
}

func (tl *processTimeline) hasParts() bool {
	if tl == nil {
		return false
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return len(tl.parts) > 0
}

// cloneParts deep-copies timeline parts so snapshots never share maps
// with the live run (which mutates parts in place when tool results
// land). Sharing them would race readers (reconnect, persistence)
// against the run's writes.
func cloneParts(parts []map[string]any) []map[string]any {
	if len(parts) == 0 {
		return nil
	}
	out := make([]map[string]any, len(parts))
	for i, part := range parts {
		cloned := make(map[string]any, len(part))
		for k, v := range part {
			cloned[k] = clonePartValue(v)
		}
		out[i] = cloned
	}
	return out
}

func clonePartValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = clonePartValue(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = clonePartValue(val)
		}
		return out
	case []string:
		return append([]string(nil), t...)
	case []map[string]any:
		return cloneParts(t)
	default:
		return v
	}
}

// partsSnapshot returns a deep copy of the ordered parts.
func (tl *processTimeline) partsSnapshot() []map[string]any {
	if tl == nil {
		return nil
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	return cloneParts(tl.parts)
}

// reasoningText joins every reasoning segment, for the non-streaming
// fallbacks that only carry the aggregate string.
func (tl *processTimeline) reasoningText() string {
	if tl == nil {
		return ""
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	var b strings.Builder
	for _, part := range tl.parts {
		if part["type"] == "reasoning" {
			if text, ok := part["text"].(string); ok {
				b.WriteString(text)
			}
		}
	}
	return b.String()
}

// finalAnswerText extracts the user-facing answer from ordered process
// parts using the same rule as the web UI's partition (see
// frontend/src/utils/partition-parts.ts): everything up to and including
// the last internal step (reasoning or tool call) is intermediate
// narration in the chain of thought; the text parts after it are the
// answer. Plain-text consumers (Telegram, task summaries, inbox copies)
// must use this instead of the provider's accumulated text, which glues
// every step's narration together. Returns "" when the run ended on an
// internal step with no trailing text.
func finalAnswerText(parts []map[string]any) string {
	lastInternal := -1
	for i, part := range parts {
		if isInternalPartType(partTypeOf(part)) {
			lastInternal = i
		}
	}
	var b strings.Builder
	for _, part := range parts[lastInternal+1:] {
		if partTypeOf(part) == "text" {
			if text, ok := part["text"].(string); ok {
				b.WriteString(text)
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func partTypeOf(part map[string]any) string {
	t, _ := part["type"].(string)
	return t
}

func isInternalPartType(t string) bool {
	return t == "reasoning" || t == "dynamic-tool" || strings.HasPrefix(t, "tool-")
}

// appendReasoning merges the chunk into the open reasoning segment, or
// starts a new segment when the last part is something else (a tool, a
// source, an artifact): that boundary is what keeps successive thinking
// blocks separate in the persisted transcript.
func (tl *processTimeline) appendReasoning(text string) {
	if tl == nil || text == "" {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	if n := len(tl.parts); n > 0 && tl.parts[n-1]["type"] == "reasoning" {
		prev, _ := tl.parts[n-1]["text"].(string)
		tl.parts[n-1]["text"] = prev + text
		return
	}
	tl.parts = append(tl.parts, map[string]any{
		"type": "reasoning",
		"text": text,
	})
}

// appendText merges the chunk into the open text segment, or starts a new
// segment when the last part is something else (reasoning, a tool, a
// source, an artifact). The new segment after a tool result is the
// candidate final answer; every segment before the last process step is
// intermediate narration the UI folds into the chain of thought. Merging
// only into a trailing text part is what preserves that distinction —
// joining all text into one accumulated string (the registry snapshot)
// remains only for legacy char-cursor replay and context/title use.
func (tl *processTimeline) appendText(text string) {
	if tl == nil || text == "" {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	if n := len(tl.parts); n > 0 && tl.parts[n-1]["type"] == "text" {
		prev, _ := tl.parts[n-1]["text"].(string)
		tl.parts[n-1]["text"] = prev + text
		return
	}
	tl.parts = append(tl.parts, map[string]any{
		"type": "text",
		"text": text,
	})
}

// parseToolInput mirrors the persisted shape: valid JSON arguments stay
// structured, anything else travels as the raw string.
func parseToolInput(raw string) any {
	if json.Valid([]byte(raw)) {
		return json.RawMessage(raw)
	}
	return raw
}

// startTool opens the placeholder for a tool call whose first streaming
// fragment just arrived: the model is still generating the arguments
// (which for update_artifact is the whole document), but the step already
// exists — and following sources/artifacts land after it — while it runs.
// The arguments themselves are not accumulated here; the placeholder's
// input is filled in by openTool once ConcatMessages completes them.
func (tl *processTimeline) startTool(toolCallID, toolName string) {
	if tl == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	for _, part := range tl.parts {
		if part["type"] == "dynamic-tool" && part["toolCallId"] == toolCallID {
			if part["toolName"] == nil || part["toolName"] == "" {
				part["toolName"] = toolName
			}
			return
		}
	}
	tl.parts = append(tl.parts, map[string]any{
		"type":       "dynamic-tool",
		"toolCallId": toolCallID,
		"toolName":   toolName,
		"state":      "input-streaming",
		"input":      "",
	})
}

// setToolMeta stamps MCP display metadata (server id/name, icon URL, human
// title) onto the placeholder for a tool call, under the same wire names
// mergeMCPMeta uses in broadcasts. Called right after startTool/openTool/
// completeTool for MCP tools so the persisted part keeps the server's brand
// icon and readable name after a reload; a missing placeholder is ignored
// (the meta lands on the next openTool via the caller's repeat call).
func (tl *processTimeline) setToolMeta(toolCallID string, meta map[string]string) {
	if tl == nil || len(meta) == 0 {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	for _, part := range tl.parts {
		if part["type"] == "dynamic-tool" && part["toolCallId"] == toolCallID {
			for _, key := range []string{"mcpServerId", "mcpServerName", "mcpIconUrl", "title"} {
				if v := meta[key]; v != "" {
					part[key] = v
				}
			}
			return
		}
	}
}

// openTool records the completed arguments of a tool that is about to run,
// so the partial persistence shows it (and following sources/artifacts
// land after it) while it executes; completeTool fills the result in
// place. When startTool already opened the placeholder for this call, the
// placeholder is upgraded in place (state + completed input) instead of
// appending a duplicate step.
func (tl *processTimeline) openTool(toolCallID, toolName, input string) {
	if tl == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	for _, part := range tl.parts {
		if part["type"] == "dynamic-tool" && part["toolCallId"] == toolCallID {
			part["state"] = "input-available"
			part["input"] = parseToolInput(input)
			if part["toolName"] == nil || part["toolName"] == "" {
				part["toolName"] = toolName
			}
			return
		}
	}
	tl.parts = append(tl.parts, map[string]any{
		"type":       "dynamic-tool",
		"toolCallId": toolCallID,
		"toolName":   toolName,
		"state":      "input-available",
		"input":      parseToolInput(input),
	})
}

// completeTool records the output on the placeholder opened by openTool.
// When no placeholder exists (a tool that only ever reported a result),
// the finished part is appended at the current position.
func (tl *processTimeline) completeTool(toolCallID, toolName, input, output string) {
	if tl == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	for _, part := range tl.parts {
		if part["type"] == "dynamic-tool" && part["toolCallId"] == toolCallID {
			part["state"] = "output-available"
			part["output"] = output
			// Keep the completed arguments on the placeholder (the
			// startTool placeholder carries an empty input until the
			// call completes), so labels survive a reload.
			if input != "" {
				part["input"] = parseToolInput(input)
			}
			if part["toolName"] == nil || part["toolName"] == "" {
				part["toolName"] = toolName
			}
			return
		}
	}
	tl.parts = append(tl.parts, map[string]any{
		"type":       "dynamic-tool",
		"toolCallId": toolCallID,
		"toolName":   toolName,
		"state":      "output-available",
		"input":      parseToolInput(input),
		"output":     output,
	})
}

// appendSource records one citation at the current timeline position
// (during a tool execution, i.e. right after that tool's placeholder, so
// the UI can badge it under the step that produced it).
func (tl *processTimeline) appendSource(title, url string) {
	if tl == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	n := 0
	for _, part := range tl.parts {
		if part["type"] == "source-url" {
			n++
		}
	}
	tl.parts = append(tl.parts, map[string]any{
		"type":     "source-url",
		"sourceId": fmt.Sprintf("src_%d", n+1),
		"url":      url,
		"title":    title,
	})
}

// appendArtifact records one published artifact version at the current
// position, as a data-artifact part.
func (tl *processTimeline) appendArtifact(upd artifactUpdate) {
	if tl == nil {
		return
	}
	tl.mu.Lock()
	defer tl.mu.Unlock()
	tl.parts = append(tl.parts, map[string]any{
		"type": "data-artifact",
		"id":   fmt.Sprintf("artpart-%s-v%d", upd.ArtifactID, upd.Version),
		"data": map[string]any{
			"artifactId":   upd.ArtifactID,
			"title":        upd.Title,
			"artifactType": upd.ArtifactType,
			"version":      upd.Version,
		},
	})
}
