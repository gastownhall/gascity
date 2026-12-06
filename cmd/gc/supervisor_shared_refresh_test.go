package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/supervisor"
)

func TestSupervisorRefreshPolicyBlocksSharedRefresh(t *testing.T) {
	otherCity := supervisor.CityEntry{Path: "/data/cities/production", Name: "production"}
	tests := []struct {
		name    string
		policy  supervisorRefreshPolicy
		blocked bool
	}{
		{
			name:    "zero policy authorizes nothing extra but blocks nothing",
			policy:  supervisorRefreshPolicy{},
			blocked: false,
		},
		{
			name: "other registered cities block",
			policy: supervisorRefreshPolicy{
				OtherCities: []supervisor.CityEntry{otherCity},
			},
			blocked: true,
		},
		{
			name: "other registered cities with operator authorization do not block",
			policy: supervisorRefreshPolicy{
				OtherCities:  []supervisor.CityEntry{otherCity},
				AllowRestart: true,
			},
			blocked: false,
		},
		{
			name: "unreadable registry blocks (fail closed)",
			policy: supervisorRefreshPolicy{
				TenantsErr: errors.New("registry unreadable"),
			},
			blocked: true,
		},
		{
			name: "unreadable registry with operator authorization does not block",
			policy: supervisorRefreshPolicy{
				TenantsErr:   errors.New("registry unreadable"),
				AllowRestart: true,
			},
			blocked: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.policy.blocksSharedRefresh(); got != tt.blocked {
				t.Fatalf("blocksSharedRefresh() = %v, want %v", got, tt.blocked)
			}
		})
	}
}

// TestInstallSupervisorSystemdWithPolicyOtherCitiesKeepsUnit pins AC-5's
// systemd gate: when the installed unit differs from the rendered one, the
// supervisor is active, and another registered city rides that supervisor,
// the install path must leave the file untouched, issue no systemctl
// mutations for the unit, print exactly one out-of-date notice naming the
// city and 'gc supervisor install', and return 0 so registration continues
// through the graceful reload.
func TestInstallSupervisorSystemdWithPolicyOtherCitiesKeepsUnit(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	oldActive := supervisorSystemctlActive
	supervisorSystemctlActive = func(string) bool { return true }
	stubSupervisorSystemctlUserAvailable(t, true)
	// Ready, so a warm refresh would be allowed to proceed if the gate
	// failed to fire: the test then fails on the recorded systemctl calls
	// and the rewritten unit, not on an unrelated refusal.
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	policy := supervisorRefreshPolicy{
		Command:     "gc start",
		OtherCities: []supervisor.CityEntry{{Path: "/data/cities/production", Name: "production"}},
	}
	var stdout, stderr bytes.Buffer
	code := installSupervisorSystemdWithPolicy(data, &stdout, &stderr, policy)
	if code != 0 {
		t.Fatalf("installSupervisorSystemdWithPolicy code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("systemctl calls = %v, want none while other cities ride the supervisor", calls)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "old unit\n" {
		t.Fatalf("unit file rewritten to:\n%s\nwant left unchanged at 'old unit'", got)
	}
	for _, want := range []string{"production", "gc supervisor install"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("notice missing %q:\n%s", want, stderr.String())
		}
	}
	if n := strings.Count(stderr.String(), "out of date"); n != 1 {
		t.Errorf("notice printed %d times, want exactly 1:\n%s", n, stderr.String())
	}
}

// TestInstallSupervisorSystemdWithPolicyAllowRestartStillWarmRefreshes pins
// the flag's effect at the unit level: with other registered cities but the
// operator's --allow-supervisor-restart, the unit is rewritten and
// warm-refreshed as today.
func TestInstallSupervisorSystemdWithPolicyAllowRestartStillWarmRefreshes(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	oldActive := supervisorSystemctlActive
	supervisorSystemctlActive = func(service string) bool {
		if service != "gascity-supervisor.service" {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+service {
				return false
			}
		}
		return true
	}
	stubSupervisorSystemctlUserAvailable(t, true)
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	policy := supervisorRefreshPolicy{
		Command:      "gc start",
		OtherCities:  []supervisor.CityEntry{{Path: "/data/cities/production", Name: "production"}},
		AllowRestart: true,
	}
	var stdout, stderr bytes.Buffer
	code := installSupervisorSystemdWithPolicy(data, &stdout, &stderr, policy)
	if code != 0 {
		t.Fatalf("installSupervisorSystemdWithPolicy code = %d, want 0; stderr=%q", code, stderr.String())
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user daemon-reload",
		"--user kill --kill-who=main --signal=SIGTERM gascity-supervisor.service",
		"--user start gascity-supervisor.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("systemctl calls = %v, want %q", calls, want)
		}
	}
}

// TestInstallSupervisorLaunchdWithPolicyOtherCitiesKeepsPlist is the
// launchd twin of the systemd gate: a differing plist, a live supervisor,
// and another registered city mean no launchctl mutation, no rewrite, one
// notice, and exit 0.
func TestInstallSupervisorLaunchdWithPolicyOtherCitiesKeepsPlist(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	currentBinary := filepath.Join(homeDir, "bin", "gc")
	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	plistPath := supervisorLaunchdPlistPath()
	original := supervisorInstallGuardLaunchdPlist(currentBinary + "-older")
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, original, 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	oldAlive := supervisorAliveHook
	supervisorAliveHook = func() int { return 4242 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	policy := supervisorRefreshPolicy{
		Command:     "gc start",
		OtherCities: []supervisor.CityEntry{{Path: "/data/cities/production", Name: "production"}},
	}
	var stdout, stderr bytes.Buffer
	code := installSupervisorLaunchdWithPolicy(data, &stdout, &stderr, policy)
	if code != 0 {
		t.Fatalf("installSupervisorLaunchdWithPolicy code = %d, want 0; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none while other cities ride the supervisor", calls)
	}
	got, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("plist rewritten, want left unchanged")
	}
	for _, want := range []string{"production", "gc supervisor install"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("notice missing %q:\n%s", want, stderr.String())
		}
	}
	if n := strings.Count(stderr.String(), "out of date"); n != 1 {
		t.Errorf("notice printed %d times, want exactly 1:\n%s", n, stderr.String())
	}
}

// TestRegisterCityWithSupervisorThreadsRefreshPolicy pins the policy the
// registration path hands to ensureSupervisorRunning: other registered
// cities (excluding the city being registered) are listed, and
// --allow-supervisor-restart authorizes a shared refresh only on the
// gc start entry point (gc restart registers through it; gc init and
// gc register never authorize one).
func TestRegisterCityWithSupervisorThreadsRefreshPolicy(t *testing.T) {
	cases := []struct {
		name         string
		commandName  string
		allowFlag    bool
		wantAllow    bool
		wantOtherLen int
	}{
		{name: "gc start without flag", commandName: "gc start", allowFlag: false, wantAllow: false, wantOtherLen: 1},
		{name: "gc start with flag", commandName: "gc start", allowFlag: true, wantAllow: true, wantOtherLen: 1},
		{name: "gc init never authorizes", commandName: "gc init", allowFlag: true, wantAllow: false, wantOtherLen: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_HOME", t.TempDir())

			cityA := filepath.Join(t.TempDir(), "production")
			if err := os.MkdirAll(cityA, 0o755); err != nil {
				t.Fatal(err)
			}
			writeCityToml(t, cityA, "[workspace]\nname = \"production\"\n")
			if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(cityA, "production"); err != nil {
				t.Fatalf("registering production city: %v", err)
			}

			cityB := filepath.Join(t.TempDir(), "bright-lights")
			if err := os.MkdirAll(cityB, 0o755); err != nil {
				t.Fatal(err)
			}
			writeCityToml(t, cityB, "[workspace]\nname = \"bright-lights\"\n")

			oldAllow := allowSupervisorRestartMode
			allowSupervisorRestartMode = tc.allowFlag
			t.Cleanup(func() { allowSupervisorRestartMode = oldAllow })

			oldEnsure := ensureSupervisorRunningHook
			var got supervisorRefreshPolicy
			ensureSupervisorRunningHook = func(_, _ io.Writer, policy supervisorRefreshPolicy) int {
				got = policy
				return 0
			}
			oldReload := reloadSupervisorHook
			reloadSupervisorHook = func(_, _ io.Writer) int { return 0 }
			// No live supervisor: registration skips the wait-for-city
			// leg and returns success once the (stubbed) reload lands.
			oldAlive := supervisorAliveHook
			supervisorAliveHook = func() int { return 0 }
			oldRunning := supervisorCityRunningHook
			supervisorCityRunningHook = func(string) (bool, string, bool) { return false, "", true }
			// Run the real registration path: TestMain's
			// registerCityWithSupervisorTestHook intercepts these command
			// names before the policy is threaded.
			oldRegisterHook := registerCityWithSupervisorTestHook
			registerCityWithSupervisorTestHook = nil
			t.Cleanup(func() {
				ensureSupervisorRunningHook = oldEnsure
				reloadSupervisorHook = oldReload
				supervisorAliveHook = oldAlive
				supervisorCityRunningHook = oldRunning
				registerCityWithSupervisorTestHook = oldRegisterHook
			})

			var stdout, stderr bytes.Buffer
			if code := registerCityWithSupervisor(cityB, &stdout, &stderr, tc.commandName, false); code != 0 {
				t.Fatalf("registerCityWithSupervisor code = %d, want 0; stderr=%q", code, stderr.String())
			}
			if got.Command != tc.commandName {
				t.Errorf("policy.Command = %q, want %q", got.Command, tc.commandName)
			}
			if got.AllowRestart != tc.wantAllow {
				t.Errorf("policy.AllowRestart = %v, want %v", got.AllowRestart, tc.wantAllow)
			}
			if got.TenantsErr != nil {
				t.Errorf("policy.TenantsErr = %v, want nil", got.TenantsErr)
			}
			if len(got.OtherCities) != tc.wantOtherLen {
				t.Fatalf("policy.OtherCities = %+v, want %d entries (production only; the city being registered is excluded)", got.OtherCities, tc.wantOtherLen)
			}
			if len(got.OtherCities) == 1 && got.OtherCities[0].EffectiveName() != "production" {
				t.Errorf("policy.OtherCities = %+v, want production", got.OtherCities)
			}
		})
	}
}

// TestInstallSupervisorSystemdWithPolicyNoOtherCitiesStillWarmRefreshes pins
// AC-6: with no other registered cities, the policy path rewrites an
// out-of-date unit and warm-refreshes the supervisor exactly as it did
// before the shared-refresh gate — the gate only ever protects other
// cities.
func TestInstallSupervisorSystemdWithPolicyNoOtherCitiesStillWarmRefreshes(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))

	data := &supervisorServiceData{
		GCPath:        "/tmp/gc-new",
		LogPath:       "/tmp/gc-home/supervisor.log",
		GCHome:        "/tmp/gc-home",
		XDGRuntimeDir: "/tmp/gc-run",
		Path:          "/usr/local/bin:/usr/bin:/bin",
	}
	path := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old unit\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorSystemctlRun
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	oldActive := supervisorSystemctlActive
	supervisorSystemctlActive = func(service string) bool {
		if service != "gascity-supervisor.service" {
			return false
		}
		for _, call := range calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+service {
				return false
			}
		}
		return true
	}
	stubSupervisorSystemctlUserAvailable(t, true)
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
	})

	// B is the only city: no other registered cities, no operator flag.
	policy := supervisorRefreshPolicy{Command: "gc start"}
	var stdout, stderr bytes.Buffer
	code := installSupervisorSystemdWithPolicy(data, &stdout, &stderr, policy)
	if code != 0 {
		t.Fatalf("installSupervisorSystemdWithPolicy code = %d, want 0; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) == "old unit\n" {
		t.Fatalf("unit left unchanged on a single-city host; want rewritten")
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"--user daemon-reload",
		"--user kill --kill-who=main --signal=SIGTERM gascity-supervisor.service",
		"--user start gascity-supervisor.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("systemctl calls = %v, want %q", calls, want)
		}
	}
}
