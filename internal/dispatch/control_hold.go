package dispatch

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// ErrControlNotHeld reports a release aimed at a control that is not holding
// its latest attempt for an operator: not an open retry control, not opted
// into on_hard_fail=hold, not yet held, or already past the held attempt.
var ErrControlNotHeld = errors.New("control is not held")

// ErrControlRootTerminal reports a release aimed at a held control whose
// workflow root is canceled, settled or gone; the root gate closes such a
// control on its next dispatch, so there is nothing left to release.
var ErrControlRootTerminal = errors.New("control's workflow root is terminal")

// ReleaseHeldControl records an operator's decision on a held retry control:
// beadmeta.HoldReleaseRetry grants one more attempt, beadmeta.HoldReleaseFail
// closes the control as a hard failure. It writes gc.hold_release and
// gc.hold_release_attempt in one batch and never spawns or closes anything;
// the control dispatcher carries the decision out. A control that is not
// holding its latest attempt is refused with ErrControlNotHeld, and one under
// a canceled, settled or missing root with ErrControlRootTerminal; a refusal
// writes nothing.
func ReleaseHeldControl(store beads.GraphStore, controlID, decision string) error {
	switch decision {
	case beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail:
	default:
		return fmt.Errorf("%s: unsupported release decision %q (want %s or %s)", controlID, decision, beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail)
	}
	control, err := store.Get(controlID)
	if err != nil {
		return fmt.Errorf("loading control %s: %w", controlID, err)
	}
	if kind := control.Metadata[beadmeta.KindMetadataKey]; kind != beadmeta.KindRetry {
		return fmt.Errorf("%w: %s is a %q bead, not a retry control", ErrControlNotHeld, controlID, kind)
	}
	if control.Status != "open" {
		return fmt.Errorf("%w: %s is %s", ErrControlNotHeld, controlID, control.Status)
	}
	if control.Metadata[beadmeta.OnHardFailMetadataKey] != beadmeta.OnHardFailHold {
		return fmt.Errorf("%w: %s does not set on_hard_fail = %q", ErrControlNotHeld, controlID, beadmeta.OnHardFailHold)
	}
	held := control.Metadata[beadmeta.HeldAttemptMetadataKey]
	if held == "" {
		return fmt.Errorf("%w: %s has no attempt held for an operator", ErrControlNotHeld, controlID)
	}
	latest, err := findLatestAttemptInView(store, control, ProcessOptions{})
	if err != nil {
		return fmt.Errorf("%s: finding latest attempt: %w", controlID, err)
	}
	if latest.ID == "" || latest.Status != "closed" || strconv.Itoa(beadmeta.RetryAttemptNumber(latest.Metadata)) != held {
		return fmt.Errorf("%w: %s held attempt %s, which a later attempt has superseded", ErrControlNotHeld, controlID, held)
	}
	if err := requireLiveControlRoot(store, control); err != nil {
		return err
	}
	if err := store.SetMetadataBatch(controlID, map[string]string{
		beadmeta.HoldReleaseMetadataKey:        decision,
		beadmeta.HoldReleaseAttemptMetadataKey: held,
	}); err != nil {
		return fmt.Errorf("%s: recording release of attempt %s: %w", controlID, held, err)
	}
	return nil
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
// records the attempt log, clears the pending bookkeeping, spawns attempt N+1
// regardless of max_attempts, and only then clears the hold and release keys.
// Spawning first is crash-safe: once attempt N+1 exists the control waits on
// it, and keys bound to attempt N are inert, so a failed clear is pending.
func spawnReleasedAttempt(store beads.GraphStore, bead beads.Bead, attemptNum int, attemptLog string, opts ProcessOptions) (ControlResult, error) {
	spawnMetadata := map[string]string{beadmeta.AttemptLogMetadataKey: attemptLog}
	clearControllerSpawnErrorMetadata(spawnMetadata)
	if err := store.SetMetadataBatch(bead.ID, spawnMetadata); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: recording attempt log: %w", bead.ID, err)
	}
	nextAttempt := attemptNum + 1
	if err := spawnNextAttempt(context.Background(), store, bead, nextAttempt, opts); err != nil {
		if markControllerSpawnError(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: spawning released attempt %d: %w", bead.ID, nextAttempt, err)
	}
	if err := store.SetMetadataBatch(bead.ID, map[string]string{
		beadmeta.HeldAttemptMetadataKey:        "",
		beadmeta.HoldReleaseMetadataKey:        "",
		beadmeta.HoldReleaseAttemptMetadataKey: "",
	}); err != nil {
		// Attempt N+1 exists, so the keys left behind are inert: report the
		// failed clear as pending rather than through the spawn boundary,
		// which would close the control over a write the run no longer needs.
		return ControlResult{}, fmt.Errorf("%w: %s: spawned attempt %d, but clearing the release of attempt %d failed: %w", ErrControlPending, bead.ID, nextAttempt, attemptNum, err)
	}
	opts.tracef("process-control bead=%s kind=retry release=retry attempt=%d spawned=%d", bead.ID, attemptNum, nextAttempt)
	return ControlResult{Processed: true, Action: "retry", Created: 1}, nil
}

// holdHardFailedRetryAttempt is the retry strategy's hold seam. A retry
// control stamped gc.on_hard_fail=hold does not close when an attempt fails
// hard: it stays open, so its blocks edges keep its dependents and the
// workflow finalizer waiting, and it returns an ErrControlDriftPending refusal
// that names the attempt's failure and the command an operator runs to decide
// the outcome. Only the first sweep for an attempt writes (the attempt log and
// gc.held_attempt); every later sweep is read-only and returns the same text.
// A release recorded for the held attempt (ReleaseHeldControl) is carried out
// instead: retry spawns the next attempt, fail reports handled=false so the
// control closes as a hard failure exactly as it does without the opt-in.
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
	if bead.Metadata[beadmeta.HoldReleaseAttemptMetadataKey] == attempt {
		switch bead.Metadata[beadmeta.HoldReleaseMetadataKey] {
		case beadmeta.HoldReleaseRetry:
			result, err := spawnReleasedAttempt(store, bead, attemptNum, attemptLog, opts)
			return result, true, err
		case beadmeta.HoldReleaseFail:
			opts.tracef("process-control bead=%s kind=retry release=fail attempt=%d", bead.ID, attemptNum)
			return ControlResult{}, false, nil
		}
	}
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
