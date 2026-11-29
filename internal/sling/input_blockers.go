package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// inputBlockerPlan is how a graph.v2 workflow slung onto an input bead waits
// for that input's open blockers: the create-time edges its steps carry, and
// the cross-store gates minted for them that the caller must adopt once the
// workflow root exists, or discard when no new workflow is launched.
type inputBlockerPlan struct {
	ExternalDeps []molecule.ExternalDep
	PendingGates []string
}

// planInputBlockers reads the ready-blocking dependencies of the slung input
// bead inputID and returns the edges every non-root step of recipe carries so
// the workflow is not claimable while the input itself is not. The root gets
// none: it is promoted in_progress at launch and is never the claimed unit.
//
// On a single-store city each blocker edge is copied as written, so the store
// judges a step exactly as it judges the input (bd gates, waits-for, a closed
// blocked outcome, external refs). On a split city a blocker the graph store
// cannot hold is mirrored by a pending cross-store gate in the graph store
// (dispatch.NewPendingCrossStoreGate), which the controller's release pass
// closes when the blocker is satisfied; a blocker already satisfied gets no
// edge. On error, every gate minted so far is discarded.
func planInputBlockers(deps SlingDeps, recipe *formula.Recipe, inputID string) (inputBlockerPlan, error) {
	var plan inputBlockerPlan
	if recipe == nil || len(recipe.Steps) < 2 {
		return plan, nil
	}
	inputDeps, err := deps.Store.DepList(inputID, "down")
	if err != nil {
		return plan, fmt.Errorf("reading the blockers of %s: %w", inputID, err)
	}
	split := !beads.SameStore(deps.Store, deps.GraphStore)
	var targets []inputBlockerEdge
	seen := make(map[inputBlockerEdge]bool)
	for _, dep := range inputDeps {
		if !beads.IsReadyBlockingDependencyType(dep.Type) {
			continue
		}
		edge := inputBlockerEdge{target: strings.TrimSpace(dep.DependsOnID), depType: dep.Type}
		if edge.target == "" || edge.target == inputID || seen[edge] {
			continue
		}
		seen[edge] = true
		if split {
			edge, err = splitInputBlockerEdge(deps, edge, &plan)
			if err != nil {
				return plan, errors.Join(err, discardPendingGates(deps, &plan))
			}
			if edge.target == "" {
				continue
			}
		}
		targets = append(targets, edge)
	}
	if len(targets) == 0 {
		return plan, nil
	}
	rootID := recipe.RootStep().ID
	for _, step := range recipe.Steps {
		if step.ID == rootID {
			continue
		}
		for _, edge := range targets {
			plan.ExternalDeps = append(plan.ExternalDeps, molecule.ExternalDep{
				StepID:      step.ID,
				DependsOnID: edge.target,
				Type:        edge.depType,
			})
		}
	}
	return plan, nil
}

// inputBlockerEdge is one blocker a workflow step waits on: the bead it names
// in the graph store and the dependency type it carries.
type inputBlockerEdge struct {
	target  string
	depType string
}

// splitInputBlockerEdge maps a blocker of the input onto an edge the graph
// store can hold, as the drain classifies its members' blockers: an external
// capability never blocks, a blocker the graph store holds is co-resident and
// kept, a blocker the work store holds satisfied needs nothing, and any other
// (held open, closed blocked, or not found) is mirrored by a pending
// cross-store gate. It returns a zero edge when the step needs no edge.
func splitInputBlockerEdge(deps SlingDeps, edge inputBlockerEdge, plan *inputBlockerPlan) (inputBlockerEdge, error) {
	target, capability := beads.ExternalBlockerTarget(edge.target)
	if capability || target == "" {
		return inputBlockerEdge{}, nil
	}
	if _, err := deps.GraphStore.Get(target); err == nil {
		return inputBlockerEdge{target: target, depType: edge.depType}, nil
	} else if !errors.Is(err, beads.ErrNotFound) {
		return inputBlockerEdge{}, fmt.Errorf("reading blocker %s in the graph store: %w", target, err)
	}
	blocker, err := deps.Store.Get(target)
	switch {
	case err == nil:
		if beads.DependencySatisfied(blocker.Status, beads.ReadinessWorkOutcome(blocker.Metadata)) {
			return inputBlockerEdge{}, nil
		}
	case !errors.Is(err, beads.ErrNotFound):
		return inputBlockerEdge{}, fmt.Errorf("reading blocker %s: %w", target, err)
	}
	gate, err := deps.GraphStore.Create(dispatch.NewPendingCrossStoreGate(target))
	if err != nil {
		return inputBlockerEdge{}, fmt.Errorf("minting the cross-store gate for blocker %s: %w", target, err)
	}
	plan.PendingGates = append(plan.PendingGates, gate.ID)
	return inputBlockerEdge{target: gate.ID, depType: "blocks"}, nil
}

// adoptPendingGates hands every gate the plan minted to the launched workflow
// root rootID, so the gates retire with it.
func adoptPendingGates(deps SlingDeps, plan inputBlockerPlan, rootID string) error {
	if len(plan.PendingGates) == 0 {
		return nil
	}
	root, err := deps.GraphStore.Get(rootID)
	if err != nil {
		return fmt.Errorf("reading workflow root %s to adopt its cross-store gates: %w", rootID, err)
	}
	for _, gateID := range plan.PendingGates {
		if err := dispatch.AdoptCrossStoreGate(deps.GraphStore, gateID, root); err != nil {
			return err
		}
	}
	return nil
}

// mintedGateRetireReason is why a launch that never handed its minted gate to
// a live workflow root closes it: an ownerless open gate would otherwise hold
// the launched steps back forever, waiting on a launch that no longer exists.
// The close reads as the controller's (a state marker, not a bare reason).
const mintedGateRetireReason = "the workflow launch that minted this gate did not take it"

// discardPendingGates retires every gate the plan minted, for a sling that
// launched no new workflow, and forgets them.
func discardPendingGates(deps SlingDeps, plan *inputBlockerPlan) error {
	var errs []error
	for _, gateID := range plan.PendingGates {
		if err := dispatch.RetireCrossStoreGate(deps.GraphStore, gateID, mintedGateRetireReason); err != nil {
			errs = append(errs, err)
		}
	}
	plan.PendingGates = nil
	return errors.Join(errs...)
}

// abandonGatedGraphV2Launch undoes a launch that minted cross-store gates and
// failed after its new workflow root rootID was created: it rolls back a
// --force replacement, closes the new workflow's subtree so no step is left
// claimable once its gates go, and only then discards the gates. It returns
// launchErr joined with every cleanup failure.
func abandonGatedGraphV2Launch(deps SlingDeps, rootID string, replaced graphV2ReplacementSnapshot, plan *inputBlockerPlan, launchErr error) error {
	errs := []error{launchErr}
	if err := rollbackGraphV2ReplacementLaunch(deps.GraphStore, rootID, replaced); err != nil {
		errs = append(errs, err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(deps.GraphStore), rootID); err != nil {
		errs = append(errs, fmt.Errorf("closing abandoned workflow %s: %w", rootID, err))
	}
	errs = append(errs, discardPendingGates(deps, plan))
	return errors.Join(errs...)
}
