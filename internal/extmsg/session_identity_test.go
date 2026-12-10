package extmsg

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

// makeSessionBeadWith creates an open session bead with the given metadata and
// returns its bead ID.
func makeSessionBeadWith(t *testing.T, store beads.Store, metadata map[string]string) string {
	t.Helper()
	b, err := store.Create(beads.Bead{
		Title:    "session " + metadata["session_name"],
		Type:     session.BeadType,
		Labels:   []string{session.LabelSession},
		Metadata: metadata,
	})
	if err != nil {
		t.Fatalf("create session bead %v: %v", metadata, err)
	}
	return b.ID
}

// errorSessionDirectory answers every lookup with ErrAmbiguous or a backend
// error, to pin how the identity rule treats indeterminate directories.
type errorSessionDirectory struct {
	err error
}

func (d errorSessionDirectory) ResolveAddress(string, bool) (session.Info, error) {
	return session.Info{}, d.err
}

func (d errorSessionDirectory) ResolveMailboxAddress(string, bool) (session.Info, error) {
	return session.Info{}, d.err
}

func (d errorSessionDirectory) ListAddresses(bool) ([]session.Info, error) {
	return nil, d.err
}

func TestResolveSessionIdentity(t *testing.T) {
	store := beads.NewMemStore()
	directory := session.NewStore(beads.SessionStore{Store: store})
	liveID := makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/worker", "alias": "wk"})
	collidingID := makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/other", "alias": "rig/third"})
	makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/third"})
	closedID := makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/closed"})
	if err := store.Close(closedID); err != nil {
		t.Fatalf("close session: %v", err)
	}
	retiredID := makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/retired"})
	if err := store.SetMetadataBatch(retiredID, map[string]string(session.RetireNamedSessionPatch(testNow(), "test", ""))); err != nil {
		t.Fatalf("retire session: %v", err)
	}

	cases := []struct {
		name      string
		directory session.AddressDirectory
		selector  string
		want      []string
	}{
		{name: "bead id", directory: directory, selector: liveID, want: []string{liveID, "rig/worker", "wk"}},
		{name: "session name", directory: directory, selector: " rig/worker ", want: []string{"rig/worker", liveID, "wk"}},
		{name: "alias", directory: directory, selector: "wk", want: []string{"wk", liveID, "rig/worker"}},
		{name: "alias colliding with another session name is dropped", directory: directory, selector: collidingID, want: []string{collidingID, "rig/other"}},
		{name: "not found", directory: directory, selector: "rig/missing", want: []string{"rig/missing"}},
		{name: "closed", directory: directory, selector: closedID, want: []string{closedID}},
		{name: "identity released", directory: directory, selector: retiredID, want: []string{retiredID}},
		{name: "ambiguous", directory: errorSessionDirectory{err: session.ErrAmbiguous}, selector: "rig/worker", want: []string{"rig/worker"}},
		{name: "nil directory", directory: nil, selector: "rig/worker", want: []string{"rig/worker"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveSessionIdentity(tc.directory, tc.selector)
			if err != nil {
				t.Fatalf("resolveSessionIdentity: %v", err)
			}
			if !slices.Equal(got.keys, tc.want) {
				t.Fatalf("keys = %#v, want %#v", got.keys, tc.want)
			}
		})
	}

	t.Run("directory error", func(t *testing.T) {
		const sensitive = "rig/sensitive-seat"
		_, err := resolveSessionIdentity(errorSessionDirectory{err: unsafeSessionDirectoryError(sensitive)}, sensitive)
		requireSessionDirectoryFailure(t, err, "resolve session identity", sensitive)
	})

	t.Run("empty live id", func(t *testing.T) {
		_, err := resolveSessionIdentity(emptyIDDirectory{}, "rig/worker")
		if !errors.Is(err, ErrInvariantViolation) {
			t.Fatalf("error = %v, want ErrInvariantViolation", err)
		}
	})
}

type emptyIDDirectory struct{ errorSessionDirectory }

func (emptyIDDirectory) ResolveAddress(string, bool) (session.Info, error) {
	return session.Info{ID: " "}, nil
}

// seatKeyedRoom is a room whose only participant was upserted under a seat
// selector before its session existed, so the participant and its transcript
// membership are keyed by the seat while the session that later materialized
// under that name (asleep) reads by its live bead ID.
type seatKeyedRoom struct {
	fabric      Services
	messaging   *beads.MemStore
	sessions    *beads.MemStore
	directory   *switchableSessionDirectory
	ref         ConversationRef
	group       ConversationGroupRecord
	participant ConversationGroupParticipant
	seat        string
	liveID      string
}

func seatKeyedRoomRef() ConversationRef {
	return ConversationRef{
		ScopeID:        "guild-1",
		Provider:       "discord",
		AccountID:      "acct-1",
		ConversationID: "room-1",
		Kind:           ConversationRoom,
	}
}

func newSeatKeyedRoom(t *testing.T) seatKeyedRoom {
	t.Helper()
	freezeTestClock(t)
	room := seatKeyedRoom{
		messaging: beads.NewMemStore(),
		sessions:  beads.NewMemStore(),
		ref:       seatKeyedRoomRef(),
		seat:      "rig/sensitive-seat",
	}
	room.directory = &switchableSessionDirectory{delegate: session.NewStore(beads.SessionStore{Store: room.sessions})}
	fabric, err := NewServicesWithSessionDirectory(beadstest.Mail(room.messaging), room.directory)
	if err != nil {
		t.Fatalf("NewServicesWithSessionDirectory: %v", err)
	}
	room.fabric = fabric
	room.group, err = fabric.Groups.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: room.ref,
		Mode:             GroupModeLauncher,
		DefaultHandle:    "worker",
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	room.participant, err = fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   room.group.ID,
		Handle:    "worker",
		SessionID: room.seat,
		Public:    true,
	})
	if err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	if room.participant.SessionID != room.seat || room.participant.SessionName != "" {
		t.Fatalf("participant = %+v, want seat-keyed with no session_name", room.participant)
	}
	room.liveID = makeSessionBeadWith(t, room.sessions, map[string]string{
		"session_name": room.seat,
		"state":        string(session.StateAsleep),
	})
	return room
}

func (r seatKeyedRoom) appendInbound(t *testing.T, providerMessageID string) ConversationTranscriptRecord {
	t.Helper()
	entry, err := r.fabric.Transcript.Append(context.Background(), AppendTranscriptInput{
		Caller:            testAdapterCaller(),
		Conversation:      r.ref,
		Kind:              TranscriptMessageInbound,
		Provenance:        TranscriptProvenanceLive,
		ProviderMessageID: providerMessageID,
		Text:              "hello " + providerMessageID,
		CreatedAt:         testNow(),
	})
	if err != nil {
		t.Fatalf("Append(%s): %v", providerMessageID, err)
	}
	return entry
}

func TestTranscriptListBackfill_SeatKeyedMembershipReadByLiveBeadID(t *testing.T) {
	room := newSeatKeyedRoom(t)
	entry := room.appendInbound(t, "msg-n")

	got, err := room.fabric.Transcript.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: room.ref,
		SessionID:    room.liveID,
	})
	if err != nil {
		t.Fatalf("ListBackfill(live bead ID): %v", err)
	}
	if len(got) != 1 || got[0].Sequence != entry.Sequence || got[0].ProviderMessageID != "msg-n" {
		t.Fatalf("ListBackfill(live bead ID) = %#v, want the entry at sequence %d", got, entry.Sequence)
	}

	unrelatedID := makeSessionBeadWith(t, room.sessions, map[string]string{"session_name": "rig/unrelated"})
	if _, err := room.fabric.Transcript.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: room.ref,
		SessionID:    unrelatedID,
	}); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("ListBackfill(unrelated session) error = %v, want ErrMembershipNotFound", err)
	}
}

// fixedInboundAdapter normalizes every inbound payload to one message.
type fixedInboundAdapter struct {
	*stubAdapter
	msg ExternalInboundMessage
}

func (a fixedInboundAdapter) VerifyAndNormalizeInbound(context.Context, InboundPayload) (*ExternalInboundMessage, error) {
	msg := a.msg
	return &msg, nil
}

func membershipSnapshot(t *testing.T, store beads.Store) map[string]beads.Bead {
	t.Helper()
	items, err := store.List(beads.ListQuery{Label: "gc:extmsg-membership", IncludeClosed: true})
	if err != nil {
		t.Fatalf("list membership beads: %v", err)
	}
	out := make(map[string]beads.Bead, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out
}

func TestHandleInbound_RoomWithSeatKeyedParticipantsCreatesNoMemberships(t *testing.T) {
	room := newSeatKeyedRoom(t)
	if _, err := room.fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   room.group.ID,
		Handle:    "second",
		SessionID: "rig/second-seat",
		Public:    true,
	}); err != nil {
		t.Fatalf("UpsertParticipant(second): %v", err)
	}
	before := membershipSnapshot(t, room.messaging)
	if len(before) == 0 {
		t.Fatal("seat-keyed room has no memberships; the fixture is not exercising routing over them")
	}

	key := AdapterKey{Provider: room.ref.Provider, AccountID: room.ref.AccountID}
	registry := NewAdapterRegistry()
	registry.Register(key, fixedInboundAdapter{
		stubAdapter: newStubAdapter("stub", room.ref),
		msg: ExternalInboundMessage{
			ProviderMessageID: "msg-inbound",
			Conversation:      room.ref,
			Actor:             ExternalActor{ID: "user-1", DisplayName: "User One"},
			Text:              "hello room",
			ReceivedAt:        testNow(),
		},
	})
	result, err := HandleInbound(context.Background(), InboundDeps{Services: room.fabric, Registry: registry}, key, InboundPayload{})
	if err != nil {
		t.Fatalf("HandleInbound: %v", err)
	}
	if result.GroupRoute == nil || result.TargetSessionID != room.seat {
		t.Fatalf("HandleInbound result = %+v, want a group route to %s", result, room.seat)
	}

	after := membershipSnapshot(t, room.messaging)
	if len(after) != len(before) {
		t.Fatalf("membership beads = %d after routing, want %d", len(after), len(before))
	}
	for id, want := range before {
		got, ok := after[id]
		if !ok || got.Status != want.Status || !maps.Equal(got.Metadata, want.Metadata) || !slices.Equal(got.Labels, want.Labels) {
			t.Fatalf("membership %s changed by routing: before %+v, after %+v", id, want, got)
		}
	}
}

func TestSeatKeyedRoomFailsClosedOnSessionDirectoryError(t *testing.T) {
	setup := func(t *testing.T) seatKeyedRoom {
		t.Helper()
		room := newSeatKeyedRoom(t)
		room.appendInbound(t, "msg-n")
		room.directory.err = unsafeSessionDirectoryError(room.seat, room.liveID)
		return room
	}

	t.Run("publish targets", func(t *testing.T) {
		room := setup(t)
		_, err := room.fabric.Bindings.ListPublishTargets(context.Background(), room.liveID, nil)
		requireSessionDirectoryFailure(t, err, "resolve session identity", room.seat, room.liveID)
	})

	t.Run("resolve outbound", func(t *testing.T) {
		room := setup(t)
		_, err := room.fabric.Groups.ResolveOutbound(context.Background(), room.ref, room.liveID)
		requireSessionDirectoryFailure(t, err, "resolve session identity", room.seat, room.liveID)
	})

	t.Run("list backfill", func(t *testing.T) {
		room := setup(t)
		_, err := room.fabric.Transcript.ListBackfill(context.Background(), ListBackfillInput{
			Caller:       testControllerCaller(),
			Conversation: room.ref,
			SessionID:    room.liveID,
		})
		requireSessionDirectoryFailure(t, err, "resolve session identity", room.seat, room.liveID)
	})

	t.Run("ack", func(t *testing.T) {
		room := setup(t)
		err := room.fabric.Transcript.Ack(context.Background(), AckMembershipInput{
			Caller:       testControllerCaller(),
			Conversation: room.ref,
			SessionID:    room.liveID,
			Sequence:     1,
		})
		requireSessionDirectoryFailure(t, err, "resolve session identity", room.seat, room.liveID)
	})

	t.Run("ack by the exact stored key", func(t *testing.T) {
		room := setup(t)
		if err := room.fabric.Transcript.Ack(context.Background(), AckMembershipInput{
			Caller:       testControllerCaller(),
			Conversation: room.ref,
			SessionID:    room.seat,
			Sequence:     1,
		}); err != nil {
			t.Fatalf("Ack(exact stored key) with the directory down: %v", err)
		}
	})
}
