package dispatch

import (
	"context"
	"fmt"
	"strconv"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// holdRetryControlOnHardFail is the operator-hold seam of the retry control
// loop, called from the attemptHardFail arm before the terminal close. It
// answers handled=true when it disposed of the hard failure itself — either by
// holding the control open for an operator (the drift-pending refusal) or by
// carrying out a recorded release that spawns the next attempt — and false
// when the caller must run today's close (no hold configured, a teardown-tail
// control, or a release that settles the run as failed).
//
// Settled stays final: nothing here reopens or bypasses a terminal root. The
// hold catches a hard failure BEFORE settlement by keeping the control open,
// and a canceled or settled root still wins through closeOrphanedControl,
// which ProcessControl runs before the kind switch.
func holdRetryControlOnHardFail(store beads.GraphStore, bead beads.Bead, attemptNum int, eval attemptEvaluation, attemptLog string, opts ProcessOptions) (bool, ControlResult, error) {
	if bead.Metadata[beadmeta.OnHardFailMetadataKey] != beadmeta.OnHardFailHold {
		return false, ControlResult{}, nil
	}

	// A recorded release for exactly this attempt decides the disposition. A
	// release bound to another attempt is stale — left over from an earlier
	// hold the control already moved past — and is ignored.
	release := bead.Metadata[beadmeta.HoldReleaseMetadataKey]
	if release != "" && bead.Metadata[beadmeta.HoldReleaseAttemptMetadataKey] == strconv.Itoa(attemptNum) {
		switch release {
		case beadmeta.HoldReleaseRetry:
			result, err := spawnHeldRetryAttempt(store, bead, attemptNum, attemptLog, opts)
			return true, result, err
		case beadmeta.HoldReleaseFail:
			return false, ControlResult{}, nil
		}
	}

	// Already held at this attempt: return the refusal without writing, so a
	// hold costs one store write per held attempt however many sweeps pass.
	if bead.Metadata[beadmeta.HeldAttemptMetadataKey] == strconv.Itoa(attemptNum) {
		return true, ControlResult{}, heldRetryControlRefusal(bead, attemptNum, eval.reason)
	}

	// A teardown-tail control runs after the root settles by contract; holding
	// it open instead would strand the tail. It closes as today.
	teardown, err := isTeardownTailControl(beads.GraphMolecule(store), bead, bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if err != nil {
		return true, ControlResult{}, fmt.Errorf("%s: resolving teardown tail before hold: %w", bead.ID, err)
	}
	if teardown {
		return false, ControlResult{}, nil
	}

	holdMetadata := map[string]string{
		beadmeta.AttemptLogMetadataKey:  attemptLog,
		beadmeta.HeldAttemptMetadataKey: strconv.Itoa(attemptNum),
	}
	if err := store.SetMetadataBatch(bead.ID, holdMetadata); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return true, ControlResult{}, ErrControlPending
		}
		return true, ControlResult{}, fmt.Errorf("%s: recording held attempt: %w", bead.ID, err)
	}
	return true, ControlResult{}, heldRetryControlRefusal(bead, attemptNum, eval.reason)
}

// heldRetryControlRefusal is the drift-pending refusal a held retry control
// answers every sweep with. The text is stable — reason, attempt, and the
// release command — so it survives verbatim into gc.control_pending_reason
// and the one-shot control.stalled escalation, naming the recovery step the
// way the refusal of an unlaunchable check names its script.
func heldRetryControlRefusal(bead beads.Bead, attemptNum int, reason string) error {
	return fmt.Errorf("%w: %s: attempt %d failed hard: %s; held for an operator: fix the cause, then run \"gc convoy release %s --retry\" (or \"--fail\" to settle the run)",
		ErrControlDriftPending, bead.ID, attemptNum, reason, bead.ID)
}

// spawnHeldRetryAttempt carries out a HoldReleaseRetry decision: record the
// attempt log, clear the pending bookkeeping, spawn attempt N+1, and only then
// clear the hold and release keys. Spawning first is crash-safe: once attempt
// N+1 exists, findLatestAttemptInView returns it and the control follows
// ensurePendingAttemptConverges, so hold keys bound to attempt N are inert if
// the clear is lost. A release grants exactly one attempt regardless of
// max_attempts, and that attempt is classified as usual.
func spawnHeldRetryAttempt(store beads.GraphStore, bead beads.Bead, attemptNum int, attemptLog string, opts ProcessOptions) (ControlResult, error) {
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
	clearHold := map[string]string{
		beadmeta.HeldAttemptMetadataKey:        "",
		beadmeta.HoldReleaseMetadataKey:        "",
		beadmeta.HoldReleaseAttemptMetadataKey: "",
	}
	if err := store.SetMetadataBatch(bead.ID, clearHold); err != nil {
		// The spawn already happened; the keys are bound to attempt N and
		// inert once N+1 exists. Trace and report the spawn, not the lost
		// clear — the next sweep converges on the spawned attempt either way.
		opts.tracef("control-hold bead=%s clearing hold keys after spawn failed err=%v", bead.ID, err)
	}
	return ControlResult{Processed: true, Action: "retry", Created: 1}, nil
}
