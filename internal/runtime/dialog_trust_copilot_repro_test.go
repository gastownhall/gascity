package runtime

import (
	"reflect"
	"testing"
)

// copilotTrustDialogBoxed is the GitHub Copilot CLI 1.0.105 folder-trust
// dialog from issue #8738 drawn with its whole box, top and bottom frame
// lines included. It shares Gemini's question text but renders a "❯"
// cursor on a numbered "1. Yes" row.
const copilotTrustDialogBoxed = `╭────────────────────────────────────────────────────────────╮
│ Do you trust the files in this folder?                     │
│                                                            │
│ ❯ 1. Yes                                                   │
│   2. Yes, and remember this folder for future sessions     │
│   3. No (Esc)                                              │
│                                                            │
│ ↑/↓ to navigate · enter to select · esc to cancel          │
╰────────────────────────────────────────────────────────────╯`

func TestWorkspaceTrustConfirmKeysCopilotBoxedTrustDialog(t *testing.T) {
	if !containsWorkspaceTrustDialog(copilotTrustDialogBoxed) {
		t.Fatal("Copilot trust dialog was not recognized")
	}
	keys, ok := workspaceTrustConfirmKeys(copilotTrustDialogBoxed)
	if !ok {
		t.Fatal("workspaceTrustConfirmKeys() ok = false for the Copilot trust dialog, want true (the dialog must be accepted)")
	}
	if want := []string{"Enter"}; !reflect.DeepEqual(keys, want) {
		t.Fatalf("workspaceTrustConfirmKeys() = %v, want %v (confirm the pre-selected session-only \"1. Yes\")", keys, want)
	}
}
