package main

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/readywork"
)

// heldInputDemandSeed is one demand leg's rows: a native workflow whose input
// convoy tracks a member carrying a dispatch hold, a ready step of that
// workflow, and an unrelated plain ready row.
func heldInputDemandSeed() ([]beads.Bead, []beads.Dep) {
	return []beads.Bead{
		{ID: "gc-in", Title: "input", Type: "task", Status: "open", Labels: []string{beadmeta.HoldExternalLabel}},
		{ID: "gc-cv", Title: "input convoy", Type: "convoy", Status: "open"},
		{ID: "gc-root", Title: "workflow", Type: "task", Status: "in_progress", Metadata: map[string]string{
			beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
			beadmeta.InputConvoyIDMetadataKey: "gc-cv",
		}},
		{ID: "gc-step", Title: "graph step", Type: "task", Status: "open", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: "gc-root",
			beadmeta.RoutedToMetadataKey:   "worker",
		}},
		routedDemandBead("gc-plain"),
	}, []beads.Dep{
		{IssueID: "gc-cv", DependsOnID: "gc-in", Type: "tracks"},
	}
}

// wantDemandWithholds fails unless rows serve every id in served and none in
// withheld.
func wantDemandWithholds(t *testing.T, label string, rows []beads.Bead, withheld []string, served ...string) {
	t.Helper()
	got := idSet(rows)
	for _, id := range withheld {
		if got[id] {
			t.Errorf("%s counts %v: the held-input step %s contributes demand", label, sortedIDs(rows), id)
		}
	}
	for _, id := range served {
		if !got[id] {
			t.Errorf("%s counts %v: the plain ready row %s contributes no demand", label, sortedIDs(rows), id)
		}
	}
}

// TestControllerDemandCountsNoStepWhoseInputIsHeld (AC-2, #8832): a native
// step reaches its input only through its root's gc.input_convoy_id, so a
// ready read judging a row by its own edges counted a step whose input is
// held as demand, and a seat spawned for work it must not start. Every demand
// path now judges the workflow's input: legacy's live and cached snapshots
// and the backfill that merges them, and v2's lane recording, the cache's
// own-verdict rows of a split city's gate leg, and an exact leg's cache read
// after a refresh. A plain ready row still counts.
func TestControllerDemandCountsNoStepWhoseInputIsHeld(t *testing.T) {
	held := []string{"gc-step"}
	t.Run("legacy live and cached tiers", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, false, deps, seed...)
		cache := newReadyDemandCache().withCrossStoreGate("", demandReadsTestConfig(), store, nil, nil)
		rows, err := cache.cachedSnapshot(store, "city")
		if err != nil {
			t.Fatalf("cached snapshot: %v", err)
		}
		wantDemandWithholds(t, "the cached tier", rows, held, "gc-plain")
		rows, err = cache.liveSnapshot(store, "city")
		if err != nil {
			t.Fatalf("live snapshot: %v", err)
		}
		wantDemandWithholds(t, "the live tier", rows, held, "gc-plain")
	})
	t.Run("legacy backfill", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, backing := newDemandCacheDeps(t, false, deps, seed...)
		cache := newReadyDemandCache().withCrossStoreGate("", demandReadsTestConfig(), store, nil, nil)
		if _, err := cache.cachedSnapshot(store, "city"); err != nil {
			t.Fatalf("cached snapshot: %v", err)
		}
		backing.failLive.Store(true)
		rows, _ := cache.controllerDemandReady(store, "city")
		wantDemandWithholds(t, "the backfilled demand ready", rows, held, "gc-plain")
	})
	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	t.Run("v2 lane recording", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, false, deps, seed...)
		lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
		at(lane, now).pass(context.Background())
		rows, err := newV2DemandReads(now, lane.recording()).ReadyAll(store)
		if err != nil {
			t.Fatalf("v2 ReadyAll: %v", err)
		}
		wantDemandWithholds(t, "the recorded Ready", rows, held, "gc-plain")
	})
	t.Run("v2 exact leg cache after a refresh", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, true, deps, seed...)
		lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
		at(lane, now).pass(context.Background())
		if err := store.SetMetadata("gc-step", "demand.test", "refreshed"); err != nil {
			t.Fatalf("refresh the step: %v", err)
		}
		rows, err := newV2DemandReads(now, lane.recording()).ReadyAll(store)
		if err != nil {
			t.Fatalf("v2 ReadyAll: %v", err)
		}
		wantDemandWithholds(t, "the exact leg's cached Ready", rows, held, "gc-plain")
	})
	t.Run("v2 own-verdict rows of a gate leg", func(t *testing.T) {
		c := newGateLegCity(t)
		member, err := c.work.Create(beads.Bead{Title: "input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
		if err != nil {
			t.Fatal(err)
		}
		conv, err := c.work.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.work.DepAdd(conv.ID, member.ID, "tracks"); err != nil {
			t.Fatal(err)
		}
		c.prime()
		root, err := c.binding.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
			beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
			beadmeta.InputConvoyIDMetadataKey: conv.ID,
		}})
		if err != nil {
			t.Fatal(err)
		}
		inProgress := "in_progress"
		if err := c.binding.Update(root.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
			t.Fatal(err)
		}
		step := func() string {
			b, err := c.binding.Create(beads.Bead{Title: "graph step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}})
			if err != nil {
				t.Fatal(err)
			}
			return b.ID
		}
		recordedStep := step()
		plain, err := c.binding.Create(beads.Bead{Title: "plain", Type: "task"})
		if err != nil {
			t.Fatal(err)
		}
		gated := c.gated()
		rec := c.recording(gated)
		src := rec.Sources[keyOf(sourceDemand, c.binding)]
		src.Leg.InputHolds = readywork.NewInputAdmission(c.legs, nil).Record(context.Background(), gated)
		rec.Sources[keyOf(sourceDemand, c.binding)] = src
		// A step that turns ready after the recording reaches the pass only
		// through the cache's own verdict.
		lateStep := step()
		served, reads := c.served(rec)
		if reads != 0 {
			t.Errorf("the pass sent the binding's engine %d reads, want 0", reads)
		}
		wantDemandWithholds(t, "the gate leg's Ready", served, []string{recordedStep, lateStep}, plain.ID)
	})
}

// TestLegacyDemandInputAdmissionGivesUpAtTheGateDeadline (AC-2, #8832): the
// legacy pass judges each snapshot's workflow input under the cross-store
// gate's deadline, so a ledger that stops answering mid-chain cannot hold the
// pass. At crossStoreGateDeadline the snapshot is kept as handed, the held
// step included, and reported partial: the pass retains and blocks creates
// rather than under-counting demand.
func TestLegacyDemandInputAdmissionGivesUpAtTheGateDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		work := &hangingByIDStore{Store: beads.NewMemStoreFrom(0, seed, deps), release: make(chan struct{})}
		cache := newReadyDemandCache().withInputAdmission([]readywork.Leg{{Label: "city", Store: work}})
		var rows []beads.Bead
		for _, b := range seed {
			if b.ID == "gc-step" || b.ID == "gc-plain" {
				rows = append(rows, b)
			}
		}

		start := time.Now()
		got, err := cache.gateSnapshot(work, rows, nil)
		if waited := time.Since(start); waited != crossStoreGateDeadline {
			t.Errorf("the admission returned after %s, want the gate deadline %s", waited, crossStoreGateDeadline)
		}
		if !beads.IsPartialResult(err) || !errors.Is(err, errCrossStoreGateDeadline) {
			t.Errorf("admission error = %v, want a partial result naming the deadline", err)
		}
		wantDemandWithholds(t, "the stalled snapshot", got, nil, "gc-step", "gc-plain")
		close(work.release)
	})
}

// TestControllerDemandKeepsInputErroredRowsAsPartial (AC-11, #8832): an
// input-admission read error never under-counts demand. The legacy cache and
// v2's recorded holds both keep the row whose judgment failed and mark the
// pass partial; a plain ready row is served as ever.
func TestControllerDemandKeepsInputErroredRowsAsPartial(t *testing.T) {
	down := true
	wantKeptPartial := func(t *testing.T, label string, rows []beads.Bead, err error) {
		t.Helper()
		if !beads.IsPartialResult(err) {
			t.Errorf("%s err = %v, want a partial result", label, err)
		}
		wantDemandWithholds(t, label, rows, nil, "gc-step", "gc-plain")
	}
	t.Run("legacy live and cached tiers", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, false, deps, seed...)
		cache := newReadyDemandCache().withInputAdmission([]readywork.Leg{{Label: "work", Store: getFailingStore{Store: store, fail: &down}}})
		rows, err := cache.cachedSnapshot(store, "city")
		wantKeptPartial(t, "the cached tier", rows, err)
		rows, err = cache.liveSnapshot(store, "city")
		wantKeptPartial(t, "the live tier", rows, err)
	})
	t.Run("v2 recorded holds", func(t *testing.T) {
		now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, false, deps, seed...)
		lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
		at(lane, now).pass(context.Background())
		rec := lane.recording()
		key := keyOf(sourceDemand, store)
		src := rec.Sources[key]
		src.Leg.InputHolds = readywork.NewInputAdmission([]readywork.Leg{{Label: "work", Store: getFailingStore{Store: store, fail: &down}}}, nil).Record(context.Background(), src.Leg.ReadyAll)
		rec.Sources[key] = src
		rows, err := newV2DemandReads(now, rec).ReadyAll(store)
		wantKeptPartial(t, "the recorded Ready", rows, err)
	})
}

// TestLaneInputHoldsGiveUpAtTheGateDeadline (#9666 review): the lane judges a
// lane-fed leg's workflow input inside that leg's demand source, and an exact
// leg's in a source of its own. A judgment with no deadline held the leg's
// RawOpen and Ready back from the recording until it ended, and once its last
// recording aged past FreshFor the leg contributed no demand. The judgment is
// bounded by the cross-store gate's deadline: at crossStoreGateDeadline it
// records no holds and a partial error, and the pass then keeps every row, the
// held step included, and reads the leg partial rather than under-counting.
func TestLaneInputHoldsGiveUpAtTheGateDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		work := &hangingByIDStore{Store: beads.NewMemStoreFrom(0, seed, deps), release: make(chan struct{})}
		var r legRecording
		for _, b := range seed {
			if b.ID == "gc-step" || b.ID == "gc-plain" {
				r.ReadyAll = append(r.ReadyAll, b)
			}
		}
		start := time.Now()
		r.recordInputHolds(readywork.NewInputAdmission([]readywork.Leg{{Label: "city", Store: work}}, nil))
		if waited := time.Since(start); waited != crossStoreGateDeadline {
			t.Errorf("the lane's input judgment returned after %s, want the gate deadline %s", waited, crossStoreGateDeadline)
		}
		if !beads.IsPartialResult(r.InputHoldsErr) || !errors.Is(r.InputHoldsErr, errCrossStoreGateDeadline) {
			t.Errorf("recorded input-holds error = %v, want a partial result naming the deadline", r.InputHoldsErr)
		}
		if n := len(r.InputHolds.Held) + len(r.InputHolds.Admitted) + len(r.InputHolds.Errored); n != 0 {
			t.Errorf("a judgment cut off at its deadline recorded %d roots, want none: %+v", n, r.InputHolds)
		}
		close(work.release)
	})

	now := time.Date(2026, 10, 3, 12, 0, 0, 0, time.UTC)
	wantKeptPartial := func(t *testing.T, label string, rows []beads.Bead, err error) {
		t.Helper()
		if !beads.IsPartialResult(err) {
			t.Errorf("%s err = %v, want a partial result", label, err)
		}
		wantDemandWithholds(t, label, rows, nil, "gc-step", "gc-plain")
	}
	t.Run("v2 lane-fed leg", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, false, deps, seed...)
		lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
		at(lane, now).pass(context.Background())
		rec := lane.recording()
		key := keyOf(sourceDemand, store)
		src := rec.Sources[key]
		src.Leg.InputHolds = readywork.InputHolds{}
		src.Leg.InputHoldsErr = &beads.PartialResultError{Op: "test", Err: errCrossStoreGateDeadline}
		rec.Sources[key] = src
		rows, err := newV2DemandReads(now, rec).ReadyAll(store)
		wantKeptPartial(t, "the lane-fed leg's Ready", rows, err)
	})
	t.Run("v2 exact leg", func(t *testing.T) {
		seed, deps := heldInputDemandSeed()
		store, _ := newDemandCacheDeps(t, true, deps, seed...)
		lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
		at(lane, now).pass(context.Background())
		rec := lane.recording()
		key := keyOf(sourceInputHolds, store)
		src, ok := rec.Sources[key]
		if !ok {
			t.Fatalf("the lane recorded no input-holds source for the exact leg: %v", rec.Sources)
		}
		src.InputHolds, src.Err = readywork.InputHolds{}, errSourceTimeout
		rec.Sources[key] = src
		rows, err := newV2DemandReads(now, rec).ReadyAll(store)
		wantKeptPartial(t, "the exact leg's Ready", rows, err)
	})
}
