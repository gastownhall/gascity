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
