package main

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The supervisor unit carries bd's http credential ladder exactly as the
// operator exported it at `gc start`, so the controller's bd children, agent
// sessions and gates authenticate under systemd and launchd too.
func TestBuildSupervisorServiceDataPersistsHTTPCredentialLadder(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	credsFile := setOperatorHTTPCredentialEnv(t)
	want := map[string]string{
		"BEADS_HTTP_TOKEN":         testHTTPBearer,
		"BEADS_HTTP_TOKEN_COMMAND": testHTTPTokenCommand,
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_CA_FILE":       testHTTPCAFile,
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for key, value := range want {
		if got[key] != value {
			t.Fatalf("ExtraEnv[%s] = %q, want %q without a GC_SUPERVISOR_ENV opt-in", key, got[key], value)
		}
	}

	systemd, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		line := "Environment=" + key + "=" + strconv.Quote(value)
		if !strings.Contains(systemd, line+"\n") {
			t.Fatalf("systemd unit missing %q", line)
		}
	}

	launchd, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		entry := "<key>" + key + "</key>\n        <string>" + xmlEscape(value) + "</string>"
		if !strings.Contains(launchd, entry) {
			t.Fatalf("launchd plist missing %s=%q:\n%s", key, value, launchd)
		}
	}

	// Unset in the shell: a regenerated unit drops them.
	for key := range want {
		t.Setenv(key, "")
	}
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got = supervisorServiceEnvMap(data.ExtraEnv)
	for key := range want {
		if value, ok := got[key]; ok {
			t.Fatalf("ExtraEnv[%s] = %q, want omitted when the shell does not set it", key, value)
		}
	}
}
