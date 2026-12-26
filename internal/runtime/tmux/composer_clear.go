package tmux

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// Clearing Claude Code's input box.
//
// Claude Code 2.1.288 deletes one wrapped row of its input box per Ctrl-U, so
// a single Ctrl-U leaves most of a long draft behind. That matters after an
// interrupt that lands before Claude's first response chunk: Claude puts the
// interrupted prompt back into the input box, and the next message pasted
// after one Ctrl-U is sent glued to what is left of the old one.
//
// Ctrl-U deletes only from the cursor back to the start of the cursor's
// wrapped row, so with the cursor at the start of the draft it deletes nothing.
// Ctrl-K deletes from the cursor to the end of its row (on an empty line it
// joins the next line). Each press here is the pair Ctrl-U Ctrl-K, which
// removes text wherever the cursor is; on Claude Code 2.1.289 it emptied
// single- and multi-line drafts with the cursor at the end, the start and the
// middle, and on an empty input box it does nothing. Moving the cursor first
// is not an option: End and Ctrl-E stop at the end of the current line, and Up
// or Down at the edge of the input box recalls prompt history into it.
//
// These helpers press the pair until the input box reads empty, and fail
// loudly when it will not. They never press Ctrl-C: on an empty input box it
// arms "press Ctrl-C again to exit".

var (
	// inputRedrawPoll is the pause between captures while waiting for the
	// input box to show the effect of a Ctrl-U.
	inputRedrawPoll = 50 * time.Millisecond
	// inputRedrawWait bounds how long one Ctrl-U may take to show.
	inputRedrawWait = 750 * time.Millisecond
	// inputRestorePoll is the pause between captures while waiting for
	// Claude to put an interrupted prompt back into the input box.
	inputRestorePoll = 100 * time.Millisecond
)

const (
	// inputMaxCtrlU caps the presses spent on one draft. Every press that
	// deletes something is progress; this only stops a runaway loop.
	inputMaxCtrlU = 200
	// inputStalledCtrlU is how many presses in a row may leave the input box
	// unchanged before the clear is declared failed. One press can delete
	// only an invisible line break.
	inputStalledCtrlU = 2
)

// claudeInput is the text of Claude Code's live input box, one entry per
// displayed row, with the prompt glyph and continuation indent removed.
type claudeInput struct {
	rows []string
}

func (in claudeInput) empty() bool {
	for _, row := range in.rows {
		if strings.TrimSpace(row) != "" {
			return false
		}
	}
	return true
}

func (in claudeInput) text() string {
	var parts []string
	for _, row := range in.rows {
		if row = strings.TrimSpace(row); row != "" {
			parts = append(parts, row)
		}
	}
	return strings.Join(parts, " ")
}

func (in claudeInput) equal(other claudeInput) bool {
	if len(in.rows) != len(other.rows) {
		return false
	}
	for i := range in.rows {
		if in.rows[i] != other.rows[i] {
			return false
		}
	}
	return true
}

// readClaudeInput finds Claude Code's live input box in a pane capture: the
// last ready-prompt row directly under a full-width rule, the wrapped rows
// below it, and the rule that closes it. Rows of the transcript start with the
// same glyph but are not framed by rules, and neither is the "❯ 1. Yes" cursor
// of a permission menu. Text drawn dim (the "Try ..." placeholder, prompt
// suggestions), a hint drawn in grey and the runtime's red error text must
// already have been removed (see stripInputLines). It reports false when no
// framed input box is on screen.
func readClaudeInput(lines []string) (claudeInput, bool) {
	for i := len(lines) - 1; i >= 1; i-- {
		if !isDialogRule(lines[i-1]) || !matchesPromptPrefix(lines[i], DefaultReadyPromptPrefix) {
			continue
		}
		first, ok := lastComposerRemainder(lines[i:i+1], DefaultReadyPromptPrefix)
		if !ok {
			continue
		}
		rows := []string{strings.TrimSpace(first)}
		for _, line := range lines[i+1:] {
			if isDialogRule(line) {
				return claudeInput{rows: rows}, true
			}
			rows = append(rows, strings.TrimSpace(line))
		}
		return claudeInput{}, false
	}
	return claudeInput{}, false
}

// stripDimText removes the escape sequences from a line captured with
// capture-pane -e, and with them every character drawn with the dim (faint)
// attribute or in the terminal's basic red. Claude Code draws its input
// placeholder ("Try \"write a test for <filepath>\"") and prompt suggestions
// dim; they are not a draft, and Ctrl-U cannot delete them. On an empty input
// box the cursor sits on the placeholder's first character, which is drawn
// reverse video rather than dim ("Press up to edit queued messages" while a
// message waits behind a running turn): a single reverse-video cell followed
// directly by dim text is that cursor and goes with the placeholder. A
// reverse-video run followed by anything else, or longer than one cell, is the
// cursor on or after typed text, or highlighted text, and stays.
//
// Basic red (SGR 31) is the color Bun, the runtime Claude Code ships on, writes
// its own errors in, straight to the terminal: a response whose gzip body will
// not decompress prints "Decompression error: ZlibError" at the cursor, which
// Claude Code parks in its empty input box. Claude Code never drew those cells,
// so no key changes them, and they stay until it next repaints the row
// (ga-c2zv71a2). Claude Code's default themes draw every color, typed text
// included, as 256-color or RGB codes. Its ANSI themes use basic red for
// errors and for some letters of a highlighted keyword, whose other letters
// still read. Other colors stay: Claude Code colors typed text too (a
// highlighted keyword, a slash command).
func stripDimText(line string) string {
	var b strings.Builder
	// cursor holds a reverse-video run until the next visible character
	// shows whether a dim placeholder follows it.
	var cursor strings.Builder
	settle := func(beforeDim bool) {
		if !beforeDim || utf8.RuneCountInString(cursor.String()) != 1 {
			b.WriteString(cursor.String())
		}
		cursor.Reset()
	}
	walkStyled(line, func(char string, attrs sgrAttrs) {
		switch {
		case attrs.dim:
			settle(true)
		case attrs.fg == sgrBasicRed:
			settle(false)
		case attrs.reverse:
			cursor.WriteString(char)
		default:
			settle(false)
			b.WriteString(char)
		}
	})
	settle(false)
	return b.String()
}

// walkStyled calls visit for each character of a line captured with
// capture-pane -e, with the attributes it is drawn in, and skips the escape
// sequences.
func walkStyled(line string, visit func(char string, attrs sgrAttrs)) {
	var attrs sgrAttrs
	for i := 0; i < len(line); {
		if line[i] != 0x1b {
			_, size := utf8.DecodeRuneInString(line[i:])
			visit(line[i:i+size], attrs)
			i += size
			continue
		}
		if i+1 >= len(line) {
			break
		}
		switch line[i+1] {
		case '[': // CSI: parameters, then a final byte in 0x40-0x7e.
			j := i + 2
			for j < len(line) && (line[j] < 0x40 || line[j] > 0x7e) {
				j++
			}
			if j < len(line) && line[j] == 'm' {
				attrs = attrs.apply(line[i+2 : j])
			}
			i = j + 1
		case ']': // OSC (e.g. a hyperlink): ends with BEL or ESC \.
			j := i + 2
			for j < len(line) && line[j] != 0x07 && !strings.HasPrefix(line[j:], "\x1b\\") {
				j++
			}
			if j < len(line) && line[j] == 0x1b {
				j++
			}
			i = j + 1
		default:
			i += 2
		}
	}
}

// sgrBasicRed is the foreground parameter of the terminal's basic red.
const sgrBasicRed = "31"

// sgrAttrs are the SGR attributes walkStyled tracks.
type sgrAttrs struct {
	dim     bool   // SGR 2, cleared by 22
	reverse bool   // SGR 7, cleared by 27
	fg      string // foreground parameters ("31", "38;5;240"), "" for the default
}

// grey reports whether the foreground is a neutral grey: the terminal's
// bright black, or a 256-color or RGB grey that is not close to black or
// white, which a theme may use for plain text.
func (a sgrAttrs) grey() bool {
	const darkest, lightest = 48, 208
	if a.fg == "90" {
		return true
	}
	if n, ok := strings.CutPrefix(a.fg, "38;5;"); ok {
		// Colors 232-255 are a ramp of greys from level 8 in steps of 10.
		color, err := strconv.Atoi(n)
		level := 8 + 10*(color-232)
		return err == nil && color <= 255 && level >= darkest && level <= lightest
	}
	if rgb, ok := strings.CutPrefix(a.fg, "38;2;"); ok {
		c := strings.Split(rgb, ";")
		if len(c) != 3 || c[0] != c[1] || c[1] != c[2] {
			return false
		}
		level, err := strconv.Atoi(c[0])
		return err == nil && level >= darkest && level <= lightest
	}
	return false
}

// apply returns a after the SGR parameters params; an empty list resets.
func (a sgrAttrs) apply(params string) sgrAttrs {
	if params == "" {
		return sgrAttrs{}
	}
	parts := strings.Split(params, ";")
	for k := 0; k < len(parts); k++ {
		switch parts[k] {
		case "", "0":
			a = sgrAttrs{}
		case "2":
			a.dim = true
		case "22":
			a.dim = false
		case "7":
			a.reverse = true
		case "27":
			a.reverse = false
		case "39":
			a.fg = ""
		case "30", sgrBasicRed, "32", "33", "34", "35", "36", "37",
			"90", "91", "92", "93", "94", "95", "96", "97":
			a.fg = parts[k]
		case "38", "48", "58": // extended color: 5;n or 2;r;g;b
			start := k
			if k+1 < len(parts) {
				switch parts[k+1] {
				case "5":
					k += 2
				case "2":
					k += 4
				}
			}
			if parts[start] == "38" {
				a.fg = strings.Join(parts[start:min(k+1, len(parts))], ";")
			}
		}
	}
	return a
}

// readInput captures target and reads its input box.
func (t *Tmux) readInput(target string) (claudeInput, bool, error) {
	lines, err := t.captureInputLines(target)
	if err != nil {
		return claudeInput{}, false, err
	}
	in, ok := readClaudeInput(lines)
	return in, ok, nil
}

// captureInputLines captures the last promptObservationLines rows of target
// for callers that read the input box. It differs from CapturePaneLines in
// three ways: -e keeps the escape sequences, so dim, red and grey text can be
// told apart; -J joins a row tmux wrapped with the row it continues on, so a
// long draft reads as one line rather than one per pane row; and
// stripInputLines then removes the escape sequences along with the dim and red
// text and a grey hint in the input box.
func (t *Tmux) captureInputLines(target string) ([]string, error) {
	out, err := t.run("capture-pane", "-p", "-e", "-J", "-t", paneTarget(target), "-S", fmt.Sprintf("-%d", promptObservationLines))
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return stripInputLines(strings.Split(out, "\n")), nil
}

// stripInputLines applies stripDimText to every line of a capture-pane -e
// capture, and empties Claude Code's input box when all it shows is a hint
// drawn in grey (isGreyHintRow). Claude Code cuts a hint to one row, so an
// input box of several rows holds a draft. Grey text anywhere else on the
// screen stays.
func stripInputLines(raw []string) []string {
	lines := make([]string, len(raw))
	for i, line := range raw {
		lines[i] = stripDimText(line)
	}
	for i := 1; i+1 < len(lines); i++ {
		if isDialogRule(lines[i-1]) && isDialogRule(lines[i+1]) &&
			matchesPromptPrefix(lines[i], DefaultReadyPromptPrefix) && isGreyHintRow(raw[i]) {
			lines[i] = strings.TrimSpace(DefaultReadyPromptPrefix)
		}
	}
	return lines
}

// isGreyHintRow reports whether a prompt row captured with escapes shows one of
// Claude Code's hints rather than typed text: everything after the prompt
// glyph is drawn in one and the same grey. Claude Code 2.1.353 draws its
// placeholder, its prompt suggestions and "Press up to edit queued messages"
// that way in its light themes, and dim (see stripDimText) in its dark ones.
// The glyph is no guide: it is grey too while a turn runs, with a hint or a
// draft behind it, and has the default color when idle. Typed text has the
// default color, and a slash command or highlighted keyword a color that is
// not grey, so a row with any other visible character is a draft. The one
// exception is a reverse-video first character, the cursor on the hint.
func isGreyHintRow(raw string) bool {
	glyph := strings.TrimSpace(DefaultReadyPromptPrefix)
	afterGlyph, draft := false, false
	visible := 0
	hint := ""
	walkStyled(raw, func(char string, attrs sgrAttrs) {
		switch {
		case !afterGlyph:
			afterGlyph = char == glyph
			return
		case strings.TrimSpace(char) == "": // NBSP included
			return
		}
		visible++
		switch {
		case visible == 1 && attrs.reverse:
		case !attrs.grey() || (hint != "" && attrs.fg != hint):
			draft = true
		default:
			hint = attrs.fg
		}
	})
	return hint != "" && !draft
}

// inputClearKeys is one clearing press: Ctrl-U then Ctrl-K, sent in one
// send-keys (see the comment at the top of this file).
var inputClearKeys = []string{"C-u", "C-k"}

// emptyClaudeInput presses Ctrl-U Ctrl-K until the input box reads empty,
// starting from in. After each press it waits for the input box to redraw. It
// fails when the input box stops changing while it still holds text, when it
// can no longer be read, when press fails, or after inputMaxCtrlU presses.
func emptyClaudeInput(in claudeInput, read func() (claudeInput, bool, error), press func() error, sleep func(time.Duration)) error {
	stalled := 0
	for presses := 0; !in.empty(); presses++ {
		if presses >= inputMaxCtrlU || stalled >= inputStalledCtrlU {
			return fmt.Errorf("input box still holds %q after %d Ctrl-U Ctrl-K", firstNRunes(in.text(), 80), presses)
		}
		if err := press(); err != nil {
			return fmt.Errorf("clearing input box: %w", err)
		}
		before := in
		changed := false
		for waited := time.Duration(0); waited < inputRedrawWait; waited += inputRedrawPoll {
			sleep(inputRedrawPoll)
			next, ok, err := read()
			if err != nil {
				return fmt.Errorf("reading input box while clearing it: %w", err)
			}
			if !ok {
				return fmt.Errorf("input box disappeared while clearing %q", firstNRunes(before.text(), 80))
			}
			in = next
			if !in.equal(before) {
				changed = true
				break
			}
		}
		if changed {
			stalled = 0
		} else {
			stalled++
		}
	}
	return nil
}

// isClaudeTarget reports whether target runs Claude Code.
func (t *Tmux) isClaudeTarget(target string) bool {
	if provider := t.providerEnv(target); provider != "" {
		return sessionlog.ProviderFamily(provider) == "claude"
	}
	return t.targetLooksLikeProvider(target, "claude")
}

// clearInputBeforePaste empties the input box of session's pane target before
// a nudge pastes into it. The caller holds the nudge lock and has checked that
// no client is attached. look runs before every key the clear sends, and its
// error stops the clear: a permission prompt or question dialog that opened
// since the caller's last look owns the pane's input, and the clear's keys
// would reach it instead of the input box (#8150). For Claude it clears the
// whole draft and verifies it, checking before every key that no client has
// attached since: a human who attaches mid-clear stops it with an error
// wrapping runtime.ErrInputClearSkipped, and the nudge must not paste onto
// what is left of the draft (#5192). When the input box cannot be read, and
// for other providers, it sends the single Ctrl-U it always has.
func (t *Tmux) clearInputBeforePaste(ctx context.Context, session, target string, look func() error) error {
	if t.isClaudeTarget(target) {
		in, ok, err := t.readInput(target)
		if err == nil && ok {
			return t.emptyInput(ctx, target, in, func() error {
				if err := t.noClientAttached(session); err != nil {
					return err
				}
				return look()
			})
		}
	}
	if err := look(); err != nil {
		return err
	}
	if _, err := t.runCtx(ctx, "send-keys", "-t", paneTarget(target), "C-u"); err != nil {
		return err
	}
	time.Sleep(50 * time.Millisecond)
	return nil
}

// clearHeldDraft empties target's composer of the message a nudge typed
// before a running turn held its interrupting submit back for the whole
// confirm window (see nudgeSession). The draft is gc's own, so it is cleared
// with a client attached too. Codex's Ctrl-U deletes one line of a draft at a
// time (the cursor's line, or the line break before an empty one), so it
// presses Ctrl-U until the composer reads empty (see emptyComposer). mayType
// runs before every press and stops the clear with its error.
func (t *Tmux) clearHeldDraft(ctx context.Context, target string, mayType func() error) error {
	read := func() ([]string, error) { return t.captureInputLines(target) }
	press := func() error {
		if err := mayType(); err != nil {
			return err
		}
		_, err := t.runCtx(ctx, "send-keys", "-t", paneTarget(target), "C-u")
		return err
	}
	return emptyComposer(read, press, time.Sleep)
}

// emptyComposer presses Ctrl-U until the live composer in read's capture
// reads empty (paneShowsDrainedComposer). After each press it waits for the
// composer to redraw. It fails when no composer is on screen, when two
// presses in a row leave the composer unchanged while it still holds text,
// when the pane can no longer be read, when press fails, or after
// inputMaxCtrlU presses.
func emptyComposer(read func() ([]string, error), press func() error, sleep func(time.Duration)) error {
	lines, err := read()
	if err != nil {
		return fmt.Errorf("reading the composer: %w", err)
	}
	stalled := 0
	for presses := 0; !paneShowsDrainedComposer(lines); presses++ {
		before, ok := liveComposerRows(lines)
		if !ok {
			return errors.New("no composer on screen to clear")
		}
		if presses >= inputMaxCtrlU || stalled >= inputStalledCtrlU {
			return fmt.Errorf("composer still holds %q after %d Ctrl-U", firstNRunes(strings.Join(before, " "), 80), presses)
		}
		if err := press(); err != nil {
			return fmt.Errorf("clearing the composer: %w", err)
		}
		changed := false
		for waited := time.Duration(0); waited < inputRedrawWait; waited += inputRedrawPoll {
			sleep(inputRedrawPoll)
			if lines, err = read(); err != nil {
				return fmt.Errorf("reading the composer while clearing it: %w", err)
			}
			if after, _ := liveComposerRows(lines); !slices.Equal(after, before) {
				changed = true
				break
			}
		}
		if changed {
			stalled = 0
		} else {
			stalled++
		}
	}
	return nil
}

// liveComposerRows returns lines from the live composer, the last row that
// starts with a known family's composer prompt (stagedDraftMarkers), to the
// end, and whether there is one. Rows above it are the transcript and the
// turn's status, which redraw on their own while a turn runs.
func liveComposerRows(lines []string) ([]string, bool) {
	live := -1
	for i, line := range lines {
		for _, marker := range stagedDraftMarkers {
			if matchesPromptPrefix(line, marker.promptPrefix) {
				live = i
			}
		}
	}
	if live < 0 {
		return nil, false
	}
	return lines[live:], true
}

// emptyInput clears in from target's input box. mayType, when set, runs
// before every press and stops the clear with its error.
func (t *Tmux) emptyInput(ctx context.Context, target string, in claudeInput, mayType func() error) error {
	read := func() (claudeInput, bool, error) { return t.readInput(target) }
	press := func() error {
		if mayType != nil {
			if err := mayType(); err != nil {
				return err
			}
		}
		args := append([]string{"send-keys", "-t", paneTarget(target)}, inputClearKeys...)
		_, err := t.runCtx(ctx, args...)
		return err
	}
	return emptyClaudeInput(in, read, press, time.Sleep)
}

// noClientAttached returns an error wrapping runtime.ErrInputClearSkipped when
// a client is attached to session, or when the probe cannot tell: a human may
// be typing in the input box (#5192).
func (t *Tmux) noClientAttached(session string) error {
	attached, err := t.SessionAttachedWithError(session)
	if err != nil {
		return fmt.Errorf("%w (attachment probe failed: %w)", runtime.ErrInputClearSkipped, err)
	}
	if attached {
		return fmt.Errorf("%w: a client is attached to session %q", runtime.ErrInputClearSkipped, session)
	}
	return nil
}

// ClearInput implements [runtime.InputClearProvider] for Claude Code panes. It
// watches the input box for up to restoreWindow; as soon as it holds text it
// is cleared and verified empty. An input box that stays empty, or cannot be
// read, gets no keys. When a client is attached, or the attachment probe
// cannot tell, it sends no keys and returns an error wrapping
// runtime.ErrInputClearSkipped; it checks before every key it sends. Other
// providers return runtime.ErrInteractionUnsupported.
func (t *Tmux) ClearInput(ctx context.Context, session string, restoreWindow time.Duration) error {
	if !acquireNudgeLock(session, t.cfg.NudgeLockTimeout) {
		return fmt.Errorf("nudge lock timeout for session %q: previous nudge may be hung", session)
	}
	defer releaseNudgeLock(session)

	target, err := t.agentInputTarget(session)
	if err != nil {
		return err
	}
	if !t.isClaudeTarget(target) {
		return runtime.ErrInteractionUnsupported
	}
	// A detached pane may not have redrawn since the interrupt.
	t.WakePaneIfDetached(session, target)

	mayType := func() error { return t.noClientAttached(session) }
	deadline := time.Now().Add(restoreWindow)
	for {
		if err := mayType(); err != nil {
			return err
		}
		in, ok, err := t.readInput(target)
		if err != nil {
			return fmt.Errorf("reading input box: %w", err)
		}
		if ok && !in.empty() {
			return t.emptyInput(ctx, target, in, mayType)
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return nil
		}
		if err := sleepWithContext(ctx, min(remaining, inputRestorePoll)); err != nil {
			return err
		}
	}
}
