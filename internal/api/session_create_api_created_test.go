package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// apiCreatedKey is session.APICreatedMetadataKey, spelled out so the test
// reads the persisted row as a client would.
const apiCreatedKey = "api_created"

// TestSessionCreateStampsAPICreatedMarker pins SESSION-RECON-015's create
// half: both agent-create projections persist session_origin=ephemeral, and
// mark the row api_created exactly when the template supports multiple
// sessions (#6095).
func TestSessionCreateStampsAPICreatedMarker(t *testing.T) {
	createREST := func(t *testing.T, _ *fakeState, srv *Server) string {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, newPostRequest("/v0/sessions", strings.NewReader(`{"kind":"agent","name":"myrig/worker"}`)))
		if rec.Code != http.StatusAccepted {
			t.Fatalf("REST create status = %d, want %d; body: %s", rec.Code, http.StatusAccepted, rec.Body.String())
		}
		var resp sessionResponse
		if err := json.NewDecoder(rec.Body).Decode(&resp); err != nil {
			t.Fatalf("decode REST create: %v", err)
		}
		return resp.ID
	}
	createHuma := func(t *testing.T, fs *fakeState, srv *Server) string {
		t.Helper()
		out, err := srv.humaHandleSessionCreate(context.Background(), &SessionCreateInput{
			Body: sessionCreateBody{Kind: "agent", Name: "myrig/worker"},
		})
		if err != nil {
			t.Fatalf("humaHandleSessionCreate: %v", err)
		}
		success, failure := waitForSessionCreateResult(t, fs.eventProv, out.Body.RequestID)
		if success == nil {
			t.Fatalf("Huma create failed: %s: %s", failure.ErrorCode, failure.ErrorMessage)
		}
		return success.Session.ID
	}
	for _, projection := range []struct {
		name   string
		create func(*testing.T, *fakeState, *Server) string
	}{{"rest", createREST}, {"huma", createHuma}} {
		for _, shape := range []struct {
			name       string
			maxActive  *int
			wantMarker string
		}{
			{name: "multi-session", maxActive: nil, wantMarker: "true"},
			{name: "single-session", maxActive: intPtr(1), wantMarker: ""},
		} {
			t.Run(projection.name+"/"+shape.name, func(t *testing.T) {
				fs := newSessionFakeState(t)
				fs.cfg.Agents[0].MaxActiveSessions = shape.maxActive
				srv := New(fs)

				id := projection.create(t, fs, srv)
				bead, err := fs.cityBeadStore.Get(id)
				if err != nil {
					t.Fatalf("Get(%s): %v", id, err)
				}
				if got := bead.Metadata["session_origin"]; got != "ephemeral" {
					t.Errorf("session_origin = %q, want ephemeral", got)
				}
				if got := bead.Metadata[apiCreatedKey]; got != shape.wantMarker {
					t.Errorf("%s = %q, want %q", apiCreatedKey, got, shape.wantMarker)
				}
			})
		}
	}
}

// TestHumaSessionCreateRefusesClientAPICreatedMarker: a client cannot stamp
// the api_created provenance marker itself; Huma admits only client keys.
func TestHumaSessionCreateRefusesClientAPICreatedMarker(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg.Agents[0].MaxActiveSessions = nil
	srv := New(fs)
	_, err := srv.humaHandleSessionCreate(context.Background(), &SessionCreateInput{
		Body: sessionCreateBody{Kind: "agent", Name: "myrig/worker", Metadata: map[string]string{apiCreatedKey: "true"}},
	})
	if err == nil {
		t.Fatal("humaHandleSessionCreate accepted a client api_created key; want a 422 refusal")
	}
	var se huma.StatusError
	if !errors.As(err, &se) || se.GetStatus() != http.StatusUnprocessableEntity {
		t.Fatalf("err = %v, want a 422 refusal", err)
	}
}

// TestSessionResumeHintsAPICreatedAgentIsMouseOff pins the MouseOn rider of
// #6095 on the API-resume seam: an API-created agent row, as the reconcilers
// now keep it (session_origin=ephemeral, api_created), resumes mouse-off, while
// a provider-kind manual row still resumes mouse-on.
func TestSessionResumeHintsAPICreatedAgentIsMouseOff(t *testing.T) {
	resolved := &config.ResolvedProvider{Name: "stub"}
	apiRow := session.APIAgentCreateMetadata(map[string]string{"template": "worker"}, config.Agent{Name: "worker"}, "worker-adhoc")
	if apiRow[apiCreatedKey] != "true" {
		t.Fatalf("fixture row lacks the api_created marker: %v", apiRow)
	}
	if sessionResumeHints(resolved, "", nil, nil, sessionResumeInteractive(apiRow), runtime.ProgramStatusArm{}).MouseOn {
		t.Errorf("resume MouseOn = true for an API-created agent row %v, want false", apiRow)
	}
	manualRow := map[string]string{"template": "stub", "session_origin": "manual"}
	if !sessionResumeHints(resolved, "", nil, nil, sessionResumeInteractive(manualRow), runtime.ProgramStatusArm{}).MouseOn {
		t.Errorf("resume MouseOn = false for a provider-kind manual row, want true")
	}
}

// TestRESTSessionCreateRefusesAPICreatedOption: a REST client cannot smuggle
// the api_created marker through body options. A template option never
// becomes a session metadata key: an undeclared option is refused up front,
// and a declared one would travel only inside the template_overrides blob,
// which no classifier reads.
func TestRESTSessionCreateRefusesAPICreatedOption(t *testing.T) {
	fs := newSessionFakeState(t)
	fs.cfg.Agents[0].MaxActiveSessions = nil
	srv := New(fs)

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, newPostRequest("/v0/sessions",
		strings.NewReader(`{"kind":"agent","name":"myrig/worker","options":{"api_created":"true"}}`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("REST create status = %d, want %d (unknown option); body: %s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	assertNoSessionBeads(t, fs)
}
