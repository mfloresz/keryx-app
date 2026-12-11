package store

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func (s *Store) ensureAgentsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(AgentsCollection); err == nil {
		// Best-effort: these uniques were never enforced (see below), so
		// existing duplicates would make the migration fail; keep the old
		// definition and warn instead of blocking startup.
		s.ensureIndexBestEffort(existing, "idx_agents_owner_principal_unique", true, "owner, is_principal", "is_principal = true")
		s.ensureIndexBestEffort(existing, "idx_agents_owner_name_unique", true, "owner, name", "")
		return existing, nil
	}
	c := core.NewBaseCollection(AgentsCollection)
	// Agents are strictly per-user: admins get no special access to other
	// users' agents (moderation of a user happens at account level).
	ownRule := "@request.auth.id != '' && owner = @request.auth.id"
	listViewRule := ownRule
	createRule := ownRule
	updateDeleteRule := ownRule
	c.ListRule = new(listViewRule)
	c.ViewRule = new(listViewRule)
	c.CreateRule = new(createRule)
	c.UpdateRule = new(updateDeleteRule)
	c.DeleteRule = new(updateDeleteRule)

	c.Fields.Add(&core.RelationField{Name: "owner", CollectionId: users.Id, MaxSelect: 1})
	// is_principal marks the one system-seeded agent of a user (see
	// EnsurePrincipalAgent): never deletable, settable only by the seed.
	c.Fields.Add(&core.BoolField{Name: "is_principal"})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: 80})
	c.Fields.Add(&core.TextField{Name: "description", Max: 300})
	c.Fields.Add(&core.TextField{Name: "system_prompt", Required: true, Max: 10000})
	c.Fields.Add(&core.TextField{Name: "icon", Max: 40})
	c.Fields.Add(&core.JSONField{Name: "tools"})
	c.Fields.Add(&core.JSONField{Name: "skills"})
	c.Fields.Add(&core.JSONField{Name: "knowledge"})
	c.Fields.Add(&core.JSONField{Name: "starter_prompts"})
	c.Fields.Add(&core.TextField{Name: "model_id", Max: 160})
	c.Fields.Add(&core.NumberField{Name: "temperature"})
	c.Fields.Add(&core.NumberField{Name: "max_steps", OnlyInt: true})
	c.Fields.Add(&core.TextField{Name: "approval_mode", Max: 10})
	c.Fields.Add(&core.TextField{Name: "space_id", Max: 30})
	c.Fields.Add(&core.BoolField{Name: "archived"})
	c.Fields.Add(&core.BoolField{Name: "mcp_restricted"})
	c.Fields.Add(&core.JSONField{Name: "mcp_server_ids"})
	addSystemDateFields(c)

	// One principal per owner (partial: mates carry is_principal = false);
	// unique name per owner. NOTE: AddIndex's 3rd argument is the column
	// list and the 4th is an optional WHERE expression — passing a second
	// column name there silently creates a single-column partial index
	// instead of a composite one.
	c.AddIndex("idx_agents_owner_principal_unique", true, "owner, is_principal", "is_principal = true")
	c.AddIndex("idx_agents_owner_name_unique", true, "owner, name", "")

	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateChatsCollectionForAgents adds agent_id and preset to an existing
// chats collection. agent_id stays TextField (not Relation) so deleting an
// agent never breaks existing chats — the stream falls back to base prompt
// and the UI clears the selection.
func (s *Store) migrateChatsCollectionForAgents(c *core.Collection) error {
	if err := s.ensureField(c, &core.TextField{Name: "agent_id", Max: 80}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "preset", Max: 30}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "kind", Max: 20}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "task_id", Max: 30}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "group_id", Max: 30}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.BoolField{Name: "closed"}); err != nil {
		return err
	}
	return s.ensureField(c, &core.TextField{Name: "space_id", Max: 30})
}

// migrateAgentsCollectionForBundles adds the JSON bundle columns (tools,
// skills, knowledge, starter_prompts) and the generation columns (model_id,
// temperature, max_steps) to an existing agents collection.
// No-op when they already exist (fresh installs get them at creation).
func (s *Store) migrateAgentsCollectionForBundles(c *core.Collection) error {
	for _, f := range []core.Field{
		&core.BoolField{Name: "is_principal"},
		&core.JSONField{Name: "tools"},
		&core.JSONField{Name: "skills"},
		&core.JSONField{Name: "knowledge"},
		&core.JSONField{Name: "starter_prompts"},
		&core.TextField{Name: "model_id", Max: 160},
		&core.NumberField{Name: "temperature"},
		&core.NumberField{Name: "max_steps", OnlyInt: true},
		&core.TextField{Name: "approval_mode", Max: 10},
		&core.TextField{Name: "space_id", Max: 30},
		&core.BoolField{Name: "archived"},
		&core.BoolField{Name: "mcp_restricted"},
		&core.JSONField{Name: "mcp_server_ids"},
	} {
		if err := s.ensureField(c, f); err != nil {
			return err
		}
	}
	return nil
}
