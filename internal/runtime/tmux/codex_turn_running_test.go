package tmux

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// codexStaleWorkingFixture is the bottom of a live codex-cli 0.162.1 pane
// (BB live E2E approvals.repeated, session ble-31, a 120-row capture at the
// queued submit): the approved command ran and the turn ended, and the live
// composer at the bottom is idle, but the scrollback still holds the bottom
// pane Codex drew before the approval overlay, "• Working (5s • esc to
// interrupt)" and its composer included. Every queued delivery read that row
// as a running turn: 70 attempts, about every 16s for 19 minutes, each
// "nudge deferred: session is busy", while the rollout said idle.
const codexStaleWorkingFixture = "idle-after-approve-stale-working-scrollback-0.162.1.txt"

// codexStaticPane is a tmux executor for a Codex pane whose capture is
// always screen.
type codexStaticPane struct {
	screen string
	keys   [][]string
}

func (f *codexStaticPane) execute(args []string) (string, error) {
	if row, ok := fakeAgentPaneRow(args); ok {
		return row, nil
	}
	switch tmuxSubcommand(args) {
	case "send-keys", "paste-buffer":
		f.keys = append(f.keys, slices.Clone(args))
	case "show-environment":
		if slices.Contains(args, "GC_PROVIDER") {
			return "GC_PROVIDER=codex", nil
		}
		return "", errors.New("unknown variable")
	case "display-message":
		return "0", nil
	case "capture-pane":
		return f.screen, nil
	}
	return "", nil
}

func (f *codexStaticPane) executeCtx(_ context.Context, args []string) (string, error) {
	return f.execute(args)
}

// An idle Codex composer is not a running turn because an earlier turn's
// Working row is still in the scrollback: the Escape-led submit is neither
// refused nor held waiting for the composer.
func TestIdleCodexComposerWithAStaleWorkingRowIsNotBusy(t *testing.T) {
	tm := NewTmux()
	tm.exec = &codexStaticPane{screen: readCodexApprovalFixture(t, codexStaleWorkingFixture)}
	tm.cfg.NudgeReadyTimeout = 300 * time.Millisecond

	if err := tm.refuseInterruptingSubmitWhileBusy("lab"); err != nil {
		t.Errorf("refuseInterruptingSubmitWhileBusy = %v, want nil: the live composer is idle", err)
	}
	if err := tm.awaitIdleComposerBeforeTyping("lab", fakeAgentPane("lab"), []string{"Escape", "Enter"}); err != nil {
		t.Errorf("awaitIdleComposerBeforeTyping = %v, want nil: the live composer is idle", err)
	}
}

// The submit itself, end to end, below that scrollback: typed, submitted
// once, and recorded by Codex.
func TestCodexSubmitIsNotHeldByAStaleWorkingRowInTheScrollback(t *testing.T) {
	rows := strings.Split(readCodexApprovalFixture(t, codexStaleWorkingFixture), "\n")
	live := -1
	for i, row := range rows {
		if matchesPromptPrefix(row, codexPromptPrefix) {
			live = i
		}
	}
	pane, err := runCodexTurnNudge(t, "codex-submit-stale-working", func(p *codexTurnPane) {
		p.scrollback = rows[:live] // the fake draws its own live screen below
	})
	if err != nil {
		t.Fatalf("NudgeSession = %v, want nil", err)
	}
	recorded, aborted, events := pane.snapshot()
	if aborted != 0 || !slices.Equal(recorded, []string{codexTurnMarker}) {
		t.Fatalf("Codex recorded %q (aborted %d; events %q), want the submitted message once", recorded, aborted, events)
	}
}

// The live turn reading the claim backstops ask for (runtime.TurnRunningProvider)
// is the nudge guard's own: an idle Codex composer under an earlier turn's
// Working row runs no turn, though SnapshotIdle, which counts an indicator
// anywhere in the capture, reads that pane busy; a Working row right above
// the live composer is a running turn.
func TestTurnRunningReadsTheLiveComposer(t *testing.T) {
	tm := NewTmux()
	p := &Provider{tm: tm}
	tm.exec = &codexStaticPane{screen: readCodexApprovalFixture(t, codexStaleWorkingFixture)}
	if running, err := p.TurnRunning("lab"); err != nil || running {
		t.Errorf("TurnRunning under a stale Working row = %v, %v; want false, nil: the live composer is idle", running, err)
	}
	if idle, err := tm.SnapshotIdle("lab"); err != nil || idle {
		t.Errorf("SnapshotIdle under a stale Working row = %v, %v; want the capture scan's busy reading, false, nil", idle, err)
	}
	tm.exec = &codexStaticPane{screen: strings.Join(codexWorkingWithBackgroundTerminalPane, "\n")}
	if running, err := p.TurnRunning("lab"); err != nil || !running {
		t.Errorf("TurnRunning with a Working row above the live composer = %v, %v; want true, nil", running, err)
	}
}

func TestPaneShowsRunningTurn(t *testing.T) {
	split := func(s string) []string { return strings.Split(s, "\n") }
	idle := split(readCodexApprovalFixture(t, "idle-after-deny-0.162.1-80x24.txt"))
	longQueue := []string{"• Working (1s • esc to interrupt)", "", "• Queued follow-up inputs"}
	for range 20 {
		longQueue = append(longQueue, "  queued continuation")
	}
	longQueue = append(longQueue, "", "› Ask Codex to do anything")
	for _, tc := range []struct {
		name   string
		family string
		lines  []string
		want   bool
	}{
		{"codex queued footer separates the working row from the composer", "codex", split(readCodexApprovalFixture(t, "busy-queued-follow-up-0.180.0-120x40.txt")), true},
		{"codex framed working row", "codex", split(readCodexApprovalFixture(t, "framed-running-0.180.0-80x24.txt")), true},
		{"codex framed status above a tall blank gap", "codex", []string{"• Starting servers (0s • esc to interrupt)", "", "", "", strings.Repeat("─", 40), "› Ask Codex to do anything", strings.Repeat("─", 40), "  gpt-6.1-sol low · ~/work", "  ← for agents · ? for shortcuts"}, true},
		{"codex framed streaming footer", "codex", split(readCodexApprovalFixture(t, "framed-streaming-0.180.0-80x24.txt")), true},
		{"codex framed idle composer", "codex", split(readCodexApprovalFixture(t, "framed-idle-0.180.0-80x24.txt")), false},
		{"codex framed queued follow-up", "codex", split(readCodexApprovalFixture(t, "framed-queued-follow-up-0.180.0-80x24.txt")), true},
		{"codex framed idle composer, stale working row above a blank", "codex", append([]string{"• Working (5s • esc to interrupt)", ""}, split(readCodexApprovalFixture(t, "framed-idle-0.180.0-80x24.txt"))...), false},
		{"codex working row above the composer", "codex", codexWorkingWithBackgroundTerminalPane, true},
		{"codex working row, blank row, composer", "codex", []string{"• Working (1s • esc to interrupt)", "", "› Ask Codex to do anything", "", "  gpt-6.1-sol low · ~/w"}, true},
		{"codex working row with a queued follow-up under it", "codex", []string{"• Working (9s • esc to interrupt)", "  ↳ and then run the tests", "    ⌥ + ↑ edit", "", "› Ask Codex to do anything"}, true},
		{"codex long queued footer", "codex", longQueue, true},
		{"codex multiline queued input", "codex", []string{"• Working (1s • esc to interrupt)", "", "• Queued follow-up inputs", "  ↳ first paragraph", "", "    second paragraph", "", "› Ask Codex to do anything"}, true},
		{"codex queued steering footer", "codex", []string{"• Working (1s • esc to interrupt)", "", "• Messages to be submitted after next tool call (press esc to interrupt and send immediately)", "  ↳ next task", "", "› Ask Codex to do anything"}, true},
		{"codex footer without a running status", "codex", []string{"• Completed", "", "• Queued follow-up inputs", "  ↳ next task", "", "› Ask Codex to do anything"}, false},
		{"codex stale queued footer above a completed response", "codex", []string{"• Working (1s • esc to interrupt)", "", "• Queued follow-up inputs", "  ↳ next task", "", "• Completed", "", "› Ask Codex to do anything"}, false},
		{"codex idle composer", "codex", idle, false},
		{"codex idle composer, stale working row in the scrollback", "codex", split(readCodexApprovalFixture(t, codexStaleWorkingFixture)), false},
		{"codex idle composer under a Claude-spinner-shaped tool row", "codex", append([]string{"• Ran ./fetch-fixtures.sh", "  └ fetched 14 files (2s · 3.1 MB)", ""}, idle...), false},
		{"codex idle composer right under a Claude spinner row", "codex", []string{"✻ Thinking… (12s · ↓ 1.2k tokens)", "", "› Ask Codex to do anything"}, false},
		{"codex with no composer on screen", "codex", []string{"• Working (3s • esc to interrupt)"}, true},
		{"claude keeps every indicator", "claude", []string{"✻ Thinking… (12s · ↓ 1.2k tokens)", "", "❯ "}, true},
	} {
		if got := paneShowsRunningTurn(tc.lines, tc.family); got != tc.want {
			t.Errorf("%s: paneShowsRunningTurn = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A Tab-queued follow-up is a separate footer block in Codex 0.180.0. Its
// blank separator must not let a nudge send Escape into the running turn.
func TestCodexQueuedFollowUpDefersWithoutSendingEscape(t *testing.T) {
	const session = "codex-queued-follow-up"
	t.Cleanup(func() { sessionNudgeLocks.Delete(session) })
	synctest.Test(t, func(t *testing.T) {
		pane := &codexStaticPane{screen: readCodexApprovalFixture(t, "busy-queued-follow-up-0.180.0-120x40.txt")}
		tm := NewTmux()
		tm.exec = pane
		tm.cfg.NudgeReadyTimeout = time.Second
		err := tm.NudgeSession(session, "deferred reminder")
		if !errors.Is(err, runtime.ErrSessionBusy) {
			t.Fatalf("NudgeSession = %v, want runtime.ErrSessionBusy", err)
		}
		if len(pane.keys) != 0 {
			t.Fatalf("busy Codex received keys %q, want none", pane.keys)
		}
	})
}

// Codex 0.180.0 draws a U+2500 rule on the rows touching the composer when
// color is on. The status row sits above a blank behind that rule, and a
// streaming answer has no status row: only the footer under the composer
// says "esc to interrupt". Either shape is a running turn, so the nudge
// sends no Escape.
func TestCodexComposerFrameDefersWithoutSendingEscape(t *testing.T) {
	for _, tc := range []struct {
		session string
		screen  string
	}{
		{"codex-frame-running", "framed-running-0.180.0-80x24.txt"},
		{"codex-frame-streaming", "framed-streaming-0.180.0-80x24.txt"},
	} {
		t.Run(tc.session, func(t *testing.T) {
			t.Cleanup(func() { sessionNudgeLocks.Delete(tc.session) })
			synctest.Test(t, func(t *testing.T) {
				pane := &codexStaticPane{screen: readCodexApprovalFixture(t, tc.screen)}
				tm := NewTmux()
				tm.exec = pane
				tm.cfg.NudgeReadyTimeout = time.Second
				err := tm.NudgeSession(tc.session, "deferred reminder")
				if !errors.Is(err, runtime.ErrSessionBusy) {
					t.Fatalf("NudgeSession = %v, want runtime.ErrSessionBusy", err)
				}
				if len(pane.keys) != 0 {
					t.Fatalf("busy Codex received keys %q, want none", pane.keys)
				}
			})
		})
	}

	// The fake pane draws the same frame. While the Working row is still
	// hidden, the footer is the only "esc to interrupt" on screen.
	pane, err := runCodexTurnNudge(t, "codex-frame-streaming-fake", func(p *codexTurnPane) {
		p.frame = true
		p.startEarlierTurn(time.Hour)
		p.busyHiddenFor = time.Hour
	})
	if !errors.Is(err, runtime.ErrSessionBusy) {
		t.Fatalf("streaming NudgeSession = %v, want runtime.ErrSessionBusy", err)
	}
	if _, aborted, events := pane.snapshot(); aborted != 0 || len(events) != 0 {
		t.Fatalf("the streaming Codex pane received %q (aborted %d), want nothing typed or pressed", events, aborted)
	}
}

// An idle framed composer still takes the submit: the message is recorded
// once, Escape does not abort a turn, and the composer is left empty.
func TestCodexComposerFrameStillSubmitsWhenIdle(t *testing.T) {
	pane, err := runCodexTurnNudge(t, "codex-frame-idle-submit", func(p *codexTurnPane) {
		p.frame = true
	})
	if err != nil {
		t.Fatalf("NudgeSession = %v, want nil", err)
	}
	recorded, aborted, events := pane.snapshot()
	if aborted != 0 || !slices.Equal(recorded, []string{codexTurnMarker}) {
		t.Fatalf("Codex recorded %q (aborted %d; events %q), want the submitted message once", recorded, aborted, events)
	}
	if draft := pane.composer(); draft != "" {
		t.Fatalf("composer = %q, want it drained", draft)
	}
}

// The frame is a false-idle miss only for the composer-relative turn read
// (paneShowsRunningTurn, and submitStillWaiting through it). The other
// readers do not share it, and SnapshotIdle stays a whole-capture scan: a
// stale "esc to interrupt" in the transcript is not a running turn, and it
// is still not idle.
func TestCodexComposerFrameLeavesTheOtherReads(t *testing.T) {
	split := func(name string) []string {
		return strings.Split(readCodexApprovalFixture(t, name), "\n")
	}
	running := split("framed-running-0.180.0-80x24.txt")
	streaming := split("framed-streaming-0.180.0-80x24.txt")
	idle := split("framed-idle-0.180.0-80x24.txt")
	prefixes := []string{codexPromptPrefix}
	if composerReadyForInput(running, prefixes) || composerReadyForInput(streaming, prefixes) {
		t.Fatal("composerReadyForInput = true on a framed running pane: the busy string is on screen")
	}
	if !composerReadyForInput(idle, prefixes) {
		t.Fatal("composerReadyForInput = false on a framed idle composer")
	}
	for _, lines := range [][]string{running, streaming, idle} {
		drained := slices.Clone(lines)
		for i, line := range drained {
			if matchesPromptPrefix(line, codexPromptPrefix) {
				drained[i] = codexPromptPrefix
			}
		}
		if paneShowsUnsubmittedInput(drained) {
			t.Fatalf("paneShowsUnsubmittedInput = true for an empty composer: %q", drained)
		}
	}

	stale := append([]string{"• Working (5s • esc to interrupt)", ""}, idle...)
	tm := NewTmux()
	p := &Provider{tm: tm}
	tm.exec = &codexStaticPane{screen: strings.Join(stale, "\n")}
	if got, err := p.TurnRunning("lab"); err != nil || got {
		t.Fatalf("TurnRunning with a stale framed Working row = %v, %v; want false, nil", got, err)
	}
	if idleNow, err := tm.SnapshotIdle("lab"); err != nil || idleNow {
		t.Fatalf("SnapshotIdle with a stale Working row = %v, %v; want false, nil", idleNow, err)
	}
	tm.exec = &codexStaticPane{screen: strings.Join(running, "\n")}
	if waiting, err := tm.submitStillWaiting("lab", "codex"); err != nil || waiting {
		t.Fatalf("submitStillWaiting on a framed running turn = %v, %v; want false, nil", waiting, err)
	}
	if idleNow, err := tm.SnapshotIdle("lab"); err != nil || idleNow {
		t.Fatalf("SnapshotIdle on a framed running turn = %v, %v; want false, nil", idleNow, err)
	}
}
