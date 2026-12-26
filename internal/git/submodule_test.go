package git

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// allowFileProtocol lets `git submodule` clone from the local paths these
// tests use; git refuses the file transport for submodules by default.
var allowFileProtocol = []string{"-c", "protocol.file.allow=always"}

// testIdentity gives commits made inside cloned submodule repositories an
// author, since those clones carry no user config of their own.
var testIdentity = []string{"-c", "user.name=Test", "-c", "user.email=test@test.com"}

func gitArgs(prefix []string, args ...string) []string {
	return append(append([]string{}, prefix...), args...)
}

// initPublishedRepo creates a repository with one commit pushed to a bare
// origin and returns the bare origin's path, which serves as the URL other
// repositories add it by.
func initPublishedRepo(t *testing.T, base, name string) string {
	t.Helper()
	bare := filepath.Join(base, name+".git")
	work := filepath.Join(base, name)
	runGit(t, base, "-c", "init.defaultBranch=main", "init", "--bare", bare)
	runGit(t, base, "-c", "init.defaultBranch=main", "init", work)
	runGit(t, work, gitArgs(testIdentity, "commit", "--allow-empty", "-m", name+" init")...)
	runGit(t, work, "remote", "add", "origin", bare)
	runGit(t, work, "push", "-u", "origin", "main")
	return bare
}

// submoduleFixture is a superproject that records a published submodule, and
// a linked worktree of it with that submodule initialized: the shape a rig
// worktree takes once its submodules are checked out.
type submoduleFixture struct {
	repo     string // the superproject's main working tree
	worktree string // linked worktree with the submodule initialized
	sub      string // the submodule's checkout inside the worktree
	modules  string // the worktree's modules directory
}

func newSubmoduleFixture(t *testing.T) submoduleFixture {
	t.Helper()
	base := t.TempDir()
	subURL := initPublishedRepo(t, base, "sub")

	repo := initTestRepo(t)
	runGit(t, repo, gitArgs(allowFileProtocol, "submodule", "add", subURL, "sub")...)
	runGit(t, repo, "commit", "-m", "add submodule")

	wt := filepath.Join(base, "wt")
	runGit(t, repo, "worktree", "add", "-b", "wt-branch", wt)
	runGit(t, wt, gitArgs(allowFileProtocol, "submodule", "update", "--init", "--recursive")...)

	gitDir := filepath.Join(repo, ".git", "worktrees", "wt")
	return submoduleFixture{
		repo:     repo,
		worktree: wt,
		sub:      filepath.Join(wt, "sub"),
		modules:  filepath.Join(gitDir, "modules"),
	}
}

func mustSubmoduleState(t *testing.T, dir string) SubmoduleState {
	t.Helper()
	state, err := New(dir).SubmoduleStateResult()
	if err != nil {
		t.Fatalf("SubmoduleStateResult(%s): %v", dir, err)
	}
	return state
}

func TestSubmoduleStateResult_NoSubmodules(t *testing.T) {
	repo := initTestRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	runGit(t, repo, "worktree", "add", "-b", "plain", wt)

	state := mustSubmoduleState(t, wt)
	if state.Present || len(state.AtRisk) != 0 {
		t.Errorf("SubmoduleStateResult() = %+v, want no submodules and nothing at risk", state)
	}
}

func TestSubmoduleStateResult_PublishedSubmoduleIsPresentButSafe(t *testing.T) {
	fx := newSubmoduleFixture(t)
	if _, err := os.Stat(filepath.Join(fx.modules, "sub", "HEAD")); err != nil {
		t.Fatalf("fixture precondition: submodule repository not absorbed under %s: %v", fx.modules, err)
	}

	state := mustSubmoduleState(t, fx.worktree)
	if !state.Present {
		t.Error("Present = false, want true for a worktree with an initialized submodule")
	}
	if len(state.AtRisk) != 0 {
		t.Errorf("AtRisk = %v, want none: the submodule's HEAD is on its origin", state.AtRisk)
	}
}

func TestSubmoduleStateResult_UnpushedCommitOnHEADIsAtRisk(t *testing.T) {
	fx := newSubmoduleFixture(t)
	runGit(t, fx.sub, gitArgs(testIdentity, "commit", "--allow-empty", "-m", "local only")...)

	state := mustSubmoduleState(t, fx.worktree)
	if want := []string{"sub"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v", state.AtRisk, want)
	}
}

func TestSubmoduleStateResult_UnpushedLocalBranchIsAtRisk(t *testing.T) {
	fx := newSubmoduleFixture(t)
	runGit(t, fx.sub, "checkout", "-b", "side")
	runGit(t, fx.sub, gitArgs(testIdentity, "commit", "--allow-empty", "-m", "side work")...)
	runGit(t, fx.sub, "checkout", "--detach", "origin/main")

	state := mustSubmoduleState(t, fx.worktree)
	if want := []string{"sub"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v: a local branch dies with the repository that holds it", state.AtRisk, want)
	}
}

// Reported in review of gastownhall/gascity#10153 by kyoto-bonsai.
func TestSubmoduleStateResult_TagOnlyCommitIsAtRisk(t *testing.T) {
	fx := newSubmoduleFixture(t)
	runGit(t, fx.sub, gitArgs(testIdentity, "commit", "--allow-empty", "-m", "tagged only")...)
	runGit(t, fx.sub, "tag", "keep-me")
	runGit(t, fx.sub, "checkout", "--detach", "HEAD~1")

	state := mustSubmoduleState(t, fx.worktree)
	if want := []string{"sub"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v: the tag and its commit die with the repository that holds them", state.AtRisk, want)
	}
}

func TestSubmoduleStateResult_StashIsAtRisk(t *testing.T) {
	fx := newSubmoduleFixture(t)
	if err := os.WriteFile(filepath.Join(fx.sub, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, fx.sub, "add", "wip.txt")
	runGit(t, fx.sub, gitArgs(testIdentity, "stash")...)

	state := mustSubmoduleState(t, fx.worktree)
	if want := []string{"sub"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v", state.AtRisk, want)
	}
}

func TestSubmoduleStateResult_NestedSubmoduleIsInspected(t *testing.T) {
	base := t.TempDir()
	nestedURL := initPublishedRepo(t, base, "nested")
	outerURL := initPublishedRepo(t, base, "outer")
	outerWork := filepath.Join(base, "outer")
	runGit(t, outerWork, gitArgs(allowFileProtocol, "submodule", "add", nestedURL, "nested")...)
	runGit(t, outerWork, gitArgs(testIdentity, "commit", "-m", "add nested")...)
	runGit(t, outerWork, "push", "origin", "main")

	repo := initTestRepo(t)
	runGit(t, repo, gitArgs(allowFileProtocol, "submodule", "add", outerURL, "outer")...)
	runGit(t, repo, "commit", "-m", "add outer")
	wt := filepath.Join(base, "wt")
	runGit(t, repo, "worktree", "add", "-b", "wt-branch", wt)
	runGit(t, wt, gitArgs(allowFileProtocol, "submodule", "update", "--init", "--recursive")...)

	if state := mustSubmoduleState(t, wt); len(state.AtRisk) != 0 {
		t.Fatalf("AtRisk = %v before any local work, want none", state.AtRisk)
	}

	runGit(t, filepath.Join(wt, "outer", "nested"), gitArgs(testIdentity, "commit", "--allow-empty", "-m", "nested local")...)
	state := mustSubmoduleState(t, wt)
	if want := []string{"outer/modules/nested"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v", state.AtRisk, want)
	}
}

// A deinitialized submodule has no checkout, so `git submodule foreach` skips
// it, but its repository stays under modules/ and is deleted with the
// worktree all the same.
func TestSubmoduleStateResult_DeinitializedSubmoduleRepositoryIsInspected(t *testing.T) {
	fx := newSubmoduleFixture(t)
	runGit(t, fx.sub, gitArgs(testIdentity, "commit", "--allow-empty", "-m", "local only")...)
	runGit(t, fx.worktree, "submodule", "deinit", "--force", "sub")

	state := mustSubmoduleState(t, fx.worktree)
	if !state.Present {
		t.Error("Present = false, want true: the repository is still under modules/")
	}
	if want := []string{"sub"}; !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v", state.AtRisk, want)
	}
}

// A submodule whose .git is a directory inside the checkout lives outside
// modules/, and only `git submodule foreach` finds it.
func TestSubmoduleStateResult_NonAbsorbedSubmoduleIsInspected(t *testing.T) {
	base := t.TempDir()
	subURL := initPublishedRepo(t, base, "sub")
	repo := initTestRepo(t)
	runGit(t, repo, gitArgs(allowFileProtocol, "submodule", "add", subURL, "sub")...)
	runGit(t, repo, "commit", "-m", "add submodule")
	wt := filepath.Join(base, "wt")
	runGit(t, repo, "worktree", "add", "-b", "wt-branch", wt)
	// Clone straight into the submodule path, the way a submodule checked out
	// by hand (or by an old git) keeps its own .git directory.
	if err := os.Remove(filepath.Join(wt, "sub")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	runGit(t, wt, "clone", subURL, "sub")
	runGit(t, wt, "submodule", "init")
	runGit(t, filepath.Join(wt, "sub"), gitArgs(testIdentity, "commit", "--allow-empty", "-m", "local only")...)

	state := mustSubmoduleState(t, wt)
	if !state.Present {
		t.Error("Present = false, want true")
	}
	want := []string{filepath.Join(wt, "sub", ".git")}
	resolved, err := filepath.EvalSymlinks(want[0])
	if err == nil {
		want[0] = resolved
	}
	if !reflect.DeepEqual(state.AtRisk, want) {
		t.Errorf("AtRisk = %v, want %v", state.AtRisk, want)
	}
}

func TestSubmoduleStateResult_ReturnsProbeErrorOutsideRepo(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	if _, err := New(dir).SubmoduleStateResult(); err == nil {
		t.Fatal("SubmoduleStateResult() error = nil, want probe error")
	}
}

// A repository under modules/ that git cannot read must fail the probe rather
// than read as holding nothing.
func TestSubmoduleStateResult_ReturnsProbeErrorForUnreadableRepository(t *testing.T) {
	fx := newSubmoduleFixture(t)
	if err := os.WriteFile(filepath.Join(fx.modules, "sub", "HEAD"), []byte("garbage\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(fx.worktree).SubmoduleStateResult(); err == nil {
		t.Fatal("SubmoduleStateResult() error = nil, want probe error for a corrupt submodule repository")
	}
}

// git's removal refusal is what SubmoduleState.Present predicts; pin that the
// prediction matches git's behaviour for the layout the probe reports.
func TestWorktreeRemove_SubmoduleNeedsForce(t *testing.T) {
	fx := newSubmoduleFixture(t)
	g := New(fx.repo)

	if err := g.WorktreeRemove(fx.worktree, false); err == nil {
		t.Fatal("WorktreeRemove(force=false) succeeded on a worktree with a submodule; git is expected to refuse")
	}
	if err := g.WorktreeRemove(fx.worktree, true); err != nil {
		t.Fatalf("WorktreeRemove(force=true): %v", err)
	}
	if _, err := os.Stat(fx.modules); !os.IsNotExist(err) {
		t.Errorf("submodule repositories under %s survived the removal (stat err = %v)", fx.modules, err)
	}
}

func TestHasUncommittedWork_DirtySubmoduleHiddenByIgnoreConfig(t *testing.T) {
	fx := newSubmoduleFixture(t)
	if err := os.WriteFile(filepath.Join(fx.sub, "wip.txt"), []byte("wip"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, fx.worktree, "config", "submodule.sub.ignore", "all")
	if out := runGit(t, fx.worktree, "status", "--porcelain"); out != "" {
		t.Fatalf("fixture precondition: plain status should hide the submodule, got %q", out)
	}

	if !New(fx.worktree).HasUncommittedWork() {
		t.Error("HasUncommittedWork() = false, want true: removal would delete the submodule's untracked file")
	}
}
