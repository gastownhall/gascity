package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

func TestFreshCycleStartsOnSamePass(t *testing.T) {
	env, sess, name, _ := newFreshCycleEventEnv(t)
	closed := env.clk.Now().Add(-time.Minute)
	createPrevBead(t, env, &closed)
	work := beads.Bead{ID: "wb-next", Title: "next", Type: "task", Status: "open", Assignee: sess.Metadata[namedSessionIdentityMetadata]}
	reproCreate(t, env.store, work)
	work.Status = "in_progress"
	before := len(env.sp.SnapshotCalls())
	reconcileSessionBeadsWithAssignedWork(env, []beads.Bead{sess}, []beads.Bead{work})
	if !env.sp.IsRunning(name) {
		t.Fatalf("cycle did not restart on same pass: stdout=%s stderr=%s", &env.stdout, &env.stderr)
	}
	row, err := env.store.Get(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Metadata[sessionpkg.CurrentBeadIDKey] != work.ID || row.Metadata["last_woke_at"] == "" {
		t.Fatalf("wrong wake state: %v", row.Metadata)
	}
	count := func(method string) int {
		n := 0
		for _, c := range env.sp.SnapshotCalls()[before:] {
			if c.Method == method && c.Name == name {
				n++
			}
		}
		return n
	}
	if count("Stop") != 1 || count("Start") != 1 {
		t.Fatalf("got %d stops, %d starts", count("Stop"), count("Start"))
	}
	reconcileSessionBeadsWithAssignedWork(env, []beads.Bead{row}, []beads.Bead{work})
	if cycles := strings.Count(env.stdout.String(), "Cycled fresh-mode session"); cycles != 1 {
		t.Fatalf("next pass cycled %d times; stdout=%s stderr=%s", cycles, &env.stdout, &env.stderr)
	}
}

// A liveness read that fails just after Stop cannot prove that the name is free.
type freshCycleProbeFailure struct {
	*runtime.Fake
	failNext bool
	zombie   bool
}

func (p *freshCycleProbeFailure) Stop(name string) error {
	err := p.Fake.Stop(name)
	if err == nil {
		p.failNext = true
	}
	return err
}

func (p *freshCycleProbeFailure) ObserveLivenessWithError(name string, names []string) (runtime.Liveness, error) {
	if p.failNext {
		p.failNext = false
		if p.zombie {
			return runtime.Liveness{Running: true}, nil
		}
		return runtime.Liveness{}, errors.New("probe unavailable")
	}
	return runtime.ObserveLiveness(p.Fake, name, names), nil
}

func TestFreshCycleWaitsForConfirmedAbsence(t *testing.T) {
	for _, mode := range []string{"still-running", "zombie", "probe-error"} {
		t.Run(mode, func(t *testing.T) {
			env, sess, name, _ := newFreshCycleEventEnv(t)
			closed := env.clk.Now().Add(-time.Minute)
			createPrevBead(t, env, &closed)
			work := beads.Bead{ID: "wb-next", Title: "next", Type: "task", Status: "open", Assignee: sess.Metadata[namedSessionIdentityMetadata]}
			reproCreate(t, env.store, work)
			work.Status = "in_progress"
			var sp runtime.Provider = env.sp
			if mode == "still-running" {
				env.sp.StopLeavesRunning[name] = true
			} else {
				sp = &freshCycleProbeFailure{Fake: env.sp, zombie: mode == "zombie"}
			}
			run := func(row beads.Bead) {
				configured := configuredSessionNames(env.cfg, "", env.store)
				reconcileSessionBeadsAtPath(context.Background(), env.city, []beads.Bead{row}, env.desiredState, configured, env.cfg, sp, env.store, nil, []beads.Bead{work}, nil, nil, env.dt, map[string]int{env.desiredState[name].TemplateName: 1}, false, nil, "", nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, env.startOptions...)
			}
			before := len(env.sp.SnapshotCalls())
			run(sess)
			starts := func() int {
				n := 0
				for _, c := range env.sp.SnapshotCalls()[before:] {
					if c.Method == "Start" && c.Name == name {
						n++
					}
				}
				return n
			}
			if starts() != 0 {
				t.Fatal("started without confirmed absence")
			}
			if mode == "still-running" {
				delete(env.sp.StopLeavesRunning, name)
				if err := env.sp.Stop(name); err != nil {
					t.Fatal(err)
				}
			}
			row, err := env.store.Get(sess.ID)
			if err != nil {
				t.Fatal(err)
			}
			run(row)
			if starts() != 1 {
				t.Fatalf("next pass starts = %d; stderr: %s", starts(), &env.stderr)
			}
		})
	}
}

func TestFreshCycleRespectsWakeBudgetAndFairness(t *testing.T) {
	env, sess, name, _ := newFreshCycleEventEnv(t)
	budget := 1
	env.cfg.Daemon.MaxWakesPerTick = &budget
	env.cfg.Agents = append(env.cfg.Agents, config.Agent{Name: "other", StartCommand: "true", MaxActiveSessions: restartRequestTestIntPtr(1)})
	env.cfg.NamedSessions = append(env.cfg.NamedSessions, config.NamedSession{Template: "other", Mode: "always"})
	otherName := config.NamedSessionRuntimeName(env.cfg.Workspace.Name, env.cfg.Workspace, "other")
	env.desiredState[otherName] = TemplateParams{Command: "true", SessionName: otherName, TemplateName: "other"}
	other := env.createSessionBead(otherName)
	env.setSessionMetadata(&other, map[string]string{namedSessionMetadataKey: "true", namedSessionIdentityMetadata: "other", namedSessionModeMetadata: "always", "template": "other", "state": "asleep", "last_woke_at": env.clk.Now().Add(-time.Hour).Format(time.RFC3339)})
	closed := env.clk.Now().Add(-time.Minute)
	createPrevBead(t, env, &closed)
	work := beads.Bead{ID: "wb-next", Title: "next", Type: "task", Status: "open", Assignee: sess.Metadata[namedSessionIdentityMetadata]}
	reproCreate(t, env.store, work)
	work.Status = "in_progress"
	before := len(env.sp.SnapshotCalls())
	reconcileSessionBeadsWithAssignedWork(env, []beads.Bead{sess, other}, []beads.Bead{work})
	if env.sp.IsRunning(name) || !env.sp.IsRunning(otherName) {
		t.Fatalf("budget did not favor older wake: cycled=%v other=%v; stderr=%s", env.sp.IsRunning(name), env.sp.IsRunning(otherName), &env.stderr)
	}
	row, err := env.store.Get(sess.ID)
	if err != nil {
		t.Fatal(err)
	}
	other, err = env.store.Get(other.ID)
	if err != nil {
		t.Fatal(err)
	}
	reconcileSessionBeadsWithAssignedWork(env, []beads.Bead{row, other}, []beads.Bead{work})
	if !env.sp.IsRunning(name) {
		t.Fatalf("deferred cycle did not start next pass: %s", &env.stderr)
	}
	stops, starts := 0, 0
	for _, c := range env.sp.SnapshotCalls()[before:] {
		if c.Name == name && c.Method == "Stop" {
			stops++
		}
		if c.Name == name && c.Method == "Start" {
			starts++
		}
	}
	if stops != 1 || starts != 1 {
		t.Fatalf("cycled seat: got %d stops and %d starts", stops, starts)
	}
}

// reconcileFreshCycleDeferred preserves handoff-state tests by failing the
// post-stop liveness probe; the next pass may observe the stopped runtime.
func reconcileFreshCycleDeferred(env *restartRequestTestEnv, sessions, work []beads.Bead) {
	sp := &freshCycleProbeFailure{Fake: env.sp}
	configured := configuredSessionNames(env.cfg, "", env.store)
	poolDesired := make(map[string]int)
	for _, tp := range env.desiredState {
		poolDesired[tp.TemplateName]++
	}
	reconcileSessionBeadsAtPath(context.Background(), env.city, sessions, env.desiredState, configured, env.cfg, sp, env.store, nil, work, nil, nil, env.dt, poolDesired, false, nil, "", nil, env.clk, env.rec, 0, 0, &env.stdout, &env.stderr, env.startOptions...)
}
