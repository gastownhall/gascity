package main

import (
	"bytes"
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
)

// retireOverStore runs claim-time input retirement for candidate with the
// verdict and retirement read from and written to the one store, and returns
// the candidates it kept plus what it logged.
func retireOverStore(store beads.Store, candidate beads.Bead) ([]beads.Bead, string) {
	ops := hookClaimOps{
		InputVerdict: func(ctx context.Context, _ string, _ []string, b beads.Bead, ids []string, prove workflowInputAbsenceProver) (workflowInputVerdict, error) {
			return workflowInputDone(ctx, beadstest.Work(store), b, ids, prove)
		},
		RetireWorkflow: func(_ context.Context, _ string, _ []string, verdict workflowInputVerdict) error {
			return skipDoneWorkflow(store, verdict.RootID)
		},
	}
	opts := hookClaimOptions{Assignee: "worker-1", RouteTargets: []string{"rig/worker"}}
	var stderr bytes.Buffer
	kept := retireDoneWorkflowCandidates([]beads.Bead{candidate}, opts, ops, "/rig", &stderr)
	return kept, stderr.String()
}

// stampInputLifecycle records lifecycle on id and returns the bead re-read.
func stampInputLifecycle(t *testing.T, store beads.Store, id, lifecycle string) beads.Bead {
	t.Helper()
	if err := store.SetMetadata(id, beadmeta.InputLifecycleMetadataKey, lifecycle); err != nil {
		t.Fatalf("stamp %s on %s: %v", beadmeta.InputLifecycleMetadataKey, id, err)
	}
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("get %s: %v", id, err)
	}
	return got
}

func assertStillOpen(t *testing.T, store beads.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("get %s: %v", id, err)
		}
		if got.Status == "closed" {
			t.Errorf("%s status=closed outcome=%q, want it open", id, got.Metadata[beadmeta.OutcomeMetadataKey])
		}
	}
}

func assertKept(t *testing.T, kept []beads.Bead, id, stderr string) {
	t.Helper()
	if len(kept) != 1 || kept[0].ID != id {
		t.Fatalf("kept = %v, want candidate %s (stderr=%q)", kept, id, stderr)
	}
}

// TestHookClaimKeepsGraphOwnedTailAfterInputSettles: a workflow whose root
// declares graph-owned input keeps its remaining steps claimable after its own
// settlement step closes (or hands off) the input; claim-time retirement does
// not close the root or the step.
func TestHookClaimKeepsGraphOwnedTailAfterInputSettles(t *testing.T) {
	for _, memberStatus := range []string{"closed", "handed_off"} {
		t.Run(memberStatus, func(t *testing.T) {
			store, root, step := seedDoneWorkflow(t, memberStatus)
			stampInputLifecycle(t, store, root.ID, beadmeta.InputLifecycleGraph)

			kept, stderr := retireOverStore(store, step)

			assertKept(t, kept, step.ID, stderr)
			assertStillOpen(t, store, root.ID, step.ID)
		})
	}
}

// TestHookClaimRetiresExternalInputWorkflow pins the default lifecycle: a
// workflow root that declares no input lifecycle, or declares it external,
// still retires at claim time once its input is terminal or handed off to
// another lane — the root and its open step close as skipped and the
// candidate is not handed out.
func TestHookClaimRetiresExternalInputWorkflow(t *testing.T) {
	for _, lifecycle := range []string{"", beadmeta.InputLifecycleExternal} {
		for _, memberStatus := range []string{"closed", "handed_off"} {
			name := "undeclared/" + memberStatus
			if lifecycle != "" {
				name = lifecycle + "/" + memberStatus
			}
			t.Run(name, func(t *testing.T) {
				store, root, step := seedDoneWorkflow(t, memberStatus)
				if lifecycle != "" {
					stampInputLifecycle(t, store, root.ID, lifecycle)
				}

				kept, stderr := retireOverStore(store, step)

				if len(kept) != 0 {
					t.Fatalf("kept = %v, want the step retired (stderr=%q)", kept, stderr)
				}
				for _, id := range []string{root.ID, step.ID} {
					got, err := store.Get(id)
					if err != nil {
						t.Fatalf("get %s: %v", id, err)
					}
					if got.Status != "closed" || got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
						t.Errorf("%s status=%q outcome=%q, want closed/%s", id, got.Status, got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
					}
				}
			})
		}
	}
}
