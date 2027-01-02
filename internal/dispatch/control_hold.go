package dispatch

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// ErrControlNotHeld reports a release aimed at a control that is not holding
// its latest attempt for an operator: not an open retry control, not opted
// into on_hard_fail=hold, not yet held, already past the held attempt, already
// released for it, or holding a later attempt than the one the release first
// found held.
var ErrControlNotHeld = errors.New("control is not held")

// ErrControlRootTerminal reports a release aimed at a held control whose
// workflow root is canceled, settled or gone; the root gate closes such a
// control on its next dispatch, so there is nothing left to release.
var ErrControlRootTerminal = errors.New("control's workflow root is terminal")

// releaseRecordAttempts bounds how many times a release re-reads and re-checks
// the control after its fenced write lost to another write. Until a hold's
// stall escalation fires, every dispatcher sweep of the held control records
// the pending refusal on the control, so an operator's release competes with
// each of those writes as well as with another release.
const releaseRecordAttempts = 8

// ReleaseHeldControl records an operator's decision on a held retry control
// and returns the number of the held attempt it recorded the decision for:
// beadmeta.HoldReleaseRetry grants one more attempt, beadmeta.HoldReleaseFail
// closes the control as a hard failure. It writes the decision under the held
// attempt's own key (beadmeta.HoldReleaseMetadataKey) and never spawns or
// closes anything; the control dispatcher carries the decision out. So a
// release decides only the attempt its checks found held, even when its write
// lands after a later attempt exists. A held attempt takes one decision: once
// a release is recorded for it, the dispatcher may already be carrying that
// release out, so a second one is refused rather than allowed to replace a
// decision the operator was told had been recorded. A control that is not
// holding its latest attempt, or whose held attempt is already released, is
// refused with ErrControlNotHeld, and one under a canceled, settled or missing
// root with ErrControlRootTerminal; a refusal writes nothing.
//
// Where the store resolves conditional writes, the write is fenced on the
// revision the checks read. A release whose write lost the fence reads the
// control again and checks again, so the second of two releases that overlap
// is refused too. A re-check that passes on a later held attempt than the
// first checks found refuses the release with ErrControlNotHeld as well: that
// attempt failed after the release was issued, so the release was not issued
// for its failure. The release fails with nothing written if the control
// keeps changing for releaseRecordAttempts reads. Where the store does not
// resolve conditional writes (conditional writes off, or a store that cannot
// fence, such as an exec store), the checks refuse only a release made after
// a decision is recorded: two overlapping releases of one attempt can both
// succeed, and only one of them is carried out. A store whose conditional
// writes are required but unavailable refuses every release.
func ReleaseHeldControl(store beads.GraphStore, controlID, decision string) (int, error) {
	if !isHoldReleaseDecision(decision) {
		return 0, fmt.Errorf("%s: unsupported release decision %q (want %s or %s)", controlID, decision, beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail)
	}
	writer, _, resolveErr := beads.ResolveConditionalWriter(store)
	if resolveErr != nil {
		return 0, fmt.Errorf("%s: recording release: %w", controlID, resolveErr)
	}
	checked := -1 // the held attempt the first checks found; the release decides only it
	var lost error
	for range releaseRecordAttempts {
		control, held, err := releasableHeldAttempt(store, controlID)
		if err != nil {
			return 0, err
		}
		if checked >= 0 && held != checked {
			return 0, fmt.Errorf("%w: %s: the held attempt moved from %d to %d while the release was being recorded, so nothing was recorded; check attempt %d's failure, then run the command again to release it",
				ErrControlNotHeld, controlID, checked, held, held)
		}
		checked = held
		err = writeRelease(store, writer, control, held, decision)
		if !beads.IsPreconditionFailed(err) {
			if err != nil {
				return 0, fmt.Errorf("%s: recording release of attempt %d: %w", controlID, held, err)
			}
			return held, nil
		}
		lost = err
	}
	return 0, fmt.Errorf("%s: recording release: the control changed before each of %d writes, so nothing was recorded; run the command again: %w", controlID, releaseRecordAttempts, lost)
}

// releasableHeldAttempt reads the control live and returns it with the number
// of the attempt it holds, or the refusal ReleaseHeldControl reports for it.
func releasableHeldAttempt(store beads.GraphStore, controlID string) (beads.Bead, int, error) {
	control, err := beads.LiveFor(store).Get(controlID)
	if err != nil {
		return beads.Bead{}, 0, fmt.Errorf("loading control %s: %w", controlID, err)
	}
	if kind := control.Metadata[beadmeta.KindMetadataKey]; kind != beadmeta.KindRetry {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s is a %q bead, not a retry control", ErrControlNotHeld, controlID, kind)
	}
	if control.Status != "open" {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s is %s", ErrControlNotHeld, controlID, control.Status)
	}
	if control.Metadata[beadmeta.OnHardFailMetadataKey] != beadmeta.OnHardFailHold {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s does not set on_hard_fail = %q", ErrControlNotHeld, controlID, beadmeta.OnHardFailHold)
	}
	held := control.Metadata[beadmeta.HeldAttemptMetadataKey]
	if held == "" {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s has no attempt held for an operator", ErrControlNotHeld, controlID)
	}
	latest, err := findLatestAttemptInView(store, control, ProcessOptions{})
	if err != nil {
		return beads.Bead{}, 0, fmt.Errorf("%s: finding latest attempt: %w", controlID, err)
	}
	attempt := beadmeta.RetryAttemptNumber(latest.Metadata)
	if latest.ID == "" || latest.Status != "closed" || strconv.Itoa(attempt) != held {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s held attempt %s, which a later attempt has superseded", ErrControlNotHeld, controlID, held)
	}
	if recorded := control.Metadata[beadmeta.HoldReleaseMetadataKey(attempt)]; isHoldReleaseDecision(recorded) {
		return beads.Bead{}, 0, fmt.Errorf("%w: %s: held attempt %d was already released with --%s; a held attempt takes one decision", ErrControlNotHeld, controlID, attempt, recorded)
	}
	if err := requireLiveControlRoot(store, control); err != nil {
		return beads.Bead{}, 0, err
	}
	return control, attempt, nil
}

// writeRelease records decision on control under the held attempt's own key,
// in one write: fenced on the revision of the read the checks used when writer
// is set, unconditional when the store cannot fence.
func writeRelease(store beads.GraphStore, writer beads.ConditionalWriter, control beads.Bead, held int, decision string) error {
	key := beadmeta.HoldReleaseMetadataKey(held)
	if writer == nil {
		return store.SetMetadata(control.ID, key, decision)
	}
	return writer.UpdateIfMatch(control.ID, control.Revision, beads.UpdateOpts{Metadata: map[string]string{key: decision}})
}

// isHoldReleaseDecision reports whether decision is one ReleaseHeldControl
// records and the control dispatcher carries out.
func isHoldReleaseDecision(decision string) bool {
	return decision == beadmeta.HoldReleaseRetry || decision == beadmeta.HoldReleaseFail
}

// requireLiveControlRoot returns ErrControlRootTerminal when the control's
// workflow root is canceled, settled or missing, the states in which the
// dispatcher's root gate closes the control instead of processing it.
func requireLiveControlRoot(store beads.GraphStore, control beads.Bead) error {
	rootID := strings.TrimSpace(control.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" || rootID == control.ID {
		return nil
	}
	root, err := store.Get(rootID)
	if errors.Is(err, beads.ErrNotFound) {
		return fmt.Errorf("%w: %s: workflow root %s is gone", ErrControlRootTerminal, control.ID, rootID)
	}
	if err != nil {
		return fmt.Errorf("%s: loading workflow root %s: %w", control.ID, rootID, err)
	}
	if rootCanceled(root) {
		return fmt.Errorf("%w: %s: workflow root %s was canceled", ErrControlRootTerminal, control.ID, rootID)
	}
	if rootSettled(root) {
		return fmt.Errorf("%w: %s: workflow root %s already settled", ErrControlRootTerminal, control.ID, rootID)
	}
	return nil
}

// spawnReleasedAttempt carries out a retry release of held attempt N: it
// records the attempt log, clears the pending bookkeeping and spawns attempt
// N+1 regardless of max_attempts. gc.held_attempt and attempt N's release key
// stay as they are: once attempt N+1 exists they decide nothing, and a hold of
// a later attempt rebinds gc.held_attempt, so the pass clears nothing a newer
// pass or an operator may have written since it read the control. A pass that
// stops at any point converges: until attempt N+1 exists the recorded release
// still applies, and once it exists the control waits on it.
func spawnReleasedAttempt(store beads.GraphStore, bead beads.Bead, attemptNum int, attemptLog string, opts ProcessOptions) (ControlResult, error) {
	result, err := spawnFollowingAttempt(store, bead, attemptNum, attemptLog, "released attempt", opts)
	if err != nil {
		return result, err
	}
	opts.tracef("process-control bead=%s kind=retry release=retry attempt=%d spawned=%d", bead.ID, attemptNum, attemptNum+1)
	return result, nil
}

// holdHardFailedRetryAttempt is the retry strategy's hold seam. A retry
// control stamped gc.on_hard_fail=hold does not close when an attempt fails
// hard: it stays open, so its blocks edges keep its dependents and the
// workflow finalizer waiting, and it returns an ErrControlDriftPending refusal
// that names the attempt's failure and the command an operator runs to decide
// the outcome. Only the first sweep for an attempt writes (the attempt log and
// gc.held_attempt); every later sweep is read-only and returns the same text.
// A release recorded under the attempt's own key (ReleaseHeldControl) is
// carried out instead: retry spawns the next attempt, fail reports
// handled=false so the control closes as a hard failure exactly as it does
// without the opt-in.
//
// A control without the opt-in, and a teardown-tail control (which runs after
// the root settles, when nobody is left to release it), report handled=false
// and close exactly as before.
func holdHardFailedRetryAttempt(store beads.GraphStore, bead beads.Bead, attemptNum int, eval attemptEvaluation, attemptLog string, opts ProcessOptions) (ControlResult, bool, error) {
	if !retryControlHoldsHardFail(bead) {
		return ControlResult{}, false, nil
	}
	switch bead.Metadata[beadmeta.HoldReleaseMetadataKey(attemptNum)] {
	case beadmeta.HoldReleaseRetry:
		result, err := spawnReleasedAttempt(store, bead, attemptNum, attemptLog, opts)
		return result, true, err
	case beadmeta.HoldReleaseFail:
		opts.tracef("process-control bead=%s kind=retry release=fail attempt=%d", bead.ID, attemptNum)
		return ControlResult{}, false, nil
	}
	if attempt := strconv.Itoa(attemptNum); bead.Metadata[beadmeta.HeldAttemptMetadataKey] != attempt {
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
// control open: the control opted in with gc.on_hard_fail=hold and is not part
// of the teardown tail. expandRetry mints a retry control as a copy of its
// host step, so the control carries the step's own gc.scope_role, and
// gc.scope_role=teardown alone places it in the tail (the cheap arm of
// isTeardownTailControl). A held control is swept on every dispatcher pass for
// as long as it waits, so the check reads nothing from the store.
func retryControlHoldsHardFail(bead beads.Bead) bool {
	return bead.Metadata[beadmeta.OnHardFailMetadataKey] == beadmeta.OnHardFailHold &&
		bead.Metadata[beadmeta.ScopeRoleMetadataKey] != beadmeta.ScopeRoleTeardown
}

// heldControlRefusal is the stable drift-pending text of a held control. The
// cmd layer persists it as gc.control_pending_reason and carries it into the
// control.stalled escalation, and both cut it at 512 bytes, so it names the
// recovery command verbatim before the attempt's gc.failure_reason, which has
// no length bound of its own and is what a cut removes.
func heldControlRefusal(controlID string, attemptNum int, reason string) error {
	cause := "the attempt set no gc.failure_reason"
	if reason != "" {
		cause = "gc.failure_reason: " + reason
	}
	return fmt.Errorf("%w: %s: attempt %d failed hard; held for an operator: fix the cause, then run \"gc convoy release %s --retry\" (or \"--fail\" to settle the run); %s",
		ErrControlDriftPending, controlID, attemptNum, controlID, cause)
}
