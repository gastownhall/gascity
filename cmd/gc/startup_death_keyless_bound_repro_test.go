package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// The keyless bound repro for the startup-death loop of ga-yj48xi: an
// unnamed (auto-named) desired session whose every Provider.Start dies
// during startup. The pending-create arm already accrues the startup-health
// episode across replacement beads (#46); this guard pins that the
// death-shaped error — the one the committed arm now also accrues — stays
// bounded on that arm too: exactly one attempt per replacement bead up to
// the threshold, then no attempt at all while the episode's hold is in
// force.
func TestKeylessPoolSessionStartupDeathLoopIsBounded(t *testing.T) {
	h := newSessionChaosHarness(t, 20261210001)
	h.createSessionIntent()
	h.assertCreatingIntent()
	sessionName := h.sessionName

	h.env.sp.StartErrors[sessionName] = fmt.Errorf("starting session %q: %w", sessionName, runtime.ErrSessionDiedDuringStartup)
	for i := 0; i < defaultMaxWakeAttempts; i++ {
		if i > 0 {
			h.createReplacementPendingCreateBead()
		}
		if tick := runDesiredPendingCreateTicks(t, h); tick == -1 {
			t.Fatalf("failure %d: pending-create claim never released within 30 ticks", i+1)
		}
	}
	if got, want := h.countRuntimeCalls("Start"), defaultMaxWakeAttempts; got != want {
		t.Fatalf("Start calls = %d, want exactly %d (one attempt per replacement bead, the episode holding every later one)", got, want)
	}

	is := sessionpkg.NewStore(beads.SessionStore{Store: h.env.store})
	episode, err := is.LoadStartupHealthEpisode(sessionName)
	if err != nil {
		t.Fatalf("LoadStartupHealthEpisode: %v", err)
	}
	if episode.ConsecutiveCount != defaultMaxWakeAttempts {
		t.Fatalf("ConsecutiveCount = %d, want %d", episode.ConsecutiveCount, defaultMaxWakeAttempts)
	}
	if episode.QuarantinedUntil.IsZero() || !h.env.clk.Now().Before(episode.QuarantinedUntil) {
		t.Fatalf("episode %+v at %s, want an in-force quarantine", episode, h.env.clk.Now())
	}

	// A still-desired name gets a replacement candidate; while the episode's
	// hold is in force, no further start may be attempted.
	h.createReplacementPendingCreateBead()
	startsBefore := h.countRuntimeCalls("Start")
	for i := 0; i < 3; i++ {
		h.reconcileTick()
		h.env.clk.Advance(time.Minute)
	}
	if got := h.countRuntimeCalls("Start"); got != startsBefore {
		t.Fatalf("Start called %d more time(s) inside the episode hold, want 0", got-startsBefore)
	}
}
