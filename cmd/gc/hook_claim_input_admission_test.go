package main

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/readywork"
)

// heldInputWorkflow is a native workflow whose input convoy tracks one member
// that carries a dispatch hold, in one store.
type heldInputWorkflow struct {
	store  *beads.MemStore
	root   beads.Bead
	member beads.Bead
}

// newHeldInputWorkflow pours a workflow root (in progress, as a running
// graph.v2 root is) whose input member carries the external hold label.
func newHeldInputWorkflow(t *testing.T) heldInputWorkflow {
	t.Helper()
	return newHeldInputWorkflowIn(t, beads.NewMemStore())
}

// newHeldInputWorkflowIn pours newHeldInputWorkflow's workflow into store.
func newHeldInputWorkflowIn(t *testing.T, store *beads.MemStore) heldInputWorkflow {
	t.Helper()
	member, err := store.Create(beads.Bead{Title: "input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
	if err != nil {
		t.Fatalf("create input member: %v", err)
	}
	conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create convoy: %v", err)
	}
	if err := store.DepAdd(conv.ID, member.ID, "tracks"); err != nil {
		t.Fatalf("track input: %v", err)
	}
	root, err := store.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: map[string]string{
		beadmeta.KindMetadataKey:          beadmeta.KindWorkflow,
		beadmeta.InputConvoyIDMetadataKey: conv.ID,
	}})
	if err != nil {
		t.Fatalf("create root: %v", err)
	}
	inProgress := "in_progress"
	if err := store.Update(root.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("start root: %v", err)
	}
	return heldInputWorkflow{store: store, root: root, member: member}
}

// step creates one step of the workflow, routed to worker, with status and
// assignee as given.
func (w heldInputWorkflow) step(t *testing.T, status, assignee string) beads.Bead {
	t.Helper()
	b, err := w.store.Create(beads.Bead{Title: "graph-step", Type: "task", Assignee: assignee, Metadata: map[string]string{
		beadmeta.RootBeadIDMetadataKey: w.root.ID,
		beadmeta.RoutedToMetadataKey:   "worker",
	}})
	if err != nil {
		t.Fatalf("create step: %v", err)
	}
	if status != "open" {
		if err := w.store.Update(b.ID, beads.UpdateOpts{Status: &status}); err != nil {
			t.Fatalf("set step status: %v", err)
		}
	}
	got, err := w.store.Get(b.ID)
	if err != nil {
		t.Fatalf("read step: %v", err)
	}
	return got
}

// plain creates an admissible candidate outside any workflow.
func (w heldInputWorkflow) plain(t *testing.T, assignee string) beads.Bead {
	t.Helper()
	b, err := w.store.Create(beads.Bead{Title: "plain", Type: "task", Assignee: assignee, Metadata: map[string]string{
		beadmeta.RoutedToMetadataKey: "worker",
	}})
	if err != nil {
		t.Fatalf("create plain: %v", err)
	}
	return b
}

// hookOps drives gc hook --claim over w.store with candidates as the work
// query's answer, recording every bead Claim is called for.
func (w heldInputWorkflow) hookOps(t *testing.T, candidates []beads.Bead, claimed *[]string) hookClaimOps {
	t.Helper()
	output, err := json.Marshal(candidates)
	if err != nil {
		t.Fatalf("marshal candidates: %v", err)
	}
	return hookClaimOps{
		Runner: func(string, string) (string, error) { return string(output), nil },
		Claim: func(_ context.Context, _ string, _ []string, beadID, assignee string) (beads.Bead, bool, error) {
			*claimed = append(*claimed, beadID)
			return beads.Bead{ID: beadID, Assignee: assignee, Status: "in_progress"}, true, nil
		},
		InputVerdict: func(_ context.Context, _ string, _ []string, candidate beads.Bead, _ []string, _ workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputVerdict{RootID: workflowRootIDForInputCheck(candidate)}, nil
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			t.Fatalf("unexpected retirement of %s", verdict.RootID)
			return nil
		},
		WorkflowStore: func(context.Context, string, []string, string, string) beads.Store { return w.store },
		InputLegs: func(context.Context, string, []string) []readywork.Leg {
			return []readywork.Leg{{Label: "work", Store: w.store}}
		},
		ListContinuation: func(context.Context, string, []string, string, string) ([]beads.Bead, error) {
			return nil, nil
		},
		AssignContinuation: func(context.Context, string, []string, string, string) error { return nil },
		ResolveWorkBranch:  func(hookClaimWorkTree) string { return "" },
		StampWorkMeta: func(context.Context, string, []string, string, string, map[string]string) error {
			return nil
		},
		PublishRunMap:     noopPublishRunMap,
		StampSessionClaim: noopStampSessionClaim,
	}
}

// TestHookClaimSkipsAHeldInputStepAndClaimsTheNextCandidate pins AC-5: in both
// claim tiers a step whose workflow input is held is never handed to Claim,
// stderr names its root, member and reason, and the admissible candidate
// behind it is claimed; an in_progress bead the seat already holds under a
// held input is still adopted.
func TestHookClaimSkipsAHeldInputStepAndClaimsTheNextCandidate(t *testing.T) {
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true}
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "ready assignment", assignee: "worker-1"},
		{name: "routed eligible", assignee: ""},
	} {
		t.Run(tier.name, func(t *testing.T) {
			w := newHeldInputWorkflow(t)
			held := w.step(t, "open", tier.assignee)
			plain := w.plain(t, tier.assignee)
			var claimed []string
			var stdout, stderr bytes.Buffer
			code := doHookClaim("query", "/rig", opts, w.hookOps(t, []beads.Bead{held, plain}, &claimed), &stdout, &stderr)
			if code != 0 {
				t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
			}
			if !slices.Equal(claimed, []string{plain.ID}) {
				t.Fatalf("Claim called for %v, want only the admissible %s (held-input step %s)", claimed, plain.ID, held.ID)
			}
			for _, want := range []string{held.ID, w.root.ID, w.member.ID, string(readywork.InputHoldDispatch)} {
				if !strings.Contains(stderr.String(), want) {
					t.Fatalf("stderr = %q, want the skip to name %q", stderr.String(), want)
				}
			}
		})
	}
	t.Run("adoption", func(t *testing.T) {
		w := newHeldInputWorkflow(t)
		held := w.step(t, "in_progress", "worker-1")
		var claimed []string
		var stdout, stderr bytes.Buffer
		code := doHookClaim("query", "/rig", opts, w.hookOps(t, []beads.Bead{held}, &claimed), &stdout, &stderr)
		if code != 0 {
			t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "existing_assignment") || !strings.Contains(stdout.String(), held.ID) {
			t.Fatalf("stdout = %q, want %s adopted as the existing assignment", stdout.String(), held.ID)
		}
		if len(claimed) != 0 {
			t.Fatalf("Claim called for %v on the adoption path", claimed)
		}
	})
}

// admitEveryWorkflowInput is an InputLegs seam that opens no store, so every
// workflow input reads absent and is admitted, for a test whose candidates
// name workflow roots no store it drives holds.
func admitEveryWorkflowInput(context.Context, string, []string) []readywork.Leg {
	return nil
}

// TestHookClaimReportsAnInputAdmissionReadErrorNotNoWork pins AC-11's hook
// half: in both claim tiers a candidate whose workflow input cannot be read is
// never handed to Claim, and the command reports claims_errored rather than a
// silent no_work drain.
func TestHookClaimReportsAnInputAdmissionReadErrorNotNoWork(t *testing.T) {
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true}
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "ready assignment", assignee: "worker-1"},
		{name: "routed eligible", assignee: ""},
	} {
		t.Run(tier.name, func(t *testing.T) {
			w := newHeldInputWorkflow(t)
			step := w.step(t, "open", tier.assignee)
			var claimed []string
			ops := w.hookOps(t, []beads.Bead{step}, &claimed)
			down := true
			ops.InputLegs = func(context.Context, string, []string) []readywork.Leg {
				return []readywork.Leg{{Label: "work", Store: getFailingStore{Store: w.store, fail: &down}}}
			}
			var stdout, stderr bytes.Buffer
			doHookClaim("query", "/rig", opts, ops, &stdout, &stderr)
			if len(claimed) != 0 {
				t.Fatalf("Claim called for %v, want none for the unjudgeable step %s", claimed, step.ID)
			}
			if !strings.Contains(stdout.String(), hookClaimReasonClaimsErrored) || strings.Contains(stdout.String(), hookClaimReasonNoWork) {
				t.Fatalf("stdout = %q, want %s and never %s (stderr=%q)", stdout.String(), hookClaimReasonClaimsErrored, hookClaimReasonNoWork, stderr.String())
			}
		})
	}
}

// TestHookClaimClaimsAStepWhoseInputIsOpenOrInProgress pins AC-6 at the hook:
// an input member in_progress and assigned to the claiming seat, with no
// hold, admits the step, which is claimed in both tiers.
func TestHookClaimClaimsAStepWhoseInputIsOpenOrInProgress(t *testing.T) {
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"worker"}, JSON: true}
	for _, tier := range []struct {
		name     string
		assignee string
	}{
		{name: "ready assignment", assignee: "worker-1"},
		{name: "routed eligible", assignee: ""},
	} {
		t.Run(tier.name, func(t *testing.T) {
			w := newHeldInputWorkflow(t)
			inProgress, seat := "in_progress", "worker-1"
			if err := w.store.Update(w.member.ID, beads.UpdateOpts{Status: &inProgress, Assignee: &seat, RemoveLabels: []string{beadmeta.HoldExternalLabel}}); err != nil {
				t.Fatalf("start the input on the seat: %v", err)
			}
			step := w.step(t, "open", tier.assignee)
			var claimed []string
			var stdout, stderr bytes.Buffer
			if code := doHookClaim("query", "/rig", opts, w.hookOps(t, []beads.Bead{step}, &claimed), &stdout, &stderr); code != 0 {
				t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
			}
			if !slices.Equal(claimed, []string{step.ID}) {
				t.Fatalf("Claim called for %v, want the admissible step %s (stderr=%q)", claimed, step.ID, stderr.String())
			}
		})
	}
}

// TestHookClaimRetiresASettledInputWorkflowBeforeAdmission pins AC-12: a
// workflow whose input is settled — every tracked member closed, or its input
// convoy purged from every store — is retired by the done-check before the
// input gate judges the step, even when a member carries a hold label. The
// complete input closes the root and open steps skipped, the purged one fails
// them hard, the finished step keeps its outcome, nothing is claimed and the
// hook drains no_work, as at base.
func TestHookClaimRetiresASettledInputWorkflowBeforeAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		seed   func(t *testing.T, store beads.Store) string
		assert func(t *testing.T, store beads.Store, w purgedInputWorkflow, stderr string)
	}{{
		name: "complete input",
		seed: func(t *testing.T, store beads.Store) string {
			member, err := store.Create(beads.Bead{Title: "held input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
			if err != nil {
				t.Fatalf("create member: %v", err)
			}
			if _, err := store.CloseAll([]string{member.ID}, nil); err != nil {
				t.Fatalf("close member: %v", err)
			}
			conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
			if err != nil {
				t.Fatalf("create convoy: %v", err)
			}
			if err := store.DepAdd(conv.ID, member.ID, "tracks"); err != nil {
				t.Fatalf("track member: %v", err)
			}
			return conv.ID
		},
		assert: func(t *testing.T, store beads.Store, w purgedInputWorkflow, stderr string) {
			for _, id := range []string{w.root.ID, w.open.ID, w.active.ID} {
				got, err := store.Get(id)
				if err != nil {
					t.Fatalf("get %s: %v", id, err)
				}
				if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
					t.Errorf("%s status=%q gc.outcome=%q, want closed skipped", id, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey])
				}
			}
			if !strings.Contains(stderr, "input convoy work is already terminal") {
				t.Errorf("stderr = %q, want the complete-input skip", stderr)
			}
		},
	}, {
		name: "purged input",
		seed: func(t *testing.T, store beads.Store) string {
			member, err := store.Create(beads.Bead{Title: "held input", Type: "task", Labels: []string{beadmeta.HoldExternalLabel}})
			if err != nil {
				t.Fatalf("create member: %v", err)
			}
			conv, err := store.Create(beads.Bead{Title: "input convoy", Type: "convoy"})
			if err != nil {
				t.Fatalf("create convoy: %v", err)
			}
			if err := store.DepAdd(conv.ID, member.ID, "tracks"); err != nil {
				t.Fatalf("track member: %v", err)
			}
			if err := store.Delete(conv.ID); err != nil {
				t.Fatalf("purge convoy: %v", err)
			}
			return conv.ID
		},
		assert: func(t *testing.T, store beads.Store, w purgedInputWorkflow, stderr string) {
			assertPurgeRetired(t, store, w.root.ID, w.open.ID, w.active.ID)
			if !strings.Contains(stderr, "no longer exists in any store") {
				t.Errorf("stderr = %q, want the purged-input failure", stderr)
			}
		},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir, cfg := purgeProofCity(t, "")
			store := openPurgeProofStore(t, cityDir)
			w := seedPurgedInputWorkflow(t, store, tc.seed(t, store))
			ops, claimed := purgeClaimOps(t, cityDir, cfg, store, []beads.Bead{w.open})

			var stdout, stderr bytes.Buffer
			code := doHookClaim("query", cityDir, hookClaimOptions{
				Assignee:           "worker-1",
				IdentityCandidates: []string{"worker-1"},
				RouteTargets:       []string{"worker"},
				DrainAck:           true,
				JSON:               true,
			}, ops, &stdout, &stderr)

			if code != 0 {
				t.Fatalf("doHookClaim = %d, want 0 (stderr=%q)", code, stderr.String())
			}
			if len(*claimed) != 0 {
				t.Fatalf("claimed %v; the workflow's input is settled", *claimed)
			}
			if !strings.Contains(stdout.String(), `"reason":"no_work"`) {
				t.Fatalf("stdout = %q, want no_work drain", stdout.String())
			}
			if strings.Contains(stderr.String(), "not claiming") {
				t.Fatalf("stderr = %q: the input gate judged a step the done-check retires", stderr.String())
			}
			tc.assert(t, store, w, stderr.String())
			assertFinishedOutcomeKept(t, store, w.finished.ID)
		})
	}
}
