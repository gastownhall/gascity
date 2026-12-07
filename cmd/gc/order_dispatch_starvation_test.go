package main

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// starvedEvents returns every recorded order.starved event, in record order.
func (r *memRecorder) starvedEvents() []events.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []events.Event
	for _, e := range r.events {
		if e.Type == events.OrderStarved {
			out = append(out, e)
		}
	}
	return out
}

func decodeStarvedPayload(t *testing.T, e events.Event) events.OrderStarvedPayload {
	t.Helper()
	var p events.OrderStarvedPayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		t.Fatalf("decoding %s payload %s: %v", e.Type, e.Payload, err)
	}
	return p
}

// starvedTailCandidates builds the unreached remainder a budget-2 pass over a
// 5-order ring leaves behind: everything from index `from` on.
func starvedTailCandidates(m *memoryOrderDispatcher) []*orderDispatchCandidate {
	const from = 2 // the budget-2 pass reaches indexes 0 and 1
	out := make([]*orderDispatchCandidate, 0, len(m.aa)-from)
	for i := from; i < len(m.aa); i++ {
		out = append(out, &orderDispatchCandidate{scoped: m.aa[i].ScopedName(), order: m.aa[i]})
	}
	return out
}

// starvedObservationDispatcher is a dispatcher built for driving
// noteBudgetExhausted directly with controlled ring size and budget: N orders
// under budget B gives rotation bound ceil(N/B) and an alert threshold of
// orderBudgetExclusionAlertFactor × that.
// The observation fixture is a 5-order ring under budget 2: rotation bound
// ceil(5/2)=3, alert threshold 2x3=6 passes.
func starvedObservationDispatcher(rec events.Recorder, stderr *bytes.Buffer) *memoryOrderDispatcher {
	return &memoryOrderDispatcher{
		aa:                   rotationFixtureOrders(5),
		rec:                  rec,
		stderr:               stderr,
		maxDispatchesPerTick: 2,
	}
}

// TestOrderRotationStarvationObservation covers the detector's accounting at
// controlled pass and clock inputs: nothing below the threshold, one typed
// order.starved event per excluded order when the streak crosses twice the
// rotation bound, the payload's full contents, the one-hour repeat bound with
// its exact boundary, a cleared episode restarting from zero, and a ring or
// budget change mid-streak raising the threshold from the new bound.
func TestOrderRotationStarvationObservation(t *testing.T) {
	// 5 orders, budget 2: rotation bound ceil(5/2)=3, threshold 2×3=6.
	const rotation, threshold = 3, 6
	start := time.Date(2030, 12, 2, 9, 0, 0, 0, time.UTC)

	t.Run("below the threshold nothing is emitted", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		unreached := starvedTailCandidates(m)
		now := start
		for i := 0; i < threshold-1; i++ {
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events below the threshold = %d, want 0", got)
		}
	})

	t.Run("crossing the threshold emits one typed event per excluded order", func(t *testing.T) {
		rec := &memRecorder{}
		stderr := &bytes.Buffer{}
		m := starvedObservationDispatcher(rec, stderr)
		unreached := starvedTailCandidates(m)
		now := start
		for i := 0; i < threshold; i++ {
			m.noteBudgetExhausted(context.Background(), unreached, now)
			if i < threshold-1 {
				now = now.Add(30 * time.Second)
			}
		}

		got := rec.starvedEvents()
		if len(got) != 3 {
			t.Fatalf("order.starved events at the threshold = %d, want 3 (one per excluded order)", len(got))
		}
		subjects := map[string]bool{}
		for _, e := range got {
			subjects[e.Subject] = true
			if e.Actor != "controller" {
				t.Errorf("event actor = %q, want controller", e.Actor)
			}
		}
		for _, want := range []string{"rot-02", "rot-03", "rot-04"} {
			if !subjects[want] {
				t.Errorf("no order.starved event for %s; subjects = %v", want, subjects)
			}
		}

		var e events.Event
		for _, cand := range got {
			if cand.Subject == "rot-03" {
				e = cand
			}
		}
		p := decodeStarvedPayload(t, e)
		if p.OrderName != "rot-03" {
			t.Errorf("payload order_name = %q, want rot-03", p.OrderName)
		}
		if p.Consecutive != threshold {
			t.Errorf("payload consecutive = %d, want %d", p.Consecutive, threshold)
		}
		if want := start.UTC().Format(time.RFC3339); p.FirstUnreached != want {
			t.Errorf("payload first_unreached = %q, want the streak anchor %q", p.FirstUnreached, want)
		}
		if want := int64(150000); p.UnreachedForMS != want { // 5 × 30s gaps between 6 passes
			t.Errorf("payload unreached_for_ms = %d, want %d", p.UnreachedForMS, want)
		}
		if p.MaxDispatchesPerTick != 2 {
			t.Errorf("payload max_dispatches_per_tick = %d, want 2", p.MaxDispatchesPerTick)
		}
		if p.OrderCount != 5 {
			t.Errorf("payload order_count = %d, want 5", p.OrderCount)
		}
		if p.RotationPasses != rotation {
			t.Errorf("payload rotation_passes = %d, want %d", p.RotationPasses, rotation)
		}

		if msg := stderr.String(); !bytes.Contains([]byte(msg), []byte("rot-03")) ||
			!bytes.Contains([]byte(msg), []byte("rotation bound 3 passes")) {
			t.Errorf("diagnostic for rot-03 missing or incomplete: %q", msg)
		}
	})

	t.Run("repeats wait an hour, and exactly one hour is enough", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		unreached := starvedTailCandidates(m)
		now := start
		for i := 0; i < threshold; i++ {
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		alertAt := now.Add(-30 * time.Second) // the timestamp of the alerting pass

		m.noteBudgetExhausted(context.Background(), unreached, alertAt.Add(30*time.Second)) // pass 7, well inside the window
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events inside the repeat window = %d, want 3", got)
		}
		m.noteBudgetExhausted(context.Background(), unreached, alertAt.Add(orderBudgetExclusionRepeat-time.Second))
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events one second short of the repeat bound = %d, want 3", got)
		}
		m.noteBudgetExhausted(context.Background(), unreached, alertAt.Add(orderBudgetExclusionRepeat))
		got := rec.starvedEvents()
		if len(got) != 6 {
			t.Fatalf("order.starved events at exactly the repeat bound = %d, want 6 (3 first alerts + 3 repeats)", len(got))
		}
		var repeat events.Event
		for _, cand := range got[3:] {
			if cand.Subject == "rot-03" {
				repeat = cand
			}
		}
		if p := decodeStarvedPayload(t, repeat); p.Consecutive != threshold+3 {
			t.Errorf("repeat payload consecutive = %d, want %d", p.Consecutive, threshold+3)
		}
	})

	t.Run("a cleared episode must meet the full threshold again", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		unreached := starvedTailCandidates(m)
		now := start
		for i := 0; i < threshold; i++ {
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events in the first episode = %d, want 3", got)
		}

		// A completed pass that reaches the end excludes nobody: the episode ends.
		m.noteBudgetExhausted(context.Background(), nil, now)
		now = now.Add(time.Hour)

		secondEpisode := now
		for i := 0; i < threshold-1; i++ {
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 3 {
			t.Fatalf("order.starved events in a second episode short of the threshold = %d, want 3 (the streak must restart, not resume)", got)
		}
		m.noteBudgetExhausted(context.Background(), unreached, now)
		got := rec.starvedEvents()
		if len(got) != 6 {
			t.Fatalf("order.starved events once the second episode reaches the threshold = %d, want 6", len(got))
		}
		var e events.Event
		for _, cand := range got[3:] {
			if cand.Subject == "rot-04" {
				e = cand
			}
		}
		if p := decodeStarvedPayload(t, e); p.FirstUnreached != secondEpisode.UTC().Format(time.RFC3339) {
			t.Errorf("second episode first_unreached = %q, want the second episode's start %q",
				p.FirstUnreached, secondEpisode.UTC().Format(time.RFC3339))
		}
	})

	t.Run("a larger ring raises the threshold from the new bound mid-streak", func(t *testing.T) {
		rec := &memRecorder{}
		m := starvedObservationDispatcher(rec, &bytes.Buffer{})
		unreached := starvedTailCandidates(m)
		now := start
		for i := 0; i < threshold-1; i++ { // 5 exclusions under bound 3
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		// The ring grows to 9 under the same budget: bound ceil(9/2)=5,
		// threshold 10. The 6th exclusion would have alerted under the old
		// bound and must not now.
		m.aa = rotationFixtureOrders(9)
		for i := 0; i < 4; i++ { // exclusions 6..9
			m.noteBudgetExhausted(context.Background(), unreached, now)
			now = now.Add(30 * time.Second)
		}
		if got := len(rec.starvedEvents()); got != 0 {
			t.Fatalf("order.starved events after the ring grew = %d, want 0 (threshold follows the new bound)", got)
		}
		m.noteBudgetExhausted(context.Background(), unreached, now) // 10th exclusion
		got := rec.starvedEvents()
		if len(got) != 3 {
			t.Fatalf("order.starved events at the raised threshold = %d, want 3", len(got))
		}
		if p := decodeStarvedPayload(t, got[0]); p.OrderCount != 9 || p.RotationPasses != 5 || p.Consecutive != 10 {
			t.Errorf("payload after the ring grew = order_count %d, rotation_passes %d, consecutive %d; want 9, 5, 10",
				p.OrderCount, p.RotationPasses, p.Consecutive)
		}
	})
}

// TestDispatchBudgetRotationReachesTheTailBehindAlwaysDueHead is the stable-
// instance half of the #8740 report, retained as the positive control: ONE
// dispatcher across every pass advances its cursor on every budget-consuming
// fire, so ceil(21/4) = 6 passes sweep the whole ring behind an 8-order
// always-due head and no order.starved event fires — the starvation the
// issue describes requires the cursor to be lost, which the rebuild tests
// above cover.
func TestDispatchBudgetRotationReachesTheTailBehindAlwaysDueHead(t *testing.T) {
	aa := rotationFixtureOrders(21)
	store := beads.NewMemStore()
	rec := &memRecorder{}
	m := suppressedOrderDispatcherFor(t, aa, store, rec)
	cityPath := t.TempDir()
	start := time.Date(2030, 12, 2, 9, 0, 0, 0, time.UTC)

	now := start
	for pass := 0; pass < 6; pass++ {
		m.dispatch(context.Background(), cityPath, now)
		m.drain(context.Background())
		now = now.Add(31 * time.Second)
	}

	counts := rotationFiredCounts(t, rec)
	var never []string
	for _, a := range aa {
		if counts[a.ScopedName()] == 0 {
			never = append(never, a.ScopedName())
		}
	}
	if len(never) > 0 {
		t.Fatalf("orders a stable dispatcher never reached in 6 passes: %v", never)
	}
	if got := len(rec.starvedEvents()); got != 0 {
		t.Fatalf("order.starved events during a progressing rotation = %d, want 0", got)
	}
}

// TestOrderRotationStarvationObservationAtDispatchCallSites drives the real
// dispatch loop: a fixture pins the cursor at the ring's start before every
// pass, so the same tail is left unreached by the exhausted budget each time
// and the emission comes from the fire loop's own call site rather than a
// direct drive. Without the pin the rotation advances and this same shape is
// covered by TestDispatchBudgetRotationReachesTheTailBehindAlwaysDueHead.
func TestOrderRotationStarvationObservationAtDispatchCallSites(t *testing.T) {
	rec := &memRecorder{}
	store := beads.NewMemStore()
	aa := rotationFixtureOrders(5)
	m := suppressedOrderDispatcherFor(t, aa, store, rec)
	m.maxDispatchesPerTick = 2
	cityPath := t.TempDir()
	start := time.Date(2030, 12, 2, 9, 0, 0, 0, time.UTC)

	now := start
	for pass := 0; pass < 6; pass++ {
		m.nextDispatchStart = 0 // pin the rotation at the always-due head
		m.dispatch(context.Background(), cityPath, now)
		m.drain(context.Background())
		now = now.Add(31 * time.Second)
	}

	got := rec.starvedEvents()
	if len(got) != 3 {
		t.Fatalf("order.starved events after 6 pinned-cursor passes = %d, want 3", len(got))
	}
	subjects := map[string]bool{}
	for _, e := range got {
		subjects[e.Subject] = true
	}
	for _, want := range []string{"rot-02", "rot-03", "rot-04"} {
		if !subjects[want] {
			t.Errorf("no order.starved event for %s; subjects = %v", want, subjects)
		}
	}
}
