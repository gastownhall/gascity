package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/convoy"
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

// TestHookClaimInputLifecycleRootGovernsStepCopiesSingleStore: a step that
// names a non-self root may carry copies of the workflow's stamps — the input
// convoy id, even a lifecycle value. The root's policy and the root's convoy
// decide the verdict, and a retirement closes that root.
func TestHookClaimInputLifecycleRootGovernsStepCopiesSingleStore(t *testing.T) {
	for _, tc := range []struct {
		name         string
		rootPolicy   string // stamped on the authoritative root
		stepPolicy   string // copied onto the step
		rootInput    string // status of the work the root's convoy tracks
		stepOwnInput bool   // the step copies a different, terminal convoy
		wantKept     bool
	}{
		{name: "graph root wins over an external copy on the step", rootPolicy: beadmeta.InputLifecycleGraph, stepPolicy: beadmeta.InputLifecycleExternal, rootInput: "closed", wantKept: true},
		{name: "external root ignores a graph copy on the step", rootPolicy: beadmeta.InputLifecycleExternal, stepPolicy: beadmeta.InputLifecycleGraph, rootInput: "closed"},
		{name: "unstamped root ignores a graph copy on the step", stepPolicy: beadmeta.InputLifecycleGraph, rootInput: "closed"},
		{name: "root's open input wins over a terminal convoy copied on the step", rootInput: "open", stepOwnInput: true, wantKept: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, root, step := seedDoneWorkflow(t, tc.rootInput)
			if tc.rootPolicy != "" {
				stampInputLifecycle(t, store, root.ID, tc.rootPolicy)
			}
			convoyCopy := root.Metadata[beadmeta.InputConvoyIDMetadataKey]
			if tc.stepOwnInput {
				convoyCopy = terminalInputConvoy(t, store)
			}
			if err := store.SetMetadata(step.ID, beadmeta.InputConvoyIDMetadataKey, convoyCopy); err != nil {
				t.Fatalf("copy the input convoy onto the step: %v", err)
			}
			if tc.stepPolicy != "" {
				stampInputLifecycle(t, store, step.ID, tc.stepPolicy)
			}
			step, err := store.Get(step.ID)
			if err != nil {
				t.Fatalf("get step: %v", err)
			}

			kept, stderr := retireOverStore(store, step)

			if tc.wantKept {
				assertKept(t, kept, step.ID, stderr)
				assertStillOpen(t, store, root.ID, step.ID)
				return
			}
			if len(kept) != 0 {
				t.Fatalf("kept = %v, want retired: the root, not the step copy, owns the policy (stderr=%q)", kept, stderr)
			}
			if !strings.Contains(stderr, "workflow "+root.ID+" ") {
				t.Errorf("retirement log %q does not name root %s", stderr, root.ID)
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

// terminalInputConvoy creates in store a convoy tracking one closed bead and
// returns the convoy's id.
func terminalInputConvoy(t *testing.T, store beads.Store) string {
	t.Helper()
	work, err := store.Create(beads.Bead{Title: "other work"})
	if err != nil {
		t.Fatalf("create other work: %v", err)
	}
	if err := store.Close(work.ID); err != nil {
		t.Fatalf("close other work: %v", err)
	}
	conv, err := store.Create(beads.Bead{Title: "other convoy", Type: "convoy"})
	if err != nil {
		t.Fatalf("create other convoy: %v", err)
	}
	if err := convoy.TrackItemIn(convoy.MemberClasses{Convoy: beadstest.Work(store)}, conv.ID, work.ID); err != nil {
		t.Fatalf("track other work: %v", err)
	}
	return conv.ID
}

// TestClassRoutedHookInputLifecyclePolicyComesFromTheAuthoritativeRoot is the
// split-store side: the root lives in the binding, its input convoy in the
// work store, and the step in the binding carries copies of the convoy id and
// a lifecycle value. The binding root alone decides, and a retirement closes
// that root and its open steps in the binding.
func TestClassRoutedHookInputLifecyclePolicyComesFromTheAuthoritativeRoot(t *testing.T) {
	for _, tc := range []struct {
		name       string
		rootPolicy string // stamped on the authoritative root
		stepPolicy string // copied onto the step bead
		wantKept   bool
	}{
		{name: "graph root wins over an external copy on the step", rootPolicy: beadmeta.InputLifecycleGraph, stepPolicy: beadmeta.InputLifecycleExternal, wantKept: true},
		{name: "external root ignores a graph copy on the step", rootPolicy: beadmeta.InputLifecycleExternal, stepPolicy: beadmeta.InputLifecycleGraph},
		{name: "unstamped root ignores a graph copy on the step", stepPolicy: beadmeta.InputLifecycleGraph},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDoneWorkflowSplitFixture(t, true)
			if tc.rootPolicy != "" {
				stampInputLifecycle(t, f.binding, f.root.ID, tc.rootPolicy)
			}
			step, err := f.binding.Create(beads.Bead{Title: "policy-copied step", Type: "task", Metadata: map[string]string{
				beadmeta.RootBeadIDMetadataKey:     f.root.ID,
				beadmeta.InputConvoyIDMetadataKey:  f.convoyID,
				beadmeta.InputLifecycleMetadataKey: tc.stepPolicy,
				beadmeta.RoutedToMetadataKey:       "worker",
			}})
			if err != nil {
				t.Fatal(err)
			}
			ops := classRoutedHookClaimOps(f.baseOps(t), f.route)

			kept, stderr := f.retire(t, ops, step)

			if tc.wantKept {
				assertKept(t, kept, step.ID, stderr)
				f.assertOpen(t, f.root.ID, f.step.ID, step.ID)
				return
			}
			if len(kept) != 0 {
				t.Fatalf("kept = %v, want retired: the root, not the step copy, owns the policy (stderr=%q)", kept, stderr)
			}
			f.assertSkipped(t, f.root.ID, f.step.ID, step.ID)
		})
	}
}

// TestHookClaimKeepsCandidateOnUnknownInputLifecycle: a root whose stored
// gc.input_lifecycle is not a known value fails closed for retirement — a
// typo never retires real work. The check errors naming the root and the
// value, the graph stays open, and the otherwise eligible candidate is kept.
func TestHookClaimKeepsCandidateOnUnknownInputLifecycle(t *testing.T) {
	store, root, step := seedDoneWorkflow(t, "closed")
	stampInputLifecycle(t, store, root.ID, "bogus")

	kept, stderr := retireOverStore(store, step)

	assertKept(t, kept, step.ID, stderr)
	assertStillOpen(t, store, root.ID, step.ID)
	for _, want := range []string{root.ID, `"bogus"`, beadmeta.InputLifecycleMetadataKey} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr %q does not contain %q", stderr, want)
		}
	}
}
