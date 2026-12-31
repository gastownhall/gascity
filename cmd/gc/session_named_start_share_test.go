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

// namedShareSpec is one start candidate: when it was last woken, whether it is
// a configured named session, and what it is woken for.
type namedShareSpec struct {
	name     string
	lastWoke time.Duration // before the test clock's now
	named    bool
	hasWork  bool
	explicit bool
}

// startNamedShareWave runs one start wave over specs with a wake budget and
// returns the names that started, in spec order, and the lifecycle log.
func startNamedShareWave(t *testing.T, budget int, specs []namedShareSpec) ([]string, string) {
	t.Helper()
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
		candidates = append(candidates, startCandidate{info: sessiontest.SeedBead(t, row), tp: tp, order: i, hasWork: s.hasWork})
	}
	var log bytes.Buffer
	executePlannedStartsTraced(context.Background(), candidates, cfg, desired, sp, store, "", t.TempDir(), clk, events.Discard,
		5*time.Second, ioDiscard{}, &log, nil,
		withStartStabilityWaiter(immediateStartStabilityWaiter),
		withSessionStaleKeyDetectionWaiter(immediateSessionStaleKeyDetectionWaiter))
	var started []string
	for _, s := range specs {
		if sp.IsRunning(s.name) {
			started = append(started, s.name)
		}
	}
	return started, log.String()
}

// Kills a contended wake budget that spends every slot on pool sessions older
// than a named session's last reset, and a share that lets named sessions
// spend more than half of it or that idle named sessions can claim.
func TestExecutePlannedStartsNamedDemandStartsAheadOfPoolBacklog(t *testing.T) {
	pool := func(n int) []namedShareSpec {
		var out []namedShareSpec
		for i := range n {
			out = append(out, namedShareSpec{name: fmt.Sprintf("pool-%d", i+1), lastWoke: time.Hour - time.Duration(i)*time.Minute, hasWork: true})
		}
		return out
	}
	seat := func(name string, lastWoke time.Duration) namedShareSpec {
		return namedShareSpec{name: name, lastWoke: lastWoke, named: true, hasWork: true}
	}
	idle := namedShareSpec{name: "seat-idle", lastWoke: time.Second, named: true}
	explicit := namedShareSpec{name: "seat-explicit", lastWoke: time.Second, named: true, explicit: true}
	tests := []struct {
		name   string
		budget int
		specs  []namedShareSpec
		want   []string
	}{
		{"a seat with work starts", 4, append(pool(6), seat("seat-1", time.Second)), []string{"pool-1", "pool-2", "pool-3", "seat-1"}},
		{"a seat with an explicit wake starts", 4, append(pool(6), explicit), []string{"pool-1", "pool-2", "pool-3", "seat-explicit"}},
		{"an idle seat waits its turn", 4, append(pool(6), idle), []string{"pool-1", "pool-2", "pool-3", "pool-4"}},
		{
			"seats take half, longest waiting first", 4,
			append(pool(6), seat("seat-1", time.Second), seat("seat-2", 3*time.Second), seat("seat-3", 2*time.Second)),
			[]string{"pool-1", "pool-2", "seat-2", "seat-3"},
		},
		{"a budget of one keeps the waiting order", 1, append(pool(2), seat("seat-1", time.Second)), []string{"pool-1"}},
		{"an uncontended budget starts all", 4, append(pool(2), seat("seat-1", time.Second)), []string{"pool-1", "pool-2", "seat-1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, log := startNamedShareWave(t, tt.budget, tt.specs)
			if !slices.Equal(got, tt.want) {
				t.Fatalf("started %v, want %v; log:\n%s", got, tt.want, log)
			}
		})
	}
}

// Kills a promotion that reorders the sessions it does not move, moves more
// than the share, or miscounts what it moved.
func TestPromoteNamedDemand(t *testing.T) {
	seat := func(id string) startCandidate {
		return startCandidate{info: sessionpkg.Info{ID: id, ConfiguredNamedSession: true}, hasWork: true}
	}
	worker := func(id string) startCandidate {
		return startCandidate{info: sessionpkg.Info{ID: id}, hasWork: true}
	}
	tests := []struct {
		name  string
		share int
		want  string
		moved int
	}{
		{"no share", 0, "[w1 s1 w2 s2 w3 s3]", 0},
		{"part of the seats", 2, "[s1 s2 w1 w2 w3 s3]", 2},
		{"more share than seats", 9, "[s1 s2 s3 w1 w2 w3]", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cands := []startCandidate{worker("w1"), seat("s1"), worker("w2"), seat("s2"), worker("w3"), seat("s3")}
			moved := promoteNamedDemand(cands, tt.share)
			var ids []string
			for _, c := range cands {
				ids = append(ids, c.info.ID)
			}
			if got := fmt.Sprint(ids); got != tt.want || moved != tt.moved {
				t.Fatalf("order %s moved %d, want %s moved %d", got, moved, tt.want, tt.moved)
			}
		})
	}
}

// Kills a reconciler that does not tell the start wave which named sessions
// have assigned work: the seat's assigned bead alone moves it ahead of an older
// pool session.
func TestReconcilerMarksNamedAssignedWorkForTheStartShare(t *testing.T) {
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
