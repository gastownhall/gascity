package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/supervisor"
)

// restartDriftCities stands up the AC-7 scene around driftCheckEnv: city B
// (the gc restart target, bootstrapped and registered) and city A
// (production, registered on the same supervisor), with binary drift
// detected. It returns B's path.
func restartDriftCities(t *testing.T) string {
	t.Helper()
	cityPath, setCommit := driftCheckEnv(t, "old-build-id")
	setCommit("new-build-id") // local commit differs → drift

	oldDry, oldNoAR := dryRunMode, noAutoRestartMode
	dryRunMode, noAutoRestartMode = false, false
	t.Cleanup(func() { dryRunMode, noAutoRestartMode = oldDry, oldNoAR })
	oldAllow := allowSupervisorRestartMode
	allowSupervisorRestartMode = false
	t.Cleanup(func() { allowSupervisorRestartMode = oldAllow })

	reg := supervisor.NewRegistry(supervisor.RegistryPath())

	// City B: a bootstrapped, registered restart target.
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeCityToml(t, cityPath, "[workspace]\nname = \"bright-lights\"\n")
	if err := reg.Register(cityPath, "bright-lights"); err != nil {
		t.Fatalf("registering bright-lights: %v", err)
	}

	// City A: another registered city riding the same supervisor.
	productionCity := t.TempDir()
	writeCityToml(t, productionCity, "[workspace]\nname = \"production\"\n")
	if err := reg.Register(productionCity, "production"); err != nil {
		t.Fatalf("registering production: %v", err)
	}
	return cityPath
}

// TestCmdRestartRefusesSharedSupervisorDriftBeforeStopLeg pins AC-7: with
// cities A and B registered and binary drift detected, `gc restart B`
// without --allow-supervisor-restart exits 1 before the stop leg runs, and
// B stays registered.
func TestCmdRestartRefusesSharedSupervisorDriftBeforeStopLeg(t *testing.T) {
	cityPath := restartDriftCities(t)

	oldStop := restartStopHook
	restartStopHook = func(_ []string, _ io.Writer, _ io.Writer, _ time.Duration, _ bool) int {
		t.Fatal("gc restart reached the stop leg despite a refused shared-supervisor drift restart")
		return 1
	}
	t.Cleanup(func() { restartStopHook = oldStop })

	var stdout, stderr bytes.Buffer
	if code := cmdRestartJSON([]string{cityPath}, &stdout, &stderr, false); code != 1 {
		t.Fatalf("gc restart code = %d, want 1\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{"production", "--allow-supervisor-restart"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}

	entries, err := supervisor.NewRegistry(supervisor.RegistryPath()).List()
	if err != nil {
		t.Fatal(err)
	}
	var haveB, haveA bool
	for _, e := range entries {
		switch e.EffectiveName() {
		case "bright-lights":
			haveB = true
		case "production":
			haveA = true
		}
	}
	if !haveB || !haveA {
		t.Fatalf("registry after refused restart = %+v, want bright-lights and production both still registered", entries)
	}
}

// TestCmdRestartAllowSupervisorRestartReachesStopLeg is the flag companion:
// with the operator's authorization the preflight passes and the restart
// proceeds into its stop leg (which the test short-circuits).
func TestCmdRestartAllowSupervisorRestartReachesStopLeg(t *testing.T) {
	cityPath := restartDriftCities(t)

	oldAllow := allowSupervisorRestartMode
	allowSupervisorRestartMode = true
	t.Cleanup(func() { allowSupervisorRestartMode = oldAllow })

	stops := 0
	oldStop := restartStopHook
	restartStopHook = func(_ []string, _ io.Writer, _ io.Writer, _ time.Duration, _ bool) int {
		stops++
		return 1 // short-circuit before the start leg
	}
	t.Cleanup(func() { restartStopHook = oldStop })

	var stdout, stderr bytes.Buffer
	if code := cmdRestartJSON([]string{cityPath}, &stdout, &stderr, false); code != 1 {
		t.Fatalf("gc restart code = %d, want 1 from the stop hook\nstdout:\n%s\nstderr:\n%s", code, stdout.String(), stderr.String())
	}
	if stops != 1 {
		t.Fatalf("stop leg runs = %d, want 1 with --allow-supervisor-restart", stops)
	}
	if strings.Contains(stderr.String(), "error: supervisor binary drift") {
		t.Fatalf("stderr has a drift refusal despite --allow-supervisor-restart:\n%s", stderr.String())
	}
}
