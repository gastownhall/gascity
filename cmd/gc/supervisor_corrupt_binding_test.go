package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/supervisor"
)

// TestSupervisorBootRefusesACorruptBindingWithoutTheWatchdog is #9231's AC-2:
// under the supervisor, a city whose converged binding holds damaged pages
// fails its boot at the storage gate — the supervisor records the init failure
// naming the snapshot restore — and nothing downstream of the runtime exists
// for that attempt: no stale name-claim sweep line and no startup watchdog
// line, so `gc start` reports the refusal at once instead of waiting out
// [daemon].start_ready_timeout.
//
// The binding is built by hand rather than through the migration because the
// boot this test drives reaches the page probe before anything reads the
// work store or the marker's contents: the state reader needs the marker to
// exist, and the probe is the first thing the Marked state runs.
func TestSupervisorBootRefusesACorruptBindingWithoutTheWatchdog(t *testing.T) {
	gcHome := t.TempDir()
	t.Setenv("GC_HOME", gcHome)

	cityPath := shortSocketTempDir(t, "gc-corrupt-city-")
	cleanupManagedDoltTestCity(t, cityPath)
	bindingRoot := filepath.Join(t.TempDir(), "store")

	cityToml := fmt.Sprintf(`[workspace]
name = "corrupt-city"

[storage.classes]
work = "work"
graph = "infra"
sessions = "infra"
messaging = "infra"
orders = "infra"
nudges = "infra"

[storage.bindings.infra]
provider = "sqlite-beads"
path = %q

[orders]
skip = ["beads-health", "cross-rig-deps", "gate-sweep", "jsonl-export", "reaper", "order-tracking-sweep", "orphan-sweep", "prune-branches", "spawn-storm-detect", "wisp-compact"]

[session]
provider = "fake"

[daemon]
shutdown_timeout = "100ms"
`, bindingRoot)
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityToml), 0o644); err != nil {
		t.Fatal(err)
	}

	// The converged binding: a multi-page database (so the damage pattern
	// lands on b-tree pages, not past the end of the file) beside a marker.
	cfg := infraSplitConfig(bindingRoot)
	target, ok, err := resolveInfraBindingTarget(cityPath, cfg)
	if err != nil || !ok {
		t.Fatalf("resolveInfraBindingTarget = %v, %v; want the split city resolved", ok, err)
	}
	store, err := beads.OpenSQLiteStore(target.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		if _, err := store.Create(beads.Bead{Title: strings.Repeat("x", 200)}); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.(interface{ CloseStore() error }).CloseStore(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target.MarkerPath(), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	damageSQLiteBindingPages(t, target.Database)
	if err := beads.SQLiteIntegrityCheck(context.Background(), target.Database); err == nil {
		t.Fatalf("precondition: the damage left %s intact, so the fixture cannot prove the boot refuses corruption", target.Database)
	}

	script := writeSpyScript(t, filepath.Join(t.TempDir(), "ops.log"))
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)

	reg := supervisor.NewRegistry(supervisor.RegistryPath())
	if err := reg.Register(cityPath, "corrupt-city"); err != nil {
		t.Fatal(err)
	}

	cr := newCityRegistry()
	var stdout, stderr strings.Builder
	started := time.Now()
	reconcileCities(context.Background(), reg, cr, supervisor.PublicationConfig{}, &stdout, &stderr)
	elapsed := time.Since(started)

	if !strings.Contains(stderr.String(), "city runtime:") {
		t.Fatalf("the supervisor did not fail the boot at the city runtime: stderr: %s", stderr.String())
	}
	for _, want := range []string{"PRAGMA quick_check", "gc storage snapshot restore"} {
		if !strings.Contains(stderr.String(), want) {
			t.Fatalf("the recorded init failure does not name %q: %s", want, stderr.String())
		}
	}
	for _, forbidden := range []string{"stale name-claim sweep", "startup watchdog"} {
		if strings.Contains(stderr.String(), forbidden) {
			t.Fatalf("the refused boot reached %q, which exists only past a runtime that was never built: %s", forbidden, stderr.String())
		}
	}
	if elapsed > 60*time.Second {
		t.Fatalf("the refused boot took %s; want it well inside the 5m startup timeout", elapsed)
	}
}
