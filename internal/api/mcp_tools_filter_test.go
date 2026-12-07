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
	ts := fakeTwoToolMCPServer(t)
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		Name:          "fake",
		URL:           ts.URL,
		Enabled:       true,
		DisabledTools: []string{"echo"},
	}); err != nil {
		t.Fatalf("create mcp server: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	defs, _ := env.server.mcpToolSet(ctx, true)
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
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		Name: "krea", URL: "https://api.krea.ai/mcp", Enabled: true,
		Instructions: "Always poll async jobs until completed",
	}); err != nil {
		t.Fatalf("create krea: %v", err)
	}
	if _, err := env.store.CreateMcpServer(&store.McpServer{
		Name: "unused", URL: "https://example.com/mcp", Enabled: true,
		Instructions: "SHOULD_NOT_APPEAR",
	}); err != nil {
		t.Fatalf("create unused: %v", err)
	}

	refs := map[string]mcpToolRef{
		"mcp_krea_echo": {serverName: "krea"},
	}
	section := env.server.mcpServerInstructionsSection(refs)
	if !strings.Contains(section, "Always poll async jobs until completed") || !strings.Contains(section, "krea") {
		t.Fatalf("section missing krea instructions:\n%s", section)
	}
	if strings.Contains(section, "SHOULD_NOT_APPEAR") {
		t.Fatalf("instructions from an unused server leaked into the run:\n%s", section)
	}
	if got := env.server.mcpServerInstructionsSection(nil); got != "" {
		t.Fatalf("empty refs must yield empty section, got %q", got)
	}
}
