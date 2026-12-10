package api

import (
	"testing"

	"github.com/gastownhall/gascity/internal/events"
)

// Every domain resume-gap reason maps onto a wire reason, so a new reason
// cannot reach a stream without a stream_reset frame to carry it.
func TestStreamResetReasonMapping(t *testing.T) {
	for _, reason := range events.ResumeGapReasons {
		got, err := streamResetReason(reason)
		if err != nil {
			t.Fatalf("streamResetReason(%q): %v", reason, err)
		}
		if got != string(reason) {
			t.Fatalf("streamResetReason(%q) = %q, want the domain reason on the wire", reason, got)
		}
	}
	if _, err := streamResetReason("no_such_reason"); err == nil {
		t.Fatal("streamResetReason accepted an unknown reason")
	}
}
