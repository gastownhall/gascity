package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestResolveOptions_ExplicitValues(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
				{Value: "plan", Label: "Plan mode", FlagArgs: []string{"--permission-mode", "plan"}},
			},
		},
		{
			Key: "thinking", Label: "Thinking", Type: "select",
			Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "high", Label: "High", FlagArgs: []string{"--thinking", "high"}},
			},
		},
	}

	args, meta, err := ResolveOptions(schema, map[string]string{
		"permission_mode": "plan",
		"thinking":        "high",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Args must be in schema declaration order (deterministic).
	wantArgs := []string{"--permission-mode", "plan", "--thinking", "high"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q (full: %v)", i, args[i], w, args)
		}
	}

	// Metadata should have explicit choices.
	if meta["opt_permission_mode"] != "plan" {
		t.Errorf("got meta opt_permission_mode=%q, want plan", meta["opt_permission_mode"])
	}
	if meta["opt_thinking"] != "high" {
		t.Errorf("got meta opt_thinking=%q, want high", meta["opt_thinking"])
	}
}

func TestResolveOptions_DefaultsApplied(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
			},
		},
		{
			Key: "thinking", Label: "Thinking", Type: "select",
			Default: "", // empty default — no args injected
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
			},
		},
	}

	args, meta, err := ResolveOptions(schema, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// permission_mode default should inject args.
	if len(args) != 2 || args[0] != "--permission-mode" || args[1] != "auto-edit" {
		t.Errorf("got args=%v, want [--permission-mode auto-edit]", args)
	}

	// Defaults should NOT be in metadata.
	if len(meta) != 0 {
		t.Errorf("got meta=%v, want empty (defaults not persisted)", meta)
	}
}

func TestResolveOptions_EffectiveDefaultsOverrideSchemaDefaults(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
				{Value: "unrestricted", Label: "Bypass permissions", FlagArgs: []string{"--dangerously-skip-permissions"}},
			},
		},
	}

	effectiveDefaults := map[string]string{"permission_mode": "unrestricted"}

	// No user options: should use effective defaults, not schema defaults.
	args, _, err := ResolveOptions(schema, nil, effectiveDefaults)
	if err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{"--dangerously-skip-permissions"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q", i, args[i], w)
		}
	}
}

// Resolved defaults already include the schema's. One they lack gave way to a
// written setting, and the schema default must not bring it back.
func TestResolveOptions_ReplacedDefaultStaysAway(t *testing.T) {
	codex := BuiltinProviders()["codex"]
	args, _, err := ResolveOptions(codex.OptionsSchema, map[string]string{"model": "o3"}, map[string]string{"sandbox": "read-only"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"--model", "o3", "--sandbox", "read-only"}; !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %v, want %v", args, want)
	}
}

func TestReplaceSchemaFlagsStripsCodexAliases(t *testing.T) {
	codex := BuiltinProviders()["codex"]
	defaultArgs := []string{
		"--dangerously-bypass-approvals-and-sandbox",
		"--model", "gpt-5.5",
		"-c", "model_reasoning_effort=xhigh",
	}

	got := ReplaceSchemaFlags(
		`aimux run codex -- -m gpt-5.5 -c 'model_reasoning_effort="xhigh"'`,
		codex.OptionsSchema,
		defaultArgs,
	)

	if strings.Count(got, "gpt-5.5") != 1 {
		t.Fatalf("ReplaceSchemaFlags() = %q, want one model flag", got)
	}
	if strings.Count(got, "model_reasoning_effort") != 1 {
		t.Fatalf("ReplaceSchemaFlags() = %q, want one effort flag", got)
	}
	if !strings.Contains(got, "--model gpt-5.5") {
		t.Fatalf("ReplaceSchemaFlags() = %q, want canonical model flag", got)
	}
	if strings.Contains(got, "-m gpt-5.5") || strings.Contains(got, `model_reasoning_effort=\"xhigh\"`) {
		t.Fatalf("ReplaceSchemaFlags() = %q, retained non-canonical schema flag", got)
	}
}

func TestCollectAllSchemaFlagsUsesDeclaredFlagAliases(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{
					Value:       "opus",
					FlagArgs:    []string{"--model", "opus"},
					FlagAliases: [][]string{{"-m", "opus"}},
				},
			},
		},
	}

	flags := CollectAllSchemaFlags(schema)
	got := StripFlags("agent -m opus --other", flags)

	if got != "agent --other" {
		t.Fatalf("StripFlags() = %q, want alias stripped", got)
	}
}

func TestCollectAllSchemaFlagsDoesNotInferUndeclaredProviderAliases(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "opus", FlagArgs: []string{"--model", "opus"}},
			},
		},
	}

	flags := CollectAllSchemaFlags(schema)
	got := StripFlags("agent -m opus --other", flags)

	if got != "agent -m opus --other" {
		t.Fatalf("StripFlags() = %q, want undeclared alias preserved", got)
	}
}

func TestStripArgsSliceInfersChoiceFromDeclaredAlias(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{
					Value:       "opus",
					FlagArgs:    []string{"--model", "opus"},
					FlagAliases: [][]string{{"-m", "opus"}},
				},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)
	inferred := make(map[string]string)

	got := stripArgsSlice([]string{"run", "-m", "opus", "--other"}, flags, schema, inferred)

	want := []string{"run", "--other"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("stripArgsSlice() = %v, want %v", got, want)
	}
	if inferred["model"] != "opus" {
		t.Fatalf("inferred model = %q, want opus", inferred["model"])
	}
}

func TestResolveOptions_UserOptionOverridesEffectiveDefault(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
				{Value: "plan", Label: "Plan mode", FlagArgs: []string{"--permission-mode", "plan"}},
				{Value: "unrestricted", Label: "Bypass permissions", FlagArgs: []string{"--dangerously-skip-permissions"}},
			},
		},
	}

	effectiveDefaults := map[string]string{"permission_mode": "unrestricted"}

	// User explicitly selects plan -- should override effective default.
	args, meta, err := ResolveOptions(schema, map[string]string{
		"permission_mode": "plan",
	}, effectiveDefaults)
	if err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{"--permission-mode", "plan"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	if meta["opt_permission_mode"] != "plan" {
		t.Errorf("meta should record explicit choice, got %q", meta["opt_permission_mode"])
	}
}

func TestResolveOptions_UnknownOption(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Choices: []OptionChoice{{Value: "a"}}},
	}
	_, _, err := ResolveOptions(schema, map[string]string{"bogus": "val"}, nil)
	if err == nil {
		t.Fatal("expected error for unknown option")
	}
}

func TestResolveOptions_InvalidValue(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "mode", Choices: []OptionChoice{
				{Value: "a", Label: "A"},
				{Value: "b", Label: "B"},
			},
		},
	}
	_, _, err := ResolveOptions(schema, map[string]string{"mode": "c"}, nil)
	if err == nil {
		t.Fatal("expected error for invalid value")
	}
}

func TestResolveOptions_EmptyStringChoice(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "thinking", Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "high", Label: "High", FlagArgs: []string{"--thinking", "high"}},
			},
		},
	}

	// Explicit empty string should be accepted (not rejected as "invalid").
	args, meta, err := ResolveOptions(schema, map[string]string{"thinking": ""}, nil)
	if err != nil {
		t.Fatalf("empty string choice should be valid: %v", err)
	}
	if len(args) != 0 {
		t.Errorf("empty string choice should produce no args, got %v", args)
	}
	if meta["opt_thinking"] != "" {
		t.Errorf("explicit empty choice should be in metadata")
	}
	if _, ok := meta["opt_thinking"]; !ok {
		t.Error("explicit empty choice key should exist in metadata")
	}
}

func TestResolveOptions_NilSchema(t *testing.T) {
	args, meta, err := ResolveOptions(nil, map[string]string{"anything": "val"}, nil)
	if err == nil {
		t.Fatal("expected error for option against nil schema")
	}
	_ = args
	_ = meta
}

func TestResolveExplicitOptions_OnlyExplicit(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
				{Value: "plan", Label: "Plan mode", FlagArgs: []string{"--permission-mode", "plan"}},
			},
		},
		{
			Key: "effort", Label: "Effort", Type: "select",
			Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "high", Label: "High", FlagArgs: []string{"--effort", "high"}},
			},
		},
		{
			Key: "model", Label: "Model", Type: "select",
			Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "opus", Label: "Opus", FlagArgs: []string{"--model", "claude-opus-4-7"}},
			},
		},
	}

	// Only override effort — permission_mode default must NOT be injected.
	args, err := ResolveExplicitOptions(schema, map[string]string{
		"effort": "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"--effort", "high"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q", i, args[i], w)
		}
	}
}

func TestResolveExplicitOptions_EmptyOverrides(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "mode", Default: "auto",
			Choices: []OptionChoice{
				{Value: "auto", FlagArgs: []string{"--mode", "auto"}},
			},
		},
	}
	args, err := ResolveExplicitOptions(schema, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 0 {
		t.Errorf("empty overrides should produce no args, got %v", args)
	}
}

func TestResolveExplicitOptions_UnknownKey(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Choices: []OptionChoice{{Value: "a"}}},
	}
	_, err := ResolveExplicitOptions(schema, map[string]string{"bogus": "val"})
	if err == nil {
		t.Fatal("expected error for unknown option")
	}
	if !strings.Contains(err.Error(), "unknown option") {
		t.Errorf("expected unknown option error, got: %v", err)
	}
}

func TestResolveExplicitOptions_InvalidValue(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Choices: []OptionChoice{{Value: "a"}, {Value: "b"}}},
	}
	_, err := ResolveExplicitOptions(schema, map[string]string{"mode": "c"})
	if err == nil {
		t.Fatal("expected error for invalid value")
	}
}

func TestResolveExplicitOptions_EmptyStringChoice(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "effort", Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "high", Label: "High", FlagArgs: []string{"--effort", "high"}},
			},
		},
	}
	// Explicit empty string should produce no flags (FlagArgs is nil).
	args, err := ResolveExplicitOptions(schema, map[string]string{"effort": ""})
	if err != nil {
		t.Fatalf("empty string choice should be valid: %v", err)
	}
	if len(args) != 0 {
		t.Errorf("empty string choice should produce no args, got %v", args)
	}
}

func TestResolveExplicitOptions_SchemaOrder(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "effort", Choices: []OptionChoice{
				{Value: "high", FlagArgs: []string{"--effort", "high"}},
			},
		},
		{
			Key: "model", Choices: []OptionChoice{
				{Value: "opus", FlagArgs: []string{"--model", "opus"}},
			},
		},
	}
	// Override both in reverse declaration order — args should be in schema order.
	args, err := ResolveExplicitOptions(schema, map[string]string{
		"model":  "opus",
		"effort": "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantArgs := []string{"--effort", "high", "--model", "opus"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q", i, args[i], w)
		}
	}
}

func TestValidateOptionsSchema_ValidDefaults(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Default: "a", Choices: []OptionChoice{{Value: "a"}, {Value: "b"}}},
		{Key: "empty", Default: "", Choices: []OptionChoice{{Value: ""}}},
	}
	if err := ValidateOptionsSchema(schema); err != nil {
		t.Fatalf("valid schema should pass: %v", err)
	}
}

func TestValidateOptionsSchema_InvalidDefault(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Default: "missing", Choices: []OptionChoice{{Value: "a"}}},
	}
	err := ValidateOptionsSchema(schema)
	if err == nil {
		t.Fatal("expected error for invalid default")
	}
	if !strings.Contains(err.Error(), "not a valid choice") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateOptionsSchema_NoDefault(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Default: "", Choices: []OptionChoice{{Value: "a"}}},
	}
	if err := ValidateOptionsSchema(schema); err != nil {
		t.Fatalf("empty default should pass: %v", err)
	}
}

func TestResolveExplicitOptions_SubsetOfOptions(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode", Label: "Permission Mode", Type: "select",
			Default: "auto-edit",
			Choices: []OptionChoice{
				{Value: "auto-edit", Label: "Edit automatically", FlagArgs: []string{"--permission-mode", "auto-edit"}},
				{Value: "plan", Label: "Plan mode", FlagArgs: []string{"--permission-mode", "plan"}},
			},
		},
		{
			Key: "model", Label: "Model", Type: "select",
			Default: "",
			Choices: []OptionChoice{
				{Value: "", Label: "Default", FlagArgs: nil},
				{Value: "opus", Label: "Opus", FlagArgs: []string{"--model", "claude-opus-4-7"}},
			},
		},
	}

	// Only specify model, not permission_mode.
	args, err := ResolveExplicitOptions(schema, map[string]string{"model": "opus"})
	if err != nil {
		t.Fatal(err)
	}

	// Should only return model flags, not permission_mode defaults.
	wantArgs := []string{"--model", "claude-opus-4-7"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q", i, args[i], w)
		}
	}
}

func TestResolveExplicitOptions_InvalidKey(t *testing.T) {
	schema := []ProviderOption{
		{Key: "mode", Choices: []OptionChoice{{Value: "a"}}},
	}
	_, err := ResolveExplicitOptions(schema, map[string]string{"bogus": "val"})
	if err == nil {
		t.Fatal("expected error for unknown option")
	}
}

func TestResolveExplicitOptions_EmptyMap(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "mode", Default: "a",
			Choices: []OptionChoice{
				{Value: "a", FlagArgs: []string{"--mode", "a"}},
			},
		},
	}
	args, err := ResolveExplicitOptions(schema, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if args != nil {
		t.Errorf("expected nil args for empty options, got %v", args)
	}
}

// --- New tests for schema-authoritative defaults ---

func TestComputeEffectiveDefaults_AllThreeLayers(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Default: "auto-edit"},
		{Key: "model", Default: ""},
		{Key: "effort", Default: ""},
	}
	providerDefaults := map[string]string{
		"permission_mode": "unrestricted",
		"model":           "sonnet",
	}
	agentDefaults := map[string]string{
		"model":  "opus",
		"effort": "high",
	}

	result := ComputeEffectiveDefaults(schema, providerDefaults, agentDefaults)

	// permission_mode: schema=auto-edit, provider=unrestricted -> unrestricted
	if result["permission_mode"] != "unrestricted" {
		t.Errorf("permission_mode: got %q, want unrestricted", result["permission_mode"])
	}
	// model: schema="", provider=sonnet, agent=opus -> opus (agent wins)
	if result["model"] != "opus" {
		t.Errorf("model: got %q, want opus", result["model"])
	}
	// effort: schema="", agent=high -> high
	if result["effort"] != "high" {
		t.Errorf("effort: got %q, want high", result["effort"])
	}
}

func TestComputeEffectiveDefaults_SchemaOnly(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Default: "auto-edit"},
		{Key: "model", Default: ""},
	}

	result := ComputeEffectiveDefaults(schema, nil, nil)

	if result["permission_mode"] != "auto-edit" {
		t.Errorf("permission_mode: got %q, want auto-edit", result["permission_mode"])
	}
	if result["model"] != "" {
		t.Errorf("model: got %q, want empty", result["model"])
	}
}

func TestComputeEffectiveDefaults_ProviderOverridesSchema(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Default: "auto-edit"},
	}
	providerDefaults := map[string]string{
		"permission_mode": "unrestricted",
	}

	result := ComputeEffectiveDefaults(schema, providerDefaults, nil)

	if result["permission_mode"] != "unrestricted" {
		t.Errorf("permission_mode: got %q, want unrestricted", result["permission_mode"])
	}
}

func TestResolveDefaultArgs_ClaudeSchema(t *testing.T) {
	builtins := BuiltinProviders()
	claude := builtins["claude"]

	rp := &ResolvedProvider{
		OptionsSchema:     claude.OptionsSchema,
		EffectiveDefaults: ComputeEffectiveDefaults(claude.OptionsSchema, claude.OptionDefaults, nil),
	}

	args := rp.ResolveDefaultArgs()

	// Claude effective defaults: permission_mode=unrestricted, effort=max (from OptionDefaults).
	// Should produce --dangerously-skip-permissions --effort max.
	wantArgs := []string{"--dangerously-skip-permissions", "--effort", "max"}
	if len(args) != len(wantArgs) {
		t.Fatalf("got args=%v, want %v", args, wantArgs)
	}
	for i, w := range wantArgs {
		if args[i] != w {
			t.Errorf("args[%d]=%q, want %q", i, args[i], w)
		}
	}
}

func TestResolveDefaultArgs_EmptyDefaults(t *testing.T) {
	rp := &ResolvedProvider{
		OptionsSchema: []ProviderOption{
			{Key: "model", Default: "", Choices: []OptionChoice{
				{Value: "", FlagArgs: nil},
				{Value: "opus", FlagArgs: []string{"--model", "opus"}},
			}},
		},
		EffectiveDefaults: map[string]string{},
	}

	args := rp.ResolveDefaultArgs()
	if len(args) != 0 {
		t.Errorf("empty defaults should produce no args, got %v", args)
	}
}

func TestStripArgsSlice_BasicStripping(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-skip-permissions"}},
				{Value: "auto-edit", FlagArgs: []string{"--permission-mode", "auto-edit"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)

	args := []string{"--dangerously-skip-permissions", "--other-flag"}
	inferDefaults := make(map[string]string)
	result := stripArgsSlice(args, flags, schema, inferDefaults)

	if len(result) != 1 || result[0] != "--other-flag" {
		t.Errorf("got %v, want [--other-flag]", result)
	}
	// Should infer unrestricted from the stripped flag.
	if inferDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("inferred permission_mode: got %q, want unrestricted", inferDefaults["permission_mode"])
	}
}

func TestStripArgsSlice_MultiTokenFlag(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "auto-edit", FlagArgs: []string{"--permission-mode", "auto-edit"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)

	args := []string{"--permission-mode", "auto-edit", "--other"}
	inferDefaults := make(map[string]string)
	result := stripArgsSlice(args, flags, schema, inferDefaults)

	if len(result) != 1 || result[0] != "--other" {
		t.Errorf("got %v, want [--other]", result)
	}
	if inferDefaults["permission_mode"] != "auto-edit" {
		t.Errorf("inferred permission_mode: got %q, want auto-edit", inferDefaults["permission_mode"])
	}
}

func TestStripArgsSlice_ExplicitArgsOverrideExistingDefault(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-skip-permissions"}},
				{Value: "plan", FlagArgs: []string{"--permission-mode", "plan"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)

	args := []string{"--dangerously-skip-permissions"}
	// Pre-populate with an inherited default. The explicit arg is the leaf
	// provider layer and should override it.
	inferDefaults := map[string]string{"permission_mode": "plan"}
	result := stripArgsSlice(args, flags, schema, inferDefaults)

	if len(result) != 0 {
		t.Errorf("got %v, want []", result)
	}
	if result == nil {
		t.Fatal("stripArgsSlice returned nil; want non-nil empty slice for explicit args that strip to zero")
	}
	if inferDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("inferred permission_mode: got %q, want unrestricted", inferDefaults["permission_mode"])
	}
}

// completeResumeCommandDefaults completes command for a provider without
// permission flags of its own: every option passes the args of its default.
func completeResumeCommandDefaults(command, resumeFlag, resumeStyle string, schema []ProviderOption, defaults map[string]string) string {
	rp := ResolvedProvider{ResumeCommand: command, ResumeFlag: resumeFlag, ResumeStyle: resumeStyle, OptionsSchema: schema}
	completed, _ := rp.composeResume(&optionDecision{values: defaults}, false)
	return completed
}

func TestCompleteResumeCommandDefaultsTreatsCustomFlagValueAsPresent(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "opus", FlagArgs: []string{"--model", "claude-opus-4-7"}, FlagAliases: [][]string{{"-m", "claude-opus-4-7"}}},
			},
		},
	}
	defaults := map[string]string{"model": "opus"}

	got := completeResumeCommandDefaults(
		"claude --resume {{.SessionKey}} --model claude-future-5",
		"--resume",
		"flag",
		schema,
		defaults,
	)
	want := "claude --resume {{.SessionKey}} --model claude-future-5"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestCompleteResumeCommandDefaultsTreatsCompoundFlagPrefixAsPresent(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "effort",
			Choices: []OptionChoice{
				{Value: "high", FlagArgs: []string{"-c", "model_reasoning_effort=high"}},
			},
		},
	}
	defaults := map[string]string{"effort": "high"}

	got := completeResumeCommandDefaults(
		"codex resume {{.SessionKey}} -c model_reasoning_effort=experimental",
		"resume",
		"subcommand",
		schema,
		defaults,
	)
	want := "codex resume {{.SessionKey}} -c model_reasoning_effort=experimental"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestCompleteResumeCommandDefaultsFlagStyleAppendsDefaults(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "opus", FlagArgs: []string{"--model", "claude-opus-4-7"}},
			},
		},
	}
	defaults := map[string]string{"model": "opus"}

	got := completeResumeCommandDefaults(
		"claude --resume {{.SessionKey}} --dangerously-skip-permissions",
		"--resume",
		"flag",
		schema,
		defaults,
	)
	want := "claude --resume {{.SessionKey}} --dangerously-skip-permissions --model claude-opus-4-7"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestCompleteResumeCommandDefaultsDoesNotTreatOverlappingSandboxAsPermissionMode(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
		{
			Key: "sandbox",
			Choices: []OptionChoice{
				{Value: "read-only", FlagArgs: []string{"--sandbox", "read-only"}},
			},
		},
	}
	defaults := map[string]string{
		"permission_mode": "unrestricted",
		"sandbox":         "read-only",
	}

	got := completeResumeCommandDefaults(
		"codex resume {{.SessionKey}} --sandbox read-only",
		"resume",
		"subcommand",
		schema,
		defaults,
	)
	want := "codex resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}} --sandbox read-only"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestCompleteResumeCommandDefaultsDoesNotTreatBareMultiTokenFlagAsPresent(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
	}
	defaults := map[string]string{"permission_mode": "unrestricted"}

	got := completeResumeCommandDefaults(
		"codex resume {{.SessionKey}} --ask-for-approval",
		"resume",
		"subcommand",
		schema,
		defaults,
	)
	want := "codex resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}} --ask-for-approval"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestStripArgsSlice_PartialOverlap_CodexSuggest(t *testing.T) {
	// A legacy codex-shaped schema (the retired untrusted spelling, kept as
	// mechanism test data) gives "suggest" a multi-flag FlagArgs:
	//   ["--ask-for-approval", "untrusted", "--sandbox", "read-only"]
	// After splitFlagArgs, this becomes two groups:
	//   ["--ask-for-approval", "untrusted"] and ["--sandbox", "read-only"]
	// If a user has only --sandbox read-only in args, it should be stripped.
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)

	args := []string{"--sandbox", "read-only", "--other"}
	result := stripArgsSlice(args, flags, schema, nil)

	if len(result) != 1 || result[0] != "--other" {
		t.Errorf("partial multi-flag should be stripped, got %v, want [--other]", result)
	}
}

func TestStripArgsSliceInfersLongestOverlappingCodexChoice(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
		{
			Key: "sandbox",
			Choices: []OptionChoice{
				{Value: "read-only", FlagArgs: []string{"--sandbox", "read-only"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)
	inferDefaults := map[string]string{"permission_mode": "unrestricted"}

	result := stripArgsSlice(
		[]string{"run", "codex", "--", "--ask-for-approval", "untrusted", "--sandbox", "read-only", "--other"},
		flags,
		schema,
		inferDefaults,
	)

	want := []string{"run", "codex", "--", "--other"}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("stripArgsSlice() = %v, want %v", result, want)
	}
	if got := inferDefaults["permission_mode"]; got != "suggest" {
		t.Fatalf("inferred permission_mode = %q, want suggest", got)
	}
	if _, ok := inferDefaults["sandbox"]; ok {
		t.Fatalf("inferred overlapping sandbox default = %q, want no separate sandbox default", inferDefaults["sandbox"])
	}
}

func TestStripArgsSliceInfersCodexSuggestFromReversedGroups(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
		{
			Key: "sandbox",
			Choices: []OptionChoice{
				{Value: "read-only", FlagArgs: []string{"--sandbox", "read-only"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)
	inferDefaults := map[string]string{"permission_mode": "unrestricted"}

	result := stripArgsSlice(
		[]string{"--sandbox", "read-only", "--ask-for-approval", "untrusted", "--other"},
		flags,
		schema,
		inferDefaults,
	)

	want := []string{"--other"}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("stripArgsSlice() = %v, want %v", result, want)
	}
	if got := inferDefaults["permission_mode"]; got != "suggest" {
		t.Fatalf("inferred permission_mode = %q, want suggest", got)
	}
	if _, ok := inferDefaults["sandbox"]; ok {
		t.Fatalf("inferred overlapping sandbox default = %q, want no separate sandbox default", inferDefaults["sandbox"])
	}
}

func TestStripArgsSliceInfersCodexSuggestFromSeparatedGroups(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "permission_mode",
			Choices: []OptionChoice{
				{Value: "suggest", FlagArgs: []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}},
				{Value: "unrestricted", FlagArgs: []string{"--dangerously-bypass-approvals-and-sandbox"}},
			},
		},
		{
			Key: "sandbox",
			Choices: []OptionChoice{
				{Value: "read-only", FlagArgs: []string{"--sandbox", "read-only"}},
			},
		},
	}
	flags := CollectAllSchemaFlags(schema)
	inferDefaults := map[string]string{"permission_mode": "unrestricted"}

	result := stripArgsSlice(
		[]string{"--ask-for-approval", "untrusted", "--profile", "safe", "--sandbox", "read-only"},
		flags,
		schema,
		inferDefaults,
	)

	want := []string{"--profile", "safe"}
	if !reflect.DeepEqual(result, want) {
		t.Fatalf("stripArgsSlice() = %v, want %v", result, want)
	}
	if got := inferDefaults["permission_mode"]; got != "suggest" {
		t.Fatalf("inferred permission_mode = %q, want suggest", got)
	}
	if _, ok := inferDefaults["sandbox"]; ok {
		t.Fatalf("inferred overlapping sandbox default = %q, want no separate sandbox default", inferDefaults["sandbox"])
	}
}

func TestCompleteResumeCommandDefaultsSubcommandOrdersMultipleMissingDefaults(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "gpt-5.3-codex", FlagArgs: []string{"--model", "gpt-5.3-codex"}},
			},
		},
		{
			Key: "effort",
			Choices: []OptionChoice{
				{Value: "medium", FlagArgs: []string{"-c", "model_reasoning_effort=medium"}},
			},
		},
	}
	defaults := map[string]string{
		"model":  "gpt-5.3-codex",
		"effort": "medium",
	}

	got := completeResumeCommandDefaults(
		"codex resume {{.SessionKey}}",
		"resume",
		"subcommand",
		schema,
		defaults,
	)
	want := "codex resume --model gpt-5.3-codex -c model_reasoning_effort=medium {{.SessionKey}}"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestCompleteResumeCommandDefaultsSubcommandUsesSessionResumeToken(t *testing.T) {
	schema := []ProviderOption{
		{
			Key: "model",
			Choices: []OptionChoice{
				{Value: "gpt-5.3-codex", FlagArgs: []string{"--model", "gpt-5.3-codex"}},
			},
		},
	}
	defaults := map[string]string{"model": "gpt-5.3-codex"}

	got := completeResumeCommandDefaults(
		"aimux run resume codex -- resume {{.SessionKey}}",
		"resume",
		"subcommand",
		schema,
		defaults,
	)
	want := "aimux run resume codex -- resume --model gpt-5.3-codex {{.SessionKey}}"
	if got != want {
		t.Fatalf("completeResumeCommandDefaults() = %q, want %q", got, want)
	}
}

func TestSplitFlagArgs_MultiFlag(t *testing.T) {
	args := []string{"--ask-for-approval", "untrusted", "--sandbox", "read-only"}
	groups := splitFlagArgs(args)

	if len(groups) != 2 {
		t.Fatalf("got %d groups, want 2: %v", len(groups), groups)
	}
	if len(groups[0]) != 2 || groups[0][0] != "--ask-for-approval" || groups[0][1] != "untrusted" {
		t.Errorf("group 0: got %v, want [--ask-for-approval untrusted]", groups[0])
	}
	if len(groups[1]) != 2 || groups[1][0] != "--sandbox" || groups[1][1] != "read-only" {
		t.Errorf("group 1: got %v, want [--sandbox read-only]", groups[1])
	}
}

func TestSplitFlagArgs_SingleFlag(t *testing.T) {
	args := []string{"--full-auto"}
	groups := splitFlagArgs(args)

	if len(groups) != 1 {
		t.Fatalf("got %d groups, want 1: %v", len(groups), groups)
	}
	if len(groups[0]) != 1 || groups[0][0] != "--full-auto" {
		t.Errorf("group 0: got %v, want [--full-auto]", groups[0])
	}
}

func TestSplitFlagArgs_Empty(t *testing.T) {
	groups := splitFlagArgs(nil)
	if groups != nil {
		t.Errorf("nil input should return nil, got %v", groups)
	}
}

func TestBuiltinProviders_ClaudeHasNilArgsAndOptionDefaults(t *testing.T) {
	builtins := BuiltinProviders()
	claude := builtins["claude"]

	if claude.Args != nil {
		t.Errorf("claude Args should be nil, got %v", claude.Args)
	}
	if claude.OptionDefaults == nil {
		t.Fatal("claude OptionDefaults should not be nil")
	}
	if claude.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("claude OptionDefaults[permission_mode] = %q, want unrestricted",
			claude.OptionDefaults["permission_mode"])
	}
}

func TestBuiltinProviders_CodexHasNilArgsAndOptionDefaults(t *testing.T) {
	builtins := BuiltinProviders()
	codex := builtins["codex"]

	if codex.Args != nil {
		t.Errorf("codex Args should be nil, got %v", codex.Args)
	}
	if codex.OptionDefaults == nil {
		t.Fatal("codex OptionDefaults should not be nil")
	}
	if codex.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("codex OptionDefaults[permission_mode] = %q, want unrestricted",
			codex.OptionDefaults["permission_mode"])
	}
	// Model and effort are left to the user's Codex config unless chosen.
	for _, key := range []string{"model", "effort"} {
		if v, ok := codex.OptionDefaults[key]; ok {
			t.Errorf("codex OptionDefaults[%s] = %q, want unset", key, v)
		}
	}
	if !schemaHasChoice(codex.OptionsSchema, "model", "gpt-5.5") {
		t.Error("codex OptionsSchema missing model choice gpt-5.5")
	}
}

func TestBuiltinProviders_GeminiHasNilArgsAndOptionDefaults(t *testing.T) {
	builtins := BuiltinProviders()
	gemini := builtins["gemini"]

	if gemini.Args != nil {
		t.Errorf("gemini Args should be nil, got %v", gemini.Args)
	}
	if gemini.OptionDefaults == nil {
		t.Fatal("gemini OptionDefaults should not be nil")
	}
	if gemini.OptionDefaults["permission_mode"] != "unrestricted" {
		t.Errorf("gemini OptionDefaults[permission_mode] = %q, want unrestricted",
			gemini.OptionDefaults["permission_mode"])
	}
}

func TestBuiltinProviders_OpenCodeHasModelOptions(t *testing.T) {
	builtins := BuiltinProviders()
	opencode := builtins["opencode"]

	tests := []struct {
		name  string
		model string
		args  []string
	}{
		{name: "Default"},
		{name: "DeepSeek V4.1 Flash Free", model: "opencode/deepseek-v4.1-flash-free", args: []string{"--model", "opencode/deepseek-v4.1-flash-free"}},
		{name: "Nemotron 3.5 Super VL Free", model: "opencode/nemotron-3.5-super-vl-free", args: []string{"--model", "opencode/nemotron-3.5-super-vl-free"}},
		{name: "Big Pickle", model: "opencode/big-pickle", args: []string{"--model", "opencode/big-pickle"}},
	}

	// The menu is exactly the table, in order: a retired id left in the
	// preset must fail here even though every listed id is present.
	var want, got []OptionChoice
	for _, tt := range tests {
		want = append(want, OptionChoice{Value: tt.model, Label: tt.name})
	}
	for _, opt := range opencode.OptionsSchema {
		if opt.Key != "model" {
			continue
		}
		for _, choice := range opt.Choices {
			got = append(got, OptionChoice{Value: choice.Value, Label: choice.Label})
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("opencode model choices (value, label) = %+v, want %+v", got, want)
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !schemaHasChoice(opencode.OptionsSchema, "model", tt.model) {
				t.Fatalf("opencode OptionsSchema missing model choice %q", tt.model)
			}
			args, metadata, err := ResolveOptions(opencode.OptionsSchema, map[string]string{
				"model": tt.model,
			}, nil)
			if err != nil {
				t.Fatalf("ResolveOptions(opencode model %q): %v", tt.model, err)
			}
			if !reflect.DeepEqual(args, tt.args) {
				t.Fatalf("model args = %v, want %v", args, tt.args)
			}
			if metadata["opt_model"] != tt.model {
				t.Fatalf("metadata[opt_model] = %q, want %q", metadata["opt_model"], tt.model)
			}

			if tt.model == "" {
				return
			}
			legacy := normalizeProviderLayerArgsForSchema(ProviderSpec{
				Args: []string{"-m", tt.model},
			}, opencode.OptionsSchema)
			if len(legacy.Args) != 0 {
				t.Fatalf("normalized legacy args = %v, want empty", legacy.Args)
			}
			if legacy.OptionDefaults["model"] != tt.model {
				t.Fatalf("inferred model = %q, want %q", legacy.OptionDefaults["model"], tt.model)
			}
		})
	}
}

// TestResolveProviderChain_OpenCodeLegacyModelArgFoldsCuratedChoice checks
// that a provider layered on builtin:opencode with the legacy "-m <id>" arg
// for a curated Zen model launches with "--model <id>" and no raw args.
func TestResolveProviderChain_OpenCodeLegacyModelArgFoldsCuratedChoice(t *testing.T) {
	for _, model := range []string{
		"opencode/deepseek-v4.1-flash-free",
		"opencode/nemotron-3.5-super-vl-free",
	} {
		t.Run(model, func(t *testing.T) {
			leaf := ProviderSpec{Base: basePtr("builtin:opencode"), Args: []string{"-m", model}}
			resolved, err := ResolveProviderChain("opencode-free", leaf, map[string]ProviderSpec{})
			if err != nil {
				t.Fatalf("ResolveProviderChain: %v", err)
			}
			if len(resolved.Args) != 0 {
				t.Errorf("resolved Args = %v, want empty: the legacy -m flag must fold into option_defaults", resolved.Args)
			}
			if resolved.EffectiveDefaults["model"] != model {
				t.Errorf("resolved EffectiveDefaults[model] = %q, want %q", resolved.EffectiveDefaults["model"], model)
			}
			args, _, err := ResolveOptions(resolved.OptionsSchema, nil, resolved.EffectiveDefaults)
			if err != nil {
				t.Fatalf("ResolveOptions: %v", err)
			}
			if want := []string{"--model", model}; !reflect.DeepEqual(args, want) {
				t.Errorf("ResolveOptions args = %v, want %v", args, want)
			}
		})
	}
}

func TestValidateOptionDefaults_Valid(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Choices: []OptionChoice{
			{Value: "auto-edit"}, {Value: "unrestricted"},
		}},
	}
	err := ValidateOptionDefaults(schema, map[string]string{"permission_mode": "unrestricted"})
	if err != nil {
		t.Fatalf("valid defaults should pass: %v", err)
	}
}

func TestValidateOptionDefaults_UnknownKey(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Choices: []OptionChoice{{Value: "auto-edit"}}},
	}
	err := ValidateOptionDefaults(schema, map[string]string{"bogus": "val"})
	if err == nil {
		t.Fatal("expected error for unknown key")
	}
	if !strings.Contains(err.Error(), "not in the options schema") {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestValidateOptionDefaults_InvalidValue(t *testing.T) {
	schema := []ProviderOption{
		{Key: "permission_mode", Choices: []OptionChoice{{Value: "auto-edit"}}},
	}
	err := ValidateOptionDefaults(schema, map[string]string{"permission_mode": "typo"})
	if err == nil {
		t.Fatal("expected error for invalid value")
	}
	if !strings.Contains(err.Error(), "not a valid choice") {
		t.Errorf("unexpected error: %v", err)
	}
}

func schemaHasChoice(schema []ProviderOption, key, value string) bool {
	for _, opt := range schema {
		if opt.Key != key {
			continue
		}
		for _, choice := range opt.Choices {
			if choice.Value == value {
				return true
			}
		}
	}
	return false
}

// TestResolveClaudeCanonicalModelIDsThroughResolvers drives the real builtin
// claude schema through both resolver entry points with the canonical provider
// model IDs operators actually pin in agent.toml.
//
// This is the path that failed in ra-jbbv0, and the enum tests in
// internal/worker/builtin do not reach it: they inspect the Choices table
// directly, while the incident's two failure surfaces are both here.
// ResolveExplicitOptions rejects an out-of-enum value outright ("invalid value
// for model: claude-opus-5"), which left four named sessions unwakeable;
// ResolveOptions instead finds no choice, skips the FlagArgs append behind its
// choice != nil guard, and silently emits no --model at all, which left a whole
// city running the provider default while `gc config show` still reported the
// pin. Both are asserted here so a future edit to the enum cannot regress
// either one unnoticed.
func TestResolveClaudeCanonicalModelIDsThroughResolvers(t *testing.T) {
	schema := BuiltinProviders()["claude"].OptionsSchema
	if len(schema) == 0 {
		t.Fatal("builtin claude provider has no OptionsSchema")
	}

	for _, model := range []string{
		"claude-opus-5",
		"claude-opus-5[1m]",
		"claude-sonnet-5",
		"claude-fable-5",
	} {
		t.Run(model, func(t *testing.T) {
			want := []string{"--model", model}

			args, _, err := ResolveOptions(schema, map[string]string{"model": model}, nil)
			if err != nil {
				t.Fatalf("ResolveOptions(model=%q) error = %v, want nil", model, err)
			}
			if !containsArgPair(args, want) {
				t.Errorf("ResolveOptions(model=%q) args = %v, want to contain %v", model, args, want)
			}

			explicit, err := ResolveExplicitOptions(schema, map[string]string{"model": model})
			if err != nil {
				t.Fatalf("ResolveExplicitOptions(model=%q) error = %v, want nil", model, err)
			}
			if !containsArgPair(explicit, want) {
				t.Errorf("ResolveExplicitOptions(model=%q) args = %v, want to contain %v", model, explicit, want)
			}
		})
	}
}

// containsArgPair reports whether args contains pair as an adjacent subsequence.
func containsArgPair(args []string, pair []string) bool {
	for i := 0; i+len(pair) <= len(args); i++ {
		match := true
		for j, want := range pair {
			if args[i+j] != want {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func TestFormatACPOmittedArgs(t *testing.T) {
	got := FormatACPOmittedArgs("rig/worker", "opencode-local", "opencode acp", []string{"-m", "acme/model x"})
	for _, want := range []string{
		"WARNING:",
		`agent "rig/worker"`,
		`provider "opencode-local"`,
		`"opencode acp"`,
		`-m 'acme/model x'`,
		"acp_args",
		`session = "tmux"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("FormatACPOmittedArgs() = %q, missing %q", got, want)
		}
	}
	if strings.Contains(got, "\n") {
		t.Errorf("FormatACPOmittedArgs() = %q, want a single line", got)
	}
	if blank := FormatACPOmittedArgs(" ", "", "opencode acp", []string{"-m"}); !strings.Contains(blank, `agent "(unknown)"`) || !strings.Contains(blank, `provider "(unknown)"`) {
		t.Errorf("FormatACPOmittedArgs() with blank names = %q, want (unknown) placeholders", blank)
	}
}
