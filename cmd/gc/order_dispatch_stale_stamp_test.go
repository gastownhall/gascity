package main

import (
	"bytes"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
)

// runStaleStampCase runs an event order whose run-record labels carry the
// given seq stamps. The run record is closed, so the open-work gate does not
// hold the dispatch. It returns how many times the order fired.
func runStaleStampCase(t *testing.T, labels []string) int {
	t.Helper()
	store := beads.NewMemStore()
	if labels != nil {
		b, err := store.Create(beads.Bead{Title: "run", Labels: labels})
		if err != nil {
			t.Fatal(err)
		}
		// MemStore.Create forces status "open"; close the record via Update.
		closed := "closed"
		if err := store.Update(b.ID, beads.UpdateOpts{Status: &closed}); err != nil {
			t.Fatal(err)
		}
	}
	ep := events.NewFake()
	for i := 0; i < 3; i++ {
		ep.Record(events.Event{Type: events.BeadCreated, Actor: "test"})
	}
	var runs int
	var stderr bytes.Buffer
	m := eventFloorDispatcher(rareEventOrder(), store, ep, &runs, &stderr)
	now := time.Now()
	tickOrders(t, m, now)
	ep.Record(events.Event{Type: events.AgentClaimsStalled, Actor: "test"})
	ep.Record(events.Event{Type: events.AgentClaimsStalled, Actor: "test"})
	tickOrders(t, m, now.Add(time.Minute))
	return runs
}

// TestEventOrderDispatchGateIgnoresStaleStampAboveHead checks that a run
// stamp above the event log head does not hide a valid stamp below it from
// the dispatch gate. The log has 3 events; the valid stamp is seq:2 and the
// stale stamp is seq:999999.
func TestEventOrderDispatchGateIgnoresStaleStampAboveHead(t *testing.T) {
	const orderRun = "order-run:notify-stalls"
	cases := []struct {
		name   string
		labels []string
		want   int
	}{
		{"control_no_run_record", nil, 1},
		{"valid_only", []string{orderRun, "order-tracking", "seq:2"}, 1},
		{"stale_only", []string{orderRun, "order-tracking", "seq:999999"}, 1},
		{"mixed_valid_and_stale", []string{orderRun, "order-tracking", "seq:2", "seq:999999"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := runStaleStampCase(t, tc.labels); got != tc.want {
				t.Fatalf("runs = %d, want %d (labels %v)", got, tc.want, tc.labels)
			}
		})
	}
}
