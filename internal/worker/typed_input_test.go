package worker

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

func typedInputSession(t *testing.T, provider string) turnSession {
	t.Helper()
	return newTurnSession(t, profiled(runtime.ProfileTmux, runtime.FullFake{Fake: runtime.NewFake()}), provider, "")
}

func TestTypedInputReadsTheSessionsOwnTranscript(t *testing.T) {
	since := mustTurnTime(t, "2026-10-13T05:00:00Z")
	for _, tc := range []struct {
		text  string
		found bool
	}{
		{text: "a prompt", found: true},
		{text: "another prompt"},
	} {
		s := typedInputSession(t, "claude")
		s.writeCompletedTurn(t, "claude")
		scan, err := s.handle.TypedInput(context.Background(), "", since, []string{tc.text})
		if err != nil {
			t.Fatalf("TypedInput(%q): %v", tc.text, err)
		}
		want := InputAbsent
		if tc.found {
			want = InputFound
		}
		if len(scan.Inputs) != 1 || scan.Inputs[0].Verdict != want {
			t.Fatalf("TypedInput(%q) = %+v, want verdict %v", tc.text, scan.Inputs, want)
		}
	}
}

// A read that cannot tell is an error, never an absence.
func TestTypedInputCannotTell(t *testing.T) {
	since := time.Now().Add(-time.Hour)
	row := func(cwd string) string {
		return fmt.Sprintf(`{"type":"user","isSidechain":false,"cwd":%q,"timestamp":%q,"message":{"role":"user","content":"a prompt"}}`, cwd, time.Now().UTC().Format(time.RFC3339Nano))
	}
	for name, setup := range map[string]func(t *testing.T) turnSession{
		"no transcript": func(t *testing.T) turnSession { return typedInputSession(t, "claude") },
		"another conversation in the work directory": func(t *testing.T) turnSession {
			s := typedInputSession(t, "claude")
			writeTranscriptLines(t, filepath.Join(filepath.Dir(s.transcriptPath("claude")), "other-conversation.jsonl"), row(s.info.WorkDir))
			return s
		},
		"a rollout another conversation owns": func(t *testing.T) turnSession {
			s := typedInputSession(t, "codex")
			writeTranscriptLines(t, s.codexRolloutPath(s.info.SessionKey), codexMeta("019a0000-0000-7000-8000-0000000000ff", s.info.WorkDir))
			return s
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := setup(t)
			scan, err := s.handle.TypedInput(context.Background(), "", since, []string{"a prompt"})
			if err == nil || errors.Is(err, ErrNoReceiptSource) {
				t.Fatalf("TypedInput = %+v, %v; want a cannot-tell error", scan, err)
			}
		})
	}
}

func TestTypedInputWithoutAReceiptSource(t *testing.T) {
	for name, s := range map[string]turnSession{
		"a family without an input reader":          typedInputSession(t, "gemini"),
		"a runtime that keeps no local transcripts": newTurnSession(t, runtime.NewFake(), "claude", ""),
	} {
		t.Run(name, func(t *testing.T) {
			scan, err := s.handle.TypedInput(context.Background(), "", time.Now(), []string{"a prompt"})
			if !errors.Is(err, ErrNoReceiptSource) {
				t.Fatalf("TypedInput = %+v, %v; want ErrNoReceiptSource", scan, err)
			}
		})
	}
}
