package main

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// TestSyncSessionBeads_ClosedWorkScopedRowIsNotRecreated: a work-scoped row
// that planning resolved into desired state, here its pending create, is not
// a create request. When a close wins before sync's fresh read, sync leaves
// it closed and mints no replacement under its name, as for a manual row
// (internal/session/AGENTS.md "Manual Close During Reconciliation").
func TestSyncSessionBeads_ClosedWorkScopedRowIsNotRecreated(t *testing.T) {
	store := beads.NewMemStore()
	now := time.Now().UTC()
	clk := &clock.Fake{Time: now}
	sp := runtime.NewFake()
	cfg := workerCity(3)
	city := t.TempDir()
	row, err := store.Create(beads.Bead{
		Title: workScopedName, Type: sessionBeadType, Labels: []string{sessionBeadLabel, "template:worker"},
		Metadata: session.WorkScopedCreateMetadata(map[string]string{
			"template": "worker", "session_name": workScopedName, "agent_name": workScopedName,
			"state": "creating", "pending_create_claim": "true",
			"pending_create_started_at": now.Format(time.RFC3339), "generation": "1",
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	desired := buildDesiredState("test-city", city, now, cfg, sp, store, &stderr).State
	if _, ok := desired[workScopedName]; !ok {
		t.Fatalf("work-scoped pending create %q missing from desired state %v; stderr=%s", workScopedName, mapKeys(desired), stderr.String())
	}
	// Planning saw the open row. The close then wins before sync reads the
	// store again.
	snapshot := newSessionBeadSnapshot([]beads.Bead{row})
	manager := session.NewManagerWithOptions(beadstest.Sessions(store), sp, session.WithCityPath(city))
	if _, err := manager.CloseDetailed(context.Background(), testOperatorIn(t, city), row.ID); err != nil {
		t.Fatalf("close work-scoped session: %v", err)
	}
	for tick := range 2 {
		index, updated := syncSessionBeadsWithSnapshot(store, desired, sp, allConfiguredDS(desired), cfg, clk, &stderr, snapshot)
		if len(index) != 0 {
			t.Fatalf("tick %d recreated a closed work-scoped session: %v", tick, index)
		}
		snapshot = updated
	}
	rows, err := store.List(beads.ListQuery{Type: sessionBeadType, IncludeClosed: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ID != row.ID || rows[0].Status != "closed" {
		t.Fatalf("the close must stay terminal with no successor: %+v; stderr=%s", rows, stderr.String())
	}
}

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
