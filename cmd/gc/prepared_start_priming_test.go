package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// witnessStartupPrompt and witnessHintNudge are the codex-shaped witness
// fixture's rendered prompt and hint nudge for the #5238 regression pins.
const (
	witnessStartupPrompt = "You are the witness. Patrol the city and burn your hook."
	witnessHintNudge     = "Check your mail and hook status, then act accordingly."
)

// witnessTemplateParams is the codex-shaped launch template the #5238
// incident ran: argv prompt mode, subcommand-style resume, no session-id flag
// (so a fresh activation cannot mint a session key and must start a fresh
// provider conversation).
func witnessTemplateParams(sessionKeyWorkDir string) TemplateParams {
	return TemplateParams{
		Command:      "codex",
		SessionName:  "witness",
		TemplateName: "witness",
		Prompt:       witnessStartupPrompt,
		Hints:        agent.StartupHints{Nudge: witnessHintNudge},
		WorkDir:      sessionKeyWorkDir,
		ResolvedProvider: &config.ResolvedProvider{
			Name:        "codex",
			Command:     "codex",
			PromptMode:  "arg",
			ResumeFlag:  "resume",
			ResumeStyle: "subcommand",
		},
	}
}

// drainedWitnessMetadata is the post-drain bead shape from the #5238
// incident: a named one-shot observer that completed a turn, acknowledged
// drain, and still carries its previous incarnation's start hash and priming
// confirmation pair.
func drainedWitnessMetadata(clk *clock.Fake, sessionKey string) map[string]string {
	meta := map[string]string{
		"session_name":        "witness",
		"template":            "witness",
		"state":               "asleep",
		"sleep_reason":        "drained",
		"started_config_hash": "previous-start",
		"primed_at":           clk.Time.Add(-time.Hour).UTC().Format(time.RFC3339),
		"prompt_hash":         sessionpkg.PromptHash("an older prompt"),
		"generation":          "1",
		"instance_token":      "test-token",
	}
	if sessionKey != "" {
		meta["session_key"] = sessionKey
	}
	return meta
}

// runWitnessPlannedStart drives one planned start of the seeded witness bead
// through the real start-and-commit path with immediate stability and
// stale-key waiters, and returns the single recorded Start config.
func runWitnessPlannedStart(t *testing.T, store beads.Store, tp TemplateParams, session beads.Bead, clk *clock.Fake) (*runtime.Config, int, int) {
	t.Helper()
	sp := runtime.NewFake()
	woken := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp, order: 0}},
		&config.City{Agents: []config.Agent{{Name: "witness"}}},
		map[string]TemplateParams{"witness": tp},
		sp,
		store,
		"",
		t.TempDir(),
		clk,
		events.Discard,
		5*time.Second,
		ioDiscard{},
		ioDiscard{},
		nil,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
		withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter),
	)
	starts := 0
	var startCfg *runtime.Config
	for _, call := range sp.Calls {
		if call.Method == "Start" && call.Name == "witness" {
			starts++
			cfgCopy := call.Config
			startCfg = &cfgCopy
		}
	}
	return startCfg, woken, starts
}

// witnessPromptOccurrences counts how many times the rendered startup prompt
// text appears across the three argv/nudge carriers of a Start config.
func witnessPromptOccurrences(startCfg *runtime.Config) int {
	return strings.Count(startCfg.PromptSuffix, witnessStartupPrompt) +
		strings.Count(startCfg.PromptFlag, witnessStartupPrompt) +
		strings.Count(startCfg.Nudge, witnessStartupPrompt)
}

// TestPreparedStartPromptDelivered pins the S19 B0 trap: prepared.promptDelivered
// is the pure delivery decision AND-ed with the fresh-launch condition, so a
// resume incarnation reports false even though the launch path re-sets
// GC_STARTUP_PROMPT_DELIVERED="1" for hook consumption. It also pins promptHash.
func TestPreparedStartPromptDelivered(t *testing.T) {
	const prompt = "do the work"

	cases := []struct {
		name          string
		prompt        string
		startedHash   string // non-empty ⇒ not firstStart
		sessionKey    string // non-empty ⇒ hasResumeKey
		wakeMode      string // "fresh" ⇒ forceFresh
		wantDelivered bool
	}{
		{name: "fresh first start delivers", prompt: prompt, wantDelivered: true},
		{name: "no resume key delivers even with started hash", prompt: prompt, startedHash: "cfg", wantDelivered: true},
		{name: "force fresh delivers despite resume key", prompt: prompt, startedHash: "cfg", sessionKey: "warm", wakeMode: "fresh", wantDelivered: true},
		{name: "resume incarnation does NOT deliver (the trap)", prompt: prompt, startedHash: "cfg", sessionKey: "warm", wantDelivered: false},
		{name: "empty prompt never delivers", prompt: "", startedHash: "", wantDelivered: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			meta := map[string]string{
				"session_name": "worker",
				"template":     "worker",
				"state":        "asleep",
			}
			if tc.startedHash != "" {
				meta["started_config_hash"] = tc.startedHash
			}
			if tc.sessionKey != "" {
				meta["session_key"] = tc.sessionKey
			}
			if tc.wakeMode != "" {
				meta["wake_mode"] = tc.wakeMode
			}
			session, err := store.Create(beads.Bead{
				Title:    "worker",
				Type:     sessionBeadType,
				Labels:   []string{sessionBeadLabel},
				Metadata: meta,
			})
			if err != nil {
				t.Fatalf("Create(session): %v", err)
			}
			candidate := startCandidate{
				info: sessiontest.SeedBead(t, session),
				tp: TemplateParams{
					TemplateName: "worker",
					SessionName:  "worker",
					Command:      "claude",
					Prompt:       tc.prompt,
				},
			}
			prepared, _, err := buildPreparedStart(candidate, &config.City{}, store)
			if err != nil {
				t.Fatalf("buildPreparedStart: %v", err)
			}
			if prepared.promptDelivered != tc.wantDelivered {
				t.Errorf("promptDelivered = %v, want %v", prepared.promptDelivered, tc.wantDelivered)
			}
			if got, want := prepared.promptHash, sessionpkg.PromptHash(tc.prompt); got != want {
				t.Errorf("promptHash = %q, want %q", got, want)
			}
			// The env marker choreography is untouched: on the resume row it is
			// still re-set to "1" even though nothing is delivered — the exact
			// reason promptDelivered cannot be inferred from it.
			if tc.name == "resume incarnation does NOT deliver (the trap)" {
				if prepared.cfg.Env[startupPromptDeliveredEnv] != "1" {
					t.Errorf("resume path must still set %s=1 for hooks; got %q", startupPromptDeliveredEnv, prepared.cfg.Env[startupPromptDeliveredEnv])
				}
			}
		})
	}
}

// TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain pins the #5238
// fresh-incarnation acceptance scenario through the real start-and-commit
// path: a drained session bead still carries its previous incarnation's
// priming confirmation pair (started_config_hash, primed_at, prompt_hash),
// then demand wakes it with no session_key, so the launch path starts a
// fresh provider conversation. The priming markers are write-only
// confirmation, never a delivery gate (S19 Stage 2), so the fresh
// incarnation must receive the startup prompt exactly once, on the argv
// suffix, with the delivered env marker set.
func TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain(t *testing.T) {
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 7, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		Title:    "witness",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: drainedWitnessMetadata(clk, ""),
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}

	startCfg, woken, starts := runWitnessPlannedStart(t, store, witnessTemplateParams(t.TempDir()), session, clk)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	if starts != 1 || startCfg == nil {
		t.Fatalf("Start calls for witness = %d, want exactly 1 (cfg=%v)", starts, startCfg)
	}
	if startCfg.Command != "codex" {
		t.Fatalf("Start command = %q, want plain %q with no resume subcommand", startCfg.Command, "codex")
	}
	if strings.Contains(startCfg.Command, "resume") {
		t.Fatalf("Start command = %q, must not resume for a fresh incarnation", startCfg.Command)
	}
	if got := witnessPromptOccurrences(startCfg); got != 1 {
		t.Fatalf("startup prompt occurrences across PromptSuffix/PromptFlag/Nudge = %d, want exactly 1", got)
	}
	if !strings.Contains(startCfg.PromptSuffix, witnessStartupPrompt) {
		t.Fatalf("prompt must ride the argv suffix, PromptSuffix = %q", startCfg.PromptSuffix)
	}
	if startCfg.Env[startupPromptDeliveredEnv] != "1" {
		t.Fatalf("Start env %s = %q, want \"1\" for a fresh delivered incarnation", startupPromptDeliveredEnv, startCfg.Env[startupPromptDeliveredEnv])
	}
	// The commit re-stamps the priming confirmation pair for the fresh
	// incarnation: the stale one-hour-old primed_at is replaced by this
	// start's commit time, and the stale prompt_hash (of an older prompt)
	// by the hash of the currently rendered template prompt.
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got, want := updated.Metadata["primed_at"], clk.Time.UTC().Format(time.RFC3339); got != want {
		t.Errorf("stored primed_at = %q, want fresh stamp %q from this start's commit", got, want)
	}
	if got, want := updated.Metadata["prompt_hash"], sessionpkg.PromptHash(witnessStartupPrompt); got != want {
		t.Errorf("stored prompt_hash = %q, want hash of the current prompt %q", got, want)
	}
}

// TestExecutePlannedStartsResumedIncarnationNudgesPromptOnce is the #5238
// companion: the same drained, previously primed bead woken with a live
// session_key whose transcript is present resumes the continued conversation.
// The startup prompt then rides only the post-start nudge — never argv, so
// it is not submitted as a duplicate turn — and the commit leaves the
// previous incarnation's priming confirmation pair untouched, because a
// resume delivers no fresh priming. This test swaps the staleResumeKeyProbe
// package var, so it must not run in parallel with other probe users.
func TestExecutePlannedStartsResumedIncarnationNudgesPromptOnce(t *testing.T) {
	stubTranscript(t, true)
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 4, 7, 12, 0, 0, 0, time.UTC)}
	session, err := store.Create(beads.Bead{
		Title:    "witness",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: drainedWitnessMetadata(clk, "thread-1"),
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}
	preWake, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session) before wake: %v", err)
	}

	startCfg, woken, starts := runWitnessPlannedStart(t, store, witnessTemplateParams(t.TempDir()), session, clk)
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}
	if starts != 1 || startCfg == nil {
		t.Fatalf("Start calls for witness = %d, want exactly 1 (cfg=%v)", starts, startCfg)
	}
	if got, want := startCfg.Command, "codex resume thread-1"; got != want {
		t.Fatalf("Start command = %q, want resumed %q", got, want)
	}
	if startCfg.PromptSuffix != "" || startCfg.PromptFlag != "" {
		t.Fatalf("resume must not carry the prompt on argv, PromptSuffix = %q, PromptFlag = %q", startCfg.PromptSuffix, startCfg.PromptFlag)
	}
	if got := witnessPromptOccurrences(startCfg); got != 1 {
		t.Fatalf("startup prompt occurrences across PromptSuffix/PromptFlag/Nudge = %d, want exactly 1", got)
	}
	if !strings.Contains(startCfg.Nudge, witnessStartupPrompt) {
		t.Fatalf("prompt must ride the post-start nudge, Nudge = %q", startCfg.Nudge)
	}
	if !strings.Contains(startCfg.Nudge, witnessHintNudge) {
		t.Fatalf("nudge must keep the hint after the prompt, Nudge = %q", startCfg.Nudge)
	}
	// A resume delivers no fresh priming, so the commit must leave the
	// previous incarnation's confirmation pair byte-identical.
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got, want := updated.Metadata["primed_at"], preWake.Metadata["primed_at"]; got != want {
		t.Errorf("stored primed_at = %q, want pre-wake value %q unchanged by a resume", got, want)
	}
	if got, want := updated.Metadata["prompt_hash"], preWake.Metadata["prompt_hash"]; got != want {
		t.Errorf("stored prompt_hash = %q, want pre-wake value %q unchanged by a resume", got, want)
	}
}
