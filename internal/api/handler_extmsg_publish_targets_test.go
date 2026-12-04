package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/extmsg"
)

// TestHandleExtMsgPublishTargetListFindsRoomBoundSession covers the read-time
// identity rule at the HTTP surface: a session materialized under a seat name
// discovers, by its live bead ID, a room it participates in through a
// participant record stored under that seat name.
func TestHandleExtMsgPublishTargetListFindsRoomBoundSession(t *testing.T) {
	fs := newSessionFakeState(t)
	srv := New(fs)
	t.Cleanup(srv.waitForBackground)

	services := extmsg.NewServices(beadstest.Mail(fs.cityBeadStore), beadstest.Sessions(fs.cityBeadStore))
	fs.extmsgSvc = &services

	ref := extmsg.ConversationRef{
		ScopeID:        "guild-1",
		Provider:       "discord",
		AccountID:      "acct-1",
		ConversationID: "room-1",
		Kind:           extmsg.ConversationRoom,
	}
	caller := extmsg.Caller{Kind: extmsg.CallerController, ID: "test"}
	group, err := services.Groups.EnsureGroup(context.Background(), caller, extmsg.EnsureGroupInput{
		RootConversation: ref,
		Mode:             extmsg.GroupModeLauncher,
	})
	if err != nil {
		t.Fatalf("EnsureGroup: %v", err)
	}
	// The participant is recorded under the seat name, before any session
	// bead carries that name.
	if _, err := services.Groups.UpsertParticipant(context.Background(), caller, extmsg.UpsertParticipantInput{
		GroupID:   group.ID,
		Handle:    "worker",
		SessionID: "myrig/worker",
	}); err != nil {
		t.Fatalf("UpsertParticipant: %v", err)
	}
	live := createTestSessionBead(t, fs.cityBeadStore, map[string]string{
		"template":     "myrig/worker",
		"alias":        "myrig/worker-1",
		"session_name": "myrig/worker",
		"state":        "active",
	}, "worker-1")

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		cityURL(fs, "/extmsg/publish-targets?session_id="+url.QueryEscape(live.ID)), nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var body struct {
		Items []extmsg.PublishTarget `json:"items"`
		Total int                    `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v; body: %s", err, rec.Body.String())
	}
	if body.Total != 1 || len(body.Items) != 1 {
		t.Fatalf("total = %d, items = %+v, want exactly one target", body.Total, body.Items)
	}
	target := body.Items[0]
	if target.Route != extmsg.PublishRouteGroup {
		t.Fatalf("route = %q, want %q", target.Route, extmsg.PublishRouteGroup)
	}
	if target.Conversation != ref {
		t.Fatalf("conversation = %+v, want %+v", target.Conversation, ref)
	}
	if target.GroupID != group.ID {
		t.Fatalf("group_id = %q, want %q", target.GroupID, group.ID)
	}
}
