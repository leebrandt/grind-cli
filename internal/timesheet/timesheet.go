// Package timesheet computes the `grind timesheet` weekly report.
//
// It is a pure package: a sheet is a function of .projects.json and one
// instant. The instant is passed in (no clock, no git), so the package has no
// write path and the week/day rules are testable without a workspace command.
//
// The hours are BILLABLE hours: every cell is Σ Session.Rounded, the same
// frozen figure an invoice charges. A running session has no Rounded yet, so
// it is absent until it is saved — the sheet never shows a number that no
// invoice could later reproduce.
//
// The week is Monday-first on purpose. report.Window is Sunday-first because
// hwd reports a business week; timesheet renders a calendar. The two windows
// are separate functions so the difference is visible at the call site rather
// than hidden behind a boolean.
package timesheet

import (
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/leebrandt/grind/internal/config"
	"github.com/leebrandt/grind/internal/grinderr"
	"github.com/leebrandt/grind/internal/workspace"
)

// maxNameWidth caps the shared name column. Twelve runes is wide enough for
// most project names and keeps the seven-column calendar from running off a
// normal terminal.
const maxNameWidth = 12

// Options selects the week and, optionally, one project.
type Options struct {
	WeeksBack int    // 0 = current week; N >= 1 = N complete weeks back
	Project   string // "" = every project
}

// Entry is one project's total for one local day, in billable seconds.
type Entry struct {
	Project string
	Seconds int64
}

// Day is one column of the calendar. Date is local midnight.
type Day struct {
	Date    time.Time
	Entries []Entry // seconds desc, then project asc
	Total   int64
}

// Sheet is everything one run renders.
type Sheet struct {
	Start     time.Time // Monday 00:00 local, inclusive
	End       time.Time // next Monday 00:00 local, exclusive
	Past      bool      // true when the week is complete
	Days      [7]Day    // index 0 = Monday
	Total     int64     // sum of Days[].Total
	Filter    string    // "" when unfiltered
	NameWidth int       // shared name column, capped at maxNameWidth
}

// Window returns the Monday-first reporting window at now.
func Window(now time.Time, weeksBack int) (start, end time.Time, past bool) {
	if weeksBack < 0 {
		// "Weeks back" is a direction; the sign is noise.
		weeksBack = -weeksBack
	}
	// Midnight today in local time, then back to the most recent Monday.
	// time.Weekday() is Sunday == 0, so this shift turns it into a
	// Monday-based offset: Sunday -> 6, Monday -> 0, Tuesday -> 1.
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start = day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	// AddDate, not 24-hour multiples: a week spanning a daylight-saving
	// change still begins and ends at local midnight.
	start = start.AddDate(0, 0, -7*weeksBack)
	return start, start.AddDate(0, 0, 7), weeksBack > 0
}

// Build reads .projects.json and computes the sheet for opts at now.
func Build(ws *workspace.Workspace, opts Options, now time.Time) (*Sheet, error) {
	projects, err := config.ReadProjects(ws.ProjectsConfigPath())
	if err != nil {
		return nil, err
	}
	if opts.Project != "" {
		if _, ok := projects.Projects[opts.Project]; !ok {
			return nil, grinderr.NewUser(fmt.Sprintf("Project '%s' does not exist.", opts.Project))
		}
	}

	start, end, past := Window(now, opts.WeeksBack)
	sheet := &Sheet{Start: start, End: end, Past: past, Filter: opts.Project}
	for i := range sheet.Days {
		sheet.Days[i].Date = start.AddDate(0, 0, i)
	}

	// Collect per-project, per-day totals. The project map is unordered; we
	// only emit into the sheet after sorting, so iteration order never leaks.
	//
	// An agg exists only once a session has passed both filters, so a project
	// present in the map always contributes at least one entry. The per-day
	// seen flag is the one that matters: a project worked on Monday has no
	// entry on Tuesday.
	type dayAgg struct {
		seconds int64
		seen    bool
	}
	type projAgg struct {
		days [7]dayAgg
	}

	aggs := make(map[string]*projAgg)
	for name, entry := range projects.Projects {
		if opts.Project != "" && name != opts.Project {
			continue
		}
		for _, sess := range entry.Sessions {
			// A running session has no Rounded yet — the value is written
			// when the session ends — so it is not billable time and does not
			// belong on a billing sheet. It appears once `grind save` ends it.
			if sess.End == nil {
				continue
			}
			if sess.Start.Before(start) || !sess.Start.Before(end) {
				// The end is EXCLUSIVE: a session starting at exactly next
				// Monday midnight belongs to the newer week.
				continue
			}
			i := dayIndex(sess.Start, start, now.Location())
			agg := aggs[name]
			if agg == nil {
				agg = &projAgg{}
				aggs[name] = agg
			}
			agg.days[i].seen = true
			// Rounded, never Duration: it is the frozen billing figure, so
			// the sheet's totals match what an invoice would charge for the
			// same sessions. A later change to billing.roundTo cannot rewrite
			// a week you already looked at.
			secs := sess.Rounded
			if secs < 0 {
				secs = 0
			}
			agg.days[i].seconds += secs
		}
	}

	names := make([]string, 0, len(aggs))
	for name := range aggs {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		agg := aggs[name]
		for i := 0; i < 7; i++ {
			d := agg.days[i]
			if !d.seen {
				continue
			}
			sheet.Days[i].Entries = append(sheet.Days[i].Entries, Entry{
				Project: name,
				Seconds: d.seconds,
			})
			sheet.Days[i].Total += d.seconds
			sheet.Total += d.seconds
		}
	}

	for i := range sheet.Days {
		sort.Slice(sheet.Days[i].Entries, func(a, b int) bool {
			ea, eb := sheet.Days[i].Entries[a], sheet.Days[i].Entries[b]
			if ea.Seconds != eb.Seconds {
				return ea.Seconds > eb.Seconds
			}
			return ea.Project < eb.Project
		})
	}

	sheet.NameWidth = computeNameWidth(sheet)
	return sheet, nil
}

// computeNameWidth returns the shared name column width: the longest project
// name in the sheet, capped at maxNameWidth. When nothing is in the window it
// stays 0; the CLI never renders a calendar in that case.
func computeNameWidth(sheet *Sheet) int {
	w := 0
	for _, day := range sheet.Days {
		for _, e := range day.Entries {
			if n := utf8.RuneCountInString(e.Project); n > w {
				w = n
			}
		}
	}
	if w > maxNameWidth {
		w = maxNameWidth
	}
	return w
}

// dayIndex returns which of the seven days t belongs to. It compares calendar
// dates rather than dividing elapsed seconds, because a DST week is 167 or 169
// hours long and the division puts late-Sunday sessions past day 6.
func dayIndex(t, weekStart time.Time, loc *time.Location) int {
	local := t.In(loc)
	for i := 0; i < 7; i++ {
		dayStart := weekStart.AddDate(0, 0, i)
		dayEnd := dayStart.AddDate(0, 0, 1)
		if !local.Before(dayStart) && local.Before(dayEnd) {
			return i
		}
	}
	// Unreachable by construction: every in-window instant falls in one of
	// the seven day ranges above.
	return 0
}
