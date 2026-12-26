package main

import (
	"bytes"
	"errors"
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
	Command:       "gc start",
	OtherCities:   []string{"production (/srv/production)"},
	FlagAvailable: true,
}

// killSwitchTenantRefreshPolicy is the policy gc start passes with
// --allow-supervisor-restart when the other registered city sets
// [daemon].auto_restart_on_drift = false.
var killSwitchTenantRefreshPolicy = supervisorRefreshPolicy{
	Command:           "gc start",
	OtherCities:       []string{"production (/srv/production)"},
	OtherKillSwitches: []string{"production (/srv/production)"},
	FlagAvailable:     true,
	AllowRestart:      true,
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
	assertNoSystemdRefreshCalls(t, *calls)
	assertOneRefreshDeferredNotice(t, stdout.String()+stderr.String())
}

// assertNoSystemdRefreshCalls fails the test when calls hold a systemctl
// verb a warm refresh of the shared supervisor issues.
func assertNoSystemdRefreshCalls(t *testing.T, calls []string) {
	t.Helper()
	for _, call := range calls {
		for _, verb := range []string{"daemon-reload", "enable", "kill", "reset-failed", "start", "restart"} {
			if strings.Contains(call, " "+verb+" ") || strings.HasSuffix(call, " "+verb) {
				t.Fatalf("systemctl calls = %v, want no %s for the shared supervisor", calls, verb)
			}
		}
	}
}

// TestInstallSupervisorSystemdWithPolicyAllowRestartStillWarmRefreshes pins
// that --allow-supervisor-restart lets a changed unit under a supervisor
// serving another city be rewritten and warm-refreshed as before.
func TestInstallSupervisorSystemdWithPolicyAllowRestartStillWarmRefreshes(t *testing.T) {
	data, path, calls := staleSystemdUnitFixture(t)

	policy := sharedTenantRefreshPolicy
	policy.AllowRestart = true
	var stdout, stderr bytes.Buffer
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
	if strings.Contains(stdout.String()+stderr.String(), "out of date") {
		t.Fatalf("allowed refresh printed the deferred notice:\n%s", stdout.String()+stderr.String())
	}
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

// TestPrintSupervisorRefreshDeferredOffersFlagOnlyWhereCarried pins that
// the out-of-date notice suggests --allow-supervisor-restart only for verbs
// that carry it: gc init and gc register get the explicit install alone.
func TestPrintSupervisorRefreshDeferredOffersFlagOnlyWhereCarried(t *testing.T) {
	for _, tc := range []struct {
		name     string
		policy   supervisorRefreshPolicy
		wantFlag bool
	}{
		{name: "gc start", policy: sharedTenantRefreshPolicy, wantFlag: true},
		{name: "gc init", policy: supervisorRefreshPolicy{Command: "gc init", OtherCities: []string{"production (/srv/production)"}}, wantFlag: false},
		{name: "gc register registry error", policy: supervisorRefreshPolicy{Command: "gc register", TenantsErr: os.ErrPermission}, wantFlag: false},
		// The flag cannot override these, so gc start does not offer it.
		{name: "gc start registry error", policy: supervisorRefreshPolicy{Command: "gc start", TenantsErr: os.ErrPermission, FlagAvailable: true}, wantFlag: false},
		{name: "gc start kill switch", policy: killSwitchTenantRefreshPolicy, wantFlag: false},
		{name: "gc start unreadable config", policy: supervisorRefreshPolicy{Command: "gc start", OtherCities: []string{"production (/srv/production)"}, OtherUnreadable: []string{"production (/srv/production): boom"}, FlagAvailable: true}, wantFlag: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			printSupervisorRefreshDeferred(&out, tc.policy, "unit", "/x/gascity-supervisor.service")
			if n := strings.Count(out.String(), "gc supervisor install"); n != 1 {
				t.Fatalf("notice mentions 'gc supervisor install' %d times, want 1:\n%s", n, out.String())
			}
			if got := strings.Contains(out.String(), "--allow-supervisor-restart"); got != tc.wantFlag {
				t.Fatalf("notice offers --allow-supervisor-restart = %v, want %v:\n%s", got, tc.wantFlag, out.String())
			}
		})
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
		wantFlag  bool
	}{
		{command: "gc start", allowFlag: false, wantAllow: false, wantFlag: true},
		{command: "gc start", allowFlag: true, wantAllow: true, wantFlag: true},
		{command: "gc init", allowFlag: true, wantAllow: false, wantFlag: false},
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
			if p.Command != tc.command || p.AllowRestart != tc.wantAllow || p.FlagAvailable != tc.wantFlag || p.TenantsErr != nil {
				t.Fatalf("policy = %+v, want Command=%q AllowRestart=%v FlagAvailable=%v and no registry error", p, tc.command, tc.wantAllow, tc.wantFlag)
			}
			if len(p.OtherCities) != 1 || !strings.HasPrefix(p.OtherCities[0], "production (") {
				t.Fatalf("policy.OtherCities = %v, want only the production city", p.OtherCities)
			}
		})
	}
}

// TestSupervisorRefreshPolicyBlocksRestart pins the refresh gate's
// decision, in the drift restart's precedence: other cities need
// --allow-supervisor-restart, and another city's kill switch, another
// city's unreadable config, or an unreadable registry refuse even with it.
func TestSupervisorRefreshPolicyBlocksRestart(t *testing.T) {
	const production = "production (/srv/production)"
	for _, tc := range []struct {
		name   string
		policy supervisorRefreshPolicy
		want   bool
	}{
		{name: "single-city host", policy: supervisorRefreshPolicy{Command: "gc start", FlagAvailable: true}},
		{name: "other city", policy: sharedTenantRefreshPolicy, want: true},
		{name: "other city with --allow-supervisor-restart", policy: supervisorRefreshPolicy{OtherCities: []string{production}, FlagAvailable: true, AllowRestart: true}},
		{name: "other city's kill switch with --allow-supervisor-restart", policy: killSwitchTenantRefreshPolicy, want: true},
		{name: "other city's unreadable config with --allow-supervisor-restart", policy: supervisorRefreshPolicy{OtherCities: []string{production}, OtherUnreadable: []string{production + ": boom"}, FlagAvailable: true, AllowRestart: true}, want: true},
		{name: "unreadable registry with --allow-supervisor-restart", policy: supervisorRefreshPolicy{TenantsErr: os.ErrPermission, FlagAvailable: true, AllowRestart: true}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.policy.blocksRestart(); got != tc.want {
				t.Fatalf("blocksRestart() = %v, want %v for %+v", got, tc.want, tc.policy)
			}
		})
	}
}

// TestNewSupervisorRefreshPolicyReadsOtherCitiesKillSwitches pins that the
// policy a registering command builds carries each other city's kill
// switch, read as the drift check reads it (beside a field the config
// loader rejects, too), and the cities whose city.toml cannot be read, so
// --allow-supervisor-restart does not refresh past them.
func TestNewSupervisorRefreshPolicyReadsOtherCitiesKillSwitches(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	register := func(name, cityToml string) string {
		dir := filepath.Join(t.TempDir(), name)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if cityToml != "" {
			writeCityToml(t, dir, cityToml)
		}
		if err := reg.Register(dir, name); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	target := register("bright-lights", "[workspace]\nname = \"bright-lights\"\n")
	register("production", killSwitchBesideRejectedFieldToml)
	register("staging", killSwitchWithSyntaxErrorToml)
	register("scratch", "")

	p := newSupervisorRefreshPolicy(target, "gc start", true, true)
	if p.TenantsErr != nil || len(p.OtherCities) != 3 {
		t.Fatalf("policy = %+v, want the 3 other cities and no registry error", p)
	}
	if len(p.OtherKillSwitches) != 1 || !strings.HasPrefix(p.OtherKillSwitches[0], "production (") {
		t.Fatalf("policy.OtherKillSwitches = %v, want only production", p.OtherKillSwitches)
	}
	if len(p.OtherUnreadable) != 1 || !strings.HasPrefix(p.OtherUnreadable[0], "staging (") || !strings.Contains(p.OtherUnreadable[0], "parsing") {
		t.Fatalf("policy.OtherUnreadable = %v, want only staging with its parse error", p.OtherUnreadable)
	}
	if !p.AllowRestart || !p.blocksRestart() {
		t.Fatalf("policy = %+v, blocksRestart = %v; want --allow-supervisor-restart counted and the refresh still blocked", p, p.blocksRestart())
	}
}

// TestInstallSupervisorServiceKeepsKillSwitchCityWithAllowRestart pins the
// gate through the platform dispatch every registering command reaches:
// with --allow-supervisor-restart, another city's kill switch still leaves
// a changed unit or plist, and the live supervisor, alone, and the notice
// names that city without offering the flag that cannot override it.
func TestInstallSupervisorServiceKeepsKillSwitchCityWithAllowRestart(t *testing.T) {
	t.Run("systemd", func(t *testing.T) {
		tmuxHome(t)
		stubRunningSupervisor(t, true, "", nil)
		code, stderr, calls, unchanged := systemdInstallWithPolicy(t, killSwitchTenantRefreshPolicy, "old unit\n", "", true)
		if code != 0 || !unchanged {
			t.Fatalf("code %d, unit unchanged %v; want the changed unit left alone; stderr=%q", code, unchanged, stderr)
		}
		assertNoSystemdRefreshCalls(t, calls)
		assertKillSwitchRefreshNotice(t, stderr)
	})
	t.Run("launchd", func(t *testing.T) {
		launchdHome(t)
		stubRunningSupervisor(t, true, "", nil)
		code, stderr, calls, unchanged := launchdInstallWithPolicy(t, killSwitchTenantRefreshPolicy, "")
		if code != 0 || len(calls) != 0 || !unchanged {
			t.Fatalf("code %d, launchctl calls %v, plist unchanged %v; want no unload, load or kickstart; stderr=%q", code, calls, unchanged, stderr)
		}
		assertKillSwitchRefreshNotice(t, stderr)
	})
}

// assertKillSwitchRefreshNotice checks that out holds one out-of-date
// notice naming production's kill switch, without offering
// --allow-supervisor-restart.
func assertKillSwitchRefreshNotice(t *testing.T, out string) {
	t.Helper()
	if n := strings.Count(out, "gc supervisor install"); n != 1 {
		t.Fatalf("output mentions 'gc supervisor install' %d times, want one out-of-date notice:\n%s", n, out)
	}
	for _, want := range []string{"out of date", "auto_restart_on_drift = false", "production (/srv/production)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("notice missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--allow-supervisor-restart") {
		t.Fatalf("notice offers --allow-supervisor-restart, which cannot override a kill switch:\n%s", out)
	}
}

// TestPrintSupervisorRefreshDeferredNamesWhyTheRestartIsRefused pins that
// the out-of-date notice names what refuses the restart: the cities whose
// kill switch forbids it, the cities whose config cannot be read and why,
// the registry error, or the other cities the restart would cycle.
func TestPrintSupervisorRefreshDeferredNamesWhyTheRestartIsRefused(t *testing.T) {
	const staging = "staging (/srv/staging): parsing /srv/staging/city.toml: toml: line 7: unexpected EOF"
	for _, tc := range []struct {
		name   string
		policy supervisorRefreshPolicy
		want   []string
	}{
		{name: "kill switch", policy: killSwitchTenantRefreshPolicy, want: []string{"auto_restart_on_drift = false", "  - production (/srv/production)\n"}},
		{name: "unreadable config", policy: supervisorRefreshPolicy{Command: "gc start", OtherCities: []string{"staging (/srv/staging)"}, OtherUnreadable: []string{staging}}, want: []string{"cannot be read", "  - " + staging + "\n"}},
		{name: "registry error", policy: supervisorRefreshPolicy{Command: "gc start", TenantsErr: errors.New("registry boom")}, want: []string{"unknown (registry boom)"}},
		{name: "other cities", policy: sharedTenantRefreshPolicy, want: []string{"also serves 1 other registered city", "  - production (/srv/production)\n"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			printSupervisorRefreshDeferred(&out, tc.policy, "unit", "/x/gascity-supervisor.service")
			for _, want := range append([]string{"gc start: the supervisor service unit /x/gascity-supervisor.service is out of date"}, tc.want...) {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("notice missing %q:\n%s", want, out.String())
				}
			}
		})
	}
}
