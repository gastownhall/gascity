//go:build unix

// These drive scripts/lint-gate.sh, the Bazel lint for a merge gate that lints
// in a throwaway checkout, against a fake bazel whose "server" is a real
// process carrying the real server's --output_base and --workspace_directory
// arguments.

package scripts_test

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeBazel answers the three commands the gate runs. Every command leaves a
// read-only directory in its output base and ensures one "server" process for
// it, as bazel does. With FAKE_BUILD_READY set, build announces itself on that
// FIFO and then blocks until it is signaled. Both long-lived processes expire
// on their own, so a failing test strands nothing.
const fakeBazel = `#!/usr/bin/env bash
ob=""
command=""
for arg in "$@"; do
  case "$arg" in
    --output_base=*) ob="${arg#--output_base=}" ;;
    --*) ;;
    *) [[ -n "$command" ]] || command="$arg" ;;
  esac
done
printf '%s\n' "$*" >>"$FAKE_STATE/calls"
mkdir -p "$ob/external/repo"
: >"$ob/external/repo/file"
chmod a-w "$ob/external/repo"
if [[ ! -f "$ob/server.pid" ]]; then
  mkfifo "$ob/server.fifo"
  set -m
  (exec -a "bazel(fake) --output_base=$ob --workspace_directory=$PWD" bash -c 'read -r -t 300 _ <>"$1"' _ "$ob/server.fifo") </dev/null >/dev/null 2>&1 &
  echo $! >"$ob/server.pid"
  echo $! >>"$FAKE_STATE/servers"
  set +m
fi
case "$command" in
  query)
    cat "$FAKE_STATE/labels"
    exit "${FAKE_QUERY_RC:-0}"
    ;;
  build)
    if [[ -n "${FAKE_REMOVE_RUN:-}" ]]; then chmod -R u+w "${ob%/ob}"; rm -rf "${ob%/ob}"; fi
    if [[ -n "${FAKE_BUILD_READY:-}" ]]; then
      echo $$ >>"$FAKE_STATE/clients"
      mkfifo "$ob/client.fifo"
      echo ready >"$FAKE_BUILD_READY"
      exec -a "bazel --output_base=$ob build" bash -c 'read -r -t 300 _ <>"$1"' _ "$ob/client.fifo"
    fi
    exit "${FAKE_BUILD_RC:-0}"
    ;;
  test) exit "${FAKE_TEST_RC:-0}" ;;
  shutdown) kill "$(cat "$ob/server.pid")" 2>/dev/null; exit 0 ;;
esac
exit 64
`

// lintGateFixture is a throwaway checkout holding the gate script, with its
// own build-folder root and TMPDIR.
type lintGateFixture struct {
	t     *testing.T
	repo  string // the checkout
	state string // fake bazel's inputs and records
	root  string // LINT_GATE_ROOT
	tmp   string // TMPDIR
}

// newLintGateFixture builds a checkout with one listed package. root may be
// shared between fixtures to model two checkouts on one host.
func newLintGateFixture(t *testing.T, root string) *lintGateFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &lintGateFixture{
		t:     t,
		repo:  filepath.Join(base, "checkout"),
		state: filepath.Join(base, "state"),
		root:  root,
		tmp:   filepath.Join(base, "tmp"),
	}
	if f.root == "" {
		f.root = filepath.Join(base, "root")
	}
	for _, dir := range []string{f.repo, f.state, f.tmp} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	script, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "lint-gate.sh"))
	if err != nil {
		t.Fatal(err)
	}
	f.write("scripts/lint-gate.sh", string(script), 0o755)
	f.write("scripts/lint-gate-unlisted.txt", "# comment\n\n**/testdata/\nold/ legacy\ntools/probe.go\n", 0o644)
	f.write("pkg/a.go", "package pkg\n", 0o644)
	f.writeState("labels", "//pkg:a.go\n@other//:x.go\n")
	f.writeState("bazel", fakeBazel)
	if err := os.Chmod(filepath.Join(f.state, "bazel"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.git("init", "-q")
	f.git("add", "-A")
	t.Cleanup(func() {
		for _, pid := range append(f.pids("servers"), f.pids("clients")...) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		// A failed run leaves read-only directories that TempDir cannot remove.
		_ = testCommand("chmod", "-R", "u+w", base, f.root).Run()
	})
	return f
}

func (f *lintGateFixture) write(rel, content string, mode os.FileMode) {
	f.t.Helper()
	path := filepath.Join(f.repo, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		f.t.Fatal(err)
	}
}

func (f *lintGateFixture) writeState(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.state, name), []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *lintGateFixture) git(args ...string) {
	f.t.Helper()
	cmd := testCommand("git", append([]string{"-C", f.repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	if out, err := cmd.CombinedOutput(); err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (f *lintGateFixture) pids(name string) []int {
	data, err := os.ReadFile(filepath.Join(f.state, name))
	if err != nil {
		return nil
	}
	var pids []int
	for _, field := range strings.Fields(string(data)) {
		if pid, err := strconv.Atoi(field); err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}

// command returns the gate invocation; its output goes to a file so that no
// surviving descendant can keep Wait blocked on a pipe.
func (f *lintGateFixture) command(env ...string) (*exec.Cmd, func() string) {
	f.t.Helper()
	log, err := os.CreateTemp(f.state, "log-")
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = log.Close() })
	cmd := testCommand("bash", filepath.Join(f.repo, "scripts", "lint-gate.sh"))
	cmd.Dir = f.repo
	cmd.Stdout = log
	cmd.Stderr = log
	cmd.Env = append(os.Environ(),
		"BAZEL="+filepath.Join(f.state, "bazel"),
		"BAZEL_FLAGS=",
		"NOGO_BUILD_FLAGS=--keep_going --output_groups=nogo_fix",
		"LINT_GATE_ROOT="+f.root,
		"TMPDIR="+f.tmp,
		"FAKE_STATE="+f.state,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	)
	cmd.Env = append(cmd.Env, env...)
	return cmd, func() string {
		data, _ := os.ReadFile(log.Name())
		return string(data)
	}
}

// run runs the gate to completion and returns its exit code and output.
func (f *lintGateFixture) run(env ...string) (int, string) {
	f.t.Helper()
	cmd, output := f.command(env...)
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		f.t.Fatalf("run lint gate: %v", err)
	}
	return cmd.ProcessState.ExitCode(), output()
}

// startBlocked starts the gate and returns once its build is running.
func (f *lintGateFixture) startBlocked() (*exec.Cmd, func() string) {
	f.t.Helper()
	ready := filepath.Join(f.state, "ready")
	if err := syscall.Mkfifo(ready, 0o600); err != nil {
		f.t.Fatal(err)
	}
	// Opened read-write so that neither side blocks in open.
	pipe, err := os.OpenFile(ready, os.O_RDWR, 0)
	if err != nil {
		f.t.Fatal(err)
	}
	cmd, output := f.command("FAKE_BUILD_READY=" + ready)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			_ = cmd.Wait()
		}
		_ = pipe.Close()
	})
	got := make(chan error, 1)
	go func() {
		_, err := io.ReadFull(pipe, make([]byte, len("ready\n")))
		got <- err
	}()
	select {
	case err := <-got:
		if err != nil {
			f.t.Fatalf("read build handshake: %v", err)
		}
	case <-time.After(60 * time.Second):
		f.t.Fatalf("the gate never started its build:\n%s", output())
	}
	return cmd, output
}

// runDirs lists the build folders under the root.
func (f *lintGateFixture) runDirs() []string {
	f.t.Helper()
	dirs, err := filepath.Glob(filepath.Join(f.root, "run-*"))
	if err != nil {
		f.t.Fatal(err)
	}
	return dirs
}

// processRunning reports whether pid still runs a command naming marker. A
// reaped or zombie process has no such arguments.
func processRunning(t *testing.T, pid int, marker string) bool {
	t.Helper()
	out, err := testCommand("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(pid)).Output()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("ps: %v", err)
	}
	return strings.Contains(string(out), marker)
}

func (f *lintGateFixture) assertNothingLeft(output string) {
	f.t.Helper()
	if dirs := f.runDirs(); len(dirs) != 0 {
		f.t.Errorf("build folders left behind: %v\n%s", dirs, output)
	}
	servers := f.pids("servers")
	if len(servers) == 0 {
		f.t.Fatalf("no server was started:\n%s", output)
	}
	for _, pid := range servers {
		if processRunning(f.t, pid, "--output_base=") {
			f.t.Errorf("server %d still running\n%s", pid, output)
		}
	}
}

func TestLintGateRunsEveryStepInItsOwnOutputBaseAndRemovesIt(t *testing.T) {
	t.Parallel()
	f := newLintGateFixture(t, "")
	code, output := f.run()
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, output)
	}
	calls, err := os.ReadFile(filepath.Join(f.state, "calls"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(calls)), "\n")
	// No convenience symlinks: they would point into the folder the run removes.
	noLinks := "--experimental_convenience_symlinks=ignore"
	want := []string{
		" query ",
		" build " + noLinks + " --keep_going --output_groups=nogo_fix //...",
		" test " + noLinks + " --keep_going //tools/nogo/...",
	}
	if len(lines) != len(want) {
		t.Fatalf("bazel calls = %q, want %d", lines, len(want))
	}
	for i, line := range lines {
		if !strings.HasPrefix(line, "--output_base="+f.root+"/run-") || !strings.Contains(line, want[i]) {
			t.Errorf("call %d = %q, want the gate's own output base and %q", i, line, want[i])
		}
	}
	f.assertNothingLeft(output)
}

func TestLintGateExitCodeIsTheStepsOwn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		env  []string
		want int
	}{
		{"lint", []string{"FAKE_BUILD_RC=7"}, 7},
		{"nogo tests", []string{"FAKE_TEST_RC=3"}, 3},
		{"query", []string{"FAKE_QUERY_RC=5"}, 5},
		{"lint before nogo tests", []string{"FAKE_BUILD_RC=7", "FAKE_TEST_RC=3"}, 7},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLintGateFixture(t, "")
			code, output := f.run(tc.env...)
			if code != tc.want {
				t.Fatalf("exit %d, want %d:\n%s", code, tc.want, output)
			}
			f.assertNothingLeft(output)
		})
	}
}

func TestLintGateNamesEveryGoFileInNoBuildTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, path, content string
		listed              bool // whether the gate passes
	}{
		{"new file in a package with a BUILD file", "pkg/b.go", "package pkg\n", false},
		{"new package without one", "fresh/c.go", "package fresh\n", false},
		{"test file", "pkg/a_test.go", "package pkg\n", false},
		{"file with a build tag", "pkg/tagged.go", "//go:build sometag\n\npackage pkg\n", false},
		{"testdata", "pkg/testdata/d.go", "package d\n", true},
		{"listed file of the allow list", "tools/probe.go", "package main\n", true},
		{"tag entry with its tag", "old/e_test.go", "//go:build unix && legacy\n\npackage old\n", true},
		{"tag entry without its tag", "old/f.go", "package old\n", false},
		{"tag entry with the tag negated", "old/g.go", "//go:build !legacy\n\npackage old\n", false},
		{"tag entry with a longer tag", "old/h.go", "//go:build legacy_two\n\npackage old\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newLintGateFixture(t, "")
			f.write(tc.path, tc.content, 0o644)
			code, output := f.run()
			named := strings.Contains(output, "  "+tc.path+"\n")
			if tc.listed && (code != 0 || named) {
				t.Fatalf("exit %d, named %v; want the file left alone:\n%s", code, named, output)
			}
			if !tc.listed && (code != 1 || !named) {
				t.Fatalf("exit %d, named %v; want exit 1 naming %s:\n%s", code, named, tc.path, output)
			}
		})
	}
}

func TestLintGateIgnoresDeletedTrackedFiles(t *testing.T) {
	t.Parallel()
	f := newLintGateFixture(t, "")
	f.write("pkg/gone.go", "package pkg\n", 0o644)
	f.git("add", "-A")
	if err := os.Remove(filepath.Join(f.repo, "pkg/gone.go")); err != nil {
		t.Fatal(err)
	}
	if code, output := f.run(); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, output)
	}
}

func TestLintGateRefusesADirectoryEntryWithoutATag(t *testing.T) {
	t.Parallel()
	f := newLintGateFixture(t, "")
	f.write("scripts/lint-gate-unlisted.txt", "pkg/\n", 0o644)
	code, output := f.run()
	if code != 2 || !strings.Contains(output, "needs a build tag") {
		t.Fatalf("exit %d, want 2 and the reason:\n%s", code, output)
	}
}

func TestLintGateOnTermStopsItsServerAndRemovesItsBuildFolder(t *testing.T) {
	t.Parallel()
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			t.Parallel()
			f := newLintGateFixture(t, "")
			cmd, output := f.startBlocked()
			// The script alone: the gate must pass the stop on to its client.
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			_ = cmd.Wait()
			if code, want := cmd.ProcessState.ExitCode(), 128+int(sig); code != want {
				t.Errorf("exit %d, want %d:\n%s", code, want, output())
			}
			f.assertNothingLeft(output())
			for _, pid := range f.pids("clients") {
				if processRunning(t, pid, "client.fifo") {
					t.Errorf("client %d still running", pid)
				}
			}
		})
	}
}

func TestLintGateRemovesAKilledRunOnTheNextRun(t *testing.T) {
	t.Parallel()
	f := newLintGateFixture(t, "")
	cmd, _ := f.startBlocked()
	// KILL to the whole group, as a gate timeout does. The server, in a group
	// of its own like bazel's, survives.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	left := f.runDirs()
	if len(left) != 1 || !processRunning(t, f.pids("servers")[0], "--output_base=") {
		t.Fatalf("want one build folder and its live server after KILL, got %v", left)
	}

	code, output := f.run()
	if code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, output)
	}
	if !strings.Contains(output, left[0]) {
		t.Errorf("the removal of %s is not reported:\n%s", left[0], output)
	}
	f.assertNothingLeft(output)
}

func TestLintGateLeavesALiveRunAlone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		stop func(*exec.Cmd)
	}{
		{"running gate", func(*exec.Cmd) {}},
		{"killed gate whose bazel client still runs", func(cmd *exec.Cmd) {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			first := newLintGateFixture(t, "")
			second := newLintGateFixture(t, first.root)
			cmd, _ := first.startBlocked()
			tc.stop(cmd)
			alive := first.runDirs()

			code, output := second.run()
			if code != 0 {
				t.Fatalf("exit %d, want 0:\n%s", code, output)
			}
			if got := second.runDirs(); len(got) != 1 || got[0] != alive[0] {
				t.Errorf("build folders = %v, want the live %v only:\n%s", got, alive, output)
			}
			if !processRunning(t, first.pids("servers")[0], "--output_base=") {
				t.Errorf("the live run's server was stopped:\n%s", output)
			}
		})
	}
}

// toolPath supplies the usual shell tools while omitting selected programs.
func toolPath(t *testing.T, omit ...string) string {
	t.Helper()
	dir := t.TempDir()
	missing := map[string]bool{}
	for _, name := range omit {
		missing[name] = true
	}
	for _, name := range []string{"bash", "dirname", "mkdir", "chmod", "mkfifo", "cat", "git", "sort", "comm", "sed", "grep", "id", "mktemp", "rm", "rmdir", "sleep", "ps", "flock"} {
		if missing[name] {
			continue
		}
		path, err := exec.LookPath(name)
		if err != nil {
			if name == "flock" {
				continue
			}
			t.Fatalf("find %s: %v", name, err)
		}
		if err := os.Symlink(path, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestLintGateLockedRunSurvivesInvisibleProcesses(t *testing.T) {
	if _, err := exec.LookPath("flock"); err != nil {
		t.Skip("flock unavailable")
	}
	first := newLintGateFixture(t, "")
	second := newLintGateFixture(t, first.root)
	cmd, output := first.startBlocked()
	alive := first.runDirs()[0]
	path := toolPath(t, "ps")
	if err := os.WriteFile(filepath.Join(path, "ps"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, log := second.run("PATH=" + path); code != 0 {
		t.Fatalf("second exit %d: %s", code, log)
	}
	if _, err := os.Stat(alive); err != nil {
		t.Fatalf("live folder removed: %v", err)
	}
	client := filepath.Join(alive, "ob", "client.fifo")
	pipe, err := os.OpenFile(client, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = pipe.WriteString("done\n")
	_ = pipe.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("first run: %v: %s", err, output())
	}
	first.assertNothingLeft(output())
}

func TestLintGateWithoutPS(t *testing.T) {
	f := newLintGateFixture(t, "")
	path := toolPath(t, "ps")
	if code, output := f.run("PATH=" + path); code != 0 {
		t.Fatalf("exit %d: %s", code, output)
	}
	f.assertNothingLeft("")
}

func TestLintGateWithUnusablePSStopsOnlyItsServer(t *testing.T) {
	// Keep this PID-sensitive scenario sequential so another parallel gate
	// cannot reuse the killed run's owner PID while the sweep checks it.
	first := newLintGateFixture(t, "")
	second := newLintGateFixture(t, first.root)
	cmd, output := first.startBlocked()
	alive := first.runDirs()[0]

	path := toolPath(t, "ps")
	if err := os.WriteFile(filepath.Join(path, "ps"), []byte("#!/bin/sh\ncase \" $* \" in *\" -ww \"*) exit 1 ;; esac\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if code, log := second.run("PATH=" + path); code != 0 {
		t.Fatalf("second exit %d: %s", code, log)
	}
	if got := second.runDirs(); len(got) != 1 || got[0] != alive {
		t.Fatalf("build folders = %v, want only live run %s", got, alive)
	}
	if !processRunning(t, first.pids("servers")[0], "--output_base=") {
		t.Fatal("the live run's server was stopped")
	}
	for _, pid := range second.pids("servers") {
		if processRunning(t, pid, "--output_base=") {
			t.Errorf("the current run's server %d is still running", pid)
		}
	}

	client := filepath.Join(alive, "ob", "client.fifo")
	pipe, err := os.OpenFile(client, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = pipe.WriteString("done\n")
	_ = pipe.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("first run: %v: %s", err, output())
	}
	first.assertNothingLeft(output())
}

func TestLintGateWithoutFlock(t *testing.T) {
	f := newLintGateFixture(t, "")
	path := toolPath(t, "flock", "ps")
	if code, output := f.run("PATH=" + path); code != 0 {
		t.Fatalf("exit %d: %s", code, output)
	}
	f.assertNothingLeft("")
}

func TestLintGateReportsMissingRunFolder(t *testing.T) {
	f := newLintGateFixture(t, "")
	code, output := f.run("FAKE_REMOVE_RUN=1")
	if code == 0 || !strings.Contains(output, "build folder disappeared") {
		t.Fatalf("exit %d, output %s", code, output)
	}
}

func TestLintGateLeavesForeignFoldersInTheRoot(t *testing.T) {
	t.Parallel()
	f := newLintGateFixture(t, "")
	dead := deadPID(t)
	keep := []string{
		filepath.Join(f.root, "someone-elses"),
		filepath.Join(f.root, fmt.Sprintf("run-%d.foreign", dead)),
	}
	for _, dir := range keep {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// A run-shaped name with a marker this script did not write.
	if err := os.WriteFile(filepath.Join(keep[1], "owner"), []byte("other\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, output := f.run(); code != 0 {
		t.Fatalf("exit %d, want 0:\n%s", code, output)
	}
	for _, dir := range keep {
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s was removed: %v", dir, err)
		}
	}
}

// deadPID returns the PID of a process that has exited and been reaped.
func deadPID(t *testing.T) int {
	t.Helper()
	cmd := testCommand("true")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// Every allow-list entry has to earn its place: a stale one would silently
// admit a later file.
func TestLintGateUnlistedEntriesMatchRepositoryFiles(t *testing.T) {
	t.Parallel()
	root := repoRoot(t)
	data, err := os.ReadFile(filepath.Join(root, "scripts", "lint-gate-unlisted.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || strings.HasPrefix(fields[0], "#") || fields[0] == "**/testdata/" {
			continue
		}
		if len(fields) == 1 || strings.HasPrefix(fields[1], "#") {
			if _, err := os.Stat(filepath.Join(root, fields[0])); err != nil {
				t.Errorf("entry %q: %v", fields[0], err)
			}
			continue
		}
		files, err := filepath.Glob(filepath.Join(root, fields[0], "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		tagged := false
		for _, file := range files {
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			for _, source := range strings.Split(string(content), "\n") {
				if strings.HasPrefix(source, "//go:build ") && strings.Contains(source, fields[1]) {
					tagged = true
				}
			}
		}
		if !tagged {
			t.Errorf("entry %q: no Go file there carries build tag %q", fields[0], fields[1])
		}
	}
}
