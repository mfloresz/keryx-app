package store

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// Per-user skill activation preferences: a user can deactivate a visible
// skill (own or shared) so it disappears from their prompt input, system
// prompt and load_skill. Absence of a row means the default (active).
// Deleting the user or the skill cascades to their preferences.

func (s *Store) ensureUserSkillPrefsCollection() (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UserSkillPrefsCollection); err == nil {
		if err := s.migrateUserSkillPrefsCollection(existing); err != nil {
			return nil, err
		}
		return existing, nil
	}
	users, err := s.App.FindCollectionByNameOrId(UsersCollection)
	if err != nil {
		return nil, err
	}
	skills, err := s.App.FindCollectionByNameOrId(SkillsCollection)
	if err != nil {
		return nil, err
	}
	c := core.NewBaseCollection(UserSkillPrefsCollection)
	ownerRuleStr := "@request.auth.id != '' && user = @request.auth.id"
	c.ListRule = new(ownerRuleStr)
	c.ViewRule = new(ownerRuleStr)
	c.CreateRule = new(ownerRuleStr)
	c.UpdateRule = new(ownerRuleStr)
	c.DeleteRule = new(ownerRuleStr)
	c.Fields.Add(&core.RelationField{Name: "user", Required: true, CollectionId: users.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.RelationField{Name: "skill", Required: true, CollectionId: skills.Id, MaxSelect: 1, CascadeDelete: true})
	c.Fields.Add(&core.BoolField{Name: "enabled"})
	addSystemDateFields(c)
	c.AddIndex("idx_user_skill_prefs_user_skill_unique", true, "user, skill", "")
	c.AddIndex("idx_user_skill_prefs_user", false, "user", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

func (s *Store) migrateUserSkillPrefsCollection(c *core.Collection) error {
	ownerRuleStr := "@request.auth.id != '' && user = @request.auth.id"
	rulesChanged := c.ListRule == nil || *c.ListRule != ownerRuleStr ||
		c.ViewRule == nil || *c.ViewRule != ownerRuleStr ||
		c.CreateRule == nil || *c.CreateRule != ownerRuleStr ||
		c.UpdateRule == nil || *c.UpdateRule != ownerRuleStr ||
		c.DeleteRule == nil || *c.DeleteRule != ownerRuleStr
	if rulesChanged {
		c.ListRule = new(ownerRuleStr)
		c.ViewRule = new(ownerRuleStr)
		c.CreateRule = new(ownerRuleStr)
		c.UpdateRule = new(ownerRuleStr)
		c.DeleteRule = new(ownerRuleStr)
		if err := s.App.Save(c); err != nil {
			return err
		}
	}
	if err := s.ensureIndex(c, "idx_user_skill_prefs_user_skill_unique", true, "user, skill", ""); err != nil {
		return err
	}
	return s.ensureIndex(c, "idx_user_skill_prefs_user", false, "user", "")
}

// userSkillPrefsMap returns skillID → enabled for one user.
func (s *Store) userSkillPrefsMap(userID string) (map[string]bool, error) {
	records, err := s.App.FindRecordsByFilter(UserSkillPrefsCollection, "user = {:u}", "", 0, 0, dbx.Params{"u": userID})
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(records))
	for _, r := range records {
		out[r.GetString("skill")] = r.GetBool("enabled")
	}
	return out, nil
}

// SetSkillActivationForUser records the user's personal on/off choice for a
// skill they can see. Skills they cannot see are indistinguishable from
// missing ones.
func (s *Store) SetSkillActivationForUser(userID, skillID string, enabled bool) error {
	record, err := s.App.FindRecordById(SkillsCollection, skillID)
	if err != nil || (record.GetString("owner") != userID && !record.GetBool("shared")) {
		return ErrNotFound
	}
	pref, err := s.App.FindFirstRecordByFilter(UserSkillPrefsCollection, "user = {:u} && skill = {:s}", dbx.Params{"u": userID, "s": skillID})
	if err != nil || pref == nil {
		collection, cerr := s.App.FindCollectionByNameOrId(UserSkillPrefsCollection)
		if cerr != nil {
			return cerr
		}
		pref = core.NewRecord(collection)
		pref.Set("user", userID)
		pref.Set("skill", skillID)
	}
	pref.Set("enabled", enabled)
	return s.App.Save(pref)
}
