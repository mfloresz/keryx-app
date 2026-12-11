package api

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"keryx-server/internal/store"
)

// The first registration on a fresh install must present the setup token
// (resolved at startup into Cfg.BootstrapSecret / <data-dir>/setup.key), so
// an internet-exposed instance cannot be claimed by the first visitor. A
// failed attempt must neither create the user nor consume the key; a
// successful one promotes the first user to admin and removes both.
func TestRegisterRequiresSetupToken(t *testing.T) {
	env := newAPITestEnv(t)
	const token = "test-setup-token"
	env.server.Cfg.BootstrapSecret = token
	setupKeyPath := filepath.Join(env.server.Cfg.DataDir, "setup.key")
	if err := os.WriteFile(setupKeyPath, []byte(token), 0o600); err != nil {
		t.Fatal(err)
	}

	body := map[string]any{
		"email":      "first-admin@test.dev",
		"password":   "secret123",
		"name":       "First",
		"setupToken": "wrong-token",
	}
	rec := doJSONRequest(t, env.handler, "POST", "/api/auth/register", "", body)
	assertStatus(t, rec, http.StatusForbidden)
	if _, err := os.Stat(setupKeyPath); err != nil {
		t.Fatalf("setup.key removed after a failed registration: %v", err)
	}
	if n, err := env.store.CountUsers(); err != nil || n != 0 {
		t.Fatalf("users after failed registration = %d, %v; want 0", n, err)
	}

	body["setupToken"] = token
	rec = doJSONRequest(t, env.handler, "POST", "/api/auth/register", "", body)
	assertStatus(t, rec, http.StatusCreated)
	if _, err := os.Stat(setupKeyPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("setup.key still present after bootstrap: stat err = %v", err)
	}
	if env.server.Cfg.BootstrapSecret != "" {
		t.Fatal("in-memory bootstrap secret not cleared after bootstrap")
	}
	auth, err := env.store.AuthenticateUser("first-admin@test.dev", "secret123")
	if err != nil {
		t.Fatalf("first admin cannot authenticate: %v", err)
	}
	if auth.User.Role != store.RoleAdmin {
		t.Fatalf("first user role = %q, want %q", auth.User.Role, store.RoleAdmin)
	}

	body["email"] = "second@test.dev"
	rec = doJSONRequest(t, env.handler, "POST", "/api/auth/register", "", body)
	assertStatus(t, rec, http.StatusForbidden)
	if n, err := env.store.CountUsers(); err != nil || n != 1 {
		t.Fatalf("users after second registration = %d, %v; want 1", n, err)
	}
}

// With no bootstrap secret configured the first registration fails closed:
// no token can match an empty secret.
func TestRegisterFailsClosedWithoutBootstrapSecret(t *testing.T) {
	env := newAPITestEnv(t)
	if env.server.Cfg.BootstrapSecret != "" {
		t.Fatal("test env must start without a bootstrap secret")
	}

	rec := doJSONRequest(t, env.handler, "POST", "/api/auth/register", "", map[string]any{
		"email":      "first-admin@test.dev",
		"password":   "secret123",
		"name":       "First",
		"setupToken": "anything",
	})
	assertStatus(t, rec, http.StatusForbidden)
	if n, err := env.store.CountUsers(); err != nil || n != 0 {
		t.Fatalf("users after fail-closed registration = %d, %v; want 0", n, err)
	}
}
