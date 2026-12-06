package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/supervisor"
)

// sharedTenantRefreshPolicy is the policy gc start passes when another
// registered city shares the supervisor and --allow-supervisor-restart is
// absent.
var sharedTenantRefreshPolicy = supervisorRefreshPolicy{
	Command:     "gc start",
	OtherCities: []string{"production (/srv/production)"},
}

// staleSystemdUnitFixture writes an installed unit that differs from what
// data renders and returns its path and the recorded systemctl calls of an
// active gascity-supervisor.service.
func staleSystemdUnitFixture(t *testing.T) (*supervisorServiceData, string, *[]string) {
	t.Helper()
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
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

	oldRun, oldActive := supervisorSystemctlRun, supervisorSystemctlActive
	calls := &[]string{}
	supervisorSystemctlRun = func(args ...string) error {
		*calls = append(*calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(service string) bool {
		if service != "gascity-supervisor.service" {
			return false
		}
		for _, call := range *calls {
			if call == "--user kill --kill-who=main --signal=SIGTERM "+service {
				return false
			}
		}
		return true
	}
	stubSupervisorRunningPreserveSignalReady(t, true)
	t.Cleanup(func() { supervisorSystemctlRun, supervisorSystemctlActive = oldRun, oldActive })
	return data, path, calls
}

// TestInstallSupervisorSystemdWithPolicySharedTenantSkipsWarmRefresh pins
// that a changed unit under an active supervisor serving another city is
// neither rewritten nor warm-refreshed without --allow-supervisor-restart.
func TestInstallSupervisorSystemdWithPolicySharedTenantSkipsWarmRefresh(t *testing.T) {
	data, path, calls := staleSystemdUnitFixture(t)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemdWithPolicy(sharedTenantRefreshPolicy, data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemdWithPolicy = %d, want 0; stderr=%q", code, stderr.String())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "old unit\n" {
		t.Fatalf("installed unit = %q (err %v), want it unchanged", got, err)
	}
	for _, call := range *calls {
		for _, verb := range []string{"daemon-reload", "enable", "kill", "reset-failed", "start", "restart"} {
			if strings.Contains(call, " "+verb+" ") || strings.HasSuffix(call, " "+verb) {
				t.Fatalf("systemctl calls = %v, want no %s for the shared supervisor", *calls, verb)
			}
		}
	}
	assertOneRefreshDeferredNotice(t, stdout.String()+stderr.String())
}

// TestInstallSupervisorSystemdWithPolicySoleCityWarmRefreshes pins that the
// gate leaves single-city hosts on today's warm refresh.
func TestInstallSupervisorSystemdWithPolicySoleCityWarmRefreshes(t *testing.T) {
	data, path, calls := staleSystemdUnitFixture(t)

	var stdout, stderr bytes.Buffer
	policy := supervisorRefreshPolicy{Command: "gc start"}
	if code := installSupervisorSystemdWithPolicy(policy, data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemdWithPolicy = %d, want 0; stderr=%q", code, stderr.String())
	}
	if got, err := os.ReadFile(path); err != nil || string(got) == "old unit\n" {
		t.Fatalf("installed unit = %q (err %v), want it rewritten", got, err)
	}
	joined := strings.Join(*calls, "\n")
	for _, want := range []string{
		"--user daemon-reload",
		"--user kill --kill-who=main --signal=SIGTERM gascity-supervisor.service",
		"--user start gascity-supervisor.service",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemctl calls = %v, want %q", *calls, want)
		}
	}
}

// TestInstallSupervisorLaunchdWithPolicySharedTenantSkipsReload pins the
// launchd twin: a changed plist under a live supervisor serving another
// city is neither rewritten nor unloaded, loaded or kickstarted.
func TestInstallSupervisorLaunchdWithPolicySharedTenantSkipsReload(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(t.TempDir(), "isolated-home")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	data := &supervisorServiceData{
		GCPath:       "/tmp/gc-same",
		LogPath:      filepath.Join(gcHome, "supervisor.log"),
		GCHome:       gcHome,
		LaunchdLabel: supervisorLaunchdLabel(),
		Path:         "/usr/local/bin:/usr/bin:/bin",
	}
	path := filepath.Join(homeDir, "Library", "LaunchAgents", supervisorLaunchdLabel()+".plist")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("old plist\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun, oldAlive := supervisorLaunchctlRun, supervisorAliveHook
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return 4242 }
	t.Cleanup(func() { supervisorLaunchctlRun, supervisorAliveHook = oldRun, oldAlive })

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchdWithPolicy(sharedTenantRefreshPolicy, data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchdWithPolicy = %d, want 0; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want no unload, load or kickstart", calls)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "old plist\n" {
		t.Fatalf("installed plist = %q (err %v), want it unchanged", got, err)
	}
	assertOneRefreshDeferredNotice(t, stdout.String()+stderr.String())
}

func assertOneRefreshDeferredNotice(t *testing.T, out string) {
	t.Helper()
	if n := strings.Count(out, "gc supervisor install"); n != 1 {
		t.Fatalf("output mentions 'gc supervisor install' %d times, want one out-of-date notice:\n%s", n, out)
	}
	for _, want := range []string{"out of date", "production (/srv/production)", "--allow-supervisor-restart"} {
		if !strings.Contains(out, want) {
			t.Fatalf("notice missing %q:\n%s", want, out)
		}
	}
}

// TestRegisterCityWithSupervisorPassesRefreshPolicy pins the policy each
// registering command hands to ensureSupervisorRunning: the other
// registered cities (never the target) and whether the operator allowed a
// shared-supervisor restart.
func TestRegisterCityWithSupervisorPassesRefreshPolicy(t *testing.T) {
	for _, tc := range []struct {
		command   string
		allowFlag bool
		wantAllow bool
	}{
		{command: "gc start", allowFlag: false, wantAllow: false},
		{command: "gc start", allowFlag: true, wantAllow: true},
		{command: "gc init", allowFlag: true, wantAllow: false},
	} {
		t.Run(tc.command+"/allow="+strconv.FormatBool(tc.allowFlag), func(t *testing.T) {
			t.Setenv("GC_HOME", t.TempDir())
			cityPath := filepath.Join(t.TempDir(), "bright-lights")
			if err := os.MkdirAll(cityPath, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n[session]\nstartup_timeout = \"20ms\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			otherPath := filepath.Join(t.TempDir(), "production")
			if err := os.MkdirAll(otherPath, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := supervisor.NewRegistry(supervisor.RegistryPath()).Register(otherPath, "production"); err != nil {
				t.Fatal(err)
			}

			withSupervisorTestHooks(t,
				func(_, _ io.Writer) int { return 0 },
				func(_, _ io.Writer) int { return 0 },
				func() int { return 4242 },
				func(string) (bool, string, bool) { return false, "", true },
				20*time.Millisecond, time.Millisecond,
			)
			var policies []supervisorRefreshPolicy
			ensureSupervisorRunningHook = func(p supervisorRefreshPolicy, _, _ io.Writer) int {
				policies = append(policies, p)
				return 0
			}
			oldAllow := allowSupervisorRestart
			allowSupervisorRestart = tc.allowFlag
			t.Cleanup(func() { allowSupervisorRestart = oldAllow })

			var stdout, stderr bytes.Buffer
			registerCityWithSupervisor(cityPath, &stdout, &stderr, tc.command, false)

			if len(policies) == 0 {
				t.Fatalf("ensureSupervisorRunningHook never called; stderr=%q", stderr.String())
			}
			p := policies[0]
			if p.Command != tc.command || p.AllowRestart != tc.wantAllow || p.TenantsErr != nil {
				t.Fatalf("policy = %+v, want Command=%q AllowRestart=%v and no registry error", p, tc.command, tc.wantAllow)
			}
			if len(p.OtherCities) != 1 || !strings.HasPrefix(p.OtherCities[0], "production (") {
				t.Fatalf("policy.OtherCities = %v, want only the production city", p.OtherCities)
			}
		})
	}
}
