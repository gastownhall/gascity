package beads_test

import (
	"slices"
	"testing"

	beadslib "github.com/steveyegge/beads"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// rowEdges is the edge set a row states: its Dependencies, or its Needs
// shorthand when it carries no dependency objects.
func rowEdges(b beads.Bead) []string {
	if len(b.Dependencies) > 0 {
		return depTargetsOf(b.Dependencies)
	}
	out := []string{}
	for _, need := range b.Needs {
		out = append(out, "blocks:"+need)
	}
	slices.Sort(out)
	return out
}

// seedEdgeGraph writes beads with an edge of every type gc reads, and one onto
// a target no store here holds, and returns their ids.
func seedEdgeGraph(t *testing.T, store beads.Store) []string {
	t.Helper()
	create := func(title string) string {
		t.Helper()
		b, err := store.Create(beads.Bead{Title: title, Type: "task"})
		if err != nil {
			t.Fatalf("Create %s: %v", title, err)
		}
		return b.ID
	}
	parent := create("parent")
	blocker := create("blocker")
	dependent := create("dependent")
	waiter := create("waiter")
	clean := create("clean")
	for _, e := range []struct{ from, to, typ string }{
		{dependent, blocker, "blocks"},
		{dependent, parent, "parent-child"},
		{waiter, blocker, "waits-for"},
		{waiter, dependent, "conditional-blocks"},
		{clean, parent, "related"},
	} {
		if err := store.DepAdd(e.from, e.to, e.typ); err != nil {
			t.Fatalf("DepAdd %s -%s-> %s: %v", e.from, e.typ, e.to, err)
		}
	}
	return []string{parent, blocker, dependent, waiter, clean}
}

// assertRowsStateTheirDependencyRead fails unless every one of rows, which
// store's read returned, states exactly the edges DepList(id, "down") returns
// for it: what a store that vouches for its rows promises a cache.
func assertRowsStateTheirDependencyRead(t *testing.T, store beads.Store, read string, rows []beads.Bead) {
	t.Helper()
	if len(rows) == 0 {
		t.Fatalf("%s returned no rows", read)
	}
	for _, row := range rows {
		live, err := store.DepList(row.ID, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", row.ID, err)
		}
		if got, want := rowEdges(row), depTargetsOf(live); !slices.Equal(got, want) {
			t.Errorf("%s row %s states edges %v, its dependency read holds %v", read, row.ID, got, want)
		}
	}
}

// A store that declares its rows complete is believed by every CachingStore
// over it: the cache installs each row's edges, or their absence, as the bead's
// whole topology. Each such store's rows must state exactly the edges its own
// dependency read returns, every type included.
func TestStoresThatVouchForTheirRowsStateTheEdgesTheirDependencyReadHolds(t *testing.T) {
	stores := map[string]func(t *testing.T) beads.Store{
		"native over the library's embedded engine": func(t *testing.T) beads.Store {
			return splittest.NewNativeWorkStore(t, "gc")
		},
		"native over the in-memory fixture": func(*testing.T) beads.Store {
			return beads.NewNativeDoltStoreForConformance()
		},
		"sqlite": func(t *testing.T) beads.Store {
			store, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gc"))
			if err != nil {
				t.Fatalf("OpenSQLiteStore: %v", err)
			}
			if closer, ok := store.(interface{ CloseStore() error }); ok {
				t.Cleanup(func() { _ = closer.CloseStore() })
			}
			return store
		},
	}
	for name, open := range stores {
		t.Run(name, func(t *testing.T) {
			store := open(t)
			if !beads.RowsVouchForEdgesForTest(store) {
				t.Fatalf("%T does not vouch for its rows", store)
			}
			seedEdgeGraph(t, store)
			listed, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			assertRowsStateTheirDependencyRead(t, store, "List", listed)
		})
	}
}

// A served store's rows may carry none of the edges its dependency read holds,
// so it must not vouch for them.
func TestServedStoreDoesNotVouchForRowsThatOmitTheirEdges(t *testing.T) {
	cell := splittest.NewServedCell()
	cell.Add("bc-1", "dependent", beadslib.StatusOpen, "")
	cell.Add("bc-2", "blocker", beadslib.StatusOpen, "")
	cell.Add("bc-3", "spawner", beadslib.StatusOpen, "")
	cell.Dep("bc-1", "bc-2", beadslib.DepBlocks)
	cell.Dep("bc-1", "bc-3", beadslib.DependencyType("waits-for"))
	store := splittest.OpenServedStore(t, cell)
	if beads.RowsVouchForEdgesForTest(store) {
		t.Fatal("a served store vouches for its rows")
	}
	listed, err := store.List(beads.ListQuery{AllowScan: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	live, err := store.DepList("bc-1", "down")
	if err != nil {
		t.Fatalf("DepList: %v", err)
	}
	for _, row := range listed {
		if row.ID == "bc-1" && slices.Equal(rowEdges(row), depTargetsOf(live)) {
			t.Fatalf("precondition: the served row states %v, as its dependency read does; the fixture no longer models rows that omit their edges", rowEdges(row))
		}
	}
}
