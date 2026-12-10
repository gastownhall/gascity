package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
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
)

// committedStartupDeathHarness drives one committed pool session row (its
// pending create already committed by a clean start) through the legacy
// reconciler while every re-wake dies during startup: the Recipe A shape of
// #5442, a pool worker restarted on its own bead.
type committedStartupDeathHarness struct {
	t          *testing.T
	env        *reconcilerTestEnv
	rec        *events.Fake
	sn         string // the runtime session name
	beadID     string // the committed row
	workID     string // the in-progress work the row holds
	episodeKey string
}

func newCommittedStartupDeathHarness(t *testing.T) *committedStartupDeathHarness {
	t.Helper()
	env := newReconcilerTestEnv(t)
	rec := events.NewFake()
	env.rec = rec
	const placeholderKey = "worker-1"
	env.desiredState[placeholderKey] = TemplateParams{
		Command:      "chaos-cmd",
		SessionName:  placeholderKey,
		TemplateName: "worker",
		InstanceName: "pack/worker-1",
		PoolSlot:     1,
		ResolvedProvider: &config.ResolvedProvider{
			Name:       "fake",
			Command:    "chaos-cmd",
			PromptMode: "none",
		},
	}
	h := &committedStartupDeathHarness{t: t, env: env, rec: rec}
	h.sync()
	for tick := 0; tick < 30; tick++ {
		h.reconcile()
		b := h.bead()
		if strings.TrimSpace(b.Metadata["pending_create_claim"]) == "" && b.Metadata["state"] == string(sessionpkg.StateActive) {
			break
		}
		env.clk.Advance(time.Minute)
	}
	b := h.bead()
	if b.Status == "closed" || strings.TrimSpace(b.Metadata["pending_create_claim"]) != "" || !env.sp.IsRunning(h.sn) {
		t.Fatalf("setup: row %s never committed (status %q, state %q, claim %q, running %v; stderr=%s)",
			h.beadID, b.Status, b.Metadata["state"], b.Metadata["pending_create_claim"], env.sp.IsRunning(h.sn), env.stderr.String())
	}
	h.episodeKey = startupHealthEpisodeKey(sessionInfoFromBead(b), h.sn)
	// The worker holds in-progress work, so its dead runtime is re-woken on
	// its own row rather than the row closing as a drained, freeable slot.
	work, err := env.store.Create(beads.Bead{Title: "in-flight work", Type: "task", Status: "open", Assignee: h.beadID})
	if err != nil {
		t.Fatalf("creating work bead: %v", err)
	}
	inProgress := "in_progress"
	if err := env.store.Update(work.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatalf("claiming work bead: %v", err)
	}
	h.workID = work.ID
	// Past the stable-run window, then the runtime dies and every re-wake
	// dies during startup.
	env.clk.Advance(time.Hour)
	if err := env.sp.Stop(h.sn); err != nil {
		t.Fatalf("stopping %s: %v", h.sn, err)
	}
	env.sp.StartErrors[h.sn] = fmt.Errorf("%w: session %q; last pane output: model must use provider/model prefix", runtime.ErrSessionDiedDuringStartup, h.sn)
	return h
}

// sync runs syncSessionBeads, keying the desired state by the bead's
// runtime name once the bead exists.
func (h *committedStartupDeathHarness) sync() {
	h.t.Helper()
	var stderr bytes.Buffer
	openIndex := syncSessionBeads("", h.env.store, h.env.desiredState, h.env.sp, allConfiguredDS(h.env.desiredState), h.env.cfg, h.env.clk, &stderr, false)
	if len(openIndex) != 1 {
		h.t.Fatalf("want exactly 1 open bead, got %v (stderr=%s)", openIndex, stderr.String())
	}
	for sn, id := range openIndex {
		if h.beadID != "" && id != h.beadID {
			h.t.Fatalf("committed row %s replaced by %s (stderr=%s)", h.beadID, id, h.env.stderr.String())
		}
		h.sn, h.beadID = sn, id
	}
	for k, tp := range h.env.desiredState {
		if k != h.sn {
			delete(h.env.desiredState, k)
			tp.SessionName = h.sn
			h.env.desiredState[h.sn] = tp
		}
	}
}

// reconcile is one legacy reconciler pass; once the row holds work, the
// pass sees that work as the controller's assigned-work snapshot does, so
// the work wakes the row.
func (h *committedStartupDeathHarness) reconcile() {
	h.t.Helper()
	sessions, err := loadSessionBeads(h.env.store)
	if err != nil {
		h.t.Fatalf("loadSessionBeads: %v", err)
	}
	if h.workID == "" {
		h.env.reconcile(sessions)
		return
	}
	work, err := h.env.store.Get(h.workID)
	if err != nil {
		h.t.Fatalf("store.Get(%s): %v", h.workID, err)
	}
	e := h.env
	reconcileSessionBeadsAtPath(
		context.Background(), e.city, sessions, e.desiredState, configuredSessionNames(e.cfg, "", e.store), e.cfg, e.sp,
		e.store, nil, []beads.Bead{work}, nil, nil, e.dt, map[string]int{"worker": 1}, false, nil, "",
		nil, e.clk, e.rec, 0, 0, &e.stdout, &e.stderr,
		e.startOptions...,
	)
}

// tick is one controller tick; it returns the Provider.Starts it issued.
func (h *committedStartupDeathHarness) tick() int {
	h.t.Helper()
	before := h.env.sp.CountCalls("Start", h.sn)
	h.sync()
	h.reconcile()
	return h.env.sp.CountCalls("Start", h.sn) - before
}

func (h *committedStartupDeathHarness) bead() beads.Bead {
	h.t.Helper()
	b, err := h.env.store.Get(h.beadID)
	if err != nil {
		h.t.Fatalf("store.Get(%s): %v", h.beadID, err)
	}
	return b
}

func (h *committedStartupDeathHarness) episode() sessionpkg.StartupHealthEpisode {
	h.t.Helper()
	ep, err := sessionFrontDoor(h.env.store).LoadStartupHealthEpisode(h.episodeKey)
	if err != nil {
		h.t.Fatalf("LoadStartupHealthEpisode(%s): %v", h.episodeKey, err)
	}
	return ep
}

// nextStart advances the clock in 30s steps until a tick issues start n
// (which dies while StartErrors holds); it returns the start's time and fails
// the test if no start comes within two hours.
func (h *committedStartupDeathHarness) nextStart(n int) time.Time {
	const limit = 2 * time.Hour
	h.t.Helper()
	for waited := time.Duration(0); waited <= limit; waited += 30 * time.Second {
		now := h.env.clk.Now()
		if starts := h.tick(); starts > 0 {
			if starts != 1 {
				h.t.Fatalf("start %d: %d starts in one tick, want 1", n, starts)
			}
			return now
		}
		h.env.clk.Advance(30 * time.Second)
	}
	h.t.Fatalf("start %d: no start within %v (episode %+v, row %v; stderr=%s)", n, limit, h.episode(), h.bead().Metadata, h.env.stderr.String())
	return time.Time{}
}

func (h *committedStartupDeathHarness) alerts() int {
	h.t.Helper()
	n := 0
	for _, e := range h.rec.Events {
		if e.Type == events.SessionStartupHealthAlert {
			n++
		}
	}
	return n
}

func (h *committedStartupDeathHarness) doctor() *doctor.CheckResult {
	h.t.Helper()
	return newStartupHealthEpisodesCheck(&config.City{}, h.t.TempDir(), func(string) (beads.Store, error) {
		return h.env.store, nil
	}).Run(&doctor.CheckContext{})
}

// TestCommittedPoolSessionStartupDeathsAccrueStartupHealthEpisode kills a
// committed start-failure arm that does not feed the startup-health
// episode (#5442, Recipe A): each startup death of a committed pool row's
// re-wake accrues one ConsecutiveCount with startupBackoffUntil's backoff on
// the same, never-closed row, and no Start is issued before the episode's
// StartHoldUntil — in particular after failure 6, once the bead-level 5m
// quarantine has lapsed but the episode's 8m backoff has not.
func TestCommittedPoolSessionStartupDeathsAccrueStartupHealthEpisode(t *testing.T) {
	h := newCommittedStartupDeathHarness(t)
	var hold time.Time
	for n := 1; n <= 7; n++ {
		if !hold.IsZero() {
			for h.env.clk.Now().Before(hold) {
				if starts := h.tick(); starts != 0 {
					t.Fatalf("failure %d: %d start(s) at %v, before the episode's hold %v", n, starts, h.env.clk.Now(), hold)
				}
				h.env.clk.Advance(30 * time.Second)
			}
		}
		at := h.nextStart(n)
		ep := h.episode()
		if ep.ConsecutiveCount != n {
			t.Fatalf("failure %d: episode %s count %d, want %d (%+v)", n, h.episodeKey, ep.ConsecutiveCount, n, ep)
		}
		if want := startupBackoffUntil(n, at); !ep.BackoffUntil.Equal(want) {
			t.Fatalf("failure %d: BackoffUntil %v, want %v", n, ep.BackoffUntil, want)
		}
		if b := h.bead(); b.Status == "closed" {
			t.Fatalf("failure %d: committed row %s closed", n, h.beadID)
		}
		hold = ep.StartHoldUntil()
		if n == 6 {
			quarantine, err := time.Parse(time.RFC3339, h.bead().Metadata["quarantined_until"])
			if err != nil || !quarantine.Before(hold) {
				t.Fatalf("failure 6: bead quarantine %q (%v), want one lapsing before the episode hold %v", h.bead().Metadata["quarantined_until"], err, hold)
			}
			h.env.clk.Time = quarantine.Add(30 * time.Second)
			if starts := h.tick(); starts != 0 {
				t.Fatalf("failure 6: %d start(s) after the bead quarantine lapsed, before the episode hold %v", starts, hold)
			}
		}
	}
}

// TestCommittedPoolSessionStartupDeathAlertsOnceAndDoctorErrors kills a
// committed startup-death loop that never escalates (#5442: "a
// permanently-wedged pool worker is not reported as such by any doctor
// check"): the fifth consecutive startup death records exactly one
// session.startup_health_alert, failures 6-7 record no more, and from the
// fifth the startup-health-episodes doctor check errors naming the episode.
func TestCommittedPoolSessionStartupDeathAlertsOnceAndDoctorErrors(t *testing.T) {
	h := newCommittedStartupDeathHarness(t)
	for n := 1; n <= 7; n++ {
		h.nextStart(n)
		want := 0
		if n >= defaultMaxWakeAttempts {
			want = 1
		}
		if got := h.alerts(); got != want {
			t.Fatalf("failure %d: %d startup-health alert(s), want %d", n, got, want)
		}
		if n < defaultMaxWakeAttempts {
			continue
		}
		result := h.doctor()
		if result.Status != doctor.StatusError {
			t.Fatalf("failure %d: doctor status %v, want error (%#v)", n, result.Status, result)
		}
		if details := strings.Join(result.Details, "\n"); !strings.Contains(details, h.episodeKey) {
			t.Fatalf("failure %d: doctor details do not name episode %s:\n%s", n, h.episodeKey, details)
		}
	}
}

// TestCommittedPoolSessionStartupDeathRecoveryClearsEpisode kills a
// committed row whose accrued episode outlives its recovery: after five
// startup deaths (doctor errors), the next start that commits clears the
// episode and the doctor check reports OK.
func TestCommittedPoolSessionStartupDeathRecoveryClearsEpisode(t *testing.T) {
	h := newCommittedStartupDeathHarness(t)
	for n := 1; n <= defaultMaxWakeAttempts; n++ {
		h.nextStart(n)
	}
	if ep := h.episode(); ep.ConsecutiveCount != defaultMaxWakeAttempts {
		t.Fatalf("episode %s count %d after %d startup deaths, want %d", h.episodeKey, ep.ConsecutiveCount, defaultMaxWakeAttempts, defaultMaxWakeAttempts)
	}
	if result := h.doctor(); result.Status != doctor.StatusError {
		t.Fatalf("doctor status %v before recovery, want error", result.Status)
	}
	delete(h.env.sp.StartErrors, h.sn)
	h.nextStart(defaultMaxWakeAttempts + 1)
	if !h.env.sp.IsRunning(h.sn) {
		t.Fatalf("%s not running after the recovering start (stderr=%s)", h.sn, h.env.stderr.String())
	}
	if ep := h.episode(); ep.ConsecutiveCount != 0 || !ep.StartHoldUntil().IsZero() {
		t.Fatalf("episode %s after recovery = %+v, want cleared", h.episodeKey, ep)
	}
	if result := h.doctor(); result.Status != doctor.StatusOK {
		t.Fatalf("doctor status %v after recovery, want OK (%#v)", result.Status, result)
	}
}

// wakeVerdict is `gc session wake`'s will-not-start verdict on the harness
// row as it stands, with the worker agent configured.
func (h *committedStartupDeathHarness) wakeVerdict() string {
	h.t.Helper()
	sessFront := sessionFrontDoor(h.env.store)
	row, err := sessFront.Get(h.beadID)
	if err != nil {
		h.t.Fatalf("Get(%s): %v", h.beadID, err)
	}
	cfg := &config.City{Agents: []config.Agent{{Name: "worker"}}}
	why, _ := wakeWillNotStart(row, wakeVerdictDeps{cfg: cfg, cityPath: h.env.city, sessFront: sessFront}, h.env.clk.Now())
	return why
}

// TestCommittedStartupDeathHoldYieldsToOneOperatorWake kills an episode hold
// that `gc session wake` cannot release, a wake verdict that reports a start
// the gate refuses, and a release that outlasts the one launch the wake asked
// for (#5442 review): after six committed startup deaths the episode holds
// the row past its lapsed bead quarantine; the wake releases the hold, its
// verdict reports the start, and the next tick starts the row once. That
// launch dies, and its PreWake undo restores the wake request, but every tick
// before the episode's new hold starts nothing, and the verdict reports the
// hold.
func TestCommittedStartupDeathHoldYieldsToOneOperatorWake(t *testing.T) {
	h := newCommittedStartupDeathHarness(t)
	for n := 1; n <= 6; n++ {
		h.nextStart(n)
	}
	hold := h.episode().StartHoldUntil()
	h.env.clk.Advance(30 * time.Second)
	if starts := h.tick(); starts != 0 || !h.env.clk.Now().Before(hold) {
		t.Fatalf("before the wake: %d start(s) at %v, want the episode's hold %v to hold the row", starts, h.env.clk.Now(), hold)
	}
	if _, err := sessionFrontDoor(h.env.store).WakeSession(h.beadID, h.env.clk.Now().UTC(), sessionpkg.WakeOpts{}); err != nil {
		t.Fatalf("WakeSession(%s): %v", h.beadID, err)
	}
	if why := h.wakeVerdict(); why != "" {
		t.Fatalf("wake verdict %q, want the start the gate makes", why)
	}
	if starts := h.tick(); starts != 1 {
		t.Fatalf("the tick after the wake: %d start(s), want the one launch the wake released (stderr=%s)", starts, h.env.stderr.String())
	}
	ep := h.episode()
	if ep.ConsecutiveCount != 7 {
		t.Fatalf("episode %+v after the released launch died, want its seventh failure", ep)
	}
	if got := h.bead().Metadata["wake_request"]; got != string(sessionpkg.WakeCauseExplicit) {
		t.Fatalf("wake_request %q after the released launch died, want the request its PreWake undo restores", got)
	}
	if why := h.wakeVerdict(); !strings.Contains(why, "startup-health") {
		t.Fatalf("wake verdict %q after the released launch died, want the episode's hold", why)
	}
	hold = ep.StartHoldUntil()
	for h.env.clk.Advance(30 * time.Second); h.env.clk.Now().Before(hold); h.env.clk.Advance(30 * time.Second) {
		if starts := h.tick(); starts != 0 {
			t.Fatalf("%d start(s) at %v, before the episode's hold %v: the restored wake request released it again", starts, h.env.clk.Now(), hold)
		}
	}
}

// TestCommitStartFailureCommittedStartupDeathAccruesEpisode kills a legacy
// committed start-failure arm that accrues the startup-health episode on
// anything but a startup death, or that changes its wake-failure accounting:
// a startup death accrues one failure; a capacity refusal wrapping a startup
// death and a non-death start error accrue none; in every case the row's
// writes equal the committed arm's restore plus recordWakeFailure.
func TestCommitStartFailureCommittedStartupDeathAccruesEpisode(t *testing.T) {
	now := time.Date(2026, 3, 8, 12, 0, 0, 0, time.UTC)
	died := fmt.Errorf("%w: session %q", runtime.ErrSessionDiedDuringStartup, "worker")
	row := func() beads.Bead {
		return makeBead("b1", map[string]string{
			"session_name": "worker", "template": "worker", "provider": "claude", "work_dir": "/work", "wake_attempts": "1",
		})
	}
	tp := TemplateParams{SessionName: "worker", TemplateName: "worker"}
	for _, c := range []struct {
		name    string
		err     error
		died    bool
		accrues bool
	}{
		{"startup death", died, true, true},
		{"capacity refusal wrapping a startup death", &runtime.CapacityError{ExitCode: 75, Err: died}, true, false},
		{"non-death start error", errors.New("boom"), false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			clk := &clock.Fake{Time: now}
			store := newTestStore()
			store.persistRow(row())
			commitStartFailure(startResult{
				prepared:          preparedStart{candidate: startCandidate{info: seedSessionInfo(row()), tp: tp}},
				err:               c.err,
				outcome:           TraceOutcomeProviderError,
				diedDuringStartup: c.died,
			}, sessionFrontDoor(store), clk, events.Discard, 0, io.Discard, nil)

			want := newTestStore()
			want.persistRow(row())
			if err := sessionFrontDoor(want).SetMarker("b1", "last_woke_at", ""); err != nil {
				t.Fatal(err)
			}
			recordWakeFailure(seedSessionInfo(row()), nil, sessionFrontDoor(want), clk, tp.DisplayName(), startResumeFailure(false, c.died, "", c.err, ""), events.Discard)
			if !reflect.DeepEqual(store.metadata["b1"], want.metadata["b1"]) {
				t.Fatalf("row writes %v, want the wake-failure accounting's %v", store.metadata["b1"], want.metadata["b1"])
			}

			ep, err := sessionFrontDoor(store).LoadStartupHealthEpisode("worker")
			if err != nil {
				t.Fatalf("LoadStartupHealthEpisode: %v", err)
			}
			if accrued := ep.ConsecutiveCount == 1; accrued != c.accrues || ep.ConsecutiveCount > 1 {
				t.Fatalf("episode %+v, want accrued %v", ep, c.accrues)
			}
		})
	}
}

// errV2Died is a v2 launch's startup death.
var errV2Died = fmt.Errorf("%w: session %q", runtime.ErrSessionDiedDuringStartup, "s-gc-1")

// v2Episode is the kit row's startup-health episode.
func v2Episode(t *testing.T, k *txKit) sessionpkg.StartupHealthEpisode {
	t.Helper()
	key := startupHealthEpisodeKey(k.p.World.Census.Rows[k.it.Key].Info, "s-gc-1")
	ep, err := sessionFrontDoor(k.backing).LoadStartupHealthEpisode(key)
	if err != nil {
		t.Fatalf("LoadStartupHealthEpisode(%s): %v", key, err)
	}
	return ep
}

// TestV2CommittedStartupDeathAccruesAndKeepsTheAbandon kills a v2 committed
// start-failure arm that does not accrue the startup-health episode on a
// startup death, or that changes the abandon's writes: the fifth failed
// launch of a committed seat dies during startup, settles died-during-startup,
// accrues one episode failure, and writes the same wake_attempts and
// quarantine as any other failure.
func TestV2CommittedStartupDeathAccruesAndKeepsTheAbandon(t *testing.T) {
	k := failingLaunch(t, errV2Died, "asleep", "sleep_reason", "idle", "wake_attempts", "4")
	if s := k.runKind(); s.Cause != causeDiedDuringStartup {
		t.Fatalf("settlement %+v, want died-during-startup", s)
	}
	if k.meta("wake_attempts") != "5" || k.meta("sleep_reason") != "quarantine" || k.meta("quarantined_until") == "" {
		t.Fatalf("attempts %q reason %q quarantined_until %q; want the abandon's accrual and quarantine", k.meta("wake_attempts"), k.meta("sleep_reason"), k.meta("quarantined_until"))
	}
	if ep := v2Episode(t, k); ep.ConsecutiveCount != 1 || ep.Kind != sessionpkg.FailureKindOther {
		t.Fatalf("episode %+v, want one failure accrued", ep)
	}
}

// TestV2CommittedNonDeathFailuresDoNotAccrue kills a v2 committed arm that
// accrues on a failure that is not a startup death: an unpaced capacity
// refusal wrapping a startup death and a plain start error each keep the
// abandon's one wake failure and leave no episode.
func TestV2CommittedNonDeathFailuresDoNotAccrue(t *testing.T) {
	for name, err := range map[string]error{
		"capacity refusal wrapping a startup death": &runtime.CapacityError{ExitCode: 75, Err: errV2Died},
		"non-death start error":                     errors.New("boom"),
	} {
		t.Run(name, func(t *testing.T) {
			k := failingLaunch(t, err, "asleep", "sleep_reason", "idle", "wake_attempts", "1")
			if s := k.runKind(); s.Cause != causeStartError || k.meta("wake_attempts") != "2" {
				t.Fatalf("settlement %+v, attempts %q; want start-error with one wake failure accrued", s, k.meta("wake_attempts"))
			}
			if ep := v2Episode(t, k); ep.ConsecutiveCount != 0 {
				t.Fatalf("episode %+v, want none", ep)
			}
		})
	}
}

// TestV2CommittedStartupDeathEpisodeClearsOnRecovery kills a v2 committed
// episode that outlives the seat's recovery: a committed startup death
// accrued through the failure Call's read is cleared by the next launch that
// commits, and the doctor check reports OK.
func TestV2CommittedStartupDeathEpisodeClearsOnRecovery(t *testing.T) {
	k, _ := launchKit(t, "asleep")
	row := k.p.World.Census.Rows[k.it.Key].Info
	key := startupHealthEpisodeKey(row, "s-gc-1")
	caps := txCaps{episode: startupHealthRecord{store: k.cache}, start: startCaps{sp: k.sp, clock: newFakePlannerClock(gatherNow)}}
	for i := 0; i < defaultMaxWakeAttempts; i++ {
		readStartFailure(context.Background(), caps, startFailure{cause: causeDiedDuringStartup, err: errV2Died, died: true, row: row, name: "s-gc-1", episode: key})
	}
	if ep := v2Episode(t, k); ep.ConsecutiveCount != defaultMaxWakeAttempts {
		t.Fatalf("episode %+v after %d committed startup deaths, want %d", ep, defaultMaxWakeAttempts, defaultMaxWakeAttempts)
	}
	check := newStartupHealthEpisodesCheck(&config.City{}, t.TempDir(), func(string) (beads.Store, error) { return k.backing, nil })
	if result := check.Run(&doctor.CheckContext{}); result.Status != doctor.StatusError {
		t.Fatalf("doctor status %v before recovery, want error", result.Status)
	}
	if s := k.runKind(); s.Outcome != settledLanded {
		t.Fatalf("settlement %+v, want the launch committed", s)
	}
	if ep := v2Episode(t, k); ep.ConsecutiveCount != 0 {
		t.Fatalf("episode %+v after the committed launch, want cleared", ep)
	}
	if result := check.Run(&doctor.CheckContext{}); result.Status != doctor.StatusOK {
		t.Fatalf("doctor status %v after recovery, want OK (%#v)", result.Status, result)
	}
}

// TestV2OperatorWakeReleasesTheEpisodeHoldForOneLaunch kills a v2 start gate
// that holds a seat its operator woke, and a release that outlasts the one
// launch the wake asked for (#5442 review): a seat its episode holds, woken
// since the episode's last failure, is started; that launch dies during
// startup, its abandon restores the wake request with the rest of its
// PreWake and the episode accrues the death, and the seat's next decision
// holds it until the episode's new hold.
func TestV2OperatorWakeReleasesTheEpisodeHoldForOneLaunch(t *testing.T) {
	requested := gatherNow.Add(-time.Minute).Format(time.RFC3339)
	k := failingLaunch(t, errV2Died, "asleep", "wake_request", string(sessionpkg.WakeCauseExplicit), "wake_requested_at", requested)
	key := startupHealthEpisodeKey(k.p.World.Census.Rows[k.it.Key].Info, "s-gc-1")
	if err := sessionFrontDoor(k.cache).SaveStartupHealthEpisode(sessionpkg.StartupHealthEpisode{
		SessionName: key, ConsecutiveCount: 6, FirstFailureAt: gatherNow.Add(-time.Hour), LastFailureAt: gatherNow.Add(-2 * time.Minute),
		QuarantinedUntil: gatherNow.Add(3 * time.Minute), BackoffUntil: gatherNow.Add(6 * time.Minute),
	}); err != nil {
		t.Fatal(err)
	}
	// decide is the seat's decision on a pass that reads the row and its
	// episode as they stand, wanting it awake with its runtime gone.
	decide := func() (intent, time.Time) {
		t.Helper()
		w := *k.p.World
		w.Census = readCensus(t, gatherNow, censusLegs(rowLeg, k.cache))
		ep, err := sessionFrontDoor(k.cache).LoadStartupHealthEpisode(key)
		if err != nil {
			t.Fatalf("LoadStartupHealthEpisode(%s): %v", key, err)
		}
		w.Episodes = map[string]sessionpkg.StartupHealthEpisode{key: ep}
		a := &allocDecision{Snapshot: &selectionSnapshot{Entries: map[rowKey]*selectionEntry{
			k.it.Key: {Key: k.it.Key, Liveness: livenessGone, Desired: desireWake},
		}}}
		return decideRow(&w, a, k.it.Key)
	}
	if it, _ := decide(); it.Kind != intentStart {
		t.Fatalf("the woken seat: decideRow = (%q, %q), want the start the wake released", it.Kind, it.Reason)
	}
	if s := k.runKind(); s.Cause != causeDiedDuringStartup {
		t.Fatalf("settlement %+v, want died-during-startup", s)
	}
	if got := k.meta("wake_request"); got != string(sessionpkg.WakeCauseExplicit) {
		t.Fatalf("wake_request %q after the released launch died, want the request its abandon restores", got)
	}
	ep := v2Episode(t, k)
	if ep.ConsecutiveCount != 7 {
		t.Fatalf("episode %+v after the released launch died, want its seventh failure", ep)
	}
	if it, next := decide(); it.Reason != decideStartEpisode || !next.Equal(ep.StartHoldUntil()) {
		t.Fatalf("after the released launch died: decideRow = (%q, %q, next %v), want held until the episode's hold %v", it.Kind, it.Reason, next, ep.StartHoldUntil())
	}
}

// TestReadStartFailureCommittedStartupDeathMatchesLegacy kills a v2
// committed startup-death accrual that drifts from legacy's: for the same
// errors and clock, readStartFailure and recordStartupHealthFailure accrue
// equal episodes (count, kind, backoff, quarantine), a deadline included.
func TestReadStartFailureCommittedStartupDeathMatchesLegacy(t *testing.T) {
	for name, err := range map[string]error{
		"startup death":          errV2Died,
		"deadline startup death": fmt.Errorf("%w: %w", context.DeadlineExceeded, errV2Died),
	} {
		t.Run(name, func(t *testing.T) {
			v2Store, legacyStore := beads.NewMemStore(), beads.NewMemStore()
			clk := &clock.Fake{Time: gatherNow}
			for i := 0; i < defaultMaxWakeAttempts+1; i++ {
				caps := txCaps{episode: startupHealthRecord{store: v2Store}, start: startCaps{sp: newSimProvider(), clock: newFakePlannerClock(clk.Now())}}
				readStartFailure(context.Background(), caps, startFailure{cause: causeDiedDuringStartup, err: err, died: true, name: "s-gc-1", episode: "s-gc-1"})
				recordStartupHealthFailure(sessionpkg.Info{}, "s-gc-1", "", err, sessionFrontDoor(legacyStore), clk, events.Discard, io.Discard)
				v2, _ := sessionFrontDoor(v2Store).LoadStartupHealthEpisode("s-gc-1")
				legacy, _ := sessionFrontDoor(legacyStore).LoadStartupHealthEpisode("s-gc-1")
				if v2.ConsecutiveCount != i+1 || v2.ConsecutiveCount != legacy.ConsecutiveCount || v2.Kind != legacy.Kind ||
					!v2.BackoffUntil.Equal(legacy.BackoffUntil) || !v2.QuarantinedUntil.Equal(legacy.QuarantinedUntil) {
					t.Fatalf("failure %d: v2 episode %+v, legacy %+v; want equal", i+1, v2, legacy)
				}
				clk.Advance(time.Hour)
			}
		})
	}
}
