package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The supervisor unit carries the controller's non-secret inputs to bd's http
// credential ladder, so the controller the supervisor runs (in-process http
// opens, gc-spawned bd, the sessions and gates it starts) authenticates under
// systemd and launchd too, along with BEADS_HTTP_ALLOW_INSECURE and the proxy
// keys the in-process client and token request read. The credentials file is
// absolute, the CA value unchanged; the raw BEADS_HTTP_TOKEN is never written
// to the unit file, which is 0600 because a proxy URL can hold credentials.
func TestSupervisorServiceUnitCarriesHTTPCredentialInputsButNeverTheToken(t *testing.T) {
	home, cwd := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	credsFile, caFile := setRelativeLibraryBackendCredentialEnv(t, cwd)
	want := map[string]string{
		"BEADS_CREDENTIALS_FILE":    credsFile,
		"BEADS_HTTP_TOKEN_COMMAND":  testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":        caFile,
		"BEADS_HTTP_ALLOW_INSECURE": "1",
		"HTTP_PROXY":                testLibraryHTTPProxy,
		"HTTPS_PROXY":               testLibraryHTTPProxy,
		"NO_PROXY":                  "localhost,127.0.0.1",
		"http_proxy":                testLibraryHTTPProxy,
		"https_proxy":               testLibraryHTTPProxyPercentEncoded,
		"no_proxy":                  "localhost",
	}
	for key, value := range want {
		if strings.HasPrefix(key, "BEADS_HTTP_ALLOW") || strings.Contains(strings.ToUpper(key), "PROXY") {
			t.Setenv(key, value)
		}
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
	if _, ok := got["BEADS_HTTP_TOKEN"]; ok {
		t.Fatal("ExtraEnv carries BEADS_HTTP_TOKEN; the raw bearer must not be persisted in the unit file")
	}

	systemd, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		// systemd expands % specifiers in Environment=, so a literal % is
		// written as %% (a percent-encoded proxy password like p%40ss would
		// otherwise be dropped as an unresolvable specifier).
		line := "Environment=" + key + "=" + strconv.Quote(strings.ReplaceAll(value, "%", "%%"))
		if !strings.Contains(systemd, line+"\n") {
			t.Fatalf("systemd unit missing %s (want %s)", key, line)
		}
	}
	if !strings.Contains(systemd, "p%%40ss") || strings.Contains(strings.ReplaceAll(systemd, "%%", ""), "%40") {
		t.Fatal("systemd unit carries an unescaped % in a percent-encoded proxy URL")
	}
	launchd, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		entry := "<key>" + key + "</key>\n        <string>" + xmlEscape(value) + "</string>"
		if !strings.Contains(launchd, entry) {
			t.Fatalf("launchd plist missing %s", key)
		}
	}
	for name, content := range map[string]string{"systemd": systemd, "launchd": launchd} {
		if strings.Contains(content, "BEADS_HTTP_TOKEN<") || strings.Contains(content, "BEADS_HTTP_TOKEN=") ||
			strings.Contains(content, "s3cr3t-bearer-value") {
			t.Fatalf("%s unit persists BEADS_HTTP_TOKEN", name)
		}
		path := filepath.Join(t.TempDir(), "unit-"+name)
		if err := writeSupervisorServiceFile(path, []byte(content)); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("%s unit written %v, want 0600", name, mode)
		}
	}
}

// A persisted raw token stays the documented GC_SUPERVISOR_ENV opt-in.
func TestSupervisorServiceUnitPersistsHTTPTokenOnlyByExplicitOptIn(t *testing.T) {
	home, _ := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("BEADS_HTTP_TOKEN", testLibraryHTTPBearer)
	t.Setenv("GC_SUPERVISOR_ENV", "BEADS_HTTP_TOKEN")

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if got := supervisorServiceEnvMap(data.ExtraEnv)["BEADS_HTTP_TOKEN"]; got != testLibraryHTTPBearer {
		t.Fatalf("ExtraEnv[BEADS_HTTP_TOKEN] = %q, want the opted-in value", got)
	}
}

// Regression pin: with none of the inputs set (proxy keys and
// BEADS_HTTP_ALLOW_INSECURE included), the unit gains nothing, even
// when bd's default credentials file exists (the supervisor resolves that
// default itself against the HOME the unit already carries).
func TestSupervisorServiceUnitUnchangedWithoutHTTPCredentialInputs(t *testing.T) {
	home, _ := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_HOME", filepath.Join(home, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	writeDefaultBeadsCredentials(t, home)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	for _, key := range libraryBackendCredentialTestKeys {
		if value, ok := got[key]; ok {
			t.Fatalf("ExtraEnv[%s] = %q, want omitted when the shell does not set it", key, value)
		}
	}
}

// testLibraryHTTPProxyPercentEncoded is a proxy URL whose password is
// percent-encoded (p@ss), the shape systemd would mangle unescaped.
const testLibraryHTTPProxyPercentEncoded = "http://proxyuser:p%40ss@proxy.example.test:3128"

// Every value gc writes into the systemd unit escapes % as %%, since systemd
// resolves specifiers in Environment=, ExecStart= and StandardOutput=; the
// launchd plist needs only XML escaping and keeps % as is.
func TestSupervisorSystemdUnitEscapesPercentInEveryValue(t *testing.T) {
	home, _ := isolateLibraryBackendCredentialEnv(t)
	gcHome := filepath.Join(home, "gc%home")
	t.Setenv("GC_HOME", gcHome)
	t.Setenv("PATH", "/opt/100%/bin:/usr/bin:/bin")
	t.Setenv("HTTPS_PROXY", testLibraryHTTPProxyPercentEncoded)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	data.GCPath = "/opt/gc%bin/gc"
	systemd, err := renderSupervisorTemplate(supervisorSystemdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(systemd, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		if stripped := strings.ReplaceAll(line, "%%", ""); strings.Contains(stripped, "%") {
			t.Fatalf("systemd unit line carries an unescaped %%: %q", line)
		}
	}
	for _, want := range []string{
		`Environment=HTTPS_PROXY="http://proxyuser:p%%40ss@proxy.example.test:3128"`,
		"/opt/100%%/bin:",
		"gc%%home",
		"/opt/gc%%bin/gc supervisor run",
	} {
		if !strings.Contains(systemd, want) {
			t.Fatalf("systemd unit missing %q:\n%s", want, systemd)
		}
	}

	launchd, err := renderSupervisorTemplate(supervisorLaunchdTemplate, data)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(launchd, "<string>"+testLibraryHTTPProxyPercentEncoded+"</string>") || strings.Contains(launchd, "%%") {
		t.Fatal("launchd plist must keep % unescaped (XML escaping only)")
	}
}
