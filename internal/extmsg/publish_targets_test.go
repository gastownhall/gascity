package extmsg

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

// newPublishTargetsFabric builds a Services over one store shared by the
// messaging and session classes, so session beads resolve through the same
// directory the services read.
func newPublishTargetsFabric(t *testing.T) (*beads.MemStore, Services) {
	t.Helper()
	store := beads.NewMemStore()
	return store, NewServices(beadstest.Mail(store), beadstest.Sessions(store))
}

func publishTargetsTestCaller() Caller {
	return Caller{Kind: CallerController, ID: "publish-targets-test"}
}

// TestListPublishTargets_SeatKeyedParticipantByLiveBeadID covers discovery of
// a conversation bound through a room participant that was upserted under a
// seat selector before its session existed: the stored participant key is the
// seat and carries no session_name, and the caller presents the session's
// live bead ID after it materialized under the seat's name.
func TestListPublishTargets_SeatKeyedParticipantByLiveBeadID(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	group, err := fabric.Groups.EnsureGroup(context.Background(), publishTargetsTestCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
		DefaultHandle:    "worker",
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	seat := "rig/seat-worker"
	participant, err := fabric.Groups.UpsertParticipant(context.Background(), publishTargetsTestCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: seat,
	})
	if err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	liveID := makeSessionBead(t, store, seat)

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %+v, want exactly one", targets)
	}
	target := targets[0]
	if target.Route != PublishRouteGroup {
		t.Fatalf("Route = %q, want %q", target.Route, PublishRouteGroup)
	}
	if target.Conversation != ref {
		t.Fatalf("Conversation = %+v, want the room root %+v", target.Conversation, ref)
	}
	if target.GroupID != group.ID {
		t.Fatalf("GroupID = %q, want %q", target.GroupID, group.ID)
	}
	if target.ParticipantID != participant.ID {
		t.Fatalf("ParticipantID = %q, want %q", target.ParticipantID, participant.ID)
	}
	if target.Handle != "worker" {
		t.Fatalf("Handle = %q, want worker", target.Handle)
	}
	if target.BindingID != "" {
		t.Fatalf("BindingID = %q, want empty on the group route", target.BindingID)
	}
}

// TestListPublishTargets_NameKeyedParticipantBeforeReaperTick covers a
// participant stored under the session's stable name before the participant
// reaper re-keys it to the bead ID: discovery by the live bead ID must still
// find it.
func TestListPublishTargets_NameKeyedParticipantBeforeReaperTick(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	group, err := fabric.Groups.EnsureGroup(context.Background(), publishTargetsTestCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	liveID := makeSessionBead(t, store, "gc-named")
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), publishTargetsTestCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "gc-named",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Route != PublishRouteGroup || targets[0].GroupID != group.ID {
		t.Fatalf("targets = %+v, want one group target for the room", targets)
	}
}

// TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent covers the
// binding-first rule: a room whose root conversation carries an active 1:1
// binding owned by another session — or an agent binding — is omitted even
// when the queried session participates in the room.
func TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	caller := publishTargetsTestCaller()
	ours := makeSessionBead(t, store, "gc-ours")
	other := makeSessionBead(t, store, "gc-other")

	roomBoundToSession := testConversationRef()
	groupA, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: roomBoundToSession,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   groupA.ID,
		Handle:    "alpha",
		SessionID: ours,
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	if _, err := fabric.Bindings.Bind(context.Background(), caller, BindInput{
		Conversation: roomBoundToSession,
		SessionID:    other,
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	roomBoundToAgent := testConversationRef()
	roomBoundToAgent.ConversationID = "room-agent"
	groupB, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: roomBoundToAgent,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   groupB.ID,
		Handle:    "alpha",
		SessionID: ours,
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	if _, err := fabric.Bindings.Bind(context.Background(), caller, BindInput{
		Conversation: roomBoundToAgent,
		AgentName:    "worker-agent",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind(agent): %v", err)
	}

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), ours)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("targets = %+v, want none: both rooms are bound to other targets", targets)
	}
}

// TestListPublishTargets_BindingRouteWinsForSameConversation covers a
// conversation that is both 1:1-bound to the queried session and the root of
// a group it participates in: one target comes back, on the binding route.
// The binding subtest also proves a binding stored under the session's name
// is discovered by the live bead ID.
func TestListPublishTargets_BindingRouteWinsForSameConversation(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	caller := publishTargetsTestCaller()
	ref := testConversationRef()
	liveID := makeSessionBead(t, store, "gc-bound")

	// Bind through the session's stable name: the stored binding key is the
	// name, not the bead ID.
	binding, err := fabric.Bindings.Bind(context.Background(), caller, BindInput{
		Conversation: ref,
		SessionID:    "gc-bound",
		Now:          testNow(),
	})
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	group, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: liveID,
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 {
		t.Fatalf("targets = %+v, want exactly one", targets)
	}
	if targets[0].Route != PublishRouteBinding {
		t.Fatalf("Route = %q, want %q", targets[0].Route, PublishRouteBinding)
	}
	if targets[0].BindingID != binding.ID {
		t.Fatalf("BindingID = %q, want %q", targets[0].BindingID, binding.ID)
	}
}

// TestListPublishTargets_AmbiguousSelectorIsExactOnly covers ambiguity never
// widening the key set: when the selector's name resolves ambiguously, only
// the exact stored key matches, so records keyed by that name are not
// discovered through the bead ID.
func TestListPublishTargets_AmbiguousSelectorIsExactOnly(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	caller := publishTargetsTestCaller()
	ref := testConversationRef()
	group, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	// Upsert while no session owns the name, so the stored participant keeps
	// the exact key only (no session_name overlay to probe later).
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "gc-ambig",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	liveID := makeSessionBead(t, store, "gc-ambig")
	// Fail only the name-shaped probe so the bead-ID selector itself stays
	// resolvable but its expansion is refused.
	wrapped := &errOnSelectorDirectory{
		delegate: session.NewStore(beads.SessionStore{Store: store}),
		selector: "gc-ambig",
		err:      session.ErrAmbiguous,
	}
	wrappedFabric, err := NewServicesWithSessionDirectory(beadstest.Mail(store), wrapped)
	if err != nil {
		t.Fatalf("NewServicesWithSessionDirectory: %v", err)
	}
	fabric = wrappedFabric

	byName, err := fabric.Bindings.ListPublishTargets(context.Background(), "gc-ambig")
	if err != nil {
		t.Fatalf("ListPublishTargets(name): %v", err)
	}
	if len(byName) != 1 || byName[0].Route != PublishRouteGroup {
		t.Fatalf("targets(name) = %+v, want the exact-keyed group target", byName)
	}
	byID, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets(bead ID): %v", err)
	}
	if len(byID) != 0 {
		t.Fatalf("targets(bead ID) = %+v, want none: ambiguity must not widen the key set", byID)
	}
}

// errOnSelectorDirectory delegates to another directory but returns err for
// one selector, modeling a per-selector failure: an ambiguous name lookup or
// a backend error keyed to that selector.
type errOnSelectorDirectory struct {
	delegate session.AddressDirectory
	selector string
	err      error
}

func (d *errOnSelectorDirectory) ResolveAddress(selector string, includeClosed bool) (session.Info, error) {
	if selector == d.selector {
		return session.Info{}, d.err
	}
	return d.delegate.ResolveAddress(selector, includeClosed)
}

func (d *errOnSelectorDirectory) ResolveMailboxAddress(selector string, closed bool) (session.Info, error) {
	return d.delegate.ResolveMailboxAddress(selector, closed)
}

func (d *errOnSelectorDirectory) ListAddresses(includeClosed bool) ([]session.Info, error) {
	return d.delegate.ListAddresses(includeClosed)
}
