package dispatch

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// writeOrderRecordingStore records the write operations the retry hard-fail
// skip path makes, in order, so a test can pin that the control's decision
// metadata and the downstream CloseAll both precede the control's own close
// and that the batch closes dependents before their blockers.
type writeOrderRecordingStore struct {
	beads.Store
	ops []string
}

func (s *writeOrderRecordingStore) record(op string) {
	s.ops = append(s.ops, op)
}

func (s *writeOrderRecordingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	s.record("closeall " + strings.Join(ids, ","))
	return s.Store.CloseAll(ids, metadata)
}

func (s *writeOrderRecordingStore) SetMetadataBatch(id string, kvs map[string]string) error {
	s.record("metadata-batch " + id)
	return s.Store.SetMetadataBatch(id, kvs)
}

func (s *writeOrderRecordingStore) Update(id string, opts beads.UpdateOpts) error {
	status := ""
	if opts.Status != nil {
		status = *opts.Status
	}
	s.record("update " + id + " " + status)
	return s.Store.Update(id, opts)
}

func (s *writeOrderRecordingStore) opIndex(t *testing.T, op string) int {
	t.Helper()
	for i, recorded := range s.ops {
		if recorded == op {
			return i
		}
	}
	t.Fatalf("write op %q not recorded; ops = %v", op, s.ops)
	return -1
}

// retryHardFailAttempt is one closed attempt of the draft retry step.
type retryHardFailAttempt struct {
	outcome       string
	failureClass  string
	failureReason string
}

// retryHardFailSpec describes the hand-built graph.v2 workflow the retry
// hard-fail tests share: draft (retry) -> review -> publish, finalized by
// workflow-finalize over the sink publish, with an optional independent sink
// (lint) and teardown step (cleanup) that needs review.
type retryHardFailSpec struct {
	maxAttempts   int
	onExhausted   string
	draftScopeRef string
	draftOnFail   string
	attempts      []retryHardFailAttempt
	lint          bool
	cleanup       bool
}

type retryHardFailBeads struct {
	root      beads.Bead
	draft     beads.Bead
	attempts  []beads.Bead
	review    beads.Bead
	publish   beads.Bead
	lint      beads.Bead
	cleanup   beads.Bead
	finalizer beads.Bead
}

func buildRetryHardFailWorkflow(t *testing.T, store beads.Store, spec retryHardFailSpec) retryHardFailBeads {
	t.Helper()
	if spec.maxAttempts == 0 {
		spec.maxAttempts = max(len(spec.attempts), 1)
	}
	if spec.onExhausted == "" {
		spec.onExhausted = beadmeta.DispositionHardFail
	}
	if spec.attempts == nil {
		spec.attempts = []retryHardFailAttempt{{outcome: beadmeta.OutcomeFail, failureClass: beadmeta.FailureClassTransient, failureReason: "rate_limited"}}
	}

	root := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "workflow",
			"gc.formula_contract": "graph.v2",
		},
	})
	draft := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "draft",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":             "retry",
			"gc.root_bead_id":     root.ID,
			"gc.step_ref":         "demo.draft",
			"gc.step_id":          "draft",
			"gc.max_attempts":     strconv.Itoa(spec.maxAttempts),
			"gc.on_exhausted":     spec.onExhausted,
			"gc.source_step_spec": `{"id":"draft","title":"Draft","type":"task","retry":{"max_attempts":` + strconv.Itoa(spec.maxAttempts) + `,"on_exhausted":"` + spec.onExhausted + `"}}`,
			"gc.control_epoch":    "1",
			"gc.scope_ref":        spec.draftScopeRef,
			"gc.on_fail":          spec.draftOnFail,
		},
	})
	var attempts []beads.Bead
	for i, attempt := range spec.attempts {
		number := i + 1
		metadata := map[string]string{
			"gc.root_bead_id":    root.ID,
			"gc.logical_bead_id": draft.ID,
			"gc.step_ref":        "demo.draft.attempt." + strconv.Itoa(number),
			"gc.step_id":         "draft",
			"gc.attempt":         strconv.Itoa(number),
			"gc.retry_attempt":   strconv.Itoa(number),
			"gc.outcome":         attempt.outcome,
		}
		if attempt.failureClass != "" {
			metadata["gc.failure_class"] = attempt.failureClass
		}
		if attempt.failureReason != "" {
			metadata["gc.failure_reason"] = attempt.failureReason
		}
		attempts = append(attempts, mustCreateWorkflowBead(t, store, beads.Bead{
			Title:    "draft attempt " + strconv.Itoa(number),
			Type:     "task",
			Status:   "closed",
			Metadata: metadata,
		}))
	}
	review := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "review",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.review",
			"gc.step_id":      "review",
		},
	})
	publish := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "publish",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.publish",
			"gc.step_id":      "publish",
		},
	})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "Finalize workflow",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         "workflow-finalize",
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.workflow-finalize",
		},
	})
	out := retryHardFailBeads{root: root, draft: draft, attempts: attempts, review: review, publish: publish, finalizer: finalizer}
	if spec.lint {
		out.lint = mustCreateWorkflowBead(t, store, beads.Bead{
			Title: "lint",
			Type:  "task",
			Metadata: map[string]string{
				"gc.root_bead_id": root.ID,
				"gc.step_ref":     "demo.lint",
				"gc.step_id":      "lint",
			},
		})
	}
	if spec.cleanup {
		out.cleanup = mustCreateWorkflowBead(t, store, beads.Bead{
			Title: "cleanup",
			Type:  "task",
			Metadata: map[string]string{
				"gc.root_bead_id": root.ID,
				"gc.step_ref":     "demo.cleanup",
				"gc.step_id":      "cleanup",
				"gc.kind":         "cleanup",
				"gc.scope_role":   "teardown",
			},
		})
	}

	mustDepAdd(t, store, draft.ID, attempts[len(attempts)-1].ID, "blocks")
	mustDepAdd(t, store, review.ID, draft.ID, "blocks")
	mustDepAdd(t, store, publish.ID, review.ID, "blocks")
	mustDepAdd(t, store, finalizer.ID, publish.ID, "blocks")
	if out.lint.ID != "" {
		mustDepAdd(t, store, finalizer.ID, out.lint.ID, "blocks")
	}
	mustDepAdd(t, store, root.ID, finalizer.ID, "blocks")
	if out.cleanup.ID != "" {
		mustDepAdd(t, store, out.cleanup.ID, review.ID, "blocks")
	}
	return out
}

// The worker closes every ready work bead pass and the loop's round budget
// is generous; no test so far needs either to vary.
const (
	serveWorkOutcome = beadmeta.OutcomePass
	serveMaxRounds   = 20
)

// serveRetryHardFailWorkflow drives the workflow to quiescence the way the
// control dispatcher's serve loop does: every open control whose blockers are
// all closed is handed to ProcessControl first, and only when the dispatcher
// has nothing left does the worker close every ready non-control bead pass.
// The workflow root is never worker-closed — the finalizer
// owns its settle — so kind=workflow beads are left to the controls.
func serveRetryHardFailWorkflow(t *testing.T, store beads.Store) {
	t.Helper()
	opts := ProcessOptions{Work: beadstest.Work(store)}
	for round := 0; round < serveMaxRounds; round++ {
		open, err := store.ListOpen()
		if err != nil {
			t.Fatalf("listing open beads: %v", err)
		}
		slices.SortFunc(open, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
		progressed := false
		for _, servingControls := range []bool{true, false} {
			for _, bead := range open {
				current := mustGetBead(t, store, bead.ID)
				if current.Status != "open" {
					continue
				}
				kind := current.Metadata[beadmeta.KindMetadataKey]
				if servingControls {
					if !beadmeta.IsControlKind(kind) {
						continue
					}
					if !allBlockersClosed(t, store, current.ID) {
						continue
					}
					_, err := ProcessControl(beadstest.Graph(store), current, opts)
					if err != nil && !errors.Is(err, ErrControlPending) {
						t.Fatalf("ProcessControl(%s kind=%s): %v", current.ID, kind, err)
					}
					progressed = true
					continue
				}
				if beadmeta.IsControlKind(kind) || kind == "workflow" {
					continue
				}
				if !allBlockersClosed(t, store, current.ID) {
					continue
				}
				closeAsWorkerOutcome(t, store, current, serveWorkOutcome)
				progressed = true
			}
		}
		if !progressed {
			return
		}
	}
	stuck, err := store.ListOpen()
	if err != nil {
		t.Fatalf("listing open beads: %v", err)
	}
	t.Fatalf("workflow never reached quiescence within %d rounds; still open: %+v", serveMaxRounds, stuck)
}

func closeAsWorkerOutcome(t *testing.T, store beads.Store, bead beads.Bead, outcome string) {
	t.Helper()
	metadata := map[string]string{beadmeta.OutcomeMetadataKey: outcome}
	if outcome == beadmeta.OutcomeFail {
		metadata[beadmeta.FailureClassMetadataKey] = beadmeta.FailureClassHard
		metadata[beadmeta.FailureReasonMetadataKey] = "work_failed"
	}
	if err := updateMetadataAndClose(beadstest.Graph(store), bead.ID, metadata); err != nil {
		t.Fatalf("worker close %s: %v", bead.ID, err)
	}
}

// requireClosedOutcome asserts beadID is closed with exactly the metadata
// values want names (other keys are not checked).
func requireClosedOutcome(t *testing.T, store beads.Store, beadID string, want map[string]string) {
	t.Helper()
	got := mustGetBead(t, store, beadID)
	if got.Status != "closed" {
		t.Errorf("%s status = %q, want closed", beadID, got.Status)
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if got.Metadata[key] != want[key] {
			t.Errorf("%s %s = %q, want %q", beadID, key, got.Metadata[key], want[key])
		}
	}
}

func requireOpen(t *testing.T, store beads.Store, beadID string) {
	t.Helper()
	if got := mustGetBead(t, store, beadID); got.Status != "open" {
		t.Errorf("%s status = %q, want open", beadID, got.Status)
	}
}

// skipRetryHardFailCloseOutcome is the closed metadata every downstream member
// of a terminally hard-failed retry step carries after the skip. The
// close_reason is pinned as a literal so the test also pins the wire value the
// implementation must stamp.
func skipRetryHardFailCloseOutcome() map[string]string {
	return map[string]string{
		"gc.outcome":   beadmeta.OutcomeSkipped,
		"close_reason": "skipped: an upstream retry step failed terminally (hard_fail)",
	}
}

// TestRetryHardFailSkipsDownstreamBeforeClose pins the control-time half of
// the fix (AC-1): processing a terminally hard-failed unscoped retry control
// skips the not-yet-closed downstream cone before the control's close is
// written, with the decision recorded on the still-open control first and
// the close batch ordered dependents first.
func TestRetryHardFailSkipsDownstreamBeforeClose(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name             string
		attempts         []retryHardFailAttempt
		wantAction       string
		wantFailureClass string
	}{
		{
			name:             "exhausted_transient_fail",
			attempts:         []retryHardFailAttempt{{outcome: beadmeta.OutcomeFail, failureClass: beadmeta.FailureClassTransient, failureReason: "rate_limited"}},
			wantAction:       "fail",
			wantFailureClass: beadmeta.FailureClassTransient,
		},
		{
			name:             "latest_attempt_hard_fail",
			attempts:         []retryHardFailAttempt{{outcome: beadmeta.OutcomeFail, failureClass: beadmeta.FailureClassTransient, failureReason: "flaky"}, {outcome: beadmeta.OutcomeFail, failureClass: beadmeta.FailureClassHard, failureReason: "assert_failed"}},
			wantAction:       "hard-fail",
			wantFailureClass: beadmeta.FailureClassHard,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &writeOrderRecordingStore{Store: beads.NewMemStore()}
			g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{attempts: tc.attempts})
			opts := ProcessOptions{Work: beadstest.Work(store)}

			result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, g.draft.ID), opts)
			if err != nil {
				t.Fatalf("ProcessControl(retry): %v", err)
			}
			if !result.Processed || result.Action != tc.wantAction {
				t.Fatalf("retry result = %+v, want processed action %q", result, tc.wantAction)
			}
			if result.Skipped != 2 {
				t.Fatalf("retry result.Skipped = %d, want 2 (review, publish)", result.Skipped)
			}
			requireClosedOutcome(t, store, g.draft.ID, map[string]string{
				"gc.outcome":           beadmeta.OutcomeFail,
				"gc.final_disposition": beadmeta.DispositionHardFail,
				"gc.failure_class":     tc.wantFailureClass,
			})
			requireClosedOutcome(t, store, g.review.ID, skipRetryHardFailCloseOutcome())
			requireClosedOutcome(t, store, g.publish.ID, skipRetryHardFailCloseOutcome())
			// The cone never expands through the finalizer or the root.
			requireOpen(t, store, g.finalizer.ID)
			requireOpen(t, store, g.root.ID)

			// The decision is recorded on the still-open control first, the
			// downstream batch closes dependents before their blockers, and
			// the control's own close comes last.
			decision := store.opIndex(t, "metadata-batch "+g.draft.ID)
			batch := store.opIndex(t, "closeall "+g.publish.ID+","+g.review.ID)
			closeOp := store.opIndex(t, "update "+g.draft.ID+" closed")
			if decision >= batch || batch >= closeOp {
				t.Errorf("write order: decision %d, batch %d, close %d; want decision < batch < close (ops = %v)", decision, batch, closeOp, store.ops)
			}
		})
	}
}

// TestRetrySoftFailLeavesDownstreamRunning pins that the downstream skip is
// a hard-fail-only behavior (AC-3): a retry control that exhausts with
// on_exhausted=soft_fail closes soft, its downstream cone keeps running,
// and the workflow finalizes pass. No bead carries the new skip reason.
func TestRetrySoftFailLeavesDownstreamRunning(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{onExhausted: beadmeta.DispositionSoftFail})

	serveRetryHardFailWorkflow(t, store)

	// A soft_fail close passes the workflow on: the control settles
	// gc.outcome=pass with a soft_fail disposition, not fail.
	requireClosedOutcome(t, store, g.draft.ID, map[string]string{
		"gc.outcome":           beadmeta.OutcomePass,
		"gc.final_disposition": beadmeta.DispositionSoftFail,
	})
	requireClosedOutcome(t, store, g.review.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.publish.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.root.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	// No bead anywhere in the workflow carries the hard-fail skip reason.
	skipReason := "skipped: an upstream retry step failed terminally (hard_fail)"
	for _, beadID := range []string{g.root.ID, g.draft.ID, g.review.ID, g.publish.ID, g.finalizer.ID} {
		if got := mustGetBead(t, store, beadID).Metadata["close_reason"]; got == skipReason {
			t.Errorf("%s carries the hard-fail skip reason %q, want none on a soft_fail workflow", beadID, got)
		}
	}
}

// TestRetrySupersededAttemptDoesNotFailWorkflow pins that a failed attempt
// superseded by a passing retry does not trip the hard-fail path (AC-4):
// with max_attempts=2, attempt 1 closing fail/transient and attempt 2
// closing pass, the control settles pass, the downstream cone runs, and no
// bead carries the skip reason.
func TestRetrySupersededAttemptDoesNotFailWorkflow(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{
		maxAttempts: 2,
		attempts: []retryHardFailAttempt{
			{outcome: beadmeta.OutcomeFail, failureClass: beadmeta.FailureClassTransient, failureReason: "rate_limited"},
			{outcome: beadmeta.OutcomePass},
		},
	})

	serveRetryHardFailWorkflow(t, store)

	requireClosedOutcome(t, store, g.draft.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.review.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.publish.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.root.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	skipReason := "skipped: an upstream retry step failed terminally (hard_fail)"
	for _, beadID := range []string{g.root.ID, g.draft.ID, g.review.ID, g.publish.ID, g.finalizer.ID} {
		if got := mustGetBead(t, store, beadID).Metadata["close_reason"]; got == skipReason {
			t.Errorf("%s carries the hard-fail skip reason %q, want none when a later attempt passed", beadID, got)
		}
	}
}

// TestRetryHardFailSparesIndependentSinkAndTeardown pins the shape of the
// skipped cone (AC-5): the skip takes the hard-failed control's downstream
// cone (review, publish) but spares an independent sink (lint) and the
// teardown tail (cleanup, which needs review but is excluded by its
// scope_role). Both still run to completion, and the workflow finalizes
// fail over the closed sinks.
func TestRetryHardFailSparesIndependentSinkAndTeardown(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{lint: true, cleanup: true})

	serveRetryHardFailWorkflow(t, store)

	// The downstream cone of the draft control is skipped.
	requireClosedOutcome(t, store, g.review.ID, skipRetryHardFailCloseOutcome())
	requireClosedOutcome(t, store, g.publish.ID, skipRetryHardFailCloseOutcome())
	// The independent sink and the teardown tail are spared: they ran to
	// completion and carry no skip reason.
	requireClosedOutcome(t, store, g.lint.ID, map[string]string{
		"gc.outcome":   beadmeta.OutcomePass,
		"close_reason": "",
	})
	requireClosedOutcome(t, store, g.cleanup.ID, map[string]string{
		"gc.outcome":   beadmeta.OutcomePass,
		"close_reason": "",
	})
	requireClosedOutcome(t, store, g.draft.ID, map[string]string{
		"gc.outcome":           beadmeta.OutcomeFail,
		"gc.final_disposition": beadmeta.DispositionHardFail,
	})
	requireClosedOutcome(t, store, g.finalizer.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.root.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomeFail,
	})
}

// TestScopedRetryHardFailKeepsAbortScope pins that a retry control inside a
// scope keeps today's abort_scope behavior (AC-6): the predicate stops the
// new downstream skip at the scope_ref, and the terminal close flows into
// the scope settle, which aborts the control's open scope siblings with the
// scope's own skip reason. Beads outside the scope are left untouched: the
// closed control's unscoped dependents stay open for the scope machinery's
// callers, and nothing carries the new retry hard-fail reason.
func TestScopedRetryHardFailKeepsAbortScope(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{
		draftScopeRef: "body",
		draftOnFail:   "abort_scope",
	})
	root := g.root
	// The scope body is a sink the finalizer gates on.
	body := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "body scope",
		Type:  "task",
		Metadata: map[string]string{
			"gc.kind":         beadmeta.KindScope,
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.body",
			"gc.scope_role":   beadmeta.ScopeRoleBody,
			"gc.on_fail":      "abort_scope",
		},
	})
	mustDepAdd(t, store, g.finalizer.ID, body.ID, "blocks")
	// A sibling member of the same scope the abort must skip.
	impl := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "impl",
		Type:  "task",
		Metadata: map[string]string{
			"gc.root_bead_id": root.ID,
			"gc.step_ref":     "demo.impl",
			"gc.scope_ref":    "body",
			"gc.on_fail":      "abort_scope",
		},
	})

	opts := ProcessOptions{Work: beadstest.Work(store)}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, g.draft.ID), opts)
	if err != nil {
		t.Fatalf("ProcessControl(retry): %v", err)
	}
	// The exhausted transient control settles through the "fail" action, and
	// its Skipped count is the scope abort's alone (impl) — the new retry
	// hard-fail skip contributes nothing inside a scope.
	if !result.Processed || result.Action != "fail" {
		t.Fatalf("retry result = %+v, want processed action %q", result, "fail")
	}
	if result.Skipped != 1 {
		t.Fatalf("retry result.Skipped = %d, want 1 (the scope abort skipped impl, the retry skip fired)", result.Skipped)
	}

	// The control closed terminally hard-failed, inside its scope.
	requireClosedOutcome(t, store, g.draft.ID, map[string]string{
		"gc.outcome":           beadmeta.OutcomeFail,
		"gc.final_disposition": beadmeta.DispositionHardFail,
	})
	// The scope settle asserted itself: the sibling closed skipped with the
	// scope's abort reason and the body closed fail — not the new retry
	// hard-fail reason.
	requireClosedOutcome(t, store, impl.ID, map[string]string{
		"gc.outcome":   beadmeta.OutcomeSkipped,
		"close_reason": scopeAbortSkippedCloseReason,
	})
	requireClosedOutcome(t, store, body.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomeFail,
	})
	// The unscoped dependents and the rest of the workflow are untouched by
	// the new skip path: nothing else closed and no bead carries the new
	// reason.
	for id, bead := range map[string]beads.Bead{
		"review": g.review, "publish": g.publish, "finalizer": g.finalizer, "root": root,
	} {
		requireOpen(t, store, bead.ID)
		if got := mustGetBead(t, store, bead.ID).Metadata["close_reason"]; got == retryHardFailSkippedCloseReason {
			t.Errorf("%s carries the retry hard-fail skip reason %q, want the abort_scope path untouched", id, got)
		}
	}
}

// TestWorkflowFinalizePendingWhileRetryHardFailUnclosed pins the finalize
// pending rule (AC-7): in the fault window where a retry control has written
// its terminal hard-fail decision and skipped its downstream cone but the
// control's own close has not landed (say the dispatcher crashed between the
// two), the finalizer must not settle the workflow: ProcessControl holds it
// pending and writes nothing. Once the control closes, the finalize runs and
// the root settles fail.
func TestWorkflowFinalizePendingWhileRetryHardFailUnclosed(t *testing.T) {
	t.Parallel()

	store := &writeOrderRecordingStore{Store: beads.NewMemStore()}
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{})
	opts := ProcessOptions{Work: beadstest.Work(store)}

	// The close metadata the exhausted retry path builds and the skip
	// records on the control as its decision.
	closeMetadata := map[string]string{
		beadmeta.AttemptLogMetadataKey:       "attempt=1 outcome=fail class=transient reason=rate_limited",
		beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
		beadmeta.FailedAttemptMetadataKey:    "1",
		beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey:    "rate_limited",
		beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
	}

	// Crash point: the skip ran — decision recorded on the still-open
	// control, downstream cone closed skipped — but the control's own close
	// never landed.
	if _, err := skipRetryHardFailDownstream(beadstest.Graph(store), g.draft, closeMetadata, opts); err != nil {
		t.Fatalf("skipRetryHardFailDownstream: %v", err)
	}
	requireOpen(t, store, g.draft.ID)
	requireClosedOutcome(t, store, g.review.ID, skipRetryHardFailCloseOutcome())
	requireClosedOutcome(t, store, g.publish.ID, skipRetryHardFailCloseOutcome())

	// The finalizer is fully unblocked (publish closed, no other blockers),
	// yet it must hold pending in the window and write nothing.
	opsBefore := len(store.ops)
	_, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, g.finalizer.ID), opts)
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(finalizer) in the fault window: error = %v, want ErrControlPending", err)
	}
	if len(store.ops) != opsBefore {
		t.Errorf("ProcessControl(finalizer) wrote %d ops in the fault window (ops = %v), want none", len(store.ops)-opsBefore, store.ops[opsBefore:])
	}
	requireOpen(t, store, g.finalizer.ID)
	requireOpen(t, store, g.root.ID)

	// The dispatcher restarts and the retry control's close lands. The
	// finalize now runs: the finalizer settles and the root closes fail.
	if err := updateMetadataAndClose(beadstest.Graph(store), g.draft.ID, closeMetadata); err != nil {
		t.Fatalf("closing the draft control: %v", err)
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, g.finalizer.ID), opts); err != nil {
		t.Fatalf("ProcessControl(finalizer) after the control closed: %v", err)
	}
	requireClosedOutcome(t, store, g.finalizer.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.root.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomeFail,
	})
}

// TestRetryHardFailFinalizesWorkflowFailed drives AC-1's workflow through
// serve-style cycles to quiescence (AC-2): after the draft control
// hard-failed and skipped its downstream cone, the finalizer settles, the
// root closes gc.outcome=fail, and the failure stamp names the draft control
// as gc.failure_subject with the attempt's failure_reason — not the generic
// workflow_failed.
func TestRetryHardFailFinalizesWorkflowFailed(t *testing.T) {
	t.Parallel()

	store := beads.NewMemStore()
	source := mustCreateWorkflowBead(t, store, beads.Bead{
		Title: "source request",
		Type:  "task",
	})
	g := buildRetryHardFailWorkflow(t, store, retryHardFailSpec{})
	if err := store.SetMetadata(g.root.ID, "gc.source_bead_id", source.ID); err != nil {
		t.Fatalf("linking source bead: %v", err)
	}

	serveRetryHardFailWorkflow(t, store)

	requireClosedOutcome(t, store, g.review.ID, skipRetryHardFailCloseOutcome())
	requireClosedOutcome(t, store, g.publish.ID, skipRetryHardFailCloseOutcome())
	requireClosedOutcome(t, store, g.finalizer.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomePass,
	})
	requireClosedOutcome(t, store, g.root.ID, map[string]string{
		"gc.outcome": beadmeta.OutcomeFail,
	})
	sourceAfter := mustGetBead(t, store, source.ID)
	if subject := sourceAfter.Metadata["gc.failure_subject"]; subject != g.draft.ID {
		t.Errorf("source gc.failure_subject = %q, want the draft control %s", subject, g.draft.ID)
	}
	if reason := sourceAfter.Metadata["gc.failure_reason"]; reason != "rate_limited" {
		t.Errorf("source gc.failure_reason = %q, want the attempt's rate_limited (not the generic workflow_failed)", reason)
	}
	if class := sourceAfter.Metadata["gc.failure_class"]; class != beadmeta.FailureClassTransient {
		t.Errorf("source gc.failure_class = %q, want %s", class, beadmeta.FailureClassTransient)
	}
}
