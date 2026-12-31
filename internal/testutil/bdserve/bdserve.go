// Package bdserve holds test helpers for tests that run a real `bd serve`.
// Its one job today is stopping the proxy child a server-mode bd serve
// leaves running, and failing the test if anything of the run survives.
//
// The helpers signal processes, so every entry point first refuses a run root
// that could match anything beyond the calling test's own processes: it must
// be absolute and at least two levels below the temp directory (os.TempDir(),
// or TEST_TMPDIR when set), as a t.TempDir() is.
package bdserve

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// ReapTimeout is how long SIGTERMed processes get to exit before SIGKILL, and
// how long RequireNoProcessesUnder waits for stragglers.
const ReapTimeout = 10 * time.Second

// StopProxyChildrenAtCleanup is for a test about to start `bd serve` (bd >= 1.5)
// on a server-mode workspace. Such a bd serve starts `bd db-proxy-child --root
// <workspace>/.beads/dolt` in its own session with no idle timeout, and the
// child outlives bd serve however bd serve ends (SIGKILL, SIGTERM, or its Dolt
// server dying); only a signal to the child itself stops it.
//
// Call it BEFORE starting bd serve. Cleanups run last-registered first, so the
// two it registers run after bd serve's own cleanup has killed it: first
// ReapProxyChildren(proxyRoot, runRoot), then RequireNoProcessesUnder(runRoot),
// which fails the test if anything naming runRoot survived.
//
// proxyRoot is the workspace's proxy root (<workspace>/.beads/dolt), inside
// runRoot. runRoot is a directory unique to this test run that holds the
// workspace, typically its t.TempDir(): any process whose argv names a path
// under it is this run's. A runRoot that fails CheckRunRoot, or a proxyRoot
// outside it, fails the test here, before anything is started.
func StopProxyChildrenAtCleanup(t testing.TB, proxyRoot, runRoot string) {
	t.Helper()
	mustProxyRootUnderRunRoot(t, proxyRoot, runRoot)
	t.Cleanup(func() { RequireNoProcessesUnder(t, runRoot) })
	t.Cleanup(func() { ReapProxyChildren(t, proxyRoot, runRoot) })
}

// CheckRunRoot reports why runRoot is not safe to scan and signal by.
//
// EVERY form of it (as given, and symlink-resolved; RunRoots) must be
// absolute, inside the temp directory (os.TempDir() or, when set,
// TEST_TMPDIR, each also compared symlink-resolved), and at least two levels
// below every temp directory it is inside. So "", "/", each temp directory
// itself and their direct children are refused, and so is a root under the
// temp directory that resolves through a symlink to somewhere outside it (a
// link to /, /etc or a project checkout): the resolved form is what the scan
// matches argv against. (Under Bazel, TEST_TMPDIR sits deep inside /tmp, so it
// is refused as a root although it is several levels below os.TempDir().)
func CheckRunRoot(runRoot string) error {
	if runRoot == "" || !filepath.IsAbs(runRoot) {
		return fmt.Errorf("bdserve: run root %q is not an absolute path", runRoot)
	}
	bases := []string{os.TempDir()}
	if v := os.Getenv("TEST_TMPDIR"); v != "" {
		bases = append(bases, v)
	}
	var baseForms []string
	for _, base := range bases {
		baseForms = append(baseForms, pathForms(base)...)
	}
	for _, root := range RunRoots(runRoot) {
		inside := false
		for _, b := range baseForms {
			rel, err := filepath.Rel(b, root)
			if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				continue
			}
			if rel == "." || len(strings.Split(rel, string(filepath.Separator))) < 2 {
				return fmt.Errorf("bdserve: run root %q (as %q) is %s, less than two levels below the temp directory %s; refusing to scan or signal by it", runRoot, root, map[bool]string{true: "the temp directory itself", false: "a direct child of it"}[rel == "."], b)
			}
			inside = true
		}
		if !inside {
			return fmt.Errorf("bdserve: run root %q (as %q) is not inside the temp directory (%s); refusing to scan or signal by it", runRoot, root, strings.Join(bases, " or "))
		}
	}
	return nil
}

func mustRunRoot(t testing.TB, runRoot string) {
	t.Helper()
	if err := CheckRunRoot(runRoot); err != nil {
		t.Fatal(err)
	}
}

// mustProxyRootUnderRunRoot fails the test unless runRoot passes CheckRunRoot
// and proxyRoot is absolute and inside it, in every spelling: the proxy root
// picks a pid to signal (proxy.pid), so it must belong to the run.
func mustProxyRootUnderRunRoot(t testing.TB, proxyRoot, runRoot string) {
	t.Helper()
	mustRunRoot(t, runRoot)
	if !filepath.IsAbs(proxyRoot) {
		t.Fatalf("bdserve: proxy root %q is not an absolute path", proxyRoot)
	}
	roots := RunRoots(runRoot)
	for _, form := range pathForms(proxyRoot) {
		if !underAnyRoot(form, roots) {
			t.Fatalf("bdserve: proxy root %q (as %q) is not inside the run root %q", proxyRoot, form, runRoot)
		}
	}
}

// RunRoots is runRoot cleaned, plus its symlink-resolved form when that
// differs: bd canonicalizes the child's --root, so a run root under a
// symlinked temp directory appears in argv in its resolved spelling.
func RunRoots(runRoot string) []string {
	return pathForms(runRoot)
}

func pathForms(p string) []string {
	clean := filepath.Clean(p)
	forms := []string{clean}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil && resolved != clean {
		forms = append(forms, resolved)
	}
	return forms
}

// underAnyRoot reports whether p, exactly as given, is one of roots or a
// path beneath one.
func underAnyRoot(p string, roots []string) bool {
	for _, root := range roots {
		if p == root || strings.HasPrefix(p, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// ArgvNamesRunRoot reports whether an argument of argv (or the value of a
// --flag=value argument) is one of roots or a path beneath one.
func ArgvNamesRunRoot(argv, roots []string) bool {
	for _, arg := range argv {
		if _, v, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(arg, "--") {
			arg = v
		}
		if arg == "" || !filepath.IsAbs(arg) {
			continue
		}
		arg = filepath.Clean(arg)
		for _, root := range roots {
			if arg == root || strings.HasPrefix(arg, root+string(filepath.Separator)) {
				return true
			}
		}
	}
	return false
}

// ReapProxyChildren stops this run's processes: the proxy child proxyRoot's
// proxy.pid names, and every process whose argv names runRoot (either
// spelling, RunRoots) or a path under it, since proxy.pid can be missing or
// stale. A pid qualifies only while its argv runs the child for proxyRoot
// (proxyendpoint.ArgvRunsChild and ArgvNamesRoot) or names the run root.
//
// All qualifying pids get SIGTERM at once, then one wait of up to
// ReapTimeout. Each survivor's argv is read again immediately before SIGKILL,
// and a pid whose argv no longer qualifies (it exited and the pid was reused)
// is never signaled. A runRoot CheckRunRoot refuses, or a proxyRoot outside
// it, fails the test before anything is read or signaled.
func ReapProxyChildren(t testing.TB, proxyRoot, runRoot string) {
	t.Helper()
	mustProxyRootUnderRunRoot(t, proxyRoot, runRoot)
	roots := RunRoots(runRoot)
	qualifies := func(pid int) bool {
		argv, err := pidutil.Cmdline(pid)
		if err != nil || len(argv) == 0 {
			return false
		}
		return (proxyendpoint.ArgvRunsChild(argv) && proxyendpoint.ArgvNamesRoot(argv, proxyRoot)) || ArgvNamesRunRoot(argv, roots)
	}
	candidates := map[int]bool{}
	if raw, err := os.ReadFile(proxyendpoint.PIDPath(proxyRoot)); err == nil {
		var rec struct {
			Pid int `json:"pid"`
		}
		if json.Unmarshal(raw, &rec) == nil && rec.Pid > 0 {
			candidates[rec.Pid] = true
		}
	}
	for _, pid := range processesNaming(roots) {
		candidates[pid] = true
	}
	var signaled []int
	for pid := range candidates {
		if pid == os.Getpid() || !qualifies(pid) {
			continue
		}
		if p, err := os.FindProcess(pid); err == nil && p.Signal(syscall.SIGTERM) == nil {
			signaled = append(signaled, pid)
		}
	}
	deadline := time.Now().Add(ReapTimeout)
	for anyAlive(signaled) && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	for _, pid := range signaled {
		if !pidutil.Alive(pid) {
			continue
		}
		if !qualifies(pid) {
			t.Logf("bdserve: pid %d no longer runs this test's process; not signaling it again", pid)
			continue
		}
		t.Logf("bdserve: pid %d ignored SIGTERM for %s; sending SIGKILL", pid, ReapTimeout)
		if p, err := os.FindProcess(pid); err == nil {
			_ = p.Kill()
		}
	}
}

func anyAlive(pids []int) bool {
	for _, pid := range pids {
		if pidutil.Alive(pid) {
			return true
		}
	}
	return false
}

// RequireNoProcessesUnder fails the test if a process whose argv names
// runRoot (either spelling, RunRoots) or a path under it is still running
// after ReapTimeout.
func RequireNoProcessesUnder(t testing.TB, runRoot string) {
	t.Helper()
	mustRunRoot(t, runRoot)
	roots := RunRoots(runRoot)
	deadline := time.Now().Add(ReapTimeout)
	for {
		left := processesNaming(roots)
		if len(left) == 0 {
			return
		}
		if time.Now().After(deadline) {
			for _, pid := range left {
				argv, _ := pidutil.Cmdline(pid)
				t.Errorf("leaked process %d survived the test: %s", pid, strings.Join(argv, " "))
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ProcessesUnder lists the processes, other than this one, whose argv names
// runRoot (either spelling, RunRoots) or a path under it. It fails the test
// for a runRoot CheckRunRoot refuses. It reads /proc, so it finds nothing
// where /proc is absent.
func ProcessesUnder(t testing.TB, runRoot string) []int {
	t.Helper()
	mustRunRoot(t, runRoot)
	return processesNaming(RunRoots(runRoot))
}

func processesNaming(roots []string) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var pids []int
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == os.Getpid() {
			continue
		}
		argv, err := pidutil.Cmdline(pid)
		if err != nil {
			continue
		}
		if ArgvNamesRunRoot(argv, roots) {
			pids = append(pids, pid)
		}
	}
	return pids
}
