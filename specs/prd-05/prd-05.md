---
title: Weekly Timesheet
version: 0.1
date_created: 2026-12-09
last_updated: 2026-12-09
owner: Lee Brandt
status: Final
---

# Weekly Timesheet — Product Requirements Document

## 1. Overview

`grind timesheet` prints one week of recorded work as a calendar: seven day
columns, Monday through Sunday, each column listing the projects worked that
day and the hours spent on each. It is a read-only view of the sessions already
stored in `.projects.json` — the same data `grind hwd` totals by project, laid
out by day instead.

## 2. Problem Statement

`grind hwd` answers "how many hours per project this week". It cannot answer
"what did I do on Tuesday", because it has no day axis. `grind invoice` groups
by day, but only for a single project, only for uninvoiced work, and only into
a file. There is no way to look at a week and see it as a week.

Without this, answering "what did I work on last Tuesday" means reading
`.projects.json` by hand, and there is no way to show a client a day-by-day
record of the work.

## 3. Goals

- Show every day of a week as a column, Monday through Sunday, in local time.
- Show, per day, each project worked and the billable hours spent on it.
- Count the same rounded billing figure an invoice charges, so a sheet total
  reconciles with an invoice for the same sessions.
- Reuse the existing `-w` week-selection flag so one mental model covers both
  `hwd` and `timesheet`.
- Produce output that reads the same when piped to a file as when shown on a
  terminal.

## 4. Non-Goals

- Not a replacement for `hwd`: no money, no worked-vs-billable split (the sheet
  shows billable hours only), no invoiced/unbilled totals, no finished-project
  block.
- Does not write, commit, or modify anything. Strictly read-only.
- Does not mark or unmark sessions invoiced.
- Does not list individual sittings. Multiple sessions on the same project and
  day are summed into one entry.
- Does not export to a file, PDF, CSV, or markdown. Screen output only.
- Does not page through `$PAGER`. One week fits on one screen.
- Does not edit or backfill time. `grind save -t` remains the only way to
  create or correct sessions.
- Does not change the `hwd` or `invoice` day/week boundary rules.

## 5. Users

| User | Need | Context |
|------|------|---------|
| Contract developer (primary) | See a week as a week: what day, what project, how long | Runs it at the end of a day or week; uses `hwd` for money |
| Client-facing contractor | Produce a day-by-day record for a single project | `grind timesheet <project>` scoped to one client |

Both already know: they start work with `grind work <project>` and end it with
`grind save <project>`, that `-w N` means "N weeks back", and that project
names are the thing you act on.

## 6. Functional Requirements

### Invocation

- **REQ-001**: The command shall be `grind timesheet`, available as a visible
  (non-hidden) command in `grind --help`.
- **REQ-002**: `grind timesheet` shall report every project with work in the
  selected week.
- **REQ-003**: `grind timesheet <project>` shall report only that project's
  work for the selected week.
- **REQ-004**: `grind timesheet` shall accept `-w N` / `--weeks N` with the
  same semantics as `grind hwd`: `0` (default) is the current week, `N >= 1`
  is the complete week N weeks back, and a negative value is read as its
  magnitude.
- **REQ-005**: `grind timesheet` shall reject a non-integer `-w` value with a
  user error that names the command and shows a valid example. Exit code 1.
- **REQ-006**: `grind timesheet` shall accept at most one positional argument.
  A second argument is a user error. Exit code 1.
- **REQ-007**: An unknown project name shall produce the existing shared user
  error `Project '<name>' does not exist.` Exit code 1.

### Week window

- **REQ-008**: A week shall be `[Monday 00:00 local, next Monday 00:00 local)`,
  Monday-first, in the machine's local timezone. The end is exclusive.
- **REQ-009**: For `-w 0` the window is the current Monday-to-Sunday week,
  including days after today. Days after today render as empty.
- **REQ-010**: For `-w N` (N >= 1) the window is the complete week N weeks
  back. Day arithmetic shall use calendar days, not 24-hour multiples, so a
  week spanning a daylight-saving change still starts and ends at local
  midnight.

> Note: `hwd`'s window is Sunday-first. `timesheet` deliberately starts on
> Monday because it renders a calendar. Consequence, accepted: `hwd -w N` and
> `timesheet -w N` do not cover the same seven days, so their week totals do
> not reconcile. This is a documented difference, not a bug.

### Which sessions count

- **REQ-011**: A session counts for the week when its `Start` falls in the
  window. A session is assigned to exactly one week.
- **REQ-012**: A session is assigned to the local calendar day of its `Start`.
  A session running across midnight belongs entirely to its start day; it is
  not split.
- **REQ-013**: Ended sessions contribute `Session.Rounded` seconds — the
  frozen billable figure an invoice charges, never `Session.Duration`. This is
  what makes a sheet total reconcile with an invoice for the same sessions.
- **REQ-014**: Invoiced and uninvoiced ended sessions contribute identically.
  No invoiced marker shall appear.
- **REQ-015**: Multiple sessions for the same project on the same local day
  shall be summed into one entry.
- **REQ-016**: A running session (`End == nil`) is excluded entirely. It has no
  `Rounded` value until `grind save` ends it, so it is not billable and does not
  appear — the sheet never shows a figure no invoice could later reproduce.
- **REQ-017**: Because only ended sessions appear, no entry carries a
  running/in-progress marker.
- **REQ-018**: A project with at least one in-window, ended session shall appear
  even if its summed rounded time is zero seconds.

### Layout

- **REQ-019**: The output shall be seven columns, one per day, ordered Monday
  through Sunday, separated by two spaces.
- **REQ-020**: Each column shall begin with a header line containing the
  weekday abbreviation and the local date as `MM-DD` (for example `Mon 11-30`),
  followed by a rule line of dashes.
- **REQ-021**: Within a column, each entry is one line: the project name
  padded to the column's name width, then the hours formatted as `%.2f` with a
  trailing `h`, right-aligned in a six-character field.
- **REQ-022**: The name width shall be the longest project name across all
  entries in the week, capped at 12 runes. A name longer than the cap shall be
  truncated to 11 runes plus `…`. The cap is the same in every column so the
  columns align.
- **REQ-023**: Entries within a day shall be ordered by hours descending, then
  project name ascending.
- **REQ-024**: A day with no entries shall render a single `—` line in that
  column.
- **REQ-025**: After the entries, each column shall be closed by a rule line
  and a day-total line: the day's summed hours, right-aligned in the same
  six-character field as the entries, with no name.
- **REQ-026**: The rule lines and day-total lines shall align horizontally
  across all seven columns, so the calendar reads as a table.
- **REQ-027**: The output shall end with a week-total line. Unfiltered:
  `Week total: <h>h`. Filtered: `Week total (<project>): <h>h`.
- **REQ-028**: The first line shall be `Week: <YYYY-MM-DD (Mon)> through
  <YYYY-MM-DD (Sun)>` using the window's actual first and last local dates.
- **REQ-029**: A week with no work shall print the header and then
  `No work recorded this week.` (current week) or
  `No work recorded that week.` (past week), and nothing else.

### Read-only

- **REQ-030**: The command shall not write, commit, or mutate any file or git
  state.
- **REQ-031**: The command shall not read or modify worktrees; `.projects.json`
  is the only input.

## 7. Non-Functional Requirements

- **NFR-001**: The output for a given `.projects.json` and a given instant
  shall be byte-identical across runs. No map iteration order may reach the
  output.
- **NFR-002**: The output shall be byte-identical whether stdout is a terminal
  or a pipe. No ANSI escapes in output written to a non-terminal.
- **NFR-003**: The command shall complete in under 100 ms on a workspace with
  10,000 sessions.
- **NFR-004**: The command works with the terminal at any width: the seven
  columns are never truncated to fit and never reflowed into another layout.
- **NFR-005**: All dates and day boundaries are computed in local time.
  Running the same command under two timezones may differ; each run is
  internally consistent.
- **NFR-006**: No output line shall end with trailing whitespace.
- **NFR-007**: The command is deterministic under a pinned clock; `now` is
  read once per invocation and passed to the computation, never read per day.

## 8. Data Contracts & Interface Shapes

### CLI surface

```
grind timesheet [project] [-w N]
```

| Input | Type | Required | Meaning |
|-------|------|----------|---------|
| `project` | positional arg | no | Filter to one project |
| `-w, --weeks` | string flag | no (default `"0"`) | Weeks back; `0` = current week |

### Computed model

The renderer consumes a value shaped like this. All seconds are raw int64; no
display string is ever summed.

```go
// Week is the Monday-first window the sheet covers.
type Week struct {
    Start time.Time // Monday 00:00 local, inclusive
    End   time.Time // next Monday 00:00 local, exclusive
    Past  bool      // true when -w >= 1
}

// Entry is one project's billable total for one local day.
type Entry struct {
    Project string
    Seconds int64 // Σ Session.Rounded; no running session contributes
}

// Day is one column.
type Day struct {
    Date    time.Time // local midnight
    Entries []Entry   // ordered: seconds desc, project asc
    Total   int64     // sum of Entries[].Seconds
}

// Sheet is everything one invocation renders.
type Sheet struct {
    Week     Week
    Days     [7]Day   // index 0 = Monday
    Total    int64    // sum of Days[].Total
    Filter   string   // "" when unfiltered
    NameWidth int     // longest project name, capped at 12
}
```

### Canonical rendering

```
Week: 2026-11-30 (Mon) through 2026-12-06 (Sun)

Mon 11-30     Tue 12-01     Wed 12-02     Thu 12-03     Fri 12-04     Sat 12-05     Sun 12-06
-----------   -----------   -----------   -----------   -----------   -----------   -----------
leenix  3.50h leenix  2.00h leenix  4.25h grind   6.00h leenix  1.00h —             —
blog    1.00h —             invoice 0.75h blog    2.00h leenix  2.25h
-----------   -----------   -----------   -----------   -----------   -----------   -----------
        4.50h          2.00h          5.00h          8.00h          5.25h          0.00h          0.00h

Week total: 24.75h
```

(The column spacing above is illustrative. REQ-021 and REQ-026 govern the
actual alignment; the name field width is shared across all columns.)

### Error cases

| Condition | Exit | Message |
|-----------|------|---------|
| `-w abc` | 1 | `Invalid value for -w/--weeks: "abc". Pass a whole number of weeks to look back — for example: grind timesheet -w 1` |
| Two positional args | 1 | `timesheet takes at most one project` |
| Unknown project | 1 | `Project '<name>' does not exist.` |
| Not in a workspace | 1 | existing `workspace.Require` error |

## 9. Acceptance Criteria

- **AC-001**: Given sessions on `leenix` totalling 2h on Tuesday of the current
  week, When `grind timesheet` runs, Then Tuesday's column contains
  `leenix` at `2.00h`, and Tuesday's day total is `2.00h`.
- **AC-002**: Given no sessions in the selected week, When the command runs,
  Then it prints the header and `No work recorded this week.` and exits 0.
- **AC-003**: Given `-w 1`, When the command runs on a Wednesday, Then the
  header names Monday through Sunday of the previous week and every day is
  complete (no partially-elided week).
- **AC-004**: Given two sessions on `blog` on the same day, 1h and 0.5h, When
  the command runs, Then `blog` appears once that day at `1.50h`.
- **AC-005**: Given a running session on `grind` in the current week, When the
  command runs, Then `grind` does not appear for that session and the day and
  week totals exclude it — a running session has no `Rounded` until it is saved.
- **AC-006**: Given a session started Sunday 23:00 and ended Monday 02:00,
  When the sheet for the Monday-first week containing Sunday runs, Then the
  full 3h appears on Sunday and no time appears on Monday.
- **AC-007**: Given the same sessions and clock, When the command runs twice,
  Then the two outputs are byte-identical.
- **AC-008**: Given stdout is a pipe, When the command runs, Then the output
  contains no ANSI escape sequences and equals the terminal-run text.
- **AC-009**: Given an invoiced session and an uninvoiced session of the same
  length on the same project and day, When the command runs, Then both are
  summed with no marker distinguishing them.
- **AC-010**: Given `grind timesheet nosuch`, When the command runs, Then it
  exits 1 with `Project 'nosuch' does not exist.`
- **AC-011**: Given `grind timesheet bob alice`, When the command runs, Then it
  exits 1 with `timesheet takes at most one project`.
- **AC-012**: Given a project named longer than 12 characters, When the sheet
  renders, Then the name is truncated to 11 characters plus `…` and every
  column keeps the same name width.
- **AC-013**: Given a session with `Duration` 3600 and `Rounded` 5400, When the
  sheet renders, Then the entry shows `1.50h` — the rounded figure, not the raw
  duration.
- **AC-014**: Given a day with sessions, When the sheet renders, Then no line
  ends with a trailing space.
- **AC-015**: Given `grind timesheet leenix`, When the command runs, Then only
  `leenix` entries appear and the last line reads
  `Week total (leenix): <h>h`.

## 10. Open Questions

None.

## 11. Out of Scope / Future Considerations

- Future: a `--days` or date-range flag for arbitrary ranges.
- Future: an export form (markdown, CSV) suitable for a client portal.
- Future: month or multi-week views.
- Future: showing clock times per sitting (`09:15–11:40`).
- Future: aligning the week start between `hwd` and `timesheet`, if the
  one-day mismatch proves confusing in practice.
