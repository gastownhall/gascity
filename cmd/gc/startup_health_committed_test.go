package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/session/sessiontest"
)

// The committed-row limb of issue #5442: a pool worker restarted on its own
// bead (Recipe A) whose every start dies during startup. The pending-create
// arm already accrues the startup-health episode; these tests pin that the
// committed arm does too, so the row's retry cadence escalates and the loop
// becomes visible (alert + gc doctor) instead of re-stamping the flat
// five-minute wake quarantine forever.

// committedStartupDeathLane is one committed (non-pending-create) pool row
// driven through the legacy reconciler's full tick, with the in-progress work
// it holds fed to the tick as assigned work (the demand that keeps waking the
// seat), so the start gate reads StartHoldUntil exactly as a patrol does.
type committedStartupDeathLane struct {
	env    *reconcilerTestEnv
	rec    *events.Fake
	front  *sessionpkg.Store
	rowID  string
	workID string
	sn     string
	key    string // the row's startup-health episode key
}

// newCommittedStartupDeathLane commits one clean pool row (one reconcile
// with a healthy provider starts it), then advances past the stable-run
// window, kills its runtime and makes every later Provider.Start die during
// startup. The in-progress work the seat holds is what keeps waking it: an
// asleep pool row with no work and no scale demand is legitimately left
// asleep (collectActiveBeads only marks active rows scaled:demand).
func newCommittedStartupDeathLane(t *testing.T, template string) *committedStartupDeathLane {
	t.Helper()
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	env.cfg = &config.City{Agents: []config.Agent{{Name: template, StartCommand: "worker-cmd"}}}
	row := env.createSessionBead("pending-"+template, template)
	sn := PoolSessionName(template, row.ID)
	env.setSessionMetadata(&row, map[string]string{
		"session_name":   sn,
		"agent_name":     template + "-1",
		"pool_managed":   boolMetadata(true),
		"pool_slot":      "1",
		"session_origin": "ephemeral",
	})
	env.desiredState[sn] = TemplateParams{
		Command:      "worker-cmd",
		SessionName:  sn,
		TemplateName: template,
		InstanceName: template + "-1",
		PoolSlot:     1,
	}
	work := createWork(t, env.store, "in_progress", sn, nil)
	l := &committedStartupDeathLane{
		env:    env,
		rec:    rec,
		front:  sessionpkg.NewStore(beads.SessionStore{Store: env.store}),
		rowID:  row.ID,
		workID: work.ID,
		sn:     sn,
	}
	l.key = startupHealthEpisodeKey(env.sessionInfo(row.ID), sn)
	l.tick(t)
	if !env.sp.IsRunning(sn) {
		t.Fatalf("the clean tick did not start %s: stderr=%q", sn, env.stderr.String())
	}
	env.clk.Advance(time.Hour) // past the stable-run window
	if err := env.sp.Stop(sn); err != nil {
		t.Fatalf("stopping the fake runtime: %v", err)
	}
	env.sp.StartErrors[sn] = fmt.Errorf("starting session %q: %w", sn, runtime.ErrSessionDiedDuringStartup)
	return l
}

// tick runs one legacy reconcile pass over the open session beads, handing
// the tick the seat's assigned work the way a production caller does (the
// env.reconcile shortcut passes none, and without it nothing demands the
// asleep row wake).
func (l *committedStartupDeathLane) tick(t *testing.T) {
	t.Helper()
	sessions, err := loadSessionBeads(l.env.store)
	if err != nil {
		t.Fatalf("loadSessionBeads: %v", err)
	}
	work, err := l.env.store.Get(l.workID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", l.workID, err)
	}
	poolDesired := make(map[string]int)
	for _, tp := range l.env.desiredState {
		if tp.TemplateName != "" {
			poolDesired[tp.TemplateName]++
		}
	}
	reconcileSessionBeadsAtPath(
		context.Background(), l.env.city, sessions, l.env.desiredState, configuredSessionNames(l.env.cfg, "", l.env.store), l.env.cfg, l.env.sp,
		l.env.store, nil, []beads.Bead{work}, nil, nil, l.env.dt, poolDesired, false, nil, "",
		nil, l.env.clk, l.env.rec, 0, 0, &l.env.stdout, &l.env.stderr,
		l.env.startOptions...,
	)
}

// episode reads the lane's startup-health episode.
func (l *committedStartupDeathLane) episode(t *testing.T) sessionpkg.StartupHealthEpisode {
	t.Helper()
	ep, err := l.front.LoadStartupHealthEpisode(l.key)
	if err != nil {
		t.Fatalf("LoadStartupHealthEpisode(%s): %v", l.key, err)
	}
	return ep
}

// failOnce drives one failed-start tick: exactly one Provider.Start attempt,
// then one more accrual on the episode with the schedule's backoff.
func (l *committedStartupDeathLane) failOnce(t *testing.T, n int) {
	t.Helper()
	now := l.env.clk.Now()
	before := l.env.sp.CountCalls("Start", l.sn)
	l.tick(t)
	if got := l.env.sp.CountCalls("Start", l.sn); got != before+1 {
		t.Fatalf("failure %d: Start calls %d -> %d, want exactly one attempt (stderr=%q)", n, before, got, l.env.stderr.String())
	}
	ep := l.episode(t)
	if ep.ConsecutiveCount != n {
		t.Fatalf("failure %d: episode ConsecutiveCount = %d, want %d", n, ep.ConsecutiveCount, n)
	}
	if want := startupBackoffUntil(n, now); !ep.BackoffUntil.Equal(want) {
		t.Fatalf("failure %d: episode BackoffUntil = %v, want %v (startupBackoffUntil)", n, ep.BackoffUntil, want)
	}
}

// advancePastHold moves the clock past the episode's current hold so the next
// tick may start again.
func (l *committedStartupDeathLane) advancePastHold(t *testing.T) {
	t.Helper()
	if hold := l.episode(t).StartHoldUntil(); hold.After(l.env.clk.Now()) {
		l.env.clk.Advance(hold.Sub(l.env.clk.Now()) + time.Minute)
	}
}

// row reads the lane's session bead.
func (l *committedStartupDeathLane) row(t *testing.T) beads.Bead {
	t.Helper()
	b, err := l.env.store.Get(l.rowID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", l.rowID, err)
	}
	return b
}

// doctorRun runs the startup-health-episodes check over the lane's store.
func (l *committedStartupDeathLane) doctorRun(t *testing.T) *doctor.CheckResult {
	t.Helper()
	return newStartupHealthEpisodesCheck(l.env.cfg, l.env.city, func(string) (beads.Store, error) { return l.env.store, nil }).Run(&doctor.CheckContext{})
}

// AC-1: a committed pool row whose every start dies during startup accrues
// one startup-health failure per attempt with the schedule's escalating
// backoff, and a tick after the bead-level quarantine expires but before the
// episode's StartHoldUntil issues no start. The row itself is never closed
// and its bead-level wake accounting is unchanged from the base behavior.
func TestCommittedPoolSessionStartupDeathsAccrueStartupHealthEpisode(t *testing.T) {
	l := newCommittedStartupDeathLane(t, "worker")
	for n := 1; n < 6; n++ {
		l.failOnce(t, n)
		l.advancePastHold(t)
	}
	l.failOnce(t, 6) // leaves the bead quarantine at now+5m and the episode hold at now+8m

	// Between the bead-level quarantine's expiry and the episode's hold, a
	// tick must not start: only the episode bounds the cadence past the flat
	// quarantine. At the base (no episode on this arm) this tick starts.
	hold := l.episode(t).StartHoldUntil()
	beadExpiry := l.env.clk.Now().Add(defaultQuarantineDuration)
	if !beadExpiry.Before(hold) {
		t.Fatalf("test window empty: bead quarantine expiry %v not before the episode hold %v", beadExpiry, hold)
	}
	l.env.clk.Advance(beadExpiry.Sub(l.env.clk.Now()) + time.Minute)
	before := l.env.sp.CountCalls("Start", l.sn)
	l.tick(t)
	if got := l.env.sp.CountCalls("Start", l.sn); got != before {
		t.Fatalf("a tick inside the episode hold issued %d start(s), want 0", got-before)
	}

	l.env.clk.Advance(hold.Sub(l.env.clk.Now()) + time.Minute)
	l.failOnce(t, 7)

	b := l.row(t)
	if b.Status != "open" {
		t.Fatalf("row status = %q, want open (a committed row is never rolled back)", b.Status)
	}
	// The bead-level lane keeps its base shape: its five-attempt counter reset
	// when the flat quarantine expired mid-run (5 + reset + 2 = 7 attempts),
	// re-stamping the same flat cycle forever — exactly the loop the episode
	// now bounds, having counted all seven without resetting.
	if got := b.Metadata["wake_attempts"]; got != "2" {
		t.Fatalf("wake_attempts = %q, want 2 (the flat cycle reset at the expired bead quarantine; the escalation lives in the episode)", got)
	}
}

// AC-2: the escalation is visible — exactly one session.startup_health_alert
// for the episode, on the threshold failure (none on 1-4 or 6-7), and the
// startup-health-episodes doctor check reports an error naming the key.
func TestCommittedPoolSessionStartupDeathAlertAndDoctorVisibility(t *testing.T) {
	l := newCommittedStartupDeathLane(t, "worker")
	alerts := func() int {
		n := 0
		for _, ev := range l.rec.Events {
			if ev.Type == events.SessionStartupHealthAlert {
				n++
			}
		}
		return n
	}
	for n := 1; n <= 7; n++ {
		l.failOnce(t, n)
		want := 0
		if n >= defaultMaxWakeAttempts {
			want = 1
		}
		if got := alerts(); got != want {
			t.Fatalf("failure %d: %d startup-health alerts so far, want %d", n, got, want)
		}
		l.advancePastHold(t)
	}
	result := l.doctorRun(t)
	if result.Status != doctor.StatusError {
		t.Fatalf("doctor status %v (%s), want an error for the accrued episode", result.Status, result.Message)
	}
	if !strings.Contains(strings.Join(result.Details, "\n"), l.key) {
		t.Fatalf("doctor details %v, want the episode key %q named", result.Details, l.key)
	}
}

// AC-5: the next successful start clears the accrued episode and the doctor
// check reports OK for it again.
func TestCommittedPoolSessionStartupDeathEpisodeClearsOnRecovery(t *testing.T) {
	l := newCommittedStartupDeathLane(t, "worker")
	for n := 1; n <= defaultMaxWakeAttempts; n++ {
		l.failOnce(t, n)
		l.advancePastHold(t)
	}
	if ep := l.episode(t); ep.ConsecutiveCount != defaultMaxWakeAttempts || ep.QuarantinedUntil.IsZero() {
		t.Fatalf("precondition: episode %+v, want %d failures with a quarantine", ep, defaultMaxWakeAttempts)
	}
	if result := l.doctorRun(t); result.Status != doctor.StatusError {
		t.Fatalf("precondition: doctor status %v, want an error", result.Status)
	}

	delete(l.env.sp.StartErrors, l.sn)
	l.advancePastHold(t)
	before := l.env.sp.CountCalls("Start", l.sn)
	l.tick(t)
	if got := l.env.sp.CountCalls("Start", l.sn); got != before+1 {
		t.Fatalf("the recovery tick issued %d start(s), want one (stderr=%q)", got-before, l.env.stderr.String())
	}
	if !l.env.sp.IsRunning(l.sn) {
		t.Fatalf("%s is not running after the recovery start", l.sn)
	}
	if ep := l.episode(t); ep.ConsecutiveCount != 0 || !ep.StartHoldUntil().IsZero() {
		t.Fatalf("episode after recovery = %+v, want cleared", ep)
	}
	if result := l.doctorRun(t); result.Status != doctor.StatusOK {
		t.Fatalf("doctor after recovery = %v (%s), want OK", result.Status, result.Message)
	}
}

// AC-1 and AC-4 on the commit itself: commitStartFailure accrues the
// startup-health episode for a committed row's startup death (capacity
// refusals and other start errors excepted), with the bead-level
// wake-failure accounting identical in every row.
func TestCommitStartFailureCommittedStartupDeathAccruesEpisode(t *testing.T) {
	clk := &clock.Fake{Time: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	for _, c := range []struct {
		name  string
		err   error
		died  bool
		count int // the episode's ConsecutiveCount after the commit
	}{
		{"a startup death", fmt.Errorf("%w; last pane output: pane is dead", runtime.ErrSessionDiedDuringStartup), true, 1},
		{"a capacity refusal wrapping a death", &runtime.CapacityError{ExitCode: 75, Err: fmt.Errorf("%w: endpoint drained", runtime.ErrSessionDiedDuringStartup)}, true, 0},
		{"another start error", fmt.Errorf("spawn: no such file"), false, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			store := beads.NewMemStore()
			row, err := store.Create(beads.Bead{Title: "worker", Type: sessionBeadType, Labels: []string{sessionBeadLabel}, Metadata: map[string]string{
				"session_name": "worker", "template": "worker", "state": "asleep", "session_origin": "manual", "provider": "claude", "work_dir": "/work",
				"session_key": "k-1", "started_config_hash": "h-1",
			}})
			if err != nil {
				t.Fatal(err)
			}
			rec := events.NewFake()
			commitStartFailure(startResult{
				prepared:          preparedStart{candidate: startCandidate{info: sessiontest.SeedBead(t, row), tp: TemplateParams{SessionName: "worker", TemplateName: "worker"}}},
				err:               c.err,
				outcome:           TraceOutcomeProviderError,
				diedDuringStartup: c.died,
			}, sessionFrontDoor(store), clk, rec, 0, io.Discard, nil)
			got, _ := store.Get(row.ID)
			if w := got.Metadata["wake_attempts"]; w != "1" {
				t.Fatalf("wake_attempts = %q, want \"1\" (the bead-level wake-failure lane is identical in every row)", w)
			}
			ep, loadErr := sessionpkg.NewStore(beads.SessionStore{Store: store}).LoadStartupHealthEpisode("worker")
			if loadErr != nil {
				t.Fatalf("LoadStartupHealthEpisode: %v", loadErr)
			}
			if ep.ConsecutiveCount != c.count {
				t.Fatalf("episode after the commit = %+v, want ConsecutiveCount %d", ep, c.count)
			}
			if c.count > 0 && ep.Kind != sessionpkg.FailureKindOther {
				t.Fatalf("episode Kind = %q, want %q", ep.Kind, sessionpkg.FailureKindOther)
			}
			if len(rec.Events) != 0 {
				t.Fatalf("events = %+v, want none (the alert fires only at the quarantine threshold)", rec.Events)
			}
		})
	}
}
