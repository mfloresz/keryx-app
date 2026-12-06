package store

import (
	"github.com/pocketbase/pocketbase/core"
)

// Daily token quota setting (singleton): when a record exists its value
// wins over the DAILY_TOKEN_QUOTA env fallback. 0 means unlimited.

func (s *Store) ensureDailyQuotaCollection() error {
	if _, err := s.App.FindCollectionByNameOrId(DailyQuotaConfigCollection); err == nil {
		return nil
	}
	c := core.NewBaseCollection(DailyQuotaConfigCollection)
	adminOnly := "@request.auth.id != '' && @collection.users.id = @request.auth.id && @collection.users.role = 'admin'"
	c.ListRule = new(adminOnly)
	c.ViewRule = new(adminOnly)
	c.CreateRule = new(adminOnly)
	c.UpdateRule = new(adminOnly)
	c.DeleteRule = new(adminOnly)
	c.Fields.Add(&core.NumberField{Name: "quota_tokens", OnlyInt: true})
	addSystemDateFields(c)
	return s.App.Save(c)
}

// GetDailyQuota returns the persisted quota and whether one is configured.
func (s *Store) GetDailyQuota() (int64, bool, error) {
	records, err := s.App.FindRecordsByFilter(DailyQuotaConfigCollection, "", "-created", 1, 0)
	if err != nil {
		return 0, false, err
	}
	if len(records) == 0 {
		return 0, false, nil
	}
	return int64(records[0].GetFloat("quota_tokens")), true, nil
}

// UpsertDailyQuota persists the quota (0 = unlimited).
func (s *Store) UpsertDailyQuota(tokens int64) error {
	if tokens < 0 {
		return ErrInvalid
	}
	records, err := s.App.FindRecordsByFilter(DailyQuotaConfigCollection, "", "-created", 1, 0)
	if err != nil {
		return err
	}
	var record *core.Record
	if len(records) > 0 {
		record = records[0]
	} else {
		collection, err := s.App.FindCollectionByNameOrId(DailyQuotaConfigCollection)
		if err != nil {
			return err
		}
		record = core.NewRecord(collection)
	}
	record.Set("quota_tokens", tokens)
	return s.App.Save(record)
}
