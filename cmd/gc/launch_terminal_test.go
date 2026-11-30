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

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

// codexOnSubprocessCity is the production shape of gastownhall/gascity#6073:
// a city whose agents run builtin codex under the subprocess session
// runtime, which starts children with no terminal and no input channel.
func codexOnSubprocessCity() *config.City {
	return &config.City{
		Workspace: config.Workspace{Provider: "codex"},
		Providers: builtinProviderAliasesForTest("codex"),
		Session:   config.SessionConfig{Provider: "subprocess"},
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex", MaxActiveSessions: intPtr(3)},
		},
	}
}

func launchTerminalTestLookPath(name string) (string, error) {
	return filepath.Join("/usr/bin", name), nil
}

// The desired-state transport check runs the production-shaped validation
// path (real lookPath, city config) that the v2 gather and both allocator
// creates use, and it must refuse a codex agent before any session bead or
// create is planned.
func TestValidateAgentSessionTransport_CodexOnSubprocessRefusesLaunch(t *testing.T) {
	cfg := codexOnSubprocessCity()
	bp := &agentBuildParams{
		workspace:       &cfg.Workspace,
		providers:       cfg.Providers,
		lookPath:        launchTerminalTestLookPath,
		sp:              runtime.NewFake(),
		city:            cfg,
		cityName:        "codex-city",
		cityPath:        t.TempDir(),
		sessionProvider: cfg.Session.Provider,
	}
	cfgAgent := &config.Agent{Name: "worker", Provider: "codex"}

	err := validateAgentSessionTransportForBuild(bp, cfgAgent, cfgAgent.QualifiedName())
	if !errors.Is(err, config.ErrLaunchNeedsTerminal) {
		t.Fatalf("validateAgentSessionTransportForBuild(codex on subprocess) error = %v, want ErrLaunchNeedsTerminal", err)
	}
	if msg := err.Error(); !strings.Contains(msg, `agent "worker"`) || !strings.Contains(msg, `session runtime "subprocess"`) {
		t.Fatalf("refusal %q must name the agent and the runtime", msg)
	}
}

// The v2 gather records the transport refusal for the template, and the
// planner refuses the template at its transport gate with no session
// create planned.
func TestGatherTransportRefusal_CodexOnSubprocessRefusesPlannedCreate(t *testing.T) {
	withoutA7(t)
	cityPath := t.TempDir()
	env := &reconcileEnv{Gen: 1, Cfg: codexOnSubprocessCity(), SP: runtime.NewFake()}
	var memo gatherMemo
	memo.refresh(gatherEnv{LookPath: launchTerminalTestLookPath, CityPath: cityPath, CityName: "codex-city"}, env, gatherNow, nil, nil)

	why, ok := memo.transport["worker"]
	if !ok || !strings.Contains(why, "interactive terminal UI") {
		t.Fatalf("gather memo transport refusal = %q (present %v), want the terminal refusal", why, ok)
	}

	planCfg := &config.City{
		Workspace: config.Workspace{Provider: "codex"},
		Agents:    []config.Agent{allocPoolAgent("worker", 3)},
	}
	f := newAllocFixture(t, planCfg).demand("worker", "w-1")
	f.in.Endpoints = map[endpointKey]endpointView{"provider:codex": {Gate: gateClosed}}
	f.in.TransportRefused = memo.transport
	d := f.decide()
	if got := fmt.Sprint(planSlots(d, "worker")); got != "[]" {
		t.Fatalf("plans for worker = %s, want none", got)
	}
	if !traceHas(d, gateTransport) {
		t.Fatalf("planner trace %v lacks the transport refusal", d.Trace)
	}
}

// writeCodexSubprocessSessionCityTOML writes the on-disk city shape of
// gastownhall/gascity#6073: an agent on builtin codex under a city whose
// session runtime is subprocess.
func writeCodexSubprocessSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	data := []byte(`[workspace]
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
`)
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

// gc session new on a non-worker site exits non-zero with the terminal
// refusal on stderr and creates no session bead.
func TestCmdSessionNew_CodexOnSubprocessRefusedNoBead(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	cityDir := t.TempDir()
	t.Setenv("GC_CITY", cityDir)
	// Put a codex executable on PATH so provider resolution takes the
	// production shape (exec.LookPath finds the provider's command).
	binDir := t.TempDir()
	stub := filepath.Join(binDir, "codex")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("WriteFile(codex stub): %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	writeCodexSubprocessSessionCityTOML(t, cityDir)

	var stdout, stderr bytes.Buffer
	code := cmdSessionNew([]string{"worker"}, "", "", "", true, false, 0, &stdout, &stderr)
	if code == 0 {
		t.Fatalf("cmdSessionNew = 0, want non-zero; stderr=%s", stderr.String())
	}
	if !strings.Contains(stderr.String(), "interactive terminal UI") {
		t.Fatalf("stderr = %q, want the terminal refusal", stderr.String())
	}
	if n := len(sessionBeads(t, cityDir)); n != 0 {
		t.Fatalf("session beads = %d, want none created", n)
	}
}

// An ACP-capable provider with session = "acp" is never refused on a
// subprocess-runtime city: the ACP session does not run the CLI launch, so
// the terminal refusal cannot apply, and its command and transport are
// what they are on a tmux-runtime city.
func TestResolveTemplate_ACPSessionOnSubprocessRuntimeUnchanged(t *testing.T) {
	resolve := func(sessionProvider string) TemplateParams {
		t.Helper()
		params := &agentBuildParams{
			cityName:        "acp-city",
			cityPath:        t.TempDir(),
			workspace:       &config.Workspace{Provider: "opencode"},
			providers:       builtinProviderAliasesForTest("opencode"),
			sessionProvider: sessionProvider,
			lookPath:        launchTerminalTestLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
		}
		agentCfg := &config.Agent{
			Name:     "worker",
			Provider: "opencode",
			Session:  "acp",
			WorkDir:  filepath.Join(".gc", "agents", "acp-subprocess"),
		}
		tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate(opencode acp on %q): %v", sessionProvider, err)
		}
		if !tp.IsACP {
			t.Fatalf("opencode session = \"acp\" resolved non-ACP transport (command %q)", tp.Command)
		}
		return tp
	}
	subprocess, tmux := resolve("subprocess"), resolve("")
	if subprocess.Command != tmux.Command {
		t.Fatalf("subprocess city command %q != tmux city command %q", subprocess.Command, tmux.Command)
	}
	if subprocess.EffectiveSessionProvider != tmux.EffectiveSessionProvider {
		t.Fatalf("subprocess city session provider %q != tmux city %q", subprocess.EffectiveSessionProvider, tmux.EffectiveSessionProvider)
	}
}

// A codex wrapper that clears requires_terminal (a headless launch form)
// resolves on the subprocess runtime with no refusal and the same command
// a tmux-runtime city resolves for it.
func TestResolveTemplate_CodexHeadlessOverrideOnSubprocessUnchanged(t *testing.T) {
	base := config.BasePrefixBuiltin + "codex"
	headless := false
	headlessProviders := map[string]config.ProviderSpec{
		"codex": {Base: &base, RequiresTerminal: &headless},
	}
	resolve := func(providers map[string]config.ProviderSpec, sessionProvider string) TemplateParams {
		t.Helper()
		params := &agentBuildParams{
			cityName:        "codex-city",
			cityPath:        t.TempDir(),
			workspace:       &config.Workspace{Provider: "codex"},
			providers:       providers,
			sessionProvider: sessionProvider,
			lookPath:        launchTerminalTestLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
		}
		agentCfg := &config.Agent{
			Name:     "worker",
			Provider: "codex",
			WorkDir:  filepath.Join(".gc", "agents", "codex-headless"),
		}
		tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate(codex headless on %q): %v", sessionProvider, err)
		}
		return tp
	}
	subprocess := resolve(headlessProviders, "subprocess")
	tmux := resolve(headlessProviders, "")
	if subprocess.Command != tmux.Command {
		t.Fatalf("subprocess city command %q != tmux city command %q", subprocess.Command, tmux.Command)
	}
	if !strings.Contains(subprocess.Command, "codex") {
		t.Fatalf("command %q lost the codex program", subprocess.Command)
	}
}

// Only the subprocess registration declares NoTerminal: every other
// builtin runtime and the unnamed tmux fallback claim nothing, so the
// launch refusal never fires for them.
func TestRuntimeRegistryNoTerminalOnlySubprocess(t *testing.T) {
	for _, name := range runtimeRegistry.Names() {
		got := runtimeRegistry.HostCapabilities(name, "city", t.TempDir()).NoTerminal
		if want := name == "subprocess"; got != want {
			t.Errorf("runtime %q NoTerminal = %v, want %v", name, got, want)
		}
	}
	if runtimeRegistry.HostCapabilities("", "city", t.TempDir()).NoTerminal {
		t.Error("the unnamed default runtime declares NoTerminal")
	}
}

// A codex agent on a runtime whose registration does not declare NoTerminal
// resolves with no refusal and the same command as on the default runtime.
func TestResolveTemplate_CodexOnTerminalRuntimesUnchanged(t *testing.T) {
	// Keep the exec-seam capability probe out of the test's filesystem.
	saved := execRuntimeHostCapabilities
	execRuntimeHostCapabilities = func(_, _, _ string) runtime.HostCapabilities {
		return runtime.HostCapabilities{}
	}
	t.Cleanup(func() { execRuntimeHostCapabilities = saved })

	resolve := func(sessionProvider string, city *config.City) TemplateParams {
		t.Helper()
		params := &agentBuildParams{
			city:            city,
			cityName:        "codex-city",
			cityPath:        t.TempDir(),
			workspace:       &config.Workspace{Provider: "codex"},
			providers:       builtinProviderAliasesForTest("codex"),
			sessionProvider: sessionProvider,
			lookPath:        launchTerminalTestLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
		}
		agentCfg := &config.Agent{
			Name:     "worker",
			Provider: "codex",
			WorkDir:  filepath.Join(".gc", "agents", "codex-terminals"),
		}
		tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate(codex on %q): %v", sessionProvider, err)
		}
		return tp
	}
	want := resolve("", nil)
	packCity := &config.City{Runtimes: map[string]config.DiscoveredRuntime{
		"packrt": {Name: "packrt", Command: "/bin/true", PackName: "test-pack"},
	}}
	for _, rt := range []struct{ name, provider string }{
		{"default", ""},
		{"tmux", "tmux"},
		{"k8s", "k8s"},
		{"herdr", "herdr"},
		{"exec script", "exec:/nonexistent-handshake"},
		{"pack runtime", "packrt"},
	} {
		t.Run(rt.name, func(t *testing.T) {
			var city *config.City
			if rt.provider == "packrt" {
				city = packCity
			}
			tp := resolve(rt.provider, city)
			if tp.Command != want.Command {
				t.Fatalf("command on %q = %q, want the default runtime's %q", rt.provider, tp.Command, want.Command)
			}
		})
	}
}

// Providers that do not inherit the terminal declaration are unchanged on
// the subprocess runtime: another builtin (claude) and a from-scratch
// command provider resolve there exactly as on the default runtime.
func TestResolveTemplate_NonTerminalProvidersOnSubprocessUnchanged(t *testing.T) {
	base := config.BasePrefixBuiltin + "claude"
	providers := map[string]config.ProviderSpec{
		"claude":  {Base: &base},
		"scratch": {Command: "echo", PromptMode: "arg"},
	}
	cityPath := t.TempDir()
	resolve := func(provider, sessionProvider string) TemplateParams {
		t.Helper()
		params := &agentBuildParams{
			cityName:        "plain-city",
			cityPath:        cityPath,
			workspace:       &config.Workspace{Provider: provider},
			providers:       providers,
			sessionProvider: sessionProvider,
			lookPath:        launchTerminalTestLookPath,
			fs:              fsys.OSFS{},
			beaconTime:      time.Unix(0, 0),
			beadNames:       make(map[string]string),
			stderr:          io.Discard,
		}
		agentCfg := &config.Agent{
			Name:     "worker",
			Provider: provider,
			WorkDir:  filepath.Join(".gc", "agents", provider+"-subprocess"),
		}
		tp, err := resolveTemplate(params, agentCfg, agentCfg.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate(%s on %q): %v", provider, sessionProvider, err)
		}
		return tp
	}
	for _, provider := range []string{"claude", "scratch"} {
		subprocess, def := resolve(provider, "subprocess"), resolve(provider, "")
		if subprocess.Command != def.Command {
			t.Errorf("%s: subprocess city command %q != default city command %q", provider, subprocess.Command, def.Command)
		}
	}
}
