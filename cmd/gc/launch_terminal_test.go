package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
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
