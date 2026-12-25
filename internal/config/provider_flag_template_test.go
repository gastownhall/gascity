package config

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
)

// A by_key entry must distinguish omission (inherit), [] (close), and a
// nonempty template (replace), including after another layer has merged it.
func TestProviderFlagTemplateOverlayMatrix(t *testing.T) {
	byKey := func(opt ProviderOption) ProviderSpec {
		return ProviderSpec{OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{opt}}
	}
	model := findOption(BuiltinProviders()["codex"].OptionsSchema, "model")
	effort := findOption(BuiltinProviders()["codex"].OptionsSchema, "effort")
	if model == nil || effort == nil {
		t.Fatal("codex must expose model and effort options")
	}
	added := OptionChoice{Value: "local-choice", Label: "Local choice", FlagArgs: []string{"--local-selection", "chosen"}}
	closed := ProviderSpec{OptionsSchema: []ProviderOption{{
		Key: "model", Label: "Closed models", Type: "select", Default: "listed",
		Choices: []OptionChoice{{Value: "listed", Label: "Listed", FlagArgs: []string{"--model", "listed"}}},
	}}}
	replacement := []string{"--model={value}"}
	cases := []struct {
		name     string
		key      string
		layers   []ProviderSpec
		template []string
	}{
		{"baseline_without_overlay", "model", []ProviderSpec{{}}, model.FlagTemplate},
		{"M1_label_only_model", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", Label: "Local models"})}, model.FlagTemplate},
		{"M1_label_only_effort", "effort", []ProviderSpec{byKey(ProviderOption{Key: "effort", Label: "Local effort"})}, effort.FlagTemplate},
		{"M2_added_choice_model", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", Choices: []OptionChoice{added}})}, model.FlagTemplate},
		{"M2_added_choice_effort", "effort", []ProviderSpec{byKey(ProviderOption{Key: "effort", Choices: []OptionChoice{added}})}, effort.FlagTemplate},
		{"M3_explicit_close", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", FlagTemplate: []string{}})}, nil},
		{"M4_replace_template", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", FlagTemplate: replacement})}, replacement},
		{"M5_closed_parent_omitted", "model", []ProviderSpec{closed, byKey(ProviderOption{Key: "model", Label: "Relabelled"})}, nil},
		{"M5_closed_parent_empty", "model", []ProviderSpec{closed, byKey(ProviderOption{Key: "model", FlagTemplate: []string{}})}, nil},
		{"M6_reopen_closed_parent", "model", []ProviderSpec{closed, byKey(ProviderOption{Key: "model", FlagTemplate: replacement})}, replacement},
		{"M7a_closed_then_omitted", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", FlagTemplate: []string{}}), byKey(ProviderOption{Key: "model", Label: "Leaf"})}, nil},
		{"M7b_omitted_across_layers_model", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", Label: "Middle"}), byKey(ProviderOption{Key: "model", Choices: []OptionChoice{added}})}, model.FlagTemplate},
		{"M7b_omitted_across_layers_effort", "effort", []ProviderSpec{byKey(ProviderOption{Key: "effort", Label: "Middle"}), byKey(ProviderOption{Key: "effort", Choices: []OptionChoice{added}})}, effort.FlagTemplate},
		{"M7c_closed_then_reopened", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", FlagTemplate: []string{}}), byKey(ProviderOption{Key: "model", FlagTemplate: replacement})}, replacement},
		{"M8_default_replace_closes", "model", []ProviderSpec{{OptionsSchema: closed.OptionsSchema}}, nil},
		{"M8_explicit_replace_closes", "model", []ProviderSpec{{OptionsSchemaMerge: "replace", OptionsSchema: closed.OptionsSchema}}, nil},
		{"M8_absent_schema_inherits_whole", "model", []ProviderSpec{{OptionsSchemaMerge: "replace"}}, model.FlagTemplate},
		{"M9_omit_then_readd", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", Omit: true}), byKey(closed.OptionsSchema[0])}, nil},
		{"M9_omit_ignores_template", "model", []ProviderSpec{byKey(ProviderOption{Key: "model", Omit: true, FlagTemplate: replacement}), byKey(closed.OptionsSchema[0])}, nil},
		{"M10_new_key_omitted", "local", []ProviderSpec{byKey(ProviderOption{Key: "local", Type: "select", Choices: []OptionChoice{added}})}, nil},
		{"M10_new_key_empty", "local", []ProviderSpec{byKey(ProviderOption{Key: "local", Type: "select", Choices: []OptionChoice{added}, FlagTemplate: []string{}})}, nil},
		{"M10_new_key_open", "local", []ProviderSpec{byKey(ProviderOption{Key: "local", Type: "select", Choices: []OptionChoice{added}, FlagTemplate: []string{"--local", "{value}"}})}, []string{"--local", "{value}"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			providers := make(map[string]ProviderSpec, len(tc.layers))
			base := "builtin:codex"
			var name string
			for i, layer := range tc.layers {
				name = fmt.Sprintf("layer%d", i)
				layer.Base = basePtr(base)
				providers[name] = layer
				base = "provider:" + name
			}
			value := "gpt-unlisted-1"
			if tc.key == "effort" {
				value = "unlisted-effort"
			}
			rp := resolveFlagTemplateProvider(t, name, providers, tc.key, value)
			opt := findOption(rp.OptionsSchema, tc.key)
			if opt == nil {
				t.Fatalf("resolved schema has no %q option", tc.key)
			}
			if !slices.Equal(opt.FlagTemplate, tc.template) {
				t.Errorf("FlagTemplate = %#v, want %#v", opt.FlagTemplate, tc.template)
			}
			pins := rp.UnhonoredOptionPins()
			args := rp.ResolveDefaultArgs()
			if len(tc.template) == 0 {
				if len(pins) != 1 || pins[0].Key != tc.key || pins[0].Value != value || pins[0].Reason != UnhonoredPinUnknownValue {
					t.Errorf("UnhonoredOptionPins() = %+v, want %s=%s unknown_value", pins, tc.key, value)
				}
				if strings.Contains(strings.Join(args, " "), value) {
					t.Errorf("closed option emitted unlisted pin: %q", args)
				}
				if _, err := ResolveExplicitOptions(rp.OptionsSchema, map[string]string{tc.key: value}); err == nil {
					t.Error("closed option accepted an unlisted explicit selection")
				}
			} else {
				if len(pins) != 0 {
					t.Errorf("open option lost its pin: %+v", pins)
				}
				want := make([]string, len(tc.template))
				for i, token := range tc.template {
					want[i] = strings.ReplaceAll(token, "{value}", value)
				}
				if !containsFlagTemplateArgs(args, want) {
					t.Errorf("ResolveDefaultArgs() = %q, missing %q", args, want)
				}
			}
			// Curated choices keep their declared flags, even on an open option.
			for _, choice := range opt.Choices {
				selected := resolveFlagTemplateProvider(t, name, providers, tc.key, choice.Value)
				if got := selected.ResolveDefaultArgs(); !containsFlagTemplateArgs(got, choice.FlagArgs) {
					t.Errorf("choice %q args = %q, missing declared %q", choice.Value, got, choice.FlagArgs)
				}
			}
			for _, authored := range tc.layers[len(tc.layers)-1].OptionsSchema {
				for _, choice := range authored.Choices {
					selected := resolveFlagTemplateProvider(t, name, providers, tc.key, choice.Value)
					if got := selected.ResolveDefaultArgs(); !containsFlagTemplateArgs(got, choice.FlagArgs) {
						t.Errorf("authored choice %q args = %q, missing declared %q", choice.Value, got, choice.FlagArgs)
					}
				}
			}
			// Config-load validation and agent resolution use the same contract.
			leaf := providers[name]
			leaf.OptionDefaults = map[string]string{tc.key: value}
			providers[name] = leaf
			err := ValidateCustomProviderOptions(providers)
			if len(tc.template) == 0 {
				if err == nil || !strings.Contains(err.Error(), tc.key) || !strings.Contains(err.Error(), value) {
					t.Errorf("closed provider default validation = %v, want error naming %s=%s", err, tc.key, value)
				}
			} else if err != nil {
				t.Errorf("open provider default rejected: %v", err)
			}
		})
	}
}

func resolveFlagTemplateProvider(t *testing.T, name string, providers map[string]ProviderSpec, key, value string) *ResolvedProvider {
	t.Helper()
	rp, err := ResolveProvider(&Agent{Name: "worker", Provider: name, OptionDefaults: map[string]string{key: value}}, nil, providers, lookPathOnly("codex"))
	if err != nil {
		t.Fatalf("ResolveProvider(%s): %v", name, err)
	}
	return rp
}

func containsFlagTemplateArgs(args, want []string) bool {
	if len(want) == 0 {
		return true
	}
	for i := 0; i+len(want) <= len(args); i++ {
		if slices.Equal(args[i:i+len(want)], want) {
			return true
		}
	}
	return false
}

func TestProviderFlagTemplateOverlayKeepsOtherFields(t *testing.T) {
	parent := ProviderOption{
		Key: "local", Label: "Parent label", Type: "select", Default: "inherited",
		FlagTemplate: []string{"--local", "{value}"},
		Choices: []OptionChoice{
			{Value: "inherited", Label: "Inherited", FlagArgs: []string{"--local", "inherited"}},
			{Value: "changed", Label: "Old", FlagArgs: []string{"--old", "value"}},
		},
	}
	changed := OptionChoice{Value: "changed", Label: "New", FlagArgs: []string{"--new", "value"}}
	added := OptionChoice{Value: "added", Label: "Added", FlagArgs: []string{"--added", "value"}}
	providers := map[string]ProviderSpec{
		"parent": {Base: basePtr("builtin:codex"), OptionsSchema: []ProviderOption{parent}},
		"child":  {Base: basePtr("provider:parent"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "local", Choices: []OptionChoice{changed, added}}}},
	}
	rp := resolveFlagTemplateProvider(t, "child", providers, "local", "added")
	opt := findOption(rp.OptionsSchema, "local")
	if opt == nil {
		t.Fatal("local option disappeared")
	}
	if opt.Label != parent.Label || opt.Type != parent.Type || opt.Default != parent.Default {
		t.Errorf("metadata = %+v, want inherited label, type and default from %+v", opt, parent)
	}
	if want := []OptionChoice{parent.Choices[0], changed, added}; !reflect.DeepEqual(opt.Choices, want) {
		t.Errorf("Choices = %+v, want %+v", opt.Choices, want)
	}
}

func TestProviderFlagTemplateCityRoundTrip(t *testing.T) {
	states := map[string][]string{
		"omitted": nil,
		"closed":  {},
		"open":    {"--model", "{value}"},
	}
	cfg := &City{Workspace: Workspace{Name: "templates"}, Providers: map[string]ProviderSpec{}}
	for name, template := range states {
		cfg.Providers[name] = ProviderSpec{Base: basePtr("builtin:codex"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "model", FlagTemplate: template}}}
	}
	data, err := cfg.MarshalForWrite()
	if err != nil {
		t.Fatalf("MarshalForWrite: %v", err)
	}
	var decoded City
	if _, err := toml.Decode(string(data), &decoded); err != nil {
		t.Fatalf("decode city: %v", err)
	}
	for name, want := range states {
		t.Run("M11_"+name, func(t *testing.T) {
			opts := decoded.Providers[name].OptionsSchema
			if len(opts) != 1 || !reflect.DeepEqual(opts[0].FlagTemplate, want) {
				t.Fatalf("decoded %s options = %#v, want template %#v; encoded city:\n%s", name, opts, want, data)
			}
		})
	}
	// Inspect the TOML itself: an absent field must not become an explicit [].
	var raw map[string]any
	if _, err := toml.Decode(string(data), &raw); err != nil {
		t.Fatal(err)
	}
	providers := raw["providers"].(map[string]any)
	options := providers["omitted"].(map[string]any)["options_schema"].([]map[string]any)
	if _, exists := options[0]["flag_template"]; exists {
		t.Error("omitted flag_template was emitted in city TOML")
	}
}

func TestProviderFlagTemplateCopies(t *testing.T) {
	newProviders := func(inherit bool) map[string]ProviderSpec {
		parent := ProviderSpec{Base: basePtr("builtin:codex"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "model", FlagTemplate: []string{"--custom-model", "{value}"}}}}
		child := ProviderSpec{Base: basePtr("provider:parent"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "model", Label: "Child"}}}
		if !inherit {
			child.OptionsSchema[0].FlagTemplate = []string{"--custom-model", "{value}"}
		}
		return map[string]ProviderSpec{"parent": parent, "child": child}
	}
	for _, inherit := range []bool{true, false} {
		t.Run(fmt.Sprintf("M12_resolve_inherit_%t", inherit), func(t *testing.T) {
			providers := newProviders(inherit)
			rp := resolveFlagTemplateProvider(t, "child", providers, "model", "gpt-unlisted-1")
			opt := findOption(rp.OptionsSchema, "model")
			want := []string{"--custom-model", "{value}"}
			if opt == nil {
				t.Fatal("resolved model option missing")
			}
			if !reflect.DeepEqual(opt.FlagTemplate, want) {
				t.Fatalf("resolved template = %q, want %q", opt.FlagTemplate, want)
			}
			opt.FlagTemplate[0] = "--mutated"
			source := "child"
			if inherit {
				source = "parent"
			}
			if got := providers[source].OptionsSchema[0].FlagTemplate; !reflect.DeepEqual(got, want) {
				t.Errorf("mutation reached source %s: %q", source, got)
			}
			fresh := resolveFlagTemplateProvider(t, "child", providers, "model", "gpt-unlisted-1")
			if got := findOption(fresh.OptionsSchema, "model").FlagTemplate; !reflect.DeepEqual(got, want) {
				t.Errorf("mutation reached fresh resolve: %q", got)
			}
		})
	}
	t.Run("M12_pack_copy", func(t *testing.T) {
		providers := newProviders(false)
		copied := deepCopyProviderSpecs(providers)
		copied["child"].OptionsSchema[0].FlagTemplate[0] = "--mutated"
		if got := providers["child"].OptionsSchema[0].FlagTemplate[0]; got != "--custom-model" {
			t.Errorf("pack copy mutated source template: %q", got)
		}
		fresh := resolveFlagTemplateProvider(t, "child", providers, "model", "gpt-unlisted-1")
		if got := findOption(fresh.OptionsSchema, "model").FlagTemplate[0]; got != "--custom-model" {
			t.Errorf("pack copy mutated fresh resolve: %q", got)
		}
	})
	t.Run("M12_cache_copy", func(t *testing.T) {
		providers := newProviders(false)
		rp := resolveFlagTemplateProvider(t, "child", providers, "model", "gpt-unlisted-1")
		cfg := &City{ResolvedProviders: map[string]ResolvedProvider{"child": *rp}}
		copied, ok := ResolvedProviderCached(cfg, "child")
		if !ok {
			t.Fatal("cached provider missing")
		}
		findOption(copied.OptionsSchema, "model").FlagTemplate[0] = "--mutated"
		if got := findOption(rp.OptionsSchema, "model").FlagTemplate[0]; got != "--custom-model" {
			t.Errorf("cache copy mutated cached template: %q", got)
		}
		fresh, ok := ResolvedProviderCached(cfg, "child")
		if !ok {
			t.Fatal("subsequent cached provider missing")
		}
		if got := findOption(fresh.OptionsSchema, "model").FlagTemplate; got[0] != "--custom-model" {
			t.Errorf("mutation reached subsequent cache lookup: %q", got)
		}
		resolved := resolveFlagTemplateProvider(t, "child", providers, "model", "gpt-unlisted-1")
		if got := findOption(resolved.OptionsSchema, "model").FlagTemplate[0]; got != "--custom-model" {
			t.Errorf("cache copy mutated fresh resolve: %q", got)
		}
	})
	for _, state := range []struct {
		name     string
		template []string
	}{{"omitted", nil}, {"closed", []string{}}, {"open", []string{"--model", "{value}"}}} {
		t.Run("M12_copy_state_"+state.name, func(t *testing.T) {
			spec := ProviderSpec{OptionsSchema: []ProviderOption{{Key: "model", FlagTemplate: state.template}}}
			pack := deepCopyProviderSpec(spec)
			resolved := specToResolved("custom", &spec)
			cached := deepCopyResolvedProvider(*resolved)
			for name, opts := range map[string][]ProviderOption{"pack": pack.OptionsSchema, "resolved": resolved.OptionsSchema, "cache": cached.OptionsSchema} {
				if !reflect.DeepEqual(opts[0].FlagTemplate, state.template) {
					t.Errorf("%s copy template = %#v, want %#v", name, opts[0].FlagTemplate, state.template)
				}
			}
		})
	}
}

func TestProviderFlagTemplateStaysServerSide(t *testing.T) {
	data, err := json.Marshal(ProviderOption{Key: "model", FlagTemplate: []string{"--private-shape", "{value}"}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "flag_template") || strings.Contains(string(data), "--private-shape") || strings.Contains(string(data), "FlagTemplate") {
		t.Errorf("JSON exposed the server-side template: %s", data)
	}
}
