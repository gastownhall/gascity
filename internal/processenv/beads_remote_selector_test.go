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

// Both rules for environment names hold on any host: exact off Windows, and
// case-insensitive on Windows, whose native CI lane does not run this package.
func TestIsBeadsRemoteSelectorEnvOnFollowsEachOSNameRule(t *testing.T) {
	for _, goos := range []string{"linux", "darwin", "windows"} {
		windows := goos == "windows"
		for key, want := range map[string]bool{
			"BD_REMOTE":    true,
			"bd_remote":    windows,
			"Bd_Remote":    windows,
			"BD_REMOTE_X":  false,
			"bd_remote_x":  false,
			"BEADS_REMOTE": false,
			"":             false,
		} {
			if got := isBeadsRemoteSelectorEnvOn(goos, key); got != want {
				t.Errorf("isBeadsRemoteSelectorEnvOn(%q, %q) = %v, want %v", goos, key, got, want)
			}
		}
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
