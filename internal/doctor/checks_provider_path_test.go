package doctor

import (
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// failLookPath is a PATH lookup where nothing resolves, whatever is installed
// on the machine running the tests.
func failLookPath(string) (string, error) { return "", errors.New("not found") }

// okLookPath is a PATH lookup where everything resolves.
func okLookPath(cmd string) (string, error) { return "/usr/bin/" + cmd, nil }

func providerPathCity() *config.City {
	return &config.City{
		Agents: []config.Agent{{Name: "worker", Provider: "ghost"}},
		Providers: map[string]config.ProviderSpec{
			"ghost": {Command: "ghost-cli"},
		},
	}
}

func TestProviderPathCheck_NoConfig(t *testing.T) {
	r := NewProviderPathCheck(nil, exec.LookPath).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %v, want OK", r.Status)
	}
}

func TestProviderPathCheck_ResolvesCleanly(t *testing.T) {
	r := NewProviderPathCheck(providerPathCity(), okLookPath).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %v (%s), want OK", r.Status, r.Message)
	}
}

func TestProviderPathCheck_FlagsMissingCommand(t *testing.T) {
	r := NewProviderPathCheck(providerPathCity(), failLookPath).Run(&CheckContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %v (%s), want Error", r.Status, r.Message)
	}
	if r.Severity != SeverityBlocking {
		t.Errorf("severity = %v, want blocking; the listed templates cannot start at all", r.Severity)
	}
	if len(r.Details) != 1 {
		t.Fatalf("details = %v, want one line", r.Details)
	}
	if !strings.Contains(r.Details[0], `"ghost"`) || !strings.Contains(r.Details[0], `"ghost-cli"`) {
		t.Errorf("detail = %q, want the provider and its command named", r.Details[0])
	}
	if !strings.Contains(r.Details[0], "worker") {
		t.Errorf("detail = %q, want the affected template named", r.Details[0])
	}
	if r.FixHint == "" {
		t.Error("want a fix hint; the operator has to know what to install")
	}
}

// TestProviderPathCheck_GroupsByProvider keeps the finding proportional to the
// fault: one uninstalled binary is one problem, however many agents name it.
func TestProviderPathCheck_GroupsByProvider(t *testing.T) {
	cfg := providerPathCity()
	cfg.Agents = append(cfg.Agents,
		config.Agent{Name: "second", Provider: "ghost"},
		config.Agent{Name: "third", Provider: "ghost"},
	)
	r := NewProviderPathCheck(cfg, failLookPath).Run(&CheckContext{})
	if len(r.Details) != 1 {
		t.Fatalf("details = %v, want one grouped finding for one missing binary", r.Details)
	}
	for _, name := range []string{"worker", "second", "third"} {
		if !strings.Contains(r.Details[0], name) {
			t.Errorf("detail = %q, want %q listed", r.Details[0], name)
		}
	}
}

// TestProviderPathCheck_SkipsStartCommandAgents mirrors provider-parity:
// start_command bypasses ProviderSpec entirely, so ResolveProvider never
// consults PATH for those agents and this check has nothing to say about them.
func TestProviderPathCheck_SkipsStartCommandAgents(t *testing.T) {
	cfg := &config.City{
		Agents: []config.Agent{{Name: "worker", StartCommand: "ghost-cli --serve"}},
		Providers: map[string]config.ProviderSpec{
			"ghost": {Command: "ghost-cli"},
		},
	}
	r := NewProviderPathCheck(cfg, failLookPath).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %v (%s), want OK", r.Status, r.Message)
	}
}

// TestProviderPathCheck_ChecksWorkspaceDefaultWithoutAgents covers the fresh
// city: workspace.provider is set, the agents have not arrived yet, and the
// default still has to resolve before the first template can start.
func TestProviderPathCheck_ChecksWorkspaceDefaultWithoutAgents(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Provider: "ghost"},
		Providers: map[string]config.ProviderSpec{
			"ghost": {Command: "ghost-cli"},
		},
	}
	r := NewProviderPathCheck(cfg, failLookPath).Run(&CheckContext{})
	if r.Status != StatusError {
		t.Fatalf("status = %v (%s), want Error", r.Status, r.Message)
	}
}

// TestProviderPathCheck_IgnoresNonPathResolutionErrors keeps this check
// single-purpose. An undeclared provider reference is a config fault that
// config-refs and provider-catalog already report; repeating it here would
// make one bad reference fail several checks and bury the PATH signal.
func TestProviderPathCheck_IgnoresNonPathResolutionErrors(t *testing.T) {
	cfg := &config.City{
		Agents:    []config.Agent{{Name: "worker", Provider: "undeclared"}},
		Providers: map[string]config.ProviderSpec{},
	}
	r := NewProviderPathCheck(cfg, failLookPath).Run(&CheckContext{})
	if r.Status != StatusOK {
		t.Fatalf("status = %v (%s), want OK — unknown-provider is not this check's finding", r.Status, r.Message)
	}
}

// TestProviderPathCheck_WarmupEligible pins the opt-in. `gc start` runs the
// warm-up-eligible checks.
func TestProviderPathCheck_WarmupEligible(t *testing.T) {
	if !NewProviderPathCheck(providerPathCity(), okLookPath).WarmupEligible() {
		t.Error("provider-path must run in the gc start warm-up scan")
	}
}

func TestProviderPathCheck_CannotFix(t *testing.T) {
	c := NewProviderPathCheck(providerPathCity(), failLookPath)
	if c.CanFix() {
		t.Error("CanFix() = true; installing a provider CLI is not the doctor's job")
	}
	if err := c.Fix(&CheckContext{}); err != nil {
		t.Errorf("Fix() = %v, want nil", err)
	}
}

// onlyClaude is a PATH lookup on a host with claude installed and nothing else.
func onlyClaude(cmd string) (string, error) {
	if cmd == "claude" {
		return "/usr/bin/claude", nil
	}
	return "", errors.New("not found")
}

// builtinProviders declares the named built-ins in the city's provider catalog.
func builtinProviders(names ...string) map[string]config.ProviderSpec {
	out := map[string]config.ProviderSpec{}
	for _, name := range names {
		base := "builtin:" + name
		out[name] = config.ProviderSpec{Base: &base}
	}
	return out
}

// assertAdvisory checks the result for a missing provider nothing active needs.
func assertAdvisory(t *testing.T, r *CheckResult) {
	t.Helper()
	if r.Status != StatusWarning || r.Severity != SeverityAdvisory {
		t.Fatalf("status = %v, severity = %v (%s), want an advisory warning", r.Status, r.Severity, r.Message)
	}
	// gc start's warm-up mail shows the message and hint only.
	if !strings.Contains(r.Message, "not used by an active configured agent") || !strings.Contains(r.Message, "codex") {
		t.Errorf("message = %q, want the provider named as unused", r.Message)
	}
}

func TestProviderPathCheck_UnusedListedProviderIsAdvisory(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Provider: "claude"},
		Providers: builtinProviders("claude", "codex"),
		Agents:    []config.Agent{{Name: "worker"}},
	}
	config.InjectImplicitAgents(cfg)
	assertAdvisory(t, NewProviderPathCheck(cfg, onlyClaude).Run(&CheckContext{}))
}

func TestProviderPathCheck_SuspendedAgentIsAdvisory(t *testing.T) {
	cfg := &config.City{
		Providers: builtinProviders("codex"),
		Agents:    []config.Agent{{Name: "worker", Provider: "codex", Suspended: true}},
	}
	assertAdvisory(t, NewProviderPathCheck(cfg, onlyClaude).Run(&CheckContext{}))
}

func TestProviderPathCheck_AgentInSuspendedRigIsAdvisory(t *testing.T) {
	cfg := &config.City{
		Providers: builtinProviders("codex"),
		Rigs:      []config.Rig{{Name: "frontend", Path: "frontend", SuspendedOnStart: true}},
		Agents:    []config.Agent{{Name: "worker", Dir: "frontend", Provider: "codex"}},
	}
	assertAdvisory(t, NewProviderPathCheck(cfg, onlyClaude).Run(&CheckContext{CityPath: t.TempDir()}))
}

func TestProviderPathCheck_MixedIsBlockingAndKeepsThemApart(t *testing.T) {
	cfg := &config.City{
		Providers: builtinProviders("codex", "gemini"),
		Agents: []config.Agent{
			{Name: "worker", Provider: "codex"},
			{Name: "idle", Provider: "gemini", Suspended: true},
		},
	}
	r := NewProviderPathCheck(cfg, onlyClaude).Run(&CheckContext{})
	if r.Status != StatusError || r.Severity != SeverityBlocking {
		t.Fatalf("status = %v, severity = %v (%s), want a blocking error", r.Status, r.Severity, r.Message)
	}
	if len(r.Details) != 2 {
		t.Fatalf("details = %v, want one line per provider", r.Details)
	}
	if !strings.Contains(r.Details[0], "codex") || !strings.Contains(r.Details[0], "no session can start for worker") {
		t.Errorf("first detail = %q, want the blocking provider first", r.Details[0])
	}
	if !strings.Contains(r.Details[1], "gemini") || !strings.Contains(r.Details[1], "not used by an active configured agent") {
		t.Errorf("second detail = %q, want gemini reported as unused", r.Details[1])
	}
}

func TestProviderPathCheck_MissingWorkspaceDefaultBlocks(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Provider: "codex"},
		Providers: builtinProviders("claude", "codex"),
		Agents:    []config.Agent{{Name: "worker", Provider: "claude"}},
	}
	r := NewProviderPathCheck(cfg, onlyClaude).Run(&CheckContext{})
	if r.Status != StatusError || r.Severity != SeverityBlocking {
		t.Fatalf("status = %v, severity = %v (%s), want a blocking error", r.Status, r.Severity, r.Message)
	}
}
