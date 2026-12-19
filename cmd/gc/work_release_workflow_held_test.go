package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sling"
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

// requireClaimUnchanged requires the claim's status, assignee, affinity and
// gc.run_target to be want's.
func requireClaimUnchanged(t *testing.T, store beads.Store, want beads.Bead) {
	t.Helper()
	got, err := store.Get(want.ID)
	if err != nil {
		t.Fatalf("Get %s: %v", want.ID, err)
	}
	if got.Status != want.Status || got.Assignee != want.Assignee || got.Metadata["gc.session_affinity"] != want.Metadata["gc.session_affinity"] ||
		got.Metadata[beadmeta.RunTargetMetadataKey] != want.Metadata[beadmeta.RunTargetMetadataKey] {
		t.Fatalf("claim %s = status %q assignee %q affinity %q run_target %q, want unchanged %q/%q/%q/%q", want.ID,
			got.Status, got.Assignee, got.Metadata["gc.session_affinity"], got.Metadata[beadmeta.RunTargetMetadataKey],
			want.Status, want.Assignee, want.Metadata["gc.session_affinity"], want.Metadata[beadmeta.RunTargetMetadataKey])
	}
}

// withRunTarget is claim as a workflow-held keep leaves it once it stamped
// route as its gc.run_target (stampHeldInputRoute).
func withRunTarget(claim beads.Bead, route string) beads.Bead {
	stamped := claim
	stamped.Metadata = make(map[string]string, len(claim.Metadata)+1)
	for k, v := range claim.Metadata {
		stamped.Metadata[k] = v
	}
	stamped.Metadata[beadmeta.RunTargetMetadataKey] = route
	return stamped
}

// requireReleasedToRoute requires claim id released, carrying route as the
// gc.run_target route recovery carries into gc.routed_to (carriedPoolRoute).
func requireReleasedToRoute(t *testing.T, store beads.Store, id, route string) {
	t.Helper()
	requireReleasedClaim(t, store, id)
	got, err := store.Get(id)
	if err != nil {
		t.Fatalf("Get %s: %v", id, err)
	}
	if carried := carriedPoolRoute(got); carried != route {
		t.Fatalf("released claim %s carries route %q for route recovery (run_target %q, routed_to %q), want %q", id,
			carried, got.Metadata[beadmeta.RunTargetMetadataKey], got.Metadata[beadmeta.RoutedToMetadataKey], route)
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

// graphOf resolves graph as a release's graph binding.
func graphOf(graph beads.Store) func() beads.GraphStore {
	return func() beads.GraphStore { return beads.GraphStore{Store: graph} }
}

// takeover is the takeover marker every graph launch stamps on the bead it
// runs on (restampWorkBeadRouting): the launch stamp a probed claim carries
// when no molecule_id or workflow_id points at its root.
var takeover = map[string]string{beadmeta.ExecutionRoutedToMetadataKey: "worker"}

// workflowHeldDepListFailStore fails every dependency read: a tracking-convoy probe
// cannot complete.
type workflowHeldDepListFailStore struct{ beads.Store }

func (s workflowHeldDepListFailStore) DepList(string, string) ([]beads.Dep, error) {
	return nil, errors.New("dep list unavailable")
}

// workflowHeldDepListFailMemStore is workflowHeldDepListFailStore keeping the
// MemStore's conditional release, which a pool release needs to land.
type workflowHeldDepListFailMemStore struct{ *beads.MemStore }

func (s workflowHeldDepListFailMemStore) DepList(string, string) ([]beads.Dep, error) {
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
			name: "molecule_id stamp, a held v1 step",
			attach: func(t *testing.T, _, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				mol, err := graph.Create(beads.Bead{Title: "mol-work", Type: "molecule"})
				if err != nil {
					t.Fatalf("Create molecule: %v", err)
				}
				step, err := graph.Create(beads.Bead{Title: "implement", ParentID: mol.ID, Assignee: "worker-live", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: mol.ID}})
				if err != nil {
					t.Fatalf("Create step: %v", err)
				}
				if err := graph.Update(step.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
					t.Fatalf("Set step in_progress: %v", err)
				}
				return claim(map[string]string{beadmeta.MoleculeIDMetadataKey: mol.ID}), mol.ID
			},
		},
		{
			name: "source bead edge",
			attach: func(t *testing.T, _, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				w := claim(takeover)
				root := workflowHeldRoot(t, graph, map[string]string{beadmeta.SourceBeadIDMetadataKey: w.ID})
				return w, root.ID
			},
		},
		{
			name: "convoy-first synthetic input convoy",
			attach: func(t *testing.T, work, graph beads.Store, claim func(map[string]string) beads.Bead) (beads.Bead, string) {
				w := claim(takeover)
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
				out := releaseListed([]seatWorkHit{{store: work, bead: claim}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{Graph: graphOf(graph)})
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

// graphLaunchedClaim creates an in_progress claim held by a dead assignee in
// the shape a graph launch leaves the input it runs on: workflowHeldClaim's,
// then restampWorkBeadRouting's write, which stamps the takeover marker and
// clears gc.routed_to and gc.run_target.
func graphLaunchedClaim(t *testing.T, store beads.Store) beads.Bead {
	t.Helper()
	claim := workflowHeldClaim(t, store, map[string]string{beadmeta.RunTargetMetadataKey: "worker"})
	if err := store.SetMetadataBatch(claim.ID, map[string]string{
		beadmeta.ExecutionRoutedToMetadataKey: "worker",
		beadmeta.RoutedToMetadataKey:          "",
		beadmeta.RunTargetMetadataKey:         "",
	}); err != nil {
		t.Fatalf("Restamp claim: %v", err)
	}
	claim, err := store.Get(claim.ID)
	if err != nil {
		t.Fatalf("Reload claim: %v", err)
	}
	return claim
}

// releaseWhyNames names each release for a subtest.
var releaseWhyNames = map[releaseWhy]string{
	releaseKilledSeat:     "killed seat",
	releaseDrainAck:       "drain-ack",
	releaseCloseCascade:   "close cascade",
	releaseStrandedRepair: "stranded repair",
	releaseOrphan:         "orphan",
	releaseRetired:        "retired",
	releaseLadder:         "ladder",
	releaseStalled:        "stalled",
}

// carriedSeatReleases is every release that routes an unrouted claim to its
// seat's own route (releasePolicies: laneCarried and seatRoute), in order.
func carriedSeatReleases() []releaseWhy {
	var whys []releaseWhy
	for why, p := range releasePolicies {
		if p.lane == laneCarried && p.seatRoute {
			whys = append(whys, why)
		}
	}
	slices.Sort(whys)
	return whys
}

// graphLaunchedRoots attaches a live root to a graph-launched claim, by the
// shape of its launch: a root launched from the claim (gc.source_bead_id), or
// one on its synthetic input convoy (convoy-first). The convoy is created in
// work, the root in graph.
var graphLaunchedRoots = map[string]func(t *testing.T, work, graph beads.Store, claim beads.Bead) beads.Bead{
	"source-bead root": func(t *testing.T, _, graph beads.Store, claim beads.Bead) beads.Bead {
		return workflowHeldRoot(t, graph, map[string]string{beadmeta.SourceBeadIDMetadataKey: claim.ID})
	},
	"convoy-first root": func(t *testing.T, work, graph beads.Store, claim beads.Bead) beads.Bead {
		convoy, err := work.Create(beads.Bead{Title: "input", Type: "convoy", Metadata: map[string]string{beadmeta.SyntheticMetadataKey: "true"}})
		if err != nil {
			t.Fatalf("Create convoy: %v", err)
		}
		if err := work.DepAdd(convoy.ID, claim.ID, "tracks"); err != nil {
			t.Fatalf("DepAdd tracks: %v", err)
		}
		return workflowHeldRoot(t, graph, map[string]string{beadmeta.InputConvoyIDMetadataKey: convoy.ID})
	},
}

// A graph launch clears the gc.routed_to and gc.run_target of the input it
// runs on, so a release that routes the claim to its seat's pool (every
// carried release) would recycle it while its root lives (#8707): each keeps
// it, under a root launched from it (gc.source_bead_id) or on its synthetic
// input convoy, in one store or with the root in a relocated graph store, and
// stamps the seat's route on it as its gc.run_target. A carried release runs
// once per seat event; once the seat has closed only the orphan releases see
// the claim, and they read no seat route. By the stamp, the dead-assignee
// sweep's release keeps the claim while its root lives and gives it back to
// the seat's pool once the root ends.
func TestReleaseClaimsKeepsGraphLaunchedInput(t *testing.T) {
	whys := carriedSeatReleases()
	if len(whys) == 0 {
		t.Fatal("no carried seat release in releasePolicies")
	}
	for _, why := range whys {
		for shape, attachRoot := range graphLaunchedRoots {
			for _, split := range []bool{false, true} {
				name := releaseWhyNames[why] + "/" + shape
				if releaseWhyNames[why] == "" {
					name = fmt.Sprintf("release %d/%s", why, shape)
				}
				if split {
					name += " in a relocated graph store"
				}
				t.Run(name, func(t *testing.T) {
					work := beads.NewMemStore()
					graph := beads.Store(work)
					if split {
						graph = beads.NewMemStoreFrom(1000, nil, nil) // ids apart from the work store's
					}
					claim := graphLaunchedClaim(t, work)
					root := attachRoot(t, work, graph, claim)
					release := func(why releaseWhy, seat releaseSeat) ReleaseOutcome {
						t.Helper()
						current, err := work.Get(claim.ID)
						if err != nil {
							t.Fatalf("Get claim: %v", err)
						}
						return releaseListed([]seatWorkHit{{store: work, bead: current}}, why, seat, workflowHeldPoolCfg(), ReleaseOpts{Graph: graphOf(graph)})
					}

					out := release(why, releaseSeat{fallback: "worker"})
					if len(out.Released) != 0 || len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) || !slices.Equal(out.Holders[claim.ID], []string{root.ID}) {
						t.Fatalf("outcome released=%d kept=%d failed=%d why=%v holders=%v, want the claim kept workflow-held by %s", len(out.Released), len(out.Kept), len(out.Failed), out.Why, out.Holders, root.ID)
					}
					requireClaimUnchanged(t, work, withRunTarget(claim, "worker"))

					// The seat has closed: the dead-assignee sweep's release,
					// which reads no seat route.
					sweep := func() ReleaseOutcome { return release(releaseOrphan, releaseSeat{}) }
					if out := sweep(); len(out.Released) != 0 || len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) {
						t.Fatalf("sweep under the live root released=%d kept=%d failed=%d why=%v, want the claim kept workflow-held", len(out.Released), len(out.Kept), len(out.Failed), out.Why)
					}
					requireClaimUnchanged(t, work, withRunTarget(claim, "worker"))

					if err := graph.Close(root.ID); err != nil {
						t.Fatalf("Close root: %v", err)
					}
					if out := sweep(); len(out.Released) != 1 {
						t.Fatalf("sweep after the root ended released=%d kept=%d failed=%d why=%v, want the claim released", len(out.Released), len(out.Kept), len(out.Failed), out.Why)
					}
					requireReleasedToRoute(t, work, claim.ID, "worker")
				})
			}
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
		roots, err := workflowHeldRoots(claim, "worker", beads.WorkStore{Store: store}, &config.City{Agents: []config.Agent{{Name: "worker", MaxActiveSessions: intPtr(0)}}}, onceGraph(nil))
		if err != nil || len(roots) != 0 {
			t.Fatalf("workflowHeldRoots = %v, %v; want none for a non-pool route", roots, err)
		}
	})
	t.Run("unreadable probe fails the release", func(t *testing.T) {
		mem := beads.NewMemStore()
		claim := workflowHeldClaim(t, mem, takeover)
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
	t.Run("a claim no launch stamped is released unprobed", func(t *testing.T) {
		mem := beads.NewMemStore()
		claim := workflowHeldClaim(t, mem, nil)
		root := workflowHeldRoot(t, mem, map[string]string{beadmeta.SourceBeadIDMetadataKey: claim.ID})
		// The probe's dependency read fails: a release that probed this claim
		// would fail it rather than release it.
		store := workflowHeldDepListFailMemStore{MemStore: mem}
		resolved := false
		graph := func() beads.GraphStore { resolved = true; return beads.GraphStore{} }
		out := releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseOrphan, releaseSeat{}, workflowHeldPoolCfg(), ReleaseOpts{Graph: graph})
		if len(out.Released) != 1 {
			t.Fatalf("released=%d failed=%d why=%v, want the unstamped claim released beside live root %s", len(out.Released), len(out.Failed), out.Why, root.ID)
		}
		if resolved {
			t.Fatal("the release resolved the graph binding for a claim it never probes")
		}
		requireReleasedClaim(t, mem, claim.ID)
	})
}

// workflowHeldSplitCity registers cityPath as a split city: graph (with every
// infrastructure class) on its own binding, work in a separate city work
// store. It returns the city's pool config, the leg set a production release
// reads, and a claim in the work store stamped with a v1 molecule a live
// worker drives in the binding.
func workflowHeldSplitCity(t *testing.T) (*config.City, WorkLegs, beads.Store, beads.Bead) {
	t.Helper()
	cityPath := t.TempDir()
	binding, work := beads.NewMemStoreFrom(1000, nil, nil), beads.NewMemStore()
	registerWorkShapeWith(t, cityPath, "split", binding, work)
	mol, err := binding.Create(beads.Bead{Title: "mol-work", Type: "molecule"})
	if err != nil {
		t.Fatalf("Create molecule: %v", err)
	}
	step, err := binding.Create(beads.Bead{Title: "implement", ParentID: mol.ID, Assignee: "worker-live", Metadata: map[string]string{beadmeta.RootBeadIDMetadataKey: mol.ID}})
	if err != nil {
		t.Fatalf("Create step: %v", err)
	}
	if err := binding.Update(step.ID, beads.UpdateOpts{Status: stringPtr("in_progress")}); err != nil {
		t.Fatalf("Set step in_progress: %v", err)
	}
	cfg := workflowHeldPoolCfg()
	cfg.Workspace = config.Workspace{Name: "split-town"}
	claim := workflowHeldClaim(t, work, map[string]string{beadmeta.MoleculeIDMetadataKey: mol.ID})
	return cfg, testWorkLegs(cityPath, cfg, work, nil), work, claim
}

// On a city that relocates the graph class, the confirmed-orphan release
// reads its legs' graph binding: the molecule a live worker drives there holds
// the claim, which a release that searched the work store alone would recycle.
func TestConfirmedOrphanReleaseKeepsAClaimHeldInTheGraphBinding(t *testing.T) {
	info := session.Info{ID: "gc-dead", SessionNameMetadata: "worker-dead", Template: "worker", PoolManaged: true}

	cfg, legs, work, claim := workflowHeldSplitCity(t)
	if released := releaseConfirmedOrphanSessionWork(cfg, legs.workStore(), legs.rigs, []beads.Bead{claim}, nil, info, legs.graphBinding); len(released) != 0 {
		t.Fatalf("released %v under the binding's live molecule, want the claim kept", released)
	}
	requireClaimUnchanged(t, work, claim)

	// The control: without the binding the molecule_id dangles in the work
	// store, which holds nothing, and the claim is recycled.
	cfg, legs, work, claim = workflowHeldSplitCity(t)
	if released := releaseConfirmedOrphanSessionWork(cfg, legs.workStore(), legs.rigs, []beads.Bead{claim}, nil, info, nil); len(released) != 1 {
		t.Fatalf("released %v with no graph binding, want the claim recycled (the binding is what keeps it)", released)
	}
	requireReleasedClaim(t, work, claim.ID)
}

// Every SeatWork release path resolves the graph binding from its legs when
// its caller names none (ReleaseClaims): the killed-seat release keeps a claim
// a live molecule in the binding holds.
func TestReleaseClaimsResolvesTheGraphBindingFromItsLegs(t *testing.T) {
	_, legs, work, claim := workflowHeldSplitCity(t)
	scope := ReleaseScope{ids: []string{"worker-dead"}}
	out, err := ReleaseClaims(seatWorkFor(legs, scope), scope, releaseSeat{}, releaseCloseCascade, ReleaseOpts{})
	if err != nil {
		t.Fatalf("ReleaseClaims: %v", err)
	}
	if len(out.Released) != 0 || len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) {
		t.Fatalf("outcome released=%d kept=%d failed=%d why=%v, want the claim kept workflow-held", len(out.Released), len(out.Kept), len(out.Failed), out.Why)
	}
	requireClaimUnchanged(t, work, claim)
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

// TestOrphanReleasesFreeAKeptGraphLaunchedInputOnceItsRootEnds is #8707's
// shape through the production entry points: the holder of a graph-launched
// input dies while the input's root runs, and the close cascade keeps the
// input workflow-held as the seat closes. From then on only the dead-assignee
// sweep and the confirmed-orphan release see the claim, each read on its own
// tick. Each keeps it while the root lives and, once the root ends, releases
// it to the seat's route.
func TestOrphanReleasesFreeAKeptGraphLaunchedInputOnceItsRootEnds(t *testing.T) {
	dead := session.Info{ID: "gc-dead", SessionNameMetadata: "worker-dead", Template: "worker", PoolManaged: true}
	orphanReleases := map[string]func(store beads.Store, claim beads.Bead) []releasedPoolAssignment{
		"dead-assignee sweep": func(store beads.Store, claim beads.Bead) []releasedPoolAssignment {
			return releaseOrphanedPoolAssignmentsFromBeads(store, workflowHeldPoolCfg(), "", nil, []beads.Bead{claim}, []beads.Store{store}, nil, nil)
		},
		"confirmed-orphan release": func(store beads.Store, claim beads.Bead) []releasedPoolAssignment {
			return releaseConfirmedOrphanSessionWork(workflowHeldPoolCfg(), store, nil, []beads.Bead{claim}, []beads.Store{store}, dead, nil)
		},
	}
	for shape, attachRoot := range graphLaunchedRoots {
		for name, orphanRelease := range orphanReleases {
			t.Run(name+"/"+shape, func(t *testing.T) {
				store := beads.NewMemStore()
				claim := graphLaunchedClaim(t, store)
				root := attachRoot(t, store, store, claim)
				out := releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseCloseCascade, releaseSeatOfInfo(dead), workflowHeldPoolCfg(), ReleaseOpts{})
				if len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) {
					t.Fatalf("close cascade under the live root: kept=%d failed=%d why=%v, want the claim kept workflow-held", len(out.Kept), len(out.Failed), out.Why)
				}
				tick := func() []releasedPoolAssignment {
					t.Helper()
					current, err := store.Get(claim.ID)
					if err != nil {
						t.Fatalf("Get claim: %v", err)
					}
					return orphanRelease(store, current)
				}
				for i := 1; i <= 2; i++ {
					if released := tick(); len(released) != 0 {
						t.Fatalf("tick %d under live root %s released %v, want the claim kept", i, root.ID, released)
					}
				}
				requireClaimUnchanged(t, store, withRunTarget(claim, "worker"))

				if err := store.Close(root.ID); err != nil {
					t.Fatalf("Close root: %v", err)
				}
				if released := tick(); len(released) != 1 || released[0].ID != claim.ID {
					t.Fatalf("tick after the root ended released %v, want %s", released, claim.ID)
				}
				requireReleasedToRoute(t, store, claim.ID, "worker")
			})
		}
	}
}

// routeStampRefusingStore refuses every metadata write: a workflow-held keep
// cannot stamp its route.
type routeStampRefusingStore struct{ *beads.MemStore }

func (routeStampRefusingStore) SetMetadataBatch(string, map[string]string) error {
	return errors.New("metadata write refused")
}

// The keep stamps its route only on a graph-launched input that has none, as
// the release read it, and a stamp that does not land fails the release
// rather than report a claim kept with no route an orphan release serves.
func TestWorkflowHeldKeepStampsOnlyARoutelessInput(t *testing.T) {
	keep := func(t *testing.T, store beads.Store, claim beads.Bead) ReleaseOutcome {
		t.Helper()
		return releaseListed([]seatWorkHit{{store: store, bead: claim}}, releaseCloseCascade, releaseSeat{fallback: "worker"}, workflowHeldPoolCfg(), ReleaseOpts{})
	}
	t.Run("a routed input keeps its own route", func(t *testing.T) {
		store := beads.NewMemStore()
		claim := workflowHeldClaim(t, store, takeover)
		workflowHeldRoot(t, store, map[string]string{beadmeta.SourceBeadIDMetadataKey: claim.ID})
		if out := keep(t, store, claim); len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) {
			t.Fatalf("kept=%d failed=%d why=%v, want the claim kept workflow-held", len(out.Kept), len(out.Failed), out.Why)
		}
		requireClaimUnchanged(t, store, claim)
	})
	t.Run("a claim reassigned since the read is left to its new holder", func(t *testing.T) {
		store := beads.NewMemStore()
		claim := graphLaunchedClaim(t, store)
		workflowHeldRoot(t, store, map[string]string{beadmeta.SourceBeadIDMetadataKey: claim.ID})
		if err := store.Update(claim.ID, beads.UpdateOpts{Assignee: stringPtr("worker-live")}); err != nil {
			t.Fatalf("Reassign claim: %v", err)
		}
		if out := keep(t, store, claim); len(out.Kept) != 1 || !strings.HasPrefix(out.Why[claim.ID], keptWorkflowHeld) {
			t.Fatalf("kept=%d failed=%d why=%v, want the claim kept workflow-held", len(out.Kept), len(out.Failed), out.Why)
		}
		reassigned := claim
		reassigned.Assignee = "worker-live"
		requireClaimUnchanged(t, store, reassigned)
	})
	t.Run("a stamp that fails fails the release", func(t *testing.T) {
		mem := beads.NewMemStore()
		claim := graphLaunchedClaim(t, mem)
		workflowHeldRoot(t, mem, map[string]string{beadmeta.SourceBeadIDMetadataKey: claim.ID})
		out := keep(t, routeStampRefusingStore{MemStore: mem}, claim)
		if len(out.Released) != 0 || len(out.Kept) != 0 || len(out.Failed) != 1 {
			t.Fatalf("released=%d kept=%d failed=%d why=%v, want the release failed", len(out.Released), len(out.Kept), len(out.Failed), out.Why)
		}
		if why := out.Why[claim.ID]; !strings.Contains(why, "stamping release route worker") || !strings.Contains(why, "metadata write refused") {
			t.Fatalf("Why = %q, want the stamp's failure surfaced", why)
		}
		requireClaimUnchanged(t, mem, claim)
	})
}

// A forced replacement fences each step of the workflow it supersedes with
// gc-replacing:<root>, and a rollback that cannot restore every member it
// closed leaves those fences on purpose, so no step is claimed while a blocker
// of it may still be closed. The fence names no session, yet it is no dead
// pool assignee: the dead-assignee sweep leaves a fenced pool-routed step as
// it is, tick after tick, while it still releases a sibling step a dead pool
// session holds.
func TestDeadAssigneeSweepLeavesAReplacementFence(t *testing.T) {
	store := beads.NewMemStore()
	root := workflowHeldRoot(t, store, nil)
	fence := "gc-replacing:" + root.ID
	if !sling.IsWorkflowReplacementFence(fence) {
		t.Fatalf("%q is not a replacement fence", fence)
	}
	step := func(assignee string) beads.Bead {
		t.Helper()
		b, err := store.Create(beads.Bead{Title: "step", Assignee: assignee, Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey:   "worker",
			beadmeta.RootBeadIDMetadataKey: root.ID,
		}})
		if err != nil {
			t.Fatalf("Create step: %v", err)
		}
		return b
	}
	fenced, dead := step(fence), step("worker-dead")
	for tick := 1; tick <= 2; tick++ {
		var current []beads.Bead
		for _, id := range []string{fenced.ID, dead.ID} {
			b, err := store.Get(id)
			if err != nil {
				t.Fatalf("Get %s: %v", id, err)
			}
			if b.Status == "open" && b.Assignee == "" {
				continue // released: no longer assigned work
			}
			current = append(current, b)
		}
		released := releaseOrphanedPoolAssignmentsFromBeads(store, workflowHeldPoolCfg(), "", nil, current, slices.Repeat([]beads.Store{store}, len(current)), nil, nil)
		for _, r := range released {
			if r.ID == fenced.ID {
				t.Fatalf("tick %d released fenced step %s", tick, fenced.ID)
			}
		}
	}
	requireClaimUnchanged(t, store, fenced)
	requireReleasedClaim(t, store, dead.ID)
}
