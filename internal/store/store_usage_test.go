package store

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tests"
)

func insertUsageRow(t *testing.T, s *Store, ownerID, day string, tokens int64) {
	t.Helper()
	collection, err := s.App.FindCollectionByNameOrId(UsageDailyCollection)
	if err != nil {
		t.Fatalf("find usage_daily collection: %v", err)
	}
	rec := core.NewRecord(collection)
	rec.Set("owner", ownerID)
	rec.Set("day", day)
	rec.Set("tokens", tokens)
	rec.Set("requests", int64(1))
	if err := s.App.Save(rec); err != nil {
		t.Fatalf("insert usage row day=%s: %v", day, err)
	}
}

// Regression test for the wrong idx_usage_daily_owner_day definition
// (UNIQUE(owner) WHERE day): the first run of a new UTC day must be able to
// create today's row alongside yesterday's instead of failing with
// "owner: Value must be unique".
func TestAddUserUsageAcrossDays(t *testing.T) {
	s := newProjectsTestStore(t)
	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")

	yesterday := usageDay(time.Now().AddDate(0, 0, -1))
	insertUsageRow(t, s, alice, yesterday, 500)

	if err := s.AddUserUsage(alice, 100); err != nil {
		t.Fatalf("add usage for new day: %v", err)
	}
	got, err := s.GetUserTokensToday(alice)
	if err != nil {
		t.Fatalf("get tokens today: %v", err)
	}
	if got != 100 {
		t.Errorf("tokens today = %d, want 100", got)
	}

	// Same-day runs update today's row in place.
	if err := s.AddUserUsage(alice, 50); err != nil {
		t.Fatalf("add usage same day: %v", err)
	}
	got, _ = s.GetUserTokensToday(alice)
	if got != 150 {
		t.Errorf("tokens today after second run = %d, want 150", got)
	}

	records, err := s.App.FindRecordsByFilter(UsageDailyCollection, "owner = {:o}", "", 0, 0,
		dbx.Params{"o": alice})
	if err != nil {
		t.Fatalf("list usage rows: %v", err)
	}
	if len(records) != 2 {
		t.Errorf("usage rows = %d, want 2 (yesterday + today)", len(records))
	}
}

// ensureUsageDailyCollection must repair the wrong index persisted by older
// binaries on collections that already exist.
func TestEnsureUsageDailyMigratesWrongIndex(t *testing.T) {
	app, err := tests.NewTestApp()
	if err != nil {
		t.Fatalf("test app: %v", err)
	}
	t.Cleanup(app.Cleanup)
	if err := app.Bootstrap(); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	s := New(app, nil)
	users, err := s.ensureUsersCollection()
	if err != nil {
		t.Fatalf("ensure users: %v", err)
	}

	// Recreate the collection exactly as the buggy binary persisted it.
	c := core.NewBaseCollection(UsageDailyCollection)
	c.Fields.Add(&core.RelationField{Name: "owner", Required: true, CollectionId: users.Id, MaxSelect: 1})
	c.Fields.Add(&core.TextField{Name: "day", Required: true, Max: 10})
	c.Fields.Add(&core.NumberField{Name: "tokens", OnlyInt: true})
	c.Fields.Add(&core.NumberField{Name: "requests", OnlyInt: true})
	addSystemDateFields(c)
	c.AddIndex("idx_usage_daily_owner_day", true, "owner", "day") // old buggy call
	if err := s.App.Save(c); err != nil {
		t.Fatalf("save legacy usage_daily: %v", err)
	}

	const alice = "alicetestuser01"
	s.createTestUser(t, alice, "alice@test.local")
	insertUsageRow(t, s, alice, usageDay(time.Now().AddDate(0, 0, -1)), 500)

	// The legacy index rejects today's row.
	if err := s.AddUserUsage(alice, 100); err == nil {
		t.Fatalf("expected unique violation with legacy index, got nil")
	}

	if _, err := s.ensureUsageDailyCollection(users); err != nil {
		t.Fatalf("ensure usage daily (migration): %v", err)
	}

	migrated, err := s.App.FindCollectionByNameOrId(UsageDailyCollection)
	if err != nil {
		t.Fatalf("reload usage_daily: %v", err)
	}
	want := indexSQL(UsageDailyCollection, "idx_usage_daily_owner_day", true, "owner, day", "")
	found := false
	for _, idx := range migrated.Indexes {
		if idx == want {
			found = true
		}
	}
	if !found {
		t.Errorf("migrated indexes = %v, want %q present", migrated.Indexes, want)
	}

	if err := s.AddUserUsage(alice, 100); err != nil {
		t.Fatalf("add usage after migration: %v", err)
	}
	got, _ := s.GetUserTokensToday(alice)
	if got != 100 {
		t.Errorf("tokens today after migration = %d, want 100", got)
	}
}
