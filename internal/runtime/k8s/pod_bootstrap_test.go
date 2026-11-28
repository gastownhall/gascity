package k8s

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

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

// writeCanonicalMeta writes root/.beads/metadata.json.
func writeCanonicalMeta(t *testing.T, root, body string) {
	t.Helper()
	dir := filepath.Join(root, ".beads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// initRunningOps reports every pod's init container as running, which is what
// a staged start waits for before it uploads files.
type initRunningOps struct{ *fakeK8sOps }

func (o initRunningOps) getPod(ctx context.Context, name string) (*corev1.Pod, error) {
	pod, err := o.fakeK8sOps.getPod(ctx, name)
	if err == nil {
		pod.Status.InitContainerStatuses = []corev1.ContainerStatus{{State: corev1.ContainerState{Running: &corev1.ContainerStateRunning{}}}}
	}
	return pod, err
}

// startStagedPod starts cfg on a fake whose staging upload succeeds and returns
// the fake, the pod city's effective gc init environment (nil when no city
// init ran), and Start's error.
func startStagedPod(t *testing.T, cfg runtime.Config) (*fakeK8sOps, map[string]string, error) {
	t.Helper()
	fake := newFakeK8sOps()
	fake.execFunc = func(_ string, cmd []string) (string, error) {
		if len(cmd) == 6 && cmd[5] == archiveExtractAck {
			return archiveExtractAck, nil
		}
		return "", nil
	}
	p := newProviderWithOps(initRunningOps{fake})
	p.postStartSettle = 0
	err := p.Start(context.Background(), "gc-test-agent", cfg)
	pod := fake.pods["gc-test-agent"]
	if pod == nil {
		return fake, nil, err
	}
	inherited := map[string]string{}
	for _, env := range pod.Spec.Containers[0].Env {
		inherited[env.Name] = env.Value
	}
	for _, call := range fake.calls {
		if call.method == "execInPod" && isPodCityInit(call.cmd) {
			effective, _ := podInitInputs(t, inherited, call.cmd)
			return fake, effective, err
		}
	}
	return fake, nil, err
}

// sessionEnv is the controller-side session environment cmd/gc builds
// (template_resolve.go): the city and the projected ledger target, and neither
// GC_STORE_ROOT nor GC_BEADS_PREFIX.
func sessionEnv(city string) map[string]string {
	return map[string]string{
		"GC_CITY": city, "GC_AGENT": "test-worker",
		"GC_DOLT_HOST": "ledger.example.test", "GC_DOLT_PORT": "4406",
	}
}

// TestStagedCityInitCarriesTheCitysIdentity pins that the pod city's gc init is
// handed the identity of the city it initializes (GC_CITY), whatever the
// session's work dir or store root is.
func TestStagedCityInitCarriesTheCitysIdentity(t *testing.T) {
	const cityMeta = `{"backend":"dolt","dolt_mode":"server","dolt_database":"bd_prj_city","project_id":"prj_city"}`
	const rigMeta = `{"backend":"dolt","dolt_mode":"server","dolt_database":"bd_prj_rig","project_id":"prj_rig"}`
	for _, tc := range []struct {
		name    string
		workDir func(city string) string
		storeAt func(city string) string
	}{
		{"work dir below the city", func(c string) string { return filepath.Join(c, ".gc", "agents", "worker") }, nil},
		{"rig work dir with its own identity", func(c string) string { return filepath.Join(c, "rigs", "frontend") }, nil},
		{"rig store root with its own identity", func(c string) string { return c }, func(c string) string { return filepath.Join(c, "rigs", "frontend") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			writeCanonicalMeta(t, city, cityMeta)
			writeCanonicalMeta(t, filepath.Join(city, "rigs", "frontend"), rigMeta)
			work := tc.workDir(city)
			if err := os.MkdirAll(work, 0o755); err != nil {
				t.Fatal(err)
			}
			env := sessionEnv(city)
			if tc.storeAt != nil {
				env["GC_STORE_ROOT"] = tc.storeAt(city)
			}
			_, effective, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: work, Env: env})
			if err != nil {
				t.Fatalf("Start with the city's canonical ledger on disk = %v", err)
			}
			if effective == nil {
				t.Fatal("staged Start did not initialize the pod city")
			}
			if got := effective["GC_DOLT_DATABASE"]; got != "bd_prj_city" {
				t.Errorf("city gc init database = %q, want the city's bd_prj_city", got)
			}
			if got := effective["GC_BEADS_PROJECT_ID"]; got != "prj_city" {
				t.Errorf("city gc init project id = %q, want the city's prj_city", got)
			}
		})
	}
}

// TestStagedStartChecksProjectIDBeforeThePod pins that canonical metadata gc
// init would refuse (a host, a non-bd_ database, no project id) fails Start
// before a pod exists, while a bd_<id> database, which gc init derives the
// project id from, is accepted.
func TestStagedStartChecksProjectIDBeforeThePod(t *testing.T) {
	for _, tc := range []struct {
		name, meta string
		wantErr    bool
	}{
		{"non-bd database without project id", `{"dolt_database":"gascity"}`, true},
		{"bd database derives the project id", `{"dolt_database":"bd_prj_city"}`, false},
		{"explicit project id", `{"dolt_database":"gascity","project_id":"prj_city"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			writeCanonicalMeta(t, city, tc.meta)
			fake, _, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: city, Env: sessionEnv(city)})
			if (err != nil) != tc.wantErr {
				t.Fatalf("Start error = %v, want error %v", err, tc.wantErr)
			}
			if _, exists := fake.pods["gc-test-agent"]; tc.wantErr && exists {
				t.Error("rejected ledger input left a pod running")
			}
		})
	}
}

// TestStagedCityInitClearsTheTargetWithoutCanonicalIdentity pins the
// identity-less branch: a city with no canonical metadata, bootstrapped from the
// prefix, must see none of the projected external target the pod inherits.
func TestStagedCityInitClearsTheTargetWithoutCanonicalIdentity(t *testing.T) {
	city := t.TempDir()
	env := sessionEnv(city)
	env["GC_BEADS_PREFIX"] = "qa"
	env["GC_DOLT_USER"] = "agent"
	env["GC_DOLT_DATABASE"] = "bd_prj_rig"
	env["GC_BEADS_PROJECT_ID"] = "prj_rig"
	_, effective, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: city, Env: env})
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	if effective == nil {
		t.Fatal("staged Start did not initialize the pod city")
	}
	for _, name := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_DATABASE", "GC_BEADS_PROJECT_ID", "GC_BEADS_TRANSPORT", "GC_BEADS_TARGET"} {
		if got := effective[name]; got != "" {
			t.Errorf("identity-less city init still sees %s=%q", name, got)
		}
	}
}

// TestPrebakedBeadsPatchNeedsNoPrefix pins that a prebaked pod with a projected
// ledger target and no issue prefix still patches the workspace's existing
// .beads/metadata.json, and neither fails nor warns.
func TestPrebakedBeadsPatchNeedsNoPrefix(t *testing.T) {
	fake := newFakeK8sOps()
	p := newProviderWithOps(fake)
	p.postStartSettle = 0
	p.prebaked = true
	var warnings bytes.Buffer
	p.stderr = &warnings
	cfg := runtime.Config{Command: "echo ready", WorkDir: "/workspace", Env: sessionEnv("/workspace")}
	if err := p.Start(context.Background(), "gc-test-agent", cfg); err != nil {
		t.Fatalf("prebaked Start without GC_BEADS_PREFIX = %v", err)
	}
	if warnings.Len() != 0 {
		t.Errorf("prebaked Start warned: %s", &warnings)
	}
	patched := false
	for _, call := range fake.calls {
		if call.method == "execInPod" && len(call.cmd) == 3 && call.cmd[0] == "sh" && strings.Contains(call.cmd[2], ".beads/metadata.json") {
			patched = true
		}
	}
	if !patched {
		t.Error("prebaked Start did not patch the workspace's .beads/metadata.json")
	}
}
