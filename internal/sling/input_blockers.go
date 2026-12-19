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

// planInputBlockers reads the direct ready-blocking dependencies (blocks,
// conditional-blocks, waits-for) of the slung input bead inputID and returns
// the edges every non-root step of recipe carries so the workflow is not
// claimable while those edges hold the input. The root gets none: it is
// promoted in_progress at launch and is never the claimed unit. Blockedness
// the input only inherits from a blocked parent (bd holds a child of a
// blocked parent with no edge of its own) is not mirrored.
//
// On a single-store city each edge is copied as written, so the store judges
// a step on the same target, by the same rule, as the input. gc's Dep carries
// no edge payload, so a waits-for copy loses its gate setting: bd judges it as
// an all-children wait on the same spawner, which is the input's own wait for
// an all-children gate and holds the steps until every child closes for an
// any-children one.
//
// On a split city gc's ready judges a blocker the input's work store does not
// hold by its status in every store that holds it (internal/readywork), and a
// step waits on it the same way: through a blocks edge onto it where the graph
// store holds it, and otherwise through a pending cross-store gate
// (dispatch.NewPendingCrossStoreGate) that the controller's release pass
// closes by that rule. A blocks or conditional-blocks blocker the work store
// holds waits on its status too, and is mirrored by a gate unless already
// satisfied. A waits-for blocker the work store holds is judged there on the
// spawner's children, which no status wait reproduces, so the sling is
// refused (errSplitInputWaitsFor). On error, the gates minted so far are
// discarded.
func planInputBlockers(deps SlingDeps, recipe *formula.Recipe, inputID string) (inputBlockerPlan, error) {
	var plan inputBlockerPlan
	if recipe == nil || len(recipe.Steps) < 2 {
		return plan, nil
	}
	split := !beads.SameStore(deps.Store, deps.GraphStore)
	edges, err := readInputBlockers(deps.Store, inputID, split)
	if err != nil {
		return plan, err
	}
	if split {
		if edges, err = splitInputBlockers(deps, inputID, edges, &plan); err != nil {
			return plan, err
		}
	}
	plan.ExternalDeps = stepBlockerDeps(recipe, edges)
	return plan, nil
}

// inputBlockerEdge is one blocker a workflow step waits on: the bead it names
// in the graph store and the dependency type it carries.
type inputBlockerEdge struct {
	target  string
	depType string
}

// readInputBlockers returns the input's direct ready-blocking edges, each
// once. A split city reads them as the work store holds them
// (inputDownEdges), since there an edge to a bead that store has no row for
// still holds the input. A single-store city copies what DepList answers: on
// bd that leaves out an edge to a bead the store has no row for, which bd
// never blocks on.
func readInputBlockers(store beads.WorkStore, inputID string, split bool) ([]inputBlockerEdge, error) {
	var raw []beads.Dep
	var err error
	if split {
		raw, err = inputDownEdges(store, inputID)
	} else {
		raw, err = store.DepList(inputID, "down")
	}
	if err != nil {
		return nil, fmt.Errorf("reading the blockers of %s: %w", inputID, err)
	}
	var edges []inputBlockerEdge
	seen := make(map[inputBlockerEdge]bool, len(raw))
	for _, dep := range raw {
		edge := inputBlockerEdge{target: strings.TrimSpace(dep.DependsOnID), depType: dep.Type}
		if !beads.IsReadyBlockingDependencyType(edge.depType) || edge.target == "" || edge.target == inputID || seen[edge] {
			continue
		}
		seen[edge] = true
		edges = append(edges, edge)
	}
	return edges, nil
}

// inputDownEdges reads the input's down edges as its store holds them, an
// edge to a bead the store has no row for included. It reads through the
// store's batched read, which on bd is bd's raw dependency records: bd's
// one-row `bd dep list` joins each edge onto the bead it names and drops
// exactly those edges. A store without the batch, or a backend that refuses
// it (beads.ErrDepListBatchUnsupported), is read with DepList, as gc's ready
// reads the input there (readywork's legDeps), so the steps wait on the edges
// the input's own verdict reads.
func inputDownEdges(store beads.WorkStore, inputID string) ([]beads.Dep, error) {
	if batch, ok := beads.DepListBatchFor(store); ok {
		edges, err := batch.DepListBatch([]string{inputID})
		if err == nil {
			return edges[inputID], nil
		}
		if !errors.Is(err, beads.ErrDepListBatchUnsupported) {
			return nil, err
		}
	}
	return store.DepList(inputID, "down")
}

// splitInputBlockers maps the input's blockers onto edges the graph store can
// hold (planInputBlockers) and mints the cross-store gates they need, one per
// blocker however many edges name it. Every blocker is judged before the
// first gate is minted, so a refused sling mints none; a failed mint discards
// the gates minted so far.
func splitInputBlockers(deps SlingDeps, inputID string, blockers []inputBlockerEdge, plan *inputBlockerPlan) ([]inputBlockerEdge, error) {
	var edges []inputBlockerEdge
	var gated []string
	seen := make(map[string]bool, len(blockers))
	for _, blocker := range blockers {
		target, gate, err := judgeSplitInputBlocker(deps, inputID, blocker)
		if err != nil {
			return nil, err
		}
		if target == "" || seen[target] {
			continue
		}
		seen[target] = true
		if gate {
			gated = append(gated, target)
			continue
		}
		edges = append(edges, inputBlockerEdge{target: target, depType: "blocks"})
	}
	for _, blockerID := range gated {
		gate, err := deps.GraphStore.Create(dispatch.NewPendingCrossStoreGate(blockerID))
		if err != nil {
			return nil, errors.Join(fmt.Errorf("minting the cross-store gate for blocker %s: %w", blockerID, err), discardPendingGates(deps, plan))
		}
		plan.PendingGates = append(plan.PendingGates, gate.ID)
		edges = append(edges, inputBlockerEdge{target: gate.ID, depType: "blocks"})
	}
	return edges, nil
}

// judgeSplitInputBlocker decides what the steps wait on for one blocker of
// the input on a split city: the blocker's bead id and whether a gate must
// mirror it, or "" when nothing holds them. As the drain classifies its
// members' blockers, an external capability never blocks, a blocker the
// graph store holds is waited on directly, one the work store holds is
// mirrored unless already satisfied, and any other (held in another store, or
// in none) is mirrored and left to the release pass, which reads every store.
// A waits-for blocker the work store holds is refused (errSplitInputWaitsFor).
func judgeSplitInputBlocker(deps SlingDeps, inputID string, blocker inputBlockerEdge) (string, bool, error) {
	target, capability := beads.ExternalBlockerTarget(blocker.target)
	if capability || target == "" || target == inputID {
		return "", false, nil
	}
	if _, err := deps.GraphStore.Get(target); err == nil {
		return target, false, nil
	} else if !errors.Is(err, beads.ErrNotFound) {
		return "", false, fmt.Errorf("reading blocker %s in the graph store: %w", target, err)
	}
	held, err := deps.Store.Get(target)
	switch {
	case errors.Is(err, beads.ErrNotFound):
		return target, true, nil
	case err != nil:
		return "", false, fmt.Errorf("reading blocker %s: %w", target, err)
	case blocker.depType == "waits-for":
		return "", false, fmt.Errorf("%s waits for %s through a waits-for edge, a wait the work store opens on %s's children: %w", inputID, target, target, errSplitInputWaitsFor)
	case beads.DependencySatisfied(held.Status, beads.ReadinessWorkOutcome(held.Metadata)):
		return "", false, nil
	}
	return target, true, nil
}

// stepBlockerDeps fans edges out onto every non-root step of recipe.
func stepBlockerDeps(recipe *formula.Recipe, edges []inputBlockerEdge) []molecule.ExternalDep {
	if len(edges) == 0 {
		return nil
	}
	rootID := recipe.RootStep().ID
	var out []molecule.ExternalDep
	for _, step := range recipe.Steps {
		if step.ID == rootID {
			continue
		}
		for _, edge := range edges {
			out = append(out, molecule.ExternalDep{StepID: step.ID, DependsOnID: edge.target, Type: edge.depType})
		}
	}
	return out
}

// errSplitInputWaitsFor refuses a split-city sling whose input waits on a
// spawner its own work store holds through a waits-for edge. bd opens that
// wait on the spawner's children, whatever the spawner's own status, and a
// cross-store gate opens only on its blocker's status, so no gate can hold the
// workflow's steps exactly while the input is held.
var errSplitInputWaitsFor = errors.New("a split city's workflow steps can wait on a work-store blocker only by its status, so they cannot hold for this wait; remove the edge, or make it a blocks edge if the input waits for the spawner itself to close")

// settleMintedInputGates hands the gates plan minted to the workflow root the
// pour launched, or retires them when it launched none: an existing live root
// was reused (Created == 0), so no step waits on them. A failed handoff
// abandons the new launch (abandonGatedGraphV2Launch). A failed retire is
// returned as a warning, since the gates hold nothing back.
func settleMintedInputGates(deps SlingDeps, plan *inputBlockerPlan, launched *molecule.Result, replaced graphV2ReplacementSnapshot) ([]string, error) {
	if launched.Created == 0 {
		if err := discardPendingGates(deps, plan); err != nil {
			return []string{err.Error()}, nil
		}
		return nil, nil
	}
	if err := adoptPendingGates(deps, *plan, launched.RootID); err != nil {
		return nil, abandonGatedGraphV2Launch(deps, launched.RootID, replaced, plan, err)
	}
	return nil, nil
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
// --force replacement, closes the new workflow's subtree, and discards the
// gates only once that close succeeds. A subtree that does not close keeps
// its gates, which are all that still holds its open steps: an adopted gate
// retires once its owner closes, and any gate releases once its blocker does.
// It returns launchErr joined with every cleanup failure.
func abandonGatedGraphV2Launch(deps SlingDeps, rootID string, replaced graphV2ReplacementSnapshot, plan *inputBlockerPlan, launchErr error) error {
	errs := []error{launchErr}
	if err := rollbackGraphV2ReplacementLaunch(deps.GraphStore, rootID, replaced); err != nil {
		errs = append(errs, err)
	}
	if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(deps.GraphStore), rootID); err != nil {
		errs = append(errs, fmt.Errorf("closing abandoned workflow %s (its cross-store gates %s stay open to hold its steps): %w", rootID, strings.Join(plan.PendingGates, ", "), err))
		return errors.Join(errs...)
	}
	errs = append(errs, discardPendingGates(deps, plan))
	return errors.Join(errs...)
}
