package extmsg

import (
	"context"
	"errors"
	"testing"
	"time"
)

// TestListBackfillResolvesMembershipAcrossSessionAddresses covers backfill
// replay through the read-time identity rule: a membership recorded under a
// seat (or the session's name) is replayable by the live session presenting
// its bead ID, instead of ErrMembershipNotFound.
func TestListBackfillResolvesMembershipAcrossSessionAddresses(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	svc := fabric.Transcript

	seatRoom := testConversationRef()
	seatRoom.ConversationID = "room-seat"
	for i, id := range []string{"seat-1", "seat-2"} {
		if _, err := svc.Append(context.Background(), AppendTranscriptInput{
			Caller:            testAdapterCaller(),
			Conversation:      seatRoom,
			Kind:              TranscriptMessageInbound,
			Provenance:        TranscriptProvenanceLive,
			ProviderMessageID: id,
			Text:              id,
			CreatedAt:         testNow().Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("Append(%s): %v", id, err)
		}
	}
	if _, err := svc.EnsureMembership(context.Background(), EnsureMembershipInput{
		Caller:         testControllerCaller(),
		Conversation:   seatRoom,
		SessionID:      "rig/seat-worker",
		BackfillPolicy: MembershipBackfillAll,
		Now:            testNow().Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("EnsureMembership(seat): %v", err)
	}
	seatID := makeSessionBead(t, store, "rig/seat-worker")

	nameRoom := testConversationRef()
	nameRoom.ConversationID = "room-name"
	for i, id := range []string{"name-1", "name-2"} {
		if _, err := svc.Append(context.Background(), AppendTranscriptInput{
			Caller:            testAdapterCaller(),
			Conversation:      nameRoom,
			Kind:              TranscriptMessageInbound,
			Provenance:        TranscriptProvenanceLive,
			ProviderMessageID: id,
			Text:              id,
			CreatedAt:         testNow().Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("Append(%s): %v", id, err)
		}
	}
	nameID := makeSessionBead(t, store, "gc-named")
	if _, err := svc.EnsureMembership(context.Background(), EnsureMembershipInput{
		Caller:         testControllerCaller(),
		Conversation:   nameRoom,
		SessionID:      "gc-named",
		BackfillPolicy: MembershipBackfillAll,
		Now:            testNow().Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("EnsureMembership(name): %v", err)
	}

	for _, room := range []struct {
		ref  ConversationRef
		seat string
		want int
	}{
		{seatRoom, seatID, 2},
		{nameRoom, nameID, 2},
	} {
		backfill, err := svc.ListBackfill(context.Background(), ListBackfillInput{
			Caller:       testControllerCaller(),
			Conversation: room.ref,
			SessionID:    room.seat,
			Limit:        10,
		})
		if err != nil {
			t.Fatalf("ListBackfill(%s, bead ID): %v", room.ref.ConversationID, err)
		}
		if len(backfill) != room.want {
			t.Fatalf("ListBackfill(%s, bead ID) len = %d, want %d", room.ref.ConversationID, len(backfill), room.want)
		}
	}
}

// TestListBackfillIdentityDoesNotReadStrangersMemberships guards the
// membership retry against over-widening: a live session that is not the
// member still gets ErrMembershipNotFound.
func TestListBackfillIdentityDoesNotReadStrangersMemberships(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	svc := fabric.Transcript
	ref := testConversationRef()
	if _, err := svc.Append(context.Background(), AppendTranscriptInput{
		Caller:            testAdapterCaller(),
		Conversation:      ref,
		Kind:              TranscriptMessageInbound,
		Provenance:        TranscriptProvenanceLive,
		ProviderMessageID: "msg-1",
		Text:              "msg-1",
		CreatedAt:         testNow(),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := svc.EnsureMembership(context.Background(), EnsureMembershipInput{
		Caller:         testControllerCaller(),
		Conversation:   ref,
		SessionID:      "rig/seat-worker",
		BackfillPolicy: MembershipBackfillAll,
		Now:            testNow().Add(time.Minute),
	}); err != nil {
		t.Fatalf("EnsureMembership: %v", err)
	}
	strangerID := makeSessionBead(t, store, "gc-stranger")

	_, err := svc.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    strangerID,
		Limit:        10,
	})
	if !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("ListBackfill(stranger) error = %v, want ErrMembershipNotFound", err)
	}
}

// TestAckResolvesMembershipAcrossSessionAddresses covers the ack reader's
// identity pass: a membership recorded under a seat is ackable by the live
// session presenting its bead ID, and the ack lands on that membership row
// (the exact-key backfill afterwards returns nothing new).
func TestAckResolvesMembershipAcrossSessionAddresses(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	svc := fabric.Transcript
	ref := testConversationRef()
	for i, id := range []string{"msg-1", "msg-2"} {
		if _, err := svc.Append(context.Background(), AppendTranscriptInput{
			Caller:            testAdapterCaller(),
			Conversation:      ref,
			Kind:              TranscriptMessageInbound,
			Provenance:        TranscriptProvenanceLive,
			ProviderMessageID: id,
			Text:              id,
			CreatedAt:         testNow().Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("Append(%s): %v", id, err)
		}
	}
	if _, err := svc.EnsureMembership(context.Background(), EnsureMembershipInput{
		Caller:         testControllerCaller(),
		Conversation:   ref,
		SessionID:      "rig/seat-worker",
		BackfillPolicy: MembershipBackfillAll,
		Now:            testNow().Add(3 * time.Minute),
	}); err != nil {
		t.Fatalf("EnsureMembership: %v", err)
	}
	seatID := makeSessionBead(t, store, "rig/seat-worker")

	if err := svc.Ack(context.Background(), AckMembershipInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    seatID,
		Sequence:     2,
	}); err != nil {
		t.Fatalf("Ack(bead ID): %v", err)
	}

	// The ack must have landed on the seat-keyed membership row.
	backfill, err := svc.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    "rig/seat-worker",
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("ListBackfill(seat, after ack): %v", err)
	}
	if len(backfill) != 0 {
		t.Fatalf("ListBackfill(seat, after ack) = %d entries, want 0", len(backfill))
	}
}

// TestAckIdentityDoesNotAckStrangersMemberships guards the ack retry against
// over-widening: a live session that is not the member cannot move the
// member's cursor.
func TestAckIdentityDoesNotAckStrangersMemberships(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	svc := fabric.Transcript
	ref := testConversationRef()
	if _, err := svc.Append(context.Background(), AppendTranscriptInput{
		Caller:            testAdapterCaller(),
		Conversation:      ref,
		Kind:              TranscriptMessageInbound,
		Provenance:        TranscriptProvenanceLive,
		ProviderMessageID: "msg-1",
		Text:              "msg-1",
		CreatedAt:         testNow(),
	}); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if _, err := svc.EnsureMembership(context.Background(), EnsureMembershipInput{
		Caller:         testControllerCaller(),
		Conversation:   ref,
		SessionID:      "rig/seat-worker",
		BackfillPolicy: MembershipBackfillAll,
		Now:            testNow().Add(time.Minute),
	}); err != nil {
		t.Fatalf("EnsureMembership: %v", err)
	}
	strangerID := makeSessionBead(t, store, "gc-stranger")

	if err := svc.Ack(context.Background(), AckMembershipInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    strangerID,
		Sequence:     1,
	}); !errors.Is(err, ErrMembershipNotFound) {
		t.Fatalf("Ack(stranger) error = %v, want ErrMembershipNotFound", err)
	}
}
