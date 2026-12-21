package extmsg

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// stubAdapter is a TransportAdapter that records Publish calls and returns a
// fixed receipt. It exists only for outbound_test.go; widen as needed.
type stubAdapter struct {
	mu       sync.Mutex
	name     string
	receipt  PublishReceipt
	publishs []PublishRequest
	err      error
}

func newStubAdapter(name string, ref ConversationRef) *stubAdapter {
	return &stubAdapter{
		name: name,
		receipt: PublishReceipt{
			MessageID:    "ext-msg-1",
			Conversation: ref,
			Delivered:    true,
		},
	}
}

func (a *stubAdapter) Name() string { return a.name }
func (a *stubAdapter) Capabilities() AdapterCapabilities {
	return AdapterCapabilities{}
}

func (a *stubAdapter) VerifyAndNormalizeInbound(_ context.Context, _ InboundPayload) (*ExternalInboundMessage, error) {
	return nil, errors.New("stubAdapter does not implement inbound")
}

func (a *stubAdapter) Publish(_ context.Context, req PublishRequest) (*PublishReceipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.err != nil {
		return nil, a.err
	}
	a.publishs = append(a.publishs, req)
	receipt := a.receipt
	receipt.Conversation = req.Conversation
	return &receipt, nil
}

func (a *stubAdapter) EnsureChildConversation(_ context.Context, _ ConversationRef, _ string) (*ConversationRef, error) {
	return nil, errors.New("stubAdapter does not implement child conversations")
}

type capturedEvent struct {
	Type    string
	Subject string
	Payload events.Payload
}

func newOutboundTestRig(t *testing.T) (Services, *stubAdapter, *[]capturedEvent, OutboundDeps) {
	t.Helper()
	store := beads.NewMemStore()
	fabric := NewServices(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()
	adapter := newStubAdapter("stub", ref)
	reg := NewAdapterRegistry()
	reg.Register(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID}, adapter)
	captured := make([]capturedEvent, 0)
	emit := func(eventType, subject string, payload events.Payload) {
		captured = append(captured, capturedEvent{Type: eventType, Subject: subject, Payload: payload})
	}
	deps := OutboundDeps{Services: fabric, Registry: reg, EmitEvent: emit}
	return fabric, adapter, &captured, deps
}

func TestHandleOutbound_BindingPathUnchanged(t *testing.T) {
	freezeTestClock(t)
	fabric, adapter, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	binding, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "sess-bound",
		Now:          testNow(),
	})
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}

	result, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-bound",
		Conversation: ref,
		Text:         "hello",
	})
	if err != nil {
		t.Fatalf("HandleOutbound: %v", err)
	}
	if !result.Receipt.Delivered {
		t.Fatalf("Receipt.Delivered = false, want true")
	}
	if len(adapter.publishs) != 1 {
		t.Fatalf("adapter publishes = %d, want 1", len(adapter.publishs))
	}
	if adapter.publishs[0].SessionID != "sess-bound" {
		t.Fatalf("adapter publish SessionID = %q, want sess-bound", adapter.publishs[0].SessionID)
	}
	if result.DeliveryContext == nil {
		t.Fatalf("DeliveryContext = nil, want recorded")
	}
	if result.DeliveryContext.SessionID != "sess-bound" {
		t.Fatalf("DeliveryContext.SessionID = %q, want sess-bound", result.DeliveryContext.SessionID)
	}
	if result.DeliveryContext.BindingGeneration != binding.BindingGeneration {
		t.Fatalf("DeliveryContext.BindingGeneration = %d, want %d",
			result.DeliveryContext.BindingGeneration, binding.BindingGeneration)
	}
	if len(*captured) != 1 {
		t.Fatalf("captured events = %d, want 1", len(*captured))
	}
	if (*captured)[0].Type != events.ExtMsgOutbound {
		t.Fatalf("event type = %q, want %q", (*captured)[0].Type, events.ExtMsgOutbound)
	}
	if (*captured)[0].Subject != "sess-bound" {
		t.Fatalf("event subject = %q, want sess-bound", (*captured)[0].Subject)
	}
}

func TestHandleOutbound_RoomBoundParticipantPublishes(t *testing.T) {
	freezeTestClock(t)
	fabric, adapter, _, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	group, err := fabric.Groups.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "sess-room",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	result, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-room",
		Conversation: ref,
		Text:         "hello",
	})
	if err != nil {
		t.Fatalf("HandleOutbound: %v", err)
	}
	if !result.Receipt.Delivered {
		t.Fatalf("Receipt.Delivered = false, want true")
	}
	if len(adapter.publishs) != 1 {
		t.Fatalf("adapter publishes = %d, want 1", len(adapter.publishs))
	}
	// Delivery context is binding-only; group fallback path skips it.
	if result.DeliveryContext != nil {
		t.Fatalf("DeliveryContext = %#v, want nil on group path", result.DeliveryContext)
	}
	// Transcript append remains the authoritative outbound record on the group path.
	if result.TranscriptEntry == nil {
		t.Fatalf("TranscriptEntry = nil, want appended")
	}
	if result.TranscriptEntry.SourceSessionID != "sess-room" {
		t.Fatalf("TranscriptEntry.SourceSessionID = %q, want sess-room", result.TranscriptEntry.SourceSessionID)
	}
}

func TestHandleOutbound_RoomBoundNonParticipantRejected(t *testing.T) {
	freezeTestClock(t)
	fabric, adapter, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	group, err := fabric.Groups.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "sess-room",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	_, err = HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-stranger",
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil {
		t.Fatalf("HandleOutbound(non-participant) error = nil, want rejection")
	}
	// Preserve historical error contract used by API tier (422) and external callers.
	if !strings.Contains(err.Error(), "no active binding for conversation") {
		t.Fatalf("HandleOutbound(non-participant) error = %v, want 'no active binding for conversation' substring", err)
	}
	if len(adapter.publishs) != 0 {
		t.Fatalf("adapter publishes = %d, want 0 on rejection", len(adapter.publishs))
	}
	if len(*captured) != 0 {
		t.Fatalf("captured events = %d, want 0 on rejection", len(*captured))
	}
}

func TestHandleOutbound_NoBindingNoGroupReturnsActiveBindingError(t *testing.T) {
	freezeTestClock(t)
	_, adapter, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-x",
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil {
		t.Fatalf("HandleOutbound error = nil, want 'no active binding'")
	}
	if !strings.Contains(err.Error(), "no active binding for conversation") {
		t.Fatalf("HandleOutbound error = %v, want 'no active binding for conversation' substring", err)
	}
	if len(adapter.publishs) != 0 {
		t.Fatalf("adapter publishes = %d, want 0", len(adapter.publishs))
	}
	if len(*captured) != 0 {
		t.Fatalf("captured events = %d, want 0", len(*captured))
	}
}

func TestHandleOutbound_NoBindingEmptySessionReturnsActiveBindingError(t *testing.T) {
	freezeTestClock(t)
	_, adapter, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "",
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil {
		t.Fatalf("HandleOutbound error = nil, want 'no active binding'")
	}
	if !strings.Contains(err.Error(), "no active binding for conversation") {
		t.Fatalf("HandleOutbound error = %v, want 'no active binding for conversation' substring", err)
	}
	if len(adapter.publishs) != 0 {
		t.Fatalf("adapter publishes = %d, want 0", len(adapter.publishs))
	}
	if len(*captured) != 0 {
		t.Fatalf("captured events = %d, want 0", len(*captured))
	}
}

func TestHandleOutbound_GroupRouteEmitsEventOnPublishingSession(t *testing.T) {
	freezeTestClock(t)
	fabric, _, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	group, err := fabric.Groups.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "sess-room",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	if _, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-room",
		Conversation: ref,
		Text:         "hello",
	}); err != nil {
		t.Fatalf("HandleOutbound: %v", err)
	}
	if len(*captured) != 1 {
		t.Fatalf("captured events = %d, want 1", len(*captured))
	}
	if (*captured)[0].Type != events.ExtMsgOutbound {
		t.Fatalf("event type = %q, want %q", (*captured)[0].Type, events.ExtMsgOutbound)
	}
	// Subject is the publishing session (the participant), not a binding session.
	if (*captured)[0].Subject != "sess-room" {
		t.Fatalf("event subject = %q, want sess-room (publishing session)", (*captured)[0].Subject)
	}
}

func TestHandleOutbound_BindingMismatchRejected(t *testing.T) {
	freezeTestClock(t)
	fabric, adapter, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "sess-owner",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-other",
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil {
		t.Fatalf("HandleOutbound(mismatched session) error = nil, want rejection")
	}
	if !strings.Contains(err.Error(), "does not own binding") {
		t.Fatalf("HandleOutbound(mismatched session) error = %v, want 'does not own binding' substring", err)
	}
	if len(adapter.publishs) != 0 {
		t.Fatalf("adapter publishes = %d, want 0 on rejection", len(adapter.publishs))
	}
	// The rejection is no longer silent: a structured mismatch warning fires
	// so the cross-wire is observable (RCA gc-5aie6). No outbound event,
	// because nothing was published.
	if len(*captured) != 1 {
		t.Fatalf("captured events = %d, want 1 (mismatch warning) on rejection", len(*captured))
	}
	ev := (*captured)[0]
	if ev.Type != events.ExtMsgOutboundChannelMismatch {
		t.Fatalf("event type = %q, want %q", ev.Type, events.ExtMsgOutboundChannelMismatch)
	}
	if ev.Subject != "sess-other" {
		t.Fatalf("event subject = %q, want sess-other (the posting session)", ev.Subject)
	}
	payload, ok := ev.Payload.(OutboundChannelMismatchPayload)
	if !ok {
		t.Fatalf("event payload type = %T, want OutboundChannelMismatchPayload", ev.Payload)
	}
	if payload.PostingSession != "sess-other" {
		t.Fatalf("payload.PostingSession = %q, want sess-other", payload.PostingSession)
	}
	if payload.OwnerSession != "sess-owner" {
		t.Fatalf("payload.OwnerSession = %q, want sess-owner", payload.OwnerSession)
	}
	if payload.ConversationID != ref.ConversationID {
		t.Fatalf("payload.ConversationID = %q, want %q", payload.ConversationID, ref.ConversationID)
	}
}

// TestHandleOutbound_OwnBindingNoMismatchEvent confirms the mismatch warning
// is scoped to genuine cross-wires: a session publishing into the channel it
// owns emits only the normal outbound event, never a mismatch warning.
func TestHandleOutbound_OwnBindingNoMismatchEvent(t *testing.T) {
	freezeTestClock(t)
	fabric, _, captured, deps := newOutboundTestRig(t)
	ref := testConversationRef()

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "sess-owner",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	if _, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "sess-owner",
		Conversation: ref,
		Text:         "hello",
	}); err != nil {
		t.Fatalf("HandleOutbound: %v", err)
	}
	for _, ev := range *captured {
		if ev.Type == events.ExtMsgOutboundChannelMismatch {
			t.Fatalf("unexpected mismatch warning on own-channel publish: %#v", ev)
		}
	}
}

// --- ResolveOutbound unit tests ---

func TestResolveOutbound_NoGroup(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	svc := NewGroupService(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()

	decision, err := svc.ResolveOutbound(context.Background(), ref, "sess-x")
	if err != nil {
		t.Fatalf("ResolveOutbound: %v", err)
	}
	if decision == nil {
		t.Fatal("ResolveOutbound = nil, want NoMatch decision")
	}
	if decision.Match != GroupRouteNoMatch {
		t.Fatalf("decision.Match = %q, want %q", decision.Match, GroupRouteNoMatch)
	}
}

func TestResolveOutbound_ParticipantMatch(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	svc := NewGroupService(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()

	group, err := svc.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := svc.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "sess-a",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	decision, err := svc.ResolveOutbound(context.Background(), ref, "sess-a")
	if err != nil {
		t.Fatalf("ResolveOutbound: %v", err)
	}
	if decision == nil {
		t.Fatal("ResolveOutbound = nil, want match decision")
	}
	if decision.Match != GroupRouteParticipantMatch {
		t.Fatalf("decision.Match = %q, want %q", decision.Match, GroupRouteParticipantMatch)
	}
	if decision.GroupID != group.ID {
		t.Fatalf("decision.GroupID = %q, want %q", decision.GroupID, group.ID)
	}
	if decision.Participant.SessionID != "sess-a" {
		t.Fatalf("decision.Participant.SessionID = %q, want sess-a", decision.Participant.SessionID)
	}
	if decision.Participant.Handle != "alpha" {
		t.Fatalf("decision.Participant.Handle = %q, want alpha", decision.Participant.Handle)
	}
}

func TestResolveOutbound_ParticipantMiss(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	svc := NewGroupService(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()

	group, err := svc.EnsureGroup(context.Background(), testControllerCaller(), EnsureGroupInput{
		RootConversation: ref,
		Mode:             GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	if _, err := svc.UpsertParticipant(context.Background(), testControllerCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "alpha",
		SessionID: "sess-a",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}

	decision, err := svc.ResolveOutbound(context.Background(), ref, "sess-stranger")
	if err != nil {
		t.Fatalf("ResolveOutbound: %v", err)
	}
	if decision == nil {
		t.Fatal("ResolveOutbound = nil, want NoMatch decision")
	}
	if decision.Match != GroupRouteNoMatch {
		t.Fatalf("decision.Match = %q, want %q", decision.Match, GroupRouteNoMatch)
	}
	if decision.GroupID != group.ID {
		t.Fatalf("decision.GroupID = %q, want %q (group exists, only participant missing)", decision.GroupID, group.ID)
	}
}

func TestResolveOutbound_EmptySessionRejected(t *testing.T) {
	freezeTestClock(t)
	store := beads.NewMemStore()
	svc := NewGroupService(beadstest.Mail(store), beadstest.Sessions(store))
	ref := testConversationRef()

	cases := []string{"", "   ", "\t"}
	for _, sessionID := range cases {
		t.Run("session_"+sessionID, func(t *testing.T) {
			_, err := svc.ResolveOutbound(context.Background(), ref, sessionID)
			if err == nil {
				t.Fatalf("ResolveOutbound(%q) error = nil, want ErrInvalidInput", sessionID)
			}
			if !errors.Is(err, ErrInvalidInput) {
				t.Fatalf("ResolveOutbound(%q) error = %v, want ErrInvalidInput", sessionID, err)
			}
		})
	}
}

// newOutboundDepsFor wires a stub adapter for ref over fabric and captures the
// events HandleOutbound emits.
func newOutboundDepsFor(fabric Services, ref ConversationRef) (*stubAdapter, *[]capturedEvent, OutboundDeps) {
	adapter := newStubAdapter("stub", ref)
	reg := NewAdapterRegistry()
	reg.Register(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID}, adapter)
	captured := make([]capturedEvent, 0)
	emit := func(eventType, subject string, payload events.Payload) {
		captured = append(captured, capturedEvent{Type: eventType, Subject: subject, Payload: payload})
	}
	return adapter, &captured, OutboundDeps{Services: fabric, Registry: reg, EmitEvent: emit}
}

func TestResolveOutbound_SeatKeyedParticipantMatchesLiveBeadID(t *testing.T) {
	room := newSeatKeyedRoom(t)

	decision, err := room.fabric.Groups.ResolveOutbound(context.Background(), room.ref, room.liveID)
	if err != nil {
		t.Fatalf("ResolveOutbound(live bead ID): %v", err)
	}
	if decision.Match != GroupRouteParticipantMatch || decision.Participant.ID != room.participant.ID {
		t.Fatalf("ResolveOutbound(live bead ID) = %+v, want participant match on %s", decision, room.participant.ID)
	}

	adapter, _, deps := newOutboundDepsFor(room.fabric, room.ref)
	if _, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    room.liveID,
		Conversation: room.ref,
		Text:         "hello room",
	}); err != nil {
		t.Fatalf("HandleOutbound(live bead ID): %v", err)
	}
	if len(adapter.publishs) != 1 || adapter.publishs[0].SessionID != room.liveID {
		t.Fatalf("adapter publishes = %+v, want one publish from %s", adapter.publishs, room.liveID)
	}

	unrelatedID := makeSessionBeadWith(t, room.sessions, map[string]string{"session_name": "rig/unrelated"})
	_, err = HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    unrelatedID,
		Conversation: room.ref,
		Text:         "intruder",
	})
	if err == nil || !strings.Contains(err.Error(), "no active binding for conversation") {
		t.Fatalf("HandleOutbound(unrelated session) error = %v, want no active binding", err)
	}
	if len(adapter.publishs) != 1 {
		t.Fatalf("adapter publishes = %d after unrelated publish, want 1", len(adapter.publishs))
	}
}

func TestHandleOutbound_BindingOwnerByAnotherAddress(t *testing.T) {
	type fixture struct {
		fabric  Services
		ref     ConversationRef
		liveID  string
		otherID string
		resolve func(context.Context, string) (string, error)
	}
	setup := func(t *testing.T) fixture {
		t.Helper()
		freezeTestClock(t)
		store := beads.NewMemStore()
		directory := session.NewStore(beads.SessionStore{Store: store})
		fabric, err := NewServicesWithSessionDirectory(beadstest.Mail(store), directory)
		if err != nil {
			t.Fatalf("NewServicesWithSessionDirectory: %v", err)
		}
		f := fixture{
			fabric:  fabric,
			ref:     testConversationRef(),
			liveID:  makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/worker", "alias": "wk"}),
			otherID: makeSessionBeadWith(t, store, map[string]string{"session_name": "rig/other"}),
			resolve: func(_ context.Context, selector string) (string, error) {
				info, err := directory.ResolveAddress(selector, false)
				return info.ID, err
			},
		}
		binding, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
			Conversation: f.ref,
			SessionID:    "wk",
			Now:          testNow(),
		})
		if err != nil {
			t.Fatalf("Bind: %v", err)
		}
		if binding.SessionID != "wk" {
			t.Fatalf("binding session = %q, want stored under alias wk", binding.SessionID)
		}
		return f
	}
	publish := func(t *testing.T, f fixture, resolve func(context.Context, string) (string, error), sessionID string) (*stubAdapter, *[]capturedEvent, error) {
		t.Helper()
		adapter, captured, deps := newOutboundDepsFor(f.fabric, f.ref)
		deps.ResolveSessionSelector = resolve
		_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
			SessionID:    sessionID,
			Conversation: f.ref,
			Text:         "hello",
		})
		return adapter, captured, err
	}
	requireMismatchRejected := func(t *testing.T, adapter *stubAdapter, captured *[]capturedEvent, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "does not own binding") {
			t.Fatalf("HandleOutbound error = %v, want does not own binding", err)
		}
		if len(adapter.publishs) != 0 {
			t.Fatalf("adapter publishes = %d, want 0", len(adapter.publishs))
		}
		if len(*captured) != 1 || (*captured)[0].Type != events.ExtMsgOutboundChannelMismatch {
			t.Fatalf("captured events = %+v, want one channel mismatch", *captured)
		}
	}

	t.Run("live bead ID of the alias owner publishes", func(t *testing.T) {
		f := setup(t)
		adapter, captured, err := publish(t, f, f.resolve, f.liveID)
		if err != nil {
			t.Fatalf("HandleOutbound(live bead ID): %v", err)
		}
		if len(adapter.publishs) != 1 {
			t.Fatalf("adapter publishes = %d, want 1", len(adapter.publishs))
		}
		for _, ev := range *captured {
			if ev.Type == events.ExtMsgOutboundChannelMismatch {
				t.Fatalf("captured channel mismatch event %+v for the binding owner", ev)
			}
		}
	})

	t.Run("different live session is rejected", func(t *testing.T) {
		f := setup(t)
		adapter, captured, err := publish(t, f, f.resolve, f.otherID)
		requireMismatchRejected(t, adapter, captured, err)
	})

	t.Run("nil resolver keeps the exact contract", func(t *testing.T) {
		f := setup(t)
		adapter, captured, err := publish(t, f, nil, f.liveID)
		requireMismatchRejected(t, adapter, captured, err)
	})

	t.Run("caller not found keeps the exact contract", func(t *testing.T) {
		f := setup(t)
		adapter, captured, err := publish(t, f, f.resolve, "rig/missing")
		requireMismatchRejected(t, adapter, captured, err)
	})

	t.Run("owner not found keeps the exact contract", func(t *testing.T) {
		f := setup(t)
		resolve := func(ctx context.Context, selector string) (string, error) {
			if selector == "wk" {
				return "", session.ErrSessionNotFound
			}
			return f.resolve(ctx, selector)
		}
		adapter, captured, err := publish(t, f, resolve, f.liveID)
		requireMismatchRejected(t, adapter, captured, err)
	})

	t.Run("resolver backend error fails closed without an event", func(t *testing.T) {
		f := setup(t)
		resolve := func(context.Context, string) (string, error) {
			return "", unsafeSessionDirectoryError("wk")
		}
		adapter, captured, err := publish(t, f, resolve, f.liveID)
		if !errors.Is(err, errTestSessionDirectoryUnavailable) {
			t.Fatalf("HandleOutbound error = %v, want wrapped directory failure", err)
		}
		if len(adapter.publishs) != 0 || len(*captured) != 0 {
			t.Fatalf("publishes = %d, events = %+v; want none", len(adapter.publishs), *captured)
		}
	})
}
