package k8s

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/bazeltest"
)

func TestControllerScriptDeployProjectsOnlyExplicitCanonicalDoltTarget(t *testing.T) {
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		Env: map[string]string{
			"GC_DOLT_HOST":     "canonical-dolt.example.com",
			"GC_DOLT_PORT":     "4406",
			"GC_K8S_DOLT_HOST": "legacy-dolt.example.com",
			"GC_K8S_DOLT_PORT": "3308",
		},
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	if got := result.manifestEnv["GC_DOLT_HOST"]; got != "canonical-dolt.example.com" {
		t.Fatalf("manifest GC_DOLT_HOST = %q, want canonical-dolt.example.com", got)
	}
	if got := result.manifestEnv["GC_DOLT_PORT"]; got != "4406" {
		t.Fatalf("manifest GC_DOLT_PORT = %q, want 4406", got)
	}
	if strings.Contains(result.callLog, "legacy-dolt.example.com") || strings.Contains(result.callLog, "3308") {
		t.Fatalf("controller bootstrap leaked deprecated K8s Dolt target into bootstrap path:\n%s", result.callLog)
	}
	assertCallContains(t, result.callLog, "gc bd init -p 'gc' --skip-hooks")
	assertCallContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'fe' --skip-hooks")
}

func TestControllerScriptDeployDoesNotProjectDeprecatedK8sDoltTarget(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		Env: map[string]string{
			"GC_K8S_DOLT_HOST": "legacy-dolt.example.com",
			"GC_K8S_DOLT_PORT": "3308",
		},
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	if _, ok := result.manifestEnv["GC_DOLT_HOST"]; ok {
		t.Fatalf("manifest projected GC_DOLT_HOST from deprecated compatibility input: %#v", result.manifestEnv)
	}
	if _, ok := result.manifestEnv["GC_DOLT_PORT"]; ok {
		t.Fatalf("manifest projected GC_DOLT_PORT from deprecated compatibility input: %#v", result.manifestEnv)
	}
	if strings.Contains(result.callLog, "legacy-dolt.example.com") || strings.Contains(result.callLog, "3308") {
		t.Fatalf("controller bootstrap used deprecated K8s Dolt target directly:\n%s", result.callLog)
	}
	assertCallContains(t, result.callLog, "gc bd init -p 'gc' --skip-hooks")
	assertCallContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'fe' --skip-hooks")
}

func TestControllerScriptDeployUsesResolvedConfigPrefixesForBootstrap(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		Env: map[string]string{
			"GC_DOLT_HOST": "canonical-dolt.example.com",
			"GC_DOLT_PORT": "4406",
		},
		CityToml: `[workspace]
name = "sample-city"
includes = ["prefixes.toml"]

[[rigs]]
name = "frontend"
path = "frontend"
`,
		ResolvedConfig: `[workspace]
name = "sample-city"
prefix = "hqx"

[[rigs]]
name = "frontend"
prefix = "ui"
path = "frontend"
`,
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	assertCallContains(t, result.callLog, "gc bd init -p 'hqx' --skip-hooks")
	assertCallContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'ui' --skip-hooks")
	assertCallNotContains(t, result.callLog, "gc bd init -p 'sc' --skip-hooks")
	assertCallNotContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'fr' --skip-hooks")
}

func TestControllerScriptDeployParsesWorkspaceSectionOnlyForBootstrapPrefix(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		CityToml: `[workspace]
name = "sample-city"
prefix = "gc"

[[rigs]]
name = "frontend"
prefix = "fe"
path = "frontend"
`,
		ResolvedConfig: strings.Join([]string{
			`name = "wrong-top-level"`,
			`prefix = "bad-top-level"`,
			``,
			`[workspace.extra]`,
			`name = "wrong-subtable"`,
			`prefix = "bad-subtable"`,
			``,
			`[workspace]   `,
			`  # Comments and whitespace in this section should not hide the real values.`,
			`  name = "sample-city"   # trailing comment`,
			`  prefix = "hqx"   `,
			`  prefix = "duplicate-ignored"`,
			``,
			`[orders]`,
			`prefix = "bad-next-section"`,
			``,
			`[[rigs]]`,
			`name = "frontend"`,
			`prefix = "ui"`,
			`path = "frontend"`,
		}, "\n") + "\n",
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	assertCallContains(t, result.callLog, "gc bd init -p 'hqx' --skip-hooks")
	assertCallContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'ui' --skip-hooks")
	assertCallNotContains(t, result.callLog, "bad-top-level")
	assertCallNotContains(t, result.callLog, "bad-subtable")
	assertCallNotContains(t, result.callLog, "duplicate-ignored")
	assertCallNotContains(t, result.callLog, "bad-next-section")
}

func TestControllerScriptDeployBootstrapsAfterStartSignalAndLogProbe(t *testing.T) {
	fixture := newControllerStateS1(t)
	fixture.opts.LogOutputs = []string{"still starting", "City started."}
	result := fixture.run(t)
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	events := readControllerFixtureS1(t, filepath.Join(fixture.root, "events"))
	fenceIdx := lineIndexContaining(events, "fence")
	startIdx := lineIndexContaining(events, "start-signal")
	logIdx := lineIndexContaining(events, "startup-log-probe")
	initIdx := lineIndexContaining(events, "bootstrap")
	if fenceIdx < 0 || logIdx < 0 || initIdx < 0 || !strings.HasPrefix(events, "stage-extracted\nfence\n") {
		t.Fatalf("missing completed stage/fence/startup/bootstrap sequence:\n%s", events)
	}
	if fenceIdx >= logIdx || logIdx >= initIdx || (startIdx >= 0 && (startIdx <= fenceIdx || startIdx >= logIdx)) {
		t.Fatalf("bootstrap ordering violated: fence=%d optional start=%d logs=%d init=%d\n%s", fenceIdx, startIdx, logIdx, initIdx, events)
	}
}

func TestControllerScriptDeployBootstrapsWhenLogsNeverMatch(t *testing.T) {
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		LogOutputs: []string{"still starting"},
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	if !strings.Contains(result.output, "Controller logs did not confirm startup; attempting bootstrap anyway.") {
		t.Fatalf("deploy output did not report fallback bootstrap path:\n%s", result.output)
	}
	assertCallContains(t, result.callLog, "gc bd init -p 'gc' --skip-hooks")
	assertCallContains(t, result.callLog, "gc bd --rig 'frontend' init -p 'fe' --skip-hooks")
}

func TestControllerScriptDeployFailsWhenBootstrapFails(t *testing.T) {
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		FailExecSubstring: "gc bd init -p 'gc' --skip-hooks",
		FailExecCount:     -1,
	})
	if result.err == nil {
		t.Fatalf("gc-controller-k8s deploy error = nil, want bootstrap failure\noutput:\n%s", result.output)
	}
	if !strings.Contains(result.output, "deploy: failed to bootstrap HQ on controller after 30 attempts") {
		t.Fatalf("deploy output did not report bootstrap failure:\n%s", result.output)
	}
}

func TestControllerScriptDeployRejectsPartialCanonicalDoltTarget(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeploy(t, controllerScriptDeployOptions{
		Env: map[string]string{
			"GC_DOLT_HOST": "canonical-dolt.example.com",
		},
	})
	if result.err == nil {
		t.Fatalf("gc-controller-k8s deploy error = nil, want partial GC_DOLT_* rejection\noutput:\n%s", result.output)
	}
	if !strings.Contains(result.output, "controller bootstrap requires both GC_DOLT_HOST and GC_DOLT_PORT when either is set") {
		t.Fatalf("partial GC_DOLT_* rejection output = %q", result.output)
	}
}

// TestControllerScriptDeployRunsAsBakedGcagentUIDWithWritableHome pins the
// three settings that have to agree for the controller pod to start at all.
//
// The uid must match the one the agent image bakes:
// contrib/k8s/Dockerfile.base:138 runs `useradd -m -s /bin/bash gcagent` with
// no `-u` on `ubuntu:24.04`, which already ships a default `ubuntu` user at
// 1000 — so `gcagent` lands at 1001, and `ENV HOME=/home/gcagent` belongs to
// that uid.
//
// The root filesystem stays read-only, which means $HOME is only writable
// because a `home` emptyDir is mounted over it (fsGroup 1001 makes the kubelet
// chown it). Dropping either the mount or its volume leaves the pod with an
// unwritable $HOME — a failure that surfaces at runtime, not at apply time,
// so the mount↔volume pairing is asserted here rather than left to the
// cluster to discover.
func TestControllerScriptDeployRunsAsBakedGcagentUIDWithWritableHome(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}

	const wantUID = 1001
	got := result.podSecurityContext
	if got.RunAsUser != wantUID || got.RunAsGroup != wantUID || got.FSGroup != wantUID {
		t.Fatalf("pod securityContext = %+v, want runAsUser/runAsGroup/fsGroup all %d", got, wantUID)
	}

	if !result.readOnlyRootFilesystem {
		t.Fatal("container securityContext.readOnlyRootFilesystem = false, want true")
	}

	foundHome := false
	for _, mount := range result.containerVolumeMounts {
		if mount.Name == "home" && mount.MountPath == "/home/gcagent" {
			foundHome = true
			break
		}
	}
	if !foundHome {
		t.Fatalf("container volumeMounts = %+v, want a {name: home, mountPath: /home/gcagent} entry", result.containerVolumeMounts)
	}

	volumes := make(map[string]bool, len(result.podVolumeNames))
	for _, name := range result.podVolumeNames {
		volumes[name] = true
	}
	for _, mount := range result.containerVolumeMounts {
		if !volumes[mount.Name] {
			t.Fatalf("volumeMount %q (at %q) has no matching entry in spec.volumes %v",
				mount.Name, mount.MountPath, result.podVolumeNames)
		}
	}
}

func TestControllerScriptDeployPassesOptionalAgentPodIdentity(t *testing.T) {
	clearDoltAndCityEnv(t)
	result := runControllerScriptDeployWithState(t, controllerScriptDeployOptions{
		Env: map[string]string{
			"GC_K8S_RUN_AS_USER":  "23456",
			"GC_K8S_RUN_AS_GROUP": "0",
			"GC_K8S_FS_GROUP":     "34567",
		},
	})
	if result.err != nil {
		t.Fatalf("gc-controller-k8s deploy error = %v\noutput:\n%s", result.err, result.output)
	}
	for name, want := range map[string]string{
		"GC_K8S_RUN_AS_USER":  "23456",
		"GC_K8S_RUN_AS_GROUP": "0",
		"GC_K8S_FS_GROUP":     "34567",
	} {
		if got := result.manifestEnv[name]; got != want {
			t.Errorf("controller env %s = %q, want %q", name, got, want)
		}
	}
}

type controllerScriptDeployOptions struct {
	Env               map[string]string
	CityToml          string
	ResolvedConfig    string
	LogOutputs        []string
	FailExecSubstring string
	FailExecCount     int
	RootDir           string
	Files             map[string]string
	KubectlPrelude    string
	ResolveError      bool
	Actions           []string
}

// controllerVolumeMount is a rendered `containers[].volumeMounts` entry.
type controllerVolumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
}

type controllerScriptDeployResult struct {
	manifestEnv            map[string]string
	podSecurityContext     podSecurityContext
	readOnlyRootFilesystem bool
	containerVolumeMounts  []controllerVolumeMount
	podVolumeNames         []string
	callLog                string
	output                 string
	err                    error
}

func runControllerScriptDeploy(t *testing.T, opts controllerScriptDeployOptions) controllerScriptDeployResult {
	t.Helper()

	if opts.CityToml == "" {
		opts.CityToml = `[workspace]
name = "sample-city"
prefix = "gc"

[[rigs]]
name = "frontend"
prefix = "fe"
path = "frontend"
`
	}
	if opts.ResolvedConfig == "" {
		opts.ResolvedConfig = opts.CityToml
	}
	if len(opts.LogOutputs) == 0 {
		opts.LogOutputs = []string{"City started."}
	}

	tmpDir := opts.RootDir
	if tmpDir == "" {
		tmpDir = t.TempDir()
	}
	cityDir := filepath.Join(tmpDir, "city")
	if err := os.MkdirAll(cityDir, 0o755); err != nil {
		t.Fatalf("mkdir city dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(opts.CityToml), 0o644); err != nil {
		t.Fatalf("write city.toml: %v", err)
	}
	for name, body := range opts.Files {
		path := filepath.Join(cityDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	manifestPath := filepath.Join(tmpDir, "manifest.json")
	callLogPath := filepath.Join(tmpDir, "call.log")
	logsPath := filepath.Join(tmpDir, "logs.txt")
	logsIndexPath := filepath.Join(tmpDir, "logs.index")
	resolvedConfigPath := filepath.Join(tmpDir, "resolved-config.toml")
	failExecCountPath := filepath.Join(tmpDir, "fail-exec-count.txt")
	claudeDir := filepath.Join(tmpDir, "empty-claude")
	if err := os.MkdirAll(claudeDir, 0o755); err != nil {
		t.Fatalf("mkdir claude dir: %v", err)
	}
	if err := os.WriteFile(logsPath, []byte(strings.Join(opts.LogOutputs, "\n")+"\n"), 0o644); err != nil {
		t.Fatalf("write logs file: %v", err)
	}
	if err := os.WriteFile(resolvedConfigPath, []byte(opts.ResolvedConfig), 0o644); err != nil {
		t.Fatalf("write resolved config: %v", err)
	}
	if err := os.WriteFile(failExecCountPath, []byte(fmt.Sprintf("%d\n", opts.FailExecCount)), 0o644); err != nil {
		t.Fatalf("write fail-exec count: %v", err)
	}

	binDir := filepath.Join(tmpDir, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir bin dir: %v", err)
	}

	fakeSleep := filepath.Join(binDir, "sleep")
	if err := os.WriteFile(fakeSleep, []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write fake sleep: %v", err)
	}

	fakeGC := filepath.Join(binDir, "gc")
	gcScript := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
resolved_config=%q
resolve_error=%t
if [ "$#" -ge 3 ] && [ "$1" = "config" ] && [ "$2" = "show" ] && [ "$3" = "--city" ]; then
  if "$resolve_error"; then echo 'S1 config resolution failed' >&2; exit 17; fi
  cat "$resolved_config"
  exit 0
fi
printf 'unexpected gc call: %%s\n' "$*" >&2
exit 1
`, resolvedConfigPath, opts.ResolveError)
	if err := os.WriteFile(fakeGC, []byte(gcScript), 0o755); err != nil {
		t.Fatalf("write fake gc: %v", err)
	}

	fakeKubectl := filepath.Join(binDir, "kubectl")
	kubectlScript := fmt.Sprintf(`#!/usr/bin/env bash
set -euo pipefail
manifest_out=%q
call_log=%q
logs_file=%q
logs_index_file=%q
fail_exec_substring=%q
fail_exec_count_file=%q
printf '%%s\n' "$*" >> "$call_log"
joined=" $* "
%s
if [[ "$joined" == *" delete pod gc-controller "* ]]; then
  exit 0
fi
if [[ "$joined" == *" wait --for=delete pod/gc-controller "* ]]; then
  exit 0
fi
if [[ "$joined" == *" apply -f - "* ]]; then
  payload=$(cat)
  printf '%%s' "$payload" > "$manifest_out"
  exit 0
fi
if [[ "$joined" == *" get pod gc-controller -o jsonpath={.status.containerStatuses[0].state.running} "* ]]; then
  printf 'true'
  exit 0
fi
if [[ "$joined" == *" cp "* ]]; then
  exit 0
fi
if [[ "$joined" == *" exec gc-controller -- test -f /city/.gc-init-done "* ]]; then
  exit 0
fi
if [[ "$joined" == *" exec gc-controller -- touch /city/.gc-start "* ]]; then
  exit 0
fi
if [[ "$joined" == *" logs gc-controller --tail=50 "* ]]; then
  idx=0
  if [ -f "$logs_index_file" ]; then
    idx=$(cat "$logs_index_file")
  fi
  next_line=$(sed -n "$((idx + 1))p" "$logs_file")
  if [ -z "$next_line" ]; then
    next_line=$(tail -n 1 "$logs_file")
  fi
  printf '%%s' "$next_line"
  printf '%%s' "$((idx + 1))" > "$logs_index_file"
  exit 0
fi
if [[ "$joined" == *" exec gc-controller -- sh -c "* ]]; then
  if [ -n "$fail_exec_substring" ] && [[ "$*" == *"$fail_exec_substring"* ]]; then
    remaining=$(cat "$fail_exec_count_file")
    if [ "$remaining" = "-1" ] || [ "$remaining" -gt 0 ]; then
      if [ "$remaining" != "-1" ]; then
        printf '%%s\n' "$((remaining - 1))" > "$fail_exec_count_file"
      fi
      printf 'simulated bootstrap failure for %%s\n' "$fail_exec_substring" >&2
      exit 1
    fi
  fi
  exit 0
fi
printf 'unexpected kubectl call: %%s\n' "$*" >&2
exit 1
`, manifestPath, callLogPath, logsPath, logsIndexPath, opts.FailExecSubstring, failExecCountPath, opts.KubectlPrelude)
	if err := os.WriteFile(fakeKubectl, []byte(kubectlScript), 0o755); err != nil {
		t.Fatalf("write fake kubectl: %v", err)
	}

	command, args := controllerScriptPath(t), []string{"deploy", cityDir}
	if len(opts.Actions) > 0 {
		command = "bash"
		args = append([]string{"-c", `set -e; script=$1; city=$2; shift 2; for action do "$script" "$action" "$city"; done`, "controller-sequence", controllerScriptPath(t), cityDir}, opts.Actions...)
	}
	cmd := exec.Command(command, args...)
	cmd.Env = append(os.Environ(),
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CLAUDE_DIR="+claudeDir,
		"GC_BIN="+fakeGC,
		"GC_DOLT_HOST=",
		"GC_DOLT_PORT=",
		"GC_K8S_DOLT_HOST=",
		"GC_K8S_DOLT_PORT=",
		"GC_CITY_PATH=",
	)
	for key, value := range opts.Env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	out, err := cmd.CombinedOutput()

	callLogBytes, readCallErr := os.ReadFile(callLogPath)
	if readCallErr != nil && !os.IsNotExist(readCallErr) {
		t.Fatalf("read call log: %v", readCallErr)
	}
	manifestEnv := map[string]string{}
	var podSecCtx podSecurityContext
	var readOnlyRootFS bool
	var volumeMounts []controllerVolumeMount
	var volumeNames []string
	manifestBytes, readManifestErr := os.ReadFile(manifestPath)
	if readManifestErr == nil && len(manifestBytes) > 0 {
		var manifest struct {
			Spec struct {
				SecurityContext podSecurityContext `json:"securityContext"`
				Containers      []struct {
					Env []struct {
						Name  string `json:"name"`
						Value string `json:"value"`
					} `json:"env"`
					SecurityContext struct {
						ReadOnlyRootFilesystem bool `json:"readOnlyRootFilesystem"`
					} `json:"securityContext"`
					VolumeMounts []controllerVolumeMount `json:"volumeMounts"`
				} `json:"containers"`
				Volumes []struct {
					Name string `json:"name"`
				} `json:"volumes"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
			t.Fatalf("parse manifest json: %v\n%s", err, string(manifestBytes))
		}
		if len(manifest.Spec.Containers) == 0 {
			t.Fatalf("manifest did not contain a container:\n%s", string(manifestBytes))
		}
		for _, item := range manifest.Spec.Containers[0].Env {
			manifestEnv[item.Name] = item.Value
		}
		podSecCtx = manifest.Spec.SecurityContext
		readOnlyRootFS = manifest.Spec.Containers[0].SecurityContext.ReadOnlyRootFilesystem
		volumeMounts = manifest.Spec.Containers[0].VolumeMounts
		for _, volume := range manifest.Spec.Volumes {
			volumeNames = append(volumeNames, volume.Name)
		}
	} else if readManifestErr != nil && !os.IsNotExist(readManifestErr) {
		t.Fatalf("read manifest: %v", readManifestErr)
	}

	// Strip tmpDir from the call log so substring assertions (e.g. searching
	// for a port number) aren't corrupted by random digits Go inserts into
	// t.TempDir() paths — those digits leak into the log via `kubectl cp`.
	callLog := strings.ReplaceAll(string(callLogBytes), tmpDir, "<TMPDIR>")

	return controllerScriptDeployResult{
		manifestEnv:            manifestEnv,
		podSecurityContext:     podSecCtx,
		readOnlyRootFilesystem: readOnlyRootFS,
		containerVolumeMounts:  volumeMounts,
		podVolumeNames:         volumeNames,
		callLog:                callLog,
		output:                 string(out),
		err:                    err,
	}
}

func assertCallContains(t *testing.T, callLog, substring string) {
	t.Helper()
	if !strings.Contains(callLog, substring) {
		t.Fatalf("call log did not contain %q:\n%s", substring, callLog)
	}
}

func assertCallNotContains(t *testing.T, callLog, substring string) {
	t.Helper()
	if strings.Contains(callLog, substring) {
		t.Fatalf("call log unexpectedly contained %q:\n%s", substring, callLog)
	}
}

func lineIndexContaining(log, substring string) int {
	for idx, line := range strings.Split(log, "\n") {
		if strings.Contains(line, substring) {
			return idx
		}
	}
	return -1
}

func controllerScriptPath(t *testing.T) string {
	t.Helper()
	if root := bazeltest.OverrideRoot(); root != "" {
		return filepath.Join(root, "contrib", "session-scripts", "gc-controller-k8s")
	}
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", "contrib", "session-scripts", "gc-controller-k8s"))
}
