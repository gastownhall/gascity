package main

import (
	"fmt"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// TestClaimBackstopsSendBuiltInClaimLine pins that the claim backstops send
// the built-in claim line for a known template, not the agent's configured
// nudge (gastownhall/gascity#9196 option a).
func TestClaimBackstopsSendBuiltInClaimLine(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{{
		Name:  "worker",
		Nudge: "Configured startup text: read your prompt and begin.",
	}}}
	session := beads.Bead{Metadata: map[string]string{"template": "worker"}}

	if got := stalledPoolClaimNudgeFor(cfg, session); got != defaultPoolClaimNudge {
		t.Errorf("stalledPoolClaimNudgeFor = %q, want built-in %q", got, defaultPoolClaimNudge)
	}
	want := fmt.Sprintf(defaultHeldClaimNudge, "ga-1")
	if got := heldClaimNudgeFor(cfg, session, "ga-1"); got != want {
		t.Errorf("heldClaimNudgeFor = %q, want built-in %q", got, want)
	}
}
