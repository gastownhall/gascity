package dispatch

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// holdHardFailedRetryAttempt is the retry strategy's hold seam. A retry
// control stamped gc.on_hard_fail=hold does not close when an attempt fails
// hard: it stays open, so its blocks edges keep its dependents and the
// workflow finalizer waiting, and it returns an ErrControlDriftPending refusal
// that names the attempt's failure and the command an operator runs to decide
// the outcome. Only the first sweep for an attempt writes (the attempt log and
// gc.held_attempt); every later sweep is read-only and returns the same text.
//
// A control without the opt-in, and a teardown-tail control (which runs after
// the root settles, when nobody is left to release it), report handled=false
// and close exactly as before.
func holdHardFailedRetryAttempt(store beads.GraphStore, bead beads.Bead, attemptNum int, eval attemptEvaluation, attemptLog string, opts ProcessOptions) (ControlResult, bool, error) {
	holds, err := retryControlHoldsHardFail(store, bead)
	if err != nil {
		return ControlResult{}, true, err
	}
	if !holds {
		return ControlResult{}, false, nil
	}
	attempt := strconv.Itoa(attemptNum)
	if bead.Metadata[beadmeta.HeldAttemptMetadataKey] != attempt {
		if err := store.SetMetadataBatch(bead.ID, map[string]string{
			beadmeta.AttemptLogMetadataKey:  attemptLog,
			beadmeta.HeldAttemptMetadataKey: attempt,
		}); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, true, ErrControlPending
			}
			return ControlResult{}, true, fmt.Errorf("%s: recording held attempt %d: %w", bead.ID, attemptNum, err)
		}
		opts.tracef("process-control bead=%s kind=retry hold attempt=%d reason=%s", bead.ID, attemptNum, eval.reason)
	}
	return ControlResult{}, true, heldControlRefusal(bead.ID, attemptNum, eval.reason)
}

// retryControlHoldsHardFail reports whether a hard-failed attempt holds the
// control open: the control opted in with gc.on_hard_fail=hold and is not
// part of the teardown tail.
func retryControlHoldsHardFail(store beads.GraphStore, bead beads.Bead) (bool, error) {
	if bead.Metadata[beadmeta.OnHardFailMetadataKey] != beadmeta.OnHardFailHold {
		return false, nil
	}
	if bead.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return false, nil
	}
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" || rootID == bead.ID {
		return true, nil
	}
	teardown, err := isTeardownTailControl(beads.GraphMolecule(store), bead, rootID)
	if err != nil {
		return false, fmt.Errorf("%s: resolving teardown tail under root %s: %w", bead.ID, rootID, err)
	}
	return !teardown, nil
}

// heldControlRefusal is the stable drift-pending text of a held control. The
// cmd layer persists it as gc.control_pending_reason and carries it into the
// control.stalled escalation, so it names the recovery command verbatim.
func heldControlRefusal(controlID string, attemptNum int, reason string) error {
	failure := "failed hard"
	if reason != "" {
		failure += ": " + reason
	} else {
		failure += " with no gc.failure_reason"
	}
	return fmt.Errorf("%w: %s: attempt %d %s; held for an operator: fix the cause, then run \"gc convoy release %s --retry\" (or \"--fail\" to settle the run)",
		ErrControlDriftPending, controlID, attemptNum, failure, controlID)
}
