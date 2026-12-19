package k8s

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"regexp"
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
			env := scopedIdentityEnv(city, "qa", "bd_prj_canonical", "prj_canonical", tc.host, tc.port, tc.marker)
			cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: env}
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
// can run when the projected ledger target is not usable.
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
			env := scopedIdentityEnv(city, tc.prefix, "bd_prj_canonical", "prj_canonical", "ledger.example.test", tc.port, "")
			cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: env}
			if err := p.Start(context.Background(), "gc-test-agent", cfg); err == nil {
				t.Error("Start accepted unusable projected ledger input")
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
	// The pod city init runs gc under `env -i`: nothing the pod inherits
	// reaches it, and only the literal NAME=value words of the wrapper script
	// are set.
	if len(cmd) > 3 && cmd[0] == "sh" && cmd[1] == "-c" && strings.HasPrefix(cmd[2], "exec env -i ") {
		cleared := map[string]string{}
		for _, word := range strings.Fields(cmd[2]) {
			if key, value, ok := strings.Cut(word, "="); ok && !strings.Contains(value, `"`) {
				cleared[key] = value
			}
		}
		return cleared, cmd[3:]
	}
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

// scopedIdentityEnv is the controller-side session environment for a hosted
// session whose own store scope and whose city are the same store: the
// projected ledger target plus the exact identity of each scope that
// cmd/gc's template_resolve.go projects (GC_* for the session's store,
// GC_K8S_CITY_* for the city gc init initializes).
func scopedIdentityEnv(city, prefix, database, projectID, host, port, managedLocal string) map[string]string {
	env := map[string]string{"GC_CITY": city, "GC_AGENT": "test-worker"}
	for _, scope := range []string{"GC_", "GC_K8S_CITY_"} {
		env[scope+"STORE_ROOT"] = city
		env[scope+"BEADS_PREFIX"] = prefix
		env[scope+"DOLT_DATABASE"] = database
		env[scope+"BEADS_PROJECT_ID"] = projectID
		env[scope+"DOLT_HOST"] = host
		env[scope+"DOLT_PORT"] = port
		env[scope+"DOLT_MANAGED_LOCAL"] = managedLocal
	}
	return env
}

// podCityInitArgs returns the gc init words of the pod city init in fake's
// recorded calls, or nil when no city init ran.
func podCityInitArgs(t *testing.T, fake *fakeK8sOps) []string {
	t.Helper()
	for _, call := range fake.calls {
		if call.method == "execInPod" && isPodCityInit(call.cmd) {
			_, args := podInitInputs(t, nil, call.cmd)
			return args
		}
	}
	return nil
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
// (template_resolve.go) for a hosted city session: the city, the projected
// ledger target, and the scoped store identity of the session and of the city.
func sessionEnv(city string) map[string]string {
	return scopedIdentityEnv(city, "qa", "bd_prj_city", "prj_city", "ledger.example.test", "4406", "")
}

// TestStagedCityInitCarriesTheCitysIdentity pins that the pod city's gc init is
// handed the identity of the city it initializes (GC_K8S_CITY_*), whatever
// store scope the session itself runs in.
func TestStagedCityInitCarriesTheCitysIdentity(t *testing.T) {
	for _, tc := range []struct {
		name    string
		workDir func(city string) string
		rigRoot string
	}{
		{"work dir below the city", func(c string) string { return filepath.Join(c, ".gc", "agents", "worker") }, ""},
		{"rig work dir with its own identity", func(c string) string { return filepath.Join(c, "rigs", "frontend") }, "rigs/frontend"},
		{"rig store root with its own identity", func(c string) string { return c }, "rigs/frontend"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			work := tc.workDir(city)
			if err := os.MkdirAll(work, 0o755); err != nil {
				t.Fatal(err)
			}
			env := sessionEnv(city)
			if tc.rigRoot != "" {
				env["GC_STORE_ROOT"] = filepath.Join(city, filepath.FromSlash(tc.rigRoot))
				env["GC_BEADS_PREFIX"] = "fe"
				env["GC_DOLT_DATABASE"] = "bd_prj_rig"
				env["GC_BEADS_PROJECT_ID"] = "prj_rig"
			}
			fake, effective, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: work, Env: env})
			if err != nil {
				t.Fatalf("Start with the city's scoped identity projected = %v", err)
			}
			if effective == nil {
				t.Fatal("staged Start did not initialize the pod city")
			}
			args := podCityInitArgs(t, fake)
			if got := podInitOption(args, "--dolt-database", ""); got != "bd_prj_city" {
				t.Errorf("city gc init database = %q, want the city's bd_prj_city", got)
			}
			if got := podInitOption(args, "--dolt-project-id", ""); got != "prj_city" {
				t.Errorf("city gc init project id = %q, want the city's prj_city", got)
			}
			for _, name := range []string{"GC_DOLT_DATABASE", "GC_BEADS_PROJECT_ID", "GC_DOLT_HOST", "GC_DOLT_PORT"} {
				if got := effective[name]; got != "" {
					t.Errorf("city gc init inherits the session's %s=%q, want a cleared environment", name, got)
				}
			}
		})
	}
}

// podCityPrefixWrite returns the index and script of the pod-side write of
// the canonical prefix into the copied city template, and the index of the pod
// city init, in fake's recorded calls (-1 when absent).
func podCityPrefixWrite(fake *fakeK8sOps) (write int, script string, init int) {
	write, init = -1, -1
	for i, call := range fake.calls {
		if call.method != "execInPod" {
			continue
		}
		if init < 0 && isPodCityInit(call.cmd) {
			init = i
		}
		if write < 0 && len(call.cmd) >= 3 && call.cmd[0] == "sh" && call.cmd[1] == "-c" &&
			strings.Contains(strings.Join(call.cmd, " "), podCityTemplateTOML) {
			write, script = i, strings.Join(call.cmd, " ")
		}
	}
	return write, script, init
}

// TestStagedCityInitCarriesTheCanonicalPrefix pins that a city whose canonical
// prefix lives outside city.toml (a site binding or .beads/config.yaml, neither
// of which gc init --from copies) still gets that prefix: it is written into the
// copied template's [workspace] before gc init reads it.
func TestStagedCityInitCarriesTheCanonicalPrefix(t *testing.T) {
	city := t.TempDir()
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := scopedIdentityEnv(city, "hq", "bd_prj_city", "prj_city", "ledger.example.test", "4406", "")
	fake, _, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: city, Env: env})
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	write, script, init := podCityPrefixWrite(fake)
	if init < 0 {
		t.Fatal("staged Start did not initialize the pod city")
	}
	if write < 0 {
		t.Fatalf("pod city init was not handed the canonical prefix %q", "hq")
	}
	if write > init {
		t.Errorf("prefix write at call %d follows gc init at call %d", write, init)
	}
	if !strings.Contains(script, base64.StdEncoding.EncodeToString([]byte("hq"))) {
		t.Errorf("prefix write does not carry the canonical prefix hq:\n%s", script)
	}
	if got := podInitOption(podCityInitArgs(t, fake), "--prefix", ""); got != "" {
		t.Errorf("gc init --from was passed --prefix %q; the flags are exclusive", got)
	}
}

// TestStagedStartRefusesIncompleteScopedIdentityBeforeThePod pins that a hosted
// session missing any part of its own or its city's store identity fails Start
// before a pod exists, so gc init is never handed a guessed identity.
func TestStagedStartRefusesIncompleteScopedIdentityBeforeThePod(t *testing.T) {
	for _, key := range []string{
		"GC_BEADS_PROJECT_ID", "GC_DOLT_DATABASE", "GC_BEADS_PREFIX", "GC_STORE_ROOT",
		"GC_K8S_CITY_BEADS_PROJECT_ID", "GC_K8S_CITY_DOLT_DATABASE", "GC_K8S_CITY_BEADS_PREFIX", "GC_K8S_CITY_STORE_ROOT",
	} {
		t.Run(key, func(t *testing.T) {
			city := t.TempDir()
			env := sessionEnv(city)
			delete(env, key)
			fake, _, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: city, Env: env})
			if err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("Start without %s = %v, want an error naming it", key, err)
			}
			if _, exists := fake.pods["gc-test-agent"]; exists {
				t.Error("incomplete scoped identity left a pod running")
			}
		})
	}
}

// TestStagedCityInitOfANonHostedCityGetsNoLedgerTarget pins the non-hosted
// branch: a city with no projected ledger endpoint is initialized without any
// external target, whatever hosted selectors the session's environment holds.
func TestStagedCityInitOfANonHostedCityGetsNoLedgerTarget(t *testing.T) {
	city := t.TempDir()
	env := sessionEnv(city)
	for _, scope := range []string{"GC_", "GC_K8S_CITY_"} {
		delete(env, scope+"DOLT_HOST")
		delete(env, scope+"DOLT_PORT")
	}
	env["GC_DOLT_USER"] = "agent"
	fake, effective, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: city, Env: env})
	if err != nil {
		t.Fatalf("Start = %v", err)
	}
	if effective == nil {
		t.Fatal("staged Start did not initialize the pod city")
	}
	for _, flag := range []string{"--dolt-host", "--dolt-port", "--dolt-database", "--dolt-project-id"} {
		if got := podInitOption(podCityInitArgs(t, fake), flag, ""); got != "" {
			t.Errorf("non-hosted city init carries %s %q", flag, got)
		}
	}
	for _, name := range []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_DATABASE", "GC_BEADS_PROJECT_ID", "GC_BEADS_TRANSPORT", "GC_BEADS_TARGET"} {
		if got := effective[name]; got != "" {
			t.Errorf("non-hosted city init still sees %s=%q", name, got)
		}
	}
}

// TestPrebakedBeadsPatchRunsCleanly pins that a prebaked pod with a projected
// ledger target and its scoped identity verifies and patches the workspace's
// existing .beads/metadata.json, and neither fails nor warns.
func TestPrebakedBeadsPatchRunsCleanly(t *testing.T) {
	fake := newFakeK8sOps()
	p := newProviderWithOps(fake)
	p.postStartSettle = 0
	p.prebaked = true
	var warnings bytes.Buffer
	p.stderr = &warnings
	city := absentHostPath(t, "city")
	cfg := runtime.Config{Command: "echo ready", WorkDir: city, Env: sessionEnv(city)}
	if err := p.Start(context.Background(), "gc-test-agent", cfg); err != nil {
		t.Fatalf("prebaked Start = %v", err)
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

// podBeadsStoreRoots returns the store root every in-pod .beads init or repair
// script in calls targets: the script's first step decodes it from base64 into
// WD, then cd's there.
func podBeadsStoreRoots(t *testing.T, calls []fakeCall) []string {
	t.Helper()
	re := regexp.MustCompile(`^WD=\$\(echo '([A-Za-z0-9+/=]*)' \| base64 -d\)`)
	var roots []string
	for _, call := range calls {
		if call.method != "execInPod" || len(call.cmd) != 3 || call.cmd[0] != "sh" || call.cmd[1] != "-c" {
			continue
		}
		m := re.FindStringSubmatch(call.cmd[2])
		if m == nil {
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(m[1])
		if err != nil {
			t.Fatalf("decoding the in-pod store root %q: %v", m[1], err)
		}
		roots = append(roots, string(raw))
	}
	return roots
}

// TestProjectedPodStoreRootFollowsTheSessionsBeadsScope pins which directory
// holds a session's store. cmd/gc sets GC_BEADS_SCOPE_ROOT on every session
// (the city, or the rig root for a rig agent) and never sets GC_STORE_ROOT, so a
// worker whose work dir sits below its scope has no .beads of its own: its store
// is the scope's, and the work dir is not where to look for one.
func TestProjectedPodStoreRootFollowsTheSessionsBeadsScope(t *testing.T) {
	const city = "/host/city"
	for _, tc := range []struct {
		name    string
		workDir string
		env     map[string]string
		want    string
	}{
		{"city worker below the city", city + "/workers/probe", map[string]string{"GC_BEADS_SCOPE_ROOT": city}, "/workspace"},
		{"rig agent below its rig", city + "/rigs/frontend/src", map[string]string{"GC_BEADS_SCOPE_ROOT": city + "/rigs/frontend"}, "/workspace/rigs/frontend"},
		{"an explicit store root wins over the scope", city + "/workers/probe", map[string]string{"GC_BEADS_SCOPE_ROOT": city, "GC_STORE_ROOT": city + "/custom"}, "/workspace/custom"},
		{"no scope and no store root falls back to the work dir", city + "/workers/probe", nil, "/workspace/workers/probe"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := map[string]string{"GC_CITY": city}
			for k, v := range tc.env {
				env[k] = v
			}
			cfg := runtime.Config{WorkDir: tc.workDir, Env: env}
			if got := projectedPodStoreRoot(cfg, projectedPodWorkDir(cfg)); got != tc.want {
				t.Fatalf("projectedPodStoreRoot = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestStagedStartRepairsTheCitysLedgerForABelowCityWorker is the gate's AC4
// shape (ga-7cavhu1b): a city agent whose work_dir is workers/probe, a projected
// ledger target, and the city as its beads scope. The workers/probe directory
// holds no .beads of its own, so the repair has to target the city's, the
// ledger the worker reads.
func TestStagedStartRepairsTheCitysLedgerForABelowCityWorker(t *testing.T) {
	city := t.TempDir()
	work := filepath.Join(city, "workers", "probe")
	if err := os.MkdirAll(work, 0o755); err != nil {
		t.Fatal(err)
	}
	env := sessionEnv(city)
	env["GC_BEADS_SCOPE_ROOT"] = city
	fake, _, err := startStagedPod(t, runtime.Config{Command: "echo ready", WorkDir: work, Env: env})
	if err != nil {
		t.Fatalf("Start of a below-city worker = %v", err)
	}
	roots := podBeadsStoreRoots(t, fake.calls)
	if len(roots) != 1 {
		t.Fatalf("in-pod .beads repair ran %d time(s) (%v), want once", len(roots), roots)
	}
	if roots[0] != "/workspace" {
		t.Errorf("in-pod .beads repair targets %q, want the city's /workspace: the below-city work dir has no .beads of its own", roots[0])
	}
}

func isWorkspaceReadyTouch(cmd []string) bool {
	return len(cmd) == 2 && cmd[0] == "touch" && cmd[1] == "/workspace/.gc-workspace-ready"
}

// TestStagedStartRepairsBeadsBeforeReleasingTheEntrypoint pins that the
// required .beads repair runs before .gc-workspace-ready releases the agent,
// and that a failed repair removes the pod without ever releasing it.
func TestStagedStartRepairsBeadsBeforeReleasingTheEntrypoint(t *testing.T) {
	repairErr := errors.New("beads repair failed")
	for _, tc := range []struct {
		name string
		fail bool
	}{
		{"repair succeeds", false},
		{"repair fails", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			fake := newFakeK8sOps()
			fake.execFunc = func(_ string, cmd []string) (string, error) {
				if len(cmd) == 6 && cmd[5] == archiveExtractAck {
					return archiveExtractAck, nil
				}
				if tc.fail && isPodBeadsInit(cmd) {
					return "", repairErr
				}
				return "", nil
			}
			p := newProviderWithOps(initRunningOps{fake})
			p.postStartSettle = 0
			err := p.Start(context.Background(), "gc-test-agent", runtime.Config{Command: "echo ready", WorkDir: city, Env: sessionEnv(city)})
			repairAt, touchAt := -1, -1
			for i, call := range fake.calls {
				if call.method != "execInPod" {
					continue
				}
				if repairAt < 0 && isPodBeadsInit(call.cmd) {
					repairAt = i
				}
				if touchAt < 0 && isWorkspaceReadyTouch(call.cmd) {
					touchAt = i
				}
			}
			if tc.fail {
				if !errors.Is(err, repairErr) {
					t.Fatalf("Start = %v, want %v", err, repairErr)
				}
				if _, exists := fake.pods["gc-test-agent"]; exists {
					t.Error("failed beads repair left the pod running")
				}
				if touchAt >= 0 {
					t.Error("failed beads repair released .gc-workspace-ready")
				}
				return
			}
			if err != nil {
				t.Fatalf("Start = %v", err)
			}
			if repairAt < 0 || touchAt < 0 {
				t.Fatalf("repair call at %d, release touch at %d; want both", repairAt, touchAt)
			}
			if repairAt > touchAt {
				t.Errorf("beads repair (call %d) ran after .gc-workspace-ready was released (call %d)", repairAt, touchAt)
			}
		})
	}
}
