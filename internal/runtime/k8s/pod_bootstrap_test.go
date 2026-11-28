package k8s

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// TestStagedBootstrapHasUsableLedgerInput observes the effective gc init
// invocation, including the pod environment it inherits. A local bootstrap
// may clear the external target, or supply its complete canonical identity.
func TestStagedBootstrapHasUsableLedgerInput(t *testing.T) {
	for _, tc := range []struct {
		name, host, port, marker, wantHost, wantPort string
	}{
		{"managed withheld port", "", "", "1", podManagedDoltHost, podManagedDoltPort},
		{"managed remapped port", "", "31364", "", podManagedDoltHost, podManagedDoltPort},
		{"explicit external", "ledger.example.test", "4406", "", "ledger.example.test", "4406"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			files := map[string]string{
				"city.toml":            "[workspace]\nname = \"bootstrap-test\"\n",
				".beads/config.yaml":   "issue-prefix: qa\n",
				".beads/identity.toml": "[project]\nid = \"prj_canonical\"\n",
				".beads/metadata.json": `{"backend":"dolt","dolt_mode":"server","dolt_database":"bd_prj_canonical","project_id":"prj_canonical"}`,
			}
			for rel, body := range files {
				file := filepath.Join(city, filepath.FromSlash(rel))
				if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			fake := newFakeK8sOps()
			fake.execFunc = func(_ string, cmd []string) (string, error) {
				if len(cmd) == 6 && cmd[5] == archiveExtractAck {
					return archiveExtractAck, nil
				}
				return "", nil
			}
			p := newProviderWithOps(fake)
			p.postStartSettle = 0
			var warnings bytes.Buffer
			p.stderr = &warnings
			cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: map[string]string{
				"GC_CITY": city, "GC_STORE_ROOT": city, "GC_AGENT": "test-worker",
				"GC_BEADS_PREFIX": "qa", "GC_DOLT_HOST": tc.host, "GC_DOLT_PORT": tc.port,
				"GC_DOLT_MANAGED_LOCAL": tc.marker,
			}}
			if err := p.Start(context.Background(), "gc-test-agent", cfg); err != nil {
				t.Fatalf("Start with canonical staged city: %v", err)
			}
			pod := fake.pods["gc-test-agent"]
			if pod == nil {
				t.Fatal("successful Start left no pod")
			}
			inherited := map[string]string{}
			for _, env := range pod.Spec.Containers[0].Env {
				inherited[env.Name] = env.Value
			}
			if inherited["GC_DOLT_HOST"] != tc.wantHost || inherited["GC_DOLT_PORT"] != tc.wantPort {
				t.Errorf("running pod ledger = %s:%s, want %s:%s", inherited["GC_DOLT_HOST"], inherited["GC_DOLT_PORT"], tc.wantHost, tc.wantPort)
			}
			var initCmd []string
			for _, call := range fake.calls {
				if call.method == "execInPod" && isPodCityInit(call.cmd) {
					initCmd = call.cmd
					break
				}
			}
			if initCmd == nil {
				t.Fatal("staged Start did not initialize the pod city")
			}
			effective, args := podInitInputs(t, inherited, initCmd)
			host := podInitOption(args, "--dolt-host", effective["GC_DOLT_HOST"])
			port := podInitOption(args, "--dolt-port", effective["GC_DOLT_PORT"])
			database := podInitOption(args, "--dolt-database", effective["GC_DOLT_DATABASE"])
			project := podInitOption(args, "--dolt-project-id", effective["GC_BEADS_PROJECT_ID"])
			if host != "" {
				if host != tc.wantHost || port != tc.wantPort || database != "bd_prj_canonical" {
					t.Errorf("bootstrap external target = %s:%s/%s, want canonical %s:%s/bd_prj_canonical; command=%v", host, port, database, tc.wantHost, tc.wantPort, initCmd)
				}
				// gc init may derive the same project from bd_<project>.
				if project != "" && project != "prj_canonical" {
					t.Errorf("bootstrap project = %q, want prj_canonical", project)
				}
			} else if port != "" || database != "" || project != "" {
				t.Errorf("local bootstrap retained a partial external target: port=%q database=%q project=%q", port, database, project)
			}
			if effective["GC_DOLT"] != "skip" {
				t.Errorf("bootstrap GC_DOLT = %q, want skip", effective["GC_DOLT"])
			}
			if warnings.Len() != 0 {
				t.Errorf("valid canonical bootstrap warned: %s", &warnings)
			}
			for rel, want := range files {
				got, err := os.ReadFile(filepath.Join(city, filepath.FromSlash(rel)))
				if err != nil || string(got) != want {
					t.Errorf("controller source %s changed: %q, %v", rel, got, err)
				}
			}
		})
	}
}

// TestStagedStartFailsOnCityBootstrapError prevents a required init failure
// from being reported as a runnable session or releasing its entrypoint.
func TestStagedStartFailsOnCityBootstrapError(t *testing.T) {
	fake := newFakeK8sOps()
	bootstrapErr := errors.New("pod city bootstrap failed")
	fake.execFunc = func(_ string, cmd []string) (string, error) {
		if isPodCityInit(cmd) {
			return "", bootstrapErr
		}
		return "", nil
	}
	p := newProviderWithOps(fake)
	p.postStartSettle = 0
	city := filepath.Join(t.TempDir(), "missing-city")
	cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: map[string]string{"GC_CITY": city, "GC_AGENT": "test-worker"}}
	if err := p.Start(context.Background(), "gc-test-agent", cfg); !errors.Is(err, bootstrapErr) {
		t.Errorf("Start = %v, want required bootstrap failure %v", err, bootstrapErr)
	}
	if _, exists := fake.pods["gc-test-agent"]; exists {
		t.Error("failed city bootstrap left the pod running")
	}
	for _, call := range fake.calls {
		if call.method == "execInPod" && len(call.cmd) == 2 && call.cmd[0] == "touch" && call.cmd[1] == "/workspace/.gc-workspace-ready" {
			t.Error("failed city bootstrap released .gc-workspace-ready")
		}
	}
}

// TestStagedStartRejectsUnusableLedgerInput requires failure before the agent
// can run when neither projected nor staged state supplies a usable target.
func TestStagedStartRejectsUnusableLedgerInput(t *testing.T) {
	for _, tc := range []struct{ name, prefix, port string }{
		{"missing prefix", "", "4406"},
		{"invalid port", "qa", "not-a-port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := newFakeK8sOps()
			p := newProviderWithOps(fake)
			p.postStartSettle = 0
			city := filepath.Join(t.TempDir(), "no-canonical-state")
			cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: map[string]string{
				"GC_CITY": city, "GC_AGENT": "test-worker", "GC_DOLT_HOST": "ledger.example.test",
				"GC_DOLT_PORT": tc.port, "GC_BEADS_PREFIX": tc.prefix,
				"GC_DOLT_DATABASE": "bd_prj_canonical", "GC_BEADS_PROJECT_ID": "prj_canonical",
			}}
			if err := p.Start(context.Background(), "gc-test-agent", cfg); err == nil {
				t.Error("Start accepted unusable projected ledger input without canonical staged state")
			}
			if _, exists := fake.pods["gc-test-agent"]; exists {
				t.Error("unusable ledger input left the pod running")
			}
		})
	}
}

func isPodCityInit(cmd []string) bool {
	for i := 0; i+1 < len(cmd); i++ {
		if cmd[i] == "gc" && cmd[i+1] == "init" {
			return true
		}
	}
	return false
}

// podInitInputs applies env's argv contract to the inherited pod environment;
// assertions then concern the effective CLI input, not one chosen strategy.
func podInitInputs(t *testing.T, inherited map[string]string, cmd []string) (map[string]string, []string) {
	t.Helper()
	effective := make(map[string]string, len(inherited))
	for key, value := range inherited {
		effective[key] = value
	}
	if len(cmd) > 0 && cmd[0] == "env" {
		cmd = cmd[1:]
		for len(cmd) > 0 {
			switch {
			case cmd[0] == "-u" || cmd[0] == "--unset":
				if len(cmd) < 2 {
					t.Fatal("env unset has no variable name")
				}
				delete(effective, cmd[1])
				cmd = cmd[2:]
			case strings.HasPrefix(cmd[0], "--unset="):
				delete(effective, strings.TrimPrefix(cmd[0], "--unset="))
				cmd = cmd[1:]
			case strings.Contains(cmd[0], "="):
				key, value, _ := strings.Cut(cmd[0], "=")
				effective[key] = value
				cmd = cmd[1:]
			default:
				return effective, cmd
			}
		}
	}
	return effective, cmd
}

func podInitOption(args []string, flag, fallback string) string {
	for i, arg := range args {
		if arg == flag && i+1 < len(args) {
			return args[i+1]
		}
		if value, ok := strings.CutPrefix(arg, flag+"="); ok {
			return value
		}
	}
	return fallback
}
