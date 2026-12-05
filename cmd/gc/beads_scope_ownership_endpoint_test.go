package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// A `gc init --beads-target external` that dies after journaling its pending
// record used to strand the city: the endpoint lived only in the failed
// process, so every retry died inside the provider adapter for want of it. The
// pending record now carries the endpoint, and a retry in a fresh process
// recovers it.
func TestPendingExternalProviderScopeRecoversItsEndpointFromTheJournal(t *testing.T) {
	for _, transport := range []string{"direct", "proxied"} {
		t.Run(transport, func(t *testing.T) {
			city := t.TempDir()
			logPath := filepath.Join(city, "provider-ops")
			script := filepath.Join(city, "gc-beads-bd.sh")
			recorder := "#!/bin/sh\nprintf '%s|%s|%s|%s\\n' \"$*\" \"${GC_DOLT_HOST:-}${GC_BEADS_PROXY_EXTERNAL_HOST:-}\" \"${GC_DOLT_PORT:-}${GC_BEADS_PROXY_EXTERNAL_PORT:-}\" \"${GC_BEADS_TARGET:-}\" >> \"$GC_TEST_PROVIDER_LOG\"\n"
			if err := os.WriteFile(script, []byte(recorder), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GC_TEST_PROVIDER_LOG", logPath)
			if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}

			// First attempt: journal the pending record with its endpoint, then
			// lose the process-local registration the way a crash would.
			opts := hostedDoltInitOptions{Transport: transport, Target: "external", Host: "db.example.test", Port: "4406", Database: "bd_external", ProjectID: "project"}
			if err := persistFreshProviderOwnership(city, opts); err != nil {
				t.Fatalf("persistFreshProviderOwnership: %v", err)
			}
			selectorExternalInitOptions.Delete(normalizePathForCompare(city))
			clearCityDoltConfig(city)
			t.Cleanup(func() {
				selectorExternalInitOptions.Delete(normalizePathForCompare(city))
				clearCityDoltConfig(city)
			})

			entry, owned, err := providerScopeOwnership(city, city)
			if err != nil || !owned {
				t.Fatalf("providerScopeOwnership = (%+v, %v, %v)", entry, owned, err)
			}
			want := providerScopeEndpoint{Host: "db.example.test", Port: "4406", Database: "bd_external"}
			if entry.Endpoint != want {
				t.Fatalf("journaled endpoint = %+v, want %+v", entry.Endpoint, want)
			}

			// Retry in a process with no selector registration and no explicit
			// environment: the journal is the only surviving authority.
			cfg, err := loadCityConfig(city, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if err := startBeadsLifecycle(city, "", cfg, io.Discard); err != nil {
				t.Fatalf("retried pending external init: %v", err)
			}
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			wantInit := "init " + city + " " + config.EffectiveHQPrefix(cfg) + " bd_external|db.example.test|4406|external"
			if len(lines) == 0 || lines[0] != wantInit {
				t.Fatalf("retried init = %#v, want first line %q", lines, wantInit)
			}
			readyEntry, owned, err := providerScopeOwnership(city, city)
			if err != nil || !owned || readyEntry.State != providerScopeReady {
				t.Fatalf("retried scope ownership = (%+v, %v, %v), want ready", readyEntry, owned, err)
			}
			if readyEntry.Endpoint != (providerScopeEndpoint{}) {
				t.Fatalf("ready entry retained its initialization endpoint: %+v", readyEntry.Endpoint)
			}
		})
	}
}

// A local scope owns its own listener, so an endpoint in its journal record is
// a contradiction both the writer and the loader must refuse.
func TestProviderScopeOwnershipRejectsEndpointOnLocalScope(t *testing.T) {
	city := t.TempDir()
	if err := persistProviderScopeOwnershipWithEndpoint(city, city, providerScopeIntent{Transport: "proxied", Target: "local"}, providerScopeEndpoint{Host: "db.example.test", Port: "4406"}); err == nil {
		t.Fatal("persisted an external endpoint for a local scope")
	}
	if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	journal := `{"version":1,"scopes":{"city":{"scope_path":"` + normalizePathForCompare(city) +
		`","lifecycle_owner":"provider","state":"provider_initializing",` +
		`"intent":{"transport":"proxied","target":"local"},"endpoint":{"host":"db.example.test","port":"4406"}}}}`
	if err := os.WriteFile(filepath.Join(city, ".gc", "scope-ownership.json"), []byte(journal), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := providerScopeOwnership(city, city); err == nil {
		t.Fatal("loaded a local scope record carrying an external endpoint")
	}
}

// Marking a scope ready clears the endpoint with the intent: bd's own binding
// is authoritative from that point, and a stale copy would outrank it on a
// later repair.
func TestMarkProviderScopeOwnershipReadyClearsJournaledEndpoint(t *testing.T) {
	city := t.TempDir()
	intent := providerScopeIntent{Transport: "direct", Target: "external"}
	endpoint := providerScopeEndpoint{Host: "db.example.test", Port: "4406", Database: "bd_external"}
	if err := persistProviderScopeOwnershipWithEndpoint(city, city, intent, endpoint); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(city, city); err != nil {
		t.Fatal(err)
	}
	entry, owned, err := providerScopeOwnership(city, city)
	if err != nil || !owned {
		t.Fatalf("providerScopeOwnership = (%+v, %v, %v)", entry, owned, err)
	}
	if entry.Endpoint != (providerScopeEndpoint{}) {
		t.Fatalf("ready entry = %+v, want no retained endpoint", entry)
	}
	data, err := os.ReadFile(filepath.Join(city, ".gc", "scope-ownership.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "db.example.test") {
		t.Fatalf("ready ownership journal persisted an endpoint: %s", data)
	}
}

// A partial endpoint would pass the pending-endpoint check and then fail
// inside bd, so it is dropped rather than journaled.
func TestNormalizeProviderScopeEndpointDropsPartialEndpoints(t *testing.T) {
	for _, tt := range []struct {
		name string
		in   providerScopeEndpoint
		want providerScopeEndpoint
	}{
		{name: "host without port", in: providerScopeEndpoint{Host: "db.example.test"}, want: providerScopeEndpoint{}},
		{name: "port without host", in: providerScopeEndpoint{Port: "4406"}, want: providerScopeEndpoint{}},
		{name: "database survives alone", in: providerScopeEndpoint{Database: "bd_external"}, want: providerScopeEndpoint{Database: "bd_external"}},
		{name: "whitespace is trimmed", in: providerScopeEndpoint{Host: " db ", Port: " 4406 ", Database: " bd "}, want: providerScopeEndpoint{Host: "db", Port: "4406", Database: "bd"}},
		{name: "user rides with a complete endpoint", in: providerScopeEndpoint{Host: "db", Port: "4406", User: " cityuser "}, want: providerScopeEndpoint{Host: "db", Port: "4406", User: "cityuser"}},
		{name: "user is dropped with a partial endpoint", in: providerScopeEndpoint{Host: "db", User: "cityuser"}, want: providerScopeEndpoint{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := normalizeProviderScopeEndpoint(tt.in); got != tt.want {
				t.Fatalf("normalizeProviderScopeEndpoint(%+v) = %+v, want %+v", tt.in, got, tt.want)
			}
		})
	}
}

// gc init keeps the account it was given in the pending record, next to the
// upstream it names, so a retry in another process still connects as it. The
// field is omitted when no account was given: a journal written without one
// is byte-for-byte what it was.
func TestPendingExternalProviderScopeJournalsTheInitUser(t *testing.T) {
	for _, tt := range []struct {
		name     string
		user     string
		wantUser bool
	}{
		{name: "with an account", user: "cityuser", wantUser: true},
		{name: "without an account"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			city := t.TempDir()
			script := filepath.Join(city, "gc-beads-bd.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				selectorExternalInitOptions.Delete(normalizePathForCompare(city))
				clearCityDoltConfig(city)
			})

			opts := hostedDoltInitOptions{Transport: "direct", Target: "external", Host: "db.example.test", Port: "4406", User: tt.user, Database: "bd_external", ProjectID: "project"}
			if err := persistFreshProviderOwnership(city, opts); err != nil {
				t.Fatalf("persistFreshProviderOwnership: %v", err)
			}
			entry, owned, err := providerScopeOwnership(city, city)
			if err != nil || !owned {
				t.Fatalf("providerScopeOwnership = (%+v, %v, %v)", entry, owned, err)
			}
			if entry.Endpoint.User != tt.user {
				t.Fatalf("journaled user = %q, want %q", entry.Endpoint.User, tt.user)
			}
			data, err := os.ReadFile(filepath.Join(city, ".gc", "scope-ownership.json"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(data), `"user"`); got != tt.wantUser {
				t.Fatalf("journal mentions user = %v, want %v: %s", got, tt.wantUser, data)
			}
		})
	}
}

// pendingEndpointEnv returns the env the provider init runs under for a city
// whose pending direct-external record carries endpoint, with no selector
// registration in this process, over base.
func pendingEndpointEnv(t *testing.T, endpoint providerScopeEndpoint, base ...string) map[string]string {
	t.Helper()
	city := t.TempDir()
	t.Cleanup(func() {
		selectorExternalInitOptions.Delete(normalizePathForCompare(city))
		clearCityDoltConfig(city)
	})
	for _, key := range []string{envDoltHost, envDoltPort, "BEADS_DOLT_SERVER_SOCKET", envDoltUser, "BEADS_DOLT_SERVER_USER"} {
		t.Setenv(key, "")
	}
	if err := persistProviderScopeOwnershipWithEndpoint(city, city, providerScopeIntent{Transport: "direct", Target: "external"}, endpoint); err != nil {
		t.Fatal(err)
	}
	env, err := providerLifecycleProcessEnvFromBase(city, "exec:"+gcBeadsBdScriptPath(city), base)
	if err != nil {
		t.Fatal(err)
	}
	return runtimeEnvEntriesToMap(env)
}

// The first init runs in the process that registered the selector, and a retry
// runs in another with only the journal. Both hand the provider the account
// gc init was given, which is the only place it survives.
func TestPendingExternalProviderInitProjectsTheJournaledUser(t *testing.T) {
	got := pendingEndpointEnv(t, providerScopeEndpoint{Host: "db.example.test", Port: "4406", User: "cityuser"})
	if got["GC_DOLT_USER"] != "cityuser" || got["BEADS_DOLT_SERVER_USER"] != "cityuser" {
		t.Fatalf("GC_DOLT_USER=%q BEADS_DOLT_SERVER_USER=%q, want cityuser from the journal", got["GC_DOLT_USER"], got["BEADS_DOLT_SERVER_USER"])
	}
}

func TestPendingExternalProviderInitProjectsTheSelectorUser(t *testing.T) {
	city := t.TempDir()
	t.Cleanup(func() { selectorExternalInitOptions.Delete(normalizePathForCompare(city)) })
	for _, key := range []string{envDoltHost, envDoltPort, "BEADS_DOLT_SERVER_SOCKET", envDoltUser, "BEADS_DOLT_SERVER_USER"} {
		t.Setenv(key, "")
	}
	selectorExternalInitOptions.Store(normalizePathForCompare(city), hostedDoltInitOptions{Transport: "direct", Target: "external", Host: "db.example.test", Port: "4406", User: "cityuser"})
	env := map[string]string{}
	applyPendingProviderExternalEndpoint(city, providerScopeIntent{Transport: "direct", Target: "external"}, env)
	if env["GC_DOLT_USER"] != "cityuser" || env["BEADS_DOLT_SERVER_USER"] != "cityuser" {
		t.Fatalf("GC_DOLT_USER=%q BEADS_DOLT_SERVER_USER=%q, want cityuser from the selector registration", env["GC_DOLT_USER"], env["BEADS_DOLT_SERVER_USER"])
	}
}

// doltauth's order stands: an account the environment already names outranks
// the one the journal recorded.
func TestPendingExternalProviderInitKeepsTheEnvironmentUserOverTheJournal(t *testing.T) {
	got := pendingEndpointEnv(t, providerScopeEndpoint{Host: "db.example.test", Port: "4406", User: "cityuser"}, "GC_DOLT_USER=envuser")
	if got["GC_DOLT_USER"] != "envuser" {
		t.Fatalf("GC_DOLT_USER = %q, want envuser from the environment", got["GC_DOLT_USER"])
	}
	if user, set := got["BEADS_DOLT_SERVER_USER"]; set {
		t.Fatalf("BEADS_DOLT_SERVER_USER = %q written over an environment that named its own account", user)
	}
}

// With no account anywhere nothing is projected, and a BEADS_DOLT_SERVER_USER
// the parent already carries is left as it was.
func TestPendingExternalProviderInitProjectsNoUserWhenNoneIsRecorded(t *testing.T) {
	got := pendingEndpointEnv(t, providerScopeEndpoint{Host: "db.example.test", Port: "4406"}, "BEADS_DOLT_SERVER_USER=ambient")
	if user, set := got["GC_DOLT_USER"]; set {
		t.Fatalf("GC_DOLT_USER = %q projected with no account recorded", user)
	}
	if got["BEADS_DOLT_SERVER_USER"] != "ambient" {
		t.Fatalf("BEADS_DOLT_SERVER_USER = %q, want the ambient value untouched", got["BEADS_DOLT_SERVER_USER"])
	}
}

// capturedProviderInitEnv runs the init of a pending direct-external city whose
// journal records endpoint, and returns what the provider op saw: the fields
// writeGcBeadsBdInitEnvCaptureScript prints, in order.
func capturedProviderInitEnv(t *testing.T, endpoint providerScopeEndpoint) map[string]string {
	t.Helper()
	city := t.TempDir()
	t.Cleanup(func() {
		selectorExternalInitOptions.Delete(normalizePathForCompare(city))
		clearCityDoltConfig(city)
	})
	for _, key := range []string{envDoltHost, envDoltPort, "BEADS_DOLT_SERVER_SOCKET", "BEADS_DOLT_SERVER_USER", "BEADS_DOLT_PASSWORD"} {
		t.Setenv(key, "")
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "no-credentials"))
	captureFile := filepath.Join(t.TempDir(), "init-env")
	script := writeGcBeadsBdInitEnvCaptureScript(t, captureFile)
	if err := persistProviderScopeOwnershipWithEndpoint(city, city, providerScopeIntent{Transport: "direct", Target: "external"}, endpoint); err != nil {
		t.Fatal(err)
	}
	if _, err := runProviderOwnedScopeInit(city, city, "gc", script); err != nil {
		t.Fatalf("runProviderOwnedScopeInit: %v", err)
	}
	data, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("provider init did not run: %v", err)
	}
	fields := strings.Split(strings.TrimSpace(string(data)), "|")
	names := []string{"GC_DOLT_HOST", "GC_DOLT_PORT", "GC_DOLT_USER", "GC_DOLT_PASSWORD", "BEADS_DOLT_SERVER_HOST", "BEADS_DOLT_SERVER_PORT", "BEADS_DOLT_SERVER_USER", "BEADS_DOLT_PASSWORD"}
	if len(fields) < len(names) {
		t.Fatalf("captured %q, want at least %d fields", data, len(names))
	}
	got := make(map[string]string, len(names))
	for i, name := range names {
		got[name] = fields[i]
	}
	return got
}

// The account gc init was given reaches the provider's init in a later
// process, with nothing but the journal to remember it by.
func TestPendingExternalProviderInitRunsAsTheJournaledAccount(t *testing.T) {
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "")
	got := capturedProviderInitEnv(t, providerScopeEndpoint{Host: "db.example.test", Port: "4406", Database: "bd_external", User: "cityuser"})
	if got["GC_DOLT_USER"] != "cityuser" || got["BEADS_DOLT_SERVER_USER"] != "cityuser" {
		t.Fatalf("provider init saw GC_DOLT_USER=%q BEADS_DOLT_SERVER_USER=%q, want cityuser", got["GC_DOLT_USER"], got["BEADS_DOLT_SERVER_USER"])
	}
}

// The password gc resolved for the scope has to reach the provider's init: bd
// reads it only as BEADS_DOLT_PASSWORD, and a scope that is not initialized yet
// has no .beads/.env to supply it.
func TestPendingExternalProviderInitReceivesTheResolvedPassword(t *testing.T) {
	t.Setenv("GC_DOLT_USER", "")
	t.Setenv("GC_DOLT_PASSWORD", "citypass")
	got := capturedProviderInitEnv(t, providerScopeEndpoint{Host: "db.example.test", Port: "4406", Database: "bd_external", User: "cityuser"})
	if got["GC_DOLT_PASSWORD"] != "citypass" || got["BEADS_DOLT_PASSWORD"] != "citypass" {
		t.Fatalf("provider init saw GC_DOLT_PASSWORD=%q BEADS_DOLT_PASSWORD=%q, want citypass for both", got["GC_DOLT_PASSWORD"], got["BEADS_DOLT_PASSWORD"])
	}
}

// Only the three Dolt credential keys gc resolved for the scope survive the
// overlay of a provider op's env. Everything else the secret filter drops stays
// dropped, and an override still replaces what was kept.
func TestOverlayProviderOpEnvKeepsOnlyResolvedDoltCredentials(t *testing.T) {
	environ := []string{
		"GC_DOLT_PASSWORD=citypass", "BEADS_DOLT_PASSWORD=citypass", "BEADS_CREDENTIALS_FILE=/creds/file",
		"OTHER_SERVICE_PASSWORD=nope", "AGENT_API_TOKEN=nope", "PLAIN=kept",
	}
	got := runtimeEnvEntriesToMap(overlayProviderOpEnv(environ, map[string]string{"EXTRA": "1"}))
	for key, want := range map[string]string{
		"GC_DOLT_PASSWORD": "citypass", "BEADS_DOLT_PASSWORD": "citypass", "BEADS_CREDENTIALS_FILE": "/creds/file",
		"PLAIN": "kept", "EXTRA": "1",
	} {
		if got[key] != want {
			t.Errorf("%s = %q, want %q", key, got[key], want)
		}
	}
	for _, key := range []string{"OTHER_SERVICE_PASSWORD", "AGENT_API_TOKEN"} {
		if value, set := got[key]; set {
			t.Errorf("%s = %q survived the overlay; only the Dolt credential keys may", key, value)
		}
	}

	overridden := runtimeEnvEntriesToMap(overlayProviderOpEnv(environ, map[string]string{"GC_DOLT_PASSWORD": "override"}))
	if overridden["GC_DOLT_PASSWORD"] != "override" {
		t.Errorf("GC_DOLT_PASSWORD = %q, want the override", overridden["GC_DOLT_PASSWORD"])
	}
	if overridden["BEADS_DOLT_PASSWORD"] != "citypass" {
		t.Errorf("BEADS_DOLT_PASSWORD = %q, want the kept value", overridden["BEADS_DOLT_PASSWORD"])
	}
}

// A lifecycle op on a ready external scope runs under the password gc resolves
// for it. The operator exported it where gc runs; bd reads it only as
// BEADS_DOLT_PASSWORD, and the supervisor's own env was filtered of it.
func TestProviderOwnedReadyExternalOpReceivesTheResolvedPassword(t *testing.T) {
	city := t.TempDir()
	logPath := filepath.Join(city, "provider-ops")
	script := filepath.Join(city, "provider.sh")
	recorder := "#!/bin/sh\nprintf '%s|%s|%s\\n' \"$1\" \"${GC_DOLT_PASSWORD:-}\" \"${BEADS_DOLT_PASSWORD:-}\" >> \"$GC_TEST_PROVIDER_LOG\"\n"
	if err := os.WriteFile(script, []byte(recorder), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_TEST_PROVIDER_LOG", logPath)
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = \"test\"\n[beads]\nprovider = \"exec:"+script+"\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	beadsDir := filepath.Join(city, ".beads")
	if err := os.MkdirAll(beadsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	metadata := `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_server_host":"db.example","dolt_server_port":4406,"dolt_server_user":"cityuser","dolt_database":"hosted"}` + "\n"
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "config.yaml"), []byte("issue_prefix: gc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "external"}); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(city, city); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{envDoltHost, envDoltPort, "BEADS_DOLT_SERVER_SOCKET", "BEADS_DOLT_SERVER_USER", "BEADS_DOLT_PASSWORD", envDoltUser} {
		t.Setenv(key, "")
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "no-credentials"))
	t.Setenv("GC_DOLT_PASSWORD", "citypass")

	if err := runProviderOwnedLifecycleOp(city, "start"); err != nil {
		t.Fatalf("start: %v", err)
	}
	data, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if want := "start|citypass|citypass"; lines[len(lines)-1] != want {
		t.Fatalf("provider start saw %q, want %q", lines[len(lines)-1], want)
	}
}

// A rig added under a city bd bound to an external server with an account is
// initialized against that server as that account. The city's binding is the
// only record of the account, and the operator's password is in the
// environment gc runs under.
func TestProviderOwnedFreshRigInitRunsAsTheCitysAccount(t *testing.T) {
	city := t.TempDir()
	rig := filepath.Join(city, "rigs", "fresh")
	beadsDir := filepath.Join(city, ".beads")
	for _, dir := range []string{beadsDir, rig} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	metadata := `{"database":"dolt","backend":"dolt","dolt_mode":"server","dolt_server_host":"db.example","dolt_server_port":4406,"dolt_server_user":"cityuser","dolt_database":"hosted"}` + "\n"
	if err := os.WriteFile(filepath.Join(beadsDir, "metadata.json"), []byte(metadata), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(beadsDir, "config.yaml"), []byte("issue_prefix: gc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{envDoltHost, envDoltPort, "BEADS_DOLT_SERVER_SOCKET", "BEADS_DOLT_SERVER_USER", "BEADS_DOLT_PASSWORD", envDoltUser} {
		t.Setenv(key, "")
	}
	t.Setenv("BEADS_CREDENTIALS_FILE", filepath.Join(t.TempDir(), "no-credentials"))
	t.Setenv("GC_DOLT_PASSWORD", "citypass")
	intent := providerScopeIntent{Transport: "direct", Target: "external"}
	if err := persistProviderScopeOwnership(city, city, intent); err != nil {
		t.Fatal(err)
	}
	if err := markProviderScopeOwnershipReady(city, city); err != nil {
		t.Fatal(err)
	}
	if err := persistProviderScopeOwnership(city, rig, intent); err != nil {
		t.Fatal(err)
	}
	captureFile := filepath.Join(t.TempDir(), "init-env")
	script := writeGcBeadsBdInitEnvCaptureScript(t, captureFile)
	if _, err := runProviderOwnedScopeInit(city, rig, "fresh", script); err != nil {
		t.Fatalf("runProviderOwnedScopeInit: %v", err)
	}
	data, err := os.ReadFile(captureFile)
	if err != nil {
		t.Fatalf("provider init did not run: %v", err)
	}
	fields := strings.Split(strings.TrimSpace(string(data)), "|")
	// host|port|user|password|bd host|bd port|bd user|bd password|...
	want := []string{"db.example", "4406", "cityuser", "citypass", "db.example", "4406", "cityuser", "citypass"}
	if len(fields) < len(want) {
		t.Fatalf("captured %q, want at least %d fields", data, len(want))
	}
	for i, w := range want {
		if fields[i] != w {
			t.Fatalf("rig init saw %q, want the city's upstream and account %q", fields[:len(want)], want)
		}
	}
}
