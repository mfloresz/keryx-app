// Package mcp is a minimal Model Context Protocol client for streamable
// HTTP servers: initialize handshake, tools/list and tools/call over
// JSON-RPC 2.0, accepting both plain JSON and SSE-framed responses.
// It deliberately implements only the tools surface Keryx consumes.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

const protocolVersion = "2025-03-26"

// Tool is one entry of a server's tools/list result.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations *Annotations    `json:"annotations,omitempty"`
}

// Annotations carries MCP tool hints; DestructiveHint marks tools that
// mutate state irreversibly (Keryx asks for approval before calling them).
type Annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint,omitempty"`
	DestructiveHint bool `json:"destructiveHint,omitempty"`
}

// Client talks to one MCP server. Safe for concurrent use.
type Client struct {
	URL     string
	Headers map[string]string
	HTTP    *http.Client

	mu          sync.Mutex
	nextID      int64
	sessionID   string
	initialized bool
}

func NewClient(url string, headers map[string]string) *Client {
	return &Client{
		URL:     url,
		Headers: headers,
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      *int64 `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int64          `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// callLocked sends one request/notification. c.mu must be held.
func (c *Client) callLocked(ctx context.Context, method string, params any, notification bool) (*rpcResponse, error) {
	reqBody := rpcRequest{JSONRPC: "2.0", Method: method, Params: params}
	var id int64
	if !notification {
		c.nextID++
		id = c.nextID
		reqBody.ID = &id
	}
	raw, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, v := range c.Headers {
		req.Header.Set(k, v)
	}
	if c.sessionID != "" {
		req.Header.Set("Mcp-Session-Id", c.sessionID)
	}
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if sid := resp.Header.Get("Mcp-Session-Id"); sid != "" {
		c.sessionID = sid
	}
	if notification {
		io.Copy(io.Discard, resp.Body)
		if resp.StatusCode >= 300 {
			return nil, fmt.Errorf("mcp notification %s: http %d", method, resp.StatusCode)
		}
		return &rpcResponse{JSONRPC: "2.0"}, nil
	}
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("mcp %s: http %d: %s", method, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return decodeRPCResponse(resp, &id)
}

// decodeRPCResponse reads a JSON body or an SSE stream of data: lines and
// returns the response with the wanted id (or the first result-bearing one).
func decodeRPCResponse(resp *http.Response, wantID *int64) (*rpcResponse, error) {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") {
		scanner := bufio.NewScanner(io.LimitReader(resp.Body, 8<<20))
		var first *rpcResponse
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" {
				continue
			}
			var r rpcResponse
			if err := json.Unmarshal([]byte(data), &r); err != nil {
				continue
			}
			if first == nil {
				cp := r
				first = &cp
			}
			if wantID != nil && r.ID != nil && *r.ID == *wantID {
				return &r, nil
			}
			if r.Result != nil {
				return &r, nil
			}
		}
		if first != nil {
			return first, nil
		}
		return nil, fmt.Errorf("mcp: empty event stream")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	var r rpcResponse
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("mcp: invalid response: %w", err)
	}
	return &r, nil
}

// ensureInitializedLocked runs the initialize handshake once.
func (c *Client) ensureInitializedLocked(ctx context.Context) error {
	if c.initialized {
		return nil
	}
	resp, err := c.callLocked(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "keryx", "version": "1.0"},
	}, false)
	if err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	if err := rpcResultErr(resp); err != nil {
		return fmt.Errorf("mcp initialize: %w", err)
	}
	if _, err := c.callLocked(ctx, "notifications/initialized", nil, true); err != nil {
		return fmt.Errorf("mcp initialized notification: %w", err)
	}
	c.initialized = true
	return nil
}

func (c *Client) call(ctx context.Context, method string, params any) (*rpcResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.ensureInitializedLocked(ctx); err != nil {
		return nil, err
	}
	resp, err := c.callLocked(ctx, method, params, false)
	if err != nil {
		// A stale session is the usual cause: reset and retry initialize once.
		c.initialized = false
		c.sessionID = ""
		if initErr := c.ensureInitializedLocked(ctx); initErr != nil {
			return nil, initErr
		}
		return c.callLocked(ctx, method, params, false)
	}
	return resp, nil
}

func rpcResultErr(resp *rpcResponse) error {
	if resp.Error != nil {
		return fmt.Errorf("mcp error %d: %s", resp.Error.Code, resp.Error.Message)
	}
	return nil
}

// ListTools returns all of the server's tools, following nextCursor
// pagination when the server pages its catalog.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	seenCursors := map[string]bool{}
	for page := 0; page < 20; page++ {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		resp, err := c.call(ctx, "tools/list", params)
		if err != nil {
			return nil, err
		}
		if err := rpcResultErr(resp); err != nil {
			return nil, err
		}
		var out struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(resp.Result, &out); err != nil {
			return nil, fmt.Errorf("mcp tools/list: %w", err)
		}
		all = append(all, out.Tools...)
		if out.NextCursor == "" {
			return all, nil
		}
		if seenCursors[out.NextCursor] {
			return nil, fmt.Errorf("mcp tools/list: server returned a repeated nextCursor %q", out.NextCursor)
		}
		seenCursors[out.NextCursor] = true
		cursor = out.NextCursor
	}
	return all, nil
}

// CallTool invokes a tool and flattens its text content. A tool-level error
// (result.isError) is returned as text with a nil error so the model can
// course-correct, mirroring Keryx's other tools.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	resp, err := c.call(ctx, "tools/call", map[string]any{
		"name":      name,
		"arguments": arguments,
	})
	if err != nil {
		return "", err
	}
	if err := rpcResultErr(resp); err != nil {
		return "", err
	}
	var out struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(resp.Result, &out); err != nil {
		return "", fmt.Errorf("mcp tools/call: %w", err)
	}
	var parts []string
	for _, item := range out.Content {
		if item.Text != "" {
			parts = append(parts, item.Text)
		}
	}
	text := strings.Join(parts, "\n")
	if out.IsError {
		return fmt.Sprintf("MCP tool %s failed: %s", name, text), nil
	}
	return text, nil
}
