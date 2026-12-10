package main

import (
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/events"
)

// emitRoutedWorkUncountedEvents records one agent.routed_work_uncounted event
// per gap a fresh legacy desired-state build found. A nil recorder records
// none.
//
// One event per template per fresh build, as control.dispatcher_scope_gap:
// legacy reuses its build across stable patrol ticks (loadDemandSnapshot), so
// the event repeats while the routed work stays invisible and stops once it
// is not, with no cross-build state. The v2 planner, whose passes come
// seconds apart, paces its own records (observeRoutedWorkUncounted). Whether
// consecutive events are an alarm is the consumer's call (an event-gated
// order or an agent's prompt).
func emitRoutedWorkUncountedEvents(rec events.Recorder, gaps []RoutedWorkUncountedGap, now time.Time) {
	if rec == nil {
		return
	}
	for _, ev := range routedWorkUncountedEvents(gaps, now) {
		rec.Record(ev)
	}
}

// routedWorkUncountedEvents builds the agent.routed_work_uncounted events for
// gaps, in gap order.
func routedWorkUncountedEvents(gaps []RoutedWorkUncountedGap, now time.Time) []events.Event {
	out := make([]events.Event, 0, len(gaps))
	for _, gap := range gaps {
		out = append(out, events.Event{
			Type:    events.AgentRoutedWorkUncounted,
			Ts:      now.UTC(),
			Actor:   "gc",
			Subject: gap.Template,
			Message: formatRoutedWorkUncountedMessage(gap),
			Payload: events.RoutedWorkUncountedPayloadJSON(events.RoutedWorkUncountedPayload{
				Template:         gap.Template,
				HiddenFromReady:  gap.HiddenFromReady,
				OutsideProbeLegs: gap.OutsideProbeLegs,
				SampleBeadID:     gap.SampleBeadID,
				SampleBeadType:   gap.SampleBeadType,
				SampleStoreRef:   gap.SampleStoreRef,
			}),
		})
	}
	return out
}

// formatRoutedWorkUncountedMessage renders the operator-facing text for an
// agent.routed_work_uncounted event.
func formatRoutedWorkUncountedMessage(gap RoutedWorkUncountedGap) string {
	msg := fmt.Sprintf("pool %q has no desired sessions while open work routed to it is uncounted: %d hidden from ready (step/molecule), %d outside its probe legs",
		gap.Template, gap.HiddenFromReady, gap.OutsideProbeLegs)
	if gap.SampleBeadID != "" {
		msg += fmt.Sprintf(" (e.g. %s, type %s, in %s)", gap.SampleBeadID, gap.SampleBeadType, gap.SampleStoreRef)
	}
	return msg
}
