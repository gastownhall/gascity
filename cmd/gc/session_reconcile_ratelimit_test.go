// This file pins the desired post-fix behavior for rate-limit-blind respawns.

package main

import (
	"errors"
	"hash/fnv"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// TestCheckStability_RateLimitScreen_DoesNotCountAsCrash pins the desired
// post-fix behavior of checkStability when the agent's pane shows a
// Claude/Gemini rate-limit screen.
//
// When an agent CLI exits at the rate-limit screen, the session reconciler
// sees process_alive==false, calls checkStability, which sees last_woke_at
// within stabilityThreshold and counts it as a crash via recordWakeFailure.
// Five consecutive rate-limit exits within 30s trigger a 5-minute quarantine,
// so the system burns 5 wake/prime/--resume cycles before backing off, even
// though every wake will hit the same rate limit and produce zero useful work.
//
// Fix: extend checkStability to accept a peek callback (matching the shape
// already used by AcceptStartupDialogs* in internal/runtime/dialog.go). When
// peek returns high-confidence provider rate-limit screen content, the
// function records a rate-limit quarantine (longer back-off, distinct
// sleep_reason="rate_limit") instead of a crash, and does NOT increment
// wake_attempts.
func TestCheckStability_RateLimitScreen_DoesNotCountAsCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":        now.Add(-10 * time.Second).Format(time.RFC3339),
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
		"wake_attempts":       "3", // a real crash would push us to 4
	})

	paneContent := "You've hit your limit, Pro plan\n\n/rate-limit-options"
	var gotLines int
	peek := func(lines int) (string, error) {
		gotLines = lines
		return paneContent, nil
	}

	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Fatal("checkStability should return true when it records a rate-limit hold")
	}

	if got := session.Metadata["wake_attempts"]; got != "3" {
		t.Errorf("wake_attempts = %q, want 3; rate-limit exit must not count as a crash", got)
	}

	if got := session.Metadata["sleep_reason"]; got != "rate_limit" {
		t.Errorf("sleep_reason = %q, want %q", got, "rate_limit")
	}
	if got := session.Metadata["state"]; got != "asleep" {
		t.Errorf("state = %q, want asleep", got)
	}

	qUntil, err := time.Parse(time.RFC3339, session.Metadata["quarantined_until"])
	if err != nil {
		t.Fatalf("quarantined_until parse: %v", err)
	}
	if want := rateLimitQuarantineAt(t, session.ID, now); !qUntil.Equal(want) {
		t.Errorf("quarantined_until = %s, want %s", qUntil.Format(time.RFC3339), want.Format(time.RFC3339))
	}

	if gotLines != rateLimitPeekLines {
		t.Errorf("peek lines = %d, want %d", gotLines, rateLimitPeekLines)
	}

	if got := session.Metadata["session_key"]; got != "keep-session" {
		t.Errorf("session_key = %q, want preserved", got)
	}
	if got := session.Metadata["started_config_hash"]; got != "keep-hash" {
		t.Errorf("started_config_hash = %q, want preserved", got)
	}

	// last_woke_at should be cleared (edge-triggered, mirroring the existing
	// crash path) so the rate-limit detection isn't re-triggered next tick.
	if session.Metadata["last_woke_at"] != "" {
		t.Error("last_woke_at should be cleared after rate-limit detection")
	}
}

// TestRateLimitQuarantineSpreadsSessionsLimitedOnOneTick pins #3279: sessions
// rate-limited on the same tick leave quarantine at distinct instants, none
// sooner than defaultRateLimitQuarantineDuration and none later than twice
// it, the same from the reconciler arm and legacy's write, and stable for one
// session and tick.
func TestRateLimitQuarantineSpreadsSessionsLimitedOnOneTick(t *testing.T) {
	now := time.Date(2026, 6, 9, 21, 39, 0, 0, time.UTC)
	floor := now.Add(defaultRateLimitQuarantineDuration)
	ceil := floor.Add(defaultRateLimitQuarantineDuration)
	distinct := map[string]bool{}
	for _, id := range []string{"gc-1", "gc-2", "gc-3", "gc-4", "gc-5", "gc-6", "gc-7", "gc-8"} {
		_, class := rateLimitQuarantine(sessionpkg.Info{ID: id}, now)
		got := class.Get("quarantined_until")
		until, err := time.Parse(time.RFC3339, got)
		if err != nil {
			t.Fatalf("%s: quarantined_until %q: %v", id, got, err)
		}
		if until.Before(floor) || !until.Before(ceil) {
			t.Errorf("%s: quarantined_until %s, want in [%s, %s)", id, got, floor.Format(time.RFC3339), ceil.Format(time.RFC3339))
		}
		if _, again := rateLimitQuarantine(sessionpkg.Info{ID: id}, now); again.Get("quarantined_until") != got {
			t.Errorf("%s: a second write on the same tick moved quarantined_until from %s to %s", id, got, again.Get("quarantined_until"))
		}
		store := newTestStore()
		session := makeBead(id, nil)
		if _, err := recordRateLimitQuarantine(seedSessionInfo(session), sessionFrontDoor(store), &clock.Fake{Time: now}); err != nil {
			t.Fatalf("%s: recordRateLimitQuarantine: %v", id, err)
		}
		syncBeadFromStore(&session, store)
		if legacy := session.Metadata["quarantined_until"]; legacy != got {
			t.Errorf("%s: legacy quarantined_until %s, reconciler arm %s", id, legacy, got)
		}
		distinct[got] = true
	}
	if len(distinct) != 8 {
		t.Errorf("8 sessions rate-limited at %s leave quarantine at %d distinct instants, want 8: %v", now.Format(time.RFC3339), len(distinct), distinct)
	}
}

// rateLimitQuarantineAt is the quarantined_until the rate-limit quarantine
// writes for session id limited at now.
func rateLimitQuarantineAt(t *testing.T, id string, now time.Time) time.Time {
	t.Helper()
	_, class := rateLimitQuarantine(sessionpkg.Info{ID: id}, now)
	until, err := time.Parse(time.RFC3339, class.Get("quarantined_until"))
	if err != nil {
		t.Fatalf("%s: quarantined_until %q: %v", id, class.Get("quarantined_until"), err)
	}
	return until
}

// TestDeterministicFullJitterIsFNV1a pins the inline hash admit's purity needs
// (v2purity: a hash.Hash64 Write is an io.Writer call) to hash/fnv's FNV-1a over
// key, 0 and the RFC3339Nano tick, so every offset is the one fnv.New64a gives.
func TestDeterministicFullJitterIsFNV1a(t *testing.T) {
	ticks := []time.Time{
		time.Date(2026, 6, 9, 21, 39, 0, 0, time.UTC),
		time.Date(2026, 12, 5, 3, 45, 23, 123456789, time.FixedZone("x", -5*3600)),
	}
	for _, key := range []string{"", "gc-1", "gc-2", "gc-sess-\u00e9\x00z"} {
		for _, now := range ticks {
			h := fnv.New64a()
			_, _ = h.Write([]byte(key))
			_, _ = h.Write([]byte{0})
			_, _ = h.Write([]byte(now.UTC().Format(time.RFC3339Nano)))
			sum := h.Sum64()
			for _, spread := range []time.Duration{1, 7 * time.Second, rateLimitQuarantineJitter, time.Duration(1<<63 - 1)} {
				if got, want := deterministicFullJitter(key, now, spread), time.Duration(sum%uint64(spread)); got != want {
					t.Errorf("deterministicFullJitter(%q, %s, %s) = %s, want %s (fnv.New64a)", key, now.Format(time.RFC3339Nano), spread, got, want)
				}
			}
		}
	}
	for _, spread := range []time.Duration{0, -time.Second} {
		if got := deterministicFullJitter("gc-1", ticks[0], spread); got != 0 {
			t.Errorf("deterministicFullJitter spread %s = %s, want 0", spread, got)
		}
	}
}

func TestCheckStability_RateLimitPendingCreateClearsStartedAt(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":              now.Add(-2 * time.Minute).Format(time.RFC3339),
		"session_key":               "keep-session",
		"started_config_hash":       "keep-hash",
		"wake_attempts":             "3",
		"pending_create_claim":      "true",
		"pending_create_started_at": now.Add(-20 * time.Second).Format(time.RFC3339),
	})

	peek := func(_ int) (string, error) {
		return "You've hit your limit, Pro plan\n\n/rate-limit-options", nil
	}

	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Fatal("checkStability should return true when it records a rate-limit hold")
	}
	if session.Metadata["pending_create_claim"] != "" {
		t.Error("pending_create_claim should be cleared after rate-limit detection")
	}
	if session.Metadata["pending_create_started_at"] != "" {
		t.Error("pending_create_started_at should be cleared with pending_create_claim")
	}
}

func TestCheckRateLimitStability_BeforeHealPreservesResumeMetadata(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"state":               "active",
		"last_woke_at":        now.Add(-10 * time.Second).Format(time.RFC3339),
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
	})

	peek := func(_ int) (string, error) {
		return "You've hit your limit, Pro plan\n\n/rate-limit-options", nil
	}

	_, handled, err := checkRateLimitStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), clk, peek)
	syncBeadFromStore(&session, store)
	if err != nil {
		t.Fatalf("recording rate-limit rapid exit: %v", err)
	}
	if !handled {
		t.Fatal("rate-limit rapid exit should be recorded before advisory state healing")
	}

	healStateInfo(&session, false, sessionFrontDoor(store), clk)

	if got := session.Metadata["session_key"]; got != "keep-session" {
		t.Errorf("session_key = %q, want preserved", got)
	}
	if got := session.Metadata["started_config_hash"]; got != "keep-hash" {
		t.Errorf("started_config_hash = %q, want preserved", got)
	}
	if got := session.Metadata["continuation_reset_pending"]; got != "" {
		t.Errorf("continuation_reset_pending = %q, want empty", got)
	}
	if got := session.Metadata["state"]; got != "asleep" {
		t.Errorf("state = %q, want asleep", got)
	}
	if got := session.Metadata["sleep_reason"]; got != "rate_limit" {
		t.Errorf("sleep_reason = %q, want rate_limit", got)
	}
}

func TestCheckRateLimitStability_BatchFailureDoesNotClearLastWokeAt(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	store.metadataBatchErr = errors.New("batch failed")
	dt := newDrainTracker()
	lastWoke := now.Add(-10 * time.Second).Format(time.RFC3339)

	session := makeBead("b1", map[string]string{
		"state":               "active",
		"last_woke_at":        lastWoke,
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
	})
	peek := func(_ int) (string, error) {
		return "You've hit your limit, Pro plan\n\n/rate-limit-options", nil
	}

	_, handled, err := checkRateLimitStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), clk, peek)
	syncBeadFromStore(&session, store)
	if err == nil {
		t.Fatal("rate-limit batch failure should be returned")
	}
	if handled {
		t.Fatal("rate-limit rapid exit should not be handled when persistence fails")
	}
	if got := session.Metadata["last_woke_at"]; got != lastWoke {
		t.Fatalf("last_woke_at = %q, want preserved after failed batch", got)
	}
	if got := session.Metadata["sleep_reason"]; got != "" {
		t.Fatalf("sleep_reason = %q, want unchanged after failed batch", got)
	}
	if got, ok := store.metadata["b1"]["last_woke_at"]; ok {
		t.Fatalf("separate last_woke_at write = %q, want no standalone clear", got)
	}
	if len(store.metadataBatchPatches) != 1 {
		t.Fatalf("metadata batch calls = %d, want 1", len(store.metadataBatchPatches))
	}
	if got, ok := store.metadataBatchPatches[0]["last_woke_at"]; !ok || got != "" {
		t.Fatalf("rate-limit batch last_woke_at = %q, present=%v; want empty value in batch", got, ok)
	}

	store.metadataBatchErr = nil
	_, handled, err = checkRateLimitStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), clk, peek)
	syncBeadFromStore(&session, store)
	if err != nil {
		t.Fatalf("retrying rate-limit detection: %v", err)
	}
	if !handled {
		t.Fatal("rate-limit detection should retry on the next tick after a failed batch")
	}
	healStateInfo(&session, false, sessionFrontDoor(store), clk)

	if got := session.Metadata["session_key"]; got != "keep-session" {
		t.Errorf("session_key = %q, want preserved", got)
	}
	if got := session.Metadata["started_config_hash"]; got != "keep-hash" {
		t.Errorf("started_config_hash = %q, want preserved", got)
	}
	if got := session.Metadata["continuation_reset_pending"]; got != "" {
		t.Errorf("continuation_reset_pending = %q, want empty", got)
	}
	if got := session.Metadata["last_woke_at"]; got != "" {
		t.Errorf("last_woke_at = %q, want cleared by successful quarantine batch", got)
	}
}

func TestCheckRateLimitStability_BatchFailureRetriesAfterStabilityThreshold(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	store.metadataBatchErr = errors.New("batch failed")
	dt := newDrainTracker()
	lastWoke := now.Add(-10 * time.Second).Format(time.RFC3339)

	session := makeBead("b1", map[string]string{
		"state":               "active",
		"last_woke_at":        lastWoke,
		"session_key":         "keep-session",
		"started_config_hash": "keep-hash",
	})
	peek := func(_ int) (string, error) {
		return "You've hit your limit, Pro plan\n\n/rate-limit-options", nil
	}

	_, handled, err := checkRateLimitStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), clk, peek)
	syncBeadFromStore(&session, store)
	if err == nil {
		t.Fatal("initial failed batch should be returned")
	}
	if handled {
		t.Fatal("initial failed batch should not be reported as handled")
	}

	clk.Time = now.Add(stabilityThreshold + time.Second)
	store.metadataBatchErr = nil
	_, handled, err = checkRateLimitStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), clk, peek)
	syncBeadFromStore(&session, store)
	if err != nil {
		t.Fatalf("retrying after stability threshold: %v", err)
	}
	if !handled {
		t.Fatal("rate-limit detection should retry after the crash stability threshold")
	}
	healStateInfo(&session, false, sessionFrontDoor(store), clk)

	if got := session.Metadata["session_key"]; got != "keep-session" {
		t.Errorf("session_key = %q, want preserved", got)
	}
	if got := session.Metadata["started_config_hash"]; got != "keep-hash" {
		t.Errorf("started_config_hash = %q, want preserved", got)
	}
	if got := session.Metadata["continuation_reset_pending"]; got != "" {
		t.Errorf("continuation_reset_pending = %q, want empty", got)
	}
	if got := session.Metadata["sleep_reason"]; got != "rate_limit" {
		t.Errorf("sleep_reason = %q, want rate_limit", got)
	}
}

// TestCheckStability_RateLimitScreen_EmptyPaneStillCountsAsCrash ensures the
// rate-limit detection requires positive evidence in the pane. If peek
// returns nothing matching the rate-limit signature, behavior matches the
// existing crash path: count as a crash, increment wake_attempts.
func TestCheckStability_RateLimitScreen_EmptyPaneStillCountsAsCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":  now.Add(-10 * time.Second).Format(time.RFC3339),
		"wake_attempts": "0",
	})

	peek := func(_ int) (string, error) { return "", nil }

	store.persistRow(session) // the row the accrual reads fresh (mc-uhvqj)
	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Error("rapid exit with no rate-limit signature should report stability failure")
	}
	if got := session.Metadata["wake_attempts"]; got != "1" {
		t.Errorf("wake_attempts = %q, want 1", got)
	}
}

// TestCheckStability_RateLimitScreen_NilPeekFallsBackToCrash ensures
// backward compatibility for call sites that don't supply a peek (subprocess
// providers, test paths). When peek is nil, behavior matches the legacy
// crash-only path.
func TestCheckStability_RateLimitScreen_NilPeekFallsBackToCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":  now.Add(-10 * time.Second).Format(time.RFC3339),
		"wake_attempts": "0",
	})

	store.persistRow(session) // the row the accrual reads fresh (mc-uhvqj)
	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, nil, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Error("rapid exit with nil peek should fall back to crash-counting behavior")
	}
	if got := session.Metadata["wake_attempts"]; got != "1" {
		t.Errorf("wake_attempts = %q, want 1", got)
	}
}

func TestCheckStability_RateLimitScreen_PeekErrorFallsBackToCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":  now.Add(-10 * time.Second).Format(time.RFC3339),
		"wake_attempts": "0",
	})

	peek := func(_ int) (string, error) {
		return "", errors.New("peek failed")
	}

	store.persistRow(session) // the row the accrual reads fresh (mc-uhvqj)
	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Error("rapid exit with peek error should fall back to crash-counting behavior")
	}
	if got := session.Metadata["wake_attempts"]; got != "1" {
		t.Errorf("wake_attempts = %q, want 1", got)
	}
}

// TestCheckStability_TerminalErrorScreen_MarksTerminalNotCrash pins fix-finding
// #2: a non-zombie dead session (running==false, so the reconciler's
// `running && !alive` zombie capture never fires) whose provider screen shows a
// terminal, non-retryable error must be classified terminal here — marked
// unhealthy + drainable so pool sizing excludes its slot — instead of being
// counted as an ordinary crash and retried forever.
func TestCheckStability_TerminalErrorScreen_MarksTerminalNotCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":  now.Add(-10 * time.Second).Format(time.RFC3339),
		"wake_attempts": "3", // a real crash would push us to 4
	})

	peek := func(_ int) (string, error) {
		return "model_not_found: gpt-5.3-codex-spark", nil
	}

	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Fatal("checkStability should return true when it records a terminal provider error")
	}
	if got := session.Metadata["wake_attempts"]; got != "3" {
		t.Errorf("wake_attempts = %q, want 3; a terminal provider error must not count as a crash", got)
	}
	if got := session.Metadata["state"]; got != "asleep" {
		t.Errorf("state = %q, want asleep", got)
	}
	if got := session.Metadata["sleep_reason"]; got != string(sessionpkg.SleepReasonProviderTerminalError) {
		t.Errorf("sleep_reason = %q, want %q", got, string(sessionpkg.SleepReasonProviderTerminalError))
	}
	if got := session.Metadata[sessionProviderTerminalErrorMetadataKey]; got != "model_not_found" {
		t.Errorf("%s = %q, want model_not_found", sessionProviderTerminalErrorMetadataKey, got)
	}
	if got := session.Metadata[sessionHealthStateMetadataKey]; got != "unhealthy" {
		t.Errorf("%s = %q, want unhealthy", sessionHealthStateMetadataKey, got)
	}
	if got := session.Metadata[sessionDrainableMetadataKey]; got != boolMetadata(true) {
		t.Errorf("%s = %q, want %q", sessionDrainableMetadataKey, got, boolMetadata(true))
	}
	// Edge-triggered: last_woke_at cleared so the terminal classification isn't
	// re-evaluated (and can't accrue a wake failure) on the next tick.
	if got := session.Metadata["last_woke_at"]; got != "" {
		t.Errorf("last_woke_at = %q, want cleared after terminal classification", got)
	}
}

// TestCheckStability_CreditBalanceStop_MarksTerminalNotCrash pins the same
// fix-finding #2 shape as TestCheckStability_TerminalErrorScreen above, for
// Claude Code's exhausted-credit stop: a pane showing "Credit balance too
// low · Add funds" is a terminal quota_exceeded provider error — no amount of
// retrying the start can succeed until credit is added or the key changes —
// not an ordinary crash whose wake failures accrue into quarantine.
func TestCheckStability_CreditBalanceStop_MarksTerminalNotCrash(t *testing.T) {
	now := time.Date(2026, 4, 28, 12, 0, 0, 0, time.UTC)
	clk := &clock.Fake{Time: now}
	store := newTestStore()
	dt := newDrainTracker()

	session := makeBead("b1", map[string]string{
		"last_woke_at":  now.Add(-10 * time.Second).Format(time.RFC3339),
		"wake_attempts": "3", // a real crash would push us to 4
	})

	peek := func(_ int) (string, error) {
		return "⏺ Bash(make test)\n" +
			"  ⎿ \u00a0Credit balance too low · Add funds: https://platform.claude.com/settings/billing\n" +
			"╭──────────╮\n" +
			"│ >        │\n" +
			"╰──────────╯\n" +
			" ? for shortcuts", nil
	}

	_, stab := checkStability(seedSessionInfo(session), nil, false, dt, sessionFrontDoor(store), t.TempDir(), clk, peek, nil, nil)
	syncBeadFromStore(&session, store)
	if !stab {
		t.Fatal("checkStability should return true when it records a terminal provider error")
	}
	if got := session.Metadata["wake_attempts"]; got != "3" {
		t.Errorf("wake_attempts = %q, want 3; a terminal provider error must not count as a crash", got)
	}
	if got := session.Metadata["state"]; got != "asleep" {
		t.Errorf("state = %q, want asleep", got)
	}
	if got := session.Metadata["sleep_reason"]; got != string(sessionpkg.SleepReasonProviderTerminalError) {
		t.Errorf("sleep_reason = %q, want %q", got, string(sessionpkg.SleepReasonProviderTerminalError))
	}
	if got := session.Metadata[sessionProviderTerminalErrorMetadataKey]; got != "quota_exceeded" {
		t.Errorf("%s = %q, want quota_exceeded", sessionProviderTerminalErrorMetadataKey, got)
	}
	if got := session.Metadata[sessionHealthStateMetadataKey]; got != "unhealthy" {
		t.Errorf("%s = %q, want unhealthy", sessionHealthStateMetadataKey, got)
	}
	if got := session.Metadata[sessionDrainableMetadataKey]; got != boolMetadata(true) {
		t.Errorf("%s = %q, want %q", sessionDrainableMetadataKey, got, boolMetadata(true))
	}
	// Edge-triggered: last_woke_at cleared so the terminal classification isn't
	// re-evaluated (and can't accrue a wake failure) on the next tick.
	if got := session.Metadata["last_woke_at"]; got != "" {
		t.Errorf("last_woke_at = %q, want cleared after terminal classification", got)
	}
}
