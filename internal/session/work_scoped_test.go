package session

import "testing"

// TestWorkScopedCreateMetadata pins the create-time stamp: origin ephemeral
// plus the work_scoped marker, caller keys preserved, a stale session_origin
// overridden (the marker's whole point is that a work-scoped row is never
// manual).
func TestWorkScopedCreateMetadata(t *testing.T) {
	t.Run("nil map", func(t *testing.T) {
		got := WorkScopedCreateMetadata(nil)
		if got["session_origin"] != "ephemeral" {
			t.Errorf("session_origin = %q, want ephemeral", got["session_origin"])
		}
		if got[WorkScopedMetadataKey] != "true" {
			t.Errorf("work_scoped = %q, want true", got[WorkScopedMetadataKey])
		}
	})
	t.Run("caller keys preserved, manual origin overridden", func(t *testing.T) {
		got := WorkScopedCreateMetadata(map[string]string{"template": "worker", "session_origin": "manual"})
		if got["template"] != "worker" {
			t.Errorf("template = %q, want worker (caller keys preserved)", got["template"])
		}
		if got["session_origin"] != "ephemeral" {
			t.Errorf("session_origin = %q, want ephemeral", got["session_origin"])
		}
		if got[WorkScopedMetadataKey] != "true" {
			t.Errorf("work_scoped = %q, want true", got[WorkScopedMetadataKey])
		}
	})
}
