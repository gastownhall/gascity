package main

import (
	"io"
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

func probeRefs(template string, keys ...string) map[string]map[string]struct{} {
	set := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		set[k] = struct{}{}
	}
	return map[string]map[string]struct{}{template: set}
}

// TestRoutedWorkUncountedGaps_HiddenStepAtZeroPool: an open, unassigned step
// routed to an eligible pool at zero desired sessions is invisible to the
// Ready probe, so the classifier names it HiddenFromReady with the row as
// the sample.
func TestRoutedWorkUncountedGaps_HiddenStepAtZeroPool(t *testing.T) {
	in := collectedDemand{
		UnassignedRouted:     []beads.Bead{routedRow("gc-step", "step", "worker")},
		UnassignedRoutedRefs: []string{"city:test-city"},
		DefaultProbeRefs:     probeRefs("worker", "city"),
	}
	got := routedWorkUncountedGaps(uncountedTestConfig(), in, map[string]int{})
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

// TestV2PassRecordsRoutedWorkUncountedForHiddenStep is the v2 planner twin:
// each pass over the standing step records one event naming the pool, a
// pass after the step closes records none, and no create is planned.
func TestV2PassRecordsRoutedWorkUncountedForHiddenStep(t *testing.T) {
	step := routedDemandBead("gc-s1")
	step.Type = "step"
	f := newObserveFixture(t, step)
	for i := 1; i <= 2; i++ {
		f.runPass(time.Second)
		got := uncountedEvents(f.ev)
		if len(got) != i {
			t.Fatalf("after pass %d: %d routed_work_uncounted events, want %d", i, len(got), i)
		}
		if p := decodeUncounted(t, got[i-1]); got[i-1].Subject != "worker" || p.HiddenFromReady != 1 || p.OutsideProbeLegs != 0 || p.SampleBeadID != "gc-s1" {
			t.Fatalf("pass %d: event subject %q payload %+v, want worker hidden=1 sample=gc-s1", i, got[i-1].Subject, p)
		}
		if d := f.p.out.record.Load(); d != nil {
			for _, k := range intentKeys(d.Admitted) {
				if k == "create:" {
					t.Fatalf("pass %d admitted a create for a hidden step", i)
				}
			}
		}
	}
	if err := f.cache.Close("gc-s1"); err != nil {
		t.Fatalf("close step: %v", err)
	}
	f.runPass(time.Second)
	if got := uncountedEvents(f.ev); len(got) != 2 {
		t.Fatalf("after closing the step: %d routed_work_uncounted events, want still 2", len(got))
	}
}

// TestEmitRoutedWorkUncountedEvents records one typed event per gap, and
// nothing for a nil recorder or no gaps.
func TestEmitRoutedWorkUncountedEvents(t *testing.T) {
	gaps := []RoutedWorkUncountedGap{
		{Template: "alpha/worker", HiddenFromReady: 2, SampleBeadID: "gc-1", SampleBeadType: "step", SampleStoreRef: "rig:alpha"},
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
			Template: gap.Template, HiddenFromReady: gap.HiddenFromReady,
			SampleBeadID: gap.SampleBeadID, SampleBeadType: gap.SampleBeadType, SampleStoreRef: gap.SampleStoreRef,
		}
		if got := decodeUncounted(t, ev); got != want {
			t.Fatalf("event %d payload = %+v, want %+v", i, got, want)
		}
	}
}
