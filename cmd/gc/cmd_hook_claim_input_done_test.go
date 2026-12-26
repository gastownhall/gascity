package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/dispatch"
	"github.com/gastownhall/gascity/internal/session"
)

// seedDoneWorkflow builds a store holding a workflow root whose input convoy
// tracks a single member, plus one open step under the root. memberStatus
// controls whether the tracked work is terminal.
func seedDoneWorkflow(t *testing.T, memberStatus string) (*beads.MemStore, beads.Bead, beads.Bead) {
	t.Helper()
	store := beads.NewMemStore()
	work, err := store.Create(beads.Bead{Title: "the work"})
	if err != nil {
		t.Fatalf("create work: %v", err)
	}
	if memberStatus == "closed" {
		if err := store.Close(work.ID); err != nil {
			t.Fatalf("close work: %v", err)
		}
	}
	if memberStatus == "handed_off" {
		if err := store.Update(work.ID, beads.UpdateOpts{Status: strPtr("open"), Assignee: strPtr("sysadmin/gastown.refinery")}); err != nil {
			t.Fatalf("update work: %v", err)
		}
	}
	conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, conv.ID, work.ID); err != nil {
		t.Fatalf("track: %v", err)
	}
	root, err := store.Create(beads.Bead{Title: "mol", Metadata: map[string]string{
		beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
		beadmeta.InputConvoyIDMetadataKey: conv.ID,
		beadmeta.RoutedToMetadataKey:      "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	step, err := store.Create(beads.Bead{Title: "Load context", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:        root.ID,
		beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
		beadmeta.RoutedToMetadataKey:          "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create step: %v", err)
	}
	return store, root, step
}

// workflowInputCompleteIn is workflowInputDone over store with no absence
// prover, as the root id it resolved and whether the input is complete.
func workflowInputCompleteIn(store beads.Store, candidate beads.Bead, identityCandidates []string) (string, bool, error) {
	verdict, err := workflowInputDone(context.Background(), beadstest.Work(store), candidate, identityCandidates, nil)
	return verdict.RootID, verdict.State == workflowInputComplete, err
}

func TestWorkflowInputDoneDetectsTerminalConvoyMember(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "closed")

	rootID, done, err := workflowInputCompleteIn(store, root, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(root): %v", err)
	}
	if !done || rootID != root.ID {
		t.Fatalf("root: done=%v rootID=%q, want done=true rootID=%q", done, rootID, root.ID)
	}

	rootID, done, err = workflowInputCompleteIn(store, step, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(step): %v", err)
	}
	if !done || rootID != root.ID {
		t.Fatalf("step: done=%v rootID=%q, want done=true rootID=%q", done, rootID, root.ID)
	}

	// A step that carries the input convoy id beside its root id (a
	// formula's step metadata may stamp it) resolves to the same root, so
	// retiring the workflow closes the root and not that step alone.
	stamped, err := store.Create(beads.Bead{Title: "Review", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:    root.ID,
		beadmeta.InputConvoyIDMetadataKey: root.Metadata[beadmeta.InputConvoyIDMetadataKey],
		beadmeta.RoutedToMetadataKey:      "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create stamped step: %v", err)
	}
	rootID, done, err = workflowInputCompleteIn(store, stamped, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(stamped step): %v", err)
	}
	if !done || rootID != root.ID {
		t.Fatalf("stamped step: done=%v rootID=%q, want done=true rootID=%q", done, rootID, root.ID)
	}
}

// TestWorkflowRootIDForInputCheck pins which bead a candidate's input check
// reads as its workflow root: the root a step names wins over an input convoy
// id the step also carries; a bead is its own root only when it names no
// other root and carries the input convoy id.
func TestWorkflowRootIDForInputCheck(t *testing.T) {
	for _, tc := range []struct {
		name     string
		metadata map[string]string
		want     string
	}{
		{name: "root with input convoy", metadata: map[string]string{beadmeta.InputConvoyIDMetadataKey: "gc-in"}, want: "gc-self"},
		{name: "root naming itself with input convoy", metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-self", beadmeta.InputConvoyIDMetadataKey: "gc-in"}, want: "gc-self"},
		{name: "step", metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-root"}, want: "gc-root"},
		{name: "step stamped with the input convoy id", metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-root", beadmeta.InputConvoyIDMetadataKey: "gc-in"}, want: "gc-root"},
		{name: "root naming itself without input convoy", metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: "gc-self"}},
		{name: "bead outside any workflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := workflowRootIDForInputCheck(beads.Bead{ID: "gc-self", Metadata: tc.metadata})
			if got != tc.want {
				t.Fatalf("workflowRootIDForInputCheck = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWorkflowInputDoneFalseWhileMemberOpen(t *testing.T) {
	store, root, _ := seedDoneWorkflow(t, "open")
	_, done, err := workflowInputCompleteIn(store, root, nil)
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for an open convoy member, want false")
	}
}

func TestWorkflowInputDoneFalseWithoutInputConvoy(t *testing.T) {
	store := beads.NewMemStore()
	root, err := store.Create(beads.Bead{Metadata: map[string]string{
		beadmeta.KindMetadataKey: beadmeta.KindWorkflow,
	}})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	_, done, err := workflowInputCompleteIn(store, root, nil)
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true with no input convoy, want false")
	}
}

func TestWorkflowInputDoneTrueWhenMemberHandedOffToOtherLane(t *testing.T) {
	store, root, _ := seedDoneWorkflow(t, "handed_off")
	_, done, err := workflowInputCompleteIn(store, root, []string{"gastown__polecat-gc-xxxx"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if !done {
		t.Fatal("done = false for a member handed off to another lane, want true")
	}
}

// A member still assigned to a seat that ran a step of this same workflow was
// not handed off: that seat is the workflow's own pool worker (typically dead,
// its routed steps already reopened). A successor seat must adopt the workflow,
// not retire it (sys-pxryan.44).
func TestWorkflowInputDoneFalseWhenMemberHeldBySiblingSeatOfSameWorkflow(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "open")
	const deadSeat = "homeops__homeops-luna-gc-5g2aze"
	claimStep, err := store.Create(beads.Bead{Title: "claim input", Assignee: deadSeat, Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:        root.ID,
		beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
		beadmeta.RoutedToMetadataKey:          "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create claim step: %v", err)
	}
	if err := store.Close(claimStep.ID); err != nil {
		t.Fatalf("close claim step: %v", err)
	}
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], true)
	if err != nil || len(members) != 1 {
		t.Fatalf("convoy.Members = %d, %v; want 1 member", len(members), err)
	}
	if err := store.Update(members[0].ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr(deadSeat)}); err != nil {
		t.Fatalf("update work: %v", err)
	}

	_, done, err := workflowInputCompleteIn(store, step, []string{"homeops__homeops-luna-gc-9b2b0a"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for a member held by a sibling seat of the same workflow, want false")
	}
}

// A seat that died before closing its step leaves that step reopened with the
// assignee cleared; only the step's gc.session_name/gc.session_id claim
// provenance still names it. That seat is still this workflow's own worker.
func TestWorkflowInputDoneFalseWhenMemberHeldBySiblingSeatWhoseStepWasReopened(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "open")
	const deadSeat = "homeops__homeops-luna-gc-5g2aze"
	if _, err := store.Create(beads.Bead{Title: "claim input", Status: "open", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:        root.ID,
		beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
		beadmeta.RoutedToMetadataKey:          "rig/worker",
		beadmeta.SessionNameMetadataKey:       deadSeat,
		beadmeta.SessionIDMetadataKey:         "gc-5g2aze",
	}}); err != nil {
		t.Fatalf("create reopened claim step: %v", err)
	}
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], true)
	if err != nil || len(members) != 1 {
		t.Fatalf("convoy.Members = %d, %v; want 1 member", len(members), err)
	}
	if err := store.Update(members[0].ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr(deadSeat)}); err != nil {
		t.Fatalf("update work: %v", err)
	}

	_, done, err := workflowInputCompleteIn(store, step, []string{"homeops__homeops-luna-gc-9b2b0a"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for a member held by a sibling seat whose step was reopened, want false")
	}
}

// A reopened step may keep only gc.session_id as provenance; a member whose
// assignee is that session id is still held by this workflow's own seat.
func TestWorkflowInputDoneFalseWhenMemberHeldBySessionIDOnlyProvenance(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "open")
	const deadSessionID = "gc-5g2aze"
	if _, err := store.Create(beads.Bead{Title: "claim input", Status: "open", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:        root.ID,
		beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
		beadmeta.RoutedToMetadataKey:          "rig/worker",
		beadmeta.SessionIDMetadataKey:         deadSessionID,
	}}); err != nil {
		t.Fatalf("create reopened claim step: %v", err)
	}
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], true)
	if err != nil || len(members) != 1 {
		t.Fatalf("convoy.Members = %d, %v; want 1 member", len(members), err)
	}
	if err := store.Update(members[0].ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr(deadSessionID)}); err != nil {
		t.Fatalf("update work: %v", err)
	}

	_, done, err := workflowInputCompleteIn(store, step, []string{"homeops__homeops-luna-gc-9b2b0a"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for a member held by a seat named only by gc.session_id provenance, want false")
	}
}

func TestWorkflowInputDoneFalseWhenMemberAssignedToIdentityCandidate(t *testing.T) {
	store, root, _ := seedDoneWorkflow(t, "handed_off")
	convoyID := root.Metadata[beadmeta.InputConvoyIDMetadataKey]
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, convoyID, true)
	if err != nil {
		t.Fatalf("convoy.Members: %v", err)
	}
	if len(members) != 1 {
		t.Fatalf("members = %d, want 1", len(members))
	}
	if err := store.Update(members[0].ID, beads.UpdateOpts{Assignee: strPtr("gastown__polecat-gc-xxxx")}); err != nil {
		t.Fatalf("update work: %v", err)
	}
	_, done, err := workflowInputCompleteIn(store, root, []string{"gastown__polecat-gc-xxxx"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for a member assigned to one of identityCandidates, want false")
	}
}

func TestWorkflowInputDoneFalseWhenMemberUnassignedOpen(t *testing.T) {
	store, root, _ := seedDoneWorkflow(t, "open")
	_, done, err := workflowInputCompleteIn(store, root, []string{"gastown__polecat-gc-xxxx"})
	if err != nil {
		t.Fatalf("workflowInputDone: %v", err)
	}
	if done {
		t.Fatal("done = true for an unassigned open member, want false")
	}
}

func TestSkipDoneWorkflowClosesRootAndSteps(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "closed")
	if err := store.Update(step.ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr("worker-1")}); err != nil {
		t.Fatalf("update step: %v", err)
	}

	if err := skipDoneWorkflow(store, root.ID); err != nil {
		t.Fatalf("skipDoneWorkflow: %v", err)
	}
	for _, id := range []string{root.ID, step.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.Status != "closed" {
			t.Fatalf("%s status = %q, want closed", id, got.Status)
		}
		if got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
			t.Fatalf("%s gc.outcome = %q, want skipped", id, got.Metadata[beadmeta.OutcomeMetadataKey])
		}
	}
}

func TestDoHookClaimSkipsWorkflowWhoseInputIsDone(t *testing.T) {
	candidates := []beads.Bead{{
		ID:     "root-1",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
			beadmeta.InputConvoyIDMetadataKey: "convoy-1",
			beadmeta.RoutedToMetadataKey:      "worker",
		},
	}}
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	claimed := false
	skipped := ""
	drained := false
	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimed = true
			return beads.Bead{ID: beadID, Assignee: assignee}, true, nil
		},
		InputVerdict: func(_ context.Context, _ string, _ []string, _ beads.Bead, _ []string, _ workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputVerdict{RootID: "root-1", State: workflowInputComplete}, nil
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			skipped = verdict.RootID
			return nil
		},
		DrainAck: func(io.Writer) error {
			drained = true
			return nil
		},
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:     "worker-1",
		RouteTargets: []string{"worker"},
		DrainAck:     true,
		JSON:         true,
	}, ops, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if claimed {
		t.Fatal("claimed a workflow whose input convoy work is already terminal")
	}
	if skipped != "root-1" {
		t.Fatalf("skipped root = %q, want root-1", skipped)
	}
	if !drained {
		t.Fatal("no-work drain not acknowledged after skipping the done workflow")
	}
	if !strings.Contains(stdout.String(), `"reason":"no_work"`) {
		t.Fatalf("stdout = %q, want no_work drain", stdout.String())
	}
}

func TestDoHookClaimSkipsExistingAssignmentWhoseInputIsDone(t *testing.T) {
	// The per-seat treadmill: the seat already holds an in_progress step of a
	// molecule whose work finished elsewhere. The hook must not hand that step
	// back as existing_assignment; it must close the molecule and drain.
	candidates := []beads.Bead{{
		ID:       "step-1",
		Status:   "in_progress",
		Assignee: "worker-1",
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey:        "root-1",
			beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
			beadmeta.RoutedToMetadataKey:          "worker",
		},
	}}
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	skipped := ""
	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: func(_ context.Context, _ string, _ []string, beadID, _ string) (beads.Bead, bool, error) {
			t.Fatalf("unexpected claim of %s", beadID)
			return beads.Bead{}, false, nil
		},
		InputVerdict: func(_ context.Context, _ string, _ []string, _ beads.Bead, _ []string, _ workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputVerdict{RootID: "root-1", State: workflowInputComplete}, nil
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			skipped = verdict.RootID
			return nil
		},
		DrainAck: func(io.Writer) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:     "worker-1",
		RouteTargets: []string{"worker"},
		DrainAck:     true,
		JSON:         true,
	}, ops, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if skipped != "root-1" {
		t.Fatalf("skipped root = %q, want root-1", skipped)
	}
	if strings.Contains(stdout.String(), "existing_assignment") {
		t.Fatalf("stdout = %q, handed back a step of a done workflow", stdout.String())
	}
	if !strings.Contains(stdout.String(), `"reason":"no_work"`) {
		t.Fatalf("stdout = %q, want no_work drain", stdout.String())
	}
}

func TestDoHookClaimStillClaimsWhenInputNotDone(t *testing.T) {
	candidates := []beads.Bead{{
		ID:     "root-1",
		Status: "open",
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
			beadmeta.InputConvoyIDMetadataKey: "convoy-1",
			beadmeta.RoutedToMetadataKey:      "worker",
		},
	}}
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	claimedID := ""
	ops := hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			claimedID = beadID
			return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress"}, true, nil
		},
		InputVerdict: func(_ context.Context, _ string, _ []string, _ beads.Bead, _ []string, _ workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputVerdict{RootID: "root-1"}, nil
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			t.Fatalf("unexpected retirement of %s", verdict.RootID)
			return nil
		},
		ListContinuation: func(_ context.Context, _ string, _ []string, _, _ string) ([]beads.Bead, error) {
			return nil, nil
		},
		AssignContinuation: func(_ context.Context, _ string, _ []string, _, _ string) error { return nil },
		ResolveWorkBranch:  func(hookClaimWorkTree) string { return "" },
		StampWorkMeta: func(_ context.Context, _ string, _ []string, _, _ string, _ map[string]string) error {
			return nil
		},
		PublishRunMap: func(_, _ string, _ ...string) error { return nil },
	}

	var stdout, stderr bytes.Buffer
	code := doHookClaim("query", "/rig", hookClaimOptions{
		Assignee:     "worker-1",
		RouteTargets: []string{"worker"},
		JSON:         true,
	}, ops, &stdout, &stderr)

	if code != 0 {
		t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
	}
	if claimedID != "root-1" {
		t.Fatalf("claimed = %q, want root-1", claimedID)
	}
}

// TestSkipDoneWorkflowPreservesRecordedOutcomesAndExistingMetadata pins the
// done retirement's write shape: an already-terminal step keeps the outcome it
// recorded, the open step and the root gain exactly the skipped disposition
// and its close_reason, and every metadata key they carried before survives.
func TestSkipDoneWorkflowPreservesRecordedOutcomesAndExistingMetadata(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "closed")
	finished, err := store.Create(beads.Bead{Title: "finished step", Assignee: "worker-old", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: root.ID,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Close(finished.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(finished.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomePass); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(step.ID, "gc.attempt", "2"); err != nil {
		t.Fatal(err)
	}

	if err := skipDoneWorkflow(store, root.ID); err != nil {
		t.Fatalf("skipDoneWorkflow: %v", err)
	}

	fin, err := store.Get(finished.ID)
	if err != nil {
		t.Fatal(err)
	}
	if fin.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Errorf("the finished step's recorded outcome = %q, want %s; terminal beads keep what they recorded", fin.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomePass)
	}
	if fin.Metadata["close_reason"] == hookSkipDoneWorkflowCloseReason {
		t.Errorf("the finished step %s was stamped with the skip close_reason; terminal beads are not rewritten", finished.ID)
	}
	for _, id := range []string{root.ID, step.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.Status != "closed" {
			t.Errorf("%s status = %q, want closed", id, got.Status)
		}
		if got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
			t.Errorf("%s gc.outcome = %q, want %s", id, got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
		}
		if got.Metadata["close_reason"] != hookSkipDoneWorkflowCloseReason {
			t.Errorf("%s close_reason = %q, want %q", id, got.Metadata["close_reason"], hookSkipDoneWorkflowCloseReason)
		}
	}
	if got, _ := store.Get(step.ID); got.Metadata["gc.attempt"] != "2" {
		t.Errorf("the open step's pre-existing metadata was clobbered (gc.attempt = %q, want \"2\")", got.Metadata["gc.attempt"])
	}
	if got, _ := store.Get(root.ID); got.Metadata[beadmeta.InputConvoyIDMetadataKey] == "" {
		t.Errorf("the root's input convoy id was clobbered by the skip close")
	}
}

// A pool that grew from one seat no longer has a seat carrying its bare name,
// but the input its canonical seat claimed is still held under that name, one
// of the claiming seat's route targets: it is this lane's work, not handed off,
// so the workflow is kept. A member held by another lane still retires it
// (#9761).
func TestRetireDoneWorkflowCandidatesKeepsInputHeldUnderOwnRouteTarget(t *testing.T) {
	for _, tc := range []struct {
		name, holder string
		retired      bool
	}{
		{name: "pool's own name", holder: "rig/worker", retired: false},
		{name: "another lane", holder: "sysadmin/gastown.refinery", retired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, root, step := seedDoneWorkflow(t, "open")
			members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], true)
			if err != nil || len(members) != 1 {
				t.Fatalf("convoy.Members = %d, %v; want 1 member", len(members), err)
			}
			if err := store.Update(members[0].ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr(tc.holder)}); err != nil {
				t.Fatalf("update work: %v", err)
			}
			retired := ""
			ops := hookClaimOps{
				InputVerdict: func(ctx context.Context, _ string, _ []string, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
					return workflowInputDone(ctx, beadstest.Work(store), candidate, identityCandidates, prove)
				},
				RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
					retired = verdict.RootID
					return nil
				},
			}
			// A suffixed seat: its identities leave the bare template out; the
			// bare template is only a route target.
			opts := hookClaimOptions{
				Assignee:           "rig/worker-2",
				IdentityCandidates: []string{"rig/worker-2", "gc-seat-2"},
				RouteTargets:       []string{"rig/worker"},
			}
			var stderr bytes.Buffer
			kept, err := retireDoneWorkflowCandidates([]beads.Bead{step}, opts, ops, "/rig", &stderr)
			if err != nil {
				t.Fatalf("retireDoneWorkflowCandidates: %v", err)
			}
			if got := retired == root.ID; got != tc.retired {
				t.Fatalf("retired = %v (root %q, kept %d, stderr %q), want %v", got, retired, len(kept), stderr.String(), tc.retired)
			}
			wantKept := 1
			if tc.retired {
				wantKept = 0
			}
			if len(kept) != wantKept {
				t.Fatalf("kept %d candidates, want %d", len(kept), wantKept)
			}
		})
	}
}

// drainedBuildWorkflow is a build-base workflow (build-basic, and the
// methodology builds that extend build-base) at the first claim after its
// implementation drain. Its decompose stage created the work items and an
// implementation convoy tracking them, and re-pointed the root's
// gc.input_convoy_id from the pour-time input convoy to that convoy, because a
// drain takes only the convoy that key names. The root's own drain then
// worked every member to closed, the implementation convoy auto-closed with
// its last member, and the summarize stage is open and routed to this lane.
// The pour-time input convoy still tracks the open source bead, which only the
// workflow's finalize closes.
type drainedBuildWorkflow struct {
	store                  *beads.MemStore
	root, drain, summarize beads.Bead
	implConvoyID           string
	itemIDs                []string
}

// writeDrainedBuildItemFormula writes the one-step graph.v2 item formula the
// drains here instantiate per member, standing in for do-work.
func writeDrainedBuildItemFormula(t *testing.T, dir string) {
	t.Helper()
	content := `formula = "drain-item"
version = 1
contract = "graph.v2"
type = "workflow"

[[steps]]
id = "work"
title = "Work {{convoy_id}}"
`
	if err := os.WriteFile(filepath.Join(dir, "drain-item.formula.toml"), []byte(content), 0o644); err != nil {
		t.Fatalf("write drain item formula: %v", err)
	}
}

func seedDrainedBuildWorkflow(t *testing.T, drainContext string) drainedBuildWorkflow {
	t.Helper()
	dir := t.TempDir()
	writeDrainedBuildItemFormula(t, dir)
	store := beads.NewMemStore()
	w := drainedBuildWorkflow{store: store}
	create := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := store.Create(b)
		if err != nil {
			t.Fatalf("create %q: %v", b.Title, err)
		}
		return created
	}
	track := func(convoyID string, ids ...string) {
		t.Helper()
		for _, id := range ids {
			if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, convoyID, id); err != nil {
				t.Fatalf("track %s in %s: %v", id, convoyID, err)
			}
		}
	}

	source := create(beads.Bead{Title: "Implement slugify and make pytest pass", Type: "task"})
	sourceConvoy := create(beads.Bead{Title: "input convoy for " + source.ID, Type: "convoy", Metadata: map[string]string{
		beadmeta.SyntheticMetadataKey: "true",
	}})
	track(sourceConvoy.ID, source.ID)
	w.root = create(beads.Bead{Title: "build-basic", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
		beadmeta.InputConvoyIDMetadataKey:   sourceConvoy.ID,
	}})
	w.drain = create(beads.Bead{Title: "Drain build implementation", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:              beadmeta.KindDrain,
		beadmeta.RootBeadIDMetadataKey:        w.root.ID,
		beadmeta.DrainContextMetadataKey:      drainContext,
		beadmeta.DrainFormulaMetadataKey:      "drain-item",
		beadmeta.DrainMemberAccessMetadataKey: beadmeta.DrainMemberAccessExclusive,
	}})
	w.summarize = create(beads.Bead{Title: "Write canonical implementation summary", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: w.root.ID,
		beadmeta.RoutedToMetadataKey:   "rig/worker",
	}})

	// decompose: the work items, the implementation convoy tracking them, and
	// the root re-pointed at that convoy for the drain.
	for _, title := range []string{"slugify words", "slugify separators"} {
		w.itemIDs = append(w.itemIDs, create(beads.Bead{Title: title, Type: "task", Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: w.root.ID,
		}}).ID)
	}
	impl := create(beads.Bead{Title: "build-basic-implementation", Type: "convoy"})
	w.implConvoyID = impl.ID
	track(impl.ID, w.itemIDs...)
	if err := store.SetMetadataBatch(w.root.ID, map[string]string{
		beadmeta.InputConvoyIDMetadataKey:   impl.ID,
		"gc.build.implementation_convoy_id": impl.ID,
	}); err != nil {
		t.Fatalf("re-point root input convoy: %v", err)
	}

	workOwnDrain(t, store, w.drain.ID, dir)
	if err := store.Close(impl.ID); err != nil {
		t.Fatalf("auto-close implementation convoy: %v", err)
	}
	members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, impl.ID, true)
	if err != nil || len(members) != len(w.itemIDs) {
		t.Fatalf("implementation convoy members = %d, %v; want %d", len(members), err, len(w.itemIDs))
	}
	for _, m := range members {
		if !convoy.IsTerminalStatus(m.Status) {
			t.Fatalf("member %s status = %q after the drain; want terminal", m.ID, m.Status)
		}
	}
	for _, b := range []*beads.Bead{&w.root, &w.drain, &w.summarize} {
		if *b, err = store.Get(b.ID); err != nil {
			t.Fatalf("reload %s: %v", b.ID, err)
		}
	}
	return w
}

// workOwnDrain runs the drain control drainID to its close through the
// control dispatcher, working each item workflow it mints the way do-work
// does: close-source-anchor closes the item's source member with a pass, then
// the item's steps and root close with a pass.
func workOwnDrain(t *testing.T, store *beads.MemStore, drainID, formulaDir string) {
	t.Helper()
	opts := dispatch.ProcessOptions{Work: beadstest.Work(store), FormulaSearchPaths: []string{formulaDir}}
	for pass := 0; pass < 10; pass++ {
		control, err := store.Get(drainID)
		if err != nil {
			t.Fatalf("get drain %s: %v", drainID, err)
		}
		if control.Status == "closed" {
			if got := control.Metadata[beadmeta.OutcomeMetadataKey]; got != beadmeta.OutcomePass {
				t.Fatalf("drain %s closed with gc.outcome=%q, want pass", drainID, got)
			}
			return
		}
		if _, err := dispatch.ProcessControl(beadstest.Graph(store), control, opts); err != nil && !errors.Is(err, dispatch.ErrControlPending) {
			t.Fatalf("ProcessControl(%s): %v", drainID, err)
		}
		itemRoots, err := store.List(beads.ListQuery{Metadata: map[string]string{
			beadmeta.DrainControlIDMetadataKey: drainID,
			beadmeta.KindMetadataKey:           beadmeta.KindWorkflow,
		}})
		if err != nil {
			t.Fatalf("list item roots of %s: %v", drainID, err)
		}
		for _, item := range itemRoots {
			passed := map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
			if _, err := store.CloseAll([]string{item.Metadata[beadmeta.DrainMemberIDMetadataKey]}, passed); err != nil {
				t.Fatalf("close source member of %s: %v", item.ID, err)
			}
			steps, err := store.List(beads.ListQuery{Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: item.ID}})
			if err != nil {
				t.Fatalf("list steps of %s: %v", item.ID, err)
			}
			ids := []string{}
			for _, step := range steps {
				if step.ID != item.ID {
					ids = append(ids, step.ID)
				}
			}
			if _, err := store.CloseAll(append(ids, item.ID), passed); err != nil {
				t.Fatalf("close item workflow %s: %v", item.ID, err)
			}
		}
	}
	t.Fatalf("drain %s did not close", drainID)
}

// The collision every build-basic run hit on 1.6.0 and 1.6.1: at the first
// claim after the implementation drain, every member of the root's re-pointed
// input convoy is terminal, worked to closed by the root's own drain, and the
// claim retired the live workflow as skipped ("input convoy work already
// terminal; nothing to do") before its summarize, review, finalize and publish
// stages ran. Members the workflow's own drain took are that workflow's work,
// not finished input: the claim keeps the workflow, for the separate and the
// shared drain context alike.
func TestRetireDoneWorkflowCandidatesKeepsWorkflowAfterItsOwnDrain(t *testing.T) {
	for _, drainContext := range []string{beadmeta.DrainContextSeparate, beadmeta.DrainContextShared} {
		t.Run(drainContext, func(t *testing.T) {
			w := seedDrainedBuildWorkflow(t, drainContext)
			retired := ""
			ops := hookClaimOps{
				InputVerdict: func(ctx context.Context, _ string, _ []string, candidate beads.Bead, ids []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
					return workflowInputDone(ctx, beadstest.Work(w.store), candidate, ids, prove)
				},
				RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
					retired = verdict.RootID
					return skipDoneWorkflow(w.store, verdict.RootID)
				},
			}
			opts := hookClaimOptions{
				Assignee:           "rig/worker-1",
				IdentityCandidates: []string{"rig/worker-1"},
				RouteTargets:       []string{"rig/worker"},
			}
			var stderr bytes.Buffer
			kept, err := retireDoneWorkflowCandidates([]beads.Bead{w.summarize}, opts, ops, "/rig", &stderr)
			if err != nil {
				t.Fatalf("retireDoneWorkflowCandidates: %v", err)
			}
			if retired != "" || len(kept) != 1 || kept[0].ID != w.summarize.ID {
				t.Fatalf("retired %q, kept %d candidates (stderr=%q); want workflow %s kept with its summarize step %s", retired, len(kept), stderr.String(), w.root.ID, w.summarize.ID)
			}
			for _, id := range []string{w.root.ID, w.summarize.ID} {
				got, err := w.store.Get(id)
				if err != nil {
					t.Fatalf("get %s: %v", id, err)
				}
				if got.Status == "closed" {
					t.Errorf("%s closed (gc.outcome=%q, close_reason=%q); the workflow still has stages to run", id, got.Metadata[beadmeta.OutcomeMetadataKey], got.Metadata["close_reason"])
				}
			}
		})
	}
}

// After its own drain the workflow reads as pending whether the candidate is
// its root or one of its steps.
func TestWorkflowInputDonePendingAfterItsOwnDrain(t *testing.T) {
	w := seedDrainedBuildWorkflow(t, beadmeta.DrainContextSeparate)
	for _, candidate := range []beads.Bead{w.root, w.summarize} {
		verdict, err := workflowInputDone(context.Background(), beadstest.Work(w.store), candidate, nil, nil)
		if err != nil {
			t.Fatalf("workflowInputDone(%s): %v", candidate.ID, err)
		}
		if verdict.RootID != w.root.ID || verdict.State != workflowInputPending {
			t.Fatalf("workflowInputDone(%s) = %+v, want pending for root %s", candidate.ID, verdict, w.root.ID)
		}
	}
}

// A drained convoy, or its members, that the city later purged is the same
// collision in its purge face: the root's own drain took the convoy, so its
// absence says nothing about the rest of the workflow, which is kept rather
// than failed as input_purged. A workflow whose input is the same purged
// convoy but that never drained it is still retired as purged (#8954).
func TestWorkflowInputDoneDoesNotPurgeWorkflowWhoseOwnDrainTookTheConvoy(t *testing.T) {
	for _, tc := range []struct {
		name  string
		purge func(w drainedBuildWorkflow) []string
	}{
		{name: "convoy purged", purge: func(w drainedBuildWorkflow) []string { return []string{w.implConvoyID} }},
		{name: "members purged", purge: func(w drainedBuildWorkflow) []string { return w.itemIDs }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := seedDrainedBuildWorkflow(t, beadmeta.DrainContextSeparate)
			other := seedPurgedInputWorkflow(t, w.store, w.implConvoyID)
			prover := &recordingProver{absent: map[string]bool{}}
			for _, id := range tc.purge(w) {
				if err := w.store.Delete(id); err != nil {
					t.Fatalf("purge %s: %v", id, err)
				}
				prover.absent[id] = true
			}

			verdict, err := workflowInputDone(context.Background(), beadstest.Work(w.store), w.summarize, nil, prover.prove)
			if err != nil {
				t.Fatalf("workflowInputDone(%s): %v", w.summarize.ID, err)
			}
			if verdict.RootID != w.root.ID || verdict.State != workflowInputPending {
				t.Fatalf("workflowInputDone(%s) = %+v, want pending for root %s", w.summarize.ID, verdict, w.root.ID)
			}
			verdict, err = workflowInputDone(context.Background(), beadstest.Work(w.store), other.open, nil, prover.prove)
			if err != nil {
				t.Fatalf("workflowInputDone(%s): %v", other.open.ID, err)
			}
			if verdict.RootID != other.root.ID || verdict.State != workflowInputPurged {
				t.Fatalf("workflowInputDone(%s) = %+v, want purged for root %s", other.open.ID, verdict, other.root.ID)
			}
		})
	}
}

// drainListFailingStore fails the listing of a workflow's drains and serves
// every other read from the store it wraps.
type drainListFailingStore struct {
	beads.Store
}

func (s drainListFailingStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindDrain {
		return nil, errors.New("drain listing refused")
	}
	return s.Store.List(query)
}

// A drain listing that fails settles nothing: the verdict stays pending with
// the error, so an unscoped claim logs it and keeps the candidate, as it does
// for every other read error of the check (#6475).
func TestRetireDoneWorkflowCandidatesKeepsWorkflowWhenItsDrainsCannotBeListed(t *testing.T) {
	w := seedDrainedBuildWorkflow(t, beadmeta.DrainContextSeparate)
	store := drainListFailingStore{Store: w.store}
	verdict, err := workflowInputDone(context.Background(), beadstest.Work(store), w.summarize, nil, nil)
	if err == nil || verdict.State != workflowInputPending {
		t.Fatalf("workflowInputDone(%s) = %+v, %v; want pending with the listing error", w.summarize.ID, verdict, err)
	}
	ops := hookClaimOps{
		InputVerdict: func(ctx context.Context, _ string, _ []string, candidate beads.Bead, ids []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputDone(ctx, beadstest.Work(store), candidate, ids, prove)
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			t.Fatalf("retired %s although its drains could not be listed", verdict.RootID)
			return nil
		},
	}
	opts := hookClaimOptions{Assignee: "rig/worker-1", IdentityCandidates: []string{"rig/worker-1"}, RouteTargets: []string{"rig/worker"}}
	var stderr bytes.Buffer
	kept, err := retireDoneWorkflowCandidates([]beads.Bead{w.summarize}, opts, ops, "/rig", &stderr)
	if err != nil {
		t.Fatalf("retireDoneWorkflowCandidates: %v", err)
	}
	if len(kept) != 1 || !strings.Contains(stderr.String(), "listing drains of "+w.root.ID) {
		t.Fatalf("kept %d candidates, stderr=%q; want the candidate kept and the listing error logged", len(kept), stderr.String())
	}
}

// The exemption is the workflow's own drain of the convoy the verdict judges,
// nothing wider. Input that another workflow's drain worked to closed (the
// same convoy slung twice), input the root was re-pointed at after its drain
// finished, and input already terminal before the root's own drain took
// anything still retire the workflow as skipped (#6101).
func TestWorkflowInputDoneStillCompleteForInputItsOwnDrainDidNotTake(t *testing.T) {
	complete := func(t *testing.T, store beads.Store, candidate beads.Bead, rootID string) {
		t.Helper()
		verdict, err := workflowInputDone(context.Background(), beadstest.Work(store), candidate, nil, nil)
		if err != nil {
			t.Fatalf("workflowInputDone(%s): %v", candidate.ID, err)
		}
		if verdict.RootID != rootID || verdict.State != workflowInputComplete {
			t.Fatalf("workflowInputDone(%s) = %+v, want complete for root %s", candidate.ID, verdict, rootID)
		}
	}
	closedConvoy := func(t *testing.T, store beads.Store) string {
		t.Helper()
		work, err := store.Create(beads.Bead{Title: "finished elsewhere", Type: "task"})
		if err != nil {
			t.Fatal(err)
		}
		if err := store.Close(work.ID); err != nil {
			t.Fatal(err)
		}
		conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, conv.ID, work.ID); err != nil {
			t.Fatal(err)
		}
		return conv.ID
	}

	t.Run("another workflow's drain", func(t *testing.T) {
		w := seedDrainedBuildWorkflow(t, beadmeta.DrainContextSeparate)
		other := seedPurgedInputWorkflow(t, w.store, w.implConvoyID)
		complete(t, w.store, other.open, other.root.ID)
	})
	t.Run("input re-pointed after the drain", func(t *testing.T) {
		w := seedDrainedBuildWorkflow(t, beadmeta.DrainContextSeparate)
		if err := w.store.SetMetadata(w.root.ID, beadmeta.InputConvoyIDMetadataKey, closedConvoy(t, w.store)); err != nil {
			t.Fatal(err)
		}
		complete(t, w.store, w.summarize, w.root.ID)
	})
	t.Run("own drain not started", func(t *testing.T) {
		store := beads.NewMemStore()
		w := seedPurgedInputWorkflow(t, store, closedConvoy(t, store))
		if _, err := store.Create(beads.Bead{Title: "Drain implementation convoy", Type: "task", Metadata: map[string]string{
			beadmeta.KindMetadataKey:         beadmeta.KindDrain,
			beadmeta.RootBeadIDMetadataKey:   w.root.ID,
			beadmeta.DrainContextMetadataKey: beadmeta.DrainContextSeparate,
			beadmeta.DrainFormulaMetadataKey: "drain-item",
		}}); err != nil {
			t.Fatal(err)
		}
		complete(t, store, w.open, w.root.ID)
	})
}

// A pool seat claims under its session id, which is neither an identity nor a
// route target of its siblings, and a sibling that has not touched the
// workflow is recorded on none of its steps. The session row tells that
// sibling from another lane: the workflow is kept for the first and retired
// for the second, and kept when the row cannot tell (#9761).
func TestRetireDoneWorkflowCandidatesReadsLaneOfInputHolder(t *testing.T) {
	const agents = `[[agent]]
name = "worker"
max_active_sessions = 3

[[agent]]
name = "other"
max_active_sessions = 3
`
	for _, tc := range []struct {
		name     string
		template string // of the holder's session row; "-" creates no row
		closed   bool
		holder   string // "" holds the input under the session row's id
		storeErr error
		retired  bool
	}{
		{name: "sibling session id", template: "worker"},
		{name: "closed sibling session id", template: "worker", closed: true},
		{name: "session row without a template", template: ""},
		{name: "sibling instance name without a session row", template: "-", holder: "worker-2"},
		{name: "session store cannot be read", template: "-", holder: "gc-seat-2", storeErr: errors.New("injected store failure")},
		{name: "another lane's session id", template: "other", retired: true},
		{name: "another lane's instance name without a session row", template: "-", holder: "other-2", retired: true},
		{name: "no session at all", template: "-", holder: "sysadmin/gastown.refinery", retired: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			t.Setenv("GC_BEADS", "file")
			cityDir := writeFenceTestCityAgents(t, agents)
			cfg, err := loadCityConfig(cityDir, io.Discard)
			if err != nil {
				t.Fatalf("loadCityConfig: %v", err)
			}
			holder := tc.holder
			if tc.template != "-" {
				sessions := openCitySessionStoreForTest(t, cityDir)
				seat, err := sessions.Create(beads.Bead{
					Title:    "seat",
					Type:     session.BeadType,
					Labels:   []string{session.LabelSession},
					Metadata: map[string]string{"session_name": "seat-one", "template": tc.template, "state": string(session.StateActive)},
				})
				if err != nil {
					t.Fatalf("create session: %v", err)
				}
				if tc.closed {
					if err := sessions.Close(seat.ID); err != nil {
						t.Fatalf("close session: %v", err)
					}
				}
				holder = seat.ID
			}
			if tc.storeErr != nil {
				prev := hookCityStoreOpener
				hookCityStoreOpener = func(string, *config.City) (beads.Store, error) { return nil, tc.storeErr }
				t.Cleanup(func() { hookCityStoreOpener = prev })
			}

			store, root, step := seedDoneWorkflow(t, "open")
			members, err := convoy.MembersIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, root.Metadata[beadmeta.InputConvoyIDMetadataKey], true)
			if err != nil || len(members) != 1 {
				t.Fatalf("convoy.Members = %d, %v; want 1 member", len(members), err)
			}
			if err := store.Update(members[0].ID, beads.UpdateOpts{Status: strPtr("in_progress"), Assignee: strPtr(holder)}); err != nil {
				t.Fatalf("update work: %v", err)
			}

			retired := ""
			ops := newHookCity(cityDir, cfg).claimOps()
			ops.InputVerdict = func(ctx context.Context, _ string, _ []string, candidate beads.Bead, identityCandidates []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
				return workflowInputDone(ctx, beadstest.Work(store), candidate, identityCandidates, prove)
			}
			ops.RetireWorkflow = func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
				retired = verdict.RootID
				return nil
			}
			opts := hookClaimOptions{
				Assignee:           "gc-seat-3",
				IdentityCandidates: []string{"gc-seat-3", "worker-3"},
				RouteTargets:       []string{"worker"},
			}
			// The step reaches this seat through the pool's route.
			step.Metadata[beadmeta.RoutedToMetadataKey] = "worker"
			var stderr bytes.Buffer
			kept, err := retireDoneWorkflowCandidates([]beads.Bead{step}, opts, ops, cityDir, &stderr)
			if err != nil {
				t.Fatalf("retireDoneWorkflowCandidates: %v", err)
			}
			if got := retired == root.ID; got != tc.retired {
				t.Fatalf("holder %q: retired = %v (stderr %q), want %v", holder, got, stderr.String(), tc.retired)
			}
			if got := len(kept) == 0; got != tc.retired {
				t.Fatalf("holder %q: kept %d candidates, retired %v", holder, len(kept), tc.retired)
			}
			if tc.storeErr != nil && !strings.Contains(stderr.String(), tc.storeErr.Error()) {
				t.Fatalf("stderr = %q, want the read failure reported", stderr.String())
			}
		})
	}
}
