package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// backoffTestPatrol is the patrol interval the backoff tests' passes run at:
// the first window.
const backoffTestPatrol = 15 * time.Second

// errLiveDemandDown is the hard failure of a live demand read in these tests:
// a store that spent its read budget and answered nothing. Its text is unique
// so a test can find its log lines among any other test's.
var errLiveDemandDown = errors.New("demand backoff test: the store spent its read budget")

// partialLiveDemand is a live read that answered with some rows: one tier, or
// some rows, did not decode.
func partialLiveDemand() error {
	return &beads.PartialResultError{Op: "demand backoff test", Err: errors.New("one tier did not answer")}
}

// liveDemandBacking is the backing of a remote work store's CachingStore in
// the backoff tests. It counts the two live reads every demand pass makes of a
// work store: the raw open List (a Live List of status open, AllowScan) and
// Ready, which only the live tier reaches through a primed cache. Each answers
// with the error the test set: nil, a hard failure (no rows) or a partial
// result (with the rows). Embedding the Store interface hides MemStore's
// optional capabilities, so every backing read the cache makes passes through
// these methods.
type liveDemandBacking struct {
	beads.Store
	mu         sync.Mutex
	openReads  int
	readyReads int
	openErr    error
	readyErr   error
	// hold, when set, keeps each live read from answering until it is
	// closed: a read slower than the pass that started it.
	hold chan struct{}
}

func (b *liveDemandBacking) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := b.Store.List(q)
	if !q.Live || q.Status != "open" || !q.AllowScan {
		return rows, err
	}
	b.mu.Lock()
	b.openReads++
	fail, hold := b.openErr, b.hold
	b.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return liveDemandAnswer(rows, err, fail)
}

func (b *liveDemandBacking) Ready(q ...beads.ReadyQuery) ([]beads.Bead, error) {
	rows, err := b.Store.Ready(q...)
	b.mu.Lock()
	b.readyReads++
	fail, hold := b.readyErr, b.hold
	b.mu.Unlock()
	if hold != nil {
		<-hold
	}
	return liveDemandAnswer(rows, err, fail)
}

// holdReads makes every later live read wait until the returned channel is
// closed.
func (b *liveDemandBacking) holdReads() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hold = make(chan struct{})
	return b.hold
}

// liveDemandAnswer is a read's answer under fail: its rows when fail is nil,
// its rows with fail when fail is a partial result, and no rows with a hard
// failure.
func liveDemandAnswer(rows []beads.Bead, err, fail error) ([]beads.Bead, error) {
	switch {
	case err != nil || fail == nil:
		return rows, err
	case beads.IsPartialResult(fail):
		return rows, fail
	default:
		return nil, fail
	}
}

// fail sets how the live open List and the live Ready answer from now on.
func (b *liveDemandBacking) fail(openErr, readyErr error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.openErr, b.readyErr = openErr, readyErr
}

// reads returns how many live open Lists and live Readies reached the store.
func (b *liveDemandBacking) reads() (open, ready int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.openReads, b.readyReads
}

// newLiveDemandStore primes a CachingStore over a liveDemandBacking seeded
// with seed: a remote work store's shape, whose cached tier answers from
// memory and whose live tier reads the backing.
func newLiveDemandStore(t *testing.T, seed ...beads.Bead) (*beads.CachingStore, *liveDemandBacking) {
	t.Helper()
	backing := &liveDemandBacking{Store: beads.NewMemStoreFrom(0, seed, nil)}
	cache := beads.NewCachingStoreForTest(backing, nil)
	if err := cache.Prime(context.Background()); err != nil {
		t.Fatalf("prime the work store's cache: %v", err)
	}
	return cache, backing
}

// backoffHarness runs consecutive demand passes on a fake clock, every pass
// through one shared backoff, as a controller's passes are.
type backoffHarness struct {
	clk     *clock.Fake
	start   time.Time
	backoff *demandLiveBackoff
	mu      sync.Mutex
	logged  []string
}

func newBackoffHarness() *backoffHarness {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	h := &backoffHarness{clk: &clock.Fake{Time: t0}, start: t0}
	h.backoff = &demandLiveBackoff{clock: h.clk, logf: func(format string, args ...any) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.logged = append(h.logged, fmt.Sprintf(format, args...))
	}}
	return h
}

// logs returns what the backoff logged so far.
func (h *backoffHarness) logs() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.logged)
}

func (h *backoffHarness) elapsed() time.Duration { return h.clk.Time.Sub(h.start) }

// reads is one pass's demand reads: legacy's, with the live ones gated by the
// harness's backoff, as controllerDemandReads gives a controller's pass.
func (h *backoffHarness) reads() demandReads {
	return legacyDemandReads{backoff: h.backoff, patrol: backoffTestPatrol}
}

// pass is one demand pass over store at the harness's clock: the assigned-work
// collection, the read point that makes both live reads of a work store,
// through a fresh per-pass cache, as each controller pass builds its own.
func (h *backoffHarness) pass(store beads.Store, sessions *sessionBeadSnapshot) ([]beads.Bead, bool) {
	cache := newReadyDemandCache().withDemandReads(h.reads())
	work, _, _, _, partial := collectAssignedWorkBeadsWithStores("", demandReadsTestConfig(), store, nil, nil, sessions, cache)
	return work, partial
}

// assigneeSessions opens a session bead in store for each name and returns
// their snapshot: assignees whose ready work the assigned-work collection
// probes with the live Ready read.
func assigneeSessions(t *testing.T, store beads.Store, names ...string) *sessionBeadSnapshot {
	t.Helper()
	var sessions []beads.Bead
	for _, name := range names {
		s, err := store.Create(beads.Bead{
			Title: name + " session", Type: sessionBeadType, Status: "open",
			Metadata: map[string]string{"session_name": name, "template": "worker", "state": "asleep"},
		})
		if err != nil {
			t.Fatalf("create session %s: %v", name, err)
		}
		sessions = append(sessions, s)
	}
	return newSessionBeadSnapshot(sessions)
}

// Kills: a failed live demand read that every pass repeats (no backoff), and a
// backoff that never ends. With both live reads of a work store failing, the
// first pass reads each once; every pass inside the window, one patrol, skips
// both and is partial, as the failed pass was; the pass at the window's end
// reads again, and a second consecutive failure doubles the window. Each read
// logs its skip once per window, however many passes skip it.
func TestDemandLiveBackoffSkipsAFailedReadUntilItsWindowEnds(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	h := newBackoffHarness()
	step := func(after time.Duration, wantOpen, wantReady int) {
		t.Helper()
		h.clk.Advance(after)
		if _, partial := h.pass(store, nil); !partial {
			t.Fatalf("pass at +%s is not partial; a failed or skipped live read leaves the pass partial", h.elapsed())
		}
		if open, ready := backing.reads(); open != wantOpen || ready != wantReady {
			t.Fatalf("after the pass at +%s the store saw %d live open List(s) and %d live Ready(s), want %d and %d", h.elapsed(), open, ready, wantOpen, wantReady)
		}
	}
	step(0, 1, 1)           // both fail: skipped for one patrol
	step(time.Second, 1, 1) // the tick queued behind the failed pass
	step(6*time.Second, 1, 1)
	step(7*time.Second, 1, 1) // +14s
	if got := h.logs(); len(got) != 2 {
		t.Fatalf("the first window logged %d line(s), want one per skipped read (2):\n%s", len(got), strings.Join(got, "\n"))
	}
	step(time.Second, 2, 2) // +15s: the window ended; both fail again, now for two patrols
	step(14*time.Second, 2, 2)
	step(15*time.Second, 2, 2) // +44s
	step(time.Second, 3, 3)    // +45s
	if got := h.logs(); len(got) != 4 {
		t.Fatalf("two windows logged %d line(s), want 4:\n%s", len(got), strings.Join(got, "\n"))
	}
	for _, line := range h.logs() {
		if !strings.Contains(line, errLiveDemandDown.Error()) {
			t.Errorf("skip line %q does not name the failure it backs off from", line)
		}
	}
}

// Kills: a backoff that a success does not clear, and one that is never
// retried. After its window a failed read is retried; a success ends the
// backoff, so the next pass reads live again; and a later failure starts over
// at one patrol rather than continuing the doubling.
func TestDemandLiveBackoffRetriesAfterItsWindowAndASuccessClearsIt(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	sessions := assigneeSessions(t, store, "worker-a")
	h := newBackoffHarness()
	step := func(after time.Duration, wantPartial bool, wantOpen, wantReady int) {
		t.Helper()
		h.clk.Advance(after)
		if _, partial := h.pass(store, sessions); partial != wantPartial {
			t.Fatalf("pass at +%s partial=%t, want %t", h.elapsed(), partial, wantPartial)
		}
		if open, ready := backing.reads(); open != wantOpen || ready != wantReady {
			t.Fatalf("after the pass at +%s the store saw %d live open List(s) and %d live Ready(s), want %d and %d", h.elapsed(), open, ready, wantOpen, wantReady)
		}
	}
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	step(0, true, 1, 1)
	step(14*time.Second, true, 1, 1)
	backing.fail(nil, nil)         // the store recovers inside the window
	step(time.Second, false, 2, 2) // +15s: retried, and it answers
	step(time.Second, false, 3, 3) // the next pass reads live again
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	step(time.Second, true, 4, 4)    // +17s: fails again
	step(14*time.Second, true, 4, 4) // +31s
	step(time.Second, true, 5, 5)    // +32s: one patrol, not two — the success reset the count
	step(29*time.Second, true, 5, 5) // +61s: the second consecutive failure doubled it
	step(time.Second, true, 6, 6)    // +62s
}

// Kills: a partial result taken for a failure, and one read's failure
// suppressing a different read of the same store. The open List answers
// partially (it carries rows) on every pass and is read on every pass, its
// rows serving each one; the Ready read fails outright beside it and is
// backed off.
func TestDemandLiveBackoffDoesNotBackOffAPartialResult(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	sessions := assigneeSessions(t, store, "worker-a")
	backing.fail(partialLiveDemand(), errLiveDemandDown)
	h := newBackoffHarness()
	for i := 1; i <= 4; i++ {
		work, partial := h.pass(store, sessions)
		if !partial {
			t.Fatalf("pass %d is not partial", i)
		}
		if !slices.Contains(ids(work), "gc-root") {
			t.Fatalf("pass %d captured %v, want the partial open List's assigned root gc-root", i, ids(work))
		}
		if open, ready := backing.reads(); open != i || ready != 1 {
			t.Fatalf("after pass %d the store saw %d live open List(s) and %d live Ready(s), want %d (partial: never backed off) and 1 (failed: backed off)", i, open, ready, i)
		}
		h.clk.Advance(time.Second)
	}
}

// Kills: a backoff that changes a pass when the reads succeed, and a failing
// store's backoff reaching a healthy one. A healthy store beside a failing one
// is read live on every pass, and every pass over it returns exactly what the
// same pass returns without a backoff.
func TestDemandLiveBackoffReadsAHealthyStoreEveryPassAsToday(t *testing.T) {
	seed := []beads.Bead{assignedWorkflowRoot("gc-root", "worker-1"), assignedDemandBead("gc-a1", "open")}
	healthy, healthyBacking := newLiveDemandStore(t, seed...)
	healthySessions := assigneeSessions(t, healthy, "worker-a")
	control, _ := newLiveDemandStore(t, seed...)
	controlSessions := assigneeSessions(t, control, "worker-a")
	failing, failingBacking := newLiveDemandStore(t, seed...)
	failingSessions := assigneeSessions(t, failing, "worker-a")
	failingBacking.fail(errLiveDemandDown, errLiveDemandDown)
	h := newBackoffHarness()
	for i := 1; i <= 4; i++ {
		got, gotPartial := h.pass(healthy, healthySessions)
		cache := newReadyDemandCache() // today's pass: no backoff
		want, _, _, _, wantPartial := collectAssignedWorkBeadsWithStores("", demandReadsTestConfig(), control, nil, nil, controlSessions, cache)
		if gotPartial || gotPartial != wantPartial || !slices.Equal(slices.Sorted(slices.Values(ids(got))), slices.Sorted(slices.Values(ids(want)))) {
			t.Fatalf("pass %d over the healthy store = %v (partial %t), want today's %v (partial %t)", i, ids(got), gotPartial, ids(want), wantPartial)
		}
		h.pass(failing, failingSessions)
		if open, ready := healthyBacking.reads(); open != i || ready != i {
			t.Fatalf("after pass %d the healthy store saw %d live open List(s) and %d live Ready(s), want %d of each", i, open, ready, i)
		}
		if open, ready := failingBacking.reads(); open != 1 || ready != 1 {
			t.Fatalf("after pass %d the failing store saw %d live open List(s) and %d live Ready(s), want 1 of each: backed off since the first", i, open, ready)
		}
		h.clk.Advance(time.Second)
	}
}

// Kills: a window that serves anything but the failure path's own answer, or
// that retains data from the failed pass. At the demand read point a failed
// live Ready is topped up from the cached tier (controllerDemandReady). A pass
// inside the window skips the live read and serves the cached tier as it is at
// that pass, a row written since the failure included, partial as the failure
// was.
func TestDemandLiveBackoffServesTheCurrentCachedTierAtTheDemandPoint(t *testing.T) {
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	backing.fail(nil, errLiveDemandDown)
	h := newBackoffHarness()
	demand := func() ([]beads.Bead, error) {
		return newReadyDemandCache().withDemandReads(h.reads()).controllerDemandReady(store, "")
	}
	rows, err := demand()
	if !beads.IsPartialResult(err) || !slices.Equal(ids(rows), []string{"gc-r1"}) {
		t.Fatalf("failed pass = %v, %v; want the cached gc-r1 with a partial result", ids(rows), err)
	}
	late, createErr := store.Create(routedDemandBead(""))
	if createErr != nil {
		t.Fatalf("write a routed row after the failure: %v", createErr)
	}
	h.clk.Advance(5 * time.Second)
	rows, err = demand()
	if !beads.IsPartialResult(err) || !errors.Is(err, errDemandLiveReadBackedOff) {
		t.Fatalf("pass inside the window: err = %v, want a partial result carrying the backed-off live read", err)
	}
	if want := slices.Sorted(slices.Values([]string{"gc-r1", late.ID})); !slices.Equal(slices.Sorted(slices.Values(ids(rows))), want) {
		t.Fatalf("pass inside the window served %v, want the cached tier as it is now, %v", ids(rows), want)
	}
	if _, ready := backing.reads(); ready != 1 {
		t.Fatalf("the store saw %d live Ready(s), want 1: the pass inside the window skips it", ready)
	}
}

// Kills: a skipped read logged once per assignee per pass. A failed live Ready
// is reported per assignee, as before; the passes inside its window add no
// per-assignee line, and the backoff logs the skip once.
func TestDemandLiveBackoffLogsASkipOncePerWindowNotPerAssignee(t *testing.T) {
	store, backing := newLiveDemandStore(t)
	snapshot := assigneeSessions(t, store, "worker-a", "worker-b", "worker-c")
	backing.fail(nil, errLiveDemandDown)
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	lines := func() int { return strings.Count(buf.String(), errLiveDemandDown.Error()) }

	h := newBackoffHarness()
	h.pass(store, snapshot)
	failed := lines()
	if failed < 3 {
		t.Fatalf("the failed pass logged its Ready failure %d time(s), want one per assignee (at least 3)", failed)
	}
	for i := 0; i < 3; i++ {
		h.clk.Advance(time.Second)
		if _, partial := h.pass(store, snapshot); !partial {
			t.Fatal("a pass inside the window is not partial")
		}
	}
	if got := lines() - failed; got != 0 {
		t.Fatalf("passes inside the window logged the skip %d time(s), want none per assignee:\n%s", got, buf.String())
	}
	if got := h.logs(); len(got) != 1 {
		t.Fatalf("the backoff logged %d line(s) for the window, want 1:\n%s", len(got), strings.Join(got, "\n"))
	}
	if _, ready := backing.reads(); ready != 1 {
		t.Fatalf("the store saw %d live Ready(s), want 1", ready)
	}
}

// Kills: backoff numbers other than the documented ones. The first window is
// one patrol and never under the 2s floor; each consecutive failure doubles it
// up to 5 minutes; a patrol longer than that is the window, so a window never
// ends before the next patrol pass.
func TestDemandLiveBackoffWindow(t *testing.T) {
	for _, tc := range []struct {
		patrol time.Duration
		want   []time.Duration // by consecutive failure, from the first
		cap    time.Duration
	}{
		{15 * time.Second, []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}, 5 * time.Minute},
		{30 * time.Second, []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute}, 5 * time.Minute},
		{500 * time.Millisecond, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}, 5 * time.Minute},
		{0, []time.Duration{2 * time.Second, 4 * time.Second}, 5 * time.Minute},
		{10 * time.Minute, []time.Duration{10 * time.Minute, 10 * time.Minute}, 10 * time.Minute},
	} {
		for i, want := range tc.want {
			if got := demandLiveBackoffWindow(tc.patrol, i+1); got != want {
				t.Errorf("patrol %s, failure %d: window %s, want %s", tc.patrol, i+1, got, want)
			}
		}
		if got := demandLiveBackoffWindow(tc.patrol, 1000); got != tc.cap {
			t.Errorf("patrol %s, failure 1000: window %s, want the cap %s", tc.patrol, got, tc.cap)
		}
	}
}

// Kills: the v2 external-reads lane re-reading a failed leg on every pass.
// With the city's backoff published, the lane pass after a failed one skips
// both live reads of the leg and records the skip as the leg's failed reads,
// which the v2 pass serves as it serves a failure.
func TestExternalReadsLaneBacksOffAFailedLeg(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil // the repairs step reads on its own; this test is about the sources

	passAndJoin(ctx, at(awaitEveryRead(lane), h.clk.Time))
	leg, ok := recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errLiveDemandDown) || !errors.Is(leg.ReadyAllErr, errLiveDemandDown) {
		t.Fatalf("first pass recorded %+v (ok=%t), want both reads failed", leg, ok)
	}
	h.clk.Advance(time.Second)
	passAndJoin(ctx, at(lane, h.clk.Time))
	if open, ready := backing.reads(); open != 1 || ready != 1 {
		t.Fatalf("after two lane passes the store saw %d live open List(s) and %d live Ready(s), want 1 of each", open, ready)
	}
	leg, ok = recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errDemandLiveReadBackedOff) || !errors.Is(leg.ReadyAllErr, errDemandLiveReadBackedOff) {
		t.Fatalf("second pass recorded %+v (ok=%t), want both reads skipped by the backoff", leg, ok)
	}
	if _, err := newV2DemandReads(h.clk.Time, lane.recording()).ReadyAll(store); !errors.Is(err, errDemandLiveReadBackedOff) || beads.IsPartialResult(err) {
		t.Fatalf("v2 serves the leg's Ready with err %v, want the skip as a hard failure", err)
	}
}

// Kills: a failed or skipped lane read that drops a leg's last good rows while
// they are fresh, and one that serves them past their freshness. The leg read
// well, then failed: the pass keeps serving the good rows as complete while
// the leg counts as failing for the steps, and the backoff skips the reads
// after the failure; once the good rows are three patrols old, the failure
// replaces them and the leg is partial, as a stale recording is.
func TestExternalReadsLaneServesALegsLastGoodRowsAfterAFailure(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	awaitEveryRead(lane)
	t0 := h.clk.Time
	passAt := func(after time.Duration, wantOpen, wantReady int) (rows []beads.Bead, err error) {
		t.Helper()
		h.clk.Time = t0.Add(after)
		passAndJoin(ctx, at(lane, h.clk.Time))
		if open, ready := backing.reads(); open != wantOpen || ready != wantReady {
			t.Fatalf("after the pass at +%s the store saw %d live open List(s) and %d live Ready(s), want %d and %d", after, open, ready, wantOpen, wantReady)
		}
		return newV2DemandReads(h.clk.Time, lane.recording()).ReadyAll(store)
	}
	if rows, err := passAt(0, 1, 1); err != nil || !slices.Equal(ids(rows), []string{"gc-r1"}) {
		t.Fatalf("good pass served %v, %v; want gc-r1", ids(rows), err)
	}
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	for _, tc := range []struct {
		after            time.Duration
		wantOpen, wantRd int
	}{
		{10 * time.Second, 2, 2}, // fails: the good rows (10s old) stay
		{20 * time.Second, 2, 2}, // inside the window: skipped
		{26 * time.Second, 3, 3}, // window over: fails again
		{44 * time.Second, 3, 3}, // skipped; the good rows are 44s old
	} {
		rows, err := passAt(tc.after, tc.wantOpen, tc.wantRd)
		if err != nil || !slices.Equal(ids(rows), []string{"gc-r1"}) {
			t.Fatalf("pass at +%s served %v, %v; want the last good gc-r1, complete", tc.after, ids(rows), err)
		}
		if !lane.recording().failing(sourceDemand) {
			t.Fatalf("pass at +%s: the leg does not count as failing; the steps would read it", tc.after)
		}
	}
	rows, err := passAt(46*time.Second, 3, 3) // the good rows are past three patrols
	if !errors.Is(err, errDemandLiveReadBackedOff) || len(rows) != 0 {
		t.Fatalf("pass at +46s served %v, %v; want no rows and the backed-off read: the good rows went stale", ids(rows), err)
	}
}

// Kills: a lane read that fails after its pass published and wakes the lane
// into reading the failing store again at once. The read ends late and wakes
// the lane, and the pass it wakes skips the leg: the store saw one read of
// each kind.
func TestExternalReadsLateFailedReadDoesNotReadTheStoreAgainAtOnce(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	lane.sourceDeadline = time.Millisecond // the pass publishes without the held read

	backing.fail(errLiveDemandDown, errLiveDemandDown)
	release := backing.holdReads()
	at(lane, h.clk.Time).pass(ctx)
	if _, ok := recordedLeg(lane.recording(), store); ok {
		t.Fatal("the first pass recorded the leg; its read should still be held")
	}
	close(release) // the held read fails now, after its pass published
	if err := lane.join(ctx); err != nil {
		t.Fatalf("join: %v", err)
	}
	if !lane.wantReads.Load() {
		t.Fatal("the late read did not wake the lane; the scenario needs the woken pass")
	}
	h.clk.Advance(time.Second)
	passAndJoin(ctx, at(lane, h.clk.Time)) // the pass the late read woke
	if open, ready := backing.reads(); open != 1 || ready != 1 {
		t.Fatalf("the store saw %d live open List(s) and %d live Ready(s), want 1 of each: the woken pass must skip the failed leg", open, ready)
	}
	leg, ok := recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errDemandLiveReadBackedOff) || !errors.Is(leg.ReadyAllErr, errDemandLiveReadBackedOff) {
		t.Fatalf("the woken pass recorded %+v (ok=%t), want both reads skipped by the backoff", leg, ok)
	}
}

// Kills: the legacy tick's demand fingerprint re-reading a failed store on
// every patrol. It reads before the demand pass, so a tick queued behind a
// failed one would read again at once. With the city's backoff published, a
// failed fingerprint read is skipped while its window lasts, and the skip
// hashes the same way each time, so the fingerprint holds across the window.
func TestDemandFingerprintBacksOffAFailedReady(t *testing.T) {
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	backing.fail(nil, errLiveDemandDown)
	cr := &CityRuntime{
		cityName: "test-city",
		cityPath: t.TempDir(),
		cfg:      &config.City{Workspace: config.Workspace{Name: "test-city"}},
		cs:       &controllerState{cityName: "test-city", cityBeadStore: store, eventProv: events.NewFake()},
		stderr:   io.Discard,
	}
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(context.Background(), cr.cityPath, h.backoff))
	cr.readyDemandSnapshotFingerprint(nil) // reads, and fails
	h.clk.Advance(time.Second)
	second := cr.readyDemandSnapshotFingerprint(nil)
	h.clk.Advance(time.Second)
	third := cr.readyDemandSnapshotFingerprint(nil)
	if _, ready := backing.reads(); ready != 1 {
		t.Fatalf("three fingerprints read the store live %d time(s), want 1", ready)
	}
	if second != third {
		t.Fatalf("the fingerprint changed inside the backoff window (%q -> %q); a stable skip must hold it", second, third)
	}
}

// Kills: the controller's demand pass not reading through its city's
// published backoff, and a process that runs no controller gaining one. Two
// consecutive demand builds over a work store whose live reads fail read it
// live in the first build only while the city's backoff is published, and in
// both builds when none is.
func TestDemandBuildReadsThroughItsCitysBackoff(t *testing.T) {
	cfg := &config.City{
		Workspace: config.Workspace{Name: "gc"},
		Agents:    []config.Agent{{Name: "dog", StartCommand: "true", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}},
	}
	for _, published := range []bool{true, false} {
		t.Run(fmt.Sprintf("published=%t", published), func(t *testing.T) {
			cityPath := t.TempDir()
			store, backing := newLiveDemandStore(t, beads.Bead{Title: "routed", Type: "task", Status: "open", Metadata: map[string]string{"gc.routed_to": "dog"}})
			backing.fail(errLiveDemandDown, errLiveDemandDown)
			if published {
				t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, newBackoffHarness().backoff))
			}
			build := func() (open, ready int) {
				buildDesiredStateWithSessionBeads("gc", cityPath, time.Now().UTC(), cfg, runtime.NewFake(), store, nil, nil, nil, io.Discard)
				return backing.reads()
			}
			open1, ready1 := build()
			if open1 == 0 || ready1 == 0 {
				t.Fatalf("the first build read the store live %d (open) and %d (ready) time(s), want both read", open1, ready1)
			}
			open2, ready2 := build()
			switch {
			case published && (open2 != open1 || ready2 != ready1):
				t.Fatalf("with the backoff published the second build read the store live again: open %d -> %d, ready %d -> %d", open1, open2, ready1, ready2)
			case !published && (open2 != 2*open1 || ready2 != 2*ready1):
				t.Fatalf("with no controller the second build read open %d -> %d, ready %d -> %d, want every read again, as today", open1, open2, ready1, ready2)
			}
		})
	}
}

// Kills: a backoff registry that outlives its controller or loses its
// successor. The demand passes find a city's backoff by its path while its
// controller runs, a process with no controller finds none, and a stale
// unregistration never unpublishes the backoff that replaced it.
func TestDemandLiveBackoffRegistryFollowsTheController(t *testing.T) {
	cityPath := t.TempDir()
	if demandLiveBackoffFor(cityPath) != nil {
		t.Fatal("a backoff was registered before any controller ran")
	}
	first := &demandLiveBackoff{}
	unregisterFirst := registerDemandLiveBackoff(context.Background(), cityPath, first)
	if demandLiveBackoffFor(cityPath+"/") != first {
		t.Fatal("the registered backoff is not found by its city path")
	}
	second := &demandLiveBackoff{}
	unregisterSecond := registerDemandLiveBackoff(context.Background(), cityPath, second)
	unregisterFirst()
	if demandLiveBackoffFor(cityPath) != second {
		t.Fatal("a stale unregistration removed the backoff that replaced it")
	}
	unregisterSecond()
	if demandLiveBackoffFor(cityPath) != nil {
		t.Fatal("the backoff outlived its unregistration")
	}
}

// Kills: a controller that never publishes its backoff. Starting the tick's
// delta lanes, which every controller run does before its first demand pass,
// publishes one for the runtime's city.
func TestTickDeltaLanesPublishTheDemandLiveBackoff(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cr, _ := detachedOrphanRuntime(t)
	cr.cityPath = t.TempDir()
	if demandLiveBackoffFor(cr.cityPath) != nil {
		t.Fatal("a backoff was published before the runtime started its lanes")
	}
	cr.startTickDeltaLanes(ctx, nil)
	if demandLiveBackoffFor(cr.cityPath) == nil {
		t.Fatal("starting the delta lanes published no demand live-read backoff for the city")
	}
}
