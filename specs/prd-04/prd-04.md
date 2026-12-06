---
title: "`grind save -m` — custom commit messages on save"
version: 0.1
date_created: 2026-12-05
last_updated: 2026-12-05
owner: Lee Brandt
status: Final
---

# `grind save -m` — custom commit messages on save — Product Requirements Document

## 1. Overview

`grind save` is grind's commit verb. Today it chooses the commit message for
the user: `Save on <name>`, `Work session on <name> (<rounded>h)`, or
`Save workspace`. This feature adds `-m <message>` / `--message <message>` to
both forms of `grind save`, so the user can name the commit the way they would
with `git commit -m`.

It also changes the default. When no message is supplied — or the supplied
message is blank — grind uses the output of `git status --short` for the
worktree being committed as the commit message. The old hardcoded messages are
removed from the user-facing commits. The internal `.projects.json` state
commit keeps its mechanical `Save session on <name>` message, because that
commit stages only one file and a status-derived message would list unrelated
dirty files.

Saving remains local-only. This feature never pushes and never touches the
remote.

## 2. Problem Statement

The user works on a project and runs `grind save <project>` when they pause.
The work is committed, but the commit message says only that a save happened.
It does not say what changed. `git log` on a project branch becomes a wall of
`Save on leenix` and `Work session on leenix (2.50h)`, which is useless when
the user wants to find the commit where a specific change landed.

Today the only ways to get a meaningful message are:

- Run `git commit -m "..."` by hand inside the project worktree instead of
  using `grind save`. That bypasses grind's session-ending and state-commit
  behavior.
- Run `grind save` and then `git commit --amend -m "..."` in the worktree.
  That is two commands and easy to forget.

There is no way to pass a message through `grind save`, and the default
message carries no information about the changes. The status output already
knows what changed at the moment of the save; using it as the default makes
the commit log informative without any extra input.

## 3. Goals

- `grind save <project> -m "message"` commits the project worktree with
  exactly `message`.
- `grind save -m "message"` commits `.main` with exactly `message`.
- With no `-m`, or with a blank `-m`, the user-facing commit message is the
  `git status --short` output for the worktree being committed, captured
  immediately before staging.
- The `.projects.json` state commit created when a session ends continues to
  use `Save session on <name>` and is never given the `-m` message or the
  status output.
- A clean worktree produces no commit and is a success, not an error. The
  command says so explicitly.
- When a commit happens, the command prints the message it used so the user
  can see what landed in the log.
- Existing session behavior (`-t`, backfill, "no active session", duration
  output) is unchanged.
- `grind save` remains local-only: no push, no fetch, no network.
- No new third-party dependency is introduced, and no git command is built
  from a shell string.

## 4. Non-Goals

- This is not an interactive commit editor. `grind save` with no `-m` does
  not open `$EDITOR`.
- This does not add `--amend`, `--allow-empty`, `--no-verify`, `--author`,
  `--signoff`, or any other `git commit` flag.
- This does not change the `.projects.json` state commit message.
- This does not change session math, rounding, billing, or `-t` parsing.
- This does not change `grind work`, `grind push`, `grind pull`,
  `grind publish`, `grind invoice`, or any other command.
- This does not add paragraph concatenation for repeated `-m` flags. The last
  value wins.
- This does not add a project-name or branch-name prefix to status-derived
  messages. The message is the status lines only.

## 5. Users

| User | Need | Context |
|------|------|---------|
| Lee (the sole grind user) | Name a save commit meaningfully without leaving grind or amending afterward | Works in a grind workspace, is fluent with `git commit -m`, and reads `git log` on project branches |
| Lee | Get a useful default commit message without typing one every time | Runs `grind save <project>` frequently; wants the log to show what changed, not just that a save occurred |

## 6. Functional Requirements

### Flag

- **REQ-001**: `grind save` shall accept `-m <message>` and
  `--message <message>`.
- **REQ-002**: `grind save <project>` shall accept `-m <message>` and
  `--message <message>` together with the existing `-t` / `--time` flag.
- **REQ-003**: If `-m` is supplied more than once, the last value supplied
  shall be used.
- **REQ-004**: `-m` shall require a value. A missing value is a normal Cobra
  usage error and exits 1.
- **REQ-005**: `grind save --help` shall list `-m, --message`.

### Which commit gets the message

- **REQ-006**: For `grind save <project>`, `-m` shall apply to the project
  worktree commit only. It shall not apply to the `.projects.json` state
  commit.
- **REQ-007**: For `grind save` with no project, `-m` shall apply to the
  `.main` commit, which is the only commit that form creates.
- **REQ-008**: The `.projects.json` state commit created when a session ends
  shall continue to use `Save session on <name>` in all cases, regardless of
  `-m`.

### Message resolution

- **REQ-009**: If `-m` is supplied with a non-blank value, that value shall be
  used verbatim as the user-facing commit message. Internal whitespace and
  newlines shall be preserved.
- **REQ-010**: If `-m` is absent, or its value is blank or whitespace-only,
  the user-facing commit message shall be the output of
  `git status --short --no-color` run in the worktree being committed,
  captured immediately before staging.
- **REQ-011**: The status-derived message shall contain only the status lines.
  It shall not be prefixed or suffixed with a project name, branch name,
  session duration, `Save on`, `Save workspace`, or any other text.
- **REQ-012**: The status-derived message shall have its trailing newline(s)
  removed. Leading whitespace on each line shall be preserved so the
  two-column status codes remain intact (for example, ` M file`, not
  `M file`).
- **REQ-013**: The status snapshot shall be taken before `git add -A`, so the
  message reflects the working-tree changes the user sees when running
  `git status`, not the staged form.
- **REQ-014**: `-m` and status fallback shall be resolved independently for
  the target worktree. For `grind save <project>` the target is the project
  worktree. For `grind save` the target is `.main`.

### No-op behavior

- **REQ-015**: If the target worktree has no changes, no commit shall be
  created. The command shall exit 0.
- **REQ-016**: On a no-op project save, `grind save <project>` shall print
  `Nothing to commit on '<name>'.` after any session output.
- **REQ-017**: On a no-op workspace save, `grind save` shall print
  `Nothing to save.` as it does today.
- **REQ-018**: A blank `-m` shall not be an error. It shall behave exactly as
  an absent `-m`.
- **REQ-019**: `grind save` does not guarantee a commit on every invocation.
  An active session may still be ended and committed to `.projects.json` even
  when the project worktree is clean; in that case only the state commit
  happens and the command exits 0.

### Output

- **REQ-020**: When a user-facing commit happens, the command shall print the
  message used, after the existing success/session output, in this exact
  shape:

  ```
  Commit message:
  <message>
  ```

  A multi-line message shall continue on the following lines with no
  additional indentation.
- **REQ-021**: When no user-facing commit happens, the command shall not print
  the `Commit message:` block; it shall print the no-op line from REQ-016 or
  REQ-017 instead.
- **REQ-022**: Existing session output shall remain unchanged:
  `Stopped work session on '<name>'`, `Backfilled <t> on '<name>'`,
  `No active session on '<name>'`, and the `Duration:` line.
- **REQ-023**: The message printed by REQ-020 shall be the message actually
  written to the commit, including the status-derived case.

### Preserved behavior

- **REQ-024**: `grind save <project>` shall still end an active session, or
  create a backfilled session when `-t` is given, exactly as today.
- **REQ-025**: `grind save` shall never push, fetch, or otherwise touch the
  remote.
- **REQ-026**: The command shall still fail with a user error (exit 1) for an
  unknown project, an invalid `-t` value, or a missing workspace.
- **REQ-027**: The existing refusal to commit when unmerged paths exist shall
  remain. A failed worktree commit does not roll back a state commit that
  already happened; this matches current behavior.

### Behavior change

- **REQ-028**: The hardcoded user-facing messages `Save on <name>`,
  `Work session on <name> (<rounded>h)`, and `Save workspace` shall no longer
  be produced. They are replaced by `-m` or the status-derived message.
- **REQ-029**: Documentation that describes the old automatic messages
  (`AGENTS.md` and the save command's help text) shall be updated to describe
  `-m` and the status fallback.

## 7. Non-Functional Requirements

- **NFR-001**: No new third-party dependency.
- **NFR-002**: No shell-string git commands. Every git invocation runs via
  `os/exec` with an argv array.
- **NFR-003**: `gofmt -l .` shall print nothing.
- **NFR-004**: `go build ./...`, `go test ./...`, and `go vet ./...` shall
  pass.
- **NFR-005**: `go test -race ./...` and `TZ=Pacific/Niue go test ./...` shall
  pass, because the save path touches time, git, and worktrees.
- **NFR-006**: The status fallback shall add at most one extra git process per
  committed worktree. It shall not add a network call.
- **NFR-007**: A multi-line or long status message shall not be truncated or
  reflowed by grind.
- **NFR-008**: The existing atomic-write and typed-error conventions shall be
  preserved. User errors exit 1, system errors exit 2, unexpected errors exit
  99.

## 8. Data Contracts & Interface Shapes

### Command shapes

```text
grind save [-m|--message <message>]
grind save <project> [-m|--message <message>] [-t|--time <duration>]
```

### Commit message resolution

| Invocation | Commit | `-m` non-blank | `-m` blank or absent |
|---|---|---|---|
| `grind save` | `.main` (all changes) | `-m` value verbatim | `git status --short --no-color` in `.main` |
| `grind save <project>` | project worktree (all changes) | `-m` value verbatim | `git status --short --no-color` in the project worktree |
| `grind save <project>` when a session ends | `.projects.json` state | `Save session on <name>` | `Save session on <name>` |

### Status capture contract

```text
command:     git status --short --no-color
directory:   the worktree being committed
timing:      immediately before `git add -A`
transform:   remove trailing newline(s); preserve leading whitespace
empty:       means "nothing to commit" — no commit, exit 0
```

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

### Exit codes

| Code | Condition |
|---|---|
| 0 | Success, including a clean worktree with nothing to commit |
| 1 | User error: unknown project, invalid `-t`, missing workspace, missing flag value |
| 2 | System error: git failure, write failure, unmerged paths |
| 99 | Unexpected error |

## 9. Acceptance Criteria

- **AC-001**: Given a project with a dirty worktree, When
  `grind save my-blog -m "Add chapter 3"`, Then the project worktree commit
  message is exactly `Add chapter 3` and the output contains
  `Commit message:` followed by `Add chapter 3`.
- **AC-002**: Given a project with a dirty worktree, When
  `grind save my-blog` with no `-m`, Then the project worktree commit message
  equals the `git status --short --no-color` output captured before staging,
  and the output echoes that message.
- **AC-003**: Given a project with a dirty worktree, When
  `grind save my-blog -m "   "`, Then the behavior is identical to AC-002.
- **AC-004**: Given a project with a dirty worktree, When
  `grind save my-blog -m "first" -m "second"`, Then the commit message is
  `second`.
- **AC-005**: Given a dirty `.main` worktree, When
  `grind save -m "Journal edits"`, Then the `.main` commit message is exactly
  `Journal edits` and the output echoes it.
- **AC-006**: Given a dirty `.main` worktree, When `grind save` with no `-m`,
  Then the `.main` commit message equals the `git status --short --no-color`
  output captured before staging, and the output echoes it.
- **AC-007**: Given a project with a clean worktree and no active session,
  When `grind save my-blog -m "x"`, Then no commit is created, the output
  contains `No active session on 'my-blog'.` and
  `Nothing to commit on 'my-blog'.`, and the command exits 0.
- **AC-008**: Given a project with a clean worktree and an active session,
  When `grind save my-blog -m "x"`, Then the session ends, `.projects.json` is
  committed with `Save session on my-blog`, no project worktree commit is
  created, the output contains the session block and
  `Nothing to commit on 'my-blog'.`, and the command exits 0.
- **AC-009**: Given a clean `.main` worktree, When `grind save`, Then the
  output contains `Nothing to save.`, no commit is created, and the command
  exits 0.
- **AC-010**: Given a project with no active session and a dirty worktree,
  When `grind save my-blog -m "x" -t 8h`, Then a backfilled session is
  created, `.projects.json` is committed with `Save session on my-blog`, the
  worktree commit message is `x`, and the output includes the backfill block
  and the message.
- **AC-011**: Given a project with an active session and a dirty worktree,
  When `grind save my-blog -m "x"`, Then two commits happen: `.projects.json`
  with `Save session on my-blog` and the project worktree with `x`, in that
  order.
- **AC-012**: Given a configured remote, When any `grind save` form runs, Then
  no push or fetch occurs.
- **AC-013**: Given `grind save --help`, When the help is rendered, Then it
  lists `-m, --message`.
- **AC-014**: Given a multi-line `-m` value, When the commit is made, Then the
  value is passed as one commit message with its internal newlines intact,
  subject only to git's standard message cleanup.
- **AC-015**: Given a status-derived message whose first line is ` M file.md`,
  When the message is committed and echoed, Then the leading space is
  preserved and the message has no trailing newline.
- **AC-016**: Given any existing save invocation, When it runs, Then the
  session output lines (`Stopped work session`, `Backfilled`, `No active
  session`, `Duration`) are unchanged from today.
- **AC-017**: Given the full repository, When `gofmt -l .`, `go build ./...`,
  `go test ./...`, `go vet ./...`, `go test -race ./...`, and
  `TZ=Pacific/Niue go test ./...` run, Then all pass.

## 10. Open Questions

None. All branches were resolved in the interview:

- `-m` applies to the user-facing commit only; the `.projects.json` state
  commit keeps its mechanical message.
- Blank and absent `-m` both fall back to `git status --short --no-color`.
- The status message is pure status lines, captured before staging, with
  leading whitespace preserved.
- The flag works on both the project and no-project forms.
- Repeated `-m` uses the last value.
- A clean worktree is a success, not an error, and the message used is echoed
  whenever a commit happens.

## 11. Out of Scope / Future Considerations

- Future: an interactive editor for the commit message (like `git commit`
  with no `-m`).
- Future: concatenating repeated `-m` values into paragraphs, like git.
- Future: `--amend`, `--allow-empty`, `--no-verify`, `--author`, `--signoff`.
- Future: prefixing status-derived messages with a project or branch context
  line.
- Future: a configurable default message template.
