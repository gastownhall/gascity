package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// TestRepro_8567_StaleLabelHeldThenResumesOnValidRunRecord follows the
// reviewer's per-tick shape (PR #8605 review): the run record's stale
// seq:999999 must not pin the cursor, and must not be clamped to the head on
// every tick either. While every seq label is above the head the check is
// held (no event is skipped past). Once a run records a seq at or below the
// head, the cursor comes from that label, and the next new event fires.
func TestRepro_8567_StaleLabelHeldThenResumesOnValidRunRecord(t *testing.T) {
	const orderName = "digest"
	a := orders.Order{Name: orderName, Trigger: "event", On: "digest.ready"}

	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{
		Title:  "run",
		Labels: []string{orders.RunLabel(orderName), "order:" + orderName, "seq:999999", "order-tracking"},
	}); err != nil {
		t.Fatal(err)
	}

	ep := events.NewFake()
	for i := 0; i < 3; i++ {
		ep.Record(events.Event{Type: "digest.ready"})
	}

	// Tick 1 (head 3): only a stale label exists. The check is held.
	_, stale, err := bdCursorAcrossStores(orderName, ep, mem)
	if err != nil {
		t.Fatalf("tick 1: bdCursorAcrossStores: %v", err)
	}
	if !stale {
		t.Fatalf("tick 1: stale = false, want true (every seq label is above head 3)")
	}

	// A run fires at head 4 and records seq:4, which is at or below the head.
	if _, err := mem.Create(beads.Bead{
		Title:  "run",
		Labels: []string{orders.RunLabel(orderName), "order:" + orderName, "seq:4", "order-tracking"},
	}); err != nil {
		t.Fatal(err)
	}
	ep.Record(events.Event{Type: "digest.ready"}) // seq 4

	cursor, stale, err := bdCursorAcrossStores(orderName, ep, mem)
	if err != nil {
		t.Fatalf("tick 2: bdCursorAcrossStores: %v", err)
	}
	if stale {
		t.Fatalf("tick 2: stale = true, want false: seq:4 is at or below head 4")
	}
	if cursor != 4 {
		t.Fatalf("tick 2: cursor = %d, want 4 (the max valid label, not the stale 999999 and not clamped)", cursor)
	}

	// A genuinely new event after the valid run must fire. Tick 3 re-reads the
	// cursor from the run records after event 5 lands, not the tick-2 value.
	ep.Record(events.Event{Type: "digest.ready"}) // seq 5
	cursor3, stale3, err := bdCursorAcrossStores(orderName, ep, mem)
	if err != nil {
		t.Fatalf("tick 3: bdCursorAcrossStores: %v", err)
	}
	if stale3 {
		t.Fatalf("tick 3: stale = true, want false: seq:4 is still at or below head 5")
	}
	if cursor3 != 4 {
		t.Fatalf("tick 3: cursor = %d, want 4 (the fresh read after event 5)", cursor3)
	}
	result := orders.CheckTriggerWithOptions(a, time.Now(), nil, ep, func(string) uint64 { return cursor3 }, orders.TriggerOptions{})
	if !result.Due {
		t.Fatalf("tick 3: Due = false (%q), want true: event 5 is new after the valid run", result.Reason)
	}
}

// TestRepro_8567_OrderCheckHoldsOnStaleOnlyCursor drives gc order check's
// event branch with a run record whose only seq label is above the event log
// head (a reset log). The order is held, not due, with a stale-cursor reason.
// Once a run record carries a seq at or below the head, the check resumes and
// the events after that seq make the order due.
func TestRepro_8567_OrderCheckHoldsOnStaleOnlyCursor(t *testing.T) {
	mem := beads.NewMemStore()
	if _, err := mem.Create(beads.Bead{
		Title:  "run",
		Labels: []string{orders.RunLabel("watch"), "order:watch", "seq:999999", "order-tracking"},
	}); err != nil {
		t.Fatal(err)
	}
	ep := events.NewFake()
	for i := 0; i < 3; i++ {
		ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})
	}
	aa := []orders.Order{{
		Name:    "watch",
		Trigger: "event",
		On:      events.BeadClosed,
		Formula: "mol-watch",
	}}
	resolver := func(orders.Order) ([]beads.OrdersStore, error) {
		return []beads.OrdersStore{{Store: mem}}, nil
	}

	var stdout, stderr bytes.Buffer
	code := doOrderCheckWithStoresResolver(aa, time.Now(), ep, resolver, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("stale-only cursor: code = %d, want 1 (nothing due); stdout: %s stderr: %s", code, stdout.String(), stderr.String())
	}
	if strings.Contains(stdout.String(), "yes") {
		t.Fatalf("stale-only cursor: order reported due:\n%s", stdout.String())
	}
	if out := stdout.String() + stderr.String(); !strings.Contains(out, "above the event log head") {
		t.Fatalf("stale-only cursor: output missing stale reason:\nstdout: %s\nstderr: %s", stdout.String(), stderr.String())
	}

	if _, err := mem.Create(beads.Bead{
		Title:  "run",
		Labels: []string{orders.RunLabel("watch"), "order:watch", "seq:2", "order-tracking"},
	}); err != nil {
		t.Fatal(err)
	}
	ep.Record(events.Event{Type: events.BeadClosed, Actor: "test"})

	stdout.Reset()
	stderr.Reset()
	code = doOrderCheckWithStoresResolver(aa, time.Now(), ep, resolver, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("valid run record: code = %d, want 0 (due); stdout: %s stderr: %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "yes") {
		t.Fatalf("valid run record: order not reported due:\n%s", stdout.String())
	}
}

// TestBdCursorAcrossStoresIgnoresAboveHeadLabelsAcrossStores pins the
// head-aware cursor across stores: labels above the head are ignored, and the
// cursor is the largest label at or below the head in any store.
func TestBdCursorAcrossStoresIgnoresAboveHeadLabelsAcrossStores(t *testing.T) {
	const orderName = "digest"
	run := func(store beads.Store, seq string) {
		t.Helper()
		if _, err := store.Create(beads.Bead{
			Title:  "run",
			Labels: []string{orders.RunLabel(orderName), "order:" + orderName, "seq:" + seq, "order-tracking"},
		}); err != nil {
			t.Fatal(err)
		}
	}
	storeA := beads.NewMemStore()
	run(storeA, "999999")
	run(storeA, "2")
	storeB := beads.NewMemStore()
	run(storeB, "3")

	ep := events.NewFake()
	for i := 0; i < 4; i++ {
		ep.Record(events.Event{Type: "digest.ready"})
	}

	cursor, stale, err := bdCursorAcrossStores(orderName, ep, storeA, storeB)
	if err != nil {
		t.Fatalf("bdCursorAcrossStores: %v", err)
	}
	if stale {
		t.Fatalf("stale = true, want false: seq:2 and seq:3 are at or below head 4")
	}
	if cursor != 3 {
		t.Fatalf("cursor = %d, want 3 (max label at or below head 4 across stores)", cursor)
	}
}
