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
