package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/orders"
)

// The controller's inputs to bd's http credential ladder, as an operator would
// export them before `gc start`. The token command and CA bundle are
// host-scoped, as bd requires.
const (
	testLibraryHTTPBearer       = "beads.example.test=s3cr3t-bearer-value"
	testLibraryHTTPTokenCommand = "beads.example.test=/opt/beads/token-helper --audience gc"
	testLibraryHTTPCAHost       = "beads.example.test"
)

// libraryBackendCredentialTestKeys are every key this projection may touch.
var libraryBackendCredentialTestKeys = []string{
	"BEADS_CREDENTIALS_FILE",
	"BEADS_HTTP_TOKEN",
	"BEADS_HTTP_TOKEN_COMMAND",
	"BEADS_HTTP_CA_FILE",
}

// isolateLibraryBackendCredentialEnv clears every ladder input, points HOME at
// an empty directory and moves the test into a fresh working directory, so a
// test sees only what it sets. It returns (home, cwd).
func isolateLibraryBackendCredentialEnv(t *testing.T) (string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GC_SUPERVISOR_ENV", "")
	for _, key := range libraryBackendCredentialTestKeys {
		t.Setenv(key, "")
	}
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	return home, cwd
}

// setRelativeLibraryBackendCredentialEnv exports all four ladder inputs, with
// the two paths relative to the controller's working directory, and returns
// the absolute values the projection must carry for them.
func setRelativeLibraryBackendCredentialEnv(t *testing.T, cwd string) (credsFile, caFile string) {
	t.Helper()
	t.Setenv("BEADS_HTTP_TOKEN", testLibraryHTTPBearer)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testLibraryHTTPTokenCommand)
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "credentials"))
	t.Setenv("BEADS_HTTP_CA_FILE", testLibraryHTTPCAHost+"="+filepath.Join("certs", "ca.pem"))
	return filepath.Join(cwd, "conf", "credentials"), testLibraryHTTPCAHost + "=" + filepath.Join(cwd, "certs", "ca.pem")
}

// writeDefaultBeadsCredentials plants bd's default credentials file under home.
func writeDefaultBeadsCredentials(t *testing.T, home string) string {
	t.Helper()
	path := filepath.Join(home, ".config", "beads", "credentials")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[beads.example.test:443]\npassword = bearer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeLibraryBackendRig writes, under cityPath, a rig whose own metadata
// names the http library backend (registered for the test).
func writeLibraryBackendRig(t *testing.T, cityPath string) string {
	t.Helper()
	registerLibraryBackendForTest(t, "http")
	rigPath := filepath.Join(cityPath, "frontend")
	if err := os.MkdirAll(filepath.Join(rigPath, ".beads"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"metadata.json":    convertedHTTPMetadata,
		"http_target.json": convertedHTTPTarget,
	} {
		if err := os.WriteFile(filepath.Join(rigPath, ".beads", name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return rigPath
}

// envKeysOnly lists keys only, so a failing assertion never prints a value.
func envKeysOnly(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	return keys
}

func requireLibraryBackendCredentialEnv(t *testing.T, env map[string]string, want map[string]string) {
	t.Helper()
	for key, value := range want {
		if got := env[key]; got != value {
			t.Fatalf("%s = %q, want %q (keys: %v)", key, got, value, envKeysOnly(env))
		}
	}
}

// A session of a city whose own scope is the http library backend gets the
// controller's ladder: the two paths absolute against the controller cwd, the
// token command as set, and the raw token because the controller holds it.
func TestSessionBackendEnvForLibraryBackendCityCarriesHTTPCredentialInputs(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	credsFile, caFile := setRelativeLibraryBackendCredentialEnv(t, cwd)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)

	requireLibraryBackendCredentialEnv(t, mustSessionBackendEnv(t, cityPath, "", nil), map[string]string{
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_TOKEN_COMMAND": testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":       caFile,
		"BEADS_HTTP_TOKEN":         testLibraryHTTPBearer,
	})
}

// With no BEADS_CREDENTIALS_FILE, a session of an http city names bd's
// default file, absolute, but only once that file exists; and a controller
// without BEADS_HTTP_TOKEN never hands one to a session.
func TestSessionBackendEnvForLibraryBackendCityProjectsDefaultCredentialsFileOnlyWhenItExists(t *testing.T) {
	home, _ := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testLibraryHTTPTokenCommand)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)

	env := mustSessionBackendEnv(t, cityPath, "", nil)
	if got := env["BEADS_CREDENTIALS_FILE"]; got != "" {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q with no credentials file anywhere, want empty", got)
	}
	if got := env["BEADS_HTTP_TOKEN"]; got != "" {
		t.Fatalf("BEADS_HTTP_TOKEN = %q in a session though the controller holds none", got)
	}

	path := writeDefaultBeadsCredentials(t, home)
	env = mustSessionBackendEnv(t, cityPath, "", nil)
	if got := env["BEADS_CREDENTIALS_FILE"]; got != path || !filepath.IsAbs(got) {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want bd's default %q", got, path)
	}
	if got := env["BEADS_HTTP_TOKEN_COMMAND"]; got != testLibraryHTTPTokenCommand {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = %q, want the controller's helper", got)
	}
}

// A city-scope session of a Dolt city with an http rig reaches that rig's
// store (gc bd --rig, gc hook), so it carries the ladder too, as does the
// rig's own session.
func TestSessionBackendEnvForCityWithLibraryBackendRigCarriesHTTPCredentialInputs(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	credsFile, caFile := setRelativeLibraryBackendCredentialEnv(t, cwd)
	t.Setenv("GC_BEADS", "bd")
	cityPath := t.TempDir()
	rigPath := writeLibraryBackendRig(t, cityPath)
	rigs := []config.Rig{{Name: "frontend", Path: rigPath}}
	want := map[string]string{
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_TOKEN_COMMAND": testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":       caFile,
		"BEADS_HTTP_TOKEN":         testLibraryHTTPBearer,
	}

	requireLibraryBackendCredentialEnv(t, mustSessionBackendEnv(t, cityPath, "", rigs), want)
	requireLibraryBackendCredentialEnv(t, mustSessionBackendEnv(t, cityPath, rigPath, rigs), want)
}

// Regression pin: a city with no library-extension scope gets exactly the
// session env it got before, whatever http inputs the controller holds and
// whether or not bd's default credentials file exists.
func TestSessionBackendEnvForNonLibraryCityIsUnchangedByHTTPCredentialInputs(t *testing.T) {
	home, _ := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	registerLibraryBackendForTest(t, "http")
	cityPath := t.TempDir()
	rigPath := filepath.Join(cityPath, "backend")
	if err := os.MkdirAll(rigPath, 0o700); err != nil {
		t.Fatal(err)
	}
	rigs := []config.Rig{{Name: "backend", Path: rigPath}}

	baseline := mustSessionBackendEnv(t, cityPath, "", rigs)
	rigBaseline := mustSessionBackendEnv(t, cityPath, rigPath, rigs)

	writeDefaultBeadsCredentials(t, home)
	t.Setenv("BEADS_HTTP_TOKEN", testLibraryHTTPBearer)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testLibraryHTTPTokenCommand)
	t.Setenv("BEADS_HTTP_CA_FILE", testLibraryHTTPCAHost+"=/etc/ssl/beads-ca.pem")

	if got := mustSessionBackendEnv(t, cityPath, "", rigs); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("city session env changed for a non-http city:\n got keys %v\nwant keys %v", envKeysOnly(got), envKeysOnly(baseline))
	}
	if got := mustSessionBackendEnv(t, cityPath, rigPath, rigs); !reflect.DeepEqual(got, rigBaseline) {
		t.Fatalf("rig session env changed for a non-http city:\n got keys %v\nwant keys %v", envKeysOnly(got), envKeysOnly(rigBaseline))
	}
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if got, ok := baseline[key]; ok {
			t.Fatalf("%s = %q in a session of a non-http city", key, got)
		}
	}
}

// Exec orders (and their condition checks) of an http city get the two paths
// absolute, alongside the token command #10173 already carries.
func TestOrderExecEnvForLibraryBackendCityCarriesAbsoluteHTTPCredentialPaths(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	credsFile, caFile := setRelativeLibraryBackendCredentialEnv(t, cwd)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BEADS_ACTOR", "")
	cityPath := writeLibraryBackendScope(t)
	target := execStoreTarget{ScopeRoot: cityPath, ScopeKind: "city", Prefix: "demo"}

	entries, err := orderExecEnvWithError(cityPath, &config.City{}, target, orders.Order{Name: "gate-sweep", Exec: "gc bd list"}, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	requireLibraryBackendCredentialEnv(t, envEntriesMap(entries), map[string]string{
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_TOKEN_COMMAND": testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":       caFile,
	})
}

// The gate sandbox probe reproduces the gate env, so it now carries the token
// command and the CA bundle, and the doctor stops naming the token command as
// a key the gate cannot see. The raw bearer never crosses into a gate.
func TestGateSandboxEnvCarriesHTTPCredentialInputs(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	credsFile, caFile := setRelativeLibraryBackendCredentialEnv(t, cwd)
	cityPath := t.TempDir()

	env := mustGateSandboxEnv(t, cityPath)
	lookup := envEntriesMap(env)
	requireLibraryBackendCredentialEnv(t, lookup, map[string]string{
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_TOKEN_COMMAND": testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":       caFile,
	})
	if got, ok := lookup["BEADS_HTTP_TOKEN"]; ok {
		t.Fatalf("BEADS_HTTP_TOKEN = %q in the gate env; the raw bearer must not cross the sandbox", got)
	}
	for _, key := range gateSandboxControllerOnlyKeys(lookup) {
		if key == beadsHTTPTokenCommandEnv {
			t.Fatalf("doctor still names %s as not threaded into the gate env", key)
		}
	}
}

// The projected values stay under keys execenv treats as sensitive, so
// captured output that echoes one is masked.
func TestRedactTextMasksProjectedHTTPCredentialInputs(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	setRelativeLibraryBackendCredentialEnv(t, cwd)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)
	env := mustSessionBackendEnv(t, cityPath, "", nil)
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_CREDENTIALS_FILE"} {
		if !execenv.IsSensitiveKey(key) {
			t.Fatalf("%s must stay an execenv sensitive key so RedactText masks it", key)
		}
	}
	text := "bd: token helper " + testLibraryHTTPTokenCommand + " failed; bearer " + testLibraryHTTPBearer
	redacted := execenv.RedactText(text, mergeRuntimeEnv(nil, env))
	for _, secret := range []string{"s3cr3t-bearer-value", "/opt/beads/token-helper"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("RedactText left %q in the output", secret)
		}
	}
}

// A value already in the map wins over the controller's; a path already there
// is only made absolute. Without includeToken no bearer is carried.
func TestProjectLibraryBackendCredentialEnvExplicitValueWins(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	setRelativeLibraryBackendCredentialEnv(t, cwd)
	env := map[string]string{
		"BEADS_CREDENTIALS_FILE":   "explicit-credentials",
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.test=/explicit/helper",
		"BEADS_HTTP_CA_FILE":       "beads.example.test=/explicit/ca.pem",
	}
	projectLibraryBackendCredentialEnv(env, false)
	requireLibraryBackendCredentialEnv(t, env, map[string]string{
		"BEADS_CREDENTIALS_FILE":   filepath.Join(cwd, "explicit-credentials"),
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.test=/explicit/helper",
		"BEADS_HTTP_CA_FILE":       "beads.example.test=/explicit/ca.pem",
	})
	if got, ok := env["BEADS_HTTP_TOKEN"]; ok {
		t.Fatalf("BEADS_HTTP_TOKEN = %q projected without includeToken", got)
	}
}

// An operator's own session env layer for an http-only key wins over the
// controller's projected value, because the backend env merges last.
func TestWithholdOperatorSetLibraryBackendEnv(t *testing.T) {
	backend := map[string]string{
		"BEADS_HTTP_TOKEN_COMMAND": testLibraryHTTPTokenCommand,
		"BEADS_HTTP_CA_FILE":       "beads.example.test=/controller/ca.pem",
		"BEADS_HTTP_TOKEN":         testLibraryHTTPBearer,
		"BEADS_CREDENTIALS_FILE":   "/controller/credentials",
	}
	workspace := map[string]string{"BEADS_HTTP_TOKEN_COMMAND": "beads.example.test=/workspace/helper"}
	agent := map[string]string{"BEADS_HTTP_CA_FILE": "beads.example.test=/agent/ca.pem", "BEADS_HTTP_TOKEN": ""}
	withholdOperatorSetLibraryBackendEnv(backend, workspace, nil, agent)
	for _, key := range []string{"BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if _, ok := backend[key]; ok {
			t.Fatalf("%s kept in the backend env though an operator layer sets it", key)
		}
	}
	if backend["BEADS_HTTP_TOKEN"] != testLibraryHTTPBearer || backend["BEADS_CREDENTIALS_FILE"] != "/controller/credentials" {
		t.Fatalf("backend env lost a key no operator layer set (keys: %v)", envKeysOnly(backend))
	}
}
