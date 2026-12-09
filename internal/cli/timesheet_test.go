package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leebrandt/grind/internal/clock"
	"github.com/leebrandt/grind/internal/config"
	"github.com/leebrandt/grind/internal/grinderr"
)

// tsNow is the pinned instant for timesheet CLI tests: Wednesday 2026-12-02
// 14:05 local, so the current week is 2026-11-30 (Mon) through 2026-12-06 (Sun).
func tsNow() *clock.Fake {
	return clock.NewFake(time.Date(2026, 12, 2, 14, 5, 0, 0, time.Local))
}

func tsAt(year int, month time.Month, day, hour, min int) time.Time {
	return time.Date(year, month, day, hour, min, 0, 0, time.Local)
}

func tsEnded(start time.Time, duration int64) config.Session {
	end := start.Add(time.Duration(duration) * time.Second)
	return config.Session{Start: start, End: &end, Duration: duration, Rounded: duration}
}

func tsRunning(start time.Time) config.Session {
	return config.Session{Start: start}
}

func plantTimesheetProjects(t *testing.T, entries ...config.ProjectEntry) {
	t.Helper()
	cfg := config.DefaultProjects()
	for _, e := range entries {
		cfg.Projects[e.Name] = e
	}
	if err := config.WriteProjects(filepath.Join(".main", ".projects.json"), cfg); err != nil {
		t.Fatal(err)
	}
}

func canonicalTimesheetProjects(t *testing.T) {
	t.Helper()
	plantTimesheetProjects(t,
		config.ProjectEntry{Name: "leenix", Sessions: []config.Session{
			tsEnded(tsAt(2026, 11, 30, 9, 0), 12600), // Mon 3.5h
			tsEnded(tsAt(2026, 12, 2, 9, 0), 7200),   // Wed 2.0h
		}},
		config.ProjectEntry{Name: "blog", Sessions: []config.Session{
			tsEnded(tsAt(2026, 11, 30, 10, 0), 3600), // Mon 1.0h
		}},
		config.ProjectEntry{Name: "grind", Sessions: []config.Session{
			tsEnded(tsAt(2026, 12, 1, 9, 0), 14400), // Tue 4.0h
		}},
		config.ProjectEntry{Name: "ledger", Sessions: []config.Session{
			tsEnded(tsAt(2026, 12, 1, 13, 0), 2700), // Tue 0.75h
		}},
	)
}

const timesheetCanonical = `Week: 2026-11-30 (Mon) through 2026-12-06 (Sun)

Mon 11-30      Tue 12-01      Wed 12-02      Thu 12-03      Fri 12-04      Sat 12-05      Sun 12-06
-------------  -------------  -------------  -------------  -------------  -------------  -------------
leenix  3.50h  grind   4.00h  leenix  2.00h  —              —              —              —
blog    1.00h  ledger  0.75h
-------------  -------------  -------------  -------------  -------------  -------------  -------------
        4.50h          4.75h          2.00h          0.00h          0.00h          0.00h          0.00h

Week total: 11.25h
`

func TestTimesheetCanonical(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatalf("timesheet: %v", err)
	}
	if out != timesheetCanonical {
		t.Errorf("timesheet output:\n%q\nwant:\n%q", out, timesheetCanonical)
		// also show line-by-line for debugging
		gotLines := strings.Split(out, "\n")
		wantLines := strings.Split(timesheetCanonical, "\n")
		for i := 0; i < len(gotLines) || i < len(wantLines); i++ {
			var g, w string
			if i < len(gotLines) {
				g = gotLines[i]
			}
			if i < len(wantLines) {
				w = wantLines[i]
			}
			if g != w {
				t.Errorf("line %d:\n got: %q\nwant: %q", i+1, g, w)
			}
		}
	}
}

func TestTimesheetEmptyWeek(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t)

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatalf("timesheet: %v", err)
	}
	want := "Week: 2026-11-30 (Mon) through 2026-12-06 (Sun)\n\nNo work recorded this week.\n"
	if out != want {
		t.Fatalf("output:\n%q\nwant:\n%q", out, want)
	}
}

func TestTimesheetPastWeek(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t, config.ProjectEntry{Name: "leenix", Sessions: []config.Session{
		tsEnded(tsAt(2026, 11, 24, 9, 0), 3600), // previous week Monday
	}})

	out, err := executeAt(t, fake, tsNow(), "timesheet", "-w", "1")
	if err != nil {
		t.Fatalf("timesheet -w 1: %v", err)
	}
	if !strings.Contains(out, "Week: 2026-11-23 (Mon) through 2026-11-29 (Sun)") {
		t.Fatalf("missing past week header:\n%s", out)
	}
	if !strings.Contains(out, "leenix  1.00h") {
		t.Fatalf("missing entry:\n%s", out)
	}

	// Empty past week wording.
	_, cleanup2 := runInWorkspace(t)
	defer cleanup2()
	plantTimesheetProjects(t)
	out2, err := executeAt(t, fake, tsNow(), "timesheet", "-w", "1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2, "No work recorded that week.") {
		t.Fatalf("missing past empty wording:\n%s", out2)
	}
}

func TestTimesheetSumsSameDay(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t, config.ProjectEntry{Name: "blog", Sessions: []config.Session{
		tsEnded(tsAt(2026, 11, 30, 9, 0), 3600),
		tsEnded(tsAt(2026, 11, 30, 13, 0), 1800),
	}})

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "blog  1.50h") {
		t.Fatalf("output:\n%s", out)
	}
	// only one blog line
	if strings.Count(out, "blog") != 1 {
		t.Fatalf("blog appeared more than once:\n%s", out)
	}
}

// A running session has no Rounded yet, so it is not billable and does not
// appear. Only the ended sessions in the same project are shown.
func TestTimesheetExcludesRunningSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t, config.ProjectEntry{Name: "grind", Sessions: []config.Session{
		tsEnded(tsAt(2026, 12, 1, 9, 0), 3600),
		tsRunning(tsAt(2026, 12, 2, 12, 35)),
	}})

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	// The ended Monday session renders; the running Wednesday one is absent.
	if !strings.Contains(out, "grind  1.00h") {
		t.Fatalf("missing ended session:\n%s", out)
	}
	if strings.Contains(out, "*") {
		t.Fatalf("running session left a marker:\n%s", out)
	}
	if strings.Contains(out, "2.50h") {
		t.Fatalf("running session contributed hours:\n%s", out)
	}
}

func TestTimesheetCrossesMidnight(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	end := tsAt(2026, 12, 7, 2, 0) // next Monday 02:00, past the window end of 2026-12-07 00:00
	plantTimesheetProjects(t, config.ProjectEntry{Name: "leenix", Sessions: []config.Session{{
		Start: tsAt(2026, 12, 6, 23, 0), End: &end, Duration: 10800, Rounded: 10800,
	}}})

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	// The whole 3.00h stays on Sunday (its start day); Monday is empty, so its
	// cell is the em dash on the first entry row.
	lines := strings.Split(out, "\n")
	if len(lines) < 5 {
		t.Fatalf("output too short:\n%s", out)
	}
	entry := lines[4]
	if !strings.HasPrefix(entry, "—") {
		t.Fatalf("monday should be em dash, entry row: %q\nfull:\n%s", entry, out)
	}
	if !strings.Contains(out, "leenix  3.00h") {
		t.Fatalf("missing sunday 3.00h:\n%s", out)
	}
}

func TestTimesheetDeterministic(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	out1, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	out2, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	if out1 != out2 {
		t.Fatalf("outputs differ:\n%q\n%q", out1, out2)
	}
}

func TestTimesheetNoANSIEscapes(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\x1b") {
		t.Fatalf("output contains ANSI escape:\n%q", out)
	}
}

func TestTimesheetFilter(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	out, err := executeAt(t, fake, tsNow(), "timesheet", "leenix")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "grind") || strings.Contains(out, "blog") || strings.Contains(out, "ledger") {
		t.Fatalf("filtered output contains other projects:\n%s", out)
	}
	if !strings.Contains(out, "Week total (leenix): 5.50h") {
		t.Fatalf("missing filtered total:\n%s", out)
	}
}

func TestTimesheetNameTruncation(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t, config.ProjectEntry{
		Name:     "a-very-long-project-name",
		Sessions: []config.Session{tsEnded(tsAt(2026, 11, 30, 9, 0), 3600)},
	})

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "a-very-long…") {
		t.Fatalf("missing truncated name:\n%s", out)
	}
	if strings.Contains(out, "a-very-long-project-name") {
		t.Fatalf("full name should not appear:\n%s", out)
	}
}

func TestTimesheetNoTrailingWhitespace(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	out, err := executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}
	for i, line := range strings.Split(out, "\n") {
		if strings.TrimRight(line, " ") != line {
			t.Errorf("line %d has trailing whitespace: %q", i+1, line)
		}
	}
}

func TestTimesheetUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	plantTimesheetProjects(t)

	_, err := executeAt(t, fake, tsNow(), "timesheet", "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if grinderr.ExitCode(err) != 1 {
		t.Fatalf("exit code = %d, want 1", grinderr.ExitCode(err))
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Fatalf("message = %q", err.Error())
	}
}

func TestTimesheetTooManyArgs(t *testing.T) {
	_, err := execute(t, &fakeGit{}, "timesheet", "bob", "alice")
	if err == nil {
		t.Fatal("expected error")
	}
	if grinderr.ExitCode(err) != 1 {
		t.Fatalf("exit code = %d, want 1", grinderr.ExitCode(err))
	}
	if err.Error() != "timesheet takes at most one project" {
		t.Fatalf("message = %q", err.Error())
	}
}

func TestTimesheetInvalidWeeks(t *testing.T) {
	_, err := execute(t, &fakeGit{}, "timesheet", "-w", "abc")
	if err == nil {
		t.Fatal("expected error")
	}
	if grinderr.ExitCode(err) != 1 {
		t.Fatalf("exit code = %d, want 1", grinderr.ExitCode(err))
	}
	want := `Invalid value for -w/--weeks: "abc". Pass a whole number of weeks to look back — for example: grind timesheet -w 1`
	if err.Error() != want {
		t.Fatalf("message = %q, want %q", err.Error(), want)
	}
}

func TestTimesheetHelp(t *testing.T) {
	out, err := execute(t, &fakeGit{}, "timesheet", "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "-w, --weeks") {
		t.Fatalf("help missing -w flag:\n%s", out)
	}

	out2, err := execute(t, &fakeGit{}, "--help")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out2, "timesheet") {
		t.Fatalf("root help missing timesheet:\n%s", out2)
	}
}

func TestTimesheetWritesNothing(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	canonicalTimesheetProjects(t)

	before, err := os.ReadFile(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	commitsBefore := len(fake.commits)
	commitAllBefore := len(fake.commitAll)

	_, err = executeAt(t, fake, tsNow(), "timesheet")
	if err != nil {
		t.Fatal(err)
	}

	after, err := os.ReadFile(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatalf(".projects.json changed")
	}
	if len(fake.commits) != commitsBefore || len(fake.commitAll) != commitAllBefore {
		t.Fatalf("commits changed: commits %d->%d commitAll %d->%d", commitsBefore, len(fake.commits), commitAllBefore, len(fake.commitAll))
	}
}
