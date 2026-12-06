package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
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
