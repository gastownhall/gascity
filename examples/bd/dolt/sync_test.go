//go:build unix

package dolt_test

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/orders"
)

const syncScript = "commands/sync/run.sh"

// syncFakeDoltTipProbeArms answers the post-push tip verification probes
// (commands/sync/run.sh verify_pushed_tip) with a matching local and
// remote-tracking hash, modeling a push that landed. Spliced into every fake
// whose push succeeds; the push-failure fakes never reach the probes.
const syncFakeDoltTipProbeArms = `  *"SELECT hash FROM dolt_branches WHERE name = '"*)
    printf 'hash\npushedtip\n'
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/"*)
    printf 'hash\npushedtip\n'
    ;;
`

// syncFilteredEnv returns os.Environ() with every env var the sync script reads
// stripped, so a test's GC_DOLT_* config is exactly what the test sets and never
// what the developer/CI happens to export. GC_DOLT_SYNC_PUSH_TIMEOUT_SECS is in
// the set because its validator (run.sh) now runs unconditionally on every
// invocation and exits 2 on any invalid value — an ambient invalid value would
// otherwise flip success-path tests red and make the refspec-failure tests pass
// for the wrong reason. Centralizing the key list here keeps every sync test
// hermetic against the same surface and prevents the strip-set from drifting
// per call site.
func syncFilteredEnv() []string {
	return filteredEnv(
		"PATH", "GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER",
		"GC_DOLT_PASSWORD", "GC_DOLT_DATA_DIR", "GC_CITY_PATH", "GC_PACK_DIR",
		"GC_DOLT_SYNC_PUSH_TIMEOUT_SECS", "GC_DOLT_SYNC_FETCH_TIMEOUT_SECS",
		orders.ExecOutcomeFileEnv,
	)
}

// runSync runs the sync script's CLI-mode path against a fake dolt CLI
// already installed in binDir for the city rooted at cityPath, with extraEnv
// appended after the standard CLI-mode env (GC_DOLT_PORT=1 so the script
// cannot reach a SQL server and falls back to the dolt CLI), and returns
// combined output plus the command's error so callers that must assert the
// sync itself failed (as opposed to merely producing unexpected output) can
// do so.
func runSync(t *testing.T, binDir, cityPath string, extraEnv []string, args ...string) (string, error) {
	t.Helper()
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)
	dataDir := filepath.Join(cityPath, "data")

	return execSyncScript(script, append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	), extraEnv, args)
}

// execSyncScript is the one place a sync test spawns the sync script. The
// resource census counts subprocess call sites, so the CLI-mode and proxied
// runners share this call instead of each carrying its own. env is the
// runner's base environment and extraEnv is appended after it.
func execSyncScript(script string, env, extraEnv, args []string) (string, error) {
	cmd := exec.Command("sh", append([]string{script}, args...)...)
	cmd.Env = slices.Concat(env, extraEnv)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func startReachableTCPListener(t *testing.T) (int, func()) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				close(done)
				return
			}
			_ = conn.Close()
		}
	}()
	cleanup := func() {
		_ = listener.Close()
		<-done
	}
	return listener.Addr().(*net.TCPAddr).Port, cleanup
}

// writeSyncFakeDolt is shared with pull_test.go (writeSyncFakeDolt is called
// from TestPull* there too) — its remote-lookup arm intentionally matches on
// the query prefix only ("...FROM dolt_remotes", no trailing clause) so it
// answers sync's and pull's remote-lookup queries identically without having
// to track either one's trailing clause (both are "ORDER BY name" today).
func writeSyncFakeDolt(t *testing.T, dir string) string {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
` + syncFakeDoltTipProbeArms + `esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return logPath
}

func writeSyncFakeDoltActiveBranch(t *testing.T, dir, activeBranch string) string {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\n` + activeBranch + `\n'
    ;;
` + syncFakeDoltTipProbeArms + `esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return logPath
}

func writeSyncFakeDoltInvalidActiveBranch(t *testing.T, dir string) string {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\n--force\n'
    ;;
` + syncFakeDoltTipProbeArms + `esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return logPath
}

// writeSyncFakeDoltRemoteLookupFailure is shared with pull_test.go — see the
// writeSyncFakeDolt comment for why the match is prefix-only.
func writeSyncFakeDoltRemoteLookupFailure(t *testing.T, dir string) string {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes"*)
    printf 'sql lookup failed\n' >&2
    exit 7
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return logPath
}

// writeSyncFakeDoltPushFails installs a fake dolt that answers the SQL-mode
// remote-lookup and active-branch queries normally but fails the DOLT_PUSH call
// with the given exit code, writing stderr (when non-empty) to its own stderr.
// It is parameterized by (exitCode, stderr) so one helper covers every SQL push
// failure case (timeout exit 124, transport exit 7, stderr replay, etc.) rather
// than N hardcoded-exit functions. The remotes-lookup query must still succeed
// or the push site is never reached.
func writeSyncFakeDoltPushFails(t *testing.T, dir string, exitCode int, stderr string) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	stderrEmit := ""
	if stderr != "" {
		// Escape single quotes so an arbitrary stderr value cannot break out
		// of the single-quoted shell literal: ' becomes '\''.
		escaped := strings.ReplaceAll(stderr, "'", `'\''`)
		stderrEmit = "printf '%s\\n' '" + escaped + "' >&2"
	}
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    exit 0
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *DOLT_PUSH*)
    ` + stderrEmit + `
    exit ` + strconv.Itoa(exitCode) + `
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeDoltPushFailsNoTrailingNewline installs a fake dolt whose
// SQL-mode DOLT_PUSH failure writes a two-line stderr whose FINAL line lacks a
// trailing newline (a terse dolt diagnostic or a SIGKILL-truncated write). Every
// other helper emits via `printf '%s\n'`, so only this one exercises the
// replay loop's last-line flush: a `while read` without the `|| [ -n "$line" ]`
// guard would drop the unterminated final line — the swallowed-failure class
// this command set exists to surface.
func writeSyncFakeDoltPushFailsNoTrailingNewline(t *testing.T, dir string, exitCode int) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    exit 0
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *DOLT_PUSH*)
    printf 'error: push diagnostics follow\n' >&2
    printf '%s' 'fatal: last line no newline' >&2
    exit ` + strconv.Itoa(exitCode) + `
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeDoltCLIPushFails installs a fake dolt for CLI-mode tests that
// fails the `dolt push` invocation with the given exit code (writing a stderr
// line). CLI mode resolves remotes/refspec from disk, so the push is the only
// dolt call.
func writeSyncFakeDoltCLIPushFails(t *testing.T, dir string, exitCode int) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"push "*)
    printf 'remote rejected push\n' >&2
    exit ` + strconv.Itoa(exitCode) + `
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeDoltCLIPushFailsForDB installs a fake dolt for CLI-mode tests
// that fails `dolt push` only for the named database and succeeds for every
// other one. CLI mode runs `dolt push` with cwd set to the per-database
// directory (`cd "$d" && dolt push ...`), so the failing db is selected by
// $PWD's basename rather than by argv.
func writeSyncFakeDoltCLIPushFailsForDB(t *testing.T, dir, badDB string, exitCode int) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"push "*)
    if [ "$(basename "$PWD")" = "` + badDB + `" ]; then
      printf 'remote rejected push\n' >&2
      exit ` + strconv.Itoa(exitCode) + `
    fi
    exit 0
    ;;
` + syncFakeDoltTipProbeArms + `esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeDoltPushTipUnmoved installs a fake dolt whose SQL-mode
// DOLT_PUSH and CLI-mode `dolt push` both exit 0 without moving the
// remote-tracking ref — the shape of a proxied push the managed sql-server
// killed at read_timeout while the client still exited 0 (a production
// incident that `gc dolt sync` and the compactor both reported as pushed).
// The local tip probe answers newtip; the remote-tracking probe answers oldtip.
func writeSyncFakeDoltPushTipUnmoved(t *testing.T, dir string) string {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    ;;
  *"SELECT hash FROM dolt_branches WHERE name = '"*)
    printf 'hash\nnewtip\n'
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/"*)
    printf 'hash\noldtip\n'
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
	return logPath
}

// writeSyncFakeDoltLocalAdvancesAfterPush installs a fake dolt whose push
// lands on pushedtip, after which a writer commits newtip locally before the
// post-push verification probes the local tip. The local tip probe answers
// pushedtip until the push has run and newtip afterwards; the remote-tracking
// probe answers pushedtip.
func writeSyncFakeDoltLocalAdvancesAfterPush(t *testing.T, dir string) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	pushed := filepath.Join(dir, "pushed")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"CALL DOLT_PUSH("*|*"push origin"*)
    : > "` + pushed + `"
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    ;;
  *"SELECT hash FROM dolt_branches WHERE name = '"*)
    if [ -f "` + pushed + `" ]; then
      printf 'hash\nnewtip\n'
    else
      printf 'hash\npushedtip\n'
    fi
    ;;
  *"SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/"*)
    printf 'hash\npushedtip\n'
    ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeDoltPushEchoesArgs installs a fake dolt that, on the SQL-mode
// DOLT_PUSH call, reports whether DOLT_CLI_PASSWORD was delivered via the
// environment and echoes its own full argv to stderr (mimicking a dolt that
// prints its command line in a connection diagnostic), then fails. This lets a
// test prove the password reaches dolt via the env var (non-vacuous: the
// 'cli-password-was-set' marker only fires when DOLT_CLI_PASSWORD is non-empty)
// AND never as an argv flag — so the replayed argv cannot leak the secret (RB6).
func writeSyncFakeDoltPushEchoesArgs(t *testing.T, dir string) {
	t.Helper()
	logPath := filepath.Join(dir, "dolt.log")
	body := `#!/bin/sh
printf '%s\n' "$*" >> "` + logPath + `"
case "$*" in
  *"SELECT name, url FROM dolt_remotes ORDER BY name"*)
    printf 'name,url\norigin,file:///example.invalid/repo\n'
    exit 0
    ;;
  *"CALL DOLT_FETCH("*)
    :
    ;;
  *"..remotes/origin/"*)
    printf 'n\n0\n'
    ;;
  *"dolt_log('remotes/origin/"*)
    printf 'n\n1\n'
    ;;
  *"SELECT active_branch()"*)
    printf 'active_branch()\nmain\n'
    exit 0
    ;;
  *DOLT_PUSH*)
    [ -n "$DOLT_CLI_PASSWORD" ] && printf 'cli-password-was-set\n' >&2
    printf 'push failed; dolt invoked with args: %s\n' "$*" >&2
    exit 1
    ;;
esac
exit 0
`
	if err := writeFixtureFile(filepath.Join(dir, "dolt"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake dolt: %v", err)
	}
}

// writeSyncFakeFailingMktemp installs a fake `mktemp` on PATH that always fails,
// reproducing a broken/unwritable TMPDIR. sync only calls mktemp at the SQL push
// site, so this exercises the per-db temp-file guard without affecting the
// earlier metadata queries.
func writeSyncFakeFailingMktemp(t *testing.T, dir string) {
	t.Helper()
	body := `#!/bin/sh
echo "mktemp: failed to create file" >&2
exit 1
`
	if err := writeFixtureFile(filepath.Join(dir, "mktemp"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake mktemp: %v", err)
	}
}

func writeSyncFakeBeadsBD(t *testing.T, cityPath string) string {
	t.Helper()
	scriptDir := filepath.Join(cityPath, ".gc", "scripts")
	if err := os.MkdirAll(scriptDir, 0o755); err != nil {
		t.Fatalf("mkdir fake bd dir: %v", err)
	}
	logPath := filepath.Join(cityPath, "bd.log")
	body := `#!/bin/sh
printf '%s\n' "$1" >> "` + logPath + `"
exit 0
`
	if err := writeFixtureFile(filepath.Join(scriptDir, "gc-beads-bd.sh"), []byte(body), 0o755); err != nil {
		t.Fatalf("write fake bd script: %v", err)
	}
	return logPath
}

func TestSyncUsesLiveSQLWhenManagedServerReachable(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	bdLog := writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	// The success line is a parsed contract — assert it byte-for-byte so a
	// format change is caught here rather than breaking downstream consumers.
	if !strings.Contains(string(out), "  app: pushed main -> origin:main (file:///example.invalid/repo)") {
		t.Fatalf("output missing byte-for-byte success line:\n%s", out)
	}

	if data, err := os.ReadFile(bdLog); err == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("sync called gc-beads-bd while server was reachable: %q", data)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	for _, want := range []string{
		"SELECT name, url FROM dolt_remotes ORDER BY name",
		"CALL DOLT_PUSH('origin', 'main')",
	} {
		if !strings.Contains(log, want) {
			t.Fatalf("dolt log missing %q\nlog:\n%s\noutput:\n%s", want, log, out)
		}
	}
	for _, unwanted := range []string{
		"CALL DOLT_ADD",
		"CALL DOLT_COMMIT",
	} {
		if strings.Contains(log, unwanted) {
			t.Fatalf("sync should not auto-commit working changes via SQL; found %q\nlog:\n%s", unwanted, log)
		}
	}
}

func TestSyncForceUsesSetUpstreamWithLiveSQL(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app", "--force")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync --force failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	want := "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main')"
	if !strings.Contains(log, want) {
		t.Fatalf("force sync should set upstream\nwant %q\nlog:\n%s\noutput:\n%s", want, log, out)
	}
}

func TestSyncForceUsesResolvedActiveBranchWithLiveSQL(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltActiveBranch(t, binDir, "gascity-3")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app", "--force")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync --force failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	want := "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'gascity-3')"
	if !strings.Contains(log, want) {
		t.Fatalf("force sync should use resolved active branch\nwant %q\nlog:\n%s\noutput:\n%s", want, log, out)
	}
}

func TestSyncForceUsesRefspecEnvOverrideWithLiveSQL(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltActiveBranch(t, binDir, "main")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app", "--force")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_REFSPEC_APP=main:gascity-3",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync --force failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	want := "CALL DOLT_PUSH('--force', '--set-upstream', 'origin', 'main:gascity-3')"
	if !strings.Contains(log, want) {
		t.Fatalf("force sync should use refspec override\nwant %q\nlog:\n%s\noutput:\n%s", want, log, out)
	}
}

func TestSyncDryRunShowsResolvedActiveBranch(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	_ = writeSyncFakeDoltActiveBranch(t, binDir, "gascity-3")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app", "--dry-run")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync --dry-run failed: %v\n%s", err, out)
	}
	want := "app: would push gascity-3 -> origin:gascity-3 (file:///example.invalid/repo)"
	if !strings.Contains(string(out), want) {
		t.Fatalf("dry run output should show resolved refspec\nwant %q\ngot:\n%s", want, out)
	}
}

func TestSyncSkipsDatabasesWithNoSyncMarker(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dbDir, ".no-sync"), []byte("skip\n"), 0o644); err != nil {
		t.Fatalf("write no-sync marker: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	if data, err := os.ReadFile(doltLog); err == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("sync touched database with .no-sync marker: %q\noutput:\n%s", data, out)
	}
	if !strings.Contains(string(out), "app: skipped (.no-sync)") {
		t.Fatalf("output missing .no-sync skip:\n%s", out)
	}
}

func TestSyncReportsLiveSQLRemoteLookupFailure(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltRemoteLookupFailure(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("gc dolt sync succeeded despite remote lookup failure:\n%s", out)
	}
	if !strings.Contains(string(out), "app: ERROR: failed to query remotes") {
		t.Fatalf("output missing remote lookup failure:\n%s", out)
	}
	if strings.Contains(string(out), "skipped (no remote)") {
		t.Fatalf("remote lookup failure should not be reported as no remote:\n%s", out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "SELECT name, url FROM dolt_remotes ORDER BY name") {
		t.Fatalf("dolt log missing remote lookup:\n%s", log)
	}
	if strings.Contains(log, "DOLT_PUSH") {
		t.Fatalf("sync should not push after remote lookup failure:\n%s", log)
	}
}

func TestSyncCLIFallbackPushesOriginMain(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "push origin main") {
		t.Fatalf("CLI fallback should push explicit origin main\nlog:\n%s\noutput:\n%s", log, out)
	}
}

// TestSyncPushesActiveBranchWhenSet verifies that when the live SQL server
// reports a non-'main' active branch, gc dolt sync pushes that branch (to a
// same-named remote ref) rather than the hardcoded 'main' fallback.
func TestSyncPushesActiveBranchWhenSet(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltActiveBranch(t, binDir, "gascity-3")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "CALL DOLT_PUSH('origin', 'gascity-3')") {
		t.Fatalf("expected push of active branch gascity-3, got:\n%s\noutput:\n%s", log, out)
	}
	if strings.Contains(log, "CALL DOLT_PUSH('origin', 'main')") {
		t.Fatalf("unexpected fallback to main:\n%s", log)
	}
}

// TestSyncRefspecEnvOverride verifies that GC_DOLT_REFSPEC_<DB> overrides the
// active-branch default with a <local>:<remote> mapping.
func TestSyncRefspecEnvOverride(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	// Active branch from SQL is "main"; the env override should win and map
	// main -> gascity-3 on the remote.
	doltLog := writeSyncFakeDoltActiveBranch(t, binDir, "main")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_REFSPEC_APP=main:gascity-3",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "CALL DOLT_PUSH('origin', 'main:gascity-3')") {
		t.Fatalf("expected refspec push main:gascity-3, got:\n%s\noutput:\n%s", log, out)
	}
}

// TestSyncRefspecEnvOverrideHyphenInDBName verifies that DB names containing
// hyphens are correctly translated to env-var keys (hyphens -> underscores,
// lowercase -> uppercase). The DB "my-app" expects GC_DOLT_REFSPEC_MY_APP.
func TestSyncRefspecEnvOverrideHyphenInDBName(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "my-app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltActiveBranch(t, binDir, "main")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "my-app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_REFSPEC_MY_APP=feat-x:trunk",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "CALL DOLT_PUSH('origin', 'feat-x:trunk')") {
		t.Fatalf("expected refspec push feat-x:trunk for my-app, got:\n%s\noutput:\n%s", log, out)
	}
}

// TestSyncCLIFallbackReadsRepoStateForActiveBranch verifies that when the SQL
// server is unreachable, the CLI fallback reads repo_state.json to determine
// the active branch instead of defaulting to 'main'.
func TestSyncCLIFallbackReadsRepoStateForActiveBranch(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}
	repoState := `{"head":"refs/heads/gascity-3"}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "repo_state.json"), []byte(repoState), 0o644); err != nil {
		t.Fatalf("write repo_state: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "push origin gascity-3") {
		t.Fatalf("CLI fallback should push the repo_state head 'gascity-3', got:\n%s\noutput:\n%s", log, out)
	}
}

func TestSyncCLIFallbackIgnoresNestedRepoStateHead(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}
	repoState := `{
  "working": {
    "head": "refs/heads/wrong"
  },
  "head": "refs/heads/gascity-3"
}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "repo_state.json"), []byte(repoState), 0o644); err != nil {
		t.Fatalf("write repo_state: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}

	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "push origin gascity-3") {
		t.Fatalf("CLI fallback should push top-level repo_state head, got:\n%s\noutput:\n%s", log, out)
	}
	if strings.Contains(log, "push origin wrong") {
		t.Fatalf("CLI fallback must ignore nested repo_state head, got:\n%s\noutput:\n%s", log, out)
	}
}

// TestSyncRefspecInvalidOverrideFails ensures that a malformed
// GC_DOLT_REFSPEC_<DB> value (e.g. with shell-unsafe characters) causes sync
// to fail loudly rather than silently fall back.
func TestSyncRefspecInvalidOverrideFails(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	_ = writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_REFSPEC_APP=main:bad branch", // space is invalid in branch name
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected sync to fail on invalid refspec override, output:\n%s", out)
	}
	if !strings.Contains(string(out), "invalid refspec override") {
		t.Fatalf("expected error message about invalid refspec override, got:\n%s", out)
	}
}

func TestSyncRefspecOptionShapedOverrideFails(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	_ = writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_REFSPEC_APP=--force",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected sync to fail on option-shaped refspec override, output:\n%s", out)
	}
	if !strings.Contains(string(out), "invalid refspec override") {
		t.Fatalf("expected invalid refspec override message, got:\n%s", out)
	}
}

func TestSyncWarnsWhenActiveBranchFallbacksToMain(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltInvalidActiveBranch(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "WARN: active branch unresolved; falling back to main") {
		t.Fatalf("expected fallback warning, got:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	if !strings.Contains(log, "CALL DOLT_PUSH('origin', 'main')") {
		t.Fatalf("fallback should push main after warning\nlog:\n%s\noutput:\n%s", log, out)
	}
}

// TestSyncSQLPushTimeoutReportsTimeout verifies that an exit-124 push (the
// run_bounded timeout convention) is reported as a TIMEOUT naming the ceiling
// and env var, and is NOT collapsed into the generic non-timeout error (R1).
func TestSyncSQLPushTimeoutReportsTimeout(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFails(t, binDir, 124, "")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "TIMEOUT after 1800s") {
		t.Fatalf("expected TIMEOUT message naming the 1800s ceiling, got:\n%s", out)
	}
	if !strings.Contains(string(out), "GC_DOLT_SYNC_PUSH_TIMEOUT_SECS") {
		t.Fatalf("expected TIMEOUT message to name the env var, got:\n%s", out)
	}
	if strings.Contains(string(out), "ERROR: push failed (exit") {
		t.Fatalf("timeout must not be reported as a generic exit-code failure:\n%s", out)
	}
}

// TestSyncSQLPushReportsExitCode verifies a non-124 SQL push failure reports the
// underlying exit code and is distinguishable from a timeout (R3).
func TestSyncSQLPushReportsExitCode(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFails(t, binDir, 7, "")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "ERROR: push failed (exit 7)") {
		t.Fatalf("expected exit-code-7 failure message, got:\n%s", out)
	}
	if strings.Contains(string(out), "TIMEOUT") {
		t.Fatalf("non-124 failure must not be reported as a timeout:\n%s", out)
	}
}

// TestSyncSQLPushReplaysStderr verifies the underlying dolt stderr is surfaced
// on push failure (R2). Runs on the empty-password harness so the assertion is
// non-vacuous (RB6 — the credential-safe replay actually emits the line).
func TestSyncSQLPushReplaysStderr(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFails(t, binDir, 1, "fatal: authentication required")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "fatal: authentication required") {
		t.Fatalf("expected underlying dolt stderr to be surfaced, got:\n%s", out)
	}
	if !strings.Contains(string(out), "app: fatal: authentication required") {
		t.Fatalf("replayed stderr should be prefixed with the db name, got:\n%s", out)
	}
}

// TestSyncSQLPushReplaysStderrFinalLineWithoutTrailingNewline verifies the
// stderr replay surfaces a final line that lacks a trailing newline — a terse
// dolt diagnostic or a SIGKILL-truncated write. POSIX `read` returns non-zero
// at an unterminated EOF, so without the loop's `|| [ -n "$line" ]` flush the
// last line is captured but never replayed, re-introducing the swallowed
// failure this command set exists to surface.
func TestSyncSQLPushReplaysStderrFinalLineWithoutTrailingNewline(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFailsNoTrailingNewline(t, binDir, 1)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	// The newline-less final line must still be surfaced, db-prefixed.
	if !strings.Contains(string(out), "app: fatal: last line no newline") {
		t.Fatalf("replay dropped the final stderr line lacking a trailing newline, got:\n%s", out)
	}
	// The preceding (newline-terminated) line must survive too.
	if !strings.Contains(string(out), "app: error: push diagnostics follow") {
		t.Fatalf("expected the first stderr line to be surfaced, got:\n%s", out)
	}
}

// TestSyncSQLPushEmptyStderrNoBlankLines verifies a failure with empty stderr
// emits exactly one structured error line and no spurious db-prefixed blank
// lines (AC4 — guards the replay-loop no-op).
func TestSyncSQLPushEmptyStderrNoBlankLines(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFails(t, binDir, 9, "")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if n := strings.Count(string(out), "ERROR: push failed (exit 9)"); n != 1 {
		t.Fatalf("expected exactly one structured error line, got %d:\n%s", n, out)
	}
	if strings.Contains(string(out), "  app: \n") {
		t.Fatalf("empty stderr must not produce a db-prefixed blank line:\n%s", out)
	}
}

// TestSyncSQLPushTimeoutHonorsConfiguredCeiling verifies the TIMEOUT message
// names the configured ceiling, not a hardcoded default (R1/R5, AC2).
func TestSyncSQLPushTimeoutHonorsConfiguredCeiling(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushFails(t, binDir, 124, "")
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_SYNC_PUSH_TIMEOUT_SECS=3600",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "TIMEOUT after 3600s") {
		t.Fatalf("expected TIMEOUT message to name the configured 3600s ceiling, got:\n%s", out)
	}
	if strings.Contains(string(out), "1800s") {
		t.Fatalf("TIMEOUT message must not name the hardcoded default when overridden:\n%s", out)
	}
}

// TestSyncSQLPushReplayDoesNotLeakPassword exercises credential non-exposure
// (RB6) with a NON-EMPTY password. The fake dolt confirms it received the
// password via DOLT_CLI_PASSWORD (the 'cli-password-was-set' marker makes the
// test non-vacuous: it fires only when the env var is non-empty) and echoes its
// own full argv to stderr; yet the secret value must never appear in any
// replayed line because sync passes the password through the environment, never
// as an argv flag. Converts the by-construction RB6 safety into exercised
// safety on the security regression boundary.
func TestSyncSQLPushReplayDoesNotLeakPassword(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltPushEchoesArgs(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	const secret = "s3cr3t-push-token"
	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD="+secret,
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	// Non-vacuity guard: the password must actually have reached dolt via the
	// env var, otherwise the no-leak assertion below proves nothing.
	if !strings.Contains(string(out), "cli-password-was-set") {
		t.Fatalf("expected the password to be delivered to dolt via DOLT_CLI_PASSWORD (test is vacuous otherwise), got:\n%s", out)
	}
	// The push diagnostic (with dolt's echoed argv) must be surfaced, but the
	// secret value must not appear anywhere in the replayed output.
	if !strings.Contains(string(out), "push failed; dolt invoked with args") {
		t.Fatalf("expected the dolt push diagnostic to be replayed, got:\n%s", out)
	}
	if strings.Contains(string(out), secret) {
		t.Fatalf("password leaked into sync output — it must reach dolt via DOLT_CLI_PASSWORD, never argv:\n%s", out)
	}
}

// TestSyncSQLPushTimeoutReplaysNoMechanismMarker verifies the exit-124 branch
// replays a non-empty captured stderr, surfacing the run_bounded "cannot run
// bounded command" no-mechanism marker that is otherwise reported under the
// (deliberately overloaded) TIMEOUT headline. Exercises the S3-on-124 mitigation
// that disambiguates a real wall-clock timeout from the no-mechanism
// fall-through.
func TestSyncSQLPushTimeoutReplaysNoMechanismMarker(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	const marker = "dolt runtime: timeout/gtimeout/python3 not found; cannot run bounded command"
	writeSyncFakeDoltPushFails(t, binDir, 124, marker)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "TIMEOUT after 1800s") {
		t.Fatalf("expected the TIMEOUT headline on exit 124, got:\n%s", out)
	}
	if !strings.Contains(string(out), "app: "+marker) {
		t.Fatalf("expected the captured no-mechanism marker to be replayed (db-prefixed) on the 124 branch, got:\n%s", out)
	}
}

// TestSyncSQLPushTempFileFailureDegradesPerDb verifies that a failure to create
// the stderr-capture temp file degrades to a per-database error instead of an
// opaque whole-run abort under `set -e` — the swallowed-failure class this bead
// targets. A fake `mktemp` on PATH always fails; sync calls mktemp only at the
// SQL push site, so the metadata queries still succeed and the guard is what is
// exercised.
func TestSyncSQLPushTempFileFailureDegradesPerDb(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	_ = writeSyncFakeDolt(t, binDir)
	writeSyncFakeFailingMktemp(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected non-zero exit when the temp file cannot be created, output:\n%s", out)
	}
	if !strings.Contains(string(out), "app: ERROR: cannot create temp file") {
		t.Fatalf("expected a per-db temp-file error instead of an opaque abort, got:\n%s", out)
	}
}

// assertSyncRejectsInvalidPushTimeout drives one invalid-timeout scenario: it
// runs sync with GC_DOLT_SYNC_PUSH_TIMEOUT_SECS=bad and asserts the script
// aborts with exit 2 and a stderr diagnostic before any database is touched —
// dolt is never invoked (R5 input validation). Parameterized by the bad value
// so each scenario keeps its own standalone test func (no table-driven block).
func assertSyncRejectsInvalidPushTimeout(t *testing.T, bad string) {
	t.Helper()
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		fmt.Sprintf("GC_DOLT_PORT=%d", port),
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
		"GC_DOLT_SYNC_PUSH_TIMEOUT_SECS="+bad,
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected exit 2 for invalid timeout %q, output:\n%s", bad, out)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 2 {
		t.Fatalf("expected exit code 2 for invalid timeout %q, got %v:\n%s", bad, err, out)
	}
	if !strings.Contains(string(out), "invalid GC_DOLT_SYNC_PUSH_TIMEOUT_SECS") {
		t.Fatalf("expected validation diagnostic for %q, got:\n%s", bad, out)
	}
	if data, rerr := os.ReadFile(doltLog); rerr == nil && strings.TrimSpace(string(data)) != "" {
		t.Fatalf("dolt must not be invoked when the timeout is invalid (%q), log:\n%s", bad, data)
	}
}

// TestSyncRejectsNonNumericPushTimeout verifies a non-numeric
// GC_DOLT_SYNC_PUSH_TIMEOUT_SECS is rejected with exit 2 (R5 input validation).
func TestSyncRejectsNonNumericPushTimeout(t *testing.T) {
	assertSyncRejectsInvalidPushTimeout(t, "abc")
}

// TestSyncRejectsZeroPushTimeout verifies a zero GC_DOLT_SYNC_PUSH_TIMEOUT_SECS
// is rejected with exit 2 — a 0s ceiling would SIGKILL the push immediately and
// emit a misleading TIMEOUT message (R5 input validation).
func TestSyncRejectsZeroPushTimeout(t *testing.T) {
	assertSyncRejectsInvalidPushTimeout(t, "0")
}

// TestSyncRejectsEmptyPushTimeout verifies an empty GC_DOLT_SYNC_PUSH_TIMEOUT_SECS
// is rejected with exit 2 (R5 input validation).
func TestSyncRejectsEmptyPushTimeout(t *testing.T) {
	assertSyncRejectsInvalidPushTimeout(t, "")
}

// TestSyncRejectsLeadingZeroPushTimeout verifies the leading-zero numeric-zero
// form "00" is rejected with exit 2 before any dolt invocation. A guard matching
// only the literal "0" lets "00" through, and GNU `timeout` treats a 0 duration
// as "disable the timeout" — running the push UNBOUNDED and re-opening the
// anti-hang hole RB2 exists to close (R5 input validation).
func TestSyncRejectsLeadingZeroPushTimeout(t *testing.T) {
	assertSyncRejectsInvalidPushTimeout(t, "00")
}

// TestSyncRejectsTripleZeroPushTimeout verifies a longer all-zeros form "000" is
// also rejected with exit 2 — the zero-guard must reject every numeric-zero
// spelling, not just the literal "0" (RB2; R5 input validation).
func TestSyncRejectsTripleZeroPushTimeout(t *testing.T) {
	assertSyncRejectsInvalidPushTimeout(t, "000")
}

// TestSyncCLIPushReportsExitCode verifies the CLI-mode plain push surfaces the
// underlying exit code instead of a generic message (R4).
func TestSyncCLIPushReportsExitCode(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltCLIPushFails(t, binDir, 3)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	out, err := runSync(t, binDir, cityPath, nil, "--db", "app")
	if err == nil {
		t.Fatalf("expected CLI push failure, output:\n%s", out)
	}
	if !strings.Contains(out, "ERROR: push failed (exit 3)") {
		t.Fatalf("expected CLI exit-code-3 failure message, got:\n%s", out)
	}
}

// TestSyncCLIForcePushReportsExitCode verifies the CLI-mode --force branch
// independently captures and reports its exit code — it could otherwise ship
// still swallowing $? (R4; observability force-branch coverage).
func TestSyncCLIForcePushReportsExitCode(t *testing.T) {
	root := repoRoot(t)
	script := filepath.Join(root, syncScript)

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltCLIPushFails(t, binDir, 5)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	cmd := exec.Command("sh", script, "--db", "app", "--force")
	cmd.Env = append(syncFilteredEnv(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"GC_CITY_PATH="+cityPath,
		"GC_PACK_DIR="+root,
		"GC_DOLT_DATA_DIR="+dataDir,
		"GC_DOLT_PORT=1",
		"GC_DOLT_USER=root",
		"GC_DOLT_PASSWORD=",
	)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected CLI --force push failure, output:\n%s", out)
	}
	if !strings.Contains(string(out), "ERROR: push failed (exit 5)") {
		t.Fatalf("expected CLI --force exit-code-5 failure message, got:\n%s", out)
	}
}

// TestSyncSummaryNamesFailedDatabaseAmongHealthyOnes covers the sync command's
// exit-code/output contract when only one database among several fails to
// push: the sticky aggregate `exit_code` used to carry no record of which
// database(s) failed or why, so a caller (or an OrderFailed event built from
// this output) could misread "some databases failed" as "every database
// failed". The final line must name the failing database and reason, and
// must not claim every database failed.
func TestSyncSummaryNamesFailedDatabaseAmongHealthyOnes(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	for _, name := range []string{"good1", "bad", "good2"} {
		dbDir := filepath.Join(dataDir, name)
		if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir db %s: %v", name, err)
		}
		if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
			t.Fatalf("write remotes for %s: %v", name, err)
		}
	}

	binDir := t.TempDir()
	writeSyncFakeDoltCLIPushFailsForDB(t, binDir, "bad", 1)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	output, err := runSync(t, binDir, cityPath, nil)
	if err == nil {
		t.Fatalf("expected non-zero exit when one of three databases fails to push, output:\n%s", output)
	}

	if !strings.Contains(output, "good1: pushed") || !strings.Contains(output, "good2: pushed") {
		t.Fatalf("expected both healthy databases to still push, got:\n%s", output)
	}
	if !strings.Contains(output, "bad: ERROR: push failed") {
		t.Fatalf("expected the failing database's own error line, got:\n%s", output)
	}

	if !strings.Contains(output, "sync: 1/3 database(s) failed") {
		t.Fatalf("expected a summary line naming exactly 1/3 failures, got:\n%s", output)
	}
	if !strings.Contains(output, "bad (push failed (exit 1))") {
		t.Fatalf("expected the summary to name the failing database and reason, got:\n%s", output)
	}
	if strings.Contains(output, "3/3 database(s) failed") {
		t.Fatalf("summary must not read as if every database failed, got:\n%s", output)
	}
}

// lastSyncOutputLine returns the final line of a sync run's combined output,
// trimmed: the summary joins leave a trailing space after the last "; ".
func lastSyncOutputLine(out string) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// assertSyncRemoteSkipOutcome requires the run to have declared wantKind with
// wantReason and exactly wantScopes, in sync order.
func assertSyncRemoteSkipOutcome(t *testing.T, path string, wantKind orders.ExecOutcomeKind, wantReason string, wantScopes ...orders.ExecOutcomeScope) {
	t.Helper()
	outcome, ok := readCompactOutcome(t, path)
	if !ok {
		t.Fatal("sync run wrote no order outcome declaration")
	}
	if outcome.Outcome != wantKind {
		t.Fatalf("outcome = %q, want %q: %+v", outcome.Outcome, wantKind, outcome)
	}
	if outcome.Reason != wantReason {
		t.Fatalf("outcome reason = %q, want %q", outcome.Reason, wantReason)
	}
	if !slices.Equal(outcome.Scopes, wantScopes) {
		t.Fatalf("outcome scopes = %+v, want %+v", outcome.Scopes, wantScopes)
	}
}

// writeSyncCLIDatabase creates data/<name>/.dolt under cityPath, with a
// remotes.json holding remotesJSON when it is non-empty.
func writeSyncCLIDatabase(t *testing.T, cityPath, name, remotesJSON string) {
	t.Helper()
	doltDir := filepath.Join(cityPath, "data", name, ".dolt")
	if err := os.MkdirAll(doltDir, 0o755); err != nil {
		t.Fatalf("mkdir db %s: %v", name, err)
	}
	if remotesJSON == "" {
		return
	}
	if err := os.WriteFile(filepath.Join(doltDir, "remotes.json"), []byte(remotesJSON), 0o644); err != nil {
		t.Fatalf("write remotes for %s: %v", name, err)
	}
}

// TestSyncDeclaresSkippedOutcomeWhenNoDatabaseHasUsableRemote covers #8317 on
// the CLI path: a run that skipped every counted database for lack of a usable
// remote synced nothing, so it declares a typed skipped outcome (one scope per
// database, with its reason) and ends with a stderr summary instead of exiting
// 0 with no record.
func TestSyncDeclaresSkippedOutcomeWhenNoDatabaseHasUsableRemote(t *testing.T) {
	t.Parallel()
	const (
		hqLine     = "hq: skipped (no local remote; set GC_DOLT_REMOTE_HQ and GC_DOLT_SYNC_ALLOW_REMOTE_HQ=1 to push to a non-local remote)"
		mpaLine    = "mpa: skipped (no remote)"
		wantLast   = "sync: 2/2 database(s) skipped, nothing synced: hq (no local remote; set GC_DOLT_REMOTE_HQ and GC_DOLT_SYNC_ALLOW_REMOTE_HQ=1 to push to a non-local remote); mpa (no remote);"
		hqReason   = "no local remote; set GC_DOLT_REMOTE_HQ and GC_DOLT_SYNC_ALLOW_REMOTE_HQ=1 to push to a non-local remote"
		mpaReason  = "no remote"
		allSkipped = "no database was synced to a remote"
	)
	setup := func(t *testing.T) (cityPath, binDir, doltLog string) {
		t.Helper()
		cityPath = t.TempDir()
		writeSyncCLIDatabase(t, cityPath, "hq", `{"remotes":[{"name":"origin","url":"git+ssh://example.invalid/org/hq"}]}`)
		writeSyncCLIDatabase(t, cityPath, "mpa", "")
		binDir = t.TempDir()
		doltLog = writeSyncFakeDolt(t, binDir)
		_ = writeSyncFakeBeadsBD(t, cityPath)
		return cityPath, binDir, doltLog
	}
	assertSkipRun := func(t *testing.T, out string, err error, doltLog string) {
		t.Helper()
		if err != nil {
			t.Fatalf("a run that only skipped databases must exit 0: %v\n%s", err, out)
		}
		if data, readErr := os.ReadFile(doltLog); readErr == nil && strings.Contains(string(data), "push") {
			t.Fatalf("skipped databases must never be pushed:\n%s", data)
		}
		for _, line := range []string{hqLine, mpaLine} {
			if !strings.Contains(out, "  "+line+"\n") {
				t.Fatalf("missing per-database skip line %q:\n%s", line, out)
			}
		}
		if got := lastSyncOutputLine(out); got != wantLast {
			t.Fatalf("last output line = %q, want %q\nout:\n%s", got, wantLast, out)
		}
	}

	t.Run("declares skipped", func(t *testing.T) {
		t.Parallel()
		cityPath, binDir, doltLog := setup(t)
		outcomeFile, outcomeEnv := newCompactOutcomeFile(t)
		out, err := runSync(t, binDir, cityPath, []string{outcomeEnv, "GC_DOLT_REMOTE_HQ="})
		assertSkipRun(t, out, err, doltLog)
		assertSyncRemoteSkipOutcome(t, outcomeFile, orders.ExecOutcomeSkipped, allSkipped,
			orders.ExecOutcomeScope{Scope: "hq", Reason: hqReason},
			orders.ExecOutcomeScope{Scope: "mpa", Reason: mpaReason},
		)
	})

	t.Run("no outcome file", func(t *testing.T) {
		t.Parallel()
		cityPath, binDir, doltLog := setup(t)
		out, err := runSync(t, binDir, cityPath, []string{"GC_DOLT_REMOTE_HQ="})
		assertSkipRun(t, out, err, doltLog)
	})
}

// TestSyncSQLDeclaresSkippedOutcomeForUnusableRemote is the SQL-server twin of
// TestSyncDeclaresSkippedOutcomeWhenNoDatabaseHasUsableRemote: both remote
// policy skips (no remote at all, and only non-local remotes with no
// GC_DOLT_REMOTE_<DB> override) declare a skipped outcome for the database.
func TestSyncSQLDeclaresSkippedOutcomeForUnusableRemote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		remoteRows []string
		wantReason string
	}{
		{name: "no remote", remoteRows: nil, wantReason: "no remote"},
		{
			name:       "no local remote",
			remoteRows: []string{"origin,git+ssh://example.invalid/org/app"},
			wantReason: "no local remote; set GC_DOLT_REMOTE_APP and GC_DOLT_SYNC_ALLOW_REMOTE_APP=1 to push to a non-local remote",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			binDir := t.TempDir()
			writeSyncFakeDoltMultiRemote(t, binDir, tc.remoteRows)
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := runFFSyncEnv(t, binDir, []string{outcomeEnv, "GC_DOLT_REMOTE_APP="}, "--db", "app")
			if err != nil {
				t.Fatalf("a run that only skipped databases must exit 0: %v\n%s", err, out)
			}
			if !strings.Contains(out, "  app: skipped ("+tc.wantReason+")\n") {
				t.Fatalf("missing per-database skip line for %q:\n%s", tc.wantReason, out)
			}
			wantLast := "sync: 1/1 database(s) skipped, nothing synced: app (" + tc.wantReason + ");"
			if got := lastSyncOutputLine(out); got != wantLast {
				t.Fatalf("last output line = %q, want %q\nout:\n%s", got, wantLast, out)
			}
			assertSyncRemoteSkipOutcome(t, outcomeFile, orders.ExecOutcomeSkipped, "no database was synced to a remote",
				orders.ExecOutcomeScope{Scope: "app", Reason: tc.wantReason},
			)
		})
	}
}

// TestSyncDeclaresPartialOutcomeWhenSomeDatabasesSkip covers a run where one
// database syncs (pushed, or would be pushed under --dry-run) while another
// has no usable remote: the declaration is partial and scopes only the
// skipped database.
func TestSyncDeclaresPartialOutcomeWhenSomeDatabasesSkip(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{name: "pushed", want: "good: pushed"},
		{name: "dry run", args: []string{"--dry-run"}, want: "good: would"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := t.TempDir()
			writeSyncCLIDatabase(t, cityPath, "good", `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`)
			writeSyncCLIDatabase(t, cityPath, "hq", `{"remotes":[{"name":"origin","url":"git+ssh://example.invalid/org/hq"}]}`)
			binDir := t.TempDir()
			_ = writeSyncFakeDolt(t, binDir)
			_ = writeSyncFakeBeadsBD(t, cityPath)
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := runSync(t, binDir, cityPath, []string{outcomeEnv, "GC_DOLT_REMOTE_GOOD=", "GC_DOLT_REMOTE_HQ="}, tc.args...)
			if err != nil {
				t.Fatalf("a run that synced one database and skipped another must exit 0: %v\n%s", err, out)
			}
			if !strings.Contains(out, tc.want) {
				t.Fatalf("expected database good to sync (%q):\n%s", tc.want, out)
			}
			if strings.Contains(out, "database(s) skipped") {
				t.Fatalf("a run that synced a database must not print the all-skipped summary:\n%s", out)
			}
			assertSyncRemoteSkipOutcome(t, outcomeFile, orders.ExecOutcomePartial, "some databases were not synced to a remote",
				orders.ExecOutcomeScope{Scope: "hq", Reason: "no local remote; set GC_DOLT_REMOTE_HQ and GC_DOLT_SYNC_ALLOW_REMOTE_HQ=1 to push to a non-local remote"},
			)
		})
	}
}

// TestSyncDeclaresNothingWhenNoDatabaseSkipsForRemote covers runs with no
// remote-policy skip: every database syncs, only .no-sync opt-outs exist, or
// the data dir holds no database. None of them declares an outcome or prints
// the skip summary.
func TestSyncDeclaresNothingWhenNoDatabaseSkipsForRemote(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, cityPath string)
	}{
		{
			name: "every database syncs",
			setup: func(t *testing.T, cityPath string) {
				writeSyncCLIDatabase(t, cityPath, "app", `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`)
			},
		},
		{
			name: "only no-sync databases",
			setup: func(t *testing.T, cityPath string) {
				writeSyncCLIDatabase(t, cityPath, "app", "")
				if err := os.WriteFile(filepath.Join(cityPath, "data", "app", ".no-sync"), []byte("skip\n"), 0o644); err != nil {
					t.Fatalf("write no-sync marker: %v", err)
				}
			},
		},
		{
			name: "no databases",
			setup: func(t *testing.T, cityPath string) {
				if err := os.MkdirAll(filepath.Join(cityPath, "data"), 0o755); err != nil {
					t.Fatalf("mkdir data dir: %v", err)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cityPath := t.TempDir()
			tc.setup(t, cityPath)
			binDir := t.TempDir()
			_ = writeSyncFakeDolt(t, binDir)
			_ = writeSyncFakeBeadsBD(t, cityPath)
			outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

			out, err := runSync(t, binDir, cityPath, []string{outcomeEnv, "GC_DOLT_REMOTE_APP="})
			if err != nil {
				t.Fatalf("gc dolt sync failed: %v\n%s", err, out)
			}
			if strings.Contains(out, "database(s) skipped") {
				t.Fatalf("a run with no remote-policy skip must not print the skip summary:\n%s", out)
			}
			assertNoCompactOutcome(t, outcomeFile)
		})
	}
}

// TestSyncFailedRunDeclaresNoSkipOutcome covers a run where one database fails
// to push while another is skipped for lack of a usable remote: the failure
// already records order.failed, so the run declares no outcome and the
// failure summary stays the last line of output.
func TestSyncFailedRunDeclaresNoSkipOutcome(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	writeSyncCLIDatabase(t, cityPath, "bad", `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`)
	writeSyncCLIDatabase(t, cityPath, "hq", `{"remotes":[{"name":"origin","url":"git+ssh://example.invalid/org/hq"}]}`)
	binDir := t.TempDir()
	writeSyncFakeDoltCLIPushFailsForDB(t, binDir, "bad", 1)
	_ = writeSyncFakeBeadsBD(t, cityPath)
	outcomeFile, outcomeEnv := newCompactOutcomeFile(t)

	out, err := runSync(t, binDir, cityPath, []string{outcomeEnv, "GC_DOLT_REMOTE_BAD=", "GC_DOLT_REMOTE_HQ="})
	if err == nil {
		t.Fatalf("expected non-zero exit when a database fails to push:\n%s", out)
	}
	if !strings.Contains(out, "  hq: skipped (no local remote") {
		t.Fatalf("expected database hq to be skipped for no local remote:\n%s", out)
	}
	const wantLast = "sync: 1/2 database(s) failed: bad (push failed (exit 1));"
	if got := lastSyncOutputLine(out); got != wantLast {
		t.Fatalf("last output line = %q, want %q\nout:\n%s", got, wantLast, out)
	}
	assertNoCompactOutcome(t, outcomeFile)
}

// TestSyncFailsWhenOutcomeDeclarationCannotBeWritten covers a skip run whose
// GC_ORDER_OUTCOME_FILE cannot be written: the skip would otherwise be
// recorded as success, so the run exits 1 and names the path last.
func TestSyncFailsWhenOutcomeDeclarationCannotBeWritten(t *testing.T) {
	t.Parallel()
	cityPath := t.TempDir()
	writeSyncCLIDatabase(t, cityPath, "app", "")
	binDir := t.TempDir()
	_ = writeSyncFakeDolt(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)
	outcomeFile := filepath.Join(t.TempDir(), "missing", "outcome.json")

	out, err := runSync(t, binDir, cityPath, []string{orders.ExecOutcomeFileEnv + "=" + outcomeFile})
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit 1 when the outcome declaration cannot be written, got %v:\n%s", err, out)
	}
	wantLast := "sync: unable to write order outcome declaration to " + outcomeFile
	if got := lastSyncOutputLine(out); got != wantLast {
		t.Fatalf("last output line = %q, want %q\nout:\n%s", got, wantLast, out)
	}
}

// TestSyncSQLPushReportsSuccessButRemoteTipUnmoved verifies the SQL-mode push
// re-probes the remote-tracking ref after a zero-exit DOLT_PUSH and refuses to
// report "pushed" when it did not advance to the local tip: both hashes are
// surfaced and the database fails instead of silently diverging.
func TestSyncSQLPushReportsSuccessButRemoteTipUnmoved(t *testing.T) {
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltPushTipUnmoved(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	// runSync's extraEnv lands after its own GC_DOLT_PORT=1, and os/exec keeps
	// the last value for a duplicated key, so this selects the SQL path
	// (reachable server) without a second exec call site.
	out, err := runSync(t, binDir, cityPath, []string{fmt.Sprintf("GC_DOLT_PORT=%d", port)}, "--db", "app")
	if err == nil {
		t.Fatalf("a push whose remote tip did not move must fail, output:\n%s", out)
	}
	if !strings.Contains(out, "app: ERROR: push returned 0 but remote HEAD=oldtip does not match local HEAD=newtip") {
		t.Fatalf("expected both hashes in the failure message, got:\n%s", out)
	}
	if strings.Contains(out, "app: pushed") {
		t.Fatalf("unverified push must not be reported as pushed:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	pushAt := strings.Index(log, "CALL DOLT_PUSH('origin', 'main')")
	if pushAt < 0 {
		t.Fatalf("dolt log missing push:\n%s", log)
	}
	if !strings.Contains(log[pushAt:], "SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/main'") {
		t.Fatalf("remote tip must be re-probed after the push:\n%s", log)
	}
}

// TestSyncCLIPushReportsSuccessButRemoteTipUnmoved is the CLI-mode twin: with
// no server running the tip probes go through an offline `dolt sql` inside the
// database directory, and a zero-exit `dolt push` that did not advance the
// remote-tracking ref is reported as a failure, not as pushed.
func TestSyncCLIPushReportsSuccessButRemoteTipUnmoved(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}

	binDir := t.TempDir()
	doltLog := writeSyncFakeDoltPushTipUnmoved(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	out, err := runSync(t, binDir, cityPath, nil, "--db", "app")
	if err == nil {
		t.Fatalf("a CLI push whose remote tip did not move must fail, output:\n%s", out)
	}
	if !strings.Contains(out, "app: ERROR: push returned 0 but remote HEAD=oldtip does not match local HEAD=newtip") {
		t.Fatalf("expected both hashes in the failure message, got:\n%s", out)
	}
	if strings.Contains(out, "app: pushed") {
		t.Fatalf("unverified push must not be reported as pushed:\n%s", out)
	}
	data, err := os.ReadFile(doltLog)
	if err != nil {
		t.Fatalf("read fake dolt log: %v", err)
	}
	log := string(data)
	pushAt := strings.Index(log, "push origin main")
	if pushAt < 0 {
		t.Fatalf("dolt log missing CLI push:\n%s", log)
	}
	if !strings.Contains(log[pushAt:], "SELECT hash FROM dolt_remote_branches WHERE name = 'remotes/origin/main'") {
		t.Fatalf("remote tip must be re-probed after the CLI push:\n%s", log)
	}
}

// TestSyncSQLPushAcceptsLocalAdvanceAfterPush verifies that a writer committing
// between the push and the post-push verification does not turn a push that
// landed into a reported failure: the remote tip matches the pre-push tip.
func TestSyncSQLPushAcceptsLocalAdvanceAfterPush(t *testing.T) {
	port, cleanup := startReachableTCPListener(t)
	defer cleanup()

	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	if err := os.MkdirAll(filepath.Join(dataDir, "app", ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltLocalAdvancesAfterPush(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	out, err := runSync(t, binDir, cityPath, []string{fmt.Sprintf("GC_DOLT_PORT=%d", port)}, "--db", "app")
	if err != nil {
		t.Fatalf("a push that landed must succeed even if the local tip advanced afterwards: %v\n%s", err, out)
	}
	if !strings.Contains(out, "app: pushed") {
		t.Fatalf("landed push should be reported as pushed:\n%s", out)
	}
	if strings.Contains(out, "ERROR") {
		t.Fatalf("landed push must not report an error:\n%s", out)
	}
}

// TestSyncCLIPushAcceptsLocalAdvanceAfterPush is the CLI-mode twin.
func TestSyncCLIPushAcceptsLocalAdvanceAfterPush(t *testing.T) {
	cityPath := t.TempDir()
	dataDir := filepath.Join(cityPath, "data")
	dbDir := filepath.Join(dataDir, "app")
	if err := os.MkdirAll(filepath.Join(dbDir, ".dolt"), 0o755); err != nil {
		t.Fatalf("mkdir db: %v", err)
	}
	remotes := `{"remotes":[{"name":"origin","url":"file:///example.invalid/repo"}]}`
	if err := os.WriteFile(filepath.Join(dbDir, ".dolt", "remotes.json"), []byte(remotes), 0o644); err != nil {
		t.Fatalf("write remotes: %v", err)
	}

	binDir := t.TempDir()
	writeSyncFakeDoltLocalAdvancesAfterPush(t, binDir)
	_ = writeSyncFakeBeadsBD(t, cityPath)

	out, err := runSync(t, binDir, cityPath, nil, "--db", "app")
	if err != nil {
		t.Fatalf("a CLI push that landed must succeed even if the local tip advanced afterwards: %v\n%s", err, out)
	}
	if !strings.Contains(out, "app: pushed") {
		t.Fatalf("landed CLI push should be reported as pushed:\n%s", out)
	}
	if strings.Contains(out, "ERROR") {
		t.Fatalf("landed CLI push must not report an error:\n%s", out)
	}
}

// syncGCFixture is a managed city with one rig outside the city directory, laid
// out the way gc writes it: every scope's routes.jsonl lists every prefix, the
// city's file is read first, and only .beads/metadata.json says which database
// a scope holds.
type syncGCFixture struct {
	cityPath  string
	cityBeads string
	rigBeads  string
	binDir    string
	bdLog     string
	port      int
}

// writeSyncGCBeadScope writes the .beads directory of one bead scope and returns
// its canonical path.
func writeSyncGCBeadScope(t *testing.T, scopePath, database, routes string) string {
	t.Helper()
	beadsDir := filepath.Join(scopePath, ".beads")
	if err := os.MkdirAll(beadsDir, 0o755); err != nil {
		t.Fatalf("mkdir beads dir: %v", err)
	}
	meta := `{"backend":"dolt","database":"dolt","dolt_mode":"server","dolt_database":"` + database + `"}` + "\n"
	for name, body := range map[string]string{"metadata.json": meta, "routes.jsonl": routes} {
		if err := os.WriteFile(filepath.Join(beadsDir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	canonical, err := filepath.EvalSymlinks(beadsDir)
	if err != nil {
		t.Fatalf("resolve beads dir: %v", err)
	}
	return canonical
}

// writeSyncGCFixture builds the city ("hq"), the rig ("web"), any extra rigs
// gc should report (by declared database), a fake dolt, a fake gc, and a fake
// bd that records each call as "BEADS_DIR=<dir> <args>" and answers in bd's
// wording. The fake bd fails for the store named by FAKE_BD_FAIL.
func writeSyncGCFixture(t *testing.T, extraRigDatabases ...string) syncGCFixture {
	t.Helper()

	port, cleanup := startReachableTCPListener(t)
	t.Cleanup(cleanup)

	f := syncGCFixture{cityPath: t.TempDir(), binDir: t.TempDir(), port: port}
	for _, db := range []string{"hq", "web"} {
		if err := os.MkdirAll(filepath.Join(f.cityPath, "data", db, ".dolt"), 0o755); err != nil {
			t.Fatalf("mkdir db: %v", err)
		}
	}
	routes := `{"prefix":"ci","path":"."}` + "\n" + `{"prefix":"web","path":"../proj/web"}` + "\n"
	rigPath := t.TempDir()
	f.cityBeads = writeSyncGCBeadScope(t, f.cityPath, "hq", routes)
	f.rigBeads = writeSyncGCBeadScope(t, rigPath, "web", routes)

	rigs := []string{f.cityPath, rigPath}
	for _, db := range extraRigDatabases {
		extra := t.TempDir()
		writeSyncGCBeadScope(t, extra, db, routes)
		rigs = append(rigs, extra)
	}
	gcScript := "#!/bin/sh\ncat <<'JSON'\n{\"rigs\": [\n"
	for i, path := range rigs {
		if i > 0 {
			gcScript += ",\n"
		}
		gcScript += "{\n\"path\": \"" + path + "\"\n}"
	}
	gcScript += "\n]}\nJSON\n"
	if err := os.WriteFile(filepath.Join(f.binDir, "gc"), []byte(gcScript), 0o755); err != nil {
		t.Fatalf("write fake gc: %v", err)
	}

	_ = writeSyncFakeDolt(t, f.binDir)
	f.bdLog = filepath.Join(f.binDir, "bd.log")
	fakeBD := `#!/bin/sh
printf 'BEADS_DIR=%s %s%s\n' "$BEADS_DIR" "$*" "${BEADS_DOLT_SERVER_DATABASE:+ database-override=$BEADS_DOLT_SERVER_DATABASE}" >> "` + f.bdLog + `"
if [ "$BEADS_DIR" = "$FAKE_BD_FAIL" ]; then
  echo 'Error: failed to open database' >&2
  exit 1
fi
case " $* " in
  *" --dry-run "*) printf 'Would purge 3 closed ephemeral bead(s)\n  Events:       6\n\n(Dry-run mode — no changes made)\n' ;;
  *" --force "*) printf '✓ Purged 3 closed ephemeral bead(s)\n  Events removed:       6\n' ;;
  *) printf 'Would purge 3 closed ephemeral bead(s)\n\nUse --force to confirm.\n' ;;
esac
`
	if err := os.WriteFile(filepath.Join(f.binDir, "bd"), []byte(fakeBD), 0o755); err != nil {
		t.Fatalf("write fake bd: %v", err)
	}
	return f
}

// run runs sync against the fixture and returns its output, the recorded bd
// calls, and the script's error.
func (f syncGCFixture) run(t *testing.T, extraEnv []string, args ...string) (string, string, error) {
	t.Helper()
	// runSync defaults GC_DOLT_PORT to 1; the later entry wins, so the script
	// sees the reachable listener and takes the live-SQL path.
	env := append([]string{fmt.Sprintf("GC_DOLT_PORT=%d", f.port)}, extraEnv...)
	out, runErr := runSync(t, f.binDir, f.cityPath, env, args...)
	calls, err := os.ReadFile(f.bdLog)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read bd log: %v", err)
	}
	return out, string(calls), runErr
}

// TestSyncGCPurgesOnlyTheDeclaringStore pins that --gc purges the store whose
// metadata.json declares the database, with --force and the age limit, and
// reports bd's own count.
func TestSyncGCPurgesOnlyTheDeclaringStore(t *testing.T) {
	for _, tc := range []struct {
		name      string
		args      []string
		city, rig bool
	}{
		{name: "rig database", args: []string{"--gc", "--db", "web"}, rig: true},
		{name: "city database", args: []string{"--gc", "--db", "hq"}, city: true},
		{name: "every database", args: []string{"--gc"}, city: true, rig: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := writeSyncGCFixture(t)

			// An inherited database override must not redirect the purge away
			// from the store BEADS_DIR names.
			out, calls, err := f.run(t, []string{"BEADS_DOLT_SERVER_DATABASE=other"}, tc.args...)
			if err != nil {
				t.Fatalf("sync %v: %v\n%s", tc.args, err, out)
			}
			want := ""
			if tc.city {
				want += "BEADS_DIR=" + f.cityBeads + " purge --older-than 168h --force\n"
			}
			if tc.rig {
				want += "BEADS_DIR=" + f.rigBeads + " purge --older-than 168h --force\n"
			}
			if calls != want {
				t.Fatalf("bd calls = %q, want %q\noutput:\n%s", calls, want, out)
			}
			for db, purged := range map[string]bool{"hq": tc.city, "web": tc.rig} {
				if got := strings.Contains(out, "Purged 3 ephemeral bead(s) from "+db+"\n"); got != purged {
					t.Fatalf("purge report for %s = %v, want %v:\n%s", db, got, purged, out)
				}
			}
		})
	}
}

// TestSyncGCDryRunPreviewsWithoutForce pins that --gc --dry-run never deletes
// and previews with the same age limit.
func TestSyncGCDryRunPreviewsWithoutForce(t *testing.T) {
	f := writeSyncGCFixture(t)

	out, calls, err := f.run(t, nil, "--gc", "--dry-run", "--db", "web")
	if err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if want := "BEADS_DIR=" + f.rigBeads + " purge --older-than 168h --dry-run\n"; calls != want {
		t.Fatalf("bd calls = %q, want %q\noutput:\n%s", calls, want, out)
	}
	if !strings.Contains(out, "Would purge 3 ephemeral bead(s) from web\n") {
		t.Fatalf("output missing the preview:\n%s", out)
	}
}

// TestSyncGCRefusesANameWithoutExactlyOneStore pins that a database no scope or
// several scopes declare is never purged, and that the run fails saying so.
func TestSyncGCRefusesANameWithoutExactlyOneStore(t *testing.T) {
	for _, tc := range []struct {
		name      string
		extraRigs []string
		db        string
		want      string
	}{
		{name: "unknown", db: "nope", want: "no scope declares database nope"},
		{name: "not a pattern", db: "w.b", want: "no scope declares database w.b"},
		{name: "ambiguous", extraRigs: []string{"web"}, db: "web", want: "more than one bead store declares database web"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := writeSyncGCFixture(t, tc.extraRigs...)

			out, calls, err := f.run(t, nil, "--gc", "--db", tc.db)
			if err == nil {
				t.Fatalf("sync must fail:\n%s", out)
			}
			if calls != "" {
				t.Fatalf("bd calls = %q, want none\noutput:\n%s", calls, out)
			}
			if !strings.Contains(out, tc.want) || !strings.Contains(out, "sync: purge failed: "+tc.db) {
				t.Fatalf("output missing %q and the summary:\n%s", tc.want, out)
			}
		})
	}
}

// TestSyncGCHandlesUndeclaredDatabaseBesideDeclaredStores pins that an
// undeclared leftover fails the purge phase without preventing declared
// databases from being purged and synced.
func TestSyncGCHandlesUndeclaredDatabaseBesideDeclaredStores(t *testing.T) {
	f := writeSyncGCFixture(t)
	leftover := filepath.Join(f.cityPath, "data", "orphan", ".dolt")
	if err := os.MkdirAll(leftover, 0o755); err != nil {
		t.Fatalf("mkdir leftover database: %v", err)
	}

	out, calls, err := f.run(t, nil, "--gc")
	if err == nil {
		t.Fatalf("sync must fail for an undeclared database:\n%s", out)
	}
	wantCalls := "BEADS_DIR=" + f.cityBeads + " purge --older-than 168h --force\n" +
		"BEADS_DIR=" + f.rigBeads + " purge --older-than 168h --force\n"
	if calls != wantCalls {
		t.Fatalf("bd calls = %q, want only declared stores %q\noutput:\n%s", calls, wantCalls, out)
	}
	for _, want := range []string{
		"orphan: ERROR: no scope declares database orphan",
		"nothing purged; the sync continues",
		"'gc dolt cleanup' lists leftover databases; with --force it deletes all of them",
		"Purged 3 ephemeral bead(s) from hq\n",
		"Purged 3 ephemeral bead(s) from web\n",
		"hq: pushed main -> origin:main",
		"web: pushed main -> origin:main",
		"sync: purge failed: orphan\n",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}

	help, err := runSync(t, f.binDir, f.cityPath, nil, "--help")
	if err != nil {
		t.Fatalf("sync help: %v\n%s", err, help)
	}
	for _, want := range []string{
		"A database that no scope declares is not purged",
		"'gc dolt cleanup' lists such",
		"with --force it deletes all of them",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing %q:\n%s", want, help)
		}
	}
}

// TestSyncGCReportsAPurgeFailure pins that a failing bd purge is visible in the
// output and the exit code, and does not stop the other stores.
func TestSyncGCReportsAPurgeFailure(t *testing.T) {
	f := writeSyncGCFixture(t)

	out, calls, err := f.run(t, []string{"FAKE_BD_FAIL=" + f.cityBeads}, "--gc")
	if err == nil {
		t.Fatalf("sync must fail:\n%s", out)
	}
	for _, want := range []string{
		"hq: Error: failed to open database\n",
		"hq: ERROR: the purge failed (exit 1)",
		"Purged 3 ephemeral bead(s) from web\n",
		"sync: purge failed: hq",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("output missing %q:\n%s", want, out)
		}
	}
	if !strings.Contains(calls, "BEADS_DIR="+f.rigBeads+" ") {
		t.Fatalf("a failed purge must not stop the next one: %q", calls)
	}
}
