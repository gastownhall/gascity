package main

import (
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// drainPoke consumes one pending reconciler wake, failing when none fired.
func drainPoke(t *testing.T, cs *controllerState, what string) {
	t.Helper()
	select {
	case <-cs.pokeCh:
	default:
		t.Fatalf("no controller wake after %s", what)
	}
}

func citySuspensionEvents(rec *events.Fake, typ string) []events.Event {
	var out []events.Event
	for _, e := range rec.Events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// TestControllerStateCitySuspensionIsRuntimeOnly is AC-6 of PR #5696: the
// API city suspend/resume records only the runtime override in
// .gc/runtime/suspension-state.json — outside the config revision and the
// store signature — records its event, and wakes the reconciler and the
// maintenance tick. It must not run the authored-config machinery: no
// configDirty, no config-mutation-pending mark, no freshness change, no
// snapshot refresh (published config pointer and rig store generation
// unchanged).
func TestControllerStateCitySuspensionIsRuntimeOnly(t *testing.T) {
	cs, tomlPath := newControllerStateMutationHarness(t)
	rec := events.NewFake()
	cs.eventProv = rec
	cfg, err := config.Load(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	cs.cfg = cfg // published generation

	published := cs.Config()
	rigGen := cs.rigStoresGen
	began := cs.freshness.began.Load()

	if err := cs.SuspendCity(); err != nil {
		t.Fatalf("SuspendCity: %v", err)
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsCitySuspended(st) {
		t.Fatal("city not suspended after SuspendCity")
	}
	evts := citySuspensionEvents(rec, events.CitySuspended)
	if len(evts) != 1 || evts[0].Actor != "gc" {
		t.Fatalf("city.suspended events = %+v, want one with actor gc", evts)
	}
	drainPoke(t, cs, "SuspendCity")
	if cs.Config() != published {
		t.Fatal("published config pointer changed across a city suspend")
	}
	if cs.rigStoresGen != rigGen {
		t.Fatalf("rig store generation = %d, want unchanged %d", cs.rigStoresGen, rigGen)
	}
	if got := cs.freshness.began.Load(); got != began {
		t.Fatalf("freshness change counter = %d, want unchanged %d", got, began)
	}
	if cs.configMutationPending.Load() {
		t.Fatal("city suspend marked a config mutation pending")
	}
	if cs.configDirty.Load() {
		t.Fatal("city suspend set configDirty")
	}
	if cs.pendingConfigRev != "" {
		t.Fatalf("pending config revision = %q, want empty", cs.pendingConfigRev)
	}

	if err := cs.ResumeCity(); err != nil {
		t.Fatalf("ResumeCity: %v", err)
	}
	st, err = suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if suspensionstate.IsCitySuspended(st) {
		t.Fatal("city still suspended after ResumeCity")
	}
	evts = citySuspensionEvents(rec, events.CityResumed)
	if len(evts) != 1 || evts[0].Actor != "gc" {
		t.Fatalf("city.resumed events = %+v, want one with actor gc", evts)
	}
	drainPoke(t, cs, "ResumeCity")
	if cs.Config() != published {
		t.Fatal("published config pointer changed across a city resume")
	}
	if cs.rigStoresGen != rigGen {
		t.Fatalf("rig store generation = %d, want unchanged %d", cs.rigStoresGen, rigGen)
	}
	if got := cs.freshness.began.Load(); got != began {
		t.Fatalf("freshness change counter = %d, want unchanged %d", got, began)
	}
	if cs.configMutationPending.Load() {
		t.Fatal("city resume marked a config mutation pending")
	}
	if cs.configDirty.Load() {
		t.Fatal("city resume set configDirty")
	}
}

// TestControllerStateSuspendCitySurvivesUnparsableCityConfig is AC-8 of PR
// #5696: a running controller whose city.toml no longer loads still serves
// the city suspend — the toggle is runtime-only, so it neither refreshes
// the config snapshot nor rolls anything back. SuspendCity returns nil, the
// runtime state records the suspension, the event is recorded, and the
// controller wake fires.
func TestControllerStateSuspendCitySurvivesUnparsableCityConfig(t *testing.T) {
	cs, tomlPath := newControllerStateMutationHarness(t)
	rec := events.NewFake()
	cs.eventProv = rec
	cfg, err := config.Load(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	cs.cfg = cfg // published generation

	// The published config stops loading: an unparsable city.toml.
	if err := os.WriteFile(tomlPath, []byte("workspace = { name = \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cs.SuspendCity(); err != nil {
		t.Fatalf("SuspendCity = %v, want nil: the city toggle is runtime-only and must not need the city config to load", err)
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsCitySuspended(st) {
		t.Fatal("city not suspended after SuspendCity")
	}
	evts := citySuspensionEvents(rec, events.CitySuspended)
	if len(evts) != 1 || evts[0].Actor != "gc" {
		t.Fatalf("city.suspended events = %+v, want one with actor gc", evts)
	}
	drainPoke(t, cs, "SuspendCity")
}
