package main

import (
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/session"
)

// seedStartupHealthEpisode saves ep into mem via the same session-store
// serialization path production code reads (cliSessionFrontDoor wraps mem
// verbatim absent a [beads.classes.sessions] relocation), so tests exercise
// the real metadata shape instead of a hand-rolled duplicate of it.
func seedStartupHealthEpisode(t *testing.T, mem beads.Store, ep session.StartupHealthEpisode) {
	t.Helper()
	s := session.NewStore(beads.SessionStore{Store: mem})
	if err := s.SaveStartupHealthEpisode(ep); err != nil {
		t.Fatalf("seeding startup-health episode %q: %v", ep.SessionName, err)
	}
}

func TestStartupHealthEpisodesCheckNoEpisodesIsOK(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStore()

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(path string) (beads.Store, error) {
		if path != cityDir {
			t.Fatalf("unexpected store path %q", path)
		}
		return store, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (no episodes recorded): %#v", result.Status, result)
	}
}

func TestStartupHealthEpisodesCheckBelowThresholdIsOK(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-1",
		ConsecutiveCount: 2,
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (below wake-attempt threshold): %#v", result.Status, result)
	}
	if len(result.Details) != 0 {
		t.Errorf("Details = %v, want empty (healthy episodes must not surface)", result.Details)
	}
}

func TestStartupHealthEpisodesCheckAtThresholdIsError(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	now := time.Now().UTC().Truncate(time.Second) // recent: a stale fixed date would read as dormant
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-2",
		ConsecutiveCount: 5,
		Kind:             session.FailureKind("startup_death"),
		FirstFailureAt:   now.Add(-20 * time.Minute),
		LastFailureAt:    now,
		QuarantinedUntil: now.Add(5 * time.Minute),
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (at/above wake-attempt threshold): %#v", result.Status, result)
	}
	if result.Severity != doctor.SeverityBlocking {
		t.Errorf("Severity = %v, want SeverityBlocking", result.Severity)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "chaos-worker-2") {
		t.Errorf("Details missing session name:\n%s", details)
	}
	if !strings.Contains(details, "startup_death") {
		t.Errorf("Details missing episode kind:\n%s", details)
	}
}

func TestStartupHealthEpisodesCheckStalledResetKindIsDistinguished(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-stalled",
		ConsecutiveCount: 5,
		Kind:             session.FailureKind("stalled_reset"),
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "stalled_reset") {
		t.Errorf("Details missing actual stored kind stalled_reset:\n%s", details)
	}
	if strings.Contains(details, "startup_death") {
		t.Errorf("Details wrongly hardcodes startup_death for a stalled_reset episode:\n%s", details)
	}
}

func TestStartupHealthEpisodesCheckMixedKindsBothDistinguished(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-a",
		ConsecutiveCount: 5,
		Kind:             session.FailureKind("stalled_reset"),
	})
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-b",
		ConsecutiveCount: 5,
		Kind:             session.FailureKind("startup_death"),
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %#v", result.Status, result)
	}
	if len(result.Details) != 2 {
		t.Fatalf("Details = %v, want 2 entries (one per episode)", result.Details)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "stalled_reset") {
		t.Errorf("Details missing stalled_reset kind:\n%s", details)
	}
	if !strings.Contains(details, "startup_death") {
		t.Errorf("Details missing startup_death kind:\n%s", details)
	}
}

func TestStartupHealthEpisodesCheckActiveQuarantineBelowThresholdIsError(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-quarantined",
		ConsecutiveCount: 2,
		QuarantinedUntil: time.Now().Add(1 * time.Hour),
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (active quarantine below count threshold must still surface): %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "chaos-worker-quarantined") {
		t.Errorf("Details missing quarantined session below threshold:\n%s", details)
	}
}

func TestStartupHealthEpisodesCheckRendersRequiredFields(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	now := time.Now().UTC().Truncate(time.Second) // recent: a stale fixed date would read as dormant
	first := now.Add(-30 * time.Minute)
	last := now
	quarantinedUntil := now.Add(10 * time.Minute)
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-fields",
		ConsecutiveCount: 5,
		Kind:             session.FailureKindTimeout,
		FirstFailureAt:   first,
		LastFailureAt:    last,
		QuarantinedUntil: quarantinedUntil,
		AlertDisposition: session.AlertDispositionPending,
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	for _, want := range []string{
		string(session.FailureKindTimeout),
		first.Format(time.RFC3339),
		last.Format(time.RFC3339),
		quarantinedUntil.Format(time.RFC3339),
		string(session.AlertDispositionPending),
	} {
		if !strings.Contains(details, want) {
			t.Errorf("Details missing required field %q:\n%s", want, details)
		}
	}
}

func TestStartupHealthEpisodesCheckRecoveredEpisodeIsOK(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	seedStartupHealthEpisode(t, mem, session.ClearStartupHealthEpisode("chaos-worker-3"))

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusOK {
		t.Fatalf("status = %v, want ok (episode cleared on successful start): %#v", result.Status, result)
	}
}

func TestStartupHealthEpisodesCheckMalformedEpisodeIsError(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStoreFrom(0, []beads.Bead{
		{
			ID:     "SH-1",
			Title:  "Startup health: (malformed)",
			Type:   session.StartupHealthEpisodeType,
			Status: "open",
			Metadata: map[string]string{
				session.StartupHealthConsecutiveMetadataKey: "5",
			},
		},
	}, nil)

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (malformed episode missing session name): %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "malformed") {
		t.Errorf("Details missing malformed marker:\n%s", details)
	}
}

func TestStartupHealthEpisodesCheckDuplicateSessionNamesBothReported(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStoreFrom(0, []beads.Bead{
		{
			ID:     "SH-1",
			Type:   session.StartupHealthEpisodeType,
			Status: "open",
			Metadata: map[string]string{
				session.StartupHealthSessionNameMetadataKey: "dup-worker",
				session.StartupHealthConsecutiveMetadataKey: "5",
			},
		},
		{
			ID:     "SH-2",
			Type:   session.StartupHealthEpisodeType,
			Status: "open",
			Metadata: map[string]string{
				session.StartupHealthSessionNameMetadataKey: "dup-worker",
				session.StartupHealthConsecutiveMetadataKey: "6",
			},
		},
	}, nil)

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %#v", result.Status, result)
	}
	count := strings.Count(strings.Join(result.Details, "\n"), "dup-worker")
	if count != 2 {
		t.Errorf("\"dup-worker\" appears %d times in Details, want 2 (both duplicate episodes must be reported, no dedup)", count)
	}
}

func TestStartupHealthEpisodesCheckStoreErrorIsGraceful(t *testing.T) {
	cityDir := t.TempDir()
	boom := errors.New("store offline")

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return nil, boom
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning (store outage is an infra hiccup, not a finding): %#v", result.Status, result)
	}
}

func TestStartupHealthEpisodesCheckDeterministicOrdering(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	for _, name := range []string{"zeta", "alpha", "mu"} {
		seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{SessionName: name, ConsecutiveCount: 5})
	}

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error: %#v", result.Status, result)
	}
	if !sort.StringsAreSorted(result.Details) {
		t.Errorf("Details not sorted: %v", result.Details)
	}
}

func TestStartupHealthEpisodesCheckCanFixIsFalse(t *testing.T) {
	check := newStartupHealthEpisodesCheck(&config.City{}, t.TempDir(), nil)
	if check.CanFix() {
		t.Fatal("expected CanFix to return false; this check is detection-only")
	}
}

func TestStartupHealthEpisodesCheckWarmupEligibleIsFalse(t *testing.T) {
	check := newStartupHealthEpisodesCheck(&config.City{}, t.TempDir(), nil)
	if check.WarmupEligible() {
		t.Fatal("expected WarmupEligible to return false; this check is not part of the gc start warm-up scan")
	}
}

func TestStartupHealthEpisodesCheckNeverLeaksLastDetail(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	const secret = "sk-secret123"
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "leaky-worker",
		ConsecutiveCount: 5,
		LastDetail:       "auth failed: token " + secret,
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	if strings.Contains(result.Message, secret) {
		t.Errorf("Message leaks LastDetail: %q", result.Message)
	}
	if strings.Contains(strings.Join(result.Details, "\n"), secret) {
		t.Errorf("Details leak LastDetail: %v", result.Details)
	}
	if strings.Contains(result.FixHint, secret) {
		t.Errorf("FixHint leaks LastDetail: %q", result.FixHint)
	}
}

// TestStartupHealthEpisodesCheckReportsTheEffectiveHoldNotJustTheQuarantine
// pins that the rendered detail names the instant starts are ACTUALLY held
// until. Past the threshold the quarantine is re-stamped at a fixed 5m on
// every failure while the retry backoff keeps growing to its 30m cap, so
// rendering QuarantinedUntil alone would tell an operator starts resume in
// five minutes when the gate will in fact refuse for half an hour (sr-xf2xj).
func TestStartupHealthEpisodesCheckReportsTheEffectiveHoldNotJustTheQuarantine(t *testing.T) {
	cityDir := t.TempDir()
	mem := beads.NewMemStore()
	now := time.Now().UTC().Truncate(time.Second)
	backoffUntil := now.Add(30 * time.Minute)
	seedStartupHealthEpisode(t, mem, session.StartupHealthEpisode{
		SessionName:      "chaos-worker-held",
		ConsecutiveCount: 8,
		Kind:             session.FailureKindTimeout,
		FirstFailureAt:   now.Add(-2 * time.Hour),
		LastFailureAt:    now,
		QuarantinedUntil: now.Add(5 * time.Minute),
		BackoffUntil:     backoffUntil,
	})

	result := newStartupHealthEpisodesCheck(&config.City{}, cityDir, func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})

	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "held_until="+backoffUntil.Format(time.RFC3339)) {
		t.Errorf("Details must report the effective hold (backoff, %s), not just the quarantine:\n%s",
			backoffUntil.Format(time.RFC3339), details)
	}
}

// runStartupHealthEpisodesCheck seeds the episodes into one store and runs the
// check against it.
func runStartupHealthEpisodesCheck(t *testing.T, eps ...session.StartupHealthEpisode) *doctor.CheckResult {
	t.Helper()
	mem := beads.NewMemStore()
	for _, ep := range eps {
		seedStartupHealthEpisode(t, mem, ep)
	}
	return newStartupHealthEpisodesCheck(&config.City{}, t.TempDir(), func(_ string) (beads.Store, error) {
		return mem, nil
	}).Run(&doctor.CheckContext{})
}

// TestStartupHealthEpisodesCheckDormantEpisodeIsWarning pins that an episode
// whose hold is over and whose last failure is more than an hour old is
// reported as a WARN, not a blocking ERROR: nothing is holding the session
// and nothing has tried to start it since, so the episode is stale state that
// clears on the next successful start, not a start that keeps failing.
func TestStartupHealthEpisodesCheckDormantEpisodeIsWarning(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	const secret = "sk-dormant-secret"
	result := runStartupHealthEpisodesCheck(t, session.StartupHealthEpisode{
		SessionName:      "dormant-worker",
		ConsecutiveCount: 6,
		Kind:             session.FailureKind("startup_death"),
		FirstFailureAt:   now.Add(-5 * time.Hour),
		LastFailureAt:    now.Add(-3 * time.Hour),
		QuarantinedUntil: now.Add(-170 * time.Minute),
		LastDetail:       "auth failed: token " + secret,
	})

	if result.Status != doctor.StatusWarning {
		t.Fatalf("status = %v, want warning (hold over, last failure older than 1h): %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	if !strings.Contains(details, "dormant-worker") || !strings.Contains(details, "startup_death") {
		t.Errorf("Details must still name the dormant session and its kind:\n%s", details)
	}
	if !strings.Contains(result.Message, "dormant") {
		t.Errorf("Message must say the episodes are dormant: %q", result.Message)
	}
	if !strings.Contains(result.FixHint, "next successful start") {
		t.Errorf("FixHint must say the episode clears on the next successful start: %q", result.FixHint)
	}
	if strings.Contains(result.Message+result.FixHint+details, secret) {
		t.Errorf("a dormant warning leaks LastDetail: %#v", result)
	}
}

// TestStartupHealthEpisodesCheckActivelyQuarantinedOldFailureIsError pins that
// a hold still in force keeps the episode ACTIVE however old the last failure.
func TestStartupHealthEpisodesCheckActivelyQuarantinedOldFailureIsError(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	result := runStartupHealthEpisodesCheck(t, session.StartupHealthEpisode{
		SessionName:      "held-worker",
		ConsecutiveCount: 6,
		LastFailureAt:    now.Add(-3 * time.Hour),
		QuarantinedUntil: now.Add(10 * time.Minute),
	})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (quarantine still in force): %#v", result.Status, result)
	}
}

// TestStartupHealthEpisodesCheckRetryBackoffStillHoldsIsError pins that the
// dormancy test reads the EFFECTIVE hold (StartHoldUntil), not the quarantine
// alone: an expired quarantine under a live backoff is still held.
func TestStartupHealthEpisodesCheckRetryBackoffStillHoldsIsError(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	result := runStartupHealthEpisodesCheck(t, session.StartupHealthEpisode{
		SessionName:      "backoff-worker",
		ConsecutiveCount: 8,
		LastFailureAt:    now.Add(-3 * time.Hour),
		QuarantinedUntil: now.Add(-2 * time.Hour),
		BackoffUntil:     now.Add(10 * time.Minute),
	})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (retry backoff still holds starts): %#v", result.Status, result)
	}
}

// TestStartupHealthEpisodesCheckHoldOverButRecentFailureIsError pins the one
// hour threshold: a hold that has just ended, after a failure within the hour,
// is a session that may fail again on its next start, so it stays an ERROR.
func TestStartupHealthEpisodesCheckHoldOverButRecentFailureIsError(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	result := runStartupHealthEpisodesCheck(t, session.StartupHealthEpisode{
		SessionName:      "recent-worker",
		ConsecutiveCount: 6,
		LastFailureAt:    now.Add(-30 * time.Minute),
		QuarantinedUntil: now.Add(-10 * time.Minute),
	})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (last failure within the hour): %#v", result.Status, result)
	}
}

// TestStartupHealthEpisodesCheckUnknownLastFailureIsError pins that an episode
// with no recorded last failure cannot be proven dormant, so it stays an ERROR.
func TestStartupHealthEpisodesCheckUnknownLastFailureIsError(t *testing.T) {
	result := runStartupHealthEpisodesCheck(t, session.StartupHealthEpisode{
		SessionName:      "untimed-worker",
		ConsecutiveCount: 6,
	})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (no last-failure time, so dormancy is unproven): %#v", result.Status, result)
	}
}

// TestStartupHealthEpisodesCheckDormantAndActiveMixedIsError pins that one
// active episode keeps the whole check an ERROR and that the dormant one is
// still listed beside it.
func TestStartupHealthEpisodesCheckDormantAndActiveMixedIsError(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	result := runStartupHealthEpisodesCheck(t,
		session.StartupHealthEpisode{
			SessionName:      "dormant-worker",
			ConsecutiveCount: 6,
			LastFailureAt:    now.Add(-3 * time.Hour),
			QuarantinedUntil: now.Add(-170 * time.Minute),
		},
		session.StartupHealthEpisode{
			SessionName:      "active-worker",
			ConsecutiveCount: 6,
			LastFailureAt:    now.Add(-time.Minute),
			QuarantinedUntil: now.Add(4 * time.Minute),
		})

	if result.Status != doctor.StatusError {
		t.Fatalf("status = %v, want error (one active episode): %#v", result.Status, result)
	}
	details := strings.Join(result.Details, "\n")
	for _, want := range []string{"dormant-worker", "active-worker"} {
		if !strings.Contains(details, want) {
			t.Errorf("Details missing %q:\n%s", want, details)
		}
	}
}
