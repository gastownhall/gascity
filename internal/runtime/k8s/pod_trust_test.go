package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// TestPodClaudeTrustBeforeLaunch owns the real shell/provider-config boundary
// for ga-61pa5gih.6. Only the assigned pod workspace may become trusted.
func TestPodClaudeTrustBeforeLaunch(t *testing.T) {
	run := func(f podTrustFixture, args []string, dir string, requireTrust bool) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/bin/sh", append([]string{"-c"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(append([]string(nil), f.environment...),
			"K8S_TRUST_PROBE=1", "K8S_TRUST_BINARY="+os.Args[0],
			"K8S_EXPECTED_WORKDIR="+f.workDir, fmt.Sprintf("K8S_REQUIRE_TRUST=%d", boolInt(requireTrust)))
		output, err := cmd.CombinedOutput()
		return string(output), err
	}
	for _, tc := range []struct {
		name, rel                  string
		prebaked, custom, existing bool
	}{
		{"first city launch", "", false, false, false},
		{"prebaked city existing config", "", true, false, true},
		{"staged rig", "rigs/team", false, false, true},
		{"staged per-bead host config dir ignored", "rigs/team/.gc/worktrees/qa-1", false, true, true},
		{"prebaked per-bead", "rigs/team/.gc/worktrees/qa-1", true, false, true},
		{"prebaked rig host config dir ignored", "rigs/team", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Every row expects the pod default state path: a controller-host
			// CLAUDE_CONFIG_DIR set below must not reach the pod.
			fixture := newPodTrustFixture(t, tc.rel, tc.existing)
			if !tc.prebaked {
				if err := os.WriteFile(filepath.Join(fixture.workspace, ".gc-workspace-ready"), []byte("ready"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			p := newProviderWithOps(newFakeK8sOps())
			p.prebaked = tc.prebaked
			cfg := runtime.Config{Command: "claude", WorkDir: filepath.Join("/controller-city", tc.rel), Env: map[string]string{
				"GC_CITY": "/controller-city", "GC_AGENT": "test-worker", "HOME": fixture.home,
			}, ProcessNames: []string{"claude"}}
			if tc.custom {
				cfg.Env["CLAUDE_CONFIG_DIR"] = "/controller-host/claude-account"
			}
			pod, err := buildPod("trust-test", cfg, p)
			if err != nil {
				t.Fatal(err)
			}
			fixture.bindContainerEnv(t, pod.Spec.Containers[0].Env)
			if tc.prebaked {
				fixture.releaseStoreGate(t, pod)
			}
			// Map container mounts and the image home to owned paths before
			// running the real generated shell and launch file.
			args := append([]string(nil), pod.Spec.Containers[0].Args...)
			args[0] = fixture.remap(args[0])
			for launch := 1; launch <= 2; launch++ {
				out, err := run(fixture, args, fixture.workspace, true)
				if err != nil {
					t.Fatalf("launch %d did not prepare the actual provider work directory %s: %v\n%s", launch, fixture.workDir, err, out)
				}
				if !strings.Contains(out, "provider ready") {
					t.Fatalf("launch %d never reached the provider", launch)
				}
				fixture.assertPreserved(t)
			}
		})
	}
	t.Run("non-Claude preserves state", func(t *testing.T) { checkPodUnpreparedLaunch(t, run, "codex", false) })
	t.Run("explicit Claude opt-out", func(t *testing.T) { checkPodUnpreparedLaunch(t, run, "claude", true) })
	t.Run("wrong directory rejected", func(t *testing.T) { checkPodTrustWrongDirectory(t, run) })
	t.Run("dynamic user login shell", func(t *testing.T) { checkPodTrustDynamicUser(t, run) })
}

type podTrustRunner func(podTrustFixture, []string, string, bool) (string, error)

func checkPodUnpreparedLaunch(t *testing.T, run podTrustRunner, command string, optOut bool) {
	t.Helper()
	fixture := newPodTrustFixture(t, "rigs/team", true)
	before, err := os.ReadFile(fixture.statePath)
	if err != nil {
		t.Fatal(err)
	}
	p := newProviderWithOps(newFakeK8sOps())
	p.prebaked = true
	cfg := runtime.Config{Command: command, WorkDir: "/controller-city/rigs/team", Env: map[string]string{
		"GC_CITY": "/controller-city", "HOME": fixture.home,
	}, ProcessNames: []string{command}}
	if optOut {
		off := false
		cfg.AcceptStartupDialogs = &off
	}
	pod, err := buildPod("unprepared-test", cfg, p)
	if err != nil {
		t.Fatal(err)
	}
	fixture.bindContainerEnv(t, pod.Spec.Containers[0].Env)
	fixture.releaseStoreGate(t, pod)
	args := append([]string(nil), pod.Spec.Containers[0].Args...)
	args[0] = fixture.remap(args[0])
	if out, err := run(fixture, args, fixture.workspace, false); err != nil {
		t.Fatalf("unprepared control launch: %v\n%s", err, out)
	}
	after, err := os.ReadFile(fixture.statePath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("control launch changed Claude state (read error %v)", err)
	}
	fixture.assertPreserved(t)
}

// checkPodTrustDynamicUser launches through `su - <user> -c`, which clears the
// container environment, so CLAUDE_CONFIG_DIR is unset where the launch script
// runs. Claude then reads $HOME/.claude.json, and that is the file that must
// carry the trust record; $HOME/.claude/.claude.json is not read.
func checkPodTrustDynamicUser(t *testing.T, run podTrustRunner) {
	t.Helper()
	fixture := newPodTrustFixture(t, "rigs/team", true)
	fixture.statePath = filepath.Join(fixture.home, ".claude.json")
	if err := os.Remove(filepath.Join(fixture.home, ".claude", ".claude.json")); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(fixture.original)
	if err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		fixture.statePath: string(data),
		filepath.Join(fixture.home, ".claude", ".credentials.json"): `{"fixtureCredential":"must-survive"}`,
		// su - starts a login shell with a cleared environment: only HOME, PATH and
		// the probe's control variables survive, CLAUDE_CONFIG_DIR does not.
		filepath.Join(fixture.bin, "su"): `#!/bin/sh
set -eu
if [ "$1" != "-" ] || [ "$2" != "gcagent" ] || [ "$3" != "-c" ]; then
	exit 90
fi
exec env -i HOME="$HOME" PATH="$PATH" K8S_TRUST_PROBE="$K8S_TRUST_PROBE" K8S_TRUST_BINARY="$K8S_TRUST_BINARY" \
	K8S_EXPECTED_WORKDIR="$K8S_EXPECTED_WORKDIR" K8S_REQUIRE_TRUST="$K8S_REQUIRE_TRUST" K8S_SU_WORKDIR="$K8S_SU_WORKDIR" \
	/bin/sh -c 'cd() { command cd "$K8S_SU_WORKDIR"; }; eval "$1"' sh "$4"
`,
	} {
		mode := os.FileMode(0o600)
		if filepath.Base(file) == "su" {
			mode = 0o755
		}
		if err := os.WriteFile(file, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(fixture.workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := runtime.Config{Command: "claude", WorkDir: "/controller-city/rigs/team", Env: map[string]string{
		"GC_CITY": "/controller-city", "LINUX_USERNAME": "gcagent",
	}, ProcessNames: []string{"claude"}}
	script := buildAgentLaunchCommand(cfg, "tmux new-session -d -s main", false, "")
	// The container environment sets CLAUDE_CONFIG_DIR; su - must not carry it.
	fixture.environment = append(fixture.environment, "K8S_SU_WORKDIR="+fixture.workDir)
	for launch := 1; launch <= 2; launch++ {
		out, err := run(fixture, agentCommandShellArgs(script, cfg), fixture.workspace, true)
		if err != nil {
			t.Fatalf("launch %d: provider did not find the trusted work directory %s: %v\n%s", launch, fixture.workDir, err, out)
		}
		if !strings.Contains(out, "provider ready") {
			t.Fatalf("launch %d never reached the provider", launch)
		}
		fixture.assertPreserved(t)
	}
}

// Trusting some other directory must not make the assigned workspace ready.
func checkPodTrustWrongDirectory(t *testing.T, run podTrustRunner) {
	t.Helper()
	fixture := newPodTrustFixture(t, "rigs/team", true)
	if err := os.MkdirAll(fixture.workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := run(fixture, []string{"exec claude", "probe"}, fixture.workDir, true)
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 42 || !strings.Contains(out, "workspace unprepared") {
		t.Fatalf("wrong-directory control = %v, output %q; want unprepared-workspace exit 42", err, out)
	}
}

// TestPodTrustProbe is the subprocess double; the parent owns its environment.
func TestPodTrustProbe(_ *testing.T) {
	if os.Getenv("K8S_TRUST_PROBE") != "1" {
		return
	}
	cwd := os.Getenv("K8S_TRUST_CWD")
	if cwd == "" || cwd != os.Getenv("K8S_EXPECTED_WORKDIR") {
		fmt.Println("unexpected provider work directory")
		os.Exit(43)
	}
	if os.Getenv("K8S_REQUIRE_TRUST") == "1" {
		statePath := filepath.Join(os.Getenv("HOME"), ".claude.json")
		if configDir := os.Getenv("CLAUDE_CONFIG_DIR"); configDir != "" {
			statePath = filepath.Join(configDir, ".claude.json")
		}
		data, err := os.ReadFile(statePath)
		var state map[string]any
		if err != nil || json.Unmarshal(data, &state) != nil {
			fmt.Println("workspace unprepared")
			os.Exit(42)
		}
		projects, _ := state["projects"].(map[string]any)
		project, _ := projects[cwd].(map[string]any)
		if cwd == "" || project["hasTrustDialogAccepted"] != true {
			fmt.Println("workspace unprepared")
			os.Exit(42)
		}
	}
	fmt.Println("provider ready")
	os.Exit(0)
}

type podTrustFixture struct {
	existing                                                               bool
	workspace, workDir, home, secret, bin, markers, statePath, credentials string
	original                                                               map[string]any
	environment                                                            []string
}

func newPodTrustFixture(t *testing.T, rel string, existing bool) podTrustFixture {
	t.Helper()
	base := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(base); err == nil {
		base = resolved
	}
	f := podTrustFixture{
		workspace: filepath.Join(base, "workspace"), home: filepath.Join(base, "home"),
		secret: filepath.Join(base, "secret"), bin: filepath.Join(base, "bin"),
		markers: filepath.Join(base, "markers"), existing: existing,
	}
	f.workDir = filepath.Join(f.workspace, rel)
	f.statePath = filepath.Join(f.home, ".claude", ".claude.json")
	for _, dir := range []string{f.workspace, f.home, f.secret, f.bin, f.markers, filepath.Dir(f.statePath)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(file, data string, mode os.FileMode) {
		t.Helper()
		if err := os.WriteFile(file, []byte(data), mode); err != nil {
			t.Fatal(err)
		}
	}
	f.credentials = filepath.Join(f.secret, ".credentials.json")
	write(f.credentials, `{"fixtureCredential":"must-survive"}`, 0o600)
	f.original = map[string]any{"theme": "keep", "projects": map[string]any{
		"/outside/keep":    map[string]any{"hasTrustDialogAccepted": false, "customSetting": "keep"},
		"/already/trusted": map[string]any{"hasTrustDialogAccepted": true, "customSetting": "keep"},
		f.workDir:          map[string]any{"hasTrustDialogAccepted": false, "customSetting": "assigned-keep"},
	}}
	if existing {
		data, err := json.Marshal(f.original)
		if err != nil {
			t.Fatal(err)
		}
		write(f.statePath, string(data), 0o600)
	}
	write(filepath.Join(f.bin, "tmux"), "#!/bin/sh\nfor last do :; done\nexec /bin/sh -c \"$last\"\n", 0o755)
	write(filepath.Join(f.bin, "sleep"), "#!/bin/sh\n[ \"$1\" = infinity ]\n", 0o755)
	write(filepath.Join(f.bin, "git"), "#!/bin/sh\nexit 0\n", 0o755)
	for _, command := range []string{"claude", "codex"} {
		write(filepath.Join(f.bin, command), "#!/bin/sh\nK8S_TRUST_CWD=\"$PWD\" exec \"$K8S_TRUST_BINARY\" -test.run='^TestPodTrustProbe$'\n", 0o755)
	}
	// This default is used only by the standalone negative probe. Launch
	// cases replace it with their actual materialized container environment.
	f.environment = []string{"HOME=" + f.home, "PATH=" + f.bin + ":" + os.Getenv("PATH"), "CLAUDE_CONFIG_DIR=" + filepath.Dir(f.statePath)}
	return f
}

func (f podTrustFixture) remap(value string) string {
	return strings.NewReplacer("/workspace", f.workspace, "/tmp/claude-secret", f.secret, "/home/gcagent", f.home,
		"/tmp/gc-store-ready-", filepath.Join(f.markers, "gc-store-ready-")).Replace(value)
}

// releaseStoreGate opens the gate a prebaked entrypoint holds until the
// controller has verified the store and touched its marker. These tests own the
// launch after that gate, so they release it as the controller does.
func (f podTrustFixture) releaseStoreGate(t *testing.T, pod *corev1.Pod) {
	t.Helper()
	marker := pod.Annotations[storeReadyMarkerAnnotation]
	if marker == "" {
		t.Fatal("prebaked pod carries no store-ready marker annotation")
	}
	if err := os.WriteFile(f.remap(marker), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *podTrustFixture) bindContainerEnv(t *testing.T, vars []corev1.EnvVar) {
	t.Helper()
	// The image's default user owns HOME. Only the executable search path
	// is replaced to install process doubles; config selection comes from
	// the manifest, including its ordering and any duplicate declarations.
	effective := map[string]string{"HOME": f.home}
	configCount := 0
	for _, variable := range vars {
		if variable.ValueFrom != nil {
			// Optional unrelated Secret refs (e.g. GitHub) are not fetched.
			if variable.Name == "HOME" || variable.Name == "CLAUDE_CONFIG_DIR" {
				t.Fatalf("trust fixture needs an owned literal %s", variable.Name)
			}
			continue
		}
		if variable.Name == "CLAUDE_CONFIG_DIR" {
			configCount++
		}
		effective[variable.Name] = f.remap(variable.Value)
	}
	if filepath.Clean(effective["HOME"]) != filepath.Clean(f.home) {
		t.Fatalf("refusing to execute manifest HOME %q outside the owned home %q", effective["HOME"], f.home)
	}
	configDir := filepath.Clean(effective["CLAUDE_CONFIG_DIR"])
	if configDir != filepath.Join(f.home, ".claude") && configDir != filepath.Dir(f.statePath) {
		t.Fatalf("refusing to execute manifest CLAUDE_CONFIG_DIR %q outside owned config directories", effective["CLAUDE_CONFIG_DIR"])
	}
	if configCount != 1 || configDir != filepath.Dir(f.statePath) {
		t.Errorf("manifest selects %d CLAUDE_CONFIG_DIR declarations, effective %q; want one %q", configCount, effective["CLAUDE_CONFIG_DIR"], filepath.Dir(f.statePath))
	}
	effective["PATH"] = f.bin + ":" + os.Getenv("PATH")
	f.environment = nil
	for key, value := range effective {
		f.environment = append(f.environment, key+"="+value)
	}
}

func (f podTrustFixture) assertPreserved(t *testing.T) {
	t.Helper()
	data, err := os.ReadFile(f.statePath)
	if err != nil {
		t.Fatal(err)
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	projects, _ := state["projects"].(map[string]any)
	before := f.original["projects"].(map[string]any)
	for target, value := range projects {
		entry, _ := value.(map[string]any)
		if target != f.workDir && entry["hasTrustDialogAccepted"] == true {
			previous, _ := before[target].(map[string]any)
			if !f.existing || previous["hasTrustDialogAccepted"] != true {
				t.Errorf("launch trusted a directory outside the assigned workspace: %s", target)
			}
		}
	}
	if f.existing {
		if state["theme"] != "keep" {
			t.Error("launch overwrote the provider setting")
		}
		for target, want := range before {
			if target == f.workDir {
				entry, _ := projects[target].(map[string]any)
				if entry["customSetting"] != "assigned-keep" {
					t.Error("launch overwrote the assigned project's unrelated setting")
				}
				continue
			}
			if !reflect.DeepEqual(projects[target], want) {
				t.Errorf("launch overwrote unrelated project state: %s", target)
			}
		}
	}
	credentials, err := os.ReadFile(filepath.Join(f.home, ".claude", ".credentials.json"))
	if err != nil || string(credentials) != `{"fixtureCredential":"must-survive"}` {
		t.Errorf("launch did not preserve the synthetic credentials (read error %v)", err)
	}
	credentials, err = os.ReadFile(f.credentials)
	if err != nil || string(credentials) != `{"fixtureCredential":"must-survive"}` {
		t.Errorf("launch changed the mounted credential source (read error %v)", err)
	}
}

// TestClaudeTrustPrepHasNoSingleQuote keeps claudeTrustPrep safe inside the
// single-quoted printf argument of agentLaunchFileWriteTrusted.
func TestClaudeTrustPrepHasNoSingleQuote(t *testing.T) {
	if strings.Contains(claudeTrustPrep, "'") {
		t.Fatal("claudeTrustPrep must not contain a single quote")
	}
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
