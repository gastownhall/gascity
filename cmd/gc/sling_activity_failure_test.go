package main

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// slingActivityProvider can fail activity independently for each live instance.
// Session-not-found is a distinct observation result, not a queue candidate.
type slingActivityProvider struct {
	*runtime.Fake
	activityErrors map[string]error
	missing        map[string]bool
}

func (p *slingActivityProvider) GetLastActivity(name string) (time.Time, error) {
	if err := p.activityErrors[name]; err != nil {
		return time.Time{}, err
	}
	return p.Fake.GetLastActivity(name)
}

func (p *slingActivityProvider) ObserveLivenessWithError(name string, names []string) (runtime.Liveness, error) {
	if p.missing[name] {
		return runtime.Liveness{}, fmt.Errorf("session %s: %w", name, runtime.ErrSessionNotFound)
	}
	return runtime.ObserveLiveness(p.Fake, name, names), nil
}

type slingActivityFixture struct {
	deps           slingDeps
	stdout, stderr *bytes.Buffer
	sp             *slingActivityProvider
	agent          config.Agent
	pollers        []string
}

func newSlingActivityFixture(t *testing.T, pool bool) *slingActivityFixture {
	t.Helper()
	a := config.Agent{Name: "worker", MaxActiveSessions: intPtr(1)}
	if pool {
		a.MaxActiveSessions = intPtr(3)
	}
	sp := &slingActivityProvider{Fake: runtime.NewFake(), activityErrors: map[string]error{}, missing: map[string]bool{}}
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}, Agents: []config.Agent{a}}
	deps, stdout, stderr := testDeps(cfg, sp, newFakeRunner().run)
	deps.CityPath = slingNudgeTestCity(t)
	f := &slingActivityFixture{deps: deps, stdout: stdout, stderr: stderr, sp: sp, agent: a}
	previous := startNudgePoller
	startNudgePoller = func(_, key, _ string) error {
		f.pollers = append(f.pollers, key)
		return nil
	}
	t.Cleanup(func() { startNudgePoller = previous })
	return f
}

func (f *slingActivityFixture) instance(t *testing.T, store beads.Store, slot int, state string) (string, string) {
	t.Helper()
	identity := "worker-" + strconv.Itoa(slot)
	name := "activity-test-runtime-" + strconv.Itoa(slot)
	row, err := store.Create(beads.Bead{
		Title: identity, Type: sessionBeadType, Labels: []string{sessionBeadLabel},
		Metadata: map[string]string{"template": "worker", "session_name": name, "pool_slot": strconv.Itoa(slot)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if state != "stopped" && state != "missing" {
		if err := f.sp.Start(context.Background(), name, runtime.Config{}); err != nil {
			t.Fatal(err)
		}
	}
	if state == "error" {
		f.sp.activityErrors[name] = fmt.Errorf("clock for %s unreadable: %w", name, runtime.ErrRuntimeUnavailable)
	}
	f.sp.missing[name] = state == "missing"
	return identity, row.ID
}

func (f *slingActivityFixture) queued(t *testing.T) []queuedNudge {
	t.Helper()
	pending, inflight, dead, err := listQueuedNudgesMatching(f.deps.CityPath, time.Now(), clock.Real{}, func(string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if len(inflight) != 0 || len(dead) != 0 {
		t.Errorf("unexpected in-flight/dead nudges: %d/%d", len(inflight), len(dead))
	}
	return pending
}

func (f *slingActivityFixture) assertNotTyped(t *testing.T) {
	t.Helper()
	for _, call := range f.sp.Calls {
		if call.Method == "Nudge" || call.Method == "NudgeNow" || call.Method == "SendKeys" {
			t.Errorf("observation failure typed input: %+v", call)
		}
	}
}

func (f *slingActivityFixture) assertObservationDiagnostic(t *testing.T, wantError string) {
	t.Helper()
	combined := strings.ToLower(f.stdout.String() + f.stderr.String())
	if strings.Contains(combined, "asleep") || strings.Contains(combined, "no running sessions") {
		t.Errorf("uncertain liveness reported as absence: stdout=%q stderr=%q", f.stdout.String(), f.stderr.String())
	}
	if got := f.stderr.String(); !strings.Contains(strings.ToLower(got), "observ") || !strings.Contains(got, wantError) {
		t.Errorf("stderr=%q, want failed-observation diagnostic with %q", got, wantError)
	}
	if !strings.Contains(strings.ToLower(f.stdout.String()+f.stderr.String()), "poke") {
		t.Errorf("no controller poke result: stdout=%q stderr=%q", f.stdout.String(), f.stderr.String())
	}
}

// Exercise sling's command path: routing succeeds even when the courtesy
// nudge must be held, with exactly one queued copy and a truthful diagnostic.
func TestSlingFixedAgentQueuesNudgeWithUnavailableActivity(t *testing.T) {
	f := newSlingActivityFixture(t, false)
	if err := f.sp.Start(context.Background(), "worker", runtime.Config{}); err != nil {
		t.Fatal(err)
	}
	wantError := fmt.Errorf("fixed clock unreadable: %w", runtime.ErrRuntimeUnavailable)
	f.sp.activityErrors["worker"] = wantError
	f.sp.Calls = nil
	opts := testOpts(f.agent, "BL-1")
	opts.Nudge = true
	if code := doSling(opts, f.deps, nil, f.stdout, f.stderr); code != 0 {
		t.Fatalf("sling returned %d: %s", code, f.stderr.String())
	}
	items := f.queued(t)
	if len(items) != 1 || items[0].Agent != "worker" || items[0].Source != "sling" || !strings.Contains(items[0].Message, slingNudgeText) {
		t.Errorf("queued=%+v, want one sling nudge for worker", items)
	}
	if len(f.pollers) != 1 {
		t.Errorf("pollers=%v, want exactly one", f.pollers)
	}
	f.assertNotTyped(t)
	f.assertObservationDiagnostic(t, wantError.Error())
}

func TestSlingPoolRetainsFirstUnobservableInstanceNudge(t *testing.T) {
	for _, states := range [][]string{{"error"}, {"error", "error"}, {"stopped", "error"}, {"missing", "error"}} {
		t.Run(strings.Join(states, " then "), func(t *testing.T) {
			f := newSlingActivityFixture(t, true)
			var wantAgent, wantID, wantError string
			for i, state := range states {
				agent, id := f.instance(t, f.deps.Store, i+1, state)
				if state == "error" && wantID == "" {
					wantAgent, wantID = agent, id
					wantError = f.sp.activityErrors["activity-test-runtime-"+strconv.Itoa(i+1)].Error()
				}
			}
			f.sp.Calls = nil
			doSlingNudge(&f.agent, f.deps.CityName, f.deps.CityPath, f.deps.Cfg, f.sp, f.deps.Store, "BL-1", f.stdout, f.stderr)
			items := f.queued(t)
			if len(items) != 1 || items[0].Agent != wantAgent || items[0].SessionID != wantID || items[0].Source != "sling" {
				t.Errorf("queued=%+v, want exactly one sling nudge for first unobservable %s (%s)", items, wantAgent, wantID)
			}
			if len(f.pollers) != 1 || f.pollers[0] != wantID {
				t.Errorf("pollers=%v, want exactly one for %s", f.pollers, wantID)
			}
			f.assertNotTyped(t)
			f.assertObservationDiagnostic(t, wantError)
		})
	}
}

// A later store pass can find a healthy instance after the first store found
// only an observation error. Do not commit to that error until all passes end.
func TestSlingPoolPrefersObservedRunningOverUnavailableActivity(t *testing.T) {
	for _, laterStore := range []bool{false, true} {
		t.Run(fmt.Sprintf("later city store=%v", laterStore), func(t *testing.T) {
			f := newSlingActivityFixture(t, true)
			f.instance(t, f.deps.Store, 1, "error")
			var healthyStore beads.Store = f.deps.Store
			if laterStore {
				city := beads.NewMemStore()
				healthyStore = city
				writeSlingTestCity(t, f.deps.CityPath, "[workspace]\nname = \"test-city\"\n\n[[agent]]\nname = \"worker\"\nmax_active_sessions = 3\n")
				previous := slingOpenCityStore
				slingOpenCityStore = func(string) (beads.Store, error) { return city, nil }
				t.Cleanup(func() { slingOpenCityStore = previous })
			}
			wantAgent, wantID := f.instance(t, healthyStore, 2, "running")
			f.sp.Calls = nil
			doSlingNudge(&f.agent, f.deps.CityName, f.deps.CityPath, f.deps.Cfg, f.sp, f.deps.Store, "BL-1", f.stdout, f.stderr)
			items := f.queued(t)
			// Fake has no observed idle turn, so a selected healthy instance also
			// queues. The queue's fence proves which instance was selected.
			if len(items) != 1 || items[0].Agent != wantAgent || items[0].SessionID != wantID {
				t.Errorf("queued=%+v, want only healthy %s (%s)", items, wantAgent, wantID)
			}
			if strings.Contains(f.stdout.String()+f.stderr.String(), "No running sessions") {
				t.Errorf("missed healthy instance: stdout=%q stderr=%q", f.stdout.String(), f.stderr.String())
			}
		})
	}
}

func TestSlingPoolCleanAbsenceDoesNotQueueObservationFallback(t *testing.T) {
	for _, state := range []string{"stopped", "missing"} {
		t.Run(state, func(t *testing.T) {
			f := newSlingActivityFixture(t, true)
			f.instance(t, f.deps.Store, 1, state)
			doSlingNudge(&f.agent, f.deps.CityName, f.deps.CityPath, f.deps.Cfg, f.sp, f.deps.Store, "BL-1", f.stdout, f.stderr)
			if items := f.queued(t); len(items) != 0 {
				t.Errorf("queued=%+v, want no nudge for %s instance", items, state)
			}
			if len(f.pollers) != 0 {
				t.Errorf("pollers=%v, want none for %s", f.pollers, state)
			}
			if !strings.Contains(f.stdout.String()+f.stderr.String(), "No running sessions") {
				t.Errorf("clean absence lost normal output: stdout=%q stderr=%q", f.stdout.String(), f.stderr.String())
			}
			f.assertNotTyped(t)
		})
	}
}

// A worker site records a wake instead of queueing text locally. The pool's
// observation error must survive that handoff and must not be called sleep.
func TestSlingWorkerSitePoolRecordsWakeWithUnavailableActivity(t *testing.T) {
	f := newSlingActivityFixture(t, true)
	_, id := f.instance(t, f.deps.Store, 1, "error")
	sleepUnheld(t, f.deps.Store, id)
	resetControlPlaneForTest(t)
	makeWorkerSite(t, f.deps.CityPath)
	dials := countSocketDials(t)
	f.sp.Calls = nil

	opts := testOpts(f.agent, "BL-1")
	opts.Nudge = true
	if code := doSling(opts, f.deps, nil, f.stdout, f.stderr); code != 0 {
		t.Fatalf("sling returned %d: %s", code, f.stderr.String())
	}

	assertWakeRecordedForTheController(t, f.deps.Store, f.sp.Fake, id, 0)
	assertNoNudgeQueued(t, f.deps.CityPath)
	assertNudgeNotQueuedNotice(t, f.stderr.String(), true)
	f.assertNotTyped(t)
	if len(f.pollers) != 0 {
		t.Errorf("pollers=%v, want none on a worker site", f.pollers)
	}
	if got := dials.Load(); got != 0 {
		t.Errorf("sling dialed %d gc sockets on a worker site, want 0", got)
	}
	wantError := f.sp.activityErrors["activity-test-runtime-1"].Error()
	if got := f.stderr.String(); !strings.Contains(got, "could not observe session") || !strings.Contains(got, "worker-1") || !strings.Contains(got, wantError) {
		t.Errorf("stderr=%q, want failed observation of worker-1 with %q", got, wantError)
	}
	if got := f.stdout.String(); !strings.Contains(got, `Session "worker-1" was not observed`) || !strings.Contains(got, "recorded a wake for the remote controller") {
		t.Errorf("stdout=%q, want an unobserved worker-1 with its recorded wake", got)
	}
	combined := f.stdout.String() + f.stderr.String()
	if strings.Contains(combined, "is asleep") || strings.Contains(combined, "No running sessions") {
		t.Errorf("unobservable instance reported as absent: stdout=%q stderr=%q", f.stdout.String(), f.stderr.String())
	}
}

func TestSlingWorkerSiteKnownAbsenceKeepsAsleepDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "no observation error"},
		{name: "runtime session not found", err: fmt.Errorf("runtime lookup: %w", runtime.ErrSessionNotFound)},
		{name: "session not found", err: fmt.Errorf("session lookup: %w", session.ErrSessionNotFound)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, fake, target := dormantWorkerSiteSession(t)
			target.unobserved = tc.err
			beforeCalls := len(fake.Calls)
			var stdout, stderr bytes.Buffer
			deliverSlingNudge(target, fake, store, store, target.cityPath, "BL-1", &stdout, &stderr)

			assertWakeRecordedForTheController(t, store, fake, target.sessionID, beforeCalls)
			assertNoNudgeQueued(t, target.cityPath)
			assertNudgeNotQueuedNotice(t, stderr.String(), true)
			if got := stdout.String(); !strings.Contains(got, `Session "worker" is asleep`) || !strings.Contains(got, "recorded a wake for the remote controller") {
				t.Errorf("stdout=%q, want the normal asleep wake diagnostic", got)
			}
			if got := stdout.String() + stderr.String(); strings.Contains(got, "could not observe session") || strings.Contains(got, "was not observed") {
				t.Errorf("known absence reported as observation failure: stdout=%q stderr=%q", stdout.String(), stderr.String())
			}
		})
	}
}
