package api

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"keryx-server/internal/store"
)

// TestSkillsCRUDAndSharing exercises the per-user skill routes: an admin
// shares a skill, a regular user sees it in their catalog, deactivates it
// for themselves (out of their effective list), but cannot edit or delete
// it; the owner keeps full control.
func TestSkillsCRUDAndSharing(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "skills-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	user := testUser(t, env, "skills-user@example.com")

	// Empty catalog for the user first.
	rec := doJSONRequest(t, env.handler, "GET", "/api/skills/catalog", user.Token, nil)
	assertStatus(t, rec, http.StatusOK)

	// Admin creates a shared skill.
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills", admin.Token, map[string]any{
		"name":         "spanish-tone",
		"description":  "Write in a warm Spanish tone",
		"instructions": "# Tono\nSé cálido.",
		"enabled":      true,
		"shared":       true,
	})
	assertStatus(t, rec, http.StatusCreated)
	var created store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.ID == "" || created.Name != "spanish-tone" || !created.Enabled || !created.Shared || created.OwnerID != admin.User.ID {
		t.Fatalf("unexpected created skill: %+v", created)
	}

	// Duplicate shared name is rejected.
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills", admin.Token, map[string]any{
		"name": "spanish-tone", "shared": true, "enabled": true,
	})
	assertStatus(t, rec, http.StatusBadRequest)

	// A skill without a name is rejected.
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills", admin.Token, map[string]any{
		"description": "nameless",
	})
	assertStatus(t, rec, http.StatusBadRequest)

	// The user sees it in their catalog (not mine, active, no instructions)
	// and in their effective list.
	decodeCatalog := func(token string) []skillCatalogItem {
		t.Helper()
		rec := doJSONRequest(t, env.handler, "GET", "/api/skills/catalog", token, nil)
		assertStatus(t, rec, http.StatusOK)
		var items []skillCatalogItem
		if err := json.Unmarshal(rec.Body.Bytes(), &items); err != nil {
			t.Fatalf("decode catalog: %v", err)
		}
		return items
	}
	items := decodeCatalog(user.Token)
	if len(items) != 1 || items[0].ID != created.ID || items[0].Mine || !items[0].Active || !items[0].Shared || items[0].Instructions != "" {
		t.Fatalf("user catalog = %+v", items)
	}
	rec = doJSONRequest(t, env.handler, "GET", "/api/skills", user.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var effective []skillSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &effective); err != nil {
		t.Fatalf("decode effective skills: %v", err)
	}
	if len(effective) != 1 || effective[0].ID != created.ID {
		t.Fatalf("user effective skills = %+v", effective)
	}

	// The user deactivates it for themselves: gone from the effective list,
	// still in the catalog as inactive.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/skills/"+created.ID+"/activation", user.Token, map[string]any{"enabled": false})
	assertStatus(t, rec, http.StatusOK)
	rec = doJSONRequest(t, env.handler, "GET", "/api/skills", user.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	if err := json.Unmarshal(rec.Body.Bytes(), &effective); err != nil {
		t.Fatalf("decode effective skills: %v", err)
	}
	if len(effective) != 0 {
		t.Fatalf("deactivated skill still effective for user: %+v", effective)
	}
	items = decodeCatalog(user.Token)
	if len(items) != 1 || items[0].Active {
		t.Fatalf("user catalog after opt-out = %+v", items)
	}

	// The user cannot edit or delete someone else's shared skill.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/skills/"+created.ID, user.Token, map[string]any{
		"name": "hijacked", "instructions": "x", "enabled": true, "shared": true,
	})
	assertStatus(t, rec, http.StatusNotFound)
	rec = doJSONRequest(t, env.handler, "DELETE", "/api/skills/"+created.ID, user.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)

	// Owner update: disable globally and rename.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/skills/"+created.ID, admin.Token, map[string]any{
		"name": "spanish-tone-v2", "description": "Updated", "instructions": "# Tono v2", "enabled": false, "shared": true,
	})
	assertStatus(t, rec, http.StatusOK)
	var updated store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &updated); err != nil {
		t.Fatalf("decode update response: %v", err)
	}
	if updated.Name != "spanish-tone-v2" || updated.Enabled {
		t.Fatalf("unexpected updated skill: %+v", updated)
	}

	// Unknown id on update → 404.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/skills/zzz", admin.Token, map[string]any{"name": "whatever"})
	assertStatus(t, rec, http.StatusNotFound)

	// Delete, then delete again → 404.
	rec = doJSONRequest(t, env.handler, "DELETE", "/api/skills/"+created.ID, admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	rec = doJSONRequest(t, env.handler, "DELETE", "/api/skills/"+created.ID, admin.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)
}

// TestLoadSkillToolExec: the load_skill tool resolves enabled skills and
// softly reports unknown or disabled ones.
func TestLoadSkillToolExec(t *testing.T) {
	env := newAPITestEnv(t)
	owner := testUser(t, env, "load-owner@example.com")
	other := testUser(t, env, "load-other@example.com")

	// Unknown name.
	out, err := env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"nope"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "Skill not found." {
		t.Fatalf("expected 'Skill not found.', got %q", out)
	}

	// Disabled skill is not loadable.
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Name: "off-skill", Instructions: "hidden", Enabled: false}); err != nil {
		t.Fatalf("create skill: %v", err)
	}
	out, err = env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"off-skill"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "Skill not found." {
		t.Fatalf("expected disabled skills to be 'Skill not found.', got %q", out)
	}

	// Enabled skill returns its instructions.
	if _, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Name: "on-skill", Instructions: "# Do this", Enabled: true}); err != nil {
		t.Fatalf("create skill: %v", err)
	}
	out, err = env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"on-skill"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "# Do this" {
		t.Fatalf("expected instructions, got %q", out)
	}
	// Another user cannot load the owner's private skill...
	out, err = env.server.execLoadSkillTool(other.User.ID, "", []byte(`{"name":"on-skill"}`))
	if err != nil || out != "Skill not found." {
		t.Fatalf("other user loading private skill = %q, %v", out, err)
	}
	// ...and a shared skill they deactivated is also not found for them,
	// while the owner still loads it.
	shared, err := env.store.CreateSkill(&store.Skill{OwnerID: owner.User.ID, Shared: true, Name: "shared-skill", Instructions: "# Shared", Enabled: true})
	if err != nil {
		t.Fatalf("create shared skill: %v", err)
	}
	if err := env.store.SetSkillActivationForUser(other.User.ID, shared.ID, false); err != nil {
		t.Fatalf("other deactivates shared skill: %v", err)
	}
	out, _ = env.server.execLoadSkillTool(other.User.ID, "", []byte(`{"name":"shared-skill"}`))
	if out != "Skill not found." {
		t.Fatalf("deactivated-by-user skill load = %q, want not found", out)
	}
	out, _ = env.server.execLoadSkillTool(owner.User.ID, "", []byte(`{"name":"shared-skill"}`))
	if out != "# Shared" {
		t.Fatalf("owner loading shared skill = %q", out)
	}
}

// zipBundleBytes builds an in-memory zip from a path→content map.
func zipBundleBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}
	return buf.Bytes()
}

// TestAdminImportSkillBundle imports a folder-shaped skill (SKILL.md plus
// bundled files) via JSON and via a zipped folder upload.
func TestAdminImportSkillBundle(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "bundle-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}

	skillMD := "---\nname: feynman\ndescription: Feynman Technique\n---\n\n# Feynman\nExplain simply.\n"

	// JSON bundle: SKILL.md content plus bundled files with folder prefix.
	rec := doJSONRequest(t, env.handler, "POST", "/api/skills/import-bundle", admin.Token, map[string]any{
		"content": skillMD,
		"files": []map[string]string{
			{"path": "references/examples.md", "content": "# Example"},
			{"path": "commands/feynman.md", "content": "Do feynman"},
		},
	})
	assertStatus(t, rec, http.StatusCreated)
	var created store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode bundle import: %v", err)
	}
	if created.Name != "feynman" || !strings.Contains(created.Instructions, "Explain simply") {
		t.Fatalf("unexpected imported skill: %+v", created)
	}
	files, err := env.store.ListSkillFiles(created.ID)
	if err != nil {
		t.Fatalf("list skill files: %v", err)
	}
	if len(files) != 2 || files[0].Path != "commands/feynman.md" || files[1].Path != "references/examples.md" {
		t.Fatalf("bundled files = %+v", files)
	}
	// The bundled file is loadable through the load_skill tool path.
	out, err := env.server.execLoadSkillTool(admin.User.ID, "", []byte(`{"name":"feynman","path":"references/examples.md"}`))
	if err != nil || out != "# Example" {
		t.Fatalf("load_skill path = %q, %v", out, err)
	}

	// Zip bundle: the folder itself zipped (SKILL.md inside feynman/).
	zipData := zipBundleBytes(t, map[string]string{
		"feynman/SKILL.md":           strings.Replace(skillMD, "name: feynman", "name: feynman-zip", 1),
		"feynman/references/deep.md": "# Deep",
		"feynman/templates/chart.md": "# Chart",
	})
	rec = doMultipartRequest(t, env.handler, "POST", "/api/skills/import-bundle", admin.Token, "feynman.zip", "application/zip", zipData)
	assertStatus(t, rec, http.StatusCreated)
	var zipCreated store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &zipCreated); err != nil {
		t.Fatalf("decode zip import: %v", err)
	}
	zipFiles, err := env.store.ListSkillFiles(zipCreated.ID)
	if err != nil {
		t.Fatalf("list zip skill files: %v", err)
	}
	if len(zipFiles) != 2 || zipFiles[0].Path != "references/deep.md" || zipFiles[1].Path != "templates/chart.md" {
		t.Fatalf("zip bundled files = %+v", zipFiles)
	}

	// A bundle without SKILL.md is rejected and creates nothing.
	rec = doJSONRequest(t, env.handler, "POST", "/api/skills/import-bundle", admin.Token, map[string]any{
		"files": []map[string]string{{"path": "references/x.md", "content": "x"}},
	})
	assertStatus(t, rec, http.StatusBadRequest)
	all, err := env.store.ListSkills()
	if err != nil || len(all) != 2 {
		t.Fatalf("skills after rejected bundle = %v, %v; want 2", all, err)
	}
}

// TestBuildSkillsPrompt lists every enabled skill in the prompt section.
func TestBuildSkillsPrompt(t *testing.T) {
	out := buildSkillsPrompt([]store.Skill{
		{Name: "a", Description: "first"},
		{Name: "b", Description: "second"},
	})
	for _, want := range []string{"### Skills", "load_skill", "- a: first", "- b: second"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected prompt to contain %q, got: %s", want, out)
		}
	}
}
