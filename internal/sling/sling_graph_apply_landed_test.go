package sling

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/featureflags"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/runtime"
)

// TestInstantiateSlingFormulaAdoptsLandedGraphApplyAfterTimeout covers #5511
// at the sling launch: a graph apply whose transaction commits before the
// runner kills bd create --graph must yield the committed root, not a second
// workflow under the same RootKey.
func TestInstantiateSlingFormulaAdoptsLandedGraphApplyAfterTimeout(t *testing.T) {
	formulaDir := t.TempDir()
	writeGraphV2ConvoyFormula(t, formulaDir)
	cfg := graphV2SlingTestConfig(t, formulaDir)
	// Propagate the city's [daemon] formula_v2 setting the way gc sling and
	// the API server do once they load the config, so instantiation takes
	// the graph-apply path.
	prevFlags := featureflags.Snapshot()
	featureflags.Apply(featureflags.FromConfig(cfg))
	t.Cleanup(func() { featureflags.Apply(prevFlags) })
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand, beadstest.GraphApplySucceed)
	deps := withStore(testDeps(cfg, runtime.NewFake(), newFakeRunner().run), store)
	deps.CityPath = t.TempDir()
	convoy, err := store.Create(beads.Bead{Title: "input", Type: "convoy"})
	if err != nil {
		t.Fatal(err)
	}
	opts := molecule.Options{Vars: map[string]string{"convoy_id": convoy.ID}}
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	result, err := InstantiateSlingFormula(context.Background(), "graph-work", []string{formulaDir}, opts, "", "default", "", a, deps)
	if err != nil {
		t.Fatalf("InstantiateSlingFormula: %v", err)
	}
	if got := store.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (the landed launch must be adopted, not re-applied)", got)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(root %s): %v", result.RootID, err)
	}
	rootKey := root.Metadata[beadmeta.Graphv2RootKeyMetadataKey]
	if rootKey == "" {
		t.Fatalf("returned root %s carries no %s", root.ID, beadmeta.Graphv2RootKeyMetadataKey)
	}
	keyed, err := store.List(beads.ListQuery{
		Metadata: map[string]string{beadmeta.Graphv2RootKeyMetadataKey: rootKey},
		TierMode: beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("listing roots for key %s: %v", rootKey, err)
	}
	if len(keyed) != 1 || keyed[0].ID != result.RootID {
		t.Fatalf("live roots carrying %s %s = %+v, want exactly the returned root %s", beadmeta.Graphv2RootKeyMetadataKey, rootKey, keyed, result.RootID)
	}

	again, err := InstantiateSlingFormula(context.Background(), "graph-work", []string{formulaDir}, opts, "", "default", "", a, deps)
	if err != nil {
		t.Fatalf("re-sling after the adopted launch: %v", err)
	}
	if again.RootID != result.RootID {
		t.Fatalf("re-sling RootID = %q, want the adopted root %q", again.RootID, result.RootID)
	}
}
