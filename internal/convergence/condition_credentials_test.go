package convergence

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFakeUserCredentials plants a beads credentials file at the OS default
// location under a fake user home and points HOME at it.
func writeFakeUserCredentials(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "beads")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("mkdir credentials dir: %v", err)
	}
	path := filepath.Join(dir, "credentials")
	if err := os.WriteFile(path, []byte("[127.0.0.1:3306]\npassword = secret\n"), 0o600); err != nil {
		t.Fatalf("write credentials: %v", err)
	}
	t.Setenv("HOME", home)
	return path
}

func environLookup(t *testing.T, env ConditionEnv) map[string]string {
	t.Helper()
	lookup := make(map[string]string)
	for _, v := range requireConditionEnviron(t, env) {
		if name, value, ok := strings.Cut(v, "="); ok {
			lookup[name] = value
		}
	}
	return lookup
}

// TestConditionEnvExportsResolvedBeadsCredentialsFile is the regression for
// ga-pqlgh: gate scripts run with HOME=<CityPath> so bd's own default
// resolution lands on <CityPath>/.config/beads/credentials, which never
// exists. Every bd read inside a gate then fails to authenticate. The
// controller must thread the resolved credentials path explicitly instead of
// widening HOME.
func TestConditionEnvExportsResolvedBeadsCredentialsFile(t *testing.T) {
	t.Setenv("BEADS_CREDENTIALS_FILE", "")
	want := writeFakeUserCredentials(t)

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	if got := lookup["BEADS_CREDENTIALS_FILE"]; got != want {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want %q", got, want)
	}
	// The sandbox must survive: HOME still points at the city, not the
	// controller's home directory.
	if got := lookup["HOME"]; got != "/city" {
		t.Fatalf("HOME = %q, want the city path (gate sandbox must not widen to the controller home)", got)
	}
}

// TestConditionEnvPrefersAmbientBeadsCredentialsFile keeps the operator
// override authoritative: a scoped credentials file already selected in the
// controller's environment must reach the gate unchanged.
func TestConditionEnvPrefersAmbientBeadsCredentialsFile(t *testing.T) {
	writeFakeUserCredentials(t)
	ambient := filepath.Join(t.TempDir(), "scoped-credentials")
	if err := os.WriteFile(ambient, []byte("[127.0.0.1:3306]\npassword = scoped\n"), 0o600); err != nil {
		t.Fatalf("write ambient credentials: %v", err)
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", ambient)

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	if got := lookup["BEADS_CREDENTIALS_FILE"]; got != ambient {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want ambient override %q", got, ambient)
	}
}

// TestConditionEnvOmitsMissingBeadsCredentialsFile keeps the whitelist honest:
// when no credentials file exists there is nothing to thread, and exporting a
// path that does not resolve would only mask bd's own fallback.
func TestConditionEnvOmitsMissingBeadsCredentialsFile(t *testing.T) {
	t.Setenv("BEADS_CREDENTIALS_FILE", "")
	t.Setenv("HOME", t.TempDir())

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	if got, ok := lookup["BEADS_CREDENTIALS_FILE"]; ok {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want absent when no credentials file exists", got)
	}
}

// TestConditionEnvAbsolutizesRelativeBeadsCredentialsFile: bd keeps its
// client_credentials disk cache beside the credentials file and disables it
// for a relative path, and a gate runs in another directory than the
// controller, so a relative operator value must cross the sandbox resolved
// against the controller's working directory.
func TestConditionEnvAbsolutizesRelativeBeadsCredentialsFile(t *testing.T) {
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "credentials"))

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	got := lookup["BEADS_CREDENTIALS_FILE"]
	if !filepath.IsAbs(got) {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want an absolute path", got)
	}
	if want := filepath.Join(cwd, "conf", "credentials"); !samePathForTest(t, got, want) {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want %q (relative value resolved against the controller cwd)", got, want)
	}
}

// TestConditionEnvCarriesHTTPCredentialInputs: an http (`bd connect`) store
// authenticates through bd's credential ladder. A gate must get the token
// command (a helper reference) and the CA bundle the controller names, with
// the CA path absolute, but never the raw BEADS_HTTP_TOKEN.
func TestConditionEnvCarriesHTTPCredentialInputs(t *testing.T) {
	want := writeFakeUserCredentials(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv("BEADS_CREDENTIALS_FILE", "")
	t.Setenv("BEADS_HTTP_TOKEN", "beads.example.test=s3cr3t-bearer")
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "beads.example.test=/opt/beads/token-helper")
	t.Setenv("BEADS_HTTP_CA_FILE", "beads.example.test="+filepath.Join("certs", "ca.pem"))

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	if got := lookup["BEADS_HTTP_TOKEN_COMMAND"]; got != "beads.example.test=/opt/beads/token-helper" {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = %q, want the controller's helper", got)
	}
	host, path, ok := strings.Cut(lookup["BEADS_HTTP_CA_FILE"], "=")
	if !ok || host != "beads.example.test" || !samePathForTest(t, path, filepath.Join(cwd, "certs", "ca.pem")) {
		t.Fatalf("BEADS_HTTP_CA_FILE = %q, want beads.example.test=<cwd>/certs/ca.pem", lookup["BEADS_HTTP_CA_FILE"])
	}
	if got := lookup["BEADS_CREDENTIALS_FILE"]; got != want {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want %q", got, want)
	}
	if got, ok := lookup["BEADS_HTTP_TOKEN"]; ok {
		t.Fatalf("BEADS_HTTP_TOKEN = %q crossed the gate sandbox; the raw bearer must not", got)
	}
}

// TestConditionEnvOmitsUnsetHTTPCredentialInputs: nothing is synthesized.
func TestConditionEnvOmitsUnsetHTTPCredentialInputs(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, key := range []string{"BEADS_CREDENTIALS_FILE", "BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		t.Setenv(key, "")
	}

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	for _, key := range []string{"BEADS_CREDENTIALS_FILE", "BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if got, ok := lookup[key]; ok {
			t.Fatalf("%s = %q, want absent when the controller sets none", key, got)
		}
	}
}

// samePathForTest compares two paths after resolving symlinks, so a temp dir
// reached through /private (darwin) or another link still matches.
func samePathForTest(t *testing.T, a, b string) bool {
	t.Helper()
	resolve := func(p string) string {
		dir, base := filepath.Split(p)
		if real, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
			return filepath.Join(real, base)
		}
		return filepath.Clean(p)
	}
	return resolve(a) == resolve(b)
}
