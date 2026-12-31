package runtime

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

// claude2158TrustDialogNoExitSelected is the pane Claude Code 2.1.358 renders
// at startup in an untrusted folder, captured with tmux capture-pane -p from
// a gc 1.6.0-rc2 city (trailing blank lines removed). The header is now
// "Trust this folder?" (it was "Quick safety check"), and the cursor starts
// on "No, exit", one row above the trust option. The top rule is 80 "─".
var claude2158TrustDialogNoExitSelected = "\n" + strings.Repeat("─", 80) + "\n" + ` Trust this folder?

 /tmp/gcday1.9EB5/my-city

 Files here can run code without asking. Learn more

 ❯ No, exit
   Yes, I trust this folder

 enter to confirm · esc to cancel`

// claude2158TrustDialogTrustSelected is the same dialog after one Down.
var claude2158TrustDialogTrustSelected = strings.Replace(claude2158TrustDialogNoExitSelected,
	" ❯ No, exit\n   Yes, I trust this folder",
	"   No, exit\n ❯ Yes, I trust this folder", 1)

func TestWorkspaceTrustConfirmKeysClaude2158(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
	}{
		{"cursor on No, exit", claude2158TrustDialogNoExitSelected, []string{"Down", "Enter"}},
		{"cursor on trust row", claude2158TrustDialogTrustSelected, []string{"Enter"}},
		{"scrollback above dialog", trustDialogScrollback + claude2158TrustDialogNoExitSelected, []string{"Down", "Enter"}},
		{"stale Codex 0.156 dialog above", codex0156TrustDialog + "\n$ claude\n" + claude2158TrustDialogNoExitSelected, []string{"Down", "Enter"}},
		{"live Codex 0.156 dialog below", claude2158TrustDialogNoExitSelected + "\n$ codex\n" + codex0156TrustDialogQuitSelected, []string{"Up", "Enter"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if !containsWorkspaceTrustDialog(tt.content) {
				t.Fatal("trust dialog was not recognized")
			}
			keys, ok := workspaceTrustConfirmKeys(tt.content)
			if !ok {
				t.Fatal("workspaceTrustConfirmKeys() ok = false, want true")
			}
			if !reflect.DeepEqual(keys, tt.want) {
				t.Fatalf("workspaceTrustConfirmKeys() = %v, want %v", keys, tt.want)
			}
		})
	}
}

// TestWorkspaceTrustConfirmKeysClaude2158IsNotCodex pins that the 2.1.358
// header, which is Codex 0.156's question verbatim, does not select the Codex
// layout: Claude's option list follows it.
func TestWorkspaceTrustConfirmKeysClaude2158IsNotCodex(t *testing.T) {
	if codexTrustQuestionIsLast(claude2158TrustDialogNoExitSelected) {
		t.Fatal("codexTrustQuestionIsLast() = true for Claude 2.1.358's dialog")
	}
	if !claudeTrustHeaderIsLive(claude2158TrustDialogNoExitSelected) {
		t.Fatal("claudeTrustHeaderIsLive() = false for Claude 2.1.358's dialog")
	}
}

// TestWorkspaceTrustConfirmKeysStaleClaude2158HeaderDoesNotWidenScan keeps a
// 2.1.358 dialog left in scrollback from widening the Claude scan over
// another agent's live dialog below it: such a frame still gets no Claude
// keys, as before 2.1.358 support.
func TestWorkspaceTrustConfirmKeysStaleClaude2158HeaderDoesNotWidenScan(t *testing.T) {
	for name, live := range map[string]string{
		"Gemini": "Do you trust the files in this folder?\n  1. Trust folder (city)\n  2. Trust parent folder\n● 3. Don't trust",
		"pi":     " Trust project folder?\n\n   Trust\n → Don't trust",
	} {
		t.Run(name, func(t *testing.T) {
			content := claude2158TrustDialogNoExitSelected + "\n$ agent\n" + live
			if claudeTrustHeaderIsLive(content) {
				t.Fatal("claudeTrustHeaderIsLive() = true for a header in scrollback")
			}
			if keys, ok := workspaceTrustConfirmKeys(content); ok {
				t.Fatalf("workspaceTrustConfirmKeys() = %v, true; want no keys", keys)
			}
		})
	}
}

// TestWorkspaceTrustConfirmKeysExistingLayoutsUnchanged pins the keys the
// pre-2.1.358 fixtures produced before 2.1.358 support was added.
func TestWorkspaceTrustConfirmKeysExistingLayoutsUnchanged(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    []string
		ok      bool
	}{
		{"older Claude, No, exit selected", realTrustDialogNoExitSelected, []string{"Down", "Enter"}, true},
		{"older Claude, scrollback", trustDialogScrollback + realTrustDialogNoExitSelected, []string{"Down", "Enter"}, true},
		{"older Claude, trust selected", " Quick safety check: Is this a project you created or one you trust?\n\n ❯ Yes, I trust this folder\n   No, exit\n", []string{"Enter"}, true},
		{"older Claude, headerless, trust selected", " ❯ Yes, I trust this folder\n   No, exit\n", []string{"Enter"}, true},
		{"older Claude, headerless, No, exit selected", " ❯ No, exit\n   Yes, I trust this folder\n", nil, false},
		{"Codex 0.156, trust selected", codex0156TrustDialog, []string{"Enter"}, true},
		{"Codex 0.156, Quit selected", codex0156TrustDialogQuitSelected, []string{"Up", "Enter"}, true},
		{"older Codex", "Do you trust the contents of this directory?", []string{"Enter"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			keys, ok := workspaceTrustConfirmKeys(tt.content)
			if ok != tt.ok || !reflect.DeepEqual(keys, tt.want) {
				t.Fatalf("workspaceTrustConfirmKeys() = %v, %v; want %v, %v", keys, ok, tt.want, tt.ok)
			}
		})
	}
}

// TestAcceptWorkspaceTrustDialogClaude2158 drives the closed loop: Down from
// the "No, exit" frame, then Enter only once the trust row holds.
func TestAcceptWorkspaceTrustDialogClaude2158(t *testing.T) {
	withZeroDialogTimings(t)

	var sent []string
	moved := false
	err := acceptWorkspaceTrustDialog(
		context.Background(),
		newStartupDialogBudget(time.Second),
		func(int) (string, error) {
			if moved {
				return claude2158TrustDialogTrustSelected, nil
			}
			return claude2158TrustDialogNoExitSelected, nil
		},
		func(keys ...string) error {
			sent = append(sent, keys...)
			for _, k := range keys {
				if k == "Down" {
					moved = true
				}
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("acceptWorkspaceTrustDialog() error = %v", err)
	}
	if want := []string{"Down", "Enter"}; !reflect.DeepEqual(sent, want) {
		t.Fatalf("acceptWorkspaceTrustDialog() sent = %v, want %v", sent, want)
	}
}
