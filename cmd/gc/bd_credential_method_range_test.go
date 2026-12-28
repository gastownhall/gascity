package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
)

// credentialMethodCanary is a secret placed in every credentials file these
// tests write. No message may ever carry it.
const credentialMethodCanary = "canary-secret-7f3a9"

func writeMethodCredentialsFile(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "credentials")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCredentialsSectionMethodReadsTheSectionBdUses(t *testing.T) {
	for _, tt := range []struct {
		name        string
		body        string
		host        string
		port        int
		wantSection string
		wantMethod  string
		wantOK      bool
	}{
		{
			name: "method section",
			body: "[api.example.com:443]\nmethod = client_credentials\nclient_secret_file = /k\n",
			host: "api.example.com", port: 443,
			wantSection: "api.example.com:443", wantMethod: "client_credentials", wantOK: true,
		},
		{
			name: "password-only section",
			body: "[api.example.com:443]\npassword = " + credentialMethodCanary + "\n",
			host: "api.example.com", port: 443,
		},
		{
			// An older bd reads the password beside the method (the beads
			// design's migration aid for mixed versions), so the section
			// still works there.
			name: "method beside a password for older bd",
			body: "[api.example.com:443]\npassword = " + credentialMethodCanary + "\nmethod = helper\n",
			host: "api.example.com", port: 443,
		},
		{
			// No bd 1.5 reads this method either; bd names it itself.
			name: "a method bd 1.5 does not read",
			body: "[api.example.com:443]\nmethod = oidc\n",
			host: "api.example.com", port: 443,
		},
		{
			// bd takes a section name as written inside the brackets.
			name: "spaces inside the brackets",
			body: "[ api.example.com:443 ]\nmethod = helper\n",
			host: "api.example.com", port: 443,
		},
		{
			name: "comment after the value",
			body: "[api.example.com:443] # the cloud\nmethod = helper # via a helper\n",
			host: "api.example.com", port: 443,
			wantSection: "api.example.com:443", wantMethod: "helper", wantOK: true,
		},
		{
			name: "commented-out method",
			body: "[api.example.com:443]\n# method = helper\npassword = " + credentialMethodCanary + "\n",
			host: "api.example.com", port: 443,
		},
		{
			name: "empty method",
			body: "[api.example.com:443]\nmethod =\n",
			host: "api.example.com", port: 443,
		},
		{
			name: "first value wins",
			body: "[api.example.com:443]\nmethod = helper\nmethod = client_credentials\n",
			host: "api.example.com", port: 443,
			wantSection: "api.example.com:443", wantMethod: "helper", wantOK: true,
		},
		{
			name: "another host's section",
			body: "[other.example.com:443]\nmethod = helper\n",
			host: "api.example.com", port: 443,
		},
		{
			name: "another port's section",
			body: "[api.example.com:8443]\nmethod = helper\n",
			host: "api.example.com", port: 443,
		},
		{
			name: "ipv6 joined spelling",
			body: "[[::1]:8443]\nmethod = client_credentials\n",
			host: "::1", port: 8443,
			wantSection: "[::1]:8443", wantMethod: "client_credentials", wantOK: true,
		},
		{
			name: "ipv6 legacy spelling",
			body: "[::1:8443]\nmethod = client_credentials\n",
			host: "[::1]", port: 8443,
			wantSection: "::1:8443", wantMethod: "client_credentials", wantOK: true,
		},
		{
			name: "ipv6 joined spelling with a password wins over a legacy method",
			body: "[::1:8443]\nmethod = helper\n[[::1]:8443]\npassword = " + credentialMethodCanary + "\n",
			host: "::1", port: 8443,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			path := writeMethodCredentialsFile(t, tt.body)
			section, method, ok := credentialsSectionMethod(path, tt.host, tt.port)
			if section != tt.wantSection || method != tt.wantMethod || ok != tt.wantOK {
				t.Fatalf("credentialsSectionMethod() = (%q, %q, %t), want (%q, %q, %t)", section, method, ok, tt.wantSection, tt.wantMethod, tt.wantOK)
			}
			if strings.Contains(section+method, credentialMethodCanary) {
				t.Fatal("credentialsSectionMethod returned a secret value")
			}
		})
	}
	if _, _, ok := credentialsSectionMethod(filepath.Join(t.TempDir(), "missing"), "api.example.com", 443); ok {
		t.Fatal("a missing credentials file selected a method")
	}
}

func TestScopeHTTPTargetHostPortDefaultsThePortByScheme(t *testing.T) {
	for _, tt := range []struct {
		target   string
		wantHost string
		wantPort int
		wantOK   bool
	}{
		{target: `{"url":"https://api.example.com/beads/api/v0/projects/p_1"}`, wantHost: "api.example.com", wantPort: 443, wantOK: true},
		{target: `{"url":"http://127.0.0.1:8080"}`, wantHost: "127.0.0.1", wantPort: 8080, wantOK: true},
		{target: `{"url":"http://beads.local"}`, wantHost: "beads.local", wantPort: 80, wantOK: true},
		{target: `{"url":"https://[::1]:9443"}`, wantHost: "::1", wantPort: 9443, wantOK: true},
		{target: `{"url":""}`},
		{target: `{"url":"ftp://x.example.com"}`},
		{target: `not json`},
	} {
		scope := t.TempDir()
		if err := os.MkdirAll(filepath.Join(scope, ".beads"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(scope, ".beads", "http_target.json"), []byte(tt.target), 0o600); err != nil {
			t.Fatal(err)
		}
		host, port, ok := scopeHTTPTargetHostPort(scope)
		if host != tt.wantHost || port != tt.wantPort || ok != tt.wantOK {
			t.Errorf("%s: scopeHTTPTargetHostPort() = (%q, %d, %t), want (%q, %d, %t)", tt.target, host, port, ok, tt.wantHost, tt.wantPort, tt.wantOK)
		}
	}
}

// credentialMethodCity writes a city whose own scope is a `bd connect` (http)
// workspace for api.example.com, and a credentials file whose section for it
// carries body, and points BEADS_CREDENTIALS_FILE at that file.
func credentialMethodCity(t *testing.T, sectionBody string) string {
	t.Helper()
	cityPath := writeLibraryBackendScope(t)
	target := `{"url":"https://api.example.com/beads/api/v0/projects/p_1","expect_project_id":"proj-1","api":"v0"}`
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "http_target.json"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
	creds := writeMethodCredentialsFile(t, "[api.example.com:443]\n"+sectionBody)
	t.Setenv("BEADS_CREDENTIALS_FILE", creds)
	return cityPath
}

func TestJudgeBDCredentialMethods(t *testing.T) {
	const methodSection = "method = client_credentials\nclient_secret_file = /" + credentialMethodCanary + "\n"
	for _, tt := range []struct {
		name        string
		section     string
		binary      string
		line        string
		readErr     error
		guard       string
		wantRefused bool
		wantWarning string
	}{
		{name: "bd 1.4.2 with a method section", section: methodSection, binary: "bd", line: "bd version 1.4.2 (abc)", wantRefused: true},
		{name: "pinned bd 1.4.0 with a method section", section: methodSection, binary: "/opt/bd/bd", line: "bd version 1.4.0", wantRefused: true},
		{name: "bd 1.5.0 reads it", section: methodSection, binary: "bd", line: "bd version 1.5.0"},
		{name: "bd 1.5.0-rc.1 reads it", section: methodSection, binary: "bd", line: "bd version 1.5.0-rc.1"},
		{name: "bd 1.6.0 reads it", section: methodSection, binary: "bd", line: "bd version 1.6.0"},
		{name: "password-only section", section: "password = " + credentialMethodCanary + "\n", binary: "bd", line: "bd version 1.4.2"},
		{name: "method beside a password", section: "method = client_credentials\npassword = " + credentialMethodCanary + "\n", binary: "bd", line: "bd version 1.4.2"},
		{name: "unparsed bd", section: methodSection, binary: "bd", line: "bd version dev"},
		{name: "unreadable bd", section: methodSection, binary: "bd", readErr: errors.New("exit status 2")},
		{name: "guard downgrades to a warning", section: methodSection, binary: "bd", line: "bd version 1.4.2", guard: "warn", wantWarning: "cannot read a credentials-file method"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := stubBDVersionPolicy(t)
			cityPath := credentialMethodCity(t, tt.section)
			s.set(tt.binary, tt.line, tt.readErr)
			t.Setenv(bdVersionGuardEnv, tt.guard)
			var warnings []string
			warn := func(m string) { warnings = append(warnings, m) }
			for range 3 {
				err := judgeBDCredentialMethods(cityPath, nil, tt.binary, warn)
				var refusal *bdCredentialMethodError
				if got := errors.As(err, &refusal); got != tt.wantRefused {
					t.Fatalf("judgeBDCredentialMethods = %v, want refused=%t", err, tt.wantRefused)
				}
				if refusal != nil {
					msg := err.Error()
					for _, part := range []string{"city: [api.example.com:443]", "method = client_credentials", "1.5.0"} {
						if !strings.Contains(msg, part) {
							t.Fatalf("refusal %q does not name %q", msg, part)
						}
					}
					if strings.Contains(msg, credentialMethodCanary) {
						t.Fatalf("refusal %q carries a secret from the credentials file", msg)
					}
					if filepath.IsAbs(tt.binary) && !strings.Contains(msg, "pin a bd 1.5.0 or newer") {
						t.Fatalf("refusal %q does not name the pin remedy", msg)
					}
				}
			}
			if tt.wantWarning == "" {
				if len(warnings) != 0 {
					t.Fatalf("warnings = %q, want none", warnings)
				}
				return
			}
			if len(warnings) != 1 || !strings.Contains(warnings[0], tt.wantWarning) {
				t.Fatalf("warnings = %q, want one containing %q", warnings, tt.wantWarning)
			}
			if strings.Contains(warnings[0], credentialMethodCanary) {
				t.Fatalf("warning %q carries a secret from the credentials file", warnings[0])
			}
		})
	}
}

// A city with no library-extension scope is never judged, whatever its
// credentials file holds.
func TestJudgeBDCredentialMethodsIgnoresADoltCity(t *testing.T) {
	s := stubBDVersionPolicy(t)
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"dolt"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", writeMethodCredentialsFile(t, "[api.example.com:443]\nmethod = helper\n"))
	s.set("bd", "bd version 1.4.2", nil)
	if err := judgeBDCredentialMethods(cityPath, nil, "bd", func(string) {}); err != nil {
		t.Fatalf("judgeBDCredentialMethods = %v, want nil for a city with no http scope", err)
	}
	if runs := s.runsOf("bd"); len(runs) != 0 {
		t.Fatalf("bd version runs = %q, want none for a city with no http scope", runs)
	}
}

// A rig that is its own `bd connect` workspace is judged too, and named.
func TestJudgeBDCredentialMethodsNamesAnHTTPRig(t *testing.T) {
	s := stubBDVersionPolicy(t)
	cityPath := t.TempDir()
	rigPath := writeLibraryBackendScope(t)
	target := `{"url":"https://api.example.com","expect_project_id":"proj-1","api":"v0"}`
	if err := os.WriteFile(filepath.Join(rigPath, ".beads", "http_target.json"), []byte(target), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", writeMethodCredentialsFile(t, "[api.example.com:443]\nmethod = helper\n"))
	s.set("bd", "bd version 1.4.2", nil)
	cfg := &config.City{Rigs: []config.Rig{{Name: "frontend", Path: rigPath}}}
	err := judgeBDCredentialMethods(cityPath, cfg, "bd", func(string) {})
	if err == nil || !strings.Contains(err.Error(), `rig "frontend": [api.example.com:443]`) {
		t.Fatalf("judgeBDCredentialMethods = %v, want a refusal naming the rig", err)
	}
}

// gc init and gc start report the refusal as a missing dependency.
func TestBDCredentialMethodDependencyReportsTheRefusal(t *testing.T) {
	s := stubBDVersionPolicy(t)
	cityPath := credentialMethodCity(t, "method = client_credentials\n")
	s.set("bd", "bd version 1.4.2", nil)
	dep := bdCredentialMethodDependency(cityPath, nil, "bd")
	if dep == nil {
		t.Fatal("bdCredentialMethodDependency = nil, want a refusal")
	}
	if !strings.Contains(dep.name, "cannot read a credentials-file method") || !strings.Contains(dep.installHint, "brew upgrade beads") {
		t.Fatalf("dependency = %+v", dep)
	}
	s.set("bd", "bd version 1.5.0", nil)
	resetBDVersionCache()
	if dep := bdCredentialMethodDependency(cityPath, nil, "bd"); dep != nil {
		t.Fatalf("bdCredentialMethodDependency = %+v, want nil for bd 1.5.0", dep)
	}
}

// gc doctor's bd-version-range row reports the conflict as the refusal gc
// start gives.
func TestBDVersionRangeDoctorReportsACredentialMethodConflict(t *testing.T) {
	s := stubBDVersionPolicy(t)
	cityPath := credentialMethodCity(t, "method = client_credentials\n")
	s.set("bd", "bd version 1.4.2", nil)
	result := newBDVersionRangeDoctorCheck(cityPath).Run(&doctor.CheckContext{})
	if result.Status != doctor.StatusError {
		t.Fatalf("doctor status = %v (%s), want an error", result.Status, result.Message)
	}
	if !strings.Contains(result.Message, "[api.example.com:443]") || !strings.Contains(result.FixHint, "1.5.0 or newer") {
		t.Fatalf("doctor result = %+v", result)
	}

	t.Setenv(bdVersionGuardEnv, "warn")
	result = newBDVersionRangeDoctorCheck(cityPath).Run(&doctor.CheckContext{})
	if result.Status != doctor.StatusWarning {
		t.Fatalf("doctor status under the guard override = %v, want a warning", result.Status)
	}

	// bd 1.5.x is inside the supported range and reads the method, so the
	// same city is OK with no override.
	for _, line := range []string{"bd version 1.5.0-rc.1", "bd version 1.5.0"} {
		t.Setenv(bdVersionGuardEnv, "")
		resetBDVersionCache()
		s.set("bd", line, nil)
		result = newBDVersionRangeDoctorCheck(cityPath).Run(&doctor.CheckContext{})
		if result.Status != doctor.StatusOK {
			t.Fatalf("doctor result for %q = %+v, want OK: a supported bd that reads the method", line, result)
		}
	}
}
