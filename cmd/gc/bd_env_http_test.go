package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeHTTPScopeMetadata(t *testing.T, scope string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(scope, ".beads", "metadata.json"), []byte(`{"database":"beads.db","backend":"http"}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// requireHTTPBackendEnv asserts the shape of the http arm: no forced backend
// (bd reads metadata.json and the sidecar itself) and every projected Dolt key
// present but empty, so a tmux session drops values inherited from the server.
// BEADS_CREDENTIALS_FILE is also an input to bd's http credential ladder, which
// the arm carries (bd_env_http_credentials_test.go), so it is not checked here.
func requireHTTPBackendEnv(t *testing.T, env map[string]string) {
	t.Helper()
	for _, key := range projectedBeadsBackendEnvKeys {
		if v, ok := env[key]; ok {
			t.Fatalf("%s = %q projected for an http scope; bd must read metadata.json", key, v)
		}
	}
	for _, key := range projectedDoltEnvKeys {
		if containsString(httpBackendCredentialEnvKeys, key) {
			if _, ok := env[key]; !ok {
				t.Fatalf("%s absent; want it present (projected or explicitly empty)", key)
			}
			continue
		}
		v, ok := env[key]
		if !ok {
			t.Fatalf("%s absent; want an explicit empty so a session drops a stale value", key)
		}
		if v != "" {
			t.Fatalf("%s = %q, want empty for an http scope", key, v)
		}
	}
	for _, key := range []string{"BEADS_DOLT_PROXIED_SERVER", "GC_DOLT_DATA_DIR", "BEADS_DOLT_AUTO_START", "BEADS_DOLT_SERVER_MODE"} {
		if v, ok := env[key]; ok && v != "" {
			t.Fatalf("%s = %q, want it cleared for an http scope", key, v)
		}
	}
}

// The http arm carries no Dolt endpoint, no managed-Dolt lifecycle key and no
// forced backend.
func TestApplyHTTPBackendEnvClearsDoltAndBackend(t *testing.T) {
	env := map[string]string{
		"GC_DOLT_HOST":              "127.0.0.1",
		"GC_DOLT_PORT":              "3307",
		"BEADS_DOLT_SERVER_PORT":    "3307",
		"BEADS_DOLT_PROXIED_SERVER": "1",
		"GC_DOLT_DATA_DIR":          "/city/.beads/dolt",
		"BEADS_DOLT_AUTO_START":     "1",
		"BEADS_BACKEND":             "dolt",
		"GC_BEADS_BACKEND":          "dolt",
		"BD_BIN":                    "/opt/bd",
	}
	applyHTTPBackendEnv(env)
	requireHTTPBackendEnv(t, env)
	if env["BD_BIN"] != "/opt/bd" {
		t.Fatalf("BD_BIN = %q, want unrelated keys kept", env["BD_BIN"])
	}
	applyHTTPBackendEnv(nil) // must not panic
}

func TestApplyCityStorageBindingEnvBindsHTTPCity(t *testing.T) {
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	env := map[string]string{"GC_DOLT_PORT": "3307", "BEADS_BACKEND": "dolt"}
	bound, err := applyCityStorageBindingEnv(env, city)
	if err != nil || !bound {
		t.Fatalf("applyCityStorageBindingEnv() = (%v, %v), want (true, nil)", bound, err)
	}
	requireHTTPBackendEnv(t, env)
}

// An http rig under a Dolt city: the rig's own metadata decides, so the rig
// env carries the http arm even though the city env it is built on has Dolt.
func TestApplyCanonicalScopeBackendEnvBindsHTTPRig(t *testing.T) {
	city := t.TempDir()
	rig := filepath.Join(city, "frontend")
	writeHTTPScopeMetadata(t, rig)
	env := map[string]string{"GC_DOLT_HOST": "127.0.0.1", "GC_DOLT_PORT": "3307", "BEADS_BACKEND": "dolt"}
	applied, err := applyCanonicalScopeBackendEnv(env, city, rig)
	if err != nil || !applied {
		t.Fatalf("applyCanonicalScopeBackendEnv() = (%v, %v), want (true, nil)", applied, err)
	}
	requireHTTPBackendEnv(t, env)
}

func TestScopeStoreIsExternallyBoundForOwnHTTPMetadataOnly(t *testing.T) {
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	if bound, err := scopeStoreIsExternallyBound(city, city); err != nil || !bound {
		t.Fatalf("http city: bound = (%v, %v), want (true, nil)", bound, err)
	}
	rig := filepath.Join(city, "rig")
	if err := os.MkdirAll(rig, 0o755); err != nil {
		t.Fatal(err)
	}
	// A rig with no metadata of its own does not inherit an http binding: bd
	// resolves the remote target from the scope's own sidecar.
	if bound, err := scopeStoreIsExternallyBound(city, rig); err != nil || bound {
		t.Fatalf("plain rig under http city: bound = (%v, %v), want (false, nil)", bound, err)
	}
}

func TestSchemaMigrationScopeEligibleSkipsHTTPScope(t *testing.T) {
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	if schemaMigrationScopeEligible(city, city) {
		t.Fatal("an http scope has no local schema and must never be probed or told to migrate")
	}
}
