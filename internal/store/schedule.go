package store

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Schedule bounds: the shortest interval we will run an automation is 15
// minutes (protects the scheduler and the AI provider quota); the longest is
// one week (168 hours).
const (
	minScheduleInterval = 15 * time.Minute
	maxScheduleInterval = 168 * time.Hour
)

// Schedule is a parsed automation schedule spec: a fixed interval
// ("every:<N>m" | "every:<N>h"), a daily time-of-day ("daily:HH:MM"), a
// one-shot instant ("once:<RFC3339>"), or a cron expression with an IANA
// timezone ("cron:<5 fields>@<tz>", e.g. "cron:0 9 * * 1-5@Europe/Madrid").
type Schedule struct {
	// Interval is set for "every:" specs.
	Interval time.Duration
	// DailyHour / DailyMinute are set for "daily:" specs (24h clock).
	DailyHour   int
	DailyMinute int
	// Once is set for "once:" specs.
	Once     time.Time
	once     bool
	cron     *cronSpec
	cronRaw  string
	cronZone string

	daily bool
}

// cronSpec is a parsed 5-field cron expression (minute hour dom month dow).
type cronSpec struct {
	minutes map[int]bool
	hours   map[int]bool
	dom     map[int]bool
	months  map[int]bool
	dow     map[int]bool // 0=Sunday (7 normalized to 0)
	domAny  bool
	dowAny  bool
	loc     *time.Location
}

// ParseSchedule accepts "every:<N>m" | "every:<N>h" (N >= 1, total interval
// between 15m and 168h) and "daily:HH:MM" (24h clock). Returns ErrInvalid
// otherwise.
func ParseSchedule(spec string) (*Schedule, error) {
	spec = strings.TrimSpace(spec)
	switch {
	case strings.HasPrefix(spec, "every:"):
		body := spec[len("every:"):]
		if len(body) < 2 {
			return nil, fmt.Errorf("bad interval spec: %w", ErrInvalid)
		}
		nStr, unit := body[:len(body)-1], body[len(body)-1:]
		if !allDigits(nStr) {
			return nil, fmt.Errorf("interval count must be a positive integer: %w", ErrInvalid)
		}
		n, _ := strconv.Atoi(nStr) // cannot fail: allDigits checked above
		var d time.Duration
		switch unit {
		case "m":
			d = time.Duration(n) * time.Minute
		case "h":
			d = time.Duration(n) * time.Hour
		default:
			return nil, fmt.Errorf("interval unit must be m or h: %w", ErrInvalid)
		}
		if d < minScheduleInterval || d > maxScheduleInterval {
			return nil, fmt.Errorf("interval out of range (15m..168h): %w", ErrInvalid)
		}
		return &Schedule{Interval: d}, nil
	case strings.HasPrefix(spec, "daily:"):
		body := spec[len("daily:"):]
		parts := strings.Split(body, ":")
		if len(parts) != 2 || len(parts[0]) != 2 || len(parts[1]) != 2 ||
			!allDigits(parts[0]) || !allDigits(parts[1]) {
			return nil, fmt.Errorf("daily spec must be daily:HH:MM: %w", ErrInvalid)
		}
		hh, _ := strconv.Atoi(parts[0]) // cannot fail: allDigits checked above
		mm, _ := strconv.Atoi(parts[1]) // cannot fail: allDigits checked above
		if hh > 23 || mm > 59 {
			return nil, fmt.Errorf("daily time out of range: %w", ErrInvalid)
		}
		return &Schedule{DailyHour: hh, DailyMinute: mm, daily: true}, nil
	case strings.HasPrefix(spec, "once:"):
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(spec[len("once:"):]))
		if err != nil {
			return nil, fmt.Errorf("once spec must be once:<RFC3339 with offset>: %w", ErrInvalid)
		}
		return &Schedule{Once: at, once: true}, nil
	case strings.HasPrefix(spec, "cron:"):
		body := strings.TrimSpace(spec[len("cron:"):])
		at := strings.LastIndex(body, "@")
		if at <= 0 || at == len(body)-1 {
			return nil, fmt.Errorf("cron spec must be cron:<expr>@<IANA timezone>: %w", ErrInvalid)
		}
		expr, zone := strings.TrimSpace(body[:at]), strings.TrimSpace(body[at+1:])
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return nil, fmt.Errorf("unknown timezone %q: %w", zone, ErrInvalid)
		}
		cs, err := parseCronExpr(expr, loc)
		if err != nil {
			return nil, err
		}
		return &Schedule{cron: cs, cronRaw: expr, cronZone: zone}, nil
	default:
		return nil, fmt.Errorf("unknown schedule spec: %w", ErrInvalid)
	}
}

func parseCronField(spec string, lo, hi int) (map[int]bool, bool, error) {
	out := make(map[int]bool)
	wildcard := spec == "*"
	for _, part := range strings.Split(spec, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, false, fmt.Errorf("bad cron field %q: %w", spec, ErrInvalid)
		}
		step := 1
		base := part
		if i := strings.Index(part, "/"); i >= 0 {
			base = part[:i]
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 {
				return nil, false, fmt.Errorf("bad cron step %q: %w", spec, ErrInvalid)
			}
			step = n
		}
		var from, to int
		if base == "*" {
			from, to = lo, hi
		} else if i := strings.Index(base, "-"); i >= 0 {
			var err error
			if from, err = strconv.Atoi(base[:i]); err != nil {
				return nil, false, fmt.Errorf("bad cron range %q: %w", spec, ErrInvalid)
			}
			if to, err = strconv.Atoi(base[i+1:]); err != nil {
				return nil, false, fmt.Errorf("bad cron range %q: %w", spec, ErrInvalid)
			}
		} else {
			v, err := strconv.Atoi(base)
			if err != nil {
				return nil, false, fmt.Errorf("bad cron value %q: %w", spec, ErrInvalid)
			}
			from, to = v, v
		}
		if from < lo || to > hi || from > to {
			return nil, false, fmt.Errorf("cron field %q out of range %d-%d: %w", spec, lo, hi, ErrInvalid)
		}
		for v := from; v <= to; v += step {
			out[v] = true
		}
	}
	return out, wildcard, nil
}

func parseCronExpr(expr string, loc *time.Location) (*cronSpec, error) {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields: %w", ErrInvalid)
	}
	cs := &cronSpec{loc: loc}
	var err error
	if cs.minutes, _, err = parseCronField(fields[0], 0, 59); err != nil {
		return nil, err
	}
	if cs.hours, _, err = parseCronField(fields[1], 0, 23); err != nil {
		return nil, err
	}
	if cs.dom, cs.domAny, err = parseCronField(fields[2], 1, 31); err != nil {
		return nil, err
	}
	if cs.months, _, err = parseCronField(fields[3], 1, 12); err != nil {
		return nil, err
	}
	var dowRaw map[int]bool
	if dowRaw, cs.dowAny, err = parseCronField(fields[4], 0, 7); err != nil {
		return nil, err
	}
	cs.dow = make(map[int]bool, len(dowRaw))
	for v := range dowRaw {
		cs.dow[v%7] = true
	}
	return cs, nil
}

func sortedKeys(m map[int]bool) []int {
	out := make([]int, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	// insertion sort (tiny sets): cron fields hold at most 60 values.
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

func (cs *cronSpec) next(after time.Time) time.Time {
	local := after.In(cs.loc)
	hours := sortedKeys(cs.hours)
	minutes := sortedKeys(cs.minutes)
	day := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, cs.loc)
	// Search day by day up to ~5 years (covers Feb 29 cycles).
	for offset := 0; offset < 5*366+2; offset++ {
		d := day.AddDate(0, 0, offset)
		if !cs.months[int(d.Month())] {
			continue
		}
		domHit := cs.dom[d.Day()]
		dowHit := cs.dow[int(d.Weekday())]
		dayHit := false
		if cs.domAny && cs.dowAny {
			dayHit = true
		} else if cs.domAny {
			dayHit = dowHit
		} else if cs.dowAny {
			dayHit = domHit
		} else {
			dayHit = domHit || dowHit // Vixie cron OR rule
		}
		if !dayHit {
			continue
		}
		for _, h := range hours {
			for _, m := range minutes {
				cand := time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, cs.loc)
				if cand.After(after) {
					return cand
				}
			}
		}
	}
	return time.Time{}
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// Next returns the next run strictly after `after`. Intervals advance by the
// duration; daily specs resolve to the next occurrence of HH:MM in the same
// location as `after` (today if still ahead, else tomorrow).
func (sc *Schedule) Next(after time.Time) time.Time {
	if sc.once {
		if sc.Once.After(after) {
			return sc.Once
		}
		return time.Time{}
	}
	if sc.cron != nil {
		return sc.cron.next(after)
	}
	if sc.daily {
		target := time.Date(after.Year(), after.Month(), after.Day(),
			sc.DailyHour, sc.DailyMinute, 0, 0, after.Location())
		if !target.After(after) {
			target = time.Date(after.Year(), after.Month(), after.Day()+1,
				sc.DailyHour, sc.DailyMinute, 0, 0, after.Location())
		}
		return target
	}
	return after.Add(sc.Interval)
}

// String returns the canonical spec.
func (sc *Schedule) String() string {
	if sc.once {
		return "once:" + sc.Once.Format(time.RFC3339)
	}
	if sc.cron != nil {
		return "cron:" + sc.cronRaw + "@" + sc.cronZone
	}
	if sc.daily {
		return fmt.Sprintf("daily:%02d:%02d", sc.DailyHour, sc.DailyMinute)
	}
	if sc.Interval%time.Hour == 0 {
		return fmt.Sprintf("every:%dh", int(sc.Interval/time.Hour))
	}
	return fmt.Sprintf("every:%dm", int(sc.Interval/time.Minute))
}
