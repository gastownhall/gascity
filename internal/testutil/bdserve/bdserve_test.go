package bdserve

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The helpers signal processes by what their argv names, so a run root
// broader than one test's own temp directory would let them signal other
// tests' and other sessions' processes. Every such root is refused.
func TestCheckRunRootRefusesRootsBroaderThanATestTempDir(t *testing.T) {
	refused := []string{
		"",
		"/",
		"relative/run/root",
		os.TempDir(),
		filepath.Join(os.TempDir(), "one-level"),
		filepath.Join(os.TempDir(), "one-level") + string(filepath.Separator),
		filepath.Join(os.TempDir(), "a", ".."),
		filepath.Join(os.TempDir(), "..", "outside", "two"),
	}
	if v := os.Getenv("TEST_TMPDIR"); v != "" {
		refused = append(refused, v, filepath.Join(v, "one-level"))
	}
	for _, root := range refused {
		if err := CheckRunRoot(root); err == nil {
			t.Errorf("CheckRunRoot(%q) = nil, want a refusal", root)
		}
	}
	for _, root := range []string{t.TempDir(), filepath.Join(os.TempDir(), "a", "b")} {
		if err := CheckRunRoot(root); err != nil {
			t.Errorf("CheckRunRoot(%q) = %v, want it accepted (two levels below the temp directory)", root, err)
		}
	}
}

// A root inside the temp directory that resolves through a symlink to a path
// outside it is refused: the resolved form is what the scan matches argv
// against, so it would pick processes from wherever the link points. These
// are the shapes a list-only probe found matching other sessions' processes:
// a link to a project checkout, a path through a link to / (here /etc), and a
// link to / itself.
func TestCheckRunRootRefusesASymlinkThatLeavesTheTempDir(t *testing.T) {
	outside, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if resolved, err := filepath.EvalSymlinks(outside); err == nil {
		outside = resolved
	}
	x := filepath.Join(t.TempDir(), "x")
	if err := os.MkdirAll(x, 0o700); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{"to-projects": outside, "to-root": "/", "to-slash": "/"}
	for name, target := range links {
		if err := os.Symlink(target, filepath.Join(x, name)); err != nil {
			t.Skipf("symlinks unavailable: %v", err)
		}
	}
	probes := []string{filepath.Join(x, "to-root", "etc"), filepath.Join(x, "to-slash")}
	if CheckRunRoot(outside) != nil {
		// The package directory is outside every temp directory, as it is
		// under go test and Bazel; only then is the link a probe of "outside".
		probes = append(probes, filepath.Join(x, "to-projects"))
	}
	for _, root := range probes {
		if err := CheckRunRoot(root); err == nil {
			resolved, _ := filepath.EvalSymlinks(root)
			t.Errorf("CheckRunRoot(%q -> %q) = nil, want a refusal: the resolved root is outside the temp directory", root, resolved)
		}
	}
}

// fatalRecorder is a testing.TB whose Fatal records the call and stops the
// helper, so a test can prove an entry point refuses before doing anything.
type fatalRecorder struct {
	testing.TB
	fatal string
}

type stopped struct{}

func (r *fatalRecorder) Helper() {}

func (r *fatalRecorder) Fatal(args ...any) {
	r.fatal = fmt.Sprint(args...)
	panic(stopped{})
}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.fatal = fmt.Sprintf(format, args...)
	panic(stopped{})
}

func (r *fatalRecorder) Cleanup(func()) { panic("a refused run root must not register cleanups") }

func refuses(t *testing.T, name string, call func(testing.TB)) {
	t.Helper()
	rec := &fatalRecorder{TB: t}
	func() {
		defer func() {
			if v := recover(); v != nil {
				if _, ok := v.(stopped); !ok {
					panic(v)
				}
			}
		}()
		call(rec)
	}()
	if rec.fatal == "" {
		t.Errorf("%s did not fail the test", name)
	}
}

// Each entry point refuses a too-broad run root before it scans, signals or
// registers anything.
func TestEntryPointsRefuseABroadRunRoot(t *testing.T) {
	for _, root := range []string{"", "/", os.TempDir(), filepath.Join(os.TempDir(), "one-level")} {
		refuses(t, fmt.Sprintf("StopProxyChildrenAtCleanup(%q)", root), func(tb testing.TB) {
			StopProxyChildrenAtCleanup(tb, filepath.Join(root, ".beads", "dolt"), root)
		})
		refuses(t, fmt.Sprintf("ReapProxyChildren(%q)", root), func(tb testing.TB) {
			ReapProxyChildren(tb, filepath.Join(root, ".beads", "dolt"), root)
		})
		refuses(t, fmt.Sprintf("RequireNoProcessesUnder(%q)", root), func(tb testing.TB) { RequireNoProcessesUnder(tb, root) })
		refuses(t, fmt.Sprintf("ProcessesUnder(%q)", root), func(tb testing.TB) { _ = ProcessesUnder(tb, root) })
	}
	run := t.TempDir()
	outside := t.TempDir()
	refuses(t, "StopProxyChildrenAtCleanup with a proxy root outside the run root", func(tb testing.TB) {
		StopProxyChildrenAtCleanup(tb, outside, run)
	})
	// ReapProxyChildren is exported: called directly with a valid run root
	// but a proxy root elsewhere, it must refuse before reading that root's
	// proxy.pid, which would otherwise pick a process outside the run.
	refuses(t, "ReapProxyChildren with a proxy root outside the run root", func(tb testing.TB) {
		ReapProxyChildren(tb, outside, run)
	})
	refuses(t, "ReapProxyChildren with a relative proxy root", func(tb testing.TB) {
		ReapProxyChildren(tb, "relative/.beads/dolt", run)
	})
}

// bd canonicalizes the proxy child's --root, so a run root reached through a
// symlink appears in the child's argv in its resolved spelling. The match
// must accept that spelling as well as the one the test holds.
func TestArgvNamesRunRootMatchesTheSymlinkResolvedSpelling(t *testing.T) {
	dir := t.TempDir()
	realDir := filepath.Join(dir, "realDir")
	if err := os.MkdirAll(filepath.Join(realDir, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(realDir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	runRoot := filepath.Join(link, "run")
	resolved, err := filepath.EvalSymlinks(runRoot)
	if err != nil {
		t.Fatal(err)
	}
	if resolved == runRoot {
		t.Fatalf("the fixture's run root %q does not go through a symlink", runRoot)
	}
	if err := CheckRunRoot(runRoot); err != nil {
		t.Fatalf("CheckRunRoot(symlinked %q) = %v, want it accepted", runRoot, err)
	}
	roots := RunRoots(runRoot)
	child := []string{"/usr/bin/bd", "db-proxy-child", "--root", filepath.Join(resolved, ".beads", "dolt"), "--idle-timeout", "-1ns"}
	if !ArgvNamesRunRoot(child, roots) {
		t.Fatalf("ArgvNamesRunRoot(child naming the resolved root, RunRoots(%q)=%q) = false, want true", runRoot, roots)
	}
	if ArgvNamesRunRoot(child, []string{filepath.Clean(runRoot)}) {
		t.Fatal("the resolved spelling matched the unresolved root alone; this test no longer proves the resolved form is needed")
	}
	if !ArgvNamesRunRoot([]string{"bd", "db-proxy-child", "--root=" + filepath.Join(resolved, ".beads", "dolt")}, roots) {
		t.Fatal("a --root=<resolved path> argument does not match")
	}
	if !ArgvNamesRunRoot([]string{"bd", "serve", "--auth-token-file", filepath.Join(runRoot, "tokens")}, roots) {
		t.Fatal("the unresolved spelling does not match")
	}
	for _, argv := range [][]string{
		{"bd", "db-proxy-child", "--root", resolved + "-sibling"},
		{"bd", "db-proxy-child", "--root", filepath.Dir(resolved)},
		{"bd", "run", "relative/" + filepath.Base(resolved)},
	} {
		if ArgvNamesRunRoot(argv, roots) {
			t.Errorf("ArgvNamesRunRoot(%q) = true, want false: it does not name the run root", argv)
		}
	}
}
