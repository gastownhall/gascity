package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orderdispatch"
	"github.com/gastownhall/gascity/internal/orders"
)

type trackingIDRecorder struct {
	mu     sync.Mutex
	events []events.Event
}

func (r *trackingIDRecorder) Record(e events.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func TestOrderDispatchEventsCarryTrackingID(t *testing.T) {
	cityDir := t.TempDir()
	store := beads.NewMemStore()
	rec := &trackingIDRecorder{}

	envCh := make(chan []string, 1)
	execRun := func(_ context.Context, _ string, _ string, env []string) ([]byte, error) {
		envCh <- append([]string(nil), env...)
		return nil, nil
	}

	mad := newMemoryOrderDispatcher(nil, nil, cityDir, nil, rec, &bytes.Buffer{})
	mad.storeFn = func(_ execStoreTarget) (beads.Store, error) {
		return store, nil
	}
	mad.execRun = execRun
	mad.rec = rec

	order := orders.Order{
		Name:    "tracking-id-exec",
		Trigger: "webhook",
		Exec:    "true",
	}
	res, err := mad.Dispatch(context.Background(), orderdispatch.DispatchRequest{
		Order:  order,
		Source: orderdispatch.SourceWebhook,
	})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if !res.Fired || res.TrackingID == "" {
		t.Fatalf("expected fired dispatch with tracking id, got %+v", res)
	}

	drainCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if !mad.drain(drainCtx) {
		t.Fatal("dispatch did not drain in time")
	}

	var env []string
	select {
	case env = <-envCh:
	default:
		t.Fatal("exec never ran")
	}
	gotEnv := ""
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == "GC_ORDER_DISPATCH_ID" {
			gotEnv = v
		}
	}
	if gotEnv != res.TrackingID {
		t.Fatalf("GC_ORDER_DISPATCH_ID = %q, want tracking id %q", gotEnv, res.TrackingID)
	}

	rec.mu.Lock()
	defer rec.mu.Unlock()
	var fired, completed bool
	for _, e := range rec.events {
		if e.Subject != "tracking-id-exec" && e.Subject != order.Name {
			continue
		}
		switch e.Type {
		case events.OrderFired:
			fired = true
			if e.RunID != res.TrackingID {
				t.Fatalf("order.fired run_id = %q, want %q", e.RunID, res.TrackingID)
			}
		case events.OrderCompleted:
			completed = true
			if e.RunID != res.TrackingID {
				t.Fatalf("order.completed run_id = %q, want %q", e.RunID, res.TrackingID)
			}
		}
	}
	if !fired || !completed {
		t.Fatalf("missing order events: fired=%v completed=%v events=%+v", fired, completed, rec.events)
	}
}
