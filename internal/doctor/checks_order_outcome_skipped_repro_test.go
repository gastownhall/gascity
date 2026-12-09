package doctor

import (
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/events"
)

// TestOrderOutcomeHealthy_FlagsOrderSkippingEveryRun reproduces #8520: an
// order whose exec exits 0 but declares a skipped scope on every run records
// order.completed followed by order.skipped. A day of such runs must not read
// as a healthy order.
func TestOrderOutcomeHealthy_FlagsOrderSkippingEveryRun(t *testing.T) {
	now := time.Now().UTC()
	cityPath, cfg := orderFiringTestCity(t)
	writeOrderFiringTestOrder(t, cityPath, "jsonl-export", "cooldown", "15m")

	var evts []events.Event
	for i := 96; i >= 1; i-- {
		ts := now.Add(-time.Duration(i) * 15 * time.Minute)
		evts = append(evts,
			events.Event{Type: events.OrderCompleted, Ts: ts, Subject: "jsonl-export"},
			events.Event{
				Type: events.OrderSkipped, Ts: ts, Subject: "jsonl-export",
				Message: "partial: some scopes or steps did not run; not run: city (export failed)",
			},
		)
	}
	writeOrderFiringTestEvents(t, cityPath, evts...)

	result := NewOrderOutcomeHealthyCheck(cfg, cityPath).Run(&CheckContext{CityPath: cityPath})
	if result.Status == StatusOK {
		t.Fatalf("96 consecutive runs that skipped the same scope reported OK: msg=%q details=%v", result.Message, result.Details)
	}
}
