package api

import (
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/worker"
)

// P0's API half uses the actual API resolver, worker factory and session
// manager, observing the Config the recording provider receives. The worker
// create/resume halves are in cmd/gc/worker_operator_env_test.go.
func TestWorkerAndAPIStartsCarryOperatorEnvToProviderStart(t *testing.T) {
	start, _ := runOperatorEnvAPIStart(t)
	for key, want := range apiOperatorEnvWant() {
		if got, ok := start.OperatorEnv[key]; !ok || got != want {
			t.Errorf("Provider.Start OperatorEnv[%s] presence=%v, want the configured value", key, ok)
		}
	}
	if _, ok := start.OperatorEnv["GC_BIN"]; ok {
		t.Error("generated GC_BIN became operator-authored provenance")
	}
	for key := range start.OperatorEnv {
		if _, configured := apiOperatorEnvWant()[key]; !configured {
			t.Errorf("OperatorEnv includes non-configured key %s", key)
		}
	}
}

// P2: an API baseline is launch-only. A pass before implementation is recorded
// as a guard, not as a manufactured regression.
func TestWorkerAndAPIStartsWriteNoStartedHash(t *testing.T) {
	_, metadata := runOperatorEnvAPIStart(t)
	for _, key := range []string{"started_config_hash", "started_provision_hash", "started_launch_hash", "started_live_hash"} {
		if metadata[key] != "" {
			t.Errorf("launch-only API path wrote %s without a controller baseline", key)
		}
	}
}

func apiOperatorEnvWant() map[string]string {
	return map[string]string{
		"HOME":           "/configured/provider-home",
		"GC_HOME":        "/configured/workspace-state",
		"PATH":           "/configured/provider-bin",
		"ENV_PRECEDENCE": "provider",
		"WORKSPACE_ONLY": "workspace",
		"PROVIDER_ONLY":  "provider",
	}
}

func runOperatorEnvAPIStart(t *testing.T) (runtime.Config, map[string]string) {
	t.Helper()
	t.Setenv("USER", "HOST_ENV_SENTINEL_UNCONFIGURED_USER")
	fs := newSessionFakeState(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workspaceEnv := map[string]string{
		"HOME": "/configured/workspace-home", "GC_HOME": "/configured/workspace-state",
		"PATH": "/configured/workspace-bin", "ENV_PRECEDENCE": "workspace", "WORKSPACE_ONLY": "workspace",
	}
	fs.cfg.Workspace.Env = workspaceEnv
	provider := &config.ResolvedProvider{
		Name: "operator-env-fixture", Command: exe,
		Env: map[string]string{
			"HOME": "/configured/provider-home", "PATH": "/configured/provider-bin",
			"ENV_PRECEDENCE": "provider", "PROVIDER_ONLY": "provider",
		},
	}
	resolved, err := resolvedSessionConfigForProvider(fs.cityPath, configuredWorkspaceSessionEnv(fs.cfg), runtime.ProgramStatusOff,
		"", "", provider.Name, "Operator env fixture", "", nil, provider, "", fs.cityPath, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := New(fs)
	handle, err := srv.newResolvedWorkerSessionHandle(fs.Stores().Sessions(), resolved)
	if err != nil {
		t.Fatal(err)
	}
	info, err := handle.Create(t.Context(), worker.CreateModeStarted)
	if err != nil {
		t.Fatalf("API provider create: %v", err)
	}
	start := fs.sp.LastStartConfig(info.SessionName)
	if start == nil {
		t.Fatal("API Provider.Start was not observed")
	}
	if start.Env["USER"] != "HOST_ENV_SENTINEL_UNCONFIGURED_USER" {
		t.Fatal("fixture did not carry its unconfigured native USER to API Provider.Start")
	}
	for key, want := range apiOperatorEnvWant() {
		if key == "PATH" {
			continue // merged PATH also carries GC_BIN; OperatorEnv must not.
		}
		if start.Env[key] != want {
			t.Fatalf("fixture failed to reach API Provider.Start with configured Env[%s]", key)
		}
	}
	bead, err := fs.cityBeadStore.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return *start, bead.Metadata
}
