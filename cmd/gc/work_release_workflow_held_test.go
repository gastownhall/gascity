package main

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// workflowHeldPoolCfg is a city whose "worker" agent runs generic ephemeral
// (pool) sessions.
func workflowHeldPoolCfg() *config.City {
	return &config.City{Agents: []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(4)}}}
}

// workflowHeldClaim creates an in_progress pool-routed work claim held by a
// dead assignee, with extra metadata, and returns it as read back.
func workflowHeldClaim(t *testing.T, store beads.Store, extra map[string]string) beads.Bead {
	t.Helper()
	meta := map[string]string{beadmeta.RoutedToMetadataKey: "worker", "gc.session_affinity": "worker-dead"}
	for k, v := range extra {
		meta[k] = v
	}
	work, err := store.Create(beads.Bead{Title: "work", Assignee: "worker-dead", Metadata: meta})
	if err != nil {
		t.Fatalf("Create work: %v", err)
	}
	if err := store.Update(work.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatalf("Set work in_progress: %v", err)
	}
	work, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("Reload work: %v", err)
	}
	return work
}

// workflowHeldRoot creates an open graph.v2 workflow root in store with meta.
func workflowHeldRoot(t *testing.T, store beads.Store, meta map[string]string) beads.Bead {
	t.Helper()
	m := map[string]string{
		beadmeta.KindMetadataKey:            beadmeta.KindWorkflow,
		beadmeta.FormulaContractMetadataKey: beadmeta.FormulaContractGraphV2,
		beadmeta.FormulaNameMetadataKey:     "mol-work",
	}
	for k, v := range meta {
		m[k] = v
	}
	root, err := store.Create(beads.Bead{Title: "workflow", Type: "task", Metadata: m})
	if err != nil {
		t.Fatalf("Create root: %v", err)
	}
	return root
}

func requireClaimUnchanged(t *testing.T, store beads.Store, want beads.Bead) {
	t.Helper()
	got, err := store.Get(want.ID)
	if err != nil {
		t.Fatalf("Get %s: %v", want.ID, err)
	}
	if got.Status != want.Status || got.Assignee != want.Assignee || got.Metadata["gc.session_affinity"] != want.Metadata["gc.session_affinity"] {
		t.Fatalf("claim %s = status %q assignee %q affinity %q, want unchanged %q/%q/%q", want.ID,
			got.Status, got.Assignee, got.Metadata["gc.session_affinity"],
			want.Status, want.Assignee, want.Metadata["gc.session_affinity"])
	}
}

func requireReleasedClaim(t *testing.T, store beads.Store, id string) {
	t.Helper()
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get %s: %v", id, err)
	}
	if got.Status != "open" || got.Assignee != "" {
		t.Fatalf("claim %s = status %q assignee %q, want released open/unassigned", id, got.Status, got.Assignee)
	}
}

// workflowHeldDepListFailStore fails every dependency read: a tracking-convoy probe
// cannot complete.
type workflowHeldDepListFailStore struct{ beads.Store }

func (s workflowHeldDepListFailStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, errors.New("dep list unavailable")
}

func TestReleaseClaimsKeepsWorkflowHeld(t *testing.T) {
	cases := []struct {
		name string
		// attach attaches a live root to the claim and returns its ID; the
		// claim is created with the metadata it returns first.
		attach func(t *testing.T, work, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string)
	}{
		{
			name: "workflow_id stamp, between steps",
			attach: func(t *testing.T, _, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				root := workflowHeldRoot(t, graph, nil)
				return claim(map[string]string{"workflow_id": root.ID}), root.ID
			},
		},
		{
			name: "source bead edge",
			attach: func(t *testing.T, _, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				w := claim(nil)
				root := workflowHeldRoot(t, graph, map[string]string{beadmeta.SourceBeadIDMetadataKey: w.ID})
				return w, root.ID
			},
		},
		{
			name: "convoy-first synthetic input convoy",
			attach: func(t *testing.T, work, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				w := claim(nil)
				convoy, err := work.Create(beads.Bead{Title: "input", Type: "convoy", Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"}})
				if err != nil {
					t.Fatalf("Create convoy: %v", err)
				}
				if err := work.DepAdd(convoy.ID, w.ID, "tracks"); err != nil {
					t.Fatalf("DepAdd tracks: %v", err)
				}
				root := workflowHeldRoot(t, graph, map[string]string{beadmeta.InputConvoyIDMetadataKey: convoy.ID})
				return w, root.ID
			},
		},
	}
	for _, tc := range cases {
		for _, split := range []bool{false, true} {
			name := tc.name
			if split {
				name += " in a relocated graph store"
			}
			t.Run(name, func(t *testing.T) {
				work := beads.NewMemStore()
				graph := beads.Store(work)
				if split {
					graph = beads.NewMemStoreFrom(1000, nil, nil) // ids apart from the work store's
				}
				claim, rootID := tc.attach(t, work, graph, func(m map[string]string) beads.Bead { return workflowHeldClaim(t, work, m) })
				out := releaseListed([]seatWorkHit{{store: work, bead: claim}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{Graph: beads.GraphStore{Store: graph}})
				if len(out.Released) != 0 || len(out.Kept) != 1 {
					t.Fatalf("outcome released=%d kept=%d failed=%d (why %v), want the claim kept", len(out.Released), len(out.Kept), len(out.Failed), out.Why)
				}
				if why := out.Why[claim.ID]; !strings.HasPrefix(why, keptWorkflowHeld) || !strings.Contains(why, rootID) {
					t.Fatalf("Why = %q, want %s naming root %s", why, keptWorkflowHeld, rootID)
				}
				if !slices.Equal(out.Holders[claim.ID], []string{rootID}) {
					t.Fatalf("Holders = %v, want [%s]", out.Holders[claim.ID], rootID)
				}
				requireClaimUnchanged(t, work, claim)
			})
		}
	}
}

func TestReleaseClaimsWorkflowHeldEligibility(t *testing.T) {
	t.Run("closed root holds nothing", func(t *testing.T) {
		store := beads.NewMemStore()
		root := workflowHeldRoot(t, store, nil)
		if err := store.Close(root.ID); err != nil {
			t.Fatalf("Close root: %v", err)
		}
		claim := workflowHeldClaim(t, store, map[string]string{"workflow_id": root.ID})
		out := releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{})
		if len(out.Released) != 1 {
			t.Fatalf("released=%d why=%v, want the claim released", len(out.Released), out.Why)
		}
		requireReleasedClaim(t, store, claim.ID)
	})
	t.Run("workflow step is released past its own root", func(t *testing.T) {
		store := beads.NewMemStore()
		root := workflowHeldRoot(t, store, nil)
		step := workflowHeldClaim(t, store, map[string]string{beadmeta.RootBeadIDMetadataKey: root.ID})
		out := releaseListed([]seatWorkHit{{store: store, bead: step}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{})
		if len(out.Released) != 1 {
			t.Fatalf("released=%d why=%v, want the dead holder's step released", len(out.Released), out.Why)
		}
	})
	t.Run("claim routed to an agent with no generic sessions is not held", func(t *testing.T) {
		store := beads.NewMemStore()
		root := workflowHeldRoot(t, store, nil)
		claim := workflowHeldClaim(t, store, map[string]string{"workflow_id": root.ID})
		roots, err := workflowHeldRoots(claim, beads.WorkStore{Store: store}, &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(0)}}}, beads.GraphStore{})
		if err != nil || len(roots) != 0 {
			t.Fatalf("workflowHeldRoots = %v, %v; want none for a non-pool route", roots, err)
		}
	})
	t.Run("unreadable probe fails the release", func(t *testing.T) {
		mem := beads.NewMemStore()
		claim := workflowHeldClaim(t, mem, nil)
		store := workflowHeldDepListFailStore{Store: mem}
		out := releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{})
		if len(out.Released) != 0 || len(out.Failed) != 1 {
			t.Fatalf("released=%d failed=%d why=%v, want the release failed", len(out.Released), len(out.Failed), out.Why)
		}
		if why := out.Why[claim.ID]; !strings.Contains(why, "dep list unavailable") {
			t.Fatalf("Why = %q, want the probe error surfaced", why)
		}
		requireClaimUnchanged(t, mem, claim)
	})
}

// Issue #8707 ask 1: the dead-assignee sweep must not recycle a work bead out
// from under a live session that holds a step of the molecule attached to it.
func TestReleaseOrphanedPoolAssignmentsKeepsWorkHeldByLiveMoleculeStep(t *testing.T) {
	store := beads.NewMemStore()
	liveSession, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Status: "open",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name":         "worker-mc-live",
			"template":             "worker",
			poolManagedMetadataKey: boolMetadata(true),
		},
	})
	if err != nil {
		t.Fatalf("Create session bead: %v", err)
	}
	mol, err := store.Create(beads.Bead{Title: "mol-work", Type: "molecule", Status: "open"})
	if err != nil {
		t.Fatalf("Create molecule: %v", err)
	}
	step, err := store.Create(beads.Bead{
		Title:    "implement",
		ParentID: mol.ID,
		Assignee: liveSession.Metadata["session_name"],
		Metadata: map[string]string{"gc.routed_to": "worker"},
	})
	if err != nil {
		t.Fatalf("Create step: %v", err)
	}
	if err := store.Update(step.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatalf("Set step status: %v", err)
	}
	work, err := store.Create(beads.Bead{
		Title:    "work bead",
		Assignee: "worker-dead",
		Metadata: map[string]string{"gc.routed_to": "worker", "molecule_id": mol.ID},
	})
	if err != nil {
		t.Fatalf("Create work bead: %v", err)
	}
	if err := store.Update(work.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatalf("Set work status: %v", err)
	}
	work, err = store.Get(work.ID)
	if err != nil {
		t.Fatalf("Reload work bead: %v", err)
	}

	released := releaseOrphanedPoolAssignmentsFromBeads(store, workflowHeldPoolCfg(), "", nil, []beads.Bead{work}, []beads.Store{store}, nil, nil)
	got, err := store.Get(work.ID)
	if err != nil {
		t.Fatalf("Get work bead: %v", err)
	}
	if len(released) != 0 || got.Status != "in_progress" || got.Assignee != "worker-dead" {
		t.Fatalf("work bead %s recycled under live step-holder %s (step %s in_progress): released=%v status=%q assignee=%q; want kept in_progress",
			work.ID, liveSession.Metadata["session_name"], step.ID, released, got.Status, got.Assignee)
	}
}

func TestWorkflowHeldClaimReleasesAfterRootEnds(t *testing.T) {
	store := beads.NewMemStore()
	root := workflowHeldRoot(t, store, nil)
	claim := workflowHeldClaim(t, store, map[string]string{"workflow_id": root.ID})
	sweep := func() []releasedPoolAssignment {
		t.Helper()
		current, err := store.Get(claim.ID)
		if err != nil {
			t.Fatalf("Get claim: %v", err)
		}
		return releaseOrphanedPoolAssignmentsFromBeads(store, workflowHeldPoolCfg(), "", nil, []beads.Bead{current}, []beads.Store{store}, nil, nil)
	}

	if released := sweep(); len(released) != 0 {
		t.Fatalf("first sweep released %v under live root %s, want the claim kept", released, root.ID)
	}
	requireClaimUnchanged(t, store, claim)

	if err := store.Close(root.ID); err != nil {
		t.Fatalf("Close root: %v", err)
	}
	if released := sweep(); len(released) != 1 || released[0].ID != claim.ID {
		t.Fatalf("sweep after the root ended released %v, want %s", released, claim.ID)
	}
	requireReleasedClaim(t, store, claim.ID)
}
