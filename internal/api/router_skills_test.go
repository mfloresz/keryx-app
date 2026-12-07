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

// TestAdminSkillsCRUD exercises the admin skill routes end to end: admin
// gating, create, duplicate-name rejection, list, update and delete.
func TestAdminSkillsCRUD(t *testing.T) {
	env := newAPITestEnv(t)
	admin := testUser(t, env, "skills-admin@example.com")
	if err := env.store.UpdateUserRole(admin.User.ID, store.RoleAdmin); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	user := testUser(t, env, "skills-user@example.com")

	// Non-admins are rejected.
	rec := doJSONRequest(t, env.handler, "GET", "/api/admin/skills", user.Token, nil)
	assertStatus(t, rec, http.StatusForbidden)

	// Empty list first.
	rec = doJSONRequest(t, env.handler, "GET", "/api/admin/skills", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)

	// Create.
	rec = doJSONRequest(t, env.handler, "POST", "/api/admin/skills", admin.Token, map[string]any{
		"name":         "spanish-tone",
		"description":  "Write in a warm Spanish tone",
		"instructions": "# Tono\nSé cálido.",
		"enabled":      true,
	})
	assertStatus(t, rec, http.StatusCreated)
	var created store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode create response: %v", err)
	}
	if created.ID == "" || created.Name != "spanish-tone" || !created.Enabled {
		t.Fatalf("unexpected created skill: %+v", created)
	}

	// Duplicate name is rejected.
	rec = doJSONRequest(t, env.handler, "POST", "/api/admin/skills", admin.Token, map[string]any{
		"name": "spanish-tone",
	})
	assertStatus(t, rec, http.StatusBadRequest)

	// A skill without a name is rejected.
	rec = doJSONRequest(t, env.handler, "POST", "/api/admin/skills", admin.Token, map[string]any{
		"description": "nameless",
	})
	assertStatus(t, rec, http.StatusBadRequest)

	// List contains the created skill.
	rec = doJSONRequest(t, env.handler, "GET", "/api/admin/skills", admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	var skills []store.Skill
	if err := json.Unmarshal(rec.Body.Bytes(), &skills); err != nil {
		t.Fatalf("decode list response: %v", err)
	}
	if len(skills) != 1 || skills[0].ID != created.ID {
		t.Fatalf("unexpected skill list: %+v", skills)
	}

	// Update: disable and rename.
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/skills/"+created.ID, admin.Token, map[string]any{
		"name":         "spanish-tone-v2",
		"description":  "Updated",
		"instructions": "# Tono v2",
		"enabled":      false,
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
	rec = doJSONRequest(t, env.handler, "PUT", "/api/admin/skills/zzz", admin.Token, map[string]any{
		"name": "whatever",
	})
	assertStatus(t, rec, http.StatusNotFound)

	// Delete, then delete again → 404.
	rec = doJSONRequest(t, env.handler, "DELETE", "/api/admin/skills/"+created.ID, admin.Token, nil)
	assertStatus(t, rec, http.StatusOK)
	rec = doJSONRequest(t, env.handler, "DELETE", "/api/admin/skills/"+created.ID, admin.Token, nil)
	assertStatus(t, rec, http.StatusNotFound)
}

// TestLoadSkillToolExec: the load_skill tool resolves enabled skills and
// softly reports unknown or disabled ones.
func TestLoadSkillToolExec(t *testing.T) {
	env := newAPITestEnv(t)

	// Unknown name.
	out, err := env.server.execLoadSkillTool([]byte(`{"name":"nope"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "Skill not found." {
		t.Fatalf("expected 'Skill not found.', got %q", out)
	}

	// Disabled skill is not loadable.
	if _, err := env.store.CreateSkill(&store.Skill{Name: "off-skill", Instructions: "hidden", Enabled: false}); err != nil {
		t.Fatalf("create skill: %v", err)
	}
	out, err = env.server.execLoadSkillTool([]byte(`{"name":"off-skill"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "Skill not found." {
		t.Fatalf("expected disabled skills to be 'Skill not found.', got %q", out)
	}

	// Enabled skill returns its instructions.
	if _, err := env.store.CreateSkill(&store.Skill{Name: "on-skill", Instructions: "# Do this", Enabled: true}); err != nil {
		t.Fatalf("create skill: %v", err)
	}
	out, err = env.server.execLoadSkillTool([]byte(`{"name":"on-skill"}`))
	if err != nil {
		t.Fatalf("exec load_skill: %v", err)
	}
	if out != "# Do this" {
		t.Fatalf("expected instructions, got %q", out)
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
	rec := doJSONRequest(t, env.handler, "POST", "/api/admin/skills/import-bundle", admin.Token, map[string]any{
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
	out, err := env.server.execLoadSkillTool([]byte(`{"name":"feynman","path":"references/examples.md"}`))
	if err != nil || out != "# Example" {
		t.Fatalf("load_skill path = %q, %v", out, err)
	}

	// Zip bundle: the folder itself zipped (SKILL.md inside feynman/).
	zipData := zipBundleBytes(t, map[string]string{
		"feynman/SKILL.md":           strings.Replace(skillMD, "name: feynman", "name: feynman-zip", 1),
		"feynman/references/deep.md": "# Deep",
		"feynman/templates/chart.md": "# Chart",
	})
	rec = doMultipartRequest(t, env.handler, "POST", "/api/admin/skills/import-bundle", admin.Token, "feynman.zip", "application/zip", zipData)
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
	rec = doJSONRequest(t, env.handler, "POST", "/api/admin/skills/import-bundle", admin.Token, map[string]any{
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
