package molecule

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/formula"
)

// graphApplyEnabled controls whether Instantiate uses the GraphApplyStore
// batch path. When false, falls back to sequential bead creation.
// Set by the daemon config loader from [daemon] formula_v2.
//
// Stored as atomic.Bool so config reload can race safely with in-flight
// instantiation. Each instantiate call snapshots the value once via
// IsGraphApplyEnabled.
var graphApplyEnabled atomic.Bool

// SetGraphApplyEnabled sets the graph-apply batch instantiation flag. Safe
// for concurrent use with IsGraphApplyEnabled; intended for the daemon
// config loader and tests.
func SetGraphApplyEnabled(v bool) {
	graphApplyEnabled.Store(v)
}

// IsGraphApplyEnabled reports whether graph-apply batch instantiation is
// allowed. Safe for concurrent use.
func IsGraphApplyEnabled() bool {
	return graphApplyEnabled.Load()
}

func graphApplyTracef(format string, args ...any) {
	path := os.Getenv("GC_SLING_TRACE")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	defer f.Close()                                                                                    //nolint:errcheck // best-effort trace log
	fmt.Fprintf(f, "%s %s\n", time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf(format, args...)) //nolint:errcheck
}

func instantiateViaGraphApply(ctx context.Context, applier beads.GraphApplyStore, recipe *formula.Recipe, opts Options) (*Result, error) {
	graphApplyTracef("graph-apply enter recipe=%s applier=%T", recipe.Name, applier)
	plan, graphWorkflow, rootKey, err := buildRecipeApplyPlan(recipe, opts)
	if err != nil {
		graphApplyTracef("graph-apply plan-error recipe=%s err=%v", recipe.Name, err)
		return nil, err
	}
	applied, err := applier.ApplyGraphPlan(ctx, plan)
	if err != nil {
		graphApplyTracef("graph-apply apply-error recipe=%s err=%v", recipe.Name, err)
		return nil, err
	}
	if err := beads.ValidateGraphApplyResult(plan, applied); err != nil {
		graphApplyTracef("graph-apply validate-error recipe=%s err=%v", recipe.Name, err)
		return nil, err
	}
	graphApplyTracef("graph-apply applied recipe=%s nodes=%d", recipe.Name, len(applied.IDs))
	rootID := applied.IDs[rootKey]
	if rootID == "" {
		return nil, fmt.Errorf("graph apply result missing root ID for %q", rootKey)
	}
	return &Result{
		RootID:        rootID,
		GraphWorkflow: graphWorkflow,
		IDMapping:     applied.IDs,
		Created:       len(applied.IDs),
	}, nil
}

// failSequentialInstantiation settles the beads a failed one-at-a-time
// instantiation created and returns its error. With rollback it first deletes
// them (rollbackCreated). Every bead it does not delete is marked failed
// (markFailed), and the error names any whose stamp it could not confirm
// (failInstantiation). A clean rollback returns cause unchanged.
func failSequentialInstantiation(store beads.MoleculeTarget, createdIDs []string, cause error, rollback bool) error {
	if rollback {
		createdIDs = rollbackCreated(store, createdIDs)
	}
	return failInstantiation(markFailed(store, createdIDs), cause)
}

// rollbackCreated deletes the beads a one-at-a-time instantiation created
// before it failed, when that instantiation stood in for a graph apply the
// store's backend refused as unsupported. The caller asked for one
// all-or-nothing write and the backend cannot make one, so a failure part way
// removes what was written instead of leaving half a molecule.
//
// The beads go newest first, so children and dependents leave before the
// beads they point at. A store that deletes in batches (beads.BatchDeleter: a
// bd CLI store runs one `bd delete <ids> --force`) gets one call. If that call
// fails, or the store has no batch delete, each bead is deleted on its own,
// and a bead that is already gone counts as deleted. It returns the beads it
// could not delete, in creation order, for the caller to mark failed.
func rollbackCreated(store beads.MoleculeTarget, ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	newestFirst := slices.Clone(ids)
	slices.Reverse(newestFirst)
	if deleter, ok := beads.As[beads.BatchDeleter](store); ok {
		err := deleter.DeleteBatch(newestFirst)
		if err == nil {
			graphApplyTracef("graph-apply fallback rollback deleted=%d", len(newestFirst))
			return nil
		}
		graphApplyTracef("graph-apply fallback rollback batch-delete-error ids=%d err=%v", len(newestFirst), err)
	}
	var remaining []string
	for _, id := range newestFirst {
		if err := store.Delete(id); err != nil && !errors.Is(err, beads.ErrNotFound) {
			graphApplyTracef("graph-apply fallback rollback delete-error id=%s err=%v", id, err)
			remaining = append(remaining, id)
		}
	}
	slices.Reverse(remaining)
	graphApplyTracef("graph-apply fallback rollback deleted=%d remaining=%d", len(newestFirst)-len(remaining), len(remaining))
	return remaining
}

// wireRecipeOwnershipEdges adds, one at a time, the non-blocking "tracks"
// ownership edges buildRecipeApplyPlan gives a graph workflow: one from every
// non-root step to the root, except where a recipe edge already joins the two
// and except a single-step workflow's finalizer (su-mla5h). A molecule created
// in place of a refused graph apply then has the edges the apply would have
// written.
func wireRecipeOwnershipEdges(store beads.MoleculeTarget, recipe *formula.Recipe, idMapping map[string]string) error {
	rootKey := recipe.Steps[0].ID
	rootID := idMapping[rootKey]
	if rootID == "" {
		return nil
	}
	singleStep := recipeGraphWorkflowIsSingleStep(recipe.Steps, rootKey)
	for _, step := range recipe.Steps {
		stepBeadID := idMapping[step.ID]
		if step.ID == rootKey || stepBeadID == "" {
			continue
		}
		if singleStep && step.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
			continue
		}
		if recipeHasDepBetween(recipe.Deps, step.ID, rootKey) {
			continue
		}
		if err := store.DepAdd(stepBeadID, rootID, "tracks"); err != nil {
			return fmt.Errorf("wiring ownership dep %s->%s: %w", step.ID, rootKey, err)
		}
	}
	return nil
}

// recipeGraphWorkflowIsSingleStep is graphWorkflowIsSingleStep over recipe
// steps rather than plan nodes.
func recipeGraphWorkflowIsSingleStep(steps []formula.RecipeStep, rootKey string) bool {
	workSteps := 0
	for _, step := range steps {
		if step.ID == rootKey {
			continue
		}
		kind := step.Metadata[beadmeta.KindMetadataKey]
		if beadmeta.IsControlKind(kind) || kind == beadmeta.KindSpec {
			continue
		}
		workSteps++
		if workSteps > 1 {
			return false
		}
	}
	return workSteps == 1
}

func recipeHasDepBetween(deps []formula.RecipeDep, stepID, dependsOnID string) bool {
	for _, dep := range deps {
		if dep.StepID == stepID && dep.DependsOnID == dependsOnID {
			return true
		}
	}
	return false
}

// wireFragmentOwnershipEdges adds, one at a time, the "tracks" edge
// buildFragmentApplyPlan gives every fragment step back to the workflow root,
// except a step whose plan already carries an edge to the root.
func wireFragmentOwnershipEdges(store beads.MoleculeTarget, recipe *formula.FragmentRecipe, rootID string, idMapping map[string]string, externalDepsByStep map[string][]ExternalDep, recipeParentByStep map[string]string) error {
	for _, step := range recipe.Steps {
		stepBeadID := idMapping[step.ID]
		if stepBeadID == "" {
			continue
		}
		if fragmentStepPlanEdgeToRoot(externalDepsByStep[step.ID], recipeParentByStep[step.ID] != "", rootID) {
			continue
		}
		if err := store.DepAdd(stepBeadID, rootID, "tracks"); err != nil {
			return fmt.Errorf("wiring fragment ownership dep %s->%s: %w", step.ID, rootID, err)
		}
	}
	return nil
}

// fragmentStepPlanEdgeToRoot reports whether buildFragmentApplyPlan gives the
// step an external edge to rootID: any of its external deps on the root but a
// parent-child one that the step's recipe parent overrides.
func fragmentStepPlanEdgeToRoot(deps []ExternalDep, hasRecipeParent bool, rootID string) bool {
	for _, dep := range deps {
		if dep.Type == "parent-child" && hasRecipeParent {
			continue
		}
		if dep.DependsOnID == rootID {
			return true
		}
	}
	return false
}

func isTransientGraphApplyError(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	if !isGraphApplyErrorText(text) {
		return false
	}
	return strings.Contains(text, "i/o timeout") ||
		strings.Contains(text, "timed out after") ||
		strings.Contains(text, "deadline exceeded") ||
		strings.Contains(text, "invalid connection") ||
		strings.Contains(text, "bad connection") ||
		strings.Contains(text, "connection reset") ||
		strings.Contains(text, "broken pipe")
}

func isGraphApplyErrorText(text string) bool {
	return strings.Contains(text, "bd create --graph") ||
		strings.Contains(text, "native graph apply") ||
		strings.Contains(text, "failed to check for dependency cycle") ||
		strings.Contains(text, "graph create: adding edge") ||
		strings.Contains(text, "adding edge ")
}

func instantiateFragmentViaGraphApply(ctx context.Context, store beads.MoleculeTarget, applier beads.GraphApplyStore, recipe *formula.FragmentRecipe, opts FragmentOptions) (*FragmentResult, error) {
	graphApplyTracef("graph-apply fragment-enter root=%s applier=%T", opts.RootID, applier)
	plan, err := buildFragmentApplyPlan(store, recipe, opts)
	if err != nil {
		graphApplyTracef("graph-apply fragment-plan-error root=%s err=%v", opts.RootID, err)
		return nil, err
	}
	applied, err := applier.ApplyGraphPlan(ctx, plan)
	if err != nil {
		graphApplyTracef("graph-apply fragment-apply-error root=%s err=%v", opts.RootID, err)
		return nil, err
	}
	if err := beads.ValidateGraphApplyResult(plan, applied); err != nil {
		graphApplyTracef("graph-apply fragment-validate-error root=%s err=%v", opts.RootID, err)
		return nil, err
	}
	graphApplyTracef("graph-apply fragment-applied root=%s nodes=%d", opts.RootID, len(applied.IDs))
	return &FragmentResult{
		IDMapping: applied.IDs,
		Created:   len(applied.IDs),
	}, nil
}

// Routing fields the title-only guard below (#618) never covered — #5060.
var residualVarRoutingMetadataKeys = []string{
	beadmeta.RunTargetMetadataKey,
	beadmeta.RoutedToMetadataKey,
	beadmeta.ExecutionRoutedToMetadataKey,
	DeferredRoutedToMetadataKey,
	DeferredExecutionRoutedToMetadataKey,
}

func validateResidualRoutingVars(stepID string, metadata map[string]string) error {
	for _, key := range residualVarRoutingMetadataKeys {
		value := metadata[key]
		if !strings.Contains(value, "{{") {
			continue
		}
		if residual := formula.CheckResidualVars(value); len(residual) > 0 {
			return fmt.Errorf("step %q: metadata %s contains unresolved variable(s) %s — missing or misspelled --var(s)?", stepID, key, strings.Join(residual, ", "))
		}
	}
	return nil
}

func buildRecipeApplyPlan(recipe *formula.Recipe, opts Options) (*beads.GraphApplyPlan, bool, string, error) {
	if recipe == nil {
		return nil, false, "", fmt.Errorf("recipe is nil")
	}
	if len(recipe.Steps) == 0 {
		return nil, false, "", fmt.Errorf("recipe %q has no steps", recipe.Name)
	}
	if !opts.nativeStepTopologyPrepared {
		recipe = recipeWithNativeStepDependencies(recipe)
		opts.nativeStepTopologyPrepared = true
	}

	vars := applyVarDefaults(opts.Vars, recipe.Vars)
	priorityOverride := clonePriority(opts.PriorityOverride)
	graphWorkflow := preservesGraphActionTypes(recipe)
	rootKey := recipe.Steps[0].ID
	rootIncluded := false
	externalDepsByStep, err := groupExternalDeps(opts.ExternalDeps)
	if err != nil {
		return nil, false, "", err
	}
	recipeParentByStep := recipeParentDeps(recipe.Deps)

	plan := &beads.GraphApplyPlan{
		CommitMessage: fmt.Sprintf("gc: instantiate %s", recipe.Name),
		Nodes:         make([]beads.GraphApplyNode, 0, len(recipe.Steps)),
		Edges:         make([]beads.GraphApplyEdge, 0, len(recipe.Deps)+len(opts.ExternalDeps)),
	}

	for i, step := range recipe.Steps {
		if recipe.RootOnly && i > 0 {
			break
		}
		node, err := recipeStepToGraphNode(step, vars, priorityOverride)
		if err != nil {
			return nil, false, "", err
		}
		if opts.DeferAssignees {
			deferGraphNodeRouting(&node)
		}
		if step.IsRoot {
			rootIncluded = true
			if !opts.PreserveRootType && !preserveExecutableRootType(step) {
				node.Type = "molecule"
			}
			if opts.Title != "" {
				node.Title = formula.Substitute(opts.Title, vars)
			}
			if opts.ParentID != "" && step.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindWorkflow {
				node.ParentID = opts.ParentID
			}
			if opts.IdempotencyKey != "" {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string, 1)
				}
				node.Metadata["idempotency_key"] = opts.IdempotencyKey
			}
			if len(vars) > 0 {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string, len(vars))
				}
				for k, v := range vars {
					if v != "" {
						node.Metadata[formulaVarMetadataPrefix+k] = v
					}
				}
			}
			if recipe.ContentHash != "" {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string, 2)
				}
				node.Metadata[beadmeta.FormulaHashMetadataKey] = recipe.ContentHash
			}
			if recipe.FormulaSource != "" {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string, 1)
				}
				node.Metadata[beadmeta.FormulaSourceMetadataKey] = recipe.FormulaSource
			}
			if graphWorkflow && !recipe.RootOnly {
				if node.Metadata == nil {
					node.Metadata = make(map[string]string, 1)
				}
				node.Metadata[beadmeta.WorkflowExpandedMetadataKey] = "true"
			}
			node.Metadata = withRootMetadata(node.Metadata, opts.RootMetadata)
		} else {
			// graph.v2 workflows and their retry/Ralph attempt sub-recipes
			// use step beads as independently routable actionable work, not
			// scaffolding — skip the #1039 coercion so Ready() still surfaces
			// them for worker claim.
			if !graphWorkflow {
				node.Type = nonRootStepBeadType(node.Type)
			}
			if node.Metadata == nil {
				node.Metadata = make(map[string]string, 1)
			}
			if node.Metadata[beadmeta.StepRefMetadataKey] == "" {
				node.Metadata[beadmeta.StepRefMetadataKey] = step.ID
			}
			if (graphWorkflow || step.Metadata[beadmeta.KindMetadataKey] != "") && node.Metadata[beadmeta.RootBeadIDMetadataKey] == "" {
				if node.MetadataRefs == nil {
					node.MetadataRefs = make(map[string]string, 1)
				}
				node.MetadataRefs[beadmeta.RootBeadIDMetadataKey] = rootKey
			}
			if opts.stampAttachRootID {
				if node.MetadataRefs == nil {
					node.MetadataRefs = make(map[string]string, 1)
				}
				node.MetadataRefs[beadmeta.AttachRootIDMetadataKey] = rootKey
			}
			if logicalStepID, ok := logicalRecipeStepID(step); ok {
				if node.MetadataRefs == nil {
					node.MetadataRefs = make(map[string]string, 1)
				}
				node.MetadataRefs[beadmeta.LogicalBeadIDMetadataKey] = logicalStepID
			}
			if node.Assignee != "" {
				node.AssignAfterCreate = true
			}
		}
		for _, dep := range externalDepsByStep[step.ID] {
			if dep.Type == "parent-child" && recipeParentByStep[step.ID] != "" {
				continue
			}
			if dep.Type == "parent-child" {
				node.ParentID = dep.DependsOnID
			}
			plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
				FromKey: step.ID,
				ToID:    dep.DependsOnID,
				Type:    dep.Type,
			})
		}
		// Same residual-var guard as Instantiate — see #618.
		if strings.Contains(node.Title, "{{") {
			if residual := formula.CheckResidualVars(node.Title); len(residual) > 0 {
				return nil, false, "", fmt.Errorf("step %q: bead title contains unresolved variable(s) %s — missing or misspelled --var(s)?", step.ID, strings.Join(residual, ", "))
			}
		}
		// Same guard, extended to routing metadata — see #5060.
		if err := validateResidualRoutingVars(step.ID, node.Metadata); err != nil {
			return nil, false, "", err
		}
		if err := validateTimeoutMetadataVars(step.ID, node.Metadata); err != nil {
			return nil, false, "", err
		}

		plan.Nodes = append(plan.Nodes, node)
	}
	if !rootIncluded {
		return nil, false, "", fmt.Errorf("recipe %q root step was not included", recipe.Name)
	}

	included := make(map[string]bool, len(plan.Nodes))
	for _, node := range plan.Nodes {
		included[node.Key] = true
	}

	for _, dep := range recipe.Deps {
		if !included[dep.StepID] || !included[dep.DependsOnID] {
			continue
		}
		plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
			FromKey:  dep.StepID,
			ToKey:    dep.DependsOnID,
			Type:     dep.Type,
			Metadata: dep.Metadata,
		})
		if dep.Type == "parent-child" {
			setNodeParentRef(plan.Nodes, dep.StepID, dep.DependsOnID, "")
		}
	}

	// Connect non-root steps to the root via a non-blocking "tracks"
	// dependency, so the workflow's beads stay reachable from the root in
	// the dependency graph without making the root a readiness blocker for
	// finalizers and teardown work. Since beads 1.4.0, bd delete --cascade
	// follows only parent-child edges, so it no longer reaches steps through
	// these edges; gc's own workflow cleanup deletes explicit ids.
	if graphWorkflow && rootKey != "" {
		singleStep := graphWorkflowIsSingleStep(plan.Nodes, rootKey)
		for _, node := range plan.Nodes {
			if node.Key == rootKey {
				continue
			}
			// Single-step workflows deadlocked when the generated
			// workflow-finalize gained a "tracks" edge back to the root on top
			// of the compiler's own root -> workflow-finalize edge
			// (addWorkflowRootDeps): the pair closed a mutual finalize <-> root
			// cycle that neither controller-managed bead could break — both
			// stayed open forever (su-mla5h). The root already reaches the
			// finalizer through that edge and the finalizer carries
			// gc.root_bead_id, so the ownership tracks edge is redundant here.
			// Multi-step workflows keep the tracks edge unchanged.
			if singleStep && node.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
				continue
			}
			if graphApplyPlanHasEdgeFromKeyToTarget(plan.Edges, node.Key, rootKey, "") {
				continue
			}
			plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
				FromKey: node.Key,
				ToKey:   rootKey,
				Type:    "tracks",
			})
		}
	}

	return plan, graphWorkflow, rootKey, nil
}

func deferGraphNodeRouting(node *beads.GraphApplyNode) {
	if node.Assignee != "" {
		ensureGraphNodeMetadata(node)
		node.Metadata[DeferredAssigneeMetadataKey] = node.Assignee
		node.Assignee = ""
		node.AssignAfterCreate = false
	}
	deferGraphNodeMetadataValue(node, beadmeta.RoutedToMetadataKey, DeferredRoutedToMetadataKey)
	deferGraphNodeMetadataValue(node, beadmeta.ExecutionRoutedToMetadataKey, DeferredExecutionRoutedToMetadataKey)
}

func deferGraphNodeMetadataValue(node *beads.GraphApplyNode, sourceKey, deferredKey string) {
	if node.Metadata == nil {
		return
	}
	if value := node.Metadata[sourceKey]; value != "" {
		node.Metadata[deferredKey] = value
		delete(node.Metadata, sourceKey)
	}
}

func ensureGraphNodeMetadata(node *beads.GraphApplyNode) {
	if node.Metadata == nil {
		node.Metadata = make(map[string]string, 1)
	}
}

// graphWorkflowIsSingleStep reports whether a graph workflow plan carries a
// single worker-executed step. Control beads (workflow-finalize, scope-check,
// fanout, ...) and spec sidecars are compiler-generated scaffolding, not
// authored work, so they are excluded from the count. A single-step workflow
// is the shape that deadlocks on the generated finalize <-> root edge pair
// (su-mla5h).
func graphWorkflowIsSingleStep(nodes []beads.GraphApplyNode, rootKey string) bool {
	workSteps := 0
	for _, node := range nodes {
		if node.Key == rootKey {
			continue
		}
		kind := node.Metadata[beadmeta.KindMetadataKey]
		if beadmeta.IsControlKind(kind) || kind == beadmeta.KindSpec {
			continue
		}
		workSteps++
		if workSteps > 1 {
			return false
		}
	}
	return workSteps == 1
}

func graphApplyPlanHasEdgeFromKeyToTarget(edges []beads.GraphApplyEdge, fromKey, toKey, toID string) bool {
	for _, edge := range edges {
		if edge.FromKey != fromKey {
			continue
		}
		if toKey != "" && edge.ToKey == toKey {
			return true
		}
		if toID != "" && edge.ToID == toID {
			return true
		}
	}
	return false
}

func buildFragmentApplyPlan(store beads.MoleculeTarget, recipe *formula.FragmentRecipe, opts FragmentOptions) (*beads.GraphApplyPlan, error) {
	if recipe == nil {
		return nil, fmt.Errorf("recipe is nil")
	}
	if opts.RootID == "" {
		return nil, fmt.Errorf("fragment instantiation requires RootID")
	}
	if len(recipe.Steps) == 0 {
		return &beads.GraphApplyPlan{}, nil
	}
	if !opts.nativeStepTopologyPrepared {
		recipe = fragmentRecipeWithNativeStepDependencies(recipe)
		if err := applyExternalNativeStepDependencies(store, opts.RootID, recipe.Steps, opts.ExternalDeps); err != nil {
			return nil, err
		}
		opts.nativeStepTopologyPrepared = true
	}

	existingLogicalBeadIDs, err := existingLogicalBeadIDIndex(store, opts.RootID)
	if err != nil {
		return nil, fmt.Errorf("indexing existing logical beads: %w", err)
	}
	priorityOverride := clonePriority(opts.PriorityOverride)
	if priorityOverride == nil {
		root, err := store.Get(opts.RootID)
		if err != nil {
			return nil, fmt.Errorf("loading root bead %s: %w", opts.RootID, err)
		}
		priorityOverride = clonePriority(root.Priority)
	}
	vars := applyVarDefaults(opts.Vars, recipe.Vars)
	externalDepsByStep, err := groupExternalDeps(opts.ExternalDeps)
	if err != nil {
		return nil, err
	}
	recipeParentByStep := recipeParentDeps(recipe.Deps)

	plan := &beads.GraphApplyPlan{
		CommitMessage: fmt.Sprintf("gc: instantiate fragment into %s", opts.RootID),
		Nodes:         make([]beads.GraphApplyNode, 0, len(recipe.Steps)),
		Edges:         make([]beads.GraphApplyEdge, 0, len(recipe.Deps)+len(opts.ExternalDeps)),
	}

	for _, step := range recipe.Steps {
		node, err := recipeStepToGraphNode(step, vars, priorityOverride)
		if err != nil {
			return nil, err
		}
		// Fragment entries stay "task" — unlike formula scaffolding steps,
		// fanout-expanded fragment nodes are actionable work that pool
		// workers claim from `bd ready`. Do not apply nonRootStepBeadType
		// here (#1039).
		if node.Metadata == nil {
			node.Metadata = make(map[string]string, 2)
		}
		if node.Metadata[beadmeta.StepRefMetadataKey] == "" {
			node.Metadata[beadmeta.StepRefMetadataKey] = step.ID
		}
		node.Metadata[beadmeta.RootBeadIDMetadataKey] = opts.RootID
		if logicalStepID, ok := logicalRecipeStepID(step); ok {
			if existingLogicalBeadID := existingLogicalBeadIDs[logicalStepID]; existingLogicalBeadID != "" {
				node.Metadata[beadmeta.LogicalBeadIDMetadataKey] = existingLogicalBeadID
			} else {
				if node.MetadataRefs == nil {
					node.MetadataRefs = make(map[string]string, 1)
				}
				node.MetadataRefs[beadmeta.LogicalBeadIDMetadataKey] = logicalStepID
			}
		}
		if node.Assignee != "" {
			node.AssignAfterCreate = true
		}
		for _, dep := range externalDepsByStep[step.ID] {
			if dep.Type == "parent-child" && recipeParentByStep[step.ID] != "" {
				continue
			}
			if dep.Type == "parent-child" {
				node.ParentID = dep.DependsOnID
			}
			plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
				FromKey: step.ID,
				ToID:    dep.DependsOnID,
				Type:    dep.Type,
			})
		}
		// Same residual-var guard as buildRecipeApplyPlan — see #618.
		if strings.Contains(node.Title, "{{") {
			if residual := formula.CheckResidualVars(node.Title); len(residual) > 0 {
				return nil, fmt.Errorf("step %q: bead title contains unresolved variable(s) %s — missing or misspelled --var(s)?", step.ID, strings.Join(residual, ", "))
			}
		}
		// Same guard, extended to routing metadata — see #5060.
		if err := validateResidualRoutingVars(step.ID, node.Metadata); err != nil {
			return nil, err
		}
		if err := validateTimeoutMetadataVars(step.ID, node.Metadata); err != nil {
			return nil, err
		}

		plan.Nodes = append(plan.Nodes, node)
	}

	for _, dep := range recipe.Deps {
		plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
			FromKey:  dep.StepID,
			ToKey:    dep.DependsOnID,
			Type:     dep.Type,
			Metadata: dep.Metadata,
		})
		if dep.Type == "parent-child" {
			setNodeParentRef(plan.Nodes, dep.StepID, dep.DependsOnID, "")
		}
	}

	// Connect fragment steps to the root via a non-blocking dependency so
	// they stay reachable from the root in the dependency graph without
	// introducing artificial blockers (bd delete --cascade follows only
	// parent-child edges since beads 1.4.0).
	if opts.RootID != "" {
		for _, node := range plan.Nodes {
			if graphApplyPlanHasEdgeFromKeyToTarget(plan.Edges, node.Key, "", opts.RootID) {
				continue
			}
			plan.Edges = append(plan.Edges, beads.GraphApplyEdge{
				FromKey: node.Key,
				ToID:    opts.RootID,
				Type:    "tracks",
			})
		}
	}

	return plan, nil
}

func recipeStepToGraphNode(step formula.RecipeStep, vars map[string]string, priorityOverride *int) (beads.GraphApplyNode, error) { //nolint:unparam // error return reserved for future validation
	b := stepToBead(step, vars, priorityOverride)
	return beads.GraphApplyNode{
		Key:         step.ID,
		Title:       b.Title,
		Type:        b.Type,
		Priority:    clonePriority(b.Priority),
		Description: b.Description,
		Assignee:    b.Assignee,
		From:        b.From,
		Labels:      slices.Clone(b.Labels),
		Metadata:    maps.Clone(b.Metadata),
	}, nil
}

func setNodeParentRef(nodes []beads.GraphApplyNode, stepID, parentKey, parentID string) {
	for i := range nodes {
		if nodes[i].Key != stepID {
			continue
		}
		if parentKey != "" {
			nodes[i].ParentKey = parentKey
			nodes[i].ParentID = ""
		}
		if parentID != "" {
			nodes[i].ParentID = parentID
		}
		return
	}
}
