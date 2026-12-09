package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

// snapshotScopeTree returns every regular file under root as its path
// relative to root mapped to its bytes; a missing root is an empty snapshot.
func snapshotScopeTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) && path == root {
				return filepath.SkipDir
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("snapshot %s: %v", root, err)
	}
	return files
}

// unservedManagedBdCityFixture is a managed-bd city (exec provider named
// gc-beads-bd.sh) whose own scope is bound to a store gc does not serve, so
// only the rig half of the lifecycle — init, normalization and routes — runs.
// Each rig in rigs is an existing directory whose .beads holds a config.yaml
// and no metadata.json, unless missing names it, in which case its path does
// not exist. Rig init goes through the startBeadsLifecycleInitRig seam and
// fails for the rig named failing.
func unservedManagedBdCityFixture(t *testing.T, failing string, rigs []string, missing map[string]bool) (string, *config.City, map[string]string) {
	t.Helper()
	clearGCEnv(t)
	cityPath := t.TempDir()
	script := writeManagedBdTestScript(t, "#!/bin/sh\nexit 0\n")
	t.Setenv("GC_BEADS", "exec:"+script)
	t.Setenv("GC_BEADS_SCOPE_ROOT", cityPath)
	if err := os.WriteFile(filepath.Join(cityPath, "city.toml"), []byte("[workspace]\nname = \"test-city\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeOpaqueBindingScopeFixture(t, cityPath)
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}}
	paths := map[string]string{}
	for _, name := range rigs {
		path := filepath.Join(cityPath, "rigs", name)
		paths[name] = path
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: name, Path: path})
		if missing[name] {
			continue
		}
		if err := os.MkdirAll(filepath.Join(path, ".beads"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, ".beads", "config.yaml"), []byte("issue_prefix: "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := startBeadsLifecycleInitRig
	startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
		if dir == paths[failing] {
			return errors.New("exec beads init: " + managedDoltUnreachableFragment + " 'qc'; refusing to force-reinitialize (data-safety)")
		}
		return nil
	}
	t.Cleanup(func() { startBeadsLifecycleInitRig = old })
	return cityPath, cfg, paths
}

// routesListPrefixes reports whether dir/.beads/routes.jsonl lists every
// prefix.
func routesListPrefixes(t *testing.T, dir string, prefixes ...string) bool {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, ".beads", "routes.jsonl"))
	if err != nil {
		t.Fatalf("read routes for %s: %v", dir, err)
	}
	for _, prefix := range prefixes {
		if !strings.Contains(string(data), `"prefix":"`+prefix+`"`) {
			return false
		}
	}
	return true
}

// TestStartBeadsLifecycleWritesNothingIntoAnUnservedRigsScope pins that the
// boot lifecycle writes nothing into a rig whose init failed — no
// materialized metadata.json (which would carry the proxied-server marker
// only a fresh init may write), no config.yaml rewrite, no port mirror and no
// routes — while it still normalizes and routes the rigs it serves.
func TestStartBeadsLifecycleWritesNothingIntoAnUnservedRigsScope(t *testing.T) {
	t.Run("existing scope", func(t *testing.T) {
		cityPath, cfg, paths := unservedManagedBdCityFixture(t, "qcore", []string{"qcore", "t3code"}, nil)
		before := snapshotScopeTree(t, filepath.Join(paths["qcore"], ".beads"))

		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("startBeadsLifecycle: %v", err)
		}
		after := snapshotScopeTree(t, filepath.Join(paths["qcore"], ".beads"))
		if len(after) != len(before) {
			t.Fatalf("unserved rig's .beads files = %v, want exactly %v", scopeTreeNames(after), scopeTreeNames(before))
		}
		for name, data := range before {
			if after[name] != data {
				t.Fatalf("unserved rig's .beads/%s = %q, want %q unchanged", name, after[name], data)
			}
		}
		if _, err := os.Stat(scopeMetadataJSONPath(paths["t3code"])); err != nil {
			t.Fatalf("served rig's metadata.json was not materialized (normalization did not run): %v", err)
		}
		qcorePrefix, t3codePrefix := cfg.Rigs[0].EffectivePrefix(), cfg.Rigs[1].EffectivePrefix()
		for _, dir := range []string{cityPath, paths["t3code"]} {
			if !routesListPrefixes(t, dir, qcorePrefix, t3codePrefix) {
				t.Fatalf("routes for %s do not list both rigs' prefixes %q and %q", dir, qcorePrefix, t3codePrefix)
			}
		}
		if unservedRigReportLine(stderr.String(), "qcore") == "" {
			t.Fatalf("stderr does not report qcore unserved:\n%s", stderr.String())
		}
	})

	t.Run("missing rig path", func(t *testing.T) {
		cityPath, cfg, paths := unservedManagedBdCityFixture(t, "qcore", []string{"qcore", "t3code"}, map[string]bool{"qcore": true})

		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("startBeadsLifecycle: %v", err)
		}
		if _, err := os.Stat(paths["qcore"]); !os.IsNotExist(err) {
			t.Fatalf("stat unserved rig path err = %v, want it still missing", err)
		}
		qcorePrefix, t3codePrefix := cfg.Rigs[0].EffectivePrefix(), cfg.Rigs[1].EffectivePrefix()
		for _, dir := range []string{cityPath, paths["t3code"]} {
			if !routesListPrefixes(t, dir, qcorePrefix, t3codePrefix) {
				t.Fatalf("routes for %s do not list both rigs' prefixes", dir)
			}
		}
	})
}

func scopeTreeNames(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// TestStartBeadsLifecycleInitsAProviderRefusedRigOncePerRun pins that a rig
// whose init the provider refuses for data safety is asked exactly once per
// run, with the same argv shape as a healthy rig (nothing forces it), and
// that the refusal is reported verbatim each time while the lifecycle
// succeeds.
func TestStartBeadsLifecycleInitsAProviderRefusedRigOncePerRun(t *testing.T) {
	clearGCEnv(t)
	cityPath := filepath.Join(t.TempDir(), "city")
	qcorePath := filepath.Join(cityPath, "rigs", "qcore")
	t3codePath := filepath.Join(cityPath, "rigs", "t3code")
	for _, dir := range []string{qcorePath, t3codePath} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	logFile := filepath.Join(t.TempDir(), "beads-ops.log")
	t.Setenv("GC_BEADS", "exec:"+writeOneRigFailingBeadsSpy(t, logFile, qcorePath))
	cleanupManagedDoltTestCity(t, cityPath)
	cfg := &config.City{Workspace: config.Workspace{Name: "test-city"}, Rigs: []config.Rig{
		{Name: "qcore", Path: qcorePath},
		{Name: "t3code", Path: t3codePath},
	}}

	seen := 0
	for run := 1; run <= 2; run++ {
		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("run %d: startBeadsLifecycle: %v", run, err)
		}
		ops := readSpyOps(t, logFile)
		runOps := ops[seen:]
		seen = len(ops)
		var qcoreInits, t3codeInits [][]string
		for _, op := range runOps {
			if len(op) < 2 || op[0] != "init" {
				continue
			}
			switch op[1] {
			case qcorePath:
				qcoreInits = append(qcoreInits, op)
			case t3codePath:
				t3codeInits = append(t3codeInits, op)
			}
		}
		if len(qcoreInits) != 1 {
			t.Fatalf("run %d: qcore init ops = %v, want exactly one", run, qcoreInits)
		}
		if len(t3codeInits) != 1 {
			t.Fatalf("run %d: t3code init ops = %v, want exactly one", run, t3codeInits)
		}
		if len(qcoreInits[0]) != len(t3codeInits[0]) {
			t.Fatalf("run %d: qcore init argv %q differs in shape from t3code's %q", run, qcoreInits[0], t3codeInits[0])
		}
		line := unservedRigReportLine(stderr.String(), "qcore")
		if !strings.Contains(line, managedDoltUnreachableFragment) || !strings.Contains(line, "refusing to force-reinitialize (data-safety). retry once the Dolt server is reachable.") {
			t.Fatalf("run %d: unserved-rig line = %q, want the provider's refusal verbatim; stderr:\n%s", run, line, stderr.String())
		}
	}
}

// TestStartBeadsLifecycleLeavesFailedRigsUnservedEdgeCases pins the edges of
// leaving a rig unserved: every rig failing still leaves the city served, a
// suspended rig whose init is attempted and fails is left unserved like any
// other, and a rig with no path is skipped without a report.
func TestStartBeadsLifecycleLeavesFailedRigsUnservedEdgeCases(t *testing.T) {
	t.Run("every rig fails", func(t *testing.T) {
		cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "qcore", "t3code")
		useBdSchemaNoticesForTest(t)
		old := startBeadsLifecycleInitRig
		startBeadsLifecycleInitRig = func(string, string, string) error { return errors.New("exec beads init: unreachable") }
		t.Cleanup(func() { startBeadsLifecycleInitRig = old })

		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("startBeadsLifecycle: %v", err)
		}
		for _, rig := range []string{"qcore", "t3code"} {
			if unservedRigReportLine(stderr.String(), rig) == "" {
				t.Fatalf("stderr does not report %s unserved:\n%s", rig, stderr.String())
			}
		}
	})

	t.Run("suspended rig fails", func(t *testing.T) {
		cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "qcore", "t3code")
		useBdSchemaNoticesForTest(t)
		cfg.Rigs[0].Suspended = true
		var inited []string
		old := startBeadsLifecycleInitRig
		startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
			inited = append(inited, dir)
			if dir == cfg.Rigs[0].Path {
				return errors.New("exec beads init: unreachable")
			}
			return nil
		}
		t.Cleanup(func() { startBeadsLifecycleInitRig = old })

		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("startBeadsLifecycle: %v", err)
		}
		if len(inited) != 2 {
			t.Fatalf("rigs initialized = %v, want both", inited)
		}
		if unservedRigReportLine(stderr.String(), "qcore") == "" {
			t.Fatalf("stderr does not report the suspended rig unserved:\n%s", stderr.String())
		}
	})

	t.Run("empty-path rig is skipped silently", func(t *testing.T) {
		cityPath, cfg := startBeadsLifecycleFixtureForTest(t, "qcore")
		useBdSchemaNoticesForTest(t)
		cfg.Rigs = append(cfg.Rigs, config.Rig{Name: "pathless"})
		var inited []string
		old := startBeadsLifecycleInitRig
		startBeadsLifecycleInitRig = func(_ string, dir, _ string) error {
			inited = append(inited, dir)
			return errors.New("exec beads init: unreachable")
		}
		t.Cleanup(func() { startBeadsLifecycleInitRig = old })

		var stderr bytes.Buffer
		if err := startBeadsLifecycle(cityPath, "test-city", cfg, &stderr); err != nil {
			t.Fatalf("startBeadsLifecycle: %v", err)
		}
		if len(inited) != 1 {
			t.Fatalf("rigs initialized = %v, want only the rig with a path", inited)
		}
		if strings.Contains(stderr.String(), "pathless") {
			t.Fatalf("stderr mentions the pathless rig:\n%s", stderr.String())
		}
	})
}

// TestUnservedRigsOnlyFailsClosedOnWrappedErrors pins that only the bare
// partial result counts as "every scope but these rigs was served": a fatal
// error that wraps or joins one still fails. The partial result names every
// rig and keeps each rig's cause reachable.
func TestUnservedRigsOnlyFailsClosedOnWrappedErrors(t *testing.T) {
	causeA := errors.New("managed Dolt server unreachable")
	causeB := errors.New("context deadline exceeded")
	partial := &unservedRigsError{rigs: []unservedRig{{name: "qcore", err: causeA}, {name: "t3code", err: causeB}}}

	if got, ok := unservedRigsOnly(partial); !ok || got != partial {
		t.Fatalf("unservedRigsOnly(bare) = %v, %v; want the partial result", got, ok)
	}
	for name, err := range map[string]error{
		"wrapped": fmt.Errorf("writing routes: %w", partial),
		"joined":  errors.Join(errors.New("init city beads: boom"), partial),
		"nil":     nil,
		"plain":   causeA,
	} {
		if _, ok := unservedRigsOnly(err); ok {
			t.Fatalf("unservedRigsOnly(%s) accepted %v", name, err)
		}
	}
	msg := partial.Error()
	for _, want := range []string{`init rig "qcore" beads: managed Dolt server unreachable; leaving the rig unserved`, `init rig "t3code" beads: context deadline exceeded; leaving the rig unserved`} {
		if !strings.Contains(msg, want) {
			t.Fatalf("Error() = %q, want it to contain %q", msg, want)
		}
	}
	if !errors.Is(partial, causeA) || !errors.Is(partial, causeB) {
		t.Fatalf("errors.Is does not reach every rig's cause through %v", partial)
	}
}
