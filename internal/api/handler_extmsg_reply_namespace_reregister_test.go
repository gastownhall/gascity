package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/extmsg"
)

// TestExtMsgAdapterReRegisterWithoutCommandNamespaceFallsBack covers AC-5 of
// gastownhall/gascity#5166: registering the same (provider, account) again
// without a command_namespace replaces the whole registration, so the next
// member notice falls back to the provider-derived command — a declaration
// never outlives the registration that made it. Re-registering with a
// different namespace makes the new one win.
func TestExtMsgAdapterReRegisterWithoutCommandNamespaceFallsBack(t *testing.T) {
	fs, srv, services, ref := newReplyNamespaceFixture(t)

	member := createTestSession(t, fs.cityBeadStore, fs.sp, "Member")
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}
	if _, err := services.Transcript.EnsureMembership(context.Background(), extmsg.EnsureMembershipInput{
		Caller:         caller,
		Conversation:   ref,
		SessionID:      member.ID,
		BackfillPolicy: extmsg.MembershipBackfillSinceJoin,
		Owner:          extmsg.MembershipOwnerManual,
		Now:            time.Now().UTC(),
	}); err != nil {
		t.Fatalf("EnsureMembership(member): %v", err)
	}

	// notify sends one notice to the member and returns its message.
	notify := func(what string) string {
		t.Helper()
		before := len(nudgesForMember(t, fs, member.SessionName))
		srv.extmsgNotifyMembers(context.Background(), ref, "Alice", "human", "update", "", "")
		msgs := nudgesForMember(t, fs, member.SessionName)
		if len(msgs) != before+1 {
			t.Fatalf("%s: nudges = %d, want %d; calls=%#v", what, len(msgs), before+1, fs.sp.SnapshotCalls())
		}
		return msgs[len(msgs)-1]
	}

	registerReplyNamespaceAdapter(t, fs, srv, ref, "slack-channel")
	if nudge := notify("declared"); !strings.Contains(nudge, "gc slack-channel reply-current") {
		t.Fatalf("notice after declaring slack-channel:\n%s", nudge)
	}

	registerReplyNamespaceAdapter(t, fs, srv, ref, "")
	if nudge := notify("re-registered without a declaration"); !strings.Contains(nudge, "gc slack reply-current") {
		t.Fatalf("notice must fall back to the provider after re-registering without a declaration:\n%s", nudge)
	}

	registerReplyNamespaceAdapter(t, fs, srv, ref, "slack-mini")
	if nudge := notify("re-declared"); !strings.Contains(nudge, "gc slack-mini reply-current") {
		t.Fatalf("notice after re-declaring slack-mini:\n%s", nudge)
	}
	if nudge := notify("re-declared again"); strings.Contains(nudge, "gc slack-channel reply-current") {
		t.Fatalf("notice still names the superseded declaration:\n%s", nudge)
	}
}

// nudgesForMember returns the Nudge messages delivered to the named session,
// in delivery order.
func nudgesForMember(t *testing.T, fs *fakeState, sessionName string) []string {
	t.Helper()
	var msgs []string
	for _, call := range fs.sp.SnapshotCalls() {
		if call.Method == "Nudge" && call.Name == sessionName {
			msgs = append(msgs, call.Message)
		}
	}
	return msgs
}
