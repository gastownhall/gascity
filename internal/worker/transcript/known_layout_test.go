package transcript

import "testing"

func TestHasKnownLayout(t *testing.T) {
	for provider, want := range map[string]bool{
		"claude": true, "claude-eco": true, "codex": true, "my-codex": true, "gemini": true, "mimocode": true, "opencode": true, "auto": true,
		"custom-wrapper": false, "": false,
	} {
		if got := HasKnownLayout(provider); got != want {
			t.Errorf("HasKnownLayout(%q) = %v, want %v", provider, got, want)
		}
	}
}
