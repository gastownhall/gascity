package main

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// blockedPoolCity is the confirmed-orphan fixture: one pool lane, no live
// sessions, so only the lane's own gates stand between a claim and its release.
func blockedPoolCity() *config.City {
	return &config.City{
		Workspace: config.Workspace{Name: "blocked-pool-town"},
		Agents:    []config.Agent{{Name: "worker", MinActiveSessions: intPtr(0), MaxActiveSessions: intPtr(2)}},
	}
}

// The confirmed-orphan lane has no pre-filter of its own, so a blocked claim
// an orphaned seat holds reaches the release verb directly: the tie-break
// that unblocks the orphan close also gives back the seat's blocked work,
// keeping the hold.
func TestReleaseConfirmedOrphanSessionWork_ReleasesBlockedClaimHeldByOrphanedSeat(t *testing.T) {
	seat := "blocked-pool-town--worker-1"
	store := fencedMemStore(t)
	claim := createWork(t, store, "blocked", seat, map[string]string{beadmeta.RoutedToMetadataKey: "worker"})
	info := seedSessionInfo(beads.Bead{
		ID: "gcs-1", Status: "open",
		Metadata: map[string]string{"template": "worker", "session_name": seat, "state": "asleep", "pool_managed": "true"},
	})

	released := releaseConfirmedOrphanSessionWork(blockedPoolCity(), store, nil, []beads.Bead{claim}, nil, info)
	if len(released) != 1 || released[0].ID != claim.ID || !released[0].Blocked {
		t.Fatalf("released = %+v, want the blocked claim %s, marked blocked for its event and log line", released, claim.ID)
	}

	got, err := store.Get(claim.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Assignee != "" || got.Status != "blocked" {
		t.Fatalf("blocked claim of the orphaned seat: status=%q assignee=%q; want the blocked hold kept and the holder cleared", got.Status, got.Assignee)
	}
}
