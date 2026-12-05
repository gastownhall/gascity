package sling

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// WorkflowReplacementHeldError reports a forced relaunch refused because a
// worker holds a step of the live root it would supersede: closing that root
// would close held work, and launching beside it would start a second
// executor for the same input.
type WorkflowReplacementHeldError struct {
	BeadID     string
	WorkflowID string
	HeldSteps  []string
}

func (e *WorkflowReplacementHeldError) Error() string {
	return fmt.Sprintf("cannot replace workflow %s on %s: step(s) %s held by a worker; let them finish or release them before --force",
		e.WorkflowID, e.BeadID, strings.Join(e.HeldSteps, ", "))
}

// supersededWorkflow is a live convoy-first root a forced relaunch replaces,
// with the open members closed when it was retired (for rollback).
type supersededWorkflow struct {
	root      beads.Bead
	snapshots []sourceworkflow.WorkflowBeadSnapshot
}

// heldWorkflowSteps returns the members of rootID's subtree, the root aside,
// that a worker holds (in_progress or hooked).
func heldWorkflowSteps(store beads.GraphStore, rootID string) ([]string, error) {
	subtree, err := molecule.ListSubtree(beads.GraphMolecule(store), rootID)
	if err != nil {
		return nil, err
	}
	var held []string
	for _, b := range subtree {
		if b.ID != rootID && (b.Status == "in_progress" || b.Status == "hooked") {
			held = append(held, b.ID)
		}
	}
	return held, nil
}

// refuseHeldReplacement returns a *WorkflowReplacementHeldError when a worker
// holds a step of root, and a plain error when its subtree cannot be read:
// neither leaves the root safe to supersede.
func refuseHeldReplacement(store beads.GraphStore, beadID string, root beads.Bead) error {
	held, err := heldWorkflowSteps(store, root.ID)
	if err != nil {
		return fmt.Errorf("reading the subtree of workflow %s on %s before replacing it: %w", root.ID, beadID, err)
	}
	if len(held) > 0 {
		return &WorkflowReplacementHeldError{BeadID: beadID, WorkflowID: root.ID, HeldSteps: held}
	}
	return nil
}

// convoyFirstReplacementRoots returns the live same-formula convoy-first
// roots a forced relaunch of formulaName on beadID replaces, refusing when
// any of them holds a step or cannot be read. A convoy-first root is keyed on
// the synthetic input convoy its own launch minted, so the root-key
// replacement never finds it; this is its replacement edge.
func convoyFirstReplacementRoots(deps SlingDeps, beadID, formulaName string) ([]beads.Bead, error) {
	roots, err := liveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, beadID, formulaName)
	if err != nil {
		return nil, fmt.Errorf("list convoy-tracked live workflows for %s: %w", beadID, err)
	}
	for _, root := range roots {
		if err := refuseHeldReplacement(deps.GraphStore, beadID, root); err != nil {
			return nil, err
		}
	}
	return roots, nil
}

// retireSupersededWorkflows closes the subtree of each root replacementID
// supersedes, re-checking under the launch lock, after the replacement was
// minted, that no worker claimed one of its steps meanwhile. Any refusal or
// failure closes the unstarted replacement and restores what was retired, so
// either the replacement alone stays live or the originals do.
func retireSupersededWorkflows(store beads.GraphStore, beadID, replacementID string, roots []beads.Bead) ([]supersededWorkflow, error) {
	var retired []supersededWorkflow
	for _, root := range roots {
		err := refuseHeldReplacement(store, beadID, root)
		var snapshots []sourceworkflow.WorkflowBeadSnapshot
		if err == nil {
			snapshots, err = closeReplacedGraphV2Root(store, root.ID)
		}
		if err != nil {
			return nil, errors.Join(err, abandonReplacement(store, replacementID, retired))
		}
		retired = append(retired, supersededWorkflow{root: root, snapshots: snapshots})
	}
	return retired, nil
}

// abandonReplacement closes the replacement root and restores the roots it
// had superseded.
func abandonReplacement(store beads.GraphStore, replacementID string, retired []supersededWorkflow) error {
	var errs []error
	if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(store), replacementID); err != nil {
		errs = append(errs, fmt.Errorf("close replacement workflow %s: %w", replacementID, err))
	}
	for _, s := range retired {
		if err := sourceworkflow.RestoreWorkflowBeads(beads.GraphMolecule(store), s.snapshots); err != nil {
			errs = append(errs, fmt.Errorf("restore superseded workflow %s: %w", s.root.ID, err))
		}
	}
	return errors.Join(errs...)
}

// retireSupersededInputConvoys closes the synthetic input convoy each retired
// root's launch minted for targetID (gc.input_convoy_id), once its
// replacement has started: the replacement owns the input now, and an open
// synthetic convoy keeps attracting claims for work nothing will drive. It
// runs only after a successful start because a closed convoy is the one piece
// of old state the graph-only rollback cannot restore. A convoy target is
// never closed: its id is the input itself, not launch bookkeeping, so both
// the gc.synthetic stamp and the target identity are checked. Every load or
// close failure is returned, joined.
func retireSupersededInputConvoys(work beads.WorkStore, targetID string, retired []supersededWorkflow) error {
	if work == (beads.WorkStore{}) {
		return nil
	}
	var errs []error
	for _, s := range retired {
		convoyID := strings.TrimSpace(s.root.Metadata[beadmeta.InputConvoyIDMetadataKey])
		if convoyID == "" || convoyID == targetID {
			continue
		}
		convoy, err := work.Get(convoyID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			errs = append(errs, fmt.Errorf("loading superseded input convoy %s of %s: %w", convoyID, s.root.ID, err))
			continue
		}
		if convoycore.IsTerminalStatus(convoy.Status) ||
			strings.TrimSpace(convoy.Metadata[beadmeta.SyntheticMetadataKey]) != "true" {
			continue
		}
		if err := work.Close(convoyID); err != nil {
			errs = append(errs, fmt.Errorf("closing superseded input convoy %s of %s: %w", convoyID, s.root.ID, err))
		}
	}
	return errors.Join(errs...)
}
