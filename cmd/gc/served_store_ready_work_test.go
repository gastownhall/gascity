package main

import (
	"context"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
	beadslib "github.com/steveyegge/beads"
)

// servedCityStore wraps native the way the controller holds a city store of
// the given shape: bare, under its CachingStore, or under the bead-policy front
// door over that cache.
func servedCityStore(t *testing.T, native beads.Store, shape string, cfg *config.City) beads.Store {
	t.Helper()
	if shape == "raw-native" {
		return native
	}
	cache := beads.NewCachingStoreForTest(native, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("Prime: %v", err)
	}
	if shape == "policy-wrapped-caching-store" {
		return wrapStoreWithBeadPolicies(cache, cfg)
	}
	return cache
}

func readyWorkIDs(rows []readywork.ReadyBead) []string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	return ids
}

// The seat's `gc ready`, as the controller answers it (controllerState.ReadyWork),
// on a split city whose work store is a served backend and whose graph binding
// is local: a work bead blocked by an open binding step is not served, whatever
// layers the controller holds the store under.
func TestControllerReadyWorkHoldsAServedWorkBeadBehindAnOpenBindingStep(t *testing.T) {
	for _, shape := range []string{"raw-native", "caching-store", "policy-wrapped-caching-store"} {
		t.Run(shape, func(t *testing.T) {
			binding := splittest.NewBindingStore(t)
			step, err := binding.Create(beads.Bead{Title: "workflow step", Type: "task"})
			if err != nil {
				t.Fatal(err)
			}
			cell := splittest.NewServedCell()
			cell.Add("bc-1", "work bead waiting on the step", beadslib.StatusOpen, "")
			cell.Add("bc-2", "clean work bead", beadslib.StatusOpen, "")
			cell.Dep("bc-1", step.ID, beadslib.DepBlocks)
			cfg := &config.City{Workspace: config.Workspace{Name: "served-city"}}
			cs := &controllerState{
				cfg:           cfg,
				cityBeadStore: servedCityStore(t, splittest.OpenServedStore(t, cell), shape, cfg),
				beadStores:    map[string]beads.Store{},
				storageRoutes: splitRoutes(binding),
				cityName:      "served-city",
				cityPath:      t.TempDir(),
			}
			rows, err := cs.ReadyWork(context.Background(), readywork.Query{})
			if err != nil {
				t.Fatalf("ReadyWork: %v", err)
			}
			ids := readyWorkIDs(rows)
			if slices.Contains(ids, "bc-1") {
				t.Errorf("ReadyWork = %v serves bc-1 while its blocker %s is open in the binding", ids, step.ID)
			}
			if !slices.Contains(ids, "bc-2") {
				t.Errorf("ReadyWork = %v dropped the clean bead bc-2", ids)
			}
		})
	}
}

// On a single-store served city (no binding, no cross-store gate) both the
// seat's read and the cache-preferred ready read (the API's /beads/ready) keep
// the store's own verdicts: bc-1, whose blocker closed with
// gc.work_outcome=blocked, and bc-3, whose blocker is open, are withheld.
func TestControllerReadyWorkSingleStoreServedCityKeepsSameStoreVerdicts(t *testing.T) {
	cell := splittest.NewServedCell()
	cell.Add("bc-1", "dependent of a blocked-outcome close", beadslib.StatusOpen, "")
	cell.Add("bc-2", "step closed blocked", beadslib.StatusClosed, `{"gc.work_outcome":"blocked"}`)
	cell.Add("bc-3", "dependent of an open blocker", beadslib.StatusOpen, "")
	cell.Add("bc-4", "open blocker", beadslib.StatusOpen, "")
	cell.Add("bc-5", "clean", beadslib.StatusOpen, "")
	cell.Dep("bc-1", "bc-2", beadslib.DepBlocks)
	cell.Dep("bc-3", "bc-4", beadslib.DepBlocks)
	cfg := &config.City{Workspace: config.Workspace{Name: "served-city"}}
	cs := &controllerState{
		cfg:           cfg,
		cityBeadStore: servedCityStore(t, splittest.OpenServedStore(t, cell), "policy-wrapped-caching-store", cfg),
		beadStores:    map[string]beads.Store{},
		cityName:      "served-city",
		cityPath:      t.TempDir(),
	}
	rows, err := cs.ReadyWork(context.Background(), readywork.Query{})
	if err != nil {
		t.Fatalf("ReadyWork: %v", err)
	}
	if ids := readyWorkIDs(rows); slices.Contains(ids, "bc-1") || slices.Contains(ids, "bc-3") || !slices.Contains(ids, "bc-5") {
		t.Errorf("ReadyWork = %v, want bc-1 (vetoed) and bc-3 (blocked) withheld, bc-5 served", ids)
	}
	preferred, err := beads.ReadyPreferCache(cs.cityBeadStore, beads.ReadyQuery{TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("ReadyPreferCache: %v", err)
	}
	if ids := beadIDsOf(preferred); slices.Contains(ids, "bc-1") || slices.Contains(ids, "bc-3") || !slices.Contains(ids, "bc-5") {
		t.Errorf("ReadyPreferCache (the API's ready read) = %v, want bc-1 and bc-3 withheld, bc-5 served", ids)
	}
}
