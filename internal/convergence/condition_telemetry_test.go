package convergence

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// metricsBootstrapBD stands in for bd's metrics bootstrap (beads cmd/bd
// main.go, bootstrapMetricsUserConfig). It runs before every bd command, and
// unless BD_DISABLE_METRICS or DO_NOT_TRACK opts out, it writes bd's metrics
// defaults into the user config under HOME. The real one also reads a
// metrics.disabled the user config already holds; this one is only ever run
// under a HOME with no user config.
const metricsBootstrapBD = "#!/bin/sh\n" +
	"if [ -z \"${BD_DISABLE_METRICS:-}${DO_NOT_TRACK:-}\" ]; then\n" +
	"  mkdir -p \"$HOME/.config/bd\" && printf 'metrics:\\n  disabled: false\\n' > \"$HOME/.config/bd/config.yaml\"\n" +
	"fi\n"

// TestRunConditionGateBdHonorsTheRunnersMetricsOptOut is the regression for a
// gate's bd writing the user config of the process that runs the gate. A gate
// runs bd with that process's HOME, but the env whitelist dropped its
// BD_DISABLE_METRICS. So every gate's bd, and gc doctor's gate probe, sent bd
// usage metrics the process had opted out of, and the first one wrote bd's
// metrics defaults into the process's ~/.config/bd/config.yaml. It showed up
// on macOS acceptance: a gc doctor in one test wrote the user config of the
// isolated HOME the package shares, and a later test that needs that HOME
// without one refused to run.
func TestRunConditionGateBdHonorsTheRunnersMetricsOptOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the gate and its bd are POSIX shell scripts")
	}
	runnerHome := t.TempDir()
	t.Setenv("HOME", runnerHome)
	t.Setenv("GC_HOME", t.TempDir())
	t.Setenv("BD_DISABLE_METRICS", "1")
	t.Setenv("DO_NOT_TRACK", "")

	toolDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(toolDir, "bd"), []byte(metricsBootstrapBD), 0o755); err != nil {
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
	userConfig := filepath.Join(runnerHome, ".config", "bd", "config.yaml")
	if _, err := os.Stat(userConfig); err == nil {
		t.Fatalf("the gate's bd wrote %s: it ran without the runner's BD_DISABLE_METRICS=1", userConfig)
	} else if !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

// TestConditionEnvCarriesTheRunnersTelemetryOptOuts pins that every telemetry
// opt-out the process running the gate set reaches the gate unchanged, and
// that one it did not set stays out.
func TestConditionEnvCarriesTheRunnersTelemetryOptOuts(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	want := map[string]string{
		"BD_DISABLE_METRICS":       "1",
		"BD_DISABLE_EVENT_FLUSH":   "1",
		"DO_NOT_TRACK":             "true",
		"DOLT_DISABLE_EVENT_FLUSH": "1",
		"GC_DISABLE_USAGE_METRICS": "1",
	}
	for key, value := range want {
		t.Setenv(key, value)
	}

	lookup := environLookup(t, ConditionEnv{BeadID: "gc-1", CityPath: "/city"})
	for key, value := range want {
		if got, ok := lookup[key]; !ok || got != value {
			t.Errorf("%s = %q (present %v), want the runner's %q", key, got, ok, value)
		}
	}

	for key := range want {
		t.Setenv(key, "")
	}
	lookup = environLookup(t, ConditionEnv{BeadID: "gc-1", CityPath: "/city"})
	for key := range want {
		if got, ok := lookup[key]; ok {
			t.Errorf("%s = %q, want it absent when the runner set none", key, got)
		}
	}
}
