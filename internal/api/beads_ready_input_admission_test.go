package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/readywork"
)

// readyInputWorkflow pours a native workflow whose input convoy, in work,
// tracks a member carrying a dispatch hold, with its root and one ready step
// in graph, plus a plain ready row in graph. It returns the step and the
// plain row.
func readyInputWorkflow(t *testing.T, work, graph beads.Store) (step, plain beads.Bead) {
	t.Helper()
	member, err := work.Create(beads.Bead{Title: "input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
	if err != nil {
		t.Fatal(err)
	}
	conv, err := work.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	if err := work.DepAdd(conv.ID, member.ID, "tracks"); err != nil {
		t.Fatal(err)
	}
	root, err := graph.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
		beadmeta.InputConvoyIDMetadataKey: conv.ID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	inProgress := "in_progress"
	if err := graph.Update(root.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatal(err)
	}
	if step, err = graph.Create(beads.Bead{Title: "graph step", Type: "task", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID}}); err != nil {
		t.Fatal(err)
	}
	if plain, err = graph.Create(beads.Bead{Title: "plain", Type: "task"}); err != nil {
		t.Fatal(err)
	}
	return step, plain
}

// TestBeadsReadyWithholdsAStepWhoseInputIsHeld (AC-3, #8832): GET
// /beads/ready judges each served row's workflow input, so a native step
// whose root's input convoy tracks a held member is absent on an unsplit and
// a split city, and a plain ready row is still served.
func TestBeadsReadyWithholdsAStepWhoseInputIsHeld(t *testing.T) {
	ready := func(t *testing.T, fs *fakeState) []string {
		t.Helper()
		rec := httptest.NewRecorder()
		newTestCityHandler(t, fs).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, cityURL(fs, "/beads/ready"), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /beads/ready = %d: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Items []beads.Bead `json:"items"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, b := range body.Items {
			ids = append(ids, b.ID)
		}
		return ids
	}
	check := func(t *testing.T, got []string, step, plain beads.Bead) {
		t.Helper()
		if slices.Contains(got, step.ID) {
			t.Errorf("/beads/ready = %v served %s, whose workflow input is held", got, step.ID)
		}
		if !slices.Contains(got, plain.ID) {
			t.Errorf("/beads/ready = %v withholds the plain ready row %s", got, plain.ID)
		}
	}
	t.Run("unsplit", func(t *testing.T) {
		store := beads.NewMemStore()
		step, plain := readyInputWorkflow(t, store, store)
		fs := newFakeState(t)
		fs.cityBeadStore = store
		fs.stores = map[string]beads.Store{}
		check(t, ready(t, fs), step, plain)
	})
	t.Run("split", func(t *testing.T) {
		work := beads.NewMemStore()
		binding, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = binding.(interface{ CloseStore() error }).CloseStore() })
		step, plain := readyInputWorkflow(t, work, binding)
		fs := newFakeState(t)
		fs.cityBeadStore = work
		fs.stores = map[string]beads.Store{}
		fs.graphBeadStore = binding
		check(t, ready(t, fs), step, plain)
	})
}

// TestReadyInputAdmissionReadsThePlannedWorkFederation (#9666 review): GET
// /beads/ready's input admission looks every link of a workflow's input chain
// up in every ready leg, so on a split city it asks each store for rows of a
// class that store does not hold. Read through the class handles the ready
// read takes, each such read is a misroute to the split-strict gate
// (//internal/api:api_split_strict_test). The admission therefore reads each
// leg through the planned work federation's leg over the same store, a
// federated leg: the city's through the city scope's plan also when a rig named
// like the city takes the city's place in storeref.WorkList.
func TestReadyInputAdmissionReadsThePlannedWorkFederation(t *testing.T) {
	// readsPlanned fails t unless every leg of got is legs' leg read through a
	// planned federated leg over its own store, and legs is unchanged.
	readsPlanned := func(t *testing.T, legs, got []readywork.Leg) {
		t.Helper()
		if len(got) != len(legs) {
			t.Fatalf("inputAdmissionLegs = %d legs, want the ready read's %d", len(got), len(legs))
		}
		for i, leg := range got {
			reader, ok := leg.Reader.(beads.FederatedReader)
			if !ok || reader.Role() != beads.FederatedLegRole || !beads.SameStore(reader, legs[i].Store) {
				t.Errorf("leg %s is read through %#v; want the planned federated leg over its own store", leg.Label, leg.Reader)
			}
			if leg.Label != legs[i].Label || !beads.SameStore(leg.Store, legs[i].Store) || leg.ClassBinding != legs[i].ClassBinding {
				t.Errorf("leg %d = %+v; want the ready read's %+v with a reader", i, leg, legs[i])
			}
			if legs[i].Reader != nil {
				t.Errorf("the ready read's leg %s was changed", legs[i].Label)
			}
		}
	}
	t.Run("every leg", func(t *testing.T) {
		binding, err := beads.OpenSQLiteStore(t.TempDir(), beads.WithSQLiteStoreIDPrefix("gcg"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = binding.(interface{ CloseStore() error }).CloseStore() })
		fs := newFakeState(t)
		fs.cityBeadStore = beads.NewMemStore()
		fs.graphBeadStore = binding
		st := fs.Stores()
		rig, ok := st.Rig("myrig")
		if !ok {
			t.Fatal("fixture: the epoch opened no store for rig myrig")
		}
		graph, relocated := relocatedGraphIn(st)
		if !relocated {
			t.Fatal("fixture: the graph class is not relocated")
		}
		legs := []readywork.Leg{
			{Label: "city", Store: st.Work()},
			{Label: "rig myrig", Store: rig},
			{Label: "graph", Store: graph, ClassBinding: true, ReservedPrefixes: graphBindingPrefixes(st)},
		}
		readsPlanned(t, legs, inputAdmissionLegs(st, fs.CityName(), legs))
	})
	t.Run("a rig named like the city", func(t *testing.T) {
		fs := newFakeState(t)
		fs.cityBeadStore = beads.NewMemStore()
		fs.stores = map[string]beads.Store{fs.CityName(): beads.NewMemStore()}
		st := fs.Stores()
		legs := []readywork.Leg{{Label: "city", Store: st.Work()}}
		readsPlanned(t, legs, inputAdmissionLegs(st, fs.CityName(), legs))
	})
}
