package processenv

import (
	"runtime"
	"testing"
)

// The selector match is exact except on Windows, where environment names are
// case-insensitive and bd reads bd_remote as BD_REMOTE.
func TestIsBeadsRemoteSelectorEnvMatchesCaseOnlyOnWindows(t *testing.T) {
	if !IsBeadsRemoteSelectorEnv("BD_REMOTE") {
		t.Fatal(`IsBeadsRemoteSelectorEnv("BD_REMOTE") = false`)
	}
	if IsBeadsRemoteSelectorEnv("BD_REMOTE_X") || IsBeadsRemoteSelectorEnv("BEADS_REMOTE") {
		t.Fatal("IsBeadsRemoteSelectorEnv matched a different name")
	}
	if got, want := IsBeadsRemoteSelectorEnv("bd_remote"), runtime.GOOS == "windows"; got != want {
		t.Fatalf(`IsBeadsRemoteSelectorEnv("bd_remote") = %v, want %v on %s`, got, want, runtime.GOOS)
	}
}

// Every session starts with each selector pinned empty.
func TestProviderProcessPassthroughEnvPinsBeadsRemoteSelectorsEmpty(t *testing.T) {
	t.Setenv("BD_REMOTE", "work")
	env := ProviderProcessPassthroughEnv()
	for _, key := range BeadsRemoteSelectorEnvKeys {
		if got, ok := env[key]; !ok || got != "" {
			t.Errorf("ProviderProcessPassthroughEnv()[%s] = %q (present=%v), want pinned empty", key, got, ok)
		}
	}
}
