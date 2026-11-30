package sling

import (
	"context"
	"errors"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// requireRetryKeepsOneRoot asserts a non-forced retry left exactly the first
// root live and either refused with a conflict naming it or reported it as an
// idempotent result.
func requireRetryKeepsOneRoot(t *testing.T, store beads.Store, firstRoot string, result SlingResult, err error) {
	t.Helper()
	if live := liveGraphV2Roots(t, store); len(live) != 1 || live[0].ID != firstRoot {
		t.Fatalf("live graph roots after retry = %+v, want only %s", live, firstRoot)
	}
	if err == nil {
		if result.WorkflowID != firstRoot {
			t.Fatalf("retry result WorkflowID = %q, want the existing root %s", result.WorkflowID, firstRoot)
		}
		return
	}
	var conflict *sourceworkflow.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("retry error = %v, want a ConflictError naming %s", err, firstRoot)
	}
	if len(conflict.WorkflowIDs) != 1 || conflict.WorkflowIDs[0] != firstRoot {
		t.Fatalf("conflict WorkflowIDs = %v, want [%s]", conflict.WorkflowIDs, firstRoot)
	}
}

// TestWorkflowAttachmentBatchDedupe pins #8707's dedupe half: a non-forced
// retry of the same formula against an input whose convoy-first root is still
// live never mints a second root, whether the input is one bead or a convoy.
func TestWorkflowAttachmentBatchDedupe(t *testing.T) {
	a := config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}

	t.Run("single bead", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: source.ID, OnFormula: "graph-work"}
		first, err := DoSling(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSling(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)
	})

	t.Run("convoy batch", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		convoy, err := deps.Store.Create(beads.Bead{Title: "convoy", Type: "convoy"})
		if err != nil {
			t.Fatal(err)
		}
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task"})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, convoy.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		opts := SlingOpts{Target: a, BeadOrFormula: convoy.ID, OnFormula: "graph-work"}
		first, err := DoSlingBatch(opts, deps, deps.Store)
		if err != nil || first.WorkflowID == "" {
			t.Fatalf("first DoSlingBatch = %+v, %v; want a launched root", first, err)
		}
		retry, err := DoSlingBatch(opts, deps, deps.Store)
		requireRetryKeepsOneRoot(t, deps.Store, first.WorkflowID, retry, err)

		// An independent input of the same formula still launches.
		other, err := deps.Store.Create(beads.Bead{Title: "independent", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		launched, err := DoSling(SlingOpts{Target: a, BeadOrFormula: other.ID, OnFormula: "graph-work"}, deps, deps.Store)
		if err != nil || launched.WorkflowID == "" || launched.WorkflowID == first.WorkflowID {
			t.Fatalf("independent DoSling = %+v, %v; want its own root", launched, err)
		}
	})

	t.Run("batch child with a convoy-first root", func(t *testing.T) {
		deps := graphV2ConvoyFirstSlingTestConfig(t)
		child, err := deps.Store.Create(beads.Bead{Title: "child", Type: "task", Status: "open"})
		if err != nil {
			t.Fatal(err)
		}
		synthetic, err := deps.Store.Create(beads.Bead{Title: "input", Type: "convoy", Metadata: map[string]string{"gc.synthetic": "true"}})
		if err != nil {
			t.Fatal(err)
		}
		if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: beadstest.Work(deps.Store)}, synthetic.ID, child.ID); err != nil {
			t.Fatal(err)
		}
		existing := trackedGraphV2Root(t, deps.Store, synthetic.ID, "graph-work", "open")
		opts := SlingOpts{Target: a, BeadOrFormula: child.ID, OnFormula: "graph-work"}
		retry, err := attachBatchFormula(context.Background(), opts, deps, child, a, "graph-work", "formula", "batch-on", true)
		requireRetryKeepsOneRoot(t, deps.Store, existing.ID, retry, err)
	})
}

// launchConvoyFirst launches graph-work on a fresh bead and returns the bead,
// the root and the root's synthetic input convoy.
func launchConvoyFirst(t *testing.T, deps SlingDeps) (beads.Bead, beads.Bead, string) {
	t.Helper()
	source, err := deps.Store.Create(beads.Bead{Title: "work", Type: "task", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work"}, deps, deps.Store)
	if err != nil || first.WorkflowID == "" {
		t.Fatalf("first DoSling = %+v, %v; want a launched root", first, err)
	}
	root, err := deps.Store.Get(first.WorkflowID)
	if err != nil {
		t.Fatal(err)
	}
	convoyID := root.Metadata["gc.input_convoy_id"]
	if convoyID == "" {
		t.Fatalf("root %s has no input convoy; want a convoy-first launch", root.ID)
	}
	return source, root, convoyID
}

// forceRelaunch re-slings graph-work on source with --force.
func forceRelaunch(deps SlingDeps, source beads.Bead) (SlingResult, error) {
	return DoSling(SlingOpts{Target: config.Agent{Name: "mayor", MaxActiveSessions: intPtr(1)}, BeadOrFormula: source.ID, OnFormula: "graph-work", Force: true}, deps, deps.Store)
}

// firstStep returns a non-root member of root's subtree.
func firstStep(t *testing.T, store beads.Store, rootID string) beads.Bead {
	t.Helper()
	members, err := store.ListByMetadata(map[string]string{"gc.root_bead_id": rootID}, 0, beads.WithBothTiers)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.ID != rootID && m.Status == "open" {
			return m
		}
	}
	t.Fatalf("root %s has no open step; members=%+v", rootID, members)
	return beads.Bead{}
}

func requireStatus(t *testing.T, store beads.Store, id, want string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != want {
		t.Fatalf("%s status = %q, want %q", id, got.Status, want)
	}
}

// TestWorkflowForceReplacement pins #8707's forced replacement: --force on a
// bead whose same-formula convoy-first root holds no step leaves exactly one
// live root, the replacement, and retires the superseded subtree and the
// synthetic input convoy its launch minted.
func TestWorkflowForceReplacement(t *testing.T) {
	deps := graphV2ConvoyFirstSlingTestConfig(t)
	source, old, oldConvoy := launchConvoyFirst(t, deps)
	step := firstStep(t, deps.Store, old.ID)

	replaced, err := forceRelaunch(deps, source)
	if err != nil || replaced.WorkflowID == "" || replaced.WorkflowID == old.ID {
		t.Fatalf("forced DoSling = %+v, %v; want a new root", replaced, err)
	}
	if live := liveGraphV2Roots(t, deps.Store); len(live) != 1 || live[0].ID != replaced.WorkflowID {
		t.Fatalf("live graph roots = %+v, want only the replacement %s", live, replaced.WorkflowID)
	}
	requireStatus(t, deps.Store, old.ID, "closed")
	requireStatus(t, deps.Store, step.ID, "closed")
	requireStatus(t, deps.Store, oldConvoy, "closed")
}
