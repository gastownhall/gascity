//go:build integration && !windows

package k8s

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"

	execerr "k8s.io/client-go/util/exec"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/testutil"
)

// These tests execute the actual emitted shell, with container paths mapped
// into t.TempDir and only user/tool boundaries replaced. No Kubernetes, real
// tmux server, credentials, host home, or user-management command is involved.
func TestPrivateEnvLauncherSemantics(t *testing.T) {
	for _, tc := range []struct {
		name           string
		dynamicUser    bool
		failLaunch     bool
		corruptPayload bool
	}{
		{name: "image-user"},
		{name: "image-user-launch-fails", failLaunch: true},
		{name: "dynamic-user", dynamicUser: true},
		{name: "dynamic-user-launch-fails", dynamicUser: true, failLaunch: true},
		// The import's own failure exit (a value that does not decode) must
		// still remove the staged file and its directory.
		{name: "image-user-import-fails", failLaunch: true, corruptPayload: true},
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
					if owner, ok := info.Sys().(*syscall.Stat_t); !ok || owner.Uid != uint32(os.Geteuid()) {
						t.Error("private payload is not owned by the process user")
					}
				}
			}
			if tc.corruptPayload {
				for _, file := range files {
					if err := os.WriteFile(file, []byte("PRIVATE_TEST_CORRUPT=@@@not-base64@@@\n.\n"), 0o600); err != nil {
						t.Fatal(err)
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
			if !tc.corruptPayload {
				f.assertEnvironment(t, "pre")
				f.assertEnvironment(t, "tmux")
				if !tc.failLaunch {
					f.assertEnvironment(t, "agent")
				}
			}
			for _, file := range files {
				if _, err := os.Stat(file); !os.IsNotExist(err) {
					t.Error("launcher did not remove the private file after reading it")
				}
				if _, err := os.Stat(filepath.Dir(file)); !os.IsNotExist(err) {
					t.Error("launcher did not remove the private directory after reading it")
				}
			}
			if _, err := os.Stat(filepath.Join(f.root, "executed")); !os.IsNotExist(err) {
				t.Error("private value was executed as shell source")
			}
		})
	}
}

// tmux owns two distinct maps. A new pane inherits the server's global map
// overlaid by the session map, while show-environment -t reads only the latter.
const privateTmuxDouble4b = `#!/usr/bin/env python3
import os, pathlib, subprocess, sys
root = pathlib.Path(os.environ["PRIVATE_TEST_ROOT"])
global_file, session_file = root / "tmux.env", root / "tmux-session.env"
def read(file):
    return dict(os.fsdecode(item).split("=", 1) for item in file.read_bytes().split(b"\0") if item) if file.exists() else {}
def write(file, values):
    file.write_bytes(b"\0".join(os.fsencode(k+"="+v) for k,v in values.items())+b"\0")
op = sys.argv[1]
if op == "has-session": sys.exit(0 if global_file.exists() else 1)
if op == "pipe-pane": sys.exit(0)
if op == "display-message":
    print("0")
    sys.exit(0)
if op == "new-session":
    write(global_file, dict(os.environ))
    write(session_file, {})
if op == "set-environment":
    file = global_file if "-g" in sys.argv else session_file
    values = read(file)
    if "-u" in sys.argv: values.pop(sys.argv[-1], None)
    else: values[sys.argv[-2]] = sys.argv[-1]
    write(file, values)
    sys.exit(0)
if op == "show-environment":
    values = read(global_file if "-g" in sys.argv else session_file)
    key = sys.argv[-1]
    if key not in values:
        print("unknown variable: "+key, file=sys.stderr)
        sys.exit(1)
    print(key+"="+values[key])
    sys.exit(0)
if op not in ("new-session", "respawn-pane"): sys.exit(83)
if os.environ.get("PRIVATE_TEST_FAIL_LAUNCH") == "yes": sys.exit(17)
values = read(global_file)
values.update(read(session_file))
sys.exit(subprocess.run(["/bin/sh", "-c", sys.argv[-1]], env=values).returncode)
`

func TestPrivateEnvIsReadBeforePreStartAndAfterTheGate(t *testing.T) {
	for _, mode := range privateLaunchModes4b() {
		t.Run(mode.name, func(t *testing.T) {
			f := newPrivateShell4b(t, mode)
			if len(f.gates) == 0 {
				t.Fatal("generated entrypoint has no launch gate")
			}
			f.runDelivery(t)
			files := f.privateFiles(t)
			if len(files) != 1 {
				t.Fatalf("private files = %d, want one", len(files))
			}
			file := strings.Replace(files[0], filepath.Join(f.root, "pod"), "", 1)
			text := strings.Join(f.launch, " ")
			read := regexp.MustCompile(`<\s*["']?` + regexp.QuoteMeta(file)).FindStringIndex(text)
			if read == nil {
				t.Fatal("launcher does not read the delivered private file")
			}
			for _, gate := range f.gates {
				if at := strings.Index(text, gate); at < 0 || at > read[0] {
					t.Error("private read must follow all existing launch gates")
				}
			}
			f.releaseGates(t)
			if err := f.run(t, f.launch, "", f.env); err != nil {
				t.Fatalf("generated entrypoint: %v", err)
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
		if call.method != "execInPod" {
			continue
		}
		consumer := privateConsumer4b(call)
		if consumer == "initial" || consumer == "credential-free" {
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
	for _, name := range []string{"verifier", "setup-first", "setup-second", "setup-script"} {
		if !seen[name] {
			t.Errorf("Start did not exercise %s", name)
		}
	}
	metadata, err := os.ReadFile(filepath.Join(f.root, "pod/workspace/.beads/metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(metadata, &got); err != nil {
		t.Fatal(err)
	}
	if got["dolt_database"] != "ledger-db-4b" || got["project_id"] != "project-4b" || got["dolt_server_host"] != f.provider.managedServiceHost {
		t.Error("hosted verifier changed canonical identity or missed the endpoint patch")
	}
}

func TestPrivateEnvGlobalTokenAndRespawn(t *testing.T) {
	f := newPrivateShell4b(t, privateLaunchMode4b{prebaked: true})
	f.runDelivery(t)
	f.releaseGates(t)
	if err := f.run(t, f.launch, "", f.env); err != nil {
		t.Fatalf("first launch: %v", err)
	}
	global := f.readEnvironment(t, "tmux")
	mintHash := sha256.Sum256([]byte(f.want["GC_INSTANCE_TOKEN"]))
	if sha256.Sum256([]byte(global["GC_INSTANCE_TOKEN"])) != mintHash {
		t.Fatal("tmux global token digest differs from the mint")
	}
	f.provider.ops = &privateReadbackOps4b{privateOps4b: f.ops, fixture: f, t: t}
	// The token is delivered to tmux's global environment only, and the
	// provider's identity read answers it from there. The digest is compared;
	// the value is never printed.
	got, err := f.provider.GetMeta("private-session", "GC_INSTANCE_TOKEN")
	if err != nil {
		t.Fatalf("provider identity read of the delivered token: %v", err)
	}
	if sha256.Sum256([]byte(got)) != mintHash {
		t.Fatal("provider identity read digest differs from the mint")
	}
	// Session state must be observed separately; a double that aliases
	// global and session state would falsely pass the old readback claim.
	if err := f.provider.SetMeta("private-session", "SESSION_TEST_KEY", "session-value"); err != nil {
		t.Fatal(err)
	}
	if got, err := f.provider.GetMeta("private-session", "SESSION_TEST_KEY"); err != nil || got != "session-value" {
		t.Fatal("GetMeta must read an explicitly set session value")
	}
	if err := os.Remove(filepath.Join(f.root, "agent.env")); err != nil {
		t.Fatal(err)
	}
	cfg := f.cfg
	cfg.Env = maps.Clone(cfg.Env)
	cfg.Env["GC_INSTANCE_TOKEN"] = "different-mint-not-adopted-in-this-slice"
	if err := f.provider.Relaunch(privateContext4b(t), "private-session", cfg); err != nil {
		t.Fatalf("respawn: %v", err)
	}
	if sha256.Sum256([]byte(f.readEnvironment(t, "agent")["GC_INSTANCE_TOKEN"])) != mintHash {
		t.Fatal("respawn did not inherit the original tmux global token")
	}
}

type privateReadbackOps4b struct {
	*privateOps4b
	fixture *privateShell4b
	t       *testing.T
}

// execInPod reports a failed run the way realK8sOps.execInPod does: the exec's
// trimmed output text wrapped around an exit-status error, with empty stdout.
func (o *privateReadbackOps4b) execInPod(_ context.Context, pod, _ string, argv []string, stdin io.Reader) (string, error) {
	var body []byte
	if stdin != nil {
		var err error
		body, err = io.ReadAll(stdin)
		if err != nil {
			return "", err
		}
	}
	out, err := o.fixture.runCapture(o.t, argv, string(body), o.fixture.env)
	if err == nil {
		return out, nil
	}
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return "", fmt.Errorf("exec in pod %s: %s: %w", pod, strings.TrimSpace(out), execerr.CodeExitError{Err: err, Code: exited.ExitCode()})
	}
	return "", fmt.Errorf("exec in pod %s: %w", pod, err)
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
	return recordPrivateShell4b(t, mode, true)
}

func recordPrivateShell4b(t *testing.T, mode privateLaunchMode4b, requireDelivery bool) *privateShell4b {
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
	configurePrivateProvider4b(p, mode)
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
	if requireDelivery && len(f.delivery.cmd) == 0 {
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
	if mode.dynamicUser {
		f.env["PRIVATE_TEST_DYNAMIC_USER"] = "yes"
	}
	f.env["PATH"] = filepath.Join(f.root, "bin") + ":/usr/bin:/bin"
	f.env["HOME"] = filepath.Join(f.root, "pod/home/gcagent")
	if mode.dynamicUser {
		f.want["HOME"] = filepath.Join(f.root, "pod/home/private-agent")
	} else {
		f.want["HOME"] = f.env["HOME"]
	}
	f.write(t, "bin/private-contract-probe", `#!/usr/bin/env python3
import os, pathlib, sys
root = pathlib.Path(os.environ["PRIVATE_TEST_ROOT"])
(root / (sys.argv[1] + ".env")).write_bytes(b"\0".join(os.fsencode(k+"="+v) for k,v in os.environ.items())+b"\0")
if sys.argv[1] == "pre": (root / "pre.cwd").write_text(os.getcwd()+"\n")
`)
	f.write(t, "bin/setup-contract-probe", `#!/bin/sh
exec private-contract-probe "setup-$1"
`)
	f.write(t, "bin/bd", `#!/bin/sh
[ "$BEADS_DOLT_PASSWORD" = PRIVATE_4B_DOLT_PASS_x96 ] || exit 81
[ "$1 $2 $3" = "config get issue_prefix" ] || exit 82
private-contract-probe verifier
printf '%s\n' ga
`)
	f.write(t, "bin/tmux", privateTmuxDouble4b)

	for _, command := range []string{"git", "cp", "useradd"} {
		f.write(t, "bin/"+command, "#!/bin/sh\nexit 0\n")
	}
	f.write(t, "bin/chown", "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$PRIVATE_TEST_ROOT/chown.args\"\n")
	f.write(t, "bin/mkdir", `#!/bin/sh
for arg do
    if [ "$arg" = "$PRIVATE_TEST_ROOT/pod/workspace/rigs/task" ] &&
       { [ "${PRIVATE_TEST_DYNAMIC_USER:-}" != yes ] || [ "${PRIVATE_TEST_INSIDE_SU:-}" = yes ]; }; then
        [ "$GC_INSTANCE_TOKEN" = PRIVATE_4B_INSTANCE_x91 ] || exit 84
    fi
done
exec /bin/mkdir "$@"
`)
	f.write(t, "bin/su", `#!/bin/sh
[ "$1" = - ] && [ "$3" = -c ] || exit 76
exec env -i PATH="$PATH" HOME="$PRIVATE_TEST_ROOT/pod/home/$2" \
    PRIVATE_TEST_ROOT="$PRIVATE_TEST_ROOT" \
    PRIVATE_TEST_DYNAMIC_USER=yes PRIVATE_TEST_INSIDE_SU=yes \
    PRIVATE_TEST_FAIL_LAUNCH="${PRIVATE_TEST_FAIL_LAUNCH:-}" \
    /bin/sh -c "$4"
`)
	f.write(t, "bin/sleep", "#!/bin/sh\n[ \"$1\" = infinity ] || exit 73\n")
	// Real canonical files: the emitted verifier must keep its current
	// identity, prefix and endpoint-patch semantics, with a credentialed bd.
	beads := filepath.Join(f.root, "pod/workspace/.beads")
	if err := os.MkdirAll(beads, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"config.yaml":   "issue-prefix: ga\n",
		"identity.toml": "[project]\nid = \"project-4b\"\n",
		"metadata.json": `{"backend":"dolt","dolt_database":"ledger-db-4b","project_id":"project-4b"}`,
	} {
		if err := os.WriteFile(filepath.Join(beads, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return f
}

func (f *privateShell4b) write(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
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
		if strings.HasPrefix(arg, f.root) {
			args[i] = arg
		} else {
			args[i] = f.mapText(arg, 0)
		}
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
	got := f.readEnvironment(t, consumer)
	for key, want := range f.want {
		if value, ok := got[key]; !ok || value != want {
			t.Errorf("%s did not receive the exact expected value for %s", consumer, key)
		}
	}
}

func (f *privateShell4b) readEnvironment(t *testing.T, consumer string) map[string]string {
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
	return got
}

func TestHostedVerifierReadsPrivateStdin(t *testing.T) {
	f := recordPrivateShell4b(t, privateLaunchMode4b{prebaked: true}, false)
	// kubectl exec inherits only public Pod env once the projection is
	// repaired. Do not let today's literal leak mask a missing stdin adapter.
	for name := range privateValues4b() {
		delete(f.env, name)
	}
	for _, call := range f.calls {
		if privateConsumer4b(call) != "verifier" {
			continue
		}
		if err := f.run(t, call.cmd, call.stdin, f.env); err != nil {
			t.Fatalf("emitted verifier could not authenticate bd from its own private stdin: %v", err)
		}
		assertOnePrivateCopy4b(t, call.stdin)
		f.assertEnvironment(t, "verifier")
		if files := f.privateFiles(t); len(files) != 0 {
			t.Error("verifier left private material on disk")
		}
		return
	}
	t.Fatal("hosted Start emitted no verifier")
}

func TestPrivateTmuxDoubleSeparatesGlobalAndSession(t *testing.T) {
	f := &privateShell4b{root: t.TempDir()}
	if err := os.MkdirAll(filepath.Join(f.root, "pod/workspace"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.env = map[string]string{"PRIVATE_TEST_ROOT": f.root, "PATH": os.Getenv("PATH"), "GC_INSTANCE_TOKEN": "synthetic-global-token"}
	f.write(t, "tmux", privateTmuxDouble4b)
	cmd := filepath.Join(f.root, "tmux")
	if err := f.run(t, []string{cmd, "new-session", "-d", "-s", "main", "true"}, "", f.env); err != nil {
		t.Fatal(err)
	}
	if _, err := f.runCapture(t, []string{cmd, "show-environment", "-t", "main", "GC_INSTANCE_TOKEN"}, "", f.env); err == nil {
		t.Fatal("global token appeared in session state")
	}
	global, err := f.runCapture(t, []string{cmd, "show-environment", "-g", "GC_INSTANCE_TOKEN"}, "", f.env)
	if err != nil || strings.TrimSpace(global) != "GC_INSTANCE_TOKEN=synthetic-global-token" {
		t.Fatal("double lost global state")
	}
	if err := f.run(t, []string{cmd, "set-environment", "-t", "main", "GC_INSTANCE_TOKEN", "synthetic-session-token"}, "", f.env); err != nil {
		t.Fatal(err)
	}
	session, err := f.runCapture(t, []string{cmd, "show-environment", "-t", "main", "GC_INSTANCE_TOKEN"}, "", f.env)
	if err != nil || strings.TrimSpace(session) != "GC_INSTANCE_TOKEN=synthetic-session-token" {
		t.Fatal("double did not preserve independent session state")
	}
	// A miss answers as real tmux does: exit 1 and "unknown variable: KEY", on
	// both the session read and the global read.
	for _, miss := range []struct {
		scope []string
		key   string
	}{
		{[]string{"-t", "main"}, "SYNTHETIC_SESSION_ONLY_MISS"},
		{[]string{"-g"}, "SYNTHETIC_NEVER_SET_KEY"},
	} {
		out, err := f.runCapture(t, append([]string{cmd, "show-environment"}, append(miss.scope, miss.key)...), "", f.env)
		var exited *exec.ExitError
		if !errors.As(err, &exited) || exited.ExitCode() != 1 {
			t.Fatalf("a %v miss did not exit 1: %v", miss.scope, err)
		}
		if !strings.Contains(out, "unknown variable: "+miss.key) {
			t.Fatalf("a %v miss printed %q, want the unknown-variable text", miss.scope, out)
		}
	}
}
