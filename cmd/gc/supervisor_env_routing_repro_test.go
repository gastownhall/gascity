package main

import (
	"path/filepath"
	"testing"
)

// TestSupervisorServiceEnvRejectsShellOnlyRoutingBesideFileCredential
// reproduces issue #9257: the provider credential comes only from
// ${GC_HOME}/secrets.env while ANTHROPIC_BASE_URL is exported only in the
// calling shell. The routing name must not be persisted without an explicit
// GC_SUPERVISOR_ENV opt-in, so the service env never pairs a file-tier
// credential with a shell-tier endpoint.
func TestSupervisorServiceEnvRejectsShellOnlyRoutingBesideFileCredential(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(supervisorOmitProviderCredsEnv, "")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	t.Setenv("ANTHROPIC_BASE_URL", "https://other-provider.example.test")

	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=sk-from-file\n")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["ANTHROPIC_AUTH_TOKEN"] != "sk-from-file" {
		t.Fatalf("ExtraEnv[ANTHROPIC_AUTH_TOKEN] = %q, want file credential", got["ANTHROPIC_AUTH_TOKEN"])
	}
	if v, ok := got["ANTHROPIC_BASE_URL"]; ok {
		t.Fatalf("ExtraEnv persisted shell-only routing ANTHROPIC_BASE_URL=%q beside a secrets.env-sourced credential (mixed-tier credential/routing chimera)", v)
	}
}
