package extmsg

import (
	"context"
	"testing"
)

// TestListBySessionStaysExactOneToOne pins ListBySession (GET
// /extmsg/bindings) to exact-key matching: a binding recorded under one
// address of a session is not discovered through a different address of
// the same session. Cross-address discovery is ListPublishTargets' job;
// widening this endpoint would change its 1:1 contract.
func TestListBySessionStaysExactOneToOne(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	caller := publishTargetsTestCaller()
	nameKeyedRef := testConversationRef()
	liveID := makeSessionBead(t, store, "gc-exact")

	// A binding stored under the session's name.
	if _, err := fabric.Bindings.Bind(context.Background(), caller, BindInput{
		Conversation: nameKeyedRef,
		SessionID:    "gc-exact",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind(name): %v", err)
	}
	byID, err := fabric.Bindings.ListBySession(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListBySession(bead ID): %v", err)
	}
	if len(byID) != 0 {
		t.Fatalf("ListBySession(bead ID) = %+v, want none: the endpoint stays exact 1:1", byID)
	}
	byName, err := fabric.Bindings.ListBySession(context.Background(), "gc-exact")
	if err != nil {
		t.Fatalf("ListBySession(name): %v", err)
	}
	if len(byName) != 1 || byName[0].Conversation != nameKeyedRef {
		t.Fatalf("ListBySession(name) = %+v, want the exact-keyed binding", byName)
	}

	// The mirror shape: a binding stored under the bead ID is invisible to
	// the name, and the name-keyed binding stays invisible to the ID.
	idKeyedRef := testConversationRef()
	idKeyedRef.ConversationID = "thread-2"
	if _, err := fabric.Bindings.Bind(context.Background(), caller, BindInput{
		Conversation: idKeyedRef,
		SessionID:    liveID,
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind(bead ID): %v", err)
	}
	byNameAfter, err := fabric.Bindings.ListBySession(context.Background(), "gc-exact")
	if err != nil {
		t.Fatalf("ListBySession(name) after: %v", err)
	}
	if len(byNameAfter) != 1 || byNameAfter[0].Conversation != nameKeyedRef {
		t.Fatalf("ListBySession(name) = %+v, want only the name-keyed binding", byNameAfter)
	}
	byIDAfter, err := fabric.Bindings.ListBySession(context.Background(), liveID)
	if err != nil {
		t.Fatalf("ListBySession(bead ID) after: %v", err)
	}
	if len(byIDAfter) != 1 || byIDAfter[0].Conversation != idKeyedRef {
		t.Fatalf("ListBySession(bead ID) = %+v, want only the bead-ID-keyed binding", byIDAfter)
	}
}
