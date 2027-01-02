package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

// newPublishedCitySuspensionState returns a controller state that has
// published a config with one rig and opened its stores, with a recording
// event provider, a poke channel and a dirty flag.
func newPublishedCitySuspensionState(t *testing.T) (*controllerState, *events.Fake) {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_BEADS_SCOPE_ROOT", "")
	cityDir := t.TempDir()
	rigDir := filepath.Join(cityDir, "rig1")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := fmt.Sprintf("[workspace]\nname = \"city1\"\n\n[beads]\nprovider = \"file\"\n\n[[rigs]]\nname = \"rig1\"\npath = %q\n", rigDir)
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	ep := events.NewFake()
	sp := runtime.NewFake()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cs := newControllerState(ctx, &config.City{Workspace: config.Workspace{Name: "city1"}}, sp, ep, "city1", cityDir)
	cs.pokeCh = make(chan struct{}, 1)
	cs.configDirty = &atomic.Bool{}
	cfg, _, err := cs.loadCurrentConfigSnapshot()
	if err != nil {
		t.Fatal(err)
	}
	cs.update(cfg, sp)
	if cs.Config() != cfg {
		t.Fatal("setup: config was not published")
	}
	return cs, ep
}

// citySuspensionPublication is what a config publication changes; a runtime
// city toggle must leave all of it alone.
type citySuspensionPublication struct {
	cfg              *config.City
	rigStoresGen     uint64
	rigStores        string
	freshnessBegan   uint64
	configDirty      bool
	mutationPending  bool
	pendingConfigRev string
}

func captureCitySuspensionPublication(cs *controllerState) citySuspensionPublication {
	cs.mu.RLock()
	defer cs.mu.RUnlock()
	return citySuspensionPublication{
		cfg:              cs.cfg,
		rigStoresGen:     cs.rigStoresGen,
		rigStores:        fmt.Sprintf("%p", cs.beadStores),
		freshnessBegan:   cs.freshness.began.Load(),
		configDirty:      cs.configDirty.Load(),
		mutationPending:  cs.configMutationPending.Load(),
		pendingConfigRev: cs.pendingConfigRev,
	}
}

// TestControllerStateCitySuspensionIsRuntimeOnly pins that the API's city
// suspend/resume writes only the runtime override, records its event and wakes
// the reconciler, without publishing a config generation: the toggle changes
// neither the config revision nor the store signature.
func TestControllerStateCitySuspensionIsRuntimeOnly(t *testing.T) {
	cs, ep := newPublishedCitySuspensionState(t)
	before := captureCitySuspensionPublication(cs)

	steps := []struct {
		name          string
		toggle        func() error
		wantSuspended bool
		wantEvent     string
	}{
		{name: "SuspendCity", toggle: cs.SuspendCity, wantSuspended: true, wantEvent: events.CitySuspended},
		{name: "ResumeCity", toggle: cs.ResumeCity, wantSuspended: false, wantEvent: events.CityResumed},
	}
	for i, step := range steps {
		if err := step.toggle(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
		if err != nil {
			t.Fatal(err)
		}
		if v, ok := suspensionstate.ExplicitCity(st); !ok || v != step.wantSuspended {
			t.Fatalf("after %s runtime state city = (%v, %v), want (%v, true)", step.name, v, ok, step.wantSuspended)
		}
		got := citySuspensionEvents(t, ep)
		if len(got) != i+1 || got[i].Type != step.wantEvent || got[i].Actor != "gc" {
			t.Fatalf("after %s city suspension events = %+v, want %s by gc as event %d", step.name, got, step.wantEvent, i+1)
		}
		select {
		case <-cs.pokeCh:
		default:
			t.Fatalf("%s did not wake the controller", step.name)
		}
		if got := captureCitySuspensionPublication(cs); got != before {
			t.Fatalf("%s changed the published generation:\n got  %+v\n want %+v", step.name, got, before)
		}
	}
}

// TestControllerStateCitySuspensionWakesV2Planner pins that under the v2
// reconciler the toggle both marks the planner dirty and wakes the
// maintenance tick, which decides quiescence and retires or repairs scopes.
func TestControllerStateCitySuspensionWakesV2Planner(t *testing.T) {
	cs, _ := newControllerStateMutationHarness(t)
	p := newTestPlanner()
	pokeCh := make(chan struct{}, 1)
	cs.wake = &controllerWake{planner: p, pokeCh: pokeCh}

	for i, toggle := range []func() error{cs.SuspendCity, cs.ResumeCity} {
		if err := toggle(); err != nil {
			t.Fatal(err)
		}
		if got := plannerWakes(p, wakeReasonAPI); got != uint64(i+1) {
			t.Fatalf("toggle %d: planner API wakes = %d, want %d", i+1, got, i+1)
		}
		select {
		case <-pokeCh:
		default:
			t.Fatalf("toggle %d did not wake the maintenance tick", i+1)
		}
	}
	if cs.configDirty.Load() {
		t.Fatal("a city toggle marked the config dirty")
	}
}

// citySuspensionEvents returns the city suspend/resume events ep recorded, in
// order.
func citySuspensionEvents(t *testing.T, ep *events.Fake) []events.Event {
	t.Helper()
	all, err := ep.List(events.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var out []events.Event
	for _, e := range all {
		if e.Type == events.CitySuspended || e.Type == events.CityResumed {
			out = append(out, e)
		}
	}
	return out
}

// TestControllerStateCitySuspensionSucceedsWithUnloadableConfig pins that the
// API city toggle does not depend on the city config loading: the toggle
// reloads no config, so an operator can still suspend a city whose city.toml
// is broken.
func TestControllerStateCitySuspensionSucceedsWithUnloadableConfig(t *testing.T) {
	cs, ep := newPublishedCitySuspensionState(t)
	if err := os.WriteFile(filepath.Join(cs.cityPath, "city.toml"), []byte("[workspace\nname = \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := cs.SuspendCity(); err != nil {
		t.Fatalf("SuspendCity with an unloadable city.toml: %v", err)
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsCitySuspended(st) {
		t.Fatal("SuspendCity did not record the suspension in runtime state")
	}
	if got := citySuspensionEvents(t, ep); len(got) != 1 || got[0].Type != events.CitySuspended {
		t.Fatalf("city suspension events = %+v, want one %s", got, events.CitySuspended)
	}
	select {
	case <-cs.pokeCh:
	default:
		t.Fatal("SuspendCity did not wake the controller")
	}
}
