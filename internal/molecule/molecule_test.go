package molecule

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/formulatest"
	"github.com/steveyegge/beads/issueops"
)

// TestBuildRecipeApplyPlanBugReportFlowV2 checks that the plan built
// from the real bug-report-flow-v2 formula carries the retry→attempt
// edge for the teardown step. If the edge is dropped here, the bd
// graph-apply call will never receive it, and the instantiated bead
// graph will be missing the dep — which is exactly what we saw in
// production.
func TestBuildRecipeApplyPlanBugReportFlowV2(t *testing.T) {
	formulatest.EnableV2ForTest(t)

	const toolingPath = "/home/ubuntu/tooling/formulas"
	if _, err := os.Stat(filepath.Join(toolingPath, "mol-bug-report-flow-v2.formula.toml")); err != nil {
		t.Skipf("tooling formula not present: %v", err)
	}

	recipe, err := formula.Compile(context.Background(), "mol-bug-report-flow-v2", []string{toolingPath}, map[string]string{
		"report_ref": "https://example.com/issues/1",
	})
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}

	cleanupKey := "mol-bug-report-flow-v2.cleanup-run-state"
	attemptKey := "mol-bug-report-flow-v2.cleanup-run-state.attempt.1"

	cleanupNode := false
	attemptNode := false
	for _, n := range plan.Nodes {
		if n.Key == cleanupKey {
			cleanupNode = true
		}
		if n.Key == attemptKey {
			attemptNode = true
		}
	}
	if !cleanupNode {
		t.Errorf("plan missing node %s", cleanupKey)
	}
	if !attemptNode {
		t.Errorf("plan missing node %s", attemptKey)
	}

	found := false
	var cleanupEdges []string
	for _, e := range plan.Edges {
		if e.FromKey == cleanupKey {
			cleanupEdges = append(cleanupEdges, fmt.Sprintf("  %s -> %s (%s)", e.FromKey, e.ToKey, e.Type))
		}
		if e.FromKey == cleanupKey && e.ToKey == attemptKey && e.Type == "blocks" {
			found = true
		}
	}
	if !found {
		t.Fatalf("plan missing edge %s -> %s (blocks)\ncleanup edges:\n%s",
			cleanupKey, attemptKey, strings.Join(cleanupEdges, "\n"))
	}
}

func TestBuildRecipeApplyPlanSkipsRootTrackWhenExplicitRootEdgeExists(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "wf.review.attempt.2",
		Steps: []formula.RecipeStep{
			{
				ID:     "wf.review.attempt.2",
				Title:  "Review attempt",
				Type:   "task",
				IsRoot: true,
				Metadata: map[string]string{
					"gc.attempt":  "2",
					"gc.step_ref": "wf.review.attempt.2",
				},
			},
			{
				ID:    "wf.review.attempt.2-scope-check",
				Title: "Finalize scope for Review attempt",
				Type:  "task",
				Metadata: map[string]string{
					"gc.kind":        "scope-check",
					"gc.control_for": "wf.review.attempt.2",
					"gc.scope_role":  "control",
					"gc.step_ref":    "wf.review.attempt.2-scope-check",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{
				StepID:      "wf.review.attempt.2-scope-check",
				DependsOnID: "wf.review.attempt.2",
				Type:        "blocks",
			},
		},
	}

	plan, graphWorkflow, rootKey, err := buildRecipeApplyPlan(recipe, Options{PreserveRootType: true})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	if !graphWorkflow {
		t.Fatal("graphWorkflow = false, want true for retry attempt recipe")
	}
	if rootKey != "wf.review.attempt.2" {
		t.Fatalf("rootKey = %q, want retry attempt root", rootKey)
	}

	assertGraphPlanEdgeCount(t, plan, "wf.review.attempt.2-scope-check", "wf.review.attempt.2", "", "blocks", 1)
	assertGraphPlanEdgeCount(t, plan, "wf.review.attempt.2-scope-check", "wf.review.attempt.2", "", "tracks", 0)
}

func TestBuildFragmentApplyPlanSkipsRootTrackWhenExternalRootEdgeExists(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	fragment := &formula.FragmentRecipe{
		Name: "review-fragment",
		Steps: []formula.RecipeStep{
			{
				ID:    "review-fragment.item",
				Title: "Review fragment item",
				Type:  "task",
			},
		},
	}

	plan, err := buildFragmentApplyPlan(beadstest.GraphMolecule(store), fragment, FragmentOptions{
		RootID: root.ID,
		ExternalDeps: []ExternalDep{
			{
				StepID:      "review-fragment.item",
				DependsOnID: root.ID,
				Type:        "blocks",
			},
		},
	})
	if err != nil {
		t.Fatalf("buildFragmentApplyPlan: %v", err)
	}

	assertGraphPlanEdgeCount(t, plan, "review-fragment.item", "", root.ID, "blocks", 1)
	assertGraphPlanEdgeCount(t, plan, "review-fragment.item", "", root.ID, "tracks", 0)
}

func assertGraphPlanEdgeCount(t *testing.T, plan *beads.GraphApplyPlan, fromKey, toKey, toID, depType string, want int) {
	t.Helper()

	got := 0
	for _, edge := range plan.Edges {
		if edge.FromKey == fromKey && edge.ToKey == toKey && edge.ToID == toID && edge.Type == depType {
			got++
		}
	}
	if got != want {
		t.Fatalf("edge count from=%q toKey=%q toID=%q type=%q = %d, want %d; edges=%+v", fromKey, toKey, toID, depType, got, want, plan.Edges)
	}
}

func assertStoreDep(t *testing.T, store beads.Store, issueID, dependsOnID, depType string) {
	t.Helper()

	deps, err := store.DepList(issueID, "down")
	if err != nil {
		t.Fatalf("DepList(%s): %v", issueID, err)
	}
	for _, dep := range deps {
		if dep.DependsOnID == dependsOnID && dep.Type == depType {
			return
		}
	}
	t.Fatalf("dependencies for %s = %+v, want %s dependency on %s", issueID, deps, depType, dependsOnID)
}

func TestBuildRecipeApplyPlanReviewQuorumBindsScope(t *testing.T) {
	formulatest.EnableV2ForTest(t)

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	repoRoot := bazeltest.OverrideRoot()
	if repoRoot == "" {
		repoRoot = filepath.Clean(filepath.Join(cwd, "..", ".."))
	}
	searchDir := filepath.Join(repoRoot, "internal", "bootstrap", "packs", "core", "formulas")
	vars := map[string]string{
		"subject":           "PR-123",
		"base_ref":          strings.Repeat("a", 40),
		"head_ref":          strings.Repeat("b", 40),
		"review_paths":      `["a.go","path with spaces/b.go"]`,
		"lane_one_id":       "primary",
		"lane_one_provider": "provider-a",
		"lane_one_model":    "model-a",
		"lane_one_target":   "target-a",
		"lane_two_id":       "secondary",
		"lane_two_provider": "provider-b",
		"lane_two_model":    "model-b",
		"lane_two_target":   "target-b",
	}
	recipe, err := formula.Compile(context.Background(), "mol-review-quorum", []string{searchDir}, vars)
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{Vars: vars})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	var synthesisNode *beads.GraphApplyNode
	for i := range plan.Nodes {
		if plan.Nodes[i].Key == "mol-review-quorum.synthesize-review-quorum" {
			synthesisNode = &plan.Nodes[i]
			break
		}
	}
	if synthesisNode == nil {
		t.Fatal("synthesis node missing")
	}
	if got := synthesisNode.Metadata[beadmeta.KindMetadataKey]; got != "review-quorum-finalize" {
		t.Fatalf("synthesis gc.kind = %q, want review-quorum-finalize", got)
	}
	for key, variable := range map[string]string{
		"gc.review_quorum_base_ref": "base_ref",
		"gc.review_quorum_head_ref": "head_ref",
		"gc.review_quorum_paths":    "review_paths",
	} {
		if got := synthesisNode.Metadata[key]; got != vars[variable] {
			t.Fatalf("synthesis %s = %q, want %q", key, got, vars[variable])
		}
	}
	wantNodes := map[string]map[string]string{
		"mol-review-quorum.review-lane-one.attempt.1": {
			"gc.run_target":         "target-a",
			"gc.provider":           "provider-a",
			"opt_model":             "model-a",
			"gc.review_quorum_lane": "primary",
		},
		"mol-review-quorum.review-lane-two.attempt.1": {
			"gc.run_target":         "target-b",
			"gc.provider":           "provider-b",
			"opt_model":             "model-b",
			"gc.review_quorum_lane": "secondary",
		},
	}
	for key, wantMetadata := range wantNodes {
		node := nodeByKey(plan.Nodes, key)
		if node == nil {
			t.Fatalf("node %s missing", key)
		}
		for name, want := range wantMetadata {
			if got := node.Metadata[name]; got != want {
				t.Fatalf("%s %s = %q, want %q", key, name, got, want)
			}
		}
		if got := node.Metadata["gc.output_json"]; got != "" {
			t.Fatalf("%s gc.output_json = %q, want empty until worker writes JSON", key, got)
		}
		if got := node.Metadata["gc.output_json_schema"]; got != "review-quorum.lane.v1" {
			t.Fatalf("%s gc.output_json_schema = %q, want review-quorum.lane.v1", key, got)
		}
		for _, variable := range []string{"base_ref", "head_ref", "review_paths"} {
			if !strings.Contains(node.Description, vars[variable]) {
				t.Fatalf("%s description missing substituted %s", key, variable)
			}
		}
	}
}

func nodeByKey(nodes []beads.GraphApplyNode, key string) *beads.GraphApplyNode {
	for i := range nodes {
		if nodes[i].Key == key {
			return &nodes[i]
		}
	}
	return nil
}

// TestCookTeardownRetryBlocksOnAttempt exercises the end-to-end Cook
// path (compile → instantiate) to confirm that a teardown-scoped retry
// control bead ends up with a blocks dep on its attempt bead. Without
// this dep, the dispatcher's processRetryControl fires on the retry as
// soon as its non-attempt blockers (body scope) close, trips the
// "latest attempt ... is open, not closed" invariant, and crash-loops.
func TestCookTeardownRetryBlocksOnAttempt(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	prevGraphApply := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prevGraphApply) })

	dir := t.TempDir()
	toml := `
formula = "scoped-teardown"
version = 2
contract = "graph.v2"

[[steps]]
id = "body"
title = "Body"
needs = ["work"]
metadata = { "gc.kind" = "scope", "gc.scope_role" = "body", "gc.scope_name" = "work" }

[[steps]]
id = "work"
title = "Work"
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "member", "gc.on_fail" = "abort_scope" }

[steps.retry]
max_attempts = 3

[[steps]]
id = "verify-cleanup"
title = "Verify cleanup ran"
needs = ["cleanup"]
metadata = { "gc.continuation_group" = "main" }

[steps.retry]
max_attempts = 3

[[steps]]
id = "cleanup"
title = "Cleanup"
needs = ["body"]
metadata = { "gc.kind" = "cleanup", "gc.scope_ref" = "body", "gc.scope_role" = "teardown" }

[steps.retry]
max_attempts = 3
`
	if err := os.WriteFile(filepath.Join(dir, "scoped-teardown.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "scoped-teardown", []string{dir}, Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}

	cleanupID := result.IDMapping["scoped-teardown.cleanup"]
	attemptID := result.IDMapping["scoped-teardown.cleanup.attempt.1"]
	if cleanupID == "" {
		t.Fatal("cleanup bead not created")
	}
	if attemptID == "" {
		t.Fatal("cleanup.attempt.1 bead not created")
	}

	deps, err := store.DepList(cleanupID, "down")
	if err != nil {
		t.Fatalf("dep list cleanup: %v", err)
	}

	foundAttemptBlock := false
	var lines []string
	for _, d := range deps {
		lines = append(lines, fmt.Sprintf("  %s (%s)", d.DependsOnID, d.Type))
		if d.Type == "blocks" && d.DependsOnID == attemptID {
			foundAttemptBlock = true
		}
	}
	if !foundAttemptBlock {
		t.Fatalf("teardown retry %s missing blocks dep on attempt %s\ndeps:\n%s",
			cleanupID, attemptID, strings.Join(lines, "\n"))
	}
}

type graphApplySpyStore struct {
	*beads.MemStore
	plan   *beads.GraphApplyPlan
	result *beads.GraphApplyResult
	err    error
	errs   []error
	calls  int
}

func priorityPtr(v int) *int {
	return &v
}

func (s *graphApplySpyStore) ApplyGraphPlan(_ context.Context, plan *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	s.plan = plan
	s.calls++
	if len(s.errs) > 0 {
		err := s.errs[0]
		s.errs = s.errs[1:]
		if err != nil {
			return nil, err
		}
	}
	if s.err != nil {
		return nil, s.err
	}
	if s.result != nil {
		return s.result, nil
	}
	ids := make(map[string]string, len(plan.Nodes))
	for i, node := range plan.Nodes {
		ids[node.Key] = fmt.Sprintf("bd-%d", i+1)
	}
	return &beads.GraphApplyResult{IDs: ids}, nil
}

func TestInstantiateSimple(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name:        "test-formula",
		Description: "A test formula",
		Steps: []formula.RecipeStep{
			{ID: "test-formula", Title: "{{title}}", Type: "molecule", IsRoot: true},
			{ID: "test-formula.step-a", Title: "Step A", Type: "task"},
			{ID: "test-formula.step-b", Title: "Step B: {{feature}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "test-formula.step-a", DependsOnID: "test-formula", Type: "parent-child"},
			{StepID: "test-formula.step-b", DependsOnID: "test-formula", Type: "parent-child"},
			{StepID: "test-formula.step-b", DependsOnID: "test-formula.step-a", Type: "blocks"},
		},
		Vars: map[string]*formula.VarDef{
			"title":   {Description: "Title"},
			"feature": {Description: "Feature name"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		Title: "My Feature",
		Vars:  map[string]string{"feature": "auth"},
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	if result.Created != 3 {
		t.Errorf("Created = %d, want 3", result.Created)
	}
	if result.RootID == "" {
		t.Fatal("RootID is empty")
	}

	// Verify root bead
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if root.Title != "My Feature" {
		t.Errorf("root.Title = %q, want %q", root.Title, "My Feature")
	}
	if root.Type != "molecule" {
		t.Errorf("root.Type = %q, want %q", root.Type, "molecule")
	}
	if root.Ref != "test-formula" {
		t.Errorf("root.Ref = %q, want %q", root.Ref, "test-formula")
	}

	// Verify step-b has variable substitution
	stepBID := result.IDMapping["test-formula.step-b"]
	stepB, err := store.Get(stepBID)
	if err != nil {
		t.Fatalf("Get step-b: %v", err)
	}
	if stepB.Title != "Step B: auth" {
		t.Errorf("step-b.Title = %q, want %q", stepB.Title, "Step B: auth")
	}
	if stepB.ParentID != result.RootID {
		t.Errorf("step-b.ParentID = %q, want %q", stepB.ParentID, result.RootID)
	}

	deps, err := store.DepList(stepBID, "down")
	if err != nil {
		t.Fatalf("DepList(step-b): %v", err)
	}
	foundParent := false
	for _, dep := range deps {
		if dep.Type == "parent-child" && dep.DependsOnID == result.RootID {
			foundParent = true
			break
		}
	}
	if !foundParent {
		t.Fatalf("step-b missing parent-child dependency to root; deps=%v", deps)
	}
}

func TestInstantiateExternalDepsCreateBlockingDeps(t *testing.T) {
	store := beads.NewMemStore()
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(false)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	blocker, err := store.Create(beads.Bead{Title: "Blocker", Type: "task"})
	if err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		ExternalDeps: []ExternalDep{
			{StepID: "wf", DependsOnID: blocker.ID, Type: "blocks"},
			{StepID: "wf.step", DependsOnID: blocker.ID, Type: "blocks"},
		},
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	assertStoreDep(t, store, result.RootID, blocker.ID, "blocks")
	assertStoreDep(t, store, result.IDMapping["wf.step"], blocker.ID, "blocks")
}

func TestInstantiateUsesGraphApplyStoreWhenAvailable(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task", Assignee: "worker"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if result.RootID != "bd-1" {
		t.Fatalf("RootID = %q, want bd-1", result.RootID)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}
	if len(store.plan.Nodes) != 2 {
		t.Fatalf("nodes = %d, want 2", len(store.plan.Nodes))
	}
	step := store.plan.Nodes[1]
	if !step.AssignAfterCreate {
		t.Fatalf("step.AssignAfterCreate = false, want true")
	}
	if got := step.MetadataRefs["gc.root_bead_id"]; got != "wf" {
		t.Fatalf("gc.root_bead_id ref = %q, want wf", got)
	}
	hasParentChild := false
	for _, e := range store.plan.Edges {
		if e.Type == "parent-child" {
			hasParentChild = true
		}
	}
	if !hasParentChild {
		t.Fatalf("edges = %+v, want at least one parent-child edge", store.plan.Edges)
	}
}

func TestInstantiateGraphApplyIncludesExternalDeps(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	blocker, err := store.Create(beads.Bead{Title: "Blocker", Type: "task"})
	if err != nil {
		t.Fatalf("create blocker: %v", err)
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		ExternalDeps: []ExternalDep{
			{StepID: "wf", DependsOnID: blocker.ID, Type: "blocks"},
			{StepID: "wf.step", DependsOnID: blocker.ID, Type: "blocks"},
		},
	}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}
	assertGraphPlanEdgeCount(t, store.plan, "wf", "", blocker.ID, "blocks", 1)
	assertGraphPlanEdgeCount(t, store.plan, "wf.step", "", blocker.ID, "blocks", 1)
}

func TestInstantiateRetriesTransientGraphApplyBeforeFallback(t *testing.T) {
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		errs: []error{
			fmt.Errorf("bd create --graph: exit status 1: [mysql] packets.go:58 read tcp 127.0.0.1:41442->127.0.0.1:50546: i/o timeout: graph create: adding edge bd-1->bd-2: failed to check for dependency cycle: invalid connection"),
			nil,
		},
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.calls != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", store.calls)
	}
	if result.RootID != "bd-1" {
		t.Fatalf("RootID = %q, want graph apply ID bd-1", result.RootID)
	}
	beads, err := store.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen: %v", err)
	}
	if len(beads) != 0 {
		t.Fatalf("fallback created %d beads after retry succeeded", len(beads))
	}
}

func TestInstantiateFallsBackWhenGraphApplyDoltConnectionTimesOut(t *testing.T) {
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		err:      fmt.Errorf("bd create --graph: exit status 1: [mysql] packets.go:58 read tcp 127.0.0.1:41442->127.0.0.1:50546: i/o timeout: graph create: adding edge bd-1->bd-2: failed to check for dependency cycle: invalid connection"),
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not attempted")
	}
	if store.calls != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", store.calls)
	}
	if result.Created != 2 {
		t.Fatalf("Created = %d, want 2", result.Created)
	}
	if result.RootID == "" || result.RootID == "bd-1" {
		t.Fatalf("RootID = %q, want sequential store ID", result.RootID)
	}
	if _, err := store.Get(result.RootID); err != nil {
		t.Fatalf("fallback root missing from store: %v", err)
	}
}

func TestInstantiateFallsBackWhenNativeGraphApplyCycleCheckTimesOut(t *testing.T) {
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		err:      fmt.Errorf("adding edge ga-wisp-f5tz43->ga-wisp-oog3my: failed to check for dependency cycle: context deadline exceeded"),
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.calls != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", store.calls)
	}
	if result.Created != 2 {
		t.Fatalf("Created = %d, want 2", result.Created)
	}
	if result.RootID == "" || result.RootID == "bd-1" {
		t.Fatalf("RootID = %q, want sequential store ID", result.RootID)
	}
	if _, err := store.Get(result.RootID); err != nil {
		t.Fatalf("fallback root missing from store: %v", err)
	}
}

func TestInstantiateDoesNotFallbackForNonTransientGraphApplyError(t *testing.T) {
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		err:      fmt.Errorf("bd create --graph: graph apply result missing IDs for keys: wf.step"),
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err == nil {
		t.Fatal("Instantiate error = nil, want graph apply error")
	}
	if !strings.Contains(err.Error(), "missing IDs") {
		t.Fatalf("error = %v, want graph apply validation detail", err)
	}
	if store.calls != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1", store.calls)
	}
	beads, listErr := store.ListOpen()
	if listErr != nil {
		t.Fatalf("ListOpen: %v", listErr)
	}
	if len(beads) != 0 {
		t.Fatalf("fallback created %d beads for non-transient graph apply error", len(beads))
	}
}

func TestIsTransientGraphApplyErrorTreatsCommandTimeoutAsTransient(t *testing.T) {
	err := fmt.Errorf("bd create --graph: timed out after 45s")
	if !isTransientGraphApplyError(err) {
		t.Fatalf("isTransientGraphApplyError(%v) = false, want true", err)
	}
}

func TestBuildRecipeApplyPlan_GraphWorkflowOwnershipUsesTracks(t *testing.T) {
	// Multi-step workflow (two authored work nodes): every non-root node,
	// including the generated workflow-finalize, gains a "tracks" ownership
	// edge back to the root. Single-step workflows drop the finalize edge to
	// avoid the finalize <-> root deadlock (su-mla5h); see
	// TestBuildRecipeApplyPlan_SingleStepOmitsFinalizeRootTracks.
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.body", Title: "Body", Type: "task", Metadata: map[string]string{"gc.kind": "scope"}},
			{ID: "wf.body2", Title: "Body 2", Type: "task", Metadata: map[string]string{"gc.kind": "scope"}},
			{ID: "wf.workflow-finalize", Title: "Finalize", Type: "task", Metadata: map[string]string{"gc.kind": "workflow-finalize"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "tracks"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.body", Type: "blocks"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.body2", Type: "blocks"},
		},
	}

	plan, graphWorkflow, rootKey, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	if !graphWorkflow {
		t.Fatal("graphWorkflow = false, want true")
	}
	if rootKey != "wf" {
		t.Fatalf("rootKey = %q, want wf", rootKey)
	}

	var rootTracksFinalize bool
	var bodyTracksRoot bool
	var finalizeTracksRoot bool
	for _, edge := range plan.Edges {
		if edge.Type == "belongs-to" {
			t.Fatalf("unexpected belongs-to edge in plan: %+v", edge)
		}
		if edge.FromKey == "wf" && edge.ToKey == "wf.workflow-finalize" && edge.Type == "tracks" {
			rootTracksFinalize = true
		}
		if edge.FromKey == "wf.body" && edge.ToKey == "wf" && edge.Type == "tracks" {
			bodyTracksRoot = true
		}
		if edge.FromKey == "wf.workflow-finalize" && edge.ToKey == "wf" && edge.Type == "tracks" {
			finalizeTracksRoot = true
		}
	}
	if !rootTracksFinalize {
		t.Fatal("missing root -> workflow-finalize tracks edge")
	}
	if !bodyTracksRoot {
		t.Fatal("missing body -> root tracks ownership edge")
	}
	if !finalizeTracksRoot {
		t.Fatal("missing workflow-finalize -> root tracks ownership edge")
	}
}

// TestBuildRecipeApplyPlan_SingleStepOmitsFinalizeRootTracks regresses the
// single-step graph-workflow deadlock (su-mla5h): a workflow-finalize that
// gains a "tracks" ownership edge back to the root on top of the compiler's
// own root -> finalize edge, forming a mutual finalize <-> root cycle that
// never resolves. A single authored work step is the shape that recurred in
// production (mol-superlzy-capture). The finalizer must not gain the tracks
// edge here, while the lone work step still tracks the root and the root
// still reaches the finalizer.
func TestBuildRecipeApplyPlan_SingleStepOmitsFinalizeRootTracks(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.review", Title: "Review", Type: "task"},
			{ID: "wf.workflow-finalize", Title: "Finalize", Type: "task", Metadata: map[string]string{"gc.kind": "workflow-finalize"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "tracks"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.review", Type: "blocks"},
		},
	}

	plan, graphWorkflow, rootKey, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	if !graphWorkflow || rootKey != "wf" {
		t.Fatalf("graphWorkflow=%v rootKey=%q, want true/wf", graphWorkflow, rootKey)
	}

	var rootTracksFinalize bool
	var reviewTracksRoot bool
	var finalizeTracksRoot bool
	for _, edge := range plan.Edges {
		if edge.FromKey == "wf" && edge.ToKey == "wf.workflow-finalize" && edge.Type == "tracks" {
			rootTracksFinalize = true
		}
		if edge.FromKey == "wf.review" && edge.ToKey == "wf" && edge.Type == "tracks" {
			reviewTracksRoot = true
		}
		if edge.FromKey == "wf.workflow-finalize" && edge.ToKey == "wf" && edge.Type == "tracks" {
			finalizeTracksRoot = true
		}
	}
	if !rootTracksFinalize {
		t.Fatal("missing root -> workflow-finalize tracks edge (workflow must still reach its finalizer)")
	}
	if !reviewTracksRoot {
		t.Fatal("missing review -> root tracks ownership edge (the lone work step must still track the root)")
	}
	if finalizeTracksRoot {
		t.Fatal("single-step workflow emitted a deadlocking workflow-finalize -> root tracks edge (su-mla5h)")
	}
}

func TestInstantiateSequentialGraphWorkflowDefersRoutingUntilGraphWired(t *testing.T) {
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(false)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	base := beads.NewMemStore()
	store := &observingCreateStore{MemStore: base}
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{
				ID:       "wf",
				Title:    "Workflow",
				Type:     "task",
				IsRoot:   true,
				Assignee: "controller",
				Metadata: map[string]string{
					"gc.kind":      "workflow",
					"gc.routed_to": "gascity/control-dispatcher",
				},
			},
			{
				ID:       "wf.body",
				Title:    "Body",
				Type:     "task",
				Assignee: "worker",
				Metadata: map[string]string{
					"gc.kind":      "scope",
					"gc.routed_to": "gascity/worker",
				},
			},
			{
				ID:    "wf.workflow-finalize",
				Title: "Finalize",
				Type:  "task",
				Metadata: map[string]string{
					"gc.kind":                  "workflow-finalize",
					"gc.execution_routed_to":   "gascity/control-dispatcher",
					"gc.step_timeout":          "5m",
					"gc.control_dispatch_kind": "finalize",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.body", Type: "blocks"},
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "blocks"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if len(store.created) != 3 {
		t.Fatalf("created %d beads, want 3", len(store.created))
	}
	for _, created := range store.created {
		if got := created.Metadata[InstantiatingMetadataKey]; got != "true" {
			t.Fatalf("created bead %s instantiating metadata = %q, want true", created.ID, got)
		}
		if created.Assignee != "" {
			t.Fatalf("created bead %s assignee = %q, want deferred", created.ID, created.Assignee)
		}
		if created.Type != "gate" {
			t.Fatalf("created bead %s type = %q, want gate", created.ID, created.Type)
		}
		if created.Metadata["gc.routed_to"] != "" || created.Metadata["gc.execution_routed_to"] != "" {
			t.Fatalf("created bead %s exposed routing metadata during instantiation: %#v", created.ID, created.Metadata)
		}
	}

	root, err := base.Get(result.IDMapping["wf"])
	if err != nil {
		t.Fatalf("Get(root): %v", err)
	}
	if root.Metadata[InstantiatingMetadataKey] != "" {
		t.Fatalf("root instantiating metadata after instantiate = %q, want cleared", root.Metadata[InstantiatingMetadataKey])
	}
	if root.Assignee != "controller" || root.Type != "task" || root.Metadata["gc.routed_to"] != "gascity/control-dispatcher" {
		t.Fatalf("root routing not restored: type=%q assignee=%q metadata=%#v", root.Type, root.Assignee, root.Metadata)
	}

	body, err := base.Get(result.IDMapping["wf.body"])
	if err != nil {
		t.Fatalf("Get(body): %v", err)
	}
	if body.Metadata[InstantiatingMetadataKey] != "" {
		t.Fatalf("body instantiating metadata after instantiate = %q, want cleared", body.Metadata[InstantiatingMetadataKey])
	}
	if body.Assignee != "worker" || body.Type != "task" || body.Metadata["gc.routed_to"] != "gascity/worker" {
		t.Fatalf("body routing not restored: type=%q assignee=%q metadata=%#v", body.Type, body.Assignee, body.Metadata)
	}

	finalize, err := base.Get(result.IDMapping["wf.workflow-finalize"])
	if err != nil {
		t.Fatalf("Get(finalize): %v", err)
	}
	if finalize.Metadata[InstantiatingMetadataKey] != "" {
		t.Fatalf("finalize instantiating metadata after instantiate = %q, want cleared", finalize.Metadata[InstantiatingMetadataKey])
	}
	if finalize.Type != "task" || finalize.Metadata["gc.execution_routed_to"] != "gascity/control-dispatcher" {
		t.Fatalf("finalize routing not restored: type=%q metadata=%#v", finalize.Type, finalize.Metadata)
	}
}

func TestInstantiateGraphWorkflowFailureClearsInstantiationFence(t *testing.T) {
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(false)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	base := beads.NewMemStore()
	store := &errDepStore{Store: base}
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{
				ID:       "wf",
				Title:    "Workflow",
				Type:     "task",
				IsRoot:   true,
				Assignee: "controller",
				Metadata: map[string]string{
					"gc.kind":      "workflow",
					"gc.routed_to": "gascity/control-dispatcher",
				},
			},
			{
				ID:       "wf.body",
				Title:    "Body",
				Type:     "task",
				Assignee: "worker",
				Metadata: map[string]string{
					"gc.kind":      "scope",
					"gc.routed_to": "gascity/worker",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err == nil {
		t.Fatal("expected error on dep failure")
	}

	all, err := base.ListOpen()
	if err != nil {
		t.Fatalf("ListOpen: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("open beads = %d, want 2", len(all))
	}
	for _, b := range all {
		full, err := base.Get(b.ID)
		if err != nil {
			t.Fatalf("Get(%s): %v", b.ID, err)
		}
		if full.Metadata["molecule_failed"] != "true" {
			t.Errorf("bead %s molecule_failed = %q, want true", full.ID, full.Metadata["molecule_failed"])
		}
		if full.Metadata[InstantiatingMetadataKey] != "" {
			t.Errorf("bead %s instantiating metadata = %q, want cleared", full.ID, full.Metadata[InstantiatingMetadataKey])
		}
		if full.Type != "gate" {
			t.Errorf("bead %s type = %q, want gate", full.ID, full.Type)
		}
		if full.Assignee != "" {
			t.Errorf("bead %s assignee = %q, want deferred", full.ID, full.Assignee)
		}
		if full.Metadata["gc.routed_to"] != "" {
			t.Errorf("bead %s restored routing metadata after failed instantiation: %#v", full.ID, full.Metadata)
		}
	}
}

type observingCreateStore struct {
	*beads.MemStore
	created []beads.Bead
}

func (s *observingCreateStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.MemStore.Create(b)
	if err == nil {
		s.created = append(s.created, created)
	}
	return created, err
}

func TestInstantiateGraphApplyPreservesStepMetadata(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task", Assignee: "worker", Metadata: map[string]string{
				"gc.routed_to":      "test-agent",
				"gc.root_store_ref": "store-ref",
			}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if result.RootID != "bd-1" {
		t.Fatalf("RootID = %q, want bd-1", result.RootID)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}
	step := store.plan.Nodes[1]
	if got := step.Metadata["gc.routed_to"]; got != "test-agent" {
		t.Fatalf("gc.routed_to = %q, want test-agent; full metadata = %v", got, step.Metadata)
	}
	if got := step.Metadata["gc.root_store_ref"]; got != "store-ref" {
		t.Fatalf("gc.root_store_ref = %q, want store-ref; full metadata = %v", got, step.Metadata)
	}
}

func TestInstantiateSequentialPathPreservesStepMetadata(t *testing.T) {
	// Verify the NON-graph-apply (sequential) path also preserves step metadata.
	store := beads.NewMemStore() // MemStore does NOT implement GraphApplyStore
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(false)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task", Assignee: "worker", Metadata: map[string]string{
				"gc.routed_to":      "test-agent",
				"gc.root_store_ref": "store-ref",
			}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	// Find the step bead by looking at all beads except the root.
	stepID := result.IDMapping["wf.step"]
	if stepID == "" {
		t.Fatal("step bead ID not found in IDMapping")
	}
	stepBead, err := store.Get(stepID)
	if err != nil {
		t.Fatalf("Get(%q): %v", stepID, err)
	}
	if got := stepBead.Metadata["gc.routed_to"]; got != "test-agent" {
		t.Fatalf("gc.routed_to = %q, want test-agent; full metadata = %v", got, stepBead.Metadata)
	}
	if got := stepBead.Metadata["gc.root_store_ref"]; got != "store-ref" {
		t.Fatalf("gc.root_store_ref = %q, want store-ref; full metadata = %v", got, stepBead.Metadata)
	}
}

// TestInstantiateStampsWorkflowExpandedForRealChildren pins #5900: a graph.v2
// root compiled with real child steps (RootOnly=false) must carry
// gc.workflow_expanded=true so hookClaimMatchesRoute's gc.run_target
// fallback - built for a genuinely root-only molecule - never resurrects a
// fully-expanded root once its real children have all closed but
// workflow-finalize has not yet run. Runs both instantiation paths: graph-apply
// (graphApplySpyStore) and the sequential fallback (plain MemStore).
func TestInstantiateStampsWorkflowExpandedForRealChildren(t *testing.T) {
	recipe := func() *formula.Recipe {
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

	t.Run("graph-apply path", func(t *testing.T) {
		store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe(), Options{}); err != nil {
			t.Fatalf("Instantiate: %v", err)
		}
		root := store.plan.Nodes[0]
		if root.Key != "wf" {
			t.Fatalf("Nodes[0] = %+v, want the root node (key wf)", root)
		}
		if got := root.Metadata[beadmeta.WorkflowExpandedMetadataKey]; got != "true" {
			t.Fatalf("root gc.workflow_expanded = %q, want true; full metadata = %v", got, root.Metadata)
		}
	})

	t.Run("sequential path", func(t *testing.T) {
		store := beads.NewMemStore()
		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(false)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe(), Options{})
		if err != nil {
			t.Fatalf("Instantiate: %v", err)
		}
		root, err := store.Get(result.RootID)
		if err != nil {
			t.Fatalf("Get(%s): %v", result.RootID, err)
		}
		if got := root.Metadata[beadmeta.WorkflowExpandedMetadataKey]; got != "true" {
			t.Fatalf("root gc.workflow_expanded = %q, want true; full metadata = %v", got, root.Metadata)
		}
	})
}

// TestInstantiateRootOnlyGraphWorkflowOmitsWorkflowExpanded pins the other
// half of #5900's fix: a genuinely root-only graph.v2 wisp (no compiled
// children - the #2763 shape) must NOT carry gc.workflow_expanded, so the
// root stays claimable via the gc.run_target fallback as its own unit of
// work.
func TestInstantiateRootOnlyGraphWorkflowOmitsWorkflowExpanded(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name:     "wf",
		RootOnly: true,
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(%s): %v", result.RootID, err)
	}
	if got, ok := root.Metadata[beadmeta.WorkflowExpandedMetadataKey]; ok {
		t.Fatalf("root-only workflow root carries gc.workflow_expanded = %q, want unset", got)
	}
}

func TestStepToBeadSubstitutesMetadataAndNotes(t *testing.T) {
	bead := stepToBead(formula.RecipeStep{
		Title: "Work",
		Type:  "task",
		Metadata: map[string]string{
			"gc.routed_to": "{{agent}}",
		},
		Notes: "retry {{attempt}}",
	}, map[string]string{
		"agent":   "worker",
		"attempt": "1",
	}, nil)

	if got := bead.Metadata["gc.routed_to"]; got != "worker" {
		t.Fatalf("gc.routed_to = %q, want worker", got)
	}
	if got := bead.Metadata["notes"]; got != "retry 1" {
		t.Fatalf("notes = %q, want retry 1", got)
	}
}

func TestStepToBeadPreservesSourceSpecJSONWhenVariableContainsNewlines(t *testing.T) {
	frozen := formula.Step{
		ID:          "implement",
		Description: "Request: {{request}}",
	}
	encoded, err := json.Marshal(frozen)
	if err != nil {
		t.Fatalf("marshal source step: %v", err)
	}

	request := "first line\nsecond \"quoted\" line\\tail"
	bead := stepToBead(formula.RecipeStep{
		Title:       "Step spec for implement",
		Type:        "spec",
		Description: string(encoded),
		Metadata: map[string]string{
			beadmeta.KindMetadataKey: "spec",
		},
	}, map[string]string{"request": request}, nil)

	var got formula.Step
	if err := json.Unmarshal([]byte(bead.Description), &got); err != nil {
		t.Fatalf("unmarshal substituted source spec: %v\nsource spec: %s", err, bead.Description)
	}
	if want := "Request: " + request; got.Description != want {
		t.Fatalf("source description = %q, want %q", got.Description, want)
	}
}

func TestStepToBeadLeavesOrdinaryDescriptionUnescaped(t *testing.T) {
	value := "first line\nsecond \"quoted\" line\\tail"
	bead := stepToBead(formula.RecipeStep{
		Title:       "Work",
		Type:        "task",
		Description: "Request: {{request}}",
	}, map[string]string{"request": value}, nil)

	if want := "Request: " + value; bead.Description != want {
		t.Fatalf("description = %q, want %q", bead.Description, want)
	}
}

func TestInstantiateUsesGraphApplyStoreForRetryLogicalRefs(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.review", Title: "Review", Type: "task", Metadata: map[string]string{"gc.kind": "retry"}},
			{ID: "wf.review.run.1", Title: "Review attempt 1", Type: "task", Assignee: "polecat", Metadata: map[string]string{"gc.kind": "retry-run", "gc.attempt": "1"}},
			{ID: "wf.review.eval.1", Title: "Evaluate review attempt 1", Type: "task", Metadata: map[string]string{"gc.kind": "retry-eval", "gc.attempt": "1"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.review", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.review.run.1", DependsOnID: "wf.review", Type: "blocks"},
			{StepID: "wf.review.eval.1", DependsOnID: "wf.review.run.1", Type: "blocks"},
			{StepID: "wf.review", DependsOnID: "wf.review.eval.1", Type: "blocks"},
		},
	}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}

	nodesByKey := make(map[string]beads.GraphApplyNode, len(store.plan.Nodes))
	for _, node := range store.plan.Nodes {
		nodesByKey[node.Key] = node
	}

	run := nodesByKey["wf.review.run.1"]
	if got := run.MetadataRefs["gc.logical_bead_id"]; got != "wf.review" {
		t.Fatalf("run gc.logical_bead_id ref = %q, want wf.review", got)
	}
	eval := nodesByKey["wf.review.eval.1"]
	if got := eval.MetadataRefs["gc.logical_bead_id"]; got != "wf.review" {
		t.Fatalf("eval gc.logical_bead_id ref = %q, want wf.review", got)
	}
}

func TestInstantiatePriorityOverrideCopiesToAllBeads(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "priority-copy",
		Steps: []formula.RecipeStep{
			{ID: "priority-copy", Title: "Root", Type: "molecule", IsRoot: true, Priority: priorityPtr(4)},
			{ID: "priority-copy.step-a", Title: "Step A", Type: "task"},
			{ID: "priority-copy.step-b", Title: "Step B", Type: "task", Priority: priorityPtr(0)},
		},
		Deps: []formula.RecipeDep{
			{StepID: "priority-copy.step-a", DependsOnID: "priority-copy", Type: "parent-child"},
			{StepID: "priority-copy.step-b", DependsOnID: "priority-copy", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{PriorityOverride: priorityPtr(3)})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	all, err := store.ListOpen()
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(all) != result.Created {
		t.Fatalf("created %d beads, store has %d", result.Created, len(all))
	}
	for _, bead := range all {
		if bead.Priority == nil || *bead.Priority != 3 {
			t.Fatalf("bead %s priority = %v, want 3", bead.ID, bead.Priority)
		}
	}
}

func TestInstantiateUsesGraphApplyPriorityOverride(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task", Priority: priorityPtr(0)},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{PriorityOverride: priorityPtr(2)}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}
	for _, node := range store.plan.Nodes {
		if node.Priority == nil || *node.Priority != 2 {
			t.Fatalf("node %s priority = %v, want 2", node.Key, node.Priority)
		}
	}
}

func TestLogicalRecipeStepIDV2AttemptAndIteration(t *testing.T) {
	// Regression: v2 attempt/iteration beads keep their original kind and use
	// .attempt.N / .iteration.N suffixes. logicalRecipeStepID must strip these
	// to find the control bead's step ID.
	tests := []struct {
		name   string
		step   formula.RecipeStep
		wantID string
		wantOK bool
	}{
		{
			name: "v2 retry attempt",
			step: formula.RecipeStep{
				ID:       "mol-feature.review.attempt.2",
				Metadata: map[string]string{"gc.attempt": "2"},
			},
			wantID: "mol-feature.review",
			wantOK: true,
		},
		{
			name: "v2 ralph iteration",
			step: formula.RecipeStep{
				ID:       "mol-feature.design-review-loop.iteration.1",
				Metadata: map[string]string{"gc.attempt": "1"},
			},
			wantID: "mol-feature.design-review-loop",
			wantOK: true,
		},
		{
			name: "v2 nested iteration",
			step: formula.RecipeStep{
				ID:       "mol-arch.converge.iteration.3",
				Metadata: map[string]string{"gc.attempt": "3", "gc.kind": "scope"},
			},
			wantID: "mol-arch.converge",
			wantOK: true,
		},
		{
			// Inside a ralph body gc.attempt is the iteration and the retry
			// counter is gc.retry_attempt; the ref suffix names the latter.
			name: "v2 retry attempt inside a later ralph iteration",
			step: formula.RecipeStep{
				ID:       "mol-feature.loop.iteration.3.review.attempt.1",
				Metadata: map[string]string{"gc.attempt": "3", "gc.iteration": "3", "gc.retry_attempt": "1"},
			},
			wantID: "mol-feature.loop.iteration.3.review",
			wantOK: true,
		},
		{
			name: "v1 retry-run still works",
			step: formula.RecipeStep{
				ID:       "mol-feature.review.run.1",
				Metadata: map[string]string{"gc.kind": "retry-run", "gc.attempt": "1"},
			},
			wantID: "mol-feature.review",
			wantOK: true,
		},
		{
			name: "no attempt metadata returns false",
			step: formula.RecipeStep{
				ID:       "mol-feature.review",
				Metadata: map[string]string{"gc.kind": "retry"},
			},
			wantID: "",
			wantOK: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotID, gotOK := logicalRecipeStepID(tt.step)
			if gotOK != tt.wantOK || gotID != tt.wantID {
				t.Errorf("logicalRecipeStepID(%q) = (%q, %v), want (%q, %v)",
					tt.step.ID, gotID, gotOK, tt.wantID, tt.wantOK)
			}
		})
	}
}

func TestInstantiateRejectsPartialGraphApplyResult(t *testing.T) {
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		result: &beads.GraphApplyResult{
			IDs: map[string]string{
				"wf": "bd-1",
			},
		},
	}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err == nil || !strings.Contains(err.Error(), "wf.step") {
		t.Fatalf("Instantiate error = %v, want missing wf.step mapping", err)
	}
}

func TestInstantiateWithParentID(t *testing.T) {
	store := beads.NewMemStore()

	// Create a parent bead first
	parent, err := store.Create(beads.Bead{Title: "Parent"})
	if err != nil {
		t.Fatalf("Create parent: %v", err)
	}

	recipe := &formula.Recipe{
		Name: "child-formula",
		Steps: []formula.RecipeStep{
			{ID: "child-formula", Title: "Child", Type: "molecule", IsRoot: true},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		ParentID: parent.ID,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, _ := store.Get(result.RootID)
	if root.ParentID != parent.ID {
		t.Errorf("root.ParentID = %q, want %q", root.ParentID, parent.ID)
	}
}

func TestInstantiatePreserveRootTypeKeepsTaskRoot(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "attempt",
		Steps: []formula.RecipeStep{
			{ID: "attempt", Title: "Attempt", Type: "task", IsRoot: true},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{PreserveRootType: true})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(root): %v", err)
	}
	if root.Type != "task" {
		t.Fatalf("root.Type = %q, want task", root.Type)
	}
}

func TestInstantiateGraphWorkflowIgnoresParentIDOnRoot(t *testing.T) {
	store := beads.NewMemStore()

	parent, err := store.Create(beads.Bead{Title: "Source", Type: "task"})
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}

	recipe := &formula.Recipe{
		Name: "graph-demo",
		Steps: []formula.RecipeStep{
			{
				ID:       "graph-demo",
				Title:    "Graph Demo",
				Type:     "task",
				IsRoot:   true,
				Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"},
			},
			{
				ID:       "graph-demo.step",
				Title:    "Step",
				Type:     "task",
				Metadata: map[string]string{"gc.kind": "run"},
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "graph-demo", DependsOnID: "graph-demo.step", Type: "blocks"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{ParentID: parent.ID})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if root.ParentID != "" {
		t.Fatalf("graph workflow root ParentID = %q, want empty", root.ParentID)
	}
	if got := root.Metadata["gc.kind"]; got != "workflow" {
		t.Fatalf("root gc.kind = %q, want workflow", got)
	}
}

type recordingStore struct {
	beads.Store
	created []beads.Bead
	updates []struct {
		ID   string
		Opts beads.UpdateOpts
	}
}

func (r *recordingStore) Create(b beads.Bead) (beads.Bead, error) {
	r.created = append(r.created, b)
	return r.Store.Create(b)
}

func (r *recordingStore) Update(id string, opts beads.UpdateOpts) error {
	r.updates = append(r.updates, struct {
		ID   string
		Opts beads.UpdateOpts
	}{ID: id, Opts: opts})
	return r.Store.Update(id, opts)
}

func TestInstantiateGraphWorkflowDefersAssignmentsUntilGraphWired(t *testing.T) {
	base := beads.NewMemStore()
	store := &recordingStore{Store: base}

	recipe := &formula.Recipe{
		Name: "graph-assign",
		Steps: []formula.RecipeStep{
			{
				ID:       "graph-assign",
				Title:    "Graph Assign",
				Type:     "task",
				IsRoot:   true,
				Metadata: map[string]string{"gc.kind": "workflow", "gc.formula_contract": "graph.v2"},
			},
			{
				ID:       "graph-assign.run",
				Title:    "Run",
				Type:     "task",
				Assignee: "worker",
			},
			{
				ID:       "graph-assign.setup",
				Title:    "Setup",
				Type:     "task",
				Assignee: "worker",
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "graph-assign", DependsOnID: "graph-assign.run", Type: "blocks"},
			{StepID: "graph-assign.run", DependsOnID: "graph-assign.setup", Type: "blocks"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	createdByRef := make(map[string]beads.Bead, len(store.created))
	for _, created := range store.created {
		createdByRef[created.Ref] = created
	}
	if got := createdByRef["graph-assign.setup"].Assignee; got != "" {
		t.Fatalf("setup created assignee = %q, want empty until graph wiring completes", got)
	}
	if got := createdByRef["graph-assign.run"].Assignee; got != "" {
		t.Fatalf("run created assignee = %q, want empty until graph wiring completes", got)
	}
	if got := createdByRef["graph-assign.setup"].Type; got != "gate" {
		t.Fatalf("setup created type = %q, want gate until graph wiring completes", got)
	}
	if got := createdByRef["graph-assign.run"].Type; got != "gate" {
		t.Fatalf("run created type = %q, want gate until graph wiring completes", got)
	}

	setup, err := base.Get(result.IDMapping["graph-assign.setup"])
	if err != nil {
		t.Fatalf("get setup: %v", err)
	}
	run, err := base.Get(result.IDMapping["graph-assign.run"])
	if err != nil {
		t.Fatalf("get run: %v", err)
	}
	if setup.Assignee != "worker" {
		t.Fatalf("setup assignee = %q, want worker", setup.Assignee)
	}
	if run.Assignee != "worker" {
		t.Fatalf("run assignee = %q, want worker", run.Assignee)
	}

	if len(store.updates) < 1 {
		t.Fatalf("expected deferred assignment update for graph bead, got %d", len(store.updates))
	}
}

func TestInstantiateWithIdempotencyKey(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "idem-formula",
		Steps: []formula.RecipeStep{
			{ID: "idem-formula", Title: "Root", Type: "molecule", IsRoot: true},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		IdempotencyKey: "converge:abc:iter:1",
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, _ := store.Get(result.RootID)
	if root.Metadata["idempotency_key"] != "converge:abc:iter:1" {
		t.Errorf("idempotency_key = %q, want %q", root.Metadata["idempotency_key"], "converge:abc:iter:1")
	}
}

func TestInstantiateFragmentInheritsRootPriority(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task"},
			{ID: "frag.work", Title: "Work", Type: "task", Priority: priorityPtr(4)},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.work", DependsOnID: "frag.scope", Type: "blocks"},
		},
	}

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	if result.Created != 2 {
		t.Fatalf("Created = %d, want 2", result.Created)
	}
	for _, id := range result.IDMapping {
		bead, err := store.Get(id)
		if err != nil {
			t.Fatalf("get fragment bead %s: %v", id, err)
		}
		if bead.Priority == nil || *bead.Priority != 1 {
			t.Fatalf("fragment bead %s priority = %v, want 1", bead.ID, bead.Priority)
		}
	}
}

func TestInstantiateFragmentRecordsParentChildDeps(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task"},
			{ID: "frag.scope.child", Title: "Child", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.scope.child", DependsOnID: "frag.scope", Type: "parent-child"},
		},
	}

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}

	childID := result.IDMapping["frag.scope.child"]
	parentID := result.IDMapping["frag.scope"]
	if childID == "" || parentID == "" {
		t.Fatalf("fragment IDs = %#v, want parent and child IDs", result.IDMapping)
	}
	child, err := store.Get(childID)
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if child.ParentID != parentID {
		t.Fatalf("child.ParentID = %q, want %q", child.ParentID, parentID)
	}
	deps, err := store.DepList(childID, "down")
	if err != nil {
		t.Fatalf("DepList(child): %v", err)
	}
	found := false
	for _, dep := range deps {
		if dep.Type == "parent-child" && dep.DependsOnID == parentID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("child missing parent-child dependency on scope bead; deps=%v", deps)
	}
}

func TestInstantiateFragmentPrefersRecipeParentOverExternalParent(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	externalParent, err := store.Create(beads.Bead{
		Title: "External parent",
		Type:  "task",
	})
	if err != nil {
		t.Fatalf("create external parent: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task"},
			{ID: "frag.scope.child", Title: "Child", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.scope.child", DependsOnID: "frag.scope", Type: "parent-child"},
		},
	}

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{
		RootID: root.ID,
		ExternalDeps: []ExternalDep{
			{
				StepID:      "frag.scope.child",
				DependsOnID: externalParent.ID,
				Type:        "parent-child",
			},
		},
	})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}

	child, err := store.Get(result.IDMapping["frag.scope.child"])
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if child.ParentID != result.IDMapping["frag.scope"] {
		t.Fatalf("child.ParentID = %q, want recipe parent %q", child.ParentID, result.IDMapping["frag.scope"])
	}
	deps, err := store.DepList(child.ID, "down")
	if err != nil {
		t.Fatalf("DepList(child): %v", err)
	}
	for _, dep := range deps {
		if dep.Type == "parent-child" && dep.DependsOnID == externalParent.ID {
			t.Fatalf("child has external parent-child dep %q despite recipe parent winning; deps=%v", externalParent.ID, deps)
		}
	}
}

func TestInstantiateFragmentPrefersRecipeParentWhenChildPrecedesParent(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	externalParent, err := store.Create(beads.Bead{
		Title: "External parent",
		Type:  "task",
	})
	if err != nil {
		t.Fatalf("create external parent: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope.child", Title: "Child", Type: "task"},
			{ID: "frag.scope", Title: "Scope", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.scope.child", DependsOnID: "frag.scope", Type: "parent-child"},
		},
	}

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{
		RootID: root.ID,
		ExternalDeps: []ExternalDep{
			{
				StepID:      "frag.scope.child",
				DependsOnID: externalParent.ID,
				Type:        "parent-child",
			},
		},
	})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}

	child, err := store.Get(result.IDMapping["frag.scope.child"])
	if err != nil {
		t.Fatalf("Get(child): %v", err)
	}
	if child.ParentID != result.IDMapping["frag.scope"] {
		t.Fatalf("child.ParentID = %q, want recipe parent %q", child.ParentID, result.IDMapping["frag.scope"])
	}
}

func TestInstantiateFragmentRejectsDuplicateExternalParents(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title: "Workflow root",
		Type:  "task",
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope.child", Title: "Child", Type: "task"},
		},
	}

	_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{
		RootID: root.ID,
		ExternalDeps: []ExternalDep{
			{StepID: "frag.scope.child", DependsOnID: "external-1", Type: "parent-child"},
			{StepID: "frag.scope.child", DependsOnID: "external-2", Type: "parent-child"},
		},
	})
	if err == nil {
		t.Fatal("expected duplicate external parent-child deps to fail")
	}
	if !strings.Contains(err.Error(), "multiple external parent-child") {
		t.Fatalf("error = %q, want duplicate external parent-child message", err)
	}
}

func TestInstantiateFragmentGraphApplyPrefersRecipeParentOverExternalParent(t *testing.T) {
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	externalParent, err := store.Create(beads.Bead{
		Title: "External parent",
		Type:  "task",
	})
	if err != nil {
		t.Fatalf("create external parent: %v", err)
	}

	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task"},
			{ID: "frag.scope.child", Title: "Child", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.scope.child", DependsOnID: "frag.scope", Type: "parent-child"},
		},
	}

	if _, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{
		RootID: root.ID,
		ExternalDeps: []ExternalDep{
			{
				StepID:      "frag.scope.child",
				DependsOnID: externalParent.ID,
				Type:        "parent-child",
			},
		},
	}); err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}

	nodesByKey := make(map[string]beads.GraphApplyNode, len(store.plan.Nodes))
	for _, node := range store.plan.Nodes {
		nodesByKey[node.Key] = node
	}
	child := nodesByKey["frag.scope.child"]
	if child.ParentKey != "frag.scope" {
		t.Fatalf("child.ParentKey = %q, want frag.scope", child.ParentKey)
	}
	if child.ParentID != "" {
		t.Fatalf("child.ParentID = %q, want empty when recipe parent wins", child.ParentID)
	}
	for _, edge := range store.plan.Edges {
		if edge.Type == "parent-child" && edge.FromKey == "frag.scope.child" && edge.ToID == externalParent.ID {
			t.Fatalf("graph plan kept external parent-child edge despite recipe parent winning: %+v", edge)
		}
	}
}

func TestBuildFragmentApplyPlan_UsesTracksOwnershipEdges(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}

	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task"},
			{ID: "frag.work", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.work", DependsOnID: "frag.scope", Type: "blocks"},
		},
	}

	plan, err := buildFragmentApplyPlan(beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("buildFragmentApplyPlan: %v", err)
	}

	tracksToRoot := 0
	for _, edge := range plan.Edges {
		if edge.Type == "belongs-to" {
			t.Fatalf("unexpected belongs-to edge in fragment plan: %+v", edge)
		}
		if edge.Type == "tracks" && edge.ToID == root.ID {
			tracksToRoot++
		}
	}
	if tracksToRoot != len(recipe.Steps) {
		t.Fatalf("tracks ownership edges = %d, want %d", tracksToRoot, len(recipe.Steps))
	}
}

func TestInstantiateRootOnly(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name:     "patrol",
		RootOnly: true,
		Steps: []formula.RecipeStep{
			{ID: "patrol", Title: "Patrol", Type: "molecule", IsRoot: true},
			{ID: "patrol.scan", Title: "Scan", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "patrol.scan", DependsOnID: "patrol", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	if result.Created != 1 {
		t.Errorf("Created = %d, want 1 (root only)", result.Created)
	}

	all, _ := store.ListOpen()
	if len(all) != 1 {
		t.Errorf("store has %d beads, want 1", len(all))
	}
}

func TestInstantiateRunnableWispRootPreservesTaskType(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name:     "patrol",
		RootOnly: true,
		Steps: []formula.RecipeStep{
			{ID: "patrol", Title: "Patrol", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "wisp"}},
			{ID: "patrol.scan", Title: "Scan", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "patrol.scan", DependsOnID: "patrol", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(%s): %v", result.RootID, err)
	}
	if root.Type != "task" {
		t.Fatalf("root Type = %q, want task", root.Type)
	}
	if got := root.Metadata["gc.kind"]; got != "wisp" {
		t.Fatalf("root gc.kind = %q, want wisp", got)
	}
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if len(ready) != 1 || ready[0].ID != result.RootID {
		t.Fatalf("Ready() = %+v, want only root %s", ready, result.RootID)
	}
}

func TestInstantiateVarDefaults(t *testing.T) {
	store := beads.NewMemStore()
	defaultVal := "default-branch"
	recipe := &formula.Recipe{
		Name: "var-test",
		Steps: []formula.RecipeStep{
			{ID: "var-test", Title: "{{title}}", Type: "molecule", IsRoot: true},
			{ID: "var-test.step", Title: "Branch: {{branch}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "var-test.step", DependsOnID: "var-test", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"title":  {Description: "Title"},
			"branch": {Description: "Branch", Default: &defaultVal},
		},
	}

	// Don't provide "branch" — should use default
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		Vars: map[string]string{"title": "My Thing"},
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	stepID := result.IDMapping["var-test.step"]
	step, _ := store.Get(stepID)
	if step.Title != "Branch: default-branch" {
		t.Errorf("step.Title = %q, want %q", step.Title, "Branch: default-branch")
	}
}

func TestInstantiateSubstitutesAssigneeVars(t *testing.T) {
	store := beads.NewMemStore()
	defaultTarget := "codex"
	recipe := &formula.Recipe{
		Name: "assignee-vars",
		Steps: []formula.RecipeStep{
			{ID: "assignee-vars", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "assignee-vars.step", Title: "Assigned", Type: "task", Assignee: "{{target}}"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "assignee-vars.step", DependsOnID: "assignee-vars", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"target": {Description: "Target", Default: &defaultTarget},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	step, err := store.Get(result.IDMapping["assignee-vars.step"])
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	if step.Assignee != "codex" {
		t.Fatalf("step.Assignee = %q, want codex", step.Assignee)
	}
}

func TestInstantiateSubstitutesLabelVars(t *testing.T) {
	store := beads.NewMemStore()
	epicDefault := "CLOUD-100"
	recipe := &formula.Recipe{
		Name: "label-vars",
		Steps: []formula.RecipeStep{
			{ID: "label-vars", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "label-vars.step", Title: "Tagged", Type: "task", Labels: []string{"{{epic}}", "review"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "label-vars.step", DependsOnID: "label-vars", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"epic": {Description: "Epic label", Default: &epicDefault},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	step, err := store.Get(result.IDMapping["label-vars.step"])
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	if len(step.Labels) != 2 {
		t.Fatalf("step.Labels = %v, want [CLOUD-100 review]", step.Labels)
	}
	if step.Labels[0] != "CLOUD-100" {
		t.Errorf("step.Labels[0] = %q, want CLOUD-100 (substituted)", step.Labels[0])
	}
	if step.Labels[1] != "review" {
		t.Errorf("step.Labels[1] = %q, want review", step.Labels[1])
	}
}

func TestInstantiateNilRecipe(t *testing.T) {
	store := beads.NewMemStore()
	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), nil, Options{})
	if err == nil {
		t.Fatal("expected error for nil recipe")
	}
}

func TestInstantiateEmptyRecipe(t *testing.T) {
	store := beads.NewMemStore()
	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), &formula.Recipe{Name: "empty"}, Options{})
	if err == nil {
		t.Fatal("expected error for empty recipe")
	}
}

// errStore fails on the Nth Create call.
type errStore struct {
	beads.Store
	failOnCreate int
	createCount  int
}

func (e *errStore) Create(b beads.Bead) (beads.Bead, error) {
	e.createCount++
	if e.createCount == e.failOnCreate {
		return beads.Bead{}, fmt.Errorf("injected create failure")
	}
	return e.Store.Create(b)
}

func TestInstantiateCreateFailure(t *testing.T) {
	base := beads.NewMemStore()
	store := &errStore{Store: base, failOnCreate: 2} // fail on second create (first step)

	recipe := &formula.Recipe{
		Name: "fail-test",
		Steps: []formula.RecipeStep{
			{ID: "fail-test", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "fail-test.step", Title: "Step", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "fail-test.step", DependsOnID: "fail-test", Type: "parent-child"},
		},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err == nil {
		t.Fatal("expected error on create failure")
	}

	// Root bead should exist but be marked as failed
	all, _ := base.ListOpen()
	if len(all) != 1 {
		t.Fatalf("expected 1 bead (root), got %d", len(all))
	}
	root, _ := base.Get(all[0].ID)
	if root.Metadata["molecule_failed"] != "true" {
		t.Error("root bead not marked as molecule_failed")
	}
}

// errDepStore fails on DepAdd.
type errDepStore struct {
	beads.Store
}

func (e *errDepStore) DepAdd(_, _, _ string) error {
	return fmt.Errorf("injected dep failure")
}

func TestInstantiateDepFailure(t *testing.T) {
	base := beads.NewMemStore()
	store := &errDepStore{Store: base}

	recipe := &formula.Recipe{
		Name: "dep-fail",
		Steps: []formula.RecipeStep{
			{ID: "dep-fail", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "dep-fail.b", Title: "B", Type: "task"},
			{ID: "dep-fail.a", Title: "A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "dep-fail.b", DependsOnID: "dep-fail", Type: "parent-child"},
			{StepID: "dep-fail.a", DependsOnID: "dep-fail", Type: "parent-child"},
			{StepID: "dep-fail.b", DependsOnID: "dep-fail.a", Type: "blocks"},
		},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err == nil {
		t.Fatal("expected error on dep failure")
	}

	// All beads should be marked as failed
	all, _ := base.ListOpen()
	for _, b := range all {
		full, _ := base.Get(b.ID)
		if full.Metadata["molecule_failed"] != "true" {
			t.Errorf("bead %s not marked as molecule_failed", b.ID)
		}
	}
}

func TestCookOnRequiresParentID(t *testing.T) {
	store := beads.NewMemStore()
	_, err := CookOn(context.Background(), beadstest.GraphMolecule(store), "x", nil, Options{})
	if err == nil {
		t.Fatal("expected error when ParentID is empty")
	}
}

func TestCookEndToEnd(t *testing.T) {
	// Write a minimal formula TOML to a temp directory.
	dir := t.TempDir()
	toml := `
formula = "e2e-test"
description = "End-to-end Cook test"

[vars.title]
description = "Title"

[[steps]]
id = "implement"
title = "Implement {{title}}"

[[steps]]
id = "verify"
title = "Verify {{title}}"
depends_on = ["implement"]
`
	if err := os.WriteFile(filepath.Join(dir, "e2e-test.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "e2e-test", []string{dir}, Options{
		Title: "Auth Flow",
		Vars:  map[string]string{"title": "Auth Flow"},
	})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}

	if result.RootID == "" {
		t.Fatal("RootID is empty")
	}
	if result.Created != 3 {
		t.Errorf("Created = %d, want 3 (root + 2 steps)", result.Created)
	}

	// Verify root bead.
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if root.Title != "Auth Flow" {
		t.Errorf("root.Title = %q, want %q", root.Title, "Auth Flow")
	}
	if root.Type != "molecule" {
		t.Errorf("root.Type = %q, want %q", root.Type, "molecule")
	}

	// Verify step substitution.
	implID := result.IDMapping["e2e-test.implement"]
	impl, err := store.Get(implID)
	if err != nil {
		t.Fatalf("Get implement: %v", err)
	}
	if impl.Title != "Implement Auth Flow" {
		t.Errorf("implement.Title = %q, want %q", impl.Title, "Implement Auth Flow")
	}

	// Verify dependency wiring.
	verifyID := result.IDMapping["e2e-test.verify"]
	verify, err := store.Get(verifyID)
	if err != nil {
		t.Fatalf("Get verify: %v", err)
	}
	if verify.ParentID != result.RootID {
		t.Errorf("verify.ParentID = %q, want %q", verify.ParentID, result.RootID)
	}
}

func TestCookEndToEndCheckSyntax(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	toml := `
formula = "ralph-demo"
description = "Check cook test"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "design"
title = "Design"

[[steps]]
id = "implement"
title = "Implement"
needs = ["design"]

[steps.metadata]
custom = "value"

[steps.check]
max_attempts = 3

[steps.check.check]
mode = "exec"
path = ".gascity/checks/widget.sh"
timeout = "2m"
`
	if err := os.WriteFile(filepath.Join(dir, "ralph-demo.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "ralph-demo", []string{dir}, Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}

	if result.Created != 6 {
		t.Fatalf("Created = %d, want 6 (root + design + control + spec + iteration + finalize)", result.Created)
	}
	if !result.GraphWorkflow {
		t.Fatal("result.GraphWorkflow = false, want true with compiler-v2 requirement")
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	control, err := store.Get(result.IDMapping["ralph-demo.implement"])
	if err != nil {
		t.Fatalf("get control: %v", err)
	}
	spec, err := store.Get(result.IDMapping["ralph-demo.implement.spec"])
	if err != nil {
		t.Fatalf("get spec: %v", err)
	}
	iteration, err := store.Get(result.IDMapping["ralph-demo.implement.iteration.1"])
	if err != nil {
		t.Fatalf("get iteration: %v", err)
	}

	if control.Metadata["gc.kind"] != "ralph" {
		t.Fatalf("control gc.kind = %q, want ralph", control.Metadata["gc.kind"])
	}
	if root.Metadata["gc.kind"] != "workflow" {
		t.Fatalf("root gc.kind = %q, want workflow", root.Metadata["gc.kind"])
	}
	if root.Type != "task" {
		t.Fatalf("root type = %q, want task", root.Type)
	}
	if control.Metadata["gc.check_mode"] != "exec" {
		t.Fatalf("control gc.check_mode = %q, want exec", control.Metadata["gc.check_mode"])
	}
	if control.Metadata["gc.check_path"] != ".gascity/checks/widget.sh" {
		t.Fatalf("control gc.check_path = %q, want .gascity/checks/widget.sh", control.Metadata["gc.check_path"])
	}
	if _, ok := control.Metadata["gc.source_step_spec"]; ok {
		t.Fatalf("control still has inline gc.source_step_spec metadata")
	}
	if spec.Metadata["gc.kind"] != "spec" {
		t.Fatalf("spec gc.kind = %q, want spec", spec.Metadata["gc.kind"])
	}
	if spec.Metadata["gc.spec_for"] != "implement" {
		t.Fatalf("spec gc.spec_for = %q, want implement", spec.Metadata["gc.spec_for"])
	}
	if spec.Metadata["gc.spec_for_ref"] != "implement" {
		t.Fatalf("spec gc.spec_for_ref = %q, want implement", spec.Metadata["gc.spec_for_ref"])
	}
	var frozenSpec formula.Step
	if err := json.Unmarshal([]byte(spec.Description), &frozenSpec); err != nil {
		t.Fatalf("unmarshal spec description: %v", err)
	}
	if frozenSpec.ID != "implement" {
		t.Fatalf("frozen spec id = %q, want implement", frozenSpec.ID)
	}
	if iteration.Metadata["gc.ralph_step_id"] != "implement" {
		t.Fatalf("iteration gc.ralph_step_id = %q, want implement", iteration.Metadata["gc.ralph_step_id"])
	}
	if iteration.Metadata["gc.attempt"] != "1" {
		t.Fatalf("iteration gc.attempt = %q, want 1", iteration.Metadata["gc.attempt"])
	}
	if iteration.ParentID != "" {
		t.Fatalf("iteration ParentID = %q, want empty for graph flow", iteration.ParentID)
	}
	if iteration.Metadata["gc.root_bead_id"] != result.RootID {
		t.Fatalf("iteration gc.root_bead_id = %q, want %q", iteration.Metadata["gc.root_bead_id"], result.RootID)
	}
	if iteration.Metadata["custom"] != "value" {
		t.Fatalf("iteration custom metadata = %q, want value", iteration.Metadata["custom"])
	}

	// Control bead blocks on iteration.
	controlDeps, err := store.DepList(control.ID, "down")
	if err != nil {
		t.Fatalf("dep list control: %v", err)
	}
	foundIterBlock := false
	for _, dep := range controlDeps {
		if dep.Type == "blocks" && dep.DependsOnID == iteration.ID {
			foundIterBlock = true
			break
		}
	}
	if !foundIterBlock {
		t.Fatalf("control bead does not block on iteration bead; deps=%v", controlDeps)
	}
}

func TestCookFormulaCompilerRequirementFailsBeforeDurableWrites(t *testing.T) {
	prev := formula.IsFormulaV2Enabled()
	formula.SetFormulaV2Enabled(false)
	t.Cleanup(func() { formula.SetFormulaV2Enabled(prev) })

	dir := t.TempDir()
	toml := `
formula = "needs-graph-compiler"

[requires]
formula_compiler = ">=2.0.0"

[[steps]]
id = "work"
title = "Work"
`
	if err := os.WriteFile(filepath.Join(dir, "needs-graph-compiler.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	_, err := Cook(context.Background(), beadstest.GraphMolecule(store), "needs-graph-compiler", []string{dir}, Options{})
	if err == nil {
		t.Fatal("Cook succeeded, want formula compiler requirement error")
	}
	if !strings.Contains(err.Error(), "formula.compiler_requirement_unsatisfied") {
		t.Fatalf("Cook error = %v, want compiler requirement error", err)
	}

	got, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("store has %d beads after failed Cook, want none: %+v", len(got), got)
	}
}

func TestCookEndToEndScopedWorkflowStampsRootAndScopeMetadata(t *testing.T) {
	formulatest.EnableV2ForTest(t)
	dir := t.TempDir()
	toml := `
formula = "scoped-demo"
version = 2
contract = "graph.v2"

[[steps]]
id = "body"
title = "Body"
needs = ["work"]
metadata = { "gc.kind" = "scope", "gc.scope_role" = "body", "gc.scope_name" = "worktree" }

[[steps]]
id = "work"
title = "Work"
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "member", "gc.on_fail" = "abort_scope", "gc.continuation_group" = "main" }

[[steps]]
id = "cleanup"
title = "Cleanup"
needs = ["body"]
metadata = { "gc.scope_ref" = "body", "gc.scope_role" = "teardown", "gc.kind" = "cleanup" }
`
	if err := os.WriteFile(filepath.Join(dir, "scoped-demo.toml"), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "scoped-demo", []string{dir}, Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	if !result.GraphWorkflow {
		t.Fatal("result.GraphWorkflow = false, want true")
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if got := root.Metadata["gc.kind"]; got != "workflow" {
		t.Fatalf("root gc.kind = %q, want workflow", got)
	}
	if got := root.Metadata["gc.formula_contract"]; got != "graph.v2" {
		t.Fatalf("root gc.formula_contract = %q, want graph.v2", got)
	}

	body, err := store.Get(result.IDMapping["scoped-demo.body"])
	if err != nil {
		t.Fatalf("get body: %v", err)
	}
	if got := body.Metadata["gc.step_ref"]; got != "scoped-demo.body" {
		t.Fatalf("body gc.step_ref = %q, want %q", got, "scoped-demo.body")
	}

	work, err := store.Get(result.IDMapping["scoped-demo.work"])
	if err != nil {
		t.Fatalf("get work: %v", err)
	}
	if got := work.Metadata["gc.root_bead_id"]; got != result.RootID {
		t.Fatalf("work gc.root_bead_id = %q, want %q", got, result.RootID)
	}
	if got := work.Metadata["gc.step_ref"]; got != "scoped-demo.work" {
		t.Fatalf("work gc.step_ref = %q, want %q", got, "scoped-demo.work")
	}
	if got := work.Metadata["gc.scope_ref"]; got != "body" {
		t.Fatalf("work gc.scope_ref = %q, want %q", got, "body")
	}

	cleanup, err := store.Get(result.IDMapping["scoped-demo.cleanup"])
	if err != nil {
		t.Fatalf("get cleanup: %v", err)
	}
	if got := cleanup.Metadata["gc.scope_ref"]; got != "body" {
		t.Fatalf("cleanup gc.scope_ref = %q, want %q", got, "body")
	}

	scopeCheck, err := store.Get(result.IDMapping["scoped-demo.work-scope-check"])
	if err != nil {
		t.Fatalf("get scope-check: %v", err)
	}
	if got := scopeCheck.Metadata["gc.scope_ref"]; got != "body" {
		t.Fatalf("scope-check gc.scope_ref = %q, want %q", got, "body")
	}
	if got := scopeCheck.Metadata["gc.root_bead_id"]; got != result.RootID {
		t.Fatalf("scope-check gc.root_bead_id = %q, want %q", got, result.RootID)
	}
	if got := scopeCheck.Metadata["gc.step_ref"]; got != "scoped-demo.work-scope-check" {
		t.Fatalf("scope-check gc.step_ref = %q, want %q", got, "scoped-demo.work-scope-check")
	}

	finalizer, err := store.Get(result.IDMapping["scoped-demo.workflow-finalize"])
	if err != nil {
		t.Fatalf("get workflow-finalize: %v", err)
	}
	if got := finalizer.Metadata["gc.root_bead_id"]; got != result.RootID {
		t.Fatalf("workflow-finalize gc.root_bead_id = %q, want %q", got, result.RootID)
	}
}

func TestInstantiateRejectsResidualTitleVars(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "residual-check",
		Steps: []formula.RecipeStep{
			{ID: "residual-check", Title: "{{title}}", Type: "molecule", IsRoot: true},
			{ID: "residual-check.step-a", Title: "[{{epic}}] Implement: {{feature}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "residual-check.step-a", DependsOnID: "residual-check", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"title":   {Description: "Title"},
			"epic":    {Description: "Epic ID"},
			"feature": {Description: "Feature slug"},
		},
	}

	t.Run("unresolved vars in child title rejected", func(t *testing.T) {
		_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
			Title: "My Feature",
			Vars:  map[string]string{"epic": "CLOUD-123"},
		})
		if err == nil {
			t.Fatal("Instantiate should reject unresolved {{feature}} in step title")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
		if !strings.Contains(err.Error(), "feature") {
			t.Errorf("error should mention 'feature': %v", err)
		}
	})

	t.Run("all vars resolved succeeds", func(t *testing.T) {
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
			Title: "My Feature",
			Vars:  map[string]string{"epic": "CLOUD-123", "feature": "auth"},
		})
		if err != nil {
			t.Fatalf("Instantiate should succeed: %v", err)
		}
		if result.Created != 2 {
			t.Errorf("Created = %d, want 2", result.Created)
		}
	})

	t.Run("root title override bypasses residual check", func(t *testing.T) {
		// Root step has {{title}} but opts.Title overrides it — should succeed
		// even without providing the "title" var.
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), &formula.Recipe{
			Name: "root-override",
			Steps: []formula.RecipeStep{
				{ID: "root-override", Title: "{{title}}", Type: "molecule", IsRoot: true},
			},
			Vars: map[string]*formula.VarDef{"title": {Description: "Title"}},
		}, Options{Title: "Overridden"})
		if err != nil {
			t.Fatalf("should succeed with title override: %v", err)
		}
		if result.Created != 1 {
			t.Errorf("Created = %d, want 1", result.Created)
		}
	})

	t.Run("root title override substitutes provided vars", func(t *testing.T) {
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), &formula.Recipe{
			Name: "root-override-vars",
			Steps: []formula.RecipeStep{
				{ID: "root-override-vars", Title: "fallback", Type: "molecule", IsRoot: true},
			},
			Vars: map[string]*formula.VarDef{
				"env": {Description: "Deployment environment", Required: true},
			},
		}, Options{
			Title: "Deploy {{env}}",
			Vars:  map[string]string{"env": "prod"},
		})
		if err != nil {
			t.Fatalf("should succeed with substituted title override: %v", err)
		}
		if result.Created != 1 {
			t.Errorf("Created = %d, want 1", result.Created)
		}
	})

	t.Run("root title override satisfies required title var", func(t *testing.T) {
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), &formula.Recipe{
			Name: "root-required-title",
			Steps: []formula.RecipeStep{
				{ID: "root-required-title", Title: "{{title}}", Type: "molecule", IsRoot: true},
			},
			Vars: map[string]*formula.VarDef{
				"title": {Description: "Root title", Required: true},
			},
		}, Options{Title: "Reviewed work"})
		if err != nil {
			t.Fatalf("should succeed with required title override: %v", err)
		}
		if result.Created != 1 {
			t.Errorf("Created = %d, want 1", result.Created)
		}
	})

	t.Run("graph-apply path rejects unresolved vars", func(t *testing.T) {
		gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err := Instantiate(context.Background(), beadstest.GraphMolecule(gaStore), recipe, Options{
			Title: "My Feature",
			Vars:  map[string]string{"epic": "CLOUD-123"},
		})
		if err == nil {
			t.Fatal("graph-apply Instantiate should reject unresolved {{feature}}")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
		if !strings.Contains(err.Error(), "feature") {
			t.Errorf("error should mention 'feature': %v", err)
		}
	})
}

func TestInstantiateRejectsResidualRoutingMetadataVars(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "residual-routing-check",
		Steps: []formula.RecipeStep{
			{ID: "residual-routing-check", Title: "Root", Type: "molecule", IsRoot: true},
			{
				ID:    "residual-routing-check.review",
				Title: "Review: {{topic}}",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.RunTargetMetadataKey: "{{review_target}}",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "residual-routing-check.review", DependsOnID: "residual-routing-check", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"topic":         {Description: "Work topic"},
			"review_target": {Description: "Reviewer role"},
		},
	}

	t.Run("sequential path rejects unresolved routing var", func(t *testing.T) {
		_, err := Instantiate(context.Background(), beadstest.GraphMolecule(beads.NewMemStore()), recipe, Options{
			Vars: map[string]string{"topic": "widgets"},
		})
		if err == nil {
			t.Fatal("Instantiate should reject unresolved {{review_target}} in gc.run_target")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
		if !strings.Contains(err.Error(), beadmeta.RunTargetMetadataKey) || !strings.Contains(err.Error(), "review_target") {
			t.Errorf("error should mention %s and review_target: %v", beadmeta.RunTargetMetadataKey, err)
		}
	})

	t.Run("sequential path allows resolved routing var", func(t *testing.T) {
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(beads.NewMemStore()), recipe, Options{
			Vars: map[string]string{"topic": "widgets", "review_target": "gc.review-synthesizer"},
		})
		if err != nil {
			t.Fatalf("Instantiate should succeed: %v", err)
		}
		if result.Created != 2 {
			t.Errorf("Created = %d, want 2", result.Created)
		}
	})

	t.Run("graph-apply path rejects unresolved routing var", func(t *testing.T) {
		gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err := Instantiate(context.Background(), beadstest.GraphMolecule(gaStore), recipe, Options{
			Vars: map[string]string{"topic": "widgets"},
		})
		if err == nil {
			t.Fatal("graph-apply Instantiate should reject unresolved {{review_target}} in gc.run_target")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
		if !strings.Contains(err.Error(), beadmeta.RunTargetMetadataKey) || !strings.Contains(err.Error(), "review_target") {
			t.Errorf("error should mention %s and review_target: %v", beadmeta.RunTargetMetadataKey, err)
		}
	})

	t.Run("graph-apply path rejects unresolved gc.routed_to", func(t *testing.T) {
		routedToRecipe := &formula.Recipe{
			Name: "residual-routed-to-check",
			Steps: []formula.RecipeStep{
				{ID: "residual-routed-to-check", Title: "Root", Type: "molecule", IsRoot: true},
				{
					ID:    "residual-routed-to-check.review",
					Title: "Review",
					Type:  "task",
					Metadata: map[string]string{
						beadmeta.RoutedToMetadataKey: "{{review_target}}",
					},
				},
			},
			Deps: []formula.RecipeDep{
				{StepID: "residual-routed-to-check.review", DependsOnID: "residual-routed-to-check", Type: "parent-child"},
			},
			Vars: map[string]*formula.VarDef{
				"review_target": {Description: "Reviewer role"},
			},
		}

		gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err := Instantiate(context.Background(), beadstest.GraphMolecule(gaStore), routedToRecipe, Options{})
		if err == nil {
			t.Fatal("graph-apply Instantiate should reject unresolved {{review_target}} in gc.routed_to")
		}
		if !strings.Contains(err.Error(), beadmeta.RoutedToMetadataKey) || !strings.Contains(err.Error(), "review_target") {
			t.Errorf("error should mention %s and review_target: %v", beadmeta.RoutedToMetadataKey, err)
		}
	})
}

func TestAttachReportsAllMissingRequiredVarsAtOnce(t *testing.T) {
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "Parent", Type: "task", Status: "open"})
	if err != nil {
		t.Fatalf("Create(parent): %v", err)
	}

	recipe := &formula.Recipe{
		Name: "attach-required-vars",
		Steps: []formula.RecipeStep{
			{ID: "attach-required-vars", Title: "Attach required vars", Type: "task", IsRoot: true},
			{ID: "attach-required-vars.step", Title: "Do work for {{target_id}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "attach-required-vars.step", DependsOnID: "attach-required-vars", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"target_id": {Description: "Bead being worked on", Required: true},
			"workspace": {Description: "Workspace path", Required: true},
		},
	}

	_, err = Attach(context.Background(), beadstest.GraphMolecule(store), recipe, parent.ID, AttachOptions{})
	if err == nil {
		t.Fatal("Attach should reject missing required vars")
	}
	errText := err.Error()
	if !strings.Contains(errText, `variable "target_id" is required`) {
		t.Fatalf("Attach error = %q, want missing target_id reported", errText)
	}
	if !strings.Contains(errText, `variable "workspace" is required`) {
		t.Fatalf("Attach error = %q, want missing workspace reported", errText)
	}
	if strings.Contains(errText, "bead title contains unresolved variable(s)") {
		t.Fatalf("Attach error = %q, want consolidated required-var validation instead of title-only failure", errText)
	}
}

func TestInstantiateRejectsResidualTimeoutVars(t *testing.T) {
	makeRecipe := func(stepTimeout string) *formula.Recipe {
		return &formula.Recipe{
			Name: "timeout-vars",
			Steps: []formula.RecipeStep{
				{ID: "timeout-vars", Title: "Root", Type: "molecule", IsRoot: true},
				{
					ID:    "timeout-vars.check",
					Title: "Check",
					Type:  "task",
					Metadata: map[string]string{
						"gc.kind":          "ralph",
						"gc.check_path":    "checks/pass.sh",
						"gc.step_timeout":  stepTimeout,
						"gc.check_timeout": "{{check_timeout}}",
					},
				},
			},
			Deps: []formula.RecipeDep{
				{StepID: "timeout-vars.check", DependsOnID: "timeout-vars", Type: "parent-child"},
			},
			Vars: map[string]*formula.VarDef{
				"check_timeout": {Description: "Check timeout"},
				"step_timeout":  {Description: "Step timeout"},
			},
		}
	}
	recipe := makeRecipe("{step_timeout}")

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(beads.NewMemStore()), recipe, Options{
		Vars: map[string]string{"check_timeout": "30s"},
	})
	if err == nil {
		t.Fatal("Instantiate should reject unresolved single-brace timeout var")
	}
	if !strings.Contains(err.Error(), "gc.step_timeout") || !strings.Contains(err.Error(), "step_timeout") {
		t.Fatalf("Instantiate error = %v, want gc.step_timeout unresolved step_timeout", err)
	}

	gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })

	_, err = Instantiate(context.Background(), beadstest.GraphMolecule(gaStore), recipe, Options{
		Vars: map[string]string{"check_timeout": "30s"},
	})
	if err == nil {
		t.Fatal("graph-apply Instantiate should reject unresolved single-brace timeout var")
	}
	if !strings.Contains(err.Error(), "gc.step_timeout") || !strings.Contains(err.Error(), "step_timeout") {
		t.Fatalf("graph-apply Instantiate error = %v, want gc.step_timeout unresolved step_timeout", err)
	}
}

func TestInstantiateRejectsInvalidSubstitutedTimeoutVars(t *testing.T) {
	makeRecipe := func(metadata map[string]string) *formula.Recipe {
		return &formula.Recipe{
			Name: "timeout-vars",
			Steps: []formula.RecipeStep{
				{ID: "timeout-vars", Title: "Root", Type: "molecule", IsRoot: true},
				{
					ID:       "timeout-vars.check",
					Title:    "Check",
					Type:     "task",
					Metadata: metadata,
				},
			},
			Deps: []formula.RecipeDep{
				{StepID: "timeout-vars.check", DependsOnID: "timeout-vars", Type: "parent-child"},
			},
			Vars: map[string]*formula.VarDef{
				"check_timeout": {Description: "Check timeout"},
				"step_timeout":  {Description: "Step timeout"},
			},
		}
	}

	for _, tc := range []struct {
		name     string
		metadata map[string]string
		vars     map[string]string
		wantKey  string
	}{
		{
			name: "step timeout",
			metadata: map[string]string{
				"gc.kind":          "ralph",
				"gc.check_path":    "checks/pass.sh",
				"gc.step_timeout":  "{{step_timeout}}",
				"gc.check_timeout": "30s",
			},
			vars:    map[string]string{"step_timeout": "bogus"},
			wantKey: "gc.step_timeout",
		},
		{
			name: "check timeout",
			metadata: map[string]string{
				"gc.kind":          "ralph",
				"gc.check_path":    "checks/pass.sh",
				"gc.step_timeout":  "30s",
				"gc.check_timeout": "{{check_timeout}}",
			},
			vars:    map[string]string{"check_timeout": "0s"},
			wantKey: "gc.check_timeout",
		},
		{
			name: "negative timeout",
			metadata: map[string]string{
				"gc.kind":          "ralph",
				"gc.check_path":    "checks/pass.sh",
				"gc.step_timeout":  "{{step_timeout}}",
				"gc.check_timeout": "30s",
			},
			vars:    map[string]string{"step_timeout": "-1s"},
			wantKey: "gc.step_timeout",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(beads.NewMemStore()), makeRecipe(tc.metadata), Options{
				Vars: tc.vars,
			})
			if err == nil {
				t.Fatal("Instantiate should reject substituted timeout")
			}
			if !strings.Contains(err.Error(), tc.wantKey) {
				t.Fatalf("Instantiate error = %v, want %s", err, tc.wantKey)
			}
		})
	}
}

func TestInstantiateFragmentRejectsResidualTitleVars(t *testing.T) {
	fragment := &formula.FragmentRecipe{
		Name: "frag-residual",
		Steps: []formula.RecipeStep{
			{ID: "frag-residual.step-a", Title: "[{{epic}}] Implement: {{feature}}", Type: "task"},
		},
		Vars: map[string]*formula.VarDef{
			"epic":    {Description: "Epic ID"},
			"feature": {Description: "Feature slug"},
		},
	}

	t.Run("sequential path rejects unresolved vars", func(t *testing.T) {
		store := beads.NewMemStore()
		root, err := store.Create(beads.Bead{Title: "root", Type: "molecule"})
		if err != nil {
			t.Fatal(err)
		}

		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(false)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), fragment, FragmentOptions{
			RootID: root.ID,
			Vars:   map[string]string{"epic": "CLOUD-123"},
		})
		if err == nil {
			t.Fatal("InstantiateFragment should reject unresolved {{feature}}")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
	})

	t.Run("graph-apply path rejects unresolved vars", func(t *testing.T) {
		gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		root, err := gaStore.Create(beads.Bead{Title: "root", Type: "molecule"})
		if err != nil {
			t.Fatal(err)
		}

		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(gaStore), fragment, FragmentOptions{
			RootID: root.ID,
			Vars:   map[string]string{"epic": "CLOUD-123"},
		})
		if err == nil {
			t.Fatal("graph-apply InstantiateFragment should reject unresolved {{feature}}")
		}
		if !strings.Contains(err.Error(), "unresolved variable") {
			t.Errorf("unexpected error: %v", err)
		}
	})
}

func TestInstantiateFragmentRejectsResidualRoutingMetadataVars(t *testing.T) {
	fragment := &formula.FragmentRecipe{
		Name: "frag-residual-routing",
		Steps: []formula.RecipeStep{
			{
				ID:    "frag-residual-routing.step-a",
				Title: "Review",
				Type:  "task",
				Metadata: map[string]string{
					beadmeta.RunTargetMetadataKey: "{{review_target}}",
				},
			},
		},
		Vars: map[string]*formula.VarDef{
			"review_target": {Description: "Reviewer role"},
		},
	}

	t.Run("sequential path rejects unresolved routing var", func(t *testing.T) {
		store := beads.NewMemStore()
		root, err := store.Create(beads.Bead{Title: "root", Type: "molecule"})
		if err != nil {
			t.Fatal(err)
		}

		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(false)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), fragment, FragmentOptions{
			RootID: root.ID,
		})
		if err == nil {
			t.Fatal("InstantiateFragment should reject unresolved {{review_target}} in gc.run_target")
		}
		if !strings.Contains(err.Error(), beadmeta.RunTargetMetadataKey) || !strings.Contains(err.Error(), "review_target") {
			t.Errorf("error should mention %s and review_target: %v", beadmeta.RunTargetMetadataKey, err)
		}
	})

	t.Run("graph-apply path rejects unresolved routing var", func(t *testing.T) {
		gaStore := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		root, err := gaStore.Create(beads.Bead{Title: "root", Type: "molecule"})
		if err != nil {
			t.Fatal(err)
		}

		prev := IsGraphApplyEnabled()
		SetGraphApplyEnabled(true)
		t.Cleanup(func() { SetGraphApplyEnabled(prev) })

		_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(gaStore), fragment, FragmentOptions{
			RootID: root.ID,
		})
		if err == nil {
			t.Fatal("graph-apply InstantiateFragment should reject unresolved {{review_target}} in gc.run_target")
		}
		if !strings.Contains(err.Error(), beadmeta.RunTargetMetadataKey) || !strings.Contains(err.Error(), "review_target") {
			t.Errorf("error should mention %s and review_target: %v", beadmeta.RunTargetMetadataKey, err)
		}
	})
}

func TestBuildRecipeApplyPlan_PreserveRootTypeKeepsTaskRoot(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "attempt",
		Steps: []formula.RecipeStep{
			{ID: "attempt", Title: "Attempt", Type: "task", IsRoot: true},
		},
	}

	plan, _, rootKey, err := buildRecipeApplyPlan(recipe, Options{PreserveRootType: true})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	if rootKey != "attempt" {
		t.Fatalf("rootKey = %q, want attempt", rootKey)
	}
	if len(plan.Nodes) != 1 {
		t.Fatalf("len(plan.Nodes) = %d, want 1", len(plan.Nodes))
	}
	if plan.Nodes[0].Type != "task" {
		t.Fatalf("plan root type = %q, want task", plan.Nodes[0].Type)
	}
}

func TestBuildRecipeApplyPlanStampsFormulaHash(t *testing.T) {
	recipe := &formula.Recipe{
		Name:          "mol-hash-check",
		Description:   "Test hash stamping",
		ContentHash:   "abc123def456",
		FormulaSource: "/path/to/mol-hash-check.toml",
		Steps: []formula.RecipeStep{
			{ID: "mol-hash-check", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "mol-hash-check.step-a", Title: "Step A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-hash-check.step-a", DependsOnID: "mol-hash-check", Type: "parent-child"},
		},
	}

	plan, _, rootKey, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	if rootKey != "mol-hash-check" {
		t.Fatalf("rootKey = %q, want mol-hash-check", rootKey)
	}

	root := nodeByKey(plan.Nodes, "mol-hash-check")
	if root == nil {
		t.Fatal("root node missing")
	}
	if got := root.Metadata["gc.formula_hash"]; got != "abc123def456" {
		t.Errorf("gc.formula_hash = %q, want %q", got, "abc123def456")
	}
	if got := root.Metadata["gc.formula_source"]; got != "/path/to/mol-hash-check.toml" {
		t.Errorf("gc.formula_source = %q, want %q", got, "/path/to/mol-hash-check.toml")
	}

	stepA := nodeByKey(plan.Nodes, "mol-hash-check.step-a")
	if stepA == nil {
		t.Fatal("step-a node missing")
	}
	if _, ok := stepA.Metadata["gc.formula_hash"]; ok {
		t.Error("non-root node should not have gc.formula_hash")
	}
}

func TestBuildRecipeApplyPlanNoHashWhenEmpty(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "mol-no-hash",
		Steps: []formula.RecipeStep{
			{ID: "mol-no-hash", Title: "Root", Type: "molecule", IsRoot: true},
		},
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}

	root := nodeByKey(plan.Nodes, "mol-no-hash")
	if root == nil {
		t.Fatal("root node missing")
	}
	if _, ok := root.Metadata["gc.formula_hash"]; ok {
		t.Error("gc.formula_hash should not be set when ContentHash is empty")
	}
}

func TestInstantiateStampsFormulaHash(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name:          "mol-hash-check",
		Description:   "Test hash stamping",
		ContentHash:   "abc123def456",
		FormulaSource: "/path/to/mol-hash-check.toml",
		Steps: []formula.RecipeStep{
			{ID: "mol-hash-check", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "mol-hash-check.step-a", Title: "Step A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-hash-check.step-a", DependsOnID: "mol-hash-check", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}

	if got := root.Metadata["gc.formula_hash"]; got != "abc123def456" {
		t.Errorf("gc.formula_hash = %q, want %q", got, "abc123def456")
	}
	if got := root.Metadata["gc.formula_source"]; got != "/path/to/mol-hash-check.toml" {
		t.Errorf("gc.formula_source = %q, want %q", got, "/path/to/mol-hash-check.toml")
	}

	// Non-root beads should NOT have formula hash metadata
	stepAID := result.IDMapping["mol-hash-check.step-a"]
	stepA, err := store.Get(stepAID)
	if err != nil {
		t.Fatalf("Get step-a: %v", err)
	}
	if _, ok := stepA.Metadata["gc.formula_hash"]; ok {
		t.Error("non-root bead should not have gc.formula_hash")
	}
}

// A root cooked from an extends-based formula must carry the same provenance
// pair as any other root: the child file as gc.formula_source and that file's
// hash as gc.formula_hash.
func TestCookStampsFormulaHashForExtendsFormula(t *testing.T) {
	dir := t.TempDir()
	parentContent := []byte(`formula = "mol-hash-base"

[[steps]]
id = "build"
title = "Build"
type = "task"
`)
	childContent := []byte(`formula = "mol-hash-child"
extends = ["mol-hash-base"]

[[steps]]
id = "ship"
title = "Ship"
type = "task"
needs = ["build"]
`)
	if err := os.WriteFile(filepath.Join(dir, "mol-hash-base.toml"), parentContent, 0o644); err != nil {
		t.Fatalf("write parent: %v", err)
	}
	childPath := filepath.Join(dir, "mol-hash-child.toml")
	if err := os.WriteFile(childPath, childContent, 0o644); err != nil {
		t.Fatalf("write child: %v", err)
	}

	store := beads.NewMemStore()
	result, err := Cook(context.Background(), beadstest.GraphMolecule(store), "mol-hash-child", []string{dir}, Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}

	if got := root.Metadata[beadmeta.FormulaSourceMetadataKey]; got != childPath {
		t.Errorf("%s = %q, want child path %q", beadmeta.FormulaSourceMetadataKey, got, childPath)
	}
	if got, want := root.Metadata[beadmeta.FormulaHashMetadataKey], formula.ContentHash(childContent); got != want {
		t.Errorf("%s = %q, want child file hash %q", beadmeta.FormulaHashMetadataKey, got, want)
	}
}

func TestInstantiateNoHashWhenEmpty(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "mol-no-hash",
		Steps: []formula.RecipeStep{
			{ID: "mol-no-hash", Title: "Root", Type: "molecule", IsRoot: true},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}

	if _, ok := root.Metadata["gc.formula_hash"]; ok {
		t.Error("gc.formula_hash should not be set when ContentHash is empty")
	}
}

func TestInstantiateStampsFormulaVarsOnRoot(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "test-formula",
		Steps: []formula.RecipeStep{
			{ID: "test-formula", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "test-formula.step-a", Title: "Step A: {{problem}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "test-formula.step-a", DependsOnID: "test-formula", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"problem":   {Description: "Problem statement"},
			"linear_id": {Description: "Linear ID"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		Vars: map[string]string{
			"problem":   "SAF-88 API Guidelines",
			"linear_id": "SAF-88",
		},
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if got := root.Metadata["gc.var.problem"]; got != "SAF-88 API Guidelines" {
		t.Errorf("gc.var.problem = %q, want %q", got, "SAF-88 API Guidelines")
	}
	if got := root.Metadata["gc.var.linear_id"]; got != "SAF-88" {
		t.Errorf("gc.var.linear_id = %q, want %q", got, "SAF-88")
	}
}

func TestInstantiateDoesNotStampEmptyVars(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "test-formula",
		Steps: []formula.RecipeStep{
			{ID: "test-formula", Title: "Root", Type: "molecule", IsRoot: true},
		},
		Vars: map[string]*formula.VarDef{
			"problem":   {Description: "Problem statement"},
			"linear_id": {Description: "Linear ID"},
		},
	}

	emptyDefault := ""
	recipe.Vars["linear_id"].Default = &emptyDefault

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{
		Vars: map[string]string{
			"problem": "real problem",
		},
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get root: %v", err)
	}
	if got := root.Metadata["gc.var.problem"]; got != "real problem" {
		t.Errorf("gc.var.problem = %q, want %q", got, "real problem")
	}
	if _, exists := root.Metadata["gc.var.linear_id"]; exists {
		t.Errorf("gc.var.linear_id should not be stamped for empty value")
	}
}

func TestBuildRecipeApplyPlanStampsFormulaVarsOnRoot(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "test-formula",
		Steps: []formula.RecipeStep{
			{ID: "test-formula", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "test-formula.step-a", Title: "Step A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "test-formula.step-a", DependsOnID: "test-formula", Type: "parent-child"},
		},
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{
		Vars: map[string]string{
			"problem":   "SAF-88 API Guidelines",
			"linear_id": "SAF-88",
			"context":   "",
		},
	})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}

	rootNode := plan.Nodes[0]
	if got := rootNode.Metadata["gc.var.problem"]; got != "SAF-88 API Guidelines" {
		t.Errorf("gc.var.problem = %q, want %q", got, "SAF-88 API Guidelines")
	}
	if got := rootNode.Metadata["gc.var.linear_id"]; got != "SAF-88" {
		t.Errorf("gc.var.linear_id = %q, want %q", got, "SAF-88")
	}
	if _, exists := rootNode.Metadata["gc.var.context"]; exists {
		t.Errorf("gc.var.context should not be stamped for empty value")
	}
}

func TestInstantiate_NonRootStepsGetStepType(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "mol-demo",
		Steps: []formula.RecipeStep{
			{ID: "mol-demo", Title: "Root", IsRoot: true},
			// step-a: no explicit type -> "step"
			{ID: "mol-demo.step-a", Title: "Step A"},
			// step-b: explicit "task" (mirrors the compiler's default) -> "step"
			{ID: "mol-demo.step-b", Title: "Step B", Type: "task"},
			// step-c: explicit non-"task" type is preserved
			{ID: "mol-demo.step-c", Title: "Step C", Type: "bug"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-demo.step-a", DependsOnID: "mol-demo", Type: "parent-child"},
			{StepID: "mol-demo.step-b", DependsOnID: "mol-demo", Type: "parent-child"},
			{StepID: "mol-demo.step-c", DependsOnID: "mol-demo", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	cases := map[string]string{
		"mol-demo":        "molecule",
		"mol-demo.step-a": "step",
		"mol-demo.step-b": "step",
		"mol-demo.step-c": "bug",
	}
	for stepID, wantType := range cases {
		beadID := result.IDMapping[stepID]
		b, err := store.Get(beadID)
		if err != nil {
			t.Fatalf("Get(%s): %v", stepID, err)
		}
		if b.Type != wantType {
			t.Errorf("%s.Type = %q, want %q", stepID, b.Type, wantType)
		}
	}
}

// TestInstantiate_StepBeadsExcludedFromReady verifies the end-to-end intent:
// after instantiating a formula, Ready() skips every step bead whose type
// defaulted (#1039). The root is already "molecule" and excluded.
func TestInstantiate_StepBeadsExcludedFromReady(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "mol-demo",
		Steps: []formula.RecipeStep{
			{ID: "mol-demo", Title: "Root", IsRoot: true},
			{ID: "mol-demo.step-a", Title: "Load context"},
			{ID: "mol-demo.step-b", Title: "Run tests"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-demo.step-a", DependsOnID: "mol-demo", Type: "parent-child"},
			{StepID: "mol-demo.step-b", DependsOnID: "mol-demo", Type: "parent-child"},
		},
	}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	// Add a real actionable task alongside the formula to confirm Ready() still
	// returns genuine work.
	if _, err := store.Create(beads.Bead{Title: "real work", Type: "task"}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	if len(ready) != 1 {
		titles := make([]string, 0, len(ready))
		for _, b := range ready {
			titles = append(titles, b.Title+"/"+b.Type)
		}
		t.Fatalf("Ready() returned %d beads, want 1 (only the real task); got %v", len(ready), titles)
	}
	if ready[0].Title != "real work" || ready[0].Type != "task" {
		t.Errorf("Ready()[0] = %q/%q, want %q/%q", ready[0].Title, ready[0].Type, "real work", "task")
	}
}

// TestBuildRecipeApplyPlan_NonRootStepsGetStepType mirrors
// TestInstantiate_NonRootStepsGetStepType for the graph-apply plan path.
func TestBuildRecipeApplyPlan_NonRootStepsGetStepType(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "mol-demo",
		Steps: []formula.RecipeStep{
			{ID: "mol-demo", Title: "Root", IsRoot: true},
			{ID: "mol-demo.step-a", Title: "Step A"},
			{ID: "mol-demo.step-b", Title: "Step B", Type: "task"},
			{ID: "mol-demo.step-c", Title: "Step C", Type: "bug"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-demo.step-a", DependsOnID: "mol-demo", Type: "parent-child"},
			{StepID: "mol-demo.step-b", DependsOnID: "mol-demo", Type: "parent-child"},
			{StepID: "mol-demo.step-c", DependsOnID: "mol-demo", Type: "parent-child"},
		},
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}

	typesByKey := make(map[string]string, len(plan.Nodes))
	for _, n := range plan.Nodes {
		typesByKey[n.Key] = n.Type
	}
	cases := map[string]string{
		"mol-demo":        "molecule",
		"mol-demo.step-a": "step",
		"mol-demo.step-b": "step",
		"mol-demo.step-c": "bug",
	}
	for key, wantType := range cases {
		if got := typesByKey[key]; got != wantType {
			t.Errorf("plan node %q Type = %q, want %q", key, got, wantType)
		}
	}
}

// TestInstantiate_GraphWorkflowSkipsStepCoercion verifies that non-root
// steps of a graph.v2 workflow (recipe.Steps[0] marked with
// gc.kind=workflow) retain their original type rather than being
// coerced to "step". Graph workflows use step beads as independently
// claimable actionable work; coercing them would hide real work from
// `bd ready` and stall the workflow (#1039 regression guard).
func TestInstantiate_GraphWorkflowSkipsStepCoercion(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{
				ID: "wf", Title: "Workflow root", Type: "task", IsRoot: true,
				Metadata: map[string]string{"gc.kind": "workflow"},
			},
			{ID: "wf.body", Title: "Body work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	body, err := store.Get(result.IDMapping["wf.body"])
	if err != nil {
		t.Fatalf("Get(body): %v", err)
	}
	if body.Type != "task" {
		t.Errorf("graph-workflow step.Type = %q, want %q (must stay actionable)", body.Type, "task")
	}
}

func TestBuildRecipeApplyPlan_GraphWorkflowSkipsStepCoercion(t *testing.T) {
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{
				ID: "wf", Title: "Workflow root", Type: "task", IsRoot: true,
				Metadata: map[string]string{"gc.kind": "workflow"},
			},
			{ID: "wf.body", Title: "Body work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
		},
	}

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	for _, n := range plan.Nodes {
		if n.Key == "wf.body" && n.Type != "task" {
			t.Errorf("graph-workflow node.Type = %q, want %q (must stay actionable)", n.Type, "task")
		}
	}
}

func TestInstantiate_GraphAttemptRecipeSkipsStepCoercion(t *testing.T) {
	store := beads.NewMemStore()
	recipe := graphAttemptRecipeForStepTypeTest()

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	body, err := store.Get(result.IDMapping["wf.review.iteration.1.body"])
	if err != nil {
		t.Fatalf("Get(body): %v", err)
	}
	if body.Type != "task" {
		t.Errorf("graph-attempt child Type = %q, want %q (must stay actionable)", body.Type, "task")
	}
}

func TestBuildRecipeApplyPlan_GraphAttemptRecipeSkipsStepCoercion(t *testing.T) {
	recipe := graphAttemptRecipeForStepTypeTest()

	plan, _, _, err := buildRecipeApplyPlan(recipe, Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	for _, n := range plan.Nodes {
		if n.Key == "wf.review.iteration.1.body" && n.Type != "task" {
			t.Errorf("graph-attempt child node Type = %q, want %q (must stay actionable)", n.Type, "task")
		}
	}
}

func graphAttemptRecipeForStepTypeTest() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf.review.iteration.1",
		Steps: []formula.RecipeStep{
			{
				ID:     "wf.review.iteration.1",
				Title:  "Review iteration",
				Type:   "task",
				IsRoot: true,
				Metadata: map[string]string{
					"gc.kind":     "scope",
					"gc.attempt":  "1",
					"gc.step_ref": "wf.review.iteration.1",
				},
			},
			{
				ID:    "wf.review.iteration.1.body",
				Title: "Body work",
				Type:  "task",
				Metadata: map[string]string{
					"gc.scope_ref": "wf.review.iteration.1",
					"gc.step_ref":  "wf.review.iteration.1.body",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{
				StepID:      "wf.review.iteration.1",
				DependsOnID: "wf.review.iteration.1.body",
				Type:        "blocks",
			},
		},
	}
}

func TestNonRootStepBeadType(t *testing.T) {
	cases := []struct {
		name        string
		currentType string
		want        string
	}{
		{"task becomes step", "task", "step"},
		{"explicit bug stays bug", "bug", "bug"},
		{"epic stays epic", "epic", "epic"},
		{"gate from deferBeadRouting stays gate", "gate", "gate"},
		{"empty stays empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := nonRootStepBeadType(tc.currentType); got != tc.want {
				t.Errorf("nonRootStepBeadType(%q) = %q, want %q", tc.currentType, got, tc.want)
			}
		})
	}
}

// TestInstantiate_DeferredStepsStayGate verifies that deferBeadRouting's
// "gate" type is preserved for deferred non-root steps in non-graph
// workflows and is not coerced to "step" by the #1039 non-root type coercion.
func TestInstantiate_DeferredStepsStayGate(t *testing.T) {
	store := beads.NewMemStore()
	recipe := &formula.Recipe{
		Name: "mol-demo",
		Steps: []formula.RecipeStep{
			{ID: "mol-demo", Title: "Root", IsRoot: true},
			{ID: "mol-demo.step", Title: "Step", Assignee: "worker"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "mol-demo.step", DependsOnID: "mol-demo", Type: "parent-child"},
		},
	}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{DeferAssignees: true})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	stepID := result.IDMapping["mol-demo.step"]
	b, err := store.Get(stepID)
	if err != nil {
		t.Fatalf("Get(step): %v", err)
	}
	if b.Type != "gate" {
		t.Errorf("deferred step.Type = %q, want %q", b.Type, "gate")
	}
}

// TestInstantiateRefusesASessionStep (mc-okw9n): a step whose bead would be
// a session row (type session, or the gc:session label a variable
// substitutes in) is refused at instantiation, on the sequential path and
// the graph-apply path, and nothing is created; compile refuses the
// literal marks.
func TestInstantiateRefusesASessionStep(t *testing.T) {
	for _, graph := range []bool{false, true} {
		gcSession := "gc:session"
		for _, c := range []struct {
			name string
			step formula.RecipeStep
			vars map[string]string          // runtime vars
			defs map[string]*formula.VarDef // the formula's, with defaults
			want string
		}{
			{"type session", formula.RecipeStep{ID: "f.s", Title: "S", Type: "session"}, nil, nil, "session row"},
			{"a substituted gc:session label", formula.RecipeStep{ID: "f.s", Title: "S", Type: "task", Labels: []string{"{{lbl}}"}}, map[string]string{"lbl": "gc:session"}, nil, "session row"},
			{"a gc:session label by a var's default (M05)", formula.RecipeStep{ID: "f.s", Title: "S", Type: "task", Labels: []string{"{{lbl}}"}}, nil, map[string]*formula.VarDef{"lbl": {Default: &gcSession}}, "session row"},
			{"type startup-health-episode (mc-lp7zb)", formula.RecipeStep{ID: "f.s", Title: "S", Type: "startup-health-episode"}, nil, nil, "startup-health episode"},
			{"type convergence (architecture B)", formula.RecipeStep{ID: "f.s", Title: "S", Type: "Convergence"}, nil, nil, "controller-owned"},
			{"a ' GC:Session ' label (architecture B)", formula.RecipeStep{ID: "f.s", Title: "S", Type: "task", Labels: []string{" GC:Session "}}, nil, nil, "controller-owned"},
			{"a forged order run root (the #7766 review)", formula.RecipeStep{ID: "f.s", Title: "S", Type: "task", Labels: []string{"order-run:digest"}, Metadata: map[string]string{"gc.kind": "wisp"}}, nil, nil, "coordination row"},
			{"a substituted gc:wait label", formula.RecipeStep{ID: "f.s", Title: "S", Type: "task", Labels: []string{"{{lbl}}"}}, map[string]string{"lbl": "gc:wait"}, nil, "coordination row"},
			{"type message", formula.RecipeStep{ID: "f.s", Title: "S", Type: "Message"}, nil, nil, "coordination row"},
		} {
			prev := IsGraphApplyEnabled()
			SetGraphApplyEnabled(graph)
			store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
			recipe := &formula.Recipe{
				Name:  "f",
				Steps: []formula.RecipeStep{{ID: "f", Title: "F", Type: "task", IsRoot: true}, c.step},
				Deps:  []formula.RecipeDep{{StepID: "f.s", DependsOnID: "f", Type: "parent-child"}},
				Vars:  c.defs,
			}
			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{Vars: c.vars})
			SetGraphApplyEnabled(prev)
			all, _ := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
			if err == nil || !strings.Contains(err.Error(), c.want) || len(all) != 0 {
				t.Fatalf("graph %v, %s: Instantiate = %v, beads %d; want refused (%s) with nothing created", graph, c.name, err, len(all), c.want)
			}
		}
	}
}

// TestInstantiateFragmentRefusesASessionStep (mc-okw9n): a fragment whose
// step would make a session row is refused before anything is written onto
// its workflow.
func TestInstantiateFragmentRefusesASessionStep(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Title: "wf", Type: "task", Metadata: map[string]string{"gc.kind": "workflow"}})
	if err != nil {
		t.Fatal(err)
	}
	recipe := &formula.FragmentRecipe{Name: "frag", Steps: []formula.RecipeStep{{ID: "frag.s", Title: "S", Type: "task", Labels: []string{"gc:session"}}}, Entries: []string{"frag.s"}, Sinks: []string{"frag.s"}}
	_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID})
	all, _ := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err == nil || !strings.Contains(err.Error(), "session row") || len(all) != 1 {
		t.Fatalf("InstantiateFragment = %v, beads %d; want refused with only the root", err, len(all))
	}
}

// TestCookStampsDeclaredGateType pins that the type a formula declares on a
// [steps.gate] reaches the synthesized gate bead as gc.gate_type metadata.
// gc's stores have no gate-condition column, so without the stamp no reader
// (such as the core human-gate notify and re-nudge orders) can tell a human
// gate from a timer gate. The stamp must survive every instantiation path:
// v1 and graph.v2 formulas, with graph-apply on and off.
func TestCookStampsDeclaredGateType(t *testing.T) {
	formulatest.EnableV2ForTest(t)

	const steps = `
[[steps]]
id = "approve"
title = "Approve"
[steps.gate]
type = "human"
id = "approval"

[[steps]]
id = "wait"
title = "Wait"
[steps.gate]
type = "timer"
timeout = "1h"

[[steps]]
id = "untyped"
title = "Untyped"
[steps.gate]
id = "bare"

[[steps]]
id = "plain"
title = "Plain"
`
	formulas := map[string]string{
		"gate-type-v1": `
formula = "gate-type-v1"
`,
		"gate-type-v2": `
formula = "gate-type-v2"
version = 2
contract = "graph.v2"
`,
	}

	for name, header := range formulas {
		for _, graphApply := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/graphApply=%t", name, graphApply), func(t *testing.T) {
				prev := IsGraphApplyEnabled()
				SetGraphApplyEnabled(graphApply)
				t.Cleanup(func() { SetGraphApplyEnabled(prev) })

				dir := t.TempDir()
				if err := os.WriteFile(filepath.Join(dir, name+".toml"), []byte(header+steps), 0o644); err != nil {
					t.Fatalf("writing formula: %v", err)
				}
				// A plain MemStore lacks GraphApplyStore, so Instantiate would
				// silently take the sequential path; the spy forces the
				// graph-apply path and captures the plan it submits.
				var store beads.Store = beads.NewMemStore()
				spy := &graphApplySpyStore{MemStore: beads.NewMemStore()}
				if graphApply {
					store = spy
				}
				result, err := Cook(context.Background(), beadstest.GraphMolecule(store), name, []string{dir}, Options{})
				if err != nil {
					t.Fatalf("Cook: %v", err)
				}
				planMetadata := map[string]map[string]string{}
				if graphApply {
					if spy.calls != 1 || spy.plan == nil {
						t.Fatalf("ApplyGraphPlan calls = %d, want 1 (graph-apply path not taken)", spy.calls)
					}
					for _, node := range spy.plan.Nodes {
						planMetadata[node.Key] = node.Metadata
					}
				}

				wantGateType := map[string]string{
					name + ".gate-approve": "human",
					name + ".gate-wait":    "timer",
					name + ".gate-untyped": "",
					name + ".approve":      "",
					name + ".wait":         "",
					name + ".plain":        "",
				}
				for stepID, want := range wantGateType {
					beadID, ok := result.IDMapping[stepID]
					if !ok {
						t.Fatalf("IDMapping has no %q; mapping=%v", stepID, result.IDMapping)
					}
					var metadata map[string]string
					if graphApply {
						metadata, ok = planMetadata[stepID]
						if !ok {
							t.Fatalf("graph-apply plan has no node %q", stepID)
						}
					} else {
						b, err := store.Get(beadID)
						if err != nil {
							t.Fatalf("Get %s (%s): %v", stepID, beadID, err)
						}
						metadata = b.Metadata
					}
					got, present := metadata[beadmeta.GateTypeMetadataKey]
					if want == "" {
						if present {
							t.Errorf("%s: %s = %q, want no key", stepID, beadmeta.GateTypeMetadataKey, got)
						}
						continue
					}
					if got != want {
						t.Errorf("%s: %s = %q, want %q", stepID, beadmeta.GateTypeMetadataKey, got, want)
					}
				}
			})
		}
	}
}

func TestInstantiateResolvesDefaultReferencingSuppliedVar(t *testing.T) {
	store := beads.NewMemStore()
	def := "{{rig_name}}/reviewer"
	recipe := &formula.Recipe{
		Name: "nested-default",
		Steps: []formula.RecipeStep{
			{ID: "nested-default", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "nested-default.step", Title: "Review by {{reviewer}}", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "nested-default.step", DependsOnID: "nested-default", Type: "parent-child"},
		},
		Vars: map[string]*formula.VarDef{
			"reviewer": {Default: &def},
		},
	}
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{Vars: map[string]string{"rig_name": "r1"}})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	step, err := store.Get(result.IDMapping["nested-default.step"])
	if err != nil {
		t.Fatalf("Get step: %v", err)
	}
	if step.Title != "Review by r1/reviewer" {
		t.Fatalf("title = %q, want %q", step.Title, "Review by r1/reviewer")
	}
}

// errInjectedActivation and errInjectedStamp are the faults mintFaultStore
// injects into a mint's activation and failure-stamp writes.
var (
	errInjectedActivation = errors.New("injected activation conflict")
	errInjectedStamp      = errors.New("injected stamp conflict")
)

// stampAlways refuses every failure-stamp attempt on a bead.
const stampAlways = -1

// mintFaultStore injects the correlated faults a failed mint meets on its
// hottest rows. It fails the first activation Update (the one clearing the
// instantiation fence) of the bead created at activationIndex, refuses
// SetMetadataBatch per creation index, and logs every SetMetadataBatch target
// in order. Embedding the interface promotes no graph-apply capability, so
// Instantiate takes the fenced sequential path.
type mintFaultStore struct {
	beads.Store
	created []string

	activationIndex int // index into created; -1 disables the activation fault
	activationFired bool

	stampRefusals map[int]int   // creation index -> refusals, or stampAlways
	stampFault    error         // wrapped by every refusal; errInjectedStamp when nil
	stampFaults   map[int]error // per-creation-index override of stampFault
	stampPartial  bool          // a refused stamp first writes molecule_failed alone
	refused       map[string]int
	stampCalls    []string
}

func newMintFaultStore(inner beads.Store) *mintFaultStore {
	return &mintFaultStore{
		Store:           inner,
		activationIndex: -1,
		stampRefusals:   map[int]int{},
		refused:         map[string]int{},
	}
}

func (s *mintFaultStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.Store.Create(b)
	if err == nil {
		s.created = append(s.created, created.ID)
	}
	return created, err
}

func (s *mintFaultStore) indexOf(id string) int {
	for i, createdID := range s.created {
		if createdID == id {
			return i
		}
	}
	return -1
}

func (s *mintFaultStore) Update(id string, opts beads.UpdateOpts) error {
	if !s.activationFired && s.activationIndex >= 0 && s.indexOf(id) == s.activationIndex {
		if v, ok := opts.Metadata[InstantiatingMetadataKey]; ok && v == "" {
			s.activationFired = true
			return fmt.Errorf("%w on %s", errInjectedActivation, id)
		}
	}
	return s.Store.Update(id, opts)
}

func (s *mintFaultStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.stampCalls = append(s.stampCalls, id)
	if limit, ok := s.stampRefusals[s.indexOf(id)]; ok && (limit == stampAlways || s.refused[id] < limit) {
		s.refused[id]++
		if s.stampPartial {
			if err := s.Store.SetMetadataBatch(id, map[string]string{beadmeta.MoleculeFailedMetadataKey: kvs[beadmeta.MoleculeFailedMetadataKey]}); err != nil {
				return err
			}
		}
		fault := s.stampFault
		if f, ok := s.stampFaults[s.indexOf(id)]; ok {
			fault = f
		}
		if fault == nil {
			fault = errInjectedStamp
		}
		return fmt.Errorf("%w on %s", fault, id)
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

// twoStepGraphWorkflow is a fenced graph workflow: root "wf" and its child
// "wf.body".
func twoStepGraphWorkflow() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.body", Title: "Body", Type: "task", Metadata: map[string]string{"gc.kind": "scope"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
		},
	}
}

func assertStampedAndUnfenced(t *testing.T, store beads.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || b.Metadata[InstantiatingMetadataKey] != "" {
			t.Errorf("bead %s: molecule_failed=%q %s=%q; want stamped and un-fenced",
				id, b.Metadata[beadmeta.MoleculeFailedMetadataKey], InstantiatingMetadataKey, b.Metadata[InstantiatingMetadataKey])
		}
	}
}

func assertStampCalls(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("stamp calls = %v, want %v", got, want)
	}
}

// A mint that fails on its root's activation stamps the root even when the
// root's first stamp meets the same transient fault: the refused stamp is
// retried after every other bead.
func TestInstantiateFailureStampsTheRootWhoseActivationFailed(t *testing.T) {
	cases := []struct {
		name    string
		recipe  *formula.Recipe
		partial bool
	}{
		{name: "two-step", recipe: twoStepGraphWorkflow()},
		{name: "partial first stamp", recipe: twoStepGraphWorkflow(), partial: true},
		{name: "root only", recipe: &formula.Recipe{
			Name:  "wf",
			Steps: []formula.RecipeStep{{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}}},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMintFaultStore(beads.NewMemStore())
			store.activationIndex = 0
			store.stampRefusals[0] = 1
			store.stampPartial = tc.partial

			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), tc.recipe, Options{})
			if !store.activationFired {
				t.Fatalf("root activation fault never fired (err=%v); the mint took another path", err)
			}
			root := store.created[0]
			if got := store.refused[root]; got != 1 {
				t.Fatalf("root stamp refused %d times, want 1", got)
			}
			if !errors.Is(err, errInjectedActivation) {
				t.Fatalf("err = %v, want the activation fault", err)
			}
			if want := fmt.Sprintf(`activating graph step "wf": %v on %s`, errInjectedActivation, root); err.Error() != want {
				t.Fatalf("err = %q, want %q", err.Error(), want)
			}
			want := append(append([]string{}, store.created...), root)
			assertStampCalls(t, store.stampCalls, want...)
			assertStampedAndUnfenced(t, store, store.created...)
		})
	}
}

// A mint whose root stamp is refused on both attempts still stamps the body,
// and its error names the root it could not confirm without carrying the
// stamp fault: neither its typed identity nor its text, which the controller
// would classify as if the mint itself had failed that way.
func TestInstantiateFailureNamesTheBeadsItCouldNotMark(t *testing.T) {
	cases := []struct {
		name  string
		fault error
	}{
		{name: "stamp conflict", fault: errInjectedStamp},
		{name: "not found", fault: beads.ErrNotFound},
		{name: "deadline", fault: context.DeadlineExceeded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMintFaultStore(beads.NewMemStore())
			store.activationIndex = 0
			store.stampRefusals[0] = stampAlways
			store.stampFault = tc.fault

			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), twoStepGraphWorkflow(), Options{})
			if !store.activationFired {
				t.Fatalf("root activation fault never fired (err=%v); the mint took another path", err)
			}
			root, body := store.created[0], store.created[1]
			if got := store.refused[root]; got != 2 {
				t.Fatalf("root stamp refused %d times, want 2", got)
			}
			assertStampCalls(t, store.stampCalls, root, body, root)
			assertStampedAndUnfenced(t, store, body)
			if !errors.Is(err, errInjectedActivation) {
				t.Fatalf("err = %v, want it to wrap the activation fault", err)
			}
			if errors.Is(err, tc.fault) {
				t.Fatalf("err = %v wraps the stamp fault; the mint cause must keep the error's identity", err)
			}
			if strings.Contains(err.Error(), tc.fault.Error()) {
				t.Fatalf("err = %q carries the stamp fault's text %q; only the cause may speak for the mint", err.Error(), tc.fault.Error())
			}
			suffix := fmt.Sprintf("(failure stamp not confirmed on %s)", root)
			if !strings.HasSuffix(err.Error(), suffix) {
				t.Fatalf("err = %q, want suffix %q", err.Error(), suffix)
			}
			want := fmt.Sprintf(`activating graph step "wf": %v on %s %s`, errInjectedActivation, root, suffix)
			if err.Error() != want {
				t.Fatalf("err = %q, want %q", err.Error(), want)
			}
		})
	}
}

// markFailedReporting retries each refused stamp once after the rest and
// reports every bead whose retry was refused too, not only the first.
func TestMarkFailedReportingRetriesOnceAndJoinsEveryFailure(t *testing.T) {
	errB2 := errors.New("b2 stamp conflict")
	store := newMintFaultStore(beads.NewMemStore())
	store.stampRefusals = map[int]int{0: 1, 1: stampAlways, 2: stampAlways}
	store.stampFaults = map[int]error{1: errB2, 2: beads.ErrNotFound}
	for _, title := range []string{"b1", "b2", "b3"} {
		if _, err := store.Create(beads.Bead{Title: title, Type: "task", Metadata: map[string]string{InstantiatingMetadataKey: "true"}}); err != nil {
			t.Fatalf("Create(%s): %v", title, err)
		}
	}
	b1, b2, b3 := store.created[0], store.created[1], store.created[2]

	err := markFailedReporting(beadstest.GraphMolecule(store), store.created)

	assertStampCalls(t, store.stampCalls, b1, b2, b3, b1, b2, b3)
	assertStampedAndUnfenced(t, store, b1)
	if err == nil {
		t.Fatal("markFailedReporting = nil, want the b2 and b3 stamp failures")
	}
	if strings.Contains(err.Error(), "marking "+b1+" ") {
		t.Fatalf("err = %q names %s, whose retried stamp landed", err.Error(), b1)
	}
	for _, id := range []string{b2, b3} {
		if !strings.Contains(err.Error(), "marking "+id+" molecule_failed") {
			t.Fatalf("err = %q, want it to name %s", err.Error(), id)
		}
	}
	if !errors.Is(err, errB2) || !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("err = %v, want errors.Is both stamp faults", err)
	}
}

// A fragment whose dep wiring fails names the created bead whose failure
// stamp was refused on both attempts and still stamps the rest.
func TestInstantiateFragmentFailureNamesTheBeadsItCouldNotMark(t *testing.T) {
	base := beads.NewMemStore()
	root, err := base.Create(beads.Bead{Title: "Workflow root", Type: "task", Metadata: map[string]string{"gc.kind": "workflow"}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	store := newMintFaultStore(&errDepStore{Store: base})
	store.stampRefusals[0] = stampAlways
	recipe := &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.b", Title: "B", Type: "task"},
			{ID: "frag.a", Title: "A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.b", DependsOnID: "frag.a", Type: "blocks"},
		},
	}

	_, err = InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe, FragmentOptions{RootID: root.ID})
	if len(store.created) != 2 {
		t.Fatalf("created %d fragment beads, want 2 (err=%v)", len(store.created), err)
	}
	refused, other := store.created[0], store.created[1]
	if got := store.refused[refused]; got != 2 {
		t.Fatalf("stamp on %s refused %d times, want 2", refused, got)
	}
	assertStampCalls(t, store.stampCalls, refused, other, refused)
	assertStampedAndUnfenced(t, store, other)
	if err == nil {
		t.Fatal("InstantiateFragment succeeded; want the dep wiring failure")
	}
	want := fmt.Sprintf("wiring fragment dep frag.b->frag.a: injected dep failure (failure stamp not confirmed on %s)", refused)
	if err.Error() != want {
		t.Fatalf("err = %q, want %q", err.Error(), want)
	}
	if errors.Is(err, errInjectedStamp) {
		t.Fatalf("err = %v wraps the stamp fault; the wiring error must keep the error's identity", err)
	}
}

// A failed mint whose stamps all land, on the first attempt or on the retry,
// returns the site's cause unchanged and retries only the refused stamps.
func TestInstantiateFailureStampsEachBeadOnceWhenStampsLand(t *testing.T) {
	createFail := &formula.Recipe{
		Name: "fail-test",
		Steps: []formula.RecipeStep{
			{ID: "fail-test", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "fail-test.step", Title: "Step", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "fail-test.step", DependsOnID: "fail-test", Type: "parent-child"},
		},
	}
	depFail := &formula.Recipe{
		Name: "dep-fail",
		Steps: []formula.RecipeStep{
			{ID: "dep-fail", Title: "Root", Type: "molecule", IsRoot: true},
			{ID: "dep-fail.b", Title: "B", Type: "task"},
			{ID: "dep-fail.a", Title: "A", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "dep-fail.b", DependsOnID: "dep-fail", Type: "parent-child"},
			{StepID: "dep-fail.a", DependsOnID: "dep-fail", Type: "parent-child"},
			{StepID: "dep-fail.b", DependsOnID: "dep-fail.a", Type: "blocks"},
		},
	}
	cases := []struct {
		name            string
		inner           func(beads.Store) beads.Store
		recipe          *formula.Recipe
		activationIndex int
		stampRefusals   map[int]int
		wantErr         func(created []string) string
		wantCalls       func(created []string) []string
	}{
		{
			name:    "create failure",
			inner:   func(s beads.Store) beads.Store { return &errStore{Store: s, failOnCreate: 2} },
			recipe:  createFail,
			wantErr: func([]string) string { return `creating bead for step "fail-test.step": injected create failure` },
		},
		{
			name:    "dep failure",
			inner:   func(s beads.Store) beads.Store { return &errDepStore{Store: s} },
			recipe:  depFail,
			wantErr: func([]string) string { return "wiring dep dep-fail.b->dep-fail: injected dep failure" },
		},
		{
			name:          "dep failure with a stamp refused once",
			inner:         func(s beads.Store) beads.Store { return &errDepStore{Store: s} },
			recipe:        depFail,
			stampRefusals: map[int]int{0: 1},
			wantErr:       func([]string) string { return "wiring dep dep-fail.b->dep-fail: injected dep failure" },
			wantCalls:     func(c []string) []string { return append(append([]string{}, c...), c[0]) },
		},
		{
			name:            "later bead activation with its stamp refused once",
			inner:           func(s beads.Store) beads.Store { return s },
			recipe:          twoStepGraphWorkflow(),
			activationIndex: 1,
			stampRefusals:   map[int]int{1: 1},
			wantErr: func(c []string) string {
				return fmt.Sprintf(`activating graph step "wf.body": %v on %s`, errInjectedActivation, c[1])
			},
			wantCalls: func(c []string) []string { return append(append([]string{}, c...), c[1]) },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newMintFaultStore(tc.inner(beads.NewMemStore()))
			if tc.activationIndex > 0 {
				store.activationIndex = tc.activationIndex
			}
			if tc.stampRefusals != nil {
				store.stampRefusals = tc.stampRefusals
			}

			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), tc.recipe, Options{})
			if tc.activationIndex > 0 && !store.activationFired {
				t.Fatalf("activation fault never fired (err=%v); the mint took another path", err)
			}
			if err == nil {
				t.Fatal("Instantiate succeeded; want the injected failure")
			}
			if want := tc.wantErr(store.created); err.Error() != want {
				t.Fatalf("err = %q, want the cause unchanged %q", err.Error(), want)
			}
			wantCalls := store.created
			if tc.wantCalls != nil {
				wantCalls = tc.wantCalls(store.created)
			}
			assertStampCalls(t, store.stampCalls, wantCalls...)
			assertStampedAndUnfenced(t, store, store.created...)
		})
	}
}

const testRootMetaKey = "gc.test_root_meta"

func rootMetadataRecipe(rootOnly bool) *formula.Recipe {
	return &formula.Recipe{
		Name:     "wf",
		RootOnly: rootOnly,
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.step", Title: "Work", Type: "task"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.step", DependsOnID: "wf", Type: "parent-child"},
		},
	}
}

func withGraphApply(t *testing.T, enabled bool) {
	t.Helper()
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(enabled)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
}

// RootMetadata lands on the root only, through the per-bead create path.
func TestInstantiateRootMetadataStampsRootOnly(t *testing.T) {
	withGraphApply(t, false)
	store := beads.NewMemStore()
	rootMeta := map[string]string{testRootMetaKey: "alice"}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), rootMetadataRecipe(false), Options{RootMetadata: rootMeta})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if got := root.Metadata[testRootMetaKey]; got != "alice" {
		t.Fatalf("root %s = %q, want alice", testRootMetaKey, got)
	}
	step, err := store.Get(result.IDMapping["wf.step"])
	if err != nil {
		t.Fatalf("get step: %v", err)
	}
	if got, ok := step.Metadata[testRootMetaKey]; ok {
		t.Fatalf("step carries root metadata %q; RootMetadata must stay on the root", got)
	}
	if len(rootMeta) != 1 {
		t.Fatalf("Instantiate mutated the caller's RootMetadata: %v", rootMeta)
	}
}

// The graph-apply batch path builds the root node on its own; RootMetadata
// must reach it there too.
func TestInstantiateRootMetadataStampsRootOnlyViaGraphApply(t *testing.T) {
	withGraphApply(t, true)
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), rootMetadataRecipe(false), Options{
		RootMetadata: map[string]string{testRootMetaKey: "alice"},
	}); err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.plan == nil {
		t.Fatal("ApplyGraphPlan was not called")
	}
	for _, node := range store.plan.Nodes {
		got, ok := node.Metadata[testRootMetaKey]
		switch node.Key {
		case "wf":
			if got != "alice" {
				t.Fatalf("root node %s = %q, want alice", testRootMetaKey, got)
			}
		default:
			if ok {
				t.Fatalf("node %s carries root metadata %q; RootMetadata must stay on the root", node.Key, got)
			}
		}
	}
}

// An attached root-only wisp (sling --on) is created under its source bead;
// its root is the one RootMetadata stamps, in either create path.
func TestInstantiateRootMetadataStampsAttachedRootOnlyWisp(t *testing.T) {
	for _, graphApply := range []bool{false, true} {
		withGraphApply(t, graphApply)
		store := &graphApplySpyStore{MemStore: beads.NewMemStore()}
		source, err := store.Create(beads.Bead{Title: "Source", Type: "task"})
		if err != nil {
			t.Fatalf("create source: %v", err)
		}
		result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), rootMetadataRecipe(true), Options{
			ParentID:     source.ID,
			RootMetadata: map[string]string{testRootMetaKey: "alice"},
		})
		if err != nil {
			t.Fatalf("graphApply=%v Instantiate: %v", graphApply, err)
		}
		if graphApply {
			if store.plan == nil || len(store.plan.Nodes) != 1 {
				t.Fatalf("graphApply plan = %+v, want the single root node", store.plan)
			}
			if got := store.plan.Nodes[0].Metadata[testRootMetaKey]; got != "alice" {
				t.Fatalf("graph-apply root %s = %q, want alice", testRootMetaKey, got)
			}
			continue
		}
		root, err := store.Get(result.RootID)
		if err != nil {
			t.Fatalf("get root: %v", err)
		}
		if got := root.Metadata[testRootMetaKey]; got != "alice" {
			t.Fatalf("root %s = %q, want alice", testRootMetaKey, got)
		}
	}
}

// No RootMetadata leaves the root exactly as before.
func TestInstantiateWithoutRootMetadataStampsNothing(t *testing.T) {
	withGraphApply(t, false)
	store := beads.NewMemStore()
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), rootMetadataRecipe(false), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("get root: %v", err)
	}
	if got, ok := root.Metadata[testRootMetaKey]; ok {
		t.Fatalf("root carries %s=%q without RootMetadata", testRootMetaKey, got)
	}
}

// --- A graph apply the store's backend refuses as unsupported ---

// cellBatchApplyRefusal is the error BdStore.ApplyGraphPlan returns in a
// `bd connect` workspace whose server does not advertise issues.batchApply, as
// a hosted server with no atomic multi-record write does not. bd refuses before it dials, so
// nothing was written.
func cellBatchApplyRefusal() error {
	return fmt.Errorf("bd create --graph: %w: %w", beads.ErrGraphApplyUnsupported,
		errors.New(`exit status 1: graph create: bd serve at https://hosted.example (bd_version 1.4.0-rc.4) does not advertise capability "issues.batchApply", which applyBatch requires`))
}

// cellStore is a store whose graph apply its backend refuses, the way a
// hosted server without an atomic multi-record write refuses issues.batchApply, with injectable faults on the
// one-at-a-time writes the fallback uses and on the deletes its rollback uses.
type cellStore struct {
	*beads.MemStore
	applyCalls int

	failCreateAt int // 1-based Create call that fails; 0 never
	creates      int
	failDepAdd   bool
	failUpdate   bool  // fails every Update that sets an assignee
	failDelete   bool  // every Delete fails with deleteErr, or an injected failure
	deleteErr    error // the error a failing Delete returns
	keepOnDelete bool  // a Delete reports ErrNotFound but leaves the bead
	failClose    bool  // every CloseAll fails before closing anything
	strictDeps   bool  // DepAdd refuses an edge the store already holds, as a strict backend does
	// claimBeforeCreate claims (in_progress, assignee "rig/worker") the bead of
	// the given 1-based Create call just before the next Create, as a worker
	// that picked it up mid-instantiation would.
	claimBeforeCreate int

	createdIDs []string
	deletes    []string
}

func (s *cellStore) ApplyGraphPlan(context.Context, *beads.GraphApplyPlan) (*beads.GraphApplyResult, error) {
	s.applyCalls++
	return nil, cellBatchApplyRefusal()
}

func (s *cellStore) Create(b beads.Bead) (beads.Bead, error) {
	s.creates++
	if s.claimBeforeCreate > 0 && s.creates == s.claimBeforeCreate+1 {
		status, assignee := "in_progress", "rig/worker"
		if err := s.MemStore.Update(s.createdIDs[s.claimBeforeCreate-1], beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
			return beads.Bead{}, err
		}
	}
	if s.creates == s.failCreateAt {
		return beads.Bead{}, errors.New("injected create failure")
	}
	created, err := s.MemStore.Create(b)
	if err == nil {
		s.createdIDs = append(s.createdIDs, created.ID)
	}
	return created, err
}

func (s *cellStore) DepAdd(issueID, dependsOnID, depType string) error {
	if s.failDepAdd {
		return errors.New("injected dep failure")
	}
	if s.strictDeps {
		deps, err := s.DepList(issueID, "down")
		if err != nil {
			return err
		}
		for _, dep := range deps {
			if dep.DependsOnID == dependsOnID && dep.Type == depType {
				return fmt.Errorf("dependency %s -> %s (%s) already exists", issueID, dependsOnID, depType)
			}
		}
	}
	return s.MemStore.DepAdd(issueID, dependsOnID, depType)
}

func (s *cellStore) Update(id string, opts beads.UpdateOpts) error {
	if s.failUpdate && opts.Assignee != nil {
		return errors.New("injected update failure")
	}
	return s.MemStore.Update(id, opts)
}

func (s *cellStore) Delete(id string) error {
	s.deletes = append(s.deletes, id)
	switch {
	case s.failDelete && s.deleteErr != nil:
		return s.deleteErr
	case s.failDelete:
		return errors.New("injected delete failure")
	case s.keepOnDelete:
		return fmt.Errorf("deleting bead %q: %w", id, beads.ErrNotFound)
	}
	return s.MemStore.Delete(id)
}

func (s *cellStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	if s.failClose {
		return 0, errors.New("injected close failure")
	}
	return s.MemStore.CloseAll(ids, metadata)
}

// cellDeleteRefusal is a hosted gateway's refusal of every delete: it
// withholds issues.delete, so the client refuses before it dials.
func cellDeleteRefusal() error {
	return &issueops.ErrUnsupported{Op: "deleteIssues", Backend: "http", Capability: "issues.delete"}
}

// batchDeletingCellStore is a cellStore that also deletes in batches, as
// BdStore does with one `bd delete <ids> --force`.
type batchDeletingCellStore struct {
	*cellStore
	batches        [][]string
	failBatchCalls int   // the first N DeleteBatch calls fail before deleting anything
	batchErr       error // the error a failing DeleteBatch returns
	commitFirst    int   // a failing DeleteBatch first deletes this many ids and reports them committed
}

func (s *batchDeletingCellStore) DeleteBatch(ids []string) error {
	s.batches = append(s.batches, slices.Clone(ids))
	if len(s.batches) <= s.failBatchCalls {
		err := s.batchErr
		if err == nil {
			err = errors.New("injected batch delete failure")
		}
		if s.commitFirst > 0 {
			committed := ids[:s.commitFirst]
			for _, id := range committed {
				if delErr := s.MemStore.Delete(id); delErr != nil {
					return delErr
				}
			}
			return &beads.BatchDeleteError{Committed: slices.Clone(committed), Err: err}
		}
		return err
	}
	for _, id := range ids {
		if err := s.MemStore.Delete(id); err != nil && !errors.Is(err, beads.ErrNotFound) {
			return err
		}
	}
	return nil
}

func enableGraphApplyForTest(t *testing.T) {
	t.Helper()
	prev := IsGraphApplyEnabled()
	SetGraphApplyEnabled(true)
	t.Cleanup(func() { SetGraphApplyEnabled(prev) })
}

// cellGraphWorkflowRecipe is a graph.v2 workflow with routed, assigned steps
// and blocking edges, the shape of mol-do-work and the other default formulas.
func cellGraphWorkflowRecipe() *formula.Recipe {
	return &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{
				ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Assignee: "controller",
				Metadata: map[string]string{"gc.kind": "workflow", "gc.routed_to": "gascity/control-dispatcher"},
			},
			{
				ID: "wf.body", Title: "Body", Type: "task", Assignee: "worker",
				Metadata: map[string]string{"gc.kind": "scope", "gc.routed_to": "gascity/worker"},
			},
			{
				ID: "wf.workflow-finalize", Title: "Finalize", Type: "task",
				Metadata: map[string]string{
					"gc.kind":                "workflow-finalize",
					"gc.execution_routed_to": "gascity/control-dispatcher",
				},
			},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.body", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf", Type: "parent-child"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.body", Type: "blocks"},
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "blocks"},
		},
	}
}

func allBeads(t *testing.T, store *beads.MemStore) []beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	return all
}

func TestInstantiateCreatesTheBeadsOneAtATimeWhenGraphApplyIsUnsupported(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &cellStore{MemStore: beads.NewMemStore()}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.applyCalls != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1 (an unsupported graph apply is not retried)", store.applyCalls)
	}
	if !result.GraphWorkflow || result.Created != 3 || len(store.deletes) != 0 {
		t.Fatalf("result = %+v deletes = %v, want a 3-bead graph workflow and no rollback", result, store.deletes)
	}
	root, err := store.Get(result.RootID)
	if err != nil {
		t.Fatalf("Get(root %s): %v", result.RootID, err)
	}
	if root.ID != result.IDMapping["wf"] {
		t.Fatalf("RootID = %q, want the root step's bead %q", result.RootID, result.IDMapping["wf"])
	}
	body, err := store.Get(result.IDMapping["wf.body"])
	if err != nil {
		t.Fatalf("Get(body): %v", err)
	}
	finalizeID := result.IDMapping["wf.workflow-finalize"]
	assertStoreDep(t, store, body.ID, root.ID, "parent-child")
	assertStoreDep(t, store, finalizeID, body.ID, "blocks")
	assertStoreDep(t, store, root.ID, finalizeID, "blocks")
	// The fallback keeps the sequential path's fence: routing is restored only
	// after the whole graph is wired.
	for _, b := range []beads.Bead{root, body} {
		if b.Metadata[InstantiatingMetadataKey] != "" || b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "" {
			t.Fatalf("bead %s metadata = %#v, want activated and not failed", b.ID, b.Metadata)
		}
	}
	if root.Assignee != "controller" || root.Type != "task" || body.Assignee != "worker" || body.Metadata["gc.routed_to"] != "gascity/worker" {
		t.Fatalf("routing not restored: root=%+v body=%+v", root, body)
	}
}

func TestInstantiateStillPrefersGraphApplyWhenTheStoreSupportsIt(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &graphApplySpyStore{MemStore: beads.NewMemStore()}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if store.calls != 1 || result.RootID != "bd-1" {
		t.Fatalf("graph apply calls = %d RootID = %q, want the graph apply's bd-1", store.calls, result.RootID)
	}
	if n := len(allBeads(t, store.MemStore)); n != 0 {
		t.Fatalf("store holds %d one-at-a-time beads, want none beside the graph apply", n)
	}
}

func TestInstantiateUnsupportedGraphApplyFallbackRollsBackAPartialMolecule(t *testing.T) {
	for _, tc := range []struct {
		name      string
		store     *cellStore
		wantCause string
	}{
		{
			name:      "create fails",
			store:     &cellStore{MemStore: beads.NewMemStore(), failCreateAt: 3},
			wantCause: `creating bead for step "wf.workflow-finalize": injected create failure`,
		},
		{
			name:      "dep wiring fails",
			store:     &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true},
			wantCause: "injected dep failure",
		},
		{
			name:      "activation fails",
			store:     &cellStore{MemStore: beads.NewMemStore(), failUpdate: true},
			wantCause: "injected update failure",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enableGraphApplyForTest(t)

			_, err := Instantiate(context.Background(), beadstest.GraphMolecule(tc.store), cellGraphWorkflowRecipe(), Options{})
			if err == nil {
				t.Fatal("Instantiate error = nil, want the injected failure")
			}
			if !strings.Contains(err.Error(), tc.wantCause) {
				t.Fatalf("error = %q, want the cause %q", err, tc.wantCause)
			}
			if strings.Contains(err.Error(), "failure stamp not confirmed") {
				t.Fatalf("error = %q, want a clean rollback", err)
			}
			if left := allBeads(t, tc.store.MemStore); len(left) != 0 {
				t.Fatalf("store holds %d beads after the failed instantiation, want the partial molecule rolled back: %+v", len(left), left)
			}
			if len(tc.store.deletes) == 0 {
				t.Fatal("no bead was deleted, want the created beads rolled back")
			}
		})
	}
}

func TestInstantiateUnsupportedGraphApplyRollbackDeletesNewestFirst(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	// MemStore numbers its beads in creation order.
	if want := []string{"gc-3", "gc-2", "gc-1"}; !slices.Equal(store.deletes, want) {
		t.Fatalf("deletes = %v, want %v (children and dependents before the beads they point at)", store.deletes, want)
	}
}

// assertRolledBackClosed checks that the three beads of cellGraphWorkflowRecipe
// the rollback could not delete are closed as a failed workflow is.
func assertRolledBackClosed(t *testing.T, store *beads.MemStore) {
	t.Helper()
	left := allBeads(t, store)
	if len(left) != 3 {
		t.Fatalf("store holds %d beads, want the 3 the rollback could not delete", len(left))
	}
	for _, b := range left {
		if b.Status != "closed" || b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" ||
			b.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped || b.Metadata[InstantiatingMetadataKey] != "" ||
			b.Metadata["close_reason"] != rollbackCloseReason {
			t.Errorf("bead %s status=%q metadata=%#v, want closed as a failed workflow", b.ID, b.Status, b.Metadata)
		}
	}
}

func TestInstantiateUnsupportedGraphApplyRollbackClosesWhatItCannotDelete(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true, failDelete: true}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{})
	if err == nil || !strings.Contains(err.Error(), "injected dep failure") || strings.Contains(err.Error(), "not confirmed") {
		t.Fatalf("error = %v, want the injected dep failure, and nothing left unconfirmed", err)
	}
	assertRolledBackClosed(t, store.MemStore)
}

// TestInstantiateUnsupportedGraphApplyRollbackClosesWhenTheServerServesNoDelete
// pins the hosted case: a gateway that withholds issues.delete refuses every
// delete before it dials, so the rollback tries none past the first refusal and
// closes the beads instead.
func TestInstantiateUnsupportedGraphApplyRollbackClosesWhenTheServerServesNoDelete(t *testing.T) {
	t.Run("bead by bead", func(t *testing.T) {
		enableGraphApplyForTest(t)
		store := &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true, failDelete: true, deleteErr: cellDeleteRefusal()}

		if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
			t.Fatal("Instantiate error = nil, want the injected dep failure")
		}
		if len(store.deletes) != 1 {
			t.Fatalf("deletes = %v, want one refused delete and no more", store.deletes)
		}
		assertRolledBackClosed(t, store.MemStore)
	})
	t.Run("batch", func(t *testing.T) {
		enableGraphApplyForTest(t)
		store := &batchDeletingCellStore{cellStore: &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true}, failBatchCalls: 1, batchErr: cellDeleteRefusal()}

		if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
			t.Fatal("Instantiate error = nil, want the injected dep failure")
		}
		if len(store.batches) != 1 || len(store.deletes) != 0 {
			t.Fatalf("batches = %v deletes = %v, want one refused batch and no per-bead deletes", store.batches, store.deletes)
		}
		assertRolledBackClosed(t, store.MemStore)
	})
}

func TestInstantiateUnsupportedGraphApplyRollbackMarksWhatItCannotCloseEither(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true, failDelete: true, failClose: true}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{})
	if err == nil || !strings.Contains(err.Error(), "injected dep failure") {
		t.Fatalf("error = %v, want the injected dep failure", err)
	}
	left := allBeads(t, store.MemStore)
	if len(left) != 3 {
		t.Fatalf("store holds %d beads, want the 3 it could neither delete nor close", len(left))
	}
	// What the rollback can neither delete nor close keeps the one-at-a-time
	// path's contract: stamped failed, fence cleared, routing still deferred.
	for _, b := range left {
		if b.Status != "open" || b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" || b.Metadata[InstantiatingMetadataKey] != "" {
			t.Errorf("bead %s status=%q metadata=%#v, want open, molecule_failed and the fence cleared", b.ID, b.Status, b.Metadata)
		}
		if b.Type != "gate" || b.Assignee != "" {
			t.Errorf("bead %s type=%q assignee=%q, want routing still deferred", b.ID, b.Type, b.Assignee)
		}
	}
}

// TestInstantiateUnsupportedGraphApplyRollbackLeavesAClaimedBead pins that a
// bead a worker claimed after it was created is not this rollback's to remove:
// it is marked failed and left in place.
func TestInstantiateUnsupportedGraphApplyRollbackLeavesAClaimedBead(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore(), claimBeforeCreate: 1, failCreateAt: 3}
	root := cellFragmentRoot(t, store)
	store.creates, store.createdIDs = 0, nil
	enableGraphApplyForTest(t)

	_, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), FragmentOptions{RootID: root.ID})
	if err == nil || !strings.Contains(err.Error(), "injected create failure") {
		t.Fatalf("error = %v, want the injected create failure", err)
	}
	claimed, err := store.Get(store.createdIDs[0])
	if err != nil {
		t.Fatalf("the claimed bead was removed: %v", err)
	}
	if claimed.Status != "in_progress" || claimed.Assignee != "rig/worker" || claimed.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
		t.Fatalf("claimed bead = %+v, want it left with its claim and marked failed", claimed)
	}
	if _, err := store.Get(store.createdIDs[1]); !errors.Is(err, beads.ErrNotFound) {
		t.Fatalf("Get(unclaimed) err = %v, want the unclaimed bead deleted", err)
	}
	if slices.Contains(store.deletes, store.createdIDs[0]) {
		t.Fatalf("deletes = %v, want the claimed bead never deleted", store.deletes)
	}
}

// TestInstantiateUnsupportedGraphApplyRollbackConfirmsAMissingBead pins that a
// delete reporting "not found" counts only once a read agrees: a store can
// report a failure that never reached the bead that way.
func TestInstantiateUnsupportedGraphApplyRollbackConfirmsAMissingBead(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true, keepOnDelete: true}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	assertRolledBackClosed(t, store.MemStore)
}

func TestInstantiateUnsupportedGraphApplyRollbackHonorsAPartialBatchDelete(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &batchDeletingCellStore{cellStore: &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true}, failBatchCalls: 1, commitFirst: 1}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	if want := []string{"gc-2", "gc-1"}; !slices.Equal(store.deletes, want) {
		t.Fatalf("per-bead deletes = %v, want %v: the batch committed gc-3", store.deletes, want)
	}
	if left := allBeads(t, store.MemStore); len(left) != 0 {
		t.Fatalf("store holds %d beads, want the partial molecule rolled back", len(left))
	}
}

func TestInstantiateFragmentUnsupportedGraphApplyRollbackMarksClosedBeadsPartial(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore(), failCreateAt: 3, failDelete: true, deleteErr: cellDeleteRefusal()}
	root := cellFragmentRoot(t, store)
	store.creates, store.createdIDs = 0, nil
	enableGraphApplyForTest(t)

	if _, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), FragmentOptions{RootID: root.ID}); err == nil {
		t.Fatal("InstantiateFragment error = nil, want the injected create failure")
	}
	for _, id := range store.createdIDs {
		b, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get(%s): %v", id, err)
		}
		if b.Status != "closed" || b.Metadata[beadmeta.PartialFragmentMetadataKey] != "true" || b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
			t.Fatalf("fragment bead %s status=%q metadata=%#v, want closed as a partial fragment fan-out resume skips", id, b.Status, b.Metadata)
		}
	}
	if kept, err := store.Get(root.ID); err != nil || kept.Status != "open" {
		t.Fatalf("workflow root = %+v (err %v), want it untouched", kept, err)
	}
}

// TestInstantiateDoesNotFallBackWhenTheRetryIsRefused pins #5511's guard on the
// retry branch: after a timed-out graph apply, a refusal of the retry proves
// only that the retry wrote nothing, so it is returned rather than answered
// with a one-at-a-time molecule that could duplicate a committed first attempt.
func TestInstantiateDoesNotFallBackWhenTheRetryIsRefused(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &graphApplySpyStore{
		MemStore: beads.NewMemStore(),
		errs:     []error{fmt.Errorf("bd create --graph: timed out after 45s"), cellBatchApplyRefusal()},
	}

	_, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{})
	if !beads.IsGraphApplyUnsupported(err) {
		t.Fatalf("error = %v, want the retry's refusal returned", err)
	}
	if store.calls != 2 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 2", store.calls)
	}
	if n := len(allBeads(t, store.MemStore)); n != 0 {
		t.Fatalf("store holds %d beads, want none created one at a time", n)
	}
}

func TestInstantiateUnsupportedGraphApplyRollbackUsesABatchDelete(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &batchDeletingCellStore{cellStore: &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true}}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	if len(store.batches) != 1 || !slices.Equal(store.batches[0], []string{"gc-3", "gc-2", "gc-1"}) {
		t.Fatalf("DeleteBatch calls = %v, want one batch of the created beads, newest first", store.batches)
	}
	if len(store.deletes) != 0 {
		t.Fatalf("per-bead deletes = %v, want none after a batch delete that succeeded", store.deletes)
	}
	if left := allBeads(t, store.MemStore); len(left) != 0 {
		t.Fatalf("store holds %d beads, want the partial molecule rolled back", len(left))
	}
}

func TestInstantiateUnsupportedGraphApplyRollbackRetriesAFailedBatchDeleteOneAtATime(t *testing.T) {
	enableGraphApplyForTest(t)
	store := &batchDeletingCellStore{cellStore: &cellStore{MemStore: beads.NewMemStore(), failDepAdd: true}, failBatchCalls: 1}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	if want := []string{"gc-3", "gc-2", "gc-1"}; !slices.Equal(store.deletes, want) {
		t.Fatalf("per-bead deletes = %v, want %v after the batch delete failed", store.deletes, want)
	}
	if left := allBeads(t, store.MemStore); len(left) != 0 {
		t.Fatalf("store holds %d beads, want the partial molecule rolled back", len(left))
	}
}

// TestInstantiateLegacyPathKeepsMarkingAPartialMoleculeFailed pins that the
// rollback is the fallback's alone: a store with no graph apply at all keeps
// the one-at-a-time path's existing contract.
func TestInstantiateLegacyPathKeepsMarkingAPartialMoleculeFailed(t *testing.T) {
	enableGraphApplyForTest(t)
	base := beads.NewMemStore()
	store := &errDepStore{Store: base}

	if _, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), cellGraphWorkflowRecipe(), Options{}); err == nil {
		t.Fatal("Instantiate error = nil, want the injected dep failure")
	}
	left := allBeads(t, base)
	if len(left) != 3 {
		t.Fatalf("store holds %d beads, want the 3 created beads kept and marked", len(left))
	}
	for _, b := range left {
		if b.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
			t.Errorf("bead %s molecule_failed = %q, want true", b.ID, b.Metadata[beadmeta.MoleculeFailedMetadataKey])
		}
	}
}

func cellFragmentRoot(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	root, err := store.Create(beads.Bead{
		Title:    "Workflow root",
		Type:     "task",
		Priority: priorityPtr(1),
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	return root
}

func cellFragmentRecipe() *formula.FragmentRecipe {
	return &formula.FragmentRecipe{
		Steps: []formula.RecipeStep{
			{ID: "frag.scope", Title: "Scope", Type: "task", Assignee: "worker"},
			{ID: "frag.scope.child", Title: "Child", Type: "task", Assignee: "worker"},
			{ID: "frag.scope.check", Title: "Check", Type: "task", Assignee: "worker"},
		},
		Deps: []formula.RecipeDep{
			{StepID: "frag.scope.child", DependsOnID: "frag.scope", Type: "parent-child"},
			{StepID: "frag.scope.check", DependsOnID: "frag.scope", Type: "parent-child"},
			{StepID: "frag.scope.check", DependsOnID: "frag.scope.child", Type: "blocks"},
		},
	}
}

func TestInstantiateFragmentCreatesTheBeadsOneAtATimeWhenGraphApplyIsUnsupported(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore()}
	root := cellFragmentRoot(t, store)
	enableGraphApplyForTest(t)

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	if store.applyCalls != 1 {
		t.Fatalf("ApplyGraphPlan calls = %d, want 1", store.applyCalls)
	}
	if result.Created != 3 {
		t.Fatalf("Created = %d, want 3", result.Created)
	}
	scopeID, childID, checkID := result.IDMapping["frag.scope"], result.IDMapping["frag.scope.child"], result.IDMapping["frag.scope.check"]
	assertStoreDep(t, store, childID, scopeID, "parent-child")
	assertStoreDep(t, store, checkID, childID, "blocks")
	check, err := store.Get(checkID)
	if err != nil {
		t.Fatalf("Get(check): %v", err)
	}
	if check.Assignee != "worker" || check.Metadata[beadmeta.RootBeadIDMetadataKey] != root.ID {
		t.Fatalf("check = %+v, want assigned and stamped with the workflow root", check)
	}
}

func TestInstantiateFragmentUnsupportedGraphApplyFallbackRollsBackAPartialFragment(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore()}
	root := cellFragmentRoot(t, store)
	store.creates = 0
	store.failCreateAt = 3
	enableGraphApplyForTest(t)

	_, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), FragmentOptions{RootID: root.ID})
	if err == nil || !strings.Contains(err.Error(), `creating fragment bead for step "frag.scope.check": injected create failure`) {
		t.Fatalf("error = %v, want the injected create failure", err)
	}
	left := allBeads(t, store.MemStore)
	if len(left) != 1 || left[0].ID != root.ID {
		t.Fatalf("store holds %+v, want only the workflow root: the fragment's beads rolled back", left)
	}
	kept, err := store.Get(root.ID)
	if err != nil || kept.Status != "open" || kept.Metadata[beadmeta.MoleculeFailedMetadataKey] != "" {
		t.Fatalf("workflow root = %+v (err %v), want it untouched by the fragment's rollback", kept, err)
	}
}

// molDoWorkShapedRecipe is a graph.v2 workflow shaped like the compiled
// mol-do-work: its steps reach the root only through the ownership edges the
// graph apply's plan adds, not through parent-child deps.
func molDoWorkShapedRecipe(singleStep bool) *formula.Recipe {
	recipe := &formula.Recipe{
		Name: "wf",
		Steps: []formula.RecipeStep{
			{ID: "wf", Title: "Workflow", Type: "task", IsRoot: true, Metadata: map[string]string{"gc.kind": "workflow"}},
			{ID: "wf.do-work", Title: "Do the work", Type: "task", Assignee: "worker", Metadata: map[string]string{"gc.routed_to": "gascity/worker"}},
			{ID: "wf.workflow-finalize", Title: "Finalize", Type: "task", Metadata: map[string]string{"gc.kind": "workflow-finalize"}},
		},
		Deps: []formula.RecipeDep{
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.do-work", Type: "blocks"},
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "tracks"},
		},
	}
	if !singleStep {
		recipe.Steps = slices.Insert(recipe.Steps, 2, formula.RecipeStep{ID: "wf.drain", Title: "Drain", Type: "task", Assignee: "worker"})
		recipe.Deps = []formula.RecipeDep{
			{StepID: "wf.drain", DependsOnID: "wf.do-work", Type: "blocks"},
			{StepID: "wf.workflow-finalize", DependsOnID: "wf.drain", Type: "blocks"},
			{StepID: "wf", DependsOnID: "wf.workflow-finalize", Type: "tracks"},
		}
	}
	return recipe
}

func planEdgeSet(plan *beads.GraphApplyPlan, idMapping map[string]string) map[string]bool {
	edges := make(map[string]bool, len(plan.Edges))
	for _, edge := range plan.Edges {
		to := edge.ToID
		if edge.ToKey != "" {
			to = idMapping[edge.ToKey]
		}
		depType := edge.Type
		if depType == "" {
			depType = "blocks"
		}
		edges[idMapping[edge.FromKey]+" "+depType+" "+to] = true
	}
	return edges
}

func storeEdgeSet(t *testing.T, store beads.Store, ids map[string]string) map[string]bool {
	t.Helper()
	edges := make(map[string]bool)
	for _, id := range ids {
		deps, err := store.DepList(id, "down")
		if err != nil {
			t.Fatalf("DepList(%s): %v", id, err)
		}
		for _, dep := range deps {
			edges[dep.IssueID+" "+dep.Type+" "+dep.DependsOnID] = true
		}
	}
	return edges
}

func assertSameEdges(t *testing.T, got, want map[string]bool) {
	t.Helper()
	for edge := range want {
		if !got[edge] {
			t.Errorf("missing edge %q that the graph apply's plan carries", edge)
		}
	}
	for edge := range got {
		if !want[edge] {
			t.Errorf("extra edge %q that the graph apply's plan does not carry", edge)
		}
	}
}

// TestInstantiateUnsupportedGraphApplyFallbackWiresThePlansEdges pins that a
// molecule created one bead at a time in place of a refused graph apply gets
// exactly the edges the graph apply's plan carries, its ownership "tracks"
// edges included, and the single-step finalizer exception (su-mla5h).
func TestInstantiateUnsupportedGraphApplyFallbackWiresThePlansEdges(t *testing.T) {
	for _, tc := range []struct {
		name       string
		singleStep bool
		wantTracks int
	}{
		{name: "multi-step", singleStep: false, wantTracks: 4},
		{name: "single-step", singleStep: true, wantTracks: 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			enableGraphApplyForTest(t)
			plan, _, _, err := buildRecipeApplyPlan(molDoWorkShapedRecipe(tc.singleStep), Options{})
			if err != nil {
				t.Fatalf("buildRecipeApplyPlan: %v", err)
			}
			store := &cellStore{MemStore: beads.NewMemStore()}
			result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), molDoWorkShapedRecipe(tc.singleStep), Options{})
			if err != nil {
				t.Fatalf("Instantiate: %v", err)
			}
			got := storeEdgeSet(t, store, result.IDMapping)
			assertSameEdges(t, got, planEdgeSet(plan, result.IDMapping))
			tracks := 0
			for edge := range got {
				if strings.Contains(edge, " tracks ") {
					tracks++
				}
			}
			if tracks != tc.wantTracks {
				t.Fatalf("tracks edges = %d, want %d: %v", tracks, tc.wantTracks, got)
			}
		})
	}
}

func TestInstantiateFragmentUnsupportedGraphApplyFallbackWiresThePlansEdges(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore()}
	root := cellFragmentRoot(t, store)
	enableGraphApplyForTest(t)
	recipe := func() *formula.FragmentRecipe {
		return &formula.FragmentRecipe{
			Steps: []formula.RecipeStep{
				{ID: "frag.review", Title: "Review", Type: "task", Assignee: "worker"},
				{ID: "frag.fix", Title: "Fix", Type: "task", Assignee: "worker"},
			},
			Deps: []formula.RecipeDep{{StepID: "frag.fix", DependsOnID: "frag.review", Type: "blocks"}},
		}
	}
	plan, err := buildFragmentApplyPlan(beadstest.GraphMolecule(store), recipe(), FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("buildFragmentApplyPlan: %v", err)
	}
	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), recipe(), FragmentOptions{RootID: root.ID})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	got := storeEdgeSet(t, store, result.IDMapping)
	assertSameEdges(t, got, planEdgeSet(plan, result.IDMapping))
	if !got[result.IDMapping["frag.review"]+" tracks "+root.ID] || !got[result.IDMapping["frag.fix"]+" tracks "+root.ID] {
		t.Fatalf("edges = %v, want both fragment steps to track the workflow root", got)
	}
}

// TestInstantiateUnsupportedGraphApplyFallbackSkipsStepsAlreadyJoinedToTheRoot
// pins the plan's existing-edge skip: a step a recipe dep already joins to the
// root gets no ownership edge.
func TestInstantiateUnsupportedGraphApplyFallbackSkipsStepsAlreadyJoinedToTheRoot(t *testing.T) {
	enableGraphApplyForTest(t)
	recipe := func() *formula.Recipe {
		r := molDoWorkShapedRecipe(false)
		r.Deps = append(r.Deps, formula.RecipeDep{StepID: "wf.drain", DependsOnID: "wf", Type: "parent-child"})
		return r
	}
	plan, _, _, err := buildRecipeApplyPlan(recipe(), Options{})
	if err != nil {
		t.Fatalf("buildRecipeApplyPlan: %v", err)
	}
	store := &cellStore{MemStore: beads.NewMemStore()}
	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe(), Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	got := storeEdgeSet(t, store, result.IDMapping)
	assertSameEdges(t, got, planEdgeSet(plan, result.IDMapping))
	if got[result.IDMapping["wf.drain"]+" tracks "+result.IDMapping["wf"]] {
		t.Fatalf("edges = %v, want no ownership edge from a step its parent-child dep already joins to the root", got)
	}
}

// TestInstantiateFragmentUnsupportedGraphApplyFallbackHonorsExternalRootDeps
// pins the fragment plan's rules for external deps on the workflow root: one
// the plan carries suppresses the ownership edge, and a parent-child one the
// step's recipe parent overrides does not.
func TestInstantiateFragmentUnsupportedGraphApplyFallbackHonorsExternalRootDeps(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore()}
	root := cellFragmentRoot(t, store)
	enableGraphApplyForTest(t)
	opts := func() FragmentOptions {
		return FragmentOptions{
			RootID: root.ID,
			ExternalDeps: []ExternalDep{
				{StepID: "frag.scope", DependsOnID: root.ID, Type: "related"},
				{StepID: "frag.scope.child", DependsOnID: root.ID, Type: "parent-child"},
			},
		}
	}
	plan, err := buildFragmentApplyPlan(beadstest.GraphMolecule(store), cellFragmentRecipe(), opts())
	if err != nil {
		t.Fatalf("buildFragmentApplyPlan: %v", err)
	}
	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), opts())
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	got := storeEdgeSet(t, store, result.IDMapping)
	assertSameEdges(t, got, planEdgeSet(plan, result.IDMapping))
	if got[result.IDMapping["frag.scope"]+" tracks "+root.ID] {
		t.Fatalf("edges = %v, want no ownership edge from a step whose external dep already joins it to the root", got)
	}
	if !got[result.IDMapping["frag.scope.child"]+" tracks "+root.ID] {
		t.Fatalf("edges = %v, want an ownership edge from the step whose external parent-child dep its recipe parent overrides", got)
	}
}

// TestInstantiateUnsupportedGraphApplyFallbackAddsNoOwnershipEdgeTwice pins the
// dedupe in the ownership wiring: a recipe that names its own step→root
// tracks dep has that edge wired once, by the recipe's deps, and the plan's
// copy of it is not added again. A strict store refuses a duplicate edge,
// which would roll back the whole molecule.
func TestInstantiateUnsupportedGraphApplyFallbackAddsNoOwnershipEdgeTwice(t *testing.T) {
	enableGraphApplyForTest(t)
	recipe := molDoWorkShapedRecipe(false)
	recipe.Deps = append(recipe.Deps, formula.RecipeDep{StepID: "wf.do-work", DependsOnID: "wf", Type: "tracks"})
	store := &cellStore{MemStore: beads.NewMemStore(), strictDeps: true}

	result, err := Instantiate(context.Background(), beadstest.GraphMolecule(store), recipe, Options{})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if !storeEdgeSet(t, store, result.IDMapping)[result.IDMapping["wf.do-work"]+" tracks "+result.IDMapping["wf"]] {
		t.Fatal("the recipe's own step->root tracks edge is missing")
	}
}

// TestInstantiateFragmentUnsupportedGraphApplyFallbackAddsNoOwnershipEdgeTwice
// is the fragment twin: a caller's external tracks dep on the workflow root is
// wired once, at creation, and the plan's copy of it is not added again.
func TestInstantiateFragmentUnsupportedGraphApplyFallbackAddsNoOwnershipEdgeTwice(t *testing.T) {
	store := &cellStore{MemStore: beads.NewMemStore(), strictDeps: true}
	root := cellFragmentRoot(t, store)
	enableGraphApplyForTest(t)

	result, err := InstantiateFragment(context.Background(), beadstest.GraphMolecule(store), cellFragmentRecipe(), FragmentOptions{
		RootID:       root.ID,
		ExternalDeps: []ExternalDep{{StepID: "frag.scope", DependsOnID: root.ID, Type: "tracks"}},
	})
	if err != nil {
		t.Fatalf("InstantiateFragment: %v", err)
	}
	if !storeEdgeSet(t, store, result.IDMapping)[result.IDMapping["frag.scope"]+" tracks "+root.ID] {
		t.Fatal("the caller's external tracks edge to the root is missing")
	}
}
