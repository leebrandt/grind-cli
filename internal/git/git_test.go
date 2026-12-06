package git

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// setGitIdentity makes `git commit` work in tests without depending on the
// developer's global git config.
func setGitIdentity(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_NAME", "Grind Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "grind-test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Grind Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "grind-test@example.com")
}

func TestExecGitLifecycle(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatalf("InitBare() error = %v", err)
	}
	if _, err := os.Stat(bareRepo); err != nil {
		t.Fatalf("bare repo not created: %v", err)
	}

	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatalf("InitialCommit() error = %v", err)
	}

	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatalf("AddWorktree() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(main, ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}

	// Write a file and commit it through the interface.
	ideasDir := filepath.Join(main, "ideas")
	if err := os.MkdirAll(ideasDir, 0o755); err != nil {
		t.Fatal(err)
	}
	ideaFile := filepath.Join(ideasDir, "20260101000000.md")
	if err := os.WriteFile(ideaFile, []byte("# Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add idea: Test", "ideas/20260101000000.md"); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	// The main worktree must be clean after the commit.
	out, err := output(main, "status", "--porcelain")
	if err != nil {
		t.Fatalf("git status error = %v", err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("worktree not clean after commit, status:\n%s", out)
	}

	// The commit must be reachable on the main branch.
	log, err := output(main, "log", "--oneline", "-1")
	if err != nil {
		t.Fatalf("git log error = %v", err)
	}
	if !strings.Contains(log, "Add idea: Test") {
		t.Errorf("latest commit = %q, want message %q", strings.TrimSpace(log), "Add idea: Test")
	}
}

func TestRunErrorIncludesGitStderr(t *testing.T) {
	// Run git in a directory that is not a repository. The failure message
	// must include git's stderr so the user can still debug what went wrong.
	err := run(t.TempDir(), "status")
	if err == nil {
		t.Fatal("run() = nil error, want failure outside a repository")
	}
	if !strings.Contains(err.Error(), "not a git repository") {
		t.Errorf("error = %q, want it to include git's stderr", err)
	}
}

func TestCommitStagesDeletion(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(main, "ideas", "rejected-20260101000000.md")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("# Bad\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add idea: Bad", "ideas/rejected-20260101000000.md"); err != nil {
		t.Fatal(err)
	}

	// Delete the file, then Commit with the deleted path. `git add <path>`
	// stages the deletion, so the worktree ends up clean.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Prune 1 rejected idea(s)", "ideas/rejected-20260101000000.md"); err != nil {
		t.Fatalf("Commit() after delete error = %v", err)
	}

	out, err := output(main, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(out) != "" {
		t.Errorf("worktree not clean after deletion commit, status:\n%s", out)
	}
}

func TestCommitRefusesUnmergedPaths(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	// Create a file on main and commit it.
	file := filepath.Join(main, "conflict.txt")
	if err := os.WriteFile(file, []byte("main version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add conflict.txt", "conflict.txt"); err != nil {
		t.Fatal(err)
	}

	// Create a second worktree on a new branch and change the same file.
	other := filepath.Join(root, "other")
	if err := g.AddWorktree(bareRepo, other, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "conflict.txt"), []byte("feature version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(other, "Change conflict.txt", "conflict.txt"); err != nil {
		t.Fatal(err)
	}

	// Change the file on main too, then merge feature → conflict.
	if err := os.WriteFile(file, []byte("main version 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Change conflict.txt on main", "conflict.txt"); err != nil {
		t.Fatal(err)
	}
	if err := run(main, "merge", "feature"); err == nil {
		t.Fatal("merge unexpectedly succeeded, want conflict")
	}

	// Commit must now refuse because unmerged paths exist.
	if err := g.Commit(main, "Should not commit", "conflict.txt"); err == nil {
		t.Fatal("Commit() = nil error, want refusal due to unmerged paths")
	}
}

func TestIsPathClean(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	// A tracked file with no changes is clean.
	file := filepath.Join(main, "state.json")
	if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add state.json", "state.json"); err != nil {
		t.Fatal(err)
	}
	clean, err := g.IsPathClean(main, "state.json")
	if err != nil {
		t.Fatal(err)
	}
	if !clean {
		t.Error("IsPathClean = false, want true for unchanged file")
	}

	// A modified file is dirty for its own path...
	if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean, err = g.IsPathClean(main, "state.json")
	if err != nil {
		t.Fatal(err)
	}
	if clean {
		t.Error("IsPathClean = true, want false for modified file")
	}

	// ...but a second, untouched file stays clean while the first is dirty.
	other := filepath.Join(main, "other.txt")
	if err := os.WriteFile(other, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add other.txt", "other.txt"); err != nil {
		t.Fatal(err)
	}
	clean, err = g.IsPathClean(main, "other.txt")
	if err != nil {
		t.Fatal(err)
	}
	if !clean {
		t.Error("IsPathClean = false for untouched file while another is dirty")
	}

	// An untracked file is dirty for its own path.
	if err := os.WriteFile(filepath.Join(main, "untracked.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	clean, err = g.IsPathClean(main, "untracked.txt")
	if err != nil {
		t.Fatal(err)
	}
	if clean {
		t.Error("IsPathClean = true, want false for untracked file")
	}
}

func TestCreateBranch(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}

	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatalf("CreateBranch() error = %v", err)
	}

	// The branch must exist and point at a commit with an empty tree.
	tree, err := output(bareRepo, "rev-parse", "my-blog^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	emptyTree, err := output(bareRepo, "hash-object", "-t", "tree", "/dev/null")
	if err != nil {
		t.Fatal(err)
	}
	if tree != emptyTree {
		t.Errorf("branch tree = %q, want empty tree %q", tree, emptyTree)
	}

	// Creating the same branch again must fail.
	if err := g.CreateBranch(bareRepo, "my-blog"); err == nil {
		t.Error("CreateBranch() = nil error, want failure for existing branch")
	}
}

func TestAddWorktreeExistingBranch(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}

	// AddWorktree with an existing branch must not pass -b, which git would
	// refuse.
	wt := filepath.Join(root, "my-blog")
	if err := g.AddWorktree(bareRepo, wt, "my-blog"); err != nil {
		t.Fatalf("AddWorktree() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}
}

// newBareRepoWithMain is a helper that creates a bare repo with an initial
// commit on main and a .main worktree, so tests can exercise worktree-level
// operations.
func newBareRepoWithMain(t *testing.T) (bareRepo, main string) {
	t.Helper()
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo = filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main = filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}
	return bareRepo, main
}

func TestHasChanges(t *testing.T) {
	_, main := newBareRepoWithMain(t)
	g := New()

	// A fresh worktree has no changes.
	has, err := g.HasChanges(main)
	if err != nil {
		t.Fatalf("HasChanges() error = %v", err)
	}
	if has {
		t.Error("HasChanges() = true on a clean worktree")
	}

	// An untracked file counts as a change.
	file := filepath.Join(main, "notes.md")
	if err := os.WriteFile(file, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	has, err = g.HasChanges(main)
	if err != nil {
		t.Fatalf("HasChanges() error = %v", err)
	}
	if !has {
		t.Error("HasChanges() = false with an untracked file")
	}
}

func TestCommitAllStagesNewModifiedAndDeleted(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// A tracked file to modify and delete later.
	tracked := filepath.Join(main, "tracked.md")
	if err := os.WriteFile(tracked, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add tracked.md", "tracked.md"); err != nil {
		t.Fatal(err)
	}

	// One new file, one modified file, one deleted file.
	if err := os.WriteFile(filepath.Join(main, "new.md"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tracked, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tracked); err != nil {
		t.Fatal(err)
	}

	if err := g.CommitAll(main, "Save everything"); err != nil {
		t.Fatalf("CommitAll() error = %v", err)
	}

	// The worktree must be clean: add -A staged the new file, the
	// modification, and the deletion.
	has, err := g.HasChanges(main)
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Error("worktree not clean after CommitAll")
	}

	// The deletion must be committed, not just staged.
	_, err = output(bareRepo, "cat-file", "-e", "HEAD:tracked.md")
	if err == nil {
		t.Error("tracked.md still exists in HEAD after CommitAll")
	}
}

func TestCommitAllRefusesUnmergedPaths(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Create a conflict: two branches modify the same file, then merge with
	// conflicts left in the index.
	file := filepath.Join(main, "conflict.md")
	if err := os.WriteFile(file, []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add conflict.md", "conflict.md"); err != nil {
		t.Fatal(err)
	}

	// Branch "other" must share history with main for the merge to be
	// attempted, so create it at HEAD rather than from an empty tree.
	if err := run(bareRepo, "branch", "other"); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(main), "other")
	if err := g.AddWorktree(bareRepo, other, "other"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, "conflict.md"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.CommitAll(other, "other side"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("main\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "main side", "conflict.md"); err != nil {
		t.Fatal(err)
	}

	// Merge other into main without committing; the conflict stays in the
	// index as unmerged paths.
	if err := run(main, "merge", "other"); err == nil {
		t.Fatal("merge succeeded, want a conflict")
	}

	err := g.CommitAll(main, "should not commit")
	if err == nil {
		t.Fatal("CommitAll() = nil error, want refusal on unmerged paths")
	}
	if !strings.Contains(err.Error(), "unmerged") {
		t.Errorf("error = %q, want mention of unmerged paths", err)
	}
}

func TestRemoteURL(t *testing.T) {
	bareRepo, _ := newBareRepoWithMain(t)
	g := New()

	// No remote configured: empty URL, no error.
	url, err := g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatalf("RemoteURL() error = %v", err)
	}
	if url != "" {
		t.Errorf("RemoteURL() = %q, want empty without a remote", url)
	}

	// With a remote, the URL comes back verbatim.
	if err := run(bareRepo, "remote", "add", "origin", "git@example.com:grind.git"); err != nil {
		t.Fatal(err)
	}
	url, err = g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatalf("RemoteURL() error = %v", err)
	}
	if url != "git@example.com:grind.git" {
		t.Errorf("RemoteURL() = %q", url)
	}
}

func TestPushAll(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// A bare repo can be its own remote: clone it, then push back.
	remote := filepath.Join(filepath.Dir(bareRepo), "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}

	// Make a commit on main so there is something to push.
	if err := os.WriteFile(filepath.Join(main, "pushed.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Push me", "pushed.md"); err != nil {
		t.Fatal(err)
	}

	// A second branch (a project branch) must also reach the remote.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := g.AddWorktree(bareRepo, filepath.Join(filepath.Dir(bareRepo), "my-blog"), "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(bareRepo), "my-blog", "work.md"), []byte("y\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.CommitAll(filepath.Join(filepath.Dir(bareRepo), "my-blog"), "Project work"); err != nil {
		t.Fatal(err)
	}

	if err := g.PushAll(bareRepo); err != nil {
		t.Fatalf("PushAll() error = %v", err)
	}

	// The remote must now have both branches.
	for branch, want := range map[string]string{"main": "Push me", "my-blog": "Project work"} {
		log, err := output(remote, "log", "--oneline", "-1", branch)
		if err != nil {
			t.Fatalf("remote log %s: %v", branch, err)
		}
		if !strings.Contains(log, want) {
			t.Errorf("remote %s latest commit = %q, want %q", branch, strings.TrimSpace(log), want)
		}
	}
}

func TestPushAllFailureCarriesStderr(t *testing.T) {
	bareRepo, _ := newBareRepoWithMain(t)
	g := New()

	// Point origin at a path that does not exist, so push fails.
	if err := run(bareRepo, "remote", "add", "origin", "/nonexistent/remote.git"); err != nil {
		t.Fatal(err)
	}

	err := g.PushAll(bareRepo)
	if err == nil {
		t.Fatal("PushAll() = nil error, want failure against a missing remote")
	}

	// The error must be a PushError carrying git's stderr, so push can
	// print a clean message.
	var pushErr *PushError
	if !errors.As(err, &pushErr) {
		t.Fatalf("error = %T, want *PushError", err)
	}
	if pushErr.Stderr == "" {
		t.Error("PushError.Stderr is empty, want git's stderr")
	}
	if !strings.Contains(pushErr.Stderr, "does not appear to be a git repository") {
		t.Errorf("PushError.Stderr = %q", pushErr.Stderr)
	}
}

func TestLastCommitDate(t *testing.T) {
	setGitIdentity(t)
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Pin the author date so the expected value is exact. %aI prints the
	// AUTHOR date, so GIT_AUTHOR_DATE is the one to control.
	t.Setenv("GIT_AUTHOR_DATE", "2026-09-14T10:00:00+00:00")
	if err := os.WriteFile(filepath.Join(main, "note.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add note", "note.md"); err != nil {
		t.Fatalf("Commit() error = %v", err)
	}

	got, err := g.LastCommitDate(bareRepo, "main")
	if err != nil {
		t.Fatalf("LastCommitDate() error = %v", err)
	}
	want := time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("LastCommitDate() = %v, want %v", got, want)
	}

	// A branch that does not exist has no commits to date. That is an
	// empty result (the dashboard shows "never"), not an error.
	missing, err := g.LastCommitDate(bareRepo, "no-such-branch")
	if err != nil {
		t.Fatalf("LastCommitDate(missing branch) error = %v", err)
	}
	if !missing.IsZero() {
		t.Errorf("LastCommitDate(missing branch) = %v, want zero time", missing)
	}
}

func TestDefaultBranch(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}

	branch, err := g.DefaultBranch(bareRepo)
	if err != nil {
		t.Fatalf("DefaultBranch() error = %v", err)
	}
	if branch != "main" {
		t.Errorf("DefaultBranch() = %q, want %q", branch, "main")
	}
}

func TestSetRemoteURL(t *testing.T) {
	bareRepo, _ := newBareRepoWithMain(t)
	g := New()

	// No origin yet: RemoteURL is empty.
	url, err := g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatal(err)
	}
	if url != "" {
		t.Fatalf("RemoteURL() = %q, want empty", url)
	}

	// SetRemoteURL adds origin when it does not exist.
	if err := g.SetRemoteURL(bareRepo, "git@example.com:repo.git"); err != nil {
		t.Fatalf("SetRemoteURL() error = %v", err)
	}
	url, err = g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatal(err)
	}
	if url != "git@example.com:repo.git" {
		t.Errorf("RemoteURL() = %q, want %q", url, "git@example.com:repo.git")
	}

	// SetRemoteURL updates origin when it points elsewhere.
	if err := g.SetRemoteURL(bareRepo, "git@example.com:other.git"); err != nil {
		t.Fatalf("SetRemoteURL() error = %v", err)
	}
	url, err = g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatal(err)
	}
	if url != "git@example.com:other.git" {
		t.Errorf("RemoteURL() = %q, want %q", url, "git@example.com:other.git")
	}

	// Setting the same URL is a no-op.
	if err := g.SetRemoteURL(bareRepo, "git@example.com:other.git"); err != nil {
		t.Fatalf("SetRemoteURL() error = %v", err)
	}
	url, err = g.RemoteURL(bareRepo)
	if err != nil {
		t.Fatal(err)
	}
	if url != "git@example.com:other.git" {
		t.Errorf("RemoteURL() = %q, want %q", url, "git@example.com:other.git")
	}
}

func TestPushBranch(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	// A bare repo can be its own remote: clone it, then push back.
	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}

	// Make a commit on main so there is something to push.
	if err := os.WriteFile(filepath.Join(main, "pushed.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Push me", "pushed.md"); err != nil {
		t.Fatal(err)
	}

	if err := g.PushBranch(bareRepo, "main"); err != nil {
		t.Fatalf("PushBranch() error = %v", err)
	}

	// The remote must now have the commit on main.
	log, err := output(remote, "log", "--oneline", "-1", "main")
	if err != nil {
		t.Fatalf("remote log: %v", err)
	}
	if !strings.Contains(log, "Push me") {
		t.Errorf("remote main = %q, want commit 'Push me'", strings.TrimSpace(log))
	}

	// The -u flag must have set the upstream tracking ref in the bare
	// repo's config, even though the push ran from the bare repo (git only
	// auto-sets upstream for a checked-out worktree).
	upstream, err := output(bareRepo, "config", "branch.main.remote")
	if err != nil {
		t.Fatalf("branch.main.remote: %v", err)
	}
	if strings.TrimSpace(upstream) != "origin" {
		t.Errorf("branch.main.remote = %q, want %q", strings.TrimSpace(upstream), "origin")
	}
}

func TestPushBranchFailureCarriesStderr(t *testing.T) {
	bareRepo, _ := newBareRepoWithMain(t)
	g := New()

	// Point origin at a path that does not exist, so push fails.
	if err := run(bareRepo, "remote", "add", "origin", "/nonexistent/remote.git"); err != nil {
		t.Fatal(err)
	}

	err := g.PushBranch(bareRepo, "main")
	if err == nil {
		t.Fatal("PushBranch() = nil error, want failure against a missing remote")
	}

	// The error must be a PushError carrying git's stderr, so push can
	// print a clean message.
	var pushErr *PushError
	if !errors.As(err, &pushErr) {
		t.Fatalf("error = %T, want *PushError", err)
	}
	if pushErr.Stderr == "" {
		t.Error("PushError.Stderr is empty, want git's stderr")
	}
}

func TestFetchAll(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	local := filepath.Join(root, "local.git")
	if err := g.InitBare(local); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(local, "main"); err != nil {
		t.Fatal(err)
	}

	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", local, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(local, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}
	if err := g.PushBranch(local, "main"); err != nil {
		t.Fatal(err)
	}

	// Record the tracking ref before the remote moves.
	before, err := output(local, "rev-parse", "refs/remotes/origin/main")
	if err != nil {
		t.Fatal(err)
	}

	// Make a commit on the remote's main via a worktree.
	remoteWT := filepath.Join(root, "remote-wt")
	if err := g.AddWorktree(remote, remoteWT, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteWT, "new.md"), []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(remoteWT, "Remote commit", "new.md"); err != nil {
		t.Fatal(err)
	}

	if err := g.FetchAll(local); err != nil {
		t.Fatalf("FetchAll() error = %v", err)
	}

	// After fetching, the tracking ref points at the remote's new commit.
	after, err := output(local, "rev-parse", "refs/remotes/origin/main")
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Error("tracking ref did not move after FetchAll")
	}
	remoteHead, err := output(remote, "rev-parse", "main")
	if err != nil {
		t.Fatal(err)
	}
	if after != remoteHead {
		t.Errorf("tracking ref = %q, want remote main %q", after, remoteHead)
	}
}

func TestIsAncestor(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	// Create a feature branch at main's commit (not from an empty tree, so
	// the histories share an ancestor).
	if err := run(bareRepo, "branch", "feature"); err != nil {
		t.Fatal(err)
	}
	feature := filepath.Join(root, "feature")
	if err := g.AddWorktree(bareRepo, feature, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(feature, "f.md"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(feature, "Feature work", "f.md"); err != nil {
		t.Fatal(err)
	}

	// main is an ancestor of feature.
	ok, err := g.IsAncestor(bareRepo, "main", "feature")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("IsAncestor(main, feature) = false, want true")
	}

	// feature is not an ancestor of main.
	ok, err = g.IsAncestor(bareRepo, "feature", "main")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Error("IsAncestor(feature, main) = true, want false")
	}

	// Equal branches are ancestors of each other.
	ok, err = g.IsAncestor(bareRepo, "main", "main")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Error("IsAncestor(main, main) = false, want true")
	}
}

func TestFastForwardWorktree(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	// Remote clone with a newer commit on main.
	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}
	remoteWT := filepath.Join(root, "remote-wt")
	if err := g.AddWorktree(remote, remoteWT, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteWT, "remote.md"), []byte("r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(remoteWT, "Remote commit", "remote.md"); err != nil {
		t.Fatal(err)
	}

	if err := g.FetchAll(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.FastForwardWorktree(main, "main"); err != nil {
		t.Fatalf("FastForwardWorktree() error = %v", err)
	}

	// The local worktree now has the remote commit.
	log, err := output(main, "log", "--oneline", "-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log, "Remote commit") {
		t.Errorf("local main = %q, want 'Remote commit'", strings.TrimSpace(log))
	}
}

func TestFastForwardWorktreeFailsOnDirty(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(root, ".main")
	if err := g.AddWorktree(bareRepo, main, "main"); err != nil {
		t.Fatal(err)
	}

	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}
	remoteWT := filepath.Join(root, "remote-wt")
	if err := g.AddWorktree(remote, remoteWT, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteWT, "remote.md"), []byte("r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(remoteWT, "Remote commit", "remote.md"); err != nil {
		t.Fatal(err)
	}

	if err := g.FetchAll(bareRepo); err != nil {
		t.Fatal(err)
	}

	// Dirty the local worktree by modifying a TRACKED file: git merge
	// --ff-only refuses to overwrite uncommitted changes to tracked files.
	// (An untracked file would not block the merge.)
	tracked := filepath.Join(main, "tracked.md")
	if err := os.WriteFile(tracked, []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Add tracked.md", "tracked.md"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tracked, []byte("v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := g.FastForwardWorktree(main, "main"); err == nil {
		t.Fatal("FastForwardWorktree() = nil error, want failure on dirty worktree")
	}
}

func TestFastForwardRef(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}

	// Create a feature branch that is NOT checked out in any worktree.
	if err := run(bareRepo, "branch", "feature"); err != nil {
		t.Fatal(err)
	}

	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}
	if err := g.PushBranch(bareRepo, "feature"); err != nil {
		t.Fatal(err)
	}

	// Commit on the remote's feature branch.
	remoteWT := filepath.Join(root, "remote-wt")
	if err := g.AddWorktree(remote, remoteWT, "feature"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(remoteWT, "f.md"), []byte("f\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(remoteWT, "Feature commit", "f.md"); err != nil {
		t.Fatal(err)
	}

	if err := g.FetchAll(bareRepo); err != nil {
		t.Fatal(err)
	}

	before, err := output(bareRepo, "rev-parse", "feature")
	if err != nil {
		t.Fatal(err)
	}

	if err := g.FastForwardRef(bareRepo, "feature"); err != nil {
		t.Fatalf("FastForwardRef() error = %v", err)
	}

	after, err := output(bareRepo, "rev-parse", "feature")
	if err != nil {
		t.Fatal(err)
	}
	remoteRef, err := output(bareRepo, "rev-parse", "refs/remotes/origin/feature")
	if err != nil {
		t.Fatal(err)
	}

	if before == after {
		t.Error("feature ref did not move")
	}
	if after != remoteRef {
		t.Errorf("feature = %q, want remote ref %q", after, remoteRef)
	}
}

func TestListRemoteBranches(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}

	remote := filepath.Join(root, "remote.git")
	if err := run("", "clone", "--bare", bareRepo, remote); err != nil {
		t.Fatal(err)
	}
	if err := run(bareRepo, "remote", "add", "origin", remote); err != nil {
		t.Fatal(err)
	}

	// Push main and a project branch so both have remote-tracking refs.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := g.PushBranch(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	if err := g.PushBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}

	branches, err := g.ListRemoteBranches(bareRepo)
	if err != nil {
		t.Fatal(err)
	}
	if len(branches) != 2 {
		t.Fatalf("branches = %v, want [main my-blog]", branches)
	}
	sort.Strings(branches)
	if branches[0] != "main" || branches[1] != "my-blog" {
		t.Errorf("branches = %v, want [main my-blog]", branches)
	}
}

func TestMergeBranch(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Create a project branch from an empty tree (the real production shape)
	// and commit work on it.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(filepath.Dir(main), "my-blog")
	if err := g.AddWorktree(bareRepo, project, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# My Blog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "Add idea: My Blog", ".idea"); err != nil {
		t.Fatal(err)
	}

	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatalf("MergeBranch() error = %v", err)
	}

	// The merged file must be under projects/my-blog/, NOT at root.
	if _, err := os.Stat(filepath.Join(main, "projects", "my-blog", ".idea")); err != nil {
		t.Errorf("projects/my-blog/.idea not in main after merge: %v", err)
	}
	// The root must NOT have a stray .idea file.
	if _, err := os.Stat(filepath.Join(main, ".idea")); err == nil {
		t.Error(".idea exists at root after merge, want it only under projects/my-blog/")
	}

	// The merge commit must exist and say what it merged.
	log, err := output(main, "log", "--oneline", "-1")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log, "Merge project 'my-blog' into main") {
		t.Errorf("latest commit = %q, want 'Merge project 'my-blog' into main'", strings.TrimSpace(log))
	}

	// The merge commit must have two parents: the previous main tip and the
	// project branch. A single-parent commit would lose the branch reference;
	// no parents would orphan the entire main history.
	parents, err := output(main, "log", "-1", "--format=%p")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(strings.Fields(parents)); n != 2 {
		t.Errorf("merge commit has %d parents, want 2. parents field: %q", n, parents)
	}

	// Prior history must be reachable — the merge must not orphan the initial
	// commit (which would break `git push` and `git pull`).
	fullLog, err := output(main, "log", "--oneline")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fullLog, "Initial commit") {
		t.Errorf("history lost after merge — 'Initial commit' not reachable:\n%s", fullLog)
	}

	// The worktree must be clean: the merge commit captured the merged tree.
	status, err := output(main, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(status) != "" {
		t.Errorf("worktree not clean after merge, status:\n%s", status)
	}
}

func TestMergeBranchNoOpWhenAlreadyMerged(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Create a project branch with work.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(filepath.Dir(main), "my-blog")
	if err := g.AddWorktree(bareRepo, project, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# My Blog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "Add idea: My Blog", ".idea"); err != nil {
		t.Fatal(err)
	}

	// First merge succeeds and creates a commit.
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}
	before, err := output(main, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	// Second merge is a no-op: same HEAD, no new commit.
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}
	after, err := output(main, "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Error("second MergeBranch created a new commit, want no-op")
	}
}

func TestMergeBranchMultiProject(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Create two project branches with different work.
	for _, name := range []string{"blog", "leenix"} {
		if err := g.CreateBranch(bareRepo, name); err != nil {
			t.Fatal(err)
		}
		project := filepath.Join(filepath.Dir(main), name)
		if err := g.AddWorktree(bareRepo, project, name); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Commit(project, "Add idea: "+name, ".idea"); err != nil {
			t.Fatal(err)
		}
	}

	// Publish both projects — the second must not overwrite the first.
	if err := g.MergeBranch(main, "blog"); err != nil {
		t.Fatal(err)
	}
	if err := g.MergeBranch(main, "leenix"); err != nil {
		t.Fatal(err)
	}

	body1, err := os.ReadFile(filepath.Join(main, "projects", "blog", ".idea"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body1) != "# blog\n" {
		t.Errorf("blog .idea = %q, want %q", body1, "# blog\n")
	}

	body2, err := os.ReadFile(filepath.Join(main, "projects", "leenix", ".idea"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body2) != "# leenix\n" {
		t.Errorf("leenix .idea = %q, want %q", body2, "# leenix\n")
	}
}

func TestMergeBranchOverwrite(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Publish a project, then commit more work and publish again. The
	// second publish must reflect the updated content.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(filepath.Dir(main), "my-blog")
	if err := g.AddWorktree(bareRepo, project, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "v1", ".idea"); err != nil {
		t.Fatal(err)
	}
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}

	// Update the project branch with new content.
	if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# v2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "v2", ".idea"); err != nil {
		t.Fatal(err)
	}
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(filepath.Join(main, "projects", "my-blog", ".idea"))
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "# v2\n" {
		t.Errorf("overwrite .idea = %q, want %q", body, "# v2\n")
	}
}

func TestMergeBranchDeletesRemovedFiles(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Publish a project with two files.
	if err := g.CreateBranch(bareRepo, "my-blog"); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(filepath.Dir(main), "my-blog")
	if err := g.AddWorktree(bareRepo, project, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, ".idea"), []byte("# My Blog\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "part1.md"), []byte("Part 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "Add idea and part 1", ".idea", "part1.md"); err != nil {
		t.Fatal(err)
	}
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}

	// Both files must be in main.
	if _, err := os.Stat(filepath.Join(main, "projects", "my-blog", "part1.md")); err != nil {
		t.Fatalf("part1.md not in main after first merge: %v", err)
	}

	// Delete part1.md on the branch and re-publish.
	if err := os.Remove(filepath.Join(project, "part1.md")); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(project, "Drop part 1", "part1.md"); err != nil {
		t.Fatal(err)
	}
	if err := g.MergeBranch(main, "my-blog"); err != nil {
		t.Fatal(err)
	}

	// part1.md must be gone from main — the replace semantics must remove
	// files that no longer exist on the branch.
	if _, err := os.Stat(filepath.Join(main, "projects", "my-blog", "part1.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("part1.md still in main after second merge, want deleted")
	}

	// .idea must still be there.
	if _, err := os.Stat(filepath.Join(main, "projects", "my-blog", ".idea")); err != nil {
		t.Errorf(".idea missing after second merge: %v", err)
	}

	// Worktree must be clean.
	status, err := output(main, "status", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(status) != "" {
		t.Errorf("worktree not clean after deletion merge, status:\n%s", status)
	}
}

func TestRemoveWorktree(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// Create a project worktree.
	project := filepath.Join(filepath.Dir(main), "my-blog")
	if err := g.AddWorktree(bareRepo, project, "my-blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); err != nil {
		t.Fatalf("worktree not created: %v", err)
	}

	if err := g.RemoveWorktree(bareRepo, project); err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}

	// The directory must be gone and the worktree must no longer be
	// registered.
	if _, err := os.Stat(project); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("worktree dir still exists after RemoveWorktree: %v", err)
	}
	list, err := output(bareRepo, "worktree", "list")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(list, "my-blog") {
		t.Errorf("worktree list still contains my-blog:\n%s", list)
	}
}

func TestDeleteBranch(t *testing.T) {
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// A branch that is NOT checked out in any worktree can be deleted.
	if err := run(bareRepo, "branch", "feature"); err != nil {
		t.Fatal(err)
	}
	if err := g.DeleteBranch(bareRepo, "feature"); err != nil {
		t.Fatalf("DeleteBranch() error = %v", err)
	}
	if _, err := output(bareRepo, "rev-parse", "--verify", "feature"); err == nil {
		t.Error("branch still exists after DeleteBranch")
	}

	// Regression guard: deleting a branch that IS checked out in a worktree
	// must fail — publish/cancel only delete after removing the worktree.
	if err := run(bareRepo, "branch", "checked-out"); err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(filepath.Dir(main), "checked-out")
	if err := g.AddWorktree(bareRepo, wt, "checked-out"); err != nil {
		t.Fatal(err)
	}
	if err := g.DeleteBranch(bareRepo, "checked-out"); err == nil {
		t.Error("DeleteBranch() = nil error, want failure for checked-out branch")
	}
}

func TestMoveWorktree(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	// Build a v1-shaped workspace: the main worktree is a sibling called
	// "grind", not the v2 name ".main".
	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	from := filepath.Join(root, "grind")
	if err := g.AddWorktree(bareRepo, from, "main"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(from, "notes.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(from, "Add notes.md", "notes.md"); err != nil {
		t.Fatal(err)
	}

	to := filepath.Join(root, ".main")
	if err := g.MoveWorktree(bareRepo, from, to); err != nil {
		t.Fatalf("MoveWorktree() error = %v", err)
	}

	// The worktree is at the destination and its content came along.
	if _, err := os.Stat(filepath.Join(to, "notes.md")); err != nil {
		t.Errorf("notes.md did not move with the worktree: %v", err)
	}
	if _, err := os.Stat(from); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("old worktree path still exists: %v", err)
	}

	// THE trap this method exists for: a relative destination makes git
	// resolve it against the repository directory, landing the worktree at
	// .grind.repo.git/.main. It must never appear there.
	if _, err := os.Stat(filepath.Join(bareRepo, ".main")); !errors.Is(err, os.ErrNotExist) {
		t.Error("worktree landed inside the bare repo (.grind.repo.git/.main)")
	}

	// Git itself reports the new path, and the worktree still works.
	list, err := output(bareRepo, "worktree", "list")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list, to) {
		t.Errorf("worktree list does not mention %s:\n%s", to, list)
	}
	if _, err := output(to, "status", "--porcelain"); err != nil {
		t.Errorf("git status in moved worktree failed: %v", err)
	}
}

func TestMoveWorktreeRequiresAbsolutePaths(t *testing.T) {
	setGitIdentity(t)
	root := t.TempDir()
	g := New()

	bareRepo := filepath.Join(root, ".grind.repo.git")
	if err := g.InitBare(bareRepo); err != nil {
		t.Fatal(err)
	}
	if err := g.InitialCommit(bareRepo, "main"); err != nil {
		t.Fatal(err)
	}
	if err := g.AddWorktree(bareRepo, filepath.Join(root, "grind"), "main"); err != nil {
		t.Fatal(err)
	}

	// A relative path is the bug that silently breaks every path in the
	// workspace, so the implementation must refuse it outright rather than
	// let git interpret it against the repository directory.
	err := g.MoveWorktree(bareRepo, "grind", ".main")
	if err == nil {
		t.Fatal("MoveWorktree(relative) = nil error, want a refusal")
	}
	if !strings.Contains(err.Error(), "absolute") {
		t.Errorf("error = %q, want it to explain that paths must be absolute", err)
	}

	// Nothing moved: grind/ is still there and .main was never created.
	if _, statErr := os.Stat(filepath.Join(root, "grind")); statErr != nil {
		t.Errorf("grind/ was moved despite the refusal: %v", statErr)
	}
	if _, statErr := os.Stat(filepath.Join(root, ".main")); !errors.Is(statErr, os.ErrNotExist) {
		t.Error(".main exists after a refused move")
	}
}

func TestCommitAddDate(t *testing.T) {
	setGitIdentity(t)
	bareRepo, main := newBareRepoWithMain(t)
	g := New()

	// The first commit that adds the path is the one that dates the
	// project, so an ADD at one date followed by a MODIFY at a later date
	// must report the add.
	t.Setenv("GIT_AUTHOR_DATE", "2026-03-04T05:06:07+00:00")
	t.Setenv("GIT_COMMITTER_DATE", "2026-03-04T05:06:07+00:00")
	dir := filepath.Join(main, "projects", "alpha")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(dir, ".project.json")
	if err := os.WriteFile(cfgPath, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Create project: alpha", "projects/alpha/.project.json"); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_AUTHOR_DATE", "2026-05-06T07:08:09+00:00")
	t.Setenv("GIT_COMMITTER_DATE", "2026-05-06T07:08:09+00:00")
	if err := os.WriteFile(cfgPath, []byte(`{"name":"alpha"}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := g.Commit(main, "Save on 05/06/2026", "projects/alpha/.project.json"); err != nil {
		t.Fatal(err)
	}

	got, err := g.CommitAddDate(bareRepo, "main", "projects/alpha/.project.json")
	if err != nil {
		t.Fatalf("CommitAddDate() error = %v", err)
	}
	want := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("CommitAddDate() = %v, want the adding commit's date %v", got, want)
	}

	// A path that was never added has no date. That is an empty result, not
	// an error — createdAt falls through to the next rule.
	missing, err := g.CommitAddDate(bareRepo, "main", "projects/nope/.project.json")
	if err != nil {
		t.Fatalf("CommitAddDate(unknown path) error = %v", err)
	}
	if !missing.IsZero() {
		t.Errorf("CommitAddDate(unknown path) = %v, want zero time", missing)
	}

	// So does a branch that does not exist.
	noBranch, err := g.CommitAddDate(bareRepo, "no-such-branch", "projects/alpha/.project.json")
	if err != nil {
		t.Fatalf("CommitAddDate(unknown branch) error = %v", err)
	}
	if !noBranch.IsZero() {
		t.Errorf("CommitAddDate(unknown branch) = %v, want zero time", noBranch)
	}
}

// TestStatusShort is the regression guard for the TrimSpace trap: a status
// line's leading space is part of its two-column code, so StatusShort must
// preserve it while still stripping the trailing newline git adds.
func TestStatusShort(t *testing.T) {
	t.Run("clean worktree", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		if got != "" {
			t.Errorf("StatusShort() = %q, want empty on a clean worktree", got)
		}
	})

	t.Run("modified tracked file keeps its leading space", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		file := filepath.Join(main, "file.md")
		if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Commit(main, "Add file.md", "file.md"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		// The exact bytes matter: " M file.md", not "M file.md".
		if got != " M file.md" {
			t.Errorf("StatusShort() = %q, want %q", got, " M file.md")
		}
	})

	t.Run("untracked file", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		if err := os.WriteFile(filepath.Join(main, "new.md"), []byte("new\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		if got != "?? new.md" {
			t.Errorf("StatusShort() = %q, want %q", got, "?? new.md")
		}
	})

	t.Run("deleted tracked file", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		file := filepath.Join(main, "gone.md")
		if err := os.WriteFile(file, []byte("here\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Commit(main, "Add gone.md", "gone.md"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		if got != " D gone.md" {
			t.Errorf("StatusShort() = %q, want %q", got, " D gone.md")
		}
	})

	t.Run("multiple lines without a trailing newline", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		file := filepath.Join(main, "chapter-3.md")
		if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Commit(main, "Add chapter-3.md", "chapter-3.md"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(main, "notes.md"), []byte("notes\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		want := " M chapter-3.md\n?? notes.md"
		if got != want {
			t.Errorf("StatusShort() = %q, want %q", got, want)
		}
		// Redundant with the exact match above, but stated separately so a
		// future refactor that reintroduces trimming fails loudly here too.
		if strings.HasSuffix(got, "\n") {
			t.Errorf("StatusShort() has a trailing newline: %q", got)
		}
		if strings.Contains(got, "\x1b") {
			t.Errorf("StatusShort() contains an ANSI escape: %q", got)
		}
	})

	// Config immunity guards REQ-011 ("the message is the status lines
	// only"). Plain `--short` would honour all three of these and corrupt the
	// message; `--porcelain --untracked-files=normal` ignores the first two and
	// overrides the third.
	t.Run("ignores colour, branch and untracked config", func(t *testing.T) {
		_, main := newBareRepoWithMain(t)
		g := New()

		for _, kv := range [][2]string{
			{"color.status", "always"},          // would paint ANSI escapes
			{"status.branch", "true"},           // would prepend "## main"
			{"status.showUntrackedFiles", "no"}, // would hide untracked files
		} {
			if err := run(main, "config", kv[0], kv[1]); err != nil {
				t.Fatal(err)
			}
		}

		file := filepath.Join(main, "file.md")
		if err := os.WriteFile(file, []byte("v1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := g.Commit(main, "Add file.md", "file.md"); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("v2\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(main, "new.md"), []byte("new\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := g.StatusShort(main)
		if err != nil {
			t.Fatalf("StatusShort() error = %v", err)
		}
		want := " M file.md\n?? new.md"
		if got != want {
			t.Errorf("StatusShort() = %q, want %q (config leaked through)", got, want)
		}
	})
}
