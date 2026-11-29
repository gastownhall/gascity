//go:build integration && !windows

package k8s

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// These tests execute the actual emitted shell, with container paths mapped
// into t.TempDir and only user/tool boundaries replaced. No Kubernetes, real
// tmux server, credentials, host home, or user-management command is involved.
func TestPrivateEnvLauncherSemantics(t *testing.T) {
	for _, tc := range []struct {
		name        string
		dynamicUser bool
		failLaunch  bool
	}{
		{name: "image-user"},
		{name: "image-user-launch-fails", failLaunch: true},
		{name: "dynamic-user", dynamicUser: true},
		{name: "dynamic-user-launch-fails", dynamicUser: true, failLaunch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPrivateShell4b(t, privateLaunchMode4b{dynamicUser: tc.dynamicUser})
			f.runDelivery(t)
			files := f.privateFiles(t)
			if len(files) == 0 {
				t.Fatal("initial delivery created no private environment file")
			}
			for _, file := range files {
				for path, mode := range map[string]os.FileMode{file: 0o600, filepath.Dir(file): 0o700} {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != mode {
						t.Fatalf("private file/directory permission is not %04o (stat error %v)", mode, err)
					}
				}
			}
			f.releaseGates(t)
			env := maps.Clone(f.env)
			if tc.failLaunch {
				env["PRIVATE_TEST_FAIL_LAUNCH"] = "yes"
			}
			err := f.run(t, f.launch, "", env)
			if (err != nil) != tc.failLaunch {
				t.Fatalf("launcher error = %v, want failure %t", err, tc.failLaunch)
			}
			f.assertEnvironment(t, "pre")
			f.assertEnvironment(t, "tmux")
			if !tc.failLaunch {
				f.assertEnvironment(t, "agent")
			}
			for _, file := range files {
				if _, err := os.Stat(file); !os.IsNotExist(err) {
					t.Error("launcher did not remove the private file after reading it")
				}
			}
			if _, err := os.Stat(filepath.Join(f.root, "executed")); !os.IsNotExist(err) {
				t.Error("private value was executed as shell source")
			}
		})
	}
}

func TestPrivateEnvIsReadBeforePreStartAndAfterTheGate(t *testing.T) {
	for _, mode := range privateLaunchModes4b() {
		t.Run(mode.name, func(t *testing.T) {
			f := newPrivateShell4b(t, mode)
			if len(f.gates) == 0 {
				t.Fatal("generated entrypoint has no launch gate")
			}
			// The sleep double is called only when the real gate wait observes
			// no ready file. It delivers the real payload, then opens the gate.
			// Reading before the gate therefore cannot produce the right env.
			env := maps.Clone(f.env)
			env["PRIVATE_TEST_DELIVER_AT_GATE"] = "yes"
			if err := f.run(t, f.launch, "", env); err != nil {
				t.Fatalf("generated entrypoint: %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.root, "gate-observed")); err != nil {
				t.Fatal("entrypoint did not wait for initial delivery")
			}
			f.assertEnvironment(t, "pre")
			f.assertEnvironment(t, "agent")
			cwd, err := os.ReadFile(filepath.Join(f.root, "pre.cwd"))
			if err != nil || strings.TrimSpace(string(cwd)) != f.mapText("/workspace/rigs/task", 0) {
				t.Fatal("pre_start did not run in the projected working directory")
			}
			if files := f.privateFiles(t); len(files) != 0 {
				t.Error("private payload remains on disk after startup")
			}
		})
	}
}

func TestPrivateEnvExecConsumersRoundTripAndLeaveNoFile(t *testing.T) {
	f := newPrivateShell4b(t, privateLaunchMode4b{prebaked: true})
	seen := map[string]bool{}
	for _, call := range f.calls {
		consumer := privateConsumer4b(call)
		if consumer == "initial" {
			continue
		}
		seen[consumer] = true
		if !hasPrivatePayload4b(call.stdin) {
			t.Errorf("%s did not receive private stdin", consumer)
			continue
		}
		if err := f.run(t, call.cmd, call.stdin, f.env); err != nil {
			t.Errorf("generated %s command: %v", consumer, err)
			continue
		}
		f.assertEnvironment(t, consumer)
		if files := f.privateFiles(t); len(files) != 0 {
			t.Errorf("%s left private material on disk", consumer)
		}
	}
	for _, name := range []string{"bd-init", "setup-first", "setup-second", "setup-script"} {
		if !seen[name] {
			t.Errorf("Start did not exercise %s", name)
		}
	}
}

func TestPrivateEnvTokenReadbackAndRespawn(t *testing.T) {
	f := newPrivateShell4b(t, privateLaunchMode4b{prebaked: true})
	f.runDelivery(t)
	f.releaseGates(t)
	if err := f.run(t, f.launch, "", f.env); err != nil {
		t.Fatalf("first launch: %v", err)
	}
	f.provider.ops = &privateReadbackOps4b{privateOps4b: f.ops, fixture: f, t: t}
	if got, err := f.provider.GetMeta("private-session", "GC_INSTANCE_TOKEN"); err != nil || got != f.want["GC_INSTANCE_TOKEN"] {
		t.Fatal("GetMeta did not read the privately delivered incarnation token from tmux")
	}
	if err := os.Remove(filepath.Join(f.root, "agent.env")); err != nil {
		t.Fatal(err)
	}
	if err := f.provider.Relaunch(privateContext4b(t), "private-session", f.cfg); err != nil {
		t.Fatalf("respawn in the same incarnation: %v", err)
	}
	f.assertEnvironment(t, "agent")
}

type privateReadbackOps4b struct {
	*privateOps4b
	fixture *privateShell4b
	t       *testing.T
}

func (o *privateReadbackOps4b) execInPod(_ context.Context, _, _ string, argv []string, stdin io.Reader) (string, error) {
	var body []byte
	if stdin != nil {
		var err error
		body, err = io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
	}
	return o.fixture.runCapture(o.t, argv, string(body), o.fixture.env)
}

type privateShell4b struct {
	root     string
	env      map[string]string
	want     map[string]string
	launch   []string
	delivery fakeCall
	calls    []fakeCall
	gates    []string
	provider *Provider
	ops      *privateOps4b
	cfg      runtime.Config
}

func newPrivateShell4b(t *testing.T, mode privateLaunchMode4b) *privateShell4b {
	t.Helper()
	f := &privateShell4b{root: t.TempDir(), want: maps.Clone(privateValues4b())}
	// A trailing newline must survive command substitution, and substitutions
	// in a value must stay data. None of these values is a live credential.
	f.want["PRIVATE_TEST_QUOTING"] = "single' double\"\nsecond line\n$HOME $(touch \"$PRIVATE_TEST_ROOT/executed\") `touch \"$PRIVATE_TEST_ROOT/executed\"`\n\n"
	f.want["PRIVATE_TEST_KEEP"] = "private-fallback"
	f.want["PRIVATE_TEST_EMPTY"] = "nonempty-private-fallback"
	cfg := privateConfig4b(t)
	maps.Copy(cfg.Env, f.want)
	cfg.Env["GITHUB_TOKEN"] = "private-github-fallback"
	if mode.dynamicUser {
		cfg.Env["LINUX_USERNAME"] = "private-agent"
	}
	cfg.WorkDir = filepath.Join(cfg.WorkDir, "rigs", "task")
	if err := os.MkdirAll(cfg.WorkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg.Command = "private-contract-probe agent"
	cfg.PreStart = []string{"private-contract-probe pre"}
	cfg.SessionSetup = []string{"setup-contract-probe first", "setup-contract-probe second"}
	cfg.SessionSetupScript = filepath.Join(t.TempDir(), "setup.sh")
	if err := os.WriteFile(cfg.SessionSetupScript, []byte("#!/bin/sh\nsetup-contract-probe script\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ops := newPrivateOps4b()
	p := newProviderWithOps(ops)
	p.prebaked = mode.prebaked
	if err := p.Start(privateContext4b(t), "private-session", cfg); err != nil {
		t.Fatalf("record generated Start: %v", err)
	}
	f.provider, f.ops, f.cfg = p, ops, cfg
	f.calls = ops.calls
	for _, call := range ops.calls {
		if hasPrivatePayload4b(call.stdin) && privateConsumer4b(call) == "initial" {
			f.delivery = call
		}
	}
	if len(f.delivery.cmd) == 0 {
		t.Fatal("Start produced no initial private stdin delivery for the generated launcher")
	}
	if strings.Contains(f.delivery.stdin, "\r") {
		t.Fatal("private transport must be LF-only, including on a Windows controller")
	}
	pod := ops.created
	f.gates = privateLaunchGates4b(pod)
	f.launch = append(slices.Clone(pod.Spec.Containers[0].Command), pod.Spec.Containers[0].Args...)
	f.env = map[string]string{}
	for _, entry := range pod.Spec.Containers[0].Env {
		if entry.ValueFrom == nil {
			f.env[entry.Name] = entry.Value
		}
	}
	for _, dir := range []string{"bin", "pod/tmp", "pod/home/gcagent", "pod/home/private-agent", "pod/workspace/rigs/task", "pod/etc/sudoers.d", "pod/run", "pod/var", "pod/root"} {
		if err := os.MkdirAll(filepath.Join(f.root, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// These values already exist in the container shell, including an empty
	// one and a simulated secretKeyRef. They must win over private delivery.
	f.env["PRIVATE_TEST_KEEP"] = "already-defined-in-container"
	f.env["PRIVATE_TEST_EMPTY"] = ""
	f.env["GITHUB_TOKEN"] = "github-secret-ref-wins"
	f.want["PRIVATE_TEST_KEEP"] = f.env["PRIVATE_TEST_KEEP"]
	f.want["PRIVATE_TEST_EMPTY"] = ""
	f.want["GITHUB_TOKEN"] = f.env["GITHUB_TOKEN"]
	if mode.dynamicUser {
		// su - clears these before the private file is read. I5 applies to
		// names defined in that shell, not names lost at the login boundary.
		f.want["PRIVATE_TEST_KEEP"] = "private-fallback"
		f.want["PRIVATE_TEST_EMPTY"] = "nonempty-private-fallback"
		delete(f.want, "GITHUB_TOKEN") // argv-safe restoration after su is out of scope.
	}
	f.env["PRIVATE_TEST_ROOT"] = f.root
	f.env["PATH"] = filepath.Join(f.root, "bin") + ":/usr/bin:/bin"
	f.env["HOME"] = filepath.Join(f.root, "pod/home/gcagent")
	if mode.dynamicUser {
		f.want["HOME"] = filepath.Join(f.root, "pod/home/private-agent")
	} else {
		f.want["HOME"] = f.env["HOME"]
	}
	f.write(t, "bin/private-contract-probe", `#!/bin/sh
/usr/bin/env -0 > "$PRIVATE_TEST_ROOT/$1.env"
if [ "$1" = pre ]; then pwd > "$PRIVATE_TEST_ROOT/pre.cwd"; fi
`)
	f.write(t, "bin/setup-contract-probe", `#!/bin/sh
exec private-contract-probe "setup-$1"
`)
	f.write(t, "bin/bd", "#!/bin/sh\nexec private-contract-probe bd-init\n")
	f.write(t, "bin/tmux", `#!/usr/bin/python3
import os, pathlib, subprocess, sys
root = pathlib.Path(os.environ["PRIVATE_TEST_ROOT"])
saved = root / "tmux.env"
operation = sys.argv[1]
if operation in ("has-session", "pipe-pane"):
    sys.exit(0)
if operation == "new-session":
    saved.write_bytes(b"\0".join(os.fsencode(k + "=" + v) for k, v in os.environ.items()) + b"\0")
values = dict(os.fsdecode(item).split("=", 1) for item in saved.read_bytes().split(b"\0") if item)
if operation == "show-environment":
    key = sys.argv[-1]
    print(key + "=" + values[key] if key in values else "-" + key)
    sys.exit(0)
if os.environ.get("PRIVATE_TEST_FAIL_LAUNCH") == "yes":
    sys.exit(17)
sys.exit(subprocess.run(["/bin/sh", "-c", sys.argv[-1]], env=values).returncode)
`)
	for _, command := range []string{"git", "cp", "chown", "useradd"} {
		f.write(t, "bin/"+command, "#!/bin/sh\nexit 0\n")
	}
	f.write(t, "bin/su", `#!/bin/sh
[ "$1" = - ] && [ "$3" = -c ] || exit 76
exec env -i PATH="$PATH" HOME="$PRIVATE_TEST_ROOT/pod/home/$2" \
    PRIVATE_TEST_ROOT="$PRIVATE_TEST_ROOT" \
    PRIVATE_TEST_FAIL_LAUNCH="${PRIVATE_TEST_FAIL_LAUNCH:-}" \
    PRIVATE_TEST_DELIVER_AT_GATE="${PRIVATE_TEST_DELIVER_AT_GATE:-}" /bin/sh -c "$4"
`)
	f.write(t, "delivery.stdin", f.mapText(f.delivery.stdin, 0))
	f.write(t, "delivery.sh", "#!/bin/sh\nexec "+f.shellCommand(f.delivery.cmd)+" < "+f.quote(filepath.Join(f.root, "delivery.stdin"))+"\n")
	var openGates strings.Builder
	for _, gate := range f.gates {
		fmt.Fprintf(&openGates, "mkdir -p %s && touch %s\n", f.quote(filepath.Dir(f.mapText(gate, 0))), f.quote(f.mapText(gate, 0)))
	}
	f.write(t, "bin/sleep", `#!/bin/sh
[ "$1" != infinity ] || exit 0
[ "${PRIVATE_TEST_DELIVER_AT_GATE:-}" = yes ] || exit 73
[ ! -f "$PRIVATE_TEST_ROOT/pre.env" ] || exit 74
touch "$PRIVATE_TEST_ROOT/gate-observed"
/bin/sh "$PRIVATE_TEST_ROOT/delivery.sh" || exit 75
`+openGates.String())
	return f
}

func (f *privateShell4b) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
}

func (f *privateShell4b) quote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

func (f *privateShell4b) shellCommand(argv []string) string {
	parts := make([]string, len(argv))
	for i, arg := range argv {
		parts[i] = f.quote(f.mapText(arg, 0))
	}
	return strings.Join(parts, " ")
}

func (f *privateShell4b) mapText(text string, depth int) string {
	// Map paths inside encoded scripts too; file names and payload encoding
	// remain the implementation's choice. Synthetic values contain no paths
	// in this table, so their byte-for-byte assertions are unaffected.
	if depth < 2 {
		encoded := regexp.MustCompile(`[A-Za-z0-9+/]{12,}={0,2}`)
		text = encoded.ReplaceAllStringFunc(text, func(word string) string {
			body, err := base64.StdEncoding.DecodeString(word)
			if err != nil || !utf8.Valid(body) {
				return word
			}
			mapped := f.mapText(string(body), depth+1)
			if mapped == string(body) {
				return word
			}
			return base64.StdEncoding.EncodeToString([]byte(mapped))
		})
	}
	// Do all replacements in one pass: t.TempDir itself is usually under
	// /tmp, and must never be remapped a second time.
	var pairs []string
	for _, prefix := range []string{"/workspace", "/tmp", "/home", "/etc", "/run", "/var", "/root"} {
		pairs = append(pairs, prefix, filepath.Join(f.root, "pod", strings.TrimPrefix(prefix, "/")))
	}
	return strings.NewReplacer(pairs...).Replace(text)
}

func (f *privateShell4b) run(t *testing.T, argv []string, stdin string, env map[string]string) error {
	t.Helper()
	_, err := f.runCapture(t, argv, stdin, env)
	return err
}

func (f *privateShell4b) runCapture(t *testing.T, argv []string, stdin string, env map[string]string) (string, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ExecRaceTimeout)
	defer cancel()
	args := make([]string, len(argv))
	for i, arg := range argv {
		args[i] = f.mapText(arg, 0)
	}
	// exec resolves a bare name against the test process's PATH, not cmd.Env:
	// find it on the fixture's PATH so a bare `tmux` (GetMeta, Relaunch) runs
	// the fixture's double and never a host tmux.
	name := args[0]
	if !strings.Contains(name, "/") {
		for _, dir := range filepath.SplitList(env["PATH"]) {
			candidate := filepath.Join(dir, name)
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				name = candidate
				break
			}
		}
	}
	cmd := exec.CommandContext(ctx, name, args[1:]...)
	cmd.Dir = filepath.Join(f.root, "pod/workspace")
	for key, value := range env {
		// Harness paths already name t.TempDir; Pod paths need projection.
		if !strings.HasPrefix(value, f.root) {
			value = f.mapText(value, 0)
		}
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Stdin = strings.NewReader(f.mapText(stdin, 0))
	output, err := cmd.CombinedOutput()
	if len(output) != 0 {
		t.Logf("generated shell output (synthetic fixture only): %s", output)
	}
	return string(output), err
}

func (f *privateShell4b) runDelivery(t *testing.T) {
	t.Helper()
	if err := f.run(t, f.delivery.cmd, f.delivery.stdin, f.env); err != nil {
		t.Fatalf("generated private stdin delivery: %v", err)
	}
}

func (f *privateShell4b) releaseGates(t *testing.T) {
	t.Helper()
	for _, gate := range f.gates {
		path := f.mapText(gate, 0)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (f *privateShell4b) privateFiles(t *testing.T) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(filepath.Join(f.root, "pod"), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := os.ReadFile(path)
		if err == nil && hasPrivatePayload4b(string(body)) {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func (f *privateShell4b) assertEnvironment(t *testing.T, consumer string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Join(f.root, consumer+".env"))
	if err != nil {
		t.Fatalf("%s did not observe an environment: %v", consumer, err)
	}
	got := map[string]string{}
	for _, entry := range strings.Split(string(body), "\x00") {
		if key, value, ok := strings.Cut(entry, "="); ok {
			got[key] = value
		}
	}
	for key, want := range f.want {
		if value, ok := got[key]; !ok || value != want {
			t.Errorf("%s did not receive the exact expected value for %s", consumer, key)
		}
	}
}
