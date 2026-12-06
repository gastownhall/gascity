package tmux

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// The captures under testdata/claude-plan are real panes of Claude Code's
// plan-approval menu (the menu ExitPlanMode opens), taken with
// `tmux -L gc-plan-capture capture-pane -p -S -120` from a scratch project on
// a private tmux server, Claude Code running with --permission-mode plan and
// trailing spaces stripped. Provenance, per file:
//   - plan-2.1.328-80x40.txt: Claude Code 2.1.328 at 80x40, the menu as it
//     opens, the cursor on option 1; the question wraps onto two rows and the
//     editor footer's plan path onto a second row.
//   - plan-2.1.328-80x40-focus-input.txt: the same menu after Down Down, the
//     cursor on the input row, which draws its placeholder.
//   - plan-2.1.328-160x40.txt: the same menu after resizing the window to 160
//     columns: the question, the plan and the footer fit one row each.
//   - plan-2.1.328-40x40.txt: resized to 40 columns: the question takes
//     three rows, the input row's description two, at the label column, and
//     the plan box scrolls (↓).
//   - plan-2.1.328-34x40.txt, plan-2.1.328-30x40.txt: resized to 34 and 30
//     columns, where "Yes, manually approve edits" (and at 30 "Yes, and use
//     auto mode") wraps under its label, and the footer takes four and five
//     rows.
//   - plan-2.1.328-80x40-long-titled-rule.txt: a 70-step plan in the same
//     session once Claude Code had named it: the plan box scrolls in place,
//     and the session's titled rule is the pane's last row, under the footer.
//   - plan-2.1.327-80x40.txt: Claude Code 2.1.327 at 80x40, the menu as it
//     opens.
//   - after-decline-2.1.328-80x40.txt: the 80x40 pane after Escape: the plan
//     stays in the transcript above the idle composer.
//   - after-approve-2.1.328-80x40.txt: the pane after option 2 was typed on a
//     second menu: "Approved Claude's plan" and the agent at work.
//
// Every menu reads "Tell Claude what to change", the input row's placeholder,
// for the row Claude Code's bundle labels "No, keep planning".
func readPlanFixture(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-plan", name))
	if err != nil {
		t.Fatalf("reading fixture %s: %v", name, err)
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n")
}

// planPane is the fixture name as the pane text a capture returns.
func planPane(t *testing.T, name string) string {
	t.Helper()
	return strings.Join(readPlanFixture(t, name), "\n") + "\n"
}

const (
	wantPlanQuestion = "Claude has written up a plan and is ready to execute. Would you like to proceed?"
	wantPlanHeader   = "Ready to code?"
	wantPlanDecline  = "Tell Claude what to change"
)

// wantPlanChoices are the option labels every captured menu draws, in pane order.
var wantPlanChoices = []string{"Yes, and use auto mode", "Yes, manually approve edits", wantPlanDecline}

// Every live capture of the plan menu parses to a question page: the
// question, the drawn labels in pane order, the focused row and the frame's
// title as its header.
func TestParsePlanApproval_Fixtures(t *testing.T) {
	for _, tc := range []struct {
		fixture     string
		wantFocused string
	}{
		{"plan-2.1.328-80x40.txt", wantPlanChoices[0]},
		{"plan-2.1.328-80x40-focus-input.txt", wantPlanDecline},
		{"plan-2.1.328-160x40.txt", wantPlanChoices[0]},
		{"plan-2.1.328-80x40-long-titled-rule.txt", wantPlanChoices[0]},
		{"plan-2.1.327-80x40.txt", wantPlanChoices[0]},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			q := parseQuestionDialog(readPlanFixture(t, tc.fixture))
			if q == nil {
				t.Fatal("parseQuestionDialog = nil, want the plan-approval menu")
			}
			if q.Question != wantPlanQuestion {
				t.Errorf("Question = %q, want %q", q.Question, wantPlanQuestion)
			}
			if !slices.Equal(q.Choices, wantPlanChoices) {
				t.Errorf("Choices = %q, want %q", q.Choices, wantPlanChoices)
			}
			if !slices.Equal(q.Numbers, []int{1, 2, 3}) {
				t.Errorf("Numbers = %v, want [1 2 3]", q.Numbers)
			}
			if q.Focused != tc.wantFocused {
				t.Errorf("Focused = %q, want %q", q.Focused, tc.wantFocused)
			}
			if q.Header != wantPlanHeader {
				t.Errorf("Header = %q, want %q", q.Header, wantPlanHeader)
			}
			if q.TerminalOnly != "" {
				t.Errorf("TerminalOnly = %q; an option's key answers the plan menu", q.TerminalOnly)
			}

			tm, _ := questionTmux(planPane(t, tc.fixture))
			pending, err := (&Provider{tm: tm}).Pending("plan")
			if err != nil || pending == nil {
				t.Fatalf("Pending = %+v, %v; want the plan menu", pending, err)
			}
			if pending.Kind != "question" || !strings.HasSuffix(pending.Prompt, "Would you like to proceed?") {
				t.Errorf("Pending Kind, Prompt = %q, %q; want a question ending in the menu's question", pending.Kind, pending.Prompt)
			}
			if !slices.Equal(pending.Options, wantPlanChoices) {
				t.Errorf("Pending Options = %q, want %q", pending.Options, wantPlanChoices)
			}
		})
	}
}

// The request ID names the menu and the plan it approves: the same on every
// read and at every width that draws the whole plan, whichever row has the
// cursor, and another one for another plan, so a response aimed at one plan
// cannot approve a revised one.
func TestPlanApproval_RequestIDStable(t *testing.T) {
	pendingID := func(t *testing.T, pane string) string {
		t.Helper()
		tm, _ := questionTmux(pane)
		pending, err := (&Provider{tm: tm}).Pending("plan")
		if err != nil || pending == nil {
			t.Fatalf("Pending = %+v, %v; want the plan menu", pending, err)
		}
		return pending.RequestID
	}
	narrow := planPane(t, "plan-2.1.328-80x40.txt")
	id := pendingID(t, narrow)
	if again := pendingID(t, narrow); again != id {
		t.Errorf("RequestID changed between reads: %q then %q", id, again)
	}
	for _, fixture := range []string{"plan-2.1.328-160x40.txt", "plan-2.1.328-80x40-focus-input.txt"} {
		if got := pendingID(t, planPane(t, fixture)); got != id {
			t.Errorf("%s RequestID = %q, want %q (the 80-column menu's)", fixture, got, id)
		}
	}
	revised := strings.Replace(narrow, "2. Write it to date.txt", "2. Append it to date.txt", 1)
	if revised == narrow {
		t.Fatal("the fixture no longer holds the plan line the test edits")
	}
	if got := pendingID(t, revised); got == id {
		t.Errorf("a revised plan kept RequestID %q; a response to the old plan would approve it", got)
	}
	if got := pendingID(t, planPane(t, "plan-2.1.328-80x40-long-titled-rule.txt")); got == id {
		t.Errorf("another plan kept RequestID %q", got)
	}
}

// While the plan menu owns the pane every delivery path refuses before any
// key: a typed Enter would pick the focused "Yes" row and start the work.
func TestNudgeNow_RefusesToTypeIntoPlanMenu(t *testing.T) {
	for _, fixture := range []string{
		"plan-2.1.328-80x40.txt",
		"plan-2.1.328-80x40-focus-input.txt",
		"plan-2.1.328-160x40.txt",
		"plan-2.1.328-34x40.txt",
		"plan-2.1.328-80x40-long-titled-rule.txt",
		"plan-2.1.327-80x40.txt",
	} {
		pane := planPane(t, fixture)
		t.Run(fixture+"/Provider.Nudge and NudgeNow", func(t *testing.T) {
			cfg := DefaultConfig()
			cfg.NudgeIdleTimeout = 5 * time.Second
			ex := &paneExecutor{pane: pane, inMode: "0"}
			p := &Provider{tm: &Tmux{cfg: cfg, exec: ex}}
			start := time.Now()
			if err := p.Nudge("plan", runtime.TextContent("hello")); !errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("Nudge = %v, want runtime.ErrPendingInteraction", err)
			}
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Fatalf("Nudge took %s to refuse; it waited for idle instead of refusing at once", elapsed)
			}
			if err := p.NudgeNow("plan", runtime.TextContent("hello")); !errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("NudgeNow = %v, want runtime.ErrPendingInteraction", err)
			}
			requireNoKeys(t, ex.calls, false)
		})
		t.Run(fixture+"/NudgeSession", func(t *testing.T) {
			ex := &paneExecutor{pane: pane, inMode: "0"}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			err := tm.NudgeSession("plan", "hello")
			if !errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("NudgeSession = %v, want runtime.ErrPendingInteraction", err)
			}
			if !strings.Contains(err.Error(), "tmux-question-") {
				t.Errorf("refusal %q carries no tmux-question- request ID", err)
			}
			requireNoKeys(t, ex.calls, false)
		})
		t.Run(fixture+"/hidden attach", func(t *testing.T) {
			ex := &paneExecutor{pane: pane, inMode: "0"}
			tm, sink := hiddenQuestionTmux(ex, "plan")
			handled, err := tm.sendHiddenAttachedText(context.Background(), "plan", "hello")
			if !handled || !errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("sendHiddenAttachedText = %v, %v; want handled with runtime.ErrPendingInteraction", handled, err)
			}
			if got := sink.written(); got != "" {
				t.Fatalf("hidden client received %q, want no writes while the plan menu is open", got)
			}
		})
	}
}

// A question or label the pane wrapped is reported whole, and the input
// row's description, drawn at its label column, is folded into no label,
// however the width places it.
func TestParsePlanApproval_Wraps(t *testing.T) {
	for _, fixture := range []string{
		"plan-2.1.328-40x40.txt",
		"plan-2.1.328-34x40.txt",
		"plan-2.1.328-30x40.txt",
	} {
		t.Run(fixture, func(t *testing.T) {
			q := parseQuestionDialog(readPlanFixture(t, fixture))
			if q == nil {
				t.Fatal("parseQuestionDialog = nil, want the plan-approval menu")
			}
			if q.Question != wantPlanQuestion {
				t.Errorf("Question = %q, want %q", q.Question, wantPlanQuestion)
			}
			if !slices.Equal(q.Choices, wantPlanChoices) {
				t.Errorf("Choices = %q, want %q", q.Choices, wantPlanChoices)
			}
			tm, _ := questionTmux(planPane(t, fixture))
			pending, err := (&Provider{tm: tm}).Pending("plan")
			if err != nil || pending == nil {
				t.Fatalf("Pending = %+v, %v; want the plan menu", pending, err)
			}
			if pending.Prompt != wantPlanQuestion || !slices.Equal(pending.Options, wantPlanChoices) {
				t.Errorf("Pending Prompt, Options = %q, %q; want %q, %q", pending.Prompt, pending.Options, wantPlanQuestion, wantPlanChoices)
			}
		})
	}
}

// planAnswerExecutor serves before to every capture until a key reaches the
// pane — a typed key (send-keys -l) or a named one such as Escape, not the
// copy-mode exit — and after from then on. It records each key-sending call.
type planAnswerExecutor struct {
	paneExecutor
	after string
	sent  [][]string
}

func (e *planAnswerExecutor) execute(args []string) (string, error) {
	if sendsKeys(args) && !slices.Contains(args, "-X") {
		e.sent = append(e.sent, slices.Clone(args))
		e.pane = e.after
	}
	return e.paneExecutor.execute(args)
}

func (e *planAnswerExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	return e.execute(args)
}

// planPendingID returns the RequestID Pending reports for pane.
func planPendingID(t *testing.T, pane string) string {
	t.Helper()
	tm, _ := questionTmux(pane)
	pending, err := (&Provider{tm: tm}).Pending("plan")
	if err != nil || pending == nil {
		t.Fatalf("Pending = %+v, %v; want the plan menu", pending, err)
	}
	return pending.RequestID
}

// requireOneKey fails unless sent is one send-keys call to the agent pane
// sending want, typed literally (-l) or as a named key, and no Enter.
func requireOneKey(t *testing.T, sent [][]string, want string, literal bool) {
	t.Helper()
	keys := []string{want}
	if literal {
		keys = []string{"-l", want}
	}
	if len(sent) == 1 {
		call := sent[0]
		i := slices.Index(call, "send-keys")
		if i >= 0 && len(call) == i+3+len(keys) && call[i+1] == "-t" &&
			strings.HasSuffix(call[i+2], "%1") && slices.Equal(call[i+3:], keys) {
			return
		}
	}
	t.Fatalf("keys sent = %q, want exactly one send-keys -t <agent pane> %q", sent, keys)
}

// Respond answers a "Yes" row of the plan menu, named by its label in any
// case or by its number, with that row's digit, typed once and never with
// Enter, and returns once the menu leaves the pane. A menu still showing at
// the deadline is an error and gets no second key; a stale request or an
// option the menu does not offer is refused before any key.
func TestRespondQuestion_PlanMenu(t *testing.T) {
	menu := planPane(t, "plan-2.1.328-80x40.txt")
	approved := planPane(t, "after-approve-2.1.328-80x40.txt")
	declined := planPane(t, "after-decline-2.1.328-80x40.txt")
	id := planPendingID(t, menu)

	t.Run("select a Yes row", func(t *testing.T) {
		withFastRespondVerify(t, time.Second)
		for _, tc := range []struct{ text, wantKey string }{
			{"yes, MANUALLY approve edits", "2"},
			{"  Yes, and use auto mode ", "1"},
			{"2", "2"},
		} {
			ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: menu, inMode: "0"}, after: approved}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			err := tm.Respond("plan", runtime.InteractionResponse{RequestID: id, Action: QuestionSelectAction, Text: tc.text})
			if err != nil {
				t.Fatalf("Respond(select %q) = %v, want nil", tc.text, err)
			}
			requireOneKey(t, ex.sent, tc.wantKey, true)
		}
	})

	t.Run("menu still showing at the deadline", func(t *testing.T) {
		withFastRespondVerify(t, 20*time.Millisecond)
		ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: menu, inMode: "0"}, after: menu}
		tm := &Tmux{cfg: DefaultConfig(), exec: ex}
		err := tm.Respond("plan", runtime.InteractionResponse{RequestID: id, Action: QuestionSelectAction, Text: "1"})
		if err == nil || !strings.Contains(err.Error(), "still showed") {
			t.Fatalf("Respond = %v, want the page-still-showed error", err)
		}
		requireOneKey(t, ex.sent, "1", true)
	})

	t.Run("refused before any key", func(t *testing.T) {
		withFastRespondVerify(t, time.Second)
		for _, tc := range []struct {
			name, requestID, action, text string
			want                          error
		}{
			{"stale request", "tmux-question-0123456789abcdef", QuestionSelectAction, "1", runtime.ErrInteractionGone},
			{"unknown label", id, QuestionSelectAction, "Yes, and bypass permissions", runtime.ErrInteractionActionUnavailable},
			{"no such number", id, QuestionSelectAction, "4", runtime.ErrInteractionActionUnavailable},
			{"approve action", id, "approve", "", runtime.ErrInteractionActionUnavailable},
		} {
			ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: menu, inMode: "0"}, after: declined}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			err := tm.Respond("plan", runtime.InteractionResponse{RequestID: tc.requestID, Action: tc.action, Text: tc.text})
			if !errors.Is(err, tc.want) {
				t.Fatalf("%s: Respond = %v, want %v", tc.name, err, tc.want)
			}
			requireNoKeys(t, ex.calls, false)
		}
	})
}

// The menu's last row is its input row, which Claude Code's menu declines
// with Escape: its digit only focuses the input, where an empty submit does
// nothing. Selecting it, by its drawn label or its number, sends Escape once.
func TestRespondQuestion_PlanMenuDeclinesWithEscape(t *testing.T) {
	withFastRespondVerify(t, time.Second)
	declined := planPane(t, "after-decline-2.1.328-80x40.txt")
	for _, tc := range []struct{ fixture, text string }{
		{"plan-2.1.328-80x40.txt", wantPlanDecline},
		{"plan-2.1.328-80x40.txt", "tell claude what to change"},
		{"plan-2.1.328-80x40.txt", "3"},
		{"plan-2.1.328-80x40-focus-input.txt", wantPlanDecline},
		{"plan-2.1.328-34x40.txt", "3"},
	} {
		t.Run(tc.fixture+"/"+tc.text, func(t *testing.T) {
			menu := planPane(t, tc.fixture)
			ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: menu, inMode: "0"}, after: declined}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			err := tm.Respond("plan", runtime.InteractionResponse{RequestID: planPendingID(t, menu), Action: QuestionSelectAction, Text: tc.text})
			if err != nil {
				t.Fatalf("Respond(select %q) = %v, want nil", tc.text, err)
			}
			requireOneKey(t, ex.sent, "Escape", false)
		})
	}
}

// The menu is pending only as the pane's live bottom block. Once answered it
// leaves the pane, and a menu frame with an idle composer or agent output
// under it is history: nothing is reported and delivery is not refused. A
// menu under another question is not the plan menu.
func TestParsePlanApproval_MustBeLive(t *testing.T) {
	live := planPane(t, "plan-2.1.328-80x40.txt")
	if q := parseQuestionDialog(readPlanFixture(t, "plan-2.1.328-80x40.txt")); q == nil {
		t.Fatal("the live menu does not parse; the cases below would pass vacuously")
	}
	rule := strings.Repeat("─", 80)
	for name, pane := range map[string]string{
		"after approve": planPane(t, "after-approve-2.1.328-80x40.txt"),
		"after decline": planPane(t, "after-decline-2.1.328-80x40.txt"),
		"quoted above a composer": live + rule + "\n❯ \n" + rule +
			"\n  ⏸ plan mode on (shift+tab to cycle)\n",
		"agent output below": live + "\n● Approved Claude's plan\n  ⎿  Plan saved\n",
	} {
		t.Run(name, func(t *testing.T) {
			if q := parseQuestionDialog(strings.Split(pane, "\n")); q != nil {
				t.Fatalf("parseQuestionDialog = %+v, want nil", q)
			}
			tm, _ := questionTmux(pane)
			if err := tm.checkNoApprovalPrompt("plan"); errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("checkNoApprovalPrompt = %v; delivery must not be refused", err)
			}
		})
	}
	// The same frame asking another question is another dialog's, if any:
	// a permission prompt's "Do you want to proceed?" stays an approval.
	wrapped := "Claude has written up a plan and is ready to execute. Would you like to\n   proceed?"
	for name, question := range map[string]string{
		"permission prompt question": "Do you want to proceed?",
		"codex overlay question":     "Would you like to run the following command?",
	} {
		t.Run(name, func(t *testing.T) {
			pane := strings.Replace(live, wrapped, question, 1)
			if pane == live {
				t.Fatal("the fixture no longer holds the question the test replaces")
			}
			if q := parseQuestionDialog(strings.Split(pane, "\n")); q != nil {
				t.Fatalf("parseQuestionDialog = %+v, want nil", q)
			}
		})
	}
}
