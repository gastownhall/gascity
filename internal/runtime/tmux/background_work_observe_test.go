package tmux

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/runtime"
)

// fakeObservedPane is a tmux executor that shows one screen of a provider's
// pane and fails its captures with captureErr.
type fakeObservedPane struct {
	provider   string
	screen     []string
	captureErr error
	sentKeys   bool
}

func (f *fakeObservedPane) execute(args []string) (string, error) {
	if row, ok := fakeAgentPaneRow(args); ok {
		return row, nil
	}
	switch tmuxSubcommand(args) {
	case "show-environment":
		if slices.Contains(args, "GC_PROVIDER") && f.provider != "" {
			return "GC_PROVIDER=" + f.provider, nil
		}
		return "", fmt.Errorf("unknown variable")
	case "capture-pane":
		return strings.Join(f.screen, "\n"), f.captureErr
	case "send-keys":
		f.sentKeys = true
	}
	return "", nil
}

func (f *fakeObservedPane) executeCtx(_ context.Context, args []string) (string, error) {
	return f.execute(args)
}

// TestTmuxBackgroundWorkRunning pins what reads as background work: the
// shells Claude Code's footer counts and the background terminals Codex's
// status area reports, never the same words in the transcript, nor a
// footer that lists only monitors or agents. A screen without the status
// area is indeterminate; another provider's pane has none to read. The
// read sends no keys.
func TestTmuxBackgroundWorkRunning(t *testing.T) {
	claudeBox := []string{claudeRule, "❯ ", claudeRule}
	claude := func(above []string, footer string) []string {
		return append(append(append([]string(nil), above...), claudeBox...), footer)
	}
	codexAfterStop := []string{
		"• Stopping all background terminals.",
		"› Ask Codex to do anything",
		"  GPT-6-Luna medium · ~/staging/stock-lab/fresh1 · Run foreground shell command",
	}
	capture := errors.New("capture-pane: server exited")
	for _, tc := range []struct {
		name    string
		pane    fakeObservedPane
		running bool
		wantErr error
	}{
		{"claude footer counts shells", fakeObservedPane{provider: "claude", screen: claude(nil, fmt.Sprintf(claudeShellsFooter, 2, "shells"))}, true, nil},
		{"claude footer counts one shell while busy", fakeObservedPane{provider: "claude", screen: claude([]string{claudeBusyRow}, fmt.Sprintf(claudeBusyShellsFooter, 1, "shell"))}, true, nil},
		{"claude footer lists only monitors and agents", fakeObservedPane{provider: "claude", screen: claude(nil, "  ⏵⏵ bypass permissions on · 1 monitor · 2 agents · ← for agents · ↓ to manage")}, false, nil},
		{"claude shells only in the transcript", fakeObservedPane{provider: "claude", screen: claude([]string{"● 2 shells · still running, as you asked", "  Ran 3 shell commands"}, claudeIdleFooter)}, false, nil},
		{"claude input box off screen", fakeObservedPane{provider: "claude", screen: []string{"  Ran 3 shell commands", claudeInterruptedRow}}, false, runtime.ErrIdleIndeterminate},
		{"codex status area reports a terminal", fakeObservedPane{provider: "codex", screen: codexInterruptedWithBackgroundTerminalPane}, true, nil},
		{"codex Working row reports a terminal", fakeObservedPane{provider: "codex", screen: codexWorkingWithBackgroundTerminalPane}, true, nil},
		{"codex terminal only in the transcript", fakeObservedPane{provider: "codex", screen: append([]string{"• The footer said 1 background terminal running earlier.", "", "• Done.", ""}, codexAfterStop...)}, false, nil},
		{"codex composer off screen", fakeObservedPane{provider: "codex", screen: codexInterruptedWithBackgroundTerminalPane[:2]}, false, runtime.ErrIdleIndeterminate},
		{"another provider", fakeObservedPane{provider: "gemini", screen: claude(nil, fmt.Sprintf(claudeShellsFooter, 2, "shells"))}, false, runtime.ErrInteractionUnsupported},
		{"capture fails", fakeObservedPane{provider: "claude", captureErr: capture}, false, capture},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pane := tc.pane
			tm := NewTmux()
			tm.exec = &pane
			running, err := tm.BackgroundWorkRunning("bg-observe")
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("BackgroundWorkRunning = (%t, %v), want an error wrapping %v", running, err, tc.wantErr)
				}
			} else if err != nil || running != tc.running {
				t.Fatalf("BackgroundWorkRunning = (%t, %v), want (%t, nil)", running, err, tc.running)
			}
			if pane.sentKeys {
				t.Fatal("reading background work sent keys to the pane")
			}
		})
	}
}

// TestProviderBackgroundWorkRunning: the tmux provider and its seam-backed
// form are background-work observers, answering from the pane.
func TestProviderBackgroundWorkRunning(t *testing.T) {
	p := NewProviderWithConfig(Config{})
	p.tm.exec = &fakeObservedPane{provider: "codex", screen: codexInterruptedWithBackgroundTerminalPane}
	if running, err := p.BackgroundWorkRunning("bg-observe"); err != nil || !running {
		t.Fatalf("BackgroundWorkRunning = (%t, %v), want (true, nil)", running, err)
	}
	if _, ok := NewSeamBackedWithConfig(Config{}).(runtime.BackgroundWorkObserver); !ok {
		t.Fatal("the seam-backed tmux provider is not a background-work observer")
	}
}
