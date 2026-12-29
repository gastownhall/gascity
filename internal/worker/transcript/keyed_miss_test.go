package transcript

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/sessionlog"
)

// A session key names one conversation. When its transcript cannot be found,
// every resolver leaves the transcript unresolved instead of returning the
// work dir's newest file, which belongs to another conversation.
func TestKeyedMissNeverFallsBackToAnotherConversation(t *testing.T) {
	base := t.TempDir()
	workDir := filepath.Join(t.TempDir(), "project")
	slugDir := filepath.Join(base, sessionlog.ProjectSlug(workDir))
	if err := os.MkdirAll(slugDir, 0o755); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(slugDir, "11111111-0000-4000-8000-000000000000.jsonl")
	if err := os.WriteFile(unrelated, []byte(`{}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const key = "2a7799d0-1111-4222-8333-444444444444"

	for name, got := range map[string]string{
		"DiscoverPath":         DiscoverPath([]string{base}, "claude/tmux-cli", workDir, key),
		"DiscoverFallbackPath": DiscoverFallbackPath([]string{base}, "claude/tmux-cli", workDir, key),
	} {
		if got != "" {
			t.Fatalf("%s(keyed miss) = %q, want no file (the unrelated %q must not be returned)", name, got, unrelated)
		}
	}
	// Without a key, the work dir's newest transcript stays the best guess.
	if got := DiscoverPath([]string{base}, "claude/tmux-cli", workDir, ""); got != unrelated {
		t.Fatalf("DiscoverPath(no key) = %q, want the work dir's newest %q", got, unrelated)
	}
}

// Only a key resolved by the generic (Claude-style) by-id lookup, which an
// unknown or custom provider uses too, is final on a miss. An unset key, a family with its own finder (Copilot, Kiro,
// Antigravity, ...) and a family without SupportsIDLookup keep their existing
// fallback rules.
func TestKeyedMissIsFinalScope(t *testing.T) {
	const key = "2a7799d0-1111-4222-8333-444444444444"
	for _, tc := range []struct {
		provider, key string
		want          bool
	}{
		{"claude/tmux-cli", key, true},
		{"claude", key, true},
		// An unknown or custom provider name resolves with the generic lookup.
		{"my-custom-agent", key, true},
		{"claude/tmux-cli", "  ", false},
		{"copilot", key, false},
		{"kiro", key, false},
		{"antigravity", key, false},
		{"antigravity", "gc-123", false},
		{"kimi", key, false},
		{"codex/tmux-cli", key, false},
		{"gemini", key, false},
	} {
		if got := KeyedMissIsFinal(tc.provider, tc.key); got != tc.want {
			t.Errorf("KeyedMissIsFinal(%q, %q) = %v, want %v", tc.provider, tc.key, got, tc.want)
		}
	}
}

// The keyed lookup finds the transcript under another project dir than the
// work_dir's, where a provider that ran from another directory writes it.
func TestDiscoverPathFindsKeyedTranscriptOutsideWorkDirProject(t *testing.T) {
	base := t.TempDir()
	workDir := filepath.Join(t.TempDir(), "project")
	elsewhere := filepath.Join(base, sessionlog.ProjectSlug(filepath.Join(t.TempDir(), "elsewhere")))
	if err := os.MkdirAll(elsewhere, 0o755); err != nil {
		t.Fatal(err)
	}
	const key = "2a7799d0-1111-4222-8333-444444444444"
	want := filepath.Join(elsewhere, key+".jsonl")
	if err := os.WriteFile(want, []byte(`{}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := DiscoverPath([]string{base}, "claude/tmux-cli", workDir, key); got != want {
		t.Fatalf("DiscoverPath = %q, want %q", got, want)
	}
}
