package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/processenv"
)

// isolateSupervisorRoutingEnv gives a test an empty HOME and GC_HOME, a fixed
// PATH, no GC_SUPERVISOR_ENV or omit flag, stubbed service managers and
// launchctl, and no provider-prefixed name from the test process's own
// environment (the shell scan skips empty values).
func isolateSupervisorRoutingEnv(t *testing.T) {
	t.Helper()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	t.Setenv(supervisorOmitProviderCredsEnv, "")
	for _, entry := range os.Environ() {
		key, _, ok := strings.Cut(entry, "=")
		if ok && processenv.IsProviderCredentialEnv(key) {
			t.Setenv(key, "")
		}
	}
	stubServiceManagers(t, "", nil, "")
	oldLaunchctl := supervisorLaunchctlGetenv
	t.Cleanup(func() { supervisorLaunchctlGetenv = oldLaunchctl })
	supervisorLaunchctlGetenv = func(string) string { return "" }
}

// incidentRoutingNames are the shell-only ANTHROPIC_ routing names of the
// #9257 host, sorted.
var incidentRoutingNames = []string{"ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL"}

// setIncidentEnv reproduces the #9257 host: secrets.env holds two ANTHROPIC_
// tokens and the calling shell exports two ANTHROPIC_ routing names and no
// ANTHROPIC_ credential.
func setIncidentEnv(t *testing.T) {
	t.Helper()
	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=tok-file-1\nANTHROPIC_AUTH_TOKEN_ZAI=tok-file-zai\n")
	for _, name := range incidentRoutingNames {
		t.Setenv(name, "shell-"+strings.ToLower(name))
	}
}

// supervisorServiceEnvByName indexes vars by name, keeping each entry's source.
func supervisorServiceEnvByName(vars []supervisorServiceEnvVar) map[string]supervisorServiceEnvVar {
	m := make(map[string]supervisorServiceEnvVar, len(vars))
	for _, v := range vars {
		m[v.Name] = v
	}
	return m
}

// TestSupervisorServiceEnvRejectsShellOnlyRoutingBesideFileCredential
// reproduces issue #9257: the provider credential comes only from
// ${GC_HOME}/secrets.env while ANTHROPIC_BASE_URL is exported only in the
// calling shell. The service env must not pair a file-tier credential with a
// shell-tier endpoint.
func TestSupervisorServiceEnvRejectsShellOnlyRoutingBesideFileCredential(t *testing.T) {
	isolateSupervisorRoutingEnv(t)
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
		t.Fatalf("ExtraEnv persisted shell-only routing ANTHROPIC_BASE_URL=%q beside a secrets.env-sourced credential", v)
	}
}

// TestSupervisorServiceEnvWithholdsIncidentShellRouting pins AC-2: with every
// ANTHROPIC_ credential from secrets.env and the routing names only in the
// shell, the tokens persist from the file, neither routing name persists, and
// one ANTHROPIC_ group records them dropped.
func TestSupervisorServiceEnvWithholdsIncidentShellRouting(t *testing.T) {
	isolateSupervisorRoutingEnv(t)
	setIncidentEnv(t)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvByName(data.ExtraEnv)
	for _, want := range []supervisorServiceEnvVar{
		{Name: "ANTHROPIC_AUTH_TOKEN", Value: "tok-file-1", Source: supervisorEnvSourceSecretsFile},
		{Name: "ANTHROPIC_AUTH_TOKEN_ZAI", Value: "tok-file-zai", Source: supervisorEnvSourceSecretsFile},
	} {
		if got[want.Name] != want {
			t.Errorf("ExtraEnv[%s] = %+v, want %+v", want.Name, got[want.Name], want)
		}
	}
	for _, name := range incidentRoutingNames {
		if v, ok := got[name]; ok {
			t.Errorf("ExtraEnv persisted shell-only routing %s=%q beside secrets.env credentials", name, v.Value)
		}
	}
	want := []supervisorWithheldEnv{{
		Prefix:            "ANTHROPIC_",
		Dropped:           incidentRoutingNames,
		CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile},
	}}
	if !reflect.DeepEqual(data.WithheldEnv, want) {
		t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, want)
	}
}

// TestSupervisorServiceEnvWithholdsShellRoutingPerPrefix pins that the rule
// is per provider prefix, not Anthropic-specific, and leaves a second prefix
// whose credential comes from the shell untouched.
func TestSupervisorServiceEnvWithholdsShellRoutingPerPrefix(t *testing.T) {
	isolateSupervisorRoutingEnv(t)
	t.Setenv("OPENAI_BASE_URL", "https://shell.example.test/v1")
	t.Setenv("ANTHROPIC_API_KEY", "sk-shell")
	t.Setenv("ANTHROPIC_BASE_URL", "https://anthropic-shell.example.test")
	writeSupervisorSecretsEnvFile(t, "OPENAI_API_KEY=sk-openai-file\n")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["OPENAI_API_KEY"] != "sk-openai-file" {
		t.Errorf("ExtraEnv[OPENAI_API_KEY] = %q, want file credential", got["OPENAI_API_KEY"])
	}
	if v, ok := got["OPENAI_BASE_URL"]; ok {
		t.Errorf("ExtraEnv persisted shell-only routing OPENAI_BASE_URL=%q beside a secrets.env credential", v)
	}
	if got["ANTHROPIC_BASE_URL"] != "https://anthropic-shell.example.test" {
		t.Errorf("ExtraEnv[ANTHROPIC_BASE_URL] = %q, want the shell value beside the shell credential", got["ANTHROPIC_BASE_URL"])
	}
	want := []supervisorWithheldEnv{{
		Prefix:            "OPENAI_",
		Dropped:           []string{"OPENAI_BASE_URL"},
		CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile},
	}}
	if !reflect.DeepEqual(data.WithheldEnv, want) {
		t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, want)
	}
}

// TestSupervisorServiceEnvWithholdsShellRoutingBesideLaunchctlCredential
// pins launchctl as a durable credential tier: a GC_SUPERVISOR_ENV-listed
// credential that only launchctl supplies withholds the shell's routing as a
// secrets.env credential does, and both durable tiers are recorded when each
// supplies one.
func TestSupervisorServiceEnvWithholdsShellRoutingBesideLaunchctlCredential(t *testing.T) {
	isolateSupervisorRoutingEnv(t)
	t.Setenv("ANTHROPIC_BASE_URL", "https://shell.example.test")
	t.Setenv("GC_SUPERVISOR_ENV", "ANTHROPIC_API_KEY")
	writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=tok-file\n")
	supervisorLaunchctlGetenv = func(key string) string {
		if key == "ANTHROPIC_API_KEY" {
			return "sk-launchctl"
		}
		return ""
	}

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvByName(data.ExtraEnv)
	want := supervisorServiceEnvVar{Name: "ANTHROPIC_API_KEY", Value: "sk-launchctl", Source: supervisorEnvSourceLaunchctl}
	if got["ANTHROPIC_API_KEY"] != want {
		t.Errorf("ExtraEnv[ANTHROPIC_API_KEY] = %+v, want %+v", got["ANTHROPIC_API_KEY"], want)
	}
	wantWithheld := []supervisorWithheldEnv{{
		Prefix:            "ANTHROPIC_",
		Dropped:           []string{"ANTHROPIC_BASE_URL"},
		CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile, supervisorEnvSourceLaunchctl},
	}}
	if !reflect.DeepEqual(data.WithheldEnv, wantWithheld) {
		t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, wantWithheld)
	}
}

// TestSupervisorServiceEnvIgnoresNeutralProviderSettings pins that a provider
// setting that neither carries a credential nor routes a call (OPENAI_ORG_ID,
// OLLAMA_MODELS) persists from its own tier and never decides which tier a
// provider's credentials come from: a shell setting does not keep the shell's
// routing beside a credential only secrets.env supplies, and a secrets.env
// setting does not withhold the shell's routing where no credential exists.
func TestSupervisorServiceEnvIgnoresNeutralProviderSettings(t *testing.T) {
	t.Run("shell setting beside a file-only credential", func(t *testing.T) {
		isolateSupervisorRoutingEnv(t)
		t.Setenv("OPENAI_BASE_URL", "https://shell.example.test/v1")
		t.Setenv("OPENAI_ORG_ID", "org-shell")
		writeSupervisorSecretsEnvFile(t, "OPENAI_API_KEY=sk-openai-file\n")

		data, err := buildSupervisorServiceData()
		if err != nil {
			t.Fatalf("buildSupervisorServiceData: %v", err)
		}
		got := supervisorServiceEnvByName(data.ExtraEnv)
		if v, ok := got["OPENAI_BASE_URL"]; ok {
			t.Errorf("ExtraEnv persisted shell routing OPENAI_BASE_URL=%q beside a secrets.env-only credential; a shell OPENAI_ORG_ID carries no credential", v.Value)
		}
		want := supervisorServiceEnvVar{Name: "OPENAI_ORG_ID", Value: "org-shell", Source: supervisorEnvSourceShell}
		if got["OPENAI_ORG_ID"] != want {
			t.Errorf("ExtraEnv[OPENAI_ORG_ID] = %+v, want %+v", got["OPENAI_ORG_ID"], want)
		}
		wantWithheld := []supervisorWithheldEnv{{
			Prefix:            "OPENAI_",
			Dropped:           []string{"OPENAI_BASE_URL"},
			CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile},
		}}
		if !reflect.DeepEqual(data.WithheldEnv, wantWithheld) {
			t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, wantWithheld)
		}
	})
	t.Run("file setting without a credential", func(t *testing.T) {
		isolateSupervisorRoutingEnv(t)
		t.Setenv("OLLAMA_HOST", "http://remote-host:11434")
		writeSupervisorSecretsEnvFile(t, "OLLAMA_MODELS=/srv/ollama/models\n")

		data, err := buildSupervisorServiceData()
		if err != nil {
			t.Fatalf("buildSupervisorServiceData: %v", err)
		}
		got := supervisorServiceEnvByName(data.ExtraEnv)
		for _, want := range []supervisorServiceEnvVar{
			{Name: "OLLAMA_HOST", Value: "http://remote-host:11434", Source: supervisorEnvSourceShell},
			{Name: "OLLAMA_MODELS", Value: "/srv/ollama/models", Source: supervisorEnvSourceSecretsFile},
		} {
			if got[want.Name] != want {
				t.Errorf("ExtraEnv[%s] = %+v, want %+v", want.Name, got[want.Name], want)
			}
		}
		if len(data.WithheldEnv) != 0 {
			t.Errorf("WithheldEnv = %+v, want none: OLLAMA_MODELS carries no credential", data.WithheldEnv)
		}
	})
}

// TestSupervisorServiceEnvKeepsShellRoutingWithoutDurableOnlyCredentials pins
// AC-3: shell routing persists as it always has when no credential under the
// prefix comes from a durable tier, or when the shell itself supplies one.
func TestSupervisorServiceEnvKeepsShellRoutingWithoutDurableOnlyCredentials(t *testing.T) {
	t.Run("no secrets.env", func(t *testing.T) {
		isolateSupervisorRoutingEnv(t)
		t.Setenv("ANTHROPIC_API_KEY", "sk-shell")
		t.Setenv("ANTHROPIC_BASE_URL", "https://shell.example.test")
		t.Setenv("OLLAMA_HOST", "http://127.0.0.1:11434")

		data, err := buildSupervisorServiceData()
		if err != nil {
			t.Fatalf("buildSupervisorServiceData: %v", err)
		}
		got := supervisorServiceEnvByName(data.ExtraEnv)
		for _, want := range []supervisorServiceEnvVar{
			{Name: "ANTHROPIC_API_KEY", Value: "sk-shell", Source: supervisorEnvSourceShell},
			{Name: "ANTHROPIC_BASE_URL", Value: "https://shell.example.test", Source: supervisorEnvSourceShell},
			{Name: "OLLAMA_HOST", Value: "http://127.0.0.1:11434", Source: supervisorEnvSourceShell},
		} {
			if got[want.Name] != want {
				t.Errorf("ExtraEnv[%s] = %+v, want %+v", want.Name, got[want.Name], want)
			}
		}
		if len(data.WithheldEnv) != 0 {
			t.Errorf("WithheldEnv = %+v, want none", data.WithheldEnv)
		}
	})
	t.Run("shell credential beside a secrets.env pool token", func(t *testing.T) {
		isolateSupervisorRoutingEnv(t)
		t.Setenv("ANTHROPIC_AUTH_TOKEN", "tok-shell")
		t.Setenv("ANTHROPIC_BASE_URL", "https://shell.example.test")
		writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN_ZAI=tok-file-zai\n")

		data, err := buildSupervisorServiceData()
		if err != nil {
			t.Fatalf("buildSupervisorServiceData: %v", err)
		}
		got := supervisorServiceEnvByName(data.ExtraEnv)
		for _, want := range []supervisorServiceEnvVar{
			{Name: "ANTHROPIC_AUTH_TOKEN", Value: "tok-shell", Source: supervisorEnvSourceShell},
			{Name: "ANTHROPIC_BASE_URL", Value: "https://shell.example.test", Source: supervisorEnvSourceShell},
			{Name: "ANTHROPIC_AUTH_TOKEN_ZAI", Value: "tok-file-zai", Source: supervisorEnvSourceSecretsFile},
		} {
			if got[want.Name] != want {
				t.Errorf("ExtraEnv[%s] = %+v, want %+v", want.Name, got[want.Name], want)
			}
		}
		if len(data.WithheldEnv) != 0 {
			t.Errorf("WithheldEnv = %+v, want none", data.WithheldEnv)
		}
	})
}

// TestSupervisorServiceEnvPersistsExplicitShellRouting pins AC-4: a routing
// name listed in GC_SUPERVISOR_ENV persists with the shell value and source
// GC_SUPERVISOR_ENV, while the prefix's other shell routing names are still
// withheld.
func TestSupervisorServiceEnvPersistsExplicitShellRouting(t *testing.T) {
	isolateSupervisorRoutingEnv(t)
	setIncidentEnv(t)
	t.Setenv("GC_SUPERVISOR_ENV", "ANTHROPIC_BASE_URL")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvByName(data.ExtraEnv)
	want := supervisorServiceEnvVar{Name: "ANTHROPIC_BASE_URL", Value: "shell-anthropic_base_url", Source: supervisorEnvSourceExplicit}
	if got["ANTHROPIC_BASE_URL"] != want {
		t.Errorf("ExtraEnv[ANTHROPIC_BASE_URL] = %+v, want %+v", got["ANTHROPIC_BASE_URL"], want)
	}
	if src := got["ANTHROPIC_AUTH_TOKEN"].Source; src != supervisorEnvSourceSecretsFile {
		t.Errorf("ExtraEnv[ANTHROPIC_AUTH_TOKEN].Source = %v, want %v", src, supervisorEnvSourceSecretsFile)
	}
	if v, ok := got["ANTHROPIC_MODEL"]; ok {
		t.Errorf("ExtraEnv persisted withheld ANTHROPIC_MODEL=%q", v.Value)
	}
	wantWithheld := []supervisorWithheldEnv{{
		Prefix:            "ANTHROPIC_",
		Dropped:           []string{"ANTHROPIC_MODEL"},
		CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile},
	}}
	if !reflect.DeepEqual(data.WithheldEnv, wantWithheld) {
		t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, wantWithheld)
	}
}

// TestSupervisorServiceEnvTakesWithheldRoutingFromSecretsFile pins AC-5: a
// withheld shell routing name that secrets.env also sets persists with the
// file's value and source, beside the file's credential. The install reports
// the name as replaced only when the file's value differs from the shell's.
func TestSupervisorServiceEnvTakesWithheldRoutingFromSecretsFile(t *testing.T) {
	for _, tt := range []struct {
		name         string
		fileValue    string
		wantWithheld []supervisorWithheldEnv
	}{
		{
			name:      "file value differs",
			fileValue: "https://file.example.test",
			wantWithheld: []supervisorWithheldEnv{{
				Prefix:            "ANTHROPIC_",
				Replaced:          []string{"ANTHROPIC_BASE_URL"},
				CredentialSources: []supervisorEnvSource{supervisorEnvSourceSecretsFile},
			}},
		},
		{
			name:      "file value matches",
			fileValue: "https://shell.example.test",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			isolateSupervisorRoutingEnv(t)
			t.Setenv("ANTHROPIC_BASE_URL", "https://shell.example.test")
			writeSupervisorSecretsEnvFile(t, "ANTHROPIC_AUTH_TOKEN=tok-file\nANTHROPIC_BASE_URL="+tt.fileValue+"\n")

			data, err := buildSupervisorServiceData()
			if err != nil {
				t.Fatalf("buildSupervisorServiceData: %v", err)
			}
			got := supervisorServiceEnvByName(data.ExtraEnv)
			want := supervisorServiceEnvVar{Name: "ANTHROPIC_BASE_URL", Value: tt.fileValue, Source: supervisorEnvSourceSecretsFile}
			if got["ANTHROPIC_BASE_URL"] != want {
				t.Fatalf("ExtraEnv[ANTHROPIC_BASE_URL] = %+v, want %+v", got["ANTHROPIC_BASE_URL"], want)
			}
			if !reflect.DeepEqual(data.WithheldEnv, tt.wantWithheld) {
				t.Fatalf("WithheldEnv = %+v, want %+v", data.WithheldEnv, tt.wantWithheld)
			}
		})
	}
}
