package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/poolplan"
	"github.com/gastownhall/gascity/internal/readywork"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/storeref"
)

// One registered rig with no bead store at all (what an earlier gc left when
// it added a rig to a Beads Cloud city without a project of its own) failed
// every session-census read, and the pool-create decision refused every new
// pool session in the city. These tests pin the isolation: such a rig holds
// only its own templates; the city and the other rigs proceed; and every other
// unreadable leg still refuses every create.

// storelessRigCity is a city with a city-scoped worker and a worker in each of
// two rigs: "broken", whose directory holds only what an earlier gc left in a
// store-less rig (routes.jsonl, .env, formulas/), and "healthy". With
// brokenMarker, the broken rig's directory also holds that store file, so its
// store exists and merely cannot be read.
func storelessRigCity(t *testing.T, brokenMarker string) *config.City {
	t.Helper()
	broken := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(broken, ".beads", "routes.jsonl"), `{"prefix":"br","path":"."}`+"\n")
	writeHostedGuardFile(t, filepath.Join(broken, ".beads", ".env"), "GT_ROOT=/city\n")
	writeHostedGuardFile(t, filepath.Join(broken, ".beads", "formulas", "mol-do-work.toml"), "formula = \"mol-do-work\"\n")
	if brokenMarker != "" {
		writeHostedGuardFile(t, filepath.Join(broken, filepath.FromSlash(brokenMarker)), "{}")
	}
	return &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Rigs:      []config.Rig{{Name: "broken", Path: broken}, {Name: "healthy", Path: t.TempDir()}},
		Agents: []config.Agent{
			{Name: "worker", StartCommand: "true", MaxActiveSessions: intPtr(2)},
			{Name: "worker", Dir: "broken", StartCommand: "true", MaxActiveSessions: intPtr(2)},
			{Name: "worker", Dir: "healthy", StartCommand: "true", MaxActiveSessions: intPtr(2)},
		},
	}
}

func agentPlan(cfg *config.City, idx int, id string) createPlan {
	_, qualifiedInstance, poolSlot := poolDesiredRequestIdentity(&cfg.Agents[idx], 1)
	return createPlan{ID: id, Template: cfg.Agents[idx].QualifiedName(), QualifiedInstance: qualifiedInstance, Slot: poolSlot}
}

// The v2 create effect's locked re-census: the store-less rig's leg fails, the
// city's and the healthy rig's creates land, and the broken rig's own create
// is refused as a fence read.
func TestCreateEffect_StorelessRigLegHoldsOnlyItsOwnTemplates(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		t.Run(name, func(t *testing.T) { testCreateEffectStorelessRigLegHoldsOnlyItsOwnTemplates(t, cityPath) })
	}
}

// storelessRigCityPaths are the city directories the isolation is pinned on:
// one with no store of its own, and one `bd connect`ed to a hosted project,
// the case a store-less rig comes from.
func storelessRigCityPaths(t *testing.T) map[string]string {
	t.Helper()
	hosted, _ := writeConnectedLibraryHTTPCity(t, "")
	return map[string]string{"bare city": t.TempDir(), "hosted city": hosted}
}

func testCreateEffectStorelessRigLegHoldsOnlyItsOwnTemplates(t *testing.T, cityPath string) {
	cfg := storelessRigCity(t, "")
	h := newCreateHarness(t, func(host *createEffectHost) { host.cityPath = cityPath })
	for _, id := range []string{"city", "healthy", "broken"} {
		h.reserve(t, id)
	}
	cityPlan, healthyPlan, brokenPlan := agentPlan(cfg, 0, "city"), agentPlan(cfg, 2, "healthy"), agentPlan(cfg, 1, "broken")
	store := beads.NewMemStore()
	pass := &createPass{cfg: cfg, store: store, rigStores: map[string]beads.Store{
		"broken":  &toggleListFailStore{Store: beads.NewMemStore(), fail: true},
		"healthy": beads.NewMemStore(),
	}}
	h.runAll(t, pass, cityPlan, healthyPlan, brokenPlan)
	for _, id := range []string{"city", "healthy"} {
		if s := h.settlementOf(t, id); !s.Landed {
			t.Errorf("%s create settled %+v beside a store-less rig, want it landed", id, s)
		}
	}
	h.assertRefused(t, brokenPlan, createStageFenceRead)
	if rows := sessionRows(t, store); len(rows) != 2 {
		t.Fatalf("session rows = %+v, want the city's and the healthy rig's", rows)
	}
}

// Fail-closed is unchanged for every leg that is not provably store-less: a
// rig whose store exists (any of a store's files is present) but cannot be
// read, and a rig leg whose failure the resolver does not plan as degradable.
// The unreadable rig could hold a row with the city create's alias or runtime
// name, so the city's create is refused too.
func TestCreateEffect_UnreadableRigWithAStoreStillRefusesEveryCreate(t *testing.T) {
	for _, marker := range storelessRigScopeMarkers {
		t.Run(marker, func(t *testing.T) {
			cfg := storelessRigCity(t, marker)
			h := newCreateHarness(t, nil)
			h.reserve(t, "city")
			cityPlan := agentPlan(cfg, 0, "city")
			pass := &createPass{cfg: cfg, store: beads.NewMemStore(), rigStores: map[string]beads.Store{
				"broken":  &toggleListFailStore{Store: beads.NewMemStore(), fail: true},
				"healthy": beads.NewMemStore(),
			}}
			h.runAll(t, pass, cityPlan)
			h.assertRefused(t, cityPlan, createStageFenceRead)
		})
	}
}

// The verdict honors the resolver's per-leg policy: only a PolicyPartialDegrade
// rig leg can be excused, never a PolicyFatal one (the sessions binding or the
// city work store), and never a leg that is not a rig's.
func TestStorelessRigCensusGapsHonorTheLegPolicy(t *testing.T) {
	cfg := storelessRigCity(t, "")
	failed := errors.New("bd list: exit status 1")
	for name, tc := range map[string]struct {
		failures sessionCensusLegFailures
		wantGaps []string
		wantOnly bool
	}{
		"store-less rig, degradable": {sessionCensusLegFailures{{ref: "rig:broken", onError: storeref.PolicyPartialDegrade, err: failed}}, []string{"broken"}, true},
		"store-less rig, fatal":      {sessionCensusLegFailures{{ref: "rig:broken", onError: storeref.PolicyFatal, err: failed}}, nil, false},
		"rig with no .beads at all":  {sessionCensusLegFailures{{ref: "rig:healthy", onError: storeref.PolicyPartialDegrade, err: failed}}, nil, false},
		"city work store":            {sessionCensusLegFailures{{ref: "city:test-city", onError: storeref.PolicyPartialDegrade, err: failed}}, nil, false},
		"sessions binding":           {sessionCensusLegFailures{{ref: "class:infra", onError: storeref.PolicyFatal, err: failed}}, nil, false},
		"store-less rig and the city": {sessionCensusLegFailures{
			{ref: "rig:broken", onError: storeref.PolicyPartialDegrade, err: failed},
			{ref: "city:test-city", onError: storeref.PolicyFatal, err: failed},
		}, []string{"broken"}, false},
		"undeclared rig": {sessionCensusLegFailures{{ref: "rig:ghost", onError: storeref.PolicyPartialDegrade, err: failed}}, nil, false},
	} {
		gaps, only := storelessRigCensusGaps("", cfg, tc.failures)
		if got := strings.Join(sortedRigNames(gaps), ","); got != strings.Join(tc.wantGaps, ",") || only != tc.wantOnly {
			t.Errorf("%s: gaps = %q only = %v, want %q only = %v", name, got, only, strings.Join(tc.wantGaps, ","), tc.wantOnly)
		}
	}
}

// Exec and file providers keep a rig's store outside its directory, and a rig
// that inherits the city's storage binding has its rows remotely: none of
// them is provably store-less, whatever its directory holds.
func TestRigScopeProvablyStorelessRefusesStoresKeptElsewhere(t *testing.T) {
	cfg := storelessRigCity(t, "")
	if !rigScopeProvablyStoreless(t.TempDir(), cfg, "broken") {
		t.Fatal("a bd city's rig with no store files: provably store-less = false, want true")
	}
	// A rig root or .beads that is not there (an unmounted path, a rig that
	// never went through gc rig add) or that is a symlink may hide a store.
	missing := &config.City{Rigs: []config.Rig{{Name: "gone", Path: filepath.Join(t.TempDir(), "gone")}, {Name: "bare", Path: t.TempDir()}, {Name: "linked", Path: t.TempDir()}}}
	if err := os.Symlink(t.TempDir(), filepath.Join(missing.Rigs[2].Path, ".beads")); err != nil {
		t.Fatal(err)
	}
	for _, rig := range missing.Rigs {
		if rigScopeProvablyStoreless(t.TempDir(), missing, rig.Name) {
			t.Errorf("rig %s (%s): provably store-less = true, want false", rig.Name, rig.Path)
		}
	}
	for name, provider := range map[string]string{"exec": "exec:/bin/true", "file": "file"} {
		t.Setenv("GC_BEADS", provider)
		if rigScopeProvablyStoreless(t.TempDir(), cfg, "broken") {
			t.Errorf("%s provider: provably store-less = true, want false", name)
		}
	}
	t.Setenv("GC_BEADS", "")
	if hosted, _ := writeConnectedLibraryHTTPCity(t, ""); !rigScopeProvablyStoreless(hosted, cfg, "broken") {
		t.Error("a `bd connect`ed (library-extension) city's bare rig: provably store-less = false, want true")
	}
	bound := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(bound, ".beads", "metadata.json"), `{"backend":"postgres","storage_endpoint":"opaque-remote","storage_database":"work","dolt_mode":"server"}`)
	if rigScopeProvablyStoreless(bound, cfg, "broken") {
		t.Error("a rig inheriting the city's storage binding: provably store-less = true, want false")
	}
}

// Every consumer but the create decision still sees a failed rig leg as a
// hard error (not a partial result), so none of them can read an unreadable
// leg as an empty one.
func TestCollectAllOpenSessionInfosStillReportsAStorelessRigLegAsAHardError(t *testing.T) {
	cfg := storelessRigCity(t, "")
	_, err := collectAllOpenSessionInfos("", cfg, beads.NewMemStore(), map[string]beads.Store{
		"broken":  &toggleListFailStore{Store: beads.NewMemStore(), fail: true},
		"healthy": beads.NewMemStore(),
	}, nil)
	if err == nil || beads.IsPartialResult(err) || !strings.Contains(err.Error(), `session census leg "rig:broken"`) {
		t.Fatalf("collectOpenSessionInfos with a store-less rig leg = %v, want the hard joined leg error", err)
	}
}

// The legacy planner's create gates: a census whose only gaps are store-less
// rigs plans the city's and the healthy rig's fresh sessions, and holds the
// broken rig's; any other gap holds every template.
func TestFreshPoolPlanningHoldsOnlyTheStorelessRigsTemplates(t *testing.T) {
	cfg := storelessRigCity(t, "")
	for name, tc := range map[string]struct {
		only bool
		want map[int]bool // agent index -> plans
	}{
		"only store-less rig gaps": {only: true, want: map[int]bool{0: true, 1: false, 2: true}},
		"another gap too":          {only: false, want: map[int]bool{0: false, 1: false, 2: false}},
	} {
		for idx, wantPlan := range tc.want {
			bp := &agentBuildParams{
				city:                             cfg,
				agents:                           cfg.Agents,
				beadStore:                        beads.NewMemStore(),
				sessionBeads:                     newSessionBeadSnapshotFromInfos(nil),
				sessionSnapshotCompletenessKnown: true,
				sessionSnapshotComplete:          false,
				sessionCensusStorelessRigs:       map[string]bool{"broken": true},
				sessionCensusOnlyStorelessGaps:   tc.only,
				poolSessionCreateBudget:          poolplan.NewCreateBudget(3),
			}
			agent := &cfg.Agents[idx]
			_, _, plan, err := selectOrPlanPoolSessionBead(bp, agent, agent.QualifiedName(), nil, SessionRequest{Template: agent.QualifiedName(), Tier: "new"}, time.Now(), map[string]bool{}, map[int]bool{})
			if gotPlan := plan != nil && err == nil; gotPlan != wantPlan {
				t.Errorf("%s: %s planned = %v (plan %#v, err %v), want %v", name, agent.QualifiedName(), gotPlan, plan, err, wantPlan)
			}
			if !wantPlan && !errors.Is(err, errPoolSessionCreatePartial) {
				t.Errorf("%s: %s err = %v, want errPoolSessionCreatePartial", name, agent.QualifiedName(), err)
			}
		}
	}
}

func TestAgentBoundToAnyRig(t *testing.T) {
	rigs := map[string]bool{"broken": true}
	for _, tc := range []struct {
		agent *config.Agent
		want  bool
	}{
		{nil, true},
		{&config.Agent{Name: "worker"}, false},
		{&config.Agent{Name: "worker", Dir: "broken"}, true},
		{&config.Agent{Name: "worker", Dir: "broken/sub"}, true},
		{&config.Agent{Name: "worker", Dir: "broken-two"}, false},
		{&config.Agent{Name: "worker", Dir: "healthy"}, false},
	} {
		if got := agentBoundToAnyRig(tc.agent, rigs); got != tc.want {
			t.Errorf("agentBoundToAnyRig(%+v) = %v, want %v", tc.agent, got, tc.want)
		}
	}
}

// noDatabaseStore is a rig store with no database behind it: every read fails
// the way bd answers for a scope that holds no store.
type noDatabaseStore struct{ beads.Store }

func (noDatabaseStore) Get(string) (beads.Bead, error) {
	return beads.Bead{}, errors.New("bd show: exit status 1: Error: no beads database found")
}

func (noDatabaseStore) List(beads.ListQuery) ([]beads.Bead, error) {
	return nil, errors.New("bd list: exit status 1: Error: no beads database found")
}

// The ownerless-runtime reaper stays fail-closed on a store-less rig: the
// create decision's excusal is not the reaper's. A runtime whose owner row a
// store-less rig's leg cannot answer for is not proven ownerless, so it is
// never reaped; only every leg answering "not found" proves an owner missing.
func TestOwnerlessLookupNeverExcusesAStorelessRig(t *testing.T) {
	cfg := storelessRigCity(t, "")
	if !rigScopeProvablyStoreless("", cfg, "broken") {
		t.Fatal("fixture: the broken rig is not provably store-less")
	}
	sessions := beads.NewMemStore()
	lookup := sessionOwnerLookup("", cfg, sessions, map[string]beads.Store{
		"broken":  noDatabaseStore{Store: beads.NewMemStore()},
		"healthy": beads.NewMemStore(),
	}, nil)
	if lookup.notFound("gc-owner") {
		t.Fatal("ownerless lookup proved an owner missing while a store-less rig's leg could not be read; the reaper would kill a live runtime")
	}
	// The control: with the same rig answering "not found", the owner is
	// provably missing, so the test above is sensitive to the failing leg.
	control := sessionOwnerLookup("", cfg, sessions, map[string]beads.Store{
		"broken":  beads.NewMemStore(),
		"healthy": beads.NewMemStore(),
	}, nil)
	if !control.notFound("gc-owner") {
		t.Fatal("control: every leg answering not found did not prove the owner missing")
	}
}

// The v2 boot census leaves a store-less rig's leg out (it holds no row v2
// could refuse to boot over), so one such rig no longer holds the city's v2
// boot; a rig whose store exists but cannot be read still does.
func TestReadV2SessionMigrationGoesOnWithoutAStorelessRig(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		cfg := storelessRigCity(t, "")
		rigs := map[string]beads.Store{"broken": noDatabaseStore{Store: beads.NewMemStore()}, "healthy": beads.NewMemStore()}
		if _, err := readV2SessionMigration(cityPath, "test-city", cfg, beads.NewMemStore(), rigs); err != nil {
			t.Errorf("%s: v2 boot census with a store-less rig = %v, want it to go on without that rig", name, err)
		}
		withStore := storelessRigCity(t, ".beads/metadata.json")
		if _, err := readV2SessionMigration(cityPath, "test-city", withStore, beads.NewMemStore(), rigs); err == nil || !strings.Contains(err.Error(), `session census leg "rig:broken"`) {
			t.Errorf("%s: v2 boot census with an unreadable rig store = %v, want the failed leg", name, err)
		}
	}
}

// The legacy planner computes its gaps from the census with the city's own
// directory; on a hosted city the store-less rig is a gap too.
func TestStorelessRigCensusGapsOnAHostedCity(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		cfg := storelessRigCity(t, "")
		failures := sessionCensusLegFailures{{ref: "rig:broken", onError: storeref.PolicyPartialDegrade, err: errors.New("bd list: exit status 1: Error: no beads database found")}}
		gaps, only := storelessRigCensusGaps(cityPath, cfg, failures)
		if !only || !gaps["broken"] {
			t.Errorf("%s: gaps = %v only = %v, want the store-less rig as the only gap", name, gaps, only)
		}
	}
}

// IM01: the legacy planner end to end. A store-less rig's failing census leg
// leaves the city's and the healthy rig's fresh pool sessions planned and the
// broken rig's held, while every other consumer still sees a partial census.
func TestBuildDesiredStateStorelessRigHoldsOnlyItsOwnFreshPoolSessions(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		t.Run(name, func(t *testing.T) {
			cfg := storelessRigCity(t, "")
			for i := range cfg.Agents {
				cfg.Agents[i].MinActiveSessions = intPtr(1)
				cfg.Agents[i].MaxActiveSessions = intPtr(1)
			}
			rigStores := map[string]beads.Store{"broken": noDatabaseStore{Store: beads.NewMemStore()}, "healthy": beads.NewMemStore()}
			got := buildDesiredStateWithSessionBeads("test-city", cityPath, time.Now().UTC(), cfg, runtime.NewFake(), beads.NewMemStore(), rigStores, newSessionBeadSnapshot(nil), nil, io.Discard)
			planned := map[string]int{}
			for _, tp := range got.State {
				planned[tp.TemplateName]++
			}
			if planned["worker"] != 1 || planned["broken/worker"] != 0 {
				t.Fatalf("planned sessions = %v, want the city's worker planned and broken/worker held", planned)
			}
			if !got.SessionQueryPartial {
				t.Fatal("SessionQueryPartial = false: every consumer but the create gates must still read the census as partial")
			}
		})
	}
}

// IM06: a primary snapshot that failed to load holds every create, store-less
// gaps or not.
func TestFreshPoolPlanningHoldsOnAPrimarySnapshotLoadError(t *testing.T) {
	cfg := storelessRigCity(t, "")
	bp := &agentBuildParams{
		city:                             cfg,
		agents:                           cfg.Agents,
		beadStore:                        beads.NewMemStore(),
		sessionBeads:                     newSessionBeadSnapshotWithError(errors.New("scan failed")),
		sessionSnapshotCompletenessKnown: true,
		sessionSnapshotComplete:          false,
		sessionCensusStorelessRigs:       map[string]bool{"broken": true},
		sessionCensusOnlyStorelessGaps:   true,
		poolSessionCreateBudget:          poolplan.NewCreateBudget(3),
	}
	agent := &cfg.Agents[0]
	_, _, plan, err := selectOrPlanPoolSessionBead(bp, agent, agent.QualifiedName(), nil, SessionRequest{Template: agent.QualifiedName(), Tier: "new"}, time.Now(), map[string]bool{}, map[int]bool{})
	if plan != nil || !errors.Is(err, errPoolSessionCreatePartial) {
		t.Fatalf("plan = %#v err = %v, want no plan and errPoolSessionCreatePartial on a primary snapshot load error", plan, err)
	}
}

// IM20: a store-less rig's gap is never excused while another leg failed too:
// the city work store, the sessions binding, or a rig whose store exists.
func TestCreateEffect_StorelessRigGapNeverExcusesAnotherFailedLeg(t *testing.T) {
	hosted, _ := writeConnectedLibraryHTTPCity(t, "")
	for name, tc := range map[string]struct {
		cityFails   bool
		storedFails bool
	}{
		"the city work store also failed":    {cityFails: true},
		"a rig with a store also failed too": {storedFails: true},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := storelessRigCity(t, "")
			stored := t.TempDir()
			writeHostedGuardFile(t, filepath.Join(stored, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt"}`)
			cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "stored", Path: stored})
			h := newCreateHarness(t, func(host *createEffectHost) { host.cityPath = hosted })
			h.reserve(t, "city")
			cityPlan := agentPlan(cfg, 0, "city")
			var cityStore beads.Store = beads.NewMemStore()
			if tc.cityFails {
				cityStore = &toggleListFailStore{Store: beads.NewMemStore(), fail: true}
			}
			var storedStore beads.Store = beads.NewMemStore()
			if tc.storedFails {
				storedStore = &toggleListFailStore{Store: beads.NewMemStore(), fail: true}
			}
			pass := &createPass{cfg: cfg, store: cityStore, rigStores: map[string]beads.Store{
				"broken":  &toggleListFailStore{Store: beads.NewMemStore(), fail: true},
				"healthy": beads.NewMemStore(),
				"stored":  storedStore,
			}}
			h.runAll(t, pass, cityPlan)
			h.assertRefused(t, cityPlan, createStageFenceRead)
		})
	}
	// The verdict itself, per failed-leg mix.
	cfg := storelessRigCity(t, "")
	stored := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(stored, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt"}`)
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "stored", Path: stored})
	failed := errors.New("read failed")
	storeless := sessionCensusLegFailure{ref: "rig:broken", onError: storeref.PolicyPartialDegrade, err: failed}
	for name, other := range map[string]sessionCensusLegFailure{
		"sessions binding": {ref: "class:infra", onError: storeref.PolicyFatal, err: failed},
		"city work store":  {ref: "city:test-city", onError: storeref.PolicyFatal, err: failed},
		"rig with a store": {ref: "rig:stored", onError: storeref.PolicyPartialDegrade, err: failed},
	} {
		if err := storelessRigCensusGapRefusal(hosted, cfg, sessionCensusLegFailures{storeless, other}, &cfg.Agents[0]); err == nil {
			t.Errorf("store-less rig plus a failed %s: storelessRigCensusGapRefusal = nil, want a refusal", name)
		}
	}
	if err := storelessRigCensusGapRefusal(hosted, cfg, sessionCensusLegFailures{storeless}, &cfg.Agents[0]); err != nil {
		t.Errorf("store-less rig alone: storelessRigCensusGapRefusal = %v, want nil for the city's template", err)
	}
}

// IM21/IM22: city metadata the predicate cannot read or parse keeps every rig
// fail-closed.
func TestRigScopeProvablyStorelessFailsClosedOnUnreadableCityMetadata(t *testing.T) {
	cfg := storelessRigCity(t, "")
	malformed := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(malformed, ".beads", "metadata.json"), "{")
	unreadable := t.TempDir()
	if err := os.MkdirAll(filepath.Join(unreadable, ".beads", "metadata.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, cityPath := range map[string]string{"malformed": malformed, "unreadable": unreadable} {
		if rigScopeProvablyStoreless(cityPath, cfg, "broken") {
			t.Errorf("%s city metadata: provably store-less = true, want false", name)
		}
	}
}

// gc ready (and so gc hook's work query) reads the serving rigs and fails on
// any leg it cannot read. A store-less rig holds no claimable row, so it is
// left out of the frame like an unbound rig; one with a store stays in.
func TestReadyServingRigsLeavesOutAStorelessRig(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		serving, err := readyServingRigs(storelessRigCity(t, ""), cityPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := rigNames(serving); got != "healthy" {
			t.Errorf("%s: serving rigs = %q, want only healthy (the store-less rig left out)", name, got)
		}
		serving, err = readyServingRigs(storelessRigCity(t, ".beads/metadata.json"), cityPath)
		if err != nil {
			t.Fatal(err)
		}
		if got := rigNames(serving); got != "broken,healthy" {
			t.Errorf("%s: serving rigs = %q, want broken kept once it has a store", name, got)
		}
	}
}

func rigNames(rigs []config.Rig) string {
	names := make([]string, 0, len(rigs))
	for _, r := range rigs {
		names = append(names, r.Name)
	}
	return strings.Join(names, ",")
}

// storelessFrameCity is storelessRigCity plus a rig with a store on disk
// ("stored": a metadata.json marker) and a rig whose directory has no .beads
// at all ("bare"), neither of which is provably store-less.
func storelessFrameCity(t *testing.T) *config.City {
	t.Helper()
	cfg := storelessRigCity(t, "")
	stored := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(stored, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt"}`)
	cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "stored", Path: stored}, config.Rig{Name: "bare", Path: t.TempDir()})
	return cfg
}

// The ready frame and the census frame differ by exactly the store-less rigs:
// the census still reads such a leg (and its create gates excuse it), gc
// ready leaves it out; every other rig is in both.
func TestReadyServingFrameLeavesOutOnlyAStorelessRig(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		cfg := storelessFrameCity(t)
		serving, err := readyServingRigs(cfg, cityPath)
		if err != nil {
			t.Fatal(err)
		}
		opened := make(map[string]beads.Store, len(cfg.Rigs))
		for _, rig := range cfg.Rigs {
			opened[rig.Name] = beads.NewMemStore()
		}
		census := strings.Join(sortedStoreNames(servingRigStores(cfg, opened, buildSuspendedRigPathsForCity(cfg, cityPath))), ",")
		claim := strings.Split(rigNames(serving), ",")
		claim = append(claim, "broken")
		slices.Sort(claim)
		if got := strings.Join(claim, ","); got != census {
			t.Errorf("%s: ready frame plus the store-less rig = %q, census frame = %q; they must differ by exactly that rig", name, got, census)
		}
	}
}

// gc ready's open end: the store-less rig is never opened, the healthy rig is,
// and a rig whose store exists but will not open still fails the query, named.
func TestReadyRigLegStoresNeverOpensAStorelessRigAndStillFailsLoud(t *testing.T) {
	prev := readyRigStoreOpener
	t.Cleanup(func() { readyRigStoreOpener = prev })
	for name, cityPath := range storelessRigCityPaths(t) {
		var openedMu sync.Mutex
		opened := map[string]int{}
		readyRigStoreOpener = func(*config.City) rigStoreOpener {
			return func(rigPath, _ string) (beads.Store, error) {
				openedMu.Lock()
				opened[filepath.Base(rigPath)]++
				openedMu.Unlock()
				if strings.Contains(rigPath, "stored-fails") {
					return nil, errors.New("dolt: connection refused")
				}
				return beads.NewMemStore(), nil
			}
		}
		cfg := storelessRigCity(t, "")
		stores, err := readyRigLegStores(cfg, cityPath)
		if err != nil {
			t.Fatalf("%s: readyRigLegStores with a store-less rig = %v, want the healthy rig served", name, err)
		}
		if _, ok := stores["broken"]; ok || stores["healthy"] == nil {
			t.Errorf("%s: rig legs = %v, want healthy only", name, sortedStoreNames(stores))
		}
		openedMu.Lock()
		storelessRigOpens := opened[filepath.Base(cfg.Rigs[0].Path)]
		openedMu.Unlock()
		if storelessRigOpens != 0 {
			t.Errorf("%s: the store-less rig was opened", name)
		}
		failing := filepath.Join(t.TempDir(), "stored-fails")
		writeHostedGuardFile(t, filepath.Join(failing, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt"}`)
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "stored", Path: failing})
		if _, err := readyRigLegStores(cfg, cityPath); err == nil || !strings.Contains(err.Error(), `rig "stored" store:`) {
			t.Errorf("%s: readyRigLegStores with a rig whose store will not open = %v, want the loud failure naming it", name, err)
		}
	}
}

// The API's ready route (GET /work/ready) builds its legs from the same frame:
// the store-less rig's unreadable store is left out, and a rig whose store
// exists but cannot be read still fails the read, named.
func TestReadyWorkLegsLeaveOutAStorelessRigAndStillFailLoud(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		cfg := storelessRigCity(t, "")
		cs := newControllerState(context.Background(), cfg, runtime.NewFake(), events.NewFake(), "test-city", cityPath)
		cs.cityBeadStore = beads.NewMemStore()
		cs.beadStores = map[string]beads.Store{"broken": noDatabaseStore{Store: beads.NewMemStore()}, "healthy": beads.NewMemStore()}
		legs, err := cs.readyWorkLegs(context.Background())
		if err != nil {
			t.Fatalf("%s: readyWorkLegs with a store-less rig = %v", name, err)
		}
		if _, err := readywork.Read(legs, readywork.Query{Status: readywork.StatusInProgress}); err != nil {
			t.Errorf("%s: ready read with a store-less rig = %v, want the city and the healthy rig answered", name, err)
		}
		stored := t.TempDir()
		writeHostedGuardFile(t, filepath.Join(stored, ".beads", "metadata.json"), `{"database":"dolt","backend":"dolt"}`)
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "stored", Path: stored})
		cs.beadStores["stored"] = noDatabaseStore{Store: beads.NewMemStore()}
		legs, err = cs.readyWorkLegs(context.Background())
		if err == nil {
			_, err = readywork.Read(legs, readywork.Query{Status: readywork.StatusInProgress})
		}
		if err == nil || !strings.Contains(err.Error(), "stored") {
			t.Errorf("%s: ready read with an unreadable rig store = %v, want the loud failure naming it", name, err)
		}
	}
}

// The predicate checks a rig's own store files before the provider's
// city.toml peek, so a rig with a store costs no TOML decode.
func TestRigScopeProvablyStorelessChecksTheStoreFilesBeforeDecodingCityTOML(t *testing.T) {
	city := t.TempDir()
	writeHostedGuardFile(t, filepath.Join(city, "city.toml"), "[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"bd\"\n")
	cfg := storelessFrameCity(t)
	before := cityTOMLBeadsPeekDecodes.Load()
	for range 10 {
		if rigScopeProvablyStoreless(city, cfg, "stored") {
			t.Fatal("a rig with a store: provably store-less = true")
		}
	}
	if got := cityTOMLBeadsPeekDecodes.Load() - before; got != 0 {
		t.Fatalf("city.toml decodes for a rig with a store = %d, want 0 (its store files answer first)", got)
	}
}

// A city-scoped seat's custom work query searches every serving rig; a
// store-less rig is left out of that search, as gc ready's frame leaves it out.
func TestAppendRigHookStoresLeavesOutAStorelessRig(t *testing.T) {
	for name, cityPath := range storelessRigCityPaths(t) {
		cfg := storelessFrameCity(t)
		agent := &cfg.Agents[0]
		for _, store := range appendRigHookStores(nil, cityPath, cfg, agent, nil, nil) {
			if store.rig == "broken" {
				t.Errorf("%s: the city seat's hook searches the store-less rig %q", name, store.rig)
			}
		}
	}
}
