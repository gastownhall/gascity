package tmux

import (
	"crypto/sha256"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/runtime"
)

// ---------------------------------------------------------------------------
// Pane-based AskUserQuestion detection
// ---------------------------------------------------------------------------
//
// Claude Code's AskUserQuestion tool opens a dialog that owns the pane's input:
// a submitted Enter selects the focused option, so any typed nudge answers it.
// As of Claude Code 2.1.304 its question page looks like this:
//
//	 ←  ☐ Scope  ☐ Approach  ☐ Timing  ✔ Submit  →
//	Which scope should the change cover?
//	❯ 1. Small
//	     Only the bug fix
//	  4. Type something.
//	 5. Chat about this
//	Enter to select · Tab/Arrow keys to navigate · Esc to cancel
//
// The live dialog is keyed by its select footer alone, as the pane's
// bottom-most block: focus in the "Type something." row draws no ❯ cursor,
// an answered question's chip reads ☒ instead of ☐, and neither the header
// row nor the question text is stable across releases. The rows above the
// footer are display fields only. A wrapped-around questionnaire shows a
// second shape first, the review page, which has no footer:
//
//	 ←  ☒ Q1  ☒ Q2  ☒ Q3  ☒ Q4  ✔ Submit  →
//	Review your answers
//	 …
//	Ready to submit your answers?
//	❯ 1. Submit answers
//	2. Cancel
//
// Its key is its own bottom-most block: the two-option "Submit answers /
// Cancel" menu under "Ready to submit your answers?", blank rows between them
// allowed, anchored higher up by "Review your answers" or the ✔ Submit tab
// strip. One Enter on this page submits every answer.
//
// 2.1.340 redraws both pages. A rule and an "Ask" title open them, the footer
// names navigation first (in lower case from 2.1.345 at the latest), and the
// review page ends in that footer too, its answers standing where the question
// does:
//
//	────────────────────────────────────────
//	  Ask  Scope ✔   Approach   Submit
//
//	  Which approach should it take?
//	  ❯ 1. Small
//	       Only the bug fix
//	    3. Type something else
//
//	  ↑/↓ to navigate · ←/→ to switch · enter to select · esc to cancel
//
// The footer follows the focus: "space to toggle" on a multi-select option,
// "enter to submit" in a single-select page's free-text row, and "enter to
// confirm" on a multi-select page's Submit and free-text rows. Other dialogs
// use the last two as well, so those count only under the title. A page taller
// than the pane loses its rule and title (parseUnrecognizedDialog).
//
// An option's number key answers a single-select page, but not two other
// forms of it, which are answered in the terminal (TerminalOnly). A
// multi-select page draws a checkbox before each label ("❯ 1. [ ] Cheese",
// "[✔]" once ticked; testdata/claude-question/question-multiselect-*.txt) and
// the key ticks that option in place. A page whose options carry previews
// adds "n to add notes" to its footer, and there the key only moves the focus.
// With a single-select page's free-text row focused the digit is typed into
// that field.
//
// The dialog is live only while the footer is the last thing on screen. Once
// it is answered the frame stays in scrollback with the agent's output (or
// the idle composer) beneath it, so a footer with anything below it is
// history. No dialog gc handles today ends in this footer — resume and the
// spend-limit modal end in "Enter to confirm …", the Codex model-switch
// modal in "Press enter to confirm or esc to go back", and the session-limit
// chooser and the feedback dialog in their options.
//
// The matcher is verified against the captures under testdata/claude-question
// (see TestParseQuestionDialog_Fixtures for each one's provenance). A form it
// misses still blocks input while it ends in a dialog's footer
// (parseUnrecognizedDialog); one without a footer is delivered to.

var (
	// askUserQuestionFooterRe matches the select footer on its trimmed row, or
	// on the single-spaced join of the rows a narrow pane wrapped it across.
	askUserQuestionFooterRe = regexp.MustCompile(`(?i)^(?:[^·]+ to [^·]+ · )*(?:enter to select|space to toggle)\b.*\besc to cancel$`)

	// askUserQuestionTitleRe matches the title of the dialog from 2.1.340 on:
	// "Ask · Scope", or a tab per question and one for Submit ("Ask  Scope ✔
	// Approach   Submit").
	askUserQuestionTitleRe = regexp.MustCompile(`^  Ask(?: · |  )(\S.*)$`)

	// askUserQuestionHeaderRe matches the tab-chip header row. A
	// multi-question dialog leads it with the tab arrow ("← ☐ Approach …
	// ✔ Submit →") and an answered question's chip reads ☒. Display only:
	// the header never decides whether a dialog is live.
	askUserQuestionHeaderRe = regexp.MustCompile(`^\s*(?:←\s*)?[☒☐]\s+(.+)$`)

	// askUserQuestionOptionRe matches a numbered option row; the focused one
	// carries the cursor glyph. Focus in the "Type something." row draws no
	// cursor, so the glyph is a display field too.
	askUserQuestionOptionRe = regexp.MustCompile(`^(❯\s+)?(\d+)\.\s*(.*)$`)

	// askUserQuestionCheckboxRe matches the checkbox a multi-select page
	// draws before an option's label: "[ ]", or "[✔]" once ticked.
	askUserQuestionCheckboxRe = regexp.MustCompile(`^\[.\](?:\s+|$)`)

	// checklistRowRe matches a numbered option row with a checkbox, behind
	// the cursor, a scroll arrow ("↑ 5. [ ] …") or neither.
	checklistRowRe = regexp.MustCompile(`^(?:[❯↑↓]\s*)?\d+\.\s*\[.\]`)
)

// askUserQuestionFreeTextHint is the hint a single-select page's footer
// carries while its free-text row is focused.
const askUserQuestionFreeTextHint = "enter to submit"

// askUserQuestionPreviewHint is the hint the select footer carries when the
// page's options show previews, which a number key only focuses.
const askUserQuestionPreviewHint = "to add notes"

// Why a number key does not answer a question page (TerminalOnly).
const (
	questionMultiSelect  = "a multi-select page, where an option's key ticks it in place"
	questionWithPreviews = "a page whose options show previews, where an option's key only focuses it"
	questionClipped      = "a page taller than the pane, so part of it is not in view"
	questionFreeText     = "a page with its free-text row focused, where a digit is typed into that field"
	questionUnrecognized = "a dialog gc does not recognize"
)

const (
	// questionDialogMaxRows bounds how far above the footer the question
	// page's header row may sit.
	questionDialogMaxRows = 60

	// askUserQuestionPromptMax bounds, in runes, the text a client is shown
	// for a question: the prompt Pending reports and the description a
	// refusal carries.
	askUserQuestionPromptMax = 400
)

// parsedQuestion is the AskUserQuestion dialog a pane shows.
type parsedQuestion struct {
	Header   string
	Question string
	// Choices are the numbered options' labels in pane order, without a
	// multi-select page's checkboxes.
	Choices []string
	// Numbers are the options' numbers, parallel to Choices: the key that
	// selects each.
	Numbers []int
	// Focused is the label of the highlighted option, empty when the dialog
	// draws no cursor.
	Focused string
	// Summary is a review page's rows above its prompt, top first: each
	// question and the answer it got. Every review page asks the same
	// thing, so these rows are what tell one questionnaire's apart. On a
	// plan-approval menu it is the plan's rows as the pane draws them
	// (planRows), which tell one plan from its revision.
	Summary []string
	// TerminalOnly, when set, says why an option's number key does not
	// answer the page: it is answered in the terminal instead.
	TerminalOnly string
	// Decline is the number of the option answered with Escape instead of
	// its number key, or 0: the plan-approval menu's input row, whose key
	// only focuses its input.
	Decline int
	// DeclineOnly, when set, says why Respond answers only the Decline
	// option of the page: its other options are answered in the terminal.
	DeclineOnly string
}

// parseQuestionDialog returns the open AskUserQuestion dialog the pane lines
// show — its question page or its review page — or the plan-approval menu
// (parsePlanApproval), or nil when they show none.
func parseQuestionDialog(lines []string) *parsedQuestion {
	if q := parseQuestionPage(lines); q != nil {
		return q
	}
	if q := parseReviewPage(lines); q != nil {
		return q
	}
	return parsePlanApproval(lines)
}

// parseQuestionPage returns the question dialog whose select footer is the
// pane's bottom-most block, or nil. The footer is the key; everything above it
// is display.
func parseQuestionPage(lines []string) *parsedQuestion {
	block := trimTrailingBlankRows(lines)
	footer := questionFooterRow(block)
	if footer < 0 {
		return nil
	}

	q := &parsedQuestion{}
	if _, hints := paneFooter(block); slices.Contains(hints, askUserQuestionFreeTextHint) {
		q.TerminalOnly = questionFreeText
	}
	if strings.Contains(joinTrimmedRows(block[footer:]), askUserQuestionPreviewHint) {
		q.TerminalOnly = questionWithPreviews
	}
	if clippedAbove(block, footer) {
		q.TerminalOnly = questionClipped
	}
	header, title := questionHeader(block[:footer])
	q.Header = title
	// Without a header row the dialog's own rows are the non-blank block the
	// footer caps; with one they sit between it and the footer.
	top := footer
	if header >= 0 {
		top = header + 1
	} else {
		for top > 0 && strings.TrimSpace(block[top-1]) != "" && footer-(top-1) <= questionDialogMaxRows {
			top--
		}
	}
	var question []string
	for _, line := range block[top:footer] {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if m := askUserQuestionOptionRe.FindStringSubmatch(trimmed); m != nil {
			label := strings.TrimSpace(m[3])
			// The checkbox is the option's state, not its label: ticking it
			// leaves the page, and so its request ID, the same.
			if box := askUserQuestionCheckboxRe.FindString(label); box != "" {
				label = label[len(box):]
				q.TerminalOnly = questionMultiSelect
			}
			number, _ := strconv.Atoi(m[2])
			q.Choices = append(q.Choices, label)
			q.Numbers = append(q.Numbers, number)
			if m[1] != "" {
				q.Focused = label
			}
			continue
		}
		if len(q.Choices) == 0 {
			question = append(question, strings.TrimSpace(strings.TrimPrefix(trimmed, "│")))
		}
	}
	q.Question = strings.Join(question, " ")
	return q
}

// questionFooterRow returns the index in block, which ends in a non-blank
// row, of the row the select footer starts on, or -1. The footer must own the
// pane's bottom: its rows are block's last ones, so a footer with a composer
// or output standing below it does not match, however it is wrapped. A wrap
// puts the footer on adjacent rows, so a blank row ends it.
func questionFooterRow(block []string) int {
	top := len(block)
	for top > 0 && len(block)-top < dialogFooterMaxRows && strings.TrimSpace(block[top-1]) != "" {
		top--
	}
	// Bottom-most candidate first: the footer's own row, then any row it
	// wrapped onto above it.
	for start := len(block) - 1; start >= top; start-- {
		if askUserQuestionFooterRe.MatchString(joinTrimmedRows(block[start:])) {
			return start
		}
	}
	start, hints := paneFooter(block)
	if (slices.Contains(hints, askUserQuestionFreeTextHint) || slices.Contains(hints, "enter to confirm")) && questionTitleRow(block[:start]) >= 0 {
		return start
	}
	return -1
}

// questionHeader returns the index in rows, the rows above a page's footer, of
// the row that names the page, and its text: the "Ask" title, or the tab chips
// of a dialog before 2.1.340. It returns -1 when the page has neither.
func questionHeader(rows []string) (int, string) {
	if i := questionTitleRow(rows); i >= 0 {
		return i, strings.TrimSpace(askUserQuestionTitleRe.FindStringSubmatch(rows[i])[1])
	}
	for i := len(rows) - 1; i >= 0 && len(rows)-i <= questionDialogMaxRows; i-- {
		if m := askUserQuestionHeaderRe.FindStringSubmatch(rows[i]); m != nil {
			return i, strings.TrimSpace(m[1])
		}
	}
	return -1, ""
}

// questionTitleRow returns the index in rows, the rows above a dialog's
// footer, of the "Ask" title, or -1. The title stands right under the rule
// that opens the dialog, which is the last rule above the footer.
func questionTitleRow(rows []string) int {
	for i := len(rows) - 2; i >= 0 && len(rows)-i <= questionDialogMaxRows; i-- {
		if isDialogRule(rows[i]) {
			if askUserQuestionTitleRe.MatchString(rows[i+1]) {
				return i + 1
			}
			return -1
		}
	}
	return -1
}

// parseUnrecognizedDialog returns the dialog lines end in when neither the
// question nor the approval parser reads it but it ends in a dialog's
// footer. Claude Code redraws its dialogs between releases, and a message
// typed into one answers it, so a dialog gc cannot read is reported as a
// question answered in the terminal instead of as an idle pane. Dialogs that
// offer "enter to confirm" are not reported: they are the business of gc's own
// dismissers (runtime.DismissMidSessionDialogs, runtime.AcceptStartupDialogs),
// which a refused nudge would not reach. A multi-select question taller than
// the pane shows that footer too, with its rule and title cut off, so two
// kinds are reported all the same: one that lists numbered checkboxes, and one
// whose footer stands under the row that counts what is cut off, as all the
// checkboxes can be.
func parseUnrecognizedDialog(lines []string) *parsedQuestion {
	block := trimTrailingBlankRows(lines)
	footer, hints := paneFooter(block)
	if hints == nil || slices.Contains(hints, "enter to confirm") && !clippedAbove(block, footer) && !drawsChecklist(block) {
		return nil
	}
	return &parsedQuestion{
		Header:       "Dialog",
		Question:     "gc does not recognize it (" + strings.Join(hints, " · ") + ")",
		TerminalOnly: questionUnrecognized,
	}
}

// clippedAbove reports whether the row above the footer, which starts at
// block[footer], counts rows of its dialog that are not on screen.
func clippedAbove(block []string, footer int) bool {
	return footer > 0 && dialogClippedRe.MatchString(strings.TrimSpace(block[footer-1]))
}

// drawsChecklist reports whether the dialog at the bottom of block lists
// numbered checkboxes. It looks no higher than the rule that opens a dialog,
// so a task list in the history above one does not count.
func drawsChecklist(block []string) bool {
	for i := len(block) - 1; i >= 0 && len(block)-i <= questionDialogMaxRows; i-- {
		if isDialogRule(block[i]) {
			return false
		}
		if checklistRowRe.MatchString(strings.TrimSpace(block[i])) {
			return true
		}
	}
	return false
}

// joinTrimmedRows joins rows, each trimmed, with single spaces: the text of a
// line the pane wrapped across them.
func joinTrimmedRows(rows []string) string {
	trimmed := make([]string, 0, len(rows))
	for _, row := range rows {
		trimmed = append(trimmed, strings.TrimSpace(row))
	}
	return strings.Join(trimmed, " ")
}

// trimTrailingBlankRows drops the blank rows a capture ends with, so the
// dialog is matched as the pane's bottom-most block.
func trimTrailingBlankRows(lines []string) []string {
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return lines[:end]
}

// lastNonBlankRows returns the indexes of the last n non-blank rows of lines,
// top first, or of as many as lines holds.
func lastNonBlankRows(lines []string, n int) []int {
	rows := make([]int, n)
	k := n
	for i := len(lines) - 1; i >= 0 && k > 0; i-- {
		if strings.TrimSpace(lines[i]) != "" {
			k--
			rows[k] = i
		}
	}
	return rows[k:]
}

// parseReviewPage returns the dialog's review page — the pane's bottom-most
// non-blank rows are the "Submit answers / Cancel" menu under "Ready to submit
// your answers?" — or nil. Blank rows may stand between the three, as they do
// between a question page's question and its options. One Enter on this page
// submits every answer.
func parseReviewPage(lines []string) *parsedQuestion {
	rows := lastNonBlankRows(lines, 3)
	if len(rows) < 3 || strings.TrimSpace(lines[rows[0]]) != "Ready to submit your answers?" {
		return nil
	}
	prompt := rows[0]
	q := &parsedQuestion{Question: "Ready to submit your answers?"}
	labels := []string{"Submit answers", "Cancel"}
	for k, row := range rows[1:] {
		m := askUserQuestionOptionRe.FindStringSubmatch(strings.TrimSpace(lines[row]))
		if m == nil || m[2] != fmt.Sprint(k+1) || strings.TrimSpace(m[3]) != labels[k] {
			return nil
		}
		q.Choices = append(q.Choices, labels[k])
		q.Numbers = append(q.Numbers, k+1)
		if m[1] != "" {
			q.Focused = labels[k]
		}
	}
	// The menu alone could be quoted history at the pane's bottom; the page
	// is live only with its anchor above: the "Review your answers" heading
	// or the ✔ Submit tab strip with its ☐/☒ chips. The rows between the
	// anchor and the prompt are the answers under review.
	anchored := false
	for i := prompt - 1; i >= 0 && prompt-i <= questionDialogMaxRows; i-- {
		row := lines[i]
		if askUserQuestionHeaderRe.MatchString(row) && q.Header == "" {
			q.Header = strings.TrimSpace(askUserQuestionHeaderRe.FindStringSubmatch(row)[1])
		}
		if strings.Contains(row, "Review your answers") ||
			(strings.Contains(row, "✔ Submit") && (strings.Contains(row, "☐") || strings.Contains(row, "☒"))) {
			anchored = true
			break
		}
		if trimmed := strings.TrimSpace(row); trimmed != "" {
			q.Summary = append(q.Summary, trimmed)
		}
	}
	if !anchored {
		return nil
	}
	slices.Reverse(q.Summary)
	return q
}

// promptText renders the description a client shows for the pending question:
// its header, the question and the visible choices, bounded.
func (q *parsedQuestion) promptText() string {
	text := q.Header
	if q.Question != "" {
		text += ": " + q.Question
	}
	if len(q.Choices) > 0 {
		text += " [" + strings.Join(q.Choices, " | ") + "]"
	}
	return boundPromptText(text)
}

// boundPromptText cuts text a client is shown for a question to
// askUserQuestionPromptMax runes, ending a cut one in an ellipsis.
func boundPromptText(text string) string {
	if utf8.RuneCountInString(text) <= askUserQuestionPromptMax {
		return text
	}
	return string([]rune(text)[:askUserQuestionPromptMax-1]) + "…"
}

// requestID is the stable ID of the page on screen: the same on every look
// while the page stays open, and different on the next one. It covers the
// question, the choices and the Summary (a review page's answers, a plan
// menu's plan), never the header's ☐/☒ chips, a multi-select page's
// checkboxes or the focused option, which change while the dialog is the
// same page: a multiSelect toggle ticks a checkbox and flips a chip, arrows
// move the cursor.
func (q *parsedQuestion) requestID() string {
	text := q.Question + "\x00" + strings.Join(q.Choices, "\x00")
	if len(q.Summary) > 0 {
		text += "\x01" + strings.Join(q.Summary, "\x00")
	}
	h := sha256.Sum256([]byte(text))
	return fmt.Sprintf("tmux-question-%x", h[:8])
}

// leftFor reports whether next, the question dialog the pane shows after an
// option of page q was typed (nil for none), is past q: no dialog, or a page
// with another question, such as the review page. A dialog's questions are
// unique, and no redraw of a page changes its question, as one can change its
// option rows (a ticked checkbox, a re-wrapped label).
func (q *parsedQuestion) leftFor(next *parsedQuestion) bool {
	return next == nil || next.Question != q.Question
}

// QuestionSelectAction is the InteractionResponse action that answers a
// question page: its Text names the option to pick, by its label as
// Pending's Options list it or, when no option carries that label, by its
// number.
const QuestionSelectAction = "select"

// questionMetaChoices are the rows a question page offers that answer
// nothing: they open a free-text field or a chat in the terminal, so
// Respond does not pick them and Pending does not offer them.
var questionMetaChoices = map[string]bool{
	"Type something.":     true,
	"Type something else": true,
	"Chat about this":     true,
}

// answerChoices are the labels of the options Respond may pick, in pane
// order: every choice but questionMetaChoices, none on a TerminalOnly page
// and only the Decline option's on a DeclineOnly one.
func (q *parsedQuestion) answerChoices() []string {
	if q.TerminalOnly != "" {
		return nil
	}
	out := make([]string, 0, len(q.Choices))
	for i, c := range q.Choices {
		if questionMetaChoices[c] || (q.DeclineOnly != "" && !q.declines(i)) {
			continue
		}
		out = append(out, c)
	}
	return out
}

// declines reports whether the option at index i of q's Choices is its
// Decline option.
func (q *parsedQuestion) declines(i int) bool {
	return q.Decline != 0 && i < len(q.Numbers) && q.Numbers[i] == q.Decline
}

// answerHint says how the page is answered, for a refusal to type at it. A
// DeclineOnly page's Decline option is named by its number: the label an
// input row draws can be feedback typed into it.
func (q *parsedQuestion) answerHint(session string) string {
	switch {
	case q.TerminalOnly != "":
		return fmt.Sprintf("answer it in the terminal (gc session attach %s), not by a message: it is %s", session, q.TerminalOnly)
	case q.DeclineOnly != "":
		return fmt.Sprintf("decline it with respond (action %q naming %q) or answer it in the terminal (gc session attach %s), not by a message; its other options are answered in the terminal, as %s",
			QuestionSelectAction, strconv.Itoa(q.Decline), session, q.DeclineOnly)
	}
	return fmt.Sprintf("answer it with respond (action %q naming an option) or in the terminal (gc session attach %s), not by a message", QuestionSelectAction, session)
}

// questionOptionKey returns the key that picks the option response names on
// q: action QuestionSelectAction, its Text naming one of answerChoices
// (questionOptionIndex). A TerminalOnly page, another action, a text naming
// no offered option or more than one, an option other than Decline on a
// DeclineOnly page, and an option no single key selects are refused with
// runtime.ErrInteractionActionUnavailable.
func questionOptionKey(q *parsedQuestion, response runtime.InteractionResponse) (string, error) {
	if q.TerminalOnly != "" {
		return "", fmt.Errorf("%w: the question dialog (%s) is %s; answer it in the terminal",
			runtime.ErrInteractionActionUnavailable, q.promptText(), q.TerminalOnly)
	}
	if response.Action != QuestionSelectAction {
		return "", fmt.Errorf("%w: a question dialog (%s) is answered with action %q naming one of its options [%s], not %q",
			runtime.ErrInteractionActionUnavailable, q.promptText(), QuestionSelectAction, strings.Join(q.answerChoices(), " | "), response.Action)
	}
	pick, err := questionOptionIndex(q, strings.TrimSpace(response.Text))
	if err != nil {
		return "", err
	}
	if q.DeclineOnly != "" && !q.declines(pick) {
		return "", fmt.Errorf("%w: option %q of the question dialog (%s) is answered in the terminal, as %s; respond only declines it (select %q)",
			runtime.ErrInteractionActionUnavailable, q.Choices[pick], q.promptText(), q.DeclineOnly, strconv.Itoa(q.Decline))
	}
	if n := q.Numbers[pick]; n < 1 || n > 9 {
		return "", fmt.Errorf("%w: option %d (%s) cannot be selected with one key; answer it in the terminal",
			runtime.ErrInteractionActionUnavailable, n, q.Choices[pick])
	}
	return strconv.Itoa(q.Numbers[pick]), nil
}

// questionOptionIndex returns the index in q.Choices of the option want
// names: by its label, case and surrounding space ignored, or, when it is no
// option's label, by its number. A label names its option even where it
// reads as another option's number (a label "1" on option 2), except the
// Decline option's: an input row draws the feedback typed into it in place of
// its label, so a text that is that label and another option's number names
// both. A text naming no offered option, or more than one, is refused with
// runtime.ErrInteractionActionUnavailable.
func questionOptionIndex(q *parsedQuestion, want string) (int, error) {
	byLabel, byNumber := -1, -1
	for i, label := range q.Choices {
		if questionMetaChoices[label] || i >= len(q.Numbers) {
			continue
		}
		if strings.EqualFold(label, want) {
			if byLabel >= 0 && q.Numbers[byLabel] != q.Numbers[i] {
				return -1, fmt.Errorf("%w: %q names more than one option of the question dialog (%s); select it by its number",
					runtime.ErrInteractionActionUnavailable, want, q.promptText())
			}
			byLabel = i
		}
		if byNumber < 0 && strconv.Itoa(q.Numbers[i]) == want {
			byNumber = i
		}
	}
	switch {
	case byLabel >= 0 && byNumber >= 0 && q.declines(byLabel) && !q.declines(byNumber):
		return -1, fmt.Errorf("%w: %q names two options of the question dialog (%s): option %d by its number, and option %d, an input row, by the text it draws; select option %d by its label %q or option %d by its number",
			runtime.ErrInteractionActionUnavailable, want, q.promptText(), q.Numbers[byNumber], q.Decline, q.Numbers[byNumber], q.Choices[byNumber], q.Decline)
	case byLabel >= 0:
		return byLabel, nil
	case byNumber >= 0:
		return byNumber, nil
	}
	return -1, fmt.Errorf("%w: the question dialog (%s) offers no option %q to select; its options are [%s] (free text and chat are answered in the terminal)",
		runtime.ErrInteractionActionUnavailable, q.promptText(), want, strings.Join(q.answerChoices(), " | "))
}
