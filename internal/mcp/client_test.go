package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// TestConvertToolTitlePrecedence pins the MCP display-title resolution:
// tool.title wins, then annotations.title, then empty (callers fall back
// to the tool name).
func TestConvertToolTitlePrecedence(t *testing.T) {
	cases := []struct {
		name string
		tool *sdkmcp.Tool
		want string
	}{
		{
			name: "tool title wins",
			tool: &sdkmcp.Tool{Name: "get_bulk_keyword_stats", Title: "Get Bulk Keyword Stats",
				Annotations: &sdkmcp.ToolAnnotations{Title: "Annotation title"}},
			want: "Get Bulk Keyword Stats",
		},
		{
			name: "annotation title fallback",
			tool: &sdkmcp.Tool{Name: "search", Annotations: &sdkmcp.ToolAnnotations{Title: "Search"}},
			want: "Search",
		},
		{
			name: "no title anywhere",
			tool: &sdkmcp.Tool{Name: "search"},
			want: "",
		},
	}
	for _, tc := range cases {
		converted, err := convertTool(tc.tool)
		if err != nil {
			t.Fatalf("%s: convertTool: %v", tc.name, err)
		}
		if got := converted.Title; got != tc.want {
			t.Errorf("%s: Title = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// fakeSdkServer is a real MCP server (official SDK) with one destructive
// "echo" tool, served over both HTTP tests and the stdio test process.
func fakeSdkServer() *sdkmcp.Server {
	s := sdkmcp.NewServer(&sdkmcp.Implementation{Name: "fake", Version: "1"}, nil)
	s.AddTool(&sdkmcp.Tool{
		Name:        "echo",
		Description: "Echo back",
		InputSchema: json.RawMessage(`{"type":"object","properties":{"text":{"type":"string"}}}`),
		Annotations: &sdkmcp.ToolAnnotations{DestructiveHint: new(true)},
	}, func(_ context.Context, req *sdkmcp.CallToolRequest) (*sdkmcp.CallToolResult, error) {
		text := ""
		var args map[string]any
		if err := json.Unmarshal(req.Params.Arguments, &args); err == nil {
			if v, ok := args["text"].(string); ok {
				text = v
			}
		}
		return &sdkmcp.CallToolResult{
			Content: []sdkmcp.Content{&sdkmcp.TextContent{Text: "echoed: " + text}},
		}, nil
	})
	return s
}

func testSdkHttpServer(t *testing.T, jsonResponse bool) *httptest.Server {
	t.Helper()
	srv := fakeSdkServer()
	handler := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return srv }, &sdkmcp.StreamableHTTPOptions{
		JSONResponse: jsonResponse,
	})
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)
	return ts
}

func TestMain(m *testing.M) {
	// Re-exec'd as the stdio MCP server process by TestMCPClientStdio:
	// speak the protocol on stdout until the client goes away.
	if os.Getenv("KERYX_MCP_TEST_STDIO") == "1" {
		sess, err := fakeSdkServer().Connect(context.Background(), &sdkmcp.StdioTransport{}, nil)
		if err != nil {
			os.Exit(1)
		}
		_ = sess.Wait()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestMCPClientListAndCall(t *testing.T) {
	for _, jsonResp := range []bool{true, false} {
		ts := testSdkHttpServer(t, jsonResp)
		client := NewClient(ts.URL, nil)
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)

		tools, err := client.ListTools(ctx)
		if err != nil {
			t.Fatalf("json=%v ListTools: %v", jsonResp, err)
		}
		if len(tools) != 1 || tools[0].Name != "echo" || tools[0].Annotations == nil || !tools[0].Annotations.DestructiveHint {
			t.Fatalf("json=%v tools = %+v", jsonResp, tools)
		}

		out, err := client.CallTool(ctx, "echo", json.RawMessage(`{"text":"hello"}`))
		cancel()
		if err != nil {
			t.Fatalf("json=%v CallTool: %v", jsonResp, err)
		}
		if !strings.Contains(out, "echoed: hello") {
			t.Fatalf("json=%v output = %q", jsonResp, out)
		}
	}
}

// flakyDialTransport fails the first tools/call POST with the shape a
// transient DNS timeout produces (dial error wrapping a DNSError, as
// net/http surfaces it) and delegates everything else.
type flakyDialTransport struct {
	mu           sync.Mutex
	callAttempts int
}

func (f *flakyDialTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		data, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(data))
		if strings.Contains(string(data), `"tools/call"`) {
			f.mu.Lock()
			f.callAttempts++
			attempt := f.callAttempts
			f.mu.Unlock()
			if attempt == 1 {
				return nil, &url.Error{Op: "Post", URL: req.URL.String(), Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}}}
			}
		}
	}
	return http.DefaultTransport.RoundTrip(req)
}

// A DNS/dial failure proves the request never reached the server (seen in
// production as a resolver timeout against a remote MCP server), so
// CallTool retries it once instead of failing the model's turn.
func TestMCPClientCallToolRetriesNeverSent(t *testing.T) {
	ts := testSdkHttpServer(t, true)
	flaky := &flakyDialTransport{}
	client := NewClient(ts.URL, nil)
	client.HTTP = &http.Client{Transport: flaky}
	defer client.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, err := client.CallTool(ctx, "echo", json.RawMessage(`{"text":"hello"}`))
	if err != nil {
		t.Fatalf("CallTool with transient DNS failure: %v", err)
	}
	if !strings.Contains(out, "echoed: hello") {
		t.Fatalf("output = %q", out)
	}
	flaky.mu.Lock()
	attempts := flaky.callAttempts
	flaky.mu.Unlock()
	if attempts != 2 {
		t.Fatalf("tools/call attempts = %d, want 2 (initial + one retry)", attempts)
	}
}

func TestNeverSentClassification(t *testing.T) {
	dnsErr := fmt.Errorf("sending: %w", &url.Error{Op: "Post", URL: "https://mcp.example/mcp", Err: &net.OpError{Op: "dial", Err: &net.DNSError{Err: "i/o timeout", IsTimeout: true}}})
	if !neverSent(dnsErr) {
		t.Fatal("DNS timeout chain must classify as never sent")
	}
	if !neverSent(&net.OpError{Op: "dial", Err: errors.New("connection refused")}) {
		t.Fatal("dial failure must classify as never sent")
	}
	if neverSent(errors.New("server exploded")) {
		t.Fatal("generic errors must not classify as never sent")
	}
	if neverSent(&net.OpError{Op: "read", Err: errors.New("connection reset")}) {
		t.Fatal("read failures may have executed server-side and must not classify as never sent")
	}
}

func TestMCPClientSendsConfiguredHeaders(t *testing.T) {
	srv := fakeSdkServer()
	inner := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return srv }, &sdkmcp.StreamableHTTPOptions{JSONResponse: true})
	sawHeader := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") == "secret" {
			sawHeader = true
		}
		inner.ServeHTTP(w, r)
	}))
	defer ts.Close()

	client := NewClient(ts.URL, map[string]string{"X-Api-Key": "secret"})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, err := client.ListTools(ctx); err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if !sawHeader {
		t.Fatal("server never received the configured X-Api-Key header")
	}
}

func TestMCPClientStdio(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	client := NewClientFromConfig(Config{
		Command: exe,
		Args:    []string{"-test.run=^$"},
		Env:     map[string]string{"KERYX_MCP_TEST_STDIO": "1"},
	})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools (stdio): %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" || tools[0].Annotations == nil || !tools[0].Annotations.DestructiveHint {
		t.Fatalf("tools = %+v", tools)
	}
	out, err := client.CallTool(ctx, "echo", json.RawMessage(`{"text":"hello"}`))
	if err != nil {
		t.Fatalf("CallTool (stdio): %v", err)
	}
	if !strings.Contains(out, "echoed: hello") {
		t.Fatalf("output = %q", out)
	}
}

// fakeOAuthHandler mimics an SDK OAuthHandler whose token becomes available
// only after Authorize runs (the transport's 401 -> Authorize -> retry path).
type fakeOAuthHandler struct {
	mu         sync.Mutex
	token      string
	authorizeN int
}

func (h *fakeOAuthHandler) TokenSource(context.Context) (oauth2.TokenSource, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.token == "" {
		return nil, nil
	}
	return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: h.token}), nil
}

func (h *fakeOAuthHandler) Authorize(_ context.Context, _ *http.Request, resp *http.Response) error {
	defer resp.Body.Close()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.authorizeN++
	h.token = "tok123"
	return nil
}

func TestMCPClientOAuthAuthorizeRetry(t *testing.T) {
	srv := fakeSdkServer()
	inner := sdkmcp.NewStreamableHTTPHandler(func(*http.Request) *sdkmcp.Server { return srv }, &sdkmcp.StreamableHTTPOptions{JSONResponse: true})
	sawAuth := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer tok123" {
			sawAuth = true
		} else {
			w.Header().Set("WWW-Authenticate", `Bearer realm="test"`)
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		inner.ServeHTTP(w, r)
	}))
	defer ts.Close()

	handler := &fakeOAuthHandler{}
	client := NewClientFromConfig(Config{URL: ts.URL, OAuthHandler: handler})
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("ListTools with OAuth authorize retry: %v", err)
	}
	if len(tools) != 1 || tools[0].Name != "echo" {
		t.Fatalf("tools = %+v", tools)
	}
	handler.mu.Lock()
	calls := handler.authorizeN
	handler.mu.Unlock()
	if calls != 1 {
		t.Fatalf("Authorize called %d times, want 1", calls)
	}
	if !sawAuth {
		t.Fatal("server never saw the authorized request")
	}
}

// --- Raw-protocol fakes for failure modes a well-behaved SDK server will
// not produce (cursor cycles, initialize RPC errors). ---

type rpcIn struct {
	Method string          `json:"method"`
	ID     *int64          `json:"id,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func rpcID(in rpcIn) int64 {
	if in.ID != nil {
		return *in.ID
	}
	return 0
}

func TestMCPClientListToolsRepeatedCursorFails(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var in rpcIn
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			t.Errorf("decode rpc: %v", err)
		}
		w.Header().Set("Mcp-Session-Id", "sess-1")
		w.Header().Set("Content-Type", "application/json")
		switch in.Method {
		case "initialize":
			w.Write([]byte(`{"jsonrpc":"2.0","id":` + itoa(rpcID(in)) + `,"result":{"protocolVersion":"2025-03-26","capabilities":{},"serverInfo":{"name":"fake","version":"1"}}}`))
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			// Always promises the same next page: the client must not
			// loop appending duplicates.
			w.Write([]byte(`{"jsonrpc":"2.0","id":` + itoa(rpcID(in)) + `,"result":{"tools":[{"name":"echo","description":"Echo","inputSchema":{"type":"object"}}],"nextCursor":"same-page"}}`))
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	srv := httptest.NewServer(handler)
	defer srv.Close()

	client := NewClient(srv.URL, nil)
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tools, err := client.ListTools(ctx)
	if err == nil {
		t.Fatalf("expected repeated-cursor error, got tools=%v", tools)
	}
	if !strings.Contains(err.Error(), "repeated nextCursor") {
		t.Fatalf("error = %v, want repeated nextCursor", err)
	}
	if tools != nil {
		t.Fatalf("tools = %v, want nil on cursor cycle", tools)
	}
}

func TestMCPClientInitializeRPCErrorFails(t *testing.T) {
	for _, sse := range []bool{false, true} {
		handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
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
			switch in.Method {
			case "initialize":
				write(`{"jsonrpc":"2.0","id":` + itoa(rpcID(in)) + `,"error":{"code":-32603,"message":"boom"}}`)
			case "notifications/initialized":
				w.WriteHeader(http.StatusAccepted)
			default:
				w.WriteHeader(http.StatusBadRequest)
			}
		})
		srv := httptest.NewServer(handler)
		defer srv.Close()

		client := NewClient(srv.URL, nil)
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		_, err := client.ListTools(ctx)
		cancel()
		if err == nil {
			t.Fatalf("sse=%v ListTools: expected initialize error, got nil", sse)
		}
		if !strings.Contains(err.Error(), "boom") {
			t.Fatalf("sse=%v ListTools error = %v, want it to contain %q", sse, err, "boom")
		}
	}
}
