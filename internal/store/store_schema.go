package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

func (s *Store) ensureUsersCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UsersCollection); err == nil {
		return s.migrateUsersCollection(existing)
	}
	c := core.NewAuthCollection(UsersCollection)
	c.ListRule = new("@request.auth.id != '' && @request.auth.id = id")
	c.ViewRule = new("@request.auth.id != '' && @request.auth.id = id")
	c.UpdateRule = new("@request.auth.id != '' && @request.auth.id = id")
	c.DeleteRule = nil
	c.CreateRule = nil
	c.Fields.Add(&core.TextField{Name: "name", Max: 120})
	c.Fields.Add(&core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "theme", Max: 20})
	c.Fields.Add(&core.FileField{Name: "avatar", MaxSelect: 1, MaxSize: 5 << 20})
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateUsersCollection(c *core.Collection) (*core.Collection, error) {
	if err := s.ensureField(c, &core.TextField{Name: "name", Max: 120}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, MaxSelect: 1}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.TextField{Name: "theme", Max: 20}); err != nil {
		return nil, err
	}
	if err := s.ensureField(c, &core.FileField{Name: "avatar", MaxSelect: 1, MaxSize: 5 << 20}); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureModelsCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ModelsCollection); err == nil {
		return s.migrateModelsCollection(existing)
	}
	c := core.NewBaseCollection(ModelsCollection)
	c.ListRule = new("@request.auth.id != ''")
	c.ViewRule = new("@request.auth.id != ''")
	c.CreateRule = nil
	c.UpdateRule = nil
	c.DeleteRule = nil
	c.Fields.Add(&core.TextField{Name: "key", Required: true, Max: 200})
	c.Fields.Add(&core.TextField{Name: "provider", Required: true, Max: 80})
	c.Fields.Add(&core.TextField{Name: "display_name", Required: true, Max: 200})
	c.Fields.Add(&core.BoolField{Name: "supports_images"})
	c.Fields.Add(&core.BoolField{Name: "supports_search"})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	c.AddIndex("idx_models_key_unique", true, "key", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateModelsCollection(c *core.Collection) (*core.Collection, error) {
	if err := s.ensureField(c, &core.TextField{Name: "key", Required: true, Max: 200}); err != nil {
		return nil, err
	}
	// Populate key from id for existing records that were created before the key field existed
	records, err := s.App.FindRecordsByFilter(ModelsCollection, "key = '' || key = null", "", 200, 0)
	if err == nil {
		for _, r := range records {
			r.Set("key", r.Id)
			if err := s.App.Save(r); err != nil {
				return nil, err
			}
		}
	}
	return c, nil
}

func (s *Store) ensureUserModelAccessCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UserModelAccessCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(UserModelAccessCollection)
	ownerOnly := "@request.auth.id != '' && user = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "model_id", Required: true, Max: 200})
	c.AddIndex("idx_user_model_access_unique", true, "user,model_id", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureInvitationsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(InvitationsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(InvitationsCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.EmailField{Name: "email", Required: true})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.SelectField{Name: "role", Values: []string{RoleAdmin, RoleUser}, MaxSelect: 1, Required: true})
	c.Fields.Add(&core.DateField{Name: "expires_at", Required: true})
	c.Fields.Add(&core.DateField{Name: "used_at"})
	c.Fields.Add(&core.RelationField{Name: "created_by", CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.JSONField{Name: "initial_model_access"})
	addSystemDateFields(c)
	c.AddIndex("idx_invitations_token_hash", true, "token_hash", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// ensurePasswordResetsCollection mirrors the invitations collection: only
// admins can list/view resets through the API; create/update/delete have no
// rules (superuser only) because resets are issued and consumed exclusively
// through the store layer.
func (s *Store) ensurePasswordResetsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(PasswordResetsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(PasswordResetsCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "token_hash", Required: true, Max: 128})
	c.Fields.Add(&core.DateField{Name: "expires_at", Required: true})
	c.Fields.Add(&core.DateField{Name: "used_at"})
	c.Fields.Add(&core.RelationField{Name: "created_by", CollectionId: users.Id, MaxSelect: 1})
	addSystemDateFields(c)
	c.AddIndex("idx_password_resets_token_hash", true, "token_hash", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureChatsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ChatsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(ChatsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "title", Max: 500})
	c.Fields.Add(&core.SelectField{Name: "visibility", Values: []string{VisibilityPublic, VisibilityPrivate}, MaxSelect: 1})
	c.Fields.Add(&core.JSONField{Name: "messages"})
	c.Fields.Add(&core.JSONField{Name: "votes"})
	c.Fields.Add(&core.BoolField{Name: "web_search"})
	c.Fields.Add(&core.JSONField{Name: "branches"})
	c.Fields.Add(&core.JSONField{Name: "last_usage"})
	c.Fields.Add(&core.TextField{Name: "agent_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "preset", Max: 30})
	c.Fields.Add(&core.TextField{Name: "project_id", Max: 80})
	c.Fields.Add(&core.TextField{Name: "approval_mode", Max: 20})
	c.Fields.Add(&core.JSONField{Name: "pinned_plugins"})
	c.Fields.Add(&core.TextField{Name: "summary", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "summary_through", Max: maxLongTextChars})
	c.Fields.Add(&core.TextField{Name: "kind", Max: 20})
	c.Fields.Add(&core.BoolField{Name: "closed"})
	c.Fields.Add(&core.TextField{Name: "task_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "group_id", Max: 30})
	c.Fields.Add(&core.TextField{Name: "space_id", Max: 30})
	addSystemDateFields(c)
	c.AddIndex("idx_chats_owner", false, "owner", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateChatsCollectionForApprovalMode adds approval_mode to an existing
// chats collection: the chat's persisted composer permission choice
// ("ask" | "full"; empty = unset, fall back to the agent/default mode).
func (s *Store) migrateChatsCollectionForApprovalMode(c *core.Collection) error {
	return s.ensureField(c, &core.TextField{Name: "approval_mode", Max: 20})
}

// migrateChatsCollectionForPinned adds the pinned_plugins JSON column
// (the chat's persisted plugin selection) to an existing chats
// collection.
func (s *Store) migrateChatsCollectionForPinned(c *core.Collection) error {
	return s.ensureField(c, &core.JSONField{Name: "pinned_plugins"})
}

// migrateChatsCollectionForSummary adds summary and summary_through to an
// existing chats collection (conversation summarization).
func (s *Store) migrateChatsCollectionForSummary(c *core.Collection) error {
	if err := s.ensureField(c, &core.TextField{Name: "summary", Max: maxLongTextChars}); err != nil {
		return err
	}
	if err := s.ensureField(c, &core.TextField{Name: "summary_through", Max: maxLongTextChars}); err != nil {
		return err
	}
	// Existing DBs keep the implicit 5000-char cap unless it is raised here.
	if err := s.ensureFieldMax(c, "summary", maxLongTextChars); err != nil {
		return err
	}
	return s.ensureFieldMax(c, "summary_through", maxLongTextChars)
}

func (s *Store) ensureProjectsCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ProjectsCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(ProjectsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "name", Required: true, Max: maxProjectNameLen})
	c.Fields.Add(&core.TextField{Name: "description", Max: maxProjectDescLen})
	addSystemDateFields(c)
	c.AddIndex("idx_projects_owner", false, "owner", "")
	c.AddIndex("idx_projects_owner_name_unique", true, "owner, name", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureProjectFilesCollection(users, projects *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(ProjectFilesCollection); err == nil {
		return existing, nil
	}
	c := core.NewBaseCollection(ProjectFilesCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "project", Required: true, CollectionId: projects.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "path", Required: true, Max: maxPathLen})
	c.Fields.Add(&core.TextField{Name: "content", Max: maxFileChars})
	c.Fields.Add(&core.NumberField{Name: "size"})
	addSystemDateFields(c)
	c.AddIndex("idx_project_files_path_unique", true, "project, path", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) ensureAttachmentsCollection(users *core.Collection, chats *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(AttachmentsCollection); err == nil {
		return s.migrateAttachmentsCollection(existing)
	}
	c := core.NewBaseCollection(AttachmentsCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.RelationField{Name: "chat", CollectionId: chats.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "filename", Required: true, Max: 500})
	c.Fields.Add(&core.TextField{Name: "media_type", Max: 200})
	c.Fields.Add(&core.NumberField{Name: "size"})
	c.Fields.Add(&core.FileField{Name: "file", Required: true, MaxSelect: 1, MaxSize: 50 << 20})
	c.Fields.Add(&core.FileField{Name: "converted_file", MaxSelect: 1, MaxSize: 50 << 20})
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// migrateAttachmentsCollection adds fields introduced after the collection
// was first created. converted_file holds the Markdown conversion of the
// original document (produced client-side) used as LLM context.
func (s *Store) migrateAttachmentsCollection(c *core.Collection) (*core.Collection, error) {
	if err := s.ensureField(c, &core.FileField{Name: "converted_file", MaxSelect: 1, MaxSize: 50 << 20}); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) seedModels() error {
	collection, err := s.App.FindCollectionByNameOrId(ModelsCollection)
	if err != nil {
		return err
	}
	catalog := GetCatalogModels()
	catalogKeys := make(map[string]struct{}, len(catalog))

	for _, info := range catalog {
		catalogKeys[info.ID] = struct{}{}
		record, err := s.App.FindFirstRecordByFilter(ModelsCollection, "key = {:key}", dbx.Params{"key": info.ID})
		if err != nil {
			record = core.NewRecord(collection)
			record.Set("enabled", true)
		}
		record.Set("key", info.ID)
		record.Set("provider", info.Provider)
		record.Set("display_name", info.DisplayName)
		record.Set("supports_images", info.SupportsImages)
		record.Set("supports_search", info.SupportsSearch)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}

	// Disable models that are no longer in the catalog
	existing, err := s.App.FindRecordsByFilter(ModelsCollection, "", "", 200, 0)
	if err != nil {
		return err
	}
	for _, record := range existing {
		if _, ok := catalogKeys[record.GetString("key")]; ok {
			continue
		}
		record.Set("enabled", false)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ensureProviderKeysCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(ProviderKeysCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(ProviderKeysCollection)
	// Only admins can read/write provider keys; the actual key is encrypted anyway.
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "provider", Required: true, Max: 80})
	c.Fields.Add(&core.TextField{Name: "api_key_encrypted"})
	c.Fields.Add(&core.BoolField{Name: "configured"})
	c.Fields.Add(&core.DateField{Name: "updated_at"})
	c.AddIndex("idx_provider_keys_provider_unique", true, "provider", "")
	if err := s.App.Save(c); err != nil {
		return err
	}
	return nil
}

func (s *Store) ensureTitleGenerationPolicyCollection() error {
	if existing, err := s.App.FindCollectionByNameOrId(TitleGenerationPolicyCollection); err == nil {
		// Pre-existing installs predate the fallback model field.
		return s.ensureField(existing, &core.TextField{Name: "fallback_model_id", Max: 200})
	}
	c := core.NewBaseCollection(TitleGenerationPolicyCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "mode", Required: true, Max: 20})
	c.Fields.Add(&core.TextField{Name: "model_id", Max: 200})
	c.Fields.Add(&core.TextField{Name: "fallback_model_id", Max: 200})
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return err
	}
	return nil
}

func (s *Store) ensureWebSearchConfigCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(WebSearchConfigCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(WebSearchConfigCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "api_key_encrypted"})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return err
	}
	return nil
}

func (s *Store) ensureModelPresetsCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(ModelPresetsCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(ModelPresetsCollection)
	adminOnly := adminRule
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.TextField{Name: "preset_id", Required: true, Max: 30})
	c.Fields.Add(&core.TextField{Name: "model_id", Required: true, Max: 200})
	c.Fields.Add(&core.TextField{Name: "label", Required: true, Max: 50})
	c.AddIndex("idx_preset_id_unique", true, "preset_id", "")
	addSystemDateFields(c)
	if err := s.App.Save(c); err != nil {
		return err
	}
	return nil
}

func (s *Store) seedModelPresets() error {
	collection, err := s.App.FindCollectionByNameOrId(ModelPresetsCollection)
	if err != nil {
		return err
	}

	defaults := []struct {
		PresetID string
		ModelID  string
		Label    string
	}{
		{PresetID: "fast", ModelID: "chutes/gemma-4-31B-turbo-TEE", Label: "Rápido"},
		{PresetID: "reflect", ModelID: "chutes/Qwen/Qwen3.6-27B-TEE", Label: "Reflexionar"},
		{PresetID: "extended_context", ModelID: "openrouter/meta/muse-spark-1.3-contributor", Label: "Pensamiento Extendido"},
	}

	for _, d := range defaults {
		record, err := s.App.FindFirstRecordByFilter(ModelPresetsCollection, "preset_id = {:pid}", dbx.Params{"pid": d.PresetID})
		if err != nil {
			record = core.NewRecord(collection)
			record.Set("preset_id", d.PresetID)
			record.Set("model_id", d.ModelID)
			record.Set("label", d.Label)
			if err := s.App.Save(record); err != nil {
				return err
			}
			continue
		}

		if record.GetString("label") != d.Label {
			record.Set("label", d.Label)
			if err := s.App.Save(record); err != nil {
				return err
			}
		}
	}
	return nil
}
