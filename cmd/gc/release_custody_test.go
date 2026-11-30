package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/rollout/gate"
)

// salvageEventType is the wire name of the custody event an orphan release
// records for a worktree it may be abandoning (issue #5760).
const salvageEventType = "bead.worktree.salvage_required"

// salvageEventPayload decodes a bead.worktree.salvage_required payload.
type salvageEventPayload struct {
	BeadID string `json:"bead_id"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
	Detail string `json:"detail"`
}

// custodyClone builds a bare origin and a clone of it whose seed commit is on
// origin/main, and returns the clone. A worktree checked out at origin/main is
// therefore clean and fully published.
func custodyClone(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	origin := filepath.Join(base, "origin.git")
	clone := filepath.Join(base, "clone")
	mustGit(t, "", "init", "-q", "--bare", origin)
	mustGit(t, "", "-c", "init.defaultBranch=main", "init", "-q", clone)
	if err := os.WriteFile(filepath.Join(clone, "README.md"), []byte("seed\n"), 0o644); err != nil {
		t.Fatalf("seed file: %v", err)
	}
	mustGit(t, clone, "add", ".")
	mustGit(t, clone, "-c", "commit.gpgsign=false", "commit", "-q", "-m", "seed")
	mustGit(t, clone, "remote", "add", "origin", origin)
	mustGit(t, clone, "push", "-q", "-u", "origin", "main")
	return clone
}

// custodyWorktree adds a detached worktree of origin/main at path.
func custodyWorktree(t *testing.T, clone, path string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir worktree parent: %v", err)
	}
	mustGit(t, clone, "worktree", "add", "-q", "--detach", path, "origin/main")
	return path
}

// custodyCommit commits an empty change in dir.
func custodyCommit(t *testing.T, dir, msg string) {
	t.Helper()
	mustGit(t, dir, "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", msg)
}

// writeCustodyFile writes name under dir.
func writeCustodyFile(t *testing.T, dir, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

// seedOrphanClaim creates a pool claim held by a dead assignee, carrying meta.
func seedOrphanClaim(t *testing.T, store beads.Store, meta map[string]string) beads.Bead {
	t.Helper()
	work := seedHumanLabelSweepWork(t, store, "pool work with a worktree", "alice", "in_progress")
	for k, v := range meta {
		if err := store.SetMetadata(work.ID, k, v); err != nil {
			t.Fatalf("set %s: %v", k, err)
		}
	}
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("reload claim: %v", err)
	}
	return got
}

// salvageEvents decodes every bead.worktree.salvage_required event rec holds.
func salvageEvents(t *testing.T, rec *events.Fake) []salvageEventPayload {
	t.Helper()
	var out []salvageEventPayload
	for _, e := range rec.Events {
		if e.Type != salvageEventType {
			continue
		}
		var p salvageEventPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			t.Fatalf("decode %s payload %s: %v", e.Type, e.Payload, err)
		}
		if e.Subject != p.BeadID || e.Actor != "gc" {
			t.Fatalf("%s event subject %q actor %q, want subject %q actor gc", e.Type, e.Subject, e.Actor, p.BeadID)
		}
		out = append(out, p)
	}
	return out
}

// sweepOrphanClaim runs the dead-assignee sweep over one claim in store and
// records its events as the controller does, returning the claim as it was
// left and the salvage events recorded.
func sweepOrphanClaim(t *testing.T, store beads.Store, cfg *config.City, cityPath string, work beads.Bead) (beads.Bead, []salvageEventPayload) {
	t.Helper()
	released := releaseOrphanedPoolAssignments(
		store,
		beads.SessionStore{Store: beads.NewMemStore()},
		cfg,
		cityPath,
		nil,
		[]beads.Bead{work},
		[]beads.Store{store},
		nil, nil, nil, nil, nil,
	)
	rec := events.NewFake()
	emitDeadAssigneeReopenedEvents(rec, []beads.Bead{work}, released, time.Now())
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("get claim: %v", err)
	}
	return got, salvageEvents(t, rec)
}

// assertReleasedWithSalvage checks the claim went back to the pool, carries
// the salvage stamp naming path, and that exactly one salvage event names
// the claim, path and reason.
func assertReleasedWithSalvage(t *testing.T, got beads.Bead, evs []salvageEventPayload, path, reason string) {
	t.Helper()
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("claim status %q assignee %q, want open and unassigned: custody must never hold the release", got.Status, got.Assignee)
	}
	if got.Metadata["gc.salvage_required"] != "1" {
		t.Fatalf("gc.salvage_required = %q, want \"1\" (metadata %v)", got.Metadata["gc.salvage_required"], got.Metadata)
	}
	if got.Metadata["gc.salvage_work_dir"] != path {
		t.Fatalf("gc.salvage_work_dir = %q, want %q", got.Metadata["gc.salvage_work_dir"], path)
	}
	if len(evs) != 1 {
		t.Fatalf("salvage events = %+v, want exactly one", evs)
	}
	if evs[0].BeadID != got.ID || evs[0].Path != path || evs[0].Reason != reason {
		t.Fatalf("salvage event = %+v, want bead %s path %s reason %s", evs[0], got.ID, path, reason)
	}
}

// assertReleasedClean checks the claim went back with no salvage record.
func assertReleasedClean(t *testing.T, got beads.Bead, evs []salvageEventPayload) {
	t.Helper()
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("claim status %q assignee %q, want open and unassigned", got.Status, got.Assignee)
	}
	for k, v := range got.Metadata {
		if strings.HasPrefix(k, "gc.salvage_") {
			t.Fatalf("claim carries %s=%q, want no salvage key", k, v)
		}
	}
	if len(evs) != 0 {
		t.Fatalf("salvage events = %+v, want none", evs)
	}
}

// Covers AC-1: an orphan release of a claim whose worktree holds uncommitted
// work still releases it, stamps the salvage keys naming the worktree, keeps
// the work-dir key, and records one dirty event.
func TestReleaseCustody_DirtyWorktreeStampsSalvage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		dirty func(t *testing.T, wt string)
	}{
		{"untracked file", func(t *testing.T, wt string) { writeCustodyFile(t, wt, "untracked.txt") }},
		{"staged change", func(t *testing.T, wt string) {
			writeCustodyFile(t, wt, "staged.txt")
			mustGit(t, wt, "add", "staged.txt")
		}},
		{"modified tracked file", func(t *testing.T, wt string) { writeCustodyFile(t, wt, "README.md") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := custodyClone(t)
			wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-dirty"))
			tc.dirty(t, wt)
			store := beads.NewMemStore()
			work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

			got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

			assertReleasedWithSalvage(t, got, evs, wt, "dirty")
			if got.Metadata["gc.work_dir"] != wt {
				t.Fatalf("gc.work_dir = %q, want it kept as %q", got.Metadata["gc.work_dir"], wt)
			}
		})
	}
}

// Covers AC-1: a HEAD commit no remote-tracking ref reaches is unpublished,
// whether HEAD is detached or a branch whose stale origin ref sits behind it
// (the vp-hxat shape: origin/gc/<bead> exists, so a "branch exists on origin"
// test would have called it disposable).
func TestReleaseCustody_UnpublishedCommitStampsSalvage(t *testing.T) {
	t.Run("detached local commit", func(t *testing.T) {
		clone := custodyClone(t)
		wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-ahead"))
		custodyCommit(t, wt, "unpushed work")
		store := beads.NewMemStore()
		work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

		got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

		assertReleasedWithSalvage(t, got, evs, wt, "unpublished")
	})
	t.Run("ahead of a stale origin branch", func(t *testing.T) {
		clone := custodyClone(t)
		wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-stale"))
		mustGit(t, wt, "checkout", "-q", "-b", "gc/ga-stale")
		custodyCommit(t, wt, "published once")
		mustGit(t, wt, "push", "-q", "-u", "origin", "gc/ga-stale")
		custodyCommit(t, wt, "never pushed")
		store := beads.NewMemStore()
		work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

		got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

		assertReleasedWithSalvage(t, got, evs, wt, "unpublished")
	})
	t.Run("no remotes at all", func(t *testing.T) {
		repo := t.TempDir()
		mustGit(t, repo, "-c", "init.defaultBranch=main", "init", "-q")
		custodyCommit(t, repo, "local only")
		store := beads.NewMemStore()
		work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": repo})

		got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

		assertReleasedWithSalvage(t, got, evs, repo, "unpublished")
	})
}

// Covers AC-1: a city-relative gc.work_dir is resolved against the city, and
// a claim carrying only the legacy work_dir is probed too; the stamp names
// the resolved path and the work-dir keys are left as written.
func TestReleaseCustody_ResolvesCityRelativeAndLegacyWorkDir(t *testing.T) {
	t.Run("city-relative gc.work_dir", func(t *testing.T) {
		clone := custodyClone(t)
		cityPath := t.TempDir()
		wt := custodyWorktree(t, clone, filepath.Join(cityPath, ".gc", "worktrees", "rig", "ga-rel"))
		writeCustodyFile(t, wt, "wip.txt")
		rel := filepath.Join(".gc", "worktrees", "rig", "ga-rel")
		store := beads.NewMemStore()
		work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": rel})

		got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), cityPath, work)

		assertReleasedWithSalvage(t, got, evs, wt, "dirty")
		if got.Metadata["gc.work_dir"] != rel {
			t.Fatalf("gc.work_dir = %q, want it kept as %q", got.Metadata["gc.work_dir"], rel)
		}
	})
	t.Run("legacy work_dir only", func(t *testing.T) {
		clone := custodyClone(t)
		wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-legacy"))
		writeCustodyFile(t, wt, "wip.txt")
		store := beads.NewMemStore()
		work := seedOrphanClaim(t, store, map[string]string{"work_dir": wt})

		got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

		assertReleasedWithSalvage(t, got, evs, wt, "dirty")
		if got.Metadata["work_dir"] != wt {
			t.Fatalf("work_dir = %q, want it kept as %q", got.Metadata["work_dir"], wt)
		}
	})
}

// Covers AC-1 (fail-safe topology): a work dir that is a subdirectory inside
// some other repo is never judged disposable, at-risk or clean: the probe
// does not judge a tree the bead does not name.
func TestReleaseCustody_SubdirectoryOfAnotherRepoIsIndeterminate(t *testing.T) {
	for _, tc := range []struct {
		name    string
		atRisk  bool
		subPath string
	}{
		{"inside an at-risk worktree", true, "pkg"},
		{"inside a clean worktree", false, "pkg"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := custodyClone(t)
			wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-outer"))
			if tc.atRisk {
				custodyCommit(t, wt, "unpushed in the containing tree")
			}
			sub := filepath.Join(wt, tc.subPath)
			if err := os.MkdirAll(sub, 0o755); err != nil {
				t.Fatalf("mkdir sub: %v", err)
			}
			store := beads.NewMemStore()
			work := seedOrphanClaim(t, store, map[string]string{"work_dir": sub})

			got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

			assertReleasedWithSalvage(t, got, evs, sub, "indeterminate")
			if !strings.HasPrefix(evs[0].Detail, "inside ") || !strings.Contains(evs[0].Detail, filepath.Base(wt)) {
				t.Fatalf("detail = %q, want \"inside <toplevel>\" naming %s", evs[0].Detail, wt)
			}
		})
	}
}

// Covers AC-1: each distinct at-risk path the two work-dir keys name gets
// its own event; the stamp names the first (gc.work_dir).
func TestReleaseCustody_BothKeysAtRiskRecordOneEventPerPath(t *testing.T) {
	clone := custodyClone(t)
	dir := t.TempDir()
	a := custodyWorktree(t, clone, filepath.Join(dir, "worktrees", "ga-a"))
	b := custodyWorktree(t, clone, filepath.Join(dir, "worktrees", "ga-b"))
	writeCustodyFile(t, a, "wip.txt")
	custodyCommit(t, b, "unpushed")
	store := beads.NewMemStore()
	work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": a, "work_dir": b})

	got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

	if got.Status != "open" || got.Assignee != "" || got.Metadata["gc.salvage_required"] != "1" || got.Metadata["gc.salvage_work_dir"] != a {
		t.Fatalf("claim = status %q assignee %q metadata %v, want released, stamped, naming %s", got.Status, got.Assignee, got.Metadata, a)
	}
	if len(evs) != 2 || evs[0].Path != a || evs[0].Reason != "dirty" || evs[1].Path != b || evs[1].Reason != "unpublished" {
		t.Fatalf("salvage events = %+v, want dirty %s then unpublished %s", evs, a, b)
	}

	// The same path under both keys is one path.
	store = beads.NewMemStore()
	work = seedOrphanClaim(t, store, map[string]string{"gc.work_dir": a, "work_dir": a})
	_, evs = sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)
	if len(evs) != 1 {
		t.Fatalf("salvage events = %+v, want one for a path both keys name", evs)
	}
}

// Covers AC-1: an unborn HEAD cannot be judged, so the release stamps it
// indeterminate rather than calling it disposable.
func TestReleaseCustody_UnbornHeadIsIndeterminate(t *testing.T) {
	repo := t.TempDir()
	mustGit(t, repo, "-c", "init.defaultBranch=main", "init", "-q")
	store := beads.NewMemStore()
	work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": repo})

	got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), "", work)

	assertReleasedWithSalvage(t, got, evs, repo, "indeterminate")
}

// Covers AC-1 edge cases: nothing the bead names is custody, so the release
// records none.
func TestReleaseCustody_NoCustodyReleasesWithoutStamp(t *testing.T) {
	clone := custodyClone(t)
	writeCustodyFile(t, clone, "shared-wip.txt") // the shared checkout is dirty
	cityPath := t.TempDir()
	mustGit(t, cityPath, "-c", "init.defaultBranch=main", "init", "-q")
	writeCustodyFile(t, cityPath, "city-wip.txt")
	sub := filepath.Join(clone, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfg := testPoolReleaseConfig()
	cfg.Rigs = []config.Rig{{Name: "rig", Path: clone}}
	for _, tc := range []struct {
		name string
		meta map[string]string
	}{
		{"no work-dir key", nil},
		{"missing path", map[string]string{"gc.work_dir": filepath.Join(t.TempDir(), "gone")}},
		{"not a git repo", map[string]string{"gc.work_dir": t.TempDir()}},
		{"the rig checkout", map[string]string{"gc.work_dir": clone}},
		{"a subdirectory of the rig checkout", map[string]string{"work_dir": sub}},
		{"the city path", map[string]string{"work_dir": cityPath}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			work := seedOrphanClaim(t, store, tc.meta)

			got, evs := sweepOrphanClaim(t, store, cfg, cityPath, work)

			assertReleasedClean(t, got, evs)
		})
	}
}

// Covers AC-1: the stamp rides whichever write releases the claim: the
// revision-guarded write, the conditional release's follow-up metadata
// write, or the fenced fallback.
func TestReleaseCustody_StampRidesEveryReleaseTier(t *testing.T) {
	for _, tc := range []struct {
		name       string
		revision   bool
		releaseOff bool
		wantCalls  int
	}{
		{"revision-guarded write", true, false, 0},
		{"conditional release", false, false, 1},
		{"fenced fallback", false, true, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := custodyClone(t)
			wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-tier"))
			writeCustodyFile(t, wt, "wip.txt")
			store, work := newConditionalReleaseProbeStoreWithMetadata(t, map[string]string{"gc.work_dir": wt})
			store.releaseUnsupported = tc.releaseOff
			var swept beads.Store = store
			if tc.revision {
				if err := beads.StampOpenedStore(store.mem, "MemStore", gate.Require, false, nil, nil); err != nil {
					t.Fatalf("stamp conditional writes: %v", err)
				}
				swept = revisionGuardedProbeStore{store}
			}

			got, evs := sweepOrphanClaim(t, swept, testPoolReleaseConfig(), "", work)

			assertReleasedWithSalvage(t, got, evs, wt, "dirty")
			if len(store.releaseCalls) != tc.wantCalls {
				t.Fatalf("ReleaseIfCurrent calls = %v, want %d: the case did not take the %s", store.releaseCalls, tc.wantCalls, tc.name)
			}
			if tc.wantCalls == 0 {
				if len(store.assignmentUpdates) != 1 || store.assignmentUpdates[0].Metadata["gc.salvage_required"] != "1" {
					t.Fatalf("assignment writes = %+v, want one release write carrying the salvage stamp", store.assignmentUpdates)
				}
			}
		})
	}
}

// revisionGuardedProbeStore takes its conditional-writes mode from the
// probe's MemStore, so a release resolves the revision-guarded writer.
type revisionGuardedProbeStore struct{ *conditionalReleaseProbeStore }

// ConditionalWritesModeSource names the MemStore whose stamped mode applies.
func (s revisionGuardedProbeStore) ConditionalWritesModeSource() beads.Store { return s.mem }

// The confirmed-orphan release (the orphan-close tie-break) is the second
// orphan caller: it stamps and reports an at-risk work dir like the sweep.
func TestReleaseCustody_ConfirmedOrphanCallerStampsSalvage(t *testing.T) {
	clone := custodyClone(t)
	wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "gcg-1"))
	writeCustodyFile(t, wt, "untracked.txt")

	cfg := bindingOrphanConfig(t)
	work := bindingOrphanClaim()
	work.Metadata["gc.work_dir"] = wt
	binding := beads.NewMemStoreFrom(1, []beads.Bead{work}, nil)
	rigStores := map[string]beads.Store{"beads": beads.NewMemStore()}

	released := releaseConfirmedOrphanSessionWork(
		cfg, t.TempDir(), binding, rigStores, []beads.Bead{work}, []beads.Store{binding}, bindingOrphanSessionInfo(),
	)
	rec := events.NewFake()
	emitDeadAssigneeReopenedEvents(rec, []beads.Bead{work}, released, time.Now())
	got, err := binding.Get(work.ID)
	if err != nil {
		t.Fatalf("binding.Get(%s): %v", work.ID, err)
	}
	assertReleasedWithSalvage(t, got, salvageEvents(t, rec), wt, "dirty")
}

// Covers AC-2: a worktree with nothing uncommitted whose HEAD a
// remote-tracking ref reaches holds nothing to salvage, wherever that ref
// lives and whether it sits at HEAD or at a descendant, so the claim goes back
// with no stamp and no event.
func TestReleaseCustody_CleanPublishedWorktreeReleasesWithoutStamp(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, clone, wt string)
	}{
		{"clean at origin/main", func(*testing.T, string, string) {}},
		{"rebased head pushed under another branch", func(t *testing.T, clone, wt string) {
			custodyCommit(t, wt, "bead work")
			custodyCommit(t, clone, "main moves on")
			mustGit(t, clone, "push", "-q", "origin", "main")
			mustGit(t, wt, "fetch", "-q", "origin")
			mustGit(t, wt, "-c", "commit.gpgsign=false", "rebase", "-q", "origin/main")
			mustGit(t, wt, "push", "-q", "origin", "HEAD:refs/heads/review/ga-rebased")
			mustGit(t, wt, "fetch", "-q", "origin")
		}},
		{"remote-tracking ref at a descendant of head", func(t *testing.T, _, wt string) {
			custodyCommit(t, wt, "bead work")
			custodyCommit(t, wt, "built on the pushed work")
			mustGit(t, wt, "push", "-q", "origin", "HEAD:refs/heads/review/ga-descendant")
			mustGit(t, wt, "fetch", "-q", "origin")
			mustGit(t, wt, "reset", "-q", "--hard", "HEAD~1")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := custodyClone(t)
			wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-clean"))
			tc.setup(t, clone, wt)
			store := beads.NewMemStore()
			work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

			got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), t.TempDir(), work)

			assertReleasedClean(t, got, evs)
			if got.Metadata["gc.work_dir"] != wt {
				t.Fatalf("gc.work_dir = %q, want it kept as %q", got.Metadata["gc.work_dir"], wt)
			}
		})
	}
}

// shrinkCustodyBound sets releaseCustodyBound to d for the test.
func shrinkCustodyBound(t *testing.T, d time.Duration) {
	t.Helper()
	prev := releaseCustodyBound
	releaseCustodyBound = d
	t.Cleanup(func() { releaseCustodyBound = prev })
}

// stubCustodyProbe replaces the custody probe for the test.
func stubCustodyProbe(t *testing.T, probe func(ctx context.Context, path string, checkouts custodyCheckouts) (salvageRecord, bool)) {
	t.Helper()
	prev := releaseCustodyProbeFn
	releaseCustodyProbeFn = probe
	t.Cleanup(func() { releaseCustodyProbeFn = prev })
}

// releaseLandsWithin is the AC-3 ceiling on one release: the custody bound,
// the git wait delay a killed probe may still spend, and scheduling slack.
func releaseLandsWithin() time.Duration {
	return releaseCustodyBound + 2*time.Second + 2*time.Second
}

// Covers AC-3: the probe reads local state only. A remote that would hang
// and leave a marker if contacted is never contacted, and the release lands
// promptly with the unpublished commit stamped.
func TestReleaseCustody_NeverContactsTheRemote(t *testing.T) {
	clone := custodyClone(t)
	wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-remote"))
	custodyCommit(t, wt, "unpublished work")
	marker := filepath.Join(t.TempDir(), "contacted")
	ssh := filepath.Join(t.TempDir(), "hang-ssh")
	if err := os.WriteFile(ssh, []byte("#!/bin/sh\ntouch '"+marker+"'\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write ssh stub: %v", err)
	}
	mustGit(t, clone, "remote", "set-url", "origin", "ssh://custody.invalid/repo.git")
	mustGit(t, clone, "config", "core.sshCommand", ssh)
	store := beads.NewMemStore()
	work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

	start := time.Now()
	got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), t.TempDir(), work)
	elapsed := time.Since(start)

	assertReleasedWithSalvage(t, got, evs, wt, "unpublished")
	if elapsed > releaseLandsWithin() {
		t.Fatalf("release took %s, want under %s", elapsed, releaseLandsWithin())
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatalf("custody probe contacted the remote: marker %s exists", marker)
	}
}

// Covers AC-3: a probe that runs past the bound, whether it honors its ctx
// or not, cannot hold the release. The release lands within the bound and
// stamps the work dir indeterminate, since nothing proved it safe.
func TestReleaseCustody_ProbePastItsBoundReleasesIndeterminate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		probe func(ctx context.Context, path string, checkouts custodyCheckouts) (salvageRecord, bool)
	}{
		{"blocks on its ctx", func(ctx context.Context, _ string, _ custodyCheckouts) (salvageRecord, bool) {
			<-ctx.Done()
			return salvageRecord{}, false
		}},
		{"ignores its ctx", func(context.Context, string, custodyCheckouts) (salvageRecord, bool) {
			time.Sleep(3 * time.Second)
			return salvageRecord{}, false
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shrinkCustodyBound(t, 200*time.Millisecond)
			stubCustodyProbe(t, tc.probe)
			wt := t.TempDir()
			store := beads.NewMemStore()
			work := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": wt})

			start := time.Now()
			got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), t.TempDir(), work)
			elapsed := time.Since(start)

			assertReleasedWithSalvage(t, got, evs, wt, "indeterminate")
			if ceiling := releaseCustodyBound + time.Second; elapsed > ceiling {
				t.Fatalf("release took %s, want under %s", elapsed, ceiling)
			}
		})
	}
}

// Covers AC-3: one sweep shares one custody budget. Once a probe spends it,
// the next claim's work dir is not probed at all: it is stamped
// indeterminate without spawning git, and the claim still goes back.
func TestReleaseCustody_ExhaustedBudgetSkipsLaterProbes(t *testing.T) {
	shrinkCustodyBound(t, 200*time.Millisecond)
	var mu sync.Mutex
	var probed []string
	stubCustodyProbe(t, func(_ context.Context, path string, _ custodyCheckouts) (salvageRecord, bool) {
		mu.Lock()
		probed = append(probed, path)
		mu.Unlock()
		time.Sleep(400 * time.Millisecond)
		return salvageRecord{}, false
	})
	store := beads.NewMemStore()
	first, second := t.TempDir(), t.TempDir()
	a := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": first})
	b := seedOrphanClaim(t, store, map[string]string{"gc.work_dir": second})
	claims := []beads.Bead{a, b}

	released := releaseOrphanedPoolAssignments(
		store,
		beads.SessionStore{Store: beads.NewMemStore()},
		testPoolReleaseConfig(),
		t.TempDir(),
		nil,
		claims,
		[]beads.Store{store, store},
		nil, nil, nil, nil, nil,
	)
	rec := events.NewFake()
	emitDeadAssigneeReopenedEvents(rec, claims, released, time.Now())
	evs := salvageEvents(t, rec)

	mu.Lock()
	defer mu.Unlock()
	if len(probed) != 1 || probed[0] != first {
		t.Fatalf("probed %v, want only the first work dir %s", probed, first)
	}
	for i, path := range []string{first, second} {
		got, err := store.Get(claims[i].ID)
		if err != nil {
			t.Fatalf("get %s: %v", claims[i].ID, err)
		}
		var mine []salvageEventPayload
		for _, e := range evs {
			if e.BeadID == got.ID {
				mine = append(mine, e)
			}
		}
		assertReleasedWithSalvage(t, got, mine, path, "indeterminate")
	}
}

// Covers AC-4: a claim reassigned while its custody probe runs loses the
// release on every tier, and the new holder keeps its assignment and work
// dir with no salvage key and no event: the stamp rides only a release that
// landed.
func TestReleaseCustody_LostReleaseLeavesTheNewHolderUntouched(t *testing.T) {
	for _, tc := range []struct {
		name       string
		revision   bool
		releaseOff bool
	}{
		{"revision-guarded write", true, false},
		{"conditional release", false, false},
		{"fenced fallback", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldDir, newDir := t.TempDir(), t.TempDir()
			store, work := newConditionalReleaseProbeStoreWithMetadata(t, map[string]string{"gc.work_dir": oldDir})
			store.releaseUnsupported = tc.releaseOff
			var swept beads.Store = store
			if tc.revision {
				if err := beads.StampOpenedStore(store.mem, "MemStore", gate.Require, false, nil, nil); err != nil {
					t.Fatalf("stamp conditional writes: %v", err)
				}
				swept = revisionGuardedProbeStore{store}
			}
			stubCustodyProbe(t, func(_ context.Context, path string, _ custodyCheckouts) (salvageRecord, bool) {
				if err := store.mem.Update(work.ID, beads.UpdateOpts{
					Assignee: stringPtr("worker-live"),
					Metadata: map[string]string{"gc.work_dir": newDir},
				}); err != nil {
					t.Errorf("reassign mid-probe: %v", err)
				}
				return salvageRecord{path: path, reason: salvageReasonDirty}, true
			})

			got, evs := sweepOrphanClaim(t, swept, testPoolReleaseConfig(), t.TempDir(), work)

			if got.Assignee != "worker-live" || got.Status != "in_progress" {
				t.Fatalf("claim = %s/%q, want the new holder's in_progress/worker-live kept", got.Status, got.Assignee)
			}
			if got.Metadata["gc.work_dir"] != newDir {
				t.Fatalf("gc.work_dir = %q, want the new holder's %q", got.Metadata["gc.work_dir"], newDir)
			}
			for k, v := range got.Metadata {
				if strings.HasPrefix(k, "gc.salvage_") {
					t.Fatalf("new holder carries %s=%q, want no salvage key", k, v)
				}
			}
			if len(evs) != 0 {
				t.Fatalf("salvage events = %+v, want none for a release that did not land", evs)
			}
		})
	}
}

// failingReleaseStore answers the conditional release with a backend error.
type failingReleaseStore struct{ *beads.MemStore }

// ReleaseIfCurrent fails as a store write would.
func (failingReleaseStore) ReleaseIfCurrent(string, string) (bool, error) {
	return false, errors.New("release write failed")
}

// Covers AC-4: a release whose write fails gives nothing back, so it stamps
// nothing and records no salvage event.
func TestReleaseCustody_FailedReleaseWriteEmitsNothing(t *testing.T) {
	clone := custodyClone(t)
	wt := custodyWorktree(t, clone, filepath.Join(t.TempDir(), "worktrees", "ga-fail"))
	writeCustodyFile(t, wt, "wip.txt")
	mem := beads.NewMemStore()
	store := failingReleaseStore{mem}
	work := seedOrphanClaim(t, mem, map[string]string{"gc.work_dir": wt})

	got, evs := sweepOrphanClaim(t, store, testPoolReleaseConfig(), t.TempDir(), work)

	if got.Assignee != "alice" || got.Status != "in_progress" {
		t.Fatalf("claim = %s/%q, want it still held: the release write failed", got.Status, got.Assignee)
	}
	for k, v := range got.Metadata {
		if strings.HasPrefix(k, "gc.salvage_") {
			t.Fatalf("claim carries %s=%q, want no salvage key", k, v)
		}
	}
	if len(evs) != 0 {
		t.Fatalf("salvage events = %+v, want none", evs)
	}
}
