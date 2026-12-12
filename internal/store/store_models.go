package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// ListModels returns the full model catalog ordered by provider and name.
func (s *Store) ListModels() ([]ModelRecord, error) {
	records, err := s.App.FindRecordsByFilter(
		ModelsCollection,
		"",
		"provider,display_name",
		200, 0,
	)
	if err != nil {
		return nil, err
	}
	out := make([]ModelRecord, 0, len(records))
	for _, r := range records {
		out = append(out, ModelRecord{
			ID:             r.GetString("key"),
			Provider:       r.GetString("provider"),
			DisplayName:    r.GetString("display_name"),
			SupportsImages: r.GetBool("supports_images"),
			SupportsSearch: r.GetBool("supports_search"),
			Enabled:        r.GetBool("enabled"),
			CreatedAt:      r.GetString("created"),
			UpdatedAt:      r.GetString("updated"),
		})
	}
	return out, nil
}

// SetModelEnabled enables or disables a catalog model.
func (s *Store) SetModelEnabled(modelKey string, enabled bool) error {
	record, err := s.App.FindFirstRecordByFilter(
		ModelsCollection,
		"key = {:key}",
		dbx.Params{"key": modelKey},
	)
	if err != nil {
		return ErrNotFound
	}
	record.Set("enabled", enabled)
	return s.App.Save(record)
}

// GetUserModelAccess returns the model IDs explicitly granted to a user.
func (s *Store) GetUserModelAccess(userID string) ([]string, error) {
	records, err := s.App.FindRecordsByFilter(
		UserModelAccessCollection,
		"user = {:user}",
		"+model_id",
		200, 0,
		dbx.Params{"user": userID},
	)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, r.GetString("model_id"))
	}
	return out, nil
}

// SetUserModelAccess replaces a user's explicit model access list.
func (s *Store) SetUserModelAccess(userID string, modelIDs []string) error {
	existing, err := s.App.FindRecordsByFilter(
		UserModelAccessCollection,
		"user = {:user}",
		"",
		200, 0,
		dbx.Params{"user": userID},
	)
	if err != nil {
		return err
	}
	for _, r := range existing {
		if err := s.App.Delete(r); err != nil {
			return err
		}
	}

	collection, err := s.App.FindCollectionByNameOrId(UserModelAccessCollection)
	if err != nil {
		return err
	}

	seen := make(map[string]struct{})
	for _, mid := range modelIDs {
		if _, ok := seen[mid]; ok {
			continue
		}
		seen[mid] = struct{}{}
		record := core.NewRecord(collection)
		record.Set("user", userID)
		record.Set("model_id", mid)
		if err := s.App.Save(record); err != nil {
			return err
		}
	}
	return nil
}

func allowedModelOf(m ModelRecord) AllowedModel {
	return AllowedModel{
		ID:             m.ID,
		Provider:       m.Provider,
		DisplayName:    m.DisplayName,
		SupportsImages: m.SupportsImages,
		SupportsSearch: m.SupportsSearch,
	}
}

// GetAllowedModels returns the enabled models the user may select (admins and users without an explicit access list see all enabled models).
func (s *Store) GetAllowedModels(userID string) ([]AllowedModel, error) {
	models, err := s.ListModels()
	if err != nil {
		return nil, err
	}

	user, err := s.GetUserByID(userID)
	if err != nil {
		return nil, err
	}

	// Admins (and users with no explicit model access list) see every
	// enabled model; a non-empty access list restricts to those models.
	var allowedSet map[string]struct{}
	if user.Role != RoleAdmin {
		allowedIDs, err := s.GetUserModelAccess(userID)
		if err != nil {
			return nil, err
		}
		if len(allowedIDs) > 0 {
			allowedSet = make(map[string]struct{}, len(allowedIDs))
			for _, id := range allowedIDs {
				allowedSet[id] = struct{}{}
			}
		}
	}

	out := make([]AllowedModel, 0, len(models))
	for _, m := range models {
		if !m.Enabled {
			continue
		}
		if allowedSet != nil {
			if _, ok := allowedSet[m.ID]; !ok {
				continue
			}
		}
		out = append(out, allowedModelOf(m))
	}
	return out, nil
}

// AssertModelAllowed returns an error unless the user may use modelID.
func (s *Store) AssertModelAllowed(userID, modelID string) error {
	models, err := s.GetAllowedModels(userID)
	if err != nil {
		return err
	}
	for _, m := range models {
		if m.ID == modelID {
			return nil
		}
	}
	return ErrForbidden
}

// GetModelPresets returns all configured model presets.
func (s *Store) GetModelPresets() ([]ModelPreset, error) {
	records, err := s.App.FindRecordsByFilter(
		ModelPresetsCollection,
		"",
		"preset_id",
		10, 0,
	)
	if err != nil {
		return nil, err
	}
	out := make([]ModelPreset, 0, len(records))
	for _, r := range records {
		out = append(out, ModelPreset{
			PresetID: r.GetString("preset_id"),
			ModelID:  r.GetString("model_id"),
			Label:    r.GetString("label"),
		})
	}
	return out, nil
}

// GetModelPreset returns one preset by ID, or ErrNotFound.
func (s *Store) GetModelPreset(presetID string) (ModelPreset, error) {
	record, err := s.App.FindFirstRecordByFilter(
		ModelPresetsCollection,
		"preset_id = {:pid}",
		dbx.Params{"pid": presetID},
	)
	if err != nil {
		return ModelPreset{}, ErrNotFound
	}
	return ModelPreset{
		PresetID: record.GetString("preset_id"),
		ModelID:  record.GetString("model_id"),
		Label:    record.GetString("label"),
	}, nil
}

// SetModelPreset creates or replaces a model preset.
func (s *Store) SetModelPreset(presetID, modelID string) error {
	record, err := s.App.FindFirstRecordByFilter(
		ModelPresetsCollection,
		"preset_id = {:pid}",
		dbx.Params{"pid": presetID},
	)
	if err != nil {
		return ErrNotFound
	}
	record.Set("model_id", modelID)
	return s.App.Save(record)
}
