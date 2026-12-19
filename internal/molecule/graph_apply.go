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

// graphApplyAttempt is the plan one instantiateViaGraphApply call built,
// kept so a caller can map an attempt that landed despite an error.
type graphApplyAttempt struct {
	plan          *beads.GraphApplyPlan
	graphWorkflow bool
	rootKey       string
}

func instantiateViaGraphApply(ctx context.Context, applier beads.GraphApplyStore, recipe *formula.Recipe, opts Options) (*Result, graphApplyAttempt, error) {
	graphApplyTracef("graph-apply enter recipe=%s applier=%T", recipe.Name, applier)
	plan, graphWorkflow, rootKey, err := buildRecipeApplyPlan(recipe, opts)
	if err != nil {
		graphApplyTracef("graph-apply plan-error recipe=%s err=%v", recipe.Name, err)
		return nil, graphApplyAttempt{}, err
	}
	attempt := graphApplyAttempt{plan: plan, graphWorkflow: graphWorkflow, rootKey: rootKey}
	applied, err := applier.ApplyGraphPlan(ctx, plan)
	if err != nil {
		graphApplyTracef("graph-apply apply-error recipe=%s err=%v", recipe.Name, err)
		return nil, attempt, err
	}
	if err := beads.ValidateGraphApplyResult(plan, applied); err != nil {
		graphApplyTracef("graph-apply validate-error recipe=%s err=%v", recipe.Name, err)
		return nil, attempt, err
	}
	graphApplyTracef("graph-apply applied recipe=%s nodes=%d", recipe.Name, len(applied.IDs))
	rootID := applied.IDs[rootKey]
	if rootID == "" {
		return nil, attempt, fmt.Errorf("graph apply result missing root ID for %q", rootKey)
	}
	return &Result{
		RootID:        rootID,
		GraphWorkflow: graphWorkflow,
		IDMapping:     applied.IDs,
		Created:       len(applied.IDs),
	}, attempt, nil
}

// adoptLandedGraphApplyAttempt runs after a graph-apply attempt failed with a
// transient error, before anything is written again. Such an error means the
// outcome is unknown: the runner killed the client, but its transaction may
// have committed. It looks up the root that carries this Instantiate call's
// instantiation ID. It returns (nil, nil) when no attempt landed and the
// caller may write again. It adopts the root when exactly one landed. It
// returns an error when several landed or the lookup fails, because writing
// again could then add a duplicate workflow.
func adoptLandedGraphApplyAttempt(store beads.MoleculeTarget, recipe *formula.Recipe, attempt graphApplyAttempt, instantiationID string, applyErr error) (*Result, error) {
	found, err := store.List(beads.ListQuery{
		Metadata: map[string]string{beadmeta.InstantiationIDMetadataKey: instantiationID},
		TierMode: beads.TierBoth,
		// A caching store never refreshes a batch whose apply returned an
		// error, so only a read of the backing store can see it.
		Live: true,
	})
	if err != nil {
		return nil, errors.Join(applyErr, fmt.Errorf("checking whether graph apply for recipe %q landed: %w", recipe.Name, err))
	}
	var roots []beads.Bead
	for _, b := range found {
		if b.Metadata[beadmeta.InstantiationIDMetadataKey] != instantiationID ||
			b.Status == "closed" ||
			b.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
			continue
		}
		roots = append(roots, b)
	}
	switch len(roots) {
	case 0:
		return nil, nil
	case 1:
	default:
		ids := make([]string, 0, len(roots))
		for _, root := range roots {
			ids = append(ids, root.ID)
		}
		return nil, fmt.Errorf("graph apply for recipe %q landed %d live roots carrying %s %s: %s",
			recipe.Name, len(roots), beadmeta.InstantiationIDMetadataKey, instantiationID, strings.Join(ids, ", "))
	}
	root := roots[0]
	graphApplyTracef("graph-apply adopted-landed-attempt recipe=%s root=%s err=%v", recipe.Name, root.ID, applyErr)
	idMapping := landedGraphApplyIDMapping(store, recipe, attempt, root)
	created := len(idMapping)
	if attempt.plan != nil {
		// ApplyGraphPlan is all-or-nothing: the landed root means every
		// planned bead landed with it, including the ones left unmapped.
		created = len(attempt.plan.Nodes)
	}
	return &Result{
		RootID:        root.ID,
		GraphWorkflow: attempt.graphWorkflow,
		IDMapping:     idMapping,
		Created:       created,
	}, nil
}

// landedGraphApplyIDMapping maps the nodes of an attempt's plan to the beads
// of the landed root. The root key maps to root; each other node maps to the
// one bead under root whose step ref matches the node's planned step ref. A
// ref that no bead, or several beads or plan nodes, share is left out. A
// failed member read is traced and yields the root-only mapping: the batch
// exists, and RootID is what every caller depends on.
func landedGraphApplyIDMapping(store beads.MoleculeTarget, recipe *formula.Recipe, attempt graphApplyAttempt, root beads.Bead) map[string]string {
	idMapping := map[string]string{attempt.rootKey: root.ID}
	if attempt.plan == nil {
		return idMapping
	}
	keysByRef := make(map[string][]string, len(attempt.plan.Nodes))
	for _, node := range attempt.plan.Nodes {
		if node.Key == attempt.rootKey {
			continue
		}
		ref := strings.TrimSpace(node.Metadata[beadmeta.StepRefMetadataKey])
		if ref == "" {
			ref = node.Key
		}
		keysByRef[ref] = append(keysByRef[ref], node.Key)
	}
	if len(keysByRef) == 0 {
		return idMapping
	}
	members, err := store.List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
		Live:          true,
	})
	if err != nil {
		graphApplyTracef("graph-apply adopted-landed-attempt mapping-error recipe=%s root=%s err=%v", recipe.Name, root.ID, err)
		return idMapping
	}
	idsByRef := make(map[string][]string, len(members))
	for _, b := range members {
		if b.ID == root.ID ||
			b.Metadata[beadmeta.RootBeadIDMetadataKey] != root.ID ||
			b.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
			continue
		}
		if ref := strings.TrimSpace(b.Metadata[beadmeta.StepRefMetadataKey]); ref != "" {
			idsByRef[ref] = append(idsByRef[ref], b.ID)
		}
	}
	for ref, keys := range keysByRef {
		ids := idsByRef[ref]
		if len(keys) != 1 || len(ids) != 1 {
			continue
		}
		idMapping[keys[0]] = ids[0]
	}
	return idMapping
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
			if opts.instantiationID != "" {
				ensureGraphNodeMetadata(&node)
				node.Metadata[beadmeta.InstantiationIDMetadataKey] = opts.instantiationID
			}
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
