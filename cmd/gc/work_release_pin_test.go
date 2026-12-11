package main

import (
	"io"
	"maps"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/session"
)

// releasePaths is every release policy, by name, and whether it releases
// from a seat that stays open, so it keeps a claim pinned to that seat.
var releasePaths = []struct {
	name      string
	why       releaseWhy
	keepsPins bool
}{
	{"killed seat", releaseKilledSeat, false},
	{"drain-ack", releaseDrainAck, true},
	{"close cascade", releaseCloseCascade, false},
	{"stranded repair", releaseStrandedRepair, false},
	{"orphan", releaseOrphan, false},
	{"retired", releaseRetired, false},
	{"ladder", releaseLadder, true},
	{"stalled", releaseStalled, false},
}

// pinnedClaimMeta is a served claim a formula pinned to its seat: a declared
// continuation group with required affinity, under a molecule root.
func pinnedClaimMeta(route string) map[string]string {
	return map[string]string{
		beadmeta.RoutedToMetadataKey:          route,
		beadmeta.RootBeadIDMetadataKey:        "gc-root",
		beadmeta.ContinuationGroupMetadataKey: "main",
		beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
	}
}

// A claim pinned by its formula's continuation group, on no dispatch hold,
// stays with a seat that stays open (drain-ack, the ladder): kept seat-bound,
// its status, assignee, group and affinity untouched and no write landed on
// it. Every other path gives it back like any claim, reopened and unassigned,
// its group and affinity cleared in the release's one write: the killed seat's
// release runs only for a seat B1 closes and replaces, and the rest end the
// seat, so no seat is left to resume it (SESS-082). Its unpinned twin under
// the same root and route is released on every path. A held pin goes back on
// drain-ack too (TestDrainAckKeepsClaimsTheSeatStarted).
func TestReleaseListedKeepsAContinuationPinOnlyOnASeatThatStaysOpen(t *testing.T) {
	if len(releasePaths) != len(releasePolicies) {
		t.Fatalf("%d paths for %d release policies: give the new policy a row", len(releasePaths), len(releasePolicies))
	}
	for _, path := range releasePaths {
		t.Run(path.name, func(t *testing.T) {
			if got := releasePolicies[path.why].keepsPins; got != path.keepsPins {
				t.Fatalf("keepsPins = %t, want %t", got, path.keepsPins)
			}
			status := "in_progress"
			if releasePolicies[path.why].startedKeeps {
				status = "open" // started work keeps a killed seat whole
			}
			// The pin's store refuses a metadata-only second write, so a
			// release that cleared the group in a write of its own fails.
			pinStore := &failSecondWriteStore{MemStore: beads.NewMemStore()}
			pin := createWork(t, pinStore, status, "worker-dead", pinnedClaimMeta("worker"))
			pinStore.updateCalls = 0
			twinStore := beads.NewMemStore()
			twinMeta := pinnedClaimMeta("worker")
			delete(twinMeta, beadmeta.ContinuationGroupMetadataKey)
			delete(twinMeta, beadmeta.SessionAffinityMetadataKey)
			twin := createWork(t, twinStore, status, "worker-dead", twinMeta)

			out := releaseListed([]seatWorkHit{{store: pinStore, bead: pin}, {store: twinStore, bead: twin}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})
			released := func(id string) bool {
				return slices.ContainsFunc(out.Released, func(h seatWorkHit) bool { return h.bead.ID == id })
			}

			got, err := pinStore.Get(pin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if path.keepsPins {
				if out.Why[pin.ID] != keptSeatBound {
					t.Errorf("pinned claim why = %q, want %q", out.Why[pin.ID], keptSeatBound)
				}
				if pinStore.updateCalls != 0 || got.Revision != pin.Revision || got.Status != status || got.Assignee != "worker-dead" || !maps.Equal(got.Metadata, pin.Metadata) {
					t.Errorf("pinned claim writes=%d rev %d→%d status=%q assignee=%q meta=%v, want it untouched on its seat", pinStore.updateCalls, pin.Revision, got.Revision, got.Status, got.Assignee, got.Metadata)
				}
			} else {
				if !released(pin.ID) || got.Status != "open" || got.Assignee != "" {
					t.Errorf("pinned claim why=%q status=%q assignee=%q, want released to the pool", out.Why[pin.ID], got.Status, got.Assignee)
				}
				if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "" || pinStore.updateCalls != 1 {
					t.Errorf("pinned claim group=%q affinity=%q in %d writes, want both cleared in the release's one write", got.Metadata[beadmeta.ContinuationGroupMetadataKey], got.Metadata[beadmeta.SessionAffinityMetadataKey], pinStore.updateCalls)
				}
			}
			gotTwin, err := twinStore.Get(twin.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !released(twin.ID) || gotTwin.Status != "open" || gotTwin.Assignee != "" {
				t.Errorf("twin status=%q assignee=%q, want the unpinned twin released", gotTwin.Status, gotTwin.Assignee)
			}
		})
	}
}

// An unpinned claim and a claim in a router-generated shared-drain group
// (replaceable bookkeeping, never a formula's pin) go back on every release
// path as they always have: reopened and unassigned, the drain claim's group
// and affinity cleared in the release's one write, never left on a claimable
// bead. The kept detached probe is the detached-hold paths' own outcome.
func TestReleaseListedReleasesUnpinnedAndSharedDrainClaimsOnEveryPath(t *testing.T) {
	for _, path := range releasePaths {
		for _, claim := range []struct {
			name string
			meta map[string]string
		}{
			{"unpinned", map[string]string{beadmeta.RoutedToMetadataKey: "worker", beadmeta.RootBeadIDMetadataKey: "gc-root"}},
			{"shared-drain group", map[string]string{
				beadmeta.RoutedToMetadataKey:          "worker",
				beadmeta.RootBeadIDMetadataKey:        "gc-root",
				beadmeta.ContinuationGroupMetadataKey: beadmeta.SharedDrainContinuationGroupPrefix + "gc-ctl",
				beadmeta.SessionAffinityMetadataKey:   beadmeta.SessionAffinityRequire,
			}},
		} {
			t.Run(path.name+"/"+claim.name, func(t *testing.T) {
				// A grouped claim's release must land in one write: the store
				// refuses a metadata-only second write.
				oneWrite := &failSecondWriteStore{MemStore: beads.NewMemStore()}
				var store beads.Store = oneWrite.MemStore
				grouped := claim.meta[beadmeta.ContinuationGroupMetadataKey] != ""
				if grouped {
					store = oneWrite
				}
				status := "in_progress"
				if releasePolicies[path.why].startedKeeps {
					status = "open"
				}
				b := createWork(t, store, status, "worker-dead", claim.meta)
				oneWrite.updateCalls = 0

				out := releaseListed([]seatWorkHit{{store: store, bead: b}}, path.why, releaseSeat{}, testPoolReleaseConfig(), ReleaseOpts{})

				got, err := store.Get(b.ID)
				if err != nil {
					t.Fatal(err)
				}
				if len(out.Released) != 1 || got.Status != "open" || got.Assignee != "" {
					t.Fatalf("why=%q status=%q assignee=%q, want released", out.Why[b.ID], got.Status, got.Assignee)
				}
				if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "" {
					t.Fatalf("group=%q affinity=%q, want both cleared", got.Metadata[beadmeta.ContinuationGroupMetadataKey], got.Metadata[beadmeta.SessionAffinityMetadataKey])
				}
				if grouped && oneWrite.updateCalls != 1 {
					t.Fatalf("released in %d writes, want the group cleared in the release's one write", oneWrite.updateCalls)
				}
			})
		}
	}
}

// A killed singleton seat holding only an unstarted continuation pin, routed
// to another lane, is not desired, and the orphan close ends it with the pin
// back in the pool, its group and affinity cleared and nothing stamped
// stranded: no pin is left on a closed seat.
func TestKilledSingletonSeatOrphanCloseReturnsItsContinuationPinToThePool(t *testing.T) {
	agent := persistentWorker()
	agent.MaxActiveSessions = intPtr(1)
	e := newKilledSeatEnv(t, agent)
	if err := beads.StampOpenedStore(e.mem, "MemStore", gate.Auto, false, nil, nil); err != nil {
		t.Fatal(err) // the stamp is a fenced write
	}
	work := e.addWork(t, "open", e.seat.ID, pinnedClaimMeta("repo/other"))
	e.tick(t, claims(e.reload(t, work.ID)))
	seat, w := e.reload(t, e.seat.ID), e.reload(t, work.ID)
	if seat.Status != "closed" {
		t.Fatalf("seat status = %q, want closed as an orphan", seat.Status)
	}
	if w.Status != "open" || w.Assignee != "" || w.Metadata[beadmeta.StrandedSessionMetadataKey] != "" {
		t.Fatalf("pin status=%q assignee=%q stranded_session=%q, want open, unassigned and unstamped", w.Status, w.Assignee, w.Metadata[beadmeta.StrandedSessionMetadataKey])
	}
	if w.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || w.Metadata[beadmeta.SessionAffinityMetadataKey] != "" {
		t.Fatalf("pin group=%q affinity=%q, want both cleared by its release", w.Metadata[beadmeta.ContinuationGroupMetadataKey], w.Metadata[beadmeta.SessionAffinityMetadataKey])
	}
}

// B1 over the production shape of a continuation pin: graphroute stamps
// required affinity beside a formula's group on a pool-routed step, and the
// claim pre-assigns the group's open siblings to the claiming seat, so the pin
// is routed to the seat's own pool. A killed seat holding no started work, only
// such a pin, blocked, in a pool with no floor capped at one seat, gives the
// pin back, its group and affinity cleared and its route kept, and closes; the
// pool then starts a fresh seat in the freed slot for its ready work. Kept, the
// pin would hold the only slot asleep for as long as it stays blocked, with no
// bound and no alert.
func TestReconcileSessionBeads_KilledPoolSeatGivesBackItsOwnContinuationPinAndIsReplaced(t *testing.T) {
	agent := persistentWorker()
	agent.Dir = "" // a city-scoped pool, so the demand probe reads the seat's store
	agent.MinActiveSessions, agent.MaxActiveSessions = intPtr(0), intPtr(1)
	e := newKilledSeatEnv(t, agent)
	route := agent.QualifiedName()
	pin := e.addWork(t, "open", e.seat.ID, pinnedClaimMeta(route))
	blocker := e.addWork(t, "open", "", nil)
	if err := e.mem.DepAdd(pin.ID, blocker.ID, "blocks"); err != nil {
		t.Fatal(err)
	}
	e.addWork(t, "open", "", map[string]string{beadmeta.RoutedToMetadataKey: route})

	e.tick(t, claims(e.reload(t, pin.ID)))

	assertClosedAsKilled(t, e.reload(t, e.seat.ID))
	got := e.reload(t, pin.ID)
	if got.Status != "open" || got.Assignee != "" || got.Metadata[beadmeta.RoutedToMetadataKey] != route {
		t.Fatalf("pin status=%q assignee=%q %s=%q, want open, unassigned and still routed to %q",
			got.Status, got.Assignee, beadmeta.RoutedToMetadataKey, got.Metadata[beadmeta.RoutedToMetadataKey], route)
	}
	if got.Metadata[beadmeta.ContinuationGroupMetadataKey] != "" || got.Metadata[beadmeta.SessionAffinityMetadataKey] != "" {
		t.Fatalf("pin group=%q affinity=%q, want both cleared by the release", got.Metadata[beadmeta.ContinuationGroupMetadataKey], got.Metadata[beadmeta.SessionAffinityMetadataKey])
	}
	buildDesiredState("kill-town", e.city, e.now, e.cfg, e.sp, e.mem, io.Discard)
	if open := e.openWorkerSeats(t); len(open) != 1 || open[0].ID == e.seat.ID {
		t.Fatalf("open worker seats after close = %+v, want one fresh seat (not %s) for the pool's ready work", open, e.seat.ID)
	}
}

// The close's work precheck counts a continuation pin on the seat's own route
// as work its release gives back: the killed seat's release (B1) and the
// orphaned orphan's both return it to the pool, so a seat holding only the pin
// is worth the close effect on either branch, never refused has-work while
// the pin holds its slot.
func TestCloseWorthRunningCountsAContinuationPinAsReleasableWork(t *testing.T) {
	cfg := &config.City{Workspace: config.Workspace{Name: "worth-town"}, Agents: []config.Agent{persistentWorker(), otherLane()}}
	info := session.Info{ID: "gc-1", SessionNameMetadata: "s-1", Template: "repo/worker"}
	store := beads.NewMemStore()
	createWork(t, store, "open", "gc-1", pinnedClaimMeta(info.Template))
	for name, spec := range map[string]closeSpec{
		"killed":   {Kind: closePoolSlot, Killed: true},
		"orphaned": {Kind: closeOrphan, Orphaned: true},
	} {
		spec.Row = info
		caps := aroundCaps{
			it:      intent{Closing: spec},
			reads:   effectReads{legs: testWorkLegs(t.TempDir(), cfg, store, nil)},
			release: &closeReleases{cfg: cfg},
		}
		if !closeWorthRunning(caps) {
			t.Errorf("%s seat holding only a continuation pin is not worth the close effect, though its release gives the pin back", name)
		}
	}
}
