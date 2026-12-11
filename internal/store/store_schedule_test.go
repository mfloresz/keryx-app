package store

import (
	"testing"
	"time"
)

func TestScheduleOnceAndCron(t *testing.T) {
	// once: future fires once, past never.
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	sc, err := ParseSchedule("once:2026-01-02T09:00:00+01:00")
	if err != nil {
		t.Fatalf("parse once: %v", err)
	}
	if got := sc.Next(now); !got.Equal(time.Date(2026, 1, 2, 8, 0, 0, 0, time.UTC)) {
		t.Errorf("once next = %v", got)
	}
	if got := sc.Next(time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)); !got.IsZero() {
		t.Errorf("once past next = %v, want zero", got)
	}
	if _, err := ParseSchedule("once:not-a-date"); err == nil {
		t.Errorf("bad once accepted")
	}

	// cron weekday 9:00 Europe/Madrid (CET=UTC+1 in January).
	sc, err = ParseSchedule("cron:0 9 * * 1-5@Europe/Madrid")
	if err != nil {
		t.Fatalf("parse cron: %v", err)
	}
	// Thu 2026-01-01 07:30 UTC = 08:30 Madrid -> today 09:00 Madrid = 08:00 UTC.
	if got, want := sc.Next(now.Add(-150*time.Minute)), time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("cron same-day next = %v, want %v", got, want)
	}
	// Fri 2026-01-02 09:00 UTC = 10:00 Madrid -> next is Mon 2026-01-05 09:00 Madrid.
	fri := time.Date(2026, 1, 2, 9, 0, 0, 0, time.UTC)
	if got, want := sc.Next(fri), time.Date(2026, 1, 5, 8, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("cron weekend skip = %v, want %v", got, want)
	}
	// Steps and lists.
	sc, err = ParseSchedule("cron:*/30 8-9 * * *@UTC")
	if err != nil {
		t.Fatalf("parse cron steps: %v", err)
	}
	if got, want := sc.Next(time.Date(2026, 1, 1, 8, 15, 0, 0, time.UTC)), time.Date(2026, 1, 1, 8, 30, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("cron step next = %v, want %v", got, want)
	}
	for _, bad := range []string{"cron:61 * * * *@UTC", "cron:* * * * *", "cron:* * * * *@Nowhere/Place", "cron:* * * *"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Errorf("bad cron %q accepted", bad)
		}
	}
	// Round-trip String.
	sc, _ = ParseSchedule("cron:0 9 * * 1-5@Europe/Madrid")
	if sc.String() != "cron:0 9 * * 1-5@Europe/Madrid" {
		t.Errorf("cron String = %q", sc.String())
	}
}
