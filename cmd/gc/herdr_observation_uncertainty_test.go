package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// Script the existing profile backend, rather than adding capabilities on a
// wrapper around the profiled provider: herdr's profile must forward the error.
type herdrUncertaintyBackend struct {
	runtime.FullFake
	started                     atomic.Bool
	unknownBefore, unknownAfter bool
	exitsAfterStart             bool
}

// ObserveLivenessWithError scripts the uncertainty at the existing capability.
func (p *herdrUncertaintyBackend) ObserveLivenessWithError(name string, pn []string) (runtime.Liveness, error) {
	if !p.started.Load() && p.unknownBefore || p.started.Load() && p.unknownAfter {
		return runtime.Liveness{}, fmt.Errorf("fixture observation failed: %w", runtime.ErrRuntimeUnavailable)
	}
	return p.FullFake.ObserveLivenessWithError(name, pn)
}

// Start records a normal launch, optionally followed by an immediate exit.
func (p *herdrUncertaintyBackend) Start(ctx context.Context, name string, cfg runtime.Config) error {
	if err := p.FullFake.Start(ctx, name, cfg); err != nil {
		return err
	}
	p.started.Store(true)
	if p.exitsAfterStart {
		return p.Stop(name)
	}
	return nil
}

func newHerdrUncertaintyBackend() *herdrUncertaintyBackend {
	return &herdrUncertaintyBackend{FullFake: runtime.FullFake{Fake: runtime.NewFake()}}
}

func TestHerdrWorkerObservationDefersUnknownBeforeStart(t *testing.T) {
	t.Run("start_witness", func(t *testing.T) {
		backend := newHerdrUncertaintyBackend()
		backend.unknownBefore = true
		sp := runtime.NewFakeProfile(runtime.ProfileHerdr, backend)
		witness, err := startPreparedStartCandidate(
			t.Context(), t.Context(), preparedStart{
				candidate: startCandidate{
					info: sessionpkg.Info{SessionName: "worker", SessionNameMetadata: "worker"},
					tp:   TemplateParams{TemplateName: "worker"},
				},
				cfg: runtime.Config{Command: "claude", WorkDir: t.TempDir()},
			}, t.TempDir(), nil, sp, nil, nil, nil, nil,
		)
		if !errors.Is(err, runtime.ErrRuntimeUnavailable) {
			t.Errorf("boundary error = %v, want unavailable", err)
		}
		if witness != sessionpkg.StartRuntimeWitnessUnknown {
			t.Errorf("start witness = %v, want unknown", witness)
		}
		if got := backend.CountCalls("Start", "worker"); got != 0 {
			t.Errorf("Start calls = %d, want none before an authoritative absence", got)
		}
	})
	t.Run("pending_create", func(t *testing.T) {
		backend := newHerdrUncertaintyBackend()
		backend.unknownBefore = true
		assertHerdrUnknownStartDeferred(t, backend, 0)
	})
}

func TestHerdrWorkerObservationDefersUnknownAfterStart(t *testing.T) {
	backend := newHerdrUncertaintyBackend()
	backend.unknownAfter = true
	assertHerdrUnknownStartDeferred(t, backend, 1)
}

func TestHerdrWorkerUnavailableStartDefers(t *testing.T) {
	backend := newHerdrUncertaintyBackend()
	backend.StartErrors["worker"] = fmt.Errorf("fixture guard refused: %w", runtime.ErrRuntimeUnavailable)
	assertHerdrUnknownStartDeferred(t, backend, 1)
}

func assertHerdrUnknownStartDeferred(t *testing.T, backend *herdrUncertaintyBackend, wantStarts int) {
	t.Helper()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC)}
	workDir := t.TempDir()
	row, before := createStartRecoveryFixture(t, store, clk, workDir)
	sp := runtime.NewFakeProfile(runtime.ProfileHerdr, backend)
	result := executeStartRecovery(t, store, sp, row, workDir)
	if result.capacityRefused || result.diedDuringStartup {
		t.Errorf("unknown result charged failure: capacity=%t death=%t", result.capacityRefused, result.diedDuringStartup)
	}
	if got := backend.CountCalls("Start", "worker"); got != wantStarts {
		t.Errorf("Start calls = %d, want %d", got, wantStarts)
	}
	if got := backend.CountCalls("Stop", "worker"); got != 0 {
		t.Errorf("Stop calls = %d, want none for unknown", got)
	}
	// Existing helper checks TraceOutcomeDeferred, nil error, rollback flags,
	// zero lifecycle events and exact durable state (including wake attempts).
	assertUnavailableStartRecoveryDeferred(t, store, clk, row.ID, before, result)
	episodes, err := sessionFrontDoor(store).ListStartupHealthEpisodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 0 {
		t.Errorf("unknown observation charged startup-health failure: %+v", episodes)
	}
}

func TestHerdrWorkerConfirmedDeathRetainsFailure(t *testing.T) {
	backend := newHerdrUncertaintyBackend()
	backend.exitsAfterStart = true
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC)}
	workDir := t.TempDir()
	row, _ := createStartRecoveryFixture(t, store, clk, workDir)
	sp := runtime.NewFakeProfile(runtime.ProfileHerdr, backend)
	result := executeStartRecovery(t, store, sp, row, workDir)
	if !result.diedDuringStartup || !result.rollbackPending || result.err == nil {
		t.Fatalf("confirmed death: died=%t rollback=%t err=%v; want startup failure", result.diedDuringStartup, result.rollbackPending, result.err)
	}
	if result.outcome == TraceOutcomeDeferred || result.capacityRefused {
		t.Errorf("confirmed death was deferred or classed as capacity: %+v", result)
	}
	rec := events.NewFake()
	if commitStartResult(result, sessionFrontDoor(store), clk, rec, 0, ioDiscard{}, ioDiscard{}) {
		t.Error("confirmed death counted as a successful wake")
	}
	after, err := store.Get(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.Status != "closed" {
		t.Errorf("failed pending create status = %q, want rolled back", after.Status)
	}
	episodes, err := sessionFrontDoor(store).ListStartupHealthEpisodes()
	if err != nil {
		t.Fatal(err)
	}
	if len(episodes) != 1 || episodes[0].ConsecutiveCount != 1 {
		t.Errorf("confirmed death startup-health episodes = %+v, want one failure", episodes)
	}
}

func TestHerdrWorkerUnknownShutdownRetainsSession(t *testing.T) {
	backend := newHerdrUncertaintyBackend()
	backend.unknownBefore = true
	sp := runtime.NewFakeProfile(runtime.ProfileHerdr, backend)
	running, err := stopProbeRunning(sp, "worker")
	if running || !errors.Is(err, runtime.ErrRuntimeUnavailable) {
		t.Errorf("stop probe = %t, %v; want unknown", running, err)
	}
	if got := unlistedSessionSet(sp, []string{"worker"}, nil); !got["worker"] {
		t.Errorf("unlisted sessions = %v, want worker retained", got)
	}
}

func TestHerdrWorkerUnknownStoreSweepRetainsSession(t *testing.T) {
	backend := newHerdrUncertaintyBackend()
	backend.unknownBefore = true
	sp := runtime.NewFakeProfile(runtime.ProfileHerdr, backend)
	store := recordedStopTestStore(t, map[string]string{"session_name": "worker", "template": "worker", "state": "active"})
	found, unknown, err := storeRecordedSweep(nil, sessionFrontDoor(store), sp, false, "fixture", ioDiscard{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(found, []string{"worker"}) || !slices.Equal(unknown, []string{"worker"}) {
		t.Errorf("store sweep found=%v unknown=%v, want worker in both", found, unknown)
	}
}
