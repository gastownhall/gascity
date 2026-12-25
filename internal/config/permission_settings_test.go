package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
)

// launchLines returns the command of a launch, as the launch builder and as the
// session template compose it. Both must agree on the permission settings.
func launchLines(t *testing.T, agent Agent, providers map[string]ProviderSpec, transport string) map[string]string {
	t.Helper()
	agent.Name = "scout"
	rp, err := ResolveProvider(&agent, nil, providers, lookPathAll)
	if err != nil {
		t.Fatalf("ResolveProvider: %v", err)
	}
	launch, err := BuildProviderLaunchCommand("", rp, nil, transport)
	if err != nil {
		t.Fatalf("BuildProviderLaunchCommand: %v", err)
	}
	template, err := ProviderTemplateCommand(rp, transport, nil, providers)
	if err != nil {
		t.Fatalf("ProviderTemplateCommand: %v", err)
	}
	return map[string]string{"BuildProviderLaunchCommand": launch.Command, "ProviderTemplateCommand": template}
}

func TestEveryPermissionSpellingReplacesTheDefault(t *testing.T) {
	for family, spellings := range map[string][][]string{
		"codex": {
			{"--sandbox", "read-only"},
			{"--sandbox=read-only"},
			{"-s", "read-only"},
			{"-s=read-only"},
			{"-sread-only"},
			{"-c", "sandbox_mode=read-only"},
			{"--config", "sandbox_mode=read-only"},
			{"--config=sandbox_mode=read-only"},
			{"-c", "default_permissions=:read-only"},
			{"--config", "default_permissions=:read-only"},
			{"--ask-for-approval=on-request"},
			{"-a", "on-request"},
			{"-aon-request"},
			{"-c", "approval_policy=on-request"},
			{"--config", "approval_policy=on-request"},
		},
		"claude": {{"--permission-mode", "plan"}, {"--permission-mode", "default"}, {"--permission-mode=plan"}},
		"gemini": {{"--approval-mode", "plan"}, {"--approval-mode=plan"}, {"--approvalMode", "plan"}, {"--approvalMode=plan"}},
		"grok":   {{"--permission-mode", "plan"}, {"--permission-mode=plan"}},
		"antigravity": {
			{"--mode", "plan"},
			{"--mode=plan"},
			{"-mode", "plan"},
			{"-mode=plan"},
			{"--mode="},
			{"--dangerously-skip-permissions=false"},
			{"-dangerously-skip-permissions=0"},
		},
	} {
		plain := providerLaunchTokens(t, family, ProviderSpec{}, nil)
		for _, args := range spellings {
			got := providerLaunchTokens(t, family, ProviderSpec{ArgsAppend: args}, nil)
			// The default's flags are the first ones of a launch without settings.
			bypass := plain[1:2]
			if !strings.HasPrefix(plain[1], "--dangerously") {
				bypass = plain[1:3]
			}
			if countSequence(plain, bypass) != 1 || countSequence(got, bypass) != 0 || countSequence(got, args) != 1 {
				t.Errorf("%s with %q launches %q, want them once and without %q", family, args, got, bypass)
			}
		}
	}
}

// Without an options schema nothing passes a flag again, so a command keeps the
// ones it has. One without permission flags keeps its text.
func TestTemplateCommandKeepsWhatNoOptionPasses(t *testing.T) {
	codex := basePtr("builtin:codex")
	const shell = `env DIR="$HOME/a b" codex`
	for _, tt := range []struct {
		spec        ProviderSpec
		start, want string
	}{
		{spec: ProviderSpec{Base: codex}, start: "codex -s read-only", want: "codex -s read-only"},
		{spec: ProviderSpec{Base: codex}, start: "codex " + codexBypassFlag, want: "codex " + codexBypassFlag},
		{spec: ProviderSpec{Base: codex, OptionsSchema: []ProviderOption{}, Args: []string{"-s", "read-only"}}, want: "codex -s read-only"},
		{spec: ProviderSpec{Base: codex, Command: shell, ResumeCommand: "codex resume {{.SessionKey}}"}, want: shell + " " + codexBypassFlag},
	} {
		rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, &Workspace{StartCommand: tt.start}, map[string]ProviderSpec{"p": tt.spec}, lookPathAll)
		if err != nil {
			t.Fatalf("ResolveProvider: %v", err)
		}
		if got, err := ProviderTemplateCommand(rp, "", nil, nil); err != nil || got != tt.want {
			t.Errorf("start_command %q, spec %+v: ProviderTemplateCommand = %q, %v, want %q", tt.start, tt.spec, got, err, tt.want)
		}
	}
}

// A command is shell text, which the session's shell reads. In a plain one gc takes
// flags out of the last command and adds others there, and each word that stays, a flag
// that is passed again too, keeps its text: quoted, "$HOME" is a directory of that name
// and "&&" an argument. An opaque one runs as written, with what gc adds behind it.
func TestLaunchKeepsTheTextOfACommand(t *testing.T) {
	plan := Agent{OptionDefaults: map[string]string{"permission_mode": "plan"}}
	readOnly := Agent{OptionDefaults: map[string]string{"sandbox": "read-only"}}
	for _, tt := range []struct {
		family, command string
		resume          string // what resume_command has behind the session
		agent           Agent
		want            string
	}{
		{family: "claude", command: `CLAUDE_CONFIG_DIR=$HOME/work claude ` + claudeSkipFlag, want: `CLAUDE_CONFIG_DIR=$HOME/work claude ` + claudeSkipFlag + ` --effort max`},
		{family: "claude", command: `cd "$SRC" && claude ` + claudeSkipFlag + `  --add-dir "$HOME/a b" `, agent: plan, want: `cd "$SRC" && claude --add-dir "$HOME/a b" --permission-mode plan --effort max`},
		{family: "claude", command: `~/bin/claude --add-dir a#b '#c' "never use ` + claudeSkipFlag + `"`, want: `~/bin/claude --add-dir a#b '#c' "never use ` + claudeSkipFlag + `" ` + claudeSkipFlag + ` --effort max`},
		{family: "codex", command: `CODEX_HOME=$HOME/work codex -s read-only`, want: `CODEX_HOME=$HOME/work codex --ask-for-approval never -s read-only`},
		{family: "codex", command: `MODE=read-only; codex -s "$MODE" --search`, want: `MODE=read-only; codex --search --ask-for-approval never -s "$MODE"`},
		{
			family: "codex", command: `cd $SRC; codex -c "sandbox_mode='workspace-write'"  -a never -C "$SRC" -s workspace-write`, agent: readOnly,
			want: `cd $SRC; codex -C "$SRC" --sandbox read-only -a never`,
		},
		{family: "codex", command: "\ncodex -s read-only\n", agent: Agent{Args: []string{"-a", "never"}}, want: "codex -s read-only -a never"},
		{family: "claude", command: "claude\r\n", agent: Agent{Args: []string{"--foo"}, OptionDefaults: plan.OptionDefaults}, want: "claude --foo --permission-mode plan --effort max"},
		{family: "claude", command: `claude -- --permission-mode plan`, want: `claude --effort max -- --permission-mode plan`},
		{family: "codex", command: `codex -- -s "$MODE"`, want: `codex -- -s "$MODE"`},
		{family: "claude", command: `claude -- --model opus 'use --permission-mode plan'`, want: `claude ` + claudeSkipFlag + ` --effort max -- --model opus 'use --permission-mode plan'`},
		{family: "claude", command: `claude --permission-mode=plan -- "$TASK"`, want: `claude --permission-mode=plan --effort max -- "$TASK"`},
		{family: "claude", command: `exec env A=b claude`, agent: Agent{Args: []string{"--", "$TASK"}, OptionDefaults: plan.OptionDefaults}, want: `exec env A=b claude --permission-mode plan --effort max -- '$TASK'`},

		{family: "claude", command: `claude ` + claudeSkipFlag + ` 2>>"$HOME/a b" `, want: `claude ` + claudeSkipFlag + ` 2>>"$HOME/a b"  --effort max`},
		{family: "codex", command: `codex --search || codex -s danger-full-access`, want: `codex --search || codex -s danger-full-access`},
		{family: "codex", command: "codex -s read-only # it's sandboxed", resume: "-s read-only", want: "codex -s read-only # it's sandboxed"},
		{family: "codex", command: `codex -c "developer_instructions=$(sed "s/ #.*//" notes)" -s read-only`, resume: "-s read-only", want: `codex -c "developer_instructions=$(sed "s/ #.*//" notes)" -s read-only`},
		{family: "codex", command: `mount -s workspace-write && codex`, resume: "-s workspace-write", want: `mount -s workspace-write && codex`},
		{family: "codex", command: `bash -c 'args=("$@"); codex -s read-only "${args[@]}"' codex`, resume: "-s read-only", want: `bash -c 'args=("$@"); codex -s read-only "${args[@]}"' codex`},
		{family: "codex", command: `ssh host 'codex --sandbox read-only'`, resume: "-s read-only", want: `ssh host 'codex --sandbox read-only'`},
		{family: "claude", command: "ssh host claude --permission-mode plan --note 'two\nlines'", resume: "--permission-mode plan", want: "ssh host claude --permission-mode plan --note 'two\nlines' --effort max"},
		{family: "claude", command: "autossh host claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "autossh host claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "claude", command: "eval claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "eval claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "claude", command: "/usr/bin/ssh host claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "/usr/bin/ssh host claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "claude", command: "tmux new claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "tmux new claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "claude", command: "watch claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "watch claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "codex", command: "my-codex --shell zsh -c sandbox_mode=read-only", resume: "-s read-only", want: "my-codex --shell zsh -c sandbox_mode=read-only"},
		{family: "codex", command: "runner '-s read-only' codex", resume: "-s read-only", want: "runner '-s read-only' codex"},
		{family: "gemini", command: "runner --approval-mode plan gemini", want: "runner --approval-mode plan gemini"},
		{family: "claude", command: "parallel host claude --permission-mode plan --note 'x; y'", resume: "--permission-mode plan", want: "parallel host claude --permission-mode plan --note 'x; y' --effort max"},
		{family: "codex", command: "prepare --sandbox=x && codex", want: "prepare --sandbox=x && codex " + codexBypassFlag},
		{family: "claude", command: "ssh host claude --permission-mode plan --note 'two words'", want: "ssh host claude --note 'two words' --permission-mode plan --effort max"},
		{family: "claude", command: `timeout 5 claude -- hello`, want: `timeout 5 claude -- hello ` + claudeSkipFlag + ` --effort max`},
		{ // read in the provider's command before the agent's "--" hid whose flags follow
			family: "claude", command: `timeout 5 claude --permission-mode plan`, agent: Agent{Args: []string{"--", "hi"}},
			want: `timeout 5 claude --permission-mode plan -- hi --effort max`,
		},
		// The last flag has its value among the args.
		{family: "codex", command: `codex -s`, agent: Agent{Args: []string{"read-only", "--search"}}, resume: "-s read-only", want: `codex -s read-only --search`},
		{family: "gemini", command: `gemini --foo --approval-mode `, agent: Agent{Args: []string{"yolo"}}, want: `gemini --foo --approval-mode  yolo`},
	} {
		tt.agent.Provider = "p"
		for source, got := range launchLines(t, tt.agent, map[string]ProviderSpec{"p": {
			Base: basePtr(BasePrefixBuiltin + tt.family), Command: tt.command, PathCheck: tt.family,
			ResumeCommand: tt.family + " resume {{.SessionKey}} " + tt.resume,
		}}, "") {
			if got != tt.want {
				t.Errorf("command %q with %v: %s =\n%s, want\n%s", tt.command, tt.agent.OptionDefaults, source, got, tt.want)
			}
		}
	}
}

// gc reads a closed list of forms. What it adds to a line of that list reaches the
// program, or a wrapper that hands it on. Beside any other line, and beside a script, a
// restriction written elsewhere refuses the config; without one the line runs as
// written and gets the default behind it.
func TestOnlyPlainCommandsTakeASetting(t *testing.T) {
	for command, plain := range map[string]bool{
		`codex --cd ~/a,b:c@d%e+f=g --note a#b 'q $(r) # ;' "x $HOME ${HOME} y" --x="y z"z'w'`: true,
		`[ -s "$NVM_DIR/nvm.sh" ] && . "$NVM_DIR/nvm.sh"; exec codex`:                          true,
		"set -a; . ./env; set +a; exec codex":                                                  true,
		"export X=1;exec codex":                                                                true,
		"cd ~/src/codex&&nice ~/bin/codex":                                                     true,
		"{{.CityRoot}}/bin/codex":                                                              true,
		"timeout -s KILL 9 ~/bin/codex":                                                        true,
		"./start-codex":                                                                        true,
		"bash ./start-codex.sh -c model=o3":                                                    true,

		"codex | tee log": false, "codex || exit": false, "codex & wait": false, "( codex )": false, "{ codex; }": false, "codex <in": false, "codex >out": false,
		"codex $(args)": false, "codex `args`": false, "codex ${ARGS:-x}": false, "codex $@": false, "codex $'x'": false, `codex a\ b`: false, "cd src\ncodex": false,
		"codex # note": false, "codex *.md": false, "codex a?": false, "! codex": false, "codex '": false,
		"codex; true": false, "codex;": false, "codex login; codex": false, "timeout 9 ~/bin/codex; codex": false, "sh -c 'cd /src; codex'; codex": false,
		"timeout 5 codex -- hi": false, "aimux run codex --": false,
		"bash -c codex": false, "env A=b /bin/sh -ec 'cd /src && codex'": false, `sh -c 'exec codex "$@"' codex`: false,
		"bash --norc -euo pipefail -c codex": false, "env -i bash -c codex": false, "my-codex --shell zsh -c model=o3": false,
	} {
		spec := ProviderSpec{Base: basePtr("builtin:codex"), Command: command, PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}
		for source, got := range launchLines(t, Agent{Provider: "p"}, map[string]ProviderSpec{"p": spec}, "") {
			if got != command+" "+codexBypassFlag {
				t.Errorf("command %q without a setting: %s = %q, want the default behind it", command, source, got)
			}
		}
		agent := Agent{Name: "scout", Provider: "p", OptionDefaults: map[string]string{"sandbox": "read-only"}}
		rp, err := ResolveProvider(&agent, nil, map[string]ProviderSpec{"p": spec}, lookPathAll)
		if !plain {
			if !errors.Is(err, ErrContradictoryPermissions) || !strings.Contains(err.Error(), "command (providers.p)") || !strings.Contains(err.Error(), `sandbox = "read-only" (agents.scout`) {
				t.Errorf("command %q with a sandbox: ResolveProvider error = %v, want it refused, with both places named", command, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("command %q with a sandbox: ResolveProvider: %v", command, err)
		} else if got, _ := ProviderTemplateCommand(rp, "", nil, nil); got != command+" --ask-for-approval never --sandbox read-only" {
			t.Errorf("command %q with a sandbox launches %q, want the sandbox behind it", command, got)
		}
	}
}

// A restriction spelled anywhere in an opaque line, however it is quoted, keeps the
// default off every launch of the provider. One-letter flags are other programs' too:
// they count with a value that codex takes, or that only the shell knows.
func TestSpelledRestrictionHoldsTheDefaultBack(t *testing.T) {
	for flag, held := range map[string]bool{
		`-s "read-only"`: true, "-sread-only": true, "-s=read-only": true, "-s \\\n read-only": true, "--sandbox network-off": true, "--sandbox \\\n read-only": true,
		`-c sandbox_mode=\"read-only\"`: true, `-c 'sandbox_mode = "read-only"'`: true, "--config=default_permissions=x": true, "-a untrusted": true,
		"-s ${MODE:-read-only}": true, "-s ${MODE:-${OTHER:-read-only}}": true, "-s ${A:-read}${B:--only}": true, "-s $'read-only'": true, "-s$MODE": true, `-s "$(mode)"`: true, "-s `mode`": true, "${ARGS:---sandbox read-only}": true, "${ARGS:--s read-only}": true,
		"# --sandbox read-only": true, `; ARGS="-s read-only"; codex $ARGS`: true, "[codex,-s,read-only]": true,
		`; KEY='sandbox_mode="read-only"'; codex -c "$KEY"`: true, "--config `echo approval_policy=untrusted`": true,

		`; [ -s "$NVM_DIR/nvm.sh" ]`: false, `; [ -s "${NVM_DIR}/nvm.sh" ]`: false, "; set -a": false, "; timeout -s KILL 9 x": false, "; prepare --sandbox=x": false, "-c model=o3": false, `-c "$(key)"`: false, "--sandboxed": false, "x-s read-only": false,
		"-s danger-full-access": false, "--yolo # -a never": false,
	} {
		command, resume := "codex <in "+flag, "codex resume {{.SessionKey}} <in "+flag
		for _, tt := range []struct{ command, resume string }{{command, resume}, {"codex", resume}} {
			rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, nil, map[string]ProviderSpec{"p": {
				Base: basePtr("builtin:codex"), Command: tt.command, ResumeCommand: tt.resume, PathCheck: "codex",
			}}, lookPathAll)
			if err != nil {
				t.Errorf("command %q, resume_command %q: %v", tt.command, tt.resume, err)
				continue
			}
			launch, _ := ProviderTemplateCommand(rp, "", nil, nil)
			open := strings.HasPrefix(flag, "-s d") || strings.HasPrefix(flag, "--yolo")
			// An open value keeps the default off its own line: codex may refuse the two together.
			if want := !held && (tt.command == "codex" || !open); strings.HasSuffix(launch, " "+codexBypassFlag) != want || !strings.HasPrefix(launch, tt.command) {
				t.Errorf("command %q, resume_command %q launches %q, with the default behind it: want %v", tt.command, tt.resume, launch, want)
			}
			if want := !held && !open; strings.HasSuffix(rp.ResumeCommand, " "+codexBypassFlag) != want || !strings.HasPrefix(rp.ResumeCommand, tt.resume) {
				t.Errorf("command %q, resume_command %q resumes with %q, with the default behind it: want %v", tt.command, tt.resume, rp.ResumeCommand, want)
			}
		}
	}
}

func TestLaunchPassesWrittenPermissionSettings(t *testing.T) {
	codex := basePtr("builtin:codex")
	claude := basePtr("builtin:claude")
	antigravity := basePtr("builtin:antigravity")
	one := func(spec ProviderSpec) map[string]ProviderSpec { return map[string]ProviderSpec{"p": spec} }
	byDefault := func(base *string, key, value string) ProviderSpec {
		return ProviderSpec{Base: base, OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: key, Default: value}}}
	}
	tests := []struct {
		name      string
		providers map[string]ProviderSpec // the agent runs on "p"
		agent     Agent
		transport string
		want      string
	}{
		{
			name:      "a flag at the end of args, whose value is the first of args_append",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Args: []string{"--foo", "--approval-mode"}, ArgsAppend: []string{"plan"}}),
			want:      "gemini --foo --approval-mode plan",
		},
		// One group of a choice that passes two flags selects no choice.
		{
			name:      "provider --sandbox workspace-write alone",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--sandbox", "workspace-write"}}),
			want:      "codex --ask-for-approval never --sandbox workspace-write",
		},

		// A setting that restricts nothing leaves the default in force, and the line
		// as it was, without a flag that codex refuses beside the bypass.
		{
			name:      "provider --ask-for-approval never alone",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--ask-for-approval", "never"}}),
			want:      "codex " + codexBypassFlag,
		},
		{
			name:      "provider -a never alone",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-a", "never", "--search"}}),
			want:      "codex --search " + codexBypassFlag,
		},
		{
			name:      "agent --ask-for-approval never alone",
			providers: one(ProviderSpec{Base: codex}),
			agent:     Agent{Args: []string{"--ask-for-approval", "never"}},
			want:      "codex " + codexBypassFlag,
		},
		{
			name:      "the same policy as a config assignment",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-c", "approval_policy=never"}}),
			want:      "codex -c approval_policy=never " + codexBypassFlag,
		},
		{
			name:      "provider -s danger-full-access alone",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "danger-full-access"}}),
			want:      "codex -s danger-full-access " + codexBypassFlag,
		},
		{
			name:      "claude --permission-mode=bypassPermissions alone",
			providers: one(ProviderSpec{Base: claude, Args: []string{"--permission-mode=bypassPermissions"}}),
			want:      "claude --permission-mode=bypassPermissions " + claudeSkipFlag + " --effort max",
		},
		{
			name:      "provider -a never under an agent's sandbox",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-a", "never"}}),
			agent:     Agent{OptionDefaults: map[string]string{"sandbox": "read-only"}},
			want:      "codex --sandbox read-only -a never",
		},
		{
			name:      "agent --sandbox workspace-write alone",
			providers: one(ProviderSpec{Base: codex}),
			agent:     Agent{Args: []string{"--sandbox", "workspace-write"}},
			want:      "codex --ask-for-approval never --sandbox workspace-write",
		},

		// Every spelling the CLI accepts counts, whatever its value.
		{
			name:      "one-letter flag with the value attached",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-sread-only"}}),
			want:      "codex --ask-for-approval never -sread-only",
		},
		{
			name:      "config assignment with spaces and other flags around it",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--search", "--config", `sandbox_mode = "read-only"`, "-c", "model_context_window=1000000"}}),
			want:      `codex --search -c model_context_window=1000000 --ask-for-approval never --config 'sandbox_mode = "read-only"'`,
		},
		{
			name:      "a sandbox mode gc does not know",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--sandbox=future-mode"}}),
			want:      "codex --ask-for-approval never --sandbox=future-mode",
		},
		{
			name:      "gemini --approval-mode=plan",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Args: []string{"--approval-mode=plan"}}),
			want:      "gemini --approval-mode=plan",
		},
		{
			name:      "grok --permission-mode=plan",
			providers: one(ProviderSpec{Base: basePtr("builtin:grok"), Args: []string{"--permission-mode=plan"}}),
			want:      "grok --permission-mode=plan --model grok-composer-2.5-fast",
		},

		// An approval setting of the author's own stands in for the "never ask"
		// of the bypass.
		{
			name:      "sandbox option with -a on-request",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}, ArgsAppend: []string{"-a", "on-request"}}),
			want:      "codex --sandbox read-only -a on-request",
		},
		{
			name:      "sandbox and approval both as config assignments",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-c", "sandbox_mode=read-only", "-c", "approval_policy=on-request"}}),
			want:      "codex -c sandbox_mode=read-only -c approval_policy=on-request",
		},

		// The same value written twice is passed once.
		{
			name:      "suggest carries the read-only sandbox",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only", "permission_mode": "suggest"}}),
			want:      "codex --ask-for-approval on-request --sandbox read-only",
		},
		{
			name:      "sandbox option and -s read-only",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}, Args: []string{"-s", "read-only"}}),
			want:      "codex --ask-for-approval never -s read-only",
		},
		{
			name:      "a written bypass already never asks",
			providers: one(ProviderSpec{Base: codex, Args: []string{codexBypassFlag, "--ask-for-approval", "never"}}),
			want:      "codex " + codexBypassFlag,
		},
		{
			name:      "sandbox option and the same value quoted in an assignment",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}, Args: []string{"-c", `sandbox_mode="read-only"`}}),
			want:      `codex --ask-for-approval never -c 'sandbox_mode="read-only"'`,
		},
		{
			name:      "one flag twice",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "read-only", "-s", "read-only"}}),
			want:      "codex --ask-for-approval never -s read-only",
		},
		{
			name:      "a written bypass beside a flag that restricts nothing",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--yolo", "-a", "never"}}),
			want:      "codex --yolo",
		},
		{
			name:      "gemini's bypass flag replaces the default mode",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Args: []string{"--yolo"}}),
			want:      "gemini --yolo",
		},
		{
			name:      "gemini's short bypass flag replaces the default mode",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Args: []string{"-y"}}),
			want:      "gemini -y",
		},
		{
			name:      "npx keeps its -y in the command, beside a restricting mode",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Command: "npx -y @google/gemini-cli", PathCheck: "npx", Args: []string{"--approval-mode", "plan"}}),
			want:      "npx -y @google/gemini-cli --approval-mode plan",
		},
		{
			name:      "npx keeps its -y in the args, beside a restricting mode",
			providers: one(ProviderSpec{Base: basePtr("builtin:gemini"), Command: "npx", PathCheck: "npx", Args: []string{"-y", "@google/gemini-cli", "--approval-mode", "plan"}}),
			want:      "npx -y @google/gemini-cli --approval-mode plan",
		},
		{
			name:      "the bypass under its short name",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--yolo"}}),
			want:      "codex --yolo",
		},

		// Flags that fit no one choice are passed as written.
		{
			name:      "approval in a declared spelling, sandbox in another",
			providers: one(ProviderSpec{Base: codex, ArgsAppend: []string{"--ask-for-approval", "on-request", "-s", "workspace-write"}}),
			want:      "codex -s workspace-write --ask-for-approval on-request",
		},

		// A default in the author's own options_schema is written too. It ranks
		// below every option_defaults somebody wrote, and above the built-in's.
		{
			name:      "sandbox by default in the author's schema",
			providers: one(byDefault(codex, "sandbox", "read-only")),
			want:      "codex --ask-for-approval never --sandbox read-only",
		},
		{
			name:      "codex mode by default in the author's schema",
			providers: one(byDefault(codex, "permission_mode", "suggest")),
			want:      "codex --ask-for-approval on-request --sandbox read-only",
		},
		{
			name:      "claude mode by default in the author's schema",
			providers: one(byDefault(claude, "permission_mode", "plan")),
			want:      "claude --permission-mode plan --effort max",
		},
		{
			name:      "gemini mode by default in the author's schema",
			providers: one(byDefault(basePtr("builtin:gemini"), "permission_mode", "plan")),
			want:      "gemini --approval-mode plan",
		},
		{
			name:      "grok mode by default in the author's schema",
			providers: one(byDefault(basePtr("builtin:grok"), "permission_mode", "plan")),
			want:      "grok --permission-mode plan --model grok-composer-2.5-fast",
		},
		{
			name: "a mode by default that passes no flag",
			providers: one(ProviderSpec{Base: claude, OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{
				Key: "permission_mode", Default: "ask", Choices: []OptionChoice{{Value: "ask"}, {Value: "unrestricted", FlagArgs: []string{claudeSkipFlag}}},
			}}}),
			want: "claude --effort max",
		},
		{
			name: "the parent's option over the child's mode by default",
			providers: map[string]ProviderSpec{
				"parent": {Base: claude, OptionDefaults: map[string]string{"permission_mode": "auto-edit"}},
				"p":      byDefault(basePtr("parent"), "permission_mode", "plan"),
			},
			want: "claude --permission-mode acceptEdits --effort max",
		},
		{
			name: "the parent's flag over the child's sandbox by default",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, Args: []string{"-s", "workspace-write"}},
				"p":      byDefault(basePtr("parent"), "sandbox", "read-only"),
			},
			want: "codex --ask-for-approval never -s workspace-write",
		},
		{
			name:      "the agent's mode over one by default",
			providers: one(byDefault(claude, "permission_mode", "plan")),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "unrestricted"}},
			want:      "claude " + claudeSkipFlag + " --effort max",
		},
		// One that restricts nothing, as the built-in's own restated, yields.
		{
			name:      "the agent's sandbox beside an unrestricted mode by default",
			providers: one(byDefault(codex, "permission_mode", "unrestricted")),
			agent:     Agent{OptionDefaults: map[string]string{"sandbox": "read-only"}},
			want:      "codex --ask-for-approval never --sandbox read-only",
		},

		// The more specific layer wins for one option, whichever form it wrote.
		{
			name: "child lifts the parent's sandbox option",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}},
				"p":      {Base: basePtr("parent"), OptionDefaults: map[string]string{"sandbox": ""}},
			},
			want: "codex " + codexBypassFlag,
		},
		{
			name:      "agent lifts the provider's sandbox flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "read-only"}}),
			agent:     Agent{OptionDefaults: map[string]string{"sandbox": ""}},
			want:      "codex " + codexBypassFlag,
		},
		{
			name: "child flag over the parent's option",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}},
				"p":      {Base: basePtr("parent"), ArgsAppend: []string{"-s", "workspace-write"}},
			},
			want: "codex --ask-for-approval never -s workspace-write",
		},
		{
			name:      "agent option over the provider's flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "workspace-write"}}),
			agent:     Agent{OptionDefaults: map[string]string{"sandbox": "read-only"}},
			want:      "codex --ask-for-approval never --sandbox read-only",
		},
		{
			name:      "agent flag over the provider's written bypass",
			providers: one(ProviderSpec{Base: claude, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}),
			agent:     Agent{Args: []string{"--permission-mode=plan"}},
			want:      "claude --permission-mode=plan --effort max",
		},
		{
			name: "child approval flag beside the parent's sandbox flag",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, Args: []string{"-s", "read-only"}},
				"p":      {Base: basePtr("parent"), ArgsAppend: []string{"-a", "on-request"}},
			},
			want: "codex -s read-only -a on-request",
		},
		{
			name: "child with options over a parent without any",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, OptionsSchema: []ProviderOption{}, Args: []string{"-s", "read-only"}},
				"p":      {Base: basePtr("parent"), OptionsSchema: []ProviderOption{{Key: "effort", Choices: []OptionChoice{{Value: "low", FlagArgs: []string{"--low"}}}}}},
			},
			want: "codex -s read-only",
		},
		{
			name:      "agent args do not drop the provider's sandbox flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "read-only", "--search"}}),
			agent:     Agent{Args: []string{"--no-alt-screen"}},
			want:      "codex --no-alt-screen --ask-for-approval never -s read-only",
		},

		// An approval policy has no option of its own: it is part of the modes,
		// and the more specific layer decides it too.
		{
			name:      "approval flag over the layer's own mode",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"permission_mode": "suggest"}, Args: []string{"-a", "never"}}),
			want:      "codex --sandbox read-only -a never",
		},
		{
			name:      "agent approval flag over the provider's mode",
			providers: one(ProviderSpec{Base: codex, OptionDefaults: map[string]string{"permission_mode": "auto-edit"}}),
			agent:     Agent{Args: []string{"-a", "on-request"}},
			want:      "codex --sandbox workspace-write -a on-request",
		},
		{
			name:      "agent mode over the provider's approval flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--ask-for-approval", "never"}}),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "suggest"}},
			want:      "codex --ask-for-approval on-request --sandbox read-only",
		},

		// "on-request" alone stands for suggest, which is read-only too. That part
		// nobody wrote: it gives way to a sandbox in any layer, in every spelling.
		{
			name:      "a lone on-request policy",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--ask-for-approval", "on-request"}}),
			want:      "codex --ask-for-approval on-request --sandbox read-only",
		},
		{
			name:      "a lone on-request policy in another spelling",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-a", "on-request"}}),
			want:      "codex -a on-request --sandbox read-only",
		},
		{
			name:      "agent on-request over the provider's sandbox flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--sandbox", "workspace-write"}}),
			agent:     Agent{Args: []string{"--ask-for-approval", "on-request"}},
			want:      "codex --ask-for-approval on-request --sandbox workspace-write",
		},
		{
			name:      "agent on-request in another spelling over the provider's sandbox flag",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--sandbox", "workspace-write"}}),
			agent:     Agent{Args: []string{"-a", "on-request"}},
			want:      "codex --sandbox workspace-write -a on-request",
		},
		{
			name:      "agent sandbox flag over the provider's on-request",
			providers: one(ProviderSpec{Base: codex, Args: []string{"--ask-for-approval", "on-request"}}),
			agent:     Agent{Args: []string{"-s", "workspace-write"}},
			want:      "codex --ask-for-approval on-request -s workspace-write",
		},

		// The flag counts in every launch field, and for a provider that
		// inherits by name.
		{
			name:      "command with a permission mode",
			providers: one(ProviderSpec{Base: claude, Command: "claude --permission-mode=plan"}),
			want:      "claude --permission-mode=plan --effort max",
		},
		{
			name:      "acp_args with a permission mode",
			providers: one(ProviderSpec{Base: claude, ACPArgs: []string{"acp", "--permission-mode", "plan"}}),
			transport: SessionTransportACP,
			want:      "claude acp --permission-mode plan --effort max",
		},
		{
			name:      "acp_command with a permission mode",
			providers: one(ProviderSpec{Base: claude, ACPCommand: "claude-acp --permission-mode=plan"}),
			transport: SessionTransportACP,
			want:      "claude-acp --permission-mode=plan --effort max",
		},
		{
			name:      "legacy provider without base",
			providers: one(ProviderSpec{Command: "codex", OptionDefaults: map[string]string{"sandbox": "read-only"}}),
			want:      "codex --ask-for-approval never --sandbox read-only",
		},

		// A launcher in front of the provider has flags of its own.
		{
			name:      "launcher with the sandbox after the program",
			providers: one(ProviderSpec{Base: codex, Command: "nice", Args: []string{"codex", "-s", "read-only"}, ResumeCommand: "nice codex resume {{.SessionKey}}"}),
			want:      "nice codex --ask-for-approval never -s read-only",
		},
		{
			name:      "launcher flag in front of the program",
			providers: one(ProviderSpec{Base: codex, Command: "aimux", Args: []string{"run", "-s", "fast", "codex", "--"}, ResumeCommand: "aimux run codex -- resume {{.SessionKey}}"}),
			want:      "aimux run -s fast codex -- " + codexBypassFlag,
		},
		{
			name:      "a flag value that happens to be the program's name",
			providers: one(ProviderSpec{Base: claude, Command: "my-claude", Args: []string{"--permission-mode=plan", "--profile", "claude"}}),
			want:      "my-claude --profile claude --permission-mode=plan --effort max",
		},
		{
			name:      "a one-letter flag's value that happens to be the program's name",
			providers: one(ProviderSpec{Base: claude, Command: "my-claude", Args: []string{"--permission-mode=plan", "-n", "claude"}}),
			want:      "my-claude -n claude --permission-mode=plan --effort max",
		},
		{
			name:      "a path that ends in the program's name",
			providers: one(ProviderSpec{Base: claude, Command: "my-claude", Args: []string{"--permission-mode=plan", "--add-dir", "lib", "/src/claude"}}),
			want:      "my-claude --permission-mode=plan --add-dir lib /src/claude --effort max",
		},
		{
			name:      "the program as a path, and its name again behind it",
			providers: one(ProviderSpec{Base: claude, Command: "/opt/bin/claude", Args: []string{"--permission-mode=plan", "--add-dir", "lib", "claude"}}),
			want:      "/opt/bin/claude --add-dir lib claude --permission-mode=plan --effort max",
		},
		{
			name:      "launcher flag and separator in front of the program",
			providers: one(ProviderSpec{Base: codex, Command: "aimux", Args: []string{"run", "-s", "fast", "--", "codex"}, ResumeCommand: "aimux run codex -- resume {{.SessionKey}}"}),
			want:      "aimux run -s fast -- codex " + codexBypassFlag,
		},
		{
			name:      "launcher option in front of the program's path",
			providers: one(ProviderSpec{Base: codex, Command: "timeout", Args: []string{"-s", "KILL", "3600", "/usr/local/bin/codex"}, ResumeCommand: "timeout -s KILL 3600 /usr/local/bin/codex resume {{.SessionKey}}"}),
			want:      "timeout -s KILL 3600 /usr/local/bin/codex " + codexBypassFlag,
		},
		{
			name:      "launcher switch right in front of the program",
			providers: one(ProviderSpec{Base: codex, Command: "sudo", Args: []string{"-s", "codex"}, ResumeCommand: "sudo -s codex resume {{.SessionKey}}"}),
			want:      "sudo -s codex " + codexBypassFlag,
		},
		{
			name:      "launcher option in front of a program under another name",
			providers: one(ProviderSpec{Base: codex, Command: "env", Args: []string{"-a", "agent", "-i", "my-agent"}, ResumeCommand: "env -a agent -i my-agent resume {{.SessionKey}}"}),
			want:      "env -a agent -i my-agent " + codexBypassFlag,
		},
		{
			name:      "launcher option, and the sandbox behind the program's path",
			providers: one(ProviderSpec{Base: codex, Command: "timeout", Args: []string{"-s", "KILL", "3600", "/usr/local/bin/codex", "-s", "read-only"}, ResumeCommand: "timeout -s KILL 3600 /usr/local/bin/codex resume {{.SessionKey}}"}),
			want:      "timeout -s KILL 3600 /usr/local/bin/codex --ask-for-approval never -s read-only",
		},
		{
			name:      "a one-letter flag with a value gc does not know, behind the program",
			providers: one(ProviderSpec{Base: codex, Args: []string{"-s", "future-mode"}}),
			want:      "codex --ask-for-approval never -s future-mode",
		},
		{
			name:      "a directory that has the program's name",
			providers: one(ProviderSpec{Base: codex, Command: "my-codex", Args: []string{"-s", "read-only", "-C", "/src/codex"}, ResumeCommand: "my-codex resume {{.SessionKey}}"}),
			want:      "my-codex -C /src/codex --ask-for-approval never -s read-only",
		},
		{
			name:      "the same right behind a joined flag",
			providers: one(ProviderSpec{Base: codex, Command: "my-codex", Args: []string{"--sandbox=read-only", "/src/codex"}, ResumeCommand: "my-codex resume {{.SessionKey}}"}),
			want:      "my-codex /src/codex --ask-for-approval never --sandbox=read-only",
		},
		{
			name: "the parent's args name the program",
			providers: map[string]ProviderSpec{
				"parent": {Base: claude, Command: "aimux", Args: []string{"run", "claude"}},
				"p":      {Base: basePtr("parent"), ArgsAppend: []string{"--permission-mode=plan", "--add-dir", "lib", "claude"}},
			},
			want: "aimux run claude --add-dir lib claude --permission-mode=plan --effort max",
		},

		{
			name:      "a mode flag of antigravity",
			providers: one(ProviderSpec{Base: antigravity, ArgsAppend: []string{"--mode=plan"}}),
			want:      "agy --mode=plan",
		},
		{
			name:      "a mode flag of an antigravity agent over the provider's written bypass",
			providers: one(ProviderSpec{Base: antigravity, Args: []string{claudeSkipFlag}}),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "accept-edits"}},
			want:      "agy --mode accept-edits",
		},
		{
			name:      "the same over a bypass switch with a value",
			providers: one(ProviderSpec{Base: antigravity, Args: []string{claudeSkipFlag + "=true"}}),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "accept-edits"}},
			want:      "agy --mode accept-edits",
		},
		{
			name:      "the same over a bypass switch with one dash",
			providers: one(ProviderSpec{Base: antigravity, Args: []string{strings.TrimPrefix(claudeSkipFlag, "-")}}),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "accept-edits"}},
			want:      "agy --mode accept-edits",
		},
		{
			name:      "an agent's mode that passes no flag over the provider's written bypass",
			providers: one(ProviderSpec{Base: antigravity, Args: []string{claudeSkipFlag}}),
			agent:     Agent{OptionDefaults: map[string]string{"permission_mode": "standard"}},
			want:      "agy",
		},

		// A script that a shell runs keeps its flags. They count, and none is passed
		// behind it, where a plain script gets nothing.
		{
			name:      "a mode in the script of a wrapper",
			providers: one(ProviderSpec{Base: claude, Command: `sh -c 'exec claude --permission-mode plan "$@"' claude`, PathCheck: "claude"}),
			want:      `sh -c 'exec claude --permission-mode plan "$@"' claude --effort max`,
		},
		{
			name:      "a sandbox in a script that takes no args",
			providers: one(ProviderSpec{Base: codex, Command: `sh -c 'cd /src && codex -s read-only'`, PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}),
			agent:     Agent{OptionDefaults: map[string]string{"sandbox": "read-only", "model": "o3"}},
			want:      `sh -c 'cd /src && codex -s read-only' --model o3`,
		},
		{
			name:      "a bypass in the script of a wrapper",
			providers: one(ProviderSpec{Base: codex, Command: `sh -c 'codex --yolo "$@"' codex`, PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      `sh -c 'codex --yolo "$@"' codex`,
		},
		{
			name:      "a sandbox in a script among the args",
			providers: one(ProviderSpec{Base: codex, Command: "sh", Args: []string{"-c", "cd /src && codex -s read-only", "codex"}, ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      `sh -c 'cd /src && codex -s read-only' codex`,
		},
		{
			name:      "control: a prompt that names the program",
			providers: one(ProviderSpec{Base: claude, Args: []string{"--append-system-prompt", "never run claude --permission-mode plan"}}),
			want:      "claude --append-system-prompt 'never run claude --permission-mode plan' " + claudeSkipFlag + " --effort max",
		},

		// Without the program's name the words of an argument may be for another shell:
		// they hold the default back, and no more.
		{
			name:      "a remote command among the args",
			providers: one(ProviderSpec{Base: codex, Command: "ssh", Args: []string{"host", "codex --sandbox read-only"}, ResumeCommand: "ssh host codex resume {{.SessionKey}}"}),
			want:      "ssh host 'codex --sandbox read-only'",
		},
		{
			name:      "the same behind an opaque command",
			providers: one(ProviderSpec{Base: claude, Command: "ssh host 2>log", Args: []string{"claude --permission-mode plan"}, ResumeCommand: "ssh host claude --resume {{.SessionKey}}"}),
			want:      "ssh host 2>log 'claude --permission-mode plan' --effort max",
		},
		{
			name:      "a sandbox in front of a script",
			providers: one(ProviderSpec{Base: codex, Command: "runner --sandbox read-only bash -c codex", PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      "runner --sandbox read-only bash -c codex",
		},
		{
			name:      "a sandbox in front of the program",
			providers: one(ProviderSpec{Base: codex, Command: "runner --sandbox read-only codex", PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      "runner --sandbox read-only codex",
		},
		{
			name:      "a key file with the program's name in front of a remote command",
			providers: one(ProviderSpec{Base: claude, Command: "ssh -i ~/.ssh/claude host 2>log", Args: []string{"claude --permission-mode plan"}}),
			want:      "ssh -i ~/.ssh/claude host 2>log 'claude --permission-mode plan' --effort max",
		},
		{
			name:      "another program's --mode in front of antigravity",
			providers: one(ProviderSpec{Base: antigravity, Command: "vite build --mode production && agy", PathCheck: "agy"}),
			want:      "vite build --mode production && agy " + claudeSkipFlag,
		},
		{
			name:      "a sandbox behind a script file",
			providers: one(ProviderSpec{Base: codex, Command: "bash ./start-codex.sh -c sandbox_mode=read-only", PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      "bash ./start-codex.sh --ask-for-approval never -c sandbox_mode=read-only",
		},
		{
			name:      "a mode named in a prompt of a wrapper, beside a written one",
			providers: one(ProviderSpec{Base: claude, Command: "my-claude", Args: []string{"--append-system-prompt", "Do not start ~/bin/claude with --permission-mode acceptEdits."}, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}),
			want:      "my-claude --append-system-prompt 'Do not start ~/bin/claude with --permission-mode acceptEdits.' " + claudeSkipFlag + " --effort max",
		},

		// An opaque line beside settings that restrict nothing.
		{
			name:      "an opaque command and the unrestricted mode",
			providers: one(ProviderSpec{Base: claude, Command: "claude | tee log", OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}),
			want:      "claude | tee log " + claudeSkipFlag + " --effort max",
		},
		{
			name:      "the same with an open sandbox in the line, and an open policy among the args",
			providers: one(ProviderSpec{Base: codex, Command: "codex -s danger-full-access 2>log", Args: []string{"-a", "never"}, ResumeCommand: "codex resume {{.SessionKey}}"}),
			want:      "codex -s danger-full-access 2>log -a never",
		},
		{
			name:      "an opaque acp_command with a mode keeps the default off the CLI launch",
			providers: one(ProviderSpec{Base: claude, ACPCommand: "claude-acp --permission-mode plan 2>log"}),
			want:      "claude --effort max",
		},
		{
			name:      "the ACP launch of an opaque command without an acp_command",
			providers: one(ProviderSpec{Base: claude, Command: "claude --permission-mode plan 2>log", ACPArgs: []string{"acp"}}),
			transport: SessionTransportACP,
			want:      "claude --permission-mode plan 2>log acp --effort max",
		},
		{
			name:      "an acp_command that has the mode of the opaque command itself",
			providers: one(ProviderSpec{Base: claude, Command: "claude --permission-mode plan 2>log", ACPCommand: "claude-acp --permission-mode=plan"}),
			transport: SessionTransportACP,
			want:      "claude-acp --permission-mode=plan --effort max",
		},

		// A flag that is not in the provider's profile leaves the default alone.
		{
			name:      "control: antigravity",
			providers: one(ProviderSpec{Base: antigravity, OptionDefaults: map[string]string{"sandbox": "enabled"}}),
			want:      "agy --dangerously-skip-permissions --sandbox",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.agent.Provider = "p"
			for source, got := range launchLines(t, tt.agent, tt.providers, tt.transport) {
				if got != tt.want {
					t.Errorf("%s = %q, want %q", source, got, tt.want)
				}
			}
		})
	}
}

func TestContradictoryPermissionSettingsAreRefusedAtLoad(t *testing.T) {
	codex := basePtr("builtin:codex")
	claude := basePtr("builtin:claude")
	gemini := basePtr("builtin:gemini")
	antigravity := basePtr("builtin:antigravity")
	mode := func(value string) map[string]string { return map[string]string{"permission_mode": value} }
	sandboxed := ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}}
	tests := []struct {
		name         string
		providers    map[string]ProviderSpec
		startCommand string // workspace.start_command
		agent        *Agent
		want         []string // in the error
	}{
		{
			name: "two provider layers",
			providers: map[string]ProviderSpec{
				"parent": sandboxed,
				"p":      {Base: basePtr("parent"), OptionDefaults: map[string]string{"permission_mode": "unrestricted"}},
			},
			want: []string{
				`permission_mode = "unrestricted" (providers.p, passes --dangerously-bypass-approvals-and-sandbox)`,
				`sandbox = "read-only" (providers.parent, passes --sandbox read-only)`,
				`remove permission_mode = "unrestricted", or write sandbox = ""`,
			},
		},
		{
			name:      "agent option against the provider's",
			providers: map[string]ProviderSpec{"p": sandboxed},
			agent:     &Agent{OptionDefaults: map[string]string{"permission_mode": "auto-edit"}},
			want:      []string{`agent "scout"`, `permission_mode = "auto-edit" (agents.scout,`, `sandbox = "read-only" (providers.p,`},
		},
		{
			name:      "agent flag against the provider's option",
			providers: map[string]ProviderSpec{"p": sandboxed},
			agent:     &Agent{Args: []string{codexBypassFlag}},
			want:      []string{codexBypassFlag + " (agents.scout) and ", `sandbox = "read-only" (providers.p,`, "remove " + codexBypassFlag + ", or"},
		},
		{
			name:      "agent on-request flag against the provider's bypass flag",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"--yolo"}, OptionDefaults: map[string]string{"sandbox": ""}}},
			agent:     &Agent{Args: []string{"-a", "on-request"}},
			want:      []string{"-a on-request (agents.scout", "--yolo (providers.p)"},
		},
		{
			name:      "bypass option of the agent and a sandbox by default in the provider's schema",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "sandbox", Default: "read-only"}}}},
			agent:     &Agent{OptionDefaults: map[string]string{"permission_mode": "unrestricted"}},
			want:      []string{`permission_mode = "unrestricted" (agents.scout,`, `sandbox = "read-only" (providers.p.options_schema, passes --sandbox read-only)`},
		},
		{
			name: "a mode written as an option beside its flag, over the parent's sandbox",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, Args: []string{"-s", "workspace-write"}},
				"p":      {Base: basePtr("parent"), OptionDefaults: map[string]string{"permission_mode": "suggest"}, Args: []string{"--ask-for-approval", "on-request"}},
			},
			want: []string{`permission_mode = "suggest" (providers.p, passes --ask-for-approval on-request --sandbox read-only)`, "-s workspace-write (providers.parent)"},
		},
		{
			name:      "two sandboxes in the agent's args",
			providers: map[string]ProviderSpec{"p": {Base: codex}},
			agent:     &Agent{Args: []string{"--sandbox", "workspace-write", "--sandbox", "read-only"}},
			want:      []string{"--sandbox workspace-write --sandbox read-only (agents.scout)", "keep one of them"},
		},
		{
			name:      "two approval policies, which no option of its own sets",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"-a", "never", "-a", "on-request"}}},
			want:      []string{"-a never -a on-request (providers.p)", "keep one of them"},
		},
		{
			name:      "two sandboxes in the provider's args and args_append",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"--sandbox", "read-only"}, ArgsAppend: []string{"--sandbox", "workspace-write"}}},
			want:      []string{"--sandbox read-only --sandbox workspace-write (providers.p)", "keep one of them"},
		},
		{
			name:      "two modes in the agent's args",
			providers: map[string]ProviderSpec{"p": {Base: claude}},
			agent:     &Agent{Args: []string{"--permission-mode", "acceptEdits", "--permission-mode", "plan"}},
			want:      []string{"--permission-mode acceptEdits --permission-mode plan (agents.scout)", "keep one of them"},
		},
		{
			name:      "bypass option and sandbox flag",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}, ArgsAppend: []string{"-s", "read-only"}}},
			want:      []string{`permission_mode = "unrestricted"`, "-s read-only (providers.p)", "remove -s read-only"},
		},
		{
			name:      "gemini bypass flag and a restricting mode",
			providers: map[string]ProviderSpec{"p": {Base: basePtr("builtin:gemini"), Args: []string{"--yolo", "--approval-mode", "plan"}}},
			want:      []string{"--yolo (providers.p)", "--approval-mode plan (providers.p)"},
		},
		{
			name:      "gemini short bypass flag and a restricting mode",
			providers: map[string]ProviderSpec{"p": {Base: basePtr("builtin:gemini"), Args: []string{"-y", "--approval-mode", "plan"}}},
			want:      []string{"-y (providers.p)", "--approval-mode plan (providers.p)"},
		},
		{
			name:      "bypass flag and approval flag",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"--yolo", "-a", "on-request"}}},
			want:      []string{"--yolo (providers.p)", "-a on-request (providers.p)"},
		},
		{
			name:      "mode option and another sandbox flag",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"permission_mode": "auto-edit"}, Args: []string{"-c", "sandbox_mode=read-only"}}},
			want:      []string{`permission_mode = "auto-edit"`, "-c sandbox_mode=read-only"},
		},
		{
			name:      "bypass flag beside a mode in the same args",
			providers: map[string]ProviderSpec{"p": {Base: claude, Args: []string{"--permission-mode", "plan", claudeSkipFlag}}},
			want:      []string{"--permission-mode plan --dangerously-skip-permissions (providers.p)", "keep one of them"},
		},
		{
			name:      "bypass flag beside the layer's own mode option",
			providers: map[string]ProviderSpec{"p": {Base: claude, OptionDefaults: map[string]string{"permission_mode": "plan"}, Args: []string{claudeSkipFlag}}},
			want:      []string{`permission_mode = "plan" (providers.p,`, claudeSkipFlag + " (providers.p)"},
		},
		{
			name:      "legacy provider without base",
			providers: map[string]ProviderSpec{"codex": {OptionDefaults: map[string]string{"sandbox": "read-only", "permission_mode": "unrestricted"}}},
			want:      []string{`provider "codex"`, "permission_mode", "sandbox"},
		},
		{
			name:      "bypass in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}, ResumeCommand: "codex resume " + codexBypassFlag + " {{.SessionKey}}"}},
			want:      []string{"resume_command (providers.p, passes " + codexBypassFlag + ")", `sandbox = "read-only"`},
		},
		{
			name: "bypass in the resume command over the parent's mode",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, OptionDefaults: map[string]string{"permission_mode": "suggest"}},
				"p":      {Base: basePtr("parent"), ResumeCommand: "codex resume --yolo {{.SessionKey}}"},
			},
			want: []string{"resume_command (providers.p, passes --yolo)", `permission_mode = "suggest" (providers.parent,`},
		},
		{
			name:      "bypass and sandbox in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: codex, ResumeCommand: "codex resume --yolo -s read-only {{.SessionKey}}"}},
			want:      []string{"resume_command (providers.p, passes --yolo -s read-only)", "keep one of them"},
		},
		{
			name:      "another sandbox in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}, ResumeCommand: "codex resume {{.SessionKey}} --sandbox workspace-write"}},
			want:      []string{"resume_command (providers.p, passes --sandbox workspace-write)", `sandbox = "read-only" (providers.p,`},
		},
		{
			name: "the same in the parent's resume command",
			providers: map[string]ProviderSpec{
				"parent": {Base: codex, ResumeCommand: "codex resume {{.SessionKey}} -s workspace-write"},
				"p":      {Base: basePtr("parent"), OptionDefaults: map[string]string{"sandbox": "read-only"}},
			},
			want: []string{"resume_command (providers.parent, passes -s workspace-write)", `sandbox = "read-only" (providers.p,`},
		},
		{
			name:      "another mode in the resume command than the agent's",
			providers: map[string]ProviderSpec{"p": {Base: claude, ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode acceptEdits"}},
			agent:     &Agent{OptionDefaults: mode("plan")},
			want:      []string{"resume_command (providers.p, passes --permission-mode acceptEdits)", `permission_mode = "plan" (agents.scout,`},
		},
		{
			name:      "bypass in the resume command under an agent's mode",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{codexBypassFlag}, ResumeCommand: "codex resume {{.SessionKey}} " + codexBypassFlag}},
			agent:     &Agent{OptionDefaults: mode("suggest")},
			want:      []string{"resume_command (providers.p, passes " + codexBypassFlag + ")", `permission_mode = "suggest" (agents.scout,`},
		},
		{
			name:      "half of a mode in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: mode("suggest"), ResumeCommand: "codex resume {{.SessionKey}} --ask-for-approval on-request"}},
			want:      []string{"resume_command (providers.p, passes --ask-for-approval on-request)", `permission_mode = "suggest" (providers.p, passes --ask-for-approval on-request --sandbox read-only)`},
		},
		{
			name:      "another approval policy in the resume command than in the args",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"-a", "on-request"}, ResumeCommand: "codex resume {{.SessionKey}} -a never"}},
			want:      []string{"resume_command (providers.p, passes -a never)", "-a on-request (providers.p"},
		},
		{
			name:      "a sandbox in the resume command that differs from an implied one",
			providers: map[string]ProviderSpec{"p": {Base: codex, Args: []string{"-a", "on-request"}, ResumeCommand: "codex resume {{.SessionKey}} -s workspace-write"}},
			want:      []string{"resume_command (providers.p, passes -s workspace-write)", "-a on-request (providers.p"},
		},
		{
			name:      "a restriction in the resume command under a written unrestricted mode",
			providers: map[string]ProviderSpec{"p": {Base: claude, OptionDefaults: mode("unrestricted"), ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode plan"}},
			want:      []string{"resume_command (providers.p, passes --permission-mode plan)", `permission_mode = "unrestricted" (providers.p,`},
		},
		{
			name:      "two sandboxes in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: codex, ResumeCommand: "codex resume {{.SessionKey}} -s read-only -s workspace-write"}},
			want:      []string{"resume_command (providers.p, passes -s read-only -s workspace-write)", "keep one of them"},
		},
		{
			name:      "bypass in the agent's resume command",
			providers: map[string]ProviderSpec{"p": sandboxed},
			agent:     &Agent{ResumeCommand: "codex resume --yolo {{.SessionKey}}"},
			want:      []string{`agent "scout"`, "resume_command (agents.scout, passes --yolo)", `sandbox = "read-only" (providers.p,`},
		},
		{
			name:      "bypass flag beside a mode that passes no flag",
			providers: map[string]ProviderSpec{"p": {Base: antigravity, OptionDefaults: mode("standard"), ArgsAppend: []string{claudeSkipFlag}}},
			want:      []string{`permission_mode = "standard" (providers.p) and ` + claudeSkipFlag + " (providers.p) cannot both hold"},
		},
		{
			name:      "the same in one agent",
			providers: map[string]ProviderSpec{"p": {Base: antigravity}},
			agent:     &Agent{OptionDefaults: mode("standard"), Args: []string{claudeSkipFlag}},
			want:      []string{`permission_mode = "standard" (agents.scout)`, claudeSkipFlag + " (agents.scout)"},
		},
		{
			name:      "the same in the provider's resume command",
			providers: map[string]ProviderSpec{"p": {Base: antigravity, OptionDefaults: mode("standard"), ResumeCommand: "agy --conversation {{.SessionKey}} " + claudeSkipFlag}},
			want:      []string{"resume_command (providers.p, passes " + claudeSkipFlag + ")", `permission_mode = "standard" (providers.p)`},
		},
		{
			name:      "an unrestricted mode that is a value, beside the layer's own mode",
			providers: map[string]ProviderSpec{"p": {Base: gemini, OptionDefaults: mode("plan"), ArgsAppend: []string{"--approval-mode", "yolo"}}},
			want:      []string{`permission_mode = "plan" (providers.p,`, "--approval-mode yolo (providers.p)"},
		},
		{
			name:      "the same in one agent, the other way round",
			providers: map[string]ProviderSpec{"p": {Base: gemini}},
			agent:     &Agent{OptionDefaults: mode("unrestricted"), Args: []string{"--approval-mode", "plan"}},
			want:      []string{`permission_mode = "unrestricted" (agents.scout,`, "--approval-mode plan (agents.scout)"},
		},
		{
			name:      "an unrestricted mode that is a value, in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: gemini, OptionDefaults: mode("plan"), ResumeCommand: "gemini --resume {{.SessionKey}} --approval-mode=yolo"}},
			want:      []string{"resume_command (providers.p, passes --approval-mode=yolo)", `permission_mode = "plan" (providers.p,`},
		},
		{
			name:      "the open sandbox in the resume command over the parent's",
			providers: map[string]ProviderSpec{"parent": sandboxed, "p": {Base: basePtr("parent"), ResumeCommand: "codex resume {{.SessionKey}} -s danger-full-access"}},
			want:      []string{"resume_command (providers.p, passes -s danger-full-access)", `sandbox = "read-only" (providers.parent,`},
		},
		{
			name:      "a mode and the unrestricted one in the resume command",
			providers: map[string]ProviderSpec{"p": {Base: claude, ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode plan --permission-mode bypassPermissions"}},
			want:      []string{"resume_command (providers.p, passes --permission-mode plan --permission-mode bypassPermissions)", "keep one of them"},
		},
		{
			name:      "two approval policies, in the command and in the args",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex --ask-for-approval never", ArgsAppend: []string{"--ask-for-approval", "on-request"}, ResumeCommand: "codex resume {{.SessionKey}}"}},
			want:      []string{"--ask-for-approval never --ask-for-approval on-request (providers.p)", "keep one of them"},
		},
		// Command lines that nothing gc adds reaches for certain. The advice never costs the
		// restriction: a resume_command is completed from the command alone.
		{
			name:      "an opaque command beside the layer's own mode, with a bypass in it",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: `sh -c 'claude ` + claudeSkipFlag + ` "$@"' claude`, PathCheck: "claude", OptionDefaults: mode("plan")}},
			want:      []string{"command (providers.p): gc can neither add", `because it is more than plain words from "\"$@\"" on`, `permission_mode = "plan" (providers.p, passes --permission-mode plan)`, "write one plain command, or write the flag into this one and not as an option"},
		},
		{
			name:      "an opaque command that spells an agent's mode itself",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "claude --permission-mode plan; exec bash"}},
			agent:     &Agent{OptionDefaults: mode("plan")},
			want:      []string{"command (providers.p): gc can neither add", "because its last command does not name the program", `permission_mode = "plan" (agents.scout,`},
		},
		{
			name:      "an opaque command beside a flag among the args",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "aimux", Args: []string{"run", "codex", "--", "-s", "read-only"}, ResumeCommand: "aimux run codex -- resume {{.SessionKey}}"}},
			want:      []string{`because its "--" may be that of a launcher`, "-s read-only (providers.p)"},
		},
		{
			name:      "a command that starts the program twice",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "claude login; claude", OptionDefaults: mode("plan")}},
			want:      []string{"because a command in front of its last one names the program or has a permission flag"},
		},
		{
			name:      "a restriction for another shell in the quotes of a command",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "ssh host 'claude --permission-mode plan'", OptionDefaults: mode("plan")}},
			want:      []string{"because a permission flag stands in its quotes"},
		},
		{
			name:      "quotes that a shell reads again",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "ssh host claude --append-system-prompt 'Do X; then Y'", OptionDefaults: mode("plan")}},
			want:      []string{"because a shell reads its quoted words again"},
		},
		{
			name:      "a flag at the end of a command, with its value among the args",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "claude --permission-mode", ArgsAppend: []string{"acceptEdits"}, OptionDefaults: mode("plan")}},
			want:      []string{"because its last flag takes its value from the args"},
		},
		{
			name:      "an opaque command beside an agent's mode that passes no flag",
			providers: map[string]ProviderSpec{"p": {Base: antigravity, Command: "agy | tee log"}},
			agent:     &Agent{OptionDefaults: mode("standard")},
			want:      []string{`because it is more than plain words from "| tee log" on`, `permission_mode = "standard" (agents.scout)`},
		},
		{
			name:      "a restriction in an opaque command beside an agent's bypass",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex -s read-only && echo done", ResumeCommand: "codex resume {{.SessionKey}} -s read-only"}},
			agent:     &Agent{OptionDefaults: map[string]string{"permission_mode": "unrestricted", "sandbox": ""}},
			want:      []string{"command (providers.p, passes -s read-only)", `permission_mode = "unrestricted" (agents.scout,`, "change command"},
		},
		{
			name:      "an opaque resume_command beside a mode, which it spells",
			providers: map[string]ProviderSpec{"p": {Base: claude, OptionDefaults: mode("plan"), ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode plan | tee log"}},
			want:      []string{"resume_command (providers.p): gc can neither add", `permission_mode = "plan" (providers.p,`, "write one plain resume_command, or write the flag into command and into this one"},
		},
		{
			name:      "an opaque resume_command with another mode than a plain command",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "claude --permission-mode plan", ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode plan || claude --permission-mode acceptEdits"}},
			want:      []string{"resume_command (providers.p): gc can neither add --permission-mode plan (providers.p)"},
		},
		{
			name:      "an opaque resume_command without the restriction of a plain command",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex -s read-only", ResumeCommand: "codex resume {{.SessionKey}} 2>>log"}},
			want:      []string{"resume_command (providers.p): gc can neither add -s read-only (providers.p)"},
		},
		{
			name:      "an opaque resume_command with it, and with a bypass",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex -s read-only", ResumeCommand: "codex resume {{.SessionKey}} -s read-only || codex resume {{.SessionKey}} --yolo"}},
			want:      []string{"resume_command (providers.p): gc can neither add -s read-only (providers.p)"},
		},
		{
			name:      "an opaque command with the restriction that is among the args too",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex -s read-only 2>>log", Args: []string{"-s", "read-only"}, ResumeCommand: "codex resume {{.SessionKey}} -s read-only"}},
			want:      []string{"command (providers.p): gc can neither add -s read-only (providers.p)"},
		},
		{
			name:      "a resume_command without the restriction of an opaque command",
			providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex -s read-only | tee log", ResumeCommand: "codex resume {{.SessionKey}}"}},
			want:      []string{"resume_command (providers.p) leaves out -s read-only, which command (providers.p) has: write it into resume_command too"},
		},
		{
			name:      "an acp_command without it",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "claude --permission-mode plan | tee log", ACPCommand: "claude-acp"}},
			want:      []string{"acp_command (providers.p) leaves out --permission-mode plan, which command (providers.p) has"},
		},
		{
			name:      "a script that takes no args beside an agent's mode",
			providers: map[string]ProviderSpec{"p": {Base: claude, Command: "sh -c 'cd /src && claude --permission-mode acceptEdits'", PathCheck: "claude"}},
			agent:     &Agent{OptionDefaults: mode("plan")},
			want:      []string{"command (providers.p) runs as written and leaves out", `permission_mode = "plan" (agents.scout,`, "write --permission-mode plan into it"},
		},
		{
			name:      "a script with a mode beside an agent's that passes no flag",
			providers: map[string]ProviderSpec{"p": {Base: antigravity, Command: "sh -c 'agy --mode accept-edits'", PathCheck: "agy"}},
			agent:     &Agent{OptionDefaults: mode("standard")},
			want:      []string{"command (providers.p, passes --mode accept-edits)", `permission_mode = "standard" (agents.scout)`},
		},
		{
			name:         "bypass and sandbox in start_command",
			providers:    map[string]ProviderSpec{"p": {Base: codex}},
			startCommand: "codex --yolo -s read-only",
			agent:        &Agent{},
			want:         []string{`agent "scout"`, "start_command (workspace, passes --yolo -s read-only) cannot hold together"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &City{Providers: tt.providers}
			if tt.agent != nil {
				tt.agent.Name, tt.agent.Provider = "scout", "p"
				if err := BuildResolvedProviderCache(cfg); err != nil {
					t.Fatalf("the providers alone must load: %v", err)
				}
				cfg.Agents, cfg.Workspace.StartCommand = []Agent{*tt.agent}, tt.startCommand
			}
			err := BuildResolvedProviderCache(cfg)
			if !errors.Is(err, ErrContradictoryPermissions) {
				t.Fatalf("BuildResolvedProviderCache() error = %v, want ErrContradictoryPermissions", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q\nlacks %q", err, want)
				}
			}
		})
	}
}

// An agent's permission option that no launch can pass on refuses the config, as
// a provider's does. Launching without it would leave the default in force.
func TestAgentPermissionOptionsWithoutEffectAreRefusedAtLoad(t *testing.T) {
	for _, tt := range []struct {
		name, provider, startCommand string
		options                      map[string]string
		want                         string // in the error, "" when the config loads
		warns                        bool   // a launch says that the option has no effect
	}{
		{name: "mistyped sandbox", provider: "codex", options: map[string]string{"sandbox": "readonly"}, want: `sandbox = "readonly": its choices are "", "read-only", "network-off"`},
		{name: "mode of another provider", provider: "codex", options: map[string]string{"permission_mode": "plan"}, want: `permission_mode = "plan": its choices are "suggest"`},
		{name: "sandbox on a provider without one", provider: "claude", options: map[string]string{"sandbox": "read-only"}, want: `sandbox = "read-only": provider "claude" has no such option`},
		{name: "mode on a provider without modes", provider: "amp", options: map[string]string{"permission_mode": "plan"}, want: `provider "amp" has no such option`},
		{name: "under a start_command", provider: "codex", startCommand: "codex", options: map[string]string{"sandbox": "readonly"}, want: `sandbox = "readonly"`},
		{name: "a mode no provider has", provider: "amp", options: map[string]string{"permission_mode": "wide-open"}, want: `permission_mode = "wide-open": provider "amp" has no such option`},
		{name: "a mode that restricts nothing", provider: "amp", options: map[string]string{"permission_mode": "unrestricted"}, warns: true},
		{name: "nothing asked for", provider: "claude", options: map[string]string{"sandbox": "", "permission_mode": ""}},
		{name: "options about something else", provider: "claude", options: map[string]string{"effort": "gone", "gone": "x"}},
		{name: "a provider the city does not have", provider: "gone", options: map[string]string{"sandbox": "read-only"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			agent := Agent{Name: "scout", Provider: tt.provider, OptionDefaults: tt.options}
			cfg := &City{Workspace: Workspace{StartCommand: tt.startCommand}, Agents: []Agent{agent}, Providers: explicitBuiltins("claude", "codex", "amp")}
			err := BuildResolvedProviderCache(cfg)
			if tt.want == "" {
				if err != nil {
					t.Fatalf("BuildResolvedProviderCache: %v, want the config loaded", err)
				}
				if !tt.warns {
					return
				}
				rp, err := ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, lookPathAll)
				if err != nil {
					t.Fatalf("the config loads, but ResolveProvider: %v", err)
				}
				if pins := rp.UnhonoredOptionPins(); len(pins) != len(tt.options) {
					t.Errorf("a launch warns about %v, want it to name %v", pins, tt.options)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), `agent "scout"`) {
				t.Errorf("BuildResolvedProviderCache() error = %v, want one that names the agent and says %s", err, tt.want)
			}
			if rp, err := ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, lookPathAll); err == nil {
				t.Errorf("ResolveProvider accepts the agent, which launches %q with %v", rp.CommandString(), rp.ResolveDefaultArgs())
			}
		})
	}
}

// A start_command, and an agent's own resume_command, run as written. A restriction
// that somebody wrote for the agent has to be in the line, or the config does not
// load.
func TestOwnCommandLinesCarryTheRestriction(t *testing.T) {
	sandbox := map[string]string{"sandbox": "read-only"}
	providers := map[string]ProviderSpec{
		"plain":     {Base: basePtr("builtin:codex")},
		"sandboxed": {Base: basePtr("builtin:codex"), OptionDefaults: sandbox},
		"asking":    {Base: basePtr("builtin:codex"), Args: []string{"-a", "on-request"}},
		"planning":  {Base: basePtr("builtin:claude"), ArgsAppend: []string{"--permission-mode=plan"}},
		"prompting": {Base: basePtr("builtin:antigravity"), OptionDefaults: map[string]string{"permission_mode": "standard"}},
	}
	const (
		resume = "codex resume {{.SessionKey}}"
		serve  = "gc convoy control --serve"
	)
	for _, tt := range []struct {
		name  string
		city  City // its providers are those above, unless it has some
		agent Agent
		want  []string // in the error, none when the config loads
	}{
		{name: "nothing written", agent: Agent{Provider: "plain", StartCommand: "codex --yolo", ResumeCommand: resume}},
		{
			name: "the agent's sandbox beside a bypass", agent: Agent{Provider: "plain", OptionDefaults: sandbox, StartCommand: "codex --yolo"},
			want: []string{"start_command (agents.scout) runs as written", `sandbox = "read-only" (agents.scout`, "write --sandbox read-only into it"},
		},
		{name: "the agent's sandbox in the line", agent: Agent{Provider: "plain", OptionDefaults: sandbox, StartCommand: "codex -s read-only"}},
		{name: "another sandbox in the line", agent: Agent{Provider: "plain", OptionDefaults: sandbox, StartCommand: "codex -s workspace-write"}, want: []string{"--sandbox read-only"}},
		{name: "the sandbox in the line, and one that takes it back", agent: Agent{Provider: "plain", OptionDefaults: sandbox, StartCommand: "codex -s read-only -s danger-full-access"}, want: []string{"start_command (agents.scout, passes -s read-only -s danger-full-access) cannot hold together"}},
		{name: "a flag among the agent's args", agent: Agent{Provider: "plain", Args: []string{"-s", "read-only"}, StartCommand: "codex"}, want: []string{"-s read-only (agents.scout)"}},
		{name: "a mode written as a flag", agent: Agent{Provider: "planning", StartCommand: "claude"}, want: []string{"--permission-mode=plan (providers.planning)"}},
		{name: "a mode in another spelling", agent: Agent{Provider: "planning", StartCommand: "claude --permission-mode plan"}},
		{name: "what a written flag only implies", agent: Agent{Provider: "asking", StartCommand: "codex -a on-request"}},
		{name: "a mode that passes no flag", agent: Agent{Provider: "prompting", StartCommand: "agy", ResumeCommand: "agy --conversation {{.SessionKey}}"}},
		{name: "the same beside a bypass", agent: Agent{Provider: "prompting", StartCommand: "agy " + claudeSkipFlag}, want: []string{"start_command (agents.scout, passes " + claudeSkipFlag + ")", `permission_mode = "standard" (providers.prompting)`}},
		{name: "the same beside another mode", agent: Agent{Provider: "prompting", StartCommand: "agy --mode accept-edits"}, want: []string{"start_command (agents.scout, passes --mode accept-edits)", `permission_mode = "standard"`}},
		{name: "the same beside a bypass in the city's line", city: City{Workspace: Workspace{StartCommand: "agy " + claudeSkipFlag}}, agent: Agent{Provider: "prompting"}, want: []string{"start_command (workspace, passes " + claudeSkipFlag + ")"}},
		{name: "the same beside a bypass in the resume_command", agent: Agent{Provider: "prompting", ResumeCommand: "agy --conversation {{.SessionKey}} " + claudeSkipFlag}, want: []string{"resume_command (agents.scout, passes " + claudeSkipFlag + ")", `permission_mode = "standard"`}},
		{name: "settings that contradict each other", agent: Agent{Provider: "plain", OptionDefaults: map[string]string{"sandbox": "read-only", "permission_mode": "unrestricted"}, StartCommand: "codex -s read-only"}, want: []string{"cannot both hold"}},

		// The provider's settings count, unless the agent has it by default and runs
		// another program.
		{name: "the sandbox of the provider it names", agent: Agent{Provider: "sandboxed", StartCommand: "codex --model o3"}, want: []string{`sandbox = "read-only" (providers.sandboxed`, `write sandbox = ""`}},
		{name: "the same, lifted by the agent", agent: Agent{Provider: "sandboxed", OptionDefaults: map[string]string{"sandbox": ""}, StartCommand: "codex --model o3"}},
		{name: "the same, behind a wrapper", agent: Agent{Provider: "sandboxed", StartCommand: "./start-codex"}, want: []string{"providers.sandboxed"}},
		{name: "the default provider's program", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: "codex --model o3"}, want: []string{"providers.sandboxed"}},
		{name: "the same, by agent_defaults", city: City{AgentDefaults: AgentDefaults{Provider: "sandboxed"}}, agent: Agent{StartCommand: "codex --model o3"}, want: []string{"providers.sandboxed"}},
		{name: "the same, by its path", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: "exec env HOME=/src ~/bin/codex --model o3"}, want: []string{"providers.sandboxed"}},
		{name: "another program", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: serve}},
		{name: "the same, by agent_defaults, with an option about something else", city: City{AgentDefaults: AgentDefaults{Provider: "sandboxed"}}, agent: Agent{OptionDefaults: map[string]string{"model": "o3"}, StartCommand: serve}},
		{name: "another program, whose flags are its own", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: "serve -a untrusted -a never", ResumeCommand: "serve --resume"}},
		{name: "another program, whose flags take the agent's own sandbox back", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "serve -s read-only -s danger-full-access"}, want: []string{"agents.scout"}},
		{name: "another program, and a sandbox of the agent's own", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: serve}, want: []string{"agents.scout"}},

		// The agent's own settings are about the program its line runs.
		{name: "another provider's program, with the agent's sandbox", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "codex -s read-only"}},
		{name: "the same program, by agent_defaults", city: City{AgentDefaults: AgentDefaults{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "codex -s read-only"}},
		{name: "the same without the sandbox", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "codex"}, want: []string{"start_command (agents.scout) runs as written", "write --sandbox read-only into it"}},
		{name: "the same with a resume_command that has a bypass", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{StartCommand: "codex -s read-only", ResumeCommand: resume + " --yolo"}, want: []string{"resume_command (agents.scout) runs as written", "-s read-only (agents.scout)"}},
		{name: "another program than the provider it names", agent: Agent{Provider: "planning", OptionDefaults: sandbox, StartCommand: "codex -s read-only"}, want: []string{"leaves out --permission-mode=plan (providers.planning)"}},

		{name: "a line that contradicts itself", agent: Agent{Provider: "plain", StartCommand: "codex -s read-only --yolo"}, want: []string{"start_command (agents.scout, passes -s read-only --yolo) cannot hold together"}},
		{name: "a line with two values", agent: Agent{Provider: "planning", OptionDefaults: map[string]string{"permission_mode": "unrestricted"}, StartCommand: "claude --permission-mode plan --permission-mode bypassPermissions"}, want: []string{"start_command (agents.scout, passes --permission-mode plan --permission-mode bypassPermissions) cannot hold together"}},
		{name: "a resume_command that contradicts itself", agent: Agent{Provider: "plain", StartCommand: "codex", ResumeCommand: resume + " --yolo -s read-only"}, want: []string{"resume_command (agents.scout, passes --yolo -s read-only) cannot hold together"}},

		// Of an opaque line gc cannot tell whether it has the sandbox, also where it does.
		{name: "the sandbox in a comment", agent: Agent{Provider: "sandboxed", StartCommand: "codex # -s read-only"}, want: []string{"start_command (agents.scout): gc can neither add", "providers.sandboxed", "write one plain start_command"}},
		{name: "the sandbox in one run of two", agent: Agent{Provider: "sandboxed", StartCommand: "codex || codex -s read-only"}, want: []string{"providers.sandboxed"}},
		{name: "the sandbox in an opaque resume_command", agent: Agent{Provider: "sandboxed", ResumeCommand: resume + " -s read-only | tee log"}, want: []string{"resume_command (agents.scout): gc can neither add"}},
		{name: "an opaque line of the default provider's program", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: "codex --model o3 | tee log"}, want: []string{"providers.sandboxed"}},
		{name: "opaque lines that nothing is asked of", agent: Agent{Provider: "plain", StartCommand: "codex -s read-only | tee log", ResumeCommand: resume + " -s read-only | tee log"}},
		{name: "a resume_command without what an opaque start_command has", agent: Agent{Provider: "plain", StartCommand: "codex -s read-only | tee log", ResumeCommand: resume}, want: []string{"resume_command (agents.scout) leaves out -s read-only, which start_command (agents.scout) has"}},
		{name: "a plain line in place of the provider's opaque one", city: City{Providers: map[string]ProviderSpec{"p": {Base: basePtr("builtin:claude"), Command: "claude | tee log"}}}, agent: Agent{Provider: "p", OptionDefaults: map[string]string{"permission_mode": "plan"}, StartCommand: "claude --permission-mode plan"}},
		{name: "a shell that starts it without the sandbox", agent: Agent{Provider: "sandboxed", StartCommand: "sh -c 'cd /src && exec codex'"}, want: []string{"providers.sandboxed"}},
		{name: "the sandbox behind a launcher, with paths", agent: Agent{Provider: "sandboxed", StartCommand: "timeout 9 /usr/bin/codex -s read-only", ResumeCommand: "setsid -w codex resume {{.SessionKey}} -s read-only"}},
		{name: "a script with a directory of the program's name", city: City{Workspace: Workspace{Provider: "sandboxed"}}, agent: Agent{StartCommand: "sh -c 'serve --sandbox none --dir /src/codex'"}},
		{name: "another program with it in front", agent: Agent{Provider: "sandboxed", StartCommand: "mount -s read-only && codex"}, want: []string{"providers.sandboxed"}},
		{name: "a shell that starts it with the sandbox", agent: Agent{Provider: "sandboxed", StartCommand: "sh -c 'cd /src && exec codex --sandbox read-only'"}},
		{name: "the same, with args behind its script", agent: Agent{Provider: "sandboxed", StartCommand: `sh -c 'exec codex --sandbox read-only' codex --model o3`}},
		{name: "a script that drops the sandbox behind it", agent: Agent{Provider: "sandboxed", StartCommand: "sh -c codex -s read-only"}, want: []string{"start_command (agents.scout) runs as written and leaves out"}},
		{name: "a script file that hands on what the program takes a -c for", agent: Agent{Provider: "sandboxed", StartCommand: "bash ./start-codex.sh -c sandbox_mode=read-only"}},

		{name: "the city's start_command beside an agent's sandbox", city: City{Workspace: Workspace{StartCommand: "codex"}}, agent: Agent{Provider: "plain", OptionDefaults: sandbox}, want: []string{"start_command (workspace)", "agents.scout"}},
		{name: "the city's start_command beside the provider's", city: City{Workspace: Workspace{Provider: "sandboxed", StartCommand: "codex"}}, want: []string{"start_command (workspace)", "providers.sandboxed"}},
		{name: "the city's start_command with the sandbox", city: City{Workspace: Workspace{StartCommand: "codex --sandbox=read-only"}}, agent: Agent{Provider: "plain", OptionDefaults: sandbox}},

		{name: "a resume_command without the sandbox", agent: Agent{Provider: "sandboxed", ResumeCommand: resume}, want: []string{"resume_command (agents.scout)", "--sandbox read-only"}},
		{name: "a resume_command with it", agent: Agent{Provider: "sandboxed", ResumeCommand: resume + " --sandbox read-only"}},
		{name: "a resume_command beside a start_command that has it", agent: Agent{Provider: "sandboxed", StartCommand: "codex -s read-only", ResumeCommand: resume}, want: []string{"resume_command (agents.scout)"}},
		{name: "a resume_command without the sandbox only its start_command has", agent: Agent{Provider: "plain", StartCommand: "codex -s read-only", ResumeCommand: resume}, want: []string{"resume_command (agents.scout)", "-s read-only"}},
		{name: "the same beside the city's start_command", city: City{Workspace: Workspace{StartCommand: "codex -s read-only"}}, agent: Agent{Provider: "plain", ResumeCommand: resume}, want: []string{"resume_command (agents.scout)", "workspace.start_command"}},

		// Without a provider the program that the line runs says what a setting means.
		{name: "no provider, without the sandbox", city: City{Providers: map[string]ProviderSpec{}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "codex --yolo"}, want: []string{"start_command (agents.scout)"}},
		{name: "no provider, with the sandbox", city: City{Providers: map[string]ProviderSpec{}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "codex -s read-only"}},
		{name: "no provider, another program", city: City{Providers: map[string]ProviderSpec{}}, agent: Agent{OptionDefaults: sandbox, StartCommand: serve}, want: []string{`sandbox = "read-only"`, "no such option"}},
		{name: "no provider, another program and a mode that restricts nothing", city: City{Providers: map[string]ProviderSpec{}}, agent: Agent{OptionDefaults: map[string]string{"permission_mode": "unrestricted"}, StartCommand: serve}},
		{name: "no provider, a program gc does not know with the sandbox", city: City{Providers: map[string]ProviderSpec{}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "./start-codex -s read-only"}},
		{name: "the same beside a provider without that option", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "./start-codex --sandbox=read-only", ResumeCommand: "./start-codex resume -s read-only"}},
		{name: "the same with another sandbox", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "./start-codex -s workspace-write"}, want: []string{`sandbox = "read-only"`, "no such option"}},
		{name: "the same with a resume_command without it", city: City{Workspace: Workspace{Provider: "planning"}}, agent: Agent{OptionDefaults: sandbox, StartCommand: "./start-codex -s read-only", ResumeCommand: "./start-codex resume"}, want: []string{`sandbox = "read-only"`, "no such option"}},
		{name: "no provider, the city's start_command", city: City{Providers: map[string]ProviderSpec{}, Workspace: Workspace{StartCommand: "codex"}}, agent: Agent{OptionDefaults: sandbox}, want: []string{"start_command (workspace)"}},
		{name: "no provider and no setting", city: City{Providers: map[string]ProviderSpec{}, Workspace: Workspace{StartCommand: "codex"}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.agent.Name = "scout"
			tt.city.Agents = []Agent{tt.agent}
			if tt.city.Providers == nil {
				tt.city.Providers = providers
			}
			ApplyAgentDefaults(&tt.city)
			err := BuildResolvedProviderCache(&tt.city)
			if (err != nil) != (len(tt.want) > 0) {
				t.Errorf("BuildResolvedProviderCache() = %v, want an error: %v", err, len(tt.want) > 0)
			}
			for _, want := range tt.want {
				if err != nil && !strings.Contains(err.Error(), want) {
					t.Errorf("BuildResolvedProviderCache() = %v, want %s in it", err, want)
				}
			}
		})
	}
}

// A city repeats its agents per rig. Settings that hold together are checked
// once, and every agent with settings that do not is named.
func TestLoadNamesEveryAgentWithRefusedSettings(t *testing.T) {
	readOnly := map[string]string{"sandbox": "read-only"}
	contradictory := map[string]string{"sandbox": "read-only", "permission_mode": "unrestricted"}
	var agents []Agent
	refused := make(map[string]bool)
	for _, dir := range []string{"east", "west"} {
		for _, tt := range []struct {
			Agent
			refused bool
		}{
			{Agent: Agent{Name: "reader", Provider: "codex", OptionDefaults: readOnly}},
			{Agent: Agent{Name: "own-command", Provider: "codex", OptionDefaults: readOnly, StartCommand: "codex -s read-only"}},
			{Agent: Agent{Name: "own-command-without", Provider: "codex", OptionDefaults: readOnly, StartCommand: "codex"}, refused: true},
			{Agent: Agent{Name: "own-program", Provider: "readonly", InheritedProvider: "readonly", StartCommand: "gc serve"}},
			{Agent: Agent{Name: "own-program-of-the-provider", Provider: "readonly", StartCommand: "gc serve"}, refused: true},
			{Agent: Agent{Name: "options", Provider: "codex", OptionDefaults: contradictory}, refused: true},
			{Agent: Agent{Name: "flag", Provider: "codex", OptionDefaults: readOnly, Args: []string{"--yolo"}}, refused: true},
			{Agent: Agent{Name: "resume", Provider: "codex", OptionDefaults: readOnly, ResumeCommand: "codex resume --yolo {{.SessionKey}}"}, refused: true},
			{Agent: Agent{Name: "provider", Provider: "claude", OptionDefaults: readOnly}, refused: true},
		} {
			tt.Dir = dir
			agents = append(agents, tt.Agent)
			refused[tt.QualifiedName()] = tt.refused
		}
	}
	providers := explicitBuiltins("claude", "codex")
	providers["readonly"] = ProviderSpec{Base: basePtr("builtin:codex"), OptionDefaults: readOnly}
	err := BuildResolvedProviderCache(&City{Agents: agents, Providers: providers})
	for name, want := range refused {
		if got := err != nil && strings.Contains(err.Error(), fmt.Sprintf("agent %q", name)); got != want {
			t.Errorf("agent %s refused = %v, want %v, in error %v", name, got, want, err)
		}
	}
}

// Settings that agree, or that one layer replaces in another, are no conflict:
// the config loads.
func TestPermissionSettingsThatHoldTogetherLoad(t *testing.T) {
	codex := basePtr("builtin:codex")
	for name, cfg := range map[string]*City{
		"unrestricted with the sandbox lifted": {Providers: map[string]ProviderSpec{
			"parent": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}},
			"p":      {Base: basePtr("parent"), OptionDefaults: map[string]string{"sandbox": "", "permission_mode": "unrestricted"}},
		}},
		"unrestricted beside flags that restrict nothing": {Providers: map[string]ProviderSpec{
			"p": {Base: codex, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}, Args: []string{"-s", "danger-full-access", "-a", "never"}},
		}},
		"agent mode over the provider's bypass": {
			Providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}},
			Agents:    []Agent{{Name: "scout", Provider: "p", OptionDefaults: map[string]string{"permission_mode": "suggest"}}},
		},
		"unrestricted with the sandbox lifted, where the sandbox has an open choice": {Providers: map[string]ProviderSpec{
			"p": {
				Base: codex, OptionDefaults: map[string]string{"sandbox": "", "permission_mode": "unrestricted"},
				OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "sandbox", Choices: []OptionChoice{{Value: "full", FlagArgs: []string{"--sandbox", "danger-full-access"}}}}},
			},
		}},
		"start_command in place of a command with a bypass that stays in it": {
			Workspace: Workspace{StartCommand: "codex -s read-only"},
			Providers: map[string]ProviderSpec{"p": {Base: codex, Command: "codex --yolo; exec bash", ResumeCommand: "codex resume {{.SessionKey}}"}},
			Agents: []Agent{
				{Name: "scout", Provider: "p"},
				{Name: "guard", Provider: "p", StartCommand: "codex -s read-only", ResumeCommand: "codex resume {{.SessionKey}} -s read-only"},
			},
		},
		"start_command in place of the provider's options": {
			Workspace: Workspace{StartCommand: "codex -s read-only"},
			Providers: map[string]ProviderSpec{"p": {Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}}},
			Agents:    []Agent{{Name: "scout", Provider: "p"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if err := BuildResolvedProviderCache(cfg); err != nil {
				t.Fatalf("BuildResolvedProviderCache: %v", err)
			}
			for _, agent := range cfg.Agents {
				if _, err := ResolveProvider(&agent, &cfg.Workspace, cfg.Providers, lookPathAll); err != nil {
					t.Fatalf("the config loads, but ResolveProvider: %v", err)
				}
			}
		})
	}
}

func TestSessionOverridesFollowTheSamePermissionRules(t *testing.T) {
	codex := basePtr("builtin:codex")
	plain := ProviderSpec{Base: codex}
	sandboxed := ProviderSpec{Base: codex, OptionDefaults: map[string]string{"sandbox": "read-only"}}
	unrestricted := ProviderSpec{Base: codex, OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}
	tests := []struct {
		name      string
		provider  ProviderSpec
		overrides map[string]string
		want      string // the launch command, or "" when the overrides are refused
		values    map[string]string
	}{
		{
			name: "a sandbox replaces the default bypass", provider: plain,
			overrides: map[string]string{"sandbox": "read-only", "initial_message": "hi"},
			want:      "codex --ask-for-approval never --sandbox read-only",
			values:    map[string]string{"sandbox": "read-only"},
		},
		{
			name:      "a model behind the program's own --, which is no flag there",
			provider:  ProviderSpec{Base: basePtr("builtin:claude"), Command: "claude -- --model opus"},
			overrides: map[string]string{"model": "sonnet"},
			want:      "claude " + claudeSkipFlag + " --effort max --model claude-sonnet-5 -- --model opus",
			values:    map[string]string{"permission_mode": "unrestricted", "effort": "max", "model": "sonnet"},
		},
		{
			name: "the default stays away for an unrelated option", provider: sandboxed,
			overrides: map[string]string{"model": "o3"},
			want:      "codex --ask-for-approval never --model o3 --sandbox read-only",
			values:    map[string]string{"sandbox": "read-only", "model": "o3"},
		},
		{
			name: "lifting the sandbox brings the default back", provider: sandboxed,
			overrides: map[string]string{"sandbox": ""},
			want:      "codex " + codexBypassFlag,
			values:    map[string]string{"sandbox": "", "permission_mode": "unrestricted"},
		},
		{
			name: "unrestricted with the sandbox lifted", provider: sandboxed,
			overrides: map[string]string{"sandbox": "", "permission_mode": "unrestricted"},
			want:      "codex " + codexBypassFlag,
			values:    map[string]string{"sandbox": "", "permission_mode": "unrestricted"},
		},
		{
			name: "a mode replaces the bypass flag in args", provider: ProviderSpec{Base: codex, Args: []string{"--yolo"}},
			overrides: map[string]string{"permission_mode": "suggest"},
			want:      "codex --ask-for-approval on-request --sandbox read-only",
			values:    map[string]string{"permission_mode": "suggest"},
		},
		{
			name: "an unrelated option behind an opaque command", provider: ProviderSpec{Base: codex, Command: "codex | tee log", ResumeCommand: "codex resume {{.SessionKey}}"},
			overrides: map[string]string{"model": "o3"},
			want:      "codex | tee log " + codexBypassFlag + " --model o3",
			values:    map[string]string{"permission_mode": "unrestricted", "model": "o3"},
		},
		{
			name: "one in a plain command, whose text stays", provider: ProviderSpec{Base: codex, Command: `cd "$SRC" && codex --cd ~/a --model gpt-5.5`, ResumeCommand: "codex resume {{.SessionKey}}"},
			overrides: map[string]string{"model": "o3"},
			want:      `cd "$SRC" && codex --cd ~/a ` + codexBypassFlag + " --model o3",
			values:    map[string]string{"permission_mode": "unrestricted", "model": "o3"},
		},
		{name: "a sandbox behind an opaque command", provider: ProviderSpec{Base: codex, Command: "codex | tee log", ResumeCommand: "codex resume {{.SessionKey}}"}, overrides: map[string]string{"sandbox": "read-only"}},
		{name: "unrestricted over a written sandbox", provider: sandboxed, overrides: map[string]string{"permission_mode": "unrestricted"}},
		{name: "another sandbox through a mode", provider: sandboxed, overrides: map[string]string{"permission_mode": "auto-edit"}},
		{name: "a sandbox under a written bypass", provider: unrestricted, overrides: map[string]string{"sandbox": "read-only"}},
		{name: "two overrides that contradict", provider: plain, overrides: map[string]string{"sandbox": "read-only", "permission_mode": "unrestricted"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, nil, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			template, err := ProviderTemplateCommand(rp, "", nil, nil)
			if err != nil {
				t.Fatalf("ProviderTemplateCommand: %v", err)
			}
			checkErr := rp.CheckPermissions(tt.overrides)
			launch, launchErr := BuildProviderLaunchCommand("", rp, tt.overrides, "")
			// The controller applies overrides to the composed template command.
			applied, applyErr := rp.ApplyOptions(template, false, tt.overrides)
			if tt.want == "" {
				for source, err := range map[string]error{"CheckPermissions": checkErr, "BuildProviderLaunchCommand": launchErr, "ApplyOptions": applyErr} {
					if !errors.Is(err, ErrContradictoryPermissions) || !strings.Contains(err.Error(), sessionLayer) {
						t.Errorf("%s error = %v, want ErrContradictoryPermissions that names the session override", source, err)
					}
				}
				return
			}
			if err := errors.Join(checkErr, launchErr, applyErr); err != nil {
				t.Fatalf("overrides refused: %v", err)
			}
			if launch.Command != tt.want || applied != tt.want {
				t.Errorf("BuildProviderLaunchCommand = %q, ApplyOptions = %q, want %q", launch.Command, applied, tt.want)
			}
			values := rp.EffectiveOptions(tt.overrides)
			for key, want := range tt.values {
				if got, ok := values[key]; !ok || got != want {
					t.Errorf("EffectiveOptions()[%s] = %q, want %q", key, got, want)
				}
			}
			if len(values) != len(tt.values) {
				t.Errorf("EffectiveOptions() = %v, want %v", values, tt.values)
			}
		})
	}
}

// A work bead's options are a layer agents write. It may set what the config
// leaves open and repeat what the config wrote, in any spelling; everything else
// is refused, a bead meant to narrow a setting included.
func TestWorkOptionsLeaveWrittenPermissionSettingsAlone(t *testing.T) {
	codex, claude := basePtr("builtin:codex"), basePtr("builtin:claude")
	mode := func(value string) map[string]string { return map[string]string{"permission_mode": value} }
	sandbox := func(value string) map[string]string { return map[string]string{"sandbox": value} }
	approvals := ProviderOption{Key: "approvals", Choices: []OptionChoice{{Value: "ask", FlagArgs: []string{"-a", "on-request"}}}}
	for _, tt := range []struct {
		name     string
		provider ProviderSpec
		agent    Agent
		start    string // workspace.start_command
		options  map[string]string
		want     []string // in the refusal, nil when the options are accepted
	}{
		{name: "sandbox over the default", provider: ProviderSpec{Base: codex}, options: sandbox("read-only")},
		{name: "mode over the default", provider: ProviderSpec{Base: claude}, options: mode("plan")},
		{name: "the default itself", provider: ProviderSpec{Base: codex}, options: mode("unrestricted")},
		{name: "the written option again", provider: ProviderSpec{Base: claude, OptionDefaults: mode("plan")}, options: mode("plan")},
		{name: "the written flag again", provider: ProviderSpec{Base: codex, ArgsAppend: []string{"-s", "read-only"}}, options: sandbox("read-only")},
		{name: "a mode with the written sandbox", provider: ProviderSpec{Base: codex, OptionDefaults: sandbox("read-only")}, options: mode("suggest")},
		{name: "the sandbox of the written mode", provider: ProviderSpec{Base: codex, OptionDefaults: mode("suggest")}, options: sandbox("read-only")},
		{name: "a mode with the written approval policy", provider: ProviderSpec{Base: codex, Args: []string{"-a", "on-request"}}, options: mode("suggest")},
		{name: "options about something else", provider: ProviderSpec{Base: claude, OptionDefaults: mode("plan")}, options: map[string]string{"model": "no such model", "gone": "x"}},
		{name: "no value for an option the provider does not have", provider: ProviderSpec{Base: claude}, options: sandbox("")},

		{
			name: "another mode than the provider's option", provider: ProviderSpec{Base: claude, OptionDefaults: mode("plan")}, options: mode("unrestricted"),
			want: []string{`permission_mode = "unrestricted" (work bead, passes ` + claudeSkipFlag + ")", `permission_mode = "plan" (providers.p, passes --permission-mode plan)`},
		},
		{
			name: "another mode than the provider's flag", provider: ProviderSpec{Base: claude, ArgsAppend: []string{"--permission-mode=plan"}}, options: mode("unrestricted"),
			want: []string{`permission_mode = "unrestricted" (work bead,`, "--permission-mode=plan (providers.p)"},
		},
		{
			name: "another mode than the agent's option", provider: ProviderSpec{Base: claude}, agent: Agent{OptionDefaults: mode("plan")}, options: mode("auto-edit"),
			want: []string{`permission_mode = "plan" (agents.scout,`},
		},
		{
			name: "a stricter mode than the written one", provider: ProviderSpec{Base: claude, OptionDefaults: mode("unrestricted")}, options: mode("plan"),
			want: []string{`permission_mode = "plan" (work bead,`, `permission_mode = "unrestricted" (providers.p,`},
		},
		{
			name: "the bypass over a written sandbox", provider: ProviderSpec{Base: codex, OptionDefaults: sandbox("read-only")}, options: mode("unrestricted"),
			want: []string{`permission_mode = "unrestricted" (work bead,`, `sandbox = "read-only" (providers.p,`},
		},
		{
			name: "a sandbox the config lifted", provider: ProviderSpec{Base: codex}, agent: Agent{OptionDefaults: sandbox("")}, options: sandbox("read-only"),
			want: []string{`sandbox = "read-only" (work bead,`, `sandbox = "" (agents.scout)`},
		},
		{
			name: "another sandbox than the written flag", provider: ProviderSpec{Base: codex, Args: []string{"-s", "workspace-write"}}, options: sandbox("read-only"),
			want: []string{`sandbox = "read-only" (work bead,`, "-s workspace-write (providers.p)"},
		},
		{
			name: "a mode with another approval policy than the written flag", provider: ProviderSpec{Base: codex, Args: []string{"-a", "on-request"}}, options: mode("auto-edit"),
			want: []string{`permission_mode = "auto-edit" (work bead,`, "-a on-request (providers.p)"},
		},
		{
			name: "the bypass over a sandbox by default in the config's schema", options: mode("unrestricted"),
			provider: ProviderSpec{Base: codex, OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "sandbox", Default: "read-only"}}},
			want:     []string{`sandbox = "read-only" (providers.p.options_schema,`},
		},
		{
			name: "another mode than the one in resume_command", options: mode("unrestricted"),
			provider: ProviderSpec{Base: claude, ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode=plan"},
			want:     []string{"resume_command (providers.p, passes --permission-mode=plan)"},
		},
		{
			name: "another mode of antigravity", options: mode("unrestricted"),
			provider: ProviderSpec{Base: basePtr("builtin:antigravity"), OptionDefaults: mode("plan")},
			want:     []string{`permission_mode = "unrestricted" (work bead`, `permission_mode = "plan" (providers.p`},
		},
		{
			name: "a mode that passes no flag over a written one", options: mode("standard"),
			provider: ProviderSpec{Base: basePtr("builtin:antigravity"), ArgsAppend: []string{"--mode=plan"}},
			want:     []string{`permission_mode = "standard" (work bead)`, "--mode=plan (providers.p)"},
		},
		{
			name: "the same over the bypass in resume_command", options: mode("standard"),
			provider: ProviderSpec{Base: basePtr("builtin:antigravity"), ResumeCommand: "agy --conversation {{.SessionKey}} " + claudeSkipFlag},
			want:     []string{`permission_mode = "standard" (work bead)`, "resume_command (providers.p, passes " + claudeSkipFlag + ")"},
		},
		{
			name: "a provider without a built-in", options: mode("open"),
			provider: ProviderSpec{Command: "own", OptionDefaults: mode("closed"), OptionsSchema: []ProviderOption{{Key: "permission_mode", Choices: []OptionChoice{{Value: "open"}, {Value: "closed"}}}}},
			want:     []string{`permission_mode = "open" (work bead`, `permission_mode = "closed" (providers.p`},
		},

		{
			name: "a value the option does not take", provider: ProviderSpec{Base: codex}, options: sandbox("readonly"),
			want: []string{`sandbox = "readonly"`, `"read-only", "network-off"`},
		},
		{
			name: "an option the provider does not have", provider: ProviderSpec{Base: claude}, options: sandbox("read-only"),
			want: []string{`sandbox = "read-only"`, `provider "p" has no such option`},
		},
		{
			name: "a start_command, which takes no options", provider: ProviderSpec{Base: claude}, start: "claude --verbose", options: mode("plan"),
			want: []string{`permission_mode = "plan"`, "no such option"},
		},
		{
			name: "an option of the config's own that passes a permission flag", options: map[string]string{"approvals": "always"},
			provider: ProviderSpec{Base: codex, OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{approvals}},
			want:     []string{`approvals = "always"`, `"ask"`},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.agent.Name, tt.agent.Provider = "scout", "p"
			rp, err := ResolveProvider(&tt.agent, &Workspace{StartCommand: tt.start}, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			err = rp.CheckWorkOptions(tt.options)
			if tt.want == nil {
				if err != nil {
					t.Fatalf("CheckWorkOptions(%v): %v", tt.options, err)
				}
				return
			}
			if err == nil {
				t.Fatalf("CheckWorkOptions(%v) accepts them", tt.options)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q\nlacks %q", err, want)
				}
			}
		})
	}
}

// A stored override outlives the options it was written for. One about
// permissions is refused when it no longer has an effect; the launch would pass
// the default in its place. The others are left to the launch.
func TestPermissionOverridesWithoutEffectAreRefused(t *testing.T) {
	providers := explicitBuiltins("claude", "codex")
	for _, tt := range []struct {
		provider, start string
		overrides       map[string]string
		want            string // in the refusal
	}{
		{provider: "claude", overrides: map[string]string{"sandbox": "read-only"}, want: `sandbox = "read-only": provider "claude" has no such option`},
		{provider: "claude", start: "claude --verbose", overrides: map[string]string{"permission_mode": "plan"}, want: `permission_mode = "plan": provider "claude" has no such option`},
		{provider: "codex", overrides: map[string]string{"sandbox": "readonly"}, want: `sandbox = "readonly": its choices are "", "read-only", "network-off"`},
		// A launch applies all overrides or none.
		{provider: "codex", overrides: map[string]string{"sandbox": "read-only", "gone": "x"}, want: "unknown option: gone"},
		{provider: "claude", overrides: map[string]string{"permission_mode": ""}, want: "invalid value for permission_mode"},
		{provider: "claude", overrides: map[string]string{"gone": "x", "initial_message": "hi"}},
	} {
		rp, err := ResolveProvider(&Agent{Name: "scout", Provider: tt.provider}, &Workspace{StartCommand: tt.start}, providers, lookPathAll)
		if err != nil {
			t.Fatalf("ResolveProvider: %v", err)
		}
		err = rp.CheckPermissions(tt.overrides)
		if tt.want == "" && err != nil || tt.want != "" && (err == nil || !strings.Contains(err.Error(), tt.want)) {
			t.Errorf("%s %q: CheckPermissions(%v) = %v, want %q", tt.provider, tt.start, tt.overrides, err, tt.want)
		}
	}
}

func TestResumeCommandKeepsPermissionSettings(t *testing.T) {
	const launcher = "aimux run codex "
	wrapper := func(resume string, spec ProviderSpec) ProviderSpec {
		spec.Base, spec.Command, spec.ResumeCommand = basePtr("builtin:codex"), "aimux", launcher+resume
		spec.Args = append([]string{"run", "codex"}, spec.Args...)
		return spec
	}
	const bypassed = "aimux run codex -- " + codexBypassFlag
	tests := []struct {
		name      string
		provider  ProviderSpec
		agent     Agent
		overrides map[string]string
		want      string // "" when the overrides are refused
	}{
		{
			name:     "control: the default is completed",
			provider: wrapper("resume {{.SessionKey}}", ProviderSpec{}),
			want:     launcher + "resume " + codexBypassFlag + " {{.SessionKey}}",
		},
		{
			name:     "a sandbox flag from args is completed as written",
			provider: wrapper("resume {{.SessionKey}}", ProviderSpec{Args: []string{"-s", "read-only"}}),
			want:     launcher + "resume --ask-for-approval never -s read-only {{.SessionKey}}",
		},
		{
			name:     "no default beside a sandbox in the command",
			provider: wrapper("resume {{.SessionKey}} -s read-only", ProviderSpec{}),
			want:     launcher + "resume --ask-for-approval never {{.SessionKey}} -s read-only",
		},
		{
			name:     "the option's sandbox in the command, in another spelling",
			provider: wrapper("resume {{.SessionKey}} -s read-only", ProviderSpec{OptionDefaults: map[string]string{"sandbox": "read-only"}}),
			want:     launcher + "resume --ask-for-approval never {{.SessionKey}} -s read-only",
		},
		{
			name:     "the same in a command that ends with a line break",
			provider: wrapper("resume {{.SessionKey}} --sandbox read-only\n", ProviderSpec{OptionDefaults: map[string]string{"sandbox": "read-only"}}),
			want:     launcher + "resume --ask-for-approval never {{.SessionKey}} --sandbox read-only",
		},
		{
			name:      "an unrelated override keeps the sandbox there",
			provider:  wrapper("resume {{.SessionKey}} --sandbox read-only\n", ProviderSpec{}),
			overrides: map[string]string{"model": "o3"},
			want:      launcher + "resume --ask-for-approval never --model o3 {{.SessionKey}} --sandbox read-only",
		},
		{
			name:      "an override replaces the sandbox there",
			provider:  wrapper("resume {{.SessionKey}} --sandbox read-only\n", ProviderSpec{}),
			overrides: map[string]string{"sandbox": "network-off"},
			want:      launcher + "resume --ask-for-approval never --sandbox network-off {{.SessionKey}}",
		},
		{
			name:     "a whole mode in the command",
			provider: wrapper("resume {{.SessionKey}} -s read-only -a on-request", ProviderSpec{OptionDefaults: map[string]string{"permission_mode": "suggest"}}),
			want:     launcher + "resume {{.SessionKey}} -s read-only -a on-request",
		},
		{
			name:     "an approval flag that implies a sandbox, the same in the command",
			provider: wrapper("resume {{.SessionKey}} -a on-request", ProviderSpec{Args: []string{"-a", "on-request"}}),
			want:     launcher + "resume --sandbox read-only {{.SessionKey}} -a on-request",
		},
		{
			name:     "a policy that restricts nothing in the command",
			provider: wrapper("resume {{.SessionKey}} --ask-for-approval never", ProviderSpec{}),
			want:     launcher + "resume {{.SessionKey}} --ask-for-approval never",
		},
		{
			name:     "the same as a config assignment, which codex takes beside the bypass",
			provider: wrapper("resume {{.SessionKey}} -c approval_policy=never", ProviderSpec{}),
			want:     launcher + "resume " + codexBypassFlag + " {{.SessionKey}} -c approval_policy=never",
		},
		{
			name:      "the same with an unrelated override",
			provider:  wrapper("resume {{.SessionKey}} -c approval_policy=never", ProviderSpec{}),
			overrides: map[string]string{"model": "o3"},
			want:      launcher + "resume " + codexBypassFlag + " --model o3 {{.SessionKey}} -c approval_policy=never",
		},
		{
			name:     "the same in the args",
			provider: wrapper("resume {{.SessionKey}}", ProviderSpec{Args: []string{"-a", "never"}}),
			want:     launcher + "resume " + codexBypassFlag + " {{.SessionKey}}",
		},
		{
			name:     "a sandbox in an opaque command keeps the bypass out",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "codex resume {{.SessionKey}} -s read-only; exec bash"},
			want:     "codex resume {{.SessionKey}} -s read-only; exec bash",
		},
		{
			name:     "a mode behind what only looks like a comment",
			provider: ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: `claude --resume {{.SessionKey}} --append-system-prompt "$(sed "s/ #.*//" notes)" --permission-mode plan`},
			want:     `claude --resume {{.SessionKey}} --append-system-prompt "$(sed "s/ #.*//" notes)" --permission-mode plan --effort max`,
		},
		{
			name:     "the bypass there leaves the text whole",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: `codex resume {{.SessionKey}} ` + codexBypassFlag + ` -c "developer_instructions=$(grep -v "^ #" notes)"`},
			want:     `codex resume {{.SessionKey}} ` + codexBypassFlag + ` -c "developer_instructions=$(grep -v "^ #" notes)"`,
		},
		{
			name:     "a test for the session in front of the program",
			provider: ProviderSpec{Base: basePtr("builtin:gemini"), ResumeCommand: `[ -n "{{.SessionKey}}" ] && gemini --resume {{.SessionKey}}`},
			want:     `[ -n "{{.SessionKey}}" ] && gemini --resume {{.SessionKey}} --approval-mode yolo`,
		},
		{
			name:     "a launcher's --, nothing written",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "aimux run codex -- resume {{.SessionKey}}"},
			want:     "aimux run codex -- resume " + codexBypassFlag + " {{.SessionKey}}",
		},
		{
			name:      "the same with a bypass and a model, which gives way to that of an override",
			provider:  ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: bypassed + " resume {{.SessionKey}} -m gpt-5.5"},
			overrides: map[string]string{"model": "o3"},
			want:      bypassed + " resume --model o3 {{.SessionKey}}",
		},
		{
			name:      "no model is taken out of a shell line, and none where no other is added",
			provider:  ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "codex resume {{.SessionKey}} --model gpt-5.5 " + codexBypassFlag + " 2>>log"},
			overrides: map[string]string{"model": "o3"},
			want:      "codex resume {{.SessionKey}} --model gpt-5.5 " + codexBypassFlag + " 2>>log --model o3",
		},
		{
			name:      "a model stays where an override sets something else",
			provider:  wrapper("resume {{.SessionKey}} --model gpt-5.5", ProviderSpec{}),
			overrides: map[string]string{"effort": "low"},
			want:      launcher + "resume " + codexBypassFlag + " -c model_reasoning_effort=low {{.SessionKey}} --model gpt-5.5",
		},
		{
			name:     "a sandbox of the command whose value only the shell knows",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), Command: `codex -s "$MODE"`, ResumeCommand: "codex resume {{.SessionKey}}"},
			want:     `codex resume --ask-for-approval never -s "$MODE" {{.SessionKey}}`,
		},
		{
			name:     "a sandbox of the command that the opaque line has too",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), Command: "codex -s read-only", ResumeCommand: "codex resume {{.SessionKey}} -s read-only | tee log"},
			want:     "codex resume {{.SessionKey}} -s read-only | tee log",
		},
		{
			name:     "a sandbox in a script among the command's args",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), Command: "sh", Args: []string{"-c", "cd /src && codex -s read-only"}, ResumeCommand: "codex resume {{.SessionKey}}"},
			want:     "codex resume --ask-for-approval never -s read-only {{.SessionKey}}",
		},
		{
			name:     "flags go in front of a --",
			provider: ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: "claude --resume {{.SessionKey}} -- hello"},
			want:     "claude --resume {{.SessionKey}} " + claudeSkipFlag + " --effort max -- hello",
		},
		{
			name:     "a policy that restricts nothing under a written unrestricted mode",
			provider: wrapper("resume {{.SessionKey}} --ask-for-approval never", ProviderSpec{OptionDefaults: map[string]string{"permission_mode": "unrestricted"}}),
			want:     launcher + "resume {{.SessionKey}} --ask-for-approval never",
		},
		{
			name:     "nothing is added beside a bypass in the command",
			provider: wrapper("resume {{.SessionKey}} --yolo", ProviderSpec{Args: []string{"-a", "never"}}),
			want:     launcher + "resume {{.SessionKey}} --yolo",
		},
		{
			name:      "a mode of the session replaces the bypass in the command",
			provider:  wrapper("resume {{.SessionKey}} "+codexBypassFlag, ProviderSpec{Args: []string{codexBypassFlag}}),
			overrides: map[string]string{"permission_mode": "suggest"},
			want:      launcher + "resume --ask-for-approval on-request --sandbox read-only {{.SessionKey}}",
		},
		{
			name:     "an approval policy, which implies a sandbox, leaves the command's own in it",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "codex resume {{.SessionKey}} --sandbox read-only"},
			agent:    Agent{Args: []string{"-a", "on-request"}},
			want:     "codex resume -a on-request {{.SessionKey}} --sandbox read-only",
		},
		{
			name:      "a mode of the session against an opaque command",
			provider:  ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: "claude --resume {{.SessionKey}} | tee log"},
			overrides: map[string]string{"permission_mode": "plan"},
		},
		{
			name:      "an unrelated override keeps the sandbox in the command",
			provider:  wrapper("resume {{.SessionKey}} -s read-only", ProviderSpec{}),
			overrides: map[string]string{"model": "o3"},
			want:      launcher + "resume --ask-for-approval never --model o3 {{.SessionKey}} -s read-only",
		},
		{
			name:     "a mode in front of another command",
			provider: ProviderSpec{Base: basePtr("builtin:gemini"), ResumeCommand: "./start --resume {{.SessionKey}} --approval-mode plan | tee log"},
			want:     "./start --resume {{.SessionKey}} --approval-mode plan | tee log",
		},
		{
			name:      "an unrelated override keeps the text of an opaque command",
			provider:  ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode=plan --effort max | tee log"},
			overrides: map[string]string{"effort": "low"},
			want:      "claude --resume {{.SessionKey}} --permission-mode=plan --effort max | tee log --effort low",
		},
		{
			name:     "a policy in front of the command with the session",
			provider: ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "codex -a on-request login; codex resume {{.SessionKey}}"},
			want:     "codex -a on-request login; codex resume {{.SessionKey}}",
		},
		{
			name:     "a mode that one of two runs in a script lacks",
			provider: ProviderSpec{Base: basePtr("builtin:gemini"), ResumeCommand: `sh -c 'gemini --resume {{.SessionKey}} --approval-mode plan "$@" || gemini "$@"' gemini`},
			want:     `sh -c 'gemini --resume {{.SessionKey}} --approval-mode plan "$@" || gemini "$@"' gemini`,
		},
		{
			name:      "an unrelated override keeps the bypass in the command",
			provider:  wrapper("resume {{.SessionKey}} "+codexBypassFlag, ProviderSpec{}),
			overrides: map[string]string{"model": "o3"},
			want:      launcher + "resume --model o3 {{.SessionKey}} " + codexBypassFlag,
		},
		{
			name:      "an unrelated override keeps an open mode in the command",
			provider:  ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: "claude --resume {{.SessionKey}} --permission-mode bypassPermissions"},
			overrides: map[string]string{"effort": "low"},
			want:      "claude --resume {{.SessionKey}} --permission-mode bypassPermissions " + claudeSkipFlag + " --effort low",
		},
		{
			name:      "an unrelated override keeps the sandbox in the agent's command",
			provider:  wrapper("resume {{.SessionKey}}", ProviderSpec{}),
			agent:     Agent{ResumeCommand: launcher + "resume {{.SessionKey}} --sandbox read-only"},
			overrides: map[string]string{"model": "o3"},
			want:      launcher + "resume --ask-for-approval never --model o3 {{.SessionKey}} --sandbox read-only",
		},
		{
			name:      "a sandbox override replaces the default bypass",
			provider:  wrapper("resume {{.SessionKey}}", ProviderSpec{}),
			overrides: map[string]string{"sandbox": "read-only"},
			want:      launcher + "resume --ask-for-approval never --sandbox read-only {{.SessionKey}}",
		},
		{
			name:      "an override against a sandbox in front of another command",
			provider:  ProviderSpec{Base: basePtr("builtin:codex"), ResumeCommand: "codex resume {{.SessionKey}} -s read-only; exec bash"},
			overrides: map[string]string{"sandbox": "network-off"},
		},
		{
			name:      "an override's mode against a bypass in a script",
			provider:  ProviderSpec{Base: basePtr("builtin:claude"), ResumeCommand: `sh -c 'claude ` + claudeSkipFlag + ` "$@"' claude --resume {{.SessionKey}}`},
			overrides: map[string]string{"permission_mode": "plan"},
		},
		{
			name:      "an unrestricted override against the sandbox in the command",
			provider:  wrapper("resume {{.SessionKey}} -s read-only", ProviderSpec{}),
			overrides: map[string]string{"permission_mode": "unrestricted"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.agent.Name, tt.agent.Provider = "scout", "p"
			rp, err := ResolveProvider(&tt.agent, nil, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			got, err := BuildProviderResumeCommand(rp, tt.overrides)
			if tt.want == "" {
				if !errors.Is(err, ErrContradictoryPermissions) || !errors.Is(rp.CheckPermissions(tt.overrides), ErrContradictoryPermissions) {
					t.Fatalf("BuildProviderResumeCommand = %q, %v, want the overrides refused", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildProviderResumeCommand: %v", err)
			}
			if got != tt.want {
				t.Errorf("BuildProviderResumeCommand = %q\nwant %q", got, tt.want)
			}
		})
	}
}

// A start_command launches in place of the provider's options. The provider's
// resume_command is completed with the permission flags it has, not with
// options it replaced.
func TestResumeCommandFollowsStartCommand(t *testing.T) {
	const resume = "codex resume %s{{.SessionKey}}"
	for _, tt := range []struct {
		start, want string
		options     map[string]string
	}{
		{start: "codex -s read-only", want: "-s read-only "},
		{start: "codex -s read-only", want: "-s read-only ", options: map[string]string{"sandbox": "read-only"}},
		{start: "codex --yolo", want: "--yolo "},
		{start: "codex", want: codexBypassFlag + " "},
	} {
		providers := map[string]ProviderSpec{"p": {
			Base: basePtr("builtin:codex"), OptionDefaults: tt.options, ResumeCommand: fmt.Sprintf(resume, ""),
		}}
		rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, &Workspace{StartCommand: tt.start}, providers, lookPathAll)
		if err != nil {
			t.Fatalf("start_command %q: ResolveProvider: %v", tt.start, err)
		}
		if want := fmt.Sprintf(resume, tt.want); rp.CommandString() != tt.start || rp.ResumeCommand != want {
			t.Errorf("start_command %q with options %v: launches %q, resumes %q, want %q", tt.start, tt.options, rp.CommandString(), rp.ResumeCommand, want)
		}
		// The launch passes none of the provider's options, so none is in force.
		if options := rp.EffectiveOptions(nil); len(options) != 0 || rp.OptionFlags != nil || rp.DefaultsNotApplied != nil {
			t.Errorf("start_command %q with options %v: options %v, flags %v, not applied %v, want none", tt.start, tt.options, options, rp.OptionFlags, rp.DefaultsNotApplied)
		}
	}
}

// Explain, the API and doctor read these fields.
func TestResolvedProviderRecordsDefaultNotApplied(t *testing.T) {
	providers := map[string]ProviderSpec{
		"readonly": {Base: basePtr("builtin:codex"), OptionDefaults: map[string]string{"sandbox": "read-only"}},
		"plan":     {Base: basePtr("builtin:claude"), ArgsAppend: []string{"--permission-mode=plan"}},
		"schema":   {Base: basePtr("builtin:codex"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "sandbox", Default: "read-only"}}},
		"mode":     {Base: basePtr("builtin:claude"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{Key: "permission_mode", Default: "plan"}}},
		"shell":    {Base: basePtr("builtin:codex"), Command: "sh", PathCheck: "codex", ResumeCommand: "codex resume {{.SessionKey}}"},
		"script":   {Base: basePtr("shell"), Args: []string{"-c", "codex -s read-only"}},
	}
	cfg := &City{Providers: providers}
	if err := BuildResolvedProviderCache(cfg); err != nil {
		t.Fatalf("BuildResolvedProviderCache: %v", err)
	}
	want := map[string]DefaultNotApplied{
		"readonly": {
			Option: "permission_mode", Value: "unrestricted", Layer: "builtin:codex",
			By: `sandbox = "read-only"`, ByLayer: "providers.readonly", Instead: []string{"--ask-for-approval", "never"},
		},
		"plan": {
			Option: "permission_mode", Value: "unrestricted", Layer: "builtin:claude",
			By: "--permission-mode=plan", ByLayer: "providers.plan",
		},
		"schema": {
			Option: "permission_mode", Value: "unrestricted", Layer: "builtin:codex",
			By: `sandbox = "read-only"`, ByLayer: "providers.schema.options_schema", Instead: []string{"--ask-for-approval", "never"},
		},
		"mode": {
			Option: "permission_mode", Value: "unrestricted", Layer: "builtin:claude",
			By: `permission_mode = "plan"`, ByLayer: "providers.mode.options_schema",
		},
		"script": { // the layer wrote only the args of the shell its parent runs
			Option: "permission_mode", Value: "unrestricted", Layer: "builtin:codex",
			By: "-s read-only", ByLayer: "providers.script", Instead: []string{"--ask-for-approval", "never"},
		},
	}
	for name, def := range want {
		cached, _ := ResolvedProviderCached(cfg, name)
		resolved, err := ResolveProvider(&Agent{Name: "scout", Provider: name}, nil, providers, lookPathAll)
		if err != nil {
			t.Fatalf("ResolveProvider(%s): %v", name, err)
		}
		for source, rp := range map[string]*ResolvedProvider{"cache": &cached, "ResolveProvider": resolved} {
			if len(rp.DefaultsNotApplied) != 1 {
				t.Fatalf("%s %s: DefaultsNotApplied = %+v, want one", source, name, rp.DefaultsNotApplied)
			}
			got := rp.DefaultsNotApplied[0]
			if got.Option != def.Option || got.Value != def.Value || got.Layer != def.Layer || got.By != def.By || got.ByLayer != def.ByLayer || !slices.Equal(got.Instead, def.Instead) {
				t.Errorf("%s %s: DefaultsNotApplied = %+v, want %+v", source, name, got, def)
			}
			wantMode, wantLayer := "", "builtin:codex"
			if name == "mode" {
				wantMode, wantLayer = "plan", def.ByLayer
			}
			if value := rp.EffectiveDefaults["permission_mode"]; value != wantMode {
				t.Errorf("%s %s: EffectiveDefaults[permission_mode] = %q, want %q", source, name, value, wantMode)
			}
			if layer := rp.Provenance.MapKeyLayer["option_defaults"]["permission_mode"]; wantMode != "" && layer != wantLayer {
				t.Errorf("%s %s: EffectiveDefaults[permission_mode] is from %q, want %q", source, name, layer, wantLayer)
			}
			if flags := rp.OptionFlags["permission_mode"]; name == "plan" && !slices.Equal(flags, []string{def.By}) {
				t.Errorf("%s %s: OptionFlags[permission_mode] = %q, want %q", source, name, flags, def.By)
			}
		}
	}
}

func TestLooser(t *testing.T) {
	providers := explicitBuiltins("claude", "codex", "antigravity", "kimi")
	for _, tt := range []struct {
		command, other string
		want           bool
	}{
		{"codex " + codexBypassFlag + " --model o3", "codex --ask-for-approval never --sandbox read-only", true},
		{"codex --sandbox danger-full-access -a never", "codex --ask-for-approval never --sandbox read-only", true},
		{"codex --ask-for-approval never", "codex --ask-for-approval never --sandbox read-only", true},
		{"codex", "codex --ask-for-approval on-request", true},
		{"codex " + codexBypassFlag, "codex --ask-for-approval never", true},
		{"codex -s read-only", "codex --ask-for-approval never --sandbox read-only", false},
		{"codex -s read-only -a never", "codex --ask-for-approval never", false},
		{"codex --sandbox read-only", "codex " + codexBypassFlag, false},
		{"codex", "codex " + codexBypassFlag, false},
		{"codex --yolo", "codex " + codexBypassFlag, false},
		{"claude " + claudeSkipFlag + " --effort max", "claude --permission-mode=plan --effort max", true},
		{"claude --permission-mode bypassPermissions", "claude", true},
		{"claude --permission-mode acceptEdits", "claude --permission-mode plan", true},
		{"antigravity --dangerously-skip-permissions", "antigravity", true},
		{"antigravity --mode accept-edits", "antigravity --mode plan", true},
		{"antigravity --mode plan", "antigravity --mode plan --sandbox", false},       // --sandbox is not in its profile
		{"codex -s read-only | tee a --model o3", "codex -s read-only | tee a", true}, // what is only spelled proves nothing
		{"codex -s read-only | tee a", "codex -s read-only | tee a", false},
		{"codex | tee a", "codex --yolo | tee a", false},
		{"codex " + codexBypassFlag, "codex -s read-only || codex --yolo", true},
		{"kimi --yolo", "kimi", false}, // no permission flags in its profile
	} {
		program, _, _ := strings.Cut(tt.command, " ")
		rp, err := ResolveProvider(&Agent{Name: "scout", Provider: program}, nil, providers, lookPathAll)
		if err != nil {
			t.Fatalf("ResolveProvider: %v", err)
		}
		if got := rp.Looser(tt.command, tt.other); got != tt.want {
			t.Errorf("Looser(%q, %q) = %v, want %v", tt.command, tt.other, got, tt.want)
		}
	}

	// A start_command resolves to no provider, whatever program it runs.
	for command, want := range map[string]bool{
		"claude --permission-mode plan": true, "./my-codex -s read-only": true, "agy": true,
		"claude " + claudeSkipFlag + " --verbose": false,
	} {
		stored := strings.Fields(command)[0] + " " + claudeSkipFlag + " --settings /tmp/settings.json"
		if got := (&ResolvedProvider{Command: command}).Looser(stored, command); got != want {
			t.Errorf("under start_command %q: Looser(%q) = %v, want %v", command, stored, got, want)
		}
	}
}

// A runtime that composes its own launch asks which setting restricts the session. One
// that passes no flag counts, a built-in default and the unrestricted mode do not.
func TestWrittenRestriction(t *testing.T) {
	mode := func(value string) map[string]string { return map[string]string{"permission_mode": value} }
	ask := ProviderSpec{Base: basePtr("builtin:claude"), OptionsSchemaMerge: "by_key", OptionsSchema: []ProviderOption{{
		Key: "permission_mode", Default: "ask", Choices: []OptionChoice{{Value: "ask"}, {Value: "unrestricted", FlagArgs: []string{claudeSkipFlag}}},
	}}}
	for _, tt := range []struct {
		name      string
		provider  ProviderSpec
		overrides map[string]string
		want      string
	}{
		{name: "antigravity standard", provider: ProviderSpec{Base: basePtr("builtin:antigravity"), OptionDefaults: mode("standard")}, want: `permission_mode = "standard" (providers.p)`},
		{name: "custom claude ask by default", provider: ask, want: `permission_mode = "ask" (providers.p.options_schema)`},
		{name: "codex sandbox", provider: ProviderSpec{Base: basePtr("builtin:codex"), OptionDefaults: map[string]string{"sandbox": "read-only"}}, want: `sandbox = "read-only" (providers.p, passes --sandbox read-only)`},
		{name: "session override", provider: ProviderSpec{Base: basePtr("builtin:antigravity")}, overrides: mode("standard"), want: `permission_mode = "standard" (session override)`},

		{name: "plain claude", provider: ProviderSpec{Base: basePtr("builtin:claude")}},
		{name: "plain codex", provider: ProviderSpec{Base: basePtr("builtin:codex")}},
		{name: "plain antigravity", provider: ProviderSpec{Base: basePtr("builtin:antigravity")}},
		{name: "written unrestricted", provider: ProviderSpec{Base: basePtr("builtin:antigravity"), OptionDefaults: mode("unrestricted")}},
		{name: "unrestricted override of a written mode", provider: ProviderSpec{Base: basePtr("builtin:antigravity"), OptionDefaults: mode("standard")}, overrides: mode("unrestricted")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, nil, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if got := rp.WrittenRestriction(tt.overrides); got != tt.want {
				t.Errorf("WrittenRestriction(%v) = %q, want %q", tt.overrides, got, tt.want)
			}
		})
	}
	if got := (*ResolvedProvider)(nil).WrittenRestriction(nil); got != "" {
		t.Errorf("WrittenRestriction of no provider = %q, want none", got)
	}

	// A start_command runs as written. What was written beside it still restricts.
	antigravity := ProviderSpec{Base: basePtr("builtin:antigravity")}
	standard := ProviderSpec{Base: basePtr("builtin:antigravity"), OptionDefaults: mode("standard")}
	for _, tt := range []struct {
		name     string
		provider ProviderSpec
		agent    Agent
		ws       *Workspace
		want     string
	}{
		{name: "the agent's start_command", provider: standard, agent: Agent{Provider: "p", StartCommand: "agy"}, want: `permission_mode = "standard" (providers.p)`},
		{name: "the workspace's start_command", provider: standard, agent: Agent{Provider: "p"}, ws: &Workspace{StartCommand: "agy"}, want: `permission_mode = "standard" (providers.p)`},
		{name: "the agent's line, no written mode", provider: antigravity, agent: Agent{Provider: "p", StartCommand: "agy"}},
		{name: "the workspace's line, no written mode", provider: antigravity, agent: Agent{Provider: "p"}, ws: &Workspace{StartCommand: "agy"}},
		{name: "the agent's line runs another program", provider: standard, agent: Agent{StartCommand: "gc serve"}, ws: &Workspace{Provider: "p"}},
		{name: "the workspace's line runs another program", provider: standard, agent: Agent{}, ws: &Workspace{Provider: "p", StartCommand: "gc serve"}},
		{name: "the workspace's provider, the agent's start_command", provider: standard, agent: Agent{StartCommand: "agy"}, ws: &Workspace{Provider: "p"}, want: `permission_mode = "standard" (providers.p)`},
		{name: "the agent's own mode beside its start_command", provider: antigravity, agent: Agent{Provider: "p", StartCommand: "agy", OptionDefaults: mode("standard")}, want: `permission_mode = "standard" (agents.scout)`},
		{name: "the agent's own mode beside a wrapper", provider: antigravity, agent: Agent{Provider: "p", StartCommand: "./start-agy", OptionDefaults: mode("standard")}, want: `permission_mode = "standard" (agents.scout)`},
		{name: "no provider name, the workspace's start_command", provider: antigravity, agent: Agent{OptionDefaults: mode("standard")}, ws: &Workspace{StartCommand: "agy"}, want: `permission_mode = "standard" (agents.scout)`},
		{name: "no provider name, the workspace's line runs another program", provider: antigravity, agent: Agent{OptionDefaults: mode("standard")}, ws: &Workspace{StartCommand: "gc serve"}},
		{name: "another built-in program than the default provider's", provider: standard, agent: Agent{StartCommand: "codex"}, ws: &Workspace{Provider: "p"}},
		{name: "the agent's own mode beside another program", provider: antigravity, agent: Agent{StartCommand: "gc serve", OptionDefaults: mode("standard")}, ws: &Workspace{Provider: "p"}, want: `permission_mode = "standard" (agents.scout)`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tt.agent.Name = "scout"
			rp, err := ResolveProvider(&tt.agent, tt.ws, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
			if err != nil {
				t.Fatalf("ResolveProvider: %v", err)
			}
			if got := rp.WrittenRestriction(nil); got != tt.want {
				t.Errorf("WrittenRestriction(nil) = %q, want %q", got, tt.want)
			}
		})
	}
}
