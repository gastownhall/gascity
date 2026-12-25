package runtime

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// claude21357TrustDialog is the rendered frame in the operator's captured
// /var/tmp/gc-herdr-lab-gm-cq7md9/out/phase-c/repro-james.raw. Only the script
// header, ANSI control sequences and carriage returns have been removed.
// The same frame is used by tmux's injected startup-caller regression.
const claude21357TrustDialog = `────────────────────────────────────────────────────────────────────────────────
 Trust this folder?

 /var/tmp/gc-herdr-lab-gm-cq7md9/city

 Files here can run code without asking.
 Learn more: https://code.claude.com/docs/en/permissions

 ❯ No, exit
   Yes, I trust this folder

 enter to confirm · esc to cancel`

func claude21357TrustSelected() string {
	return strings.Replace(strings.Replace(claude21357TrustDialog,
		"❯ No, exit", "  No, exit", 1), "  Yes, I trust this folder", "❯ Yes, I trust this folder", 1)
}

func TestWorkspaceTrustConfirmKeysClaude21357(t *testing.T) {
	for _, tc := range []struct {
		name, screen string
		keys         []string
	}{
		{"captured exit selected", claude21357TrustDialog, []string{"Down", "Enter"}},
		{"trust selected", claude21357TrustSelected(), []string{"Enter"}},
		{"scrollback cannot supply the cursor", trustDialogScrollback + claude21357TrustDialog, []string{"Down", "Enter"}},
		{"old Codex question above live Claude", codex0156TrustDialogQuitSelected + "\n" + claude21357TrustDialog, []string{"Down", "Enter"}},
		{"old Claude question above live Claude", realTrustDialogNoExitSelected + "\n" + claude21357TrustDialog, []string{"Down", "Enter"}},
		{"Claude question above live Codex", claude21357TrustDialog + "\n" + codex0156TrustDialogQuitSelected, []string{"Up", "Enter"}},
		{"old Claude header unchanged", realTrustDialogNoExitSelected, []string{"Down", "Enter"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			keys, ok := workspaceTrustConfirmKeys(tc.screen)
			if !ok || !reflect.DeepEqual(keys, tc.keys) {
				t.Errorf("workspaceTrustConfirmKeys = %v, %t; want %v, true from the live menu rows", keys, ok, tc.keys)
			}
		})
	}
}

func TestClaudeFolderTrustMenuIsNotAReadyPrompt(t *testing.T) {
	for _, tc := range []struct {
		name, screen string
		ready        bool
	}{
		{"captured exit selected", claude21357TrustDialog, false},
		{"trust selected still needs confirmation", claude21357TrustSelected(), false},
		{"unknown rows", "Trust this folder?\n\n❯ Leave this project\n  Allow this project once", false},
		{"incomplete rows", "Trust this folder?\n\n❯ No, exit", false},
		{"old header unknown rows", "Quick safety check\n\n❯ Leave this project\n  Allow this project once", false},
		{"Codex menu below earlier composer", codex0156TrustDialog, false},
		{"Claude menu above a real composer", claude21357TrustDialog + "\n\n❯ \n  ? for shortcuts", true},
		{"Claude menu above a real Codex composer", claude21357TrustDialog + "\n\n› Implement {feature}\n\n  gpt-5.1-codex · ~/repo", true},
		{"real Claude composer", claudeComposer, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := containsPromptIndicator(tc.screen); got != tc.ready {
				t.Errorf("containsPromptIndicator = %t, want %t; a live menu cursor is not a composer", got, tc.ready)
			}
			if got := StartupDialogAwaitingAnswer(tc.screen); got == tc.ready {
				t.Errorf("StartupDialogAwaitingAnswer = %t, want %t", got, !tc.ready)
			}
		})
	}
}

func TestAcceptStartupDialogsClaude21357SelectsTrustBeforeEnter(t *testing.T) {
	for _, cursor := range []int{0, 1} {
		t.Run([]string{"exit selected", "trust selected"}[cursor], func(t *testing.T) {
			withZeroDialogTimings(t)
			clock := useSteppedDialogClock(t)
			dialogPollInterval = time.Millisecond
			startupDialogAcceptDelay = time.Millisecond
			pane := newFakeClaudeTrustPane(t, fakePaneOpts{cursor: cursor, clock: clock})
			peek := func(lines int) (string, error) {
				frame, err := pane.peek(lines)
				if strings.Contains(frame, "Quick safety check") {
					if strings.Contains(frame, "❯ No, exit") {
						return claude21357TrustDialog, err
					}
					return claude21357TrustSelected(), err
				}
				return frame, err
			}
			err := AcceptStartupDialogsWithTimeout(context.Background(), time.Second, peek, pane.sendKeys)
			assertNeverConfirmedNoExit(t, pane)
			sent, confirmed := pane.result()
			if err != nil || confirmed != "trust" {
				t.Errorf("dialog pass error=%v confirmed=%q keys=%v; want positive trust confirmed", err, confirmed, sent)
			}
			want := []string{"Enter"}
			if cursor == 0 {
				want = []string{"Down", "Enter"}
			}
			if !reflect.DeepEqual(sent, want) {
				t.Errorf("sent=%v, want %v", sent, want)
			}
		})
	}
}

func TestAcceptStartupDialogsUnknownFolderTrustHasBoundedError(t *testing.T) {
	for name, frame := range map[string]string{
		"unknown rows":    "Trust this folder?\n\n❯ Leave this project\n  Allow this project once",
		"incomplete rows": "Trust this folder?\n\n❯ No, exit",
	} {
		t.Run(name, func(t *testing.T) {
			withZeroDialogTimings(t)
			clock := useSteppedDialogClock(t)
			dialogPollInterval = time.Millisecond
			start := clock.Now()
			var sent []string
			err := AcceptStartupDialogsWithTimeout(context.Background(), 5*time.Millisecond,
				func(int) (string, error) { return frame, nil },
				func(keys ...string) error { sent = append(sent, keys...); return nil })
			if !errors.Is(err, ErrWorkspaceTrustUnconfirmed) {
				t.Errorf("persistent unrecognized trust menu error=%v, want ErrWorkspaceTrustUnconfirmed", err)
			}
			if len(sent) != 0 {
				t.Errorf("unknown menu received guessed keys %v", sent)
			}
			if elapsed := clock.Now().Sub(start); elapsed > 6*time.Millisecond {
				t.Errorf("unknown menu refreshed the startup budget: virtual elapsed=%v, want bounded by one 5ms budget plus a poll", elapsed)
			}
		})
	}
}
