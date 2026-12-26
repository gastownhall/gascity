package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	goruntime "runtime"

	"github.com/BurntSushi/toml"
	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/bazeltest"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/packman"

	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/supervisor"
	"github.com/gastownhall/gascity/test/tmuxtest"
	"github.com/rogpeppe/go-internal/testscript"
)

func setTestscriptEnvDefault(key, value string) {
	if os.Getenv(key) != "" {
		return
	}
	_ = os.Setenv(key, value)
}

func configureTestscriptEnvDefaults() {
	// Testscript defaults to fake/local backends so a missing env line in a
	// txtar file never falls through to real tmux or auto-detected agent CLIs.
	// Tests can still opt into a specific backend explicitly, e.g.
	// GC_SESSION=fail or GC_SESSION=tmux.
	setTestscriptEnvDefault("GC_SESSION", "fake")
	setTestscriptEnvDefault("GC_BEADS", "file")
	setTestscriptEnvDefault("GC_DOLT", "skip")
	setTestscriptEnvDefault("GC_BOOTSTRAP", "skip")
}

func configureIsolatedRuntimeEnv(t *testing.T) {
	t.Helper()
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if os.Getenv("GC_SESSION") == "" {
		t.Setenv("GC_SESSION", "fake")
	}
	if os.Getenv("GC_BEADS") == "" {
		t.Setenv("GC_BEADS", "file")
	}
	if os.Getenv("GC_DOLT") == "" {
		t.Setenv("GC_DOLT", "skip")
	}
	if os.Getenv("GC_BOOTSTRAP") == "" {
		t.Setenv("GC_BOOTSTRAP", "skip")
	}
}

func TestRunReportsMutuallyExclusiveFlagViolations(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"sling", "target", "arg", "--formula", "--on", "bd-1"}, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("run returned 0; expected non-zero. stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "mutually") && !strings.Contains(stderr.String(), "none of the others") {
		t.Fatalf("stderr did not describe the mutex violation; got %q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "formula") || !strings.Contains(stderr.String(), "on") {
		t.Fatalf("stderr did not name the conflicting flags; got %q", stderr.String())
	}
}

func TestRunDoesNotLeakPersistentCityOrRigFlags(t *testing.T) {
	prevCityFlag, prevRigFlag := cityFlag, rigFlag
	t.Cleanup(func() {
		cityFlag = prevCityFlag
		rigFlag = prevRigFlag
	})
	cityFlag = "previous-city"
	rigFlag = "previous-rig"

	var stdout, stderr bytes.Buffer
	if code := run([]string{"--city", "/tmp/leaked-city", "--rig", "leaked-rig", "version"}, &stdout, &stderr); code != 0 {
		t.Fatalf("run(version) = %d; stderr: %s", code, stderr.String())
	}
	if cityFlag != "previous-city" || rigFlag != "previous-rig" {
		t.Fatalf("persistent flags leaked after run: city=%q rig=%q", cityFlag, rigFlag)
	}
}

func mustLoadTestSiteBinding(t *testing.T, fs fsys.FS, cityPath string) *config.SiteBinding {
	t.Helper()
	binding, err := config.LoadSiteBinding(fs, cityPath)
	if err != nil {
		t.Fatalf("LoadSiteBinding(%q): %v", cityPath, err)
	}
	return binding
}

func configureSupervisorHooksForTests() {
	ensureSupervisorRunningHook = func(_, _ io.Writer) int { return 0 }
	reloadSupervisorHook = func(_, _ io.Writer) int { return 0 }
	supervisorAliveHook = func() int { return 0 }
	// Neutralize systemd lingering so install tests never spawn loginctl
	// or mutate the test runner's real linger state. Reporting linger as
	// already enabled makes ensureSupervisorLinger a silent no-op, keeping
	// existing install-path stdout/stderr assertions intact. Dedicated
	// linger tests override these locally.
	supervisorLoginctlRun = func(_ ...string) error { return nil }
	supervisorLingerEnabled = func(_ string) bool { return true }
	startNudgePoller = func(string, string, string) error { return nil }
	initLookPath = func(file string) (string, error) { return file, nil }
	initProbeProvidersReadiness = func(_ context.Context, providers []string, _ bool) (map[string]api.ReadinessItem, error) {
		out := make(map[string]api.ReadinessItem, len(providers))
		for _, provider := range providers {
			displayName := provider
			if spec, ok := config.BuiltinProviders()[provider]; ok && spec.DisplayName != "" {
				displayName = spec.DisplayName
			}
			out[provider] = api.ReadinessItem{
				Name:        provider,
				Kind:        api.ProbeKindProvider,
				DisplayName: displayName,
				Status:      api.ProbeStatusConfigured,
			}
		}
		return out, nil
	}
	registerCityWithSupervisorTestHook = func(cityPath, commandName string, stdout, stderr io.Writer) (bool, int) {
		switch commandName {
		case "gc start":
			return true, doStartStandalone([]string{cityPath}, false, stdout, stderr)
		case "gc init", "gc register":
			return true, 0
		default:
			return false, 0
		}
	}
}

func markFakeCityScaffold(f *fsys.Fake, cityPath string) {
	f.Dirs[filepath.Join(cityPath, citylayout.RuntimeRoot)] = true
	f.Dirs[filepath.Join(cityPath, citylayout.CacheRoot)] = true
	f.Dirs[filepath.Join(cityPath, citylayout.SystemRoot)] = true
	f.Dirs[filepath.Join(cityPath, citylayout.RuntimeRoot, "runtime")] = true
	f.Files[filepath.Join(cityPath, citylayout.RuntimeRoot, "events.jsonl")] = nil
}

func explicitAgents(agents []config.Agent) []config.Agent {
	var out []config.Agent
	for _, a := range agents {
		if a.Implicit {
			continue
		}
		out = append(out, a)
	}
	return out
}

func configureFSPressureForTests() {
	fsPressurePath = "/test/pressure/io"
	fsPressureReadFile = func(path string) ([]byte, error) {
		if path != fsPressurePath {
			return nil, fmt.Errorf("unexpected FS pressure path %q", path)
		}
		return []byte("some avg10=0.00 avg60=0.00 avg300=0.00 total=0\n"), nil
	}
}

// testTempRootAliveSentinel pins the alive-sentinel flock on this process's
// test temp root for the binary's lifetime. The reference must stay live:
// the runtime finalizes unreachable os.Files, which would close the
// descriptor and release the lock, letting cross-namespace sweepers reclaim
// an active root (ga-djbcqt).
var testTempRootAliveSentinel *os.File

// tmuxSocketAliveSentinel pins the alive-sentinel flock on this process's
// tmux socket parent dir (tmuxtest.SocketParentDirPrefix) for the binary's
// lifetime, for the same reason as testTempRootAliveSentinel above.
var tmuxSocketAliveSentinel *os.File

type cleanupTestingM struct {
	m     testscript.TestingM
	paths []string
}

// noCityGuardTestingM fails the run on a start or stop refused for want of a
// city that no test expected (session.FailOnNoCityRefusals).
type noCityGuardTestingM struct{ m testscript.TestingM }

func (m noCityGuardTestingM) Run() int {
	return sessionpkg.FailOnNoCityRefusals(m.m.Run, os.Stderr)
}

func (m cleanupTestingM) Run() int {
	code := sessionpkg.FailOnKeyViolations(m.m.Run(), os.Stderr) // a guard panic a recover() swallowed still fails
	for _, path := range m.paths {
		if path != "" {
			_ = os.RemoveAll(path)
		}
	}
	return code
}

// testscriptGC is the testscript "gc" command, the test binary re-executed
// as gc: it runs under the no-city gate, as the parent's tests do.
func testscriptGC() {
	configureTestscriptEnvDefaults()
	os.Exit(sessionpkg.FailOnNoCityRefusals(func() int { return mainExitCode(os.Args[1:], os.Stdout, os.Stderr) }, os.Stderr))
}

// testProcessTeardown removes what TestMain made for this process: its
// temp root (with GC_HOME, the runtime dir and the provider stubs inside),
// the managed dolt servers it registered, and its tmux socket parent. The
// TestingM chain runs the same teardown after m.Run returns.
var testProcessTeardown func()

// exitTestProcess ends a re-exec'd helper test binary with code from inside
// m.Run. A bare os.Exit there skips TestMain's teardown and leaves the
// helper's temp root and tmux socket parent behind, for the parent's later
// helpers to sweep and announce on their stderr (ga-gcast6, ga-5qipy6), so
// it tears down first.
func exitTestProcess(code int) {
	if testProcessTeardown != nil {
		testProcessTeardown()
	}
	os.Exit(code)
}

func TestMain(m *testing.M) {
	maybeRunHostedBeadsCredentialProvider()
	maybeRunProductMetricsDirectChildEnvSpy()
	maybeRunControllerTokenChildSpy()
	maybeRunNativeFakeBd()
	maybeRunFakeDoltSQLServer()
	maybeRunControlDispatchSigtermChild()
	maybeRunControlDispatcherLaunchChild()
	// Infrastructure spawns never probe the host's systemd user manager from
	// tests; tests that exercise scoping install a fake (infra_scope_test.go).
	disableInfraScopeForTests()

	// testscript re-executes the test binary as "gc" or "bd" for each txtar
	// command. On that path we must not create a new temp root — the parent
	// already owns the fixtures. Just configure hooks and forward.
	if isTestscriptCommandInvocation(os.Args[0]) {
		configureFSPressureForTests()
		configureSupervisorHooksForTests()
		testscript.Main(m, map[string]func(){
			"gc": testscriptGC,
			"bd": bdTestCmd,
		})
		return
	}

	clearProcessLiveEnvForTests()
	if err := os.Setenv(managedDoltTestModeEnv, "1"); err != nil {
		panic(err)
	}
	if err := os.Setenv(managedDoltTestParentPIDEnv, fmt.Sprintf("%d", os.Getpid())); err != nil {
		panic(err)
	}
	// Sweep stale testTempRoot dirs under the inherited temp dir (honoring
	// TMPDIR) before creating a new one there. Sharded cmd/gc runs use a
	// separate prefix so concurrent worktrees with older test harnesses
	// cannot remove this package's active root. The root's alive sentinel
	// flock must stay held for the binary's lifetime: sweepers in other
	// processes — including other PID namespaces — probe it instead of
	// trusting PID visibility (ga-djbcqt).
	testTempRoot, sentinel, err := createActiveTestTempRoot(cmdGCTestTempRootPrefix())
	if err != nil {
		panic(err)
	}
	testTempRootAliveSentinel = sentinel
	hostTmpRoot, err := adoptPerRunTMPDIR(testTempRoot)
	if err != nil {
		panic(err)
	}
	testInitLockDir = filepath.Join(testTempRoot, "dolt-init-locks")
	if err := os.Setenv("GC_DOLT_INIT_LOCK_DIR", testInitLockDir); err != nil {
		panic(err)
	}
	tmuxSocketParentRoot := os.Getenv(testTmuxSocketParentRootEnv)
	if tmuxSocketParentRoot == "" {
		tmuxSocketParentRoot = "/tmp"
	}
	tmuxSocketRoot, tmuxSocketCleanupRoot, tmuxSentinel, err := cmdGCTmuxSocketRoot(testTempRoot, tmuxSocketParentRoot)
	if err != nil {
		panic(err)
	}
	tmuxSocketAliveSentinel = tmuxSentinel
	// testscript.Main below exits via os.Exit, which skips defers, so the
	// normal path removes the tmux socket parent through cleanupTestingM. A
	// setup panic before testscript.Main is reached still unwinds through
	// defers, so cover that window here or it leaks /tmp/gct-<pid>-* until a
	// later aged sweep. cmdGCTmuxSocketRoot returns an empty cleanup root when
	// it fell back to a dir under TMPDIR (swept separately), so only the real
	// /tmp parent is removed here.
	defer func() {
		if tmuxSocketCleanupRoot != "" {
			_ = os.RemoveAll(tmuxSocketCleanupRoot)
		}
	}()
	if err := tmuxtest.ConfigureProcessEnv(tmuxSocketRoot); err != nil {
		panic(err)
	}
	sweepLegacyCmdGCFixtureDirs(hostTmpRoot)
	initSharedSlingTestFixtures(testTempRoot)

	gcHome, err := os.MkdirTemp("", pidPrefixedTempPattern(testGCHomeDirPrefix))
	if err != nil {
		panic(err)
	}
	runtimeDir, err := os.MkdirTemp("", pidPrefixedTempPattern(testRuntimeDirPrefix))
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("GC_HOME", gcHome); err != nil {
		panic(err)
	}
	// The shared GC_HOME has no registries.toml, which means the public
	// default registry; an add without --version would fetch that catalog
	// over the network into the shared home, where it changes what later
	// tests resolve (registry pack names). Command tests that exercise
	// registry defaults configure their own GC_HOME and restore this seam.
	resolveImportRegistryRelease = func(string, string) (packman.RegistryRelease, bool, error, error) {
		return packman.RegistryRelease{}, false, nil, nil
	}
	// A storage migration raises the city work store's bd id floor before its
	// clear (storage_id_floor.go). Test cities stub their work store, so the
	// floor would reach for a bd that does not serve it; the tests that pin
	// the floor install their own surface.
	cityHashConfigOpener = func(string) (cityHashConfig, error) { return cityHashConfig{}, nil }
	// The split's rehearsal and the storage-split doctor check run `gc
	// version` on the gc an agent session would find (B10). A test never runs
	// a gc from the host's PATH or home: by default it finds none, and the
	// tests that pin the probe install their own (stubSessionPathGC) or call
	// probeSessionPathGCVersion.
	minGCVersionPathProbe = func(*config.City) (string, string, error) { return "", "", nil }
	if err := os.Setenv("XDG_RUNTIME_DIR", runtimeDir); err != nil {
		panic(err)
	}
	providerStubDir, err := installTestProviderStubs()
	if err != nil {
		panic(err)
	}
	pathValue := providerStubDir
	if existingPath := os.Getenv("PATH"); existingPath != "" {
		pathValue += string(os.PathListSeparator) + existingPath
	}
	if err := os.Setenv("PATH", pathValue); err != nil {
		panic(err)
	}
	configureFSPressureForTests()
	configureSupervisorHooksForTests()
	// In-process init stays off the network by default. Testscript "gc"
	// children above keep the real installer: their scripts run follow-on
	// commands that need the installed imports.
	configureInitRemoteImportsForTests()
	// The tests run innermost, under every check below; splitStrictTestingM,
	// outermost, reads their code apart from the checks' code.
	tests := &splitStrictTestsM{m: m}
	doltGuard := newDoltLeakGuardedTestingM(tests, testTempRoot, testTempRoot, gcHome, runtimeDir, providerStubDir, sharedTestFixtureRoot)
	testProcessTeardown = func() {
		doltGuard.cleanupTemporaryPaths()
		reapManagedDoltTestProcesses()
		if tmuxSocketCleanupRoot != "" {
			_ = os.RemoveAll(tmuxSocketCleanupRoot)
		}
	}
	var testRunner testscript.TestingM = doltGuard
	// The tmux leak guard wraps outside the dolt guard and inside
	// cleanupTestingM: it must observe and kill leaked tmux servers while the
	// per-run socket root still exists (dip-73cr05 — city-name sockets like
	// -L test-city have exit-empty off and outlive their sessions forever).
	testRunner = newTmuxLeakGuardedTestingM(testRunner, tmuxSocketRoot)
	testRunner = noCityGuardTestingM{m: testRunner}
	if tmuxSocketCleanupRoot != "" {
		testRunner = cleanupTestingM{m: testRunner, paths: []string{tmuxSocketCleanupRoot}}
	}
	testRunner = splitStrictTestingM{checks: testRunner, tests: tests}
	testscript.Main(testRunner, map[string]func(){
		"gc": testscriptGC,
		"bd": bdTestCmd,
	})
}

func TestTutorial01(t *testing.T) {
	skipSlowCmdGCTest(t, "runs tutorial testscript scenarios; run make test-cmd-gc-process for full coverage")
	testscript.Run(t, newTestscriptParams(t))
}

func TestImportMigrateScript(t *testing.T) {
	testscript.Run(t, newTestscriptParams(t, filepath.Join("testdata", "migrate-v2.txtar")))
}

func TestPackV2ImportsScript(t *testing.T) {
	testscript.Run(t, newTestscriptParams(t, filepath.Join("testdata", "pack-v2-imports.txtar")))
}

// TestBdPassthroughWalkUpScript pins gc bd's routing for the walk-up shape,
// which in-process tests cannot reach (test binaries refuse ambient discovery).
func TestBdPassthroughWalkUpScript(t *testing.T) {
	testscript.Run(t, newTestscriptParams(t, filepath.Join("testdata", "bd-passthrough-walkup.txtar")))
}

func newTestscriptParams(t *testing.T, files ...string) testscript.Params {
	params := testscript.Params{
		Dir:         "testdata",
		WorkdirRoot: shortSocketTempDir(t, "gc-testscript-"),
		Setup: func(env *testscript.Env) error {
			gcHome := filepath.Join(env.WorkDir, ".gc-home")
			runtimeDir := filepath.Join(env.WorkDir, ".xdg-runtime")
			if err := os.MkdirAll(gcHome, 0o755); err != nil {
				return err
			}
			if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
				return err
			}
			env.Setenv("GC_HOME", gcHome)
			env.Setenv("XDG_RUNTIME_DIR", runtimeDir)
			return nil
		},
	}
	if len(files) > 0 {
		params.Dir = ""
		params.Files = append([]string(nil), files...)
	}
	return params
}

// --- gc version ---

func TestVersion(t *testing.T) {
	var stdout bytes.Buffer
	code := run([]string{"version"}, &stdout, &bytes.Buffer{})
	if code != 0 {
		t.Errorf("run([version]) = %d, want 0", code)
	}
	if got := strings.TrimSpace(stdout.String()); got != "dev" {
		t.Errorf("stdout = %q, want %q", got, "dev")
	}

	stdout.Reset()
	code = run([]string{"version", "--long"}, &stdout, &bytes.Buffer{})
	if code != 0 {
		t.Errorf("run([version --long]) = %d, want 0", code)
	}
	longOut := stdout.String()
	if !strings.Contains(longOut, "commit:") {
		t.Errorf("stdout missing 'commit:': %q", longOut)
	}
	if !strings.Contains(longOut, "built:") {
		t.Errorf("stdout missing 'built:': %q", longOut)
	}

	stdout.Reset()
	stderr := bytes.Buffer{}
	code = run([]string{"version", "--json"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run([version --json]) = %d, stderr: %s", code, stderr.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	if len(lines) != 1 {
		t.Fatalf("stdout lines = %d, want 1: %q", len(lines), stdout.String())
	}
	var got versionJSONResult
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout.String())
	}
	if got.SchemaVersion != "1" || got.Version != "dev" || got.Commit == "" || got.Date == "" {
		t.Fatalf("version JSON = %+v", got)
	}
}

func TestConfigureTestscriptEnvDefaultsSetsMissingValues(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	t.Setenv("GC_BEADS", "")
	t.Setenv("GC_DOLT", "")

	configureTestscriptEnvDefaults()

	if got := os.Getenv("GC_SESSION"); got != "fake" {
		t.Fatalf("GC_SESSION = %q, want fake", got)
	}
	if got := os.Getenv("GC_BEADS"); got != "file" {
		t.Fatalf("GC_BEADS = %q, want file", got)
	}
	if got := os.Getenv("GC_DOLT"); got != "skip" {
		t.Fatalf("GC_DOLT = %q, want skip", got)
	}
}

func TestConfigureTestscriptEnvDefaultsPreservesOverrides(t *testing.T) {
	t.Setenv("GC_SESSION", "fail")
	t.Setenv("GC_BEADS", "exec:/tmp/custom-beads")
	t.Setenv("GC_DOLT", "run")

	configureTestscriptEnvDefaults()

	if got := os.Getenv("GC_SESSION"); got != "fail" {
		t.Fatalf("GC_SESSION = %q, want fail", got)
	}
	if got := os.Getenv("GC_BEADS"); got != "exec:/tmp/custom-beads" {
		t.Fatalf("GC_BEADS = %q, want explicit override", got)
	}
	if got := os.Getenv("GC_DOLT"); got != "run" {
		t.Fatalf("GC_DOLT = %q, want explicit override", got)
	}
}

// --- findCity ---

// Regression (#6295): a discovery miss from a working directory that has
// been removed must name that directory and say it is gone, so it cannot be
// mistaken for an unscoped read from an unrelated directory.
func TestFindCityFromCwdNonexistentDirNamesIt(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GC_CEILING_DIRECTORIES", root)
	removed := filepath.Join(root, "work")

	_, err := findCityFromCwd(removed)
	if err == nil {
		t.Fatalf("findCityFromCwd(%q) = nil error; want a removed-directory error", removed)
	}
	msg := err.Error()
	for _, want := range []string{"not in a city directory", removed, "no longer exists", "GC_CITY"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error = %q, want it to contain %q", msg, want)
		}
	}
	var gone *cwdGoneError
	if !errors.As(err, &gone) || gone.Dir != removed {
		t.Errorf("errors.As(%v, *cwdGoneError) = %+v, want Dir %q", err, gone, removed)
	}
}

func TestFindCityFromCwdExistingNonCityDirUnchanged(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GC_CEILING_DIRECTORIES", root)
	dir := filepath.Join(root, "plain")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := findCityFromCwd(dir)
	if err == nil {
		t.Fatalf("findCityFromCwd(%q) = nil error; want the no-city error", dir)
	}
	if got, want := err.Error(), "not in a city directory (no city.toml or .gc/ found)"; got != want {
		t.Errorf("error = %q, want %q", got, want)
	}
	var gone *cwdGoneError
	if errors.As(err, &gone) {
		t.Errorf("errors.As(%v, *cwdGoneError) = true, want the generic miss", err)
	}
}

func TestFindCity(t *testing.T) {
	t.Run("canonical", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(dir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", dir, err)
		}
		want := canonicalTestPath(dir)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", dir, got, want)
		}
	})

	// This explicit linked fixture protects the cross-platform discovery
	// invariant. It does not claim a currently reproduced live macOS failure.
	t.Run("canonical_resolves_symlinked_fixture", func(t *testing.T) {
		root := t.TempDir()
		realCity := filepath.Join(root, "real-city")
		if err := os.MkdirAll(filepath.Join(realCity, "nested"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(realCity, "city.toml"), []byte("[workspace]\nname = \"linked\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		linkedCity := filepath.Join(root, "linked-city")
		if err := os.Symlink(realCity, linkedCity); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}

		want := canonicalTestPath(realCity)
		if linkedCity == want {
			t.Fatalf("invalid symlink fixture: linked path %q equals resolved target %q", linkedCity, want)
		}
		start := filepath.Join(linkedCity, "nested")
		got, err := findCity(start)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", start, err)
		}
		if got != want {
			t.Errorf("findCity(%q) = %q, want resolved canonical target %q (not raw link %q)", start, got, want, linkedCity)
		}
	})

	t.Run("found", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(dir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", dir, err)
		}
		if got != dir {
			t.Errorf("findCity(%q) = %q, want %q", dir, got, dir)
		}
	})

	t.Run("nested", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(dir, "sub", "deep")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(nested)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", nested, err)
		}
		if got != dir {
			t.Errorf("findCity(%q) = %q, want %q", nested, got, dir)
		}
	})

	t.Run("parent_canonical_outranks_child_legacy", func(t *testing.T) {
		parent := t.TempDir()
		if err := os.WriteFile(filepath.Join(parent, "city.toml"), []byte("[workspace]\nname = \"parent\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		child := filepath.Join(parent, "child")
		if err := os.MkdirAll(filepath.Join(child, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		nested := filepath.Join(child, "deep")
		if err := os.MkdirAll(nested, 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(nested)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", nested, err)
		}
		want := canonicalTestPath(parent)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", nested, got, want)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		// Pin HOME to the test dir so the discovery ceiling is dir itself.
		// The walk checks dir (no city/runtime found) then stops at the ceiling
		// without climbing into /tmp or $HOME, which may have a live .gc/ on
		// the host (e.g. a running city at /tmp/.gc or $HOME/.gc).
		dir := t.TempDir()
		t.Setenv("HOME", dir)

		_, err := findCity(dir)
		if err == nil {
			t.Fatal("findCity() should fail without city.toml or .gc/")
		}
		if !strings.Contains(err.Error(), "not in a city directory") {
			t.Errorf("error = %q, want 'not in a city directory'", err)
		}
	})

	t.Run("checks_home_ceiling_dir_last", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

		if err := os.WriteFile(filepath.Join(homeDir, "city.toml"), []byte("[workspace]\nname = \"stray\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(homeDir, "project", "deep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(dir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", dir, err)
		}
		want := canonicalTestPath(homeDir)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", dir, got, want)
		}
	})

	t.Run("not_found_ignores_supervisor_home_runtime_root", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

		if err := os.MkdirAll(filepath.Join(homeDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(homeDir, "project", "deep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		_, err := findCity(dir)
		if err == nil {
			t.Fatal("findCity() should fail when only supervisor $HOME/.gc exists")
		}
		if !strings.Contains(err.Error(), "not in a city directory") {
			t.Errorf("error = %q, want 'not in a city directory'", err)
		}
	})

	t.Run("nested_city_below_home_boundary_still_found", func(t *testing.T) {
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

		cityDir := filepath.Join(homeDir, "cities", "alpha")
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte("[workspace]\nname = \"alpha\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(cityDir, "project", "deep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(dir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", dir, err)
		}
		want := canonicalTestPath(cityDir)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", dir, got, want)
		}
	})

	t.Run("city_at_home_is_found", func(t *testing.T) {
		// Repro for the bug where a city installed directly at $HOME
		// (e.g. running as user "gc" with city at /home/gc) was reported
		// as "not in a city directory" because the discovery ceiling
		// fired before the starting dir was checked. The ceiling should
		// only bound upward traversal, not the dir the user is in.
		homeDir := t.TempDir()
		t.Setenv("HOME", homeDir)
		t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

		if err := os.WriteFile(filepath.Join(homeDir, "city.toml"), []byte("[workspace]\nname = \"home-city\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		got, err := findCity(homeDir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", homeDir, err)
		}
		want := canonicalTestPath(homeDir)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", homeDir, got, want)
		}
	})

	t.Run("start_at_home_ceiling_does_not_search_above", func(t *testing.T) {
		root := t.TempDir()
		homeDir := filepath.Join(root, "home")
		if err := os.MkdirAll(homeDir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("HOME", homeDir)
		t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

		if err := os.WriteFile(filepath.Join(root, "city.toml"), []byte("[workspace]\nname = \"root\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := findCity(homeDir)
		if err == nil {
			t.Fatal("findCity() should fail when only an ancestor above $HOME has city.toml")
		}
		if !strings.Contains(err.Error(), "not in a city directory") {
			t.Errorf("error = %q, want 'not in a city directory'", err)
		}
	})

	t.Run("city_at_explicit_ceiling_dir_is_found", func(t *testing.T) {
		// Same idea as city_at_home, but for an explicit
		// GC_CEILING_DIRECTORIES entry.
		root := t.TempDir()
		ceiling := filepath.Join(root, "ceiling")
		if err := os.MkdirAll(ceiling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ceiling, "city.toml"), []byte("[workspace]\nname = \"ceiling-city\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_CEILING_DIRECTORIES", ceiling)

		got, err := findCity(ceiling)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", ceiling, err)
		}
		want := canonicalTestPath(ceiling)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", ceiling, got, want)
		}
	})

	t.Run("start_at_explicit_ceiling_dir_does_not_search_above", func(t *testing.T) {
		root := t.TempDir()
		ceiling := filepath.Join(root, "ceiling")
		if err := os.MkdirAll(ceiling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "city.toml"), []byte("[workspace]\nname = \"root\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_CEILING_DIRECTORIES", ceiling)

		_, err := findCity(ceiling)
		if err == nil {
			t.Fatal("findCity() should fail when only an ancestor above the ceiling has city.toml")
		}
		if !strings.Contains(err.Error(), "not in a city directory") {
			t.Errorf("error = %q, want 'not in a city directory'", err)
		}
	})

	t.Run("checks_explicit_ceiling_dir_last", func(t *testing.T) {
		root := t.TempDir()
		parent := filepath.Join(root, "parent")
		if err := os.MkdirAll(parent, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "city.toml"), []byte("[workspace]\nname = \"parent\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(parent, "child", "deep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_CEILING_DIRECTORIES", parent)

		got, err := findCity(dir)
		if err != nil {
			t.Fatalf("findCity(%q) error: %v", dir, err)
		}
		want := canonicalTestPath(parent)
		if got != want {
			t.Errorf("findCity(%q) = %q, want canonical path %q", dir, got, want)
		}
	})

	t.Run("does_not_search_above_explicit_ceiling_dir", func(t *testing.T) {
		root := t.TempDir()
		ceiling := filepath.Join(root, "ceiling")
		if err := os.MkdirAll(ceiling, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "city.toml"), []byte("[workspace]\nname = \"root\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(ceiling, "child", "deep")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GC_CEILING_DIRECTORIES", ceiling)

		_, err := findCity(dir)
		if err == nil {
			t.Fatal("findCity() should fail when only an ancestor above the ceiling has city.toml")
		}
		if !strings.Contains(err.Error(), "not in a city directory") {
			t.Errorf("error = %q, want 'not in a city directory'", err)
		}
	})
}

// --- resolveCity ---

func TestResolveCityFlag(t *testing.T) {
	t.Run("flag_valid", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		old := cityFlag
		cityFlag = dir
		t.Cleanup(func() { cityFlag = old })

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if canonicalTestPath(got) != canonicalTestPath(dir) {
			t.Errorf("resolveCity() = %q, want %q", got, dir)
		}
	})

	t.Run("flag_no_gc_dir", func(t *testing.T) {
		dir := t.TempDir() // no .gc/ inside
		old := cityFlag
		cityFlag = dir
		t.Cleanup(func() { cityFlag = old })

		_, err := resolveCity()
		if err == nil {
			t.Fatal("resolveCity() should fail without .gc/")
		}
		if !strings.Contains(err.Error(), "not a city directory") {
			t.Errorf("error = %q, want 'not a city directory'", err)
		}
	})

	t.Run("flag_empty_fallback", func(t *testing.T) {
		t.Skip("ga-klo4gz: this subtest's purpose is exercising resolveCity's " +
			"ambient cwd-based fallback (step 10), which is now unconditionally " +
			"refused inside test binaries; an explicit override would make it a " +
			"no-op test rather than a fix")

		// With empty flag, should fall back to cwd-based discovery.
		// Clear GC_CITY so the cwd fallback is actually exercised.
		t.Setenv("GC_CITY", "")
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })

		orig, _ := os.Getwd()
		t.Cleanup(func() { _ = os.Chdir(orig) })
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		// os.Getwd() resolves symlinks (e.g. /var → /private/var on macOS),
		// so compare against the resolved path.
		want, _ := filepath.EvalSymlinks(dir)
		if got != want {
			t.Errorf("resolveCity() = %q, want %q", got, want)
		}
	})

	t.Run("gc_city_env_prefers_real_city_from_worktree", func(t *testing.T) {
		cityDir := t.TempDir()
		workDir := filepath.Join(cityDir, ".gc", "worktrees", "demo", "polecat-1")
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cityDir, "city.toml"),
			[]byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(workDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}

		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })
		t.Setenv("GC_CITY", cityDir)

		orig, _ := os.Getwd()
		t.Cleanup(func() { _ = os.Chdir(orig) })
		if err := os.Chdir(workDir); err != nil {
			t.Fatal(err)
		}

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if canonicalTestPath(got) != canonicalTestPath(cityDir) {
			t.Errorf("resolveCity() = %q, want %q", got, cityDir)
		}
	})

	t.Run("gc_city_path_env_fallback", func(t *testing.T) {
		cityDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}

		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })
		t.Setenv("GC_CITY", "")
		t.Setenv("GC_CITY_PATH", cityDir)

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if canonicalTestPath(got) != canonicalTestPath(cityDir) {
			t.Errorf("resolveCity() = %q, want %q", got, cityDir)
		}
	})

	t.Run("gc_dir_env_fallback", func(t *testing.T) {
		cityDir := t.TempDir()
		workDir := filepath.Join(cityDir, "rigs", "demo")
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}

		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })
		t.Setenv("GC_CITY", "")
		t.Setenv("GC_CITY_PATH", "")
		t.Setenv("GC_CITY_ROOT", "")
		t.Setenv("GC_DIR", workDir)

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if got != cityDir {
			t.Errorf("resolveCity() = %q, want %q", got, cityDir)
		}
	})

	t.Run("gc_city_path_env_fallback", func(t *testing.T) {
		cityDir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}

		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })
		t.Setenv("GC_CITY", "")
		t.Setenv("GC_CITY_PATH", cityDir)

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if got != cityDir {
			t.Errorf("resolveCity() = %q, want %q", got, cityDir)
		}
	})

	t.Run("gc_dir_env_fallback", func(t *testing.T) {
		cityDir := t.TempDir()
		workDir := filepath.Join(cityDir, "rigs", "demo")
		if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(workDir, 0o755); err != nil {
			t.Fatal(err)
		}

		old := cityFlag
		cityFlag = ""
		t.Cleanup(func() { cityFlag = old })
		t.Setenv("GC_CITY", "")
		t.Setenv("GC_CITY_PATH", "")
		t.Setenv("GC_CITY_ROOT", "")
		t.Setenv("GC_DIR", workDir)

		got, err := resolveCity()
		if err != nil {
			t.Fatalf("resolveCity() error: %v", err)
		}
		if got != cityDir {
			t.Errorf("resolveCity() = %q, want %q", got, cityDir)
		}
	})
}

// TestResolveCityRigSiblingWithLegacyGCDir covers the case where GC_DIR
// points at a registered rig directory that happens to have a stale ".gc/"
// runtime root left over from earlier supervisor activity. Without the rig
// registry check, findCity's legacy ".gc/" fallback would return the rig
// dir itself as the "city" — the subsequent loadCityConfig then fails with
// `open .../city.toml: no such file or directory`, draining the agent
// session on first wake. The fix consults the registered rig binding for
// GC_DIR before falling back to walkup so the rig sibling resolves to its
// city instead of a missing city.toml.
func TestResolveCityRigSiblingWithLegacyGCDir(t *testing.T) {
	configureIsolatedRuntimeEnv(t)

	root := shortSocketTempDir(t, "gc-rig-sibling-")
	cityDir := filepath.Join(root, "samtown")
	rigDir := filepath.Join(root, "drops-of-jupyter")
	for _, dir := range []string{cityDir, rigDir} {
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"),
		[]byte("[workspace]\nname = \"samtown\"\n\n[[rigs]]\nname = \"drops-of-jupyter\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityDir, "samtown"); err != nil {
		t.Fatalf("register city: %v", err)
	}
	if err := config.PersistRigSiteBindings(fsys.OSFS{}, cityDir, []config.Rig{
		{Name: "drops-of-jupyter", Path: rigDir},
	}); err != nil {
		t.Fatalf("persist rig binding: %v", err)
	}

	// Save & restore BOTH cityFlag and rigFlag. resolveContext prioritizes
	// --rig at step 3, so a leftover rigFlag from another parallel-safe
	// test would short-circuit the GC_DIR-based path under exercise here
	// and silently invalidate the assertion.
	oldCity, oldRig := cityFlag, rigFlag
	cityFlag = ""
	rigFlag = ""
	t.Cleanup(func() { cityFlag, rigFlag = oldCity, oldRig })
	t.Setenv("GC_CITY", "")
	t.Setenv("GC_CITY_PATH", "")
	t.Setenv("GC_CITY_ROOT", "")
	t.Setenv("GC_RIG", "")
	t.Setenv("GC_DIR", rigDir)

	got, err := resolveCity()
	if err != nil {
		t.Fatalf("resolveCity() error: %v", err)
	}
	if canonicalTestPath(got) != canonicalTestPath(cityDir) {
		t.Errorf("resolveCity() = %q, want %q (registered rig binding should win over rig's stale .gc/ legacy fallback)", got, cityDir)
	}
}

// --- doRigAdd (with fsys.Fake) ---

func TestDoRigAddCreatesDirIfMissing(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	cityPath := t.TempDir()
	rigPath := filepath.Join(t.TempDir(), "newproject") // does not exist yet
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"),
		[]byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigAdd = %d, want 0; stderr: %s", code, stderr.String())
	}
	// Verify the rig directory was created.
	fi, err := os.Stat(rigPath)
	if err != nil {
		t.Fatalf("rig dir not created: %v", err)
	}
	if !fi.IsDir() {
		t.Error("rig path is not a directory")
	}
}

func TestDoRigAddMkdirRigPathFails(t *testing.T) {
	f := fsys.NewFake()
	// rigPath doesn't exist and MkdirAll will fail.
	f.Errors["/projects/myapp"] = fmt.Errorf("permission denied")

	var stderr bytes.Buffer
	code := doRigAdd(f, "/city", "/projects/myapp", nil, "", "", "", false, false, &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doRigAdd = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "permission denied") {
		t.Errorf("stderr = %q, want 'permission denied'", stderr.String())
	}
}

func TestDoRigAddNotADirectory(t *testing.T) {
	f := fsys.NewFake()
	f.Files["/projects/myapp"] = []byte("not a dir") // file, not directory

	var stderr bytes.Buffer
	code := doRigAdd(f, "/city", "/projects/myapp", nil, "", "", "", false, false, &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doRigAdd = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "is not a directory") {
		t.Errorf("stderr = %q, want 'is not a directory'", stderr.String())
	}
}

func TestDoRigAddWithGit(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	// Use real temp dirs so writeAllRoutes (which uses os.MkdirAll) works.
	cityPath := t.TempDir()
	rigPath := filepath.Join(t.TempDir(), "myapp")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rigPath, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"),
		[]byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigAdd = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Detected git repo") {
		t.Errorf("stdout missing 'Detected git repo': %q", out)
	}
	if !strings.Contains(out, "Rig added.") {
		t.Errorf("stdout missing 'Rig added.': %q", out)
	}
}

func TestDoRigAddWithoutGit(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	cityPath := t.TempDir()
	rigPath := filepath.Join(t.TempDir(), "myapp")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"),
		[]byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doRigAdd(fsys.OSFS{}, cityPath, rigPath, nil, "", "", "", false, false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigAdd = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if strings.Contains(out, "Detected git repo") {
		t.Errorf("stdout should not contain 'Detected git repo': %q", out)
	}
	if !strings.Contains(out, "Rig added.") {
		t.Errorf("stdout missing 'Rig added.': %q", out)
	}
}

// --- doRigList (with fsys.Fake) ---

func TestDoRigListConfigLoadFails(t *testing.T) {
	f := fsys.NewFake()
	f.Errors[filepath.Join("/city", "city.toml")] = fmt.Errorf("no such file")

	var stderr bytes.Buffer
	code := doRigList(f, "/city", false, &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doRigList = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no such file") {
		t.Errorf("stderr = %q, want 'no such file'", stderr.String())
	}
}

func TestDoRigListSuccess(t *testing.T) {
	f := fsys.NewFake()
	f.Files["/city/city.toml"] = []byte("[workspace]\nname = \"test-city\"\n\n[[rigs]]\nname = \"alpha\"\n\n[[rigs]]\nname = \"beta\"\n")
	f.Files["/city/.gc/site.toml"] = []byte("[[rig]]\nname = \"alpha\"\npath = \"/projects/alpha\"\n\n[[rig]]\nname = \"beta\"\npath = \"/projects/beta\"\n")

	var stdout, stderr bytes.Buffer
	code := doRigList(f, "/city", false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigList = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "alpha:") {
		t.Errorf("stdout missing 'alpha:': %q", out)
	}
	if !strings.Contains(out, "beta:") {
		t.Errorf("stdout missing 'beta:': %q", out)
	}
}

func TestDoRigListJSON(t *testing.T) {
	f := fsys.NewFake()
	f.Files["/city/city.toml"] = []byte("[workspace]\nname = \"test-city\"\n\n[[rigs]]\nname = \"alpha\"\n")
	f.Files["/city/.gc/site.toml"] = []byte("[[rig]]\nname = \"alpha\"\npath = \"/projects/alpha\"\n")

	var stdout, stderr bytes.Buffer
	code := doRigList(f, "/city", true, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doRigList --json = %d, want 0; stderr: %s", code, stderr.String())
	}
	var result RigListJSON
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("invalid JSON: %v\nraw: %s", err, stdout.String())
	}
	if result.CityPath != "/city" {
		t.Errorf("city_path = %q, want /city", result.CityPath)
	}
	if len(result.Rigs) != 2 {
		t.Fatalf("got %d rigs, want 2", len(result.Rigs))
	}
	if !result.Rigs[0].HQ {
		t.Errorf("first rig should be HQ")
	}
	if result.Rigs[1].Name != "alpha" {
		t.Errorf("second rig name = %q, want alpha", result.Rigs[1].Name)
	}
	if result.Rigs[1].Path != "/projects/alpha" {
		t.Errorf("second rig path = %q, want /projects/alpha", result.Rigs[1].Path)
	}
}

// --- sessionName ---

func TestSessionName(t *testing.T) {
	got := sessionName(nil, "bright-lights", "mayor", "")
	want := "mayor"
	if got != want {
		t.Errorf("sessionName = %q, want %q", got, want)
	}
}

func TestSessionNameTmuxOverride(t *testing.T) {
	// GC_TMUX_SESSION overrides the computed session name, allowing
	// agents inside Docker/K8s containers to target the correct tmux
	// session for metadata (drain, restart).
	t.Setenv("GC_TMUX_SESSION", "agent")
	got := sessionName(nil, "bright-lights", "mayor", "")
	want := "agent"
	if got != want {
		t.Errorf("sessionName with GC_TMUX_SESSION = %q, want %q", got, want)
	}
}

func TestResolveSessionNameWithStore(t *testing.T) {
	store := beads.NewMemStore()

	// Create a session bead for "worker" template.
	b, err := store.Create(beads.Bead{
		Title: "worker",
		Type:  "session",
		Labels: []string{
			"gc:session",
			"template:worker",
		},
		Metadata: map[string]string{
			"template":     "worker",
			"common_name":  "worker",
			"session_name": "s-gc-42",
			"state":        "asleep",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// lookupSessionNameOrLegacy should find the bead-derived name.
	got := lookupSessionNameOrLegacy(store, "city", "worker", "")
	if got != "s-gc-42" {
		t.Errorf("lookupSessionNameOrLegacy(store, worker) = %q, want %q", got, "s-gc-42")
	}

	// With nil store, should fall back to legacy.
	got = lookupSessionNameOrLegacy(nil, "city", "worker", "")
	if got != "worker" {
		t.Errorf("lookupSessionNameOrLegacy(nil, worker) = %q, want %q", got, "worker")
	}

	// sessionNameFromBeadID derivation.
	got = sessionNameFromBeadID(b.ID)
	want := "s-" + strings.ReplaceAll(b.ID, "/", "--")
	if got != want {
		t.Errorf("sessionNameFromBeadID(%q) = %q, want %q", b.ID, got, want)
	}
}

type noBroadSessionNameLookupStore struct {
	*beads.MemStore
	t *testing.T
}

func (s noBroadSessionNameLookupStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	if query.Label == sessionBeadLabel && len(query.Metadata) == 0 {
		s.t.Fatalf("session name lookup used broad session label scan: %+v", query)
	}
	return s.MemStore.List(query)
}

func TestFindSessionNameByTemplateUsesTargetedLookup(t *testing.T) {
	store := noBroadSessionNameLookupStore{MemStore: beads.NewMemStore(), t: t}
	_, err := store.Create(beads.Bead{
		Title:  "worker-pool",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"agent_name":           "worker",
			"template":             "worker",
			"session_name":         "s-pool",
			poolManagedMetadataKey: boolMetadata(true),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"agent_name":   "worker",
			"session_name": "s-worker",
			"state":        "asleep",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := findSessionNameByTemplate(store, "worker")
	if got != "s-worker" {
		t.Fatalf("findSessionNameByTemplate(worker) = %q, want s-worker", got)
	}
}

func TestResolveTemplateSessionBeadIDUsesTargetedLookup(t *testing.T) {
	store := noBroadSessionNameLookupStore{MemStore: beads.NewMemStore(), t: t}
	bead, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"agent_name":   "worker",
			"session_name": "s-worker",
			"state":        "asleep",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	params := &agentBuildParams{
		cityName:   "phase0-city",
		cityPath:   t.TempDir(),
		workspace:  &config.Workspace{Provider: "test-agent"},
		providers:  map[string]config.ProviderSpec{"test-agent": {DisplayName: "Test Agent", Command: "true"}},
		lookPath:   func(string) (string, error) { return filepath.Join("/usr/bin", "true"), nil },
		fs:         fsys.OSFS{},
		beaconTime: time.Unix(0, 0),
		beadNames:  make(map[string]string),
		beadStore:  store,
		stderr:     io.Discard,
	}
	agentCfg := &config.Agent{
		Name:     "worker",
		Provider: "test-agent",
	}

	tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if got := tp.Env["GC_SESSION_ID"]; got != bead.ID {
		t.Fatalf("GC_SESSION_ID = %q, want %q", got, bead.ID)
	}
}

func TestFindSessionNameByTemplate_SkipsClosedBeads(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{"gc:session", "template:worker"},
		Metadata: map[string]string{
			"template":     "worker",
			"common_name":  "worker",
			"session_name": "s-gc-99",
			"state":        "asleep",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Close the bead — it should be skipped.
	if err := store.Close(b.ID); err != nil {
		t.Fatal(err)
	}
	got := findSessionNameByTemplate(store, "worker")
	if got != "" {
		t.Errorf("findSessionNameByTemplate(closed bead) = %q, want empty", got)
	}
}

func TestFindSessionNameByTemplate_SkipsPoolSlotBeads(t *testing.T) {
	store := beads.NewMemStore()
	_, err := store.Create(beads.Bead{
		Title:  "worker-1",
		Type:   "session",
		Labels: []string{"gc:session", "template:worker"},
		Metadata: map[string]string{
			"template":     "worker",
			"common_name":  "worker-1",
			"session_name": "s-gc-50",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Querying for the base template "worker" should NOT match the pool instance.
	got := findSessionNameByTemplate(store, "worker")
	if got != "" {
		t.Errorf("findSessionNameByTemplate(pool_slot bead) = %q, want empty", got)
	}
}

func TestLookupSessionNameOrLegacy_CanonicalSingletonPoolManagedBead(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{
		Title:  "cashmaster/refinery",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:cashmaster/refinery"},
		Metadata: map[string]string{
			"template":             "cashmaster/refinery",
			"agent_name":           "cashmaster/refinery",
			"session_name":         "s-canonical-refinery",
			poolManagedMetadataKey: boolMetadata(true),
		},
	}); err != nil {
		t.Fatal(err)
	}

	got := lookupSessionNameOrLegacy(store, "city", "cashmaster/refinery", "")
	if got != "s-canonical-refinery" {
		t.Fatalf("lookupSessionNameOrLegacy(canonical singleton pool bead) = %q, want s-canonical-refinery", got)
	}
}

func TestFindSessionNameByTemplate_SkipsEmptySessionName(t *testing.T) {
	store := beads.NewMemStore()
	_, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{"gc:session", "template:worker"},
		Metadata: map[string]string{
			"template":    "worker",
			"common_name": "worker",
			// session_name intentionally missing
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := findSessionNameByTemplate(store, "worker")
	if got != "" {
		t.Errorf("findSessionNameByTemplate(empty session_name) = %q, want empty", got)
	}
}

func TestDiscoverSessionBeads_IncludesBeadCreatedSessions(t *testing.T) {
	store := beads.NewMemStore()

	// Create a session bead as if "gc session new" created it.
	_, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "template:helper"},
		Metadata: map[string]string{
			"template":     "helper",
			"session_name": "s-gc-100",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "helper", StartCommand: "echo", MaxActiveSessions: intPtr(1)},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	desired := make(map[string]TemplateParams)
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	if _, ok := desired["s-gc-100"]; !ok {
		t.Errorf("expected bead-created session s-gc-100 in desired state, got keys: %v", mapKeys(desired))
	}
}

func TestDiscoverSessionBeads_SkipsAlreadyDesired(t *testing.T) {
	store := beads.NewMemStore()

	_, err := store.Create(beads.Bead{
		Title:  "helper",
		Type:   "session",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "helper",
			"session_name": "s-gc-100",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "helper"},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	// Pre-populate desired state — bead should be skipped.
	desired := map[string]TemplateParams{
		"s-gc-100": {SessionName: "s-gc-100"},
	}
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	// Should still be exactly 1 entry (not duplicated).
	if len(desired) != 1 {
		t.Errorf("expected 1 desired entry, got %d", len(desired))
	}
}

func TestDiscoverSessionBeads_SkipsNoTemplate(t *testing.T) {
	store := beads.NewMemStore()

	_, err := store.Create(beads.Bead{
		Title:  "orphan",
		Type:   "session",
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"session_name": "s-gc-200",
			"state":        "active",
			// No template metadata
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	desired := make(map[string]TemplateParams)
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	if len(desired) != 0 {
		t.Errorf("expected 0 desired entries for bead without template, got %d", len(desired))
	}
}

func TestDiscoverSessionBeads_SkipsPoolAgentWithZeroDesired(t *testing.T) {
	store := beads.NewMemStore()

	// A polecat pool session bead left over from a previous run.
	_, err := store.Create(beads.Bead{
		Title:  "polecat-1",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "template:polecat"},
		Metadata: map[string]string{
			"template":     "polecat",
			"session_name": "polecat--polecat-1",
			"state":        "stopped",
			"pool_slot":    "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{
				Name:              "polecat",
				StartCommand:      "echo",
				MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(-1),
			},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	// Empty desired = pool eval returned 0 (no work).
	desired := make(map[string]TemplateParams)
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	if len(desired) != 0 {
		t.Errorf("pool agent with 0 desired should not be re-added from stale bead, got %d entries: %v",
			len(desired), mapKeys(desired))
	}
}

func TestDiscoverSessionBeads_IncludesPoolAgentWithDesired(t *testing.T) {
	store := beads.NewMemStore()

	// Two pool session beads — slot 1 and slot 2.
	for _, slot := range []string{"1", "2"} {
		_, err := store.Create(beads.Bead{
			Title:  "polecat-" + slot,
			Type:   "session",
			Labels: []string{sessionBeadLabel, "template:polecat"},
			Metadata: map[string]string{
				"template":     "polecat",
				"session_name": "polecat--polecat-" + slot,
				"state":        "stopped",
				"pool_slot":    slot,
			},
		})
		if err != nil {
			t.Fatal(err)
		}
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{
				Name:              "polecat",
				StartCommand:      "echo",
				MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(-1),
			},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	// Simulate pool eval returning 1 — slot 1 is in desired.
	desired := map[string]TemplateParams{
		"polecat--polecat-1": {TemplateName: "polecat", SessionName: "polecat--polecat-1"},
	}
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	// Slot 1 was already desired (should stay). Slot 2 is stopped and may
	// or may not be included depending on pool discovery logic.
	// Verify slot 1 is still present.
	if _, ok := desired["polecat--polecat-1"]; !ok {
		t.Errorf("slot 1 should remain in desired, got keys: %v", mapKeys(desired))
	}
}

func TestFindSessionNameByTemplate_PrefersAgentNameMatch(t *testing.T) {
	store := beads.NewMemStore()

	// Create a managed agent bead (has agent_name from syncSessionBeads).
	_, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{"gc:session", "agent:worker"},
		Metadata: map[string]string{
			"template":     "worker",
			"agent_name":   "worker",
			"session_name": "s-managed",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create an ad-hoc session bead (no agent_name, from gc session new).
	_, err = store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{"gc:session", "template:worker"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "s-adhoc",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Should prefer the managed bead (agent_name match).
	got := findSessionNameByTemplate(store, "worker")
	if got != "s-managed" {
		t.Errorf("findSessionNameByTemplate with managed + ad-hoc = %q, want s-managed", got)
	}
}

func TestFindSessionNameByTemplate_TemplateMismatchNotFound(t *testing.T) {
	store := beads.NewMemStore()

	// Create a bead with template "worker" but query "myrig/worker".
	_, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{"gc:session", "template:worker"},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "s-gc-99",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Querying for rig-qualified name should NOT match bare template.
	got := findSessionNameByTemplate(store, "myrig/worker")
	if got != "" {
		t.Errorf("findSessionNameByTemplate(myrig/worker) = %q, want empty (template mismatch)", got)
	}
}

func TestFindSessionNameByTemplate_UsesLegacyAgentLabelForPoolInstance(t *testing.T) {
	store := beads.NewMemStore()

	_, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "agent:myrig/worker-1"},
		Metadata: map[string]string{
			"template":     "worker",
			"pool_slot":    "1",
			"session_name": "s-legacy-worker-1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	got := findSessionNameByTemplate(store, "myrig/worker-1")
	if got != "s-legacy-worker-1" {
		t.Errorf("findSessionNameByTemplate(myrig/worker-1) = %q, want s-legacy-worker-1", got)
	}
}

func TestLookupPoolSessionNames_RejectsSharedPrefixSiblingTemplates(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/worker-1"},
			Metadata: map[string]string{
				"template":     "worker",
				"pool_slot":    "1",
				"session_name": "s-worker-1",
			},
		},
		{
			Title:  "worker-supervisor",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel, "agent:frontend/worker-supervisor-1"},
			Metadata: map[string]string{
				"template":     "worker-supervisor",
				"pool_slot":    "1",
				"session_name": "s-worker-supervisor-1",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-1"] != "s-worker-1" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) missing worker-1: %#v", got)
	}
	if _, ok := got["frontend/worker-supervisor-1"]; ok {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) wrongly matched sibling template: %#v", got)
	}
}

func TestLookupPoolSessionNames_AcceptsCanonicalSingletonPoolManagedBead(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "refinery", Dir: "cashmaster", MaxActiveSessions: intPtr(1), ScaleCheck: "printf 1"},
		},
	}
	cfgAgent := &cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "cashmaster/refinery",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:cashmaster/refinery"},
		Metadata: map[string]string{
			"template":             "cashmaster/refinery",
			"agent_name":           "cashmaster/refinery",
			"session_name":         "s-canonical-refinery",
			poolManagedMetadataKey: boolMetadata(true),
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["cashmaster/refinery"] != "s-canonical-refinery" {
		t.Fatalf("lookupPoolSessionNames(canonical singleton) = %#v, want canonical session", got)
	}
	if _, ok := got["cashmaster/refinery-1"]; ok {
		t.Fatalf("lookupPoolSessionNames(canonical singleton) registered phantom slot: %#v", got)
	}
}

func TestLookupPoolSessionNames_PreservesUniqueLegacyLocalSessionNameIdentity(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "worker-5",
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-5"] != "worker-5" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want unique local session_name to recover worker-5", got)
	}
}

func TestLookupPoolSessionNames_DoesNotClaimAmbiguousLegacyLocalSessionNameIdentity(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(5)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "worker",
			"session_name": "worker-5",
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want ambiguous local session_name to stay unresolved", got)
	}
}

func TestLookupPoolSessionNames_PreservesLegacyCommonNameSessionNameIdentity(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"common_name":  "worker",
			"session_name": "worker-5",
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-5"] != "worker-5" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want common_name-only legacy session_name to recover worker-5", got)
	}
}

func TestLookupPoolSessionNames_DoesNotRecoverSessionNameSlotWhenAliasPresent(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/worker",
			"alias":        "stale-worker-alias",
			"session_name": "worker-5",
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want alias-bearing bead to stay unresolved", got)
	}
}

type lookupPoolSessionNameCandidatesStore struct {
	beads.Store
	beads []beads.Bead
}

func (s lookupPoolSessionNameCandidatesStore) List(query beads.ListQuery) ([]beads.Bead, error) {
	var result []beads.Bead
	for _, bead := range s.beads {
		if query.Label != "" {
			matched := false
			for _, label := range bead.Labels {
				if label == query.Label {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		result = append(result, bead)
	}
	return result, nil
}

func TestLookupPoolSessionNames_DoesNotRecoverOwnedPoolSessionNameSlot(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	store := lookupPoolSessionNameCandidatesStore{
		beads: []beads.Bead{
			{
				ID:     "5",
				Title:  "worker",
				Type:   sessionBeadType,
				Status: "open",
				Labels: []string{sessionBeadLabel},
				Metadata: map[string]string{
					"template":     "frontend/worker",
					"session_name": PoolSessionName("frontend/worker", "5"),
				},
			},
		},
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want bead-owned pool session_name to stay unresolved", got)
	}
}

func TestLookupPoolSessionNames_PrefersStampedBeadOverLegacyCollision(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "legacy worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "worker-7",
			},
		},
		{
			Title:  "live worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-live-worker-7",
				"agent_name":   "frontend/worker-7",
				"pool_slot":    "7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-7"] != "s-live-worker-7" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want stamped bead to win the collision", got)
	}
}

func TestLookupPoolSessionNames_DropsAmbiguousLegacyCollision(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "legacy worker a",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "legacy-worker-a",
				"alias":        "frontend/worker-7",
			},
		},
		{
			Title:  "legacy worker b",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "legacy-worker-b",
				"alias":        "frontend/worker-7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if _, ok := got["frontend/worker-7"]; ok {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want ambiguous legacy collision dropped", got)
	}
}

func TestLookupPoolSessionNames_StampedBeadOverridesEarlierAmbiguousLegacyCollision(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
			{Name: "worker", Dir: "backend", MaxActiveSessions: intPtr(1)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "legacy worker a",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "worker-7",
			},
		},
		{
			Title:  "legacy worker b",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "legacy-worker-b",
				"alias":        "frontend/worker-7",
			},
		},
		{
			Title:  "live worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-live-worker-7",
				"agent_name":   "frontend/worker-7",
				"pool_slot":    "7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-7"] != "s-live-worker-7" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want stamped bead to override earlier ambiguous legacy collision", got)
	}
}

func TestLookupPoolSessionNames_PrefersConcreteStampedBeadOverPoolSlotOnlyDuplicate(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "stale duplicate",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-stale-duplicate",
				"pool_slot":    "7",
			},
		},
		{
			Title:  "live worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-live-worker-7",
				"agent_name":   "frontend/worker-7",
				"pool_slot":    "7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-7"] != "s-live-worker-7" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want concrete stamped bead to beat pool_slot-only duplicate", got)
	}
}

func TestLookupPoolSessionNames_PrefersActiveStampedBeadOverCreatingScoreTie(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "creating duplicate",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "a-creating-worker-5",
				"pool_slot":    "5",
				"state":        "creating",
			},
		},
		{
			Title:  "active worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "z-active-worker-5",
				"pool_slot":    "5",
				"state":        "awake",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-5"] != "z-active-worker-5" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want active stamped bead to beat creating duplicate", got)
	}
}

func TestLookupPoolSessionNames_IgnoresFailedCreateIdentity(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
		},
	}
	cfgAgent := &cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "failed create worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "stale-worker-1",
				"agent_name":   "frontend/worker-1",
				"alias":        "frontend/worker-1",
				"pool_slot":    "1",
				"state":        string(sessionpkg.StateFailedCreate),
			},
		},
		{
			Title:  "fresh worker",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "fresh-worker-1",
				"agent_name":   "frontend/worker-1",
				"pool_slot":    "1",
				"state":        "creating",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	got, err := lookupPoolSessionNames(store, cfg, cfgAgent)
	if err != nil {
		t.Fatalf("lookupPoolSessionNames: %v", err)
	}
	if got["frontend/worker-1"] != "fresh-worker-1" {
		t.Fatalf("lookupPoolSessionNames(frontend/worker) = %#v, want failed-create identity ignored", got)
	}
}

func TestResolvePoolSessionRefs_KeepsLowerScoredFallbackCandidate(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(10)},
		},
	}
	agentCfg := cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "stale duplicate",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-stale-worker-7",
				"pool_slot":    "7",
			},
		},
		{
			Title:  "live legacy",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "worker-7",
				"alias":        "frontend/worker-7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}

	refs := resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", runtime.NewFake(), io.Discard)
	var got []string
	for _, ref := range refs {
		if ref.qualifiedInstance == "frontend/worker-7" {
			got = append(got, ref.sessionName)
		}
	}
	wantPrefix := []string{"s-stale-worker-7", "worker-7"}
	if len(got) < len(wantPrefix) || !reflect.DeepEqual(got[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("resolvePoolSessionRefs(frontend/worker-7) = %v, want prefix %v", got, wantPrefix)
	}
}

func TestSelectRunningPoolSessionRefs_PrefersLiveFallbackCandidate(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(10)},
		},
	}
	agentCfg := cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "stale duplicate",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-stale-worker-7",
				"pool_slot":    "7",
			},
		},
		{
			Title:  "live legacy",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "worker-7",
				"alias":        "frontend/worker-7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "worker-7", runtime.Config{Command: "echo"}); err != nil {
		t.Fatal(err)
	}

	refs, err := selectRunningPoolSessionRefs(store, sp, cfg, resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", sp, io.Discard))
	if err != nil {
		t.Fatalf("selectRunningPoolSessionRefs: %v", err)
	}
	if len(refs) != 1 {
		t.Fatalf("selectRunningPoolSessionRefs() returned %d refs, want 1: %#v", len(refs), refs)
	}
	if refs[0].qualifiedInstance != "frontend/worker-7" || refs[0].sessionName != "worker-7" {
		t.Fatalf("selectRunningPoolSessionRefs() = %#v, want frontend/worker-7 -> worker-7", refs)
	}
}

func TestSelectRunningPoolSessionRefs_ReturnsAllLiveCandidatesForLogicalInstance(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(10)},
		},
	}
	agentCfg := cfg.Agents[0]
	for _, bead := range []beads.Bead{
		{
			Title:  "stale duplicate",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"template":     "frontend/worker",
				"session_name": "s-stale-worker-7",
				"pool_slot":    "7",
			},
		},
		{
			Title:  "live legacy",
			Type:   sessionBeadType,
			Labels: []string{sessionBeadLabel},
			Metadata: map[string]string{
				"common_name":  "worker",
				"session_name": "worker-7",
				"alias":        "frontend/worker-7",
			},
		},
	} {
		if _, err := store.Create(bead); err != nil {
			t.Fatal(err)
		}
	}
	sp := runtime.NewFake()
	for _, sessionName := range []string{"s-stale-worker-7", "worker-7"} {
		if err := sp.Start(context.Background(), sessionName, runtime.Config{Command: "echo"}); err != nil {
			t.Fatal(err)
		}
	}

	refs, err := selectRunningPoolSessionRefs(store, sp, cfg, resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", sp, io.Discard))
	if err != nil {
		t.Fatalf("selectRunningPoolSessionRefs: %v", err)
	}
	got := make([]string, 0, len(refs))
	for _, ref := range refs {
		if ref.qualifiedInstance == "frontend/worker-7" {
			got = append(got, ref.sessionName)
		}
	}
	want := []string{"s-stale-worker-7", "worker-7"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("selectRunningPoolSessionRefs(frontend/worker-7) = %v, want %v", got, want)
	}
}

func TestSelectRunningPoolSessionRefs_CanonicalSingletonIncludesStaleBeadBackedSuffix(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(1)},
		},
	}
	agentCfg := cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "stale singleton pool instance",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:frontend/worker-1", "template:frontend/worker"},
		Metadata: map[string]string{
			"template":             "frontend/worker",
			"agent_name":           "frontend/worker-1",
			"session_name":         "s-stale-worker",
			"pool_slot":            "1",
			poolManagedMetadataKey: boolMetadata(true),
			"state":                "active",
		},
	}); err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "s-stale-worker", runtime.Config{Command: "echo"}); err != nil {
		t.Fatal(err)
	}

	refs, err := selectRunningPoolSessionRefs(store, sp, cfg, resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", sp, io.Discard))
	if err != nil {
		t.Fatalf("selectRunningPoolSessionRefs: %v", err)
	}
	for _, ref := range refs {
		if ref.qualifiedInstance == "frontend/worker-1" && ref.sessionName == "s-stale-worker" {
			return
		}
	}
	t.Fatalf("selectRunningPoolSessionRefs() = %#v, want stale bead-backed singleton suffix ref", refs)
}

func TestSelectRunningPoolSessionRefs_ReportsConcreteSessionOnProbeFailure(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(10)},
		},
	}
	refs := []poolSessionRef{{
		qualifiedInstance: "frontend/worker-7",
		sessionName:       "custom-worker-7",
	}}

	_, err := selectRunningPoolSessionRefs(nil, nil, cfg, refs)
	if err == nil {
		t.Fatal("selectRunningPoolSessionRefs() unexpectedly succeeded")
	}
	if !strings.Contains(err.Error(), "custom-worker-7") {
		t.Fatalf("selectRunningPoolSessionRefs() error = %q, want concrete session name", err)
	}
}

func TestResolvePoolSessionRefs_ResolvesBindingQualifiedNamepoolAlias(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{
				Name:          "worker",
				Dir:           "frontend",
				BindingName:   "ops",
				NamepoolNames: []string{"furiosa", "nux"},
			},
		},
	}
	agentCfg := cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "bound themed pool instance",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/ops.worker",
			"session_name": "ops-furiosa-session",
			"alias":        "frontend/ops.furiosa",
			"state":        "awake",
		},
	}); err != nil {
		t.Fatal(err)
	}

	refs := resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", runtime.NewFake(), io.Discard)
	if len(refs) != 1 {
		t.Fatalf("resolvePoolSessionRefs() returned %d refs, want 1: %#v", len(refs), refs)
	}
	if refs[0].qualifiedInstance != "frontend/ops.furiosa" || refs[0].sessionName != "ops-furiosa-session" {
		t.Fatalf("resolvePoolSessionRefs() = %#v, want frontend/ops.furiosa -> ops-furiosa-session", refs)
	}
}

func TestResolvePoolSessionRefs_UsesBoundTemplatePoolSlotForCustomSessionName(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{
				Name:          "worker",
				Dir:           "frontend",
				BindingName:   "ops",
				NamepoolNames: []string{"furiosa", "nux"},
			},
		},
	}
	agentCfg := cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "bound themed pool instance",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/ops.worker",
			"session_name": "custom-ops-furiosa",
			"pool_slot":    "1",
			"state":        "awake",
		},
	}); err != nil {
		t.Fatal(err)
	}

	refs := resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", runtime.NewFake(), io.Discard)
	if len(refs) != 1 {
		t.Fatalf("resolvePoolSessionRefs() returned %d refs, want 1: %#v", len(refs), refs)
	}
	if refs[0].qualifiedInstance != "frontend/ops.furiosa" || refs[0].sessionName != "custom-ops-furiosa" {
		t.Fatalf("resolvePoolSessionRefs() = %#v, want frontend/ops.furiosa -> custom-ops-furiosa", refs)
	}
}

func TestResolvePoolSessionRefs_RewritesTemplateIdentityAgentNameFromPoolSlot(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(10)},
		},
	}
	agentCfg := cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "legacy pool instance",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/worker",
			"agent_name":   "frontend/worker",
			"session_name": "custom-worker-7",
			"pool_slot":    "7",
			"state":        "awake",
		},
	}); err != nil {
		t.Fatal(err)
	}

	refs := resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", runtime.NewFake(), io.Discard)
	for _, ref := range refs {
		if ref.sessionName == "custom-worker-7" {
			if ref.qualifiedInstance != "frontend/worker-7" {
				t.Fatalf("resolvePoolSessionRefs() custom ref = %#v, want frontend/worker-7 -> custom-worker-7", ref)
			}
			return
		}
	}
	t.Fatalf("resolvePoolSessionRefs() = %#v, want custom-worker-7 candidate keyed by frontend/worker-7", refs)
}

func TestResolvePoolSessionRefs_DoesNotRecoverOutOfBoundsAliasOnlyBoundedPoolIdentity(t *testing.T) {
	store := beads.NewMemStore()
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "frontend", MaxActiveSessions: intPtr(5)},
		},
	}
	agentCfg := cfg.Agents[0]
	if _, err := store.Create(beads.Bead{
		Title:  "stale out-of-bounds pool instance",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{
			"template":     "frontend/worker",
			"alias":        "frontend/worker-7",
			"session_name": "custom-worker-7",
			"state":        "awake",
		},
	}); err != nil {
		t.Fatal(err)
	}

	refs := resolvePoolSessionRefs(store, cfg, agentCfg.Name, agentCfg.Dir, scaleParamsFor(&agentCfg), &agentCfg, "test-city", "", runtime.NewFake(), io.Discard)
	for _, ref := range refs {
		if ref.sessionName == "custom-worker-7" {
			t.Fatalf("resolvePoolSessionRefs() unexpectedly kept out-of-bounds ref %#v", ref)
		}
	}
}

func TestDiscoverSessionBeads_RigQualifiedTemplate(t *testing.T) {
	store := beads.NewMemStore()

	// Create a bead with a rig-qualified template (as cmdSessionNew now stores).
	_, err := store.Create(beads.Bead{
		Title:  "worker",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "template:myrig/worker"},
		Metadata: map[string]string{
			"template":     "myrig/worker",
			"session_name": "s-gc-300",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", Dir: "myrig", StartCommand: "echo", MaxActiveSessions: intPtr(1)},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	desired := make(map[string]TemplateParams)
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	if _, ok := desired["s-gc-300"]; !ok {
		t.Errorf("expected rig-qualified bead session s-gc-300 in desired state, got keys: %v", mapKeys(desired))
	}
}

func TestDiscoverSessionBeads_ForkGetsOwnSessionNameInEnv(t *testing.T) {
	store := beads.NewMemStore()

	// Create the primary (managed) session bead — has agent_name, as if
	// syncSessionBeads created it.
	_, err := store.Create(beads.Bead{
		Title:  "overseer",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "agent:overseer"},
		Metadata: map[string]string{
			"template":     "overseer",
			"agent_name":   "overseer",
			"session_name": "s-primary",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create a fork bead — no agent_name, as if "gc session new" created it.
	_, err = store.Create(beads.Bead{
		Title:  "overseer fork",
		Type:   "session",
		Labels: []string{sessionBeadLabel, "template:overseer"},
		Metadata: map[string]string{
			"template":     "overseer",
			"session_name": "s-fork-1",
			"state":        "creating",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "overseer", StartCommand: "echo", MaxActiveSessions: intPtr(1)},
		},
	}
	sp := runtime.NewFake()
	bp := newAgentBuildParams("test", t.TempDir(), cfg, sp, time.Now(), store, io.Discard)

	// Phase 1: the primary should be selected by resolveSessionName.
	desired := make(map[string]TemplateParams)
	// Simulate Phase 1 by adding the primary to desired.
	desired["s-primary"] = TemplateParams{
		SessionName: "s-primary",
		Env:         map[string]string{"GC_SESSION_NAME": "s-primary"},
	}

	// Phase 2: discover the fork.
	discoverSessionBeads(bp, cfg, desired, io.Discard)

	// Fork must be in desired state.
	forkTP, ok := desired["s-fork-1"]
	if !ok {
		t.Fatalf("expected fork s-fork-1 in desired state, got keys: %v", mapKeys(desired))
	}

	// GC_SESSION_NAME must be the fork's own session name, not the primary's.
	if got := forkTP.Env["GC_SESSION_NAME"]; got != "s-fork-1" {
		t.Errorf("fork GC_SESSION_NAME = %q, want %q", got, "s-fork-1")
	}
}

func mapKeys(m map[string]TemplateParams) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// --- gc init (doInit with fsys.Fake) ---

func TestDoInitSuccess(t *testing.T) {
	admitInitSplitBD(t)
	f := fsys.NewFake()
	// No pre-existing files — doInit creates everything from scratch.

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", defaultWizardConfig(), "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Welcome to Gas City!") {
		t.Errorf("stdout missing 'Welcome to Gas City!': %q", out)
	}
	if !strings.Contains(out, "Initialized city") {
		t.Errorf("stdout missing 'Initialized city': %q", out)
	}
	if !strings.Contains(out, "bright-lights") {
		t.Errorf("stdout missing city name: %q", out)
	}
	written, err := config.Parse(f.Files[filepath.Join("/bright-lights", "city.toml")])
	if err != nil {
		t.Fatalf("parsing the written city.toml: %v", err)
	}
	assertBornSplit(t, written)

	// Verify .gc/ and the new city-root conventions were created (no rigs/ — created on demand by gc rig add).
	if !f.Dirs[filepath.Join("/bright-lights", ".gc")] {
		t.Error(".gc/ not created")
	}
	if f.Dirs[filepath.Join("/bright-lights", "rigs")] {
		t.Error("rigs/ should not be created by init")
	}
	for _, dir := range []string{
		"agents",
		"commands",
		"doctor",
		"formulas",
		"orders",
		"template-fragments",
		"overlays",
		"assets",
	} {
		if !f.Dirs[filepath.Join("/bright-lights", dir)] {
			t.Errorf("%s/ not created", dir)
		}
	}
	for _, dir := range []string{"packs", "prompts"} {
		if f.Dirs[filepath.Join("/bright-lights", dir)] {
			t.Errorf("%s/ should not be created by init", dir)
		}
	}

	// Verify only the explicit init agent prompt template was written.
	if _, ok := f.Files[filepath.Join("/bright-lights", "agents", "mayor", "prompt.template.md")]; !ok {
		t.Error("agents/mayor/prompt.template.md not written")
	}
	if _, ok := f.Files[filepath.Join("/bright-lights", "agents", "worker", "prompt.template.md")]; ok {
		t.Error("agents/worker/prompt.template.md should not be written by default init")
	}

	// Verify pack.toml was written.
	packToml := string(f.Files[filepath.Join("/bright-lights", "pack.toml")])
	if !strings.Contains(packToml, `name = "bright-lights"`) {
		t.Errorf("pack.toml missing pack name:\n%s", packToml)
	}
	if !strings.Contains(packToml, "schema = 2") {
		t.Errorf("pack.toml missing schema 2:\n%s", packToml)
	}
	if strings.Contains(packToml, "[[agent]]") {
		t.Errorf("fresh init should not emit inline [[agent]] entries into pack.toml:\n%s", packToml)
	}

	// Verify the composed config loads correctly from pack.toml + city.toml.
	// The mayor comes from the scaffolded agents/<name>/ tree, while the
	// named session still lives in pack.toml. workspace name lives in
	// .gc/site.toml as the machine-local binding.
	cfg, err := loadCityConfigFS(f, filepath.Join("/bright-lights", "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "bright-lights" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q", cfg.ResolvedWorkspaceName, "bright-lights")
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 1 {
		t.Fatalf("len(explicitAgents) = %d, want 1", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("explicitAgents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if !strings.HasSuffix(explicit[0].PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md")) {
		t.Errorf("explicitAgents[0].PromptTemplate = %q, want suffix %q", explicit[0].PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md"))
	}
	if _, ok := f.Files[filepath.Join("/bright-lights", "formulas", "mol-scoped-work.toml")]; ok {
		t.Fatal("doInit should not seed builtin formulas into city-local formulas/")
	}
}

func TestDoInitWritesExpectedTOML(t *testing.T) {
	f := fsys.NewFake()

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", defaultWizardConfig(), "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	// city.toml keeps the runtime-local [workspace] plus the canonical
	// default-rig imports: the gascity template seeds the gc-roles pack (bound
	// "gc") so rigs added to the city inherit the role agents the built-in
	// formulas route to (gascity#3832). Builtin packs compose via pinned
	// [imports] in pack.toml; workspace.name lives in .gc/site.toml.
	got := string(f.Files[filepath.Join("/bright-lights", "city.toml")])
	want := `[workspace]

[defaults]
[defaults.rig]
[defaults.rig.imports]
[defaults.rig.imports.gc]
source = "` + config.PublicGascityRolesPackSource + `"
version = "` + config.PublicGascityPackVersion + `"

# [mail]
# retention_ttl controls how long read messages are retained before purge.
# 0 disables retention; use "168h" for 7 days.
# "7d" is not a valid Go duration.
# It also sets how long a read mail bead stays open before the nudge-mail
# sweep closes it: unset keeps that sweep's own 60m default, while "0"
# disables the close phase too, leaving read mail beads open.
# retention_ttl = "0"
`
	if got != want {
		t.Errorf("city.toml content:\ngot:\n%s\nwant:\n%s", got, want)
	}

	// pack.toml keeps the portable pack metadata, the pinned builtin pack
	// imports (core + bd for the default bd provider), and the named
	// sessions; the fresh mayor scaffold comes from agents/<name>/ discovery,
	// while the control dispatcher is an explicit city-owned alias for the
	// core import's deterministic dispatcher template.
	packGot := string(f.Files[filepath.Join("/bright-lights", "pack.toml")])
	packWant := `[pack]
name = "bright-lights"
schema = 2

[imports]
[imports.bd]
source = "https://github.com/gastownhall/gascity/tree/main/examples/bd"
version = "` + config.BundledPackImportVersion + `"
[imports.core]
source = "https://github.com/gastownhall/gascity/tree/main/internal/bootstrap/packs/core"
version = "` + config.BundledPackImportVersion + `"
[imports.gc]
source = "https://github.com/gastownhall/gascity-packs/tree/main/gascity"
version = "` + config.PublicGascityPackVersion + `"

[[named_session]]
template = "mayor"
mode = "always"
`
	if packGot != packWant {
		t.Errorf("pack.toml content:\ngot:\n%s\nwant:\n%s", packGot, packWant)
	}
}

func TestDoInitGastownWritesCanonicalPackV2Shape(t *testing.T) {
	f := fsys.NewFake()

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", wizardConfig{configName: "gastown", provider: "claude"}, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	cityToml := string(f.Files[filepath.Join("/bright-lights", "city.toml")])
	if strings.Contains(cityToml, "default_rig_includes") {
		t.Fatalf("city.toml should not keep legacy default_rig_includes in fresh init:\n%s", cityToml)
	}
	if !strings.Contains(cityToml, "[defaults.rig.imports.gastown]") {
		t.Fatalf("city.toml missing canonical default-rig import:\n%s", cityToml)
	}

	packToml := string(f.Files[filepath.Join("/bright-lights", "pack.toml")])
	if !strings.Contains(packToml, "[imports.gastown]") || !strings.Contains(packToml, `source = "`+config.PublicGastownPackSource+`"`) {
		t.Fatalf("pack.toml missing gastown import:\n%s", packToml)
	}
	if !strings.Contains(packToml, `version = "`+config.PublicGastownPackVersion+`"`) {
		t.Fatalf("pack.toml missing gastown version pin:\n%s", packToml)
	}
	if strings.Contains(packToml, ".gc/system/packs/gastown") {
		t.Fatalf("pack.toml should not import legacy materialized gastown:\n%s", packToml)
	}
	if strings.Contains(packToml, `append_fragments = ["command-glossary", "operational-awareness"]`) {
		t.Fatalf("pack.toml should not rewrite workspace.global_fragments into append_fragments:\n%s", packToml)
	}
	if !strings.Contains(cityToml, `global_fragments = ["command-glossary", "operational-awareness"]`) {
		t.Fatalf("city.toml should preserve gastown workspace.global_fragments:\n%s", cityToml)
	}

	cfg, err := config.Parse([]byte(cityToml))
	if err != nil {
		t.Fatalf("parsing written city.toml: %v", err)
	}
	if got := cfg.Workspace.GlobalFragments; !reflect.DeepEqual(got, []string{"command-glossary", "operational-awareness"}) {
		t.Fatalf("Workspace.GlobalFragments = %v, want %v", got, []string{"command-glossary", "operational-awareness"})
	}
}

func TestDoInitAlreadyInitialized(t *testing.T) {
	f := fsys.NewFake()
	markFakeCityScaffold(f, "/city")

	var stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "", &bytes.Buffer{}, &stderr, false)
	if code != initExitAlreadyInitialized {
		t.Errorf("doInit = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestCityAlreadyInitializedFSIgnoresSupervisorHomeState(t *testing.T) {
	f := fsys.NewFake()
	f.Dirs[filepath.Join("/home", citylayout.RuntimeRoot)] = true
	f.Files[filepath.Join("/home", citylayout.RuntimeRoot, "events.jsonl")] = nil
	f.Files[filepath.Join("/home", citylayout.RuntimeRoot, "cities.toml")] = []byte("[[city]]\n")

	if cityAlreadyInitializedFS(f, "/home") {
		t.Fatal("cityAlreadyInitializedFS should ignore global supervisor state without a city scaffold")
	}
}

func TestDoInitBootstrapsExistingCityToml(t *testing.T) {
	f := fsys.NewFake()
	original := []byte("[workspace]\nname = \"city\"\n")
	f.Files[filepath.Join("/city", "city.toml")] = original

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "", &stdout, &stderr, false)
	if code != 0 {
		t.Errorf("doInit = %d, want 0; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Bootstrapped city") {
		t.Errorf("stdout = %q, want bootstrap message", stdout.String())
	}
	if got := string(f.Files[filepath.Join("/city", "city.toml")]); got != string(original) {
		t.Errorf("city.toml overwritten:\ngot:\n%s\nwant:\n%s", got, original)
	}
	if !f.Dirs[filepath.Join("/city", ".gc")] {
		t.Error(".gc/ should be created during bootstrap")
	}
	if _, ok := f.Files[filepath.Join("/city", ".gc", "settings.json")]; !ok {
		t.Error(".gc/settings.json should be created during bootstrap")
	}
	if _, ok := f.Files[filepath.Join("/city", "hooks", "claude.json")]; ok {
		t.Error("hooks/claude.json should not be created during bootstrap")
	}
}

func TestDoInitBootstrapWithNameOverride(t *testing.T) {
	f := fsys.NewFake()
	f.Files[filepath.Join("/city", "city.toml")] = []byte("[workspace]\nname = \"old-name\"\n")

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "new-name", &stdout, &stderr, false)
	if code != 0 {
		t.Errorf("doInit = %d, want 0; stderr=%q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "new-name") {
		t.Errorf("stdout = %q, want name override in output", stdout.String())
	}
	data := f.Files[filepath.Join("/city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing updated city.toml: %v", err)
	}
	if cfg.Workspace.Name != "new-name" {
		t.Errorf("Workspace.Name = %q, want %q", cfg.Workspace.Name, "new-name")
	}
}

func TestDoInitMkdirGCFails(t *testing.T) {
	f := fsys.NewFake()
	f.Errors[filepath.Join("/city", ".gc")] = fmt.Errorf("permission denied")

	var stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "", &bytes.Buffer{}, &stderr, false)
	if code != 1 {
		t.Errorf("doInit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "permission denied") {
		t.Errorf("stderr = %q, want 'permission denied'", stderr.String())
	}
}

func TestDoInitWriteFails(t *testing.T) {
	f := fsys.NewFake()
	f.Errors[filepath.Join("/city", "city.toml")] = fmt.Errorf("read-only fs")

	var stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "", &bytes.Buffer{}, &stderr, false)
	if code != 1 {
		t.Errorf("doInit = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "read-only fs") {
		t.Errorf("stderr = %q, want 'read-only fs'", stderr.String())
	}
}

// --- settings.json ---

func TestDoInitCreatesSettings(t *testing.T) {
	f := fsys.NewFake()
	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", defaultWizardConfig(), "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	settingsPath := filepath.Join("/bright-lights", ".gc", "settings.json")
	data, ok := f.Files[settingsPath]
	if !ok {
		t.Fatal(".gc/settings.json not created")
	}
	if len(data) == 0 {
		t.Fatal(".gc/settings.json is empty")
	}
	if _, ok := f.Files[filepath.Join("/bright-lights", "hooks", "claude.json")]; ok {
		t.Fatal("hooks/claude.json should not be created on fresh install")
	}
}

func TestDoInitSettingsIsValidJSON(t *testing.T) {
	f := fsys.NewFake()
	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", defaultWizardConfig(), "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	settingsPath := filepath.Join("/bright-lights", ".gc", "settings.json")
	data := f.Files[settingsPath]

	var parsed map[string]any
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("settings.json is not valid JSON: %v", err)
	}

	// Verify hooks structure exists.
	hooks, ok := parsed["hooks"]
	if !ok {
		t.Fatal("settings.json missing 'hooks' key")
	}
	hookMap, ok := hooks.(map[string]any)
	if !ok {
		t.Fatal("settings.json 'hooks' is not an object")
	}
	for _, event := range []string{"SessionStart", "PreCompact", "UserPromptSubmit"} {
		if _, ok := hookMap[event]; !ok {
			t.Errorf("settings.json missing hook event %q", event)
		}
	}
}

func TestDoInitDoesNotOverwriteExistingSettings(t *testing.T) {
	f := fsys.NewFake()
	// Pre-populate .gc/ and settings.json with custom content.
	// doInit will see .gc/ exists and return "already initialized".
	// So test installClaudeHooks directly instead.
	settingsPath := filepath.Join("/city", "hooks", "claude.json")
	f.Dirs[filepath.Join("/city", "hooks")] = true
	f.Files[settingsPath] = []byte(`{"custom": true}`)

	code := installClaudeHooks(f, "/city", &bytes.Buffer{})
	if code != 0 {
		t.Fatalf("installClaudeHooks = %d, want 0", code)
	}
	got := string(f.Files[settingsPath])
	if !strings.Contains(got, `"custom": true`) {
		t.Errorf("custom hook key was lost: %q", got)
	}
	if !strings.Contains(got, "SessionStart") {
		t.Errorf("default hooks were not merged into hook file: %q", got)
	}
	if runtime := string(f.Files[filepath.Join("/city", ".gc", "settings.json")]); runtime != got {
		t.Errorf("runtime settings were not mirrored from existing hooks file: %q", runtime)
	}
}

// --- settings flag injection ---

func TestSettingsArgsClaude(t *testing.T) {
	dir := t.TempDir()
	runtimeDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(runtimeDir, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := settingsArgs(dir, "claude")
	// Must be absolute so K8s command remapping converts cityPath → /workspace.
	// A relative path breaks agents whose workingDir differs from the city root.
	// Path is quoted to handle spaces in city paths.
	want := fmt.Sprintf("--settings %q", filepath.Join(dir, ".gc", "settings.json"))
	if got != want {
		t.Errorf("settingsArgs(claude) = %q, want %q", got, want)
	}
}

// TestSettingsArgsRemapping verifies that the absolute path produced by
// settingsArgs survives K8s command remapping (strings.ReplaceAll of cityPath
// with /workspace) and resolves to the correct container path.
func TestSettingsArgsRemapping(t *testing.T) {
	dir := t.TempDir()
	runtimeDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "settings.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	sa := settingsArgs(dir, "claude")
	command := "claude " + sa

	// Simulate K8s pod.go remapping: replace cityPath with /workspace.
	remapped := strings.ReplaceAll(command, dir, "/workspace")
	want := fmt.Sprintf("claude --settings %q", "/workspace/.gc/settings.json")
	if remapped != want {
		t.Errorf("remapped command = %q, want %q", remapped, want)
	}
}

func TestSettingsArgsNonClaude(t *testing.T) {
	dir := t.TempDir()
	runtimeDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(runtimeDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "settings.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, provider := range []string{"codex", "gemini", "cursor", "copilot", "amp", "opencode"} {
		got := settingsArgs(dir, provider)
		if got != "" {
			t.Errorf("settingsArgs(%q) = %q, want empty", provider, got)
		}
	}
}

func TestSettingsArgsHookWithoutRuntimeFile(t *testing.T) {
	dir := t.TempDir()
	hooksDir := filepath.Join(dir, "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooksDir, "claude.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	got := settingsArgs(dir, "claude")
	want := fmt.Sprintf("--settings %q", filepath.Join(dir, "hooks", "claude.json"))
	if got != want {
		t.Errorf("settingsArgs(claude, hook only) = %q, want %q", got, want)
	}
}

func TestSettingsArgsMissingFile(t *testing.T) {
	dir := t.TempDir()
	got := settingsArgs(dir, "claude")
	if got != "" {
		t.Errorf("settingsArgs(claude, no file) = %q, want empty", got)
	}
}

// --- runWizard ---

func stubWizardProviderReadiness(t *testing.T, configured ...string) {
	t.Helper()
	configuredSet := make(map[string]bool, len(configured))
	for _, provider := range configured {
		configuredSet[provider] = true
	}
	oldProbe := initProbeProvidersReadiness
	initProbeProvidersReadiness = func(_ context.Context, providers []string, fresh bool) (map[string]api.ReadinessItem, error) {
		if !fresh {
			t.Fatal("wizard provider readiness must use fresh probes")
		}
		out := make(map[string]api.ReadinessItem, len(providers))
		for _, provider := range providers {
			status := api.ProbeStatusNotInstalled
			if configuredSet[provider] {
				status = api.ProbeStatusConfigured
			}
			displayName := provider
			if spec, ok := config.BuiltinProviders()[provider]; ok && spec.DisplayName != "" {
				displayName = spec.DisplayName
			}
			out[provider] = api.ReadinessItem{
				Name:        provider,
				Kind:        api.ProbeKindProvider,
				DisplayName: displayName,
				Status:      status,
			}
		}
		return out, nil
	}
	t.Cleanup(func() { initProbeProvidersReadiness = oldProbe })
}

func TestRunWizardDefaults(t *testing.T) {
	stubWizardProviderReadiness(t, "claude")
	// One configured provider is auto-selected after the template choice.
	stdin := strings.NewReader("\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if !wiz.interactive {
		t.Error("expected interactive = true")
	}
	if wiz.configName != "gascity" {
		t.Errorf("configName = %q, want %q", wiz.configName, "gascity")
	}
	if wiz.defaultProvider != "claude" {
		t.Errorf("defaultProvider = %q, want %q", wiz.defaultProvider, "claude")
	}
	if len(wiz.providers) != 1 || wiz.providers[0] != "claude" {
		t.Errorf("providers = %v, want [claude]", wiz.providers)
	}
	// Verify both prompts were printed.
	out := stdout.String()
	if !strings.Contains(out, "Welcome to Gas City SDK!") {
		t.Errorf("stdout missing welcome message: %q", out)
	}
	if !strings.Contains(out, "Choose a config template:") {
		t.Errorf("stdout missing template prompt: %q", out)
	}
	if !strings.Contains(out, "Choose your coding agent:") {
		t.Errorf("stdout missing agent prompt: %q", out)
	}
}

func TestRunWizardNilStdin(t *testing.T) {
	var stdout bytes.Buffer
	wiz := runWizard(nil, &stdout)

	if wiz.interactive {
		t.Error("expected interactive = false for nil stdin")
	}
	if wiz.configName != "gascity" {
		t.Errorf("configName = %q, want %q", wiz.configName, "gascity")
	}
	if wiz.provider != "" {
		t.Errorf("provider = %q, want empty", wiz.provider)
	}
	// No prompts should be printed.
	if stdout.Len() > 0 {
		t.Errorf("unexpected stdout for nil stdin: %q", stdout.String())
	}
}

func TestRunWizardSelectGemini(t *testing.T) {
	stubWizardProviderReadiness(t, "claude", "codex", "gemini")
	// Default template + Gemini CLI.
	stdin := strings.NewReader("\ngemini\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.defaultProvider != "gemini" {
		t.Errorf("defaultProvider = %q, want %q", wiz.defaultProvider, "gemini")
	}
	if got := strings.Join(wiz.providers, ","); got != "claude,codex,gemini" {
		t.Errorf("providers = %v, want readiness-aware configured set", wiz.providers)
	}
}

func TestRunWizardSelectCodex(t *testing.T) {
	stubWizardProviderReadiness(t, "claude", "codex", "gemini")
	// Default template + Codex by number.
	stdin := strings.NewReader("\n2\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.defaultProvider != "codex" {
		t.Errorf("defaultProvider = %q, want %q", wiz.defaultProvider, "codex")
	}
}

func TestRunWizardCustomTemplate(t *testing.T) {
	// Select custom template → skips agent question, returns minimal config.
	stdin := strings.NewReader("4\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.configName != "custom" {
		t.Errorf("configName = %q, want %q", wiz.configName, "custom")
	}
	if wiz.provider != "" {
		t.Errorf("provider = %q, want empty for custom", wiz.provider)
	}
	if wiz.startCommand != "" {
		t.Errorf("startCommand = %q, want empty for custom", wiz.startCommand)
	}
	// Agent prompt should NOT appear.
	out := stdout.String()
	if strings.Contains(out, "Choose your coding agent:") {
		t.Errorf("stdout should not contain agent prompt for custom template: %q", out)
	}
}

func TestRunWizardGastownTemplate(t *testing.T) {
	stubWizardProviderReadiness(t, "claude")
	// Select gastown template + default agent.
	stdin := strings.NewReader("3\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.configName != "gastown" {
		t.Errorf("configName = %q, want %q", wiz.configName, "gastown")
	}
	if wiz.defaultProvider != "claude" {
		t.Errorf("defaultProvider = %q, want claude", wiz.defaultProvider)
	}
}

func TestRunWizardGastownByName(t *testing.T) {
	stubWizardProviderReadiness(t, "claude")
	stdin := strings.NewReader("gastown\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.configName != "gastown" {
		t.Errorf("configName = %q, want %q", wiz.configName, "gastown")
	}
}

func TestRunWizardTutorialAliasMapsToMinimal(t *testing.T) {
	stubWizardProviderReadiness(t, "claude")
	stdin := strings.NewReader("tutorial\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.configName != "minimal" {
		t.Errorf("configName = %q, want %q", wiz.configName, "minimal")
	}
	if wiz.defaultProvider != "claude" {
		t.Errorf("defaultProvider = %q, want %q", wiz.defaultProvider, "claude")
	}
}

func TestRunWizardRequiresExplicitSelectionWhenMultipleProvidersConfigured(t *testing.T) {
	stubWizardProviderReadiness(t, "claude", "codex")
	stdin := strings.NewReader("\n\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.err == nil {
		t.Fatal("expected error when multiple providers are configured and no default is selected")
	}
}

func TestRunWizardRejectsProviderOutsideReadinessSet(t *testing.T) {
	stubWizardProviderReadiness(t, "claude", "codex", "gemini")
	stdin := strings.NewReader("\ncursor\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.err == nil {
		t.Fatal("expected error for provider not present in readiness-aware choices")
	}
}

func TestRunWizardNoCustomCommandOption(t *testing.T) {
	stubWizardProviderReadiness(t, "claude", "codex", "gemini")
	stdin := strings.NewReader("\n4\n")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	if wiz.err == nil {
		t.Fatal("expected error for non-existent fourth readiness provider")
	}
	if wiz.startCommand != "" {
		t.Errorf("startCommand = %q, want empty", wiz.startCommand)
	}
}

func TestRunWizardEOFStdin(t *testing.T) {
	stubWizardProviderReadiness(t, "claude")
	stdin := strings.NewReader("")
	var stdout bytes.Buffer
	wiz := runWizard(stdin, &stdout)

	// EOF means default for both questions.
	if wiz.configName != "gascity" {
		t.Errorf("configName = %q, want %q", wiz.configName, "gascity")
	}
	if wiz.defaultProvider != "claude" {
		t.Errorf("defaultProvider = %q, want %q", wiz.defaultProvider, "claude")
	}
}

func TestDoInitWithWizardConfig(t *testing.T) {
	admitInitSplitBD(t)
	f := fsys.NewFake()
	wiz := wizardConfig{
		interactive:     true,
		configName:      "minimal",
		defaultProvider: "claude",
		providers:       []string{"claude", "codex"},
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}

	// Verify output message.
	out := stdout.String()
	if !strings.Contains(out, "Created minimal config") {
		t.Errorf("stdout missing wizard message: %q", out)
	}

	// Verify written raw city.toml keeps the provider (runtime-local) and
	// the composed config (city.toml + pack.toml) still surfaces the mayor
	// agent from the scaffolded agents/<name>/ tree.
	data := f.Files[filepath.Join("/bright-lights", "city.toml")]
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if raw.Workspace.Provider != "claude" {
		t.Errorf("Workspace.Provider = %q, want %q", raw.Workspace.Provider, "claude")
	}
	for _, name := range []string{"claude", "codex"} {
		spec, ok := raw.Providers[name]
		if !ok {
			t.Fatalf("city.toml missing provider alias %q:\n%s", name, data)
		}
		if spec.Base == nil || *spec.Base != "builtin:"+name {
			t.Fatalf("providers.%s.base = %v, want builtin:%s", name, spec.Base, name)
		}
	}
	cfg, err := loadCityConfigFS(f, filepath.Join("/bright-lights", "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 1 {
		t.Fatalf("len(explicitAgents) = %d, want 1", len(explicit))
	}
	if explicit[0].Name != "mayor" {
		t.Errorf("explicitAgents[0].Name = %q, want %q", explicit[0].Name, "mayor")
	}
	if !strings.HasSuffix(explicit[0].PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md")) {
		t.Errorf("explicitAgents[0].PromptTemplate = %q, want suffix %q", explicit[0].PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md"))
	}
	// Verify provider appears in TOML.
	if !strings.Contains(string(data), `provider = "claude"`) {
		t.Errorf("city.toml missing provider:\n%s", data)
	}
	packToml := string(f.Files[filepath.Join("/bright-lights", "pack.toml")])
	if strings.Contains(packToml, "[providers.") {
		t.Errorf("pack.toml should not contain generated provider aliases:\n%s", packToml)
	}
}

func TestDoInitWithCustomCommand(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		interactive:  true,
		configName:   "minimal",
		startCommand: "my-agent --auto",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Verify raw city.toml carries start_command and no provider; the
	// composed config then surfaces the mayor agent from convention
	// discovery.
	data := f.Files[filepath.Join("/bright-lights", "city.toml")]
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if raw.Workspace.StartCommand != "my-agent --auto" {
		t.Errorf("Workspace.StartCommand = %q, want %q", raw.Workspace.StartCommand, "my-agent --auto")
	}
	if raw.Workspace.Provider != "" {
		t.Errorf("Workspace.Provider = %q, want empty", raw.Workspace.Provider)
	}
	cfg, err := loadCityConfigFS(f, filepath.Join("/bright-lights", "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	if len(explicitAgents(cfg.Agents)) != 1 {
		t.Fatalf("len(explicitAgents) = %d, want 1", len(explicitAgents(cfg.Agents)))
	}
}

func TestDoInitWithGastownTemplate(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		interactive: true,
		configName:  "gastown",
		provider:    "claude",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/bright-lights", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Verify output message.
	out := stdout.String()
	if !strings.Contains(out, "Created gastown config") {
		t.Errorf("stdout missing gastown message: %q", out)
	}

	// Verify written config has gastown shape.
	data := f.Files[filepath.Join("/bright-lights", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if cfg.Workspace.Provider != "claude" {
		t.Errorf("Workspace.Provider = %q, want %q", cfg.Workspace.Provider, "claude")
	}
	if got := cfg.Workspace.LegacyIncludes(); len(got) != 0 {
		t.Errorf("Workspace.Includes = %v, want none (builtin packs compose via pack.toml imports)", got)
	}
	if len(cfg.Workspace.LegacyDefaultRigIncludes()) != 0 {
		t.Errorf("Workspace.DefaultRigIncludes = %v, want empty", cfg.Workspace.LegacyDefaultRigIncludes())
	}
	// No inline agents.
	if len(cfg.Agents) != 0 {
		t.Errorf("len(Agents) = %d, want 0 (agents come from pack)", len(cfg.Agents))
	}
	packToml := string(f.Files[filepath.Join("/bright-lights", "pack.toml")])
	if !strings.Contains(packToml, "[imports.gastown]") || !strings.Contains(string(data), "[defaults.rig.imports.gastown]") {
		t.Errorf("pack.toml missing gastown pack wiring:\n%s", packToml)
	}
	// Daemon config.
	if cfg.Daemon.PatrolInterval != "30s" {
		t.Errorf("Daemon.PatrolInterval = %q, want %q", cfg.Daemon.PatrolInterval, "30s")
	}
}

func TestDoInitWithCustomTemplate(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		interactive: true,
		configName:  "custom",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/my-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Custom template creates an empty providerless scaffold.
	data := f.Files[filepath.Join("/my-city", "city.toml")]
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if raw.Workspace.Provider != "" {
		t.Errorf("Workspace.Provider = %q, want empty", raw.Workspace.Provider)
	}
	cfg, err := loadCityConfigFS(f, filepath.Join("/my-city", "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 0 {
		t.Fatalf("len(explicitAgents) = %d, want 0", len(explicit))
	}
}

func TestDoInitWithProviderFlagAndBootstrapProfile(t *testing.T) {
	admitInitSplitBD(t)
	f := fsys.NewFake()
	wiz := wizardConfig{
		configName:       "minimal",
		provider:         "codex",
		bootstrapProfile: bootstrapProfileK8sCell,
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/hosted-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, `default provider "codex"`) {
		t.Errorf("stdout missing provider message: %q", out)
	}

	data := f.Files[filepath.Join("/hosted-city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if cfg.Workspace.Provider != "codex" {
		t.Errorf("Workspace.Provider = %q, want %q", cfg.Workspace.Provider, "codex")
	}
	if cfg.API.Bind != "0.0.0.0" {
		t.Errorf("API.Bind = %q, want %q", cfg.API.Bind, "0.0.0.0")
	}
	if cfg.API.Port != config.DefaultAPIPort {
		t.Errorf("API.Port = %d, want %d", cfg.API.Port, config.DefaultAPIPort)
	}
	if !cfg.API.AllowMutations {
		t.Error("API.AllowMutations = false, want true")
	}
	binding := mustLoadTestSiteBinding(t, f, "/hosted-city")
	if binding.WorkspaceName != "hosted-city" {
		t.Fatalf("binding.WorkspaceName = %q, want %q", binding.WorkspaceName, "hosted-city")
	}
}

func TestDoInitWithOpenCodeProviderInstallsWorkspaceHooks(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		configName: "minimal",
		provider:   "opencode",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/open-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	data := f.Files[filepath.Join("/open-city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if cfg.Workspace.Provider != "opencode" {
		t.Errorf("Workspace.Provider = %q, want %q", cfg.Workspace.Provider, "opencode")
	}
	if len(cfg.Workspace.InstallAgentHooks) != 1 || cfg.Workspace.InstallAgentHooks[0] != "opencode" {
		t.Errorf("Workspace.InstallAgentHooks = %v, want [opencode]", cfg.Workspace.InstallAgentHooks)
	}
	if !strings.Contains(string(data), "install_agent_hooks") {
		t.Errorf("city.toml missing install_agent_hooks:\n%s", data)
	}
}

func TestDoInitWithKiroProviderInstallsWorkspaceHooks(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		configName: "minimal",
		provider:   "kiro",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/kiro-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	data := f.Files[filepath.Join("/kiro-city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if cfg.Workspace.Provider != "kiro" {
		t.Errorf("Workspace.Provider = %q, want %q", cfg.Workspace.Provider, "kiro")
	}
	if len(cfg.Workspace.InstallAgentHooks) != 1 || cfg.Workspace.InstallAgentHooks[0] != "kiro" {
		t.Errorf("Workspace.InstallAgentHooks = %v, want [kiro]", cfg.Workspace.InstallAgentHooks)
	}
	if !strings.Contains(string(data), "install_agent_hooks") {
		t.Errorf("city.toml missing install_agent_hooks:\n%s", data)
	}
}

func TestDoInitWithKimiProviderInstallsWorkspaceHooks(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		configName: "minimal",
		provider:   "kimi",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/kimi-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	data := f.Files[filepath.Join("/kimi-city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if cfg.Workspace.Provider != "kimi" {
		t.Errorf("Workspace.Provider = %q, want %q", cfg.Workspace.Provider, "kimi")
	}
	if len(cfg.Workspace.InstallAgentHooks) != 1 || cfg.Workspace.InstallAgentHooks[0] != "kimi" {
		t.Errorf("Workspace.InstallAgentHooks = %v, want [kimi]", cfg.Workspace.InstallAgentHooks)
	}
	if !strings.Contains(string(data), "install_agent_hooks") {
		t.Errorf("city.toml missing install_agent_hooks:\n%s", data)
	}
}

func TestDoInitWithClaudeProviderLeavesWorkspaceHooksEmpty(t *testing.T) {
	f := fsys.NewFake()
	wiz := wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/claude-city", wiz, "", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	data := f.Files[filepath.Join("/claude-city", "city.toml")]
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if len(cfg.Workspace.InstallAgentHooks) != 0 {
		t.Errorf("Workspace.InstallAgentHooks = %v, want empty", cfg.Workspace.InstallAgentHooks)
	}
	if strings.Contains(string(data), "install_agent_hooks") {
		t.Errorf("city.toml unexpectedly contains install_agent_hooks:\n%s", data)
	}
}

func TestInitWizardConfigRejectsUnknownProvider(t *testing.T) {
	if _, err := initWizardConfig("not-a-provider", "", false); err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestCmdInitProviderAcceptsAntigravity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)
	stubInitRemoteImports(t)

	cityPath := filepath.Join(t.TempDir(), "antigravity-city")
	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--provider", "antigravity", "--skip-provider-readiness", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run init --provider antigravity = %d; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing city.toml: %v", err)
	}
	if cfg.Workspace.Provider != "antigravity" {
		t.Errorf("Workspace.Provider = %q, want antigravity", cfg.Workspace.Provider)
	}
	if _, ok := cfg.Providers["antigravity"]; !ok {
		t.Fatalf("Providers = %v, want explicit antigravity alias", cfg.Providers)
	}
}

func TestInitWizardConfigFromFlagsRejectsUnknownTemplate(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("template", "not-a-template"); err != nil {
		t.Fatal(err)
	}
	template, _ := cmd.Flags().GetString("template")
	if _, _, err := initWizardConfigFromFlags(cmd, "", "", nil, template, "", hostedDoltInitOptions{}, false); err == nil {
		t.Fatal("expected error for unknown template")
	}
}

func TestCmdInitTemplateFlagSelectsGastown(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--template", "gastown", "--default-provider", "claude", "--skip-provider-readiness", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run init --template gastown = %d; stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}

	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing city.toml: %v", err)
	}
	if cfg.Workspace.Provider != "claude" {
		t.Errorf("Workspace.Provider = %q, want claude", cfg.Workspace.Provider)
	}
	if _, ok := cfg.Providers["claude"]; !ok {
		t.Fatalf("Providers = %v, want explicit claude alias", cfg.Providers)
	}
	if _, ok := cfg.Defaults.Rig.Imports["gastown"]; !ok {
		t.Fatalf("Defaults.Rig.Imports = %v, want gastown import", cfg.Defaults.Rig.Imports)
	}
	packToml, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(packToml), "[imports.gastown]") {
		t.Fatalf("pack.toml missing gastown import:\n%s", string(packToml))
	}
}

func TestInitWizardConfigFromFlagsDefaultProviderInfersProviders(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("default-provider", "codex"); err != nil {
		t.Fatal(err)
	}
	defaultProvider, _ := cmd.Flags().GetString("default-provider")
	wiz, mode, err := initWizardConfigFromFlags(cmd, "", defaultProvider, nil, "", "", hostedDoltInitOptions{}, false)
	if err != nil {
		t.Fatalf("initWizardConfigFromFlags: %v", err)
	}
	if mode != "provider" {
		t.Fatalf("mode = %q, want provider", mode)
	}
	if wiz.defaultProvider != "codex" || len(wiz.providers) != 1 || wiz.providers[0] != "codex" {
		t.Fatalf("wizard providers = default %q providers %v, want codex/[codex]", wiz.defaultProvider, wiz.providers)
	}
}

func TestInitWizardConfigFromFlagsProvidersCanonicalOrder(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("providers", "gemini,codex"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("providers", "claude"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("default-provider", "codex"); err != nil {
		t.Fatal(err)
	}
	defaultProvider, _ := cmd.Flags().GetString("default-provider")
	providers, _ := cmd.Flags().GetStringArray("providers")
	wiz, _, err := initWizardConfigFromFlags(cmd, "", defaultProvider, providers, "", "", hostedDoltInitOptions{}, false)
	if err != nil {
		t.Fatalf("initWizardConfigFromFlags: %v", err)
	}
	if got := strings.Join(wiz.providers, ","); got != "claude,codex,gemini" {
		t.Fatalf("providers = %v, want canonical readiness order", wiz.providers)
	}
}

func TestInitWizardConfigFromFlagsProvidersRequireDefault(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("providers", "claude,codex"); err != nil {
		t.Fatal(err)
	}
	providers, _ := cmd.Flags().GetStringArray("providers")
	if _, _, err := initWizardConfigFromFlags(cmd, "", "", providers, "", "", hostedDoltInitOptions{}, false); err == nil {
		t.Fatal("expected --providers without --default-provider to fail")
	}
}

func TestInitWizardConfigFromFlagsRejectsProviderListTypo(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("provider", "claude,codex"); err != nil {
		t.Fatal(err)
	}
	provider, _ := cmd.Flags().GetString("provider")
	_, _, err := initWizardConfigFromFlags(cmd, provider, "", nil, "", "", hostedDoltInitOptions{}, false)
	if err == nil {
		t.Fatal("expected deprecated --provider list typo to fail")
	}
	if !strings.Contains(err.Error(), "--providers claude,codex --default-provider") {
		t.Fatalf("error = %v, want targeted --providers guidance", err)
	}
}

func TestInitWizardConfigFromFlagsTemplateCustomRejectsProviders(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if err := cmd.Flags().Set("template", "custom"); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Flags().Set("default-provider", "claude"); err != nil {
		t.Fatal(err)
	}
	template, _ := cmd.Flags().GetString("template")
	defaultProvider, _ := cmd.Flags().GetString("default-provider")
	if _, _, err := initWizardConfigFromFlags(cmd, "", defaultProvider, nil, template, "", hostedDoltInitOptions{}, false); err == nil {
		t.Fatal("expected --template custom with provider flags to fail")
	}
}

func TestInitProviderFlagIsHidden(t *testing.T) {
	cmd := newInitCmd(io.Discard, io.Discard)
	if flag := cmd.Flags().Lookup("provider"); flag == nil || !flag.Hidden {
		t.Fatalf("--provider hidden = %v, want true", flag != nil && flag.Hidden)
	}
}

func TestInitWizardConfigNormalizesBootstrapAliases(t *testing.T) {
	wiz, err := initWizardConfig("codex", "kubernetes", false)
	if err != nil {
		t.Fatalf("initWizardConfig returned error: %v", err)
	}
	if wiz.bootstrapProfile != bootstrapProfileK8sCell {
		t.Errorf("bootstrapProfile = %q, want %q", wiz.bootstrapProfile, bootstrapProfileK8sCell)
	}
}

// --- cmdInitFromTOMLFile ---

func TestCmdInitFromTOMLFileSuccess(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	// Use real temp dirs since cmdInitFromTOMLFile calls initBeads which
	// uses real filesystem via beadsProvider.
	dir := t.TempDir()
	cityPath := filepath.Join(dir, "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(dir, "my-config.toml")
	tomlContent := []byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
name = "placeholder"
provider = "claude"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"

[[agent]]
name = "worker"
min_active_sessions = 0
max_active_sessions = 5
scale_check = "echo 3"
`, "claude"))
	if err := os.WriteFile(src, tomlContent, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFile(fsys.OSFS{}, src, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFile = %d, want 0; stderr: %s", code, stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, "Welcome to Gas City!") {
		t.Errorf("stdout missing welcome: %q", out)
	}
	if !strings.Contains(out, "bright-lights") {
		t.Errorf("stdout missing city name: %q", out)
	}
	if !strings.Contains(out, "my-config.toml") {
		t.Errorf("stdout missing source filename: %q", out)
	}

	// Verify city.toml was written and the composed config carries the
	// expected provider + pack-first agents.
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if raw.Workspace.Provider != "claude" {
		t.Errorf("Workspace.Provider = %q, want %q", raw.Workspace.Provider, "claude")
	}
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "bright-lights" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q (should be overridden)", cfg.ResolvedWorkspaceName, "bright-lights")
	}
	// The builtin core pack contributes the visible control-dispatcher agent;
	// the former maintenance fallback dog remains gone.
	explicit := explicitAgents(cfg.Agents)
	if len(explicit) != 3 {
		t.Fatalf("len(explicitAgents) = %d, want 3", len(explicit))
	}
	explicitByName := make(map[string]config.Agent, len(explicit))
	for _, agent := range explicit {
		explicitByName[agent.Name] = agent
	}
	mayor, ok := explicitByName["mayor"]
	if !ok {
		t.Fatalf("explicitAgents missing mayor: %+v", explicit)
	}
	worker, ok := explicitByName["worker"]
	if !ok {
		t.Fatalf("explicitAgents missing worker: %+v", explicit)
	}
	if _, ok := explicitByName[config.ControlDispatcherAgentName]; !ok {
		t.Fatalf("explicitAgents missing control-dispatcher: %+v", explicit)
	}
	if worker.MaxActiveSessions == nil {
		t.Fatal("worker.MaxActiveSessions is nil, want non-nil")
	}
	if *worker.MaxActiveSessions != 5 {
		t.Errorf("worker.MaxActiveSessions = %d, want 5", *worker.MaxActiveSessions)
	}
	if !strings.HasSuffix(mayor.PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md")) {
		t.Errorf("mayor.PromptTemplate = %q, want suffix %q", mayor.PromptTemplate, filepath.Join("agents", "mayor", "prompt.template.md"))
	}

	packData, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	if !strings.Contains(string(packData), `name = "bright-lights"`) {
		t.Errorf("pack.toml missing pack name:\n%s", packData)
	}
	if _, err := os.Stat(filepath.Join(cityPath, "agents", "mayor", "prompt.template.md")); err != nil {
		t.Errorf("agents/mayor/prompt.template.md missing: %v", err)
	}
	for _, dir := range []string{"packs", "prompts"} {
		if _, err := os.Stat(filepath.Join(cityPath, dir)); !os.IsNotExist(err) {
			t.Errorf("%s/ should not be created by init: %v", dir, err)
		}
	}
}

func TestCmdInitFromTOMLFileMovesRigPathsToSiteBinding(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	cityPath := filepath.Join(dir, "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(dir, "my-config.toml")
	tomlContent := []byte(`[workspace]
name = "placeholder"

[[rigs]]
name = "frontend"
path = "./frontend"
`)
	if err := os.WriteFile(src, tomlContent, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	cityData, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	if strings.Contains(string(cityData), "path =") {
		t.Fatalf("city.toml retained rig path:\n%s", cityData)
	}

	siteData, err := os.ReadFile(filepath.Join(cityPath, ".gc", "site.toml"))
	if err != nil {
		t.Fatalf("reading .gc/site.toml: %v", err)
	}
	for _, want := range []string{`workspace_name = "bright-lights"`, `name = "frontend"`, `path = "./frontend"`} {
		if !strings.Contains(string(siteData), want) {
			t.Fatalf(".gc/site.toml missing %q:\n%s", want, siteData)
		}
	}

	if _, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml")); err != nil {
		t.Fatalf("loading initialized config: %v", err)
	}
}

func TestCmdInitFromTOMLFileNotFound(t *testing.T) {
	f := fsys.NewFake()
	var stderr bytes.Buffer
	code := cmdInitFromTOMLFile(f, "/nonexistent.toml", "/city", &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "reading") {
		t.Errorf("stderr = %q, want reading error", stderr.String())
	}
}

func TestCmdInitFromTOMLFileInvalidTOML(t *testing.T) {
	f := fsys.NewFake()
	dir := t.TempDir()
	src := filepath.Join(dir, "bad.toml")
	if err := os.WriteFile(src, []byte("[[[invalid"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := cmdInitFromTOMLFile(f, src, "/city", &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "parsing") {
		t.Errorf("stderr = %q, want parsing error", stderr.String())
	}
}

func TestCmdInitFromTOMLFileAlreadyInitialized(t *testing.T) {
	f := fsys.NewFake()
	markFakeCityScaffold(f, "/city")

	dir := t.TempDir()
	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src, []byte("[workspace]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := cmdInitFromTOMLFile(f, src, "/city", &bytes.Buffer{}, &stderr)
	if code != initExitAlreadyInitialized {
		t.Errorf("code = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestCmdInitFromTOMLFileAlreadyInitializedByCityToml(t *testing.T) {
	f := fsys.NewFake()
	f.Files[filepath.Join("/city", "city.toml")] = []byte("[workspace]\nname = \"city\"\n")

	dir := t.TempDir()
	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src, []byte("[workspace]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := cmdInitFromTOMLFile(f, src, "/city", &bytes.Buffer{}, &stderr)
	if code != initExitAlreadyInitialized {
		t.Errorf("code = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestCmdInitFromTOMLFilePreservesExistingFiles(t *testing.T) {
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	cityPath := filepath.Join(dir, "city")
	if err := os.MkdirAll(filepath.Join(cityPath, "agents", "mayor"), 0o755); err != nil {
		t.Fatal(err)
	}

	preExistingPack := []byte("[pack]\nname = \"user-authored\"\nschema = 2\nversion = \"9.9.9\"\n")
	preExistingCity := []byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"user-authored\"\nprovider = \"claude\"\n", "claude"))
	preExistingPrompt := []byte("user-authored mayor prompt\n")
	for _, f := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(cityPath, "pack.toml"), preExistingPack},
		{filepath.Join(cityPath, "city.toml"), preExistingCity},
		{filepath.Join(cityPath, "agents", "mayor", "prompt.template.md"), preExistingPrompt},
	} {
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src,
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"from-template\"\nprovider = \"claude\"\n\n[[agent]]\nname = \"mayor\"\nprompt_template = \"prompts/mayor.md\"\n", "claude")),
		0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, true)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	for _, f := range []struct {
		path string
		want []byte
	}{
		{filepath.Join(cityPath, "pack.toml"), preExistingPack},
		{filepath.Join(cityPath, "city.toml"), preExistingCity},
		{filepath.Join(cityPath, "agents", "mayor", "prompt.template.md"), preExistingPrompt},
	} {
		got, err := os.ReadFile(f.path)
		if err != nil {
			t.Fatalf("reading %s: %v", f.path, err)
		}
		if !bytes.Equal(got, f.want) {
			t.Errorf("%s was rewritten under --preserve-existing\n got: %s\nwant: %s", f.path, got, f.want)
		}
	}

	out := stdout.String()
	for _, want := range []string{"Preserved existing pack.toml.", "Preserved existing city.toml."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout missing %q; got:\n%s", want, out)
		}
	}
}

func TestCmdInitFromTOMLFilePreserveExistingLeavesRigSiteBindings(t *testing.T) {
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	cityPath := filepath.Join(dir, "city")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}

	preExistingPack := []byte("[pack]\nname = \"user-authored\"\nschema = 2\n")
	preExistingCity := []byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
provider = "claude"

[[rigs]]
name = "backend"
`, "claude"))
	preExistingSite := []byte(`[[rig]]
name = "backend"
path = "/existing/backend"
`)
	for _, f := range []struct {
		path string
		data []byte
	}{
		{filepath.Join(cityPath, "pack.toml"), preExistingPack},
		{filepath.Join(cityPath, "city.toml"), preExistingCity},
		{filepath.Join(cityPath, ".gc", "site.toml"), preExistingSite},
	} {
		if err := os.WriteFile(f.path, f.data, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src,
		[]byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
name = "from-template"
provider = "claude"

[[rigs]]
name = "frontend"
path = "/template/frontend"
`, "claude")),
		0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, true)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	site, err := config.LoadSiteBinding(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadSiteBinding: %v", err)
	}
	if len(site.Rigs) != 1 || site.Rigs[0].Name != "backend" || site.Rigs[0].Path != "/existing/backend" {
		t.Fatalf("site rig bindings = %#v, want preserved backend binding", site.Rigs)
	}
	siteData, err := os.ReadFile(filepath.Join(cityPath, ".gc", "site.toml"))
	if err != nil {
		t.Fatalf("reading site.toml: %v", err)
	}
	if strings.Contains(string(siteData), "/template/frontend") || strings.Contains(string(siteData), "frontend") {
		t.Fatalf("site.toml picked up template rig binding:\n%s", siteData)
	}
}

func TestCmdInitFromTOMLFilePreserveExistingBlockedByScaffold(t *testing.T) {
	f := fsys.NewFake()
	cityPath := "/city"

	// A fully-initialized runtime scaffold should still cause init to refuse,
	// even with --preserve-existing. Only committed config files are meant to
	// be tolerated; an active runtime indicates the city is already live.
	f.Files[filepath.Join(cityPath, ".gc", "events.jsonl")] = []byte("")
	for _, sub := range []string{"cache", "runtime", "system"} {
		f.Dirs[filepath.Join(cityPath, ".gc", sub)] = true
	}
	f.Dirs[filepath.Join(cityPath, ".gc")] = true

	dir := t.TempDir()
	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src, []byte("[workspace]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(f, src, cityPath, "", &stdout, &stderr, true, true)
	if code != initExitAlreadyInitialized {
		t.Errorf("code = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestWriteInitFile_PreserveExistingStatError(t *testing.T) {
	// When preserve=true, a Stat error that isn't os.IsNotExist must surface
	// to the caller instead of being silently treated as "does not exist".
	f := fsys.NewFake()
	target := "/city/pack.toml"
	f.Errors[target] = errors.New("permission denied")

	wrote, err := writeInitFile(f, target, []byte("new"), true)
	if err == nil {
		t.Fatal("expected error propagation, got nil")
	}
	if wrote {
		t.Errorf("wrote = true on stat error; want false")
	}
	// Must not have attempted to write over the file.
	for _, c := range f.Calls {
		if c.Method == "WriteFile" && c.Path == target {
			t.Errorf("WriteFile called despite stat error; calls=%v", f.Calls)
		}
	}
}

func TestWriteInitFile_PreserveFalseOverwrites(t *testing.T) {
	// When preserve=false, the helper writes unconditionally — even over
	// an existing file — mirroring the pre-flag default behavior.
	f := fsys.NewFake()
	target := "/city/pack.toml"
	f.Files[target] = []byte("existing")

	wrote, err := writeInitFile(f, target, []byte("replacement"), false)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !wrote {
		t.Errorf("wrote = false; want true when preserve=false")
	}
	if got := string(f.Files[target]); got != "replacement" {
		t.Errorf("file contents = %q, want %q", got, "replacement")
	}
}

// TestDoInitPreservesExistingPackToml exercises the wizard-init path
// (`doInit`, not `cmdInitFromTOMLFileWithOptions`) with `preserveExisting=true`
// and a pre-seeded pack.toml. Covers the "Preserved existing pack.toml."
// stdout branch unique to the wizard path.
func TestDoInitPreservesExistingPackToml(t *testing.T) {
	f := fsys.NewFake()
	// Pre-seed pack.toml. No pre-seeded city.toml — that would route
	// doInit into the separate "bootstrap existing" path above the
	// preserve branches and never reach the pack.toml write.
	preExistingPack := []byte("[pack]\nname = \"user-authored\"\nschema = 2\nversion = \"9.9.9\"\n")
	f.Files["/city/pack.toml"] = preExistingPack

	var stdout, stderr bytes.Buffer
	code := doInit(f, "/city", defaultWizardConfig(), "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}
	if got := f.Files["/city/pack.toml"]; !bytes.Equal(got, preExistingPack) {
		t.Errorf("pack.toml was rewritten under preserveExisting=true\n got: %s\nwant: %s", got, preExistingPack)
	}
	if !strings.Contains(stdout.String(), "Preserved existing pack.toml.") {
		t.Errorf("stdout missing preservation log; got:\n%s", stdout.String())
	}
}

// TestCmdInitFromFileWithOptionsUsesCWDWhenArgsEmpty covers the wrapper
// branch that defaults cityPath to the current working directory when no
// positional arg is supplied. The inner `cmdInitFromTOMLFileWithOptions`
// call is exercised by the broader preserve-existing test; this case
// pins the wrapper's default-path behavior itself.
func TestCmdInitFromFileWithOptionsUsesCWDWhenArgsEmpty(t *testing.T) {
	configureIsolatedRuntimeEnv(t)

	old := stdinIsRealTerminal
	stdinIsRealTerminal = func() bool { return true }
	t.Cleanup(func() { stdinIsRealTerminal = old })

	dir := t.TempDir()
	t.Chdir(dir)

	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src,
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"from-template\"\nprovider = \"claude\"\n", "claude")),
		0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := cmdInitFromFileWithOptions(src, nil, "", &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("cmdInitFromFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}
	// Init should have written city.toml into the CWD.
	if _, err := os.Stat(filepath.Join(dir, "city.toml")); err != nil {
		t.Errorf("city.toml not written to CWD: %v", err)
	}
}

func TestRunInitFromFileAlreadyInitializedPropagatesExitCode(t *testing.T) {
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(src, []byte("[workspace]\nname = \"x\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "city")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "system"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".gc", "events.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"init", "--file", src, cityPath}, &stdout, &stderr)
	if code != initExitAlreadyInitialized {
		t.Fatalf("run(init --file ...) = %d, want %d; stderr=%s", code, initExitAlreadyInitialized, stderr.String())
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Fatalf("stderr = %q, want already initialized message", stderr.String())
	}
}

// --- gc init --from tests ---

func TestDoInitFromDirSuccess(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	// Create a minimal source city.
	srcDir := filepath.Join(dir, "my-template")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"template\"\nprovider = \"claude\"\n\n[providers.claude]\nbase = \"builtin:claude\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"template\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "prompts", "mayor.md"), []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	out := stdout.String()
	if !strings.Contains(out, "Welcome to Gas City!") {
		t.Errorf("stdout missing welcome: %q", out)
	}
	if !strings.Contains(out, "bright-lights") {
		t.Errorf("stdout missing city name: %q", out)
	}

	// Verify city.toml keeps runtime-local settings only; machine-local
	// identity lives in .gc/site.toml and pack.toml adopts the target name.
	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if raw.Workspace.Name != "" {
		t.Errorf("Workspace.Name = %q, want empty", raw.Workspace.Name)
	}
	if raw.Workspace.Provider != "claude" {
		t.Errorf("Workspace.Provider = %q, want %q", raw.Workspace.Provider, "claude")
	}

	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "bright-lights" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q", cfg.ResolvedWorkspaceName, "bright-lights")
	}

	packData, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	if !strings.Contains(string(packData), `name = "bright-lights"`) {
		t.Errorf("pack.toml should keep init name aligned with site workspace name, got:\n%s", string(packData))
	}
	if strings.Contains(string(packData), `name = "template"`) {
		t.Errorf("pack.toml should not keep copied source name, got:\n%s", string(packData))
	}

	// Verify files were copied.
	if _, err := os.Stat(filepath.Join(cityPath, "prompts", "mayor.md")); err != nil {
		t.Errorf("prompts/mayor.md not copied: %v", err)
	}

	// Verify .gc/ was created.
	if _, err := os.Stat(filepath.Join(cityPath, ".gc")); err != nil {
		t.Errorf(".gc/ not created: %v", err)
	}
}

// TestDoInitFromDirMaterializesPackOverlayClaudeSettings locks the fix for
// stg-wvpl: pack-overlay universal files (notably .claude/settings.json) must
// be present at the city root by the end of `gc init`. Otherwise the file is
// materialized later, during the first session's tmux/adapter.go:Start, and
// the supervisor's reconcile sees a content drift on .gc/settings.json that
// drains every still-waking session — including ones that never woke yet
// (deacon).
func TestDoInitFromDirMaterializesPackOverlayClaudeSettings(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "packs", "demo", "overlay", ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"template\"\nprovider = \"claude\"\n\n[providers.claude]\nbase = \"builtin:claude\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"template\"\nschema = 2\n\n[imports.demo]\nsource = \"packs/demo\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "packs", "demo", "pack.toml"),
		[]byte("[pack]\nname = \"demo\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	overlayPayload := []byte(`{"permissions":{"allow":["Bash"]}}`)
	overlaySrc := filepath.Join(srcDir, "packs", "demo", "overlay", ".claude", "settings.json")
	if err := os.WriteFile(overlaySrc, overlayPayload, 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	if code := doInitFromDir(srcDir, cityPath, &stdout, &stderr); code != 0 {
		t.Fatalf("doInitFromDir = %d; stderr: %s", code, stderr.String())
	}

	overlayDst := filepath.Join(cityPath, ".claude", "settings.json")
	got, err := os.ReadFile(overlayDst)
	if err != nil {
		t.Fatalf("expected %s materialized at init: %v", overlayDst, err)
	}
	// Compare structurally — the merge layer may re-marshal the JSON, but
	// the overlay's content must be present.
	var gotJSON, wantJSON map[string]any
	if err := json.Unmarshal(got, &gotJSON); err != nil {
		t.Fatalf("parsing materialized override: %v\n%s", err, got)
	}
	if err := json.Unmarshal(overlayPayload, &wantJSON); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Errorf("city .claude/settings.json = %v, want %v", gotJSON, wantJSON)
	}

	// .gc/settings.json must reflect the overlay-merged base — without the
	// fix it would only contain embedded defaults and be re-written on the
	// first reconcile after session-start materialization.
	runtime, err := os.ReadFile(filepath.Join(cityPath, ".gc", "settings.json"))
	if err != nil {
		t.Fatalf("reading runtime settings: %v", err)
	}
	if !strings.Contains(string(runtime), `"Bash"`) {
		t.Errorf("runtime .gc/settings.json missing overlay-provided permission entry, got:\n%s", runtime)
	}
}

func TestResolveCityName(t *testing.T) {
	tests := []struct {
		name         string
		nameOverride string
		sourceName   string
		cityPath     string
		want         string
	}{
		{"override wins over dir", "custom", "", "/path/to/dir", "custom"},
		{"source name beats dir", "", "template-city", "/path/to/dir", "template-city"},
		{"dir basename used as fallback", "", "", "/path/to/dir", "dir"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveCityName(tt.nameOverride, tt.sourceName, tt.cityPath)
			if got != tt.want {
				t.Errorf("resolveCityName(%q, %q, %q) = %q, want %q",
					tt.nameOverride, tt.sourceName, tt.cityPath, got, tt.want)
			}
		})
	}
}

func TestInitNameFlagWithFrom(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	// Create source template directory.
	srcDir := filepath.Join(dir, "template")
	if err := os.MkdirAll(filepath.Join(srcDir, "agents", "mayor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"template\"\nprovider = \"claude\"\n", "claude")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"template\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "agents", "mayor", "agent.toml"),
		[]byte("prompt_template = \"agents/mayor/prompt.template.md\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "agents", "mayor", "prompt.template.md"), []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "target-dir")

	var stdout, stderr bytes.Buffer
	code := doInitFromDirWithOptions(srcDir, cityPath, "my-custom-name", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInitFromDirWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing config: %v", err)
	}
	if raw.Workspace.Name != "" {
		t.Errorf("Workspace.Name = %q, want empty", raw.Workspace.Name)
	}
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "my-custom-name" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q", cfg.ResolvedWorkspaceName, "my-custom-name")
	}
	packData, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	if !strings.Contains(string(packData), `name = "my-custom-name"`) {
		t.Errorf("pack.toml should keep init name aligned with site workspace name, got:\n%s", string(packData))
	}
}

func TestInitNameFlagWithFile(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	tomlFile := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlFile,
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"original\"\nprovider = \"claude\"\n\n[[agent]]\nname = \"mayor\"\nprompt_template = \"prompts/mayor.md\"\n", "claude")), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "target-dir")

	var stdout, stderr bytes.Buffer
	code := cmdInitFromFileWithOptions(tomlFile, []string{cityPath}, "my-file-name", &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("cmdInitFromFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Workspace name now lives in .gc/site.toml (pack-first scaffold), so
	// the effective identity comes from the composed site binding.
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "my-file-name" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q", cfg.ResolvedWorkspaceName, "my-file-name")
	}
}

func TestInitNameFlagWithBareInit(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	cityPath := filepath.Join(dir, "target-dir")

	var stdout, stderr bytes.Buffer
	code := doInit(fsys.OSFS{}, cityPath, wizardConfig{
		configName: "minimal",
		provider:   "claude",
	}, "my-bare-name", &stdout, &stderr, false)
	if code != 0 {
		t.Fatalf("doInit = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Workspace name lives in .gc/site.toml (pack-first scaffold). The
	// resolved identity derives from site binding.
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "my-bare-name" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q", cfg.ResolvedWorkspaceName, "my-bare-name")
	}
	packData, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	if !strings.Contains(string(packData), `name = "my-bare-name"`) {
		t.Errorf("pack.toml should keep init name aligned with site workspace name, got:\n%s", string(packData))
	}
}

func TestInitFromDefaultsToTargetDirBasename(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	// Source has workspace.name = "template" — should NOT propagate.
	srcDir := filepath.Join(dir, "template")
	if err := os.MkdirAll(filepath.Join(srcDir, "agents", "mayor"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"template\"\nprovider = \"claude\"\n", "claude")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"template\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "agents", "mayor", "agent.toml"),
		[]byte("prompt_template = \"agents/mayor/prompt.template.md\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "agents", "mayor", "prompt.template.md"), []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "my-new-city")

	var stdout, stderr bytes.Buffer
	code := doInitFromDirWithOptions(srcDir, cityPath, "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInitFromDirWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing config: %v", err)
	}
	if raw.Workspace.Name != "" {
		t.Errorf("Workspace.Name = %q, want empty", raw.Workspace.Name)
	}
	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading config: %v", err)
	}
	if cfg.ResolvedWorkspaceName != "my-new-city" {
		t.Errorf("ResolvedWorkspaceName = %q, want %q (--from should default to target dir basename)", cfg.ResolvedWorkspaceName, "my-new-city")
	}
	packData, err := os.ReadFile(filepath.Join(cityPath, "pack.toml"))
	if err != nil {
		t.Fatalf("reading pack.toml: %v", err)
	}
	if !strings.Contains(string(packData), `name = "my-new-city"`) {
		t.Errorf("pack.toml should keep init name aligned with site workspace name, got:\n%s", string(packData))
	}
	if strings.Contains(string(packData), `name = "template"`) {
		t.Errorf("pack.toml should not keep copied source name, got:\n%s", string(packData))
	}
}

func TestInitFromCopiesDefaultRigImportsToCityToml(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "template")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
provider = "claude"

[defaults.rig.imports.zeta]
source = "./packs/zeta"

[defaults.rig.imports.alpha]
source = "./packs/alpha"
`, "claude")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"), []byte(`[pack]
name = "template"
schema = 2
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := doInitFromDirWithOptions(srcDir, cityPath, "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInitFromDirWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	cityData, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	cityText := string(cityData)
	zetaIdx := strings.Index(cityText, "[defaults.rig.imports.zeta]")
	alphaIdx := strings.Index(cityText, "[defaults.rig.imports.alpha]")
	if zetaIdx == -1 || alphaIdx == -1 {
		t.Fatalf("city.toml missing copied default rig imports:\n%s", cityText)
	}

	defaultRigImports, err := config.LoadRootPackDefaultRigImports(fsys.OSFS{}, cityPath)
	if err != nil {
		t.Fatalf("LoadRootPackDefaultRigImports: %v", err)
	}
	if len(defaultRigImports) != 2 {
		t.Fatalf("LoadRootPackDefaultRigImports len = %d, want 2", len(defaultRigImports))
	}
	if defaultRigImports[0].Binding != "alpha" || defaultRigImports[1].Binding != "zeta" {
		t.Fatalf("LoadRootPackDefaultRigImports = %v, want [alpha zeta]", []string{
			defaultRigImports[0].Binding,
			defaultRigImports[1].Binding,
		})
	}
}

func TestInitFilePreservesDefaultRigImportsInCityToml(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "source.toml")
	if err := os.WriteFile(src, []byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
provider = "claude"

[defaults.rig.imports.zeta]
source = "./packs/zeta"

[defaults.rig.imports.alpha]
source = "./packs/alpha"
`, "claude")), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	packText := string(mustReadFile(t, filepath.Join(cityPath, "pack.toml")))
	if strings.Contains(packText, "[defaults.rig.imports.") {
		t.Fatalf("pack.toml should not contain default-rig imports:\n%s", packText)
	}

	cityText := string(mustReadFile(t, filepath.Join(cityPath, "city.toml")))
	for _, want := range []string{
		"[defaults.rig.imports.alpha]",
		`source = "./packs/alpha"`,
		"[defaults.rig.imports.zeta]",
		`source = "./packs/zeta"`,
	} {
		if !strings.Contains(cityText, want) {
			t.Fatalf("city.toml missing default-rig import %q:\n%s", want, cityText)
		}
	}
	if _, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml")); err != nil {
		t.Fatalf("LoadWithIncludes written city: %v", err)
	}
}

func TestInitFileKeepsCityOnlyPatchesOutOfPackToml(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "source.toml")
	if err := os.WriteFile(src, []byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
provider = "claude"

[providers.local]
command = "true"

[[agent]]
name = "worker"
provider = "local"

[[rigs]]
name = "app"
path = "app"

[[patches.agent]]
name = "worker"
suspended = true

[[patches.rigs]]
name = "app"
prefix = "ga"

[[patches.providers]]
name = "local"
command = "false"
`, "claude")), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	packText := string(mustReadFile(t, filepath.Join(cityPath, "pack.toml")))
	if !strings.Contains(packText, "[[patches.agent]]") {
		t.Fatalf("pack.toml missing pack-supported agent patch:\n%s", packText)
	}
	for _, forbidden := range []string{"[[patches.rigs]]", "[[patches.providers]]"} {
		if strings.Contains(packText, forbidden) {
			t.Fatalf("pack.toml contains city-only patch %q:\n%s", forbidden, packText)
		}
	}

	cityText := string(mustReadFile(t, filepath.Join(cityPath, "city.toml")))
	for _, want := range []string{"[[patches.rigs]]", `prefix = "ga"`, "[[patches.providers]]", `command = "false"`} {
		if !strings.Contains(cityText, want) {
			t.Fatalf("city.toml missing city-only patch %q:\n%s", want, cityText)
		}
	}
	if strings.Contains(cityText, "[[patches.agent]]") {
		t.Fatalf("city.toml should not contain pack-supported agent patch:\n%s", cityText)
	}
	if _, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml")); err != nil {
		t.Fatalf("LoadWithIncludes written city: %v", err)
	}
}

func TestInitFileRejectsLegacyFormulasDir(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	src := filepath.Join(dir, "source.toml")
	if err := os.WriteFile(src, []byte(`[workspace]
provider = "claude"

[formulas]
dir = "legacy-formulas"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := cmdInitFromTOMLFileWithOptions(fsys.OSFS{}, src, cityPath, "", &stdout, &stderr, true, false)
	if code == 0 {
		t.Fatalf("cmdInitFromTOMLFileWithOptions succeeded, want formulas.dir rejection; stdout: %s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "[formulas].dir is no longer supported") {
		t.Fatalf("stderr missing formulas.dir rejection:\n%s", stderr.String())
	}
	if _, err := os.Stat(filepath.Join(cityPath, "pack.toml")); !os.IsNotExist(err) {
		t.Fatalf("pack.toml should not be written after formulas.dir rejection, err=%v", err)
	}
}

func TestInitFromCopiesLegacyAgentDefaultsAliasToCityToml(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "template")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte(withBuiltinProviderAliasesTOMLForTest(`[workspace]
provider = "claude"

[agents]
append_fragments = ["legacy-footer"]
`, "claude")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"), []byte(`[pack]
name = "template"
schema = 2
`), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := doInitFromDirWithOptions(srcDir, cityPath, "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInitFromDirWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	cityData, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	cityText := string(cityData)
	if !strings.Contains(cityText, "[agent_defaults]") {
		t.Fatalf("city.toml missing canonical [agent_defaults]:\n%s", cityText)
	}

	cfg, err := loadCityConfigFS(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("loading written config: %v", err)
	}
	if got := cfg.AgentDefaults.AppendFragments; len(got) != 1 || got[0] != "legacy-footer" {
		t.Fatalf("AgentDefaults.AppendFragments = %v, want [legacy-footer]", got)
	}
}

func TestInitFromWithoutPackTomlPreservesLegacyWorkspaceIdentity(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()
	srcDir := filepath.Join(dir, "template")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte(withBuiltinProviderAliasesTOMLForTest("[workspace]\nname = \"template\"\nprovider = \"claude\"\n", "claude")), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "bright-lights")
	var stdout, stderr bytes.Buffer
	code := doInitFromDirWithOptions(srcDir, cityPath, "", &stdout, &stderr, true)
	if code != 0 {
		t.Fatalf("doInitFromDirWithOptions = %d, want 0; stderr: %s", code, stderr.String())
	}

	data, err := os.ReadFile(filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("reading city.toml: %v", err)
	}
	raw, err := config.Parse(data)
	if err != nil {
		t.Fatalf("parsing city.toml: %v", err)
	}
	if raw.Workspace.Name != "bright-lights" {
		t.Fatalf("Workspace.Name = %q, want %q", raw.Workspace.Name, "bright-lights")
	}
	if _, err := os.Stat(filepath.Join(cityPath, "pack.toml")); !os.IsNotExist(err) {
		t.Fatalf("pack.toml should not be created for legacy --from templates without a pack manifest")
	}
	if _, err := os.Stat(filepath.Join(cityPath, ".gc", "site.toml")); !os.IsNotExist(err) {
		t.Fatalf(".gc/site.toml should not be written for legacy --from templates without a pack manifest")
	}
}

func TestRewritePackNameInCopiedPackTomlPreservesInlineComment(t *testing.T) {
	out, err := rewritePackNameInCopiedPackToml([]byte(`[pack]
name = "template" # keep me
schema = 2
`), "bright-lights")
	if err != nil {
		t.Fatalf("rewritePackNameInCopiedPackToml: %v", err)
	}
	got := string(out)
	if !strings.Contains(got, `name = "bright-lights" # keep me`) {
		t.Fatalf("rewritePackNameInCopiedPackToml should preserve inline comments, got:\n%s", got)
	}

	var cfg initPackConfig
	if _, err := toml.Decode(got, &cfg); err != nil {
		t.Fatalf("toml.Decode(rewritten pack.toml): %v", err)
	}
	if cfg.Pack.Name != "bright-lights" {
		t.Fatalf("Pack.Name = %q, want %q", cfg.Pack.Name, "bright-lights")
	}
}

func TestRewritePackNameInCopiedPackTomlIgnoresTableLikeLinesInsideMultilineString(t *testing.T) {
	out, err := rewritePackNameInCopiedPackToml([]byte(`[pack]
description = """
[not-a-table]
still description
"""
schema = 2

[agents]
append_fragments = ["legacy-footer"]
`), "bright-lights")
	if err != nil {
		t.Fatalf("rewritePackNameInCopiedPackToml: %v", err)
	}
	got := string(out)
	nameIdx := strings.Index(got, `name = "bright-lights"`)
	if nameIdx == -1 {
		t.Fatalf("rewritten pack.toml missing name:\n%s", got)
	}
	if nameIdx < strings.LastIndex(got, `"""`) {
		t.Fatalf("rewritePackNameInCopiedPackToml inserted name inside multiline string:\n%s", got)
	}
	if agentsIdx := strings.Index(got, "[agents]"); agentsIdx == -1 || nameIdx > agentsIdx {
		t.Fatalf("rewritePackNameInCopiedPackToml inserted name after [agents]:\n%s", got)
	}

	var cfg initPackConfig
	if _, err := toml.Decode(got, &cfg); err != nil {
		t.Fatalf("toml.Decode(rewritten pack.toml): %v", err)
	}
	if cfg.Pack.Name != "bright-lights" {
		t.Fatalf("Pack.Name = %q, want %q", cfg.Pack.Name, "bright-lights")
	}
	if cfg.Pack.Description != "[not-a-table]\nstill description\n" {
		t.Fatalf("Pack.Description = %q, want multiline description preserved", cfg.Pack.Description)
	}
}

func TestDoInitFromDirSkipsGCDir(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	// Source with a .gc/ directory.
	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, ".gc", "agents"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".gc", "state.json"), []byte("state"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	// .gc/ should exist (created fresh by init), but should NOT contain
	// the source's state.json or agents/ subdir.
	if _, err := os.Stat(filepath.Join(cityPath, ".gc", "state.json")); !os.IsNotExist(err) {
		t.Error(".gc/state.json should not have been copied from source")
	}
	if _, err := os.Stat(filepath.Join(cityPath, ".gc", "agents")); !os.IsNotExist(err) {
		t.Error(".gc/agents/ should not have been copied from source")
	}
}

func TestDoInitFromDirSkipsTestFiles(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "gastown_test.go"),
		[]byte("package test"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "helper.go"),
		[]byte("package helper"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	// Test files should be skipped.
	if _, err := os.Stat(filepath.Join(cityPath, "gastown_test.go")); !os.IsNotExist(err) {
		t.Error("gastown_test.go should not have been copied")
	}
	// Non-test Go files should be copied.
	if _, err := os.Stat(filepath.Join(cityPath, "helper.go")); err != nil {
		t.Errorf("helper.go should have been copied: %v", err)
	}
}

func TestDoInitFromDirNoCityToml(t *testing.T) {
	srcDir := t.TempDir() // no city.toml

	var stderr bytes.Buffer
	code := doInitFromDir(srcDir, filepath.Join(t.TempDir(), "dst"), &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "no city.toml") {
		t.Errorf("stderr = %q, want 'no city.toml'", stderr.String())
	}
}

func TestDoInitFromDirAlreadyInitialized(t *testing.T) {
	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "runtime"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc", "system"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".gc", "events.jsonl"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &bytes.Buffer{}, &stderr)
	if code != initExitAlreadyInitialized {
		t.Errorf("code = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestDoInitFromDirAlreadyInitializedByCityToml(t *testing.T) {
	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"),
		[]byte("[workspace]\nname = \"dst\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	var stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &bytes.Buffer{}, &stderr)
	if code != initExitAlreadyInitialized {
		t.Errorf("code = %d, want %d", code, initExitAlreadyInitialized)
	}
	if !strings.Contains(stderr.String(), "already initialized") {
		t.Errorf("stderr = %q, want 'already initialized'", stderr.String())
	}
}

func TestDoInitFromDirPreservesPermissionsForLegacyTopLevelScripts(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(srcDir, "scripts", "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho hello"), 0o755); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	info, err := os.Stat(filepath.Join(cityPath, "scripts", "run.sh"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("permissions = %o, want 755", info.Mode().Perm())
	}
}

func TestDoInitFromDirPreservesRealTopLevelScriptsForPackV2Template(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"src\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(srcDir, "scripts", "run.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\necho hello"), 0o755); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	info, err := os.Stat(filepath.Join(cityPath, "scripts", "run.sh"))
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("permissions = %o, want 755", info.Mode().Perm())
	}
}

func TestDoInitFromDirSkipsLegacyShimScriptsForPackV2Template(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "assets", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"),
		[]byte("[workspace]\nname = \"src\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "pack.toml"),
		[]byte("[pack]\nname = \"src\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	assetScript := filepath.Join(srcDir, "assets", "scripts", "run.sh")
	if err := os.WriteFile(assetScript, []byte("#!/bin/sh\necho hello"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(assetScript, filepath.Join(srcDir, "scripts", "run.sh")); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(dir, "dst")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doInitFromDir(srcDir, cityPath, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doInitFromDir = %d, want 0; stderr: %s", code, stderr.String())
	}

	if _, err := os.Stat(filepath.Join(cityPath, "scripts")); !os.IsNotExist(err) {
		t.Fatalf("legacy top-level scripts/ shim should be skipped for PackV2 templates, stat err=%v", err)
	}
}

func TestInitFromSkip(t *testing.T) {
	tests := []struct {
		relPath string
		isDir   bool
		want    bool
	}{
		{".gc", true, true},
		{".gc/state.json", false, true},
		{filepath.Join(".gc", "agents", "mayor.json"), false, true},
		{filepath.Join(".gc", "prompts"), true, true},
		{filepath.Join(".gc", "prompts", "mayor.md"), false, true},
		{".beads", true, true},
		{filepath.Join(".beads", "metadata.json"), false, true},
		{filepath.Join("rigs", "demo", ".beads"), true, true},
		{filepath.Join("rigs", "demo", ".beads", "metadata.json"), false, true},
		{filepath.Join("rigs", "demo", "config.toml"), false, false},
		{filepath.Join("rigs", "demo", ".beads-backup", "metadata.json"), false, false},
		{"gastown_test.go", false, true},
		{filepath.Join("sub", "foo_test.go"), false, true},
		{"city.toml", false, false},
		{"scripts", true, false},
		{"helper.go", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.relPath, func(t *testing.T) {
			got := initFromSkip(tt.relPath, tt.isDir)
			if got != tt.want {
				t.Errorf("initFromSkip(%q, %v) = %v, want %v", tt.relPath, tt.isDir, got, tt.want)
			}
		})
	}
}

func TestDoInitFromDirExcludesProviderOwnedBeadsState(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_DOLT", "skip")
	configureIsolatedRuntimeEnv(t)

	parent := t.TempDir()
	srcDir := filepath.Join(parent, "template")
	nestedRig := filepath.Join(srcDir, "rigs", "demo")
	for _, dir := range []string{
		filepath.Join(srcDir, ".beads", "provider-runtime"),
		filepath.Join(nestedRig, ".beads", "provider-runtime"),
		filepath.Join(nestedRig, ".beads-backup"),
	} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(nestedRig, "config"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "city.toml"), []byte("[workspace]\nname = \"template\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".beads", "metadata.json"), []byte(`{"backend":"dolt","dolt_mode":"proxied-server"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, ".beads", "provider-runtime", "state"), []byte("provider-owned"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedRig, "config", "rig.toml"), []byte("ordinary rig config"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedRig, ".beads", "provider-runtime", "state"), []byte("stale nested provider state"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nestedRig, ".beads-backup", "metadata.json"), []byte("user backup"), 0o644); err != nil {
		t.Fatal(err)
	}

	cityPath := filepath.Join(parent, "city")
	var stdout, stderr bytes.Buffer
	if code := doInitFromDir(srcDir, cityPath, &stdout, &stderr); code != 0 {
		t.Fatalf("doInitFromDir = %d; stderr: %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(cityPath, ".beads")); !os.IsNotExist(err) {
		t.Fatalf("provider-owned .beads state was copied, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(cityPath, "rigs", "demo", ".beads")); !os.IsNotExist(err) {
		t.Fatalf("nested provider-owned .beads state was copied, stat err = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(cityPath, "rigs", "demo", "config", "rig.toml")); err != nil || string(got) != "ordinary rig config" {
		t.Fatalf("ordinary nested rig content = %q, %v; want it copied", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(cityPath, "rigs", "demo", ".beads-backup", "metadata.json")); err != nil || string(got) != "user backup" {
		t.Fatalf("near-name .beads-backup content = %q, %v; want it copied", got, err)
	}
}

func TestInitFromSkipForSource(t *testing.T) {
	dir := t.TempDir()
	v1Dir := filepath.Join(dir, "v1")
	if err := os.MkdirAll(v1Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1Dir, "city.toml"),
		[]byte("[workspace]\nname = \"legacy\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v1Dir, "pack.toml"),
		[]byte("[pack]\nname = \"legacy\"\nschema = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	v2RealDir := filepath.Join(dir, "v2-real")
	if err := os.MkdirAll(filepath.Join(v2RealDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2RealDir, "city.toml"),
		[]byte("[workspace]\nname = \"modern\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2RealDir, "pack.toml"),
		[]byte("[pack]\nname = \"modern\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2RealDir, "scripts", "run.sh"),
		[]byte("#!/bin/sh\necho hello\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	v2ShimDir := filepath.Join(dir, "v2-shim")
	if err := os.MkdirAll(filepath.Join(v2ShimDir, "assets", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(v2ShimDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ShimDir, "city.toml"),
		[]byte("[workspace]\nname = \"modern\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ShimDir, "pack.toml"),
		[]byte("[pack]\nname = \"modern\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	shimTarget := filepath.Join(v2ShimDir, "assets", "scripts", "run.sh")
	if err := os.WriteFile(shimTarget, []byte("#!/bin/sh\necho shim\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shimTarget, filepath.Join(v2ShimDir, "scripts", "run.sh")); err != nil {
		t.Fatal(err)
	}

	v2ForeignDir := filepath.Join(dir, "v2-foreign")
	if err := os.MkdirAll(filepath.Join(v2ForeignDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ForeignDir, "city.toml"),
		[]byte("[workspace]\nname = \"modern\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ForeignDir, "pack.toml"),
		[]byte("[pack]\nname = \"modern\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	foreignTarget := filepath.Join(dir, "foreign", "run.sh")
	if err := os.MkdirAll(filepath.Dir(foreignTarget), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreignTarget, []byte("#!/bin/sh\necho foreign\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(foreignTarget, filepath.Join(v2ForeignDir, "scripts", "run.sh")); err != nil {
		t.Fatal(err)
	}

	v2ManagedDir := filepath.Join(dir, "v2-managed")
	if err := os.MkdirAll(filepath.Join(v2ManagedDir, "assets", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(v2ManagedDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ManagedDir, "city.toml"),
		[]byte("[workspace]\nname = \"modern\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2ManagedDir, "pack.toml"),
		[]byte("[pack]\nname = \"modern\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	managedTarget := filepath.Join(v2ManagedDir, "assets", "scripts", "run.sh")
	if err := os.WriteFile(managedTarget, []byte("#!/bin/sh\necho managed\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(managedTarget, filepath.Join(v2ManagedDir, "scripts", "custom-run.sh")); err != nil {
		t.Fatal(err)
	}

	v2IncludedPackShimDir := filepath.Join(dir, "v2-include-shim")
	if err := os.MkdirAll(filepath.Join(v2IncludedPackShimDir, "packs", "base", "assets", "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(v2IncludedPackShimDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2IncludedPackShimDir, "city.toml"),
		[]byte("[workspace]\nname = \"modern\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2IncludedPackShimDir, "pack.toml"),
		[]byte("[pack]\nname = \"modern\"\nschema = 2\n\n[imports.base]\nsource = \"packs/base\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(v2IncludedPackShimDir, "packs", "base", "pack.toml"),
		[]byte("[pack]\nname = \"base\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	includedShimTarget := filepath.Join(v2IncludedPackShimDir, "packs", "base", "assets", "scripts", "run.sh")
	if err := os.WriteFile(includedShimTarget, []byte("#!/bin/sh\necho include\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(includedShimTarget, filepath.Join(v2IncludedPackShimDir, "scripts", "run.sh")); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		srcDir  string
		relPath string
		isDir   bool
		want    bool
	}{
		{name: "legacy keeps top-level scripts", srcDir: v1Dir, relPath: "scripts", isDir: true, want: false},
		{name: "packv2 preserves real top-level scripts", srcDir: v2RealDir, relPath: "scripts", isDir: true, want: false},
		{name: "packv2 skips only legacy shim scripts", srcDir: v2ShimDir, relPath: "scripts", isDir: true, want: true},
		{name: "packv2 skips legacy shim scripts backed by included packs", srcDir: v2IncludedPackShimDir, relPath: "scripts", isDir: true, want: true},
		{name: "packv2 preserves user-managed symlink relayout", srcDir: v2ManagedDir, relPath: "scripts", isDir: true, want: false},
		{name: "packv2 preserves foreign symlink tree", srcDir: v2ForeignDir, relPath: "scripts", isDir: true, want: false},
		{name: "packv2 still skips .gc", srcDir: v2ShimDir, relPath: ".gc", isDir: true, want: true},
		{name: "packv2 still skips tests", srcDir: v2ShimDir, relPath: "helper_test.go", isDir: false, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := initFromSkipForSource(tt.srcDir)(tt.relPath, tt.isDir)
			if got != tt.want {
				t.Errorf("initFromSkipForSource(%q)(%q, %v) = %v, want %v", tt.srcDir, tt.relPath, tt.isDir, got, tt.want)
			}
		})
	}
}

func TestSourceTemplatePackSchemaFSUsesProvidedFS(t *testing.T) {
	fs := fsys.NewFake()
	fs.Files["/src/pack.toml"] = []byte("[pack]\nname = \"modern\"\nschema = 2\n")

	if got := sourceTemplatePackSchemaFS(fs, "/src"); got != 2 {
		t.Fatalf("sourceTemplatePackSchemaFS() = %d, want 2", got)
	}
}

func TestInitFromSkipForSourceFSUsesProvidedLegacyOrigins(t *testing.T) {
	srcDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(srcDir, "scripts"), 0o755); err != nil {
		t.Fatal(err)
	}
	shimTarget := filepath.Join(srcDir, "assets", "scripts", "run.sh")
	if err := os.Symlink(shimTarget, filepath.Join(srcDir, "scripts", "run.sh")); err != nil {
		t.Fatal(err)
	}

	fs := fsys.NewFake()
	fs.Files[filepath.Join(srcDir, "pack.toml")] = []byte("[pack]\nname = \"modern\"\nschema = 2\n")
	fs.Files[filepath.Join(srcDir, "assets", "scripts", "run.sh")] = []byte("#!/bin/sh\necho shim\n")
	fs.Dirs[filepath.Join(srcDir, "assets")] = true
	fs.Dirs[filepath.Join(srcDir, "assets", "scripts")] = true

	if got := initFromSkipForSourceFS(fs, srcDir)("scripts", true); !got {
		t.Fatalf("initFromSkipForSourceFS() should skip legacy shim scripts when assets/scripts only exists in provided FS")
	}
}

// --- gc stop (doStop with runtime.Fake) ---

func TestDoStopOneAgentRunning(t *testing.T) {
	sp := runtime.NewFake()
	_ = sp.Start(context.Background(), "mayor", runtime.Config{})

	var stdout, stderr bytes.Buffer
	code := doStop([]string{"mayor"}, sp, nil, nil, 0, events.Discard, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doStop = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Stopped agent 'mayor'") {
		t.Errorf("stdout missing stop message: %q", out)
	}
	if !strings.Contains(out, "City stopped.") {
		t.Errorf("stdout missing 'City stopped.': %q", out)
	}
}

func TestDoStopNoAgents(t *testing.T) {
	sp := runtime.NewFake()
	var stdout, stderr bytes.Buffer
	code := doStop(nil, sp, nil, nil, 0, events.Discard, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doStop = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "City stopped.") {
		t.Errorf("stdout missing 'City stopped.': %q", out)
	}
	// Should not contain any "Stopped agent" messages.
	if strings.Contains(out, "Stopped agent") {
		t.Errorf("stdout should not contain 'Stopped agent' with no agents: %q", out)
	}
}

func TestDoStopAgentNotRunning(t *testing.T) {
	sp := runtime.NewFake()
	// "mayor" not started in provider — IsRunning returns false.

	var stdout, stderr bytes.Buffer
	code := doStop([]string{"mayor"}, sp, nil, nil, 0, events.Discard, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doStop = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "City stopped.") {
		t.Errorf("stdout missing 'City stopped.': %q", out)
	}
	// Should not contain "Stopped agent" since session wasn't running.
	if strings.Contains(out, "Stopped agent") {
		t.Errorf("stdout should not contain 'Stopped agent' for non-running session: %q", out)
	}
}

func TestDoStopMultipleAgents(t *testing.T) {
	sp := runtime.NewFake()
	_ = sp.Start(context.Background(), "mayor", runtime.Config{})
	_ = sp.Start(context.Background(), "worker", runtime.Config{})

	var stdout, stderr bytes.Buffer
	code := doStop([]string{"mayor", "worker"}, sp, nil, nil, 0, events.Discard, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doStop = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Stopped agent 'mayor'") {
		t.Errorf("stdout missing stop message for mayor: %q", out)
	}
	if !strings.Contains(out, "Stopped agent 'worker'") {
		t.Errorf("stdout missing stop message for worker: %q", out)
	}
	if !strings.Contains(out, "City stopped.") {
		t.Errorf("stdout missing 'City stopped.': %q", out)
	}
}

func TestDoStop_UsesDependencyAwareOrdering(t *testing.T) {
	sp := newGatedStopProvider()
	for _, name := range []string{"db", "api", "worker"} {
		if err := sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.City{
		Agents: []config.Agent{
			{Name: "worker", MaxActiveSessions: intPtr(1), DependsOn: []string{"api"}},
			{Name: "api", MaxActiveSessions: intPtr(1), DependsOn: []string{"db"}},
			{Name: "db"},
		},
	}

	var stdout, stderr bytes.Buffer
	done := make(chan int, 1)
	go func() {
		done <- doStop([]string{"db", "api", "worker"}, sp, cfg, nil, 0, events.Discard, &stdout, &stderr)
	}()

	firstWave := sp.waitForStops(t, 1)
	if !containsAll(firstWave, "worker") {
		t.Fatalf("first stop wave = %v, want worker", firstWave)
	}
	sp.ensureNoFurtherStop(t)
	sp.release("worker")

	secondWave := sp.waitForStops(t, 1)
	if !containsAll(secondWave, "api") {
		t.Fatalf("second stop wave = %v, want api", secondWave)
	}
	sp.release("api")

	thirdWave := sp.waitForStops(t, 1)
	if !containsAll(thirdWave, "db") {
		t.Fatalf("third stop wave = %v, want db", thirdWave)
	}
	sp.release("db")

	var code int
	awaitCond(t, func() bool {
		select {
		case code = <-done:
			return true
		default:
			return false
		}
	}, "doStop finishing")
	if code != 0 {
		t.Fatalf("doStop = %d, want 0; stderr: %s", code, stderr.String())
	}
}

func TestDoStopBrokenRuntimeFailsClosed(t *testing.T) {
	sp := runtime.NewFailFake() // ListRunning and Stop fail; IsRunning is false

	var stdout, stderr bytes.Buffer
	code := doStop([]string{"mayor"}, sp, nil, nil, 0, events.Discard, &stdout, &stderr)
	// The runtime could not be listed, so gc stop cannot know that nothing is
	// running: it must not report success.
	if code != 1 {
		t.Fatalf("doStop = %d, want 1 for an unlistable runtime; stderr: %s", code, stderr.String())
	}
	if strings.Contains(stdout.String(), "City stopped.") {
		t.Errorf("stdout reported City stopped. for an unlistable runtime: %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "gc stop: listing sessions: session unavailable") {
		t.Errorf("stderr = %q, want the listing failure", stderr.String())
	}
}

// --- doAgentAdd (with fsys.Fake) ---

func TestDoAgentAddSuccess(t *testing.T) {
	f := v2CityWithPack(t)

	var stdout, stderr bytes.Buffer
	code := doAgentAdd(f, "/city", "worker", "", "", false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doAgentAdd = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stderr.Len() > 0 {
		t.Errorf("unexpected stderr: %q", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Scaffolded agent 'worker'") {
		t.Errorf("stdout = %q, want scaffold message", stdout.String())
	}

	// Verify the scaffolded agent directory is visible through config load.
	if _, ok := f.Files[filepath.Join("/city", "agents", "worker", "prompt.template.md")]; !ok {
		t.Fatal("agents/worker/prompt.template.md not written")
	}
	got, err := loadCityConfigFS(f, filepath.Join("/city", "city.toml"))
	if err != nil {
		t.Fatalf("loadCityConfigFS: %v", err)
	}
	explicit := explicitAgents(got.Agents)
	found := false
	for _, a := range explicit {
		if a.Name != "worker" {
			continue
		}
		found = true
		if !strings.HasSuffix(a.PromptTemplate, "agents/worker/prompt.template.md") {
			t.Errorf("Agents[worker].PromptTemplate = %q, want canonical agent scaffold path", a.PromptTemplate)
		}
	}
	if !found {
		t.Fatalf("explicit agents = %#v, want worker scaffold", explicit)
	}
}

func TestDoAgentAddDuplicate(t *testing.T) {
	f := v2CityWithPack(t)

	var stdout, stderr bytes.Buffer
	if code := doAgentAdd(f, "/city", "dupe", "", "", false, &stdout, &stderr); code != 0 {
		t.Fatalf("first doAgentAdd = %d, want 0; stderr: %s", code, stderr.String())
	}
	stderr.Reset()
	stdout.Reset()
	if code := doAgentAdd(f, "/city", "dupe", "", "", false, &stdout, &stderr); code != 1 {
		t.Errorf("second doAgentAdd = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "already exists") {
		t.Errorf("stderr = %q, want 'already exists'", stderr.String())
	}
}

func TestDoAgentAddLoadFails(t *testing.T) {
	f := fsys.NewFake()
	f.Files[filepath.Join("/city", "city.toml")] = []byte(`[workspace]
name = "test"
`)

	var stderr bytes.Buffer
	code := doAgentAdd(f, "/city", "worker", "", "", false, &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doAgentAdd = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "city directory with pack.toml") {
		t.Errorf("stderr = %q, want pack.toml city requirement", stderr.String())
	}
}

// --- doAgentAdd with --prompt-template ---

// --- mergeEnv ---

func TestMergeEnvNil(t *testing.T) {
	got := mergeEnv(nil, nil)
	if got != nil {
		t.Errorf("mergeEnv(nil, nil) = %v, want nil", got)
	}
}

func TestMergeEnvSingle(t *testing.T) {
	got := mergeEnv(map[string]string{"A": "1"})
	if got["A"] != "1" {
		t.Errorf("got[A] = %q, want %q", got["A"], "1")
	}
}

func TestMergeEnvOverride(t *testing.T) {
	got := mergeEnv(
		map[string]string{"A": "base", "B": "keep"},
		map[string]string{"A": "override", "C": "new"},
	)
	if got["A"] != "override" {
		t.Errorf("got[A] = %q, want %q (later map wins)", got["A"], "override")
	}
	if got["B"] != "keep" {
		t.Errorf("got[B] = %q, want %q", got["B"], "keep")
	}
	if got["C"] != "new" {
		t.Errorf("got[C] = %q, want %q", got["C"], "new")
	}
}

func TestMergeEnvProviderEnvFlowsThrough(t *testing.T) {
	// Simulate what cmd_start does: provider env + GC_AGENT.
	providerEnv := map[string]string{"OPENCODE_PERMISSION": `{"*":"allow"}`}
	got := mergeEnv(providerEnv, map[string]string{"GC_AGENT": "worker"})
	if got["OPENCODE_PERMISSION"] != `{"*":"allow"}` {
		t.Errorf("provider env lost: %v", got)
	}
	if got["GC_AGENT"] != "worker" {
		t.Errorf("GC_AGENT lost: %v", got)
	}
}

// --- resolveAgentChoice ---

func TestResolveAgentChoiceEmpty(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	got := resolveAgentChoice("", order, builtins, len(order)+1)
	if got != order[0] {
		t.Errorf("resolveAgentChoice('') = %q, want %q", got, order[0])
	}
}

func TestResolveAgentChoiceByNumber(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	got := resolveAgentChoice("2", order, builtins, len(order)+1)
	if got != order[1] {
		t.Errorf("resolveAgentChoice('2') = %q, want %q", got, order[1])
	}
}

func TestResolveAgentChoiceByDisplayName(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	got := resolveAgentChoice("Gemini CLI", order, builtins, len(order)+1)
	if got != "gemini" {
		t.Errorf("resolveAgentChoice('Gemini CLI') = %q, want %q", got, "gemini")
	}
}

func TestResolveAgentChoiceByKey(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	got := resolveAgentChoice("amp", order, builtins, len(order)+1)
	if got != "amp" {
		t.Errorf("resolveAgentChoice('amp') = %q, want %q", got, "amp")
	}
}

func TestResolveAgentChoiceOutOfRange(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	customNum := len(order) + 1

	for _, input := range []string{"0", "-1", "99", fmt.Sprintf("%d", customNum)} {
		got := resolveAgentChoice(input, order, builtins, customNum)
		if got != "" {
			t.Errorf("resolveAgentChoice(%q) = %q, want empty", input, got)
		}
	}
}

func TestResolveAgentChoiceUnknown(t *testing.T) {
	order := config.BuiltinProviderOrder()
	builtins := config.BuiltinProviders()
	got := resolveAgentChoice("vim", order, builtins, len(order)+1)
	if got != "" {
		t.Errorf("resolveAgentChoice('vim') = %q, want empty", got)
	}
}

func TestDoAgentAddWithPromptTemplate(t *testing.T) {
	f := v2CityWithPack(t)
	f.Files[filepath.Join("/city", "templates", "worker.md")] = []byte("prompt")

	var stdout, stderr bytes.Buffer
	code := doAgentAdd(f, "/city", "worker", "templates/worker.md", "", false, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doAgentAdd = %d, want 0; stderr: %s", code, stderr.String())
	}

	got, ok := f.Files[filepath.Join("/city", "agents", "worker", "prompt.template.md")]
	if !ok {
		t.Fatal("agents/worker/prompt.template.md missing")
	}
	if string(got) != "prompt" {
		t.Errorf("prompt.template.md = %q, want copied prompt", got)
	}
	cfg2, err := loadCityConfigFS(f, filepath.Join("/city", "city.toml"))
	if err != nil {
		t.Fatalf("loadCityConfigFS: %v", err)
	}
	explicit := explicitAgents(cfg2.Agents)
	found := false
	for _, a := range explicit {
		if a.Name == "worker" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("explicit agents = %#v, want worker", explicit)
	}
}

// --- gc prime tests ---

func TestDoPrimeWithKnownAgent(t *testing.T) {
	// Set up a temp city with a mayor agent that has a prompt_template.
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are the mayor. Plan and delegate work.\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "mayor.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	// Chdir into the city so findCity works.
	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"mayor"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != promptContent {
		t.Errorf("stdout = %q, want %q", stdout.String(), promptContent)
	}
}

func TestDoPrimeUsesGCAgentEnv(t *testing.T) {
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are the mayor. Plan and delegate work.\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "mayor.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "mayor")

	var stdout, stderr bytes.Buffer
	code := doPrime(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != promptContent {
		t.Errorf("stdout = %q, want %q", stdout.String(), promptContent)
	}
}

func TestDoPrimeWithDiscoveredCityAgent(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("[pack]\nname = \"backstage\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "agents", "ada"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are Ada.\n"
	if err := os.WriteFile(filepath.Join(dir, "agents", "ada", "prompt.template.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"ada"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != promptContent {
		t.Errorf("stdout = %q, want %q", stdout.String(), promptContent)
	}
}

func TestDoPrimeWithUnknownAgent(t *testing.T) {
	// Set up a temp city with a mayor agent.
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"nonexistent"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0", code)
	}
	if stdout.String() != defaultPrimePrompt {
		t.Errorf("stdout = %q, want default prompt", stdout.String())
	}
}

// TestDoPrimeStrictUnknownAgent verifies --strict returns a non-zero exit
// code and writes a descriptive error to stderr when the named agent is
// not in the city config. Regression test for #445.
func TestDoPrimeStrictUnknownAgent(t *testing.T) {
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"nonexistent"}, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, unknown agent) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if stdout.String() == defaultPrimePrompt {
		t.Errorf("strict mode should not emit default prompt, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), `agent "nonexistent" not found`) {
		t.Errorf("stderr = %q, want to contain 'agent \"nonexistent\" not found'", stderr.String())
	}
}

// TestDoPrimeStrictKnownAgent verifies --strict does NOT error when the
// agent exists and has a renderable prompt.
func TestDoPrimeStrictKnownAgent(t *testing.T) {
	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "mayor prompt content"
	if err := os.WriteFile(filepath.Join(promptDir, "mayor.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, false, true)
	if code != 0 {
		t.Fatalf("doPrimeWithMode(strict=true, known agent) = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), promptContent) {
		t.Errorf("stdout = %q, want to contain %q", stdout.String(), promptContent)
	}
}

// TestDoPrimeStrictNoCity verifies --strict errors when no city config
// can be resolved, rather than silently emitting the default prompt.
func TestDoPrimeStrictNoCity(t *testing.T) {
	dir := t.TempDir()
	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"anyname"}, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, no city) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if stdout.String() == defaultPrimePrompt {
		t.Errorf("strict mode should not emit default prompt when no city, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), "no city config") {
		t.Errorf("stderr = %q, want to contain 'no city config'", stderr.String())
	}
}

// TestDoPrimeStrictNoAgentName verifies --strict errors when no agent name
// is available from args, GC_ALIAS, or GC_AGENT.
func TestDoPrimeStrictNoAgentName(t *testing.T) {
	t.Setenv("GC_ALIAS", "")
	t.Setenv("GC_AGENT", "")

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, no name) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "--strict requires an agent name") {
		t.Errorf("stderr = %q, want to contain '--strict requires an agent name'", stderr.String())
	}
}

// TestDoPrimeStrictAgentWithEmptyPromptTemplate verifies that a
// single-session agent with no prompt_template configured — a supported
// config shape — falls through to the default prompt even under --strict,
// rather than being reported as an error. Strict is for debugging typos
// and template mistakes, not for rejecting valid minimal configs.
func TestDoPrimeStrictAgentWithEmptyPromptTemplate(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Agent is in the config but has no prompt_template and isn't a pool
	// or compiler-v2 agent. Non-strict emits defaultPrimePrompt.
	toml := `[workspace]
name = "test-city"

[daemon]
formula_v2 = false

[[agent]]
name = "mayor"
max_active_sessions = 1
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, false, true)
	if code != 0 {
		t.Fatalf("doPrimeWithMode(strict=true, agent without prompt_template) = %d, want 0 (supported config); stderr: %s", code, stderr.String())
	}
	if stdout.String() != defaultPrimePrompt {
		t.Errorf("stdout = %q, want defaultPrimePrompt (agent without prompt_template should fall through)", stdout.String())
	}
}

// TestDoPrimeStrictMissingTemplateFile verifies --strict errors with a
// distinct, diagnostic message when the agent's prompt_template points
// at a file that doesn't exist. This is the error case renderPrompt
// silently swallows by returning "", which strict mode needs to surface
// with the underlying stat reason.
func TestDoPrimeStrictMissingTemplateFile(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/does-not-exist.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, missing template file) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if stdout.String() == defaultPrimePrompt {
		t.Errorf("strict mode should not emit default prompt when template file missing, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), `prompt_template "prompts/does-not-exist.md"`) {
		t.Errorf("stderr = %q, want to reference the missing template path", stderr.String())
	}
}

func TestDoPrimeStrictAbsoluteTemplatePath(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptDir := t.TempDir()
	promptPath := filepath.Join(promptDir, "mayor.md")
	if err := os.WriteFile(promptPath, []byte("absolute mayor prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := fmt.Sprintf(`[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = %q
`, promptPath)
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, false, true)
	if code != 0 {
		t.Fatalf("doPrimeWithMode(strict=true, absolute template path) = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != "absolute mayor prompt" {
		t.Errorf("stdout = %q, want absolute template content", stdout.String())
	}
}

// TestDoPrimeStrictTemplateRendersLegitimatelyEmpty verifies that --strict
// does NOT error when a template file exists but produces empty output.
// Templates with conditional blocks (e.g., `{{if .RigName}}...{{end}}`)
// can legitimately evaluate to empty under some contexts, and an absent key
// renders empty under missingkey=zero; strict mode fails on templates that
// cannot be read or rendered, not on templates that render little. The
// .template.md path matters: a plain .md is never executed, so it could not
// exercise an empty render.
func TestDoPrimeStrictTemplateRendersLegitimatelyEmpty(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		// RigName is empty when GC_RIG isn't set, so the conditional
		// short-circuits the whole template body.
		{name: "conditional", body: `{{if .RigName}}You are in rig {{.RigName}}.{{end}}`},
		{name: "absent key", body: `{{.NoSuchKey}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			setupStrictPrimeTemplateCity(t, tt.body)

			var stdout, stderr bytes.Buffer
			code := doPrimeWithMode([]string{"worker"}, &stdout, &stderr, false, true)
			if code != 0 {
				t.Fatalf("doPrimeWithMode(strict=true, legitimately-empty template) = %d, want 0; stderr: %s", code, stderr.String())
			}
			if strings.Contains(stderr.String(), "prompt template") {
				t.Errorf("stderr = %q, want no template render warning", stderr.String())
			}
			// Only an empty render falls through to the default prompt; a
			// template returned verbatim would print its own text instead.
			if !strings.Contains(stdout.String(), "# Gas City Agent") {
				t.Errorf("stdout = %q, want the default prompt an empty render falls through to", stdout.String())
			}
		})
	}
}

// TestDoPrimeStrictHookModeUnknownAgentDoesNotCreateRuntimeSidecar verifies
// that when --strict fails because the agent isn't found, hook-mode side
// effects do not recreate the legacy provider hook sidecar.
func TestDoPrimeStrictHookModeUnknownAgentDoesNotCreateRuntimeSidecar(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	t.Setenv("GC_SESSION_ID", "test-session-123")
	t.Setenv("GC_PROVIDER_SESSION_ID", "provider-session-123")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"nonexistent"}, &stdout, &stderr, true, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, hook=true, unknown agent) = 0, want non-zero; stderr: %s", stderr.String())
	}

	sidecarDir := filepath.Join(dir, ".runtime")
	if _, err := os.Stat(sidecarDir); !os.IsNotExist(err) {
		t.Fatalf("gc prime --hook created legacy sidecar directory %s (err=%v)", sidecarDir, err)
	}
}

// TestDoPrimeStrictHookModeMissingTemplateDoesNotUpdateProviderMetadataOnFailure
// verifies that strict template validation also runs before hook-mode side
// effects. A missing prompt_template is a strict failure, so it must not leave
// behind provider resume metadata for the failed hook invocation.
func TestDoPrimeStrictHookModeMissingTemplateDoesNotUpdateProviderMetadataOnFailure(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/does-not-exist.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessionBead, err := store.Create(beads.Bead{
		Title: "mayor",
		Type:  "session",
		Labels: []string{
			"gc:session",
			"template:mayor",
		},
		Metadata: map[string]string{
			"template":     "mayor",
			"session_name": "mayor",
			"state":        "active",
			"work_dir":     dir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	t.Setenv("GC_SESSION_ID", sessionBead.ID)
	t.Setenv("GC_PROVIDER_SESSION_ID", "provider-session-missing-template")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, true, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, hook=true, missing template) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if !strings.Contains(stderr.String(), `prompt_template "prompts/does-not-exist.md"`) {
		t.Errorf("stderr = %q, want to reference the missing template path", stderr.String())
	}

	updated, err := store.Get(sessionBead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "" {
		t.Fatalf("session_key = %q, want empty after strict template failure", got)
	}
}

// setupStrictPrimeTemplateCity writes a city whose agent "worker" uses
// prompts/worker.template.md with the given body, then chdirs into it and
// points GC_CITY_PATH at it. The .template.md suffix matters: a plain .md
// prompt_template is returned verbatim and never executed.
func setupStrictPrimeTemplateCity(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptDir, "worker.template.md"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "worker"
prompt_template = "prompts/worker.template.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_RIG", "")
	t.Setenv("GC_RIG_ROOT", "")
	t.Setenv("GC_AGENT", "")
	t.Setenv("GC_ALIAS", "")
	return dir
}

// TestDoPrimeStrictTemplateParseErrorFails verifies that --strict fails on a
// prompt_template that does not parse, instead of warning on stderr and
// emitting the raw template text with exit 0 (issue #8149).
func TestDoPrimeStrictTemplateParseErrorFails(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	setupStrictPrimeTemplateCity(t, "Hello {{base_branch}}\n")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"worker"}, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, parse error) = 0, want non-zero; stdout: %q; stderr: %q", stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want empty on strict template failure", stdout.String())
	}
	for _, want := range []string{
		`gc prime: prompt_template "prompts/worker.template.md" for agent "worker": `,
		`function "base_branch" not defined`,
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
}

// TestDoPrimeStrictTemplateExecuteErrorFails verifies that --strict fails on
// a prompt_template that parses but fails to execute. {{.BogusField}} is not
// such a template: missingkey=zero renders an absent key as empty. When the
// execute error is only a symptom, the render warning that names the cause
// must precede the strict failure line: a shared fragment file that fails to
// parse leaves its {{template}} call "not defined".
func TestDoPrimeStrictTemplateExecuteErrorFails(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		files    map[string]string
		wantErr  string
		wantWarn string
	}{
		{name: "undefined fragment", body: `Hello {{template "no-such-fragment" .}}`, wantErr: `template "no-such-fragment" not defined`},
		{name: "field of string", body: `{{.AgentName.Foo}}`, wantErr: `can't evaluate field Foo`},
		{
			name:     "fragment fails to parse",
			body:     `Hello {{template "frag" .}}`,
			files:    map[string]string{"template-fragments/frag.template.md": `{{define "frag"}}x {{base_branch}}{{end}}`},
			wantErr:  `template "frag" not defined`,
			wantWarn: `gc: shared template "frag.template.md": template: prompt:1: function "base_branch" not defined`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			dir := setupStrictPrimeTemplateCity(t, tt.body)
			for rel, content := range tt.files {
				path := filepath.Join(dir, rel)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			var stdout, stderr bytes.Buffer
			code := doPrimeWithMode([]string{"worker"}, &stdout, &stderr, false, true)
			if code == 0 {
				t.Fatalf("doPrimeWithMode(strict=true, execute error) = 0, want non-zero; stdout: %q; stderr: %q", stdout.String(), stderr.String())
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty on strict template failure", stdout.String())
			}
			const failure = `gc prime: prompt_template "prompts/worker.template.md" for agent "worker": `
			for _, want := range []string{failure, tt.wantErr} {
				if !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
			}
			if tt.wantWarn != "" {
				warnAt := strings.Index(stderr.String(), tt.wantWarn)
				if warnAt < 0 || warnAt > strings.Index(stderr.String(), failure) {
					t.Errorf("stderr = %q, want %q before the strict failure line", stderr.String(), tt.wantWarn)
				}
			}
		})
	}
}

// TestDoPrimeStrictHookModeBrokenTemplateDoesNotUpdateProviderMetadata
// verifies that a prompt_template that fails to parse or execute is caught by
// the strict precondition, before hook side effects persist session_key. The
// valid row proves the session_key assertion is not vacuous.
func TestDoPrimeStrictHookModeBrokenTemplateDoesNotUpdateProviderMetadata(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		wantFail bool
	}{
		{name: "parse error", body: "Hello {{base_branch}}\n", wantFail: true},
		{name: "execute error", body: `Hello {{template "no-such-fragment" .}}`, wantFail: true},
		{name: "valid", body: "Hello {{.AgentName}}\n", wantFail: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			t.Setenv("GC_BEADS", "file")
			dir := setupStrictPrimeTemplateCity(t, tt.body)

			store, err := openCityStoreAt(dir)
			if err != nil {
				t.Fatal(err)
			}
			sessionBead, err := store.Create(beads.Bead{
				Title:  "worker",
				Type:   "session",
				Labels: []string{"gc:session", "template:worker"},
				Metadata: map[string]string{
					"template":     "worker",
					"session_name": "worker",
					"state":        "active",
					"work_dir":     dir,
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			const providerSessionID = "provider-session-broken-template"
			t.Setenv("GC_SESSION_ID", sessionBead.ID)
			t.Setenv("GC_PROVIDER_SESSION_ID", providerSessionID)

			var stdout, stderr bytes.Buffer
			code := doPrimeWithMode([]string{"worker"}, &stdout, &stderr, true, true)
			if tt.wantFail && code == 0 {
				t.Fatalf("doPrimeWithMode(strict=true, hook=true, %s) = 0, want non-zero; stderr: %s", tt.name, stderr.String())
			}
			if !tt.wantFail && code != 0 {
				t.Fatalf("doPrimeWithMode(strict=true, hook=true, valid template) = %d, want 0; stderr: %s", code, stderr.String())
			}

			updated, err := store.Get(sessionBead.ID)
			if err != nil {
				t.Fatal(err)
			}
			got := strings.TrimSpace(updated.Metadata["session_key"])
			want := providerSessionID
			if tt.wantFail {
				want = ""
			}
			if got != want {
				t.Fatalf("session_key = %q, want %q", got, want)
			}
		})
	}
}

// TestDoPrimeBrokenTemplateWithoutStrictFallsBackToRawText pins the
// non-strict contract the strict check must not change: a prompt_template
// that fails to parse or execute is reported on stderr and its raw text is
// output with exit 0, in both plain and hook mode.
func TestDoPrimeBrokenTemplateWithoutStrictFallsBackToRawText(t *testing.T) {
	bodies := []struct {
		name string
		body string
	}{
		{name: "parse error", body: "Hello {{base_branch}}"},
		{name: "execute error", body: `Hello {{template "no-such-fragment" .}}`},
	}
	for _, b := range bodies {
		for _, hookMode := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/hook=%t", b.name, hookMode), func(t *testing.T) {
				clearGCEnv(t)
				disableManagedDoltRecoveryForTest(t)
				setupStrictPrimeTemplateCity(t, b.body)

				var stdout, stderr bytes.Buffer
				code := doPrimeWithMode([]string{"worker"}, &stdout, &stderr, hookMode, false)
				if code != 0 {
					t.Fatalf("doPrimeWithMode(strict=false, hook=%t, %s) = %d, want 0; stderr: %s", hookMode, b.name, code, stderr.String())
				}
				if !strings.Contains(stdout.String(), b.body) {
					t.Errorf("stdout = %q, want the raw template text %q", stdout.String(), b.body)
				}
				if want := `gc: prompt template "prompts/worker.template.md": `; !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
				if strings.Contains(stderr.String(), "gc prime: prompt_template") {
					t.Errorf("stderr = %q, want no strict failure line without --strict", stderr.String())
				}
			})
		}
	}
}

// setupStrictPrimeFallbackCity writes a city with an agent for each way gc
// prime's output stops at, or moves past, a candidate agent, and points
// GC_CITY_PATH at it. It imports the core pack, whose builtin
// pool-worker prompt the pool agent "pooled" gets; no builtin prompt fits the
// single-session agent "plain".
func setupStrictPrimeFallbackCity(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := materializeBuiltinPrompts(dir); err != nil {
		t.Fatalf("materializeBuiltinPrompts: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"worker": "Hello {{.AgentName}}\n",
		"broken": "Hello {{base_branch}}\n",
		"empty":  "{{if .RigName}}rig{{end}}",
	} {
		if err := os.WriteFile(filepath.Join(dir, "prompts", name+".template.md"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	toml := `[workspace]
name = "test-city"

[daemon]
formula_v2 = false

[providers.claude]
base = "builtin:claude"

[[agent]]
name = "worker"
prompt_template = "prompts/worker.template.md"

[[agent]]
name = "broken"
prompt_template = "prompts/broken.template.md"

[[agent]]
name = "empty"
prompt_template = "prompts/empty.template.md"

[[agent]]
name = "sleepy"
suspended = true
prompt_template = "prompts/worker.template.md"

[[agent]]
name = "plain"
max_active_sessions = 1

[[agent]]
name = "pooled"
start_command = "echo"

[agent.pool]
min = 0
max = -1
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml+builtinImportsTOML("core")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuiltinImportsLock(t, dir, "core")

	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_RIG", "")
	t.Setenv("GC_RIG_ROOT", "")
	t.Setenv("GC_AGENT", "")
	t.Setenv("GC_ALIAS", "")
}

// TestDoPrimeStrictHookModeChecksOnlyTheTemplatesPrimeRenders verifies that
// --strict checks candidate agents in the order gc prime's output tries them
// and stops where the output stops. In hook mode GC_TEMPLATE adds a fallback
// candidate after the named agent. A broken fallback must not fail --strict
// when the named agent is suspended, is a client's provider chat, or renders
// a prompt of its own; it must fail it, naming the broken agent rather than
// the named one, when the output would reach it.
func TestDoPrimeStrictHookModeChecksOnlyTheTemplatesPrimeRenders(t *testing.T) {
	tests := []struct {
		name       string
		agent      string
		fallback   string
		origin     string
		wantFail   bool
		wantStdout string
	}{
		{name: "named agent renders", agent: "worker", fallback: "broken", wantStdout: "Hello worker"},
		{name: "named agent suspended", agent: "sleepy", fallback: "broken"},
		{name: "client provider chat", agent: "claude", fallback: "broken", origin: "manual"},
		{name: "builtin pool prompt", agent: "pooled", fallback: "broken", wantStdout: "GUPP"},
		{name: "named agent renders empty", agent: "empty", fallback: "broken", wantFail: true},
		{name: "no prompt fits named agent", agent: "plain", fallback: "broken", wantFail: true},
		{name: "named agent broken", agent: "broken", fallback: "worker", wantFail: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearGCEnv(t)
			disableManagedDoltRecoveryForTest(t)
			setupStrictPrimeFallbackCity(t)
			t.Setenv("GC_TEMPLATE", tt.fallback)
			t.Setenv("GC_SESSION_ORIGIN", tt.origin)

			var stdout, stderr bytes.Buffer
			code := doPrimeWithMode([]string{tt.agent}, &stdout, &stderr, true, true)
			if tt.wantFail {
				if code == 0 {
					t.Fatalf("doPrimeWithMode(strict=true, hook=true, %s then %s) = 0, want non-zero; stdout: %q; stderr: %q", tt.agent, tt.fallback, stdout.String(), stderr.String())
				}
				if stdout.Len() != 0 {
					t.Errorf("stdout = %q, want empty on strict template failure", stdout.String())
				}
				if want := `gc prime: prompt_template "prompts/broken.template.md" for agent "broken": `; !strings.Contains(stderr.String(), want) {
					t.Errorf("stderr = %q, want it to contain %q", stderr.String(), want)
				}
				return
			}
			if code != 0 {
				t.Fatalf("doPrimeWithMode(strict=true, hook=true, %s then %s) = %d, want 0; stderr: %q", tt.agent, tt.fallback, code, stderr.String())
			}
			if strings.Contains(stderr.String(), "gc prime: prompt_template") {
				t.Errorf("stderr = %q, want no strict failure for a template gc prime never renders", stderr.String())
			}
			if tt.wantStdout == "" {
				if got := strings.TrimSpace(stdout.String()); got != "" {
					t.Errorf("stdout = %q, want no prompt", got)
				}
			} else if !strings.Contains(stdout.String(), tt.wantStdout) {
				t.Errorf("stdout = %q, want it to contain %q", stdout.String(), tt.wantStdout)
			}
		})
	}
}

// TestDoPrimeStrictHookModeDoesNotCreateRuntimeSidecarOnSuccess verifies that
// strict+hook success no longer writes the legacy provider hook sidecar.
func TestDoPrimeStrictHookModeDoesNotCreateRuntimeSidecarOnSuccess(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptDir, "mayor.md"), []byte("mayor prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	t.Setenv("GC_SESSION_ID", "test-session-456")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, true, true)
	if code != 0 {
		t.Fatalf("doPrimeWithMode(strict=true, hook=true, known agent) = %d, want 0; stderr: %s", code, stderr.String())
	}
	sidecarDir := filepath.Join(dir, ".runtime")
	if _, err := os.Stat(sidecarDir); !os.IsNotExist(err) {
		t.Fatalf("gc prime --hook created legacy sidecar directory %s (err=%v)", sidecarDir, err)
	}
}

// TestDoPrimeStrictUnreadableTemplateFile verifies the template-read check
// catches permission-denied as well as not-exists. os.Stat would succeed on
// a chmod-000 file, but renderPrompt cannot read it — strict needs to
// surface that as an error rather than letting the empty render fall
// through to the default prompt. Skips if running as root, since root
// bypasses POSIX permission checks.
func TestDoPrimeStrictUnreadableTemplateFile(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("permission-denied check is bypassed when running as root")
	}

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptDir, 0o755); err != nil {
		t.Fatal(err)
	}
	templatePath := filepath.Join(promptDir, "mayor.md")
	if err := os.WriteFile(templatePath, []byte("mayor prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Strip read permission so the file exists (Stat succeeds) but cannot be read.
	if err := os.Chmod(templatePath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(templatePath, 0o644) })

	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, false, true)
	if code == 0 {
		t.Fatalf("doPrimeWithMode(strict=true, unreadable template) = 0, want non-zero; stderr: %s", stderr.String())
	}
	if stdout.String() == defaultPrimePrompt {
		t.Errorf("strict mode should not emit default prompt for unreadable template, got %q", stdout.String())
	}
	if !strings.Contains(stderr.String(), `prompt_template "prompts/mayor.md"`) {
		t.Errorf("stderr = %q, want to reference the unreadable template path", stderr.String())
	}
}

// TestDoPrimeStrictHookModeOnSuspendedAgentDoesNotCreateRuntimeSidecar guards
// the suspended-agent hook path. A suspended agent is a legitimate quiet state,
// but it still must not recreate the legacy provider hook sidecar.
func TestDoPrimeStrictHookModeOnSuspendedAgentDoesNotCreateRuntimeSidecar(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
suspended = true
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	t.Setenv("GC_SESSION_ID", "test-session-suspended")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode([]string{"mayor"}, &stdout, &stderr, true, true)
	if code != 0 {
		t.Fatalf("doPrimeWithMode(strict=true, hook=true, suspended agent) = %d, want 0 (suspended is a quiet success); stderr: %s", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("stdout = %q, want empty (suspended)", stdout.String())
	}
	sidecarDir := filepath.Join(dir, ".runtime")
	if _, err := os.Stat(sidecarDir); !os.IsNotExist(err) {
		t.Fatalf("gc prime --hook created legacy sidecar directory %s (err=%v)", sidecarDir, err)
	}
}

func TestDoPrimeNoArgs(t *testing.T) {
	// Outside any city — should still output default prompt.
	dir := t.TempDir()
	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doPrime(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0", code)
	}
	if stdout.String() != defaultPrimePrompt {
		t.Errorf("stdout = %q, want default prompt", stdout.String())
	}
}

func TestDoPrimeBareName(t *testing.T) {
	// "gc prime polecat" should find agent with name="polecat" even when
	// it has dir="myrig" — bare template name lookup for pool agents.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are a pool worker.\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "polecat.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	tomlContent := `[workspace]
name = "test-city"

[daemon]
formula_v2 = false

[[agent]]
name = "polecat"
dir = "myrig"
prompt_template = "prompts/polecat.md"

[agent.pool]
min = 1
max = 3
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(tomlContent), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"polecat"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != promptContent {
		t.Errorf("stdout = %q, want pool worker prompt %q", stdout.String(), promptContent)
	}
}

func TestDoPrimePoolAgentFallback(t *testing.T) {
	// An explicit pool agent with no prompt_template reads the materialized
	// pool-worker prompt from the materialized core system pack.
	dir := t.TempDir()
	if err := materializeBuiltinPrompts(dir); err != nil {
		t.Fatalf("materializeBuiltinPrompts: %v", err)
	}
	tomlContent := `[workspace]
name = "test-city"

[daemon]
formula_v2 = false

[[agent]]
name = "polecat"
dir = "myrig"
start_command = "echo"

[agent.pool]
min = 0
max = -1
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(tomlContent+builtinImportsTOML("core")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuiltinImportsLock(t, dir, "core")

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"polecat"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	// Should get pool-worker prompt, not the generic default.
	if out == defaultPrimePrompt {
		t.Error("pool agent got generic defaultPrimePrompt, want pool-worker prompt")
	}
	if !strings.Contains(out, "Molecules") {
		t.Error("pool-worker prompt missing molecule instructions")
	}
	if !strings.Contains(out, "GUPP") {
		t.Error("pool-worker prompt missing GUPP")
	}
}

// TestDoPrimeImplicitProviderAgentMatchesPromptlessPoolAgent pins that an
// implicit provider agent ("claude") and an explicit prompt-less pool agent
// get the same worker prompt, chosen by formula_v2.
func TestDoPrimeImplicitProviderAgentMatchesPromptlessPoolAgent(t *testing.T) {
	const closeForm = "--set-metadata gc.outcome=pass --status closed"
	tests := []struct {
		name        string
		daemonTOML  string
		wantHeading string
		wantClose   bool
	}{
		{name: "formula_v2 default", wantHeading: "# Graph Worker", wantClose: true},
		{name: "formula_v2 false", daemonTOML: "[daemon]\nformula_v2 = false\n", wantHeading: "# Pool Worker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := materializeBuiltinPrompts(dir); err != nil {
				t.Fatalf("materializeBuiltinPrompts: %v", err)
			}
			// The test runs inside agent sessions whose environment would
			// otherwise leak into agent-name resolution.
			for _, k := range []string{"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_DIR", "GC_RIG", "GC_RIG_ROOT", "GC_TEMPLATE", "GC_AGENT", "GC_SESSION_ID", "GC_SESSION_NAME", "GC_ALIAS"} {
				t.Setenv(k, "")
			}
			tomlContent := `[workspace]
name = "test-city"

[providers.claude]
base = "builtin:claude"

` + tt.daemonTOML + `
[[agent]]
name = "worker"
start_command = "echo"

[agent.pool]
min = 0
max = -1
`
			if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(tomlContent+builtinImportsTOML("core")), 0o644); err != nil {
				t.Fatal(err)
			}
			writeBuiltinImportsLock(t, dir, "core")

			t.Chdir(dir)
			t.Setenv("GC_CITY_PATH", dir)

			prime := func(agent string) string {
				t.Helper()
				var stdout, stderr bytes.Buffer
				if code := doPrime([]string{agent}, &stdout, &stderr); code != 0 {
					t.Fatalf("doPrime(%q) = %d, want 0; stderr: %s", agent, code, stderr.String())
				}
				return stdout.String()
			}
			implicit, explicit := prime("claude"), prime("worker")

			// (b) catches a regression that moves both agents together.
			for agent, out := range map[string]string{"claude": implicit, "worker": explicit} {
				if !strings.Contains(out, tt.wantHeading) {
					t.Errorf("%s prompt missing heading %q", agent, tt.wantHeading)
				}
				if got := strings.Contains(out, closeForm); got != tt.wantClose {
					t.Errorf("%s prompt contains %q = %v, want %v", agent, closeForm, got, tt.wantClose)
				}
			}
			// (a) the two agents are selected the same way.
			if implicit != explicit {
				t.Errorf("implicit agent \"claude\" and prompt-less agent \"worker\" rendered different prompts (%d vs %d bytes)", len(implicit), len(explicit))
			}
		})
	}
}

func TestDoPrimeFormulaV2GraphWorkerPromptClaimsRoutedWork(t *testing.T) {
	dir := t.TempDir()
	if err := materializeBuiltinPrompts(dir); err != nil {
		t.Fatalf("materializeBuiltinPrompts: %v", err)
	}
	t.Setenv("GC_CITY", "")
	t.Setenv("GC_CITY_PATH", "")
	t.Setenv("GC_CITY_ROOT", "")
	t.Setenv("GC_DIR", "")
	t.Setenv("GC_RIG", "")
	t.Setenv("GC_RIG_ROOT", "")
	tomlContent := `[workspace]
name = "test-city"

[daemon]
formula_v2 = true

[[agent]]
name = "worker"
dir = "myrig"
start_command = "echo"

[agent.pool]
min = 0
max = -1
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(tomlContent+builtinImportsTOML("core")), 0o644); err != nil {
		t.Fatal(err)
	}
	writeBuiltinImportsLock(t, dir, "core")

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)

	var stdout, stderr bytes.Buffer
	code := doPrime([]string{"worker"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "gc hook --claim --drain-ack --json") {
		t.Fatalf("graph-worker prompt missing gc hook claim startup protocol:\n%s", out)
	}
	if !strings.Contains(out, "`gc hook --claim` handles `gc.continuation_group` for you") {
		t.Fatalf("graph-worker prompt missing centralized continuation-group claim instruction:\n%s", out)
	}
	if !strings.Contains(out, "continuation_assigned") {
		t.Fatalf("graph-worker prompt missing continuation-assignment result guidance:\n%s", out)
	}
	if strings.Contains(out, "bd update <id> --claim") || strings.Contains(out, `ROOT_ID=$(bd show <id> --json`) {
		t.Fatalf("graph-worker prompt still contains duplicated shell claim protocol:\n%s", out)
	}
}

func materializeBuiltinPrompts(cityPath string) error {
	return EnsureBuiltinRuntimeAssets(cityPath, io.Discard)
}

func TestDoPrimeHookDoesNotCreateRuntimeSessionSidecar(t *testing.T) {
	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are the mayor. Plan and delegate work.\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "mayor.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "mayor")

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldPrimeStdin := primeStdin
	primeStdin = func() *os.File { return reader }
	t.Cleanup(func() {
		primeStdin = oldPrimeStdin
		_ = reader.Close()
	})
	if err := json.NewEncoder(writer).Encode(map[string]string{
		"session_id": "sess-123",
		"source":     "startup",
	}); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, promptContent) {
		t.Errorf("stdout = %q, want prompt content %q", out, promptContent)
	}
	if !strings.Contains(out, "[test-city] mayor") {
		t.Errorf("stdout = %q, want hook beacon", out)
	}
	if strings.Contains(out, "Run `gc prime`") {
		t.Errorf("stdout = %q, hook beacon should not add manual gc prime instruction", out)
	}

	sidecarDir := filepath.Join(dir, ".runtime")
	if _, err := os.Stat(sidecarDir); !os.IsNotExist(err) {
		t.Fatalf("gc prime --hook created legacy sidecar directory %s (err=%v)", sidecarDir, err)
	}
}

func TestDoPrimeGeminiHookPersistsProviderSessionKey(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptsDir, "probe.md"), []byte("probe prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"
provider = "gemini"

[providers.gemini]
base = "builtin:gemini"

[[agent]]
name = "probe"
prompt_template = "prompts/probe.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Session rows are seeded and read back through the session-class store,
	// where gc prime's session-name lookup reads them (cliSessionName): the
	// fixture now matches the production path.
	store = cliSessionStore(store, nil, dir)
	sessionBead, err := store.Create(beads.Bead{
		Title: "probe",
		Type:  sessionBeadType,
		Labels: []string{
			sessionBeadLabel,
			"template:probe",
		},
		Metadata: map[string]string{
			"template":     "probe",
			"provider":     "gemini",
			"session_name": "probe",
			"state":        "active",
			"work_dir":     dir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "probe")
	t.Setenv("GC_SESSION_ID", sessionBead.ID)
	t.Setenv("GEMINI_SESSION_ID", "gemini-provider-session")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updatedStore = cliSessionStore(updatedStore, nil, dir)
	updated, err := updatedStore.Get(sessionBead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "gemini-provider-session" {
		t.Fatalf("session_key = %q, want Gemini provider session id", got)
	}
}

func TestDoPrimeHookPersistsGenericProviderSessionKey(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptsDir, "probe.md"), []byte("probe prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"
provider = "omp"

[providers.omp]
command = "omp"
prompt_mode = "none"

[[agent]]
name = "probe"
prompt_template = "prompts/probe.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	// Session rows are seeded and read back through the session-class store,
	// where gc prime's session-name lookup reads them (cliSessionName): the
	// fixture now matches the production path.
	store = cliSessionStore(store, nil, dir)
	sessionBead, err := store.Create(beads.Bead{
		Title: "probe",
		Type:  "session",
		Labels: []string{
			"gc:session",
			"template:probe",
		},
		Metadata: map[string]string{
			"template":     "probe",
			"provider":     "omp",
			"session_name": "probe",
			"state":        "active",
			"work_dir":     dir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "probe")
	t.Setenv("GC_SESSION_ID", sessionBead.ID)
	t.Setenv("GC_PROVIDER_SESSION_ID", "omp-provider-session")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updatedStore = cliSessionStore(updatedStore, nil, dir)
	updated, err := updatedStore.Get(sessionBead.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "omp-provider-session" {
		t.Fatalf("session_key = %q, want generic provider session id", got)
	}
}

func TestDoPrimeCodexHookPersistsProviderSessionKeyFromHookStdin(t *testing.T) {
	dir, sessionID := setupPrimeHookProviderSessionKeyTest(t, "codex", `[providers.codex]
base = "builtin:codex"`)
	setPrimeHookStdinJSON(t, map[string]string{
		"session_id":      "019ea3bd-ebb6-7530-a8b5-48b6c43e9153",
		"transcript_path": "/home/ubuntu/.aimux/codex/codex7/sessions/2026/06/07/rollout-2026-06-07T20-19-53-019ea3bd-ebb6-7530-a8b5-48b6c43e9153.jsonl",
		"hook_event_name": "SessionStart",
		"source":          "startup",
	})

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := updatedStore.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "019ea3bd-ebb6-7530-a8b5-48b6c43e9153" {
		t.Fatalf("session_key = %q, want Codex provider session id from hook stdin", got)
	}
}

func TestDoPrimeClaudeHookPersistsProviderSessionKeyFromHookStdin(t *testing.T) {
	dir, sessionID := setupPrimeHookProviderSessionKeyTest(t, "claude", `[providers.claude]
base = "builtin:claude"`)
	setPrimeHookStdinJSON(t, map[string]string{
		"session_id":      "claude-provider-session",
		"hook_event_name": "SessionStart",
		"source":          "startup",
	})

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := updatedStore.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "claude-provider-session" {
		t.Fatalf("session_key = %q, want Claude provider session id from hook stdin", got)
	}
}

func TestDoPrimeHookIgnoresProviderSessionKeyFromHookStdinForUnsupportedProvider(t *testing.T) {
	dir, sessionID := setupPrimeHookProviderSessionKeyTest(t, "gemini", `[providers.gemini]
base = "builtin:gemini"`)
	setPrimeHookStdinJSON(t, map[string]string{
		"session_id":      "gemini-provider-session",
		"hook_event_name": "SessionStart",
		"source":          "startup",
	})

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := updatedStore.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "" {
		t.Fatalf("session_key = %q, want empty for hook stdin session id from a provider outside the hook-stdin allowlist (gemini surfaces its id via env)", got)
	}
}

func TestDoPrimeHookWarnsWhenRequiredProviderSessionKeyMissing(t *testing.T) {
	dir, sessionID := setupPrimeHookProviderSessionKeyTest(t, "kimi", `[providers.kimi]
base = "builtin:kimi"`)
	t.Setenv("GC_PROVIDER_SESSION_ID_REQUIRED", "kimi")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "probe prompt") {
		t.Fatalf("stdout = %q, want probe prompt", stdout.String())
	}
	if got := stderr.String(); !strings.Contains(got, "gc prime --hook: provider session key not persisted") ||
		!strings.Contains(got, "GC_PROVIDER_SESSION_ID") ||
		!strings.Contains(got, "kimi") {
		t.Fatalf("stderr = %q, want missing provider session id diagnostic", got)
	}

	updatedStore, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := updatedStore.Get(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(updated.Metadata["session_key"]); got != "" {
		t.Fatalf("session_key = %q, want empty when provider id is missing", got)
	}
}

func setupPrimeHookProviderSessionKeyTest(t *testing.T, provider, providerConfig string) (string, string) {
	t.Helper()

	clearGCEnv(t)
	disableManagedDoltRecoveryForTest(t)
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_PROVIDER_SESSION_ID", "")
	t.Setenv("GEMINI_SESSION_ID", "")

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(promptsDir, "probe.md"), []byte("probe prompt\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := fmt.Sprintf(`[workspace]
name = "test-city"
provider = %q

%s

[[agent]]
name = "probe"
prompt_template = "prompts/probe.md"
`, provider, providerConfig)
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessionBead, err := store.Create(beads.Bead{
		Title: "probe",
		Type:  sessionBeadType,
		Labels: []string{
			sessionBeadLabel,
			"template:probe",
		},
		Metadata: map[string]string{
			"template":     "probe",
			"provider":     provider,
			"session_name": "probe",
			"state":        "active",
			"work_dir":     dir,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "probe")
	t.Setenv("GC_SESSION_ID", sessionBead.ID)
	t.Setenv("GC_SESSION_NAME", "probe")

	return dir, sessionBead.ID
}

func setPrimeHookStdinJSON(t *testing.T, payload map[string]string) {
	t.Helper()

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldPrimeStdin := primeStdin
	primeStdin = func() *os.File { return reader }
	t.Cleanup(func() {
		primeStdin = oldPrimeStdin
		_ = reader.Close()
	})
	if err := json.NewEncoder(writer).Encode(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestDoPrimeHookFallsBackToGCTemplateForManualSessionAlias(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const promptContent = "worker inference probe prompt\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "probe.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "probe"
prompt_template = "prompts/probe.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_ALIAS", "probe-live")
	t.Setenv("GC_TEMPLATE", "probe")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, promptContent) {
		t.Fatalf("stdout = %q, want probe prompt", out)
	}
	if strings.Contains(out, defaultPrimePrompt) || strings.Contains(out, "Check for available work") {
		t.Fatalf("stdout = %q, want no default worker prompt", out)
	}
}

func TestDoPrimeHookFallsBackToSessionTemplateForManualSessionAlias(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	const promptContent = "worker inference probe prompt\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "probe.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "probe"
prompt_template = "prompts/probe.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}
	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	sessionBead, err := store.Create(beads.Bead{
		Title:  "probe",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "template:probe"},
		Metadata: map[string]string{
			"alias":        "probe-live",
			"template":     "probe",
			"session_name": "s-probe-live",
			"state":        "active",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_ALIAS", "probe-live")
	t.Setenv("GC_SESSION_ID", sessionBead.ID)
	t.Setenv("GC_TEMPLATE", "")

	var stdout, stderr bytes.Buffer
	code := doPrimeWithMode(nil, &stdout, &stderr, true, false)
	if code != 0 {
		t.Fatalf("doPrimeWithMode = %d, want 0; stderr: %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, promptContent) {
		t.Fatalf("stdout = %q, want probe prompt", out)
	}
	if strings.Contains(out, defaultPrimePrompt) || strings.Contains(out, "Check for available work") {
		t.Fatalf("stdout = %q, want no default worker prompt", out)
	}
}

func TestDoPrimeFallsBackToGCAliasWhenGCAgentUnresolvable(t *testing.T) {
	// When GC_AGENT is a session bead ID (not an agent name), gc prime should
	// fall back to GC_ALIAS to resolve the agent.
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	promptsDir := filepath.Join(dir, "prompts")
	if err := os.MkdirAll(promptsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	promptContent := "You are the mayor. Plan and delegate work.\n"
	if err := os.WriteFile(filepath.Join(promptsDir, "mayor.md"), []byte(promptContent), 0o644); err != nil {
		t.Fatal(err)
	}
	toml := `[workspace]
name = "test-city"

[[agent]]
name = "mayor"
prompt_template = "prompts/mayor.md"
`
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), []byte(toml), 0o644); err != nil {
		t.Fatal(err)
	}

	orig, _ := os.Getwd()
	t.Cleanup(func() { _ = os.Chdir(orig) })
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_CITY_PATH", dir)
	t.Setenv("GC_AGENT", "bl-9jl") // bead ID, not an agent name
	t.Setenv("GC_ALIAS", "mayor")

	var stdout, stderr bytes.Buffer
	code := doPrime(nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doPrime = %d, want 0; stderr: %s", code, stderr.String())
	}
	if stdout.String() != promptContent {
		t.Errorf("stdout = %q, want %q (got default prompt instead of mayor template)", stdout.String(), promptContent)
	}
}

// --- findEnclosingRig tests ---

func TestFindEnclosingRig(t *testing.T) {
	rigs := []config.Rig{
		{Name: "alpha", Path: "/projects/alpha"},
		{Name: "beta", Path: "/projects/beta"},
	}

	// Exact match.
	name, rp, found := findEnclosingRig("/projects/alpha", rigs)
	if !found || name != "alpha" || rp != "/projects/alpha" {
		t.Errorf("exact match: name=%q path=%q found=%v", name, rp, found)
	}

	// Subdirectory match.
	name, rp, found = findEnclosingRig("/projects/beta/src/main", rigs)
	if !found || name != "beta" || rp != "/projects/beta" {
		t.Errorf("subdir match: name=%q path=%q found=%v", name, rp, found)
	}

	// No match.
	_, _, found = findEnclosingRig("/other/project", rigs)
	if found {
		t.Error("expected no match for /other/project")
	}

	// Picks correct rig (not prefix collision).
	rigs2 := []config.Rig{
		{Name: "app", Path: "/projects/app"},
		{Name: "app-web", Path: "/projects/app-web"},
	}
	name, _, found = findEnclosingRig("/projects/app-web/src", rigs2)
	if !found || name != "app-web" {
		t.Errorf("prefix collision: name=%q found=%v, want app-web", name, found)
	}
}

func makeRigSymlinkAliasFixture(t *testing.T) (rigPath, aliasRigPath string) {
	t.Helper()

	root := t.TempDir()
	realRoot := filepath.Join(root, "real")
	rigPath = filepath.Join(realRoot, "my-project")
	if err := os.MkdirAll(filepath.Join(rigPath, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(root, "alias")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Skipf("symlink setup unavailable: %v", err)
	}
	return rigPath, filepath.Join(aliasRoot, "my-project")
}

func TestFindEnclosingRigResolvesSymlinkAlias(t *testing.T) {
	rigPath, aliasRigPath := makeRigSymlinkAliasFixture(t)
	rigs := []config.Rig{{Name: "my-project", Path: rigPath}}
	dirViaAlias := filepath.Join(aliasRigPath, "src")

	name, rp, found := findEnclosingRig(dirViaAlias, rigs)
	if !found || name != "my-project" || rp != rigPath {
		t.Fatalf("symlink alias match: name=%q path=%q found=%v, want name=%q path=%q found=true", name, rp, found, "my-project", rigPath)
	}
}

func TestFindEnclosingRigPrefersDeepestNormalizedMatch(t *testing.T) {
	root := t.TempDir()
	realRoot := filepath.Join(root, "real")
	parentRigPath := filepath.Join(realRoot, "my-project")
	nestedRigPath := filepath.Join(parentRigPath, "nested")
	if err := os.MkdirAll(filepath.Join(nestedRigPath, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	aliasRoot := filepath.Join(root, "extremely-long-alias-name")
	if err := os.Symlink(realRoot, aliasRoot); err != nil {
		t.Skipf("symlink setup unavailable: %v", err)
	}

	rigs := []config.Rig{
		{Name: "parent", Path: filepath.Join(aliasRoot, "my-project")},
		{Name: "nested", Path: nestedRigPath},
	}
	dirViaAlias := filepath.Join(aliasRoot, "my-project", "nested", "src")

	name, rp, found := findEnclosingRig(dirViaAlias, rigs)
	if !found || name != "nested" || rp != nestedRigPath {
		t.Fatalf("deepest normalized match: name=%q path=%q found=%v, want name=%q path=%q found=true", name, rp, found, "nested", nestedRigPath)
	}
}

func TestCurrentRigContextUsesGCDirThroughSymlinkAlias(t *testing.T) {
	rigPath, aliasRigPath := makeRigSymlinkAliasFixture(t)
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "my-project", Path: rigPath}},
	}

	t.Setenv("GC_DIR", aliasRigPath)
	if got := currentRigContext(cfg); got != "my-project" {
		t.Fatalf("currentRigContext() = %q, want %q", got, "my-project")
	}
}

func TestCurrentRigContextUsesWorkingDirThroughSymlinkAlias(t *testing.T) {
	rigPath, aliasRigPath := makeRigSymlinkAliasFixture(t)
	cfg := &config.City{
		Rigs: []config.Rig{{Name: "my-project", Path: rigPath}},
	}

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(aliasRigPath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chdir(cwd)
	})

	t.Setenv("GC_DIR", "")
	if got := currentRigContext(cfg); got != "my-project" {
		t.Fatalf("currentRigContext() = %q, want %q", got, "my-project")
	}
}

// --- doAgentAdd with schema-2 city-scoped scaffold metadata ---

func TestDoAgentAddWithDirRejectsSchema2ConventionAgent(t *testing.T) {
	f := v2CityWithPack(t)

	var stdout, stderr bytes.Buffer
	code := doAgentAdd(f, "/city", "builder", "", "hello-world", false, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("doAgentAdd = %d, want 1; stdout: %s stderr: %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "schema-2 convention agents are city-scoped") {
		t.Fatalf("stderr = %q, want schema-2 city-scoped validation message", stderr.String())
	}
	if _, ok := f.Files[filepath.Join("/city", "agents", "builder", "agent.toml")]; ok {
		t.Fatal("agents/builder/agent.toml was created for rejected input")
	}
}

func TestDoAgentAddWithSuspended(t *testing.T) {
	f := v2CityWithPack(t)

	var stdout, stderr bytes.Buffer
	code := doAgentAdd(f, "/city", "builder", "", "", true, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doAgentAdd = %d, want 0; stderr: %s", code, stderr.String())
	}

	agentToml, ok := f.Files[filepath.Join("/city", "agents", "builder", "agent.toml")]
	if !ok {
		t.Fatal("agents/builder/agent.toml missing")
	}
	if !strings.Contains(string(agentToml), "suspended = true") {
		t.Errorf("agent.toml = %q, want suspended = true", agentToml)
	}
	got, err := loadCityConfigFS(f, filepath.Join("/city", "city.toml"))
	if err != nil {
		t.Fatalf("loadCityConfigFS: %v", err)
	}
	explicit := explicitAgents(got.Agents)
	found := false
	for _, a := range explicit {
		if a.Name != "builder" {
			continue
		}
		found = true
		if !a.Suspended {
			t.Error("Agents[builder].Suspended = false, want true")
		}
		if a.Dir != "" {
			t.Errorf("Agents[builder].Dir = %q, want empty", a.Dir)
		}
	}
	if !found {
		t.Fatalf("explicit agents = %#v, want builder", explicit)
	}
}

// --- doAgentSuspend ---

func TestDoAgentSuspend(t *testing.T) {
	f := fsys.NewFake()
	cfg := config.City{
		Workspace: config.Workspace{Name: "bright-lights"},
		Agents: []config.Agent{
			{Name: "mayor", MaxActiveSessions: intPtr(1)},
			{Name: "builder"},
		},
	}
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.Files[filepath.Join("/city", "city.toml")] = data

	var stdout, stderr bytes.Buffer
	code := doAgentSuspend(f, "/city", "builder", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doAgentSuspend = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Suspended agent 'builder'") {
		t.Errorf("stdout = %q, want suspend message", stdout.String())
	}

	// Verify config was updated.
	written := f.Files[filepath.Join("/city", "city.toml")]
	got, err := config.Parse(written)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if !got.Agents[1].Suspended {
		t.Error("Agents[1].Suspended = false after suspend, want true")
	}
	// Verify TOML contains the field.
	if !strings.Contains(string(written), "suspended = true") {
		t.Errorf("written TOML missing 'suspended = true':\n%s", written)
	}
}

func TestDoAgentSuspendNotFound(t *testing.T) {
	f := fsys.NewFake()
	cfg := config.DefaultCity("bright-lights")
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.Files[filepath.Join("/city", "city.toml")] = data

	var stderr bytes.Buffer
	code := doAgentSuspend(f, "/city", "nonexistent", &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doAgentSuspend = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "not found") {
		t.Errorf("stderr = %q, want 'not found'", stderr.String())
	}
}

// --- doAgentResume ---

func TestDoAgentResume(t *testing.T) {
	f := fsys.NewFake()
	cfg := config.City{
		Workspace: config.Workspace{Name: "bright-lights"},
		Agents: []config.Agent{
			{Name: "mayor", MaxActiveSessions: intPtr(1)},
			{Name: "builder", Suspended: true, MaxActiveSessions: intPtr(1)},
		},
	}
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.Files[filepath.Join("/city", "city.toml")] = data

	var stdout, stderr bytes.Buffer
	code := doAgentResume(f, "/city", "builder", &stdout, &stderr)
	if code != 0 {
		t.Fatalf("doAgentResume = %d, want 0; stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "Resumed agent 'builder'") {
		t.Errorf("stdout = %q, want resume message", stdout.String())
	}

	// Verify config was updated.
	written := f.Files[filepath.Join("/city", "city.toml")]
	got, err := config.Parse(written)
	if err != nil {
		t.Fatalf("parsing written config: %v", err)
	}
	if got.Agents[1].Suspended {
		t.Error("Agents[1].Suspended = true after resume, want false")
	}
	// Verify TOML omits the field (omitempty).
	if strings.Contains(string(written), "suspended") {
		t.Errorf("written TOML should omit 'suspended' when false:\n%s", written)
	}
}

func TestDoAgentResumeNotFound(t *testing.T) {
	f := fsys.NewFake()
	cfg := config.DefaultCity("bright-lights")
	data, err := cfg.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	f.Files[filepath.Join("/city", "city.toml")] = data

	var stderr bytes.Buffer
	code := doAgentResume(f, "/city", "nonexistent", &bytes.Buffer{}, &stderr)
	if code != 1 {
		t.Errorf("doAgentResume = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "not found") {
		t.Errorf("stderr = %q, want 'not found'", stderr.String())
	}
}

// gcCallerDir resolves the cmd/gc package directory from a runtime.Caller
// file path. Under `bazel test` the caller path is runfiles-relative, so the
// real checkout from GC_TEST_REPO_ROOT stands in for the package directory.
func gcCallerDir(currentFile string) string {
	if root := bazeltest.OverrideRoot(); root != "" {
		return filepath.Join(root, "cmd", "gc")
	}
	return filepath.Dir(currentFile)
}

// gcRepoRootFromEnv resolves the repository root for source-scanning guards.
func gcRepoRootFromEnv() string {
	if root := bazeltest.OverrideRoot(); root != "" {
		return root
	}
	_, file, _, _ := goruntime.Caller(0)
	return filepath.Dir(filepath.Dir(filepath.Dir(file)))
}

// chdirToRealPackageDir moves the working directory to the cmd/gc package
// in the real checkout under `bazel test` (see bazeltest.ChdirPackageDir).
func chdirToRealPackageDir(t *testing.T) {
	t.Helper()
	bazeltest.ChdirPackageDir(t, "cmd/gc")
}

// A buffered --json result that cannot be copied to stdout must say so on
// stderr. The copy is the only write a full disk or closed descriptor can
// fail; exiting 1 without a word leaves the caller an empty or truncated file
// and nothing to diagnose it with.
func TestRunBufferedJSONStdoutWriteFailureIsReportedOnStderr(t *testing.T) {
	var stderr bytes.Buffer
	code := run([]string{"version", "--json"}, errWriter{}, &stderr)
	if code == 0 {
		t.Fatalf("exit = 0 with an unwritable stdout, want non-zero; stderr=%q", stderr.String())
	}
	if got := stderr.String(); !strings.Contains(got, "writing JSON output") || !strings.Contains(got, "write failed") {
		t.Fatalf("stderr = %q, want the stdout write error named", got)
	}
}

// The failure-path twin of TestRunBufferedJSONStdoutWriteFailureIsReportedOnStderr:
// a failing bounded --json command still buffers its own record, and copying
// that record to stdout is a separate site that must name a write error too.
func TestRunBufferedJSONFailureRecordWriteFailureIsReportedOnStderr(t *testing.T) {
	args := []string{"lint", filepath.Join(t.TempDir(), "missing"), "--json"}

	// Control: with a writable stdout the command fails and stdout carries
	// lint's own report, not the command_failed fallback record, so the run
	// below reaches the failure-path copy rather than the success-path one.
	// The fallback record also decodes with a schema_version and passed=false,
	// so the error_count check is what tells the two apart.
	var stdout, controlStderr bytes.Buffer
	code := run(args, &stdout, &controlStderr)
	var report lintReport
	if err := json.Unmarshal(stdout.Bytes(), &report); code == 0 || err != nil || report.SchemaVersion == "" || report.Passed || report.ErrorCount == 0 {
		t.Fatalf("control: exit = %d, stdout = %q (decode error %v), want a non-zero exit and a failing lint report; stderr=%q", code, stdout.String(), err, controlStderr.String())
	}

	var stderr bytes.Buffer
	code = run(args, errWriter{}, &stderr)
	if code == 0 {
		t.Fatalf("exit = 0 with a failing lint and an unwritable stdout, want non-zero; stderr=%q", stderr.String())
	}
	if got := stderr.String(); !strings.Contains(got, "writing JSON output") || !strings.Contains(got, "write failed") {
		t.Fatalf("stderr = %q, want the stdout write error named", got)
	}
}
