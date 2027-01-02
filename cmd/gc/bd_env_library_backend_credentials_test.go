package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/fsys"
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
	"BEADS_HTTP_ALLOW_INSECURE",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
}

// testLibraryHTTPProxy is a proxy URL with credentials in it, which is why
// the unit file that may persist it stays 0600.
const testLibraryHTTPProxy = "http://proxyuser:proxypass@proxy.example.test:3128"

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
// the values the projection must carry for them: the credentials file made
// absolute, the CA value unchanged (bd refuses a relative CA path itself, and
// gc's children must not accept what the operator's own bd refuses).
func setRelativeLibraryBackendCredentialEnv(t *testing.T, cwd string) (credsFile, caFile string) {
	t.Helper()
	t.Setenv("BEADS_HTTP_TOKEN", testLibraryHTTPBearer)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testLibraryHTTPTokenCommand)
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "credentials"))
	t.Setenv("BEADS_HTTP_CA_FILE", testLibraryHTTPCAHost+"="+filepath.Join("certs", "ca.pem"))
	return filepath.Join(cwd, "conf", "credentials"), testLibraryHTTPCAHost + "=" + filepath.Join("certs", "ca.pem")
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
// controller's ladder: the credentials file absolute against the controller
// cwd, the CA value and token command as set, and the raw token because the
// controller holds it.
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
	t.Setenv("BEADS_HTTP_ALLOW_INSECURE", "1")
	t.Setenv("HTTPS_PROXY", testLibraryHTTPProxy)
	t.Setenv("no_proxy", "localhost")

	if got := mustSessionBackendEnv(t, cityPath, "", rigs); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("city session env changed for a non-http city:\n got keys %v\nwant keys %v", envKeysOnly(got), envKeysOnly(baseline))
	}
	if got := mustSessionBackendEnv(t, cityPath, rigPath, rigs); !reflect.DeepEqual(got, rigBaseline) {
		t.Fatalf("rig session env changed for a non-http city:\n got keys %v\nwant keys %v", envKeysOnly(got), envKeysOnly(rigBaseline))
	}
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE", "BEADS_HTTP_ALLOW_INSECURE", "HTTPS_PROXY", "no_proxy"} {
		if got, ok := baseline[key]; ok {
			t.Fatalf("%s = %q in a session of a non-http city", key, got)
		}
	}
}

// Exec orders (and their condition checks) of an http city get the
// credentials file absolute, alongside the token command #10173 already
// carries; the CA value reaches them unchanged.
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
	})
	// The exec runner overlays the order env on its own inherited env, which
	// carries the CA value (no sensitive marker) as set.
	requireLibraryBackendCredentialEnv(t, envEntriesMap(mergeOrderExecEnv(os.Environ(), entries)), map[string]string{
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

// A value already in the map wins over the controller's, and a credentials
// file already there is only made absolute.
func TestProjectLibraryBackendSessionEnvExplicitValueWins(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	setRelativeLibraryBackendCredentialEnv(t, cwd)
	env := map[string]string{
		"BEADS_CREDENTIALS_FILE":   "explicit-credentials",
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.test=/explicit/helper",
		"BEADS_HTTP_CA_FILE":       "beads.example.test=/explicit/ca.pem",
	}
	projectLibraryBackendSessionEnv(env)
	requireLibraryBackendCredentialEnv(t, env, map[string]string{
		"BEADS_CREDENTIALS_FILE":   filepath.Join(cwd, "explicit-credentials"),
		"BEADS_HTTP_TOKEN_COMMAND": "beads.example.test=/explicit/helper",
		"BEADS_HTTP_CA_FILE":       "beads.example.test=/explicit/ca.pem",
		"BEADS_HTTP_TOKEN":         testLibraryHTTPBearer,
	})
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

// Stale-rung pinning: bd's ladder puts BEADS_HTTP_TOKEN and
// BEADS_HTTP_TOKEN_COMMAND above the credentials file, and a stale copy the
// controller no longer holds survives in tmux's global env, in sessions that
// outlived a supervisor restart, and in older units. A session of an http
// city therefore pins every ladder key the controller does not hold to "",
// which tmux turns into an unset, and always names the controller's
// credentials file ("" when it has none).
func TestSessionBackendEnvForLibraryBackendCityPinsLadderKeysTheControllerDoesNotHold(t *testing.T) {
	isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)

	env := mustSessionBackendEnv(t, cityPath, "", nil)
	for _, key := range []string{
		"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE",
		"BEADS_HTTP_ALLOW_INSECURE", "BEADS_CREDENTIALS_FILE",
	} {
		if got, ok := env[key]; !ok || got != "" {
			t.Fatalf("%s = (%q, present=%v), want pinned to \"\" so a stale inherited copy is unset", key, got, ok)
		}
	}
	// Proxies are not ladder keys: an absent controller proxy is not pinned.
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "no_proxy"} {
		if got, ok := env[key]; ok {
			t.Fatalf("%s = %q pinned in the session; only ladder keys are pinned", key, got)
		}
	}
}

// The in-process client and the token request read the proxy keys and
// BEADS_HTTP_ALLOW_INSECURE from env, so an http city's sessions get the
// controller's values, upper and lower case.
func TestSessionBackendEnvForLibraryBackendCityCarriesProxyAndAllowInsecure(t *testing.T) {
	isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	want := map[string]string{
		"BEADS_HTTP_ALLOW_INSECURE": "1",
		"HTTPS_PROXY":               testLibraryHTTPProxy,
		"http_proxy":                testLibraryHTTPProxy,
		"NO_PROXY":                  "localhost,127.0.0.1",
		"no_proxy":                  "localhost",
	}
	for key, value := range want {
		t.Setenv(key, value)
	}
	cityPath := writeLibraryBackendScope(t)

	requireLibraryBackendCredentialEnv(t, mustSessionBackendEnv(t, cityPath, "", nil), want)
}

func resolveTemplateForLibraryBackendCity(t *testing.T, cityPath string, workspaceEnv map[string]string, stderr io.Writer) TemplateParams {
	t.Helper()
	params := &agentBuildParams{
		cityName:   "http-city",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Provider: "copilot", Env: workspaceEnv},
		providers:  builtinProviderAliasesForTest("copilot"),
		lookPath:   func(name string) (string, error) { return filepath.Join("/usr/bin", name), nil },
		fs:         fsys.OSFS{},
		beaconTime: time.Unix(0, 0),
		beadNames:  make(map[string]string),
		stderr:     stderr,
	}
	agentCfg := &config.Agent{Name: "worker", Provider: "copilot"}
	tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	return tp
}

// End to end through resolveTemplate: the pinned "" survives the env merge,
// so tmux unsets a stale BEADS_HTTP_TOKEN_COMMAND, while an operator's own
// [workspace.env] value for an http-only key still wins.
func TestResolveTemplateForLibraryBackendCityPinsStaleTokenCommand(t *testing.T) {
	isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)

	tp := resolveTemplateForLibraryBackendCity(t, cityPath, nil, io.Discard)
	if got, ok := tp.Env["BEADS_HTTP_TOKEN_COMMAND"]; !ok || got != "" {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = (%q, present=%v), want pinned to \"\"", got, ok)
	}

	tp = resolveTemplateForLibraryBackendCity(t, cityPath, map[string]string{"BEADS_HTTP_CA_FILE": "beads.example.test=/workspace/ca.pem"}, io.Discard)
	if got := tp.Env["BEADS_HTTP_CA_FILE"]; got != "beads.example.test=/workspace/ca.pem" {
		t.Fatalf("BEADS_HTTP_CA_FILE = %q, want the operator's [workspace.env] value", got)
	}
}

// The supervisor is one process with one ambient ladder, so a per-city
// [workspace.env] BEADS_CREDENTIALS_FILE would reach sessions but never the
// in-process client. In an http city the controller's absolute value wins in
// sessions, and gc warns once per city.
func TestResolveTemplateForLibraryBackendCityControllerCredentialsFileWinsAndWarnsOnce(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	credsFile, _ := setRelativeLibraryBackendCredentialEnv(t, cwd)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)
	t.Cleanup(func() { libraryBackendCredentialsFileWarned.Delete(cityPath) })
	workspaceEnv := map[string]string{"BEADS_CREDENTIALS_FILE": "/workspace/credentials"}

	var stderr strings.Builder
	for i := 0; i < 2; i++ {
		tp := resolveTemplateForLibraryBackendCity(t, cityPath, workspaceEnv, &stderr)
		if got := tp.Env["BEADS_CREDENTIALS_FILE"]; got != credsFile {
			t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want the controller's %q over [workspace.env]", got, credsFile)
		}
	}
	if n := strings.Count(stderr.String(), "gc: warning: city "); n != 1 {
		t.Fatalf("warning printed %d times, want once per city:\n%s", n, stderr.String())
	}
	// Sessions on a remote box do get the operator's value (the controller's
	// file is not there), so the warning must not tell every operator to move
	// it to the controller's environment.
	if !strings.Contains(stderr.String(), "Only sessions whose boxes run elsewhere (k8s and ssh sessions, and exec runtimes that do not declare their boxes local) use the value you set") {
		t.Fatalf("the warning does not name the remote sessions that use the operator's value:\n%s", stderr.String())
	}

	// A non-http city that sets one is not warned about.
	plain := t.TempDir()
	t.Cleanup(func() { libraryBackendCredentialsFileWarned.Delete(plain) })
	stderr.Reset()
	resolveTemplateForLibraryBackendCity(t, plain, workspaceEnv, &stderr)
	if strings.Contains(stderr.String(), "BEADS_CREDENTIALS_FILE") {
		t.Fatalf("non-http city warned: %s", stderr.String())
	}
}

// The hook's work query and its claim run exactly mergeRuntimeEnv(os.Environ(),
// hookQueryEnv): FilterInherited drops TOKEN/CREDENTIAL-marked keys, so the
// credentials file must arrive as an override and the token command through
// the passthrough set; the CA value, BEADS_HTTP_ALLOW_INSECURE and the proxy
// keys carry no marker and are inherited.
func TestHookQueryAndClaimEnvForLibraryBackendCityKeepHTTPCredentialInputs(t *testing.T) {
	home, cwd := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	cityPath := writeLibraryBackendScope(t)
	cfg := &config.City{Workspace: config.Workspace{Name: "http-city"}}
	agent := &config.Agent{Name: "worker"}

	for _, tc := range []struct {
		name string
		set  func() string
	}{
		{name: "relative override", set: func() string {
			credsFile, _ := setRelativeLibraryBackendCredentialEnv(t, cwd)
			return credsFile
		}},
		{name: "default file", set: func() string {
			t.Setenv("BEADS_CREDENTIALS_FILE", "")
			return writeDefaultBeadsCredentials(t, home)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			credsFile := tc.set()
			t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testLibraryHTTPTokenCommand)
			t.Setenv("BEADS_HTTP_CA_FILE", testLibraryHTTPCAHost+"=/etc/ssl/beads-ca.pem")
			t.Setenv("BEADS_HTTP_ALLOW_INSECURE", "1")
			t.Setenv("HTTPS_PROXY", testLibraryHTTPProxy)
			t.Setenv("no_proxy", "localhost")
			overrides, err := hookQueryEnv(cityPath, cfg, agent)
			if err != nil {
				t.Fatalf("hookQueryEnv: %v", err)
			}
			queryEnv := mergeRuntimeEnv(os.Environ(), overrides)
			want := map[string]string{
				"BEADS_CREDENTIALS_FILE":    credsFile,
				"BEADS_HTTP_TOKEN_COMMAND":  testLibraryHTTPTokenCommand,
				"BEADS_HTTP_CA_FILE":        testLibraryHTTPCAHost + "=/etc/ssl/beads-ca.pem",
				"BEADS_HTTP_ALLOW_INSECURE": "1",
				"HTTPS_PROXY":               testLibraryHTTPProxy,
				"no_proxy":                  "localhost",
			}
			requireLibraryBackendCredentialEnv(t, envEntriesMap(queryEnv), want)
			requireLibraryBackendCredentialEnv(t, hookClaimEnvMap(queryEnv, cityPath, "worker"), want)
		})
	}
}

// Gates of an http city get the proxy keys and BEADS_HTTP_ALLOW_INSECURE; a
// non-http city's gate env does not change.
func TestGateSandboxEnvCarriesProxyAndAllowInsecureOnlyForLibraryBackendCity(t *testing.T) {
	isolateLibraryBackendCredentialEnv(t)
	want := map[string]string{
		"BEADS_HTTP_ALLOW_INSECURE": "1",
		"HTTPS_PROXY":               testLibraryHTTPProxy,
		"no_proxy":                  "localhost",
	}
	plain := t.TempDir()
	baseline := mustGateSandboxEnv(t, plain)
	for key, value := range want {
		t.Setenv(key, value)
	}
	if got := mustGateSandboxEnv(t, plain); !reflect.DeepEqual(got, baseline) {
		t.Fatalf("gate env of a non-http city changed with proxy/insecure inputs set")
	}
	cityPath := writeLibraryBackendScope(t)
	requireLibraryBackendCredentialEnv(t, envEntriesMap(mustGateSandboxEnv(t, cityPath)), want)
}

// Every bd gc runs for an http city through the city runner (the complete
// binding branch: native_transport=off, the bd-hooks BdStore, preflight bd
// context, convoy dispatch, snapshot, reaper, doctor) names the controller's
// absolute credentials file, for a relative ambient value and for bd's
// default file alike.
func TestBdCommandRunnerForLibraryBackendCityPassesAbsoluteCredentialsFile(t *testing.T) {
	home, cwd := isolateLibraryBackendCredentialEnv(t)
	cityPath := writeLibraryBackendScope(t)
	childCredentialsFile := func(t *testing.T) string {
		t.Helper()
		out, err := bdCommandRunnerForCity(cityPath)(cityPath, "sh", "-c", "env")
		if err != nil {
			t.Fatalf("city bd command runner: %v\n%s", err, out)
		}
		return envEntriesMap(strings.Split(string(out), "\n"))["BEADS_CREDENTIALS_FILE"]
	}

	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "credentials"))
	if got, want := childCredentialsFile(t), filepath.Join(cwd, "conf", "credentials"); got != want {
		t.Fatalf("bd child BEADS_CREDENTIALS_FILE = %q, want the relative ambient value made absolute %q", got, want)
	}

	t.Setenv("BEADS_CREDENTIALS_FILE", "")
	path := writeDefaultBeadsCredentials(t, home)
	if got := childCredentialsFile(t); got != path {
		t.Fatalf("bd child BEADS_CREDENTIALS_FILE = %q, want bd's default %q", got, path)
	}
}

// A Dolt-projected scope (for example a rig with no gc scope config of its
// own, which falls back to the city's Dolt projection) forwards the operator's
// BEADS_CREDENTIALS_FILE override absolute, so the bd child, which runs in
// another directory, reads the same file gc resolved the password from.
func TestApplyResolvedDoltAuthEnvForwardsAbsoluteCredentialsFile(t *testing.T) {
	_, cwd := isolateLibraryBackendCredentialEnv(t)
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "credentials"))
	env := map[string]string{"GC_DOLT_HOST": "127.0.0.1", "GC_DOLT_PORT": "3307"}

	applyResolvedDoltAuthEnv(env, t.TempDir(), "root")

	if got, want := env["BEADS_CREDENTIALS_FILE"], filepath.Join(cwd, "conf", "credentials"); got != want {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want %q", got, want)
	}
}

func TestWorkerResumeLibraryBackendOperatorEnvPrecedence(t *testing.T) {
	isolateLibraryBackendCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	t.Setenv("BEADS_HTTP_CA_FILE", "beads.example.test=/controller/ca.pem")
	cityPath := writeLibraryBackendScope(t)
	cfg := &config.City{
		Workspace: config.Workspace{Name: "http-city", Env: map[string]string{"BEADS_HTTP_CA_FILE": "beads.example.test=/workspace/ca.pem"}},
		Providers: config.BuiltinProviders(),
		Agents:    []config.Agent{{Name: "worker", Provider: "copilot"}},
	}
	resolved, err := config.ResolveProvider(&cfg.Agents[0], &cfg.Workspace, cfg.Providers, func(name string) (string, error) { return filepath.Join("/usr/bin", name), nil })
	if err != nil {
		t.Fatal(err)
	}
	env, finalize := workerSessionEnvParts(cityPath, cfg, resolved, "worker", "worker", "")
	if finalize == nil {
		t.Fatal("missing scope finalizer")
	}
	startEnv, err := finalize(env)
	if err != nil {
		t.Fatal(err)
	}
	if got := startEnv["BEADS_HTTP_CA_FILE"]; got != "beads.example.test=/workspace/ca.pem" {
		t.Fatalf("resume CA = %q, want workspace value", got)
	}
}
