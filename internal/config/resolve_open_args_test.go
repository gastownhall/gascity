package config

import (
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

// Use an explicitly unlisted value so catalog updates cannot turn the
// regression into another declared-choice test.
const openArgsModel = "regression-model-not-in-the-catalog"

func openArgsProvider() ProviderSpec {
	return ProviderSpec{
		Base: basePtr("builtin:codex"), Command: "codex",
		OptionDefaults: map[string]string{"model": "listed-a"},
		OptionsSchema: []ProviderOption{{
			Key: "model", Default: "listed-a",
			FlagTemplate: []string{"--model", OptionValuePlaceholder},
			Choices: []OptionChoice{
				{Value: "listed-a", FlagArgs: []string{"--model", "listed-a"}, FlagAliases: [][]string{{"-m", "listed-a"}}},
				{Value: "listed-b", FlagArgs: []string{"--model", "listed-b"}},
			},
		}},
	}
}

func resolveOpenArgs(t *testing.T, agent *Agent, providers map[string]ProviderSpec) *ResolvedProvider {
	t.Helper()
	rp, err := ResolveProvider(agent, nil, providers, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	return rp
}

func assertOpenArgsNormalized(t *testing.T, rp *ResolvedProvider, key, want string, flags []string) {
	t.Helper()
	if got := rp.EffectiveDefaults[key]; got != want {
		t.Errorf("EffectiveDefaults[%s] = %q, want %q", key, got, want)
	}
	for _, literal := range []struct {
		name string
		args []string
	}{{"Args", rp.Args}, {"ArgsAppend", rp.ArgsAppend}} {
		if countSequence(literal.args, flags) != 0 {
			t.Errorf("%s = %v retains managed flags %v", literal.name, literal.args, flags)
		}
	}
	// The template path appends defaults without the launch builder's
	// command-string stripping. Checking only BuildProviderLaunchCommand can
	// hide a duplicate still present in resolved literal arguments.
	command, err := ProviderTemplateCommand(rp, "", nil, nil)
	if err != nil {
		t.Fatalf("ProviderTemplateCommand: %v", err)
	}
	if got := countSequence(shellquote.Split(command), flags); got != 1 {
		t.Errorf("template command = %q emits %v %d times, want once", command, flags, got)
	}
	if key == "model" {
		for _, args := range [][]string{rp.Args, rp.ArgsAppend} {
			if slices.Contains(args, "--model") || slices.Contains(args, "-m") {
				t.Errorf("literal args %v retain a model flag", args)
			}
		}
		tokens := shellquote.Split(command)
		if got := countSequence(tokens, []string{"--model"}) + countSequence(tokens, []string{"-m"}); got != 1 {
			t.Errorf("template command = %q has %d model flags, want one", command, got)
		}
	}
	extra, _, err := ResolveOptions(rp.OptionsSchema, nil, rp.EffectiveDefaults)
	if err != nil {
		t.Fatalf("ResolveOptions: %v", err)
	}
	if args := append(slices.Clone(rp.Args), extra...); countSequence(args, flags) != 1 {
		t.Errorf("Args + ResolveOptions = %v, want %v exactly once", args, flags)
	}
}

func TestResolveProviderOpenArgsAppendEmitsOnce(t *testing.T) {
	for _, shape := range argsAppendShapes {
		for _, override := range []string{"none", "agent", "rig patch"} {
			t.Run(shape.name+"/"+override, func(t *testing.T) {
				providers, name := shape.build([]string{"--model", "gpt-6.1-sol", "-c", "bespoke=one", "--tail"})
				spec := providers[name]
				spec.OptionDefaults = map[string]string{"model": "gpt-6.1-sol"}
				providers[name] = spec
				agent := &Agent{Name: "scout", Provider: name}
				switch override {
				case "agent":
					agent.Args = []string{"--foo"}
				case "rig patch":
					args := []string{"--patched"}
					applyAgentOverride(agent, &AgentOverride{Agent: "scout", Args: &args})
				}
				rp := resolveOpenArgs(t, agent, providers)
				opt := findOption(rp.OptionsSchema, "model")
				if opt == nil || !IsOpenOption(*opt) || findChoice(opt.Choices, "gpt-6.1-sol") != nil {
					t.Fatal("fixture must exercise a legal unlisted model")
				}
				assertOpenArgsNormalized(t, rp, "model", "gpt-6.1-sol", []string{"--model", "gpt-6.1-sol"})
				bespoke := []string{"-c", "bespoke=one", "--tail"}
				if got := countSequence(rp.Args, bespoke); got != 1 || !slices.Equal(rp.Args[len(rp.Args)-len(bespoke):], bespoke) {
					t.Errorf("Args = %v, want ordered bespoke suffix %v once", rp.Args, bespoke)
				}
				if !slices.Equal(rp.ArgsAppend, bespoke) {
					t.Errorf("ArgsAppend = %v, want only bespoke entries %v", rp.ArgsAppend, bespoke)
				}
			})
		}
	}
}

func TestResolveProviderOpenArgsPrecedence(t *testing.T) {
	// Each precedence branch also runs with a declared choice as a control.
	// These expectations follow the existing same-layer, chain and agent
	// precedence tests in resolve_test.go.
	for _, value := range []string{"listed-b", openArgsModel} {
		for _, source := range []string{"args", "args_append"} {
			for _, layer := range []string{"inferred", "same-layer default", "child default", "child args", "agent default", "agent args", "request"} {
				t.Run(value+"/"+source+"/"+layer, func(t *testing.T) {
					parent := openArgsProvider()
					if layer == "inferred" {
						parent.OptionDefaults = nil
					}
					raw := []string{"--model", value, "--bespoke"}
					if source == "args" {
						parent.Args = raw
					} else {
						parent.ArgsAppend = raw
					}
					providers := map[string]ProviderSpec{"parent": parent}
					agent := &Agent{Name: "scout", Provider: "parent"}
					want := value
					switch layer {
					case "same-layer default":
						parent.OptionDefaults = map[string]string{"model": "listed-a"}
						providers["parent"] = parent
					case "child default":
						providers["child"] = ProviderSpec{Base: basePtr("provider:parent"), OptionDefaults: map[string]string{"model": "listed-a"}}
						agent.Provider, want = "child", "listed-a"
					case "child args":
						providers["child"] = ProviderSpec{Base: basePtr("provider:parent"), Args: []string{"--model", "listed-a", "--child"}}
						agent.Provider, want = "child", "listed-a"
					case "agent default":
						agent.OptionDefaults = map[string]string{"model": "listed-a"}
						want = "listed-a"
					case "agent args":
						agent.Args = []string{"--model", value, "--agent"}
						agent.OptionDefaults = map[string]string{"model": "listed-a"}
					}
					rp := resolveOpenArgs(t, agent, providers)
					assertOpenArgsNormalized(t, rp, "model", want, []string{"--model", want})
					for _, args := range [][]string{rp.Args, rp.ArgsAppend} {
						if slices.Contains(args, "--model") {
							t.Errorf("literal args %v retain a managed model flag", args)
						}
					}
					if layer == "request" {
						request := map[string]string{"model": "request-unlisted-model"}
						extra, _, err := ResolveOptions(rp.OptionsSchema, request, rp.EffectiveDefaults)
						if err != nil {
							t.Fatalf("ResolveOptions(request): %v", err)
						}
						if args := append(slices.Clone(rp.Args), extra...); countSequence(args, []string{"--model", "request-unlisted-model"}) != 1 || strings.Count(strings.Join(args, " "), "--model") != 1 {
							t.Errorf("request argv = %v, want only the requested model once", args)
						}
						launch, err := BuildProviderLaunchCommand("", rp, request, "")
						if err != nil || countSequence(shellquote.Split(launch.Command), []string{"--model", "request-unlisted-model"}) != 1 {
							t.Errorf("request launch = %+v, error %v, want requested model once", launch, err)
						}
					}
				})
			}
		}
	}
}

func TestResolveProviderOpenAgentArgsInference(t *testing.T) {
	for _, patched := range []bool{false, true} {
		name := "agent"
		if patched {
			name = "rig patch"
		}
		t.Run(name, func(t *testing.T) {
			agent := &Agent{Name: "scout", Provider: "fixture", OptionDefaults: map[string]string{"model": "listed-a"}}
			args := []string{"--model", openArgsModel, "--agent"}
			if patched {
				applyAgentOverride(agent, &AgentOverride{Agent: "scout", Args: &args})
			} else {
				agent.Args = args
			}
			rp := resolveOpenArgs(t, agent, map[string]ProviderSpec{"fixture": openArgsProvider()})
			assertOpenArgsNormalized(t, rp, "model", openArgsModel, []string{"--model", openArgsModel})
			if !slices.Equal(rp.Args, []string{"--agent"}) {
				t.Errorf("Args = %v, want only --agent", rp.Args)
			}
			if !slices.Equal(agent.Args, args) || agent.OptionDefaults["model"] != "listed-a" {
				t.Fatalf("resolution mutated input agent: %+v", agent)
			}
		})
	}
}

func TestResolveProviderOpenArgsWithoutDeclaredChoices(t *testing.T) {
	provider := openArgsProvider()
	provider.OptionsSchema[0].Choices = nil
	provider.OptionsSchema[0].Default = ""
	provider.OptionDefaults = nil
	provider.ArgsAppend = []string{"--model", openArgsModel}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture", Args: []string{"--agent"}}, map[string]ProviderSpec{"fixture": provider})
	assertOpenArgsNormalized(t, rp, "model", openArgsModel, []string{"--model", openArgsModel})
}

func TestResolveProviderOpenAssignmentArgs(t *testing.T) {
	for _, source := range []string{"args", "args_append", "agent"} {
		t.Run(source, func(t *testing.T) {
			provider := ProviderSpec{
				Base: basePtr("builtin:codex"), Command: "codex",
				OptionDefaults: map[string]string{"effort": "low"},
				OptionsSchema: []ProviderOption{{
					Key: "effort", Default: "low",
					FlagTemplate: []string{"-c", "model_reasoning_effort={value}"},
					Choices:      []OptionChoice{{Value: "low", FlagArgs: []string{"-c", "model_reasoning_effort=low"}}},
				}},
			}
			agent := &Agent{Name: "scout", Provider: "fixture"}
			raw := []string{"-c", "bespoke=one", "-c", "model_reasoning_effort=future-tier", "--tail"}
			switch source {
			case "args":
				provider.Args = raw
			case "args_append":
				provider.ArgsAppend = raw
			case "agent":
				agent.Args = raw
			}
			rp := resolveOpenArgs(t, agent, map[string]ProviderSpec{"fixture": provider})
			assertOpenArgsNormalized(t, rp, "effort", "future-tier", []string{"-c", "model_reasoning_effort=future-tier"})
			if want := []string{"-c", "bespoke=one", "--tail"}; !slices.Equal(rp.Args, want) {
				t.Errorf("Args = %v, want bespoke -c preserved in order: %v", rp.Args, want)
			}
		})
	}
}

func TestResolveProviderOpenArgsMalformedValuesStayLiteral(t *testing.T) {
	for _, args := range [][]string{
		{"--model"}, {"--model", ""}, {"--model", "--next"}, {"--model", "{{.Model}}"},
	} {
		for _, source := range []string{"args", "args_append", "agent"} {
			t.Run(source+"/"+strings.Join(args, "_"), func(t *testing.T) {
				provider := openArgsProvider()
				agent := &Agent{Name: "scout", Provider: "fixture"}
				switch source {
				case "args":
					provider.Args = args
				case "args_append":
					provider.ArgsAppend = args
				case "agent":
					agent.Args = args
				}
				rp := resolveOpenArgs(t, agent, map[string]ProviderSpec{"fixture": provider})
				if !slices.Equal(rp.Args, args) || rp.EffectiveDefaults["model"] != "listed-a" {
					t.Errorf("Args = %v, defaults = %v; malformed input %v must stay literal without inference", rp.Args, rp.EffectiveDefaults, args)
				}
				if source == "args_append" && !slices.Equal(rp.ArgsAppend, args) {
					t.Errorf("ArgsAppend = %v, want malformed input preserved: %v", rp.ArgsAppend, args)
				}
			})
		}
	}
}

func TestResolveProviderOpenArgsClosedOptionStaysLiteral(t *testing.T) {
	provider := openArgsProvider()
	provider.OptionsSchema[0].FlagTemplate = nil
	provider.ArgsAppend = []string{"--model", openArgsModel}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture"}, map[string]ProviderSpec{"fixture": provider})
	if !slices.Equal(rp.Args, provider.ArgsAppend) || rp.EffectiveDefaults["model"] != "listed-a" {
		t.Errorf("closed option: Args = %v, defaults = %v, want unknown raw value preserved and listed-a default", rp.Args, rp.EffectiveDefaults)
	}
	if _, _, err := ResolveOptions(rp.OptionsSchema, map[string]string{"model": openArgsModel}, rp.EffectiveDefaults); err == nil {
		t.Fatal("ResolveOptions accepted an undeclared value for a closed option")
	}
}

func TestResolveProviderOpenAssignmentMalformedValuesStayLiteral(t *testing.T) {
	for _, value := range []string{"", "--next", "{{.Effort}}"} {
		for _, source := range []string{"args", "args_append", "agent"} {
			t.Run(source+"/"+value, func(t *testing.T) {
				provider := openArgsProvider()
				provider.OptionsSchema = []ProviderOption{{
					Key: "effort", Default: "low",
					FlagTemplate: []string{"-c", "model_reasoning_effort={value}"},
					Choices:      []OptionChoice{{Value: "low", FlagArgs: []string{"-c", "model_reasoning_effort=low"}}},
				}}
				provider.OptionDefaults = map[string]string{"effort": "low"}
				agent := &Agent{Name: "scout", Provider: "fixture"}
				args := []string{"-c", "model_reasoning_effort=" + value}
				switch source {
				case "args":
					provider.Args = args
				case "args_append":
					provider.ArgsAppend = args
				case "agent":
					agent.Args = args
				}
				rp := resolveOpenArgs(t, agent, map[string]ProviderSpec{"fixture": provider})
				if !slices.Equal(rp.Args, args) || rp.EffectiveDefaults["effort"] != "low" {
					t.Errorf("Args = %v, defaults = %v; malformed assignment %v must stay literal without inference", rp.Args, rp.EffectiveDefaults, args)
				}
				if source == "args_append" && !slices.Equal(rp.ArgsAppend, args) {
					t.Errorf("ArgsAppend = %v, want malformed assignment preserved: %v", rp.ArgsAppend, args)
				}
			})
		}
	}
}

func TestResolveProviderOpenArgsGroupedChoicesStayAtomic(t *testing.T) {
	for _, args := range [][]string{
		{"--provider", "fixture", "--model", "curated-id"},
		{"--model", "curated-id", "--provider", "fixture"},
		{"--curated-bundle"},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			provider := openArgsProvider()
			group := []string{"--provider", "fixture", "--model", "curated-id"}
			provider.OptionsSchema[0].Choices = append(provider.OptionsSchema[0].Choices, OptionChoice{
				Value: "curated-bundle", FlagArgs: group,
				FlagAliases: [][]string{{"--curated-bundle"}},
			})
			provider.OptionsSchema = append(provider.OptionsSchema, ProviderOption{
				Key: "backend", Choices: []OptionChoice{{Value: "fixture", FlagArgs: []string{"--provider", "fixture"}}},
			})
			rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture", Args: args}, map[string]ProviderSpec{"fixture": provider})
			assertOpenArgsNormalized(t, rp, "model", "curated-bundle", group)
			if len(rp.Args) != 0 {
				t.Errorf("Args = %v, want whole curated group removed", rp.Args)
			}
		})
	}
}

func TestResolveProviderOpenArgsUnsafePartialGroupStaysWhole(t *testing.T) {
	provider := openArgsProvider()
	provider.OptionsSchema = append(provider.OptionsSchema, ProviderOption{
		Key: "permission_mode", Default: "suggest",
		Choices: []OptionChoice{
			{Value: "auto-edit", FlagArgs: []string{"--approval", "never", "--sandbox", "workspace-write"}},
			{Value: "suggest", FlagArgs: []string{"--approval", "on-request"}},
		},
	})
	provider.OptionDefaults["permission_mode"] = "suggest"
	args := []string{"--model", openArgsModel, "--approval", "never"}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture", Args: args}, map[string]ProviderSpec{"fixture": provider})
	if !slices.Equal(rp.Args, args) || rp.EffectiveDefaults["model"] != "listed-a" || rp.EffectiveDefaults["permission_mode"] != "suggest" {
		t.Errorf("Args = %v, defaults = %v; partial group must refuse normalization of the entire agent list", rp.Args, rp.EffectiveDefaults)
	}
}

func TestResolveProviderOpenArgsChildMasksParentAppend(t *testing.T) {
	parent := openArgsProvider()
	parent.ArgsAppend = []string{"--model", openArgsModel, "--parent-bespoke"}
	providers := map[string]ProviderSpec{
		"parent": parent,
		"child":  {Base: basePtr("provider:parent"), Args: []string{"--model", "child-unlisted-model", "--child"}, ArgsAppend: []string{"--child-tail"}},
	}
	for _, args := range [][]string{nil, {"--agent"}} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "child", Args: args}, providers)
			assertOpenArgsNormalized(t, rp, "model", "child-unlisted-model", []string{"--model", "child-unlisted-model"})
			want := []string{"--child", "--child-tail"}
			if len(args) > 0 {
				want = []string{"--agent", "--child-tail"}
			}
			if !slices.Equal(rp.Args, want) || !slices.Equal(rp.ArgsAppend, []string{"--child-tail"}) {
				t.Errorf("Args = %v, ArgsAppend = %v, want %v and only child append", rp.Args, rp.ArgsAppend, want)
			}
		})
	}
}

func TestResolveProviderOpenArgsWorkspaceCommandReplacesEverything(t *testing.T) {
	provider := openArgsProvider()
	provider.ArgsAppend = []string{"--model", openArgsModel, "--bespoke"}
	rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "fixture", Args: []string{"--agent"}}, &Workspace{StartCommand: "complete-launcher --exact"}, map[string]ProviderSpec{"fixture": provider}, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	command, err := ProviderTemplateCommand(rp, "", nil, nil)
	if err != nil || command != "complete-launcher --exact" || len(rp.Args) != 0 || len(rp.OptionsSchema) != 0 || len(rp.EffectiveDefaults) != 0 {
		t.Errorf("workspace replacement = %q, error %v, Args %v, schema %v, defaults %v", command, err, rp.Args, rp.OptionsSchema, rp.EffectiveDefaults)
	}
}

func TestResolveProviderOpenArgsPlatformGuard(t *testing.T) {
	// This runs on every OS without skipping: POSIX quoting can preserve the
	// space, whereas the existing Windows open-option guard must refuse it.
	const value = "model with spaces"
	provider := openArgsProvider()
	provider.ArgsAppend = []string{"--model", value}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture"}, map[string]ProviderSpec{"fixture": provider})
	if runtime.GOOS == "windows" {
		if !slices.Equal(rp.Args, provider.ArgsAppend) || rp.EffectiveDefaults["model"] != "listed-a" {
			t.Errorf("Windows normalization consumed an unsafe value: Args %v, defaults %v", rp.Args, rp.EffectiveDefaults)
		}
		if _, _, err := ResolveOptions(rp.OptionsSchema, map[string]string{"model": value}, nil); err == nil {
			t.Fatal("Windows accepted a platform-invalid open value")
		}
		return
	}
	assertOpenArgsNormalized(t, rp, "model", value, []string{"--model", value})
}

func TestResolveProviderOpenArgsCuratedNameExpandsOnce(t *testing.T) {
	provider := openArgsProvider()
	provider.OptionsSchema[0].Choices = append(provider.OptionsSchema[0].Choices, OptionChoice{
		Value: "short", FlagArgs: []string{"--model", "canonical-id"},
	})
	provider.ArgsAppend = []string{"--model", "short"}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture"}, map[string]ProviderSpec{"fixture": provider})
	assertOpenArgsNormalized(t, rp, "model", "short", []string{"--model", "canonical-id"})
}

func TestResolveProviderOpenArgsBareGroupedIDIsKept(t *testing.T) {
	// Half of a curated group, with no other half: the id still renders through
	// the template, without the group's other flag.
	provider := openArgsProvider()
	provider.OptionsSchema[0].Choices = append(provider.OptionsSchema[0].Choices, OptionChoice{
		Value: "bundle", FlagArgs: []string{"--provider", "fixture", "--model", "bundle-id"},
	})
	provider.ArgsAppend = []string{"--model", "bundle-id"}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture"}, map[string]ProviderSpec{"fixture": provider})
	assertOpenArgsNormalized(t, rp, "model", "bundle-id", []string{"--model", "bundle-id"})
	if command, err := ProviderTemplateCommand(rp, "", nil, nil); err != nil || strings.Contains(command, "--provider") {
		t.Errorf("template command = %q, error %v, want no --provider", command, err)
	}
}

func TestResolveProviderOpenArgsCuratedNameNotWidened(t *testing.T) {
	for name, flags := range map[string][]string{
		"adds a flag":    {"--provider", "fixture", "--model", "bundle-id"},
		"emits no flags": nil,
	} {
		t.Run(name, func(t *testing.T) {
			provider := openArgsProvider()
			provider.OptionsSchema[0].Choices = append(provider.OptionsSchema[0].Choices, OptionChoice{Value: "named", FlagArgs: flags})
			provider.ArgsAppend = []string{"--model", "named"}
			rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture"}, map[string]ProviderSpec{"fixture": provider})
			if !slices.Equal(rp.Args, provider.ArgsAppend) || rp.EffectiveDefaults["model"] != "listed-a" {
				t.Errorf("Args = %v, defaults = %v, want the raw name kept literal and listed-a default", rp.Args, rp.EffectiveDefaults)
			}
		})
	}
}

func TestResolveProviderOpenAgentArgsKeepUnownedGroupFlag(t *testing.T) {
	// An open value selects its option, but that must not let the option claim
	// half of a curated group: stripping --provider would silently drop it.
	provider := openArgsProvider()
	provider.OptionsSchema[0].Choices = append(provider.OptionsSchema[0].Choices, OptionChoice{
		Value: "bundle", FlagArgs: []string{"--provider", "fixture", "--model", "bundle-id"},
	})
	args := []string{"--provider", "fixture", "--model", openArgsModel}
	rp := resolveOpenArgs(t, &Agent{Name: "scout", Provider: "fixture", Args: args}, map[string]ProviderSpec{"fixture": provider})
	if !slices.Equal(rp.Args, args) || rp.EffectiveDefaults["model"] != "listed-a" {
		t.Errorf("Args = %v, defaults = %v, want the whole agent list kept literal", rp.Args, rp.EffectiveDefaults)
	}
}

func TestResolveProviderOpenAgentArgsLaterValueWins(t *testing.T) {
	agent := &Agent{Name: "scout", Provider: "fixture", Args: []string{"--model", "listed-b", "--model", openArgsModel}}
	rp := resolveOpenArgs(t, agent, map[string]ProviderSpec{"fixture": openArgsProvider()})
	assertOpenArgsNormalized(t, rp, "model", openArgsModel, []string{"--model", openArgsModel})
}
