package dispatch

import (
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
