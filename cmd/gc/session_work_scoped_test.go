package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// TestWorkScopedRowIsNotLegacyManual (AC-1): a multi-session ephemeral row
// with no pool markers reads as a legacy manual session only while it lacks
// the work_scoped marker; both the bead and the Info predicate agree.
func TestWorkScopedRowIsNotLegacyManual(t *testing.T) {
	cfgAgent := &config.Agent{Name: "worker"}
	if !cfgAgent.SupportsMultipleSessions() {
		t.Fatal("fixture agent must be multi-session")
	}
	for _, c := range []struct {
		name       string
		meta       map[string]string
		wantManual bool
	}{
		{name: "pre-backfill ephemeral row", meta: map[string]string{"session_origin": "ephemeral"}, wantManual: true},
		{name: "work-scoped row", meta: session.WorkScopedCreateMetadata(map[string]string{}), wantManual: false},
	} {
		b := beads.Bead{ID: "gc-1", Type: session.BeadType, Metadata: c.meta}
		if got := isLegacyManualSessionBeadForAgent(b, cfgAgent); got != c.wantManual {
			t.Errorf("%s: isLegacyManualSessionBeadForAgent = %v, want %v", c.name, got, c.wantManual)
		}
		if got := isManualSessionInfoForAgent(sessionInfoFromBead(b), cfgAgent); got != c.wantManual {
			t.Errorf("%s: isManualSessionInfoForAgent = %v, want %v", c.name, got, c.wantManual)
		}
	}
}
