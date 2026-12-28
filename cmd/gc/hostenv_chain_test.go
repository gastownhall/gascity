package main

import (
	"encoding/json"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// Keep this literal list identical to internal/runtime/k8s/hostenv_test.go.
// The two approved halves exercise real template production and real pod
// construction without adding a production export or a cross-package bridge.
var hostContextKeys4a = []string{
	"HOME", "PATH", "USER", "LOGNAME",
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR", "XDG_EXTRA_HOME",
	"GC_HOME", "GC_BIN", "GOOGLE_APPLICATION_CREDENTIALS", "AWS_SHARED_CREDENTIALS_FILE", "AWS_CONFIG_FILE", "AWS_WEB_IDENTITY_TOKEN_FILE",
}

var windowsHostKeys4a = []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "TEMP", "TMP"}

func TestHostContextProducerSentinelAudit(t *testing.T) {
	for _, supervisorOptIn := range []bool{false, true} {
		name := "native_passthrough"
		if supervisorOptIn {
			name = "supervisor_opt_in_is_not_operator_config"
		}
		t.Run(name, func(t *testing.T) {
			// Windows uses TMP/TEMP for TempDir; allocate before seeding them.
			ownedCity := filepath.Join(t.TempDir(), "HOST_ENV_SENTINEL_CITY")
			values := map[string]string{}
			// A fixture city must not borrow a live controller's GC_ routing.
			for _, entry := range os.Environ() {
				key, _, _ := strings.Cut(entry, "=")
				if strings.HasPrefix(key, "GC_") {
					values[key] = ""
				}
			}
			for _, key := range append(slices.Clone(hostContextKeys4a), windowsHostKeys4a...) {
				values[key] = "/HOST_ENV_SENTINEL/" + key
			}
			for _, key := range windowsHostKeys4a {
				values[key] = `C:\Users\HOST_ENV_SENTINEL\` + key
			}
			values["GC_SUPERVISOR_ENV"] = ""
			if supervisorOptIn {
				values["GC_SUPERVISOR_ENV"] = "HOME,GC_HOME,XDG_EXTRA_HOME,GOOGLE_APPLICATION_CREDENTIALS,AWS_CONFIG_FILE"
			}
			for key, value := range values {
				t.Setenv(key, value)
			}
			cfg, city := controllerHostEnvFixtureAt4a(t, ownedCity, "rig-patch")
			if cfg.Env["HOME"] != values["HOME"] || !strings.Contains(cfg.Env["PATH"], "HOST_ENV_SENTINEL") {
				t.Fatal("native source-half HOME/PATH sentinels did not reach the actual Config.Env")
			}
			if supervisorOptIn && cfg.Env["XDG_EXTRA_HOME"] != values["XDG_EXTRA_HOME"] {
				t.Fatal("supervisor-opted-in XDG sentinel did not reach the actual Config.Env")
			}
			remapped := []string{
				"GC_CITY", "GC_CITY_PATH", "GC_CITY_ROOT", "GC_DIR", "GC_CITY_RUNTIME_DIR", "GC_STORE_ROOT", "GC_BEADS_SCOPE_ROOT",
				"BEADS_DIR", "GC_RIG_ROOT", "GT_ROOT", "GC_PACK_DIR", "GC_PACK_STATE_DIR", "GC_CONTROL_DISPATCHER_TRACE_DEFAULT",
			}
			for key, value := range cfg.Env {
				if !strings.Contains(value, "HOST_ENV_SENTINEL") {
					continue
				}
				_, authored := cfg.OperatorEnv[key]
				if authored || slices.Contains(hostContextKeys4a, key) {
					continue
				}
				if slices.Contains(remapped, key) && strings.HasPrefix(value, city) {
					continue
				}
				// Exemption 1, ga-61pa5gih.4: deliberate remote-stage refusal
				// input. Exemption 2 (staged city mount) is not an env value;
				// exemption 3 is an external GC_RIG_ROOT, ga-61pa5gih.8.
				if key == "GC_REMOTE_STAGE_CONTROLLER" || (key == "GC_RIG_ROOT" && !strings.HasPrefix(value, city)) {
					continue
				}
				t.Errorf("unclassified host-context sentinel reached Config.Env[%s]; return its ownership to architecture", key)
			}
			for _, key := range windowsHostKeys4a {
				if cfg.Env[key] != "" {
					t.Errorf("Windows-only host key %s unexpectedly entered native passthrough", key)
				}
			}
			for _, key := range hostContextKeys4a {
				if _, ok := cfg.OperatorEnv[key]; ok {
					t.Errorf("inherited or supervisor-opted-in %s was misclassified as operator-authored", key)
				}
			}
		})
	}
}

// P1: these values are seeded from main, after canonicalizing only the owned
// fixture root and its native path separators. The fixture includes real
// workspace/provider/agent/rig-patch composition and controller resolution.
// provision and launch were re-pinned when OperatorEnv moved to the provision
// half; core and live did not move.
func TestControllerPathFingerprintsUnchanged(t *testing.T) {
	cfg, city := controllerHostEnvFixture4a(t)
	cfg = canonicalControllerFixture4a(t, cfg, city)
	want := map[string]string{
		"core":      "v8:c3f89ad6957f5f6a6ebd0bf1783a359a33b2ddedffa883515746fa20728d345d",
		"provision": "v8:88f80fcc3eea75fe27efbc20484f6b30b05fc91ab0fb5fa3c2ef20061f1d358e",
		"launch":    "v8:8cc0d55dd77773755e5c281fc75dfcce73fb1783f853cb55fc795344f25a2c6c",
		"live":      "v8:4bf5122f344554c53bde2ebb8cd2b7e3d1600ad631c385a5d7cce23c7785459a",
	}
	for name, got := range controllerHashes4a(cfg) {
		if got != want[name] {
			t.Errorf("%s controller fingerprint=%s, want pinned %s", name, got, want[name])
		}
	}
}

// P3: an actual edit in an operator layer must still move provision/core identity;
// repeated resolution of the unchanged fixture must remain stable.
func TestOperatorEnvEditStillDrifts(t *testing.T) {
	before, city := controllerHostEnvFixture4a(t)
	again := resolveControllerHostEnvAt4a(t, city, "rig-patch")
	if !maps.Equal(controllerHashes4a(before), controllerHashes4a(again)) {
		t.Fatal("unchanged controller resolution drifted")
	}
	path := filepath.Join(city, "city.toml")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed := strings.Replace(string(content), `PATCH_ONLY = "rig-patch"`, `PATCH_ONLY = "edited-rig-patch"`, 1)
	if changed == string(content) {
		t.Fatal("fixture edit did not find its rig-patch value")
	}
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	edited := resolveControllerHostEnvAt4a(t, city, "edited-rig-patch")
	if runtime.CoreFingerprint(before) == runtime.CoreFingerprint(edited) || runtime.ProvisionFingerprint(before) == runtime.ProvisionFingerprint(edited) {
		t.Error("a real rig-patch operator value edit no longer changes provision/core identity")
	}
}

func controllerHostEnvFixture4a(t *testing.T) (runtime.Config, string) {
	t.Helper()
	return controllerHostEnvFixtureWithValue4a(t, "rig-patch")
}

func controllerHostEnvFixtureWithValue4a(t *testing.T, patchValue string) (runtime.Config, string) {
	t.Helper()
	city := filepath.Join(t.TempDir(), "HOST_ENV_SENTINEL_CITY")
	return controllerHostEnvFixtureAt4a(t, city, patchValue)
}

func controllerHostEnvFixtureAt4a(t *testing.T, city, patchValue string) (runtime.Config, string) {
	t.Helper()
	for _, dir := range []string{city, filepath.Join(city, "app"), filepath.Join(city, "packs", "fixture")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writePhase0InterfaceCity(t, city, `[workspace]
name = "host-context-fixture"
provider = "fixture"
[workspace.env]
WORKSPACE_ONLY = "workspace"
AUTHORED_MARKER = "HOST_ENV_SENTINEL_AUTHORED"
LAYER = "workspace"
[beads]
provider = "file"
[providers.fixture]
command = "fixture-agent"
prompt_mode = "none"
[providers.fixture.env]
PROVIDER_ONLY = "provider"
LAYER = "provider"
[[rigs]]
name = "app"
path = "app"
includes = ["packs/fixture"]
[[rigs.patches]]
agent = "runner"
env = { PATCH_ONLY = "`+patchValue+`", LAYER = "rig-patch" }
`)
	pack := `[pack]
name = "host-context-fixture"
schema = 1
[[agent]]
name = "runner"
scope = "rig"
env = { AGENT_ONLY = "agent", LAYER = "agent" }
`
	if err := os.WriteFile(filepath.Join(city, "packs", "fixture", "pack.toml"), []byte(pack), 0o600); err != nil {
		t.Fatal(err)
	}
	return resolveControllerHostEnvAt4a(t, city, patchValue), city
}

func resolveControllerHostEnvAt4a(t *testing.T, city, patchValue string) runtime.Config {
	t.Helper()
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(city, "city.toml"))
	if err != nil {
		t.Fatal(err)
	}
	var selected *config.Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].QualifiedName() == "app/runner" {
			selected = &cfg.Agents[i]
			break
		}
	}
	if selected == nil {
		t.Fatal("fixture did not compose its rig pack agent")
	}
	params := &agentBuildParams{
		city: cfg, cityName: "host-context-fixture", cityPath: city, workspace: &cfg.Workspace,
		providers: cfg.Providers, rigs: cfg.Rigs, fs: fsys.OSFS{},
		lookPath:   func(string) (string, error) { return "fixture-agent", nil },
		beaconTime: time.Unix(0, 0), beadNames: map[string]string{}, stderr: io.Discard,
	}
	tp, err := resolveTemplate(params, selected, selected.QualifiedName(), nil)
	if err != nil {
		t.Fatal(err)
	}
	actual := sessionCoreConfigForHashInfo(tp, session.Info{Template: selected.QualifiedName()})
	for key, want := range map[string]string{"WORKSPACE_ONLY": "workspace", "PROVIDER_ONLY": "provider", "AGENT_ONLY": "agent", "PATCH_ONLY": patchValue, "LAYER": "rig-patch"} {
		if actual.OperatorEnv[key] != want {
			t.Fatalf("fixture failed to compose OperatorEnv[%s]", key)
		}
	}
	return actual
}

func canonicalControllerFixture4a(t *testing.T, cfg runtime.Config, city string) runtime.Config {
	t.Helper()
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	root, err := json.Marshal(city)
	if err != nil {
		t.Fatal(err)
	}
	canonical := strings.ReplaceAll(string(data), string(root[1:len(root)-1]), "FIXTURE_CITY")
	canonical = strings.ReplaceAll(canonical, `\\`, "/")
	var result runtime.Config
	if err := json.Unmarshal([]byte(canonical), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func controllerHashes4a(cfg runtime.Config) map[string]string {
	return map[string]string{
		"core": runtime.CoreFingerprint(cfg), "provision": runtime.ProvisionFingerprint(cfg),
		"launch": runtime.LaunchFingerprint(cfg), "live": runtime.LiveFingerprint(cfg),
	}
}
