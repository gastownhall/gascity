package runtime

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// claude2158ResumeDialog is SYNTHESIZED, not captured: Claude Code 2.1.358
// could not be made to show its large/old-session resume selector locally.
// The option labels are the strings in the 2.1.358 binary; the lowercase
// footer is the key-hint format captured verbatim from 2.1.358's
// workspace-trust dialog and session picker (tmux capture-pane -p -J,
// claude 2.1.358, 2026-12-30). The age/token line is the existing fixture's.
const claude2158ResumeDialog = `This session is 1h 55m old and 212.7k tokens.

❯ 1. Resume from summary (instant, recommended)
  2. Resume full session as-is
  3. Don't ask me again

enter to confirm · esc to cancel`

func TestContainsClaudeResumeDialogLowercaseFooter(t *testing.T) {
	if !containsClaudeResumeDialog(claude2158ResumeDialog) {
		t.Fatal("containsClaudeResumeDialog() = false for the lowercase-footer resume dialog")
	}
}

func TestAcceptStartupDialogsSelectsClaudeResumeAsIsLowercaseFooter(t *testing.T) {
	withZeroDialogTimings(t)
	dialogPollTimeout = time.Second

	var sent []string
	err := AcceptStartupDialogs(
		context.Background(),
		func(_ int) (string, error) {
			if len(sent) == 0 {
				return claude2158ResumeDialog, nil
			}
			return "❯ ", nil
		},
		func(keys ...string) error { sent = append(sent, keys...); return nil },
	)
	if err != nil {
		t.Fatalf("AcceptStartupDialogs() error = %v", err)
	}
	if want := []string{"Down", "Enter"}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent keys = %v, want %v", sent, want)
	}
}

func TestAcceptStartupDialogsFromStreamSelectsClaudeResumeAsIsLowercaseFooter(t *testing.T) {
	withZeroDialogTimings(t)

	snapshots := make(chan string, 2)
	snapshots <- claude2158ResumeDialog
	snapshots <- "❯ "
	close(snapshots)

	var sent []string
	err := AcceptStartupDialogsFromStream(context.Background(), time.Second, snapshots,
		func(keys ...string) error { sent = append(sent, keys...); return nil })
	if err != nil {
		t.Fatalf("AcceptStartupDialogsFromStream() error = %v", err)
	}
	if want := []string{"Down", "Enter"}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("sent keys = %v, want %v", sent, want)
	}
}

func TestMidSessionClaudeResumeLowercaseFooter(t *testing.T) {
	d, ok := activeMidSessionDialog(claude2158ResumeDialog + "\n\n")
	if !ok || d.name != "claude-resume" {
		t.Fatalf("activeMidSessionDialog() = %q, %v; want claude-resume, true", d.name, ok)
	}
	if !MidSessionDialogShowing(claude2158ResumeDialog) {
		t.Fatal("MidSessionDialogShowing() = false for the lowercase-footer resume dialog")
	}
}

// TestMidSessionLowercaseFooterStaleResumeAboveIdlePrompt keeps the
// bottom-block rule intact for the folded anchor: a lowercase-footer resume
// dialog left above an idle prompt is not active.
func TestMidSessionLowercaseFooterStaleResumeAboveIdlePrompt(t *testing.T) {
	if MidSessionDialogShowing(claude2158ResumeDialog + "\n\n❯ \n") {
		t.Fatal("MidSessionDialogShowing() = true for a stale resume dialog above an idle prompt")
	}
}

// claude2158SessionPicker is the bare `claude --resume` session picker,
// captured verbatim from Claude Code 2.1.358 (tmux capture-pane -p -J, blank
// lines stripped, 2026-12-30).
var claude2158SessionPicker = strings.Repeat("─", 120) + `
  Resume session
  ⌕ type to search
    rv-resume.I9Vm
  ❯ One-word hi reply
    now · main · 1.2MB
    One-word hi reply
    1 minute ago · main · 160.7KB
  space to preview · enter to resume · ctrl+a to show all projects · ctrl+b to only show current branch · ctrl+r to
  rename · esc to close`

// TestClaudeResumeDialogLowercaseFooterNegatives keeps the folded footer from
// making other 2.1.358 screens read as the resume dialog: the resume labels
// are still required on every path.
func TestClaudeResumeDialogLowercaseFooterNegatives(t *testing.T) {
	for name, content := range map[string]string{
		"2.1.358 trust dialog, No, exit selected": claude2158TrustDialogNoExitSelected,
		"2.1.358 trust dialog, trust selected":    claude2158TrustDialogTrustSelected,
		"2.1.358 session picker":                  claude2158SessionPicker,
		"prose ending in enter to confirm":        "● Done. Review the diff above, then press enter to confirm",
	} {
		t.Run(name, func(t *testing.T) {
			if containsClaudeResumeDialog(content) {
				t.Fatal("containsClaudeResumeDialog() = true")
			}
			if d, ok := activeMidSessionDialog(content); ok && d.name == "claude-resume" {
				t.Fatal("activeMidSessionDialog() = claude-resume")
			}
			snapshots := make(chan string, 1)
			snapshots <- content
			close(snapshots)
			withZeroDialogTimings(t)
			if handled, err := acceptClaudeResumeDialogFromStream(context.Background(), 50*time.Millisecond, newReplayableSnapshotCursor(snapshots),
				func(keys ...string) error { t.Fatalf("stream sent %v", keys); return nil }); handled && err == nil {
				t.Log("stream reported handled without sending keys")
			}
		})
	}
}

// TestClaudeResumeDialogUppercaseFooterUnchanged pins the pre-2.1.358 footer.
func TestClaudeResumeDialogUppercaseFooterUnchanged(t *testing.T) {
	upper := strings.Replace(claude2158ResumeDialog, "enter to confirm · esc to cancel", "Enter to confirm · Esc to cancel", 1)
	if !containsClaudeResumeDialog(upper) {
		t.Fatal("containsClaudeResumeDialog() = false for the uppercase footer")
	}
	if d, ok := activeMidSessionDialog(upper); !ok || d.name != "claude-resume" || !reflect.DeepEqual(d.keys, []string{"Enter"}) {
		t.Fatalf("activeMidSessionDialog() = %+v, %v", d, ok)
	}
	lower, _ := activeMidSessionDialog(claude2158ResumeDialog)
	if !reflect.DeepEqual(lower.keys, []string{"Enter"}) {
		t.Fatalf("lowercase mid-session keys = %v, want [Enter]", lower.keys)
	}
}

// TestMidSessionOtherTailAnchorsStayCaseSensitive keeps the footer fold
// scoped to claude-resume. Each pane below satisfies its dialog's matcher, but
// its last line carries the anchor only in another case, so a folded anchor
// would fire where the case-sensitive one does not.
func TestMidSessionOtherTailAnchorsStayCaseSensitive(t *testing.T) {
	for _, d := range midSessionDialogs {
		if d.tailAnchorFold != (d.name == "claude-resume") {
			t.Errorf("%s: tailAnchorFold = %v; only claude-resume folds", d.name, d.tailAnchorFold)
		}
	}
	for name, content := range map[string]string{
		"0: Dismiss": claudeSessionFeedbackPane + "\n  0: dismiss",
		"Upgrade":    claudeSessionLimitPane + "\n  upgrade",
	} {
		t.Run(name, func(t *testing.T) {
			if d, ok := activeMidSessionDialog(content); ok {
				t.Fatalf("activeMidSessionDialog() = %q; a lowercase %q anchor must not fire", d.name, name)
			}
		})
	}
	// The unmodified panes still fire, as before.
	for want, content := range map[string]string{
		"claude-session-feedback": claudeSessionFeedbackPane,
		"claude-session-limit":    claudeSessionLimitPane,
		"claude-resume":           claudeResumeDialogPane,
	} {
		if d, ok := activeMidSessionDialog(content); !ok || d.name != want {
			t.Errorf("activeMidSessionDialog(%s pane) = %q, %v; want %q, true", want, d.name, ok, want)
		}
	}
}
