package main

import (
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// canonicalCityStopHolderRow is the #8364 row: the canonical singleton pool
// holder itself — agent_name carries the template's qualified name, no slot
// identity, no pool_slot — asleep from a city stop and holding no work. The
// runtime is gone (no alive/corpse entry is listed for its session name).
func canonicalCityStopHolderRow() beads.Bead {
	return poolRow("gc-1", "worker", 1, "asleep",
		"agent_name", "worker", "pool_slot", "",
		"sleep_reason", string(session.SleepReasonCityStop),
		"slept_at", ago(time.Hour))
}

// canonicalCityStopCity is a persistent (non-one_shot) canonical singleton
// pool: max_active_sessions=1, no namepool.
func canonicalCityStopCity() *config.City {
	return &config.City{Agents: []config.Agent{allocPoolAgent("worker", 1)}}
}

// #8364, selection: a persistent canonical-singleton pool whose holder is
// asleep with sleep_reason=city-stop is reused in place under positive
// demand. The persistent-pool exclusion in reusablePoolSessionInfo skipped
// it, so the canonical reuse tier found nothing and the fresh create failed
// closed on the very name the sleeping row holds
// (errPoolSessionNameUnavailable) — the per-tick stall of the report. With a
// partial read the entry keeps; the selection must take the holder: no
// fresh plan, no canonical-name refusal.
func TestAllocator_CanonicalCityStopHolderSelectedInPlace(t *testing.T) {
	f := newAllocFixture(t, canonicalCityStopCity()).sessions(canonicalCityStopHolderRow())
	f.in.Demand.StorePartial = true
	f.demand("worker", "w-1")
	d := f.decide()
	e := entryOf(t, d, "gc-1")
	if !e.InDesired {
		t.Fatalf("holder = %s/%s in-desired=%v, want the canonical city-stop holder selected in place; entries %v trace %v",
			e.Desired, e.Reason, e.InDesired, entryIDs(d), d.Trace)
	}
	if len(d.Plans) != 0 {
		t.Fatalf("plans = %v, want none: the holder is reused, not replaced", planWork(d))
	}
	for _, tr := range d.Trace {
		if tr.Template == "worker" && strings.Contains(tr.Reason, gateNoSlot) {
			t.Errorf("refusal %q remains: the canonical name must not read unavailable; trace %v", tr.Reason, d.Trace)
		}
	}
}

// TestAllocator_CanonicalCityStopHolderWakesInPlace is #8364's wake: the
// holder selected in place (AC-1) under positive unfilled demand must wake on
// its own bead — the scaled pass fills from it — not sit Sleep (a Keep under
// a partial read), and no fresh create may replace it. The stale-idle case
// keeps a pre-stop detached_at with a sleep policy, the metadata that would
// otherwise suppress the wake: the holder is the pool's only identity, so an
// idle latch that predates the stop wedges the pool forever.
func TestAllocator_CanonicalCityStopHolderWakesInPlace(t *testing.T) {
	t.Parallel()

	wakes := func(t *testing.T, city *config.City, row beads.Bead, shape func(f *allocFixture)) {
		t.Helper()
		f := newAllocFixture(t, city).sessions(row)
		f.demand("worker", "w-1")
		if shape != nil {
			shape(f)
		}
		d := f.decide()
		e := entryOf(t, d, "gc-1")
		if e.Desired != desireWake || e.Reason != "scaled:city-stop" {
			t.Fatalf("holder = %s/%s, want wake/scaled:city-stop; entries %v trace %v",
				e.Desired, e.Reason, entryIDs(d), d.Trace)
		}
		if len(d.Plans) != 0 {
			t.Fatalf("plans = %v, want none: the holder wakes in place, it is not replaced", planWork(d))
		}
	}

	t.Run("store partial", func(t *testing.T) {
		t.Parallel()
		wakes(t, canonicalCityStopCity(), canonicalCityStopHolderRow(),
			func(f *allocFixture) { f.in.Demand.StorePartial = true })
	})
	t.Run("template partial", func(t *testing.T) {
		t.Parallel()
		wakes(t, canonicalCityStopCity(), canonicalCityStopHolderRow(),
			func(f *allocFixture) {
				f.in.Demand.Collected.DefaultPartials = map[string]bool{"worker": true}
			})
	})
	t.Run("clean read", func(t *testing.T) {
		t.Parallel()
		wakes(t, canonicalCityStopCity(), canonicalCityStopHolderRow(), nil)
	})
	t.Run("stale idle metadata", func(t *testing.T) {
		t.Parallel()
		// The city sleeps idle sessions after 10m and the row still carries
		// its pre-stop idle reference: both the awake set's idle-sleep list
		// (the agent's SleepAfterIdle over detached_at) and the pass's sleep
		// policy must yield to the holder's demand wake.
		city := &config.City{Agents: []config.Agent{{
			Name:              "worker",
			MaxActiveSessions: intPtr(1),
			SleepAfterIdle:    "10m",
		}}}
		row := poolRow("gc-1", "worker", 1, "asleep",
			"agent_name", "worker", "pool_slot", "",
			"sleep_reason", string(session.SleepReasonCityStop),
			"slept_at", ago(time.Hour), "detached_at", ago(time.Hour))
		wakes(t, city, row, func(f *allocFixture) {
			f.in.Demand.StorePartial = true
			f.in.SleepPolicies = map[string]resolvedSessionSleepPolicy{"gc-1": {
				Class:     config.SessionSleepInteractiveResume,
				Requested: "10m", Effective: "10m",
				Duration: 10 * time.Minute,
			}}
		})
	})
}
