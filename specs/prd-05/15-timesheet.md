# Spec 15: `grind timesheet` — a week of work, laid out by day

**Slice 15 of the Go rewrite of the grind CLI.** This slice adds one read-only
command that prints a week of recorded work as a calendar: seven day columns,
Monday through Sunday, each column listing the projects worked that day and the
hours spent on each.

The requirements live in `specs/prd-05/prd-05.md`. This spec is the *how*:
files, signatures, exact strings, geometry, ordering, and tests. Where the two
disagree, the PRD wins and this spec is wrong.

The change is vertical but small: one new pure package, one new CLI file, one
helper hoisted out of `hwd.go` so both commands share it, and a single
`AddCommand` line. No session math changes, no billing changes, no writes, no
git.

The user is learning Go with this project. Code must be idiomatic, readable,
and commented with *why* (not *what*). No clever one-liners.

## Design decisions

1. **A new package, `internal/timesheet`, not an extension of
   `internal/report`.** The two reports differ on the axis that defines them:
   `report` produces one row per project and answers "how much per project";
   `timesheet` produces one column per day and answers "what happened on
   Wednesday". They also disagree about where a week starts (Sunday vs Monday,
   deliberately — see decision 2). Folding a 7×N matrix into `report.Report`
   would give every `hwd` test a struct full of fields it never reads, and
   would put two different window rules behind one function name.

   What `timesheet` *does* copy from `report` is the shape: `Build(ws, opts,
   now)` with the instant passed in, no `Service`, no `Clock`, and no git
   import — so read-only is a property of the package, not a promise in a
   comment. `invoice.Generate` established this pattern.

2. **The Monday-first window is its own function, not `report.Window`.** The
   two windows genuinely differ by one day. Sharing would mean a
   `weekStartsMonday bool` parameter that each caller passes differently — a
   slower way of writing two functions, with a boolean nobody can read at the
   call site. `report.Window` and `report.InWindow` are untouched.

3. **The model holds seconds, never formatted strings.** `Build` returns
   `int64` seconds; the CLI formats with `projects.FormatHours`, the same
   helper `hwd` uses. This is what makes `1.00h` (not `1.50h`) the answer when
   `Duration` is 3600 and `Rounded` is 5400 (AC-013): the model never sees
   `Rounded` at all. It is also why no total can disagree with the rows above
   it — every total is summed from the same int64s.

4. **`Duration`, not `Rounded` (REQ-013).** A timesheet records time worked.
   Rounding to a billing bucket is `hwd`'s and `invoice`'s business; importing
   it here would make short sittings lie.

5. **A running session is clamped to its week.** Elapsed is
   `clamp(now, Start, weekEnd) - Start`, floored to whole seconds, never
   negative. One formula covers both cases: in the current week the clamp is
   `now`, so it is elapsed-so-far; in a past week the clamp is that week's end,
   so a session someone forgot to `grind save` three weeks ago cannot print
   500 hours in an old sheet. A special case per week shape would be two
   formulas to keep in agreement.

6. **The `*` marker gets a reserved gutter, not an appended character.** If
   `*` were appended only to running entries, that cell would be one rune
   wider than its neighbours and every column to its right would shift — the
   single defect that makes a calendar look broken. Every cell is therefore
   `nameWidth + 1 + 6 + 1` runes: name padded left, a space, hours
   right-aligned in six, and a one-rune gutter holding `*` or a space. Lines
   are right-trimmed afterwards so the gutter never leaves trailing whitespace
   (NFR-006).

7. **An empty day's `—` sits on the first entry row.** A row of its own would
   be a row that exists only when some day is empty, and the column would look
   detached from the calendar around it. Putting it on row 0 is also what the
   PRD's canonical block shows.

8. **No color, and no width fitting.** wwd and hwd both ask `terminal.Size` and
   `color.New`; timesheet deliberately asks neither. PRD NFR-002 wants piped
   output byte-identical to terminal output, and NFR-004 forbids reflowing —
   so the CLI must not call `fitColumns`, either. Dropping a day column loses
   data outright, and shrinking the name column would break the shared column
   width that makes seven columns read as a table.

9. **`parseWeeks` is parameterized, not duplicated.** Both commands need one
   rule with one error string. The helper moves to its own file and takes the
   command name; `hwd` renders a byte-identical message to today's
   (`grind hwd -w 1`), which the existing `hwd` tests already assert.

10. **Day index by calendar iteration, not by dividing seconds by 86400.** A
    week containing a daylight-saving change is 167 or 169 hours long, so
    `int(t.Sub(start).Hours() / 24)` puts a Sunday-evening session in day 6.9
    and, after truncation, sometimes in day 7 — an index out of range. Seven
    comparisons against local midnights are obviously correct, cheap, and
    teach the reader why the arithmetic is wrong.

11. **Map iteration never reaches the output (NFR-001).** Projects are read
    from a JSON map; entries are collected into a slice and sorted per day
    (seconds descending, then project name ascending). Without the sort, two
    runs would emit different row orders and a golden test would be a coin
    flip.

## Files and signatures

### `internal/timesheet/timesheet.go` — new file

Package comment must say what the package is, that it is pure (instant passed
in, no clock, no git, therefore no write path), and that it is Monday-first on
purpose while `report` is Sunday-first.

```go
package timesheet

// maxNameWidth caps the shared name column. Twelve runes is wide enough for
// most project names and keeps the seven-column calendar from running off a
// normal terminal.
const maxNameWidth = 12

// Options selects the week and, optionally, one project.
type Options struct {
	WeeksBack int    // 0 = current week; N >= 1 = N complete weeks back
	Project   string // "" = every project
}

// Entry is one project's total for one local day.
type Entry struct {
	Project string
	Seconds int64
	Running bool // at least one running session contributed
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
func Window(now time.Time, weeksBack int) (start, end time.Time, past bool)

// Build reads .projects.json and computes the sheet for opts at now.
func Build(ws *workspace.Workspace, opts Options, now time.Time) (*Sheet, error)
```

`Window`:

```go
func Window(now time.Time, weeksBack int) (start, end time.Time, past bool) {
	if weeksBack < 0 {
		weeksBack = -weeksBack // "weeks back" is a direction; the sign is noise
	}
	// Midnight today in local time, then back to the most recent Monday.
	// time.Weekday() is Sunday == 0, so this shift is what turns it into a
	// Monday-based offset: Sunday → 6, Monday → 0, Tuesday → 1.
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start = day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
	// AddDate, not 24-hour multiples: a week spanning a daylight-saving
	// change still begins and ends at local midnight.
	start = start.AddDate(0, 0, -7*weeksBack)
	return start, start.AddDate(0, 0, 7), weeksBack > 0
}
```

`Build` steps, in order:

1. `projects, err := config.ReadProjects(ws.ProjectsConfigPath())`; return err.
2. If `opts.Project != ""`, look it up. Missing → return the shared user error
   `grinderr.NewUser(fmt.Sprintf("Project '%s' does not exist.", opts.Project))`
   — same wording `invoice` and `projects` use, so the user learns one message.
3. `start, end, past := Window(now, opts.WeeksBack)`; build a `*Sheet` with
   those three fields and `Filter: opts.Project`.
4. For each candidate project (the filtered one, or all of them from the map),
   build a `[7]int64` of seconds and a `[7]bool` of running flags:
   - skip the session unless `!sess.Start.Before(start) && sess.Start.Before(end)`.
     The end is EXCLUSIVE: a session starting at exactly next Monday midnight
     belongs to the newer week.
   - `i := dayIndex(sess.Start, start, now.Location())`.
   - if `sess.End == nil`:
     - `elapsed := clampTime(now, sess.Start, end).Sub(sess.Start)` in seconds;
       if negative, 0.
     - `seconds[i] += elapsed; running[i] = true`.
   - else `seconds[i] += max(sess.Duration, 0)`.
   - remember that the project had at least one in-window session. A project
     with only fourths of a second of work still appears (REQ-018).
5. For each project that qualified, and each day it touched, append
   `Entry{Project, Seconds, Running}` to `sheet.Days[i].Entries`, then
   `sheet.Days[i].Total += Seconds` and `sheet.Total += Seconds`.
6. Set `sheet.Days[i].Date = start.AddDate(0, 0, i)` for all seven days, even
   empty ones.
7. Sort each day's entries: `Seconds` descending, then `Project` ascending.
8. Compute `NameWidth`: `max(1, min(longest project name in runes across all
   entries, maxNameWidth))`. When nothing is in the window it stays 0; the CLI
   never renders a calendar in that case.
9. Return.

Two unexported helpers:

```go
// dayIndex returns which of the seven days t belongs to. It compares calendar
// dates rather than dividing elapsed seconds, because a DST week is 167 or 169
// hours long and the division puts late-Sunday sessions at 6.9.
func dayIndex(t, weekStart time.Time, loc *time.Location) int

// clampTime returns t bounded to [lo, hi].
func clampTime(t, lo, hi time.Time) time.Time
```

`dayIndex` implementation: convert `t` to `loc`, then loop
`for i := 0; i < 7; i++ { d := weekStart.AddDate(0, 0, i); if !t.In(loc).Before(d) && t.In(loc).Before(d.AddDate(0, 0, 1)) { return i } }`
and return 0 as the unreachable fallback (documented as such; every in-window
instant matches by construction).

### `internal/cli/weeks.go` — new file

Move `parseWeeks` here from `hwd.go`, unchanged apart from the parameter:

```go
// parseWeeks turns the -w/--weeks value into a count of weeks back. Any whole
// number is accepted; the sign is ignored, because "weeks back" is already a
// direction and -3 and 3 name the same week. command is the command name used
// in the example, so the error tells the user how to fix the command they
// actually typed.
func parseWeeks(raw, command string) (int, error) {
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, grinderr.NewUser(fmt.Sprintf(
			"Invalid value for -w/--weeks: %q. Pass a whole number of weeks to look back — for example: grind %s -w 1",
			raw, command))
	}
	if n < 0 {
		n = -n
	}
	return n, nil
}
```

`hwd.go` keeps `noHwdArgs` and everything else; it deletes the local
`parseWeeks` and calls `parseWeeks(weeks, "hwd")`. The `strconv` import moves
out of `hwd.go` with it (verify with `go build`).

### `internal/cli/timesheet.go` — new file

```go
// newTimesheetCmd builds `grind timesheet`: one week of recorded work as seven
// day columns, Monday through Sunday.
//
// Read-only, like wwd and hwd — it never writes, commits or reads a worktree.
// It also never asks for the terminal width: REQ-004/NFR-004 say the calendar
// is always seven columns, so a narrow terminal overflows rather than losing a
// day. The clock is captured here and read once; the instant is handed to
// timesheet.Build, and the package itself has no clock.
func newTimesheetCmd(clk clock.Clock) *cobra.Command {
	var weeks string

	cmd := &cobra.Command{
		Use:   "timesheet [project]",
		Short: "Week of recorded work, laid out by day",
		Args:  timesheetArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			// Parse the flag before resolving the workspace: a usage error is
			// about how the command was typed, not about where it was typed.
			weeksBack, err := parseWeeks(weeks, "timesheet")
			if err != nil {
				return err
			}
			ws, err := workspace.Require(".")
			if err != nil {
				return err
			}
			var project string
			if len(args) == 1 {
				project = args[0]
			}
			sheet, err := timesheet.Build(ws, timesheet.Options{
				WeeksBack: weeksBack,
				Project:   project,
			}, clk.Now())
			if err != nil {
				return err
			}
			renderTimesheet(cmd.OutOrStdout(), sheet)
			return nil
		},
	}
	cmd.Flags().StringVarP(&weeks, "weeks", "w", "0", "weeks back to report (0 = this week)")
	return cmd
}

// timesheetArgs allows zero or one project. It is not cobra.MaximumNArgs
// because that returns a bare error, which main maps to exit 99; the PRD
// requires a user error and exit 1.
func timesheetArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return grinderr.NewUser("timesheet takes at most one project")
	}
	return nil
}
```

### `internal/cli/timesheet.go` — renderer

All in the same file, below the command. Reuse `padRight`, `padLeft`,
`truncate` from `table.go`; do not add new padding helpers.

```go
// hoursWidth is the width of the hours field: "10.25h" is six runes, and that
// is the widest a real week can produce for one project.
const hoursWidth = 6

func renderTimesheet(out io.Writer, sheet *timesheet.Sheet) {
	fmt.Fprintln(out, "Week: "+sheet.Start.Format("2006-01-02 (Mon)")+
		" through "+sheet.End.AddDate(0, 0, -1).Format("2006-01-02 (Mon)"))
	fmt.Fprintln(out)

	if !hasEntries(sheet) {
		fmt.Fprintln(out, emptyTimesheetLine(sheet.Past))
		return
	}

	w := sheet.NameWidth + 1 + hoursWidth + 1

	fmt.Fprintln(out, dayCells(sheet, func(day timesheet.Day) string {
		return padRight(day.Date.Format("Mon 01-02"), w)
	}))
	fmt.Fprintln(out, ruleLine(w))

	// The busiest day decides how many entry rows exist. A day with fewer
	// entries is padded with blanks, so the columns stay side by side.
	rows := 0
	for _, day := range sheet.Days {
		if len(day.Entries) > rows {
			rows = len(day.Entries)
		}
	}
	for r := 0; r < rows; r++ {
		row := r
		fmt.Fprintln(out, dayCells(sheet, func(day timesheet.Day) string {
			switch {
			case len(day.Entries) == 0:
				if row == 0 {
					return padRight("—", w)
				}
				return strings.Repeat(" ", w)
			case row < len(day.Entries):
				return entryCell(day.Entries[row], sheet.NameWidth)
			default:
				return strings.Repeat(" ", w)
			}
		}))
	}

	fmt.Fprintln(out, ruleLine(w))
	fmt.Fprintln(out, dayCells(sheet, func(day timesheet.Day) string {
		return padLeft(projects.FormatHours(day.Total)+"h", w-1) + " "
	}))
	fmt.Fprintln(out)
	fmt.Fprintln(out, weekTotalLine(sheet))
}

// dayCells renders one calendar row: each day's cell, two spaces apart, then
// trimmed so no line ends in whitespace (NFR-006).
func dayCells(sheet *timesheet.Sheet, cell func(timesheet.Day) string) string {
	parts := make([]string, len(sheet.Days))
	for i, day := range sheet.Days {
		parts[i] = cell(day)
	}
	return strings.TrimRight(strings.Join(parts, "  "), " ")
}

// ruleLine is the dashed divider under the header and above the day totals, so
// the totals read as a footer rather than as one more entry. The calendar is
// always seven columns.
func ruleLine(w int) string {
	dashes := strings.Repeat("-", w)
	parts := make([]string, 7)
	for i := range parts {
		parts[i] = dashes
	}
	return strings.Join(parts, "  ")
}

// entryCell is one project's line inside a day column: name left-aligned in the
// shared width, hours right-aligned in hoursWidth, then the marker gutter. The
// gutter is reserved on every cell so a running entry cannot widen its row and
// shift the columns to its right.
func entryCell(e timesheet.Entry, nameWidth int) string {
	marker := " "
	if e.Running {
		marker = "*"
	}
	return padRight(truncate(e.Project, nameWidth), nameWidth) +
		" " + padLeft(projects.FormatHours(e.Seconds)+"h", hoursWidth) + marker
}
```

The empties are computed with a small helper, not a literal in an `if`:

```go
// hasEntries reports whether any day has work. A week with none prints one
// line instead of an empty seven-column grid.
func hasEntries(sheet *timesheet.Sheet) bool

// emptyTimesheetLine words the empty state for the week being reported,
// matching hwd's "this week"/"that week" switch.
func emptyTimesheetLine(past bool) string   // "No work recorded this week." / "...that week."

// weekTotalLine is the closing line: "Week total: 10.75h" unfiltered,
// "Week total (leenix): 5.50h" when one project was asked for.
func weekTotalLine(sheet *timesheet.Sheet) string
```

Rendering rules, exactly:

- **Column width** `w = sheet.NameWidth + 1 + hoursWidth + 1`.
- **Cells** are built as plain strings and joined with two spaces, then the
  whole line is `strings.TrimRight(line, " ")`. Never pad the final cell on the
  right hoping it will not matter; trim explicitly.
- **Header cell**: `padRight(day.Date.Format("Mon 01-02"), w)` — e.g. `Mon 11-30`.
- **Rule cell**: `strings.Repeat("-", w)`.
- **Entry cell**: `padRight(truncate(e.Project, sheet.NameWidth), sheet.NameWidth) + " " + padLeft(projects.FormatHours(e.Seconds)+"h", hoursWidth) + marker`,
  where `marker` is `"*"` when `e.Running`, else `" "`.
  The `truncate` call is what implements the 11-runes-plus-`…` cap when
  `NameWidth` is at `maxNameWidth` (AC-012).
- **Blank cell**: `strings.Repeat(" ", w)`.
- **Empty-day cell**: `padRight("—", w)` on row 0 only; blank cells after that.
  An entry row is emitted only if some day has an entry at that index, so a
  week whose busiest day has two entries renders exactly two entry rows.
- **Day-total cell**: `padLeft(projects.FormatHours(day.Total)+"h", w-1) + " "`.
  Right-aligning to `w-1` lines the total's right edge up with the entries'
  hours, which also end at `w-1`, rather than with the marker gutter.
- Colors: none. Do not create a palette in this file.

### `internal/cli/root.go`

- `root.AddCommand(newTimesheetCmd(clk))` — add it next to `newHwdCmd(clk)`.
- Bump `const version` from `0.99.2` to `0.99.3`.

## Behavior

### Command shape

```text
grind timesheet [project] [-w|--weeks N]
```

| Invocation | Week | Projects |
|---|---|---|
| `grind timesheet` | Monday through Sunday of this week | all |
| `grind timesheet -w 1` | the complete previous week | all |
| `grind timesheet leenix` | this week | only `leenix` |
| `grind timesheet leenix -w 2` | two weeks back | only `leenix` |

### Week window

```text
start:   Monday 00:00 local, inclusive
end:     next Monday 00:00 local, exclusive
current: -w 0, Past == false, days after today are simply empty
past:    -w N, N >= 1, every day complete
```

### Session → day

```text
counted when:   Start in [start, end)
assigned to:    the local calendar date of Start; never split at midnight
seconds:        ended  -> max(Duration, 0)
                running -> clamp(now, Start, end) - Start, floored, min 0
summed:         same project, same day -> one entry
ordered:        seconds desc, then project name asc
```

### Canonical rendering

Pinned clock: Wednesday 2026-12-02 14:05 local (the current week is
2026-11-30 through 2026-12-06). Fixture sessions:

| Project | Start (local) | Seconds | Running |
|---|---|---|---|
| leenix | Mon 11-30 09:00 | 12600 | no |
| blog | Mon 11-30 10:00 | 3600 | no |
| grind | Tue 12-01 09:00 | 14400 | no |
| ledger | Tue 12-01 13:00 | 2700 | no |
| leenix | Wed 12-02 09:00 | 7200 | no |
| grind | Wed 12-02 12:35 | 5400 (elapsed to now) | yes |

`NameWidth` is 6 (`leenix`), so each column is 14 runes wide. Exact bytes:

```text
Week: 2026-11-30 (Mon) through 2026-12-06 (Sun)

Mon 11-30       Tue 12-01       Wed 12-02       Thu 12-03       Fri 12-04       Sat 12-05       Sun 12-06
--------------  --------------  --------------  --------------  --------------  --------------  --------------
leenix  3.50h   grind   4.00h   leenix  2.00h   —               —               —               —
blog    1.00h   ledger  0.75h   grind   1.50h*
--------------  --------------  --------------  --------------  --------------  --------------  --------------
        4.50h           4.75h           3.50h           0.00h           0.00h           0.00h           0.00h

Week total: 12.75h
```

The file ends with a single newline after the week-total line. No line has
trailing whitespace.

### Empty week

```text
Week: 2026-11-30 (Mon) through 2026-12-06 (Sun)

No work recorded this week.
```

A past week says `No work recorded that week.` Nothing else is printed: no
rules, no grid, no week total.

### Filtered

`grind timesheet leenix` against the fixture above renders the same grid with
only `leenix` entries and closes with `Week total (leenix): 5.50h`. The
`NameWidth` is recomputed from the entries that remain, so a single-project
sheet is narrow.

### Errors and exit codes

| Condition | Exit | Message |
|---|---|---|
| `-w abc` | 1 | `Invalid value for -w/--weeks: "abc". Pass a whole number of weeks to look back — for example: grind timesheet -w 1` |
| Two positional args | 1 | `timesheet takes at most one project` |
| Unknown project | 1 | `Project '<name>' does not exist.` |
| Not in a workspace | 1 | the existing `workspace.Require` error |
| `.projects.json` unreadable | 2 | the existing config read error |

## Tests

### `internal/timesheet/timesheet_test.go`

Add `import _ "time/tzdata"` to the test file so the DST case runs on images
without a system zoneinfo; it is standard library and keeps the test honest
everywhere.

- **`TestWindowMondayStart`** — table-driven, all against `time.Local`:
  a Wednesday reports Monday 00:00; a Monday reports that same day; a Sunday
  reports the Monday six days earlier; `-w 1` reports the previous Monday;
  a negative weeks-back equals its magnitude. Assert `End == Start.AddDate(0, 0, 7)`
  and `Past` in every case.
- **`TestWindowSpansDST`** — load `Europe/Berlin`, skip if `LoadLocation`
  fails; the week containing Monday 2026-03-23 starts at 2026-03-23 00:00
  local and ends 2026-03-30 00:00 local, and `End.Sub(Start)` is 167 hours.
  This is the regression guard for decision 10.
- **`TestBuildGroupsByStartDay`** — sessions on Monday and Wednesday land in
  `Days[0]` and `Days[2]`; the other days are empty.
- **`TestBuildSumsSameProjectSameDay`** — two 1h and 0.5h `blog` sessions on
  one day produce one entry of 3600+1800 seconds.
- **`TestBuildOrdersBySecondsThenName`** — a day with `zed` 1h, `alpha` 2h and
  `beta` 1h orders `alpha`, `beta`, `zed`.
- **`TestBuildRunningSessionElapsed`** — `End == nil`, started 90 minutes
  before the pinned now, contributes 5400 seconds, `Running == true`, and is
  included in the day total and the week total.
- **`TestBuildRunningSessionClampedInPastWeek`** — a session started 20 days
  ago and still running appears in its own week with `weekEnd - Start`
  seconds, not 20 days' worth.
- **`TestBuildCrossesMidnightStaysOnStartDay`** — a session starting Sunday
  23:00 and ending Monday 02:00 contributes all 10800 seconds to Sunday and
  nothing to Monday (AC-006).
- **`TestBuildIgnoresOutsideWindow`** — a session that starts the Monday after
  the window contributes nothing; a session starting exactly at `start`
  counts.
- **`TestBuildUsesDurationNotRounded`** — Duration 3600, Rounded 5400 → the
  entry is 3600 (AC-013).
- **`TestBuildInvoicedAndUninvoicedIdentical`** — one invoiced and one
  uninvoiced session of equal length on the same project and day sum with
  `Running == false` and no distinguishing field (AC-009).
- **`TestBuildFilterOneProject`** — with `Project: "leenix"`, no other
  project's name appears anywhere in `Sheet.Days`, `Filter == "leenix"`, and
  `NameWidth` reflects only `leenix`.
- **`TestBuildUnknownProject`** — error, `grinderr.ExitCode(err) == 1`, exact
  message.
- **`TestBuildNameWidthCapped`** — a 20-rune project name yields
  `NameWidth == 12`; a 4-rune name yields 4.
- **`TestBuildZeroSecondSessionStillAppears`** — an ended session with
  Duration 0 produces an entry with 0 seconds (REQ-018).
- **`TestBuildTotalEqualsDayTotals`** — `sheet.Total` equals the sum of
  `Days[].Total` for a mixed fixture.

Fixtures: write `.projects.json` directly with `config.WriteProjects` into
`.main/`, the way `hwd_test.go`'s `plantProjects` does. Do not copy that
helper — it lives in another package's test file; write a local one.

### `internal/cli/timesheet_test.go`

Use `runInWorkspace`, `executeAt` and `clock.NewFake` from `cli_test.go`.
Pinned instant: Wednesday 2026-12-02 14:05 local. Assert full output equality
against the canonical block for the golden test; use `strings.Contains` for the
rest.

- **`TestTimesheetCanonical`** — plant the canonical fixture, assert the exact
  block from this spec byte for byte (AC-001).
- **`TestTimesheetEmptyWeek`** — no sessions: header, blank line,
  `No work recorded this week.` and nothing else (AC-002).
- **`TestTimesheetPastWeek`** — a session in the previous week, `-w 1`: the
  header names the previous Monday through Sunday and the session appears
  there (AC-003). Also assert the empty-past wording with no sessions.
- **`TestTimesheetSumsSameDay`** — two `blog` sessions on one day render once
  at `1.50h` (AC-004).
- **`TestTimesheetRunningSession`** — running `grind` renders `grind   1.50h*`
  (AC-005).
- **`TestTimesheetCrossesMidnight`** — Sunday 23:00 → Monday 02:00 renders
  3.00h on the Sunday column and Monday is `—` (AC-006).
- **`TestTimesheetDeterministic`** — run twice, assert identical bytes
  (AC-007).
- **`TestTimesheetNoANSIEscapes`** — the captured output contains no `\x1b`
  (AC-008). The capture is a buffer, i.e. a non-terminal, so this is also the
  NFR-002 check.
- **`TestTimesheetFilter`** — `timesheet leenix` contains no `grind`, no
  `blog`, and ends with `Week total (leenix): 5.50h` (AC-015).
- **`TestTimesheetNameTruncation`** — a project named
  `a-very-long-project-name` renders as `a-very-long…` and the header/rule
  lines are still 7 columns wide (AC-012).
- **`TestTimesheetNoTrailingWhitespace`** — no line in the output ends with a
  space (AC-014).
- **`TestTimesheetUnknownProject`** — exit 1, exact message (AC-010).
- **`TestTimesheetTooManyArgs`** — `timesheet bob alice` exits 1 with
  `timesheet takes at most one project` (AC-011).
- **`TestTimesheetInvalidWeeks`** — `-w abc` exits 1 and the message contains
  `grind timesheet -w 1` (REQ-005).
- **`TestTimesheetHelp`** — `grind timesheet --help` contains `-w, --weeks`
  and the command is not hidden: `grind --help` lists `timesheet`.
- **`TestTimesheetWritesNothing`** — snapshot the `.projects.json` bytes and
  the fake's commit logs before and after; both unchanged (REQ-030).

### `internal/cli/hwd_test.go`

`TestParseWeeks` (add if absent) now calls the parameterized helper and
asserts both messages: `parseWeeks("abc", "hwd")` renders `grind hwd -w 1`,
`parseWeeks("abc", "timesheet")` renders `grind timesheet -w 1`. The existing
`hwd` CLI tests must stay green with no changes — if one breaks, the refactor
changed behavior and the refactor is wrong.

## Docs touched

- `AGENTS.md`: add `15 | Timesheet (`grind timesheet`) | ✅ done` to the Slices
  table once the slice lands. Under "Command pattern", add one bullet after the
  `hwd` line: `timesheet` is the read-only day view; it reuses `hwd`'s `-w`
  flag but its week starts Monday, because it renders a calendar, so the two
  reports' week totals do not reconcile for the same `-w`.
- `README.md`: a `#### timesheet` section with the command shape, the `-w`
  flag, the project filter, and one sample block.

## Deviations from the PRD

None. Two clarifications that are not deviations:

- PRD REQ-024 says an empty day renders "a single `—` line"; this spec places
  that `—` on the first entry row, per decision 7, which is what the PRD's own
  canonical block shows.
- PRD NFR-004 ("never truncated to fit") plus NFR-002 ("piped equals terminal")
  together forbid calling `terminal.Size`, `fitColumns`, or `color` from this
  command. That is why this file has none of the three, unlike its siblings.

## Definition of done

- `grind timesheet` prints the canonical seven-column calendar for the current
  week, Monday first, and `grind timesheet leenix` filters to one project.
- `-w N` selects the complete week N weeks back; `-w abc` exits 1 with the
  timesheet-specific example.
- Ended sessions contribute `Duration`; running sessions contribute elapsed,
  clamped to their week, and are marked `*` in a reserved gutter so no row is
  ever wider than another.
- Cross-midnight sessions stay on their start day. Same-project same-day
  sessions are summed. Empty days show `—` on the first entry row.
- An empty week prints one line and exits 0.
- Two runs at the same clock produce identical bytes; the output contains no
  ANSI escapes and no trailing whitespace.
- The command writes nothing: no file change, no commit.
- `parseWeeks` lives in `internal/cli/weeks.go`, takes the command name, and
  `hwd`'s error message is unchanged.
- No new module in `go.mod`; no shell-string git commands (this slice runs no
  git at all).
- `version` is `0.99.3`.
- `gofmt -l .` prints nothing; `go build ./...`, `go vet ./...`,
  `go test ./...`, `go test -race ./...`, and `TZ=Pacific/Niue go test ./...`
  all pass.
- `AGENTS.md` and `README.md` describe the command and its Monday-first week.
