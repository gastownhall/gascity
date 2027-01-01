package main

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// namedWakeSpec is one start candidate: when it was last woken, whether it is
// a configured named session, and what it is woken for.
type namedWakeSpec struct {
	name         string
	lastWoke     time.Duration // before the test clock's now
	named        bool
	hasWork      bool
	explicit     bool
	slept, reset time.Duration
	deferred     bool
}

// startNamedWave runs one start wave over specs with a wake budget and
// returns the names that started, in spec order, and the lifecycle log.
func startNamedWave(t *testing.T, budget int, specs []namedWakeSpec) ([]string, string) {
	t.Helper()
	return startNamedRounds(t, budget, specs, 1)
}

func startNamedRounds(t *testing.T, budget int, specs []namedWakeSpec, rounds int) ([]string, string) {
	t.Helper()
	memo := newStartDeferralMemo()
	prior := memo.beginPass(map[string]struct{}{})
	sp := runtime.NewFake()
	store := beads.NewMemStore()
	clk := &clock.Fake{Time: time.Date(2026, 6, 4, 3, 30, 0, 0, time.UTC)}
	cfg := &config.City{Daemon: config.DaemonConfig{MaxWakesPerTick: &budget}}
	desired := map[string]TemplateParams{}
	var candidates []startCandidate
	for i, s := range specs {
		meta := map[string]string{
			"session_name":   s.name,
			"agent_name":     s.name,
			"template":       s.name,
			"state":          "creating",
			"generation":     "1",
			"instance_token": "test-token",
			"last_woke_at":   clk.Now().Add(-s.lastWoke).Format(time.RFC3339),
		}
		if s.slept > 0 {
			meta["slept_at"] = clk.Now().Add(-s.slept).Format(time.RFC3339)
		}
		if s.reset > 0 {
			meta["continuation_reset_pending"] = "true"
			meta[sessionpkg.ResetCommittedAtKey] = clk.Now().Add(-s.reset).Format(time.RFC3339)
		}
		if s.named {
			meta[namedSessionMetadataKey] = "true"
			meta[namedSessionIdentityMetadata] = s.name
		}
		if s.explicit {
			meta["wake_request"] = string(sessionpkg.WakeCauseExplicit)
		}
		row, err := store.Create(beads.Bead{Title: s.name, Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: meta})
		if err != nil {
			t.Fatalf("Create(%s): %v", s.name, err)
		}
		tp := TemplateParams{Command: "test-cmd", SessionName: s.name, TemplateName: s.name}
		desired[s.name] = tp
		if s.deferred {
			prior.noteGateDeferred(row.ID)
		}
		candidates = append(candidates, startCandidate{info: sessiontest.SeedBead(t, row), tp: tp, order: i, hasWork: s.hasWork})
	}
	prior.finish(context.Background())
	var started []string
	var log bytes.Buffer
	city := t.TempDir()
	for range rounds {
		executePlannedStartsTraced(context.Background(), candidates, cfg, desired, sp, store, "", city, clk, events.Discard,
			5*time.Second, ioDiscard{}, &log, nil, withStartDeferralMemo(memo), withStartDeferralSeen(map[string]struct{}{}),
			withStartStabilityWaiter(immediateStartStabilityWaiter),
			withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter))
		candidates = slices.DeleteFunc(candidates, func(c startCandidate) bool {
			if !sp.IsRunning(c.name()) {
				return false
			}
			started = append(started, c.name())
			return true
		})
	}
	return started, log.String()
}

func TestExecutePlannedStartsNamedDemandStartsAheadOfPoolBacklog(t *testing.T) {
	pool := func(n int) []namedWakeSpec {
		var out []namedWakeSpec
		for i := range n {
			out = append(out, namedWakeSpec{name: fmt.Sprintf("pool-%d", i+1), lastWoke: time.Hour - time.Duration(i)*time.Minute, hasWork: true})
		}
		return out
	}
	seat := func(name string, lastWoke time.Duration) namedWakeSpec {
		return namedWakeSpec{name: name, lastWoke: lastWoke, named: true, hasWork: true}
	}
	idle := namedWakeSpec{name: "seat-idle", lastWoke: time.Second, named: true}
	explicit := namedWakeSpec{name: "seat-explicit", lastWoke: time.Second, named: true, explicit: true}
	tests := []struct {
		name   string
		budget int
		specs  []namedWakeSpec
		want   []string
	}{
		{"a seat with work starts", 4, append(pool(6), seat("seat-1", time.Second)), []string{"pool-1", "pool-2", "pool-3", "seat-1"}},
		{"a seat with an explicit wake starts", 4, append(pool(6), explicit), []string{"pool-1", "pool-2", "pool-3", "seat-explicit"}},
		{"an idle seat waits its turn", 4, append(pool(6), idle), []string{"pool-1", "pool-2", "pool-3", "pool-4"}},
		{
			"pool fills the remaining slot", 4,
			append(pool(6), seat("seat-1", time.Second), seat("seat-2", 3*time.Second), seat("seat-3", 2*time.Second)),
			[]string{"pool-1", "seat-1", "seat-2", "seat-3"},
		},
		{"a budget of one starts the named session", 1, append(pool(2), seat("seat-1", time.Second)), []string{"seat-1"}},
		{"an uncontended budget starts all", 4, append(pool(2), seat("seat-1", time.Second)), []string{"pool-1", "pool-2", "seat-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, log := startNamedWave(t, tt.budget, tt.specs)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("started %v, want %v; log:\n%s", got, tt.want, log)
			}
		})
	}
}

func TestNamedWakeDrainsBacklog(t *testing.T) {
	var specs []namedWakeSpec
	for i := range 24 {
		specs = append(specs, namedWakeSpec{name: fmt.Sprintf("pool-%02d", i), hasWork: true, lastWoke: time.Hour})
	}
	var want []string
	for i := range 22 {
		name := fmt.Sprintf("seat-%02d", i)
		specs = append(specs, namedWakeSpec{name: name, named: true, hasWork: true, lastWoke: 30 * time.Minute, slept: time.Duration(22-i) * time.Minute})
		want = append(want, name)
	}
	// The third round has two slots left after the last six named sessions.
	want = slices.Insert(want, 16, "pool-00", "pool-01")
	got, log := startNamedRounds(t, 8, specs, 3)
	if !slices.Equal(got, want) {
		t.Fatalf("started %v, want %v; log:\n%s", got, want, log)
	}
}

func TestNamedWakeIdleKeepsFairnessRank(t *testing.T) {
	specs := []namedWakeSpec{
		{name: "pool", lastWoke: time.Hour},
		{name: "idle", named: true, deferred: true, lastWoke: 30 * time.Minute},
		{name: "later", lastWoke: time.Minute},
		{name: "work", named: true, hasWork: true, lastWoke: time.Second},
	}
	got, log := startNamedRounds(t, 1, specs, 4)
	if !slices.Equal(got, []string{"work", "pool", "idle", "later"}) {
		t.Fatalf("started %v; log:\n%s", got, log)
	}
}

func TestNamedWakeIgnoresServedRequest(t *testing.T) {
	c := startCandidate{info: sessionpkg.Info{
		ConfiguredNamedSession: true,
		WakeRequest:            string(sessionpkg.WakeCauseExplicit),
		WakeRequestedAt:        "2026-06-04T01:00:00Z",
		SleptAt:                "2026-06-04T02:00:00Z",
	}}
	if c.namedDemand() {
		t.Fatal("a wake served before sleep must not promote an idle session")
	}
}

func TestNamedWakeDeferredThenLongestStopped(t *testing.T) {
	specs := []namedWakeSpec{
		{name: "new", named: true, hasWork: true, slept: time.Hour, lastWoke: 2 * time.Hour},
		{name: "recent-stop", named: true, hasWork: true, deferred: true, slept: time.Minute, lastWoke: time.Hour},
		{name: "recent-start", named: true, hasWork: true, deferred: true, reset: 3 * time.Minute, lastWoke: 4 * time.Minute},
	}
	got, log := startNamedWave(t, 1, specs)
	if !slices.Equal(got, []string{"recent-start"}) {
		t.Fatalf("started %v; log:\n%s", got, log)
	}
}

// Kills a reconciler that does not tell the start wave which named sessions
// have assigned work: the seat's assigned bead alone moves it ahead of an older
// pool session.
func TestReconcilerMarksNamedAssignedWorkForStartPriority(t *testing.T) {
	for _, tt := range []struct {
		name string
		work []beads.Bead
		want []string
	}{
		{"assigned work", []beads.Bead{{ID: "work-1", Type: "task", Status: "in_progress", Assignee: "seat"}}, []string{"worker-1", "seat"}},
		{"no work", nil, []string{"worker-1", "worker-2"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := newReconcilerTestEnv(t)
			budget := 2
			env.cfg = &config.City{
				Workspace:     config.Workspace{Name: "test-city"},
				Daemon:        config.DaemonConfig{MaxWakesPerTick: &budget},
				Agents:        []config.Agent{{Name: "seat", StartCommand: "true"}, {Name: "worker", StartCommand: "true"}},
				NamedSessions: []config.NamedSession{{Template: "seat", Mode: "always"}},
			}
			var rows []beads.Bead
			for i, name := range []string{"worker-1", "worker-2"} {
				env.addDesired(name, "worker", false)
				row := env.createSessionBead(name, "worker")
				env.setSessionMetadata(&row, map[string]string{
					"state":                "creating",
					"pending_create_claim": "true",
					"slept_at":             env.clk.Now().Add(-time.Hour + time.Duration(i)*time.Minute).Format(time.RFC3339),
				})
				rows = append(rows, row)
			}
			seatName := config.NamedSessionRuntimeName("test-city", env.cfg.Workspace, "seat")
			env.addDesired(seatName, "seat", false)
			seat := env.createSessionBead(seatName, "seat")
			env.setSessionMetadata(&seat, map[string]string{
				namedSessionMetadataKey:      "true",
				namedSessionIdentityMetadata: "seat",
				namedSessionModeMetadata:     "always",
				"slept_at":                   env.clk.Now().Add(-time.Second).Format(time.RFC3339),
			})
			rows = append(rows, seat)

			reconcileSessionBeadsAtPath(
				context.Background(), env.city, rows, env.desiredState, configuredSessionNames(env.cfg, "test-city", env.store), env.cfg, env.sp,
				env.store, nil, tt.work, nil, nil, env.dt, map[string]int{"worker": 2}, false, nil, "test-city",
				nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, env.startOptions...,
			)
			var started []string
			for _, name := range []string{"worker-1", "worker-2", seatName} {
				if env.sp.IsRunning(name) {
					started = append(started, name)
				}
			}
			if !slices.Equal(started, tt.want) {
				t.Fatalf("started %v, want %v; log:\n%s", started, tt.want, env.stderr.String())
			}
		})
	}
}
