package dispatch

import (
	"context"
	"errors"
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
	"github.com/gastownhall/gascity/internal/sourceworkflow"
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
	// sourceBeadID, when set, is the root's gc.source_bead_id: the domain
	// parent a failed finalize stamps.
	sourceBeadID string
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
	var options molecule.Options
	if shape.sourceBeadID != "" {
		options.RootMetadata = map[string]string{beadmeta.SourceBeadIDMetadataKey: shape.sourceBeadID}
	}
	result, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), retryDownstreamFormulaName, []string{dir}, options)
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

// readyWorkBeads returns the open, unblocked work beads of the workflow in ID
// order: what a worker could claim now.
func readyWorkBeads(t *testing.T, store beads.Store, rootID string) []beads.Bead {
	t.Helper()
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), rootID)
	if err != nil {
		t.Fatalf("listing molecule members: %v", err)
	}
	slices.SortFunc(members, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
	var ready []beads.Bead
	for _, member := range members {
		kind := member.Metadata[beadmeta.KindMetadataKey]
		if member.Status != "open" || member.ID == rootID || kind == beadmeta.KindSpec ||
			kind == beadmeta.KindScope || beadmeta.IsControlKind(kind) {
			continue
		}
		if allBlockersClosed(t, store, member.ID) {
			ready = append(ready, member)
		}
	}
	return ready
}

// serveReadyControls serves every ready control of the workflow until none
// makes progress, as the dispatcher's serve loop does between worker turns.
func serveReadyControls(t *testing.T, store beads.Store, rootID string) {
	t.Helper()
	for round := 0; round < 60; round++ {
		members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), rootID)
		if err != nil {
			t.Fatalf("listing molecule members: %v", err)
		}
		slices.SortFunc(members, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
		progressed := false
		for _, member := range members {
			current := mustGetBead(t, store, member.ID)
			kind := current.Metadata[beadmeta.KindMetadataKey]
			if current.Status != "open" || current.ID == rootID || !beadmeta.IsControlKind(kind) {
				continue
			}
			if !allBlockersClosed(t, store, current.ID) {
				continue
			}
			_, err := ProcessControl(beadstest.Graph(store), current, ProcessOptions{Work: beadstest.Work(store)})
			if errors.Is(err, ErrControlPending) {
				continue
			}
			if err != nil {
				t.Fatalf("ProcessControl(%s kind=%s): %v", current.ID, kind, err)
			}
			progressed = true
			break
		}
		if !progressed {
			return
		}
	}
	t.Fatalf("controls of %s never settled:\n%s", rootID, memberReport(t, store, rootID))
}

// driveRetryDownstream runs serve cycles to quiescence: ready controls are
// served, then the worker closes one ready work bead with the metadata work
// returns for it.
func driveRetryDownstream(t *testing.T, store beads.Store, rootID string, work func(beads.Bead) map[string]string) {
	t.Helper()
	for round := 0; round < 60; round++ {
		serveReadyControls(t, store, rootID)
		ready := readyWorkBeads(t, store, rootID)
		if len(ready) == 0 {
			return
		}
		if err := updateMetadataAndClose(beadstest.Graph(store), ready[0].ID, work(ready[0])); err != nil {
			t.Fatalf("worker close %s: %v", ready[0].ID, err)
		}
	}
	t.Fatalf("workflow %s never reached quiescence:\n%s", rootID, memberReport(t, store, rootID))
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

// requireRootOutcome asserts the workflow-finalize closed and the root closed
// with want.
func requireRootOutcome(t *testing.T, store beads.Store, rootID, want string) {
	t.Helper()
	finalizer := retryDownstreamStep(t, store, rootID, "workflow-finalize")
	if got := mustGetBead(t, store, finalizer.ID); got.Status != "closed" {
		t.Fatalf("workflow-finalize %s = %q, want closed:\n%s", finalizer.ID, got.Status, memberReport(t, store, rootID))
	}
	root := mustGetBead(t, store, rootID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != want {
		t.Fatalf("root = status %q outcome %q, want closed/%s:\n%s", root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], want, memberReport(t, store, rootID))
	}
}

// TestRetryHardFailFinalizesWorkflowFailed pins the finalize-time half of
// #5869: once an unscoped retry control hard-failed and its downstream was
// skipped, the workflow-finalize fails the root and names the control, with
// its attempt's reason, as the culprit on the domain parent.
func TestRetryHardFailFinalizesWorkflowFailed(t *testing.T) {
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "task"})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{
		maxAttempts: 2, onExhausted: beadmeta.DispositionHardFail, sourceBeadID: parent.ID,
	})
	control := retryDownstreamStep(t, store, rootID, "draft")

	driveRetryDownstream(t, store, rootID, draftAttemptFails(beadmeta.FailureClassTransient))

	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "review").ID)
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "publish").ID)
	requireRootOutcome(t, store, rootID, beadmeta.OutcomeFail)
	stamped := mustGetBead(t, store, parent.ID)
	if got := stamped.Metadata[beadmeta.FailureSubjectMetadataKey]; got != control.ID {
		t.Fatalf("parent gc.failure_subject = %q, want the draft control %s", got, control.ID)
	}
	if got := stamped.Metadata[beadmeta.FailureReasonMetadataKey]; got != "draft_transient" {
		t.Fatalf("parent gc.failure_reason = %q, want the attempt's draft_transient", got)
	}
	if got := stamped.Metadata[beadmeta.FailureClassMetadataKey]; got != beadmeta.FailureClassTransient {
		t.Fatalf("parent gc.failure_class = %q, want transient", got)
	}
}

// requireNoRetryHardFailSkips asserts no workflow member carries the retry
// hard-fail skip close reason.
func requireNoRetryHardFailSkips(t *testing.T, store beads.Store, rootID string) {
	t.Helper()
	members, err := molecule.ListSubtree(beadstest.GraphMolecule(store), rootID)
	if err != nil {
		t.Fatalf("listing molecule members: %v", err)
	}
	for _, member := range members {
		if member.Metadata["close_reason"] == retryHardFailSkippedCloseReason {
			t.Fatalf("%s (%s) was skipped by a retry hard-fail:\n%s", member.ID, member.Metadata[beadmeta.StepRefMetadataKey], memberReport(t, store, rootID))
		}
	}
}

// requireClosedPass asserts the step's member closed gc.outcome=pass.
func requireClosedPass(t *testing.T, store beads.Store, rootID, step string) {
	t.Helper()
	got := mustGetBead(t, store, retryDownstreamStep(t, store, rootID, step).ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Fatalf("%s = status %q outcome %q, want closed/pass:\n%s", step, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
	}
}

// TestRetrySoftFailLeavesDownstreamRunning: an exhausted on_exhausted=soft_fail
// retry closes pass, so nothing is skipped, its dependents run, and the
// workflow passes.
func TestRetrySoftFailLeavesDownstreamRunning(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{maxAttempts: 1, onExhausted: beadmeta.DispositionSoftFail})

	driveRetryDownstream(t, store, rootID, draftAttemptFails(beadmeta.FailureClassTransient))

	requireNoRetryHardFailSkips(t, store, rootID)
	control := mustGetBead(t, store, retryDownstreamStep(t, store, rootID, "draft").ID)
	if got := control.Metadata[beadmeta.FinalDispositionMetadataKey]; got != beadmeta.DispositionSoftFail {
		t.Fatalf("draft gc.final_disposition = %q, want soft_fail", got)
	}
	requireClosedPass(t, store, rootID, "review")
	requireClosedPass(t, store, rootID, "publish")
	requireRootOutcome(t, store, rootID, beadmeta.OutcomePass)
}

// TestRetrySupersededAttemptDoesNotFailWorkflow: a failed attempt superseded by
// a passing later attempt neither skips the downstream nor fails the workflow.
func TestRetrySupersededAttemptDoesNotFailWorkflow(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{maxAttempts: 2, onExhausted: beadmeta.DispositionHardFail})
	firstFails := draftAttemptFails(beadmeta.FailureClassTransient)

	driveRetryDownstream(t, store, rootID, func(bead beads.Bead) map[string]string {
		if isDraftAttempt(bead) && beadmeta.RetryAttemptNumber(bead.Metadata) == 1 {
			return firstFails(bead)
		}
		return map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
	})

	first := mustGetBead(t, store, retryDownstreamStep(t, store, rootID, "draft.attempt.1").ID)
	if first.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("draft attempt 1 outcome = %q, want fail:\n%s", first.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
	}
	requireClosedPass(t, store, rootID, "draft")
	requireNoRetryHardFailSkips(t, store, rootID)
	requireClosedPass(t, store, rootID, "review")
	requireClosedPass(t, store, rootID, "publish")
	requireRootOutcome(t, store, rootID, beadmeta.OutcomePass)
}

// TestRetryHardFailSparesIndependentSinkAndTeardown: the hard-fail skip stays
// inside the failed control's cone and off the teardown tail. An independent
// sink keeps the finalizer pending until it closes, a teardown step that
// needs a skipped step still runs, and the root then closes fail.
func TestRetryHardFailSparesIndependentSinkAndTeardown(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{maxAttempts: 1, onExhausted: beadmeta.DispositionHardFail, extras: true})
	attempt := retryDownstreamStep(t, store, rootID, "draft.attempt.1")
	work := draftAttemptFails(beadmeta.FailureClassTransient)
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, work(attempt)); err != nil {
		t.Fatalf("closing attempt: %v", err)
	}

	serveReadyControls(t, store, rootID)

	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "review").ID)
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "publish").ID)
	for _, step := range []string{"lint", "cleanup"} {
		if got := mustGetBead(t, store, retryDownstreamStep(t, store, rootID, step).ID); got.Status != "open" {
			t.Fatalf("%s = status %q outcome %q, want open (not skipped):\n%s", step, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
		}
	}
	finalizer := retryDownstreamStep(t, store, rootID, "workflow-finalize")
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, finalizer.ID), ProcessOptions{}); !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(workflow-finalize) with lint open = %v, want ErrControlPending", err)
	}
	if root := mustGetBead(t, store, rootID); root.Status == "closed" {
		t.Fatalf("root closed %q while lint is open", root.Metadata[beadmeta.OutcomeMetadataKey])
	}

	driveRetryDownstream(t, store, rootID, work)

	requireClosedPass(t, store, rootID, "lint")
	requireClosedPass(t, store, rootID, "cleanup")
	requireRootOutcome(t, store, rootID, beadmeta.OutcomeFail)
}

// TestScopedRetryHardFailKeepsAbortScope: a retry inside a scope
// (gc.on_fail=abort_scope) that hard-fails still fails through its scope's
// abort; the unscoped downstream skip never fires.
func TestScopedRetryHardFailKeepsAbortScope(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookTeardownMolecule(t, store)

	runMolecule(t, store, rootID, beadmeta.OutcomeFail)

	requireNoRetryHardFailSkips(t, store, rootID)
	work := mustGetBead(t, store, findWorkflowBeadByRef(t, store, rootID, "teardown-settlement.work").ID)
	if work.Status != "closed" || work.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail ||
		work.Metadata[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionHardFail {
		t.Fatalf("work control = status %q outcome %q disposition %q, want closed/fail/hard_fail",
			work.Status, work.Metadata[beadmeta.OutcomeMetadataKey], work.Metadata[beadmeta.FinalDispositionMetadataKey])
	}
	body := mustGetBead(t, store, findWorkflowBeadByRef(t, store, rootID, "teardown-settlement.body").ID)
	if body.Status != "closed" || body.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("scope body = status %q outcome %q, want closed/fail (abort_scope):\n%s",
			body.Status, body.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
	}
	root := mustGetBead(t, store, rootID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("root = status %q outcome %q, want closed/fail:\n%s", root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
	}
}

// storeWriteOps returns the recorded ops that wrote to the store.
func storeWriteOps(ops []beadstest.RecordedOp) []beadstest.RecordedOp {
	var writes []beadstest.RecordedOp
	for _, op := range ops {
		switch op.Kind {
		case beadstest.OpGet, beadstest.OpList, beadstest.OpReady, beadstest.OpDepList,
			beadstest.OpDepListBatch, beadstest.OpDepMetadata, beadstest.OpGetLocalString, beadstest.OpPing:
			continue
		}
		writes = append(writes, op)
	}
	return writes
}

// TestWorkflowFinalizePendingWhileRetryHardFailUnclosed covers the window
// between the hard-fail downstream skip and the control's own close: the
// control is still open but already carries fail/hard_fail and every finalizer
// blocker is closed. The finalize must wait without writing rather than
// close the root pass and sweep the open control skipped, and it fails the
// root once the control closes.
func TestWorkflowFinalizePendingWhileRetryHardFailUnclosed(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{maxAttempts: 1, onExhausted: beadmeta.DispositionHardFail})
	control := retryDownstreamStep(t, store, rootID, "draft")
	attempt := retryDownstreamStep(t, store, rootID, "draft.attempt.1")
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, draftAttemptFails(beadmeta.FailureClassTransient)(attempt)); err != nil {
		t.Fatalf("closing attempt: %v", err)
	}
	decided := map[string]string{
		beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
		beadmeta.FailedAttemptMetadataKey:    "1",
		beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey:    "draft_transient",
		beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
	}
	if _, err := skipRetryHardFailDownstream(beadstest.Graph(store), mustGetBead(t, store, control.ID), decided, ProcessOptions{}); err != nil {
		t.Fatalf("skipRetryHardFailDownstream: %v", err)
	}
	if got := mustGetBead(t, store, control.ID); got.Status == "closed" || !logicalRetryHardFail(got) {
		t.Fatalf("control = status %q metadata %v, want open and decided hard_fail", got.Status, got.Metadata)
	}
	finalizer := retryDownstreamStep(t, store, rootID, "workflow-finalize")
	if !allBlockersClosed(t, store, finalizer.ID) {
		t.Fatalf("finalizer blockers still open:\n%s", memberReport(t, store, rootID))
	}

	rec := beadstest.NewOpRecordingStore(store)
	_, err := ProcessControl(beadstest.Graph(rec), mustGetBead(t, store, finalizer.ID), ProcessOptions{})
	if !errors.Is(err, ErrControlPending) {
		t.Fatalf("ProcessControl(workflow-finalize) with the hard-failed control open = %v, want ErrControlPending", err)
	}
	if writes := storeWriteOps(rec.Ops()); len(writes) != 0 {
		t.Fatalf("pending finalize wrote %d ops, want none: %+v", len(writes), writes)
	}

	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, control.ID), ProcessOptions{}); err != nil {
		t.Fatalf("ProcessControl(draft): %v", err)
	}
	if _, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, finalizer.ID), ProcessOptions{}); err != nil {
		t.Fatalf("ProcessControl(workflow-finalize) after the control closed: %v", err)
	}
	requireRootOutcome(t, store, rootID, beadmeta.OutcomeFail)
	if got := mustGetBead(t, store, control.ID); got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("control outcome = %q, want fail", got.Metadata[beadmeta.OutcomeMetadataKey])
	}
}

// nestedScopeRetryFormula renders a graph.v2 formula whose unscoped retry
// "draft" feeds two scoped steps: review, in scope outer, and leaf, in scope
// inner, whose body is itself a member of outer.
func nestedScopeRetryFormula(inner string) string {
	return fmt.Sprintf(`formula = "nested"
version = 2
contract = "graph.v2"

[[steps]]
id = "draft"
title = "Draft"

[steps.retry]
max_attempts = 1

[[steps]]
id = "outer"
title = "Outer"
needs = ["review", %[1]q]
metadata = { "gc.kind" = "scope", "gc.scope_role" = "body" }

[[steps]]
id = "review"
title = "Review"
needs = ["draft"]
metadata = { "gc.scope_ref" = "outer", "gc.scope_role" = "member" }

[[steps]]
id = %[1]q
title = "Inner"
needs = ["leaf"]
metadata = { "gc.kind" = "scope", "gc.scope_role" = "member", "gc.scope_ref" = "outer" }

[[steps]]
id = "leaf"
title = "Leaf"
needs = ["draft"]
metadata = { "gc.scope_ref" = %[1]q, "gc.scope_role" = "member" }
`, inner)
}

// workflowStep returns the member cooked for formula's step, failing when
// there is none.
func workflowStep(t *testing.T, store beads.Store, rootID, formula, step string) beads.Bead {
	t.Helper()
	bead := findWorkflowBeadByRef(t, store, rootID, formula+"."+step)
	if bead.ID == "" {
		t.Fatalf("no member with step ref %s.%s:\n%s", formula, step, memberReport(t, store, rootID))
	}
	return bead
}

// TestRetryHardFailSettlesNestedDownstreamScopes: the hard-fail skip settles a
// nested downstream scope whichever way the inner scope's ref sorts against
// the outer one. With "zinner" the outer scope is reconciled first, while the
// inner body is still open; it must be reconciled again once the inner body
// closes, because the skip closed every scope-check that could re-drive it,
// or the outer body, the workflow-finalize and the root stay open forever.
func TestRetryHardFailSettlesNestedDownstreamScopes(t *testing.T) {
	for _, inner := range []string{"ainner", "zinner"} {
		t.Run(inner, func(t *testing.T) {
			store := beads.NewMemStore()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "nested.toml"), []byte(nestedScopeRetryFormula(inner)), 0o644); err != nil {
				t.Fatalf("writing formula: %v", err)
			}
			cooked, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), "nested", []string{dir}, molecule.Options{})
			if err != nil {
				t.Fatalf("Cook: %v", err)
			}
			rootID := cooked.RootID
			attempt := workflowStep(t, store, rootID, "nested", "draft.attempt.1")
			if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, map[string]string{
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey: "draft_hard",
			}); err != nil {
				t.Fatalf("closing attempt: %v", err)
			}

			serveReadyControls(t, store, rootID)

			requireRetryHardFailSkipped(t, store, workflowStep(t, store, rootID, "nested", "review").ID)
			requireRetryHardFailSkipped(t, store, workflowStep(t, store, rootID, "nested", "leaf").ID)
			for _, scope := range []string{inner, "outer"} {
				if got := mustGetBead(t, store, workflowStep(t, store, rootID, "nested", scope).ID); got.Status != "closed" {
					t.Fatalf("scope body %s = status %q, want closed:\n%s", scope, got.Status, memberReport(t, store, rootID))
				}
			}
			root := mustGetBead(t, store, rootID)
			if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
				t.Fatalf("root = status %q outcome %q, want closed/fail:\n%s",
					root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
			}
		})
	}
}

// failFirstCloseStore fails the first update that closes id and then
// delegates: a control close lost after every write before it landed.
type failFirstCloseStore struct {
	beads.Store
	id     string
	failed bool
}

func (s *failFirstCloseStore) Update(id string, opts beads.UpdateOpts) error {
	if id == s.id && !s.failed && opts.Status != nil && *opts.Status == "closed" {
		s.failed = true
		return fmt.Errorf("updating bead %q: injected lost close", id)
	}
	return s.Store.Update(id, opts)
}

// TestRetryHardFailRerunKeepsRecordedDecision: a retry control that recorded
// its hard_fail decision and skipped its downstream, then lost its own close,
// closes with that decision on the next run even though its attempt would now
// classify pass. Here the attempt closed pass before its required output
// landed (missing_required_output_json exhausts the budget) and the output
// lands between the runs; classifying it again would close the control pass
// and the workflow pass with nothing downstream run.
func TestRetryHardFailRerunKeepsRecordedDecision(t *testing.T) {
	store := beads.NewMemStore()
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{maxAttempts: 1, onExhausted: beadmeta.DispositionHardFail})
	control := retryDownstreamStep(t, store, rootID, "draft")
	attempt := retryDownstreamStep(t, store, rootID, "draft.attempt.1")
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, map[string]string{
		beadmeta.OutcomeMetadataKey:            beadmeta.OutcomePass,
		beadmeta.OutputJSONRequiredMetadataKey: "true",
	}); err != nil {
		t.Fatalf("closing attempt: %v", err)
	}

	lossy := &failFirstCloseStore{Store: store, id: control.ID}
	if _, err := ProcessControl(beadstest.Graph(lossy), mustGetBead(t, store, control.ID), ProcessOptions{}); err == nil {
		t.Fatal("ProcessControl(draft) with its close lost = nil error, want the lost close")
	}
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "review").ID)
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "publish").ID)
	if got := mustGetBead(t, store, control.ID); got.Status == "closed" || !logicalRetryHardFail(got) {
		t.Fatalf("control after the lost close = status %q metadata %v, want open with its hard_fail recorded", got.Status, got.Metadata)
	}

	if err := store.SetMetadata(attempt.ID, beadmeta.OutputJSONMetadataKey, `{"ok":true}`); err != nil {
		t.Fatalf("landing the attempt's output: %v", err)
	}
	result, err := ProcessControl(beadstest.Graph(store), mustGetBead(t, store, control.ID), ProcessOptions{})
	if err != nil {
		t.Fatalf("re-run ProcessControl(draft): %v", err)
	}
	if !result.Processed || result.Action != "fail" {
		t.Fatalf("re-run result = %+v, want a processed fail (the recorded exhaustion)", result)
	}
	got := mustGetBead(t, store, control.ID)
	if got.Status != "closed" ||
		got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail ||
		got.Metadata[beadmeta.FinalDispositionMetadataKey] != beadmeta.DispositionHardFail ||
		got.Metadata[beadmeta.FailureReasonMetadataKey] != "missing_required_output_json" {
		t.Fatalf("control = status %q outcome %q disposition %q reason %q, want closed/fail/hard_fail/missing_required_output_json",
			got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata[beadmeta.FinalDispositionMetadataKey],
			got.Metadata[beadmeta.FailureReasonMetadataKey])
	}

	serveReadyControls(t, store, rootID)
	requireRootOutcome(t, store, rootID, beadmeta.OutcomeFail)
}

// quarantineControl closes id the way the dispatcher quarantines a control it
// cannot process (cmd/gc quarantineControlFailureBead): fail/hard with
// gc.final_disposition=control_quarantine, over whatever the control recorded.
func quarantineControl(t *testing.T, store beads.Store, id string) {
	t.Helper()
	closed := "closed"
	if err := store.Update(id, beads.UpdateOpts{
		Status: &closed,
		Labels: []string{"gc:control-quarantined"},
		Metadata: map[string]string{
			beadmeta.OutcomeMetadataKey:            beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey:       beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey:      "control_dispatch_error",
			beadmeta.FinalDispositionMetadataKey:   beadmeta.DispositionControlQuarantine,
			beadmeta.ControlQuarantinedMetadataKey: "true",
		},
	}); err != nil {
		t.Fatalf("quarantining %s: %v", id, err)
	}
}

// TestRetryHardFailQuarantinedAfterSkipFailsWorkflow: a hard-failed retry
// control whose close fails with an error the dispatcher does not retry is
// quarantined after it skipped its downstream. The quarantine overwrites its
// gc.final_disposition, yet the workflow still fails, naming the control.
func TestRetryHardFailQuarantinedAfterSkipFailsWorkflow(t *testing.T) {
	store := beads.NewMemStore()
	parent, err := store.Create(beads.Bead{Title: "parent", Type: "task"})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}
	rootID := cookRetryDownstream(t, store, retryDownstreamShape{
		maxAttempts: 1, onExhausted: beadmeta.DispositionHardFail, sourceBeadID: parent.ID,
	})
	control := retryDownstreamStep(t, store, rootID, "draft")
	attempt := retryDownstreamStep(t, store, rootID, "draft.attempt.1")
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, draftAttemptFails(beadmeta.FailureClassHard)(attempt)); err != nil {
		t.Fatalf("closing attempt: %v", err)
	}

	lossy := &failFirstCloseStore{Store: store, id: control.ID}
	if _, err := ProcessControl(beadstest.Graph(lossy), mustGetBead(t, store, control.ID), ProcessOptions{}); err == nil {
		t.Fatal("ProcessControl(draft) with its close lost = nil error, want the lost close")
	}
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "review").ID)
	requireRetryHardFailSkipped(t, store, retryDownstreamStep(t, store, rootID, "publish").ID)
	quarantineControl(t, store, control.ID)

	serveReadyControls(t, store, rootID)

	requireRootOutcome(t, store, rootID, beadmeta.OutcomeFail)
	if got := mustGetBead(t, store, parent.ID).Metadata[beadmeta.FailureSubjectMetadataKey]; got != control.ID {
		t.Fatalf("parent gc.failure_subject = %q, want the quarantined draft control %s", got, control.ID)
	}
}

// TestRetryHardFailFinalizeClosesRunningIndependentStep pins the limit of
// "steps that do not depend on the retry keep running": finalize waits only
// on sink steps. lint does not depend on the retry, but its only dependent,
// publish, is skipped, so finalize is ready while lint's worker still runs it
// and closes lint skipped as it settles the workflow failed.
func TestRetryHardFailFinalizeClosesRunningIndependentStep(t *testing.T) {
	const source = `formula = "lintpub"
version = 2
contract = "graph.v2"

[[steps]]
id = "draft"
title = "Draft"

[steps.retry]
max_attempts = 1

[[steps]]
id = "lint"
title = "Lint"

[[steps]]
id = "publish"
title = "Publish"
needs = ["draft", "lint"]
`
	store := beads.NewMemStore()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lintpub.toml"), []byte(source), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}
	cooked, err := molecule.Cook(context.Background(), beadstest.GraphMolecule(store), "lintpub", []string{dir}, molecule.Options{})
	if err != nil {
		t.Fatalf("Cook: %v", err)
	}
	rootID := cooked.RootID
	lint := workflowStep(t, store, rootID, "lintpub", "lint")
	inProgress := "in_progress"
	worker := "worker-1"
	if err := store.Update(lint.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &worker}); err != nil {
		t.Fatalf("claiming lint: %v", err)
	}
	attempt := workflowStep(t, store, rootID, "lintpub", "draft.attempt.1")
	if err := updateMetadataAndClose(beadstest.Graph(store), attempt.ID, map[string]string{
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey: "draft_hard",
	}); err != nil {
		t.Fatalf("closing attempt: %v", err)
	}

	serveReadyControls(t, store, rootID)

	requireRetryHardFailSkipped(t, store, workflowStep(t, store, rootID, "lintpub", "publish").ID)
	got := mustGetBead(t, store, lint.ID)
	if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped ||
		got.Metadata["close_reason"] != sourceworkflow.WorkflowSkippedCloseReason {
		t.Fatalf("lint = status %q outcome %q close_reason %q, want closed/skipped by the finalize sweep:\n%s",
			got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata["close_reason"], memberReport(t, store, rootID))
	}
	root := mustGetBead(t, store, rootID)
	if root.Status != "closed" || root.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeFail {
		t.Fatalf("root = status %q outcome %q, want closed/fail:\n%s",
			root.Status, root.Metadata[beadmeta.OutcomeMetadataKey], memberReport(t, store, rootID))
	}
}
