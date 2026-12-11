package tmux

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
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

// loadBufferCaptureExecutor records the contents of every buffer load-buffer
// read, so a test can assert what a paste delivered without parsing argv.
type loadBufferCaptureExecutor struct {
	fakeExecutor
	loaded []string
}

func (c *loadBufferCaptureExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	if tmuxSubcommand(args) == "load-buffer" {
		data, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return "", fmt.Errorf("reading the file load-buffer was given: %w", err)
		}
		c.loaded = append(c.loaded, string(data))
	}
	return c.fakeExecutor.executeCtx(context.Background(), args)
}

// TestSendKeysLiteralWithRetryPastesMultilineTextForEveryFamily is issue
// #6028: a multi-line message under the send-keys limit was typed with
// send-keys -l for every provider family except codex, so each embedded
// line break reached the TUI as a keypress and Claude read it as submit —
// one brief became several turns and only the last paragraph was answered,
// while gc reported success. A message with a line break must arrive as one
// bracketed paste for every family; a one-line message must keep being
// typed.
func TestSendKeysLiteralWithRetryPastesMultilineTextForEveryFamily(t *testing.T) {
	var brief strings.Builder
	brief.WriteString("first paragraph MARKER_ONE.\n\n")
	for i := 1; i <= 16; i++ {
		fmt.Fprintf(&brief, "middle paragraph %02d carries MARKER_%02d.\n\n", i, i)
	}
	brief.WriteString("final paragraph, no marker.")

	families := []string{"claude", "codex", "gemini", "opencode", "copilot", "my-custom-agent", ""}
	familyName := func(f string) string {
		if f == "" {
			return "unset"
		}
		return f
	}
	paste := []struct{ name, text string }{
		{"sixteen-marker brief", brief.String()},
		{"crlf", "first paragraph MARKER_ONE.\r\n\r\nsecond paragraph MARKER_TWO."},
		{"lone cr", "first paragraph MARKER_ONE.\rsecond paragraph MARKER_TWO."},
		{"trailing newline", "final paragraph only, no marker.\n"},
	}
	for _, family := range families {
		for _, tc := range paste {
			t.Run("paste/"+familyName(family)+"/"+tc.name, func(t *testing.T) {
				if len(tc.text) > maxSendKeysLiteralLen {
					t.Fatalf("fixture %q is %d bytes, want under the %d-byte send-keys limit", tc.name, len(tc.text), maxSendKeysLiteralLen)
				}
				exec := &loadBufferCaptureExecutor{fakeExecutor: fakeExecutor{out: "GC_PROVIDER=" + family}}
				tm := NewTmuxWithConfig(DefaultConfig())
				tm.exec = exec

				if err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", tc.text, time.Second); err != nil {
					t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
				}
				if !slices.Equal(exec.loaded, []string{tc.text}) {
					t.Fatalf("load-buffer contents = %q, want exactly the message %q", exec.loaded, tc.text)
				}
				pastes := 0
				loadedBuffer := ""
				for _, c := range exec.calls {
					switch tmuxSubcommand(c) {
					case "send-keys":
						t.Errorf("multi-line message typed with %q, want one bracketed paste", c)
					case "load-buffer":
						loadedBuffer = flagValue(c, "-b")
					case "paste-buffer":
						pastes++
						if !slices.Contains(c, "-p") || !slices.Contains(c, "-d") || !slices.Contains(c, "-r") {
							t.Errorf("paste-buffer %q, want bracketed (-p), deleting (-d) and byte-exact line feeds (-r)", c)
						}
						if got := flagValue(c, "-t"); got != paneTarget("%1") {
							t.Errorf("paste-buffer target = %q, want %q", got, paneTarget("%1"))
						}
						if got := flagValue(c, "-b"); loadedBuffer == "" || got != loadedBuffer {
							t.Errorf("paste-buffer -b %q, load-buffer -b %q: want the buffer just loaded", got, loadedBuffer)
						}
					}
				}
				if pastes != 1 {
					t.Errorf("paste-buffer calls = %d, want 1 (calls %q)", pastes, exec.calls)
				}
			})
		}
	}
	for _, family := range families {
		for _, tc := range []struct{ name, text string }{
			{"one line", "one line of text, no line break"},
			{"empty", ""},
		} {
			t.Run("type/"+familyName(family)+"/"+tc.name, func(t *testing.T) {
				exec := &loadBufferCaptureExecutor{fakeExecutor: fakeExecutor{out: "GC_PROVIDER=" + family}}
				tm := NewTmuxWithConfig(DefaultConfig())
				tm.exec = exec

				if err := tm.sendKeysLiteralWithRetry(context.Background(), "%1", tc.text, time.Second); err != nil {
					t.Fatalf("sendKeysLiteralWithRetry() = %v, want nil", err)
				}
				if len(exec.loaded) != 0 {
					t.Errorf("load-buffer calls = %q, want none for one-line text", exec.loaded)
				}
				var typed [][]string
				for _, c := range exec.calls {
					switch tmuxSubcommand(c) {
					case "paste-buffer":
						t.Errorf("one-line message pasted with %q, want it typed", c)
					case "send-keys":
						typed = append(typed, c)
					}
				}
				if len(typed) != 1 {
					t.Fatalf("send-keys calls = %q, want exactly one (calls %q)", typed, exec.calls)
				}
				call := typed[0]
				i := slices.Index(call, "-l")
				if i < 0 {
					t.Fatalf("send-keys %q lacks -l, want the text typed literally", call)
				}
				text, err := runtime.TmuxLiteralText(call[i+1:])
				if err != nil {
					t.Fatalf("reading the typed text back: %v", err)
				}
				if text != tc.text {
					t.Fatalf("typed text = %q, want %q", text, tc.text)
				}
			})
		}
	}
}
