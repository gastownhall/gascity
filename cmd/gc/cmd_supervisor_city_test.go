package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/packman"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// withControllerAlive overrides the standalone-controller probe so the
// registration-rejection tests exercise the reject path deterministically,
// without depending on a real socket-accept handshake winning a race against
// controllerAlive's read deadline under parallel/high-load runs (#3847). The
// real probe mechanics stay covered by controller_test.go.
func withControllerAlive(t *testing.T, pid int) {
	t.Helper()
	withControllerHosting(t, pid, controllerHostingStandalone)
}

func withControllerHosting(t *testing.T, pid int, hostingMode controllerHostingMode) {
	t.Helper()
	prev := controllerIdentityHook
	controllerIdentityHook = func(string) controllerIdentityReply {
		return controllerIdentityReply{PID: pid, HostingMode: hostingMode}
	}
	t.Cleanup(func() { controllerIdentityHook = prev })
}

func TestEnsureNoStandaloneControllerAcceptsSupervisorHostedController(t *testing.T) {
	withControllerHosting(t, 4242, controllerHostingSupervisor)

	pid, err := ensureNoStandaloneController(t.TempDir())
	if err != nil {
		t.Fatalf("ensureNoStandaloneController: %v", err)
	}
	if pid != 0 {
		t.Fatalf("ensureNoStandaloneController pid = %d, want 0", pid)
	}
}

func TestEnsureNoStandaloneControllerRecognizesLegacySupervisorPID(t *testing.T) {
	withControllerHosting(t, 4242, controllerHostingUnknown)
	oldSupervisorAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 4242 }
	t.Cleanup(func() { supervisorAliveHook = oldSupervisorAlive })

	pid, err := ensureNoStandaloneController(t.TempDir())
	if err != nil {
		t.Fatalf("ensureNoStandaloneController: %v", err)
	}
	if pid != 0 {
		t.Fatalf("ensureNoStandaloneController pid = %d, want 0", pid)
	}
}

func TestEnsureNoStandaloneControllerLeavesHeldLockHostingUnknown(t *testing.T) {
	cityPath := t.TempDir()
	gcDir := filepath.Join(cityPath, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := acquireControllerLock(cityPath)
	if err != nil {
		t.Fatalf("acquire controller lock: %v", err)
	}
	defer lock.Close() //nolint:errcheck // test cleanup
	withControllerHosting(t, 0, controllerHostingUnknown)

	pid, err := ensureNoStandaloneController(cityPath)
	if !errors.Is(err, errControllerHostingUnknown) {
		t.Fatalf("ensureNoStandaloneController error = %v, want unknown hosting", err)
	}
	if pid != 0 {
		t.Fatalf("ensureNoStandaloneController pid = %d, want 0 without a responding controller", pid)
	}
}

// TestSupervisorRequiresCityGrants reads the supervisor's city grant
// requirements from supervisor.toml the way the supervisor installs its auth
// gates: a write-auth or read-auth verify key, or a required flag, gates the
// per-city routes, and only the write-auth settings gate a mutation; a blank
// key, an unverified write plane and an unreadable file gate nothing. (#5262)
func TestSupervisorRequiresCityGrants(t *testing.T) {
	cases := []struct {
		name      string
		toml      string
		want      bool
		wantWrite bool
	}{
		{name: "no-auth", toml: "[supervisor]\nport = 8372\n", want: false, wantWrite: false},
		{name: "write-auth-verify-key", toml: "[supervisor]\nwrite_auth_verify_key = \"k1:AAAA\"\n", want: true, wantWrite: true},
		{name: "write-auth-required", toml: "[supervisor]\nwrite_auth_required = true\n", want: true, wantWrite: true},
		{name: "read-auth-verify-key", toml: "[supervisor]\nread_auth_verify_key = \"k1:AAAA\"\n", want: true, wantWrite: false},
		{name: "read-auth-required", toml: "[supervisor]\nread_auth_required = true\n", want: true, wantWrite: false},
		{name: "blank-verify-keys", toml: "[supervisor]\nwrite_auth_verify_key = \"  \"\nread_auth_verify_key = \"\"\n", want: false, wantWrite: false},
		{name: "unverified-write-plane", toml: "[supervisor]\nbind = \"0.0.0.0\"\nallow_mutations = true\nwrite_auth_allow_unverified = true\n", want: false, wantWrite: false},
		{name: "unreadable", toml: "[supervisor\nwrite_auth_required = true\n", want: false, wantWrite: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_HOME", t.TempDir())
			if err := os.WriteFile(supervisor.ConfigPath(), []byte(tc.toml), 0o644); err != nil {
				t.Fatalf("writing supervisor.toml: %v", err)
			}
			if got := supervisorRequiresCityGrants(); got != tc.want {
				t.Fatalf("supervisorRequiresCityGrants() = %v, want %v for supervisor.toml:\n%s", got, tc.want, tc.toml)
			}
			if got := supervisorRequiresCityWriteGrants(); got != tc.wantWrite {
				t.Fatalf("supervisorRequiresCityWriteGrants() = %v, want %v for supervisor.toml:\n%s", got, tc.wantWrite, tc.toml)
			}
		})
	}
}

// useReadAuthOnlySupervisor points GC_HOME at a supervisor.toml that requires
// grants only on reads, and puts the real grant predicates behind the routing
// hooks until the test ends, so a resolver reads that supervisor as gc does.
func useReadAuthOnlySupervisor(t *testing.T) {
	t.Helper()
	t.Setenv("GC_HOME", t.TempDir())
	const toml = "[supervisor]\nread_auth_verify_key = \"k1:AAAA\"\nread_auth_required = true\n"
	if err := os.WriteFile(supervisor.ConfigPath(), []byte(toml), 0o644); err != nil {
		t.Fatalf("writing supervisor.toml: %v", err)
	}
	prevGrants, prevWriteGrants := apiRouteSupervisorGrantsHook, apiRouteSupervisorWriteGrantsHook
	apiRouteSupervisorGrantsHook = supervisorRequiresCityGrants
	apiRouteSupervisorWriteGrantsHook = supervisorRequiresCityWriteGrants
	t.Cleanup(func() {
		apiRouteSupervisorGrantsHook, apiRouteSupervisorWriteGrantsHook = prevGrants, prevWriteGrants
	})
}

func TestRegisterCityWithSupervisorDoesNotMislabelLegacyController(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	withControllerHosting(t, 4242, controllerHostingUnknown)

	var stdout, stderr bytes.Buffer
	if code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc start", true); code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1", code)
	}
	got := stderr.String()
	if !strings.Contains(got, "hosting mode is unavailable") || strings.Contains(got, "standalone controller already running") {
		t.Fatalf("stderr = %q, want unknown-hosting diagnostic without standalone label", got)
	}
	if !strings.Contains(got, "gc stop ") {
		t.Fatalf("stderr = %q, want an actionable 'gc stop' remedy", got)
	}
	if want := supervisorRetryCommand("gc start", cityPath); !strings.Contains(got, want) {
		t.Fatalf("stderr = %q, want retry command %q", got, want)
	}
}

//nolint:unparam // tests override hook behavior but keep fixed timeout/poll values for determinism
func withSupervisorTestHooks(t *testing.T, ensure func(stdout, stderr io.Writer) int, reload func(stdout, stderr io.Writer) int, alive func() int, running func(string) (bool, string, bool), timeout, poll time.Duration) {
	t.Helper()

	oldEnsure := ensureSupervisorRunningHook
	oldReload := reloadSupervisorHook
	oldAlive := supervisorAliveHook
	oldRunning := supervisorCityRunningHook
	oldError := supervisorCityErrorHook
	oldWaitForStop := waitForSupervisorControllerStopHook
	oldWaitForCity := waitForSupervisorCityHook
	oldRegister := registerCityWithSupervisorTestHook
	oldTimeout := supervisorCityReadyTimeout
	oldPoll := supervisorCityPollInterval

	ensureSupervisorRunningHook = ensure
	reloadSupervisorHook = reload
	supervisorAliveHook = alive
	supervisorCityRunningHook = running
	supervisorCityErrorHook = supervisorCityError
	waitForSupervisorControllerStopHook = waitForSupervisorControllerStop
	waitForSupervisorCityHook = waitForSupervisorCity
	registerCityWithSupervisorTestHook = nil
	supervisorCityReadyTimeout = timeout
	supervisorCityPollInterval = poll

	t.Cleanup(func() {
		ensureSupervisorRunningHook = oldEnsure
		reloadSupervisorHook = oldReload
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
		supervisorCityErrorHook = oldError
		waitForSupervisorControllerStopHook = oldWaitForStop
		waitForSupervisorCityHook = oldWaitForCity
		registerCityWithSupervisorTestHook = oldRegister
		supervisorCityReadyTimeout = oldTimeout
		supervisorCityPollInterval = oldPoll
	})
}

func TestRegisterCityWithSupervisorKeepsRegistrationWhenCityNeverBecomesReady(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n[session]\nstartup_timeout = \"20ms\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 0
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	// The command reports failure (exit code 1) when the city doesn't start,
	// but keeps the registration so the supervisor can retry automatically.
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || canonicalTestPath(entries[0].Path) != canonicalTestPath(cityPath) {
		t.Fatalf("expected registry to retain %s, got %v", cityPath, entries)
	}
}

func TestRegisterCityForAPIRegistersWithoutWaitingForReadiness(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := registerCityForAPI(cityPath, "api-name"); err != nil {
		t.Fatalf("registerCityForAPI: %v", err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("registry entries = %+v, want one", entries)
	}
	assertSameTestPath(t, entries[0].Path, cityPath)
	if entries[0].EffectiveName() != "api-name" {
		t.Fatalf("effective name = %q, want api-name", entries[0].EffectiveName())
	}
}

func TestRegisterCityWithSupervisorRetriesControllerLockInitFailure(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tomlPath := filepath.Join(cityPath, "city.toml")
	initialInfo, err := os.Stat(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	initialMod := initialInfo.ModTime()

	reloads := 0
	waited := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 0
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) {
			info, err := os.Stat(tomlPath)
			if err != nil {
				t.Fatalf("stat city.toml: %v", err)
			}
			if reloads >= 2 && info.ModTime().After(initialMod) {
				return true, "", true
			}
			return false, "init_failed", true
		},
		20*time.Millisecond,
		time.Millisecond,
	)
	supervisorCityErrorHook = func(string) string {
		return "controller lock: controller already running"
	}
	waitForSupervisorControllerStopHook = func(path string, timeout time.Duration) error {
		waited++
		if canonicalTestPath(path) != canonicalTestPath(cityPath) {
			t.Fatalf("wait path = %q, want %q", path, cityPath)
		}
		if timeout != supervisorCityStopTimeout(cityPath) {
			t.Fatalf("wait timeout = %s, want %s", timeout, supervisorCityStopTimeout(cityPath))
		}
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if reloads != 2 {
		t.Fatalf("reloadSupervisorHook called %d times, want 2", reloads)
	}
	if waited != 1 {
		t.Fatalf("waitForSupervisorControllerStopHook called %d times, want 1", waited)
	}
	finalInfo, err := os.Stat(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if !finalInfo.ModTime().After(initialMod) {
		t.Fatalf("city.toml modtime = %s, want after %s", finalInfo.ModTime(), initialMod)
	}
	if strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, did not expect keep-registration message", stderr.String())
	}
}

func TestRegisterCityWithSupervisorKeepsRegistrationWhenReloadFails(t *testing.T) {
	skipSlowCmdGCTest(t, "exercises supervisor registration retry behavior; run make test-cmd-gc-process for scenario coverage")
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 1
		},
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	if reloads != 2 {
		t.Fatalf("reloadSupervisorHook called %d times, want 2", reloads)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || canonicalTestPath(entries[0].Path) != canonicalTestPath(cityPath) {
		t.Fatalf("expected registry to retain %s, got %v", cityPath, entries)
	}
}

// A reload whose reconcile was queued but did not finish in time reached a
// live supervisor: registration must skip the zombie retry (one ensure, one
// reload) and let the readiness wait judge the city.
func TestRegisterCityWithSupervisorReloadTimeoutSkipsZombieRetry(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ensures := 0
	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int {
			ensures++
			return 0
		},
		func(_, stderr io.Writer) int {
			reloads++
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return true, "running", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0 (reload timeout is an async reconcile and the city became ready)\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1 (a reload timeout skips the zombie retry)", reloads)
	}
	if ensures != 1 {
		t.Fatalf("ensureSupervisorRunningHook called %d times, want 1 (no zombie retry)", ensures)
	}
	if !strings.Contains(stderr.String(), "reload timed out") {
		t.Fatalf("stderr = %q, want the reload-timeout notice", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Waiting for supervisor to start city") {
		t.Fatalf("stdout = %q, want the readiness wait reached", stdout.String())
	}
	if strings.Contains(stderr.String(), "keeping registration") || strings.Contains(stderr.String(), "reconcile failed") {
		t.Fatalf("stderr = %q, want neither keep-registration nor reconcile-failed", stderr.String())
	}
}

// A reload timeout is not a success either: when the city never reports
// ready, the command still fails and keeps the registration.
func TestRegisterCityWithSupervisorReloadTimeoutStillRequiresReadiness(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n[session]\nstartup_timeout = \"20ms\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, stderr io.Writer) int {
			reloads++
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1 (the city never became ready)\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}
}

// When the supervisor is already gone by the time a reload timed out, the
// readiness wait must still run and report it: never a silent success, and
// never a zombie retry against a socket that just answered.
func TestRegisterCityWithSupervisorReloadTimeoutWaitsEvenWhenSupervisorGone(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, stderr io.Writer) int {
			reloads++
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1 (the supervisor stopped before the city became ready)\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "supervisor stopped before city became ready") {
		t.Fatalf("stderr = %q, want supervisor-stopped message", stderr.String())
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	if strings.Contains(stderr.String(), "reconcile failed") {
		t.Fatalf("stderr = %q, want no reconcile-failed for a reload timeout", stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || canonicalTestPath(entries[0].Path) != canonicalTestPath(cityPath) {
		t.Fatalf("expected registry to retain %s, got %v", cityPath, entries)
	}
}

// A reload that fails without the timeout line is still treated as a
// possibly-zombie supervisor: the retry (a second ensure and a second
// reload) runs exactly as before the timeout classification existed.
func TestRegisterCityWithSupervisorNonTimeoutReloadFailureStillRetries(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	ensures := 0
	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int {
			ensures++
			return 0
		},
		func(_, stderr io.Writer) int {
			reloads++
			_, _ = io.WriteString(stderr, "gc supervisor reload: supervisor not responding (may be shutting down); try 'gc supervisor start'\n")
			return 1
		},
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "reconcile failed") {
		t.Fatalf("stderr = %q, want reconcile-failed message", stderr.String())
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	if reloads != 2 {
		t.Fatalf("reloadSupervisorHook called %d times, want 2 (the zombie retry runs)", reloads)
	}
	if ensures != 2 {
		t.Fatalf("ensureSupervisorRunningHook called %d times, want 2 (the zombie retry runs)", ensures)
	}
}

// When only the retry reload times out, the reconcile was still queued:
// fall through to the readiness wait instead of failing outright.
func TestRegisterCityWithSupervisorRetryReloadTimeoutWaitsForReadiness(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, stderr io.Writer) int {
			reloads++
			if reloads == 1 {
				_, _ = io.WriteString(stderr, "gc supervisor reload: supervisor not responding (may be shutting down); try 'gc supervisor start'\n")
				return 1
			}
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", true },
		20*time.Millisecond,
		time.Millisecond,
	)
	waits := 0
	waitForSupervisorCityHook = func(string, bool, time.Duration, io.Writer) error {
		waits++
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if waits != 1 {
		t.Fatalf("waitForSupervisorCityHook called %d times, want 1 (a timed-out retry reload still reaches the wait)", waits)
	}
	if strings.Contains(stderr.String(), "reconcile failed") {
		t.Fatalf("stderr = %q, want no reconcile-failed for a timed-out retry reload", stderr.String())
	}
}

// A timed-out retry reload on the controller-lock path is also an async
// reconcile: fall through to the second readiness wait, not "reconcile
// retry failed".
func TestRegisterCityWithSupervisorControllerLockRetryReloadTimeoutWaits(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tomlPath := filepath.Join(cityPath, "city.toml")
	initialInfo, err := os.Stat(tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	initialMod := initialInfo.ModTime()

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, stderr io.Writer) int {
			reloads++
			if reloads == 1 {
				return 0
			}
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) {
			info, err := os.Stat(tomlPath)
			if err != nil {
				t.Fatalf("stat city.toml: %v", err)
			}
			if reloads >= 2 && info.ModTime().After(initialMod) {
				return true, "", true
			}
			return false, "init_failed", true
		},
		20*time.Millisecond,
		time.Millisecond,
	)
	supervisorCityErrorHook = func(string) string {
		return "controller lock: controller already running"
	}
	waitForSupervisorControllerStopHook = func(string, time.Duration) error { return nil }

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if reloads != 2 {
		t.Fatalf("reloadSupervisorHook called %d times, want 2", reloads)
	}
	if strings.Contains(stderr.String(), "reconcile retry failed") {
		t.Fatalf("stderr = %q, want no reconcile-retry-failed for a timed-out retry reload", stderr.String())
	}
}

// End to end through the real reload client: the line the client prints
// for a timed-out reconcile is the line the register path recognizes.
func TestRegisterCityWithSupervisorRealReloadClientTimeoutReachesReadiness(t *testing.T) {
	gcHome := shortTempDir(t, "gc-home-")
	runtimeDir := shortTempDir(t, "gc-run-")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sockPath := filepath.Join(gcHome, "supervisor.sock")
	startTestSupervisorSocket(t, sockPath, func(cmd string) string {
		switch cmd {
		case "ping":
			return "4242\n"
		case "reload":
			return "timeout\n"
		default:
			return ""
		}
	})

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		reloadSupervisor,
		func() int { return 4242 },
		func(string) (bool, string, bool) { return true, "running", true },
		20*time.Millisecond,
		time.Millisecond,
	)
	waits := 0
	waitForSupervisorCityHook = func(string, bool, time.Duration, io.Writer) error {
		waits++
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", false)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if waits != 1 {
		t.Fatalf("waitForSupervisorCityHook called %d times, want 1", waits)
	}
}

// reloadSupervisorForCityStart classifies the hook's exit code together with
// its stderr: only a whole-line timeout report means the reconcile was
// queued, everything else keeps the fatal handling.
func TestReloadSupervisorForCityStartClassifiesOutcome(t *testing.T) {
	cases := []struct {
		name   string
		exit   int
		output string
		want   cityStartReload
	}{
		{name: "acked on exit zero", exit: 0, output: "", want: cityStartReloadAcked},
		{name: "pending after an unrelated line", exit: 1, output: "gc supervisor: reload: write-auth keys reloaded: no change\ngc supervisor reload: reconcile did not finish before timeout\n", want: cityStartReloadPending},
		{name: "pending with surrounding whitespace", exit: 1, output: "  gc supervisor reload: reconcile did not finish before timeout \n", want: cityStartReloadPending},
		{name: "failed on busy", exit: 1, output: "gc supervisor reload: reconcile queue is busy; try again shortly\n", want: cityStartReloadFailed},
		{name: "failed on not responding", exit: 1, output: "gc supervisor reload: supervisor not responding (may be shutting down); try 'gc supervisor start'\n", want: cityStartReloadFailed},
		{name: "failed with no output", exit: 1, output: "", want: cityStartReloadFailed},
		{name: "failed on a line that only contains the timeout text", exit: 1, output: "warning: gc supervisor reload: reconcile did not finish before timeout\n", want: cityStartReloadFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			oldReload := reloadSupervisorHook
			reloadSupervisorHook = func(stdout, stderr io.Writer) int {
				fmt.Fprint(stdout, "reload stdout\n") //nolint:errcheck // test fake
				fmt.Fprint(stderr, tc.output)         //nolint:errcheck // test fake
				return tc.exit
			}
			t.Cleanup(func() { reloadSupervisorHook = oldReload })

			var stdout, stderr bytes.Buffer
			if got := reloadSupervisorForCityStart(&stdout, &stderr); got != tc.want {
				t.Fatalf("reloadSupervisorForCityStart() = %v, want %v", got, tc.want)
			}
			if !strings.Contains(stdout.String(), "reload stdout") {
				t.Fatalf("stdout = %q, want the hook's stdout forwarded", stdout.String())
			}
			if tc.output != "" && !strings.Contains(stderr.String(), tc.output) {
				t.Fatalf("stderr = %q, want the hook's stderr forwarded", stderr.String())
			}
			// A caller that discards stderr must not panic the classifier.
			_ = reloadSupervisorForCityStart(&stdout, nil)
		})
	}
}

func TestRegisterCityWithSupervisorFailsFastWhenSupervisorStopsDuringWait(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	configText := strings.Join([]string{
		"[workspace]",
		`name = "bright-lights"`,
		"[session]",
		`startup_timeout = "5s"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}

	aliveChecks := 0
	var waitStarted time.Time
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int {
			aliveChecks++
			if aliveChecks <= 1 {
				waitStarted = time.Now()
				return 4242
			}
			return 0
		},
		func(string) (bool, string, bool) { return false, "", false },
		5*time.Second,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "supervisor stopped before city became ready") {
		t.Fatalf("stderr = %q, want supervisor-stopped message", stderr.String())
	}
	if waitStarted.IsZero() {
		t.Fatal("supervisor wait path was not reached")
	}
	// The fast-failure budget is intentionally generous (well under the test's
	// 5s startup_timeout but well above the wait-loop's logical exit time).
	// waitStarted is captured inside the first alive-hook callback, so the
	// elapsed window measures everything from that point onward: the
	// remaining ensureLegacyNamedPacksCached / EnsureBuiltinRuntimeAssets work,
	// the wait-loop's first iteration, the error formatting, the
	// keepRegisteredCity stderr writes, and the assertion itself. Under CPU
	// contention or a GC pause these can balloon to several hundred ms on
	// CI hosts (ga-q42 flake observations: up to 715ms). 2s preserves the
	// "fails fast vs. polls until 5s startup_timeout" regression guard while
	// no longer flaking on slow hosts.
	if elapsed := time.Since(waitStarted); elapsed > 2*time.Second {
		t.Fatalf("registerCityWithSupervisor took %v, want fast failure when supervisor stops", elapsed)
	}
	if !strings.Contains(stderr.String(), "keeping registration") {
		t.Fatalf("stderr = %q, want keep-registration message", stderr.String())
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || canonicalTestPath(entries[0].Path) != canonicalTestPath(cityPath) {
		t.Fatalf("expected registry to retain %s, got %v", cityPath, entries)
	}
}

func TestRegisterCityWithSupervisorWaitsForConfiguredStartupTimeout(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n[session]\nstartup_timeout = \"200ms\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	startedAt := time.Now().Add(75 * time.Millisecond)
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) {
			return time.Now().After(startedAt), "", true
		},
		20*time.Millisecond,
		5*time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0: %s", code, stderr.String())
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	// Registry.Register stores the same canonical comparison form used by
	// runtime path comparisons.
	resolvedCityPath := canonicalTestPath(cityPath)
	if len(entries) != 1 || entries[0].Path != resolvedCityPath {
		t.Fatalf("expected retained registry entry for %s, got %v", resolvedCityPath, entries)
	}
}

func TestRegisterCityWithSupervisorFetchesRemotePacksBeforeLoadingIncludes(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	remote := initBarePackRepo(t, "remote-pack")
	configText := strings.Join([]string{
		"[workspace]",
		`name = "bright-lights"`,
		`includes = ["remote-pack"]`,
		"",
		"[packs.remote-pack]",
		`source = "` + remote + `"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(configText), 0o644); err != nil {
		t.Fatal(err)
	}

	// Before packs are fetched, the pack is not found and silently skipped.
	// effectiveCityName still succeeds (missing packs are non-fatal) but
	// the pack's agents/config won't be loaded until after fetch.
	name, err := effectiveCityName(cityPath)
	if err != nil {
		t.Fatalf("effectiveCityName should succeed even with missing pack: %v", err)
	}
	if name != "bright-lights" {
		t.Fatalf("expected name %q, got %q", "bright-lights", name)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0: %s", code, stderr.String())
	}

	cacheDir := config.PackCachePath(cityPath, "remote-pack", config.PackSource{Source: remote})
	if _, err := os.Stat(filepath.Join(cacheDir, "pack.toml")); err != nil {
		t.Fatalf("expected fetched pack cache at %s: %v", cacheDir, err)
	}
}

func TestEffectiveCityNameUsesWorkspaceSiteBinding(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "target-basename")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".gc", "site.toml"), []byte("workspace_name = \"site-city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	name, err := effectiveCityName(cityPath)
	if err != nil {
		t.Fatalf("effectiveCityName returned error: %v", err)
	}
	if name != "site-city" {
		t.Fatalf("effectiveCityName = %q, want %q", name, "site-city")
	}
}

func writeCityWithLockedPublicGastownImport(t *testing.T) string {
	t.Helper()

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	packToml := `[pack]
name = "bright-lights"
schema = 2

[imports.gastown]
source = "` + config.PublicGastownPackSource + `"
version = "` + config.PublicGastownPackVersion + `"
`
	if err := os.WriteFile(filepath.Join(cityPath, "pack.toml"), []byte(packToml), 0o644); err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimPrefix(config.PublicGastownPackVersion, "sha:")
	lockToml := strings.Join([]string{
		"schema = 1",
		"",
		`[packs."` + config.PublicGastownPackSource + `"]`,
		`version = "` + config.PublicGastownPackVersion + `"`,
		`commit = "` + commit + `"`,
		`fetched = "2026-01-01T00:00:00Z"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(cityPath, packman.LockfileName), []byte(lockToml), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath
}

func assertPublicGastownSyntheticCache(t *testing.T, gcHome string) {
	t.Helper()

	commit := strings.TrimPrefix(config.PublicGastownPackVersion, "sha:")
	cacheDir := filepath.Join(gcHome, "cache", "repos", packman.RepoCacheKey(config.PublicGastownPackSource, commit), "gastown")
	if _, err := os.Stat(filepath.Join(cacheDir, "pack.toml")); err != nil {
		t.Fatalf("expected public gastown synthetic cache at %s: %v", cacheDir, err)
	}
}

func TestEffectiveCityNameHydratesLockedImportCacheBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	name, err := effectiveCityName(cityPath)
	if err != nil {
		t.Fatalf("effectiveCityName returned error: %v", err)
	}
	if name != "bright-lights" {
		t.Fatalf("effectiveCityName = %q, want %q", name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestLoadSupervisorCityConfigHydratesLockedImportCacheBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, _, err := loadSupervisorCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadSupervisorCityConfig returned error: %v", err)
	}
	if cfg.Workspace.Name != "bright-lights" {
		t.Fatalf("workspace name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestLoadStartCityConfigInstallsLockedBundledRemoteImportBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, _, err := loadStartCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadStartCityConfig returned error: %v", err)
	}
	if cfg.Workspace.Name != "bright-lights" {
		t.Fatalf("workspace name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestLoadCityConfigInstallsLockedBundledRemoteImportBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, err := loadCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadCityConfig returned error: %v", err)
	}
	if cfg.Workspace.Name != "bright-lights" {
		t.Fatalf("workspace name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestLoadStartCityConfigBuiltinGastownMayorHasNoStartupNudge(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, _, err := loadStartCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadStartCityConfig returned error: %v", err)
	}

	var mayor *config.Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "mayor" {
			mayor = &cfg.Agents[i]
			break
		}
	}
	if mayor == nil {
		t.Fatal("expected builtin gastown mayor agent to be present")
	}
	if mayor.Nudge != "" {
		t.Fatalf("builtin gastown mayor nudge = %q, want empty for always-on resident coordinator", mayor.Nudge)
	}

	commit := strings.TrimPrefix(config.PublicGastownPackVersion, "sha:")
	cacheDir := filepath.Join(gcHome, "cache", "repos", packman.RepoCacheKey(config.PublicGastownPackSource, commit), "gastown")
	data, err := os.ReadFile(filepath.Join(cacheDir, "agents", "mayor", "agent.toml"))
	if err != nil {
		t.Fatalf("read bundled mayor agent.toml: %v", err)
	}
	if strings.Contains(string(data), "nudge =") {
		t.Fatalf("bundled mayor agent.toml should not contain a startup nudge:\n%s", string(data))
	}
}

func TestLoadSlingCityConfigHydratesLockedImportCacheBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, _, err := loadSlingCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadSlingCityConfig returned error: %v", err)
	}
	if cfg.Workspace.Name != "bright-lights" {
		t.Fatalf("workspace name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestLoadConfigCommandCityConfigHydratesLockedImportCacheBeforeLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	cfg, _, err := loadConfigCommandCityConfig(cityPath)
	if err != nil {
		t.Fatalf("loadConfigCommandCityConfig returned error: %v", err)
	}
	if cfg.Workspace.Name != "bright-lights" {
		t.Fatalf("workspace name = %q, want %q", cfg.Workspace.Name, "bright-lights")
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestRegisterCityWithSupervisorInstallsLockedBundledRemoteImportBeforeNameLoad(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0: %s", code, stderr.String())
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestRegisterCityWithSupervisorNameOverrideHydratesLockedImportCache(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	gcHome := filepath.Join(t.TempDir(), "gc-home")
	t.Setenv("GC_HOME", gcHome)
	cityPath := writeCityWithLockedPublicGastownImport(t)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 0 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisorNamed(cityPath, "machine-alias", &stdout, &stderr, "gc register", false)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 0: %s", code, stderr.String())
	}
	assertPublicGastownSyntheticCache(t, gcHome)
}

func TestRegisterCityWithSupervisorRejectsStandaloneController(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	root := shortSocketTempDir(t, "gc-ctl-")

	cityPath := filepath.Join(root, "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Inject the standalone-controller probe (PID 4242) — no live socket (#3847).
	withControllerAlive(t, 4242)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc start", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "standalone controller already running") {
		t.Fatalf("stderr = %q, want standalone-controller error", stderr.String())
	}
	if !strings.Contains(stderr.String(), "for "+shellQuotePath(cityPath)) {
		t.Fatalf("stderr = %q, want shell-quoted city path", stderr.String())
	}
	if !strings.Contains(stderr.String(), "PID 4242") {
		t.Fatalf("stderr = %q, want controller PID", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Authority: standalone controller PID 4242") {
		t.Fatalf("stderr = %q, want standalone-controller authority", stderr.String())
	}
	wantNext := "Next: gc stop " + shellQuotePath(cityPath) + " && gc start " + shellQuotePath(cityPath)
	if !strings.Contains(stderr.String(), wantNext) {
		t.Fatalf("stderr = %q, want next command %q", stderr.String(), wantNext)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty registry after standalone-controller rejection, got %v", entries)
	}
}

func TestSupervisorRetryCommand(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "city with spaces")

	tests := []struct {
		name        string
		commandName string
		want        string
	}{
		{
			name:        "start retries start",
			commandName: "gc start",
			want:        "gc start " + shellQuotePath(cityPath),
		},
		{
			name:        "register retries register",
			commandName: "gc register",
			want:        "gc register " + shellQuotePath(cityPath),
		},
		{
			name:        "init retries start",
			commandName: "gc init",
			want:        "gc start " + shellQuotePath(cityPath),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := supervisorRetryCommand(tt.commandName, cityPath); got != tt.want {
				t.Fatalf("supervisorRetryCommand(%q, %q) = %q, want %q", tt.commandName, cityPath, got, tt.want)
			}
		})
	}
}

func TestRegisterCityWithSupervisorAllowsAlreadyManagedCity(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 0
		},
		func() int { return 4242 },
		func(path string) (bool, string, bool) {
			return canonicalTestPath(path) == canonicalTestPath(cityPath), "", true
		},
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisorNamed(cityPath, "new-name", &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 0: %s", code, stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}
	if !strings.Contains(stdout.String(), "Registered city 'new-name'") {
		t.Fatalf("stdout = %q, want updated registration message", stdout.String())
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 registered city, got %v", entries)
	}
	if entries[0].Name != "new-name" {
		t.Fatalf("registry name = %q, want %q", entries[0].Name, "new-name")
	}
}

func TestRegisterCityWithSupervisorRejectsStandaloneControllerForStoppedManagedCity(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	root := shortSocketTempDir(t, "gc-ctl-")

	cityPath := filepath.Join(root, "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	// Inject the standalone-controller probe (PID 4242) — no live socket (#3847).
	withControllerAlive(t, 4242)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 9999 },
		func(path string) (bool, string, bool) {
			return false, "", canonicalTestPath(path) == canonicalTestPath(cityPath)
		},
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisorNamed(cityPath, "new-name", &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "standalone controller already running") {
		t.Fatalf("stderr = %q, want standalone-controller error", stderr.String())
	}
	if !strings.Contains(stderr.String(), "PID 4242") {
		t.Fatalf("stderr = %q, want controller PID", stderr.String())
	}
}

func TestRegisterCityWithSupervisorAllowsCityStartingUnderSupervisor(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	runningChecks := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 0
		},
		func() int { return 4242 },
		func(path string) (bool, string, bool) {
			if canonicalTestPath(path) != canonicalTestPath(cityPath) {
				return false, "", false
			}
			runningChecks++
			if runningChecks == 1 {
				return false, "starting_bead_store", true
			}
			return true, "", true
		},
		100*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisorNamed(cityPath, "new-name", &stdout, &stderr, "gc register", true)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 0: %s", code, stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}
	if !strings.Contains(stdout.String(), "Registered city 'new-name'") {
		t.Fatalf("stdout = %q, want updated registration message", stdout.String())
	}
}

func TestRegisterCityWithSupervisorRejectsStandaloneControllerDuringSupervisorStartupPhase(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	root := shortSocketTempDir(t, "gc-ctl-")

	cityPath := filepath.Join(root, "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	// Inject the standalone-controller probe (PID 4242) — no live socket (#3847).
	withControllerAlive(t, 4242)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 9999 },
		func(path string) (bool, string, bool) {
			return false, "starting_bead_store", canonicalTestPath(path) == canonicalTestPath(cityPath)
		},
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisorNamed(cityPath, "new-name", &stdout, &stderr, "gc register", true)
	if code != 1 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "standalone controller already running") {
		t.Fatalf("stderr = %q, want standalone-controller error", stderr.String())
	}
	if !strings.Contains(stderr.String(), "PID 4242") {
		t.Fatalf("stderr = %q, want controller PID", stderr.String())
	}
}

func TestUnregisterCityFromSupervisorRestoresRegistrationOnReloadFailure(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 1 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 1 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 1)", handled, code)
	}
	if !strings.Contains(stderr.String(), "restored registration") {
		t.Fatalf("stderr = %q, want restore message", stderr.String())
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	// Registry.Register stores the same canonical comparison form used by
	// runtime path comparisons.
	resolvedCityPath := canonicalTestPath(cityPath)
	if len(entries) != 1 || entries[0].Path != resolvedCityPath {
		t.Fatalf("expected restored registry entry for %s, got %v", resolvedCityPath, entries)
	}
}

type supervisorUnregisterTransactionRegistry struct {
	entries         []supervisor.CityEntry
	registerErr     error
	registerCalls   int
	unregisterCalls int
}

func (r *supervisorUnregisterTransactionRegistry) List() ([]supervisor.CityEntry, error) {
	return append([]supervisor.CityEntry(nil), r.entries...), nil
}

func (r *supervisorUnregisterTransactionRegistry) Register(cityPath, effectiveName string) error {
	r.registerCalls++
	if r.registerErr != nil {
		return r.registerErr
	}
	for _, entry := range r.entries {
		if entry.Path == cityPath && entry.EffectiveName() == effectiveName {
			return nil
		}
	}
	r.entries = append(r.entries, supervisor.CityEntry{Path: cityPath, Name: effectiveName})
	return nil
}

func (r *supervisorUnregisterTransactionRegistry) Unregister(cityPath string) error {
	r.unregisterCalls++
	for i, entry := range r.entries {
		if entry.Path == cityPath {
			r.entries = append(r.entries[:i], r.entries[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("city at %s is not registered", cityPath)
}

func newSupervisorUnregisterTransactionFixture(t *testing.T) (*supervisorUnregisterTransaction, *supervisorUnregisterTransactionRegistry, supervisor.CityEntry, *bytes.Buffer) {
	t.Helper()
	entry := supervisor.CityEntry{Path: t.TempDir(), Name: "registered-alias"}
	reg := &supervisorUnregisterTransactionRegistry{entries: []supervisor.CityEntry{entry}}
	return newSupervisorUnregisterTransaction(), reg, entry, &bytes.Buffer{}
}

func TestSupervisorUnregisterTransactionAbortBeforeRemoveFencesLateRemoval(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	if rollback := tx.rollback(); rollback.performed {
		t.Fatalf("rollback before removal = %+v, want no registry mutation", rollback)
	}

	if _, err := tx.unregister(reg, entry, entry.Path, stdout); !errors.Is(err, errSupervisorUnregisterAborted) {
		t.Fatalf("unregister after abort error = %v, want %v", err, errSupervisorUnregisterAborted)
	}
	tx.commit()
	if reg.unregisterCalls != 0 {
		t.Fatalf("Unregister calls = %d, want 0 after abort", reg.unregisterCalls)
	}
	if len(reg.entries) != 1 || reg.entries[0] != entry {
		t.Fatalf("registry after abort-before-remove = %v, want exact original entry %+v", reg.entries, entry)
	}
	if stdout.Len() != 0 {
		t.Fatalf("late commit output = %q, want no unregister success", stdout.String())
	}
}

func TestSupervisorUnregisterTransactionAbortAfterRemoveRestoresExactEntry(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	cityMissing, err := tx.unregister(reg, entry, entry.Path, stdout)
	if err != nil || cityMissing {
		t.Fatalf("unregister = (missing=%t, err=%v), want (false, nil)", cityMissing, err)
	}
	if len(reg.entries) != 0 {
		t.Fatalf("registry after removal = %v, want empty", reg.entries)
	}

	rollback := tx.rollback()
	if !rollback.performed || rollback.err != nil {
		t.Fatalf("rollback = %+v, want successful restoration", rollback)
	}
	tx.commit()
	if len(reg.entries) != 1 || reg.entries[0] != entry {
		t.Fatalf("registry after rollback = %v, want exact original entry %+v", reg.entries, entry)
	}
	if stdout.Len() != 0 {
		t.Fatalf("late commit output = %q, want no unregister success", stdout.String())
	}
}

func TestSupervisorUnregisterTransactionSuccessfulCommitKeepsEntryRemoved(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	if cityMissing, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil || cityMissing {
		t.Fatalf("unregister = (missing=%t, err=%v), want (false, nil)", cityMissing, err)
	}
	if stdout.Len() != 0 {
		t.Fatalf("output before commit = %q, want no unregister success", stdout.String())
	}
	tx.commit()
	tx.commit()
	if rollback := tx.rollback(); rollback.performed {
		t.Fatalf("rollback after commit = %+v, want no registry mutation", rollback)
	}
	if len(reg.entries) != 0 {
		t.Fatalf("registry after commit = %v, want empty", reg.entries)
	}
	if got, want := strings.Count(stdout.String(), "Unregistered city 'registered-alias'"), 1; got != want {
		t.Fatalf("commit output = %q, want one unregister success line", stdout.String())
	}
}

func TestSupervisorUnregisterTransactionMissingCityCommitsPermanentRemoval(t *testing.T) {
	missingPath := filepath.Join(t.TempDir(), "missing-city")
	entry := supervisor.CityEntry{Path: missingPath, Name: "stale-alias"}
	reg := &supervisorUnregisterTransactionRegistry{entries: []supervisor.CityEntry{entry}}
	tx := newSupervisorUnregisterTransaction()
	var stdout bytes.Buffer

	cityMissing, err := tx.unregister(reg, entry, missingPath, &stdout)
	if err != nil || !cityMissing {
		t.Fatalf("unregister = (missing=%t, err=%v), want (true, nil)", cityMissing, err)
	}
	if rollback := tx.rollback(); rollback.performed {
		t.Fatalf("rollback after stale removal = %+v, want permanent removal", rollback)
	}
	if len(reg.entries) != 0 {
		t.Fatalf("registry after stale removal = %v, want empty", reg.entries)
	}
}

func TestSupervisorUnregisterTransactionRollbackIsIdempotent(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
		t.Fatal(err)
	}
	if rollback := tx.rollback(); !rollback.performed || rollback.err != nil {
		t.Fatalf("first rollback = %+v, want successful restoration", rollback)
	}
	if rollback := tx.rollback(); rollback.performed {
		t.Fatalf("second rollback = %+v, want no repeated restoration", rollback)
	}
	if reg.registerCalls != 1 {
		t.Fatalf("Register calls = %d, want 1", reg.registerCalls)
	}
}

func TestSupervisorUnregisterTransactionTimeoutReportsRestorationFailure(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	reg.registerErr = errors.New("registry is read-only")
	if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
		t.Fatal(err)
	}

	releaseWorker := make(chan struct{})
	oldHook := stopBodyLifecycleHook
	var bodyDone <-chan struct{}
	stopBodyLifecycleHook = func(done <-chan struct{}) { bodyDone = done }
	t.Cleanup(func() { stopBodyLifecycleHook = oldHook })

	var stderr bytes.Buffer
	out := runStopWithWallClockCap(time.Nanosecond, &stderr, tx, func() stopCommandOutcome {
		<-releaseWorker
		return stopCommandOutcome{}
	})
	close(releaseWorker)
	awaitClose(t, bodyDone, "late stop worker after restoration failure")

	if out.code != 1 {
		t.Fatalf("timeout outcome = %+v, want nonzero", out)
	}
	if got := stderr.String(); !strings.Contains(got, "timed out after") || !strings.Contains(got, "restore failed for 'registered-alias': registry is read-only") {
		t.Fatalf("stderr = %q, want timeout and restoration failure", got)
	}
	if stdout.Len() != 0 {
		t.Fatalf("late worker output = %q, want no unregister success", stdout.String())
	}
	if second := tx.rollback(); second.performed {
		t.Fatalf("second rollback = %+v, want no repeated restoration", second)
	}
	if reg.registerCalls != 1 {
		t.Fatalf("Register calls = %d, want 1", reg.registerCalls)
	}
}

// A rollback while gc stop's own stop of the city runs (a wall-clock cap that
// gave up waiting for it) leaves the city unregistered and says so: the
// supervisor would relaunch a restored city under that stop. The stop ending
// afterwards neither restores nor commits the registration, and a repeated
// rollback has nothing more to report.
func TestSupervisorUnregisterTransactionRollbackDuringOwnStopLeavesCityUnregistered(t *testing.T) {
	tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
	if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
		t.Fatal(err)
	}
	if !tx.beginOwnStop() {
		t.Fatal("beginOwnStop on a removed registration = false, want true")
	}

	rollback := tx.rollback()
	if rollback.performed || !rollback.leftUnregistered || rollback.entry != entry {
		t.Fatalf("rollback during the own stop = %+v, want the city left unregistered", rollback)
	}
	var stderr bytes.Buffer
	writeSupervisorUnregisterRollback(&stderr, "gc stop", "wall-clock timeout", rollback)
	// The name is no longer registered, so the report gives the path to stop.
	if want := "gc stop: wall-clock timeout; left 'registered-alias' (" + entry.Path + ") unregistered so the supervisor does not relaunch it under a stop that may still be running; run gc stop " + shellQuotePath(entry.Path) + " to finish the stop\n"; stderr.String() != want {
		t.Fatalf("rollback report = %q, want %q", stderr.String(), want)
	}

	tx.endOwnStop()
	tx.commit()
	if again := tx.rollback(); again.performed || again.leftUnregistered {
		t.Fatalf("rollback after the own stop ended = %+v, want nothing more to report", again)
	}
	if reg.registerCalls != 0 || len(reg.entries) != 0 {
		t.Fatalf("registry %v after %d Register calls, want the city left unregistered", reg.entries, reg.registerCalls)
	}
	if stdout.Len() != 0 {
		t.Fatalf("output = %q, want no unregister success for a stop the cap gave up on", stdout.String())
	}
}

// Once gc stop's own stop has ended, the unregister settles as it does
// without one: a failed stop restores the exact registration, a successful
// one commits its removal.
func TestSupervisorUnregisterTransactionSettlesAsUsualOnceOwnStopEnds(t *testing.T) {
	t.Run("a failed stop restores the registration", func(t *testing.T) {
		tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
		if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
			t.Fatal(err)
		}
		if !tx.beginOwnStop() {
			t.Fatal("beginOwnStop on a removed registration = false, want true")
		}
		tx.endOwnStop()
		if rollback := tx.rollback(); !rollback.performed || rollback.err != nil || rollback.leftUnregistered {
			t.Fatalf("rollback after the own stop ended = %+v, want the registration restored", rollback)
		}
		if len(reg.entries) != 1 || reg.entries[0] != entry {
			t.Fatalf("registry = %v, want exact original entry %+v", reg.entries, entry)
		}
	})
	t.Run("a successful stop commits the removal", func(t *testing.T) {
		tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
		if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
			t.Fatal(err)
		}
		if !tx.beginOwnStop() {
			t.Fatal("beginOwnStop on a removed registration = false, want true")
		}
		tx.endOwnStop()
		tx.commit()
		if len(reg.entries) != 0 {
			t.Fatalf("registry = %v, want empty", reg.entries)
		}
		if got := strings.Count(stdout.String(), "Unregistered city 'registered-alias'"); got != 1 {
			t.Fatalf("commit output = %q, want one unregister success line", stdout.String())
		}
	})
}

// gc stop must not begin its own stop of a city once a wall-clock cap gave up
// on the stop: the cap fenced the unregister before it removed anything, or
// already restored (or failed to restore) the registration.
func TestSupervisorUnregisterTransactionOwnStopDoesNotBeginOnceACapGaveUp(t *testing.T) {
	for _, c := range []struct {
		name   string
		settle func(t *testing.T, tx *supervisorUnregisterTransaction, reg *supervisorUnregisterTransactionRegistry, entry supervisor.CityEntry, stdout io.Writer)
	}{
		{"fenced before removal", func(_ *testing.T, tx *supervisorUnregisterTransaction, _ *supervisorUnregisterTransactionRegistry, _ supervisor.CityEntry, _ io.Writer) {
			tx.rollback()
		}},
		{"restored", func(t *testing.T, tx *supervisorUnregisterTransaction, reg *supervisorUnregisterTransactionRegistry, entry supervisor.CityEntry, stdout io.Writer) {
			if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
				t.Fatal(err)
			}
			tx.rollback()
		}},
		{"restore failed", func(t *testing.T, tx *supervisorUnregisterTransaction, reg *supervisorUnregisterTransactionRegistry, entry supervisor.CityEntry, stdout io.Writer) {
			if _, err := tx.unregister(reg, entry, entry.Path, stdout); err != nil {
				t.Fatal(err)
			}
			reg.registerErr = errors.New("registry is read-only")
			tx.rollback()
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tx, reg, entry, stdout := newSupervisorUnregisterTransactionFixture(t)
			c.settle(t, tx, reg, entry, stdout)
			if tx.beginOwnStop() {
				t.Fatal("beginOwnStop after a cap gave up = true, want false")
			}
		})
	}
}

func TestUnregisterCityFromSupervisorWaitsForControllerStop(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var waitedPath string
	var waitedTimeout time.Duration
	waitForSupervisorControllerStopHook = func(path string, timeout time.Duration) error {
		waitedPath = path
		waitedTimeout = timeout
		return nil
	}

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 0)", handled, code)
	}
	if canonicalTestPath(waitedPath) != canonicalTestPath(cityPath) {
		t.Fatalf("waited for %q, want %q", waitedPath, cityPath)
	}
	if waitedTimeout != supervisorCityStopTimeout(cityPath) {
		t.Fatalf("wait timeout = %s, want %s", waitedTimeout, supervisorCityStopTimeout(cityPath))
	}
}

func TestUnregisterCityFromSupervisorUsesStopTimeoutForSupervisorCityStopWait(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "bright-lights"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var waitedPath string
	var waitedWantRunning bool
	var waitedTimeout time.Duration
	waitForSupervisorCityHook = func(path string, wantRunning bool, timeout time.Duration, _ io.Writer) error {
		waitedPath = path
		waitedWantRunning = wantRunning
		waitedTimeout = timeout
		return nil
	}
	waitForSupervisorControllerStopHook = func(string, time.Duration) error {
		return nil
	}

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 0); stderr=%q", handled, code, stderr.String())
	}
	if canonicalTestPath(waitedPath) != canonicalTestPath(cityPath) {
		t.Fatalf("waited for %q, want %q", waitedPath, cityPath)
	}
	if waitedWantRunning {
		t.Fatalf("waitForSupervisorCityHook wantRunning = true, want false")
	}
	if waitedTimeout != supervisorCityStopTimeout(cityPath) {
		t.Fatalf("wait timeout = %s, want %s", waitedTimeout, supervisorCityStopTimeout(cityPath))
	}
}

func TestUnregisterCityFromSupervisorWithForceSendsForceStop(t *testing.T) {
	useTempSupervisorCityHome(t)

	cityPath := filepath.Join(t.TempDir(), "force-city")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"force-city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "force-city"); err != nil {
		t.Fatal(err)
	}

	sockPath := controllerSocketPath(cityPath)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()         //nolint:errcheck
	defer os.Remove(sockPath) //nolint:errcheck

	type observedForceCommand struct {
		command                 string
		registeredBeforeCommand bool
	}
	commands := make(chan observedForceCommand, 1)
	go func() {
		conn, acceptErr := lis.Accept()
		if acceptErr != nil {
			return
		}
		defer conn.Close() //nolint:errcheck
		buf := make([]byte, 64)
		n, _ := conn.Read(buf)
		entries, listErr := reg.List()
		if listErr != nil {
			commands <- observedForceCommand{command: "list-error:" + listErr.Error()}
		} else {
			commands <- observedForceCommand{
				command:                 strings.TrimSpace(string(buf[:n])),
				registeredBeforeCommand: len(entries) == 1 && samePath(entries[0].Path, cityPath),
			}
		}
		conn.Write([]byte("ok\n")) //nolint:errcheck
	}()

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)
	waitForSupervisorControllerStopHook = func(string, time.Duration) error { return nil }

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisorWithForce(cityPath, &stdout, &stderr, "gc stop", true, nil)
	if !handled || code != 0 {
		t.Fatalf("unregisterCityFromSupervisorWithForce = (%t, %d), want (true, 0); stderr=%q", handled, code, stderr.String())
	}

	select {
	case got := <-commands:
		if got.command != "stop-force" {
			t.Fatalf("controller command = %q, want stop-force", got.command)
		}
		if !got.registeredBeforeCommand {
			t.Fatal("force stop reached controller after supervisor registry entry was removed")
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for force controller command")
	}
}

func TestUnregisterCityFromSupervisorWithForceKeepsRegistrationAfterAmbiguousStop(t *testing.T) {
	useTempSupervisorCityHome(t)

	cityPath := filepath.Join(t.TempDir(), "force-city")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"force-city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "force-city"); err != nil {
		t.Fatal(err)
	}
	commands := startStandaloneControllerWithReply(t, cityPath, nil)

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisorWithForce(cityPath, &stdout, &stderr, "gc stop", true, nil)
	if !handled || code != 1 {
		t.Fatalf("unregisterCityFromSupervisorWithForce = (%t, %d), want (true, 1); stderr=%q", handled, code, stderr.String())
	}
	select {
	case command := <-commands:
		if command != "stop-force" {
			t.Fatalf("controller command = %q, want stop-force", command)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for force controller command")
	}
	_, registered, err := registeredCityEntry(cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !registered {
		t.Fatal("city was unregistered after ambiguous controller stop")
	}
}

func useTempSupervisorCityHome(t *testing.T) {
	t.Helper()
	t.Setenv("GC_HOME", t.TempDir())
}

func TestUnregisterCityFromSupervisorSkipsProbesWhenCityDirMissing(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			reloads++
			return 0
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	// If the guard regresses, the stale waitForSupervisorControllerStopHook
	// default would call acquireControllerLock on the missing .gc dir and
	// surface the cascading "probing standalone controller" spew — fail
	// the test loudly if the probe path is entered.
	waitForSupervisorControllerStopHook = func(string, time.Duration) error {
		t.Fatalf("waitForSupervisorControllerStopHook called when city dir is gone")
		return nil
	}

	if err := os.RemoveAll(cityPath); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 0 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 0)", handled, code)
	}
	if !strings.Contains(stdout.String(), "Unregistered city 'bright-lights'") {
		t.Fatalf("stdout = %q, want success line for 'bright-lights'", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty (no cascading probe/restore spew)", stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1 (nudge supervisor reconcile)", reloads)
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty registry after unregister, got %v", entries)
	}
}

func TestUnregisterCityFromSupervisorReturnsReloadFailureWhenCityDirMissing(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	reloads := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_ io.Writer, stderr io.Writer) int {
			reloads++
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile queue is busy; try again shortly\n")
			return 1
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	waitForSupervisorControllerStopHook = func(string, time.Duration) error {
		t.Fatalf("waitForSupervisorControllerStopHook called when city dir is gone")
		return nil
	}

	if err := os.RemoveAll(cityPath); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 1 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 1)", handled, code)
	}
	if !strings.Contains(stdout.String(), "Unregistered city 'bright-lights'") {
		t.Fatalf("stdout = %q, want success line for 'bright-lights'", stdout.String())
	}
	if !strings.Contains(stderr.String(), "gc supervisor reload: reconcile queue is busy; try again shortly") {
		t.Fatalf("stderr = %q, want reload failure", stderr.String())
	}
	if strings.Contains(stderr.String(), "restored registration") || strings.Contains(stderr.String(), "restore failed") {
		t.Fatalf("stderr = %q, want reload failure only", stderr.String())
	}
	if reloads != 1 {
		t.Fatalf("reloadSupervisorHook called %d times, want 1", reloads)
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected empty registry after failed reload with missing city dir, got %v", entries)
	}
}

func TestReconcileCitiesUnregisterEventUsesManagedCityName(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	cityPath := filepath.Join(t.TempDir(), "basename-city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	close(done)
	supRec := events.NewFake()
	registry := newCityRegistry()
	registry.SetSupervisorRecorder(supRec)
	if err := registry.StorePendingRequestID(cityPath, "req-test-unregister"); err != nil {
		t.Fatal(err)
	}
	registry.Add(cityPath, &managedCity{
		name:    "effective-city",
		started: true,
		cancel:  func() {},
		done:    done,
	})

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	recorded := supRec.Events
	if len(recorded) != 1 {
		t.Fatalf("recorded %d supervisor events, want 1", len(recorded))
	}
	got := recorded[0]
	if got.Type != events.RequestResultCityUnregister {
		t.Fatalf("event.Type = %q, want %q", got.Type, events.RequestResultCityUnregister)
	}
	if got.Subject != "effective-city" {
		t.Fatalf("event.Subject = %q, want effective-city", got.Subject)
	}
	var payload api.CityUnregisterSucceededPayload
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.Name != "effective-city" {
		t.Fatalf("payload.Name = %q, want effective-city", payload.Name)
	}
	if payload.RequestID != "req-test-unregister" {
		t.Fatalf("payload.RequestID = %q, want req-test-unregister", payload.RequestID)
	}
}

func TestEmitCityUnregisterFailureEventUsesManagedCityName(t *testing.T) {
	supRec := events.NewFake()
	emitCityUnregisterTerminalEvent(
		supRec,
		"req-test-unregister",
		"effective-city",
		"/tmp/effective-city",
		errors.New("city did not exit"),
	)

	recorded := supRec.Events
	if len(recorded) != 1 {
		t.Fatalf("recorded %d supervisor events, want 1", len(recorded))
	}
	got := recorded[0]
	if got.Type != events.RequestFailed {
		t.Fatalf("event.Type = %q, want %q", got.Type, events.RequestFailed)
	}
	if got.Subject != "effective-city" {
		t.Fatalf("event.Subject = %q, want effective-city", got.Subject)
	}
	var payload api.RequestFailedPayload
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.RequestID != "req-test-unregister" {
		t.Fatalf("payload.RequestID = %q, want req-test-unregister", payload.RequestID)
	}
	if payload.Operation != api.RequestOperationCityUnregister {
		t.Fatalf("payload.Operation = %q, want %q", payload.Operation, api.RequestOperationCityUnregister)
	}
}

func TestReconcileCitiesEmitsCityCreateFailureForPendingConfigLoadError(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	cityPath := filepath.Join(t.TempDir(), "bad-city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bad-city"); err != nil {
		t.Fatal(err)
	}
	supRec := events.NewFake()
	registry := newCityRegistry()
	registry.SetSupervisorRecorder(supRec)
	if err := registry.StorePendingRequestID(cityPath, "req-test-create"); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	recorded := supRec.Events
	if len(recorded) != 1 {
		t.Fatalf("recorded %d supervisor events, want 1; stderr=%s", len(recorded), stderr.String())
	}
	got := recorded[0]
	if got.Type != events.RequestFailed {
		t.Fatalf("event.Type = %q, want %q", got.Type, events.RequestFailed)
	}
	if got.Subject != "bad-city" {
		t.Fatalf("event.Subject = %q, want bad-city", got.Subject)
	}
	var payload api.RequestFailedPayload
	if err := json.Unmarshal(got.Payload, &payload); err != nil {
		t.Fatalf("json.Unmarshal(payload): %v", err)
	}
	if payload.RequestID != "req-test-create" {
		t.Fatalf("payload.RequestID = %q, want req-test-create", payload.RequestID)
	}
	if payload.Operation != api.RequestOperationCityCreate {
		t.Fatalf("payload.Operation = %q, want %q", payload.Operation, api.RequestOperationCityCreate)
	}
	if payload.ErrorCode != "city_config_failed" {
		t.Fatalf("payload.ErrorCode = %q, want city_config_failed", payload.ErrorCode)
	}
	if _, ok, err := registry.ConsumePendingRequestID(cityPath); err != nil {
		t.Fatal(err)
	} else if ok {
		t.Fatal("pending request_id survived city create failure")
	}
}

func TestReconcileCitiesUnregisterSkipsRequestResultWithoutPendingRequestID(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())

	cityPath := filepath.Join(t.TempDir(), "basename-city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	close(done)
	supRec := events.NewFake()
	registry := newCityRegistry()
	registry.SetSupervisorRecorder(supRec)
	registry.Add(cityPath, &managedCity{
		name:    "effective-city",
		started: true,
		cancel:  func() {},
		done:    done,
	})

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	if len(supRec.Events) != 0 {
		t.Fatalf("recorded %d supervisor events without pending request_id, want 0: %#v", len(supRec.Events), supRec.Events)
	}
}

func TestUnregisterCityFromSupervisorRestoresRegistrationWhenControllerStopWaitFails(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	waitForSupervisorControllerStopHook = func(string, time.Duration) error {
		return io.EOF
	}

	var stdout, stderr bytes.Buffer
	handled, code := unregisterCityFromSupervisor(cityPath, &stdout, &stderr)
	if !handled || code != 1 {
		t.Fatalf("unregisterCityFromSupervisor = (%t, %d), want (true, 1)", handled, code)
	}
	if !strings.Contains(stderr.String(), "restored registration") {
		t.Fatalf("stderr = %q, want restore message", stderr.String())
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	resolvedCityPath := canonicalTestPath(cityPath)
	if len(entries) != 1 || entries[0].Path != resolvedCityPath {
		t.Fatalf("expected restored registry entry for %s, got %v", resolvedCityPath, entries)
	}
}

func TestControllerStatusForSupervisorManagedCityStopped(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	oldAlive := supervisorAliveHook
	oldRunning := supervisorCityRunningHook
	supervisorAliveHook = func() int { return 4242 }
	supervisorCityRunningHook = func(string) (bool, string, bool) { return false, "", true }
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
	})

	ctrl := controllerStatusForCity(cityPath)
	if ctrl.Running || ctrl.PID != 4242 || ctrl.Mode != "supervisor" {
		t.Fatalf("controller status = %+v, want stopped supervisor PID", ctrl)
	}
}

func TestControllerStatusForSupervisorManagedCityPreservesInitStatus(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	oldAlive := supervisorAliveHook
	oldRunning := supervisorCityRunningHook
	supervisorAliveHook = func() int { return 4242 }
	supervisorCityRunningHook = func(string) (bool, string, bool) { return false, "starting_bead_store", true }
	t.Cleanup(func() {
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
	})

	ctrl := controllerStatusForCity(cityPath)
	if ctrl.Running || ctrl.PID != 4242 || ctrl.Mode != "supervisor" || ctrl.Status != "starting_bead_store" {
		t.Fatalf("controller status = %+v, want init-progress supervisor PID", ctrl)
	}
}

func TestCmdStopSupervisorManagedCityReliesOnSupervisorCleanup(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	root := shortSocketTempDir(t, "gcstop-")

	cityPath := filepath.Join(root, "city")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	// The supervisor's controller serves the city until the unregister's
	// reconcile stops it.
	sockPath := filepath.Join(cityPath, ".gc", "controller.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close() //nolint:errcheck

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int {
			_ = lis.Close()
			if err := shutdownBeadsProvider(cityPath); err != nil {
				t.Fatalf("shutdownBeadsProvider: %v", err)
			}
			return 0
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return false, "", false },
		20*time.Millisecond,
		time.Millisecond,
	)

	stopped := make(chan struct{}, 1)
	go func() {
		for {
			conn, acceptErr := lis.Accept()
			if acceptErr != nil {
				return
			}
			buf := make([]byte, 32)
			n, _ := conn.Read(buf)
			switch line := string(buf[:n]); {
			case strings.Contains(line, "stop"):
				select {
				case stopped <- struct{}{}:
				default:
				}
				conn.Write([]byte("ok\n")) //nolint:errcheck
			case strings.Contains(line, "ping"):
				conn.Write([]byte("4242\n")) //nolint:errcheck
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	code := cmdStop([]string{cityPath}, &stdout, &stderr, 0, false)
	if code != 0 {
		t.Fatalf("cmdStop code = %d, want 0: %s", code, stderr.String())
	}
	select {
	case <-stopped:
		t.Fatal("did not expect a legacy controller stop request for a supervisor-managed city")
	case <-time.After(100 * time.Millisecond):
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected city to be unregistered after stop, got %v", entries)
	}

	ops := readOpLog(t, logFile)
	assertSingleStopWithBenignNoise(t, ops)
}

func TestReconcileCitiesNameDriftStopsBeadsProvider(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	root, err := os.MkdirTemp("", "gc-drift-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) }) //nolint:errcheck

	cityPath := filepath.Join(root, "city")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "new-name"); err != nil {
		t.Fatal(err)
	}

	cfg := config.DefaultCity("old-name")
	sp := runtime.NewFake()
	var cityOut, cityErr bytes.Buffer
	cr := newTestCityRuntime(t, CityRuntimeParams{
		CityPath: cityPath,
		CityName: "old-name",
		Cfg:      &cfg,
		SP:       sp,
		BuildFn: func(*config.City, runtime.Provider, beads.Store) DesiredStateResult {
			return DesiredStateResult{}
		},
		Rec:    events.Discard,
		Stdout: &cityOut,
		Stderr: &cityErr,
	})

	done := make(chan struct{})
	close(done)
	registry := newCityRegistry()
	registry.Add(cityPath, &managedCity{
		cr:      cr,
		name:    "old-name",
		started: true,
		cancel:  func() {},
		done:    done,
	})
	var stdout, stderr bytes.Buffer

	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	ops := readOpLog(t, logFile)
	assertSingleStopWithBenignNoise(t, ops)
}

func TestSupervisorCreatesControllerSocketForManagedCity(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := shortSocketTempDir(t, "gc-supervisor-city-")
	cleanupManagedDoltTestCity(t, cityPath)
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	cityToml := `[workspace]
name = "test-city"

[orders]
skip = ["beads-health", "cross-rig-deps", "gate-sweep", "jsonl-export", "reaper", "order-tracking-sweep", "orphan-sweep", "prune-branches", "spawn-storm-detect", "wisp-compact"]

[session]
provider = "fake"

[daemon]
shutdown_timeout = "100ms"
`
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "test-city"); err != nil {
		t.Fatal(err)
	}

	cr := newCityRegistry()
	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)

	sockPath := filepath.Join(canonicalTestPath(cityPath), ".gc", "controller.sock")
	if _, err := os.Stat(sockPath); err != nil {
		t.Fatalf("controller.sock not created at %s after reconcileCities: %v", sockPath, err)
	}

	if pid := controllerAlive(canonicalTestPath(cityPath)); pid == 0 {
		t.Fatal("controller socket exists but does not respond to ping")
	}
	identity := probeControllerIdentity(canonicalTestPath(cityPath))
	if identity.PID != os.Getpid() || identity.HostingMode != controllerHostingSupervisor {
		t.Fatalf("controller identity = %+v, want PID %d hosted by supervisor", identity, os.Getpid())
	}

	// Verify convergence commands are routed through the event loop.
	// An unknown command returns a domain error rather than the "no bead store"
	// sentinel, proving the full socket → event-loop → handler path is wired.
	reply, err := sendConvergenceRequest(canonicalTestPath(cityPath), convergenceRequest{
		Command: "list", // not a valid command; exercises the handler dispatch path
	})
	if err != nil {
		t.Fatalf("sendConvergenceRequest: %v", err)
	}
	if strings.Contains(reply.Error, "convergence not available") {
		t.Fatalf("convergence event loop wired but convHandler is nil; got: %q", reply.Error)
	}
	if !strings.Contains(reply.Error, "unknown convergence command") {
		t.Fatalf("expected 'unknown convergence command' error, got: %q", reply.Error)
	}

	// Cleanup: cancel the city goroutine and wait for it to exit.
	if done := cr.CancelCity(canonicalTestPath(cityPath)); done != nil {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("city goroutine did not exit in time")
		}
	}
}

var testGitEnvBlacklist = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
}

func initBarePackRepo(t *testing.T, name string) string {
	t.Helper()

	root := t.TempDir()
	workDir := filepath.Join(root, "work")
	bareDir := filepath.Join(root, name+".git")

	mustGit(t, "", "init", workDir)
	if err := os.MkdirAll(filepath.Join(workDir, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	packToml := strings.Join([]string{
		"[pack]",
		`name = "` + name + `"`,
		`version = "1.0.0"`,
		"schema = 1",
		"",
		"[[agent]]",
		`name = "worker"`,
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(workDir, "pack.toml"), []byte(packToml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "prompts", "worker.md"), []byte("you are a worker"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, workDir, "add", "-A")
	mustGit(t, workDir, "commit", "-m", "initial")
	mustGit(t, workDir, "clone", "--bare", workDir, bareDir)
	return bareDir
}

func mustGit(t *testing.T, dir string, args ...string) {
	t.Helper()

	fullArgs := append([]string{"-c", "core.hooksPath="}, args...)
	cmd := exec.Command("git", fullArgs...)
	if dir != "" {
		cmd.Dir = dir
	}
	for _, env := range os.Environ() {
		if key, _, ok := strings.Cut(env, "="); ok && testGitEnvBlacklist[key] {
			continue
		}
		cmd.Env = append(cmd.Env, env)
	}
	cmd.Env = append(cmd.Env,
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@test.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %s: %s: %v", strings.Join(args, " "), string(out), err)
	}
}

func TestWaitForSupervisorCityPrintsStatusChanges(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	statuses := []string{"loading_config", "starting_bead_store", "resolving_formulas", "starting_agents"}
	callIdx := 0
	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, _ io.Writer) int { return 0 },
		func() int { return 4242 },
		func(string) (bool, string, bool) {
			if callIdx >= len(statuses) {
				return true, "", true
			}
			s := statuses[callIdx]
			callIdx++
			return false, s, true
		},
		2*time.Second,
		time.Millisecond,
	)

	var stdout bytes.Buffer
	err := waitForSupervisorCity("/fake/city", true, 2*time.Second, &stdout)
	if err != nil {
		t.Fatalf("waitForSupervisorCity error = %v", err)
	}
	out := stdout.String()
	for _, expected := range []string{
		"Loading configuration...",
		"Starting bead store...",
		"Resolving formulas...",
		"Starting agents...",
	} {
		if !strings.Contains(out, expected) {
			t.Errorf("stdout = %q, want %q", out, expected)
		}
	}
}

func TestListCitiesIncludesInitStatus(t *testing.T) {
	reg := newCityRegistry()
	reg.Add("/running", &managedCity{
		name:    "running-city",
		started: true,
		cr:      &CityRuntime{cityName: "running-city"},
	})
	// Add init status via BatchUpdate (city not in main map yet).
	reg.BatchUpdate(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		_ map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		initStatus["/loading"] = cityInitProgress{name: "loading-city", status: "starting_bead_store"}
	})

	list := reg.ListCities()
	if len(list) != 2 {
		t.Fatalf("ListCities() returned %d cities, want 2", len(list))
	}

	found := map[string]bool{}
	for _, ci := range list {
		found[ci.Name] = true
		switch ci.Name {
		case "running-city":
			if !ci.Running {
				t.Error("running-city should be Running=true")
			}
			if ci.Status != "" {
				t.Errorf("running-city Status = %q, want empty", ci.Status)
			}
		case "loading-city":
			if ci.Running {
				t.Error("loading-city should be Running=false")
			}
			if ci.Status != "starting_bead_store" {
				t.Errorf("loading-city Status = %q, want starting_bead_store", ci.Status)
			}
		}
	}
	if !found["running-city"] || !found["loading-city"] {
		t.Fatalf("missing expected cities in %v", list)
	}
}

func TestReconcileCitiesSkipsCityAlreadyInitializing(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatal(err)
	}

	registry := newCityRegistry()
	registry.BatchUpdate(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		_ map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		initStatus[cityPath] = cityInitProgress{name: "bright-lights", status: "starting_bead_store"}
	})

	var stdout, stderr bytes.Buffer
	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	registry.ReadCallback(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if _, ok := initStatus[cityPath]; !ok {
			t.Fatalf("initStatus missing for %s after reconcile", cityPath)
		}
		if rec := initFailures[cityPath]; rec != nil {
			t.Fatalf("unexpected init failure while city was already initializing: %+v", rec)
		}
	})
}

func TestReconcileCitiesAutoUnregistersAbsentDirectory(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	missingPath := filepath.Join(t.TempDir(), "gone-city")
	if err := reg.Register(missingPath, "gone-city"); err != nil {
		t.Fatal(err)
	}

	registry := newCityRegistry()
	var stdout, stderr bytes.Buffer

	for i := 0; i < staleCityDirAbsentThreshold; i++ {
		reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Path == missingPath {
			t.Fatalf("city %q should have been auto-unregistered after %d cycles, but is still registered", missingPath, staleCityDirAbsentThreshold)
		}
	}
	if !strings.Contains(stderr.String(), "auto-unregistering") {
		t.Fatalf("stderr should mention auto-unregistering, got: %s", stderr.String())
	}
}

func TestReconcileCitiesDoesNotUnregisterBeforeThreshold(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	missingPath := filepath.Join(t.TempDir(), "gone-city")
	if err := reg.Register(missingPath, "gone-city"); err != nil {
		t.Fatal(err)
	}

	registry := newCityRegistry()
	var stdout, stderr bytes.Buffer

	for i := 0; i < staleCityDirAbsentThreshold-1; i++ {
		reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)
	}

	entries, err := reg.List()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, e := range entries {
		if e.Path == missingPath {
			found = true
		}
	}
	if !found {
		t.Fatalf("city %q should still be registered after %d cycles (threshold is %d)", missingPath, staleCityDirAbsentThreshold-1, staleCityDirAbsentThreshold)
	}
}

func TestReconcileCitiesResetsAbsentCounterWhenDirectoryReappears(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	cityPath := filepath.Join(t.TempDir(), "flaky-city")
	if err := reg.Register(cityPath, "flaky-city"); err != nil {
		t.Fatal(err)
	}

	registry := newCityRegistry()
	var stdout, stderr bytes.Buffer

	for i := 0; i < staleCityDirAbsentThreshold-1; i++ {
		reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)
	}

	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	reconcileCities(context.Background(), reg, registry, supervisor.PublicationConfig{}, &stdout, &stderr)

	var dirAbsent int
	registry.ReadCallback(func(
		_ map[string]*managedCity,
		_ map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if rec := initFailures[cityPath]; rec != nil {
			dirAbsent = rec.dirAbsent
		}
	})
	if dirAbsent != 0 {
		t.Fatalf("dirAbsent = %d after directory reappeared, want 0", dirAbsent)
	}
}

func TestPublishManagedCityWaitsForInitialReconcileBeforeRunning(t *testing.T) {
	registry := newCityRegistry()
	cityPath := "/tmp/bright-lights"
	cs := &controllerState{}
	mc := &managedCity{
		cr:     &CityRuntime{cityName: "bright-lights", cs: cs},
		name:   "bright-lights",
		status: "adopting_sessions",
	}

	registry.BatchUpdate(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		initStatus[cityPath] = cityInitProgress{name: "bright-lights", status: "checking_agent_images"}
		initFailures[cityPath] = &initFailRecord{lastError: "old failure"}
	})

	if alreadyRunning := publishManagedCity(registry, cityPath, mc); alreadyRunning {
		t.Fatal("publishManagedCity reported already running for a new city")
	}

	cities := registry.ListCities()
	if len(cities) != 1 {
		t.Fatalf("ListCities() returned %d cities, want 1", len(cities))
	}
	if cities[0].Running {
		t.Fatalf("city Running = true before startup reconcile: %+v", cities[0])
	}
	if cities[0].Status != "starting_agents" {
		t.Fatalf("city Status = %q, want starting_agents while startup reconcile runs", cities[0].Status)
	}
	if got := registry.CityState("bright-lights"); got != nil {
		t.Fatalf("CityState() = %#v before startup reconcile, want nil", got)
	}

	registry.ReadCallback(func(
		_ map[string]*managedCity,
		initStatus map[string]cityInitProgress,
		initFailures map[string]*initFailRecord,
		_ map[string]*panicRecord,
	) {
		if _, ok := initStatus[cityPath]; ok {
			t.Fatalf("initStatus[%s] still present after publish", cityPath)
		}
		if _, ok := initFailures[cityPath]; ok {
			t.Fatalf("initFailures[%s] still present after publish", cityPath)
		}
	})
}

func TestSupervisorCityStartTimeoutHonorsDaemonStartReadyTimeout(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "big-city"

[daemon]
start_ready_timeout = "9m"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 60 * time.Second
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStartTimeout(cityPath)
	if got != 9*time.Minute {
		t.Errorf("supervisorCityStartTimeout = %v, want 9m (daemon.start_ready_timeout override)", got)
	}
}

func TestSupervisorCityStartTimeoutSessionTimeoutCanExtend(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "patient-city"

[session]
startup_timeout = "12m"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 60 * time.Second
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStartTimeout(cityPath)
	if got != 12*time.Minute {
		t.Errorf("supervisorCityStartTimeout = %v, want 12m (session.startup_timeout override)", got)
	}
}

func TestSupervisorCityStartTimeoutHonorsExplicitDaemonTimeoutBelowPackageDefault(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "small-ci-city"

[daemon]
start_ready_timeout = "30s"

[session]
startup_timeout = "1s"

[[agent]]
name = "worker"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 5 * time.Minute
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStartTimeout(cityPath)
	if got != 30*time.Second {
		t.Errorf("supervisorCityStartTimeout = %v, want 30s (explicit daemon.start_ready_timeout)", got)
	}
}

func TestSupervisorCityStartTimeoutSessionTimeoutExtendsDaemonTimeout(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "patient-big-city"

[daemon]
start_ready_timeout = "6m"

[session]
startup_timeout = "12m"

[[agent]]
name = "worker"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 60 * time.Second
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStartTimeout(cityPath)
	if got != 12*time.Minute {
		t.Errorf("supervisorCityStartTimeout = %v, want 12m (session.startup_timeout extends daemon.start_ready_timeout)", got)
	}
}

func TestSupervisorCityStartTimeoutWithoutExplicitKnobUsesPackageDefault(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "default-city"

[session]
startup_timeout = "1s"

[[agent]]
name = "mayor"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 4 * time.Minute
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStartTimeout(cityPath)
	if got != 4*time.Minute {
		t.Errorf("supervisorCityStartTimeout = %v, want 4m (package default, no daemon override)", got)
	}
}

func TestSupervisorCityStopTimeoutUsesStopFloorIndependentOfStartReadyDefault(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(`
[workspace]
name = "stop-city"

[[agent]]
name = "worker"
`), 0o644); err != nil {
		t.Fatal(err)
	}

	oldTimeout := supervisorCityReadyTimeout
	supervisorCityReadyTimeout = 5 * time.Minute
	t.Cleanup(func() { supervisorCityReadyTimeout = oldTimeout })

	got := supervisorCityStopTimeout(cityPath)
	if got != supervisorCityStopTimeoutFloor {
		t.Errorf("supervisorCityStopTimeout = %v, want stop floor %v", got, supervisorCityStopTimeoutFloor)
	}
}

func TestSupervisorCityReadyTimeoutDefaultMatchesConfigDefault(t *testing.T) {
	// The package-level default must track config.DefaultStartReadyTimeout
	// so production cities get the configured budget when no explicit
	// override is set.
	if supervisorCityReadyTimeout != config.DefaultStartReadyTimeout {
		t.Errorf("supervisorCityReadyTimeout = %v, want %v (config.DefaultStartReadyTimeout)",
			supervisorCityReadyTimeout, config.DefaultStartReadyTimeout)
	}
}

func TestStartupSessionComputationsDoNotQueryBeadStore(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "ops.log")
	script := writeSpyScript(t, logFile)
	t.Setenv("GC_BEADS", "exec:"+script)

	cfg := config.DefaultCity("bright-lights")
	cfg.Agents = []config.Agent{
		{
			Name:              "worker",
			Dir:               "gascity",
			Suspended:         true,
			IdleTimeout:       "5m",
			MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2),
		},
		{
			Name:        "solo",
			IdleTimeout: "5m",
		},
	}

	sp := runtime.NewFake()
	suspended := computeSuspendedNames(&cfg, "bright-lights", "/fake/city")
	poolSessions := computePoolSessions(&cfg, "bright-lights", "/fake/city", sp)
	poolDeathHandlers := computePoolDeathHandlers(&cfg, "bright-lights", "/fake/city", sp, nil)
	idleTracker := buildIdleTracker(&cfg, "bright-lights", "/fake/city", sp)

	if len(suspended) == 0 {
		t.Fatal("computeSuspendedNames() returned no entries")
	}
	if len(poolSessions) != 2 {
		t.Fatalf("computePoolSessions() returned %d entries, want 2", len(poolSessions))
	}
	if len(poolDeathHandlers) != 0 && len(poolDeathHandlers) != 2 {
		t.Fatalf("computePoolDeathHandlers() returned %d handlers, want 0 or 2", len(poolDeathHandlers))
	}
	if idleTracker == nil {
		t.Fatal("buildIdleTracker() returned nil, want tracker")
	}

	if ops := readOpLog(t, logFile); len(ops) != 0 {
		t.Fatalf("startup session computations should not touch bead store, got ops %v", ops)
	}
}

// confirmCrossCitySupervisorImpact tests
//
// These tests verify the warn-and-confirm guard added to prevent
// `gc init` / `gc register` from silently cycling the global supervisor
// (and all other registered cities' in-flight work) without the operator's
// explicit knowledge. See the bead for the incident that motivated this.

func TestConfirmCrossCitySupervisorImpactSingleCityProceedsSilently(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "only-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "only-city"); err != nil {
		t.Fatalf("seed register: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("single-city case should proceed; stderr=%q", stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("single-city case should emit no warning; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactSupervisorDeadProceedsSilently(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 0 } // supervisor absent
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("supervisor-absent case should proceed; stderr=%q", stderr.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("supervisor-absent case should emit no warning; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactAssumeYesProceedsWithWarning(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = true
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("--yes case should proceed; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "other-city") {
		t.Errorf("warning should list other-city; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "--yes") {
		t.Errorf("warning should note --yes was honored; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactPromptYProceeds(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = false
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	oldStdin := confirmCrossCitySupervisorImpactStdin
	confirmCrossCitySupervisorImpactStdin = strings.NewReader("y\n")
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdin = oldStdin })

	oldTerm := confirmCrossCitySupervisorImpactStdinIsTerminal
	confirmCrossCitySupervisorImpactStdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdinIsTerminal = oldTerm })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("user-entered y should proceed; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Continue?") {
		t.Errorf("prompt should be emitted; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactPromptNAborts(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = false
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	oldStdin := confirmCrossCitySupervisorImpactStdin
	confirmCrossCitySupervisorImpactStdin = strings.NewReader("n\n")
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdin = oldStdin })

	oldTerm := confirmCrossCitySupervisorImpactStdinIsTerminal
	confirmCrossCitySupervisorImpactStdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdinIsTerminal = oldTerm })

	var stderr bytes.Buffer
	if confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("user-entered n should abort; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "Aborted") {
		t.Errorf("abort path should emit 'Aborted'; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactPromptEmptyDefaultsToNo(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = false
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	oldStdin := confirmCrossCitySupervisorImpactStdin
	confirmCrossCitySupervisorImpactStdin = strings.NewReader("\n")
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdin = oldStdin })

	oldTerm := confirmCrossCitySupervisorImpactStdinIsTerminal
	confirmCrossCitySupervisorImpactStdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdinIsTerminal = oldTerm })

	var stderr bytes.Buffer
	if confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("empty input should default to abort; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactNonTerminalStdinProceedsSilently(t *testing.T) {
	// CI, scripts, pipes, `< /dev/null` all give a non-terminal stdin.
	// In those contexts the guard cannot meaningfully prompt; it must
	// warn (audit trail) and proceed, not abort. Aborting would break
	// every scripted `gc init` / `gc register` invocation, including
	// the acceptance test suite. See PR #2638 CI failure.
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldTerm := confirmCrossCitySupervisorImpactStdinIsTerminal
	confirmCrossCitySupervisorImpactStdinIsTerminal = func() bool { return false }
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdinIsTerminal = oldTerm })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("non-terminal stdin should proceed silently; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "other-city") {
		t.Errorf("warning should still be printed for audit; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "stdin is not a terminal") {
		t.Errorf("non-tty notice should be printed; stderr=%q", stderr.String())
	}
	if strings.Contains(stderr.String(), "Continue?") {
		t.Errorf("prompt MUST NOT be emitted on non-tty path; stderr=%q", stderr.String())
	}
}

func TestConfirmCrossCitySupervisorImpactWarnsAboutAllOtherCities(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	otherA := filepath.Join(t.TempDir(), "city-a")
	otherB := filepath.Join(t.TempDir(), "city-b")
	otherC := filepath.Join(t.TempDir(), "city-c")
	for _, p := range []string{otherA, otherB, otherC} {
		if err := reg.Register(p, filepath.Base(p)); err != nil {
			t.Fatalf("seed register %s: %v", p, err)
		}
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = true
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("--yes should proceed; stderr=%q", stderr.String())
	}
	out := stderr.String()
	for _, name := range []string{"city-a", "city-b", "city-c"} {
		if !strings.Contains(out, name) {
			t.Errorf("warning should list %q; stderr=%q", name, out)
		}
	}
	if !strings.Contains(out, "3 other registered cities") {
		t.Errorf("warning should report count of 3 (plural); stderr=%q", out)
	}
}

func TestConfirmCrossCitySupervisorImpactNoPromptWarnsAndProceeds(t *testing.T) {
	// promptOnImpact=false models operational entry points (gc start): the
	// warning is still printed for the audit trail, but the guard proceeds
	// without blocking — even on an interactive terminal where it otherwise
	// would prompt. See PR #2638 review (gc start has no --yes bypass).
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")
	otherPath := filepath.Join(t.TempDir(), "other-city")
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(otherPath, "other-city"); err != nil {
		t.Fatalf("seed register other: %v", err)
	}

	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 1234 }
	t.Cleanup(func() { supervisorAliveHook = oldAlive })

	oldYes := assumeYesForSupervisorCycle
	assumeYesForSupervisorCycle = false
	t.Cleanup(func() { assumeYesForSupervisorCycle = oldYes })

	// A real terminal would normally trigger the prompt; promptOnImpact=false
	// must suppress it regardless.
	oldTerm := confirmCrossCitySupervisorImpactStdinIsTerminal
	confirmCrossCitySupervisorImpactStdinIsTerminal = func() bool { return true }
	t.Cleanup(func() { confirmCrossCitySupervisorImpactStdinIsTerminal = oldTerm })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, false, &stderr) {
		t.Errorf("non-prompting entry point should proceed; stderr=%q", stderr.String())
	}
	out := stderr.String()
	if !strings.Contains(out, "other-city") {
		t.Errorf("warning should still list other-city for audit; stderr=%q", out)
	}
	if !strings.Contains(out, "does not gate on cross-city impact") {
		t.Errorf("warn-and-proceed notice should be printed; stderr=%q", out)
	}
	if strings.Contains(out, "Continue?") {
		t.Errorf("prompt MUST NOT be emitted when promptOnImpact is false; stderr=%q", out)
	}
}

// erroringSupervisorRegistry is a test double that fails List with a fixed
// error, used to validate the fail-open-with-warning behavior on registry
// read errors (PR #2638 review feedback C1).
type erroringSupervisorRegistry struct{ err error }

func (e *erroringSupervisorRegistry) List() ([]supervisor.CityEntry, error) { return nil, e.err }
func (e *erroringSupervisorRegistry) Register(_, _ string) error            { return nil }
func (e *erroringSupervisorRegistry) Unregister(_ string) error             { return nil }

func TestConfirmCrossCitySupervisorImpactRegistryReadErrorFailsOpenWithWarning(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "new-city")

	oldRegistry := newSupervisorRegistry
	newSupervisorRegistry = func() supervisorRegistry {
		return &erroringSupervisorRegistry{err: errors.New("simulated registry I/O fault")}
	}
	t.Cleanup(func() { newSupervisorRegistry = oldRegistry })

	var stderr bytes.Buffer
	if !confirmCrossCitySupervisorImpact(cityPath, true, &stderr) {
		t.Errorf("registry read error should fail open (proceed); stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "unable to read city registry") {
		t.Errorf("registry read error should emit warning; stderr=%q", stderr.String())
	}
	if !strings.Contains(stderr.String(), "simulated registry I/O fault") {
		t.Errorf("registry read error should include the underlying error message; stderr=%q", stderr.String())
	}
}

func TestNormalizeRegisteredCityPathResolvesSymlinks(t *testing.T) {
	root := t.TempDir()
	realCity := filepath.Join(root, "real-city")
	if err := os.MkdirAll(realCity, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link-city")
	if err := os.Symlink(realCity, link); err != nil {
		t.Skip("symlinks not supported")
	}

	got, err := normalizeRegisteredCityPath(link)
	if err != nil {
		t.Fatalf("normalizeRegisteredCityPath(%q): %v", link, err)
	}
	want := normalizePathForCompare(realCity)
	if got != want {
		t.Fatalf("normalizeRegisteredCityPath(%q) = %q, want %q", link, got, want)
	}
}

// TestIsStructuralInitFailureMessageDetectsSchemaVersionGate pins #4484:
// a bd schema-version gate ("database is at vN, binary knows up to vM")
// is a structural failure -- no retry, and no city.toml edit, can ever
// resolve it, since the fix is an out-of-band bd binary upgrade. Ordinary
// transient failures (a lock held, a socket busy) must not match.
func TestIsStructuralInitFailureMessageDetectsSchemaVersionGate(t *testing.T) {
	structural := `init: beads lifecycle: init city beads: bd list: exit status 1: { "error": "schema version mismatch: database is at v53, binary knows up to v49 (4 migrations ahead)", "schema_skew": {"current_version":53,"delta":4,"required_version":49}, "schema_version": 1 }`
	if !isStructuralInitFailureMessage(structural) {
		t.Errorf("isStructuralInitFailureMessage(%q) = false, want true", structural)
	}

	transient := "controller lock: lock held by another process"
	if isStructuralInitFailureMessage(transient) {
		t.Errorf("isStructuralInitFailureMessage(%q) = true, want false", transient)
	}
}

// TestInitFailureBackoffDelayEscalatesStructuralFailuresBeyondTransientCeiling
// pins #4484: gc supervisor previously applied the same capped exponential
// backoff (10s doubling to a 5-minute ceiling) to every init failure,
// including a structural schema-version gate that retrying can never
// resolve -- observed live retrying at the 5-minute ceiling for ~6 days
// straight. A structural failure must back off to a far longer interval
// immediately (not escalate gradually like a transient one), while
// ordinary transient failures keep their existing behavior unchanged.
func TestInitFailureBackoffDelayEscalatesStructuralFailuresBeyondTransientCeiling(t *testing.T) {
	structuralMsg := `init: bd list: exit status 1: schema version mismatch: database is at v53, binary knows up to v49 (4 migrations ahead)`

	if got := initFailureBackoffDelay(1, structuralMsg); got != structuralInitFailureBackoff {
		t.Errorf("initFailureBackoffDelay(1, structural) = %s, want %s (should not use the transient ceiling even on the first failure)", got, structuralInitFailureBackoff)
	}
	if got := initFailureBackoffDelay(27, structuralMsg); got != structuralInitFailureBackoff {
		t.Errorf("initFailureBackoffDelay(27, structural) = %s, want %s", got, structuralInitFailureBackoff)
	}

	transientMsg := "controller lock: lock held by another process"
	if got, want := initFailureBackoffDelay(1, transientMsg), 10*time.Second; got != want {
		t.Errorf("initFailureBackoffDelay(1, transient) = %s, want %s (unchanged transient behavior)", got, want)
	}
	if got, want := initFailureBackoffDelay(7, transientMsg), 5*time.Minute; got != want {
		t.Errorf("initFailureBackoffDelay(7, transient) = %s, want %s (transient ceiling unchanged)", got, want)
	}
	if got := initFailureBackoffDelay(7, transientMsg); got == structuralInitFailureBackoff {
		t.Errorf("initFailureBackoffDelay(7, transient) = %s, must not equal the structural backoff by coincidence", got)
	}
}

// TestSessionStartOwnedByReconciler pins who owns a session start: a worker
// site, a city whose controller answers, and a registered city (supervisor
// running or not) defer to the reconciler; a registry that cannot be read is
// an error, never "unregistered".
func TestSessionStartOwnedByReconciler(t *testing.T) {
	const corruptRegistry = "[[cities]]\n  path = \"/x\"\n  name = \"broken\n"
	writeRegistry := func(t *testing.T, data string) string {
		t.Helper()
		path := supervisor.RegistryPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		name string
		// setup prepares the city and registry and returns the city path.
		setup     func(t *testing.T) string
		want      bool
		wantErrIn []string
		noDials   bool
	}{
		{
			name: "worker site",
			setup: func(t *testing.T) string {
				cityDir, _ := newWorkerSiteSessionCity(t, nil)
				writeRegistry(t, corruptRegistry)
				return cityDir
			},
			want:    true,
			noDials: true,
		},
		{
			name: "controller answers ping, corrupt registry",
			setup: func(t *testing.T) string {
				cityDir := shortSocketTempDir(t, "gc-owned-city-")
				startFakeControllerSocket(t, cityDir, "4242\n")
				writeRegistry(t, corruptRegistry)
				return cityDir
			},
			want: true,
		},
		{
			name: "registered, no sockets",
			setup: func(t *testing.T) string {
				cityDir := t.TempDir()
				if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityDir, "owned-city"); err != nil {
					t.Fatal(err)
				}
				return cityDir
			},
			want: true,
		},
		{
			name: "registry lists other cities only",
			setup: func(t *testing.T) string {
				if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(t.TempDir(), "other-city"); err != nil {
					t.Fatal(err)
				}
				return t.TempDir()
			},
			want: false,
		},
		{
			name:  "cities.toml missing",
			setup: func(t *testing.T) string { return t.TempDir() },
			want:  false,
		},
		{
			name: "corrupt cities.toml",
			setup: func(t *testing.T) string {
				writeRegistry(t, corruptRegistry)
				return t.TempDir()
			},
			wantErrIn: []string{"parsing registry"},
		},
		{
			name: "unreadable cities.toml",
			setup: func(t *testing.T) string {
				if os.Geteuid() == 0 {
					t.Skip("root reads a mode-0 file")
				}
				path := writeRegistry(t, "")
				if err := os.Chmod(path, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(path, 0o644) })
				return t.TempDir()
			},
			wantErrIn: []string{"reading registry"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetControlPlaneForTest(t)
			t.Setenv("GC_HOME", shortSocketTempDir(t, "gc-home-"))
			t.Setenv("XDG_RUNTIME_DIR", shortSocketTempDir(t, "gc-run-"))
			cityDir := tc.setup(t)
			var dials *atomic.Int32
			if tc.noDials {
				dials = countSocketDials(t)
			}

			got, err := sessionStartOwnedByReconciler(cityDir)
			if len(tc.wantErrIn) > 0 {
				if err == nil {
					t.Fatalf("sessionStartOwnedByReconciler = (%v, nil), want an error", got)
				}
				for _, want := range append([]string{supervisor.RegistryPath()}, tc.wantErrIn...) {
					if !strings.Contains(err.Error(), want) {
						t.Fatalf("error = %q, want it to contain %q", err, want)
					}
				}
				if got {
					t.Fatal("owned = true alongside an error, want false")
				}
				return
			}
			if err != nil {
				t.Fatalf("sessionStartOwnedByReconciler: %v", err)
			}
			if got != tc.want {
				t.Fatalf("sessionStartOwnedByReconciler = %v, want %v", got, tc.want)
			}
			if dials != nil && dials.Load() != 0 {
				t.Fatalf("socket dials = %d, want 0", dials.Load())
			}
		})
	}
}

// TestSessionStartAwaitsSupervisor pins the one city whose session starts
// wait for the supervisor: registered with it while neither the city's
// controller nor the supervisor answers. A worker site and a city with a
// live controller or supervisor have someone to start the session; an
// unregistered city starts it in-process; a registry that cannot be read is
// an error.
func TestSessionStartAwaitsSupervisor(t *testing.T) {
	const corruptRegistry = "[[cities]]\n  path = \"/x\"\n  name = \"broken\n"
	writeRegistry := func(t *testing.T, data string) {
		t.Helper()
		path := supervisor.RegistryPath()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	register := func(t *testing.T, cityDir string) {
		t.Helper()
		if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityDir, "awaits-city"); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name string
		// setup prepares the city, registry and sockets and returns the city path.
		setup   func(t *testing.T) string
		want    bool
		wantErr bool
		noDials bool
	}{
		{
			name: "registered, no controller or supervisor",
			setup: func(t *testing.T) string {
				cityDir := shortSocketTempDir(t, "gc-awaits-city-")
				register(t, cityDir)
				return cityDir
			},
			want: true,
		},
		{
			name: "registered, supervisor answers",
			setup: func(t *testing.T) string {
				cityDir := shortSocketTempDir(t, "gc-awaits-city-")
				register(t, cityDir)
				startFakeUnixSocket(t, supervisorSocketPath(), func(line string) string {
					if line == "ping" {
						return "4242\n"
					}
					return ""
				})
				return cityDir
			},
		},
		{
			name: "registered, controller answers",
			setup: func(t *testing.T) string {
				cityDir := shortSocketTempDir(t, "gc-awaits-city-")
				register(t, cityDir)
				startFakeControllerSocket(t, cityDir, "4242\n")
				return cityDir
			},
		},
		{
			name: "worker site, corrupt registry",
			setup: func(t *testing.T) string {
				cityDir, _ := newWorkerSiteSessionCity(t, nil)
				writeRegistry(t, corruptRegistry)
				return cityDir
			},
			noDials: true,
		},
		{
			name: "unregistered",
			setup: func(t *testing.T) string {
				register(t, t.TempDir())
				return shortSocketTempDir(t, "gc-awaits-city-")
			},
		},
		{
			name: "corrupt cities.toml",
			setup: func(t *testing.T) string {
				writeRegistry(t, corruptRegistry)
				return shortSocketTempDir(t, "gc-awaits-city-")
			},
			wantErr: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resetControlPlaneForTest(t)
			t.Setenv("GC_HOME", shortSocketTempDir(t, "gc-home-"))
			t.Setenv("XDG_RUNTIME_DIR", shortSocketTempDir(t, "gc-run-"))
			cityDir := tc.setup(t)
			var dials *atomic.Int32
			if tc.noDials {
				dials = countSocketDials(t)
			}

			got, err := sessionStartAwaitsSupervisor(cityDir)
			if tc.wantErr {
				if err == nil || !strings.Contains(err.Error(), supervisor.RegistryPath()) {
					t.Fatalf("sessionStartAwaitsSupervisor = (%v, %v), want an error naming %s", got, err, supervisor.RegistryPath())
				}
				return
			}
			if err != nil {
				t.Fatalf("sessionStartAwaitsSupervisor: %v", err)
			}
			if got != tc.want {
				t.Fatalf("sessionStartAwaitsSupervisor = %v, want %v", got, tc.want)
			}
			if dials != nil && dials.Load() != 0 {
				t.Fatalf("socket dials = %d, want 0", dials.Load())
			}
		})
	}
}

// Issue #5333: a supervisor reload that times out waiting for the reconcile
// acknowledgement reached the supervisor; registration must fall through to
// the readiness wait instead of failing before it.
func TestRegisterCityWithSupervisorTreatsReloadTimeoutAsAsyncStart(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(cityPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	withSupervisorTestHooks(
		t,
		func(_, _ io.Writer) int { return 0 },
		func(_, stderr io.Writer) int {
			_, _ = io.WriteString(stderr, "gc supervisor reload: reconcile did not finish before timeout\n")
			return 1
		},
		func() int { return 4242 },
		func(string) (bool, string, bool) { return true, "running", true },
		time.Second,
		time.Millisecond,
	)
	waitCalled := false
	waitForSupervisorCityHook = func(_ string, _ bool, _ time.Duration, _ io.Writer) error {
		waitCalled = true
		return nil
	}

	var stdout, stderr bytes.Buffer
	code := registerCityWithSupervisor(cityPath, &stdout, &stderr, "gc register", false)
	if code != 0 {
		t.Fatalf("registerCityWithSupervisor code = %d, want 0 (reload timeout is an async reconcile, city became ready)\nstdout: %s\nstderr: %s", code, stdout.String(), stderr.String())
	}
	if !waitCalled {
		t.Fatalf("readiness wait was not reached after reload timeout\nstderr: %s", stderr.String())
	}
}
