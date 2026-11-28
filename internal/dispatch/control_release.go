package dispatch

import (
	"errors"
	"fmt"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// ErrControlNotHeld reports a release aimed at a retry control that is not
// currently held for an operator: wrong kind, closed, not configured for the
// hold, no recorded hold, or a hold whose attempt is no longer the latest.
var ErrControlNotHeld = errors.New("retry control is not held for an operator")

// ErrControlRootTerminal reports a release aimed at a control whose workflow
// root is already canceled or settled. Settled stays final: the release verb
// never reopens a terminal run.
var ErrControlRootTerminal = errors.New("control root is already canceled or settled")

// ReleaseHeldControl records an operator's decision on a held retry control:
// HoldReleaseRetry grants exactly one more attempt, HoldReleaseFail settles
// the run as failed. It only stamps gc.hold_release and
// gc.hold_release_attempt — never spawns, never closes; the next control
// sweep consumes the decision, so a crashed release is simply re-run.
func ReleaseHeldControl(store beads.GraphStore, controlID string, decision string) error {
	switch decision {
	case beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail:
	default:
		return fmt.Errorf("unsupported release decision %q (want %q or %q)", decision, beadmeta.HoldReleaseRetry, beadmeta.HoldReleaseFail)
	}

	bead, err := store.Get(controlID)
	if err != nil {
		return fmt.Errorf("loading control bead %s: %w", controlID, err)
	}
	if bead.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindRetry {
		return fmt.Errorf("%w: %s is a %q control, not %q", ErrControlNotHeld, controlID, bead.Metadata[beadmeta.KindMetadataKey], beadmeta.KindRetry)
	}
	if bead.Status != "open" {
		return fmt.Errorf("%w: %s is %s", ErrControlNotHeld, controlID, bead.Status)
	}
	if bead.Metadata[beadmeta.OnHardFailMetadataKey] != beadmeta.OnHardFailHold {
		return fmt.Errorf("%w: %s is not configured with on_hard_fail=hold", ErrControlNotHeld, controlID)
	}
	held := bead.Metadata[beadmeta.HeldAttemptMetadataKey]
	if held == "" {
		return fmt.Errorf("%w: %s records no held attempt", ErrControlNotHeld, controlID)
	}
	latest, err := findLatestAttemptInView(store, bead, ProcessOptions{})
	if err != nil {
		return fmt.Errorf("%s: resolving the latest attempt: %w", controlID, err)
	}
	if latest.ID == "" || latest.Metadata[beadmeta.AttemptMetadataKey] != held {
		return fmt.Errorf("%w: %s holds attempt %s but the latest attempt is %q", ErrControlNotHeld, controlID, held, latest.Metadata[beadmeta.AttemptMetadataKey])
	}
	rootID := bead.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = controlID
	}
	root, err := store.Get(rootID)
	if err != nil {
		return fmt.Errorf("%s: loading root %s: %w", controlID, rootID, err)
	}
	if rootCanceled(root) || rootSettled(root) {
		return fmt.Errorf("%w: root %s", ErrControlRootTerminal, rootID)
	}

	stamp := map[string]string{
		beadmeta.HoldReleaseMetadataKey:        decision,
		beadmeta.HoldReleaseAttemptMetadataKey: held,
	}
	if err := store.SetMetadataBatch(controlID, stamp); err != nil {
		return fmt.Errorf("%s: recording the release: %w", controlID, err)
	}
	return nil
}
