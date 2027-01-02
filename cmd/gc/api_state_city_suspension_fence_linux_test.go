package main

import (
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/testutil"
)

// TestControllerStateCitySuspensionDoesNotHoldPublicationAcrossFence pins that
// an API city suspend queued on the suspension fence (held while the
// controller stops a scope's store) does not stall other API config edits:
// the city toggle publishes nothing, so it takes no publication lock.
func TestControllerStateCitySuspensionDoesNotHoldPublicationAcrossFence(t *testing.T) {
	cs, tomlPath := newControllerStateMutationHarness(t)
	releaseFence, err := suspensionstate.Fence(cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	var running sync.WaitGroup
	t.Cleanup(func() {
		releaseFence()
		running.Wait()
	})

	suspendDone := make(chan error, 1)
	running.Go(func() { suspendDone <- cs.SuspendCity() })
	testutil.AwaitFlockWaiters(t, suspensionstate.FenceFile(cs.cityPath), 1)

	editDone := make(chan error, 1)
	running.Go(func() { editDone <- cs.SuspendAgent("rig1/worker") })
	select {
	case err := <-editDone:
		if err != nil {
			t.Fatalf("agent suspend: %v", err)
		}
	case <-time.After(hangBudget):
		t.Fatal("agent suspend stalled behind a city suspend queued on the suspension fence")
	}
	select {
	case err := <-suspendDone:
		t.Fatalf("city suspend returned %v while another holder owned the suspension fence", err)
	default:
	}
	cfg, err := config.Load(fsys.OSFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Agents) != 1 || !cfg.Agents[0].Suspended {
		t.Fatalf("agents after the edit = %+v, want rig1/worker suspended", cfg.Agents)
	}

	releaseFence()
	select {
	case err := <-suspendDone:
		if err != nil {
			t.Fatalf("city suspend: %v", err)
		}
	case <-time.After(hangBudget):
		t.Fatal("city suspend did not finish after the suspension fence was released")
	}
	st, err := suspensionstate.Load(fsys.OSFS{}, cs.cityPath)
	if err != nil {
		t.Fatal(err)
	}
	if !suspensionstate.IsCitySuspended(st) {
		t.Fatal("city suspend did not land after the fence was released")
	}
}
