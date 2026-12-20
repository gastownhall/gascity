package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// The transcript response says which provider conversation the transcript
// that was read records and when it was last written, so a reader can tell a stale transcript (an older conversation, or one that has
// not caught up with a pending turn) from a current one.
func TestHandleSessionTranscriptReportsItsSource(t *testing.T) {
	fs := newSessionFakeState(t)
	searchBase := t.TempDir()
	srv := New(fs)
	h := newTestCityHandlerWith(t, fs, srv)
	srv.sessionLogSearchPaths = []string{searchBase}

	mgr := session.NewManagerWithOptions(beadstest.Sessions(fs.cityBeadStore), fs.sp, session.WithCityPath(fs.cityPath))
	resume := session.ProviderResume{ResumeFlag: "--resume", ResumeStyle: "flag", SessionIDFlag: "--session-id"}
	workDir := t.TempDir()
	info, err := mgr.CreateSession(context.Background(), session.CreateOptions{Template: "myrig/worker", Title: "Chat", Command: "claude", WorkDir: workDir, Provider: "claude", Resume: resume, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	writeNamedSessionJSONL(t, searchBase, workDir, info.SessionKey+".jsonl",
		`{"uuid":"1","parentUuid":"","type":"user","message":{"role":"user","content":"hello"},"timestamp":"2026-06-01T09:00:00Z"}`,
	)
	path := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir), info.SessionKey+".jsonl")
	written := time.Date(2026, 6, 1, 9, 0, 5, 0, time.UTC)
	if err := os.Chtimes(path, written, written); err != nil {
		t.Fatal(err)
	}

	get := func(format string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", cityURL(fs, "/session/")+info.ID+"/transcript?tail=0&format="+format, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: status %d; body: %s", format, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}

	for _, format := range []string{"conversation", "raw", "structured"} {
		var resp struct {
			ProviderSessionID     string     `json:"provider_session_id"`
			TranscriptLastEntryAt *time.Time `json:"transcript_last_entry_at"`
			History               *struct {
				ProviderSessionID string `json:"provider_session_id"`
			} `json:"history"`
		}
		if err := json.Unmarshal(get(format), &resp); err != nil {
			t.Fatalf("%s: decode: %v", format, err)
		}
		if resp.ProviderSessionID != info.SessionKey {
			t.Fatalf("%s: provider_session_id = %q, want %q", format, resp.ProviderSessionID, info.SessionKey)
		}
		if resp.TranscriptLastEntryAt == nil || !resp.TranscriptLastEntryAt.Equal(written) {
			t.Fatalf("%s: transcript_last_entry_at = %v, want %v", format, resp.TranscriptLastEntryAt, written)
		}
		if resp.History != nil && resp.History.ProviderSessionID != resp.ProviderSessionID {
			t.Fatalf("%s: provider_session_id = %q disagrees with history.provider_session_id %q", format, resp.ProviderSessionID, resp.History.ProviderSessionID)
		}
	}
}
