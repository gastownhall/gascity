package k8s

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
	corev1 "k8s.io/api/core/v1"
)

// S1 prevents host ownership journals/ledgers from entering a new controller
// instance and preserves that instance across Pod recreation. These recording
// shell collaborators exercise the actual deploy/entrypoint; S4 owns live kind.
const controllerExistingStateS1 = "existing city state on /city; definition changes are not applied; delete the PVC to re-initialize"

const (
	controllerInitLineS1     = "controller: init from stage"
	controllerExistingLineS1 = "controller: existing state"
)

type controllerStateS1 struct {
	root string
	opts controllerScriptDeployOptions
}

func newControllerStateS1(t *testing.T) *controllerStateS1 {
	t.Helper()
	f := &controllerStateS1{root: t.TempDir()}
	f.opts.RootDir = f.root
	f.opts.Env = map[string]string{
		"GC_K8S_CONTROLLER_PVC_NAME":          "controller-state-s1",
		"GC_K8S_CONTROLLER_PVC_SIZE":          "7Gi",
		"GC_K8S_CONTROLLER_PVC_STORAGE_CLASS": "test-storage-s1",
	}
	f.opts.Files = map[string]string{
		".gc/scope-ownership.json":        "HOST_ABSOLUTE_JOURNAL_S1",
		".beads/identity.toml":            "HOST_CITY_LEDGER_S1",
		"rigs/x/.beads/issues.jsonl":      "HOST_RIG_LEDGER_S1",
		"sub/.gc/definition":              "NESTED_GC_MUST_SURVIVE_S1",
		"sub/ordinary.txt":                "ORDINARY_DEFINITION_S1",
		"top_test.go":                     "EXCLUDED_TOP_TEST_S1",
		"sub/nested_test.go":              "EXCLUDED_NESTED_TEST_S1",
		"sub/.beads-more/definition.toml": "SIMILAR_COMPONENT_MUST_SURVIVE_S1",
	}
	writeControllerFixtureS1(t, filepath.Join(f.root, "pod", "city", ".keep"), "")
	writeControllerFixtureS1(t, filepath.Join(f.root, "stage-bin", "tar"), `#!/usr/bin/env bash
set -eu
if [ -f "$S1_ROOT/stage-error" ]; then echo 'S1 partial stage failure' >&2; exit 23; fi
"$S1_REAL_TAR" "$@"
: > "$S1_ROOT/extracted"
echo 'stage-extracted' >> "$S1_ROOT/events"
`)
	writeControllerFixtureS1(t, filepath.Join(f.root, "stage-bin", "touch"), `#!/usr/bin/env bash
set -eu
for path do
  case "$path" in "$S1_ROOT"/pod/tmp/*)
    if [ ! -f "$S1_ROOT/extracted" ]; then echo 'S1 fence before stream completion' >&2; exit 24; fi
    printf '%s\n' "$path" >> "$S1_ROOT/fence-paths"
    echo 'fence' >> "$S1_ROOT/events"
  esac
done
"$S1_REAL_TOUCH" "$@"
`)
	for _, name := range []string{"tar", "touch"} {
		if err := os.Chmod(filepath.Join(f.root, "stage-bin", name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.opts.KubectlPrelude = fmt.Sprintf("s1_root=%q\n", f.root) + `
if [[ "$joined" == *" get pvc"* || "$joined" == *" get persistentvolumeclaim"* ]]; then
  if [ -f "$s1_root/claim-get-error" ]; then echo 'Forbidden: S1 claim lookup denied' >&2; exit 13; fi
  if [ -f "$s1_root/claim-exists" ]; then echo '{"apiVersion":"v1","kind":"PersistentVolumeClaim","metadata":{"name":"controller-state-s1"}}'; exit 0; fi
  if [[ "$joined" == *"--ignore-not-found"* ]]; then exit 0; fi
  echo 'Error from server (NotFound): persistentvolumeclaims not found' >&2
  exit 1
fi
if [[ "$joined" == *" create -f "* || "$joined" == *" apply -f "* ]]; then
  input="${@: -1}"
  if [ "$input" = '-' ]; then payload=$(cat); else payload=$(cat "$input"); fi
  if [[ "$payload" == *PersistentVolumeClaim* ]]; then
    printf '%s\n' "$*" >> "$s1_root/claim-operations"
    if [[ "$joined" == *" apply "* ]]; then echo 'S1: apply must never update a claim' >&2; exit 19; fi
    if [ -f "$s1_root/claim-create-error" ]; then echo 'S1 claim creation denied' >&2; exit 13; fi
    if [ -f "$s1_root/claim-exists" ]; then echo 'AlreadyExists' >&2; exit 1; fi
    printf '%s' "$payload" > "$s1_root/claim-manifest"
    touch "$s1_root/claim-exists"
    exit 0
  fi
  printf '%s' "$payload" > "$manifest_out"
  exit 0
fi
if [[ "$joined" == *" exec "* ]]; then
  if [[ "$joined" == *"gc bd "* ]]; then echo 'bootstrap' >> "$s1_root/events"; fi
  if [[ "$joined" == *"test -d /city/.gc"* ]]; then
    test -f "$s1_root/existing-city"
    exit $?
  fi
  if [[ "$joined" == *"touch /city/.gc-start"* ]]; then
    echo 'start-signal' >> "$s1_root/events"
    exit 0
  fi
  if [[ "$joined" == *"tar "* || "$joined" == *"/tmp/"* ]]; then
    if [[ "$joined" == *"tar "* ]]; then
      cat > "$s1_root/stage.tar"
      tar -tf "$s1_root/stage.tar" > "$s1_root/stage.list"
    fi
    while [ "$1" != -- ]; do shift; done
    shift
    export S1_ROOT="$s1_root" S1_REAL_TAR="$(command -v tar)" S1_REAL_TOUCH="$(command -v touch)"
    export PATH="$s1_root/stage-bin:$PATH"
    mkdir -p "$s1_root/pod/tmp"
    mapper='import os,re,sys; root=os.environ["S1_ROOT"]; args=[re.sub(r"/(?:tmp|city)(?=/|$|[\s;\"\x27])",lambda m:root+"/pod"+m[0],a) for a in sys.argv[1:]]; os.execvp(args[0],args)'
    stage_rc=0
    if [[ "$joined" == *"tar "* ]]; then
      python3 -c "$mapper" "$@" < "$s1_root/stage.tar" || stage_rc=$?
    else
      python3 -c "$mapper" "$@" || stage_rc=$?
    fi
    # A fence can also be written by redirection/rename rather than touch.
    # Observe real files after every stage operation, including failed ones.
    python3 - <<'S1_FILES'
import os, pathlib
root = pathlib.Path(os.environ['S1_ROOT'])
tmp = root/'pod/tmp'
definitions = list(tmp.rglob('city.toml'))
stage = min(definitions, key=lambda p:len(p.parts)).parent if definitions else None
record = root/'fence-paths'
known = set(record.read_text().splitlines()) if record.exists() else set()
for path in tmp.rglob('*'):
    if path.is_file() and (stage is None or not path.is_relative_to(stage)) and str(path) not in known:
        with record.open('a') as f: f.write(str(path)+'\n')
        with (root/'events').open('a') as f: f.write('fence\n')
S1_FILES
    exit "$stage_rc"
  fi
fi
if [[ "$joined" == *" logs gc-controller "* ]]; then echo 'startup-log-probe' >> "$s1_root/events"; fi
`
	return f
}

func writeControllerFixtureS1(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readControllerFixtureS1(t *testing.T, path string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func decodeControllerManifestS1(t *testing.T, body string, dst any) {
	t.Helper()
	// Accept both the jq-generated JSON and the checked-in YAML option in
	// the architecture. K8s structs use JSON tags, so normalize YAML first.
	var object map[string]any
	if err := yaml.Unmarshal([]byte(body), &object); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(object)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(encoded, dst); err != nil {
		t.Fatal(err)
	}
}

func (f *controllerStateS1) run(t *testing.T) controllerScriptDeployResult {
	t.Helper()
	return runControllerScriptDeploy(t, f.opts)
}

// runControllerScriptDeployWithState runs a pre-existing deploy test's options
// against the recording claim/stage collaborators, which deploy now needs for
// the city claim lookup and definition stream. The test's own options win.
func runControllerScriptDeployWithState(t *testing.T, opts controllerScriptDeployOptions) controllerScriptDeployResult {
	t.Helper()
	f := newControllerStateS1(t)
	env := map[string]string{}
	for key, value := range f.opts.Env {
		env[key] = value
	}
	for key, value := range opts.Env {
		env[key] = value
	}
	opts.Env, opts.RootDir, opts.Files, opts.KubectlPrelude = env, f.opts.RootDir, f.opts.Files, f.opts.KubectlPrelude
	return runControllerScriptDeploy(t, opts)
}

func TestControllerScriptStagesOutsideCityAndExcludesRuntimeState(t *testing.T) {
	f := newControllerStateS1(t)
	r := f.run(t)
	if r.err != nil {
		t.Fatalf("deploy: %v\n%s", r.err, r.output)
	}
	assertCallNotContains(t, r.callLog, " cp ")
	for _, line := range strings.Split(r.callLog, "\n") {
		if strings.Contains(" "+line+" ", " exec ") {
			if !strings.Contains(line, "test -d /city/.gc") {
				t.Errorf("first container exec must probe retained state before staging: %s", line)
			}
			break
		}
	}
	body, err := os.ReadFile(filepath.Join(f.root, "stage.list"))
	if err != nil {
		t.Fatal("deploy never sent a tar stream to a separate stage")
	}
	entries := map[string]bool{}
	for _, line := range strings.Fields(string(body)) {
		name := strings.TrimSuffix(strings.TrimPrefix(line, "./"), "/")
		entries[name] = true
		if name == ".gc" || strings.HasPrefix(name, ".gc/") || slices.Contains(strings.Split(name, "/"), ".beads") || strings.HasSuffix(name, "_test.go") {
			t.Errorf("host runtime/ledger/test state entered stream: %s", name)
		}
	}
	for _, name := range []string{"city.toml", "sub/.gc/definition", "sub/ordinary.txt", "sub/.beads-more/definition.toml"} {
		if !entries[name] {
			t.Errorf("stream omitted definition entry %s", name)
		}
	}
	var stage string
	err = filepath.WalkDir(filepath.Join(f.root, "pod", "tmp"), func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Name() == "city.toml" {
			stage = filepath.Dir(path)
		}
		return nil
	})
	if err != nil || stage == "" {
		t.Fatal("stream did not actually extract a definition into /tmp")
	}
	if _, err := os.Stat(filepath.Join(f.root, "pod", "city", "city.toml")); !os.IsNotExist(err) {
		t.Error("deploy populated /city before initialization")
	}
	for _, fence := range strings.Fields(readControllerFixtureS1(t, filepath.Join(f.root, "fence-paths"))) {
		rel, err := filepath.Rel(stage, fence)
		if err != nil || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator))) {
			t.Errorf("completion fence is inside the definition stage: %s", fence)
		}
	}
	events := readControllerFixtureS1(t, filepath.Join(f.root, "events"))
	if !strings.HasPrefix(events, "stage-extracted\nfence\n") {
		t.Errorf("fence must be last in staging, before optional start signal: %s", events)
	}
}

func TestControllerScriptFailedStreamNeverPublishesFence(t *testing.T) {
	f := newControllerStateS1(t)
	writeControllerFixtureS1(t, filepath.Join(f.root, "stage-error"), "")
	r := f.run(t)
	if r.err == nil {
		t.Errorf("partial stream must fail deploy:\n%s", r.output)
	}
	if _, err := os.Stat(filepath.Join(f.root, "fence-paths")); !os.IsNotExist(err) {
		t.Error("failed stream published a completion fence")
	}
	assertCallNotContains(t, r.callLog, "touch /city/.gc-start")
}

func TestControllerScriptDeploySkipsStagingWhenCityStateExists(t *testing.T) {
	f := newControllerStateS1(t)
	writeControllerFixtureS1(t, filepath.Join(f.root, "existing-city"), "")
	writeControllerFixtureS1(t, filepath.Join(f.root, "claim-exists"), "")
	r := f.run(t)
	if r.err != nil {
		t.Fatalf("existing deploy: %v\n%s", r.err, r.output)
	}
	if !strings.Contains(r.output, controllerExistingStateS1) {
		t.Error("missing explicit existing-state/reinitialization message")
	}
	for _, forbidden := range []string{" cp ", "tar ", "touch /tmp/", ".gc-init-done", ".gc-start", "delete pvc", "delete persistentvolumeclaim"} {
		assertCallNotContains(t, r.callLog, forbidden)
	}
}

func TestControllerScriptDeployCreatesCityClaimOnceAndNeverDeletesIt(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(fmt.Sprintf("existing=%t", existing), func(t *testing.T) {
			f := newControllerStateS1(t)
			if existing {
				writeControllerFixtureS1(t, filepath.Join(f.root, "claim-exists"), "")
			}
			f.opts.Actions = []string{"deploy", "stop", "deploy"}
			r := f.run(t)
			if r.err != nil {
				t.Fatalf("deploy/stop/redeploy: %v\n%s", r.err, r.output)
			}
			var pod corev1.Pod
			decodeControllerManifestS1(t, readControllerFixtureS1(t, filepath.Join(f.root, "manifest.json")), &pod)
			var cityVolumeName string
			for _, container := range pod.Spec.Containers {
				for _, mount := range container.VolumeMounts {
					if mount.MountPath == "/city" {
						cityVolumeName = mount.Name
					}
				}
			}
			var cityVolume *corev1.Volume
			for i := range pod.Spec.Volumes {
				if pod.Spec.Volumes[i].Name == "city" && pod.Spec.Volumes[i].EmptyDir != nil {
					t.Error("legacy city emptyDir remains")
				}
				if pod.Spec.Volumes[i].Name == cityVolumeName {
					cityVolume = &pod.Spec.Volumes[i]
				}
			}
			if cityVolume == nil || cityVolume.EmptyDir != nil || cityVolume.PersistentVolumeClaim == nil || cityVolume.PersistentVolumeClaim.ClaimName != "controller-state-s1" {
				t.Errorf("city volume must mount the requested persistent claim: %+v", cityVolume)
			}
			assertCallNotContains(t, r.callLog, "delete pvc")
			assertCallNotContains(t, r.callLog, "delete persistentvolumeclaim")
			operations, err := os.ReadFile(filepath.Join(f.root, "claim-operations"))
			if existing {
				if err == nil && len(operations) != 0 {
					t.Errorf("existing claim was rewritten: %s", operations)
				}
				return
			}
			if err != nil || len(strings.Split(strings.TrimSpace(string(operations)), "\n")) != 1 {
				t.Fatal("fresh claim must be created exactly once across deploy/stop/redeploy")
			}
			var claim corev1.PersistentVolumeClaim
			decodeControllerManifestS1(t, readControllerFixtureS1(t, filepath.Join(f.root, "claim-manifest")), &claim)
			if claim.Name != "controller-state-s1" || !slices.Equal(claim.Spec.AccessModes, []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce}) || claim.Spec.Resources.Requests.Storage().String() != "7Gi" || claim.Spec.StorageClassName == nil || *claim.Spec.StorageClassName != "test-storage-s1" {
				t.Errorf("claim did not honor name/size/class overrides: %+v", claim.Spec)
			}
		})
	}
}

func TestControllerScriptClaimDefaultsAndErrors(t *testing.T) {
	for _, failure := range []string{"", "claim-get-error", "claim-create-error"} {
		t.Run("failure="+failure, func(t *testing.T) {
			f := newControllerStateS1(t)
			f.opts.Env["GC_K8S_CONTROLLER_PVC_SIZE"] = ""
			f.opts.Env["GC_K8S_CONTROLLER_PVC_STORAGE_CLASS"] = ""
			if failure != "" {
				writeControllerFixtureS1(t, filepath.Join(f.root, failure), "")
			}
			r := f.run(t)
			if failure != "" {
				if r.err == nil || !strings.Contains(r.output, "S1 claim") {
					t.Errorf("claim failure must remain visible and stop deploy: %v\n%s", r.err, r.output)
				}
				if len(r.manifestEnv) != 0 {
					t.Error("claim failure must precede Pod creation")
				}
				return
			}
			if r.err != nil {
				t.Fatalf("default claim: %v\n%s", r.err, r.output)
			}
			var claim corev1.PersistentVolumeClaim
			decodeControllerManifestS1(t, readControllerFixtureS1(t, filepath.Join(f.root, "claim-manifest")), &claim)
			if claim.Spec.Resources.Requests.Storage().String() != "1Gi" || claim.Spec.StorageClassName != nil {
				t.Errorf("default claim needs 1Gi and cluster default storage class: %+v", claim.Spec)
			}
		})
	}
}

func TestControllerScriptDeployPassesResolvedWorkspaceName(t *testing.T) {
	for _, tc := range []struct {
		name, resolved, want string
		fail                 bool
	}{
		{"workspace", "[workspace]\nname = \"resolved-name-s1\"\n", "resolved-name-s1", false},
		{"basename", "[workspace]\n", "city", false},
		{"resolve-error", "[workspace]\n", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newControllerStateS1(t)
			f.opts.ResolvedConfig, f.opts.ResolveError = tc.resolved, tc.fail
			r := f.run(t)
			if tc.fail {
				if r.err == nil || len(r.manifestEnv) != 0 {
					t.Errorf("resolution must fail before creating a Pod: %v\n%s", r.err, r.output)
				}
				return
			}
			if r.err != nil {
				t.Fatalf("name resolution: %v\n%s", r.err, r.output)
			}
			if r.manifestEnv["GC_CONTROLLER_CITY_NAME"] != tc.want {
				t.Errorf("controller name = %q, want %q", r.manifestEnv["GC_CONTROLLER_CITY_NAME"], tc.want)
			}
		})
	}
}

func TestControllerScriptDeployKeepsRuntimeAndPodSecurity(t *testing.T) {
	f := newControllerStateS1(t)
	f.opts.Env["GC_K8S_NAMESPACE"] = "namespace-s1"
	f.opts.Env["GC_K8S_IMAGE"] = "image-s1"
	f.opts.Env["GC_K8S_PREBAKED"] = "true"
	f.opts.Env["GC_K8S_SERVICE_ACCOUNT"] = "service-account-s1"
	r := f.run(t)
	if r.err != nil {
		t.Fatalf("runtime/security guard: %v\n%s", r.err, r.output)
	}
	for key, want := range map[string]string{
		"GC_SESSION": "k8s", "GC_BEADS": "exec:gc-beads-k8s",
		"GC_EVENTS": "exec:gc-events-k8s", "GC_MAIL": "exec:gc-mail-mcp-agent-mail",
		"GC_K8S_NAMESPACE": "namespace-s1", "GC_K8S_IMAGE": "image-s1",
		"GC_K8S_PREBAKED": "true", "GC_K8S_SERVICE_ACCOUNT": "service-account-s1",
	} {
		if r.manifestEnv[key] != want {
			t.Errorf("%s = %q, want %q", key, r.manifestEnv[key], want)
		}
	}
	var pod corev1.Pod
	decodeControllerManifestS1(t, readControllerFixtureS1(t, filepath.Join(f.root, "manifest.json")), &pod)
	sec := pod.Spec.SecurityContext
	if sec == nil || sec.RunAsNonRoot == nil || !*sec.RunAsNonRoot || sec.RunAsUser == nil || *sec.RunAsUser != 1001 || sec.RunAsGroup == nil || *sec.RunAsGroup != 1001 || sec.FSGroup == nil || *sec.FSGroup != 1001 || sec.SeccompProfile == nil || sec.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("controller numeric identity/seccomp changed: %+v", sec)
	}
	if pod.Spec.RestartPolicy != corev1.RestartPolicyNever || len(pod.Spec.Containers) != 1 {
		t.Fatalf("controller must remain a bare Never-restart Pod: %+v", pod.Spec)
	}
	csec := pod.Spec.Containers[0].SecurityContext
	if csec == nil || csec.ReadOnlyRootFilesystem == nil || !*csec.ReadOnlyRootFilesystem || csec.AllowPrivilegeEscalation == nil || *csec.AllowPrivilegeEscalation || csec.Capabilities == nil || !slices.Equal(csec.Capabilities.Drop, []corev1.Capability{"ALL"}) {
		t.Errorf("controller filesystem/privilege boundary changed: %+v", csec)
	}
	for _, mountPath := range []string{"/tmp", "/home/gcagent"} {
		found := false
		for _, mount := range pod.Spec.Containers[0].VolumeMounts {
			for _, volume := range pod.Spec.Volumes {
				if mount.MountPath == mountPath && mount.Name == volume.Name && volume.EmptyDir != nil {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("read-only controller lost writable %s emptyDir", mountPath)
		}
	}
}

type controllerEntrypointOptionsS1 struct {
	existing, fenceMissing, failInit, failStart, invalidToml bool
}

type controllerEntrypointCallS1 struct {
	Args        []string `json:"args"`
	CityPresent bool     `json:"city_present"`
	FinalExec   bool     `json:"final_exec"`
}

type controllerEntrypointResultS1 struct {
	root, city, stage, name, output string
	calls                           []controllerEntrypointCallS1
	err                             error
}

func runControllerEntrypointS1(t *testing.T, opts controllerEntrypointOptionsS1) controllerEntrypointResultS1 {
	t.Helper()
	repo := filepath.Dir(filepath.Dir(filepath.Dir(controllerScriptPath(t))))
	dockerfile := readControllerFixtureS1(t, filepath.Join(repo, "contrib", "k8s", "Dockerfile.controller"))
	// Follow the image's actual one-line CMD and COPY, rather than a guessed
	// filename. Keep tini as PID 1; the script must exec the final gc process.
	if !strings.Contains(dockerfile, `ENTRYPOINT ["/usr/bin/tini", "--"]`) {
		t.Fatal("controller image lost tini")
	}
	cmdLine := regexp.MustCompile(`(?m)^CMD (\[[^\n]+\])\s*$`).FindStringSubmatch(dockerfile)
	if cmdLine == nil {
		t.Fatal("controller image has no one-line CMD invoking its testable entrypoint file")
	}
	var command []string
	if err := json.Unmarshal([]byte(cmdLine[1]), &command); err != nil || len(command) == 0 {
		t.Fatal("controller CMD must invoke the copied entrypoint")
	}
	var script string
	for _, copy := range regexp.MustCompile(`(?m)^COPY\s+(?:--chmod=[0-7]+\s+)?(contrib/k8s/\S+)\s+(\S+)\s*$`).FindAllStringSubmatch(dockerfile, -1) {
		if slices.Contains(command, copy[2]) || (len(command) == 1 && command[0] == filepath.Base(copy[2])) {
			script = filepath.Join(repo, copy[1])
		}
	}
	if script == "" {
		t.Fatal("one-line controller CMD does not refer to a COPY from contrib/k8s")
	}
	r := controllerEntrypointResultS1{root: t.TempDir(), name: "explicit-controller-s1"}
	r.city, r.stage = filepath.Join(r.root, "city"), filepath.Join(r.root, "stage")
	writeControllerFixtureS1(t, filepath.Join(r.city, ".keep"), "")
	toml := "[workspace]\nname = \"wrong-source-name\"\n"
	if opts.invalidToml {
		toml = "THIS IS INTENTIONALLY NOT TOML [[["
	}
	if !opts.existing {
		writeControllerFixtureS1(t, filepath.Join(r.stage, "city.toml"), toml)
	}
	if opts.existing {
		writeControllerFixtureS1(t, filepath.Join(r.city, ".gc", "identity"), "EXISTING_IDENTITY_S1")
	}
	if !opts.fenceMissing {
		writeControllerFixtureS1(t, filepath.Join(r.root, "stage-ready"), "")
	}
	bin := filepath.Join(r.root, "bin")
	writeControllerFixtureS1(t, filepath.Join(bin, "gc"), `#!/usr/bin/env python3
import json, os, pathlib, sys
root = pathlib.Path(os.environ['S1_ROOT'])
args = sys.argv[1:]
call = {'args': args, 'city_present': (root/'city/city.toml').exists(),
        'final_exec': os.getpid() == int(os.environ['S1_ENTRY_PID'])}
with (root/'gc-calls.jsonl').open('a') as out: out.write(json.dumps(call)+'\n')
if args[0] == 'init':
    (root/'city/.gc').mkdir(exist_ok=True)
    if os.environ['S1_FAIL_INIT'] == 'true': sys.exit(22)
    (root/'city/city.toml').write_text('INITIALIZED_INSTANCE_S1')
elif args[0] == 'start':
    if os.environ['S1_FAIL_START'] == 'true': sys.exit(23)
else: sys.exit(24)
`)
	writeControllerFixtureS1(t, filepath.Join(bin, "sleep"), `#!/usr/bin/env bash
set -eu
if [ "$S1_EXISTING" = true ]; then echo 'S1 existing state unexpectedly waited' >&2; exit 25; fi
if [ ! -f "$S1_ROOT/stage-ready" ]; then
  if [ -s "$S1_ROOT/gc-calls.jsonl" ]; then echo 'S1 gc ran before stage fence' >&2; exit 26; fi
  test -f "$S1_ROOT/stage/city.toml"
  touch "$S1_ROOT/gate-observed" "$S1_ROOT/stage-ready"
elif [ -d "$S1_ROOT/city/.gc" ]; then
  touch "$S1_ROOT/city/.gc-start"
else
  echo 'S1 unexpected wait without init' >&2; exit 27
fi
`)
	for _, name := range []string{"gc", "sleep"} {
		if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	env := append(os.Environ(),
		"PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"GC_CONTROLLER_CITY_DIR="+r.city, "GC_CONTROLLER_STAGE_DIR="+r.stage,
		"GC_CONTROLLER_STAGE_FENCE="+filepath.Join(r.root, "stage-ready"),
		"GC_CONTROLLER_CITY_NAME="+r.name,
		"S1_ROOT="+r.root, fmt.Sprintf("S1_EXISTING=%t", opts.existing),
		fmt.Sprintf("S1_FAIL_INIT=%t", opts.failInit), fmt.Sprintf("S1_FAIL_START=%t", opts.failStart),
	)
	// Bound a broken gate without polling or leaving its descendants running.
	// The child owns a new process group; no shared server/process is touched.
	out, err := runScriptCommand(env, nil, "python3", "-c", `
import os, signal, subprocess, sys
p = subprocess.Popen(['bash', '-c', 'export S1_ENTRY_PID=$$; exec "$1"',
                      'controller-entrypoint-test', sys.argv[1]],
                     stdout=subprocess.PIPE, stderr=subprocess.STDOUT, start_new_session=True)
try:
    out, _ = p.communicate(timeout=10)
    sys.stdout.buffer.write(out)
    code = p.returncode
except subprocess.TimeoutExpired:
    os.killpg(p.pid, signal.SIGKILL)
    out, _ = p.communicate()
    sys.stdout.buffer.write(out)
    print('S1 entrypoint exceeded its bounded gate proof')
    code = 124
finally:
    try: os.killpg(p.pid, signal.SIGKILL)
    except ProcessLookupError: pass
sys.exit(code)
`, script)
	r.output, r.err = string(out), err
	if body, err := os.ReadFile(filepath.Join(r.root, "gc-calls.jsonl")); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
			var call controllerEntrypointCallS1
			if err := json.Unmarshal([]byte(line), &call); err != nil {
				t.Fatal(err)
			}
			r.calls = append(r.calls, call)
		}
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return r
}

func assertControllerFreshCallsS1(t *testing.T, r controllerEntrypointResultS1) {
	t.Helper()
	if r.err != nil || len(r.calls) != 2 {
		t.Fatalf("fresh entrypoint must init then start: %v calls=%+v\n%s", r.err, r.calls, r.output)
	}
	want := []string{"init", "--from", r.stage, r.city, "--no-start", "--skip-provider-readiness", "--name", r.name}
	if !slices.Equal(r.calls[0].Args, want) || r.calls[0].CityPresent {
		t.Errorf("init must target an uninitialized destination with approved arguments: %+v", r.calls[0])
	}
	if !slices.Equal(r.calls[1].Args, []string{"start", "--foreground", r.city}) || !r.calls[1].FinalExec {
		t.Errorf("entrypoint must exec final foreground start: %+v", r.calls[1])
	}
	if !slices.Contains(strings.Split(r.output, "\n"), controllerInitLineS1) {
		t.Error("fresh path needs its stable init-from-stage message")
	}
}

func TestControllerEntrypointInitsFromStageOutsideCity(t *testing.T) {
	assertControllerFreshCallsS1(t, runControllerEntrypointS1(t, controllerEntrypointOptionsS1{}))
}

func TestControllerEntrypointWaitsForFenceNotForCityToml(t *testing.T) {
	r := runControllerEntrypointS1(t, controllerEntrypointOptionsS1{fenceMissing: true})
	if r.err != nil || len(r.calls) != 2 {
		t.Fatalf("fenced launch failed: %v %+v\n%s", r.err, r.calls, r.output)
	}
	if _, err := os.Stat(filepath.Join(r.root, "gate-observed")); err != nil {
		t.Fatal("entrypoint did not wait for the stage fence despite early city.toml")
	}
}

func TestControllerEntrypointSkipsInitWhenCityStateExists(t *testing.T) {
	r := runControllerEntrypointS1(t, controllerEntrypointOptionsS1{existing: true, fenceMissing: true})
	if r.err != nil || len(r.calls) != 1 || !slices.Equal(r.calls[0].Args, []string{"start", "--foreground", r.city}) || !r.calls[0].FinalExec {
		t.Fatalf("existing state must exec start without init or waits: %v %+v\n%s", r.err, r.calls, r.output)
	}
	if !slices.Contains(strings.Split(r.output, "\n"), controllerExistingLineS1) {
		t.Error("existing path needs its stable existing-state message")
	}
	if got := readControllerFixtureS1(t, filepath.Join(r.city, ".gc", "identity")); got != "EXISTING_IDENTITY_S1" {
		t.Error("entrypoint changed retained identity")
	}
}

func TestControllerEntrypointFreshPathInitsThenStarts(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprintf("init-fails=%t", fail), func(t *testing.T) {
			r := runControllerEntrypointS1(t, controllerEntrypointOptionsS1{failInit: fail})
			if !fail {
				if r.err != nil || len(r.calls) != 2 || r.calls[0].Args[0] != "init" || r.calls[1].Args[0] != "start" {
					t.Errorf("successful init must precede start: %v %+v\n%s", r.err, r.calls, r.output)
				}
				return
			}
			if r.err == nil || len(r.calls) != 1 || r.calls[0].Args[0] != "init" {
				t.Errorf("init failure must exit without start: %v %+v\n%s", r.err, r.calls, r.output)
			}
			if _, err := os.Stat(filepath.Join(r.city, ".gc")); err != nil {
				t.Error("failed init state must remain for explicit PVC recovery")
			}
		})
	}
}

func TestControllerEntrypointDoesNotParseToml(t *testing.T) {
	r := runControllerEntrypointS1(t, controllerEntrypointOptionsS1{invalidToml: true})
	if r.err != nil || len(r.calls) != 2 || !slices.Contains(r.calls[0].Args, r.name) {
		t.Errorf("entrypoint must pass the supplied name to gc without parsing stage TOML: %v %+v\n%s", r.err, r.calls, r.output)
	}
}

func TestControllerEntrypointDoesNotRepairPartialExistingState(t *testing.T) {
	r := runControllerEntrypointS1(t, controllerEntrypointOptionsS1{existing: true, fenceMissing: true, failStart: true})
	if r.err == nil || len(r.calls) != 1 || r.calls[0].Args[0] != "start" {
		t.Errorf("existing state failure must be loud without re-init: %v %+v\n%s", r.err, r.calls, r.output)
	}
	if got := readControllerFixtureS1(t, filepath.Join(r.city, ".gc", "identity")); got != "EXISTING_IDENTITY_S1" {
		t.Error("failed start must preserve retained state for explicit recovery")
	}
}

// stage_city runs on the operator's workstation, where tar is often bsdtar
// (macOS). GNU-only long options make bsdtar exit 1 before streaming anything,
// and every other test here runs the host's own tar, so a Linux-only run
// cannot see the break.
func TestControllerScriptStageCityUsesNoGNUOnlyTarOptions(t *testing.T) {
	body, err := os.ReadFile(controllerScriptPath(t))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?ms)^stage_city\(\) \{\n(.*?)^\}\n`).FindStringSubmatch(string(body))
	if m == nil {
		t.Fatal("stage_city function not found in gc-controller-k8s")
	}
	for _, opt := range []string{"--anchored", "--no-anchored", "--wildcards", "--no-wildcards", "--wildcards-match-slash", "--no-wildcards-match-slash"} {
		if strings.Contains(m[1], opt) {
			t.Errorf("stage_city uses GNU-only tar option %s; bsdtar (macOS) rejects it", opt)
		}
	}
}
