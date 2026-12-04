package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/git"
)

// addOutOfRootWorktree registers a detached worktree of rigRoot's repo at
// path, checked out at origin/main (so it is clean and fully published) and
// backdated past the freshness quarantine. path lies outside the city's
// .gc/worktrees/<rig>/ root, the layout the core formulas use for
// $AGENT_HOME/worktrees/<bead>.
func addOutOfRootWorktree(t *testing.T, rigRoot, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir worktree parent: %v", err)
	}
	mustGit(t, rigRoot, "worktree", "add", "--detach", path, "origin/main")
	backdateWorktreeGitFile(t, path, 24*time.Hour)
	return path
}

// protectedFor returns the report's protections of path, matched canonically.
func protectedFor(report reapReport, path string) []reapDecision {
	want := canonicalTestPath(path)
	var out []reapDecision
	for _, d := range report.Protected {
		if canonicalTestPath(d.Path) == want {
			out = append(out, d)
		}
	}
	return out
}

// assertKeptAndProtected fails unless path is still on disk, was protected
// exactly once in report with a reason accepted by wantReason, and has had
// exactly one reap_skipped event recorded, carrying that reason.
func assertKeptAndProtected(t *testing.T, report reapReport, fake *events.Fake, path string, wantReason func(string) bool, stderr string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("worktree %s removed or unstattable: %v\nstderr:\n%s", path, err, stderr)
	}
	for _, d := range report.Reaped {
		if canonicalTestPath(d.Path) == canonicalTestPath(path) {
			t.Fatalf("Reaped lists %s: %+v", path, d)
		}
	}
	got := protectedFor(report, path)
	if len(got) != 1 || !wantReason(got[0].Reason) {
		t.Fatalf("Protected for %s = %+v, want one decision with the expected reason\nstderr:\n%s", path, got, stderr)
	}
	reasons := skipReasonsFor(t, fake, path)
	if len(reasons) != 1 {
		t.Fatalf("reap_skipped reasons for %s = %q, want exactly one event", path, reasons)
	}
	for _, r := range reasons {
		if !wantReason(r) {
			t.Fatalf("reap_skipped reason for %s = %q, want the protection reason", path, r)
		}
	}
}

func reasonIs(want string) func(string) bool {
	return func(got string) bool { return got == want }
}

// writeHiddenUntrackedWork writes an untracked file into wt and sets
// status.showUntrackedFiles=no in the repository's shared config, which every
// linked worktree reads, so a plain git status, and git's own clean check in a
// non-force git worktree remove, see wt as clean.
func writeHiddenUntrackedWork(t *testing.T, wt string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("unsaved\n"), 0o644); err != nil {
		t.Fatalf("write wip: %v", err)
	}
	mustGit(t, wt, "config", "status.showUntrackedFiles", "no")
	if out, err := git.New(wt).StatusPorcelainCtx(context.Background()); err != nil || out != "" {
		t.Fatalf("plain git status = %q, %v; want it empty: status.showUntrackedFiles=no must hide the file", out, err)
	}
}

// corruptWorktreeIndex overwrites wt's index with bytes git cannot read, so git
// status fails in wt while the reaper's reachability probe, which reads only
// refs and objects, still succeeds.
func corruptWorktreeIndex(t *testing.T, wt string) {
	t.Helper()
	pointer, err := os.ReadFile(filepath.Join(wt, ".git"))
	if err != nil {
		t.Fatalf("read worktree .git pointer: %v", err)
	}
	adminDir, ok := strings.CutPrefix(strings.TrimSpace(string(pointer)), "gitdir: ")
	if !ok {
		t.Fatalf("worktree .git pointer = %q, want a gitdir: line", pointer)
	}
	if !filepath.IsAbs(adminDir) {
		adminDir = filepath.Join(wt, adminDir)
	}
	if err := os.WriteFile(filepath.Join(adminDir, "index"), []byte("not an index\n"), 0o644); err != nil {
		t.Fatalf("corrupt worktree index: %v", err)
	}
	if _, err := git.New(wt).StatusPorcelainCtx(context.Background()); err == nil {
		t.Fatal("git status succeeded on a corrupt index, want it to fail")
	}
	if _, err := git.New(wt).HasUnreachableCommitsResult(); err != nil {
		t.Fatalf("reachability probe failed on a corrupt index: %v, want only git status to fail", err)
	}
}

// TestReapClosedBeadWorktrees_ReapsLegacyWorkDirOutsideGcRoot covers the core
// formulas' layout: a worktree at <rigRoot>/worktrees/<bead>, recorded in the
// closed bead's legacy work_dir, is outside .gc/worktrees/<rig>/ and was never
// a reap candidate. It is now reaped when clean and idle, and otherwise kept
// with the existing gate's reason, also when the repository's
// status.showUntrackedFiles=no hides its untracked work from git status, or
// when git status fails in it.
func TestReapClosedBeadWorktrees_ReapsLegacyWorkDirOutsideGcRoot(t *testing.T) {
	cases := []struct {
		name       string
		prepare    func(t *testing.T, wt string) liveWorktreeState
		wantReaped bool
		wantReason func(string) bool
	}{
		{
			name:       "clean and idle is removed",
			prepare:    func(*testing.T, string) liveWorktreeState { return liveWorktreeState{scanned: true} },
			wantReaped: true,
		},
		{
			name: "dirty is protected by the git gate",
			prepare: func(t *testing.T, wt string) liveWorktreeState {
				if err := os.WriteFile(filepath.Join(wt, "wip.txt"), []byte("unsaved\n"), 0o644); err != nil {
					t.Fatalf("write wip: %v", err)
				}
				return liveWorktreeState{scanned: true}
			},
			wantReason: reasonIs("unsafe git state: uncommitted=true unreachable=false"),
		},
		{
			name: "untracked work the repository hides from status is protected by the git gate",
			prepare: func(t *testing.T, wt string) liveWorktreeState {
				writeHiddenUntrackedWork(t, wt)
				return liveWorktreeState{scanned: true}
			},
			wantReason: reasonIs("unsafe git state: uncommitted=true unreachable=false"),
		},
		{
			name: "a failed status probe is protected by the git gate",
			prepare: func(t *testing.T, wt string) liveWorktreeState {
				corruptWorktreeIndex(t, wt)
				return liveWorktreeState{scanned: true}
			},
			wantReason: func(r string) bool {
				return strings.HasPrefix(r, "git probe failed (failing closed): getting status: ")
			},
		},
		{
			name: "live is protected by the liveness gate",
			prepare: func(_ *testing.T, wt string) liveWorktreeState {
				return liveWorktreeState{scanned: true, cwds: []string{canonicalTestPath(wt)}}
			},
			wantReason: func(r string) bool { return strings.HasPrefix(r, "live: ") },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, rigRoot := initReapRig(t)
			wt := addOutOfRootWorktree(t, rigRoot, filepath.Join(rigRoot, "worktrees", "ga-legacy1"))
			store := beads.NewMemStoreFrom(1, []beads.Bead{{
				ID: "ga-legacy1", Status: "closed", Metadata: map[string]string{"work_dir": wt},
			}}, nil)
			injectLiveness(t, tc.prepare(t, wt))
			fake := events.NewFake()

			var stderr bytes.Buffer
			report := reapClosedBeadWorktrees(cityPath, reapTestConfig(rigRoot), map[string]beads.Store{reapTestRigName: store}, nil, false, fake, newReapSkipTracker(), &stderr)

			if !tc.wantReaped {
				assertKeptAndProtected(t, report, fake, wt, tc.wantReason, stderr.String())
				return
			}
			if len(report.Reaped) != 1 || report.Reaped[0].BeadID != "ga-legacy1" {
				t.Fatalf("Reaped = %+v, want exactly ga-legacy1\nProtected = %+v\nstderr:\n%s", report.Reaped, report.Protected, stderr.String())
			}
			if _, err := os.Stat(wt); !os.IsNotExist(err) {
				t.Fatalf("worktree %s still present after reap (stat err=%v)", wt, err)
			}
		})
	}
}

// TestReapClosedBeadWorktrees_ProtectsUnattributedOutOfRootWorktree: a
// registered worktree outside .gc/worktrees/<rig>/ whose name carries no bead
// ID is never touched, is reported as protected on every pass, and surfaces a
// single unattributed event rather than staying invisible. The rig's main
// checkout, also a registered worktree, stays silent.
func TestReapClosedBeadWorktrees_ProtectsUnattributedOutOfRootWorktree(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	foreign := addOutOfRootWorktree(t, rigRoot, filepath.Join(t.TempDir(), ".claude", "worktrees", "some-session"))
	store := beads.NewMemStoreFrom(1, nil, nil)
	cfg := reapTestConfig(rigRoot)
	injectLiveness(t, liveWorktreeState{scanned: true})
	fake := events.NewFake()
	skips := newReapSkipTracker()

	for pass := 1; pass <= 2; pass++ {
		var stderr bytes.Buffer
		report := reapClosedBeadWorktrees(cityPath, cfg, map[string]beads.Store{reapTestRigName: store}, nil, false, fake, skips, &stderr)
		assertKeptAndProtected(t, report, fake, foreign, reasonIs("unattributed"), stderr.String())
		if len(report.Protected) != 1 || report.Protected[0].BeadID != "" {
			t.Fatalf("pass %d: Protected = %+v, want only the unattributed tree, with no bead", pass, report.Protected)
		}
	}
}

// TestReapClosedBeadWorktrees_OutOfRootNeedsOwnershipProof: outside
// .gc/worktrees/<rig>/, a leaf naming a closed bead never authorizes removal
// by itself. The bead's gc.work_dir, work_dir or gc.salvage_work_dir must
// name the path; otherwise the tree is kept as ownership unproven. Ownership
// only admits the tree to the remaining gates: a tree only its salvage work dir
// names is still kept when it holds untracked work the repository's status
// settings hide. A bead the store cannot return is kept as lookup failed, and
// an open bead's tree is left alone without a report, as in-root.
func TestReapClosedBeadWorktrees_OutOfRootNeedsOwnershipProof(t *testing.T) {
	const beadID = "ga-own001"
	cases := []struct {
		name       string
		bead       func(wt string) *beads.Bead
		prepare    func(t *testing.T, wt string) // nil: the tree stays clean
		wantReaped bool
		wantReason string // "" with !wantReaped: neither reaped nor reported
	}{
		{
			name:       "closed bead naming no work dir",
			bead:       func(string) *beads.Bead { return &beads.Bead{ID: beadID, Status: "closed"} },
			wantReason: "ownership unproven",
		},
		{
			name: "closed bead naming another work dir",
			bead: func(wt string) *beads.Bead {
				return &beads.Bead{ID: beadID, Status: "closed", Metadata: map[string]string{
					"gc.work_dir": filepath.Join(filepath.Dir(wt), "elsewhere"),
				}}
			},
			wantReason: "ownership unproven",
		},
		{
			name:       "bead missing from the store",
			bead:       func(string) *beads.Bead { return nil },
			wantReason: "lookup failed",
		},
		{
			name: "closed bead whose salvage work dir names the tree",
			bead: func(wt string) *beads.Bead {
				return &beads.Bead{ID: beadID, Status: "closed", Metadata: map[string]string{"gc.salvage_work_dir": wt}}
			},
			wantReaped: true,
		},
		{
			name: "closed bead whose salvage work dir names a tree holding hidden untracked work",
			bead: func(wt string) *beads.Bead {
				return &beads.Bead{ID: beadID, Status: "closed", Metadata: map[string]string{"gc.salvage_work_dir": wt}}
			},
			prepare:    writeHiddenUntrackedWork,
			wantReason: "unsafe git state: uncommitted=true unreachable=false",
		},
		{
			name: "open bead naming the tree",
			bead: func(wt string) *beads.Bead {
				return &beads.Bead{ID: beadID, Status: "open", Metadata: map[string]string{"work_dir": wt}}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath, rigRoot := initReapRig(t)
			wt := addOutOfRootWorktree(t, rigRoot, filepath.Join(t.TempDir(), "agent", "worktrees", beadID))
			if tc.prepare != nil {
				tc.prepare(t, wt)
			}
			var seed []beads.Bead
			if b := tc.bead(wt); b != nil {
				seed = append(seed, *b)
			}
			store := beads.NewMemStoreFrom(1, seed, nil)
			injectLiveness(t, liveWorktreeState{scanned: true})
			fake := events.NewFake()

			var stderr bytes.Buffer
			report := reapClosedBeadWorktrees(cityPath, reapTestConfig(rigRoot), map[string]beads.Store{reapTestRigName: store}, nil, false, fake, newReapSkipTracker(), &stderr)

			switch {
			case tc.wantReaped:
				if len(report.Reaped) != 1 || report.Reaped[0].BeadID != beadID {
					t.Fatalf("Reaped = %+v, want exactly %s\nProtected = %+v\nstderr:\n%s", report.Reaped, beadID, report.Protected, stderr.String())
				}
				if _, err := os.Stat(wt); !os.IsNotExist(err) {
					t.Fatalf("worktree %s still present after reap (stat err=%v)", wt, err)
				}
			case tc.wantReason != "":
				assertKeptAndProtected(t, report, fake, wt, reasonIs(tc.wantReason), stderr.String())
				if got := protectedFor(report, wt)[0].BeadID; got != beadID {
					t.Fatalf("protected BeadID = %q, want %q", got, beadID)
				}
			default:
				if len(report.Reaped) != 0 || len(report.Protected) != 0 || len(skipReasonsFor(t, fake, wt)) != 0 {
					t.Fatalf("open bead's tree was acted on or reported: Reaped=%+v Protected=%+v", report.Reaped, report.Protected)
				}
				if _, err := os.Stat(wt); err != nil {
					t.Fatalf("worktree %s removed or unstattable: %v", wt, err)
				}
			}
		})
	}
}

// TestReapClosedBeadWorktrees_ProtectsOutOfRootWorktreeOfForeignStore: a
// worktree registered in this rig's repo whose leaf names a bead of another
// rig, whose repository is a different one, cannot be judged from this rig's
// store, so it is never removed, even when that rig's bead names it. It is
// reported as foreign store, once across passes.
func TestReapClosedBeadWorktrees_ProtectsOutOfRootWorktreeOfForeignStore(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	otherRoot := filepath.Join(t.TempDir(), "other")
	mustGit(t, "", "-c", "init.defaultBranch=main", "init", otherRoot)
	wt := addOutOfRootWorktree(t, rigRoot, filepath.Join(t.TempDir(), "agent", "worktrees", "ob-frn001"))
	cfg := reapTestConfig(rigRoot)
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "orig", Path: otherRoot, Prefix: "ob"})
	stores := map[string]beads.Store{
		reapTestRigName: beads.NewMemStoreFrom(1, nil, nil),
		"orig": beads.NewMemStoreFrom(1, []beads.Bead{{
			ID: "ob-frn001", Status: "closed", Metadata: map[string]string{"work_dir": wt},
		}}, nil),
	}
	injectLiveness(t, liveWorktreeState{scanned: true})
	fake := events.NewFake()
	skips := newReapSkipTracker()

	for pass := 1; pass <= 2; pass++ {
		var stderr bytes.Buffer
		report := reapClosedBeadWorktrees(cityPath, cfg, stores, nil, false, fake, skips, &stderr)
		assertKeptAndProtected(t, report, fake, wt, reasonIs("foreign store"), stderr.String())
		if len(report.Protected) != 1 || report.Protected[0].BeadID != "ob-frn001" || report.Protected[0].Rig != reapTestRigName {
			t.Fatalf("pass %d: Protected = %+v, want only the foreign-store tree, in rig %s", pass, report.Protected, reapTestRigName)
		}
	}
}

// TestReapClosedBeadWorktrees_SiblingRigSharingTheRepoJudgesItsOwnTrees: a
// rig whose checkout is a worktree of this rig's repository lists the same
// worktrees. This rig's pass stays silent about that rig's trees, both those
// whose leaf carries its prefix and those under its .gc/worktrees root, and
// the sibling's own pass reaps them.
func TestReapClosedBeadWorktrees_SiblingRigSharingTheRepoJudgesItsOwnTrees(t *testing.T) {
	cityPath, rigRoot := initReapRig(t)
	siblingRoot := addOutOfRootWorktree(t, rigRoot, filepath.Join(t.TempDir(), "sibling"))
	outOfRoot := addOutOfRootWorktree(t, rigRoot, filepath.Join(t.TempDir(), "agent", "worktrees", "sr-shr001"))
	inSiblingRoot := addOutOfRootWorktree(t, rigRoot, filepath.Join(cityPath, ".gc", "worktrees", "srig", "sr-shr002-fix", "worktree"))
	cfg := reapTestConfig(rigRoot)
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "srig", Path: siblingRoot, Prefix: "sr"})
	stores := map[string]beads.Store{
		reapTestRigName: beads.NewMemStoreFrom(1, nil, nil),
		"srig": beads.NewMemStoreFrom(1, []beads.Bead{
			{ID: "sr-shr001", Status: "closed", Metadata: map[string]string{"work_dir": outOfRoot}},
			{ID: "sr-shr002", Status: "closed"},
		}, nil),
	}
	injectLiveness(t, liveWorktreeState{scanned: true})

	var stderr bytes.Buffer
	report := reapClosedBeadWorktrees(cityPath, cfg, stores, nil, false, events.Discard, nil, &stderr)

	if len(report.Protected) != 0 {
		t.Fatalf("Protected = %+v, want none\nstderr:\n%s", report.Protected, stderr.String())
	}
	got := map[string]string{}
	for _, d := range report.Reaped {
		got[d.BeadID] = d.Rig
	}
	if len(report.Reaped) != 2 || got["sr-shr001"] != "srig" || got["sr-shr002"] != "srig" {
		t.Fatalf("Reaped = %+v, want sr-shr001 and sr-shr002, each by srig\nstderr:\n%s", report.Reaped, stderr.String())
	}
	for _, wt := range []string{outOfRoot, inSiblingRoot} {
		if _, err := os.Stat(wt); !os.IsNotExist(err) {
			t.Fatalf("worktree %s still present after reap (stat err=%v)", wt, err)
		}
	}
}
