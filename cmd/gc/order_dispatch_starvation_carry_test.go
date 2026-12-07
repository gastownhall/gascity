package main

import (
	"context"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
)

// TestOrderRotationStarvationCarry drives the budget-exclusion detector
// across the dispatcher replacement a reload or rescan performs: an episode
// in flight must RESUME on the rebuilt dispatcher — carried consecutive
// count, streak anchor, and repeat bound — not restart at zero, or the very
// churn #8740 describes would also reset the only signal that notices it.
// Streaks for orders the rebuilt ring no longer carries are pruned, and the
// carried state is a copy the outgoing dispatcher no longer shares.
func TestOrderRotationStarvationCarry(t *testing.T) {
	// 5 orders under budget 2: rotation bound ceil(5/2) = 3, threshold 2×3 = 6.
	start := time.Date(2030, 12, 7, 12, 0, 0, 0, time.UTC)

	// pinnedPass runs one dispatch pass with the rotation pinned at the
	// always-due head, so the budget is spent there and the tail rides the
	// unreached remainder.
	pinnedPass := func(m *memoryOrderDispatcher, store *fakeClockBeadStore, cityPath string, at time.Time) {
		m.nextDispatchStart = 0
		store.setNow(at)
		m.dispatch(context.Background(), cityPath, at)
		m.drain(context.Background())
	}

	t.Run("an active episode resumes after replacement", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		aa := rotationFixtureOrders(5)
		prev := suppressedOrderDispatcherFor(t, aa, store, rec)
		prev.maxDispatchesPerTick = 2
		cityPath := t.TempDir()

		// Five pinned passes exclude the never-run tail five times — one
		// short of the threshold of six, so nothing has fired yet.
		now := start
		for pass := 0; pass < 5; pass++ {
			pinnedPass(prev, store, cityPath, now)
			now = now.Add(31 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events during the build-up = %d, want 0", got)
		}

		// The rebuild: same ring, same store, fresh dispatcher. The carried
		// rotation cursor resumes at the tail, so this one pass fires rot-02
		// and rot-03 and leaves rot-04 unreached — a sixth exclusion only if
		// the streak resumed where it left off.
		next := suppressedOrderDispatcherFor(t, aa, store, rec)
		next.maxDispatchesPerTick = 2
		cr := &CityRuntime{od: prev}
		cr.replaceOrderDispatcher(next)
		store.setNow(now)
		next.dispatch(context.Background(), cityPath, now)
		next.drain(context.Background())

		got := rec.starvedEvents()
		if len(got) != 1 {
			t.Fatalf("order.starved events after the rebuilt pass = %d, want 1: only a resumed streak can cross the threshold in one pass", len(got))
		}
		if got[0].Subject != "rot-04" {
			t.Errorf("event subject = %q, want rot-04", got[0].Subject)
		}
		p := decodeStarvedPayload(t, got[0])
		if p.Consecutive != 6 {
			t.Errorf("payload consecutive = %d, want 6 (five carried exclusions plus this pass)", p.Consecutive)
		}
		if want := start.UTC().Format(time.RFC3339); p.FirstUnreached != want {
			t.Errorf("payload first_unreached = %q, want the pre-rebuild anchor %q", p.FirstUnreached, want)
		}
	})

	t.Run("an alerted episode keeps its repeat bound across replacement", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		aa := rotationFixtureOrders(5)
		prev := suppressedOrderDispatcherFor(t, aa, store, rec)
		prev.maxDispatchesPerTick = 2
		cityPath := t.TempDir()

		// Six pinned passes cross the threshold: one event per excluded tail
		// order, all rate-bounded from here.
		now := start
		for pass := 0; pass < 6; pass++ {
			pinnedPass(prev, store, cityPath, now)
			now = now.Add(31 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events at the threshold = %d, want 3", got)
		}
		alerted := now.Add(-31 * time.Second) // the timestamp of the alerting pass

		next := suppressedOrderDispatcherFor(t, aa, store, rec)
		next.maxDispatchesPerTick = 2
		cr := &CityRuntime{od: prev}
		cr.replaceOrderDispatcher(next)

		// A pinned pass five minutes later re-excludes the whole tail, but
		// the carried lastAlert is five minutes old: no repeats yet.
		pinnedPass(next, store, cityPath, alerted.Add(5*time.Minute))
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events inside the repeat window after a rebuild = %d, want 3: the repeat bound must carry", got)
		}

		// An hour and a bit later the window opens again, and the carried
		// streaks are still past the threshold.
		at := alerted.Add(orderBudgetExclusionRepeat + time.Minute)
		pinnedPass(next, store, cityPath, at)
		got := rec.starvedEvents()
		if len(got) != 6 {
			t.Fatalf("order.starved events once the repeat window opened = %d, want 6 (3 first alerts + 3 repeats)", len(got))
		}
		var repeat events.Event
		for _, cand := range got[3:] {
			if cand.Subject == "rot-04" {
				repeat = cand
			}
		}
		if p := decodeStarvedPayload(t, repeat); p.Consecutive != 8 || p.FirstUnreached != start.UTC().Format(time.RFC3339) {
			t.Errorf("repeat payload = consecutive %d first_unreached %q, want 8 and the pre-rebuild anchor %q",
				p.Consecutive, p.FirstUnreached, start.UTC().Format(time.RFC3339))
		}
	})

	t.Run("streaks for orders the rebuilt ring drops are pruned", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		prev := suppressedOrderDispatcherFor(t, rotationFixtureOrders(5), store, rec)
		prev.maxDispatchesPerTick = 2
		cityPath := t.TempDir()

		now := start
		for pass := 0; pass < 2; pass++ {
			pinnedPass(prev, store, cityPath, now)
			now = now.Add(31 * time.Second)
		}
		if got := exclusionStreaks(prev); len(got) != 3 {
			t.Fatalf("fixture setup: want 3 live streaks, got %v", got)
		}

		// The rebuilt ring keeps only rot-00..rot-02; rot-03 and rot-04 are
		// gone (a rig unregister, say), and their streaks must go with them.
		next := suppressedOrderDispatcherFor(t, rotationFixtureOrders(3), store, rec)
		next.maxDispatchesPerTick = 2
		cr := &CityRuntime{od: prev}
		cr.replaceOrderDispatcher(next)

		got := exclusionStreaks(next)
		if len(got) != 1 || got["rot-02"] != 2 {
			t.Fatalf("carried streaks = %v, want exactly rot-02:2 (dropped orders must not carry)", got)
		}
	})

	t.Run("carried state is a copy, not shared map entries", func(t *testing.T) {
		rec := &memRecorder{}
		store := newFakeClockBeadStore()
		prev := suppressedOrderDispatcherFor(t, rotationFixtureOrders(5), store, rec)
		prev.maxDispatchesPerTick = 2
		cityPath := t.TempDir()

		now := start
		for pass := 0; pass < 2; pass++ {
			pinnedPass(prev, store, cityPath, now)
			now = now.Add(31 * time.Second)
		}

		next := suppressedOrderDispatcherFor(t, rotationFixtureOrders(5), store, rec)
		next.maxDispatchesPerTick = 2
		cr := &CityRuntime{od: prev}
		cr.replaceOrderDispatcher(next)

		// One more exclusion on the new dispatcher moves only its copy; the
		// outgoing dispatcher's map must not follow.
		next.noteBudgetExhausted(context.Background(), starvedTailCandidates(next), start.Add(2*time.Minute))
		if got := exclusionStreaks(next)["rot-04"]; got != 3 {
			t.Fatalf("new dispatcher streak for rot-04 = %d, want 3", got)
		}
		if got := exclusionStreaks(prev)["rot-04"]; got != 2 {
			t.Fatalf("outgoing dispatcher streak for rot-04 = %d, want 2: the carried maps must not share entries", got)
		}
	})
}
