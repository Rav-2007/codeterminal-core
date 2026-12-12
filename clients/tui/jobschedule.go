package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// WHEN A SCHEDULED JOB RUNS (docs/SCHEDULER.md).
//
//	hourly                      every hour, on the hour
//	every 2h|3h|4h|6h|8h|12h    from midnight: every 6h is 00:00, 06:00, 12:00, 18:00
//	daily 09:00                 every day
//	weekdays 09:00              Monday to Friday
//	weekly mon 09:00            once a week
//
// Local time, and nothing more often than hourly: a job is a model call, and a
// schedule tighter than that is a bill nobody meant to run up. The same
// schedule becomes systemd's OnCalendar on Linux and launchd's
// StartCalendarInterval on macOS (jobtimer_*.go), and next() is what every
// "next run" shows.

type scheduleKind int

const (
	scheduleHourly scheduleKind = iota
	scheduleEvery               // every N hours, from midnight
	scheduleDaily
	scheduleWeekdays
	scheduleWeekly
)

// schedule is a parsed schedule.
type schedule struct {
	kind         scheduleKind
	every        int // hours, for scheduleEvery
	hour, minute int // for daily, weekdays and weekly
	weekday      time.Weekday
}

// everyHours are the intervals "every Nh" takes: the ones that divide a day,
// so a run falls at the same hours every day.
var everyHours = []int{2, 3, 4, 6, 8, 12}

// scheduleForms is what an unreadable schedule is answered with.
const scheduleForms = `"hourly", "every 2h" (or 3h, 4h, 6h, 8h, 12h), "daily 09:00", "weekdays 09:00" or "weekly mon 09:00"`

var weekdayNames = map[string]time.Weekday{
	"sun": time.Sunday, "sunday": time.Sunday, "mon": time.Monday, "monday": time.Monday,
	"tue": time.Tuesday, "tuesday": time.Tuesday, "wed": time.Wednesday, "wednesday": time.Wednesday,
	"thu": time.Thursday, "thursday": time.Thursday, "fri": time.Friday, "friday": time.Friday,
	"sat": time.Saturday, "saturday": time.Saturday,
}

// parseSchedule reads a schedule as the user typed it.
func parseSchedule(s string) (schedule, error) {
	f := strings.Fields(strings.ToLower(s))
	bad := func(why string) (schedule, error) {
		return schedule{}, fmt.Errorf("%q is not a schedule%s: use %s", strings.TrimSpace(s), why, scheduleForms)
	}
	switch {
	case len(f) == 1 && f[0] == "hourly":
		return schedule{kind: scheduleHourly}, nil
	case len(f) == 2 && f[0] == "every":
		n, unit := splitNumber(f[1])
		switch {
		case n == 0:
			return bad("")
		case unit == "m" || unit == "min" || unit == "s":
			return bad(" (a schedule is in hours: nothing runs more often than hourly)")
		case unit != "h":
			return bad("")
		}
		if n == 1 {
			return bad(` (every hour is "hourly")`)
		}
		for _, h := range everyHours {
			if n == h {
				return schedule{kind: scheduleEvery, every: n}, nil
			}
		}
		return bad(" (the hours must divide a day)")
	case len(f) == 2 && (f[0] == "daily" || f[0] == "weekdays"):
		hour, minute, ok := clockTime(f[1])
		if !ok {
			return bad(" (the time is HH:MM, 00:00 to 23:59)")
		}
		kind := scheduleDaily
		if f[0] == "weekdays" {
			kind = scheduleWeekdays
		}
		return schedule{kind: kind, hour: hour, minute: minute}, nil
	case len(f) == 3 && f[0] == "weekly":
		day, ok := weekdayNames[f[1]]
		if !ok {
			return bad(" (the day is mon, tue, wed, thu, fri, sat or sun)")
		}
		hour, minute, ok := clockTime(f[2])
		if !ok {
			return bad(" (the time is HH:MM, 00:00 to 23:59)")
		}
		return schedule{kind: scheduleWeekly, weekday: day, hour: hour, minute: minute}, nil
	}
	return bad("")
}

// splitNumber splits "12h" into 12 and "h"; n is 0 when there is no number.
func splitNumber(s string) (n int, unit string) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i > 3 {
		return 0, s
	}
	n, _ = strconv.Atoi(s[:i])
	return n, s[i:]
}

// clockTime reads HH:MM (or H:MM).
func clockTime(s string) (hour, minute int, ok bool) {
	hh, mm, found := strings.Cut(s, ":")
	if !found || len(hh) < 1 || len(hh) > 2 || len(mm) != 2 {
		return 0, 0, false
	}
	h, err1 := strconv.Atoi(hh)
	m, err2 := strconv.Atoi(mm)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || hh[0] == '+' || hh[0] == '-' {
		return 0, 0, false
	}
	return h, m, true
}

// String is the schedule in the form parseSchedule reads, which is how a job
// file keeps it.
func (s schedule) String() string {
	switch s.kind {
	case scheduleHourly:
		return "hourly"
	case scheduleEvery:
		return fmt.Sprintf("every %dh", s.every)
	case scheduleDaily:
		return fmt.Sprintf("daily %02d:%02d", s.hour, s.minute)
	case scheduleWeekdays:
		return fmt.Sprintf("weekdays %02d:%02d", s.hour, s.minute)
	}
	return fmt.Sprintf("weekly %s %02d:%02d", strings.ToLower(s.weekday.String()[:3]), s.hour, s.minute)
}

// describe is the schedule in words.
func (s schedule) describe() string {
	switch s.kind {
	case scheduleHourly:
		return "every hour, on the hour"
	case scheduleEvery:
		return fmt.Sprintf("every %d hours, from midnight", s.every)
	case scheduleDaily:
		return fmt.Sprintf("every day at %02d:%02d", s.hour, s.minute)
	case scheduleWeekdays:
		return fmt.Sprintf("weekdays at %02d:%02d", s.hour, s.minute)
	}
	return fmt.Sprintf("%ss at %02d:%02d", s.weekday, s.hour, s.minute)
}

// matches reports whether the schedule runs on day d (any day for the
// hourly kinds).
func (s schedule) matches(d time.Weekday) bool {
	switch s.kind {
	case scheduleWeekdays:
		return d >= time.Monday && d <= time.Friday
	case scheduleWeekly:
		return d == s.weekday
	}
	return true
}

// clockTimes are the times of day the schedule runs at, in order.
func (s schedule) clockTimes() [][2]int {
	switch s.kind {
	case scheduleHourly, scheduleEvery:
		step := 1
		if s.kind == scheduleEvery {
			step = s.every
		}
		var out [][2]int
		for h := 0; h < 24; h += step {
			out = append(out, [2]int{h, 0})
		}
		return out
	}
	return [][2]int{{s.hour, s.minute}}
}

// next is the first instant strictly after after whose clock, in after's
// location, shows a time the schedule runs at. It is what every "next run"
// shows; the operating system's timer decides what really happens in the
// hour a daylight-saving change skips or repeats.
func (s schedule) next(after time.Time) time.Time {
	y, m, d := after.Date()
	loc := after.Location()
	for day := 0; day <= 8; day++ {
		date := time.Date(y, m, d+day, 12, 0, 0, 0, loc) // noon: never in a gap
		if !s.matches(date.Weekday()) {
			continue
		}
		for _, hm := range s.clockTimes() {
			for _, t := range wallTimes(date, hm[0], hm[1]) {
				if t.After(after) {
					return t
				}
			}
		}
	}
	return time.Time{} // unreachable: every schedule runs at least weekly
}

// wallTimes are the instants on date's day whose clock shows hour:minute,
// earliest first: two in the hour a daylight-saving change repeats, and in
// the hour one skips, the instant just past the gap, as time.Date gives it.
func wallTimes(date time.Time, hour, minute int) []time.Time {
	t := time.Date(date.Year(), date.Month(), date.Day(), hour, minute, 0, 0, date.Location())
	var out []time.Time
	for _, c := range []time.Time{t.Add(-time.Hour), t, t.Add(time.Hour)} {
		if c.Hour() == hour && c.Minute() == minute && c.Day() == date.Day() {
			out = append(out, c)
		}
	}
	if len(out) == 0 {
		out = append(out, t)
	}
	return out
}

// onCalendar is the schedule as systemd.time(7)'s OnCalendar expression.
func (s schedule) onCalendar() string {
	switch s.kind {
	case scheduleHourly:
		return "*-*-* *:00:00"
	case scheduleEvery:
		return fmt.Sprintf("*-*-* 00/%d:00:00", s.every)
	case scheduleDaily:
		return fmt.Sprintf("*-*-* %02d:%02d:00", s.hour, s.minute)
	case scheduleWeekdays:
		return fmt.Sprintf("Mon..Fri *-*-* %02d:%02d:00", s.hour, s.minute)
	}
	return fmt.Sprintf("%s *-*-* %02d:%02d:00", s.weekday.String()[:3], s.hour, s.minute)
}

// calendarIntervals are the schedule as launchd.plist(5)'s
// StartCalendarInterval entries: each a set of Minute, Hour and Weekday keys
// (Weekday 0 is Sunday), one entry per distinct time.
func (s schedule) calendarIntervals() []map[string]int {
	var out []map[string]int
	switch s.kind {
	case scheduleHourly:
		return []map[string]int{{"Minute": 0}}
	case scheduleEvery:
		for _, hm := range s.clockTimes() {
			out = append(out, map[string]int{"Hour": hm[0], "Minute": 0})
		}
	case scheduleDaily:
		out = append(out, map[string]int{"Hour": s.hour, "Minute": s.minute})
	case scheduleWeekdays:
		for d := time.Monday; d <= time.Friday; d++ {
			out = append(out, map[string]int{"Weekday": int(d), "Hour": s.hour, "Minute": s.minute})
		}
	case scheduleWeekly:
		out = append(out, map[string]int{"Weekday": int(s.weekday), "Hour": s.hour, "Minute": s.minute})
	}
	return out
}
