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
// runtime with the same providers, failing on any error.
func resolveOnRuntimes(t *testing.T, sessionRuntime string, providers map[string]config.ProviderSpec, agent *config.Agent) (onRuntime, onDefault TemplateParams) {
	t.Helper()
	var err error
	onRuntime, err = resolveTemplate(codexTerminalBuildParams(t, sessionRuntime, providers), agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate on runtime %q: %v", sessionRuntime, err)
	}
	onDefault, err = resolveTemplate(codexTerminalBuildParams(t, "", providers), agent, agent.QualifiedName(), nil)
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

			tp, onDefault := resolveOnRuntimes(t, "subprocess", tc.providers, agent)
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
