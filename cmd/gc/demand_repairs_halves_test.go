package main

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// The demand repairs step runs each half on the reads it needs: it is gated
// on the demand legs' open Lists (sourceDemandOpen), and its assigned half
// runs only while no demand leg's read is failing. Its lane-fed reads come
// from the lane's recording when it can serve them, so it does not re-read a
// failing Ready.

var errReadyBudget = errors.New("native Dolt read retry budget exhausted (context deadline exceeded)")

// Kills: the open-List gate reading a failed Ready as a failed open List, and
// one blind to an open List failure a kept result stands in for. Ready fails:
// the open-List step runs while the whole-leg step is skipped, both when the
// failed result is published as read and when it is kept in place of the last
// good one; an open List failure kept the same way skips both.
func TestExternalReadsOpenListStepRunsWhileOnlyReadyFails(t *testing.T) {
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
	awaitEveryRead(lane)
	var open, whole atomic.Int64
	lane.steps = []*laneStep{
		{name: "open", legs: sourceDemandOpen, run: func(context.Context, externalReadsEnv) { open.Add(1) }},
		{name: "whole", legs: sourceDemand, run: func(context.Context, externalReadsEnv) { whole.Add(1) }},
	}
	t0 := time.Date(2026, 12, 28, 22, 30, 0, 0, time.UTC)
	step := func(i int, openErr, readyErr error, wantOpen, wantWhole int64) {
		t.Helper()
		backing.fail(openErr, readyErr)
		passAndJoin(context.Background(), at(lane, t0.Add(time.Duration(i)*time.Second)))
		if open.Load() != wantOpen || whole.Load() != wantWhole {
			t.Fatalf("pass %d: open-List step ran %d times, whole-leg step %d; want %d and %d", i, open.Load(), whole.Load(), wantOpen, wantWhole)
		}
	}
	step(0, nil, errReadyBudget, 1, 0) // no good result yet: published as read
	step(1, nil, nil, 2, 1)
	step(2, nil, errReadyBudget, 3, 1) // the good result kept, Ready's failure on it
	src, _ := lane.recording().source(keyOf(sourceDemand, store))
	if !errors.Is(src.FailedRead, errReadyBudget) {
		t.Fatalf("fixture: the pass kept %+v, want the good result with Ready's failure", src)
	}
	step(3, errLiveDemandDown, nil, 3, 1) // the good result kept, the open List's failure on it
}

// Kills: the demand repairs step starved by a failing Ready (the gate on the
// whole leg), an assigned half run on it, and the step re-reading a failing
// Ready. The leg's open List answers and its Ready always fails, with the
// city's backoff published: the step runs every interval, its routed half
// repairs the routed row, its assigned half leaves the assigned row alone,
// and the store sees no Ready read but the lane's own (one per pass the
// backoff lets through, as in a lane with no step).
func TestDemandRepairsRoutedHalfRunsWhileReadyAllFails(t *testing.T) {
	counts := func(withStep bool) (runs int64, open, ready int, store beads.Store) {
		ctx := context.Background()
		cityPath := t.TempDir()
		h := newBackoffHarness()
		t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
		run := beads.Bead{ID: "ga-run", Title: "run", Type: "task", Status: "in_progress", Assignee: "worker-1", Metadata: clobberedWorkDir()}
		cache, backing := newLiveDemandStore(t, clobberedRoutedBead("ga-r1"), run)
		backing.fail(nil, errReadyBudget)
		cfg := demandReadsTestConfig()
		cfg.Workspace.Prefix = "ga"
		lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: cfg, CityStore: cache})
		awaitEveryRead(lane)
		var n atomic.Int64
		repairs := lane.steps[0]
		if repairs.name != "demand-repairs" || repairs.legs != sourceDemandOpen {
			t.Fatalf("the lane's first step is %s on legs %d, want demand-repairs on the open Lists", repairs.name, repairs.legs)
		}
		orig := repairs.run
		repairs.run = func(ctx context.Context, env externalReadsEnv) { n.Add(1); orig(ctx, env) }
		if !withStep {
			lane.steps = nil
		}
		for i := 0; i < 12; i++ {
			passAndJoin(ctx, at(lane, h.at(time.Duration(i)*time.Minute)))
		}
		open, ready = backing.reads()
		return n.Load(), open, ready, backing.Store
	}
	runs, open, ready, store := counts(true)
	if runs != 12 {
		t.Fatalf("the demand repairs step ran %d times in 12 one-minute passes, want 12", runs)
	}
	wantRepaired(t, store, "ga-r1")
	if b, _ := store.Get("ga-run"); b.Metadata[beadmeta.WorkDirMetadataKey] != clobberPoolSlot {
		t.Fatalf("ga-run work dir = %q: the assigned half ran on a failing Ready", b.Metadata[beadmeta.WorkDirMetadataKey])
	}
	_, laneOpen, laneReady, _ := counts(false)
	if open != laneOpen || ready != laneReady {
		t.Fatalf("with the step the store saw %d open Lists and %d Readies, the lane alone %d and %d: the step read the leg live", open, ready, laneOpen, laneReady)
	}
}

// Kills: the step reading a lane-fed leg live when the recording holds a
// good read of it. With no backoff the lane reads the leg once per pass; the
// step adds no read of it: healthy, both halves run and the assigned half
// probes Ready from the recording; with Ready failing, the routed half runs
// alone. A run the recording cannot serve reads the open List live through
// the backoff and still no Ready.
func TestDemandRepairsReadALaneFedLegOnlyThroughTheRecording(t *testing.T) {
	for _, readyErr := range []error{nil, errReadyBudget} {
		t.Run(fmt.Sprint(readyErr), func(t *testing.T) {
			store, backing := newLiveDemandStore(t, routedDemandBead("ga-r1"), assignedWorkflowRoot("ga-root", "worker-1"))
			// A session gives the assigned half an assignee to probe Ready for.
			sessions := assigneeSessions(t, store, "worker-a")
			backing.fail(nil, readyErr)
			lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: t.TempDir(), Cfg: demandReadsTestConfig(), CityStore: store, Sessions: sessions})
			awaitEveryRead(lane)
			var runs atomic.Int64
			orig := lane.steps[0].run
			lane.steps[0].run = func(ctx context.Context, env externalReadsEnv) { runs.Add(1); orig(ctx, env) }
			t0 := time.Date(2026, 12, 28, 22, 30, 0, 0, time.UTC)
			for i := 0; i < 4; i++ {
				passAndJoin(context.Background(), at(lane, t0.Add(time.Duration(i)*time.Minute)))
			}
			if runs.Load() != 4 {
				t.Fatalf("the step ran %d times, want 4", runs.Load())
			}
			wantReads(t, backing, "after 4 passes and their repairs runs", 4, 4)
			// A run whose recording predates its last run reads the open List
			// live and Ready not at all.
			lane.demandRepairs(context.Background(), externalReadsEnv{CityPath: t.TempDir(), Cfg: demandReadsTestConfig(), CityStore: store, Sessions: sessions})
			wantReads(t, backing, "after a run on a recording older than the last run", 5, 4)
		})
	}
}

// Kills: the routed half served from the recording after the assigned half
// wrote. The lane's pass records the leg; the step's assigned repair of
// ga-run moves ga-moved into the unassigned routed set, so the routed half
// must read the store live, after the write, and repair ga-moved.
func TestDemandRepairsReadTheRoutedHalfLiveAfterAnAssignedWrite(t *testing.T) {
	env, backing := newOneReadEnv(t,
		beads.Bead{ID: "ga-run", Title: "run", Type: "task", Status: "in_progress", Assignee: "worker-1", Metadata: clobberedWorkDir()},
		beads.Bead{ID: "ga-moved", Title: "moved", Type: "task", Status: "open"},
	)
	backing.onWriteID = "ga-run"
	backing.onWrite = func(s beads.Store) {
		if err := s.SetMetadataBatch("ga-moved", clobberedRoutedBead("ga-moved").Metadata); err != nil {
			t.Errorf("fixture: route ga-moved: %v", err)
		}
	}
	lane, _ := newTestBackstopLane(env)
	awaitEveryRead(lane)
	passAndJoin(context.Background(), at(lane, time.Date(2026, 12, 28, 22, 30, 0, 0, time.UTC)))
	wantRepaired(t, backing.Store, "ga-run") // the step's assigned half wrote
	if open, _ := backing.reads(); open != 2 {
		t.Fatalf("the store saw %d live open Lists, want 2: the lane's, then the routed half's after the write", open)
	}
	wantRepaired(t, backing.Store, "ga-moved")
}

// Kills: the assigned half's Ready not served from the recording (its rows
// lost, or read again live). ga-ready reaches the assigned collection only
// through its Ready probe; one pass and its repairs run repair it, and the
// store sees one Ready read, the lane's.
func TestDemandRepairsAssignedHalfTakesReadyFromTheRecording(t *testing.T) {
	ready := beads.Bead{ID: "ga-ready", Title: "ready", Type: "task", Status: "open", Assignee: "worker-a", Metadata: clobberedWorkDir()}
	store, backing := newLiveDemandStore(t, ready)
	sessions := assigneeSessions(t, store, "worker-a")
	cfg := demandReadsTestConfig()
	cfg.Workspace.Prefix = "ga"
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: t.TempDir(), Cfg: cfg, CityStore: store, Sessions: sessions})
	awaitEveryRead(lane)
	passAndJoin(context.Background(), at(lane, time.Date(2026, 12, 28, 22, 30, 0, 0, time.UTC)))
	wantRepaired(t, backing.Store, "ga-ready")
	if _, ready := backing.reads(); ready != 1 {
		t.Fatalf("the store saw %d live Readies, want 1: the lane's", ready)
	}
}
