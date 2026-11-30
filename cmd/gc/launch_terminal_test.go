package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
)

// codexTerminalBuildParams is a city whose [session] provider is
// sessionRuntime and whose providers are given, resolved through the
// production template path (gastownhall/gascity#6073).
func codexTerminalBuildParams(t *testing.T, sessionRuntime string, providers map[string]config.ProviderSpec) *agentBuildParams {
	t.Helper()
	return &agentBuildParams{
		cityName:        "codex-city",
		cityPath:        t.TempDir(),
		workspace:       &config.Workspace{},
		providers:       providers,
		sessionProvider: sessionRuntime,
		lookPath:        func(name string) (string, error) { return filepath.Join("/usr/bin", name), nil },
		fs:              fsys.OSFS{},
		beaconTime:      time.Unix(0, 0),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
}

func codexTerminalAgent(provider string) *config.Agent {
	return &config.Agent{
		Name:     "worker",
		Provider: provider,
		WorkDir:  filepath.Join(".gc", "agents", "codex-terminal"),
	}
}

// assertTerminalRefusal checks err is the launch-needs-terminal refusal for
// agent "worker" on provider "codex" and runtime "subprocess", carrying the
// tmux and ACP remedies.
func assertTerminalRefusal(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want the launch-needs-terminal refusal")
	}
	if !errors.Is(err, config.ErrLaunchNeedsTerminal) {
		t.Fatalf("err = %v, want errors.Is(err, config.ErrLaunchNeedsTerminal)", err)
	}
	msg := err.Error()
	for _, want := range []string{
		`agent "worker"`,
		`provider "codex"`,
		`session runtime "subprocess"`,
		`[session] provider = "subprocess"`,
		`session = "acp"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("err = %q, want it to contain %q", msg, want)
		}
	}
}

func TestResolveTemplate_CodexOnSubprocessRefusesTerminalLaunch(t *testing.T) {
	for _, tc := range []struct {
		name      string
		providers map[string]config.ProviderSpec
	}{
		{name: "builtin alias", providers: builtinProviderAliasesForTest("codex")},
		{name: "legacy name inheritance", providers: map[string]config.ProviderSpec{"codex": {Command: "codex"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := codexTerminalBuildParams(t, "subprocess", tc.providers)
			agent := codexTerminalAgent("codex")
			tp, err := resolveTemplate(p, agent, agent.QualifiedName(), nil)
			assertTerminalRefusal(t, err)
			if tp.Command != "" || tp.TemplateName != "" {
				t.Fatalf("resolveTemplate produced TemplateParams %+v alongside the refusal", tp)
			}
		})
	}
}

// codexSubprocessCity is a city whose [session] provider is subprocess and
// whose pool agent "worker" runs builtin codex with no session override.
func codexSubprocessCity() *config.City {
	return &config.City{
		Session:   config.SessionConfig{Provider: "subprocess"},
		Providers: builtinProviderAliasesForTest("codex"),
		Agents:    []config.Agent{{Name: "worker", Provider: "codex", MaxActiveSessions: intPtr(2)}},
	}
}

func usrBinLookPath(name string) (string, error) { return filepath.Join("/usr/bin", name), nil }

func TestValidateAgentSessionTransport_CodexOnSubprocessRefusedAndPlannerGatesIt(t *testing.T) {
	cfg := codexSubprocessCity()
	agent := &cfg.Agents[0]

	// Legacy build path: production-shaped lookPath on the build params.
	bp := codexTerminalBuildParams(t, "subprocess", cfg.Providers)
	bp.sp = runtime.NewFake()
	assertTerminalRefusal(t, validateAgentSessionTransportForBuild(bp, agent, agent.QualifiedName()))

	// v2 gather: the transport memo records the refusal by qualified name.
	m := &gatherMemo{}
	env := &reconcileEnv{Gen: 1, Cfg: cfg, SP: runtime.NewFake()}
	m.refresh(gatherEnv{CityPath: t.TempDir(), CityName: "codex-city", LookPath: usrBinLookPath}, env, time.Unix(0, 0), nil, nil)
	why := m.transport[agent.QualifiedName()]
	if !strings.Contains(why, `session runtime "subprocess" starts sessions with no terminal`) {
		t.Fatalf("gather transport refusal = %q, want the launch-needs-terminal refusal", why)
	}

	// v2 planner: the refused template plans no create.
	f := newAllocFixture(t, cfg).demand("worker", "w-1")
	f.in.TransportRefused = m.transport
	d := f.decide()
	if got := planSlots(d, "worker"); len(got) != 0 || !traceHas(d, gateTransport) {
		t.Fatalf("plans %v trace %v, want no create refused at %s", got, d.Trace, gateTransport)
	}
}

func TestCmdSessionNew_CodexOnSubprocessRefusedBeforeBead(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "")
	binDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("writing fake codex: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	cityTOML := `[workspace]
name = "codex-city"

[beads]
provider = "file"

[session]
provider = "subprocess"

[providers.codex]
base = "builtin:codex"

[[agent]]
name = "worker"
provider = "codex"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("writing city.toml: %v", err)
	}

	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"worker"}, "", "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatalf("cmdSessionNew = 0, want the terminal refusal; stdout=%s", stdout.String())
	}
	for _, want := range []string{`provider "codex" launches an interactive terminal UI`, `session runtime "subprocess"`} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("stderr = %q, want it to contain %q", stderr.String(), want)
		}
	}
	if all := sessionBeads(t, cityDir); len(all) != 0 {
		t.Fatalf("session beads = %d, want none after the refusal", len(all))
	}
}

// resolveOnRuntimes resolves agent on sessionRuntime and on the default
// runtime with the same city path, workspace and providers, failing on any
// error.
func resolveOnRuntimes(t *testing.T, sessionRuntime string, ws config.Workspace, providers map[string]config.ProviderSpec, agent *config.Agent) (onRuntime, onDefault TemplateParams) {
	t.Helper()
	cityPath := t.TempDir()
	resolve := func(sessionRuntime string) (TemplateParams, error) {
		p := codexTerminalBuildParams(t, sessionRuntime, providers)
		p.cityPath = cityPath
		p.workspace = &ws
		return resolveTemplate(p, agent, agent.QualifiedName(), nil)
	}
	var err error
	onRuntime, err = resolve(sessionRuntime)
	if err != nil {
		t.Fatalf("resolveTemplate on runtime %q: %v", sessionRuntime, err)
	}
	onDefault, err = resolve("")
	if err != nil {
		t.Fatalf("resolveTemplate on the default runtime: %v", err)
	}
	return onRuntime, onDefault
}

func TestResolveTemplate_ACPSessionOnSubprocessIsNotRefused(t *testing.T) {
	codexACP := builtinProviderAliasesForTest("codex")
	spec := codexACP["codex"]
	spec.SupportsACP = boolPtr(true)
	spec.ACPCommand = "codex-acp"
	codexACP["codex"] = spec
	for _, tc := range []struct {
		name      string
		provider  string
		providers map[string]config.ProviderSpec
	}{
		{name: "opencode", provider: "opencode", providers: builtinProviderAliasesForTest("opencode")},
		{name: "terminal provider declared ACP-capable", provider: "codex", providers: codexACP},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := codexTerminalAgent(tc.provider)
			agent.Session = config.SessionTransportACP

			tp, onDefault := resolveOnRuntimes(t, "subprocess", config.Workspace{}, tc.providers, agent)
			if !tp.IsACP || tp.Command != onDefault.Command {
				t.Fatalf("subprocess resolve = (acp %v, %q), want the default runtime's (acp %v, %q)", tp.IsACP, tp.Command, onDefault.IsACP, onDefault.Command)
			}

			bp := codexTerminalBuildParams(t, "subprocess", tc.providers)
			bp.sp = sessionauto.New(runtime.NewFake(), &transportCapableSessionProvider{Fake: runtime.NewFake()})
			if err := validateAgentSessionTransportForBuild(bp, agent, agent.QualifiedName()); err != nil {
				t.Fatalf("validateAgentSessionTransport = %v, want nil for an ACP session", err)
			}
		})
	}
}

func TestResolveTemplate_CodexHeadlessLaunchOnSubprocessIsNotRefused(t *testing.T) {
	headless := builtinProviderAliasesForTest("codex")
	spec := headless["codex"]
	spec.RequiresTerminal = boolPtr(false)
	headless["codex"] = spec
	for _, tc := range []struct {
		name      string
		ws        config.Workspace
		providers map[string]config.ProviderSpec
		agentCmd  string
		want      string
	}{
		{name: "requires_terminal false", providers: headless},
		{name: "workspace start_command", ws: config.Workspace{StartCommand: "codex exec --json"}, providers: builtinProviderAliasesForTest("codex"), want: "codex exec --json"},
		{name: "agent start_command", providers: builtinProviderAliasesForTest("codex"), agentCmd: "codex exec --json", want: "codex exec --json"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := codexTerminalAgent("codex")
			agent.StartCommand = tc.agentCmd
			tp, onDefault := resolveOnRuntimes(t, "subprocess", tc.ws, tc.providers, agent)
			if tp.Command != onDefault.Command || tp.IsACP {
				t.Fatalf("subprocess command = %q (acp %v), want the default runtime's %q", tp.Command, tp.IsACP, onDefault.Command)
			}
			if tc.want != "" && !strings.HasPrefix(tp.Command, tc.want) {
				t.Fatalf("command = %q, want the start_command %q", tp.Command, tc.want)
			}
		})
	}
}

// terminalRuntimesForTest are the session runtimes a codex agent runs on
// today: every selection whose registration does not declare NoTerminal,
// including an exec: script and a pack-declared runtime.
func terminalRuntimesForTest(t *testing.T) (*config.City, []string) {
	t.Helper()
	script, _ := writeFSHostScript(t, `{"version":0,"capabilities":["fs.host"],"locality":"local"}`)
	city := &config.City{Runtimes: map[string]config.DiscoveredRuntime{"pack-rt": {Name: "pack-rt", Command: script}}}
	return city, []string{"", "tmux", "k8s", "herdr", "hybrid", "exec:" + script, "pack-rt", "definitely-not-a-runtime"}
}

func TestRuntimeRegistryOnlySubprocessDeclaresNoTerminal(t *testing.T) {
	city, names := terminalRuntimesForTest(t)
	reg, err := runtimeRegistryForCity(city)
	if err != nil {
		t.Fatalf("runtimeRegistryForCity: %v", err)
	}
	for _, name := range append(append([]string{}, builtinRuntimeNames...), names...) {
		if got, want := reg.HostCapabilities(name, "city", t.TempDir()).NoTerminal, name == "subprocess"; got != want {
			t.Errorf("HostCapabilities(%q).NoTerminal = %v, want %v", name, got, want)
		}
	}
}

func TestResolveTemplate_CodexOnTerminalRuntimesIsNotRefused(t *testing.T) {
	city, names := terminalRuntimesForTest(t)
	// Today's codex: the same provider with no terminal declaration.
	today := builtinProviderAliasesForTest("codex")
	spec := today["codex"]
	spec.RequiresTerminal = boolPtr(false)
	today["codex"] = spec
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			agent := codexTerminalAgent("codex")
			resolve := func(providers map[string]config.ProviderSpec) TemplateParams {
				t.Helper()
				p := codexTerminalBuildParams(t, name, providers)
				p.city = city
				tp, err := resolveTemplate(p, agent, agent.QualifiedName(), nil)
				if err != nil {
					t.Fatalf("resolveTemplate on runtime %q: %v", name, err)
				}
				p.sp = runtime.NewFake()
				if err := validateAgentSessionTransportForBuild(p, agent, agent.QualifiedName()); err != nil {
					t.Fatalf("validateAgentSessionTransport on runtime %q: %v", name, err)
				}
				return tp
			}
			got, want := resolve(builtinProviderAliasesForTest("codex")), resolve(today)
			if got.Command != want.Command || got.IsACP {
				t.Fatalf("command on runtime %q = %q, want today's %q", name, got.Command, want.Command)
			}
		})
	}
}

func TestResolveTemplate_NonCodexProvidersOnSubprocessAreNotRefused(t *testing.T) {
	for _, tc := range []struct {
		name      string
		provider  string
		providers map[string]config.ProviderSpec
	}{
		{name: "from scratch", provider: "x", providers: map[string]config.ProviderSpec{"x": {Command: "x-agent"}}},
		{name: "builtin claude", provider: "claude", providers: builtinProviderAliasesForTest("claude")},
		{name: "legacy claude name", provider: "claude", providers: map[string]config.ProviderSpec{"claude": {Command: "echo"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := codexTerminalAgent(tc.provider)
			tp, onDefault := resolveOnRuntimes(t, "subprocess", config.Workspace{}, tc.providers, agent)
			if tp.Command != onDefault.Command {
				t.Fatalf("subprocess command = %q, want the default runtime's %q", tp.Command, onDefault.Command)
			}
			bp := codexTerminalBuildParams(t, "subprocess", tc.providers)
			bp.sp = runtime.NewFake()
			if err := validateAgentSessionTransportForBuild(bp, agent, agent.QualifiedName()); err != nil {
				t.Fatalf("validateAgentSessionTransport = %v, want nil", err)
			}
		})
	}
}
