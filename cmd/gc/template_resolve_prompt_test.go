package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/runtime"
)

var testBeaconTime = time.Unix(1_700_000_000, 0)

// TestTemplateParamsToConfigArgModeAppendsPromptAsBareArg verifies that
// when PromptMode is "arg" (the default), the prompt text is shell-quoted
// and placed in PromptSuffix without any flag prefix. The tmux adapter
// then appends this directly to the command: "provider <prompt>".
//
// This is the behavior that caused the OpenCode crash: the prompt text
// (containing beacon + behavioral instructions) was passed as a bare
// positional argument, which OpenCode v1.3+ interprets as a project
// directory path.
func TestTemplateParamsToConfigArgModeAppendsPromptAsBareArg(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode",
		Prompt:  "You are an agent. Do work.",
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "opencode",
			Command:    "opencode",
			PromptMode: "arg",
		},
	}

	cfg := templateParamsToConfig(tp)

	// PromptSuffix should be a shell-quoted string without any flag.
	if cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should not be empty for arg mode with non-empty prompt")
	}
	// Must not start with a flag like --prompt.
	if strings.HasPrefix(cfg.PromptSuffix, "--") {
		t.Errorf("arg mode PromptSuffix should not start with a flag, got %q", cfg.PromptSuffix)
	}
	// The resulting command would be: opencode '<prompt text>'
	// For opencode this is fatal — it treats the arg as a project directory.
	fullCommand := cfg.Command + " " + cfg.PromptSuffix
	if !strings.HasPrefix(fullCommand, "opencode '") {
		t.Errorf("fullCommand = %q, expected opencode followed by quoted prompt", fullCommand)
	}
}

// TestTemplateParamsToConfigFlagModePrependsFlag verifies that when
// PromptMode is "flag", the PromptFlag is stored separately in
// runtime.Config.PromptFlag and PromptSuffix contains only the
// shell-quoted prompt text. The runtime (tmux adapter, ACP) combines
// them: "provider --prompt '<prompt text>'".
func TestTemplateParamsToConfigFlagModePrependsFlag(t *testing.T) {
	tp := TemplateParams{
		Command: "myprovider",
		Prompt:  "You are an agent.",
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "myprovider",
			Command:    "myprovider",
			PromptMode: "flag",
			PromptFlag: "--prompt",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should not be empty for flag mode with non-empty prompt")
	}
	if cfg.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want %q", cfg.PromptFlag, "--prompt")
	}
	// PromptSuffix should be just the quoted text, not the flag.
	if strings.HasPrefix(cfg.PromptSuffix, "--") {
		t.Errorf("flag mode PromptSuffix should not contain the flag prefix, got %q", cfg.PromptSuffix)
	}
	// The runtime reconstructs: myprovider --prompt '<text>'
	fullCommand := cfg.Command + " " + cfg.PromptFlag + " " + cfg.PromptSuffix
	if !strings.Contains(fullCommand, "--prompt '") {
		t.Errorf("fullCommand = %q, expected --prompt followed by quoted text", fullCommand)
	}
}

func TestTemplateParamsToConfigACPUsesProtocolNudgeForStartupPrompt(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode acp",
		Prompt:  "You are an agent.",
		IsACP:   true,
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "opencode",
			Command:    "opencode",
			PromptMode: "flag",
			PromptFlag: "--prompt",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.Command != "opencode acp" {
		t.Fatalf("Command = %q, want ACP server command unchanged", cfg.Command)
	}
	if cfg.PromptSuffix != "" {
		t.Fatalf("PromptSuffix = %q, want empty for ACP startup prompt", cfg.PromptSuffix)
	}
	if cfg.PromptFlag != "" {
		t.Fatalf("PromptFlag = %q, want empty for ACP startup prompt", cfg.PromptFlag)
	}
	if cfg.Nudge != "You are an agent." {
		t.Fatalf("Nudge = %q, want startup prompt delivered over ACP", cfg.Nudge)
	}
	if cfg.Env[startupPromptDeliveredEnv] != "1" {
		t.Fatalf("%s not marked for ACP startup prompt delivery", startupPromptDeliveredEnv)
	}
}

func TestTemplateParamsToConfigACPCombinesStartupPromptWithExistingNudge(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode acp",
		Prompt:  "startup prompt",
		IsACP:   true,
		Hints: agent.StartupHints{
			Nudge: "existing nudge",
		},
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "opencode",
			Command:    "opencode",
			PromptMode: "flag",
			PromptFlag: "--prompt",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix != "" {
		t.Fatalf("PromptSuffix = %q, want empty for ACP startup prompt", cfg.PromptSuffix)
	}
	want := "startup prompt\n\n---\n\nexisting nudge"
	if cfg.Nudge != want {
		t.Fatalf("Nudge = %q, want %q", cfg.Nudge, want)
	}
}

func TestTemplateParamsToConfigFlagModeMissingFlagDoesNotMarkPromptDelivered(t *testing.T) {
	tp := TemplateParams{
		Command: "myprovider",
		Prompt:  "You are an agent.",
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "myprovider",
			Command:    "myprovider",
			PromptMode: "flag",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should preserve the rendered prompt for diagnostics")
	}
	if cfg.PromptFlag != "" {
		t.Fatalf("PromptFlag = %q, want empty when provider metadata has no prompt flag", cfg.PromptFlag)
	}
	if cfg.Env != nil && cfg.Env[startupPromptDeliveredEnv] == "1" {
		t.Fatalf("%s marked despite missing flag delivery metadata", startupPromptDeliveredEnv)
	}
}

// TestTemplateParamsToConfigNoneModeUsesNudge verifies that when PromptMode is
// "none" and hooks are not available, startup instructions are delivered via
// runtime.Config.Nudge instead of PromptSuffix.
func TestTemplateParamsToConfigNoneModeUsesNudge(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode",
		Prompt:  "You are an agent. Do work.",
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "opencode",
			Command:    "opencode",
			PromptMode: "none",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix != "" {
		t.Errorf("PromptSuffix should be empty for none mode, got %q", cfg.PromptSuffix)
	}
	if cfg.Nudge != "You are an agent. Do work." {
		t.Errorf("Nudge = %q, want startup prompt", cfg.Nudge)
	}
}

func TestResolveTemplateControlDispatcherSuppressesStartupPrompt(t *testing.T) {
	cityPath := t.TempDir()
	fakeFS := fsys.NewFake()
	promptPath := filepath.Join(cityPath, "prompts", "control-dispatcher.template.md")
	if err := fakeFS.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
		t.Fatalf("create prompt directory: %v", err)
	}
	if err := fakeFS.WriteFile(promptPath, []byte("startup prompt for {{.AgentName}}"), 0o644); err != nil {
		t.Fatalf("write prompt template: %v", err)
	}
	params := &agentBuildParams{
		fs:              fakeFS,
		cityName:        "maintainer-city",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "maintainer-city"},
		providers:       map[string]config.ProviderSpec{},
		lookPath:        func(string) (string, error) { return "", fmt.Errorf("not found") },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           config.ControlDispatcherAgentName,
		Dir:            "gascity",
		PromptTemplate: "prompts/control-dispatcher.template.md",
		StartCommand:   config.ControlDispatcherStartCommandFor("gascity/" + config.ControlDispatcherAgentName),
		Nudge:          "configured startup nudge",
		ProcessNames:   []string{"gc"},
		Implicit:       true,
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.Prompt != "" {
		t.Fatalf("Prompt = %q, want empty for deterministic control dispatcher", tp.Prompt)
	}
	cfg := templateParamsToConfig(tp)
	if cfg.PromptSuffix != "" {
		t.Fatalf("PromptSuffix = %q, want empty", cfg.PromptSuffix)
	}
	if cfg.Nudge != "" {
		t.Fatalf("Nudge = %q, want empty", cfg.Nudge)
	}
	if cfg.AcceptStartupDialogs == nil || *cfg.AcceptStartupDialogs {
		t.Fatalf("AcceptStartupDialogs = %v, want false", cfg.AcceptStartupDialogs)
	}
	if !reflect.DeepEqual(cfg.ProcessNames, []string{"gc"}) {
		t.Fatalf("ProcessNames = %v, want [gc]", cfg.ProcessNames)
	}
}

func TestResolveTemplateExplicitControlDispatcherKeepsStartupPrompt(t *testing.T) {
	cityPath := t.TempDir()
	fakeFS := fsys.NewFake()
	promptPath := filepath.Join(cityPath, "prompts", "control-dispatcher.template.md")
	if err := fakeFS.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
		t.Fatalf("create prompt directory: %v", err)
	}
	if err := fakeFS.WriteFile(promptPath, []byte("startup prompt for {{.AgentName}}"), 0o644); err != nil {
		t.Fatalf("write prompt template: %v", err)
	}
	params := &agentBuildParams{
		fs:              fakeFS,
		cityName:        "maintainer-city",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "maintainer-city"},
		providers:       map[string]config.ProviderSpec{},
		lookPath:        func(string) (string, error) { return "", fmt.Errorf("not found") },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           config.ControlDispatcherAgentName,
		Dir:            "gascity",
		PromptTemplate: "prompts/control-dispatcher.template.md",
		StartCommand:   "custom-control-dispatcher --serve",
		Nudge:          "configured startup nudge",
		ProcessNames:   []string{"custom-control-dispatcher"},
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "startup prompt for "+agent.QualifiedName()) {
		t.Fatalf("Prompt = %q, want rendered startup prompt for explicit agent", tp.Prompt)
	}
	cfg := templateParamsToConfig(tp)
	if cfg.PromptSuffix != "" {
		t.Fatalf("PromptSuffix = %q, want prompt delivered by nudge for start_command prompt_mode=none", cfg.PromptSuffix)
	}
	if !strings.Contains(cfg.Nudge, "startup prompt for "+agent.QualifiedName()) {
		t.Fatalf("Nudge = %q, want startup prompt for explicit agent", cfg.Nudge)
	}
	if !strings.Contains(cfg.Nudge, "configured startup nudge") {
		t.Fatalf("Nudge = %q, want configured nudge preserved", cfg.Nudge)
	}
	if cfg.AcceptStartupDialogs != nil {
		t.Fatalf("AcceptStartupDialogs = %v, want no deterministic suppression override", cfg.AcceptStartupDialogs)
	}
	if !reflect.DeepEqual(cfg.ProcessNames, []string{"custom-control-dispatcher"}) {
		t.Fatalf("ProcessNames = %v, want [custom-control-dispatcher]", cfg.ProcessNames)
	}
}

func TestTemplateParamsToConfigNoneModeWithHooksStillUsesStartupNudge(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode",
		Prompt:  "You are an agent. Do work.",
		Hints: agent.StartupHints{
			Nudge: "existing nudge",
		},
		HookEnabled: true,
		ResolvedProvider: &config.ResolvedProvider{
			Name:          "opencode",
			Command:       "opencode",
			PromptMode:    "none",
			SupportsHooks: true,
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix != "" {
		t.Errorf("PromptSuffix should be empty for none mode, got %q", cfg.PromptSuffix)
	}
	want := "You are an agent. Do work.\n\n---\n\nexisting nudge"
	if cfg.Nudge != want {
		t.Errorf("Nudge = %q, want %q", cfg.Nudge, want)
	}
}

func TestTemplateParamsToConfigHookEnabledProviderStillUsesLaunchPrompt(t *testing.T) {
	tests := []struct {
		name       string
		promptMode string
		promptFlag string
	}{
		{name: "arg mode", promptMode: "arg"},
		{name: "flag mode", promptMode: "flag", promptFlag: "--prompt"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tp := TemplateParams{
				Command: "claude",
				Prompt:  "startup prompt",
				Hints: agent.StartupHints{
					Nudge: "existing nudge",
				},
				HookEnabled: true,
				ResolvedProvider: &config.ResolvedProvider{
					Name:          "claude",
					Command:       "claude",
					PromptMode:    tt.promptMode,
					PromptFlag:    tt.promptFlag,
					SupportsHooks: true,
				},
			}

			cfg := templateParamsToConfig(tp)

			if cfg.PromptSuffix == "" {
				t.Fatalf("PromptSuffix should still carry the startup prompt when hooks are enabled")
			}
			if tt.promptMode == "flag" {
				if cfg.PromptFlag != "--prompt" {
					t.Fatalf("PromptFlag = %q, want %q", cfg.PromptFlag, "--prompt")
				}
			} else if cfg.PromptFlag != "" {
				t.Fatalf("PromptFlag should be empty for arg mode, got %q", cfg.PromptFlag)
			}
			if cfg.Nudge != "existing nudge" {
				t.Fatalf("Nudge = %q, want existing nudge only", cfg.Nudge)
			}
		})
	}
}

func TestTemplateParamsToConfigNoneModePreservesExistingNudge(t *testing.T) {
	tp := TemplateParams{
		Command: "opencode",
		Prompt:  "startup prompt",
		Hints: agent.StartupHints{
			Nudge: "existing nudge",
		},
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "opencode",
			Command:    "opencode",
			PromptMode: "none",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix != "" {
		t.Errorf("PromptSuffix should be empty for none mode, got %q", cfg.PromptSuffix)
	}
	want := "startup prompt\n\n---\n\nexisting nudge"
	if cfg.Nudge != want {
		t.Errorf("Nudge = %q, want %q", cfg.Nudge, want)
	}
}

// TestTemplateParamsToConfigFlagModeEmptyPrompt verifies that when
// PromptMode is "flag" but the prompt is empty, no PromptSuffix is set.
func TestTemplateParamsToConfigFlagModeEmptyPrompt(t *testing.T) {
	tp := TemplateParams{
		Command: "myprovider",
		Prompt:  "",
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "myprovider",
			Command:    "myprovider",
			PromptMode: "flag",
			PromptFlag: "--prompt",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptSuffix != "" {
		t.Errorf("PromptSuffix should be empty when prompt is empty, got %q", cfg.PromptSuffix)
	}
}

// TestTemplateParamsToConfigFlagModeNoFlagInSuffix verifies that flag
// mode stores the flag in PromptFlag, not in PromptSuffix. This is
// critical: the tmux adapter's file-expansion path needs them separate
// to reconstruct the command correctly for long prompts.
func TestTemplateParamsToConfigFlagModeNoFlagInSuffix(t *testing.T) {
	longPrompt := strings.Repeat("x", 2000) // Exceeds maxInlinePromptLen

	tp := TemplateParams{
		Command: "myprovider",
		Prompt:  longPrompt,
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "myprovider",
			Command:    "myprovider",
			PromptMode: "flag",
			PromptFlag: "--prompt",
		},
	}

	cfg := templateParamsToConfig(tp)

	if cfg.PromptFlag != "--prompt" {
		t.Errorf("PromptFlag = %q, want %q", cfg.PromptFlag, "--prompt")
	}
	// PromptSuffix must contain only the quoted prompt, not the flag.
	if strings.Contains(cfg.PromptSuffix, "--prompt") {
		t.Errorf("PromptSuffix should not contain the flag, got %q (truncated)", cfg.PromptSuffix[:80])
	}
	if cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should not be empty")
	}
}

// TestTemplateParamsToConfigNilResolvedProvider verifies that
// templateParamsToConfig doesn't panic when ResolvedProvider is nil.
func TestTemplateParamsToConfigNilResolvedProvider(t *testing.T) {
	tp := TemplateParams{
		Command:          "echo",
		Prompt:           "hello",
		ResolvedProvider: nil,
	}

	cfg := templateParamsToConfig(tp)

	// Should fall back to bare arg mode (no flag prefix).
	if cfg.PromptSuffix == "" {
		t.Fatal("PromptSuffix should not be empty")
	}
	if strings.HasPrefix(cfg.PromptSuffix, "--") {
		t.Errorf("nil ResolvedProvider should not add flag prefix, got %q", cfg.PromptSuffix)
	}
}

func TestResolveTemplateCarriesOneShotLifecycleToRuntimeConfig(t *testing.T) {
	cityPath := t.TempDir()
	params := &agentBuildParams{
		fs:         fsys.NewFake(),
		cityName:   "bright-lights",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Name: "bright-lights"},
		beaconTime: testBeaconTime,
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{
		Name:         "scripted",
		StartCommand: "env GC_LOG_LEVEL=debug custom-once --work",
		Lifecycle:    config.AgentLifecycleOneShot,
		Nudge:        "Check your hook for work.",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if got, want := tp.Hints.Lifecycle, runtime.LifecycleOneShot; got != want {
		t.Fatalf("TemplateParams.Hints.Lifecycle = %q, want %q", got, want)
	}
	if got, want := templateParamsToConfig(tp).Lifecycle, runtime.LifecycleOneShot; got != want {
		t.Fatalf("runtime config Lifecycle = %q, want %q", got, want)
	}
}

func TestResolveTemplateCarriesMouseModeToRuntimeConfig(t *testing.T) {
	cityPath := t.TempDir()
	params := &agentBuildParams{
		fs:         fsys.NewFake(),
		cityName:   "bright-lights",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Name: "bright-lights"},
		beaconTime: testBeaconTime,
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{
		Name:         "operator",
		StartCommand: "claude",
		MouseMode:    "on",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !tp.Hints.MouseOn {
		t.Fatal("TemplateParams.Hints.MouseOn = false, want true")
	}
	if !templateParamsToConfig(tp).MouseOn {
		t.Fatal("runtime config MouseOn = false, want true")
	}
}

// TestResolveTemplateHeadlessAgentStaysMouseOff is the ga-c4w guard for
// acceptance #2/#4: the new interactive mouse-on default (sessionCreateHints
// in internal/api) must NOT bleed into the headless agent path. An agent with
// no mouse_mode resolves MouseOn=false, so the runtime runs
// disableMouseAndActivity and the session stays mouse-off — controller-poll
// safety. This path derives MouseOn from cfgAgent.MouseModeOn(), independent
// of sessionCreateHints, and is unchanged by this bead.
func TestResolveTemplateHeadlessAgentStaysMouseOff(t *testing.T) {
	cityPath := t.TempDir()
	params := &agentBuildParams{
		fs:         fsys.NewFake(),
		cityName:   "bright-lights",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Name: "bright-lights"},
		beaconTime: testBeaconTime,
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{
		Name:         "pool-worker",
		StartCommand: "claude",
		// no MouseMode set → headless default (mouse-off)
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.Hints.MouseOn {
		t.Fatal("TemplateParams.Hints.MouseOn = true, want false (headless agent must stay mouse-off)")
	}
	if templateParamsToConfig(tp).MouseOn {
		t.Fatal("runtime config MouseOn = true, want false (headless agent must stay mouse-off)")
	}
}

// TestTemplateParamsToConfigInteractiveSessionEnablesMouse locks ga-c4w finding
// #1 for the MANAGED `gc session new` deferred-start path: the reconciler starts
// a session_origin=manual bead through templateParamsToConfig (see
// buildPreparedStartWithWorkDirResolver). A manual session must resolve
// MouseOn=true even when the agent config sets no mouse_mode, while ephemeral
// pool agents stay MouseOn=false (controller-poll safety). This is the seam the
// original API-only fix missed: MouseOn for `gc session new` never flowed through
// internal/api sessionCreateHints.
//
// Scope is deliberately session_origin=manual only. MouseOn is a core-fingerprint
// field (locked by runtime.TestConfigFingerprintIncludesMouseOn), so auto-flipping
// it for long-lived config-declared/named sessions would change their drift hash
// and force a one-time reconciler restart; named sessions follow their resolved
// Hints.MouseOn (mouse_mode) instead.
func TestTemplateParamsToConfigInteractiveSessionEnablesMouse(t *testing.T) {
	// Managed-deferred `gc session new` → session_origin=manual → ManualSession.
	manual := TemplateParams{ManualSession: true}
	if !templateParamsToConfig(manual).MouseOn {
		t.Error("templateParamsToConfig(manual).MouseOn = false, want true (gc session new managed-deferred, ga-c4w)")
	}
	// Ephemeral pool agent has no interactive marker → stays mouse-off (poll-safe).
	pool := TemplateParams{}
	if templateParamsToConfig(pool).MouseOn {
		t.Error("templateParamsToConfig(pool).MouseOn = true, want false (pool agent must stay mouse-off, ga-c4w)")
	}
	// Named/config sessions are intentionally out of scope: they must not gain a
	// MouseOn drift from this default (they follow mouse_mode via Hints.MouseOn).
	named := TemplateParams{ConfiguredNamedIdentity: "operator"}
	if templateParamsToConfig(named).MouseOn {
		t.Error("templateParamsToConfig(named).MouseOn = true, want false (named out of scope to avoid fingerprint drift, ga-c4w)")
	}
}

func TestResolveTemplateFlagModeRetainsPromptForStartupDelivery(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/pool-worker.md"] = []byte("pool prompt body")

	params := &agentBuildParams{
		fs:              fs,
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "opencode"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "opencode",
		PromptTemplate: "prompts/pool-worker.md",
		Provider:       "opencode",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.Prompt == "" {
		t.Fatal("Prompt should be preserved for flag-mode providers so it can be delivered at startup")
	}
	if tp.ResolvedProvider == nil || tp.ResolvedProvider.PromptMode != "flag" || tp.ResolvedProvider.PromptFlag != "--prompt" {
		t.Fatalf("ResolvedProvider prompt delivery = %#v, want flag --prompt", tp.ResolvedProvider)
	}
	if !strings.Contains(tp.Prompt, "pool prompt body") {
		t.Fatalf("Prompt missing rendered template body: %q", tp.Prompt)
	}
	if !strings.Contains(tp.Prompt, "[bright-lights] opencode") {
		t.Fatalf("Prompt missing beacon: %q", tp.Prompt)
	}
}

func TestResolveTemplateExplicitTmuxUsesProviderCommandForOpenCode(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/pool-worker.md"] = []byte("pool prompt body")

	params := &agentBuildParams{
		fs:        fs,
		cityName:  "bright-lights",
		cityPath:  cityPath,
		workspace: &config.Workspace{Name: "bright-lights", Provider: "gemini"},
		providers: map[string]config.ProviderSpec{
			"gemini": {
				Base:        stringPtr("builtin:opencode"),
				Command:     "opencode",
				PathCheck:   "opencode",
				Args:        []string{"--model", "google/gemini-3.1-pro-preview"},
				PromptMode:  "flag",
				PromptFlag:  "--prompt",
				SupportsACP: boolPtr(true),
				ACPArgs:     []string{"acp"},
			},
		},
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "gemini",
		PromptTemplate: "prompts/pool-worker.md",
		Provider:       "gemini",
		Session:        "tmux",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.IsACP {
		t.Fatal("IsACP = true, want false for explicit tmux transport")
	}
	want := "opencode --model google/gemini-3.1-pro-preview"
	if tp.Command != want {
		t.Fatalf("Command = %q, want %q", tp.Command, want)
	}
}

func TestResolveTemplateRejectsUnknownSessionTransport(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/pool-worker.md"] = []byte("pool prompt body")

	params := &agentBuildParams{
		fs:              fs,
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "opencode"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "opencode",
		PromptTemplate: "prompts/pool-worker.md",
		Provider:       "opencode",
		Session:        "stdio",
	}

	_, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err == nil || !strings.Contains(err.Error(), "unknown session transport") {
		t.Fatalf("resolveTemplate() error = %v, want unknown session transport", err)
	}
}

func TestResolveTemplateHookEnabledOpencodeOmitsPrimeInstruction(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/mayor.md"] = []byte("mayor prompt body")

	params := &agentBuildParams{
		fs:              fs,
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "opencode", InstallAgentHooks: []string{"opencode"}},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "mayor",
		PromptTemplate: "prompts/mayor.md",
		Provider:       "opencode",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !tp.HookEnabled {
		t.Fatal("HookEnabled = false, want true")
	}
	if !strings.Contains(tp.Prompt, "mayor prompt body") {
		t.Fatalf("Prompt missing rendered template body: %q", tp.Prompt)
	}
	if strings.Contains(tp.Prompt, "Run `gc prime`") {
		t.Fatalf("hook-enabled prompt should omit manual gc prime instruction: %q", tp.Prompt)
	}
}

// A non-hook agent whose rendered prompt is inlined below the beacon already
// holds the exact bytes `gc prime` would return, so instructing it to run
// `gc prime` costs a turn and duplicates its context. codex is the fixture:
// its SessionStart hook is not staged as hook-enabled by default (unlike
// opencode, whose overlay plugin makes the agent hook-enabled regardless of
// install_agent_hooks).
func TestResolveTemplateInlinedPromptOmitsPrimeInstruction(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/mayor.md"] = []byte("mayor prompt body")

	params := &agentBuildParams{
		fs:              fs,
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "codex"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/codex", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "mayor",
		PromptTemplate: "prompts/mayor.md",
		Provider:       "codex",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.HookEnabled {
		t.Fatal("HookEnabled = true, want false for this fixture")
	}
	if !strings.Contains(tp.Prompt, "mayor prompt body") {
		t.Fatalf("Prompt missing rendered template body: %q", tp.Prompt)
	}
	if strings.Contains(tp.Prompt, "Run `gc prime`") {
		t.Fatalf("prompt inlined below the beacon should omit the gc prime instruction: %q", tp.Prompt)
	}
}

// The instruction is still the only way a non-hook agent gets its context when
// the beacon ships alone, so that path must keep it. An opencode agent on the
// CLI transport is hook-enabled by default (its overlay plugin supplies the
// prime output to every generation), so the same beacon-only shape omits the
// instruction there — running `gc prime` would only duplicate what the plugin
// injects. ACP never loads the CLI plugin and prompt delivery just forwards
// the beacon, so ACP sessions (opencode's default transport, or an explicit
// session = "acp") must keep the instruction regardless of hook status.
func TestResolveTemplateBeaconOnlyKeepsPrimeInstruction(t *testing.T) {
	for _, tc := range []struct {
		name            string
		provider        string
		session         string
		wantHooks       bool
		wantACP         bool
		wantInstruction bool
	}{
		{name: "codex tmux", provider: "codex", session: config.SessionTransportTmux, wantHooks: false, wantInstruction: true},
		{name: "opencode tmux", provider: "opencode", session: config.SessionTransportTmux, wantHooks: true, wantInstruction: false},
		{name: "opencode default transport is acp", provider: "opencode", session: "", wantHooks: true, wantACP: true, wantInstruction: true},
		{name: "opencode explicit acp", provider: "opencode", session: config.SessionTransportACP, wantHooks: true, wantACP: true, wantInstruction: true},
		{name: "mimocode acp", provider: "mimocode", session: config.SessionTransportACP, wantHooks: true, wantACP: true, wantInstruction: true},
		{name: "mimocode default transport is cli", provider: "mimocode", session: "", wantHooks: true, wantInstruction: false},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			fs := fsys.NewFake()

			params := &agentBuildParams{
				fs:              fs,
				cityName:        "bright-lights",
				cityPath:        cityPath,
				workspace:       &config.Workspace{Name: "bright-lights", Provider: tc.provider},
				providers:       config.BuiltinProviders(),
				lookPath:        func(name string) (string, error) { return "/usr/bin/" + name, nil },
				beaconTime:      testBeaconTime,
				sessionTemplate: "",
				beadNames:       make(map[string]string),
				stderr:          io.Discard,
			}
			agent := &config.Agent{
				Name:     "mayor",
				Provider: tc.provider,
				Session:  tc.session,
			}

			tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("resolveTemplate: %v", err)
			}
			if tp.HookEnabled != tc.wantHooks {
				t.Fatalf("HookEnabled = %v, want %v", tp.HookEnabled, tc.wantHooks)
			}
			if tp.IsACP != tc.wantACP {
				t.Fatalf("IsACP = %v, want %v", tp.IsACP, tc.wantACP)
			}
			if got := strings.Contains(tp.Prompt, "Run `"+runtime.GCCommandName+" prime`"); got != tc.wantInstruction {
				t.Fatalf("beacon-only prompt instruction present = %v, want %v: %q", got, tc.wantInstruction, tp.Prompt)
			}
		})
	}
}

// TestResolveTemplateImplicitAgentStartsWithSelectedWorkerPrompt pins the launch
// half of startupPromptTemplate: an implicit provider agent carries no
// prompt_template, yet its session starts with the core pack's builtin worker
// prompt below the beacon, graph-worker by default and pool-worker with
// formula_v2 = false, for a hook provider and a hook-less one alike. An
// explicit prompt-less agent keeps the bare beacon, and a launch with no city
// bound renders nothing.
func TestResolveTemplateImplicitAgentStartsWithSelectedWorkerPrompt(t *testing.T) {
	const cityTOML = implicitProviderCityTOML + `
[providers.opencode]
base = "builtin:opencode"
`
	for _, tt := range []struct {
		name        string
		formulaV2   bool
		wantHeading string
	}{
		{name: "formula_v2 default", formulaV2: true, wantHeading: "# Graph Worker"},
		{name: "formula_v2 false", formulaV2: false, wantHeading: "# Pool Worker"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cityDir := writePrimeCity(t, cityTOML, map[string]string{})
			writeBuiltinImportsFixture(t, cityDir, "core")
			cfg, err := loadCityConfig(cityDir, io.Discard)
			if err != nil {
				t.Fatalf("loadCityConfig: %v", err)
			}
			cfg.Daemon.FormulaV2 = &tt.formulaV2
			cfg.Agents = append(cfg.Agents, config.Agent{Name: "plain", Provider: "claude"})
			bp := newAgentBuildParams("gastown", cityDir, cfg, runtime.NewFake(), testBeaconTime, nil, io.Discard)

			for _, template := range []string{"claude", "opencode"} {
				agent := findAgentByTemplate(cfg, template)
				if agent == nil || !agent.Implicit || agent.PromptTemplate != "" {
					t.Fatalf("implicit %s agent = %+v, want an implicit agent that carries no prompt_template", template, agent)
				}
				tp, err := resolveTemplate(bp, agent, agent.QualifiedName(), nil)
				if err != nil {
					t.Fatalf("resolveTemplate(%s): %v", template, err)
				}
				if !strings.Contains(tp.Prompt, "gastown") || !strings.Contains(tp.Prompt, tt.wantHeading) {
					t.Errorf("%s: prompt lacks the beacon or %q: %q", template, tt.wantHeading, tp.Prompt)
				}
				if strings.Contains(tp.Prompt, "Run `gc prime`") {
					t.Errorf("%s: a prompt inlined below the beacon must omit the gc prime instruction: %q", template, tp.Prompt)
				}
			}

			plain := findAgentByTemplate(cfg, "plain")
			tp, err := resolveTemplate(bp, plain, plain.QualifiedName(), nil)
			if err != nil {
				t.Fatalf("resolveTemplate(plain): %v", err)
			}
			if strings.Contains(tp.Prompt, "# Graph Worker") || strings.Contains(tp.Prompt, "# Pool Worker") {
				t.Errorf("an explicit prompt-less agent must keep the bare beacon, got %q", tp.Prompt)
			}
		})
	}

	t.Run("no city bound", func(t *testing.T) {
		params := &agentBuildParams{
			fs:         fsys.NewFake(),
			cityName:   "bright-lights",
			cityPath:   t.TempDir(),
			workspace:  &config.Workspace{Name: "bright-lights", Provider: "opencode"},
			providers:  config.BuiltinProviders(),
			lookPath:   func(string) (string, error) { return "/usr/bin/opencode", nil },
			beaconTime: testBeaconTime,
			beadNames:  make(map[string]string),
			stderr:     io.Discard,
		}
		agent := &config.Agent{Name: "opencode", Provider: "opencode", Implicit: true}
		tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
		if err != nil {
			t.Fatalf("resolveTemplate: %v", err)
		}
		if !strings.Contains(tp.Prompt, "Run `gc prime`") || strings.Contains(tp.Prompt, "# Graph Worker") || strings.Contains(tp.Prompt, "# Pool Worker") {
			t.Errorf("an implicit agent with no city bound must get the bare beacon: %q", tp.Prompt)
		}
	})
}

func TestResolveTemplateKeepsConcreteProviderForOverlays(t *testing.T) {
	cityPath := t.TempDir()
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/worker.md"] = []byte("worker prompt body")

	base := "builtin:claude"
	providers := config.BuiltinProviders()
	providers["kiro"] = config.ProviderSpec{
		Base:             &base,
		Command:          "kiro-cli",
		Args:             []string{"chat", "--no-interactive", "--agent", "gascity", "--trust-all-tools"},
		PromptMode:       "arg",
		ReadyDelayMs:     5000,
		ProcessNames:     []string{"kiro-cli", "kiro", "node"},
		InstructionsFile: "AGENTS.md",
	}
	params := &agentBuildParams{
		fs:              fs,
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights"},
		providers:       providers,
		lookPath:        func(string) (string, error) { return "/usr/bin/kiro-cli", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "worker",
		PromptTemplate: "prompts/worker.md",
		Provider:       "kiro",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if got, want := tp.Hints.ProviderName, "claude"; got != want {
		t.Fatalf("ProviderName = %q, want launch family %q", got, want)
	}
	if got, want := tp.Hints.ProviderOverlayName, "kiro"; got != want {
		t.Fatalf("ProviderOverlayName = %q, want concrete provider %q", got, want)
	}

	cfg := templateParamsToConfig(tp)
	if got, want := cfg.ProviderName, "claude"; got != want {
		t.Fatalf("runtime ProviderName = %q, want launch family %q", got, want)
	}
	if got, want := cfg.ProviderOverlayName, "kiro"; got != want {
		t.Fatalf("runtime ProviderOverlayName = %q, want concrete provider %q", got, want)
	}
}

func TestResolveTemplateExpandsPromptCommandTemplates(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "demo-city")
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/worker.template.md"] = []byte("Work={{ .WorkQuery }}\nAssigned={{ .AssignedReadyQuery }}\nSling={{ .SlingQuery }}")

	params := &agentBuildParams{
		fs:              fs,
		cityName:        "",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Provider: "opencode"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		rigs:            []config.Rig{{Name: "demo", Path: filepath.Join(cityPath, "repos", "demo")}},
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "worker",
		Dir:            "demo",
		PromptTemplate: "prompts/worker.template.md",
		Provider:       "opencode",
		WorkQuery:      "echo {{.CityName}} {{.Rig}} {{.AgentBase}}",
		SlingQuery:     "dispatch {} --route={{.Rig}}/{{.AgentBase}} --city={{.CityName}}",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "Work=echo demo-city demo worker") {
		t.Fatalf("Prompt missing expanded WorkQuery: %q", tp.Prompt)
	}
	if !strings.Contains(tp.Prompt, "Assigned=echo demo-city demo worker") {
		t.Fatalf("Prompt missing expanded AssignedReadyQuery: %q", tp.Prompt)
	}
	if strings.Contains(tp.Prompt, "gc.routed_to") {
		t.Fatalf("Prompt assigned-ready query should not include routed pool demand: %q", tp.Prompt)
	}
	if !strings.Contains(tp.Prompt, "Sling=dispatch {} --route=demo/worker --city=demo-city") {
		t.Fatalf("Prompt missing expanded SlingQuery: %q", tp.Prompt)
	}
}

func TestResolveTemplateAssignedReadyQueryUsesBD105Compatibility(t *testing.T) {
	cityPath := filepath.Join(t.TempDir(), "demo-city")
	fs := fsys.NewFake()
	fs.Files[cityPath+"/prompts/worker.template.md"] = []byte("Assigned={{ .AssignedReadyQuery }}")

	params := &agentBuildParams{
		city:            &config.City{Beads: config.BeadsConfig{BDCompatibility: config.BeadsBDCompatibility105}},
		fs:              fs,
		cityName:        "",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Provider: "opencode"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/opencode", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "worker",
		PromptTemplate: "prompts/worker.template.md",
		Provider:       "opencode",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, `bd ready --include-ephemeral --assignee="$id" --exclude-label "hold:mayor" --exclude-label "hold:external" --json --limit=1`) {
		t.Fatalf("Prompt missing bd-1.0.5 assigned ready query: %q", tp.Prompt)
	}
}

func TestResolveTemplateClaudeProjectsCityDotClaudeSettingsIntoRuntimeFile(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "prompts", "mayor.md"), []byte("mayor prompt body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, ".claude", "settings.json"), []byte(`{"custom": true}`), 0o644); err != nil {
		t.Fatal(err)
	}

	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "claude"},
		providers:       config.BuiltinProviders(),
		lookPath:        func(string) (string, error) { return "/usr/bin/claude", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "mayor",
		PromptTemplate: "prompts/mayor.md",
		Provider:       "claude",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Command, `.gc/settings.json`) {
		t.Fatalf("command missing Claude settings path: %q", tp.Command)
	}
	runtimePath := filepath.Join(cityPath, ".gc", "settings.json")
	data, err := os.ReadFile(runtimePath)
	if err != nil {
		t.Fatalf("resolveTemplate did not materialize %s: %v", runtimePath, err)
	}
	rendered := string(data)
	if !strings.Contains(rendered, `"custom": true`) {
		t.Fatalf("runtime settings missing city .claude override:\n%s", rendered)
	}
	if !strings.Contains(rendered, "SessionStart") {
		t.Fatalf("runtime settings lost default Claude hooks:\n%s", rendered)
	}
}

func TestResolveTemplateWrappedClaudeProjectsSettings(t *testing.T) {
	cityPath := t.TempDir()
	if err := os.MkdirAll(filepath.Join(cityPath, "prompts"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "prompts", "mayor.md"), []byte("mayor prompt body"), 0o644); err != nil {
		t.Fatal(err)
	}
	base := "builtin:claude"
	providers := config.BuiltinProviders()
	providers["claude-max"] = config.ProviderSpec{Base: &base}
	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "bright-lights",
		cityPath:        cityPath,
		workspace:       &config.Workspace{Name: "bright-lights", Provider: "claude-max"},
		providers:       providers,
		lookPath:        func(string) (string, error) { return "/usr/bin/claude", nil },
		beaconTime:      testBeaconTime,
		sessionTemplate: "",
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}
	agent := &config.Agent{
		Name:           "mayor",
		PromptTemplate: "prompts/mayor.md",
		Provider:       "claude-max",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	wantSettings := fmt.Sprintf("--settings %q", filepath.Join(cityPath, ".gc", "settings.json"))
	if !strings.Contains(tp.Command, wantSettings) {
		t.Fatalf("wrapped Claude command missing settings:\n  got:  %s\n  want: ...%s...", tp.Command, wantSettings)
	}
	if _, err := os.Stat(filepath.Join(cityPath, ".gc", "settings.json")); err != nil {
		t.Fatalf("resolveTemplate did not materialize wrapped Claude settings: %v", err)
	}
}

func TestResolveTemplateCityAppendFragmentsApplyToImportedPackAgent(t *testing.T) {
	cityPath := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(cityPath, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	write("city.toml", `
[workspace]
name = "test"
includes = ["packs/imported"]

[providers.claude]
base = "builtin:claude"

[agent_defaults]
append_fragments = ["city-footer"]
`)
	write("packs/imported/pack.toml", `
[pack]
name = "imported"
schema = 2

[[agent]]
name = "mayor"
provider = "claude"
scope = "city"
prompt_template = "agents/mayor/prompt.template.md"
`)
	write("packs/imported/agents/mayor/prompt.template.md", "Hello")
	write("packs/imported/agents/mayor/template-fragments/city-footer.template.md", `{{ define "city-footer" }}City Footer{{ end }}`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	var agentCfg config.Agent
	found := false
	for _, a := range cfg.Agents {
		if !a.Implicit && a.Name == "mayor" {
			agentCfg = a
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected explicit imported mayor agent, got %v", cfg.Agents)
	}
	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "test",
		cityPath:        cityPath,
		workspace:       &cfg.Workspace,
		providers:       cfg.Providers,
		lookPath:        func(string) (string, error) { return "/usr/bin/claude", nil },
		beaconTime:      testBeaconTime,
		packDirs:        cfg.PackDirs,
		globalFragments: cfg.Workspace.GlobalFragments,
		appendFragments: mergeFragmentLists(cfg.AgentDefaults.AppendFragments, cfg.AgentsDefaults.AppendFragments),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}

	tp, err := resolveTemplate(params, &agentCfg, agentCfg.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "City Footer") {
		t.Fatalf("prompt missing city append fragment: %q", tp.Prompt)
	}
}

func TestResolveTemplateScopesRigPackFragmentsByCurrentRig(t *testing.T) {
	cityPath := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(cityPath, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	write("agents/alpha-worker/prompt.template.md", `{{ template "work-query" . }}`)
	write("agents/bravo-worker/prompt.template.md", `{{ template "work-query" . }}`)
	write("packs/alpha/template-fragments/work-query.template.md", `{{ define "work-query" }}alpha-work-query{{ end }}`)
	write("packs/bravo/template-fragments/work-query.template.md", `{{ define "work-query" }}bravo-work-query{{ end }}`)

	cfg := &config.City{
		Workspace: config.Workspace{Provider: "stub"},
		Providers: map[string]config.ProviderSpec{
			"stub": {Command: "/bin/echo"},
		},
		Rigs: []config.Rig{
			{Name: "alpha", Path: "rigs/alpha"},
			{Name: "bravo", Path: "rigs/bravo"},
		},
		RigPackDirs: map[string][]string{
			"alpha": {filepath.Join(cityPath, "packs", "alpha")},
			"bravo": {filepath.Join(cityPath, "packs", "bravo")},
		},
	}
	alphaAgent := config.Agent{
		Name:           "worker",
		Dir:            "alpha",
		Provider:       "stub",
		PromptTemplate: "agents/alpha-worker/prompt.template.md",
	}
	bravoAgent := config.Agent{
		Name:           "worker",
		Dir:            "bravo",
		Provider:       "stub",
		PromptTemplate: "agents/bravo-worker/prompt.template.md",
	}

	params := newAgentBuildParams("test", cityPath, cfg, nil, testBeaconTime, nil, io.Discard)
	alpha, err := resolveTemplate(params, &alphaAgent, alphaAgent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate(alpha): %v", err)
	}
	if !strings.Contains(alpha.Prompt, "alpha-work-query") || strings.Contains(alpha.Prompt, "bravo-work-query") {
		t.Fatalf("alpha prompt used wrong rig fragment: %q", alpha.Prompt)
	}

	bravo, err := resolveTemplate(params, &bravoAgent, bravoAgent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate(bravo): %v", err)
	}
	if !strings.Contains(bravo.Prompt, "bravo-work-query") || strings.Contains(bravo.Prompt, "alpha-work-query") {
		t.Fatalf("bravo prompt used wrong rig fragment: %q", bravo.Prompt)
	}
}

func TestResolveTemplateConventionAgentAppendFragments(t *testing.T) {
	cityPath := t.TempDir()
	write := func(rel, data string) {
		path := filepath.Join(cityPath, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s): %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("WriteFile(%s): %v", path, err)
		}
	}

	write("city.toml", `
	[workspace]
	name = "test"
	provider = "claude"
	includes = ["packs/imported"]

	[providers.claude]
	base = "builtin:claude"
	`)
	write("packs/imported/pack.toml", `
	[pack]
	name = "imported"
	schema = 2
	`)
	write("packs/imported/agents/mayor/agent.toml", `
	scope = "city"
	append_fragments = ["discord-v0"]
	`)
	write("packs/imported/agents/mayor/prompt.template.md", "Hello")
	write("packs/imported/agents/mayor/template-fragments/discord-v0.template.md", `{{ define "discord-v0" }}Discord Ready{{ end }}`)

	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	var agentCfg config.Agent
	found := false
	for _, a := range cfg.Agents {
		if !a.Implicit && a.Name == "mayor" {
			agentCfg = a
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected explicit imported mayor agent, got %v", cfg.Agents)
	}
	params := &agentBuildParams{
		fs:              fsys.OSFS{},
		cityName:        "test",
		cityPath:        cityPath,
		workspace:       &cfg.Workspace,
		providers:       cfg.Providers,
		lookPath:        func(string) (string, error) { return "/usr/bin/claude", nil },
		beaconTime:      testBeaconTime,
		packDirs:        cfg.PackDirs,
		globalFragments: cfg.Workspace.GlobalFragments,
		appendFragments: mergeFragmentLists(cfg.AgentDefaults.AppendFragments, cfg.AgentsDefaults.AppendFragments),
		beadNames:       make(map[string]string),
		stderr:          io.Discard,
	}

	tp, err := resolveTemplate(params, &agentCfg, agentCfg.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "Discord Ready") {
		t.Fatalf("prompt missing per-agent append fragment: %q", tp.Prompt)
	}
}

// installRecordingGitForTemplate puts a fake git first on PATH that logs every
// invocation and answers `git symbolic-ref` with refs/remotes/origin/<head>.
func installRecordingGitForTemplate(t *testing.T, originHead string) string {
	t.Helper()
	binDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "git-calls.log")
	script := "#!/bin/sh\n" +
		"printf '%s\\n' \"$*\" >> \"$GC_TEST_GIT_LOG\"\n" +
		"if [ \"$1\" = symbolic-ref ]; then echo refs/remotes/origin/" + originHead + "; fi\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write fake git: %v", err)
	}
	t.Setenv("GC_TEST_GIT_LOG", logPath)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return logPath
}

func readTemplateGitCalls(t *testing.T, logPath string) string {
	t.Helper()
	data, err := os.ReadFile(logPath)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatalf("read fake git log: %v", err)
	}
	return string(data)
}

// An agent without a prompt_template renders no prompt, so nothing consumes
// PromptContext.DefaultBranch; with no template MCP servers either, resolving
// its start template must not fork git to probe the default branch.
func TestResolveTemplatePromptlessAgentSkipsDefaultBranchProbe(t *testing.T) {
	cityPath := t.TempDir()
	gitLog := installRecordingGitForTemplate(t, "trunk")
	params := &agentBuildParams{
		fs:         fsys.NewFake(),
		cityName:   "bright-lights",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Name: "bright-lights"},
		beaconTime: testBeaconTime,
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{Name: "scripted", StartCommand: "true", WorkDir: cityPath}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if tp.Command != "true" {
		t.Fatalf("Command = %q, want true", tp.Command)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("prompt-less template resolution probed git:\n%s", calls)
	}
}

func TestResolveTemplatePromptTemplateStillRendersProbedDefaultBranch(t *testing.T) {
	cityPath := t.TempDir()
	gitLog := installRecordingGitForTemplate(t, "trunk")
	fakeFS := fsys.NewFake()
	promptPath := filepath.Join(cityPath, "prompts", "worker.template.md")
	if err := fakeFS.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
		t.Fatalf("create prompt directory: %v", err)
	}
	if err := fakeFS.WriteFile(promptPath, []byte("land on {{.DefaultBranch}}"), 0o644); err != nil {
		t.Fatalf("write prompt template: %v", err)
	}
	params := &agentBuildParams{
		fs:         fakeFS,
		cityName:   "bright-lights",
		cityPath:   cityPath,
		workspace:  &config.Workspace{Name: "bright-lights"},
		beaconTime: testBeaconTime,
		beadNames:  make(map[string]string),
		stderr:     io.Discard,
	}
	agent := &config.Agent{
		Name:           "worker",
		StartCommand:   "true",
		WorkDir:        cityPath,
		PromptTemplate: "prompts/worker.template.md",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "land on trunk") {
		t.Fatalf("Prompt = %q, want probed default branch rendered", tp.Prompt)
	}
	if calls := readTemplateGitCalls(t, gitLog); !strings.Contains(calls, "symbolic-ref") {
		t.Fatalf("git calls = %q, want a default-branch probe for the prompt template", calls)
	}
}

// installBlockingGitForTemplate puts a fake git first on PATH that execs
// sleep, standing in for a git that never answers (a wedged filesystem or an
// unresponsive remote helper). It keeps no call log: the probe deadline kills
// it, possibly before a first write, so a test counts spawns with
// answerLaterProbes instead.
func installBlockingGitForTemplate(t *testing.T) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("shell-script fake git is not portable to windows")
	}
	binDir := t.TempDir()
	script := "#!/bin/sh\nexec sleep 60\n"
	if err := os.WriteFile(filepath.Join(binDir, "git"), []byte(script), 0o755); err != nil {
		t.Fatalf("write blocking fake git: %v", err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// newProbeTestParams returns build params with a fresh probe latch, a tiny
// probe deadline, and a captured stderr.
func newProbeTestParams(t *testing.T) (*agentBuildParams, *bytes.Buffer) {
	t.Helper()
	var stderr bytes.Buffer
	return &agentBuildParams{
		cityName:         "bright-lights",
		cityPath:         t.TempDir(),
		stderr:           &stderr,
		gitLatch:         &gitProbeLatch{},
		gitProbeDeadline: 100 * time.Millisecond,
	}, &stderr
}

func countLines(s string) int {
	return strings.Count(s, "\n")
}

// answerLaterProbes swaps in a fake git that answers "develop" at once and
// lifts bp's deadline to the default, returning the new fake's call log. A
// test that tripped the latch with the blocking fake then proves whether a
// later call spawns git from this log, which a slow process start cannot
// empty.
func answerLaterProbes(t *testing.T, bp *agentBuildParams) string {
	t.Helper()
	gitLog := installRecordingGitForTemplate(t, "develop")
	bp.gitProbeDeadline = 0
	return gitLog
}

func TestBuildParamsDefaultBranchRecordedRigValueSkipsGit(t *testing.T) {
	gitLog := installRecordingGitForTemplate(t, "trunk")
	bp, _ := newProbeTestParams(t)
	bp.rigs = []config.Rig{{Name: "api", DefaultBranch: "release"}}

	if got := bp.defaultBranch("api", t.TempDir()); got != "release" {
		t.Fatalf("defaultBranch = %q, want the recorded rig value", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("recorded rig value probed git:\n%s", calls)
	}
}

func TestBuildParamsDefaultBranchEmptyDirIsMainWithoutGit(t *testing.T) {
	gitLog := installRecordingGitForTemplate(t, "trunk")
	bp, _ := newProbeTestParams(t)

	if got := bp.defaultBranch("", ""); got != "main" {
		t.Fatalf("defaultBranch(empty dir) = %q, want main", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("empty dir probed git:\n%s", calls)
	}
}

func TestBuildParamsDefaultBranchProbesGitWhenNothingRecorded(t *testing.T) {
	installRecordingGitForTemplate(t, "develop")
	bp, _ := newProbeTestParams(t)
	// The fake answers at once; the default deadline keeps a slow process
	// start from reading as a missed probe.
	bp.gitProbeDeadline = 0

	if got := bp.defaultBranch("", t.TempDir()); got != "develop" {
		t.Fatalf("defaultBranch = %q, want the probed branch", got)
	}
}

// A probe that misses its deadline renders an EMPTY branch, never a made-up
// "main", and the first miss latches the whole build: the second agent, in a
// different directory, spawns no git and logs no second line.
func TestBuildParamsDefaultBranchMissedDeadlineLatchesBuild(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp, stderr := newProbeTestParams(t)

	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("first defaultBranch = %q, want empty on a missed deadline", got)
	}
	if !bp.gitLatch.tripped() {
		t.Fatal("latch not tripped by a missed deadline")
	}
	gitLog := answerLaterProbes(t, bp)
	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("second defaultBranch = %q, want empty while latched", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("latched build probed git for the second dir:\n%s", calls)
	}
	if n := strings.Count(stderr.String(), "\n"); n != 1 {
		t.Fatalf("stderr lines = %d, want exactly 1:\n%s", n, stderr.String())
	}
	if !strings.Contains(stderr.String(), "default-branch probe") {
		t.Fatalf("stderr = %q, want it to name the default-branch probe", stderr.String())
	}
}

// The latch lives on one build's params: a fresh params value probes again.
func TestBuildParamsDefaultBranchFreshParamsProbeAgain(t *testing.T) {
	installBlockingGitForTemplate(t)
	first, _ := newProbeTestParams(t)
	second, _ := newProbeTestParams(t)

	first.defaultBranch("", t.TempDir())
	if !first.gitLatch.tripped() {
		t.Fatal("latch not tripped by a missed deadline")
	}
	gitLog := answerLaterProbes(t, second)
	if got := second.defaultBranch("", t.TempDir()); got != "develop" {
		t.Fatalf("fresh params defaultBranch = %q, want the probed branch", got)
	}
	if n := countLines(readTemplateGitCalls(t, gitLog)); n != 1 {
		t.Fatalf("git invocations = %d, want 1 for the fresh build", n)
	}
}

// Params built as a literal carry no latch (allocator_plan.go); each call then
// pays its own deadline and nothing panics.
func TestBuildParamsDefaultBranchNilLatchPaysEachDeadline(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp, _ := newProbeTestParams(t)
	bp.gitLatch = nil

	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("first defaultBranch = %q, want empty on a missed deadline", got)
	}
	gitLog := answerLaterProbes(t, bp)
	if got := bp.defaultBranch("", t.TempDir()); got != "develop" {
		t.Fatalf("second defaultBranch = %q, want the probed branch (no latch, no sharing)", got)
	}
	if n := countLines(readTemplateGitCalls(t, gitLog)); n != 1 {
		t.Fatalf("git invocations = %d, want 1 for the second call", n)
	}
}

// Build params are copied by value (build_desired_state.go, allocator_index.go);
// the latch must be shared across the copies.
func TestBuildParamsDefaultBranchCopySharesLatch(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp, _ := newProbeTestParams(t)
	cp := *bp

	bp.defaultBranch("", t.TempDir())
	if !bp.gitLatch.tripped() {
		t.Fatal("latch not tripped by a missed deadline")
	}
	gitLog := answerLaterProbes(t, &cp)
	if got := cp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("copy defaultBranch = %q, want empty while the original is latched", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("copy probed git although the original is latched:\n%s", calls)
	}
}

func TestBuildParamsGitProbeTimeout(t *testing.T) {
	var nilBP *agentBuildParams
	if got := nilBP.gitProbeTimeout(); got != defaultGitProbeTimeout {
		t.Fatalf("nil params timeout = %v, want %v", got, defaultGitProbeTimeout)
	}
	if got := (&agentBuildParams{}).gitProbeTimeout(); got != defaultGitProbeTimeout {
		t.Fatalf("zero params timeout = %v, want %v", got, defaultGitProbeTimeout)
	}
	if got := (&agentBuildParams{gitProbeDeadline: time.Second}).gitProbeTimeout(); got != time.Second {
		t.Fatalf("explicit timeout = %v, want 1s", got)
	}
	if defaultGitProbeTimeout != 10*time.Second {
		t.Fatalf("defaultGitProbeTimeout = %v, want 10s", defaultGitProbeTimeout)
	}
}

func TestGitProbeLatchTripsOnce(t *testing.T) {
	var nilLatch *gitProbeLatch
	if nilLatch.tripped() {
		t.Fatal("nil latch reports tripped")
	}
	if nilLatch.trip(fmt.Errorf("x")) {
		t.Fatal("nil latch reports a first trip")
	}
	l := &gitProbeLatch{}
	if l.tripped() {
		t.Fatal("zero latch reports tripped")
	}
	if !l.trip(fmt.Errorf("first")) {
		t.Fatal("first trip not reported as first")
	}
	if l.trip(fmt.Errorf("second")) {
		t.Fatal("second trip reported as first")
	}
	if !l.tripped() {
		t.Fatal("latch not tripped after trip")
	}
}

// newAgentBuildParams is the production constructor: it must wire the probe
// latch, and the latch must survive the by-value copies the build makes. Built
// through the constructor, not a literal, so a constructor that forgets the
// latch fails here.
func TestNewAgentBuildParamsWiresTheProbeLatch(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp := newAgentBuildParams("bright-lights", t.TempDir(), &config.City{}, nil, testBeaconTime, nil, io.Discard)
	if bp.gitLatch == nil {
		t.Fatal("newAgentBuildParams left gitLatch nil: the build would pay one deadline per agent")
	}
	bp.gitProbeDeadline = 100 * time.Millisecond
	cp := *bp

	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("first defaultBranch = %q, want empty on a missed deadline", got)
	}
	gitLog := answerLaterProbes(t, &cp)
	if got := cp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("copy defaultBranch = %q, want empty while latched", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("copy probed git although the constructor's latch is tripped:\n%s", calls)
	}
}

// A tripped latch skips only the git probe. The rig's recorded value and the
// unset-dir "main" are answers that need no git, so they must still be given
// after the latch trips, with no new spawn.
func TestBuildParamsDefaultBranchTrippedLatchKeepsRecordedAndEmptyDirAnswers(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp, _ := newProbeTestParams(t)
	bp.rigs = []config.Rig{{Name: "api", DefaultBranch: "release"}}

	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("tripping defaultBranch = %q, want empty", got)
	}
	if !bp.gitLatch.tripped() {
		t.Fatal("latch not tripped by a missed deadline")
	}
	gitLog := answerLaterProbes(t, bp)
	if got := bp.defaultBranch("api", t.TempDir()); got != "release" {
		t.Fatalf("recorded rig value after trip = %q, want release", got)
	}
	if got := bp.defaultBranch("", ""); got != "main" {
		t.Fatalf("empty dir after trip = %q, want main", got)
	}
	if calls := readTemplateGitCalls(t, gitLog); calls != "" {
		t.Fatalf("answers after the trip probed git:\n%s", calls)
	}
}

// Build params can carry no stderr writer; the first latch trip must still
// return empty rather than panic on the warning.
func TestBuildParamsDefaultBranchMissedDeadlineWithNilStderrDoesNotPanic(t *testing.T) {
	installBlockingGitForTemplate(t)
	bp, _ := newProbeTestParams(t)
	bp.stderr = nil

	if got := bp.defaultBranch("", t.TempDir()); got != "" {
		t.Fatalf("defaultBranch = %q, want empty on a missed deadline", got)
	}
	if !bp.gitLatch.tripped() {
		t.Fatal("latch not tripped by a missed deadline")
	}
}

// The loop-level contract: a prompt-template agent whose git never answers
// still resolves, with an empty DefaultBranch and no error.
func TestResolveTemplateBlockedGitRendersEmptyDefaultBranch(t *testing.T) {
	cityPath := t.TempDir()
	installBlockingGitForTemplate(t)
	fakeFS := fsys.NewFake()
	promptPath := filepath.Join(cityPath, "prompts", "worker.template.md")
	if err := fakeFS.MkdirAll(filepath.Dir(promptPath), 0o755); err != nil {
		t.Fatalf("create prompt directory: %v", err)
	}
	if err := fakeFS.WriteFile(promptPath, []byte("land on [{{.DefaultBranch}}]"), 0o644); err != nil {
		t.Fatalf("write prompt template: %v", err)
	}
	params := &agentBuildParams{
		fs:               fakeFS,
		cityName:         "bright-lights",
		cityPath:         cityPath,
		workspace:        &config.Workspace{Name: "bright-lights"},
		beaconTime:       testBeaconTime,
		beadNames:        make(map[string]string),
		stderr:           io.Discard,
		gitLatch:         &gitProbeLatch{},
		gitProbeDeadline: 100 * time.Millisecond,
	}
	agent := &config.Agent{
		Name:           "worker",
		StartCommand:   "true",
		WorkDir:        cityPath,
		PromptTemplate: "prompts/worker.template.md",
	}

	tp, err := resolveTemplate(params, agent, agent.QualifiedName(), nil)
	if err != nil {
		t.Fatalf("resolveTemplate: %v", err)
	}
	if !strings.Contains(tp.Prompt, "land on []") {
		t.Fatalf("Prompt = %q, want an empty DefaultBranch", tp.Prompt)
	}
}
