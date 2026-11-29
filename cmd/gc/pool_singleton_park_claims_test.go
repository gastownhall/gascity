package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/rollout/gate"
	"github.com/gastownhall/gascity/internal/session"
)

// TestReusablePoolSessionInfo_SingletonCleanParkWithStrandedClaimNotReusable
// pins the raw-claim half of the #8364 carve-out: a persistent singleton
// parked after a clean city-stop holds no claim of any KIND only when the
// UNFILTERED assigned-work snapshot is empty. A claim the pool-demand filter
// drops (routed to a lane no agent serves) is still the seat's work, so the
// row must keep the close path — whose stranded repair keeps and stamps the
// claim — instead of being reused and silently carrying it.
func TestReusablePoolSessionInfo_SingletonCleanParkWithStrandedClaimNotReusable(t *testing.T) {
	t.Parallel()

	cfgAgent := &config.Agent{Name: "worker", Dir: "fable-nomad", MaxActiveSessions: intPtr(1)}
	template := cfgAgent.QualifiedName()
	info := singletonParkFixture()
	claim := beads.Bead{
		ID:       "work-stray",
		Title:    "stray step",
		Type:     "task",
		Status:   "open",
		Assignee: info.ID,
		Metadata: map[string]string{beadmeta.RoutedToMetadataKey: "nowhere/lane"},
	}

	// The claim is absent from the demand-filtered view
	// (filterAssignedWorkBeadsForPoolDemandAt drops unserved routes) but
	// present in the raw snapshot the reuse guard reads.
	if got := reusablePoolSessionInfo(&agentBuildParams{rawAssignedWorkBeads: []beads.Bead{claim}}, cfgAgent, template, info, nil); got {
		t.Fatalf("reusablePoolSessionInfo(singleton, clean park, unserved-route claim in raw) = true; " +
			"want false — the parked row still holds the claim, so the orphan close's stranded repair owns it")
	}
	// A claim visible to the filtered view keeps today's refusal too.
	if got := reusablePoolSessionInfo(&agentBuildParams{assignedWorkBeads: []beads.Bead{claim}}, cfgAgent, template, info, nil); got {
		t.Fatalf("reusablePoolSessionInfo(singleton, clean park, unserved-route claim in filtered view) = true; " +
			"want false")
	}
	// With no claim of any kind the clean park is reusable (AC-1).
	if got := reusablePoolSessionInfo(&agentBuildParams{}, cfgAgent, template, info, nil); !got {
		t.Fatalf("reusablePoolSessionInfo(singleton, clean park, no claims) = false; want true")
	}
}

// TestCityStopSingletonSeatWithUnservedRouteClaimClosesAndStampsTheClaim is
// the tick-level leg of the raw-claim guard: a max_active_sessions=1 seat
// parked asleep by city-stop whose only claim is routed to a lane no agent
// serves is not reused, and one legacy reconcile tick's orphan close retires
// the seat while keeping and stamping the claim — the same contract
// TestKilledSingletonSeatClosesOverAStrandedClaim pins for killed seats.
// Without the raw snapshot the demand-filtered guard would mark the park
// reusable, the seat would stay the desired row, and neither the close nor
// the stamp would ever run.
func TestCityStopSingletonSeatWithUnservedRouteClaimClosesAndStampsTheClaim(t *testing.T) {
	agent := persistentWorker()
	agent.MaxActiveSessions = intPtr(1)
	e := newKilledSeatEnv(t, agent)
	if err := beads.StampOpenedStore(e.mem, "MemStore", gate.Auto, false, nil, nil); err != nil {
		t.Fatal(err) // the stamp is a fenced write
	}
	if err := e.mem.SetMetadataBatch(e.seat.ID, map[string]string{
		"state":        "asleep",
		"sleep_reason": string(session.SleepReasonCityStop),
		"slept_at":     e.now.Add(-time.Minute).Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("park seat on a city-stop: %v", err)
	}
	e.seat = e.reload(t, e.seat.ID)

	work := e.addWork(t, "open", e.seat.ID, map[string]string{beadmeta.RoutedToMetadataKey: "nowhere/lane"})
	e.tick(t, claims(e.reload(t, work.ID)))

	seat, w := e.reload(t, e.seat.ID), e.reload(t, work.ID)
	if seat.Status != "closed" || w.Assignee != seat.ID || w.Metadata[beadmeta.StrandedSessionMetadataKey] != seat.ID {
		t.Fatalf("seat %q, claim assignee %q stranded_session %q; want the parked seat closed by the "+
			"orphan close and the unserved-route claim kept and stamped",
			seat.Status, w.Assignee, w.Metadata[beadmeta.StrandedSessionMetadataKey])
	}
}
