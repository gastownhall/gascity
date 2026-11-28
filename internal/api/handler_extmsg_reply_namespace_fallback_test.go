package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/extmsg"
)

// TestExtMsgInboundNotifyFallsBackToProviderWithoutCommandNamespace covers
// AC-3 of gastownhall/gascity#5166: when the conversation's adapter did not
// declare a command namespace — registered without the field, not registered
// at all (the window after a controller restart, before the adapter
// re-registers), or no adapter registry — the member notice's reply block is
// byte-identical to the output before the field existed, naming
// `gc <provider> reply-current` after "To reply in <Provider>".
func TestExtMsgInboundNotifyFallsBackToProviderWithoutCommandNamespace(t *testing.T) {
	wantBlock := "To reply in Slack, write your response to a file and run:\n" +
		"  gc slack reply-current --conversation-id C123 --body-file <path>\n"

	cases := []struct {
		name  string
		setup func(fs *fakeState)
	}{
		{
			name: "registered without a declaration",
			setup: func(fs *fakeState) {
				registry := extmsg.NewAdapterRegistry()
				registry.Register(extmsg.AdapterKey{Provider: "slack", AccountID: "T1"}, &testExtMsgAdapter{})
				fs.adapterReg = registry
			},
		},
		{
			name: "no adapter for the key",
			setup: func(fs *fakeState) {
				fs.adapterReg = extmsg.NewAdapterRegistry()
			},
		},
		{
			name: "no adapter registry",
			setup: func(fs *fakeState) {
				fs.adapterReg = nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := newSessionFakeState(t)
			srv := New(fs)
			tc.setup(fs)
			services := extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore))
			fs.extmsgSvc = &services

			member := createTestSession(t, fs.cityBeadStore, fs.sp, "Member")
			ref := extmsg.ConversationRef{
				ScopeID:        "T1",
				Provider:       "slack",
				AccountID:      "T1",
				ConversationID: "C123",
				Kind:           extmsg.ConversationDM,
			}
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

			// The notify path the inbound handler runs in the background.
			srv.extmsgNotifyMembers(context.Background(), ref, "Alice", "human", "hello", "", "")

			nudge := nudgeForSession(t, fs, member.SessionName, tc.name)
			if !strings.Contains(nudge, wantBlock) {
				t.Fatalf("%s: reply block not byte-identical to the provider-derived fallback:\n%s", tc.name, nudge)
			}
			if got := strings.Count(nudge, "reply-current"); got != 1 {
				t.Fatalf("%s: reply-current appears %d times, want exactly 1:\n%s", tc.name, got, nudge)
			}
		})
	}
}
