package main

import (
	"bytes"
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/orders"
)

// mixedRotationOrders is the #8740 ring shape under a budget of 2: an
// always-due head of two 30s-interval orders in front of a 10m-interval tail.
// A pinned-cursor pass spends the whole budget on the head and leaves the tail
// in the unreached remainder; a 15s-quiet pass leaves every order resting.
func mixedRotationOrders() []orders.Order {
	aa := make([]orders.Order, 0, 5)
	for _, fast := range []string{"fast-0", "fast-1"} {
		aa = append(aa, orders.Order{Name: fast, Trigger: "cooldown", Interval: "30s", Exec: "true"})
	}
	for _, slow := range []string{"slow-2", "slow-3", "slow-4"} {
		aa = append(aa, orders.Order{Name: slow, Trigger: "cooldown", Interval: "10m", Exec: "true"})
	}
	return aa
}

// fakeClockBeadStore keeps every bead it creates on the dispatch clock, so
// cooldown due-ness — which reads tracking beads' CreatedAt — follows the
// test's fake time instead of the real wall clock. The store itself stamps
// CreatedAt from its own clock on Create and overwrites any caller-supplied
// value, so the wrapper records the fake time per bead at Create and rewrites
// it on every read (the same manipulation gateBlockingStore.setCreatedAt
// performs, applied automatically).
type fakeClockBeadStore struct {
	beads.Store
	mu     sync.Mutex
	now    time.Time
	stamps map[string]time.Time
}

func newFakeClockBeadStore() *fakeClockBeadStore {
	return &fakeClockBeadStore{Store: beads.NewMemStore(), now: time.Now(), stamps: map[string]time.Time{}}
}

func (s *fakeClockBeadStore) setNow(at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.now = at
}

func (s *fakeClockBeadStore) stamp(b *beads.Bead) {
	if at, ok := s.stamps[b.ID]; ok {
		b.CreatedAt = at
		b.UpdatedAt = at
	}
}

func (s *fakeClockBeadStore) Create(b beads.Bead) (beads.Bead, error) {
	created, err := s.Store.Create(b)
	if err != nil {
		return created, err
	}
	s.mu.Lock()
	s.stamps[created.ID] = s.now
	s.mu.Unlock()
	return created, nil
}

func (s *fakeClockBeadStore) Get(id string) (beads.Bead, error) {
	b, err := s.Store.Get(id)
	if err != nil {
		return b, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stamp(&b)
	return b, nil
}

func (s *fakeClockBeadStore) List(q beads.ListQuery) ([]beads.Bead, error) {
	out, err := s.Store.List(q)
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range out {
		s.stamp(&out[i])
	}
	return out, nil
}

// exclusionStreaks snapshots the live budget-exclusion streak counts, so a
// test can assert which orders the detector currently holds and how long
// their runs are.
func exclusionStreaks(m *memoryOrderDispatcher) map[string]int {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	out := make(map[string]int, len(m.budgetExclusions))
	for name, state := range m.budgetExclusions {
		out[name] = state.consecutive
	}
	return out
}

// TestOrderRotationStarvationExclusions pins what the budget-exclusion
// detector counts as an exclusion and what ends one. The streak an order
// grows is about REACH, not due-ness: a pass that spends its budget before an
// order's ring position excludes it whether or not the order was due, a pass
// that reaches an order — by firing it, or by running to its end with budget
// left — ends its streak, condition candidates never count (their checks are
// evaluated by the prefetch, not rationed by the budget), and a tick whose
// context is done observes nothing in either direction.
func TestOrderRotationStarvationExclusions(t *testing.T) {
	start := time.Date(2030, 12, 7, 11, 0, 0, 0, time.UTC)

	t.Run("a pass that exhausts no budget ends every streak", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		m := suppressedOrderDispatcherFor(t, mixedRotationOrders(), store, rec)
		m.maxDispatchesPerTick = 2
		cityPath := t.TempDir()
		pass := func(at time.Duration) {
			t.Helper()
			store.setNow(start.Add(at))
			m.dispatch(context.Background(), cityPath, start.Add(at))
			m.drain(context.Background())
		}

		// Three exhausting passes build live streaks: P1 spends the budget on
		// the never-run head, P2 on the never-run tail's first two orders, P3
		// on slow-4 plus the due head again. After P3 the streaks are
		// {fast-1: 2, slow-2: 1, slow-3: 1} — well under the threshold
		// 2 × ceil(5/2) = 6, so nothing has fired yet.
		pass(0)
		pass(15 * time.Second)
		pass(31 * time.Second)
		if got := exclusionStreaks(m); len(got) == 0 {
			t.Fatal("fixture setup: expected live streaks after three exhausting passes")
		}

		// P4 (+46s): only fast-1 is due (46s since its P1 run; every other
		// order ran 15-31s ago), so the fire loop runs to its end with one
		// fire and the budget unspent. A completed pass excludes nobody, so
		// every streak ends here.
		pass(46 * time.Second)
		if got := exclusionStreaks(m); len(got) != 0 {
			t.Fatalf("streaks after a pass that exhausted no budget = %v, want none: a completed pass must end every streak", got)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events during the build-up = %d, want 0 (sanity: nothing crossed the threshold)", got)
		}

		// The detector still works after a clear: six pinned-cursor passes
		// re-exclude the resting tail positionally (the slow orders are not
		// due, but the budget never reaches their ring positions), and the
		// sixth pass crosses 2 × 3 = 6.
		for i := 0; i < 6; i++ {
			m.nextDispatchStart = 0
			pass(time.Duration(77+31*i) * time.Second)
			wantEvents := 0
			if i == 5 {
				wantEvents = 3
			}
			if got := len(rec.starvedEvents()); got != wantEvents {
				t.Fatalf("order.starved events after pinned pass %d = %d, want %d", i+1, got, wantEvents)
			}
		}
	})

	t.Run("an exhausted pass clears the orders it reached", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		m := suppressedOrderDispatcherFor(t, mixedRotationOrders(), store, rec)
		m.maxDispatchesPerTick = 2
		cityPath := t.TempDir()
		pass := func(at time.Duration) {
			t.Helper()
			store.setNow(start.Add(at))
			m.dispatch(context.Background(), cityPath, start.Add(at))
			m.drain(context.Background())
		}

		// Two pinned passes exclude the never-run tail twice.
		for _, at := range []time.Duration{0, 31 * time.Second} {
			m.nextDispatchStart = 0
			pass(at)
		}
		// An unpinned pass resumes at the tail: slow-2 and slow-3 fire within
		// the budget, so they were reached; only slow-4 and the resting head
		// ride the unreached remainder.
		pass(46 * time.Second)

		got := exclusionStreaks(m)
		want := map[string]int{"slow-4": 3, "fast-0": 1, "fast-1": 1}
		if len(got) != len(want) {
			t.Fatalf("streaks = %v, want exactly %v", got, want)
		}
		for name, n := range want {
			if got[name] != n {
				t.Fatalf("streak for %s = %d, want %d (full map %v)", name, got[name], n, got)
			}
		}
	})

	t.Run("condition candidates never enter the detector", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		unreached := starvedTailCandidates(m)
		for _, name := range []string{"cond-a", "cond-b"} {
			unreached = append(unreached, &orderDispatchCandidate{
				scoped: name,
				order:  orders.Order{Name: name, Trigger: "condition", Check: "exit 0", Exec: "true"},
			})
		}
		m.noteBudgetExhausted(context.Background(), unreached, start)

		got := exclusionStreaks(m)
		for _, name := range []string{"cond-a", "cond-b"} {
			if _, ok := got[name]; ok {
				t.Fatalf("condition order %s grew a budget-exclusion streak (%v): its check is evaluated by the prefetch, never rationed by the budget", name, got)
			}
		}
		for _, name := range []string{"rot-02", "rot-03", "rot-04"} {
			if got[name] != 1 {
				t.Fatalf("cooldown order %s streak = %d, want 1 (full map %v)", name, got[name], got)
			}
		}
	})

	t.Run("a canceled tick advances and clears nothing", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		unreached := starvedTailCandidates(m)

		// Far past the threshold, yet nothing: an aborted tick is not a
		// completed pass, so its exclusions are not evidence of starvation.
		for i := 0; i < 8; i++ {
			m.noteBudgetExhausted(ctx, unreached, start.Add(time.Duration(i)*time.Second))
		}
		if got := exclusionStreaks(m); len(got) != 0 {
			t.Fatalf("streaks after canceled ticks = %v, want none", got)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events after canceled ticks = %d, want 0", got)
		}

		// Nor does an aborted tick clear: a live streak survives a canceled
		// end-of-pass observation untouched.
		m.noteBudgetExhausted(context.Background(), unreached, start)
		m.noteBudgetExhausted(context.Background(), unreached, start.Add(time.Second))
		if got := exclusionStreaks(m); len(got) != 3 {
			t.Fatalf("fixture setup: want 3 live streaks, got %v", got)
		}
		m.noteBudgetExhausted(ctx, nil, start.Add(2*time.Second))
		if got := exclusionStreaks(m); len(got) != 3 {
			t.Fatalf("a canceled end-of-pass observation cleared streaks: %v", got)
		}
	})

	t.Run("an unlimited dispatcher keeps no streaks", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		m.maxDispatchesPerTick = 0

		m.noteBudgetExhausted(context.Background(), starvedTailCandidates(m), start)

		if got := exclusionStreaks(m); len(got) != 0 {
			t.Fatalf("an unlimited dispatcher grew streaks: %v", got)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events from an unlimited dispatcher = %d, want 0", got)
		}
	})
}
