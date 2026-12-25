package config

import (
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/shellquote"
)

// Whatever stands in the command lines of a provider and an agent, gc composes a launch
// and a resume from them, or refuses them, and loses no word: the words that say w1,
// w2, ... are no flag of any CLI, so all of them reach the shell as they were written.
func TestNoCommandLineLosesAWord(t *testing.T) {
	rng := rand.New(rand.NewSource(20261224))
	pick := func(from []string) string { return from[rng.Intn(len(from))] }
	var texts, words []string // of the command in the making: what has to stay of it
	word := func(quoted bool) string {
		w := fmt.Sprintf("w%d", len(texts)+len(words)+1)
		if !quoted {
			words = append(words, w)
			return w
		}
		text := fmt.Sprintf(pick([]string{"%s", "'%s x'", `"%s $HOME"`, "--x=%s", "%s#", "$%s", "a\\ %s", "`%s`", "${%s:-x}"}), w)
		texts = append(texts, text)
		return text
	}
	others := []string{"exec", "env", "A=b", "timeout -s KILL 9", "my-tool", "sh -c", "bash", "-lc", "--", "[", "]", "cd /src", "{{.WorkDir}}", "'", `"`, "$(", ")", "# x", ">out", "-s", "-a", "-c"}
	for range 1000 {
		family := pick([]string{"codex", "claude", "gemini"})
		p := permissionProfileFor(family)
		flags := append([]string{"-s read-only", "-c sandbox_mode=x", "'-s read-only'"}, slices.Concat(p.BypassFlags, p.SharedBypassFlags)...)
		for _, setting := range p.Settings {
			name := setting.Flags[rng.Intn(len(setting.Flags))].Name
			flags = append(flags, name, name+" plan", name+"="+setting.Open, `"`+name+`" never`, "'"+name+" plan'")
		}
		line := func() string {
			var b strings.Builder
			for range 1 + rng.Intn(6) {
				if rng.Intn(3) == 0 {
					b.WriteString(word(true))
				} else {
					b.WriteString(pick([]string{p.program, "~/bin/" + p.program, pick(flags), pick(flags), pick(others)}))
				}
				b.WriteString(pick([]string{" ", " ", " ", " ", "  ", ";", " && ", "; ", " | ", " || ", "\n", ""}))
			}
			return b.String()
		}
		list := func() []string {
			var args []string
			for range rng.Intn(4) {
				if rng.Intn(3) == 0 {
					args = append(args, word(false))
				} else {
					args = append(args, pick([]string{"--", "it's", p.program, "plan", "read-only", "-c", pick(flags)}))
				}
			}
			return args
		}
		check := func(what, composed string, spec ProviderSpec) {
			for _, text := range append(texts, words...) {
				if !strings.Contains(composed, text) {
					t.Fatalf("%s of command %q, args %q and %q, resume_command %q = %q, lost %s", what, spec.Command, spec.Args, spec.ArgsAppend, spec.ResumeCommand, composed, text)
				}
			}
		}

		texts, words = nil, nil
		spec := ProviderSpec{Base: basePtr(BasePrefixBuiltin + family), PathCheck: family}
		if spec.Command = line(); strings.TrimSpace(spec.Command) == "" {
			continue
		}
		spec.Args, spec.ArgsAppend = list(), list()
		agent := Agent{Name: "scout", Provider: "p"}
		providers := map[string]ProviderSpec{"p": spec}
		rp, err := ResolveProvider(&agent, nil, providers, lookPathAll)
		if err == nil {
			template, err := ProviderTemplateCommand(rp, "", nil, nil)
			launch, launchErr := BuildProviderLaunchCommand("", rp, nil, "")
			if err != nil || launchErr != nil {
				t.Fatalf("command %q, args %q: %v, %v", spec.Command, spec.Args, err, launchErr)
			}
			check("the template", template, spec)
			check("the launch", launch.Command, spec)
			rp.Looser(template, launch.Command+" x")
			RestrictingFlags(launch.Command)
		} else if !errors.Is(err, ErrContradictoryPermissions) && !strings.Contains(err.Error(), "resume_command") {
			t.Fatalf("command %q, args %q: ResolveProvider: %v", spec.Command, spec.Args, err)
		}

		texts, words = nil, nil
		spec = ProviderSpec{Base: spec.Base, ResumeCommand: line()}
		if rp, err := ResolveProvider(&agent, nil, map[string]ProviderSpec{"p": spec}, lookPathAll); err == nil {
			check("the resume command", rp.ResumeCommand, spec)
		}
		agent.StartCommand, agent.ResumeCommand = line(), line()
		_ = BuildResolvedProviderCache(&City{Providers: providers, Agents: []Agent{agent}}) // it does not panic
	}
}

// Overrides that only carry a message set no option, and the command has to keep the
// text it had: a running session with another one reads as drifted.
func TestApplyOptionsKeepsTheTextForMessageOnly(t *testing.T) {
	effort := []ProviderOption{{Key: "effort", Choices: []OptionChoice{{Value: "high", FlagArgs: []string{"--effort", "high"}}}}}
	for _, tt := range []struct {
		provider      ProviderSpec
		command, want string
	}{
		{ // option defaults go to the end, and the settings file has always lost its quotes then
			ProviderSpec{Command: "claude"},
			`claude --dangerously-skip-permissions --effort max --settings "/city/settings.json"`,
			"claude --settings /city/settings.json --dangerously-skip-permissions --effort max",
		},
		{ProviderSpec{Command: "agent", OptionsSchema: effort}, `env DIR="$HOME/a b" agent && true`, `env DIR="$HOME/a b" agent && true`},
		{ProviderSpec{Base: basePtr("builtin:claude"), Command: "claude 2>>log"}, `claude 2>>log ` + claudeSkipFlag + ` --effort max --settings "/s"`, `claude 2>>log --settings /s ` + claudeSkipFlag + ` --effort max`},
	} {
		rp, err := ResolveProvider(&Agent{Name: "scout", Provider: "p"}, nil, map[string]ProviderSpec{"p": tt.provider}, lookPathAll)
		if err != nil {
			t.Fatalf("ResolveProvider: %v", err)
		}
		if got, err := rp.ApplyOptions(tt.command, false, map[string]string{"initial_message": "hi"}); err != nil || got != tt.want {
			t.Errorf("ApplyOptions(%q) = %q, %v, want %q", tt.command, got, err, tt.want)
		}
	}
}

// T3 asks which restriction a composed command has. Only the program that the command
// names reads its flags, but in a line that gc does not read any spelling counts.
func TestRestrictingFlags(t *testing.T) {
	for command, want := range map[string]string{
		"codex --ask-for-approval never -s read-only":                               "-s read-only",
		"my-claude --permission-mode=plan --effort max":                             "--permission-mode=plan",
		"claude " + claudeSkipFlag + " --effort max":                                "",
		"claude --append-system-prompt 'it'\\''s --permission-mode plan' --verbose": "",
		"codex | tee " + shellquote.Quote("-s read-only"):                           "-s read-only",
	} {
		if got := RestrictingFlags(command); got != want {
			t.Errorf("RestrictingFlags(%q) = %q, want %q", command, got, want)
		}
	}
}
