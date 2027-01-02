package main

import (
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
)

// A close lands over blocked claims like any other: it gives the served one
// back (keeping its blocked hold), keeps the unserved ones on the closed row
// stamped as stranded, and raises session.stranded_claims on them, again on
// D6's cadence: the detector reads a stamped claim its store records blocked
// as still stranded, as it reads an open one.
func TestCloseKeepsBlockedClaimStrandedAndAlerted(t *testing.T) {
	now := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	c := newStrandCity(t, "blocked", nil)
	sw := c.sw()
	if !closeBead(c.store, sw, c.info(), "orphaned", now, io.Discard) {
		t.Fatal("the close refused over claims no lane serves")
	}

	served, err := c.store.Get(c.claim["served"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if served.Assignee != "" || served.Status != "blocked" {
		t.Fatalf("served blocked claim: status=%q assignee=%q; want released with the blocked hold kept", served.Status, served.Assignee)
	}
	unserved, err := c.store.Get(c.claim["unserved route"].ID)
	if err != nil {
		t.Fatal(err)
	}
	if unserved.Assignee != c.seat.ID || unserved.Status != "blocked" {
		t.Fatalf("unserved blocked claim: status=%q assignee=%q; want it kept blocked with the seat", unserved.Status, unserved.Assignee)
	}
	if unserved.Metadata[beadmeta.StrandedMetadataKey] != "true" ||
		unserved.Metadata[beadmeta.StrandedSessionMetadataKey] != c.seat.ID ||
		unserved.Metadata[beadmeta.StrandedAssigneeMetadataKey] != c.seat.ID {
		t.Fatalf("stranded stamps = %q/%q/%q, want the claim stamped stranded on the closed seat",
			unserved.Metadata[beadmeta.StrandedMetadataKey], unserved.Metadata[beadmeta.StrandedSessionMetadataKey], unserved.Metadata[beadmeta.StrandedAssigneeMetadataKey])
	}
	c.assertAlerted(t, "orphaned", 1)

	detect := func(at time.Time) {
		t.Helper()
		detectStrandedClaims(testWorkLegs(c.path, c.cfg, c.store, nil), c.store, nil, sw.alerts, at)
	}
	detect(now) // starts the detector's clock: it scans one interval in
	c.assertAlerted(t, "orphaned", 1)
	detect(now.Add(strandedRealertEvery))
	c.assertAlerted(t, "orphaned", 2)
	if _, ok := sw.alerts.episodes[c.seat.ID]; !ok {
		t.Fatalf("episodes = %v, want the seat's episode kept while its blocked claims stay stranded", sw.alerts.episodes)
	}
}
