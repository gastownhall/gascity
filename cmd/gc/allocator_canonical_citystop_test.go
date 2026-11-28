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
func canonicalCityStopHolderRow(id string) beads.Bead {
	return poolRow(id, "worker", 1, "asleep",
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
	f := newAllocFixture(t, canonicalCityStopCity()).sessions(canonicalCityStopHolderRow("gc-1"))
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
