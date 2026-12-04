package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
