package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestBuiltinProviders(t *testing.T) {
	providers := BuiltinProviders()
	order := BuiltinProviderOrder()

	// Must have exactly 18 built-in providers.
	if len(providers) != 18 {
		t.Fatalf("len(BuiltinProviders()) = %d, want 18", len(providers))
	}
	if len(order) != 18 {
		t.Fatalf("len(BuiltinProviderOrder()) = %d, want 18", len(order))
	}

	// Every entry in order must exist in providers.
	for _, name := range order {
		p, ok := providers[name]
		if !ok {
			t.Errorf("BuiltinProviders() missing %q", name)
			continue
		}
		if p.Command == "" {
			t.Errorf("provider %q has empty Command", name)
		}
		if p.DisplayName == "" {
			t.Errorf("provider %q has empty DisplayName", name)
		}
	}

	// Every provider must be in order.
	for name := range providers {
		found := false
		for _, o := range order {
			if o == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("provider %q not in BuiltinProviderOrder()", name)
		}
	}
}

func TestBuiltinProvidersClaude(t *testing.T) {
	p := BuiltinProviders()["claude"]
	if p.Command != "claude" {
		t.Errorf("Command = %q, want %q", p.Command, "claude")
	}
	// Args is nil -- schema-managed flags moved to OptionDefaults.
	if p.Args != nil {
		t.Errorf("Args = %v, want nil (schema flags moved to OptionDefaults)", p.Args)
	}
	if p.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("OptionDefaults[permission_mode] = %q, want unrestricted", p.OptionDefaults["permission_mode"])
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "arg")
	}
	if p.ReadyDelayMs != 10000 {
		t.Errorf("ReadyDelayMs = %d, want 10000", p.ReadyDelayMs)
	}
	if !derefBool(p.EmitsPermissionWarning) {
		t.Error("EmitsPermissionWarning = false, want true")
	}
}

func TestBuiltinProvidersClaudeModelChoices(t *testing.T) {
	p := BuiltinProviders()["claude"]
	var model OptionChoice
	var oldOpus OptionChoice
	for _, opt := range p.OptionsSchema {
		if opt.Key != "model" {
			continue
		}
		for _, choice := range opt.Choices {
			switch choice.Value {
			case "opus":
				model = choice
			case "opus-4-7":
				oldOpus = choice
			}
		}
	}
	if !reflect.DeepEqual(model.FlagArgs, []string{"--model", "claude-opus-4-8"}) {
		t.Fatalf("opus FlagArgs = %v, want Opus 4.8", model.FlagArgs)
	}
	if !reflect.DeepEqual(oldOpus.FlagArgs, []string{"--model", "claude-opus-4-7"}) {
		t.Fatalf("opus-4-7 FlagArgs = %v, want Opus 4.7 preserved", oldOpus.FlagArgs)
	}
}

func TestBuiltinClaudeCommandString(t *testing.T) {
	// After migration, claude's Args is nil. CommandString() returns just "claude".
	// Schema-managed flags come from ResolveDefaultArgs() instead.
	p := BuiltinProviders()["claude"]
	rp := &ResolvedProvider{
		Command:           p.Command,
		Args:              p.Args,
		OptionsSchema:     p.OptionsSchema,
		EffectiveDefaults: ComputeEffectiveDefaults(p.OptionsSchema, p.OptionDefaults, nil),
	}
	cs := rp.CommandString()
	if cs != "claude" {
		t.Errorf("CommandString() = %q, want %q", cs, "claude")
	}
	// Default args should produce the permission flag and effort flag.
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

func TestBuiltinProvidersCodex(t *testing.T) {
	p := BuiltinProviders()["codex"]
	if p.Command != "codex" {
		t.Errorf("Command = %q, want %q", p.Command, "codex")
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "arg")
	}
	if p.ReadyDelayMs != 3000 {
		t.Errorf("ReadyDelayMs = %d, want 3000", p.ReadyDelayMs)
	}
	if derefBool(p.EmitsPermissionWarning) {
		t.Error("EmitsPermissionWarning = true, want false")
	}
}

func TestBuiltinProvidersGemini(t *testing.T) {
	p := BuiltinProviders()["gemini"]
	if p.Command != "gemini" {
		t.Errorf("Command = %q, want %q", p.Command, "gemini")
	}
	// Args is nil -- schema-managed flags moved to OptionDefaults.
	if p.Args != nil {
		t.Errorf("Args = %v, want nil (schema flags moved to OptionDefaults)", p.Args)
	}
	if p.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("OptionDefaults[permission_mode] = %q, want unrestricted", p.OptionDefaults["permission_mode"])
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "arg")
	}
	if p.ReadyPromptPrefix != "> " {
		t.Errorf("ReadyPromptPrefix = %q, want %q", p.ReadyPromptPrefix, "> ")
	}
	if p.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000", p.ReadyDelayMs)
	}
	if len(p.ProcessNames) != 2 || p.ProcessNames[0] != "gemini" || p.ProcessNames[1] != "node" {
		t.Errorf("ProcessNames = %v, want [gemini node]", p.ProcessNames)
	}
}

func TestBuiltinProvidersKimi(t *testing.T) {
	p := BuiltinProviders()["kimi"]
	if p.Command != "kimi" {
		t.Errorf("Command = %q, want %q", p.Command, "kimi")
	}
	if !reflect.DeepEqual(p.Args, []string{"--yolo", "--no-thinking"}) {
		t.Errorf("Args = %v, want [--yolo --no-thinking]", p.Args)
	}
	if p.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want none", p.PromptMode)
	}
	if p.PromptFlag != "" {
		t.Errorf("PromptFlag = %q, want empty", p.PromptFlag)
	}
	if p.ReadyDelayMs != 5000 {
		t.Errorf("ReadyDelayMs = %d, want 5000", p.ReadyDelayMs)
	}
	if !reflect.DeepEqual(p.ProcessNames, []string{"kimi", "python"}) {
		t.Errorf("ProcessNames = %v, want [kimi python]", p.ProcessNames)
	}
	if !derefBool(p.SupportsACP) {
		t.Error("SupportsACP = false, want true")
	}
	if !derefBool(p.SupportsHooks) {
		t.Error("SupportsHooks = false, want true")
	}
	if p.ResumeFlag != "--session" {
		t.Errorf("ResumeFlag = %q, want --session", p.ResumeFlag)
	}
	if p.ResumeStyle != "flag" {
		t.Errorf("ResumeStyle = %q, want flag", p.ResumeStyle)
	}
	if p.AcceptStartupDialogs == nil || *p.AcceptStartupDialogs {
		t.Errorf("AcceptStartupDialogs = %v, want false", p.AcceptStartupDialogs)
	}
	if !reflect.DeepEqual(p.ACPArgs, []string{"--yolo", "--no-thinking", "acp"}) {
		t.Errorf("ACPArgs = %v, want [--yolo --no-thinking acp]", p.ACPArgs)
	}
	if !reflect.DeepEqual(p.PrintArgs, []string{"--quiet", "--prompt"}) {
		t.Errorf("PrintArgs = %v, want [--quiet --prompt]", p.PrintArgs)
	}
	if p.TitleModel != "kimi-k2.6" {
		t.Errorf("TitleModel = %q, want kimi-k2.6", p.TitleModel)
	}
}

func TestBuiltinProvidersCursor(t *testing.T) {
	p := BuiltinProviders()["cursor"]
	if p.Command != "cursor-agent" {
		t.Errorf("Command = %q, want %q", p.Command, "cursor-agent")
	}
	if !reflect.DeepEqual(p.Args, []string{"-f", "--trust"}) {
		t.Errorf("Args = %v, want [-f --trust]", p.Args)
	}
	rp := &ResolvedProvider{
		Command:           p.Command,
		Args:              p.Args,
		OptionsSchema:     p.OptionsSchema,
		EffectiveDefaults: ComputeEffectiveDefaults(p.OptionsSchema, p.OptionDefaults, nil),
	}
	if got := rp.CommandString(); got != "cursor-agent -f --trust" {
		t.Errorf("CommandString() = %q, want %q", got, "cursor-agent -f --trust")
	}
	if got := rp.ResolveDefaultArgs(); len(got) != 0 {
		t.Errorf("ResolveDefaultArgs() = %v, want no MCP approval args by default", got)
	}
	mcpApproval := findOption(p.OptionsSchema, "mcp_approval")
	if mcpApproval == nil {
		t.Fatal("OptionsSchema missing mcp_approval")
	}
	if mcpApproval.Default != "prompt" {
		t.Errorf("mcp_approval default = %q, want prompt", mcpApproval.Default)
	}
	approve := findChoice(mcpApproval.Choices, "approve")
	if approve == nil || !reflect.DeepEqual(approve.FlagArgs, []string{"--approve-mcps"}) {
		t.Fatalf("mcp_approval approve choice = %+v, want --approve-mcps", approve)
	}
	rp.EffectiveDefaults = ComputeEffectiveDefaults(p.OptionsSchema, map[string]string{"mcp_approval": "approve"}, nil)
	if got := rp.ResolveDefaultArgs(); !reflect.DeepEqual(got, []string{"--approve-mcps"}) {
		t.Errorf("ResolveDefaultArgs(opt-in) = %v, want [--approve-mcps]", got)
	}
	if p.PromptMode != "arg" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "arg")
	}
	if p.ReadyPromptPrefix != "\u2192 " {
		t.Errorf("ReadyPromptPrefix = %q, want %q", p.ReadyPromptPrefix, "\u2192 ")
	}
	if p.ReadyDelayMs != 10000 {
		t.Errorf("ReadyDelayMs = %d, want 10000", p.ReadyDelayMs)
	}
	if len(p.ProcessNames) != 1 || p.ProcessNames[0] != "cursor-agent" {
		t.Errorf("ProcessNames = %v, want [cursor-agent]", p.ProcessNames)
	}
	if !derefBool(p.SupportsHooks) {
		t.Error("SupportsHooks = false, want true")
	}
	if p.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", p.InstructionsFile, "AGENTS.md")
	}
}

func TestBuiltinProvidersReturnsNewMap(t *testing.T) {
	a := BuiltinProviders()
	b := BuiltinProviders()
	a["claude"] = ProviderSpec{Command: "mutated"}
	if b["claude"].Command == "mutated" {
		t.Error("BuiltinProviders() should return a new map each time")
	}
}

// TestBuiltinProvidersOpenCode verifies the opencode provider keeps startup
// instructions out of bare argv. OpenCode treats positional prompt payloads as
// project paths in TUI mode, so tmux startup delivery must use --prompt.
func TestBuiltinProvidersOpenCode(t *testing.T) {
	p := BuiltinProviders()["opencode"]
	if p.Command != "opencode" {
		t.Errorf("Command = %q, want %q", p.Command, "opencode")
	}
	if p.ACPCommand != "" {
		t.Errorf("ACPCommand = %q, want empty fallback to Command", p.ACPCommand)
	}
	if !reflect.DeepEqual(p.ACPArgs, []string{"acp"}) {
		t.Errorf("ACPArgs = %v, want [acp]", p.ACPArgs)
	}
	if p.PromptMode != "flag" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "flag")
	}
	if p.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want --prompt", p.PromptFlag)
	}
	if !derefBool(p.SupportsHooks) {
		t.Error("SupportsHooks = false, want true")
	}
	if !derefBool(p.SupportsACP) {
		t.Error("SupportsACP = false, want true")
	}
	if p.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", p.InstructionsFile, "AGENTS.md")
	}
	if p.ResumeFlag != "--session" {
		t.Errorf("ResumeFlag = %q, want --session", p.ResumeFlag)
	}
	if p.ResumeStyle != "flag" {
		t.Errorf("ResumeStyle = %q, want flag", p.ResumeStyle)
	}
	if p.ReadyDelayMs != 8000 {
		t.Errorf("ReadyDelayMs = %d, want 8000", p.ReadyDelayMs)
	}
	if p.AcceptStartupDialogs == nil || *p.AcceptStartupDialogs {
		t.Errorf("AcceptStartupDialogs = %v, want false (OpenCode permissions are non-interactive)", p.AcceptStartupDialogs)
	}
}

func TestBuiltinProvidersKiro(t *testing.T) {
	p := BuiltinProviders()["kiro"]
	if p.Command != "kiro-cli" {
		t.Errorf("Command = %q, want %q", p.Command, "kiro-cli")
	}
	if !reflect.DeepEqual(p.Args, []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"}) {
		t.Errorf("Args = %v, want [chat --no-interactive --agent gascity --trust-all-tools]", p.Args)
	}
	if !reflect.DeepEqual(p.ACPArgs, []string{"acp", "--agent", "gascity"}) {
		t.Errorf("ACPArgs = %v, want [acp --agent gascity]", p.ACPArgs)
	}
	if !derefBool(p.SupportsACP) {
		t.Error("SupportsACP = false, want true")
	}
	if !derefBool(p.SupportsHooks) {
		t.Error("SupportsHooks = false, want true")
	}
	if p.AcceptStartupDialogs == nil || *p.AcceptStartupDialogs {
		t.Errorf("AcceptStartupDialogs = %v, want false (kiro launches --trust-all-tools, shows no startup dialogs)", p.AcceptStartupDialogs)
	}
}

// TestBuiltinProvidersOpenCodePromptModeRegression guards against switching
// OpenCode back to argv-based prompt delivery. Gas City renders the startup
// prompt as startup material, so OpenCode must not receive it as a bare
// positional argument at startup.
func TestBuiltinProvidersOpenCodePromptModeRegression(t *testing.T) {
	p := BuiltinProviders()["opencode"]
	if p.PromptMode == "arg" {
		t.Fatal("PromptMode must not be \"arg\" — OpenCode interprets positional prompt argv as a project path")
	}
	if p.PromptMode != "flag" || p.PromptFlag != "--prompt" {
		t.Fatalf("OpenCode prompt delivery = %q %q, want flag --prompt", p.PromptMode, p.PromptFlag)
	}
}

// TestBuiltinProvidersResumeFlags asserts that every builtin provider known
// to support session resume populates ResumeFlag and ResumeStyle. The flag
// shapes are mirrored from gastown's reference table (mayor/rig/internal/
// config/agents.go) which has been validated against each provider's CLI.
// session_reconciler.resolveResumeCommand short-circuits when ResumeFlag is
// empty, silently dropping the session-id and starting a fresh process —
// regressing one of these to "" would re-introduce that bug for the
// provider in question.
func TestBuiltinProvidersResumeFlags(t *testing.T) {
	tests := []struct {
		provider    string
		resumeFlag  string
		resumeStyle string
	}{
		{"claude", "--resume", "flag"},
		{"codex", "resume", "subcommand"},
		{"gemini", "--resume", "flag"},
		{"cursor", "--resume", "flag"},
		{"copilot", "--resume", "flag"},
		{"amp", "threads continue", "subcommand"},
		{"opencode", "--session", "flag"},
		{"auggie", "--resume", "flag"},
		{"omp", "--resume", "flag"},
	}
	providers := BuiltinProviders()
	for _, tt := range tests {
		t.Run(tt.provider, func(t *testing.T) {
			p, ok := providers[tt.provider]
			if !ok {
				t.Fatalf("BuiltinProviders() missing %q", tt.provider)
			}
			if p.ResumeFlag != tt.resumeFlag {
				t.Errorf("ResumeFlag = %q, want %q", p.ResumeFlag, tt.resumeFlag)
			}
			if p.ResumeStyle != tt.resumeStyle {
				t.Errorf("ResumeStyle = %q, want %q", p.ResumeStyle, tt.resumeStyle)
			}
		})
	}
}

// TestBuiltinProvidersSessionIDFlag pins that built-in providers only populate
// SessionIDFlag when their CLI supports caller-supplied fresh session IDs.
// Populating it for a CLI that has no such flag makes resolveSessionCommand
// emit an unsupported first-start command and prevents hook-time provider
// session IDs from becoming the durable session_key.
//
// Claude Code is the exception: `claude --session-id <uuid>` starts a fresh
// conversation under a caller-chosen UUID (verified against claude 2.1.233),
// and it is the only way gc can hand `--resume <uuid>` back on restart —
// claude has no gc session hook that could persist a provider-side key, so
// without this flag every restart silently starts a new conversation.
func TestBuiltinProvidersSessionIDFlag(t *testing.T) {
	providers := BuiltinProviders()
	for _, name := range []string{"codex", "gemini", "cursor", "copilot", "amp", "opencode", "auggie", "pi", "omp"} {
		if got := providers[name].SessionIDFlag; got != "" {
			t.Errorf("%s SessionIDFlag = %q, want empty (no documented start-with-id flag)", name, got)
		}
	}
	if got := providers["claude"].SessionIDFlag; got != "--session-id" {
		t.Errorf("claude SessionIDFlag = %q, want --session-id (restart resume depends on it)", got)
	}
}

func TestBuiltinProvidersCerebrasOpenCodePreset(t *testing.T) {
	p := BuiltinProviders()["cerebras"]
	if p.Command != "opencode" {
		t.Errorf("Command = %q, want %q", p.Command, "opencode")
	}
	if p.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "none")
	}
	if p.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", p.InstructionsFile, "AGENTS.md")
	}
	if !derefBool(p.SupportsACP) {
		t.Fatal("SupportsACP = false, want true")
	}
	if !derefBool(p.SupportsHooks) {
		t.Fatal("SupportsHooks = false, want true")
	}
	if !reflect.DeepEqual(p.ACPArgs, []string{"acp"}) {
		t.Fatalf("ACPArgs = %v, want [acp]", p.ACPArgs)
	}
	if p.OptionDefaults["model"] != "cerebras/gpt-oss-120b" {
		t.Fatalf("OptionDefaults[model] = %q, want cerebras/gpt-oss-120b", p.OptionDefaults["model"])
	}

	rp := specToResolved("cerebras", &p)
	if got := rp.ProviderSessionCreateTransport(); got != "acp" {
		t.Fatalf("ProviderSessionCreateTransport() = %q, want acp", got)
	}
	if got, want := rp.ResolveDefaultArgs(), []string{"--model", "cerebras/gpt-oss-120b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveDefaultArgs() = %v, want %v", got, want)
	}
	if got, want := rp.TitleModelFlagArgs(), []string{"--model", "cerebras/gpt-oss-120b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TitleModelFlagArgs() = %v, want %v", got, want)
	}

	launch, err := BuildProviderLaunchCommand("", rp, nil, "acp")
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand: %v", err)
	}
	if want := "opencode acp --model cerebras/gpt-oss-120b"; launch.Command != want {
		t.Fatalf("Command = %q, want %q", launch.Command, want)
	}
}

func TestBuiltinProvidersGroqOpenCodePreset(t *testing.T) {
	p := BuiltinProviders()["groq"]
	if p.Command != "opencode" {
		t.Errorf("Command = %q, want %q", p.Command, "opencode")
	}
	if p.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "none")
	}
	if p.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", p.InstructionsFile, "AGENTS.md")
	}
	if !derefBool(p.SupportsACP) {
		t.Fatal("SupportsACP = false, want true")
	}
	if !derefBool(p.SupportsHooks) {
		t.Fatal("SupportsHooks = false, want true")
	}
	if !reflect.DeepEqual(p.ACPArgs, []string{"acp"}) {
		t.Fatalf("ACPArgs = %v, want [acp]", p.ACPArgs)
	}
	if p.OptionDefaults["model"] != "groq/openai/gpt-oss-120b" {
		t.Fatalf("OptionDefaults[model] = %q, want groq/openai/gpt-oss-120b", p.OptionDefaults["model"])
	}

	rp := specToResolved("groq", &p)
	if got := rp.ProviderSessionCreateTransport(); got != "acp" {
		t.Fatalf("ProviderSessionCreateTransport() = %q, want acp", got)
	}
	if got, want := rp.ResolveDefaultArgs(), []string{"--model", "groq/openai/gpt-oss-120b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveDefaultArgs() = %v, want %v", got, want)
	}
	if got, want := rp.TitleModelFlagArgs(), []string{"--model", "groq/openai/gpt-oss-20b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TitleModelFlagArgs() = %v, want %v", got, want)
	}

	launch, err := BuildProviderLaunchCommand("", rp, nil, "acp")
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand: %v", err)
	}
	if want := "opencode acp --model groq/openai/gpt-oss-120b"; launch.Command != want {
		t.Fatalf("Command = %q, want %q", launch.Command, want)
	}
}

func TestBuiltinProvidersGrokPreset(t *testing.T) {
	p := BuiltinProviders()["grok"]
	if p.Command != "grok" {
		t.Errorf("Command = %q, want %q", p.Command, "grok")
	}
	if p.PromptMode != "none" {
		t.Errorf("PromptMode = %q, want %q", p.PromptMode, "none")
	}
	if p.InstructionsFile != "AGENTS.md" {
		t.Errorf("InstructionsFile = %q, want %q", p.InstructionsFile, "AGENTS.md")
	}
	if derefBool(p.SupportsACP) {
		t.Error("SupportsACP = true, want false")
	}
	if derefBool(p.SupportsHooks) {
		t.Error("SupportsHooks = true, want false")
	}
	if got, want := p.PermissionModes["unrestricted"], "--permission-mode bypassPermissions"; got != want {
		t.Errorf("PermissionModes[unrestricted] = %q, want %q", got, want)
	}
	if p.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("OptionDefaults[permission_mode] = %q, want unrestricted", p.OptionDefaults["permission_mode"])
	}
	if p.ResumeFlag != "--resume" {
		t.Errorf("ResumeFlag = %q, want %q", p.ResumeFlag, "--resume")
	}
	if p.TitleModel != "grok-composer-2.5-fast" {
		t.Errorf("TitleModel = %q, want %q", p.TitleModel, "grok-composer-2.5-fast")
	}
	if p.ReadyDelayMs != 12000 {
		t.Errorf("ReadyDelayMs = %d, want 12000", p.ReadyDelayMs)
	}

	rp := specToResolved("grok", &p)
	if got := rp.ProviderSessionCreateTransport(); got != "" {
		t.Fatalf("ProviderSessionCreateTransport() = %q, want \"\" (no ACP)", got)
	}
	if p.OptionDefaults["model"] != "grok-composer-2.5-fast" {
		t.Errorf("OptionDefaults[model] = %q, want grok-composer-2.5-fast", p.OptionDefaults["model"])
	}
	if got, want := rp.ResolveDefaultArgs(), []string{"--permission-mode", "bypassPermissions", "--model", "grok-composer-2.5-fast"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("ResolveDefaultArgs() = %v, want %v", got, want)
	}
	if got, want := rp.TitleModelFlagArgs(), []string{"--model", "grok-composer-2.5-fast"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("TitleModelFlagArgs() = %v, want %v", got, want)
	}
}

func TestBuiltinProviderOrderReturnsNewSlice(t *testing.T) {
	a := BuiltinProviderOrder()
	b := BuiltinProviderOrder()
	a[0] = "mutated"
	if b[0] == "mutated" {
		t.Error("BuiltinProviderOrder() should return a new slice each time")
	}
}

func TestCommandStringNoArgs(t *testing.T) {
	rp := &ResolvedProvider{Command: "claude"}
	if got := rp.CommandString(); got != "claude" {
		t.Errorf("CommandString() = %q, want %q", got, "claude")
	}
}

func TestCommandStringWithArgs(t *testing.T) {
	rp := &ResolvedProvider{
		Command: "claude",
		Args:    []string{"--dangerously-skip-permissions"},
	}
	want := "claude --dangerously-skip-permissions"
	if got := rp.CommandString(); got != want {
		t.Errorf("CommandString() = %q, want %q", got, want)
	}
}

func TestCommandStringMultipleArgs(t *testing.T) {
	rp := &ResolvedProvider{
		Command: "gemini",
		Args:    []string{"--approval-mode", "yolo"},
	}
	want := "gemini --approval-mode yolo"
	if got := rp.CommandString(); got != want {
		t.Errorf("CommandString() = %q, want %q", got, want)
	}
}

func TestCommandStringQuotesShellMetacharacters(t *testing.T) {
	rp := &ResolvedProvider{
		Command: "codex",
		Args:    []string{"--model", "sonnet[1m]", "--message", "it's ready"},
	}
	want := "codex --model 'sonnet[1m]' --message 'it'\\''s ready'"
	if got := rp.CommandString(); got != want {
		t.Errorf("CommandString() = %q, want %q", got, want)
	}
}

func TestACPCommandString(t *testing.T) {
	tests := []struct {
		name string
		rp   ResolvedProvider
		want string
	}{
		{
			name: "FullOverride",
			rp: ResolvedProvider{
				Command:    "opencode",
				Args:       []string{"--verbose"},
				ACPCommand: "opencode-acp",
				ACPArgs:    []string{"--json-rpc"},
			},
			want: "opencode-acp --json-rpc",
		},
		{
			name: "FallbackToCommand",
			rp: ResolvedProvider{
				Command: "opencode",
				Args:    []string{"--verbose"},
			},
			want: "opencode --verbose",
		},
		{
			name: "PartialOverride_CommandOnly",
			rp: ResolvedProvider{
				Command:    "opencode",
				Args:       []string{"--verbose"},
				ACPCommand: "opencode-acp",
			},
			want: "opencode-acp --verbose",
		},
		{
			name: "PartialOverride_ArgsOnly",
			rp: ResolvedProvider{
				Command: "opencode",
				Args:    []string{"--verbose"},
				ACPArgs: []string{"--json-rpc"},
			},
			want: "opencode --json-rpc",
		},
		{
			name: "EmptyACPArgs",
			rp: ResolvedProvider{
				Command:    "opencode",
				Args:       []string{"--verbose"},
				ACPCommand: "opencode-acp",
				ACPArgs:    []string{},
			},
			want: "opencode-acp",
		},
		{
			name: "BuiltinKimiPreservesGlobalFlags",
			rp: ResolvedProvider{
				Command: "kimi",
				Args:    []string{"--yolo", "--no-thinking"},
				ACPArgs: []string{"--yolo", "--no-thinking", "acp"},
			},
			want: "kimi --yolo --no-thinking acp",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.rp.ACPCommandString()
			if got != tt.want {
				t.Errorf("ACPCommandString() = %q, want %q", got, tt.want)
			}
		})
	}

	// Verify FallbackToCommand produces same result as CommandString().
	t.Run("FallbackMatchesCommandString", func(t *testing.T) {
		rp := &ResolvedProvider{Command: "opencode", Args: []string{"--verbose"}}
		if rp.ACPCommandString() != rp.CommandString() {
			t.Errorf("ACPCommandString() = %q, but CommandString() = %q — should match when no ACP overrides",
				rp.ACPCommandString(), rp.CommandString())
		}
	})
}

func TestDefaultSessionTransportOpenCodeFamilyDefaultsToACP(t *testing.T) {
	tests := []struct {
		name string
		rp   ResolvedProvider
	}{
		{
			name: "direct builtin name",
			rp: ResolvedProvider{
				Name:        "opencode",
				SupportsACP: true,
			},
		},
		{
			name: "builtin ancestor",
			rp: ResolvedProvider{
				Name:            "custom-opencode",
				BuiltinAncestor: "opencode",
				SupportsACP:     true,
			},
		},
		{
			name: "deprecated kind fallback",
			rp: ResolvedProvider{
				Name:        "custom-opencode",
				Kind:        "opencode",
				SupportsACP: true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rp.DefaultSessionTransport(); got != "acp" {
				t.Fatalf("DefaultSessionTransport() = %q, want %q", got, "acp")
			}
		})
	}
}

func TestDefaultSessionTransportSupportsACPDoesNotImplyACPDefault(t *testing.T) {
	rp := &ResolvedProvider{
		Name:        "custom-acp",
		SupportsACP: true,
	}
	if got := rp.DefaultSessionTransport(); got != "" {
		t.Fatalf("DefaultSessionTransport() = %q, want empty default transport", got)
	}
}

func TestProviderSessionCreateTransportUsesExplicitACPOverrides(t *testing.T) {
	tests := []struct {
		name string
		rp   ResolvedProvider
	}{
		{
			name: "explicit acp command",
			rp: ResolvedProvider{
				Name:        "custom-acp",
				SupportsACP: true,
				ACPCommand:  "/bin/custom-acp",
			},
		},
		{
			name: "explicit acp args",
			rp: ResolvedProvider{
				Name:        "custom-acp",
				SupportsACP: true,
				ACPArgs:     []string{"acp"},
			},
		},
		{
			name: "opencode family remains acp",
			rp: ResolvedProvider{
				Name:            "custom-opencode",
				BuiltinAncestor: "opencode",
				SupportsACP:     true,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.rp.ProviderSessionCreateTransport(); got != "acp" {
				t.Fatalf("ProviderSessionCreateTransport() = %q, want %q", got, "acp")
			}
		})
	}
}

func TestProviderSessionCreateTransportBuiltinKiroStaysOnCLIByDefault(t *testing.T) {
	rp := &ResolvedProvider{
		Name:        "kiro",
		Command:     "kiro-cli",
		Args:        []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"},
		SupportsACP: true,
		ACPArgs:     []string{"acp", "--agent", "gascity"},
	}
	if got := rp.ProviderSessionCreateTransport(); got != "" {
		t.Fatalf("ProviderSessionCreateTransport() = %q, want empty default transport", got)
	}
	if got := ResolveSessionCreateTransport("", rp); got != "" {
		t.Fatalf("ResolveSessionCreateTransport(empty) = %q, want empty default transport", got)
	}
	if got := ResolveSessionCreateTransport("acp", rp); got != "acp" {
		t.Fatalf("ResolveSessionCreateTransport(acp) = %q, want acp", got)
	}
	if got := rp.ACPCommandString(); got != "kiro-cli acp --agent gascity" {
		t.Fatalf("ACPCommandString() = %q, want explicit Kiro ACP command", got)
	}
}

func TestProviderSessionCreateTransportBuiltinMimoCodeStaysOnCLIByDefault(t *testing.T) {
	tests := []struct {
		name string
		rp   ResolvedProvider
	}{
		{
			name: "direct builtin name",
			rp: ResolvedProvider{
				Name:        "mimocode",
				Command:     "mimo",
				Args:        []string{"--never-ask"},
				SupportsACP: true,
				ACPArgs:     []string{"acp"},
			},
		},
		{
			name: "builtin ancestor",
			rp: ResolvedProvider{
				Name:            "custom-mimocode",
				BuiltinAncestor: "mimocode",
				Command:         "mimo",
				Args:            []string{"--never-ask"},
				SupportsACP:     true,
				ACPArgs:         []string{"acp"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rp := tt.rp
			if got := rp.ProviderSessionCreateTransport(); got != "" {
				t.Fatalf("ProviderSessionCreateTransport() = %q, want empty default transport", got)
			}
			if got := ResolveSessionCreateTransport("", &rp); got != "" {
				t.Fatalf("ResolveSessionCreateTransport(empty) = %q, want empty default transport", got)
			}
			if got := ResolveSessionCreateTransport("acp", &rp); got != "acp" {
				t.Fatalf("ResolveSessionCreateTransport(acp) = %q, want acp", got)
			}
			if got := rp.CommandString(); got != "mimo --never-ask" {
				t.Fatalf("CommandString() = %q, want headless MiMo CLI command", got)
			}
			if got := rp.ACPCommandString(); got != "mimo acp" {
				t.Fatalf("ACPCommandString() = %q, want explicit MiMo ACP command", got)
			}
		})
	}
}

func TestProviderSessionCreateTransportSupportsACPAloneStaysDefault(t *testing.T) {
	rp := &ResolvedProvider{
		Name:        "custom-acp",
		SupportsACP: true,
	}
	if got := rp.ProviderSessionCreateTransport(); got != "" {
		t.Fatalf("ProviderSessionCreateTransport() = %q, want empty transport", got)
	}
}

func TestResolveSessionCreateTransportPrefersAgentSessionOverride(t *testing.T) {
	got := ResolveSessionCreateTransport("acp", &ResolvedProvider{
		Name:        "custom-acp",
		SupportsACP: true,
	})
	if got != "acp" {
		t.Fatalf("ResolveSessionCreateTransport() = %q, want %q", got, "acp")
	}
}

func TestResolveSessionCreateTransportExplicitTmuxOverridesProviderACPDefault(t *testing.T) {
	got := ResolveSessionCreateTransport("tmux", &ResolvedProvider{
		Name:        "opencode",
		SupportsACP: true,
		ACPArgs:     []string{"acp"},
	})
	if got != "tmux" {
		t.Fatalf("ResolveSessionCreateTransport() = %q, want %q", got, "tmux")
	}
}

func TestResolveSessionCreateTransportFallsBackToProviderCreateTransport(t *testing.T) {
	got := ResolveSessionCreateTransport("", &ResolvedProvider{
		Name:        "custom-acp",
		SupportsACP: true,
		ACPCommand:  "/bin/echo",
	})
	if got != "acp" {
		t.Fatalf("ResolveSessionCreateTransport() = %q, want %q", got, "acp")
	}
}

func TestPathCheckBinary(t *testing.T) {
	tests := []struct {
		name string
		spec ProviderSpec
		want string
	}{
		{
			name: "PathCheck set takes precedence",
			spec: ProviderSpec{PathCheck: "my-binary", Command: "other-binary --flag"},
			want: "my-binary",
		},
		{
			name: "simple Command without spaces",
			spec: ProviderSpec{Command: "my-binary"},
			want: "my-binary",
		},
		{
			name: "Command with arguments returns first token",
			spec: ProviderSpec{Command: "my-binary --agent coder --yolo"},
			want: "my-binary",
		},
		{
			name: "empty Command returns empty string",
			spec: ProviderSpec{Command: ""},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.spec.pathCheckBinary()
			if got != tt.want {
				t.Errorf("pathCheckBinary() = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestCopilotAskUserOption pins the copilot ask_user option: unattended
// sessions launch without the ask_user tool by default, and an agent a human
// attaches to opts back in through option_defaults.
func TestCopilotAskUserOption(t *testing.T) {
	providers := BuiltinProviders()
	for _, tc := range []struct {
		name     string
		defaults map[string]string
		want     string
	}{
		{"default", nil, "copilot --yolo --no-ask-user"},
		{"off", map[string]string{"ask_user": "off"}, "copilot --yolo --no-ask-user"},
		{"on", map[string]string{"ask_user": "on"}, "copilot --yolo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agent := &Agent{Name: "worker", Provider: "copilot", OptionDefaults: tc.defaults}
			resolved, err := ResolveProvider(agent, nil, providers, func(s string) (string, error) { return s, nil })
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if pins := resolved.UnhonoredOptionPins(); len(pins) != 0 {
				t.Fatalf("UnhonoredOptionPins() = %+v, want none", pins)
			}
			launch, err := ProviderTemplateCommand(resolved, "", nil, providers)
			if err != nil {
				t.Fatalf("ProviderTemplateCommand: %v", err)
			}
			if launch != tc.want {
				t.Errorf("launch = %q, want %q", launch, tc.want)
			}
		})
	}
}

// TestProviderSessionCreateTransportBuiltinGolden pins every builtin's
// default transport and template launch command to the values recorded
// before ACPOmittedArgs existed, so the omitted-args transport rule moves
// only city-declared wrappers, never a builtin.
func TestProviderSessionCreateTransportBuiltinGolden(t *testing.T) {
	golden := map[string]struct{ transport, launch string }{
		"amp":         {"", "amp --dangerously-allow-all --no-ide"},
		"antigravity": {"", "agy --dangerously-skip-permissions"},
		"auggie":      {"", "auggie --allow-indexing"},
		"cerebras":    {"acp", "opencode acp --model cerebras/gpt-oss-120b"},
		"claude":      {"", "claude --dangerously-skip-permissions --effort max"},
		"codex":       {"", "codex --dangerously-bypass-approvals-and-sandbox"},
		"copilot":     {"", "copilot --yolo --no-ask-user"},
		"cursor":      {"", "cursor-agent -f --trust"},
		"gemini":      {"", "gemini --approval-mode yolo"},
		"grok":        {"", "grok --permission-mode bypassPermissions --model grok-composer-2.5-fast"},
		"groq":        {"acp", "opencode acp --model groq/openai/gpt-oss-120b"},
		"kimi":        {"acp", "kimi --yolo --no-thinking acp"},
		"kiro":        {"", "kiro-cli chat --no-interactive --agent gascity --trust-all-tools"},
		"mimocode":    {"", "mimo --never-ask"},
		"omp":         {"", "omp --hook .omp/hooks/gc-hook.ts"},
		"opencode":    {"acp", "opencode acp"},
		"pi":          {"", "pi -e .pi/extensions/gc-hooks.js"},
		"zcode":       {"", "zcode-repl"},
	}
	providers := BuiltinProviders()
	if len(providers) != len(golden) {
		t.Fatalf("BuiltinProviders() has %d providers, golden table has %d; record the new builtin's transport and launch", len(providers), len(golden))
	}
	cfg := &City{Providers: providers}
	if err := BuildResolvedProviderCache(cfg); err != nil {
		t.Fatalf("BuildResolvedProviderCache: %v", err)
	}
	for name := range providers {
		want, ok := golden[name]
		if !ok {
			t.Errorf("builtin %q missing from golden table", name)
			continue
		}
		resolved, err := ResolveProvider(&Agent{Name: "worker", Provider: name}, nil, providers, func(s string) (string, error) { return s, nil })
		if err != nil {
			t.Fatalf("ResolveProvider(%q): %v", name, err)
		}
		cached, ok := ResolvedProviderCached(cfg, name)
		if !ok {
			t.Fatalf("ResolvedProviderCached(%q) missing", name)
		}
		for path, rp := range map[string]*ResolvedProvider{"ResolveProvider": resolved, "ResolvedProviderCached": &cached} {
			if len(rp.ACPOmittedArgs) != 0 {
				t.Errorf("%s(%q).ACPOmittedArgs = %q, want empty", path, name, rp.ACPOmittedArgs)
			}
		}
		transport := resolved.ProviderSessionCreateTransport()
		if transport != want.transport {
			t.Errorf("%q: ProviderSessionCreateTransport() = %q, want %q", name, transport, want.transport)
		}
		launch, err := ProviderTemplateCommand(resolved, transport, nil, providers)
		if err != nil {
			t.Fatalf("ProviderTemplateCommand(%q): %v", name, err)
		}
		if launch != want.launch {
			t.Errorf("%q: template launch = %q, want %q", name, launch, want.launch)
		}
	}
}

// LaunchNeedsTerminal is true only for a provider whose resolved default
// launch is an interactive terminal UI, and never for an ACP session: an
// ACP session does not run the CLI launch at all.
func TestLaunchNeedsTerminal(t *testing.T) {
	terminal := &ResolvedProvider{Name: "codex", RequiresTerminal: true}
	headless := &ResolvedProvider{Name: "codex"}
	cases := []struct {
		name      string
		rp        *ResolvedProvider
		transport string
		want      bool
	}{
		{name: "nil provider", rp: nil, transport: "", want: false},
		{name: "nil provider acp", rp: nil, transport: SessionTransportACP, want: false},
		{name: "headless default transport", rp: headless, transport: "", want: false},
		{name: "headless tmux transport", rp: headless, transport: SessionTransportTmux, want: false},
		{name: "terminal default transport", rp: terminal, transport: "", want: true},
		{name: "terminal tmux transport", rp: terminal, transport: SessionTransportTmux, want: true},
		{name: "terminal custom transport", rp: terminal, transport: "carrier-pigeon", want: true},
		{name: "terminal acp transport", rp: terminal, transport: SessionTransportACP, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.rp.LaunchNeedsTerminal(tc.transport); got != tc.want {
				t.Errorf("LaunchNeedsTerminal(%q) = %v, want %v", tc.transport, got, tc.want)
			}
		})
	}
}

// The refusal error matches ErrLaunchNeedsTerminal and names the provider,
// the runtime, and both remedies.
func TestLaunchNeedsTerminalError(t *testing.T) {
	err := LaunchNeedsTerminalError(&ResolvedProvider{Name: "codex"}, "subprocess")
	if !errors.Is(err, ErrLaunchNeedsTerminal) {
		t.Fatalf("LaunchNeedsTerminalError = %v, want ErrLaunchNeedsTerminal", err)
	}
	msg := err.Error()
	for _, want := range []string{`provider "codex"`, `session runtime "subprocess"`, "tmux", `session = "acp"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("refusal %q does not mention %q", msg, want)
		}
	}
}

// requires_terminal is tri-state like supports_acp: nil inherits a
// builtin's declaration through base and legacy name auto-inheritance,
// false clears it for a headless wrapper, and an agent or workspace
// start_command replacing the program clears it, because the flag
// describes the provider's own program.
func TestResolveProviderRequiresTerminal(t *testing.T) {
	base := BasePrefixBuiltin + "codex"
	look := func(string) (string, error) { return "/usr/bin/codex", nil }
	cases := []struct {
		name     string
		provider ProviderSpec
		agent    *Agent
		ws       *Workspace
		want     bool
		wantCmd  string
	}{
		{
			name:     "inherits through base",
			provider: ProviderSpec{Base: &base},
			want:     true,
		},
		{
			name:     "legacy name auto-inheritance",
			provider: ProviderSpec{Command: "codex"},
			want:     true,
		},
		{
			name:     "explicit false clears",
			provider: ProviderSpec{Base: &base, RequiresTerminal: boolPtr(false)},
			want:     false,
		},
		{
			name:     "workspace start_command replaces the program",
			provider: ProviderSpec{Base: &base},
			ws:       &Workspace{Provider: "codex", StartCommand: "codex exec --json"},
			want:     false,
			wantCmd:  "codex exec --json",
		},
		{
			name:     "agent start_command replaces the program",
			provider: ProviderSpec{Base: &base},
			agent:    &Agent{Name: "worker", Provider: "codex", StartCommand: "codex exec"},
			want:     false,
			wantCmd:  "codex exec",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			agent := tc.agent
			if agent == nil {
				agent = &Agent{Name: "worker", Provider: "codex"}
			}
			ws := tc.ws
			if ws == nil {
				ws = &Workspace{Provider: "codex"}
			}
			rp, err := ResolveProvider(agent, ws, map[string]ProviderSpec{"codex": tc.provider}, look)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if rp.RequiresTerminal != tc.want {
				t.Errorf("RequiresTerminal = %v, want %v", rp.RequiresTerminal, tc.want)
			}
			if tc.wantCmd != "" && rp.Command != tc.wantCmd {
				t.Errorf("Command = %q, want %q", rp.Command, tc.wantCmd)
			}
		})
	}
}

// Only builtin codex declares requires_terminal; every other builtin
// claims nothing, so nothing else is refused on the subprocess runtime.
// Each further terminal-UI builtin needs its own declaration and audit.
func TestBuiltinRequiresTerminalOnlyCodex(t *testing.T) {
	providers := BuiltinProviders()
	for name, spec := range providers {
		if want := name == "codex"; derefBool(spec.RequiresTerminal) != want {
			t.Errorf("builtin %q RequiresTerminal = %v, want %v", name, spec.RequiresTerminal, want)
		}
	}
}

// A wrapper provider with base = "builtin:codex" and no override inherits
// the terminal declaration.
func TestResolveProviderWrapperInheritsRequiresTerminal(t *testing.T) {
	base := BasePrefixBuiltin + "codex"
	look := func(string) (string, error) { return "/usr/bin/codex", nil }
	rp, err := ResolveProvider(
		&Agent{Name: "worker", Provider: "codex-wrap"},
		&Workspace{Provider: "codex-wrap"},
		map[string]ProviderSpec{"codex-wrap": {Base: &base}},
		look,
	)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	if !rp.RequiresTerminal {
		t.Fatalf("wrapper ResolvedProvider.RequiresTerminal = false, want true")
	}
}
