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

			closeAllAt, controlClosedAt := -1, -1
			for i, op := range rec.Ops() {
				switch {
				case op.Kind == beadstest.OpCloseAll && closeAllAt < 0:
					closeAllAt = i
				case op.ID == control.ID && (op.Kind == beadstest.OpUpdate || op.Kind == beadstest.OpClose) && controlClosedAt < 0:
					controlClosedAt = i
				}
			}
			if closeAllAt < 0 || controlClosedAt < 0 || closeAllAt > controlClosedAt {
				t.Fatalf("CloseAll at op %d, control close at op %d: the downstream skip must precede the control close", closeAllAt, controlClosedAt)
			}
		})
	}
}
