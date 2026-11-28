package dispatch

import (
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// releaseHeldControl wraps ReleaseHeldControl for the fixture's store.
func releaseHeldControl(t *testing.T, store beads.Store, controlID string, decision string) error {
	t.Helper()
	return ReleaseHeldControl(beadstest.Graph(store), controlID, decision)
}

// TestReleaseHeldRetryControlSpawnsNextAttempt covers AC-5: recording a retry
// release stamps gc.hold_release and gc.hold_release_attempt and spawns
// nothing itself; the next control sweep consumes the decision, spawns attempt
// N+1, and clears the hold bookkeeping.
func TestReleaseHeldRetryControlSpawnsNextAttempt(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	root, control := newHeldRetryFixture(t, store, nil)
	if err := sweepRetryControl(t, store, control.ID); !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("hold sweep error = %v, want ErrControlDriftPending", err)
	}

	if err := releaseHeldControl(t, store, control.ID, beadmeta.HoldReleaseRetry); err != nil {
		t.Fatalf("ReleaseHeldControl: %v", err)
	}
	stamped := mustGet(t, store, control.ID)
	if got := stamped.Metadata[beadmeta.HoldReleaseMetadataKey]; got != beadmeta.HoldReleaseRetry {
		t.Fatalf("gc.hold_release = %q, want %q", got, beadmeta.HoldReleaseRetry)
	}
	if got := stamped.Metadata[beadmeta.HoldReleaseAttemptMetadataKey]; got != "1" {
		t.Fatalf("gc.hold_release_attempt = %q, want 1", got)
	}
	if attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2"); attempt2.ID != "" {
		t.Fatalf("attempt 2 %s exists before any sweep; the release itself must never spawn", attempt2.ID)
	}

	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("sweep after release: %v", err)
	}
	if !result.Processed || result.Action != "retry" || result.Created != 1 {
		t.Fatalf("result = %+v, want processed retry with one spawn", result)
	}
	if attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2"); attempt2.ID == "" {
		t.Fatal("attempt 2 missing after the sweep consumed the release")
	}
	cleared := mustGet(t, store, control.ID)
	for _, key := range []string{
		beadmeta.HeldAttemptMetadataKey,
		beadmeta.HoldReleaseMetadataKey,
		beadmeta.HoldReleaseAttemptMetadataKey,
	} {
		if got := cleared.Metadata[key]; got != "" {
			t.Fatalf("%s = %q after the spawn, want cleared", key, got)
		}
	}
}

// TestReleaseHeldControlRefusals pins the guards: a release is refused on a
// non-retry control, a closed control, a control without the hold configured
// or without a recorded hold, a hold whose attempt is no longer the latest, a
// canceled or settled root, and an unknown decision — each without writing a
// release.
func TestReleaseHeldControlRefusals(t *testing.T) {
	t.Parallel()

	canceledRoot := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		root, control := newHeldRetryFixture(t, store, map[string]string{beadmeta.HeldAttemptMetadataKey: "1"})
		if err := store.SetMetadataBatch(root.ID, map[string]string{beadmeta.CancelRequestedMetadataKey: "stop"}); err != nil {
			t.Fatalf("stamp cancel: %v", err)
		}
		return store, control.ID
	}
	settledRoot := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		root, control := newHeldRetryFixture(t, store, map[string]string{beadmeta.HeldAttemptMetadataKey: "1"})
		if err := store.SetMetadataBatch(root.ID, map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}); err != nil {
			t.Fatalf("stamp outcome: %v", err)
		}
		if err := store.Close(root.ID); err != nil {
			t.Fatalf("close root: %v", err)
		}
		return store, control.ID
	}
	checkControl := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		_, control := newHeldRetryFixture(t, store, nil)
		if err := store.SetMetadataBatch(control.ID, map[string]string{beadmeta.KindMetadataKey: beadmeta.KindCheck}); err != nil {
			t.Fatalf("stamp kind: %v", err)
		}
		return store, control.ID
	}
	closedControl := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		_, control := newHeldRetryFixture(t, store, nil)
		if err := store.Close(control.ID); err != nil {
			t.Fatalf("close control: %v", err)
		}
		return store, control.ID
	}
	noHoldConfigured := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		spec := &formula.Step{ID: "review", Title: "Review", Type: "task", Retry: &formula.RetrySpec{MaxAttempts: 2}}
		_, control := makeRetryControl(t, store, "mol-test.review", spec, 2)
		return store, control.ID
	}
	neverHeld := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		_, control := newHeldRetryFixture(t, store, nil)
		return store, control.ID
	}
	staleHold := func(t *testing.T) (beads.Store, string) {
		t.Helper()
		store := beads.NewMemStore()
		_, control := newHeldRetryFixture(t, store, map[string]string{beadmeta.HeldAttemptMetadataKey: "9"})
		return store, control.ID
	}

	for _, tc := range []struct {
		name string
		mint func(*testing.T) (beads.Store, string)
		want error
	}{
		{name: "not a retry control", mint: checkControl, want: ErrControlNotHeld},
		{name: "closed control", mint: closedControl, want: ErrControlNotHeld},
		{name: "hold not configured", mint: noHoldConfigured, want: ErrControlNotHeld},
		{name: "never held", mint: neverHeld, want: ErrControlNotHeld},
		{name: "held attempt is not the latest", mint: staleHold, want: ErrControlNotHeld},
		{name: "canceled root", mint: canceledRoot, want: ErrControlRootTerminal},
		{name: "settled root", mint: settledRoot, want: ErrControlRootTerminal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, controlID := tc.mint(t)
			err := releaseHeldControl(t, store, controlID, beadmeta.HoldReleaseRetry)
			if !errors.Is(err, tc.want) {
				t.Fatalf("ReleaseHeldControl error = %v, want %v", err, tc.want)
			}
			after := mustGet(t, store, controlID)
			if got := after.Metadata[beadmeta.HoldReleaseMetadataKey]; got != "" {
				t.Fatalf("refused release still stamped gc.hold_release = %q", got)
			}
		})
	}

	t.Run("unknown decision", func(t *testing.T) {
		t.Parallel()
		store, controlID := neverHeld(t)
		err := releaseHeldControl(t, store, controlID, "bogus")
		if err == nil || errors.Is(err, ErrControlNotHeld) || errors.Is(err, ErrControlRootTerminal) {
			t.Fatalf("ReleaseHeldControl error = %v, want a plain unsupported-decision error", err)
		}
	})
}

// TestReleaseHeldRetryControlFailSettlesAsToday covers AC-6: recording a
// fail release and sweeping closes the control exactly as a hard failure
// without any hold does — same outcome, disposition, failed attempt, and
// reason metadata, no spawn.
func TestReleaseHeldRetryControlFailSettlesAsToday(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	root, control := newHeldRetryFixture(t, store, nil)
	if err := sweepRetryControl(t, store, control.ID); !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("hold sweep error = %v, want ErrControlDriftPending", err)
	}
	if err := releaseHeldControl(t, store, control.ID, beadmeta.HoldReleaseFail); err != nil {
		t.Fatalf("ReleaseHeldControl: %v", err)
	}

	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("sweep after fail release: %v", err)
	}
	if result.Action != "hard-fail" || !result.Processed {
		t.Fatalf("result = %+v, want processed hard-fail", result)
	}
	after := mustGet(t, store, control.ID)
	if after.Status != "closed" {
		t.Fatalf("control status = %q, want closed", after.Status)
	}
	wantMeta := map[string]string{
		beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
		beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
		beadmeta.FailedAttemptMetadataKey:    "1",
		beadmeta.FailureReasonMetadataKey:    "approval_stale",
	}
	for k, want := range wantMeta {
		if got := after.Metadata[k]; got != want {
			t.Fatalf("%s = %q, want %q", k, got, want)
		}
	}
	if attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2"); attempt2.ID != "" {
		t.Fatalf("attempt 2 %s exists after a fail release, want no spawn", attempt2.ID)
	}
}
