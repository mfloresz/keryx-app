package api

import (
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
