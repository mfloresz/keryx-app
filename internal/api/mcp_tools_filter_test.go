package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"

	"keryx-server/internal/store"
)

func fakeTwoToolMCPServer(t *testing.T) *httptest.Server {
	t.Helper()
	s := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "1"}, nil)
	for _, name := range []string{"echo", "other"} {
		toolName := name
		s.AddTool(&sdkmcp.Tool{
			Name:        toolName,
			Description: toolName + " tool",
			InputSchema: json.RawMessage(`{"type":"object","properties":{}}`),
		}, func(_ context.Context, _ *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
			return &sdkmcp.CallToolResult{
				Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: toolName + " result"}},
			}, nil
		})
	}
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return s }, &sdkmcp.StreamableHTTPOptions{JSONResponse: true})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts
}

// Disabled tools (admin opt-out) must never reach the model: discovery
// filters them before definitions are built.
func TestMcpToolSetSkipsDisabledTools(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "mcp-owner@example.com")
	ts := fakeTwoToolMCPServer(t)
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		OwnerID:       owner.User.ID,
		Name:          "fake",
		URL:           ts.URL,
		Enabled:       true,
		DisabledTools: []string{"echo"},
	}); err != nil {
		t.Fatalf("create mcp server: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defs, _ := env.server.mcpToolSet(ctx, owner.User.ID, true, nil)
	// Another user gets none of these tools.
	other := testUser(t, env, "mcp-other@example.com")
	otherDefs, _ := env.server.mcpToolSet(ctx, other.User.ID, true, nil)
	if len(otherDefs) != 0 {
		t.Fatalf("other user's tool defs = %v, want none", otherDefs)
	}
	var names []string
	for _, d := range defs {
		names = append(names, d.Name)
	}
	if len(names) != 1 || names[0] != "mcp_fake_other" {
		t.Fatalf("tool defs = %v, want only mcp_fake_other", names)
	}
}

// Per-server instructions are injected only for servers whose tools are
// present in the run — they do not bloat runs that do not use that server.
func TestMcpServerInstructionsSection(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "mcp-instructions-owner@example.com")
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		OwnerID: owner.User.ID,
		Name:    "krea", URL: "https://api.krea.ai/mcp", Enabled: true,
		Instructions: "Always poll async jobs until completed",
	}); err != nil {
		t.Fatalf("create krea: %v", err)
	}
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		OwnerID: owner.User.ID,
		Name:    "unused", URL: "https://example.com/mcp", Enabled: true,
		Instructions: "SHOULD_NOT_APPEAR",
	}); err != nil {
		t.Fatalf("create unused: %v", err)
	}

	refs := map[string]mcpToolRef{
		"mcp_krea_echo": {serverName: "krea"},
	}
	section := env.server.mcpServerInstructionsSection(owner.User.ID, refs)
	if !strings.Contains(section, "Always poll async jobs until completed") || !strings.Contains(section, "krea") {
		t.Fatalf("section missing krea instructions:\n%s", section)
	}
	if strings.Contains(section, "SHOULD_NOT_APPEAR") {
		t.Fatalf("instructions from an unused server leaked into the run:\n%s", section)
	}
	if got := env.server.mcpServerInstructionsSection(owner.User.ID, nil); got != "" {
		t.Fatalf("empty refs must yield empty section, got %q", got)
	}
	// Another user's run never receives this owner's instructions.
	if got := env.server.mcpServerInstructionsSection("someone-else", refs); got != "" {
		t.Fatalf("foreign instructions leaked to another user: %q", got)
	}
}

// MCP tools are opt-in for interactive chats: the composer passes the
// pinned server ids (possibly none). A nil allowlist keeps every enabled
// server (internal/agent work); a non-nil one — even empty — offers only
// the listed servers, and unknown ids match nothing.
func TestMcpToolSetOptInByServerIDs(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "mcp-optin-owner@example.com")
	ts := fakeTwoToolMCPServer(t)
	mk := func(name string) string {
		srv, err := env.store.CreateMcpServer(&store.McpServer{
			OwnerID: owner.User.ID,
			Name:    name,
			URL:     ts.URL,
			Enabled: true,
		})
		if err != nil {
			t.Fatalf("create mcp server %s: %v", name, err)
		}
		return srv.ID
	}
	alphaID := mk("alpha")
	mk("beta")

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Nobody pinned anything: the model never sees any MCP tool.
	defs, refs := env.server.mcpToolSet(ctx, owner.User.ID, true, []string{})
	if len(defs) != 0 || len(refs) != 0 {
		t.Fatalf("empty allowlist: defs=%v refs=%v, want none", defs, refs)
	}

	// Only alpha pinned: only alpha's tools (and dispatch refs) survive.
	defs, refs = env.server.mcpToolSet(ctx, owner.User.ID, true, []string{alphaID})
	if len(defs) != 2 {
		t.Fatalf("alpha-only defs = %v, want 2 tools", defs)
	}
	for _, d := range defs {
		if !strings.HasPrefix(d.Name, "mcp_alpha_") {
			t.Fatalf("alpha-only defs leaked another server: %v", d.Name)
		}
		if ref, ok := refs[d.Name]; !ok || ref.serverID != alphaID {
			t.Fatalf("refs[%s] = %v, want alpha's ref", d.Name, refs[d.Name])
		}
	}

	// Unknown ids are ignored rather than failing the run.
	defs, _ = env.server.mcpToolSet(ctx, owner.User.ID, true, []string{"no-such-server"})
	if len(defs) != 0 {
		t.Fatalf("unknown-id defs = %v, want none", defs)
	}

	// Nil allowlist (agent work / gallery): every enabled server.
	defs, _ = env.server.mcpToolSet(ctx, owner.User.ID, true, nil)
	if len(defs) != 4 {
		t.Fatalf("nil allowlist defs = %v, want 4 tools from both servers", defs)
	}
}

// TestMergeMcpMeta pins the display-metadata broadcast contract: MCP tools
// get server id/name plus icon/title when present, first-party tools pass
// through untouched.
func TestMergeMcpMeta(t *testing.T) {
	refs := map[string]mcpToolRef{
		"mcp_erank_get_stats": {
			serverID: "srv1", serverName: "erank", remoteName: "get_stats",
			Title: "Get Stats", IconURL: "/api/mcp-servers/srv1/icon",
		},
		"mcp_bare_ping": {serverID: "srv2", serverName: "bare", remoteName: "ping"},
	}

	extra := mergeMcpMeta(map[string]string{"name": "mcp_erank_get_stats"}, refs, "mcp_erank_get_stats")
	if extra["mcpServerId"] != "srv1" || extra["mcpServerName"] != "erank" ||
		extra["mcpIconUrl"] != "/api/mcp-servers/srv1/icon" || extra["title"] != "Get Stats" {
		t.Errorf("extra = %v, want full MCP meta", extra)
	}

	bare := mergeMcpMeta(map[string]string{"name": "mcp_bare_ping"}, refs, "mcp_bare_ping")
	if bare["mcpServerId"] != "srv2" {
		t.Errorf("bare extra = %v, want server id", bare)
	}
	if _, ok := bare["mcpIconUrl"]; ok {
		t.Errorf("bare extra = %v, must omit icon when the server has none", bare)
	}
	if _, ok := bare["title"]; ok {
		t.Errorf("bare extra = %v, must omit title when the server provides none", bare)
	}

	plain := mergeMcpMeta(map[string]string{"name": "web_search"}, refs, "web_search")
	if len(plain) != 1 {
		t.Errorf("plain extra = %v, want untouched", plain)
	}
	if got := mcpMetaMap(refs, "web_search"); got != nil {
		t.Errorf("mcpMetaMap(web_search) = %v, want nil", got)
	}
}
