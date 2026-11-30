package tmux

import (
	"context"
	"slices"
	"strings"
	"testing"
)

// TestMultilineMessageToClaudeArrivesAsOneBracketedPaste is issue #6028: a
// multi-line message to a Claude session was typed with send-keys -l, so each
// embedded newline reached the REPL as a keypress and the message split into
// separate submissions. A multi-line message must arrive as one bracketed
// paste (paste-buffer -p), never as typed text carrying raw newlines.
func TestMultilineMessageToClaudeArrivesAsOneBracketedPaste(t *testing.T) {
	exec := &fakeExecutor{out: "GC_PROVIDER=claude"}
	tm := &Tmux{cfg: DefaultConfig(), exec: exec}
	msg := "First paragraph MARKER_ONE.\n\nSecond paragraph MARKER_TWO.\n\nFinal paragraph."
	if err := tm.sendLiteralText(context.Background(), "worker-1", msg); err != nil {
		t.Fatalf("sendLiteralText = %v", err)
	}
	pasted := false
	for _, c := range exec.calls {
		if slices.Contains(c, "send-keys") && slices.Contains(c, "-l") {
			for _, a := range c {
				if strings.Contains(a, "\n") {
					t.Errorf("multi-line message typed with send-keys -l (newlines become keypresses): %q", c)
				}
			}
		}
		if slices.Contains(c, "paste-buffer") && slices.Contains(c, "-p") {
			pasted = true
		}
	}
	if !pasted {
		t.Fatalf("no bracketed paste-buffer -p; calls %q", exec.calls)
	}
}
