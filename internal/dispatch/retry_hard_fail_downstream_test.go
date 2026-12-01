package dispatch

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/molecule"
)

// retryDownstreamFormulaName is the formula the retry-downstream tests cook.
const retryDownstreamFormulaName = "rd"

// retryDownstreamShape configures the cooked retry-downstream workflow:
// draft (retry) -> review -> publish, optionally with an independent sink and a
// teardown step that needs review.
type retryDownstreamShape struct {
	maxAttempts int
	onExhausted string
	extras      bool
}

// retryDownstreamFormula renders the graph.v2 formula for shape.
func retryDownstreamFormula(shape retryDownstreamShape) string {
	var b strings.Builder
	fmt.Fprintf(&b, "formula = %q\nversion = 2\ncontract = \"graph.v2\"\n\n", retryDownstreamFormulaName)
	fmt.Fprintf(&b, "[[steps]]\nid = \"draft\"\ntitle = \"Draft\"\n\n[steps.retry]\nmax_attempts = %d\non_exhausted = %q\n\n",
		shape.maxAttempts, shape.onExhausted)
	b.WriteString("[[steps]]\nid = \"review\"\ntitle = \"Review\"\nneeds = [\"draft\"]\n\n")
	b.WriteString("[[steps]]\nid = \"publish\"\ntitle = \"Publish\"\nneeds = [\"review\"]\n\n")
	if shape.extras {
		b.WriteString("[[steps]]\nid = \"lint\"\ntitle = \"Lint\"\n\n")
		b.WriteString("[[steps]]\nid = \"cleanup\"\ntitle = \"Cleanup\"\nneeds = [\"review\"]\nmetadata = { \"gc.scope_role\" = \"teardown\" }\n\n")
	}
	return b.String()
}

// cookRetryDownstream materializes the retry-downstream formula for shape into
// store and returns the workflow root ID.
func cookRetryDownstream(t *testing.T, store beads.Store, shape retryDownstreamShape) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, retryDownstreamFormulaName+".toml"), []byte(retryDownstreamFormula(shape)), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}
	result, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), retryDownstreamFormulaName, []string{dir}, molecule.Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	if result.RootID == "" {
		t.Fatal("Cook returned no root bead")
	}
	return result.RootID
}

// retryDownstreamStep returns the member cooked for step (e.g. "review").
func retryDownstreamStep(t *testing.T, store beads.Store, rootID, step string) beads.Bead {
	t.Helper()
	bead := findWorkflowBeadByRef(t, store, rootID, retryDownstreamFormulaName+"."+step)
	if bead.ID == "" {
		t.Fatalf("no member with step ref %s.%s:\n%s", retryDownstreamFormulaName, step, memberReport(t, store, rootID))
	}
	return bead
}

// isDraftAttempt reports whether bead is an attempt of the draft retry step.
func isDraftAttempt(bead beads.Bead) bool {
	return strings.HasPrefix(bead.Metadata[beadmeta.StepRefMetadataKey], retryDownstreamFormulaName+".draft.attempt.")
}

// draftAttemptFails is a worker that closes every draft attempt with
// failureClass and every other work bead pass.
func draftAttemptFails(failureClass string) func(beads.Bead) map[string]string {
	return func(bead beads.Bead) map[string]string {
		if isDraftAttempt(bead) {
			return map[string]string{
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:  failureClass,
				beadmeta.FailureReasonMetadataKey: "draft_" + failureClass,
			}
		}
		return map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
	}
}

// requireRetryHardFailSkipped asserts bead was closed by the retry hard-fail
// downstream skip.
func requireRetryHardFailSkipped(t *testing.T, store beads.Store, beadID string) {
	t.Helper()
	got := mustGetBead(t, store, beadID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped ||
		got.Metadata["close_reason"] != retryHardFailSkippedCloseReason {
		t.Fatalf("%s (%s) = status %q outcome %q close_reason %q, want closed/skipped/%q",
			beadID, got.Metadata[beadmeta.StepRefMetadataKey], got.Status, got.Metadata[beadmeta.OutcomeMetadataKey],
			got.Metadata["close_reason"], retryHardFailSkippedCloseReason)
	}
}

// closeAllIDRecordingStore records the ids of every CloseAll, in call order.
type closeAllIDRecordingStore struct {
	*beads.MemStore
	closeAllIDs [][]string
}

func (s *closeAllIDRecordingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	s.closeAllIDs = append(s.closeAllIDs, slices.Clone(ids))
	return s.MemStore.CloseAll(ids, metadata)
}

// TestRetryHardFailSkipsDownstreamBeforeClose pins the control-time half of
// #5869: an unscoped retry control that fails terminally skips its
// not-yet-closed dependents, dependents first, before its own close is written,
// on both the exhaustion and the hard-attempt paths.
func TestRetryHardFailSkipsDownstreamBeforeClose(t *testing.T) {
	for _, tc := range []struct {
		name         string
		attemptClass string
		wantClass    string
		wantAction   string
	}{
		{name: "exhausted", attemptClass: beadmeta.FailureClassTransient, wantClass: beadmeta.FailureClassTransient, wantAction: "fail"},
		{name: "hard attempt", attemptClass: beadmeta.FailureClassHard, wantClass: beadmeta.FailureClassHard, wantAction: "hard-fail"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mem := &closeAllIDRecordingStore{MemStore: beads.NewMemStore()}
			rootID := cookRetryDownstream(t, mem, retryDownstreamShape{maxAttempts: 1, onExhausted: beadmeta.DispositionHardFail})
			control := retryDownstreamStep(t, mem, rootID, "draft")
			review := retryDownstreamStep(t, mem, rootID, "review")
			publish := retryDownstreamStep(t, mem, rootID, "publish")
			attempt := retryDownstreamStep(t, mem, rootID, "draft.attempt.1")
			if err := updateMetadataAndClose(beadstest.Graph(mem), attempt.ID, draftAttemptFails(tc.attemptClass)(attempt)); err != nil {
				t.Fatalf("closing attempt: %v", err)
			}

			rec := beadstest.NewOpRecordingStore(mem)
			result, err := ProcessControl(beadstest.Graph(rec), mustGetBead(t, mem, control.ID), ProcessOptions{})
			if err != nil {
				t.Fatalf("ProcessControl(draft): %v", err)
			}
			if result.Action != tc.wantAction || result.Skipped != 2 {
				t.Fatalf("result = %+v, want action %q with 2 skipped", result, tc.wantAction)
			}
			requireRetryHardFailSkipped(t, mem, review.ID)
			requireRetryHardFailSkipped(t, mem, publish.ID)
			if want := [][]string{{publish.ID, review.ID}}; !slices.EqualFunc(mem.closeAllIDs, want, slices.Equal[[]string]) {
				t.Fatalf("CloseAll ids = %v, want %v (dependents first)", mem.closeAllIDs, want)
			}

			got := mustGetBead(t, mem, control.ID)
			if got.Status != "closed" ||
				got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail ||
				got.Metadata[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionHardFail ||
				got.Metadata[beadmeta.FailureClassMetadataKey] != tc.wantClass {
				t.Fatalf("control = status %q outcome %q disposition %q class %q, want closed/fail/hard_fail/%s",
					got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata[beadmeta.FinalDispositionMetadataKey],
					got.Metadata[beadmeta.FailureClassMetadataKey], tc.wantClass)
			}

			decisionAt, closeAllAt, controlClosedAt := -1, -1, -1
			for i, op := range rec.Ops() {
				switch {
				case op.ID == control.ID && op.Kind == beadstest.OpSetMetadataBatch && decisionAt < 0:
					decisionAt = i
				case op.Kind == beadstest.OpCloseAll && closeAllAt < 0:
					closeAllAt = i
				case op.ID == control.ID && (op.Kind == beadstest.OpUpdate || op.Kind == beadstest.OpClose) && controlClosedAt < 0:
					controlClosedAt = i
				}
			}
			if decisionAt < 0 || closeAllAt < 0 || controlClosedAt < 0 || decisionAt > closeAllAt || closeAllAt > controlClosedAt {
				t.Fatalf("decision at op %d, CloseAll at op %d, control close at op %d: want the decision on the still-open control, then the downstream skip, then the control close (ops = %v)",
					decisionAt, closeAllAt, controlClosedAt, rec.Ops())
			}
		})
	}
}

// TestRetryHardFailForcesScopeBodyBlockedByControl pins the scope settle under
// bd's close policy: a scope body that itself needs the hard-failed retry
// control is still blocked by that control when its only member is skipped, so
// settling it takes the forced close bd allows. The body closes pass before
// the control, so its teardown still runs, and a re-run of the control after
// its own close was lost leaves the settled body alone.
func TestRetryHardFailForcesScopeBodyBlockedByControl(t *testing.T) {
	store := newBdClosePolicyStore()
	root := mustCreateWorkflowBead(t, store, beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: "graph.v2",
	}})
	draft := mustCreateWorkflowBead(t, store, beads.Bead{Title: "draft", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindRetry,
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.StepRefMetadataKey:    "demo.draft",
		beadmeta.StepIDMetadataKey:     "draft",
		"gc.max_attempts":              "1",
		"gc.on_exhausted":              beadmeta.DispositionHardFail,
		"gc.source_step_spec":          `{"id":"draft","title":"Draft","type":"task","retry":{"max_attempts":1,"on_exhausted":"hard_fail"}}`,
		"gc.control_epoch":             "1",
	}})
	attempt := mustCreateWorkflowBead(t, store, beads.Bead{Title: "draft attempt 1", Type: "task", Status: "closed", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:    root.ID,
		beadmeta.LogicalBeadIDMetadataKey: draft.ID,
		beadmeta.StepRefMetadataKey:       "demo.draft.attempt.1",
		beadmeta.StepIDMetadataKey:        "draft",
		"gc.attempt":                      "1",
		"gc.retry_attempt":                "1",
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey: "rate_limited",
	}})
	body := mustCreateWorkflowBead(t, store, beads.Bead{Title: "body", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindScope,
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.StepRefMetadataKey:    "body",
		beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
	}})
	review := mustCreateWorkflowBead(t, store, beads.Bead{Title: "review", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.StepRefMetadataKey:    "demo.review",
		beadmeta.StepIDMetadataKey:     "review",
		beadmeta.ScopeRefMetadataKey:   "body",
		beadmeta.ScopeRoleMetadataKey:  "member",
	}})
	finalizer := mustCreateWorkflowBead(t, store, beads.Bead{Title: "Finalize workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindWorkflowFinalize,
		beadmeta.RootBeadIDMetadataKey: root.ID,
		beadmeta.StepRefMetadataKey:    "demo.workflow-finalize",
	}})
	mustDepAdd(t, store, draft.ID, attempt.ID, "blocks")
	mustDepAdd(t, store, body.ID, draft.ID, "blocks")
	mustDepAdd(t, store, review.ID, draft.ID, "blocks")
	mustDepAdd(t, store, body.ID, review.ID, "blocks")
	mustDepAdd(t, store, finalizer.ID, body.ID, "blocks")
	mustDepAdd(t, store, root.ID, finalizer.ID, "blocks")
	store.closeOrder = nil // setup closes are not under test

	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, draft.ID), ProcessOptions{Work: beadstest.Work(store)})
	if err != nil {
		t.Fatalf("ProcessControl(draft): %v", err)
	}
	if result.Action != "fail" || result.Skipped != 1 {
		t.Fatalf("result = %+v, want action fail with 1 skipped", result)
	}
	requireRetryHardFailSkipped(t, store, review.ID)
	if got, want := store.closeOrder, []string{review.ID, body.ID, draft.ID}; !slices.Equal(got, want) {
		t.Fatalf("close order = %v, want %v (skip, then the forced body close, then the control)", got, want)
	}
	gotBody := mustGetBead(t, store, body.ID)
	if gotBody.Status != "closed" || gotBody.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("body = %s/%q, want closed/pass", gotBody.Status, gotBody.Metadata[beadmeta.OutcomeMetadataKey])
	}
	gotDraft := mustGetBead(t, store, draft.ID)
	if gotDraft.Status != "closed" || gotDraft.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail ||
		gotDraft.Metadata[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionHardFail {
		t.Fatalf("draft = %s/%q/%q, want closed/fail/hard_fail", gotDraft.Status,
			gotDraft.Metadata[beadmeta.OutcomeMetadataKey], gotDraft.Metadata[beadmeta.FinalDispositionMetadataKey])
	}

	// Lose the control's close: the re-run finds the body already settled and
	// only closes the control.
	if err := store.Reopen(draft.ID); err != nil {
		t.Fatalf("reopening draft: %v", err)
	}
	store.closeOrder = nil
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, draft.ID), ProcessOptions{Work: beadstest.Work(store)}); err != nil {
		t.Fatalf("re-run ProcessControl(draft): %v", err)
	}
	if got, want := store.closeOrder, []string{draft.ID}; !slices.Equal(got, want) {
		t.Fatalf("re-run close order = %v, want %v (body left as settled)", got, want)
	}
	if got := mustGetBead(t, store, body.ID); got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("body outcome after re-run = %q, want pass", got.Metadata[beadmeta.OutcomeMetadataKey])
	}
}
