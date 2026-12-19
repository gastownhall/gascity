package main

import (
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/orders"
)

// The Beads Cloud guide's token command, used literally: it reads $HOME and
// $BEADS_CLOUD_SCOPES when bd runs it (#10101 item 7).
const testCloudTokenCommand = `127.0.0.1:29391=curl -sS -f -X POST https://sts.invalid/key-token -H "@$HOME/.config/beads/beads-cloud.hdr" --data-urlencode "scope=$BEADS_CLOUD_SCOPES"`

const testCloudScopes = "beads:issues.read beads:issues.write"

func setCloudTokenCommandEnv(t *testing.T) {
	t.Helper()
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", testCloudTokenCommand)
	t.Setenv("BEADS_CLOUD_SCOPES", testCloudScopes)
}

// An http scope's bd env carries the variables the operator's token command
// references, and nothing it does not reference.
func TestApplyHTTPBackendEnvForwardsTokenCommandVariables(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setCloudTokenCommandEnv(t)
	t.Setenv("UNREFERENCED_VAR", "x")
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	if got := env["BEADS_CLOUD_SCOPES"]; got != testCloudScopes {
		t.Fatalf("BEADS_CLOUD_SCOPES = %q, want %q", got, testCloudScopes)
	}
	if _, ok := env["UNREFERENCED_VAR"]; ok {
		t.Fatal("UNREFERENCED_VAR forwarded though the command does not reference it")
	}
	if _, ok := env["HOME"]; ok {
		t.Fatal("HOME must not be forwarded as a variable; the child keeps its own")
	}
}

// A value already in the env map wins over gc's ambient value.
func TestApplyHTTPBackendEnvTokenCommandVariableExplicitWins(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setCloudTokenCommandEnv(t)
	env := map[string]string{"BEADS_CLOUD_SCOPES": "beads:issues.read"}
	projectHTTPBackendCredentialEnv(env)
	if got := env["BEADS_CLOUD_SCOPES"]; got != "beads:issues.read" {
		t.Fatalf("BEADS_CLOUD_SCOPES = %q, want the explicit value kept", got)
	}
}

// Without a token command nothing extra is projected: Dolt cities and
// command-less http cities are unchanged.
func TestApplyHTTPBackendEnvWithoutTokenCommandForwardsNothingExtra(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	t.Setenv("BEADS_CLOUD_SCOPES", testCloudScopes)
	env := map[string]string{}
	applyHTTPBackendEnv(env)
	if _, ok := env["BEADS_CLOUD_SCOPES"]; ok {
		t.Fatal("BEADS_CLOUD_SCOPES forwarded without a token command")
	}
}

// Exec orders and process envs copy the referenced variables through the
// projected-key whitelist.
func TestOrderExecEnvForHTTPRigCarriesTokenCommandVariables(t *testing.T) {
	isolateHTTPCredentialEnv(t)
	setCloudTokenCommandEnv(t)
	t.Setenv("GC_BEADS", "bd")
	city := t.TempDir()
	writeHTTPScopeMetadata(t, city)
	target := execStoreTarget{ScopeRoot: city, ScopeKind: "city", Prefix: "gc"}
	entries, err := orderExecEnvWithError(city, &config.City{}, target, orders.Order{Name: "gate-sweep", Exec: "gc bd list"}, nil)
	if err != nil {
		t.Fatalf("orderExecEnvWithError() error = %v", err)
	}
	if got := envEntriesMap(entries)["BEADS_CLOUD_SCOPES"]; got != testCloudScopes {
		t.Fatalf("order env BEADS_CLOUD_SCOPES = %q, want %q", got, testCloudScopes)
	}
	if got := envEntriesMap(mustCityRuntimeProcessEnv(t, city))["BEADS_CLOUD_SCOPES"]; got != testCloudScopes {
		t.Fatalf("process env BEADS_CLOUD_SCOPES = %q, want %q", got, testCloudScopes)
	}
}

// The supervisor unit persists the referenced variables with the command, so
// an installed supervisor does not send an empty scope.
func TestBuildSupervisorServiceDataPersistsTokenCommandVariables(t *testing.T) {
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("GC_HOME", filepath.Join(homeDir, ".gc"))
	t.Setenv("PATH", "/usr/local/bin:/usr/bin:/bin")
	t.Setenv("GC_SUPERVISOR_ENV", "")
	isolateHTTPCredentialEnv(t)
	setCloudTokenCommandEnv(t)

	data, err := buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got := supervisorServiceEnvMap(data.ExtraEnv)
	if got["BEADS_CLOUD_SCOPES"] != testCloudScopes {
		t.Fatalf("ExtraEnv[BEADS_CLOUD_SCOPES] = %q, want %q", got["BEADS_CLOUD_SCOPES"], testCloudScopes)
	}

	// Referenced, but outside the allow-list: never persisted into the unit.
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", `127.0.0.1=curl -u "id:$BEADS_CLOUD_KEY" -x "$HTTPS_PROXY" --data-urlencode "scope=$BEADS_CLOUD_SCOPES" https://x; node $NODE_OPTIONS t.js`)
	t.Setenv("BEADS_CLOUD_KEY", "sk-live-xyz")
	t.Setenv("HTTPS_PROXY", "http://user:pw@proxy:3128")
	t.Setenv("NODE_OPTIONS", "--require /tmp/x.js")
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	got = supervisorServiceEnvMap(data.ExtraEnv)
	for _, key := range []string{"BEADS_CLOUD_KEY", "HTTPS_PROXY", "NODE_OPTIONS"} {
		if _, ok := got[key]; ok {
			t.Errorf("ExtraEnv persisted %s, which is outside the token-command allow-list", key)
		}
	}
	if got["BEADS_CLOUD_SCOPES"] != testCloudScopes {
		t.Fatalf("ExtraEnv[BEADS_CLOUD_SCOPES] = %q, want %q", got["BEADS_CLOUD_SCOPES"], testCloudScopes)
	}

	// Not referenced by the command: not persisted.
	t.Setenv("BEADS_HTTP_TOKEN_COMMAND", "127.0.0.1=/opt/helper")
	data, err = buildSupervisorServiceData()
	if err != nil {
		t.Fatalf("buildSupervisorServiceData: %v", err)
	}
	if value, ok := supervisorServiceEnvMap(data.ExtraEnv)["BEADS_CLOUD_SCOPES"]; ok {
		t.Fatalf("ExtraEnv[BEADS_CLOUD_SCOPES] = %q persisted though no command references it", value)
	}
}
