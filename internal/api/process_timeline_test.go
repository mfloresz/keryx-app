package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestProcessTimelineKeepsInterleaving pins the ordering contract: a run
// that thinks, calls a tool, thinks again and calls another tool persists
// segments in that order — consecutive reasoning chunks merge, a tool
// result updates its placeholder in place, and sources produced during a
// tool execution sit between the tool and the next reasoning segment.
func TestProcessTimelineKeepsInterleaving(t *testing.T) {
	tl := &processTimeline{}

	tl.appendReasoning("primera ")
	tl.appendReasoning("reflexión")
	tl.openTool("c1", "web_search", `{"query":"noticias de hoy"}`)
	tl.appendSource("Example", "https://example.com/a")
	tl.completeTool("c1", "web_search", `{"query":"noticias de hoy"}`, "resultados")
	tl.appendReasoning("segunda reflexión")
	tl.openTool("c2", "fetch_url", `{"url":"https://example.com/a"}`)
	tl.completeTool("c2", "fetch_url", `{"url":"https://example.com/a"}`, "contenido")

	parts := tl.partsSnapshot()
	if len(parts) != 5 {
		t.Fatalf("expected 5 parts, got %d: %v", len(parts), parts)
	}
	if parts[0]["type"] != "reasoning" || parts[0]["text"] != "primera reflexión" {
		t.Errorf("part 0 = %v, want merged first reasoning", parts[0])
	}
	if parts[1]["type"] != "dynamic-tool" || parts[1]["state"] != "output-available" || parts[1]["output"] != "resultados" {
		t.Errorf("part 1 = %v, want completed web_search in place", parts[1])
	}
	if parts[2]["type"] != "source-url" || parts[2]["url"] != "https://example.com/a" {
		t.Errorf("part 2 = %v, want the source right after its tool", parts[2])
	}
	if parts[3]["type"] != "reasoning" || parts[3]["text"] != "segunda reflexión" {
		t.Errorf("part 3 = %v, want the second reasoning as its own segment", parts[3])
	}
	if parts[4]["type"] != "dynamic-tool" || parts[4]["toolName"] != "fetch_url" {
		t.Errorf("part 4 = %v, want the fetch_url call last", parts[4])
	}
	if got := tl.reasoningText(); got != "primera reflexiónsegunda reflexión" {
		t.Errorf("reasoningText = %q", got)
	}
}

// TestStartToolUpgradesInPlace: the early placeholder opened by startTool
// (arguments still streaming) is upgraded by openTool with the completed
// input and finished by completeTool — one part, in place, never a
// duplicate step.
func TestStartToolUpgradesInPlace(t *testing.T) {
	tl := &processTimeline{}
	tl.startTool("c1", "update_artifact")
	tl.startTool("c1", "update_artifact") // duplicate announcement is a no-op

	parts := tl.partsSnapshot()
	if len(parts) != 1 || parts[0]["state"] != "input-streaming" || parts[0]["input"] != "" {
		t.Fatalf("streaming placeholder = %v", parts)
	}

	tl.openTool("c1", "update_artifact", `{"title":"Revolución Mexicana","content":"<p>hola</p>"}`)
	parts = tl.partsSnapshot()
	if len(parts) != 1 || parts[0]["state"] != "input-available" {
		t.Fatalf("after openTool = %v, want one input-available part", parts)
	}
	rawInput, _ := parts[0]["input"].(json.RawMessage)
	if !strings.Contains(string(rawInput), "Revolución Mexicana") {
		t.Errorf("input after openTool = %v, want the completed arguments", parts[0]["input"])
	}

	tl.completeTool("c1", "update_artifact", `{"title":"Revolución Mexicana","content":"<p>hola</p>"}`, "saved")
	parts = tl.partsSnapshot()
	if len(parts) != 1 || parts[0]["state"] != "output-available" || parts[0]["output"] != "saved" {
		t.Fatalf("after completeTool = %v", parts)
	}
}

// TestSetToolMetaStampsMcpFields: MCP display metadata lands on the tool
// placeholder (and survives open/complete upgrades) so a reload keeps the
// server icon and human title; unknown calls and empty values are ignored.
func TestSetToolMetaStampsMcpFields(t *testing.T) {
	tl := &processTimeline{}
	tl.startTool("c1", "mcp_erank_get_bulk_keyword_stats")
	tl.setToolMeta("c1", map[string]string{
		"mcpServerId": "srv_erank", "mcpServerName": "erank",
		"mcpIconUrl": "/api/mcp-servers/srv_erank/icon", "title": "Get Bulk Keyword Stats",
		"bogus": "ignored",
	})
	tl.openTool("c1", "mcp_erank_get_bulk_keyword_stats", `{"keywords":[]}`)
	tl.completeTool("c1", "mcp_erank_get_bulk_keyword_stats", `{"keywords":[]}`, "ok")
	tl.setToolMeta("missing", map[string]string{"title": "nope"})

	parts := tl.partsSnapshot()
	if len(parts) != 1 {
		t.Fatalf("parts = %v, want the single tool part", parts)
	}
	part := parts[0]
	if part["mcpServerId"] != "srv_erank" || part["mcpServerName"] != "erank" ||
		part["mcpIconUrl"] != "/api/mcp-servers/srv_erank/icon" || part["title"] != "Get Bulk Keyword Stats" {
		t.Errorf("MCP meta on part = %v", part)
	}
	if _, ok := part["bogus"]; ok {
		t.Errorf("unknown meta key persisted: %v", part)
	}

	// The reconnect prologue re-emits the persisted meta on its events.
	events := timelinePrologueEvents(parts)
	found := false
	for _, ev := range events {
		if ev.event == "tool_call" && ev.extra["mcpIconUrl"] == "/api/mcp-servers/srv_erank/icon" &&
			ev.extra["title"] == "Get Bulk Keyword Stats" {
			found = true
		}
	}
	if !found {
		t.Errorf("prologue events = %v, want tool_call carrying MCP meta", events)
	}
}

// TestTimelinePrologueStreamingTool: a tool whose arguments are still
// streaming rebuilds as tool_call_start (plus the persisted input
// fragment, if any) so live deltas have a partial call to append to;
// completed tools keep the tool_call shape.
func TestTimelinePrologueStreamingTool(t *testing.T) {
	tl := &processTimeline{}
	tl.startTool("c1", "update_artifact")
	tl.openTool("c2", "web_search", `{"query":"clima"}`)

	events := timelinePrologueEvents(tl.partsSnapshot())
	got := make([]string, len(events))
	for i, ev := range events {
		got[i] = ev.event
	}
	if strings.Join(got, ",") != "tool_call_start,tool_call" {
		t.Fatalf("prologue events = %v, want tool_call_start,tool_call", got)
	}
	if events[0].extra["name"] != "update_artifact" || events[0].extra["toolCallId"] != "c1" {
		t.Errorf("tool_call_start event = %v", events[0].extra)
	}
}

// TestAssistantMessageOrderedPersistsPartOrder verifies the persisted
// message keeps the timeline order with the final text part last, so a
// reopened chat shows thinking and tools interleaved as they happened.
func TestAssistantMessageOrderedPersistsPartOrder(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "timeline@example.com")
	chatID := createTestChat(t, env, u.User.ID)

	tl := &processTimeline{}
	tl.appendReasoning("antes de buscar")
	tl.openTool("c1", "web_search", `{"query":"clima"}`)
	tl.completeTool("c1", "web_search", `{"query":"clima"}`, "soleado")
	tl.appendReasoning("después de buscar")

	env.server.appendAssistantMessageOrdered(
		chatID, u.User.ID, "msg_1", "La respuesta", tl.partsSnapshot(),
	)

	chat, err := env.store.GetChat(chatID, u.User.ID)
	if err != nil {
		t.Fatalf("get chat: %v", err)
	}
	var messages []struct {
		Parts []map[string]any `json:"parts"`
	}
	if err := json.Unmarshal(chat.Messages, &messages); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}
	parts := messages[0].Parts
	wantTypes := []string{"reasoning", "dynamic-tool", "reasoning", "text"}
	if len(parts) != len(wantTypes) {
		t.Fatalf("expected %d parts %v, got %d: %v", len(wantTypes), wantTypes, len(parts), parts)
	}
	for i, want := range wantTypes {
		if parts[i]["type"] != want {
			t.Errorf("part %d type = %v, want %v", i, parts[i]["type"], want)
		}
	}
	if parts[3]["text"] != "La respuesta" {
		t.Errorf("final part = %v, want the answer text last", parts[3])
	}
}

// TestTimelineLabelStrippedForMcp pins the UI-only label contract: the
// exposed MCP schema advertises the optional label, but the arguments
// forwarded to the server never carry it.
func TestTimelineLabelStrippedForMcp(t *testing.T) {
	schema := withTimelineLabel(`{"type":"object","properties":{"q":{"type":"string"}}}`)
	if !strings.Contains(schema, `"label"`) {
		t.Errorf("schema missing label property: %s", schema)
	}
	// A schema that already defines label is left untouched.
	own := `{"type":"object","properties":{"label":{"type":"string","description":"mine"}}}`
	if got := withTimelineLabel(own); got != own {
		t.Errorf("custom label schema changed: %s", got)
	}

	stripped := stripTimelineLabel(json.RawMessage(`{"q":"x","label":"Buscando x"}`))
	if strings.Contains(string(stripped), "label") {
		t.Errorf("label leaked to the MCP server: %s", stripped)
	}
	if !strings.Contains(string(stripped), `"q":"x"`) {
		t.Errorf("real arguments altered: %s", stripped)
	}
	unchanged := json.RawMessage(`{"q":"x"}`)
	if got := stripTimelineLabel(unchanged); string(got) != string(unchanged) {
		t.Errorf("label-less input changed: %s", got)
	}
}

// TestTimelinePrologueEventsPreserveOrder pins the reconnect fallback: the
// ordered timeline is converted back into wire events in production
// order — reasoning, tool call + result, source, reasoning, running tool
// (call only), artifact — so a client whose seq ring trimmed can still
// rebuild every step in place.
func TestTimelinePrologueEventsPreserveOrder(t *testing.T) {
	tl := &processTimeline{}
	tl.appendReasoning("antes")
	tl.openTool("c1", "web_search", `{"query":"clima"}`)
	tl.appendSource("Example", "https://example.com/a")
	tl.completeTool("c1", "web_search", `{"query":"clima"}`, "soleado")
	tl.appendReasoning("después")
	tl.openTool("c2", "fetch_url", `{"url":"https://example.com/a"}`)
	tl.appendArtifact(artifactUpdate{ArtifactID: "art_1", Title: "Demo", ArtifactType: "html", Version: 2})

	events := timelinePrologueEvents(tl.partsSnapshot())
	got := make([]string, len(events))
	for i, ev := range events {
		got[i] = ev.event
	}
	want := []string{"reasoning", "tool_call", "source", "tool_result", "reasoning", "tool_call", "artifact"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("prologue events = %v, want %v", got, want)
	}
	if events[1].extra["name"] != "web_search" || !strings.Contains(events[1].extra["input"], "clima") {
		t.Errorf("tool_call event = %v", events[1].extra)
	}
	if events[3].extra["output"] != "soleado" {
		t.Errorf("tool_result event = %v", events[3].extra)
	}
	// The fetch_url tool is still running: call only, no result.
	foundFetchResult := false
	for _, ev := range events {
		if ev.event == "tool_result" && ev.extra["name"] == "fetch_url" {
			foundFetchResult = true
		}
	}
	if foundFetchResult {
		t.Error("running tool must not get a synthetic result")
	}
	if events[6].extra["version"] != "2" || events[6].extra["title"] != "Demo" {
		t.Errorf("artifact event = %v", events[6].extra)
	}
}

// TestRingIsCompleteAfterTrim: replay-from-start is faithful only while
// the ring still starts at seq 1.
func TestRingIsCompleteAfterTrim(t *testing.T) {
	r := newStreamRegistry()
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	as := r.register("chat_ring_complete", "m1", cancel)

	if !as.ringIsComplete() {
		t.Fatal("empty ring should be complete")
	}
	as.append("text", "x")
	if !as.ringIsComplete() {
		t.Fatal("ring starting at seq 1 should be complete")
	}
	for range eventRingCap + 5 {
		as.append("text", "x")
	}
	if as.ringIsComplete() {
		t.Fatal("trimmed ring must report incomplete")
	}
}

// TestReconnectSinceSeqZeroReplaysAllSteps pins the page-reload contract:
// a fresh client asking for sinceSeq=0 receives the run's whole event log
// in order — reasoning segments and tool calls included — instead of the
// old aggregated snapshot that dropped every pre-reload tool call.
func TestReconnectSinceSeqZeroReplaysAllSteps(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "reconnect@example.com")
	chatID := createTestChat(t, env, u.User.ID)

	active := env.server.activeStreams.register(chatID, "m1", func() {})
	active.append("reasoning", "antes de buscar")
	active.broadcast("tool_call", map[string]string{
		"name": "web_search", "toolCallId": "c1", "input": `{"query":"clima"}`,
	})
	active.broadcast("tool_result", map[string]string{
		"name": "web_search", "toolCallId": "c1", "output": "soleado",
	})
	active.append("reasoning", "después de buscar")
	active.append("text", "respuesta")
	active.broadcastFinish("finish", nil)

	req := httptest.NewRequest("GET", "/api/chats/"+chatID+"/stream?sinceSeq=0", nil)
	req.SetPathValue("id", chatID)
	req = req.WithContext(context.WithValue(req.Context(), contextKeyUserID, u.User.ID))
	rec := httptest.NewRecorder()

	env.server.handleReconnectStream(rec, req)

	body := rec.Body.String()
	order := []string{"antes de buscar", "tool_call", "tool_result", "después de buscar", "respuesta"}
	prev := -1
	for _, needle := range order {
		idx := strings.Index(body, needle)
		if idx < 0 {
			t.Fatalf("replay missing %q in body:\n%s", needle, body)
		}
		if idx < prev {
			t.Fatalf("replay out of order at %q:\n%s", needle, body)
		}
		prev = idx
	}
	if !strings.Contains(body, `"finish"`) {
		t.Fatalf("expected a finish event in replay:\n%s", body)
	}
	if strings.Contains(body, "reasoning_snapshot") {
		t.Fatalf("sinceSeq=0 must replay the log, not the snapshot:\n%s", body)
	}
}

// TestProcessTimelineTextSegmentsStaySeparate pins the intermediate-text
// contract: narration emitted before a tool call and the answer emitted
// after the tool result are separate text segments in place — never one
// glued string — while consecutive chunks of one segment still merge.
func TestProcessTimelineTextSegmentsStaySeparate(t *testing.T) {
	tl := &processTimeline{}

	tl.appendText("Voy a crear la página. ")
	tl.appendText("Estética editorial de lujo.")
	tl.openTool("c1", "update_artifact", `{"title":"Demo"}`)
	tl.completeTool("c1", "update_artifact", `{"title":"Demo"}`, "saved")
	tl.appendText("La página está lista.")

	parts := tl.partsSnapshot()
	wantTypes := []string{"text", "dynamic-tool", "text"}
	if len(parts) != len(wantTypes) {
		t.Fatalf("expected parts %v, got %d: %v", wantTypes, len(parts), parts)
	}
	for i, want := range wantTypes {
		if parts[i]["type"] != want {
			t.Errorf("part %d type = %v, want %v", i, parts[i]["type"], want)
		}
	}
	if parts[0]["text"] != "Voy a crear la página. Estética editorial de lujo." {
		t.Errorf("intermediate segment = %q, want the merged pre-tool narration", parts[0]["text"])
	}
	if parts[2]["text"] != "La página está lista." {
		t.Errorf("final segment = %q, want only the post-tool answer", parts[2]["text"])
	}
}

// TestAssistantMessageOrderedPersistsTextSegments: the persisted message
// keeps the intermediate segment before the tool and the final segment
// after it, instead of appending one accumulated text part at the end.
func TestAssistantMessageOrderedPersistsTextSegments(t *testing.T) {
	env := newAPITestEnv(t)
	u := testUser(t, env, "textsegments@example.com")
	chatID := createTestChat(t, env, u.User.ID)

	tl := &processTimeline{}
	tl.appendText("Voy a buscar el clima.")
	tl.openTool("c1", "web_search", `{"query":"clima"}`)
	tl.completeTool("c1", "web_search", `{"query":"clima"}`, "soleado")
	tl.appendText("Hace sol.")

	env.server.appendAssistantMessageOrdered(
		chatID, u.User.ID, "msg_1",
		"Voy a buscar el clima.Hace sol.", // accumulated, as callers pass it
		tl.partsSnapshot(),
	)

	chat, err := env.store.GetChat(chatID, u.User.ID)
	if err != nil {
		t.Fatalf("get chat: %v", err)
	}
	var messages []struct {
		Parts []map[string]any `json:"parts"`
	}
	if err := json.Unmarshal(chat.Messages, &messages); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}
	parts := messages[0].Parts
	wantTypes := []string{"text", "dynamic-tool", "text"}
	if len(parts) != len(wantTypes) {
		t.Fatalf("expected %d parts %v, got %d: %v", len(wantTypes), wantTypes, len(parts), parts)
	}
	for i, want := range wantTypes {
		if parts[i]["type"] != want {
			t.Errorf("part %d type = %v, want %v", i, parts[i]["type"], want)
		}
	}
	if parts[0]["text"] != "Voy a buscar el clima." {
		t.Errorf("intermediate part = %v, want its own segment", parts[0])
	}
	if parts[2]["text"] != "Hace sol." {
		t.Errorf("final part = %v, want only the post-tool answer", parts[2])
	}
}

// TestTimelinePrologueEventsIncludeTextSegments: the reconnect fallback
// replays text segments at their own positions — intermediate narration
// before the tool call, final answer after the (deferred) tool result.
func TestTimelinePrologueEventsIncludeTextSegments(t *testing.T) {
	tl := &processTimeline{}
	tl.appendText("Voy a buscar.")
	tl.openTool("c1", "web_search", `{"query":"clima"}`)
	tl.completeTool("c1", "web_search", `{"query":"clima"}`, "soleado")
	tl.appendText("Hace sol.")

	events := timelinePrologueEvents(tl.partsSnapshot())
	got := make([]string, len(events))
	for i, ev := range events {
		got[i] = ev.event
	}
	want := []string{"text", "tool_call", "tool_result", "text"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("prologue events = %v, want %v", got, want)
	}
	if events[0].extra["text"] != "Voy a buscar." || events[3].extra["text"] != "Hace sol." {
		t.Errorf("prologue text segments out of place: %q / %q", events[0].extra["text"], events[3].extra["text"])
	}
}
