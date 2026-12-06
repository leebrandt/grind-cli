# Spec 14: `grind save -m` — custom commit messages on save

**Slice 14 of the Go rewrite of the grind CLI.** This slice gives `grind save`
a `-m/--message` flag and changes the default commit message to the
`git status --short` output of the worktree being committed. After this slice
a project branch's `git log` shows what changed, not a wall of `Save on
leenix` / `Work session on leenix (2.50h)`.

The requirements live in `specs/prd-04/prd-04.md`. This spec is the *how*:
files, signatures, exact strings, ordering, and tests. Where the two disagree,
the PRD wins and this spec is wrong.

The change is small and vertical: one new git method, one message-resolution
helper, a reshaped `projects.Service.Save`, and CLI wiring. It touches no
session math, no billing, no push/pull, and no project branch contents.

The user is learning Go with this project. Code must be idiomatic, readable,
and commented with *why* (not *what*). No clever one-liners.

## Design decisions

1. **One `git status` call does double duty.** Today `Save` calls
   `HasChanges` (one process) to decide whether to commit, then `CommitAll`
   (two more: `add -A`, `commit`). This slice replaces the `HasChanges` call
   with a `StatusShort` call whose output *is* both the clean/dirty test and
   the default message. Net git processes per committed worktree are
   unchanged — the "at most one extra process" budget in NFR-006 is spent
   exactly once, and only because the status text is now also the message.
   `HasChanges` stays on the interface: `publish`, `pull`, `push` and
   `migrate` still use it.

2. **`StatusShort` must NOT trim leading whitespace.** The existing
   `output()` / `outputFull()` helpers return `strings.TrimSpace(stdout)`,
   which would turn ` M file.md` into `M file.md` and silently corrupt the
   two-column status codes (REQ-012, AC-015). `StatusShort` therefore runs its
   own capture and strips **only trailing newlines**, preserving every other
   byte. This is the single most important detail in the slice; a naive reuse
   of `output()` passes the happy path and fails AC-015.

3. **Message resolution lives in the domain layer, not the CLI.** Both forms
   of the command need the same rule ("`-m` if non-blank, else the status
   text"). It lives in one unexported helper in `internal/projects` so the two
   call sites cannot drift. The constitution says commands are thin wiring;
   this keeps the policy with the state.

4. **The workspace form gets its own service method.** `grind save` with no
   project currently commits `.main` inline in `internal/cli/save.go`. That
   would duplicate the resolution rule. Instead a new
   `projects.Service.SaveWorkspace` absorbs the commit, so `save.go` keeps
   only flags and printing.

5. **`Save` no longer takes the session.** After this slice the worktree
   message never depends on the session (the old `Work session on …` and
   `Save on …` strings are gone). Passing a `*config.Session` that is now
   ignored would be a lie in the signature. The session is still ended by
   `EndSession` and its duration is still printed by the CLI; `Save` simply
   doesn't need it.

6. **Blank means absent.** A `-m` value that is empty or whitespace-only is
   identical to no `-m` (REQ-018, AC-003). The check is
   `strings.TrimSpace(message) == ""`. A *non-blank* message is used
   verbatim — surrounding spaces, internal newlines and all (REQ-009).

7. **Repeated `-m` is the last value.** pflag's string flags already overwrite
   on each occurrence, so `-m first -m second` yields `second` with no extra
   code (REQ-003, AC-004). Do not add a custom `Value`.

8. **A missing `-m` value exits 1.** With the current `main()` error mapping,
   cobra's `flag needs an argument: 'm' in -m` is an untyped error and would
   exit 99. REQ-004 and the exit-code table require 1. A `SetFlagErrorFunc`
   on the `save` command alone wraps flag-parse errors as `grinderr.User`.
   It is deliberately scoped to `save` so it does **not** disturb `hwd`'s
   documented `-1` → exit-99 deviation or any other command's flag errors.

9. **The `.projects.json` state commit is untouched.** `EndSession` keeps
   committing `.projects.json` with `Save session on <name>` (REQ-008). That
   commit stages one file; a status-derived message would describe the whole
   dirty worktree and be wrong. `-m` never reaches it.

10. **Echo only what was committed.** When a user-facing commit happens, print
    the exact message written (`Commit message:` + the message). When the
    worktree is clean, print the no-op line and no `Commit message:` block
    (REQ-020/021).

## Files and signatures

### `internal/git/git.go` — interface change

Add one method to the `Git` interface, with a doc comment that explains the
trailing-newline-only rule:

```go
// StatusShort returns the output of `git status --short --no-color` in
// worktreePath with trailing newlines removed and every other byte kept.
// Save uses it as the default commit message, so leading whitespace on
// each line must survive: ` M file.md` is a two-column status code, not
// an indented line. Empty output means the worktree is clean.
StatusShort(worktreePath string) (string, error)
```

`HasChanges` stays.

### `internal/git/exec.go` — implementation

```go
// StatusShort runs `git status --short --no-color` in the worktree.
//
// It deliberately does NOT go through output(): that helper TrimSpaces its
// result, which would eat the leading space of a " M file" status line and
// turn it into "M file". A status code is a fixed-width two-column field, so
// only trailing newlines are removed; all other whitespace is significant.
func (g *execGit) StatusShort(worktreePath string) (string, error) {
	out, err := rawOutput(worktreePath, "status", "--short", "--no-color")
	if err != nil {
		return "", err
	}
	return strings.TrimRight(out, "\r\n"), nil
}
```

Add an unexported `rawOutput(dir string, args ...string) (string, error)` that
runs `exec.Command("git", withDir(dir, args)...)`, captures stdout and stderr,
returns the **untrimmed** stdout on success, and on failure wraps the trimmed
stderr in a system error exactly as `outputFull` does. (`outputFull` cannot be
reused because it trims stdout.) Keep `rawOutput` unexported and note in its
comment that it exists solely to preserve significant whitespace.

### `internal/projects/session.go` — save logic

Replace the current `Save` (lines ~213–238) with:

```go
// Save commits the project worktree if it has changes. message is the user's
// -m value, possibly blank; when blank the worktree's `git status --short`
// output becomes the commit message. It returns whether a commit happened and
// the message used, so the caller can echo exactly what landed in the log.
//
// Save is deliberately LOCAL: it commits the work but never pushes. Remote
// sync is `grind push`'s job, so saving stays fast and works offline.
func (s *Service) Save(ws *workspace.Workspace, name, message string) (committed bool, used string, err error)

// SaveWorkspace commits every change in .main — the explicit save-everything
// verb. It shares Save's message rule: -m when non-blank, otherwise the
// worktree's status text. CommitAll's `git add -A` is the documented
// exception here because the user asked to commit everything.
func (s *Service) SaveWorkspace(ws *workspace.Workspace, message string) (committed bool, used string, err error)

// resolveSaveMessage applies the commit-message rule shared by both forms:
// a non-blank user message wins verbatim; otherwise the status text is used.
func resolveSaveMessage(userMessage, status string) string {
	if strings.TrimSpace(userMessage) != "" {
		return userMessage
	}
	return status
}
```

Both `Save` and `SaveWorkspace` follow the same shape:

1. `status, err := s.Git.StatusShort(worktreePath)`.
2. If `err`, return it.
3. If `status == ""`, return `(false, "", nil)` — clean worktree, no commit.
4. `used = resolveSaveMessage(message, status)`.
5. `s.Git.CommitAll(worktreePath, used)`.
6. Return `(true, used, nil)`.

`Save` uses `ws.ProjectWorktreePath(name)`; `SaveWorkspace` uses
`ws.MainWorktree`. Remove the now-unused `format`-based message construction
and, if `fmt` was only imported for it, drop the import. `session *config.Session`
is no longer a parameter.

### `internal/cli/save.go` — flags and output

- `newSaveCmd` loses its `git.Git` parameter (the commit logic moved into the
  service): `func newSaveCmd(svc *projects.Service) *cobra.Command`. Update the
  call in `internal/cli/root.go` from `newSaveCmd(projectsSvc, g)` to
  `newSaveCmd(projectsSvc)`. Remove the now-unused `git` import if nothing else
  in the file needs it.

- Register the flag:
  ```go
  cmd.Flags().StringP("message", "m", "", "commit message (defaults to the worktree's git status)")
  ```

- Add the scoped flag-error mapping on the command:
  ```go
  cmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
      // A missing or malformed flag value is the user's mistake: exit 1,
      // not cobra's default 99. Scoped to save so other commands keep
      // their existing behavior.
      return grinderr.NewUser(err.Error())
  })
  ```

- Read the message once at the top of `RunE`:
  ```go
  message, _ := cmd.Flags().GetString("message")
  ```

- **Project form** (after the existing `EndSession`, session-output switch, and
  `-t` parsing, all unchanged):
  ```go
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
  ```

- **Workspace form**: replace `saveMain`'s body with a call to the service and
  keep the printing in the CLI:
  ```go
  committed, used, err := svc.SaveWorkspace(ws, message)
  if err != nil {
      return err
  }
  if committed {
      fmt.Fprintln(out, "Saved workspace changes.")
      fmt.Fprintf(out, "Commit message:\n%s\n", used)
  } else {
      fmt.Fprintln(out, "Nothing to save.")
  }
  return nil
  ```
  `saveMain` no longer needs `g git.Git`; pass `svc` and `message` instead.

- Update `Long`/help text (if present) to say: `-m` sets the commit message;
  with no `-m` (or a blank one) the message is the `git status --short` output
  of the worktree being committed. The `--help` output must list
  `-m, --message` (AC-013); pflag renders it automatically once the flag is
  registered.

### `internal/cli/root.go`

- `root.AddCommand(newSaveCmd(projectsSvc))` (drop `g`).
- Bump `const version` from `0.99.1` to `0.99.2`.

### `internal/cli/cli_test.go`

- Add `StatusShort` to `fakeGit`:
  ```go
  statusShort string   // output returned for any worktree
  ```
  ```go
  func (f *fakeGit) StatusShort(worktreePath string) (string, error) {
      return f.statusShort, nil
  }
  ```
  A single field is enough: each save invocation inspects exactly one worktree.
  Update the existing save tests that today set `fake.hasChanges = true` to set
  `fake.statusShort` to a realistic status line instead, and update their
  message assertions (see Tests).

### Docs touched (REQ-029)

- `AGENTS.md`: in the "Sessions (time tracking)" list, note that
  `grind save <project> -m "…"` and `grind save -m "…"` name the commit and
  that a missing/blank `-m` falls back to the worktree's `git status --short`
  output. Add `14 | Save with custom commit message | ✅ done` to the Slices
  table once the slice lands.
- `README.md`: the `#### save` section's option table gains
  `-m, --message <message>`, and the prose explains the status default.
- `internal/cli/save.go`: help text describes `-m` and the default.

Any other doc that names `Save on`, `Save workspace`, or `Work session on`
must be updated. Grep for those strings before finishing.

## Behavior

### Command shapes

```text
grind save [-m|--message <message>]
grind save <project> [-m|--message <message>] [-t|--time <duration>]
```

### Message resolution

| Invocation | Commit | `-m` non-blank | `-m` blank or absent |
|---|---|---|---|
| `grind save` | `.main` (all changes) | `-m` value verbatim | status text of `.main` |
| `grind save <project>` | project worktree (all changes) | `-m` value verbatim | status text of project worktree |
| `grind save <project>` when a session ends | `.projects.json` state | `Save session on <name>` | `Save session on <name>` |

### Status capture contract

```text
command:     git status --short --no-color
directory:   the worktree being committed
timing:      immediately before `git add -A` (the same call's output also
             decides whether the worktree is dirty)
transform:   remove trailing newline(s) only; preserve every other byte,
             including the leading space of a " M" code
empty:       means "nothing to commit" — no commit, exit 0
```

### Project form, step by step

1. Require a workspace (unchanged).
2. Read `-m` (last wins) and `-t`.
3. Look up the project; unknown project is a user error, exit 1 (unchanged).
4. `EndSession` — ends/backfills the active session and commits
   `.projects.json` with `Save session on <name>` (unchanged).
5. Print the session block (`Stopped work session…` / `Backfilled…` /
   `No active session…`, then `Duration:` when there is a session). Unchanged.
6. `Save(ws, name, message)`:
   - clean worktree → print `Nothing to commit on '<name>'.`, no commit.
   - dirty worktree → commit all changes with the resolved message, print
     `Commit message:` and the message.
7. Exit 0 in every non-error case, including a clean worktree.

### Workspace form, step by step

1. Require a workspace (unchanged).
2. Read `-m`.
3. `SaveWorkspace(ws, message)`:
   - clean `.main` → print `Nothing to save.`, no commit.
   - dirty `.main` → commit all changes with the resolved message, print
     `Saved workspace changes.` then `Commit message:` and the message.
4. Exit 0.

### Output shapes

Project save with a user-facing commit:

```text
Stopped work session on 'my-blog'
Duration: 1.50 hours (2.00 hours rounded)
Commit message:
 M chapter-3.md
?? notes.md
```

Project save with nothing to commit:

```text
No active session on 'my-blog'.
Nothing to commit on 'my-blog'.
```

Workspace save with a user-facing commit:

```text
Saved workspace changes.
Commit message:
 M journal/2026-12-05.md
```

Workspace save with nothing to save:

```text
Nothing to save.
```

Custom message on a project save:

```text
Stopped work session on 'my-blog'
Duration: 1.50 hours (2.00 hours rounded)
Commit message:
Add chapter 3
```

Multi-line `-m`: the message is printed on the following lines with no added
indentation, exactly as written.

### Exit codes

| Code | Condition |
|---|---|
| 0 | Success, including a clean worktree with nothing to commit |
| 1 | User error: unknown project, invalid `-t`, missing workspace, missing `-m` value |
| 2 | System error: git failure, write failure, unmerged paths |
| 99 | Unexpected error |

A failed worktree commit (e.g. unmerged paths → system error) does not roll
back the `.projects.json` state commit that `EndSession` already made; that
matches current behavior and is not changed here.

## Tests

### `internal/git/git_test.go`

- **`TestStatusShort`** — a real temp repository:
  - modified tracked file → output starts with ` M ` (leading space intact),
    e.g. ` M file.md`.
  - untracked file → `?? new.md`.
  - deleted tracked file → ` D gone.md`.
  - both a modification and an untracked file → two lines, no trailing newline.
  - clean worktree → `""`.
  - Assert the result has **no** trailing newline and that the ` M` line's
    leading space survived. This is the regression guard for the `TrimSpace`
    trap (AC-015). Optionally assert no `\x1b` escape appears (`--no-color`).

### `internal/projects/session_test.go`

Using the fake git, with `fake.statusShort` set:

- `Save` with a non-blank message commits that exact message; returns
  `committed == true`, `used == message`.
- `Save` with a blank/whitespace message commits the status text verbatim
  (including a leading ` M`); returns `used == status`.
- `Save` on a clean worktree (`statusShort == ""`) commits nothing and returns
  `committed == false`.
- `SaveWorkspace` mirrors all three cases on `ws.MainWorktree`.
- `resolveSaveMessage` table test: blank, whitespace-only, absent (empty
  string) all return the status; a non-blank single-line and a multi-line
  message are returned byte-for-byte unchanged.

### `internal/cli/cli_test.go`

- **AC-001** project `-m "Add chapter 3"`: `fake.commitAll` has one entry with
  message `Add chapter 3`; output contains `Commit message:` followed by
  `Add chapter 3`.
- **AC-002** project no `-m`, `fake.statusShort = " M chapter-3.md\n?? notes.md"`:
  the commit message equals that status text; output echoes it.
- **AC-003** project `-m "   "`: identical to AC-002.
- **AC-004** project `-m first -m second`: commit message is `second`.
- **AC-005** `grind save -m "Journal edits"` with a dirty `.main`: `.main`
  commit message is `Journal edits`; output echoes it.
- **AC-006** `grind save` no `-m`, dirty `.main`: message equals `fake.statusShort`.
- **AC-007** clean project, no active session, `-m x`: no `commitAll`, output
  contains `No active session on 'my-blog'.` and
  `Nothing to commit on 'my-blog'.`; no error.
- **AC-008** clean project, active session, `-m x`: session ends, the
  `Save session on my-blog` commit is recorded, no `commitAll`, output contains
  the session block and `Nothing to commit on 'my-blog'.`; no error.
- **AC-009** clean `.main`: output contains `Nothing to save.`; no `commitAll`.
- **AC-010** dirty project, no session, `-m x -t 8h`: backfill block printed,
  state commit `Save session on my-blog`, one `commitAll` with message `x`.
- **AC-011** dirty project, active session, `-m x`: state commit
  `Save session on my-blog` happens before the `commitAll` with `x` (assert on
  the recorded order across the fake's commit logs / call sequence).
- **AC-012** a configured `fake.remoteURL` with any save form: `fake.pushAll == 0`
  (keep the existing `TestSaveCommandNeverPushes`).
- **AC-013** `grind save --help` output contains `-m, --message`.
- **AC-014** `-m` with an embedded newline: the `commitAll` message contains the
  newline; output echoes it on two lines.
- **AC-015** `-m` absent with `fake.statusShort = " M file.md"`: the
  `commitAll` message begins with ` M` (leading space preserved) and has no
  trailing newline.
- **AC-016** existing session-output assertions stay green (`Stopped work
  session`, `Backfilled`, `No active session`, `Duration`).
- **Exit code 1** for a missing `-m` value: `execute(t, fake, "save", "my-blog", "-m")`
  returns an error whose `grinderr.ExitCode == 1`.

Update the existing tests that set `fake.hasChanges` for the save path
(`TestSaveCommandCommitsDirtyWorktree`, `TestSaveCommandNoArgsDirtyMain`) to
drive `fake.statusShort` and assert the status-derived message instead of
`Save on …` / `Save workspace`. `TestSaveCommandNoArgsCleanMain` and the
no-active-session tests keep working with `statusShort == ""`.

## Deviations from the PRD

None. The PRD is Final. Two implementation notes that are not deviations:

- The PRD describes a missing `-m` value as "a normal Cobra usage error and
  exits 1". Stock cobra exits 99 under this repo's mapping, so the scoped
  `SetFlagErrorFunc` is what makes the PRD's exit-1 requirement true. It is
  limited to `save` to avoid changing `hwd`'s documented flag-error behavior.
- "Captured immediately before staging" is satisfied by capturing once at the
  top of `Save`/`SaveWorkspace`; nothing runs between the capture and
  `CommitAll`'s `git add -A`, and the same output decides cleanliness, so no
  extra `HasChanges` process is added.

## Definition of done

- `grind save <project> -m "msg"` commits the project worktree with exactly
  `msg` and echoes `Commit message:` + `msg`.
- `grind save -m "msg"` commits `.main` with exactly `msg` and echoes it.
- With no `-m` (or a blank one), the committed message equals the
  `git status --short --no-color` output captured before staging, with leading
  whitespace preserved and no trailing newline; the command echoes it.
- `-m first -m second` uses `second`. `-m` with no value exits 1.
- A clean worktree commits nothing and exits 0, printing
  `Nothing to commit on '<name>'.` (project) or `Nothing to save.` (workspace).
- The `.projects.json` state commit keeps `Save session on <name>` in every
  case.
- Session output strings are unchanged.
- No push or fetch happens on any `grind save` form.
- `StatusShort` preserves the leading space of a ` M` status line and strips
  only trailing newlines.
- No shell-string git commands; no new module in `go.mod`.
- `grind save --help` lists `-m, --message`.
- `gofmt -l .` prints nothing; `go build ./...`, `go vet ./...`,
  `go test ./...`, `go test -race ./...`, and `TZ=Pacific/Niue go test ./...`
  all pass.
- `AGENTS.md`, `README.md`, and the save help text describe `-m` and the
  status default; `version` is `0.99.2`; slice 14 is marked done in the
  `AGENTS.md` table.
