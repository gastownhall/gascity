package dispatch

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/session"
)

// ---------------------------------------------------------------------------
// Integration tests: full retry/ralph lifecycle through processRetryControl
// and processRalphControl, including molecule.Attach for spawning attempts.
// ---------------------------------------------------------------------------

// makeRetryControl creates a workflow root + retry control bead with frozen step spec.
func makeRetryControl(t *testing.T, store beads.Store, stepRef string, spec *formula.Step, maxAttempts int) (root, control beads.Bead) {
	t.Helper()
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	root = mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control = mustCreate(t, store, beads.Bead{
		Title: spec.Title + " (retry)",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         stepRef,
			"gc.step_id":          spec.ID,
			"gc.max_attempts":     strconv.Itoa(maxAttempts),
			"gc.on_exhausted":     "hard_fail",
			"gc.source_step_spec": string(specJSON),
			"gc.control_epoch":    "1",
		},
	})
	return
}

// makeAttemptBead creates and closes an attempt bead with the given outcome metadata.
func makeAttemptBead(t *testing.T, store beads.Store, rootID, stepRef string, attemptNum int, meta map[string]string) beads.Bead {
	t.Helper()
	baseMeta := map[string]string{
		"gc.root_bead_id": rootID,
		"gc.step_ref":     stepRef,
		"gc.attempt":      strconv.Itoa(attemptNum),
	}
	for k, v := range meta {
		baseMeta[k] = v
	}
	b := mustCreate(t, store, beads.Bead{
		Title:    "attempt " + strconv.Itoa(attemptNum),
		Metadata: baseMeta,
	})
	mustClose(t, store, b.ID)
	return b
}

// TestSpawnNextAttemptPreservesTopLevelStepContract guards the frozen-spec to
// molecule.Attach boundary used by both retry and Ralph controls. A regenerated
// top-level attempt must carry the same worker task and formula-owned contract
// metadata as the source step; otherwise the worker is launched with no task.
func TestSpawnNextAttemptPreservesTopLevelStepContract(t *testing.T) {
	t.Parallel()

	const (
		description = "Read the prior failure, repair the canonical artifact, and report the result."
		resultPath  = ".gc/artifacts/run/delivery/requirements.md"
	)

	tests := []struct {
		name      string
		kind      string
		stepRef   string
		attemptID func(int) string
		configure func(*formula.Step)
	}{
		{
			name:    "retry",
			kind:    beadmeta.KindRetry,
			stepRef: "mol-test.requirements",
			attemptID: func(attempt int) string {
				return "mol-test.requirements.attempt." + strconv.Itoa(attempt)
			},
			configure: func(step *formula.Step) {
				step.Retry = &formula.RetrySpec{MaxAttempts: 3}
			},
		},
		{
			name:    "ralph",
			kind:    beadmeta.KindRalph,
			stepRef: "mol-test.requirements-loop",
			attemptID: func(attempt int) string {
				return "mol-test.requirements-loop.iteration." + strconv.Itoa(attempt)
			},
			configure: func(step *formula.Step) {
				step.Ralph = &formula.RalphSpec{MaxAttempts: 3}
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, attempt := range []int{2, 3} {
				t.Run("attempt_"+strconv.Itoa(attempt), func(t *testing.T) {
					t.Parallel()
					store := beads.NewMemStore()
					step := &formula.Step{
						ID:          "requirements",
						Title:       "Write requirements",
						Description: description,
						Type:        "task",
						Metadata: map[string]string{
							"gc.result_contract":   "gc.build.requirements.v1",
							"gc.requirements_path": resultPath,
						},
					}
					tc.configure(step)

					specJSON, err := json.Marshal(step)
					if err != nil {
						t.Fatalf("marshal frozen step spec: %v", err)
					}
					root := mustCreate(t, store, beads.Bead{
						Title:    "workflow",
						Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow},
					})
					control := mustCreate(t, store, beads.Bead{
						Title: "requirements control",
						Metadata: map[string]string{
							beadmeta.KindMetadataKey:           tc.kind,
							beadmeta.RootBeadIDMetadataKey:     root.ID,
							beadmeta.StepRefMetadataKey:        tc.stepRef,
							beadmeta.StepIDMetadataKey:         step.ID,
							beadmeta.SourceStepSpecMetadataKey: string(specJSON),
							beadmeta.ControlEpochMetadataKey:   "1",
						},
					})

					if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, attempt, ProcessOptions{Work: beadstest.Work(store)}); err != nil {
						t.Fatalf("spawnNextAttempt: %v", err)
					}

					got := findAttemptByRef(t, store, root.ID, tc.attemptID(attempt))
					if got.Description != description {
						t.Fatalf("description = %q, want frozen task %q", got.Description, description)
					}
					if got.Metadata["gc.result_contract"] != "gc.build.requirements.v1" {
						t.Fatalf("gc.result_contract = %q, want preserved", got.Metadata["gc.result_contract"])
					}
					if got.Metadata["gc.requirements_path"] != resultPath {
						t.Fatalf("gc.requirements_path = %q, want %q", got.Metadata["gc.requirements_path"], resultPath)
					}
				})
			}
		})
	}
}

// TestRetryLifecycleTransientThenPass exercises the full lifecycle:
// attempt 1 fails transient → processRetryControl spawns attempt 2 via Attach →
// attempt 2 passes → processRetryControl closes control as pass.
func TestRetryLifecycleTransientThenPass(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "review",
		Title: "Review",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
	}
	root, control := makeRetryControl(t, store, "mol-test.review", spec, 3)

	// --- Attempt 1: transient failure ---
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.review.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "rate_limited",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 1: %v", err)
	}
	if result.Action != "retry" {
		t.Fatalf("attempt 1 action = %q, want retry", result.Action)
	}

	// Control should still be open, epoch advanced.
	controlAfter1 := mustGet(t, store, control.ID)
	if controlAfter1.Status != "open" {
		t.Fatalf("control status after attempt 1 = %q, want open", controlAfter1.Status)
	}
	if controlAfter1.Metadata["gc.control_epoch"] != "2" {
		t.Fatalf("epoch after attempt 1 = %q, want 2", controlAfter1.Metadata["gc.control_epoch"])
	}

	// Attach should have created attempt 2 beads in the store.
	// Find attempt 2 by step_ref pattern.
	attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 was not created by Attach")
	}
	if attempt2.Metadata["gc.attempt"] != "2" {
		t.Fatalf("attempt 2 gc.attempt = %q, want 2", attempt2.Metadata["gc.attempt"])
	}
	if attempt2.Metadata["gc.root_bead_id"] != root.ID {
		t.Fatalf("attempt 2 gc.root_bead_id = %q, want %q", attempt2.Metadata["gc.root_bead_id"], root.ID)
	}

	// --- Attempt 2: pass ---
	// Close attempt 2 with pass outcome.
	if err := store.SetMetadataBatch(attempt2.ID, map[string]string{
		"gc.outcome":     "pass",
		"gc.output_json": `{"verdict":"approved"}`,
	}); err != nil {
		t.Fatalf("set attempt 2 metadata: %v", err)
	}
	mustClose(t, store, attempt2.ID)

	// Process control again — should see attempt 2 passed.
	result2, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 2: %v", err)
	}
	if result2.Action != "pass" {
		t.Fatalf("attempt 2 action = %q, want pass", result2.Action)
	}

	// Control should be closed with pass outcome and propagated output.
	controlFinal := mustGet(t, store, control.ID)
	if controlFinal.Status != "closed" {
		t.Fatalf("control final status = %q, want closed", controlFinal.Status)
	}
	if controlFinal.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("control outcome = %q, want pass", controlFinal.Metadata["gc.outcome"])
	}
	if controlFinal.Metadata["gc.output_json"] != `{"verdict":"approved"}` {
		t.Fatalf("control output_json = %q, want propagated", controlFinal.Metadata["gc.output_json"])
	}

	// Attempt log should have 2 entries.
	var log []map[string]string
	if err := json.Unmarshal([]byte(controlFinal.Metadata["gc.attempt_log"]), &log); err != nil {
		t.Fatalf("unmarshal attempt_log: %v", err)
	}
	if len(log) != 2 {
		t.Fatalf("attempt_log entries = %d, want 2", len(log))
	}
	if log[0]["outcome"] != "transient" || log[0]["action"] != "retry" {
		t.Errorf("log[0] = %v, want transient/retry", log[0])
	}
	if log[1]["outcome"] != "pass" || log[1]["action"] != "close" {
		t.Errorf("log[1] = %v, want pass/close", log[1])
	}
}

// closedRootRetryControl returns a retry control whose attempt 1 failed
// transiently, under a workflow root that is already closed, so the attempt
// Attach mints next is rooted at the control and reached only through the
// control's dependency edges.
func closedRootRetryControl(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	spec := &formula.Step{
		ID:    "review",
		Title: "Review",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
	}
	root, control := makeRetryControl(t, store, "mol-test.review", spec, 3)
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.review.attempt.1", 1, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey: "rate_limited",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	mustClose(t, store, root.ID)
	return control
}

// retryIntoPassedSecondAttempt processes a closedRootRetryControl control once,
// which must retry into attempt 2, then closes attempt 2 as passed.
func retryIntoPassedSecondAttempt(t *testing.T, store beads.Store, controlID string) beads.Bead {
	t.Helper()
	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, controlID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 1: %v", err)
	}
	if result.Action != "retry" || result.Created != 1 {
		t.Fatalf("attempt 1 result = %+v, want one retry", result)
	}

	attempt2 := findAttemptByRef(t, store, controlID, "mol-test.review.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 was not created under the retry control")
	}
	if err := store.SetMetadataBatch(attempt2.ID, map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass,
	}); err != nil {
		t.Fatalf("set attempt 2 outcome: %v", err)
	}
	mustClose(t, store, attempt2.ID)
	return attempt2
}

// requireSecondAttemptEvaluated processes the control again and requires it to
// evaluate the passed attempt 2: a pass that closes the control.
func requireSecondAttemptEvaluated(t *testing.T, store beads.Store, controlID string) {
	t.Helper()
	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, controlID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 2: %v", err)
	}
	if result.Action != "pass" {
		t.Fatalf("closed workflow root retried attempt 2 instead of evaluating it: result=%+v", result)
	}
	control := mustGet(t, store, controlID)
	if control.Status != "closed" || control.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("control after attempt 2 = status %q outcome %q, want closed with outcome pass",
			control.Status, control.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

func TestRetryLifecycleClosedWorkflowRootEvaluatesSecondAttemptOnce(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	control := closedRootRetryControl(t, store)
	retryIntoPassedSecondAttempt(t, store, control.ID)
	requireSecondAttemptEvaluated(t, store, control.ID)

	control = mustGet(t, store, control.ID)
	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{Work: beadstest.Work(store)}); err != nil {
		t.Fatalf("replay spawnNextAttempt attempt 2: %v", err)
	}
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list attempts: %v", err)
	}
	count := 0
	for _, candidate := range all {
		if candidate.Metadata[beadmeta.StepRefMetadataKey] == "mol-test.review.attempt.2" {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("duplicate attempt 2 after closed-root replay: got %d copies, want 1", count)
	}
}

// TestRetryLifecycleClosedWorkflowRootSkipsDanglingDependency pins that a
// dependency edge whose target no longer exists does not stop a closed-root
// control from evaluating attempt 2. An absent bead cannot be the latest
// attempt; failing the walk on it, or answering with the root's attempt 1
// instead, would retry the control on every pass.
func TestRetryLifecycleClosedWorkflowRootSkipsDanglingDependency(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	control := closedRootRetryControl(t, store)
	mustDep(t, store, control.ID, "gc-vanished", "blocks")

	retryIntoPassedSecondAttempt(t, store, control.ID)
	requireSecondAttemptEvaluated(t, store, control.ID)
}

// TestRetryLifecycleClosedWorkflowRootNeverReadsExternalDependency pins that
// the closed-root dependency walk skips an "external:" target without reading
// it: the reference has no bead to read, so the walk must not depend on how a
// store answers a read of one.
func TestRetryLifecycleClosedWorkflowRootNeverReadsExternalDependency(t *testing.T) {
	t.Parallel()
	const externalRef = "external:upstream:capability"
	base := beads.NewMemStore()
	store := failGetStore{Store: base, failID: externalRef, err: errors.New("read an external reference")}
	control := closedRootRetryControl(t, store)
	mustDep(t, store, control.ID, externalRef, "blocks")

	retryIntoPassedSecondAttempt(t, store, control.ID)
	requireSecondAttemptEvaluated(t, store, control.ID)
}

// TestRetryLifecycleClosedWorkflowRootReturnsDependencyReadError pins that a
// failed read of a closed-root control's dependency is the pass's error, still
// classified as the store being unavailable, and is not answered with the
// root's attempt 1: that answer retries a control whose attempt 2 passed.
func TestRetryLifecycleClosedWorkflowRootReturnsDependencyReadError(t *testing.T) {
	t.Parallel()
	base := beads.NewMemStore()
	control := closedRootRetryControl(t, base)
	attempt2 := retryIntoPassedSecondAttempt(t, base, control.ID)

	readErr := errors.New("connection refused")
	store := failGetStore{Store: base, failID: attempt2.ID, err: readErr}
	before := mustGet(t, base, control.ID)
	_, err := processRetryControl(beadstest.Graph(store), before, ProcessOptions{Work: beadstest.Work(store)})
	if !errors.Is(err, readErr) {
		t.Fatalf("processRetryControl attempt 2 error = %v, want the dependency read error", err)
	}
	if tier := ClassifyControllerError(err); tier != TierAvailability {
		t.Fatalf("ClassifyControllerError(%v) = %v, want %v", err, tier, TierAvailability)
	}
	after := mustGet(t, base, control.ID)
	wantEpoch := before.Metadata[beadmeta.ControlEpochMetadataKey]
	if after.Status != "open" || after.Metadata[beadmeta.ControlEpochMetadataKey] != wantEpoch {
		t.Fatalf("control after failed read = status %q epoch %q, want open at epoch %q",
			after.Status, after.Metadata[beadmeta.ControlEpochMetadataKey], wantEpoch)
	}
	if attempt3 := findAttemptByRef(t, base, control.ID, "mol-test.review.attempt.3"); attempt3.ID != "" {
		t.Fatalf("failed dependency read spawned attempt 3 %s", attempt3.ID)
	}
}

func TestNestedRalphUnderRetryAdvancesPastSecondIterationThroughProcessControl(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()
	opts := testProcessOptionsWithControlDispatcher("")
	const storeRef = "city:test-city"
	spec := &formula.Step{
		ID:    "outer",
		Title: "Outer",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
		Children: []*formula.Step{{
			ID:    "inner",
			Title: "Inner",
			Type:  "task",
			Ralph: &formula.RalphSpec{MaxAttempts: 4, Check: &formula.RalphCheckSpec{Mode: "exec", Path: "unused.sh"}},
		}},
	}
	root, outer := makeRetryControl(t, store, "mol-test.outer", spec, 3)
	for _, id := range []string{root.ID, outer.ID} {
		if err := store.SetMetadata(id, beadmeta.RootStoreRefMetadataKey, storeRef); err != nil {
			t.Fatalf("set root store ref on %s: %v", id, err)
		}
	}
	outerAttempt1 := makeAttemptBead(t, store, root.ID, "mol-test.outer.attempt.1", 1, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey: "rate_limited",
	})
	mustDep(t, store, outer.ID, outerAttempt1.ID, "blocks")

	result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, outer.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl outer: %v", err)
	}
	if result.Action != "retry" || result.Created != 1 {
		t.Fatalf("outer result = %+v, want one retry", result)
	}
	if got := mustGet(t, store, root.ID).Status; got != "open" {
		t.Fatalf("workflow root status = %q, want open", got)
	}

	inner := findAttemptByRef(t, store, root.ID, "mol-test.outer.attempt.2.inner")
	if inner.ID == "" {
		t.Fatal("outer attempt 2 did not create the inner ralph control")
	}
	if inner.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindRalph {
		t.Fatalf("inner control kind = %q, want ralph", inner.Metadata[beadmeta.KindMetadataKey])
	}
	if got := inner.Metadata[beadmeta.RootStoreRefMetadataKey]; got != storeRef {
		t.Fatalf("inner control %s = %q, want %q", beadmeta.RootStoreRefMetadataKey, got, storeRef)
	}
	if got := beadmeta.ResolveRunID(inner.Metadata, inner.ID, ""); got != root.ID {
		t.Fatalf("inner control run id = %q, want workflow root %s", got, root.ID)
	}

	for iteration := 1; iteration <= 2; iteration++ {
		ref := fmt.Sprintf("mol-test.outer.attempt.2.inner.iteration.%d", iteration)
		current := findAttemptByRef(t, store, root.ID, ref)
		if current.ID == "" {
			t.Fatalf("inner iteration %d (%s) was not created", iteration, ref)
		}
		if got := beadmeta.ResolveRunID(current.Metadata, current.ID, ""); got != root.ID {
			t.Fatalf("inner iteration %d run id = %q, want workflow root %s", iteration, got, root.ID)
		}
		if err := store.SetMetadata(current.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomeFail); err != nil {
			t.Fatalf("fail inner iteration %d: %v", iteration, err)
		}
		mustClose(t, store, current.ID)

		result, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, inner.ID), opts)
		if err != nil {
			t.Fatalf("ProcessControl inner after iteration %d: %v", iteration, err)
		}
		if result.Action != "retry" || result.Created != 1 {
			t.Fatalf("inner after iteration %d = %+v, want a retry spawning iteration %d", iteration, result, iteration+1)
		}
	}

	third := findAttemptByRef(t, store, root.ID, "mol-test.outer.attempt.2.inner.iteration.3")
	if third.ID == "" {
		t.Fatal("inner ralph did not advance past iteration 2")
	}
	if got := mustGet(t, store, inner.ID); got.Status != "open" || got.Metadata[beadmeta.ControlEpochMetadataKey] != "3" {
		t.Fatalf("inner control after iteration 2 = status %q epoch %q, want open/3", got.Status, got.Metadata[beadmeta.ControlEpochMetadataKey])
	}
}

// TestRetryLifecycleAttachedAttemptExemptFromFalseScopeAbort reproduces
// gc-yydp6f end to end: an Attach-spawned retry attempt that bare-closes with
// a typed deliverable disposition (no flat gc.outcome) must carry
// gc.logical_bead_id so isRetryAttemptSubject recognizes it, both at the
// scope-check that blocks directly on the attempt bead and at
// workflow-finalize's root-wide terminal-abort-scope scan. Without the fix,
// buildAttemptRecipe stamped gc.control_for but not gc.logical_bead_id, so a
// passing attempt with an abort_scope step and no flat outcome was
// misclassified as a terminal failure and falsely aborted the scope /
// failed the workflow despite the logical retry closing pass.
func TestRetryLifecycleAttachedAttemptExemptFromFalseScopeAbort(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "review",
		Title: "Review",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
		Metadata: map[string]string{
			"gc.on_fail": "abort_scope",
		},
	}
	root, control := makeRetryControl(t, store, "mol-scoped-work.review", spec, 3)

	// --- Attempt 1: transient failure, spawns attempt 2 via Attach ---
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-scoped-work.review.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "rate_limited",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	result1, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 1: %v", err)
	}
	if result1.Action != "retry" {
		t.Fatalf("attempt 1 action = %q, want retry", result1.Action)
	}

	attempt2 := findAttemptByRef(t, store, root.ID, "mol-scoped-work.review.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 was not created by Attach")
	}
	if attempt2.Metadata["gc.on_fail"] != "abort_scope" {
		t.Fatalf("attempt 2 gc.on_fail = %q, want abort_scope propagated from frozen step spec", attempt2.Metadata["gc.on_fail"])
	}
	// This is the regression guard: buildAttemptRecipe must stamp
	// gc.logical_bead_id alongside gc.control_for so isRetryAttemptSubject
	// recognizes this attempt root as retry-managed.
	if attempt2.Metadata["gc.logical_bead_id"] != control.ID {
		t.Fatalf("attempt 2 gc.logical_bead_id = %q, want %q (control ID)", attempt2.Metadata["gc.logical_bead_id"], control.ID)
	}

	// --- Attempt 2: deliverable pass, bare-closed (no flat gc.outcome) ---
	// gc-outcome-close records work_id = the closed bead's own ID and does
	// not set a flat gc.outcome; the disposition envelope is the only
	// record of the passing verdict.
	disposition := fmt.Sprintf(`{"contract_version":1,"disposition":"deliverable","work_id":%q,"recorded_by":"formula-step","reason":"done","producer":"formula-step"}`, attempt2.ID)
	if err := store.SetMetadata(attempt2.ID, "gc.coordinator_outcome.producer_disposition", disposition); err != nil {
		t.Fatalf("set producer_disposition: %v", err)
	}
	mustClose(t, store, attempt2.ID)

	result2, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 2: %v", err)
	}
	if result2.Action != "pass" {
		t.Fatalf("attempt 2 action = %q, want pass", result2.Action)
	}
	controlFinal := mustGet(t, store, control.ID)
	if controlFinal.Status != "closed" || controlFinal.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("control = status %q outcome %q, want closed/pass", controlFinal.Status, controlFinal.Metadata["gc.outcome"])
	}

	// --- Scope check blocks directly on the attempt bead, mirroring the
	// bug's exact wiring (scope-check -> attempt root, not the logical
	// retry control). A downstream "submission" sibling remains open. ---
	const scopeRef = "mol-scoped-work"
	scopeBody := mustCreate(t, store, beads.Bead{
		Title: "scoped work body",
		Metadata: map[string]string{
			"gc.kind":         "scope",
			"gc.scope_role":   "body",
			"gc.root_bead_id": root.ID,
			"gc.scope_ref":    scopeRef,
		},
	})
	submission := mustCreate(t, store, beads.Bead{
		Title: "submission",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.scope_ref":    scopeRef,
			"gc.step_ref":     scopeRef + ".submission",
		},
	})
	scopeCheck := mustCreate(t, store, beads.Bead{
		Title: "scope check",
		Metadata: map[string]string{
			"gc.kind":         "scope-check",
			"gc.root_bead_id": root.ID,
			"gc.scope_ref":    scopeRef,
		},
	})
	mustDep(t, store, scopeCheck.ID, attempt2.ID, "blocks")

	scResult, err := processScopeCheck(beadstest.Graph(store), mustGet(t, store, scopeCheck.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processScopeCheck: %v", err)
	}
	if !scResult.Processed || scResult.Action != "continue" {
		t.Fatalf("scope-check result = %+v, want processed continue (no false abort)", scResult)
	}
	if scResult.Skipped != 0 {
		t.Fatalf("scope-check skipped = %d, want 0 (no siblings skipped)", scResult.Skipped)
	}
	submissionAfterScopeCheck := mustGet(t, store, submission.ID)
	if submissionAfterScopeCheck.Status != "open" {
		t.Fatalf("submission status = %q after scope-check, want open (not skipped)", submissionAfterScopeCheck.Status)
	}
	scopeBodyAfterScopeCheck := mustGet(t, store, scopeBody.ID)
	if scopeBodyAfterScopeCheck.Status != "open" {
		t.Fatalf("scope body status = %q after scope-check, want open (scope not aborted or prematurely closed)", scopeBodyAfterScopeCheck.Status)
	}

	// --- Submission completes normally, then workflow-finalize must pass,
	// proving the fix also prevents workflowRootHasTerminalAbortScopeFailure
	// from downgrading the workflow outcome due to attempt 2's bare close. ---
	if err := store.SetMetadata(submission.ID, "gc.outcome", "pass"); err != nil {
		t.Fatalf("set submission outcome: %v", err)
	}
	mustClose(t, store, submission.ID)

	finalizer := mustCreate(t, store, beads.Bead{
		Title: "Finalize workflow",
		Metadata: map[string]string{
			"gc.kind":         "workflow-finalize",
			"gc.root_bead_id": root.ID,
		},
	})
	mustDep(t, store, finalizer.ID, control.ID, "blocks")
	mustDep(t, store, finalizer.ID, submission.ID, "blocks")

	finalResult, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, finalizer.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("ProcessControl(workflow-finalize): %v", err)
	}
	if !finalResult.Processed || finalResult.Action != "workflow-pass" {
		t.Fatalf("workflow-finalize result = %+v, want processed workflow-pass", finalResult)
	}
	rootAfter := mustGet(t, store, root.ID)
	if rootAfter.Status != "closed" || rootAfter.Metadata["gc.outcome"] != "pass" {
		t.Fatalf("workflow root = status %q outcome %q, want closed/pass", rootAfter.Status, rootAfter.Metadata["gc.outcome"])
	}
}

func TestRetryLifecycleRequiredOutputMissingDoesNotPass(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "prepare-items",
		Title: "Prepare Items",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 2},
	}
	root, control := makeRetryControl(t, store, "mol-test.prepare-items", spec, 2)

	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.prepare-items.attempt.1", 1, map[string]string{
		"gc.outcome":              "pass",
		"gc.output_json_required": "true",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	result, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 1: %v", err)
	}
	if result.Action != "retry" {
		t.Fatalf("attempt 1 action = %q, want retry", result.Action)
	}

	attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.prepare-items.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 was not created by Attach")
	}
	if err := store.SetMetadataBatch(attempt2.ID, map[string]string{
		"gc.outcome":              "pass",
		"gc.output_json_required": "true",
	}); err != nil {
		t.Fatalf("set attempt 2 metadata: %v", err)
	}
	mustClose(t, store, attempt2.ID)

	result2, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl attempt 2: %v", err)
	}
	if result2.Action != "fail" {
		t.Fatalf("attempt 2 action = %q, want fail", result2.Action)
	}

	controlFinal := mustGet(t, store, control.ID)
	if controlFinal.Status != "closed" {
		t.Fatalf("control final status = %q, want closed", controlFinal.Status)
	}
	if controlFinal.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("control outcome = %q, want fail", controlFinal.Metadata["gc.outcome"])
	}
	if controlFinal.Metadata["gc.failure_reason"] != "missing_required_output_json" {
		t.Fatalf("control failure_reason = %q, want missing_required_output_json", controlFinal.Metadata["gc.failure_reason"])
	}
	if controlFinal.Metadata["gc.output_json"] != "" {
		t.Fatalf("control output_json = %q, want empty", controlFinal.Metadata["gc.output_json"])
	}
}

// TestRetryLifecycleExhaustion exercises: attempt 1 fails → retry →
// attempt 2 fails → retry → attempt 3 fails → exhausted (hard_fail).
func TestRetryLifecycleExhaustion(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "deploy",
		Title: "Deploy",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
	}
	root, control := makeRetryControl(t, store, "mol-test.deploy", spec, 3)

	// --- Attempt 1: transient ---
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.deploy.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "timeout",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	result1, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("round 1: %v", err)
	}
	if result1.Action != "retry" {
		t.Fatalf("round 1 action = %q, want retry", result1.Action)
	}

	// --- Attempt 2: transient ---
	attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.deploy.attempt.2")
	if err := store.SetMetadataBatch(attempt2.ID, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "network_error",
	}); err != nil {
		t.Fatalf("set attempt 2 meta: %v", err)
	}
	mustClose(t, store, attempt2.ID)

	result2, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("round 2: %v", err)
	}
	if result2.Action != "retry" {
		t.Fatalf("round 2 action = %q, want retry", result2.Action)
	}

	// --- Attempt 3: transient (exhausted) ---
	attempt3 := findAttemptByRef(t, store, root.ID, "mol-test.deploy.attempt.3")
	if err := store.SetMetadataBatch(attempt3.ID, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "still_broken",
	}); err != nil {
		t.Fatalf("set attempt 3 meta: %v", err)
	}
	mustClose(t, store, attempt3.ID)

	result3, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("round 3: %v", err)
	}
	if result3.Action != "fail" {
		t.Fatalf("round 3 action = %q, want fail (exhausted)", result3.Action)
	}

	// Control should be closed with fail + hard_fail disposition.
	controlFinal := mustGet(t, store, control.ID)
	if controlFinal.Status != "closed" {
		t.Fatalf("control status = %q, want closed", controlFinal.Status)
	}
	if controlFinal.Metadata["gc.outcome"] != "fail" {
		t.Fatalf("control outcome = %q, want fail", controlFinal.Metadata["gc.outcome"])
	}
	if controlFinal.Metadata["gc.final_disposition"] != "hard_fail" {
		t.Fatalf("disposition = %q, want hard_fail", controlFinal.Metadata["gc.final_disposition"])
	}

	// Attempt log should have 3 entries.
	var log []map[string]string
	if err := json.Unmarshal([]byte(controlFinal.Metadata["gc.attempt_log"]), &log); err != nil {
		t.Fatalf("unmarshal attempt_log: %v", err)
	}
	if len(log) != 3 {
		t.Fatalf("attempt_log entries = %d, want 3", len(log))
	}
}

// TestRetryLifecycleEpochAdvancesPerAttempt verifies that each retry
// Attach increments the epoch, preventing stale controllers from acting.
func TestRetryLifecycleEpochAdvancesPerAttempt(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "build",
		Title: "Build",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 5},
	}
	root, control := makeRetryControl(t, store, "mol-test.build", spec, 5)

	// Create and fail 3 attempts, checking epoch each time.
	for i := 1; i <= 3; i++ {
		ref := "mol-test.build.attempt." + strconv.Itoa(i)
		if i == 1 {
			// First attempt created manually (compiler would normally do this).
			attempt := makeAttemptBead(t, store, root.ID, ref, i, map[string]string{
				"gc.outcome":        "fail",
				"gc.failure_class":  "transient",
				"gc.failure_reason": "flaky",
			})
			mustDep(t, store, control.ID, attempt.ID, "blocks")
		} else {
			// Subsequent attempts created by Attach — find and fail them.
			attempt := findAttemptByRef(t, store, root.ID, ref)
			if attempt.ID == "" {
				t.Fatalf("attempt %d not found", i)
			}
			if err := store.SetMetadataBatch(attempt.ID, map[string]string{
				"gc.outcome":        "fail",
				"gc.failure_class":  "transient",
				"gc.failure_reason": "flaky",
			}); err != nil {
				t.Fatalf("set attempt %d meta: %v", i, err)
			}
			mustClose(t, store, attempt.ID)
		}

		_, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
		if err != nil {
			t.Fatalf("processRetryControl round %d: %v", i, err)
		}

		expectedEpoch := strconv.Itoa(i + 1)
		actual := mustGet(t, store, control.ID).Metadata["gc.control_epoch"]
		if actual != expectedEpoch {
			t.Fatalf("epoch after round %d = %q, want %q", i, actual, expectedEpoch)
		}
	}
}

// TestBuildAttemptRecipeEnrichesNestedRetryChildren verifies that
// buildAttemptRecipe propagates gc.kind, gc.source_step_spec,
// gc.control_epoch, gc.max_attempts for nested retry children.
func TestBuildAttemptRecipeEnrichesNestedRetryChildren(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "self-review",
		Title: "Self Review",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{
				ID:    "review-code",
				Title: "Review Code",
				Type:  "task",
				Retry: &formula.RetrySpec{MaxAttempts: 3, OnExhausted: "soft_fail"},
			},
			{
				ID:    "apply-fixes",
				Title: "Apply Fixes",
				Type:  "task",
				Needs: []string{"review-code"},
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

	recipe := buildAttemptRecipe(step, control, 2)

	// Should have 6 steps: scope root + 2 children + 1 spec bead + 2 scope-checks.
	if len(recipe.Steps) != 6 {
		t.Fatalf("steps = %d, want 6", len(recipe.Steps))
	}

	// Find the review-code child step.
	var reviewStep *formula.RecipeStep
	var specStep *formula.RecipeStep
	var reviewScopeCheck *formula.RecipeStep
	var applyScopeCheck *formula.RecipeStep
	for i := range recipe.Steps {
		if recipe.Steps[i].ID == "mol-demo.self-review.iteration.2.review-code" {
			reviewStep = &recipe.Steps[i]
		}
		if recipe.Steps[i].ID == "mol-demo.self-review.iteration.2.review-code.spec" {
			specStep = &recipe.Steps[i]
		}
		if recipe.Steps[i].ID == "mol-demo.self-review.iteration.2.review-code-scope-check" {
			reviewScopeCheck = &recipe.Steps[i]
		}
		if recipe.Steps[i].ID == "mol-demo.self-review.iteration.2.apply-fixes-scope-check" {
			applyScopeCheck = &recipe.Steps[i]
		}
	}
	if reviewStep == nil {
		t.Fatal("review-code child step not found in recipe")
	}

	// Should have retry-specific metadata.
	if reviewStep.Metadata["gc.kind"] != "retry" {
		t.Errorf("review-code gc.kind = %q, want retry", reviewStep.Metadata["gc.kind"])
	}
	if reviewStep.Metadata["gc.max_attempts"] != "3" {
		t.Errorf("review-code gc.max_attempts = %q, want 3", reviewStep.Metadata["gc.max_attempts"])
	}
	if reviewStep.Metadata["gc.control_epoch"] != "1" {
		t.Errorf("review-code gc.control_epoch = %q, want 1", reviewStep.Metadata["gc.control_epoch"])
	}
	if reviewStep.Metadata["gc.on_exhausted"] != "soft_fail" {
		t.Errorf("review-code gc.on_exhausted = %q, want soft_fail", reviewStep.Metadata["gc.on_exhausted"])
	}

	// Frozen step spec stored as a separate spec bead.
	if specStep == nil {
		t.Fatal("review-code.spec bead not found in recipe")
	}
	if reviewScopeCheck == nil {
		t.Fatal("review-code scope-check bead not found in recipe")
	}
	if applyScopeCheck == nil {
		t.Fatal("apply-fixes scope-check bead not found in recipe")
	}
	if specStep.Metadata["gc.kind"] != "spec" {
		t.Errorf("spec gc.kind = %q, want spec", specStep.Metadata["gc.kind"])
	}
	if reviewScopeCheck.Metadata["gc.kind"] != "scope-check" {
		t.Errorf("review-code scope-check gc.kind = %q, want scope-check", reviewScopeCheck.Metadata["gc.kind"])
	}
	if applyScopeCheck.Metadata["gc.kind"] != "scope-check" {
		t.Errorf("apply-fixes scope-check gc.kind = %q, want scope-check", applyScopeCheck.Metadata["gc.kind"])
	}
	var frozenSpec formula.Step
	if err := json.Unmarshal([]byte(specStep.Description), &frozenSpec); err != nil {
		t.Fatalf("unmarshal frozen spec: %v", err)
	}
	if frozenSpec.ID != "review-code" {
		t.Errorf("frozen spec ID = %q, want review-code", frozenSpec.ID)
	}
	if frozenSpec.Retry == nil || frozenSpec.Retry.MaxAttempts != 3 {
		t.Errorf("frozen spec retry = %+v, want MaxAttempts=3", frozenSpec.Retry)
	}
}

// TestBuildAttemptRecipeEnrichesNestedRalphChildren verifies that
// buildAttemptRecipe propagates gc.kind, gc.check_*, and a spec bead
// for nested ralph children.
func TestBuildAttemptRecipeEnrichesNestedRalphChildren(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "converge",
		Title: "Converge",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{
				ID:      "inner-converge",
				Title:   "Inner Converge",
				Type:    "task",
				Timeout: "2m",
				Ralph: &formula.RalphSpec{
					MaxAttempts: 3,
					Check: &formula.RalphCheckSpec{
						Mode:    "script",
						Path:    "/tmp/check.sh",
						Timeout: "30s",
					},
				},
			},
		},
	}

	control := beads.Bead{
		ID: "gc-1",
		Metadata: map[string]string{
			"gc.step_id":  "converge",
			"gc.step_ref": "mol-test.converge",
		},
	}

	recipe := buildAttemptRecipe(step, control, 1)

	// Find the inner-converge child.
	var innerStep *formula.RecipeStep
	for i := range recipe.Steps {
		if recipe.Steps[i].ID == "mol-test.converge.iteration.1.inner-converge" {
			innerStep = &recipe.Steps[i]
			break
		}
	}
	if innerStep == nil {
		t.Fatal("inner-converge child step not found")
	}

	if innerStep.Metadata["gc.kind"] != "ralph" {
		t.Errorf("inner gc.kind = %q, want ralph", innerStep.Metadata["gc.kind"])
	}
	if innerStep.Metadata["gc.max_attempts"] != "3" {
		t.Errorf("inner gc.max_attempts = %q, want 3", innerStep.Metadata["gc.max_attempts"])
	}
	if innerStep.Metadata["gc.check_mode"] != "script" {
		t.Errorf("inner gc.check_mode = %q, want script", innerStep.Metadata["gc.check_mode"])
	}
	if innerStep.Metadata["gc.check_path"] != "/tmp/check.sh" {
		t.Errorf("inner gc.check_path = %q, want /tmp/check.sh", innerStep.Metadata["gc.check_path"])
	}
	if innerStep.Metadata["gc.check_timeout"] != "30s" {
		t.Errorf("inner gc.check_timeout = %q, want 30s", innerStep.Metadata["gc.check_timeout"])
	}
	if innerStep.Metadata["gc.step_timeout"] != "2m" {
		t.Errorf("inner gc.step_timeout = %q, want 2m", innerStep.Metadata["gc.step_timeout"])
	}
	// Frozen step spec stored as a separate spec bead.
	var innerSpecStep *formula.RecipeStep
	for i := range recipe.Steps {
		if recipe.Steps[i].ID == "mol-test.converge.iteration.1.inner-converge.spec" {
			innerSpecStep = &recipe.Steps[i]
			break
		}
	}
	if innerSpecStep == nil {
		t.Error("inner missing spec bead for frozen step spec")
	} else if innerSpecStep.Metadata["gc.kind"] != "spec" {
		t.Errorf("inner spec gc.kind = %q, want spec", innerSpecStep.Metadata["gc.kind"])
	}
}

// TestSpawnNextAttemptPropagatesRoutingMetadata verifies that
// spawnNextAttempt stamps gc.routed_to metadata from gc.execution_routed_to.
func TestSpawnNextAttemptPropagatesRoutingMetadata(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "lint",
		Title: "Lint",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
	}
	specJSON, _ := json.Marshal(spec)

	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "lint retry",
		Metadata: map[string]string{
			"gc.kind":                "retry",
			"gc.root_bead_id":        root.ID,
			"gc.step_ref":            "mol-test.lint",
			"gc.step_id":             "lint",
			"gc.max_attempts":        "3",
			"gc.source_step_spec":    string(specJSON),
			"gc.control_epoch":       "1",
			"gc.execution_routed_to": "polecat",
		},
	})

	// Create attempt 1 (manually, simulating compiler).
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.lint.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "timeout",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	// Process — should spawn attempt 2 with routing labels.
	_, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("processRetryControl: %v", err)
	}

	// Find attempt 2 and check its labels.
	attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.lint.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 not created")
	}

	// Check routing metadata.
	if attempt2.Metadata["gc.execution_routed_to"] != "polecat" {
		t.Errorf("attempt 2 gc.execution_routed_to = %q, want polecat", attempt2.Metadata["gc.execution_routed_to"])
	}
	if attempt2.Metadata["gc.routed_to"] != "polecat" {
		t.Errorf("attempt 2 gc.routed_to = %q, want polecat", attempt2.Metadata["gc.routed_to"])
	}

	for _, l := range attempt2.Labels {
		if l == "pool:polecat" {
			t.Errorf("attempt 2 labels = %v, should not contain legacy pool label", attempt2.Labels)
		}
	}
}

// TestSpawnNextAttemptRigScopedOneShotRetryPreservesRouteAndIndependence
// reproduces the production defect where a graphv2 retry-controlled step's
// re-attempt loses its rig qualifier and stays pinned to session affinity.
//
// A nested/runtime-created retry control bead (unlike a top-level control
// decorated at compile time by graphroute) never gets gc.execution_routed_to
// stamped — only gc.execution_rig_context is backfilled onto it. When such a
// control spawns a re-attempt for a step whose gc.run_target is a bare
// (unscoped) rig-template agent name, applyAttemptStepRoute has no execution
// route to qualify against and never falls back to the rig context it does
// have, so the re-attempt's gc.routed_to is stamped unscoped — invisible to
// the rig-scoped pool. The same re-attempt also carries stale
// gc.session_affinity/gc.continuation_group from the frozen step spec, which
// pins it to a session that a one-shot runtime already exited.
func TestSpawnNextAttemptRigScopedOneShotRetryPreservesRouteAndIndependence(t *testing.T) {
	t.Parallel()

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[[rigs]]
name = "fable-nomad"
path = "/tmp/fable-nomad"

[[agent]]
name = "claude-sonnet-one-shot"
dir = "fable-nomad"
lifecycle = "one_shot"
max_active_sessions = 2

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1

[[agent]]
name = "control-dispatcher"
dir = "fable-nomad"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "run",
		Title: "Run",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
		Metadata: map[string]string{
			// A one-shot runtime does not survive between attempts, so any
			// prior session-pinning metadata baked into the frozen spec is
			// stale by the time a re-attempt is minted.
			"gc.session_affinity":   "require",
			"gc.continuation_group": "main",
			"gc.run_target":         "claude-sonnet-one-shot",
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}

	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "run retry",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "mol-test.run",
			"gc.step_id":          "run",
			"gc.max_attempts":     "3",
			"gc.source_step_spec": string(specJSON),
			"gc.control_epoch":    "1",
			// No gc.execution_routed_to: this models a nested retry control
			// minted at runtime by buildAttemptRecipe, which never stamps
			// this key (only compile-time graphroute decoration does).
			"gc.execution_rig_context": "fable-nomad",
		},
	})

	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.run.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "timeout",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	if _, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
		t.Fatalf("processRetryControl: %v", err)
	}

	attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.run.attempt.2")
	if attempt2.ID == "" {
		t.Fatal("attempt 2 not created")
	}

	if got, want := attempt2.Metadata["gc.routed_to"], "fable-nomad/claude-sonnet-one-shot"; got != want {
		t.Errorf("attempt 2 gc.routed_to = %q, want %q (rig qualifier lost)", got, want)
	}
	if got := attempt2.Metadata["gc.session_affinity"]; got != "" {
		t.Errorf("attempt 2 gc.session_affinity = %q, want unset for one_shot lifecycle target", got)
	}
	if got := attempt2.Metadata["gc.continuation_group"]; got != "" {
		t.Errorf("attempt 2 gc.continuation_group = %q, want unset for one_shot lifecycle target", got)
	}
}

// namedWorkerSessionCity writes a city that imports a pack binding "gs" whose
// "worker" target is a named session, so the session's qualified identity is
// gs.worker while a formula addresses it by its bare name. It returns the city
// path and a sessions store holding that named session's canonical bead. The
// sessions store is its own store, apart from the graph store a test
// dispatches over, so a step that routes to the bead can only have resolved
// it through ProcessOptions.Sessions.
func namedWorkerSessionCity(t *testing.T) (cityPath string, sessions *beads.MemStore, sessionID string) {
	t.Helper()
	dir := t.TempDir()
	cityPath = filepath.Join(dir, "city")
	packDir := filepath.Join(dir, "pk")
	for _, d := range []string{cityPath, packDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[imports.gs]
source = "../pk"

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(`
[pack]
name = "pk"
schema = 1

[[agent]]
name = "worker"
scope = "city"
max_active_sessions = 1

[[named_session]]
template = "worker"
mode = "on_demand"
scope = "city"
`), 0o644); err != nil {
		t.Fatalf("write pack.toml: %v", err)
	}
	cfg, err := loadAttemptRouteConfigE(cityPath)
	if err != nil {
		t.Fatalf("load city: %v", err)
	}
	spec, ok := session.FindNamedSessionSpec(cfg, cfg.EffectiveCityName(), "gs.worker")
	if !ok {
		t.Fatal("fixture: no gs.worker named session spec")
	}
	sessions = beads.NewMemStoreFrom(5000, nil, nil)
	named, err := sessions.Create(beads.Bead{
		Title:  "worker",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":              spec.SessionName,
			"template":                  spec.Agent.QualifiedName(),
			"configured_named_session":  "true",
			"configured_named_identity": spec.Identity,
			"configured_named_mode":     "on_demand",
			"state":                     "asleep",
			"continuity_eligible":       "true",
		},
	})
	if err != nil {
		t.Fatalf("create named session: %v", err)
	}
	return cityPath, sessions, named.ID
}

// TestProcessControlRetryRoutesAttemptThroughSessions pins that a retry's
// next attempt resolves a named-session target through ProcessOptions.Sessions,
// on both routing paths. A work step is assigned the canonical session bead's
// id, which only the sessions store holds. A control step (a nested retry) is
// stamped with the target as written: without the session it would resolve
// to the binding-qualified gs.worker instead (applyAttemptControlStepRoute).
func TestProcessControlRetryRoutesAttemptThroughSessions(t *testing.T) {
	t.Parallel()

	cityPath, sessions, sessionID := namedWorkerSessionCity(t)
	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "run",
		Title: "Run",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
		Children: []*formula.Step{
			{ID: "review", Title: "Review", Type: "task", Retry: &formula.RetrySpec{MaxAttempts: 2}, Metadata: map[string]string{"gc.run_target": "worker"}},
			{ID: "summarize", Title: "Summarize", Type: "task", Metadata: map[string]string{"gc.run_target": "worker"}},
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "run retry",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "mol-test.run",
			"gc.step_id":          "run",
			"gc.max_attempts":     "3",
			"gc.source_step_spec": string(specJSON),
			"gc.control_epoch":    "1",
		},
	})
	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.run.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "timeout",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	if _, err := ProcessControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{
		Work:     beadstest.Work(store),
		Sessions: beadstest.Sessions(sessions),
		CityPath: cityPath,
	}); err != nil {
		t.Fatalf("ProcessControl(retry): %v", err)
	}

	work := findAttemptByRef(t, store, root.ID, "mol-test.run.attempt.2.summarize")
	if work.ID == "" {
		t.Fatal("attempt 2 work step not created")
	}
	if work.Assignee != sessionID {
		t.Fatalf("attempt 2 work step assignee = %q, want the named session's id %q from ProcessOptions.Sessions", work.Assignee, sessionID)
	}
	if got := work.Metadata["gc.routed_to"]; got != "" {
		t.Fatalf("attempt 2 work step gc.routed_to = %q, want none for a direct session route", got)
	}
	nested := findAttemptByRef(t, store, root.ID, "mol-test.run.attempt.2.review")
	if nested.ID == "" {
		t.Fatal("attempt 2 nested retry control not created")
	}
	if got := nested.Metadata["gc.execution_routed_to"]; got != "worker" {
		t.Fatalf("attempt 2 nested retry gc.execution_routed_to = %q, want the target as written (worker) for a session resolved through ProcessOptions.Sessions", got)
	}
}

// TestProcessControlFanoutRoutesFragmentThroughSessions is the fanout half of
// TestProcessControlRetryRoutesAttemptThroughSessions: a fragment's work step
// is assigned the canonical session bead's id, and its control step is
// stamped with the target as written, both from ProcessOptions.Sessions.
func TestProcessControlFanoutRoutesFragmentThroughSessions(t *testing.T) {
	t.Parallel()

	cityPath, sessions, sessionID := namedWorkerSessionCity(t)
	expansion := `
formula = "expansion-review"
type = "expansion"
version = 2
contract = "graph.v2"

[[template]]
id = "{target}.review"
title = "Review {reviewer}"
metadata = { "gc.run_target" = "{reviewer}" }

[[template]]
id = "{target}.recheck"
title = "Recheck {reviewer}"
metadata = { "gc.run_target" = "{reviewer}" }
retry = { max_attempts = 2 }
`
	if err := os.WriteFile(filepath.Join(cityPath, "expansion-review.toml"), []byte(expansion), 0o644); err != nil {
		t.Fatalf("write expansion formula: %v", err)
	}

	store := beads.NewMemStore()
	workflow := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	source := mustCreateWorkflowBead(t, store, beads.Bead{
		Title:  "survey",
		Type:   "task",
		Status: "closed",
		Metadata: map[string]string{
			"gc.root_bead_id": workflow.ID,
			"gc.step_ref":     "demo.survey",
			"gc.outcome":      "pass",
			"gc.output_json":  `{"items":[{"name":"worker"}]}`,
		},
	})
	fanout := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Expand fanout for survey",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":                "fanout",
			"gc.root_bead_id":        workflow.ID,
			"gc.control_for":         "demo.survey",
			"gc.execution_routed_to": "worker",
			"gc.for_each":            "output.items",
			"gc.bond":                "expansion-review",
			"gc.bond_vars":           `{"reviewer":"{item.name}"}`,
			"gc.fanout_mode":         "parallel",
		},
	})
	mustDepAdd(t, store, fanout.ID, source.ID, "blocks")

	result, err := ProcessControl(beadstest.Graph(store), fanout, ProcessOptions{
		Work:               beadstest.Work(store),
		Sessions:           beadstest.Sessions(sessions),
		CityPath:           cityPath,
		FormulaSearchPaths: []string{cityPath},
	})
	if err != nil {
		t.Fatalf("ProcessControl(fanout spawn): %v", err)
	}
	if !result.Processed || result.Action != "fanout-spawn" {
		t.Fatalf("result = %+v, want processed fanout-spawn", result)
	}
	member := findAttemptByRef(t, store, workflow.ID, "expansion-review.demo.survey.item.1.review")
	if member.ID == "" {
		t.Fatal("member step not created")
	}
	if member.Assignee != sessionID {
		t.Fatalf("member assignee = %q, want the named session's id %q from ProcessOptions.Sessions", member.Assignee, sessionID)
	}
	retry := findAttemptByRef(t, store, workflow.ID, "expansion-review.demo.survey.item.1.recheck")
	if retry.ID == "" {
		t.Fatal("member retry control not created")
	}
	if got := retry.Metadata["gc.execution_routed_to"]; got != "worker" {
		t.Fatalf("member retry gc.execution_routed_to = %q, want the target as written (worker) for a session resolved through ProcessOptions.Sessions", got)
	}
}

func TestSpawnNextAttemptPreservesExplicitChildPoolRoutes(t *testing.T) {
	t.Parallel()

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "maintainer-city"
provider = "claude"

[providers.claude]
base = "builtin:claude"

[[agent]]
name = "claude"
dir = "gascity"

[agent.pool]
min = 0
max = -1

[[agent]]
name = "codex"
dir = "gascity"

[agent.pool]
min = 0
max = -1

[[agent]]
name = "control-dispatcher"
dir = "gascity"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "review-loop",
		Title: "Review / fix loop",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 3},
		Children: []*formula.Step{
			{
				ID:    "review-claude",
				Title: "Code review: Claude",
				Type:  "task",
				Metadata: map[string]string{
					"gc.run_target": "gascity/claude",
				},
				Retry: &formula.RetrySpec{MaxAttempts: 3},
			},
			{
				ID:    "review-codex",
				Title: "Code review: Codex",
				Type:  "task",
				Metadata: map[string]string{
					"gc.run_target": "gascity/codex",
				},
				Retry: &formula.RetrySpec{MaxAttempts: 3},
			},
			{
				ID:    "synthesize",
				Title: "Synthesize findings",
				Type:  "task",
				Needs: []string{"review-claude", "review-codex"},
			},
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}

	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "review-loop",
		Metadata: map[string]string{
			"gc.kind":                "ralph",
			"gc.root_bead_id":        root.ID,
			"gc.step_ref":            "mol-adopt-pr-v2.review-loop",
			"gc.step_id":             "review-loop",
			"gc.source_step_spec":    string(specJSON),
			"gc.control_epoch":       "1",
			"gc.execution_routed_to": "gascity/claude",
		},
	})

	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
		t.Fatalf("spawnNextAttempt: %v", err)
	}

	scope := findAttemptByRef(t, store, root.ID, "mol-adopt-pr-v2.review-loop.iteration.2")
	if scope.ID == "" {
		t.Fatal("ralph scope iteration not created")
	}
	if scope.Metadata["gc.routed_to"] != "gascity/claude" {
		t.Fatalf("scope gc.routed_to = %q, want gascity/claude", scope.Metadata["gc.routed_to"])
	}
	if containsString(scope.Labels, "pool:gascity/claude") {
		t.Fatalf("scope labels = %v, should not contain legacy pool label", scope.Labels)
	}

	claude := findAttemptByRef(t, store, root.ID, "mol-adopt-pr-v2.review-loop.iteration.2.review-claude")
	if claude.ID == "" {
		t.Fatal("review-claude child not created")
	}
	if got := claude.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("review-claude gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
	if claude.Metadata["gc.execution_routed_to"] != "gascity/claude" {
		t.Fatalf("review-claude gc.execution_routed_to = %q, want gascity/claude", claude.Metadata["gc.execution_routed_to"])
	}
	if containsString(claude.Labels, "pool:gascity/claude") {
		t.Fatalf("review-claude labels = %v, should not contain legacy pool label", claude.Labels)
	}
	if claude.Assignee != "" {
		t.Fatalf("review-claude assignee = %q, want empty routed control-dispatcher queue", claude.Assignee)
	}

	codex := findAttemptByRef(t, store, root.ID, "mol-adopt-pr-v2.review-loop.iteration.2.review-codex")
	if codex.ID == "" {
		t.Fatal("review-codex child not created")
	}
	if got := codex.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("review-codex gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
	if codex.Metadata["gc.execution_routed_to"] != "gascity/codex" {
		t.Fatalf("review-codex gc.execution_routed_to = %q, want gascity/codex", codex.Metadata["gc.execution_routed_to"])
	}
	if containsString(codex.Labels, "pool:gascity/codex") {
		t.Fatalf("review-codex labels = %v, should not contain legacy pool label", codex.Labels)
	}
	if containsString(codex.Labels, "pool:gascity/claude") {
		t.Fatalf("review-codex labels = %v, should not contain pool:gascity/claude", codex.Labels)
	}
	if codex.Assignee != "" {
		t.Fatalf("review-codex assignee = %q, want empty routed control-dispatcher queue", codex.Assignee)
	}

	synthesize := findAttemptByRef(t, store, root.ID, "mol-adopt-pr-v2.review-loop.iteration.2.synthesize")
	if synthesize.ID == "" {
		t.Fatal("synthesize child not created")
	}
	if synthesize.Metadata["gc.routed_to"] != "gascity/claude" {
		t.Fatalf("synthesize gc.routed_to = %q, want gascity/claude fallback", synthesize.Metadata["gc.routed_to"])
	}
	if containsString(synthesize.Labels, "pool:gascity/claude") {
		t.Fatalf("synthesize labels = %v, should not contain legacy pool label", synthesize.Labels)
	}

	assertSpawnedSpecClosedAndUnrouted(t, store, root.ID, "review-claude")
	assertSpawnedSpecClosedAndUnrouted(t, store, root.ID, "review-codex")

	claudeSpec, err := findSpecBead(beadstest.Graph(store), claude)
	if err != nil {
		t.Fatalf("findSpecBead(review-claude): %v", err)
	}
	if claudeSpec.Status != "closed" {
		t.Fatalf("review-claude spec status = %q, want closed", claudeSpec.Status)
	}

	codexSpec, err := findSpecBead(beadstest.Graph(store), codex)
	if err != nil {
		t.Fatalf("findSpecBead(review-codex): %v", err)
	}
	if codexSpec.Status != "closed" {
		t.Fatalf("review-codex spec status = %q, want closed", codexSpec.Status)
	}
}

func assertSpawnedSpecClosedAndUnrouted(t *testing.T, store beads.Store, rootID, specFor string) {
	t.Helper()
	all, err := store.List(beads.ListQuery{
		Metadata:      map[string]string{"gc.root_bead_id": rootID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		t.Fatalf("ListByMetadata(gc.root_bead_id=%q): %v", rootID, err)
	}
	for _, bead := range all {
		if bead.Metadata["gc.kind"] != "spec" || bead.Metadata["gc.spec_for"] != specFor {
			continue
		}
		if bead.Status != "closed" {
			t.Fatalf("spec %s status = %q, want closed", bead.ID, bead.Status)
		}
		if bead.Assignee != "" {
			t.Fatalf("spec %s assignee = %q, want empty", bead.ID, bead.Assignee)
		}
		for _, key := range []string{"gc.routed_to", "gc.execution_routed_to"} {
			if bead.Metadata[key] != "" {
				t.Fatalf("spec %s metadata %s = %q, want empty; full metadata: %#v", bead.ID, key, bead.Metadata[key], bead.Metadata)
			}
		}
		return
	}
	t.Fatalf("missing spec bead for %q under root %s", specFor, rootID)
}

// TestSpawnNextAttemptRouteConfigLoadFailureIsTransient is the post-merge
// remediation of PR #4175 on the attempt-spawn path: a route-config load/parse
// failure must be classified as a transient controller-boundary error (retried
// as pending by markControllerSpawnError), not a hard failure that quarantines
// the in-flight molecule. It complements the fanout-path coverage in
// attempt_control_routing_test.go.
func TestSpawnNextAttemptRouteConfigLoadFailureIsTransient(t *testing.T) {
	t.Parallel()

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("this = = not valid toml ["), 0o644); err != nil {
		t.Fatalf("write malformed city.toml: %v", err)
	}

	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "review-loop",
		Title: "Review / fix loop",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 3},
		Children: []*formula.Step{{
			ID:       "review-claude",
			Title:    "Code review: Claude",
			Type:     "task",
			Metadata: map[string]string{"gc.run_target": "gascity/claude"},
		}},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "review-loop",
		Metadata: map[string]string{
			"gc.kind":                "ralph",
			"gc.root_bead_id":        root.ID,
			"gc.step_ref":            "mol-adopt-pr-v2.review-loop",
			"gc.step_id":             "review-loop",
			"gc.source_step_spec":    string(specJSON),
			"gc.control_epoch":       "1",
			"gc.execution_routed_to": "gascity/claude",
		},
	})

	err = spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath})
	if err == nil {
		t.Fatal("spawnNextAttempt: want error on malformed route config, got nil")
	}
	if !IsTransientControllerError(err) {
		t.Fatalf("route-config load failure classified hard (%v); want transient so the molecule retries as pending", err)
	}
}

func TestSpawnNextAttemptRoutesDirectSessionRetryControlViaDispatcher(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	_ = mustCreate(t, store, beads.Bead{
		Title:  "sky",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"alias":        "sky",
			"session_name": "s-gc-sky",
		},
	})
	spec := &formula.Step{
		ID:    "review-loop",
		Title: "Review / fix loop",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 3},
		Children: []*formula.Step{{
			ID:       "review-direct",
			Title:    "Code review",
			Type:     "task",
			Assignee: "sky",
			Retry:    &formula.RetrySpec{MaxAttempts: 3},
		}},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}

	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "review-loop",
		Metadata: map[string]string{
			"gc.kind":             "ralph",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "mol-direct.review-loop",
			"gc.step_id":          "review-loop",
			"gc.source_step_spec": string(specJSON),
			"gc.control_epoch":    "1",
		},
	})

	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, testProcessOptionsWithControlDispatcher("")); err != nil {
		t.Fatalf("spawnNextAttempt: %v", err)
	}

	child := findAttemptByRef(t, store, root.ID, "mol-direct.review-loop.iteration.2.review-direct")
	if child.ID == "" {
		t.Fatal("review-direct child not created")
	}
	if got := child.Assignee; got != "" {
		t.Fatalf("review-direct assignee = %q, want empty when control-dispatcher is unresolved", got)
	}
	if got := child.Metadata["gc.routed_to"]; got != config.ControlDispatcherAgentName {
		t.Fatalf("review-direct gc.routed_to = %q, want %q", got, config.ControlDispatcherAgentName)
	}
	if got := child.Metadata["gc.execution_routed_to"]; got != "sky" {
		t.Fatalf("review-direct gc.execution_routed_to = %q, want direct session target preserved", got)
	}
}

func TestSpawnNextAttemptAttachesDrainControl(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "loop",
		Title: "Loop",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 3},
		Children: []*formula.Step{
			{
				ID:    "drain-items",
				Title: "Drain items",
				Drain: &formula.DrainSpec{Context: "separate", Formula: "item-formula"},
			},
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "loop",
		Metadata: map[string]string{
			"gc.kind":             "ralph",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "mol-int.loop",
			"gc.step_id":          "loop",
			"gc.source_step_spec": string(specJSON),
			"gc.control_epoch":    "1",
		},
	})

	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, testProcessOptionsWithControlDispatcher("")); err != nil {
		t.Fatalf("spawnNextAttempt: %v", err)
	}

	drain := findAttemptByRef(t, store, root.ID, "mol-int.loop.iteration.2.drain-items")
	if drain.ID == "" {
		t.Fatal("drain control bead not attached for iteration 2")
	}
	if got := drain.Metadata["gc.kind"]; got != "drain" {
		t.Errorf("drain gc.kind = %q, want drain", got)
	}
	if got := drain.Metadata["gc.drain_formula"]; got != "item-formula" {
		t.Errorf("drain gc.drain_formula = %q, want item-formula", got)
	}
	// Drain is a control-dispatcher kind on the compile path; attempt
	// re-spawn must route it the same way.
	if got := drain.Metadata["gc.routed_to"]; got != config.ControlDispatcherAgentName {
		t.Errorf("drain gc.routed_to = %q, want %q", got, config.ControlDispatcherAgentName)
	}
}

func TestResolveAttemptRouteBinding_ConfigTargetBeatsCollidingSessionAlias(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "colliding session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"alias":        "gascity/claude",
			"session_name": "s-gc-colliding",
		},
	}); err != nil {
		t.Fatalf("create colliding session: %v", err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name: "claude",
			Dir:  "gascity",
		}},
	}

	binding, ok := resolveAttemptRouteBinding("gascity/claude", cfg, beadstest.Sessions(store))
	if !ok {
		t.Fatal("resolveAttemptRouteBinding did not resolve config target")
	}
	if binding.directSessionID != "" {
		t.Fatalf("directSessionID = %q, want empty so config route is not hijacked by alias", binding.directSessionID)
	}
	if binding.qualifiedName != "gascity/claude" || !binding.metadataOnly {
		t.Fatalf("binding = %+v, want metadata-only gascity/claude config route", binding)
	}
}

func TestResolveAttemptRouteBinding_NamedSessionTargetUsesCanonicalBeadID(t *testing.T) {
	t.Parallel()

	store := &countingAttemptRouteStore{MemStore: beads.NewMemStore()}
	named, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":              "test-city--worker",
			"template":                  "worker",
			"configured_named_session":  "true",
			"configured_named_identity": "worker",
			"configured_named_mode":     "on_demand",
			"state":                     "asleep",
			"continuity_eligible":       "true",
		},
	})
	if err != nil {
		t.Fatalf("create named session: %v", err)
	}
	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			MaxActiveSessions: &maxActive,
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Mode:     "on_demand",
		}},
	}

	startCalls := store.calls
	binding, ok := resolveAttemptRouteBinding("worker", cfg, beadstest.Sessions(store))
	if !ok {
		t.Fatal("resolveAttemptRouteBinding did not resolve named target")
	}
	if binding.directSessionID != named.ID {
		t.Fatalf("directSessionID = %q, want canonical named bead ID %q", binding.directSessionID, named.ID)
	}
	if binding.qualifiedName != "" {
		t.Fatalf("binding = %+v, want direct named session only", binding)
	}
	// Per-resolution List calls must stay bounded so the per-attempt cost
	// does not fan out under reconciler load. The previous implementation
	// issued four sequential List calls per resolution; collapsing them
	// into one label-scoped scan was the fix for ga-pa57. Allow a small
	// margin (≤2) for unrelated lookups in the binding path while still
	// guarding against regression to the four-call shape.
	if delta := store.calls - startCalls; delta > 2 {
		t.Fatalf("resolveAttemptRouteBinding issued %d List calls, want ≤2 (regression risk for ga-pa57 contention)", delta)
	}
}

type countingAttemptRouteStore struct {
	*beads.MemStore
	calls int
}

func (s *countingAttemptRouteStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	s.calls++
	return s.MemStore.List(query)
}

func TestResolveAttemptRouteBinding_NamedSessionTargetWithoutCanonicalBeadUsesMetadataRoute(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			MaxActiveSessions: &maxActive,
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Mode:     "on_demand",
		}},
	}

	binding, ok := resolveAttemptRouteBinding("worker", cfg, beadstest.Sessions(store))
	if !ok {
		t.Fatal("resolveAttemptRouteBinding did not resolve named target")
	}
	if binding.directSessionID != "" {
		t.Fatalf("directSessionID = %q, want empty without canonical bead", binding.directSessionID)
	}
	if binding.qualifiedName != "worker" || !binding.metadataOnly {
		t.Fatalf("binding = %+v, want metadata-only worker route", binding)
	}
}

// Regression for the "munged pre-assignment" bug: a single-session config
// agent's attempt/fanout steps must be delivered by gc.routed_to (the alias)
// with an EMPTY Assignee, not pre-stamped with the munged runtime session name
// (e.g. "gascity-packs/gc.run-operator" -> "gascity-packs--gc__run-operator").
// A pre-stamped agent-shaped Assignee matched no claim/wake/reaper identity and
// hid the bead from --unassigned routed demand, leaving it unclaimable.
func TestApplyAttemptStepRoute_SingleSessionConfigAgentRoutesUnassigned(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "gascity-packs"},
		Agents: []config.Agent{{
			Name:              "gc.run-operator",
			MaxActiveSessions: &maxActive,
		}},
	}

	binding, ok := resolveAttemptRouteBinding("gc.run-operator", cfg, beadstest.Sessions(store))
	if !ok {
		t.Fatal("resolveAttemptRouteBinding did not resolve config-agent target")
	}
	if binding.directSessionID != "" || binding.qualifiedName == "" {
		t.Fatalf("binding = %+v, want a routed config-agent binding", binding)
	}

	step := &formula.RecipeStep{ID: "s1", Metadata: map[string]string{}}
	applyAttemptStepRoute(step, "gc.run-operator", cfg, beadstest.Sessions(store))
	if step.Assignee != "" {
		t.Fatalf("Assignee = %q, want empty (delivered via gc.routed_to; session binds on claim)", step.Assignee)
	}
	if step.Metadata[beadmeta.RoutedToMetadataKey] != binding.qualifiedName {
		t.Fatalf("gc.routed_to = %q, want the config alias %q", step.Metadata[beadmeta.RoutedToMetadataKey], binding.qualifiedName)
	}
}

func TestApplyAttemptControlStepRoute_ConfiguredControlDispatcherUsesMetadataRoute(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "maintainer-city"},
		Daemon:    config.DaemonConfig{FormulaV2: boolPtr(true)},
		Rigs: []config.Rig{{
			Name: "gascity",
			Path: t.TempDir(),
		}},
		Agents: []config.Agent{{
			Name: "claude",
			Dir:  "gascity",
		}, {
			Name:              config.ControlDispatcherAgentName,
			Dir:               "gascity",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames:      []string{"gc"},
			MaxActiveSessions: &maxActive,
		}},
	}

	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.routed_to": "stale-route",
		},
	}
	if err := applyAttemptControlStepRoute(step, "gascity/claude", cfg, beadstest.Sessions(beads.NewMemStore())); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
	if got := step.Metadata["gc.execution_routed_to"]; got != "gascity/claude" {
		t.Fatalf("gc.execution_routed_to = %q, want gascity/claude", got)
	}
}

func TestApplyAttemptControlStepRoute_UsesExecutionRigContextForDirectSessionTarget(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "maintainer-city"},
		Rigs: []config.Rig{{
			Name: "frontend",
			Path: t.TempDir(),
		}},
		Agents: []config.Agent{{
			Name:              config.ControlDispatcherAgentName,
			Dir:               "frontend",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames:      []string{"gc"},
			MaxActiveSessions: &maxActive,
		}},
	}
	store := beads.NewMemStore()
	sessionBead, err := store.Create(beads.Bead{
		Title:  "frontend reviewer",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name": "reviewer-1",
			"template":     "frontend/reviewer",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.execution_rig_context": "frontend",
			"gc.routed_to":             "stale-route",
		},
	}

	if err := applyAttemptControlStepRoute(step, sessionBead.ID, cfg, beadstest.Sessions(store)); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "frontend/control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want frontend/control-dispatcher", got)
	}
	if got := step.Metadata["gc.execution_routed_to"]; got != sessionBead.ID {
		t.Fatalf("gc.execution_routed_to = %q, want direct session id %q", got, sessionBead.ID)
	}
}

// TestApplyAttemptControlStepRoute_UsesRigDispatcherForRigExecution covers the
// attempt-time analog of graph.v2 decoration: with a bound city dispatcher
// (core.control-dispatcher, Dir="", max_active_sessions=1) plus a
// per-rig copy (fixture/core.control-dispatcher), an attempt-kind control bead
// whose execution target lives in the rig must keep the rig-qualified route.
func TestApplyAttemptControlStepRoute_UsesRigDispatcherForRigExecution(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "maintainer-city"},
		Daemon:    config.DaemonConfig{FormulaV2: boolPtr(true)},
		Rigs: []config.Rig{{
			Name: "fixture",
			Path: t.TempDir(),
		}},
		Agents: []config.Agent{{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames:      []string{"gc"},
			MaxActiveSessions: &maxActive,
		}, {
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames:      []string{"gc"},
			MaxActiveSessions: &maxActive,
		}, {
			Name: "superpowers.brainstorming",
			Dir:  "fixture",
		}},
	}

	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.routed_to": "stale-route",
		},
	}
	if err := applyAttemptControlStepRoute(step, "fixture/superpowers.brainstorming", cfg, beadstest.Sessions(beads.NewMemStore())); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "fixture/core.control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want fixture/core.control-dispatcher", got)
	}
	if got := step.Metadata["gc.execution_routed_to"]; got != "fixture/superpowers.brainstorming" {
		t.Fatalf("gc.execution_routed_to = %q, want fixture/superpowers.brainstorming", got)
	}
}

func TestApplyAttemptControlStepRoute_UsesOwningStoreScopeOverExecutionScope(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{
		{Name: "city-worker", Scope: "city"},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
	}}
	step := &formula.RecipeStep{Metadata: map[string]string{
		"gc.root_store_ref": "rig:fixture",
		"gc.routed_to":      "stale-route",
	}}

	if err := applyAttemptControlStepRoute(step, "city-worker", cfg, beadstest.Sessions(beads.NewMemStore())); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}
	if got := step.Metadata["gc.routed_to"]; got != "fixture/core.control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want owning-store route fixture/core.control-dispatcher", got)
	}
	if got := step.Metadata["gc.execution_routed_to"]; got != "city-worker" {
		t.Fatalf("gc.execution_routed_to = %q, want city-worker", got)
	}
}

func TestApplyAttemptControlStepRoute_UsesCityStoreScopeOverRigExecution(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{
		{Name: "worker", Dir: "fixture"},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
		{
			Name:              config.ControlDispatcherAgentName,
			BindingName:       "core",
			Dir:               "fixture",
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			MaxActiveSessions: &maxActive,
		},
	}}
	step := &formula.RecipeStep{Metadata: map[string]string{
		beadmeta.RootStoreRefMetadataKey: "city:maintainer-city",
	}}

	if err := applyAttemptControlStepRoute(step, "fixture/worker", cfg, beadstest.Sessions(beads.NewMemStore())); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}
	if got := step.Metadata[beadmeta.RoutedToMetadataKey]; got != "core.control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want owning city-store route core.control-dispatcher", got)
	}
	if got := step.Metadata[beadmeta.ExecutionRoutedToMetadataKey]; got != "fixture/worker" {
		t.Fatalf("gc.execution_routed_to = %q, want fixture/worker", got)
	}
}

func TestApplyAttemptControlStepRoute_RejectsMissingOwningStoreDispatcher(t *testing.T) {
	t.Parallel()

	maxActive := 1
	cfg := &config.City{Agents: []config.Agent{{
		Name:              config.ControlDispatcherAgentName,
		BindingName:       "core",
		StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
		MaxActiveSessions: &maxActive,
	}}}
	step := &formula.RecipeStep{Metadata: map[string]string{
		"gc.root_store_ref": "rig:fixture",
	}}

	err := applyAttemptControlStepRoute(step, "city-worker", cfg, beadstest.Sessions(beads.NewMemStore()))
	if err == nil || !strings.Contains(err.Error(), `control-dispatcher agent for rig "fixture" not found`) {
		t.Fatalf("applyAttemptControlStepRoute error = %v, want missing fixture dispatcher", err)
	}
	if got := step.Metadata["gc.routed_to"]; got != "" {
		t.Fatalf("gc.routed_to = %q, want no invented route", got)
	}
}

func TestSpawnNextAttemptUsesOwningCityStoreForRigExecution(t *testing.T) {
	t.Parallel()

	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "maintainer-city"

[daemon]
formula_v2 = true

[[rigs]]
name = "frontend"
path = "/tmp/frontend"

[[rigs]]
name = "backend"
path = "/tmp/backend"

[[agent]]
name = "reviewer"
dir = "frontend"

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1

[[agent]]
name = "control-dispatcher"
dir = "frontend"
max_active_sessions = 1

[[agent]]
name = "reviewer"
dir = "backend"

[[agent]]
name = "control-dispatcher"
dir = "backend"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}

	store := beads.NewMemStore()
	spec := &formula.Step{
		ID:    "review-loop",
		Title: "Review loop",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 3},
		Children: []*formula.Step{
			{
				ID:    "review",
				Title: "Review",
				Type:  "task",
				Metadata: map[string]string{
					"gc.run_target":     "reviewer",
					"gc.root_store_ref": "rig:frontend",
				},
				Retry: &formula.RetrySpec{MaxAttempts: 2},
			},
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}

	root := mustCreate(t, store, beads.Bead{
		Title:    "workflow",
		Metadata: map[string]string{"gc.kind": "workflow"},
	})
	control := mustCreate(t, store, beads.Bead{
		Title: "review-loop",
		Metadata: map[string]string{
			"gc.kind":                "ralph",
			"gc.root_bead_id":        root.ID,
			"gc.step_ref":            "mol-adopt-pr-v2.review-loop",
			"gc.step_id":             "review-loop",
			"gc.source_step_spec":    string(specJSON),
			"gc.control_epoch":       "1",
			"gc.execution_routed_to": "frontend/reviewer",
			"gc.root_store_ref":      "city:maintainer-city",
		},
	})

	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
		t.Fatalf("spawnNextAttempt: %v", err)
	}

	review := findAttemptByRef(t, store, root.ID, "mol-adopt-pr-v2.review-loop.iteration.2.review")
	if review.ID == "" {
		t.Fatal("review child not created")
	}
	if got := review.Metadata["gc.execution_routed_to"]; got != "frontend/reviewer" {
		t.Fatalf("review gc.execution_routed_to = %q, want frontend/reviewer", got)
	}
	if got := review.Metadata["gc.routed_to"]; got != "control-dispatcher" {
		t.Fatalf("review gc.routed_to = %q, want owning city-store route control-dispatcher", got)
	}
	if got := review.Metadata["gc.root_store_ref"]; got != "city:maintainer-city" {
		t.Fatalf("review gc.root_store_ref = %q, want authoritative parent store city:maintainer-city", got)
	}
	if review.Assignee != "" {
		t.Fatalf("review assignee = %q, want empty routed control-dispatcher queue", review.Assignee)
	}
}

func TestApplyAttemptControlStepRoute_MinimalRigScopedDispatcherUsesMetadataRoute(t *testing.T) {
	t.Parallel()

	cfg := &config.City{
		Workspace: config.Workspace{Name: "maintainer-city"},
		Agents: []config.Agent{
			{
				Name: "claude",
				Dir:  "gascity",
			},
			{
				Name: "control-dispatcher",
				Dir:  "gascity",
			},
		},
	}

	step := &formula.RecipeStep{
		Metadata: map[string]string{
			"gc.routed_to": "stale-route",
		},
	}
	if err := applyAttemptControlStepRoute(step, "gascity/claude", cfg, beadstest.Sessions(beads.NewMemStore())); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}

	if step.Assignee != "" {
		t.Fatalf("assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
	if got := step.Metadata["gc.routed_to"]; got != "gascity/control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want gascity/control-dispatcher", got)
	}
}

func TestApplyAttemptControlStepRoute_KeepsControlBeadsOnDispatcherForNamedExecutionTarget(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":              "worker",
			"template":                  "worker",
			"configured_named_session":  "true",
			"configured_named_identity": "worker",
			"configured_named_mode":     "always",
			"state":                     "active",
		},
	}); err != nil {
		t.Fatalf("create named session: %v", err)
	}
	_, err := store.Create(beads.Bead{
		Title:  "control-dispatcher",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession},
		Metadata: map[string]string{
			"session_name":              "control-dispatcher",
			"template":                  config.ControlDispatcherAgentName,
			"configured_named_session":  "true",
			"configured_named_identity": config.ControlDispatcherAgentName,
			"configured_named_mode":     "always",
			"state":                     "active",
		},
	})
	if err != nil {
		t.Fatalf("create control-dispatcher session: %v", err)
	}

	maxActive := 1
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test-city"},
		Agents: []config.Agent{{
			Name:              "worker",
			MaxActiveSessions: &maxActive,
		}, {
			Name:              config.ControlDispatcherAgentName,
			StartCommand:      config.ControlDispatcherStartCommandFor("{{.Agent}}"),
			ProcessNames:      []string{"gc"},
			MaxActiveSessions: &maxActive,
		}},
		NamedSessions: []config.NamedSession{{
			Template: "worker",
			Mode:     "always",
		}},
	}

	step := &formula.RecipeStep{
		ID:       "review-scope-check",
		Title:    "Finalize scope for review",
		Type:     "task",
		Metadata: map[string]string{"gc.kind": "scope-check"},
	}

	if err := applyAttemptControlStepRoute(step, "worker", cfg, beadstest.Sessions(store)); err != nil {
		t.Fatalf("applyAttemptControlStepRoute: %v", err)
	}

	if got := step.Metadata["gc.execution_routed_to"]; got != "worker" {
		t.Fatalf("gc.execution_routed_to = %q, want worker", got)
	}
	if got := step.Metadata["gc.routed_to"]; got != "control-dispatcher" {
		t.Fatalf("gc.routed_to = %q, want control-dispatcher", got)
	}
	if step.Assignee != "" {
		t.Fatalf("assignee = %q, want empty routed control-dispatcher queue", step.Assignee)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

// TestBuildAttemptRecipeScopeMetadataForRalph verifies that ralph iteration
// root beads get scope metadata (gc.scope_role, gc.scope_name, gc.ralph_step_id).
func TestBuildAttemptRecipeScopeMetadataForRalph(t *testing.T) {
	t.Parallel()

	step := &formula.Step{
		ID:    "self-review",
		Title: "Self Review",
		Type:  "task",
		Ralph: &formula.RalphSpec{MaxAttempts: 5},
		Children: []*formula.Step{
			{ID: "implement", Title: "Implement", Type: "task"},
			{ID: "check", Title: "Check", Type: "task", Needs: []string{"implement"}},
		},
	}

	control := beads.Bead{
		ID: "gc-1",
		Metadata: map[string]string{
			"gc.step_id":  "self-review",
			"gc.step_ref": "mol-demo.self-review",
		},
	}

	recipe := buildAttemptRecipe(step, control, 3)

	rootStep := recipe.Steps[0]
	if rootStep.Metadata["gc.kind"] != "scope" {
		t.Errorf("root gc.kind = %q, want scope", rootStep.Metadata["gc.kind"])
	}
	if rootStep.Metadata["gc.scope_role"] != "body" {
		t.Errorf("root gc.scope_role = %q, want body", rootStep.Metadata["gc.scope_role"])
	}
	if rootStep.Metadata["gc.scope_name"] != "self-review" {
		t.Errorf("root gc.scope_name = %q, want self-review", rootStep.Metadata["gc.scope_name"])
	}
	if rootStep.Metadata["gc.ralph_step_id"] != "self-review" {
		t.Errorf("root gc.ralph_step_id = %q, want self-review", rootStep.Metadata["gc.ralph_step_id"])
	}
}

// TestRetryIdempotencyKeyPreventsDoubleSpawn verifies that processing the
// same control bead twice (e.g., due to a race in the controller) does not
// create duplicate attempt sub-DAGs.
func TestRetryIdempotencyKeyPreventsDoubleSpawn(t *testing.T) {
	t.Parallel()
	store := beads.NewMemStore()

	spec := &formula.Step{
		ID:    "build",
		Title: "Build",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
	}
	root, control := makeRetryControl(t, store, "mol-test.build", spec, 3)

	attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.build.attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "flaky",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")

	// Process once — spawns attempt 2.
	_, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("first process: %v", err)
	}

	allAfterFirst, _ := store.ListOpen()
	countAfterFirst := len(allAfterFirst)

	// Process again with same state -- epoch conflict should prevent double spawn.
	// The epoch was already incremented by the first Attach, so a second
	// processRetryControl with the same attempt (attempt 1 still closed, attempt 2
	// still open) will find attempt 2 as the latest and see it's not closed.
	// This verifies the pending guard.
	_, err = processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store)})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("second process error = %v, want %v", err, ErrControlPending)
	}

	// No new beads should have been created.
	allAfterSecond, _ := store.ListOpen()
	if len(allAfterSecond) != countAfterFirst {
		t.Errorf("bead count changed: %d → %d (double spawn?)", countAfterFirst, len(allAfterSecond))
	}
}

// ---------------------------------------------------------------------------
// Test helpers
// ---------------------------------------------------------------------------

// findAttemptByRef finds a bead with a matching gc.step_ref in the workflow.
func findAttemptByRef(t *testing.T, store beads.Store, _, stepRef string) beads.Bead {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, b := range all {
		if b.Metadata["gc.step_ref"] == stepRef {
			return b
		}
	}
	return beads.Bead{}
}

// A pool-routed, session-affine attempt is pinned to the live session holding
// its workflow root, so no other pool session can take it before the lane does.
func TestSpawnNextAttemptPinsAffineAttemptToRootHolder(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		rootHolder string
		want       string
		rootStatus string // defaults to in_progress
		dropRootID bool   // blank the control's gc.root_bead_id
		lane       string // control gc.execution_routed_to
	}{
		{name: "held root", rootHolder: "gc-wisp-holder", want: "gc-wisp-holder"},
		{name: "unheld root", rootHolder: "", want: ""},
		{name: "root not in_progress", rootHolder: "gc-wisp-holder", want: "", rootStatus: "open"},
		{name: "missing root id", rootHolder: "gc-wisp-holder", want: "", dropRootID: true},
		{name: "other lane", rootHolder: "gc-wisp-holder", want: "", lane: "other-agent"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := t.TempDir()
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[[agent]]
name = "lane"
max_active_sessions = 4

[[agent]]
name = "other-agent"

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1
`), 0o644); err != nil {
				t.Fatalf("write city.toml: %v", err)
			}
			store := beads.NewMemStore()
			spec := &formula.Step{
				ID:    "review",
				Title: "Review",
				Type:  "task",
				Retry: &formula.RetrySpec{MaxAttempts: 3},
				Metadata: map[string]string{
					"gc.session_affinity":   "require",
					"gc.continuation_group": "main",
					"gc.run_target":         "lane",
				},
			}
			specJSON, err := json.Marshal(spec)
			if err != nil {
				t.Fatalf("marshal step spec: %v", err)
			}
			root := mustCreate(t, store, beads.Bead{
				Title:    "workflow",
				Metadata: map[string]string{"gc.kind": "workflow"},
			})
			status, assignee := "in_progress", tc.rootHolder
			if tc.rootStatus != "" {
				status = tc.rootStatus
			}
			if err := store.Update(root.ID, beads.UpdateOpts{Status: &status, Assignee: &assignee}); err != nil {
				t.Fatalf("hold root: %v", err)
			}
			controlMeta := map[string]string{
				"gc.kind":             "retry",
				"gc.root_bead_id":     root.ID,
				"gc.step_ref":         "mol-test.review",
				"gc.step_id":          "review",
				"gc.max_attempts":     "3",
				"gc.source_step_spec": string(specJSON),
				"gc.control_epoch":    "1",
			}
			if tc.dropRootID {
				delete(controlMeta, "gc.root_bead_id")
			}
			if tc.lane != "" {
				controlMeta["gc.execution_routed_to"] = tc.lane
			}
			control := mustCreate(t, store, beads.Bead{Title: "review retry", Metadata: controlMeta})
			attempt1 := makeAttemptBead(t, store, root.ID, "mol-test.review.attempt.1", 1, map[string]string{
				"gc.outcome":        "fail",
				"gc.failure_class":  "transient",
				"gc.failure_reason": "timeout",
			})
			mustDep(t, store, control.ID, attempt1.ID, "blocks")

			if _, err := processRetryControl(beadstest.Graph(store), mustGet(t, store, control.ID), ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
				t.Fatalf("processRetryControl: %v", err)
			}
			attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
			if attempt2.ID == "" {
				t.Fatal("attempt 2 not created")
			}
			if attempt2.Assignee != tc.want {
				t.Errorf("attempt 2 assignee = %q, want %q", attempt2.Assignee, tc.want)
			}
		})
	}
}

// writeAffineRetryCity writes a city with a normal pool lane, a second pool,
// a one-shot pool and the control dispatcher, for root-holder pin tests.
func writeAffineRetryCity(t *testing.T) string {
	t.Helper()
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[[agent]]
name = "lane"
max_active_sessions = 4

[[agent]]
name = "other-agent"
max_active_sessions = 4

[[agent]]
name = "one-shot-lane"
lifecycle = "one_shot"
max_active_sessions = 2

[[agent]]
name = "control-dispatcher"
max_active_sessions = 1
`), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	return cityPath
}

// makeHeldRoot creates a workflow root with the given status, assignee and
// extra metadata.
func makeHeldRoot(t *testing.T, store beads.Store, status, holder string, meta map[string]string) beads.Bead {
	t.Helper()
	rootMeta := map[string]string{"gc.kind": "workflow"}
	for k, v := range meta {
		rootMeta[k] = v
	}
	root := mustCreate(t, store, beads.Bead{Title: "workflow", Metadata: rootMeta})
	if err := store.Update(root.ID, beads.UpdateOpts{Status: &status, Assignee: &holder}); err != nil {
		t.Fatalf("hold root: %v", err)
	}
	return mustGet(t, store, root.ID)
}

// makeAffineRetryControl creates a retry control for spec under root with a
// transiently failed attempt 1. extra overrides the control's metadata; an
// empty value deletes the key.
func makeAffineRetryControl(t *testing.T, store beads.Store, rootID string, spec *formula.Step, extra map[string]string) beads.Bead {
	t.Helper()
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal step spec: %v", err)
	}
	meta := map[string]string{
		"gc.kind":             "retry",
		"gc.root_bead_id":     rootID,
		"gc.step_ref":         "mol-test." + spec.ID,
		"gc.step_id":          spec.ID,
		"gc.max_attempts":     "3",
		"gc.source_step_spec": string(specJSON),
		"gc.control_epoch":    "1",
	}
	for k, v := range extra {
		if v == "" {
			delete(meta, k)
			continue
		}
		meta[k] = v
	}
	control := mustCreate(t, store, beads.Bead{Title: spec.ID + " retry", Metadata: meta})
	attempt1 := makeAttemptBead(t, store, rootID, "mol-test."+spec.ID+".attempt.1", 1, map[string]string{
		"gc.outcome":        "fail",
		"gc.failure_class":  "transient",
		"gc.failure_reason": "timeout",
	})
	mustDep(t, store, control.ID, attempt1.ID, "blocks")
	return mustGet(t, store, control.ID)
}

// affineRetrySpec is a retry step routed to the "lane" pool and carrying the
// session-affinity pair.
func affineRetrySpec() *formula.Step {
	return &formula.Step{
		ID:    "review",
		Title: "Review",
		Type:  "task",
		Retry: &formula.RetrySpec{MaxAttempts: 3},
		Metadata: map[string]string{
			"gc.session_affinity":   "require",
			"gc.continuation_group": "main",
			"gc.run_target":         "lane",
		},
	}
}

// AC-1: a held root pins the eligible attempt regardless of the root's own
// recorded route, and the attempt keeps its route and affinity metadata. A
// held status is matched trimmed and case-insensitively.
func TestSpawnNextAttemptPinsAffineAttemptToRootHolderAcrossRootRoutes(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		rootStatus string
		rootMeta   map[string]string
	}{
		{name: "root without route", rootStatus: "in_progress"},
		{name: "root on same route", rootStatus: "in_progress", rootMeta: map[string]string{"gc.routed_to": "lane", "gc.execution_routed_to": "lane"}},
		{name: "root on different route", rootStatus: "in_progress", rootMeta: map[string]string{"gc.routed_to": "other-agent", "gc.execution_routed_to": "other-agent"}},
		{name: "status case and padding", rootStatus: " In_Progress "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := writeAffineRetryCity(t)
			store := beads.NewMemStore()
			root := makeHeldRoot(t, store, tc.rootStatus, "gc-wisp-holder", tc.rootMeta)
			control := makeAffineRetryControl(t, store, root.ID, affineRetrySpec(), nil)

			if _, err := processRetryControl(beadstest.Graph(store), control, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
				t.Fatalf("processRetryControl: %v", err)
			}
			attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
			if attempt2.ID == "" {
				t.Fatal("attempt 2 not created")
			}
			if attempt2.Assignee != "gc-wisp-holder" {
				t.Errorf("attempt 2 assignee = %q, want gc-wisp-holder", attempt2.Assignee)
			}
			for key, want := range map[string]string{
				"gc.routed_to":          "lane",
				"gc.session_affinity":   "require",
				"gc.continuation_group": "main",
			} {
				if got := attempt2.Metadata[key]; got != want {
					t.Errorf("attempt 2 %s = %q, want %q", key, got, want)
				}
			}
		})
	}
}

// rootGetFailStore fails every Get of failID with err.
type rootGetFailStore struct {
	beads.Store
	failID string
	err    error
}

func (s *rootGetFailStore) Get(id string) (beads.Bead, error) {
	if id == s.failID {
		return beads.Bead{}, s.err
	}
	return s.Store.Get(id)
}

// traceRecorder collects ProcessOptions.Tracef lines.
type traceRecorder struct{ lines []string }

func (r *traceRecorder) tracef(format string, args ...any) {
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func (r *traceRecorder) find(substrs ...string) string {
	for _, line := range r.lines {
		matched := true
		for _, s := range substrs {
			if !strings.Contains(line, s) {
				matched = false
				break
			}
		}
		if matched {
			return line
		}
	}
	return ""
}

// AC-2: an optional holder lookup that finds no held root, or fails, leaves
// the attempt unassigned without failing the mint; a failed lookup is traced
// with the control, the root and the error.
func TestSpawnNextAttemptRootHolderLookupFallsBack(t *testing.T) {
	t.Parallel()

	lookupErr := errors.New("store offline")
	for _, tc := range []struct {
		name        string
		rootStatus  string
		failRootGet bool
		controlMeta func(rootID string) map[string]string
		wantTrace   func(controlID, rootID string) []string
	}{
		{
			name:        "root read error",
			rootStatus:  "in_progress",
			failRootGet: true,
			wantTrace: func(controlID, rootID string) []string {
				return []string{"control=" + controlID, "root=" + rootID, lookupErr.Error()}
			},
		},
		{
			name:       "root missing",
			rootStatus: "in_progress",
			controlMeta: func(string) map[string]string {
				return map[string]string{"gc.root_bead_id": "gc-missing-root"}
			},
			wantTrace: func(controlID, _ string) []string {
				return []string{"control=" + controlID, "root=gc-missing-root", "err="}
			},
		},
		{name: "closed root", rootStatus: "closed"},
		{name: "open root", rootStatus: "open"},
		{
			name:       "self-rooted control",
			rootStatus: "in_progress",
			controlMeta: func(string) map[string]string {
				return map[string]string{"gc.root_bead_id": ""}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := writeAffineRetryCity(t)
			mem := beads.NewMemStore()
			root := makeHeldRoot(t, mem, tc.rootStatus, "gc-wisp-holder", nil)
			var extra map[string]string
			if tc.controlMeta != nil {
				extra = tc.controlMeta(root.ID)
			}
			control := makeAffineRetryControl(t, mem, root.ID, affineRetrySpec(), extra)
			var store beads.Store = mem
			if tc.failRootGet {
				store = &rootGetFailStore{Store: mem, failID: root.ID, err: lookupErr}
			}
			traces := &traceRecorder{}

			if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{
				Work:     beadstest.Work(store),
				CityPath: cityPath,
				Tracef:   traces.tracef,
			}); err != nil {
				t.Fatalf("spawnNextAttempt: %v", err)
			}
			attempt2 := findAttemptByRef(t, mem, root.ID, "mol-test.review.attempt.2")
			if attempt2.ID == "" {
				t.Fatal("attempt 2 not created")
			}
			if attempt2.Assignee != "" {
				t.Errorf("attempt 2 assignee = %q, want unassigned", attempt2.Assignee)
			}
			if tc.wantTrace == nil {
				if line := traces.find("attempt-root-holder lookup-failed"); line != "" {
					t.Errorf("unexpected lookup-failure trace %q", line)
				}
				return
			}
			want := append([]string{"attempt-root-holder lookup-failed"}, tc.wantTrace(control.ID, root.ID)...)
			if traces.find(want...) == "" {
				t.Errorf("no trace containing %q; traces:\n%s", want, strings.Join(traces.lines, "\n"))
			}
		})
	}
}

// AC-2: the holder lookup resolves the container the way attachment does
// (workflow_id before gc.root_bead_id) and takes the root from a matching
// gate-root snapshot instead of reading it again.
func TestSpawnNextAttemptRootHolderLookupResolvesContainer(t *testing.T) {
	t.Parallel()

	t.Run("workflow_id wins over gc.root_bead_id", func(t *testing.T) {
		t.Parallel()
		cityPath := writeAffineRetryCity(t)
		store := beads.NewMemStore()
		workflow := makeHeldRoot(t, store, "in_progress", "gc-workflow-holder", nil)
		outer := makeHeldRoot(t, store, "in_progress", "gc-outer-holder", nil)
		control := makeAffineRetryControl(t, store, outer.ID, affineRetrySpec(), map[string]string{"workflow_id": workflow.ID})

		if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
			t.Fatalf("spawnNextAttempt: %v", err)
		}
		attempt2 := findAttemptByRef(t, store, workflow.ID, "mol-test.review.attempt.2")
		if attempt2.Assignee != "gc-workflow-holder" {
			t.Errorf("attempt 2 assignee = %q, want the workflow_id root's holder gc-workflow-holder", attempt2.Assignee)
		}
	})

	t.Run("matching gate root snapshot is used without a read", func(t *testing.T) {
		t.Parallel()
		cityPath := writeAffineRetryCity(t)
		mem := beads.NewMemStore()
		root := makeHeldRoot(t, mem, "in_progress", "gc-wisp-holder", nil)
		control := makeAffineRetryControl(t, mem, root.ID, affineRetrySpec(), nil)
		store := &rootGetFailStore{Store: mem, failID: root.ID, err: errors.New("root read not expected")}
		traces := &traceRecorder{}

		if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{
			Work:     beadstest.Work(store),
			CityPath: cityPath,
			Tracef:   traces.tracef,
			gateRoot: &root,
		}); err != nil {
			t.Fatalf("spawnNextAttempt: %v", err)
		}
		attempt2 := findAttemptByRef(t, mem, root.ID, "mol-test.review.attempt.2")
		if attempt2.Assignee != "gc-wisp-holder" {
			t.Errorf("attempt 2 assignee = %q, want gc-wisp-holder from the gate-root snapshot", attempt2.Assignee)
		}
		if line := traces.find("attempt-root-holder lookup-failed"); line != "" {
			t.Errorf("holder lookup read the root despite a matching snapshot: %q", line)
		}
	})

	t.Run("mismatched gate root snapshot is ignored", func(t *testing.T) {
		t.Parallel()
		cityPath := writeAffineRetryCity(t)
		store := beads.NewMemStore()
		root := makeHeldRoot(t, store, "in_progress", "gc-wisp-holder", nil)
		other := beads.Bead{ID: "gc-other-root", Status: "in_progress", Assignee: "gc-stale-holder"}
		control := makeAffineRetryControl(t, store, root.ID, affineRetrySpec(), nil)

		if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), control, 2, ProcessOptions{
			Work:     beadstest.Work(store),
			CityPath: cityPath,
			gateRoot: &other,
		}); err != nil {
			t.Fatalf("spawnNextAttempt: %v", err)
		}
		attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
		if attempt2.Assignee != "gc-wisp-holder" {
			t.Errorf("attempt 2 assignee = %q, want gc-wisp-holder read from the store", attempt2.Assignee)
		}
	})
}

// AC-3: under a held root, a retry step that is not eligible keeps its routed
// assignment, and a one-shot pool keeps losing the affinity pair.
func TestSpawnNextAttemptRootHolderPinSkipsIneligibleSteps(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name         string
		mutate       func(*formula.Step)
		wantLabel    string
		wantAffinity string
	}{
		{name: "missing affinity", mutate: func(s *formula.Step) { delete(s.Metadata, "gc.session_affinity") }},
		{name: "non-require affinity", mutate: func(s *formula.Step) { s.Metadata["gc.session_affinity"] = "prefer" }, wantAffinity: "prefer"},
		{name: "blank continuation group", mutate: func(s *formula.Step) { s.Metadata["gc.continuation_group"] = "  " }, wantAffinity: "require"},
		{name: "dispatch hold", mutate: func(s *formula.Step) { s.Labels = []string{beadmeta.HoldExternalLabel} }, wantLabel: beadmeta.HoldExternalLabel, wantAffinity: "require"},
		{name: "one-shot pool", mutate: func(s *formula.Step) { s.Metadata["gc.run_target"] = "one-shot-lane" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := writeAffineRetryCity(t)
			store := beads.NewMemStore()
			root := makeHeldRoot(t, store, "in_progress", "gc-wisp-holder", nil)
			spec := affineRetrySpec()
			tc.mutate(spec)
			control := makeAffineRetryControl(t, store, root.ID, spec, nil)

			if _, err := processRetryControl(beadstest.Graph(store), control, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
				t.Fatalf("processRetryControl: %v", err)
			}
			attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
			if attempt2.ID == "" {
				t.Fatal("attempt 2 not created")
			}
			if attempt2.Assignee != "" {
				t.Errorf("attempt 2 assignee = %q, want unassigned", attempt2.Assignee)
			}
			if got := attempt2.Metadata["gc.session_affinity"]; got != tc.wantAffinity {
				t.Errorf("attempt 2 gc.session_affinity = %q, want %q", got, tc.wantAffinity)
			}
			if tc.wantLabel != "" && !slices.Contains(attempt2.Labels, tc.wantLabel) {
				t.Errorf("attempt 2 labels = %v, want %q kept", attempt2.Labels, tc.wantLabel)
			}
		})
	}

	t.Run("direct session binding", func(t *testing.T) {
		t.Parallel()
		cityPath, sessions, sessionID := namedWorkerSessionCity(t)
		store := beads.NewMemStore()
		root := makeHeldRoot(t, store, "in_progress", "gc-wisp-holder", nil)
		spec := affineRetrySpec()
		spec.Metadata["gc.run_target"] = "worker"
		control := makeAffineRetryControl(t, store, root.ID, spec, nil)

		if _, err := processRetryControl(beadstest.Graph(store), control, ProcessOptions{
			Work:     beadstest.Work(store),
			Sessions: beadstest.Sessions(sessions),
			CityPath: cityPath,
		}); err != nil {
			t.Fatalf("processRetryControl: %v", err)
		}
		attempt2 := findAttemptByRef(t, store, root.ID, "mol-test.review.attempt.2")
		if attempt2.Assignee != sessionID {
			t.Errorf("attempt 2 assignee = %q, want the direct session %q", attempt2.Assignee, sessionID)
		}
	})
}

// AC-3: the pin skips control and topology kinds, populated assignees and
// dispatch holds even when they carry the affinity pair.
func TestInheritRootHolderAssigneeSkipsIneligibleRecipeSteps(t *testing.T) {
	t.Parallel()

	affine := func(id, kind string, labels []string, assignee string) formula.RecipeStep {
		return formula.RecipeStep{
			ID:       id,
			Labels:   labels,
			Assignee: assignee,
			Metadata: map[string]string{
				"gc.kind":               kind,
				"gc.session_affinity":   "require",
				"gc.continuation_group": "main",
			},
		}
	}
	recipe := &formula.Recipe{Steps: []formula.RecipeStep{
		affine("work", beadmeta.KindTask, nil, ""),
		affine("work-padded", beadmeta.KindTask, nil, ""),
		affine("retry-control", beadmeta.KindRetry, nil, ""),
		affine("check-control", beadmeta.KindCheck, nil, ""),
		affine("workflow", beadmeta.KindWorkflow, nil, ""),
		affine("scope", beadmeta.KindScope, nil, ""),
		affine("spec", beadmeta.KindSpec, nil, ""),
		affine("held", beadmeta.KindTask, []string{beadmeta.HoldMayorLabel}, ""),
		affine("assigned", beadmeta.KindTask, nil, "gc-direct-session"),
	}}
	recipe.Steps[1].Metadata["gc.session_affinity"] = " require "
	root := beads.Bead{ID: "gc-root", Status: "in_progress", Assignee: "gc-wisp-holder"}
	control := beads.Bead{ID: "gc-control", Metadata: map[string]string{"gc.root_bead_id": root.ID}}

	inheritRootHolderAssignee(beadstest.Graph(beads.NewMemStore()), control, recipe, ProcessOptions{gateRoot: &root})

	want := map[string]string{
		"work":          "gc-wisp-holder",
		"work-padded":   "gc-wisp-holder",
		"retry-control": "",
		"check-control": "",
		"workflow":      "",
		"scope":         "",
		"spec":          "",
		"held":          "",
		"assigned":      "gc-direct-session",
	}
	for _, step := range recipe.Steps {
		if step.Assignee != want[step.ID] {
			t.Errorf("step %s assignee = %q, want %q", step.ID, step.Assignee, want[step.ID])
		}
	}
}

// AC-4: minting a ralph iteration under a held root pins only the affine
// executable child; the scope root that copies the loop's affinity pair, the
// non-affine child and any control or spec beads stay unassigned, and the
// pinned child keeps its assignment while blocked behind its sibling.
func TestSpawnNextRalphIterationPinsAffineChildrenToRootHolder(t *testing.T) {
	t.Parallel()
	cityPath := writeAffineRetryCity(t)
	store := beads.NewMemStore()
	affinity := map[string]string{
		"gc.session_affinity":   "require",
		"gc.continuation_group": "main",
	}
	spec := &formula.Step{
		ID:       "review-loop",
		Title:    "Review loop",
		Type:     "task",
		Metadata: affinity,
		Ralph:    &formula.RalphSpec{MaxAttempts: 5, Check: &formula.RalphCheckSpec{Mode: "exec", Path: "check.sh"}},
		Children: []*formula.Step{
			{ID: "summarize", Title: "Summarize", Type: "task", Metadata: map[string]string{"gc.run_target": "lane"}},
			{ID: "apply", Title: "Apply", Type: "task", Needs: []string{"summarize"}, Metadata: map[string]string{
				"gc.run_target":         "lane",
				"gc.session_affinity":   "require",
				"gc.continuation_group": "main",
			}},
		},
	}
	specJSON, err := json.Marshal(spec)
	if err != nil {
		t.Fatalf("marshal spec: %v", err)
	}
	root := makeHeldRoot(t, store, "in_progress", "gc-wisp-holder", nil)
	loop := mustCreate(t, store, beads.Bead{Title: "Review loop", Metadata: map[string]string{
		"gc.kind":             "ralph",
		"gc.root_bead_id":     root.ID,
		"gc.step_id":          "review-loop",
		"gc.step_ref":         "mol.review-loop",
		"gc.max_attempts":     "5",
		"gc.source_step_spec": string(specJSON),
		"gc.control_epoch":    "1",
	}})

	if err := spawnNextAttempt(t.Context(), beadstest.Graph(store), loop, 2, ProcessOptions{Work: beadstest.Work(store), CityPath: cityPath}); err != nil {
		t.Fatalf("spawnNextAttempt: %v", err)
	}
	scope := findAttemptByRef(t, store, root.ID, "mol.review-loop.iteration.2")
	apply := findAttemptByRef(t, store, root.ID, "mol.review-loop.iteration.2.apply")
	summarize := findAttemptByRef(t, store, root.ID, "mol.review-loop.iteration.2.summarize")
	if scope.ID == "" || apply.ID == "" || summarize.ID == "" {
		t.Fatalf("iteration 2 not attached: scope=%q apply=%q summarize=%q", scope.ID, apply.ID, summarize.ID)
	}
	if scope.Metadata["gc.kind"] != beadmeta.KindScope || scope.Metadata["gc.session_affinity"] != "require" {
		t.Fatalf("premise: iteration root kind=%q affinity=%q, want an affine scope", scope.Metadata["gc.kind"], scope.Metadata["gc.session_affinity"])
	}
	if apply.Assignee != "gc-wisp-holder" {
		t.Errorf("affine child assignee = %q, want gc-wisp-holder", apply.Assignee)
	}
	all, err := store.List(beads.ListQuery{AllowScan: true, TierMode: beads.TierBoth})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, b := range all {
		if b.ID == apply.ID || !strings.HasPrefix(b.Metadata["gc.step_ref"], "mol.review-loop.iteration.2") {
			continue
		}
		if b.Assignee != "" {
			t.Errorf("%s (kind=%q ref=%q) assignee = %q, want unassigned", b.ID, b.Metadata["gc.kind"], b.Metadata["gc.step_ref"], b.Assignee)
		}
	}
}
