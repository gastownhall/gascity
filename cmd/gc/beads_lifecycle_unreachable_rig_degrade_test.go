package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

// TestStartBeadsLifecycleDegradesWhenOneRigStoreIsUnreachable pins issue
// #6181: one rig whose beads store cannot be reached must not refuse the
// bead lifecycle (shared by supervisor city start and config reload) for the
// whole city. The healthy rig after it is still initialized, the lifecycle
// succeeds, and the failed rig is named on stderr.
func TestStartBeadsLifecycleDegradesWhenOneRigStoreIsUnreachable(t *testing.T) {
	cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "qcore", "healthy")
	useBdSchemaNoticesForTest(t)
	var inited []string
	old := startBeadsLifecycleInitRig
	startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
		inited = append(inited, dir)
		if dir == cfg.Rigs[0].Path {
			return errors.New("exec beads init: managed Dolt server unreachable")
		}
		return nil
	}
	t.Cleanup(func() { startBeadsLifecycleInitRig = old })

	var stderr bytes.Buffer
	err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr)
	if len(inited) != 2 || inited[1] != cfg.Rigs[1].Path {
		t.Errorf("rigs initialized = %v, want both, the healthy one after the unreachable one", inited)
	}
	if err != nil {
		t.Fatalf("startBeadsLifecycle refused the whole city for one unreachable rig: %v", err)
	}
	if !strings.Contains(stderr.String(), `"qcore"`) {
		t.Fatalf("stderr does not name the degraded rig qcore:\n%s", stderr.String())
	}
}
