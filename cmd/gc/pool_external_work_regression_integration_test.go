//go:build integration

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// These are coordination proofs over real Git worktree discovery. Process
// observations are deterministic; no worker process or tmux session is started.
// The branch matrix already owned by provenance, path containment, foreign
// claims, current-bead holders and routed-away release stays in those suites.
type externalWorkFixture struct {
	cfg          *config.City
	city         string
	rig          string
	dir          string
	work         beads.Bead
	workStore    *beads.CachingStore
	sessionReads beads.Store
	gather       *gatherFixture
	sp           *runtime.Fake
	stderr       bytes.Buffer
	scans        int
	live         liveWorktreeState
}

// Preserve MemStore's optional write capabilities through the cache. The
// read-only demand fixture's Store interface intentionally hides them.
type externalWorkBacking struct{ *beads.MemStore }

func (externalWorkBacking) CachedReadExact() bool { return true }

func newExternalWorkFixture(t *testing.T, assignee string, queued bool) *externalWorkFixture {
	t.Helper()
	base := t.TempDir()
	f := &externalWorkFixture{
		city: filepath.Join(base, "city"), rig: filepath.Join(base, "repo"),
		dir: filepath.Join(base, "outside"), sp: runtime.NewFake(),
	}
	if err := os.MkdirAll(f.city, 0o755); err != nil {
		t.Fatal(err)
	}
	mustGit(t, "", "init", "--initial-branch=main", f.rig)
	mustGit(t, f.rig, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "fixture")
	mustGit(t, f.rig, "worktree", "add", "--detach", f.dir)
	f.cfg = &config.City{
		Workspace: config.Workspace{Name: "test-city", MaxActiveSessions: intPtr(1)},
		Rigs:      []config.Rig{{Name: "repo", Path: f.rig, MaxActiveSessions: intPtr(1)}},
		Agents: []config.Agent{{
			Name: "worker", Dir: "repo", StartCommand: "true",
			MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1),
		}},
	}
	f.work = workBead("work-external", "repo/worker", assignee, "in_progress", 1)
	f.work.Type = "task"
	f.work.Title = "recorded outside work"
	f.work.Metadata["gc.work_dir"] = f.dir
	rows := []beads.Bead{f.work}
	if queued {
		rows = append(rows, workBead("work-queued", "repo/worker", "", "open", 1))
	}
	f.workStore = beads.NewCachingStoreForTest(externalWorkBacking{beads.NewMemStoreFrom(0, rows, nil)}, nil)
	f.gather = newGatherFixture(t)
	f.gather.cur.Store(&reconcileEnv{Gen: 1, Cfg: f.cfg, SP: f.sp})
	f.gather.env.CityPath = f.city
	f.gather.env.RigStores = func() map[string]beads.Store { return f.rigs() }
	f.gather.env.Stderr = &f.stderr
	// Observed cwds use the same canonical paths as the production scan,
	// including hosts whose temporary directory has symlinked ancestors.
	liveDir, err := filepath.EvalSymlinks(f.dir)
	if err != nil {
		t.Fatalf("canonicalize outside directory: %v", err)
	}
	f.live = liveWorktreeState{scanned: true, cwds: []string{liveDir}}
	previous := collectLiveWorktreeStateFn
	collectLiveWorktreeStateFn = func() liveWorktreeState {
		f.scans++
		return f.live
	}
	t.Cleanup(func() { collectLiveWorktreeStateFn = previous })
	return f
}

func (f *externalWorkFixture) rigs() map[string]beads.Store {
	return map[string]beads.Store{"repo": f.workStore}
}

func (f *externalWorkFixture) refresh(t *testing.T) {
	t.Helper()
	for _, store := range []*beads.CachingStore{f.workStore, f.gather.cache} {
		if err := store.Prime(context.Background()); err != nil {
			t.Fatalf("refresh fixture cache: %v", err)
		}
	}
}

// pass returns admission and the real lane's release continuation. The v2
// continuation reads the production planner summary, so a test-only projection
// cannot accidentally omit new evidence carried by World/allocSummary.
func (f *externalWorkFixture) pass(t *testing.T, lane string) (int, func()) {
	t.Helper()
	f.refresh(t)
	if lane == "legacy" {
		snapshot, err := loadSessionBeadSnapshot(f.gather.cache)
		if err != nil {
			t.Fatal(err)
		}
		result := buildDesiredStateWithSessionBeadsAtOpts(
			"test-city", f.city, gatherNow, gatherNow, f.cfg, f.sp,
			f.gather.cache, f.rigs(), snapshot, nil, &f.stderr,
			desiredStateOptions{readOnly: true},
		)
		if result.snapshotQueryPartial() {
			t.Fatalf("fixture produced partial demand: %s", f.stderr.String())
		}
		return len(result.State), func() {
			sessions := beads.Store(f.gather.cache)
			if f.sessionReads != nil {
				sessions = f.sessionReads
			}
			releaseOrphanedPoolAssignmentsWhenSnapshotsComplete(
				f.gather.cache, beads.SessionStore{Store: sessions}, f.cfg, f.city,
				snapshot.OpenInfos(), result, f.rigs(), nil, nil, nil,
			)
		}
	}
	f.gather.p.tracePass(f.gather.env, gatherNow)
	rec := f.gather.p.out.record.Load()
	if rec == nil || rec.Err != "" {
		t.Fatalf("fixture planner pass failed: %+v; stderr: %s", rec, f.stderr.String())
	}
	admitted := 0
	for _, it := range rec.Admitted {
		if it.Kind == intentCreate {
			admitted++
		}
	}
	env := externalReadsEnv{
		CityName: "test-city", CityPath: f.city, Cfg: f.cfg,
		CityStore: f.gather.cache, WorkStore: f.gather.cache,
		RigStores: f.rigs(), SP: f.sp,
	}
	reads, _ := newPoolStepsTestLane(env, f.gather.p.out.summary.Load, nil)
	reads.now = func() time.Time { return gatherNow }
	reads.stderr, reads.events = &f.stderr, events.Discard
	return admitted, func() { reads.orphanRelease(context.Background(), env) }
}

func (f *externalWorkFixture) setWork(t *testing.T, opts beads.UpdateOpts) {
	t.Helper()
	if err := f.workStore.Update(f.work.ID, opts); err != nil {
		t.Fatal(err)
	}
}

func (f *externalWorkFixture) claim(t *testing.T) beads.Bead {
	t.Helper()
	b, err := f.workStore.Get(f.work.ID)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *externalWorkFixture) assertNoTeardown(t *testing.T) {
	t.Helper()
	for _, call := range f.sp.Calls {
		if call.Method == "Stop" || call.Method == "Interrupt" {
			t.Errorf("external-work protection invoked %s(%q)", call.Method, call.Name)
		}
	}
	if _, err := os.Stat(filepath.Join(f.dir, ".git")); err != nil {
		t.Errorf("outside worktree was removed or damaged: %v", err)
	}
}

// Kills admission-only regressions independently of orphan cleanup.
func TestRecordedExternalWorkAdmission(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		for _, assignee := range []string{"external-claude", ""} {
			for _, live := range []bool{true, false} {
				name := lane + "/" + assignee
				if live {
					name += "/live"
				} else {
					name += "/idle"
				}
				t.Run(name, func(t *testing.T) {
					f := newExternalWorkFixture(t, assignee, true)
					if !live {
						f.live.cwds = nil
					}
					got, _ := f.pass(t, lane)
					want := 1
					if live {
						want = 0
					}
					if got != want {
						t.Errorf("new session admissions = %d, want %d at cap=1; live=%t assignee=%q; stderr: %s", got, want, live, assignee, f.stderr.String())
					}
					if f.scans != 1 {
						t.Errorf("build/gather liveness scans = %d, want exactly one", f.scans)
					}
					f.assertNoTeardown(t)
				})
			}
		}
	}
}

// Kills a missing sweep guard even when admission already protects the cap.
func TestRecordedExternalWorkSurvivesReleaseThenRebuild(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		for _, assignee := range []string{"external-claude", ""} {
			t.Run(lane+"/"+assignee, func(t *testing.T) {
				f := newExternalWorkFixture(t, assignee, true)
				_, release := f.pass(t, lane)
				scans := f.scans
				release()
				got := f.claim(t)
				if got.Status != "in_progress" || got.Assignee != assignee {
					t.Errorf("release changed live outside claim to %s/%q, want in_progress/%q", got.Status, got.Assignee, assignee)
				}
				if f.scans != scans {
					t.Errorf("release rescanned liveness (%d -> %d), want the same gather's evidence", scans, f.scans)
				}
				if count, _ := f.pass(t, lane); count != 0 {
					t.Errorf("new session admissions after release = %d, want 0", count)
				}
				f.assertNoTeardown(t)
			})
		}
	}
}

func TestRecordedExternalWorkIdleReleasesCapacity(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		t.Run(lane, func(t *testing.T) {
			f := newExternalWorkFixture(t, "external-claude", false)
			f.live.cwds = nil
			_, release := f.pass(t, lane)
			release()
			if got := f.claim(t); got.Status != "open" || got.Assignee != "" {
				t.Fatalf("idle claim = %s/%q, want open/unassigned", got.Status, got.Assignee)
			}
			if got, _ := f.pass(t, lane); got != 1 {
				t.Errorf("session admissions after idle release = %d, want 1", got)
			}
			f.assertNoTeardown(t)
		})
	}
}

func TestRecordedExternalWorkUsesGatherSnapshotUntilNextPass(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		t.Run(lane, func(t *testing.T) {
			f := newExternalWorkFixture(t, "external-claude", false)
			_, release := f.pass(t, lane)
			scans := f.scans
			f.live.cwds = nil
			release()
			if got := f.claim(t); got.Status != "in_progress" || got.Assignee != "external-claude" {
				t.Errorf("release discarded the gather's live observation: %s/%q", got.Status, got.Assignee)
			}
			if f.scans != scans {
				t.Errorf("release performed another scan: %d -> %d", scans, f.scans)
			}
			_, nextRelease := f.pass(t, lane)
			nextRelease()
			if got := f.claim(t); got.Status != "open" || got.Assignee != "" {
				t.Errorf("next pass did not release the now-idle claim: %s/%q", got.Status, got.Assignee)
			}
		})
	}
}

func TestRecordedExternalWorkRetentionControls(t *testing.T) {
	for _, tc := range []struct {
		name     string
		assignee string
		edit     func(*testing.T, *externalWorkFixture)
		keep     bool
	}{
		{name: "outside bare identity", assignee: "external-claude", keep: true},
		{name: "outside empty identity", keep: true},
		{name: "process scan unavailable", assignee: "external-claude", keep: true, edit: func(_ *testing.T, f *externalWorkFixture) { f.live = liveWorktreeState{} }},
		{name: "known idle", assignee: "external-claude", edit: func(_ *testing.T, f *externalWorkFixture) { f.live.cwds = nil }},
		{name: "dead local slot", assignee: "repo/worker-1"},
		{name: "foreign qualified identity", assignee: "repo/dalinar", keep: true},
		{name: "closed record by ID", assignee: "gc-dead", edit: func(t *testing.T, f *externalWorkFixture) { f.sessionRecord(t, "gc-dead", "former-session", true) }},
		{name: "closed record by name", assignee: "former-session", edit: func(t *testing.T, f *externalWorkFixture) { f.sessionRecord(t, "gc-dead", "former-session", true) }},
		{name: "empty assignee in gc directory", edit: func(t *testing.T, f *externalWorkFixture) { f.sessionRecord(t, "gc-open", "other-session", false) }},
		{name: "bare assignee without directory", assignee: "external-claude", edit: func(t *testing.T, f *externalWorkFixture) {
			f.setWork(t, beads.UpdateOpts{UnsetMetadata: []string{"gc.work_dir"}})
		}},
		{name: "fallback work_dir", assignee: "external-claude", keep: true, edit: func(t *testing.T, f *externalWorkFixture) {
			f.setWork(t, beads.UpdateOpts{UnsetMetadata: []string{"gc.work_dir"}, Metadata: map[string]string{"work_dir": f.dir}})
		}},
		{name: "unrecorded different outside directory", assignee: "external-claude", edit: func(t *testing.T, f *externalWorkFixture) {
			f.setWork(t, beads.UpdateOpts{Metadata: map[string]string{"gc.work_dir": f.rig}})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newExternalWorkFixture(t, tc.assignee, false)
			if tc.edit != nil {
				tc.edit(t, f)
			}
			log := captureSweepLog(t)
			_, release := f.pass(t, "legacy")
			release()
			got := f.claim(t)
			wantStatus, wantAssignee := "open", ""
			if tc.keep {
				wantStatus, wantAssignee = "in_progress", tc.assignee
			}
			if got.Status != wantStatus || got.Assignee != wantAssignee {
				t.Errorf("claim = %s/%q, want %s/%q; log: %s", got.Status, got.Assignee, wantStatus, wantAssignee, log.String())
			}
			if tc.keep && !strings.Contains(log.String(), got.ID) {
				t.Errorf("retention log does not identify %s: %s", got.ID, log.String())
			}
			f.assertNoTeardown(t)
		})
	}
}

func (f *externalWorkFixture) sessionRecord(t *testing.T, id, name string, closed bool) {
	t.Helper()
	store, ok := f.gather.backing.Store.(*beads.MemStore)
	if !ok {
		t.Fatal("fixture sessions backing is not a MemStore")
	}
	seedProvenanceRecord(t, store, id, !closed, map[string]string{
		"session_name": name, "state": "asleep", "worker_dir": f.dir, "work_dir": f.dir,
	})
}

func TestRecordedExternalWorkUnknownRigIsNotIdle(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		t.Run(lane, func(t *testing.T) {
			f := newExternalWorkFixture(t, "external-claude", false)
			// The configured rig path still exists, but cannot enumerate Git
			// worktrees. This is different from an empty successful census.
			if err := os.Rename(filepath.Join(f.rig, ".git"), filepath.Join(f.rig, "git-unavailable")); err != nil {
				t.Fatal(err)
			}
			log := captureSweepLog(t)
			_, release := f.pass(t, lane)
			release()
			if got := f.claim(t); got.Status != "in_progress" || got.Assignee != "external-claude" {
				t.Errorf("unknown rig liveness released claim: %s/%q", got.Status, got.Assignee)
			}
			diagnostic := f.stderr.String() + log.String()
			if !strings.Contains(diagnostic, "repo") || !strings.Contains(diagnostic, "worktree") {
				t.Errorf("missing rig/worktree failure diagnostic: %s", diagnostic)
			}
		})
	}
}

func TestRecordedExternalWorkScanOnlyForInProgressDirectories(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		for _, status := range []string{"open", "closed", "in_progress"} {
			t.Run(lane+"/"+status, func(t *testing.T) {
				f := newExternalWorkFixture(t, "", false)
				f.setWork(t, beads.UpdateOpts{Status: &status})
				if status == "in_progress" {
					f.setWork(t, beads.UpdateOpts{UnsetMetadata: []string{"gc.work_dir"}})
				}
				f.pass(t, lane)
				if f.scans != 0 {
					t.Errorf("scanned liveness %d times without in_progress work recording a directory", f.scans)
				}
			})
		}
	}
}

// The backing's failure is activated only after gather, so demand/sessions
// setup succeeds and the error belongs specifically to sweep record lookup.
type externalWorkLookupFailure struct {
	beads.Store
	err           error
	closedQueries int
}

func (s *externalWorkLookupFailure) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.IncludeClosed {
		s.closedQueries++
	}
	if s.err != nil {
		return nil, s.err
	}
	return s.Store.List(q)
}

func (s *externalWorkLookupFailure) Get(id string) (beads.Bead, error) {
	if s.err != nil {
		return beads.Bead{}, s.err
	}
	return s.Store.Get(id)
}

func TestRecordedExternalWorkLookupFailureKeepsClaim(t *testing.T) {
	f := newExternalWorkFixture(t, "external-claude", false)
	f.sessionReads = &externalWorkLookupFailure{Store: f.gather.cache, err: errors.New("session lookup unavailable")}
	_, release := f.pass(t, "legacy")
	log := captureSweepLog(t)
	release()
	if got := f.claim(t); got.Status != "in_progress" || got.Assignee != "external-claude" {
		t.Errorf("lookup error released outside claim: %s/%q", got.Status, got.Assignee)
	}
	if !strings.Contains(log.String(), "session lookup unavailable") {
		t.Errorf("lookup error was not exposed in keep log: %s", log.String())
	}
}

func TestRecordedExternalWorkProvenanceLookupFollowsDirectory(t *testing.T) {
	for _, live := range []bool{false, true} {
		name := "idle"
		if live {
			name = "live"
		}
		t.Run(name, func(t *testing.T) {
			f := newExternalWorkFixture(t, "external-claude", false)
			if !live {
				f.live.cwds = nil
			}
			probe := &externalWorkLookupFailure{Store: f.gather.cache}
			f.sessionReads = probe
			_, release := f.pass(t, "legacy")
			release()
			if !live && probe.closedQueries != 0 {
				t.Errorf("performed %d closed-record lookups before finding a live directory", probe.closedQueries)
			}
			if live && probe.closedQueries == 0 {
				t.Error("live outside candidate skipped the closed-record provenance check")
			}
		})
	}
}

func TestRecordedExternalWorkOneScanPerPass(t *testing.T) {
	for _, lane := range []string{"legacy", "v2"} {
		t.Run(lane, func(t *testing.T) {
			f := newExternalWorkFixture(t, "external-claude", false)
			for range 2 {
				b, err := f.workStore.Create(beads.Bead{
					Title: "another external claim", Assignee: "another-external",
					Metadata: map[string]string{"gc.routed_to": "repo/worker", "gc.work_dir": f.dir},
				})
				if err != nil {
					t.Fatal(err)
				}
				if err := f.workStore.Update(b.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
					t.Fatal(err)
				}
			}
			f.pass(t, lane)
			if f.scans != 1 {
				t.Errorf("three recorded claims caused %d scans, want one per build/gather", f.scans)
			}
		})
	}
}
