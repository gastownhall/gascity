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

// readPlanFixture reads one of the real pane captures under
// testdata/claude-plan.
func readPlanFixture(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-plan", name))
	if err != nil {
		t.Fatalf("reading fixture %s: %v", name, err)
	}
	return strings.Split(strings.ReplaceAll(string(data), "\r", ""), "\n")
}

// The captures under testdata/claude-plan are real `tmux capture-pane -p -S
// -120` takes of Claude Code's plan-approval menu (issue #7116), driven on a
// private tmux socket (`tmux -L gc-plan-capture`) with the installed builds.
// Every live capture holds the same menu: the frame titled "Ready to code?",
// the plan box under "Here is Claude's plan:", the question box reading
// "Claude has written up a plan and is ready to execute. Would you like to
// proceed?", and the Select whose last row is the input row (decline). What
// varies is the wrapping, the focus and the plan text. Provenance, per file:
//   - plan-2.1.328-*.txt: Claude Code 2.1.328 (~/.local/share/claude/versions/
//     2.1.328), haiku, plan mode via --permission-mode plan, the pane resized
//     between takes: 80x40, 160x40 and 40x40/36x40 of one session's menu
//     (plan "Write current date to date.txt"), then that menu with focus
//     moved to the input row, and the pane after approving (a second
//     session) and after declining (Escape). The long-plan capture is a
//     60-step plan whose box viewports (the ↓ row).
//   - plan-2.1.330-80x40.txt: Claude Code 2.1.330, same flow, pinning that
//     the menu's shape did not drift between builds.
//
// The 2.1.328 bundle draws the input row's placeholder ("Tell Claude what to
// change"), not the "No, keep planning" label older reports guessed, so no
// label text is matched by name: the decline row is the menu's last option.
func TestParsePlanApproval_Fixtures(t *testing.T) {
	const question = "Claude has written up a plan and is ready to execute. Would you like to proceed?"
	choices := []string{"Yes, and use auto mode", "Yes, manually approve edits", "Tell Claude what to change"}
	for _, tc := range []struct {
		fixture    string
		wantFocus  string
		wantPlanIn string
	}{
		{fixture: "plan-2.1.328-80x40.txt", wantFocus: "Yes, and use auto mode", wantPlanIn: "Plan: Write current date to date.txt"},
		{fixture: "plan-2.1.328-160x40.txt", wantFocus: "Yes, and use auto mode", wantPlanIn: "Plan: Write current date to date.txt"},
		{fixture: "plan-2.1.328-focus-input-80x40.txt", wantFocus: "Tell Claude what to change", wantPlanIn: "Plan: Write current date to date.txt"},
		{fixture: "plan-2.1.328-long-plan-80x40.txt", wantFocus: "Yes, and use auto mode", wantPlanIn: "Plan: Build a small web app"},
		{fixture: "plan-2.1.330-80x40.txt", wantFocus: "Yes, and use auto mode", wantPlanIn: "Plan: Write current date to date.txt"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			q := parseQuestionDialog(readPlanFixture(t, tc.fixture))
			if q == nil {
				t.Fatal("parseQuestionDialog = nil; want the live plan-approval menu")
			}
			if !strings.HasSuffix(q.Question, "Would you like to proceed?") || q.Question != question {
				t.Errorf("Question = %q, want %q", q.Question, question)
			}
			if !slices.Equal(q.Choices, choices) {
				t.Errorf("Choices = %q, want the drawn option labels in pane order %q", q.Choices, choices)
			}
			if !slices.Equal(q.Numbers, []int{1, 2, 3}) {
				t.Errorf("Numbers = %v, want [1 2 3]", q.Numbers)
			}
			if q.Focused != tc.wantFocus {
				t.Errorf("Focused = %q, want %q", q.Focused, tc.wantFocus)
			}
			if q.Header != "Ready to code?" {
				t.Errorf("Header = %q, want Ready to code?", q.Header)
			}
			if q.Decline != 3 {
				t.Errorf("Decline = %d, want 3 (the menu's last option)", q.Decline)
			}
			if len(q.Summary) != 1 || !strings.Contains(q.Summary[0], tc.wantPlanIn) {
				t.Errorf("Summary = %q, want one entry holding %q", q.Summary, tc.wantPlanIn)
			}
			if !strings.HasPrefix(q.requestID(), "tmux-question-") {
				t.Errorf("requestID = %q, want the tmux-question- prefix", q.requestID())
			}
		})
	}
}

// The plan menu's request ID follows the plan, not the pane: repeated reads
// of one capture, the same menu rewrapped at another width, and a cursor move
// all keep it, while a revised plan (the plan text edited) moves it, so a
// respond aimed at an old plan cannot answer a new one.
func TestPlanApproval_RequestIDStable(t *testing.T) {
	idOf := func(lines []string) string {
		t.Helper()
		q := parseQuestionDialog(lines)
		if q == nil {
			t.Fatalf("parseQuestionDialog = nil for a live plan menu:\n%s", strings.Join(lines, "\n"))
		}
		return q.requestID()
	}
	narrow := readPlanFixture(t, "plan-2.1.328-80x40.txt")
	wide := readPlanFixture(t, "plan-2.1.328-160x40.txt")
	id := idOf(narrow)
	if again := idOf(readPlanFixture(t, "plan-2.1.328-80x40.txt")); again != id {
		t.Errorf("request ID moved between two reads of one capture: %q vs %q", id, again)
	}
	if rewrapped := idOf(wide); rewrapped != id {
		t.Errorf("request ID moved with the pane width: %q (80 cols) vs %q (160 cols)", id, rewrapped)
	}
	refocused := readPlanFixture(t, "plan-2.1.328-focus-input-80x40.txt")
	if moved := idOf(refocused); moved != id {
		t.Errorf("request ID moved with the cursor: %q vs %q", id, moved)
	}

	revised := slices.Clone(narrow)
	i := slices.Index(revised, "   Plan: Write current date to date.txt")
	if i < 0 {
		t.Fatal("fixture lost its plan line")
	}
	revised[i] = "   Plan: Write yesterday's date to date.txt"
	if edited := idOf(revised); edited == id {
		t.Errorf("request ID %q did not move when the plan was revised", id)
	}
}

// A pane narrower than the menu wraps it: the question breaks across rows,
// a label wraps where its row overflows, and the focused option's
// description sits under the bottom option at the same indent a wrap would
// use. The parses must stay the same menu: the question rejoined whole, the
// wrapped label rejoined, the description folded into no label. The price of
// telling a description (drawn only below the bottom option) from a wrap of
// that bottom option is that at 36 columns the last option's own second row
// is dropped from its label with the description.
func TestParsePlanApproval_Wraps(t *testing.T) {
	const question = "Claude has written up a plan and is ready to execute. Would you like to proceed?"
	for _, tc := range []struct {
		fixture  string
		lastWant string
	}{
		{fixture: "plan-2.1.328-40x40.txt", lastWant: "Tell Claude what to change"},
		{fixture: "plan-2.1.328-36x40.txt", lastWant: "Tell Claude what to"},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			q := parseQuestionDialog(readPlanFixture(t, tc.fixture))
			if q == nil {
				t.Fatal("parseQuestionDialog = nil; want the wrapped plan-approval menu")
			}
			if q.Question != question {
				t.Errorf("Question = %q, want the question rejoined whole: %q", q.Question, question)
			}
			if q.Choices[1] != "Yes, manually approve edits" {
				t.Errorf("Choices[1] = %q, want the wrapped label rejoined: Yes, manually approve edits", q.Choices[1])
			}
			if q.Choices[2] != tc.lastWant {
				t.Errorf("Choices[2] = %q, want %q", q.Choices[2], tc.lastWant)
			}
			for _, label := range q.Choices {
				if strings.Contains(label, "shift+tab") {
					t.Errorf("label %q folds in the focused option's description", label)
				}
			}
			if q.Decline != 3 {
				t.Errorf("Decline = %d, want 3", q.Decline)
			}
		})
	}
}

// A plan-approval menu in history is not a pending one: once answered or
// declined, the frame scrolls up over the composer, and a pane holding it
// that way — after approving (auto mode banner, composer), after declining
// (rejected plan quoted, composer), or the live menu with a composer drawn
// under it — parses to no question, and delivery into it is not refused.
func TestParsePlanApproval_MustBeLive(t *testing.T) {
	live := readPlanFixture(t, "plan-2.1.328-80x40.txt")
	withComposer := strings.Join(live, "\n") + `
────────────────────────────────────────────────────────────────────────────────
❯
────────────────────────────────────────────────────────────────────────────────
  ? for shortcuts
`
	for _, tc := range []struct {
		name    string
		fixture string
		lines   []string
	}{
		{"after approving", "plan-2.1.328-after-approve-80x40.txt", nil},
		{"after declining", "plan-2.1.328-after-decline-80x40.txt", nil},
		{"composer under the menu", "", strings.Split(withComposer, "\n")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines := tc.lines
			if lines == nil {
				lines = readPlanFixture(t, tc.fixture)
			}
			if q := parseQuestionDialog(lines); q != nil {
				t.Fatalf("parseQuestionDialog = %+v, want nil: the menu is history, not a live question", q)
			}
		})
	}

	// A pane whose menu scrolled into history is delivered to as any idle
	// pane is: the prompt guard does not refuse it.
	fe := &fakeExecutor{agentPane: true, out: withComposer}
	if err := (&Tmux{exec: fe}).checkNoApprovalPrompt("s"); err != nil {
		t.Fatalf("checkNoApprovalPrompt = %v, want nil", err)
	}
}

// planAnswerExecutor serves before to every capture until a key is sent — a
// digit typed with -l, or the named Escape the decline row takes — and after
// from then on: the pane the key moved the menu to, or the same pane for a
// menu that stayed.
type planAnswerExecutor struct {
	paneExecutor
	after string
}

func (e *planAnswerExecutor) execute(args []string) (string, error) {
	if sendsKeys(args) {
		e.pane = e.after
	}
	return e.paneExecutor.execute(args)
}

func (e *planAnswerExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	return e.execute(args)
}

// Respond answers the plan-approval menu as it is drawn: an option that acts
// (a "Yes" row) is picked with its number key — typed once, with -l and no
// Enter — by its label or by its number; the decline row, the menu's last
// option whatever its label, is picked with the named key Escape, sent
// without -l, as the menu declines in the terminal. A response naming
// another request is refused with ErrInteractionGone and one naming no
// option with ErrInteractionActionUnavailable, before any key; a menu that
// stays past the deadline is an error with its key typed once.
func TestRespondQuestion_PlanMenu(t *testing.T) {
	live := strings.Join(readPlanFixture(t, "plan-2.1.328-80x40.txt"), "\n") + "\n"
	approved := strings.Join(readPlanFixture(t, "plan-2.1.328-after-approve-80x40.txt"), "\n") + "\n"
	declined := strings.Join(readPlanFixture(t, "plan-2.1.328-after-decline-80x40.txt"), "\n") + "\n"
	tm0, _ := questionTmux(live)
	pending, err := (&Provider{tm: tm0}).Pending("plan")
	if err != nil || pending == nil {
		t.Fatalf("Pending = %+v, %v; want the open plan menu", pending, err)
	}
	for _, tc := range []struct {
		name, text, after, wantKey string
		wantLiteral                bool
	}{
		{"yes by label", "Yes, and use auto mode", approved, "1", true},
		{"yes by number", "2", approved, "2", true},
		{"decline by drawn label", "Tell Claude what to change", declined, "Escape", false},
		{"decline by number", "3", declined, "Escape", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withFastRespondVerify(t, time.Second)
			ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: live, inMode: "0"}, after: tc.after}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			if err := tm.Respond("plan", runtime.InteractionResponse{RequestID: pending.RequestID, Action: QuestionSelectAction, Text: tc.text}); err != nil {
				t.Fatalf("Respond(select %q) = %v, want nil", tc.text, err)
			}
			var keyCalls [][]string
			for _, call := range ex.calls {
				if sendsKeys(call) {
					keyCalls = append(keyCalls, call)
				}
			}
			if len(keyCalls) != 1 {
				t.Fatalf("send-keys calls = %q, want exactly one", keyCalls)
			}
			got := keyCalls[0]
			if key := got[len(got)-1]; key != tc.wantKey {
				t.Errorf("typed %q, want %q", key, tc.wantKey)
			}
			if literal := slices.Contains(got, "-l"); literal != tc.wantLiteral {
				t.Errorf("send-keys argv %q carries -l = %v, want %v", got, literal, tc.wantLiteral)
			}
			if slices.Contains(got, "Enter") {
				t.Errorf("send-keys argv %q types Enter too", got)
			}
		})
	}

	for _, tc := range []struct {
		name, text, requestID string
		want                  error
	}{
		{"no such option", "Ship it", pending.RequestID, runtime.ErrInteractionActionUnavailable},
		{"another request", "Yes, and use auto mode", "tmux-question-0123456789abcdef", runtime.ErrInteractionGone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: live, inMode: "0"}, after: approved}
			tm := &Tmux{cfg: DefaultConfig(), exec: ex}
			err := tm.Respond("plan", runtime.InteractionResponse{RequestID: tc.requestID, Action: QuestionSelectAction, Text: tc.text})
			if !errors.Is(err, tc.want) {
				t.Fatalf("Respond(select %q) = %v, want %v", tc.text, err, tc.want)
			}
			requireNoKeys(t, ex.calls, false)
		})
	}

	t.Run("menu stays", func(t *testing.T) {
		withFastRespondVerify(t, 20*time.Millisecond)
		ex := &planAnswerExecutor{paneExecutor: paneExecutor{pane: live, inMode: "0"}, after: live}
		tm := &Tmux{cfg: DefaultConfig(), exec: ex}
		err := tm.Respond("plan", runtime.InteractionResponse{RequestID: pending.RequestID, Action: QuestionSelectAction, Text: "Yes, and use auto mode"})
		if err == nil || !strings.Contains(err.Error(), "still showed") {
			t.Fatalf("Respond = %v, want the page-still-showed error", err)
		}
		typed := 0
		for _, call := range ex.calls {
			if sendsKeys(call) {
				typed++
			}
		}
		if typed != 1 {
			t.Fatalf("send-keys calls = %d, want the key typed exactly once", typed)
		}
	})
}

// Every delivery path refuses to type into a live plan-approval menu: Enter
// picks the highlighted option, so the text would answer the plan. The
// refusal is runtime.ErrPendingInteraction and sends no keys — on the
// immediate path (NudgeNow), the idle-waiting one (Nudge) and the
// under-the-lock session nudge (NudgeSession) — the same guard a permission
// prompt has.
func TestNudgeNow_RefusesToTypeIntoPlanMenu(t *testing.T) {
	cases := []struct {
		name  string
		nudge func(fe *fakeExecutor) error
	}{
		{"NudgeNow", func(fe *fakeExecutor) error {
			return (&Provider{tm: &Tmux{exec: fe}}).NudgeNow("s", runtime.TextContent("hello?"))
		}},
		{"Nudge", func(fe *fakeExecutor) error {
			return (&Provider{tm: &Tmux{exec: fe}}).Nudge("s", runtime.TextContent("hello?"))
		}},
		{"NudgeSession", func(fe *fakeExecutor) error {
			return (&Tmux{exec: fe}).NudgeSession("s", "hello?")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fe := &fakeExecutor{agentPane: true, out: planModeApprovalPane}
			if err := tc.nudge(fe); !errors.Is(err, runtime.ErrPendingInteraction) {
				t.Fatalf("error = %v, want runtime.ErrPendingInteraction", err)
			}
			for _, call := range fe.calls {
				if sendsKeys(call) {
					t.Fatalf("keys were sent into a pending plan-approval menu: %v", call)
				}
			}
		})
	}
}
