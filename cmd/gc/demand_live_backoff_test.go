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
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/runtime"
)

// backoffTestPatrol is the patrol interval the backoff tests' passes run at.
const backoffTestPatrol = 15 * time.Second

// backoffTestReadBudget is how long a slow failing read runs in these tests:
// the native read budget a hosted store's failed read spends.
const backoffTestReadBudget = 90 * time.Second

// errLiveDemandDown is the hard failure of a live demand read in these tests:
// a store that spent its read budget and answered nothing. Its text is unique
// so a test can find its log lines among any other test's.
var errLiveDemandDown = errors.New("demand backoff test: the store spent its read budget")

// partialLiveDemand is a live read that answered with some rows: one tier, or
// some rows, did not decode.
func partialLiveDemand() error {
	return &beads.PartialResultError{Op: "demand backoff test", Err: errors.New("one tier did not answer")}
}

// backoffTestClock is a fake clock the backoff and a slow test read share.
// Reads run on the collectors' goroutines, so it locks.
type backoffTestClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *backoffTestClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *backoffTestClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *backoffTestClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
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
	// closed: a read slower than the pass that started it, in real time.
	hold chan struct{}
	// clk and took, when set, make each live read take took on clk: a read
	// that runs out a read budget, in the backoff's time.
	clk  *backoffTestClock
	took time.Duration
}

func (b *liveDemandBacking) List(q beads.ListQuery) ([]beads.Bead, error) {
	rows, err := b.Store.List(q)
	if !q.Live || q.Status != "open" || !q.AllowScan {
		return rows, err
	}
	b.mu.Lock()
	b.openReads++
	fail := b.openErr
	b.mu.Unlock()
	b.run()
	return liveDemandAnswer(rows, err, fail)
}

func (b *liveDemandBacking) Ready(q ...beads.ReadyQuery) ([]beads.Bead, error) {
	rows, err := b.Store.Ready(q...)
	b.mu.Lock()
	b.readyReads++
	fail := b.readyErr
	b.mu.Unlock()
	b.run()
	return liveDemandAnswer(rows, err, fail)
}

// run is a live read's run time: it waits out hold, then takes took on clk.
func (b *liveDemandBacking) run() {
	b.mu.Lock()
	hold, clk, took := b.hold, b.clk, b.took
	b.mu.Unlock()
	if hold != nil {
		<-hold
	}
	if clk != nil {
		clk.Advance(took)
	}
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

// slow makes every later live read take took on clk.
func (b *liveDemandBacking) slow(clk *backoffTestClock, took time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.clk, b.took = clk, took
}

// holdReads makes every later live read wait until the returned channel is
// closed.
func (b *liveDemandBacking) holdReads() chan struct{} {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.hold = make(chan struct{})
	return b.hold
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
	clk     *backoffTestClock
	start   time.Time
	backoff *demandLiveBackoff
	mu      sync.Mutex
	logged  []string
}

func newBackoffHarness() *backoffHarness {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	h := &backoffHarness{clk: &backoffTestClock{t: t0}, start: t0}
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

// at moves the harness clock to after past its start.
func (h *backoffHarness) at(after time.Duration) time.Time {
	h.clk.Set(h.start.Add(after))
	return h.clk.Now()
}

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

// wantReads fails t unless the store has seen open live open Lists and ready
// live Readies.
func wantReads(t *testing.T, backing *liveDemandBacking, when string, open, ready int) {
	t.Helper()
	if gotOpen, gotReady := backing.reads(); gotOpen != open || gotReady != ready {
		t.Fatalf("%s: the store saw %d live open List(s) and %d live Ready(s), want %d and %d", when, gotOpen, gotReady, open, ready)
	}
}

// Kills: a failed live demand read that every pass repeats (no backoff), a
// backoff that never ends, and a hold that reaches a read that has not failed.
// The Ready read fails: every pass inside the window, one patrol, including
// the tick queued right behind the failed pass, skips it and is partial, as
// the failed pass was, while the open List, which answers, is read on every
// pass; the pass at the window's end reads Ready again, and a second
// consecutive failure doubles the window. The skip is logged once per window,
// however many passes skip.
func TestDemandLiveBackoffHoldsAFailedReadUntilItsWindowEnds(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	sessions := assigneeSessions(t, store, "worker-a")
	backing.fail(nil, errLiveDemandDown)
	h := newBackoffHarness()
	step := func(after time.Duration, wantOpen, wantReady int) {
		t.Helper()
		h.at(after)
		if _, partial := h.pass(store, sessions); !partial {
			t.Fatalf("pass at +%s is not partial; a failed or skipped live read leaves the pass partial", after)
		}
		wantReads(t, backing, fmt.Sprintf("after the pass at +%s", after), wantOpen, wantReady)
	}
	step(0, 1, 1)           // Ready fails: it is held for one patrol
	step(time.Second, 2, 1) // the tick queued behind the failed pass
	step(7*time.Second, 3, 1)
	step(14*time.Second, 4, 1)
	if got := h.logs(); len(got) != 1 {
		t.Fatalf("the first window logged %d line(s), want 1:\n%s", len(got), strings.Join(got, "\n"))
	}
	step(15*time.Second, 5, 2) // the window ended; Ready fails again, now for two patrols
	step(44*time.Second, 6, 2)
	step(45*time.Second, 7, 3)
	if got := h.logs(); len(got) != 2 {
		t.Fatalf("two windows logged %d line(s), want 2:\n%s", len(got), strings.Join(got, "\n"))
	}
	for _, line := range h.logs() {
		if !strings.Contains(line, errLiveDemandDown.Error()) {
			t.Errorf("skip line %q does not name the failure it backs off from", line)
		}
	}
}

// Kills: a window that a read slower than the patrol outlives (the incident:
// each read fails only after spending its 90 s budget), and a window timed
// from the read's start. Both reads fail after 90 s each, and each is held for
// twice its run time from its end; while both are failing, each waits for the
// longer window. So the tick queued behind the pass and a pass 110 s after the
// last failure skip both; the pass 180 s after it reads again, its failure
// holding the other failing read too; and that other read, held since, is
// probed again once its own window ended more than 5 minutes ago.
func TestDemandLiveBackoffCoversAReadSlowerThanThePatrol(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	sessions := assigneeSessions(t, store, "worker-a")
	h := newBackoffHarness()
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	backing.slow(h.clk, backoffTestReadBudget)
	step := func(after time.Duration, wantOpen, wantReady int) {
		t.Helper()
		h.at(after)
		if _, partial := h.pass(store, sessions); !partial {
			t.Fatalf("pass at +%s is not partial", after)
		}
		wantReads(t, backing, fmt.Sprintf("after the pass at +%s", after), wantOpen, wantReady)
	}
	step(0, 1, 1)               // the open List fails at +90s, held to +270s; Ready at +180s, held to +360s
	step(181*time.Second, 1, 1) // the tick queued while they ran
	step(290*time.Second, 1, 1) // 110 s after Ready's failure: the open List waits for Ready's window
	step(359*time.Second, 1, 1)
	step(360*time.Second, 2, 1) // the open List fails again at +450s, held to +750s, and holds Ready
	step(659*time.Second, 2, 1)
	step(661*time.Second, 2, 2) // Ready's own window ended at +360s, over 5 minutes ago: probed, while the open List stays held
	if got := h.logs(); len(got) != 2 {
		t.Fatalf("logged %d skip line(s), want one per window that skipped (2):\n%s", len(got), strings.Join(got, "\n"))
	}
}

// Kills: a backoff that a success does not clear, and one that is never
// retried. After its window a failed read is retried; a success ends the hold,
// so the next pass reads both live again; and a later failure starts over at
// one patrol rather than continuing the doubling.
func TestDemandLiveBackoffRetriesAfterItsWindowAndASuccessClearsIt(t *testing.T) {
	store, backing := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	sessions := assigneeSessions(t, store, "worker-a")
	h := newBackoffHarness()
	step := func(after time.Duration, wantPartial bool, wantOpen, wantReady int) {
		t.Helper()
		h.at(after)
		if _, partial := h.pass(store, sessions); partial != wantPartial {
			t.Fatalf("pass at +%s partial=%t, want %t", after, partial, wantPartial)
		}
		wantReads(t, backing, fmt.Sprintf("after the pass at +%s", after), wantOpen, wantReady)
	}
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	step(0, true, 1, 1) // both fail
	step(14*time.Second, true, 1, 1)
	backing.fail(nil, nil)            // the store recovers inside the window
	step(15*time.Second, false, 2, 2) // retried, and both answer
	step(16*time.Second, false, 3, 3) // the next pass reads both live again
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	step(17*time.Second, true, 4, 4) // both fail again
	step(31*time.Second, true, 4, 4)
	step(32*time.Second, true, 5, 4) // one patrol, not two: the success reset the count; its failure holds failing Ready
	step(61*time.Second, true, 5, 4) // the second consecutive failure doubled it
	step(62*time.Second, true, 6, 4)
}

// Kills: a partial result taken for a failure, and a store's hold reaching
// another store. A store whose open List answers partially (it carries rows)
// is read live on every pass, its rows serving each one; a store beside it
// whose reads fail outright is held after its first.
func TestDemandLiveBackoffDoesNotHoldAStoreForAPartialResult(t *testing.T) {
	partialStore, partialBacking := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	partialSessions := assigneeSessions(t, partialStore, "worker-a")
	partialBacking.fail(partialLiveDemand(), nil)
	failing, failingBacking := newLiveDemandStore(t, assignedWorkflowRoot("gc-root", "worker-1"))
	failingSessions := assigneeSessions(t, failing, "worker-a")
	failingBacking.fail(errLiveDemandDown, errLiveDemandDown)
	h := newBackoffHarness()
	for i := 1; i <= 4; i++ {
		work, partial := h.pass(partialStore, partialSessions)
		if !partial {
			t.Fatalf("pass %d over the partially answering store is not partial", i)
		}
		if !slices.Contains(ids(work), "gc-root") {
			t.Fatalf("pass %d captured %v, want the partial open List's assigned root gc-root", i, ids(work))
		}
		h.pass(failing, failingSessions)
		wantReads(t, partialBacking, fmt.Sprintf("pass %d, partially answering store", i), i, i)
		wantReads(t, failingBacking, fmt.Sprintf("pass %d, failing store", i), 1, 1)
		h.clk.Advance(time.Second)
	}
}

// Kills: a backoff that changes a pass when the reads succeed, and a failing
// store's hold reaching a healthy one. A healthy store beside a failing one is
// read live on every pass, and every pass over it returns exactly what the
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
		wantReads(t, healthyBacking, fmt.Sprintf("pass %d, healthy store", i), i, i)
		wantReads(t, failingBacking, fmt.Sprintf("pass %d, failing store", i), 1, 1)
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
	wantReads(t, backing, "after the pass inside the window", 0, 1)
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
	wantReads(t, backing, "after the window's passes", 4, 1)
}

// Kills: backoff numbers other than the documented ones. The first window is
// one patrol, or twice the failed read's run time when that is longer, up to
// 5 minutes; it is never under the 2 s floor; each consecutive failure doubles
// it up to 5 minutes; and a first window longer than that is the window.
func TestDemandLiveBackoffWindow(t *testing.T) {
	for _, tc := range []struct {
		patrol, elapsed, want time.Duration
	}{
		{15 * time.Second, 0, 15 * time.Second},
		{15 * time.Second, 5 * time.Second, 15 * time.Second},
		{15 * time.Second, 90 * time.Second, 3 * time.Minute},
		{15 * time.Second, 4 * time.Minute, 5 * time.Minute},
		{10 * time.Minute, 90 * time.Second, 10 * time.Minute},
	} {
		if got := demandLiveBackoffBase(tc.patrol, tc.elapsed); got != tc.want {
			t.Errorf("patrol %s, read ran %s: first window %s, want %s", tc.patrol, tc.elapsed, got, tc.want)
		}
	}
	for _, tc := range []struct {
		base time.Duration
		want []time.Duration // by consecutive failure, from the first
		cap  time.Duration
	}{
		{15 * time.Second, []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute, 5 * time.Minute}, 5 * time.Minute},
		{3 * time.Minute, []time.Duration{3 * time.Minute, 5 * time.Minute}, 5 * time.Minute},
		{500 * time.Millisecond, []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second}, 5 * time.Minute},
		{0, []time.Duration{2 * time.Second, 4 * time.Second}, 5 * time.Minute},
		{10 * time.Minute, []time.Duration{10 * time.Minute, 10 * time.Minute}, 10 * time.Minute},
	} {
		for i, want := range tc.want {
			if got := demandLiveBackoffWindow(tc.base, i+1); got != want {
				t.Errorf("first window %s, failure %d: window %s, want %s", tc.base, i+1, got, want)
			}
		}
		if got := demandLiveBackoffWindow(tc.base, 1000); got != tc.cap {
			t.Errorf("first window %s, failure 1000: window %s, want the cap %s", tc.base, got, tc.cap)
		}
	}
}

// Kills: a backoff that keeps a read's failures forever. A read whose window
// ended more than 5 minutes before its next failure is treated as a new
// failure, one patrol long; within that time a second failure doubles.
func TestDemandLiveBackoffForgetsAWindowLongOver(t *testing.T) {
	h := newBackoffHarness()
	fail := func() ([]beads.Bead, error) { return nil, errLiveDemandDown }
	reads := 0
	counted := func() ([]beads.Bead, error) { reads++; return fail() }
	read := func(after time.Duration) {
		h.at(after)
		_, _ = h.backoff.read("store-a", demandLiveReadReady, backoffTestPatrol, counted)
	}
	read(0) // held to +15s
	read(15 * time.Second)
	if reads != 2 {
		t.Fatalf("reads = %d, want 2", reads)
	}
	read(44 * time.Second) // the second consecutive failure holds to +45s
	if reads != 2 {
		t.Fatalf("a read inside the doubled window ran (reads = %d)", reads)
	}
	read(45*time.Second + demandLiveBackoffMax + time.Second) // long after that window: a new failure
	read(45*time.Second + demandLiveBackoffMax + time.Second + backoffTestPatrol)
	if reads != 4 {
		t.Fatalf("reads = %d, want 4: a failure after a window long over holds for one patrol, not a doubled window", reads)
	}
}

// Kills: the v2 external-reads lane re-reading a failed leg on every pass.
// With the city's backoff published, both reads fail once, and the lane pass
// after them skips both; the recording carries the skips as the leg's failed
// reads, which the v2 pass serves as it serves a failure.
func TestExternalReadsLaneBacksOffAFailedLeg(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil // the repairs step reads on its own; this test is about the sources

	passAndJoin(ctx, at(awaitEveryRead(lane), h.clk.Now()))
	leg, ok := recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errLiveDemandDown) || !errors.Is(leg.ReadyAllErr, errLiveDemandDown) {
		t.Fatalf("first pass recorded %+v (ok=%t), want both reads failed", leg, ok)
	}
	h.clk.Advance(time.Second)
	passAndJoin(ctx, at(lane, h.clk.Now()))
	wantReads(t, backing, "after two lane passes", 1, 1)
	leg, ok = recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errDemandLiveReadBackedOff) || !errors.Is(leg.ReadyAllErr, errDemandLiveReadBackedOff) {
		t.Fatalf("second pass recorded %+v (ok=%t), want both reads skipped by the backoff", leg, ok)
	}
	if _, err := newV2DemandReads(h.clk.Now(), lane.recording()).ReadyAll(store); !errors.Is(err, errDemandLiveReadBackedOff) || beads.IsPartialResult(err) {
		t.Fatalf("v2 serves the leg's Ready with err %v, want the skip as a hard failure", err)
	}
}

// Kills: a failed or skipped lane read that drops a leg's last good rows while
// they are fresh, and one that serves them past their freshness. The leg read
// well, then failed: the pass keeps serving the good rows as complete while
// the leg counts as failing for the steps, whole and in its open List (the
// demand repairs step's gate), and the backoff skips the reads after the
// failure; once the good rows are three patrols old, the failure replaces
// them and the leg is partial, as a stale recording is.
func TestExternalReadsLaneServesALegsLastGoodRowsAfterAFailure(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	awaitEveryRead(lane)
	passAt := func(after time.Duration, wantOpen, wantReady int) (rows []beads.Bead, err error) {
		t.Helper()
		now := h.at(after)
		passAndJoin(ctx, at(lane, now))
		wantReads(t, backing, fmt.Sprintf("after the pass at +%s", after), wantOpen, wantReady)
		return newV2DemandReads(now, lane.recording()).ReadyAll(store)
	}
	if rows, err := passAt(0, 1, 1); err != nil || !slices.Equal(ids(rows), []string{"gc-r1"}) {
		t.Fatalf("good pass served %v, %v; want gc-r1", ids(rows), err)
	}
	backing.fail(errLiveDemandDown, errLiveDemandDown)
	for _, tc := range []struct {
		after             time.Duration
		wantOpen, wantRdy int
	}{
		{10 * time.Second, 2, 2}, // both fail: the good rows (10s old) stay
		{20 * time.Second, 2, 2}, // inside the window: skipped
		{26 * time.Second, 3, 2}, // window over: the open List fails again and holds failing Ready
		{44 * time.Second, 3, 2}, // skipped; the good rows are 44s old
	} {
		rows, err := passAt(tc.after, tc.wantOpen, tc.wantRdy)
		if err != nil || !slices.Equal(ids(rows), []string{"gc-r1"}) {
			t.Fatalf("pass at +%s served %v, %v; want the last good gc-r1, complete", tc.after, ids(rows), err)
		}
		if !lane.recording().failing(sourceDemand) || !lane.recording().failing(sourceDemandOpen) {
			t.Fatalf("pass at +%s: the leg does not count as failing, whole and in its open List; the steps would read it", tc.after)
		}
	}
	rows, err := passAt(46*time.Second, 3, 2) // the good rows are past three patrols
	if !errors.Is(err, errDemandLiveReadBackedOff) || len(rows) != 0 {
		t.Fatalf("pass at +46s served %v, %v; want no rows and the backed-off read: the good rows went stale", ids(rows), err)
	}
}

// Kills: a partial lane read that the kept good rows outlive. A partial read
// answered: it replaces the leg's last good result, rows and error, as a good
// read would.
func TestExternalReadsLanePartialReadReplacesTheKeptGoodRows(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	passAndJoin(ctx, at(awaitEveryRead(lane), h.at(0)))
	late, err := store.Create(routedDemandBead(""))
	if err != nil {
		t.Fatalf("write a routed row after the good read: %v", err)
	}
	backing.fail(partialLiveDemand(), nil)
	now := h.at(10 * time.Second)
	passAndJoin(ctx, at(lane, now))
	rows, err := newV2DemandReads(now, lane.recording()).RawOpen(store)
	if !beads.IsPartialResult(err) || !slices.Contains(ids(rows), late.ID) {
		t.Fatalf("after a partial read the pass serves %v, %v; want the partial read's rows (with %s) and its partial error, not the earlier good rows", ids(rows), err, late.ID)
	}
}

// Kills: keeping a last result that the pass did not serve as complete. Only
// a result whose every read answered whole, its cross-store gate included,
// stands in for a failed read; one whose gate failed does not.
func TestKeepLastGoodKeepsOnlyAWholeResult(t *testing.T) {
	store := beads.NewMemStore()
	lane, _ := newTestBackstopLane(externalReadsEnv{Cfg: demandReadsTestConfig(), CityStore: store})
	key := keyOf(sourceDemand, store)
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rows := []beads.Bead{routedDemandBead("gc-r1")}
	failed := sourceResult{StartedAt: t0.Add(4 * time.Second), EndedAt: t0.Add(5 * time.Second), sourcePayload: sourcePayload{Leg: legRecording{RawOpenErr: errLiveDemandDown}}}
	for _, tc := range []struct {
		name     string
		gateErr  error
		wantKept bool
	}{
		{"whole", nil, true},
		{"gate failed", &beads.PartialResultError{Op: "gate", Err: errCrossStoreGateDeadline}, false},
	} {
		lane.mu.Lock()
		lane.results[key] = sourceResult{EndedAt: t0, sourcePayload: sourcePayload{Leg: legRecording{RawOpen: rows, ReadyAll: rows, ReadyGated: true, ReadyGateErr: tc.gateErr}}}
		got := lane.keepLastGood(key, failed, 45*time.Second)
		lane.mu.Unlock()
		if kept := got.EndedAt.Equal(t0); kept != tc.wantKept {
			t.Errorf("%s last result: kept=%t, want %t", tc.name, kept, tc.wantKept)
		}
		if tc.wantKept && !errors.Is(got.FailedRead, errLiveDemandDown) {
			t.Errorf("%s last result kept without the failed read marked: %+v", tc.name, got)
		}
	}
}

// Kills: a lane read that fails after its pass published and wakes the lane
// into reading the failing store again at once, under the incident's timing.
// The held source read runs out its 90 s budget twice, the open List and then
// Ready, and ends late; the pass it wakes, a pass 110 s after Ready's failure
// and one just inside twice its run time all skip the leg; the pass 180 s after
// it reads the open List again, whose failure holds failing Ready.
func TestExternalReadsLateFailedReadDoesNotReadTheStoreAgainAtOnce(t *testing.T) {
	ctx := context.Background()
	cityPath := t.TempDir()
	h := newBackoffHarness()
	t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
	store, backing := newLiveDemandStore(t, routedDemandBead("gc-r1"))
	lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: demandReadsTestConfig(), CityStore: store})
	lane.steps = nil
	lane.sourceDeadline = time.Millisecond // the first pass publishes without the held read

	backing.fail(errLiveDemandDown, errLiveDemandDown)
	backing.slow(h.clk, backoffTestReadBudget)
	release := backing.holdReads()
	at(lane, h.clk.Now()).pass(ctx)
	if _, ok := recordedLeg(lane.recording(), store); ok {
		t.Fatal("the first pass recorded the leg; its read should still be held")
	}
	close(release) // the held reads fail now, 90 s each, after their pass published
	if err := lane.join(ctx); err != nil {
		t.Fatalf("join: %v", err)
	}
	if !lane.wantReads.Load() {
		t.Fatal("the late read did not wake the lane; the scenario needs the woken pass")
	}
	awaitEveryRead(lane) // only the first pass publishes without its read
	pass := func(after time.Duration, wantOpen, wantReady int) {
		t.Helper()
		passAndJoin(ctx, at(lane, h.at(after)))
		wantReads(t, backing, fmt.Sprintf("after the lane pass at +%s", after), wantOpen, wantReady)
	}
	pass(182*time.Second, 1, 1) // the pass the late read woke
	leg, ok := recordedLeg(lane.recording(), store)
	if !ok || !errors.Is(leg.RawOpenErr, errDemandLiveReadBackedOff) || !errors.Is(leg.ReadyAllErr, errDemandLiveReadBackedOff) {
		t.Fatalf("the woken pass recorded %+v (ok=%t), want both reads skipped by the backoff", leg, ok)
	}
	pass(290*time.Second, 1, 1)
	pass(359*time.Second, 1, 1)
	pass(360*time.Second, 2, 1)
}

// Kills: the legacy tick's demand fingerprint re-reading a failed store on
// every patrol, and logging each skip. It reads before the demand pass, so a
// tick queued behind a failed one would read again at once. With the city's
// backoff published, a failed fingerprint read is skipped while its window
// lasts, the skip hashes the same way each time, so the fingerprint holds
// across the window, and only the failure itself is logged.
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
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	cr.readyDemandSnapshotFingerprint(nil) // reads, and fails
	h.clk.Advance(time.Second)
	second := cr.readyDemandSnapshotFingerprint(nil)
	h.clk.Advance(time.Second)
	third := cr.readyDemandSnapshotFingerprint(nil)
	wantReads(t, backing, "after three fingerprints", 0, 1)
	if second != third {
		t.Fatalf("the fingerprint changed inside the backoff window (%q -> %q); a stable skip must hold it", second, third)
	}
	if got := strings.Count(buf.String(), "readyDemandSnapshotFingerprint:"); got != 1 {
		t.Fatalf("the fingerprint logged %d read failure(s), want 1 (the failure, not its skips):\n%s", got, buf.String())
	}
}

// Kills: the controller's demand pass not reading through its city's
// published backoff, and a process that runs no controller gaining one. Over a
// work store whose live reads each fail after 90 s, the first demand build
// reads each of them once while the city's backoff is published, every later
// read point skipping them, and the build queued behind it makes none; with
// none published, both builds make every read, as today.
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
			h := newBackoffHarness()
			if published {
				backing.slow(h.clk, backoffTestReadBudget)
				t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, h.backoff))
			}
			build := func() (open, ready int) {
				buildDesiredStateWithSessionBeads("gc", cityPath, time.Now().UTC(), cfg, runtime.NewFake(), store, nil, nil, nil, io.Discard)
				return backing.reads()
			}
			open1, ready1 := build()
			if published {
				if open1 != 1 || ready1 != 1 {
					t.Fatalf("the first build read the store live %d (open) and %d (ready) time(s), want 1 of each: each failure holds its own read at the later read points", open1, ready1)
				}
				h.at(2*backoffTestReadBudget + time.Second) // the build queued while the reads ran
			} else if open1 == 0 || ready1 == 0 {
				t.Fatalf("the first build read the store live %d (open) and %d (ready) time(s), want both read", open1, ready1)
			}
			open2, ready2 := build()
			switch {
			case published && (open2 != open1 || ready2 != ready1):
				t.Fatalf("with the backoff published the queued build read the store live again: open %d -> %d, ready %d -> %d", open1, open2, ready1, ready2)
			case !published && (open2 != 2*open1 || ready2 != 2*ready1):
				t.Fatalf("with no controller the second build read open %d -> %d, ready %d -> %d, want every read again, as today", open1, open2, ready1, ready2)
			}
		})
	}
}

// dogPool is a city with one default-probed pool, dog, and dogRoutedRow one
// ready bead routed to it: one desired dog session while the probe can read.
func dogPool() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "gc"},
		Agents:    []config.Agent{{Name: "dog", StartCommand: "true", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(5)}},
	}
}

func dogRoutedRow() beads.Bead {
	return beads.Bead{Title: "routed", Type: "task", Status: "open", Metadata: map[string]string{"gc.routed_to": "dog"}}
}

// Kills: an open-List failure that holds the store's Ready read, which still
// answers, turning a one-read outage into a two-read one: the pool's demand
// probe goes partial and its creates are blocked. Only the open List fails:
// Ready is read live on every pass while the open List is held, and the pool
// is not partial and keeps its desired session, on the legacy build and on v2.
func TestDemandLiveBackoffOpenOnlyFailureLeavesReadyUnheld(t *testing.T) {
	cfg := dogPool()
	t.Run("legacy", func(t *testing.T) {
		cityPath := t.TempDir()
		h := newBackoffHarness()
		t.Cleanup(registerDemandLiveBackoff(context.Background(), cityPath, h.backoff))
		store, backing := newLiveDemandStore(t, dogRoutedRow())
		backing.fail(errLiveDemandDown, nil)
		control, controlBacking := newLiveDemandStore(t, dogRoutedRow())
		controlBacking.fail(errLiveDemandDown, nil)
		controlPath := t.TempDir() // no backoff published: today's reads
		for i := 1; i <= 4; i++ {
			// A complete (here empty) session snapshot, as a controller pass
			// has: with none, the build defers every fresh create.
			got := buildDesiredStateWithSessionBeads("gc", cityPath, time.Now().UTC(), cfg, runtime.NewFake(), store, nil, newSessionBeadSnapshot(nil), nil, io.Discard)
			want := buildDesiredStateWithSessionBeads("gc", controlPath, time.Now().UTC(), cfg, runtime.NewFake(), control, nil, newSessionBeadSnapshot(nil), nil, io.Discard)
			if got.ScaleCheckPartialTemplates["dog"] || got.PoolScaleCheckPartialTemplates["dog"] {
				t.Fatalf("pass %d: pool dog is partial; an open-List outage must not block its creates", i)
			}
			if len(want.State) != 1 || len(got.State) != len(want.State) {
				t.Fatalf("pass %d: %d desired session(s), want today's %d (1)", i, len(got.State), len(want.State))
			}
			open, ready := backing.reads()
			_, wantReady := controlBacking.reads()
			if ready != wantReady || open != 1 {
				t.Fatalf("pass %d: the store saw %d live open List(s) and %d live Ready(s), want 1 (held after its failure) and today's %d", i, open, ready, wantReady)
			}
			h.clk.Advance(time.Second)
		}
	})
	t.Run("v2", func(t *testing.T) {
		ctx := context.Background()
		cityPath := t.TempDir()
		h := newBackoffHarness()
		t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
		store, backing := newLiveDemandStore(t, dogRoutedRow())
		backing.fail(errLiveDemandDown, nil)
		lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: cfg, CityStore: store})
		lane.steps = nil
		awaitEveryRead(lane)
		for i := 1; i <= 4; i++ {
			now := h.clk.Now()
			passAndJoin(ctx, at(lane, now))
			wantReads(t, backing, fmt.Sprintf("after lane pass %d", i), 1, i)
			view, err := gatherDemand(demandGatherEnv{CityName: "gc", CityPath: cityPath, Cfg: cfg, CityStore: store}, newV2DemandReads(now, lane.recording()))
			if err != nil {
				t.Fatalf("pass %d: gatherDemand: %v", i, err)
			}
			if view.Collected.DefaultPartials["dog"] || view.Collected.DefaultCounts["dog"] != 1 {
				t.Fatalf("pass %d: dog partial=%t count=%d, want not partial with its 1 routed row", i, view.Collected.DefaultPartials["dog"], view.Collected.DefaultCounts["dog"])
			}
			h.clk.Advance(time.Second)
		}
	})
}

// Kills: a Ready failure that holds the store's open List, which still
// answers. On legacy with demand snapshots the tick's fingerprint reads Ready
// before every build, so each failing probe would re-arm the hold before any
// open read and the open List would never be read; its rows are the only input
// to cold control-dispatcher starts and assigned-root wakes. Only Ready fails:
// the legacy builds read the open List exactly as often as with no backoff,
// and every v2 lane pass serves the open rows.
func TestDemandLiveBackoffReadyOnlyFailureKeepsReadingTheOpenList(t *testing.T) {
	cfg := dogPool()
	t.Run("legacy", func(t *testing.T) {
		patrols := func(published bool) (open int) {
			store, backing := newLiveDemandStore(t, dogRoutedRow())
			backing.fail(nil, errLiveDemandDown)
			cr := &CityRuntime{
				cityName: "gc",
				cityPath: t.TempDir(),
				cfg:      cfg,
				cs:       &controllerState{cityName: "gc", cityBeadStore: store, eventProv: events.NewFake()},
				stderr:   io.Discard,
			}
			h := newBackoffHarness()
			if published {
				t.Cleanup(registerDemandLiveBackoff(context.Background(), cr.cityPath, h.backoff))
			}
			for i := 0; i < 8; i++ {
				cr.readyDemandSnapshotFingerprint(nil) // a snapshot patrol reads Ready first
				buildDesiredStateWithSessionBeads("gc", cr.cityPath, time.Now().UTC(), cfg, runtime.NewFake(), store, nil, nil, nil, io.Discard)
				h.clk.Advance(backoffTestPatrol)
			}
			open, _ = backing.reads()
			return open
		}
		want, got := patrols(false), patrols(true)
		if want == 0 || got != want {
			t.Fatalf("8 patrols read the open List live %d time(s) with the backoff, want today's %d", got, want)
		}
	})
	t.Run("v2", func(t *testing.T) {
		ctx := context.Background()
		cityPath := t.TempDir()
		h := newBackoffHarness()
		t.Cleanup(registerDemandLiveBackoff(ctx, cityPath, h.backoff))
		store, backing := newLiveDemandStore(t, dogRoutedRow())
		backing.fail(nil, errLiveDemandDown)
		lane, _ := newTestBackstopLane(externalReadsEnv{CityPath: cityPath, Cfg: cfg, CityStore: store})
		lane.steps = nil
		awaitEveryRead(lane)
		for i := 1; i <= 8; i++ {
			now := h.clk.Now()
			passAndJoin(ctx, at(lane, now))
			if open, _ := backing.reads(); open != i {
				t.Fatalf("lane pass %d: %d live open List(s), want one per pass (%d)", i, open, i)
			}
			if rows, err := newV2DemandReads(now, lane.recording()).RawOpen(store); err != nil || len(rows) == 0 {
				t.Fatalf("lane pass %d: the pass got open rows %v, %v; want the open List's rows every pass", i, ids(rows), err)
			}
			h.clk.Advance(backoffTestPatrol)
		}
	})
}

// Kills: a recovered read that a still-failing read holds forever. Both reads
// fail; then the open List recovers while Ready keeps failing, read first in
// every pass as the legacy fingerprint does. The open List still has its own
// entry, so each of Ready's windows holds it, until that entry is forgotten
// demandLiveBackoffMax after its window ended: it is read live again within
// its window plus the max (and one pass), and on every pass after its success.
func TestDemandLiveBackoffRecoveredOpenListIsReadWithinItsWindowPlusTheMax(t *testing.T) {
	h := newBackoffHarness()
	openFails := true
	var openReads []time.Duration
	rows := []beads.Bead{routedDemandBead("gc-r1")}
	open := func() ([]beads.Bead, error) {
		openReads = append(openReads, h.clk.Now().Sub(h.start))
		if openFails {
			return liveDemandAnswer(rows, nil, errLiveDemandDown)
		}
		return rows, nil
	}
	ready := func() ([]beads.Bead, error) { return liveDemandAnswer(rows, nil, errLiveDemandDown) }
	pass := func() {
		_, _ = h.backoff.read("store-a", demandLiveReadReady, backoffTestPatrol, ready)
		_, _ = h.backoff.read("store-a", demandLiveReadOpen, backoffTestPatrol, open)
	}
	pass() // both fail at +0s; the open List's window ends at +15s
	openFails = false
	openWindowEnd := backoffTestPatrol
	bound := openWindowEnd + demandLiveBackoffMax + backoffTestPatrol
	var firstRecovered time.Duration
	for after := backoffTestPatrol; after <= bound+4*backoffTestPatrol; after += backoffTestPatrol {
		h.at(after)
		before := len(openReads)
		pass()
		read := len(openReads) > before
		switch {
		case firstRecovered == 0 && read && after > backoffTestPatrol:
			firstRecovered = after
		case firstRecovered != 0 && !read:
			t.Fatalf("the open List was not read at +%s, after it answered at +%s; a read that answers is never held", after, firstRecovered)
		}
	}
	if firstRecovered == 0 || firstRecovered > bound {
		t.Fatalf("the recovered open List was first read again at +%s (reads at %v), want within its window plus the max, +%s", firstRecovered, openReads, bound)
	}
}

// Kills: a skip that logs its window from the shared entry after releasing the
// lock, racing a concurrent failure that rewrites it (go test -race). Two
// goroutines on one store and read: one skips, logging each window's first
// skip; the other records failures, each starting a window.
func TestDemandLiveBackoffSkipLogsTheWindowCopiedUnderTheLock(t *testing.T) {
	h := newBackoffHarness()
	key := demandLiveBackoffKey{store: "store-a", read: demandLiveReadReady}
	h.backoff.observe(key, backoffTestPatrol, errLiveDemandDown)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			_ = h.backoff.skip(key)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 500; i++ {
			h.backoff.observe(key, backoffTestPatrol, fmt.Errorf("failure %d: %w", i, errLiveDemandDown))
		}
	}()
	wg.Wait()
	if len(h.logs()) == 0 {
		t.Fatal("no skip was logged")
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
