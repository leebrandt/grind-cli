package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/leebrandt/grind/internal/grinderr"
)

func TestFindFromRoot(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}

	ws, err := Find(dir)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if ws == nil {
		t.Fatal("Find returned nil workspace")
	}
	if ws.Root != dir {
		t.Errorf("Root = %q, want %q", ws.Root, dir)
	}
	if ws.BareRepo != filepath.Join(dir, ".grind.repo.git") {
		t.Errorf("BareRepo = %q", ws.BareRepo)
	}
	if ws.MainWorktree != filepath.Join(dir, ".main") {
		t.Errorf("MainWorktree = %q", ws.MainWorktree)
	}
}

func TestFindFromNestedDir(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Simulate being inside a project worktree, which is a sibling of .main.
	nested := filepath.Join(dir, "my-project", "src")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}

	ws, err := Find(nested)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if ws == nil {
		t.Fatal("Find returned nil workspace")
	}
	if ws.Root != dir {
		t.Errorf("Root = %q, want %q", ws.Root, dir)
	}
}

func TestFindFromMainWorktree(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	main := filepath.Join(dir, ".main", "ideas")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}

	ws, err := Find(main)
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if ws == nil {
		t.Fatal("Find returned nil workspace")
	}
	if ws.Root != dir {
		t.Errorf("Root = %q, want %q", ws.Root, dir)
	}
}

func TestFindNotFound(t *testing.T) {
	ws, err := Find(t.TempDir())
	if err != nil {
		t.Fatalf("Find: %v", err)
	}
	if ws != nil {
		t.Errorf("Find returned %+v, want nil", ws)
	}
}

func TestRequireNotFound(t *testing.T) {
	_, err := Require(t.TempDir())
	if err == nil {
		t.Fatal("expected error")
	}
	var user *grinderr.User
	if !errors.As(err, &user) {
		t.Fatalf("expected *grinderr.User, got %T", err)
	}
	if err.Error() != "Not in a grind workspace." {
		t.Errorf("message = %q", err.Error())
	}
}

func TestV1MainWorktreePath(t *testing.T) {
	// v1 called the main worktree "grind". The name lives here — not spelled
	// out at each call site — for the same reason ".main" does.
	if got, want := V1MainWorktreePath("/ws"), "/ws/grind"; got != want {
		t.Errorf("V1MainWorktreePath() = %q, want %q", got, want)
	}
}

func TestRequireExplainsAV1Workspace(t *testing.T) {
	dir := t.TempDir()
	// A v1 workspace has the bare repo and a main worktree called grind/,
	// but no .main/ — which is exactly the state that used to produce an
	// os.ErrNotExist about .projects.json.
	for _, sub := range []string{".grind.repo.git", "grind"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	_, err := Require(dir)
	if err == nil {
		t.Fatal("Require(v1 workspace) = nil error, want the migrate hint")
	}
	var user *grinderr.User
	if !errors.As(err, &user) {
		t.Fatalf("expected *grinderr.User, got %T", err)
	}
	want := "This workspace was created by grind v1. Run 'grind migrate' to convert it."
	if err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

func TestRequirePrefersMainWhenBothExist(t *testing.T) {
	// A migrated workspace can briefly have both directories (an interrupted
	// run moving grind/ to .main/). .main/ is what v2 uses, so its presence
	// must win: the v1 hint is for workspaces v2 cannot read at all.
	dir := t.TempDir()
	for _, sub := range []string{".grind.repo.git", "grind", ".main"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	ws, err := Require(dir)
	if err != nil {
		t.Fatalf("Require() error = %v", err)
	}
	if ws.MainWorktree != filepath.Join(dir, ".main") {
		t.Errorf("MainWorktree = %q", ws.MainWorktree)
	}
}

func TestRequireMissingBothIsNotAWorkspace(t *testing.T) {
	// The bare repo without either main worktree is not something v1 or v2
	// ever produced; the plain "not a workspace" message is the honest one.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := Require(dir)
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "Not in a grind workspace." {
		t.Errorf("message = %q", err.Error())
	}
}

func TestPathHelpers(t *testing.T) {
	ws := &Workspace{
		Root:         "/ws",
		BareRepo:     "/ws/.grind.repo.git",
		MainWorktree: "/ws/.main",
	}
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"IdeasDir", ws.IdeasDir(), "/ws/.main/ideas"},
		{"JournalDir", ws.JournalDir(), "/ws/.main/journal"},
		{"PublishedDir", ws.PublishedDir(), "/ws/.main/published"},
		{"ProjectsDir", ws.ProjectsDir(), "/ws/.main/projects"},
		{"InvoicesDir", ws.InvoicesDir(), "/ws/.main/invoices"},
		{
			"InvoiceDir",
			ws.InvoiceDir("my-blog", "20260929T14-30-15"),
			"/ws/.main/invoices/my-blog/20260929T14-30-15",
		},
		{"GrindConfigPath", ws.GrindConfigPath(), "/ws/.main/.grind.json"},
		{"ProjectsConfigPath", ws.ProjectsConfigPath(), "/ws/.main/.projects.json"},
		{"ProjectWorktreePath", ws.ProjectWorktreePath("my-blog"), "/ws/my-blog"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}

// fakeGit records the calls Init makes so tests can assert the sequence
// without running real git commands.
type fakeGit struct {
	initBareCalled    bool
	initialCommitArgs []string
	addWorktreeArgs   [][]string
	commits           []fakeCommit
}

type fakeCommit struct {
	worktree string
	message  string
	paths    []string
}

func (f *fakeGit) InitBare(path string) error {
	f.initBareCalled = true
	return nil
}

func (f *fakeGit) InitialCommit(repoPath, branch string) error {
	f.initialCommitArgs = []string{repoPath, branch}
	return nil
}

func (f *fakeGit) AddWorktree(repoPath, worktreePath, branch string) error {
	f.addWorktreeArgs = append(f.addWorktreeArgs, []string{repoPath, worktreePath, branch})
	return nil
}

func (f *fakeGit) Commit(worktreePath, message string, paths ...string) error {
	f.commits = append(f.commits, fakeCommit{worktree: worktreePath, message: message, paths: paths})
	return nil
}

func (f *fakeGit) IsPathClean(worktreePath, path string) (bool, error) { return true, nil }

func (f *fakeGit) CreateBranch(repoPath, branch string) error { return nil }

func (f *fakeGit) HasChanges(worktreePath string) (bool, error) { return false, nil }

// StatusShort satisfies git.Git; these tests never inspect saved messages.
func (f *fakeGit) StatusShort(worktreePath string) (string, error) { return "", nil }

func (f *fakeGit) CommitAll(worktreePath, message string) error { return nil }

func (f *fakeGit) RemoteURL(repoPath string) (string, error) { return "", nil }

func (f *fakeGit) PushAll(repoPath string) error { return nil }

// LastCommitDate returns the zero time: Init never touches commits' dates,
// so workspace tests never need a real value.
func (f *fakeGit) LastCommitDate(repoPath, branch string) (time.Time, error) {
	return time.Time{}, nil
}

func (f *fakeGit) DefaultBranch(repoPath string) (string, error) { return "main", nil }

func (f *fakeGit) SetRemoteURL(repoPath, url string) error { return nil }

func (f *fakeGit) PushBranch(repoPath, branch string) error { return nil }

func (f *fakeGit) FetchAll(repoPath string) error { return nil }

func (f *fakeGit) IsAncestor(repoPath, ancestor, descendant string) (bool, error) {
	return false, nil
}

func (f *fakeGit) FastForwardWorktree(worktreePath, branch string) error { return nil }

func (f *fakeGit) FastForwardRef(repoPath, branch string) error { return nil }

func (f *fakeGit) ListRemoteBranches(repoPath string) ([]string, error) { return nil, nil }

func (f *fakeGit) MergeBranch(worktreePath, branch string) error { return nil }

func (f *fakeGit) RemoveWorktree(repoPath, worktreePath string) error { return nil }

func (f *fakeGit) DeleteBranch(repoPath, branch string) error { return nil }

// MoveWorktree and CommitAddDate exist to satisfy git.Git; migrate is the
// only caller and these tests never migrate, so both are no-ops here.
func (f *fakeGit) MoveWorktree(repoPath, from, to string) error { return nil }

func (f *fakeGit) CommitAddDate(repoPath, branch, path string) (time.Time, error) {
	return time.Time{}, nil
}

func TestInit(t *testing.T) {
	dir := t.TempDir()
	fake := &fakeGit{}

	if err := Init(fake, dir); err != nil {
		t.Fatalf("Init: %v", err)
	}

	if !fake.initBareCalled {
		t.Error("InitBare was not called")
	}
	if len(fake.initialCommitArgs) != 2 || fake.initialCommitArgs[1] != "main" {
		t.Errorf("InitialCommit args = %v, want branch main", fake.initialCommitArgs)
	}
	if len(fake.addWorktreeArgs) != 1 {
		t.Fatalf("AddWorktree calls = %d, want 1", len(fake.addWorktreeArgs))
	}
	if fake.addWorktreeArgs[0][1] != filepath.Join(dir, ".main") {
		t.Errorf("AddWorktree path = %q", fake.addWorktreeArgs[0][1])
	}

	// The main worktree must contain the config files and the five dirs.
	main := filepath.Join(dir, ".main")
	for _, path := range []string{
		filepath.Join(main, ".grind.json"),
		filepath.Join(main, ".projects.json"),
		filepath.Join(main, "ideas", ".gitkeep"),
		filepath.Join(main, "journal", ".gitkeep"),
		filepath.Join(main, "published", ".gitkeep"),
		filepath.Join(main, "projects", ".gitkeep"),
		filepath.Join(main, "invoices", ".gitkeep"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("expected %s to exist: %v", path, err)
		}
	}

	if len(fake.commits) != 1 {
		t.Fatalf("commits = %d, want 1", len(fake.commits))
	}
	c := fake.commits[0]
	if c.message != "Initialize grind workspace" {
		t.Errorf("commit message = %q", c.message)
	}
	if len(c.paths) != 7 {
		t.Errorf("commit paths = %v, want 7 specific files", c.paths)
	}
}

func TestInitAlreadyExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := Init(&fakeGit{}, dir)
	if err == nil {
		t.Fatal("expected error for existing workspace")
	}
	var user *grinderr.User
	if !errors.As(err, &user) {
		t.Fatalf("expected *grinderr.User, got %T", err)
	}
	if err.Error() != "Already a grind workspace" {
		t.Errorf("message = %q", err.Error())
	}
}
