package dispatch

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// newHeldRetryFixture mints the AC-3 shape: an open retry control stamped
// gc.on_hard_fail=hold whose attempt 1 closed fail/hard. extra stamps any
// additional control metadata a test needs (release keys, scope role).
func newHeldRetryFixture(t *testing.T, store beads.Store, extra map[string]string) (root, control beads.Bead) {
	t.Helper()
	spec := &formula.Step{
		ID:    "review",
		Title: "Review",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 2},
	}
	root, control = makeRetryControl(t, store, "mol-test.review", spec, 2)
	stamp := map[string]string{beadmeta.OnHardFailMetadataKey: beadmeta.OnHardFailHold}
	for k, v := range extra {
		stamp[k] = v
	}
	if err := store.SetMetadataBatch(control.ID, stamp); err != nil {
		t.Fatalf("stamp hold keys: %v", err)
	}
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.review.attempt.1", 1, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey: "approval_stale",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	return root, control
}

// sweepRetryControl runs one control-dispatcher pass over the retry control.
func sweepRetryControl(t *testing.T, store beads.Store, controlID string) error {
	t.Helper()
	_, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, controlID), ProcessOptions{Work: beadstest.Work(store)})
	return err
}

// TestRetryControlHoldsOnHardFailWhenOptedIn covers AC-3: with
// gc.on_hard_fail=hold, a hard-classified attempt keeps the control open,
// records gc.held_attempt, spawns nothing, and answers a drift-pending refusal
// whose text names the failure reason and the release command.
func TestRetryControlHoldsOnHardFailWhenOptedIn(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	root, control := newHeldRetryFixture(t, store, nil)

	err := sweepRetryControl(t, store, control.ID)
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("ProcessControl error = %v, want ErrControlDriftPending", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "approval_stale") {
		t.Fatalf("refusal text %q must name the attempt's failure reason", msg)
	}
	if !strings.Contains(msg, "attempt 1 failed hard") {
		t.Fatalf("refusal text %q must name the held attempt", msg)
	}
	if !strings.Contains(msg, fmt.Sprintf("gc convoy release %s --retry", control.ID)) {
		t.Fatalf("refusal text %q must name the release command", msg)
	}

	after := mustGet(t, store, control.ID)
	if after.Status != "open" {
		t.Fatalf("control status = %q, want open (held)", after.Status)
	}
	if got := after.Metadata[beadmeta.HeldAttemptMetadataKey]; got != "1" {
		t.Fatalf("gc.held_attempt = %q, want 1", got)
	}
	if got := after.Metadata[beadmeta.OutcomeMetadataKey]; got != "" {
		t.Fatalf("gc.outcome = %q, want unset on a held control", got)
	}
	if attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2"); attempt2.ID != "" {
		t.Fatalf("attempt 2 %s exists, want no spawn while held", attempt2.ID)
	}
}

// TestHeldRetryControlRepeatSweepIsQuiet pins the repeat-sweep contract of the
// hold: once gc.held_attempt records the attempt, later sweeps write nothing
// and return the identical refusal, so the hold costs one write per held
// attempt no matter how long the operator takes.
func TestHeldRetryControlRepeatSweepIsQuiet(t *testing.T) {
	t.Parallel()

	inner := beads.NewMemStore()
	_, control := newHeldRetryFixture(t, inner, nil)
	counting := &writeCounting{Store: inner, id: control.ID}

	first := sweepRetryControl(t, counting, control.ID)
	if !errors.Is(first, ErrControlDriftPending) {
		t.Fatalf("first sweep error = %v, want ErrControlDriftPending", first)
	}
	writesAfterFirst := counting.writes
	if writesAfterFirst != 1 {
		t.Fatalf("first sweep made %d writes, want exactly 1 (attempt log + held_attempt)", writesAfterFirst)
	}

	second := sweepRetryControl(t, counting, control.ID)
	if !errors.Is(second, ErrControlDriftPending) {
		t.Fatalf("second sweep error = %v, want ErrControlDriftPending", second)
	}
	if second.Error() != first.Error() {
		t.Fatalf("repeat refusal text changed:\nfirst:  %s\nsecond: %s", first, second)
	}
	if counting.writes != writesAfterFirst {
		t.Fatalf("repeat sweep made %d additional writes, want zero", counting.writes-writesAfterFirst)
	}
}

// TestRetryControlHardFailWithoutHoldUnchanged is the regression guard: with
// no gc.on_hard_fail, or with "fail", a hard-classified attempt closes the
// control exactly as today — no hold keys, no drift-pending.
func TestRetryControlHardFailWithoutHoldUnchanged(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name string
		key  string
	}{
		{name: "key absent", key: ""},
		{name: "explicit fail", key: beadmeta.OnHardFailFail},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			spec := &formula.Step{ID: "review", Title: "Review", Type: "task", Retry: &formula.RetrySpec{MaxAttempts: 2}}
			root, control := makeRetryControl(t, store, "mol-test.review", spec, 2)
			if tc.key != "" {
				if err := store.SetMetadataBatch(control.ID, map[string]string{beadmeta.OnHardFailMetadataKey: tc.key}); err != nil {
					t.Fatalf("stamp on_hard_fail: %v", err)
				}
			}
			attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.review.attempt.1", 1, map[string]string{
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey: "approval_stale",
			})
			mustDep(t, store, control.ID, attempt1.ID, "blocks")

			result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
			if err != nil {
				t.Fatalf("processRetryControl: %v", err)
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
			if got := after.Metadata[beadmeta.HeldAttemptMetadataKey]; got != "" {
				t.Fatalf("gc.held_attempt = %q, want unset without hold", got)
			}
			if attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2"); attempt2.ID != "" {
				t.Fatalf("attempt 2 %s exists, want no spawn", attempt2.ID)
			}
		})
	}
}
