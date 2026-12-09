package timesheet

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "time/tzdata" // DST test must run on images without a system zoneinfo

	"github.com/leebrandt/grind/internal/config"
	"github.com/leebrandt/grind/internal/grinderr"
	"github.com/leebrandt/grind/internal/workspace"
)

func plant(t *testing.T, entries ...config.ProjectEntry) *workspace.Workspace {
	t.Helper()
	root := t.TempDir()
	main := filepath.Join(root, ".main")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := config.DefaultProjects()
	for _, e := range entries {
		cfg.Projects[e.Name] = e
	}
	if err := config.WriteProjects(filepath.Join(main, ".projects.json"), cfg); err != nil {
		t.Fatal(err)
	}
	return &workspace.Workspace{Root: root, MainWorktree: main, BareRepo: filepath.Join(root, ".grind.repo.git")}
}

func at(year int, month time.Month, day, hour, min int) time.Time {
	return time.Date(year, month, day, hour, min, 0, 0, time.Local)
}

func ended(start time.Time, duration int64) config.Session {
	end := start.Add(time.Duration(duration) * time.Second)
	return config.Session{Start: start, End: &end, Duration: duration, Rounded: duration}
}

func running(start time.Time) config.Session {
	return config.Session{Start: start}
}

func TestWindowMondayStart(t *testing.T) {
	loc := time.Local
	wed := time.Date(2026, 12, 2, 14, 5, 0, 0, loc)
	mon := time.Date(2026, 11, 30, 0, 0, 0, 0, loc)
	sun := time.Date(2026, 12, 6, 23, 0, 0, 0, loc)

	tests := []struct {
		name      string
		now       time.Time
		weeksBack int
		wantStart time.Time
		wantPast  bool
	}{
		{"wednesday", wed, 0, mon, false},
		{"monday itself", mon, 0, mon, false},
		{"sunday reports previous monday", sun, 0, mon, false},
		{"past week", wed, 1, mon.AddDate(0, 0, -7), true},
		{"negative means back", wed, -1, mon.AddDate(0, 0, -7), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end, past := Window(tt.now, tt.weeksBack)
			if !start.Equal(tt.wantStart) {
				t.Fatalf("start = %v, want %v", start, tt.wantStart)
			}
			wantEnd := tt.wantStart.AddDate(0, 0, 7)
			if !end.Equal(wantEnd) {
				t.Fatalf("end = %v, want %v", end, wantEnd)
			}
			if past != tt.wantPast {
				t.Fatalf("past = %v, want %v", past, tt.wantPast)
			}
		})
	}
}

func TestWindowSpansDST(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("Europe/Berlin not available")
	}
	now := time.Date(2026, 3, 25, 12, 0, 0, 0, berlin) // week of DST spring-forward
	start, end, past := Window(now, 0)
	wantStart := time.Date(2026, 3, 23, 0, 0, 0, 0, berlin)
	wantEnd := time.Date(2026, 3, 30, 0, 0, 0, 0, berlin)
	if !start.Equal(wantStart) || !end.Equal(wantEnd) {
		t.Fatalf("window = [%v, %v), want [%v, %v)", start, end, wantStart, wantEnd)
	}
	if past {
		t.Fatal("expected current week")
	}
	if got := end.Sub(start); got != 167*time.Hour {
		// DST spring-forward week is 167 hours, not 168. This is why we
		// must not divide elapsed seconds by 86400 to find a day index.
		t.Fatalf("DST week duration = %v, want 167h", got)
	}
}

func TestBuildGroupsByStartDay(t *testing.T) {
	ws := plant(t, config.ProjectEntry{
		Name:     "leenix",
		Sessions: []config.Session{ended(at(2026, 11, 30, 9, 0), 3600), ended(at(2026, 12, 2, 9, 0), 7200)},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet.Days[0].Entries) != 1 || sheet.Days[0].Entries[0].Seconds != 3600 {
		t.Fatalf("monday: %+v", sheet.Days[0].Entries)
	}
	if len(sheet.Days[2].Entries) != 1 || sheet.Days[2].Entries[0].Seconds != 7200 {
		t.Fatalf("wednesday: %+v", sheet.Days[2].Entries)
	}
	if len(sheet.Days[1].Entries) != 0 {
		t.Fatalf("tuesday should be empty: %+v", sheet.Days[1].Entries)
	}
}

func TestBuildSumsSameProjectSameDay(t *testing.T) {
	ws := plant(t, config.ProjectEntry{
		Name: "blog",
		Sessions: []config.Session{
			ended(at(2026, 11, 30, 9, 0), 3600),
			ended(at(2026, 11, 30, 14, 0), 1800),
		},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	entries := sheet.Days[0].Entries
	if len(entries) != 1 || entries[0].Seconds != 5400 {
		t.Fatalf("entries: %+v", entries)
	}
}

func TestBuildOrdersBySecondsThenName(t *testing.T) {
	ws := plant(t,
		config.ProjectEntry{Name: "zed", Sessions: []config.Session{ended(at(2026, 11, 30, 9, 0), 3600)}},
		config.ProjectEntry{Name: "alpha", Sessions: []config.Session{ended(at(2026, 11, 30, 10, 0), 7200)}},
		config.ProjectEntry{Name: "beta", Sessions: []config.Session{ended(at(2026, 11, 30, 11, 0), 3600)}},
	)
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, e := range sheet.Days[0].Entries {
		got = append(got, e.Project)
	}
	want := []string{"alpha", "beta", "zed"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// A running session has no Rounded yet, so it is not billable time and must not
// appear. The project shows up once `grind save` ends the session.
func TestBuildExcludesRunningSession(t *testing.T) {
	now := at(2026, 12, 2, 14, 5)
	ws := plant(t, config.ProjectEntry{
		Name:     "grind",
		Sessions: []config.Session{running(now.Add(-90 * time.Minute))},
	})
	sheet, err := Build(ws, Options{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if sheet.Total != 0 {
		t.Fatalf("total = %d, want 0", sheet.Total)
	}
	if len(sheet.Days[2].Entries) != 0 {
		t.Fatalf("Tuesday has %d entries, want 0", len(sheet.Days[2].Entries))
	}
}

func TestBuildCrossesMidnightStaysOnStartDay(t *testing.T) {
	ws := plant(t, config.ProjectEntry{
		Name: "leenix",
		Sessions: []config.Session{{
			Start:    at(2026, 12, 6, 23, 0), // Sunday
			End:      ptrTime(at(2026, 12, 7, 2, 0)),
			Duration: 10800,
			Rounded:  10800,
		}},
	})
	// Query the week containing that Sunday (2026-11-30..2026-12-07).
	// now is Sunday itself, so the week is current.
	sheet, err := Build(ws, Options{}, at(2026, 12, 6, 23, 30))
	if err != nil {
		t.Fatal(err)
	}
	if sheet.Days[6].Total != 10800 {
		t.Fatalf("sunday total = %d, want 10800", sheet.Days[6].Total)
	}
	// Monday of that same week is day 0; the session belongs to Sunday only.
	if sheet.Days[0].Total != 0 {
		t.Fatalf("monday total = %d, want 0", sheet.Days[0].Total)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestBuildIgnoresOutsideWindow(t *testing.T) {
	ws := plant(t, config.ProjectEntry{
		Name: "leenix",
		Sessions: []config.Session{
			ended(at(2026, 12, 7, 0, 0), 3600),  // exactly next Monday midnight: excluded
			ended(at(2026, 11, 30, 0, 0), 1800), // exactly start: included
		},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if sheet.Total != 1800 {
		t.Fatalf("total = %d, want 1800", sheet.Total)
	}
}

// The sheet bills, so it counts Rounded: the frozen figure an invoice charges.
// Counting Duration would make the sheet disagree with the invoice for the same
// week.
func TestBuildUsesRoundedNotDuration(t *testing.T) {
	end := at(2026, 11, 30, 10, 0)
	ws := plant(t, config.ProjectEntry{
		Name: "leenix",
		Sessions: []config.Session{{
			Start: at(2026, 11, 30, 9, 0), End: &end, Duration: 3600, Rounded: 5400,
		}},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if got := sheet.Days[0].Entries[0].Seconds; got != 5400 {
		t.Fatalf("seconds = %d, want 5400 (Rounded, not Duration)", got)
	}
}

func TestBuildInvoicedAndUninvoicedIdentical(t *testing.T) {
	ws := plant(t, config.ProjectEntry{
		Name: "leenix",
		Sessions: []config.Session{
			func() config.Session { s := ended(at(2026, 11, 30, 9, 0), 3600); s.Invoiced = true; return s }(),
			ended(at(2026, 11, 30, 11, 0), 3600),
		},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	e := sheet.Days[0].Entries[0]
	if e.Seconds != 7200 {
		t.Fatalf("entry: %+v", e)
	}
}

func TestBuildFilterOneProject(t *testing.T) {
	ws := plant(t,
		config.ProjectEntry{Name: "leenix", Sessions: []config.Session{ended(at(2026, 11, 30, 9, 0), 3600)}},
		config.ProjectEntry{Name: "blog", Sessions: []config.Session{ended(at(2026, 11, 30, 10, 0), 3600)}},
	)
	sheet, err := Build(ws, Options{Project: "leenix"}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if sheet.Filter != "leenix" {
		t.Fatalf("filter = %q", sheet.Filter)
	}
	if sheet.NameWidth != len("leenix") {
		t.Fatalf("name width = %d", sheet.NameWidth)
	}
	for _, day := range sheet.Days {
		for _, e := range day.Entries {
			if e.Project != "leenix" {
				t.Fatalf("unexpected project %q", e.Project)
			}
		}
	}
}

func TestBuildUnknownProject(t *testing.T) {
	ws := plant(t)
	_, err := Build(ws, Options{Project: "nope"}, at(2026, 12, 2, 14, 5))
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

func TestBuildNameWidthCapped(t *testing.T) {
	long := "a-very-long-project-name"
	ws := plant(t, config.ProjectEntry{Name: long, Sessions: []config.Session{ended(at(2026, 11, 30, 9, 0), 3600)}})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if sheet.NameWidth != 12 {
		t.Fatalf("name width = %d, want 12", sheet.NameWidth)
	}
}

func TestBuildZeroSecondSessionStillAppears(t *testing.T) {
	end := at(2026, 11, 30, 9, 0)
	ws := plant(t, config.ProjectEntry{
		Name:     "leenix",
		Sessions: []config.Session{{Start: at(2026, 11, 30, 9, 0), End: &end, Duration: 0, Rounded: 0}},
	})
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	if len(sheet.Days[0].Entries) != 1 || sheet.Days[0].Entries[0].Seconds != 0 {
		t.Fatalf("entries: %+v", sheet.Days[0].Entries)
	}
}

func TestBuildTotalEqualsDayTotals(t *testing.T) {
	ws := plant(t,
		config.ProjectEntry{Name: "a", Sessions: []config.Session{ended(at(2026, 11, 30, 9, 0), 3600), ended(at(2026, 12, 2, 9, 0), 1800)}},
		config.ProjectEntry{Name: "b", Sessions: []config.Session{ended(at(2026, 12, 1, 9, 0), 7200)}},
	)
	sheet, err := Build(ws, Options{}, at(2026, 12, 2, 14, 5))
	if err != nil {
		t.Fatal(err)
	}
	var sum int64
	for _, d := range sheet.Days {
		sum += d.Total
	}
	if sheet.Total != sum {
		t.Fatalf("total %d != sum of days %d", sheet.Total, sum)
	}
}
