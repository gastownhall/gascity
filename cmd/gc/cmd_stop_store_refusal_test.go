package main

import (
	"context"
	"errors"
	"fmt"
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

// TestCmdStopBodyStopsAskingARefusingStore is v1.5.2 #9903 (final-review-A
// M4) on main: with bd 1.4 installed and the stores still at the 1.3 schema,
// gc stop asked the refusing store again for every configured agent and every
// pool (34 printed refusals on a default city, each costing a provider
// health/recover cycle), so the stop ran past five minutes. The store is
// shutdown bookkeeping only: after its first refusal gc stop must say so once,
// stop asking, and still stop every running session from the runtime's own
// inventory. That includes the session provider it builds next: loading the
// provider's session-bead snapshot opens the store again and lists the
// sessions once more, so the read count covers that opener too.
//
// On main a store that cannot list the city's sessions also leaves the stop
// unconfirmed (#9271): on an unattested runtime the recorded-session sweep is
// blind, and on any runtime so is the check of starts left creating. Dropping
// the store must not turn either into a silent success, so the stop finishes
// its work but exits nonzero without "City stopped.".
func TestCmdStopBodyStopsAskingARefusingStore(t *testing.T) {
	for _, tc := range []struct {
		name       string
		unattested bool
		want       string
	}{
		{
			name: "attested runtime",
			want: "gc stop: could not check for sessions left creating by an interrupted start",
		},
		{
			name:       "unattested runtime",
			unattested: true,
			want:       "gc stop: stop not confirmed: could not read the city's recorded sessions",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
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
			sp.ListingUnattested = tc.unattested
			mayor := agent.SessionNameFor(cfg.Workspace.Name, "mayor", cfg.Workspace.SessionTemplate)
			orphan := "refusing-store-city-orphan"
			for _, name := range []string{mayor, orphan} {
				if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
					t.Fatal(err)
				}
			}
			// The stop builds its session provider through the production
			// factories; only the runtime they build is the fake. A factory
			// that loads the session-bead snapshot opens the store through
			// its own opener, so point that opener at the refusing store
			// too: its reads count with the stop's own.
			oldBuild, oldOpenProviderStore := buildSessionProviderByName, openSessionProviderStore
			t.Cleanup(func() { buildSessionProviderByName, openSessionProviderStore = oldBuild, oldOpenProviderStore })
			buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
				return sp, nil
			}
			openSessionProviderStore = func(string) (beads.Store, error) { return store, nil }
			storeStops := 0
			overrideShutdownBeadsProviderForStop(t, func(string) error { storeStops++; return nil })

			var stdout, stderr lockedBuffer
			code := cmdStopBody(cityDir, cfg, false, &stdout, &stderr)

			errText := stderr.String()
			if got := store.reads.Load(); got != 1 {
				t.Fatalf("refusing store was read %d times during gc stop, want exactly 1 (the first refusal ends bead bookkeeping, and the session provider is built without its session-bead snapshot); stderr=%q", got, errText)
			}
			if n := strings.Count(errText, "schema version mismatch"); n != 1 {
				t.Fatalf("stderr carries the store refusal %d times, want once; stderr=%q", n, errText)
			}
			if n := strings.Count(errText, "gc stop: bead store unavailable"); n != 1 {
				t.Fatalf("stderr carries the 'gc stop: bead store unavailable' notice %d times, want once; stderr=%q", n, errText)
			}
			if strings.Contains(errText, "pool bead lookup") {
				t.Fatalf("stderr = %q, want no per-pool lookup against a store that already refused", errText)
			}
			for _, name := range []string{mayor, orphan} {
				if sp.IsRunning(name) {
					t.Fatalf("session %q still running after gc stop against a refusing store", name)
				}
			}
			if code == 0 || strings.Contains(stdout.String(), "City stopped.") {
				t.Fatalf("cmdStopBody() = %d over a store that refused its first read, want an unconfirmed stop; stdout=%q stderr=%q", code, stdout.String(), errText)
			}
			if !strings.Contains(errText, tc.want) {
				t.Fatalf("stderr does not report %q; stderr=%q", tc.want, errText)
			}
			if storeStops == 0 {
				t.Fatalf("the bead store was not retired after a stop that dropped it; stderr=%q", errText)
			}
		})
	}
}

// TestMarkCityStopSessionSleepReasonLeavesTheBookkeepingNoticeToItsCaller:
// the helper reports a failed session listing with the neutral marking error
// only. Whether the stop goes on without bead bookkeeping is its caller's
// decision: the standalone stop drops the store and says so, while
// CityRuntime.shutdown keeps handing the same store to its graceful stop, so a
// notice printed here would overstate what that path skips.
func TestMarkCityStopSessionSleepReasonLeavesTheBookkeepingNoticeToItsCaller(t *testing.T) {
	store := &refusingStopStore{Store: beads.NewMemStore()}
	var stderr strings.Builder

	if markCityStopSessionSleepReason(sessionFrontDoor(store), &stderr) {
		t.Fatal("markCityStopSessionSleepReason() = true against a refusing store, want false")
	}
	if got := store.reads.Load(); got != 1 {
		t.Fatalf("refusing store was read %d times, want exactly 1", got)
	}
	got := stderr.String()
	if !strings.HasPrefix(got, "gc stop: marking sessions: ") || strings.Count(got, "\n") != 1 || !strings.Contains(got, "schema version mismatch") {
		t.Fatalf("stderr = %q, want exactly one 'gc stop: marking sessions: <refusal>' line", got)
	}
	if strings.Contains(got, "without bead bookkeeping") {
		t.Fatalf("stderr = %q: the helper announced that bookkeeping stops, but only its caller decides that", got)
	}

	// A store that answers the listing reports true, and so does an unbacked
	// front door (no store to ask).
	if !markCityStopSessionSleepReason(sessionFrontDoor(beads.NewMemStore()), &stderr) {
		t.Fatal("markCityStopSessionSleepReason() = false against a store that answered, want true")
	}
	if !markCityStopSessionSleepReason(sessionFrontDoor(nil), &stderr) {
		t.Fatal("markCityStopSessionSleepReason() = false with no store, want true")
	}
}

type countingStopStore struct {
	beads.Store
	reads atomic.Int32
}

func (s *countingStopStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.reads.Add(1)
	return s.Store.List(q)
}

func (s *countingStopStore) ListByMetadata(m map[string]string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	s.reads.Add(1)
	return s.Store.ListByMetadata(m, limit, opts...)
}

func (s *countingStopStore) ListByLabel(label string, limit int, opts ...beads.QueryOpt) ([]beads.Bead, error) {
	s.reads.Add(1)
	return s.Store.ListByLabel(label, limit, opts...)
}

func (s *countingStopStore) Get(id string) (beads.Bead, error) {
	s.reads.Add(1)
	return s.Store.Get(id)
}

func TestStopConfiguredSessionReadsDoNotGrowWithAgents(t *testing.T) {
	var baseline int32
	for _, count := range []int{1, 100} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			cityDir, cfg := alreadyStoppedTestCity(t)
			cfg.Agents = nil
			for i := 0; i < count; i++ {
				cfg.Agents = append(cfg.Agents, config.Agent{Name: fmt.Sprintf("worker-%d", i), StartCommand: "sleep 1"})
			}
			store := &countingStopStore{Store: beads.NewMemStore()}
			oldOpen, oldProvider := openCityStoreForStop, sessionProviderForStopCity
			t.Cleanup(func() { openCityStoreForStop, sessionProviderForStopCity = oldOpen, oldProvider })
			openCityStoreForStop = func(string) (beads.Store, error) { return store, nil }
			sp := runtime.NewFake()
			startStopTestSessions(t, sp, "unconfigured-live-session")
			sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return sp, nil }
			stubAlreadyStoppedSeams(t, false)
			var stdout, stderr lockedBuffer
			if code := cmdStopBodyWithoutSuccess(cityDir, cfg, false, &stdout, &stderr); code != 0 {
				t.Fatalf("stop = %d: %s", code, stderr.String())
			}
			got := store.reads.Load()
			if count == 1 {
				baseline = got
			} else if got != baseline {
				t.Fatalf("%d configured agents caused %d store reads, want %d (the one-agent count)", count, got, baseline)
			}
			if sp.IsRunning("unconfigured-live-session") {
				t.Fatal("live orphan survived")
			}
		})
	}
}

func TestStopEmptyAttestedRuntimeSkipsConfiguredProbes(t *testing.T) {
	cityDir, cfg := alreadyStoppedTestCity(t)
	cfg.Agents = nil
	one := 1
	for i := 0; i < 100; i++ {
		a := config.Agent{Name: fmt.Sprintf("worker-%d", i), StartCommand: "sleep 1"}
		if i%2 == 0 {
			a.MaxActiveSessions = &one
		}
		cfg.Agents = append(cfg.Agents, a)
	}
	_, providerStops := stubAlreadyStoppedSeams(t, false)
	sp := runtime.NewFake()
	oldProvider := sessionProviderForStopCity
	t.Cleanup(func() { sessionProviderForStopCity = oldProvider })
	sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return sp, nil }
	var stdout, stderr lockedBuffer
	if code := cmdStopBodyWithoutSuccess(cityDir, cfg, false, &stdout, &stderr); code != 0 {
		t.Fatalf("stop = %d: %s", code, stderr.String())
	}
	if *providerStops != 1 {
		t.Fatalf("provider stops = %d, want 1", *providerStops)
	}
	if got := sp.CountCalls("ListRunning", ""); got > 4 {
		t.Fatalf("empty runtime was listed %d times, want at most 4", got)
	}
	for _, call := range sp.SnapshotCalls() {
		if strings.Contains(call.Name, "worker-") {
			t.Fatalf("empty runtime triggered a per-agent probe: %+v", call)
		}
	}
}

// appearingStopRuntime starts a session after the initial empty inventory.
type appearingStopRuntime struct {
	*runtime.Fake
	listings int
}

func (p *appearingStopRuntime) ListRunning(prefix string) ([]string, error) {
	p.listings++
	if p.listings == 2 {
		if err := p.Start(context.Background(), "worker-new", runtime.Config{}); err != nil {
			return nil, err
		}
	}
	return p.Fake.ListRunning(prefix)
}

func TestStopEmptyRuntimeDoesNotConfirmNewSession(t *testing.T) {
	cityDir, cfg := alreadyStoppedTestCity(t)
	stubAlreadyStoppedSeams(t, false)
	sp := &appearingStopRuntime{Fake: runtime.NewFake()}
	oldProvider := sessionProviderForStopCity
	t.Cleanup(func() { sessionProviderForStopCity = oldProvider })
	sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return sp, nil }
	var stdout, stderr lockedBuffer
	if code := cmdStopBodyWithoutSuccess(cityDir, cfg, false, &stdout, &stderr); code == 0 {
		t.Fatalf("stop confirmed a session that appeared during shutdown; stderr=%s", stderr.String())
	}
	if !sp.IsRunning("worker-new") {
		t.Fatal("stop killed a session that appeared after the initial inventory")
	}
}

type snapshotRefusingStopStore struct{ beads.Store }

func (s snapshotRefusingStopStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if q.Type != "" {
		return nil, errors.New("snapshot unavailable")
	}
	return s.Store.List(q)
}

func TestStopSnapshotFailureIsNotConfirmed(t *testing.T) {
	cityDir, cfg := alreadyStoppedTestCity(t)
	stubAlreadyStoppedSeams(t, false)
	oldOpen, oldProvider := openCityStoreForStop, sessionProviderForStopCity
	t.Cleanup(func() { openCityStoreForStop, sessionProviderForStopCity = oldOpen, oldProvider })
	openCityStoreForStop = func(string) (beads.Store, error) {
		return snapshotRefusingStopStore{Store: beads.NewMemStore()}, nil
	}
	sp := runtime.NewFake()
	startStopTestSessions(t, sp, "orphan-live")
	sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return sp, nil }
	var stdout, stderr lockedBuffer
	if code := cmdStopBodyWithoutSuccess(cityDir, cfg, false, &stdout, &stderr); code == 0 {
		t.Fatal("stop confirmed a failed session snapshot")
	}
	if !strings.Contains(stderr.String(), "snapshot unavailable") {
		t.Fatalf("snapshot failure missing from stderr: %s", stderr.String())
	}
	if sp.IsRunning("orphan-live") {
		t.Fatal("live orphan survived the failed snapshot")
	}
}

func TestStopEmptyRuntimeRetiresEveryOwnedScope(t *testing.T) {
	cityDir, cfg := alreadyStoppedTestCity(t)
	rigDir := filepath.Join(cityDir, "rigs", "one")
	if err := os.MkdirAll(rigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	logPath := filepath.Join(cityDir, "provider.log")
	script := filepath.Join(cityDir, "provider.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s %s\\n' \"$1\" \"$BEADS_DIR\" >> \"$GC_STOP_SCOPE_LOG\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_STOP_SCOPE_LOG", logPath)
	cfg.Beads.Provider = "exec:" + script
	cfg.Rigs = []config.Rig{{Name: "one", Path: rigDir}}
	writeStopLifecycleCityConfig(t, cityDir, cfg)
	for _, root := range []string{cityDir, rigDir} {
		writeScopeBeadsMetadata(t, root, `{"backend":"dolt","dolt_mode":"proxied-server","dolt_database":"scope"}`)
		if err := persistProviderScopeOwnership(cityDir, root, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
			t.Fatal(err)
		}
		if err := markProviderScopeOwnershipReady(cityDir, root); err != nil {
			t.Fatal(err)
		}
	}
	oldRetired, oldOpen, oldProvider, oldShutdown := stopCityStoreRetired, openCityStoreForStop, sessionProviderForStopCity, shutdownBeadsProviderForStop
	t.Cleanup(func() {
		stopCityStoreRetired, openCityStoreForStop, sessionProviderForStopCity, shutdownBeadsProviderForStop = oldRetired, oldOpen, oldProvider, oldShutdown
	})
	stopCityStoreRetired = func(string) bool { return false }
	openCityStoreForStop = func(string) (beads.Store, error) { return beads.NewMemStore(), nil }
	sessionProviderForStopCity = func(*config.City, string) (runtime.Provider, error) { return runtime.NewFake(), nil }
	shutdownBeadsProviderForStop = shutdownBeadsProvider
	var stdout, stderr lockedBuffer
	if code := cmdStopBodyWithoutSuccess(cityDir, cfg, false, &stdout, &stderr); code != 0 {
		t.Fatalf("stop = %d: %s", code, stderr.String())
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{cityDir, rigDir} {
		want := "stop " + filepath.Join(root, ".beads")
		if !strings.Contains(string(data), want+"\n") {
			t.Errorf("provider log %q does not contain %q", data, want)
		}
	}
}
