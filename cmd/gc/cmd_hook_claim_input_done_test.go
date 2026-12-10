package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/convoy"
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

// trackedConvoy creates in store a convoy tracking one member, closing the
// member when memberClosed.
func trackedConvoy(t *testing.T, store beads.Store, title string, memberClosed bool) beads.Bead {
	t.Helper()
	member, err := store.Create(beads.Bead{Title: title + " member"})
	if err != nil {
		t.Fatalf("create %s member: %v", title, err)
	}
	if memberClosed {
		if err := store.Close(member.ID); err != nil {
			t.Fatalf("close %s member: %v", title, err)
		}
	}
	conv, err := store.Create(beads.Bead{Title: title, Type: "convoy"})
	if err != nil {
		t.Fatalf("create %s: %v", title, err)
	}
	if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, conv.ID, member.ID); err != nil {
		t.Fatalf("track %s: %v", title, err)
	}
	return conv
}

// addClosedDrainStep records in store a closed drain step of rootID that
// fanned convoyID out into count manifest rows, the summary an expanded drain
// control keeps after it closes.
func addClosedDrainStep(t *testing.T, store beads.Store, rootID, convoyID, count string) {
	t.Helper()
	drain, err := store.Create(beads.Bead{Title: "implement", Type: "task", Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:          rootID,
		beadmeta.DrainParentConvoyIDMetadataKey: convoyID,
		beadmeta.DrainCountMetadataKey:          count,
		beadmeta.DrainStateMetadataKey:          beadmeta.DrainStateExpanded,
	}})
	if err != nil {
		t.Fatalf("create drain step of %s: %v", rootID, err)
	}
	if err := store.Close(drain.ID); err != nil {
		t.Fatalf("close drain step %s: %v", drain.ID, err)
	}
}

// drainedWorkflow is a graph.v2 workflow whose open post-drain step is
// evaluated for retirement.
type drainedWorkflow struct {
	store   *beads.MemStore
	launch  beads.Bead
	input   beads.Bead
	root    beads.Bead
	publish beads.Bead
}

// seedRepointedWorkflow is the #9325 build-basic shape: the launch convoy
// (gc.var.convoy_id) still tracks an open member, and gc.input_convoy_id was
// repointed onto an implementation convoy whose only member is closed.
func seedRepointedWorkflow(t *testing.T) drainedWorkflow {
	t.Helper()
	store := beads.NewMemStore()
	w := drainedWorkflow{store: store}
	w.launch = trackedConvoy(t, store, "launch input convoy", false)
	w.input = trackedConvoy(t, store, "implementation convoy", true)
	if err := store.Close(w.input.ID); err != nil {
		t.Fatalf("close implementation convoy: %v", err)
	}
	var err error
	w.root, err = store.Create(beads.Bead{Title: "build-basic", Metadata: map[string]string{
		beadmeta.KindMetadataKey:                beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey:     beadmeta.FormulaContractGraphV2,
		beadmeta.InputConvoyIDMetadataKey:       w.input.ID,
		"gc.build.implementation_convoy_id":     w.input.ID,
		beadmeta.FormulaVarPrefix + "convoy_id": w.launch.ID,
		beadmeta.RoutedToMetadataKey:            "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	w.publish = addOpenStep(t, store, w.root.ID, "publish")
	return w
}

// seedLaunchDrainedWorkflow is the `implement --on <convoy>` shape: the
// root's gc.input_convoy_id is its launch convoy (gc.var.convoy_id), and every
// member it tracks is closed.
func seedLaunchDrainedWorkflow(t *testing.T) drainedWorkflow {
	t.Helper()
	store := beads.NewMemStore()
	w := drainedWorkflow{store: store}
	w.launch = trackedConvoy(t, store, "launch input convoy", true)
	second, err := store.Create(beads.Bead{Title: "second member"})
	if err != nil {
		t.Fatalf("create second member: %v", err)
	}
	if err := store.Close(second.ID); err != nil {
		t.Fatalf("close second member: %v", err)
	}
	if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, w.launch.ID, second.ID); err != nil {
		t.Fatalf("track second member: %v", err)
	}
	w.input = w.launch
	w.root, err = store.Create(beads.Bead{Title: "implement", Metadata: map[string]string{
		beadmeta.KindMetadataKey:                beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey:     beadmeta.FormulaContractGraphV2,
		beadmeta.InputConvoyIDMetadataKey:       w.launch.ID,
		beadmeta.FormulaVarPrefix + "convoy_id": w.launch.ID,
		beadmeta.RoutedToMetadataKey:            "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	w.publish = addOpenStep(t, store, w.root.ID, "summarize")
	return w
}

// addOpenStep creates an open routed step of rootID.
func addOpenStep(t *testing.T, store beads.Store, rootID, title string) beads.Bead {
	t.Helper()
	step, err := store.Create(beads.Bead{Title: title, Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey:        rootID,
		beadmeta.ContinuationGroupMetadataKey: "pool-workflow",
		beadmeta.RoutedToMetadataKey:          "rig/worker",
	}})
	if err != nil {
		t.Fatalf("create %s step: %v", title, err)
	}
	return step
}

// TestWorkflowInputDonePendingWhenOwnDrainConsumedRepointedConvoy pins
// gastownhall/gascity#9325: build-basic's decompose repoints the root's
// gc.input_convoy_id onto its implementation convoy and the workflow's own
// drain fans that convoy out. Once the drain has closed every member, the
// input convoy reads as terminal, but that is the workflow's own progress:
// publish is still to run, so the workflow must not be retired.
func TestWorkflowInputDonePendingWhenOwnDrainConsumedRepointedConvoy(t *testing.T) {
	w := seedRepointedWorkflow(t)
	addClosedDrainStep(t, w.store, w.root.ID, w.input.ID, "1")

	rootID, done, err := workflowInputCompleteIn(w.store, w.publish, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(publish): %v", err)
	}
	if rootID != w.root.ID {
		t.Fatalf("workflowInputDone(publish) root = %q, want %q", rootID, w.root.ID)
	}
	if done {
		t.Fatalf("workflowInputDone(publish) = complete for root %s: its own drain fanned out input convoy %s, so the closed members are its progress; retiring would skip publish %s", w.root.ID, w.input.ID, w.publish.ID)
	}
}

// TestWorkflowInputDonePendingWhenOwnDrainConsumedLaunchConvoy is the
// `implement --on <convoy>` shape: nothing is repointed, the workflow's own
// drain fans out its launch convoy and closes every member, and summarize and
// publish are still to run.
func TestWorkflowInputDonePendingWhenOwnDrainConsumedLaunchConvoy(t *testing.T) {
	w := seedLaunchDrainedWorkflow(t)
	addClosedDrainStep(t, w.store, w.root.ID, w.launch.ID, "2")

	_, done, err := workflowInputCompleteIn(w.store, w.publish, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(summarize): %v", err)
	}
	if done {
		t.Fatalf("workflowInputDone(summarize) = complete for root %s: its own drain fanned out launch convoy %s into 2 items; retiring would skip %s", w.root.ID, w.launch.ID, w.publish.ID)
	}
}

// TestWorkflowInputDoneCompleteWhenOwnDrainHadNoRows: a drain of the root's
// own input convoy that found no open member took no work from it, so the
// members were terminal before the workflow ran and the input is done.
func TestWorkflowInputDoneCompleteWhenOwnDrainHadNoRows(t *testing.T) {
	w := seedLaunchDrainedWorkflow(t)
	addClosedDrainStep(t, w.store, w.root.ID, w.launch.ID, "0")

	_, done, err := workflowInputCompleteIn(w.store, w.publish, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(summarize): %v", err)
	}
	if !done {
		t.Fatalf("workflowInputDone(summarize) = pending for root %s: its drain of %s recorded no rows, so the input was already done", w.root.ID, w.launch.ID)
	}
}

// TestWorkflowInputDoneDrainRecordMatchesOnlyThisRootAndConvoy pins which
// drain records hold the verdict pending: only a drain step of this root,
// over the convoy the root names now, with at least one row.
func TestWorkflowInputDoneDrainRecordMatchesOnlyThisRootAndConvoy(t *testing.T) {
	for _, tc := range []struct {
		name     string
		seed     func(t *testing.T) drainedWorkflow
		drains   func(t *testing.T, w drainedWorkflow)
		wantDone bool
	}{
		{
			name: "repointed convoy drained by another root",
			seed: seedRepointedWorkflow,
			drains: func(t *testing.T, w drainedWorkflow) {
				other, err := w.store.Create(beads.Bead{Title: "other workflow", Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}})
				if err != nil {
					t.Fatal(err)
				}
				addClosedDrainStep(t, w.store, other.ID, w.input.ID, "1")
			},
			wantDone: true,
		},
		{
			name: "launch convoy drained by another root",
			seed: seedLaunchDrainedWorkflow,
			drains: func(t *testing.T, w drainedWorkflow) {
				other, err := w.store.Create(beads.Bead{Title: "other workflow", Metadata: map[string]string{beadmeta.KindMetadataKey: beadmeta.KindWorkflow}})
				if err != nil {
					t.Fatal(err)
				}
				addClosedDrainStep(t, w.store, other.ID, w.launch.ID, "2")
			},
			wantDone: true,
		},
		{
			name: "this root drained a convoy it no longer names",
			seed: seedRepointedWorkflow,
			drains: func(t *testing.T, w drainedWorkflow) {
				addClosedDrainStep(t, w.store, w.root.ID, w.launch.ID, "1")
			},
			wantDone: true,
		},
		{
			name: "two drains of the repointed convoy, one with rows",
			seed: seedRepointedWorkflow,
			drains: func(t *testing.T, w drainedWorkflow) {
				addClosedDrainStep(t, w.store, w.root.ID, w.input.ID, "0")
				addClosedDrainStep(t, w.store, w.root.ID, w.input.ID, "1")
			},
			wantDone: false,
		},
		{
			name: "two drains of the launch convoy, one with rows",
			seed: seedLaunchDrainedWorkflow,
			drains: func(t *testing.T, w drainedWorkflow) {
				addClosedDrainStep(t, w.store, w.root.ID, w.launch.ID, "0")
				addClosedDrainStep(t, w.store, w.root.ID, w.launch.ID, "2")
			},
			wantDone: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.seed(t)
			tc.drains(t, w)
			_, done, err := workflowInputCompleteIn(w.store, w.publish, nil)
			if err != nil {
				t.Fatalf("workflowInputDone(%s): %v", w.publish.ID, err)
			}
			if done != tc.wantDone {
				t.Fatalf("workflowInputDone(%s) complete = %t, want %t", w.publish.ID, done, tc.wantDone)
			}
		})
	}
}

// drainListFailingStore fails the List that looks up a root's drain steps and
// serves every other read from the wrapped store.
type drainListFailingStore struct {
	beads.Store
}

func (s drainListFailingStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	if _, ok := q.Metadata[beadmeta.DrainParentConvoyIDMetadataKey]; ok {
		return nil, errors.New("drain lookup unavailable")
	}
	return s.Store.List(q)
}

// TestWorkflowInputDoneDrainLookupErrorKeepsTheCandidate: a failed drain-step
// lookup leaves the verdict pending with the error, and the claim keeps the
// candidate instead of retiring its workflow.
func TestWorkflowInputDoneDrainLookupErrorKeepsTheCandidate(t *testing.T) {
	w := seedRepointedWorkflow(t)
	store := drainListFailingStore{Store: w.store}

	verdict, err := workflowInputDone(context.Background(), beadstest.Work(store), w.publish, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "drain lookup unavailable") {
		t.Fatalf("workflowInputDone(publish) err = %v, want the drain lookup failure", err)
	}
	if verdict.State != workflowInputPending {
		t.Fatalf("workflowInputDone(publish) state = %v, want pending on a failed drain lookup", verdict.State)
	}

	retired := false
	ops := hookClaimOps{
		InputVerdict: func(ctx context.Context, _ string, _ []string, candidate beads.Bead, ids []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputDone(ctx, beadstest.Work(store), candidate, ids, prove)
		},
		RetireWorkflow: func(context.Context, string, []string, workflowInputVerdict) error {
			retired = true
			return nil
		},
	}
	var stderr bytes.Buffer
	if hookRetireIfInputSettled(w.publish, hookClaimOptions{}, ops, "/work", &stderr) {
		t.Fatalf("hookRetireIfInputSettled(%s) dropped the candidate on a failed drain lookup (stderr=%q)", w.publish.ID, stderr.String())
	}
	if retired {
		t.Fatalf("workflow %s retired on a failed drain lookup", w.root.ID)
	}
	if !strings.Contains(stderr.String(), "drain lookup unavailable") {
		t.Errorf("stderr = %q, want the drain lookup failure reported", stderr.String())
	}
}

// TestWorkflowInputDoneCompleteWhenNoOwnDrainRecordedTheConvoy is the
// unchanged retirement shape (#6475): input members all terminal and no
// drain of this root ever fanned the convoy out. The workflow really has
// nothing left to wait on, so the input is complete and the claim retires it
// as skipped; the drain-record rule must not widen into this case.
func TestWorkflowInputDoneCompleteWhenNoOwnDrainRecordedTheConvoy(t *testing.T) {
	w := seedLaunchDrainedWorkflow(t)

	rootID, done, err := workflowInputCompleteIn(w.store, w.publish, nil)
	if err != nil {
		t.Fatalf("workflowInputDone(%s): %v", w.publish.ID, err)
	}
	if !done || rootID != w.root.ID {
		t.Fatalf("workflowInputDone(%s) = done=%v rootID=%q; terminal input no drain of this root recorded stays complete, want done=true rootID=%q", w.publish.ID, done, rootID, w.root.ID)
	}
}
