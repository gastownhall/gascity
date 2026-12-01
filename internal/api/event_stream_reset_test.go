package api

import (
	"testing"

	"github.com/gastownhall/gascity/internal/events"
)

// TestWireResetReasonMapsEveryDomainReason pins the stream_reset reason
// mapping: every reason the domain's planner can report maps onto a
// non-empty wire value, and a value the enum does not list (a newer server
// and an older client disagreeing) still names the frame as a reset.
func TestWireResetReasonMapsEveryDomainReason(t *testing.T) {
	for _, reason := range []events.ResumeGapReason{events.ResumeGapCursorAhead} {
		if got := wireResetReason(reason); got == "" {
			t.Fatalf("reason %q mapped to an empty wire value", reason)
		}
	}
	if got := wireResetReason(events.ResumeGapReason("cursor_ahead")); got != "cursor_ahead" {
		t.Fatalf("cursor_ahead mapped to %q", got)
	}
	if got := wireResetReason(events.ResumeGapReason("future_reason")); got == "" {
		t.Fatalf("an unknown domain reason must map to a non-empty generic reset value")
	}
}
