package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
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
// exactly once in report with a reason accepted by wantReason, and has the
// wantEvents reap_skipped events recorded so far.
func assertKeptAndProtected(t *testing.T, report reapReport, fake *events.Fake, path string, wantReason func(string) bool, wantEvents int, stderr string) {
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
	if len(reasons) != wantEvents {
		t.Fatalf("reap_skipped reasons for %s = %q, want %d event(s)", path, reasons, wantEvents)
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

// TestReapClosedBeadWorktrees_ReapsLegacyWorkDirOutsideGcRoot covers the core
// formulas' layout: a worktree at <rigRoot>/worktrees/<bead>, recorded in the
// closed bead's legacy work_dir, is outside .gc/worktrees/<rig>/ and was never
// a reap candidate. It is now reaped when clean and idle, and otherwise kept
// with the existing gate's reason.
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
				assertKeptAndProtected(t, report, fake, wt, tc.wantReason, 1, stderr.String())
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
		assertKeptAndProtected(t, report, fake, foreign, reasonIs("unattributed"), 1, stderr.String())
		if len(report.Protected) != 1 || report.Protected[0].BeadID != "" {
			t.Fatalf("pass %d: Protected = %+v, want only the unattributed tree, with no bead", pass, report.Protected)
		}
	}
}

// TestReapClosedBeadWorktrees_OutOfRootNeedsOwnershipProof: outside
// .gc/worktrees/<rig>/, a leaf naming a closed bead never authorizes removal
// by itself. The bead's gc.work_dir, work_dir or gc.salvage_work_dir must
// name the path; otherwise the tree is kept as ownership unproven. A bead the
// store cannot return is kept as lookup failed, and an open bead's tree is
// left alone without a report, as in-root.
func TestReapClosedBeadWorktrees_OutOfRootNeedsOwnershipProof(t *testing.T) {
	const beadID = "ga-own001"
	cases := []struct {
		name       string
		bead       func(wt string) *beads.Bead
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
				assertKeptAndProtected(t, report, fake, wt, reasonIs(tc.wantReason), 1, stderr.String())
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
