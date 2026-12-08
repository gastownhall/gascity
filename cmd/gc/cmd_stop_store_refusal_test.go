package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// errStopStoreSchemaRefusal is the shape bd 1.4 answers with when a store is
// still at the bd 1.3 schema: every read fails, and every failed read through
// gc's bd transport also costs a provider health/recover cycle.
var errStopStoreSchemaRefusal = errors.New("bd list: exit status 1: Error: failed to open database: schema version mismatch: database is at v66, binary expects v74")

// refusingStopStore refuses every read and counts how often it was asked.
type refusingStopStore struct {
	beads.Store
	reads atomic.Int32
}

func (s *refusingStopStore) List(beads.ListQuery) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errStopStoreSchemaRefusal
}

func (s *refusingStopStore) ListOpen(...string) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errStopStoreSchemaRefusal
}

func (s *refusingStopStore) ListByLabel(string, int, ...beads.QueryOpt) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errStopStoreSchemaRefusal
}

func (s *refusingStopStore) ListByMetadata(map[string]string, int, ...beads.QueryOpt) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errStopStoreSchemaRefusal
}

func (s *refusingStopStore) ListByAssignee(string, string, int) ([]beads.Bead, error) {
	s.reads.Add(1)
	return nil, errStopStoreSchemaRefusal
}

func (s *refusingStopStore) Get(string) (beads.Bead, error) {
	s.reads.Add(1)
	return beads.Bead{}, errStopStoreSchemaRefusal
}

// TestCmdStopBodyStopsAskingARefusingStore is final-review-A M4(a): with
// bd 1.4 installed and the stores still at the 1.3 schema, gc stop asked the
// refusing store again for every configured agent and every pool (34 printed
// refusals on a default city, each costing a provider health/recover cycle),
// so the stop ran past five minutes. The store is shutdown bookkeeping only:
// after its first refusal gc stop must say so once, stop asking, and still
// stop every running session from the runtime's own inventory.
func TestCmdStopBodyStopsAskingARefusingStore(t *testing.T) {
	cityDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	maxWorkers := 3
	cfg := &config.City{
		Workspace: config.Workspace{Name: "refusing-store-city"},
		Beads:     config.BeadsConfig{Provider: "file"},
		Daemon:    config.DaemonConfig{ShutdownTimeout: "0s"},
		Agents: []config.Agent{
			{Name: "mayor", StartCommand: "sleep 1"},
			{Name: "deacon", StartCommand: "sleep 1"},
			{Name: "worker", StartCommand: "sleep 1", MaxActiveSessions: &maxWorkers},
			{Name: "polecat", Dir: "rig1", StartCommand: "sleep 1", MaxActiveSessions: &maxWorkers},
		},
	}
	writeStopLifecycleCityConfig(t, cityDir, cfg)

	store := &refusingStopStore{Store: beads.NewMemStore()}
	oldOpen := openCityStoreForStop
	t.Cleanup(func() { openCityStoreForStop = oldOpen })
	openCityStoreForStop = func(string) (beads.Store, error) { return store, nil }

	sp := runtime.NewFake()
	mayor := agent.SessionNameFor(cfg.Workspace.Name, "mayor", cfg.Workspace.SessionTemplate)
	orphan := "refusing-store-city-orphan"
	for _, name := range []string{mayor, orphan} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	oldFactory := sessionProviderForStopCity
	t.Cleanup(func() { sessionProviderForStopCity = oldFactory })
	sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return sp, nil }
	overrideShutdownBeadsProviderForStop(t, func(string) error { return nil })

	var stdout, stderr lockedBuffer
	code := cmdStopBody(cityDir, cfg, false, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("cmdStopBody() = %d, want 0; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if got := store.reads.Load(); got != 1 {
		t.Fatalf("refusing store was read %d times during gc stop, want exactly 1 (the first refusal ends bead bookkeeping); stderr=%q", got, stderr.String())
	}
	errText := stderr.String()
	if n := strings.Count(errText, "schema version mismatch"); n != 1 {
		t.Fatalf("stderr carries the store refusal %d times, want once; stderr=%q", n, errText)
	}
	if !strings.Contains(errText, "gc stop: bead store unavailable") {
		t.Fatalf("stderr = %q, want one 'gc stop: bead store unavailable' notice", errText)
	}
	if strings.Contains(errText, "pool bead lookup") {
		t.Fatalf("stderr = %q, want no per-pool lookup against a store that already refused", errText)
	}
	for _, name := range []string{mayor, orphan} {
		if sp.IsRunning(name) {
			t.Fatalf("session %q still running after gc stop against a refusing store", name)
		}
	}
	if !strings.Contains(stdout.String(), "City stopped.") {
		t.Fatalf("stdout = %q, want City stopped.", stdout.String())
	}
}
