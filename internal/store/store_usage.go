package store

import (
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// usage_daily: one row per (user, UTC day) with token and request totals.
// It backs the optional per-user daily token quota (DAILY_TOKEN_QUOTA env,
// 0 = unlimited). Accounting is best-effort: concurrent runs may lose an
// increment at the margin, which is acceptable for a quota rather than
// billing.

func usageDay(t time.Time) string { return t.UTC().Format("2006-01-02") }

func (s *Store) ensureUsageDailyCollection(users *core.Collection) (*core.Collection, error) {
	if existing, err := s.App.FindCollectionByNameOrId(UsageDailyCollection); err == nil {
		// Older binaries persisted this as UNIQUE(owner) WHERE day (the
		// columns/where arguments were swapped), which rejects the first
		// row of every new UTC day. Reconcile it in place.
		if err := s.ensureIndex(existing, "idx_usage_daily_owner_day", true, "owner, day", ""); err != nil {
			return nil, err
		}
		return existing, nil
	}
	c := core.NewBaseCollection(UsageDailyCollection)
	ownerOnly := "@request.auth.id != '' && owner = @request.auth.id"
	c.ListRule = new(ownerOnly)
	c.ViewRule = new(ownerOnly)
	c.CreateRule = new(ownerOnly)
	c.UpdateRule = new(ownerOnly)
	c.DeleteRule = new(ownerOnly)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "day", Required: true, Max: 10})
	c.Fields.Add(&core.NumberField{Name: "tokens", OnlyInt: true})
	c.Fields.Add(&core.NumberField{Name: "requests", OnlyInt: true})
	addSystemDateFields(c)
	c.AddIndex("idx_usage_daily_owner_day", true, "owner, day", "")
	if err := s.App.Save(c); err != nil {
		return nil, err
	}
	return c, nil
}

// GetUserTokensToday returns the tokens recorded for userID today (UTC).
func (s *Store) GetUserTokensToday(userID string) (int64, error) {
	rec, err := s.App.FindFirstRecordByFilter(
		UsageDailyCollection,
		"owner = {:o} && day = {:d}",
		dbx.Params{"o": userID, "d": usageDay(time.Now())},
	)
	if err != nil {
		return 0, nil // no row yet = zero usage
	}
	return int64(rec.GetFloat("tokens")), nil
}

// AddUserUsage records tokens (and one request) for userID today.
func (s *Store) AddUserUsage(userID string, tokens int64) error {
	if userID == "" {
		return nil
	}
	day := usageDay(time.Now())
	rec, err := s.App.FindFirstRecordByFilter(
		UsageDailyCollection,
		"owner = {:o} && day = {:d}",
		dbx.Params{"o": userID, "d": day},
	)
	if err != nil {
		collection, cErr := s.App.FindCollectionByNameOrId(UsageDailyCollection)
		if cErr != nil {
			return cErr
		}
		rec = core.NewRecord(collection)
		rec.Set("owner", userID)
		rec.Set("day", day)
		rec.Set("tokens", int64(0))
		rec.Set("requests", int64(0))
	}
	rec.Set("tokens", int64(rec.GetFloat("tokens"))+tokens)
	rec.Set("requests", int64(rec.GetFloat("requests"))+1)
	return s.App.Save(rec)
}
