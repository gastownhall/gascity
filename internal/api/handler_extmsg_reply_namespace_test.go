package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/extmsg"
)

// TestExtMsgAdapterRegisterAcceptsCommandNamespace reproduces
// gastownhall/gascity#5166: a pack whose service name differs from its
// provider (slack-channel registering provider "slack") must be able to tell
// gc which `gc <namespace> ...` command surface to advertise in the inbound
// reply instruction. The registration endpoint has to accept that declaration
// instead of forcing the reply command to be derived from the provider name.
func TestExtMsgAdapterRegisterAcceptsCommandNamespace(t *testing.T) {
	state := newFakeState(t)
	state.adapterReg = extmsg.NewAdapterRegistry()
	h := newTestCityHandler(t, state)

	body := `{"provider":"slack","account_id":"T123","callback_url":"http://127.0.0.1:9/cb","command_namespace":"slack-channel"}`
	rec := postIdempotent(t, h, cityURL(state, "/extmsg/adapters"), "adapter-ns-1", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register adapter declaring command_namespace=slack-channel: status = %d, want 201; body = %s",
			rec.Code, rec.Body.String())
	}
}

// newReplyNamespaceFixture is the shared harness of the reply-namespace
// notify tests: a session-backed fake state whose adapter registry is served
// over HTTP, so registrations can go through POST /extmsg/adapters exactly as
// an out-of-process adapter does.
func newReplyNamespaceFixture(t *testing.T) (*fakeState, *Server, *extmsg.Services, extmsg.ConversationRef) {
	t.Helper()
	fs := newSessionFakeState(t)
	srv := New(fs)
	t.Cleanup(srv.waitForBackground)
	services := extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore))
	fs.extmsgSvc = &services
	fs.adapterReg = extmsg.NewAdapterRegistry()
	ref := extmsg.ConversationRef{
		ScopeID:        "T1",
		Provider:       "slack",
		AccountID:      "T1",
		ConversationID: "C123",
		Kind:           extmsg.ConversationDM,
	}
	return fs, srv, &services, ref
}

// registerReplyNamespaceAdapter registers the (provider, account) of ref over
// HTTP, optionally declaring command_namespace, and fails the test unless the
// registration is accepted.
func registerReplyNamespaceAdapter(t *testing.T, fs *fakeState, srv *Server, ref extmsg.ConversationRef, commandNamespace string) {
	t.Helper()
	body := map[string]any{
		"provider":     ref.Provider,
		"account_id":   ref.AccountID,
		"callback_url": "http://127.0.0.1:9/cb",
	}
	if commandNamespace != "" {
		body["command_namespace"] = commandNamespace
	}
	rec := postExtMsg(t, fs, srv, "/extmsg/adapters", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register adapter (command_namespace=%q): status = %d, want 201; body: %s",
			commandNamespace, rec.Code, rec.Body.String())
	}
}

// nudgeForSession returns the message of the single Nudge delivered to the
// named session, failing the test when it is missing.
func nudgeForSession(t *testing.T, fs *fakeState, sessionName, what string) string {
	t.Helper()
	nudges := 0
	message := ""
	for _, call := range fs.sp.SnapshotCalls() {
		if call.Method != "Nudge" || call.Name != sessionName {
			continue
		}
		nudges++
		message = call.Message
	}
	if nudges != 1 || message == "" {
		t.Fatalf("%s: nudges to %s = %d, want exactly 1; calls=%#v", what, sessionName, nudges, fs.sp.SnapshotCalls())
	}
	return message
}

// TestExtMsgInboundNotifyUsesRegisteredCommandNamespace covers AC-1 of
// gastownhall/gascity#5166: an adapter registered with
// command_namespace=slack-channel under provider "slack" must make the
// member notice tell the agent to run `gc slack-channel reply-current`, not
// the provider-derived `gc slack reply-current` (which does not exist in a
// slack-channel city).
func TestExtMsgInboundNotifyUsesRegisteredCommandNamespace(t *testing.T) {
	fs, srv, services, ref := newReplyNamespaceFixture(t)
	registerReplyNamespaceAdapter(t, fs, srv, ref, "slack-channel")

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

	rec := postExtMsg(t, fs, srv, "/extmsg/inbound", map[string]any{
		"message": map[string]any{
			"provider_message_id": "C123-1",
			"conversation":        conversationBody(ref),
			"actor":               map[string]any{"id": "u1", "display_name": "Alice", "is_bot": false},
			"text":                "hello from slack",
			"received_at":         time.Now().UTC().Format(time.RFC3339),
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("inbound: status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	srv.waitForBackground()

	nudge := nudgeForSession(t, fs, member.SessionName, "inbound notice")
	if !strings.Contains(nudge, "To reply in Slack") {
		t.Fatalf("notice missing provider display line:\n%s", nudge)
	}
	if !strings.Contains(nudge, "gc slack-channel reply-current --conversation-id C123 --body-file <path>") {
		t.Fatalf("notice missing declared-namespace reply command:\n%s", nudge)
	}
	if strings.Contains(nudge, "gc slack reply-current") {
		t.Fatalf("notice names the provider-derived command that does not exist in a slack-channel city:\n%s", nudge)
	}
}

// TestFormatExtmsgNotifyReminderCommandNamespace is the unit table for the
// reminder renderer's namespace handling: a declared namespace renders
// verbatim (not lowercased), and an undeclared one falls back to the
// lowercased provider.
func TestFormatExtmsgNotifyReminderCommandNamespace(t *testing.T) {
	base := extmsgNotifyReminder{
		Provider:       "slack",
		ConversationID: "C123",
		ActorDisplay:   "alice",
		ActorKind:      "human",
		Text:           "hi",
		Handle:         "worker",
	}

	declared := base
	declared.CommandNamespace = "slack-channel"
	got := formatExtmsgNotifyReminder(declared)
	if !strings.Contains(got, "To reply in Slack, write your response to a file and run:\n  gc slack-channel reply-current --conversation-id C123 --body-file <path>") {
		t.Fatalf("declared namespace: reminder =\n%s", got)
	}
	if strings.Contains(got, "gc slack reply-current") {
		t.Fatalf("declared namespace: reminder still names the provider-derived command:\n%s", got)
	}

	verbatim := base
	verbatim.CommandNamespace = "Slack.Channel"
	if got := formatExtmsgNotifyReminder(verbatim); !strings.Contains(got, "gc Slack.Channel reply-current") {
		t.Fatalf("namespace must render verbatim, not lowercased:\n%s", got)
	}

	undeclared := base
	undeclared.Provider = "Slack"
	if got := formatExtmsgNotifyReminder(undeclared); !strings.Contains(got, "gc slack reply-current") {
		t.Fatalf("undeclared namespace must fall back to the lowercased provider:\n%s", got)
	}
}

// TestExtMsgOutboundPeerNotifyUsesRegisteredCommandNamespace covers AC-2 of
// gastownhall/gascity#5166: a reply published through POST /extmsg/outbound
// notifies the conversation's other members on the same notify path the
// inbound notice uses, so their notice must also carry the adapter's
// declared command namespace rather than the provider-derived command.
func TestExtMsgOutboundPeerNotifyUsesRegisteredCommandNamespace(t *testing.T) {
	fs := newSessionFakeState(t)
	srv := New(fs)
	t.Cleanup(srv.waitForBackground)
	services := extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore))
	fs.extmsgSvc = &services
	registry := extmsg.NewAdapterRegistry()
	registry.RegisterWithCommandNamespace(extmsg.AdapterKey{Provider: "slack", AccountID: "T1"}, &testExtMsgAdapter{}, "slack-channel")
	fs.adapterReg = registry

	source := createTestSession(t, fs.cityBeadStore, fs.sp, "Publisher")
	member := createTestSession(t, fs.cityBeadStore, fs.sp, "Member")
	ref := extmsg.ConversationRef{
		ScopeID:        "T1",
		Provider:       "slack",
		AccountID:      "T1",
		ConversationID: "C123",
		Kind:           extmsg.ConversationDM,
	}
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}
	now := time.Now().UTC()
	if _, err := services.Bindings.Bind(context.Background(), caller, extmsg.BindInput{
		Conversation: ref,
		SessionID:    source.ID,
		Now:          now,
	}); err != nil {
		t.Fatalf("Bind(source): %v", err)
	}
	if _, err := services.Transcript.EnsureMembership(context.Background(), extmsg.EnsureMembershipInput{
		Caller:         caller,
		Conversation:   ref,
		SessionID:      member.ID,
		BackfillPolicy: extmsg.MembershipBackfillSinceJoin,
		Owner:          extmsg.MembershipOwnerManual,
		Now:            now,
	}); err != nil {
		t.Fatalf("EnsureMembership(member): %v", err)
	}

	rec := postExtMsg(t, fs, srv, "/extmsg/outbound", map[string]any{
		"session_id":   source.ID,
		"conversation": conversationBody(ref),
		"text":         "reply from the bound agent",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("outbound: status = %d, want 200; body: %s", rec.Code, rec.Body.String())
	}
	srv.waitForBackground()

	nudge := nudgeForSession(t, fs, member.SessionName, "outbound peer notice")
	if !strings.Contains(nudge, "gc slack-channel reply-current --conversation-id C123 --body-file <path>") {
		t.Fatalf("peer notice missing declared-namespace reply command:\n%s", nudge)
	}
	if strings.Contains(nudge, "gc slack reply-current") {
		t.Fatalf("peer notice names the provider-derived command that does not exist in a slack-channel city:\n%s", nudge)
	}
}
