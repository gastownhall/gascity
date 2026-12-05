package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionacp "github.com/gastownhall/gascity/internal/runtime/acp"
	sessionk8s "github.com/gastownhall/gascity/internal/runtime/k8s"
	"github.com/gastownhall/gascity/internal/testutil"
)

// assertProviderPkg verifies sp is a provider from the given package (e.g.
// "ssh", "exec", "t3bridge"), robust to the seam-backed cut-over wrapper, which
// shares the package but changes the concrete type from *Provider to
// *seamBackedProvider.
func assertProviderPkg(t *testing.T, sp any, pkg string) {
	t.Helper()
	if got := fmt.Sprintf("%T", sp); !strings.HasPrefix(got, "*"+pkg+".") {
		t.Fatalf("provider type = %s, want a *%s.* provider", got, pkg)
	}
}

// TestResolveWorkerSpec_RuntimeAxisSelects proves selection flows through the
// WorkerSpec atom + the Resolver: the Runtime axis picks the (seam-backed)
// provider, including the prefix forms and the tmux fallback.
func TestResolveWorkerSpec_RuntimeAxisSelects(t *testing.T) {
	cases := []struct{ runtimeAxis, pkg string }{
		{"subprocess", "subprocess"},
		{"ssh:gcagent@host:2222", "ssh"},
		{"exec:/usr/local/bin/gc-session-screen", "exec"},
		{"t3bridge", "t3bridge"},
		{"definitely-not-a-runtime", "tmux"}, // documented fallback
	}
	for _, c := range cases {
		sp, err := resolveWorkerSpec(nil, runtime.WorkerSpec{Runtime: c.runtimeAxis}, config.SessionConfig{}, "city", t.TempDir())
		if err != nil {
			t.Fatalf("resolveWorkerSpec(Runtime=%q): %v", c.runtimeAxis, err)
		}
		assertProviderPkg(t, sp, c.pkg)
	}
}

// builtinRuntimeNames is the selection-name contract documented in
// internal/runtime/REQUIREMENTS.md (RUNTIME-SEL-002). Removing a name is
// a breaking change to city configs; update the ledger row with this list.
var builtinRuntimeNames = []string{
	"fake", "fail", "subprocess", "acp", "t3bridge", "k8s", "hybrid", "tmux",
}

func TestRuntimeRegistryRegistersAllBuiltinNames(t *testing.T) {
	r := buildRuntimeRegistry()
	for _, name := range builtinRuntimeNames {
		if !r.Has(name) {
			t.Errorf("builtin runtime %q not registered", name)
		}
	}
}

func TestRuntimeRegistryK8sPassesPodIdentityConfig(t *testing.T) {
	t.Setenv("GC_K8S_RUN_AS_USER", "")
	t.Setenv("GC_K8S_RUN_AS_GROUP", "")
	t.Setenv("GC_K8S_FS_GROUP", "")
	rootUID := int64(0)
	_, err := newSessionProviderForCityByName(nil, "k8s", config.SessionConfig{
		K8s: config.K8sConfig{RunAsUser: &rootUID},
	}, "city", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "session.k8s.run_as_user must be greater than zero") {
		t.Fatalf("K8s provider config error = %v, want configured non-root UID validation before client setup", err)
	}
}

func TestCloudflareIsNoLongerABuiltin(t *testing.T) {
	// cloudflare moved to the runtime-cloudflare pack (RUNTIME-PLAN-004
	// delivery independence). Without the pack, the name is unregistered and
	// falls through to the tmux fallback (RUNTIME-SEL-006) — it must not
	// resolve to a builtin cloudflare provider.
	if runtimeRegistry.Has("cloudflare") {
		t.Fatal("cloudflare must not be a builtin runtime; it ships as the runtime-cloudflare pack")
	}
	sp, err := newSessionProviderForCityByName(nil, "cloudflare", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(cloudflare): %v", err)
	}
	assertProviderPkg(t, sp, "tmux")
}

func TestNewSessionProviderForCityByName_UnknownNameFallsBackToTmux(t *testing.T) {
	sp, err := newSessionProviderForCityByName(nil, "definitely-not-a-runtime", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(unknown): %v", err)
	}
	assertProviderPkg(t, sp, "tmux")
}

func TestNewSessionProviderForCityByName_ExecPrefixUsesExecProvider(t *testing.T) {
	sp, err := newSessionProviderForCityByName(nil, "exec:/usr/local/bin/gc-session-screen", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(exec:...): %v", err)
	}
	assertProviderPkg(t, sp, "exec")
}

// Kills (PAR-EXEC §13.5 13): an exec provider built without the city it
// serves, by the exec: prefix or as a pack runtime.
func TestExecProvidersCarryTheirCity(t *testing.T) {
	script := writeRPPScript(t, `case "$1" in get-meta) echo "$GC_EXEC_CITY_NAME|$GC_EXEC_CITY_PATH" ;; *) exit 2 ;; esac
`)
	cityPath := t.TempDir()
	byPrefix, err := newSessionProviderForCityByName(nil, "exec:"+script, config.SessionConfig{}, "alpha", cityPath)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := runtimeRegistryForCity(&config.City{Runtimes: map[string]config.DiscoveredRuntime{
		"cloudpack": {Name: "cloudpack", Command: script, PackName: "cloud", PackDir: filepath.Dir(script)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	byPack, err := reg.New("cloudpack", config.SessionConfig{}, "alpha", cityPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, sp := range map[string]runtime.Provider{"exec:": byPrefix, "pack": byPack} {
		if v, err := sp.GetMeta("s", "k"); v != "alpha|"+cityPath || err != nil {
			t.Errorf("%s: the script saw %q, %v; want alpha|%s", name, v, err, cityPath)
		}
	}
}

func TestNewSessionProviderForCityByName_SSHPrefixUsesSSHProvider(t *testing.T) {
	sp, err := newSessionProviderForCityByName(nil, "ssh:gcagent@host:2222", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(ssh:...): %v", err)
	}
	assertProviderPkg(t, sp, "ssh")
}

func TestNewSessionProviderForCityByName_SSHPrefixRejectsBadEndpoint(t *testing.T) {
	if _, err := newSessionProviderForCityByName(nil, "ssh:", config.SessionConfig{}, "city", t.TempDir()); err == nil {
		t.Fatal("ssh: with an empty endpoint should error")
	}
}

func TestNewSessionProviderForCityByName_TmuxExactNameIsTmuxProvider(t *testing.T) {
	// "tmux" is registered as an exact builtin (not only the fallback) so
	// a pack-declared runtime can never silently shadow the default.
	sp, err := newSessionProviderForCityByName(nil, "tmux", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(tmux): %v", err)
	}
	assertProviderPkg(t, sp, "tmux")
}

func TestRuntimeRegistryForCity_PackRuntimeResolvesToDeclaredExecutable(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ops.log")
	script := writeRPPScript(t, fmt.Sprintf(`echo "$1" >> %q
case "$1" in is-running) echo false ;; *) exit 2 ;; esac
`, marker))

	cfg := &config.City{Runtimes: map[string]config.DiscoveredRuntime{
		"cloudpack": {Name: "cloudpack", Command: script, PackName: "cloud", PackDir: filepath.Dir(script)},
	}}
	reg, err := runtimeRegistryForCity(cfg)
	if err != nil {
		t.Fatalf("runtimeRegistryForCity: %v", err)
	}
	sp, err := reg.New("cloudpack", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("New(cloudpack): %v", err)
	}
	assertProviderPkg(t, sp, "exec")
	sp.IsRunning("conformance-probe")
	data, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("declared executable was never invoked: %v", err)
	}
	if !strings.Contains(string(data), "is-running") {
		t.Errorf("ops log = %q, want is-running op routed to the declared command", data)
	}
}

func TestRuntimeRegistryForCity_BuiltinCollisionErrors(t *testing.T) {
	for _, name := range []string{"subprocess", "tmux"} {
		cfg := &config.City{Runtimes: map[string]config.DiscoveredRuntime{
			name: {Name: name, Command: "/bin/true", PackName: "badpack"},
		}}
		_, err := runtimeRegistryForCity(cfg)
		if err == nil {
			t.Errorf("pack runtime shadowing builtin %q must error", name)
			continue
		}
		for _, want := range []string{name, "badpack"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("collision error %q should mention %q", err, want)
			}
		}
	}
}

func TestRuntimeRegistryForCity_NoPackRuntimesSharesBuiltinRegistry(t *testing.T) {
	reg, err := runtimeRegistryForCity(nil)
	if err != nil {
		t.Fatalf("runtimeRegistryForCity(nil): %v", err)
	}
	if reg != runtimeRegistry {
		t.Error("nil config should reuse the builtin registry, not clone")
	}
	reg, err = runtimeRegistryForCity(&config.City{})
	if err != nil {
		t.Fatalf("runtimeRegistryForCity(empty): %v", err)
	}
	if reg != runtimeRegistry {
		t.Error("config without runtimes should reuse the builtin registry")
	}
}

func TestRuntimeRegistryForCity_DoesNotMutateGlobalRegistry(t *testing.T) {
	cfg := &config.City{Runtimes: map[string]config.DiscoveredRuntime{
		"isolated-rt": {Name: "isolated-rt", Command: "/bin/true", PackName: "p"},
	}}
	if _, err := runtimeRegistryForCity(cfg); err != nil {
		t.Fatalf("runtimeRegistryForCity: %v", err)
	}
	if runtimeRegistry.Has("isolated-rt") {
		t.Error("pack runtime registration must never leak into the process-global registry")
	}
}

func writeRuntimeCityFixture(t *testing.T, runtimeName string) string {
	t.Helper()
	cityDir := t.TempDir()
	packDir := filepath.Join(cityDir, "packs", "rtpack")
	if err := os.MkdirAll(packDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packToml := fmt.Sprintf(`
[pack]
name = "rtpack"
schema = 1

[runtimes.%s]
command = "scripts/provider.sh"
`, runtimeName)
	if err := os.WriteFile(filepath.Join(packDir, "pack.toml"), []byte(packToml), 0o644); err != nil {
		t.Fatal(err)
	}
	cityToml := `
[workspace]
name = "demo"

[imports.rtpack]
source = "packs/rtpack"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}
	return cityDir
}

func TestLoadCityConfig_PackRuntimeBuiltinCollisionFailsLoad(t *testing.T) {
	cityDir := writeRuntimeCityFixture(t, "subprocess")
	_, err := loadCityConfig(cityDir, io.Discard)
	if err == nil {
		t.Fatal("a pack runtime shadowing a builtin must fail city composition, not first session construction")
	}
	for _, want := range []string{"subprocess", "rtpack"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("load error %q should mention %q", err, want)
		}
	}
}

func TestLoadCityConfig_PackRuntimeComposesIntoCity(t *testing.T) {
	cityDir := writeRuntimeCityFixture(t, "cloudpack")
	cfg, err := loadCityConfig(cityDir, io.Discard)
	if err != nil {
		t.Fatalf("loadCityConfig: %v", err)
	}
	rt, ok := cfg.Runtimes["cloudpack"]
	if !ok {
		t.Fatalf("pack runtime missing from composed config; got %v", cfg.Runtimes)
	}
	if want := filepath.Join(cityDir, "packs", "rtpack", "scripts", "provider.sh"); rt.Command != want {
		t.Errorf("command = %q, want %q", rt.Command, want)
	}
}

func TestTryReloadConfig_PackRuntimeBuiltinCollisionFails(t *testing.T) {
	// The controller's hot-reload loader must enforce the same
	// pack-runtime registration validation as every other city config
	// loader (RUNTIME-SEL-011). Without it, `gc reload` adopts a config
	// that every subsequent CLI invocation rejects at loadCityConfig —
	// the city stays live but unmanageable.
	cityDir := writeRuntimeCityFixture(t, "subprocess")
	_, err := tryReloadConfig(filepath.Join(cityDir, "city.toml"), "demo", cityDir)
	if err == nil {
		t.Fatal("reload of a config whose pack runtime shadows a builtin must fail like loadCityConfig does")
	}
	for _, want := range []string{"subprocess", "rtpack"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("reload error %q should mention %q", err, want)
		}
	}
}

func TestTryReloadConfig_PackRuntimeComposes(t *testing.T) {
	cityDir := writeRuntimeCityFixture(t, "cloudpack")
	result, err := tryReloadConfig(filepath.Join(cityDir, "city.toml"), "demo", cityDir)
	if err != nil {
		t.Fatalf("tryReloadConfig: %v", err)
	}
	if _, ok := result.Cfg.Runtimes["cloudpack"]; !ok {
		t.Fatalf("reloaded config missing pack runtime; got %v", result.Cfg.Runtimes)
	}
}

func TestPackRuntimeDeclarationChanged(t *testing.T) {
	withRT := func(rt config.DiscoveredRuntime) *config.City {
		return &config.City{Runtimes: map[string]config.DiscoveredRuntime{"rt": rt}}
	}
	declared := config.DiscoveredRuntime{Name: "rt", Command: "/p/a.sh", PackName: "alpha"}
	cases := []struct {
		name           string
		oldCfg, newCfg *config.City
		want           bool
	}{
		{"nil configs", nil, nil, false},
		{"not declared in either", &config.City{}, &config.City{}, false},
		{"builtin name untouched by pack runtimes", &config.City{}, &config.City{}, false},
		{"declaration added", &config.City{}, withRT(declared), true},
		{"declaration removed", withRT(declared), &config.City{}, true},
		{"command changed", withRT(declared), withRT(config.DiscoveredRuntime{Name: "rt", Command: "/p/b.sh", PackName: "alpha"}), true},
		{"protocol changed", withRT(declared), withRT(config.DiscoveredRuntime{Name: "rt", Command: "/p/a.sh", PackName: "alpha", Protocol: 1}), true},
		{"identical declaration", withRT(declared), withRT(declared), false},
		{"attribution-only change keeps provider", withRT(declared), withRT(config.DiscoveredRuntime{Name: "rt", Command: "/p/a.sh", PackName: "renamed"}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := packRuntimeDeclarationChanged(tc.oldCfg, tc.newCfg, "rt"); got != tc.want {
				t.Errorf("packRuntimeDeclarationChanged = %v, want %v", got, tc.want)
			}
		})
	}
}

// registryFakeACPAgent is a minimal ACP agent: it answers initialize and
// session/new, then waits for stdin to close.
const registryFakeACPAgent = `exec python3 -u -c '
import sys, json
for line in sys.stdin:
    try:
        msg = json.loads(line)
    except Exception:
        continue
    m = msg.get("method", "")
    if m == "initialize":
        print(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": {"serverInfo": {"name": "fake"}}}), flush=True)
    elif m == "session/new":
        print(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": {"sessionId": "fake-1"}}), flush=True)
'`

// TestRuntimeRegistryACPCapturesUnderCityTranscripts drives the real "acp"
// registration: a session started through the provider the registry builds
// for a city writes its capture transcript under the city's transcripts dir
// (citylayout.ACPTranscriptsDir), not the ephemeral provider state dir.
func TestRuntimeRegistryACPCapturesUnderCityTranscripts(t *testing.T) {
	// Provider sockets live under the runtime dir; keep it short for the
	// unix socket path limit and away from the real user runtime dir.
	runtimeDir := testutil.ShortTempDir(t, "gcr-")
	t.Setenv("GC_HOME", runtimeDir)
	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	cityPath := t.TempDir()

	sp, err := buildRuntimeRegistry().New("acp", config.SessionConfig{}, "city", cityPath)
	if err != nil {
		t.Fatalf("building acp provider: %v", err)
	}
	const name = "registry-capture"
	if err := sp.Start(context.Background(), name, runtime.Config{
		Command: registryFakeACPAgent,
		WorkDir: t.TempDir(),
		Env: map[string]string{
			"GC_SESSION_ID":         "s-1",
			"GC_CONTINUATION_EPOCH": "2",
		},
	}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := sp.Stop(name); err != nil {
		t.Fatalf("Stop: %v", err)
	}

	path, err := citylayout.ACPTranscriptPath(cityPath, "s-1", "2")
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading capture transcript: %v", err)
	}
	for _, want := range []string{`"gc_acp_capture":1`, `"method":"initialize"`, `"method":"session/new"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("capture transcript lacks %s:\n%s", want, data)
		}
	}
}

// TestACPProviderConfigLeavesCaptureToTheCaller pins that the [session.acp]
// mapping never enables capture on its own: the transcript root is a city
// property the registration adds, so a city-less provider captures nothing.
func TestACPProviderConfigLeavesCaptureToTheCaller(t *testing.T) {
	if got := acpProviderConfig(config.ACPSessionConfig{}).TranscriptRoot; got != "" {
		t.Fatalf("acpProviderConfig TranscriptRoot = %q, want empty", got)
	}
}

// Kills: dropping either half of the config composition decision (explicit
// session = "acp" agents, or ACP provider targets), and dropping the acp-base
// guard, which would stop every session for a composition an acp base never
// builds.
func TestSessionTransportCompositionChanged(t *testing.T) {
	plain := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	acpAgent := &config.City{Agents: []config.Agent{{Name: "worker"}, {Name: "reviewer", Session: "acp"}}}
	otherACPAgent := &config.City{Agents: []config.Agent{{Name: "auditor", Session: "acp"}}}
	acpProvider := &config.City{Providers: map[string]config.ProviderSpec{
		"opencode": {Command: "/bin/echo", PathCheck: "true", SupportsACP: boolPtr(true), ACPCommand: "/bin/echo", ACPArgs: []string{"acp"}},
	}}
	if !hasACPProviderTargets(acpProvider) {
		t.Fatal("fixture: acpProvider has no ACP provider target")
	}
	cases := []struct {
		name           string
		oldCfg, newCfg *config.City
		base           string
		want           bool
	}{
		{"nil configs", nil, nil, "tmux", false},
		{"no ACP either side", plain, plain, "tmux", false},
		{"first ACP agent added", plain, acpAgent, "tmux", true},
		{"last ACP agent removed", acpAgent, plain, "tmux", true},
		{"ACP provider target added", plain, acpProvider, "tmux", true},
		{"ACP agents swapped for others", acpAgent, otherACPAgent, "tmux", false},
		{"ACP agent swapped for an ACP provider target", acpAgent, acpProvider, "tmux", false},
		{"acp base never composes", plain, acpAgent, "acp", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sessionTransportCompositionChanged(tc.oldCfg, tc.newCfg, tc.base); got != tc.want {
				t.Errorf("sessionTransportCompositionChanged = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRuntimeRegistryACPConfigCarriesStopGrace(t *testing.T) {
	got := acpProviderConfig(config.ACPSessionConfig{StopGrace: "45s"})
	if got.StopGrace != 45*time.Second {
		t.Errorf("acp StopGrace = %v, want 45s from [session.acp] stop_grace", got.StopGrace)
	}
	def := acpProviderConfig(config.ACPSessionConfig{})
	if def.StopGrace != runtime.ManagedProcessStopGrace {
		t.Errorf("default acp StopGrace = %v, want runtime.ManagedProcessStopGrace (%v)", def.StopGrace, runtime.ManagedProcessStopGrace)
	}
	if def.HandshakeTimeout != 30*time.Second || def.NudgeBusyTimeout != 60*time.Second || def.OutputBufferLines != 1000 {
		t.Errorf("default acp config = %+v, want 30s handshake, 60s nudge busy, 1000 buffer lines", def)
	}
}

func TestRuntimeRegistryACPConfigCarriesCancelTimeout(t *testing.T) {
	got := acpProviderConfig(config.ACPSessionConfig{CancelTimeout: "2s"})
	if got.CancelTimeout != 2*time.Second {
		t.Errorf("acp CancelTimeout = %v, want 2s from [session.acp] cancel_timeout", got.CancelTimeout)
	}
	def := acpProviderConfig(config.ACPSessionConfig{})
	if def.CancelTimeout != config.DefaultACPCancelTimeout {
		t.Errorf("default acp CancelTimeout = %v, want config.DefaultACPCancelTimeout (%v)", def.CancelTimeout, config.DefaultACPCancelTimeout)
	}
	if config.DefaultACPCancelTimeout != sessionacp.DefaultCancelTimeout {
		t.Errorf("config.DefaultACPCancelTimeout = %v, want sessionacp.DefaultCancelTimeout (%v): the documented default must match the provider's own", config.DefaultACPCancelTimeout, sessionacp.DefaultCancelTimeout)
	}
}

func TestK8sSecretProjectionChanged(t *testing.T) {
	city := func(env []config.K8sSecretEnv, mounts []config.K8sSecretMount) *config.City {
		return &config.City{Session: config.SessionConfig{K8s: config.K8sConfig{SecretEnv: env, SecretMounts: mounts}}}
	}
	env := []config.K8sSecretEnv{{Name: "SERVICE_TOKEN", Secret: "service-auth", Key: "token"}}
	otherEnv := []config.K8sSecretEnv{{Name: "SERVICE_TOKEN", Secret: "service-auth", Key: "rotated"}}
	mounts := []config.K8sSecretMount{{Secret: "service-files", MountPath: "/run/service"}}
	otherMounts := []config.K8sSecretMount{{Secret: "service-files", MountPath: "/run/other"}}
	for _, tc := range []struct {
		name           string
		oldCfg, newCfg *config.City
		provider       string
		want           bool
	}{
		{name: "nil configs", oldCfg: nil, newCfg: nil, provider: "k8s", want: false},
		{name: "same lists", oldCfg: city(env, mounts), newCfg: city(env, mounts), provider: "k8s", want: false},
		{name: "env changed under k8s", oldCfg: city(env, mounts), newCfg: city(otherEnv, mounts), provider: "k8s", want: true},
		{name: "mounts changed under hybrid", oldCfg: city(env, mounts), newCfg: city(env, otherMounts), provider: "hybrid", want: true},
		{name: "lists changed under tmux", oldCfg: city(env, mounts), newCfg: city(otherEnv, otherMounts), provider: "tmux", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := k8sSecretProjectionChanged(tc.oldCfg, tc.newCfg, tc.provider); got != tc.want {
				t.Errorf("k8sSecretProjectionChanged = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestK8sPodIdentityChanged(t *testing.T) {
	city := func(runAsUser, runAsGroup, fsGroup *int64) *config.City {
		return &config.City{Session: config.SessionConfig{K8s: config.K8sConfig{RunAsUser: runAsUser, RunAsGroup: runAsGroup, FSGroup: fsGroup}}}
	}
	id := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name           string
		oldCfg, newCfg *config.City
		provider       string
		want           bool
	}{
		{name: "nil configs", oldCfg: nil, newCfg: nil, provider: "k8s", want: false},
		{name: "same values", oldCfg: city(id(23456), id(0), id(34567)), newCfg: city(id(23456), id(0), id(34567)), provider: "k8s", want: false},
		{name: "both unset", oldCfg: city(nil, nil, nil), newCfg: city(nil, nil, nil), provider: "k8s", want: false},
		{name: "unset to set under k8s", oldCfg: city(nil, nil, nil), newCfg: city(id(23456), nil, nil), provider: "k8s", want: true},
		{name: "explicit zero group added under k8s", oldCfg: city(nil, nil, nil), newCfg: city(nil, id(0), nil), provider: "k8s", want: true},
		{name: "value changed under hybrid", oldCfg: city(nil, nil, id(34567)), newCfg: city(nil, nil, id(45678)), provider: "hybrid", want: true},
		{name: "changed under tmux", oldCfg: city(nil, nil, nil), newCfg: city(id(23456), id(2000), id(34567)), provider: "tmux", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := k8sPodIdentityChanged(tc.oldCfg, tc.newCfg, tc.provider); got != tc.want {
				t.Errorf("k8sPodIdentityChanged = %v, want %v", got, tc.want)
			}
		})
	}

	oldUID, newUID := int64(23456), int64(34567)
	oldCfg := city(&oldUID, nil, nil)
	newCfg := city(&newUID, nil, nil)
	if !sessionProviderRebuildNeeded(oldCfg, newCfg, "k8s", "k8s") {
		t.Error("sessionProviderRebuildNeeded = false for a run_as_user-only change under k8s, want true")
	}
	if got, want := providerSwapSummaryFor(oldCfg, newCfg, "k8s", "k8s", false), "pod identity changed"; !strings.Contains(got, want) {
		t.Errorf("providerSwapSummaryFor = %q, want it to contain %q", got, want)
	}
}

func TestK8sSecretProjectionReachesBuiltinAndHybridProviders(t *testing.T) {
	oldConstructor := newSeamBackedK8sProvider
	t.Cleanup(func() { newSeamBackedK8sProvider = oldConstructor })

	wantEnv := []runtime.K8sSecretEnv{{Name: "SERVICE_TOKEN", Secret: "service-auth", Key: "token"}}
	wantMounts := []runtime.K8sSecretMount{{Secret: "service-files", MountPath: "/run/service"}}
	var calls int
	runAsUser, runAsGroup, fsGroup := int64(12345), int64(2000), int64(1001)
	newSeamBackedK8sProvider = func(podSecurity sessionk8s.PodSecurityConfig, env []runtime.K8sSecretEnv, mounts []runtime.K8sSecretMount, cityName string) (runtime.Provider, error) {
		calls++
		if podSecurity.RunAsUser == nil || *podSecurity.RunAsUser != runAsUser ||
			podSecurity.RunAsGroup == nil || *podSecurity.RunAsGroup != runAsGroup ||
			podSecurity.FSGroup == nil || *podSecurity.FSGroup != fsGroup {
			t.Errorf("K8s constructor call %d pod security = %#v, want run_as_user %d, run_as_group %d, fs_group %d", calls, podSecurity, runAsUser, runAsGroup, fsGroup)
		}
		if cityName != "city" {
			t.Errorf("K8s constructor call %d city name = %q, want city", calls, cityName)
		}
		if len(env) != len(wantEnv) || env[0] != wantEnv[0] {
			t.Errorf("K8s constructor call %d secret env = %#v, want %#v", calls, env, wantEnv)
		}
		if len(mounts) != len(wantMounts) || mounts[0] != wantMounts[0] {
			t.Errorf("K8s constructor call %d secret mounts = %#v, want %#v", calls, mounts, wantMounts)
		}
		return runtime.NewFake(), nil
	}

	sc := config.SessionConfig{RemoteMatch: "remote", K8s: config.K8sConfig{
		SecretEnv:    []config.K8sSecretEnv{{Name: "SERVICE_TOKEN", Secret: "service-auth", Key: "token"}},
		SecretMounts: []config.K8sSecretMount{{Secret: "service-files", MountPath: "/run/service"}},
		RunAsUser:    &runAsUser,
		RunAsGroup:   &runAsGroup,
		FSGroup:      &fsGroup,
	}}

	if _, err := buildRuntimeRegistry().New("k8s", sc, "city", t.TempDir()); err != nil {
		t.Fatalf("builtin K8s provider construction: %v", err)
	}
	hybridProvider, err := newHybridProvider(sc, "city", t.TempDir())
	if err != nil {
		t.Fatalf("hybrid provider construction: %v", err)
	}
	router, ok := hybridProvider.(runtime.Router)
	if !ok {
		t.Fatalf("hybrid provider type %T does not expose routing", hybridProvider)
	}
	if route := router.RouteFor("worker-remote"); route.Label != "remote" {
		t.Fatalf("hybrid route = %+v, want remote K8s leg", route)
	}
	if calls != 2 {
		t.Fatalf("K8s provider constructor called %d times, want builtin and hybrid calls", calls)
	}
}

// writeFSHostScript writes an exec runtime whose `protocol` answers
// handshake; `start` records that it ran, and `is-running` answers false.
func writeFSHostScript(t *testing.T, handshake string) (script, startedMarker string) {
	t.Helper()
	dir := t.TempDir()
	script = filepath.Join(dir, "gc-runtime")
	startedMarker = filepath.Join(dir, "started")
	body := "#!/bin/sh\ncase \"$1\" in\n" +
		"  protocol) echo '" + handshake + "' ;;\n" +
		"  start) cat >/dev/null; : > '" + startedMarker + "' ;;\n" +
		"  is-running) echo false ;;\n" +
		"  *) exit 2 ;;\nesac\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, startedMarker
}

// TestExecRuntimeHostCapabilitiesReadTheHandshake pins the exec answer the
// skill and MCP gates read: both capabilities exactly when the script's own
// handshake shares the host filesystem (locality=local with fs.host), none
// for a container on the host (locality alone), fs.host without locality, or
// a handshake that cannot be read.
func TestExecRuntimeHostCapabilitiesReadTheHandshake(t *testing.T) {
	both := runtime.HostCapabilities{SharesHostFilesystem: true, RunsHostPreStart: true}
	for _, tc := range []struct {
		name, handshake string
		want            runtime.HostCapabilities
	}{
		{"local with fs.host", `{"version":0,"capabilities":["fs.host"],"locality":"local"}`, both},
		{"local without fs.host", `{"version":0,"capabilities":[],"locality":"local"}`, runtime.HostCapabilities{}},
		{"fs.host without locality", `{"version":0,"capabilities":["fs.host"]}`, runtime.HostCapabilities{}},
		{"unreadable handshake", `not json`, runtime.HostCapabilities{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script, _ := writeFSHostScript(t, tc.handshake)
			if got := execRuntimeHostCapabilities(script, "city", t.TempDir()); got != tc.want {
				t.Errorf("execRuntimeHostCapabilities = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestRuntimeRegistryExecRuntimesCarryTheSetupBudget pins the [session]
// setup budget on the exec providers the registry builds: a host pre_start
// that outlives setup_timeout fails the start, for a pack runtime and an
// exec: selection alike, before the start op runs.
func TestRuntimeRegistryExecRuntimesCarryTheSetupBudget(t *testing.T) {
	script, started := writeFSHostScript(t, `{"version":0,"capabilities":["fs.host"],"locality":"local"}`)
	cfg := &config.City{Runtimes: map[string]config.DiscoveredRuntime{"pack-rt": {Name: "pack-rt", Command: script}}}
	reg, err := runtimeRegistryForCity(cfg)
	if err != nil {
		t.Fatal(err)
	}
	sc := config.SessionConfig{SetupTimeout: "300ms"}
	for _, selection := range []string{"pack-rt", "exec:" + script} {
		t.Run(selection, func(t *testing.T) {
			sp, err := reg.New(selection, sc, "city", t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			began := time.Now()
			err = sp.Start(context.Background(), "s1", runtime.Config{WorkDir: t.TempDir(), PreStart: []string{"sleep 10"}, AcceptStartupDialogs: new(bool)})
			if err == nil || !strings.Contains(err.Error(), "pre_start[0]") {
				t.Fatalf("Start = %v, want the pre_start's setup deadline", err)
			}
			if took := time.Since(began); took > 5*time.Second {
				t.Errorf("Start took %s, past setup_timeout 300ms and its kill grace", took)
			}
			if _, statErr := os.Stat(started); statErr == nil {
				t.Error("the start op ran after a fatal pre_start")
			}
		})
	}
}

// The herdr runtime names its herdr session after the city. With no city name
// it refuses to construct rather than fall back to herdr's "default" session,
// which is the user's own: its socket and `herdr session stop` would address
// it.
func TestRuntimeRegistryHerdrRefusesEmptyCityName(t *testing.T) {
	for _, tc := range []struct {
		name, cityName, cityPath string
	}{
		{"empty name, no city path", "", ""},
		{"whitespace name", "  \t", ""},
		{"empty name with a city path", "", t.TempDir()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sp, err := newSessionProviderForCityByName(nil, "herdr", config.SessionConfig{}, tc.cityName, tc.cityPath)
			if err == nil {
				t.Fatalf("newSessionProviderForCityByName(herdr, city %q) = %T, want an error", tc.cityName, sp)
			}
			if sp != nil {
				t.Fatalf("provider = %T alongside error %v, want none", sp, err)
			}
			if !strings.Contains(err.Error(), "city name") {
				t.Fatalf("error %q does not say the city name is missing", err)
			}
		})
	}
	sp, err := newSessionProviderForCityByName(nil, "herdr", config.SessionConfig{}, "city", t.TempDir())
	if err != nil {
		t.Fatalf("newSessionProviderForCityByName(herdr, city %q): %v", "city", err)
	}
	assertProviderPkg(t, sp, "herdr")
}
