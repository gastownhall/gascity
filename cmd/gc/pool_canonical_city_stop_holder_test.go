package main

import (
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// canonicalCityStopHolderInfo is a persistent canonical-singleton pool row
// left asleep by a city stop: it still names the pool's canonical identity,
// so a fresh create of that identity is refused while it stays open.
func canonicalCityStopHolderInfo(template string) session.Info {
	return session.Info{
		ID:                  "session-city-stop-holder",
		Template:            template,
		AgentName:           template,
		SessionNameMetadata: strings.ReplaceAll(template, "/", "--"),
		PoolManaged:         true,
		MetadataState:       "asleep",
		SleepReason:         string(session.SleepReasonCityStop),
	}
}

// Covers AC-1: a persistent canonical-singleton pool's city-stop sleeper is
// reusable, so selection takes the identity back instead of planning a fresh
// create the canonical claim refuses. Every other exclusion still applies.
func TestReusablePoolSessionInfo_PersistentCanonicalCityStopHolderIsReusable(t *testing.T) {
	t.Parallel()

	singleton := &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(1)}
	template := singleton.QualifiedName()
	holder := canonicalCityStopHolderInfo(template)

	if !reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, holder, nil) {
		t.Fatalf("persistent canonical city-stop holder not reusable; its identity stays held forever (session %s)", holder.ID)
	}
	for label, ident := range map[string]func(*session.Info){
		"alias": func(i *session.Info) { i.AgentName, i.Alias = "", template },
		"title": func(i *session.Info) { i.AgentName, i.Title = "", template },
		"label": func(i *session.Info) { i.AgentName, i.Labels = "", []string{"agent:" + template} },
	} {
		row := holder
		ident(&row)
		if !reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, row, nil) {
			t.Errorf("%s-identified canonical city-stop holder not reusable", label)
		}
	}

	refused := map[string]struct {
		agent *config.Agent
		row   func(session.Info) session.Info
		bp    *agentBuildParams
	}{
		"expanding pool": {
			agent: &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(3)},
			row:   func(i session.Info) session.Info { return i },
		},
		"unlimited pool": {
			agent: &config.Agent{Name: "worker", Dir: "repo"},
			row:   func(i session.Info) session.Info { return i },
		},
		"namepool singleton": {
			agent: &config.Agent{Name: "worker", Dir: "repo", MaxActiveSessions: intPtr(1), NamepoolNames: []string{"furiosa"}},
			row:   func(i session.Info) session.Info { return i },
		},
		"noncanonical row": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.AgentName = template + "-1"
				return i
			},
		},
		"idle sleeper": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = string(session.SleepReasonIdle)
				return i
			},
		},
		"idle-timeout sleeper": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = string(session.SleepReasonIdleTimeout)
				return i
			},
		},
		"drained": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SleepReason = "drained"
				return i
			},
		},
		"manual": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.SessionOrigin = "manual"
				return i
			},
		},
		"named": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.ConfiguredNamedIdentity = template
				i.ConfiguredNamedSession = true
				return i
			},
		},
		"assigned work under alias": {
			agent: singleton,
			row: func(i session.Info) session.Info {
				i.Alias = template
				return i
			},
			bp: &agentBuildParams{assignedWorkBeads: []beads.Bead{{ID: "w-1", Status: "in_progress", Assignee: template}}},
		},
		"assigned work under session name": {
			agent: singleton,
			row:   func(i session.Info) session.Info { return i },
			bp:    &agentBuildParams{assignedWorkBeads: []beads.Bead{{ID: "w-1", Status: "open", Assignee: holder.SessionNameMetadata}}},
		},
	}
	for label, tc := range refused {
		bp := tc.bp
		if bp == nil {
			bp = &agentBuildParams{}
		}
		if reusablePoolSessionInfo(bp, tc.agent, tc.agent.QualifiedName(), tc.row(holder), nil) {
			t.Errorf("%s: reusable, want refused: the carve-out is the canonical singleton's no-work city-stop sleeper only", label)
		}
	}
	if reusablePoolSessionInfo(&agentBuildParams{}, singleton, template, holder, map[string]bool{holder.ID: true}) {
		t.Errorf("used holder reusable, want refused")
	}
}

// Covers AC-1: v2 realization of a persistent canonical singleton with
// positive demand selects its city-stop sleeper rather than planning a fresh
// create that the canonical claim refuses as name-unavailable.
func TestAllocator_CanonicalCityStopHolderSelectedNotReminted(t *testing.T) {
	cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 1)}}
	name := singletonRuntimeName(t, cfg, "worker")
	holder := sessionRow("gc-1", "template", "worker", "state", "asleep", "sleep_reason", "city-stop",
		"pool_managed", "true", "session_name", name, "agent_name", "worker", "generation", "1")
	d := newAllocFixture(t, cfg).sessions(holder).demand("worker", "w-1").decide()
	if len(d.Plans) != 0 {
		t.Fatalf("plans = %+v, want none: the holder keeps the canonical identity", d.Plans)
	}
	if traceHas(d, gateNoSlot) {
		t.Fatalf("trace %v: the holder was refused as a fresh-name collision", d.Trace)
	}
	if e := entryOf(t, d, "gc-1"); !e.InDesired {
		t.Fatalf("holder = %s/%s indesired=%v, want selected (entries %v, trace %v)", e.Desired, e.Reason, e.InDesired, entryIDs(d), d.Trace)
	}
}

// Covers AC-2: demand wakes the selected canonical city-stop holder in place
// (scaled:city-stop) on a clean read and under a global or template
// partial-read retention, and a stale pre-stop idle timestamp does not
// suppress that wake.
func TestAllocator_CanonicalCityStopHolderWakesInPlace(t *testing.T) {
	for _, tc := range []struct {
		label string
		setup func(*allocFixture)
	}{
		{"clean read", func(*allocFixture) {}},
		{"global partial", func(f *allocFixture) { f.in.Demand.StorePartial = true }},
		{"template partial retention", func(f *allocFixture) {
			f.in.Demand.Collected.DefaultPartials = map[string]bool{"worker": true}
		}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			agent := allocPoolAgent("worker", 1)
			agent.SleepAfterIdle = "30s"
			cfg := &config.City{Agents: []config.Agent{agent}}
			name := singletonRuntimeName(t, cfg, "worker")
			holder := sessionRow("gc-1", "template", "worker", "state", "asleep", "sleep_reason", "city-stop",
				"pool_managed", "true", "session_name", name, "agent_name", "worker", "generation", "1",
				"detached_at", ago(time.Hour))
			f := newAllocFixture(t, cfg).sessions(holder).demand("worker", "w-1")
			tc.setup(f)
			d := f.decide()
			if len(d.Plans) != 0 {
				t.Fatalf("plans = %+v, want none: the holder is woken, not reminted", d.Plans)
			}
			if e := entryOf(t, d, "gc-1"); e.Desired != desireWake || e.Reason != "scaled:city-stop" {
				t.Fatalf("holder = %s/%s, want %s/scaled:city-stop (trace %v)", e.Desired, e.Reason, desireWake, d.Trace)
			}
		})
	}
}

// partialHolderSim is the persistent canonical singleton's city-stop holder
// with routed work, on a sim whose rig leg's reads fail every patrol, so
// every pass reads the census partial and withholds destructive closes.
func partialHolderSim(t *testing.T) *sim {
	t.Helper()
	holder := sessionRow("gc-1",
		"template", "worker", "state", "asleep", "pool_managed", "true",
		"session_name", "s-gc-1", "agent_name", "worker", "alias", "worker",
		"generation", "1", "sleep_reason", "city-stop", "slept_at", rowAt(-time.Minute),
		"detached_at", rowAt(-time.Hour))
	work := beads.Bead{ID: "gw-1", Title: "work", Type: "task", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker"}}
	s := scripted(t, nil, holder, work)
	s.cfg.Agents[0].MaxActiveSessions = intPtr(1)
	s.cfg.Agents[0].SleepAfterIdle = "30s"
	if !s.cfg.Agents[0].UsesCanonicalSingletonPoolIdentity() {
		t.Fatal("setup: worker must use the canonical singleton pool identity")
	}
	dark := failingListStore{s.legs[1].cache}
	s.env.RigStores = func() map[string]beads.Store { return map[string]beads.Store{simRigLeg: dark} }
	return s
}

// Covers AC-2: on v2, repeated partial-read patrols start the existing
// canonical city-stop holder; it is never closed and no replacement row is
// minted.
func TestSimPersistentCanonicalPoolCityStopSleeperWakesUnderPartialRead(t *testing.T) {
	s := partialHolderSim(t)
	started := func() bool { return s.object("s-gc-1") != 0 }
	for range 8 {
		if started() {
			break
		}
		s.tick()
		if got, err := s.legs[0].backing.Get("gc-1"); err != nil || got.Status == "closed" {
			t.Fatalf("holder gc-1 closed or unreadable (err %v): the revival must not retire it", err)
		}
	}
	if !started() {
		t.Fatalf("holder never started in 8 partial patrols; row %v; violated %q", s.gc1(), s.failures)
	}
	rows, err := s.legs[0].backing.List(beads.ListQuery{Type: sessionBeadType, AllowScan: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if r.ID != "gc-1" && r.Metadata["template"] == "worker" {
			t.Fatalf("replacement row %s minted beside the holder", r.ID)
		}
	}
	if got, _ := s.legs[0].backing.Get("gc-1"); got.Status == "closed" {
		t.Fatal("holder gc-1 closed")
	}
}

// Covers AC-2: on legacy, repeated partial-read patrols start the existing
// canonical city-stop holder, unsuppressed by its stale pre-stop idle
// timestamp or the interactive sleep policy, and never close it.
func TestLegacyPersistentCanonicalPoolCityStopSleeperWakesUnderPartialRead(t *testing.T) {
	env := newReconcilerTestEnv(t)
	env.cfg = &config.City{
		SessionSleep: config.SessionSleepConfig{InteractiveResume: "60s"},
		Agents: []config.Agent{{
			Name:              "worker",
			StartCommand:      "true",
			MaxActiveSessions: intPtr(1),
			SleepAfterIdle:    "30s",
		}},
	}
	env.addDesired("worker", "worker", false)
	holder := env.createSessionBead("worker", "worker")
	stale := env.clk.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	env.setSessionMetadata(&holder, map[string]string{
		"pool_managed": "true",
		"sleep_reason": "city-stop",
		"slept_at":     env.clk.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
		"detached_at":  stale,
		"last_woke_at": stale,
	})
	for range 2 {
		got, err := env.store.Get(holder.ID)
		if err != nil {
			t.Fatalf("store.Get: %v", err)
		}
		if got.Status == "closed" {
			t.Fatalf("holder closed (%v): the revival must not retire it; stderr=%s", got.Metadata, env.stderr.String())
		}
		env.reconcilePartial([]beads.Bead{got}, true)
	}
	if !env.sp.IsRunning("worker") {
		t.Fatalf("holder not started under partial reads; stderr=%s", env.stderr.String())
	}
	got, err := env.store.Get(holder.ID)
	if err != nil {
		t.Fatalf("store.Get: %v", err)
	}
	if got.Status == "closed" {
		t.Fatal("holder closed")
	}
	if got.Metadata["config_wake_suppressed"] == "true" {
		t.Fatal("canonical city-stop wake suppressed by the interactive sleep policy")
	}
}

// Covers AC-3: the canonical city-stop revival neither starts the holder on
// an unknown runtime, nor drains it there, nor wakes it past a deliberate
// hold (an operator suspend, a wait, or a live or unreadable hold or
// quarantine timer), and mints no replacement beside it. Each guard runs
// beside its positive control, the same row unguarded, which the revival
// wakes as a start candidate, so the table pins what blocks, not the shape.
func TestAllocator_CanonicalCityStopHolderRevivalHonorsRuntimeAndHoldGuards(t *testing.T) {
	future := allocNow.Add(time.Hour).Format(time.RFC3339)
	for _, tc := range []struct {
		label   string
		meta    []string
		unknown bool
		partial bool
		control bool
	}{
		{label: "control: a complete pass observes it gone and may start", control: true},
		{label: "control: the unheld row wakes under a partial read", partial: true, control: true},
		{label: "unknown runtime", unknown: true},
		{label: "operator suspend", meta: []string{"sleep_intent", "user-hold", "held_until", future}},
		{label: "live hold timer", meta: []string{"held_until", future}},
		{label: "unreadable hold timer", meta: []string{"held_until", "not-a-time"}},
		{label: "live quarantine", meta: []string{"quarantined_until", future}},
		{label: "unreadable quarantine", meta: []string{"quarantined_until", "not-a-time"}},
		{label: "wait hold", meta: []string{"wait_hold", "true"}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			cfg := &config.City{Agents: []config.Agent{allocPoolAgent("worker", 1)}}
			name := singletonRuntimeName(t, cfg, "worker")
			meta := append([]string{
				"template", "worker", "state", "asleep", "sleep_reason", "city-stop",
				"pool_managed", "true", "session_name", name, "agent_name", "worker", "generation", "1",
			}, tc.meta...)
			f := newAllocFixture(t, cfg).sessions(sessionRow("gc-1", meta...)).demand("worker", "w-1")
			f.noInventory = tc.unknown
			f.in.Demand.StorePartial = tc.partial
			d := f.decide()
			if len(d.Plans) != 0 {
				t.Fatalf("plans = %+v, want none beside the holder", d.Plans)
			}
			e := entryOf(t, d, "gc-1")
			if tc.control {
				if e.Desired != desireWake || e.Reason != "scaled:city-stop" || e.Liveness != livenessGone || !e.Liveness.startCandidate() {
					t.Fatalf("unguarded holder = %s/%s liveness=%s, want wake/scaled:city-stop and a start candidate (trace %v)", e.Desired, e.Reason, e.Liveness, d.Trace)
				}
				return
			}
			if tc.unknown {
				if e.Liveness.startCandidate() || e.Desired == desireDrain {
					t.Fatalf("holder on unknown liveness = %s/%s start-candidate=%v, want neither started nor drained", e.Desired, e.Reason, e.Liveness.startCandidate())
				}
				return
			}
			if e.Desired == desireWake {
				t.Fatalf("held holder = %s/%s, want no wake past its hold", e.Desired, e.Reason)
			}
		})
	}
}

// Covers AC-3: on v2, patrols never start or close a canonical city-stop
// holder whose hold timer cannot be read: an unreadable timer is a
// deliberate hold.
func TestSimCanonicalCityStopHolderUnreadableHoldNeitherStartsNorCloses(t *testing.T) {
	holder := sessionRow("gc-1",
		"template", "worker", "state", "asleep", "pool_managed", "true",
		"session_name", "s-gc-1", "agent_name", "worker", "alias", "worker",
		"generation", "1", "sleep_reason", "city-stop", "slept_at", rowAt(-time.Minute),
		"held_until", "not-a-time")
	work := beads.Bead{ID: "gw-1", Title: "work", Type: "task", Status: "open", Metadata: map[string]string{"gc.routed_to": "worker"}}
	s := scripted(t, nil, holder, work)
	s.cfg.Agents[0].MaxActiveSessions = intPtr(1)
	for range 6 {
		s.tick()
		if s.object("s-gc-1") != 0 {
			t.Fatalf("held holder started; row %v", s.gc1())
		}
		if got, err := s.legs[0].backing.Get("gc-1"); err != nil || got.Status == "closed" {
			t.Fatalf("held holder closed or unreadable (err %v)", err)
		}
	}
}
