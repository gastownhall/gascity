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

const (
	drainedPrimedPrompt    = "You observe the rig. Patrol open work, then drain."
	drainedPrimedHintNudge = "Check your hook, then act."
	drainedPrimedOldPrompt = "An older observer prompt."
)

// drainedPrimedWake is one planned start of a drained session bead whose
// previous incarnation was primed, run through executePlannedStartsTraced.
type drainedPrimedWake struct {
	store       beads.Store
	sessionID   string
	start       runtime.Config
	commitTime  time.Time
	oldPrimedAt string
	oldHash     string
}

// runDrainedPrimedWake seeds an asleep, drained, previously primed session for
// a Codex-shaped template (prompt by argv, resume by subcommand, no
// session-id flag) and wakes it once. sessionKey "" is a fresh activation; a
// non-empty key is a resumable continuation.
func runDrainedPrimedWake(t *testing.T, sessionKey string) drainedPrimedWake {
	t.Helper()
	sp := runtime.NewFake()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 8, 13, 4, 58, 47, 0, time.UTC)}
	oldPrimedAt := clk.Time.Add(-time.Hour).Format(time.RFC3339)
	oldHash := sessionpkg.PromptHash(drainedPrimedOldPrompt)
	tp := TemplateParams{
		Command:      "codex",
		SessionName:  "observer",
		TemplateName: "observer",
		WorkDir:      t.TempDir(),
		Prompt:       drainedPrimedPrompt,
		Hints:        agent.StartupHints{Nudge: drainedPrimedHintNudge},
		ResolvedProvider: &config.ResolvedProvider{
			Name:        "codex",
			Command:     "codex",
			PromptMode:  "arg",
			ResumeFlag:  "resume",
			ResumeStyle: "subcommand",
		},
	}
	meta := map[string]string{
		"session_name":        "observer",
		"template":            "observer",
		"state":               "asleep",
		"sleep_reason":        "drained",
		"started_config_hash": "previous-start",
		"primed_at":           oldPrimedAt,
		"prompt_hash":         oldHash,
		"generation":          "1",
		"instance_token":      "previous-token",
	}
	if sessionKey != "" {
		meta["session_key"] = sessionKey
	}
	session, err := store.Create(beads.Bead{
		Title:    "observer",
		Type:     sessionBeadType,
		Labels:   []string{sessionBeadLabel},
		Metadata: meta,
	})
	if err != nil {
		t.Fatalf("Create(session): %v", err)
	}

	woken := executePlannedStartsTraced(
		context.Background(),
		[]startCandidate{{info: sessiontest.SeedBead(t, session), tp: tp, order: 0}},
		&config.City{Agents: []config.Agent{{Name: "observer"}}},
		map[string]TemplateParams{"observer": tp},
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
	if woken != 1 {
		t.Fatalf("woken = %d, want 1", woken)
	}

	var starts []runtime.Config
	for _, call := range sp.Calls {
		if call.Method == "Start" && call.Name == "observer" {
			starts = append(starts, call.Config)
		}
	}
	if len(starts) != 1 {
		t.Fatalf("Start calls for observer = %d, want exactly 1; calls=%#v", len(starts), sp.Calls)
	}
	return drainedPrimedWake{
		store:       store,
		sessionID:   session.ID,
		start:       starts[0],
		commitTime:  clk.Now(),
		oldPrimedAt: oldPrimedAt,
		oldHash:     oldHash,
	}
}

// promptOccurrences counts the startup prompt across every channel a launch
// can carry it on, so a duplicate submission on any pair of channels shows.
func promptOccurrences(cfg runtime.Config) int {
	return strings.Count(cfg.PromptSuffix, drainedPrimedPrompt) +
		strings.Count(cfg.PromptFlag, drainedPrimedPrompt) +
		strings.Count(cfg.Nudge, drainedPrimedPrompt)
}

// TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain pins #5238's
// fresh-activation scenario: a drained bead that still carries the previous
// incarnation's priming markers, woken with no continuation key, launches a
// fresh provider conversation that carries the startup prompt exactly once.
// The launch decides delivery from the resume key, never from primed_at.
func TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain(t *testing.T) {
	wake := runDrainedPrimedWake(t, "")
	start := wake.start

	if strings.Contains(start.Command, "resume") {
		t.Fatalf("Start command = %q, want a fresh launch with no resume subcommand", start.Command)
	}
	if got := promptOccurrences(start); got != 1 {
		t.Fatalf("startup prompt occurrences across PromptSuffix/PromptFlag/Nudge = %d, want 1; cfg=%+v", got, start)
	}
	if !strings.Contains(start.PromptSuffix, drainedPrimedPrompt) {
		t.Fatalf("PromptSuffix = %q, want the startup prompt on the fresh launch's argv", start.PromptSuffix)
	}
	if got := start.Env[startupPromptDeliveredEnv]; got != "1" {
		t.Fatalf("Env[%s] = %q, want %q", startupPromptDeliveredEnv, got, "1")
	}
}

// TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain_RestampsMarkers
// pins that the fresh incarnation re-stamps its own priming markers at commit:
// primed_at moves to this launch's commit time and prompt_hash to the current
// template prompt, so neither carries over from the previous incarnation.
func TestExecutePlannedStartsReprimesFreshIncarnationAfterDrain_RestampsMarkers(t *testing.T) {
	wake := runDrainedPrimedWake(t, "")

	updated, err := wake.store.Get(wake.sessionID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got, want := updated.Metadata["primed_at"], wake.commitTime.UTC().Format(time.RFC3339); got != want {
		t.Fatalf("primed_at = %q, want this launch's commit time %q (previous incarnation stamped %q)", got, want, wake.oldPrimedAt)
	}
	if got, want := updated.Metadata["prompt_hash"], sessionpkg.PromptHash(drainedPrimedPrompt); got != want {
		t.Fatalf("prompt_hash = %q, want hash of the current template prompt %q (previous incarnation stamped %q)", got, want, wake.oldHash)
	}
}

// TestExecutePlannedStartsResumedIncarnationNudgesPromptOnce is the companion
// to the fresh-activation pin: the same drained, previously primed bead with a
// resumable continuation resumes that conversation, re-sends the prompt once
// through the startup nudge only, and leaves the priming markers untouched.
func TestExecutePlannedStartsResumedIncarnationNudgesPromptOnce(t *testing.T) {
	stubTranscript(t, true)
	wake := runDrainedPrimedWake(t, "thread-1")
	start := wake.start

	if want := "codex resume thread-1"; start.Command != want {
		t.Fatalf("Start command = %q, want %q", start.Command, want)
	}
	if start.PromptSuffix != "" || start.PromptFlag != "" {
		t.Fatalf("PromptSuffix = %q, PromptFlag = %q, want both empty on a resume", start.PromptSuffix, start.PromptFlag)
	}
	if got := promptOccurrences(start); got != 1 {
		t.Fatalf("startup prompt occurrences across PromptSuffix/PromptFlag/Nudge = %d, want 1; cfg=%+v", got, start)
	}
	if !strings.Contains(start.Nudge, drainedPrimedPrompt) {
		t.Fatalf("Nudge = %q, want the startup prompt re-sent in the resume nudge", start.Nudge)
	}

	updated, err := wake.store.Get(wake.sessionID)
	if err != nil {
		t.Fatalf("Get(session): %v", err)
	}
	if got := updated.Metadata["primed_at"]; got != wake.oldPrimedAt {
		t.Fatalf("primed_at = %q, want the pre-wake value %q untouched on resume", got, wake.oldPrimedAt)
	}
	if got := updated.Metadata["prompt_hash"]; got != wake.oldHash {
		t.Fatalf("prompt_hash = %q, want the pre-wake value %q untouched on resume", got, wake.oldHash)
	}
}
