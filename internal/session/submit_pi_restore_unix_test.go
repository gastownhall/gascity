//go:build unix

package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
)

// Unix only: the transcript-reset failure is provoked by chmod 0o500 on the Pi
// session directory, and Windows ignores directory permission bits, so the
// reset would succeed there and the restore path would never run. The Windows
// gap is that failure injection, not a missing assertion: a Windows twin needs
// a handle-hold injection or a failure seam in the reset (PM decides, under
// ga-cmfibg8r).

func TestSubmitInterruptNowRestoresPiSessionWhenTranscriptResetFails(t *testing.T) {
	testPiRestoreAfterTranscriptResetFailure(t, ActorOperator, "")
}

// TestPiRestoreKeepsHeartbeatHold is the re-review's N1 on the restore path:
// a background interrupt_now to a live pi row with a heartbeat held_until
// restores the runtime it stopped without re-reading the hold.
func TestPiRestoreKeepsHeartbeatHold(t *testing.T) {
	testPiRestoreAfterTranscriptResetFailure(t, ActorAgent, "2099-01-01T00:00:00Z")
}

func testPiRestoreAfterTranscriptResetFailure(t *testing.T, policy ActorKind, heldUntil string) {
	t.Helper()
	store := beads.NewMemStore()
	sp := runtime.NewFake()
	mgr := newTestManager(t, store, sp)

	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Title: "", Command: "pi --session abc123", WorkDir: t.TempDir(), Provider: "pi", Env: nil, Resume: ProviderResume{}, Hints: runtime.Config{}, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if heldUntil != "" {
		if err := store.SetMetadata(info.ID, "held_until", heldUntil); err != nil {
			t.Fatal(err)
		}
	}
	sessionDir := t.TempDir()
	piSessionPath := filepath.Join(sessionDir, "2026-05-11T00-00-00-000Z_abc123.jsonl")
	piSession := strings.Join([]string{
		fmt.Sprintf(`{"type":"session","id":"abc123","cwd":%q}`, info.WorkDir),
		`{"type":"message","id":"u1","message":{"role":"user","content":"stable prompt"}}`,
		`{"type":"message","id":"a1","parentId":"u1","message":{"role":"assistant","content":"stable response","stopReason":"stop"}}`,
		`{"type":"message","id":"u2","parentId":"a1","message":{"role":"user","content":"interrupted prompt to replace"}}`,
		"",
	}, "\n")
	if err := os.WriteFile(piSessionPath, []byte(piSession), 0o600); err != nil {
		t.Fatalf("WriteFile pi session: %v", err)
	}
	if err := os.Chmod(sessionDir, 0o500); err != nil {
		t.Fatalf("Chmod session dir read-only: %v", err)
	}
	defer func() {
		if err := os.Chmod(sessionDir, 0o700); err != nil {
			t.Fatalf("restore session dir permissions: %v", err)
		}
	}()

	hints := runtime.Config{
		WorkDir: info.WorkDir,
		Env: map[string]string{
			"PI_CODING_AGENT_SESSION_DIR": sessionDir,
		},
	}
	_, err = mgr.Submit(context.Background(), testActor(mgr, policy), info.ID, "replace the current turn", BuildResumeCommand(info), hints, SubmitIntentInterruptNow)
	if err == nil {
		t.Fatal("Submit(interrupt_now) error = nil, want transcript reset failure")
	}
	if !strings.Contains(err.Error(), "writing temp file") && !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("Submit(interrupt_now) error = %v, want transcript write failure", err)
	}
	if !sp.IsRunning(info.SessionName) {
		t.Fatal("Pi session was not restored after transcript reset failure")
	}

	var sawStop, sawStart, sawNudge bool
	for _, call := range sp.Calls {
		if call.Method == "Stop" && call.Name == info.SessionName {
			sawStop = true
		}
		if call.Method == "Start" && call.Name == info.SessionName {
			sawStart = true
		}
		if call.Method == "NudgeNow" && call.Name == info.SessionName {
			sawNudge = true
		}
	}
	if !sawStop || !sawStart {
		t.Fatalf("calls = %#v, want Stop then Start restore after transcript reset failure", sp.Calls)
	}
	if sawNudge {
		t.Fatalf("calls = %#v, did not want replacement nudge after transcript reset failure", sp.Calls)
	}
	got, readErr := os.ReadFile(piSessionPath)
	if readErr != nil {
		t.Fatalf("ReadFile pi session: %v", readErr)
	}
	if !strings.Contains(string(got), "interrupted prompt to replace") {
		t.Fatalf("pi transcript was unexpectedly truncated after reset failure:\n%s", got)
	}
}
