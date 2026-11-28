package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// mc-3ixn3.16: on a split-storage city the legacy reconciler hands every close
// path its SESSIONS store, and the close side read work from it. The census was
// fixed for this in #5280; these pin the gate and release side. Each path runs
// on both shapes a legacy controller serves:
//
//   - split (maintainer-city, stage-mc): sessions on the binding the reconciler
//     leads with, work in a distinct registered city work store;
//   - single (stage-dolt): one store is both, registered as the work store.
//
// Staging journeys J39 (C, E, F) and J29 (S, A) on stage-mc are the evidence.

// workShapes are the two topologies every test here runs on.
var workShapes = []string{"single", "split"}

// registerWorkShape registers cityPath as a controller serving shape would, and
// returns the city work store: sessions itself on a single-store city, a
// distinct store beside the binding on a split one.
func registerWorkShape(t *testing.T, cityPath, shape string, sessions beads.Store) beads.Store {
	t.Helper()
	work := sessions
	if shape == "split" {
		work = beads.NewMemStore()
	}
	registerWorkShapeWith(t, cityPath, shape, sessions, work)
	return work
}

// registerWorkShapeWith is registerWorkShape with the caller's work store (the
// sessions store itself on a single-store city).
func registerWorkShapeWith(t *testing.T, cityPath, shape string, sessions, work beads.Store) {
	t.Helper()
	var routes *storageRoutes
	if shape == "split" {
		routes = splitRoutes(sessions)
	}
	registerResidencyRoutes(cityPath, routes, func() beads.Store { return work })
	t.Cleanup(func() { unregisterResidencyRoutes(cityPath, routes) })
}

var seatWorkNow = time.Date(2026, 10, 8, 12, 0, 0, 0, time.UTC)

// seatWorkPaths are the two reads a gate answers from: one seat's identities
// listed live (a one-shot command, a v2 effect), or a tick's read of every
// assignee.
var seatWorkPaths = []string{"live", "index"}

// seatWorkOn is the SeatWork a gate reads on path: the tick's read over the
// city's registered work store, or info's own live read of it, wide enough
// for every gate's scope.
func seatWorkOn(path, cityPath string, cfg *config.City, leading beads.Store, rigs map[string]beads.Store, info session.Info) *SeatWork {
	legs := testWorkLegs(cityPath, cfg, leading, rigs)
	if path == "index" {
		return newSeatWork(legs)
	}
	return seatWorkFor(legs, RefuseScope{ids: append(poolSlotRetireAssigneeIdentities(info, cfg), drainAckAssigneeIdentities(info, cfg)...)})
}

// cachedWorkStore is store behind a primed CachingStore, as a controller's work
// store is.
func cachedWorkStore(t *testing.T, store beads.Store) *beads.CachingStore {
	t.Helper()
	cached := beads.NewCachingStore(store, nil)
	if err := cached.PrimeActive(); err != nil {
		t.Fatal(err)
	}
	return cached
}

// createWork creates a work bead in store assigned to assignee.
func createWork(t *testing.T, store beads.Store, status, assignee string, meta map[string]string) beads.Bead {
	t.Helper()
	work, err := store.Create(beads.Bead{Title: "work " + status, Type: "task", Status: "open", Assignee: assignee, Metadata: meta})
	if err != nil {
		t.Fatalf("create work: %v", err)
	}
	if status != "open" {
		if err := store.Update(work.ID, beads.UpdateOpts{Status: &status}); err != nil {
			t.Fatalf("set work status %s: %v", status, err)
		}
	}
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("reload work: %v", err)
	}
	return got
}

func assertWork(t *testing.T, store beads.Store, id, status, assignee string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get(%s): %v", id, err)
	}
	if got.Status != status || got.Assignee != assignee {
		t.Fatalf("work %s: status=%q assignee=%q, want %q/%q", id, got.Status, got.Assignee, status, assignee)
	}
}

// splitKilledSeat is newKilledSeatEnv on shape, with ticks that carry the city
// path, so the reconciler resolves the registered work store as a controller
// does.
func splitKilledSeat(t *testing.T, shape string, agent config.Agent) (*killedSeatEnv, beads.Store) {
	t.Helper()
	e := newKilledSeatEnv(t, agent)
	return e, registerWorkShape(t, e.city, shape, e.store)
}

func tickAtCity(t *testing.T, e *killedSeatEnv, assigned []beads.Bead) {
	t.Helper()
	tickAtCityWatching(t, e, assigned, nil)
}

// tickAtCityWatching is tickAtCity that hands watch the reconcile half of the
// tick, after the census.
func tickAtCityWatching(t *testing.T, e *killedSeatEnv, assigned []beads.Bead, watch func(reconcile func())) {
	t.Helper()
	ds := buildDesiredState("kill-town", e.city, e.now, e.cfg, e.sp, e.store, io.Discard)
	reconcile := func() {
		reconcileSessionBeadsAtPath(
			context.Background(), e.city, []beads.Bead{e.reload(t, e.seat.ID)}, ds.State, map[string]bool{e.cfg.Agents[0].QualifiedName(): true},
			e.cfg, e.sp, e.store, newFakeDrainOps(), assigned, nil, nil, e.dt, ds.PoolDesiredCounts, false, nil, "kill-town",
			nil, e.clk, events.Discard, 0, 0, io.Discard, io.Discard,
		)
	}
	if watch == nil {
		reconcile()
		return
	}
	watch(reconcile)
}

// J39 C: a killed seat's lane-visible claim on the city work store is released
// by B1's own release, and the seat closes. On a split city the release read
// the binding, the seat closed holding the claim, and only the orphan backstop
// freed it.
func TestSplitStoreWork_KilledSeatReleasesItsWorkStoreClaim(t *testing.T) {
	for _, shape := range workShapes {
		t.Run(shape, func(t *testing.T) {
			e := newKilledSeatEnv(t, persistentWorker())
			work, registered := e.store, beads.Store(e.store)
			if shape == "split" {
				// maintainer-city's work store: remote, behind the
				// controller's event-fed cache.
				work = &killRaceStore{Store: beads.NewMemStore()}
				registered = cachedWorkStore(t, work)
			}
			registerWorkShapeWith(t, e.city, shape, e.store, registered)
			routed := createWork(t, registered, "open", e.seat.ID, routedClaim())

			// The tick's gates and B1 read the work store only through the
			// tick's read, and the close-time re-read takes a controller's
			// cache: no list keyed by an assignee reaches a split city's work
			// store. On a single-store city the work store is the local
			// sessions store, which the re-read reads live.
			var perIdentity []beads.ListQuery
			tickAtCityWatching(t, e, claims(routed), func(reconcile func()) {
				work.afterList = func(q beads.ListQuery, _ []beads.Bead) {
					if q.Assignee != "" || len(q.Assignees) > 0 {
						perIdentity = append(perIdentity, q)
					}
				}
				defer func() { work.afterList = nil }()
				reconcile()
			})

			assertWork(t, work, routed.ID, "open", "")
			assertClosedAsKilled(t, e.reload(t, e.seat.ID))
			if shape == "split" && len(perIdentity) != 0 {
				t.Fatalf("the tick read the work store per identity %d times (first %+v); want only the index's lists", len(perIdentity), perIdentity[0])
			}
		})
	}
}

// J39 E and F: started work (blocked in_progress) and a directly assigned plain
// task on the city work store keep the killed seat, past the stranded grace,
// with the work kept and no stranded branch. On a split city the close read
// the binding, found nothing and closed the seat.
func TestSplitStoreWork_KilledSeatKeepsItsSlotForWorkStoreWork(t *testing.T) {
	blocked := true
	for _, shape := range workShapes {
		for _, kind := range []string{"blocked started", "plain task"} {
			t.Run(shape+"/"+kind, func(t *testing.T) {
				e, work := splitKilledSeat(t, shape, persistentWorker())
				sibling := createWork(t, work, "open", e.seat.ID, routedClaim())
				assigned := claims(sibling)
				var held beads.Bead
				if kind == "blocked started" {
					held = createWork(t, work, "in_progress", e.seat.ID, nil)
					snap := held
					snap.IsBlocked = &blocked
					assigned = append(assigned, snap)
				} else {
					held = createWork(t, work, "open", e.seat.ID, nil)
				}

				tickAtCity(t, e, assigned)
				e.clk.Time = e.clk.Time.Add(strandedRepairConfirmGrace + time.Minute)
				e.now = e.clk.Time
				tickAtCity(t, e, assigned)

				assertKeptOpen(t, e.reload(t, e.seat.ID))
				assertWork(t, work, held.ID, held.Status, e.seat.ID)
				// Started work releases nothing; otherwise B1 gives back the
				// lane-visible sibling and keeps the plain task.
				if kind == "blocked started" {
					assertWork(t, work, sibling.ID, "open", e.seat.ID)
				} else {
					assertWork(t, work, sibling.ID, "open", "")
				}
			})
		}
	}
}

// The pool-slot close's gate reads the city work store, and fails closed: a
// claim there refuses the close, an unreadable work leg refuses it too, and an
// empty readable one lets it through. Both answers agree: the live probes (one-
// shot callers) and the tick's seat work index.
func TestSplitStoreWork_PoolSlotCloseGateReadsTheWorkStore(t *testing.T) {
	for _, shape := range workShapes {
		for _, path := range seatWorkPaths {
			for _, tc := range []string{"claim", "dark leg", "empty"} {
				t.Run(shape+"/"+path+"/"+tc, func(t *testing.T) {
					cityPath := t.TempDir()
					cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
					sessions := &killRaceStore{Store: beads.NewMemStore()}
					work := sessions
					if shape == "split" {
						work = &killRaceStore{Store: beads.NewMemStore()}
					}
					registerWorkShapeWith(t, cityPath, shape, sessions, work)
					seat := createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)
					switch tc {
					case "claim":
						createWork(t, work, "open", seat.ID, nil)
					case "dark leg":
						work.listErr = map[string]error{"open": errors.New("leg is dark"), "in_progress": errors.New("leg is dark")}
					}
					info := sessionInfosFromBeads([]beads.Bead{seat})[0]
					sw := seatWorkOn(path, cityPath, cfg, sessions, nil, info)

					closed := closeSeat(sessions, sw, info, closeWhy{reason: "drained", gate: closeGated}, seatWorkNow, io.Discard)

					if want := tc == "empty"; closed != want {
						t.Fatalf("close = %v, want %v", closed, want)
					}
				})
			}
		}
	}
}

// sqliteBindingForTest is a split city's class binding as production serves
// it: a SQLite store, raw or behind the controller's primed CachingStore.
func sqliteBindingForTest(t *testing.T, cached bool) beads.Store {
	t.Helper()
	engine, err := beads.OpenSQLiteStore(t.TempDir())
	if err != nil {
		t.Fatalf("opening the binding: %v", err)
	}
	t.Cleanup(func() {
		if closer, ok := engine.(interface{ CloseStore() error }); ok {
			_ = closer.CloseStore()
		}
	})
	if cached {
		return cachedWorkStore(t, engine)
	}
	return engine
}

// assignedParkedRoot creates, in binding, an open workflow molecule root
// assigned to assignee: as the storage migration carries one bd parked
// (infraCarryParkedHold) when parked, else as a plain open root.
func assignedParkedRoot(t *testing.T, binding beads.Store, assignee string, parked bool) beads.Bead {
	t.Helper()
	root := beads.Bead{Title: "workflow root", Type: "molecule", Status: "open", Assignee: assignee, Metadata: beads.StringMap{beadmeta.KindMetadataKey: "workflow"}}
	if parked {
		root.SourceStatus = "blocked"
		root = infraCarryParkedHold(root)
	}
	created, err := binding.Create(root)
	if err != nil {
		t.Fatalf("creating the root: %v", err)
	}
	return created
}

// A bead the storage migration carried parked into the binding (owner decision
// D-a: open, deferred to infraParkedDeferUntil) is parked there as bd parked
// it in the work store, for every reader of the binding's Live "open". It does
// not hold its seat's close gate, and an assigned parked molecule root is no
// wake demand. Before the binding left out a row deferred into the future,
// each read counted the row as live work: a seat holding it never closed, and
// its root woke a session whose hook then dropped it, every tick. A root the
// copy did not park still holds the gate and is demand, so the binding leg is
// read.
func TestSplitStoreWork_ACarriedParkedRowIsNoSeatWorkAndNoWakeDemand(t *testing.T) {
	for _, cached := range []bool{false, true} {
		for _, parked := range []bool{true, false} {
			name := fmt.Sprintf("cached=%v/parked=%v", cached, parked)
			for _, path := range seatWorkPaths {
				t.Run(name+"/close gate/"+path, func(t *testing.T) {
					cityPath := t.TempDir()
					cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
					binding := sqliteBindingForTest(t, cached)
					registerWorkShapeWith(t, cityPath, "split", binding, beads.NewMemStore())
					seat := createCanonicalPoolSession(t, binding, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)
					assignedParkedRoot(t, binding, seat.ID, parked)
					info := sessionInfosFromBeads([]beads.Bead{seat})[0]
					sw := seatWorkOn(path, cityPath, cfg, binding, nil, info)

					closed := closeSeat(binding, sw, info, closeWhy{reason: "drained", gate: closeGated}, seatWorkNow, io.Discard)

					if closed != parked {
						t.Fatalf("close = %v, want %v", closed, parked)
					}
				})
			}
			t.Run(name+"/wake demand", func(t *testing.T) {
				cityPath := t.TempDir()
				cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
				binding := sqliteBindingForTest(t, cached)
				work := beads.NewMemStore()
				registerWorkShapeWith(t, cityPath, "split", binding, work)
				root := assignedParkedRoot(t, binding, "kill-town/worker-1", parked)

				_, _, _, readyAssigned, _, partial := collectAssignedWorkBeadsWithStores(cityPath, cfg, work, nil, nil, nil)

				if partial {
					t.Fatal("the assigned-work scan reported partial")
				}
				demand := false
				for key, ready := range readyAssigned {
					if key.ID == root.ID && ready {
						demand = true
					}
				}
				if demand == parked {
					t.Fatalf("root %s is wake demand = %v, want %v (readyAssigned %v)", root.ID, demand, !parked, readyAssigned)
				}
			})
		}
	}
}

// A claim does not take a bead the storage migration carried parked, so the
// row stays parked for its claimant and for the controller alike: the
// binding's claim refuses a row deferred into the future, as bd refuses to
// claim a parked bead. When the claim took one, the deferral stayed on an
// in_progress row: every hook read dropped it as deferred, so its claimant's
// crash-recovery read could not find it, while the controller counted it as
// that claimant's wake demand, and a release returned it parked again. A root
// the copy did not park is claimed, served on its claimant's hook, counted as
// its demand, and back in the Live "open" once released.
func TestSplitStoreWork_AClaimOfACarriedParkedRowIsRefused(t *testing.T) {
	const claimant = "kill-town/worker-1"
	for _, cached := range []bool{false, true} {
		for _, parked := range []bool{true, false} {
			t.Run(fmt.Sprintf("cached=%v/parked=%v", cached, parked), func(t *testing.T) {
				cityPath := t.TempDir()
				cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
				binding := sqliteBindingForTest(t, cached)
				work := beads.NewMemStore()
				registerWorkShapeWith(t, cityPath, "split", binding, work)
				root := assignedParkedRoot(t, binding, claimant, parked)
				owner, ok := binding.(interface {
					Claim(id, assignee string) (beads.Bead, bool, error)
					ReleaseIfCurrent(id, expectedAssignee string) (bool, error)
				})
				if !ok {
					t.Fatalf("the binding %T neither claims nor releases", binding)
				}

				_, claimed, err := owner.Claim(root.ID, claimant)
				if err != nil {
					t.Fatalf("Claim: %v", err)
				}
				if claimed == parked {
					t.Fatalf("Claim took the root = %v, want %v", claimed, !parked)
				}
				got, err := binding.Get(root.ID)
				if err != nil {
					t.Fatal(err)
				}
				if parked && (got.Status != "open" || got.DeferUntil == nil || !got.DeferUntil.Equal(infraParkedDeferUntil) || got.Metadata[beadmeta.MigratedParkedHoldMetadataKey] == "") {
					t.Fatalf("the refused claim changed the parked root: %+v", got)
				}

				rows := readyRowsForAssignee(t, mustReadyLegs(t, "kill-town", work, nil, binding), claimant)
				encoded, err := json.Marshal(rows)
				if err != nil {
					t.Fatal(err)
				}
				if served := workQueryHasReadyWork(filterUnreadyHookCandidates(string(encoded), time.Now())); served == parked {
					t.Errorf("the claimant's hook serves the root = %v, want %v (rows %+v)", served, !parked, rows)
				}

				_, _, _, readyAssigned, _, partial := collectAssignedWorkBeadsWithStores(cityPath, cfg, work, nil, nil, nil)
				if partial {
					t.Fatal("the assigned-work scan reported partial")
				}
				demand := false
				for key, ready := range readyAssigned {
					if key.ID == root.ID && ready {
						demand = true
					}
				}
				if demand == parked {
					t.Errorf("root %s is wake demand = %v, want %v (readyAssigned %v)", root.ID, demand, !parked, readyAssigned)
				}

				released, err := owner.ReleaseIfCurrent(root.ID, claimant)
				if err != nil {
					t.Fatalf("ReleaseIfCurrent: %v", err)
				}
				if released == parked {
					t.Errorf("ReleaseIfCurrent released the root = %v, want %v", released, !parked)
				}
				live, err := binding.List(beads.ListQuery{Status: "open", Live: true, AllowScan: true, TierMode: beads.TierBoth})
				if err != nil {
					t.Fatalf("Live List(open): %v", err)
				}
				inLive := false
				for _, b := range live {
					if b.ID == root.ID {
						inLive = true
					}
				}
				if inLive == parked {
					t.Errorf("root %s in the Live open after the release = %v, want %v", root.ID, inLive, !parked)
				}
			})
		}
	}
}

// J29 S: a pool seat whose runtime vanished holding in_progress work on the
// city work store takes the stranded branch: marker, no repair inside the
// grace, then the repair releases the work and closes the seat. On a split
// city the branch never ran.
func TestSplitStoreWork_StrandedRepairFiresForWorkStoreWork(t *testing.T) {
	for _, shape := range workShapes {
		t.Run(shape, func(t *testing.T) {
			env, seat, _, rec := strandedRepairReconcileEnv(t)
			cityPath := t.TempDir()
			work := registerWorkShape(t, cityPath, shape, env.store)
			claim := createWork(t, work, "in_progress", seat.ID, nil)
			tick := func() {
				current, err := env.store.Get(seat.ID)
				if err != nil {
					t.Fatal(err)
				}
				reconcileSessionBeadsAtPath(context.Background(), cityPath, []beads.Bead{current}, env.desiredState,
					map[string]bool{"worker": true}, env.cfg, env.sp, env.store, newFakeDrainOps(), nil, nil, nil, env.dt,
					nil, false, nil, "", nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr)
			}

			tick()
			if got := len(rec.strandedEvents()); got != 1 {
				t.Fatalf("stranded events = %d, want 1 (the branch did not run)", got)
			}
			assertWork(t, work, claim.ID, "in_progress", seat.ID)

			env.clk.Time = env.clk.Time.Add(strandedRepairConfirmGrace + time.Minute)
			tick()

			assertWork(t, work, claim.ID, "open", "")
			got, err := env.store.Get(seat.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got.Status != "closed" || got.Metadata["close_reason"] != session.CanonicalCloseReason(strandedRepairCloseReason) {
				t.Fatalf("seat status=%q close_reason=%q, want closed by the stranded repair", got.Status, got.Metadata["close_reason"])
			}
		})
	}
}

// declaredRigsConfig declares names as rigs, so their stores are serving legs
// (servingRigStores drops a rig store city.toml does not declare).
func declaredRigsConfig(names ...string) *config.City {
	cfg := &config.City{}
	for _, name := range names {
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: name, Path: filepath.Join("/nonexistent-rigs", name)})
	}
	return cfg
}

// One leg set for every seat (mc-3ixn3.16 ruling): a rig-bound seat's gate and
// stranded read include the city work store, so its city-store claim holds it
// rather than being released at close; and a suspended rig is never read,
// though its store is dark.
func TestSplitStoreWork_RigBoundSeatHoldsItsCityStoreClaim(t *testing.T) {
	for _, shape := range workShapes {
		for _, path := range seatWorkPaths {
			t.Run(shape+"/"+path, func(t *testing.T) {
				cfg, cityPath, infos := rigScopedWakeFixture(t)
				cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "rigb", Path: filepath.Join(cityPath, "rigb"), SuspendedOnStart: true})
				sessions := beads.NewMemStore()
				work := registerWorkShape(t, cityPath, shape, sessions)
				dark := &killRaceStore{Store: beads.NewMemStore(), listErr: map[string]error{"open": errors.New("suspended"), "in_progress": errors.New("suspended")}}
				rigs := map[string]beads.Store{"riga": beads.NewMemStore(), "rigb": dark}
				claim := createWork(t, work, "in_progress", infos[0].ID, nil)
				sw := seatWorkOn(path, cityPath, cfg, sessions, rigs, infos[0])

				if closeSeat(sessions, sw, infos[0], closeWhy{reason: "drained", gate: closeGated}, seatWorkNow, io.Discard) {
					t.Fatal("the rig-bound seat closed holding a city-store claim")
				}
				stranded, err := collectSessionAssignedWorkInfo(sw, infos[0])
				if err != nil || len(stranded) != 1 || stranded[0].bead.ID != claim.ID {
					t.Fatalf("stranded read = %+v, %v; want the city-store claim", stranded, err)
				}
			})
		}
	}
}

// The leg set itself: on a split city the WorkLegs over the city work store
// name it FIRST, the serving rigs, then the binding as its own leg, which is
// the census's set.
func TestSplitStoreWork_LegSetMatchesTheCensus(t *testing.T) {
	cfg, cityPath, _ := rigScopedWakeFixture(t)
	binding := beads.NewMemStore()
	work := registerWorkShape(t, cityPath, "split", binding)
	rigs := map[string]beads.Store{"riga": beads.NewMemStore()}

	plan, err := workLegsPlan(cityPath, cfg, work, rigs)
	if err != nil {
		t.Fatal(err)
	}
	if got := planStores(t, plan); !sameStores(got, work, rigs["riga"], binding) {
		t.Fatalf("rig-bound seat legs = %v, want [work, rig, binding]", got)
	}
	census, err := censusStoreCandidates(cityPath, cfg, binding, rigs, nil, censusRefBare)
	if err != nil {
		t.Fatal(err)
	}
	var censusStores []beads.Store
	for _, c := range census {
		censusStores = append(censusStores, c.store)
	}
	if !sameStores(censusStores, work, rigs["riga"], binding) {
		t.Fatalf("census legs = %v, disagree with the gates'", censusStores)
	}
}

// Every seat-work gate answers each kind of row as its question says, on
// both reads (the tick's and one seat's). Each case seeds one kind of row for
// the seat on the city work store of a split city; want is the oracle.
func TestSeatWorkIndex_AnswersAsTheLiveProbesDo(t *testing.T) {
	none := "open=false/false close-gate=false/false in-progress=false/false for-config=false/false awake=false/false first-in-progress=false/false first-claimable=false/false stranded=false/false"
	want := map[string]string{
		"nothing":        none,
		"open":           "open=true/false close-gate=true/false in-progress=false/false for-config=true/false awake=true/false first-in-progress=false/false first-claimable=true/false stranded=true/false",
		"in_progress":    "open=true/false close-gate=true/false in-progress=true/false for-config=true/false awake=true/false first-in-progress=true/false first-claimable=false/false stranded=true/false",
		"closed":         none,
		"other seat":     none,
		"mail":           none,
		"own drain step": "open=true/false close-gate=false/false in-progress=true/false for-config=true/false awake=true/false first-in-progress=false/false first-claimable=false/false stranded=true/false",
	}
	cases := map[string]func(t *testing.T, work beads.Store, seat string){
		"nothing":     func(*testing.T, beads.Store, string) {},
		"open":        func(t *testing.T, w beads.Store, seat string) { createWork(t, w, "open", seat, nil) },
		"in_progress": func(t *testing.T, w beads.Store, seat string) { createWork(t, w, "in_progress", seat, nil) },
		"closed": func(t *testing.T, w beads.Store, seat string) {
			closeWork(t, w, createWork(t, w, "in_progress", seat, nil))
		},
		"other seat": func(t *testing.T, w beads.Store, _ string) { createWork(t, w, "in_progress", "someone-else", nil) },
		"mail": func(t *testing.T, w beads.Store, seat string) {
			if _, err := w.Create(beads.Bead{Title: "note", Type: "message", Assignee: seat, Status: "open"}); err != nil {
				t.Fatal(err)
			}
		},
		"own drain step": func(t *testing.T, w beads.Store, seat string) {
			root, err := w.Create(beads.Bead{Title: "root", Type: "task", Ref: "mol-do-work"})
			if err != nil {
				t.Fatal(err)
			}
			createWork(t, w, "in_progress", seat, map[string]string{beadmeta.StepRefMetadataKey: "mol-do-work.drain", beadmeta.RootBeadIDMetadataKey: root.ID})
		},
	}
	for name, seed := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
			answers := map[string]string{}
			for _, path := range seatWorkPaths {
				cityPath := t.TempDir()
				sessions := beads.NewMemStore()
				work := registerWorkShape(t, cityPath, "split", sessions)
				seatBead := createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)
				info := sessionInfosFromBeads([]beads.Bead{seatBead})[0]
				seed(t, work, seatBead.ID)
				answers[path] = seatWorkAnswers(t, seatWorkOn(path, cityPath, cfg, sessions, nil, info), info)
			}
			for _, path := range seatWorkPaths {
				if answers[path] != want[name] {
					t.Errorf("%s read answered\n  %s\nwant\n  %s", path, answers[path], want[name])
				}
			}
		})
	}
}

// seatWorkAnswers renders every seat-work gate's answer for info from sw, with
// bead ids reduced to found/not found (the two paths run on separate stores).
func seatWorkAnswers(t *testing.T, sw *SeatWork, info session.Info) string {
	t.Helper()
	var out []string
	add := func(name string, v bool, err error) {
		out = append(out, fmt.Sprintf("%s=%v/%v", name, v, err != nil))
	}
	has, err := sessionHasOpenAssignedWorkForReachableStore(sw, info)
	add("open", has, err)
	has, err = sessionHasOpenAssignedWorkForReachableStoreForCloseGate(sw, info)
	add("close-gate", has, err)
	has, err = sessionHasInProgressAssignedWorkForConfig(sw, info)
	add("in-progress", has, err)
	has, err = sessionHasOpenAssignedWorkForConfigInfo(sw, info)
	add("for-config", has, err)
	has, err = sessionHasAwakeAssignedWorkForReachableStore(sw, info)
	add("awake", has, err)
	_, has, err = firstInProgressAssignedWorkBeadForReachableStore(sw, info)
	add("first-in-progress", has, err)
	_, has, err = firstOpenClaimableAssignedWorkBeadForReachableStore(sw, info, seatWorkNow)
	add("first-claimable", has, err)
	stranded, err := collectSessionAssignedWorkInfo(sw, info)
	add("stranded", len(stranded) > 0, err)
	return strings.Join(out, " ")
}

func closeWork(t *testing.T, store beads.Store, b beads.Bead) {
	t.Helper()
	if err := store.Close(b.ID); err != nil {
		t.Fatal(err)
	}
}

// workCallCounter counts the calls a store answers: the cost model for a work
// store that is bd over a remote database (about 4s a call).
type workCallCounter struct {
	beads.Store
	mu    sync.Mutex
	reads int
}

func (s *workCallCounter) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.count()
	return s.Store.List(q)
}

func (s *workCallCounter) Get(id string) (beads.Bead, error) {
	s.count()
	return s.Store.Get(id)
}

// UpdateIfAssignment models bd's guarded update (`bd update --if-status
// --if-assignee`): the fence and the write are one call.
func (s *workCallCounter) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts beads.UpdateOpts) (bool, error) {
	s.count()
	current, err := s.Store.Get(id)
	if err != nil {
		return false, err
	}
	if current.Status != expectedStatus || strings.TrimSpace(current.Assignee) != expectedAssignee {
		return false, nil
	}
	return true, s.Update(id, opts)
}

func (s *workCallCounter) count() {
	s.mu.Lock()
	s.reads++
	s.mu.Unlock()
}

func (s *workCallCounter) n() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads
}

// mcWorkStoreCall is maintainer-city's measured cost of one bd call against its
// remote work store (3-5s).
const mcWorkStoreCall = 4 * time.Second

// Cost: inside a tick, a gate on a seat that holds nothing makes no work-store
// read beyond the index's (one list per status, once per tick), and B1 at
// mc-like latency finishes inside its budget, where the live probes do not.
func TestSeatWorkIndex_GatesAndB1CostAtMcLatency(t *testing.T) {
	// b1Env is a killed seat on a split city holding three lane-visible claims
	// on a counted work store, beside five idle seats.
	b1Env := func(t *testing.T) (*killedSeatEnv, *workCallCounter, []session.Info) {
		e := newKilledSeatEnv(t, persistentWorker())
		work := &workCallCounter{Store: beads.NewMemStore()}
		registerWorkShapeWith(t, e.city, "split", e.store, work)
		for i := 0; i < 3; i++ {
			createWork(t, work.Store, "open", e.seat.ID, routedClaim())
		}
		var idle []session.Info
		for slot := 2; slot <= 6; slot++ {
			idle = append(idle, sessionInfosFromBeads([]beads.Bead{createCanonicalPoolSession(t, e.store, &e.cfg.Agents[0], e.now.Add(-time.Hour), slot)})[0])
		}
		return e, work, idle
	}
	b1 := func(e *killedSeatEnv, work *workCallCounter, sw *SeatWork) time.Duration {
		before := work.n()
		releaseUnexecutedClaimsOnKill(sw, e.store, e.now, sessionInfosFromBeads([]beads.Bead{e.seat})[0], io.Discard)
		return time.Duration(work.n()-before) * mcWorkStoreCall
	}
	assertReleased := func(t *testing.T, e *killedSeatEnv, work *workCallCounter) {
		t.Helper()
		held, err := work.Store.List(beads.ListQuery{Assignee: e.seat.ID, Status: "open"})
		if err != nil || len(held) != 0 {
			t.Fatalf("B1 left %d lane-visible claims assigned (%v)", len(held), err)
		}
	}

	e, work, idle := b1Env(t)
	sw := testSeatWork(e.city, e.cfg, e.store, nil)
	for _, info := range idle {
		if has, err := sessionHasOpenAssignedWorkForReachableStoreForCloseGate(sw, info); has || err != nil {
			t.Fatalf("idle seat gate = %v, %v", has, err)
		}
	}
	if got := work.n(); got != len(seatWorkStatuses) {
		t.Fatalf("the index and %d idle gates read the work store %d times, want %d (one list per status)", len(idle), got, len(seatWorkStatuses))
	}
	if got := b1(e, work, sw); got > drainAckReleaseBudget {
		t.Fatalf("B1 from the index costs %v at mc latency, over its %v budget", got, drainAckReleaseBudget)
	}
	assertReleased(t, e, work)
}

// A hit is re-read live before it decides anything: a claim the index saw that
// is gone by the time a gate asks does not hold the seat.
func TestSeatWorkIndex_RechecksAHitLive(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
	sessions := beads.NewMemStore()
	work := registerWorkShape(t, cityPath, "split", sessions)
	seat := sessionInfosFromBeads([]beads.Bead{createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)})[0]
	claim := createWork(t, work, "in_progress", seat.ID, nil)
	sw := testSeatWork(cityPath, cfg, sessions, nil)

	if has, err := sessionHasOpenAssignedWorkForReachableStore(sw, seat); !has || err != nil {
		t.Fatalf("gate with the claim = %v, %v; want held", has, err)
	}
	closeWork(t, work, claim)
	if has, err := sessionHasOpenAssignedWorkForReachableStore(sw, seat); has || err != nil {
		t.Fatalf("gate after the claim closed = %v, %v; want the index's stale row re-read and dropped", has, err)
	}
}

// The controller tick's session phases share one SeatWork, minted at the
// first session phase over the controller's city work store, never its
// sessions binding (mc-3ixn3.16); a phase before it (the config reload) runs
// without one.
func TestRunTickPhases_SharesOneSeatWorkAcrossSessionPhases(t *testing.T) {
	cityPath := t.TempDir()
	work, binding := beads.NewMemStore(), beads.NewMemStore()
	cr := &CityRuntime{cityPath: cityPath, cfg: &config.City{}, standaloneCityStore: work, storageRoutes: splitRoutes(binding), stderr: io.Discard}
	if cr.sessionsBeadStore().Store != binding {
		t.Fatal("fixture: the sessions store is not the binding")
	}
	var seen []*SeatWork
	probe := func(_ *CityRuntime, p *tickPass) bool {
		seen = append(seen, p.seatWork)
		return false
	}
	cr.runTickPhases(&tickPass{}, []tickPhase{
		{name: "config_reload", run: probe},
		{name: "first", session: true, run: probe},
		{name: "plain", run: probe},
		{name: "second", session: true, run: probe},
	})

	if seen[0] != nil || seen[1] == nil || seen[2] != seen[1] || seen[3] != seen[1] {
		t.Fatalf("SeatWork seen by phase = %v; want none before the first session phase, then one shared read", seen)
	}
	if legs := seen[1].Legs(); !legs.isWork(work) || legs.isWork(binding) {
		t.Fatal("the tick's SeatWork does not read the controller's city work store as its work leg")
	}
}

// A dark work leg fails every gate closed on both reads: no gate may answer
// "no work" over a leg it could not read.
func TestSeatWorkIndex_DarkLegFailsEveryGateClosed(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
	answers := map[string]string{}
	for _, path := range seatWorkPaths {
		cityPath := t.TempDir()
		sessions := beads.NewMemStore()
		dark := &killRaceStore{Store: beads.NewMemStore(), listErr: map[string]error{"open": errors.New("leg is dark"), "in_progress": errors.New("leg is dark")}}
		registerWorkShapeWith(t, cityPath, "split", sessions, dark)
		seat := createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)
		info := sessionInfosFromBeads([]beads.Bead{seat})[0]
		answers[path] = seatWorkAnswers(t, seatWorkOn(path, cityPath, cfg, sessions, nil, info), info)
	}
	for _, path := range seatWorkPaths {
		if strings.Contains(answers[path], "/false") {
			t.Fatalf("on the %s read a gate answered without an error over a dark leg: %s", path, answers[path])
		}
	}
}

// A leg whose read panics is an unreadable leg, not a crashed controller: the
// gate fails closed with the recovered panic.
func TestSeatWorkIndex_RecoversALegPanic(t *testing.T) {
	cityPath := t.TempDir()
	cfg := &config.City{Workspace: config.Workspace{Name: "kill-town"}, Agents: []config.Agent{persistentWorker()}}
	sessions := beads.NewMemStore()
	registerWorkShapeWith(t, cityPath, "split", sessions, panickingLegStore{Store: beads.NewMemStore(), panicOnList: true})
	seat := createCanonicalPoolSession(t, sessions, &cfg.Agents[0], seatWorkNow.Add(-time.Hour), 1)
	if has, err := sessionHasOpenAssignedWorkForReachableStore(testSeatWork(cityPath, cfg, sessions, nil), sessionInfosFromBeads([]beads.Bead{seat})[0]); has || err == nil || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("gate over a panicking leg = %v, %v; want the recovered panic as the error", has, err)
	}
}
