package tmux

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// Pane rows from Claude Code 2.1.296 in the GC tmux runtime (80 columns),
// taken live: a Claude session asked to start `sleep 90 && touch <file>` with
// run_in_background and then run `sleep 40` in the foreground, stopped through
// POST /v0/city/{city}/session/{id}/stop. The interrupt ended the turn while
// the background shells kept running. Rows are verbatim with their escape
// sequences removed; the transcript row is the live one.
const (
	claudeInterruptedRow   = "  ⎿  Interrupted · What should Claude do instead?"
	claudeRule             = "────────────────────────────────────────────────────────────────────────────────"
	claudeBusyRow          = "✽ Puttering… (5s · ↓ 398 tokens · thinking)"
	claudeShellsFooter     = "  ⏵⏵ bypass permissions on · %d %s · ← for agents · ↓ to manage"
	claudeBusyShellsFooter = "  ⏵⏵ bypass permissions on · %d %s · esc to interrupt · ← for agents · ↓ t…"
	claudeSelectedFooter   = "  ⏵⏵ bypass permissions on · %d %s · Enter to view tasks"
	claudeIdleFooter       = "  ⏵⏵ bypass permissions on (shift+tab to cycle) · ← for agents"
	claudeListHint         = "  ↑/↓ to select · Enter to view · x to stop · Esc to close"
	claudeEmptyListHint    = "  ↑/↓ to select · Enter to view · Esc to close"
	claudeDetailsHint      = "  ← to go back · Esc/Enter/Space to close · x to stop"
)

func shellsWord(n int) string {
	if n == 1 {
		return "shell"
	}
	return "shells"
}

// fakeClaudeTaskPane is a tmux executor that plays an interrupted Claude Code
// 2.1.296 pane with background shells running, and its background-task view:
// Down on an empty input box selects the footer's shells entry, Enter then
// opens the view (the one shell's details, or the list), x stops the shell
// under the cursor (and closes the details view), and Escape closes the view.
// Any other key reaches the input box.
type fakeClaudeTaskPane struct {
	mu sync.Mutex

	provider string
	// busyCaptures is how many captures still show the turn running.
	busyCaptures int
	// shells is how many background shells are running.
	shells int
	// draft is the text in the input box.
	draft string
	// placeholder is what an empty input box shows, drawn as Claude draws
	// it: dim, the cursor reverse video on its first letter.
	placeholder string
	// dropX is how many x presses the view drops before it takes one.
	dropX int
	// ignoreX makes the view take no x at all.
	ignoreX bool
	// noTaskView makes Down select nothing.
	noTaskView bool
	// longCommand makes the details view taller than the pane, as a command
	// that wraps to a second row did live: its key hints are cut off.
	longCommand bool

	selected bool
	view     string // "", "list" or "details"
	captures int
	// events is every key ("key:<key>") and literal text ("type:<text>")
	// that reached the pane, and every pause the runtime took
	// ("sleep:<duration>"), in order.
	events []string
	// stray is every key that reached the input box instead of the view.
	stray []string
}

func newFakeClaudeTaskPane(shells int) *fakeClaudeTaskPane {
	return &fakeClaudeTaskPane{provider: "claude", shells: shells}
}

func (f *fakeClaudeTaskPane) render() []string {
	lines := []string{"  Ran 3 shell commands", claudeInterruptedRow, ""}
	busy := f.captures <= f.busyCaptures
	if busy {
		lines = append(lines, claudeBusyRow)
	}
	switch f.view {
	case "list":
		lines = append(lines, claudeRule, "  Background")
		if f.shells == 0 {
			return append(lines, "  No tasks currently running", "", claudeEmptyListHint)
		}
		lines = append(lines, fmt.Sprintf("  %d active %s", f.shells, shellsWord(f.shells)), "")
		for i := f.shells - 1; i >= 0; i-- {
			cursor := "  "
			if i == f.shells-1 {
				cursor = "❯ "
			}
			lines = append(lines, fmt.Sprintf("  %s● sleep 90 && touch /tmp/cbg-%d   running", cursor, i))
		}
		return append(lines, claudeListHint)
	case "details":
		if f.longCommand {
			return append(lines, claudeRule, "  Shell details", "", "  Status:   running", "  Runtime:  2s",
				"  Command:  sleep 25 && printf finished > /home/tester/staging/qualification",
				"            /lifecycle-claude-interrupt-e6e8ad4f/artifact.txt", "", "  Output:", "  No output available")
		}
		return append(lines, claudeRule, "  Shell details", "", "  Status:   running", "  Runtime:  6s",
			"  Command:  sleep 90 && touch /tmp/cbg-0", "", "  Output:", "  No output available", "", claudeDetailsHint)
	}
	box := f.draft
	if box == "" {
		box = f.placeholder
	}
	lines = append(lines, claudeRule, "❯ "+box, claudeRule)
	switch {
	case f.shells > 0 && busy:
		return append(lines, fmt.Sprintf(claudeBusyShellsFooter, f.shells, shellsWord(f.shells)))
	case f.shells > 0 && f.selected:
		return append(lines, fmt.Sprintf(claudeSelectedFooter, f.shells, shellsWord(f.shells)))
	case f.shells > 0:
		return append(lines, fmt.Sprintf(claudeShellsFooter, f.shells, shellsWord(f.shells)))
	}
	return append(lines, claudeIdleFooter)
}

func (f *fakeClaudeTaskPane) execute(args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row, ok := fakeAgentPaneRow(args); ok {
		return row, nil
	}
	switch tmuxSubcommand(args) {
	case "show-environment":
		if slices.Contains(args, "GC_PROVIDER") {
			return "GC_PROVIDER=" + f.provider, nil
		}
		return "", fmt.Errorf("unknown variable")
	case "display-message":
		if slices.Contains(args, "#{pane_in_mode}") {
			return "0", nil
		}
		return "", nil
	case "capture-pane":
		f.captures++
		return strings.Join(f.render(), "\n"), nil
	case "send-keys":
		f.sendKeys(args)
	}
	return "", nil
}

func (f *fakeClaudeTaskPane) executeCtx(_ context.Context, args []string) (string, error) {
	return f.execute(args)
}

func (f *fakeClaudeTaskPane) sendKeys(args []string) {
	i := slices.Index(args, "send-keys")
	literal := false
	var keys []string
	for i++; i < len(args); i++ {
		switch args[i] {
		case "-t":
			i++
		case "-l":
			literal = true
		case "-X":
			return // copy-mode command, not input
		default:
			keys = append(keys, args[i])
		}
	}
	if literal {
		text := strings.Join(keys, " ")
		f.events = append(f.events, "type:"+text)
		f.stray = append(f.stray, text)
		f.draft += text
		return
	}
	for _, key := range keys {
		f.events = append(f.events, "key:"+key)
		f.press(key)
	}
}

func (f *fakeClaudeTaskPane) press(key string) {
	if f.view != "" {
		switch key {
		case "x":
			if f.ignoreX || f.shells == 0 {
				return
			}
			if f.dropX > 0 {
				f.dropX--
				return
			}
			f.shells--
			if f.view == "details" {
				f.view, f.selected = "", false
			}
		case "Escape":
			f.view, f.selected = "", false
		}
		return
	}
	switch {
	case key == "Down" && f.draft == "" && f.shells > 0 && !f.noTaskView:
		f.selected = true
	case key == "Enter" && f.selected:
		f.view = "list"
		if f.shells == 1 {
			f.view = "details"
		}
	default:
		f.stray = append(f.stray, key)
	}
}

func (f *fakeClaudeTaskPane) sleep(_ context.Context, d time.Duration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, "sleep:"+d.String())
	return nil
}

// keys returns what was pressed or typed, without the pauses.
func (f *fakeClaudeTaskPane) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var got []string
	for _, event := range f.events {
		if !strings.HasPrefix(event, "sleep:") {
			got = append(got, event)
		}
	}
	return got
}

func newClaudeStopTmux(pane *fakeClaudeTaskPane) *Tmux {
	tm := NewTmux()
	tm.exec = pane
	tm.backgroundStopSleep = pane.sleep
	return tm
}

// TestClaudeStopBackgroundWorkStopsBackgroundShells is the live defect: the
// stop ended the Claude turn, but the commands it had started in the
// background kept running, and a completion notice started another turn.
// StopBackgroundWork opens Claude's background-task view from the idle input
// box, stops each listed shell, and closes the view.
func TestClaudeStopBackgroundWorkStopsBackgroundShells(t *testing.T) {
	pane := newFakeClaudeTaskPane(2)
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-a"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x", "key:x", "key:Escape"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the interrupted Claude pane = %q, want %q: the interrupt left its background shells running", got, want)
	}
	if pane.shells != 0 || pane.view != "" || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, view %q, keys in the input box %q; want 0, closed, none", pane.shells, pane.view, pane.stray)
	}
}

// TestClaudeStopBackgroundWorkStopsTheOneShellFromItsDetails: with one shell
// Enter opens its details, and x there stops it and closes the view, so no
// Escape follows.
func TestClaudeStopBackgroundWorkStopsTheOneShellFromItsDetails(t *testing.T) {
	pane := newFakeClaudeTaskPane(1)
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-b"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the Claude pane = %q, want %q", got, want)
	}
	if pane.shells != 0 || pane.view != "" || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, view %q, keys in the input box %q; want 0, closed, none", pane.shells, pane.view, pane.stray)
	}
}

// TestClaudeStopBackgroundWorkStopsAShellWhoseDetailsOverflowThePane is the
// live failure of the first version: in GC's 24-row pane the details of a
// command that wrapped to two rows pushed the view's key hints off screen,
// the view was read as not open, and the shell kept running. The view is
// read from its heading.
func TestClaudeStopBackgroundWorkStopsAShellWhoseDetailsOverflowThePane(t *testing.T) {
	pane := newFakeClaudeTaskPane(1)
	pane.longCommand = true
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-i"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the Claude pane = %q, want %q", got, want)
	}
	if pane.shells != 0 || pane.view != "" || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, view %q, keys in the input box %q; want 0, closed, none", pane.shells, pane.view, pane.stray)
	}
}

// TestClaudeStopBackgroundWorkPressesAgainForADroppedStop: live, the view did
// not take an x that arrived while it redrew after the previous stop. A shell
// still listed after the settle gets another x.
func TestClaudeStopBackgroundWorkPressesAgainForADroppedStop(t *testing.T) {
	pane := newFakeClaudeTaskPane(2)
	pane.dropX = 1
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-c"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x", "key:x", "key:x", "key:Escape"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the Claude pane = %q, want %q", got, want)
	}
	if pane.shells != 0 || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, keys in the input box %q; want 0, none", pane.shells, pane.stray)
	}
}

// TestClaudeStopBackgroundWorkSendsNothingWithoutBackgroundShells: an
// interrupted turn that left no background shell running gets no keys.
func TestClaudeStopBackgroundWorkSendsNothingWithoutBackgroundShells(t *testing.T) {
	pane := newFakeClaudeTaskPane(0)
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-d"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got := pane.keys(); len(got) != 0 {
		t.Fatalf("keys reaching a Claude pane with no background shell = %q, want none", got)
	}
}

// TestClaudeStopBackgroundWorkLeavesADraftAlone: Down in an input box that
// holds text moves through the text instead of selecting the footer, so a
// draft gets no keys and the background shells keep running.
func TestClaudeStopBackgroundWorkLeavesADraftAlone(t *testing.T) {
	pane := newFakeClaudeTaskPane(1)
	pane.draft = "a note someone is typing"
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-e"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got := pane.keys(); len(got) != 0 {
		t.Fatalf("keys reaching a Claude input box holding a draft = %q, want none", got)
	}
}

// TestClaudeStopBackgroundWorkReadsThePlaceholderUnderTheCursorAsEmpty: an
// idle input box shows Claude's start-up placeholder dim, with the cursor
// drawn reverse video on its first letter. The box is empty, so the stop
// opens the background-task view and stops the shell, as it does for a bare
// cursor, rather than reading the cursor's letter as a draft and leaving the
// shell running.
func TestClaudeStopBackgroundWorkReadsThePlaceholderUnderTheCursorAsEmpty(t *testing.T) {
	pane := newFakeClaudeTaskPane(1)
	pane.placeholder = "\x1b[7mT\x1b[0;2mry \"write a test for <filepath>\""
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-p"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching a Claude input box showing its placeholder = %q, want %q", got, want)
	}
	if pane.shells != 0 || pane.view != "" || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, view %q, keys in the input box %q; want 0, closed, none", pane.shells, pane.view, pane.stray)
	}
}

// TestClaudeStopBackgroundWorkWaitsOutTheBusyTurn: the footer reports the
// shells while the turn still runs, but the view is opened only once the pane
// reads idle.
func TestClaudeStopBackgroundWorkWaitsOutTheBusyTurn(t *testing.T) {
	pane := newFakeClaudeTaskPane(1)
	pane.busyCaptures = 2
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-f"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down", "key:Enter", "key:x"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the Claude pane = %q, want %q", got, want)
	}
	if pane.captures <= pane.busyCaptures+1 {
		t.Fatalf("captures = %d, want the busy captures waited out first", pane.captures)
	}
}

// TestClaudeStopBackgroundWorkSendsNoStopWithoutTheTaskView: when Down does
// not select the footer's shells entry, no Enter or x follows: either would
// reach the input box.
func TestClaudeStopBackgroundWorkSendsNoStopWithoutTheTaskView(t *testing.T) {
	pane := newFakeClaudeTaskPane(2)
	pane.noTaskView = true
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-g"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	if got, want := pane.keys(), []string{"key:Down"}; !slices.Equal(got, want) {
		t.Fatalf("keys reaching the Claude pane = %q, want %q", got, want)
	}
	if pane.shells != 2 {
		t.Fatalf("shells = %d, want the fake's 2 still running", pane.shells)
	}
}

// TestClaudeStopBackgroundWorkBoundsTheStopsOfShellsThatKeepRunning: a view
// that takes no x gets a bounded number of them, is closed, and the stop
// still succeeds (the turn is over; the runtime logs what is left).
func TestClaudeStopBackgroundWorkBoundsTheStopsOfShellsThatKeepRunning(t *testing.T) {
	pane := newFakeClaudeTaskPane(2)
	pane.ignoreX = true
	tm := newClaudeStopTmux(pane)

	if err := tm.StopBackgroundWork(context.Background(), "claude-bg-stop-h"); err != nil {
		t.Fatalf("StopBackgroundWork: %v", err)
	}
	keys := pane.keys()
	if got, want := slices.Index(keys, "key:Escape"), len(keys)-1; got != want {
		t.Fatalf("keys = %q, want the view closed last", keys)
	}
	if got, want := strings.Count(strings.Join(keys, " "), "key:x"), 2+claudeTaskStopExtraPresses; got != want {
		t.Fatalf("x presses = %d, want %d (the shells plus the bound)", got, want)
	}
	if pane.shells != 2 || pane.view != "" || len(pane.stray) != 0 {
		t.Fatalf("after the stop: shells %d, view %q, keys in the input box %q; want 2, closed, none", pane.shells, pane.view, pane.stray)
	}
}

// TestClaudePaneReportsBackgroundShells pins where the count is read: in the
// footer under the live input box, not in the transcript.
func TestClaudePaneReportsBackgroundShells(t *testing.T) {
	box := []string{claudeRule, "❯ ", claudeRule}
	withFooter := func(footer string) []string {
		return append(append([]string{"  Ran 3 shell commands", claudeInterruptedRow, ""}, box...), footer)
	}
	for _, tc := range []struct {
		name     string
		lines    []string
		shells   int
		readable bool
	}{
		{"live interrupted pane", withFooter(fmt.Sprintf(claudeShellsFooter, 2, "shells")), 2, true},
		{"one shell", withFooter(fmt.Sprintf(claudeShellsFooter, 1, "shell")), 1, true},
		{"entry selected", withFooter(fmt.Sprintf(claudeSelectedFooter, 2, "shells")), 2, true},
		{"busy footer cut to the pane width", withFooter(fmt.Sprintf(claudeBusyShellsFooter, 1, "shell")), 1, true},
		{"no permission mode before the entry", withFooter("  3 shells · ? for shortcuts"), 3, true},
		{"after the shells stopped", withFooter(claudeIdleFooter), 0, true},
		{"transcript mentions shells", append([]string{"● 2 shells · still running, as you asked"}, withFooter(claudeIdleFooter)...), 0, true},
		{"no input box on screen", []string{"  Ran 3 shell commands", claudeInterruptedRow}, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shells, readable := claudePaneReportsBackgroundShells(tc.lines)
			if shells != tc.shells || readable != tc.readable {
				t.Fatalf("claudePaneReportsBackgroundShells = (%d, %t), want (%d, %t)", shells, readable, tc.shells, tc.readable)
			}
		})
	}
}

// TestReadClaudeTaskView pins the view's reading: open only while its heading
// is below any input box, x offered when the hints say so or are cut off
// while a shell runs, and the running count from the list heading or the
// details' status.
func TestReadClaudeTaskView(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shell int
		view  string
		long  bool
		want  claudeTaskView
	}{
		{"list of two", 2, "list", false, claudeTaskView{open: true, canStop: true, running: 2}},
		{"details of one", 1, "details", false, claudeTaskView{open: true, canStop: true, running: 1}},
		{"details with the hints below the pane", 1, "details", true, claudeTaskView{open: true, canStop: true, running: 1}},
		{"list emptied", 0, "list", false, claudeTaskView{open: true}},
		{"closed", 2, "", false, claudeTaskView{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := newFakeClaudeTaskPane(tc.shell)
			pane.captures = 1
			pane.view = tc.view
			pane.longCommand = tc.long
			if got := readClaudeTaskView(pane.render()); got != tc.want {
				t.Fatalf("readClaudeTaskView = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// claudeCapture reads one screen of testdata/claude-background as
// captureInputLines would return it. The 2.1.357-* files are `tmux capture-pane
// -p -e -J` of a real Claude Code 2.1.357 in an 80x24 pane, driven by a local
// mock of the Messages API (only the header's project path is replaced); the
// background-* files are the plain captures of the same report.
func claudeCapture(t testing.TB, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-background", name+".txt"))
	if err != nil {
		t.Fatalf("reading the capture: %v", err)
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		lines[i] = stripDimText(line)
	}
	return lines
}

// TestClaudeBackgroundMatchersReadCaptures: Claude Code 2.1.355 reworded its
// background-task screens ("enter to view tasks", a one-shell view titled with
// the command's description, "2 shells" for "2 active shells", lower-case key
// hints), and gc, reading the old words, left the shells running.
func TestClaudeBackgroundMatchersReadCaptures(t *testing.T) {
	stoppable := func(running int) claudeTaskView {
		return claudeTaskView{open: true, canStop: true, running: running}
	}
	for _, tc := range []struct {
		capture  string
		offers   bool
		view     claudeTaskView
		shells   int
		readable bool
	}{
		{capture: "2.1.357-idle-one", shells: 1, readable: true},
		{capture: "2.1.357-idle-two", shells: 2, readable: true},
		{capture: "2.1.357-selected-one", offers: true, shells: 1, readable: true},
		{capture: "2.1.357-selected-two", offers: true, shells: 2, readable: true},
		{capture: "background-selected-2.1.357-80x24", offers: true, shells: 1, readable: true},
		{capture: "2.1.357-view-one", view: stoppable(1)},
		{capture: "background-view-2.1.357-80x24", view: stoppable(1)},
		// The title wraps, so "shell" is not the second row under the rule.
		{capture: "2.1.357-view-long-description", view: stoppable(1)},
		// Without a description the title is the command, cut off.
		{capture: "2.1.357-view-no-description", view: stoppable(1)},
		{capture: "2.1.357-list-two", view: stoppable(2)},
		{capture: "2.1.357-list-one", view: stoppable(1)},
		{capture: "2.1.357-list-empty", view: claudeTaskView{open: true}},
		{capture: "2.1.357-after-one", readable: true},
		{capture: "2.1.357-closed", readable: true},
	} {
		t.Run(tc.capture, func(t *testing.T) {
			lines := claudeCapture(t, tc.capture)
			if got := claudeFooterOffersTaskView(lines); got != tc.offers {
				t.Errorf("claudeFooterOffersTaskView = %t, want %t", got, tc.offers)
			}
			if got := readClaudeTaskView(lines); got != tc.view {
				t.Errorf("readClaudeTaskView = %+v, want %+v", got, tc.view)
			}
			shells, readable := claudePaneReportsBackgroundShells(lines)
			if shells != tc.shells || readable != tc.readable {
				t.Errorf("claudePaneReportsBackgroundShells = (%d, %t), want (%d, %t)", shells, readable, tc.shells, tc.readable)
			}
		})
	}
}

// TestReadClaudeTaskViewOfOneShell pins what makes a screen the view of one
// shell, whose title is free text: under a rule, a title, a "shell" row and
// then the "Status:" row. A screen with less is not the view, so no x is sent
// to it.
func TestReadClaudeTaskViewOfOneShell(t *testing.T) {
	open := claudeTaskView{open: true, canStop: true, running: 1}
	view := func(rows ...string) []string {
		return append([]string{"  Ran 1 shell command", claudeRule}, rows...)
	}
	for _, tc := range []struct {
		name  string
		lines []string
		want  claudeTaskView
	}{
		{
			"hints below the pane",
			view("  Wait in the background", "  shell", "", "  Status:   running", "  Command:  sleep 40"),
			open,
		},
		{
			"output draws its own rule",
			view("  Build", "  shell", "", "  Status:   running", "  Command:  make", "", "  Output",
				"  "+claudeRule, "  ok"),
			open,
		},
		{"no title", view("  shell", "", "  Status:   running"), claudeTaskView{}},
		{"no shell row", view("  Wait in the background", "", "  Status:   running"), claudeTaskView{}},
		{"no status row", view("  Wait in the background", "  shell", "", "  Command:  sleep 40"), claudeTaskView{}},
		{"status not next", view("  Which one?", "  shell", "  zsh", "  Status:   running"), claudeTaskView{}},
		{"no rule", []string{"  Wait in the background", "  shell", "", "  Status:   running"}, claudeTaskView{}},
		{
			"quoted above the input box",
			view("  Wait in the background", "  shell", "", "  Status:   running", claudeRule, "❯ ", claudeRule,
				claudeIdleFooter),
			claudeTaskView{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readClaudeTaskView(tc.lines); got != tc.want {
				t.Fatalf("readClaudeTaskView = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// claudeReplayPane is a tmux executor that replays the captured screens of
// Claude Code 2.1.357: each key moves to the screen it brought up live. A key
// with no such move on the current screen is recorded as stray.
type claudeReplayPane struct {
	t *testing.T

	mu     sync.Mutex
	screen string
	keys   []string
	stray  []string
}

// claudeReplayMoves maps a screen and a key to the screen Claude showed next.
var claudeReplayMoves = map[string]map[string]string{
	"idle-one":     {"Down": "selected-one"},
	"selected-one": {"Enter": "view-one"},
	"view-one":     {"x": "after-one"},
	"idle-two":     {"Down": "selected-two"},
	"selected-two": {"Enter": "list-two"},
	"list-two":     {"x": "list-one"},
	"list-one":     {"x": "list-empty"},
	"list-empty":   {"Escape": "closed"},
}

func (f *claudeReplayPane) execute(args []string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if row, ok := fakeAgentPaneRow(args); ok {
		return row, nil
	}
	switch tmuxSubcommand(args) {
	case "show-environment":
		if slices.Contains(args, "GC_PROVIDER") {
			return "GC_PROVIDER=claude", nil
		}
		return "", fmt.Errorf("unknown variable")
	case "display-message":
		if slices.Contains(args, "#{pane_in_mode}") {
			return "0", nil
		}
	case "capture-pane":
		data, err := os.ReadFile(filepath.Join("testdata", "claude-background", "2.1.357-"+f.screen+".txt"))
		if err != nil {
			f.t.Errorf("reading the capture: %v", err)
		}
		return string(data), err
	case "send-keys":
		key := args[len(args)-1]
		f.keys = append(f.keys, key)
		if next, ok := claudeReplayMoves[f.screen][key]; ok {
			f.screen = next
		} else {
			f.stray = append(f.stray, key)
		}
	}
	return "", nil
}

func (f *claudeReplayPane) executeCtx(_ context.Context, args []string) (string, error) {
	return f.execute(args)
}

// TestClaudeStopBackgroundWorkStopsShellsOnClaude2_1_357 runs the stop over
// the captured 2.1.357 screens, for one shell (its own view) and for two (the
// list).
func TestClaudeStopBackgroundWorkStopsShellsOnClaude2_1_357(t *testing.T) {
	for _, tc := range []struct {
		session, start, end string
		keys                []string
	}{
		{"claude-bg-stop-357-one", "idle-one", "after-one", []string{"Down", "Enter", "x"}},
		{"claude-bg-stop-357-two", "idle-two", "closed", []string{"Down", "Enter", "x", "x", "Escape"}},
	} {
		t.Run(tc.start, func(t *testing.T) {
			pane := &claudeReplayPane{t: t, screen: tc.start}
			tm := NewTmux()
			tm.exec = pane
			tm.backgroundStopSleep = func(context.Context, time.Duration) error { return nil }

			if err := tm.StopBackgroundWork(context.Background(), tc.session); err != nil {
				t.Fatalf("StopBackgroundWork: %v", err)
			}
			if !slices.Equal(pane.keys, tc.keys) || len(pane.stray) != 0 || pane.screen != tc.end {
				t.Fatalf("keys %q (stray %q) ending on %q, want %q ending on %q", pane.keys, pane.stray, pane.screen, tc.keys, tc.end)
			}
		})
	}
}
