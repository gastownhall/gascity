//go:build integration

package main

import (
	"io"
	"slices"
	"testing"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// TestControlReadyScanReadsARealDoltLedgerOnlyAfterAWrite runs the readiness
// scan against the default city shape for real: a managed Dolt server, the
// pinned bd, and the working-set hash read over gc's own connection. It is the
// proof the unit tests cannot give, because they stand a counter in for the
// database: that the hash holds still while nothing is written, a `bd ready`
// included, and that it moves with every write bd makes from a process of its
// own, to the durable tables and to the ephemeral (dolt_ignore'd) ones alike.
func TestControlReadyScanReadsARealDoltLedgerOnlyAfterAWrite(t *testing.T) {
	city := newManagedDoltWindowCity(t)
	if err := ensureBeadsProvider(city.cityPath); err != nil {
		t.Fatalf("starting the city's provider: %v", err)
	}
	pid := managedDoltRuntimePID(t, city.cityPath, city.port)
	if pid == 0 {
		t.Fatal("the provider started no managed Dolt")
	}
	t.Cleanup(func() {
		_ = shutdownBeadsProvider(city.cityPath)
		cleanupManagedDoltTestPID(t, pid)
	})
	prevIdle := controlReadyIdle
	controlReadyIdle = &controlReadyIdleMemo{}
	t.Cleanup(func() { controlReadyIdle = prevIdle })

	token := func(when string) string {
		t.Helper()
		ledger, err := controlReadyScopeLedger(city.cityPath, city.cityPath)
		if err != nil {
			t.Fatalf("controlReadyScopeLedger %s: %v; want the city's database", when, err)
		}
		got, err := controlReadyLedgerToken(ledger)
		if err != nil || got == "" {
			t.Fatalf("controlReadyLedgerToken %s = %q, %v; want the working-set hash of the city's database", when, got, err)
		}
		return got
	}
	// scan runs one readiness scan, and checks its queue and the bd processes
	// it started.
	scan := func(when string, wantBdReads int64, want ...string) {
		t.Helper()
		before := snapshotControlBdCalls()
		got := scanControlReadyIDs(t, city.cityPath)
		calls := snapshotControlBdCalls().since(before)
		if !slices.Equal(got, want) {
			t.Fatalf("queue %s = %v, want %v", when, got, want)
		}
		if calls.reads != wantBdReads || calls.writes != 0 {
			t.Fatalf("the scan %s ran %d bd reads and %d bd writes, want %d reads and no write", when, calls.reads, calls.writes, wantBdReads)
		}
	}

	atRest := token("before the first scan")
	scan("of a ledger not read yet", 1)
	scan("of the unchanged ledger", 0)
	scan("of the unchanged ledger, again", 0)
	if got := token("after three scans"); got != atRest {
		t.Fatalf("the working-set hash moved from %s to %s with nothing written: `bd ready` itself changes the database", atRest, got)
	}

	// A worker's writes: bd, in a process of its own, as an agent's `bd` runs.
	cfg, _ := loadCityConfig(city.cityPath, io.Discard)
	worker, err := openControlStoreAtForCity(city.cityPath, city.cityPath, cfg)
	if err != nil {
		t.Fatalf("opening the city's store as a worker's bd would: %v", err)
	}
	t.Cleanup(func() { _ = closeBeadStoreHandle(worker) })

	if _, err := worker.Create(beads.Bead{Title: "another agent's work", Type: "task", Assignee: "worker"}); err != nil {
		t.Fatalf("bd create of a durable bead: %v", err)
	}
	afterDurable := token("after a durable write")
	if afterDurable == atRest {
		t.Fatalf("the working-set hash is still %s after bd created a durable bead", atRest)
	}
	scan("after a write that is not this dispatcher's", 1)
	scan("of the ledger unchanged since that write", 0)

	control, err := worker.Create(beads.Bead{
		Title:     "a control bead a workflow just made ready",
		Type:      "task",
		Ephemeral: true,
		Metadata: map[string]string{
			beadmeta.RoutedToMetadataKey: freshnessControlTarget,
			beadmeta.KindMetadataKey:     beadmeta.KindScopeCheck,
		},
	})
	if err != nil {
		t.Fatalf("bd create of an ephemeral control bead: %v", err)
	}
	if got := token("after an ephemeral write"); got == afterDurable {
		t.Fatalf("the working-set hash is still %s after bd created an ephemeral bead: a write to a dolt_ignore'd table does not move it", afterDurable)
	}
	scan("after the control bead was created", 1, control.ID)
	scan("with the control bead still ready", 1, control.ID)

	if err := worker.Close(control.ID); err != nil {
		t.Fatalf("bd close of the control bead: %v", err)
	}
	scan("after the control bead closed", 1)
	scan("of the ledger unchanged since that close", 0)
}
