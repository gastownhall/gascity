package dispatch

import (
	"errors"
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/molecule"
)

// haltedCloseReasonFormat is the close_reason of a step closed under
// [workflows] fail_halts because a step it needs failed. It is prose for the
// same reason as drainPredecessorFailedCloseReason: bd rejects close reasons
// shorter than 20 characters.
const haltedCloseReasonFormat = "halted: needed step %s closed with a failed outcome"

// failedBlockingPredecessor returns the first direct blocking predecessor of
// bead, in dependency order, that is closed in bead's own workflow (rootID)
// and for which failed reports true. The root itself, a predecessor in
// another workflow, one still open, and one this store cannot resolve are
// not this workflow's verdict to read and are skipped.
func failedBlockingPredecessor(store beads.GraphStore, bead beads.Bead, rootID string, failed func(beads.Bead) bool) (beads.Bead, bool, error) {
	deps, err := store.DepList(bead.ID, "down")
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: listing predecessors: %w", bead.ID, err)
	}
	for _, dep := range deps {
		if dep.Type != "blocks" || dep.DependsOnID == "" || dep.DependsOnID == rootID {
			continue
		}
		predecessor, err := store.Get(dep.DependsOnID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return beads.Bead{}, false, fmt.Errorf("%s: loading predecessor %s: %w", bead.ID, dep.DependsOnID, err)
		}
		if predecessor.Status != "closed" || strings.TrimSpace(predecessor.Metadata[beadmeta.RootBeadIDMetadataKey]) != rootID {
			continue
		}
		if failed(predecessor) {
			return predecessor, true, nil
		}
	}
	return beads.Bead{}, false, nil
}

// terminalPredecessorFailure reports whether pred's failure is a verdict that
// halts the steps that need it under [workflows] fail_halts. The closes a
// logical retry or ralph control grades are bookkeeping, not verdicts: a retry
// attempt, a check, a retry-eval and a ralph body member (gc.ralph_step_id +
// gc.attempt). A failed earlier attempt or iteration never halts a later one;
// the control's own close is the verdict.
func terminalPredecessorFailure(pred beads.Bead) bool {
	if !beadOutcomeFailed(pred) || isRetryAttemptSubject(pred) {
		return false
	}
	switch pred.Metadata[beadmeta.KindMetadataKey] {
	case beadmeta.KindCheck, beadmeta.KindRetryEval:
		return false
	}
	return strings.TrimSpace(pred.Metadata[beadmeta.RalphStepIDMetadataKey]) == "" ||
		strings.TrimSpace(pred.Metadata[beadmeta.AttemptMetadataKey]) == ""
}

// FailedPredecessor returns the direct needs predecessor of bead, in bead's
// own workflow, whose terminal failed outcome halts bead under [workflows]
// fail_halts. It reports false for a bead outside a workflow, and for a member
// of the teardown tail (molecule.IsTeardownTailMember), which runs after a
// failure by contract. The teardown check costs a subtree read for a bead
// linked to its step by gc.step_id, so it runs only once a failed predecessor
// is found.
func FailedPredecessor(store beads.GraphStore, bead beads.Bead) (beads.Bead, bool, error) {
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" || rootID == bead.ID {
		return beads.Bead{}, false, nil
	}
	failed, found, err := failedBlockingPredecessor(store, bead, rootID, terminalPredecessorFailure)
	if err != nil || !found {
		return beads.Bead{}, false, err
	}
	teardown, err := molecule.IsTeardownTailMember(beads.GraphMolecule(store), bead)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: resolving teardown tail: %w", bead.ID, err)
	}
	if teardown {
		return beads.Bead{}, false, nil
	}
	return failed, true, nil
}

// HaltCloseMetadata is the close metadata of a bead halted because failed, a
// step it needs, closed with a failed outcome. It is the verdict the drain's
// predecessor rule writes, so every reader of a failed outcome (the steps
// after it, its scope, a retry over it, workflow-finalize) grades it.
func HaltCloseMetadata(failed beads.Bead) map[string]string {
	return map[string]string{
		beadmeta.OutcomeMetadataKey:        beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:   beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey:  drainPredecessorFailedReason,
		beadmeta.FailureSubjectMetadataKey: failed.ID,
		"close_reason":                     fmt.Sprintf(haltedCloseReasonFormat, failed.ID),
	}
}
