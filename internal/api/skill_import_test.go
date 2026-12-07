package api

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func TestParseSkillMarkdown(t *testing.T) {
	doc := `---
name: code-review
description: Review Go code for bugs and style
allowed-tools: read_file grep web_search
---

# Instructions

Review carefully.
`
	fm, body, err := parseSkillMarkdown(doc)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if fm.Name != "code-review" || fm.Description != "Review Go code for bugs and style" {
		t.Fatalf("frontmatter = %+v", fm)
	}
	if len(fm.AllowedTools) != 3 || fm.AllowedTools[0] != "read_file" {
		t.Fatalf("allowed-tools = %v", fm.AllowedTools)
	}
	if !strings.HasPrefix(body, "# Instructions") {
		t.Fatalf("body = %q", body)
	}

	listDoc := "---\nname: x\ndescription: y\nallowed-tools:\n  - ls\n  - grep\n---\nbody\n"
	fm2, _, err := parseSkillMarkdown(listDoc)
	if err != nil || len(fm2.AllowedTools) != 2 {
		t.Fatalf("list form: %+v, %v", fm2, err)
	}

	if _, _, err := parseSkillMarkdown("# no frontmatter\n"); err == nil {
		t.Fatal("expected error without frontmatter")
	}
	if _, _, err := parseSkillMarkdown("---\ndescription: noname\n---\nbody"); err == nil {
		t.Fatal("expected error without name")
	}
}

const testSkillMD = "---\nname: feynman\ndescription: Feynman Technique\n---\n\n# Feynman Technique\nExplain simply.\n"

func TestNormalizeSkillBundleFolder(t *testing.T) {
	// Folder-shaped bundle: SKILL.md under a top folder, resources below it.
	fm, instructions, files, err := normalizeSkillBundle([]skillBundleFile{
		{Path: "feynman/references/examples.md", Content: "# Examples"},
		{Path: "feynman/SKILL.md", Content: testSkillMD},
		{Path: "feynman/commands/feynman.md", Content: "Do feynman"},
		{Path: "feynman/.DS_Store", Content: "junk"},
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if fm.Name != "feynman" || fm.Description != "Feynman Technique" {
		t.Fatalf("frontmatter = %+v", fm)
	}
	if !strings.HasPrefix(instructions, "# Feynman Technique") {
		t.Fatalf("instructions = %q", instructions)
	}
	if len(files) != 2 || files[0].Path != "commands/feynman.md" || files[1].Path != "references/examples.md" {
		t.Fatalf("files = %+v", files)
	}

	// Root-shaped bundle (no folder prefix).
	_, _, files, err = normalizeSkillBundle([]skillBundleFile{
		{Path: "SKILL.md", Content: testSkillMD},
		{Path: "templates/email.md", Content: "tpl"},
	})
	if err != nil || len(files) != 1 || files[0].Path != "templates/email.md" {
		t.Fatalf("root bundle: files=%+v err=%v", files, err)
	}

	// Missing SKILL.md, traversal, and files outside the skill folder fail.
	if _, _, _, err := normalizeSkillBundle([]skillBundleFile{
		{Path: "references/examples.md", Content: "# Examples"},
	}); err == nil {
		t.Fatal("expected error without SKILL.md")
	}
	if _, _, _, err := normalizeSkillBundle([]skillBundleFile{
		{Path: "feynman/SKILL.md", Content: testSkillMD},
		{Path: "../evil.md", Content: "x"},
	}); err == nil {
		t.Fatal("expected error for traversal path")
	}
	if _, _, _, err := normalizeSkillBundle([]skillBundleFile{
		{Path: "feynman/SKILL.md", Content: testSkillMD},
		{Path: "other/readme.md", Content: "x"},
	}); err == nil {
		t.Fatal("expected error for file outside skill folder")
	}
}

func TestReadSkillBundleZip(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range map[string]string{
		"feynman/":                "",
		"feynman/SKILL.md":        testSkillMD,
		"feynman/references/a.md": "# A",
		"__MACOSX/feynman/._a.md": "junk",
	} {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("zip write %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zip close: %v", err)
	}

	entries, err := readSkillBundleZip(buf.Bytes())
	if err != nil {
		t.Fatalf("read zip: %v", err)
	}
	_, _, files, err := normalizeSkillBundle(entries)
	if err != nil {
		t.Fatalf("normalize zip: %v", err)
	}
	if len(files) != 1 || files[0].Path != "references/a.md" || files[0].Content != "# A" {
		t.Fatalf("files = %+v", files)
	}

	if _, err := readSkillBundleZip([]byte("not a zip")); err == nil {
		t.Fatal("expected error for non-zip bundle")
	}
}
