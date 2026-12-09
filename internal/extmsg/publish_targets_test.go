package extmsg

import (
	"context"
	"maps"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

func TestListPublishTargets_SeatKeyedParticipantByLiveBeadID(t *testing.T) {
	room := newSeatKeyedRoom(t)

	targets, err := room.fabric.Bindings.ListPublishTargets(context.Background(), room.liveID, nil)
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
	targets, err = room.fabric.Bindings.ListPublishTargets(context.Background(), unrelatedID, nil)
	if err != nil {
		t.Fatalf("ListPublishTargets(unrelated): %v", err)
	}
	if len(targets) != 0 {
		t.Fatalf("ListPublishTargets(unrelated) = %#v, want none", targets)
	}
}

// publishTargetCity is one live session (bead ID, session_name rig/worker,
// alias wk) and one other live session, over a single store. resolve is a
// session selector resolver over the same sessions.
type publishTargetCity struct {
	fabric   Services
	sessions *beads.MemStore
	resolve  SessionSelectorResolver
	liveID   string
	otherID  string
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
		fabric:   fabric,
		sessions: store,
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

func (c publishTargetCity) bindAgent(t *testing.T, ref ConversationRef, agent string) SessionBindingRecord {
	t.Helper()
	binding, err := c.fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		AgentName:    agent,
		Now:          testNow(),
	})
	if err != nil {
		t.Fatalf("Bind(%s, agent %s): %v", ref.ConversationID, agent, err)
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

// targets lists selector's publish targets through resolve, keyed by
// conversation ID.
func (c publishTargetCity) targets(t *testing.T, selector string, resolve SessionSelectorResolver) map[string]PublishTarget {
	t.Helper()
	targets, err := c.fabric.Bindings.ListPublishTargets(context.Background(), selector, resolve)
	if err != nil {
		t.Fatalf("ListPublishTargets(%s): %v", selector, err)
	}
	got := make(map[string]PublishTarget, len(targets))
	for _, target := range targets {
		got[target.Conversation.ConversationID] = target
	}
	if len(got) != len(targets) {
		t.Fatalf("ListPublishTargets(%s) = %#v, want one target per conversation", selector, targets)
	}
	return got
}

// publish runs HandleOutbound for selector on ref with resolve as its session
// selector resolver, and returns its error.
func (c publishTargetCity) publish(t *testing.T, selector string, ref ConversationRef, resolve SessionSelectorResolver) error {
	t.Helper()
	adapter, _, deps := newOutboundDepsFor(c.fabric, ref)
	deps.ResolveSessionSelector = resolve
	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    selector,
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil && len(adapter.publishs) != 1 {
		t.Fatalf("adapter publishes for %s = %d, want 1", ref.ConversationID, len(adapter.publishs))
	}
	return err
}

func roomRef(id string) ConversationRef {
	ref := seatKeyedRoomRef()
	ref.ConversationID = id
	return ref
}

func threadRef(id string) ConversationRef {
	ref := testConversationRef()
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
			got := city.targets(t, selector, city.resolve)
			if len(got) != 3 {
				t.Fatalf("targets = %#v, want one each for %s, %s and %s", got, thread.ConversationID, open.ConversationID, bound.ConversationID)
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

			for _, target := range got {
				if err := city.publish(t, selector, target.Conversation, city.resolve); err != nil {
					t.Fatalf("HandleOutbound(%s) for listed target: %v", target.Conversation.ConversationID, err)
				}
			}
			if err := city.publish(t, selector, foreign, city.resolve); err == nil {
				t.Fatalf("HandleOutbound(%s) accepted a room bound to another session", foreign.ConversationID)
			}
		})
	}

	got := city.targets(t, city.otherID, city.resolve)
	if target, ok := got[foreign.ConversationID]; len(got) != 1 || !ok || target.Route != PublishRouteBinding {
		t.Fatalf("ListPublishTargets(other) = %#v, want only its binding on %s", got, foreign.ConversationID)
	}
}

// TestListPublishTargets_AgentBindingsMatchOutbound covers agent-bound
// conversations: one is listed, as a direct conversation or as a room the
// session participates in, exactly when its agent resolves, through the
// resolver HandleOutbound authorizes with, to the querying live session, and
// HandleOutbound accepts a publish from that session to every listed one and
// to no other.
func TestListPublishTargets_AgentBindingsMatchOutbound(t *testing.T) {
	city := newPublishTargetCity(t)
	// A named session carries its configured identity, the name an agent
	// binding stores, as its alias.
	helperID := makeSessionBeadWith(t, city.sessions, map[string]string{"session_name": "rig--helper", "alias": "rig/helper"})
	makeSessionBeadWith(t, city.sessions, map[string]string{"session_name": "rig--other-agent", "alias": "rig/other-agent"})

	direct := city.bindAgent(t, threadRef("dm-helper"), "rig/helper")
	room := roomRef("room-bound-to-my-agent")
	city.joinRoom(t, room, helperID)
	roomBinding := city.bindAgent(t, room, "rig/helper")

	otherRoom := roomRef("room-bound-to-other-agent")
	city.joinRoom(t, otherRoom, helperID)
	refused := []ConversationRef{
		city.bindAgent(t, threadRef("dm-other-agent"), "rig/other-agent").Conversation,
		city.bindAgent(t, threadRef("dm-no-live-session"), "rig/asleep").Conversation,
		city.bindAgent(t, otherRoom, "rig/other-agent").Conversation,
	}

	want := map[string]PublishTarget{
		direct.Conversation.ConversationID: {Conversation: direct.Conversation, Route: PublishRouteBinding, BindingID: direct.ID, SessionID: helperID},
		room.ConversationID:                {Conversation: room, Route: PublishRouteBinding, BindingID: roomBinding.ID, SessionID: helperID},
	}
	for _, selector := range []string{helperID, "rig/helper", "rig--helper"} {
		t.Run(selector, func(t *testing.T) {
			got := city.targets(t, selector, city.resolve)
			if !maps.Equal(got, want) {
				t.Fatalf("targets = %#v, want %#v", got, want)
			}
			for _, target := range got {
				if err := city.publish(t, selector, target.Conversation, city.resolve); err != nil {
					t.Fatalf("HandleOutbound(%s) for listed target: %v", target.Conversation.ConversationID, err)
				}
			}
			for _, ref := range refused {
				if err := city.publish(t, selector, ref, city.resolve); err == nil {
					t.Fatalf("HandleOutbound(%s) accepted an agent-bound conversation discovery omits", ref.ConversationID)
				}
			}
		})
	}

	t.Run("agent resolving ambiguously", func(t *testing.T) {
		resolve := func(ctx context.Context, selector string) (string, error) {
			if selector == "rig/helper" {
				return "", session.ErrAmbiguous
			}
			return city.resolve(ctx, selector)
		}
		if got := city.targets(t, helperID, resolve); len(got) != 0 {
			t.Fatalf("targets = %#v, want none", got)
		}
		if err := city.publish(t, helperID, direct.Conversation, resolve); err == nil {
			t.Fatal("HandleOutbound accepted an agent binding whose agent resolves ambiguously")
		}
	})

	t.Run("without a resolver", func(t *testing.T) {
		if got := city.targets(t, helperID, nil); len(got) != 0 {
			t.Fatalf("targets = %#v, want none", got)
		}
		if err := city.publish(t, helperID, direct.Conversation, nil); err == nil {
			t.Fatal("HandleOutbound accepted an agent binding without a resolver")
		}
	})
}

// TestListPublishTargets_SessionBindingOwnedAsOutboundDecides covers the 1:1
// owner rule discovery shares with HandleOutbound: a binding stored under
// another address of the caller's live session is listed only when the
// resolver confirms both name that session, so a caller the resolver does not
// resolve (a named session whose identity left the config, say) is offered no
// binding HandleOutbound refuses.
func TestListPublishTargets_SessionBindingOwnedAsOutboundDecides(t *testing.T) {
	city := newPublishTargetCity(t)
	thread := city.bind(t, testConversationRef(), "wk").Conversation

	got := city.targets(t, city.liveID, city.resolve)
	if target, ok := got[thread.ConversationID]; len(got) != 1 || !ok || target.Route != PublishRouteBinding {
		t.Fatalf("targets = %#v, want the alias-keyed binding on %s", got, thread.ConversationID)
	}
	if err := city.publish(t, city.liveID, thread, city.resolve); err != nil {
		t.Fatalf("HandleOutbound(listed binding): %v", err)
	}

	callerNotResolved := func(ctx context.Context, selector string) (string, error) {
		if selector == city.liveID {
			return "", session.ErrSessionNotFound
		}
		return city.resolve(ctx, selector)
	}
	for name, resolve := range map[string]SessionSelectorResolver{
		"caller not resolved": callerNotResolved,
		"without a resolver":  nil,
	} {
		t.Run(name, func(t *testing.T) {
			if got := city.targets(t, city.liveID, resolve); len(got) != 0 {
				t.Fatalf("targets = %#v, want none", got)
			}
			if err := city.publish(t, city.liveID, thread, resolve); err == nil {
				t.Fatal("HandleOutbound accepted a binding discovery omits")
			}
			if got := city.targets(t, "wk", resolve); len(got) != 1 {
				t.Fatalf("targets(exact owner selector) = %#v, want the binding", got)
			}
		})
	}
}

// TestListPublishTargets_FailsClosedOnResolverError covers a resolver failure
// other than not-found or ambiguous: discovery returns a safe operation error
// that names no selector instead of a partial list.
func TestListPublishTargets_FailsClosedOnResolverError(t *testing.T) {
	city := newPublishTargetCity(t)
	city.bindAgent(t, threadRef("dm-worker"), "rig/worker")
	resolve := func(context.Context, string) (string, error) {
		return "", unsafeSessionDirectoryError("rig/worker", city.liveID)
	}

	_, err := city.fabric.Bindings.ListPublishTargets(context.Background(), city.liveID, resolve)
	requireSessionDirectoryFailure(t, err, "resolve publish target session", "rig/worker", city.liveID)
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

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), "rig/worker", nil)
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

	got := city.targets(t, city.liveID, city.resolve)
	if target, ok := got[room.ConversationID]; len(got) != 1 || !ok || target.Route != PublishRouteGroup || target.GroupID != group.ID || target.ParticipantID != participant.ID {
		t.Fatalf("targets = %#v, want one group target for group %s participant %s", got, group.ID, participant.ID)
	}
}

// TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent covers the
// binding-first rule: a room whose root conversation carries an active binding
// owned by another session, or bound to an agent that does not resolve to the
// queried session, is omitted even though the queried session participates in
// it.
func TestListPublishTargets_ExcludesRoomBoundToOtherSessionOrAgent(t *testing.T) {
	city := newPublishTargetCity(t)

	boundToSession := roomRef("room-bound-to-session")
	city.joinRoom(t, boundToSession, city.liveID)
	city.bind(t, boundToSession, city.otherID)

	boundToAgent := roomRef("room-bound-to-agent")
	city.joinRoom(t, boundToAgent, city.liveID)
	city.bindAgent(t, boundToAgent, "worker-agent")

	if got := city.targets(t, city.liveID, city.resolve); len(got) != 0 {
		t.Fatalf("targets = %#v, want none: both rooms are bound to other targets", got)
	}
}
