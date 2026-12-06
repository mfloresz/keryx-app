package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

type rpcIn struct {
	Method string          `json:"method"`
	ID     *int64          `json:"id,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

func testMcpServer(t *testing.T, sse bool) *httptest.Server {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in rpcIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("decode rpc: %v", err)
		}
		w.Header().Set("Mcp-Session-Id", "sess-1")
		write := func(payload string) {
			if sse {
				w.Header().Set("Content-Type", "text/event-stream")
				w.Write([]byte("event: message\ndata: " + payload + "\n\n"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(payload))
		}
		id := int64(0)
		if in.ID != nil {
			id = *in.ID
		}
		switch in.Method {
		case "initialize":
			write(`{"jsonrpc":"2.0","id":` + itoa(id) + `,"result":{"protocolVersion":"2025-03-26","capabilities":{},"serverInfo":{"name":"fake","version":"1"}}}`)
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			write(`{"jsonrpc":"2.0","id":` + itoa(id) + `,"result":{"tools":[{"name":"echo","description":"Echo back","inputSchema":{"type":"object","properties":{"text":{"type":"string"}}},"annotations":{"destructiveHint":true}}]}}`)
		case "tools/call":
			write(`{"jsonrpc":"2.0","id":` + itoa(id) + `,"result":{"content":[{"type":"text","text":"echoed: hello"}]}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func TestMcpClientListAndCall(t *testing.T) {
	for _, sse := range []bool{false, true} {
		srv := testMcpServer(t, sse)
		client := NewClient(srv.URL, nil)
		ctx := context.Background()

		tools, err := client.ListTools(ctx)
		if err != nil {
			t.Fatalf("sse=%v ListTools: %v", sse, err)
		}
		if len(tools) != 1 || tools[0].Name != "echo" || tools[0].Annotations == nil || !tools[0].Annotations.DestructiveHint {
			t.Fatalf("sse=%v tools = %+v", sse, tools)
		}

		out, err := client.CallTool(ctx, "echo", json.RawMessage(`{"text":"hello"}`))
		if err != nil {
			t.Fatalf("sse=%v CallTool: %v", sse, err)
		}
		if !strings.Contains(out, "echoed: hello") {
			t.Fatalf("sse=%v output = %q", sse, out)
		}
	}
}
