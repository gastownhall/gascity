package session

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// A session whose provider ran from another directory than its work_dir (its
// process cwd moved) has its keyed transcript under that directory's project
// slug; the keyed lookup finds it there instead of reporting it absent or
// reading the work_dir's newest, unrelated file.
func TestTranscriptPathFindsKeyedTranscriptOutsideWorkDir(t *testing.T) {
	store := beads.NewMemStore()
	mgr := newTestManager(t, store, runtime.NewFake())
	workDir := t.TempDir()
	resume := ProviderResume{ResumeFlag: "--resume", ResumeStyle: "flag", SessionIDFlag: "--session-id"}
	info, err := mgr.CreateSession(context.Background(), CreateOptions{Template: "helper", Command: "claude", WorkDir: workDir, Provider: "claude", Resume: resume, ExtraMeta: map[string]string{"session_origin": "manual"}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if info.SessionKey == "" {
		t.Fatal("claude session has no session_key")
	}

	searchBase := t.TempDir()
	ownDir := filepath.Join(searchBase, sessionlog.ProjectSlug(workDir))
	otherDir := filepath.Join(searchBase, sessionlog.ProjectSlug(filepath.Join(t.TempDir(), "elsewhere")))
	for _, dir := range []string{ownDir, otherDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(ownDir, "unrelated.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(otherDir, info.SessionKey+".jsonl")
	if err := os.WriteFile(want, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	path, lookup, err := mgr.TranscriptPathClassified(info.ID, []string{searchBase})
	if err != nil {
		t.Fatalf("TranscriptPathClassified: %v", err)
	}
	if path != want || lookup != TranscriptFound {
		t.Fatalf("path=%q lookup=%v; want %q found", path, lookup, want)
	}
}
