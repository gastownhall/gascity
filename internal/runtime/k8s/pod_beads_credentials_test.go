package k8s

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

const (
	podInitControllerUser = "controller-user-sentinel-5fo9szpf"
	podInitUser           = "pod-user-sentinel-5fo9szpf"
	podInitPassword       = "password-sentinel-5fo9szpf"
	podInitCommand        = "credential-command-sentinel-5fo9szpf"
	podInitToken          = "token-sentinel-5fo9szpf"
)

// Full command at 20dfdcfb68ef, for /workspace/init-fixture, prefix demo,
// and the managed service endpoint. This pins both metadata patch paths too.
const podInitUnconfiguredCommand = `WD=$(echo 'L3dvcmtzcGFjZS9pbml0LWZpeHR1cmU=' | base64 -d) && cd "$WD" && PATCH=$(echo 'eyJkb2x0X3NlcnZlcl9ob3N0IjoiZG9sdC5nYy5zdmMuY2x1c3Rlci5sb2NhbCIsImRvbHRfc2VydmVyX3BvcnQiOjMzMDd9' | base64 -d) && if [ -f .beads/metadata.json ]; then python3 -c "import json,sys; m=json.load(open('.beads/metadata.json')); p=json.loads(sys.argv[1]); m.update(p); m.pop('project_id', None); json.dump(m,open('.beads/metadata.json','w'),indent=2)" "$PATCH" 2>/dev/null || printf '%s' "$PATCH" | python3 -c "import json,sys; m=json.load(open('.beads/metadata.json')); p=json.loads(sys.stdin.read()); m.update(p); m.pop('project_id', None); json.dump(m,open('.beads/metadata.json','w'),indent=2)"; else PREFIX=$(echo 'ZGVtbw==' | base64 -d) && DOLT_HOST=$(echo 'ZG9sdC5nYy5zdmMuY2x1c3Rlci5sb2NhbA==' | base64 -d) && DOLT_PORT=$(echo 'MzMwNw==' | base64 -d) && yes | BEADS_DIR="$WD/.beads" bd init --server --server-host "$DOLT_HOST" --server-port "$DOLT_PORT" -p "$PREFIX" --skip-hooks --skip-agents; fi`

func podInitCredentialConfig() runtime.Config {
	return runtime.Config{Env: map[string]string{
		"GC_DOLT_HOST":    podManagedDoltHost,
		"GC_DOLT_PORT":    podManagedDoltPort,
		"GC_BEADS_PREFIX": "demo",
	}}
}

// Capture the real command at the existing ops boundary; the fake records it,
// and never supplies an alternative spelling of the authentication decision.
func capturedPodInitCommand(t *testing.T, cfg runtime.Config, workDir string) string {
	t.Helper()
	fake := newFakeK8sOps()
	if err := initBeadsInPod(context.Background(), fake, "init-fixture", cfg, workDir, podManagedDoltHost, podManagedDoltPort); err != nil {
		t.Fatal("initBeadsInPod could not construct the fixture command")
	}
	if len(fake.calls) != 1 {
		t.Fatal("expected exactly one pod exec")
	}
	call := fake.calls[0]
	if call.method != "execInPod" || len(call.cmd) != 3 || call.cmd[0] != "sh" || call.cmd[1] != "-c" {
		t.Fatal("expected the existing sh -c pod exec boundary")
	}
	return call.cmd[2]
}

func TestInitBeadsInPodPreservesUnconfiguredUserCommand(t *testing.T) {
	for _, tc := range []struct {
		name string
		user string
		set  bool
	}{
		{name: "row1_absent"},
		{name: "row2_empty", set: true},
		{name: "row3_whitespace", user: " \t\n\r ", set: true},
		{name: "row4_root", user: "root", set: true},
		{name: "row4_padded_root", user: " \troot\n ", set: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, commandSet := range []bool{false, true} {
				name := "command_absent"
				if commandSet {
					name = "command_set"
				}
				t.Run(name, func(t *testing.T) {
					cfg := podInitCredentialConfig()
					if tc.set {
						cfg.Env["GC_DOLT_USER"] = tc.user
					}
					if commandSet {
						cfg.Env["BEADS_DOLT_CREDENTIAL_COMMAND"] = podInitCommand
					}
					got := capturedPodInitCommand(t, cfg, "/workspace/init-fixture")
					if got != podInitUnconfiguredCommand {
						t.Error("unconfigured/root controller command changed from the full pinned baseline")
					}
				})
			}
		})
	}
}

func TestInitBeadsInPodCustomUserCommandUsesVariableNames(t *testing.T) {
	cfg := podInitCredentialConfig()
	for key, value := range map[string]string{
		"GC_DOLT_USER": podInitControllerUser, "BEADS_DOLT_SERVER_USER": podInitControllerUser,
		"GC_DOLT_PASSWORD": podInitPassword, "BEADS_DOLT_PASSWORD": podInitPassword,
		"GC_DOLT_CRED_CMD": podInitCommand, "BEADS_DOLT_CREDENTIAL_COMMAND": podInitCommand,
		"PRIVATE_TOKEN": podInitToken,
	} {
		cfg.Env[key] = value
	}
	command := capturedPodInitCommand(t, cfg, "/workspace/init-fixture")
	t.Run("guard_names", func(t *testing.T) {
		for _, name := range []string{"BEADS_DOLT_CREDENTIAL_COMMAND", "GC_DOLT_USER"} {
			if !strings.Contains(command, name) {
				t.Errorf("custom-user command does not name %s", name)
			}
		}
	})
	t.Run("H", func(t *testing.T) {
		assertPodInitHygiene(t, command, true)
	})
}

// One real POSIX-shell boundary proof. A checks argv, E checks environment
// equality/presence flags, and H checks private values without logging them.
// The existing runScriptCommand owns the subprocess; the bd stub only records.
func TestInitBeadsInPodUserCredentialCommandExecution(t *testing.T) {
	for _, tc := range []struct {
		name              string
		controllerUser    string
		podUser           string
		podUserSet        bool
		command           string
		commandSet        bool
		controllerCommand bool
		wantFlag          bool
		refuse            bool
	}{
		{name: "row1_absent"},
		{name: "row2_empty", podUserSet: true},
		{name: "row3_whitespace", controllerUser: " \t\n ", podUser: " \t\n ", podUserSet: true},
		{name: "row4_root", controllerUser: "root", podUser: "root", podUserSet: true},
		{name: "row5_command_absent", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, wantFlag: true},
		{name: "row5_command_empty", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, commandSet: true, wantFlag: true},
		{name: "row5_pod_command_absent_controller_command_set", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, controllerCommand: true, wantFlag: true},
		{name: "row5_case_sensitive_Root", controllerUser: "Root", podUser: "Root", podUserSet: true, wantFlag: true},
		{name: "row5_padded_nonblank", controllerUser: podInitControllerUser, podUser: " " + podInitUser + " ", podUserSet: true, wantFlag: true},
		{name: "row5_literal_shell_characters", controllerUser: podInitControllerUser, podUser: podInitUser + " ' \" $UNSET * ;", podUserSet: true, wantFlag: true},
		{name: "row5b_pod_user_absent", controllerUser: podInitControllerUser},
		{name: "row5b_pod_user_empty", controllerUser: podInitControllerUser, podUserSet: true},
		{name: "row5b_pod_user_whitespace", controllerUser: podInitControllerUser, podUser: " \t\n\r ", podUserSet: true},
		{name: "row5b_pod_user_root", controllerUser: podInitControllerUser, podUser: "root", podUserSet: true},
		{name: "row5b_pod_user_padded_root", controllerUser: podInitControllerUser, podUser: " \troot\n ", podUserSet: true},
		{name: "row6_credential_command", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, command: podInitCommand, commandSet: true},
		{name: "row6_whitespace_command", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, command: " \t\n ", commandSet: true},
		{name: "row7_no_user_credential_command", command: podInitCommand, commandSet: true},
		{name: "row5_bd_refused", controllerUser: podInitControllerUser, podUser: podInitUser, podUserSet: true, wantFlag: true, refuse: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			bin := filepath.Join(root, "bin")
			workspace := filepath.Join(root, "workspace")
			for _, dir := range []string{bin, workspace} {
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(bin, "bd"), []byte(podInitRecordingBD), 0o700); err != nil {
				t.Fatal(err)
			}
			cfg := podInitCredentialConfig()
			if tc.controllerUser != "" {
				cfg.Env["GC_DOLT_USER"] = tc.controllerUser
			}
			if tc.controllerCommand {
				cfg.Env["BEADS_DOLT_CREDENTIAL_COMMAND"] = podInitCommand
			}
			script := capturedPodInitCommand(t, cfg, workspace)
			record := filepath.Join(root, "bd")
			userSet, commandSet, exitCode := "", "", "0"
			if tc.podUserSet {
				userSet = "x"
			}
			if tc.commandSet {
				commandSet = "x"
			}
			if tc.refuse {
				exitCode = "73"
			}
			// Deliberately no os.Environ: a host's command/user cannot affect
			// the rows. Raw GC_DOLT_CRED_CMD differs from the inherited bd
			// command and must never be consulted or rewritten here.
			env := []string{
				"PATH=" + bin + ":/usr/bin:/bin", "LC_ALL=C",
				"INIT_RECORD=" + record, "INIT_EXIT=" + exitCode,
				"INIT_EXPECT_USER=" + tc.podUser, "INIT_EXPECT_USER_SET=" + userSet,
				"INIT_EXPECT_COMMAND=" + tc.command, "INIT_EXPECT_COMMAND_SET=" + commandSet,
				"INIT_EXPECT_PASSWORD=" + podInitPassword,
				"INIT_EXPECT_RAW_COMMAND=" + podInitCommand,
				"INIT_EXPECT_BEADS_DIR=" + filepath.Join(workspace, ".beads"),
				"INIT_EXPECT_SERVER_USER=env-only-other-user",
				"GC_DOLT_PASSWORD=" + podInitPassword, "BEADS_DOLT_PASSWORD=" + podInitPassword,
				"BEADS_DOLT_SERVER_USER=env-only-other-user",
				"GC_DOLT_CRED_CMD=" + podInitCommand, "PRIVATE_TOKEN=" + podInitToken,
			}
			if tc.podUserSet {
				env = append(env, "GC_DOLT_USER="+tc.podUser)
			}
			if tc.commandSet {
				env = append(env, "BEADS_DOLT_CREDENTIAL_COMMAND="+tc.command)
			}
			out, runErr := runScriptCommand(env, nil, "/bin/sh", "-c", script)
			t.Run("init_status", func(t *testing.T) {
				if tc.refuse {
					status, ok := runErr.(interface{ ExitCode() int })
					if !ok || status.ExitCode() != 73 {
						t.Error("bd refusal was lost or changed instead of propagated")
					}
				} else if runErr != nil {
					t.Error("pod init did not proceed")
				}
			})
			argv, argvErr := os.ReadFile(record + ".argv")
			equality, equalityErr := os.ReadFile(record + ".env")
			calls, callsErr := os.ReadFile(record + ".calls")
			t.Run("A", func(t *testing.T) {
				if callsErr != nil || string(calls) != "call\n" {
					t.Error("expected one bd init, without a retry or identity fallback")
				}
				if argvErr != nil {
					t.Fatal("bd argv record missing")
				}
				got := strings.Split(strings.TrimSuffix(string(argv), "\x00"), "\x00")
				var rest []string
				flags := 0
				for i := 0; i < len(got); i++ {
					if got[i] != "--server-user" {
						rest = append(rest, got[i])
						continue
					}
					flags++
					i++
					if i >= len(got) || got[i] != tc.podUser {
						t.Error("server-user flag did not carry the exact pod user as one argument")
					}
				}
				wantFlags := 0
				if tc.wantFlag {
					wantFlags = 1
				}
				if flags != wantFlags {
					t.Errorf("server-user flag count = %d, want %d", flags, wantFlags)
				}
				want := []string{"init", "--server", "--server-host", podManagedDoltHost, "--server-port", podManagedDoltPort, "-p", "demo", "--skip-hooks", "--skip-agents"}
				if !reflect.DeepEqual(rest, want) {
					t.Error("remaining init argv differs from today's argv")
				}
			})
			t.Run("E", func(t *testing.T) {
				const want = "command=1\nuser=1\npassword=1\nserver_user=1\nraw_command=1\nbeads_dir=1\n"
				if equalityErr != nil || string(equality) != want {
					t.Error("bd child environment equality/presence flags changed")
				}
			})
			t.Run("H", func(t *testing.T) {
				assertPodInitHygiene(t, script, true)
				assertPodInitHygiene(t, string(out), true)
				assertPodInitHygiene(t, string(argv), !tc.wantFlag)
				assertPodInitHygiene(t, string(equality), true)
			})
		})
	}
}

func assertPodInitHygiene(t *testing.T, surface string, forbidUser bool) {
	t.Helper()
	values := []string{podInitPassword, podInitCommand, podInitToken}
	if forbidUser {
		values = append(values, podInitUser)
	}
	values = append(values, podInitControllerUser)
	for _, value := range values {
		if strings.Contains(surface, value) || strings.Contains(surface, base64.StdEncoding.EncodeToString([]byte(value))) {
			t.Error("private sentinel occurred in a forbidden observation surface")
		}
	}
}

// The recorder has no authentication-selection logic. Only equality flags,
// NUL-separated argv, and an invocation marker leave this child.
const podInitRecordingBD = `#!/bin/sh
printf 'call\n' >> "$INIT_RECORD.calls"
printf '%s\000' "$@" >> "$INIT_RECORD.argv"
{
  if [ "${BEADS_DOLT_CREDENTIAL_COMMAND+x}" = "$INIT_EXPECT_COMMAND_SET" ] &&
     [ "${BEADS_DOLT_CREDENTIAL_COMMAND-}" = "$INIT_EXPECT_COMMAND" ]; then
    printf 'command=1\n'
  else printf 'command=0\n'; fi
  if [ "${GC_DOLT_USER+x}" = "$INIT_EXPECT_USER_SET" ] &&
     [ "${GC_DOLT_USER-}" = "$INIT_EXPECT_USER" ]; then
    printf 'user=1\n'
  else printf 'user=0\n'; fi
  if [ "${BEADS_DOLT_PASSWORD-}" = "$INIT_EXPECT_PASSWORD" ] &&
     [ "${GC_DOLT_PASSWORD-}" = "$INIT_EXPECT_PASSWORD" ]; then
    printf 'password=1\n'
  else printf 'password=0\n'; fi
  if [ "${BEADS_DOLT_SERVER_USER-}" = "$INIT_EXPECT_SERVER_USER" ]; then
    printf 'server_user=1\n'
  else printf 'server_user=0\n'; fi
  if [ "${GC_DOLT_CRED_CMD-}" = "$INIT_EXPECT_RAW_COMMAND" ]; then
    printf 'raw_command=1\n'
  else printf 'raw_command=0\n'; fi
  if [ "${BEADS_DIR-}" = "$INIT_EXPECT_BEADS_DIR" ]; then
    printf 'beads_dir=1\n'
  else printf 'beads_dir=0\n'; fi
} >> "$INIT_RECORD.env"
exit "$INIT_EXIT"
`
