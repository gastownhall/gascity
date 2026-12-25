package config

import (
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

func configuredDefaultProvider(t *testing.T, family string, spec ProviderSpec, agent Agent) *ResolvedProvider {
	t.Helper()
	spec.Base = basePtr("builtin:" + family)
	if spec.ResumeCommand == "" {
		spec.ResumeCommand = family + " --resume {{.SessionKey}}"
		if family == "codex" {
			spec.ResumeCommand = "codex resume {{.SessionKey}}"
		}
	}
	agent.Name, agent.Provider = "worker", "p"
	rp, err := ResolveProvider(&agent, nil, map[string]ProviderSpec{"p": spec}, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	return rp
}

func configuredDefaultStartCommands(t *testing.T, rp *ResolvedProvider, transport string, picks map[string]string) map[string]string {
	t.Helper()
	template, err := ProviderTemplateCommand(rp, transport, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	launch, err := BuildProviderLaunchCommand("", rp, picks, transport)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := rp.ApplyOptions(template, transport == SessionTransportACP, picks)
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]string{"launch": launch.Command, "ApplyOptions": applied}
	if len(picks) == 0 {
		commands["template"] = template
	}
	return commands
}

// Rule A: the template and launch share the existing precedence for plain
// command words, regardless of where the default was configured.
func TestConfiguredDefaultPlainCommandParity(t *testing.T) {
	for _, tc := range []struct {
		name, family, command, key, value string
		agentDefault, builtinDefault      bool
		transport                         string
		kept                              []string
	}{
		{name: "agent_listed", family: "codex", command: "codex --model gpt-5.5", key: "model", value: "gpt-5.6-sol", agentDefault: true},
		{name: "provider_listed", family: "codex", command: "codex --model aaa", key: "model", value: "gpt-5.5"},
		{name: "provider_unlisted", family: "codex", command: "codex --model aaa", key: "model", value: "gpt-unlisted-1"},
		{name: "agent_unlisted", family: "codex", command: "codex --model gpt-5.5", key: "model", value: "gpt-unlisted-1", agentDefault: true},
		{name: "equal_values", family: "codex", command: "codex --model gpt-5.5", key: "model", value: "gpt-5.5"},
		{name: "existing_listed_alias", family: "codex", command: "codex -m gpt-5.5", key: "model", value: "o3"},
		{name: "and_chain", family: "codex", command: `cd "$SRC path" && codex --model aaa`, key: "model", value: "gpt-5.5", kept: []string{`cd "$SRC path" && codex`}},
		{name: "program_end_of_options", family: "codex", command: "codex --model aaa -- extra", key: "model", value: "gpt-5.5", kept: []string{"-- extra"}},
		{name: "launcher_separator", family: "codex", command: "aimux run codex -- --model aaa", key: "model", value: "gpt-5.5", kept: []string{"aimux run codex --"}},
		{name: "acp_command", family: "codex", command: "codex --model aaa", key: "model", value: "gpt-5.5", transport: SessionTransportACP},
		{name: "claude_model", family: "claude", command: "claude --model old-model", key: "model", value: "claude-unlisted-model"},
		{name: "claude_effort", family: "claude", command: "claude --effort low", key: "effort", value: "high", agentDefault: true},
		{name: "claude_builtin_effort_precedence", family: "claude", command: "claude --effort low", key: "effort", value: "max", builtinDefault: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ProviderSpec{Command: tc.command}
			var agent Agent
			if !tc.builtinDefault {
				if tc.agentDefault {
					agent.OptionDefaults = map[string]string{tc.key: tc.value}
				} else {
					spec.OptionDefaults = map[string]string{tc.key: tc.value}
				}
			}
			if tc.transport == SessionTransportACP {
				supported := true
				spec.Command, spec.ACPCommand, spec.SupportsACP = tc.family, tc.command, &supported
			}
			rp := configuredDefaultProvider(t, tc.family, spec, agent)
			commands := configuredDefaultStartCommands(t, rp, tc.transport, nil)
			if commands["template"] != commands["launch"] {
				t.Errorf("template = %q, launch = %q; configured defaults must compose identically", commands["template"], commands["launch"])
			}
			for path, command := range commands {
				args := shellquote.Split(command)
				flag := "--" + tc.key
				selectors := countSequence(args, []string{flag})
				if tc.key == "model" {
					selectors += countSequence(args, []string{"-m"})
				}
				if selectors != 1 || countSequence(args, []string{flag, tc.value}) != 1 {
					t.Errorf("%s = %q, want exactly one %s %s", path, command, flag, tc.value)
				}
				for _, kept := range tc.kept {
					if !strings.Contains(command, kept) {
						t.Errorf("%s changed unrelated command bytes %q: %q", path, kept, command)
					}
				}
			}
		})
	}
}

func TestConfiguredDefaultByteIdentityControls(t *testing.T) {
	for _, tc := range []struct {
		name, command string
		defaultModel  bool
		startCommand  bool
		module        bool
	}{
		{name: "literal_without_default", command: `codex   --model aaa --cd '~/some path'`},
		{name: "default_without_literal", command: `codex   --cd '~/some path'`, defaultModel: true},
		{name: "quoted_shell_script", command: `sh -c 'codex --model aaa'`, defaultModel: true},
		{name: "start_command", command: "codex --model aaa", defaultModel: true, startCommand: true},
		{name: "plain_python_module", command: "python3 -m wrapper_mod", defaultModel: true, module: true},
		{name: "redirected_python_module", command: "python3 -m wrapper_mod 2>>w.log", defaultModel: true, module: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ProviderSpec{Command: tc.command}
			var agent Agent
			if tc.defaultModel {
				agent.OptionDefaults = map[string]string{"model": "gpt-5.5"}
			}
			if tc.startCommand {
				agent.StartCommand, spec.Command = tc.command, "codex"
			}
			rp := configuredDefaultProvider(t, "codex", spec, agent)
			for path, command := range configuredDefaultStartCommands(t, rp, "", nil) {
				if !strings.HasPrefix(command, tc.command) {
					t.Errorf("%s changed original command bytes: %q, want prefix %q", path, command, tc.command)
				}
				if tc.startCommand && command != tc.command {
					t.Errorf("%s appended flags to start_command: %q", path, command)
				}
				if tc.defaultModel && !tc.startCommand && countSequence(shellquote.Split(command), []string{"--model", "gpt-5.5"}) != 1 {
					t.Errorf("%s lost the uncolliding default: %q", path, command)
				}
				if tc.module && countSequence(shellquote.Split(command), []string{"-m", "wrapper_mod"}) != 1 {
					t.Errorf("%s changed a Python module invocation: %q", path, command)
				}
			}
		})
	}
}

// Rule B leaves opaque bytes alone and holds back defaults only. Its lexical
// false-positive boundary is explicit; no shell execution is inferred here.
func TestConfiguredDefaultOpaqueLiteralHoldback(t *testing.T) {
	for _, tc := range []struct {
		name, family, command, key, value string
		literal                           []string
		agentDefault, builtinDefault      bool
	}{
		{name: "provider_model", family: "codex", command: "codex --model aaa 2>>w.log", key: "model", value: "gpt-5.5", literal: []string{"--model", "aaa"}},
		{name: "agent_model", family: "codex", command: "codex --model aaa 2>>w.log", key: "model", value: "gpt-unlisted-1", literal: []string{"--model", "aaa"}, agentDefault: true},
		{name: "listed_alias", family: "codex", command: "codex -m gpt-5.5 2>>w.log", key: "model", value: "o3", literal: []string{"-m", "gpt-5.5"}},
		{name: "config_key_shape", family: "codex", command: "codex -c model_reasoning_effort=future-tier 2>>w.log", key: "effort", value: "high", literal: []string{"-c", "model_reasoning_effort=future-tier"}},
		{name: "claude_written_effort", family: "claude", command: "claude --effort low 2>>w.log", key: "effort", value: "high", literal: []string{"--effort", "low"}, agentDefault: true},
		{name: "claude_builtin_effort_is_silent", family: "claude", command: "claude --effort low 2>>w.log", key: "effort", value: "max", literal: []string{"--effort", "low"}, builtinDefault: true},
		{name: "known_lexical_pipeline_limit", family: "codex", command: "other --model aaa | codex", key: "model", value: "gpt-5.5", literal: []string{"--model", "aaa"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := ProviderSpec{Command: tc.command}
			var agent Agent
			if !tc.builtinDefault {
				if tc.agentDefault {
					agent.OptionDefaults = map[string]string{tc.key: tc.value}
				} else {
					spec.OptionDefaults = map[string]string{tc.key: tc.value}
				}
			}
			rp := configuredDefaultProvider(t, tc.family, spec, agent)
			opt := findOption(rp.OptionsSchema, tc.key)
			if opt == nil {
				t.Fatalf("no %s option", tc.key)
			}
			defaultFlags, ok := OptionFlagArgs(*opt, tc.value)
			if !ok || len(defaultFlags) == 0 {
				t.Fatalf("fixture default %s=%s is not renderable", tc.key, tc.value)
			}
			for path, command := range configuredDefaultStartCommands(t, rp, "", nil) {
				args := shellquote.Split(command)
				if !strings.HasPrefix(command, tc.command) || countSequence(args, tc.literal) != 1 || countSequence(args, defaultFlags) != 0 {
					t.Errorf("%s = %q, want original bytes/literal once and no held-back default %q", path, command, defaultFlags)
				}
			}
			pins := rp.UnhonoredOptionPins()
			if tc.builtinDefault {
				if len(pins) != 0 {
					t.Errorf("built-in default suppression must be silent: %+v", pins)
				}
				return
			}
			if len(pins) != 1 || pins[0].Key != tc.key || pins[0].Value != tc.value {
				t.Fatalf("warnings = %+v, want held-back written %s=%s", pins, tc.key, tc.value)
			}
			warning := FormatUnhonoredOptionPin("worker", "p", pins[0])
			for _, word := range []string{tc.key, tc.value, "command"} {
				if !strings.Contains(warning, word) {
					t.Errorf("warning %q lacks %q", warning, word)
				}
			}
			if !strings.Contains(warning, "already") && !strings.Contains(warning, "literal") {
				t.Errorf("warning must explain the existing literal: %q", warning)
			}
		})
	}
}

func TestConfiguredDefaultOpaqueRecomposition(t *testing.T) {
	const line = "codex --model aaa 2>>w.log"
	const resumeLine = "codex resume {{.SessionKey}} --model aaa 2>>w.log"
	rp := configuredDefaultProvider(t, "codex", ProviderSpec{Command: line, ResumeCommand: resumeLine, OptionDefaults: map[string]string{"model": "gpt-5.5"}}, Agent{})
	options := map[string]string{"effort": "high"}
	commands := configuredDefaultStartCommands(t, rp, "", options)
	resume, err := BuildProviderResumeCommand(rp, options)
	if err != nil {
		t.Fatal(err)
	}
	commands["resume_under_effort_pick"] = resume
	for path, command := range commands {
		t.Run(path, func(t *testing.T) {
			args := shellquote.Split(command)
			if countSequence(args, []string{"--model", "aaa"}) != 1 || countSequence(args, []string{"--model"}) != 1 || countSequence(args, []string{codexBypassFlag}) != 1 || countSequence(args, []string{"-c", "model_reasoning_effort=high"}) != 1 {
				t.Errorf("%s = %q, want literal model, bypass and picked effort once each", path, command)
			}
			original := line
			if path == "resume_under_effort_pick" {
				original = resumeLine
			}
			if !strings.HasPrefix(command, original) {
				t.Errorf("%s rewrote opaque text: %q", path, command)
			}
		})
	}
	// No-pick resume completion keeps the configured literal without duplication.
	t.Run("configured_no_pick_resume_control", func(t *testing.T) {
		noPick, err := BuildProviderResumeCommand(rp, nil)
		if err != nil || countSequence(shellquote.Split(noPick), []string{"--model"}) != 1 || !strings.HasPrefix(noPick, resumeLine) {
			t.Errorf("configured no-pick resume = %q, %v, want its existing literal", noPick, err)
		}
	})
}

// Explicit picks remain appended to an opaque literal under the accepted
// ruling. This characterizes the separate architecture residual; it is not a
// claim that the resulting duplicate selection is accepted by a provider CLI.
func TestConfiguredDefaultKnownOpaqueExplicitPickResidual(t *testing.T) {
	rp := configuredDefaultProvider(t, "codex", ProviderSpec{Command: "codex --model aaa 2>>w.log", ResumeCommand: "codex resume {{.SessionKey}} --model aaa 2>>w.log", OptionDefaults: map[string]string{"model": "gpt-5.5"}}, Agent{})
	options := map[string]string{"model": "o3"}
	commands := configuredDefaultStartCommands(t, rp, "", options)
	resume, err := BuildProviderResumeCommand(rp, options)
	if err != nil {
		t.Fatal(err)
	}
	commands["resume"] = resume
	for path, command := range commands {
		args := shellquote.Split(command)
		if countSequence(args, []string{"--model"}) != 2 || countSequence(args, []string{"--model", "aaa"}) != 1 || countSequence(args, []string{"--model", "o3"}) != 1 || countSequence(args, []string{"--model", "gpt-5.5"}) != 0 {
			t.Errorf("%s changed the known explicit-pick residual: %q", path, command)
		}
	}
}

func TestConfiguredDefaultEmptyPickAndPermissionControls(t *testing.T) {
	t.Run("empty_model_pick_clears_plain_literal_and_default", func(t *testing.T) {
		rp := configuredDefaultProvider(t, "codex", ProviderSpec{Command: "codex --model aaa", OptionDefaults: map[string]string{"model": "gpt-5.5"}}, Agent{})
		for path, command := range configuredDefaultStartCommands(t, rp, "", map[string]string{"model": ""}) {
			if countSequence(shellquote.Split(command), []string{"--model"}) != 0 {
				t.Errorf("%s retained a model after the Default pick: %q", path, command)
			}
		}
	})
	t.Run("permission_restriction_and_bespoke_args_survive", func(t *testing.T) {
		rp := configuredDefaultProvider(t, "codex", ProviderSpec{Command: `codex --model aaa --cd '~/space dir'`, ArgsAppend: []string{"--sandbox", "read-only", "--bespoke", "kept"}, OptionDefaults: map[string]string{"model": "gpt-5.5"}}, Agent{})
		for path, command := range configuredDefaultStartCommands(t, rp, "", nil) {
			args := shellquote.Split(command)
			if countSequence(args, []string{"--sandbox", "read-only"}) != 1 || countSequence(args, []string{"--bespoke", "kept"}) != 1 || strings.Contains(command, codexBypassFlag) || !strings.Contains(command, `--cd '~/space dir'`) {
				t.Errorf("%s changed unrelated words or permission policy: %q", path, command)
			}
		}
	})
}
