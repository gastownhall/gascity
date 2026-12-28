package beads_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// showOnlyBdRunner is a bd CLI that answers `bd show --json <ids...>` from its
// rows and refuses every other command, recording each one it is asked to run,
// so a test sees exactly what a read cost the ledger.
type showOnlyBdRunner struct {
	mu    sync.Mutex
	rows  map[string]string
	calls []string
}

func (r *showOnlyBdRunner) run(_, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	call := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, call)
	if name != "bd" || len(args) < 2 || args[0] != "show" || args[1] != "--json" {
		return nil, fmt.Errorf("unexpected command: %s", call)
	}
	var found []string
	for _, id := range args[2:] {
		if row, ok := r.rows[id]; ok {
			found = append(found, row)
		}
	}
	return []byte("[" + strings.Join(found, ",") + "]"), nil
}

func (r *showOnlyBdRunner) took() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := r.calls
	r.calls = nil
	return out
}

// TestGetManyReadsACachedBdLegWithOneShow is the controller leg's cost (#8360
// review, iteration 2 blocker). A CachingStore over bd has no exact batch read
// of its own, and GetMany used to answer it with its live handle's List by id,
// which bd can only run as a whole-ledger `bd list --all --limit 0` and a whole
// ephemeral `bd query`. Bare or cached, the ledger must be asked one `bd show`
// for the ids and nothing else.
func TestGetManyReadsACachedBdLegWithOneShow(t *testing.T) {
	runner := &showOnlyBdRunner{rows: map[string]string{
		"gc-1": `{"id":"gc-1","title":"one","status":"open","issue_type":"task"}`,
		"gc-2": `{"id":"gc-2","title":"two","status":"closed","issue_type":"task"}`,
	}}
	bd := beads.NewBdStore("/city", runner.run)
	for _, leg := range []struct {
		name  string
		store beads.Store
	}{
		{"bare", bd},
		{"cached", beads.NewCachingStoreForTest(bd, nil)},
	} {
		runner.took()
		found, err := beads.GetMany(leg.store, []string{"gc-1", "gc-2", "gc-3", "gc-1"})
		if err != nil {
			t.Fatalf("%s: GetMany: %v", leg.name, err)
		}
		if len(found) != 2 || found["gc-1"].Status != "open" || found["gc-2"].Status != "closed" {
			t.Errorf("%s: GetMany = %+v, want gc-1 open and gc-2 closed, gc-3 absent", leg.name, found)
		}
		if got, want := runner.took(), []string{"bd show --json -- gc-1 gc-2 gc-3"}; !slices.Equal(got, want) {
			t.Errorf("%s: GetMany ran %q, want only %q: a by-id read is keyed", leg.name, got, want)
		}
	}
}

// getOnlyStore is a store with no exact batch read. It records the ids it is
// asked to Get and counts its Lists, and its Get of an id in fail returns that
// error and of an id in alias answers the bead aliased to it.
type getOnlyStore struct {
	beads.Store
	fail  map[string]error
	alias map[string]string

	mu    sync.Mutex
	gets  []string
	lists int
}

func (s *getOnlyStore) Get(id string) (beads.Bead, error) {
	s.mu.Lock()
	s.gets = append(s.gets, id)
	s.mu.Unlock()
	if err := s.fail[id]; err != nil {
		return beads.Bead{}, err
	}
	if target, ok := s.alias[id]; ok {
		return s.Store.Get(target)
	}
	return s.Store.Get(id)
}

func (s *getOnlyStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	s.mu.Lock()
	s.lists++
	s.mu.Unlock()
	return s.Store.List(q)
}

// TestGetManyReadsAStoreWithNoBatchByID: a store with no exact batch read is
// read with one keyed Get per id, never with a List. A miss reads as absent,
// as do a substring collision, a Get that answers a different bead, and a
// store stating it holds no row under a relocated class's reserved prefix; any
// other failure fails the read, because a blocker that could not be read is
// not one that is absent.
func TestGetManyReadsAStoreWithNoBatchByID(t *testing.T) {
	mem := beads.NewMemStore()
	open, err := mem.Create(beads.Bead{Title: "open", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := mem.Create(beads.Bead{Title: "closed", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := mem.Close(closed.ID); err != nil {
		t.Fatal(err)
	}
	store := &getOnlyStore{
		Store: mem,
		fail: map[string]error{
			"gcg-1":      fmt.Errorf("get gcg-1: %w", beads.ErrBdSQLClassRelocated),
			"gc-collide": fmt.Errorf("get gc-collide: %w", beads.ErrIDCollision),
		},
		alias: map[string]string{"gc-short": open.ID},
	}
	ids := []string{open.ID, closed.ID, "gc-missing", "gcg-1", "gc-collide", "gc-short", open.ID}
	found, err := beads.GetMany(store, ids)
	if err != nil {
		t.Fatalf("GetMany: %v", err)
	}
	if len(found) != 2 || found[open.ID].Status != "open" || found[closed.ID].Status != "closed" {
		t.Errorf("GetMany = %+v, want exactly %s (open) and %s (closed)", found, open.ID, closed.ID)
	}
	if store.lists != 0 {
		t.Errorf("GetMany listed a store with no batch read %d time(s), want 0: a by-id read is keyed", store.lists)
	}
	got := slices.Clone(store.gets)
	slices.Sort(got)
	want := []string{open.ID, closed.ID, "gc-missing", "gcg-1", "gc-collide", "gc-short"}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("GetMany read %v by id, want each distinct id once: %v", got, want)
	}

	broken := errors.New("dial tcp 127.0.0.1:1: connection refused")
	store.fail["gc-broken"] = broken
	if _, err := beads.GetMany(store, []string{open.ID, "gc-broken"}); !errors.Is(err, broken) {
		t.Fatalf("GetMany over a failing Get = %v, want the read's own error", err)
	}
}

// TestGetManyOverACachedNativeLegIsKeyed: a CachingStore over the native store
// (a controller leg) is read by id without a listing that walks the ledger;
// the native backend counts every listing request it sends, and the read adds
// no unkeyed one.
func TestGetManyOverACachedNativeLegIsKeyed(t *testing.T) {
	native := splittest.NewNativeWorkStore(t, "gc")
	open, err := native.Create(beads.Bead{Title: "open", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	closed, err := native.Create(beads.Bead{Title: "closed", Type: "task"})
	if err != nil {
		t.Fatal(err)
	}
	if err := native.Close(closed.ID); err != nil {
		t.Fatal(err)
	}
	cached := beads.NewCachingStoreForTest(native, nil)
	before, ok := beads.ListRequestStatsOf(native)
	if !ok {
		t.Fatal("fixture: the native store keeps no listing counts")
	}
	found, err := beads.GetMany(cached, []string{open.ID, closed.ID, "gc-absent"})
	if err != nil {
		t.Fatalf("GetMany: %v", err)
	}
	after, _ := beads.ListRequestStatsOf(native)
	if unkeyed := after.Unkeyed - before.Unkeyed; unkeyed != 0 {
		t.Errorf("GetMany sent %d unkeyed listing request(s), want 0: a by-id read never walks the ledger", unkeyed)
	}
	if len(found) != 2 || found[open.ID].Status != "open" || found[closed.ID].Status != "closed" {
		t.Errorf("GetMany = %+v, want %s open and %s closed, gc-absent absent", found, open.ID, closed.ID)
	}
}

// TestBlockingTargetIsExternalLiteral pins the rule to bd's own
// (issueops.IsExternalDepTarget: a target whose bd prefix differs from its
// dependent's is external), restricted to targets holding a ':'. Every typed
// literal has its type's prefix, so it is external to its dependent; a
// same-prefix target is an issues-table edge bd files under a foreign key, a
// bead id, whatever it holds; a cross-prefix target with no ':' is a bead
// another store may hold. Whitespace decides nothing.
func TestBlockingTargetIsExternalLiteral(t *testing.T) {
	for _, tc := range []struct {
		dependent, target string
		want              bool
	}{
		{"gc-1", "discovered-from:gc-2", true},
		{"gc-1", "related:gc-2", true},
		{"bd-dependent", "discovered-from:bd-origin", true},
		{"gc-1", "external:gc-2", true}, // bd's other external shape, as bd judges it raw
		{"gc-1", "external:rig:capability", true},
		{"gc-1", "ops-a:b", true}, // a cross-prefix ':' id: bd files it external and never blocks on it
		{"gc-1", "noprefix:x", true},
		{"gc-1", "gc-a:b", false}, // same prefix: bd's issues table, under a foreign key
		{"gc-1", "gc-relic:1", false},
		{"bd-dependent", "bd-a:b", false},
		{"gc-ops-1", "gc-a:b", false}, // bd's prefix stops at the first '-'
		{"discovered-x", "discovered-from:gc-2", false},
		{"gc-1", "ops-2", false}, // cross-prefix, no ':': read on a split city
		{"gc-1", "gc-2", false},
		{"gc-1", "gc 2", false},
		{"gc-1", "", false},
	} {
		if got := beads.BlockingTargetIsExternalLiteral(tc.dependent, tc.target); got != tc.want {
			t.Errorf("BlockingTargetIsExternalLiteral(%q, %q) = %v, want %v", tc.dependent, tc.target, got, tc.want)
		}
	}
}

// TestGetManyReadsAnIDHoldingAColon: GetMany reads every id it is given, ':'
// or not, in one batch. A bead id bd accepts but never mints ("gc-a:b", a
// drain control or a manifest row created with an explicit id) is a bead like
// any other, and a caller that acts on its absence (a gate retired for a drain
// control the read skipped) would act on a read never made. The one target a
// reader leaves out is the one beads.BlockingTargetIsExternalLiteral names,
// and that is the caller's to leave out.
func TestGetManyReadsAnIDHoldingAColon(t *testing.T) {
	runner := &showOnlyBdRunner{rows: map[string]string{
		"gc-1":     `{"id":"gc-1","title":"one","status":"open","issue_type":"task"}`,
		"gc-ctl:1": `{"id":"gc-ctl:1","title":"drain control","status":"open","issue_type":"task"}`,
	}}
	bd := beads.NewBdStore("/city", runner.run)
	for _, leg := range []struct {
		name  string
		store beads.Store
	}{
		{"bare", bd},
		{"cached", beads.NewCachingStoreForTest(bd, nil)},
	} {
		runner.took()
		found, err := beads.GetMany(leg.store, []string{"gc-1", "gc-ctl:1", "gc-a:b"})
		if err != nil {
			t.Fatalf("%s: GetMany: %v", leg.name, err)
		}
		if len(found) != 2 || found["gc-1"].Status != "open" || found["gc-ctl:1"].Status != "open" {
			t.Errorf("%s: GetMany = %+v, want gc-1 and gc-ctl:1, both open, and gc-a:b absent", leg.name, found)
		}
		if got, want := runner.took(), []string{"bd show --json -- gc-1 gc-ctl:1 gc-a:b"}; !slices.Equal(got, want) {
			t.Errorf("%s: GetMany ran %q, want %q: every id is read", leg.name, got, want)
		}
	}
}
