package core

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

// routedBeadPayload is a bead lifecycle event payload for a bead whose
// gc.routed_to metadata names target.
func routedBeadPayload(t *testing.T, id, target string) json.RawMessage {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"bead": map[string]any{
			"id":       id,
			"status":   "open",
			"metadata": map[string]string{"gc.routed_to": target},
		},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return payload
}

// TestNudgeOnRouteOrderFiresOnCreationStampedRouting reproduces #4382: a step
// bead whose gc.routed_to is stamped in its create payload emits only
// bead.created before a session claims it. The nudge-on-route order must be
// due on that event alone, or the routed target is never nudged.
func TestNudgeOnRouteOrderFiresOnCreationStampedRouting(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.BeadCreated,
		Actor:   "gc",
		Subject: "gp-zeqis",
		Payload: routedBeadPayload(t, "gp-zeqis", "rig/gc.task-decomposer"),
	})

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if !res.Due {
		t.Fatalf("nudge-on-route not due after a bead.created carrying gc.routed_to (on=%q): %s", o.On, res.Reason)
	}
}

// TestNudgeOnRouteOrderFiresOnUpdatedRouting guards the routing that is set or
// changed after creation (sling onto an existing bead): it arrives as
// bead.updated, and the nudge-on-route order must still be due on it.
func TestNudgeOnRouteOrderFiresOnUpdatedRouting(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	ep := events.NewFake()
	ep.Record(events.Event{
		Type:    events.BeadUpdated,
		Actor:   "gc",
		Subject: "gp-qqr3a",
		Payload: routedBeadPayload(t, "gp-qqr3a", "rig/gc.run-operator"),
	})

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if !res.Due {
		t.Fatalf("nudge-on-route not due after a bead.updated carrying gc.routed_to (on=%q): %s", o.On, res.Reason)
	}
}

// TestNudgeOnRouteOrderIgnoresItsOwnTrackingBead guards against self-firing:
// the order's own tracking bead is created and updated with the
// order-tracking label, and those events must not make the order due now that
// it wakes on bead.created as well as bead.updated.
func TestNudgeOnRouteOrderIgnoresItsOwnTrackingBead(t *testing.T) {
	o := readOrder(t, "nudge-on-route.toml")

	tracking, err := json.Marshal(map[string]any{
		"id":     "gc-run1",
		"status": "open",
		"labels": []string{"order-run:nudge-on-route", "order-tracking"},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	ep := events.NewFake()
	for _, typ := range []string{events.BeadCreated, events.BeadUpdated} {
		ep.Record(events.Event{Type: typ, Actor: "gc", Subject: "gc-run1", Payload: tracking})
	}

	res := orders.CheckTrigger(o, time.Now(), nil, ep, func(string) uint64 { return 0 })
	if res.Due {
		t.Fatalf("nudge-on-route due on its own tracking bead's events (on=%q): %s", o.On, res.Reason)
	}
}
