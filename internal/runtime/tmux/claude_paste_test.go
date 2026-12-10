package tmux

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// literalDeliveryExecutor records how literal text reaches a pane. It answers
// show-environment with GC_PROVIDER=provider (unset when provider is ""),
// reads each load-buffer file while the call runs, and fails the n-th call
// (1-based) of a subcommand with fail[subcommand][n-1] when that entry is
// non-nil. Every other command succeeds with no output, so a pane with no
// GC_PROVIDER has no pane PID and is unidentified.
type literalDeliveryExecutor struct {
	provider string
	fail     map[string][]error

	calls [][]string // tmux args after the global flags
	seen  map[string]int
}

func (e *literalDeliveryExecutor) execute(args []string) (string, error) {
	args = withoutGlobalFlags(args)
	e.calls = append(e.calls, slices.Clone(args))
	sub := args[0]
	if e.seen == nil {
		e.seen = map[string]int{}
	}
	e.seen[sub]++
	if errs := e.fail[sub]; e.seen[sub] <= len(errs) && errs[e.seen[sub]-1] != nil {
		return "", errs[e.seen[sub]-1]
	}
	switch sub {
	case "show-environment":
		if e.provider == "" {
			return "", errors.New("unknown variable: GC_PROVIDER")
		}
		return "GC_PROVIDER=" + e.provider, nil
	case "load-buffer":
		data, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			return "", err
		}
		// Record what tmux would have loaded in place of the temp path, which
		// is gone once the call returns.
		e.calls[len(e.calls)-1][len(args)-1] = "file:" + string(data)
	}
	return "", nil
}

func (e *literalDeliveryExecutor) executeCtx(_ context.Context, args []string) (string, error) {
	return e.execute(args)
}

// withoutGlobalFlags drops the -u and socket flags runCtxRaw puts first.
func withoutGlobalFlags(args []string) []string {
	for len(args) > 0 {
		switch args[0] {
		case "-u", "-N":
			args = args[1:]
		case "-L", "-S":
			args = args[2:]
		default:
			return args
		}
	}
	return args
}

// inputSteps renders the calls that move text into tmux or the pane as
// comparable steps: "load:<bytes>", "type:<text>", "paste:<flags>" and
// "delete". Buffer names and temp paths vary per call and are left out.
func inputSteps(t *testing.T, calls [][]string) []string {
	t.Helper()
	var steps []string
	for _, call := range calls {
		switch call[0] {
		case "load-buffer":
			steps = append(steps, "load:"+strings.TrimPrefix(call[len(call)-1], "file:"))
		case "send-keys":
			i := slices.Index(call, "-l")
			if i < 0 {
				steps = append(steps, "keys:"+strings.Join(call[3:], " "))
				continue
			}
			text, err := runtime.TmuxLiteralText(call[i+1:])
			if err != nil {
				t.Fatalf("send-keys -l %q: %v", call[i+1:], err)
			}
			steps = append(steps, "type:"+text)
		case "paste-buffer":
			var flags []string
			for _, a := range call[1:] {
				if a == "-p" || a == "-d" {
					flags = append(flags, a)
				}
			}
			steps = append(steps, "paste:"+strings.Join(flags, " "))
		case "delete-buffer":
			steps = append(steps, "delete")
		}
	}
	return steps
}

func newLiteralDeliveryTmux(provider string) (*Tmux, *literalDeliveryExecutor) {
	e := &literalDeliveryExecutor{provider: provider}
	tm := NewTmux()
	tm.exec = e
	return tm, e
}

// longClaudeMessage is a multi-line message of exactly n bytes.
func longClaudeMessage(n int) string {
	line := "Write these lines exactly to the file, then reply done.\n"
	text := strings.Repeat(line, n/len(line)+1)
	return text[:n]
}

// AC-1: a Claude-family message over claudePasteThreshold is staged in a
// buffer, the lead-in is typed, then the buffer is pasted; no typed command
// carries any part of the message.
func TestClaudePasteLeadInLongMessage(t *testing.T) {
	cases := map[string]string{
		"801-byte single line":          strings.Repeat("x", claudePasteThreshold+1),
		"1 KB multi-line":               longClaudeMessage(1024),
		"1200-byte multi-byte UTF-8":    strings.Repeat("é", 600),
		"4.6 KB over the send-keys cap": longClaudeMessage(4600),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			tm, e := newLiteralDeliveryTmux("claude")
			if err := tm.sendLiteralText(context.Background(), "gc-claude", text); err != nil {
				t.Fatalf("sendLiteralText: %v", err)
			}
			want := []string{"load:" + text, "type:" + claudePasteLeadIn, "paste:-p -d"}
			if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
				t.Fatalf("input steps = %q\nwant %q", got, want)
			}
		})
	}
}

// AC-2: a Claude-family message of at most claudePasteThreshold bytes that
// tmux accepts is typed as one send-keys -l, with no lead-in and no buffer.
func TestClaudePasteLeadInShortMessageIsTyped(t *testing.T) {
	// Ten lines of 40 bytes and a 47-byte last line: the reporter's 447-byte,
	// 11-line message that arrived as one typed turn.
	elevenLines := strings.Repeat("Reply with the word below, then stop it\n", 10) + "RED-447 is the word to reply with, then stop it"
	if len(elevenLines) != 447 || strings.Count(elevenLines, "\n") != 10 {
		t.Fatalf("fixture is %d bytes, %d LFs", len(elevenLines), strings.Count(elevenLines, "\n"))
	}
	cases := map[string]string{
		"exactly the threshold":    strings.Repeat("y", claudePasteThreshold),
		"447-byte 11-line message": elevenLines,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			tm, e := newLiteralDeliveryTmux("claude")
			if err := tm.sendLiteralText(context.Background(), "gc-claude", text); err != nil {
				t.Fatalf("sendLiteralText: %v", err)
			}
			want := []string{"type:" + text}
			if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
				t.Fatalf("input steps = %q\nwant %q", got, want)
			}
		})
	}
}

// AC-3: when tmux rejects a short Claude message's send-keys -l as too long,
// the paste it falls back to is preceded by the lead-in, never bare. The first
// "type:" step is the rejected send-keys, which typed nothing.
func TestClaudePasteLeadInCommandTooLongFallback(t *testing.T) {
	tm, e := newLiteralDeliveryTmux("claude")
	e.fail = map[string][]error{"send-keys": {errors.New("command too long")}}
	text := "short message;\nsecond line"
	if err := tm.sendLiteralText(context.Background(), "gc-claude", text); err != nil {
		t.Fatalf("sendLiteralText: %v", err)
	}
	want := []string{"type:" + text, "load:" + text, "type:" + claudePasteLeadIn, "paste:-p -d"}
	if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
		t.Fatalf("input steps = %q\nwant %q", got, want)
	}
}
