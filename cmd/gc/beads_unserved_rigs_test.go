package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// writeCanonicalBdScriptSpy writes the canonical bd provider script — named
// gc-beads-bd.sh so the lifecycle classifies the city as the managed-Dolt
// provider — as a spy: every op is logged as its tab-separated argv, "init"
// fails for exactly one scope directory with the provider's own
// data-safety refusal, and every other op succeeds. Unlike
// writeOneScopeFailingBeadsSpy this exercises the canonical machinery
// (per-scope metadata materialization, routes) around the refusal.
func writeCanonicalBdScriptSpy(t *testing.T, cityPath, logFile, failingScope string) string {
	t.Helper()
	content := `#!/bin/sh
{ printf '%s\t' "$@"; echo; } >> "` + logFile + `"
case "$1" in
  init)
    if [ "$2" = "` + failingScope + `" ]; then
      echo "` + managedDoltUnreachableFragment + ` '${4:-$3}'; refusing to force-reinitialize (data-safety). retry once the Dolt server is reachable." >&2
      exit 1
    fi
    mkdir -p "$2/.beads"
    ;;
esac
exit 0
`
	script := filepath.Join(cityPath, "gc-beads-bd.sh")
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatalf("write canonical bd spy: %v", err)
	}
	return script
}

// snapshotScopeFiles captures every file under dir, recursively, as
// path → content, so a test can prove a scope's contents did not change
// across a lifecycle run. A missing dir snapshots as empty.
func snapshotScopeFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) {
				return nil
			}
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %q: %v", dir, err)
	}
	return files
}

// readRoutesFile returns the contents of scope's routes.jsonl.
func readRoutesFile(t *testing.T, scope string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(scope, ".beads", "routes.jsonl"))
	if err != nil {
		t.Fatalf("read routes for %q: %v", scope, err)
	}
	return string(data)
}

// scopeGainedOnlySharedServerPin checks that a scope's contents survived a
// lifecycle run unchanged except for the one file gc is allowed to write
// while ATTEMPTING a rig's init: the .beads/config.yaml client pin that
// opts the scope out of bd's shared-server mode. That pin is written by the
// pre-init normalization before the provider gets a say (the provider reads
// it during init), so it can land in a scope whose init is then refused —
// it claims no store, and deleting files from a scope the provider just
// called unsafe would be worse than leaving it. Everything else — and any
// removal — is a violation.
func scopeGainedOnlySharedServerPin(t *testing.T, before, after map[string]string) {
	t.Helper()
	for path, content := range before {
		got, ok := after[path]
		if !ok {
			t.Errorf("the unserved rig's scope lost %q under the lifecycle", path)
			continue
		}
		if got != content {
			t.Errorf("the unserved rig's %q changed under the lifecycle:\nbefore = %q\nafter  = %q", path, content, got)
		}
	}
	for path, content := range after {
		if _, ok := before[path]; ok {
			continue
		}
		if path != "config.yaml" {
			t.Errorf("the unserved rig's scope gained %q under the lifecycle", path)
			continue
		}
		if !strings.Contains(content, "shared-server: false") {
			t.Errorf("config.yaml gained in the unserved rig's scope is not the shared-server-off pin:\n%s", content)
		}
	}
}

// TestStartBeadsLifecycleWritesNothingIntoAnUnservedRigsScope pins the
// data-safety half of the #6181 degrade: a rig whose init the provider
// refused must come out of the lifecycle with its scope carrying no store
// claims — no canonical metadata stamped over an uninitialized store, no
// routes.jsonl (see scopeGainedOnlySharedServerPin for the one client pin
// that may precede the refusal) — while the served scopes are normalized
// and routed as usual, and still name the unserved rig in their routes
// tables so its work is reachable the moment its store returns.
func TestStartBeadsLifecycleWritesNothingIntoAnUnservedRigsScope(t *testing.T) {
	t.Run("canonical bd provider", func(t *testing.T) {
		clearGCEnv(t)
		cityPath := filepath.Join(t.TempDir(), "city")
		qcorePath := filepath.Join(cityPath, "rigs", "qcore")
		t3codePath := filepath.Join(cityPath, "rigs", "t3code")
		for _, dir := range []string{qcorePath, t3codePath} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("mkdir %q: %v", dir, err)
			}
		}
		logFile := filepath.Join(t.TempDir(), "canonical-ops.log")
		script := writeCanonicalBdScriptSpy(t, cityPath, logFile, qcorePath)
		cityConfig := "# The canonical bd provider as gc start finds it after gc init.\n" +
			"[workspace]\nname = \"test-city\"\n\n[beads]\nprovider = \"exec:" + script + "\"\n\n" +
			"[[rigs]]\nname = \"qcore\"\npath = \"" + qcorePath + "\"\n\n" +
			"[[rigs]]\nname = \"t3code\"\npath = \"" + t3codePath + "\"\n"
		if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte(cityConfig), 0o644); err != nil {
			t.Fatalf("write city.toml: %v", err)
		}
		useBdSchemaNoticesForTest(t)
		cleanupManagedDoltTestCity(t, cityPath)
		t.Cleanup(func() { bootCityStores.Delete(filepath.Clean(cityPath)) })
		cfg, err := loadCityConfig(cityPath, io.Discard)
		if err != nil {
			t.Fatalf("load city config: %v", err)
		}
		// Materialize the canonical scope files once, as a healthy boot
		// before the outage would have, then take the rigs back to their
		// pre-normalization state — the outage's "store never initialized"
		// shape — while the city's own binding survives it.
		if err := normalizeCanonicalBdScopeFiles(cityPath, cfg, io.Discard); err != nil {
			t.Fatalf("setup normalize: %v", err)
		}
		for _, rigPath := range []string{qcorePath, t3codePath} {
			if err := os.Remove(scopeMetadataJSONPath(rigPath)); err != nil && !os.IsNotExist(err) {
				t.Fatalf("remove %q metadata: %v", rigPath, err)
			}
		}
		// The city's proxied-server binding refuses to boot without its
		// store directory present.
		if err := os.MkdirAll(filepath.Join(cityPath, ".beads", "dolt"), 0o755); err != nil {
			t.Fatalf("mkdir city dolt dir: %v", err)
		}

		before := snapshotScopeFiles(t, filepath.Join(qcorePath, ".beads"))
		var stderr bytes.Buffer
		err = startBeadsLifecycle(cityPath, "test-city", cfg, &stderr)
		if err != nil {
			t.Fatalf("startBeadsLifecycle refused the whole city for one refused rig: %v", err)
		}
		if !stderrLineReportsUnserved(stderr.String(), "qcore") {
			t.Fatalf("stderr = %q, want the unserved-rig report naming qcore", stderr.String())
		}
		if after := snapshotScopeFiles(t, filepath.Join(qcorePath, ".beads")); !reflect.DeepEqual(before, after) {
			scopeGainedOnlySharedServerPin(t, before, after)
		}
		if _, err := os.Stat(scopeMetadataJSONPath(qcorePath)); !os.IsNotExist(err) {
			t.Fatalf("metadata.json was stamped into the unserved rig's scope: stat err = %v", err)
		}
		if _, err := os.Stat(filepath.Join(qcorePath, ".beads", "routes.jsonl")); !os.IsNotExist(err) {
			t.Fatalf("routes.jsonl was written into the unserved rig's scope: stat err = %v", err)
		}
		// The served scopes were served as usual: t3code's init ran (the spy
		// logged it; a real bd init would write the scope's metadata at this
		// point — the spy has no store to write, so the op log is the
		// evidence), and both served scopes were routed.
		if !initScopeRecorded(recordedInitScopes(readSpyOps(t, logFile)), t3codePath) {
			t.Fatal("served rig t3code was never initialized; the degrade must leave healthy rigs served")
		}
		qcorePrefix := config.DeriveBeadsPrefix("qcore")
		t3codePrefix := config.DeriveBeadsPrefix("t3code")
		for _, scope := range []string{cityPath, t3codePath} {
			routes := readRoutesFile(t, scope)
			for _, prefix := range []string{qcorePrefix, t3codePrefix} {
				if !strings.Contains(routes, `"prefix":"`+prefix+`"`) {
					t.Fatalf("routes for scope %q do not name prefix %q:\n%s", scope, prefix, routes)
				}
			}
		}
	})
	t.Run("missing rig path", func(t *testing.T) {
		cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "gone", "healthy")
		useBdSchemaNoticesForTest(t)
		missingPath := filepath.Join(t.TempDir(), "does-not-exist")
		cfg.Rigs[0].Path = missingPath
		old := startBeadsLifecycleInitRig
		startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
			if dir == missingPath {
				return errors.New("exec beads init: " + managedDoltUnreachableFragment + " 'gone'; refusing to force-reinitialize (data-safety)")
			}
			return nil
		}
		t.Cleanup(func() { startBeadsLifecycleInitRig = old })

		var stderr bytes.Buffer
		err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr)
		if err != nil {
			t.Fatalf("startBeadsLifecycle refused the whole city for one refused rig: %v", err)
		}
		if !stderrLineReportsUnserved(stderr.String(), "gone") {
			t.Fatalf("stderr = %q, want the unserved-rig report naming gone", stderr.String())
		}
		if _, err := os.Stat(missingPath); !os.IsNotExist(err) {
			t.Fatalf("the missing rig path was created by the lifecycle: stat err = %v", err)
		}
		// Both served scopes' routes still name the unserved rig.
		gonePrefix := config.DeriveBeadsPrefix("gone")
		healthyPrefix := config.DeriveBeadsPrefix("healthy")
		for _, scope := range []string{cityPath, cfg.Rigs[1].Path} {
			routes := readRoutesFile(t, scope)
			for _, prefix := range []string{gonePrefix, healthyPrefix} {
				if !strings.Contains(routes, `"prefix":"`+prefix+`"`) {
					t.Fatalf("routes for scope %q do not name prefix %q:\n%s", scope, prefix, routes)
				}
			}
		}
	})
}

// recordedInitOps returns, in order, the argv of every "init" op the spy
// logged for dir.
func recordedInitOps(ops [][]string, dir string) [][]string {
	var inits [][]string
	for _, op := range ops {
		if len(op) >= 2 && op[0] == "init" && op[1] == dir {
			inits = append(inits, op)
		}
	}
	return inits
}

// TestStartBeadsLifecycleInitsAProviderRefusedRigOncePerRun pins the retry
// economy of the degrade: the provider's data-safety refusal is not
// transient — the reload path's retryable-lifecycle whitelist never matches
// it — so one lifecycle run asks the provider to init the refused scope
// exactly once, and the next run (a reload, a restart) asks again, once.
// One ask per run keeps the refusal cheap while the rig still converges the
// moment its store returns.
func TestStartBeadsLifecycleInitsAProviderRefusedRigOncePerRun(t *testing.T) {
	cityPath, qcorePath, t3codePath, logFile := newTwoRigDegradeCity(t, degradeFailQcore)
	cfg := twoRigDegradeConfig(qcorePath, t3codePath)

	for run := 1; run <= 2; run++ {
		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("run %d: startBeadsLifecycle refused the whole city: %v", run, err)
		}
		if !strings.Contains(stderr.String(), "refusing to force-reinitialize (data-safety)") {
			t.Fatalf("run %d: stderr = %q, want the provider's data-safety refusal carried into the report", run, stderr.String())
		}
	}

	ops := readSpyOps(t, logFile)
	for _, dir := range []string{qcorePath, t3codePath, cityPath} {
		inits := recordedInitOps(ops, dir)
		if len(inits) != 2 {
			t.Fatalf("scope %q was init-requested %d time(s) across two runs, want exactly one per run; ops=%v", dir, len(inits), spyOpSummaries(ops))
		}
		if len(inits[0]) != len(inits[1]) || inits[0][0] != inits[1][0] {
			t.Fatalf("the two init requests for %q differ in shape: %v vs %v", dir, inits[0], inits[1])
		}
	}
}
