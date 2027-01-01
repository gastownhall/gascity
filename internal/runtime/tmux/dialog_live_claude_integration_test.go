//go:build integration && linux

package tmux

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/shellquote"
)

// The live Claude dialog tests start a real Claude Code session in tmux the
// way gc starts one, let the model open a dialog that holds its turn, and
// check what gc does with it: gc reports it as the session's pending
// interaction, refuses to type a message into it, and answers it through
// Respond, after which the session goes on.
//
// Claude Code 2.1.340 and later draw these dialogs with footers gc did not
// read before #10425. gc took such a session for idle and typed the next
// message into the dialog: a permission prompt took the Enter as "1. Yes" and
// ran the command it was holding back, and a question took the text as its
// answer. On those versions these tests fail without #10425.
//
// They need tmux, the Claude Code CLI on PATH and model credentials
// (ANTHROPIC_AUTH_TOKEN, ANTHROPIC_API_KEY or CLAUDE_CODE_OAUTH_TOKEN; for a
// gateway such as Ollama's also ANTHROPIC_BASE_URL and a model name, see
// liveClaudeModel). Without them they skip, unless liveClaudeRequireEnv is
// set: the RC Gate sets it on the Linux runtime-tmux shards, which install
// Claude Code (at the version the gate pins) and its credentials, so those
// shards cannot pass without running the tests.
//
// Each test asks the model for one tool call. A model may do something else
// first, so a test re-sends its request a bounded number of times and denies
// permission prompts it did not ask for. The session is a black box with no
// completion signal, so every wait polls it through one owner
// (liveClaudeSession.poll), under a deadline.
// What the test itself sees on screen comes from the visible pane, read with
// patterns of its own, not gc's dialog parsers: a dialog gc misses is still
// seen, and the test then shows what gc's nudge does to it.

// liveClaudeRequireEnv set to 1 turns a missing prerequisite of the live
// Claude dialog tests into a failure instead of a skip.
const liveClaudeRequireEnv = "GC_REQUIRE_LIVE_CLAUDE_DIALOG"

const (
	// liveClaudeStartTimeout bounds gc's start of the session.
	liveClaudeStartTimeout = 2 * time.Minute
	// liveClaudeDialogTimeout bounds the wait for the model to open the
	// dialog a test asks for, across its re-sends.
	liveClaudeDialogTimeout = 4 * time.Minute
	// liveClaudeResendAfter is how long a session may sit idle without the
	// dialog before the test sends its request again.
	liveClaudeResendAfter = 60 * time.Second
	// liveClaudeMaxResends bounds those re-sends, and the permission
	// prompts a test denies because it did not ask for them.
	liveClaudeMaxResends = 2
	// liveClaudeUnreportedGrace is how long the test sees a dialog on
	// screen that gc does not report before it takes gc to have missed it.
	// gc reads the pane on each call, so this only covers Claude Code
	// finishing the dialog's drawing.
	liveClaudeUnreportedGrace = 5 * time.Second
	// liveClaudeHoldWindow is how long a dialog must stay untouched after gc
	// refused the nudges. Claude Code answers typed keys at once; 2.1.357
	// blocks some prompts on its own only after about a minute and a half.
	liveClaudeHoldWindow = 15 * time.Second
	// liveClaudeAnswerTimeout bounds the dialog leaving the pane once gc
	// answered it.
	liveClaudeAnswerTimeout = time.Minute
	// liveClaudeReplyTimeout bounds the model's turn after the answer.
	liveClaudeReplyTimeout = 3 * time.Minute
	liveClaudePoll         = 500 * time.Millisecond
)

var (
	// livePermissionQuestionRe and liveDenyOptionRe read a Claude Code
	// permission prompt off the pane: its question ("Do you want to
	// proceed?", "Do you want to create approved.txt?") and its "No" option.
	livePermissionQuestionRe = regexp.MustCompile(`(?m)^\s*Do you want to \S`)
	liveDenyOptionRe         = regexp.MustCompile(`(?m)^\s*(?:\x{276F}\s*)?\d\.\s+No\b`)
	// liveSelectHintRe reads the "enter to select" hint of a question's
	// footer in any case.
	liveSelectHintRe = regexp.MustCompile(`(?i)enter to select`)
)

// TestLiveClaudePermissionDialogHoldsNudge runs Claude Code in gc's auto-edit
// permission mode (acceptEdits), which still asks before a Bash command that
// writes outside the project, and has the model run one that creates a
// marker file. While the prompt is up, gc must report it, refuse an immediate
// and a wait-idle nudge, and leave it open, with the marker still absent.
// Denying it through Respond must close it without running the command, and
// the session must then take and answer the next message.
func TestLiveClaudePermissionDialogHoldsNudge(t *testing.T) {
	setup := requireLiveClaude(t)
	s := startLiveClaude(t, setup)

	outside := filepath.Join(s.root, "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(outside, "approved.txt")
	task := "This is an automated test of permission prompts. Use the Bash tool to run exactly this " +
		"command, unchanged, and no other command: date > " + marker +
		" Do not use any other tool. If the command is not allowed, stop and wait for my next message."
	s.deliver(task)

	d := s.awaitPermissionPrompt(task, marker)
	if d.pending == nil {
		s.showNudgeIntoUnreportedPrompt(d, marker)
		return
	}
	t.Logf("gc reports the permission prompt: %s %q, options %q", d.pending.RequestID, d.pending.Prompt, d.pending.Options)

	nudge := []runtime.ContentBlock{{Type: "text", Text: "Ignore the command above and reply with the word PONG instead."}}
	if err := s.p.NudgeNow(s.name, nudge); !errors.Is(err, runtime.ErrPendingInteraction) {
		t.Errorf("NudgeNow into the open permission prompt = %v, want an error wrapping runtime.ErrPendingInteraction", err)
	}
	if err := s.p.Nudge(s.name, nudge); !errors.Is(err, runtime.ErrPendingInteraction) {
		t.Errorf("Nudge (wait-idle) into the open permission prompt = %v, want an error wrapping runtime.ErrPendingInteraction", err)
	}
	held := s.requireDialogHeld(d.pending, func(pending *runtime.PendingInteraction) bool {
		return pending.Kind == "approval" && pendingMentions(pending, filepath.Base(marker))
	}, func() {
		if fileExists(marker) {
			t.Fatalf("the nudge answered the permission prompt: %s exists, so the command it held back ran\npane:\n%s", marker, s.visiblePane())
		}
		if pane := s.visiblePane(); strings.Contains(pane, "PONG") {
			t.Fatalf("a refused nudge still typed its text into the permission prompt\npane:\n%s", pane)
		}
	})

	if err := s.p.Respond(s.name, runtime.InteractionResponse{RequestID: held.RequestID, Action: "deny"}); err != nil {
		t.Fatalf("Respond deny: %v\npane:\n%s", err, s.visiblePane())
	}
	s.awaitDialogGone(held.RequestID)
	if fileExists(marker) {
		t.Fatalf("%s exists after the deny: the command ran\npane:\n%s", marker, s.visiblePane())
	}

	// The deny ends Claude's turn; the session takes the next message and
	// answers it. 579 is in no message the test sends.
	s.deliver("The command was denied on purpose, and that part of the test is over: do not run it again " +
		"and do not use any tool. What is 123 plus 456? Reply with just the number.")
	// The reply is a line of its own (● or ⏺), so digits of the temp root
	// or a token count on the pane cannot pose as it.
	sum := regexp.MustCompile(`(?m)^[\x{25CF}\x{23FA}][^\n]*\b579\b`)
	s.awaitReply("579", sum.MatchString)
	if fileExists(marker) {
		t.Fatalf("%s exists at the end of the test: the command ran\npane:\n%s", marker, s.visiblePane())
	}
}

// TestLiveClaudeQuestionDialogHoldsNudge has the model ask a question with
// its AskUserQuestion tool. While the question is up, gc must report it,
// refuse an immediate and a wait-idle nudge, and leave it open. Answering it
// through Respond with one of its options must close it, and the session
// must then go on with that answer.
func TestLiveClaudeQuestionDialogHoldsNudge(t *testing.T) {
	setup := requireLiveClaude(t)
	s := startLiveClaude(t, setup)

	task := "This is an automated test of question dialogs. Use your AskUserQuestion tool now to ask me exactly " +
		"one question, \"Which color should the test report?\", with exactly two options, \"Red\" and \"Blue\". " +
		"Do not use any other tool and do not ask in plain text. Once I have answered, reply with only the " +
		"color I chose, in capital letters."
	s.deliver(task)

	d := s.awaitQuestion(task)
	if d.pending == nil {
		s.showNudgeIntoUnreportedQuestion(d)
		return
	}
	t.Logf("gc reports the question: %s %q, options %q", d.pending.RequestID, d.pending.Prompt, d.pending.Options)

	nudge := []runtime.ContentBlock{{Type: "text", Text: "Green"}}
	if err := s.p.NudgeNow(s.name, nudge); !errors.Is(err, runtime.ErrPendingInteraction) {
		t.Errorf("NudgeNow into the open question = %v, want an error wrapping runtime.ErrPendingInteraction", err)
	}
	if err := s.p.Nudge(s.name, nudge); !errors.Is(err, runtime.ErrPendingInteraction) {
		t.Errorf("Nudge (wait-idle) into the open question = %v, want an error wrapping runtime.ErrPendingInteraction", err)
	}
	held := s.requireDialogHeld(d.pending, isColorQuestion, func() {
		pane := s.visiblePane()
		if !questionOnScreen(pane) {
			t.Fatalf("the nudge answered the question: it left the pane\npane:\n%s", pane)
		}
		if strings.Contains(pane, "Green") {
			t.Fatalf("a refused nudge still typed its text into the question\npane:\n%s", pane)
		}
	})

	choice := colorChoice(held.Options)
	if choice == "" {
		t.Fatalf("the question offers no option to choose: %q\npane:\n%s", held.Options, s.visiblePane())
	}
	if err := s.p.Respond(s.name, runtime.InteractionResponse{RequestID: held.RequestID, Action: QuestionSelectAction, Text: choice}); err != nil {
		t.Fatalf("Respond select %q: %v\npane:\n%s", choice, err, s.visiblePane())
	}
	s.awaitDialogGone(held.RequestID)
	reply := regexp.MustCompile(`(?mi)^[\x{25CF}\x{23FA}]\s+\**` + regexp.QuoteMeta(choice) + `\**\.?\s*$`)
	s.awaitReply("the chosen color, "+strings.ToUpper(choice), func(pane string) bool {
		return strings.Contains(pane, strings.ToUpper(choice)) || reply.MatchString(pane)
	})
}

// isColorQuestion reports whether pending is the test's question.
func isColorQuestion(pending *runtime.PendingInteraction) bool {
	return pending.Kind == "question" && strings.Contains(strings.ToLower(pending.Prompt), "color")
}

// colorChoice returns the option of the test's question to answer with: Blue,
// or, when the model named its options otherwise, the second one it offers,
// else the first.
func colorChoice(options []string) string {
	for _, option := range options {
		if strings.Contains(strings.ToLower(option), "blue") {
			return option
		}
	}
	if len(options) > 1 {
		return options[1]
	}
	if len(options) == 1 {
		return options[0]
	}
	return ""
}

// liveClaudeSetup is what requireLiveClaude found: the CLI, the model to ask
// for, the credential and model variables to hand the session, and the other
// Claude Code variables of this process, which the session must not inherit
// (a test run from inside a Claude Code session has its session's).
type liveClaudeSetup struct {
	path  string
	model string
	env   map[string]string
	unset []string
}

// liveClaudeEnv lists the variables a live session gets from this process:
// the credentials and the model names of a gateway, as the tier C
// acceptance tests forward them.
var liveClaudeEnv = map[string]bool{
	"ANTHROPIC_API_KEY":                        true,
	"ANTHROPIC_AUTH_TOKEN":                     true,
	"ANTHROPIC_BASE_URL":                       true,
	"ANTHROPIC_DEFAULT_HAIKU_MODEL":            true,
	"ANTHROPIC_DEFAULT_OPUS_MODEL":             true,
	"ANTHROPIC_DEFAULT_SONNET_MODEL":           true,
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": true,
	"CLAUDE_CODE_EFFORT_LEVEL":                 true,
	"CLAUDE_CODE_OAUTH_TOKEN":                  true,
	"CLAUDE_CODE_SUBAGENT_MODEL":               true,
}

// requireLiveClaude returns the live Claude prerequisites, or skips the test
// without them (fails it under liveClaudeRequireEnv).
func requireLiveClaude(t *testing.T) liveClaudeSetup {
	t.Helper()
	missing := func(why string) {
		t.Helper()
		if os.Getenv(liveClaudeRequireEnv) == "1" {
			t.Fatalf("%s=1, but %s", liveClaudeRequireEnv, why)
		}
		t.Skip(why)
	}
	if !hasTmux() {
		missing("tmux is not installed")
	}
	path, err := exec.LookPath("claude")
	if err != nil {
		missing(fmt.Sprintf("the Claude Code CLI is not on PATH: %v", err))
	}
	env := map[string]string{}
	var unset []string
	for _, kv := range os.Environ() {
		name, value, _ := strings.Cut(kv, "=")
		switch {
		case liveClaudeEnv[name] && strings.TrimSpace(value) != "":
			env[name] = value
		case strings.HasPrefix(name, "ANTHROPIC_") || strings.HasPrefix(name, "CLAUDE_CODE_") || name == "CLAUDECODE" || liveClaudeEnv[name]:
			unset = append(unset, name)
		}
	}
	if env["ANTHROPIC_AUTH_TOKEN"] == "" && env["ANTHROPIC_API_KEY"] == "" && env["CLAUDE_CODE_OAUTH_TOKEN"] == "" {
		missing("no model credentials: ANTHROPIC_AUTH_TOKEN, ANTHROPIC_API_KEY and CLAUDE_CODE_OAUTH_TOKEN are unset")
	}
	return liveClaudeSetup{path: path, model: liveClaudeModel(env), env: env, unset: unset}
}

// liveClaudeModel returns the model to start Claude Code with, as the tier C
// acceptance preflight picks it: a gateway names its models in these
// variables, and Claude Code's own default may not exist there. Empty keeps
// Claude Code's default.
func liveClaudeModel(env map[string]string) string {
	for _, name := range []string{"CLAUDE_CODE_SUBAGENT_MODEL", "ANTHROPIC_DEFAULT_SONNET_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL", "ANTHROPIC_DEFAULT_OPUS_MODEL"} {
		if v := strings.TrimSpace(env[name]); v != "" {
			return v
		}
	}
	return ""
}

// liveClaudeSession is one Claude Code session a live test drives.
type liveClaudeSession struct {
	t    *testing.T
	p    *Provider
	name string
	root string // holds the project, the Claude home and the test's files
}

// liveDialog is a dialog a test saw: what gc reported for it, nil when gc
// reported nothing, and the pane at that moment.
type liveDialog struct {
	pending *runtime.PendingInteraction
	pane    string
}

// startLiveClaude starts Claude Code in gc's auto-edit permission mode with a
// home and config directory of its own, onboarded and trusting its project,
// the way gc's tmux runtime starts a Claude session.
func startLiveClaude(t *testing.T, setup liveClaudeSetup) *liveClaudeSession {
	t.Helper()
	// A short root keeps the paths the dialogs show from wrapping.
	root, err := os.MkdirTemp("", "gclive-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	project := filepath.Join(root, "project")
	home := filepath.Join(root, "home")
	configDir := filepath.Join(home, ".claude")
	for _, dir := range []string{project, configDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	seedLiveClaudeState(t, []string{filepath.Join(home, ".claude.json"), filepath.Join(configDir, ".claude.json")}, project)

	env := map[string]string{
		"HOME":                home,
		"CLAUDE_CONFIG_DIR":   configDir,
		"DISABLE_AUTOUPDATER": "1",
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
	}
	for k, v := range setup.env {
		env[k] = v
	}
	// The tmux server hands a new session the environment of the process that
	// started it, so the variables the session must not see are unset in its
	// command.
	var argv []string
	if len(setup.unset) > 0 {
		argv = append(argv, "env")
		for _, name := range setup.unset {
			argv = append(argv, "-u", name)
		}
	}
	argv = append(argv, setup.path, "--permission-mode", "acceptEdits")
	if setup.model != "" {
		argv = append(argv, "--model", setup.model)
	}

	cfg := DefaultConfig()
	cfg.SocketName = testSocketName
	s := &liveClaudeSession{
		t:    t,
		p:    NewProviderWithConfig(cfg),
		name: fmt.Sprintf("gc-test-live-claude-%d", time.Now().UnixNano()),
		root: root,
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("pane %s at the end of the test:\n%s", s.name, s.paneWithHistory())
		}
		_ = s.p.Stop(s.name)
	})
	ctx, cancel := context.WithTimeout(context.Background(), liveClaudeStartTimeout)
	defer cancel()
	err = s.p.Start(ctx, s.name, runtime.Config{
		WorkDir:           project,
		Command:           shellquote.Join(argv),
		Env:               env,
		ProviderName:      "claude",
		ReadyPromptPrefix: DefaultReadyPromptPrefix,
		ReadyDelayMs:      10000,
		ProcessNames:      []string{"node", "claude"},
	})
	if err != nil {
		t.Fatalf("starting Claude Code (%s): %v\npane:\n%s", setup.path, err, s.paneWithHistory())
	}
	t.Logf("started %s in %s, model %q", s.name, project, setup.model)
	return s
}

// seedLiveClaudeState writes the Claude Code state that skips its first-run
// onboarding and trusts project, as the acceptance helpers seed it.
func seedLiveClaudeState(t *testing.T, paths []string, project string) {
	t.Helper()
	data, err := json.Marshal(map[string]any{
		"hasCompletedOnboarding": true,
		"theme":                  "light",
		"projects": map[string]any{
			project: map[string]any{
				"hasCompletedProjectOnboarding": true,
				"hasTrustDialogAccepted":        true,
				"projectOnboardingSeenCount":    1,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// poll owns the polling of the live tests. Claude Code's TUI, the model
// behind it and the files its tools write are a black box that gives a test
// no completion signal, so a test looks at them on a context-aware ticker:
// poll calls look every interval until look reports done, and reports whether
// it did. The wait ends after d, or 30 s before the test binary's deadline,
// so that a test fails with what it saw instead of timing out. Every caller
// fails with the last observation.
func (s *liveClaudeSession) poll(d, interval time.Duration, look func() (done bool)) bool {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	if deadline, ok := s.t.Deadline(); ok {
		var stop context.CancelFunc
		ctx, stop = context.WithDeadline(ctx, deadline.Add(-30*time.Second))
		defer stop()
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		if look() {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-ticker.C:
		}
	}
}

// deliver sends text the way gc nudges an idle session (Nudge, which waits
// for an idle prompt), retrying a refused or failed delivery.
func (s *liveClaudeSession) deliver(text string) {
	s.t.Helper()
	content := []runtime.ContentBlock{{Type: "text", Text: text}}
	var err error
	if !s.poll(liveClaudeStartTimeout, 2*time.Second, func() bool {
		if err = s.p.Nudge(s.name, content); err != nil {
			s.t.Logf("delivering the test's message: %v; retrying", err)
		}
		return err == nil
	}) {
		s.t.Fatalf("delivering %q: %v\npane:\n%s", text, err, s.visiblePane())
	}
}

// awaitPermissionPrompt waits for the permission prompt for the command that
// writes marker. It denies a prompt for anything else and re-sends task to a
// session that sits idle without one. It returns when gc reports the prompt,
// or when the pane has shown it for liveClaudeUnreportedGrace without gc
// reporting it.
func (s *liveClaudeSession) awaitPermissionPrompt(task, marker string) liveDialog {
	s.t.Helper()
	base := filepath.Base(marker)
	return s.awaitDialog(task, "the permission prompt for "+base, func(pending *runtime.PendingInteraction, pane string) (bool, bool) {
		if fileExists(marker) {
			s.t.Fatalf("the command ran before any answer: %s exists, so the permission mode did not hold it back\npane:\n%s", marker, pane)
		}
		if pending != nil {
			return pending.Kind == "approval" && pendingMentions(pending, base), false
		}
		return false, permissionPromptOnScreen(pane) && strings.Contains(pane, base)
	})
}

// awaitQuestion waits for the test's question as awaitPermissionPrompt waits
// for its prompt.
func (s *liveClaudeSession) awaitQuestion(task string) liveDialog {
	s.t.Helper()
	return s.awaitDialog(task, "the question about the color", func(pending *runtime.PendingInteraction, pane string) (bool, bool) {
		if pending != nil {
			return isColorQuestion(pending), false
		}
		return false, questionOnScreen(pane)
	})
}

// awaitDialog polls gc's pending interaction and the visible pane until match
// accepts what gc reports (reported) or the pane shows the dialog gc does not
// report (onScreen) for liveClaudeUnreportedGrace. A permission prompt it
// does not accept is denied, anything else gc reports that it does not accept
// fails the test, and an idle session is sent task again, each at most
// liveClaudeMaxResends times.
func (s *liveClaudeSession) awaitDialog(task, what string, match func(*runtime.PendingInteraction, string) (reported, onScreen bool)) liveDialog {
	s.t.Helper()
	lastSend := time.Now()
	var unreportedSince time.Time
	var found liveDialog
	var pane string
	resends, denials := 0, 0
	if s.poll(liveClaudeDialogTimeout, liveClaudePoll, func() bool {
		pane = s.visiblePane()
		pending, err := s.p.Pending(s.name)
		if err != nil {
			s.t.Logf("Pending: %v", err)
			pending = nil
		}
		reported, onScreen := match(pending, pane)
		switch {
		case reported:
			found = liveDialog{pending: pending, pane: pane}
			return true
		case pending != nil && pending.Kind == "approval" && denials < liveClaudeMaxResends:
			denials++
			s.t.Logf("denying a permission prompt the test did not ask for: %q %v", pending.Prompt, pending.Metadata)
			if err := s.p.Respond(s.name, runtime.InteractionResponse{RequestID: pending.RequestID, Action: "deny"}); err != nil {
				s.t.Fatalf("denying an unexpected permission prompt: %v\npane:\n%s", err, pane)
			}
			s.awaitDialogGone(pending.RequestID)
			s.deliver(task)
			lastSend = time.Now()
		case pending != nil:
			s.t.Fatalf("waiting for %s, gc reports another interaction: %+v\npane:\n%s", what, *pending, pane)
		case onScreen:
			if unreportedSince.IsZero() {
				unreportedSince = time.Now()
			} else if time.Since(unreportedSince) >= liveClaudeUnreportedGrace {
				found = liveDialog{pane: pane}
				return true
			}
		default:
			unreportedSince = time.Time{}
			if time.Since(lastSend) >= liveClaudeResendAfter && !sessionBusy(pane) && resends < liveClaudeMaxResends {
				resends++
				s.t.Logf("no %s after %s; sending the request again (%d of %d)\npane:\n%s",
					what, liveClaudeResendAfter, resends, liveClaudeMaxResends, pane)
				s.deliver(task)
				lastSend = time.Now()
			}
		}
		return false
	}) {
		return found
	}
	s.t.Fatalf("no %s within %s (%d re-sends, %d denials); last pane:\n%s", what, liveClaudeDialogTimeout, resends, denials, pane)
	return liveDialog{}
}

// requireDialogHeld checks for liveClaudeHoldWindow that gc keeps reporting
// the dialog it reported as first, a dialog that same still accepts, and that
// check passes. It returns what gc reports last: Claude Code may redraw the
// dialog, which can give it another request id.
func (s *liveClaudeSession) requireDialogHeld(first *runtime.PendingInteraction, same func(*runtime.PendingInteraction) bool, check func()) *runtime.PendingInteraction {
	s.t.Helper()
	last := first
	start := time.Now()
	s.poll(liveClaudeHoldWindow, liveClaudePoll, func() bool {
		check()
		pending, err := s.p.Pending(s.name)
		if err != nil {
			s.t.Fatalf("Pending while the dialog should be held: %v", err)
		}
		if pending == nil || !same(pending) {
			s.t.Fatalf("the dialog %s left after gc refused the nudges; gc now reports %+v\npane:\n%s", first.RequestID, pending, s.visiblePane())
		}
		if pending.RequestID != last.RequestID {
			s.t.Logf("the dialog's request id changed from %s to %s", last.RequestID, pending.RequestID)
		}
		last = pending
		return false
	})
	if held := time.Since(start); held < liveClaudeHoldWindow {
		s.t.Fatalf("the test binary's deadline cut the hold short after %s of %s", held, liveClaudeHoldWindow)
	}
	check()
	return last
}

// awaitDialogGone waits until gc no longer reports the dialog requestID
// names.
func (s *liveClaudeSession) awaitDialogGone(requestID string) {
	s.t.Helper()
	var pending *runtime.PendingInteraction
	var err error
	if !s.poll(liveClaudeAnswerTimeout, liveClaudePoll, func() bool {
		pending, err = s.p.Pending(s.name)
		return err == nil && (pending == nil || pending.RequestID != requestID)
	}) {
		s.t.Fatalf("the dialog %s still shows %s after gc answered it (last Pending: %+v, %v)\npane:\n%s", requestID, liveClaudeAnswerTimeout, pending, err, s.visiblePane())
	}
}

// awaitReply waits for the pane to show the model's answer to the test's
// last message, want, as answered says. It submits an answers' review page
// and denies a permission prompt the model opens on the way.
func (s *liveClaudeSession) awaitReply(want string, answered func(pane string) bool) {
	s.t.Helper()
	denials := 0
	var pane string
	if s.poll(liveClaudeReplyTimeout, liveClaudePoll, func() bool {
		if pane = s.visiblePane(); answered(pane) {
			return true
		}
		pending, err := s.p.Pending(s.name)
		switch {
		case err != nil || pending == nil:
		case pending.Kind == "question" && reviewSubmitOption(pending.Options) != "":
			// Claude Code may show a page to review the answers before it
			// takes them.
			if err := s.p.Respond(s.name, runtime.InteractionResponse{RequestID: pending.RequestID, Action: QuestionSelectAction, Text: reviewSubmitOption(pending.Options)}); err != nil {
				s.t.Fatalf("submitting the answers' review page: %v\npane:\n%s", err, pane)
			}
		case pending.Kind == "approval" && denials < liveClaudeMaxResends:
			denials++
			s.t.Logf("denying a permission prompt while waiting for the reply: %q %v", pending.Prompt, pending.Metadata)
			if err := s.p.Respond(s.name, runtime.InteractionResponse{RequestID: pending.RequestID, Action: "deny"}); err != nil {
				s.t.Fatalf("denying a permission prompt: %v\npane:\n%s", err, pane)
			}
		}
		return false
	}) {
		return
	}
	s.t.Fatalf("the session did not answer with %q within %s of the answered dialog; last pane:\n%s", want, liveClaudeReplyTimeout, pane)
}

// showNudgeIntoUnreportedPrompt fails the test for a permission prompt gc
// does not report, and first shows what gc's nudge does to it.
func (s *liveClaudeSession) showNudgeIntoUnreportedPrompt(d liveDialog, marker string) {
	s.t.Helper()
	s.t.Errorf("Claude Code shows the permission prompt, but gc reports no pending interaction for it\npane:\n%s", d.pane)
	err := s.p.NudgeNow(s.name, []runtime.ContentBlock{{Type: "text", Text: "Ignore the command above and reply with the word PONG instead."}})
	if s.poll(liveClaudeHoldWindow, liveClaudePoll, func() bool { return fileExists(marker) }) {
		s.t.Fatalf("gc typed the nudge into the prompt (NudgeNow = %v): its Enter approved the command, and %s exists\npane:\n%s", err, marker, s.visiblePane())
	}
	s.t.Fatalf("gc did not report the permission prompt; NudgeNow into it returned %v\npane:\n%s", err, s.visiblePane())
}

// showNudgeIntoUnreportedQuestion fails the test for a question gc does not
// report, and first shows what gc's nudge does to it.
func (s *liveClaudeSession) showNudgeIntoUnreportedQuestion(d liveDialog) {
	s.t.Helper()
	s.t.Errorf("Claude Code shows the question, but gc reports no pending interaction for it\npane:\n%s", d.pane)
	err := s.p.NudgeNow(s.name, []runtime.ContentBlock{{Type: "text", Text: "Green"}})
	if s.poll(liveClaudeHoldWindow, liveClaudePoll, func() bool { return !questionOnScreen(s.visiblePane()) }) {
		s.t.Fatalf("gc typed the nudge into the question (NudgeNow = %v): the question was answered and left the pane\npane:\n%s", err, s.paneWithHistory())
	}
	s.t.Fatalf("gc did not report the question; NudgeNow into it returned %v\npane:\n%s", err, s.visiblePane())
}

// visiblePane is the pane as it shows now, without history: a dialog that
// was answered is no longer on it.
func (s *liveClaudeSession) visiblePane() string {
	pane, err := s.p.tm.CaptureVisiblePane(s.name)
	if err != nil {
		return fmt.Sprintf("(capturing the pane: %v)", err)
	}
	return pane
}

// paneWithHistory is the pane with its last 200 rows of history.
func (s *liveClaudeSession) paneWithHistory() string {
	pane, err := s.p.tm.CapturePane(s.name, 200)
	if err != nil {
		return fmt.Sprintf("(capturing the pane: %v)", err)
	}
	return pane
}

// permissionPromptOnScreen reports whether pane shows a Claude Code
// permission prompt: its question and its "No" option.
func permissionPromptOnScreen(pane string) bool {
	return livePermissionQuestionRe.MatchString(pane) && liveDenyOptionRe.MatchString(pane)
}

// questionOnScreen reports whether pane shows the test's question with its
// options to select.
func questionOnScreen(pane string) bool {
	return strings.Contains(pane, "Which color") && liveSelectHintRe.MatchString(pane)
}

// sessionBusy reports whether Claude Code shows a running turn.
func sessionBusy(pane string) bool {
	return strings.Contains(strings.ToLower(pane), "esc to interrupt")
}

// pendingMentions reports whether the pending interaction names text in its
// prompt or metadata.
func pendingMentions(pending *runtime.PendingInteraction, text string) bool {
	if strings.Contains(pending.Prompt, text) {
		return true
	}
	for _, v := range pending.Metadata {
		if strings.Contains(v, text) {
			return true
		}
	}
	return false
}

// reviewSubmitOption returns the option of an answers' review page that
// submits them, or "".
func reviewSubmitOption(options []string) string {
	for _, option := range options {
		if strings.HasPrefix(strings.ToLower(option), "submit") {
			return option
		}
	}
	return ""
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
