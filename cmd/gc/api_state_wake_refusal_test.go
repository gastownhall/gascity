package main

import (
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// TestWakeStartRefusal is the one will-not-start predicate (CONTRACT v5.9
// D8 7(a)) the API wake and `gc session wake` share: each refusal arm, and no
// refusal where an override wakes the session (pin_awake on a latched seat,
// assigned work on a latched one, the explicit wake just recorded on a
// latched one when no sleep intent outranks it and no later sleep served it,
// as the reconciler's demand override reads it, and pool demand, unseen here,
// on a non-interactive latch). A drained pool seat is refused pinned or not;
// an asleep pool seat, pinned or not, is not refused but uncertain (it starts
// only for pool demand). Assigned work parked on a dispatch hold overrides the
// latch only when it is in_progress, a claimed ownership fact that stays
// hold-transparent (ga-5736js); held OPEN work is neither wake readiness nor
// keep-awake work, so the latch still refuses. Kills each arm, a false refusal
// for a session the controller starts, and a will_start claimed for a seat
// waiting on demand. An open respawn circuit refuses only under legacy, the
// one reconciler that reads it: under v2 it is stale state. A startup-health
// episode refuses until its hold, its quarantine or its retry backoff alone,
// ends, unless the recorded wake came after its last failure: both
// reconcilers' start gates let that wake's launch through (startupHoldUntil).
func TestWakeStartRefusal(t *testing.T) {
	now := time.Now().UTC()
	earlier, later := now.Add(-time.Hour).Format(time.RFC3339), now.Format(time.RFC3339)
	for name, tc := range map[string]struct {
		agent     config.Agent
		rigs      []config.Rig
		info      sessionpkg.Info
		episode   *sessionpkg.StartupHealthEpisode // the session's startup-health episode, saved under its name
		work      bool
		heldWork  string // status of assigned work parked on hold:external; "" for none
		v2        bool   // the controller latched v2
		want      string
		uncertain bool
	}{
		"suspended city":           {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker"}, want: "city is suspended"},
		"drained pool seat":        {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", PoolManaged: true, MetadataState: "drained"}, want: "drained pool seat"},
		"pinned drained pool seat": {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", PoolManaged: true, MetadataState: "drained", PinAwake: "true"}, want: "drained pool seat"},
		"asleep pool seat":         {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", PoolManaged: true, MetadataState: "asleep"}, uncertain: true},
		"pinned asleep pool seat":  {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", PoolManaged: true, MetadataState: "asleep", PinAwake: "true"}, uncertain: true},
		"open circuit":             {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{ID: "gc-1", Template: "worker", SessionCircuitState: sessionpkg.SessionCircuitStateOpen}, want: "circuit breaker is open"},
		"open circuit under v2":    {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{ID: "gc-1", Template: "worker", SessionCircuitState: sessionpkg.SessionCircuitStateOpen}, v2: true},
		"pinned latch":             {agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"}, info: sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle", PinAwake: "true"}},
		"latch with work":          {agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"}, info: sessionpkg.Info{ID: "gc-1", Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"}, work: true},
		"startable":                {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker"}},
		"no template":              {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "gone"}, want: "no configured agent"},
		"dependency-only":          {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", DependencyOnly: true}, want: "dependency-only"},
		"suspended rig": {
			agent: config.Agent{Name: "worker", Dir: "frontend"}, rigs: []config.Rig{{Name: "frontend", SuspendedOnStart: true}},
			info: sessionpkg.Info{Template: "frontend/worker"}, want: `rig "frontend" is suspended`,
		},
		"dirless rig agent on a live rig": {
			agent: config.Agent{Name: "worker", Scope: "rig"}, rigs: []config.Rig{{Name: "frontend"}},
			info: sessionpkg.Info{Template: "frontend/worker"},
		},
		"dirless rig agent on a suspended rig": {
			agent: config.Agent{Name: "worker", Scope: "rig"}, rigs: []config.Rig{{Name: "frontend", SuspendedOnStart: true}},
			info: sessionpkg.Info{Template: "frontend/worker"}, want: `rig "frontend" is suspended`,
		},
		// The suspended agent is the generic template, which serves every
		// rig: the remedy names it, not the rig-stamped copy, which `gc agent
		// resume` cannot edit.
		"suspended dirless rig agent": {
			agent: config.Agent{Name: "worker", Scope: "rig", Suspended: true}, rigs: []config.Rig{{Name: "frontend"}},
			info: sessionpkg.Info{Template: "frontend/worker"}, want: "agent \"worker\" is suspended; run `gc agent resume worker`",
		},
		"dirless rig agent naming no configured rig": {
			agent: config.Agent{Name: "worker", Scope: "rig"}, rigs: []config.Rig{{Name: "frontend"}},
			info: sessionpkg.Info{Template: "r9/worker"}, want: "no configured agent",
		},
		"suspended agent": {agent: config.Agent{Name: "worker", Suspended: true}, info: sessionpkg.Info{Template: "worker"}, want: "is suspended"},
		"startup quarantine": {
			agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker"},
			episode: &sessionpkg.StartupHealthEpisode{QuarantinedUntil: now.Add(time.Hour)}, want: "startup-health quarantine",
		},
		"startup retry backoff": {
			agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker"},
			episode: &sessionpkg.StartupHealthEpisode{BackoffUntil: now.Add(time.Hour), LastFailureAt: now.Add(-time.Hour)}, want: "startup-health retry backoff",
		},
		"startup hold the recorded wake releases": {
			agent:   config.Agent{Name: "worker"},
			info:    sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", WakeRequest: "explicit", WakeRequestedAt: later},
			episode: &sessionpkg.StartupHealthEpisode{QuarantinedUntil: now.Add(time.Hour), BackoffUntil: now.Add(time.Hour), LastFailureAt: now.Add(-time.Hour)},
		},
		"startup hold a failure since the recorded wake keeps": {
			agent:   config.Agent{Name: "worker"},
			info:    sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", WakeRequest: "explicit", WakeRequestedAt: earlier},
			episode: &sessionpkg.StartupHealthEpisode{QuarantinedUntil: now.Add(time.Hour), LastFailureAt: now}, want: "startup-health quarantine",
		},
		"abandoned create":      {agent: config.Agent{Name: "worker"}, info: sessionpkg.Info{Template: "worker", MetadataState: "creating"}, want: "create never completed"},
		"non-interactive latch": {agent: config.Agent{Name: "worker", SleepAfterIdle: "1m", Attach: boolPtr(false)}, info: sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"}},
		"idle latch":            {agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"}, info: sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"}, want: "idle sleep policy"},
		"latch with a recorded wake": {
			agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"},
			info:  sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle", SleptAt: earlier, WakeRequest: "explicit", WakeRequestedAt: later},
		},
		"latch with a recorded wake a sleep intent outranks": {
			agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"},
			info:  sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle", SleptAt: earlier, WakeRequest: "explicit", WakeRequestedAt: later, SleepIntent: sleepIntentIdle},
			want:  "idle sleep policy",
		},
		"latch with a wake its sleep served": {
			agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"},
			info:  sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle", SleptAt: later, WakeRequest: "explicit", WakeRequestedAt: earlier},
			want:  "idle sleep policy",
		},
		"latch with held open work": {
			agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"}, info: sessionpkg.Info{ID: "gc-1", Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"},
			heldWork: "open", want: "idle sleep policy",
		},
		"latch with held in_progress work": {
			agent: config.Agent{Name: "worker", SleepAfterIdle: "1m"}, info: sessionpkg.Info{ID: "gc-1", Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"},
			heldWork: "in_progress",
		},
	} {
		t.Run(name, func(t *testing.T) {
			store := beads.NewMemStore()
			cs := &controllerState{cityPath: t.TempDir(), cfg: &config.City{Agents: []config.Agent{tc.agent}, Rigs: tc.rigs}, cityBeadStore: store, sp: runtime.NewFake()}
			if name == "suspended city" {
				cs.cfg.Workspace.Suspended = true
			}
			if tc.v2 {
				cs.wake = &controllerWake{planner: &planner{}}
			}
			if tc.work {
				if _, err := store.Create(beads.Bead{Title: "task", Type: "task", Status: "in_progress", Assignee: "gc-1"}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.heldWork != "" {
				held, err := store.Create(beads.Bead{Title: "parked", Type: "task", Assignee: "gc-1", Labels: []string{beadmeta.HoldExternalLabel}})
				if err != nil {
					t.Fatal(err)
				}
				// MemStore.Create always opens a bead, so the status under test is set after.
				if err := store.Update(held.ID, beads.UpdateOpts{Status: &tc.heldWork}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.episode != nil {
				ep := *tc.episode
				ep.SessionName = "worker"
				if err := sessionpkg.NewStore(beads.SessionStore{Store: store}).SaveStartupHealthEpisode(ep); err != nil {
					t.Fatal(err)
				}
			}
			if tc.info.SleepReason == "idle" {
				// Slept by this very policy: legacy's idle latch.
				tc.info.SleepPolicyFingerprint = resolveSessionSleepPolicyInfo(tc.info, cs.cfg, cs.sp).Fingerprint
			}
			got, certain := cs.WakeStartRefusal(tc.info)
			if tc.want == "" && got != "" || tc.want != "" && !strings.Contains(got, tc.want) {
				t.Fatalf("WakeStartRefusal = %q, want %q", got, tc.want)
			}
			if certain == tc.uncertain {
				t.Fatalf("WakeStartRefusal certain = %v, want %v", certain, !tc.uncertain)
			}
		})
	}
}

// The API wake reads assigned work through the city work store, not the
// sessions binding it resolves sessions through: on a split city, work on the
// work store overrides the idle latch.
func TestWakeStartRefusalReadsTheWorkStoreOnASplitCity(t *testing.T) {
	work, binding := beads.NewMemStore(), beads.NewMemStore()
	agent := config.Agent{Name: "worker", SleepAfterIdle: "1m"}
	cs := &controllerState{cityPath: t.TempDir(), cfg: &config.City{Agents: []config.Agent{agent}}, cityBeadStore: work, storageRoutes: splitRoutes(binding), sp: runtime.NewFake()}
	if cs.Stores().Sessions().Store != binding {
		t.Fatal("fixture: the sessions store is not the binding")
	}
	if _, err := work.Create(beads.Bead{Title: "task", Type: "task", Status: "in_progress", Assignee: "gc-1"}); err != nil {
		t.Fatal(err)
	}
	info := sessionpkg.Info{ID: "gc-1", Template: "worker", SessionNameMetadata: "worker", SleepReason: "idle"}
	info.SleepPolicyFingerprint = resolveSessionSleepPolicyInfo(info, cs.cfg, cs.sp).Fingerprint
	if got, _ := cs.WakeStartRefusal(info); got != "" {
		t.Fatalf("WakeStartRefusal = %q, want none: the work store's claim overrides the latch", got)
	}
}

// TestWakeStartRefusalReadsTheQuarantineInTheSessionsBinding pins the
// startup-health read to the sessions class on a split city (typed-stores
// T6c): a quarantine episode recorded in the sessions binding refuses the
// wake, though the work store beside it holds none.
func TestWakeStartRefusalReadsTheQuarantineInTheSessionsBinding(t *testing.T) {
	work, binding := beads.NewMemStore(), beads.NewMemStore()
	cs := &controllerState{cityPath: t.TempDir(), cfg: &config.City{Agents: []config.Agent{{Name: "worker"}}}, cityBeadStore: work, storageRoutes: splitRoutes(binding), sp: runtime.NewFake()}
	if err := sessionpkg.NewStore(beads.SessionStore{Store: binding}).SaveStartupHealthEpisode(sessionpkg.StartupHealthEpisode{
		SessionName: "worker", QuarantinedUntil: time.Now().Add(time.Hour),
	}); err != nil {
		t.Fatal(err)
	}
	info := sessionpkg.Info{Template: "worker", SessionNameMetadata: "worker"}
	if got, _ := cs.WakeStartRefusal(info); !strings.Contains(got, "startup-health quarantine") {
		t.Fatalf("WakeStartRefusal = %q, want the binding's startup-health quarantine", got)
	}
}

// TestWakeStartRefusalRefusesUnknownStateRows: a row in a state the
// controller skips is refused for certain, naming the raw state and the close
// that releases it, with or without a loaded city config, so the API wake
// answers 409 wake-will-not-start. Kills a predicate that returns early on a
// nil config or never consults the controller's skip.
func TestWakeStartRefusalRefusesUnknownStateRows(t *testing.T) {
	for _, withConfig := range []bool{true, false} {
		for _, info := range []sessionpkg.Info{
			{ID: "gc-1", Template: "worker", MetadataState: "future-state"},
			{ID: "gc-1", Template: "worker", MetadataState: "archived", ContinuityEligible: "true"},
		} {
			cs := &controllerState{cityPath: t.TempDir(), cityBeadStore: beads.NewMemStore(), sp: runtime.NewFake()}
			if withConfig {
				cs.cfg = &config.City{Agents: []config.Agent{{Name: "worker"}}}
			}
			got, certain := cs.WakeStartRefusal(info)
			if !certain || !strings.Contains(got, `"`+info.MetadataState+`"`) || !strings.Contains(got, "gc session close gc-1") {
				t.Fatalf("config=%v state=%q: WakeStartRefusal = %q, certain %v; want a certain refusal naming the state and `gc session close gc-1`", withConfig, info.MetadataState, got, certain)
			}
		}
	}
}
