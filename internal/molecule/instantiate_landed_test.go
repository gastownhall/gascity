package molecule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// landedTestRecipe is a graph-workflow recipe with one work step.
func landedTestRecipe() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}
}

// liveLandedRoots returns the open beads in store titled like the root of
// landedTestRecipe, across both tiers.
func liveLandedRoots(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	roots, err := openWorkflowRoots(store)
	if err != nil {
		t.Fatal(err)
	}
	return roots
}

func openWorkflowRoots(store beads.Store) ([]beads.Bead, error) {
	all, err := store.List(beads.ListQuery{Status: "open", TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		return nil, fmt.Errorf("listing open beads: %w", err)
	}
	var roots []beads.Bead
	for _, b := range all {
		if b.Title == "Workflow" {
			roots = append(roots, b)
		}
	}
	return roots, nil
}

func TestInstantiateAdoptsLandedGraphApplyAfterTimeout(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand)

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := store.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (the landed batch must be adopted, not re-applied)", got)
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 1 {
		t.Fatalf("live workflow roots = %d (%+v), want exactly 1", len(roots), roots)
	}
	if result.RootID != roots[0].ID {
		t.Fatalf("RootID = %q, want the landed root %q", result.RootID, roots[0].ID)
	}
	if !result.GraphWorkflow {
		t.Fatal("GraphWorkflow = false, want true for the adopted graph workflow")
	}
	step, ok := result.IDMapping["wf.step"]
	if !ok || step == "" {
		t.Fatalf("IDMapping = %v, want an entry for every plan node", result.IDMapping)
	}
	if result.IDMapping["wf"] != result.RootID {
		t.Fatalf("IDMapping[wf] = %q, want root %q", result.IDMapping["wf"], result.RootID)
	}
	stepBead, err := store.Get(step)
	if err != nil {
		t.Fatalf("Get(step %s): %v", step, err)
	}
	if stepBead.Metadata[beadmeta.RootBeadIDMetadataKey] != result.RootID {
		t.Fatalf("mapped step %s belongs to root %q, want %q", step, stepBead.Metadata[beadmeta.RootBeadIDMetadataKey], result.RootID)
	}
	if result.Created != len(result.IDMapping) {
		t.Fatalf("Created = %d, want len(IDMapping) = %d", result.Created, len(result.IDMapping))
	}
}

// TestInstantiateAdoptionCountsEveryLandedBead covers recipe shapes whose
// steps carry no gc.root_bead_id naming the adopted root, so adoption cannot
// map them. The apply is all-or-nothing: Created must still count every
// bead the landed plan created.
func TestInstantiateAdoptionCountsEveryLandedBead(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(t *testing.T, target beads.MoleculeTarget) (rootID string, created int)
	}{
		{
			name: "legacy recipe",
			run: func(t *testing.T, target beads.MoleculeTarget) (string, int) {
				recipe := landedTestRecipe()
				recipe.Steps[0].Metadata = nil
				result, err := Instantiate(context.Background(), target, recipe, Options{})
				if err != nil {
					t.Fatalf("Instantiate: %v", err)
				}
				return result.RootID, result.Created
			},
		},
		{
			name: "attached sub-DAG",
			run: func(t *testing.T, target beads.MoleculeTarget) (string, int) {
				parent, err := target.Create(beads.Bead{Title: "parent", Type: "task"})
				if err != nil {
					t.Fatalf("creating the attach parent: %v", err)
				}
				result, err := Attach(context.Background(), target, landedTestRecipe(), parent.ID, AttachOptions{})
				if err != nil {
					t.Fatalf("Attach: %v", err)
				}
				return result.RootID, result.Created
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setGraphApplyForTest(t, true)
			store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand)

			rootID, created := tc.run(t, beadstest.GraphMolecule(store))
			if got := store.Calls(); got != 1 {
				t.Fatalf("ApplyGraphPlan calls = %d, want 1 (the landed batch must be adopted, not re-applied)", got)
			}
			if roots := liveLandedRoots(t, store); len(roots) != 1 || roots[0].ID != rootID {
				t.Fatalf("live workflow roots = %+v, want exactly the adopted root %q", roots, rootID)
			}
			if want := len(store.Plans()[0].Nodes); created != want {
				t.Fatalf("Created = %d, want %d: the landed apply created every planned bead", created, want)
			}
		})
	}
}

func TestInstantiateAdoptsLandedRetryBeforeSequentialFallback(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyFail, beadstest.GraphApplyLand)

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := store.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", got)
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 1 {
		t.Fatalf("live workflow roots = %d (%+v), want exactly 1: the sequential fallback must not run after the retry landed", len(roots), roots)
	}
	if result.RootID != roots[0].ID {
		t.Fatalf("RootID = %q, want the retry's landed root %q", result.RootID, roots[0].ID)
	}
	if !result.GraphWorkflow {
		t.Fatal("GraphWorkflow = false, want true for the adopted graph workflow")
	}
}

// cancelAfterCallsStore cancels a context once ApplyGraphPlan has run calls
// times.
type cancelAfterCallsStore struct {
	*beadstest.LandingGraphApplyStore
	calls  int
	cancel context.CancelFunc
}

func (s *cancelAfterCallsStore) ApplyGraphPlan(ctx context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	result, err := s.LandingGraphApplyStore.ApplyGraphPlan(ctx, plan)
	if s.Calls() == s.calls {
		s.cancel()
	}
	return result, err
}

func landedLookups(store *beadstest.LandingGraphApplyStore) int {
	n := 0
	for _, query := range store.ListQueries() {
		if _, ok := query.Metadata[beadmeta.InstantiationIDMetadataKey]; ok {
			n++
		}
	}
	return n
}

func TestInstantiateCanceledBeforeSequentialFallbackWritesNothing(t *testing.T) {
	setGraphApplyForTest(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	landing := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyFail)
	store := &cancelAfterCallsStore{LandingGraphApplyStore: landing, calls: 2, cancel: cancel}

	_, err := Instantiate(ctx, beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Instantiate error = %v, want context.Canceled", err)
	}
	if got := landing.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", got)
	}
	if got := landedLookups(landing); got != 1 {
		t.Fatalf("landed-attempt lookups = %d, want 1 (none after the canceled delay)", got)
	}
	if roots := liveLandedRoots(t, landing); len(roots) != 0 {
		t.Fatalf("live workflow roots = %+v, want none: a canceled call must not fall back", roots)
	}
}

func plannedInstantiationID(t *testing.T, plan *beads.GraphApplyPlan) string {
	t.Helper()
	for _, node := range plan.Nodes {
		if id := node.Metadata[beadmeta.InstantiationIDMetadataKey]; id != "" {
			return id
		}
	}
	t.Fatalf("graph apply plan carries no %s", beadmeta.InstantiationIDMetadataKey)
	return ""
}

func TestInstantiateFallsBackSequentiallyWhenNoGraphApplyLanded(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyFail)

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := store.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2 before the sequential fallback", got)
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 1 || roots[0].ID != result.RootID {
		t.Fatalf("live workflow roots = %+v, want exactly the sequential root %q", roots, result.RootID)
	}
	plans := store.Plans()
	token := plannedInstantiationID(t, plans[0])
	if retry := plannedInstantiationID(t, plans[1]); retry != token {
		t.Fatalf("retry plan %s = %q, want the first attempt's %q", beadmeta.InstantiationIDMetadataKey, retry, token)
	}
	if got := roots[0].Metadata[beadmeta.InstantiationIDMetadataKey]; got != token {
		t.Fatalf("sequential root %s = %q, want the call's %q", beadmeta.InstantiationIDMetadataKey, got, token)
	}
	open, err := store.List(beads.ListQuery{Status: "open", TierMode: beads.TierBoth, AllowScan: true})
	if err != nil {
		t.Fatalf("listing open beads: %v", err)
	}
	if len(open) < 2 {
		t.Fatalf("open beads = %d, want the sequential root and its steps", len(open))
	}
	for _, b := range open {
		if b.ID == roots[0].ID {
			continue
		}
		if got := b.Metadata[beadmeta.InstantiationIDMetadataKey]; got != "" {
			t.Fatalf("non-root bead %s (%q) carries %s=%q; the token is root-only", b.ID, b.Title, beadmeta.InstantiationIDMetadataKey, got)
		}
	}
}

func TestInstantiateMintsNoInstantiationIDOffTheGraphApplyPath(t *testing.T) {
	t.Run("graph apply disabled", func(t *testing.T) {
		setGraphApplyForTest(t, false)
		store := beadstest.NewLandingGraphApplyStore(t)
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
		if err != nil {
			t.Fatalf("Instantiate: %v", err)
		}
		assertNoInstantiationID(t, store, result.RootID)
	})
	t.Run("deferred assignees", func(t *testing.T) {
		setGraphApplyForTest(t, true)
		store := beadstest.NewLandingGraphApplyStore(t)
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{DeferAssignees: true})
		if err != nil {
			t.Fatalf("Instantiate: %v", err)
		}
		assertNoInstantiationID(t, store, result.RootID)
	})
}

func assertNoInstantiationID(t *testing.T, store *beadstest.LandingGraphApplyStore, rootID string) {
	t.Helper()
	if got := store.Calls(); got != 0 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 0 off the graph-apply path", got)
	}
	if got := landedLookups(store); got != 0 {
		t.Fatalf("landed-attempt lookups = %d, want 0 off the graph-apply path", got)
	}
	root, err := store.Get(rootID)
	if err != nil {
		t.Fatalf("Get(root %s): %v", rootID, err)
	}
	if got, ok := root.Metadata[beadmeta.InstantiationIDMetadataKey]; ok {
		t.Fatalf("root carries %s=%q off the graph-apply path", beadmeta.InstantiationIDMetadataKey, got)
	}
}

func TestInstantiateLandedLookupBypassesCache(t *testing.T) {
	setGraphApplyForTest(t, true)
	backing := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand)
	cache := beads.NewCachingStoreForTest(backing, nil)
	cache.ReconcileNowForTest()

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(cache), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := backing.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1: the landed batch the cache never saw must be found by a Live read", got)
	}
	roots := liveLandedRoots(t, backing)
	if len(roots) != 1 || roots[0].ID != result.RootID {
		t.Fatalf("live workflow roots in the backing store = %+v, want exactly the adopted root %q", roots, result.RootID)
	}
}

func TestInstantiateFailsClosedWhenLandedLookupErrors(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand)
	lookupErr := errors.New("backing store unreachable")
	store.FailLiveListsOnMetadataKey(beadmeta.InstantiationIDMetadataKey, lookupErr)

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err == nil {
		t.Fatal("Instantiate succeeded, want an error: without the lookup it cannot know whether the batch landed")
	}
	if !errors.Is(err, lookupErr) {
		t.Fatalf("Instantiate error = %v, want it to wrap the lookup error", err)
	}
	if !strings.Contains(err.Error(), beadstest.GraphApplyTimeoutText) {
		t.Fatalf("Instantiate error = %v, want it to carry the apply error %q", err, beadstest.GraphApplyTimeoutText)
	}
	if got := store.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (no re-apply after a failed lookup)", got)
	}
	if roots := liveLandedRoots(t, store); len(roots) != 1 {
		t.Fatalf("live workflow roots = %+v, want only the landed one: the sequential fallback must not run", roots)
	}
}

func TestInstantiateRefusesAmbiguousLandedAttempts(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLandTwice)

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err == nil {
		t.Fatal("Instantiate succeeded, want an error naming both landed roots")
	}
	roots := liveLandedRoots(t, store)
	if len(roots) != 2 {
		t.Fatalf("live workflow roots = %+v, want the two landed roots and nothing more", roots)
	}
	for _, root := range roots {
		if !strings.Contains(err.Error(), root.ID) {
			t.Fatalf("Instantiate error = %v, want it to name root %s", err, root.ID)
		}
	}
	if got := store.Calls(); got != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (no re-apply over ambiguous landed roots)", got)
	}
}

// failLandedRootsStore stamps molecule_failed on every root an
// ApplyGraphPlan call lands, modeling a landed batch already marked failed.
type failLandedRootsStore struct {
	*beadstest.LandingGraphApplyStore
}

func (s *failLandedRootsStore) ApplyGraphPlan(ctx context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	result, err := s.LandingGraphApplyStore.ApplyGraphPlan(ctx, plan)
	if err == nil {
		return result, nil
	}
	roots, listErr := openWorkflowRoots(s.LandingGraphApplyStore)
	if listErr != nil {
		return nil, errors.Join(err, listErr)
	}
	for _, root := range roots {
		if setErr := s.SetMetadata(root.ID, beadmeta.MoleculeFailedMetadataKey, "true"); setErr != nil {
			return nil, errors.Join(err, setErr)
		}
	}
	return nil, err
}

func TestInstantiateIgnoresFailedLandedRoot(t *testing.T) {
	setGraphApplyForTest(t, true)
	landing := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplyLand, beadstest.GraphApplySucceed)
	store := &failLandedRootsStore{LandingGraphApplyStore: landing}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if got := landing.Calls(); got != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2: a landed root marked molecule_failed must not be adopted", got)
	}
	root, err := landing.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(root %s): %v", result.RootID, err)
	}
	if root.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
		t.Fatalf("Instantiate returned the failed landed root %s", result.RootID)
	}
}

func TestInstantiateMintsDistinctInstantiationIDPerCall(t *testing.T) {
	setGraphApplyForTest(t, true)
	store := beadstest.NewLandingGraphApplyStore(t, beadstest.GraphApplySucceed, beadstest.GraphApplyFail, beadstest.GraphApplySucceed)
	target := beadstest.GraphMolecule(store)

	first, err := Instantiate(context.Background(), target, landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("first Instantiate: %v", err)
	}
	second, err := Instantiate(context.Background(), target, landedTestRecipe(), Options{})
	if err != nil {
		t.Fatalf("second Instantiate: %v", err)
	}
	if got := store.Calls(); got != 3 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 3 (one, then a failed attempt and its retry)", got)
	}
	if second.RootID == first.RootID {
		t.Fatalf("second call adopted the first call's root %s, want its own new root", first.RootID)
	}
	firstRoot, err := store.Get(first.RootID)
	if err != nil {
		t.Fatalf("Get(first root): %v", err)
	}
	secondRoot, err := store.Get(second.RootID)
	if err != nil {
		t.Fatalf("Get(second root): %v", err)
	}
	firstID := firstRoot.Metadata[beadmeta.InstantiationIDMetadataKey]
	secondID := secondRoot.Metadata[beadmeta.InstantiationIDMetadataKey]
	if firstID == "" || secondID == "" {
		t.Fatalf("roots carry %s %q and %q, want both stamped", beadmeta.InstantiationIDMetadataKey, firstID, secondID)
	}
	if firstID == secondID {
		t.Fatalf("both calls stamped %s %q, want one value per call", beadmeta.InstantiationIDMetadataKey, firstID)
	}
}
