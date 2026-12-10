package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// bdBootstrapGateRun is one drive of initAndHookDirResolvingDatabase's
// managed tail with every server interaction stubbed: what a test configured
// before the run (top) and what the run did (bottom).
type bdBootstrapGateRun struct {
	// publishServerState controls whether a managed Dolt runtime state (and
	// its port) exists before init; false is the unresolvable-port edge.
	publishServerState bool
	// listSnapshot answers each managed-catalog listing by call number
	// (1 = the provenance sample before init).
	listSnapshot func(call int) ([]string, error)
	// gap and gapFound are what the gate's schema read reports; readErr
	// makes the read fail.
	gap      bdSchemaGap
	gapFound bool
	readErr  error

	// bdPath is the stub bd the driver puts first on PATH; the resolver's
	// answer and the refusal's version line come from it.
	bdPath string
	// err is initAndHookDir's error; the counters and dropCalls record
	// which stubs ran; hookSurvived reports the gc-stamped hook seeded in
	// the scope is still there (installBeadHooks never reached).
	err          error
	listPorts    []string
	readCalls    int
	readyCalls   int
	verifyCalls  int
	dropCalls    []string
	hookSurvived bool
}

// driveBdBootstrapGateInit builds a gc-managed bd-contract city scope whose
// init reaches the managed tail without a Dolt server: the scope's bead
// metadata names database hq, a rejecting listener stands in for the managed
// server's port, a stub bd first on PATH makes the resolver's answer — and
// the refusal's version line — deterministic, and a gc-stamped hook seeded in
// the scope detects a run of installBeadHooks by its disappearance. It
// returns the run with init's error in err; each case asserts the error it
// expects.
func driveBdBootstrapGateInit(t *testing.T, configure func(r *bdBootstrapGateRun)) *bdBootstrapGateRun {
	t.Helper()

	origList := managedDoltListUserDatabases
	origDeps := liveBdBootstrapGateDeps
	origReady := initAndHookDirWaitForScopeReady
	origVerify := verifyManagedDoltDatabaseExistsAfterInit
	origFinalize := finalizeCanonicalBdScopeInitForProvider
	t.Cleanup(func() {
		managedDoltListUserDatabases = origList
		liveBdBootstrapGateDeps = origDeps
		initAndHookDirWaitForScopeReady = origReady
		verifyManagedDoltDatabaseExistsAfterInit = origVerify
		finalizeCanonicalBdScopeInitForProvider = origFinalize
	})

	run := &bdBootstrapGateRun{publishServerState: true}
	if configure != nil {
		configure(run)
	}

	run.bdPath = scopeBdStubOnPATH(t)
	t.Setenv("BD_BIN", "")
	city := setupBdContractCityForTest(t)
	// The provider op runs a stub script whose base name matches the bd
	// contract's, and the canonical finalizer (which opens the store) is
	// stubbed: neither needs the Dolt server the gate reasons about.
	providerStub := filepath.Join(t.TempDir(), "gc-beads-bd")
	if err := os.WriteFile(providerStub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", "exec:"+providerStub)
	finalizeCanonicalBdScopeInitForProvider = func(string, string, string, string) error { return nil }
	if run.publishServerState {
		stop := publishRejectingManagedDoltRuntimeForTest(t, city)
		defer stop()
	}

	hooksDir := filepath.Join(city, ".beads", "hooks")
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stampedHook := filepath.Join(hooksDir, "on_create")
	if err := os.WriteFile(stampedHook, []byte("# gc-hook-stamp: 2026-12-10 deadbeef\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	managedDoltListUserDatabases = func(port string) ([]string, error) {
		run.listPorts = append(run.listPorts, port)
		if run.listSnapshot == nil {
			return nil, nil
		}
		return run.listSnapshot(len(run.listPorts))
	}
	deps := liveBdBootstrapGateDeps
	deps.read = func(string, bdSchemaScope) (bdSchemaGap, bool, error) {
		run.readCalls++
		return run.gap, run.gapFound, run.readErr
	}
	deps.drop = func(_, database string) error {
		run.dropCalls = append(run.dropCalls, database)
		return nil
	}
	liveBdBootstrapGateDeps = deps
	initAndHookDirWaitForScopeReady = func(context.Context, string, string, time.Time) error {
		run.readyCalls++
		return nil
	}
	verifyManagedDoltDatabaseExistsAfterInit = func(string, string, string) error {
		run.verifyCalls++
		return nil
	}

	run.err = initAndHookDir(city, city, "gc")
	_, statErr := os.Stat(stampedHook)
	run.hookSurvived = statErr == nil
	return run
}

// gateAheadGap is a database the schema read reports at the given cursors
// over the linked library's 66/26.
func gateAheadGap(main, ignored int) (bdSchemaGap, bool) {
	return bdSchemaGap{
		observed: proxyendpoint.Cursors{Main: main, Ignored: ignored},
		linked:   proxyendpoint.Cursors{Main: 66, Ignored: 26},
	}, true
}

// TestInitAndHookDirRefusesUnpinnedBootstrapAheadOfLinkedSchema pins AC-2 of
// #5348: a bootstrap this init itself started, with an unpinned bd PATH alone
// chose, must not leave the city with a database ahead of the schema of the
// beads library linked into gc. The refusal names the bd that ran (path and
// version line), the observed and linked cursors, and the pin remedy, and it
// stops bootstrap before the readiness wait, the catalog verify and the hook
// install. Before the fix init returned nil and the damage surfaced only
// after adoption.
func TestInitAndHookDirRefusesUnpinnedBootstrapAheadOfLinkedSchema(t *testing.T) {
	assertRefusedAftermath := func(t *testing.T, run *bdBootstrapGateRun) {
		t.Helper()
		if run.readyCalls != 0 {
			t.Errorf("readiness wait ran %d times after a bootstrap refusal; it must not run", run.readyCalls)
		}
		if run.verifyCalls != 0 {
			t.Errorf("catalog verify ran %d times after a bootstrap refusal; it must not run", run.verifyCalls)
		}
		if !run.hookSurvived {
			t.Error("installBeadHooks ran after a bootstrap refusal; it must not run")
		}
		if len(run.dropCalls) != 0 {
			t.Errorf("drop ran for %v; the refusal itself drops nothing", run.dropCalls)
		}
	}

	t.Run("main lane ahead", func(t *testing.T) {
		run := driveBdBootstrapGateInit(t, func(r *bdBootstrapGateRun) {
			// The catalog omits hq before init: this bootstrap creates it.
			r.listSnapshot = func(int) ([]string, error) {
				return []string{"other"}, nil
			}
			r.gap, r.gapFound = gateAheadGap(67, 26)
		})
		if run.err == nil {
			t.Fatalf("initAndHookDir returned nil; want a bootstrap schema refusal (run: %+v)", *run)
		}
		var refused *bdBootstrapSchemaAheadError
		if !errors.As(run.err, &refused) {
			t.Fatalf("initAndHookDir error = %v, want *bdBootstrapSchemaAheadError", run.err)
		}
		msg := run.err.Error()
		for _, want := range []string{run.bdPath, "bd version 1.3.4 (gc test stub)", `"hq"`, "v67/26", "v66/26", "[workspace.env] BD_BIN"} {
			if !strings.Contains(msg, want) {
				t.Errorf("refusal message %q does not contain %q", msg, want)
			}
		}
		if len(run.listPorts) == 0 || strings.TrimSpace(run.listPorts[0]) == "" {
			t.Errorf("provenance listing saw ports %v; the managed port must resolve", run.listPorts)
		}
		if run.readCalls != 1 {
			t.Errorf("schema read ran %d times, want 1", run.readCalls)
		}
		assertRefusedAftermath(t, run)
	})
	t.Run("ignored lane ahead only", func(t *testing.T) {
		run := driveBdBootstrapGateInit(t, func(r *bdBootstrapGateRun) {
			r.listSnapshot = func(int) ([]string, error) {
				return []string{"other"}, nil
			}
			r.gap, r.gapFound = gateAheadGap(66, 27)
		})
		var refused *bdBootstrapSchemaAheadError
		if !errors.As(run.err, &refused) {
			t.Fatalf("initAndHookDir error = %v, want *bdBootstrapSchemaAheadError (ignored lane ahead)", run.err)
		}
		if msg := run.err.Error(); !strings.Contains(msg, "v66/27") {
			t.Errorf("refusal message %q does not contain the observed cursors v66/27", msg)
		}
		assertRefusedAftermath(t, run)
	})
	t.Run("main behind and ignored ahead", func(t *testing.T) {
		run := driveBdBootstrapGateInit(t, func(r *bdBootstrapGateRun) {
			r.listSnapshot = func(int) ([]string, error) {
				return []string{"other"}, nil
			}
			r.gap, r.gapFound = gateAheadGap(65, 27)
		})
		var refused *bdBootstrapSchemaAheadError
		if !errors.As(run.err, &refused) {
			t.Fatalf("initAndHookDir error = %v, want *bdBootstrapSchemaAheadError (an ignored lane ahead behind a behind main)", run.err)
		}
		assertRefusedAftermath(t, run)
	})
	t.Run("gap read error", func(t *testing.T) {
		run := driveBdBootstrapGateInit(t, func(r *bdBootstrapGateRun) {
			r.listSnapshot = func(int) ([]string, error) {
				return []string{"other"}, nil
			}
			r.readErr = errors.New("cursor report refused")
		})
		if run.err == nil {
			t.Fatalf("initAndHookDir returned nil; want an error for a schema read failure (run: %+v)", *run)
		}
		if msg := run.err.Error(); !strings.Contains(msg, `verifying the schema of database "hq" that this bootstrap created`) {
			t.Errorf("read-error message %q does not name the bootstrap's verification of database %q", msg, "hq")
		}
		assertRefusedAftermath(t, run)
	})
	t.Run("managed port unresolvable before init", func(t *testing.T) {
		run := driveBdBootstrapGateInit(t, func(r *bdBootstrapGateRun) {
			r.publishServerState = false
		})
		if run.err != nil {
			t.Fatalf("initAndHookDir error = %v, want nil: an unresolvable managed port skips the gate", run.err)
		}
		if len(run.listPorts) != 0 {
			t.Errorf("catalog was listed for ports %v with no managed port; the gate must be skipped before provenance", run.listPorts)
		}
		if run.readCalls != 0 {
			t.Errorf("schema read ran %d times with no managed port", run.readCalls)
		}
	})
}
