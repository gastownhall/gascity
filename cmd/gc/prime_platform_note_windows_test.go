//go:build windows

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/workladder"
)

// The claim nudge gc falls back to names gc.exe, which PowerShell runs as gc;
// a bare gc there is Get-Content.
func TestDefaultPoolClaimNudgeNamesGCExeOnWindows(t *testing.T) {
	if !strings.HasPrefix(defaultPoolClaimNudge, "Run gc.exe hook --claim --drain-ack --json now;") {
		t.Fatalf("default pool claim nudge does not name gc.exe: %q", defaultPoolClaimNudge)
	}
}

// Claim recovery sends its built-in text whatever the agent's nudge says
// (#9196 option a), so a configured gc.exe line no longer reaches it: every
// built-in recovery text names gc.exe itself.
func TestClaimRecoveryTextNamesGCExeOnWindows(t *testing.T) {
	const bead = "ga-1"
	cfg, session := idleClaimTestCfg(), idleClaimPoolSession()
	for name, text := range map[string]string{
		"ladder trigger":         ladderNudgeText(workladder.Nudge{Kind: workladder.KindTrigger, Rung: workladder.RungAssigned}),
		"ladder continuation":    ladderNudgeText(workladder.Nudge{Kind: workladder.KindContinuation, Rung: workladder.RungAssigned}),
		"ladder unstarted claim": ladderNudgeText(workladder.Nudge{Kind: workladder.KindClaim, Rung: workladder.RungClaimed}),
		"ladder started claim":   ladderNudgeText(workladder.Nudge{Kind: workladder.KindClaim, Rung: workladder.RungStarted, Key: workladder.ClaimKey{Bead: bead}}),
		"ladder escalated claim": ladderNudgeText(workladder.Nudge{Kind: workladder.KindClaim, Rung: workladder.RungEscalated, Key: workladder.ClaimKey{Bead: bead}}),
		"stalled-claim backstop": stalledPoolClaimNudgeFor(cfg, session),
		"warm reuse":             warmBindClaimText(cfg, session),
		"started execution seat": heldClaimNudgeFor(cfg, session, bead),
	} {
		if !strings.Contains(text, "gc.exe hook --claim") {
			t.Errorf("%s text does not name gc.exe: %q", name, text)
		}
	}
}

// Context a hook injects ends with the note telling the agent to type gc.exe,
// whether or not the rendered prompt itself is suppressed. Plain `gc prime`
// output, which the agent asked for by running gc.exe, has no note.
func TestPrimeHookContextEndsWithTheGCExeNoteOnWindows(t *testing.T) {
	const note = "run Gas City commands as `gc.exe`: in PowerShell, `gc` is the Get-Content alias."
	for _, suppress := range []bool{false, true} {
		var out bytes.Buffer
		writePrimePromptWithFormat(&out, "city", "worker", "the prompt", true, "", suppress, "", nil)
		if !strings.HasSuffix(out.String(), note) {
			t.Errorf("hook context (suppressed=%v) does not end with the gc.exe note:\n%s", suppress, out.String())
		}
	}
	var plain bytes.Buffer
	writePrimePromptWithFormat(&plain, "city", "worker", "the prompt", false, "", false, "", nil)
	if strings.Contains(plain.String(), "gc.exe") {
		t.Errorf("plain prime output carries the hook note:\n%s", plain.String())
	}
	var silent bytes.Buffer
	writePrimePromptWithFormat(&silent, "", "", "", true, "", false, "", nil)
	if silent.Len() != 0 {
		t.Errorf("a hook with no context to inject wrote the note alone: %q", silent.String())
	}
}
