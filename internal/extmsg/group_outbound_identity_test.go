package extmsg

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/events"
)

// TestResolveOutboundAuthorizesAcrossSessionAddresses covers group outbound
// authorization through the read-time identity rule: a participant recorded
// under a seat (before its session existed) authorizes the publish when the
// live session presents its bead ID, and a participant recorded under the
// session's name authorizes the bead ID before the reaper re-keys it.
func TestResolveOutboundAuthorizesAcrossSessionAddresses(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	caller := publishTargetsTestCaller()

	seatRoom := testConversationRef()
	seatRoom.ConversationID = "room-seat"
	seatGroup, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: seatRoom,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup(seat room): %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   seatGroup.ID,
		Handle:    "worker",
		SessionID: "rig/seat-worker",
	}); err != nil {
		t.Fatalf("UpsertParticipant(seat): %v", err)
	}
	seatID := makeSessionBead(t, store, "rig/seat-worker")

	nameRoom := testConversationRef()
	nameRoom.ConversationID = "room-name"
	nameID := makeSessionBead(t, store, "gc-named")
	nameGroup, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: nameRoom,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup(name room): %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   nameGroup.ID,
		Handle:    "alpha",
		SessionID: "gc-named",
	}); err != nil {
		t.Fatalf("UpsertParticipant(name): %v", err)
	}

	for _, room := range []struct {
		ref     ConversationRef
		groupID string
		seat    string
	}{
		{seatRoom, seatGroup.ID, seatID},
		{nameRoom, nameGroup.ID, nameID},
	} {
		decision, err := fabric.Groups.ResolveOutbound(context.Background(), room.ref, room.seat)
		if err != nil {
			t.Fatalf("ResolveOutbound(%s): %v", room.ref.ConversationID, err)
		}
		if decision.Match != GroupRouteParticipantMatch {
			t.Fatalf("ResolveOutbound(%s) match = %v, want participant match: the live session must authorize through the identity rule", room.ref.ConversationID, decision.Match)
		}
		if decision.GroupID != room.groupID {
			t.Fatalf("ResolveOutbound(%s) group = %q, want %q", room.ref.ConversationID, decision.GroupID, room.groupID)
		}
	}
}

// TestResolveOutboundIdentityDoesNotAdmitStrangers guards the identity pass
// against over-widening: a live session that is not the participant still
// gets no match, whatever address it presents.
func TestResolveOutboundIdentityDoesNotAdmitStrangers(t *testing.T) {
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
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: "rig/seat-worker",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	strangerID := makeSessionBead(t, store, "gc-stranger")

	decision, err := fabric.Groups.ResolveOutbound(context.Background(), ref, strangerID)
	if err != nil {
		t.Fatalf("ResolveOutbound: %v", err)
	}
	if decision.Match != GroupRouteNoMatch {
		t.Fatalf("match = %v, want no match for a session that is not the participant", decision.Match)
	}
	decision, err = fabric.Groups.ResolveOutbound(context.Background(), ref, "gc-stranger")
	if err != nil {
		t.Fatalf("ResolveOutbound(name): %v", err)
	}
	if decision.Match != GroupRouteNoMatch {
		t.Fatalf("match = %v, want no match for a name that is not the participant's", decision.Match)
	}
}

// TestListPublishTargets_EveryTargetIsAuthorizedByHandleOutbound pins the
// invariant that binds discovery to outbound: every group-route target
// ListPublishTargets returns for a session selector must be publishable by
// that same selector through HandleOutbound. A target the outbound path
// would refuse is a discovery bug, not a target.
func TestListPublishTargets_EveryTargetIsAuthorizedByHandleOutbound(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	fabric := NewServices(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()
	adapter := newStubAdapter("stub", ref)
	reg := NewAdapterRegistry()
	reg.Register(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID}, adapter)
	captured := make([]capturedEvent, 0)
	deps := OutboundDeps{
		Services: fabric,
		Registry: reg,
		EmitEvent: func(eventType, subject string, payload events.Payload) {
			captured = append(captured, capturedEvent{Type: eventType, Subject: subject, Payload: payload})
		},
	}
	caller := testControllerCaller()

	group, err := fabric.Groups.EnsureGroup(context.Background(), caller, EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), caller, UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: "rig/seat-worker",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	liveID := makeSessionBead(t, store, "rig/seat-worker")

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Route != PublishRouteGroup {
		t.Fatalf("targets = %+v, want one group-route target", targets)
	}

	result, err := HandleOutbound(context.Background(), deps, caller, OutboundRequest{
		SessionID:    liveID,
		Conversation: targets[0].Conversation,
		Text:         "hello room",
	})
	if err != nil {
		t.Fatalf("HandleOutbound for a discovered target: %v", err)
	}
	if result == nil || !result.Receipt.Delivered {
		t.Fatalf("result = %+v, want a delivered publish", result)
	}
}
