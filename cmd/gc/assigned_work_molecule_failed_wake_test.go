package main

import (
	"io"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// An OPEN step of a workflow whose instantiation aborted partway
// (molecule_failed, ga-68bpqu) is never served by its assignee's hook
// (isFailedPartialMoleculeHookCandidate), so the controller must not wake or
// keep awake a session for it, and a drain past it is not a strand. An
// in_progress failed bead is a claimed ownership fact and keeps its owner
// awake, the same scope assignedOpenWorkHeld takes for dispatch holds.

func failedMoleculeMetadata() map[string]string {
	return map[string]string{beadmeta.MoleculeFailedMetadataKey: "true", beadmeta.InstantiatingMetadataKey: ""}
}

// TestFailedMoleculeHookCandidateAgreesWithWakeGate pins the hook's serve
// filter, desired-state wake readiness (markReadyAssigned) and drain-ack
// claimability (openAssignedRowProvablyNonClaimable) to one answer per row.
func TestFailedMoleculeHookCandidateAgreesWithWakeGate(t *testing.T) {
	cases := []struct {
		name          string
		status        string
		failed        string
		wantHidden    bool
		checkDrainAck bool
	}{
		{name: "open failed", status: "open", failed: "true", wantHidden: true, checkDrainAck: true},
		{name: "open healthy", status: "open", failed: "", wantHidden: false, checkDrainAck: true},
		{name: "open molecule_failed=false", status: "open", failed: "false", wantHidden: false, checkDrainAck: true},
		{name: "in_progress failed", status: "in_progress", failed: "true", wantHidden: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := beads.NewMemStore()
			md := map[string]string{}
			if tc.failed != "" {
				md[beadmeta.MoleculeFailedMetadataKey] = tc.failed
			}
			b, err := store.Create(beads.Bead{Title: tc.name, Type: "task", Status: "open", Assignee: "olivia", Metadata: md})
			if err != nil {
				t.Fatal(err)
			}
			if tc.status != "open" {
				status := tc.status
				if err := store.Update(b.ID, beads.UpdateOpts{Status: &status}); err != nil {
					t.Fatal(err)
				}
				b.Status = status
			}
			item := map[string]any{"status": b.Status, "metadata": map[string]any{}}
			if tc.failed != "" {
				item["metadata"] = map[string]any{beadmeta.MoleculeFailedMetadataKey: tc.failed}
			}
			if hidden := isFailedPartialMoleculeHookCandidate(item); hidden != tc.wantHidden {
				t.Errorf("isFailedPartialMoleculeHookCandidate = %v, want %v", hidden, tc.wantHidden)
			}
			ready := map[string]bool{}
			markReadyAssigned(ready, b)
			if wakes := ready[b.ID]; wakes == tc.wantHidden {
				t.Errorf("markReadyAssigned marked=%v, hook hides=%v; the wake gate must count exactly what the hook serves", wakes, tc.wantHidden)
			}
			if !tc.checkDrainAck {
				return
			}
			nonClaimable, err := openAssignedRowProvablyNonClaimable(store, b, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if nonClaimable != tc.wantHidden {
				t.Errorf("openAssignedRowProvablyNonClaimable = %v, want %v", nonClaimable, tc.wantHidden)
			}
		})
	}
}

func TestBuildDesiredState_OnDemandNamedSession_FailedMoleculeOpenWorkIsNotWakeDemand(t *testing.T) {
	store := beads.NewMemStore()
	failed, err := store.Create(beads.Bead{Title: "step of an aborted pour", Type: "task", Status: "open", Assignee: "olivia", Metadata: failedMoleculeMetadata()})
	if err != nil {
		t.Fatal(err)
	}
	ds := buildDesiredState("test-city", t.TempDir(), time.Now().UTC(), heldAssignedOpenWorkCity(), runtime.NewFake(), store, io.Discard)
	if ds.NamedSessionDemand["olivia"] {
		t.Fatal("NamedSessionDemand[olivia] = true for an open molecule_failed bead; the hook never serves it, so waking for it is a wake/drain loop")
	}
	for key, ready := range ds.ReadyAssigned {
		if key.ID == failed.ID && ready {
			t.Fatalf("ReadyAssigned[%+v] = true for molecule_failed bead %s", key, failed.ID)
		}
	}
}

func TestBuildDesiredState_OnDemandNamedSession_FailedMoleculeInProgressWorkKeepsDemand(t *testing.T) {
	store := beads.NewMemStore()
	b, err := store.Create(beads.Bead{Title: "claimed step of an aborted pour", Type: "task", Status: "open", Assignee: "olivia", Metadata: failedMoleculeMetadata()})
	if err != nil {
		t.Fatal(err)
	}
	inProgress := "in_progress"
	if err := store.Update(b.ID, beads.UpdateOpts{Status: &inProgress}); err != nil {
		t.Fatal(err)
	}
	ds := buildDesiredState("test-city", t.TempDir(), time.Now().UTC(), heldAssignedOpenWorkCity(), runtime.NewFake(), store, io.Discard)
	if !ds.NamedSessionDemand["olivia"] {
		t.Fatal("NamedSessionDemand[olivia] = false for in_progress molecule_failed work; its claimant still owns it")
	}
}

func TestSessionHasAwakeAssignedWork_FailedMoleculeOpenWorkIsNotAwakeDemand(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{Title: "failed", Type: "task", Status: "open", Assignee: "olivia", Metadata: failedMoleculeMetadata()}); err != nil {
		t.Fatal(err)
	}
	has, err := sessionHasAwakeAssignedWorkInStoreByIdentifiers(store, []string{"olivia"})
	if err != nil {
		t.Fatal(err)
	}
	if has {
		t.Fatal("sessionHasAwakeAssignedWorkInStoreByIdentifiers = true for open molecule_failed work only")
	}
}

func TestDrainAckOpenArm_FailedMoleculeOpenWorkIsProvablyNonClaimable(t *testing.T) {
	store := beads.NewMemStore()
	if _, err := store.Create(beads.Bead{Title: "failed", Type: "task", Status: "open", Assignee: "olivia", Metadata: failedMoleculeMetadata()}); err != nil {
		t.Fatal(err)
	}
	got, found, err := firstOpenClaimableAssignedWorkBeadForReachableStore(testSeatWork("", nil, store, nil), sessionpkg.Info{ID: "olivia"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if found {
		t.Fatalf("drain-ack open arm reported molecule_failed bead %s as claimable; draining past it is correct pull", got.ID)
	}
}
