package tmux

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/runtime"
)

// Same rendered operator capture as runtime/dialog_claude_folder_trust_test.go;
// no live tmux, herdr server, account, or trust file is used by these tests.
const claude21357TrustDialog = `────────────────────────────────────────────────────────────────────────────────
 Trust this folder?

 /var/tmp/gc-herdr-lab-gm-cq7md9/city

 Files here can run code without asking.
 Learn more: https://code.claude.com/docs/en/permissions

 ❯ No, exit
   Yes, I trust this folder

 enter to confirm · esc to cancel`

// folderTrustStartOps binds the real shared dialog pass to the existing
// startup driver. Other infrastructure operations use fakeStartOps, while
// menu keys and the first turn act on the same in-memory visible pane.
type folderTrustStartOps struct {
	*fakeStartOps
	frame          string
	known          bool
	cursorOnTrust  bool
	keys           []string
	dialogErrors   []error
	nudged         bool
	nudgedIntoMenu bool
	confirmedExit  bool
}

func (o *folderTrustStartOps) acceptStartupDialogs(ctx context.Context, _ string) error {
	err := runtime.AcceptStartupDialogsWithTimeout(ctx, time.Second, o.peek, o.menuKeys)
	o.dialogErrors = append(o.dialogErrors, err)
	return err
}

func (o *folderTrustStartOps) peek(int) (string, error) { return o.frame, nil }

func (o *folderTrustStartOps) capturePane(string, int) (string, error) { return o.frame, nil }

func (o *folderTrustStartOps) menuKeys(keys ...string) error {
	o.keys = append(o.keys, keys...)
	for _, key := range keys {
		switch key {
		case "Down", "Up":
			o.cursorOnTrust = !o.cursorOnTrust
			if o.known && o.cursorOnTrust {
				o.frame = strings.Replace(strings.Replace(claude21357TrustDialog,
					"❯ No, exit", "  No, exit", 1), "  Yes, I trust this folder", "❯ Yes, I trust this folder", 1)
			}
		case "Enter":
			if !o.known || !o.cursorOnTrust {
				o.confirmedExit = true
			} else {
				o.frame = "❯ \n  ? for shortcuts"
			}
		}
	}
	return nil
}

func (o *folderTrustStartOps) sendKeys(name, text string) error {
	o.nudged = true
	o.nudgedIntoMenu = runtime.StartupDialogAwaitingAnswer(o.frame)
	return o.fakeStartOps.sendKeys(name, text)
}

func TestDoStartSessionClaude21357ClearsTrustBeforeFirstTurn(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(map[bool]string{false: "dialog at launch", true: "dialog after readiness"}[late], func(t *testing.T) {
			ops := &folderTrustStartOps{fakeStartOps: &fakeStartOps{hasSessionResult: true}, frame: claude21357TrustDialog, known: true}
			if late {
				ops.frame = "❯ \n  ? for shortcuts"
				ops.waitReadyHook = func() { ops.frame = claude21357TrustDialog }
			}
			cfg := runtime.Config{Command: "claude", ProcessNames: []string{"claude"}, ReadyPromptPrefix: "❯", Nudge: "first turn must reach the composer"}
			err := doStartSession(context.Background(), ops, "test-folder-trust", cfg, DefaultConfig().SetupTimeout)
			if err != nil {
				t.Errorf("doStartSession error=%v", err)
			}
			if ops.nudgedIntoMenu || ops.confirmedExit || !ops.nudged {
				t.Errorf("first-turn boundary: nudged=%t into-menu=%t confirmed-exit=%t keys=%v; want delivery only after trust clears", ops.nudged, ops.nudgedIntoMenu, ops.confirmedExit, ops.keys)
			}
			if got := strings.Join(ops.keys, ","); got != "Down,Enter" {
				t.Errorf("actual dialog navigation=%q, want Down,Enter with the positive row re-read before Enter", got)
			}
		})
	}
}

func TestDoStartSessionWithholdsFirstTurnFromUnknownTrustMenu(t *testing.T) {
	for name, frame := range map[string]string{
		"unknown rows":    "Trust this folder?\n\n❯ Leave this project\n  Allow this project once",
		"incomplete rows": "Trust this folder?\n\n❯ No, exit",
	} {
		t.Run(name, func(t *testing.T) {
			var warnings bytes.Buffer
			old := startupDialogWarningOut
			startupDialogWarningOut = &warnings
			t.Cleanup(func() { startupDialogWarningOut = old })
			ops := &folderTrustStartOps{fakeStartOps: &fakeStartOps{hasSessionResult: true}, frame: frame}
			cfg := runtime.Config{Command: "claude", ProcessNames: []string{"claude"}, ReadyPromptPrefix: "❯", Nudge: "must remain withheld"}
			err := doStartSession(context.Background(), ops, "test-unknown-trust", cfg, DefaultConfig().SetupTimeout)
			if ops.nudged || ops.confirmedExit || len(ops.keys) != 0 {
				t.Errorf("unknown menu received a first turn or guessed key: nudged=%t keys=%v confirmed-exit=%t", ops.nudged, ops.keys, ops.confirmedExit)
			}
			boundedRefusal := errors.Is(err, runtime.ErrWorkspaceTrustUnconfirmed)
			for _, passErr := range ops.dialogErrors {
				boundedRefusal = boundedRefusal || errors.Is(passErr, runtime.ErrWorkspaceTrustUnconfirmed)
			}
			if !boundedRefusal || (err == nil && !strings.Contains(warnings.String(), runtime.ErrWorkspaceTrustUnconfirmed.Error())) {
				t.Errorf("persistent unknown menu needs an informative bounded startup error: caller=%v passes=%v warnings=%q", err, ops.dialogErrors, warnings.String())
			}
		})
	}
}
