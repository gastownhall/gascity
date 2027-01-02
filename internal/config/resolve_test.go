package config

import (
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// --- helper lookPath functions ---

func lookPathAll(name string) (string, error) {
	return "/usr/bin/" + name, nil
}

func lookPathNone(string) (string, error) {
	return "", fmt.Errorf("not found")
}

func lookPathOnly(bins ...string) LookPathFunc {
	set := make(map[string]bool, len(bins))
	for _, b := range bins {
		set[b] = true
	}
	return func(name string) (string, error) {
		if set[name] {
			return "/usr/bin/" + name, nil
		}
		return "", fmt.Errorf("not found: %s", name)
	}
}

func explicitBuiltins(names ...string) map[string]ProviderSpec {
	providers := make(map[string]ProviderSpec, len(names))
	for _, name := range names {
		base := BasePrefixBuiltin + name
		providers[name] = ProviderSpec{Base: &base}
	}
	return providers
}

// --- ResolveProvider tests ---

// not_ready_markers is provider data. The builtin copilot ships the text
// Copilot prints when it drops a submitted prompt before its managed policy
// loads; a provider based on it inherits that, and its own list
// replaces it.
func TestResolveProviderNotReadyMarkers(t *testing.T) {
	custom := map[string]ProviderSpec{
		"copilot":  {Base: basePtr("builtin:copilot")},
		"inherits": {Base: basePtr("builtin:copilot")},
		"replaces": {Base: basePtr("builtin:copilot"), NotReadyMarkers: []string{"still warming up"}},
	}
	for name, want := range map[string][]string{
		"copilot":  {"policy is still loading"},
		"inherits": {"policy is still loading"},
		"replaces": {"still warming up"},
	} {
		rp, err := ResolveProvider(&Agent{Name: "worker", Provider: name}, nil, custom, lookPathOnly("copilot"))
		if err != nil {
			t.Fatalf("ResolveProvider(%s): %v", name, err)
		}
		if !reflect.DeepEqual(rp.NotReadyMarkers, want) {
			t.Errorf("%s NotReadyMarkers = %q, want %q", name, rp.NotReadyMarkers, want)
		}
	}
}

func TestResolveProviderAgentStartCommand(t *testing.T) {
	delay := 1250
	emitsPermissionWarning := true
	agent := &Agent{
		Name:                   "worker",
		StartCommand:           "my-custom-cli --flag",
		ReadyDelayMs:           &delay,
		ReadyPromptPrefix:      "ready> ",
		ProcessNames:           []string{"my-custom-cli"},
		EmitsPermissionWarning: &emitsPermissionWarning,
		ResumeCommand:          "my-custom-cli --resume {{.SessionKey}}",
	}
	rp, err := ResolveProvider(agent, nil, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "my-custom-cli --flag" {
		t.Errorf("Command = %q, want %q", rp.Command, "my-custom-cli --flag")
	}
	if rp.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q", rp.PromptMode, "none")
	}
	if !reflect.DeepEqual(rp.ProcessNames, []string{"my-custom-cli"}) {
		t.Errorf("ProcessNames = %v, want [my-custom-cli]", rp.ProcessNames)
	}
	if rp.ReadyDelayMs != delay {
		t.Errorf("ReadyDelayMs = %d, want %d", rp.ReadyDelayMs, delay)
	}
	if rp.ReadyPromptPrefix != "ready> " {
		t.Errorf("ReadyPromptPrefix = %q, want %q", rp.ReadyPromptPrefix, "ready> ")
	}
	if !rp.EmitsPermissionWarning {
		t.Error("EmitsPermissionWarning = false, want true")
	}
	if rp.ResumeCommand != "my-custom-cli --resume {{.SessionKey}}" {
		t.Errorf("ResumeCommand = %q, want agent resume command", rp.ResumeCommand)
	}
}

func TestResolveProviderAgentStartCommandHonorsExplicitPromptMode(t *testing.T) {
	agent := &Agent{
		Name:         "mayor",
		StartCommand: "my-custom-cli --flag",
		PromptMode:   "arg",
		PromptFlag:   "--prompt",
	}
	rp, err := ResolveProvider(agent, nil, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", rp.PromptMode, "arg")
	}
	if rp.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want %q", rp.PromptFlag, "--prompt")
	}
}

func TestResolveProviderForkFlag(t *testing.T) {
	// claude carries the fork verb; the resolved provider must surface it so the
	// fork-launch command form (--resume <parent> --fork-session --session-id) is
	// available.
	claude := &Agent{Name: "warm", Provider: "claude"}
	rp, err := ResolveProvider(claude, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider(claude): %v", err)
	}
	if rp.ForkFlag != "--fork-session" {
		t.Errorf("claude ForkFlag = %q, want --fork-session", rp.ForkFlag)
	}

	// codex has no fork verb; ForkFlag must stay empty so a fork launch on codex
	// fails loud rather than silently degrading to fresh.
	codex := &Agent{Name: "cold", Provider: "codex"}
	rpc, err := ResolveProvider(codex, nil, explicitBuiltins("codex"), lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider(codex): %v", err)
	}
	if rpc.ForkFlag != "" {
		t.Errorf("codex ForkFlag = %q, want empty", rpc.ForkFlag)
	}
}

func TestResolveProviderAgentProvider(t *testing.T) {
	agent := &Agent{Name: "mayor", Provider: "claude"}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Name != "claude" {
		t.Errorf("Name = %q, want %q", rp.Name, "claude")
	}
	if rp.Command != "claude" {
		t.Errorf("Command = %q, want %q", rp.Command, "claude")
	}
	// After migration, CommandString() is just "claude" -- schema flags come from ResolveDefaultArgs.
	cs := rp.CommandString()
	if cs != "claude" {
		t.Errorf("CommandString() = %q, want %q", cs, "claude")
	}
	defaultArgs := rp.ResolveDefaultArgs()
	wantArgs := []string{"--dangerously-skip-permissions", "--effort", "max"}
	if len(defaultArgs) != len(wantArgs) {
		t.Errorf("ResolveDefaultArgs() = %v, want %v", defaultArgs, wantArgs)
	} else {
		for i, w := range wantArgs {
			if defaultArgs[i] != w {
				t.Errorf("ResolveDefaultArgs()[%d] = %q, want %q", i, defaultArgs[i], w)
			}
		}
	}
}

func TestResolveProviderWorkspaceProvider(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{Name: "city", Provider: "codex"}
	rp, err := ResolveProvider(agent, ws, explicitBuiltins("codex"), lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Name != "codex" {
		t.Errorf("Name = %q, want %q", rp.Name, "codex")
	}
	// After migration, CommandString() is just "codex" -- schema flags come from ResolveDefaultArgs.
	if rp.CommandString() != "codex" {
		t.Errorf("CommandString() = %q, want %q", rp.CommandString(), "codex")
	}
	defaultArgs := rp.ResolveDefaultArgs()
	// No model or effort flags: codex uses the user's own config for both.
	codexWantArgs := []string{
		"--dangerously-bypass-approvals-and-sandbox",
	}
	if len(defaultArgs) != len(codexWantArgs) {
		t.Errorf("ResolveDefaultArgs() = %v, want %v", defaultArgs, codexWantArgs)
	} else {
		for i, w := range codexWantArgs {
			if defaultArgs[i] != w {
				t.Errorf("ResolveDefaultArgs()[%d] = %q, want %q", i, defaultArgs[i], w)
			}
		}
	}
	if rp.ResumeFlag != "resume" {
		t.Errorf("ResumeFlag = %q, want resume", rp.ResumeFlag)
	}
	if rp.ResumeStyle != "subcommand" {
		t.Errorf("ResumeStyle = %q, want subcommand", rp.ResumeStyle)
	}
	if rp.ReadyPromptPrefix != "› " {
		t.Errorf("ReadyPromptPrefix = %q, want %q", rp.ReadyPromptPrefix, "› ")
	}
}

func TestResolveProviderOptionsSchemaByKeyMergesChoices(t *testing.T) {
	base := BasePrefixBuiltin + "codex"
	providers := map[string]ProviderSpec{
		"codex": {
			Base:               &base,
			OptionsSchemaMerge: "by_key",
			OptionDefaults: map[string]string{
				"effort": "low",
				"model":  "gpt-5.4-mini",
			},
			OptionsSchema: []ProviderOption{{
				Key:     "model",
				Label:   "Model",
				Type:    "select",
				Default: "",
				Choices: []OptionChoice{{
					Value:       "gpt-5.4-mini",
					Label:       "GPT-5.4 Mini",
					FlagArgs:    []string{"--model", "gpt-5.4-mini"},
					FlagAliases: [][]string{{"-m", "gpt-5.4-mini"}},
				}},
			}},
		},
	}

	defaultResolved, err := ResolveProvider(&Agent{Name: "worker"}, &Workspace{Provider: "codex"}, providers, lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider default agent: %v", err)
	}
	defaultArgs := strings.Join(defaultResolved.ResolveDefaultArgs(), " ")
	if !strings.Contains(defaultArgs, "--model gpt-5.4-mini") {
		t.Fatalf("ResolveDefaultArgs() = %v, missing city-added default model", defaultResolved.ResolveDefaultArgs())
	}

	optInAgent := &Agent{
		Name: "polecat",
		OptionDefaults: map[string]string{
			"model": "gpt-5.5",
		},
	}
	optInResolved, err := ResolveProvider(optInAgent, &Workspace{Provider: "codex"}, providers, lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider opt-in agent: %v", err)
	}
	optInArgs := strings.Join(optInResolved.ResolveDefaultArgs(), " ")
	if !strings.Contains(optInArgs, "--model gpt-5.5") {
		t.Fatalf("ResolveDefaultArgs() = %v, missing preserved built-in opt-in model", optInResolved.ResolveDefaultArgs())
	}
	if strings.Contains(optInArgs, "gpt-5.4-mini") {
		t.Fatalf("ResolveDefaultArgs() = %v, default model survived agent override", optInResolved.ResolveDefaultArgs())
	}
}

func TestResolveProviderRequiresExplicitBuiltinCatalogEntry(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "claude"}
	_, err := ResolveProvider(agent, nil, nil, lookPathOnly("claude"))
	if err == nil {
		t.Fatal("expected builtin provider reference to require an explicit catalog entry")
	}
	if !strings.Contains(err.Error(), `provider "claude" is not in the explicit provider catalog`) {
		t.Fatalf("error = %v, want explicit catalog guidance", err)
	}
}

func TestAgentProcessNamesResolvesExplicitProvider(t *testing.T) {
	cfg := &City{
		Workspace: Workspace{Name: "city", Provider: "codex"},
		Providers: explicitBuiltins("codex"),
	}

	got := AgentProcessNames(cfg, Agent{Name: "worker"}, lookPathOnly("codex"))
	want := []string{"codex", "codex-raw"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AgentProcessNames() = %v, want %v", got, want)
	}
}

func TestAgentProcessNamesPrefersAgentOverride(t *testing.T) {
	agent := Agent{Name: "worker", ProcessNames: []string{"custom-agent"}}
	cfg := &City{
		Workspace: Workspace{Name: "city", Provider: "codex"},
	}

	got := AgentProcessNames(cfg, agent, lookPathNone)
	want := []string{"custom-agent"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("AgentProcessNames() = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if agent.ProcessNames[0] != "custom-agent" {
		t.Fatalf("agent process name mutated to %q", agent.ProcessNames[0])
	}
}

func TestResolveProviderWorkspaceStartCommand(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{Name: "city", StartCommand: "my-agent --flag"}
	rp, err := ResolveProvider(agent, ws, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "my-agent --flag" {
		t.Errorf("Command = %q, want %q", rp.Command, "my-agent --flag")
	}
	if rp.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q", rp.PromptMode, "none")
	}
}

// TestResolveProviderWorkspaceStartCommandWithProvider verifies that
// workspace.start_command overrides the provider command when a provider
// name is resolved (via workspace.provider or auto-detect), preserving
// provider settings like PromptMode while clearing schema-managed flags.
func TestResolveProviderWorkspaceStartCommandWithProvider(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{Name: "city", Provider: "claude", StartCommand: "claude --auto"}
	rp, err := ResolveProvider(agent, ws, explicitBuiltins("claude"), lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "claude --auto" {
		t.Errorf("Command = %q, want %q", rp.Command, "claude --auto")
	}
	if rp.CommandString() != "claude --auto" {
		t.Errorf("CommandString() = %q, want %q (Args should be nil)", rp.CommandString(), "claude --auto")
	}
	// Schema-managed defaults must be cleared so they aren't appended.
	if len(rp.ResolveDefaultArgs()) != 0 {
		t.Errorf("ResolveDefaultArgs() = %v, want nil (start_command is complete command)", rp.ResolveDefaultArgs())
	}
	// Provider settings should be preserved.
	if rp.Name != "claude" {
		t.Errorf("Name = %q, want %q (provider settings should be preserved)", rp.Name, "claude")
	}
	builtins := BuiltinProviders()
	claudeSpec := builtins["claude"]
	if rp.ReadyPromptPrefix != claudeSpec.ReadyPromptPrefix {
		t.Errorf("ReadyPromptPrefix = %q, want %q", rp.ReadyPromptPrefix, claudeSpec.ReadyPromptPrefix)
	}
}

// TestResolveProviderAgentStartCommandWinsOverWorkspace verifies that
// agent.start_command takes precedence over workspace.start_command.
func TestResolveProviderAgentStartCommandWinsOverWorkspace(t *testing.T) {
	agent := &Agent{Name: "worker", StartCommand: "my-agent --custom"}
	ws := &Workspace{Name: "city", Provider: "claude", StartCommand: "claude --auto"}
	rp, err := ResolveProvider(agent, ws, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "my-agent --custom" {
		t.Errorf("Command = %q, want %q (agent.StartCommand should win)", rp.Command, "my-agent --custom")
	}
}

func TestResolveProviderAgentLifecycleSurvivesStartCommandEscapeHatch(t *testing.T) {
	agent := &Agent{
		Name:         "scripted",
		StartCommand: "env GC_LOG_LEVEL=debug custom-once --work",
		Lifecycle:    AgentLifecycleOneShot,
	}
	rp, err := ResolveProvider(agent, &Workspace{Name: "city", Provider: "claude"}, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if got, want := rp.Lifecycle, AgentLifecycleOneShot; got != want {
		t.Fatalf("Lifecycle = %q, want %q", got, want)
	}
}

func TestResolveProviderAutoDetect(t *testing.T) {
	agent := &Agent{Name: "worker"}
	rp, err := ResolveProvider(agent, nil, nil, lookPathOnly("codex"))
	if err == nil {
		t.Fatalf("ResolveProvider returned %v, want error without explicit provider", rp)
	}
	if !strings.Contains(err.Error(), "provider is required") {
		t.Fatalf("error = %v, want missing provider error", err)
	}
}

func TestResolveProviderAutoDetectNone(t *testing.T) {
	agent := &Agent{Name: "worker"}
	_, err := ResolveProvider(agent, nil, nil, lookPathNone)
	if err == nil {
		t.Fatal("expected error when no provider found")
	}
}

func TestResolveProviderAgentOverridesWorkspace(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "claude"}
	ws := &Workspace{Name: "city", Provider: "codex"}
	rp, err := ResolveProvider(agent, ws, explicitBuiltins("claude", "codex"), lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Name != "claude" {
		t.Errorf("Name = %q, want %q (agent.Provider should win)", rp.Name, "claude")
	}
}

func TestResolveProviderStartCommandWinsOverProvider(t *testing.T) {
	agent := &Agent{Name: "mayor", StartCommand: "custom-cmd", Provider: "claude"}
	rp, err := ResolveProvider(agent, nil, nil, lookPathNone)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "custom-cmd" {
		t.Errorf("Command = %q, want %q", rp.Command, "custom-cmd")
	}
}

func TestResolveProviderCityOverridesBuiltin(t *testing.T) {
	agent := &Agent{Name: "mayor", Provider: "claude"}
	cityProviders := map[string]ProviderSpec{
		"claude": {
			Command:      "claude",
			Args:         []string{"--custom-flag"},
			PromptMode:   "flag",
			PromptFlag:   "--prompt",
			ReadyDelayMs: 20000,
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.CommandString() != "claude --custom-flag" {
		t.Errorf("CommandString() = %q, want %q", rp.CommandString(), "claude --custom-flag")
	}
	if rp.PromptMode != "flag" {
		t.Errorf("PromptMode = %q, want %q", rp.PromptMode, "flag")
	}
	if rp.ReadyDelayMs != 20000 {
		t.Errorf("ReadyDelayMs = %d, want 20000", rp.ReadyDelayMs)
	}
}

func TestResolveProviderUserDefinedProvider(t *testing.T) {
	agent := &Agent{Name: "scout", Provider: "kiro"}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command:          "kiro-cli",
			Args:             []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"},
			PromptMode:       "arg",
			ReadyDelayMs:     5000,
			ProcessNames:     []string{"kiro", "node"},
			SupportsHooks:    boolPtr(true),
			InstructionsFile: "AGENTS.md",
			ResumeFlag:       "--resume",
			ResumeStyle:      "flag",
			Env:              map[string]string{"KIRO_AGENT_MODE": "headless"},
			PermissionModes:  map[string]string{"unrestricted": "--trust-mode full"},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Name != "kiro" {
		t.Errorf("Name = %q, want %q", rp.Name, "kiro")
	}
	if rp.CommandString() != "kiro-cli chat --no-interactive --agent gascity --trust-all-tools" {
		t.Errorf("CommandString() = %q, want %q", rp.CommandString(), "kiro-cli chat --no-interactive --agent gascity --trust-all-tools")
	}
	if rp.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000", rp.ReadyDelayMs)
	}
	if len(rp.ProcessNames) != 2 || rp.ProcessNames[0] != "kiro" || rp.ProcessNames[1] != "node" {
		t.Errorf("ProcessNames = %v, want [kiro node]", rp.ProcessNames)
	}
	if !rp.SupportsHooks {
		t.Error("SupportsHooks = false, want true")
	}
	if rp.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", rp.InstructionsFile, "AGENTS.md")
	}
	if rp.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want %q", rp.ResumeFlag, "--resume")
	}
	if rp.ResumeStyle != "flag" {
		t.Errorf("ResumeStyle = %q, want %q", rp.ResumeStyle, "flag")
	}
	if rp.Env["KIRO_AGENT_MODE"] != "headless" {
		t.Errorf("Env[KIRO_AGENT_MODE] = %q, want %q", rp.Env["KIRO_AGENT_MODE"], "headless")
	}
	if rp.PermissionModes["unrestricted"] != "--trust-mode full" {
		t.Errorf("PermissionModes[unrestricted] = %q, want %q", rp.PermissionModes["unrestricted"], "--trust-mode full")
	}
}

func TestResolveProviderKimiStartupDialogPolicyInheritedByWrapper(t *testing.T) {
	base := "builtin:kimi"
	agent := &Agent{Name: "scout", Provider: "wrapped-kimi"}
	cityProviders := map[string]ProviderSpec{
		"wrapped-kimi": {
			Base:      &base,
			Command:   "sh",
			Args:      []string{"-c", "exec kimi --yolo --no-thinking"},
			PathCheck: "kimi",
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kimi"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.BuiltinAncestor != "kimi" {
		t.Fatalf("BuiltinAncestor = %q, want kimi", rp.BuiltinAncestor)
	}
	if rp.AcceptStartupDialogs == nil || *rp.AcceptStartupDialogs {
		t.Fatalf("AcceptStartupDialogs = %v, want false inherited from builtin kimi", rp.AcceptStartupDialogs)
	}
}

func TestResolveProviderKiroStartupDialogPolicyInheritedByWrapper(t *testing.T) {
	base := "builtin:kiro"
	agent := &Agent{Name: "scout", Provider: "wrapped-kiro"}
	cityProviders := map[string]ProviderSpec{
		"wrapped-kiro": {
			Base:      &base,
			Command:   "sh",
			Args:      []string{"-c", "exec kiro-cli chat --no-interactive --agent gascity --trust-all-tools"},
			PathCheck: "kiro-cli",
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.BuiltinAncestor != "kiro" {
		t.Fatalf("BuiltinAncestor = %q, want kiro", rp.BuiltinAncestor)
	}
	if rp.AcceptStartupDialogs == nil || *rp.AcceptStartupDialogs {
		t.Fatalf("AcceptStartupDialogs = %v, want false inherited from builtin kiro", rp.AcceptStartupDialogs)
	}
}

func TestResolveProviderKiroAgentArgsOverride(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "kiro",
		Args:     []string{"chat", "--no-interactive", "--agent", "gascity", "--verbose"},
	}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command:      "kiro-cli",
			Args:         []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"},
			PromptMode:   "arg",
			ReadyDelayMs: 5000,
			ProcessNames: []string{"kiro", "node"},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if len(rp.Args) != 5 || rp.Args[4] != "--verbose" {
		t.Errorf("Args = %v, want [chat --no-interactive --agent gascity --verbose]", rp.Args)
	}
	if rp.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000 (provider default preserved)", rp.ReadyDelayMs)
	}
}

func TestResolveProviderKiroProviderArgsOverrideOmitsTrustAllTools(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "kiro",
	}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command:    "kiro-cli",
			Args:       []string{"chat", "--no-interactive", "--agent", "gascity"},
			PromptMode: "arg",
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	wantArgs := []string{"chat", "--no-interactive", "--agent", "gascity"}
	if !reflect.DeepEqual(rp.Args, wantArgs) {
		t.Fatalf("Args = %v, want %v", rp.Args, wantArgs)
	}
	if strings.Contains(rp.CommandString(), "--trust-all-tools") {
		t.Fatalf("CommandString() = %q, want provider override without --trust-all-tools", rp.CommandString())
	}
	cmd, err := BuildProviderLaunchCommand("/city", rp, nil, SessionTransportTmux)
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand(tmux): %v", err)
	}
	if strings.Contains(cmd.Command, "--trust-all-tools") {
		t.Fatalf("tmux launch command = %q, want provider override without --trust-all-tools", cmd.Command)
	}
}

func TestResolveProviderBuiltinKiroACPCommand(t *testing.T) {
	agent := &Agent{Name: "scout", Provider: "kiro"}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("kiro"), lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if !rp.SupportsACP {
		t.Fatal("SupportsACP = false, want true")
	}
	if got := rp.ACPCommandString(); got != "kiro-cli acp --agent gascity" {
		t.Errorf("ACPCommandString() = %q, want %q", got, "kiro-cli acp --agent gascity")
	}
	if got := ResolveSessionCreateTransport("", rp); got != "" {
		t.Errorf("ResolveSessionCreateTransport(empty) = %q, want empty default transport", got)
	}
	cmd, err := BuildProviderLaunchCommand("/city", rp, nil, SessionTransportTmux)
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand(tmux): %v", err)
	}
	if cmd.Command != "kiro-cli chat --no-interactive --agent gascity --trust-all-tools" {
		t.Errorf("tmux launch command = %q, want kiro-cli chat --no-interactive --agent gascity --trust-all-tools", cmd.Command)
	}
	acp, err := BuildProviderLaunchCommand("/city", rp, nil, SessionTransportACP)
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand(acp): %v", err)
	}
	if acp.Command != "kiro-cli acp --agent gascity" {
		t.Errorf("acp launch command = %q, want kiro-cli acp --agent gascity", acp.Command)
	}
}

func TestResolveProviderKiroAgentEnvMerges(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "kiro",
		Env:      map[string]string{"EXTRA": "yes"},
	}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command: "kiro-cli",
			Env:     map[string]string{"KIRO_AGENT_MODE": "headless"},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Env["KIRO_AGENT_MODE"] != "headless" {
		t.Errorf("Env[KIRO_AGENT_MODE] = %q, want %q (provider env preserved)", rp.Env["KIRO_AGENT_MODE"], "headless")
	}
	if rp.Env["EXTRA"] != "yes" {
		t.Errorf("Env[EXTRA] = %q, want %q (agent env merged)", rp.Env["EXTRA"], "yes")
	}
}

func TestResolveProviderKiroDefaultPromptMode(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "kiro"}
	cityProviders := map[string]ProviderSpec{
		"kiro": {Command: "kiro-cli"},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q (default)", rp.PromptMode, "arg")
	}
}

func TestResolveProviderKiroInstructionsFileDefault(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "kiro"}
	cityProviders := map[string]ProviderSpec{
		"kiro": {Command: "kiro-cli"},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q (default)", rp.InstructionsFile, "AGENTS.md")
	}
}

func TestResolveProviderKiroOptionsSchemaResolveDefaultArgs(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "kiro"}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command:    "kiro-cli",
			Args:       []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"},
			PromptMode: "arg",
			OptionDefaults: map[string]string{
				"permission_mode": "unrestricted",
			},
			OptionsSchema: []ProviderOption{
				{
					Key:     "permission_mode",
					Label:   "Trust Mode",
					Type:    "select",
					Default: "default",
					Choices: []OptionChoice{
						{Value: "default", Label: "Default", FlagArgs: []string{"--trust-mode", "default"}},
						{Value: "unrestricted", Label: "Full trust", FlagArgs: []string{"--trust-mode", "full"}},
					},
				},
			},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	defaultArgs := rp.ResolveDefaultArgs()
	wantArgs := []string{"--trust-mode", "full"}
	if !reflect.DeepEqual(defaultArgs, wantArgs) {
		t.Errorf("ResolveDefaultArgs() = %v, want %v", defaultArgs, wantArgs)
	}
}

func TestResolveProviderKiroAgentOptionDefaultsOverride(t *testing.T) {
	agent := &Agent{
		Name:           "worker",
		Provider:       "kiro",
		OptionDefaults: map[string]string{"permission_mode": "default"},
	}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command:    "kiro-cli",
			PromptMode: "arg",
			OptionDefaults: map[string]string{
				"permission_mode": "unrestricted",
			},
			OptionsSchema: []ProviderOption{
				{
					Key:     "permission_mode",
					Label:   "Trust Mode",
					Type:    "select",
					Default: "unrestricted",
					Choices: []OptionChoice{
						{Value: "default", Label: "Default", FlagArgs: []string{"--trust-mode", "default"}},
						{Value: "unrestricted", Label: "Full trust", FlagArgs: []string{"--trust-mode", "full"}},
					},
				},
			},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.EffectiveDefaults["permission_mode"] != "default" {
		t.Errorf("EffectiveDefaults[permission_mode] = %q, want %q (agent override)", rp.EffectiveDefaults["permission_mode"], "default")
	}
	defaultArgs := rp.ResolveDefaultArgs()
	wantArgs := []string{"--trust-mode", "default"}
	if !reflect.DeepEqual(defaultArgs, wantArgs) {
		t.Errorf("ResolveDefaultArgs() = %v, want %v", defaultArgs, wantArgs)
	}
}

func TestResolveProviderKiroPermissionModesDeepCopy(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "kiro"}
	cityProviders := map[string]ProviderSpec{
		"kiro": {
			Command: "kiro-cli",
			PermissionModes: map[string]string{
				"unrestricted": "--trust-mode full",
				"default":      "--trust-mode default",
			},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("kiro-cli"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if len(rp.PermissionModes) != 2 {
		t.Fatalf("got %d permission modes, want 2", len(rp.PermissionModes))
	}
	rp.PermissionModes["injected"] = "malicious"
	if _, ok := cityProviders["kiro"].PermissionModes["injected"]; ok {
		t.Error("mutating ResolvedProvider.PermissionModes leaked into city provider")
	}
}

func TestAgentHasHooks_KiroViaInstallHooks(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{InstallAgentHooks: []string{"kiro"}}
	if !AgentHasHooks(agent, ws, "kiro", nil) {
		t.Error("kiro in install_agent_hooks should have hooks")
	}
}

func TestAgentHasHooks_KiroDefault(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{Name: "test"}
	if AgentHasHooks(agent, ws, "kiro", nil) {
		t.Error("kiro without install_agent_hooks or explicit override should not have hooks by default")
	}
}

func TestAgentHasHooks_KiroExplicitOverride(t *testing.T) {
	yes := true
	agent := &Agent{Name: "worker", HooksInstalled: &yes}
	ws := &Workspace{Name: "test"}
	if !AgentHasHooks(agent, ws, "kiro", nil) {
		t.Error("kiro with hooks_installed=true should have hooks")
	}
}

func TestBuiltinFamilyKiroIsKiro(t *testing.T) {
	family := BuiltinFamily("kiro", nil)
	if family != "kiro" {
		t.Errorf("BuiltinFamily(kiro, nil) = %q, want \"kiro\"", family)
	}
}

func TestBuiltinFamilyKiroWithCityProviders(t *testing.T) {
	cityProviders := map[string]ProviderSpec{
		"kiro": {Command: "kiro-cli"},
	}
	family := BuiltinFamily("kiro", cityProviders)
	if family != "kiro" {
		t.Errorf("BuiltinFamily(kiro, city) = %q, want \"kiro\"", family)
	}
}

func TestResolveProviderQuotesMetacharacterArgs(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "codex"}
	cityProviders := map[string]ProviderSpec{
		"codex": {
			Command:    "codex",
			Args:       []string{"--model", "sonnet[1m]", "--message", "it's ready"},
			PromptMode: "none",
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	want := "codex --model 'sonnet[1m]' --message 'it'\\''s ready'"
	if got := rp.CommandString(); got != want {
		t.Errorf("CommandString() = %q, want %q", got, want)
	}
}

func TestResolveProviderUnknown(t *testing.T) {
	agent := &Agent{Name: "mayor", Provider: "vim"}
	_, err := ResolveProvider(agent, nil, nil, lookPathAll)
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestResolveProviderNotInPath(t *testing.T) {
	agent := &Agent{Name: "mayor", Provider: "claude"}
	_, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathNone)
	if err == nil {
		t.Fatal("expected error when provider not in PATH")
	}
}

// --- Agent-level field overrides ---

func TestResolveProviderAgentArgsOverride(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "claude",
		Args:     []string{"--dangerously-skip-permissions", "--verbose"},
	}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	// Agent-level args replace provider args entirely. A schema-managed
	// flag moves out of Args into the option it selects, so the launch
	// still carries it, once.
	if !slices.Equal(rp.Args, []string{"--verbose"}) {
		t.Errorf("Args = %v, want [--verbose]", rp.Args)
	}
	if got := rp.EffectiveDefaults["permission_mode"]; got != "unrestricted" {
		t.Errorf("EffectiveDefaults[permission_mode] = %q, want unrestricted", got)
	}
	if got := rp.ResolveDefaultArgs(); !slices.Contains(got, "--dangerously-skip-permissions") {
		t.Errorf("ResolveDefaultArgs() = %v, want --dangerously-skip-permissions", got)
	}
}

func TestResolveProviderAgentReadyDelayOverride(t *testing.T) {
	delay := 15000
	agent := &Agent{
		Name:         "scout",
		Provider:     "claude",
		ReadyDelayMs: &delay,
	}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.ReadyDelayMs != 15000 {
		t.Errorf("ReadyDelayMs = %d, want 15000", rp.ReadyDelayMs)
	}
}

func TestResolveProviderAgentEmitsPermissionWarningOverride(t *testing.T) {
	f := false
	agent := &Agent{
		Name:                   "scout",
		Provider:               "claude",
		EmitsPermissionWarning: &f,
	}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	// Claude preset has EmitsPermissionWarning=true, agent overrides to false.
	if rp.EmitsPermissionWarning {
		t.Error("EmitsPermissionWarning = true, want false (agent override)")
	}
}

func TestResolveProviderAgentEnvMerges(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "claude",
		Env:      map[string]string{"EXTRA": "yes"},
	}
	cityProviders := map[string]ProviderSpec{
		"claude": {
			Command: "claude",
			Args:    []string{"--dangerously-skip-permissions"},
			Env:     map[string]string{"BASE": "1"},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Env["BASE"] != "1" {
		t.Errorf("Env[BASE] = %q, want %q", rp.Env["BASE"], "1")
	}
	if rp.Env["EXTRA"] != "yes" {
		t.Errorf("Env[EXTRA] = %q, want %q", rp.Env["EXTRA"], "yes")
	}
}

func TestResolveProviderAgentEnvOverridesBase(t *testing.T) {
	agent := &Agent{
		Name:     "scout",
		Provider: "claude",
		Env:      map[string]string{"KEY": "agent-val"},
	}
	cityProviders := map[string]ProviderSpec{
		"claude": {
			Command: "claude",
			Env:     map[string]string{"KEY": "base-val"},
		},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Env["KEY"] != "agent-val" {
		t.Errorf("Env[KEY] = %q, want %q (agent should override)", rp.Env["KEY"], "agent-val")
	}
}

func TestResolveProviderDefaultPromptMode(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "codex"}
	// Codex preset has prompt_mode = "arg", so it should stay "arg".
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("codex"), lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", rp.PromptMode, "arg")
	}
}

func TestResolveProviderDefaultPromptModeWhenEmpty(t *testing.T) {
	// A city-defined provider with no prompt_mode should get "arg" default.
	agent := &Agent{Name: "worker", Provider: "custom"}
	cityProviders := map[string]ProviderSpec{
		"custom": {Command: "custom-agent"},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("custom-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q (default)", rp.PromptMode, "arg")
	}
}

// --- detectProviderName ---

func TestDetectProviderNameClaude(t *testing.T) {
	name, err := detectProviderName(lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("detectProviderName: %v", err)
	}
	if name != "claude" {
		t.Errorf("name = %q, want %q", name, "claude")
	}
}

func TestDetectProviderNameFallbackToCodex(t *testing.T) {
	name, err := detectProviderName(lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("detectProviderName: %v", err)
	}
	if name != "codex" {
		t.Errorf("name = %q, want %q", name, "codex")
	}
}

func TestDetectProviderNameNone(t *testing.T) {
	_, err := detectProviderName(lookPathNone)
	if err == nil {
		t.Fatal("expected error when no provider found")
	}
}

// --- lookupProvider ---

func TestLookupProviderBuiltin(t *testing.T) {
	spec, err := lookupProvider("claude", nil, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if spec.Command != "claude" {
		t.Errorf("Command = %q, want %q", spec.Command, "claude")
	}
}

func TestLookupProviderCityOverride(t *testing.T) {
	city := map[string]ProviderSpec{
		"claude": {Command: "claude", Args: []string{"--custom"}},
	}
	spec, err := lookupProvider("claude", city, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if len(spec.Args) != 1 || spec.Args[0] != "--custom" {
		t.Errorf("Args = %v, want [--custom]", spec.Args)
	}
}

// TestLookupProviderBaseChainIntegration verifies the full path from
// lookupProvider through the chain walker: a wrapper provider with
// base = "builtin:codex" must come back with inherited PermissionModes
// and OptionsSchema from the built-in codex. This test would have
// caught the bug where the runtime launch command for codex-mini was
// missing --dangerously-bypass-approvals-and-sandbox because
// lookupProvider ignored the Base field.
func TestLookupProviderBaseChainIntegration(t *testing.T) {
	b := "builtin:codex"
	city := map[string]ProviderSpec{
		"codex-mini": {
			Base:          &b,
			Command:       "aimux",
			Args:          []string{"run", "codex", "--", "-m", "gpt-5.3"},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
	}
	spec, err := lookupProvider("codex-mini", city, lookPathAll)
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	// Leaf-level overrides preserved.
	if spec.Command != "aimux" {
		t.Errorf("Command = %q, want aimux (leaf override)", spec.Command)
	}
	// Inherited from built-in codex: PermissionModes must contain the
	// unrestricted key that maps to --dangerously-bypass flag.
	if spec.PermissionModes == nil {
		t.Fatal("PermissionModes is nil — built-in codex inheritance did not propagate via lookupProvider")
	}
	want := "--dangerously-bypass-approvals-and-sandbox"
	if got := spec.PermissionModes["unrestricted"]; got != want {
		t.Errorf("PermissionModes[\"unrestricted\"] = %q, want %q", got, want)
	}
	// Inherited OptionsSchema: must contain permission_mode with choices
	// including unrestricted → FlagArgs [--dangerously-bypass-approvals-and-sandbox].
	found := false
	for _, opt := range spec.OptionsSchema {
		if opt.Key != "permission_mode" {
			continue
		}
		for _, c := range opt.Choices {
			if c.Value == "unrestricted" {
				if len(c.FlagArgs) == 0 || c.FlagArgs[0] != want {
					t.Errorf("permission_mode unrestricted FlagArgs = %v, want %v", c.FlagArgs, []string{want})
				}
				found = true
			}
		}
	}
	if !found {
		t.Error("OptionsSchema did not inherit permission_mode.unrestricted from built-in codex")
	}
	// Inherited scalars.
	if spec.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want arg (inherited)", spec.PromptMode)
	}
	if spec.ReadyDelayMs != 3000 {
		t.Errorf("ReadyDelayMs = %d, want 3000 (inherited)", spec.ReadyDelayMs)
	}
}

func TestLookupProviderExplicitEmptyBaseOptsOutOfLegacyMerge(t *testing.T) {
	empty := ""
	city := map[string]ProviderSpec{
		"codex": {
			Base:    &empty,
			Command: "codex",
		},
	}
	spec, err := lookupProvider("codex", city, lookPathAll)
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if spec.Base == nil || *spec.Base != "" {
		t.Fatalf("Base = %v, want explicit empty", spec.Base)
	}
	if len(spec.PermissionModes) != 0 {
		t.Errorf("explicit base=\"\" should not inherit PermissionModes, got %v", spec.PermissionModes)
	}
	if len(spec.OptionsSchema) != 0 {
		t.Errorf("explicit base=\"\" should not inherit OptionsSchema, got %v", spec.OptionsSchema)
	}
}

// TestResolveProviderBaseChainEmitsDangerousBypass verifies that a
// wrapped codex provider with base = "builtin:codex" produces a
// ResolvedProvider whose ResolveDefaultArgs() includes
// --dangerously-bypass-approvals-and-sandbox. This is the end-to-end
// launch-command invariant for the aimux-codex fix.
func TestResolveProviderBaseChainEmitsDangerousBypass(t *testing.T) {
	b := "builtin:codex"
	city := map[string]ProviderSpec{
		"codex-mini": {
			Base:          &b,
			Command:       "aimux",
			Args:          []string{"run", "codex", "--", "-m", "gpt-5.3"},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
	}
	agent := &Agent{Name: "codex-mini", Provider: "codex-mini"}
	resolved, err := ResolveProvider(agent, nil, city, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if resolved.BuiltinAncestor != "codex" {
		t.Errorf("BuiltinAncestor = %q, want codex", resolved.BuiltinAncestor)
	}
	if len(resolved.OptionsSchema) == 0 {
		t.Fatal("OptionsSchema empty — built-in inheritance did not reach ResolvedProvider")
	}
	args := resolved.ResolveDefaultArgs()
	want := "--dangerously-bypass-approvals-and-sandbox"
	found := false
	for _, a := range args {
		if a == want {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("ResolveDefaultArgs() = %v, missing %q — session would hang on first sandboxed command", args, want)
	}
}

func TestResolveProviderBaseChainStripsCodexAliases(t *testing.T) {
	b := "builtin:codex"
	city := map[string]ProviderSpec{
		"codex-max": {
			Base:    &b,
			Command: "aimux",
			Args: []string{
				"run", "codex", "--",
				"--dangerously-bypass-approvals-and-sandbox",
				"-m", "gpt-5.5",
				"-c", "model_reasoning_effort=\"xhigh\"",
			},
			ResumeCommand: "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.5 resume {{.SessionKey}}",
		},
	}
	agent := &Agent{Name: "codex-max", Provider: "codex-max"}
	resolved, err := ResolveProvider(agent, nil, city, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	wantArgs := []string{"run", "codex", "--"}
	if !reflect.DeepEqual(resolved.Args, wantArgs) {
		t.Fatalf("Args = %v, want %v", resolved.Args, wantArgs)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.5" {
		t.Fatalf("EffectiveDefaults[model] = %q, want gpt-5.5", got)
	}
	if got := resolved.EffectiveDefaults["effort"]; got != "xhigh" {
		t.Fatalf("EffectiveDefaults[effort] = %q, want xhigh", got)
	}
	command := resolved.CommandString()
	if defaultArgs := resolved.ResolveDefaultArgs(); len(defaultArgs) > 0 {
		command = command + " " + strings.Join(defaultArgs, " ")
	}
	if strings.Count(command, "gpt-5.5") != 1 {
		t.Fatalf("resolved launch command = %q, want one model flag", command)
	}
	if strings.Count(command, "model_reasoning_effort") != 1 {
		t.Fatalf("resolved launch command = %q, want one effort flag", command)
	}
}

func TestResolveProviderChainArgsAppendAffectsResolvedArgs(t *testing.T) {
	custom := map[string]ProviderSpec{
		"codex": {
			Base:          basePtr("builtin:codex"),
			Command:       "aimux",
			Args:          []string{"run", "codex", "--"},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
		"codex-max": {
			Base:       basePtr("codex"),
			ArgsAppend: []string{"-m", "gpt-5.4"},
		},
	}
	resolved, err := ResolveProviderChain("codex-max", custom["codex-max"], custom)
	if err != nil {
		t.Fatalf("ResolveProviderChain: %v", err)
	}
	want := []string{"run", "codex", "--", "-m", "gpt-5.4"}
	if !reflect.DeepEqual(resolved.Args, want) {
		t.Fatalf("Args = %v, want %v", resolved.Args, want)
	}
}

func TestResolveProviderChainLeafArgsOverrideInheritedCodexDefaults(t *testing.T) {
	b := "builtin:codex"
	city := map[string]ProviderSpec{
		"codex-mini": {
			Base:    &b,
			Command: "aimux",
			Args: []string{
				"run", "codex", "--",
				"--dangerously-bypass-approvals-and-sandbox",
				"-m", "gpt-5.3-codex",
				"-c", "model_reasoning_effort=\"medium\"",
			},
			ResumeCommand: "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume {{.SessionKey}}",
		},
	}
	agent := &Agent{Name: "codex-min", Provider: "codex-mini"}
	resolved, err := ResolveProvider(agent, nil, city, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	wantArgs := []string{"run", "codex", "--"}
	if !reflect.DeepEqual(resolved.Args, wantArgs) {
		t.Fatalf("Args = %v, want %v", resolved.Args, wantArgs)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.3-codex" {
		t.Fatalf("EffectiveDefaults[model] = %q, want gpt-5.3-codex", got)
	}
	if got := resolved.EffectiveDefaults["effort"]; got != "medium" {
		t.Fatalf("EffectiveDefaults[effort] = %q, want medium", got)
	}
	command := resolved.CommandString()
	if defaultArgs := resolved.ResolveDefaultArgs(); len(defaultArgs) > 0 {
		command = command + " " + strings.Join(defaultArgs, " ")
	}
	if strings.Contains(command, "model_reasoning_effort=xhigh") {
		t.Fatalf("resolved launch command = %q, inherited max effort leaked into mini provider", command)
	}
	if strings.Contains(command, "gpt-5.5") {
		t.Fatalf("resolved launch command = %q, inherited max model leaked into mini provider", command)
	}
	if strings.Count(command, "gpt-5.3-codex") != 1 {
		t.Fatalf("resolved launch command = %q, want one Codex model flag", command)
	}
	if strings.Count(command, "model_reasoning_effort=medium") != 1 {
		t.Fatalf("resolved launch command = %q, want one medium effort flag", command)
	}
	resumeCommand := strings.ReplaceAll(resolved.ResumeCommand, "{{.SessionKey}}", "session-123")
	if !strings.Contains(resumeCommand, "resume -c model_reasoning_effort=medium session-123") {
		t.Fatalf("resolved resume command = %q, missing medium effort default before session key", resumeCommand)
	}
}

func TestResolveProviderExplicitBaseArgsOverrideSameLayerOptionDefaults(t *testing.T) {
	builtinCodex := "builtin:codex"
	providers := map[string]ProviderSpec{
		"codex-mini": {
			Base: &builtinCodex,
			Args: []string{
				"-m",
				"gpt-5.3-codex",
			},
			OptionDefaults: map[string]string{
				"model": "gpt-5.5",
			},
		},
	}
	agent := &Agent{Name: "codex-min", Provider: "codex-mini"}

	resolved, err := ResolveProvider(agent, nil, providers, lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.3-codex" {
		t.Fatalf("EffectiveDefaults[model] = %q, want args-inferred gpt-5.3-codex", got)
	}
	defaultLine := strings.Join(resolved.ResolveDefaultArgs(), " ")
	if strings.Contains(defaultLine, "gpt-5.5") {
		t.Fatalf("ResolveDefaultArgs() = %v, preserved stale same-layer option_defaults", resolved.ResolveDefaultArgs())
	}
	if !strings.Contains(defaultLine, "gpt-5.3-codex") {
		t.Fatalf("ResolveDefaultArgs() = %v, missing args-inferred model", resolved.ResolveDefaultArgs())
	}
}

func TestResolveProviderChainChildOptionDefaultsBeatInheritedArgs(t *testing.T) {
	builtinCodex := "builtin:codex"
	city := map[string]ProviderSpec{
		"codex-base": {
			Base:    &builtinCodex,
			Command: "aimux",
			Args: []string{
				"run", "codex", "--",
				"-m", "gpt-5.5",
			},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
		"codex-mini": {
			Base: basePtr("codex-base"),
			OptionDefaults: map[string]string{
				"model": "gpt-5.3-codex",
			},
		},
	}
	resolved, err := ResolveProviderChain("codex-mini", city["codex-mini"], city)
	if err != nil {
		t.Fatalf("ResolveProviderChain: %v", err)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.3-codex" {
		t.Fatalf("EffectiveDefaults[model] = %q, want child option default gpt-5.3-codex", got)
	}
	if strings.Contains(strings.Join(resolved.ResolveDefaultArgs(), " "), "gpt-5.5") {
		t.Fatalf("ResolveDefaultArgs() = %v, inherited parent arg overrode child option_defaults", resolved.ResolveDefaultArgs())
	}
}

func TestResolveProviderChainArgsAppendInfersSchemaDefaults(t *testing.T) {
	builtinCodex := "builtin:codex"
	providers := map[string]ProviderSpec{
		"codex-wrapper": {
			Base:          &builtinCodex,
			Command:       "aimux",
			Args:          []string{"run", "codex", "--"},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
		"codex-mini": {
			Base: basePtr("codex-wrapper"),
			ArgsAppend: []string{
				"-m",
				"gpt-5.3-codex",
			},
		},
	}

	resolved, err := ResolveProviderChain("codex-mini", providers["codex-mini"], providers)
	if err != nil {
		t.Fatalf("ResolveProviderChain: %v", err)
	}
	wantArgs := []string{"run", "codex", "--"}
	if !reflect.DeepEqual(resolved.Args, wantArgs) {
		t.Fatalf("Args = %v, want schema-managed args_append stripped to %v", resolved.Args, wantArgs)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.3-codex" {
		t.Fatalf("EffectiveDefaults[model] = %q, want gpt-5.3-codex", got)
	}
	defaultLine := strings.Join(resolved.ResolveDefaultArgs(), " ")
	if !strings.Contains(defaultLine, "--model gpt-5.3-codex") {
		t.Fatalf("ResolveDefaultArgs() = %v, missing args_append-inferred model", resolved.ResolveDefaultArgs())
	}
	optKeys := resolved.Provenance.MapKeyLayer["option_defaults"]
	if optKeys == nil {
		t.Fatal("option_defaults provenance missing")
	}
	if got := optKeys["model"]; got != "providers.codex-mini" {
		t.Fatalf("option_defaults[model] layer = %q, want providers.codex-mini", got)
	}
}

func TestResolveProviderChainSchemaOnlyChildArgsReplaceInheritedArgs(t *testing.T) {
	builtinCodex := "builtin:codex"
	providers := map[string]ProviderSpec{
		"codex-wrapper": {
			Base:    &builtinCodex,
			Command: "aimux",
			Args: []string{
				"run",
				"codex",
				"--",
				"--parent-non-schema",
			},
			ResumeCommand: "aimux run codex -- resume {{.SessionKey}}",
		},
		"codex-mini": {
			Base: basePtr("codex-wrapper"),
			Args: []string{
				"-m",
				"gpt-5.3-codex",
			},
		},
	}

	resolved, err := ResolveProviderChain("codex-mini", providers["codex-mini"], providers)
	if err != nil {
		t.Fatalf("ResolveProviderChain: %v", err)
	}
	if resolved.Args == nil {
		t.Fatalf("Args = nil, want non-nil empty slice to preserve child replacement")
	}
	if len(resolved.Args) != 0 {
		t.Fatalf("Args = %v, want empty slice with no inherited parent args", resolved.Args)
	}
	if got := resolved.EffectiveDefaults["model"]; got != "gpt-5.3-codex" {
		t.Fatalf("EffectiveDefaults[model] = %q, want gpt-5.3-codex", got)
	}
}

// codexSuggestArgShapes are codex args that ask for suggest's approvals.
// Every shape strips to nothing, so the inferred permission_mode is the only
// thing standing between the session and the unrestricted default. The
// shapes without a read-only sandbox match no grouped choice and need a
// one-group suggest alias.
var codexSuggestArgShapes = []struct {
	name string
	args []string
}{
	{name: "retired untrusted spelling", args: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
	{name: "retired untrusted spelling reversed", args: []string{"--sandbox", "read-only", "--ask-for-approval", "untrusted"}},
	{name: "lone retired untrusted", args: []string{"--ask-for-approval", "untrusted"}},
	{name: "retired untrusted with workspace-write", args: []string{"--ask-for-approval", "untrusted", "--sandbox", "workspace-write"}},
	{name: "current suggest flags", args: []string{"--ask-for-approval", "on-request", "--sandbox", "read-only"}},
	{name: "lone on-request", args: []string{"--ask-for-approval", "on-request"}},
	{name: "on-request with workspace-write", args: []string{"--ask-for-approval", "on-request", "--sandbox", "workspace-write"}},
	{name: "workspace-write before on-request", args: []string{"--sandbox", "workspace-write", "--ask-for-approval", "on-request"}},
}

// assertCodexSuggestPermissionFlags fails unless line carries codex's suggest
// permission flags once and no flag from another permission choice.
func assertCodexSuggestPermissionFlags(t *testing.T, source, line string) {
	t.Helper()
	if strings.Contains(line, "--dangerously-bypass-approvals-and-sandbox") {
		t.Fatalf("%s = %q, kept the unrestricted bypass flag", source, line)
	}
	// Suggest sends the on-request flags stock codex accepts, never the
	// retired "untrusted" policy.
	if !strings.Contains(line, "--ask-for-approval on-request --sandbox read-only") {
		t.Fatalf("%s = %q, missing suggest permission flags", source, line)
	}
	if strings.Contains(line, "untrusted") {
		t.Fatalf("%s = %q, passes the retired untrusted policy to codex", source, line)
	}
	if strings.Count(line, "--sandbox read-only") != 1 {
		t.Fatalf("%s = %q, want one read-only sandbox flag sequence", source, line)
	}
	// No choice pairs on-request with workspace-write, so that request
	// narrows to suggest's read-only sandbox.
	if strings.Contains(line, "workspace-write") {
		t.Fatalf("%s = %q, want suggest's read-only sandbox only", source, line)
	}
}

func TestResolveProviderChainCodexSuggestArgsReplaceInheritedUnrestricted(t *testing.T) {
	builtinCodex := "builtin:codex"
	for _, tt := range codexSuggestArgShapes {
		t.Run(tt.name, func(t *testing.T) {
			providers := map[string]ProviderSpec{
				"codex-suggest": {Base: &builtinCodex, Args: tt.args},
			}

			resolved, err := ResolveProviderChain("codex-suggest", providers["codex-suggest"], providers)
			if err != nil {
				t.Fatalf("ResolveProviderChain: %v", err)
			}
			if len(resolved.Args) != 0 {
				t.Fatalf("Args = %v, want schema-managed args stripped", resolved.Args)
			}
			if got := resolved.EffectiveDefaults["permission_mode"]; got != "suggest" {
				t.Fatalf("EffectiveDefaults[permission_mode] = %q, want suggest", got)
			}
			assertCodexSuggestPermissionFlags(t, "ResolveDefaultArgs()", strings.Join(resolved.ResolveDefaultArgs(), " "))
		})
	}
}

func TestResolveProviderCodexAgentSuggestArgsReplaceUnrestrictedDefault(t *testing.T) {
	// Agent args are the leaf layer, and every schema flag in these shapes
	// belongs to permission_mode, which they select, so they are normalized
	// like provider args. The launch builder strips every schema flag group
	// before it appends the effective defaults, so a shape that left
	// permission_mode at the unrestricted default would launch with the
	// bypass flag in place of the approvals the agent asked for.
	for _, tt := range codexSuggestArgShapes {
		t.Run(tt.name, func(t *testing.T) {
			agent := &Agent{Name: "scout", Provider: "codex", Args: tt.args}
			rp, err := ResolveProvider(agent, nil, explicitBuiltins("codex"), lookPathOnly("codex"))
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if len(rp.Args) != 0 {
				t.Fatalf("Args = %v, want schema-managed agent args stripped", rp.Args)
			}
			if got := rp.EffectiveDefaults["permission_mode"]; got != "suggest" {
				t.Fatalf("EffectiveDefaults[permission_mode] = %q, want suggest", got)
			}
			launch, err := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil {
				t.Fatalf("BuildProviderLaunchCommand: %v", err)
			}
			assertCodexSuggestPermissionFlags(t, "BuildProviderLaunchCommand()", launch.Command)
			// Session templates join the command and default args without
			// the launch builder's strip, so both compositions must agree.
			templateLine := rp.CommandString() + " " + strings.Join(rp.ResolveDefaultArgs(), " ")
			assertCodexSuggestPermissionFlags(t, "CommandString()+ResolveDefaultArgs()", templateLine)
		})
	}
}

func TestResolveProviderCodexAgentNeverArgs(t *testing.T) {
	// --ask-for-approval never is one group of the auto-edit pair, so without
	// --sandbox workspace-write it selects no permission_mode. Beside a sandbox
	// both compositions pass what the agent wrote and leave out the unrestricted
	// default, which would win over --sandbox. Alone it restricts nothing: the
	// default stays, without the flag, since codex refuses to start with both.
	const bypass = "--dangerously-bypass-approvals-and-sandbox"
	tests := []struct {
		name     string
		args     []string
		wantArgs []string // on the launch line
		wantMode string
	}{
		{name: "lone never", args: []string{"--ask-for-approval", "never"}, wantArgs: []string{bypass}, wantMode: "unrestricted"},
		{name: "never with read-only", args: []string{"--ask-for-approval", "never", "--sandbox", "read-only"}, wantArgs: []string{"--sandbox", "read-only", "--ask-for-approval", "never"}},
		{name: "read-only before never", args: []string{"--sandbox", "read-only", "--ask-for-approval", "never"}, wantArgs: []string{"--sandbox", "read-only", "--ask-for-approval", "never"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &Agent{Name: "scout", Provider: "codex", Args: tt.args}
			rp, err := ResolveProvider(agent, nil, explicitBuiltins("codex"), lookPathOnly("codex"))
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if !slices.Equal(rp.Args, tt.args) {
				t.Fatalf("Args = %v, want the agent args kept as written %v", rp.Args, tt.args)
			}
			if got := rp.EffectiveDefaults["permission_mode"]; got != tt.wantMode {
				t.Fatalf("EffectiveDefaults[permission_mode] = %q, want %q", got, tt.wantMode)
			}
			// --sandbox read-only selects sandbox on its own, but the args
			// are kept whole, so nothing is inferred from them.
			if got := rp.EffectiveDefaults["sandbox"]; got != "" {
				t.Fatalf("EffectiveDefaults[sandbox] = %q, want nothing inferred from args kept as written", got)
			}
			launch, err := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil {
				t.Fatalf("BuildProviderLaunchCommand: %v", err)
			}
			template, err := ProviderTemplateCommand(rp, "", nil, nil)
			if err != nil {
				t.Fatalf("ProviderTemplateCommand: %v", err)
			}
			want := "codex " + shellquote.Join(tt.wantArgs)
			for source, command := range map[string]string{"BuildProviderLaunchCommand()": launch.Command, "ProviderTemplateCommand()": template} {
				if command != want {
					t.Fatalf("%s = %q, want %q", source, command, want)
				}
			}
		})
	}
}

func TestResolveProviderAgentArgsOverrideSameLayerOptionDefaults(t *testing.T) {
	tests := []struct {
		name           string
		args           []string
		optionDefaults map[string]string
		wantArgs       []string
		wantMode       string
	}{
		{
			name:           "args override the agent's permission_mode default",
			args:           []string{"--ask-for-approval", "on-request"},
			optionDefaults: map[string]string{"permission_mode": "auto-edit"},
			wantMode:       "suggest",
		},
		{
			name:           "agent default applies when args name no option",
			args:           []string{"--search"},
			optionDefaults: map[string]string{"permission_mode": "auto-edit"},
			wantArgs:       []string{"--search"},
			wantMode:       "auto-edit",
		},
		{
			// The default sets permission_mode, but the args alone select
			// nothing, so they are not normalized against it.
			name:           "args that select no option stay as written beside the agent default",
			args:           []string{"--ask-for-approval", "never"},
			optionDefaults: map[string]string{"permission_mode": "auto-edit"},
			wantArgs:       []string{"--ask-for-approval", "never"},
			wantMode:       "auto-edit",
		},
		{
			name:     "args with no schema flag keep the provider default",
			args:     []string{"--search"},
			wantArgs: []string{"--search"},
			wantMode: "unrestricted",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			agent := &Agent{Name: "scout", Provider: "codex", Args: tt.args, OptionDefaults: tt.optionDefaults}
			rp, err := ResolveProvider(agent, nil, explicitBuiltins("codex"), lookPathOnly("codex"))
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if !slices.Equal(rp.Args, tt.wantArgs) {
				t.Fatalf("Args = %v, want %v", rp.Args, tt.wantArgs)
			}
			if got := rp.EffectiveDefaults["permission_mode"]; got != tt.wantMode {
				t.Fatalf("EffectiveDefaults[permission_mode] = %q, want %q", got, tt.wantMode)
			}
			// The caller's map is configuration; inference must not write
			// into it.
			if tt.optionDefaults != nil && tt.optionDefaults["permission_mode"] != "auto-edit" {
				t.Fatalf("agent OptionDefaults mutated to %v", tt.optionDefaults)
			}
		})
	}
}

func TestResolveProviderChainCodexResumeApprovalPolicyBlocksBypassDefault(t *testing.T) {
	// codex refuses --dangerously-bypass-approvals-and-sandbox beside
	// --ask-for-approval, so a resume_command that names an approval policy
	// already carries permission_mode and must not get the unrestricted
	// default inserted. The match is on the flag, so a policy that selects
	// no choice, or that codex retired, is kept as written too.
	builtinCodex := "builtin:codex"
	for _, policy := range []string{"on-request", "never", "untrusted"} {
		t.Run(policy, func(t *testing.T) {
			providers := map[string]ProviderSpec{
				"codex-ask": {
					Base:          &builtinCodex,
					ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval " + policy,
				},
			}

			resolved, err := ResolveProviderChain("codex-ask", providers["codex-ask"], providers)
			if err != nil {
				t.Fatalf("ResolveProviderChain: %v", err)
			}
			if strings.Contains(resolved.ResumeCommand, "--dangerously-bypass-approvals-and-sandbox") {
				t.Fatalf("ResumeCommand = %q, inserted the bypass default beside an explicit approval policy", resolved.ResumeCommand)
			}
			if !strings.Contains(resolved.ResumeCommand, "{{.SessionKey}} --ask-for-approval "+policy) {
				t.Fatalf("ResumeCommand = %q, lost the explicit approval policy", resolved.ResumeCommand)
			}
		})
	}
}

func TestResolveProviderAgentOptionDefaultsUpdateWrappedResumeDefaults(t *testing.T) {
	builtinCodex := "builtin:codex"
	providers := map[string]ProviderSpec{
		"codex-mini": {
			Base:    &builtinCodex,
			Command: "aimux",
			Args: []string{
				"run", "codex", "--",
				"--dangerously-bypass-approvals-and-sandbox",
				"-m", "gpt-5.3-codex",
				"-c", "model_reasoning_effort=\"medium\"",
			},
			ResumeCommand: "aimux run codex -- --dangerously-bypass-approvals-and-sandbox -m gpt-5.3-codex resume {{.SessionKey}}",
		},
	}
	agent := &Agent{
		Name:     "worker",
		Provider: "codex-mini",
		OptionDefaults: map[string]string{
			"effort": "high",
		},
	}
	resolved, err := ResolveProvider(agent, nil, providers, lookPathOnly("aimux"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	resumeCommand := strings.ReplaceAll(resolved.ResumeCommand, "{{.SessionKey}}", "session-123")
	if !strings.Contains(resumeCommand, "resume -c model_reasoning_effort=high session-123") {
		t.Fatalf("resolved resume command = %q, missing agent effort default before session key", resumeCommand)
	}
	if strings.Contains(resumeCommand, "model_reasoning_effort=medium") {
		t.Fatalf("resolved resume command = %q, retained provider effort default after agent override", resumeCommand)
	}
	defaultArgs := strings.Join(resolved.ResolveDefaultArgs(), " ")
	if !strings.Contains(defaultArgs, "model_reasoning_effort=high") {
		t.Fatalf("ResolveDefaultArgs() = %v, missing agent effort default", resolved.ResolveDefaultArgs())
	}
}

func TestResolveProviderFlagStyleResumeCommandAppendsDefaults(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "custom"}
	providers := map[string]ProviderSpec{
		"custom": {
			Command:       "custom-agent",
			ResumeFlag:    "--resume",
			ResumeStyle:   "flag",
			ResumeCommand: "custom-agent --resume {{.SessionKey}} --safe",
			OptionDefaults: map[string]string{
				"model": "opus",
			},
			OptionsSchema: []ProviderOption{
				{
					Key: "model",
					Choices: []OptionChoice{
						{Value: "opus", FlagArgs: []string{"--model", "claude-opus-4-7"}},
					},
				},
			},
		},
	}

	resolved, err := ResolveProvider(agent, nil, providers, lookPathOnly("custom-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	want := "custom-agent --resume {{.SessionKey}} --safe --model claude-opus-4-7"
	if resolved.ResumeCommand != want {
		t.Fatalf("ResumeCommand = %q, want %q", resolved.ResumeCommand, want)
	}
}

func TestMergeProviderOverBuiltinOptionsSchemaByKeyAndOmit(t *testing.T) {
	base := ProviderSpec{
		OptionsSchema: []ProviderOption{
			{Key: "model", Label: "Model", Default: "old"},
			{Key: "permission_mode", Label: "Permission", Default: "plan"},
		},
		OptionDefaults: map[string]string{
			"model":           "old",
			"permission_mode": "plan",
		},
	}
	city := ProviderSpec{
		OptionsSchemaMerge: "by_key",
		OptionsSchema: []ProviderOption{
			{Key: "model", Label: "Model", Default: "new"},
			{Key: "permission_mode", Omit: true},
			{Key: "effort", Label: "Effort", Default: "high"},
		},
		OptionDefaults: map[string]string{
			"model":  "new",
			"effort": "high",
		},
	}
	merged := MergeProviderOverBuiltin(base, city)
	if got := optionKeys(merged.OptionsSchema); !reflect.DeepEqual(got, []string{"model", "effort"}) {
		t.Fatalf("option keys = %v, want [model effort]", got)
	}
	if merged.OptionsSchema[0].Default != "new" {
		t.Errorf("model default = %q, want new", merged.OptionsSchema[0].Default)
	}
	if _, ok := merged.OptionDefaults["permission_mode"]; ok {
		t.Errorf("omitted option default survived: %v", merged.OptionDefaults)
	}
	if got := merged.OptionDefaults["effort"]; got != "high" {
		t.Errorf("effort default = %q, want high", got)
	}
}

func TestMergeProviderOverBuiltinOptionsSchemaByKeyMergesChoices(t *testing.T) {
	base := ProviderSpec{
		OptionsSchema: []ProviderOption{{
			Key:     "model",
			Label:   "Base Model",
			Type:    "select",
			Default: "opus",
			Choices: []OptionChoice{
				{Value: "opus", Label: "Old Opus", FlagArgs: []string{"--model", "old-opus"}},
				{Value: "sonnet", Label: "Sonnet", FlagArgs: []string{"--model", "sonnet"}},
			},
		}},
	}
	city := ProviderSpec{
		OptionsSchemaMerge: "by_key",
		OptionsSchema: []ProviderOption{{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "opus", Label: "New Opus", FlagArgs: []string{"--model", "new-opus"}},
				{Value: "haiku", Label: "Haiku", FlagArgs: []string{"--model", "haiku"}},
			},
		}},
	}

	merged := MergeProviderOverBuiltin(base, city)
	if len(merged.OptionsSchema) != 1 {
		t.Fatalf("option count = %d, want 1", len(merged.OptionsSchema))
	}
	model := merged.OptionsSchema[0]
	if model.Label != "Base Model" {
		t.Errorf("label = %q, want inherited Base Model", model.Label)
	}
	if model.Type != "select" {
		t.Errorf("type = %q, want inherited select", model.Type)
	}
	if model.Default != "opus" {
		t.Errorf("default = %q, want inherited opus", model.Default)
	}
	wantChoices := []OptionChoice{
		{Value: "opus", Label: "New Opus", FlagArgs: []string{"--model", "new-opus"}},
		{Value: "sonnet", Label: "Sonnet", FlagArgs: []string{"--model", "sonnet"}},
		{Value: "haiku", Label: "Haiku", FlagArgs: []string{"--model", "haiku"}},
	}
	if !reflect.DeepEqual(model.Choices, wantChoices) {
		t.Fatalf("choices = %#v, want %#v", model.Choices, wantChoices)
	}
}

func optionKeys(opts []ProviderOption) []string {
	keys := make([]string, 0, len(opts))
	for _, opt := range opts {
		keys = append(keys, opt.Key)
	}
	return keys
}

func TestLookupProviderUnknown(t *testing.T) {
	_, err := lookupProvider("vim", nil, lookPathAll)
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestLookupProviderNotInPath(t *testing.T) {
	_, err := lookupProvider("claude", nil, lookPathNone)
	if err == nil {
		t.Fatal("expected error when binary not in PATH")
	}
}

func TestLookupProviderCityNotInPath(t *testing.T) {
	city := map[string]ProviderSpec{
		"kiro": {Command: "kiro-cli"},
	}
	_, err := lookupProvider("kiro", city, lookPathNone)
	if err == nil {
		t.Fatal("expected error when city provider binary not in PATH")
	}
}

// Verify city provider with empty command doesn't fail PATH check.
func TestLookupProviderCityEmptyCommand(t *testing.T) {
	city := map[string]ProviderSpec{
		"custom": {Args: []string{"--flag"}},
	}
	spec, err := lookupProvider("custom", city, lookPathNone)
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if len(spec.Args) != 1 {
		t.Errorf("Args = %v, want [--flag]", spec.Args)
	}
}

// --- lookupProvider built-in inheritance tests ---

// Verify that a city provider whose Command matches a built-in inherits
// the built-in's PromptMode, PromptFlag, ReadyDelayMs, etc.
func TestLookupProviderCityInheritsBuiltin(t *testing.T) {
	city := map[string]ProviderSpec{
		"fast": {Command: "copilot", Args: []string{"--yolo", "--model", "claude-haiku-4.5"}},
	}
	spec, err := lookupProvider("fast", city, lookPathOnly("copilot"))
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	// Should inherit copilot's built-in PromptMode.
	builtinCopilot := BuiltinProviders()["copilot"]
	if spec.PromptMode != builtinCopilot.PromptMode {
		t.Errorf("PromptMode = %q, want %q (inherited)", spec.PromptMode, builtinCopilot.PromptMode)
	}
	// Should inherit ReadyDelayMs.
	if spec.ReadyDelayMs != builtinCopilot.ReadyDelayMs {
		t.Errorf("ReadyDelayMs = %d, want %d (inherited)", spec.ReadyDelayMs, builtinCopilot.ReadyDelayMs)
	}
	// Should inherit ReadyPromptPrefix.
	if spec.ReadyPromptPrefix != builtinCopilot.ReadyPromptPrefix {
		t.Errorf("ReadyPromptPrefix = %q, want %q (inherited)", spec.ReadyPromptPrefix, builtinCopilot.ReadyPromptPrefix)
	}
	// City args should override built-in args.
	if len(spec.Args) != 3 || spec.Args[2] != "claude-haiku-4.5" {
		t.Errorf("Args = %v, want [--yolo --model claude-haiku-4.5]", spec.Args)
	}
	// Should inherit SupportsHooks from built-in copilot.
	if derefBool(spec.SupportsHooks) != derefBool(builtinCopilot.SupportsHooks) {
		t.Errorf("SupportsHooks = %v, want %v (inherited)", derefBool(spec.SupportsHooks), derefBool(builtinCopilot.SupportsHooks))
	}
}

// Verify that a city provider can override inherited fields.
func TestLookupProviderCityOverridesInheritedField(t *testing.T) {
	city := map[string]ProviderSpec{
		"custom-claude": {
			Command:    "claude",
			PromptMode: "none",
			Args:       []string{"--custom"},
		},
	}
	spec, err := lookupProvider("custom-claude", city, lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if spec.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q (city override)", spec.PromptMode, "none")
	}
	if len(spec.Args) != 1 || spec.Args[0] != "--custom" {
		t.Errorf("Args = %v, want [--custom]", spec.Args)
	}
}

// Verify that a city provider with a non-builtin command is not merged.
func TestLookupProviderCityNoMergeForUnknownCommand(t *testing.T) {
	city := map[string]ProviderSpec{
		"mybot": {Command: "mybot", Args: []string{"run"}},
	}
	spec, err := lookupProvider("mybot", city, lookPathOnly("mybot"))
	if err != nil {
		t.Fatalf("lookupProvider: %v", err)
	}
	if spec.PromptMode != "" {
		t.Errorf("PromptMode = %q, want empty (no built-in to inherit from)", spec.PromptMode)
	}
}

// --- MergeProviderOverBuiltin tests ---

func TestMergeProviderOverBuiltin(t *testing.T) {
	base := ProviderSpec{
		Command:           "copilot",
		Args:              []string{"--yolo"},
		PromptMode:        "flag",
		PromptFlag:        "--prompt",
		ReadyDelayMs:      5000,
		ReadyPromptPrefix: "❯ ",
		SupportsACP:       boolPtr(true),
		Env:               map[string]string{"BASE_KEY": "base_val"},
		PermissionModes:   map[string]string{"unrestricted": "--yolo"},
	}

	city := ProviderSpec{
		Command: "copilot",
		Args:    []string{"--yolo", "--model", "claude-haiku-4.5"},
		Env:     map[string]string{"CITY_KEY": "city_val"},
	}

	result := MergeProviderOverBuiltin(base, city)

	// City args replace entirely.
	if len(result.Args) != 3 {
		t.Fatalf("Args = %v, want 3 elements", result.Args)
	}
	// Inherited fields preserved.
	if result.PromptMode != "flag" {
		t.Errorf("PromptMode = %q, want %q", result.PromptMode, "flag")
	}
	if result.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want %q", result.PromptFlag, "--prompt")
	}
	if result.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000", result.ReadyDelayMs)
	}
	if !derefBool(result.SupportsACP) {
		t.Error("SupportsACP should be inherited")
	}
	// Env merged additively.
	if result.Env["BASE_KEY"] != "base_val" {
		t.Error("base env key lost")
	}
	if result.Env["CITY_KEY"] != "city_val" {
		t.Error("city env key missing")
	}
	// PermissionModes inherited.
	if result.PermissionModes["unrestricted"] != "--yolo" {
		t.Error("PermissionModes not inherited")
	}
}

func TestResolveProviderBuiltinOpenCodeCustomCommandKeepsACPArgsOnCustomBinary(t *testing.T) {
	base := "builtin:opencode"
	cityProviders := map[string]ProviderSpec{
		"custom-opencode": {
			Base:    &base,
			Command: "custom-opencode",
		},
	}
	agent := &Agent{Name: "worker", Provider: "custom-opencode"}

	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("custom-opencode"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.Command != "custom-opencode" {
		t.Fatalf("Command = %q, want custom-opencode", rp.Command)
	}
	if rp.ACPCommand != "" {
		t.Fatalf("ACPCommand = %q, want empty fallback to Command", rp.ACPCommand)
	}
	if got := rp.ACPCommandString(); got != "custom-opencode acp" {
		t.Fatalf("ACPCommandString() = %q, want custom-opencode acp", got)
	}
}

func TestResolveProviderOpenCodeStartupDialogPolicyInheritedByWrapper(t *testing.T) {
	base := "builtin:opencode"
	agent := &Agent{Name: "worker", Provider: "wrapped-opencode"}
	cityProviders := map[string]ProviderSpec{
		"wrapped-opencode": {
			Base: &base,
		},
	}

	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("opencode"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.BuiltinAncestor != "opencode" {
		t.Fatalf("BuiltinAncestor = %q, want opencode", rp.BuiltinAncestor)
	}
	if rp.AcceptStartupDialogs == nil || *rp.AcceptStartupDialogs {
		t.Fatalf("AcceptStartupDialogs = %v, want false inherited from builtin opencode", rp.AcceptStartupDialogs)
	}
}

// TestResolvedProviderHookSuppliesRolePerTurn pins the per-turn role-hook
// capability as a family fact: builtin opencode/mimocode carry it, a wrapped
// custom provider inherits it through BuiltinAncestor, providers whose hooks
// deliver context once at SessionStart (pi) or have no hook (zcode) do not,
// and a fully custom provider with no builtin ancestor never claims it.
func TestResolvedProviderHookSuppliesRolePerTurn(t *testing.T) {
	var nilProvider *ResolvedProvider
	if nilProvider.HookSuppliesRolePerTurn() {
		t.Fatal("nil ResolvedProvider must report false")
	}

	for _, tc := range []struct {
		provider string
		want     bool
	}{
		{provider: "opencode", want: true},
		{provider: "mimocode", want: true},
		{provider: "pi", want: false},
		{provider: "claude", want: false},
		{provider: "codex", want: false},
		{provider: "zcode", want: false},
	} {
		agent := &Agent{Name: "worker", Provider: tc.provider}
		providers := map[string]ProviderSpec{tc.provider: BuiltinProviderAlias(tc.provider)}
		rp, err := ResolveProvider(agent, nil, providers, func(string) (string, error) { return "/usr/bin/x", nil })
		if err != nil {
			t.Fatalf("ResolveProvider(%s): %v", tc.provider, err)
		}
		if got := rp.HookSuppliesRolePerTurn(); got != tc.want {
			t.Errorf("%s HookSuppliesRolePerTurn() = %v, want %v", tc.provider, got, tc.want)
		}
	}

	base := "builtin:opencode"
	wrapped := map[string]ProviderSpec{"wrapped-opencode": {Base: &base}}
	rp, err := ResolveProvider(&Agent{Name: "worker", Provider: "wrapped-opencode"}, nil, wrapped, lookPathOnly("opencode"))
	if err != nil {
		t.Fatalf("ResolveProvider(wrapped-opencode): %v", err)
	}
	if !rp.HookSuppliesRolePerTurn() {
		t.Errorf("wrapped base=builtin:opencode HookSuppliesRolePerTurn() = false, want true (inherited via BuiltinAncestor %q)", rp.BuiltinAncestor)
	}

	standalone := ""
	custom := map[string]ProviderSpec{"custom": {Base: &standalone, Command: "custom-agent", SupportsHooks: boolPtr(true)}}
	rp, err = ResolveProvider(&Agent{Name: "worker", Provider: "custom"}, nil, custom, lookPathOnly("custom-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider(custom): %v", err)
	}
	if rp.HookSuppliesRolePerTurn() {
		t.Error("fully custom provider with no builtin ancestor must not claim a per-turn role hook")
	}

	// An explicit standalone provider (base = "") that happens to carry a
	// builtin NAME is not the builtin: BuiltinFamily is empty even though
	// resolveProviderKind still reports the name. The capability is a fact
	// about the builtin overlay, so it must follow BuiltinAncestor alone.
	for _, name := range []string{"opencode", "mimocode"} {
		shadow := map[string]ProviderSpec{name: {Base: &standalone, Command: name + "-custom", SupportsHooks: boolPtr(true)}}
		rp, err := ResolveProvider(&Agent{Name: "worker", Provider: name}, nil, shadow, lookPathOnly(name+"-custom"))
		if err != nil {
			t.Fatalf("ResolveProvider(standalone %s): %v", name, err)
		}
		if rp.BuiltinAncestor != "" {
			t.Fatalf("standalone %s BuiltinAncestor = %q, want empty", name, rp.BuiltinAncestor)
		}
		if rp.HookSuppliesRolePerTurn() {
			t.Errorf("standalone provider named %q (base = \"\") must not claim a per-turn role hook (Kind=%q Name=%q)", name, rp.Kind, rp.Name)
		}
	}
}

// --- Tri-state capability bool tests ---
//
// These verify the three-way *bool semantics for SupportsHooks,
// SupportsACP, and EmitsPermissionWarning per the provider-inheritance
// design §Tri-state capability bools.

func TestMergeProviderOverBuiltinTriStateChildDisablesParentEnable(t *testing.T) {
	// Parent sets &true, child explicitly sets &false → final &false.
	base := ProviderSpec{Command: "x", SupportsHooks: boolPtr(true)}
	city := ProviderSpec{SupportsHooks: boolPtr(false)}
	result := MergeProviderOverBuiltin(base, city)
	if result.SupportsHooks == nil {
		t.Fatal("SupportsHooks = nil, want &false")
	}
	if *result.SupportsHooks != false {
		t.Errorf("SupportsHooks = %v, want false (child explicit disable wins)", *result.SupportsHooks)
	}
}

func TestMergeProviderOverBuiltinTriStateChildNilInheritsParent(t *testing.T) {
	// Parent sets &true, child absent (nil) → final inherits &true.
	base := ProviderSpec{Command: "x", SupportsHooks: boolPtr(true)}
	city := ProviderSpec{}
	result := MergeProviderOverBuiltin(base, city)
	if result.SupportsHooks == nil {
		t.Fatal("SupportsHooks = nil, want inherited &true")
	}
	if *result.SupportsHooks != true {
		t.Errorf("SupportsHooks = %v, want true (inherited)", *result.SupportsHooks)
	}
}

func TestMergeProviderOverBuiltinTriStateChildEnablesParentNil(t *testing.T) {
	// Parent absent (nil), child sets &true → final &true.
	base := ProviderSpec{Command: "x"}
	city := ProviderSpec{SupportsHooks: boolPtr(true)}
	result := MergeProviderOverBuiltin(base, city)
	if result.SupportsHooks == nil {
		t.Fatal("SupportsHooks = nil, want &true")
	}
	if *result.SupportsHooks != true {
		t.Errorf("SupportsHooks = %v, want true (child enabled)", *result.SupportsHooks)
	}
}

// TestSupportsHooksFalseRegressionTOML verifies that a raw TOML config
// with supports_hooks = false decodes into *bool = &false and propagates
// through resolution as a suppression (resolved.SupportsHooks == false).
// This is the back-compat regression test called out in the migration.
func TestSupportsHooksFalseRegressionTOML(t *testing.T) {
	// Parse TOML that sets supports_hooks = false on a custom provider
	// that inherits from builtin claude (which has SupportsHooks = &true).
	// The explicit false must win over the inherited true.
	fs := fsys.NewFake()
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[providers.no-hooks-claude]
base = "builtin:claude"
supports_hooks = false
`)
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	spec, ok := cfg.Providers["no-hooks-claude"]
	if !ok {
		t.Fatal("provider no-hooks-claude not loaded")
	}
	if spec.SupportsHooks == nil {
		t.Fatal("SupportsHooks decoded as nil, want &false (TOML explicit)")
	}
	if *spec.SupportsHooks != false {
		t.Errorf("SupportsHooks = %v, want false", *spec.SupportsHooks)
	}

	// Resolve through the chain and confirm the explicit false survives
	// inheritance from builtin claude (which has SupportsHooks = &true).
	resolved, err := ResolveProviderChain("no-hooks-claude", spec, cfg.Providers)
	if err != nil {
		t.Fatalf("ResolveProviderChain: %v", err)
	}
	if resolved.SupportsHooks {
		t.Error("resolved SupportsHooks = true, want false (explicit disable must win over inherited enable)")
	}
}

// TestSupportsHooksComposeFragmentDisables verifies that a fragment with
// supports_hooks = false, composed over a builtin-derived provider with
// no local declaration, produces a final &false on the merged spec.
func TestSupportsHooksComposeFragmentDisables(t *testing.T) {
	// Fragment that disables hooks on a provider already present in base.
	base := ProviderSpec{Command: "claude", SupportsHooks: boolPtr(true)}
	// deepMergeProvider uses fragMeta.IsDefined to detect explicit
	// presence, so simulate that by merging directly through
	// MergeProviderOverBuiltin which is the authoritative path.
	frag := ProviderSpec{SupportsHooks: boolPtr(false)}
	merged := MergeProviderOverBuiltin(base, frag)
	if merged.SupportsHooks == nil || *merged.SupportsHooks != false {
		t.Errorf("merged SupportsHooks = %v, want &false", merged.SupportsHooks)
	}
}

// --- ResolveInstallHooks tests ---

func TestResolveInstallHooksAgentOverridesWorkspace(t *testing.T) {
	agent := &Agent{Name: "polecat", InstallAgentHooks: []string{"gemini"}}
	ws := &Workspace{InstallAgentHooks: []string{"claude", "copilot"}}
	got := ResolveInstallHooks(agent, ws)
	if len(got) != 1 || got[0] != "gemini" {
		t.Errorf("ResolveInstallHooks = %v, want [gemini]", got)
	}
}

func TestResolveInstallHooksFallsBackToWorkspace(t *testing.T) {
	agent := &Agent{Name: "mayor"}
	ws := &Workspace{InstallAgentHooks: []string{"claude", "copilot"}}
	got := ResolveInstallHooks(agent, ws)
	if len(got) != 2 || got[0] != "claude" || got[1] != "copilot" {
		t.Errorf("ResolveInstallHooks = %v, want [claude copilot]", got)
	}
}

func TestResolveInstallHooksNilWorkspace(t *testing.T) {
	agent := &Agent{Name: "mayor"}
	got := ResolveInstallHooks(agent, nil)
	if got != nil {
		t.Errorf("ResolveInstallHooks = %v, want nil", got)
	}
}

func TestResolveInstallHooksControlDispatcherIgnoresWorkspaceHooks(t *testing.T) {
	agent := &Agent{
		Name:         ControlDispatcherAgentName,
		StartCommand: ControlDispatcherStartCommandFor("{{.Agent}}"),
	}
	ws := &Workspace{InstallAgentHooks: []string{"gemini"}}
	got := ResolveInstallHooks(agent, ws)
	if len(got) != 0 {
		t.Fatalf("ResolveInstallHooks control-dispatcher = %v, want none", got)
	}
}

func TestResolveInstallHooksNeitherSet(t *testing.T) {
	agent := &Agent{Name: "mayor"}
	ws := &Workspace{Name: "test"}
	got := ResolveInstallHooks(agent, ws)
	if got != nil {
		t.Errorf("ResolveInstallHooks = %v, want nil", got)
	}
}

// --- AgentHasHooks tests ---

func TestAgentHasHooks_ClaudeAlways(t *testing.T) {
	agent := &Agent{Name: "mayor"}
	ws := &Workspace{Name: "test"}
	if !AgentHasHooks(agent, ws, "claude", nil) {
		t.Error("claude should always have hooks")
	}
}

// TestAgentHasHooks_ManagedOverlayHooksByDefault pins the default for
// builtins whose bundled overlay hook gc stages for the launch family
// unconditionally and which primes the session on its own (opencode and
// mimocode): the agent is hook-enabled without install_agent_hooks or
// hooks_installed. hooks_installed = false stays the explicit opt-out, an
// explicit standalone provider (base = "") that carries the builtin name has
// no builtin family and is not covered, and a wrapped provider inherits the
// default through its ancestor.
func TestAgentHasHooks_ManagedOverlayHooksByDefault(t *testing.T) {
	ws := &Workspace{Name: "test"}
	for _, name := range []string{"opencode", "mimocode"} {
		if !AgentHasHooks(&Agent{Name: "worker"}, ws, name, nil) {
			t.Errorf("%s with no install_agent_hooks should have hooks by default (overlay staged unconditionally)", name)
		}
		if !AgentHasHooks(&Agent{Name: "worker"}, ws, name, map[string]ProviderSpec{name: BuiltinProviderAlias(name)}) {
			t.Errorf("%s via builtin alias should have hooks by default", name)
		}
		no := false
		if AgentHasHooks(&Agent{Name: "worker", HooksInstalled: &no}, ws, name, nil) {
			t.Errorf("%s with hooks_installed = false must opt out", name)
		}
		standalone := ""
		shadow := map[string]ProviderSpec{name: {Base: &standalone, Command: name + "-custom"}}
		if AgentHasHooks(&Agent{Name: "worker"}, ws, name, shadow) {
			t.Errorf("standalone [providers.%s] base = \"\" has no builtin family and must not be hook-enabled by default", name)
		}
	}
	base := "builtin:opencode"
	wrapped := map[string]ProviderSpec{"wrapped-opencode": {Base: &base}}
	if !AgentHasHooks(&Agent{Name: "worker"}, ws, "wrapped-opencode", wrapped) {
		t.Error("wrapped base=builtin:opencode should inherit the managed-overlay default")
	}
	// Providers whose staged hook primes once at SessionStart and defers to
	// the launch-time prompt keep the pre-existing default: not hook-enabled
	// unless install_agent_hooks or hooks_installed says so.
	for _, name := range []string{"pi", "codex", "antigravity", "gemini", "kimi", "kiro", "cursor", "copilot", "omp"} {
		if AgentHasHooks(&Agent{Name: "worker"}, ws, name, nil) {
			t.Errorf("%s must not be hook-enabled by default", name)
		}
	}
}

func TestAgentHasHooks_InstallHooksMatch(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{InstallAgentHooks: []string{"gemini", "opencode"}}
	if !AgentHasHooks(agent, ws, "gemini", nil) {
		t.Error("gemini with install_agent_hooks should have hooks")
	}
}

func TestAgentHasHooks_InstallHooksNoMatch(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{InstallAgentHooks: []string{"claude"}}
	if AgentHasHooks(agent, ws, "codex", nil) {
		t.Error("codex not in install_agent_hooks should not have hooks")
	}
}

func TestAgentHasHooks_NoHooksByDefault(t *testing.T) {
	agent := &Agent{Name: "worker"}
	ws := &Workspace{Name: "test"}
	if AgentHasHooks(agent, ws, "codex", nil) {
		t.Error("codex with no install_agent_hooks should not have hooks")
	}
}

func TestAgentHasHooks_ExplicitOverrideTrue(t *testing.T) {
	yes := true
	agent := &Agent{Name: "worker", HooksInstalled: &yes}
	ws := &Workspace{Name: "test"}
	if !AgentHasHooks(agent, ws, "codex", nil) {
		t.Error("hooks_installed=true should override to true")
	}
}

func TestAgentHasHooks_ExplicitOverrideFalse(t *testing.T) {
	no := false
	agent := &Agent{Name: "worker", HooksInstalled: &no}
	ws := &Workspace{Name: "test"}
	// Even claude should be overridden to false when explicit.
	if AgentHasHooks(agent, ws, "claude", nil) {
		t.Error("hooks_installed=false should override even claude")
	}
}

func TestAgentHasHooks_AgentLevelInstallHooks(t *testing.T) {
	agent := &Agent{Name: "worker", InstallAgentHooks: []string{"copilot"}}
	ws := &Workspace{InstallAgentHooks: []string{"claude"}}
	// Agent-level overrides workspace — only copilot in list.
	if !AgentHasHooks(agent, ws, "copilot", nil) {
		t.Error("agent install_agent_hooks should be checked")
	}
	// codex has no managed-overlay default (unlike opencode, which is
	// hook-enabled regardless of the list), so it is the right negative.
	if AgentHasHooks(agent, ws, "codex", nil) {
		t.Error("codex not in agent install_agent_hooks")
	}
}

// TestAgentHasHooks_WrappedClaudeRecognizedViaBuiltinFamily verifies
// that a wrapped custom provider (e.g. claude-max with base = "builtin:claude")
// is recognized as claude-family and gets hooks installed by default —
// matching what literal "claude" would get.
func TestAgentHasHooks_WrappedClaudeRecognizedViaBuiltinFamily(t *testing.T) {
	base := "builtin:claude"
	cityProviders := map[string]ProviderSpec{
		"claude-max": {Base: &base, Command: "claude-max"},
	}
	agent := &Agent{Name: "mayor"}
	ws := &Workspace{Name: "test"}
	if !AgentHasHooks(agent, ws, "claude-max", cityProviders) {
		t.Error("claude-max (wrapped claude) should be recognized as claude-family and have hooks")
	}
}

// --- InstructionsFile default ---

func TestResolveProviderInstructionsFileDefault(t *testing.T) {
	// A provider with no InstructionsFile should default to "AGENTS.md".
	agent := &Agent{Name: "worker", Provider: "custom"}
	cityProviders := map[string]ProviderSpec{
		"custom": {Command: "custom-agent"},
	}
	rp, err := ResolveProvider(agent, nil, cityProviders, lookPathOnly("custom-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", rp.InstructionsFile, "AGENTS.md")
	}
}

func TestResolveProviderInstructionsFileExplicit(t *testing.T) {
	// Claude's explicit InstructionsFile should be preserved.
	agent := &Agent{Name: "mayor", Provider: "claude"}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.InstructionsFile != "CLAUDE.md" {
		t.Errorf("InstructionsFile = %q, want %q", rp.InstructionsFile, "CLAUDE.md")
	}
}

func TestResolveProviderPermissionModesDeepCopy(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "claude"}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}

	// Builtin Claude provider should have permission modes.
	if len(rp.PermissionModes) == 0 {
		t.Fatal("PermissionModes should not be empty for claude provider")
	}
	if _, ok := rp.PermissionModes["unrestricted"]; !ok {
		t.Error("PermissionModes missing 'unrestricted' key")
	}
	if _, ok := rp.PermissionModes["plan"]; !ok {
		t.Error("PermissionModes missing 'plan' key")
	}

	// Verify deep copy: mutating the resolved map must not affect builtins.
	rp.PermissionModes["injected"] = "malicious"
	builtins := BuiltinProviders()
	if _, ok := builtins["claude"].PermissionModes["injected"]; ok {
		t.Error("mutating ResolvedProvider.PermissionModes leaked into builtin ProviderSpec")
	}
}

func TestResolveProviderCustomPermissionModes(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "custom"}
	providers := map[string]ProviderSpec{
		"custom": {
			Command:    "my-agent",
			PromptMode: "arg",
			PermissionModes: map[string]string{
				"safe": "--safe-mode",
				"yolo": "--unsafe",
			},
		},
	}
	rp, err := ResolveProvider(agent, nil, providers, lookPathOnly("my-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if len(rp.PermissionModes) != 2 {
		t.Fatalf("got %d permission modes, want 2", len(rp.PermissionModes))
	}
	if rp.PermissionModes["safe"] != "--safe-mode" {
		t.Errorf("safe mode = %q, want %q", rp.PermissionModes["safe"], "--safe-mode")
	}
}

// --- ResumeCommand ---

func TestResolveProviderResumeCommandFromSpec(t *testing.T) {
	agent := &Agent{Name: "worker", Provider: "custom"}
	providers := map[string]ProviderSpec{
		"custom": {
			Command:       "my-agent",
			ResumeCommand: "my-agent --resume {{.SessionKey}}",
		},
	}
	rp, err := ResolveProvider(agent, nil, providers, lookPathOnly("my-agent"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.ResumeCommand != "my-agent --resume {{.SessionKey}}" {
		t.Errorf("ResumeCommand = %q, want %q", rp.ResumeCommand, "my-agent --resume {{.SessionKey}}")
	}
}

func TestResolveProviderResumeCommandAgentOverride(t *testing.T) {
	agent := &Agent{
		Name:          "worker",
		Provider:      "claude",
		ResumeCommand: "claude --resume {{.SessionKey}} --custom-flag",
	}
	rp, err := ResolveProvider(agent, nil, explicitBuiltins("claude"), lookPathOnly("claude"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if rp.ResumeCommand != "claude --resume {{.SessionKey}} --custom-flag" {
		t.Errorf("ResumeCommand = %q, want agent override", rp.ResumeCommand)
	}
	// ResumeFlag should still be set from builtin (not cleared by ResumeCommand).
	if rp.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want %q (builtin preserved)", rp.ResumeFlag, "--resume")
	}
}

// --- MergeProviderOverBuiltin field sync ---

// TestMergeProviderOverBuiltinFieldSync uses reflection to verify that
// MergeProviderOverBuiltin handles every field on ProviderSpec. When a
// new field is added to ProviderSpec, the merge function must be updated
// or this test will fail.
//
// Approach: set every ProviderSpec field to a non-zero value on the city
// side, merge over a zero-value base, and verify no field remains at its
// zero value. This catches fields that were added to the struct but not
// wired into the merge function.
func TestMergeProviderOverBuiltinFieldSync(t *testing.T) {
	basePtr := "builtin:custom"
	city := ProviderSpec{
		Base:                   &basePtr,
		ArgsAppend:             []string{"--extra"},
		OptionsSchemaMerge:     "by_key",
		DisplayName:            "Custom",
		Command:                "custom-cmd",
		Args:                   []string{"--flag"},
		PromptMode:             "flag",
		PromptFlag:             "--prompt",
		ReadyDelayMs:           5000,
		ReadyPromptPrefix:      "$ ",
		NotReadyMarkers:        []string{"not ready"},
		ProcessNames:           []string{"custom"},
		EmitsPermissionWarning: boolPtr(true),
		AcceptStartupDialogs:   boolPtr(true),
		Env:                    map[string]string{"K": "V"},
		PathCheck:              "custom-bin",
		SupportsACP:            boolPtr(true),
		SupportsHooks:          boolPtr(true),
		InstructionsFile:       "CUSTOM.md",
		ResumeFlag:             "--resume",
		ResumeStyle:            "flag",
		ResumeCommand:          "custom-cmd --resume {{.SessionKey}}",
		TranscriptProbeCommand: "custom-cmd --transcript-root",
		SessionIDFlag:          "--session-id",
		ForkFlag:               "--fork-session",
		PermissionModes:        map[string]string{"yolo": "--yolo"},
		OptionDefaults:         map[string]string{"permission_mode": "yolo"},
		OptionsSchema:          []ProviderOption{{Key: "model"}},
		UpstreamEnv:            UpstreamEnvBinding{BaseURL: "X_BASE_URL", APIKey: "X_API_KEY", AuthToken: "X_AUTH_TOKEN"},
		ProgramStatus:          ProgramStatusBinding{Protocol: ProgramStatusProtocolOSC7501, App: "custom", Relay: boolPtr(true), Env: map[string]string{"P": "1"}},
		PrintArgs:              []string{"-p"},
		TitleModel:             "haiku",
		ACPCommand:             "custom-acp",
		ACPArgs:                []string{"acp-mode"},
		optionFlags:            map[string][]string{"sandbox": {"-s", "read-only"}},
		readFlags:              map[string][]string{"sandbox": {"--sandbox", "read-only"}},
	}

	// Verify every field on city is non-zero (catches new fields not added to test data).
	cv := reflect.ValueOf(city)
	ct := cv.Type()
	for i := 0; i < ct.NumField(); i++ {
		f := ct.Field(i)
		if cv.Field(i).IsZero() {
			t.Errorf("ProviderSpec field %q is zero in test city data — add it to the test", f.Name)
		}
	}

	// Merge city over a zero-value base.
	base := ProviderSpec{}
	result := MergeProviderOverBuiltin(base, city)

	// Every field on the result should be non-zero (city values should propagate).
	rv := reflect.ValueOf(result)
	for i := 0; i < ct.NumField(); i++ {
		f := ct.Field(i)
		if rv.Field(i).IsZero() {
			t.Errorf("MergeProviderOverBuiltin did not propagate field %q from city to result", f.Name)
		}
	}
}

// TestOptionDefaultsTOMLThroughResolve exercises the full path:
// TOML config → LoadWithIncludes (parses + applies patches) → ResolveProvider → EffectiveDefaults.
//
// Three merge layers are verified:
//
//	Layer 1: schema-declared default       (permission_mode → "plan")
//	Layer 2: provider-level option_defaults (model → "sonnet", overriding schema "opus")
//	Layer 3: agent-level option_defaults    (permission_mode → "unrestricted", model → "haiku" via patch)
func TestOptionDefaultsTOMLThroughResolve(t *testing.T) {
	fs := fsys.NewFake()

	// city.toml: custom provider with options_schema + option_defaults,
	// an agent with its own option_defaults, and a patch that adds more.
	fs.Files["/city/city.toml"] = []byte(`
include = ["overrides.toml"]

[workspace]
name = "test"

[providers.testprov]
command = "testprov"
prompt_mode = "arg"

[[providers.testprov.options_schema]]
key = "model"
label = "Model"
type = "select"
default = "opus"

  [[providers.testprov.options_schema.choices]]
  value = "opus"
  label = "Opus"
  flag_args = ["--model", "opus"]

  [[providers.testprov.options_schema.choices]]
  value = "sonnet"
  label = "Sonnet"
  flag_args = ["--model", "sonnet"]

  [[providers.testprov.options_schema.choices]]
  value = "haiku"
  label = "Haiku"
  flag_args = ["--model", "haiku"]

[[providers.testprov.options_schema]]
key = "permission_mode"
label = "Permission Mode"
type = "select"
default = "plan"

  [[providers.testprov.options_schema.choices]]
  value = "plan"
  label = "Plan"
  flag_args = ["--permission-mode", "plan"]

  [[providers.testprov.options_schema.choices]]
  value = "unrestricted"
  label = "Unrestricted"
  flag_args = ["--dangerously-skip-permissions"]

[[providers.testprov.options_schema]]
key = "output_format"
label = "Output Format"
type = "select"
default = "text"

  [[providers.testprov.options_schema.choices]]
  value = "text"
  label = "Text"
  flag_args = ["--output", "text"]

  [[providers.testprov.options_schema.choices]]
  value = "json"
  label = "JSON"
  flag_args = ["--output", "json"]

# Provider-level overrides: model "sonnet" (instead of schema "opus"),
# output_format "json" (instead of schema "text").
# output_format is provider-only — no agent overrides it, proving the
# provider layer independently participates in the merge.
[providers.testprov.option_defaults]
model = "sonnet"
output_format = "json"

[[agent]]
name = "worker"
provider = "testprov"

# Agent-level overrides: permission_mode and model.
# model = "sonnet" here will be overwritten by the patch (model = "haiku"),
# proving patch-wins-over-agent overwrite semantics (not just additive insertion).
[agent.option_defaults]
permission_mode = "unrestricted"
model = "sonnet"
`)

	// Patch fragment: override agent's model to "haiku".
	fs.Files["/city/overrides.toml"] = []byte(`
[[patches.agent]]
name = "worker"

[patches.agent.option_defaults]
model = "haiku"
`)

	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Find the worker agent.
	var worker *Agent
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "worker" {
			worker = &cfg.Agents[i]
			break
		}
	}
	if worker == nil {
		t.Fatal("worker agent not found in loaded config")
	}

	// After patching, agent.OptionDefaults should have both keys.
	if got := worker.OptionDefaults["permission_mode"]; got != "unrestricted" {
		t.Errorf("after patch: agent.OptionDefaults[permission_mode] = %q, want %q", got, "unrestricted")
	}
	if got := worker.OptionDefaults["model"]; got != "haiku" {
		t.Errorf("after patch: agent.OptionDefaults[model] = %q, want %q", got, "haiku")
	}

	// Resolve the provider — this merges all three layers into EffectiveDefaults.
	rp, err := ResolveProvider(worker, &cfg.Workspace, cfg.Providers, lookPathOnly("testprov"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}

	// Layer 1 (schema default "opus") overridden by Layer 2 (provider "sonnet"),
	// then overridden by Layer 3 (agent "haiku" via patch).
	// This also proves overwrite semantics: agent inline had model = "sonnet",
	// but the patch overwrites it to "haiku".
	if got := rp.EffectiveDefaults["model"]; got != "haiku" {
		t.Errorf("EffectiveDefaults[model] = %q, want %q (agent patch should override agent inline and provider default)", got, "haiku")
	}

	// Layer 1 (schema default "plan") overridden by Layer 3 (agent "unrestricted").
	if got := rp.EffectiveDefaults["permission_mode"]; got != "unrestricted" {
		t.Errorf("EffectiveDefaults[permission_mode] = %q, want %q (agent default should override schema default)", got, "unrestricted")
	}

	// Layer 2 (provider "json") is NOT overridden by any agent-level source.
	// This proves the provider layer independently participates in the merge —
	// without it, output_format would remain at schema default "text".
	if got := rp.EffectiveDefaults["output_format"]; got != "json" {
		t.Errorf("EffectiveDefaults[output_format] = %q, want %q (provider default should override schema default)", got, "json")
	}
}

// TestOptionDefaultsRigOverrideThroughResolve exercises the rig-level override
// path: TOML config → LoadWithIncludes (which internally calls ExpandPacks,
// applying AgentOverride) → ResolveProvider → EffectiveDefaults.
//
// This complements TestOptionDefaultsTOMLThroughResolve which tests the patch path.
// The rig override path is a separate code flow through applyAgentOverride (pack.go).
func TestOptionDefaultsRigOverrideThroughResolve(t *testing.T) {
	fs := fsys.NewFake()

	// Pack defines an agent with no option_defaults.
	fs.Files["/city/packs/svc/pack.toml"] = []byte(`[pack]
name = "svc"
schema = 1

[[agent]]
name = "coder"
provider = "testprov"
`)

	// city.toml: provider with options_schema + rig with override option_defaults.
	// No provider-level option_defaults — only schema defaults + agent overrides.
	fs.Files["/city/city.toml"] = []byte(`
[workspace]
name = "test"

[providers.testprov]
command = "testprov"
prompt_mode = "arg"

[[providers.testprov.options_schema]]
key = "model"
label = "Model"
type = "select"
default = "opus"

  [[providers.testprov.options_schema.choices]]
  value = "opus"
  label = "Opus"
  flag_args = ["--model", "opus"]

  [[providers.testprov.options_schema.choices]]
  value = "haiku"
  label = "Haiku"
  flag_args = ["--model", "haiku"]

[[providers.testprov.options_schema]]
key = "permission_mode"
label = "Permission Mode"
type = "select"
default = "plan"

  [[providers.testprov.options_schema.choices]]
  value = "plan"
  label = "Plan"
  flag_args = ["--permission-mode", "plan"]

  [[providers.testprov.options_schema.choices]]
  value = "unrestricted"
  label = "Unrestricted"
  flag_args = ["--dangerously-skip-permissions"]

[[rigs]]
name = "myrig"
path = "/repo"
includes = ["packs/svc"]

[[rigs.overrides]]
agent = "coder"

[rigs.overrides.option_defaults]
model = "haiku"
permission_mode = "unrestricted"
`)

	// LoadWithIncludes handles the full pipeline: parse TOML → apply patches →
	// ExpandPacks (which applies rig overrides). No separate ExpandPacks call needed.
	cfg, _, err := LoadWithIncludes(fs, "/city/city.toml")
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	// Find the expanded agent — verify exactly one exists (LoadWithIncludes
	// already expanded packs; a duplicate would indicate double expansion).
	var coder *Agent
	coderCount := 0
	for i := range cfg.Agents {
		if cfg.Agents[i].Name == "coder" {
			coder = &cfg.Agents[i]
			coderCount++
		}
	}
	if coder == nil {
		t.Fatal("coder agent not found after expansion")
	}
	if coderCount != 1 {
		t.Fatalf("expected exactly 1 coder agent, got %d (double expansion?)", coderCount)
	}

	// Override should have set agent.OptionDefaults.
	if got := coder.OptionDefaults["model"]; got != "haiku" {
		t.Errorf("after override: agent.OptionDefaults[model] = %q, want %q", got, "haiku")
	}

	// Resolve: no provider option_defaults, so only schema defaults + agent overrides.
	rp, err := ResolveProvider(coder, &cfg.Workspace, cfg.Providers, lookPathOnly("testprov"))
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}

	// Schema default "opus" overridden by agent override "haiku".
	if got := rp.EffectiveDefaults["model"]; got != "haiku" {
		t.Errorf("EffectiveDefaults[model] = %q, want %q", got, "haiku")
	}
	// Schema default "plan" overridden by agent override "unrestricted".
	if got := rp.EffectiveDefaults["permission_mode"]; got != "unrestricted" {
		t.Errorf("EffectiveDefaults[permission_mode] = %q, want %q", got, "unrestricted")
	}
}

func TestResolveProviderImportedPackProvidersMergeAndCityOverrideWins(t *testing.T) {
	dir := t.TempDir()
	cityDir := filepath.Join(dir, "city")
	helperDir := filepath.Join(cityDir, "assets", "helper")

	writeTestFile(t, cityDir, "pack.toml", `
[pack]
name = "test-city"
schema = 2

[imports.helper]
source = "./assets/helper"

[providers.claude]
command = "claude"
args = ["--city"]
prompt_mode = "flag"
prompt_flag = "--city-prompt"
`)

	writeTestFile(t, helperDir, "pack.toml", `
[pack]
name = "helper"
schema = 2

[providers.claude]
command = "claude"
args = ["--helper"]
prompt_mode = "none"

[providers.codex]
command = "codex"
args = ["--from-helper"]
prompt_mode = "flag"
prompt_flag = "--message"
`)

	writeTestFile(t, cityDir, "city.toml", `
[workspace]
name = "test-city"
`)
	writeTestFile(t, cityDir, filepath.Join("agents", "mayor", "agent.toml"), `
provider = "claude"
`)
	writeTestFile(t, cityDir, filepath.Join("agents", "worker", "agent.toml"), `
provider = "codex"
`)

	cfg, _, err := LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityDir, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}

	if _, ok := cfg.Providers["codex"]; !ok {
		t.Fatal("codex provider should be merged from imported pack")
	}
	if got := cfg.Providers["claude"].Args; !reflect.DeepEqual(got, []string{"--city"}) {
		t.Fatalf("claude provider args = %v, want city override", got)
	}

	var mayor, worker *Agent
	for i := range cfg.Agents {
		switch cfg.Agents[i].Name {
		case "mayor":
			mayor = &cfg.Agents[i]
		case "worker":
			worker = &cfg.Agents[i]
		}
	}
	if mayor == nil || worker == nil {
		t.Fatalf("expected mayor and worker agents, got mayor=%v worker=%v", mayor != nil, worker != nil)
	}

	mayorProvider, err := ResolveProvider(mayor, &cfg.Workspace, cfg.Providers, lookPathOnly("claude", "codex"))
	if err != nil {
		t.Fatalf("ResolveProvider(mayor): %v", err)
	}
	if !reflect.DeepEqual(mayorProvider.Args, []string{"--city"}) {
		t.Errorf("mayor provider args = %v, want city override", mayorProvider.Args)
	}
	if mayorProvider.PromptMode != "flag" {
		t.Errorf("mayor prompt mode = %q, want %q", mayorProvider.PromptMode, "flag")
	}
	if mayorProvider.PromptFlag != "--city-prompt" {
		t.Errorf("mayor prompt flag = %q, want %q", mayorProvider.PromptFlag, "--city-prompt")
	}

	workerProvider, err := ResolveProvider(worker, &cfg.Workspace, cfg.Providers, lookPathOnly("claude", "codex"))
	if err != nil {
		t.Fatalf("ResolveProvider(worker): %v", err)
	}
	if !reflect.DeepEqual(workerProvider.Args, []string{"--from-helper"}) {
		t.Errorf("worker provider args = %v, want imported provider args", workerProvider.Args)
	}
	if workerProvider.PromptMode != "flag" {
		t.Errorf("worker prompt mode = %q, want %q", workerProvider.PromptMode, "flag")
	}
	if workerProvider.PromptFlag != "--message" {
		t.Errorf("worker prompt flag = %q, want %q", workerProvider.PromptFlag, "--message")
	}
}
