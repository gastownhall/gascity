package config

import "testing"

func TestResolveProviderHeadlessCodexLaunchNeedsNoTerminal(t *testing.T) {
	headless := explicitBuiltins("codex")
	spec := headless["codex"]
	spec.RequiresTerminal = boolPtr(false)
	headless["codex"] = spec
	for _, tc := range []struct {
		name      string
		agent     Agent
		ws        Workspace
		providers map[string]ProviderSpec
	}{
		{name: "requires_terminal false", agent: Agent{Name: "worker", Provider: "codex"}, providers: headless},
		{name: "workspace start_command", agent: Agent{Name: "worker", Provider: "codex"}, ws: Workspace{StartCommand: "codex exec --json"}, providers: explicitBuiltins("codex")},
		{name: "agent start_command", agent: Agent{Name: "worker", Provider: "codex", StartCommand: "codex exec --json"}, providers: explicitBuiltins("codex")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp, err := ResolveProvider(&tc.agent, &tc.ws, tc.providers, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if rp.RequiresTerminal || rp.LaunchNeedsTerminal("") {
				t.Fatalf("RequiresTerminal = %v, want false: the launch is not codex's terminal UI", rp.RequiresTerminal)
			}
		})
	}
}

func TestResolveProviderRequiresTerminalOnlyThroughCodex(t *testing.T) {
	codexBase := BuiltinProviderAlias("codex")
	codexBase.Command = "codex"
	for _, tc := range []struct {
		name      string
		provider  string
		providers map[string]ProviderSpec
		want      bool
	}{
		{name: "base builtin:codex", provider: "x", providers: map[string]ProviderSpec{"x": BuiltinProviderAlias("codex")}, want: true},
		{name: "base builtin:codex with command", provider: "x", providers: map[string]ProviderSpec{"x": codexBase}, want: true},
		{name: "legacy codex name", provider: "codex", providers: map[string]ProviderSpec{"codex": {Command: "codex"}}, want: true},
		{name: "from scratch", provider: "x", providers: map[string]ProviderSpec{"x": {Command: "x-agent"}}},
		{name: "builtin claude", provider: "claude", providers: explicitBuiltins("claude")},
		{name: "legacy claude name", provider: "claude", providers: map[string]ProviderSpec{"claude": {Command: "echo"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp, err := ResolveProvider(&Agent{Name: "worker", Provider: tc.provider}, &Workspace{}, tc.providers, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if rp.RequiresTerminal != tc.want {
				t.Fatalf("RequiresTerminal = %v, want %v", rp.RequiresTerminal, tc.want)
			}
		})
	}
}

func TestLaunchNeedsTerminal(t *testing.T) {
	terminal := &ResolvedProvider{Name: "codex", RequiresTerminal: true}
	headless := &ResolvedProvider{Name: "x"}
	for _, tc := range []struct {
		name      string
		rp        *ResolvedProvider
		transport string
		want      bool
	}{
		{name: "terminal default", rp: terminal, want: true},
		{name: "terminal tmux", rp: terminal, transport: SessionTransportTmux, want: true},
		{name: "terminal acp", rp: terminal, transport: SessionTransportACP},
		{name: "terminal padded acp", rp: terminal, transport: " acp "},
		{name: "headless default", rp: headless},
		{name: "headless tmux", rp: headless, transport: SessionTransportTmux},
		{name: "nil provider", rp: nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rp.LaunchNeedsTerminal(tc.transport); got != tc.want {
				t.Fatalf("LaunchNeedsTerminal(%q) = %v, want %v", tc.transport, got, tc.want)
			}
		})
	}
}

func TestBuiltinRequiresTerminalOnlyCodex(t *testing.T) {
	for name, spec := range BuiltinProviders() {
		if got, want := derefBool(spec.RequiresTerminal), name == "codex"; got != want {
			t.Errorf("builtin %q RequiresTerminal = %v, want %v", name, got, want)
		}
	}
}
