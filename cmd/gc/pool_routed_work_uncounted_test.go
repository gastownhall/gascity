package main

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// uncountedTestConfig is one city-scope pool, min 0, max 5: an eligible
// template whenever it holds a default-probe target and nothing is partial.
func uncountedTestConfig() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents:    []config.Agent{{Name: "worker", StartCommand: "true", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}},
	}
}

func routedRow(id, typ, routedTo string) beads.Bead {
	return beads.Bead{ID: id, Title: id, Type: typ, Status: "open", Metadata: map[string]string{beadmeta.RoutedToMetadataKey: routedTo}}
}

// workerProbeRefs is DefaultProbeRefs giving the worker template the default-
// probe store keys keys.
func workerProbeRefs(keys ...string) map[string]map[string]struct{} {
	set := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		set[k] = struct{}{}
	}
	return map[string]map[string]struct{}{"worker": set}
}

// TestRoutedWorkUncountedGaps_HiddenStepAtZeroPool: an open, unassigned step
// routed to an eligible pool at zero desired sessions is invisible to the
// Ready probe, so the classifier names it HiddenFromReady with the row as
// the sample.
func TestRoutedWorkUncountedGaps_HiddenStepAtZeroPool(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted:     []beads.Bead{routedRow("gc-step", "step", "worker")},
		UnassignedRoutedRefs: []string{"city:test-city"},
		DefaultProbeRefs:     workerProbeRefs("city"),
	}
	got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false)
	want := []RoutedWorkUncountedGap{{
		Template: "worker", HiddenFromReady: 1,
		SampleBeadID: "gc-step", SampleBeadType: "step", SampleStoreRef: "city:test-city",
	}}
	if len(got) != 1 || got[0] != want[0] {
		t.Fatalf("gaps = %+v, want %+v", got, want)
	}
}

// uncountedEvents returns the agent.routed_work_uncounted events rec holds.
func uncountedEvents(rec *events.Fake) []events.Event {
	var out []events.Event
	for _, e := range rec.Events {
		if e.Type == events.AgentRoutedWorkUncounted {
			out = append(out, e)
		}
	}
	return out
}

func decodeUncounted(t *testing.T, e events.Event) events.RoutedWorkUncountedPayload {
	t.Helper()
	decoded, typed, err := events.DecodePayload(e.Type, e.Payload)
	if err != nil || !typed {
		t.Fatalf("DecodePayload(%s) = typed %v, err %v", e.Payload, typed, err)
	}
	p, ok := decoded.(events.RoutedWorkUncountedPayload)
	if !ok {
		t.Fatalf("payload is %T, want RoutedWorkUncountedPayload", decoded)
	}
	return p
}

// TestBuildDesiredState_RoutedWorkUncountedEventForHiddenStep: a standing
// step routed to a pool at zero is reported on every fresh build (level-
// triggered, no cross-build state) and stops once the row closes; the pool's
// desired count never moves, because the event is observability only.
func TestBuildDesiredState_RoutedWorkUncountedEventForHiddenStep(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	step, err := e.work.Create(beads.Bead{
		Title: "legacy recipe step routed to a pool", Type: "step", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	if err != nil {
		t.Fatalf("seed step: %v", err)
	}
	rec := events.NewFake()
	build := func() DesiredStateResult {
		now := time.Now().UTC()
		result := buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, now, e.cfg, runtime.NewFake(), e.leading(),
			e.rigs, newSessionBeadSnapshot(nil), nil, io.Discard)
		emitRoutedWorkUncountedEvents(rec, result.RoutedWorkUncountedGaps, now)
		return result
	}
	assertNoWorkerDesired := func(build int, result DesiredStateResult) {
		t.Helper()
		if got := result.ScaleCheckCounts["worker"]; got != 0 {
			t.Fatalf("build %d: worker scale-check count = %d, want 0", build, got)
		}
		for name, tp := range result.State {
			if tp.TemplateName == "worker" {
				t.Fatalf("build %d: desired worker session %q, want none", build, name)
			}
		}
	}

	for i := 1; i <= 2; i++ {
		assertNoWorkerDesired(i, build())
		got := uncountedEvents(rec)
		if len(got) != i {
			t.Fatalf("after build %d: %d routed_work_uncounted events, want %d", i, len(got), i)
		}
		ev := got[i-1]
		if ev.Subject != "worker" || ev.Actor != "gc" {
			t.Fatalf("build %d: event subject/actor = %q/%q, want worker/gc", i, ev.Subject, ev.Actor)
		}
		p := decodeUncounted(t, ev)
		if p.Template != "worker" || p.HiddenFromReady != 1 || p.OutsideProbeLegs != 0 || p.SampleBeadID != step.ID || p.SampleBeadType != "step" {
			t.Fatalf("build %d: payload = %+v, want worker hidden=1 outside=0 sample=%s/step", i, p, step.ID)
		}
	}

	if err := e.work.Close(step.ID); err != nil {
		t.Fatalf("close step: %v", err)
	}
	assertNoWorkerDesired(3, build())
	if got := uncountedEvents(rec); len(got) != 2 {
		t.Fatalf("after closing the step: %d routed_work_uncounted events, want still 2", len(got))
	}
}

// TestV2PassRecordsRoutedWorkUncountedOnChangeAndOncePerPatrol is the v2
// planner twin, whose passes come seconds apart: over hidden steps routed to
// a pool at zero, the first pass records the gap, an unchanged pass inside
// the patrol records nothing, a changed count records at once, an unchanged
// gap records again once a patrol has passed since its last record, a pass
// after the gap closes records nothing, and the same gap recurring inside the
// patrol records at once, because a closed gap is forgotten. No pass admits a
// create.
func TestV2PassRecordsRoutedWorkUncountedOnChangeAndOncePerPatrol(t *testing.T) {
	hiddenStep := func(id string) beads.Bead {
		b := routedDemandBead(id)
		b.Type = "step"
		return b
	}
	f := newObserveFixture(t, hiddenStep("gc-s1"))
	// pass advances the clock by d, runs one pass, checks it admitted no
	// create and that wantEvents events are recorded so far, and returns them.
	pass := func(name string, d time.Duration, wantEvents int) []events.Event {
		t.Helper()
		f.runPass(d)
		if rec := f.p.out.record.Load(); rec != nil {
			for _, k := range intentKeys(rec.Admitted) {
				if k == "create:" {
					t.Fatalf("%s: admitted a create for a hidden step", name)
				}
			}
		}
		got := uncountedEvents(f.ev)
		if len(got) != wantEvents {
			t.Fatalf("%s: %d routed_work_uncounted events, want %d", name, len(got), wantEvents)
		}
		return got
	}
	// wantLatest checks the latest event names the worker pool with hidden
	// hidden steps and sample, the least of their IDs, as its sample.
	wantLatest := func(name string, got []events.Event, hidden int, sample string) {
		t.Helper()
		ev := got[len(got)-1]
		if p := decodeUncounted(t, ev); ev.Subject != "worker" || p.HiddenFromReady != hidden || p.OutsideProbeLegs != 0 || p.SampleBeadID != sample {
			t.Fatalf("%s: event subject %q payload %+v, want worker hidden=%d sample=%s", name, ev.Subject, p, hidden, sample)
		}
	}

	wantLatest("first pass", pass("first pass", time.Second, 1), 1, "gc-s1")
	pass("unchanged pass inside the patrol", time.Second, 1)

	second, err := f.cache.Create(hiddenStep("gc-s2")) // the store mints the ID
	if err != nil {
		t.Fatalf("create a second step: %v", err)
	}
	both := min(second.ID, "gc-s1")
	wantLatest("changed count", pass("changed count", time.Second, 2), 2, both)
	pass("unchanged pass after the change", time.Second, 2)
	wantLatest("a patrol after the last record", pass("a patrol after the last record", f.p.patrol(), 3), 2, both)

	if err := f.cache.Close(second.ID); err != nil {
		t.Fatalf("close %s: %v", second.ID, err)
	}
	wantLatest("count back to one", pass("count back to one", time.Second, 4), 1, "gc-s1")
	if err := f.cache.Close("gc-s1"); err != nil {
		t.Fatalf("close gc-s1: %v", err)
	}
	pass("pass after the gap closed", time.Second, 4)
	if err := f.cache.Reopen("gc-s1"); err != nil {
		t.Fatalf("reopen gc-s1: %v", err)
	}
	wantLatest("the same gap recurring inside the patrol", pass("the same gap recurring inside the patrol", time.Second, 5), 1, "gc-s1")
}

// TestEmitRoutedWorkUncountedEvents records one typed event per gap, and
// nothing for a nil recorder or no gaps.
func TestEmitRoutedWorkUncountedEvents(t *testing.T) {
	gaps := []RoutedWorkUncountedGap{
		{Template: "alpha/worker", OutsideProbeLegs: 2, SampleBeadID: "gc-1", SampleBeadType: "task", SampleStoreRef: "rig:beta"},
		{Template: "worker", HiddenFromReady: 1, SampleBeadID: "gc-2", SampleBeadType: "molecule", SampleStoreRef: "city:test-city"},
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.FixedZone("x", 3600))
	emitRoutedWorkUncountedEvents(nil, gaps, now)

	rec := events.NewFake()
	emitRoutedWorkUncountedEvents(rec, nil, now)
	if len(rec.Events) != 0 {
		t.Fatalf("no gaps recorded %d events, want 0", len(rec.Events))
	}
	emitRoutedWorkUncountedEvents(rec, gaps, now)
	if len(rec.Events) != len(gaps) {
		t.Fatalf("recorded %d events, want %d", len(rec.Events), len(gaps))
	}
	for i, ev := range rec.Events {
		gap := gaps[i]
		if ev.Type != events.AgentRoutedWorkUncounted || ev.Actor != "gc" || ev.Subject != gap.Template || !ev.Ts.Equal(now) || ev.Ts.Location() != time.UTC {
			t.Fatalf("event %d envelope = %+v, want %s from gc on %s at %v UTC", i, ev, events.AgentRoutedWorkUncounted, gap.Template, now)
		}
		if ev.Message == "" {
			t.Fatalf("event %d has no message", i)
		}
		want := events.RoutedWorkUncountedPayload{
			Template: gap.Template, HiddenFromReady: gap.HiddenFromReady, OutsideProbeLegs: gap.OutsideProbeLegs,
			SampleBeadID: gap.SampleBeadID, SampleBeadType: gap.SampleBeadType, SampleStoreRef: gap.SampleStoreRef,
		}
		if got := decodeUncounted(t, ev); got != want {
			t.Fatalf("event %d payload = %+v, want %+v", i, got, want)
		}
	}
}

// outsideLegsCity is a rig pool alpha/worker (min 0, max 5) whose default
// probe reads its own rig and the city, and one open, unassigned task routed
// to it that lives only in rig beta's store, which neither leg reads.
func outsideLegsCity(t *testing.T) (legAgreementEnv, beads.Bead) {
	t.Helper()
	e := newLegAgreementEnv(t, false, "alpha", "beta")
	e.cfg.Agents = []config.Agent{{Name: "worker", Dir: "alpha", StartCommand: "true", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}
	task, err := e.rigs["beta"].Create(beads.Bead{
		Title: "task routed to alpha's pool, filed in beta", Type: "task", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "alpha/worker"},
	})
	if err != nil {
		t.Fatalf("seed beta task: %v", err)
	}
	return e, task
}

// TestBuildDesiredState_RoutedWorkUncountedEventForTaskOutsideProbeLegs: a
// Ready-visible task routed to a rig pool at zero but resident in a store
// none of the pool's probe legs read is named OutsideProbeLegs, with the
// store it lives in as the sample's.
func TestBuildDesiredState_RoutedWorkUncountedEventForTaskOutsideProbeLegs(t *testing.T) {
	e, task := outsideLegsCity(t)
	now := time.Now().UTC()
	result := buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, now, e.cfg, runtime.NewFake(), e.leading(),
		e.rigs, newSessionBeadSnapshot(nil), nil, io.Discard)
	if got := result.ScaleCheckCounts["alpha/worker"]; got != 0 {
		t.Fatalf("alpha/worker scale-check count = %d, want 0 (beta is not one of its probe legs)", got)
	}
	rec := events.NewFake()
	emitRoutedWorkUncountedEvents(rec, result.RoutedWorkUncountedGaps, now)
	got := uncountedEvents(rec)
	if len(got) != 1 {
		t.Fatalf("%d routed_work_uncounted events (gaps %+v), want 1", len(got), result.RoutedWorkUncountedGaps)
	}
	p := decodeUncounted(t, got[0])
	if got[0].Subject != "alpha/worker" || p.OutsideProbeLegs != 1 || p.HiddenFromReady != 0 || p.SampleBeadID != task.ID || p.SampleStoreRef != "rig:beta" {
		t.Fatalf("event subject %q payload %+v, want alpha/worker outside=1 hidden=0 sample %s in rig:beta", got[0].Subject, p, task.ID)
	}
}

// TestAllocator_RoutedWorkUncountedGapsMatchLegacy: the v2 decide finds the
// same gaps as the legacy build over one city, for both classes.
func TestAllocator_RoutedWorkUncountedGapsMatchLegacy(t *testing.T) {
	e, task := outsideLegsCity(t)
	e.cfg.Agents = append(e.cfg.Agents, uncountedTestConfig().Agents...)
	step, err := e.work.Create(beads.Bead{
		Title: "legacy recipe step routed to the city pool", Type: "step", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	if err != nil {
		t.Fatalf("seed step: %v", err)
	}
	legacy := buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, time.Now().UTC(), e.cfg, runtime.NewFake(), e.leading(),
		e.rigs, newSessionBeadSnapshot(nil), nil, io.Discard).RoutedWorkUncountedGaps
	want := []RoutedWorkUncountedGap{
		{Template: "alpha/worker", OutsideProbeLegs: 1, SampleBeadID: task.ID, SampleBeadType: "task", SampleStoreRef: "rig:beta"},
		{Template: "worker", HiddenFromReady: 1, SampleBeadID: step.ID, SampleBeadType: "step", SampleStoreRef: "city:test-city"},
	}
	if !slices.Equal(legacy, want) {
		t.Fatalf("legacy gaps = %+v, want %+v", legacy, want)
	}

	v, err := gatherDemand(demandGatherEnv{CityName: e.cityName, CityPath: e.cityPath, Cfg: e.cfg, CityStore: e.leading(), RigStores: e.rigs}, nil)
	if err != nil {
		t.Fatalf("gatherDemand: %v", err)
	}
	f := newAllocFixture(t, e.cfg).sessions()
	f.in.CityPath, f.in.CityName, f.in.Demand = e.cityPath, e.cityName, v
	if got := f.decide().RoutedWorkUncountedGaps; !slices.Equal(got, legacy) {
		t.Fatalf("v2 gaps = %+v, want legacy's %+v", got, legacy)
	}
}

// TestRoutedWorkUncountedGaps_ProbeKeysNormalizeOntoRowRefs: a cold-wake
// probe names a rig leg by its bare rig name and a class-binding leg as the
// city, so a task in either is inside the probed legs, and one in another
// rig is outside them.
func TestRoutedWorkUncountedGaps_ProbeKeysNormalizeOntoRowRefs(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "alpha", Path: t.TempDir()}, {Name: "beta", Path: t.TempDir()}},
		Agents:    []config.Agent{{Name: "worker", Dir: "alpha", StartCommand: "true", MaxActiveSessions: intPtr(5)}},
	}
	in := collectedDemand{
		UnassignedRouted: []beads.Bead{
			routedRow("gc-in-rig", "task", "alpha/worker"),
			routedRow("gc-in-binding", "task", "alpha/worker"),
			routedRow("gc-in-beta", "task", "alpha/worker"),
		},
		UnassignedRoutedRefs: []string{"rig:alpha", "class:work", "rig:beta"},
		DefaultProbeRefs: defaultProbeRefsByTemplate([]defaultScaleCheckTarget{
			{template: "alpha/worker", storeKey: "alpha"},
			{template: "alpha/worker", storeKey: "city", classBinding: true},
		}),
	}
	got := routedWorkUncountedGaps(cfg, in, nil, false)
	want := []RoutedWorkUncountedGap{{Template: "alpha/worker", OutsideProbeLegs: 1, SampleBeadID: "gc-in-beta", SampleBeadType: "task", SampleStoreRef: "rig:beta"}}
	if !slices.Equal(got, want) {
		t.Fatalf("gaps = %+v, want %+v", got, want)
	}
}

// TestRoutedWorkUncountedGaps_ReadyExcludedNonScaffoldingRowsAreNeverGaps:
// gate, convoy and message rows are Ready-excluded waits and bookkeeping, not
// pool demand, so they never count even outside every probe leg; a
// Ready-visible task among them still counts, and only it.
func TestRoutedWorkUncountedGaps_ReadyExcludedNonScaffoldingRowsAreNeverGaps(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted: []beads.Bead{
			routedRow("gc-msg", "message", "worker"),
			routedRow("gc-gate", "gate", "worker"),
			routedRow("gc-convoy", "convoy", "worker"),
		},
		UnassignedRoutedRefs: []string{"rig:beta", "rig:beta", "rig:beta"},
		DefaultProbeRefs:     workerProbeRefs("rig:alpha"),
	}
	if got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false); len(got) != 0 {
		t.Fatalf("gaps = %+v, want none: no Ready-excluded non-scaffolding row is pool demand", got)
	}

	in.UnassignedRouted = append(in.UnassignedRouted, routedRow("gc-task", "task", "worker"))
	in.UnassignedRoutedRefs = append(in.UnassignedRoutedRefs, "rig:beta")
	got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false)
	want := RoutedWorkUncountedGap{
		Template: "worker", OutsideProbeLegs: 1,
		SampleBeadID: "gc-task", SampleBeadType: "task", SampleStoreRef: "rig:beta",
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("gaps = %+v, want only the task row: %+v", got, want)
	}
}

// TestRoutedWorkUncountedGaps_MoleculeInProbedLegIsHidden: Ready excludes a
// molecule the same way it excludes a step, so a routed molecule in a probed
// leg is HiddenFromReady.
func TestRoutedWorkUncountedGaps_MoleculeInProbedLegIsHidden(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted:     []beads.Bead{routedRow("gc-mol", "molecule", "worker")},
		UnassignedRoutedRefs: []string{"city:test-city"},
		DefaultProbeRefs:     workerProbeRefs("city"),
	}
	got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false)
	want := RoutedWorkUncountedGap{
		Template: "worker", HiddenFromReady: 1,
		SampleBeadID: "gc-mol", SampleBeadType: "molecule", SampleStoreRef: "city:test-city",
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("gaps = %+v, want %+v", got, want)
	}
}

// TestRoutedWorkUncountedGaps_SampleIsLeastRowByStoreRefThenID: the sample
// is the counted row with the least raw store ref, then bead ID, in whatever
// order the rows were collected. A cached List returns rows in map order, so
// a sample taken in collection order could name another row on every pass
// over the same rows.
func TestRoutedWorkUncountedGaps_SampleIsLeastRowByStoreRefThenID(t *testing.T) {
	rows := []beads.Bead{
		routedRow("gc-a", "task", "worker"),
		routedRow("gc-s2", "step", "worker"),
		routedRow("gc-s1", "step", "worker"),
	}
	refs := []string{"rig:beta", "city:test-city", "city:test-city"}
	want := RoutedWorkUncountedGap{
		Template: "worker", HiddenFromReady: 2, OutsideProbeLegs: 1,
		SampleBeadID: "gc-s1", SampleBeadType: "step", SampleStoreRef: "city:test-city",
	}
	for _, reversed := range []bool{false, true} {
		in := collectedDemand{
			UnassignedRouted:     slices.Clone(rows),
			UnassignedRoutedRefs: slices.Clone(refs),
			DefaultProbeRefs:     workerProbeRefs("city"),
		}
		if reversed {
			slices.Reverse(in.UnassignedRouted)
			slices.Reverse(in.UnassignedRoutedRefs)
		}
		got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false)
		if len(got) != 1 || got[0] != want {
			t.Fatalf("reversed=%t: gaps = %+v, want %+v", reversed, got, want)
		}
	}
}

// TestRoutedWorkUncountedGaps_RowsServedByNoEligibleTemplateAreNotGaps: a row
// routed to another pool is that pool's question, not this one's gap.
func TestRoutedWorkUncountedGaps_RowsServedByNoEligibleTemplateAreNotGaps(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted: []beads.Bead{
			routedRow("gc-other-task", "task", "other-pool"),
			routedRow("gc-other-step", "step", "other-pool"),
		},
		UnassignedRoutedRefs: []string{"rig:beta", "city:test-city"},
		DefaultProbeRefs:     workerProbeRefs("rig:alpha"),
	}
	if got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false); len(got) != 0 {
		t.Fatalf("gaps = %+v, want none: neither row is routed to an eligible pool", got)
	}
}

// TestRoutedWorkUncountedGaps_ControlKindRowsAreNeverGaps: control work routed
// to an eligible pool belongs to openControlDispatcherDemand, so neither a
// control step in a probed leg nor a control task outside every leg counts.
func TestRoutedWorkUncountedGaps_ControlKindRowsAreNeverGaps(t *testing.T) {
	controlStep := routedRow("gc-ctl-step", "step", "worker")
	controlStep.Metadata[beadmeta.KindMetadataKey] = beadmeta.KindCheck
	controlTask := routedRow("gc-ctl-task", "task", "worker")
	controlTask.Metadata[beadmeta.KindMetadataKey] = beadmeta.KindCheck
	in := collectedDemand{
		UnassignedRouted:     []beads.Bead{controlStep, controlTask},
		UnassignedRoutedRefs: []string{"city:test-city", "rig:beta"},
		DefaultProbeRefs:     workerProbeRefs("city"),
	}
	if got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{}, false); len(got) != 0 {
		t.Fatalf("gaps = %+v, want none: control-kind rows are dispatcher work", got)
	}
}

// TestRoutedWorkUncountedGaps_MaxZeroPoolIsNotAGap: a pool that can hold no
// session, by its own max or a workspace-inherited one, is not eligible.
func TestRoutedWorkUncountedGaps_MaxZeroPoolIsNotAGap(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted:     []beads.Bead{routedRow("gc-step", "step", "worker")},
		UnassignedRoutedRefs: []string{"city:test-city"},
		DefaultProbeRefs:     workerProbeRefs("city"),
	}
	cfg := uncountedTestConfig()
	cfg.Agents[0].MaxActiveSessions = intPtr(0)
	if got := routedWorkUncountedGaps(cfg, in, map[string]int{}, false); len(got) != 0 {
		t.Fatalf("gaps = %+v, want none for max_active_sessions=0", got)
	}

	cfg.Agents[0].MaxActiveSessions = nil
	cfg.Workspace.MaxActiveSessions = intPtr(0)
	if got := routedWorkUncountedGaps(cfg, in, map[string]int{}, false); len(got) != 0 {
		t.Fatalf("gaps = %+v, want none for a workspace-inherited max of 0", got)
	}
}

// buildUncountedEvents runs one fresh legacy build over e and returns the
// build and the agent.routed_work_uncounted events it emits.
func buildUncountedEvents(t *testing.T, e legAgreementEnv) (DesiredStateResult, []events.Event) {
	t.Helper()
	now := time.Now().UTC()
	result := buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, now, e.cfg, runtime.NewFake(), e.leading(),
		e.rigs, newSessionBeadSnapshot(nil), nil, io.Discard)
	rec := events.NewFake()
	emitRoutedWorkUncountedEvents(rec, result.RoutedWorkUncountedGaps, now)
	return result, uncountedEvents(rec)
}

// TestBuildDesiredState_BlockedTaskInProbedLegGivesNoRoutedWorkUncounted: a
// task routed to a pool at zero that an open blocks dependency keeps from
// being ready lives in a leg the probe reads; the blocker is why it waits,
// not a blind spot, so no event names it.
func TestBuildDesiredState_BlockedTaskInProbedLegGivesNoRoutedWorkUncounted(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	blocker, err := e.work.Create(beads.Bead{Title: "unrouted blocker", Type: "task", Status: "open"})
	if err != nil {
		t.Fatalf("seed blocker: %v", err)
	}
	blocked, err := e.work.Create(beads.Bead{
		Title: "routed task waiting on its blocker", Type: "task", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	if err != nil {
		t.Fatalf("seed blocked task: %v", err)
	}
	if err := e.work.DepAdd(blocked.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("add blocks dep: %v", err)
	}
	result, got := buildUncountedEvents(t, e)
	if n := result.ScaleCheckCounts["worker"]; n != 0 {
		t.Fatalf("worker scale-check count = %d, want 0 (the routed task is blocked)", n)
	}
	if len(got) != 0 {
		t.Fatalf("%d routed_work_uncounted events (gaps %+v), want none", len(got), result.RoutedWorkUncountedGaps)
	}
}

// TestBuildDesiredState_RoutedWorkUncountedSilentWhenPoolWantsSessions: a
// routed step beside a ready routed task gives the pool a desired session,
// so the step is not reported though the Ready probe cannot see it.
func TestBuildDesiredState_RoutedWorkUncountedSilentWhenPoolWantsSessions(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	for _, typ := range []string{"step", "task"} {
		if _, err := e.work.Create(beads.Bead{
			Title: typ + " routed to the pool", Type: typ, Status: "open",
			Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
		}); err != nil {
			t.Fatalf("seed %s: %v", typ, err)
		}
	}
	result, got := buildUncountedEvents(t, e)
	if n := result.ScaleCheckCounts["worker"]; n == 0 {
		t.Fatalf("worker scale-check count = 0, want the ready task counted")
	}
	if len(got) != 0 {
		t.Fatalf("%d routed_work_uncounted events (gaps %+v), want none while the pool wants sessions", len(got), result.RoutedWorkUncountedGaps)
	}
}

// TestBuildDesiredState_RoutedWorkUncountedSilentForSuspendedAgent: a
// suspended agent is held at zero on purpose, so a step routed to it is not
// reported.
func TestBuildDesiredState_RoutedWorkUncountedSilentForSuspendedAgent(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	e.cfg.Agents[0].Suspended = true
	if _, err := e.work.Create(beads.Bead{
		Title: "step routed to a suspended pool", Type: "step", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	result, got := buildUncountedEvents(t, e)
	if len(got) != 0 {
		t.Fatalf("%d routed_work_uncounted events (gaps %+v), want none for a suspended agent", len(got), result.RoutedWorkUncountedGaps)
	}
}

// TestRoutedWorkUncountedGaps_SilentWhenDemandReadPartial: a partial read of
// the template's demand (its default, custom or named probe, or the routed
// census itself), a partial assigned-work or session census read, which can
// drop a pool's live work from its desired count, or a nonzero desired count
// means the build cannot say the routed step is uncounted, so the classifier
// names no gap.
func TestRoutedWorkUncountedGaps_SilentWhenDemandReadPartial(t *testing.T) {
	base := func() collectedDemand {
		return collectedDemand{
			UnassignedRouted:     []beads.Bead{routedRow("gc-step", "step", "worker")},
			UnassignedRoutedRefs: []string{"city:test-city"},
			DefaultProbeRefs:     workerProbeRefs("city"),
		}
	}
	if got := routedWorkUncountedGaps(uncountedTestConfig(), base(), nil, false); len(got) != 1 {
		t.Fatalf("control: gaps = %+v, want one", got)
	}
	partial := map[string]bool{"worker": true}
	cases := []struct {
		name         string
		mutate       func(*collectedDemand)
		poolDesired  map[string]int
		storePartial bool
	}{
		{name: "default probe partial", mutate: func(c *collectedDemand) { c.DefaultPartials = partial }},
		{name: "custom probe partial", mutate: func(c *collectedDemand) { c.CustomPartials = partial }},
		{name: "named probe partial", mutate: func(c *collectedDemand) { c.NamedPartials = partial }},
		{name: "routed census partial", mutate: func(c *collectedDemand) { c.UnassignedRoutedPartial = true }},
		{name: "assigned-work or session census partial", mutate: func(*collectedDemand) {}, storePartial: true},
		{name: "nonzero desired", mutate: func(*collectedDemand) {}, poolDesired: map[string]int{"worker": 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			tc.mutate(&in)
			if got := routedWorkUncountedGaps(uncountedTestConfig(), in, tc.poolDesired, tc.storePartial); len(got) != 0 {
				t.Fatalf("gaps = %+v, want none", got)
			}
		})
	}
}

// TestAllocator_RoutedWorkUncountedSilentWhenStoreReadPartial: the v2 decide
// passes its own partial read (an assigned-work or session census read, which
// puts the pass in modePartial) to the classifier, so a partial pass names no
// gap where a whole pass over the same city names the hidden step.
func TestAllocator_RoutedWorkUncountedSilentWhenStoreReadPartial(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	if _, err := e.work.Create(beads.Bead{
		Title: "legacy recipe step routed to the city pool", Type: "step", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	decide := func(storePartial bool) []RoutedWorkUncountedGap {
		t.Helper()
		v, err := gatherDemand(demandGatherEnv{CityName: e.cityName, CityPath: e.cityPath, Cfg: e.cfg, CityStore: e.leading(), RigStores: e.rigs}, nil)
		if err != nil {
			t.Fatalf("gatherDemand: %v", err)
		}
		v.StorePartial = storePartial
		f := newAllocFixture(t, e.cfg).sessions()
		f.in.CityPath, f.in.CityName, f.in.Demand = e.cityPath, e.cityName, v
		return f.decide().RoutedWorkUncountedGaps
	}
	if got := decide(false); len(got) != 1 || got[0].Template != "worker" {
		t.Fatalf("whole read: gaps = %+v, want the worker gap", got)
	}
	if got := decide(true); len(got) != 0 {
		t.Fatalf("partial assigned-work read: gaps = %+v, want none", got)
	}
}

// TestBuildDesiredState_RoutedWorkUncountedSilentWhenSessionSnapshotPartial is
// the legacy twin for the session census: a build whose session bead snapshot
// failed to load reads its own result as partial (SessionQueryPartial, with
// the assigned-work read whole), so it names no gap where a build over a whole
// snapshot of the same city names the hidden step.
func TestBuildDesiredState_RoutedWorkUncountedSilentWhenSessionSnapshotPartial(t *testing.T) {
	e := newLegAgreementEnv(t, false)
	e.cfg.Agents = uncountedTestConfig().Agents
	if _, err := e.work.Create(beads.Bead{
		Title: "legacy recipe step routed to the city pool", Type: "step", Status: "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	}); err != nil {
		t.Fatalf("seed step: %v", err)
	}
	build := func(snapshot *sessionBeadSnapshot) DesiredStateResult {
		return buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, time.Now().UTC(), e.cfg, runtime.NewFake(), e.leading(),
			e.rigs, snapshot, nil, io.Discard)
	}
	if got := build(newSessionBeadSnapshot(nil)).RoutedWorkUncountedGaps; len(got) != 1 || got[0].Template != "worker" {
		t.Fatalf("whole snapshot: gaps = %+v, want the worker gap", got)
	}
	result := build(newSessionBeadSnapshotWithError(errors.New("session list timed out")))
	if result.StoreQueryPartial || !result.SessionQueryPartial {
		t.Fatalf("StoreQueryPartial=%t SessionQueryPartial=%t, want only the session census partial", result.StoreQueryPartial, result.SessionQueryPartial)
	}
	if got := result.RoutedWorkUncountedGaps; len(got) != 0 {
		t.Fatalf("partial session snapshot: gaps = %+v, want none", got)
	}
}

// aliasedRigCity is the city pool worker (min 0, max 5) on a city whose rig
// alpha store aliases the city store as a distinct Store (aliasStore: a legacy
// shared file store, or a rig whose bd walk-up reaches the city DB), so the
// routed-work read lists each city row twice, once per leg. The city store
// holds a step routed to worker and a task routed to worker that an unrouted
// blocker keeps from being ready.
func aliasedRigCity(t *testing.T) (legAgreementEnv, beads.Bead) {
	t.Helper()
	e := newLegAgreementEnv(t, false, "alpha")
	e.cfg.Agents = uncountedTestConfig().Agents
	e.rigs["alpha"] = aliasStore{e.work}
	routed := func(title, typ string) beads.Bead {
		t.Helper()
		b, err := e.work.Create(beads.Bead{
			Title: title, Type: typ, Status: "open",
			Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
		})
		if err != nil {
			t.Fatalf("seed %s: %v", title, err)
		}
		return b
	}
	step := routed("legacy recipe step routed to the city pool", "step")
	blocked := routed("routed task waiting on its blocker", "task")
	blocker, err := e.work.Create(beads.Bead{Title: "unrouted blocker", Type: "task", Status: "open"})
	if err != nil {
		t.Fatalf("seed blocker: %v", err)
	}
	if err := e.work.DepAdd(blocked.ID, blocker.ID, "blocks"); err != nil {
		t.Fatalf("add blocks dep: %v", err)
	}
	return e, step
}

// TestRoutedWorkUncountedGaps_AliasedRigStoreCountsEachBeadOnce: the step
// listed by both legs counts once, and the blocked task is not outside the
// probe legs, because one of the legs that listed it is the city leg the
// probe reads. The legacy build and the v2 gather and decide agree.
func TestRoutedWorkUncountedGaps_AliasedRigStoreCountsEachBeadOnce(t *testing.T) {
	e, step := aliasedRigCity(t)
	want := []RoutedWorkUncountedGap{{
		Template: "worker", HiddenFromReady: 1,
		SampleBeadID: step.ID, SampleBeadType: "step", SampleStoreRef: "city:test-city",
	}}

	legacy := buildDesiredStateWithSessionBeads(e.cityName, e.cityPath, time.Now().UTC(), e.cfg, runtime.NewFake(), e.leading(),
		e.rigs, newSessionBeadSnapshot(nil), nil, io.Discard).RoutedWorkUncountedGaps
	if !slices.Equal(legacy, want) {
		t.Fatalf("legacy gaps = %+v, want %+v", legacy, want)
	}

	v, err := gatherDemand(demandGatherEnv{CityName: e.cityName, CityPath: e.cityPath, Cfg: e.cfg, CityStore: e.leading(), RigStores: e.rigs}, nil)
	if err != nil {
		t.Fatalf("gatherDemand: %v", err)
	}
	// The aliasing reached the classifier: both legs listed the step.
	var stepRefs []string
	for i, b := range v.Collected.UnassignedRouted {
		if b.ID == step.ID && i < len(v.Collected.UnassignedRoutedRefs) {
			stepRefs = append(stepRefs, v.Collected.UnassignedRoutedRefs[i])
		}
	}
	slices.Sort(stepRefs)
	if want := []string{"city:test-city", "rig:alpha"}; !slices.Equal(stepRefs, want) {
		t.Fatalf("step %s collected under refs %v, want %v", step.ID, stepRefs, want)
	}
	f := newAllocFixture(t, e.cfg).sessions()
	f.in.CityPath, f.in.CityName, f.in.Demand = e.cityPath, e.cityName, v
	if got := f.decide().RoutedWorkUncountedGaps; !slices.Equal(got, want) {
		t.Fatalf("v2 gaps = %+v, want %+v", got, want)
	}
}
