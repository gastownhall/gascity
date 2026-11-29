package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/splittest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// A9 must fail on the actual doctor's storeFactory result before providers or
// skip helpers are changed. In particular, the policy layer must forward the
// optional capability instead of hiding it behind its embedded Store.
func TestDoctorSkippedRowsReachExecStoreFactory(t *testing.T) {
	city := t.TempDir()
	script := filepath.Join(city, "beads-provider")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncase \"$1\" in\nlist) printf '%s\\n' '[]';;\n*) exit 2;;\nesac\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeExecStoreCityConfig(t, city, "skipped-rows", "sr", nil)
	writeSkippedRowsProviderConfig(t, city, "exec:"+script)
	factory := newDoctorStoreGate(false, nil).StoreFactory(perRunStoreFactory(openStoreForCity(city)))
	store, err := factory(city)
	if err != nil {
		t.Fatalf("doctor storeFactory: %v", err)
	}
	t.Cleanup(func() {
		if err := closeBeadStoreHandle(store); err != nil {
			t.Errorf("closing doctor store: %v", err)
		}
	})
	assertDoctorSkippedRowsReach(t, store)
}

func TestDoctorSkippedRowsReachNativeStoreFactory(t *testing.T) {
	city := t.TempDir()
	writeExecStoreCityConfig(t, city, "skipped-rows", "sr", nil)
	writeSkippedRowsProviderConfig(t, city, "bd")
	// The fixture is a real embedded workspace. No skip can stand in for A9.
	seed, err := beads.OpenNativeStorage(t.Context(), city, nil)
	if err != nil {
		t.Fatalf("open native fixture: %v", err)
	}
	if err := seed.SetConfig(t.Context(), "issue_prefix", "sr"); err != nil {
		t.Fatal(err)
	}
	if err := seed.Close(); err != nil {
		t.Fatal(err)
	}
	// Only server preflight and the native opener's environment projection are
	// fixture inputs. Keep the real provider selector and every layer of the
	// doctor's storeFactory, including the policy wrapper it returns.
	restore := openStoreFactoryForCity
	openStoreFactoryForCity = func(ctx context.Context, opts beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
		files := fsys.NewFake()
		files.Dirs[filepath.Join(city, ".beads")] = true
		files.Files[filepath.Join(city, ".beads", "metadata.json")] = []byte(`{"backend":"dolt","dolt_mode":"server","project_id":"sr-local"}`)
		opts.PreflightChecker = contract.PreflightChecker{
			FS: files, Provider: "bd", BeadsLibraryVersion: "1.0.4",
			BDContext: func(string) (contract.PreflightBDContext, error) {
				return contract.PreflightBDContext{Backend: "dolt", DoltMode: "server", BDVersion: "1.0.4"}, nil
			},
			DatabaseProjectID:   func(string) (string, bool, error) { return "sr-local", true, nil },
			SchemaLatestVersion: 1, SchemaLatestIgnoredVersion: 1,
			DatabaseSchemaCursors: func(string) (contract.PreflightSchemaCursors, bool, error) {
				return contract.PreflightSchemaCursors{Main: 1, Ignored: 1, IgnoredChecked: true}, true, nil
			},
		}
		opts.OpenNativeStore = func() (beads.Store, error) {
			return beads.OpenNativeDoltStoreAt(ctx, city, nil)
		}
		opts.OpenBdStore = func() (beads.Store, error) {
			t.Fatal("native A9 fixture fell back to BdStore")
			return nil, nil
		}
		return restore(ctx, opts)
	}
	t.Cleanup(func() { openStoreFactoryForCity = restore })
	factory := newDoctorStoreGate(false, nil).StoreFactory(perRunStoreFactory(openStoreForCity(city)))
	store, err := factory(city)
	if err != nil {
		t.Fatalf("doctor storeFactory: %v", err)
	}
	t.Cleanup(func() {
		if err := closeBeadStoreHandle(store); err != nil {
			t.Errorf("closing doctor store: %v", err)
		}
	})
	assertDoctorSkippedRowsReach(t, store)
}

func writeSkippedRowsProviderConfig(t *testing.T, city, provider string) {
	t.Helper()
	text := fmt.Sprintf("[workspace]\nname = \"skipped-rows\"\nprefix = \"sr\"\n[beads]\nprovider = %q\n", provider)
	if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func assertDoctorSkippedRowsReach(t *testing.T, store beads.Store) {
	t.Helper()
	reader := beadstest.RequireSkippedRowReader(t, store)
	if rows, err := reader.SkippedRows(t.Context()); err != nil || len(rows) != 0 {
		t.Fatalf("supported empty fixture: rows=%v err=%v", rows, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := reader.SkippedRows(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("doctor chain lost caller cancellation: %v", err)
	}
	beadstest.RunClassHandleCapabilityConformance(t, func(*testing.T) beads.Store { return store })
	// Use the existing strict class gate as well as the policy chain. Lookup
	// uses the registered production interface identity, so the exact reader
	// allowlist entry is enough; anonymous lookalikes still fail closed.
	guarded := beadstest.Work(splittest.ProjectionOf(store).WorkView())
	beadstest.RequireSkippedRowReader(t, guarded)
	if _, ok := beads.As[interface{ DeleteBatch([]string) error }](guarded); ok {
		t.Fatal("unlisted writer leaked through the class gate")
	}
	if _, ok := beads.As[interface {
		SkippedRows(context.Context) (map[string]string, error)
	}](guarded); ok {
		t.Fatal("unlisted reader lookalike leaked through the class gate")
	}
}

func TestDoctorSkippedRowsPolicyDoesNotInventEmpty(t *testing.T) {
	// Store embedding deliberately hides every optional capability. A policy
	// forwarder, like a cache forwarder, must keep this answer unknown.
	opaque := struct{ beads.Store }{beads.NewMemStore()}
	store := wrapStoreWithBeadPolicies(opaque, &config.City{})
	reader, ok := beads.As[beadstest.SkippedRowReader](store)
	if !ok {
		return
	}
	if rows, err := reader.SkippedRows(t.Context()); err == nil {
		t.Fatalf("policy wrapper invented a supported report over an opaque store: %v", rows)
	}
}
