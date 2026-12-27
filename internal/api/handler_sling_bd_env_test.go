package api

import (
	"strings"
	"testing"
)

// TestMergeEnvForSlingDropsBdRemoteSelectorAndMigrateConsent: an API sling
// query runs bd from the supervisor, so its env carries neither an exported
// bd remote selector (beads 1.5 BD_REMOTE) nor bd's migrate consent, the same
// as the CLI sling (cmd/gc mergeRuntimeEnv).
func TestMergeEnvForSlingDropsBdRemoteSelectorAndMigrateConsent(t *testing.T) {
	t.Setenv("BD_REMOTE", "work")
	t.Setenv("BD_ALLOW_MIGRATE", "1")
	got := mergeEnvForSling(map[string]string{"GC_SLING_TARGET": "x", "BD_REMOTE": "other"})
	for _, entry := range got {
		if strings.HasPrefix(entry, "BD_REMOTE=") || strings.HasPrefix(entry, "BD_ALLOW_MIGRATE=") {
			t.Errorf("mergeEnvForSling kept %q", entry)
		}
	}
	found := false
	for _, entry := range got {
		if entry == "GC_SLING_TARGET=x" {
			found = true
		}
	}
	if !found {
		t.Errorf("mergeEnvForSling dropped an explicit override: %v", got)
	}
}

// A sling query's bd carries bd's personal-remote opt-out on.
func TestMergeEnvForSlingPinsBdPersonalRemotesOff(t *testing.T) {
	t.Setenv("BD_NO_PERSONAL_REMOTES", "0")
	var values []string
	for _, entry := range mergeEnvForSling(map[string]string{"BD_NO_PERSONAL_REMOTES": "false"}) {
		if key, value, ok := strings.Cut(entry, "="); ok && key == "BD_NO_PERSONAL_REMOTES" {
			values = append(values, value)
		}
	}
	if len(values) != 1 || values[0] != "1" {
		t.Fatalf("mergeEnvForSling BD_NO_PERSONAL_REMOTES = %q, want exactly one entry set to 1", values)
	}
}
