package cli

import (
	"fmt"

	"github.com/leebrandt/grind/internal/grinderr"
	"github.com/leebrandt/grind/internal/projects"
	"github.com/leebrandt/grind/internal/workspace"
	"github.com/spf13/cobra"
)

// newSaveCmd builds `grind save [project] [-m|--message <message>] [-t|--time <duration>]`.
//
// With no arguments it commits the main worktree — the missing commit verb
// for .main, where `edit idea` and `edit journal` leave files dirty by
// design. With a project name it keeps the slice-3 meaning: end the
// project's active session (or backfill one) and commit both worktrees.
// Saving is local-only — pushing is `grind push`'s job.
func newSaveCmd(svc *projects.Service) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "save [project]",
		Short: "Commit workspace changes, or end a work session and save",
		Long: `Commit the main worktree's changes, or end a project's work session and
save its work product.

-m/--message sets the commit message. With no -m, or a blank one, the
message is the committed worktree's "git status --short" output, so the
log says what changed instead of only that a save happened.

Saving is local: grind save never pushes. Run grind push to sync.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ws, err := workspace.Require(".")
			if err != nil {
				return err
			}

			// Read -m once: both save forms share the same value, and pflag
			// has already applied last-wins for a repeated flag.
			message, _ := cmd.Flags().GetString("message")

			if len(args) == 0 {
				return saveMain(cmd, svc, ws, message)
			}

			name := args[0]

			// Look up the project before parsing -t so a missing project is
			// reported even when the duration is also invalid.
			entry, err := svc.Require(ws, name)
			if err != nil {
				return err
			}

			// The raw -t value is kept for the backfill message; the parsed
			// hours drive the session math.
			rawTime, _ := cmd.Flags().GetString("time")
			backfill := 0.0
			if rawTime != "" {
				backfill, err = projects.ParseDuration(rawTime)
				if err != nil {
					return err
				}
			}

			// The stopped/backfilled message depends on whether a session
			// was active before EndSession ran, so check before mutating.
			hadActive := false
			for i := range entry.Sessions {
				if entry.Sessions[i].End == nil {
					hadActive = true
					break
				}
			}

			session, err := svc.EndSession(ws, name, backfill)
			if err != nil {
				return err
			}

			out := cmd.OutOrStdout()
			switch {
			case session == nil:
				fmt.Fprintf(out, "No active session on '%s'.\n", name)
			case !hadActive && backfill > 0:
				// The raw -t input goes into the message, e.g. "8h".
				fmt.Fprintf(out, "Backfilled %s on '%s'\n", rawTime, name)
				fmt.Fprintf(out, "Duration: %s hours (%s hours rounded)\n",
					projects.FormatHours(session.Duration), projects.FormatHours(session.Rounded))
			default:
				fmt.Fprintf(out, "Stopped work session on '%s'\n", name)
				fmt.Fprintf(out, "Duration: %s hours (%s hours rounded)\n",
					projects.FormatHours(session.Duration), projects.FormatHours(session.Rounded))
			}

			// Echo exactly what was committed, so the user never has to run
			// git log to find out what message the save used.
			committed, used, err := svc.Save(ws, name, message)
			if err != nil {
				return err
			}
			if committed {
				fmt.Fprintf(out, "Commit message:\n%s\n", used)
			} else {
				fmt.Fprintf(out, "Nothing to commit on '%s'.\n", name)
			}
			return nil
		},
	}
	cmd.Flags().StringP("message", "m", "", "commit message (defaults to the worktree's git status)")
	cmd.Flags().StringP("time", "t", "", "backfill duration (e.g. 5, 5h, 1h30m, 90m)")
	// A missing or malformed flag value is the user's mistake: exit 1, not
	// cobra's untyped default of 99. Deliberately scoped to save so other
	// commands keep their existing flag-error behavior.
	cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return grinderr.NewUser(err.Error())
	})
	return cmd
}

// saveMain commits every unsaved change in .main. This is the explicit
// save-everything verb, so CommitAll's `git add -A` is the documented
// exception to the "stage only specific files" rule — the user asked to
// commit everything.
func saveMain(cmd *cobra.Command, svc *projects.Service, ws *workspace.Workspace, message string) error {
	committed, used, err := svc.SaveWorkspace(ws, message)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if !committed {
		// A no-op is not an error: the workspace is already clean.
		fmt.Fprintln(out, "Nothing to save.")
		return nil
	}
	fmt.Fprintln(out, "Saved workspace changes.")
	fmt.Fprintf(out, "Commit message:\n%s\n", used)
	return nil
}
