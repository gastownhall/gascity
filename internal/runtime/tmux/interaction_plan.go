package tmux

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// Pane-based plan-approval detection
// ---------------------------------------------------------------------------
//
// Claude Code's ExitPlanMode tool opens a menu that owns the pane's input: a
// submitted Enter picks the focused row, the first "Yes" by default, and the
// agent starts on the plan. As of Claude Code 2.1.327 and 2.1.328 it looks like
// this at 80 columns:
//
//	  ────────────────────────────────────────────────────────────────────────────
//	   Ready to code?
//
//	   Here is Claude's plan:
//	  ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//	   Plan: write today's date to date.txt
//	   …
//	  ╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌
//
//	  ────────────────────────────────────────────────────────────────────────────
//	   Claude has written up a plan and is ready to execute. Would you like to
//	   proceed?
//
//	   ❯ 1. Yes, and use auto mode
//	     2. Yes, manually approve edits
//	     3. Tell Claude what to change
//	        shift+tab to approve with this feedback
//
//	   ctrl+g to edit in Vim · ~/.claude/plans/plan-how-to-write-glimmering-candy.md
//
// The menu is reported as a question page (parsedQuestion), so Pending, the
// delivery guard and Respond treat it as they treat AskUserQuestion. It is
// keyed bottom-up as the pane's live bottom block: below the menu only the
// editor footer and the session's titled rule may stand, and the question
// directly above the options must end in "Would you like to proceed?". The
// "Yes" rows vary with the session's modes; the last row is always an input
// row, which draws its placeholder (or the typed feedback) instead of its
// label. Its description is display only. There is no select footer.
//
// A "Yes" row is answered with its number key while the cursor is on a "Yes"
// row. The input row is not: its key only focuses the input, where an empty
// submit does nothing, so selecting it sends Escape, which the menu takes as
// "No, keep planning". With the cursor on the input row, every key is typed
// into it as feedback, a "Yes" row's number too, so Respond only declines
// then (planInputFocused).
//
// The request ID covers the plan rows the pane draws, as it draws them
// (planRows): a revision that changes only whitespace gets another ID, and so
// does a plan a resize re-wraps, which a response naming it from before the
// resize then finds gone. The plan box is as tall as the pane leaves it: a
// plan it cannot hold scrolls, the rest hidden below the fold, where a
// revision keeps the ID. So Respond approves only a plan the pane draws whole
// (planDrawnWhole), and only declines any other (planDrawnInPart).
//
// The matcher is verified against the captures under testdata/claude-plan
// (see TestParsePlanApproval_Fixtures for each one's provenance). A form it
// misses reads as no pending interaction and is delivered to as before.

const (
	// planQuestionSuffix ends the question the menu asks.
	planQuestionSuffix = "Would you like to proceed?"

	// planHeader is the title of the menu's frame.
	planHeader = "Ready to code?"

	// planSummaryAnchor is the row above the plan text.
	planSummaryAnchor = "Here is Claude's plan:"

	// planQuestionMaxRows bounds how many rows the question may wrap onto.
	planQuestionMaxRows = 4

	// planFooterMaxRows bounds how many rows the editor footer may wrap
	// onto: its plan file's path wraps at narrow widths.
	planFooterMaxRows = 6

	// planInputDescription is the description the menu's input row draws
	// under its label.
	planInputDescription = "shift+tab to approve with this feedback"

	// planMinOptions is the smallest menu: one "Yes" row and the input row.
	planMinOptions = 2
)

// Why Respond only declines a plan menu (DeclineOnly).
const (
	planInputFocused = "its cursor is on the input row, which takes every key, a number too, as typed feedback"
	planDrawnInPart  = "the pane does not draw the whole plan, so the request ID cannot tell it from a revision"
)

var (
	// planOptionRe matches a numbered menu row; the focused one carries the
	// cursor glyph.
	planOptionRe = regexp.MustCompile(`^(❯\s*)?(\d+)\.\s+(\S.*)$`)

	// planFooterRe matches the first row of the editor footer under the menu.
	planFooterRe = regexp.MustCompile(`^ctrl[+-]g to edit\b`)

	// planSessionRuleRe matches the rule carrying the session's title that a
	// named session draws as the pane's last row, under the footer.
	planSessionRuleRe = regexp.MustCompile(`^─+ \S.* ─$`)
)

// parsePlanApproval returns the plan-approval menu the pane lines show as
// their live bottom block, or nil.
func parsePlanApproval(lines []string) *parsedQuestion {
	block := planMenuBlock(lines)
	first := planFirstOption(block)
	if first < 0 {
		return nil
	}
	q, focused := parsePlanOptions(block[first:], planFrameWidth(block))
	if q == nil {
		return nil
	}
	question, top := planQuestionAbove(block, first)
	if !strings.HasSuffix(question, planQuestionSuffix) {
		return nil
	}
	q.Question = question
	var whole bool
	q.Header, q.Summary, whole = planSummaryAbove(block, top)
	// The menu always ends in its input row, which Escape declines.
	input := len(q.Numbers) - 1
	q.Decline = q.Numbers[input]
	switch {
	case focused == input:
		q.DeclineOnly = planInputFocused
	case !whole:
		q.DeclineOnly = planDrawnInPart
	}
	return q
}

// planMenuBlock returns lines without the trailing chrome a live menu has
// below it: blank rows, the session's titled rule and the editor footer.
func planMenuBlock(lines []string) []string {
	block := trimTrailingBlankRows(lines)
	if n := len(block); n > 0 && planSessionRuleRe.MatchString(strings.TrimSpace(block[n-1])) {
		block = trimTrailingBlankRows(block[:n-1])
	}
	top := len(block)
	for top > 0 && strings.TrimSpace(block[top-1]) != "" && len(block)-top < planFooterMaxRows {
		top--
	}
	if top < len(block) && planFooterRe.MatchString(strings.TrimSpace(block[top])) {
		block = trimTrailingBlankRows(block[:top])
	}
	return block
}

// planFirstOption returns the index of the bottom-most row numbered 1 in
// block, or -1: where the menu at the block's bottom starts.
func planFirstOption(block []string) int {
	for i := len(block) - 1; i >= 0 && len(block)-i <= questionDialogMaxRows; i-- {
		if m := planOptionRe.FindStringSubmatch(strings.TrimSpace(block[i])); m != nil && m[2] == "1" {
			return i
		}
	}
	return -1
}

// parsePlanOptions reads rows, which start at option 1 and run to the
// block's end, as the menu's options: numbered consecutively from 1, at most
// one focused, every other row blank or indented at least to the label
// column of the option above it. It returns nil for any other rows.
//
// A row under an option continues its label when the label's rows so far
// run unbroken down to it and the row above could not have held its first
// word in a pane width wide (the unwrapMarkedLines rule). Every other
// indented row is display only, and so is the input row's description,
// drawn at the label column of the menu's last row and matched by its text.
// It also returns the index of the focused option, or -1.
func parsePlanOptions(rows []string, width int) (*parsedQuestion, int) {
	description := planDescriptionRow(rows)
	q := &parsedQuestion{}
	labelColumn, cursors, focused := 0, 0, -1
	// prevRow is the rune length of the label's last row while the label may
	// still continue, and -1 once it cannot.
	prevRow := -1
	for i, raw := range rows {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			prevRow = -1
			continue
		}
		if m := planOptionRe.FindStringSubmatch(trimmed); m != nil {
			number, err := strconv.Atoi(m[2])
			if err != nil || number != len(q.Choices)+1 {
				return nil, -1
			}
			label := strings.TrimSpace(m[3])
			q.Choices = append(q.Choices, label)
			q.Numbers = append(q.Numbers, number)
			if m[1] != "" {
				cursors++
				focused = number - 1
			}
			labelColumn = runeIndent(raw) + utf8.RuneCountInString(trimmed) - utf8.RuneCountInString(m[3])
			prevRow = utf8.RuneCountInString(strings.TrimRight(raw, " "))
			continue
		}
		if runeIndent(raw) < labelColumn {
			return nil, -1
		}
		firstWord, _, _ := strings.Cut(trimmed, " ")
		if i >= description || prevRow < 0 || width <= 0 || prevRow+1+utf8.RuneCountInString(firstWord) <= width {
			prevRow = -1
			continue
		}
		last := len(q.Choices) - 1
		q.Choices[last] += " " + trimmed
		prevRow = utf8.RuneCountInString(strings.TrimRight(raw, " "))
	}
	if len(q.Choices) < planMinOptions || cursors > 1 {
		return nil, -1
	}
	if focused >= 0 {
		q.Focused = q.Choices[focused]
	}
	return q, focused
}

// planDescriptionRow returns the index in rows of the first row of the input
// row's description under the menu's last option, or len(rows) when none is
// drawn there.
func planDescriptionRow(rows []string) int {
	lastOption := -1
	for i, raw := range rows {
		if planOptionRe.MatchString(strings.TrimSpace(raw)) {
			lastOption = i
		}
	}
	for j := lastOption + 1; j >= 1 && j < len(rows); j++ {
		var text []string
		for _, raw := range rows[j:] {
			if trimmed := strings.TrimSpace(raw); trimmed != "" {
				text = append(text, trimmed)
			}
		}
		if strings.Join(text, " ") == planInputDescription {
			return j
		}
	}
	return len(rows)
}

// planFrameWidth returns the width the menu's frame spans: the widest rule
// row (─ or ╌) in lines, counted from the pane's first column, or 0 when
// there is none. The frame indents its rules, which paneWidth does not count,
// and draws no text past them.
func planFrameWidth(lines []string) int {
	width := 0
	for _, line := range lines {
		trimmed := strings.TrimRight(line, " ")
		if rule := strings.TrimSpace(trimmed); rule == "" || strings.Trim(rule, "─╌") != "" {
			continue
		}
		width = max(width, utf8.RuneCountInString(trimmed))
	}
	return width
}

// runeIndent returns how many leading spaces row has.
func runeIndent(row string) int {
	return len(row) - len(strings.TrimLeft(row, " "))
}

// planQuestionAbove returns the question the menu starting at block[first]
// asks — the bounded run of non-blank rows above its blank separation,
// joined — and the index of the run's top row. A run longer than
// planQuestionMaxRows asks no question.
func planQuestionAbove(block []string, first int) (string, int) {
	end := first
	for end > 0 && strings.TrimSpace(block[end-1]) == "" {
		end--
	}
	top := end
	for top > 0 && strings.TrimSpace(block[top-1]) != "" && !isDialogRule(block[top-1]) {
		top--
		if end-top > planQuestionMaxRows {
			return "", top
		}
	}
	if top == end {
		return "", top
	}
	return joinTrimmedRows(block[top:end]), top
}

// planSummaryAbove returns the menu frame's title, when shown; the plan it
// asks about: the rows from its start (planStartAbove) down to the question's
// rule, as the pane draws them (planRows); and whether the pane draws that
// plan whole (planDrawnWhole).
func planSummaryAbove(block []string, questionTop int) (string, []string, bool) {
	end := questionTop
	if end > 0 && isDialogRule(block[end-1]) {
		end--
	}
	start, header, anchored := planStartAbove(block, end)
	rows := block[start:end]
	return header, planRows(rows), anchored && planDrawnWhole(rows)
}

// planRows returns the plan box's rows in rows, top first, exactly as the
// pane draws them but for their trailing spaces: without the blank rows
// around the box and the box's own dashed rules, its first and last rows,
// and with every other row, blank or not, kept whole, its indentation and
// the spaces within it too. So a revision that changes only whitespace
// changes the request ID, and so does a resize that re-wraps the plan: a
// response naming the plan as drawn before is refused, not applied to a plan
// it was not aimed at.
func planRows(rows []string) []string {
	first, last := 0, len(rows)
	for first < last && strings.TrimSpace(rows[first]) == "" {
		first++
	}
	for last > first && strings.TrimSpace(rows[last-1]) == "" {
		last--
	}
	if first < last && isPlanBoxRule(strings.TrimSpace(rows[first])) {
		first++
	}
	if first < last && isPlanBoxRule(strings.TrimSpace(rows[last-1])) {
		last--
	}
	plan := make([]string, 0, last-first)
	for _, row := range rows[first:last] {
		plan = append(plan, strings.TrimRight(row, " "))
	}
	return plan
}

// planStartAbove returns the index of the row the plan starts on above row
// end of block: under "Here is Claude's plan:" (anchored), else under the
// frame's title, else the capture's top. It also returns the title when it
// shows: the row it starts under, or within three rows above the anchor.
func planStartAbove(block []string, end int) (start int, header string, anchored bool) {
	for i := end - 1; i >= 0; i-- {
		switch strings.TrimSpace(block[i]) {
		case planHeader:
			return i + 1, planHeader, false
		case planSummaryAnchor:
			for j := i - 1; j >= 0 && i-j <= 3; j-- {
				if strings.TrimSpace(block[j]) == planHeader {
					return i + 1, planHeader, true
				}
			}
			return i + 1, "", true
		}
	}
	return 0, "", false
}

// planDrawnWhole reports whether rows, the plan box under its anchor, draw
// the whole plan: the box's dashed rule (╌) is their first and last non-blank
// row, and no row ends in the scroll marker the box draws at its edge (↓
// where rows are hidden below, ↑ above). A box the pane cannot hold is cut at
// the bottom, its closing rule with it, and marked ↓ (the 70-step capture).
// Anything else reads as drawn in part, a plan row ending in an arrow too.
func planDrawnWhole(rows []string) bool {
	first, last := "", ""
	for _, row := range rows {
		trimmed := strings.TrimSpace(row)
		switch {
		case strings.HasSuffix(trimmed, "↓"), strings.HasSuffix(trimmed, "↑"):
			return false
		case trimmed == "":
		case first == "":
			first = trimmed
		default:
			last = trimmed
		}
	}
	return isPlanBoxRule(first) && isPlanBoxRule(last)
}

// isPlanBoxRule reports whether row, trimmed, is the plan box's dashed rule.
func isPlanBoxRule(row string) bool {
	return row != "" && strings.Trim(row, "╌") == ""
}
