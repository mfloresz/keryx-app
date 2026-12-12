package store

import (
	"fmt"
	"slices"
	"strings"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Skill visibility rules (direct PocketBase API): a skill is visible to its
// owner and, when shared, to every authenticated user. Edits/deletes belong
// to the owner, plus admins over shared skills (moderation). The Keryx API
// enforces the same checks in its handlers.
const (
	skillViewRule   = "@request.auth.id != '' && (owner = @request.auth.id || shared = true)"
	skillCreateRule = "@request.auth.id != '' && owner = @request.auth.id"
	skillEditRule   = "@request.auth.id != '' && (owner = @request.auth.id || (@collection.users.id = @request.auth.id && @collection.users.role = 'admin' && shared = true))"
)

// ensureSkillsCollection creates the skills collection: named instruction
// packs owned by a user and optionally shared with everyone. A skill may
// also be bound to one agent (agent != ""): a private skill, visible only
// through that agent and never shared.
func (s *Store) ensureSkillsCollection(users, agents *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(SkillsCollection); err == nil {
		return s.migrateSkillsCollection(existing, users, agents)
	}
	c := core.NewBaseCollection(SkillsCollection)
	viewRule, createRule, editRule := skillViewRule, skillCreateRule, skillEditRule
	c.ListRule = new(viewRule)
	c.ViewRule = new(viewRule)
	c.CreateRule = new(createRule)
	c.UpdateRule = new(editRule)
	c.DeleteRule = new(editRule)
	c.Fields.Add(&core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	// agent binds the skill privately to one agent of the owner; deleting
	// that agent deletes its private skills (CascadeDelete).
	c.Fields.Add(&core.RelationField{Name: "agent", CollectionId: agents.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.BoolField{Name: "shared"})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 120})
	c.Fields.Add(&core.TextField{Name: "description", Max: 500})
	c.Fields.Add(&core.TextField{Name: "instructions", Max: maxLongTextChars})
	c.Fields.Add(&core.JSONField{Name: "allowed_tools"})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	addSystemDateFields(c)
	// No DB unique on (owner, name): private skills live in per-agent
	// namespaces and may repeat names across agents (or shadow a panel
	// skill). Name uniqueness per namespace is enforced in Go
	// (skillNameTaken).
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateSkillsCollection reconciles an existing skills collection with the
// current schema: instructions are long free-form text, so they must not keep
// PocketBase's implicit 5000-char limit.
func (s *Store) migrateSkillsCollection(c *core.Collection, users, agents *core.Collection) (*core.Collection, error) {
	if err := s.ensureField(c, &core.TextField{Name: "instructions", Max: maxLongTextChars}); err != nil {
		return nil, err
	}
	if err := s.ensureFieldMax(c, "instructions", maxLongTextChars); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.JSONField{Name: "allowed_tools"}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.RelationField{Name: "agent", CollectionId: agents.Id, MaxSelect: 1, CascadeDelete: true}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.BoolField{Name: "shared"}); err != nil {
		return nil, err
	}
	// Legacy skills predate ownership: they were global, so they become
	// shared skills of the oldest admin. Ownerless rows are the marker —
	// new skills always carry an owner (enforced in Go validation).
	adminID, aerr := s.oldestAdminID()
	if aerr != nil {
		return nil, fmt.Errorf("find oldest admin for legacy skills migration: %w", aerr)
	}
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "", "", 0, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range records {
		if r.GetString("owner") != "" {
			continue
		}
		if adminID != "" {
			r.Set("owner", adminID)
		}
		r.Set("shared", true)
		if err := s.App.Save(r); err != nil {
			return nil, err
		}
	}
	// Visibility rules replace the historical admin-only rules.
	viewRule, createRule, editRule := skillViewRule, skillCreateRule, skillEditRule
	rulesChanged := c.ListRule == nil || *c.ListRule != viewRule ||
		c.ViewRule == nil || *c.ViewRule != viewRule ||
		c.CreateRule == nil || *c.CreateRule != createRule ||
		c.UpdateRule == nil || *c.UpdateRule != editRule ||
		c.DeleteRule == nil || *c.DeleteRule != editRule
	if rulesChanged {
		c.ListRule = new(viewRule)
		c.ViewRule = new(viewRule)
		c.CreateRule = new(createRule)
		c.UpdateRule = new(editRule)
		c.DeleteRule = new(editRule)
		if err := s.App.Save(c); err != nil {
			return nil, err
		}
	}
	// Name uniqueness is enforced in Go per namespace (skillNameTaken):
	// the old DB uniques ((owner,name) would block same-named private
	// skills on different agents) are dropped.
	if err := s.dropIndex(c, "idx_skills_name_unique"); err != nil {
		return nil, err
	}
	if err := s.dropIndex(c, "idx_skills_owner_name_unique"); err != nil {
		return nil, err
	}
	return c, nil
}

// Skill is a named instruction pack that can be injected into chat streams.
// AgentID != "" binds the skill privately to that agent: it is never
// shared, never listed in the user panel catalog as a general skill, and
// only effective in runs of that agent (it shadows a same-named panel
// skill there).
type Skill struct {
	ID           string `json:"id"`
	OwnerID      string `json:"ownerId,omitempty"`
	AgentID      string `json:"agentId,omitempty"`
	Shared       bool   `json:"shared"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
	// AllowedTools (from SKILL.md frontmatter) lists tools the skill
	// declares it needs; informational in v1 (advertised in the prompt).
	AllowedTools []string `json:"allowedTools,omitempty"`
	Enabled      bool     `json:"enabled"`
	UpdatedAt    string   `json:"updatedAt,omitempty"`
}

func skillFromRecord(r *core.Record) *Skill {
	return &Skill{
		ID:           r.Id,
		OwnerID:      r.GetString("owner"),
		AgentID:      r.GetString("agent"),
		Shared:       r.GetBool("shared"),
		Name:         r.GetString("name"),
		Description:  r.GetString("description"),
		Instructions: r.GetString("instructions"),
		AllowedTools: recordStringSlice(r, "allowed_tools"),
		Enabled:      r.GetBool("enabled"),
		UpdatedAt:    r.GetString("updated"),
	}
}

// ListSkills returns all skills (admin view), sorted by name.
func (s *Store) ListSkills() ([]Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "", "name", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFromRecord(r))
	}
	return out, nil
}

// ListEnabledSkills returns the enabled skills sorted by name (stream
// injection).
func (s *Store) ListEnabledSkills() ([]Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "enabled = true", "name", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFromRecord(r))
	}
	return out, nil
}

// panelSkillFilter scopes a query to panel skills (not bound to an agent).
const panelSkillFilter = "(agent = null || agent = '')"

// ListSkillsForUser returns every panel skill visible to the user (own +
// shared), sorted by name, without name deduplication. Private (agent-
// bound) skills are excluded: they surface only through their agent.
func (s *Store) ListSkillsForUser(userID string) ([]Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, panelSkillFilter+" && (owner = {:u} || shared = true)", "name", 0, 0, dbx.Params{"u": userID})
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFromRecord(r))
	}
	return out, nil
}

// ListEnabledSkillsForUser returns the skills effectively active for the
// user: visible, globally enabled and not deactivated by the user. When the
// user's own skill shadows a shared skill of the same name, only the own
// one is returned.
func (s *Store) ListEnabledSkillsForUser(userID string) ([]Skill, error) {
	visible, err := s.ListSkillsForUser(userID)
	if err != nil {
		return nil, err
	}
	prefs, err := s.userSkillPrefsMap(userID)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]Skill)
	// Shared first, own second so an own skill shadows a shared namesake.
	for _, pass := range []bool{false, true} {
		for _, sk := range visible {
			if !sk.Enabled {
				continue
			}
			if enabled, ok := prefs[sk.ID]; ok && !enabled {
				continue
			}
			own := sk.OwnerID == userID
			if own != pass {
				continue
			}
			byName[sk.Name] = sk
		}
	}
	out := make([]Skill, 0, len(byName))
	for _, sk := range byName {
		out = append(out, sk)
	}
	slices.SortFunc(out, func(a, b Skill) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// SkillCatalogItem is a visible skill annotated for one user: Mine marks
// ownership (own skills shadow shared namesakes) and Active is the
// effective state for that user.
type SkillCatalogItem struct {
	Skill
	Mine   bool `json:"mine"`
	Active bool `json:"active"`
}

// ListSkillsCatalogForUser returns every skill visible to the user (own +
// shared panel skills, any enabled state, deduplicated by name with own
// winning) plus the user's own private (agent-bound) skills, which live in
// per-agent namespaces and never dedupe against panel skills.
func (s *Store) ListSkillsCatalogForUser(userID string) ([]SkillCatalogItem, error) {
	visible, err := s.ListSkillsForUser(userID)
	if err != nil {
		return nil, err
	}
	prefs, err := s.userSkillPrefsMap(userID)
	if err != nil {
		return nil, err
	}
	byName := make(map[string]SkillCatalogItem)
	for _, pass := range []bool{false, true} {
		for _, sk := range visible {
			own := sk.OwnerID == userID
			if own != pass {
				continue
			}
			active := sk.Enabled
			if enabled, ok := prefs[sk.ID]; ok && !enabled {
				active = false
			}
			byName[sk.Name] = SkillCatalogItem{Skill: sk, Mine: own, Active: active}
		}
	}
	privates, err := s.listOwnPrivateSkills(userID)
	if err != nil {
		return nil, err
	}
	for _, sk := range privates {
		active := sk.Enabled
		if enabled, ok := prefs[sk.ID]; ok && !enabled {
			active = false
		}
		byName["agent:"+sk.AgentID+":"+sk.Name] = SkillCatalogItem{Skill: sk, Mine: true, Active: active}
	}
	out := make([]SkillCatalogItem, 0, len(byName))
	for _, item := range byName {
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b SkillCatalogItem) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// listOwnPrivateSkills returns the user's agent-bound skills (any state).
func (s *Store) listOwnPrivateSkills(userID string) ([]Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "owner = {:u} && agent != null && agent != ''", "name", 0, 0, dbx.Params{"u": userID})
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFromRecord(r))
	}
	return out, nil
}

// ListSkillsForAgent returns the private skills bound to one agent (any
// enabled state), sorted by name.
func (s *Store) ListSkillsForAgent(agentID string) ([]Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "agent = {:a}", "name", 0, 0, dbx.Params{"a": agentID})
	if err != nil {
		return nil, err
	}
	out := make([]Skill, 0, len(records))
	for _, r := range records {
		out = append(out, *skillFromRecord(r))
	}
	return out, nil
}

// GetSkillByNameForUser resolves a panel skill by name among those visible
// to the user (own skill wins over a shared namesake), regardless of
// enabled state. Agent-bound skills never resolve here.
func (s *Store) GetSkillByNameForUser(userID, name string) (*Skill, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "name = {:n} && "+panelSkillFilter+" && (owner = {:u} || shared = true)", "", 0, 0, dbx.Params{"n": name, "u": userID})
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, ErrNotFound
	}
	for _, r := range records {
		if r.GetString("owner") == userID {
			return skillFromRecord(r), nil
		}
	}
	return skillFromRecord(records[0]), nil
}

// GetSkillByNameForAgent resolves a skill by name for a run of agentID:
// the agent's private skill wins, then the user's own panel skill, then a
// shared panel skill. Regardless of enabled state.
func (s *Store) GetSkillByNameForAgent(userID, agentID, name string) (*Skill, error) {
	record, err := s.App.FindFirstRecordByFilter(
		SkillsCollection,
		"name = {:n} && agent = {:a}",
		dbx.Params{"n": name, "a": agentID},
	)
	if err == nil {
		return skillFromRecord(record), nil
	}
	return s.GetSkillByNameForUser(userID, name)
}

// copyPrivateSkills copies every private skill of fromAgentID to
// toAgentID (same owner), including bundled files, for DuplicateAgent.
func (s *Store) copyPrivateSkills(fromAgentID, toAgentID, ownerID string) error {
	privates, err := s.ListSkillsForAgent(fromAgentID)
	if err != nil {
		return err
	}
	for _, sk := range privates {
		copied, err := s.CreateSkill(&Skill{
			OwnerID:      ownerID,
			AgentID:      toAgentID,
			Name:         sk.Name,
			Description:  sk.Description,
			Instructions: sk.Instructions,
			AllowedTools: sk.AllowedTools,
			Enabled:      sk.Enabled,
		})
		if err != nil {
			return err
		}
		files, err := s.ListSkillFiles(sk.ID)
		if err != nil {
			return err
		}
		for _, f := range files {
			if _, err := s.UpsertSkillFile(copied.ID, f.Path, f.Content); err != nil {
				return err
			}
		}
	}
	return nil
}

// SkillActiveForUser reports whether a skill is effectively active for the
// user (globally enabled and not deactivated by them).
func (s *Store) SkillActiveForUser(userID string, skill *Skill) (bool, error) {
	if skill == nil || !skill.Enabled {
		return false, nil
	}
	prefs, err := s.userSkillPrefsMap(userID)
	if err != nil {
		return false, err
	}
	enabled, ok := prefs[skill.ID]
	return !ok || enabled, nil
}

// GetSkillByName resolves one skill regardless of enabled state (tool exec).
func (s *Store) GetSkillByName(name string) (*Skill, error) {
	record, err := s.App.FindFirstRecordByFilter(
		SkillsCollection,
		"name = {:name}",
		dbx.Params{"name": name},
	)
	if err != nil {
		return nil, ErrNotFound
	}
	return skillFromRecord(record), nil
}

// GetSkillByID resolves one skill by record ID.
func (s *Store) GetSkillByID(id string) (*Skill, error) {
	record, err := s.App.FindRecordById(SkillsCollection, id)
	if err != nil {
		return nil, ErrNotFound
	}
	return skillFromRecord(record), nil
}

// skillNameTaken reports whether another skill already occupies name in
// the namespace a new/updated skill would enter: an agent-bound skill
// collides only with skills bound to the same agent; a panel skill
// collides with the owner's own panel skills, and shared panel skills
// collide with every other shared panel skill (privates never occupy the
// panel namespace and may shadow panel names inside their agent).
func (s *Store) skillNameTaken(name, ownerID string, shared bool, agentID, excludeID string) (bool, error) {
	records, err := s.App.FindRecordsByFilter(SkillsCollection, "name = {:n}", "", 0, 0, dbx.Params{"n": name})
	if err != nil {
		return false, err
	}
	for _, r := range records {
		if r.Id == excludeID {
			continue
		}
		if agentID != "" {
			if r.GetString("agent") == agentID {
				return true, nil
			}
			continue
		}
		if r.GetString("agent") != "" {
			continue
		}
		if r.GetString("owner") == ownerID {
			return true, nil
		}
		if shared && r.GetBool("shared") {
			return true, nil
		}
	}
	return false, nil
}

// CreateSkill inserts a skill. Name and owner are required (name trimmed).
// An agent-bound skill must reference an agent owned by the skill owner
// and can never be shared.
func (s *Store) CreateSkill(sk *Skill) (*Skill, error) {
	sk.Name = strings.TrimSpace(sk.Name)
	sk.Description = strings.TrimSpace(sk.Description)
	sk.OwnerID = strings.TrimSpace(sk.OwnerID)
	sk.AgentID = strings.TrimSpace(sk.AgentID)
	if sk.Name == "" || sk.OwnerID == "" {
		return nil, ErrInvalid
	}
	if sk.AgentID != "" {
		if sk.Shared {
			return nil, ErrInvalid
		}
		agent, err := s.GetAgentForStream(sk.AgentID, sk.OwnerID)
		if err != nil || agent == nil {
			return nil, ErrInvalid
		}
	}
	if taken, err := s.skillNameTaken(sk.Name, sk.OwnerID, sk.Shared, sk.AgentID, ""); err != nil {
		return nil, err
	} else if taken {
		return nil, ErrInvalid
	}
	collection, err := s.App.FindCollectionByNameOrId(SkillsCollection)
	if err != nil {
		return nil, err
	}
	record := core.NewRecord(collection)
	record.Set("owner", sk.OwnerID)
	if sk.AgentID != "" {
		record.Set("agent", sk.AgentID)
	}
	record.Set("shared", sk.Shared)
	record.Set("name", sk.Name)
	record.Set("description", sk.Description)
	record.Set("instructions", sk.Instructions)
	record.Set("allowed_tools", jsonFieldString(sk.AllowedTools))
	record.Set("enabled", sk.Enabled)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return skillFromRecord(record), nil
}

// UpdateSkill edits an existing skill. The owner and the agent binding
// never change (an admin editing a shared skill does not become its
// owner, and a private skill cannot move agents or become shared).
func (s *Store) UpdateSkill(id string, sk *Skill) (*Skill, error) {
	record, err := s.App.FindRecordById(SkillsCollection, id)
	if err != nil {
		return nil, ErrNotFound
	}
	sk.OwnerID = record.GetString("owner")
	sk.AgentID = record.GetString("agent")
	sk.Name = strings.TrimSpace(sk.Name)
	sk.Description = strings.TrimSpace(sk.Description)
	if sk.Name == "" || sk.OwnerID == "" {
		return nil, ErrInvalid
	}
	if sk.AgentID != "" && sk.Shared {
		return nil, ErrInvalid
	}
	if taken, err := s.skillNameTaken(sk.Name, sk.OwnerID, sk.Shared, sk.AgentID, id); err != nil {
		return nil, err
	} else if taken {
		return nil, ErrInvalid
	}
	record.Set("shared", sk.Shared)
	record.Set("name", sk.Name)
	record.Set("description", sk.Description)
	record.Set("instructions", sk.Instructions)
	record.Set("allowed_tools", jsonFieldString(sk.AllowedTools))
	record.Set("enabled", sk.Enabled)
	if err := s.App.Save(record); err != nil {
		return nil, err
	}
	return skillFromRecord(record), nil
}

// DeleteSkill removes a skill.
func (s *Store) DeleteSkill(id string) error {
	record, err := s.App.FindRecordById(SkillsCollection, id)
	if err != nil {
		return ErrNotFound
	}
	return s.App.Delete(record)
}
