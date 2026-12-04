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
