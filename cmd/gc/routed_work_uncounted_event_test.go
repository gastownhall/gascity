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

// TestCityRuntimeBuildDesiredStateRecordsRoutedWorkUncountedEvents drives the
// real CityRuntime.buildDesiredState emission site: while a hidden routed step
// stands, each fresh build records one event and keeps the pool at zero
// desired sessions; once the step closes, the next build records nothing.
//
// The city is split: every infrastructure class lives in one binding, and the
// step is filed there, where the build's routed-work read (the runtime plane's
// legs, which on a split city are the bindings) finds it in either test mode.
// Under the split-strict gate a step filed in a bare work store would sit on
// the work side of the gate's projection, out of that read's sight.
func TestCityRuntimeBuildDesiredStateRecordsRoutedWorkUncountedEvents(t *testing.T) {
	binding := beads.NewMemStore()
	cityPath := t.TempDir()
	rec := &capturingRecorder{}
	cr := &CityRuntime{
		cityName:            "test-city",
		cityPath:            cityPath,
		cfg:                 uncountedTestConfig(),
		sp:                  runtime.NewFake(),
		standaloneCityStore: beads.NewMemStore(),
		storageRoutes:       splitRoutes(binding),
		rec:                 rec,
		stderr:              io.Discard,
		buildFnWithSessionBeads: func(c *config.City, sp runtime.Provider, s beads.Store, rigs map[string]beads.Store, _ *sessionBeadSnapshot, tr *sessionReconcilerTraceCycle) DesiredStateResult {
			snapshot, err := loadSessionBeadSnapshot(s)
			if err != nil {
				t.Fatalf("load session bead snapshot: %v", err)
			}
			return buildDesiredStateWithSessionBeads("test-city", cityPath, time.Now().UTC(), c, sp, s, rigs, snapshot, tr, io.Discard)
		},
	}
	step, err := binding.Create(beads.Bead{
		Title:    "hidden step work",
		Type:     "step",
		Status:   "open",
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"},
	})
	if err != nil {
		t.Fatalf("create step bead: %v", err)
	}

	for build := 1; build <= 2; build++ {
		result := cr.buildDesiredState(nil, nil)
		if got := len(result.State); got != 0 {
			t.Fatalf("build %d: desired sessions = %d, want 0 (the hidden step is not spawn demand)", build, got)
		}
		if gaps := result.RoutedWorkUncountedGaps; len(gaps) != 1 {
			t.Fatalf("build %d: gaps = %+v, want exactly one", build, gaps)
		}
	}
	got := rec.eventsOfType(events.AgentRoutedWorkUncounted)
	if len(got) != 2 {
		t.Fatalf("recorded events = %d, want one per build (level-triggered)", len(got))
	}
	for _, e := range got {
		if e.Subject != "worker" {
			t.Fatalf("subject = %q, want worker", e.Subject)
		}
		p := decodeUncounted(t, e)
		if p.Template != "worker" || p.HiddenFromReady != 1 || p.OutsideProbeLegs != 0 || p.SampleBeadID != step.ID {
			t.Fatalf("payload = %+v, want worker hidden=1 outside=0 sample=%s", p, step.ID)
		}
	}

	if err := binding.Close(step.ID); err != nil {
		t.Fatalf("close step bead: %v", err)
	}
	result := cr.buildDesiredState(nil, nil)
	if got := len(result.State); got != 0 {
		t.Fatalf("build 3: desired sessions = %d, want 0", got)
	}
	if got := rec.eventsOfType(events.AgentRoutedWorkUncounted); len(got) != 2 {
		t.Fatalf("recorded events = %d, want still 2 after the step closed", len(got))
	}
}
