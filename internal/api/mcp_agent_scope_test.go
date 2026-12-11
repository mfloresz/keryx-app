package api

import (
	"encoding/json"
	"testing"

	"keryx-server/internal/store"
)

// TestAgentMcpScope: unrestricted keeps pins/all; restricted work runs
// get the allowlist; restricted chats get pin ∩ allowlist.
func TestAgentMcpScope(t *testing.T) {
	unrestricted := &store.Agent{}
	if got := agentMcpScope(unrestricted, nil); got != nil {
		t.Errorf("unrestricted work scope = %v, want nil (all)", got)
	}
	pins := []string{"a", "b"}
	if got := agentMcpScope(unrestricted, pins); len(got) != 2 {
		t.Errorf("unrestricted chat scope = %v", got)
	}
	if got := agentMcpScope(nil, pins); len(got) != 2 {
		t.Errorf("nil agent scope = %v", got)
	}

	restricted := &store.Agent{McpRestricted: true, McpServerIDs: []string{"b", "c"}}
	if got := agentMcpScope(restricted, nil); len(got) != 2 || got[0] != "b" {
		t.Errorf("restricted work scope = %v, want [b c]", got)
	}
	if got := agentMcpScope(restricted, pins); len(got) != 1 || got[0] != "b" {
		t.Errorf("restricted chat scope = %v, want [b]", got)
	}
	none := &store.Agent{McpRestricted: true}
	if got := agentMcpScope(none, nil); got == nil || len(got) != 0 {
		t.Errorf("restricted-empty work scope = %v, want empty non-nil", got)
	}
	if got := agentMcpScope(none, pins); got == nil || len(got) != 0 {
		t.Errorf("restricted-empty chat scope = %v, want empty non-nil", got)
	}
}

// TestAgentMcpFieldsRoundtrip: create/update persist the restriction and
// IDs; updates are partial (ids-only implies restricted).
func TestAgentMcpFieldsRoundtrip(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "mcp-scope-owner@example.com")

	mate := createTestAgent(t, env, owner.User.ID, "McpMate")
	rec := doJSONRequest(t, env.handler, "PUT", "/api/agents/"+mate, owner.Token, map[string]any{
		"name": "McpMate", "mcpServerIds": []string{"srv1", "srv1", "srv2"},
	})
	assertStatus(t, rec, 200)
	var updated struct {
		McpRestricted bool     `json:"mcpRestricted"`
		McpServerIDs  []string `json:"mcpServerIds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !updated.McpRestricted || len(updated.McpServerIDs) != 2 {
		t.Fatalf("after ids-only update = %+v, want restricted + deduped 2", updated)
	}

	// Explicit unrestricted restores pass-through.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/agents/"+mate, owner.Token, map[string]any{
		"name": "McpMate", "mcpRestricted": false,
	})
	assertStatus(t, rec, 200)
	updated = struct {
		McpRestricted bool     `json:"mcpRestricted"`
		McpServerIDs  []string `json:"mcpServerIds"`
	}{}
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode 2: %v", err)
	}
	if updated.McpRestricted {
		t.Fatalf("expected unrestricted after explicit false: %+v", updated)
	}

	// Create_bot with mcp_server_ids restricts (unknown ids filtered out).
	principal, err := env.store.EnsurePrincipalAgent(owner.User.ID)
	if err != nil {
		t.Fatalf("principal: %v", err)
	}
	if _, err := env.store.CreateMcpServer(&store.McpServer{OwnerID: owner.User.ID, Name: "alpha", Transport: "http", URL: "http://127.0.0.1:9", Enabled: true}); err != nil {
		t.Fatalf("create mcp server: %v", err)
	}
	servers, _ := env.store.ListMcpServersForUser(owner.User.ID)
	if len(servers) != 1 {
		t.Fatalf("servers = %+v", servers)
	}
	p := &chatRunParams{agentID: principal.ID, userID: owner.User.ID}
	out, err := env.server.execCreateBotTool(p, []byte(`{"name":"Scoped","instructions":"x","mcp_server_ids":["`+servers[0].ID+`","bogus-id"]}`))
	if err != nil {
		t.Fatalf("create_bot scoped: %v (%q)", err, out)
	}
	agents, _ := env.store.ListEffectiveAgents(owner.User.ID)
	for _, a := range agents {
		if a.Name == "Scoped" {
			if !a.McpRestricted || len(a.McpServerIDs) != 1 || a.McpServerIDs[0] != servers[0].ID {
				t.Fatalf("scoped agent = %+v", a)
			}
		}
	}
}
