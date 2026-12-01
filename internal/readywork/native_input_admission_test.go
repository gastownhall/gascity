package readywork

import (
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/splittest"
)

// TestNativeInputAdmissionWithholdsAStepWhoseInputIsHeld pins ga-l1ltlb
// (#8832): a native workflow step launched on an input work bead must not be
// served as ready work while that input carries a canonical dispatch hold. The
// step has no local blocking edge; the input relation (root
// gc.input_convoy_id -> convoy tracks input) is the only thing tying it to
// the held input.
func TestNativeInputAdmissionWithholdsAStepWhoseInputIsHeld(t *testing.T) {
	store := beads.NewMemStore()
	input := mustCreate(t, store, beads.Bead{
		Title:  "input",
		Type:   "task",
		Labels: []string{beadmeta.HoldExternalLabel},
	})
	cv := mustCreate(t, store, beads.Bead{Title: "input convoy", Type: "convoy"})
	if err := store.DepAdd(cv.ID, input.ID, "tracks"); err != nil {
		t.Fatalf("convoy tracks input: %v", err)
	}
	root := mustCreate(t, store, beads.Bead{
		Title:    "native root",
		Type:     "molecule",
		Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: cv.ID},
	})
	step := mustCreate(t, store, beads.Bead{
		Title: "graph-step",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.routed_to":    "rig/pool",
		},
	})

	got := readIDs(t, []Leg{testLeg("city", store)}, Query{MetadataFields: []string{"gc.routed_to=rig/pool"}})
	if slices.Contains(got, step.ID) {
		t.Fatalf("Ready(pool) = %v contains graph-step %s whose input %s carries %s; want it withheld until the input is released",
			got, step.ID, input.ID, beadmeta.HoldExternalLabel)
	}
}

// inputFixture is one native workflow over one input convoy: the root and its
// step in graph, the convoy and its members in work (one store when unsplit).
type inputFixture struct {
	work, graph beads.Store
	legs        []Leg
	convoy      beads.Bead
	root        beads.Bead
	step        beads.Bead
}

// newInputFixture pours a workflow whose input convoy tracks members, each
// created in the work store. split serves the graph class from a SQLite
// binding beside a work store, as a split city does.
func newInputFixture(t *testing.T, split bool, members ...beads.Bead) (inputFixture, []beads.Bead) {
	t.Helper()
	var f inputFixture
	if split {
		f.work = splittest.NewWorkStore(t, "gc")
		f.graph = sqliteBinding(t)
		f.legs = splitLegs(f.work, f.graph)
	} else {
		f.work = beads.NewMemStore()
		f.graph = f.work
		f.legs = []Leg{testLeg("city", f.work)}
	}
	f.convoy = mustCreate(t, f.work, beads.Bead{Title: "input convoy", Type: "convoy"})
	created := make([]beads.Bead, 0, len(members))
	for _, m := range members {
		if m.Type == "" {
			m.Type = "task"
		}
		b := mustCreate(t, f.work, m)
		if err := f.work.DepAdd(f.convoy.ID, b.ID, "tracks"); err != nil {
			t.Fatalf("convoy tracks %s: %v", b.ID, err)
		}
		created = append(created, b)
	}
	f.root = mustCreate(t, f.graph, beads.Bead{
		Title:    "native root",
		Type:     "task",
		Metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: f.convoy.ID, beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
	})
	f.root = mustUpdateStatus(t, f.graph, f.root.ID, "in_progress")
	f.step = f.addStep(t, nil)
	return f, created
}

// addStep pours one more step of the fixture's workflow, with extra metadata.
func (f inputFixture) addStep(t *testing.T, extra map[string]string) beads.Bead {
	t.Helper()
	meta := map[string]string{beadmeta.RootBeadIDMetadataKey: f.root.ID}
	for k, v := range extra {
		meta[k] = v
	}
	return mustCreate(t, f.graph, beads.Bead{Title: "graph-step", Type: "task", Metadata: meta})
}

// mustUpdateStatus moves id to status and returns the bead as stored.
func mustUpdateStatus(t *testing.T, store beads.Store, id, status string) beads.Bead {
	t.Helper()
	if err := store.Update(id, beads.UpdateOpts{Status: &status}); err != nil {
		t.Fatalf("setting %s to %s: %v", id, status, err)
	}
	b, err := store.Get(id)
	if err != nil {
		t.Fatalf("reading %s: %v", id, err)
	}
	return b
}

// forEachCity runs fn on an unsplit and on a split city.
func forEachCity(t *testing.T, fn func(t *testing.T, split bool)) {
	for _, split := range []bool{false, true} {
		name := "unsplit"
		if split {
			name = "split"
		}
		t.Run(name, func(t *testing.T) { fn(t, split) })
	}
}

// TestReadyArmWithholdsAStepWhoseInputCarriesADispatchHold pins AC-1 on a
// unified store and on a split city: the held-input step is absent from the
// ready arm, and a plain ready row is served as before.
func TestReadyArmWithholdsAStepWhoseInputCarriesADispatchHold(t *testing.T) {
	forEachCity(t, func(t *testing.T, split bool) {
		f, members := newInputFixture(t, split, beads.Bead{Title: "input", Labels: []string{beadmeta.HoldExternalLabel}})
		plain := mustCreate(t, f.work, beads.Bead{Title: "plain", Type: "task"})

		got := readIDs(t, f.legs, Query{})
		if slices.Contains(got, f.step.ID) {
			t.Fatalf("ready = %v serves step %s whose input %s carries %s", got, f.step.ID, members[0].ID, beadmeta.HoldExternalLabel)
		}
		if !slices.Contains(got, plain.ID) {
			t.Fatalf("ready = %v leaves out the plain ready row %s", got, plain.ID)
		}
	})
}
