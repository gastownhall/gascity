package herdr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// A Claude session must never receive multi-line text as a paste: Claude Code
// marks it <pasted_content> and the model declines instructions inside it.
// Multi-line startup text goes to a file that is appended to the system prompt
// and named by a one-line kickoff keeping the beacon; the kickoff must name the
// file because a resumed Claude keeps the system prompt of the life it
// resumes. A multi-line nudge goes to a file named by one line. A one-line
// nudge, and any text for another agent kind, is delivered as it is. The agent
// kind is the launch's resolved provider family (Config.ProviderName), not the
// launch basename: a wrapper that keeps its own launch chain is a Claude
// session too, and keeps that chain.
func TestClaudeSessionsNeverReceiveMultilinePastes(t *testing.T) {
	const (
		name   = "gastown__worker"
		beacon = "[gastown] gastown/worker-1 • 2026-09-28T10:00:00"
		role   = "# GC Role Worker\n\nRun the claim block first."
		claim  = "Run gc hook --claim --json now."
		nudge  = "Blocker closed.\n\nContinue your bead."
	)
	primed := beacon + "\n\n" + role
	cases := []struct {
		name     string
		cfg      runtime.Config
		metaName string
		// priorKind is the agent-kind marker a crashed prior life left behind.
		priorKind string
		// startup is the text the session must be able to read at startup.
		startup string
		// claude sessions get the file delivery: args is the argv after
		// herdr's `--` ahead of the system-prompt file, and lead is the
		// beacon the kickoff keeps.
		claude bool
		args   string
		lead   string
		// rawRun, for a session launched through the pane shell, is the
		// command text the pane must run: %FLAG% stands for the appended
		// system-prompt-file flag, and a command without it must get none.
		rawRun string
		// startOnly checks the startup turn alone: the fake herdr cannot take
		// a multi-line paste into a raw pane and still answer a pane probe.
		startOnly bool
	}{
		{
			name:    "fresh claude launch",
			cfg:     runtime.Config{Command: "claude --effort medium", PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim,
			claude:  true,
			args:    "--effort medium ",
			lead:    beacon + " ",
		},
		{
			// gc's restart of a session with a resume key: no prime, and the
			// whole restart text in the nudge.
			name:    "resumed claude launch",
			cfg:     runtime.Config{Command: "claude --resume 7f3c2a1e", Nudge: primed + "\n\n---\n\n" + claim},
			startup: primed + "\n\n---\n\n" + claim,
			claude:  true,
			args:    "--resume 7f3c2a1e ",
			lead:    beacon + " ",
		},
		{
			name:    "claude prime without a beacon",
			cfg:     runtime.Config{Command: "claude", PromptSuffix: shellquote.Quote(role)},
			startup: role,
			claude:  true,
		},
		{
			name:    "raw claude wrapper",
			cfg:     runtime.Config{Command: "/opt/gc/bin/claude-rotate --effort medium", ProviderName: claudeKind, PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim,
			claude:  true,
			lead:    beacon + " ",
			rawRun:  "/opt/gc/bin/claude-rotate --effort medium %FLAG%",
		},
		{
			// GUARD on Linux: POSIX quoting already handles this special path.
			name:     "raw claude wrapper, metadata directory with a space and an apostrophe",
			cfg:      runtime.Config{Command: "/opt/gc/bin/claude-rotate --effort medium", ProviderName: claudeKind, PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			metaName: "O'Neil Files", startup: primed + "\n\n" + claim, claude: true, lead: beacon + " ",
			rawRun: "/opt/gc/bin/claude-rotate --effort medium %FLAG%",
		},
		{
			name:    "codex family with a claude executable",
			cfg:     runtime.Config{Command: "claude --effort medium", ProviderName: "codex", PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim,
		},
		{
			name:    "unknown custom family with a claude executable",
			cfg:     runtime.Config{Command: "claude --effort medium", ProviderName: "myclaude", PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim, claude: true, args: "--effort medium ", lead: beacon + " ",
		},
		{
			name:    "claude family with a registered other kind",
			cfg:     runtime.Config{Command: "codex", ProviderName: claudeKind, PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim,
		},
		{
			name:    "raw claude shell chain",
			cfg:     runtime.Config{Command: "CLAUDE_CONFIG_DIR=/tmp/acct claude-rotate --effort medium | tee /dev/null", ProviderName: claudeKind, PromptSuffix: shellquote.Quote(primed), Nudge: claim},
			startup: primed + "\n\n" + claim,
			claude:  true,
			lead:    beacon + " ",
			rawRun:  "CLAUDE_CONFIG_DIR=/tmp/acct claude-rotate --effort medium | tee /dev/null",
		},
		{
			name:      "codex wrapper unchanged",
			cfg:       runtime.Config{Command: "/opt/gc/bin/codex-rotate", ProviderName: "codex", PromptSuffix: shellquote.Quote(primed)},
			startup:   primed,
			startOnly: true,
		},
		{
			name:    "codex launch",
			cfg:     runtime.Config{Command: "codex", PromptSuffix: shellquote.Quote(primed)},
			startup: primed,
		},
		{
			name:      "codex after a crashed claude life",
			cfg:       runtime.Config{Command: "codex", PromptSuffix: shellquote.Quote(primed)},
			priorKind: claudeKind,
			startup:   primed,
		},
	}
	for _, original := range cases[:3] {
		original.name += " with an explicit claude family"
		original.cfg.ProviderName = claudeKind
		cases = append(cases, original)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, state := newFakeHerdrProvider(t)
			if tc.metaName != "" {
				p.metaDir = filepath.Join(t.TempDir(), tc.metaName)
			}
			listenHerdrSocket(t, p)
			if tc.priorKind != "" {
				if err := p.SetMeta(name, metaAgentKind, tc.priorKind); err != nil {
					t.Fatal(err)
				}
			}
			if err := p.Start(context.Background(), name, tc.cfg); err != nil {
				t.Fatalf("Start: %v", err)
			}
			wantKind := ""
			if tc.claude {
				wantKind = claudeKind
			}
			if kind, err := p.GetMeta(name, metaAgentKind); err != nil || kind != wantKind {
				t.Fatalf("agent kind marker = %q, %v; want %q", kind, err, wantKind)
			}
			nudges := []string{nudge, "You have mail."}
			if tc.startOnly {
				nudges = nil
			}
			for _, text := range nudges {
				if err := p.Nudge(name, runtime.TextContent(text)); err != nil {
					t.Fatalf("Nudge(%q): %v", text, err)
				}
			}
			calls := fakeCalls(t, state)
			if !tc.startOnly && !strings.Contains(calls, "agent prompt %5 You have mail.\n") {
				t.Fatalf("one-line nudge was not delivered as it is:\n%s", calls)
			}
			if !tc.claude {
				if strings.Contains(calls, "--append-system-prompt-file") || !strings.Contains(calls, "agent prompt %5 "+tc.startup+" --wait") {
					t.Fatalf("%s startup text was not delivered as it is:\n%s", tc.cfg.Command, calls)
				}
				if !tc.startOnly && !strings.Contains(calls, "agent prompt %5 "+nudge+"\n") {
					t.Fatalf("%s multi-line nudge was not delivered as it is:\n%s", tc.cfg.Command, calls)
				}
				return
			}
			if strings.Contains(calls, "\n\n") {
				t.Fatalf("multi-line text reached the Claude pane:\n%s", calls)
			}
			path := filepath.Join(p.metaDir, sanitize(name), claudeStartupPromptKey)
			if tc.rawRun == "" {
				if !regexp.MustCompile(`(?m)^agent start \S+ --kind claude .* -- ` + regexp.QuoteMeta(tc.args+"--append-system-prompt-file "+path) + `$`).MatchString(calls) {
					t.Fatalf("claude was not launched with the startup text as a system-prompt file %s:\n%s", path, calls)
				}
			} else {
				if strings.Contains(calls, "agent start ") {
					t.Fatalf("a wrapper launch was swapped for herdr's canonical agent:\n%s", calls)
				}
				want := strings.ReplaceAll(tc.rawRun, "%FLAG%", "--append-system-prompt-file "+runtime.ShellQuote(path))
				assertRawLaunchCommand(t, state, calls, want)
				if !strings.Contains(tc.rawRun, "%FLAG%") && strings.Contains(calls, "--append-system-prompt-file") {
					t.Fatalf("a compound command was given a system-prompt-file flag:\n%s", calls)
				}
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != tc.startup {
				t.Fatalf("startup file = %q, %v; want %q", b, err, tc.startup)
			}
			kickoff := tc.lead + "Your Gas City instructions for this session are in " + path + ". Read that file and follow it now, starting with the first action it names."
			if !regexp.MustCompile(`(?m)^agent prompt %5 ` + regexp.QuoteMeta(kickoff) + ` --wait `).MatchString(calls) {
				t.Fatalf("first turn is not the one-line kickoff naming the startup file:\n%s", calls)
			}
			pointer := regexp.MustCompile(`(?m)^agent prompt %5 Gas City sent you a message for this session in (.+)\. Read that file and act on it now\.$`).FindStringSubmatch(calls)
			if pointer == nil {
				t.Fatalf("multi-line nudge was not replaced by a one-line pointer:\n%s", calls)
			}
			if b, err := os.ReadFile(pointer[1]); err != nil || string(b) != nudge {
				t.Fatalf("nudge file = %q, %v; want %q", b, err, nudge)
			}
		})
	}
}

// A sidecar whose agent kind cannot be read must not cost the nudge: it is
// delivered as it is, exactly as before the Claude file delivery existed.
func TestClaudeSafeNudgeDeliversVerbatimWhenTheKindIsUnreadable(t *testing.T) {
	p, _ := newFakeHerdrProvider(t)
	const name = "gastown__worker"
	// A directory where the marker file belongs makes its read fail (EISDIR).
	if err := os.MkdirAll(filepath.Join(p.metaDir, sanitize(name), metaAgentKind), 0o700); err != nil {
		t.Fatal(err)
	}
	const text = "Blocker closed.\n\nContinue your bead."
	if got, err := p.claudeSafeNudge(name, text); err != nil || got != text {
		t.Fatalf("claudeSafeNudge = %q, %v; want the text as it is", got, err)
	}
}

// Each multi-line Claude nudge leaves a file that must outlive its delivery,
// so writing one prunes the session's nudge files older than
// claudeNudgeRetention and nothing else: a younger nudge may still be unread,
// and the rest of the sidecar is the session's metadata.
func TestClaudeSafeNudgePrunesOnlyExpiredNudgeFiles(t *testing.T) {
	p, _ := newFakeHerdrProvider(t)
	const name = "gastown__worker"
	if err := p.SetMeta(name, metaAgentKind, claudeKind); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(p.metaDir, sanitize(name))
	expired := time.Now().Add(-claudeNudgeRetention - time.Minute)
	kept := map[string]bool{
		"nudge-1.md":           false,
		"nudge-2.md":           true,
		metaBoundPane:          true,
		claudeStartupPromptKey: true,
	}
	for key := range kept {
		if err := p.SetMeta(name, key, "x"); err != nil {
			t.Fatal(err)
		}
		mtime := expired
		if key == "nudge-2.md" {
			mtime = time.Now().Add(-claudeNudgeRetention + time.Minute)
		}
		if err := os.Chtimes(filepath.Join(dir, key), mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	got, err := p.claudeSafeNudge(name, "Blocker closed.\n\nContinue your bead.")
	if err != nil {
		t.Fatalf("claudeSafeNudge: %v", err)
	}
	for key, want := range kept {
		_, err := os.Stat(filepath.Join(dir, key))
		if present := err == nil; present != want || (err != nil && !errors.Is(err, os.ErrNotExist)) {
			t.Errorf("%s present = %v (%v); want %v", key, present, err, want)
		}
	}
	pointer := regexp.MustCompile(`in (.+)\. Read that file`).FindStringSubmatch(got)
	if pointer == nil {
		t.Fatalf("claudeSafeNudge = %q; want a pointer to the nudge file", got)
	}
	if _, err := os.Stat(pointer[1]); err != nil {
		t.Fatalf("the nudge just written was pruned: %v", err)
	}
}

func TestClaudeSessionFollowsTheResolvedFamily(t *testing.T) {
	for _, tc := range []struct {
		name, family string
		spec         launchSpec
		want         bool
	}{
		{"empty family, claude kind", "", launchSpec{Kind: "claude"}, true},
		{"claude family, claude kind", "claude", launchSpec{Kind: "claude"}, true},
		{"claude family, wrapper", "claude", launchSpec{Raw: "/opt/gc/bin/claude-rotate --effort medium"}, true},
		{"claude family, chain", "claude", launchSpec{Raw: "CLAUDE_CONFIG_DIR=/tmp/acct claude-rotate --effort medium | tee /dev/null"}, true},
		{"codex family, claude kind", "codex", launchSpec{Kind: "claude"}, false},
		{"gemini family, claude kind", "gemini", launchSpec{Kind: "claude"}, false},
		{"custom family, claude kind", "myclaude", launchSpec{Kind: "claude"}, true},
		{"custom family, wrapper", "myclaude", launchSpec{Raw: "/opt/gc/bin/claude-rotate"}, false},
		{"codex family, wrapper", "codex", launchSpec{Raw: "/opt/gc/bin/codex-rotate"}, false},
		{"codex family, codex kind", "codex", launchSpec{Kind: "codex"}, false},
		{"empty family, wrapper", "", launchSpec{Raw: "/opt/gc/bin/claude-rotate"}, false},
		{"empty family, codex kind", "", launchSpec{Kind: "codex"}, false},
		{"claude family, codex kind", "claude", launchSpec{Kind: "codex"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := claudeSession(tc.family, tc.spec); got != tc.want {
				t.Errorf("claudeSession(%q, %+v) = %v, want %v", tc.family, tc.spec, got, tc.want)
			}
		})
	}
}
