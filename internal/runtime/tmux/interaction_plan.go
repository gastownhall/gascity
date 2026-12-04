package tmux

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ---------------------------------------------------------------------------
// Plan-approval menu detection (issue #7116)
// ---------------------------------------------------------------------------
//
// Leaving plan mode, Claude Code asks one question — "Claude has written up a
// plan and is ready to execute. Would you like to proceed?" — over a menu
// whose last option declines. The menu owns the pane's input: a typed Enter
// picks the highlighted option, exactly as on an AskUserQuestion page, so it
// is reported through the same question pipeline. As of Claude Code
// 2.1.328/2.1.330 (testdata/claude-plan) the pane's bottom reads:
//
//	   Ready to code?
//
//	   Here is Claude's plan:
//	  ╌╌╌╌╌
//	   Plan: write the date
//	  ╌╌╌╌╌
//	  ─────────────────────────────────────────
//	   Claude has written up a plan and is ready to execute. Would you like to
//	   proceed?
//
//	   ❯ 1. Yes, and use auto mode
//	     2. Yes, manually approve edits
//	     3. Tell Claude what to change
//	        shift+tab to approve with this feedback
//
//	   ctrl+g to edit in Vim · ~/.claude/plans/<name>.md
//
// The menu is keyed bottom-up, as the question pages are: its bottom option is
// the last option row on the pane, for under it stand only the focused
// option's description, blanks, and the editor footer. A pane showing anything
// else below — output, a composer — holds the menu as history: an approved or
// declined plan scrolls the frame up (testdata/claude-plan/plan-*-after-*),
// and after declining, the composer answers to Escape there.
//
// Wrapping is read with the drawn rows' geometry, which the pane's ─/╌ rules
// carry. The question is one run of non-blank rows that must end "Would you
// like to proceed?", however the pane broke it; an option's label continues on
// the rows under it only when its row overflowed the pane, the unwrapMarkedLines
// rule. The focused option's description fails that test where it matters, and
// is drawn below the bottom option besides, so it never joins a label; at very
// narrow widths the last option's own wrapped rows share that position and are
// dropped from its label with it.
//
// The plan box's full text cannot identify the menu: the box hard-wraps
// mid-word (a 80-column capture ends a row in "direc" of "directory"), so its
// rejoined text moves with the pane width. The plan's width-stable identity is
// its title line — the box's first content row under "Here is Claude's
// plan:", unwrapped — which is the Summary the request ID hashes, so a
// revised plan is a new request while a re-read, a rewrap or a cursor move is
// not. The menu is not recognized without the "Here is Claude's plan:" intro;
// a form it misses reads as no question and is delivered to as before.

var planOptionRe = regexp.MustCompile(`^(❯\s*)?(\d+)\.\s+(\S.*)$`)

const (
	// planQuestionSuffix is what the menu's question ends in, at every width.
	planQuestionSuffix = "Would you like to proceed?"

	// planHeader is the menu's heading, above the plan box.
	planHeader = "Ready to code?"

	// planBoxIntro opens the plan box whose first row names the plan.
	planBoxIntro = "Here is Claude's plan:"

	// planFooterMaxRows bounds the editor footer's rows under the menu (the
	// "ctrl+g to edit" row plus the wraps of the plan file's path; one row at
	// 80 and 160 columns, three at 40 and 36).
	planFooterMaxRows = 3

	// planQuestionMaxRows bounds the rows the question spans once wrapped
	// (two at 80 columns, three at 40 and 36).
	planQuestionMaxRows = 4

	// planDialogMaxRows bounds how far above the question the heading, the
	// plan box's intro and the box's opening rule may sit.
	planDialogMaxRows = 60
)

// parsePlanApproval returns the plan-approval menu the pane lines show, or nil
// when they show none.
func parsePlanApproval(lines []string) *parsedQuestion {
	block := trimTrailingBlankRows(lines)
	menuBottom := planMenuBottom(block)
	if menuBottom < 0 {
		return nil
	}
	labelColumn := planLabelColumn(block[menuBottom])
	if labelColumn < 0 {
		return nil
	}
	// The menu's span runs up from its bottom option over option rows, blanks
	// and the continuations of a wrapped label; the question, drawn at the
	// menu's own indent, ends it.
	top := menuBottom
	for top > 0 {
		row := block[top-1]
		trimmed := strings.TrimSpace(row)
		if trimmed == "" || planOptionRe.MatchString(trimmed) || leadingSpaces(row) >= labelColumn {
			top--
			continue
		}
		break
	}
	q, ok := parsePlanMenu(block[top:menuBottom+1], paneWidth(block))
	if !ok {
		return nil
	}

	// The question is one run of non-blank rows above the span, blanks between
	// them allowed, ending in the plan question however the pane wrapped it.
	qbot := top
	for qbot > 0 && strings.TrimSpace(block[qbot-1]) == "" {
		qbot--
	}
	qtop := qbot
	for qbot-qtop < planQuestionMaxRows && qtop > 0 {
		row := block[qtop-1]
		if strings.TrimSpace(row) == "" || planIsRule(row) {
			break
		}
		qtop--
	}
	if qtop == qbot {
		return nil
	}
	question := joinTrimmedRows(block[qtop:qbot])
	if !strings.HasSuffix(question, planQuestionSuffix) {
		return nil
	}
	q.Question = question

	// The question box's top rule sits above the question, blanks between
	// them allowed; above it stand the plan box and the heading.
	rule := -1
	for i := qtop - 1; i >= 0 && qtop-i <= planDialogMaxRows; i-- {
		if planIsRule(block[i]) {
			rule = i
			break
		}
		if strings.TrimSpace(block[i]) != "" {
			break
		}
	}
	if rule < 0 {
		return nil
	}
	anchor := -1
	for i := rule - 1; i >= 0 && rule-i <= planDialogMaxRows; i-- {
		if strings.TrimSpace(block[i]) == planBoxIntro {
			anchor = i
			break
		}
	}
	if anchor < 0 {
		return nil
	}
	q.Summary = planTitleLine(block, anchor, rule)
	if q.Summary == nil {
		return nil
	}
	// The heading sits above the intro, a blank between them.
	for j := anchor - 1; j >= 0 && anchor-j <= planDialogMaxRows; j-- {
		trimmed := strings.TrimSpace(block[j])
		if trimmed == "" {
			continue
		}
		if trimmed == planHeader {
			q.Header = planHeader
		}
		break
	}
	return q
}

// planMenuBottom returns the index in block, which ends in a non-blank row,
// of the menu's bottom option row, or -1. Scanning up from the pane's bottom:
// the editor footer (bounded rows starting "ctrl+g to edit"; older builds
// draw "ctrl-g"), blanks, and the rows indented past the menu (the focused
// option's description, the footer's wraps) pass; the first option row ends
// the scan, and any other row the pane holds below the menu — output, a
// composer — makes it history, not a live menu.
func planMenuBottom(block []string) int {
	footer := 0
	for i := len(block) - 1; i >= 0; i-- {
		trimmed := strings.TrimSpace(block[i])
		if trimmed == "" {
			continue
		}
		if footer < planFooterMaxRows &&
			(strings.HasPrefix(trimmed, "ctrl+g to edit") || strings.HasPrefix(trimmed, "ctrl-g to edit")) {
			footer++
			continue
		}
		if planOptionRe.MatchString(trimmed) {
			return i
		}
		if leadingSpaces(block[i]) >= 3 {
			continue
		}
		return -1
	}
	return -1
}

// planLabelColumn returns the column the option row's label starts in, from
// which its wrapped continuations hang, or -1 when row is no option row.
func planLabelColumn(row string) int {
	trimmed := strings.TrimLeft(row, " ")
	m := planOptionRe.FindStringSubmatch(trimmed)
	if m == nil {
		return -1
	}
	indent := utf8.RuneCountInString(row) - utf8.RuneCountInString(trimmed)
	return indent + utf8.RuneCountInString(m[1]) + utf8.RuneCountInString(m[2]) + len(". ")
}

// parsePlanMenu reads the menu's span: options numbered consecutively from 1,
// at most one carrying the cursor, an option's label continued on a following
// row only when that option's drawn row overflowed the pane (width, from the
// pane's rules; the unwrapMarkedLines rule). Any other row between the
// options is no plan menu.
func parsePlanMenu(span []string, width int) (*parsedQuestion, bool) {
	q := &parsedQuestion{}
	var prevRow string
	for _, raw := range span {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			prevRow = ""
			continue
		}
		if m := planOptionRe.FindStringSubmatch(trimmed); m != nil {
			number, err := strconv.Atoi(m[2])
			if err != nil || number != len(q.Choices)+1 {
				return nil, false
			}
			label := strings.TrimSpace(m[3])
			if m[1] != "" {
				if q.Focused != "" {
					return nil, false
				}
				q.Focused = label
			}
			q.Choices = append(q.Choices, label)
			q.Numbers = append(q.Numbers, number)
			prevRow = strings.TrimRight(raw, " ")
			continue
		}
		if prevRow == "" {
			return nil, false
		}
		firstWord := trimmed
		if i := strings.IndexByte(trimmed, ' '); i >= 0 {
			firstWord = trimmed[:i]
		}
		if utf8.RuneCountInString(prevRow)+1+utf8.RuneCountInString(firstWord) <= width {
			return nil, false
		}
		q.Choices[len(q.Choices)-1] += " " + trimmed
		prevRow = strings.TrimRight(raw, " ")
	}
	if len(q.Choices) < 2 {
		return nil, false
	}
	q.Decline = q.Numbers[len(q.Numbers)-1]
	return q, true
}

// planTitleLine returns the plan's title line — the first content row of the
// plan box under its opening rule below anchor, with the pane's wraps of it
// rejoined — as the menu's one Summary entry, or nil when the box under the
// intro holds no content before rule, the question box's top.
func planTitleLine(block []string, anchor, rule int) []string {
	open := -1
	for i := anchor + 1; i < rule; i++ {
		if planIsRule(block[i]) {
			open = i
			break
		}
	}
	if open < 0 {
		return nil
	}
	// The box's rule spans the pane; its content starts one column in and
	// wraps three short of the rule (measured on 2.1.328 captures at 80 and
	// 160 columns).
	boxWidth := utf8.RuneCountInString(strings.TrimRight(block[open], " ")) - 3
	i := open + 1
	for i < rule && (strings.TrimSpace(block[i]) == "" || planIsRule(block[i])) {
		i++
	}
	if i >= rule {
		return nil
	}
	title := strings.TrimSpace(block[i])
	prevRow := strings.TrimRight(block[i], " ")
	for j := i + 1; j < rule; j++ {
		if strings.TrimSpace(block[j]) == "" || planIsRule(block[j]) {
			break
		}
		row := strings.TrimSpace(block[j])
		firstWord := row
		if k := strings.IndexByte(row, ' '); k >= 0 {
			firstWord = row[:k]
		}
		if boxWidth <= 0 || utf8.RuneCountInString(prevRow)+1+utf8.RuneCountInString(firstWord) <= boxWidth {
			break
		}
		title += " " + row
		prevRow = strings.TrimRight(block[j], " ")
	}
	return []string{title}
}

// planIsRule reports whether row is a dialog's ─ or ⌂ rule, drawn across the
// pane.
func planIsRule(row string) bool {
	trimmed := strings.TrimSpace(row)
	return utf8.RuneCountInString(trimmed) >= 10 && strings.Trim(trimmed, "─╌") == ""
}
