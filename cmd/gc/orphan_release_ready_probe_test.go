package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// Orphan release over a summary partial only in its Ready probes
// (allocSummary.PartialReadyProbeOnly, INC-016). The Ready probes return
// work rows, never holders, and every row the release can act on comes from
// the collection's other three reads, so a Ready-only failure can only leave
// rows out of what a whole read would release.

var errProbeDown = errors.New("probe: read failed")

// faultDemandReads is legacy's reads with one fault: a failed or panicking
// read of one kind.
type faultDemandReads struct {
	legacyDemandReads
	cachedStatus string // the cached List status that fails
	cachedErr    error
	rawOpenErr   error
	readyErr     error
	panicCached  bool // the failing cached List panics instead
	panicReady   bool
	readyCalls   int
}

func (r *faultDemandReads) Cached(store beads.Store, query beads.ListQuery) ([]beads.Bead, error) {
	if r.cachedStatus != "" && query.Status == r.cachedStatus {
		if r.panicCached {
			panic("probe: cached List")
		}
		return nil, r.cachedErr
	}
	return r.legacyDemandReads.Cached(store, query)
}

func (r *faultDemandReads) RawOpen(store beads.Store) ([]beads.Bead, error) {
	if r.rawOpenErr != nil {
		return nil, r.rawOpenErr
	}
	return r.legacyDemandReads.RawOpen(store)
}

func (r *faultDemandReads) ReadyAll(store beads.Store) ([]beads.Bead, error) {
	r.readyCalls++
	if r.panicReady {
		panic("probe: Ready")
	}
	if r.readyErr != nil {
		return nil, r.readyErr
	}
	return r.legacyDemandReads.ReadyAll(store)
}

// Kills: a collection that reports Ready-only partial when a release input
// failed, and one that reports a Ready failure as a release input's. Each
// failure alone: only a failure (hard, partial or a panic) in the Ready
// handoff pass leaves the release inputs whole.
func TestAssignedWorkCollectionMarksReadyProbeOnlyPartial(t *testing.T) {
	partialErr := &beads.PartialResultError{Op: "probe", Err: errProbeDown}
	for _, tc := range []struct {
		name           string
		reads          faultDemandReads
		refuse         bool
		partial        bool
		releasePartial bool
	}{
		{name: "whole"},
		{name: "Ready fails hard", reads: faultDemandReads{readyErr: errProbeDown}, partial: true},
		{name: "Ready partial", reads: faultDemandReads{readyErr: partialErr}, partial: true},
		{name: "Ready panics", reads: faultDemandReads{panicReady: true}, partial: true},
		{name: "cached in_progress fails", reads: faultDemandReads{cachedStatus: "in_progress", cachedErr: errProbeDown}, partial: true, releasePartial: true},
		{name: "cached in_progress partial", reads: faultDemandReads{cachedStatus: "in_progress", cachedErr: partialErr}, partial: true, releasePartial: true},
		{name: "cached in_progress panics", reads: faultDemandReads{cachedStatus: "in_progress", panicCached: true}, partial: true, releasePartial: true},
		{name: "raw open fails", reads: faultDemandReads{rawOpenErr: errProbeDown}, partial: true, releasePartial: true},
		{name: "raw open partial", reads: faultDemandReads{rawOpenErr: partialErr}, partial: true, releasePartial: true},
		{name: "raw open skipped by the backoff", reads: faultDemandReads{rawOpenErr: fmt.Errorf("%w", errDemandLiveReadBackedOff)}, partial: true, releasePartial: true},
		{name: "cached open fails", reads: faultDemandReads{cachedStatus: "open", cachedErr: errProbeDown}, partial: true, releasePartial: true},
		{name: "leg set refused", refuse: true, partial: true, releasePartial: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := ""
			if tc.refuse {
				cityPath = t.TempDir()
				resetCLIStorageRoutes(t)
				resetCLIResidencyBindings()
				t.Cleanup(resetCLIResidencyBindings)
				entry := cliStorageRoutesEntryFor(filepath.Clean(cityPath))
				entry.once.Do(func() { entry.routes = refusingStorageRoutes("infra", errStorageRefusedForTest{}) })
			}
			store := beads.NewMemStoreFrom(0, []beads.Bead{
				{ID: "gc-ip", Title: "ip", Type: "task", Status: "in_progress", Assignee: "worker-dead", Metadata: map[string]string{"gc.routed_to": "worker"}},
				{ID: "gc-ready", Title: "ready", Type: "task", Status: "open", Assignee: "worker-live"},
			}, nil)
			sessions := assigneeSessions(t, store, "worker-live")
			reads := tc.reads
			cache := newReadyDemandCacheWithReads(&reads)
			_, _, _, _, partial := collectAssignedWorkBeadsWithStores(cityPath, orphanCfg(), store, nil, nil, sessions, cache)
			if partial != tc.partial || cache.releaseInputsPartial() != tc.releasePartial {
				t.Fatalf("partial=%t release inputs partial=%t, want %t and %t", partial, cache.releaseInputsPartial(), tc.partial, tc.releasePartial)
			}
			if !tc.refuse && reads.readyCalls == 0 {
				t.Fatal("fixture: the Ready handoff pass never ran")
			}
		})
	}
}

// Kills: orphan release gated on a Ready-only partial summary, and the
// exemption reaching a summary whose census or release inputs were not
// whole. The summary is built as a pass builds it (newAllocSummary): only a
// complete census, release inputs read whole and a partial assigned-work
// read release the orphan; any one of those failing holds it.
func TestOrphanReleaseRunsOverAReadyProbeOnlyPartialSummary(t *testing.T) {
	ok := censusStore(censusSession("gc-1", map[string]string{"state": "active"}))
	down := censusErrStore{censusStore(), errors.New("down")}
	partialLeg := censusErrStore{censusStore(), &beads.PartialResultError{Op: "list", Err: errors.New("down")}}
	for _, tc := range []struct {
		name           string
		legs           []classStoreCandidate
		demand         demandView
		readyProbeOnly bool
		release        bool
	}{
		{name: "whole", legs: censusLegs("class:sessions", ok), release: true},
		{name: "Ready probes only", legs: censusLegs("class:sessions", ok), demand: demandView{StorePartial: true}, readyProbeOnly: true, release: true},
		{name: "a release input partial", legs: censusLegs("class:sessions", ok), demand: demandView{StorePartial: true, ReleaseInputsPartial: true}},
		{name: "Ready probes only, a census leg down", legs: censusLegs("class:sessions", ok, "rig:a", down), demand: demandView{StorePartial: true}},
		{name: "Ready probes only, a census leg partial", legs: censusLegs("class:sessions", ok, "rig:a", partialLeg), demand: demandView{StorePartial: true}},
		{name: "census incomplete, work whole", legs: censusLegs("class:sessions", ok, "rig:a", down)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			orphan := orphanSummary(t, store)()
			v := tc.demand
			v.AssignedWork, v.AssignedStoreRefs = orphan.AssignedWork, orphan.AssignedStoreRefs
			sum := newAllocSummary(stepsTestNow, &World{Census: readCensus(t, stepsTestNow, tc.legs), Demand: v}, &allocDecision{})
			if sum.PartialReadyProbeOnly != tc.readyProbeOnly {
				t.Fatalf("PartialReadyProbeOnly = %t, want %t", sum.PartialReadyProbeOnly, tc.readyProbeOnly)
			}
			rec := events.NewFake()
			env := externalReadsEnv{Cfg: orphanCfg(), CityStore: store}
			lane, _ := newPoolStepsTestLane(env, func() *allocSummary { return sum }, nil)
			lane.events = rec
			lane.orphanRelease(context.Background(), env)
			got := mustGetTestBead(t, store, orphan.AssignedWork[0].ID)
			evts, _ := rec.List(events.Filter{Type: events.BeadDeadAssigneeReopened})
			if released := got.Status == "open" && got.Assignee == ""; released != tc.release || (len(evts) == 1) != tc.release {
				t.Errorf("status=%q assignee=%q events=%d, want released=%t", got.Status, got.Assignee, len(evts), tc.release)
			}
		})
	}
}

// Kills: the exemption reaching a step other than orphan release. Rolled
// back, the execution backstop starts its grace on an idle claim under a
// whole summary and not under a partial one, Ready-only or not; the ladder
// holds a restart under a Ready-only partial summary as under any partial
// one (testWorkLadderPartialSnapshotHoldsTheRestart).
func TestReadyProbeOnlyPartialStillHoldsTheLadderAndNudges(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		partial, readyProbeOnly bool
		marked                  bool
	}{
		{name: "whole", marked: true},
		{name: "partial", partial: true},
		{name: "Ready probes only", partial: true, readyProbeOnly: true},
	} {
		t.Run("nudges, "+tc.name, func(t *testing.T) {
			f := newExecutionBackstopFixture(t)
			f.now = stepsTestNow
			f.idleFor(t, 10*time.Minute)
			f.cfg.Daemon.WorkLadder = "off"
			sum := &allocSummary{
				At: stepsTestNow, Partial: tc.partial, PartialReadyProbeOnly: tc.readyProbeOnly,
				AssignedWork: []beads.Bead{f.work}, AssignedStores: []beads.Store{f.store}, AssignedStoreRefs: []string{""},
			}
			env := externalReadsEnv{Cfg: f.cfg, CityStore: f.store, SP: f.sp}
			lane, _ := newPoolStepsTestLane(env, func() *allocSummary { return sum }, func(executionStalledRequest) {})
			lane.workLadder(context.Background(), env)
			if got := f.sessionMeta(t, executionClaimNudgeWorkKey) == f.work.ID; got != tc.marked {
				t.Fatalf("execution backstop marked the claim = %t, want %t", got, tc.marked)
			}
		})
	}
	t.Run("ladder, Ready probes only", func(t *testing.T) {
		testWorkLadderPartialSnapshotHoldsTheRestart(t, false, true)
	})
}
