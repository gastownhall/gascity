package main

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// TestReconcileSessionBeads_CanonicalSingletonCityStopHolderWakesUnderDemand
// is #8364 on legacy: a canonical singleton pool (max_active_sessions=1, no
// namepool, no min floor) whose holder is asleep from a city stop, desired
// under positive pool demand with a stale pre-stop idle reference under an
// interactive sleep policy, is started on its own bead. The demand-driven
// passes gave an asleep holder no wake (only the min-active pass revived
// city-stop sleepers, #2739), so the pool sat cold while its name stayed
// unclaimable; the idle policy must not swallow the wake either, for the same
// reason routed demand outranks it — no sibling and no fresh create can take
// the holder's place.
func TestReconcileSessionBeads_CanonicalSingletonCityStopHolderWakesUnderDemand(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep: config.SessionSleepConfig{
			InteractiveResume: "60s",
		},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
		}},
	}
	env.addDesired("worker", "worker", false)
	session := env.createSessionBead("worker", "worker")
	stale := env.clk.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&session, map[string]string{
		"state":        "asleep",
		"sleep_reason": "city-stop",
		"detached_at":  stale,
		"last_woke_at": stale,
	})

	woken := env.reconcileWithPoolDesired([]beads.Bead{session}, map[string]int{"worker": 1})
	if woken != 1 {
		t.Fatalf("woken = %d, want 1; stderr=%s", woken, env.stderr.String())
	}
	if !env.sp.IsRunning("worker") {
		t.Fatal("the canonical city-stop holder should start under pool demand")
	}
	got, err := env.store.Get(session.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("the holder was closed instead of woken in place")
	}
	if got.Metadata["config_wake_suppressed"] == "true" {
		t.Fatal("the canonical holder's demand wake was suppressed by the interactive idle policy")
	}
}
