package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

// TestInstallSupervisorLaunchdCarriesOperatorEnv covers issue #6120: a plist
// an operator edited (here: a hand-added GC_BEADS=file, which no env source
// supplies) must keep that entry when installSupervisorLaunchd regenerates
// the plist because other content changed.
func TestInstallSupervisorLaunchdCarriesOperatorEnv(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	rendered, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatalf("rendering plist: %v", err)
	}
	const envOpen = "<key>EnvironmentVariables</key>\n    <dict>"
	if !strings.Contains(rendered, envOpen) {
		t.Fatalf("rendered plist lacks EnvironmentVariables dict:\n%s", rendered)
	}
	edited := strings.Replace(rendered, envOpen,
		envOpen+"\n        <key>GC_BEADS</key>\n        <string>file</string>", 1)
	if v, ok := launchdPlistEnvValue([]byte(edited), "GC_BEADS"); !ok || v != "file" {
		t.Fatalf("fixture plist GC_BEADS = %q,%v; want file,true", v, ok)
	}
	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	supervisorLaunchctlRun = func(...string) error { return nil }
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", plistPath, err)
	}
	if v, ok := launchdPlistEnvValue(got, "GC_BEADS"); !ok || v != "file" {
		t.Fatalf("reinstalled plist dropped operator env GC_BEADS=file (got %q,%v):\n%s", v, ok, got)
	}
	for _, key := range []string{"GC_HOME", "PATH"} {
		if _, ok := launchdPlistEnvValue(got, key); !ok {
			t.Fatalf("reinstalled plist lost template key %s:\n%s", key, got)
		}
	}
}

// TestInstallSupervisorLaunchdWarnsOnDroppedManagedEnv covers the managed-key
// half of the carry: an allowlisted key the env sources no longer supply
// (GC_DOLT_PASSWORD, absent from every source here) is dropped from the
// regenerated plist, and stderr names the key — never its value — together
// with the secrets.env path as the remedy.
func TestInstallSupervisorLaunchdWarnsOnDroppedManagedEnv(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	rendered, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatalf("rendering plist: %v", err)
	}
	const envOpen = "<key>EnvironmentVariables</key>\n    <dict>"
	const droppedValue = "old-dolt-password-value"
	edited := strings.Replace(rendered, envOpen,
		envOpen+"\n        <key>GC_DOLT_PASSWORD</key>\n        <string>"+droppedValue+"</string>", 1)
	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	supervisorLaunchctlRun = func(...string) error { return nil }
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", plistPath, err)
	}
	if _, ok := launchdPlistEnvValue(got, "GC_DOLT_PASSWORD"); ok {
		t.Fatalf("reinstalled plist kept managed key GC_DOLT_PASSWORD that no source supplies:\n%s", got)
	}
	if !strings.Contains(stderr.String(), "GC_DOLT_PASSWORD") {
		t.Fatalf("stderr = %q, want it to name the dropped key", stderr.String())
	}
	if strings.Contains(stderr.String(), droppedValue) || strings.Contains(stdout.String(), droppedValue) {
		t.Fatalf("dropped key's value leaked to output; stderr=%q stdout=%q", stderr.String(), stdout.String())
	}
	if want := supervisorSecretsEnvFilePath(); !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr = %q, want the secrets.env remedy %q", stderr.String(), want)
	}
}

// TestInstallSupervisorLaunchdCarriedEnvUnchangedSkipsLaunchctl covers the
// idempotence the carry buys: when the installed plist is exactly the merged
// render (here: the plain render plus the carried GC_BEADS=file) and a
// supervisor is alive, installSupervisorLaunchd rewrites nothing and runs no
// launchctl command — the bug shape of issue #6120 was a rewrite plus a
// restart of a healthy supervisor.
func TestInstallSupervisorLaunchdCarriedEnvUnchangedSkipsLaunchctl(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	carried := *data
	carried.ExtraEnv = []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "file"}}
	wantContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &carried)
	if err != nil {
		t.Fatalf("rendering carried plist: %v", err)
	}
	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, []byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return 4242 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none for unchanged running service", calls)
	}
	got, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", plistPath, err)
	}
	if !bytes.Equal(got, []byte(wantContent)) {
		t.Fatalf("plist was rewritten despite identical merged content:\n got: %q\nwant: %q", got, wantContent)
	}
	if !strings.Contains(stdout.String(), "Installed launchd service: "+plistPath) {
		t.Fatalf("stdout = %q, want install confirmation for %s", stdout.String(), plistPath)
	}
}

// TestInstallSupervisorLaunchdRefusesUnparseableExistingPlist covers the
// refuse half of the carry: a plist whose EnvironmentVariables gc cannot
// read (here a binary bplist00 file) is never silently overwritten.
// Without --force the install fails, the file stays byte-identical, no
// launchctl command runs, and stderr names the path and a remedy. With
// --force it is overwritten with a warning that the existing environment
// was not kept.
func TestInstallSupervisorLaunchdRefusesUnparseableExistingPlist(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)

	bplist := append([]byte("bplist00"), 0, 1, 2, 3, 0xff)
	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, bplist, 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	var calls []string
	supervisorLaunchctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)

	setSupervisorInstallForceForTest(t, false)
	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorLaunchd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", plistPath, err)
	}
	if !bytes.Equal(got, bplist) {
		t.Fatalf("refused install rewrote the unparseable plist:\n got: %q\nwant: %q", got, bplist)
	}
	if len(calls) != 0 {
		t.Fatalf("launchctl calls = %v, want none when the existing plist is refused", calls)
	}
	for _, want := range []string{plistPath, "plutil -convert xml1", "--force"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to name %q", stderr.String(), want)
		}
	}

	setSupervisorInstallForceForTest(t, true)
	calls = nil
	stderr.Reset()
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd --force code = %d; stderr=%q", code, stderr.String())
	}
	got, err = os.ReadFile(plistPath)
	if err != nil {
		t.Fatalf("ReadFile(%q) after --force: %v", plistPath, err)
	}
	if _, err := launchdPlistEnvironment(got); err != nil {
		t.Fatalf("forced install did not write a readable plist: %v", err)
	}
	if !strings.Contains(stderr.String(), "without keeping") {
		t.Fatalf("stderr = %q, want the not-kept warning", stderr.String())
	}
	if len(calls) == 0 {
		t.Fatalf("launchctl calls = %v, want the reload after a forced install", calls)
	}
}

// stubSystemdForInstallTest records systemctl calls and reports the unit
// inactive with lingering already enabled, so systemd install tests run
// hermetically.
func stubSystemdForInstallTest(t *testing.T) *[]string {
	t.Helper()
	oldRun, oldActive, oldLinger := supervisorSystemctlRun, supervisorSystemctlActive, supervisorLingerEnabled
	var calls []string
	supervisorSystemctlRun = func(args ...string) error {
		calls = append(calls, strings.Join(args, " "))
		return nil
	}
	supervisorSystemctlActive = func(string) bool { return false }
	supervisorLingerEnabled = func(string) bool { return true }
	t.Cleanup(func() {
		supervisorSystemctlRun = oldRun
		supervisorSystemctlActive = oldActive
		supervisorLingerEnabled = oldLinger
	})
	return &calls
}

// TestInstallSupervisorSystemdCarriesOperatorEnvironmentLine covers the
// systemd half of issue #6120: a hand-added bare Environment=GC_BEADS=file
// line survives unit regeneration, re-rendered in gc's quoted form.
func TestInstallSupervisorSystemdCarriesOperatorEnvironmentLine(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatalf("rendering unit: %v", err)
	}
	const anchor = "Environment=GC_SUPERVISOR_PRESERVE_SESSIONS_ON_SIGNAL=\"1\""
	if !strings.Contains(rendered, anchor) {
		t.Fatalf("rendered unit lacks %s:\n%s", anchor, rendered)
	}
	handEdited := strings.Replace(rendered, anchor, anchor+"\nEnvironment=GC_BEADS=file", 1)
	unitPath := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte(handEdited), 0o644); err != nil {
		t.Fatal(err)
	}

	calls := stubSystemdForInstallTest(t)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorSystemd code = %d; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", unitPath, err)
	}
	if !strings.Contains(string(got), "Environment=GC_BEADS=\"file\"") {
		t.Fatalf("regenerated unit dropped the operator environment line:\n%s", got)
	}
	if len(*calls) == 0 {
		t.Fatalf("systemctl calls = %v, want the install to load and start the unit", *calls)
	}
}

// TestInstallSupervisorSystemdRefusesUnparseableExistingUnit covers the
// systemd refuse path: a unit whose Environment= lines gc cannot parse (an
// unbalanced quote) is refused without --force, untouched, with no systemctl
// call for the install, and stderr naming the path and --force.
func TestInstallSupervisorSystemdRefusesUnparseableExistingUnit(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("systemd path only applies on linux")
	}
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	rendered, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatalf("rendering unit: %v", err)
	}
	handEdited := rendered + "Environment=\"GC_BEADS=file\n"
	unitPath := supervisorSystemdServicePath()
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(unitPath, []byte(handEdited), 0o644); err != nil {
		t.Fatal(err)
	}

	calls := stubSystemdForInstallTest(t)

	var stdout, stderr bytes.Buffer
	if code := installSupervisorSystemd(data, &stdout, &stderr); code != 1 {
		t.Fatalf("installSupervisorSystemd code = %d, want 1; stderr=%q", code, stderr.String())
	}
	got, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatalf("ReadFile(%q): %v", unitPath, err)
	}
	if !bytes.Equal(got, []byte(handEdited)) {
		t.Fatalf("refused install rewrote the unparseable unit:\n got: %q\nwant: %q", got, handEdited)
	}
	if len(*calls) != 0 {
		t.Fatalf("systemctl calls = %v, want none when the existing unit is refused", *calls)
	}
	for _, want := range []string{unitPath, "--force"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to name %q", stderr.String(), want)
		}
	}
}

func TestSystemdUnitEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name    string
		unit    string
		want    map[string]string
		wantErr bool
	}{
		{name: "gc quoted form", unit: "[Service]\nEnvironment=GC_HOME=\"/home/u/.gc\"\n", want: map[string]string{"GC_HOME": "/home/u/.gc"}},
		{name: "bare assignment", unit: "[Service]\nEnvironment=GC_BEADS=file\n", want: map[string]string{"GC_BEADS": "file"}},
		{name: "several assignments on one line", unit: "[Service]\nEnvironment=\"A=1\" B=2 C=three\n", want: map[string]string{"A": "1", "B": "2", "C": "three"}},
		{name: "single-quoted assignment", unit: "[Service]\nEnvironment='MSG=hello world'\n", want: map[string]string{"MSG": "hello world"}},
		{name: "spaces inside a double-quoted value", unit: "[Service]\nEnvironment=\"MSG=hello world\"\n", want: map[string]string{"MSG": "hello world"}},
		{name: "last assignment wins", unit: "[Service]\nEnvironment=A=1\nEnvironment=A=2\n", want: map[string]string{"A": "2"}},
		{name: "specifier kept verbatim", unit: "[Service]\nEnvironment=XDG_DATA_HOME=%h/state\n", want: map[string]string{"XDG_DATA_HOME": "%h/state"}},
		{name: "equals sign inside value", unit: "[Service]\nEnvironment=URL=http://x?a=b\n", want: map[string]string{"URL": "http://x?a=b"}},
		{name: "empty value", unit: "[Service]\nEnvironment=FOO=\n", want: map[string]string{"FOO": ""}},
		{name: "escaped quote inside value", unit: "[Service]\nEnvironment=\"A=say \\\"hi\\\"\"\n", want: map[string]string{"A": "say \"hi\""}},
		{name: "backslash before a plain character stays", unit: "[Service]\nEnvironment=\"A=C:\\path\"\n", want: map[string]string{"A": "C:\\path"}},
		{name: "other lines ignored", unit: "[Unit]\nDescription=x\n\n[Service]\nExecStart=/usr/local/bin/gc supervisor run\n", want: map[string]string{}},
		{name: "unbalanced double quote", unit: "[Service]\nEnvironment=\"A=1\n", wantErr: true},
		{name: "unbalanced single quote", unit: "[Service]\nEnvironment='A=1\n", wantErr: true},
		{name: "word without an assignment", unit: "[Service]\nEnvironment=JUST_A_WORD\n", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := systemdUnitEnvironment([]byte(tc.unit))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("systemdUnitEnvironment(%q) = %v, want an error", tc.unit, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("systemdUnitEnvironment(%q): %v", tc.unit, err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("systemdUnitEnvironment(%q) = %v, want %v", tc.unit, got, tc.want)
			}
			for key, want := range tc.want {
				if got[key] != want {
					t.Fatalf("systemdUnitEnvironment(%q)[%q] = %q, want %q", tc.unit, key, got[key], want)
				}
			}
		})
	}
}

// newRegisterCarryTestCity creates a minimal city directory that survives
// registerCityWithSupervisorNamed's pre-registration checks.
func newRegisterCarryTestCity(t *testing.T) string {
	t.Helper()
	cityPath := filepath.Join(t.TempDir(), "bright-lights")
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"bright-lights\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityPath
}

// stubRegisterSupervisorHooks points registerCityWithSupervisorNamed's
// lifecycle hooks at counters and no-op stubs, so a test observes which of
// ensure (install/restart) and reload (graceful socket reload) it picks
// without a real supervisor.
func stubRegisterSupervisorHooks(t *testing.T) (ensureCalls, reloadCalls *int) {
	t.Helper()
	ensure, reload := 0, 0
	oldEnsure, oldReload, oldAlive, oldRunning, oldWait, oldHook :=
		ensureSupervisorRunningHook, reloadSupervisorHook, supervisorAliveHook,
		supervisorCityRunningHook, waitForSupervisorCityHook, registerCityWithSupervisorTestHook
	ensureSupervisorRunningHook = func(_, _ io.Writer) int { ensure++; return 0 }
	reloadSupervisorHook = func(_, _ io.Writer) int { reload++; return 0 }
	supervisorAliveHook = func() int { return 4242 }
	supervisorCityRunningHook = func(string) (bool, string, bool) { return false, "", true }
	waitForSupervisorCityHook = func(_ string, _ bool, _ time.Duration, _ io.Writer) error { return nil }
	registerCityWithSupervisorTestHook = nil
	t.Cleanup(func() {
		ensureSupervisorRunningHook = oldEnsure
		reloadSupervisorHook = oldReload
		supervisorAliveHook = oldAlive
		supervisorCityRunningHook = oldRunning
		waitForSupervisorCityHook = oldWait
		registerCityWithSupervisorTestHook = oldHook
	})
	return &ensure, &reload
}

// TestRegisterCityWithSupervisorReloadsLiveSupervisorWithoutServiceRefresh
// covers the register half of issue #6120: with a supervisor answering on
// its socket, gc register and gc init hand it the new registration through
// the graceful socket reload; they never call ensureSupervisorRunning, which
// reinstalls and restarts the service file.
func TestRegisterCityWithSupervisorReloadsLiveSupervisorWithoutServiceRefresh(t *testing.T) {
	for _, commandName := range []string{"gc register", "gc init"} {
		t.Run(commandName, func(t *testing.T) {
			t.Setenv("GC_HOME", t.TempDir())
			cityPath := newRegisterCarryTestCity(t)
			ensureCalls, reloadCalls := stubRegisterSupervisorHooks(t)

			var stdout, stderr bytes.Buffer
			if code := registerCityWithSupervisorNamed(cityPath, "", &stdout, &stderr, commandName, false); code != 0 {
				t.Fatalf("registerCityWithSupervisorNamed code = %d, want 0: %s", code, stderr.String())
			}
			if *ensureCalls != 0 {
				t.Fatalf("ensureSupervisorRunning called %d times, want 0: %s must not reinstall a live supervisor", *ensureCalls, commandName)
			}
			if *reloadCalls != 1 {
				t.Fatalf("reloadSupervisor called %d times, want exactly 1", *reloadCalls)
			}
		})
	}
}

// TestRegisterCityWithSupervisorStartStillRefreshesService guards the
// always-regenerate contract gc start keeps: it still calls
// ensureSupervisorRunning exactly once even when the supervisor is alive, so
// upgrades pick up service template changes. This passes at the branch base
// and must keep passing.
func TestRegisterCityWithSupervisorStartStillRefreshesService(t *testing.T) {
	t.Setenv("GC_HOME", t.TempDir())
	cityPath := newRegisterCarryTestCity(t)
	ensureCalls, reloadCalls := stubRegisterSupervisorHooks(t)

	var stdout, stderr bytes.Buffer
	if code := registerCityWithSupervisorNamed(cityPath, "", &stdout, &stderr, "gc start", false); code != 0 {
		t.Fatalf("registerCityWithSupervisorNamed code = %d, want 0: %s", code, stderr.String())
	}
	if *ensureCalls != 1 {
		t.Fatalf("ensureSupervisorRunning called %d times, want exactly 1 (gc start keeps always-regenerate)", *ensureCalls)
	}
	if *reloadCalls != 1 {
		t.Fatalf("reloadSupervisor called %d times, want exactly 1", *reloadCalls)
	}
}

// TestInstallSupervisorLaunchdReportsRewriteKeyNamesOnly covers the report
// half of the carry: a regeneration that changes the environment prints, on
// stderr, one header saying the existing service is being updated and
// restarted plus one line per class of change — and every line carries key
// names only, never values, so secrets stay out of the transcript.
func TestInstallSupervisorLaunchdReportsRewriteKeyNamesOnly(t *testing.T) {
	homeDir := t.TempDir()
	gcHome := filepath.Join(homeDir, ".gc")
	currentBinary := filepath.Join(homeDir, "bin", "gc")
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", gcHome)
	setSupervisorInstallForceForTest(t, false)

	data := supervisorInstallGuardServiceData(gcHome, currentBinary)
	data.ExtraEnv = []supervisorServiceEnvVar{
		{Name: "LANG", Value: "new-lang-source-value"},
		{Name: "T3_HOME", Value: "t3-home-source-value"},
	}
	installedData := *data
	installedData.ExtraEnv = []supervisorServiceEnvVar{{Name: "LANG", Value: "old-lang-installed-value"}}
	installedContent, err := renderSupervisorTemplate(supervisorLaunchdTemplate, &installedData)
	if err != nil {
		t.Fatalf("rendering installed plist: %v", err)
	}
	const envOpen = "<key>EnvironmentVariables</key>\n    <dict>"
	spliced := strings.Replace(installedContent, envOpen,
		envOpen+
			"\n        <key>GC_BEADS</key>\n        <string>carried-secret-value-1</string>"+
			"\n        <key>GC_DOLT_PASSWORD</key>\n        <string>old-managed-secret-value</string>", 1)
	plistPath := supervisorLaunchdPlistPath()
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plistPath, []byte(spliced), 0o644); err != nil {
		t.Fatal(err)
	}

	oldRun := supervisorLaunchctlRun
	oldAlive := supervisorAliveHook
	supervisorLaunchctlRun = func(...string) error { return nil }
	supervisorAliveHook = func() int { return 0 }
	t.Cleanup(func() {
		supervisorLaunchctlRun = oldRun
		supervisorAliveHook = oldAlive
	})

	var stdout, stderr bytes.Buffer
	if code := installSupervisorLaunchd(data, &stdout, &stderr); code != 0 {
		t.Fatalf("installSupervisorLaunchd code = %d; stderr=%q", code, stderr.String())
	}
	for _, want := range []string{
		"updating existing launchd service",
		"restarting the supervisor",
		"env added: T3_HOME",
		"env changed: LANG",
		"env kept from the existing file (not managed by gc): GC_BEADS",
		"env removed (managed by gc, no source supplies it): GC_DOLT_PASSWORD",
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
	if want := supervisorSecretsEnvFilePath(); !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr = %q, want the secrets.env remedy %q", stderr.String(), want)
	}
	for _, secret := range []string{
		"old-lang-installed-value", "new-lang-source-value", "t3-home-source-value",
		"carried-secret-value-1", "old-managed-secret-value",
	} {
		if strings.Contains(stderr.String(), secret) || strings.Contains(stdout.String(), secret) {
			t.Fatalf("env value %q leaked to output; stderr=%q stdout=%q", secret, stderr.String(), stdout.String())
		}
	}
}

func TestSupervisorServiceEnvCarry(t *testing.T) {
	for _, tc := range []struct {
		name       string
		dataEnv    []supervisorServiceEnvVar
		rendered   map[string]string
		installed  map[string]string
		wantEnv    []supervisorServiceEnvVar
		wantReport supervisorEnvCarryReport
	}{
		{
			name:       "source value wins over the installed value",
			dataEnv:    []supervisorServiceEnvVar{{Name: "LANG", Value: "c-new"}},
			rendered:   map[string]string{"GC_HOME": "h", "PATH": "p", "LANG": "c-new"},
			installed:  map[string]string{"GC_HOME": "h", "PATH": "p", "LANG": "c-old"},
			wantEnv:    []supervisorServiceEnvVar{{Name: "LANG", Value: "c-new"}},
			wantReport: supervisorEnvCarryReport{Changed: []string{"LANG"}},
		},
		{
			name:       "operator key carried",
			rendered:   map[string]string{"GC_HOME": "h", "PATH": "p"},
			installed:  map[string]string{"GC_HOME": "h", "PATH": "p", "GC_BEADS": "file"},
			wantEnv:    []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "file"}},
			wantReport: supervisorEnvCarryReport{Kept: []string{"GC_BEADS"}},
		},
		{
			name:      "key absent from the file is not resurrected",
			rendered:  map[string]string{"GC_HOME": "h"},
			installed: map[string]string{"GC_HOME": "h"},
			wantEnv:   []supervisorServiceEnvVar{},
		},
		{
			name:       "managed key with no source is removed",
			rendered:   map[string]string{"GC_HOME": "h"},
			installed:  map[string]string{"GC_HOME": "h", "GC_DOLT_PASSWORD": "pw"},
			wantEnv:    []supervisorServiceEnvVar{},
			wantReport: supervisorEnvCarryReport{Removed: []string{"GC_DOLT_PASSWORD"}},
		},
		{
			name:       "provider credential with no source is removed",
			rendered:   map[string]string{},
			installed:  map[string]string{"AWS_ACCESS_KEY_ID": "ak"},
			wantEnv:    []supervisorServiceEnvVar{},
			wantReport: supervisorEnvCarryReport{Removed: []string{"AWS_ACCESS_KEY_ID"}},
		},
		{
			name:       "name that cannot be rendered is dropped",
			rendered:   map[string]string{},
			installed:  map[string]string{"BAD-KEY": "v"},
			wantEnv:    []supervisorServiceEnvVar{},
			wantReport: supervisorEnvCarryReport{Invalid: []string{"BAD-KEY"}},
		},
		{
			name:       "carried keys come back sorted",
			rendered:   map[string]string{},
			installed:  map[string]string{"ZZZ": "1", "AAA": "2"},
			wantEnv:    []supervisorServiceEnvVar{{Name: "AAA", Value: "2"}, {Name: "ZZZ", Value: "1"}},
			wantReport: supervisorEnvCarryReport{Kept: []string{"AAA", "ZZZ"}},
		},
		{
			name:       "a source-supplied key is not carried twice",
			dataEnv:    []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "src"}},
			rendered:   map[string]string{"GC_BEADS": "src"},
			installed:  map[string]string{"GC_BEADS": "file"},
			wantEnv:    []supervisorServiceEnvVar{{Name: "GC_BEADS", Value: "src"}},
			wantReport: supervisorEnvCarryReport{Changed: []string{"GC_BEADS"}},
		},
		{
			name:       "key new to the render is reported added",
			rendered:   map[string]string{"GC_HOME": "h", "T3_HOME": "t"},
			installed:  map[string]string{"GC_HOME": "h"},
			wantEnv:    []supervisorServiceEnvVar{},
			wantReport: supervisorEnvCarryReport{Added: []string{"T3_HOME"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := &supervisorServiceData{ExtraEnv: tc.dataEnv}
			merged, report := carrySupervisorServiceEnv(data, tc.installed, tc.rendered)
			if !reflect.DeepEqual(merged.ExtraEnv, tc.wantEnv) {
				t.Fatalf("ExtraEnv = %v, want %v", merged.ExtraEnv, tc.wantEnv)
			}
			if !reflect.DeepEqual(*report, tc.wantReport) {
				t.Fatalf("report = %+v, want %+v", *report, tc.wantReport)
			}
		})
	}
}
