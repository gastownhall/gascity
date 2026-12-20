package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// addSubmoduleToReapRig publishes a small repository next to the rig and
// records it in the rig as submodule "sub", pushing that commit so worktrees
// branched from it hold nothing unreachable.
func addSubmoduleToReapRig(t *testing.T, rigRoot string) {
	t.Helper()
	base := filepath.Dir(rigRoot)
	subBare := filepath.Join(base, "sub.git")
	subWork := filepath.Join(base, "sub-src")
	mustGit(t, "", "-c", "init.defaultBranch=main", "init", "--bare", subBare)
	mustGit(t, "", "-c", "init.defaultBranch=main", "init", subWork)
	mustGit(t, subWork, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "sub init")
	mustGit(t, subWork, "remote", "add", "origin", subBare)
	mustGit(t, subWork, "push", "-u", "origin", "main")

	mustGit(t, rigRoot, "-c", "protocol.file.allow=always", "submodule", "add", subBare, "sub")
	mustGit(t, rigRoot, "-c", "commit.gpgsign=false", "commit", "-m", "add submodule")
	mustGit(t, rigRoot, "push", "origin", "main")
}

// addClosedSubmoduleWorktree adds a closed bead's worktree to a rig that has
// a submodule, and checks the submodule out in it the way agent worktree
// setup does, which absorbs the submodule's repository into the worktree's
// private git dir.
func addClosedSubmoduleWorktree(t *testing.T, rigRoot, cityPath, beadID string) string {
	t.Helper()
	wt := addClosedWorktree(t, rigRoot, cityPath, "builder", beadID)
	mustGit(t, wt, "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive")
	return wt
}

func worktreeModulesDir(t *testing.T, wt string) string {
	t.Helper()
	gitFile, err := os.ReadFile(filepath.Join(wt, ".git"))
	if err != nil {
		t.Fatalf("read %s/.git: %v", wt, err)
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(string(gitFile), "gitdir:"))
	return filepath.Join(gitDir, "modules")
}

// TestReapClosedBeadWorktrees_ReapsWorktreeWithPublishedSubmodule is the
// regression test for worktrees that own submodules never being reaped: git
// refuses `git worktree remove` for them without --force, so the reaper
// logged the same failure on every tick and the trees accumulated forever.
// Once the submodule gate proves the submodule holds nothing a remote lacks,
// the tree must be removed, submodule repositories included.
func TestReapClosedBeadWorktrees_ReapsWorktreeWithPublishedSubmodule(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	addSubmoduleToReapRig(t, rigRoot)
	wt := addClosedSubmoduleWorktree(t, rigRoot, cityPath, "ga-subok1")
	modules := worktreeModulesDir(t, wt)
	if _, err := os.Stat(filepath.Join(modules, "sub", "HEAD")); err != nil {
		t.Fatalf("fixture precondition: submodule repository not under %s: %v", modules, err)
	}

	store := beads.NewMemStoreFrom(1, []beads.Bead{{ID: "ga-subok1", Status: "closed"}}, nil)
	injectLiveness(t, liveWorktreeState{scanned: true})

	var stderr bytes.Buffer
	report := reapClosedBeadWorktrees(cityPath, reapTestConfig(rigRoot), map[string]beads.Store{reapTestRigName: store}, nil, false, events.Discard, nil, &stderr)

	if len(report.Reaped) != 1 || report.Reaped[0].BeadID != "ga-subok1" {
		t.Fatalf("Reaped = %+v, want exactly ga-subok1\nProtected: %+v\nstderr:\n%s", report.Reaped, report.Protected, stderr.String())
	}
	if strings.Contains(stderr.String(), "cannot be moved or removed") {
		t.Errorf("stderr reports git's submodule refusal:\n%s", stderr.String())
	}
	if _, err := os.Stat(wt); !os.IsNotExist(err) {
		t.Errorf("worktree %s still on disk after reap (stat err = %v)", wt, err)
	}
	if _, err := os.Stat(modules); !os.IsNotExist(err) {
		t.Errorf("submodule repositories %s still on disk after reap (stat err = %v)", modules, err)
	}
}

// TestReapClosedBeadWorktrees_ProtectsWorktreeWithUnpushedSubmoduleCommit pins
// the safety half: forcing the removal deletes the submodule's repository, so
// a commit only that repository holds must keep the whole tree.
func TestReapClosedBeadWorktrees_ProtectsWorktreeWithUnpushedSubmoduleCommit(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	addSubmoduleToReapRig(t, rigRoot)
	wt := addClosedSubmoduleWorktree(t, rigRoot, cityPath, "ga-subrisk1")
	mustGit(t, filepath.Join(wt, "sub"), "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "submodule work")
	// Record the new submodule commit in the superproject's branch too, so
	// the superproject gate sees a clean tree and only the submodule gate
	// stands between this commit and deletion.
	mustGit(t, wt, "add", "sub")
	mustGit(t, wt, "-c", "commit.gpgsign=false", "commit", "-m", "bump submodule")
	mustGit(t, wt, "push", "origin", "HEAD")

	store := beads.NewMemStoreFrom(1, []beads.Bead{{ID: "ga-subrisk1", Status: "closed"}}, nil)
	injectLiveness(t, liveWorktreeState{scanned: true})

	var stderr bytes.Buffer
	report := reapClosedBeadWorktrees(cityPath, reapTestConfig(rigRoot), map[string]beads.Store{reapTestRigName: store}, nil, false, events.Discard, nil, &stderr)

	if len(report.Reaped) != 0 {
		t.Fatalf("Reaped = %+v, want 0: the submodule holds a commit no remote has", report.Reaped)
	}
	if len(report.Protected) != 1 {
		t.Fatalf("Protected = %+v, want exactly 1 entry\nstderr:\n%s", report.Protected, stderr.String())
	}
	if reason := report.Protected[0].Reason; !strings.Contains(reason, "unsafe submodule state") || !strings.Contains(reason, "sub") {
		t.Errorf("Reason = %q, want it to name the unsafe submodule", reason)
	}
	if _, err := os.Stat(filepath.Join(wt, "sub")); err != nil {
		t.Errorf("protected worktree's submodule was removed: %v", err)
	}
}

// TestReapClosedBeadWorktrees_DryRunLeavesSubmoduleWorktree pins that the
// forced removal stays behind the dry-run switch like every other removal.
func TestReapClosedBeadWorktrees_DryRunLeavesSubmoduleWorktree(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	addSubmoduleToReapRig(t, rigRoot)
	wt := addClosedSubmoduleWorktree(t, rigRoot, cityPath, "ga-subdry1")

	store := beads.NewMemStoreFrom(1, []beads.Bead{{ID: "ga-subdry1", Status: "closed"}}, nil)
	injectLiveness(t, liveWorktreeState{scanned: true})

	var stderr bytes.Buffer
	report := reapClosedBeadWorktrees(cityPath, reapTestConfig(rigRoot), map[string]beads.Store{reapTestRigName: store}, nil, true, events.Discard, nil, &stderr)

	if len(report.Reaped) != 1 {
		t.Fatalf("Reaped = %+v, want the dry run to report ga-subdry1 as reapable\nstderr:\n%s", report.Reaped, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(wt, "sub", ".git")); err != nil {
		t.Errorf("dry run removed the worktree or its submodule: %v", err)
	}
}
