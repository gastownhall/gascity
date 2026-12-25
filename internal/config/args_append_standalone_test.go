package config

import (
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

const (
	standaloneAppendValue = "two words $HOME; &| 'quoted'"
	standaloneAppendText  = `--bespoke 'two words $HOME; &| '\''quoted'\'''`
)

func standaloneAppendProviders(spec ProviderSpec, inherited bool) map[string]ProviderSpec {
	spec.Base = basePtr("")
	if !inherited {
		return map[string]ProviderSpec{"target": spec}
	}
	root := ProviderSpec{Base: basePtr(""), Command: spec.Command, Args: []string{"--root", "keep"}, OptionsSchema: spec.OptionsSchema}
	spec.Base = basePtr("provider:root")
	spec.Command = ""
	spec.OptionsSchema = nil
	return map[string]ProviderSpec{"root": root, "target": spec}
}

func TestStandaloneArgsAppendComposition(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		family := "standalone"
		if inherited {
			family = "inherited"
		}
		for _, open := range []bool{false, true} {
			schemaName := "closed"
			defaultMode := "strict"
			schema := []ProviderOption{{Key: "mode", Type: "select", Default: defaultMode, Choices: []OptionChoice{
				{Value: "strict", FlagArgs: []string{"--mode", "strict"}},
				{Value: "gentle", FlagArgs: []string{"--mode", "gentle"}},
			}}}
			if open {
				schemaName = "open"
				defaultMode = "external-mode"
				schema[0].Default = defaultMode
				schema[0].FlagTemplate = []string{"--mode", OptionValuePlaceholder}
			}
			for _, providerArgs := range []struct {
				name string
				args []string
			}{
				{name: "nil"}, {name: "empty", args: []string{}}, {name: "replace", args: []string{"--base", "provider"}},
			} {
				for _, agentArgs := range []struct {
					name string
					args []string
				}{
					{name: "nil"}, {name: "empty", args: []string{}}, {name: "replace", args: []string{"--agent", "leaf"}},
				} {
					t.Run(strings.Join([]string{family, schemaName, "provider=" + providerArgs.name, "agent=" + agentArgs.name}, "/"), func(t *testing.T) {
						literal := []string{"--bespoke", standaloneAppendValue}
						spec := ProviderSpec{Command: "custom-tool", Args: providerArgs.args, ArgsAppend: slices.Clone(literal), OptionsSchema: schema}
						providers := standaloneAppendProviders(spec, inherited)
						agent := Agent{Name: "scout", Provider: "target", Args: agentArgs.args}
						prefix := slices.Clone(providerArgs.args)
						if inherited && providerArgs.args == nil {
							prefix = []string{"--root", "keep"}
						}
						mode := defaultMode
						if len(agentArgs.args) > 0 {
							prefix = slices.Clone(agentArgs.args)
							mode = "gentle"
							agent.OptionDefaults = map[string]string{"mode": mode}
						}
						rp, err := ResolveProvider(&agent, nil, providers, lookPathAll)
						if err != nil {
							t.Fatal(err)
						}
						wantArgs := append(slices.Clone(prefix), literal...)
						if !slices.Equal(rp.Args, wantArgs) {
							t.Errorf("resolved Args=%q, want literal append folded after replacement %q", rp.Args, wantArgs)
						}
						if !slices.Equal(rp.ArgsAppend, literal) {
							t.Errorf("ArgsAppend=%q, want retained literal contribution %q", rp.ArgsAppend, literal)
						}
						command, err := ProviderTemplateCommand(rp, "", nil, providers)
						if err != nil {
							t.Fatal(err)
						}
						want := "custom-tool "
						if len(prefix) > 0 {
							want += strings.Join(prefix, " ") + " "
						}
						want += standaloneAppendText + " --mode " + mode
						if command != want {
							t.Errorf("template=%q, want append once with literal quoting %q", command, want)
						}
						wantTokens := append([]string{"custom-tool"}, wantArgs...)
						wantTokens = append(wantTokens, "--mode", mode)
						if got := shellquote.Split(command); !slices.Equal(got, wantTokens) {
							t.Errorf("template argv=%q, want literal boundaries %q", got, wantTokens)
						}
					})
				}
			}
		}
	}
}

func TestStandaloneArgsAppendListedChoiceGroup(t *testing.T) {
	for _, inherited := range []bool{false, true} {
		name := "standalone"
		if inherited {
			name = "inherited"
		}
		t.Run(name, func(t *testing.T) {
			group := []string{"--alpha", "one", "--beta", "two"}
			literal := []string{"--bespoke", standaloneAppendValue}
			spec := ProviderSpec{Command: "custom-tool", ArgsAppend: append(slices.Clone(group), literal...), OptionsSchema: []ProviderOption{
				{Key: "mode", Type: "select", Default: "strict", Choices: []OptionChoice{{Value: "strict", FlagArgs: group}}},
			}}
			providers := standaloneAppendProviders(spec, inherited)
			rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "target"}, nil, providers, lookPathAll)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(rp.ArgsAppend, literal) {
				t.Errorf("normalized append=%q, want only unrelated literal args %q", rp.ArgsAppend, literal)
			}
			command, err := ProviderTemplateCommand(rp, "", nil, providers)
			if err != nil {
				t.Fatal(err)
			}
			want := "custom-tool "
			if inherited {
				want += "--root keep "
			}
			want += standaloneAppendText + " --alpha one --beta two"
			if command != want {
				t.Errorf("listed-choice template=%q, want unrelated append and complete choice group each once %q", command, want)
			}
			if strings.Count(command, "--alpha one --beta two") != 1 {
				t.Errorf("choice group did not occur exactly once: %q", command)
			}
		})
	}
}
