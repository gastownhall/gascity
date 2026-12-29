package convergence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	beadsbackend "github.com/steveyegge/beads/backend"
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
// command (a helper reference) and the CA bundle the controller names, but
// never the raw BEADS_HTTP_TOKEN.
func TestConditionEnvCarriesHTTPCredentialInputs(t *testing.T) {
	want := writeFakeUserCredentials(t)
	t.Chdir(t.TempDir())
	t.Setenv("BEADS_CREDENTIALS_FILE", "")
	t.Setenv("BEADS_HTTP_TOKEN", "beads.example.test=s3cr3t-bearer")
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "beads.example.test=/opt/beads/token-helper")
	t.Setenv("BEADS_HTTP_CA_FILE", "beads.example.test="+filepath.Join("certs", "ca.pem"))

	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: "/city"})

	if got := lookup["BEADS_HTTP_TOKEN_COMMAND"]; got != "beads.example.test=/opt/beads/token-helper" {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = %q, want the controller's helper", got)
	}
	// Passed through unchanged: bd refuses a relative CA path itself, and a
	// gate must not accept what the operator's own bd refuses.
	if got, want := lookup["BEADS_HTTP_CA_FILE"], "beads.example.test="+filepath.Join("certs", "ca.pem"); got != want {
		t.Fatalf("BEADS_HTTP_CA_FILE = %q, want %q unchanged", got, want)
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
		if resolved, err := filepath.EvalSymlinks(filepath.Clean(dir)); err == nil {
			return filepath.Join(resolved, base)
		}
		return filepath.Clean(p)
	}
	return resolve(a) == resolve(b)
}

// writeLibraryBackendStore registers the http backend with the linked beads
// library for the test and writes a store whose metadata names it.
func writeLibraryBackendStore(t *testing.T) string {
	t.Helper()
	if !beadsbackend.Registered("http") {
		refuse := func(context.Context, string) (beadsbackend.DoltStorage, error) {
			return nil, errors.New("test backend does not open")
		}
		beadsbackend.Register("http", beadsbackend.Backend{Open: refuse, OpenReadOnly: refuse})
		t.Cleanup(func() { beadsbackend.Deregister("http") })
	}
	store := t.TempDir()
	if err := os.MkdirAll(filepath.Join(store, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(store, ".beads", "metadata.json"), []byte(`{"database":"dolt","backend":"http"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	return store
}

// TestConditionEnvCarriesProxyAndAllowInsecureForLibraryBackendStore: the
// http client a gate's bd builds reads the proxy keys and
// BEADS_HTTP_ALLOW_INSECURE from env, so a gate on an http store gets them;
// a gate on any other store does not.
func TestConditionEnvCarriesProxyAndAllowInsecureForLibraryBackendStore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	want := map[string]string{
		"BEADS_HTTP_ALLOW_INSECURE": "1",
		"HTTP_PROXY":                "http://u:p@proxy.example.test:3128",
		"HTTPS_PROXY":               "http://u:p@proxy.example.test:3128",
		"NO_PROXY":                  "localhost",
		"http_proxy":                "http://u:p@proxy.example.test:3128",
		"https_proxy":               "http://u:p@proxy.example.test:3128",
		"no_proxy":                  "localhost",
	}
	for key, value := range want {
		t.Setenv(key, value)
	}

	plain := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: t.TempDir()})
	for key := range want {
		if got, ok := plain[key]; ok {
			t.Fatalf("%s = %q in the gate env of a non-http store", key, got)
		}
	}

	city := t.TempDir()
	store := writeLibraryBackendStore(t)
	lookup := environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: city, StorePath: store})
	for key, value := range want {
		if got := lookup[key]; got != value {
			t.Fatalf("%s = %q, want %q for a gate on an http store", key, got, value)
		}
	}
	// The city's own scope counts too (a gate with no separate store path).
	lookup = environLookup(t, ConditionEnv{BeadID: "bead-1", CityPath: store})
	if got := lookup["HTTPS_PROXY"]; got != want["HTTPS_PROXY"] {
		t.Fatalf("HTTPS_PROXY = %q, want it for an http city scope", got)
	}
}
