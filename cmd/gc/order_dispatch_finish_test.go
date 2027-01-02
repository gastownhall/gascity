package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

func finishTestOrder() []orders.Order {
	return []orders.Order{{
		Name:     "health-check",
		Trigger:  "cooldown",
		Interval: "1m",
		Exec:     "scripts/health.sh",
	}}
}

// TestOrderDispatchFinishesRunInOneWrite pins the cost of recording a run: past
// its creation, the tracking bead takes one write, not an outcome label, a
// close_reason and a close, each of them a bd process on a bd-backed store.
func TestOrderDispatchFinishesRunInOneWrite(t *testing.T) {
	for name, tc := range map[string]struct {
		execErr error
		label   string
		failure string
	}{
		"success": {nil, "exec", ""},
		"failure": {errors.New("exit status 1"), "exec-failed", "exit status 1"},
	} {
		t.Run(name, func(t *testing.T) {
			store := beadstest.NewRecordingStore(beads.NewMemStore())
			var rec memRecorder
			fakeExec := func(context.Context, string, string, []string) ([]byte, error) { return nil, tc.execErr }
			ad := buildOrderDispatcherFromListExec(finishTestOrder(), store, nil, fakeExec, &rec)

			ad.dispatch(context.Background(), t.TempDir(), time.Now())
			ad.drain(context.Background())

			var writes []string
			for _, c := range store.Calls() {
				switch c.Op {
				case "Update", "SetMetadata", "SetMetadataBatch", "Close", "CloseAll":
					writes = append(writes, c.Op)
				}
			}
			if len(writes) != 1 || writes[0] != "Update" {
				t.Fatalf("writes after create = %v, want one Update", writes)
			}
			all := trackingBeads(t, store, "order-run:health-check")
			if len(all) != 1 {
				t.Fatalf("tracking beads = %d, want 1", len(all))
			}
			if all[0].Status != "closed" || !slicesContain(all[0].Labels, tc.label) ||
				all[0].Metadata["close_reason"] != orderTrackingCloseReason(tc.failure) {
				t.Fatalf("tracking bead = %+v, want closed with label %s and the close reason", all[0], tc.label)
			}
		})
	}
}

// closingUpdateFailStore refuses an Update that closes, as a bd whose close
// guards object does.
type closingUpdateFailStore struct{ beads.Store }

func (s closingUpdateFailStore) Update(id string, opts beads.UpdateOpts) error {
	if opts.Status != nil && *opts.Status == "closed" {
		return errors.New("cannot close")
	}
	return s.Store.Update(id, opts)
}

// TestOrderDispatchRecordsRunWhenOneWriteFails proves a refused one-write finish
// loses neither the outcome nor the close: an open tracking bead would suppress
// the order on every later tick.
func TestOrderDispatchRecordsRunWhenOneWriteFails(t *testing.T) {
	store := closingUpdateFailStore{Store: beads.NewMemStore()}
	var rec memRecorder
	fakeExec := func(context.Context, string, string, []string) ([]byte, error) { return nil, nil }
	ad := buildOrderDispatcherFromListExec(finishTestOrder(), store, nil, fakeExec, &rec)

	ad.dispatch(context.Background(), t.TempDir(), time.Now())
	ad.drain(context.Background())

	all := trackingBeads(t, store, "order-run:health-check")
	if len(all) != 1 {
		t.Fatalf("tracking beads = %d, want 1", len(all))
	}
	if all[0].Status != "closed" || !slicesContain(all[0].Labels, "exec") {
		t.Fatalf("tracking bead = %+v, want closed with label exec", all[0])
	}
	if !rec.hasType(events.OrderCompleted) || rec.hasType(events.OrderFailed) {
		t.Fatal("want order.completed without order.failed")
	}
}
