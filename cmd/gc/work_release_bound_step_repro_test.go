package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// Repro for ga-ll6s8s / city-8ym: a molecule step bead must never detach to
// the shared pool when its owning seat dies. The approved design (C2) names
// the binding a formula's declared continuation pin — gc.continuation_group
// with gc.session_affinity=require, carried by the step — rather than
// ancestry alone, so this repro seeds the incident's step shape
// (gc.root_bead_id + gc.step_ref under a mol-polecat-work root) WITH the
// declared pin the design binds by, and asserts the step stays on its seat
// on every release path. An unpinned step of the same root is released.
func TestReleaseListedKeepsABoundWorkflowStepOnEveryPath(t *testing.T) {
	for _, path := range everyReleasePath() {
		t.Run(path.name, func(t *testing.T) {
			store := beads.NewMemStore()
			root, err := store.Create(beads.Bead{Title: "molecule root", Type: "task", Ref: "mol-polecat-work"})
			if err != nil {
				t.Fatal(err)
			}
			status := workStatusForPath(path.why)
			step := createWork(t, store, status, "worker-dead", map[string]string{
				beadmeta.RoutedToMetadataKey:          "worker",
				beadmeta.RootBeadIDMetadataKey:        root.ID,
				beadmeta.StepRefMetadataKey:           "mol-polecat-work.self-review",
				beadmeta.ContinuationGroupMetadataKey: "main",
				beadmeta.SessionAffinityMetadataKey:   "require",
			})
			out := releaseListed([]seatWorkHit{{store: store, bead: step}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})
			got, err := store.Get(step.ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(out.Released) != 0 || got.Assignee != "worker-dead" {
				t.Fatalf("released=%d status=%q assignee=%q, want the bound step kept on its seat", len(out.Released), got.Status, got.Assignee)
			}
		})
	}
}
