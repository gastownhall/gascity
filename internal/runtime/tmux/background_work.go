package tmux

import (
	"fmt"
	"strings"

	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/sessionlog"
)

// HasBackgroundWork reports whether session's agent has work running outside
// its turn: the background shells Claude Code's footer counts under its input
// box (claudePaneReportsBackgroundShells), or the background terminals Codex's
// status area reports (codexPaneReportsBackgroundTerminals). It implements
// [runtime.BackgroundWorkObserver]; the idle sleep asks it after WaitForIdle
// succeeds, and a fresh cycle's turn boundary read asks it beside the pane's
// idle snapshot, because such a pane shows the ready prompt and no spinner
// while the work it would kill is still running. It reads the same rows the
// explicit stop (StopBackgroundWork) reads, so what the stop would have
// stopped is what holds the sleep, and it sends no keys. A screen without that
// status area or footer returns an error wrapping
// runtime.ErrIdleIndeterminate; sessions that run neither Codex nor Claude
// return runtime.ErrInteractionUnsupported.
func (t *Tmux) HasBackgroundWork(session string) (bool, error) {
	var (
		capture func(target string) ([]string, error)
		report  func(lines []string) (running, readable bool)
		where   string
	)
	switch family := sessionlog.ProviderFamily(t.providerEnv(session)); {
	case family == "codex" || (family != "claude" && t.targetLooksLikeProvider(session, "codex")):
		capture = func(target string) ([]string, error) {
			out, err := t.CaptureVisiblePane(target)
			if err != nil || out == "" {
				return nil, err
			}
			return strings.Split(out, "\n"), nil
		}
		report, where = codexPaneReportsBackgroundTerminals, "Codex status area"
	case family == "claude" || t.targetLooksLikeProvider(session, "claude"):
		capture = t.captureInputLines
		report = func(lines []string) (bool, bool) {
			shells, readable := claudePaneReportsBackgroundShells(lines)
			return shells > 0, readable
		}
		where = "Claude footer"
	default:
		return false, runtime.ErrInteractionUnsupported
	}
	target, err := t.agentPaneTarget(session)
	if err != nil {
		return false, fmt.Errorf("background work of %q: %w", session, err)
	}
	lines, err := capture(target)
	if err != nil {
		return false, fmt.Errorf("background work of %q: reading the pane: %w", session, err)
	}
	running, readable := report(lines)
	if !readable {
		return false, fmt.Errorf("background work of %q: no %s on screen: %w", session, where, runtime.ErrIdleIndeterminate)
	}
	return running, nil
}
