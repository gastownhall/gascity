package tmux

import (
	"slices"
	"testing"
)

// TestDurableWithholdKeysIncludeBdRemoteSelector: a session pins BD_REMOTE
// empty (processenv.BeadsRemoteSelectorEnvKeys), and a warm respawn must keep
// that, or a relaunched agent picks BD_REMOTE back up from the tmux server's
// global env and its bd follows another service's remote.
func TestDurableWithholdKeysIncludeBdRemoteSelector(t *testing.T) {
	got := durableWithholdKeys(map[string]string{
		"BD_REMOTE":           "",
		"BEADS_DIR":           "",
		"GC_SPAWN_ORIGIN":     "",
		"GC_CONTROLLER_TOKEN": "",
		"CLAUDECODE":          "",
	})
	for _, want := range []string{"BD_REMOTE", "BEADS_DIR", "GC_SPAWN_ORIGIN", "GC_CONTROLLER_TOKEN"} {
		if !slices.Contains(got, want) {
			t.Errorf("durableWithholdKeys() = %v, missing %s", got, want)
		}
	}
	if slices.Contains(got, "CLAUDECODE") {
		t.Errorf("durableWithholdKeys() = %v, want the nesting flag left to the launch prefix", got)
	}
}
