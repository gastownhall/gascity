package extmsg

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/session"
)

// errDirectoryBackend is a session-directory failure that is neither
// not-found nor ambiguous: a reader seeing it must surface the error, never
// silently narrow to the exact selector (which would strand live
// conversations behind a transient backend failure).
var errDirectoryBackend = errors.New("directory backend unavailable")

// failingDirectoryFabric wraps the store-backed directory so selector fails
// with errDirectoryBackend. Setup (groups, participants, memberships,
// session beads) must happen before wrapping, on the plain fabric.
func failingDirectoryFabric(t *testing.T, store *beads.MemStore, selector string) (Services, error) {
	t.Helper()
	wrapped := &errOnSelectorDirectory{
		delegate: session.NewStore(beads.SessionStore{Store: store}),
		selector: selector,
		err:      errDirectoryBackend,
	}
	return NewServicesWithSessionDirectory(beadstest.Mail(store), wrapped)
}

// TestListPublishTargetsFailsClosedOnDirectoryError covers the discovery
// reader: when the directory fails for the queried selector, target
// discovery errors instead of returning an empty (or exact-only) list that
// would read as "this session may publish nowhere".
func TestListPublishTargetsFailsClosedOnDirectoryError(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	caller := publishTargetsTestCaller()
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
	wrapped, err := failingDirectoryFabric(t, store, liveID)
	if err != nil {
		t.Fatalf("failingDirectoryFabric: %v", err)
	}

	_, err = wrapped.Bindings.ListPublishTargets(context.Background(), liveID)
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("ListPublishTargets error = %v, want the directory failure to surface", err)
	}
}

// TestListPublishTargetsFailsClosedOnKeyVerifyError covers the deeper
// identity path: the selector itself resolves, but verifying one of the
// session's alternate addresses hits the backend failure. Expansion must
// stop with the error, not silently drop the unverifiable key and return a
// narrower target set.
func TestListPublishTargetsFailsClosedOnKeyVerifyError(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	caller := publishTargetsTestCaller()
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
	liveID := makeSessionBeadWithMeta(t, store, map[string]string{
		"session_name": "gc-worker",
		"alias":        "al-worker",
	})
	wrapped, err := failingDirectoryFabric(t, store, "al-worker")
	if err != nil {
		t.Fatalf("failingDirectoryFabric: %v", err)
	}

	_, err = wrapped.Bindings.ListPublishTargets(context.Background(), liveID)
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("ListPublishTargets error = %v, want the key-verification failure to surface", err)
	}
}

// TestResolveOutboundFailsClosedOnDirectoryError covers the group outbound
// reader: an exact-key miss followed by a directory failure for the posting
// selector must error, not return a no-match decision that would read as
// "not a participant".
func TestResolveOutboundFailsClosedOnDirectoryError(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	caller := publishTargetsTestCaller()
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
	wrapped, err := failingDirectoryFabric(t, store, liveID)
	if err != nil {
		t.Fatalf("failingDirectoryFabric: %v", err)
	}

	decision, err := wrapped.Groups.ResolveOutbound(context.Background(), ref, liveID)
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("ResolveOutbound error = %v (decision %+v), want the directory failure to surface", err, decision)
	}
}

// TestHandleOutboundOneToOneFailsClosedOnDirectoryError covers the 1:1
// outbound reader: when the selector resolver fails for the publishing
// session (and the bound selector resolves cleanly), the publish errors
// instead of being misread as a channel mismatch.
func TestHandleOutboundOneToOneFailsClosedOnDirectoryError(t *testing.T) {
	freezeTestClock(t)
	store, fabric := newPublishTargetsFabric(t)
	ref := testConversationRef()
	deps, captured := outboundIdentityDeps(t, store, fabric, ref)
	plainResolve := deps.ResolveSessionSelector
	liveID := makeSessionBead(t, store, "gc-bound")

	if _, err := fabric.Bindings.Bind(context.Background(), testControllerCaller(), BindInput{
		Conversation: ref,
		SessionID:    "gc-bound",
		Now:          testNow(),
	}); err != nil {
		t.Fatalf("Bind: %v", err)
	}
	deps.ResolveSessionSelector = func(ctx context.Context, selector string) (string, error) {
		if selector == liveID {
			return "", errDirectoryBackend
		}
		return plainResolve(ctx, selector)
	}

	result, err := HandleOutbound(context.Background(), deps, testControllerCaller(), OutboundRequest{
		SessionID:    liveID,
		Conversation: ref,
		Text:         "hello",
	})
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("HandleOutbound error = %v (result %+v), want the resolver failure to surface", err, result)
	}
	if count := countChannelMismatches(captured); count != 0 {
		t.Fatalf("channel-mismatch events = %d, want 0: a backend failure is not a mismatch", count)
	}
}

// TestTranscriptReadsFailClosedOnDirectoryError covers the membership
// readers: an exact-key miss followed by a directory failure for the
// querying selector must error from both ListBackfill and Ack, not return
// ErrMembershipNotFound (which would strand the member's replay and cursor).
func TestTranscriptReadsFailClosedOnDirectoryError(t *testing.T) {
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
	liveID := makeSessionBead(t, store, "rig/seat-worker")
	wrapped, err := failingDirectoryFabric(t, store, liveID)
	if err != nil {
		t.Fatalf("failingDirectoryFabric: %v", err)
	}

	_, err = wrapped.Transcript.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    liveID,
		Limit:        10,
	})
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("ListBackfill error = %v, want the directory failure to surface", err)
	}

	err = wrapped.Transcript.Ack(context.Background(), AckMembershipInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    liveID,
		Sequence:     1,
	})
	if !errors.Is(err, errDirectoryBackend) {
		t.Fatalf("Ack error = %v, want the directory failure to surface", err)
	}
}

// TestAckExactKeyStillSucceeds pins the fast path the identity work must not
// disturb: a session presenting the exact stored membership key acks it, and
// the ack lands (the exact-key backfill afterwards returns nothing new).
func TestAckExactKeyStillSucceeds(t *testing.T) {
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
	makeSessionBead(t, store, "rig/seat-worker")

	if err := svc.Ack(context.Background(), AckMembershipInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    "rig/seat-worker",
		Sequence:     2,
	}); err != nil {
		t.Fatalf("Ack(exact key): %v", err)
	}
	backfill, err := svc.ListBackfill(context.Background(), ListBackfillInput{
		Caller:       testControllerCaller(),
		Conversation: ref,
		SessionID:    "rig/seat-worker",
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("ListBackfill(exact key, after ack): %v", err)
	}
	if len(backfill) != 0 {
		t.Fatalf("ListBackfill(exact key, after ack) = %d entries, want 0", len(backfill))
	}
}
