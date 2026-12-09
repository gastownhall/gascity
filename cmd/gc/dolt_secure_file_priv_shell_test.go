//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	bdpack "github.com/gastownhall/gascity/examples/bd"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// These tests pin gc-beads-bd.sh's fallback config writer, the one the script
// uses when no gc helper is configured (GC_BIN unset), to the same
// secure_file_priv contract as gc's own writer (dolt_secure_file_priv_test.go).

// shellForeignOwnerSetup makes the shell harness report a current uid that owns
// no directory, so every real directory reads as another user's: the shell
// twin of looseAncestorBase. Without it the walk would stop at the test temp
// root, which is private to this user.
const shellForeignOwnerSetup = `id() { [ "$*" = -u ] && echo 4294967294; }
managed_dolt_user_private_gid() { :; }`

// shellConfigWriterStatusMarker prefixes the line on which the harness reports
// write_config_yaml's exit status.
const shellConfigWriterStatusMarker = "\nwrite_config_yaml exit status "

// gcBeadsBdPreludeForTest returns the function definitions of the embedded
// gc-beads-bd.sh: the script up to its main section.
func gcBeadsBdPreludeForTest(t *testing.T) string {
	t.Helper()
	data, err := bdpack.PackFS.ReadFile("assets/scripts/gc-beads-bd.sh")
	if err != nil {
		t.Fatalf("read embedded gc-beads-bd.sh: %v", err)
	}
	prelude, _, ok := strings.Cut(string(data), "\n# --- Main ---\n")
	if !ok {
		t.Fatal("embedded gc-beads-bd.sh missing main marker")
	}
	return prelude
}

// runShellConfigWriter runs gc-beads-bd.sh's write_config_yaml with GC_BIN
// unset and returns its output and exit status. setup is shell code that runs
// after the script's functions are defined; tests override functions there.
// The function runs in a subshell under set -e, as the script runs it.
func runShellConfigWriter(t *testing.T, configFile, dataDir, setup string) (string, int) {
	t.Helper()
	harness := gcBeadsBdPreludeForTest(t) + "\n" + setup + "\n" +
		"CONFIG_FILE=" + shellquote.Quote(configFile) + "\n" +
		"DATA_DIR=" + shellquote.Quote(dataDir) + "\n" +
		"DOLT_HOST=127.0.0.1\nDOLT_PORT=3311\nDOLT_LOGLEVEL=warning\n" +
		"set +e\n" +
		"( set -e; write_config_yaml )\n" +
		"status=$?\n" +
		"printf '\\nwrite_config_yaml exit status %s\\n' \"$status\"\n"
	path := filepath.Join(t.TempDir(), "write-config-harness.sh")
	if err := os.WriteFile(path, []byte(harness), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(runShHarness(t, path, "write_config_yaml", sanitizedBaseEnv()))
	i := strings.LastIndex(out, shellConfigWriterStatusMarker)
	if i < 0 {
		t.Fatalf("harness reported no write_config_yaml exit status:\n%s", out)
	}
	status, err := strconv.Atoi(strings.TrimSpace(out[i+len(shellConfigWriterStatusMarker):]))
	if err != nil {
		t.Fatalf("parse write_config_yaml exit status: %v\n%s", err, out)
	}
	return out[:i], status
}

// shellConfigFixture creates the config directory for a config at
// below/city/dolt/dolt-config.yaml and returns the config path.
func shellConfigFixture(t *testing.T, below string) string {
	t.Helper()
	configFile := filepath.Join(below, "city", "dolt", "dolt-config.yaml")
	if err := os.MkdirAll(filepath.Dir(configFile), 0o755); err != nil {
		t.Fatal(err)
	}
	return configFile
}

// wantShellConfigWriterRefusal fails unless the writer refused for ancestor
// and wrote no config.
func wantShellConfigWriterRefusal(t *testing.T, out string, status int, configFile, ancestor string) {
	t.Helper()
	if status == 0 || !strings.Contains(out, "ancestor "+ancestor+" is writable by group or other") {
		t.Fatalf("write_config_yaml exit %d, want a refusal naming ancestor %s:\n%s", status, ancestor, out)
	}
	if _, err := os.Stat(configFile); !os.IsNotExist(err) {
		t.Fatalf("config written despite the refusal (stat err %v)", err)
	}
}

// wantShellConfigWriterConfined fails unless the writer succeeded and
// confined the config to its private dolt-sql-files/files directory.
func wantShellConfigWriterConfined(t *testing.T, out string, status int, configFile string) {
	t.Helper()
	if status != 0 {
		t.Fatalf("write_config_yaml exit %d, want success:\n%s", status, out)
	}
	want := wantManagedDoltSecureFileDir(t, configFile)
	if got, raw := readManagedDoltSecureFilePriv(t, configFile); got != want {
		t.Fatalf("secure_file_priv = %q, want %q:\n%s", got, want, raw)
	}
	assertPrivateManagedDoltDir(t, filepath.Dir(want))
	assertPrivateManagedDoltDir(t, want)
}

// nonPrivateTempDir returns a 0755 temp directory. t.TempDir() makes it
// 0777 less the umask, and a umask-002 host would leave it group-writable,
// a loose ancestor of its own.
func nonPrivateTempDir(t *testing.T) string {
	t.Helper()
	dir := resolvedTempDir(t)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// shellOwnedOnlySetup makes the shell harness report every directory as
// another user's except own, which keeps its real owner (this user); modes and
// groups stay real. The account-database lookup reports privateGID as the
// user's private group, or none when it is negative. It is the shell twin of
// fakeManagedDoltOwners: without it the walk would stop at the private test
// temp roots above own.
func shellOwnedOnlySetup(own string, privateGID int) string {
	lookup := "managed_dolt_user_private_gid() { :; }"
	if privateGID >= 0 {
		lookup = fmt.Sprintf("managed_dolt_user_private_gid() { echo %d; }", privateGID)
	}
	return fmt.Sprintf(`managed_dolt_dir_stat() {
    LC_ALL=C ls -ldn -- "$1" | awk -v path="$1" -v own=%s 'NR == 1 { print $1, (path == own ? $3 : 4294967294), $4 }'
}
%s`, shellquote.Quote(own), lookup)
}

func fileGroupForTest(t *testing.T, path string) int {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("lstat %s exposes no Unix group", path)
	}
	return int(stat.Gid)
}

func TestGcBeadsBdShellConfigWriterRefusesLooseAncestor(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode os.FileMode
	}{
		{name: "group-writable", mode: 0o775},
		{name: "other-writable", mode: 0o777},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shared := filepath.Join(nonPrivateTempDir(t), "shared")
			mkdirMode(t, shared, tc.mode)
			configFile := shellConfigFixture(t, shared)
			out, status := runShellConfigWriter(t, configFile, filepath.Join(shared, "data"), shellForeignOwnerSetup)
			wantShellConfigWriterRefusal(t, out, status, configFile, shared)
		})
	}
}

func TestGcBeadsBdShellConfigWriterAcceptsStickyAncestor(t *testing.T) {
	shared := filepath.Join(nonPrivateTempDir(t), "shared")
	mkdirMode(t, shared, 0o777|os.ModeSticky)
	configFile := shellConfigFixture(t, shared)
	out, status := runShellConfigWriter(t, configFile, filepath.Join(shared, "data"), shellForeignOwnerSetup)
	wantShellConfigWriterConfined(t, out, status, configFile)
}

func TestGcBeadsBdShellConfigWriterAcceptsLooseAncestorBelowPrivateDir(t *testing.T) {
	private := filepath.Join(nonPrivateTempDir(t), "private")
	mkdirMode(t, private, 0o700)
	shared := filepath.Join(private, "shared")
	mkdirMode(t, shared, 0o775|os.ModeSetgid)
	configFile := shellConfigFixture(t, shared)
	dataDir := filepath.Join(shared, "data")

	out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(private, -1))
	wantShellConfigWriterConfined(t, out, status, configFile)

	// Control: the same directory open to other users ends nothing.
	if err := os.Chmod(private, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(configFile); err != nil {
		t.Fatal(err)
	}
	out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(private, -1))
	wantShellConfigWriterRefusal(t, out, status, configFile, shared)
}

// TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor pins the shell
// twin of the user-private-group exception. The directory under test keeps its
// real owner (this user) and group; the account-database lookup reports that
// group, or another one, as the user's private group.
func TestGcBeadsBdShellConfigWriterUserPrivateGroupAncestor(t *testing.T) {
	t.Run("0775 directory", func(t *testing.T) {
		projects := filepath.Join(nonPrivateTempDir(t), "projects")
		mkdirMode(t, projects, 0o775)
		gid := fileGroupForTest(t, projects)
		configFile := shellConfigFixture(t, projects)
		dataDir := filepath.Join(projects, "data")

		out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(projects, gid+1))
		wantShellConfigWriterRefusal(t, out, status, configFile, projects)
		if !strings.Contains(out, fmt.Sprintf("its group (gid %d) is not your user-private group (gid %d)", gid, gid+1)) {
			t.Fatalf("refusal does not say why the group is not the user's own:\n%s", out)
		}

		out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(projects, gid))
		wantShellConfigWriterConfined(t, out, status, configFile)
	})
	t.Run("0750 home ends the walk", func(t *testing.T) {
		home := filepath.Join(nonPrivateTempDir(t), "home")
		mkdirMode(t, home, 0o750)
		gid := fileGroupForTest(t, home)
		shared := filepath.Join(home, "shared")
		mkdirMode(t, shared, 0o777)
		configFile := shellConfigFixture(t, shared)
		dataDir := filepath.Join(shared, "data")

		out, status := runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(home, gid+1))
		wantShellConfigWriterRefusal(t, out, status, configFile, shared)

		out, status = runShellConfigWriter(t, configFile, dataDir, shellOwnedOnlySetup(home, gid))
		wantShellConfigWriterConfined(t, out, status, configFile)
	})
}

func TestGcBeadsBdShellConfigWriterRefusesSecureFileDirInsideSymlinkedDataDir(t *testing.T) {
	root := resolvedTempDir(t)
	stateDir := filepath.Join(root, "state")
	if err := os.Mkdir(stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	dataLink := filepath.Join(root, "data-link")
	if err := os.Symlink(stateDir, dataLink); err != nil {
		t.Fatal(err)
	}
	configFile := filepath.Join(stateDir, "dolt-config.yaml")
	out, status := runShellConfigWriter(t, configFile, dataLink, "")
	if status == 0 || !strings.Contains(out, "inside the Dolt data_dir "+dataLink) {
		t.Fatalf("write_config_yaml exit %d, want a refusal for a directory inside data_dir %s:\n%s", status, dataLink, out)
	}
	if _, err := os.Stat(configFile); !os.IsNotExist(err) {
		t.Fatalf("config written despite the refusal (stat err %v)", err)
	}
}

// TestManagedDoltUserPrivateGIDShellMatchesGo pins the shell twin of
// parseUserPrivateGroup to the same cases.
func TestManagedDoltUserPrivateGIDShellMatchesGo(t *testing.T) {
	dir := t.TempDir()
	var harness strings.Builder
	harness.WriteString(gcBeadsBdPreludeForTest(t))
	for i, tc := range userPrivateGroupCases {
		passwd := filepath.Join(dir, fmt.Sprintf("passwd-%d", i))
		group := filepath.Join(dir, fmt.Sprintf("group-%d", i))
		if err := os.WriteFile(passwd, []byte(tc.passwd), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(group, []byte(tc.group), 0o600); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&harness, "\nprintf 'case %d: [%%s]\\n' \"$(managed_dolt_user_private_gid %d %s %s)\"", i, tc.uid, shellquote.Quote(passwd), shellquote.Quote(group))
	}
	harness.WriteString("\n")
	path := filepath.Join(dir, "user-private-gid-harness.sh")
	if err := os.WriteFile(path, []byte(harness.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	out := string(runShHarness(t, path, "managed_dolt_user_private_gid", sanitizedBaseEnv()))
	for i, tc := range userPrivateGroupCases {
		want := ""
		if tc.wantGID >= 0 {
			want = strconv.Itoa(tc.wantGID)
		}
		if line := fmt.Sprintf("case %d: [%s]\n", i, want); !strings.Contains(out, line) {
			t.Errorf("%s: shell managed_dolt_user_private_gid output lacks %q:\n%s", tc.name, line, out)
		}
	}
}

// TestGcBeadsBdHelperFailureReportsTheHelpersError pins that a start or a
// recovery through the gc helper (GC_BIN set, as on every provider start)
// fails with the helper's own reason, here gc's secure_file_priv refusal and
// its chmod go-w remedy, and not only with "check dolt.log": that refusal
// comes before the server log is opened. The helper is a stub that prints what
// gc dolt-state start-managed and recover-managed print on that refusal, the
// report on stdout and the error on stderr. The refusal itself comes from gc's
// own config writer on a city below a world-writable directory; a real gc
// subprocess would not reach it here, since its walk ends, accepted, at this
// test's private temp root.
func TestGcBeadsBdHelperFailureReportsTheHelpersError(t *testing.T) {
	shared := filepath.Join(looseAncestorBase(t), "shared")
	mkdirMode(t, shared, 0o777)
	refusal := writeManagedDoltConfigFile(filepath.Join(shared, "city", ".gc", "runtime", "packs", "dolt", "dolt-config.yaml"),
		"127.0.0.1", "3311", "/tmp/city/.beads/dolt", "warning", config.DoltConfig{})
	if refusal == nil || !strings.Contains(refusal.Error(), "refusing secure_file_priv directory") || !strings.Contains(refusal.Error(), "chmod go-w") {
		t.Fatalf("writeManagedDoltConfigFile error = %v, want a secure_file_priv refusal with its chmod go-w remedy", refusal)
	}

	for _, tc := range []struct {
		op, helper, failure string
		report              []string
	}{
		{
			op:      "start",
			helper:  "start-managed",
			failure: "dolt server could not start via gc helper",
			report:  managedDoltStartFields(managedDoltStartReport{Port: 3311, Attempts: 1}),
		},
		{
			op:      "recover",
			helper:  "recover-managed",
			failure: "dolt recovery via gc helper failed",
			report:  managedDoltRecoverFields(managedDoltRecoverReport{Port: 3311, Restarted: true}),
		},
	} {
		t.Run(tc.op, func(t *testing.T) {
			cityPath := t.TempDir()
			if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
				t.Fatal(err)
			}
			materializeBuiltinPacksForTest(t, cityPath)
			binDir := filepath.Join(t.TempDir(), "bin")
			if err := os.MkdirAll(binDir, 0o755); err != nil {
				t.Fatal(err)
			}
			fakeGC := writeFakeManagedConfigWriterGC(t, binDir, filepath.Join(t.TempDir(), "gc-invocation"))
			writeFakeManagedConfigWriterDolt(t, binDir)

			helperError := "gc dolt-state " + tc.helper + ": " + refusal.Error()
			reportFile := filepath.Join(t.TempDir(), "report")
			if err := os.WriteFile(reportFile, []byte(strings.Join(tc.report, "\n")+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			errorFile := filepath.Join(t.TempDir(), "error")
			if err := os.WriteFile(errorFile, []byte(helperError+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			refusingGC := filepath.Join(binDir, "gc-refusing")
			stub := fmt.Sprintf(`#!/bin/sh
if [ "${1:-} ${2:-}" = "dolt-state %s" ]; then
    cat %s
    cat %s >&2
    exit 1
fi
exec %s "$@"
`, tc.helper, shellquote.Quote(reportFile), shellquote.Quote(errorFile), shellquote.Quote(fakeGC))
			if err := os.WriteFile(refusingGC, []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}

			env := sanitizedBaseEnv(
				"GC_CITY_PATH="+cityPath,
				"GC_BIN="+refusingGC,
				"PATH="+strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)),
			)
			_, stderr, err := runGCBeadsBdCommand(t, env, gcBeadsBdScriptPath(cityPath), tc.op)
			if err == nil {
				t.Fatalf("gc-beads-bd %s succeeded, want it to fail with the helper's refusal:\n%s", tc.op, stderr)
			}
			for _, want := range []string{tc.failure, helperError} {
				if !strings.Contains(stderr, want) {
					t.Errorf("gc-beads-bd %s stderr is missing %q:\n%s", tc.op, want, stderr)
				}
			}
		})
	}
}
