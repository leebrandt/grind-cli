package cli

import (
	"fmt"
	"io"
	"strings"

	"github.com/leebrandt/grind/internal/clock"
	"github.com/leebrandt/grind/internal/grinderr"
	"github.com/leebrandt/grind/internal/projects"
	"github.com/leebrandt/grind/internal/timesheet"
	"github.com/leebrandt/grind/internal/workspace"
	"github.com/spf13/cobra"
)

// hoursWidth is the width of the hours field: "10.25h" is six runes, and that
// is the widest a real week can produce for one project in a day.
const hoursWidth = 6

// newTimesheetCmd builds `grind timesheet`: one week of billable work as seven
// day columns, Monday through Sunday.
//
// Read-only, like wwd and hwd — it never writes, commits or reads a worktree.
// It also never asks for the terminal width: the calendar is always seven
// columns, so a narrow terminal overflows rather than losing a day. The clock
// is captured here and read once; the instant is handed to timesheet.Build,
// and the package itself has no clock.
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
// because that returns a bare error, which main maps to exit 99; the spec
// requires a user error and exit 1.
func timesheetArgs(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return grinderr.NewUser("timesheet takes at most one project")
	}
	return nil
}

func renderTimesheet(out io.Writer, sheet *timesheet.Sheet) {
	fmt.Fprintln(out, "Week: "+sheet.Start.Format("2006-01-02 (Mon)")+
		" through "+sheet.End.AddDate(0, 0, -1).Format("2006-01-02 (Mon)"))
	fmt.Fprintln(out)

	if !hasEntries(sheet) {
		fmt.Fprintln(out, emptyTimesheetLine(sheet.Past))
		return
	}

	w := sheet.NameWidth + 1 + hoursWidth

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
		return padLeft(projects.FormatHours(day.Total)+"h", w)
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
// the totals read as a footer rather than as one more entry.
func ruleLine(w int) string {
	dashes := strings.Repeat("-", w)
	parts := make([]string, 7)
	for i := range parts {
		parts[i] = dashes
	}
	return strings.Join(parts, "  ")
}

// entryCell is one project's line inside a day column: the name left-aligned
// in the shared width, then the hours right-aligned in hoursWidth.
func entryCell(e timesheet.Entry, nameWidth int) string {
	return padRight(truncate(e.Project, nameWidth), nameWidth) +
		" " + padLeft(projects.FormatHours(e.Seconds)+"h", hoursWidth)
}

// hasEntries reports whether any day has work. A week with none prints one
// line instead of an empty seven-column grid.
func hasEntries(sheet *timesheet.Sheet) bool {
	for _, day := range sheet.Days {
		if len(day.Entries) > 0 {
			return true
		}
	}
	return false
}

// emptyTimesheetLine words the empty state for the week being reported,
// matching hwd's "this week"/"that week" switch.
func emptyTimesheetLine(past bool) string {
	if past {
		return "No work recorded that week."
	}
	return "No work recorded this week."
}

// weekTotalLine is the closing line: "Week total: 10.75h" unfiltered,
// "Week total (leenix): 5.50h" when one project was asked for.
func weekTotalLine(sheet *timesheet.Sheet) string {
	if sheet.Filter != "" {
		return fmt.Sprintf("Week total (%s): %sh", sheet.Filter, projects.FormatHours(sheet.Total))
	}
	return fmt.Sprintf("Week total: %sh", projects.FormatHours(sheet.Total))
}
