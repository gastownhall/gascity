package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/extmsg"
	"github.com/gastownhall/gascity/internal/opjournal"
	"github.com/gastownhall/gascity/internal/session"
)

// These tests pin gastownhall/gascity#5166: the reply instruction in a member
// notice names the command namespace the adapter declared at registration
// (the city's import binding for the pack that ships reply-current), falling
// back to the lowercased provider only when none was declared.

const (
	replyNSProvider       = "slack"
	replyNSAccount        = "T1"
	replyNSConversationID = "C123"
	replyNSDeclared       = "slack-channel"
)

func replyNSConversation() extmsg.ConversationRef {
	return extmsg.ConversationRef{
		ScopeID:        "team-1",
		Provider:       replyNSProvider,
		AccountID:      replyNSAccount,
		ConversationID: replyNSConversationID,
		Kind:           extmsg.ConversationRoom,
	}
}

// newReplyNSFixture builds a server with extmsg services and an adapter
// registry, and one running session that is a member of slack/T1/C123.
func newReplyNSFixture(t *testing.T) (*fakeState, *Server, *extmsg.Services, session.Info) {
	t.Helper()
	fs := newSessionFakeState(t)
	srv := New(fs)
	t.Cleanup(srv.waitForBackground)
	services := extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore))
	fs.extmsgSvc = &services
	fs.adapterReg = extmsg.NewAdapterRegistry()
	member := createTestSession(t, fs.cityBeadStore, fs.sp, "Member")
	addReplyNSMember(t, &services, member.ID)
	return fs, srv, &services, member
}

func addReplyNSMember(t *testing.T, services *extmsg.Services, sessionID string) {
	t.Helper()
	if _, err := services.Transcript.EnsureMembership(context.Background(), extmsg.EnsureMembershipInput{
		Caller:         extmsg.Caller{Kind: extmsg.CallerController, ID: "test"},
		Conversation:   replyNSConversation(),
		SessionID:      sessionID,
		BackfillPolicy: extmsg.MembershipBackfillSinceJoin,
		Owner:          extmsg.MembershipOwnerManual,
		Now:            time.Now().UTC(),
	}); err != nil {
		t.Fatalf("EnsureMembership(%s): %v", sessionID, err)
	}
}

func registerReplyNSAdapter(t *testing.T, fs *fakeState, srv *Server, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	return postExtMsg(t, fs, srv, "/extmsg/adapters", body)
}

func replyNSAdapterBody(provider, account string, namespace *string) map[string]any {
	body := map[string]any{
		"provider":     provider,
		"account_id":   account,
		"callback_url": "http://127.0.0.1:9/cb",
	}
	if namespace != nil {
		body["command_namespace"] = *namespace
	}
	return body
}

func mustRegisterReplyNSAdapter(t *testing.T, fs *fakeState, srv *Server, body map[string]any) {
	t.Helper()
	rec := registerReplyNSAdapter(t, fs, srv, body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("register adapter %v: status = %d, want 201; body = %s", body, rec.Code, rec.Body.String())
	}
}

// postReplyNSInbound posts a pre-normalized inbound message for
// slack/T1/C123 and waits for the member fan-out to finish.
func postReplyNSInbound(t *testing.T, fs *fakeState, srv *Server, providerMessageID, text string) {
	t.Helper()
	postReplyNSInboundFor(t, fs, srv, replyNSConversation(), providerMessageID, text)
}

// postReplyNSInboundFor posts a pre-normalized inbound message for conv and
// waits for the member fan-out to finish.
func postReplyNSInboundFor(t *testing.T, fs *fakeState, srv *Server, conv extmsg.ConversationRef, providerMessageID, text string) {
	t.Helper()
	rec := postExtMsg(t, fs, srv, "/extmsg/inbound", map[string]any{
		"message": map[string]any{
			"provider_message_id": providerMessageID,
			"conversation":        conversationBody(conv),
			"actor":               map[string]any{"id": "U1", "display_name": "Alice", "is_bot": false},
			"text":                text,
			"received_at":         time.Now().UTC().Format(time.RFC3339),
		},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("inbound: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	srv.waitForBackground()
}

// nudgesFor returns every nudge sent to sessionName that carries marker.
func nudgesFor(fs *fakeState, sessionName, marker string) []string {
	var out []string
	for _, call := range fs.sp.SnapshotCalls() {
		if call.Method == "Nudge" && call.Name == sessionName && strings.Contains(call.Message, marker) {
			out = append(out, call.Message)
		}
	}
	return out
}

func singleNudgeFor(t *testing.T, fs *fakeState, sessionName, marker string) string {
	t.Helper()
	got := nudgesFor(fs, sessionName, marker)
	if len(got) != 1 {
		t.Fatalf("nudges to %s carrying %q = %d, want 1; calls=%#v", sessionName, marker, len(got), fs.sp.SnapshotCalls())
	}
	return got[0]
}

func replyNSCommand(namespace string) string {
	return "gc " + namespace + " reply-current --conversation-id " + replyNSConversationID + " --body-file <path>"
}

func strPtr(s string) *string { return &s }

func TestExtMsgInboundNotifyUsesRegisteredCommandNamespace(t *testing.T) {
	fs, srv, _, member := newReplyNSFixture(t)
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(replyNSDeclared)))

	postReplyNSInbound(t, fs, srv, "msg-ns-1", "hello from slack")

	notice := singleNudgeFor(t, fs, member.SessionName, "hello from slack")
	if want := replyNSCommand(replyNSDeclared); !strings.Contains(notice, want) {
		t.Fatalf("notice missing %q:\n%s", want, notice)
	}
	if !strings.Contains(notice, "To reply in Slack") {
		t.Fatalf("notice missing platform display %q:\n%s", "To reply in Slack", notice)
	}
	if strings.Contains(notice, "gc slack reply-current") {
		t.Fatalf("notice still advertises the provider-derived command:\n%s", notice)
	}
}

// The namespace lookup keys the conversation the way extmsg keys it, so an
// inbound message whose provider differs from the registration only in case,
// or whose account carries surrounding space, still names the declared
// command.
func TestExtMsgInboundNotifyUsesCommandNamespaceForNonCanonicalConversation(t *testing.T) {
	cases := []struct {
		name     string
		provider string
		account  string
	}{
		{"mixed-case provider", "Slack", replyNSAccount},
		{"padded account", replyNSProvider, " " + replyNSAccount},
		{"mixed-case provider and padded account", "Slack", " " + replyNSAccount},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs, srv, _, member := newReplyNSFixture(t)
			mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(replyNSDeclared)))
			conv := replyNSConversation()
			conv.Provider, conv.AccountID = tc.provider, tc.account

			postReplyNSInboundFor(t, fs, srv, conv, "msg-noncanonical-1", "non-canonical hello")

			notice := singleNudgeFor(t, fs, member.SessionName, "non-canonical hello")
			if want := replyNSCommand(replyNSDeclared); !strings.Contains(notice, want) {
				t.Fatalf("notice missing %q:\n%s", want, notice)
			}
		})
	}
}

func TestExtMsgOutboundPeerNotifyUsesRegisteredCommandNamespace(t *testing.T) {
	fs, srv, services, peer := newReplyNSFixture(t)
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(replyNSDeclared)))
	key := extmsg.AdapterKey{Provider: replyNSProvider, AccountID: replyNSAccount}
	if got := fs.adapterReg.CommandNamespace(key); got != replyNSDeclared {
		t.Fatalf("CommandNamespace after HTTP registration = %q, want %q", got, replyNSDeclared)
	}
	// Publish through the in-process fake instead of the registered callback
	// URL, keeping the namespace the HTTP registration declared.
	transport := &testExtMsgAdapter{}
	fs.adapterReg.RegisterWithCommandNamespace(key, transport, fs.adapterReg.CommandNamespace(key))

	publisher := createTestSession(t, fs.cityBeadStore, fs.sp, "Publisher")
	if _, err := services.Bindings.Bind(context.Background(), extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}, extmsg.BindInput{
		Conversation: replyNSConversation(),
		SessionID:    publisher.ID,
		Now:          time.Now().UTC(),
	}); err != nil {
		t.Fatalf("Bind(publisher): %v", err)
	}
	addReplyNSMember(t, services, publisher.ID)

	rec := postExtMsg(t, fs, srv, "/extmsg/outbound", map[string]any{
		"session_id":   publisher.ID,
		"conversation": conversationBody(replyNSConversation()),
		"text":         "status from publisher",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("outbound: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	srv.waitForBackground()
	if len(transport.publishCalls) != 1 {
		t.Fatalf("publish calls = %d, want 1", len(transport.publishCalls))
	}

	notice := singleNudgeFor(t, fs, peer.SessionName, "status from publisher")
	if want := replyNSCommand(replyNSDeclared); !strings.Contains(notice, want) {
		t.Fatalf("peer notice missing %q:\n%s", want, notice)
	}
	if got := nudgesFor(fs, publisher.SessionName, "status from publisher"); len(got) != 0 {
		t.Fatalf("publisher received its own peer notice: %q", got)
	}
}

// replyNSProviderReplyBlock is the provider-derived reply block gc rendered
// before command namespaces existed, up to the per-recipient handle.
const replyNSProviderReplyBlock = "To reply in Slack, write your response to a file and run:\n" +
	"  gc slack reply-current --conversation-id C123 --body-file <path>\n" +
	"Prefix your reply with your agent handle in bold"

func TestExtMsgInboundNotifyFallsBackToProviderWithoutCommandNamespace(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, fs *fakeState, srv *Server)
	}{
		{
			name: "registered without command_namespace",
			setup: func(t *testing.T, fs *fakeState, srv *Server) {
				mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, nil))
			},
		},
		{
			name:  "no adapter registered for the key",
			setup: func(*testing.T, *fakeState, *Server) {},
		},
		{
			name: "adapter registered for a different account",
			setup: func(t *testing.T, fs *fakeState, srv *Server) {
				mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, "T-other", strPtr(replyNSDeclared)))
			},
		},
		{
			name: "adapter registered for a different provider",
			setup: func(t *testing.T, fs *fakeState, srv *Server) {
				mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody("discord", replyNSAccount, strPtr(replyNSDeclared)))
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs, srv, _, member := newReplyNSFixture(t)
			tc.setup(t, fs, srv)

			postReplyNSInbound(t, fs, srv, "msg-fallback-1", "fallback hello")

			notice := singleNudgeFor(t, fs, member.SessionName, "fallback hello")
			if !strings.Contains(notice, replyNSProviderReplyBlock) {
				t.Fatalf("notice reply block differs from the provider-derived block %q:\n%s", replyNSProviderReplyBlock, notice)
			}
		})
	}

	t.Run("nil adapter registry", func(t *testing.T) {
		fs, srv, _, member := newReplyNSFixture(t)
		fs.adapterReg = nil

		srv.extmsgNotifyMembers(context.Background(), replyNSConversation(), "Alice", "human", "no registry hello", "", "")

		notice := singleNudgeFor(t, fs, member.SessionName, "no registry hello")
		if !strings.Contains(notice, replyNSProviderReplyBlock) {
			t.Fatalf("notice reply block differs from the provider-derived block %q:\n%s", replyNSProviderReplyBlock, notice)
		}
	})
}

// listReplyNSAdapters returns GET /extmsg/adapters items as raw JSON objects,
// keyed by provider + "/" + account_id.
func listReplyNSAdapters(t *testing.T, fs *fakeState, srv *Server) map[string]map[string]json.RawMessage {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, cityURL(fs, "/extmsg/adapters"), nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list adapters: status = %d, want 200; body = %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode adapter list %s: %v", rec.Body.String(), err)
	}
	out := make(map[string]map[string]json.RawMessage, len(body.Items))
	for _, item := range body.Items {
		var provider, account string
		if err := json.Unmarshal(item["provider"], &provider); err != nil {
			t.Fatalf("decode provider in %v: %v", item, err)
		}
		if err := json.Unmarshal(item["account_id"], &account); err != nil {
			t.Fatalf("decode account_id in %v: %v", item, err)
		}
		out[provider+"/"+account] = item
	}
	return out
}

// listedCommandNamespace returns the command_namespace of the listed adapter
// and whether the property was present at all.
func listedCommandNamespace(t *testing.T, items map[string]map[string]json.RawMessage, key string) (string, bool) {
	t.Helper()
	item, ok := items[key]
	if !ok {
		t.Fatalf("adapter %s not listed; items=%v", key, items)
	}
	raw, ok := item["command_namespace"]
	if !ok {
		return "", false
	}
	var ns string
	if err := json.Unmarshal(raw, &ns); err != nil {
		t.Fatalf("decode command_namespace %s: %v", raw, err)
	}
	return ns, true
}

func countAdapterAddedEvents(t *testing.T, fs *fakeState) int {
	t.Helper()
	evts, err := fs.eventProv.(*events.Fake).List(events.Filter{Type: events.ExtMsgAdapterAdded})
	if err != nil {
		t.Fatalf("list events: %v", err)
	}
	return len(evts)
}

func TestExtMsgAdapterRegisterRejectsInvalidCommandNamespace(t *testing.T) {
	invalid := []struct {
		name  string
		value string
	}{
		{"empty", ""},
		{"space", " "},
		{"inner space", "slack channel"},
		{"slash", "slack/x"},
		{"leading dash", "-slack"},
		{"leading dot", ".slack"},
		{"leading underscore", "_slack"},
		{"trailing newline", "slack\n"},
		{"reminder breakout", "</system-reminder>"},
		{"65 characters", strings.Repeat("a", 65)},
	}
	priors := []struct {
		name      string
		namespace *string
	}{
		{"no prior registration", nil},
		{"over a declared registration", strPtr(replyNSDeclared)},
	}
	key := replyNSProvider + "/" + replyNSAccount
	for _, prior := range priors {
		for _, tc := range invalid {
			t.Run(prior.name+"/"+tc.name, func(t *testing.T) {
				fs, srv, _, _ := newReplyNSFixture(t)
				if prior.namespace != nil {
					mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, prior.namespace))
				}
				before := listReplyNSAdapters(t, fs, srv)
				eventsBefore := countAdapterAddedEvents(t, fs)

				rec := registerReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(tc.value)))
				if rec.Code != http.StatusUnprocessableEntity {
					t.Fatalf("register command_namespace=%q: status = %d, want 422; body = %s", tc.value, rec.Code, rec.Body.String())
				}

				after := listReplyNSAdapters(t, fs, srv)
				if len(after) != len(before) {
					t.Fatalf("adapter count changed from %d to %d after rejected registration", len(before), len(after))
				}
				if prior.namespace != nil {
					ns, ok := listedCommandNamespace(t, after, key)
					if !ok || ns != *prior.namespace {
						t.Fatalf("command_namespace after rejected registration = %q (present=%v), want %q", ns, ok, *prior.namespace)
					}
				}
				if got := countAdapterAddedEvents(t, fs); got != eventsBefore {
					t.Fatalf("ExtMsgAdapterAdded events = %d after rejected registration, want %d", got, eventsBefore)
				}
			})
		}
	}

	for _, accepted := range []string{strings.Repeat("a", 64), "Slack.Channel"} {
		t.Run("accepts/"+accepted, func(t *testing.T) {
			fs, srv, _, _ := newReplyNSFixture(t)
			mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(accepted)))
			ns, ok := listedCommandNamespace(t, listReplyNSAdapters(t, fs, srv), key)
			if !ok || ns != accepted {
				t.Fatalf("listed command_namespace = %q (present=%v), want %q", ns, ok, accepted)
			}
		})
	}
}

func TestExtMsgAdapterReRegisterWithoutCommandNamespaceFallsBack(t *testing.T) {
	fs, srv, _, member := newReplyNSFixture(t)
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(replyNSDeclared)))
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, nil))

	postReplyNSInbound(t, fs, srv, "msg-rereg-1", "after re-register")

	notice := singleNudgeFor(t, fs, member.SessionName, "after re-register")
	if want := replyNSCommand(replyNSProvider); !strings.Contains(notice, want) {
		t.Fatalf("notice missing %q after re-registering without command_namespace:\n%s", want, notice)
	}
	if strings.Contains(notice, "gc "+replyNSDeclared+" ") {
		t.Fatalf("earlier command_namespace outlived its registration:\n%s", notice)
	}

	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr("slack-mini")))
	postReplyNSInbound(t, fs, srv, "msg-rereg-2", "after second re-register")
	notice = singleNudgeFor(t, fs, member.SessionName, "after second re-register")
	if want := replyNSCommand("slack-mini"); !strings.Contains(notice, want) {
		t.Fatalf("notice missing %q after re-registering with a new command_namespace:\n%s", want, notice)
	}
}

func TestExtMsgAdapterListReportsCommandNamespace(t *testing.T) {
	fs, srv, _, _ := newReplyNSFixture(t)
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody(replyNSProvider, replyNSAccount, strPtr(replyNSDeclared)))
	mustRegisterReplyNSAdapter(t, fs, srv, replyNSAdapterBody("discord", "acct-2", nil))

	items := listReplyNSAdapters(t, fs, srv)
	if ns, ok := listedCommandNamespace(t, items, "slack/T1"); !ok || ns != replyNSDeclared {
		t.Fatalf("slack/T1 command_namespace = %q (present=%v), want %q", ns, ok, replyNSDeclared)
	}
	if raw, ok := items["discord/acct-2"]["command_namespace"]; ok {
		t.Fatalf("undeclared adapter discord/acct-2 lists command_namespace %s, want the property absent", raw)
	}
}

func TestExtMsgAdapterCommandNamespaceSchema(t *testing.T) {
	type property struct {
		Type      json.RawMessage `json:"type"`
		Pattern   string          `json:"pattern"`
		MaxLength *int            `json:"maxLength"`
	}
	type schema struct {
		Properties map[string]property `json:"properties"`
		Required   []string            `json:"required"`
	}
	for _, specPath := range []string{
		"openapi.json",
		filepath.Join("..", "..", "docs", "reference", "schema", "openapi.json"),
	} {
		raw, err := os.ReadFile(specPath)
		if err != nil {
			t.Fatalf("read %s: %v", specPath, err)
		}
		var spec struct {
			Components struct {
				Schemas map[string]schema `json:"schemas"`
			} `json:"components"`
		}
		if err := json.Unmarshal(raw, &spec); err != nil {
			t.Fatalf("parse %s: %v", specPath, err)
		}
		for _, name := range []string{"ExtMsgAdapterRegisterInputBody", "ExtmsgAdapterInfo"} {
			s, ok := spec.Components.Schemas[name]
			if !ok {
				t.Fatalf("%s has no %s schema", specPath, name)
			}
			prop, ok := s.Properties["command_namespace"]
			if !ok {
				t.Fatalf("%s %s has no command_namespace property", specPath, name)
			}
			if string(prop.Type) != `"string"` {
				t.Fatalf("%s %s.command_namespace type = %s, want \"string\"", specPath, name, prop.Type)
			}
			for _, req := range s.Required {
				if req == "command_namespace" {
					t.Fatalf("%s %s lists command_namespace as required", specPath, name)
				}
			}
			if name != "ExtMsgAdapterRegisterInputBody" {
				continue
			}
			if prop.Pattern != "^[A-Za-z0-9][A-Za-z0-9._-]*$" {
				t.Fatalf("%s %s.command_namespace pattern = %q", specPath, name, prop.Pattern)
			}
			if prop.MaxLength == nil || *prop.MaxLength != 64 {
				t.Fatalf("%s %s.command_namespace maxLength = %v, want 64", specPath, name, prop.MaxLength)
			}
		}
	}
}

func TestFormatExtmsgNotifyReminderCommandNamespace(t *testing.T) {
	cases := []struct {
		name          string
		provider      string
		namespace     string
		wantCommand   string
		wantDisplay   string
		forbidCommand string
	}{
		{"declared", "slack", "slack-channel", "gc slack-channel reply-current --conversation-id C123 --body-file <path>", "To reply in Slack,", "gc slack reply-current"},
		{"declared verbatim, not lowercased", "slack", "Slack.Channel", "gc Slack.Channel reply-current --conversation-id C123 --body-file <path>", "To reply in Slack,", "gc slack.channel reply-current"},
		{"undeclared falls back to the lowercased provider", "Slack", "", "gc slack reply-current --conversation-id C123 --body-file <path>", "To reply in Slack,", "gc Slack reply-current"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := formatExtmsgNotifyReminder(extmsgNotifyReminder{
				Provider:         tc.provider,
				CommandNamespace: tc.namespace,
				ConversationID:   "C123",
				ActorDisplay:     "Alice",
				ActorKind:        "human",
				Text:             "hi",
				Handle:           "worker",
			})
			if !strings.Contains(got, tc.wantCommand) {
				t.Fatalf("reminder missing %q:\n%s", tc.wantCommand, got)
			}
			if !strings.Contains(got, tc.wantDisplay) {
				t.Fatalf("reminder missing %q:\n%s", tc.wantDisplay, got)
			}
			if strings.Contains(got, tc.forbidCommand) {
				t.Fatalf("reminder contains %q:\n%s", tc.forbidCommand, got)
			}
			if wantHeader := "New message in shared conversation " + tc.provider + "/C123:"; !strings.Contains(got, wantHeader) {
				t.Fatalf("reminder header missing %q:\n%s", wantHeader, got)
			}
		})
	}
}

// A notice under lane authority whose adapter declared the longest command
// namespace still fits a lane op's payload when its text is cut, and keeps
// the declared reply command.
func TestExtmsgNoticeUnderLaneWithCommandNamespaceFitsTheLanePayload(t *testing.T) {
	e, _ := laneMessageEnv(t, nil)
	info := e.session(t, "Member")
	s := e.server(t)
	namespace := strings.Repeat("n", 64)
	notice := s.extmsgNotice(extmsgNotifyReminder{
		Provider: "slack", CommandNamespace: namespace, ConversationID: "C123", ActorDisplay: "alice", ActorKind: "human",
		Text: strings.Repeat("é", 20<<10), RecipientSelector: info.ID, RecipientSessionID: info.ID, Handle: "worker",
	})
	if len(notice) > opjournal.MaxInlinePayload || !strings.Contains(notice, extmsgNoticeCutNote) {
		t.Fatalf("notice of %d bytes (limit %d), cut note present %v; want it cut to fit", len(notice), opjournal.MaxInlinePayload, strings.Contains(notice, extmsgNoticeCutNote))
	}
	if want := "gc " + namespace + " reply-current --conversation-id C123 --body-file <path>"; !strings.Contains(notice, want) {
		t.Fatalf("cut notice lost the declared reply command %q", want)
	}
}

// The Idempotency-Key body hash covers command_namespace: the same body
// replays once, and a different namespace under the key is a mismatch.
func TestExtMsgAdapterRegisterIdempotencyCoversCommandNamespace(t *testing.T) {
	state := newFakeState(t)
	state.adapterReg = extmsg.NewAdapterRegistry()
	h := newTestCityHandler(t, state)
	url := cityURL(state, "/extmsg/adapters")

	body := `{"provider":"slack","account_id":"T1","callback_url":"http://127.0.0.1:9/cb","command_namespace":"slack-channel"}`
	first := postIdempotent(t, h, url, "adapter-ns-idem-1", body)
	if first.Code != http.StatusCreated {
		t.Fatalf("first register: status = %d, want 201; body = %s", first.Code, first.Body.String())
	}
	replay := postIdempotent(t, h, url, "adapter-ns-idem-1", body)
	if replay.Code != http.StatusCreated || replay.Body.String() != first.Body.String() {
		t.Fatalf("replay: status = %d body = %s, want 201 %s", replay.Code, replay.Body.String(), first.Body.String())
	}
	if got := countAdapterAddedEvents(t, state); got != 1 {
		t.Fatalf("ExtMsgAdapterAdded fired %d times, want 1", got)
	}

	changed := `{"provider":"slack","account_id":"T1","callback_url":"http://127.0.0.1:9/cb","command_namespace":"slack-mini"}`
	mismatch := postIdempotent(t, h, url, "adapter-ns-idem-1", changed)
	if mismatch.Code != http.StatusUnprocessableEntity {
		t.Fatalf("same key, different command_namespace: status = %d, want 422; body = %s", mismatch.Code, mismatch.Body.String())
	}
	if got := state.adapterReg.CommandNamespace(extmsg.AdapterKey{Provider: "slack", AccountID: "T1"}); got != "slack-channel" {
		t.Fatalf("CommandNamespace after mismatched replay = %q, want slack-channel", got)
	}
	if got := countAdapterAddedEvents(t, state); got != 1 {
		t.Fatalf("ExtMsgAdapterAdded fired %d times after mismatch, want 1", got)
	}
}
