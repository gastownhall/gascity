package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/orders"
)

// The operator's inputs to bd's http credential ladder, in ladder order, as
// the operator would export them. The token command is host-scoped, as bd
// requires; the values are references except the static bearer.
const (
	testHTTPBearer        = "127.0.0.1:29391=s3cr3t-bearer-value"
	testHTTPTokenCommand  = "127.0.0.1:29391=/opt/beads/token-helper --audience gc"
	testHTTPCAFile        = "127.0.0.1=/etc/ssl/beads-ca.pem"
	testHTTPCredsFileName = "operator-credentials"
)

// isolateHTTPCredentialEnv clears every ladder input and points HOME at an
// empty directory, so a test sees only what it sets.
func isolateHTTPCredentialEnv(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range httpBackendCredentialEnvKeys {
		t.Setenv(key, "")
	}
	return home
}

// setOperatorHTTPCredentialEnv exports all four ladder inputs and returns the
// absolute credentials file path it set.
func setOperatorHTTPCredentialEnv(t *testing.T) string {
	t.Helper()
	credsFile := filepath.Join(t.TempDir(), testHTTPCredsFileName)
	t.Setenv("BEADS_HTTP_TOKEN", testHTTPBearer)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testHTTPTokenCommand)
	t.Setenv("BEADS_CREDENTIALS_FILE", credsFile)
	t.Setenv("BEADS_HTTP_CA_FILE", testHTTPCAFile)
	return credsFile
}

func requireOperatorHTTPCredentialEnv(t *testing.T, env map[string]string, credsFile string) {
	t.Helper()
	want := map[string]string{
		"BEADS_HTTP_TOKEN":         testHTTPBearer,
		"BEADS_HTTP_TOKEN_COMMAND": testHTTPTokenCommand,
		"BEADS_CREDENTIALS_FILE":   credsFile,
		"BEADS_HTTP_CA_FILE":       testHTTPCAFile,
	}
	for key, value := range want {
		if got := env[key]; got != value {
			t.Fatalf("%s = %q, want %q (env: %v)", key, got, value, redactedKeys(env))
		}
	}
}

// redactedKeys lists env keys only, so a failing test never prints a value.
func redactedKeys(env map[string]string) []string {
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	return keys
}

func TestHTTPBackendCredentialEnvKeysAreTheLadder(t *testing.T) {
	want := []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_CREDENTIALS_FILE", "BEADS_HTTP_CA_FILE"}
	if strings.Join(httpBackendCredentialEnvKeys, ",") != strings.Join(want, ",") {
		t.Fatalf("httpBackendCredentialEnvKeys = %v, want bd's ladder %v", httpBackendCredentialEnvKeys, want)
	}
}

// Every rung the operator configured reaches the http arm unchanged.
func TestApplyHTTPBackendEnvPassesOperatorLadderThrough(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	env := map[string]string{"GC_DOLT_PORT": "3307"}
	applyHTTPBackendEnv(env)
	requireHTTPBackendEnv(t, env)
	requireOperatorHTTPCredentialEnv(t, env, credsFile)
}

// gc never synthesizes a bearer: with only a token command configured, the
// arm carries the command and no BEADS_HTTP_TOKEN at all.
func TestApplyHTTPBackendEnvNeverSynthesizesBearer(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testHTTPTokenCommand)
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	if got, ok := env["BEADS_HTTP_TOKEN"]; ok {
		t.Fatalf("BEADS_HTTP_TOKEN = %q projected with no operator bearer; gc must never synthesize one", got)
	}
	if got := env["BEADS_HTTP_TOKEN_COMMAND"]; got != testHTTPTokenCommand {
		t.Fatalf("BEADS_HTTP_TOKEN_COMMAND = %q, want the operator's command", got)
	}
	for _, key := range []string{"BEADS_HTTP_CA_FILE"} {
		if got, ok := env[key]; ok {
			t.Fatalf("%s = %q projected though the operator set none", key, got)
		}
	}
	if got := env["BEADS_CREDENTIALS_FILE"]; got != "" {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q with no file anywhere, want empty", got)
	}
}

// A value already in the map (an explicit projection) wins over gc's own
// environment, including BEADS_CREDENTIALS_FILE, which the arm's Dolt clear
// would otherwise drop.
func TestApplyHTTPBackendEnvExplicitValueWins(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setOperatorHTTPCredentialEnv(t)
	explicit := map[string]string{
		"BEADS_HTTP_TOKEN":         "127.0.0.1=explicit-bearer",
		"BEADS_HTTP_TOKEN_COMMAND": "127.0.0.1=/explicit/helper",
		"BEADS_CREDENTIALS_FILE":   "/explicit/credentials",
		"BEADS_HTTP_CA_FILE":       "127.0.0.1=/explicit/ca.pem",
	}
	env := map[string]string{}
	for key, value := range explicit {
		env[key] = value
	}
	applyHTTPBackendEnv(env)
	for key, value := range explicit {
		if got := env[key]; got != value {
			t.Fatalf("%s = %q, want the explicit %q", key, got, value)
		}
	}
}

// With no BEADS_CREDENTIALS_FILE, the arm projects bd's default file resolved
// against gc's own HOME, as an absolute path, so a child running with another
// HOME (a gate runs with HOME=<city>) still reads it.
func TestApplyHTTPBackendEnvResolvesDefaultCredentialsFile(t *testing.T) {
	home := isolateHTTPCredentialEnv(t)
	path := filepath.Join(home, ".config", "beads", "credentials")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[127.0.0.1:29391]\npassword = bearer\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	if got := env["BEADS_CREDENTIALS_FILE"]; got != path {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want bd's default %q", got, path)
	}
	if !filepath.IsAbs(env["BEADS_CREDENTIALS_FILE"]) {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want an absolute path", env["BEADS_CREDENTIALS_FILE"])
	}
}

func TestApplyHTTPBackendEnvAbsolutizesRelativeCredentialsFile(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join("conf", "creds"))
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	got := env["BEADS_CREDENTIALS_FILE"]
	if !filepath.IsAbs(got) || !strings.HasSuffix(got, filepath.Join("conf", "creds")) {
		t.Fatalf("BEADS_CREDENTIALS_FILE = %q, want the operator's relative path made absolute", got)
	}
}

// The bd runtime env (gc bd, the controller's BdStore, exec orders) for an
// http city carries the operator's ladder.
func TestBdRuntimeEnvForHTTPCityCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	requireOperatorHTTPCredentialEnv(t, mustBdRuntimeEnv(t, city), credsFile)
}

// An http rig under a Dolt city: the rig's bd env carries the ladder.
func TestBdRuntimeEnvForHTTPRigCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	city := t.TempDir()
	rig := filepath.Join(city, "frontend")
	writeHTTPScopeMetadata(t, rig)
	env := map[string]string{"GC_DOLT_HOST": "127.0.0.1", "GC_DOLT_PORT": "3307"}
	if applied, err := applyCanonicalScopeBackendEnv(env, city, rig); err != nil || !applied {
		t.Fatalf("applyCanonicalScopeBackendEnv() = (%v, %v), want (true, nil)", applied, err)
	}
	requireOperatorHTTPCredentialEnv(t, env, credsFile)
}

// A bd child's process env: FilterInherited strips every sensitive inherited
// key, so the projected ladder must arrive as overrides; mergeRuntimeEnv keeps
// them. A bearer the arm did not project (a Dolt scope) is still dropped.
func TestMergeRuntimeEnvKeepsProjectedLadderAndDropsUnprojectedBearer(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	inherited := []string{
		"BEADS_HTTP_TOKEN=" + testHTTPBearer,
		"BEADS_HTTP_TOKEN_COMMAND=" + testHTTPTokenCommand,
		"BEADS_CREDENTIALS_FILE=" + credsFile,
		"PATH=/usr/bin",
	}

	httpEnv := map[string]string{}
	applyHTTPBackendEnv(httpEnv)
	merged := envEntriesMap(mergeRuntimeEnv(inherited, httpEnv))
	requireOperatorHTTPCredentialEnv(t, merged, credsFile)

	doltOverrides := map[string]string{"GC_DOLT_PORT": "3307"}
	merged = envEntriesMap(mergeRuntimeEnv(inherited, doltOverrides))
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND"} {
		if got, ok := merged[key]; ok {
			t.Fatalf("%s = %q inherited by a non-http child; FilterInherited must still strip it", key, got)
		}
	}
}

// Agent sessions on an http city carry the ladder (gc hook, gc bd and bd run
// inside the session).
func TestSessionBackendEnvForHTTPCityCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	requireOperatorHTTPCredentialEnv(t, mustSessionBackendEnv(t, city, "", nil), credsFile)
}

// A city-scope session of a city with an http rig can reach that rig's store
// (gc bd --rig, gc hook), so it carries the ladder too; a city with no http
// scope carries none of it.
func TestSessionBackendEnvCarriesLadderOnlyForCitiesWithHTTPScope(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")

	city := t.TempDir()
	plain := mustSessionBackendEnv(t, city, "", nil)
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_HTTP_CA_FILE"} {
		if got, ok := plain[key]; ok {
			t.Fatalf("%s = %q in a session of a city with no http scope", key, got)
		}
	}

	rig := filepath.Join(city, "frontend")
	writeHTTPScopeMetadata(t, rig)
	rigs := []config.Rig{{Name: "frontend", Path: rig}}
	requireOperatorHTTPCredentialEnv(t, mustSessionBackendEnv(t, city, "", rigs), credsFile)
}

// cityRuntimeProcessEnv (provider lifecycle processes) copies the projected
// keys through execProjectedBackendCopyKeys.
func TestExecProjectedBackendCopyKeysCarryHTTPLadder(t *testing.T) {
	keys := execProjectedBackendCopyKeys()
	for _, key := range httpBackendCredentialEnvKeys {
		if !containsString(keys, key) {
			t.Fatalf("execProjectedBackendCopyKeys() lacks %s", key)
		}
	}
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	requireOperatorHTTPCredentialEnv(t, envEntriesMap(mustCityRuntimeProcessEnv(t, city)), credsFile)
}

// Exec orders (gate-sweep runs gc bd) and condition triggers get exactly the
// order env map, so the ladder must be in it.
func TestOrderExecEnvForHTTPCityCarriesOperatorLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	credsFile := setOperatorHTTPCredentialEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	target := execStoreTarget{ScopeRoot: city, ScopeKind: "city", Prefix: "gc"}
	entries, err := orderExecEnvWithError(city, &config.City{}, target, orders.Order{Name: "gate-sweep", Exec: "gc bd list"}, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	requireOperatorHTTPCredentialEnv(t, envEntriesMap(entries), credsFile)
}

// The ladder keys stay sensitive, so captured output that echoes a projected
// value is still masked.
func TestRedactTextMasksProjectedHTTPLadder(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setOperatorHTTPCredentialEnv(t)
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	entries := mergeRuntimeEnv(nil, env)
	for _, key := range []string{"BEADS_HTTP_TOKEN", "BEADS_HTTP_TOKEN_COMMAND", "BEADS_CREDENTIALS_FILE"} {
		if !execenv.IsSensitiveKey(key) {
			t.Fatalf("%s must stay an execenv sensitive key so RedactText masks it", key)
		}
	}
	text := "bd: token helper " + testHTTPTokenCommand + " failed; bearer " + testHTTPBearer +
		"\nBEADS_HTTP_TOKEN=" + testHTTPBearer
	redacted := execenv.RedactText(text, entries)
	for _, secret := range []string{"s3cr3t-bearer-value", "/opt/beads/token-helper"} {
		if strings.Contains(redacted, secret) {
			t.Fatalf("RedactText left %q in %q", secret, redacted)
		}
	}
}
