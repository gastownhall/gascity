package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/session"
)

// extmsgSeatRoom is a room whose participant was upserted under a seat
// selector before its session existed, so the participant and its transcript
// membership stay keyed by the seat while the session that later materialized
// under that name (asleep) presents its live bead ID.
type extmsgSeatRoom struct {
	fs          *fakeState
	srv         *Server
	services    extmsg.Services
	ref         extmsg.ConversationRef
	group       extmsg.ConversationGroupRecord
	participant extmsg.ConversationGroupParticipant
	seat        string
	liveID      string
}

func newExtmsgSeatRoom(t *testing.T) extmsgSeatRoom {
	t.Helper()
	fs := newSessionFakeState(t)
	room := extmsgSeatRoom{
		fs:       fs,
		srv:      New(fs),
		services: extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore)),
		ref: extmsg.ConversationRef{
			ScopeID:        "guild-1",
			Provider:       "discord",
			AccountID:      "acct-1",
			ConversationID: "room-1",
			Kind:           extmsg.ConversationRoom,
		},
		seat: "myrig/seat",
	}
	fs.extmsgSvc = &room.services
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}
	var err error
	room.group, err = room.services.Groups.EnsureGroup(context.Background(), caller, extmsg.EnsureGroupInput{
		RootConversation: room.ref,
		Mode:             extmsg.GroupModeLauncher,
		DefaultHandle:    "worker",
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	room.participant, err = room.services.Groups.UpsertParticipant(context.Background(), caller, extmsg.UpsertParticipantInput{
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
	room.liveID = createTestSessionBead(t, fs.cityBeadStore, map[string]string{
		"session_name": room.seat,
		"state":        string(session.StateAsleep),
	}, "seat session").ID
	return room
}

func (r extmsgSeatRoom) appendInbound(t *testing.T, providerMessageID string) extmsg.ConversationTranscriptRecord {
	t.Helper()
	entry, err := r.services.Transcript.Append(context.Background(), extmsg.AppendTranscriptInput{
		Caller:            extmsg.Caller{Kind: extmsg.CallerAdapter, ID: "adapter", Provider: r.ref.Provider, AccountID: r.ref.AccountID},
		Conversation:      r.ref,
		Kind:              extmsg.TranscriptMessageInbound,
		Provenance:        extmsg.TranscriptProvenanceLive,
		ProviderMessageID: providerMessageID,
		Text:              "hello",
	})
	if err != nil {
		t.Fatalf("Append(%s): %v", providerMessageID, err)
	}
	return entry
}

func listExtmsgMembershipBeads(t *testing.T, store beads.Store) []beads.Bead {
	t.Helper()
	items, err := store.List(beads.ListQuery{Label: "gc:extmsg-membership", IncludeClosed: true})
	if err != nil {
		t.Fatalf("list membership beads: %v", err)
	}
	return items
}

func TestHandleExtMsgTranscriptAckSeatKeyedMembershipByLiveBeadID(t *testing.T) {
	room := newExtmsgSeatRoom(t)
	entry := room.appendInbound(t, "msg-n")
	before := listExtmsgMembershipBeads(t, room.fs.cityBeadStore)

	body, err := json.Marshal(map[string]any{
		"conversation": room.ref,
		"session_id":   room.liveID,
		"sequence":     entry.Sequence,
	})
	if err != nil {
		t.Fatalf("marshal ack body: %v", err)
	}
	req := newPostRequest(cityURL(room.fs, "/extmsg/transcript/ack"), strings.NewReader(string(body)))
	rec := httptest.NewRecorder()
	room.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("ack status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}

	memberships, err := room.services.Transcript.ListMemberships(context.Background(), extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}, room.ref)
	if err != nil {
		t.Fatalf("ListMemberships: %v", err)
	}
	if len(memberships) != 1 || memberships[0].SessionID != room.seat || memberships[0].LastReadSequence != entry.Sequence {
		t.Fatalf("memberships = %+v, want the seat-keyed membership read up to %d", memberships, entry.Sequence)
	}
	after := listExtmsgMembershipBeads(t, room.fs.cityBeadStore)
	if len(after) != len(before) {
		t.Fatalf("membership beads = %d after ack, want %d (no membership created)", len(after), len(before))
	}
}

func TestHandleExtMsgPublishTargetsFindsSeatKeyedRoomByLiveBeadID(t *testing.T) {
	room := newExtmsgSeatRoom(t)

	req := httptest.NewRequest(http.MethodGet, cityURL(room.fs, "/extmsg/publish-targets?session_id=")+url.QueryEscape(room.liveID), nil)
	rec := httptest.NewRecorder()
	room.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish-targets status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []extmsg.PublishTarget `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode publish-targets: %v", err)
	}
	if len(resp.Items) != 1 {
		t.Fatalf("publish-targets items = %#v, want exactly one", resp.Items)
	}
	got := resp.Items[0]
	if got.Route != extmsg.PublishRouteGroup || got.Conversation != room.ref || got.GroupID != room.group.ID || got.ParticipantID != room.participant.ID || got.Handle != room.participant.Handle {
		t.Fatalf("publish target = %#v, want group route on %+v for participant %s (%s) in %s", got, room.ref, room.participant.ID, room.participant.Handle, room.group.ID)
	}
}

// listExtMsgPublishTargetConversations returns the conversations
// GET /extmsg/publish-targets lists for selector, keyed by conversation ID.
func listExtMsgPublishTargetConversations(t *testing.T, fs *fakeState, srv *Server, selector string) map[string]extmsg.ConversationRef {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, cityURL(fs, "/extmsg/publish-targets?session_id=")+url.QueryEscape(selector), nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("publish-targets(%s) status = %d, want 200; body: %s", selector, rec.Code, rec.Body.String())
	}
	var resp struct {
		Items []extmsg.PublishTarget `json:"items"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
		t.Fatalf("decode publish-targets(%s): %v", selector, err)
	}
	got := make(map[string]extmsg.ConversationRef, len(resp.Items))
	for _, item := range resp.Items {
		got[item.Conversation.ConversationID] = item.Conversation
	}
	return got
}

// TestHandleExtMsgPublishTargetsMatchOutboundThroughServerResolver walks
// GET /extmsg/publish-targets → POST /extmsg/outbound through the server's own
// session selector resolver, for a named session's live bead ID and for its
// configured identity: every conversation listed publishes (an agent binding,
// a room bound to the agent, a 1:1 binding stored under the configured
// identity and a room joined under it), and a conversation bound to another
// session is neither listed nor accepted.
func TestHandleExtMsgPublishTargetsMatchOutboundThroughServerResolver(t *testing.T) {
	fs, srv, services, agentThread := newExtMsgAgentBindingFixture(t)
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}
	liveID, err := srv.resolveSessionIDMaterializingNamed(beadstest.Sessions(fs.cityBeadStore), "myrig/worker")
	if err != nil {
		t.Fatalf("materialize myrig/worker: %v", err)
	}
	imposter := createTestSession(t, fs.cityBeadStore, fs.sp, "Imposter")
	conversation := func(id string, kind extmsg.ConversationKind) extmsg.ConversationRef {
		ref := agentThread
		ref.ConversationID = id
		ref.Kind = kind
		return ref
	}
	bind := func(ref extmsg.ConversationRef, input extmsg.BindInput) {
		t.Helper()
		input.Conversation = ref
		input.Now = time.Now().UTC()
		if _, err := services.Bindings.Bind(context.Background(), caller, input); err != nil {
			t.Fatalf("Bind(%s): %v", ref.ConversationID, err)
		}
	}
	join := func(ref extmsg.ConversationRef, sessionID string) {
		t.Helper()
		group, err := services.Groups.EnsureGroup(context.Background(), caller, extmsg.EnsureGroupInput{
			RootConversation: ref,
			Mode:             extmsg.GroupModeLauncher,
			DefaultHandle:    "worker",
		})
		if err != nil {
			t.Fatalf("EnsureGroup(%s): %v", ref.ConversationID, err)
		}
		if _, err := services.Groups.UpsertParticipant(context.Background(), caller, extmsg.UpsertParticipantInput{
			GroupID:   group.ID,
			Handle:    "worker",
			SessionID: sessionID,
			Public:    true,
		}); err != nil {
			t.Fatalf("UpsertParticipant(%s): %v", ref.ConversationID, err)
		}
	}

	bind(agentThread, extmsg.BindInput{AgentName: "myrig/worker"})
	agentRoom := conversation("room-agent", extmsg.ConversationRoom)
	join(agentRoom, liveID)
	bind(agentRoom, extmsg.BindInput{AgentName: "myrig/worker"})
	identityThread := conversation("thread-identity", extmsg.ConversationThread)
	bind(identityThread, extmsg.BindInput{SessionID: "myrig/worker"})
	seatRoom := conversation("room-seat", extmsg.ConversationRoom)
	join(seatRoom, "myrig/worker")
	foreign := conversation("thread-foreign", extmsg.ConversationThread)
	bind(foreign, extmsg.BindInput{SessionID: imposter.ID})

	want := []string{agentThread.ConversationID, agentRoom.ConversationID, identityThread.ConversationID, seatRoom.ConversationID}
	for _, selector := range []string{liveID, "myrig/worker"} {
		got := listExtMsgPublishTargetConversations(t, fs, srv, selector)
		if len(got) != len(want) {
			t.Fatalf("publish-targets(%s) = %v, want %v", selector, got, want)
		}
		for _, id := range want {
			ref, ok := got[id]
			if !ok {
				t.Fatalf("publish-targets(%s) = %v, want %s listed", selector, got, id)
			}
			rec := postExtMsg(t, fs, srv, "/extmsg/outbound", map[string]any{
				"session_id":   selector,
				"conversation": conversationBody(ref),
				"text":         "hello from " + selector,
			})
			if rec.Code != http.StatusOK {
				t.Fatalf("outbound(%s, %s) status = %d, want 200; body: %s", selector, id, rec.Code, rec.Body.String())
			}
		}
		rec := postExtMsg(t, fs, srv, "/extmsg/outbound", map[string]any{
			"session_id":   selector,
			"conversation": conversationBody(foreign),
			"text":         "not my conversation",
		})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("outbound(%s, foreign) status = %d, want %d; body: %s", selector, rec.Code, http.StatusUnprocessableEntity, rec.Body.String())
		}
	}
}

func TestHandleExtMsgBindingListStaysExactForRoomParticipants(t *testing.T) {
	room := newExtmsgSeatRoom(t)
	ownerID := createTestSessionBead(t, room.fs.cityBeadStore, map[string]string{
		"session_name": "myrig/owner",
	}, "owner session").ID
	thread := extmsg.ConversationRef{
		ScopeID:        "guild-1",
		Provider:       "discord",
		AccountID:      "acct-1",
		ConversationID: "thread-1",
		Kind:           extmsg.ConversationThread,
	}
	binding, err := room.services.Bindings.Bind(context.Background(), extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}, extmsg.BindInput{
		Conversation: thread,
		SessionID:    ownerID,
	})
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}

	list := func(sessionID string) []extmsg.SessionBindingRecord {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, cityURL(room.fs, "/extmsg/bindings?session_id=")+url.QueryEscape(sessionID), nil)
		rec := httptest.NewRecorder()
		room.srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("bindings(%s) status = %d, want 200; body: %s", sessionID, rec.Code, rec.Body.String())
		}
		var resp struct {
			Items []extmsg.SessionBindingRecord `json:"items"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode bindings(%s): %v", sessionID, err)
		}
		if resp.Items == nil {
			t.Fatalf("bindings(%s) items = null, want []", sessionID)
		}
		return resp.Items
	}

	if items := list(room.liveID); len(items) != 0 {
		t.Fatalf("bindings(room participant) = %#v, want []", items)
	}
	if items := list(ownerID); len(items) != 1 || items[0].ID != binding.ID || items[0].Conversation != thread {
		t.Fatalf("bindings(owner) = %#v, want exactly binding %s", items, binding.ID)
	}
}
