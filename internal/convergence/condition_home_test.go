package convergence

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/processenv"
)

// TestRunConditionGateBdRunsUnderTheRunnersHome is the regression for a gate
// giving bd a second HOME. Gates ran with HOME=<city>, so a gate's bd kept its
// root binding key at <city>/.beads/private/root-binding.key, while the
// supervisor's bd and every agent's bd, which run with the supervisor's HOME,
// used ~/.beads/private/root-binding.key. Two keys on one proxied store make bd
// re-bind the store's root_password back and forth, and under bd 1.5.0
// concurrent re-binds lose it: every bd call on that store then fails until
// the server is restarted by hand.
//
// The gate calls bd by name, as pack check scripts do. The bd it runs is the
// one the controller resolved, and it reports the HOME it got.
func TestRunConditionGateBdRunsUnderTheRunnersHome(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gate and its bd are POSIX shell scripts")
	}
	runnerHome := t.TempDir()
	t.Setenv("HOME", runnerHome)
	t.Setenv("GC_HOME", t.TempDir())

	toolDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(toolDir, "bd"), []byte("#!/bin/sh\nprintf '%s' \"$HOME\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+SafePATH)

	cityDir := t.TempDir()
	script := filepath.Join(cityDir, "gate.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec bd show gc-1 --json\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	result := RunCondition(context.Background(), script, ConditionEnv{BeadID: "gc-1", CityPath: cityDir, StorePath: cityDir}, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want %q (stderr %q)", result.Outcome, GatePass, result.Stderr)
	}
	if result.Stdout != runnerHome {
		t.Fatalf("the gate's bd ran with HOME=%q, want the runner's HOME %q: bd would keep its root binding key in %s, a second key beside %s",
			result.Stdout,
			runnerHome,
			filepath.Join(result.Stdout, ".beads", "private", "root-binding.key"),
			filepath.Join(runnerHome, ".beads", "private", "root-binding.key"))
	}
}

// TestConditionEnvHOMEIsTheRunnersHome pins the gate's HOME: that of the
// process running the gate, the same HOME that process gives the agents it
// starts (processenv.ProviderProcessPassthroughEnv), never the city directory.
// A script that needs the city still gets it by name.
func TestConditionEnvHOMEIsTheRunnersHome(t *testing.T) {
	runnerHome := t.TempDir()
	t.Setenv("HOME", runnerHome)
	cityDir := t.TempDir()

	lookup := environLookup(t, ConditionEnv{BeadID: "gc-1", CityPath: cityDir})

	if got := lookup["HOME"]; got != runnerHome {
		t.Fatalf("HOME = %q, want the runner's HOME %q, not the city %q", got, runnerHome, cityDir)
	}
	if agentHome := processenv.ProviderProcessPassthroughEnv()["HOME"]; lookup["HOME"] != agentHome {
		t.Errorf("gate HOME = %q, agent HOME = %q: a gate's bd and an agent's bd must resolve one HOME", lookup["HOME"], agentHome)
	}
	for _, key := range []string{"GC_CITY", "GC_CITY_PATH"} {
		if got := lookup[key]; got != cityDir {
			t.Errorf("%s = %q, want the city path %q", key, got, cityDir)
		}
	}
}

// TestConditionEnvHOMEFallsBackWithoutARunnerHome keeps the fallback for a
// runner with no HOME at all: the city directory, else the temp directory, so
// a gate always has a HOME.
func TestConditionEnvHOMEFallsBackWithoutARunnerHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("GC_HOME", t.TempDir())
	cityDir := t.TempDir()

	if got := environLookup(t, ConditionEnv{CityPath: cityDir})["HOME"]; got != cityDir {
		t.Errorf("HOME = %q with no runner HOME, want the city path %q", got, cityDir)
	}
	if got := environLookup(t, ConditionEnv{})["HOME"]; got != os.TempDir() {
		t.Errorf("HOME = %q with no runner HOME and no city, want the temp dir %q", got, os.TempDir())
	}
}
