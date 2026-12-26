package tmux

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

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

// AC-4: every family other than claude, and a pane with no identified
// family, gets exactly the input sequence it got before the lead-in existed.
func TestClaudePasteLeadInLeavesOtherFamiliesUnchanged(t *testing.T) {
	multi := "first line of the message\nsecond line of the message"
	oneKB := strings.Repeat("z", 1024)
	fiveKB := longClaudeMessage(5 * 1024)
	pasted := func(text string) []string { return []string{"load:" + text, "paste:-p -d"} }
	cases := []struct {
		name, provider, text string
		tooLong              bool
		want                 []string
	}{
		{name: "codex 200 B multi-line", provider: "codex", text: longClaudeMessage(200), want: pasted(longClaudeMessage(200))},
		{name: "codex short multi-line", provider: "codex", text: multi, want: pasted(multi)},
		{name: "codex 5 KB", provider: "codex", text: fiveKB, want: pasted(fiveKB)},
		{name: "codex 1 KB command too long", provider: "codex", text: oneKB, tooLong: true, want: append([]string{"type:" + oneKB}, pasted(oneKB)...)},
		{name: "opencode 1 KB", provider: "opencode", text: oneKB, want: []string{"type:" + oneKB}},
		{name: "opencode 5 KB", provider: "opencode", text: fiveKB, want: pasted(fiveKB)},
		{name: "gemini 1 KB multi-line", provider: "gemini", text: longClaudeMessage(1024), want: []string{"type:" + longClaudeMessage(1024)}},
		{name: "gemini 5 KB", provider: "gemini", text: fiveKB, want: pasted(fiveKB)},
		{name: "copilot 1 KB", provider: "copilot", text: oneKB, want: []string{"type:" + oneKB}},
		{name: "unidentified 1 KB", text: oneKB, want: []string{"type:" + oneKB}},
		{name: "unidentified 5 KB", text: fiveKB, want: pasted(fiveKB)},
		{name: "unidentified 1 KB command too long", text: oneKB, tooLong: true, want: append([]string{"type:" + oneKB}, pasted(oneKB)...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tm, e := newLiteralDeliveryTmux(tc.provider)
			if tc.tooLong {
				e.fail = map[string][]error{"send-keys": {errors.New("command too long")}}
			}
			if err := tm.sendLiteralText(context.Background(), "gc-other", tc.text); err != nil {
				t.Fatalf("sendLiteralText: %v", err)
			}
			if got := inputSteps(t, e.calls); !slices.Equal(got, tc.want) {
				t.Fatalf("input steps = %q\nwant %q", got, tc.want)
			}
		})
	}

	t.Run("copilot 20 KB startup prompt", func(t *testing.T) {
		tm, e := newLiteralDeliveryTmux("copilot")
		text := longClaudeMessage(20 * 1024)
		if err := tm.sendStartupKeysLiteralWithRetry(context.Background(), "gc-copilot", text, "copilot", time.Second); err != nil {
			t.Fatalf("sendStartupKeysLiteralWithRetry: %v", err)
		}
		var want []string
		for _, chunk := range splitPasteText(text, copilotMaxPasteBytes) {
			want = append(want, pasted(chunk)...)
		}
		if len(want) < 4 {
			t.Fatalf("a %d-byte prompt split into %d steps, want at least two chunks", len(text), len(want))
		}
		if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
			t.Fatalf("input steps = %q\nwant %q", got, want)
		}
	})
}

// AC-5: once the lead-in is typed, a failed paste is a partial delivery that
// the retry loop never replays, even when tmux says "not in a mode".
func TestClaudePasteLeadInPasteFailureIsNotRetried(t *testing.T) {
	text := longClaudeMessage(2048)
	for name, pasteErr := range map[string]error{
		"generic error": errors.New("pane is dead"),
		"not in a mode": errors.New("not in a mode"),
	} {
		t.Run(name, func(t *testing.T) {
			tm, e := newLiteralDeliveryTmux("claude")
			tm.cfg.NudgeRetryInterval = time.Millisecond
			e.fail = map[string][]error{"paste-buffer": {pasteErr}}
			err := tm.sendKeysLiteralWithRetry(context.Background(), "gc-claude", text, time.Second)
			if !errors.Is(err, errPartialPasteDelivery) {
				t.Fatalf("err = %v, want errPartialPasteDelivery", err)
			}
			if !errors.Is(err, pasteErr) {
				t.Fatalf("err = %v, want it to wrap the paste error %v", err, pasteErr)
			}
			if isTransientSendKeysError(err) {
				t.Fatalf("isTransientSendKeysError(%v) = true, want a partial delivery never retried", err)
			}
			want := []string{"load:" + text, "type:" + claudePasteLeadIn, "paste:-p -d", "delete"}
			if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
				t.Fatalf("input steps = %q\nwant %q", got, want)
			}
		})
	}
}

// AC-5 edge: a lead-in tmux refuses with "not in a mode" reached nothing, so
// the retry stages the body again and types the lead-in once more; the
// refused attempt pasted nothing and dropped its staged buffer.
func TestClaudePasteLeadInRefusedLeadInRetriesWholeDelivery(t *testing.T) {
	text := longClaudeMessage(2048)
	tm, e := newLiteralDeliveryTmux("claude")
	tm.cfg.NudgeRetryInterval = time.Millisecond
	e.fail = map[string][]error{"send-keys": {errors.New("not in a mode")}}
	if err := tm.sendKeysLiteralWithRetry(context.Background(), "gc-claude", text, time.Second); err != nil {
		t.Fatalf("sendKeysLiteralWithRetry: %v", err)
	}
	want := []string{
		"load:" + text, "type:" + claudePasteLeadIn, "delete",
		"load:" + text, "type:" + claudePasteLeadIn, "paste:-p -d",
	}
	if got := inputSteps(t, e.calls); !slices.Equal(got, want) {
		t.Fatalf("input steps = %q\nwant %q", got, want)
	}
}

// AC-6: the lead-in is one fixed line, the same bytes for every message and
// session: at most 200 bytes, starting with an ASCII letter, ending in exactly
// one LF, with no other control character.
func TestClaudePasteLeadInIsOneFixedLine(t *testing.T) {
	deliveries := []struct{ provider, target, text string }{
		{"claude", "gc-first", longClaudeMessage(900)},
		{" Claude ", "gc-second-session", strings.Repeat("ü wholly different text ", 80)},
	}
	var leadIns []string
	for _, d := range deliveries {
		tm, e := newLiteralDeliveryTmux(d.provider)
		if err := tm.sendLiteralText(context.Background(), d.target, d.text); err != nil {
			t.Fatalf("sendLiteralText(%s): %v", d.target, err)
		}
		steps := inputSteps(t, e.calls)
		if len(steps) != 3 || !strings.HasPrefix(steps[1], "type:") {
			t.Fatalf("input steps for %s = %q, want load, lead-in, paste", d.target, steps)
		}
		leadIns = append(leadIns, strings.TrimPrefix(steps[1], "type:"))
	}
	if leadIns[0] != leadIns[1] || leadIns[0] != claudePasteLeadIn {
		t.Fatalf("lead-ins %q differ from each other or from claudePasteLeadIn", leadIns)
	}

	leadIn := claudePasteLeadIn
	if len(leadIn) > 200 {
		t.Errorf("lead-in is %d bytes, want at most 200", len(leadIn))
	}
	if c := leadIn[0]; (c < 'A' || c > 'Z') && (c < 'a' || c > 'z') {
		t.Errorf("lead-in starts with %q, want an ASCII letter", c)
	}
	if !strings.HasSuffix(leadIn, "\n") || strings.HasSuffix(leadIn, "\n\n") {
		t.Errorf("lead-in %q must end with exactly one LF", leadIn)
	}
	for i, r := range strings.TrimSuffix(leadIn, "\n") {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r < 0xa0) {
			t.Errorf("lead-in has control character %U at byte %d", r, i)
		}
	}
}

// AC-7: a fenced nudge of a long message to a Claude pane types the lead-in
// and pastes the body each from inside the fence guard, with no bare input
// command, and the pane submits the lead-in followed by the body as one turn.
func TestClaudePasteLeadInFencedNudge(t *testing.T) {
	text := strings.Repeat("fenced body line; with $HOME and #{x} and 'quotes'\n", 30)
	if len(text) <= claudePasteThreshold || len(text) > maxSendKeysLiteralLen {
		t.Fatalf("fixture is %d bytes, want over %d and at most %d", len(text), claudePasteThreshold, maxSendKeysLiteralLen)
	}
	m := claudeModel("")()
	if err := nudgeOp(text, true)(context.Background(), fenceModelProvider(m), testFence); err != nil {
		t.Fatalf("NudgeFenced: %v", err)
	}
	bare, events, buffers := m.snapshot()
	if len(bare) != 0 {
		t.Fatalf("input commands ran outside the fence guard: %q", bare)
	}
	if buffers != 0 {
		t.Fatalf("%d tmux buffers left behind", buffers)
	}
	var texts []string
	for _, ev := range events {
		if s, ok := strings.CutPrefix(ev, "text:"); ok {
			texts = append(texts, s)
		}
	}
	if want := []string{claudePasteLeadIn, text}; !slices.Equal(texts, want) {
		t.Fatalf("text reaching the pane = %q\nwant %q", texts, want)
	}
	submitted, draft := m.inner.(*fakeClaudePane).state()
	if want := []string{claudePasteLeadIn + text}; !slices.Equal(submitted, want) || draft != "" {
		t.Fatalf("pane submitted %q with draft %q, want %q and an empty draft", submitted, draft, want)
	}
}
