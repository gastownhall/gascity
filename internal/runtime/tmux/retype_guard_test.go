package tmux

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

func retype(p *Provider, text string) error {
	return p.NudgeFenced(context.Background(), fenceModelSession, runtime.TextContent(text), runtime.FencedNudge{Fence: testFence, Immediate: true, Retype: true})
}

// A retype types into Claude's framed input box and nowhere else.
func TestRetypeTypesIntoTheFramedInputBox(t *testing.T) {
	m := claudeModel("")()
	m.env["GC_PROVIDER"] = "claude"
	if err := retype(fenceModelProvider(m), "hello"); err != nil {
		t.Fatalf("retype = %v", err)
	}
	if _, events, _ := m.snapshot(); !slices.Contains(events, "text:hello") || !slices.Contains(events, "key:Enter") {
		t.Fatalf("events %q, want the text and its submit", events)
	}
}

func TestRetypeSendsNoKeyWithoutAFramedInputBox(t *testing.T) {
	for _, tc := range []struct{ name, family, screen string }{
		{"numbered menu", "claude", unrecognizedDialogPane},
		{"unnumbered choice row", "claude", "Delete these files?\n\n❯ Yes\n  No\n\nEnter to select"},
		{"bare prompt glyph", "claude", "● Done.\n❯ "},
		{"shell", "claude", "$ "},
		{"feedback survey over no box", "claude", feedbackSurveySessionFixture},
		{"family without a box reader", "codex", "› "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newFenceModel(nil, fenceEnv(testFence)).ownFenced(testFence)
			m.env["GC_PROVIDER"] = tc.family
			m.screen = func(*fenceModel) string { return tc.screen }
			err := retype(fenceModelProvider(m), "hello")
			if !errors.Is(err, runtime.ErrNudgeNotSent) {
				t.Fatalf("retype = %v, want ErrNudgeNotSent", err)
			}
			if _, events, _ := m.snapshot(); len(events) != 0 {
				t.Fatalf("events %q, want no key", events)
			}
		})
	}
}

// A dialog that replaces the input box between two looks gets no key: the
// last look before the text is the one that counts.
func TestRetypeLooksAgainRightBeforeTyping(t *testing.T) {
	for n := 1; n <= 8; n++ {
		pane := newFakeClaudePane("")
		pane.prompt = "Delete these files?\n\n❯ Yes\n  No\n\nEnter to select"
		pane.promptOnCapture = n
		m := newFenceModel(pane, fenceEnv(testFence)).ownFenced(testFence)
		m.env["GC_PROVIDER"] = "claude"
		err := retype(fenceModelProvider(m), "hello")
		if len(pane.promptKeys) != 0 {
			t.Fatalf("dialog from capture %d: keys %q reached it (retype = %v)", n, pane.promptKeys, err)
		}
	}
}

// A nudge whose permission-prompt read fails typed nothing, and says so.
func TestNudgeThatCannotReadForAPromptIsNotSent(t *testing.T) {
	exec := &fakeExecutor{agentPane: true, err: errors.New("capture failed")}
	tm := NewTmux()
	tm.exec = exec
	err := (&Provider{tm: tm}).NudgeNow("lab", runtime.TextContent("hello"))
	if !errors.Is(err, runtime.ErrNudgeNotSent) {
		t.Fatalf("NudgeNow = %v, want ErrNudgeNotSent", err)
	}
	for _, args := range exec.calls {
		if sub := tmuxSubcommand(args); sub == "send-keys" || sub == "paste-buffer" {
			t.Fatalf("tmux %q ran, want no input", args)
		}
	}
}

// A nudge or retype that could not read the pane before its text typed
// nothing, whichever look failed, and says so: a caller takes any other error
// as text that may be in the pane.
func TestNudgeThatTypedNothingSaysSo(t *testing.T) {
	for name, send := range map[string]func(*testing.T, *fakeClaudePane) error{
		"nudge": func(t *testing.T, pane *fakeClaudePane) error {
			return nudgeNowText(t, pane, "run the tests")
		},
		"retype": func(_ *testing.T, pane *fakeClaudePane) error {
			m := newFenceModel(pane, fenceEnv(testFence)).ownFenced(testFence)
			m.env["GC_PROVIDER"] = "claude"
			return retype(fenceModelProvider(m), "run the tests")
		},
	} {
		t.Run(name, func(t *testing.T) {
			refused := 0
			for n := 1; n <= 8; n++ {
				pane := newFakeClaudePane("")
				pane.captureErr = errors.New("capture-pane: timed out")
				pane.captureErrOnCapture = n
				err := send(t, pane)
				if err == nil || pane.draft != "" || len(pane.submitted) != 0 {
					continue
				}
				refused++
				if !errors.Is(err, runtime.ErrNudgeNotSent) && !errors.Is(err, runtime.ErrInputNotSent) {
					t.Errorf("capture %d failed and nothing was typed, but the error does not say so: %v", n, err)
				}
			}
			if refused == 0 {
				t.Fatal("no failed capture stopped the send, so nothing was checked")
			}
		})
	}
}

// A look that fails after the text was pasted leaves it in the input box, so
// that error must not say nothing was sent.
func TestNudgeThatLosesSightAfterThePasteDoesNotSayUnsent(t *testing.T) {
	pane := newFakeClaudePane("")
	pane.captureErr = errors.New("capture-pane: timed out")
	pane.captureErrAfterPaste = 2 // capture 1 is submitEnterAndConfirm's busy baseline

	err := nudgeNowText(t, pane, "run the tests")
	if !errors.Is(err, errPromptLookFailed) {
		t.Fatalf("NudgeNow = %v, want the look before Enter to refuse", err)
	}
	if errors.Is(err, runtime.ErrNudgeNotSent) || pane.draft != "run the tests" {
		t.Fatalf("NudgeNow = %v with draft %q, want the text in the box and no not-sent claim", err, pane.draft)
	}
}
