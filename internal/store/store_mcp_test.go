package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestMcpServerHttpDefaults(t *testing.T) {
	s := newSingletonTestStore(t)

	srv, err := s.CreateMcpServer(&McpServer{
		Name:    "remote",
		URL:     "https://example.com/mcp",
		Enabled: true,
		Headers: map[string]string{"Authorization": "Bearer x"},
	})
	if err != nil {
		t.Fatalf("create http server: %v", err)
	}
	if srv.Transport != McpTransportHTTP {
		t.Fatalf("transport = %q, want default http", srv.Transport)
	}

	all, err := s.ListMcpServers()
	if err != nil || len(all) != 1 {
		t.Fatalf("list = %v, %v", all, err)
	}
	if all[0].Headers["Authorization"] != "Bearer x" {
		t.Fatalf("headers not round-tripped decrypted: %+v", all[0].Headers)
	}
	info := all[0].Info()
	if info.Transport != McpTransportHTTP || info.URL != "https://example.com/mcp" || len(info.HeaderNames) != 1 || info.HeaderNames[0] != "Authorization" {
		t.Fatalf("info = %+v", info)
	}
}

func TestMcpServerStdioRoundTrip(t *testing.T) {
	s := newSingletonTestStore(t)

	srv, err := s.CreateMcpServer(&McpServer{
		Name:      "local",
		Transport: McpTransportStdio,
		Command:   "/usr/bin/demo-mcp",
		Args:      []string{"--flag", "x"},
		Env:       map[string]string{"TOKEN": "sekret"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("create stdio server: %v", err)
	}
	if srv.Transport != McpTransportStdio {
		t.Fatalf("transport = %q", srv.Transport)
	}

	all, err := s.ListMcpServers()
	if err != nil || len(all) != 1 {
		t.Fatalf("list = %v, %v", all, err)
	}
	got := all[0]
	if got.Command != "/usr/bin/demo-mcp" || !reflect.DeepEqual(got.Args, []string{"--flag", "x"}) {
		t.Fatalf("stdio fields = %+v", got)
	}
	if got.Env["TOKEN"] != "sekret" {
		t.Fatalf("env not round-tripped decrypted: %+v", got.Env)
	}
	if got.URL != "" {
		t.Fatalf("stdio server must not carry a URL, got %q", got.URL)
	}

	info := got.Info()
	if info.Command != "/usr/bin/demo-mcp" || len(info.EnvNames) != 1 || info.EnvNames[0] != "TOKEN" {
		t.Fatalf("info = %+v", info)
	}
	raw, _ := json.Marshal(info)
	if strings.Contains(string(raw), "sekret") {
		t.Fatalf("public info leaks env secret: %s", raw)
	}

	// Update with nil Env keeps the stored env; non-nil replaces it.
	if _, err := s.UpdateMcpServer(srv.ID, &McpServer{
		Name: "local", Transport: McpTransportStdio, Command: "/usr/bin/demo-mcp",
		Args: []string{"--flag", "x"}, Enabled: false,
	}); err != nil {
		t.Fatalf("update keep env: %v", err)
	}
	all, _ = s.ListMcpServers()
	if all[0].Env["TOKEN"] != "sekret" {
		t.Fatalf("nil-env update must keep env, got %+v", all[0].Env)
	}
	if _, err := s.UpdateMcpServer(srv.ID, &McpServer{
		Name: "local", Transport: McpTransportStdio, Command: "/usr/bin/other",
		Env: map[string]string{"TOKEN": "rotated"},
	}); err != nil {
		t.Fatalf("update replace env: %v", err)
	}
	all, _ = s.ListMcpServers()
	if all[0].Env["TOKEN"] != "rotated" || all[0].Command != "/usr/bin/other" {
		t.Fatalf("env replace failed: %+v", all[0])
	}

	// Switching to HTTP clears command/args/env.
	if _, err := s.UpdateMcpServer(srv.ID, &McpServer{
		Name: "local", Transport: McpTransportHTTP, URL: "https://example.com/mcp",
	}); err != nil {
		t.Fatalf("switch to http: %v", err)
	}
	all, _ = s.ListMcpServers()
	if len(all[0].Env) != 0 || all[0].Command != "" || len(all[0].Args) != 0 {
		t.Fatalf("http switch must clear stdio fields: %+v", all[0])
	}
}

func TestMcpServerValidation(t *testing.T) {
	s := newSingletonTestStore(t)

	cases := []*McpServer{
		{Name: "no-url"}, // http is the default: URL required
		{Name: "bad-scheme", URL: "ftp://example.com/mcp"},
		{Name: "stdio-no-command", Transport: McpTransportStdio},
		{Name: "stdio-bad-env", Transport: McpTransportStdio, Command: "cmd", Env: map[string]string{"A=B": "x"}},
		{Name: "", URL: "https://example.com/mcp"},
	}
	for _, srv := range cases {
		if _, err := s.CreateMcpServer(srv); !errors.Is(err, ErrInvalid) {
			t.Errorf("create %+v: got %v, want ErrInvalid", srv, err)
		}
	}

	// Duplicate names rejected; empty-transport update preserves stdio.
	if _, err := s.CreateMcpServer(&McpServer{
		Name: "dup", Transport: McpTransportStdio, Command: "cmd",
	}); err != nil {
		t.Fatalf("create stdio dup: %v", err)
	}
	if _, err := s.CreateMcpServer(&McpServer{
		Name: "dup", Transport: McpTransportStdio, Command: "cmd",
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate name: got %v, want ErrInvalid", err)
	}
	all, err := s.ListMcpServers()
	if err != nil || len(all) != 1 {
		t.Fatalf("list = %v, %v", all, err)
	}
	updated, err := s.UpdateMcpServer(all[0].ID, &McpServer{Name: "dup", Enabled: false})
	if err != nil {
		t.Fatalf("empty-transport update: %v", err)
	}
	if updated.Transport != McpTransportStdio || updated.Command != "cmd" {
		t.Fatalf("empty-transport update must preserve stdio, got %+v", updated)
	}
}
