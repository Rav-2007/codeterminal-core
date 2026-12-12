package tui

import (
	"reflect"
	"testing"
	"time"
)

// SCHEDULES (jobschedule.go).

// EVERY FORM READS, AND READS BACK THE SAME.
func TestEveryScheduleFormReads(t *testing.T) {
	for in, want := range map[string]string{
		"hourly":              "hourly",
		"every 2h":            "every 2h",
		"every 3h":            "every 3h",
		"every 4h":            "every 4h",
		"every 6h":            "every 6h",
		"every 8h":            "every 8h",
		"every 12h":           "every 12h",
		"daily 09:00":         "daily 09:00",
		"daily 9:05":          "daily 09:05",
		"weekdays 23:59":      "weekdays 23:59",
		"weekly mon 09:00":    "weekly mon 09:00",
		"weekly Sunday 0:00":  "weekly sun 00:00",
		"  Weekly  FRI 17:30": "weekly fri 17:30",
	} {
		s, err := parseSchedule(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if s.String() != want {
			t.Errorf("%q reads back as %q, want %q", in, s.String(), want)
		}
		if again, err := parseSchedule(s.String()); err != nil || again != s {
			t.Errorf("%q: its own form %q reads as %+v (%v)", in, s.String(), again, err)
		}
	}
}

// GARBAGE, ANYTHING MORE OFTEN THAN HOURLY, AND A TIME THAT IS NOT ONE ARE
// REFUSED.
func TestASchedulePastTheGrammarIsRefused(t *testing.T) {
	for _, in := range []string{"", "minutely", "every", "every 30m", "every 45min", "every 10s", "every 1h",
		"every 5h", "every 24h", "every h", "every 1000h", "daily", "daily 24:00", "daily 09:60", "daily 9:5",
		"daily +9:00", "daily -1:00", "daily 0900", "weekdays", "weekly mon", "weekly funday 09:00",
		"weekly mon 9", "hourly 09:00", "daily 09:00 extra", "cron 0 9 * * *"} {
		if s, err := parseSchedule(in); err == nil {
			t.Errorf("%q was read as %v", in, s)
		}
	}
}

// NEXT IS STRICTLY AFTER, IN LOCAL TIME: across midnight, the weekend and the
// end of the week.
func TestTheNextRunIsTheFirstTimeAfter(t *testing.T) {
	loc := time.FixedZone("here", 5*3600+1800)
	at := func(y int, m time.Month, d, h, min int) time.Time { return time.Date(y, m, d, h, min, 0, 0, loc) }
	// 2026-12-11 is a Friday.
	for _, c := range []struct {
		sched string
		after time.Time
		want  time.Time
	}{
		{"daily 09:00", at(2026, 12, 11, 8, 59), at(2026, 12, 11, 9, 0)},
		{"daily 09:00", at(2026, 12, 11, 9, 0), at(2026, 12, 12, 9, 0)}, // at the time itself: the next one
		{"daily 09:00", at(2026, 12, 31, 23, 0), at(2027, 1, 1, 9, 0)},  // across the year
		{"weekdays 09:00", at(2026, 12, 11, 10, 0), at(2026, 12, 14, 9, 0)},
		{"weekdays 09:00", at(2026, 12, 13, 12, 0), at(2026, 12, 14, 9, 0)}, // from a Sunday
		{"weekly sun 18:00", at(2026, 12, 13, 18, 30), at(2026, 12, 20, 18, 0)},
		{"weekly fri 07:15", at(2026, 12, 11, 7, 14), at(2026, 12, 11, 7, 15)},
		{"hourly", at(2026, 12, 11, 10, 30), at(2026, 12, 11, 11, 0)},
		{"hourly", at(2026, 12, 11, 23, 0), at(2026, 12, 12, 0, 0)},
		{"every 6h", at(2026, 12, 11, 19, 0), at(2026, 12, 12, 0, 0)},
		{"every 8h", at(2026, 12, 11, 8, 0), at(2026, 12, 11, 16, 0)},
	} {
		s, err := parseSchedule(c.sched)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.next(c.after); !got.Equal(c.want) {
			t.Errorf("%s after %s: %s, want %s", c.sched, c.after.Format("Mon 2 Jan 15:04"), got.Format("Mon 2 Jan 15:04"), c.want.Format("Mon 2 Jan 15:04"))
		}
	}
}

// ACROSS A DAYLIGHT-SAVING CHANGE the wall-clock time holds, and a time the
// change skips is moved past the gap, never before the time asked about.
func TestTheNextRunHoldsItsWallClockAcrossDaylightSaving(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Skipf("no time zone database here: %v", err)
	}
	daily9, _ := parseSchedule("daily 09:00")
	// 2026-03-08 02:00 EST is 03:00 EDT; 2026-11-01 02:00 EDT is 01:00 EST.
	for _, after := range []time.Time{
		time.Date(2026, 3, 7, 12, 0, 0, 0, ny), time.Date(2026, 10, 31, 12, 0, 0, 0, ny),
	} {
		got := daily9.next(after)
		if got.Hour() != 9 || got.Minute() != 0 || got.Day() != after.AddDate(0, 0, 1).Day() {
			t.Errorf("daily 09:00 after %s is %s", after, got)
		}
	}
	gap, _ := parseSchedule("daily 02:30")
	after := time.Date(2026, 3, 7, 3, 0, 0, 0, ny)
	if got := gap.next(after); !got.After(after) || got.Day() != 8 {
		t.Errorf("daily 02:30 across the spring gap: %s", got)
	}
	// The hour the autumn change repeats runs twice by the clock: from the
	// first 01:00 the next is the second, an hour later, not 02:00.
	hourly, _ := parseSchedule("hourly")
	for t0 := time.Date(2026, 11, 1, 0, 0, 0, 0, ny); t0.Before(time.Date(2026, 11, 1, 4, 0, 0, 0, ny)); t0 = t0.Add(20 * time.Minute) {
		if got := hourly.next(t0); !got.After(t0) || got.Sub(t0) > time.Hour {
			t.Errorf("hourly after %s: %s", t0, got)
		}
	}
}

// THE SAME SCHEDULE, AS EACH SYSTEM'S TIMER READS IT.
func TestEachScheduleBecomesTheSystemsCalendar(t *testing.T) {
	for _, c := range []struct {
		sched     string
		systemd   string
		intervals []map[string]int
	}{
		{"hourly", "*-*-* *:00:00", []map[string]int{{"Minute": 0}}},
		{"every 8h", "*-*-* 00/8:00:00", []map[string]int{{"Hour": 0, "Minute": 0}, {"Hour": 8, "Minute": 0}, {"Hour": 16, "Minute": 0}}},
		{"daily 09:05", "*-*-* 09:05:00", []map[string]int{{"Hour": 9, "Minute": 5}}},
		{"weekdays 07:30", "Mon..Fri *-*-* 07:30:00", []map[string]int{
			{"Weekday": 1, "Hour": 7, "Minute": 30}, {"Weekday": 2, "Hour": 7, "Minute": 30}, {"Weekday": 3, "Hour": 7, "Minute": 30},
			{"Weekday": 4, "Hour": 7, "Minute": 30}, {"Weekday": 5, "Hour": 7, "Minute": 30}}},
		{"weekly sun 18:00", "Sun *-*-* 18:00:00", []map[string]int{{"Weekday": 0, "Hour": 18, "Minute": 0}}},
	} {
		s, err := parseSchedule(c.sched)
		if err != nil {
			t.Fatal(err)
		}
		if got := s.onCalendar(); got != c.systemd {
			t.Errorf("%s: OnCalendar=%s, want %s", c.sched, got, c.systemd)
		}
		if got := s.calendarIntervals(); !reflect.DeepEqual(got, c.intervals) {
			t.Errorf("%s: StartCalendarInterval %v, want %v", c.sched, got, c.intervals)
		}
	}
	if got := len(mustSchedule(t, "every 2h").calendarIntervals()); got != 12 {
		t.Errorf("every 2h has %d launchd entries, want 12", got)
	}
}

func mustSchedule(t *testing.T, s string) schedule {
	t.Helper()
	sched, err := parseSchedule(s)
	if err != nil {
		t.Fatal(err)
	}
	return sched
}
