package main

import (
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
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
