package orders

import "testing"

// TestReservedExecEnvKeysIncludeBdAutoBackup guards ga-0eq: the controller
// forces bd's PersistentPostRun auto-backup off via BD_BACKUP_ENABLED, so an
// order's [order.env] must not be able to re-enable the destructive
// backup_export sync that wedged the town on 2026-06-08.
func TestReservedExecEnvKeysIncludeBdAutoBackup(t *testing.T) {
	for _, key := range []string{"BD_BACKUP_ENABLED", "BEADS_BACKUP_ENABLED"} {
		if !IsReservedExecEnvKey(key) {
			t.Errorf("IsReservedExecEnvKey(%q) = false, want true", key)
		}
	}
}

// TestValidateExecEnvOverridesRejectsBdAutoBackup confirms the reservation is
// enforced end-to-end through the order validation path.
func TestValidateExecEnvOverridesRejectsBdAutoBackup(t *testing.T) {
	order := Order{Name: "o", Env: map[string]string{"BD_BACKUP_ENABLED": "true"}}
	if err := ValidateExecEnvOverrides(order); err == nil {
		t.Fatal("ValidateExecEnvOverrides() = nil, want error for reserved BD_BACKUP_ENABLED override")
	}
}

// TestReservedExecEnvKeysIncludeBdContributorRouting guards the
// contributor-routing opt-out: gc forces bd's fork/contributor auto-routing
// off via BD_ROUTING_MODE, so an order's [order.env] must not be able to
// re-enable the split-brain routing that diverts create/list/update to an
// out-of-band store.
func TestReservedExecEnvKeysIncludeBdContributorRouting(t *testing.T) {
	for _, key := range []string{"BD_ROUTING_MODE", "BEADS_ROUTING_MODE"} {
		if !IsReservedExecEnvKey(key) {
			t.Errorf("IsReservedExecEnvKey(%q) = false, want true", key)
		}
	}
}

// TestValidateExecEnvOverridesRejectsBdContributorRouting confirms the
// reservation is enforced end-to-end through the order validation path.
func TestValidateExecEnvOverridesRejectsBdContributorRouting(t *testing.T) {
	order := Order{Name: "o", Env: map[string]string{"BD_ROUTING_MODE": "auto"}}
	if err := ValidateExecEnvOverrides(order); err == nil {
		t.Fatal("ValidateExecEnvOverrides() = nil, want error for reserved BD_ROUTING_MODE override")
	}
}

// TestReservedExecEnvKeysIncludeBdRemoteSelector: gc resolves the order's store
// itself, so an order's [order.env] cannot point its bd at a saved remote
// (beads 1.5 BD_REMOTE); it is refused loudly rather than dropped.
func TestReservedExecEnvKeysIncludeBdRemoteSelector(t *testing.T) {
	if !IsReservedExecEnvKey("BD_REMOTE") {
		t.Fatal(`IsReservedExecEnvKey("BD_REMOTE") = false, want true`)
	}
	order := Order{Name: "o", Env: map[string]string{"BD_REMOTE": "work"}}
	if err := ValidateExecEnvOverrides(order); err == nil {
		t.Fatal("ValidateExecEnvOverrides() = nil, want error for reserved BD_REMOTE override")
	}
}

// TestMergeConditionEnvDropsBdRemoteSelectorAndMigrateConsent: a condition
// check inherits the controller's environment, so an exported BD_REMOTE or
// migrate consent must not survive the merge, whichever side carries it.
func TestMergeConditionEnvDropsBdRemoteSelectorAndMigrateConsent(t *testing.T) {
	environ := []string{"PATH=/usr/bin", "BD_REMOTE=work", "BD_ALLOW_MIGRATE=1"}
	extra := []string{"BEADS_DIR=/x/.beads", "BD_REMOTE=other"}
	got := mergeConditionEnv(environ, extra)
	for _, entry := range got {
		for _, key := range []string{"BD_REMOTE=", "BD_ALLOW_MIGRATE="} {
			if len(entry) >= len(key) && entry[:len(key)] == key {
				t.Errorf("mergeConditionEnv kept %q", entry)
			}
		}
	}
	foundDir := false
	for _, entry := range got {
		if entry == "BEADS_DIR=/x/.beads" {
			foundDir = true
		}
	}
	if !foundDir {
		t.Errorf("mergeConditionEnv dropped BEADS_DIR: %v", got)
	}
}

// An order may not turn bd's personal-remote opt-out off for gc's bd: the key
// is reserved, like BD_REMOTE.
func TestReservedExecEnvKeysIncludeBdPersonalRemotesOptOut(t *testing.T) {
	if !IsReservedExecEnvKey("BD_NO_PERSONAL_REMOTES") {
		t.Fatal(`IsReservedExecEnvKey("BD_NO_PERSONAL_REMOTES") = false, want true`)
	}
	order := Order{Name: "o", Env: map[string]string{"BD_NO_PERSONAL_REMOTES": "0"}}
	if err := ValidateExecEnvOverrides(order); err == nil {
		t.Fatal("ValidateExecEnvOverrides() = nil, want error for a reserved BD_NO_PERSONAL_REMOTES override")
	}
}

// A condition check's bd carries the opt-out on, whatever either side said.
func TestMergeConditionEnvPinsBdPersonalRemotesOff(t *testing.T) {
	got := mergeConditionEnv([]string{"PATH=/usr/bin", "BD_NO_PERSONAL_REMOTES=0"}, []string{"BD_NO_PERSONAL_REMOTES=false"})
	var values []string
	for _, entry := range got {
		if len(entry) > len("BD_NO_PERSONAL_REMOTES=") && entry[:len("BD_NO_PERSONAL_REMOTES=")] == "BD_NO_PERSONAL_REMOTES=" {
			values = append(values, entry[len("BD_NO_PERSONAL_REMOTES="):])
		}
	}
	if len(values) != 1 || values[0] != "1" {
		t.Fatalf("mergeConditionEnv BD_NO_PERSONAL_REMOTES = %q, want exactly one entry set to 1", values)
	}
}
