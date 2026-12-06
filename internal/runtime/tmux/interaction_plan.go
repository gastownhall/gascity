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
// A "Yes" row is answered with its number key. The input row is not: its key
// only focuses the input, where an empty submit does nothing, so selecting
// it sends Escape, which the menu takes as "No, keep planning".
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
	q := parsePlanOptions(block[first:], planFrameWidth(block))
	if q == nil {
		return nil
	}
	question, top := planQuestionAbove(block, first)
	if !strings.HasSuffix(question, planQuestionSuffix) {
		return nil
	}
	q.Question = question
	q.Header, q.Summary = planSummaryAbove(block, top)
	// The menu always ends in its input row, which Escape declines.
	q.Decline = q.Numbers[len(q.Numbers)-1]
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
func parsePlanOptions(rows []string, width int) *parsedQuestion {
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
				return nil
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
			return nil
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
		return nil
	}
	if focused >= 0 {
		q.Focused = q.Choices[focused]
	}
	return q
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

// planSummaryAbove returns the menu frame's title, when shown, and the plan
// it asks about as one entry: the rows between "Here is Claude's plan:" (else
// the title, else the capture's top) and the question's rule, box drawing
// removed and whitespace collapsed. Joined so, the plan reads the same at
// every width that shows it whole, and differs for a revised plan.
func planSummaryAbove(block []string, questionTop int) (string, []string) {
	end := questionTop
	if end > 0 && isDialogRule(block[end-1]) {
		end--
	}
	start, header := 0, ""
	for i := end - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(block[i])
		if trimmed == planSummaryAnchor || trimmed == planHeader {
			start = i + 1
			if trimmed == planHeader {
				header = planHeader
				break
			}
			for j := i - 1; j >= 0 && i-j <= 3; j-- {
				if strings.TrimSpace(block[j]) == planHeader {
					header = planHeader
					break
				}
			}
			break
		}
	}
	var words []string
	for _, row := range block[start:end] {
		words = append(words, strings.Fields(stripBoxDrawing(row))...)
	}
	if len(words) == 0 {
		return header, nil
	}
	return header, []string{strings.Join(words, " ")}
}

// stripBoxDrawing returns row without its Unicode box-drawing characters.
func stripBoxDrawing(row string) string {
	return strings.Map(func(r rune) rune {
		if r >= '─' && r <= '╿' {
			return ' '
		}
		return r
	}, row)
}
