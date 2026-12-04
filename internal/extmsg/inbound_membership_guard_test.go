package extmsg

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestInboundRoutingNeverCreatesMemberships pins the write-side boundary of
// the identity work: inbound routing appends transcript rows only.
// Memberships are created by the explicit ensure paths (bind, participant
// upsert, controller hydration), never by processing an inbound message —
// so a room participant keyed under a seat gains no new membership rows,
// under any address of its session, merely because traffic arrived.
func TestInboundRoutingNeverCreatesMemberships(t *testing.T) {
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
	if _, err := fabric.Groups.UpsertParticipant(context.Background(), publishTargetsTestCaller(), UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: "rig/seat-worker",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	seatID := makeSessionBead(t, store, "rig/seat-worker")

	// The participant upsert legitimately ensures one group-owned membership
	// row for its exact session key. Snapshot it: inbound processing must not
	// add to this set.
	before := membershipBeadIDs(t, store)
	if len(before) == 0 {
		t.Fatal("participant upsert created no membership rows; the fixture no longer exercises the ensure path")
	}

	result, err := HandleInboundNormalized(context.Background(), InboundDeps{Services: fabric}, ExternalInboundMessage{
		Conversation:   ref,
		Actor:          ExternalActor{ID: "user-1", DisplayName: "User One"},
		ExplicitTarget: "worker",
		Text:           "anyone home?",
		ReceivedAt:     testNow(),
	})
	if err != nil {
		t.Fatalf("HandleInboundNormalized: %v", err)
	}
	if result.TranscriptEntry == nil {
		t.Fatal("TranscriptEntry = nil, want the inbound append (the message was processed)")
	}

	after := membershipBeadIDs(t, store)
	if len(after) != len(before) {
		t.Fatalf("inbound changed the membership set: %d rows before, %d after", len(before), len(after))
	}
	for id := range before {
		if !after[id] {
			t.Fatalf("inbound dropped membership %q", id)
		}
	}
	for id := range after {
		if !before[id] {
			t.Fatalf("inbound created membership %q", id)
		}
	}
	for _, key := range []string{seatID} {
		if items, err := store.List(beads.ListQuery{Label: membershipExactLabel(ref, key)}); err != nil {
			t.Fatalf("list memberships for %q: %v", key, err)
		} else if len(items) != 0 {
			t.Fatalf("inbound created %d membership rows for %q, want 0", len(items), key)
		}
	}
}

func membershipBeadIDs(t *testing.T, store *beads.MemStore) map[string]bool {
	t.Helper()
	items, err := store.List(beads.ListQuery{Label: "gc:extmsg-membership"})
	if err != nil {
		t.Fatalf("list all memberships: %v", err)
	}
	ids := make(map[string]bool, len(items))
	for _, item := range items {
		ids[item.ID] = true
	}
	return ids
}
