package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// TestExactLegRawOpenDropsBlockedRows pins that an exact leg's raw open keeps
// only rows whose status is exactly "open": a non-Live Status "open" cache
// list returns the open set, and its blocked rows are parked, never demand.
func TestExactLegRawOpenDropsBlockedRows(t *testing.T) {
	rows := []beads.Bead{
		{ID: "gc-open", Status: "open"},
		{ID: "gc-blocked", Status: "blocked"},
	}
	got := exactLegRawOpen(rows, time.Now())
	if len(got) != 1 || got[0].ID != "gc-open" {
		t.Fatalf("exactLegRawOpen = %+v, want only gc-open", got)
	}
}

// TestLiveOpenCandidatesSingleIDSkipsBlocked pins that the single-candidate
// re-verify, a Live Get that cannot filter by status, drops a bead bd reports
// blocked instead of handing it to route recovery as raw open.
func TestLiveOpenCandidatesSingleIDSkipsBlocked(t *testing.T) {
	runner := func(_, name string, args ...string) ([]byte, error) {
		command := name + " " + strings.Join(args, " ")
		if command != "bd show --json gc-blocked" {
			return nil, fmt.Errorf("unexpected command: %s", command)
		}
		return []byte(`[{"id":"gc-blocked","title":"parked","status":"blocked","issue_type":"task","created_at":"2025-01-15T10:30:00Z","metadata":{"gc.run_target":"worker"}}]`), nil
	}
	store := beads.NewBdStore(t.TempDir(), runner)

	rows, reads, err := liveOpenCandidates(store, []string{"gc-blocked"})
	if err != nil {
		t.Fatalf("liveOpenCandidates: %v", err)
	}
	if reads != 1 {
		t.Fatalf("reads = %d, want 1", reads)
	}
	if len(rows) != 0 {
		t.Fatalf("liveOpenCandidates = %+v, want the blocked bead dropped", rows)
	}
}
