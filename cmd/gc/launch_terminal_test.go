package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	"github.com/gastownhall/gascity/internal/session"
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

// The launch-needs-terminal refusal's way off the subprocess runtime, by the
// setting that selected it.
const (
	configRuntimeRemedy = `for the default tmux runtime, remove [session] provider = "subprocess"`
	envRuntimeRemedy    = `GC_SESSION="subprocess" selects it over [session] provider: unset GC_SESSION, or set GC_SESSION=tmux`
)

// assertTerminalRefusal checks err is agent "worker"'s launch-needs-terminal
// refusal for provider "codex" on runtime "subprocess", selected by
// [session] provider.
func assertTerminalRefusal(t *testing.T, err error) {
	t.Helper()
	assertLaunchNeedsTerminal(t, err, configRuntimeRemedy, `agent "worker"`)
}

// assertLaunchNeedsTerminal checks err is the launch-needs-terminal refusal
// for provider "codex" on runtime "subprocess" containing each of wants. It
// carries runtimeRemedy, the remedy of the setting that selected the
// runtime, and not the other setting's, plus the ACP and headless remedies.
func assertLaunchNeedsTerminal(t *testing.T, err error, runtimeRemedy string, wants ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want the launch-needs-terminal refusal")
	}
	if !errors.Is(err, config.ErrLaunchNeedsTerminal) {
		t.Fatalf("err = %v, want errors.Is(err, config.ErrLaunchNeedsTerminal)", err)
	}
	assertLaunchNeedsTerminalText(t, err.Error(), runtimeRemedy, wants...)
}

// assertLaunchNeedsTerminalText is assertLaunchNeedsTerminal for a refusal
// that reaches its reader as text: the gather memo's, or gc session new's
// stderr.
func assertLaunchNeedsTerminalText(t *testing.T, msg, runtimeRemedy string, wants ...string) {
	t.Helper()
	for _, want := range append([]string{
		`provider "codex" launches an interactive terminal UI`,
		`session runtime "subprocess" starts sessions with no terminal`,
		runtimeRemedy,
		`use a provider that supports ACP with session = "acp"`,
		`if this provider's command is headless, set requires_terminal = false on it`,
	}, wants...) {
		if !strings.Contains(msg, want) {
			t.Errorf("err = %q, want it to contain %q", msg, want)
		}
	}
	for _, other := range []string{configRuntimeRemedy, envRuntimeRemedy} {
		if other != runtimeRemedy && strings.Contains(msg, other) {
			t.Errorf("err = %q, want no %q: that setting did not select the runtime", msg, other)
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

	// v2 planner: the refused template plans no create, and its trace
	// record carries the refusal.
	f := newAllocFixture(t, cfg).demand("worker", "w-1")
	f.in.TransportRefused = m.transport
	d := f.decide()
	if got := planSlots(d, "worker"); len(got) != 0 || transportRefusalDetail(d, "worker") != why {
		t.Fatalf("plans %v trace %v, want no create refused at %s with detail %q", got, d.Trace, gateTransport, why)
	}
}

// transportRefusalDetail is the detail of d's transport refusal of
// template, or "" when d records none.
func transportRefusalDetail(d allocDecision, template string) string {
	for _, r := range d.Trace {
		if r.Template == template && r.Reason == "ineligible:"+gateTransport {
			return r.Detail
		}
	}
	return ""
}

// The named planner gate refuses an always-named session whose transport or
// launch the gather memo refused, and traces the refusal as the pool gate
// does.
func TestAllocator_NamedTransportRefusalTracesTheRefusal(t *testing.T) {
	if d := newAllocFixture(t, chatCity("always")).decide(); !hasNamedPlan(d) {
		t.Fatalf("control: plans %+v trace %v, want the always-named session's create", d.Plans, d.Trace)
	}
	const why = `agent "chat": refused`
	f := newAllocFixture(t, chatCity("always"))
	f.in.TransportRefused = map[string]string{"chat": why}
	d := f.decide()
	if hasNamedPlan(d) || transportRefusalDetail(d, "chat") != why {
		t.Fatalf("plans %+v trace %v, want no named create refused at %s with detail %q", d.Plans, d.Trace, gateTransport, why)
	}
}

// The gate judges the runtime the session provider is built from:
// GC_SESSION over [session] provider, untrimmed as the runtime registry
// resolves it, on the build path, in the v2 gather memo and so at the
// planner.
func TestLaunchTerminalGate_FollowsTheRuntimeTheProviderIsBuiltOn(t *testing.T) {
	for _, tc := range []struct {
		name          string
		configured    string
		env           string
		runtimeRemedy string // "": not refused
	}{
		{name: "GC_SESSION selects subprocess", env: "subprocess", runtimeRemedy: envRuntimeRemedy},
		{name: "GC_SESSION overrides a tmux config", configured: "tmux", env: "subprocess", runtimeRemedy: envRuntimeRemedy},
		{name: "config selects subprocess", configured: "subprocess", runtimeRemedy: configRuntimeRemedy},
		{name: "GC_SESSION tmux overrides a subprocess config", configured: "subprocess", env: "tmux"},
		{name: "padded config builds the tmux fallback", configured: " subprocess "},
		{name: "padded GC_SESSION builds the tmux fallback", configured: "subprocess", env: " subprocess "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GC_SESSION", tc.env)
			cfg := codexSubprocessCity()
			cfg.Session.Provider = tc.configured
			agent := &cfg.Agents[0]

			bp := codexTerminalBuildParams(t, tc.configured, cfg.Providers)
			_, resolveErr := resolveTemplate(bp, agent, agent.QualifiedName(), nil)
			bp.sp = runtime.NewFake()
			buildErr := validateAgentSessionTransportForBuild(bp, agent, agent.QualifiedName())

			m := &gatherMemo{}
			env := &reconcileEnv{Gen: 1, Cfg: cfg, SP: runtime.NewFake()}
			m.refresh(gatherEnv{CityPath: t.TempDir(), CityName: "codex-city", LookPath: usrBinLookPath}, env, time.Unix(0, 0), nil, nil)
			why := m.transport[agent.QualifiedName()]
			f := newAllocFixture(t, cfg).demand("worker", "w-1")
			f.in.Endpoints = map[endpointKey]endpointView{"provider:codex": {Gate: gateClosed}}
			f.in.TransportRefused = m.transport
			d := f.decide()

			if tc.runtimeRemedy == "" {
				if resolveErr != nil || buildErr != nil || why != "" {
					t.Fatalf("resolve %v, build %v, gather %q: want no refusal on the runtime the provider is built on", resolveErr, buildErr, why)
				}
				if got := planSlots(d, "worker"); len(got) != 1 {
					t.Fatalf("plans %v trace %v, want the worker's create", got, d.Trace)
				}
				return
			}
			assertLaunchNeedsTerminal(t, resolveErr, tc.runtimeRemedy, `agent "worker"`)
			assertLaunchNeedsTerminal(t, buildErr, tc.runtimeRemedy, `agent "worker"`)
			assertLaunchNeedsTerminalText(t, why, tc.runtimeRemedy, `agent "worker"`)
			if got := planSlots(d, "worker"); len(got) != 0 || transportRefusalDetail(d, "worker") != why {
				t.Fatalf("plans %v trace %v, want no create refused at %s with detail %q", got, d.Trace, gateTransport, why)
			}
		})
	}
}

// codexSessionCity writes a file-store city whose agent "worker" runs builtin
// codex, with [session] provider = sessionRuntime when it is set, and points
// GC_CITY at it with a fake codex binary first on PATH.
func codexSessionCity(t *testing.T, sessionRuntime string) string {
	t.Helper()
	t.Setenv("GC_BEADS", "file")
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
	sessionSection := ""
	if sessionRuntime != "" {
		sessionSection = fmt.Sprintf("[session]\nprovider = %q\n\n", sessionRuntime)
	}
	cityTOML := `[workspace]
name = "codex-city"

[beads]
provider = "file"

` + sessionSection + `[providers.codex]
base = "builtin:codex"

[[agent]]
name = "worker"
provider = "codex"
`
	if err := os.WriteFile(filepath.Join(cityDir, "city.toml"), []byte(cityTOML), 0o644); err != nil {
		t.Fatalf("writing city.toml: %v", err)
	}
	return cityDir
}

// assertSessionNewRefused runs gc session new worker in cityDir and checks
// it refuses the launch with runtimeRemedy before writing a session bead.
func assertSessionNewRefused(t *testing.T, cityDir, runtimeRemedy string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := cmdSessionNew([]string{"worker"}, "", "", "", true, false, 0, &stdout, &stderr); code == 0 {
		t.Fatalf("cmdSessionNew = 0, want the terminal refusal; stdout=%s", stdout.String())
	}
	assertLaunchNeedsTerminalText(t, stderr.String(), runtimeRemedy)
	if all := sessionBeads(t, cityDir); len(all) != 0 {
		t.Fatalf("session beads = %d, want none after the refusal", len(all))
	}
}

func TestCmdSessionNew_CodexOnSubprocessRefusedBeforeBead(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	assertSessionNewRefused(t, codexSessionCity(t, "subprocess"), configRuntimeRemedy)
}

// GC_SESSION, not [session] provider, selects the runtime gc session new
// builds its provider on, so it decides the refusal in both directions.
func TestCmdSessionNew_GCSessionSelectsTheLaunchRuntime(t *testing.T) {
	t.Run("GC_SESSION subprocess is refused", func(t *testing.T) {
		t.Setenv("GC_SESSION", "subprocess")
		assertSessionNewRefused(t, codexSessionCity(t, ""), envRuntimeRemedy)
	})
	t.Run("GC_SESSION over a subprocess config is not refused", func(t *testing.T) {
		t.Setenv("GC_SESSION", "fake")
		cityDir := codexSessionCity(t, "subprocess")
		var stdout, stderr bytes.Buffer
		if code := cmdSessionNew([]string{"worker"}, "", "", "", true, false, 0, &stdout, &stderr); code != 0 {
			t.Fatalf("cmdSessionNew = %d, want 0 on the GC_SESSION runtime; stderr=%s", code, stderr.String())
		}
		if all := sessionBeads(t, cityDir); len(all) != 1 {
			t.Fatalf("session beads = %d, want 1", len(all))
		}
	})
}

// The named and agent-config materializers (gc sling to a named session,
// gc session wake, attach and pin, gc nudge) refuse a terminal launch on the
// runtime their provider is built on before they write a session bead.
func TestMaterializeSession_TerminalLaunchOnSubprocessRefusedBeforeBead(t *testing.T) {
	t.Setenv("GC_SESSION", "subprocess")
	cityDir := codexSessionCity(t, "")
	cfg := &config.City{
		Workspace:     config.Workspace{Name: "codex-city"},
		Providers:     builtinProviderAliasesForTest("codex"),
		Agents:        []config.Agent{{Name: "worker", Provider: "codex"}},
		NamedSessions: []config.NamedSession{{Template: "worker"}},
	}
	for _, tc := range []struct {
		name        string
		materialize func(beads.Store) error
	}{
		{name: "named session", materialize: func(store beads.Store) error {
			_, err := materializeSessionForTemplateWithOptions(cityDir, cfg, store, "worker", io.Discard, ensureSessionForTemplateOptions{})
			return err
		}},
		{name: "agent config", materialize: func(store beads.Store) error {
			_, err := materializeSessionForAgentConfig(cityDir, cfg, store, &cfg.Agents[0], io.Discard)
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			assertLaunchNeedsTerminal(t, tc.materialize(store), envRuntimeRemedy)
			rows, err := store.ListByLabel(session.LabelSession, 0)
			if err != nil {
				t.Fatalf("ListByLabel(session): %v", err)
			}
			if len(rows) != 0 {
				t.Fatalf("session beads = %d, want none after the refusal", len(rows))
			}
		})
	}
}

// Kills: a pool or named create effect that skips the launch-terminal gate,
// minting a row whose terminal launch the city's runtime can never run. The
// refusal comes before any write.
func TestCreateEffect_TerminalLaunchOnSubprocessRefusedBeforeWrite(t *testing.T) {
	t.Setenv("GC_SESSION", "")
	lookPath := func(host *createEffectHost) { host.lookPath = usrBinLookPath }
	for _, tc := range []struct {
		name    string
		harness func(*testing.T) *createHarness
		plan    func(*testing.T, *config.City) createPlan
		named   bool
		agent   string // the refusal's agent: the pool instance, or the named identity
	}{
		{
			name:    "pool",
			harness: func(t *testing.T) *createHarness { return newCreateHarness(t, lookPath) },
			plan:    func(_ *testing.T, cfg *config.City) createPlan { return workerPlan(cfg, "c1", 1) },
			agent:   `agent "worker-1"`,
		},
		{
			name:    "named",
			harness: func(t *testing.T) *createHarness { return newNamedHarness(t, t.TempDir(), lookPath) },
			plan:    func(t *testing.T, cfg *config.City) createPlan { return namedPlan(t, cfg, "c1", "worker") },
			named:   true,
			agent:   `agent "worker"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := codexSubprocessCity()
			cfg.Workspace.Name = "test-city"
			if tc.named {
				cfg.Agents[0].MaxActiveSessions = nil
				cfg.NamedSessions = []config.NamedSession{{Template: "worker", Mode: "always"}}
			}
			store := beads.NewMemStore()
			h := tc.harness(t)
			h.reserve(t, "c1")
			plan := tc.plan(t, cfg)
			h.runAll(t, &createPass{cfg: cfg, sp: runtime.NewFake(), store: store}, plan)
			assertFailedNoWrite(t, h)
			h.assertRefused(t, plan, createStagePrepare)
			assertLaunchNeedsTerminal(t, h.entry(t).Err, configRuntimeRemedy, tc.agent)
			if rows := sessionRows(t, store); len(rows) != 0 {
				t.Fatalf("rows = %+v, want none for a refused terminal launch", rows)
			}
		})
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
