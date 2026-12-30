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

// userConfigBootstrapBD stands in for how bd finds its user config before it
// bootstraps its metrics defaults (beads internal/config user_config_path.go
// and internal/metrics userconfig.go). The user config is under
// $XDG_CONFIG_HOME, else $HOME/.config. A metrics opt-out there stops the
// bootstrap; with no opt-out found, bd writes $HOME/.config/bd/config.yaml,
// which it ranks above the XDG one.
const userConfigBootstrapBD = "#!/bin/sh\n" +
	"if grep -q 'disabled: true' \"${XDG_CONFIG_HOME:-$HOME/.config}/bd/config.yaml\" 2>/dev/null; then exit 0; fi\n" +
	"mkdir -p \"$HOME/.config/bd\" && printf 'metrics:\\n  disabled: false\\n' > \"$HOME/.config/bd/config.yaml\"\n"

// TestRunConditionGateBdReadsTheRunnersUserConfig is the regression for a gate
// overriding the bd user config of the process that runs it. The process
// keeps bd's user config under its own XDG_CONFIG_HOME and opted out of bd
// metrics there. Gates did not get XDG_CONFIG_HOME, so a gate's bd looked for
// the user config in $HOME/.config, found no opt-out, and wrote bd's metrics
// defaults to $HOME/.config/bd/config.yaml. bd ranks that file above the XDG
// one, so metrics came back on for every bd under that HOME.
func TestRunConditionGateBdReadsTheRunnersUserConfig(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gate and its bd are POSIX shell scripts")
	}
	runnerHome := t.TempDir()
	xdgConfig := t.TempDir()
	if err := os.MkdirAll(filepath.Join(xdgConfig, "bd"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdgConfig, "bd", "config.yaml"), []byte("metrics:\n  disabled: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", runnerHome)
	t.Setenv("XDG_CONFIG_HOME", xdgConfig)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("BD_DISABLE_METRICS", "")
	t.Setenv("DO_NOT_TRACK", "")

	toolDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(toolDir, "bd"), []byte(userConfigBootstrapBD), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+SafePATH)

	cityDir := t.TempDir()
	script := filepath.Join(cityDir, "gate.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec bd list --json --limit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	result := RunCondition(context.Background(), script, ConditionEnv{BeadID: "gc-1", CityPath: cityDir, StorePath: cityDir}, 5*time.Second, 0)
	if result.Outcome != GatePass {
		t.Fatalf("Outcome = %q, want %q (stderr %q)", result.Outcome, GatePass, result.Stderr)
	}
	shadow := filepath.Join(runnerHome, ".config", "bd", "config.yaml")
	if _, err := os.Stat(shadow); err == nil {
		t.Fatalf("the gate's bd wrote %s, which bd ranks above the runner's %s: it ran without the runner's XDG_CONFIG_HOME", shadow, filepath.Join(xdgConfig, "bd", "config.yaml"))
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// TestConditionEnvCarriesTheXDGDirsAgentsGet pins the gate's XDG base
// directories to what the process running it passes to its agents
// (processenv.ProviderProcessPassthroughEnv): each one the agents get reaches
// the gate with the same value, no other one reaches it, and one the process
// did not set stays out.
func TestConditionEnvCarriesTheXDGDirsAgentsGet(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	base := t.TempDir()
	xdgDirs := []string{"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR"}
	for _, key := range xdgDirs {
		t.Setenv(key, filepath.Join(base, key))
	}

	agent := processenv.ProviderProcessPassthroughEnv()
	gate := environLookup(t, ConditionEnv{BeadID: "gc-1", CityPath: "/city"})
	var agentDirs []string
	for _, key := range xdgDirs {
		agentValue, agentGets := agent[key]
		gateValue, gateGets := gate[key]
		if agentGets != gateGets || agentValue != gateValue {
			t.Errorf("%s: gate = %q (present %v), agents = %q (present %v); a gate gets exactly the XDG directories agents get", key, gateValue, gateGets, agentValue, agentGets)
		}
		if agentGets {
			agentDirs = append(agentDirs, key)
		}
	}
	if len(agentDirs) == 0 {
		t.Fatal("agents get no XDG directory; the parity check above checked nothing")
	}

	for _, key := range agentDirs {
		t.Setenv(key, "")
	}
	gate = environLookup(t, ConditionEnv{BeadID: "gc-1", CityPath: "/city"})
	for _, key := range agentDirs {
		if got, ok := gate[key]; ok {
			t.Errorf("%s = %q, want it absent when the runner set none", key, got)
		}
	}
}
