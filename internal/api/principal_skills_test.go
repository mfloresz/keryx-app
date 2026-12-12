package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"keryx-server/internal/store"
)

// TestAgentSkillGate: in an agent run, load_skill is allowlist-hard — the
// agent's private + assigned panel skills load, another agent's private
// skill and unassigned panel skills do not (even for the same owner).
func TestAgentSkillGate(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "gate-owner@example.com")

	mateA := createTestAgent(t, env, owner.User.ID, "GateA")
	mateB := createTestAgent(t, env, owner.User.ID, "GateB")

	// Private skill of A, private skill of B, assigned panel skill of A,
	// unassigned panel skill.
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, AgentID: mateA, Name: "a-secret", Instructions: "A only", Enabled: true}); err != nil {
		t.Fatalf("private A: %v", err)
	}
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, AgentID: mateB, Name: "b-secret", Instructions: "B only", Enabled: true}); err != nil {
		t.Fatalf("private B: %v", err)
	}
	assignedSkill, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Name: "panel-assigned", Instructions: "assigned here", Enabled: true})
	if err != nil {
		t.Fatalf("panel assigned: %v", err)
	}
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Name: "panel-free", Instructions: "free panel", Enabled: true}); err != nil {
		t.Fatalf("panel free: %v", err)
	}
	if _, err := env.store.UpdateAgent(mateA, func(a *store.Agent) (*store.Agent, error) {
		a.Skills = []string{assignedSkill.ID} // bindings are by ID, not name
		return a, nil
	}); err != nil {
		t.Fatalf("assign panel skill: %v", err)
	}

	cases := []struct{ name, want string }{
		{`{"name":"a-secret"}`, "A only"},
		{`{"name":"b-secret"}`, "Skill not found."},
		{`{"name":"panel-assigned"}`, "assigned here"},
		{`{"name":"panel-free"}`, "Skill not found."},
	}
	for _, tc := range cases {
		out, err := env.server.execLoadSkillTool(owner.User.ID, mateA, []byte(tc.name))
		if err != nil || out != tc.want {
			t.Errorf("load_skill %s in agent A = %q, %v; want %q", tc.name, out, err, tc.want)
		}
	}
	// General chats keep the panel behavior (privates never resolve there).
	out, _ := env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"a-secret"}`))
	if out != "Skill not found." {
		t.Errorf("general chat loading private = %q, want not found", out)
	}
	out, _ = env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"panel-free"}`))
	if out != "free panel" {
		t.Errorf("general chat loading panel = %q", out)
	}
}

// TestCreateBotTool: only the principal can create agents; the created
// mate is a regular custom agent of the same owner.
func TestCreateBotTool(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "chief-owner@example.com")

	principal, err := env.store.EnsurePrincipalAgent(owner.User.ID)
	if err != nil {
		t.Fatalf("ensure principal: %v", err)
	}
	mate := createTestAgent(t, env, owner.User.ID, "PlainMate")

	// A mate cannot create agents.
	out, _ := env.server.execCreateBotTool(&chatRunParams{agentID: mate, userID: owner.User.ID},
		[]byte(`{"name":"Nope","instructions":"do things"}`))
	if !strings.Contains(out, "only the principal") {
		t.Fatalf("mate create_bot = %q, want principal refusal", out)
	}
	// No agent at all (general chat) cannot either.
	out, _ = env.server.execCreateBotTool(&chatRunParams{userID: owner.User.ID},
		[]byte(`{"name":"Nope","instructions":"do things"}`))
	if !strings.Contains(out, "only the principal") {
		t.Fatalf("general create_bot = %q, want principal refusal", out)
	}

	// The principal creates a mate and gets its ID back.
	out, err = env.server.execCreateBotTool(&chatRunParams{agentID: principal.ID, userID: owner.User.ID},
		[]byte(`{"name":"Contable","instructions":"You keep the books.","description":"Accounting"}`))
	if err != nil {
		t.Fatalf("principal create_bot: %v (%q)", err, out)
	}
	agents, err := env.store.ListEffectiveAgents(owner.User.ID)
	if err != nil {
		t.Fatalf("list agents: %v", err)
	}
	var created *store.Agent
	for i := range agents {
		if agents[i].Name == "Contable" {
			created = &agents[i]
		}
	}
	if created == nil {
		t.Fatalf("created mate not in owner list: %+v", agents)
	}
	if created.IsPrincipal || created.OwnerID != owner.User.ID || created.Source != store.AgentSourceUserCustom {
		t.Errorf("created mate = %+v", created)
	}
	if !strings.Contains(out, created.ID) {
		t.Errorf("create_bot output %q does not carry new id %s", out, created.ID)
	}
}

// TestSkillCreateWithAgentID over HTTP: binding validates ownership and
// the never-shared invariant; the private skill then appears in the
// agent's merged skill list but not in the panel catalog list endpoint.
func TestSkillCreateWithAgentID(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "skill-agent-owner@example.com")
	other := testUser(t, env, "skill-agent-other@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "SkillMate")

	body := map[string]any{
		"name": "mate-skill", "description": "d", "instructions": "do it",
		"enabled": true, "agentId": mate,
	}
	rec := doJSONRequest(t, env.handler, "POST", "/api/skills", owner.Token, body)
	assertStatus(t, rec, http.StatusCreated)

	// Shared + agentId is rejected.
	body["name"] = "mate-skill-2"
	body["shared"] = true
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills", owner.Token, body)
	assertStatus(t, rec, http.StatusBadRequest)

	// Another user's agent is indistinguishable from missing.
	body["name"] = "mate-skill-3"
	body["shared"] = false
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills", other.Token, body)
	assertStatus(t, rec, http.StatusNotFound)

	// Visible in the agent's merged list, absent from the panel list.
	rec = doJSONRequest(t, env.handler, "GET", "/api/agents/"+mate+"/skills", owner.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if origin, found := skillOrigin(decodeSkillList(t, rec.Body.Bytes()), "mate-skill"); !found || origin != "private" {
		t.Errorf("agent skills list: mate-skill origin = %q (found=%v), want private; body=%s", origin, found, rec.Body.String())
	}
	rec = doJSONRequest(t, env.handler, "GET", "/api/skills?agentId="+mate, owner.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if _, found := skillOrigin(decodeSkillList(t, rec.Body.Bytes()), "mate-skill"); !found {
		t.Errorf("agent-scoped skills list missing private: %s", rec.Body.String())
	}
	rec = doJSONRequest(t, env.handler, "GET", "/api/skills", owner.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if _, found := skillOrigin(decodeSkillList(t, rec.Body.Bytes()), "mate-skill"); found {
		t.Errorf("panel list leaked private skill: %s", rec.Body.String())
	}
	// Foreign agent skill list is 404.
	rec = doJSONRequest(t, env.handler, "GET", "/api/agents/"+mate+"/skills", other.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)
}

// TestAgentSkillRenameKeepsBinding: assigned panel skills are bound by ID,
// so renaming the skill does not break the agent's access (loadable under
// its new name, listed in the agent's merged skills).
func TestAgentSkillRenameKeepsBinding(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "rename-owner@example.com")
	mate := createTestAgent(t, env, owner.User.ID, "RenameMate")

	sk, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Name: "old-name", Instructions: "renamed instructions", Enabled: true})
	if err != nil {
		t.Fatalf("create skill: %v", err)
	}
	if _, err := env.store.UpdateAgent(mate, func(a *store.Agent) (*store.Agent, error) {
		a.Skills = []string{sk.ID}
		return a, nil
	}); err != nil {
		t.Fatalf("assign skill: %v", err)
	}
	if _, err := env.store.UpdateSkill(sk.ID, &store.Skill{Name: "new-name", Instructions: "renamed instructions", Enabled: true}); err != nil {
		t.Fatalf("rename skill: %v", err)
	}

	out, err := env.server.execLoadSkillTool(owner.User.ID, mate, []byte(`{"name":"new-name"}`))
	if err != nil || out != "renamed instructions" {
		t.Fatalf("load renamed skill in agent = %q, %v", out, err)
	}
	rec := doJSONRequest(t, env.handler, "GET", "/api/agents/"+mate+"/skills", owner.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if origin, found := skillOrigin(decodeSkillList(t, rec.Body.Bytes()), "new-name"); !found || origin != "assigned" {
		t.Errorf("agent skills after rename: new-name origin = %q (found=%v), want assigned; body=%s", origin, found, rec.Body.String())
	}
}

// decodeSkillList decodes a skills JSON array response semantically
// (instead of substring-matching the serialized body).
func decodeSkillList(t *testing.T, body []byte) []map[string]any {
	t.Helper()
	var list []map[string]any
	if err := json.Unmarshal(body, &list); err != nil {
		t.Fatalf("decode skills list: %v: %s", err, body)
	}
	return list
}

func skillOrigin(list []map[string]any, name string) (string, bool) {
	for _, e := range list {
		if e["name"] == name {
			origin, _ := e["origin"].(string)
			return origin, true
		}
	}
	return "", false
}
