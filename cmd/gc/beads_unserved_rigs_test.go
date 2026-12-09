package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/config"
)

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
