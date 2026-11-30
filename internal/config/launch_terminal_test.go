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
