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
