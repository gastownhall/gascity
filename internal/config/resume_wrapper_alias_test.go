package config

import (
	"strings"
	"testing"
)

type resumeWrapperAliasCase struct {
	name, family, command, resume, model, permission string
	args                                             []string
	custom                                           bool
}

func resumeWrapperAliasCases() []resumeWrapperAliasCase {
	return []resumeWrapperAliasCase{
		{name: "codex args", family: "codex", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod resume {{.SessionKey}}", model: "o3"},
		{name: "codex redirect", family: "codex", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: `python3 -m wrapper_mod resume {{.SessionKey}} 2>>"$HOME/a b"`, model: "o3"},
		{name: "codex command string", family: "codex", command: "python3 -m wrapper_mod", resume: "python3 -m wrapper_mod resume {{.SessionKey}}", model: "o3"},
		{name: "program after module", family: "codex", command: "python3", args: []string{"-m", "wrapper_mod", "codex"}, resume: "python3 -m wrapper_mod codex resume {{.SessionKey}}", model: "o3"},
		{name: "module named codex", family: "codex", command: "python3", args: []string{"-m", "codex"}, resume: "python3 -m codex resume {{.SessionKey}}", model: "o3"},
		{name: "quoted shell launcher", family: "codex", command: "bash", args: []string{"-lc", "python3 -m wrapper_mod codex"}, resume: `bash -lc 'python3 -m wrapper_mod codex resume {{.SessionKey}}'`, model: "o3"},
		{name: "quoted launch with plain resume", family: "codex", command: "bash", args: []string{"-lc", "python3 -m wrapper_mod"}, resume: "python3 -m wrapper_mod resume {{.SessionKey}}", model: "o3"},
		{name: "full path with changed module", family: "codex", command: "/usr/bin/python3", args: []string{"-m", "launch_mod"}, resume: "python3 -m resume_mod resume {{.SessionKey}}", model: "o3"},
		{name: "unnamed ambiguity workaround names provider", family: "codex", command: "python3", args: []string{"-u", "-m", "launch_mod"}, resume: "python3 -m resume_mod codex resume {{.SessionKey}}", model: "o3"},
		{name: "unnamed ambiguity workaround explicit model", family: "codex", command: "python3", args: []string{"-u", "-m", "launch_mod"}, resume: "python3 -m resume_mod resume --model o3 {{.SessionKey}}", model: "o3"},
		{name: "interpreter basename", family: "codex", command: "/usr/bin/python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod resume {{.SessionKey}}", model: "o3"},
		{name: "module changed", family: "codex", command: "python3", args: []string{"-m", "launch_mod"}, resume: "python3 -m resume_mod resume {{.SessionKey}}", model: "o3"},
		{name: "module only on resume before program", family: "codex", command: "codex-wrapper", resume: "python3 -m resume_mod codex resume {{.SessionKey}}", model: "o3"},
		{name: "claude wrapper", family: "claude", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod --resume {{.SessionKey}}", model: "opus"},
		{name: "gemini wrapper", family: "gemini", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod --resume {{.SessionKey}}", model: "gemini-2.5-pro"},
		{name: "custom schema without profile", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod --resume {{.SessionKey}}", model: "custom-model", custom: true},
		{name: "codex suggest", family: "codex", command: "python3", args: []string{"-m", "wrapper_mod", "codex"}, resume: "python3 -m wrapper_mod codex resume {{.SessionKey}}", model: "o3", permission: "suggest"},
		{name: "claude plan", family: "claude", command: "python3", args: []string{"-m", "wrapper_mod", "claude"}, resume: "python3 -m wrapper_mod claude --resume {{.SessionKey}}", model: "opus", permission: "plan"},
		{name: "no configured model", family: "codex", command: "python3", args: []string{"-m", "wrapper_mod"}, resume: "python3 -m wrapper_mod resume {{.SessionKey}}"},
		{name: "unlisted program literal", family: "codex", command: "codex", resume: "codex -m U resume {{.SessionKey}}", model: "o3"},
		{name: "unlisted unknown program literal", family: "codex", command: "codex-wrapper", resume: "codex-wrapper -m U resume {{.SessionKey}}", model: "o3"},
		{name: "unlisted literal after terminator", family: "codex", command: "aimux", args: []string{"run", "codex"}, resume: "aimux run codex -- -m U resume {{.SessionKey}}", model: "o3"},
		// No known provider program and no matching launch-word ownership.
		// The ruled workaround is to name the program or write --model in resume.
		{name: "unsupported unnamed mismatched wrapper", family: "codex", command: "python3", args: []string{"-u", "-m", "launch_mod"}, resume: "python3 -m resume_mod resume {{.SessionKey}}", model: "o3"},
		// The launch already contains two selectors; this is not native-validity proof.
		{name: "already invalid launch gains same default on resume", family: "codex", command: "codex", args: []string{"-m", "U"}, resume: "codex -m U resume {{.SessionKey}}", model: "o3"},
		{name: "listed alias stays present", family: "codex", command: "codex", resume: "codex -m o4-mini resume {{.SessionKey}}", model: "o3"},
		{name: "canonical flag shape stays present", family: "codex", command: "codex", resume: "codex --model o4-mini resume {{.SessionKey}}", model: "o3"},
	}
}

func resolveResumeWrapperAliasCase(t *testing.T, tc resumeWrapperAliasCase) (*ResolvedProvider, map[string]ProviderSpec) {
	t.Helper()
	spec := ProviderSpec{Command: tc.command, Args: tc.args, ResumeCommand: tc.resume, OptionDefaults: map[string]string{}}
	if tc.custom {
		spec.Base = basePtr("")
		spec.OptionsSchema = []ProviderOption{{Key: "model", Default: "custom-model", Choices: []OptionChoice{{Value: "custom-model", FlagArgs: []string{"--model", "custom-model"}, FlagAliases: [][]string{{"-m", "custom-model"}}}}}}
	} else {
		spec.Base = basePtr("builtin:" + tc.family)
	}
	if tc.model != "" {
		spec.OptionDefaults["model"] = tc.model
	}
	if tc.permission != "" {
		spec.OptionDefaults["permission_mode"] = tc.permission
	}
	providers := map[string]ProviderSpec{"wrapper": spec}
	rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "wrapper"}, nil, providers, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	return rp, providers
}

// Launch/template bytes were measured on main f085dde4f156; only the ruled
// no-pick resumes gain their configured model. The protected literal and
// ambiguous-wrapper cases intentionally retain their current behavior.
var resumeWrapperAliasExpected = map[string][3]string{
	"codex args":                                          {"python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"codex redirect":                                      {"python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod resume {{.SessionKey}} 2>>\"$HOME/a b\" --dangerously-bypass-approvals-and-sandbox --model o3"},
	"codex command string":                                {"python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"program after module":                                {"python3 -m wrapper_mod codex --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod codex --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod codex resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"module named codex":                                  {"python3 -m codex --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m codex --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m codex resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"quoted shell launcher":                               {"bash -lc 'python3 -m wrapper_mod codex' --dangerously-bypass-approvals-and-sandbox --model o3", "bash -lc 'python3 -m wrapper_mod codex' --dangerously-bypass-approvals-and-sandbox --model o3", "bash -lc 'python3 -m wrapper_mod codex resume {{.SessionKey}}' --dangerously-bypass-approvals-and-sandbox --model o3"},
	"quoted launch with plain resume":                     {"bash -lc 'python3 -m wrapper_mod' --dangerously-bypass-approvals-and-sandbox --model o3", "bash -lc 'python3 -m wrapper_mod' --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"full path with changed module":                       {"/usr/bin/python3 -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "/usr/bin/python3 -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"unnamed ambiguity workaround names provider":         {"python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod codex resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"unnamed ambiguity workaround explicit model":         {"python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"interpreter basename":                                {"/usr/bin/python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "/usr/bin/python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m wrapper_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"module changed":                                      {"python3 -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"module only on resume before program":                {"codex-wrapper --dangerously-bypass-approvals-and-sandbox --model o3", "codex-wrapper --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod codex resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"claude wrapper":                                      {"python3 -m wrapper_mod --dangerously-skip-permissions --effort max --model claude-opus-4-8", "python3 -m wrapper_mod --dangerously-skip-permissions --effort max --model claude-opus-4-8", "python3 -m wrapper_mod --resume {{.SessionKey}} --dangerously-skip-permissions --effort max --model claude-opus-4-8"},
	"gemini wrapper":                                      {"python3 -m wrapper_mod --approval-mode yolo --model gemini-2.5-pro", "python3 -m wrapper_mod --approval-mode yolo --model gemini-2.5-pro", "python3 -m wrapper_mod --resume {{.SessionKey}} --approval-mode yolo --model gemini-2.5-pro"},
	"custom schema without profile":                       {"python3 -m wrapper_mod --model custom-model", "python3 -m wrapper_mod --model custom-model", "python3 -m wrapper_mod --resume {{.SessionKey}} --model custom-model"},
	"codex suggest":                                       {"python3 -m wrapper_mod codex --ask-for-approval on-request --sandbox read-only --model o3", "python3 -m wrapper_mod codex --ask-for-approval on-request --sandbox read-only --model o3", "python3 -m wrapper_mod codex resume --ask-for-approval on-request --sandbox read-only --model o3 {{.SessionKey}}"},
	"claude plan":                                         {"python3 -m wrapper_mod claude --permission-mode plan --effort max --model claude-opus-4-8", "python3 -m wrapper_mod claude --permission-mode plan --effort max --model claude-opus-4-8", "python3 -m wrapper_mod claude --resume {{.SessionKey}} --permission-mode plan --effort max --model claude-opus-4-8"},
	"no configured model":                                 {"python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox", "python3 -m wrapper_mod --dangerously-bypass-approvals-and-sandbox", "python3 -m wrapper_mod resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"unlisted program literal":                            {"codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex -m U resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"unlisted unknown program literal":                    {"codex-wrapper --dangerously-bypass-approvals-and-sandbox --model o3", "codex-wrapper --dangerously-bypass-approvals-and-sandbox --model o3", "codex-wrapper -m U resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"unlisted literal after terminator":                   {"aimux run codex --dangerously-bypass-approvals-and-sandbox --model o3", "aimux run codex --dangerously-bypass-approvals-and-sandbox --model o3", "aimux run codex -- -m U resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"unsupported unnamed mismatched wrapper":              {"python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -u -m launch_mod --dangerously-bypass-approvals-and-sandbox --model o3", "python3 -m resume_mod resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"already invalid launch gains same default on resume": {"codex -m U --dangerously-bypass-approvals-and-sandbox --model o3", "codex -m U --dangerously-bypass-approvals-and-sandbox --model o3", "codex -m U resume --dangerously-bypass-approvals-and-sandbox --model o3 {{.SessionKey}}"},
	"listed alias stays present":                          {"codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex -m o4-mini resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
	"canonical flag shape stays present":                  {"codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex --dangerously-bypass-approvals-and-sandbox --model o3", "codex --model o4-mini resume --dangerously-bypass-approvals-and-sandbox {{.SessionKey}}"},
}

func TestResumeWrapperAliasOwnership(t *testing.T) {
	for _, tc := range resumeWrapperAliasCases() {
		t.Run(tc.name, func(t *testing.T) {
			want, ok := resumeWrapperAliasExpected[tc.name]
			if !ok {
				t.Fatalf("missing static expectation for %q", tc.name)
			}
			rp, providers := resolveResumeWrapperAliasCase(t, tc)
			launch, err := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			template, err := ProviderTemplateCommand(rp, "", nil, providers)
			if err != nil {
				t.Fatal(err)
			}
			if launch.Command != want[0] {
				t.Errorf("launch = %q, want unchanged %q", launch.Command, want[0])
			}
			if template != want[1] {
				t.Errorf("template = %q, want unchanged %q", template, want[1])
			}
			if rp.ResumeCommand != want[2] {
				t.Errorf("resolved resume = %q, want %q", rp.ResumeCommand, want[2])
			}
			resume, err := BuildProviderResumeCommand(rp, nil)
			if err != nil {
				t.Fatal(err)
			}
			if resume != want[2] {
				t.Errorf("no-pick resume = %q, want %q", resume, want[2])
			}
		})
	}
}

func TestResumeWrapperExplicitPicksRemainSingle(t *testing.T) {
	for _, pick := range []map[string]string{{"model": "o4-mini"}, {"effort": "high"}} {
		name := "model"
		if pick["effort"] != "" {
			name = "effort"
		}
		t.Run(name, func(t *testing.T) {
			rp, _ := resolveResumeWrapperAliasCase(t, resumeWrapperAliasCases()[0])
			got, err := BuildProviderResumeCommand(rp, pick)
			if err != nil {
				t.Fatal(err)
			}
			model := "o3"
			if pick["model"] != "" {
				model = pick["model"]
			}
			if strings.Count(got, "--model ") != 1 || !strings.Contains(got, "--model "+model) || !strings.Contains(got, "python3 -m wrapper_mod resume") {
				t.Errorf("pick %v resumes %q, want wrapper module intact and model %q once", pick, got, model)
			}
			if pick["effort"] != "" && (strings.Count(got, "model_reasoning_effort=") != 1 || !strings.Contains(got, "high")) {
				t.Errorf("effort pick resumes %q, want effort once", got)
			}
		})
	}
}

func TestResumeWrapperCanonicalAssignmentShapeStaysPresent(t *testing.T) {
	spec := ProviderSpec{
		Base: basePtr(""), Command: "runner", Args: []string{"-c", "module=launch"}, ResumeCommand: "runner -c model=literal --resume {{.SessionKey}}",
		OptionsSchema: []ProviderOption{{Key: "model", Default: "configured", Choices: []OptionChoice{{Value: "configured", FlagArgs: []string{"-c", "model=configured"}, FlagAliases: [][]string{{"-m", "configured"}}}}}},
	}
	rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "wrapper"}, nil, map[string]ProviderSpec{"wrapper": spec}, lookPathAll)
	if err != nil {
		t.Fatal(err)
	}
	got, err := BuildProviderResumeCommand(rp, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != spec.ResumeCommand {
		t.Errorf("canonical assignment resumes %q, want literal shape unchanged %q", got, spec.ResumeCommand)
	}
}

func TestResumeWrapperOpaqueRestrictionStillRefused(t *testing.T) {
	spec := ProviderSpec{
		Base: basePtr("builtin:claude"), Command: "python3", Args: []string{"-m", "wrapper_mod", "claude"},
		ResumeCommand: "python3 -m wrapper_mod claude --resume {{.SessionKey}} --permission-mode plan | tee log", OptionDefaults: map[string]string{"permission_mode": "plan", "model": "opus"},
	}
	_, err := ResolveProvider(&Agent{Name: "scout", Provider: "wrapper"}, nil, map[string]ProviderSpec{"wrapper": spec}, lookPathAll)
	if err == nil || !strings.Contains(err.Error(), "resume_command (providers.wrapper): gc can neither add") {
		t.Fatalf("opaque restricted wrapper = %v, want the existing contextual resume refusal", err)
	}
}
