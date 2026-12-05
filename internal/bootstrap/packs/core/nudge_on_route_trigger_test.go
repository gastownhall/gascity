package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// TestNudgeOnRouteOrderFiresOnCreationStampedRouting reproduces #4382: a step
// bead whose gc.routed_to is stamped in its create payload emits only
// bead.created before a session claims it. The nudge-on-route order must be
// due on that event alone, or the routed target is never nudged.
func TestNudgeOnRouteOrderFiresOnCreationStampedRouting(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	ep := events.NewFake()
	payload, err := json.Marshal(map[string]any{
		"bead": map[string]any{
			"id":       "gp-zeqis",
			"status":   "open",
			"metadata": map[string]string{"gc.routed_to": "rig/gc.task-decomposer"},
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	ep.Record(events.Event{
		Type:    events.BeadCreated,
		Actor:   "gc",
		Subject: "gp-zeqis",
		Payload: payload,
	})

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if !res.Due {
		t.Fatalf("nudge-on-route not due after a bead.created carrying gc.routed_to (on=%q): %s", o.On, res.Reason)
	}
}

// TestNudgeOnRouteOrderFiresOnUpdatedRouting pins the other half of the
// trigger contract: a routing stamped or changed after creation arrives as a
// bead.updated, and the order must stay due on it alone.
func TestNudgeOnRouteOrderFiresOnUpdatedRouting(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	ep := events.NewFake()
	payload, err := json.Marshal(map[string]any{
		"bead": map[string]any{
			"id":       "gp-qqr3a",
			"status":   "in_progress",
			"metadata": map[string]string{"gc.routed_to": "rig/gc.run-operator"},
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	ep.Record(events.Event{
		Type:    events.BeadUpdated,
		Actor:   "gc",
		Subject: "gp-qqr3a",
		Payload: payload,
	})

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if !res.Due {
		t.Fatalf("nudge-on-route not due after a bead.updated carrying gc.routed_to (on=%q): %s", o.On, res.Reason)
	}
}

// TestNudgeOnRouteOrderIgnoresItsOwnTrackingBead guards the self-firing
// exclusion across both trigger events: the dispatcher's order-tracking
// bookkeeping beads carry their label from the create call, so neither their
// bead.created nor their bead.updated may make the order due (#3720).
func TestNudgeOnRouteOrderIgnoresItsOwnTrackingBead(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	payload, err := json.Marshal(map[string]any{
		"id":     "gp-track",
		"status": "open",
		"labels": []string{"order-run:nudge-on-route", "order-tracking"},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	ep := events.NewFake()
	ep.Record(events.Event{Type: events.BeadCreated, Actor: "gc", Subject: "gp-track", Payload: payload})
	ep.Record(events.Event{Type: events.BeadUpdated, Actor: "gc", Subject: "gp-track", Payload: payload})

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if res.Due {
		t.Fatalf("nudge-on-route due on its own order-tracking bead events (on=%q): %s", o.On, res.Reason)
	}
}
