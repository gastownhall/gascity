package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/runtime"
)

// setupConvergenceRuntime creates a CityRuntime with a MemStore and
// convergence handler initialized, suitable for integration tests.
// No socket is started — tests interact via handleConvergenceRequest
// or the convergenceReqCh channel.
func setupConvergenceRuntime(t *testing.T) (*CityRuntime, *beads.MemStore) {
	t.Helper()

	store := beads.NewMemStore()
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
	}
	sp := runtime.NewFake()
	convergenceReqCh := make(chan convergenceRequest, 16)

	cr := &CityRuntime{
		cityPath: t.TempDir(),
		cityName: "test",
		cfg:      cfg,
		sp:       sp,
		buildFn: func(_ *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
			return DesiredStateResult{}
		},
		rec:                 events.Discard,
		convergenceReqCh:    convergenceReqCh,
		standaloneCityStore: store,
		logPrefix:           "gc test",
		stdout:              &bytes.Buffer{},
		stderr:              &bytes.Buffer{},
	}

	// Initialize the city/HQ convergence scope (mimics initConvergenceHandler).
	cr.convScopes = map[string]*convergenceScope{
		"": cr.newConvergenceScope("", store, cr.cityPath, []string{sharedTestFormulaDir}, false),
	}

	return cr, store
}

// hqScope returns the city/HQ convergence scope from a test runtime,
// failing the test if convergence was not initialized.
func hqScope(t *testing.T, cr *CityRuntime) *convergenceScope {
	t.Helper()
	scope := cr.convScopes[""]
	if scope == nil {
		t.Fatal("city/HQ convergence scope not initialized")
	}
	return scope
}

// addConvergenceRigScope attaches a rig-scoped convergence scope backed by
// the given store, mimicking initConvergenceHandler's per-rig wiring.
func addConvergenceRigScope(cr *CityRuntime, rig string, store beads.Store) *convergenceScope {
	return addConvergenceRigScopeAt(cr, rig, store, filepath.Join(cr.cityPath, "rigs", rig))
}

func addConvergenceRigScopeAt(cr *CityRuntime, rig string, store beads.Store, storePath string) *convergenceScope {
	scope := cr.newConvergenceScope(rig, store, storePath, []string{sharedTestFormulaDir}, false)
	cr.convScopes[rig] = scope
	if cr.cfg != nil {
		found := false
		for i := range cr.cfg.Rigs {
			if cr.cfg.Rigs[i].Name == rig {
				found = true
				break
			}
		}
		if !found {
			cr.cfg.Rigs = append(cr.cfg.Rigs, config.Rig{Name: rig, Path: storePath})
		}
	}
	return scope
}

type convergenceListErrorStore struct {
	beads.Store
	err error
}

func (s convergenceListErrorStore) List(beads.ListQuery) ([]beads.Bead, error) {
	return nil, s.err
}

type getPanicStore struct {
	beads.Store
}

func (s getPanicStore) Get(string) (beads.Bead, error) {
	panic("injected convergence store get panic")
}

// sendAndReceive sends a convergence request via handleConvergenceRequest
// and returns the reply.
func sendAndReceive(t *testing.T, cr *CityRuntime, req convergenceRequest) convergenceReply {
	t.Helper()
	return cr.handleConvergenceRequest(context.Background(), req)
}

// --- Channel-level tests ---

func TestConvergence_CreateReply(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	reply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "3",
		},
	})
	if reply.Error != "" {
		t.Fatalf("unexpected error: %s", reply.Error)
	}

	var result convergence.CreateResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("unmarshaling result: %v", err)
	}
	if result.BeadID == "" {
		t.Error("expected non-empty bead ID")
	}
	if result.FirstWispID == "" {
		t.Error("expected non-empty first wisp ID")
	}
}

func TestConvergence_StopCommand(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	// Create a loop first.
	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling create result: %v", err)
	}

	// Stop the loop.
	stopReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "stop",
		BeadID:  created.BeadID,
		User:    "test-operator",
	})
	if stopReply.Error != "" {
		t.Fatalf("stop error: %s", stopReply.Error)
	}

	// Verify state is terminated.
	meta, err := hqScope(t, cr).handler.Store.GetMetadata(created.BeadID)
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	if meta[convergence.FieldState] != convergence.StateTerminated {
		t.Errorf("state = %q, want %q", meta[convergence.FieldState], convergence.StateTerminated)
	}
}

func TestConvergence_UnknownCommand(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	reply := sendAndReceive(t, cr, convergenceRequest{
		Command: "bogus",
	})
	if reply.Error == "" {
		t.Fatal("expected error for unknown command")
	}
}

func TestConvergence_PanicRecovery(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	// Clear convScopes so handleConvergenceRequest hits the
	// "convergence not available" guard for "approve".
	savedScopes := cr.convScopes
	cr.convScopes = nil

	reply := cr.safeHandleConvergenceRequest(context.Background(), convergenceRequest{
		Command: "approve",
		BeadID:  "nonexistent",
	})
	// safeHandleConvergenceRequest should return error, not panic.
	if reply.Error == "" {
		t.Error("expected error reply when convergence is unavailable")
	}

	cr.convScopes = savedScopes
}

func TestConvergence_TickProcessesClosedWisp(t *testing.T) {
	cr, store := setupConvergenceRuntime(t)

	// Create a convergence loop.
	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}

	// Populate the active index so convergenceTick works.
	adapter := hqScope(t, cr).adapter
	if err := adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}

	// Close the active wisp to simulate it finishing.
	if err := store.Close(created.FirstWispID); err != nil {
		t.Fatalf("closing wisp: %v", err)
	}

	// Run convergenceTick — it should detect the closed wisp and process it.
	cr.convergenceTick(context.Background())

	// After processing, active_wisp should have changed (iterated to next wisp
	// or terminated, depending on gate mode — manual mode transitions to waiting_manual).
	meta, _ := hqScope(t, cr).handler.Store.GetMetadata(created.BeadID)
	state := meta[convergence.FieldState]
	// With manual gate mode, closing a wisp transitions to waiting_manual.
	if state != convergence.StateWaitingManual {
		t.Errorf("state after tick = %q, want %q", state, convergence.StateWaitingManual)
	}
}

func TestConvergence_TickRecoversMissingActiveWisp(t *testing.T) {
	cr, store := setupConvergenceRuntime(t)

	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}

	adapter := hqScope(t, cr).adapter
	if err := adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}

	if err := store.Delete(created.FirstWispID); err != nil {
		t.Fatalf("deleting wisp: %v", err)
	}

	cr.convergenceTick(context.Background())

	meta, err := hqScope(t, cr).handler.Store.GetMetadata(created.BeadID)
	if err != nil {
		t.Fatalf("GetMetadata: %v", err)
	}
	if meta[convergence.FieldActiveWisp] == "" {
		t.Fatal("active_wisp should be repaired after tick recovery")
	}
	if meta[convergence.FieldActiveWisp] == created.FirstWispID {
		t.Fatalf("active_wisp = %q, want replacement wisp", meta[convergence.FieldActiveWisp])
	}
	if _, err := store.Get(meta[convergence.FieldActiveWisp]); err != nil {
		t.Fatalf("repaired active_wisp %q should exist: %v", meta[convergence.FieldActiveWisp], err)
	}
}

func TestConvergence_StartupReconcile(t *testing.T) {
	cr, store := setupConvergenceRuntime(t)

	// Create a convergence bead that looks like it was interrupted mid-creation.
	b, err := store.Create(beads.Bead{
		Title:  "interrupted",
		Type:   "convergence",
		Status: "in_progress",
	})
	if err != nil {
		t.Fatalf("creating bead: %v", err)
	}
	if err := store.SetMetadata(b.ID, convergence.FieldState, convergence.StateCreating); err != nil {
		t.Fatalf("setting state: %v", err)
	}

	// Run startup reconcile.
	cr.convergenceStartupReconcile(context.Background())

	// The bead should now be terminated and closed.
	updated, err := store.Get(b.ID)
	if err != nil {
		t.Fatalf("getting bead: %v", err)
	}
	if updated.Status != "closed" {
		t.Errorf("bead status = %q, want %q", updated.Status, "closed")
	}
	if updated.Metadata[convergence.FieldState] != convergence.StateTerminated {
		t.Errorf("state = %q, want %q", updated.Metadata[convergence.FieldState], convergence.StateTerminated)
	}

	// The active index should be populated after startup reconcile.
	adapter := hqScope(t, cr).adapter
	if adapter.activeIndex == nil {
		t.Error("active index should be populated after startup reconcile")
	}
}

// --- Rig-scoped convergence tests (issue #2357) ---

func TestConvergence_CreateRoutesToRigStore(t *testing.T) {
	cr, cityStore := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	addConvergenceRigScope(cr, "gascity-prod", rigStore)

	reply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "3",
			"rig":            "gascity-prod",
		},
	})
	if reply.Error != "" {
		t.Fatalf("unexpected error: %s", reply.Error)
	}
	var result convergence.CreateResult
	if err := json.Unmarshal(reply.Result, &result); err != nil {
		t.Fatalf("unmarshaling result: %v", err)
	}

	// The convergence bead must land in the rig store, not city/HQ.
	if _, err := rigStore.Get(result.BeadID); err != nil {
		t.Errorf("convergence bead %q not found in rig store: %v", result.BeadID, err)
	}
	if _, err := cityStore.Get(result.BeadID); err == nil {
		t.Errorf("convergence bead %q leaked into the city/HQ store", result.BeadID)
	}

	// The bead records its owning rig for status/list and audit.
	bead, err := rigStore.Get(result.BeadID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if bead.Metadata[convergence.FieldRig] != "gascity-prod" {
		t.Errorf("rig metadata = %q, want %q", bead.Metadata[convergence.FieldRig], "gascity-prod")
	}
}

func TestConvergence_CreateUnknownRigErrors(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	reply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "3",
			"rig":            "no-such-rig",
		},
	})
	// An unknown --rig must fail loudly, not silently write to HQ.
	if reply.Error == "" {
		t.Fatal("expected error for unknown rig, got success")
	}
	if !strings.Contains(reply.Error, "no-such-rig") {
		t.Errorf("error = %q, want it to name the unknown rig", reply.Error)
	}
}

func TestConvergence_TickDrivesRigScopedLoop(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	rigScope := addConvergenceRigScope(cr, "gascity-prod", rigStore)

	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
			"rig":            "gascity-prod",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}

	// Populate the rig scope's active index so convergenceTick processes it.
	if err := rigScope.adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}

	// Close the active wisp to simulate it finishing.
	if err := rigStore.Close(created.FirstWispID); err != nil {
		t.Fatalf("closing wisp: %v", err)
	}

	// convergenceTick must iterate the rig scope, not just city/HQ — without
	// this the rig-scoped loop would be created but never driven.
	cr.convergenceTick(context.Background())

	bead, err := rigStore.Get(created.BeadID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if state := bead.Metadata[convergence.FieldState]; state != convergence.StateWaitingManual {
		t.Errorf("rig-scoped loop state after tick = %q, want %q", state, convergence.StateWaitingManual)
	}
}

func TestConvergence_StartupReconcileCoversRigScopes(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	rigScope := addConvergenceRigScope(cr, "data-rig", rigStore)

	// A convergence bead interrupted mid-creation in the rig store.
	b, err := rigStore.Create(beads.Bead{Title: "interrupted", Type: "convergence", Status: "in_progress"})
	if err != nil {
		t.Fatalf("creating bead: %v", err)
	}
	if err := rigStore.SetMetadata(b.ID, convergence.FieldState, convergence.StateCreating); err != nil {
		t.Fatalf("setting state: %v", err)
	}

	cr.convergenceStartupReconcile(context.Background())

	// The interrupted rig bead should be terminated and closed.
	updated, err := rigStore.Get(b.ID)
	if err != nil {
		t.Fatalf("getting bead: %v", err)
	}
	if updated.Status != "closed" {
		t.Errorf("rig bead status = %q, want closed", updated.Status)
	}
	// Both scopes' active indexes must be populated.
	if rigScope.adapter.activeIndex == nil {
		t.Error("rig scope active index should be populated after startup reconcile")
	}
	if hqScope(t, cr).adapter.activeIndex == nil {
		t.Error("city scope active index should be populated after startup reconcile")
	}
}

func TestConvergence_GateConditionUsesRigStorePath(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	rigPath := filepath.Join(cr.cityPath, "rigs", "gascity-prod")
	if err := os.MkdirAll(rigPath, 0o755); err != nil {
		t.Fatalf("creating rig path: %v", err)
	}
	rigScope := addConvergenceRigScopeAt(cr, "gascity-prod", rigStore, rigPath)

	outputPath := filepath.Join(t.TempDir(), "beads-dir.txt")
	scriptPath := filepath.Join(t.TempDir(), "gate.sh")
	script := "#!/bin/sh\nprintf '%s' \"$BEADS_DIR\" > " + strconv.Quote(outputPath) + "\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatalf("writing gate script: %v", err)
	}

	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "2",
			"gate_mode":      convergence.GateModeCondition,
			"gate_condition": scriptPath,
			"rig":            "gascity-prod",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}
	if err := rigScope.adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}
	if err := rigStore.Close(created.FirstWispID); err != nil {
		t.Fatalf("closing wisp: %v", err)
	}

	cr.convergenceTick(context.Background())

	data, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatalf("reading gate output: %v", err)
	}
	if got, want := string(data), filepath.Join(rigPath, ".beads"); got != want {
		t.Fatalf("BEADS_DIR = %q, want %q", got, want)
	}
}

func TestConvergence_TickIsolatesPanickingScope(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	cr.convScopes[""] = cr.newConvergenceScope("", getPanicStore{Store: beads.NewMemStore()}, cr.cityPath, []string{sharedTestFormulaDir}, false)
	hqScope(t, cr).adapter.activeIndex = map[string]string{"panic-root": "test-agent"}

	rigStore := beads.NewMemStore()
	rigScope := addConvergenceRigScope(cr, "healthy-rig", rigStore)
	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
			"rig":            "healthy-rig",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}
	if err := rigScope.adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}
	if err := rigStore.Close(created.FirstWispID); err != nil {
		t.Fatalf("closing wisp: %v", err)
	}

	cr.convergenceTick(context.Background())

	bead, err := rigStore.Get(created.BeadID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if state := bead.Metadata[convergence.FieldState]; state != convergence.StateWaitingManual {
		t.Fatalf("healthy rig state = %q, want %q", state, convergence.StateWaitingManual)
	}
}

func TestConvergence_StartupReconcileMarksFailedScopeComplete(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	cr.convScopes[""] = cr.newConvergenceScope("", convergenceListErrorStore{
		Store: beads.NewMemStore(),
		err:   errors.New("injected list failure"),
	}, cr.cityPath, []string{sharedTestFormulaDir}, false)

	rigStore := beads.NewMemStore()
	rigScope := addConvergenceRigScope(cr, "healthy-rig", rigStore)
	b, err := rigStore.Create(beads.Bead{Title: "interrupted", Type: "convergence", Status: "in_progress"})
	if err != nil {
		t.Fatalf("creating bead: %v", err)
	}
	if err := rigStore.SetMetadata(b.ID, convergence.FieldState, convergence.StateCreating); err != nil {
		t.Fatalf("setting state: %v", err)
	}

	cr.convergenceStartupReconcile(context.Background())

	if !convergenceStartupComplete(cr) {
		t.Fatal("startup should be complete after isolating the failed scope")
	}
	if rigScope.adapter.activeIndex == nil {
		t.Fatal("healthy rig active index should be populated")
	}
	updated, err := rigStore.Get(b.ID)
	if err != nil {
		t.Fatalf("getting bead: %v", err)
	}
	if updated.Status != "closed" {
		t.Fatalf("healthy rig interrupted bead status = %q, want closed", updated.Status)
	}
}

func TestConvergence_StartupReconcileRetriesFailedScopeOnTick(t *testing.T) {
	cr, store := setupConvergenceRuntime(t)
	failing := convergenceListErrorStore{
		Store: store,
		err:   errors.New("injected list failure"),
	}
	// The startup list goes through the scope's adapter (the S4 scope filter
	// and relic leg live there), so the failure is injected under it.
	hqScope(t, cr).store = failing
	hqScope(t, cr).adapter.store = failing

	b, err := store.Create(beads.Bead{Title: "active", Type: "convergence", Status: "in_progress"})
	if err != nil {
		t.Fatalf("creating bead: %v", err)
	}
	for key, value := range map[string]string{
		convergence.FieldState:  convergence.StateActive,
		convergence.FieldTarget: "test-agent",
	} {
		if err := store.SetMetadata(b.ID, key, value); err != nil {
			t.Fatalf("setting %s: %v", key, err)
		}
	}

	cr.convergenceStartupReconcile(context.Background())

	if !convergenceStartupComplete(cr) {
		t.Fatal("startup should complete after isolating the failed scope")
	}
	scope := hqScope(t, cr)
	if !scope.needsStartupReconcile {
		t.Fatal("failed scope should remain eligible for later startup reconcile retry")
	}
	if _, ok := scope.adapter.activeIndex[b.ID]; ok {
		t.Fatal("failed startup reconcile should not make active bead visible until retry succeeds")
	}

	scope.store = store
	scope.adapter.store = store
	cr.convergenceTick(context.Background())

	if scope.needsStartupReconcile {
		t.Fatal("successful tick retry should clear startup reconcile retry marker")
	}
	if got := scope.adapter.activeIndex[b.ID]; got != "test-agent" {
		t.Fatalf("active index[%s] = %q, want test-agent", b.ID, got)
	}
}

func TestConvergenceScopeForRigUnboundAndUnknown(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T, cr *CityRuntime)
		wantError string
	}{
		{
			name: "unbound rig fails loud (#2357)",
			setup: func(t *testing.T, cr *CityRuntime) {
				t.Helper()
				cr.cfg.Rigs = []config.Rig{{Name: "prod"}}
			},
			wantError: "no bead store",
		},
		{
			name: "unregistered rig",
			setup: func(t *testing.T, cr *CityRuntime) {
				t.Helper()
				cr.cfg.Rigs = nil
			},
			wantError: "is not registered in this city",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cr, _ := setupConvergenceRuntime(t)
			tc.setup(t, cr)

			scope, err := cr.convergenceScopeForRig("prod")
			if err == nil {
				t.Fatal("expected error for unbound/unknown rig")
			}
			if scope != nil {
				t.Fatalf("scope = %#v, want nil", scope)
			}
			if !strings.Contains(err.Error(), tc.wantError) {
				t.Fatalf("error = %q, want diagnostic containing %q", err, tc.wantError)
			}
		})
	}
}

// TestConvergenceRebuildAddsRigScope proves the #2403 fix: a rig added by a
// config reload is picked up live by rebuildConvergenceHandler instead of
// requiring a controller restart. The new scope is marked
// needsStartupReconcile so the tick machinery populates its active index.
func TestConvergenceRebuildAddsRigScope(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	if _, err := cr.convergenceScopeForRig("prod"); err == nil {
		t.Fatal("prod scope should not exist before reload")
	}

	rigStore := beads.NewMemStore()
	rigPath := filepath.Join(cr.cityPath, "rigs", "prod")
	cr.cfg.Rigs = []config.Rig{{Name: "prod", Path: rigPath}}
	cr.standaloneRigStores = map[string]beads.Store{"prod": rigStore}

	cr.rebuildConvergenceHandler()

	scope, err := cr.convergenceScopeForRig("prod")
	if err != nil {
		t.Fatalf("prod scope missing after rebuild: %v", err)
	}
	if scope == nil {
		t.Fatal("prod scope nil after rebuild")
	}
	if !scope.needsStartupReconcile {
		t.Fatal("rebuilt scope should be marked needsStartupReconcile")
	}

	// The next tick reconciles and populates the new scope's active index.
	cr.convergenceTickScope(context.Background(), scope)
	if scope.needsStartupReconcile {
		t.Fatal("scope should be reconciled after a tick")
	}
	if scope.adapter.activeIndex == nil {
		t.Fatal("active index should be populated after a tick")
	}
}

// TestConvergenceRebuildDropsRemovedRigScope proves a rig removed by a
// config reload no longer resolves to a scope after rebuild.
func TestConvergenceRebuildDropsRemovedRigScope(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	rigPath := filepath.Join(cr.cityPath, "rigs", "prod")
	cr.cfg.Rigs = []config.Rig{{Name: "prod", Path: rigPath}}
	cr.standaloneRigStores = map[string]beads.Store{"prod": rigStore}
	cr.rebuildConvergenceHandler()
	if _, err := cr.convergenceScopeForRig("prod"); err != nil {
		t.Fatalf("prod scope should exist after first rebuild: %v", err)
	}

	// Remove the rig from config and rebuild.
	cr.cfg.Rigs = nil
	cr.standaloneRigStores = nil
	cr.rebuildConvergenceHandler()

	scope, err := cr.convergenceScopeForRig("prod")
	if err == nil {
		t.Fatal("prod scope should be gone after removal rebuild")
	}
	if scope != nil {
		t.Fatalf("scope = %#v, want nil", scope)
	}
	if !strings.Contains(err.Error(), "is not registered in this city") {
		t.Fatalf("error = %q, want not-registered diagnostic", err)
	}
}

func TestConvergence_LifecycleCommandsRouteToRigScope(t *testing.T) {
	commands := []struct {
		name      string
		wantState string
	}{
		{name: "stop", wantState: convergence.StateTerminated},
		{name: "approve", wantState: convergence.StateTerminated},
		{name: "iterate", wantState: convergence.StateActive},
	}

	for _, tc := range commands {
		t.Run(tc.name, func(t *testing.T) {
			cr, _ := setupConvergenceRuntime(t)
			rigStore := beads.NewMemStore()
			rigScope := addConvergenceRigScope(cr, "gascity-prod", rigStore)

			createReply := sendAndReceive(t, cr, convergenceRequest{
				Command: "create",
				Params: map[string]string{
					"formula":        "test-formula",
					"target":         "test-agent",
					"max_iterations": "5",
					"rig":            "gascity-prod",
				},
			})
			if createReply.Error != "" {
				t.Fatalf("create error: %s", createReply.Error)
			}
			var created convergence.CreateResult
			if err := json.Unmarshal(createReply.Result, &created); err != nil {
				t.Fatalf("unmarshaling: %v", err)
			}
			if tc.name == "approve" || tc.name == "iterate" {
				if err := rigScope.adapter.populateIndex(); err != nil {
					t.Fatalf("populateIndex: %v", err)
				}
				if err := rigStore.Close(created.FirstWispID); err != nil {
					t.Fatalf("closing wisp: %v", err)
				}
				cr.convergenceTick(context.Background())
			}

			noRigReply := sendAndReceive(t, cr, convergenceRequest{
				Command: tc.name,
				BeadID:  created.BeadID,
				User:    "test-operator",
			})
			if noRigReply.Error == "" {
				t.Fatalf("%s without --rig should not find the rig-scoped loop", tc.name)
			}

			reply := sendAndReceive(t, cr, convergenceRequest{
				Command: tc.name,
				BeadID:  created.BeadID,
				User:    "test-operator",
				Params:  map[string]string{"rig": "gascity-prod"},
			})
			if reply.Error != "" {
				t.Fatalf("%s error: %s", tc.name, reply.Error)
			}
			bead, err := rigStore.Get(created.BeadID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if state := bead.Metadata[convergence.FieldState]; state != tc.wantState {
				t.Fatalf("state after %s = %q, want %q", tc.name, state, tc.wantState)
			}
		})
	}
}

func TestConvergence_StopRoutesToRigScope(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	addConvergenceRigScope(cr, "gascity-prod", rigStore)

	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "5",
			"rig":            "gascity-prod",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}

	// Stopping without the rig param looks in city/HQ and cannot find the
	// rig-scoped bead — it must fail rather than affecting the wrong store.
	noRigReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "stop",
		BeadID:  created.BeadID,
		User:    "test-operator",
	})
	if noRigReply.Error == "" {
		t.Error("stop without --rig should not find the rig-scoped loop")
	}

	// With the rig param, stop routes to the rig scope and terminates it.
	stopReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "stop",
		BeadID:  created.BeadID,
		User:    "test-operator",
		Params:  map[string]string{"rig": "gascity-prod"},
	})
	if stopReply.Error != "" {
		t.Fatalf("stop error: %s", stopReply.Error)
	}
	bead, err := rigStore.Get(created.BeadID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if bead.Metadata[convergence.FieldState] != convergence.StateTerminated {
		t.Errorf("state = %q, want %q", bead.Metadata[convergence.FieldState], convergence.StateTerminated)
	}
}

func TestConvergence_RetryRoutesToRigScope(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)
	rigStore := beads.NewMemStore()
	addConvergenceRigScope(cr, "gascity-prod", rigStore)

	// Create a rig-scoped loop and stop it so it is terminated and retryable.
	createReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "create",
		Params: map[string]string{
			"formula": "test-formula", "target": "test-agent",
			"max_iterations": "5", "rig": "gascity-prod",
		},
	})
	if createReply.Error != "" {
		t.Fatalf("create error: %s", createReply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(createReply.Result, &created); err != nil {
		t.Fatalf("unmarshaling: %v", err)
	}
	stopReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "stop", BeadID: created.BeadID, User: "test-operator",
		Params: map[string]string{"rig": "gascity-prod"},
	})
	if stopReply.Error != "" {
		t.Fatalf("stop error: %s", stopReply.Error)
	}

	// Retry without --rig looks in city/HQ and cannot find the rig loop.
	noRigReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "retry", BeadID: created.BeadID,
	})
	if noRigReply.Error == "" {
		t.Error("retry without --rig should not find the rig-scoped loop")
	}

	// Retry with --rig routes to the rig scope; the new loop lands there.
	retryReply := sendAndReceive(t, cr, convergenceRequest{
		Command: "retry", BeadID: created.BeadID,
		Params: map[string]string{"rig": "gascity-prod"},
	})
	if retryReply.Error != "" {
		t.Fatalf("retry error: %s", retryReply.Error)
	}
	var retried convergence.RetryResult
	if err := json.Unmarshal(retryReply.Result, &retried); err != nil {
		t.Fatalf("unmarshaling retry result: %v", err)
	}
	bead, err := rigStore.Get(retried.NewBeadID)
	if err != nil {
		t.Fatalf("retry bead %q not found in rig store: %v", retried.NewBeadID, err)
	}
	if bead.Metadata[convergence.FieldRig] != "gascity-prod" {
		t.Errorf("retry bead rig = %q, want %q", bead.Metadata[convergence.FieldRig], "gascity-prod")
	}
}

func TestConvergence_EnqueueTimeout(t *testing.T) {
	cr, _ := setupConvergenceRuntime(t)

	// Fill the channel to capacity.
	for i := 0; i < cap(cr.convergenceReqCh); i++ {
		cr.convergenceReqCh <- convergenceRequest{
			Command: "create",
			replyCh: make(chan convergenceReply, 1),
		}
	}

	// Try to send one more — should not block (we use a select with timeout).
	done := make(chan bool, 1)
	go func() {
		select {
		case cr.convergenceReqCh <- convergenceRequest{
			Command: "create",
			replyCh: make(chan convergenceReply, 1),
		}:
			done <- false // should not succeed immediately
		case <-time.After(50 * time.Millisecond):
			done <- true // timeout is expected
		}
	}()

	select {
	case timedOut := <-done:
		if !timedOut {
			t.Error("expected channel send to block when full")
		}
	case <-time.After(1 * time.Second):
		t.Fatal("test timed out")
	}

	// Drain the channel.
	for len(cr.convergenceReqCh) > 0 {
		<-cr.convergenceReqCh
	}
}

func TestConvergenceStore_PourSpeculativeWispDefersAssignmentsUntilActivation(t *testing.T) {
	dir := t.TempDir()
	formulaText := `formula = "assigned-flow"
version = 1

[[steps]]
id = "work"
title = "Work"
assignee = "worker"
metadata = { "gc.routed_to" = "pool/worker", "gc.execution_routed_to" = "pool/worker" }
`
	if err := os.WriteFile(filepath.Join(dir, "assigned-flow.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	adapter := newConvergenceStoreAdapter(store, []string{dir}, false)
	parent, err := store.Create(beads.Bead{Title: "root", Type: "convergence"})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	wispID, err := adapter.PourSpeculativeWisp(parent.ID, "assigned-flow",
		convergence.IdempotencyKey(parent.ID, 1), nil, "")
	if err != nil {
		t.Fatalf("PourSpeculativeWisp: %v", err)
	}

	children, err := store.Children(wispID)
	if err != nil {
		t.Fatalf("Children: %v", err)
	}
	if len(children) != 1 {
		t.Fatalf("children = %d, want 1", len(children))
	}
	if children[0].Assignee != "" {
		t.Fatalf("speculative child assignee = %q, want empty", children[0].Assignee)
	}
	if children[0].Type != "gate" {
		t.Fatalf("speculative child type = %q, want gate", children[0].Type)
	}
	if got := children[0].Metadata[molecule.DeferredAssigneeMetadataKey]; got != "worker" {
		t.Fatalf("deferred assignee metadata = %q, want worker", got)
	}
	if got := children[0].Metadata["gc.routed_to"]; got != "" {
		t.Fatalf("speculative child gc.routed_to = %q, want empty", got)
	}
	if got := children[0].Metadata[molecule.DeferredRoutedToMetadataKey]; got != "pool/worker" {
		t.Fatalf("deferred gc.routed_to metadata = %q, want pool/worker", got)
	}
	ready, err := store.Ready()
	if err != nil {
		t.Fatalf("Ready: %v", err)
	}
	for _, bead := range ready {
		if bead.ID == children[0].ID {
			t.Fatalf("speculative child %s appeared in Ready before activation", bead.ID)
		}
	}

	if err := adapter.ActivateWisp(wispID); err != nil {
		t.Fatalf("ActivateWisp: %v", err)
	}
	activated, err := store.Get(children[0].ID)
	if err != nil {
		t.Fatalf("Get child: %v", err)
	}
	if activated.Assignee != "worker" {
		t.Fatalf("activated child assignee = %q, want worker", activated.Assignee)
	}
	if activated.Type != "task" {
		t.Fatalf("activated child type = %q, want task", activated.Type)
	}
	if activated.Metadata["gc.routed_to"] != "pool/worker" {
		t.Fatalf("activated child gc.routed_to = %q, want pool/worker", activated.Metadata["gc.routed_to"])
	}
	if activated.Metadata["gc.execution_routed_to"] != "pool/worker" {
		t.Fatalf("activated child gc.execution_routed_to = %q, want pool/worker", activated.Metadata["gc.execution_routed_to"])
	}
}

func TestConvergenceStore_CloseOpenDescendants(t *testing.T) {
	const reason = "convergence test: wisp descendants closed by stop"
	const priorReason = "step b finished before the stop"

	store := beads.NewMemStore()
	adapter := newConvergenceStoreAdapter(store, nil, false)
	mustCreate := func(b beads.Bead) beads.Bead {
		t.Helper()
		created, err := store.Create(b)
		if err != nil {
			t.Fatalf("creating %q: %v", b.Title, err)
		}
		return created
	}
	wisp := mustCreate(beads.Bead{Title: "wisp", Type: "molecule"})
	stepA := mustCreate(beads.Bead{Title: "step a", Type: "task", ParentID: wisp.ID, Assignee: "worker"})
	stepB := mustCreate(beads.Bead{Title: "step b", Type: "task", ParentID: wisp.ID})
	stepB1 := mustCreate(beads.Bead{Title: "step b1", Type: "task", ParentID: stepB.ID, Assignee: "worker"})
	stepC := mustCreate(beads.Bead{Title: "step c", Type: "task", ParentID: wisp.ID, Assignee: "worker"})
	if err := store.DepAdd(stepC.ID, stepA.ID, "blocks"); err != nil {
		t.Fatalf("DepAdd: %v", err)
	}
	if err := store.SetMetadata(stepB.ID, "close_reason", priorReason); err != nil {
		t.Fatalf("SetMetadata close_reason: %v", err)
	}
	if err := store.SetMetadata(stepB.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomePass); err != nil {
		t.Fatalf("SetMetadata outcome: %v", err)
	}
	if err := store.Close(stepB.ID); err != nil {
		t.Fatalf("closing step b: %v", err)
	}

	// The adapter's Children lists closed beads too (gascity#8505).
	// CloseOpenDescendants does not depend on it: it walks the molecule
	// subtree primitive, which reaches step b1 under the closed step b.
	visible, err := adapter.Children(wisp.ID)
	if err != nil {
		t.Fatalf("Children: %v", err)
	}
	listsStepB := false
	for _, child := range visible {
		if child.ID == stepB.ID {
			listsStepB = true
		}
	}
	if !listsStepB {
		t.Fatalf("adapter.Children(%s) omits closed step %s", wisp.ID, stepB.ID)
	}

	if err := adapter.CloseOpenDescendants(wisp.ID, reason); err != nil {
		t.Fatalf("CloseOpenDescendants: %v", err)
	}
	for _, id := range []string{stepA.ID, stepB1.ID, stepC.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if got.Status != "closed" {
			t.Errorf("descendant %s status = %q, want closed", id, got.Status)
		}
		if got.Metadata["close_reason"] != reason {
			t.Errorf("descendant %s close_reason = %q, want %q", id, got.Metadata["close_reason"], reason)
		}
		if got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
			t.Errorf("descendant %s gc.outcome = %q, want %q", id, got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
		}
	}
	gotB, err := store.Get(stepB.ID)
	if err != nil {
		t.Fatalf("Get step b: %v", err)
	}
	if gotB.Metadata["close_reason"] != priorReason || gotB.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Errorf("already-closed step b close_reason=%q gc.outcome=%q, want %q and %q",
			gotB.Metadata["close_reason"], gotB.Metadata[beadmeta.OutcomeMetadataKey], priorReason, beadmeta.OutcomePass)
	}
	gotWisp, err := store.Get(wisp.ID)
	if err != nil {
		t.Fatalf("Get wisp: %v", err)
	}
	if gotWisp.Status == "closed" {
		t.Errorf("wisp root %s was closed; CloseOpenDescendants must leave it open", wisp.ID)
	}

	before := make(map[string]int64)
	for _, id := range []string{wisp.ID, stepA.ID, stepB.ID, stepB1.ID, stepC.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		before[id] = got.Revision
	}
	if err := adapter.CloseOpenDescendants(wisp.ID, reason); err != nil {
		t.Fatalf("second CloseOpenDescendants: %v", err)
	}
	for id, rev := range before {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if got.Revision != rev {
			t.Errorf("second CloseOpenDescendants changed %s (revision %d -> %d)", id, rev, got.Revision)
		}
	}
}

const routedConvergenceFormula = `formula = "routed-flow"
version = 1

[[steps]]
id = "work"
title = "Work"
assignee = "worker"
metadata = { "gc.routed_to" = "pool/worker", "gc.execution_routed_to" = "pool/worker" }
`

// closeRecordingStore records the IDs passed to Close and CloseAll, in call
// order, so a test can check which beads were closed before which.
type closeRecordingStore struct {
	*beads.MemStore
	closed []string
}

func (s *closeRecordingStore) Close(id string) error {
	s.closed = append(s.closed, id)
	return s.MemStore.Close(id)
}

func (s *closeRecordingStore) CloseAll(ids []string, metadata map[string]string) (int, error) {
	s.closed = append(s.closed, ids...)
	return s.MemStore.CloseAll(ids, metadata)
}

// startRoutedConvergenceLoop installs the routed-flow formula (one step
// assigned to worker and routed to pool/worker) into the HQ scope over store,
// creates a loop for it, and closes the active wisp completedIterations times
// so the loop advances to iteration completedIterations+1. It returns the
// loop ID and its active wisp ID.
func startRoutedConvergenceLoop(t *testing.T, cr *CityRuntime, store beads.Store, gateMode string, completedIterations int) (string, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "routed-flow.toml"), []byte(routedConvergenceFormula), 0o644); err != nil {
		t.Fatal(err)
	}
	cr.convScopes[""] = cr.newConvergenceScope("", store, cr.cityPath, []string{dir}, false)

	params := map[string]string{"formula": "routed-flow", "target": "worker", "max_iterations": "5"}
	if gateMode == convergence.GateModeCondition {
		cond := filepath.Join(dir, "never-converged.sh")
		if err := os.WriteFile(cond, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		params["gate_mode"] = gateMode
		params["gate_condition"] = cond
	}
	reply := sendAndReceive(t, cr, convergenceRequest{Command: "create", Params: params})
	if reply.Error != "" {
		t.Fatalf("create: %s", reply.Error)
	}
	var created convergence.CreateResult
	if err := json.Unmarshal(reply.Result, &created); err != nil {
		t.Fatal(err)
	}
	if err := hqScope(t, cr).adapter.populateIndex(); err != nil {
		t.Fatal(err)
	}
	activeWisp := func() string {
		t.Helper()
		loop, err := store.Get(created.BeadID)
		if err != nil {
			t.Fatal(err)
		}
		return loop.Metadata[convergence.FieldActiveWisp]
	}
	for i := 0; i < completedIterations; i++ {
		wispID := activeWisp()
		steps, err := store.Children(wispID)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range steps {
			if err := store.Close(step.ID); err != nil {
				t.Fatal(err)
			}
		}
		if err := store.Close(wispID); err != nil {
			t.Fatal(err)
		}
		cr.convergenceTick(context.Background())
	}
	return created.BeadID, activeWisp()
}

func TestConvergenceStop_ClosesActiveWispSteps(t *testing.T) {
	for _, tc := range []struct {
		name                string
		gateMode            string
		completedIterations int
		wantReadyBeforeStop bool
	}{
		{"manual-gate/iteration-1", convergence.GateModeManual, 0, false},
		{"condition-gate/iteration-2", convergence.GateModeCondition, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cr, store := setupConvergenceRuntime(t)
			loopID, wispID := startRoutedConvergenceLoop(t, cr, store, tc.gateMode, tc.completedIterations)
			steps, err := store.Children(wispID)
			if err != nil {
				t.Fatalf("Children(%s): %v", wispID, err)
			}
			if len(steps) == 0 {
				t.Fatalf("wisp %s has no steps", wispID)
			}
			readyIDs := func() map[string]bool {
				t.Helper()
				ready, err := store.Ready(beads.ReadyQuery{Assignee: "worker"})
				if err != nil {
					t.Fatalf("Ready: %v", err)
				}
				ids := make(map[string]bool, len(ready))
				for _, b := range ready {
					ids[b.ID] = true
				}
				return ids
			}
			before := readyIDs()
			for _, step := range steps {
				if step.Assignee != "worker" || step.Metadata["gc.routed_to"] != "pool/worker" {
					t.Fatalf("step %s assignee=%q gc.routed_to=%q, want worker and pool/worker",
						step.ID, step.Assignee, step.Metadata["gc.routed_to"])
				}
				if before[step.ID] != tc.wantReadyBeforeStop {
					t.Fatalf("step %s in Ready(worker) before stop = %v, want %v", step.ID, before[step.ID], tc.wantReadyBeforeStop)
				}
			}

			if r := sendAndReceive(t, cr, convergenceRequest{Command: "stop", BeadID: loopID, User: "op"}); r.Error != "" {
				t.Fatalf("stop: %s", r.Error)
			}

			after := readyIDs()
			for _, step := range steps {
				got, err := store.Get(step.ID)
				if err != nil {
					t.Fatalf("Get %s: %v", step.ID, err)
				}
				if got.Status != "closed" {
					t.Errorf("step %s of the stopped loop is %q, want closed", got.ID, got.Status)
				}
				if got.Metadata["close_reason"] != convergence.CloseReasonManualSupersede {
					t.Errorf("step %s close_reason = %q, want %q", got.ID, got.Metadata["close_reason"], convergence.CloseReasonManualSupersede)
				}
				if got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
					t.Errorf("step %s gc.outcome = %q, want %q", got.ID, got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
				}
				if after[got.ID] {
					t.Errorf("step %s of the stopped loop is still in Ready(worker)", got.ID)
				}
			}
			wisp, err := store.Get(wispID)
			if err != nil {
				t.Fatalf("Get wisp: %v", err)
			}
			if wisp.Status != "closed" {
				t.Errorf("wisp %s status = %q, want closed", wispID, wisp.Status)
			}
			loop, err := store.Get(loopID)
			if err != nil {
				t.Fatalf("Get loop: %v", err)
			}
			if loop.Status != "closed" || loop.Metadata[convergence.FieldState] != convergence.StateTerminated ||
				loop.Metadata[convergence.FieldTerminalReason] != convergence.TerminalStopped {
				t.Errorf("loop status=%q state=%q terminal_reason=%q, want closed, %q, %q",
					loop.Status, loop.Metadata[convergence.FieldState], loop.Metadata[convergence.FieldTerminalReason],
					convergence.StateTerminated, convergence.TerminalStopped)
			}
		})
	}
}

func TestConvergenceStop_PreservesClosedWispDescendants(t *testing.T) {
	const priorReason = "step b finished before the stop"

	cr, mem := setupConvergenceRuntime(t)
	store := &closeRecordingStore{MemStore: mem}
	loopID, wispID := startRoutedConvergenceLoop(t, cr, store, convergence.GateModeManual, 0)
	steps, err := store.Children(wispID)
	if err != nil || len(steps) != 1 {
		t.Fatalf("Children(%s) = %d steps, err %v; want 1", wispID, len(steps), err)
	}
	work := steps[0]
	stepB, err := store.Create(beads.Bead{Title: "step b", Type: "task", ParentID: wispID})
	if err != nil {
		t.Fatalf("creating step b: %v", err)
	}
	stepB1, err := store.Create(beads.Bead{Title: "step b1", Type: "task", ParentID: stepB.ID, Assignee: "worker"})
	if err != nil {
		t.Fatalf("creating step b1: %v", err)
	}
	if err := store.SetMetadata(stepB.ID, "close_reason", priorReason); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMetadata(stepB.ID, beadmeta.OutcomeMetadataKey, beadmeta.OutcomePass); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(stepB.ID); err != nil {
		t.Fatal(err)
	}
	store.closed = nil

	if r := sendAndReceive(t, cr, convergenceRequest{Command: "stop", BeadID: loopID, User: "op"}); r.Error != "" {
		t.Fatalf("stop: %s", r.Error)
	}

	for _, id := range []string{work.ID, stepB1.ID} {
		got, err := store.Get(id)
		if err != nil {
			t.Fatalf("Get %s: %v", id, err)
		}
		if got.Status != "closed" {
			t.Errorf("descendant %s status = %q, want closed", id, got.Status)
		}
		if got.Metadata["close_reason"] != convergence.CloseReasonManualSupersede {
			t.Errorf("descendant %s close_reason = %q, want %q", id, got.Metadata["close_reason"], convergence.CloseReasonManualSupersede)
		}
		if got.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomeSkipped {
			t.Errorf("descendant %s gc.outcome = %q, want %q", id, got.Metadata[beadmeta.OutcomeMetadataKey], beadmeta.OutcomeSkipped)
		}
	}
	gotB, err := store.Get(stepB.ID)
	if err != nil {
		t.Fatalf("Get step b: %v", err)
	}
	if gotB.Metadata["close_reason"] != priorReason || gotB.Metadata[beadmeta.OutcomeMetadataKey] != beadmeta.OutcomePass {
		t.Errorf("already-closed step b close_reason=%q gc.outcome=%q, want %q and %q",
			gotB.Metadata["close_reason"], gotB.Metadata[beadmeta.OutcomeMetadataKey], priorReason, beadmeta.OutcomePass)
	}

	pos := make(map[string]int, len(store.closed))
	for i, id := range store.closed {
		pos[id] = i
	}
	wispAt, ok := pos[wispID]
	if !ok {
		t.Fatalf("wisp %s never closed; close calls %v", wispID, store.closed)
	}
	for _, id := range []string{work.ID, stepB1.ID} {
		at, ok := pos[id]
		if !ok || at > wispAt {
			t.Errorf("close calls %v: descendant %s not closed before wisp %s", store.closed, id, wispID)
		}
	}
	if _, ok := pos[stepB.ID]; ok {
		t.Errorf("close calls %v include already-closed step b %s", store.closed, stepB.ID)
	}
}

func TestConvergenceStoreRejectsGraphV2Wisp(t *testing.T) {
	dir := t.TempDir()
	formulaText := `formula = "graph-flow"
version = 1
contract = "graph.v2"

[[steps]]
id = "work"
title = "Work {{convoy_id}}"
`
	if err := os.WriteFile(filepath.Join(dir, "graph-flow.toml"), []byte(formulaText), 0o644); err != nil {
		t.Fatalf("writing formula: %v", err)
	}

	store := beads.NewMemStore()
	adapter := newConvergenceStoreAdapter(store, []string{dir}, false)
	parent, err := store.Create(beads.Bead{Title: "root", Type: "convergence"})
	if err != nil {
		t.Fatalf("creating parent: %v", err)
	}

	_, err = adapter.PourSpeculativeWisp(parent.ID, "graph-flow", convergence.IdempotencyKey(parent.ID, 1), nil, "")
	if err == nil {
		t.Fatal("PourSpeculativeWisp succeeded, want v2 formula rejection")
	}
	if !strings.Contains(err.Error(), "do not support v2 formula") {
		t.Fatalf("error = %q, want v2 formula rejection", err)
	}
}

// --- Active index tests ---

func TestConvergenceIndex_PopulateAndQuery(t *testing.T) {
	store := beads.NewMemStore()
	adapter := newConvergenceStoreAdapter(store, nil, false)

	// Create some convergence beads in various states.
	active, _ := store.Create(beads.Bead{Title: "active", Type: "convergence", Status: "in_progress"})
	_ = store.SetMetadata(active.ID, convergence.FieldState, convergence.StateActive)
	_ = store.SetMetadata(active.ID, convergence.FieldTarget, "agent-1")

	waiting, _ := store.Create(beads.Bead{Title: "waiting", Type: "convergence", Status: "in_progress"})
	_ = store.SetMetadata(waiting.ID, convergence.FieldState, convergence.StateWaitingManual)
	_ = store.SetMetadata(waiting.ID, convergence.FieldTarget, "agent-2")

	terminated, _ := store.Create(beads.Bead{Title: "terminated", Type: "convergence", Status: "closed"})
	_ = store.SetMetadata(terminated.ID, convergence.FieldState, convergence.StateTerminated)

	if err := adapter.populateIndex(); err != nil {
		t.Fatalf("populateIndex: %v", err)
	}

	ids := adapter.activeBeadIDs()
	if len(ids) != 2 {
		t.Errorf("activeBeadIDs count = %d, want 2", len(ids))
	}

	// CountActiveConvergenceLoops should use the index.
	count1, _ := adapter.CountActiveConvergenceLoops("agent-1")
	if count1 != 1 {
		t.Errorf("count for agent-1 = %d, want 1", count1)
	}
	count2, _ := adapter.CountActiveConvergenceLoops("agent-2")
	if count2 != 1 {
		t.Errorf("count for agent-2 = %d, want 1", count2)
	}
	count3, _ := adapter.CountActiveConvergenceLoops("no-such-agent")
	if count3 != 0 {
		t.Errorf("count for no-such-agent = %d, want 0", count3)
	}
}

func TestConvergenceIndex_MaintainedOnStateTransitions(t *testing.T) {
	store := beads.NewMemStore()
	adapter := newConvergenceStoreAdapter(store, nil, false)

	// Start with an empty index.
	adapter.activeIndex = make(map[string]string)

	// Create a bead and transition through states.
	b, _ := store.Create(beads.Bead{Title: "test", Type: "convergence", Status: "in_progress"})
	_ = store.SetMetadata(b.ID, convergence.FieldTarget, "agent-x")

	// Setting state=active should add to index.
	_ = adapter.SetMetadata(b.ID, convergence.FieldState, convergence.StateActive)
	if _, ok := adapter.activeIndex[b.ID]; !ok {
		t.Error("bead should be in index after state=active")
	}

	// Setting state=terminated should remove from index.
	_ = adapter.SetMetadata(b.ID, convergence.FieldState, convergence.StateTerminated)
	if _, ok := adapter.activeIndex[b.ID]; ok {
		t.Error("bead should not be in index after state=terminated")
	}

	// Setting state=waiting_manual should add to index.
	_ = adapter.SetMetadata(b.ID, convergence.FieldState, convergence.StateWaitingManual)
	if _, ok := adapter.activeIndex[b.ID]; !ok {
		t.Error("bead should be in index after state=waiting_manual")
	}

	// CloseBead should remove from index AND stamp close_reason on the
	// underlying bead so bd's validation.on-close=error accepts the
	// close.
	if got := len(convergence.CloseReasonHandlerCleanup); got < 20 {
		t.Fatalf("CloseReasonHandlerCleanup = %q (%d chars), want >=20", convergence.CloseReasonHandlerCleanup, got)
	}
	_ = adapter.CloseBead(b.ID, convergence.CloseReasonHandlerCleanup)
	if _, ok := adapter.activeIndex[b.ID]; ok {
		t.Error("bead should not be in index after CloseBead")
	}
	closed, _ := store.Get(b.ID)
	if got := closed.Metadata["close_reason"]; got != convergence.CloseReasonHandlerCleanup {
		t.Errorf("close_reason = %q, want %q", got, convergence.CloseReasonHandlerCleanup)
	}
	if closed.Status != "closed" {
		t.Errorf("status = %q, want closed", closed.Status)
	}
}

// TestReproConvergeCreateTimeoutStillCreates: once handleConvergeSocketCmd
// reports the reply timeout to the caller, the queued create must not still
// run when the event loop drains the request later, and the timeout reply
// must say the request was not run (gastownhall/gascity#8387). A caller that
// heeds the failure and retries — serviced promptly this time — then ends up
// with exactly one live loop, not two.
func TestReproConvergeCreateTimeoutStillCreates(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)

		params := map[string]string{
			"formula":        "test-formula",
			"target":         "test-agent",
			"max_iterations": "3",
		}
		payload, err := json.Marshal(convergenceRequest{Command: "create", Params: params})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}

		server, client := net.Pipe()
		defer client.Close() //nolint:errcheck
		go func() {
			handleConvergeSocketCmd(server, string(payload), cr.convergenceReqCh)
			server.Close() //nolint:errcheck
		}()

		// The event loop is busy in a long tick: nobody drains the request
		// until the caller's 60s wait has expired.
		line, err := bufio.NewReader(client).ReadString('\n')
		if err != nil {
			t.Fatalf("reading reply: %v", err)
		}
		var reply convergenceReply
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("decoding reply %q: %v", line, err)
		}
		if !strings.Contains(reply.Error, "did not respond in time") {
			t.Fatalf("reply = %+v, want controller timeout error", reply)
		}
		if !strings.Contains(reply.Error, "the request was not run") {
			t.Fatalf("reply = %+v, want an explicit statement that the request was not run", reply)
		}

		// The tick ends and drains the queued request: it must be refused, not
		// run, and the skip must be visible in the controller log.
		cr.processConvergenceRequests(context.Background())
		if logText := cr.stderr.(*bytes.Buffer).String(); !strings.Contains(logText, "convergence: create") {
			t.Fatalf("controller log %q does not identify the skipped create command", logText)
		}

		all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if len(all) != 0 {
			ids := make([]string, 0, len(all))
			for _, b := range all {
				ids = append(ids, b.ID+":"+b.Title)
			}
			t.Fatalf("create reported as timed out to the caller still ran after the wait expired: store has %d beads %v", len(all), ids)
		}

		// The caller retries the create it was told was not run, and this
		// attempt is serviced promptly.
		var retry convergenceRequest
		if err := json.Unmarshal(payload, &retry); err != nil {
			t.Fatalf("decoding retry payload: %v", err)
		}
		if r := cr.handleConvergenceRequest(context.Background(), retry); r.Error != "" {
			t.Fatalf("retry create failed: %q", r.Error)
		}
		loops, err := store.List(beads.ListQuery{Type: "convergence"})
		if err != nil {
			t.Fatalf("listing loops: %v", err)
		}
		active := 0
		for _, b := range loops {
			if b.Status != "closed" {
				active++
			}
		}
		if active != 1 {
			t.Fatalf("one timed-out create was refused and one retry was serviced, but %d live loops exist", active)
		}
	})
}

// TestConvergenceHandoffIsExclusive: the handoff's two transitions are
// exclusive and one-way — start and abandon each win at most once, only one
// of them can win at all, and a nil handoff (an in-process request with no
// socket caller) always permits the request to run.
func TestConvergenceHandoffIsExclusive(t *testing.T) {
	t.Run("start wins then abandon loses", func(t *testing.T) {
		h := &convergenceHandoff{}
		if !h.start() {
			t.Fatal("first start must win")
		}
		if h.start() {
			t.Fatal("second start must lose")
		}
		if h.abandon() {
			t.Fatal("abandon after start must lose")
		}
	})
	t.Run("abandon wins then start loses", func(t *testing.T) {
		h := &convergenceHandoff{}
		if !h.abandon() {
			t.Fatal("first abandon must win")
		}
		if h.abandon() {
			t.Fatal("second abandon must lose")
		}
		if h.start() {
			t.Fatal("start after abandon must lose")
		}
	})
	t.Run("nil handoff always permits and is never abandoned", func(t *testing.T) {
		var h *convergenceHandoff
		if !h.start() {
			t.Fatal("nil handoff must permit the request to run")
		}
		if h.abandon() {
			t.Fatal("nil handoff must not be abandonable")
		}
	})
	t.Run("concurrent contenders yield exactly one winner", func(t *testing.T) {
		const contenders = 16
		h := &convergenceHandoff{}
		var wins atomic.Int32
		var wg sync.WaitGroup
		for i := 0; i < contenders; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if h.start() {
					wins.Add(1)
				}
			}()
		}
		wg.Wait()
		if got := wins.Load(); got != 1 {
			t.Fatalf("%d of %d concurrent starts won, want exactly 1", got, contenders)
		}
	})
	t.Run("timeout reply decision", func(t *testing.T) {
		// A request still pending at the timeout was withdrawn and not run.
		pending := convergenceRequest{replyCh: make(chan convergenceReply, 1), handoff: &convergenceHandoff{}}
		if got := convergeTimeoutReply(pending); !strings.Contains(got.Error, "the request was not run") {
			t.Errorf("pending request timeout reply = %+v, want the not-run statement", got)
		}
		// A request the event loop already started, whose reply has not
		// arrived: the outcome is uncertain, not a claim it was not run.
		started := convergenceRequest{replyCh: make(chan convergenceReply, 1), handoff: &convergenceHandoff{}}
		started.handoff.start()
		if got := convergeTimeoutReply(started); !strings.Contains(got.Error, "may still complete") {
			t.Errorf("started request timeout reply = %+v, want the may-still-complete statement", got)
		}
		// A started request whose reply arrived right after the wait
		// expired: the buffered reply is forwarded unchanged.
		buffered := convergenceRequest{replyCh: make(chan convergenceReply, 1), handoff: &convergenceHandoff{}}
		buffered.handoff.start()
		buffered.replyCh <- convergenceReply{Result: json.RawMessage(`{"late":true}`)}
		if got := convergeTimeoutReply(buffered); string(got.Result) != `{"late":true}` || got.Error != "" {
			t.Errorf("started request with buffered reply: got %+v, want the buffered reply forwarded", got)
		}
		// A nil handoff (an in-process request) can never be withdrawn, so
		// its timeout reply uses the started-request wording.
		noHandoff := convergenceRequest{replyCh: make(chan convergenceReply, 1)}
		if got := convergeTimeoutReply(noHandoff); !strings.Contains(got.Error, "may still complete") {
			t.Errorf("nil-handoff timeout reply = %+v, want the started-request wording", got)
		}
	})
}

// newAbandonedHandoff returns a handoff already withdrawn, as it would be
// after the socket caller's reply wait expired before the event loop
// dispatched the request.
func newAbandonedHandoff(t *testing.T) *convergenceHandoff {
	t.Helper()
	h := &convergenceHandoff{}
	if !h.abandon() {
		t.Fatal("a fresh handoff must be abandonable")
	}
	return h
}

// convergenceStoreSnapshot renders the store's full bead listing for
// before/after comparison: a refused request must not touch the store.
func convergenceStoreSnapshot(t *testing.T, store *beads.MemStore) string {
	t.Helper()
	all, err := store.List(beads.ListQuery{AllowScan: true, IncludeClosed: true})
	if err != nil {
		t.Fatalf("listing store: %v", err)
	}
	parts := make([]string, 0, len(all))
	for _, b := range all {
		parts = append(parts, b.ID+" "+b.Status+" "+b.Title)
	}
	sort.Strings(parts)
	return strings.Join(parts, "\n")
}

// wantRefusal asserts that reply is the dispatch refusal for command and
// that nothing but the refusal was produced.
func wantRefusal(t *testing.T, command string, reply convergenceReply) {
	t.Helper()
	if !strings.Contains(reply.Error, "request abandoned") ||
		!strings.Contains(reply.Error, "not run") {
		t.Errorf("%s: reply = %+v, want the abandoned-request refusal", command, reply)
	}
	if reply.Result != nil {
		t.Errorf("%s: refused request returned a result %s", command, reply.Result)
	}
}

// TestConvergenceAbandonedRequestNotRunForAnyCommand: a request abandoned
// before processing starts is refused at dispatch for every convergence
// command, on both dequeue paths — the event loop's tick drain and the
// low-latency between-ticks arm — without touching the store, with the
// skipped command named in the controller log, and with its single refusal
// reply delivered without blocking the drain (gastownhall/gascity#8387).
func TestConvergenceAbandonedRequestNotRunForAnyCommand(t *testing.T) {
	cr, store := setupConvergenceRuntime(t)

	// One live loop as the fixture the lifecycle commands target.
	if r := cr.handleConvergenceRequest(context.Background(), convergenceRequest{
		Command: "create",
		Params:  map[string]string{"formula": "test-formula", "target": "test-agent"},
	}); r.Error != "" {
		t.Fatalf("fixture create failed: %q", r.Error)
	}
	loops, err := store.List(beads.ListQuery{Type: "convergence"})
	if err != nil {
		t.Fatalf("listing fixture loops: %v", err)
	}
	if len(loops) != 1 {
		t.Fatalf("fixture created %d loops, want 1", len(loops))
	}
	rootID := loops[0].ID
	before := convergenceStoreSnapshot(t, store)

	commands := []struct {
		command string
		params  map[string]string
		beadID  string
	}{
		{command: "create", params: map[string]string{"formula": "test-formula", "target": "test-agent", "max_iterations": "3"}},
		{command: "retry", beadID: rootID},
		{command: "approve", beadID: rootID},
		{command: "iterate", beadID: rootID},
		{command: "stop", beadID: rootID},
	}
	for _, tc := range commands {
		t.Run(tc.command, func(t *testing.T) {
			// Tick drain path: processConvergenceRequests dequeues and
			// replies exactly as the event loop's tick does.
			viaDrain := convergenceRequest{
				Command: tc.command, BeadID: tc.beadID, Params: tc.params,
				replyCh: make(chan convergenceReply, 1),
				handoff: newAbandonedHandoff(t),
			}
			cr.convergenceReqCh <- viaDrain
			cr.processConvergenceRequests(context.Background())
			select {
			case reply := <-viaDrain.replyCh:
				wantRefusal(t, tc.command, reply)
			default:
				t.Fatalf("%s: tick drain delivered no refusal reply", tc.command)
			}

			// Between-ticks arm path: the low-latency select arm delegates
			// to the same shared wrapper and sends its reply the same way.
			viaArm := convergenceRequest{
				Command: tc.command, BeadID: tc.beadID, Params: tc.params,
				replyCh: make(chan convergenceReply, 1),
				handoff: newAbandonedHandoff(t),
			}
			reply := cr.safeHandleConvergenceRequest(context.Background(), viaArm)
			viaArm.replyCh <- reply
			wantRefusal(t, tc.command, reply)

			if logText := cr.stderr.(*bytes.Buffer).String(); !strings.Contains(logText, "convergence: "+tc.command) {
				t.Errorf("controller log %q does not identify the skipped %s command", logText, tc.command)
			}
			if after := convergenceStoreSnapshot(t, store); after != before {
				t.Errorf("store changed after refusing %s:\nbefore:\n%s\nafter:\n%s", tc.command, before, after)
			}
		})
	}

	t.Run("refusal reply never blocks a following valid request", func(t *testing.T) {
		cr, _ := setupConvergenceRuntime(t)
		params := map[string]string{"formula": "test-formula", "target": "test-agent"}
		abandoned := convergenceRequest{
			Command: "create", Params: params,
			replyCh: make(chan convergenceReply, 1), handoff: newAbandonedHandoff(t),
		}
		valid := convergenceRequest{
			Command: "create", Params: params,
			replyCh: make(chan convergenceReply, 1),
		}
		cr.convergenceReqCh <- abandoned
		cr.convergenceReqCh <- valid
		// Nobody reads abandoned's reply; the drain must still complete.
		cr.processConvergenceRequests(context.Background())
		select {
		case reply := <-abandoned.replyCh:
			wantRefusal(t, "create", reply)
		default:
			t.Fatal("no refusal reply for the abandoned request")
		}
		select {
		case reply := <-valid.replyCh:
			if reply.Error != "" {
				t.Fatalf("valid create after a refusal failed: %q", reply.Error)
			}
		default:
			t.Fatal("the valid request after a refusal got no reply")
		}
	})

	t.Run("nil and pending handoffs still run", func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)
		// A nil handoff: an in-process request with no socket caller.
		var plain convergenceRequest
		if err := json.Unmarshal([]byte(`{"command":"create","params":{"formula":"test-formula","target":"test-agent"}}`), &plain); err != nil {
			t.Fatalf("decoding payload: %v", err)
		}
		if r := cr.handleConvergenceRequest(context.Background(), plain); r.Error != "" {
			t.Fatalf("nil-handoff create failed: %q", r.Error)
		}
		// A pending handoff: allocated but neither started nor abandoned.
		pending := convergenceRequest{
			Command: "create",
			Params:  map[string]string{"formula": "test-formula", "target": "other-agent"},
			replyCh: make(chan convergenceReply, 1),
			handoff: &convergenceHandoff{},
		}
		if r := cr.handleConvergenceRequest(context.Background(), pending); r.Error != "" {
			t.Fatalf("pending-handoff create failed: %q", r.Error)
		}
		loops, err := store.List(beads.ListQuery{Type: "convergence"})
		if err != nil {
			t.Fatalf("listing loops: %v", err)
		}
		if len(loops) != 2 {
			t.Fatalf("%d loops created, want 2 (one nil-handoff, one pending-handoff)", len(loops))
		}
	})

	t.Run("full queue keeps the enqueue timeout without inserting", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			cr, _ := setupConvergenceRuntime(t)
			dummy := convergenceRequest{
				Command: "create",
				Params:  map[string]string{"formula": "test-formula", "target": "test-agent"},
				replyCh: make(chan convergenceReply, 1),
				handoff: &convergenceHandoff{},
			}
			for i := 0; i < cap(cr.convergenceReqCh); i++ {
				cr.convergenceReqCh <- dummy
			}
			payload, err := json.Marshal(map[string]string{"command": "stop", "bead_id": "bd-nonexistent"})
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			server, client := net.Pipe()
			defer client.Close() //nolint:errcheck
			go func() {
				handleConvergeSocketCmd(server, string(payload), cr.convergenceReqCh)
				server.Close() //nolint:errcheck
			}()
			line, err := bufio.NewReader(client).ReadString('\n')
			if err != nil {
				t.Fatalf("reading reply: %v", err)
			}
			var reply convergenceReply
			if err := json.Unmarshal([]byte(line), &reply); err != nil {
				t.Fatalf("decoding reply %q: %v", line, err)
			}
			if !strings.Contains(reply.Error, "controller busy (request timeout)") {
				t.Fatalf("reply = %+v, want the enqueue timeout error", reply)
			}
			if got := len(cr.convergenceReqCh); got != cap(cr.convergenceReqCh) {
				t.Fatalf("queue holds %d after the refused enqueue, want %d (nothing inserted)", got, cap(cr.convergenceReqCh))
			}
		})
	})
}

// blockingCreateStore wraps a bead store and blocks the first Create after
// signaling entry, so a test can hold a convergence create mid-flight.
type blockingCreateStore struct {
	beads.Store
	entered chan struct{}
	release chan struct{}
	creates atomic.Int32
}

func (b *blockingCreateStore) Create(bead beads.Bead) (beads.Bead, error) {
	if b.creates.Add(1) == 1 {
		close(b.entered)
		<-b.release
	}
	return b.Store.Create(bead)
}

// TestConvergeSocketCmdStartedRequestMayStillComplete: when the reply wait
// expires after the event loop already admitted the request, the timeout
// reply reports an uncertain outcome instead of claiming the request was
// not run, and that single in-flight invocation is left to finish normally
// (gastownhall/gascity#8387).
func TestConvergeSocketCmdStartedRequestMayStillComplete(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)

		// Bind the blocking wrapper through newConvergenceScope so both the
		// adapter and the handler see it, not just the scope's own handle.
		wrap := &blockingCreateStore{
			Store:   store,
			entered: make(chan struct{}),
			release: make(chan struct{}),
		}
		cr.convScopes[""] = cr.newConvergenceScope("", wrap, cr.cityPath, []string{sharedTestFormulaDir}, false)

		payload, err := json.Marshal(convergenceRequest{
			Command: "create",
			Params: map[string]string{
				"formula":        "test-formula",
				"target":         "test-agent",
				"max_iterations": "3",
			},
		})
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}

		server, client := net.Pipe()
		defer client.Close() //nolint:errcheck
		go func() {
			handleConvergeSocketCmd(server, string(payload), cr.convergenceReqCh)
			server.Close() //nolint:errcheck
		}()

		// The event loop dequeues the request between ticks; its create is
		// admitted and then blocks inside the store. Wait until the socket
		// handler has enqueued before starting the drain, or the drain's
		// non-empty check could race the enqueue and find nothing.
		synctest.Wait()
		drainDone := make(chan struct{})
		go func() {
			defer close(drainDone)
			cr.processConvergenceRequests(context.Background())
		}()
		<-wrap.entered

		line, err := bufio.NewReader(client).ReadString('\n')
		if err != nil {
			t.Fatalf("reading reply: %v", err)
		}
		var reply convergenceReply
		if err := json.Unmarshal([]byte(line), &reply); err != nil {
			t.Fatalf("decoding reply %q: %v", line, err)
		}
		if !strings.Contains(reply.Error, "did not finish in time") ||
			!strings.Contains(reply.Error, "may still complete") {
			t.Fatalf("reply = %+v, want the uncertain started-request timeout", reply)
		}
		if strings.Contains(reply.Error, "the request was not run") {
			t.Fatalf("reply = %+v, wrongly claims an admitted request was not run", reply)
		}

		// Release the blocked write: the invocation completes normally and
		// leaves exactly one live loop, not zero and not two.
		close(wrap.release)
		<-drainDone

		loops, err := store.List(beads.ListQuery{Type: "convergence"})
		if err != nil {
			t.Fatalf("listing loops: %v", err)
		}
		active := 0
		for _, b := range loops {
			if b.Status != "closed" {
				active++
			}
		}
		if active != 1 {
			t.Fatalf("%d live loops after the started request finished, want exactly 1", active)
		}
	})
}

// TestConvergeSocketCmdRepliesBeforeDeadline: a request the event loop
// services promptly returns its actual result — or its actual handler error
// — before the reply deadline, unchanged by the handoff machinery
// (gastownhall/gascity#8387).
func TestConvergeSocketCmdRepliesBeforeDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		cr, store := setupConvergenceRuntime(t)

		service := func(payload string) (convergenceReply, time.Duration) {
			t.Helper()
			start := time.Now()
			server, client := net.Pipe()
			defer client.Close() //nolint:errcheck
			go func() {
				handleConvergeSocketCmd(server, payload, cr.convergenceReqCh)
				server.Close() //nolint:errcheck
			}()
			// The request is enqueued and the socket handler parked on its
			// reply wait before the event loop services it.
			synctest.Wait()
			cr.processConvergenceRequests(context.Background())
			line, err := bufio.NewReader(client).ReadString('\n')
			if err != nil {
				t.Fatalf("reading reply: %v", err)
			}
			var reply convergenceReply
			if err := json.Unmarshal([]byte(line), &reply); err != nil {
				t.Fatalf("decoding reply %q: %v", line, err)
			}
			return reply, time.Since(start)
		}

		// A promptly serviced create returns its result well before the
		// deadline, and the loop it reports exists.
		created, elapsed := service(`{"command":"create","params":{"formula":"test-formula","target":"test-agent","max_iterations":"3"}}`)
		if created.Error != "" {
			t.Fatalf("prompt create failed: %q", created.Error)
		}
		if len(created.Result) == 0 {
			t.Fatal("prompt create returned no result")
		}
		if elapsed >= convergeReplyTimeout {
			t.Fatalf("prompt create replied after %v, want before the %v deadline", elapsed, convergeReplyTimeout)
		}
		loops, err := store.List(beads.ListQuery{Type: "convergence"})
		if err != nil {
			t.Fatalf("listing loops: %v", err)
		}
		if len(loops) != 1 {
			t.Fatalf("%d loops after the prompt create, want 1", len(loops))
		}

		// An ordinary handler error is forwarded unchanged, also before the
		// deadline: stopping a nonexistent loop is a domain error, not a
		// timeout or a refusal.
		failed, elapsed := service(`{"command":"stop","bead_id":"bd-nonexistent"}`)
		if failed.Error == "" {
			t.Fatalf("handler error was swallowed: %+v", failed)
		}
		if strings.Contains(failed.Error, "did not respond in time") ||
			strings.Contains(failed.Error, "request abandoned") ||
			strings.Contains(failed.Error, "may still complete") {
			t.Fatalf("handler error misreported as a handoff outcome: %+v", failed)
		}
		if elapsed >= convergeReplyTimeout {
			t.Fatalf("prompt error forwarded after %v, want before the %v deadline", elapsed, convergeReplyTimeout)
		}
	})
}
