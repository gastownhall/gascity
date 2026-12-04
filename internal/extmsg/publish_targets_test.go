package extmsg

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

func TestListPublishTargets_SeatKeyedParticipantByLiveBeadID(t *testing.T) {
	room := newSeatKeyedRoom(t)

	targets, err := room.fabric.Bindings.ListPublishTargets(context.Background(), room.liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets(live bead ID): %v", err)
	}
	want := PublishTarget{
		Conversation:  room.ref,
		Route:         PublishRouteGroup,
		GroupID:       room.group.ID,
		ParticipantID: room.participant.ID,
		Handle:        room.participant.Handle,
		SessionID:     room.seat,
	}
	if len(targets) != 1 || targets[0] != want {
		t.Fatalf("ListPublishTargets(live bead ID) = %#v, want [%#v]", targets, want)
	}

	unrelatedID := makeSessionBeadWith(t, room.sessions, map[string]string{"session_name": "rig/unrelated"})
	targets, err = room.fabric.Bindings.ListPublishTargets(context.Background(), unrelatedID)
	if err != nil {
		t.Fatalf("ListPublishTargets(unrelated): %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("ListPublishTargets(unrelated) = %#v, want none", targets)
	}
}

// publishTargetCity is one live session (bead ID, session_name rig/worker,
// alias wk) and one other live session, over a single messaging store.
type publishTargetCity struct {
	fabric  Services
	resolve func(context.Context, string) (string, error)
	liveID  string
	otherID string
}

func newPublishTargetCity(t *testing.T) publishTargetCity {
	t.Helper()
	freezeTestClock(t)
	store := beads.NewMemStore()
	directory := session.NewStore(beads.SessionStore{Store: store})
	fabric, err := NewServicesWithSessionDirectory(beadstest.Mail(store), directory)
	if err != nil {
		t.Fatalf("NewServicesWithSessionDirectory: %v", err)
	}
	return publishTargetCity{
		fabric: fabric,
		resolve: func(_ context.Context, selector string) (string, error) {
			info, err := directory.ResolveAddress(selector, false)
			return info.ID, err
		},
		liveID:  makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/worker", "alias": "wk"}),
		otherID: makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/other"}),
	}
}

func (c publishTargetCity) bind(t *testing.T, ref ConversationRef, sessionID string) SessionBindingRecord {
	t.Helper()
	binding, err := c.fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    sessionID,
		Now:          testNow(),
	})
	if err != nil {
		t.Fatalf("Bind(%s, %s): %v", ref.ConversationID, sessionID, err)
	}
	return binding
}

func (c publishTargetCity) joinRoom(t *testing.T, ref ConversationRef, sessionID string) (ConversationGroupRecord, ConversationGroupParticipant) {
	t.Helper()
	group, err := c.fabric.Groups.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
		DefaultHandle:    "worker",
	})
	if err != nil {
		t.Fatalf("EnsureGroup(%s): %v", ref.ConversationID, err)
	}
	participant, err := c.fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: sessionID,
		Public:    true,
	})
	if err != nil {
		t.Fatalf("UpsertParticipant(%s, %s): %v", ref.ConversationID, sessionID, err)
	}
	return group, participant
}

func roomRef(id string) ConversationRef {
	ref := seatKeyedRoomRef()
	ref.ConversationID = id
	return ref
}

func TestListPublishTargets_RoutesBindingsAndRoomsByEveryAddress(t *testing.T) {
	city := newPublishTargetCity(t)
	thread := testConversationRef()
	direct := city.bind(t, thread, "wk")

	open := roomRef("room-open")
	openGroup, openParticipant := city.joinRoom(t, open, "rig/worker")

	bound := roomRef("room-bound-to-me")
	city.joinRoom(t, bound, city.liveID)
	boundBinding := city.bind(t, bound, "rig/worker")

	foreign := roomRef("room-bound-to-other")
	city.joinRoom(t, foreign, "wk")
	city.bind(t, foreign, city.otherID)

	for _, selector := range []string{city.liveID, "rig/worker", "wk"} {
		t.Run(selector, func(t *testing.T) {
			targets, err := city.fabric.Bindings.ListPublishTargets(context.Background(), selector)
			if err != nil {
				t.Fatalf("ListPublishTargets: %v", err)
			}
			got := make(map[string]PublishTarget, len(targets))
			for _, target := range targets {
				got[target.Conversation.ConversationID] = target
			}
			if len(got) != len(targets) || len(got) != 3 {
				t.Fatalf("targets = %#v, want one each for %s, %s and %s", targets, thread.ConversationID, open.ConversationID, bound.ConversationID)
			}
			if target := got[thread.ConversationID]; target.Route != PublishRouteBinding || target.BindingID != direct.ID {
				t.Fatalf("1:1 target = %#v, want binding %s", target, direct.ID)
			}
			if target := got[bound.ConversationID]; target.Route != PublishRouteBinding || target.BindingID != boundBinding.ID || target.GroupID != "" {
				t.Fatalf("bound room target = %#v, want binding route %s", target, boundBinding.ID)
			}
			if target := got[open.ConversationID]; target.Route != PublishRouteGroup || target.GroupID != openGroup.ID || target.ParticipantID != openParticipant.ID || target.Handle != "worker" {
				t.Fatalf("open room target = %#v, want group %s participant %s", target, openGroup.ID, openParticipant.ID)
			}
			if _, ok := got[foreign.ConversationID]; ok {
				t.Fatalf("room bound to another session listed: %#v", got[foreign.ConversationID])
			}

			for _, target := range targets {
				adapter, _, deps := newOutboundDepsFor(city.fabric, target.Conversation)
				deps.ResolveSessionSelector = city.resolve
				if _, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
					SessionID:    selector,
					Conversation: target.Conversation,
					Text:         "hello",
				}); err != nil {
					t.Fatalf("HandleOutbound(%s) for listed target: %v", target.Conversation.ConversationID, err)
				}
				if len(adapter.publishs) != 1 {
					t.Fatalf("adapter publishes for %s = %d, want 1", target.Conversation.ConversationID, len(adapter.publishs))
				}
			}
		})
	}

	targets, err := city.fabric.Bindings.ListPublishTargets(context.Background(), city.otherID)
	if err != nil {
		t.Fatalf("ListPublishTargets(other): %v", err)
	}
	if len(targets) != 1 || targets[0].Conversation.ConversationID != foreign.ConversationID || targets[0].Route != PublishRouteBinding {
		t.Fatalf("ListPublishTargets(other) = %#v, want only its binding on %s", targets, foreign.ConversationID)
	}
}

func TestListPublishTargets_AmbiguousSelectorIsExactOnly(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	directory := &switchableSessionDirectory{delegate: session.NewStore(beads.SessionStore{Store: beads.NewMemStore()})}
	fabric, err := NewServicesWithSessionDirectory(beadstest.Mail(store), directory)
	if err != nil {
		t.Fatalf("NewServicesWithSessionDirectory: %v", err)
	}
	city := publishTargetCity{fabric: fabric}
	exact := roomRef("room-exact")
	city.joinRoom(t, exact, "rig/worker")
	city.joinRoom(t, roomRef("room-other-address"), "gc-live")
	directory.err = session.ErrAmbiguous

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), "rig/worker")
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Conversation != exact || targets[0].Route != PublishRouteGroup {
		t.Fatalf("ListPublishTargets(ambiguous) = %#v, want only the exact-keyed room", targets)
	}
}

// TestListPublishTargets_NameKeyedParticipantBeforeReaperTick covers a
// participant stored under the session's name before the participant reaper
// re-keys it to the bead ID: discovery by the live bead ID still finds it.
func TestListPublishTargets_NameKeyedParticipantBeforeReaperTick(t *testing.T) {
	city := newPublishTargetCity(t)
	room := roomRef("room-name-keyed")
	group, participant := city.joinRoom(t, room, "rig/worker")
	if participant.SessionID != "rig/worker" {
		t.Fatalf("participant SessionID = %q, want the name key rig/worker", participant.SessionID)
	}

	targets, err := city.fabric.Bindings.ListPublishTargets(context.Background(), city.liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Route != PublishRouteGroup || targets[0].GroupID != group.ID || targets[0].ParticipantID != participant.ID {
		t.Fatalf("targets = %#v, want one group target for group %s participant %s", targets, group.ID, participant.ID)
	}
}

// TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent covers the
// binding-first rule: a room whose root conversation carries an active binding
// owned by another session, or bound to an agent, is omitted even though the
// queried session participates in it.
func TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent(t *testing.T) {
	city := newPublishTargetCity(t)

	boundToSession := roomRef("room-bound-to-session")
	city.joinRoom(t, boundToSession, city.liveID)
	city.bind(t, boundToSession, city.otherID)

	boundToAgent := roomRef("room-bound-to-agent")
	city.joinRoom(t, boundToAgent, city.liveID)
	if _, err := city.fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: boundToAgent,
		AgentName:    "worker-agent",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind(agent): %v", err)
	}

	targets, err := city.fabric.Bindings.ListPublishTargets(context.Background(), city.liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("targets = %#v, want none: both rooms are bound to other targets", targets)
	}
}
