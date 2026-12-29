package tmux

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/runtime"
)

// Compile-time checks that both Tmux and Provider implement InteractionProvider.
var (
	_ runtime.InteractionProvider = (*Tmux)(nil)
	_ runtime.InteractionProvider = (*Provider)(nil)
)

// Pending delegates to the underlying Tmux instance. With the
// program-status switch at shadow, a pending read is recorded beside the
// program's own record read fresh with the parsers' capture
// (pendingWithRecord, shadowPending); the answer is the parsers' alone.
func (p *Provider) Pending(name string) (*runtime.PendingInteraction, error) {
	if !p.tm.shadowing() {
		return p.tm.Pending(name)
	}
	pending, reading, ok, err := p.pendingWithRecord(name)
	if err == nil && ok {
		p.shadowPending(name, pending, reading)
	}
	return pending, err
}

// shadowPending records a pending read (pending): the parsers' verdict beside
// the record's fresh pending verdict (runtime.ProgramFreshPendingVerdict) on
// r, the record read fresh with the parsers' capture, the reading a
// kind-only pending interaction would come from. The reading is taken before
// Pending returns, so an answer its caller gives the dialog cannot reach it.
// It records on change only (the sink filters).
func (p *Provider) shadowPending(name string, pending *runtime.PendingInteraction, r runtime.ProgramPendingReading) {
	if r.Status.Mode != runtime.ProgramStatusShadow {
		return
	}
	now := time.Now()
	scrape := runtime.ProgramVerdictNone
	if pending != nil {
		scrape = runtime.ProgramVerdictPending
	}
	p.tm.shadowGo(func() {
		p.tm.shadowEmit(name, runtime.ProgramPointPending, scrape, runtime.ProgramFreshPendingVerdict(r, time.Time{}, now), r.Status, now, 0, false)
	})
}

// Respond delegates to the underlying Tmux instance.
func (p *Provider) Respond(name string, response runtime.InteractionResponse) error {
	return p.tm.Respond(name, response)
}

var _ runtime.FencedInteractionProvider = (*Provider)(nil)

// ResponseFencing reports that tmux fences answers atomically, as it fences
// input (InputFencing): the answer's keys run inside the pane guard.
func (p *Provider) ResponseFencing(name string) runtime.InputFencing {
	return p.InputFencing(name)
}

// RespondFenced answers as Respond does, with every key it sends (a
// copy-mode exit, the answer) conditional on the agent pane's fence naming
// fence's incarnation (DES-O1 §6.2). The captures before and after are
// reads, not input, so a respawn between them sends nothing.
func (p *Provider) RespondFenced(ctx context.Context, name string, fence runtime.InputFence, response runtime.InteractionResponse) error {
	return p.fenced(ctx, name, fence, false, func(ctx context.Context) error {
		return p.tm.respond(ctx, name, response)
	})
}

// ---------------------------------------------------------------------------
// Pane-based approval detection
// ---------------------------------------------------------------------------
//
// Claude Code asks for tool permission with a dialog at the bottom of the pane.
// As of Claude Code 2.1.284 it looks like this (80 columns, default mode):
//
//	────────────────────────────────────────────────────────────────
//	 Bash command
//
//	   date > bash-ran.txt
//	   Run date command and write output to bash-ran.txt
//
//	 Do you want to proceed?
//	 ❯ 1. Yes
//	   2. Yes, and always allow access to /private/tmp/demo from
//	      this project
//	   3. No
//
//	 Esc to cancel · Tab to amend
//
// The layout drifts between releases: the tool line above the dialog blinks
// between "⏺" and a space (or is prose such as "Running date command…"), the
// "This command requires approval" line appears only in some permission
// modes, labels wrap at the pane width, and the menu can have three or four
// options. 2.1.340 reworded the footer ("tab to amend · esc to cancel", see
// footerHints) and draws "↑ 9 more lines" above it when the dialog is taller
// than the pane. Detection therefore keys on the parts that carry meaning — a
// "Do you want to …?" question followed by a numbered menu with the ❯
// cursor, live at the bottom of the pane — and answers are chosen by option
// label, never by position. See testdata/claude-approval for real captures.

var (
	// approvalQuestionRe matches the question directly above the menu:
	// "Do you want to proceed?", "Do you want to make this edit to x?",
	// "Do you want to create x?", and the older "Approve edits?".
	approvalQuestionRe = regexp.MustCompile(`^(Do you want to .+\?|Approve edits\?)$`)

	// approvalOptionRe matches one numbered menu entry. The highlighted
	// entry carries the cursor glyph: " ❯ 1. Yes", "   2. No".
	approvalOptionRe = regexp.MustCompile(`^([❯›>]\s*)?(\d+)\.\s+(\S.*)$`)

	// toolHeaderRe matches the older tool call header "● ToolName(args)" or
	// "● ToolName" (⏺ in newer builds). The greedy match to the last ")"
	// handles nested parens in args. The header starts its row: a dialog
	// indents everything it shows, so a command, diff or file content that
	// contains such text cannot pose as the header.
	toolHeaderRe = regexp.MustCompile(`^[●⏺] (\w+)(?:\((.+)\))?`)

	// dialogClippedRe matches the row Claude Code draws above a dialog's
	// footer when the dialog is taller than the pane ("↑ 9 more lines"). The
	// rows it counts are not on screen. When options are among them it goes
	// on ("· +2 more options · Option 3 selected"), which a narrow pane cuts
	// short.
	dialogClippedRe = regexp.MustCompile(`^[↑↓] \d+ more lines?(?:\s*[·…].*)?$`)
)

// dialogFooterMaxRows bounds how many rows a narrow pane wraps a dialog's
// footer onto.
const dialogFooterMaxRows = 5

// footerHints returns the key hints of a Claude Code dialog's footer,
// lower-cased ("tab to amend", "esc to cancel"), or nil when text is no such
// footer: hints joined by " · ", one of them "esc to cancel". Releases
// reorder, recase and reword the hints, a dialog changes them with its focus,
// and a narrow pane drops the others, so only that one identifies a footer.
// Each names a key and what it does, but for the plan file a plan approval
// names.
func footerHints(text string) []string {
	hints := strings.Split(strings.ToLower(strings.TrimSpace(text)), " · ")
	if !slices.Contains(hints, "esc to cancel") {
		return nil
	}
	for _, hint := range hints {
		if !strings.Contains(hint, " to ") && !strings.HasSuffix(hint, ".md") {
			return nil
		}
	}
	return hints
}

// paneFooter returns the index in block, which ends in a non-blank row, of the
// row the dialog footer at its bottom starts on, and the footer's hints, or -1
// and nil. A narrow pane wraps a footer onto adjacent rows, between hints and
// between words, so the rows are read joined: the fewest of them that make a
// whole footer, one with no "·" separator leading on to the row above. A blank
// row ends it, and so does the "↑ 9 more lines" row. A lone "esc to cancel"
// counts only indented, as a dialog draws it.
func paneFooter(block []string) (int, []string) {
	top := len(block)
	for top > 0 && len(block)-top < dialogFooterMaxRows {
		row := strings.TrimSpace(block[top-1])
		if row == "" || dialogClippedRe.MatchString(row) {
			break
		}
		top--
	}
	for start := len(block) - 1; start >= top; start-- {
		if start > top && (strings.HasPrefix(strings.TrimSpace(block[start]), "·") || strings.HasSuffix(strings.TrimSpace(block[start-1]), "·")) {
			continue
		}
		hints := footerHints(joinTrimmedRows(block[start:]))
		if len(hints) > 1 || len(hints) == 1 && strings.HasPrefix(block[start], " ") {
			return start, hints
		}
	}
	return -1, nil
}

// namesAnswerKey reports whether hint names the key that picks or confirms an
// answer, Enter or Space. The footers of other dialogs do; a permission
// prompt's does not.
func namesAnswerKey(hint string) bool {
	return strings.HasPrefix(hint, "enter to ") || strings.HasPrefix(hint, "space to ")
}

// isApprovalFooter reports whether row is a permission prompt's footer on its
// own, unwrapped.
func isApprovalFooter(row string) bool {
	if strings.HasPrefix(strings.ToLower(row), "esc to cancel") {
		return true
	}
	hints := footerHints(row)
	return hints != nil && !slices.ContainsFunc(hints, namesAnswerKey)
}

// nonApprovalQuestions are dialogs that share the question-and-menu layout
// but are not tool approvals (they are handled by startup dialog dismissal).
var nonApprovalQuestions = map[string]bool{
	"Do you want to use this API key?": true,
}

// approvalDialogTools maps a permission dialog heading to the tool it gates.
// Unknown headings are reported verbatim.
var approvalDialogTools = map[string]string{
	"Bash command": "Bash",
	"Edit file":    "Edit",
	"Create file":  "Write",
}

// parsedApproval holds the parsed approval prompt from a tmux pane capture.
type parsedApproval struct {
	ToolName string
	Input    string
	Question string
	Options  []approvalOption
	// Command and Description are set for Bash prompts: the command with its
	// newlines kept and pane wraps rejoined (boxedBashSubject says where that
	// falls short) and Claude's one-line description of it. A Codex command
	// keeps the rows Codex drew it on (codexRequestText).
	Command     string
	Description string
	// Fingerprint, when set, stands in for Input in the request ID: a Codex
	// overlay's text above its menu, from its title when gc reads one, with
	// its line breaks kept and the rows Codex wrapped to the pane width
	// rejoined (codexUnwrapRows), so the ID covers what Input leaves out.
	Fingerprint string
	// Unreadable, when set, says why the prompt's request cannot be read
	// reliably from the pane; the prompt is answered only with deny.
	Unreadable string
	// Codex reports a Codex overlay, which is read again from a capture that
	// comes with the pane's geometry (approvalInPane).
	Codex bool
}

// paneCapture is a capture of a pane's screen and recent history, with the
// pane's geometry when it was taken.
type paneCapture struct {
	text string
	// width is the pane's width in columns, or 0 when unknown.
	width int
	// fromTop reports whether the capture starts at the top of the pane's
	// history, so nothing above its first row is left to see.
	fromTop bool
}

// errPaneGeometry reports that tmux did not print a pane's width and history
// size, so its capture cannot be read against them.
var errPaneGeometry = errors.New("unreadable pane geometry")

// approvalOption is one numbered entry of the prompt's menu. Wrapped labels
// are rejoined with single spaces.
type approvalOption struct {
	Number int
	Label  string
}

// parseApprovalPrompt parses pane text captured with no geometry; see
// parseApprovalCapture.
func parseApprovalPrompt(paneText string) *parsedApproval {
	return parseApprovalCapture(paneCapture{text: paneText})
}

// parseApprovalCapture parses a pane capture for a live Claude Code approval
// prompt or Codex approval overlay (see parseCodexApprovalOverlay). It returns
// nil unless the pane ends with an approval question followed only by a
// well-formed numbered menu (and the optional footer, see isApprovalFooter): a
// menu that has scrolled above the composer is history, and conversational text
// is not a prompt.
func parseApprovalCapture(c paneCapture) *parsedApproval {
	lines := strings.Split(strings.ReplaceAll(c.text, "\r", ""), "\n")
	if approval := parseCodexApprovalOverlay(lines, c.width, c.fromTop); approval != nil {
		return approval
	}

	clipped := false
	end := len(trimTrailingBlankRows(lines))
	if start, hints := paneFooter(lines[:end]); start >= 0 && !slices.ContainsFunc(hints, namesAnswerKey) {
		end = start
	}
	for ; end > 0; end-- {
		trimmed := strings.TrimSpace(lines[end-1])
		if dialogClippedRe.MatchString(trimmed) {
			clipped = true
		} else if trimmed != "" && !isApprovalFooter(trimmed) {
			break
		}
	}

	question, menu := -1, -1
	var questionText string
	width := paneWidth(lines[:end])
	for i := end - 1; i >= 0; i-- {
		if text, next, ok := approvalQuestionAt(lines[:end], i, width); ok {
			question, menu, questionText = i, next, text
			break
		}
	}
	if question < 0 {
		return nil
	}
	if nonApprovalQuestions[questionText] {
		return nil
	}
	options, ok := parseApprovalMenu(lines[menu:end])
	if !ok {
		return nil
	}

	approval := &parsedApproval{Question: questionText, Options: options}
	if clipped {
		describeClippedApproval(approval, lines[:question])
	} else {
		describeApprovalTool(approval, lines[:question])
	}
	return approval
}

// describeClippedApproval fills in a prompt whose top rows do not fit the
// pane. The heading and the start of the request are among them, so the
// question stands in for both and the prompt is only denied. The request rows
// still in view tell one such prompt from the next. They end at the ╌ rule
// that closes the request: below it an unattended session counts down to
// blocking the prompt, which must not change its ID.
func describeClippedApproval(approval *parsedApproval, before []string) {
	approval.Input = approval.Question
	approval.Unreadable = "the pane is too short to show the whole request; enlarge it to read it"
	end := len(before)
	for i := end - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(before[i]), "╌") {
			end = i
			break
		}
	}
	approval.Fingerprint = strings.Join(before[:end], "\n")
}

// approvalQuestionMaxRows bounds how many pane rows one question may span.
const approvalQuestionMaxRows = 4

// approvalQuestionAt reads a permission question that starts at lines[i]. A
// long question ("Do you want to make this edit to <long file name>?") is
// hard-wrapped at the pane width, mid-word if need be, so it continues on the
// rows below until the first menu option. It returns the rejoined question,
// the index of the row after it, and whether lines[i] starts a question.
func approvalQuestionAt(lines []string, i, width int) (string, int, bool) {
	first := strings.TrimSpace(lines[i])
	// The space lets a pane wrap the question right after "to".
	if !strings.HasPrefix(first+" ", "Do you want to ") && first != "Approve edits?" {
		return "", 0, false
	}
	// Continuation rows share the first row's indent; a space the wrap put at
	// the start of a row is part of the question.
	indent := lines[i][:len(lines[i])-len(strings.TrimLeft(lines[i], " "))]
	text := first
	prevRow := strings.TrimRight(lines[i], " ")
	next := i + 1
	for ; next < len(lines) && next-i < approvalQuestionMaxRows; next++ {
		if approvalQuestionRe.MatchString(text) {
			break
		}
		raw := strings.TrimRight(lines[next], " ")
		row := strings.TrimPrefix(raw, indent)
		if strings.TrimSpace(row) == "" || approvalOptionRe.MatchString(strings.TrimSpace(row)) {
			break
		}
		text = joinWrappedRow(text, prevRow, row, width)
		prevRow = raw
	}
	if !approvalQuestionRe.MatchString(text) {
		return "", 0, false
	}
	return text, next, true
}

// joinWrappedRow appends row, the next row of hard-wrapped text without its
// indent. A previous row that fills the pane (all but its last column) was
// cut exactly there, so row continues it as it is, a leading space included.
// A shorter one lost the space it was cut at (capture drops trailing spaces),
// so one space goes back between them.
func joinWrappedRow(text, prevRow, row string, width int) string {
	if width > 0 && utf8.RuneCountInString(prevRow) >= width-1 {
		return text + row
	}
	return text + " " + strings.TrimLeft(row, " ")
}

// paneWidth returns the pane width as the length of the widest full-width
// rule (a row of ─ or ╌) in lines, or 0 when there is none. Claude Code draws
// those rules across the whole pane.
func paneWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " ")
		if trimmed == "" || strings.Trim(trimmed, "─╌") != "" {
			continue
		}
		width = max(width, utf8.RuneCountInString(trimmed))
	}
	return width
}

// parseApprovalMenu parses the lines between the question and the end of the
// prompt. Every non-blank line must be a numbered option or the wrapped
// continuation of one; exactly one option must carry the cursor.
func parseApprovalMenu(lines []string) ([]approvalOption, bool) {
	var options []approvalOption
	seen := make(map[int]bool)
	cursors := 0
	labelColumn := 0
	for _, raw := range lines {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if m := approvalOptionRe.FindStringSubmatch(trimmed); m != nil {
			number, err := strconv.Atoi(m[2])
			if err != nil || seen[number] {
				return nil, false
			}
			seen[number] = true
			if m[1] != "" {
				cursors++
			}
			label := strings.TrimSpace(m[3])
			labelAt := strings.Index(raw, label)
			if labelAt < 0 {
				return nil, false
			}
			options = append(options, approvalOption{Number: number, Label: label})
			labelColumn = utf8.RuneCountInString(raw[:labelAt])
			continue
		}
		// A wrapped label continues at (or right of) the label's column.
		if len(options) == 0 || leadingSpaces(raw) < labelColumn {
			return nil, false
		}
		options[len(options)-1].Label += " " + trimmed
	}
	if len(options) < 2 || cursors != 1 {
		return nil, false
	}
	return options, true
}

func leadingSpaces(s string) int {
	return len(s) - len(strings.TrimLeft(s, " "))
}

// describeApprovalTool fills in the tool name and input shown above the
// question. The current layout opens the dialog with a horizontal rule and a
// heading ("Bash command", "Edit file", "Create file"); the older layout is
// identified by the nearest "● Tool(args)" header. Whichever is closer to
// the question belongs to this prompt. When neither is present the question
// itself stands in, so the prompt is still reported and still blocks input.
func describeApprovalTool(approval *parsedApproval, before []string) {
	rule := -1
	for i := len(before) - 1; i >= 0; i-- {
		if isDialogRule(before[i]) {
			rule = i
			break
		}
	}
	header := -1
	var headerMatch []string
	for i := len(before) - 1; i >= 0; i-- {
		if m := toolHeaderRe.FindStringSubmatch(before[i]); m != nil {
			header, headerMatch = i, m
			break
		}
	}

	if rule >= 0 && rule > header {
		body := before[rule+1:]
		for i, line := range body {
			title := strings.TrimSpace(line)
			if title == "" {
				continue
			}
			approval.ToolName = title
			if tool, ok := approvalDialogTools[title]; ok {
				approval.ToolName = tool
			}
			if approval.ToolName == "Bash" {
				if command, description, ok := boxedBashSubject(body[i+1:]); ok {
					approval.Command, approval.Description = command, description
					approval.Input = truncateApprovalInput(strings.TrimSuffix(command+"\n"+description, "\n"))
					return
				}
			}
			approval.Input = dialogSubject(body[i+1:], approval.ToolName)
			if approval.ToolName == "Bash" && approval.Input != "" {
				// The older layout: the command's line first, its description after.
				first, rest, _ := strings.Cut(approval.Input, "\n")
				approval.Command = first
				approval.Description = strings.Join(strings.Fields(rest), " ")
			}
			return
		}
	}
	if header >= 0 {
		approval.ToolName = headerMatch[1]
		if len(headerMatch) >= 3 && headerMatch[2] != "" {
			approval.Input = headerMatch[2]
		} else {
			approval.Input = extractToolInput(strings.Join(before, "\n"), approval.ToolName)
		}
		return
	}
	approval.Input = approval.Question
}

// isDialogRule reports whether line is the full-width rule that opens a
// dialog.
func isDialogRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	return utf8.RuneCountInString(trimmed) >= 10 && strings.Trim(trimmed, "─") == ""
}

// dialogSubject extracts what the dialog asks about from the lines between
// its heading and the question. Older Bash dialogs show the command (and
// Claude's description of it) as an indented block, command first; file
// dialogs show the file path on the first line, above the ╌ diff separator.
// The boxed Bash layout of Claude Code 2.1.287+ is read by boxedBashSubject.
func dialogSubject(lines []string, _ string) string {
	var header []string
	for _, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "╌") {
			break
		}
		header = append(header, line)
	}

	var block []string
	for _, line := range header {
		if strings.TrimSpace(line) == "" || leadingSpaces(line) < 3 {
			if len(block) > 0 {
				break
			}
			continue
		}
		block = append(block, strings.TrimSpace(line))
	}
	if len(block) == 0 {
		for _, line := range header {
			if trimmed := strings.TrimSpace(line); trimmed != "" {
				block = append(block, trimmed)
				break
			}
		}
	}
	return truncateApprovalInput(strings.Join(block, "\n"))
}

// boxedBashSubject reads the Bash layout of Claude Code 2.1.287+: Claude's
// description, then the command between two ╌ separator lines. It returns the
// command and the description, and false when the lines hold no such box.
//
// From 2.1.288, every line of a box that spans several lines starts with
// "│ ", whether the line ends at a real newline or where the pane wrapped it,
// and the description gets the same marker when it wraps. A marked line is
// taken as a wrap when the next line's first word would not have fit after
// it; then the two are rejoined with a space. Otherwise the newline is taken
// as real and kept. That guess depends on the pane's width where the layout is
// ambiguous: a word longer than a row is broken by the pane and rejoined with
// a space where it broke, and a real newline followed by a word that would
// not have fit is taken for a wrap too. There the command, and the request id
// hashed from it, change with the pane's width. Leading indentation is not
// kept.
func boxedBashSubject(lines []string) (string, string, bool) {
	isSep := func(line string) bool { return strings.HasPrefix(strings.TrimSpace(line), "╌") }
	open := -1
	for i, line := range lines {
		if isSep(line) {
			open = i
			break
		}
	}
	if open < 0 {
		return "", "", false
	}
	// The separator spans the pane; marked content wraps 4 columns short of it
	// (measured on 2.1.288 captures at 80 and 100 columns).
	width := utf8.RuneCountInString(strings.TrimRight(lines[open], " ")) - 4
	var box []string
	closed := false
	for _, line := range lines[open+1:] {
		if isSep(line) {
			closed = true
			break
		}
		box = append(box, line)
	}
	command := unwrapMarkedLines(box, width)
	if !closed || len(command) == 0 {
		return "", "", false
	}
	description := unwrapMarkedLines(lines[:open], width)
	return strings.Join(command, "\n"), strings.Join(description, " "), true
}

// unwrapMarkedLines returns the non-blank lines, trimmed and with their "│ "
// markers removed, and pane wraps rejoined (see boxedBashSubject). Unmarked
// lines are kept as they are, trimmed. Whether a row continues a wrap is
// decided by the row above it alone, not by the whole line rejoined so far.
func unwrapMarkedLines(lines []string, width int) []string {
	var out []string
	prevMarked := false
	prevRow := 0 // the length of the row above, in runes
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			prevMarked = false
			continue
		}
		marked := strings.HasPrefix(trimmed, "│")
		content := trimmed
		if marked {
			content = strings.TrimSpace(strings.TrimPrefix(trimmed, "│"))
		}
		row := utf8.RuneCountInString(content)
		if marked && prevMarked && len(out) > 0 {
			firstWord := content
			if i := strings.IndexByte(content, ' '); i >= 0 {
				firstWord = content[:i]
			}
			if prevRow+1+utf8.RuneCountInString(firstWord) > width {
				out[len(out)-1] += " " + content
				prevRow = row
				continue
			}
		}
		out = append(out, content)
		prevMarked, prevRow = marked, row
	}
	return out
}

func truncateApprovalInput(s string) string {
	if len(s) > 500 {
		return s[:500] + "…"
	}
	return s
}

// approvalOptionKey returns the keystroke that selects the menu option for
// action, chosen by label: "approve" is the option labeled "Yes" (Codex: "Yes,
// proceed", "Yes, just this once" or "Yes, grant these permissions for this
// turn"), "deny" the one labeled "No…", "approve_always" the option
// isApproveAlwaysLabel accepts, and "approve_accept_edits" the option that
// switches to accept-edits mode. Unless exactly one option matches, or when
// the prompt is unreadable and action is not "deny", it returns an error
// wrapping runtime.ErrInteractionActionUnavailable so the caller sends nothing
// rather than guess.
func approvalOptionKey(approval *parsedApproval, action string) (string, error) {
	var match func(label string) bool
	switch action {
	case "approve":
		match = func(label string) bool {
			switch label {
			case "yes", "yes, proceed", "yes, just this once", "yes, grant these permissions for this turn":
				return true
			}
			return false
		}
	case "approve_always":
		match = isApproveAlwaysLabel
	case "approve_accept_edits":
		match = func(label string) bool {
			return strings.HasPrefix(label, "yes") &&
				(strings.Contains(label, "accept edits") || strings.Contains(label, "don't ask again for edits"))
		}
	case "deny":
		match = func(label string) bool {
			return label == "no" || strings.HasPrefix(label, "no,") || strings.HasPrefix(label, "no ")
		}
	default:
		return "", fmt.Errorf("%w: unknown action %q", runtime.ErrInteractionResponseInvalid, action)
	}
	if err := approvalDenyOnly(approval, action); err != nil {
		return "", err
	}

	var found []approvalOption
	for _, option := range approval.Options {
		if match(normalizeApprovalLabel(option.Label)) {
			found = append(found, option)
		}
	}
	labels := make([]string, 0, len(approval.Options))
	for _, option := range approval.Options {
		labels = append(labels, fmt.Sprintf("%d. %s", option.Number, option.Label))
	}
	if len(found) != 1 {
		return "", fmt.Errorf("%w: %d menu options match action %q (menu: %s)",
			runtime.ErrInteractionActionUnavailable, len(found), action, strings.Join(labels, " | "))
	}
	if found[0].Number < 1 || found[0].Number > 9 {
		return "", fmt.Errorf("%w: option %d for action %q cannot be selected with one key (menu: %s)",
			runtime.ErrInteractionActionUnavailable, found[0].Number, action, strings.Join(labels, " | "))
	}
	return strconv.Itoa(found[0].Number), nil
}

// isApproveAlwaysLabel reports whether the normalized label names the option
// that approves the request and stops asking about requests like it: "Yes, and
// don't ask again …" / "Yes, and always allow …" (Codex: also "Yes, and allow
// this host in the future" or "Yes, grant these permissions for this
// session").
func isApproveAlwaysLabel(label string) bool {
	switch label {
	case "yes, and allow this host in the future", "yes, grant these permissions for this session":
		return true
	}
	return strings.HasPrefix(label, "yes, and don't ask again") ||
		strings.HasPrefix(label, "yes, and always allow")
}

// approvalDenyOnly refuses every action but "deny" on an unreadable prompt,
// with an error wrapping runtime.ErrInteractionActionUnavailable that says
// why; it returns nil when the action may proceed.
func approvalDenyOnly(approval *parsedApproval, action string) error {
	if approval.Unreadable == "" || action == "deny" {
		return nil
	}
	return fmt.Errorf("%w: %s, so it can only be denied", runtime.ErrInteractionActionUnavailable, approval.Unreadable)
}

func normalizeApprovalLabel(label string) string {
	label = strings.ReplaceAll(label, "’", "'")
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// extractToolInput extracts the indented tool input block from pane text.
// Older Claude builds show tool input as indented lines between the
// "● ToolName" header and the approval question. Searches backwards from the
// end of textBeforeApproval to find the last tool header occurrence.
func extractToolInput(textBeforeApproval, toolName string) string {
	lines := strings.Split(textBeforeApproval, "\n")

	// Find the last line containing the tool header
	headerIdx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "● "+toolName) || strings.Contains(lines[i], "⏺ "+toolName) {
			headerIdx = i
			break
		}
	}
	if headerIdx < 0 {
		return ""
	}

	var captured []string
	for _, line := range lines[headerIdx+1:] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			break
		}
		// Skip UI decoration lines (spinners, box-drawing, etc.)
		if strings.HasPrefix(trimmed, "⎿") || strings.HasPrefix(trimmed, "───") ||
			strings.HasPrefix(trimmed, "│") || trimmed == "Running…" {
			continue
		}
		// Claude indents tool input with leading spaces
		if strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t") {
			captured = append(captured, trimmed)
		}
	}

	if len(captured) == 0 {
		return ""
	}
	return truncateApprovalInput(strings.Join(captured, "\n"))
}

// ---------------------------------------------------------------------------
// Deduplication
// ---------------------------------------------------------------------------

// Per-session dedup state to avoid re-emitting the same approval.
type approvalDedup struct {
	mu       sync.Mutex
	lastHash map[string]string // session name → hash of last emitted approval
}

func approvalHash(a *parsedApproval) string {
	subject := a.Input
	if a.Fingerprint != "" {
		subject = a.Fingerprint
	}
	h := sha256.Sum256([]byte(a.ToolName + "\x00" + subject))
	return fmt.Sprintf("%x", h[:8])
}

func (d *approvalDedup) isNew(session string, a *parsedApproval) bool {
	hash := approvalHash(a)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.lastHash[session] == hash {
		return false
	}
	d.lastHash[session] = hash
	return true
}

func (d *approvalDedup) clear(session string) {
	d.mu.Lock()
	delete(d.lastHash, session)
	d.mu.Unlock()
}

// ---------------------------------------------------------------------------
// InteractionProvider implementation
// ---------------------------------------------------------------------------

// Pending checks the tmux pane for an active Claude Code approval prompt,
// Codex approval overlay or AskUserQuestion dialog (Kind "question"). A
// question's Prompt is its question text, bounded, and its Options are the
// labels Respond picks with action QuestionSelectAction: none on a page an
// option's key does not answer (multi-select, option previews), which is
// answered in the terminal, as free text and chat are.
// Returns nil with no error if nothing is pending.
func (t *Tmux) Pending(name string) (*runtime.PendingInteraction, error) {
	dialog, err := t.dialogInPane(name)
	if err != nil {
		// Pane might not exist (session not started yet or already stopped).
		// Check for known "can't find" errors vs unexpected failures.
		// A server that answered with no sessions (ErrNoCurrentTarget) proves
		// the pane is gone. Any other ErrNoServer ("no tmux server running",
		// "error connecting to") is a failed observation, not proof of absence,
		// as in ListRunning. Its message omits the tmux text, which matches
		// runtime.IsSessionGone and would read "unknown" as "gone".
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoCurrentTarget) {
			return nil, fmt.Errorf("capturing pane: %w: %w", runtime.ErrSessionNotFound, err)
		}
		if errors.Is(err, ErrNoServer) {
			return nil, &quietCauseError{
				msg:  fmt.Sprintf("capturing pane of %q: tmux server unreachable: %v", name, runtime.ErrRuntimeUnavailable),
				errs: []error{runtime.ErrRuntimeUnavailable, err},
			}
		}
		if strings.Contains(err.Error(), "can't find") {
			return nil, nil
		}
		return nil, fmt.Errorf("capturing pane: %w", err)
	}

	if dialog.question != nil {
		t.approvalDedup().clear(name)
		return &runtime.PendingInteraction{
			RequestID: dialog.question.requestID(),
			Kind:      "question",
			Prompt:    boundPromptText(dialog.question.Question),
			Options:   dialog.question.answerChoices(),
			Metadata:  questionMetadata(dialog.question),
		}, nil
	}
	approval := dialog.approval
	if approval == nil {
		t.approvalDedup().clear(name)
		return nil, nil
	}

	// Dedup: don't re-emit the same approval on repeated polls.
	if !t.approvalDedup().isNew(name, approval) {
		// Return the interaction (caller may need it for display) but it's
		// not a new detection. The stable RequestID makes this idempotent.
		_ = struct{}{} // satisfy empty-block linter; dedup check is intentionally a no-op
	}

	requestID := "tmux-" + approvalHash(approval)
	metadata := map[string]string{"source": "tmux"}
	if approval.ToolName != "" {
		metadata["tool_name"] = approval.ToolName
	}
	if approval.Command != "" {
		metadata["command"] = approval.Command
	}
	if approval.Description != "" {
		metadata["description"] = approval.Description
	}
	return &runtime.PendingInteraction{
		RequestID: requestID,
		Kind:      "approval",
		Prompt:    approvalPromptText(approval),
		Options:   approvalOptionLabels(approval),
		Metadata:  metadata,
	}, nil
}

// approvalPromptText renders the one-line description a client shows for the
// pending approval, saying why an unreadable one can only be denied.
func approvalPromptText(approval *parsedApproval) string {
	var text string
	switch {
	case approval.ToolName == "":
		text = approval.Question
	case approval.Input == "":
		text = "Allow " + approval.ToolName + "?"
	default:
		text = approval.ToolName + ": " + approval.Input
	}
	if approval.Unreadable != "" {
		text += " (deny only: " + approval.Unreadable + ")"
	}
	return text
}

// approvalOptionLabels returns the menu labels in pane order.
func approvalOptionLabels(approval *parsedApproval) []string {
	labels := make([]string, 0, len(approval.Options))
	for _, option := range approval.Options {
		labels = append(labels, option.Label)
	}
	return labels
}

// checkNoApprovalPrompt returns an error wrapping runtime.ErrPendingInteraction
// when the pane is showing a permission prompt, an AskUserQuestion dialog or an
// "enter to confirm" dialog gc does not answer (undismissedConfirmDialog).
// Text typed into one would be read as menu input — Enter picks the
// highlighted option and a digit picks that option — so delivery paths call
// this before sending any text. Capture failures are returned as-is for the
// caller to classify.
func (t *Tmux) checkNoApprovalPrompt(name string) error {
	return t.checkNoApprovalPromptIn(name, name)
}

// checkNoApprovalPromptIn is checkNoApprovalPrompt for session name's
// already-resolved agent pane target.
func (t *Tmux) checkNoApprovalPromptIn(name, target string) error {
	dialog, err := t.dialogInPane(target)
	if err != nil {
		return err
	}
	if q := dialog.question; q != nil {
		return fmt.Errorf("%w: session %q is waiting on a question dialog (%s, request %s); %s",
			runtime.ErrPendingInteraction, name, q.promptText(), q.requestID(), q.answerHint(name))
	}
	if hints := dialog.confirm; hints != nil {
		return fmt.Errorf("%w: session %q is showing a dialog gc does not answer (%s); answer it in the terminal (gc session attach %s), not by a message",
			runtime.ErrPendingInteraction, name, strings.Join(hints, " · "), name)
	}
	approval := dialog.approval
	if approval == nil {
		return nil
	}
	return fmt.Errorf("%w: session %q is waiting on a permission prompt (%s, request %s); answer it with respond (approve or deny) before sending text",
		runtime.ErrPendingInteraction, name, approvalPromptText(approval), "tmux-"+approvalHash(approval))
}

// cancelClaudeApproval cancels a Claude permission prompt on session name's
// agent pane with Escape, the key the prompt offers ("Esc to cancel"). Ctrl-C
// does not dismiss the prompt, and stopping a turn must never pick one of its
// numbered options. handled reports that Interrupt is done: a prompt was
// canceled or the session is gone. A pane that cannot be read is not
// handled: the error is returned for the caller to log, and the caller
// interrupts with Ctrl-C as it did before it looked.
func (t *Tmux) cancelClaudeApproval(ctx context.Context, name string) (handled bool, err error) {
	target, err := t.agentPaneTarget(name)
	if err == nil {
		var approval *parsedApproval
		approval, err = t.approvalInPane(target)
		if err == nil && (approval == nil || approval.Codex) {
			return false, nil
		}
	}
	if err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return true, absorbGone(ctx, err)
		}
		return false, fmt.Errorf("looking for a permission prompt: %w", err)
	}
	t.cancelCopyModeIfParked(ctx, target)
	if err := t.sendKeysRawCtx(ctx, target, "Escape"); err != nil {
		if errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoServer) {
			return true, absorbGone(ctx, err)
		}
		return true, fmt.Errorf("canceling the permission prompt of %q: %w", name, err)
	}
	return true, nil
}

// questionMetadata is the metadata a pending question carries.
func questionMetadata(q *parsedQuestion) map[string]string {
	metadata := map[string]string{"source": "tmux", "header": q.Header}
	if q.Focused != "" {
		metadata["focused"] = q.Focused
	}
	return metadata
}

// paneDialog is the dialog a pane's input belongs to: at most one field is set.
// A pane has one input owner, and a live question is the newer of the two, so
// an approval above it is stale and is not reported.
type paneDialog struct {
	question *parsedQuestion
	approval *parsedApproval
	// confirm is the footer of an "enter to confirm" dialog that no dismisser
	// of gc's answers. A message typed into one is lost, or picks the
	// highlighted option, so it refuses input; it is not a pending interaction.
	confirm []string
}

// dialogInPane reads target's agent pane once for the dialog that owns its
// input. A dialog that is neither an approval nor a question gc can read is
// reported as a question answered in the terminal (parseUnrecognizedDialog).
// A Codex overlay is read again from a capture that comes with the pane's
// geometry, which says where Codex wrapped its rows and whether the capture
// reaches the overlay's top (parseCodexApprovalOverlay).
func (t *Tmux) dialogInPane(target string) (paneDialog, error) {
	resolved, err := t.agentPaneTarget(target)
	if err != nil {
		return paneDialog{}, err
	}
	paneText, err := t.CapturePane(resolved, promptObservationLines)
	if err != nil {
		return paneDialog{}, err
	}
	lines := strings.Split(strings.ReplaceAll(paneText, "\r", ""), "\n")
	if q := parseQuestionDialog(lines); q != nil {
		return paneDialog{question: q}, nil
	}
	approval := parseApprovalPrompt(paneText)
	if approval == nil {
		if q := parseUnrecognizedDialog(lines); q != nil {
			return paneDialog{question: q}, nil
		}
		return paneDialog{confirm: undismissedConfirmDialog(paneText, lines)}, nil
	}
	if !approval.Codex {
		return paneDialog{approval: approval}, nil
	}
	pane, err := t.capturePaneWithGeometry(resolved)
	if err != nil {
		return paneDialog{}, err
	}
	return paneDialog{approval: parseApprovalCapture(pane)}, nil
}

// undismissedConfirmDialog returns the footer hints of the "enter to confirm"
// dialog the screen paneText, split into lines, ends in when
// runtime.DismissMidSessionDialogs would not answer it, or nil.
func undismissedConfirmDialog(paneText string, lines []string) []string {
	_, hints := paneFooter(trimTrailingBlankRows(lines))
	if !slices.Contains(hints, "enter to confirm") || runtime.MidSessionDialogShowing(paneText) {
		return nil
	}
	return hints
}

// approvalInPane returns the approval prompt target's agent pane shows, or
// nil: none while a question dialog owns the pane.
func (t *Tmux) approvalInPane(target string) (*parsedApproval, error) {
	dialog, err := t.dialogInPane(target)
	return dialog.approval, err
}

// capturePaneWithGeometry captures target's screen and the last
// promptObservationLines rows of its history with the pane's width and
// history size. tmux prints them in the same invocation, so they describe the
// screen it captured.
func (t *Tmux) capturePaneWithGeometry(target string) (paneCapture, error) {
	out, err := t.run("display-message", "-p", "-t", target, "#{pane_width} #{history_size}", ";",
		"capture-pane", "-p", "-t", target, "-S", fmt.Sprintf("-%d", promptObservationLines))
	if err != nil {
		return paneCapture{}, err
	}
	geometry, text, _ := strings.Cut(out, "\n")
	width, history, err := parsePaneGeometry(geometry)
	if err != nil {
		return paneCapture{}, err
	}
	return paneCapture{text: text, width: width, fromTop: history <= promptObservationLines}, nil
}

// parsePaneGeometry reads the "#{pane_width} #{history_size}" line tmux
// prints ahead of a capture.
func parsePaneGeometry(line string) (int, int, error) {
	if fields := strings.Fields(line); len(fields) == 2 {
		width, widthErr := strconv.Atoi(fields[0])
		history, historyErr := strconv.Atoi(fields[1])
		if widthErr == nil && historyErr == nil && width > 0 && history >= 0 {
			return width, history, nil
		}
	}
	return 0, 0, fmt.Errorf("%w: %q", errPaneGeometry, line)
}

// Respond's verify polling; variables so tests can shrink them. Under load
// Claude Code can take seconds to redraw after the answer key, so Respond keeps
// checking until the deadline rather than for a fixed number of tries.
var (
	respondVerifyInterval = 250 * time.Millisecond
	respondVerifyTimeout  = 10 * time.Second
)

// Respond sends the appropriate keystroke to the tmux pane to approve or deny
// a pending tool approval, then verifies the prompt was consumed.
//
// The prompt is the agent's: every capture and the answer key go to its pane
// (agentPaneTarget), resolved once for this response.
//
// A refusal sends nothing, and says why: a session that is gone wraps
// runtime.ErrSessionNotFound, a pane that could not be read
// runtime.ErrRuntimeUnavailable, an answer naming a request no longer shown
// (another prompt, or none) runtime.ErrInteractionGone, and an action the
// menu does not offer runtime.ErrInteractionActionUnavailable (or, for an
// action no prompt offers, runtime.ErrInteractionResponseInvalid). An answer
// naming no request when no prompt shows is a no-op.
func (t *Tmux) Respond(name string, response runtime.InteractionResponse) error {
	return t.respond(context.Background(), name, response)
}

// respond is Respond; its keys run under ctx, so inside a fenced operation
// (Provider.RespondFenced) they go through the pane guard.
func (t *Tmux) respond(ctx context.Context, name string, response runtime.InteractionResponse) error {
	preVerify := func(err error) error {
		if errors.Is(err, ErrSessionNotFound) {
			return fmt.Errorf("pre-verify capture failed: %w: %w", runtime.ErrSessionNotFound, err)
		}
		return fmt.Errorf("pre-verify capture failed: %w: %w", runtime.ErrRuntimeUnavailable, err)
	}
	target, err := t.agentPaneTarget(name)
	if err != nil {
		return preVerify(err)
	}
	// Verify the expected approval is still present before sending keys.
	dialog, err := t.dialogInPane(target)
	if err != nil {
		return preVerify(err)
	}
	// A question's numbered options are its own, not the fixed approval menu
	// the keys below encode: it is answered by respondQuestion, before the
	// "prompt already gone" path that would report the open dialog as
	// answered.
	if dialog.question != nil {
		return t.respondQuestion(ctx, name, target, dialog.question, response)
	}
	current := dialog.approval
	if current == nil {
		t.approvalDedup().clear(name)
		if response.RequestID != "" {
			return fmt.Errorf("approval %s is gone: %w", response.RequestID, runtime.ErrInteractionGone)
		}
		return nil // prompt already gone, and the caller named none
	}
	// If caller specified a RequestID, verify it matches the current prompt.
	if response.RequestID != "" {
		currentID := "tmux-" + approvalHash(current)
		if currentID != response.RequestID {
			return fmt.Errorf("approval prompt changed: expected %s, got %s: %w", response.RequestID, currentID, runtime.ErrInteractionGone)
		}
	}

	key, err := approvalOptionKey(current, response.Action)
	if err != nil {
		return err
	}

	// Exit copy-mode first if the pane is parked (the ga-c4w wheel binding),
	// so the approval keystroke reaches the prompt instead of being swallowed
	// by copy-mode.
	t.cancelCopyModeIfParked(inputCtx(ctx), target)

	// Send the keystroke once. key is one digit from 1 to 9
	// (approvalOptionKey), which tmux types as given, so unlike caller text it
	// needs no runtime.TmuxLiteralArgs encoding (RUNTIME-CONTRACT-011).
	// A key that found no session or no server typed nothing.
	if _, err := t.runCtx(inputCtx(ctx), "send-keys", "-t", target, "-l", key); err != nil {
		switch {
		case errors.Is(err, ErrSessionNotFound):
			return fmt.Errorf("send-keys failed: %w: %w", runtime.ErrSessionNotFound, err)
		case errors.Is(err, ErrNoServer):
			return fmt.Errorf("send-keys failed: %w: %w", runtime.ErrRuntimeUnavailable, err)
		}
		return fmt.Errorf("send-keys failed: %w", err)
	}

	// Poll until the deadline to verify the prompt cleared. Do NOT re-send
	// the keystroke — if Claude is slow to process, re-sending would type into
	// whatever comes next (message input or a subsequent approval).
	deadline := time.Now().Add(respondVerifyTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(respondVerifyInterval)

		cleared, err := t.respondCleared(target, current)
		if err != nil {
			return err
		}
		if cleared {
			t.approvalDedup().clear(name)
			return nil
		}
	}

	return fmt.Errorf("approval prompt did not clear within %s of the answer", respondVerifyTimeout)
}

// respondQuestion answers the question page q that target shows: action
// QuestionSelectAction picks the option response.Text names
// (questionOptionKey) with that option's number key, typed once, and the
// answer is verified by the page leaving the pane (leftFor): the dialog's
// next page, its review page, or none. A response naming another request is
// refused with runtime.ErrInteractionGone, and one the page does not offer,
// or any response to a page the key does not answer (TerminalOnly), with
// runtime.ErrInteractionActionUnavailable, all before any key. Once the key
// is typed, only a read proving the session or its pane gone
// (paneProvenGone) counts as the page leaving; a read that fails otherwise,
// or a page still showing at the deadline, is an error, since the key may
// have changed the page.
func (t *Tmux) respondQuestion(ctx context.Context, name, target string, q *parsedQuestion, response runtime.InteractionResponse) error {
	answered := q.requestID()
	// An action no question takes is refused as such, whatever request it
	// names.
	if response.Action == QuestionSelectAction && response.RequestID != "" && response.RequestID != answered {
		return fmt.Errorf("question changed: expected %s, got %s: %w", response.RequestID, answered, runtime.ErrInteractionGone)
	}
	key, err := questionOptionKey(q, response)
	if err != nil {
		return fmt.Errorf("session %q: %w", name, err)
	}
	t.cancelCopyModeIfParked(inputCtx(ctx), target)
	// key is one digit from 1 to 9, typed as given (see respond).
	if _, err := t.runCtx(inputCtx(ctx), "send-keys", "-t", target, "-l", key); err != nil {
		switch {
		case errors.Is(err, ErrSessionNotFound):
			return fmt.Errorf("send-keys failed: %w: %w", runtime.ErrSessionNotFound, err)
		case errors.Is(err, ErrNoServer):
			return fmt.Errorf("send-keys failed: %w: %w", runtime.ErrRuntimeUnavailable, err)
		}
		return fmt.Errorf("send-keys failed: %w", err)
	}
	deadline := time.Now().Add(respondVerifyTimeout)
	for time.Now().Before(deadline) {
		time.Sleep(respondVerifyInterval)
		dialog, err := t.dialogInPane(target)
		if err != nil {
			if paneProvenGone(err) {
				// The session ended, and the page with it.
				return nil
			}
			return fmt.Errorf("verifying the answer to question page %s: option %s was typed once, and reading the pane failed: %w",
				answered, key, err)
		}
		if q.leftFor(dialog.question) {
			return nil
		}
	}
	return fmt.Errorf("question page %s still showed %s after option %s was typed once (see it in the terminal: gc session attach %s)",
		answered, respondVerifyTimeout, key, name)
}

// paneProvenGone reports whether err, from reading a pane, proves its session
// or its agent pane gone: tmux answered without it. A tmux server that could
// not be reached (ErrNoServer) proves nothing, as in Pending.
func paneProvenGone(err error) bool {
	return errors.Is(err, ErrSessionNotFound) || errors.Is(err, ErrNoCurrentTarget) || errors.Is(err, errAgentPaneGone)
}

// respondCleared reports whether the approval Respond answered has left
// target. A pane whose geometry tmux did not report cannot be read, so
// whether the approval cleared is unknown: that is an error.
func (t *Tmux) respondCleared(target string, answered *parsedApproval) (bool, error) {
	next, err := t.approvalInPane(target)
	switch {
	case errors.Is(err, errPaneGeometry):
		return false, fmt.Errorf("verifying the answer: %w", err)
	case err != nil:
		// Pane gone — session ended, treat as success.
		return true, nil
	}
	// Success once the prompt we answered is gone, even if the next tool
	// call has already raised a different one.
	return next == nil || approvalHash(next) != approvalHash(answered), nil
}
