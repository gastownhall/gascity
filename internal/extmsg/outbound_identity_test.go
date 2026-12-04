package extmsg

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// outboundIdentityDeps builds an outbound rig whose selector resolver is the
// store-backed session resolver, mirroring the API's ResolveSessionSelector.
func outboundIdentityDeps(t *testing.T, store *beads.MemStore, fabric Services, ref ConversationRef) (OutboundDeps, *[]capturedEvent) {
	t.Helper()
	adapter := newStubAdapter("stub", ref)
	reg := NewAdapterRegistry()
	reg.Register(AdapterKey{Provider: ref.Provider, AccountID: ref.AccountID}, adapter)
	captured := make([]capturedEvent, 0)
	return OutboundDeps{
		Services: fabric,
		Registry: reg,
		EmitEvent: func(eventType, subject string, payload events.Payload) {
			captured = append(captured, capturedEvent{Type: eventType, Subject: subject, Payload: payload})
		},
		ResolveSessionSelector: func(_ context.Context, selector string) (string, error) {
			return session.ResolveSessionID(beadstest.Sessions(store), selector)
		},
	}, &captured
}

func countChannelMismatches(captured *[]capturedEvent) int {
	count := 0
	for _, event := range *captured {
		if event.Type == events.ExtMsgOutboundChannelMismatch {
			count++
		}
	}
	return count
}

// TestHandleOutboundOneToOneAuthorizesAcrossAddresses covers the 1:1 branch's
// identity compare: a conversation bound under the session's name is
// publishable by the same session presenting its live bead ID, with no
// channel-mismatch event. The discovered binding-route target must be
// publishable by the same selector that discovered it.
func TestHandleOutboundOneToOneAuthorizesAcrossAddresses(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	deps, captured := outboundIdentityDeps(t, store, fabric, ref)
	liveID := makeSessionBead(t, store, "gc-bound")

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "gc-bound",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	targets, err := fabric.Bindings.ListPublishTargets(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListPublishTargets: %v", err)
	}
	if len(targets) != 1 || targets[0].Route != PublishRouteBinding {
		t.Fatalf("targets = %+v, want one binding-route target", targets)
	}

	result, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    liveID,
		Conversation: targets[0].Conversation,
		Text:         "hello",
	})
	if err != nil {
		t.Fatalf("HandleOutbound(bead ID against name-keyed binding): %v", err)
	}
	if result == nil || !result.Receipt.Delivered {
		t.Fatalf("result = %+v, want a delivered publish", result)
	}
	if count := countChannelMismatches(captured); count != 0 {
		t.Fatalf("channel-mismatch events = %d, want 0 for an owned binding", count)
	}
}

// TestHandleOutboundOneToOneMismatchStillRefused guards the identity compare
// against over-widening: a live session that is not the binding's owner is
// still refused with the mismatch event, whatever address either side
// presents.
func TestHandleOutboundOneToOneMismatchStillRefused(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	deps, captured := outboundIdentityDeps(t, store, fabric, ref)
	ownerID := makeSessionBead(t, store, "gc-owner")
	strangerID := makeSessionBead(t, store, "gc-stranger")

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    ownerID,
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    strangerID,
		Conversation: ref,
		Text:         "intruding",
	})
	if err == nil {
		t.Fatal("HandleOutbound succeeded for a session that does not own the binding")
	}
	if want := "does not own binding"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want it to say %q", err.Error(), want)
	}
	if count := countChannelMismatches(captured); count != 1 {
		t.Fatalf("channel-mismatch events = %d, want 1", count)
	}

	// And by name: the stranger's name is not the owner either.
	_, err = HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "gc-stranger",
		Conversation: ref,
		Text:         "intruding by name",
	})
	if err == nil {
		t.Fatal("HandleOutbound(by name) succeeded for a session that does not own the binding")
	}
}

// TestHandleOutboundOneToOneUnresolvableSelectorStillRefused covers a
// selector that resolves to no live session: it proves no ownership, so the
// refusal keeps the historical mismatch contract rather than a resolver
// failure.
func TestHandleOutboundOneToOneUnresolvableSelectorStillRefused(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	deps, _ := outboundIdentityDeps(t, store, fabric, ref)
	makeSessionBead(t, store, "gc-owner")

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "gc-owner",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}

	_, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    "ghost-session",
		Conversation: ref,
		Text:         "hello",
	})
	if err == nil {
		t.Fatal("HandleOutbound succeeded for a selector that resolves to no session")
	}
	if want := "does not own binding"; !strings.Contains(err.Error(), want) {
		t.Fatalf("error = %q, want the ownership refusal, not a resolver failure", err.Error())
	}
	if _, unresolvable := session.ResolveSessionID(beadstest.Sessions(store), "ghost-session"); !errors.Is(unresolvable, session.ErrSessionNotFound) {
		t.Fatalf("fixture sanity: ghost-session resolves unexpectedly: %v", unresolvable)
	}
}
