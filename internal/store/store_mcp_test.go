package store

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestMCPServerHttpDefaults(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	srv, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "remote",
		URL:     "https://example.com/mcp",
		Enabled: true,
		Headers: map[string]string{"Authorization": "Bearer x"},
	})
	if err != nil {
		t.Fatalf("create http server: %v", err)
	}
	if srv.Transport != MCPTransportHTTP {
		t.Fatalf("transport = %q, want default http", srv.Transport)
	}

	all, err := s.ListMCPServersForUser(alice)
	if err != nil || len(all) != 1 {
		t.Fatalf("list = %v, %v", all, err)
	}
	if all[0].Headers["Authorization"] != "Bearer x" {
		t.Fatalf("headers not round-tripped decrypted: %+v", all[0].Headers)
	}
	info := all[0].Info()
	if info.Transport != MCPTransportHTTP || info.URL != "https://example.com/mcp" || len(info.HeaderNames) != 1 || info.HeaderNames[0] != "Authorization" {
		t.Fatalf("info = %+v", info)
	}
}

func TestMCPServerStdioRoundTrip(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	srv, err := s.CreateMCPServer(&MCPServer{
		OwnerID:   alice,
		Name:      "local",
		Transport: MCPTransportStdio,
		Command:   "/usr/bin/demo-mcp",
		Args:      []string{"--flag", "x"},
		Env:       map[string]string{"TOKEN": "sekret"},
		Enabled:   true,
	})
	if err != nil {
		t.Fatalf("create stdio server: %v", err)
	}
	if srv.Transport != MCPTransportStdio {
		t.Fatalf("transport = %q", srv.Transport)
	}

	all, err := s.ListMCPServersForUser(alice)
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
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "local", Transport: MCPTransportStdio, Command: "/usr/bin/demo-mcp",
		Args: []string{"--flag", "x"}, Enabled: false,
	}); err != nil {
		t.Fatalf("update keep env: %v", err)
	}
	all, _ = s.ListMCPServersForUser(alice)
	if all[0].Env["TOKEN"] != "sekret" {
		t.Fatalf("nil-env update must keep env, got %+v", all[0].Env)
	}
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "local", Transport: MCPTransportStdio, Command: "/usr/bin/other",
		Env: map[string]string{"TOKEN": "rotated"},
	}); err != nil {
		t.Fatalf("update replace env: %v", err)
	}
	all, _ = s.ListMCPServersForUser(alice)
	if all[0].Env["TOKEN"] != "rotated" || all[0].Command != "/usr/bin/other" {
		t.Fatalf("env replace failed: %+v", all[0])
	}

	// Switching to HTTP clears command/args/env.
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "local", Transport: MCPTransportHTTP, URL: "https://example.com/mcp",
	}); err != nil {
		t.Fatalf("switch to http: %v", err)
	}
	all, _ = s.ListMCPServersForUser(alice)
	if len(all[0].Env) != 0 || all[0].Command != "" || len(all[0].Args) != 0 {
		t.Fatalf("http switch must clear stdio fields: %+v", all[0])
	}
}

func TestMCPServerOAuthState(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	srv, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "krea", Auth: MCPAuthOAuth, URL: "https://api.krea.ai/mcp", Enabled: true,
	})
	if err != nil {
		t.Fatalf("create oauth server: %v", err)
	}
	if srv.Auth != MCPAuthOAuth || srv.OAuthConnected {
		t.Fatalf("fresh oauth server = %+v", srv)
	}
	if st, err := s.GetMCPOAuthState(srv.ID); err != nil || st != nil {
		t.Fatalf("no state yet = %+v, %v", st, err)
	}

	expiry := time.Now().Add(time.Hour).Truncate(time.Second)
	want := &MCPOAuthState{
		ClientID: "client-1", ClientSecret: "shh", AuthURL: "https://as.example/authorize",
		TokenURL: "https://as.example/token", RedirectURL: "http://127.0.0.1:8080/cb",
		AccessToken: "access-1", RefreshToken: "refresh-1", Expiry: expiry,
	}
	if err := s.SetMCPOAuthState(srv.ID, want); err != nil {
		t.Fatalf("set oauth state: %v", err)
	}
	got, err := s.GetMCPOAuthState(srv.ID)
	if err != nil || got == nil {
		t.Fatalf("get oauth state = %+v, %v", got, err)
	}
	if got.ClientID != want.ClientID || got.ClientSecret != want.ClientSecret ||
		got.AccessToken != want.AccessToken || got.RefreshToken != want.RefreshToken ||
		got.TokenURL != want.TokenURL || !got.Expiry.Equal(expiry) {
		t.Fatalf("oauth state round-trip mismatch: %+v", got)
	}

	all, err := s.ListMCPServersForUser(alice)
	if err != nil || len(all) != 1 || !all[0].OAuthConnected {
		t.Fatalf("connected flag = %+v, %v", all, err)
	}
	raw, _ := json.Marshal(all[0].Info())
	if strings.Contains(string(raw), "access-1") || strings.Contains(string(raw), "refresh-1") || strings.Contains(string(raw), "shh") {
		t.Fatalf("public info leaks oauth secrets: %s", raw)
	}

	// Explicit switch back to "none" clears the stored state.
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "krea", Auth: MCPAuthNone, URL: "https://api.krea.ai/mcp", Enabled: true,
	}); err != nil {
		t.Fatalf("switch auth none: %v", err)
	}
	if st, _ := s.GetMCPOAuthState(srv.ID); st != nil {
		t.Fatalf("auth=none must clear oauth state, got %+v", st)
	}

	// OAuth over stdio is invalid.
	if _, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "bad", Transport: MCPTransportStdio, Auth: MCPAuthOAuth, Command: "cmd",
	}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("stdio+oauth: got %v, want ErrInvalid", err)
	}
}

func TestMCPServerInstructionsAndDisabledTools(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	srv, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "krea", URL: "https://api.krea.ai/mcp", Enabled: true,
		Instructions:  "Always poll async jobs until completed",
		DisabledTools: []string{"echo", "echo", " other "},
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	if !reflect.DeepEqual(srv.DisabledTools, []string{"echo", "other"}) {
		t.Fatalf("disabled tools not normalized: %v", srv.DisabledTools)
	}
	info := srv.Info()
	if info.Instructions != "Always poll async jobs until completed" ||
		!reflect.DeepEqual(info.DisabledTools, []string{"echo", "other"}) {
		t.Fatalf("info = %+v", info)
	}

	// A toggle-style update (no InstructionsSet, nil DisabledTools) keeps both.
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "krea", URL: "https://api.krea.ai/mcp", Enabled: false,
	}); err != nil {
		t.Fatalf("preserve update: %v", err)
	}
	all, _ := s.ListMCPServersForUser(alice)
	if len(all) != 1 || all[0].Instructions == "" || len(all[0].DisabledTools) != 2 {
		t.Fatalf("preserve failed: %+v", all)
	}

	// Explicit instructions (InstructionsSet) and an empty disabled list replace.
	if _, err := s.UpdateMCPServer(alice, srv.ID, &MCPServer{
		Name: "krea", URL: "https://api.krea.ai/mcp", Enabled: true,
		Instructions: "", InstructionsSet: true, DisabledTools: []string{},
	}); err != nil {
		t.Fatalf("clear update: %v", err)
	}
	all, _ = s.ListMCPServersForUser(alice)
	if all[0].Instructions != "" || len(all[0].DisabledTools) != 0 {
		t.Fatalf("clear failed: %+v", all[0])
	}
}

func TestMCPServerValidation(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	cases := []*MCPServer{
		{Name: "no-url"}, // http is the default: URL required
		{Name: "bad-scheme", URL: "ftp://example.com/mcp"},
		{Name: "stdio-no-command", Transport: MCPTransportStdio},
		{Name: "stdio-bad-env", Transport: MCPTransportStdio, Command: "cmd", Env: map[string]string{"A=B": "x"}},
		{Name: "", URL: "https://example.com/mcp"},
	}
	for _, srv := range cases {
		srv.OwnerID = alice
		if _, err := s.CreateMCPServer(srv); !errors.Is(err, ErrInvalid) {
			t.Errorf("create %+v: got %v, want ErrInvalid", srv, err)
		}
	}

	// Duplicate names rejected; empty-transport update preserves stdio.
	if _, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "dup", Transport: MCPTransportStdio, Command: "cmd",
	}); err != nil {
		t.Fatalf("create stdio dup: %v", err)
	}
	if _, err := s.CreateMCPServer(&MCPServer{
		OwnerID: alice,
		Name:    "dup", Transport: MCPTransportStdio, Command: "cmd",
	}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate name: got %v, want ErrInvalid", err)
	}
	all, err := s.ListMCPServersForUser(alice)
	if err != nil || len(all) != 1 {
		t.Fatalf("list = %v, %v", all, err)
	}
	updated, err := s.UpdateMCPServer(alice, all[0].ID, &MCPServer{Name: "dup", Enabled: false})
	if err != nil {
		t.Fatalf("empty-transport update: %v", err)
	}
	if updated.Transport != MCPTransportStdio || updated.Command != "cmd" {
		t.Fatalf("empty-transport update must preserve stdio, got %+v", updated)
	}
}

func TestMCPServerPerUserIsolation(t *testing.T) {
	s := newSingletonTestStore(t)
	const alice = "alicetestuser01"
	const bob = "bobtestuser0001"
	s.createTestUser(t, alice, "alice@test.local")
	s.createTestUser(t, bob, "bob@test.local")

	a, err := s.CreateMCPServer(&MCPServer{OwnerID: alice, Name: "shared-name", URL: "https://example.com/mcp", Enabled: true})
	if err != nil {
		t.Fatalf("alice create: %v", err)
	}
	// Same name is fine for another user.
	b, err := s.CreateMCPServer(&MCPServer{OwnerID: bob, Name: "shared-name", URL: "https://example.com/mcp", Enabled: true})
	if err != nil {
		t.Fatalf("bob create same name: %v", err)
	}
	if _, err := s.GetMCPServerForUser(bob, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob resolving alice's server: got %v, want ErrNotFound", err)
	}
	if _, err := s.UpdateMCPServer(bob, a.ID, &MCPServer{Name: "hacked", URL: "https://example.com/mcp"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob updating alice's server: got %v, want ErrNotFound", err)
	}
	if err := s.DeleteMCPServer(bob, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob deleting alice's server: got %v, want ErrNotFound", err)
	}
	enabled, err := s.ListEnabledMCPServersForUser(bob)
	if err != nil || len(enabled) != 1 || enabled[0].ID != b.ID {
		t.Fatalf("bob enabled = %+v, %v; want only his server", enabled, err)
	}
	// Missing owner is invalid.
	if _, err := s.CreateMCPServer(&MCPServer{Name: "orphan", URL: "https://example.com/mcp"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ownerless create: got %v, want ErrInvalid", err)
	}
}
