package convergence

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// --- Test helpers ---

// setupReconciler creates a Reconciler with a fresh fakeStore and fakeEmitter.
// The returned store starts empty — callers add beads as needed.
func setupReconciler(t *testing.T) (*Reconciler, *fakeStore, *fakeEmitter) {
	t.Helper()
	store := newFakeStore()
	emitter := &fakeEmitter{}
	handler := &Handler{
		Store:   store,
		Emitter: emitter,
		Clock:   time.Now,
	}
	return &Reconciler{Handler: handler}, store, emitter
}

// --- Path 3t: waiting_trigger ---

func TestReconcile_WaitingTrigger_NoAction(t *testing.T) {
	rec, store, _ := setupReconciler(t)
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:            StateWaitingTrigger,
		FieldFormula:          "test-formula",
		FieldMaxIterations:    "5",
		FieldTarget:           "test-agent",
		FieldTrigger:          TriggerEvent,
		FieldTriggerCondition: "/scripts/check",
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(report.Details) != 1 || report.Details[0].Action != ActionNoAction {
		t.Errorf("action = %+v, want no_action", report.Details)
	}
	// State must be preserved so the tick re-evaluates the trigger.
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateWaitingTrigger {
		t.Errorf("state = %q, want %q", meta[FieldState], StateWaitingTrigger)
	}
}

func TestReconcile_WaitingTrigger_CompletesInterruptedStop(t *testing.T) {
	rec, store, _ := setupReconciler(t)
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateWaitingTrigger,
		FieldFormula:        "test-formula",
		FieldMaxIterations:  "5",
		FieldTarget:         "test-agent",
		FieldTrigger:        TriggerEvent,
		FieldTerminalReason: TerminalStopped,
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(report.Details) != 1 || report.Details[0].Action != ActionCompletedTerminal {
		t.Errorf("action = %+v, want completed_terminal", report.Details)
	}
	info, _ := store.GetBead("root-1")
	if info.Status != "closed" {
		t.Errorf("status = %q, want closed", info.Status)
	}
}

// --- Path 1: Missing state ---

func TestReconcile_MissingState_NoWisps_PoursFirst(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	// Root bead with no convergence.state set.
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldFormula:       "test-formula",
		FieldMaxIterations: "5",
		FieldTarget:        "test-agent",
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report.Scanned != 1 {
		t.Errorf("Scanned = %d, want 1", report.Scanned)
	}
	if report.Recovered != 1 {
		t.Errorf("Recovered = %d, want 1", report.Recovered)
	}
	if report.Errors != 0 {
		t.Errorf("Errors = %d, want 0", report.Errors)
	}

	d := report.Details[0]
	if d.Action != ActionPouredWisp {
		t.Errorf("Action = %q, want %q", d.Action, ActionPouredWisp)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	// Verify state was set to active.
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateActive {
		t.Errorf("state = %q, want %q", meta[FieldState], StateActive)
	}
	if meta[FieldActiveWisp] == "" {
		t.Error("active_wisp should be set after pouring")
	}
}

func TestReconcile_MissingState_WispExists_Adopts(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldFormula:       "test-formula",
		FieldMaxIterations: "5",
		FieldTarget:        "test-agent",
	})

	// Pre-existing wisp for iteration 1.
	key1 := IdempotencyKey("root-1", 1)
	store.addBead("existing-wisp", "in_progress", "root-1", key1, nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionAdoptedWisp {
		t.Errorf("Action = %q, want %q", d.Action, ActionAdoptedWisp)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateActive {
		t.Errorf("state = %q, want %q", meta[FieldState], StateActive)
	}
	if meta[FieldActiveWisp] != "existing-wisp" {
		t.Errorf("active_wisp = %q, want %q", meta[FieldActiveWisp], "existing-wisp")
	}
}

// --- Path 1b: StateCreating (partial creation) ---

func TestReconcile_StateCreating_TerminatesPartialCreation(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	// Bead stuck in "creating" state — creation was interrupted.
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState: StateCreating,
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report.Recovered != 1 {
		t.Errorf("Recovered = %d, want 1", report.Recovered)
	}
	if report.Errors != 0 {
		t.Errorf("Errors = %d, want 0", report.Errors)
	}

	d := report.Details[0]
	if d.Action != ActionCompletedTerminal {
		t.Errorf("Action = %q, want %q", d.Action, ActionCompletedTerminal)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	// Verify the bead is now terminated and closed.
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateTerminated {
		t.Errorf("state = %q, want %q", meta[FieldState], StateTerminated)
	}
	if meta[FieldTerminalReason] != TerminalPartialCreation {
		t.Errorf("terminal_reason = %q, want %q", meta[FieldTerminalReason], TerminalPartialCreation)
	}
	if meta[FieldTerminalActor] != "recovery" {
		t.Errorf("terminal_actor = %q, want %q", meta[FieldTerminalActor], "recovery")
	}
	beadInfo, _ := store.GetBead("root-1")
	if beadInfo.Status != "closed" {
		t.Errorf("bead status = %q, want %q", beadInfo.Status, "closed")
	}
}

// --- Path 2: Terminated but not closed ---

func TestReconcile_TerminatedNotClosed_CompletesClosure(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalApproved,
		FieldTerminalActor:  "controller",
		FieldFormula:        "test-formula",
		FieldMaxIterations:  "5",
		FieldRig:            "prod",
	})

	// Add a closed wisp child.
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionCompletedTerminal {
		t.Errorf("Action = %q, want %q", d.Action, ActionCompletedTerminal)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	// Bead should now be closed.
	beadInfo, _ := store.GetBead("root-1")
	if beadInfo.Status != "closed" {
		t.Errorf("bead status = %q, want %q", beadInfo.Status, "closed")
	}

	// ConvergenceTerminated event should have been emitted with recovery=true.
	ev, ok := emitter.findEvent(EventTerminated)
	if !ok {
		t.Error("expected ConvergenceTerminated event")
	}
	if ev.BeadID != "root-1" {
		t.Errorf("event bead_id = %q, want %q", ev.BeadID, "root-1")
	}
	var payload TerminatedPayload
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		t.Fatalf("unmarshaling payload: %v", err)
	}
	if payload.Rig != "prod" {
		t.Errorf("payload.Rig = %q, want prod", payload.Rig)
	}
}

func TestReconcile_TerminatedNotClosed_BackfillsActor(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	// terminal_actor is missing.
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalStopped,
		FieldFormula:        "test-formula",
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionCompletedTerminal {
		t.Errorf("Action = %q, want %q", d.Action, ActionCompletedTerminal)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldTerminalActor] != "recovery" {
		t.Errorf("terminal_actor = %q, want %q", meta[FieldTerminalActor], "recovery")
	}
}

func TestReconcile_TerminatedAlreadyClosed_NoAction(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "closed", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalApproved,
		FieldTerminalActor:  "controller",
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionNoAction {
		t.Errorf("Action = %q, want %q", d.Action, ActionNoAction)
	}
}

// --- Path 3: Waiting manual ---

func TestReconcile_WaitingManual_TerminalReasonSet_CompletesTerminal(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateWaitingManual,
		FieldWaitingReason:  WaitManual,
		FieldTerminalReason: TerminalStopped,
		FieldTerminalActor:  "operator:alice",
		FieldFormula:        "test-formula",
	})

	// A child wisp for the iteration.
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionCompletedTerminal {
		t.Errorf("Action = %q, want %q", d.Action, ActionCompletedTerminal)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	beadInfo, _ := store.GetBead("root-1")
	if beadInfo.Status != "closed" {
		t.Errorf("bead status = %q, want %q", beadInfo.Status, "closed")
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateTerminated {
		t.Errorf("state = %q, want %q", meta[FieldState], StateTerminated)
	}

	_, ok := emitter.findEvent(EventTerminated)
	if !ok {
		t.Error("expected ConvergenceTerminated event")
	}
}

func TestReconcile_WaitingManual_GenuineHold_NoStateChange(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateWaitingManual,
		FieldWaitingReason:     WaitManual,
		FieldLastProcessedWisp: "wisp-1",
		FieldFormula:           "test-formula",
		FieldGateMode:          GateModeManual,
		FieldIteration:         "1",
		FieldRig:               "prod",
	})

	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionNoAction {
		t.Errorf("Action = %q, want %q", d.Action, ActionNoAction)
	}

	// State should remain waiting_manual.
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateWaitingManual {
		t.Errorf("state = %q, want %q", meta[FieldState], StateWaitingManual)
	}

	// Recovery should re-emit ConvergenceWaitingManual event.
	ev, ok := emitter.findEvent(EventWaitingManual)
	if !ok {
		t.Fatal("expected ConvergenceWaitingManual recovery event")
	}
	if !ev.Recovery {
		t.Error("expected recovery flag to be true")
	}
	var payload WaitingManualPayload
	if err := json.Unmarshal(ev.Payload, &payload); err != nil {
		t.Fatalf("unmarshaling payload: %v", err)
	}
	if payload.Rig != "prod" {
		t.Errorf("payload.Rig = %q, want prod", payload.Rig)
	}
}

func TestReconcile_WaitingManual_GenuineHold_RepairsLastProcessedWisp(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	// last_processed_wisp is stale (points to wisp-0, but wisp-1 is the
	// highest closed wisp).
	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateWaitingManual,
		FieldWaitingReason:     WaitManual,
		FieldLastProcessedWisp: "wisp-0",
		FieldFormula:           "test-formula",
	})

	store.addBead("wisp-0", "closed", "root-1", IdempotencyKey("root-1", 0), nil)
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionRepairedState {
		t.Errorf("Action = %q, want %q", d.Action, ActionRepairedState)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldLastProcessedWisp] != "wisp-1" {
		t.Errorf("last_processed_wisp = %q, want %q", meta[FieldLastProcessedWisp], "wisp-1")
	}
}

// --- Path 4: Active ---

func TestReconcile_Active_ClosedUnprocessedWisp_Replays(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateActive,
		FieldIteration:         "1",
		FieldMaxIterations:     "5",
		FieldFormula:           "test-formula",
		FieldTarget:            "test-agent",
		FieldActiveWisp:        "wisp-iter-1",
		FieldGateMode:          GateModeCondition,
		FieldGateTimeout:       "60s",
		FieldGateTimeoutAction: TimeoutActionIterate,
		// Pre-persist the gate outcome so replay skips evaluation.
		FieldGateOutcomeWisp: "wisp-iter-1",
		FieldGateOutcome:     GateFail,
	})

	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionRepairedState {
		t.Errorf("Action = %q, want %q", d.Action, ActionRepairedState)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	// After replaying wisp_closed with gate=fail and iteration < max,
	// the handler should have iterated: a new wisp should be poured
	// and active_wisp updated.
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldActiveWisp] == "" || meta[FieldActiveWisp] == "wisp-iter-1" {
		t.Errorf("active_wisp should be updated to new wisp, got %q", meta[FieldActiveWisp])
	}

	// Verify iteration event was emitted.
	if _, ok := emitter.findEvent(EventIteration); !ok {
		t.Error("expected ConvergenceIteration event from replay")
	}
}

func TestReconcile_Active_MissingActiveWisp_ReconstructsChain(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateActive,
		FieldIteration:         "1",
		FieldMaxIterations:     "5",
		FieldFormula:           "test-formula",
		FieldTarget:            "test-agent",
		FieldGateMode:          GateModeCondition,
		FieldGateTimeout:       "60s",
		FieldGateTimeoutAction: TimeoutActionIterate,
		FieldActiveWisp:        "wisp-iter-2",
		FieldLastProcessedWisp: "wisp-iter-1",
	})

	// The previous wisp exists and is closed, but the active wisp was
	// cleaned up after the crash. Startup recovery should rebuild the chain
	// from the remaining state instead of stalling on the missing bead.
	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Error != nil {
		t.Fatalf("reconcile error: %v", d.Error)
	}
	if d.Action != ActionPouredWisp && d.Action != ActionAdoptedWisp {
		t.Fatalf("Action = %q, want %q or %q", d.Action, ActionPouredWisp, ActionAdoptedWisp)
	}

	meta, _ := store.GetMetadata("root-1")
	activeWisp := meta[FieldActiveWisp]
	if activeWisp == "" {
		t.Fatal("active_wisp should be restored after recovery")
	}
	if _, err := store.GetBead(activeWisp); err != nil {
		t.Fatalf("active_wisp %q should point to an existing bead: %v", activeWisp, err)
	}
}

func TestReconcile_Active_MissingActiveWisp_ReplaysRecoveredClosedReplacement(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateActive,
		FieldIteration:         "1",
		FieldMaxIterations:     "5",
		FieldFormula:           "test-formula",
		FieldTarget:            "test-agent",
		FieldGateMode:          GateModeCondition,
		FieldGateTimeout:       "60s",
		FieldGateTimeoutAction: TimeoutActionIterate,
		FieldActiveWisp:        "wisp-iter-2",
		FieldLastProcessedWisp: "wisp-iter-1",
		FieldGateOutcomeWisp:   "wisp-replacement",
		FieldGateOutcome:       GatePass,
	})
	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)
	store.addBead("wisp-replacement", "closed", "root-1", IdempotencyKey("root-1", 2), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Error != nil {
		t.Fatalf("reconcile error: %v", d.Error)
	}
	if d.Action != ActionRepairedState {
		t.Fatalf("Action = %q, want %q", d.Action, ActionRepairedState)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateTerminated {
		t.Fatalf("state = %q, want %q", meta[FieldState], StateTerminated)
	}
	if meta[FieldLastProcessedWisp] != "wisp-replacement" {
		t.Fatalf("last_processed_wisp = %q, want %q", meta[FieldLastProcessedWisp], "wisp-replacement")
	}
}

func TestReconcile_Active_MissingActiveWisp_RepairsOpenReplacementMetadata(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateActive,
		FieldIteration:         "1",
		FieldMaxIterations:     "5",
		FieldFormula:           "test-formula",
		FieldTarget:            "test-agent",
		FieldGateMode:          GateModeCondition,
		FieldGateTimeout:       "60s",
		FieldGateTimeoutAction: TimeoutActionIterate,
		FieldActiveWisp:        "wisp-iter-2",
		FieldLastProcessedWisp: "wisp-iter-1",
	})
	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)
	store.addBead("wisp-replacement", "in_progress", "root-1", IdempotencyKey("root-1", 2), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Error != nil {
		t.Fatalf("reconcile error: %v", d.Error)
	}
	if d.Action != ActionRepairedState {
		t.Fatalf("Action = %q, want %q", d.Action, ActionRepairedState)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldActiveWisp] != "wisp-replacement" {
		t.Fatalf("active_wisp = %q, want %q", meta[FieldActiveWisp], "wisp-replacement")
	}
}

func TestReconcile_Active_StoreErrorReadingActiveWisp_ReportsError(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldFormula:    "test-formula",
		FieldActiveWisp: "wisp-iter-1",
	})
	store.GetBeadFunc = func(id string) (BeadInfo, error) {
		return BeadInfo{}, fmt.Errorf("store unavailable for %s", id)
	}

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Error == nil {
		t.Fatal("expected reconcile error")
	}
	if got := d.Error.Error(); !strings.Contains(got, "store unavailable for wisp-iter-1") {
		t.Fatalf("reconcile error = %q, want store failure", got)
	}
	if d.Action != ActionNoAction {
		t.Fatalf("Action = %q, want %q", d.Action, ActionNoAction)
	}
}

func TestReconcile_Active_OpenWisp_NoAction(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldActiveWisp: "wisp-iter-1",
		FieldFormula:    "test-formula",
	})

	// Wisp is still open (in_progress).
	store.addBead("wisp-iter-1", "in_progress", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionNoAction {
		t.Errorf("Action = %q, want %q", d.Action, ActionNoAction)
	}
}

func TestReconcile_Active_TerminalReasonSet_CompletesStop(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateActive,
		FieldTerminalReason: TerminalStopped,
		FieldTerminalActor:  "operator:bob",
		FieldFormula:        "test-formula",
	})

	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionCompletedTerminal {
		t.Errorf("Action = %q, want %q", d.Action, ActionCompletedTerminal)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	beadInfo, _ := store.GetBead("root-1")
	if beadInfo.Status != "closed" {
		t.Errorf("bead status = %q, want %q", beadInfo.Status, "closed")
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateTerminated {
		t.Errorf("state = %q, want %q", meta[FieldState], StateTerminated)
	}

	_, ok := emitter.findEvent(EventTerminated)
	if !ok {
		t.Error("expected ConvergenceTerminated event")
	}
}

func TestReconcile_Active_EmptyActiveWisp_PoursNext(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldActiveWisp: "",
		FieldFormula:    "test-formula",
	})

	// One closed wisp from iteration 1.
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionPouredWisp {
		t.Errorf("Action = %q, want %q", d.Action, ActionPouredWisp)
	}
	if d.Error != nil {
		t.Errorf("unexpected error: %v", d.Error)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldActiveWisp] == "" {
		t.Error("active_wisp should be set after pouring next wisp")
	}
}

func TestReconcile_Active_EmptyActiveWisp_AdoptsExisting(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldActiveWisp: "",
		FieldFormula:    "test-formula",
	})

	// One closed wisp from iteration 1.
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	// An existing wisp for iteration 2 (already poured before crash).
	store.addBead("wisp-2", "in_progress", "root-1", IdempotencyKey("root-1", 2), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionAdoptedWisp {
		t.Errorf("Action = %q, want %q", d.Action, ActionAdoptedWisp)
	}

	meta, _ := store.GetMetadata("root-1")
	if meta[FieldActiveWisp] != "wisp-2" {
		t.Errorf("active_wisp = %q, want %q", meta[FieldActiveWisp], "wisp-2")
	}
}

// TestReconcile_Active_MissingActiveWisp_PourFailureHoldsInWaitingManual pins
// the reconcile path's sling-failure hold. The controller tick reconciles an
// active loop whose active wisp is gone on every pass. The idempotency lookup
// never adopts a molecule_failed root, so a loop left active after a pour that
// failed partway would pour again, and leave another failed root under the
// key, on every tick. It holds in waiting_manual (sling_failure) instead and
// returns the pour's cause in a *SlingFailureError. The hold leaves the state
// the wisp-close path leaves: active_wisp cleared, iteration at the completed
// count. So the next pass re-emits the hold's waiting_manual event under the
// same ID and pours nothing.
func TestReconcile_Active_MissingActiveWisp_PourFailureHoldsInWaitingManual(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState: StateActive,
		// A trigger advance records the in-flight iteration; the hold resets
		// it to the completed count.
		FieldIteration:         "2",
		FieldMaxIterations:     "5",
		FieldFormula:           "test-formula",
		FieldTarget:            "test-agent",
		FieldGateMode:          GateModeManual,
		FieldActiveWisp:        "wisp-iter-2",
		FieldLastProcessedWisp: "wisp-iter-1",
	})
	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	pours := 0
	pourErr := errors.New(`step "work": metadata gc.routed_to contains unresolved variable(s) {{rig}}`)
	store.PourWispFunc = func(_, _, _ string, _ map[string]string, _ string) (string, error) {
		pours++
		return "", pourErr
	}

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("ReconcileBeads: %v", err)
	}
	var hold *SlingFailureError
	if d := report.Details[0]; !errors.As(d.Error, &hold) || hold.Iteration != 2 || !errors.Is(d.Error, pourErr) {
		t.Fatalf("detail = %+v, want a *SlingFailureError for iteration 2 carrying the pour's cause", d)
	}

	meta, _ := store.GetMetadata("root-1")
	for field, want := range map[string]string{
		FieldState:             StateWaitingManual,
		FieldWaitingReason:     WaitSlingFailure,
		FieldActiveWisp:        "",
		FieldIteration:         "1",
		FieldLastProcessedWisp: "wisp-iter-1",
	} {
		if meta[field] != want {
			t.Errorf("%s = %q, want %q", field, meta[field], want)
		}
	}

	if len(emitter.events) != 1 || emitter.events[0].Type != EventWaitingManual {
		t.Fatalf("events = %+v, want exactly one %s event", emitter.events, EventWaitingManual)
	}
	held := emitter.events[0]
	if want := EventIDWaitingManual("root-1", 1); held.EventID != want {
		t.Errorf("event_id = %q, want %q", held.EventID, want)
	}
	var payload WaitingManualPayload
	if err := json.Unmarshal(held.Payload, &payload); err != nil {
		t.Fatalf("unmarshal waiting_manual payload: %v", err)
	}
	if payload.Reason != WaitSlingFailure || payload.Iteration != 1 || payload.WispID != "wisp-iter-1" || payload.GateMode != GateModeManual {
		t.Errorf("payload = %+v, want reason %q, iteration 1, wisp_id wisp-iter-1, gate_mode %q", payload, WaitSlingFailure, GateModeManual)
	}

	report, err = rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil || report.Details[0].Error != nil {
		t.Fatalf("second pass: err = %v, detail = %+v", err, report.Details[0])
	}
	if len(emitter.events) != 2 || emitter.events[1].EventID != held.EventID {
		t.Errorf("events = %+v, want the second pass to re-emit %q", emitter.events, held.EventID)
	}
	if pours != 1 {
		t.Errorf("pours = %d, want 1: a held loop must not pour again until the operator retries", pours)
	}
}

// TestReconcile_Active_PourFailureHoldCommitFails reports both errors when the
// hold itself cannot be written: the loop is not held, so the error is not a
// *SlingFailureError, and no waiting_manual event announces a hold that did
// not happen.
func TestReconcile_Active_PourFailureHoldCommitFails(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldActiveWisp: "",
		FieldFormula:    "test-formula",
	})
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)
	pourErr := errors.New("compiling formula: no such formula")
	store.PourWispFunc = func(_, _, _ string, _ map[string]string, _ string) (string, error) {
		return "", pourErr
	}
	writeErr := errors.New("store unavailable")
	store.SetMetadataErrFunc = func(key string) error {
		if key == FieldState {
			return writeErr
		}
		return nil
	}

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("ReconcileBeads: %v", err)
	}
	d := report.Details[0]
	var hold *SlingFailureError
	if errors.As(d.Error, &hold) {
		t.Errorf("detail error = %v, want a plain error: the hold was not written", d.Error)
	}
	if !errors.Is(d.Error, pourErr) || !errors.Is(d.Error, writeErr) {
		t.Errorf("detail error = %v, want it to carry the pour error and the failed write", d.Error)
	}
	if len(emitter.events) != 0 {
		t.Errorf("events = %+v, want none", emitter.events)
	}
	if meta, _ := store.GetMetadata("root-1"); meta[FieldState] != StateActive {
		t.Errorf("state = %q, want %q", meta[FieldState], StateActive)
	}
}

// TestReconcile_Active_PourErrorAdoptsLiveWispUnderKey keeps the crash-safe
// half of the reconcile path's pour fallback: a pour that reports an error
// after it wrote a live wisp under the key adopts that wisp, and the loop
// stays active on it.
func TestReconcile_Active_PourErrorAdoptsLiveWispUnderKey(t *testing.T) {
	rec, store, emitter := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:      StateActive,
		FieldActiveWisp: "",
		FieldFormula:    "test-formula",
	})
	store.addBead("wisp-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)
	store.PourWispFunc = func(parentID, _, idempotencyKey string, _ map[string]string, _ string) (string, error) {
		store.addBead("wisp-live", "open", parentID, idempotencyKey, nil)
		return "", errors.New("reading back created wisp: connection reset")
	}

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("ReconcileBeads: %v", err)
	}
	if d := report.Details[0]; d.Error != nil || d.Action != ActionPouredWisp {
		t.Fatalf("detail = %+v, want action %q and no error", d, ActionPouredWisp)
	}
	meta, _ := store.GetMetadata("root-1")
	if meta[FieldState] != StateActive || meta[FieldActiveWisp] != "wisp-live" {
		t.Errorf("state = %q, active_wisp = %q, want %q and wisp-live", meta[FieldState], meta[FieldActiveWisp], StateActive)
	}
	if len(emitter.events) != 0 {
		t.Errorf("events = %+v, want none: the loop did not hold", emitter.events)
	}
}

// --- Already processed ---

func TestReconcile_Active_AlreadyProcessed_NoAction(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:             StateActive,
		FieldActiveWisp:        "wisp-iter-1",
		FieldLastProcessedWisp: "wisp-iter-1", // already processed
		FieldFormula:           "test-formula",
	})

	store.addBead("wisp-iter-1", "closed", "root-1", IdempotencyKey("root-1", 1), nil)

	report, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	d := report.Details[0]
	if d.Action != ActionNoAction {
		t.Errorf("Action = %q, want %q", d.Action, ActionNoAction)
	}
}

// --- Multiple beads ---

func TestReconcile_MultipleBeads_ContinuesOnError(t *testing.T) {
	rec, store, _ := setupReconciler(t)

	// bead-1: valid, needs recovery.
	store.addBead("bead-1", "in_progress", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalApproved,
		FieldTerminalActor:  "controller",
		FieldFormula:        "test-formula",
	})

	// bead-2: does not exist — will cause an error.
	// (not added to the store)

	// bead-3: valid, no action needed.
	store.addBead("bead-3", "closed", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalApproved,
		FieldTerminalActor:  "controller",
	})

	report, err := rec.ReconcileBeads(context.Background(), []string{"bead-1", "bead-2", "bead-3"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if report.Scanned != 3 {
		t.Errorf("Scanned = %d, want 3", report.Scanned)
	}
	if report.Errors != 1 {
		t.Errorf("Errors = %d, want 1", report.Errors)
	}
	if report.Recovered != 1 {
		t.Errorf("Recovered = %d, want 1", report.Recovered)
	}
	if len(report.Details) != 3 {
		t.Fatalf("Details length = %d, want 3", len(report.Details))
	}

	// bead-1: completed_terminal
	if report.Details[0].Action != ActionCompletedTerminal {
		t.Errorf("bead-1 Action = %q, want %q", report.Details[0].Action, ActionCompletedTerminal)
	}

	// bead-2: error
	if report.Details[1].Error == nil {
		t.Error("bead-2 should have an error")
	}

	// bead-3: no_action (already closed)
	if report.Details[2].Action != ActionNoAction {
		t.Errorf("bead-3 Action = %q, want %q", report.Details[2].Action, ActionNoAction)
	}
}

// --- Recovery events ---

func TestReconcile_RecoveryEventsHaveRecoveryFlag(t *testing.T) {
	store := newFakeStore()

	// Use a custom emitter that captures the recovery flag.
	type recoveryEvent struct {
		eventType string
		recovery  bool
	}
	var captured []recoveryEvent
	emitter := &recoveryCapturingEmitter{
		capture: func(eventType string, recovery bool) {
			captured = append(captured, recoveryEvent{eventType, recovery})
		},
	}

	handler := &Handler{
		Store:   store,
		Emitter: emitter,
		Clock:   time.Now,
	}
	rec := &Reconciler{Handler: handler}

	store.addBead("root-1", "in_progress", "", "", map[string]string{
		FieldState:          StateTerminated,
		FieldTerminalReason: TerminalApproved,
		FieldTerminalActor:  "controller",
		FieldFormula:        "test-formula",
	})

	_, err := rec.ReconcileBeads(context.Background(), []string{"root-1"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(captured) == 0 {
		t.Fatal("expected at least one event to be captured")
	}
	for _, ev := range captured {
		if !ev.recovery {
			t.Errorf("event %q should have recovery=true", ev.eventType)
		}
	}
}

// --- Helper functions ---

func TestDeriveIterationFromChildren(t *testing.T) {
	children := []BeadInfo{
		{ID: "w1", Status: "closed", IdempotencyKey: IdempotencyKey("root-1", 1)},
		{ID: "w2", Status: "closed", IdempotencyKey: IdempotencyKey("root-1", 2)},
		{ID: "w3", Status: "in_progress", IdempotencyKey: IdempotencyKey("root-1", 3)},
		{ID: "other", Status: "closed", IdempotencyKey: "unrelated-key"},
	}

	got := deriveIterationFromChildren(children, "root-1")
	if got != 2 {
		t.Errorf("deriveIterationFromChildren = %d, want 2", got)
	}
}

func TestHighestClosedWisp(t *testing.T) {
	children := []BeadInfo{
		{ID: "w1", Status: "closed", IdempotencyKey: IdempotencyKey("root-1", 1)},
		{ID: "w3", Status: "closed", IdempotencyKey: IdempotencyKey("root-1", 3)},
		{ID: "w2", Status: "closed", IdempotencyKey: IdempotencyKey("root-1", 2)},
		{ID: "w4", Status: "in_progress", IdempotencyKey: IdempotencyKey("root-1", 4)},
	}

	best, iter, found := highestClosedWisp(children, "root-1")
	if !found {
		t.Fatal("expected to find a closed wisp")
	}
	if best.ID != "w3" {
		t.Errorf("best.ID = %q, want %q", best.ID, "w3")
	}
	if iter != 3 {
		t.Errorf("iter = %d, want 3", iter)
	}
}

func TestHighestClosedWisp_NoneFound(t *testing.T) {
	children := []BeadInfo{
		{ID: "w1", Status: "in_progress", IdempotencyKey: IdempotencyKey("root-1", 1)},
	}

	_, _, found := highestClosedWisp(children, "root-1")
	if found {
		t.Error("expected not to find a closed wisp")
	}
}

func TestReconcile_EmptyList_NoOp(t *testing.T) {
	rec, _, _ := setupReconciler(t)

	report, err := rec.ReconcileBeads(context.Background(), nil)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if report.Scanned != 0 {
		t.Errorf("Scanned = %d, want 0", report.Scanned)
	}
	if report.Recovered != 0 {
		t.Errorf("Recovered = %d, want 0", report.Recovered)
	}
	if len(report.Details) != 0 {
		t.Errorf("Details length = %d, want 0", len(report.Details))
	}
}

// --- recoveryCapturingEmitter ---

// recoveryCapturingEmitter is a test-only EventEmitter that captures the
// recovery flag passed to Emit.  It also satisfies the fakeEmitter
// contract for findEvent.
type recoveryCapturingEmitter struct {
	fakeEmitter
	capture func(eventType string, recovery bool)
}

func (e *recoveryCapturingEmitter) Emit(eventType, eventID, beadID string, payload json.RawMessage, recovery bool) {
	e.fakeEmitter.Emit(eventType, eventID, beadID, payload, recovery)
	if e.capture != nil {
		e.capture(eventType, recovery)
	}
}
