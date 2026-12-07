package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/worker"
)

// P0: inspect the actual Provider.Start argument after the production worker
// resolver, normalization, factory and session manager have all run. Companion
// API coverage lives in internal/api/session_operator_env_test.go.
func TestWorkerAndAPIStartsCarryOperatorEnvToProviderStart(t *testing.T) {
	for _, resume := range []bool{false, true} {
		name := "worker_create"
		if resume {
			name = "worker_resume"
		}
		t.Run(name, func(t *testing.T) {
			start, _ := runOperatorEnvWorkerStart(t, resume)
			for key, want := range workerOperatorEnvWant() {
				if got, ok := start.OperatorEnv[key]; !ok || got != want {
					t.Errorf("Provider.Start OperatorEnv[%s] presence=%v, want the configured value", key, ok)
				}
			}
			if _, ok := start.OperatorEnv["GC_BIN"]; ok {
				t.Error("generated GC_BIN became operator-authored provenance")
			}
			for key := range start.OperatorEnv {
				if _, configured := workerOperatorEnvWant()[key]; !configured {
					t.Errorf("OperatorEnv includes non-configured key %s", key)
				}
			}
		})
	}
}

// P2 is a guard if it already passes on main: these launch-only paths must not
// persist their own (different) fingerprints as controller drift baselines.
func TestWorkerAndAPIStartsWriteNoStartedHash(t *testing.T) {
	for _, resume := range []bool{false, true} {
		name := "worker_create"
		if resume {
			name = "worker_resume"
		}
		t.Run(name, func(t *testing.T) {
			_, metadata := runOperatorEnvWorkerStart(t, resume)
			for _, key := range []string{"started_config_hash", "started_provision_hash", "started_launch_hash", "started_live_hash"} {
				if metadata[key] != "" {
					t.Errorf("launch-only worker path wrote %s without a controller baseline", key)
				}
			}
		})
	}
}

func workerOperatorEnvWant() map[string]string {
	return map[string]string{
		"HOME":           "/configured/provider-home",
		"GC_HOME":        "/configured/workspace-state",
		"PATH":           "/configured/provider-bin",
		"ENV_PRECEDENCE": "agent",
		"AGENT_ONLY":     "agent",
		"WORKSPACE_ONLY": "workspace",
		"PROVIDER_ONLY":  "provider",
	}
}

func runOperatorEnvWorkerStart(t *testing.T, resume bool) (runtime.Config, map[string]string) {
	t.Helper()
	t.Setenv("USER", "HOST_ENV_SENTINEL_UNCONFIGURED_USER")
	cityPath := t.TempDir()
	resetCLIFactoryRecorders(t) // close event files before TempDir cleanup on Windows.
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writePhase0InterfaceCity(t, cityPath, fmt.Sprintf(`[workspace]
name = "operator-env-fixture"
[workspace.env]
HOME = "/configured/workspace-home"
GC_HOME = "/configured/workspace-state"
PATH = "/configured/workspace-bin"
ENV_PRECEDENCE = "workspace"
WORKSPACE_ONLY = "workspace"
[beads]
provider = "file"
[[agent]]
name = "runner"
provider = "fixture"
[agent.env]
ENV_PRECEDENCE = "agent"
AGENT_ONLY = "agent"
[providers.fixture]
command = %q
prompt_mode = "none"
[providers.fixture.env]
HOME = "/configured/provider-home"
PATH = "/configured/provider-bin"
ENV_PRECEDENCE = "provider"
PROVIDER_ONLY = "provider"
`, exe))
	cfg, err := loadCityConfig(cityPath)
	if err != nil {
		t.Fatal(err)
	}
	resolved, err := config.ResolveProvider(&cfg.Agents[0], &cfg.Workspace, cfg.Providers, func(string) (string, error) { return exe, nil })
	if err != nil {
		t.Fatal(err)
	}
	store, sp := beads.NewMemStore(), runtime.NewFake()
	factory, err := workerFactoryWithStaleKeyDetectionWaiter(cityPath, store, sp, cfg, func(context.Context, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	resolvedCfg, err := resolvedWorkerSessionConfigWithConfig(cityPath, "", "fixture", cityPath, "", "", "runner", "Operator env fixture", "", resolved, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyWorkerCreateRuntimeInputs(&resolvedCfg, cfg, cityPath, "runner", "", "", resolved); err != nil {
		t.Fatal(err)
	}
	handle, err := factory.SessionForResolvedRuntime(resolvedCfg)
	if err != nil {
		t.Fatal(err)
	}
	info, err := handle.Create(t.Context(), worker.CreateModeStarted)
	if err != nil {
		t.Fatalf("worker create: %v", err)
	}
	if resume {
		if err := handle.Stop(t.Context(), testOperatorIn(t, cityPath)); err != nil {
			t.Fatalf("worker suspend: %v", err)
		}
		handle, err = factory.SessionByID(info.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := handle.Attach(t.Context(), testActorIn(t, session.ActorOperator, cityPath)); err != nil {
			t.Fatalf("worker resume: %v", err)
		}
	}
	starts := 0
	for _, call := range sp.Calls {
		if call.Method == "Start" && call.Name == info.SessionName {
			starts++
		}
	}
	wantStarts := 1
	if resume {
		wantStarts++
	}
	if starts != wantStarts {
		t.Fatalf("recorded Provider.Start calls=%d, want %d", starts, wantStarts)
	}
	start := sp.LastStartConfig(info.SessionName)
	if start == nil {
		t.Fatal("Provider.Start was not observed")
	}
	if start.Env["USER"] != "HOST_ENV_SENTINEL_UNCONFIGURED_USER" {
		t.Fatal("fixture did not carry its unconfigured native USER to Provider.Start")
	}
	for key, want := range workerOperatorEnvWant() {
		if key == "PATH" {
			want = filepath.Dir(exe) + string(os.PathListSeparator) + want
		}
		if got := start.Env[key]; got != want {
			t.Fatalf("Provider.Start Env[%s] = %q, want %q", key, got, want)
		}
	}
	bead, err := store.Get(info.ID)
	if err != nil {
		t.Fatal(err)
	}
	return *start, bead.Metadata
}
