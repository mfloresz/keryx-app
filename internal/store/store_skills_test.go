package store

import (
	"errors"
	"testing"
)

func TestSkillsCRUD(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	// Create with trimming; name is required.
	sk, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "  pdf  ", Description: "PDF tools", Instructions: "how to pdf", Enabled: true})
	if err != nil || sk.Name != "pdf" {
		t.Fatalf("CreateSkill = %+v, %v", sk, err)
	}
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "   "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty name: got %v, want ErrInvalid", err)
	}
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "pdf"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate name: got %v, want ErrInvalid", err)
	}
	if _, err := s.CreateSkill(&Skill{Name: "orphan"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("ownerless create: got %v, want ErrInvalid", err)
	}

	// A disabled skill.
	disabled, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "second", Enabled: false})
	if err != nil {
		t.Fatalf("CreateSkill second: %v", err)
	}

	// Lookup by name works regardless of enabled state.
	byName, err := s.GetSkillByName("pdf")
	if err != nil || byName.Instructions != "how to pdf" || !byName.Enabled {
		t.Fatalf("GetSkillByName = %+v, %v", byName, err)
	}
	if _, err := s.GetSkillByName("missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing skill: got %v, want ErrNotFound", err)
	}

	// Listings.
	all, err := s.ListSkills()
	if err != nil || len(all) != 2 {
		t.Fatalf("ListSkills = %v, %v; want 2", all, err)
	}
	enabled, err := s.ListEnabledSkills()
	if err != nil || len(enabled) != 1 || enabled[0].Name != "pdf" {
		t.Fatalf("ListEnabledSkills = %v, %v; want only pdf", enabled, err)
	}

	// Update: flip enabled, rename; duplicates rejected; missing id → ErrNotFound.
	updated, err := s.UpdateSkill(disabled.ID, &Skill{Name: "second", Description: "renamed desc", Enabled: true})
	if err != nil || !updated.Enabled || updated.Description != "renamed desc" {
		t.Fatalf("UpdateSkill = %+v, %v", updated, err)
	}
	if _, err := s.UpdateSkill(sk.ID, &Skill{Name: "second"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("rename to duplicate: got %v, want ErrInvalid", err)
	}
	if _, err := s.UpdateSkill("missing0000000", &Skill{Name: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing: got %v, want ErrNotFound", err)
	}
	if _, err := s.UpdateSkill(sk.ID, &Skill{Name: "  "}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update to empty name: got %v, want ErrInvalid", err)
	}

	enabled, _ = s.ListEnabledSkills()
	if len(enabled) != 2 {
		t.Fatalf("ListEnabledSkills after update = %d; want 2", len(enabled))
	}

	// Delete.
	if err := s.DeleteSkill(sk.ID); err != nil {
		t.Fatalf("DeleteSkill: %v", err)
	}
	if _, err := s.GetSkillByName("pdf"); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted skill still resolvable: %v", err)
	}
	if err := s.DeleteSkill(sk.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing: got %v, want ErrNotFound", err)
	}
	all, _ = s.ListSkills()
	if len(all) != 1 || all[0].Name != "second" {
		t.Fatalf("ListSkills after delete = %v; want only second", all)
	}
}

func TestSkillsPerUserVisibilityAndPrefs(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	const bob = "bobtestuser0001"
	s.createTestUser(t, alice, "alice@test.local")
	s.createTestUser(t, bob, "bob@test.local")

	shared, err := s.CreateSkill(&Skill{OwnerID: alice, Shared: true, Name: "shared-one", Instructions: "shared instructions", Enabled: true})
	if err != nil {
		t.Fatalf("create shared: %v", err)
	}
	priv, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "alice-private", Instructions: "private", Enabled: true})
	if err != nil {
		t.Fatalf("create private: %v", err)
	}
	_ = priv

	// Bob sees the shared skill, not alice's private one.
	bobSkills, err := s.ListEnabledSkillsForUser(bob)
	if err != nil || len(bobSkills) != 1 || bobSkills[0].ID != shared.ID {
		t.Fatalf("bob enabled = %+v, %v; want only shared", bobSkills, err)
	}
	if _, err := s.GetSkillByNameForUser(bob, "alice-private"); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob resolving alice private skill: got %v, want ErrNotFound", err)
	}

	// Bob deactivates the shared skill for himself; alice is unaffected.
	if err := s.SetSkillActivationForUser(bob, shared.ID, false); err != nil {
		t.Fatalf("bob deactivate: %v", err)
	}
	bobSkills, _ = s.ListEnabledSkillsForUser(bob)
	if len(bobSkills) != 0 {
		t.Fatalf("bob enabled after opt-out = %+v; want none", bobSkills)
	}
	aliceSkills, _ := s.ListEnabledSkillsForUser(alice)
	if len(aliceSkills) != 2 {
		t.Fatalf("alice enabled = %+v; want both of hers", aliceSkills)
	}
	// Bob cannot set activation on a skill he cannot see.
	if err := s.SetSkillActivationForUser(bob, priv.ID, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob opt-out on private skill: got %v, want ErrNotFound", err)
	}

	// Own skill shadows a shared namesake for its owner only.
	if _, err := s.CreateSkill(&Skill{OwnerID: bob, Name: "shadow", Instructions: "bob shared", Shared: true, Enabled: true}); err != nil {
		t.Fatalf("bob shared shadow: %v", err)
	}
	own, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "shadow", Instructions: "alice own", Enabled: true})
	if err != nil {
		t.Fatalf("alice shadow create: %v", err)
	}
	gotSkill, err := s.GetSkillByNameForUser(alice, "shadow")
	if err != nil || gotSkill.ID != own.ID {
		t.Fatalf("alice resolves shadow = %+v, %v; want her own", gotSkill, err)
	}
	gotSkill, err = s.GetSkillByNameForUser(bob, "shadow")
	if err != nil || gotSkill.Instructions != "bob shared" {
		t.Fatalf("bob resolves shadow = %+v, %v; want his shared", gotSkill, err)
	}
	// A second shared skill with the same name is rejected.
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "shadow", Shared: true, Enabled: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate shared name: got %v, want ErrInvalid", err)
	}
}

func TestPrivateSkillsPerAgent(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	agentA, err := s.CreateAgent(&Agent{Name: "A", SystemPrompt: "sys a"}, alice)
	if err != nil {
		t.Fatalf("create agent A: %v", err)
	}
	agentB, err := s.CreateAgent(&Agent{Name: "B", SystemPrompt: "sys b"}, alice)
	if err != nil {
		t.Fatalf("create agent B: %v", err)
	}

	// Panel skill and a private skill of A shadowing its name.
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, Name: "general", Instructions: "panel version", Enabled: true}); err != nil {
		t.Fatalf("create panel skill: %v", err)
	}
	privA, err := s.CreateSkill(&Skill{OwnerID: alice, AgentID: agentA.ID, Name: "general", Instructions: "A private version", Enabled: true})
	if err != nil {
		t.Fatalf("create private skill: %v", err)
	}

	// Resolution: A sees its private, B and panel resolution see the panel one.
	gotA, err := s.GetSkillByNameForAgent(alice, agentA.ID, "general")
	if err != nil || gotA.Instructions != "A private version" || gotA.AgentID != agentA.ID {
		t.Errorf("agent A resolution = %+v, %v", gotA, err)
	}
	gotB, err := s.GetSkillByNameForAgent(alice, agentB.ID, "general")
	if err != nil || gotB.Instructions != "panel version" {
		t.Errorf("agent B resolution = %+v, %v", gotB, err)
	}
	gotPanel, err := s.GetSkillByNameForUser(alice, "general")
	if err != nil || gotPanel.Instructions != "panel version" {
		t.Errorf("panel resolution = %+v, %v", gotPanel, err)
	}

	// Panel listings exclude the private skill; catalog includes it as ours.
	enabled, err := s.ListEnabledSkillsForUser(alice)
	if err != nil {
		t.Fatalf("list enabled: %v", err)
	}
	for _, sk := range enabled {
		if sk.ID == privA.ID {
			t.Errorf("private skill leaked into panel enabled list")
		}
	}
	catalog, err := s.ListSkillsCatalogForUser(alice)
	if err != nil {
		t.Fatalf("catalog: %v", err)
	}
	foundPrivate := false
	for _, item := range catalog {
		if item.ID == privA.ID {
			foundPrivate = item.AgentID == agentA.ID && item.Mine
		}
	}
	if !foundPrivate {
		t.Errorf("private skill missing from own catalog: %+v", catalog)
	}

	// Namespaces: same name on B is fine, duplicate on A is not; shared
	// privates and foreign agents are invalid.
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, AgentID: agentB.ID, Name: "general", Instructions: "B private", Enabled: true}); err != nil {
		t.Errorf("same-name private on B: %v", err)
	}
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, AgentID: agentA.ID, Name: "general", Instructions: "dup"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate private on A: got %v, want ErrInvalid", err)
	}
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, AgentID: agentA.ID, Name: "shared-priv", Shared: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("shared private: got %v, want ErrInvalid", err)
	}
	if _, err := s.CreateSkill(&Skill{OwnerID: alice, AgentID: "nonexistent-agent-id", Name: "x-priv"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("foreign agent private: got %v, want ErrInvalid", err)
	}

	// Update cannot unbind or share a private skill.
	if _, err := s.UpdateSkill(privA.ID, &Skill{Name: "general", Instructions: "hacked", Shared: true}); !errors.Is(err, ErrInvalid) {
		t.Errorf("update to shared private: got %v, want ErrInvalid", err)
	}

	// Duplicating A copies its private skills to the copy.
	dup, err := s.DuplicateAgent(agentA.ID, alice)
	if err != nil {
		t.Fatalf("duplicate agent: %v", err)
	}
	copied, err := s.ListSkillsForAgent(dup.ID)
	if err != nil || len(copied) != 1 || copied[0].Instructions != "A private version" || copied[0].ID == privA.ID {
		t.Errorf("copied privates = %+v, %v", copied, err)
	}

	// Deleting the agent cascades to its private skills.
	if err := s.DeleteAgent(agentA.ID); err != nil {
		t.Fatalf("delete agent A: %v", err)
	}
	if rest, _ := s.ListSkillsForAgent(agentA.ID); len(rest) != 0 {
		t.Errorf("privates survived agent delete: %+v", rest)
	}
	// The duplicate's copy survives.
	if rest, _ := s.ListSkillsForAgent(dup.ID); len(rest) != 1 {
		t.Errorf("copy privates after source delete = %+v, want 1", rest)
	}
}

func TestPrincipalDeleteGuard(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	principal, err := s.EnsurePrincipalAgent(alice)
	if err != nil {
		t.Fatalf("ensure principal: %v", err)
	}
	if err := s.DeleteAgent(principal.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("delete principal: got %v, want ErrForbidden", err)
	}
	// A second principal for the same user is invalid.
	if _, err := s.CreateAgent(&Agent{Name: "P2", SystemPrompt: "sys", IsPrincipal: true}, alice); !errors.Is(err, ErrInvalid) {
		t.Errorf("second principal: got %v, want ErrInvalid", err)
	}
	// The flag survives updates that try to clear it.
	updated, err := s.UpdateAgent(principal.ID, func(a *Agent) (*Agent, error) {
		a.IsPrincipal = false
		a.Name = "Renamed"
		return a, nil
	})
	if err != nil || !updated.IsPrincipal || updated.Name != "Renamed" {
		t.Errorf("update principal = %+v, %v", updated, err)
	}
}
