package api

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"keryx-server/internal/store"
)

// 1x1 transparent PNG.
var mcpIconTestPNG, _ = base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8Xw8AAwMCAO+ip1sAAAAASUVORK5CYII=")

func TestMCPIconFetchedStoredAndServed(t *testing.T) {
	previous := fetchURLAllowPrivate
	fetchURLAllowPrivate = true
	defer func() { fetchURLAllowPrivate = previous }()

	env := newAPITestEnv(t)
	admin := testUser(t, env, "icon-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}

	// Any path serves the PNG, so {origin}/favicon.ico resolves at once.
	iconOrigin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(mcpIconTestPNG)
	}))
	t.Cleanup(iconOrigin.Close)

	rec := doJSONRequest(t, env.handler, "POST", "/api/mcp-servers", admin.Token, map[string]any{
		"name": "icon-srv", "transport": "http", "url": iconOrigin.URL + "/mcp", "enabled": true,
	})
	assertStatus(t, rec, http.StatusCreated)
	var created struct {
		ID      string `json:"id"`
		IconURL string `json:"iconUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v (%s)", err, rec.Body.String())
	}
	if created.IconURL != "/api/mcp-servers/"+created.ID+"/icon" {
		t.Fatalf("iconUrl = %q, want /api/mcp-servers/%s/icon", created.IconURL, created.ID)
	}

	// Owner gets the stored bytes back.
	rec = doJSONRequest(t, env.handler, "GET", created.IconURL, admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
		t.Fatalf("icon content-type = %q, want image/png", ct)
	}
	if rec.Body.String() != string(mcpIconTestPNG) {
		t.Fatalf("icon body mismatch (%d bytes)", rec.Body.Len())
	}

	// Another user cannot see it (404, indistinguishable from missing).
	other := testUser(t, env, "icon-other@example.com")
	rec = doJSONRequest(t, env.handler, "GET", created.IconURL, other.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)

	// Pointing the server at an origin without any favicon clears the icon.
	bare := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(bare.Close)
	rec = doJSONRequest(t, env.handler, "PUT", "/api/mcp-servers/"+created.ID, admin.Token, map[string]any{
		"name": "icon-srv", "transport": "http", "url": bare.URL + "/mcp", "enabled": true,
	})
	assertStatus(t, rec, http.StatusOK)
	var updated struct {
		IconURL string `json:"iconUrl"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update response: %v (%s)", err, rec.Body.String())
	}
	if updated.IconURL != "" {
		t.Fatalf("iconUrl after URL change to icon-less origin = %q, want empty", updated.IconURL)
	}
}
