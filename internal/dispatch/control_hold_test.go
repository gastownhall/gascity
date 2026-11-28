package dispatch

import (
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/formula"
)

// heldRetryFixture is a workflow root, a retry control opted into
// on_hard_fail=hold, and its closed attempt 1.
type heldRetryFixture struct {
	root     beads.Bead
	control  beads.Bead
	attempt1 beads.Bead
}

// newHeldRetryFixture builds a root, an on_hard_fail=hold retry control with
// maxAttempts and a closed attempt 1 whose outcome metadata is attemptMeta.
// The control carries gc.root_store_ref, so ProcessControl's root gate is
// armed exactly as it is in production.
func newHeldRetryFixture(t *testing.T, store beads.Store, maxAttempts string, attemptMeta map[string]string) heldRetryFixture {
	t.Helper()
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Type:     "molecule",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "approve",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.root_store_ref":   "rig:gascity",
			"gc.step_ref":         "mol-test.approve",
			"gc.step_id":          "approve",
			"gc.max_attempts":     maxAttempts,
			"gc.on_exhausted":     "hard_fail",
			"gc.on_hard_fail":     "hold",
			"gc.source_step_spec": `{"id":"approve","title":"Approve","type":"task","retry":{"max_attempts":` + maxAttempts + `,"on_hard_fail":"hold"}}`,
			"gc.control_epoch":    "1",
		},
	})
	meta := map[string]string{
		"gc.root_bead_id":  root.ID,
		"gc.step_ref":      "mol-test.approve.attempt.1",
		"gc.attempt":       "1",
		"gc.retry_attempt": "1",
	}
	for k, v := range attemptMeta {
		meta[k] = v
	}
	attempt1 := mustCreate(t, store, beads.Bead{Title: "approve attempt 1", Metadata: meta})
	mustClose(t, store, attempt1.ID)
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	return heldRetryFixture{root: root, control: mustGet(t, store, control.ID), attempt1: attempt1}
}

// hardFailMeta is the worker close of an attempt the pack's gate rejected.
func hardFailMeta(reason string) map[string]string {
	return map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "hard",
		"gc.failure_reason": reason,
	}
}

// requireNoAttemptRef fails when any bead carries stepRef.
func requireNoAttemptRef(t *testing.T, store beads.Store, stepRef string) {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing beads: %v", err)
	}
	for _, b := range all {
		if b.Metadata["gc.step_ref"] == stepRef {
			t.Fatalf("bead %s carries %s, want no such attempt", b.ID, stepRef)
		}
	}
}

// requireHeldRefusal asserts err is the drift-pending hold refusal naming the
// attempt's failure reason and the release command for controlID.
func requireHeldRefusal(t *testing.T, err error, controlID, reason string) {
	t.Helper()
	if !errors.Is(err, ErrControlDriftPending) {
		t.Fatalf("err = %v, want ErrControlDriftPending", err)
	}
	for _, want := range []string{
		reason,
		"gc convoy release " + controlID + " --retry",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err = %q, want it to contain %q", err.Error(), want)
		}
	}
}

func TestRetryControlHoldsOnHardFailWhenOptedIn(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	fx := newHeldRetryFixture(t, store, "2", hardFailMeta("approval_stale"))

	_, err := ProcessControl(beadstest.Graph(store), fx.control, ProcessOptions{Work: beadstest.Work(store)})
	requireHeldRefusal(t, err, fx.control.ID, "approval_stale")

	after := mustGet(t, store, fx.control.ID)
	if after.Status != "open" {
		t.Fatalf("control status = %q, want open", after.Status)
	}
	if got := after.Metadata["gc.outcome"]; got != "" {
		t.Fatalf("control gc.outcome = %q, want unset", got)
	}
	if got := after.Metadata["gc.held_attempt"]; got != "1" {
		t.Fatalf("control gc.held_attempt = %q, want 1", got)
	}
	if !strings.Contains(after.Metadata["gc.attempt_log"], "approval_stale") {
		t.Fatalf("control gc.attempt_log = %q, want the held attempt recorded", after.Metadata["gc.attempt_log"])
	}
	requireNoAttemptRef(t, store, "mol-test.approve.attempt.2")
}

func TestHeldRetryControlRepeatSweepIsQuiet(t *testing.T) {
	t.Parallel()
	inner := beads.NewMemStore()
	fx := newHeldRetryFixture(t, inner, "2", hardFailMeta("approval_stale"))

	_, first := ProcessControl(beadstest.Graph(inner), fx.control, ProcessOptions{Work: beadstest.Work(inner)})
	requireHeldRefusal(t, first, fx.control.ID, "approval_stale")

	counting := &callCountingStore{Store: inner}
	_, second := ProcessControl(beadstest.Graph(counting), mustGet(t, inner, fx.control.ID), ProcessOptions{Work: beadstest.Work(counting)})
	requireHeldRefusal(t, second, fx.control.ID, "approval_stale")
	if second.Error() != first.Error() {
		t.Fatalf("repeat refusal = %q, want verbatim %q", second.Error(), first.Error())
	}
	if counting.writes != 0 {
		t.Fatalf("repeat sweep made %d store writes, want 0:\n%s", counting.writes, strings.Join(counting.ops, "\n"))
	}
}

// TestBuildAttemptRecipeStampsNestedRetryOnHardFail verifies that a retry
// child of a ralph body carries its on_hard_fail opt-in onto the nested retry
// control exactly as the top-level compiler does, and that a child without the
// opt-in carries no key.
func TestBuildAttemptRecipeStampsNestedRetryOnHardFail(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "self-review",
		Title: "Self Review",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{
				ID:    "approve",
				Title: "Approve",
				Type:  "task",
				Retry: &formula.RetrySpec{MaxAttempts: 1, OnHardFail: "hold"},
			},
			{
				ID:    "apply",
				Title: "Apply",
				Type:  "task",
				Needs: []string{"approve"},
				Retry: &formula.RetrySpec{MaxAttempts: 2},
			},
		},
	}
	control := beads.Bead{
		ID: "gc-1",
		Metadata: map[string]string{
			"gc.step_id":  "self-review",
			"gc.step_ref": "mol-demo.self-review",
		},
	}

	recipe := buildAttemptRecipe(step, control, 1)

	approve := recipe.StepByID("mol-demo.self-review.iteration.1.approve")
	if approve == nil {
		t.Fatal("approve child step not found in recipe")
	}
	if got := approve.Metadata["gc.on_hard_fail"]; got != "hold" {
		t.Fatalf("approve gc.on_hard_fail = %q, want hold", got)
	}
	apply := recipe.StepByID("mol-demo.self-review.iteration.1.apply")
	if apply == nil {
		t.Fatal("apply child step not found in recipe")
	}
	if got, ok := apply.Metadata["gc.on_hard_fail"]; ok {
		t.Fatalf("apply gc.on_hard_fail = %q, want absent", got)
	}
}

func TestRetryControlHardFailWithoutHoldUnchanged(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		meta map[string]string // applied to the control; "" deletes the key
	}{
		{name: "no on_hard_fail", meta: map[string]string{"gc.on_hard_fail": ""}},
		{name: "on_hard_fail=fail", meta: map[string]string{"gc.on_hard_fail": "fail"}},
		{name: "teardown tail with hold", meta: map[string]string{"gc.scope_role": "teardown"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := beads.NewMemStore()
			fx := newHeldRetryFixture(t, store, "2", hardFailMeta("approval_stale"))
			if err := store.SetMetadataBatch(fx.control.ID, tc.meta); err != nil {
				t.Fatalf("setting control metadata: %v", err)
			}

			result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, fx.control.ID), ProcessOptions{Work: beadstest.Work(store)})
			if err != nil {
				t.Fatalf("ProcessControl: %v", err)
			}
			if result.Action != "hard-fail" {
				t.Fatalf("action = %q, want hard-fail", result.Action)
			}
			after := mustGet(t, store, fx.control.ID)
			if after.Status != "closed" ||
				after.Metadata["gc.outcome"] != "fail" ||
				after.Metadata["gc.final_disposition"] != "hard_fail" ||
				after.Metadata["gc.failed_attempt"] != "1" ||
				after.Metadata["gc.failure_reason"] != "approval_stale" {
				t.Fatalf("control = %s %v, want closed hard_fail", after.Status, after.Metadata)
			}
			if got := after.Metadata["gc.held_attempt"]; got != "" {
				t.Fatalf("gc.held_attempt = %q, want unset", got)
			}
		})
	}
}
