package cli

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/leebrandt/grind/internal/clock"
	"github.com/leebrandt/grind/internal/config"
	"github.com/leebrandt/grind/internal/git"
	"github.com/leebrandt/grind/internal/grinderr"
	"github.com/leebrandt/grind/internal/workspace"
)

// fakeGit records commits so CLI tests can assert what would have been sent
// to real git.
type fakeGit struct {
	commits      []fakeCommit
	createBranch []string
	dirtyPaths   map[string]bool
	hasChanges   bool
	commitAll    []fakeCommit
	remoteURL    string
	pushAll      int
	pushErr      error
	// statusShort is what StatusShort returns for any worktree. Every save
	// invocation inspects exactly one worktree, so one value drives it.
	statusShort string
	// sequence records the order of state commits and worktree commits, so
	// tests can assert that the session commit lands before the worktree
	// commit (AC-011).
	sequence []string
	// lastCommitDates maps branch name → last commit time. A branch with
	// no entry (or a nil map) has no commits, like a project branch that
	// was never pushed to.
	lastCommitDates map[string]time.Time
	// defaultBranch is what DefaultBranch returns. It defaults to "main"
	// via the zero value handling in the method.
	defaultBranch string
	// setRemoteURLs records every URL passed to SetRemoteURL.
	setRemoteURLs []string
	// pushBranch records every branch passed to PushBranch.
	pushBranch []string
	// fetchAll counts FetchAll calls.
	fetchAll int
	// remoteBranches is what ListRemoteBranches returns.
	remoteBranches []string
	// isAncestor maps "ancestor|descendant" to the result. A missing key
	// means "not an ancestor".
	isAncestor map[string]bool
	// ffWorktree records every FastForwardWorktree call.
	ffWorktree []string
	// ffRef records every FastForwardRef call.
	ffRef []string
	// addWorktree records every AddWorktree call.
	addWorktree [][]string
	// dirtyWorktrees maps worktree path → dirty, for per-worktree control
	// in publish/cancel tests.
	dirtyWorktrees map[string]bool
	// mergeBranch records every MergeBranch call.
	mergeBranch []string
	// removeWorktree records every RemoveWorktree call.
	removeWorktree []string
	// deleteBranch records every DeleteBranch call.
	deleteBranch []string
	// moveWorktree records every MoveWorktree call as {from, to}.
	moveWorktree [][2]string
	// addDates maps a repo-relative path to the author date of the commit
	// that added it, for CommitAddDate. A missing path means "no adding
	// commit", which is the zero time.
	addDates map[string]time.Time
}

type fakeCommit struct {
	worktree string
	message  string
	paths    []string
}

func (f *fakeGit) InitBare(path string) error { return nil }

func (f *fakeGit) InitialCommit(repoPath, branch string) error { return nil }

func (f *fakeGit) AddWorktree(repoPath, worktreePath, branch string) error {
	// Real git creates the worktree directory on disk; the project
	// creation flow relies on that when it writes the .idea seed file.
	return os.MkdirAll(worktreePath, 0o755)
}

func (f *fakeGit) Commit(worktreePath, message string, paths ...string) error {
	f.commits = append(f.commits, fakeCommit{worktree: worktreePath, message: message, paths: paths})
	f.sequence = append(f.sequence, "commit:"+message)
	return nil
}

func (f *fakeGit) IsPathClean(worktreePath, path string) (bool, error) {
	return !f.dirtyPaths[path], nil
}

func (f *fakeGit) CreateBranch(repoPath, branch string) error {
	f.createBranch = append(f.createBranch, branch)
	return nil
}

func (f *fakeGit) HasChanges(worktreePath string) (bool, error) {
	if f.dirtyWorktrees != nil {
		return f.dirtyWorktrees[worktreePath], nil
	}
	return f.hasChanges, nil
}

func (f *fakeGit) StatusShort(worktreePath string) (string, error) {
	return f.statusShort, nil
}

func (f *fakeGit) CommitAll(worktreePath, message string) error {
	f.commitAll = append(f.commitAll, fakeCommit{worktree: worktreePath, message: message})
	f.sequence = append(f.sequence, "commitAll:"+message)
	return nil
}

func (f *fakeGit) RemoteURL(repoPath string) (string, error) {
	return f.remoteURL, nil
}

func (f *fakeGit) PushAll(repoPath string) error {
	f.pushAll++
	return f.pushErr
}

// DefaultBranch returns the configured default branch, or "main" when none
// was set — mirroring the real implementation's init behavior.
func (f *fakeGit) DefaultBranch(repoPath string) (string, error) {
	if f.defaultBranch != "" {
		return f.defaultBranch, nil
	}
	return "main", nil
}

func (f *fakeGit) SetRemoteURL(repoPath, url string) error {
	f.setRemoteURLs = append(f.setRemoteURLs, url)
	return nil
}

func (f *fakeGit) PushBranch(repoPath, branch string) error {
	f.pushBranch = append(f.pushBranch, branch)
	return f.pushErr
}

func (f *fakeGit) FetchAll(repoPath string) error {
	f.fetchAll++
	return nil
}

func (f *fakeGit) IsAncestor(repoPath, ancestor, descendant string) (bool, error) {
	return f.isAncestor[ancestor+"|"+descendant], nil
}

func (f *fakeGit) FastForwardWorktree(worktreePath, branch string) error {
	f.ffWorktree = append(f.ffWorktree, branch)
	return nil
}

func (f *fakeGit) FastForwardRef(repoPath, branch string) error {
	f.ffRef = append(f.ffRef, branch)
	return nil
}

func (f *fakeGit) ListRemoteBranches(repoPath string) ([]string, error) {
	return f.remoteBranches, nil
}

func (f *fakeGit) MergeBranch(worktreePath, branch string) error {
	f.mergeBranch = append(f.mergeBranch, branch)
	return nil
}

func (f *fakeGit) RemoveWorktree(repoPath, worktreePath string) error {
	f.removeWorktree = append(f.removeWorktree, worktreePath)
	return nil
}

func (f *fakeGit) DeleteBranch(repoPath, branch string) error {
	f.deleteBranch = append(f.deleteBranch, branch)
	return nil
}

// MoveWorktree records the call and, like the real git, refuses relative
// paths — the trap migrate exists to avoid.
func (f *fakeGit) MoveWorktree(repoPath, from, to string) error {
	if !filepath.IsAbs(from) || !filepath.IsAbs(to) {
		return grinderr.NewSystem("refusing to move worktree: both paths must be absolute")
	}
	f.moveWorktree = append(f.moveWorktree, [2]string{from, to})
	return nil
}

// CommitAddDate returns the recorded add date for a path, or the zero time
// when none was recorded — the same "no adding commit" result the real
// implementation gives.
func (f *fakeGit) CommitAddDate(repoPath, branch, path string) (time.Time, error) {
	return f.addDates[path], nil
}

// LastCommitDate returns the branch's recorded commit time, or the zero
// time for a branch with no entry — mirroring the real implementation's
// "no commits" result.
func (f *fakeGit) LastCommitDate(repoPath, branch string) (time.Time, error) {
	return f.lastCommitDates[branch], nil
}

// runInWorkspace creates a workspace in a temp dir, chdirs into it, and
// returns a cleanup function. The fake git is returned so tests can pass it
// to NewRootCmd and assert on the recorded commits.
func runInWorkspace(t *testing.T) (*fakeGit, func()) {
	t.Helper()
	dir := t.TempDir()
	fake := &fakeGit{}
	if err := workspace.Init(fake, dir); err != nil {
		t.Fatalf("workspace.Init: %v", err)
	}
	// The fake git does not create the bare repo directory, but workspace
	// discovery needs it to exist on disk.
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}

	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	cleanup := func() {
		os.Chdir(oldDir)
	}
	return fake, cleanup
}

// execute runs the root command with the given git fake and args, returning
// stdout.
func execute(t *testing.T, fake *fakeGit, args ...string) (string, error) {
	t.Helper()
	return executeAt(t, fake, clock.Real{}, args...)
}

// executeAt runs the command tree at a specific instant. Anything the CLI
// derives from the clock — a journal filename, a task's due date, "today"
// in the dashboard — becomes an exact fact rather than whatever the day
// happens to be.
func executeAt(t *testing.T, fake *fakeGit, clk clock.Clock, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmdWithClock(fake, clk)
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

// captureStdout redirects os.Stdout to a temp file and returns a function
// that restores it and returns everything written. Needed for commands that
// print from the ideas package (prune) rather than through cobra.
func captureStdout(t *testing.T) func() string {
	t.Helper()
	old := os.Stdout
	tmp, err := os.CreateTemp("", "grind-stdout-*")
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = tmp
	return func() string {
		tmp.Close()
		os.Stdout = old
		data, err := os.ReadFile(tmp.Name())
		if err != nil {
			t.Fatal(err)
		}
		os.Remove(tmp.Name())
		return string(data)
	}
}

func TestNewIdeaCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	out, err := execute(t, fake, "new", "idea", "Test idea")
	if err != nil {
		t.Fatalf("new idea: %v", err)
	}
	if !strings.Contains(out, "Created idea: ideas/") {
		t.Errorf("output = %q", out)
	}

	// The idea file must exist in .main/ideas (ignoring .gitkeep).
	entries, err := os.ReadDir(filepath.Join(".main", "ideas"))
	if err != nil {
		t.Fatal(err)
	}
	var mdFiles []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			mdFiles = append(mdFiles, e.Name())
		}
	}
	if len(mdFiles) != 1 {
		t.Fatalf("ideas dir has %d .md files, want 1", len(mdFiles))
	}
	filename := mdFiles[0]

	if len(fake.commits) != 2 {
		t.Fatalf("commits = %d, want 2 (init + add idea)", len(fake.commits))
	}
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Add idea: Test idea" {
		t.Errorf("commit message = %q", last.message)
	}
	if len(last.paths) != 1 || last.paths[0] != "ideas/"+filename {
		t.Errorf("commit paths = %v", last.paths)
	}
}

func TestListIdeasCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "First idea"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "idea", "Second idea"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "list", "ideas")
	if err != nil {
		t.Fatal(err)
	}
	want := "0. First idea\n1. Second idea\n"
	if out != want {
		t.Errorf("list output = %q, want %q", out, want)
	}
}

func TestIdeasAliasCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "Aliased idea"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "ideas")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "0. Aliased idea") {
		t.Errorf("alias output = %q", out)
	}
}

func TestListIdeasEmptyState(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	out, err := execute(t, fake, "list", "ideas")
	if err != nil {
		t.Fatal(err)
	}
	want := "No ideas yet. Create one with: grind new idea \"Your idea\"\n"
	if out != want {
		t.Errorf("empty output = %q, want %q", out, want)
	}
}

func TestRejectIdeaCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "Doomed idea"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "reject", "idea", "0")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Rejected idea #0: Doomed idea") {
		t.Errorf("reject output = %q", out)
	}
	if !strings.Contains(out, "Renamed:") {
		t.Errorf("reject output missing rename line: %q", out)
	}

	// The last commit must be the reject commit with old+new paths.
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Reject idea: Doomed idea" {
		t.Errorf("last commit message = %q", last.message)
	}
	if len(last.paths) != 2 {
		t.Errorf("last commit paths = %v, want 2", last.paths)
	}
}

func TestPruneIdeasCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "Doomed idea"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "reject", "idea", "0"); err != nil {
		t.Fatal(err)
	}

	// ideas.Prune prints to os.Stdout, so capture it separately.
	readStdout := captureStdout(t)
	_, err := execute(t, fake, "prune", "ideas", "-y")
	if err != nil {
		t.Fatal(err)
	}
	out := readStdout()
	if !strings.Contains(out, "Pruned 1 rejected idea(s) and committed to main branch") {
		t.Errorf("prune output = %q", out)
	}

	// The rejected file must be gone (only .gitkeep may remain).
	entries, err := os.ReadDir(filepath.Join(".main", "ideas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			t.Errorf("ideas dir still has %q after prune", e.Name())
		}
	}

	last := fake.commits[len(fake.commits)-1]
	if last.message != "Prune 1 rejected idea(s)" {
		t.Errorf("last commit message = %q", last.message)
	}
}

func TestInitAlreadyExists(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".grind.repo.git"), 0o755); err != nil {
		t.Fatal(err)
	}
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldDir)

	_, err = execute(t, &fakeGit{}, "init")
	if err == nil {
		t.Fatal("expected error for existing workspace")
	}
	if !strings.Contains(err.Error(), "Already a grind workspace") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestParseIdeaNumber(t *testing.T) {
	n, err := parseIdeaNumber("3")
	if err != nil || n != 3 {
		t.Errorf("parseIdeaNumber(3) = %d, %v", n, err)
	}
	if _, err := parseIdeaNumber("abc"); err == nil {
		t.Error("expected error for non-numeric input")
	}
}

func TestVersionFlag(t *testing.T) {
	out, err := execute(t, &fakeGit{}, "--version")
	if err != nil {
		t.Fatal(err)
	}
	if out != "0.99.2\n" {
		t.Errorf("output = %q, want %q", out, "0.99.2\n")
	}
}

func TestNewProjectCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "new", "project", "my-blog", "0", "-t", "blog")
	if err != nil {
		t.Fatalf("new project: %v", err)
	}
	if !strings.Contains(out, "Created project: my-blog") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Branch: my-blog") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Worktree: my-blog/") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Next: work my-blog") {
		t.Errorf("output = %q", out)
	}
	if strings.Contains(out, "Remaining ideas:") {
		t.Errorf("output should not re-list ideas: %q", out)
	}

	// CreateBranch must have been called with the project name.
	if len(fake.createBranch) != 1 || fake.createBranch[0] != "my-blog" {
		t.Errorf("CreateBranch calls = %v", fake.createBranch)
	}

	// The last two commits must be the project creation commits.
	commits := fake.commits
	if len(commits) < 3 {
		t.Fatalf("commits = %d, want at least 3 (init + idea + 2 project)", len(commits))
	}
	c1 := commits[len(commits)-2]
	if c1.message != "Create project: my-blog" {
		t.Errorf("commit message = %q", c1.message)
	}
	if len(c1.paths) != 1 || c1.paths[0] != ".projects.json" {
		t.Errorf("commit paths = %v", c1.paths)
	}
	c2 := commits[len(commits)-1]
	if !strings.HasPrefix(c2.message, "Remove idea ") {
		t.Errorf("commit message = %q", c2.message)
	}
	if len(c2.paths) != 1 || !strings.HasPrefix(c2.paths[0], "ideas/") {
		t.Errorf("commit paths = %v", c2.paths)
	}

	// The idea file must be gone from .main/ideas.
	entries, err := os.ReadDir(filepath.Join(".main", "ideas"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			t.Errorf("ideas dir still has %q after promotion", e.Name())
		}
	}

	// The project worktree must contain the .idea seed with the FULL idea
	// content, committed on the project branch.
	ideaFile, err := os.ReadFile(filepath.Join("my-blog", ".idea"))
	if err != nil {
		t.Fatalf("read .idea: %v", err)
	}
	if string(ideaFile) != "# My Blog\n" {
		t.Errorf(".idea content = %q, want %q", string(ideaFile), "# My Blog\n")
	}
	seed := commits[len(commits)-3]
	if filepath.Base(seed.worktree) != "my-blog" {
		t.Errorf("seed commit worktree = %q", seed.worktree)
	}
	if seed.message != "Add idea: My Blog" {
		t.Errorf("seed commit message = %q", seed.message)
	}

	// The .projects.json idea value is the H1, not the full content.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := projects.Projects["my-blog"].Idea; got != "My Blog" {
		t.Errorf("project idea value = %q, want %q", got, "My Blog")
	}
}

func TestNewProjectNoType(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0"); err != nil {
		t.Fatal(err)
	}

	// The project entry must have an empty type.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry, exists := projects.Projects["my-blog"]
	if !exists {
		t.Fatal("project not found")
	}
	if entry.Type != "" {
		t.Errorf("Type = %q, want empty", entry.Type)
	}
}

func TestNewProjectLongTypeFlag(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0", "--type", "blog"); err != nil {
		t.Fatal(err)
	}

	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	entry, exists := projects.Projects["my-blog"]
	if !exists {
		t.Fatal("project not found")
	}
	if entry.Type != "blog" {
		t.Errorf("Type = %q, want blog", entry.Type)
	}
}

func TestListProjectsEmptyTypeRendersDash(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "list", "projects")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "—") {
		t.Errorf("output = %q, want em-dash for empty type", out)
	}
}

func TestShowEmptyTypeRendersDash(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "show", "my-blog")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Type:    —") {
		t.Errorf("output = %q, want em-dash for empty type", out)
	}
}

func TestListProjectsCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0", "-t", "blog"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "list", "projects")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Project") || !strings.Contains(out, "Type") || !strings.Contains(out, "Created") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "my-blog") || !strings.Contains(out, "blog") {
		t.Errorf("output = %q", out)
	}
}

func TestListProjectsEmptyState(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	out, err := execute(t, fake, "list", "projects")
	if err != nil {
		t.Fatal(err)
	}
	want := "No projects yet. Create one with: grind new project \"name\" <idea-number>\n"
	if out != want {
		t.Errorf("output = %q, want %q", out, want)
	}
}

func TestProjectsAliasCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "projects")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "my-blog") {
		t.Errorf("output = %q", out)
	}
}

func TestShowCommand(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0", "-t", "blog"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "show", "my-blog")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Name:    my-blog") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Type:    blog") {
		t.Errorf("output = %q", out)
	}
	// grind bills in USD only, so the rate line always carries the symbol
	// rather than a configurable code.
	if !strings.Contains(out, "Rate:    $150/hr (quarter-hour)") {
		t.Errorf("output = %q", out)
	}
	// The idea value is the H1 header, so show prints the title, not the
	// full idea content (which lives in the project's .idea file).
	if !strings.Contains(out, "My Blog") {
		t.Errorf("output = %q", out)
	}
}

func TestShowUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "show", "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Project 'nope' not found.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectDirtyProjectsFile(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	fake.dirtyPaths = map[string]bool{".projects.json": true}

	_, err := execute(t, fake, "new", "project", "my-blog", "0")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "You have uncommitted changes in .projects.json.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectDirtyIdeaFileStillWorks(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	// A dirty idea file (e.g. from `edit idea`) must not block promotion.
	entries, err := os.ReadDir(filepath.Join(".main", "ideas"))
	if err != nil {
		t.Fatal(err)
	}
	var filename string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".md") {
			filename = e.Name()
		}
	}
	if filename == "" {
		t.Fatal("no idea file found")
	}
	fake.dirtyPaths = map[string]bool{"ideas/" + filename: true}

	out, err := execute(t, fake, "new", "project", "my-blog", "0", "-t", "blog")
	if err != nil {
		t.Fatalf("new project with dirty idea file: %v", err)
	}
	if !strings.Contains(out, "Created project: my-blog") {
		t.Errorf("output = %q", out)
	}
}

func TestNewProjectBadIdeaNumber(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "new", "project", "my-blog", "abc")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Idea must be a number") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectIdeaNotFound(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "new", "project", "my-blog", "5")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Idea #5 not found.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectExistingProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", "my-blog", "0"); err != nil {
		t.Fatal(err)
	}
	// Create another idea so there is something to promote.
	if _, err := execute(t, fake, "new", "idea", "Another"); err != nil {
		t.Fatal(err)
	}

	_, err := execute(t, fake, "new", "project", "my-blog", "0")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Project 'my-blog' already exists.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectUnknownType(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	_, err := execute(t, fake, "new", "project", "my-blog", "0", "-t", "nonsense")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Invalid type: nonsense.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestNewProjectNotInWorkspace(t *testing.T) {
	dir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldDir)

	_, err = execute(t, &fakeGit{}, "new", "project", "my-blog", "0")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Not in a grind workspace.") {
		t.Errorf("error = %q", err.Error())
	}
}

// captureStderr redirects os.Stderr to a pipe and returns a function that
// restores it and returns everything written. Needed for commands that print
// warnings directly to stderr (save's best-effort push warning).
func captureStderr(t *testing.T) func() string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	return func() string {
		w.Close()
		os.Stderr = old
		var buf bytes.Buffer
		if _, err := io.Copy(&buf, r); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
}

// recordingEditor writes a script that appends its arguments to logFile and
// sets $EDITOR to it, so tests can verify which path the editor received.
func recordingEditor(t *testing.T) string {
	t.Helper()
	logFile := filepath.Join(t.TempDir(), "editor-args.txt")
	script := filepath.Join(t.TempDir(), "editor.sh")
	content := "#!/bin/sh\necho \"$@\" >> " + logFile + "\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)
	return logFile
}

// createProject promotes the first idea into a project named name.
func createProject(t *testing.T, fake *fakeGit, name string) {
	t.Helper()
	if _, err := execute(t, fake, "new", "idea", "My Blog"); err != nil {
		t.Fatal(err)
	}
	if _, err := execute(t, fake, "new", "project", name, "0", "-t", "blog"); err != nil {
		t.Fatal(err)
	}
}

func TestEditProjectOpensEditorWithoutSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	logFile := recordingEditor(t)
	if _, err := execute(t, fake, "edit", "my-blog"); err != nil {
		t.Fatalf("edit my-blog: %v", err)
	}

	// The editor must have been called with the project worktree path.
	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	wantPath := filepath.Join(cwd, "my-blog")
	if strings.TrimSpace(string(data)) != wantPath {
		t.Errorf("editor arg = %q, want %q", strings.TrimSpace(string(data)), wantPath)
	}

	// No session may be started and nothing may be committed.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(projects.Projects["my-blog"].Sessions) != 0 {
		t.Error("edit must not start a session")
	}
	for _, c := range fake.commits {
		if strings.Contains(c.message, "Start session") {
			t.Errorf("unexpected commit: %q", c.message)
		}
	}
}

func TestEditUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "edit", "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "Project 'nope' not found." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestEditIdeaCommandStillWorks(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	if _, err := execute(t, fake, "new", "idea", "My Idea"); err != nil {
		t.Fatal(err)
	}

	logFile := recordingEditor(t)
	if _, err := execute(t, fake, "edit", "idea", "0"); err != nil {
		t.Fatalf("edit idea 0: %v", err)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), ".main/ideas/") {
		t.Errorf("editor arg = %q, want an idea file path", strings.TrimSpace(string(data)))
	}
}

func TestWorkCommandStartAndContinue(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	t.Setenv("EDITOR", "true")

	out, err := execute(t, fake, "work", "my-blog")
	if err != nil {
		t.Fatalf("work my-blog: %v", err)
	}
	if !strings.Contains(out, "Started work session on 'my-blog'") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Time started:") {
		t.Errorf("output = %q", out)
	}

	// .projects.json must have one active session.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := projects.Projects["my-blog"].Sessions
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	if sessions[0].End != nil {
		t.Error("session should be active")
	}

	// The last commit must be the start-session commit.
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Start session on my-blog" {
		t.Errorf("last commit = %q", last.message)
	}

	// Running work again continues the session without a second one.
	out, err = execute(t, fake, "work", "my-blog")
	if err != nil {
		t.Fatalf("work my-blog (second): %v", err)
	}
	if !strings.Contains(out, "Continuing session on 'my-blog'") {
		t.Errorf("output = %q", out)
	}

	projects, err = config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(projects.Projects["my-blog"].Sessions) != 1 {
		t.Errorf("sessions = %d, want still 1", len(projects.Projects["my-blog"].Sessions))
	}
}

func TestWorkCommandOpensEditorOnProjectWorktree(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	logFile := recordingEditor(t)
	if _, err := execute(t, fake, "work", "my-blog"); err != nil {
		t.Fatalf("work my-blog: %v", err)
	}

	data, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatal(err)
	}
	cwd, _ := os.Getwd()
	wantPath := filepath.Join(cwd, "my-blog")
	if strings.TrimSpace(string(data)) != wantPath {
		t.Errorf("editor arg = %q, want %q", strings.TrimSpace(string(data)), wantPath)
	}
}

func TestWorkCommandUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "work", "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestSaveCommandHappyPath(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	t.Setenv("EDITOR", "true")

	if _, err := execute(t, fake, "work", "my-blog"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "save", "my-blog")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	if !strings.Contains(out, "Stopped work session on 'my-blog'") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Duration:") {
		t.Errorf("output = %q", out)
	}

	// The session must be ended in .projects.json.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	session := projects.Projects["my-blog"].Sessions[0]
	if session.End == nil {
		t.Error("session still active after save")
	}

	// The last commit must be the save-session commit.
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Save session on my-blog" {
		t.Errorf("last commit = %q", last.message)
	}
}

func TestSaveCommandBackfillActiveSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	t.Setenv("EDITOR", "true")

	if _, err := execute(t, fake, "work", "my-blog"); err != nil {
		t.Fatal(err)
	}

	out, err := execute(t, fake, "save", "my-blog", "-t", "8h")
	if err != nil {
		t.Fatalf("save my-blog -t 8h: %v", err)
	}
	if !strings.Contains(out, "Stopped work session on 'my-blog'") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Duration: 8.00 hours (8.00 hours rounded)") {
		t.Errorf("output = %q", out)
	}

	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	session := projects.Projects["my-blog"].Sessions[0]
	if session.End == nil {
		t.Fatal("session still active")
	}
	wantEnd := session.Start.Add(8 * time.Hour)
	if !session.End.Equal(wantEnd) {
		t.Errorf("End = %v, want %v", session.End, wantEnd)
	}
	if session.Duration != 8*3600 {
		t.Errorf("Duration = %d, want %d", session.Duration, 8*3600)
	}
}

func TestSaveCommandBackfillNoSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := execute(t, fake, "save", "my-blog", "-t", "8h")
	if err != nil {
		t.Fatalf("save my-blog -t 8h: %v", err)
	}
	if !strings.Contains(out, "Backfilled 8h on 'my-blog'") {
		t.Errorf("output = %q", out)
	}
	if !strings.Contains(out, "Duration: 8.00 hours (8.00 hours rounded)") {
		t.Errorf("output = %q", out)
	}

	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	sessions := projects.Projects["my-blog"].Sessions
	if len(sessions) != 1 {
		t.Fatalf("sessions = %d, want 1", len(sessions))
	}
	if sessions[0].End == nil {
		t.Fatal("backfilled session should be ended")
	}
	if sessions[0].Duration != 8*3600 {
		t.Errorf("Duration = %d, want %d", sessions[0].Duration, 8*3600)
	}
}

func TestSaveCommandInvalidDuration(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	_, err := execute(t, fake, "save", "my-blog", "-t", "banana")
	if err == nil {
		t.Fatal("expected error")
	}
	want := "Backfill time must be a positive duration (e.g. 5, 5h, 1h30m, 90m). Got 'banana'."
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}

func TestSaveCommandUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "save", "nope")
	if err == nil {
		t.Fatal("expected error")
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestSaveCommandNoActiveSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := execute(t, fake, "save", "my-blog")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	if !strings.Contains(out, "No active session on 'my-blog'.") {
		t.Errorf("output = %q", out)
	}

	// No save-session commit should have happened.
	for _, c := range fake.commits {
		if strings.Contains(c.message, "Save session") {
			t.Errorf("unexpected commit: %q", c.message)
		}
	}
}

func TestSaveCommandCommitsDirtyWorktree(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	// No session and no -m: the worktree's status text is the message.
	fake.statusShort = " M chapter-3.md\n?? notes.md"

	out, err := execute(t, fake, "save", "my-blog")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}

	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != fake.statusShort {
		t.Errorf("CommitAll message = %q, want the status text %q",
			fake.commitAll[0].message, fake.statusShort)
	}
	if !strings.Contains(out, "Commit message:\n"+fake.statusShort) {
		t.Errorf("output = %q, want the status message echoed", out)
	}
}

func TestSaveCommandNeverPushes(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"

	if _, err := execute(t, fake, "save", "my-blog"); err != nil {
		t.Fatalf("save my-blog: %v", err)
	}

	// Save is local-only: committing is its job, pushing is `grind push`'s.
	if fake.pushAll != 0 {
		t.Errorf("PushAll calls = %d, want 0", fake.pushAll)
	}
}

func TestSaveCommandNoArgsDirtyMain(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	// No -m: the dirty .main's status text is the commit message.
	fake.statusShort = " M journal/2026-12-05.md"

	out, err := execute(t, fake, "save")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !strings.Contains(out, "Saved workspace changes.") {
		t.Errorf("output = %q", out)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != fake.statusShort {
		t.Errorf("CommitAll message = %q, want the status text %q",
			fake.commitAll[0].message, fake.statusShort)
	}
	if !strings.Contains(out, "Commit message:\n"+fake.statusShort) {
		t.Errorf("output = %q, want the status message echoed", out)
	}
}

func TestSaveCommandNoArgsCleanMain(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	out, err := execute(t, fake, "save")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !strings.Contains(out, "Nothing to save.") {
		t.Errorf("output = %q", out)
	}
	if len(fake.commitAll) != 0 {
		t.Errorf("CommitAll calls = %d, want 0", len(fake.commitAll))
	}
}

func TestSaveCommandNoArgsNotInWorkspace(t *testing.T) {
	dir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldDir)

	_, err = execute(t, &fakeGit{}, "save")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "Not in a grind workspace.") {
		t.Errorf("error = %q", err.Error())
	}
}

func TestSaveCommandProjectMessageFlag(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	// The worktree is dirty, but -m must win over the status text.
	fake.statusShort = " M chapter-3.md"

	out, err := execute(t, fake, "save", "my-blog", "-m", "Add chapter 3")
	if err != nil {
		t.Fatalf("save my-blog -m: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != "Add chapter 3" {
		t.Errorf("CommitAll message = %q, want %q", fake.commitAll[0].message, "Add chapter 3")
	}
	if !strings.Contains(out, "Commit message:\nAdd chapter 3") {
		t.Errorf("output = %q, want the message echoed", out)
	}
}

func TestSaveCommandProjectStatusMessage(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	status := " M chapter-3.md\n?? notes.md"
	fake.statusShort = status

	out, err := execute(t, fake, "save", "my-blog")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != status {
		t.Errorf("CommitAll message = %q, want the status text %q", fake.commitAll[0].message, status)
	}
	if !strings.Contains(out, "Commit message:\n"+status) {
		t.Errorf("output = %q, want the status text echoed", out)
	}
}

func TestSaveCommandBlankMessageFallsBackToStatus(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.statusShort = " M chapter-3.md"

	out, err := execute(t, fake, "save", "my-blog", "-m", "   ")
	if err != nil {
		t.Fatalf("save my-blog -m '   ': %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	// A whitespace-only message is indistinguishable from no message.
	if fake.commitAll[0].message != fake.statusShort {
		t.Errorf("CommitAll message = %q, want the status text %q",
			fake.commitAll[0].message, fake.statusShort)
	}
	if !strings.Contains(out, "Commit message:\n"+fake.statusShort) {
		t.Errorf("output = %q, want the status text echoed", out)
	}
}

func TestSaveCommandRepeatedMessageFlagLastWins(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.statusShort = " M chapter-3.md"

	if _, err := execute(t, fake, "save", "my-blog", "-m", "first", "-m", "second"); err != nil {
		t.Fatalf("save my-blog -m first -m second: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	// pflag overwrites a string flag on each occurrence; the last value wins.
	if fake.commitAll[0].message != "second" {
		t.Errorf("CommitAll message = %q, want %q", fake.commitAll[0].message, "second")
	}
}

func TestSaveCommandWorkspaceMessageFlag(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.statusShort = " M journal/2026-12-05.md"

	out, err := execute(t, fake, "save", "-m", "Journal edits")
	if err != nil {
		t.Fatalf("save -m: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != "Journal edits" {
		t.Errorf("CommitAll message = %q, want %q", fake.commitAll[0].message, "Journal edits")
	}
	cwd, _ := os.Getwd()
	if want := filepath.Join(cwd, ".main"); fake.commitAll[0].worktree != want {
		t.Errorf("CommitAll worktree = %q, want .main %q", fake.commitAll[0].worktree, want)
	}
	if !strings.Contains(out, "Saved workspace changes.") {
		t.Errorf("output = %q, want the saved line", out)
	}
	if !strings.Contains(out, "Commit message:\nJournal edits") {
		t.Errorf("output = %q, want the message echoed", out)
	}
}

func TestSaveCommandWorkspaceStatusMessage(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	status := " M journal/2026-12-05.md"
	fake.statusShort = status

	out, err := execute(t, fake, "save")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != status {
		t.Errorf("CommitAll message = %q, want the status text %q", fake.commitAll[0].message, status)
	}
	if !strings.Contains(out, "Commit message:\n"+status) {
		t.Errorf("output = %q, want the status text echoed", out)
	}
}

func TestSaveCommandCleanProjectNoSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	// The clean-worktree signal is empty status output.
	fake.statusShort = ""

	out, err := execute(t, fake, "save", "my-blog", "-m", "unused")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	if len(fake.commitAll) != 0 {
		t.Errorf("CommitAll calls = %d, want 0", len(fake.commitAll))
	}
	if !strings.Contains(out, "No active session on 'my-blog'.") {
		t.Errorf("output = %q, want the no-session line", out)
	}
	if !strings.Contains(out, "Nothing to commit on 'my-blog'.") {
		t.Errorf("output = %q, want the no-op line", out)
	}
	// A no-op must not print a commit-message block.
	if strings.Contains(out, "Commit message:") {
		t.Errorf("output = %q, must not echo a message when nothing committed", out)
	}
}

func TestSaveCommandCleanProjectActiveSession(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	t.Setenv("EDITOR", "true")
	if _, err := execute(t, fake, "work", "my-blog"); err != nil {
		t.Fatal(err)
	}
	fake.statusShort = ""

	out, err := execute(t, fake, "save", "my-blog", "-m", "unused")
	if err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	// The session still ends and its state commit still happens...
	if !strings.Contains(out, "Stopped work session on 'my-blog'") {
		t.Errorf("output = %q, want the session block", out)
	}
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Save session on my-blog" {
		t.Errorf("last state commit = %q, want %q", last.message, "Save session on my-blog")
	}
	// ...but a clean worktree commits nothing.
	if len(fake.commitAll) != 0 {
		t.Errorf("CommitAll calls = %d, want 0", len(fake.commitAll))
	}
	if !strings.Contains(out, "Nothing to commit on 'my-blog'.") {
		t.Errorf("output = %q, want the no-op line", out)
	}
}

func TestSaveCommandCleanWorkspace(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.statusShort = ""

	out, err := execute(t, fake, "save")
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !strings.Contains(out, "Nothing to save.") {
		t.Errorf("output = %q", out)
	}
	if len(fake.commitAll) != 0 {
		t.Errorf("CommitAll calls = %d, want 0", len(fake.commitAll))
	}
	if strings.Contains(out, "Commit message:") {
		t.Errorf("output = %q, must not echo a message when nothing committed", out)
	}
}

func TestSaveCommandBackfillWithMessage(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.statusShort = " M chapter-3.md"

	out, err := execute(t, fake, "save", "my-blog", "-t", "8h", "-m", "Backfilled writing")
	if err != nil {
		t.Fatalf("save my-blog -t 8h -m: %v", err)
	}
	if !strings.Contains(out, "Backfilled 8h on 'my-blog'") {
		t.Errorf("output = %q, want the backfill block", out)
	}
	// The state commit keeps its own message; -m never reaches it.
	last := fake.commits[len(fake.commits)-1]
	if last.message != "Save session on my-blog" {
		t.Errorf("state commit = %q, want %q", last.message, "Save session on my-blog")
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != "Backfilled writing" {
		t.Errorf("CommitAll message = %q", fake.commitAll[0].message)
	}
}

func TestSaveCommandStateCommitBeforeWorktreeCommit(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	t.Setenv("EDITOR", "true")
	if _, err := execute(t, fake, "work", "my-blog"); err != nil {
		t.Fatal(err)
	}
	fake.statusShort = " M chapter-3.md"

	if _, err := execute(t, fake, "save", "my-blog", "-m", "Add chapter 3"); err != nil {
		t.Fatalf("save my-blog: %v", err)
	}

	// The session is saved to .projects.json first, then the worktree is
	// committed — a failed worktree commit must still leave the session
	// recorded.
	var stateIdx, worktreeIdx = -1, -1
	for i, entry := range fake.sequence {
		switch entry {
		case "commit:Save session on my-blog":
			stateIdx = i
		case "commitAll:Add chapter 3":
			worktreeIdx = i
		}
	}
	if stateIdx == -1 || worktreeIdx == -1 {
		t.Fatalf("sequence = %v, want both the state and worktree commits", fake.sequence)
	}
	if stateIdx > worktreeIdx {
		t.Errorf("state commit at %d came after worktree commit at %d", stateIdx, worktreeIdx)
	}
}

func TestSaveCommandHelpListsMessageFlag(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	out, err := execute(t, fake, "save", "--help")
	if err != nil {
		t.Fatalf("save --help: %v", err)
	}
	if !strings.Contains(out, "-m, --message") {
		t.Errorf("help output = %q, want -m, --message", out)
	}
}

func TestSaveCommandMultiLineMessage(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.statusShort = " M chapter-3.md"

	message := "Add chapter 3\nFix the ending"
	out, err := execute(t, fake, "save", "my-blog", "-m", message)
	if err != nil {
		t.Fatalf("save my-blog -m multiline: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	if fake.commitAll[0].message != message {
		t.Errorf("CommitAll message = %q, want %q", fake.commitAll[0].message, message)
	}
	// A multi-line message continues unindented on the following lines.
	if !strings.Contains(out, "Commit message:\n"+message) {
		t.Errorf("output = %q, want the multi-line message echoed", out)
	}
}

func TestSaveCommandStatusPreservesLeadingSpace(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	// The leading space is the two-column status code; trimming it would
	// silently corrupt the commit message.
	fake.statusShort = " M file.md"

	if _, err := execute(t, fake, "save", "my-blog"); err != nil {
		t.Fatalf("save my-blog: %v", err)
	}
	if len(fake.commitAll) != 1 {
		t.Fatalf("CommitAll calls = %d, want 1", len(fake.commitAll))
	}
	got := fake.commitAll[0].message
	if !strings.HasPrefix(got, " M") {
		t.Errorf("CommitAll message = %q, want it to begin with %q", got, " M")
	}
	if strings.HasSuffix(got, "\n") {
		t.Errorf("CommitAll message = %q, must have no trailing newline", got)
	}
}

func TestSaveCommandMessageFlagRequiresValue(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	_, err := execute(t, fake, "save", "my-blog", "-m")
	if err == nil {
		t.Fatal("save -m with no value: expected an error")
	}
	// A missing flag value is the user's mistake: exit 1, not cobra's 99.
	if code := grinderr.ExitCode(err); code != 1 {
		t.Errorf("exit code = %d, want 1 (error: %v)", code, err)
	}
}

func TestPullCommandHappyPath(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"
	fake.remoteBranches = []string{"main", "my-blog"}
	fake.isAncestor = map[string]bool{
		"main|origin/main":       true,
		"origin/main|main":       false,
		"my-blog|origin/my-blog": true,
		"origin/my-blog|my-blog": false,
	}

	out, err := execute(t, fake, "pull")
	if err != nil {
		t.Fatalf("pull: %v", err)
	}
	if fake.fetchAll != 1 {
		t.Errorf("FetchAll calls = %d, want 1", fake.fetchAll)
	}
	if !strings.Contains(out, "Fast-forwarded 2 branch(es): main, my-blog") {
		t.Errorf("output = %q", out)
	}
}

func TestPullCommandDirtyMain(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.remoteURL = "git@example.com:repo.git"
	fake.hasChanges = true

	_, err := execute(t, fake, "pull")
	if err == nil {
		t.Fatal("pull with dirty .main: expected error")
	}
	if !strings.Contains(err.Error(), "You have uncommitted changes in .main. Run 'grind save' before pulling.") {
		t.Errorf("error = %q", err.Error())
	}
	if fake.fetchAll != 0 {
		t.Errorf("FetchAll calls = %d, want 0 (fail before fetch)", fake.fetchAll)
	}
}

func TestPullCommandNoRemote(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "pull")
	if err == nil {
		t.Fatal("pull without a remote: expected error")
	}
	if !strings.Contains(err.Error(), "No remote configured") {
		t.Errorf("error = %q", err.Error())
	}
	if fake.fetchAll != 0 {
		t.Errorf("FetchAll calls = %d, want 0", fake.fetchAll)
	}
}

func TestPushCommandNoRemote(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "push")
	if err == nil {
		t.Fatal("push without a remote: expected error")
	}
	if !strings.Contains(err.Error(), "No remote configured") {
		t.Errorf("error = %q, want no-remote message", err.Error())
	}
	if fake.pushAll != 0 {
		t.Errorf("PushAll calls = %d, want 0", fake.pushAll)
	}
	if len(fake.pushBranch) != 0 {
		t.Errorf("PushBranch calls = %v, want 0", fake.pushBranch)
	}
}

func TestPushCommandHappyPath(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"

	out, err := execute(t, fake, "push")
	if err != nil {
		t.Fatalf("push: %v", err)
	}
	if len(fake.pushBranch) != 1 || fake.pushBranch[0] != "main" {
		t.Errorf("PushBranch calls = %v, want [main]", fake.pushBranch)
	}
	if fake.pushAll != 0 {
		t.Errorf("PushAll calls = %d, want 0", fake.pushAll)
	}
	if !strings.Contains(out, "Pushed main to origin.") {
		t.Errorf("output = %q", out)
	}
}

func TestPushCommandProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"

	out, err := execute(t, fake, "push", "my-blog")
	if err != nil {
		t.Fatalf("push my-blog: %v", err)
	}
	if len(fake.pushBranch) != 1 || fake.pushBranch[0] != "my-blog" {
		t.Errorf("PushBranch calls = %v, want [my-blog]", fake.pushBranch)
	}
	if fake.pushAll != 0 {
		t.Errorf("PushAll calls = %d, want 0", fake.pushAll)
	}
	if !strings.Contains(out, "Pushed my-blog to origin.") {
		t.Errorf("output = %q", out)
	}
}

func TestPushCommandAll(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"

	out, err := execute(t, fake, "push", "all")
	if err != nil {
		t.Fatalf("push all: %v", err)
	}
	if fake.pushAll != 1 {
		t.Errorf("PushAll calls = %d, want 1", fake.pushAll)
	}
	if len(fake.pushBranch) != 0 {
		t.Errorf("PushBranch calls = %v, want 0", fake.pushBranch)
	}
	if !strings.Contains(out, "Pushed all branches to origin.") {
		t.Errorf("output = %q", out)
	}
}

func TestPushCommandDirtyMain(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.remoteURL = "git@example.com:repo.git"
	fake.hasChanges = true

	_, err := execute(t, fake, "push")
	if err == nil {
		t.Fatal("push with dirty .main: expected error")
	}
	if !strings.Contains(err.Error(), "You have uncommitted changes in .main. Run 'grind save' to commit them.") {
		t.Errorf("error = %q", err.Error())
	}
	if len(fake.pushBranch) != 0 {
		t.Errorf("PushBranch calls = %v, want 0", fake.pushBranch)
	}
}

func TestPushCommandDirtyProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	fake.remoteURL = "git@example.com:repo.git"
	fake.hasChanges = true

	_, err := execute(t, fake, "push", "my-blog")
	if err == nil {
		t.Fatal("push my-blog with dirty worktree: expected error")
	}
	if !strings.Contains(err.Error(), "You have uncommitted changes in my-blog/. Run 'grind save my-blog' to commit them.") {
		t.Errorf("error = %q", err.Error())
	}
	if len(fake.pushBranch) != 0 {
		t.Errorf("PushBranch calls = %v, want 0", fake.pushBranch)
	}
}

func TestPushCommandUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.remoteURL = "git@example.com:repo.git"

	_, err := execute(t, fake, "push", "nope")
	if err == nil {
		t.Fatal("push nope: expected error")
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestPushCommandFailureIsUserError(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	fake.remoteURL = "git@example.com:repo.git"
	fake.pushErr = &git.PushError{
		Stderr: "fatal: unable to access",
		Err:    errors.New("push failed"),
	}

	_, err := execute(t, fake, "push")
	if err == nil {
		t.Fatal("push with failing remote: expected error")
	}
	// A failed push is what the user asked for, so it is a real user error
	// (exit 1) carrying git's stderr — not a silent warning.
	var user *grinderr.User
	if !errors.As(err, &user) {
		t.Fatalf("error = %T, want *grinderr.User", err)
	}
	if !strings.Contains(err.Error(), "fatal: unable to access") {
		t.Errorf("error = %q, want git's stderr", err.Error())
	}
}

// executeWithIn runs the root command with the given git fake, stdin, and
// args, returning stdout. Needed for commands that prompt (publish/cancel).
func executeWithIn(t *testing.T, fake *fakeGit, in io.Reader, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmd(fake)
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	root.SetIn(in)
	root.SetArgs(args)
	err := root.Execute()
	return buf.String(), err
}

func TestPublishCommandHappyPath(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := execute(t, fake, "publish", "my-blog", "-y")
	if err != nil {
		t.Fatalf("publish my-blog -y: %v", err)
	}
	if !strings.Contains(out, "Published project 'my-blog'.") {
		t.Errorf("output = %q", out)
	}

	// The merge must have run.
	if len(fake.mergeBranch) != 1 || fake.mergeBranch[0] != "my-blog" {
		t.Errorf("MergeBranch calls = %v", fake.mergeBranch)
	}

	// The entry must be marked published.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := projects.Projects["my-blog"].Status; got != "published" {
		t.Errorf("Status = %q, want published", got)
	}

	// -y means full cleanup: worktree then branch.
	if len(fake.removeWorktree) != 1 || filepath.Base(fake.removeWorktree[0]) != "my-blog" {
		t.Errorf("RemoveWorktree calls = %v", fake.removeWorktree)
	}
	if len(fake.deleteBranch) != 1 || fake.deleteBranch[0] != "my-blog" {
		t.Errorf("DeleteBranch calls = %v", fake.deleteBranch)
	}
}

func TestPublishCommandPromptKeepBoth(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := executeWithIn(t, fake, strings.NewReader("n\n"), "publish", "my-blog")
	if err != nil {
		t.Fatalf("publish my-blog: %v", err)
	}
	if !strings.Contains(out, "Delete worktree and/or branch for 'my-blog'? [w/x/n] ") {
		t.Errorf("output missing prompt: %q", out)
	}
	if !strings.Contains(out, "Published project 'my-blog'.") {
		t.Errorf("output = %q", out)
	}
	// n keeps both the worktree and the branch.
	if len(fake.removeWorktree) != 0 || len(fake.deleteBranch) != 0 {
		t.Errorf("cleanup calls = remove:%v delete:%v, want none", fake.removeWorktree, fake.deleteBranch)
	}
}

func TestPublishCommandPromptInvalidThenValid(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	// "z" is invalid, so the prompt repeats; "x" then deletes both.
	out, err := executeWithIn(t, fake, strings.NewReader("z\nx\n"), "publish", "my-blog")
	if err != nil {
		t.Fatalf("publish my-blog: %v", err)
	}
	if strings.Count(out, "Delete worktree and/or branch") != 2 {
		t.Errorf("prompt shown %d times, want 2:\n%s", strings.Count(out, "Delete worktree and/or branch"), out)
	}
	if len(fake.removeWorktree) != 1 || len(fake.deleteBranch) != 1 {
		t.Errorf("cleanup calls = remove:%v delete:%v, want both once", fake.removeWorktree, fake.deleteBranch)
	}
}

func TestPublishCommandPromptEOFDefaultsToKeep(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	// EOF (empty reader) defaults to n: nothing is deleted.
	out, err := executeWithIn(t, fake, strings.NewReader(""), "publish", "my-blog")
	if err != nil {
		t.Fatalf("publish my-blog: %v", err)
	}
	if !strings.Contains(out, "Published project 'my-blog'.") {
		t.Errorf("output = %q", out)
	}
	if len(fake.removeWorktree) != 0 || len(fake.deleteBranch) != 0 {
		t.Errorf("cleanup calls = remove:%v delete:%v, want none", fake.removeWorktree, fake.deleteBranch)
	}
}

func TestPublishCommandDirtyMain(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	mainAbs, err := filepath.Abs(".main")
	if err != nil {
		t.Fatal(err)
	}
	fake.dirtyWorktrees = map[string]bool{mainAbs: true}

	_, err = execute(t, fake, "publish", "my-blog", "-y")
	if err == nil {
		t.Fatal("publish with dirty .main: expected error")
	}
	if err.Error() != "Main worktree has uncommitted changes. Run 'grind save' to commit them." {
		t.Errorf("error = %q", err.Error())
	}
	if len(fake.mergeBranch) != 0 {
		t.Errorf("MergeBranch calls = %v, want 0", fake.mergeBranch)
	}
}

func TestPublishCommandDirtyProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	projAbs, err := filepath.Abs("my-blog")
	if err != nil {
		t.Fatal(err)
	}
	fake.dirtyWorktrees = map[string]bool{projAbs: true}

	_, err = execute(t, fake, "publish", "my-blog", "-y")
	if err == nil {
		t.Fatal("publish with dirty project worktree: expected error")
	}
	if err.Error() != "Project 'my-blog' has uncommitted changes. Run 'grind save my-blog' to commit them." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestPublishCommandUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "publish", "nope", "-y")
	if err == nil {
		t.Fatal("publish nope: expected error")
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestPublishCommandMissingWorktree(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	if err := os.RemoveAll("my-blog"); err != nil {
		t.Fatal(err)
	}

	_, err := execute(t, fake, "publish", "my-blog", "-y")
	if err == nil {
		t.Fatal("publish with missing worktree: expected error")
	}
	if err.Error() != "Project worktree 'my-blog' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestCancelCommandHappyPath(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := execute(t, fake, "cancel", "my-blog", "-y")
	if err != nil {
		t.Fatalf("cancel my-blog -y: %v", err)
	}
	if !strings.Contains(out, "Project 'my-blog' cancelled.") {
		t.Errorf("output = %q", out)
	}

	// The entry must be marked canceled.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := projects.Projects["my-blog"].Status; got != "canceled" {
		t.Errorf("Status = %q, want canceled", got)
	}

	// -y means full cleanup: worktree then branch.
	if len(fake.removeWorktree) != 1 || filepath.Base(fake.removeWorktree[0]) != "my-blog" {
		t.Errorf("RemoveWorktree calls = %v", fake.removeWorktree)
	}
	if len(fake.deleteBranch) != 1 || fake.deleteBranch[0] != "my-blog" {
		t.Errorf("DeleteBranch calls = %v", fake.deleteBranch)
	}
}

func TestCancelCommandCancelsOpenTasks(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	if _, err := execute(t, fake, "new", "task", "my-blog", "write intro"); err != nil {
		t.Fatal(err)
	}

	if _, err := execute(t, fake, "cancel", "my-blog", "-y"); err != nil {
		t.Fatalf("cancel my-blog -y: %v", err)
	}

	// The open task must be marked canceled, not deleted — the entry is a
	// record of what was planned.
	projects, err := config.ReadProjects(filepath.Join(".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	tasks := projects.Projects["my-blog"].Tasks
	if len(tasks) != 1 {
		t.Fatalf("tasks = %d, want 1 (cancel marks, never deletes)", len(tasks))
	}
	if !tasks[0].Canceled {
		t.Errorf("task Canceled = false, want true")
	}
}

func TestCancelCommandPromptWorktreeOnly(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := executeWithIn(t, fake, strings.NewReader("w\n"), "cancel", "my-blog")
	if err != nil {
		t.Fatalf("cancel my-blog: %v", err)
	}
	if !strings.Contains(out, "Delete worktree and/or branch for 'my-blog'? [w/x/n] ") {
		t.Errorf("output missing prompt: %q", out)
	}
	if !strings.Contains(out, "Project 'my-blog' cancelled.") {
		t.Errorf("output = %q", out)
	}
	// w removes the worktree but keeps the branch.
	if len(fake.removeWorktree) != 1 {
		t.Errorf("RemoveWorktree calls = %v, want 1", fake.removeWorktree)
	}
	if len(fake.deleteBranch) != 0 {
		t.Errorf("DeleteBranch calls = %v, want 0", fake.deleteBranch)
	}
}

func TestCancelCommandInsideWorktree(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	// Stand inside the project worktree: cancel must refuse BEFORE the
	// prompt, so no input is consumed.
	if err := os.Chdir("my-blog"); err != nil {
		t.Fatal(err)
	}
	_, err := executeWithIn(t, fake, strings.NewReader("x\n"), "cancel", "my-blog")
	if err == nil {
		t.Fatal("cancel from inside worktree: expected error")
	}
	if err.Error() != "You are inside this project's worktree. Run 'grind cancel my-blog' from the workspace root." {
		t.Errorf("error = %q", err.Error())
	}
	// No cleanup and no state change.
	if len(fake.removeWorktree) != 0 || len(fake.deleteBranch) != 0 {
		t.Errorf("cleanup calls = remove:%v delete:%v, want none", fake.removeWorktree, fake.deleteBranch)
	}
	projects, err := config.ReadProjects(filepath.Join("..", ".main", ".projects.json"))
	if err != nil {
		t.Fatal(err)
	}
	if got := projects.Projects["my-blog"].Status; got != "" {
		t.Errorf("Status = %q, want empty (not canceled)", got)
	}
}

func TestCancelCommandUnknownProject(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()

	_, err := execute(t, fake, "cancel", "nope", "-y")
	if err == nil {
		t.Fatal("cancel nope: expected error")
	}
	if err.Error() != "Project 'nope' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestCancelCommandMissingWorktree(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")
	if err := os.RemoveAll("my-blog"); err != nil {
		t.Fatal(err)
	}

	_, err := execute(t, fake, "cancel", "my-blog", "-y")
	if err == nil {
		t.Fatal("cancel with missing worktree: expected error")
	}
	if err.Error() != "Project worktree 'my-blog' does not exist." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestPublishCommandPromptWorktreeOnly(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := executeWithIn(t, fake, strings.NewReader("w\n"), "publish", "my-blog")
	if err != nil {
		t.Fatalf("publish my-blog: %v", err)
	}
	if !strings.Contains(out, "Published project 'my-blog'.") {
		t.Errorf("output = %q", out)
	}
	// w removes the worktree but keeps the branch.
	if len(fake.removeWorktree) != 1 {
		t.Errorf("RemoveWorktree calls = %v, want 1", fake.removeWorktree)
	}
	if len(fake.deleteBranch) != 0 {
		t.Errorf("DeleteBranch calls = %v, want 0", fake.deleteBranch)
	}
}

func TestCancelCommandPromptKeepBoth(t *testing.T) {
	fake, cleanup := runInWorkspace(t)
	defer cleanup()
	createProject(t, fake, "my-blog")

	out, err := executeWithIn(t, fake, strings.NewReader("n\n"), "cancel", "my-blog")
	if err != nil {
		t.Fatalf("cancel my-blog: %v", err)
	}
	if !strings.Contains(out, "Project 'my-blog' cancelled.") {
		t.Errorf("output = %q", out)
	}
	// n keeps both the worktree and the branch.
	if len(fake.removeWorktree) != 0 || len(fake.deleteBranch) != 0 {
		t.Errorf("cleanup calls = remove:%v delete:%v, want none", fake.removeWorktree, fake.deleteBranch)
	}
}

func TestPublishCommandNotInWorkspace(t *testing.T) {
	// Run from a temp dir that is not inside a grind workspace.
	dir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldDir)

	_, err = execute(t, &fakeGit{}, "publish", "my-blog", "-y")
	if err == nil {
		t.Fatal("publish outside workspace: expected error")
	}
	if err.Error() != "Not in a grind workspace." {
		t.Errorf("error = %q", err.Error())
	}
}

func TestCancelCommandNotInWorkspace(t *testing.T) {
	dir := t.TempDir()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(oldDir)

	_, err = execute(t, &fakeGit{}, "cancel", "my-blog", "-y")
	if err == nil {
		t.Fatal("cancel outside workspace: expected error")
	}
	if err.Error() != "Not in a grind workspace." {
		t.Errorf("error = %q", err.Error())
	}
}

// Ensure the git package is linked in tests that reference the interface.
var _ git.Git = (*fakeGit)(nil)
