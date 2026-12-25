package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/shellquote"
)

const followupNetworkKey = "sandbox_workspace_write.network_access="

func followupResumeLine(family string) string {
	verb := "--resume"
	if family == "codex" {
		verb = "resume"
	}
	return family + " " + verb + " {{.SessionKey}}"
}

func followupProvider(t *testing.T, family string, spec ProviderSpec, agent Agent) *ResolvedProvider {
	t.Helper()
	spec.Base = basePtr("builtin:" + family)
	if spec.ResumeCommand == "" {
		spec.ResumeCommand = followupResumeLine(family)
	}
	agent.Name, agent.Provider = "worker", "p"
	rp, err := ResolveProvider(&agent, nil, map[string]ProviderSpec{"p": spec}, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	return rp
}

func followupCommands(t *testing.T, rp *ResolvedProvider, options map[string]string) map[string]string {
	t.Helper()
	template, err := ProviderTemplateCommand(rp, "", nil, nil)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	launch, err := BuildProviderLaunchCommand("", rp, options, "")
	if err != nil {
		t.Fatalf("launch: %v", err)
	}
	resume, err := BuildProviderResumeCommand(rp, options)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	applied, err := rp.ApplyOptions(template, false, options)
	if err != nil {
		t.Fatalf("ApplyOptions: %v", err)
	}
	commands := map[string]string{"launch": launch.Command, "resume": resume, "ApplyOptions": applied}
	if len(options) == 0 {
		commands["template"] = template
	}
	return commands
}

func checkFollowupNetwork(t *testing.T, command, value string) {
	t.Helper()
	args := shellquote.Split(command)
	for _, want := range [][]string{{"--sandbox", "workspace-write"}, {"--config", followupNetworkKey + value}} {
		if n := countSequence(args, want); n != 1 {
			t.Errorf("%q has %q %d times, want once", command, want, n)
		}
	}
	if strings.Contains(command, "network-off") || slices.Contains(args, codexBypassFlag) {
		t.Errorf("unsupported sandbox or bypass in %q", command)
	}
}

func TestPermissionFollowupNetworkOffComposition(t *testing.T) {
	for _, tc := range []struct {
		name    string
		spec    ProviderSpec
		agent   Agent
		options map[string]string
		work    bool
	}{
		{name: "provider_default", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}},
		{name: "agent_default", agent: Agent{OptionDefaults: map[string]string{"sandbox": "network-off"}}},
		{name: "args_alias", spec: ProviderSpec{Args: []string{"--sandbox", "network-off"}}},
		{name: "args_append_alias", spec: ProviderSpec{ArgsAppend: []string{"--sandbox", "network-off"}}},
		{name: "session_override", options: map[string]string{"sandbox": "network-off"}},
		{name: "work_bead", options: map[string]string{"sandbox": "network-off"}, work: true},
		{name: "auto_edit", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off", "permission_mode": "auto-edit"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rp := followupProvider(t, "codex", tc.spec, tc.agent)
			if tc.work {
				if err := rp.CheckWorkOptions(tc.options); err != nil {
					t.Fatalf("work bead refused: %v", err)
				}
			}
			for source, command := range followupCommands(t, rp, tc.options) {
				t.Run(source, func(t *testing.T) {
					checkFollowupNetwork(t, command, "false")
					if n := countSequence(shellquote.Split(command), []string{"--ask-for-approval", "never"}); n != 1 {
						t.Errorf("approval policy count = %d in %q, want once", n, command)
					}
				})
			}
		})
	}
	t.Run("acp_args_alias", func(t *testing.T) {
		rp := followupProvider(t, "codex", ProviderSpec{ACPCommand: "codex", ACPArgs: []string{"--sandbox", "network-off"}}, Agent{})
		launch, err := BuildProviderLaunchCommand("", rp, nil, SessionTransportACP)
		if err != nil {
			t.Fatal(err)
		}
		checkFollowupNetwork(t, launch.Command, "false")
	})
}

// Exercise the real City load boundary. Only the existing two-word args alias
// is normalized; other invalid handwritten values need actionable migration.
func TestPermissionFollowupInvalidNetworkOffLoad(t *testing.T) {
	forms := [][]string{
		{"--sandbox=network-off"},
		{"-s", "network-off"},
		{"-snetwork-off"},
		{"-s=network-off"},
		{"-c", "sandbox_mode=network-off"},
		{"--config", "sandbox_mode=network-off"},
		{"--config=sandbox_mode=network-off"},
	}
	for _, field := range []string{"args", "args_append", "acp_args", "command", "acp_command", "resume_command", "agent_args", "start_command"} {
		fieldForms := slices.Clone(forms)
		if field == "command" || field == "acp_command" || field == "resume_command" || field == "start_command" {
			fieldForms = append(fieldForms, []string{"--sandbox", "network-off"})
		}
		for i, args := range fieldForms {
			t.Run(fmt.Sprintf("%s/form_%d", field, i), func(t *testing.T) {
				spec := ProviderSpec{Base: basePtr("builtin:codex"), PathCheck: "true"}
				agent := Agent{Name: "worker", Provider: "p"}
				line := "codex " + shellquote.Join(args)
				layer, wantField := "providers.p", field
				switch field {
				case "args":
					spec.Args = args
				case "args_append":
					spec.ArgsAppend = args
				case "acp_args":
					spec.ACPCommand, spec.ACPArgs = "codex", args
				case "command":
					spec.Command = line
				case "acp_command":
					spec.ACPCommand = line
				case "resume_command":
					spec.ResumeCommand = line + " resume {{.SessionKey}}"
					spec.OptionDefaults = map[string]string{"sandbox": "network-off"}
				case "agent_args":
					agent.Args, layer, wantField = args, "agents.worker", "args"
				case "start_command":
					agent.StartCommand, layer = line, "agents.worker"
				}
				cfg := &City{Workspace: Workspace{Name: "test"}, Providers: map[string]ProviderSpec{"p": spec}, Agents: []Agent{agent}}
				data, err := cfg.MarshalForWrite()
				if err != nil {
					t.Fatal(err)
				}
				fs := fsys.NewFake()
				fs.Files["/city/city.toml"] = data
				_, _, err = LoadWithIncludes(fs, "/city/city.toml")
				if err == nil {
					t.Fatalf("load accepted unsupported %s %q", field, args)
				}
				for _, want := range []string{wantField, layer, `sandbox = "network-off"`} {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("load error %q lacks %q", err, want)
					}
				}
				if strings.Contains(err.Error(), "cannot both hold") || strings.Contains(err.Error(), "cannot hold together") {
					t.Errorf("invalid-value migration must precede contradiction reporting: %v", err)
				}
			})
		}
	}
}

func TestPermissionFollowupNetworkInteractions(t *testing.T) {
	t.Run("default_has_no_unwritten_network_policy", func(t *testing.T) {
		rp := followupProvider(t, "codex", ProviderSpec{}, Agent{})
		for path, command := range followupCommands(t, rp, nil) {
			if strings.Contains(command, followupNetworkKey) || !strings.Contains(command, codexBypassFlag) {
				t.Errorf("%s changed the unrestricted default: %q", path, command)
			}
		}
	})
	for _, tc := range []struct {
		name     string
		spec     ProviderSpec
		agent    Agent
		options  map[string]string
		refused  bool
		work     bool
		network  string
		bypasses bool
	}{
		{name: "false_restricts", spec: ProviderSpec{ArgsAppend: []string{"-c", followupNetworkKey + "false"}}, network: "false"},
		{name: "true_keeps_default", spec: ProviderSpec{ArgsAppend: []string{"--config", followupNetworkKey + "true"}}, network: "true", bypasses: true},
		{name: "false_and_written_bypass", spec: ProviderSpec{ArgsAppend: []string{"-c", followupNetworkKey + "false", codexBypassFlag}}, refused: true},
		{name: "same_layer_true_overrides_component", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}, ArgsAppend: []string{"--config", followupNetworkKey + "true"}}, network: "true"},
		{name: "agent_true_overrides_component", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}, agent: Agent{Args: []string{"--config", followupNetworkKey + "true"}}, network: "true"},
		{name: "unrelated_override_keeps_network_off", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off"}}, options: map[string]string{"model": "o3"}, network: "false"},
		{name: "override_replaces_written_true", spec: ProviderSpec{ArgsAppend: []string{"--config", followupNetworkKey + "true"}}, options: map[string]string{"sandbox": "network-off"}, network: "false"},
		{name: "work_cannot_replace_written_true", spec: ProviderSpec{ArgsAppend: []string{"--config", followupNetworkKey + "true"}}, options: map[string]string{"sandbox": "network-off"}, refused: true, work: true},
		{name: "suggest_conflicts", spec: ProviderSpec{OptionDefaults: map[string]string{"sandbox": "network-off", "permission_mode": "suggest"}}, refused: true},
		{name: "read_only_conflicts", spec: ProviderSpec{ArgsAppend: []string{"--sandbox", "read-only", "--sandbox", "network-off"}}, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.spec.Base = basePtr("builtin:codex")
			tc.spec.ResumeCommand = "codex resume {{.SessionKey}}"
			tc.agent.Name, tc.agent.Provider = "worker", "p"
			rp, err := ResolveProvider(&tc.agent, nil, map[string]ProviderSpec{"p": tc.spec}, lookPathAll)
			if tc.work && err == nil {
				err = rp.CheckWorkOptions(tc.options)
			}
			if tc.refused {
				if !errors.Is(err, ErrContradictoryPermissions) {
					t.Errorf("error = %v, want ErrContradictoryPermissions", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			for source, command := range followupCommands(t, rp, tc.options) {
				if len(tc.options) > 0 && source == "template" {
					continue
				}
				args := shellquote.Split(command)
				if slices.Contains(args, codexBypassFlag) != tc.bypasses {
					t.Errorf("%s = %q, bypass presence want %v", source, command, tc.bypasses)
				}
				if strings.Count(command, followupNetworkKey+tc.network) != 1 || strings.Contains(command, followupNetworkKey+map[string]string{"true": "false", "false": "true"}[tc.network]) {
					t.Errorf("%s = %q, want only network_access=%s", source, command, tc.network)
				}
			}
		})
	}
}

func TestPermissionFollowupRestrictionSwitches(t *testing.T) {
	for _, family := range []string{"codex", "claude"} {
		flag, bypass := "--approve-for-me", codexBypassFlag
		if family == "claude" {
			flag, bypass = "--restricted", claudeSkipFlag
		}
		for _, source := range []string{"args_append", "command", "resume_command", "duplicate", "override", "work_bead"} {
			t.Run(family+"/"+source, func(t *testing.T) {
				spec := ProviderSpec{ArgsAppend: []string{flag}}
				var options map[string]string
				switch source {
				case "command":
					spec.Command, spec.ArgsAppend = family+" "+flag, nil
				case "resume_command":
					spec.ResumeCommand = followupResumeLine(family) + " " + flag
				case "duplicate":
					spec.Command = family + " " + flag
				case "override", "work_bead":
					spec.ArgsAppend = nil
					spec.OptionsSchemaMerge = "by_key"
					spec.OptionsSchema = []ProviderOption{{Key: "review", Type: "select", Choices: []OptionChoice{{Value: "on", FlagArgs: []string{flag}}}}}
					options = map[string]string{"review": "on"}
				}
				rp := followupProvider(t, family, spec, Agent{})
				if source == "work_bead" {
					if err := rp.CheckWorkOptions(options); err != nil {
						t.Fatalf("work option refused: %v", err)
					}
				}
				for path, command := range followupCommands(t, rp, options) {
					args := shellquote.Split(command)
					if n := countSequence(args, []string{flag}); n != 1 || slices.Contains(args, bypass) {
						t.Errorf("%s = %q, want switch once without bypass", path, command)
					}
					if family == "codex" && (slices.Contains(args, "--ask-for-approval") || slices.Contains(args, "--sandbox")) {
						t.Errorf("excluded/default setting appended beside approve-for-me: %q", command)
					}
				}
				if got := rp.WrittenRestriction(options); !strings.Contains(got, flag) {
					t.Errorf("WrittenRestriction = %q, want %s", got, flag)
				}
			})
		}
		t.Run(family+"/T3_refuses", func(t *testing.T) {
			if got := RestrictingFlags(family + " " + flag); !strings.Contains(got, flag) {
				t.Errorf("RestrictingFlags = %q, want %s", got, flag)
			}
		})
		t.Run(family+"/switch_equals_is_not_inferred", func(t *testing.T) {
			rp := followupProvider(t, family, ProviderSpec{ArgsAppend: []string{flag + "=true"}}, Agent{})
			launch, err := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil || !strings.Contains(launch.Command, flag+"=true") || !slices.Contains(shellquote.Split(launch.Command), bypass) {
				t.Errorf("launch = %q, %v; switch=value must remain an ordinary literal", launch.Command, err)
			}
		})
	}
}

func TestPermissionFollowupSwitchConflicts(t *testing.T) {
	for _, tc := range []struct {
		family, flag string
		args         [][]string
	}{
		{"codex", "--approve-for-me", [][]string{
			{codexBypassFlag},
			{"--yolo"},
			{"--sandbox", "read-only"},
			{"--sandbox", "workspace-write"},
			{"--sandbox", "danger-full-access"},
			{"--sandbox=workspace-write"},
			{"-s", "workspace-write"},
			{"-sworkspace-write"},
			{"-s=workspace-write"},
			{"-c", "sandbox_mode=read-only"},
			{"--config", "sandbox_mode=workspace-write"},
			{"--config=sandbox_mode=danger-full-access"},
			{"--ask-for-approval", "on-request"},
			{"--ask-for-approval", "never"},
			{"--ask-for-approval=never"},
			{"-a", "never"},
			{"-anever"},
			{"-a=never"},
			{"-c", "approval_policy=never"},
			{"--config", "approval_policy=on-request"},
			{"--config=approval_policy=never"},
		}},
		{"claude", "--restricted", [][]string{{claudeSkipFlag}, {"--permission-mode", "bypassPermissions"}, {"--permission-mode=bypassPermissions"}}},
	} {
		for i, args := range tc.args {
			for _, location := range []string{"args", "resume"} {
				t.Run(fmt.Sprintf("%s/%s/form_%d", tc.family, location, i), func(t *testing.T) {
					spec := ProviderSpec{Base: basePtr("builtin:" + tc.family), ArgsAppend: []string{tc.flag}}
					if location == "args" {
						spec.ArgsAppend = append(spec.ArgsAppend, args...)
					} else {
						spec.ResumeCommand = followupResumeLine(tc.family) + " " + shellquote.Join(args)
					}
					err := BuildResolvedProviderCache(&City{Providers: map[string]ProviderSpec{"p": spec}})
					if !errors.Is(err, ErrContradictoryPermissions) || !strings.Contains(err.Error(), "providers.p") {
						t.Errorf("load = %v, want named ErrContradictoryPermissions for %s beside %q", err, tc.flag, args)
					}
				})
			}
		}
		for _, options := range []map[string]string{{"permission_mode": "unrestricted"}, {"permission_mode": "auto-edit"}, {"permission_mode": "suggest"}, {"sandbox": "read-only"}, {"sandbox": "network-off"}} {
			if tc.family == "claude" && options["permission_mode"] != "unrestricted" {
				continue
			}
			t.Run(fmt.Sprintf("%s/option_%v", tc.family, options), func(t *testing.T) {
				rp := followupProvider(t, tc.family, ProviderSpec{ArgsAppend: []string{tc.flag}}, Agent{})
				template, err := ProviderTemplateCommand(rp, "", nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				_, launchErr := BuildProviderLaunchCommand("", rp, options, "")
				_, resumeErr := BuildProviderResumeCommand(rp, options)
				_, applyErr := rp.ApplyOptions(template, false, options)
				loadErr := BuildResolvedProviderCache(&City{Providers: map[string]ProviderSpec{"p": {Base: basePtr("builtin:" + tc.family), ArgsAppend: []string{tc.flag}, OptionDefaults: options}}})
				for path, err := range map[string]error{"load": loadErr, "override": rp.CheckPermissions(options), "launch": launchErr, "resume": resumeErr, "ApplyOptions": applyErr, "work": rp.CheckWorkOptions(options)} {
					if !errors.Is(err, ErrContradictoryPermissions) {
						t.Errorf("%s = %v, want ErrContradictoryPermissions", path, err)
					}
				}
			})
		}
	}
}

func TestPermissionFollowupCompatibleSwitchSettings(t *testing.T) {
	for _, mode := range []string{"auto-edit", "plan"} {
		t.Run("restricted_mode_pick_"+mode, func(t *testing.T) {
			rp := followupProvider(t, "claude", ProviderSpec{ArgsAppend: []string{"--restricted"}}, Agent{})
			options := map[string]string{"permission_mode": mode}
			if err := rp.CheckWorkOptions(options); err != nil {
				t.Fatal(err)
			}
			for path, command := range followupCommands(t, rp, options) {
				if strings.Count(command, "--restricted") != 1 || strings.Contains(command, claudeSkipFlag) {
					t.Errorf("%s lost the compatible restriction: %q", path, command)
				}
			}
		})
	}
	for _, mode := range []string{"acceptEdits", "plan", "dontAsk"} {
		t.Run("restricted_"+mode, func(t *testing.T) {
			rp := followupProvider(t, "claude", ProviderSpec{ArgsAppend: []string{"--restricted", "--permission-mode", mode}}, Agent{})
			for path, command := range followupCommands(t, rp, nil) {
				args := shellquote.Split(command)
				if countSequence(args, []string{"--restricted"}) != 1 || countSequence(args, []string{"--permission-mode", mode}) != 1 || slices.Contains(args, claudeSkipFlag) {
					t.Errorf("%s = %q, want compatible restricted mode once", path, command)
				}
			}
		})
	}
	t.Run("approve_for_me_with_network_false", func(t *testing.T) {
		rp := followupProvider(t, "codex", ProviderSpec{ArgsAppend: []string{"--approve-for-me", "-c", followupNetworkKey + "false"}}, Agent{})
		for path, command := range followupCommands(t, rp, nil) {
			args := shellquote.Split(command)
			if countSequence(args, []string{"--approve-for-me"}) != 1 || strings.Count(command, followupNetworkKey+"false") != 1 || slices.Contains(args, codexBypassFlag) || slices.Contains(args, "--sandbox") || slices.Contains(args, "--ask-for-approval") {
				t.Errorf("%s = %q, want only the switch and network setting", path, command)
			}
		}
	})
}

func TestPermissionFollowupGeminiOpenModeNormalization(t *testing.T) {
	for _, spelling := range []string{"--approval-mode", "--approvalMode"} {
		for _, location := range []string{"args", "command", "resume", "resume_pair"} {
			t.Run(spelling+"/"+location, func(t *testing.T) {
				spec := ProviderSpec{ArgsAppend: []string{"--yolo"}}
				switch location {
				case "args":
					spec.ArgsAppend = append(spec.ArgsAppend, spelling, "yolo")
				case "command":
					spec.Command, spec.ArgsAppend = "gemini --yolo "+spelling+" yolo", nil
				case "resume":
					spec.ResumeCommand = "gemini --resume {{.SessionKey}} " + spelling + " yolo"
				case "resume_pair":
					spec.ResumeCommand = "gemini --resume {{.SessionKey}} --yolo " + spelling + " yolo"
				}
				rp := followupProvider(t, "gemini", spec, Agent{})
				for _, options := range []map[string]string{nil, {"model": "unlisted-model"}} {
					for path, command := range followupCommands(t, rp, options) {
						args := shellquote.Split(command)
						n := countSequence(args, []string{"--yolo"}) + countSequence(args, []string{"-y"}) + countSequence(args, []string{"--approval-mode", "yolo"}) + countSequence(args, []string{"--approvalMode", "yolo"})
						if n != 1 {
							t.Errorf("%s options=%v = %q, want one parser-valid open-mode representation, got %d", path, options, command, n)
						}
					}
				}
			})
		}
	}
	t.Run("npx_short_y_is_owned_by_launcher", func(t *testing.T) {
		rp := followupProvider(t, "gemini", ProviderSpec{Command: "npx -y gemini-cli", ResumeCommand: "npx -y gemini-cli --resume {{.SessionKey}}"}, Agent{})
		for path, command := range followupCommands(t, rp, nil) {
			if !strings.HasPrefix(command, "npx -y gemini-cli ") {
				t.Errorf("%s changed launcher ownership: %q", path, command)
			}
		}
	})
	t.Run("codex_redundant_never_in_resume", func(t *testing.T) {
		rp := followupProvider(t, "codex", ProviderSpec{ResumeCommand: "codex resume {{.SessionKey}} " + codexBypassFlag + " -a never"}, Agent{})
		resume, err := BuildProviderResumeCommand(rp, nil)
		if err != nil || !strings.Contains(resume, codexBypassFlag) || countSequence(shellquote.Split(resume), []string{"-a", "never"}) != 0 {
			t.Errorf("resume = %q, %v, want redundant -a never removed", resume, err)
		}
	})
}

func TestPermissionFollowupOpaqueAndProgramBoundaryControls(t *testing.T) {
	for _, line := range []string{"sh -c 'codex --sandbox network-off'", "codex -- --sandbox=network-off"} {
		t.Run(line, func(t *testing.T) {
			rp := followupProvider(t, "codex", ProviderSpec{Command: line}, Agent{})
			if !strings.Contains(rp.CommandString(), line) {
				t.Errorf("command words changed: %q, want %q", rp.CommandString(), line)
			}
		})
	}
	for _, family := range []string{"codex", "gemini"} {
		line := "codex --sandbox network-off 2>log"
		if family == "gemini" {
			line = "gemini --yolo --approval-mode yolo"
		}
		t.Run("start_command_"+family, func(t *testing.T) {
			rp := followupProvider(t, family, ProviderSpec{}, Agent{StartCommand: line})
			launch, err := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil || launch.Command != line {
				t.Errorf("start_command = %q, %v, want as written %q", launch.Command, err, line)
			}
		})
	}
}
