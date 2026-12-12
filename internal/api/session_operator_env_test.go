package api

import (
	"maps"
	"os"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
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

// siteOperatorEnvWant is the workspace-then-provider layering the three
// remaining API start sites must hand to Provider.Start: the provider wins the
// shared key, neither layer is filtered, and nothing else joins it.
func siteOperatorEnvWant() map[string]string {
	return map[string]string{
		"HOME":           "/configured/provider-home",
		"GC_HOME":        "/configured/workspace-state",
		"PATH":           "/configured/provider-bin",
		"ENV_PRECEDENCE": "provider",
		"WORKSPACE_ONLY": "workspace",
		"PROVIDER_ONLY":  "provider",
	}
}

// configureOperatorEnvSites gives fs one workspace env layer and one provider
// env layer that share a key, and a template that resolves to that provider.
func configureOperatorEnvSites(fs *fakeState, agent config.Agent) {
	fs.cfg.Workspace.Env = map[string]string{
		"HOME": "/configured/workspace-home", "GC_HOME": "/configured/workspace-state",
		"PATH": "/configured/workspace-bin", "ENV_PRECEDENCE": "workspace", "WORKSPACE_ONLY": "workspace",
	}
	agent.Provider = "operator-env-site"
	fs.cfg.Agents = []config.Agent{agent}
	fs.cfg.Providers = map[string]config.ProviderSpec{
		"operator-env-site": {
			DisplayName: "Operator env site",
			Command:     "aimux",
			PathCheck:   "true", // /usr/bin/true, so LookPath succeeds in CI
			Env: map[string]string{
				"HOME": "/configured/provider-home", "PATH": "/configured/provider-bin",
				"ENV_PRECEDENCE": "provider", "PROVIDER_ONLY": "provider",
			},
		},
	}
}

func assertSiteOperatorEnv(t *testing.T, site string, got map[string]string) {
	t.Helper()
	want := siteOperatorEnvWant()
	if !maps.Equal(got, want) {
		t.Errorf("%s OperatorEnv = %v, want exactly the workspace-then-provider layers %v (no GC_BIN, no other key)", site, got, want)
	}
}

// P0 on the API named-session materialize path (session_resolution.go).
func TestAPINamedSessionMaterializeCarriesOperatorEnvToProviderStart(t *testing.T) {
	t.Setenv("USER", "HOST_ENV_SENTINEL_UNCONFIGURED_USER")
	fs := newSessionFakeState(t)
	configureOperatorEnvSites(fs, config.Agent{Name: "worker", Dir: "myrig", MaxActiveSessions: intPtr(1)})
	srv := New(fs)

	spec, ok, err := srv.findNamedSessionSpecForTarget("myrig/worker")
	if err != nil {
		t.Fatalf("findNamedSessionSpecForTarget: %v", err)
	}
	if !ok {
		t.Fatal("expected named session spec")
	}
	id, err := srv.materializeNamedSession(beadstest.Sessions(fs.cityBeadStore), spec)
	if err != nil {
		t.Fatalf("materializeNamedSession: %v", err)
	}
	bead, err := fs.cityBeadStore.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	start := fs.sp.LastStartConfig(bead.Metadata["session_name"])
	if start == nil {
		t.Fatal("named-session Provider.Start was not observed")
	}
	if start.Env["USER"] != "HOST_ENV_SENTINEL_UNCONFIGURED_USER" {
		t.Fatal("fixture did not carry its unconfigured native USER to Provider.Start")
	}
	assertSiteOperatorEnv(t, "named-session materialize", start.OperatorEnv)
}

// P0 on the API resume-command path (buildSessionResume, session_runtime.go).
func TestAPIBuildSessionResumeCarriesOperatorEnv(t *testing.T) {
	t.Setenv("USER", "HOST_ENV_SENTINEL_UNCONFIGURED_USER")
	fs := newSessionFakeState(t)
	configureOperatorEnvSites(fs, config.Agent{Name: "mayor"})
	srv := New(fs)

	_, hints, err := srv.buildSessionResume(session.Info{
		ID: "gc-1", Template: "mayor", Command: "aimux", Provider: "operator-env-site", WorkDir: "/tmp/workdir",
	})
	if err != nil {
		t.Fatalf("buildSessionResume: %v", err)
	}
	assertSiteOperatorEnv(t, "buildSessionResume", hints.OperatorEnv)
}

// P0 on the API resume-runtime path (resolveWorkerSessionRuntimeWithMetadata,
// session_runtime.go).
func TestAPIResolveWorkerSessionRuntimeCarriesOperatorEnv(t *testing.T) {
	t.Setenv("USER", "HOST_ENV_SENTINEL_UNCONFIGURED_USER")
	fs := newSessionFakeState(t)
	configureOperatorEnvSites(fs, config.Agent{Name: "mayor"})
	srv := New(fs)

	runtimeCfg, err := srv.resolveWorkerSessionRuntimeWithMetadata(session.Info{
		ID: "gc-1", Template: "mayor", Command: "aimux", Provider: "operator-env-site", WorkDir: "/tmp/workdir",
	}, "", nil)
	if err != nil {
		t.Fatalf("resolveWorkerSessionRuntimeWithMetadata: %v", err)
	}
	if runtimeCfg == nil {
		t.Fatal("resolveWorkerSessionRuntimeWithMetadata() = nil")
	}
	assertSiteOperatorEnv(t, "resolveWorkerSessionRuntimeWithMetadata", runtimeCfg.Hints.OperatorEnv)
}
