// Package mcp is a client for Model Context Protocol servers built on the
// official Go SDK (github.com/modelcontextprotocol/go-sdk). It preserves the
// small surface Keryx consumes — tools/list (with cursor pagination) and
// tools/call flattened to text — over either the streamable HTTP transport
// (existing deployments) or a local stdio command.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	sdkauth "github.com/modelcontextprotocol/go-sdk/auth"
	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Tool is one entry of a server's tools/list result.
type Tool struct {
	Name string `json:"name"`
	// Title is the human-readable display title, resolved per the MCP
	// precedence (tool.title, then annotations.title); empty when the
	// server provides neither.
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations *Annotations    `json:"annotations,omitempty"`
}

// Annotations carries MCP tool hints; DestructiveHint marks tools that
// mutate state irreversibly (Keryx asks for approval before calling them).
// Only an explicit destructiveHint:true from the server flags a tool —
// absent annotations keep the historical classification (not flagged), so
// servers that omit hints do not suddenly lose all their tools from
// unattended runs.
type Annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint,omitempty"`
	DestructiveHint bool `json:"destructiveHint,omitempty"`
}

// Config describes how to reach one MCP server. Exactly one transport is
// selected: a non-empty Command means stdio (Command + Args + Env), otherwise
// the streamable HTTP endpoint URL (with optional request Headers) is used.
// OAuthHandler, when set, drives the OAuth flow for HTTP servers that
// challenge with 401 (see the auth package of the SDK).
type Config struct {
	URL          string
	Headers      map[string]string
	Command      string
	Args         []string
	Env          map[string]string
	OAuthHandler sdkauth.OAuthHandler
}

// Client talks to one MCP server. Safe for concurrent use. The session is
// established lazily on first use and reused until Close or a transport
// error invalidates it.
type Client struct {
	// HTTP, when set before first use, is the base client for the
	// streamable transport before Headers are applied. It must not be
	// mutated concurrently with calls.
	HTTP *http.Client

	cfg Config

	mu      sync.Mutex
	session *sdkmcp.ClientSession
}

// NewClient creates a client for the MCP server at url with the given request headers.
func NewClient(url string, headers map[string]string) *Client {
	return NewClientFromConfig(Config{URL: url, Headers: headers})
}

// NewClientFromConfig creates a client from cfg, copying its mutable fields so later caller changes cannot affect it.
func NewClientFromConfig(cfg Config) *Client {
	// Copy mutable config fields so later caller mutations cannot race
	// the client (or silently change where it connects).
	cfg.Headers = maps.Clone(cfg.Headers)
	cfg.Env = maps.Clone(cfg.Env)
	cfg.Args = slices.Clone(cfg.Args)
	return &Client{cfg: cfg}
}

// cappedBuffer keeps only the last max bytes written (stderr of a stdio
// server is diagnostic noise for Keryx; bounding it avoids unbounded memory
// if a server logs forever). It is written by the single exec stderr
// goroutine and never read back, so it needs no synchronization.
type cappedBuffer struct {
	buf []byte
	max int
}

var _ io.Writer = (*cappedBuffer)(nil)

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.max {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.max:]...)
	}
	return len(p), nil
}

type headerTransport struct {
	base    http.RoundTripper
	headers map[string]string
}

var _ http.RoundTripper = headerTransport{}

func (t headerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	clone := r.Clone(r.Context())
	for k, v := range t.headers {
		clone.Header.Set(k, v)
	}
	return base.RoundTrip(clone)
}

func (c *Client) httpClient() *http.Client {
	base := c.HTTP
	if base == nil {
		base = &http.Client{Timeout: 120 * time.Second}
	}
	if len(c.cfg.Headers) == 0 {
		return base
	}
	clone := *base
	clone.Transport = headerTransport{base: base.Transport, headers: c.cfg.Headers}
	return &clone
}

// ensureSession returns the live session, connecting (initialize handshake)
// on first use. Caller need not hold c.mu. The mutex IS held across Connect:
// releasing it would let Close/resetSession miss a session that is still
// being established (leaking the stdio child process) and would let two
// concurrent first uses race two connects against each other.
func (c *Client) ensureSession(ctx context.Context) (*sdkmcp.ClientSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != nil {
		return c.session, nil
	}
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "keryx", Version: "1.0"}, nil)
	var transport sdkmcp.Transport
	if c.cfg.Command != "" {
		cmd := exec.Command(c.cfg.Command, c.cfg.Args...)
		env := os.Environ()
		for k, v := range c.cfg.Env {
			env = append(env, k+"="+v)
		}
		cmd.Env = env
		cmd.Stderr = &cappedBuffer{max: 8 << 10}
		transport = &sdkmcp.CommandTransport{Command: cmd}
	} else {
		transport = &sdkmcp.StreamableClientTransport{
			Endpoint:     c.cfg.URL,
			HTTPClient:   c.httpClient(),
			OAuthHandler: c.cfg.OAuthHandler,
			// Keryx is purely request/response: no standalone SSE stream,
			// and no transport-level reconnect retries (the previous
			// client never retried POSTs either).
			DisableStandaloneSSE: true,
			MaxRetries:           -1,
		}
	}
	sess, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, err
	}
	c.session = sess
	return sess, nil
}

// resetSession drops the current session so the next call reconnects. Used
// after transport errors (e.g. a server-side session that expired).
func (c *Client) resetSession() {
	c.mu.Lock()
	sess := c.session
	c.session = nil
	c.mu.Unlock()
	if sess != nil {
		_ = sess.Close() // best-effort: the session is already dropped
	}
}

// Close tears down the current session (terminating a stdio child process).
// Safe to call when no session was ever established.
func (c *Client) Close() error {
	c.mu.Lock()
	sess := c.session
	c.session = nil
	c.mu.Unlock()
	if sess == nil {
		return nil
	}
	return sess.Close()
}

func convertTool(t *sdkmcp.Tool) (Tool, error) {
	out := Tool{Name: t.Name, Description: t.Description, Title: t.Title}
	if out.Title == "" && t.Annotations != nil {
		out.Title = t.Annotations.Title
	}
	if t.InputSchema != nil {
		raw, err := json.Marshal(t.InputSchema)
		if err != nil {
			return Tool{}, fmt.Errorf("mcp: marshal input schema for tool %q: %w", t.Name, err)
		}
		out.InputSchema = raw
	}
	if t.Annotations != nil {
		out.Annotations = &Annotations{
			ReadOnlyHint:    t.Annotations.ReadOnlyHint,
			DestructiveHint: t.Annotations.DestructiveHint != nil && *t.Annotations.DestructiveHint,
		}
	}
	return out, nil
}

// ListTools returns all of the server's tools, following nextCursor
// pagination when the server pages its catalog.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	seenCursors := map[string]bool{}
	retried := false
	for range 20 {
		sess, err := c.ensureSession(ctx)
		if err != nil {
			if !retried {
				retried = true
				c.resetSession()
				continue
			}
			return nil, err
		}
		res, err := sess.ListTools(ctx, &sdkmcp.ListToolsParams{Cursor: cursor})
		if err != nil {
			// Listing is read-only: reconnecting and retrying once is
			// safe and recovers expired server-side sessions.
			c.resetSession()
			if !retried {
				retried = true
				continue
			}
			return nil, err
		}
		for _, t := range res.Tools {
			converted, err := convertTool(t)
			if err != nil {
				return nil, err
			}
			all = append(all, converted)
		}
		if res.NextCursor == "" {
			return all, nil
		}
		if seenCursors[res.NextCursor] {
			return nil, fmt.Errorf("mcp tools/list: server returned a repeated nextCursor %q", res.NextCursor)
		}
		seenCursors[res.NextCursor] = true
		cursor = res.NextCursor
	}
	return all, nil
}

// neverSent reports whether err proves the request never left this host
// (DNS resolution or TCP dial failed), so the server cannot have seen —
// let alone executed — the call and a retry cannot duplicate it.
func neverSent(err error) bool {
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// CallTool invokes a tool and flattens its text content. A tool-level error
// (result.isError) is returned as text with a nil error so the model can
// course-correct, mirroring Keryx's other tools. Transport errors are NOT
// retried: the call may already have executed server-side; the session is
// reset so the next call reconnects fresh. The single exception is a
// failure that proves the request never left this host (neverSent: DNS or
// dial errors, e.g. a transient resolver timeout) — those cannot have
// executed anything, so they are retried once after reconnecting.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (string, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	// attempts is bounded by the explicit returns below (initial try plus
	// at most one neverSent retry).
	for attempt := 0; ; attempt++ {
		sess, err := c.ensureSession(ctx)
		if err != nil {
			if attempt == 0 && ctx.Err() == nil && neverSent(err) {
				c.resetSession()
				continue
			}
			return "", err
		}
		res, err := sess.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: arguments})
		if err != nil {
			c.resetSession()
			if attempt == 0 && ctx.Err() == nil && neverSent(err) {
				continue
			}
			return "", err
		}
		var parts []string
		for _, content := range res.Content {
			if tc, ok := content.(*sdkmcp.TextContent); ok && tc.Text != "" {
				parts = append(parts, tc.Text)
			}
		}
		text := strings.Join(parts, "\n")
		if text == "" && res.StructuredContent != nil {
			raw, mErr := json.Marshal(res.StructuredContent)
			if mErr != nil {
				return "", fmt.Errorf("mcp: marshal structured content for tool %q: %w", name, mErr)
			}
			text = string(raw)
		}
		if res.IsError {
			return fmt.Sprintf("MCP tool %s failed: %s", name, text), nil
		}
		return text, nil
	}
}
