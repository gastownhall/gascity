package config

import (
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

func resolvedTemplateArgs(t *testing.T, agent *Agent, providers map[string]ProviderSpec) (*ResolvedProvider, []string) {
	t.Helper()
	resolved, err := ResolveProvider(agent, nil, providers, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	command, err := ProviderTemplateCommand(resolved, "", nil, providers)
	if err != nil {
		t.Fatalf("ProviderTemplateCommand: %v", err)
	}
	return resolved, shellquote.Split(command)
}

func requireLiteralFlagOnce(t *testing.T, argv []string, flag, value string) {
	t.Helper()
	if count := countSequence(argv, []string{flag, value}); count != 1 {
		t.Errorf("launch argv %q contains %s %q %d times, want exactly once", argv, flag, value, count)
	}
	if count := countSequence(argv, []string{flag}); count != 1 {
		t.Errorf("launch argv %q contains %s %d times, want exactly once", argv, flag, count)
	}
}

func TestPiUnlistedModelKeepsLiteralProvider(t *testing.T) {
	for _, shape := range []string{"provider_args", "provider_args_append", "inherited_args", "inherited_args_append", "agent_args"} {
		t.Run(shape, func(t *testing.T) {
			raw := []string{"--provider", "ollama-cloud", "--model", "some-other-model", "--bespoke", "literal value"}
			providers := map[string]ProviderSpec{"pi-local": {Base: basePtr("builtin:pi")}}
			agent := &Agent{Name: "worker", Provider: "pi-local"}
			spec := providers["pi-local"]
			switch shape {
			case "provider_args", "inherited_args":
				spec.Args = slices.Clone(raw)
			case "provider_args_append", "inherited_args_append":
				spec.ArgsAppend = slices.Clone(raw)
			case "agent_args":
				agent.Args = slices.Clone(raw)
			}
			providers["pi-local"] = spec
			if shape == "inherited_args" || shape == "inherited_args_append" {
				providers["pi-child"] = ProviderSpec{Base: basePtr("provider:pi-local")}
				agent.Provider = "pi-child"
			}
			_, argv := resolvedTemplateArgs(t, agent, providers)
			requireLiteralFlagOnce(t, argv, "--provider", "ollama-cloud")
			requireLiteralFlagOnce(t, argv, "--model", "some-other-model")
			requireLiteralFlagOnce(t, argv, "--bespoke", "literal value")
		})
	}
}

func TestPiListedModelStillInfersWholeCuratedChoice(t *testing.T) {
	for _, shape := range []string{"args", "args_append", "agent_args"} {
		t.Run(shape, func(t *testing.T) {
			// An unrelated argument between the groups must not prevent the
			// already-supported full curated choice from being inferred.
			raw := []string{"--provider", "ollama-cloud", "--bespoke", "literal value", "--model", "gpt-oss:20b"}
			spec := ProviderSpec{Base: basePtr("builtin:pi")}
			agent := &Agent{Name: "worker", Provider: "pi-local"}
			switch shape {
			case "args":
				spec.Args = raw
			case "args_append":
				spec.ArgsAppend = raw
			case "agent_args":
				agent.Args = raw
			}
			resolved, argv := resolvedTemplateArgs(t, agent, map[string]ProviderSpec{"pi-local": spec})
			requireLiteralFlagOnce(t, argv, "--provider", "ollama-cloud")
			requireLiteralFlagOnce(t, argv, "--model", "gpt-oss:20b")
			requireLiteralFlagOnce(t, argv, "--bespoke", "literal value")
			if got := resolved.EffectiveDefaults["model"]; got != "ollama-cloud-gpt-oss-20b" {
				t.Errorf("full curated pair inferred %q, want ollama-cloud-gpt-oss-20b", got)
			}
		})
	}
}

func TestPartialCuratedCustomGroupsPreserveUninferredArguments(t *testing.T) {
	for _, open := range []bool{false, true} {
		kind := "closed"
		if open {
			kind = "open"
		}
		t.Run(kind, func(t *testing.T) {
			for _, shape := range []string{"args", "args_append"} {
				t.Run(shape, func(t *testing.T) {
					for _, tc := range []struct {
						name, service, engine string
						alias                 bool
						inferred              bool
					}{
						{name: "unlisted_engine", service: "cloud", engine: "custom"},
						{name: "unlisted_service", service: "private", engine: "stable"},
						{name: "only_service", service: "cloud"},
						{name: "only_bespoke"},
						{name: "full_choice", service: "cloud", engine: "stable", inferred: true},
						{name: "declared_alias", service: "cloud", engine: "stable", alias: true, inferred: true},
					} {
						t.Run(tc.name, func(t *testing.T) {
							option := ProviderOption{
								Key: "engine", Type: "select",
								Choices: []OptionChoice{{
									Value:       "curated",
									FlagArgs:    []string{"--service", "cloud", "--engine", "stable"},
									FlagAliases: [][]string{{"--backend", "cloud", "--engine", "stable"}},
								}},
							}
							if open {
								option.FlagTemplate = []string{"--engine", OptionValuePlaceholder}
							}
							// Custom inheritance chain: no builtin family can account
							// for the preservation contract in these rows.
							base := ProviderSpec{Base: basePtr(""), Command: "custom-cli", Args: []string{"--base-flag"}, OptionsSchema: []ProviderOption{option}}
							spec := ProviderSpec{Base: basePtr("provider:custom-base")}
							raw := []string{"--bespoke", "literal value"}
							if tc.service != "" {
								flag := "--service"
								if tc.alias {
									flag = "--backend"
								}
								raw = append(raw, flag, tc.service)
							}
							if tc.engine != "" {
								raw = append(raw, "--engine", tc.engine)
							}
							if shape == "args" {
								spec.Args = raw
							} else {
								spec.ArgsAppend = raw
							}
							resolved, argv := resolvedTemplateArgs(t, &Agent{Name: "worker", Provider: "custom"}, map[string]ProviderSpec{"custom-base": base, "custom": spec})
							requireLiteralFlagOnce(t, argv, "--bespoke", "literal value")
							if tc.service != "" {
								requireLiteralFlagOnce(t, argv, "--service", tc.service)
							} else if slices.Contains(argv, "--service") {
								t.Errorf("launch invented a service selector: %q", argv)
							}
							if tc.engine != "" {
								requireLiteralFlagOnce(t, argv, "--engine", tc.engine)
							} else if slices.Contains(argv, "--engine") {
								t.Errorf("launch invented an engine selector: %q", argv)
							}
							if slices.Contains(argv, "--backend") {
								t.Errorf("fully matched declared alias was not normalized: %q", argv)
							}
							if got := resolved.EffectiveDefaults["engine"]; tc.inferred && got != "curated" {
								t.Errorf("full group inferred %q, want curated", got)
							} else if !tc.inferred && got == "curated" {
								t.Errorf("partial group incorrectly inferred the curated choice: %q", argv)
							}
						})
					}
				})
			}
		})
	}
}

func TestSelectedChoiceKeepsAnotherChoicesUnemittedGroup(t *testing.T) {
	// The option is selected here, by its plain engine choice, but that
	// choice emits no --service: the curated pair's half must stay literal.
	option := ProviderOption{
		Key: "engine", Type: "select",
		Choices: []OptionChoice{
			{Value: "curated", FlagArgs: []string{"--service", "cloud", "--engine", "stable"}},
			{Value: "plain", FlagArgs: []string{"--engine", "other"}},
		},
	}
	for _, shape := range []string{"args", "args_append"} {
		t.Run(shape, func(t *testing.T) {
			base := ProviderSpec{Base: basePtr(""), Command: "custom-cli", OptionsSchema: []ProviderOption{option}}
			spec := ProviderSpec{Base: basePtr("provider:custom-base")}
			raw := []string{"--service", "cloud", "--engine", "other"}
			if shape == "args" {
				spec.Args = raw
			} else {
				spec.ArgsAppend = raw
			}
			resolved, argv := resolvedTemplateArgs(t, &Agent{Name: "worker", Provider: "custom"}, map[string]ProviderSpec{"custom-base": base, "custom": spec})
			requireLiteralFlagOnce(t, argv, "--service", "cloud")
			requireLiteralFlagOnce(t, argv, "--engine", "other")
			if got := resolved.EffectiveDefaults["engine"]; got != "plain" {
				t.Errorf("engine inferred %q, want plain", got)
			}
		})
	}
}

// codex refuses to start when --ask-for-approval sits beside the bypass flag,
// or when a flag is given twice, so a provider layer's leftover group must not
// reach the launch line when the option defaults repeat or replace it.
func TestCodexSupersededProviderGroupsLeaveTheLaunchLine(t *testing.T) {
	bypass := []string{"--dangerously-bypass-approvals-and-sandbox"}
	suggest := []string{"--ask-for-approval", "on-request", "--sandbox", "read-only"}
	autoEdit := []string{"--sandbox", "workspace-write", "--ask-for-approval", "never"}
	never := []string{"--ask-for-approval", "never"}
	workspaceWrite := []string{"--sandbox", "workspace-write"}
	for _, tc := range []struct {
		name string
		raw  []string
		// The permission_mode option_defaults of the provider and of the agent.
		providerMode, agentMode string
		agentArgs               []string
		want                    []string
	}{
		{name: "default_mode_never", raw: never, want: bypass},
		{name: "default_mode_never_read_only", raw: []string{"--ask-for-approval", "never", "--sandbox", "read-only"}, want: append(slices.Clone(bypass), "--sandbox", "read-only")},
		{name: "default_mode_workspace_write", raw: workspaceWrite, want: bypass},
		{name: "suggest_never", raw: never, providerMode: "suggest", want: suggest},
		{name: "suggest_workspace_write", raw: workspaceWrite, providerMode: "suggest", want: suggest},
		{name: "auto_edit_never", raw: never, providerMode: "auto-edit", want: autoEdit},
		{name: "auto_edit_workspace_write", raw: workspaceWrite, providerMode: "auto-edit", want: autoEdit},
		{name: "agent_default_suggest_never", raw: never, agentMode: "suggest", want: suggest},
		{name: "agent_args_suggest_never", raw: never, agentArgs: []string{"--ask-for-approval", "on-request"}, want: suggest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shapes := []string{"args", "args_append"}
			if tc.agentArgs != nil {
				// Agent args replace the provider's args and keep its args_append.
				shapes = shapes[1:]
			}
			for _, shape := range shapes {
				t.Run(shape, func(t *testing.T) {
					spec := ProviderSpec{Base: basePtr("builtin:codex")}
					raw := append([]string{"--bespoke", "literal value"}, tc.raw...)
					if shape == "args" {
						spec.Args = raw
					} else {
						spec.ArgsAppend = raw
					}
					if tc.providerMode != "" {
						spec.OptionDefaults = map[string]string{"permission_mode": tc.providerMode}
					}
					agent := &Agent{Name: "worker", Provider: "codex-local", Args: tc.agentArgs}
					if tc.agentMode != "" {
						agent.OptionDefaults = map[string]string{"permission_mode": tc.agentMode}
					}
					_, argv := resolvedTemplateArgs(t, agent, map[string]ProviderSpec{"codex-local": spec})
					want := append([]string{"codex", "--bespoke", "literal value"}, tc.want...)
					if !slices.Equal(argv, want) {
						t.Errorf("launch argv = %q, want %q", argv, want)
					}
				})
			}
		})
	}
}

// pi declares --provider beside --model, so a model chosen through option
// defaults does not replace a literal provider.
func TestPiLiteralProviderSurvivesAModelDefault(t *testing.T) {
	for _, model := range []string{"some-other-model", "ollama-cloud-gpt-oss-20b"} {
		t.Run(model, func(t *testing.T) {
			spec := ProviderSpec{
				Base:           basePtr("builtin:pi"),
				ArgsAppend:     []string{"--provider", "ollama-cloud"},
				OptionDefaults: map[string]string{"model": model},
			}
			_, argv := resolvedTemplateArgs(t, &Agent{Name: "worker", Provider: "pi-local"}, map[string]ProviderSpec{"pi-local": spec})
			requireLiteralFlagOnce(t, argv, "--provider", "ollama-cloud")
			if count := countSequence(argv, []string{"--model"}); count != 1 {
				t.Errorf("launch argv %q contains --model %d times, want exactly once", argv, count)
			}
		})
	}
}
