package main

import (
	"context"
	"errors"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// refusedWorkCity runs complete legacy controller ticks, with the demand build
// of the supervisor, over a pool "worker" of one codex seat. more is added to
// its city.toml.
type refusedWorkCity struct {
	*CityRuntime
	store beads.Store // the work beads
	rows  beads.Store // the session rows: store itself unless the city is split
	fake  *runtime.Fake
}

// forEachRefusedWorkCity runs fn over a city that keeps everything in one store
// and over a split one, whose session rows live apart from its work beads.
func forEachRefusedWorkCity(t *testing.T, more string, fn func(t *testing.T, c refusedWorkCity)) {
	t.Helper()
	forEachRefusedWorkCityBehind(t, more, nil, fn)
}

// forEachRefusedWorkCityBehind is forEachRefusedWorkCity with front, when not
// nil, between each city's work beads and everything that reads them.
func forEachRefusedWorkCityBehind(t *testing.T, more string, front func(*testing.T, beads.Store) beads.Store, fn func(t *testing.T, c refusedWorkCity)) {
	t.Helper()
	t.Run("one store", func(t *testing.T) {
		// The split-strict gate hides this city's work from its own session
		// store, a split no boot produces; the split city below is the real one.
		if splittest.GateEnabled() {
			t.Skip("the split city covers what the gate simulates here")
		}
		fn(t, newRefusedWorkCity(t, false, more, front))
	})
	t.Run("split", func(t *testing.T) { fn(t, newRefusedWorkCity(t, true, more, front)) })
}

func newRefusedWorkCity(t *testing.T, split bool, more string, front func(*testing.T, beads.Store) beads.Store) refusedWorkCity {
	t.Helper()
	t.Setenv(fsPressureThresholdEnv, "100") // host IO pressure must not skip a tick
	cityPath := t.TempDir()
	tomlPath := filepath.Join(cityPath, "city.toml")
	writeCityRuntimeSoftReloadConfig(t, tomlPath, "")
	base, err := os.ReadFile(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	const agents = `
[daemon]
session_reconciler = "legacy"
shutdown_timeout = "0s"

[providers.codex]
path_check = "true"

[[agent]]
name = "worker"
provider = "codex"
min_active_sessions = 0
max_active_sessions = 1
`
	if err := os.WriteFile(tomlPath, append(base, agents+more...), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, configRev := loadCityRuntimeControllerConfig(t, cityPath)
	var work beads.Store = beads.NewMemStore()
	if split {
		cfg.Storage = splitEnvStorageConfig()
		stubInfraMigrationSource(t)
		work = splittest.NewWorkStore(t, config.EffectiveHQPrefix(cfg))
	}
	if front != nil {
		if split {
			// The strict store has no ready projection for a cache to read, as
			// bd and Dolt stores do; this stands in for it under the same prefix.
			work = &beads.MemStore{IDPrefix: config.EffectiveHQPrefix(cfg)}
		}
		work = front(t, work)
	}
	if split || front != nil {
		work = wrapStoreWithBeadPolicies(work, cfg)
	}
	fake := runtime.NewFake()
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath, CityName: "test-city", TomlPath: tomlPath, ConfigRev: configRev, Cfg: cfg, SP: fake,
		BuildFnWithSessionBeads: supervisorBuildAgentsFnWithSessionBeads(cityPath, "test-city", io.Discard),
		Dops:                    newDrainOps(fake), Rec: events.Discard, Stdout: io.Discard, Stderr: io.Discard,
	})
	cr.od = nil
	cs := newControllerStateWithRoutes(t.Context(), cr.storageRoutes, cfg, fake, events.NewFake(), "test-city", cityPath)
	cs.cityBeadStore = work
	// As the controller does at boot: the demand census finds a split city's
	// work ledger and binding through this registration.
	registerResidencyRoutes(cityPath, cr.storageRoutes, cr.cityBeadStore)
	t.Cleanup(func() { unregisterResidencyRoutes(cityPath, cr.storageRoutes) })
	cr.setControllerState(cs)
	cr.sessionDrains = newDrainTracker()
	c := refusedWorkCity{CityRuntime: cr, store: work, rows: cr.sessionsBeadStore().Store, fake: fake}
	if split == (c.rows == c.store) {
		t.Fatalf("split = %t, but the session rows are in the work store = %t", split, c.rows == c.store)
	}
	return c
}

func (c refusedWorkCity) work(t *testing.T, title string, options map[string]string) string {
	t.Helper()
	meta := map[string]string{beadmeta.RoutedToMetadataKey: "worker"}
	for key, value := range options {
		meta[dispatchOptionMetadataKey(key)] = value
	}
	b, err := c.store.Create(beads.Bead{Title: title, Type: "task", Status: "open", Metadata: meta})
	if err != nil {
		t.Fatal(err)
	}
	return b.ID
}

func (c refusedWorkCity) bead(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := c.store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (c refusedWorkCity) row(t *testing.T, id string) beads.Bead {
	t.Helper()
	b, err := c.rows.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (c refusedWorkCity) ticks(t *testing.T, n int) {
	t.Helper()
	for range n {
		runFixtureTick(c.CityRuntime, "poke")
		awaitCond(t, func() bool { return !c.asyncStarts.busy() }, "the starts of the tick settling")
	}
}

// started returns the launch command of every start so far.
func (c refusedWorkCity) started() []string {
	var commands []string
	for _, call := range c.fake.SnapshotCalls() {
		if call.Method == "Start" {
			commands = append(commands, call.Config.Command)
		}
	}
	return commands
}

// sessions returns the open session rows.
func (c refusedWorkCity) sessions(t *testing.T) []beads.Bead {
	t.Helper()
	rows, err := c.rows.List(beads.ListQuery{Label: sessionBeadLabel})
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// firstSeat returns the first open session row, and ends the test where there is none.
func (c refusedWorkCity) firstSeat(t *testing.T) beads.Bead {
	t.Helper()
	rows := c.sessions(t)
	if len(rows) == 0 {
		t.Fatalf("no session row; started %q", c.started())
	}
	return rows[0]
}

func (c refusedWorkCity) requireStarted(t *testing.T, want ...string) {
	t.Helper()
	if got := c.started(); !slices.Equal(got, want) {
		t.Fatalf("started %q, want %q", got, want)
	}
}

// requireParked checks that a work bead waits for a person, says why, and is
// nobody's, but still knows its pool.
func requireParked(t *testing.T, b beads.Bead, why string) {
	t.Helper()
	if !beadmeta.HasHumanLabel(b.Labels) || !strings.Contains(b.Metadata[beadmeta.LaunchRefusedMetadataKey], why) {
		t.Errorf("bead %s has labels %q and %s = %q, want it labeled for a person with %q",
			b.ID, b.Labels, beadmeta.LaunchRefusedMetadataKey, b.Metadata[beadmeta.LaunchRefusedMetadataKey], why)
	}
	route := b.Metadata[beadmeta.RoutedToMetadataKey] + b.Metadata[beadmeta.RunTargetMetadataKey]
	if b.Status != "open" || b.Assignee != "" || route != "worker" {
		t.Errorf("bead %s is %s, assigned to %q, routed to %q, want it open, unassigned and still routed", b.ID, b.Status, b.Assignee, route)
	}
}

// startFailures is how many starts of a seat failed in a row, the count that
// holds it back.
func startFailures(t *testing.T, store beads.Store, row beads.Bead) int {
	t.Helper()
	ep, err := sessionFrontDoor(store).LoadStartupHealthEpisode(startupHealthEpisodeKey(sessionInfoFromBead(row), row.Metadata["session_name"]))
	if err != nil {
		t.Fatal(err)
	}
	return ep.ConsecutiveCount
}

const (
	unrestrictedCodex = "codex --dangerously-bypass-approvals-and-sandbox"
	readOnlyCodex     = "codex --ask-for-approval never --sandbox read-only"
)

// A bead whose permission option no launch can honor starts no session. It is
// marked for a person once, draws no further seat, and does not hold up the next
// bead of a pool of one. Released as it is, it is marked again; corrected and
// released, it launches as it says.
func TestRefusedWorkIsParkedOnceAndTheNextBeadLaunches(t *testing.T) {
	forEachRefusedWorkCity(t, "", func(t *testing.T, c refusedWorkCity) {
		refused := c.work(t, "mistyped", map[string]string{"sandbox": "readonly"})
		c.ticks(t, 3)
		parked := c.bead(t, refused)
		requireParked(t, parked, `sandbox = "readonly"`)
		c.requireStarted(t)
		if rows := c.sessions(t); len(rows) != 0 {
			t.Errorf("sessions %+v, want none left for a bead that starts none", rows)
		}

		if err := c.store.Update(refused, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HumanLabel}}); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 3)
		parked = c.bead(t, refused)
		requireParked(t, parked, `sandbox = "readonly"`)
		c.requireStarted(t)

		valid := c.work(t, "valid", map[string]string{"sandbox": "read-only"})
		c.ticks(t, 3)
		c.requireStarted(t, readOnlyCodex)
		if again := c.bead(t, refused); !reflect.DeepEqual(again, parked) {
			t.Errorf("the refused bead was written again:\n%+v\nwas\n%+v", again, parked)
		}

		if err := c.store.Close(valid); err != nil {
			t.Fatal(err)
		}
		for _, row := range c.sessions(t) {
			_ = c.fake.Stop(row.Metadata["session_name"])
			if err := c.rows.Close(row.ID); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.store.Update(refused, beads.UpdateOpts{RemoveLabels: []string{beadmeta.HumanLabel}, Metadata: map[string]string{"opt_sandbox": "read-only"}}); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 2)
		c.requireStarted(t, readOnlyCodex, readOnlyCodex)
	})
}

// A warm seat claims whatever its queue serves and keeps its own flags. When it
// has to start again, the bead it holds decides, and one no launch can honor goes
// back: kept, it would wake the seat on every pass and hold the pool's only slot.
func TestRefusedStartGivesBackTheClaimItIsAbout(t *testing.T) {
	forEachRefusedWorkCity(t, "", func(t *testing.T, c refusedWorkCity) {
		first := c.work(t, "first", nil)
		c.ticks(t, 2)
		c.requireStarted(t, unrestrictedCodex)
		seat := c.firstSeat(t)

		claimed := c.work(t, "claimed warm", map[string]string{"sandbox": "readonly"})
		inProgress := "in_progress"
		if err := c.store.Update(claimed, beads.UpdateOpts{Status: &inProgress, Assignee: &seat.ID, Metadata: map[string]string{beadmeta.RoutedToMetadataKey: ""}}); err != nil {
			t.Fatal(err)
		}
		if err := c.store.Close(first); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 1)
		if b := c.bead(t, claimed); b.Assignee != seat.ID || beadmeta.HasHumanLabel(b.Labels) {
			t.Fatalf("the claim of a running seat is %q with labels %q, want it left alone", b.Assignee, b.Labels)
		}

		if err := c.fake.Stop(seat.Metadata["session_name"]); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 3)
		requireParked(t, c.bead(t, claimed), `sandbox = "readonly"`)
		c.requireStarted(t, unrestrictedCodex)
		if n := startFailures(t, c.rows, seat); n != 0 {
			t.Errorf("startup failures of the seat = %d, want none: the bead was at fault", n)
		}
		if row := c.row(t, seat.ID); row.Metadata["last_woke_at"] != "" {
			t.Errorf("last_woke_at = %q, want no start in flight", row.Metadata["last_woke_at"])
		}

		c.work(t, "next", map[string]string{"sandbox": "read-only"})
		c.ticks(t, 3)
		c.requireStarted(t, unrestrictedCodex, readOnlyCodex)
	})
}

// A start that dies at once does not come back with the bare template command
// stored on the row: every further one passes the options of the bead the seat
// holds and the session's own.
func TestStartThatDiedKeepsItsOptions(t *testing.T) {
	for _, tt := range []struct {
		name, overrides string
		options         map[string]string
	}{
		{name: "work bead", options: map[string]string{"sandbox": "read-only"}},
		{name: "session override", overrides: `{"sandbox":"read-only"}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			forEachRefusedWorkCity(t, "", func(t *testing.T, c refusedWorkCity) {
				codex := c.cfg.Providers["codex"]
				codex.ResumeCommand = "codex resume {{.SessionKey}}"
				c.cfg.Providers["codex"] = codex
				work := c.work(t, "step", tt.options)
				c.ticks(t, 2)
				seat := c.firstSeat(t)
				name := seat.Metadata["session_name"]
				before := len(c.started())

				// The seat claims its bead, has a conversation, and goes down.
				inProgress := "in_progress"
				if err := c.store.Update(work, beads.UpdateOpts{Status: &inProgress, Assignee: &seat.ID}); err != nil {
					t.Fatal(err)
				}
				if err := c.rows.SetMetadataBatch(seat.ID, map[string]string{"session_key": "key-1", "template_overrides": tt.overrides}); err != nil {
					t.Fatal(err)
				}
				if err := c.fake.Stop(name); err != nil {
					t.Fatal(err)
				}
				c.fake.StartErrors[name] = runtime.ErrSessionDiedDuringStartup
				c.ticks(t, 2)
				got := c.started()[before:]
				if len(got) == 0 || slices.ContainsFunc(got, func(command string) bool { return command != readOnlyCodex }) {
					t.Errorf("started %q, want nothing but %q", got, readOnlyCodex)
				}
			})
		})
	}
}

// The controller alone reads work beads. Whoever else starts a seat again (an
// attach, a nudge, an API wake) passes the permission options its last launch took
// from them, until the next launch takes others.
func TestOtherStartsKeepThePermissionsOfTheLastLaunch(t *testing.T) {
	forEachRefusedWorkCity(t, "", func(t *testing.T, c refusedWorkCity) {
		work := c.work(t, "sandboxed", map[string]string{"sandbox": "read-only", "model": "o3"})
		c.ticks(t, 2)
		c.requireStarted(t, "codex --ask-for-approval never --model o3 --sandbox read-only")
		seat := c.firstSeat(t)
		requireHandleStarts := func(want string) {
			t.Helper()
			row := c.row(t, seat.ID)
			got, err := resolvedWorkerRuntimeWithConfigAndMetadata(c.cityPath, c.cfg, sessionInfoFromBead(row), "", row.Metadata)
			if err != nil {
				t.Fatal(err)
			}
			if got.StartRefusal != nil || got.Command != want {
				t.Errorf("a start without the controller runs %q (refusal %v), want %q", got.Command, got.StartRefusal, want)
			}
		}
		requireHandleStarts(readOnlyCodex)

		inProgress := "in_progress"
		plain := c.work(t, "plain", nil)
		if err := c.store.Update(plain, beads.UpdateOpts{Status: &inProgress, Assignee: &seat.ID}); err != nil {
			t.Fatal(err)
		}
		if err := c.store.Close(work); err != nil {
			t.Fatal(err)
		}
		if err := c.fake.Stop(seat.Metadata["session_name"]); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 2)
		c.requireStarted(t, "codex --ask-for-approval never --model o3 --sandbox read-only", unrestrictedCodex)
		requireHandleStarts(unrestrictedCodex)
	})
}

func TestParkRefusedWork(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	store := &beads.MemStore{HonorExplicitIDs: true}
	legs := testWorkLegs(t.TempDir(), cfg, store, nil)
	add := func(status, assignee, route string) string {
		b, err := store.Create(beads.Bead{Title: "work", Type: "task", Assignee: assignee, Metadata: map[string]string{beadmeta.RoutedToMetadataKey: route}})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Update(b.ID, beads.UpdateOpts{Status: &status}); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	reason := "no such option"
	park := func(id string) (beads.Bead, error) {
		t.Helper()
		err := legs.parkRefusedWork(&startRefusal{seat: sessionpkg.Info{ID: "gc-9", Template: "worker"}, workBeadID: id, assignee: "gc-9", err: errors.New(reason)})
		b, _ := store.Get(id)
		return b, err
	}

	claimed := add("in_progress", "gc-9", "")
	first, err := park(claimed)
	if err != nil {
		t.Fatal(err)
	}
	requireParked(t, first, "no such option")
	if again, err := park(claimed); err != nil || !reflect.DeepEqual(again, first) {
		t.Errorf("parked again (%v): %+v, want nothing written: %+v", err, again, first)
	}
	reason = "no such value"
	if b, err := park(claimed); err != nil || b.Metadata[beadmeta.LaunchRefusedMetadataKey] != reason {
		t.Errorf("parked for another reason: %+v, %v, want the bead to say %q", b, err, reason)
	}
	if b, err := park(add("closed", "", "worker")); err != nil || beadmeta.HasHumanLabel(b.Labels) {
		t.Errorf("a closed bead: %+v, %v, want it left alone", b, err)
	}
	// No agent serves the route, so the claim stays where somebody finds it.
	if b, err := park(add("in_progress", "gc-9", "nobody")); err == nil || b.Assignee != "gc-9" || !beadmeta.HasHumanLabel(b.Labels) {
		t.Errorf("a claim no lane serves: %+v, %v, want it kept, labeled and reported", b, err)
	}
	// Another session claimed the bead after its options were read: the claim is
	// not the refused start's to label or give back.
	taken := add("in_progress", "gc-7", "worker")
	if err := legs.parkRefusedWork(&startRefusal{seat: sessionpkg.Info{ID: "gc-9", Template: "worker"}, workBeadID: taken, err: errors.New(reason)}); err != nil {
		t.Errorf("a claim made since the options were read: %v", err)
	}
	requireUntouched := func(b beads.Bead) {
		t.Helper()
		if beadmeta.HasHumanLabel(b.Labels) || b.Metadata[beadmeta.LaunchRefusedMetadataKey] != "" || b.Status != "in_progress" || b.Assignee != "gc-7" {
			t.Errorf("another session's claim: %+v, want it left alone", b)
		}
	}
	b, err := store.Get(taken)
	if err != nil {
		t.Fatal(err)
	}
	requireUntouched(b)
	// A claim that lands while the label is written stays too.
	late := add("in_progress", "gc-9", "worker")
	racing := testWorkLegs(t.TempDir(), cfg, claimedOnLabel{MemStore: store, by: "gc-7"}, nil)
	if err := racing.parkRefusedWork(&startRefusal{seat: sessionpkg.Info{ID: "gc-9", Template: "worker"}, workBeadID: late, assignee: "gc-9", err: errors.New(reason)}); err != nil {
		t.Errorf("a claim made while the bead was labeled: %v", err)
	}
	if b, err = store.Get(late); err != nil || b.Status != "in_progress" || b.Assignee != "gc-7" {
		t.Errorf("a claim made while the bead was labeled: %+v, %v, want it kept", b, err)
	}
	for _, id := range []string{"gc-404", "gcg-404"} {
		if _, err := park(id); !errors.Is(err, beads.ErrNotFound) {
			t.Errorf("bead %s: %v, want ErrNotFound", id, err)
		}
	}
	if err := (WorkLegs{}).parkRefusedWork(&startRefusal{workBeadID: claimed, err: errors.New("x")}); err == nil {
		t.Error("parked a bead without a store")
	}
}

// claimedOnLabel lets another session claim a bead just as it is written to.
type claimedOnLabel struct {
	*beads.MemStore
	by string
}

func (s claimedOnLabel) Update(id string, opts beads.UpdateOpts) error {
	if err := s.MemStore.Update(id, beads.UpdateOpts{Assignee: &s.by}); err != nil {
		return err
	}
	return s.MemStore.Update(id, opts)
}

const namedWorkerSession = `
[[named_session]]
template = "worker"
mode = "always"
`

// namedWorker creates the row of the pending named session "worker", stamped with
// the trigger bead.
func (c refusedWorkCity) namedWorker(t *testing.T, trigger string) beads.Bead {
	t.Helper()
	named, err := c.rows.Create(beads.Bead{
		Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel, "agent:worker"},
		Metadata: map[string]string{
			"session_name": "worker", "template": "worker", "agent_name": "worker", "session_origin": "named",
			sessionpkg.NamedSessionMetadataKey: "true", sessionpkg.NamedSessionIdentityMetadata: "worker", sessionpkg.NamedSessionModeMetadata: "always",
			"state": "start-pending", "pending_create_claim": "true", "generation": "1", beadmeta.TriggerBeadIDMetadataKey: trigger,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return named
}

// blockOnGate makes the work bead id wait for an open one, written to leaf as
// another process would, and runs cache's next re-scan. The cache then answers
// for the bead as blocked; a live read never does. id too must have been written
// to leaf: a re-scan keeps the cache's own copy of a row it has just written.
func blockOnGate(t *testing.T, leaf beads.Store, cache *beads.CachingStore, id string) {
	t.Helper()
	gate, err := leaf.Create(beads.Bead{Title: "gate", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.DepAdd(id, gate.ID, "blocks"); err != nil {
		t.Fatal(err)
	}
	cache.ReconcileNowForTest()
	b, err := cache.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if b.IsBlocked == nil || !*b.IsBlocked {
		t.Fatalf("fixture: bead %s reads is_blocked %v, want true", id, b.IsBlocked)
	}
}

// A named session whose trigger waits on a dependency loses its stamp, though the
// live read that finds the bead says nothing of that (gascity#4373).
func TestNamedStartClearsTheStampOfADependencyBlockedTrigger(t *testing.T) {
	var work beads.Store
	var cache *beads.CachingStore
	front := func(t *testing.T, leaf beads.Store) beads.Store {
		work, cache = leaf, primedCacheOver(t, leaf)
		return cache
	}
	forEachRefusedWorkCityBehind(t, namedWorkerSession, front, func(t *testing.T, c refusedWorkCity) {
		trigger := refusedWorkCity{store: work}.work(t, "waits", nil)
		blockOnGate(t, work, cache, trigger)
		named := c.namedWorker(t, trigger)
		c.ticks(t, 1)
		c.requireStarted(t, unrestrictedCodex)
		if got := c.row(t, named.ID).Metadata[beadmeta.TriggerBeadIDMetadataKey]; got != "" {
			t.Errorf("the named session keeps the stamp of the blocked bead %q", got)
		}
	})
}

// The blocked verdict comes from the cache of the store that owns the trigger.
// In a split city that can be the binding: a graph step waits on a dependency
// there, and only the binding's cache says so.
func TestNamedStartClearsTheStampOfADependencyBlockedStepInTheBinding(t *testing.T) {
	c := newRefusedWorkCity(t, true, namedWorkerSession, nil)
	binding := c.graphBeadStore().Store
	cache, ok := binding.(*beads.CachingStore)
	if !ok {
		t.Fatalf("the graph binding is %T, want the controller's cache", binding)
	}
	step, err := cache.Backing().Create(beads.Bead{Title: "step", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	blockOnGate(t, cache.Backing(), cache, step.ID)
	named := c.namedWorker(t, step.ID)
	c.ticks(t, 1)
	c.requireStarted(t, unrestrictedCodex)
	if got := c.row(t, named.ID).Metadata[beadmeta.TriggerBeadIDMetadataKey]; got != "" {
		t.Errorf("the named session keeps the stamp of the blocked step %q", got)
	}
}

// unreadableCache is a bead cache whose cached by-id reads fail.
type unreadableCache struct {
	*beads.CachingStore
	asked *int
}

func (s unreadableCache) Handles() beads.StoreHandles {
	handles := s.CachingStore.Handles()
	handles.Cached = unreadableCachedReader{CachedReader: handles.Cached, asked: s.asked}
	return handles
}

type unreadableCachedReader struct {
	beads.CachedReader
	asked *int
}

func (r unreadableCachedReader) Get(string) (beads.Bead, error) {
	*r.asked++
	return beads.Bead{}, beads.ErrCacheUnavailable
}

// A stamp stays while the cache cannot say whether its bead is blocked.
func TestNamedStartKeepsTheStampWhenTheCachedReadFails(t *testing.T) {
	var work beads.Store
	var cache *beads.CachingStore
	asked := 0
	front := func(t *testing.T, leaf beads.Store) beads.Store {
		work, cache, asked = leaf, primedCacheOver(t, leaf), 0
		return unreadableCache{CachingStore: cache, asked: &asked}
	}
	forEachRefusedWorkCityBehind(t, namedWorkerSession, front, func(t *testing.T, c refusedWorkCity) {
		trigger := refusedWorkCity{store: work}.work(t, "waits", nil)
		blockOnGate(t, work, cache, trigger)
		named := c.namedWorker(t, trigger)
		c.ticks(t, 1)
		c.requireStarted(t, unrestrictedCodex)
		if asked == 0 {
			t.Error("the stamp check never asked the cache")
		}
		if got := c.row(t, named.ID).Metadata[beadmeta.TriggerBeadIDMetadataKey]; got != trigger {
			t.Errorf("the named session is stamped %q, want it to keep %q", got, trigger)
		}
	})
}

// A pool seat launched after its trigger bead became blocked still holds the
// restriction that bead asks for: blocked clears a named stamp, never an option.
func TestPoolLaunchKeepsTheRestrictionOfATriggerBlockedAfterTheMint(t *testing.T) {
	cityPath, cfg := t.TempDir(), &config.City{}
	leaf := beads.NewMemStore()
	cache := primedCacheOver(t, leaf)
	work := wrapStoreWithBeadPolicies(cache, cfg)
	trigger, err := leaf.Create(beads.Bead{Title: "restricted", Type: "task", Status: "open", Metadata: map[string]string{dispatchOptionMetadataKey("sandbox"): "read-only"}})
	if err != nil {
		t.Fatal(err)
	}
	rows := beads.NewMemStore()
	candidate := newTriggerSessionCandidate(t, rows, trigger.ID, nil, "")
	tp := permissionTemplate(t, config.ProviderSpec{})
	candidate.tp.Command, candidate.tp.ResolvedProvider = tp.Command, tp.ResolvedProvider
	blockOnGate(t, leaf, cache, trigger.ID)

	sources := reconcileDispatchOptionSources(startExecutionOptions{}, testSeatWork(cityPath, cfg, work, nil))
	prepared, _, err := buildPreparedStartWithWorkDirResolver(candidate, "", cfg, rows, nil, sources)
	if err != nil {
		t.Fatal(err)
	}
	if prepared.cfg.Command != readOnlyCodex {
		t.Errorf("launches %q, want %q", prepared.cfg.Command, readOnlyCodex)
	}
}

// A configured named session is not rolled back over a refused start, and keeps
// its trigger stamp. The parked bead must not refuse the starts it makes for
// other work.
func TestNamedSessionStartsForOtherWorkThanItsParkedTrigger(t *testing.T) {
	forEachRefusedWorkCity(t, namedWorkerSession, func(t *testing.T, c refusedWorkCity) {
		refused := c.work(t, "mistyped", map[string]string{"sandbox": "readonly"})
		named := c.namedWorker(t, refused)
		c.ticks(t, 1)
		requireParked(t, c.bead(t, refused), `sandbox = "readonly"`)
		c.requireStarted(t)
		if row := c.row(t, named.ID); row.Status == "closed" || row.Metadata[beadmeta.TriggerBeadIDMetadataKey] != refused || startFailures(t, c.rows, row) != 0 {
			t.Errorf("the named session is %+v, want it kept with its stamp and no failure counted", row)
		}

		c.ticks(t, 2)
		c.requireStarted(t, unrestrictedCodex)
	})
}

// Without a bead to park, a session whose own stored options refuse its start is
// tried again at the pace of repeated startup failures, not on every pass.
func TestRefusedTemplateOverridesBackOff(t *testing.T) {
	forEachRefusedWorkCity(t, "", func(t *testing.T, c refusedWorkCity) {
		work := c.work(t, "valid", nil)
		if _, err := c.rows.Create(beads.Bead{
			Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel, "agent:worker"},
			Metadata: map[string]string{
				"session_name": "worker-1", "template": "worker", "agent_name": "worker", "pool_slot": "1",
				"session_origin": "ephemeral", poolManagedMetadataKey: boolMetadata(true), "state": "start-pending",
				"pending_create_claim": "true", "generation": "1", beadmeta.TriggerBeadIDMetadataKey: work,
				"template_overrides": `{"sandbox":"readonly"}`,
			},
		}); err != nil {
			t.Fatal(err)
		}
		c.ticks(t, 3)
		before := c.sessions(t)
		c.ticks(t, 4)
		after := c.sessions(t)
		c.requireStarted(t)
		if len(before) != 1 || len(after) != 1 || before[0].Metadata["generation"] == "1" || before[0].Metadata["generation"] != after[0].Metadata["generation"] {
			t.Errorf("rows %+v then %+v, want the one seat tried and then held back", before, after)
		}
		if len(after) == 1 && (startFailures(t, c.rows, after[0]) == 0 || after[0].Metadata["last_woke_at"] != "") {
			t.Errorf("startup failures = %d, last_woke_at %q, want the refusal counted and no start in flight", startFailures(t, c.rows, after[0]), after[0].Metadata["last_woke_at"])
		}
		if b := c.bead(t, work); beadmeta.HasHumanLabel(b.Labels) {
			t.Errorf("the work bead has labels %q for options it does not carry", b.Labels)
		}
	})
}

// A launch is for all the work its session has claimed, whichever store that lives
// in. Each permission one of the beads asks for holds; where they cannot all hold,
// nothing is launched, and no bead is at fault. Nor is anything while the city's
// store, a class store, the store of the session's own rig or its trigger bead cannot
// be read. The store of another rig stops no start: the log names it, and what the
// last launch took from the session's work holds on.
func TestLaunchHoldsThePermissionsOfEveryClaim(t *testing.T) {
	readOnly := map[string]string{"sandbox": "read-only"}
	networkOff := map[string]string{"sandbox": "network-off"}
	model := map[string]string{"model": "gpt-5.5"}
	const (
		readOnlyModel = "codex --ask-for-approval never --model gpt-5.5 --sandbox read-only"
		record        = `{"sandbox":"read-only"}`
	)
	type claims []map[string]string // the options of each, the oldest first
	for _, tt := range []struct {
		name      string
		writes    map[string]string // the option_defaults of its provider
		rigSeat   bool              // the session is one of the rig's, not the city's
		city, rig claims
		overrides map[string]string // of the session
		recorded  string            // the permission options its last launch took
		suspended bool              // the rig
		dark      string            // the store that does not answer: city, class or rig
		closed    bool              // the rig's store is not open
		namesake  bool              // the rig has the city's name
		trigger   error             // of reading its trigger bead, a bead of the rig
		want      string            // launched, "" when it is refused
		record    string            // on the session afterwards
		unchecked bool              // the log names the rig
		refused   string            // in the refusal
		blamed    bool              // the refusal names the rig's first claim
	}{
		{name: "one in a rig store", rig: claims{readOnly}, want: readOnlyCodex, record: record},
		{name: "beside a newer one without options", rig: claims{readOnly, nil}, want: readOnlyCodex, record: record},
		{name: "beside a newer one with another option", rig: claims{readOnly, model}, want: readOnlyModel, record: record},
		{name: "beside an older one with another option, which the newest supplies", rig: claims{model, readOnly}, want: readOnlyCodex, record: record},
		{name: "beside one in the city's store", city: claims{model}, rig: claims{readOnly}, want: readOnlyModel, record: record},
		{name: "two that agree", city: claims{readOnly}, rig: claims{readOnly}, want: readOnlyCodex, record: record},
		{name: "two that name different values", city: claims{networkOff}, rig: claims{readOnly}, refused: `sandbox = "network-off"`},
		{name: "two in one store that do", rig: claims{networkOff, readOnly}, refused: `"network-off"`},
		{name: "two that cannot both hold", city: claims{networkOff}, rig: claims{{"permission_mode": "suggest"}}, refused: "cannot both hold"},
		{name: "two over what the session itself set", city: claims{networkOff}, rig: claims{readOnly}, overrides: readOnly, want: readOnlyCodex},
		{name: "one no launch can honor", city: claims{model}, rig: claims{{"sandbox": "readonly"}}, refused: `sandbox = "readonly"`, blamed: true},
		{name: "one in a suspended rig, which is not read", rig: claims{readOnly}, suspended: true, dark: "rig", want: unrestrictedCodex},

		{name: "the city's store does not answer", rig: claims{readOnly}, dark: "city", refused: "catalog unavailable"},
		{name: "a class store does not answer", dark: "class", refused: "catalog unavailable"},
		{name: "the store of its own rig does not answer", rigSeat: true, dark: "rig", refused: "rig:frontend: catalog unavailable"},
		{name: "the store of its own rig is not open", rigSeat: true, closed: true, refused: "rig:frontend: its store is not open"},
		{name: "its own rig has the city's name and is never served", rigSeat: true, closed: true, namesake: true, want: unrestrictedCodex},
		{name: "the store of another rig does not answer", city: claims{model}, dark: "rig", want: unrestrictedCodex + " --model gpt-5.5", unchecked: true},
		{name: "the store of another rig is not open", closed: true, want: unrestrictedCodex, unchecked: true},

		{name: "recorded, and every store answers", recorded: record, want: unrestrictedCodex},
		{name: "recorded, while another rig does not answer", recorded: record, dark: "rig", want: readOnlyCodex, record: record, unchecked: true},
		{name: "recorded, while another rig is not open", recorded: record, closed: true, want: readOnlyCodex, record: record, unchecked: true},
		{name: "recorded beside a claim with another option", city: claims{model}, recorded: record, dark: "rig", want: readOnlyModel, record: record, unchecked: true},
		{name: "recorded beside a claim with another permission", city: claims{{"permission_mode": "suggest"}}, recorded: record, dark: "rig", want: "codex --ask-for-approval on-request --sandbox read-only", record: `{"permission_mode":"suggest","sandbox":"read-only"}`, unchecked: true},
		{name: "recorded beside a claim that names another value", city: claims{networkOff}, recorded: record, dark: "rig", refused: "the work of its last launch", unchecked: true},
		{name: "recorded under what the session itself set", overrides: networkOff, recorded: record, dark: "rig", want: "codex --ask-for-approval never --sandbox network-off", record: record, unchecked: true},
		{name: "recorded, but not to be read", recorded: `{"sandbox"`, dark: "rig", refused: "work_permissions", unchecked: true},
		{name: "recorded, but the config writes something else now", writes: networkOff, recorded: record, dark: "rig", refused: "a work bead may only set what the config leaves open", unchecked: true},
		{name: "recorded, but nothing a launch can honor", recorded: `{"sandbox":"gone"}`, dark: "rig", refused: `sandbox = "gone"`, unchecked: true},

		{name: "none, and the trigger cannot be read", trigger: errors.New("database is locked"), refused: "database is locked"},
		{name: "none, and the trigger is gone", trigger: beads.ErrNotFound, want: unrestrictedCodex},
		{name: "none, and the trigger is in a rig that is not open", trigger: beads.ErrNotFound, closed: true, refused: "trigger bead fe-0: rig:frontend: its store is not open", unchecked: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			logged := captureStdLog(t)
			cityPath := t.TempDir()
			city, rig := beads.Store(beads.NewMemStore()), beads.Store(&beads.MemStore{IDPrefix: "fe"})
			triggerID := ""
			if tt.trigger != nil {
				triggerID = "fe-0"
			}
			candidate := newTriggerSessionCandidate(t, city, triggerID, tt.overrides, "rig:frontend")
			if err := city.SetMetadata(candidate.info.ID, sessionpkg.WorkPermissionsMetadataKey, tt.recorded); err != nil {
				t.Fatal(err)
			}
			candidate.info.WorkPermissions = tt.recorded
			tp := permissionTemplate(t, config.ProviderSpec{OptionDefaults: tt.writes})
			candidate.tp.Command, candidate.tp.ResolvedProvider = tp.Command, tp.ResolvedProvider
			if tt.rigSeat {
				candidate.tp.RigName = "frontend"
			}
			for _, options := range tt.city {
				assignInProgressWork(t, city, candidate.info.ID, options)
			}
			for _, options := range tt.rig {
				assignInProgressWork(t, rig, candidate.info.ID, options)
			}
			row := city
			switch tt.dark {
			case "city":
				city = &listErrorStore{Store: city}
			case "rig":
				rig = &listErrorStore{Store: rig}
			case "class":
				routes := splitRoutes(&listErrorStore{Store: beads.NewMemStore()})
				registerResidencyRoutes(cityPath, routes, func() beads.Store { return city })
				t.Cleanup(func() { unregisterResidencyRoutes(cityPath, routes) })
			}
			cfg := declaredRigsConfig("frontend")
			cfg.Rigs[0].Suspended = tt.suspended
			rigs := map[string]beads.Store{"frontend": rig}
			if tt.closed {
				rigs = nil
			}
			if tt.namesake {
				cfg.Workspace.Name = "frontend"
			}
			sources := dispatchOptionSources{
				claimedWork: reachableClaimedWorkProbe(testSeatWork(cityPath, cfg, city, rigs)),
				trigger:     func(string) (beads.Bead, error) { return beads.Bead{}, tt.trigger },
			}

			prepared, _, err := buildPreparedStartWithWorkDirResolver(candidate, "", cfg, city, nil, sources)
			if got := strings.Contains(logged.String(), "rig:frontend cannot be read"); got != tt.unchecked {
				t.Errorf("the log names the rig: %v, want %v:\n%s", got, tt.unchecked, logged)
			}
			if tt.refused == "" {
				if err != nil {
					t.Fatal(err)
				}
				if prepared.cfg.Command != tt.want {
					t.Errorf("launches %q, want %q", prepared.cfg.Command, tt.want)
				}
				if got := storedSessionMetadata(t, row, candidate.info.ID)[sessionpkg.WorkPermissionsMetadataKey]; got != tt.record {
					t.Errorf("records %q, want %q", got, tt.record)
				}
				return
			}
			var refusal *startRefusal
			if !errors.As(err, &refusal) || !strings.Contains(err.Error(), tt.refused) || (refusal.workBeadID != "") != tt.blamed {
				t.Fatalf("refused with %v, want a refusal that says %q and blames a bead: %v", err, tt.refused, tt.blamed)
			}
		})
	}
}

// darkRigCity runs legacy ticks over one pool seat, whose claim with sandbox =
// "read-only" is in the store of rig alpha.
type darkRigCity struct {
	refusedWorkCity
	alpha *beads.MemStore
	seat  beads.Bead
	tp    TemplateParams
}

// newDarkRigCity makes the seat one of rig, or of the city with "".
func newDarkRigCity(t *testing.T, rig, recorded string) darkRigCity {
	t.Helper()
	template := strings.TrimPrefix(rig+"/worker", "/")
	store := beads.NewMemStore()
	c := darkRigCity{refusedWorkCity: refusedWorkCity{store: store, rows: store, fake: runtime.NewFake()}, alpha: &beads.MemStore{IDPrefix: "ra"}}
	seat, err := c.store.Create(poolRow("", template, 1, "start-pending", "agent_name", template, "pending_create_claim", "true", sessionpkg.WorkPermissionsMetadataKey, recorded))
	if err != nil {
		t.Fatal(err)
	}
	c.seat = seat
	assignInProgressWork(t, c.alpha, seat.ID, map[string]string{"sandbox": "read-only"})
	cfg := residencyTestConfig()
	cfg.Agents = []config.Agent{{Name: "worker", Dir: rig, MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}}
	c.CityRuntime = &CityRuntime{
		cityPath: t.TempDir(), cityName: "test-city", cfg: cfg, sp: c.fake, standaloneCityStore: c.store,
		sessionDrains: newDrainTracker(), rec: events.Discard, stdout: io.Discard, stderr: io.Discard,
	}
	c.tp = permissionTemplate(t, config.ProviderSpec{})
	c.tp.SessionName, c.tp.TemplateName, c.tp.RigName = seat.Metadata["session_name"], template, rig
	return c
}

// ticksOver runs n ticks with the given stores of rig alpha open.
func (c darkRigCity) ticksOver(t *testing.T, n int, alpha map[string]beads.Store) {
	t.Helper()
	c.standaloneRigStores = alpha
	for range n {
		c.beadReconcileTick(context.Background(), newSeatWork(c.workLegs()), DesiredStateResult{
			State: map[string]TemplateParams{c.tp.SessionName: c.tp}, PoolDesiredCounts: map[string]int{c.tp.TemplateName: 1},
		}, c.loadSessionBeadSnapshot(), nil, true)
		awaitCond(t, func() bool { return !c.asyncStarts.busy() }, "the starts of the tick settling")
	}
}

func (c darkRigCity) episode(t *testing.T) sessionpkg.StartupHealthEpisode {
	t.Helper()
	episode, err := sessionFrontDoor(c.store).LoadStartupHealthEpisode(startupHealthEpisodeKey(sessionInfoFromBead(c.seat), c.tp.SessionName))
	if err != nil {
		t.Fatal(err)
	}
	return episode
}

// The store of its own rig holds a seat back while it does not answer or is not
// open, at the pace of failed starts, and marks no bead. Once it answers, the seat
// starts as its work says.
func TestUnreadWorkHoldsItsSeatBack(t *testing.T) {
	for name, tt := range map[string]struct {
		alpha func(beads.Store) map[string]beads.Store
		why   string
	}{
		"does not answer": {func(s beads.Store) map[string]beads.Store {
			return map[string]beads.Store{"alpha": &listErrorStore{Store: s}}
		}, "rig:alpha: catalog unavailable"},
		"is not open": {func(beads.Store) map[string]beads.Store { return nil }, "rig:alpha: its store is not open"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newDarkRigCity(t, "alpha", "")
			c.ticksOver(t, 3, tt.alpha(c.alpha))
			before := c.episode(t)
			c.ticksOver(t, 3, tt.alpha(c.alpha))
			after := c.episode(t)
			c.requireStarted(t)
			if before.ConsecutiveCount == 0 || after.ConsecutiveCount != before.ConsecutiveCount || !strings.Contains(after.LastDetail, tt.why) {
				t.Errorf("startup failures %+v then %+v, want the seat tried and then held back over %q", before, after, tt.why)
			}
			work, err := c.alpha.List(beads.ListQuery{Status: "in_progress"})
			if err != nil || len(work) != 1 || work[0].Assignee != c.seat.ID || len(work[0].Labels) != 0 {
				t.Errorf("the claimed work is %+v, %v, want it left alone", work, err)
			}

			after.BackoffUntil = time.Time{}
			if err := sessionFrontDoor(c.store).SaveStartupHealthEpisode(after); err != nil {
				t.Fatal(err)
			}
			c.ticksOver(t, 1, map[string]beads.Store{"alpha": c.alpha})
			c.requireStarted(t, readOnlyCodex)
		})
	}
}

// A rig that does not answer does not stop the seats of the city, whose agents may
// be the ones to repair it. What a seat was launched with before holds on, and stays
// on record, until the rig answers.
func TestUnreadRigDoesNotStopTheCity(t *testing.T) {
	const record = `{"sandbox":"read-only"}`
	for recorded, want := range map[string]string{"": unrestrictedCodex, record: readOnlyCodex} {
		t.Run("recorded "+recorded, func(t *testing.T) {
			logged := captureStdLog(t)
			c := newDarkRigCity(t, "", recorded)
			c.ticksOver(t, 1, map[string]beads.Store{"alpha": &listErrorStore{Store: c.alpha}})
			c.requireStarted(t, want)
			if got := c.bead(t, c.seat.ID).Metadata[sessionpkg.WorkPermissionsMetadataKey]; got != recorded {
				t.Errorf("the seat records %q, want %q as before", got, recorded)
			}
			if c.episode(t).ConsecutiveCount != 0 {
				t.Errorf("startup failures %+v, want none", c.episode(t))
			}
			if !strings.Contains(logged.String(), "ERROR: session "+c.seat.ID) || !strings.Contains(logged.String(), "rig:alpha cannot be read: a claim it holds there was not checked") {
				t.Errorf("the log does not name the rig:\n%s", logged)
			}
		})
	}
}

// The commit of a runtime that already runs launches nothing, so what the session
// has claimed since does not matter to it.
func TestAdoptionReadsNoWorkOptions(t *testing.T) {
	tp := permissionTemplate(t, config.ProviderSpec{})
	candidate, cfg, store := newOptionSessionWithWork(t, tp.ResolvedProvider, tp.Command, map[string]string{"sandbox": "readonly"})
	if err := store.SetMetadataBatch(candidate.info.ID, map[string]string{"state": "active", "pending_create_claim": "true"}); err != nil {
		t.Fatal(err)
	}
	info, err := sessionFrontDoor(store).Get(candidate.info.ID)
	if err != nil {
		t.Fatal(err)
	}
	var refusal *startRefusal
	if _, _, err := buildPreparedStart(startCandidate{info: info, tp: candidate.tp}, cfg, store); !errors.As(err, &refusal) || refusal.workBeadID == "" {
		t.Fatalf("a launch is prepared with %v, want it refused over the claimed bead", err)
	}
	if _, _, err := buildPreparedStart(startCandidate{info: info, tp: candidate.tp, reuseExistingRuntime: true}, cfg, store); err != nil {
		t.Errorf("reusing the runtime: %v", err)
	}
	if ok, _ := recoverRunningPendingCreate(t.TempDir(), info, candidate.tp, cfg, store, nil, clock.Real{}, io.Discard, nil); !ok {
		t.Error("the running session was not adopted")
	}
}

// What a session override adds to the agent's own resume command is no setting
// of the config, which a work bead has to leave alone.
func TestWorkOptionsBesideOverrideAndOwnResumeCommand(t *testing.T) {
	agent := config.Agent{Name: "worker", Provider: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}
	resolved, err := config.ResolveProvider(&agent, nil, map[string]config.ProviderSpec{"codex": {}}, presentOnPath)
	if err != nil {
		t.Fatal(err)
	}
	command, err := config.ProviderTemplateCommand(resolved, "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	candidate, cfg, store := newOptionSessionWithWork(t, resolved, command, map[string]string{"permission_mode": "suggest"})
	candidate.info.TemplateOverrides = `{"sandbox":"read-only"}`
	prepared, _, err := buildPreparedStart(candidate, cfg, store)
	if err != nil {
		t.Fatal(err)
	}
	if want := "codex --ask-for-approval on-request --sandbox read-only"; prepared.cfg.Command != want {
		t.Errorf("launches %q, want %q", prepared.cfg.Command, want)
	}
}

// A retry or check control bead is made from its step and has its options. They
// are for the step's worker: the dispatcher that runs the control takes none.
func TestControlBeadOptionsDoNotRefuseItsDispatcher(t *testing.T) {
	dispatcher := &config.ResolvedProvider{Command: "gc convoy control --serve"}
	options := map[string]string{"opt_permission_mode": "plan", "opt_effort": "high"}
	for kind, want := range map[string]map[string]string{
		beadmeta.KindRetry: {},
		beadmeta.KindRalph: {},
		"":                 {"permission_mode": "plan"},
	} {
		meta := maps.Clone(options)
		meta[beadmeta.KindMetadataKey] = kind
		got, _ := workBeadOptionOverrides(beads.Bead{ID: "gc-1", Metadata: meta}, dispatcher)
		if !maps.Equal(got, want) {
			t.Errorf("a %q bead asks for %v, want %v", kind, got, want)
		}
	}
}

// refusedStartKit is the v2 launch kit on a codex provider, over row gc-1 and
// work bead gc-2.
func refusedStartKit(t *testing.T, kind string, row, work beads.Bead) *txKit {
	t.Helper()
	m := beads.NewMemStoreFrom(0, []beads.Bead{row, work}, nil)
	k := newTxKitOn(t, m, simLegBacking{simBacking{m}})
	k.it.Kind, k.it.Deadline = kind, gatherNow.Add(70*time.Second)
	k.p.Runtime = &startHookLeaf{recordingLeaf: k.leaf}
	template := permissionTemplate(t, config.ProviderSpec{})
	for key, res := range k.p.World.Templates.entries {
		res.TP.Command, res.TP.ResolvedProvider = template.Command, template.ResolvedProvider
		k.p.World.Templates.entries[key] = res
	}
	return k
}

// The v2 start effect ends a refused start the same way, and its adoption of a
// running session refuses nothing.
func TestV2RefusedStartParksTheWorkBead(t *testing.T) {
	work := func(status, assignee string) beads.Bead {
		return beads.Bead{
			ID: "gc-2", Title: "mistyped", Type: "task", Status: status, Assignee: assignee,
			Metadata: map[string]string{"opt_sandbox": "readonly", beadmeta.RoutedToMetadataKey: "worker"},
		}
	}
	seat := func(state string, meta ...string) beads.Bead {
		return poolRow("gc-1", "worker", 1, state, append([]string{"generation", "3", "instance_token", "tok"}, meta...)...)
	}
	for _, tt := range []struct {
		name      string
		row, work beads.Bead
		status    string // of the row afterwards
	}{
		{name: "the trigger of a pending seat", row: seat("start-pending", "pending_create_claim", "true", beadmeta.TriggerBeadIDMetadataKey, "gc-2"), work: work("open", ""), status: "closed"},
		{name: "the trigger of a pending named session", row: seat("start-pending", "pending_create_claim", "true", beadmeta.TriggerBeadIDMetadataKey, "gc-2",
			sessionpkg.NamedSessionMetadataKey, "true", sessionpkg.NamedSessionIdentityMetadata, "worker", sessionpkg.NamedSessionModeMetadata, "on_demand"), work: work("open", ""), status: "open"},
		{name: "the claim of a stopped seat", row: seat("asleep"), work: work("in_progress", "gc-1"), status: "open"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			k := refusedStartKit(t, intentStart, tt.row, tt.work)
			k.p.World.Env.Cfg.NamedSessions = []config.NamedSession{{Template: "worker", Mode: "on_demand"}}
			s := k.runKind()
			if s.Outcome != settledFailed || s.Cause != causePrepare || len(k.starts()) != 0 {
				t.Fatalf("settlement %+v with starts %+v, want a failed prepare and none", s, k.starts())
			}
			b, err := k.backing.Get("gc-2")
			if err != nil {
				t.Fatal(err)
			}
			requireParked(t, b, `sandbox = "readonly"`)
			if got := k.status(); got != tt.status {
				t.Errorf("the seat is %s, want %s", got, tt.status)
			}
			row, err := k.backing.Get("gc-1")
			if err != nil {
				t.Fatal(err)
			}
			if n := startFailures(t, k.backing, row); n != 0 || row.Metadata["wake_attempts"] != "" || row.Metadata["last_woke_at"] != "" {
				t.Errorf("startup failures = %d, row %v, want no failure counted and no start in flight: the bead was at fault", n, row.Metadata)
			}
		})
	}

	// Work that cannot be read is a failed start, and marks no bead.
	k := refusedStartKit(t, intentStart, seat("asleep"), work("in_progress", "gc-1"))
	k.p.reads.legs = testWorkLegs(k.p.World.CityPath, k.p.World.Env.Cfg, &listErrorStore{Store: k.backing}, nil).readOnly()
	if s := k.runKind(); s.Outcome != settledFailed || s.Cause != causePrepare || len(k.starts()) != 0 || !errors.Is(s.Err, errWorkUnread) {
		t.Errorf("work that cannot be read: settlement %+v with starts %+v, want a failed prepare and none", s, k.starts())
	}
	if b, _ := k.backing.Get("gc-2"); b.Assignee != "gc-1" || beadmeta.HasHumanLabel(b.Labels) {
		t.Errorf("the claim that cannot be read is %+v, want it left alone", b)
	}
	if row, _ := k.backing.Get("gc-1"); startFailures(t, k.backing, row) != 1 {
		t.Errorf("startup failures = %d, want the one", startFailures(t, k.backing, row))
	}

	k = refusedStartKit(t, intentAdopt, seat("creating"), work("in_progress", "gc-1"))
	k.runtimeAs("gc-1", "tok", nil)
	if s := k.runKind(); s.Outcome != settledLanded {
		t.Errorf("adopting the running session: %+v, want it committed", s)
	}
	if b, _ := k.backing.Get("gc-2"); b.Assignee != "gc-1" || beadmeta.HasHumanLabel(b.Labels) {
		t.Errorf("the claim of the adopted session is %+v, want it left alone", b)
	}
}

// The v2 start effect records in its PreWake what permission options it takes from
// the seat's work, the bead it binds the seat to included, for the starts that read
// no work. A start that fails leaves the record; one that takes none clears it.
func TestV2StartRecordsThePermissionsOfItsWork(t *testing.T) {
	const record = `{"sandbox":"read-only"}`
	work := func(status, assignee string, options ...string) beads.Bead {
		b := beads.Bead{ID: "gc-2", Title: "step", Type: "task", Status: status, Assignee: assignee, Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "worker"}}
		for i := 0; i+1 < len(options); i += 2 {
			b.Metadata[options[i]] = options[i+1]
		}
		return b
	}
	for _, tt := range []struct {
		name     string
		recorded string // on the row before
		work     beads.Bead
		binds    bool // the start binds the seat to the work
		fails    bool
		darkRig  bool // another rig's store does not answer
		launched string
		want     string // on the row afterwards
	}{
		{name: "the claim of the seat", work: work("in_progress", "gc-1", "opt_sandbox", "read-only"), launched: readOnlyCodex, want: record},
		{name: "the bead the start binds it to", work: work("open", "", "opt_sandbox", "read-only"), binds: true, launched: readOnlyCodex, want: record},
		{name: "a start that fails", work: work("in_progress", "gc-1", "opt_sandbox", "read-only"), fails: true, want: record},
		{name: "work that asks for none", recorded: record, work: work("in_progress", "gc-1", "opt_model", "o3"), launched: unrestrictedCodex + " --model o3"},
		{name: "work that cannot be honored", recorded: record, work: work("in_progress", "gc-1", "opt_sandbox", "readonly"), want: record},
		{name: "work of a rig that does not answer", recorded: record, work: work("open", ""), darkRig: true, launched: readOnlyCodex, want: record},
	} {
		t.Run(tt.name, func(t *testing.T) {
			row := poolRow("gc-1", "worker", 1, "asleep", "generation", "3", "instance_token", "tok", sessionpkg.WorkPermissionsMetadataKey, tt.recorded)
			k := refusedStartKit(t, intentStart, row, tt.work)
			if tt.binds {
				k.p.Alloc.Snapshot.Entries[k.it.Key] = &selectionEntry{Binding: &bindingTarget{Patch: sessionpkg.MetadataPatch{beadmeta.TriggerBeadIDMetadataKey: "gc-2"}}}
			}
			if tt.fails {
				k.sp.nextStart = errors.New("boom")
			}
			if tt.darkRig {
				k.p.reads.legs = testWorkLegs(k.p.World.CityPath, declaredRigsConfigWith(k.p.World.Env.Cfg, "frontend"), k.backing,
					map[string]beads.Store{"frontend": &listErrorStore{Store: beads.NewMemStore()}}).readOnly()
			}
			settled := k.runKind()
			var launched string
			if starts := k.starts(); len(starts) == 1 && !tt.fails {
				launched = starts[0].Command
			}
			if launched != tt.launched {
				t.Errorf("launched %q (%+v), want %q", launched, settled, tt.launched)
			}
			if got := k.meta(sessionpkg.WorkPermissionsMetadataKey); got != tt.want {
				t.Errorf("the row records %q, want %q", got, tt.want)
			}
		})
	}
}
