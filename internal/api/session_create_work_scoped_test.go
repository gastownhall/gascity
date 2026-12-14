package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/session"
)

// TestAgentSessionCreateStampsWorkScopedMarker: POST /sessions kind=agent on
// a multi-session template creates a work-scoped row (session_origin
// ephemeral, work_scoped=true, no pool markers); on a single-session
// template the row stays unmarked.
func TestAgentSessionCreateStampsWorkScopedMarker(t *testing.T) {
	for _, c := range []struct {
		name       string
		maxActive  int
		wantMarker string
	}{
		{name: "multi-session", maxActive: 3, wantMarker: "true"},
		{name: "single-session", maxActive: 1, wantMarker: ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			fs := newSessionFakeState(t)
			fs.cfg.Agents[0].MaxActiveSessions = intPtr(c.maxActive)
			srv := New(fs)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, newPostRequest("/v0/sessions", strings.NewReader(`{"kind":"agent","name":"myrig/worker"}`)))
			if rec.Code != http.StatusAccepted {
				t.Fatalf("status = %d, want %d; body: %s", rec.Code, http.StatusAccepted, rec.Body.String())
			}
			var resp sessionResponse
			if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
				t.Fatalf("decode: %v", err)
			}
			bead, err := fs.cityBeadStore.Get(resp.ID)
			if err != nil {
				t.Fatalf("Get(%s): %v", resp.ID, err)
			}
			if got := bead.Metadata["session_origin"]; got != "ephemeral" {
				t.Fatalf("session_origin = %q, want ephemeral", got)
			}
			if got := bead.Metadata[session.WorkScopedMetadataKey]; got != c.wantMarker {
				t.Fatalf("%s = %q, want %q", session.WorkScopedMetadataKey, got, c.wantMarker)
			}
			if bead.Metadata["pool_managed"] != "" || bead.Metadata["pool_slot"] != "" {
				t.Fatalf("pool markers %q/%q, want none at create", bead.Metadata["pool_managed"], bead.Metadata["pool_slot"])
			}
		})
	}
}
