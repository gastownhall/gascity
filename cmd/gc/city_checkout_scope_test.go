package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// A checkout or worktree of a city repo carries city.toml but not the
// machine-local .gc/site.toml, so every declared rig is unbound (Path "").
// normalizedRigConfig maps an empty path onto the city root, so each unbound
// rig was reconciled AS the city root: its prefix overwrote the city's own
// .beads/config.yaml, and the last declared rig won (gm-u94m5c: "hc", from
// hold-court, the last [[rigs]] entry in gc-management's city.toml).
func TestSyncConfiguredDoltPortFilesUnboundRigsLeaveCityPrefixAlone(t *testing.T) {
	for _, tc := range []struct {
		name         string
		cityMetadata bool
	}{
		{name: "initialized city", cityMetadata: true},
		{name: "fresh checkout", cityMetadata: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cityDir := t.TempDir()
			if tc.cityMetadata {
				writeScopeMetadata(t, cityDir, map[string]string{
					"database":      "dolt",
					"backend":       "dolt",
					"dolt_mode":     "server",
					"dolt_database": "gm",
				})
			}
			if err := os.MkdirAll(filepath.Join(cityDir, ".beads"), 0o700); err != nil {
				t.Fatal(err)
			}

			rigs := []config.Rig{{Name: "gascity"}, {Name: "hold-court"}}
			requireSyncConfiguredDoltPortFiles(t, cityDir, "bd", config.DoltConfig{}, "gm", rigs)

			cfg := string(mustReadFile(t, filepath.Join(cityDir, ".beads", "config.yaml")))
			for _, needle := range []string{"issue_prefix: gm", "issue-prefix: gm"} {
				if !strings.Contains(cfg, needle) {
					t.Fatalf("city config missing %q after reconciling unbound rigs:\n%s", needle, cfg)
				}
			}
		})
	}
}

// gc bd, run against a directory that merely carries city.toml (a checkout or
// worktree of a city repo, reached by cwd discovery or by --city "$(pwd)"),
// found no managed Dolt and "recovered" one: health failed, recover ran, and a
// managed dolt sql-server plus its scope watchdog started in that directory,
// orphaned under systemd --user (gm-u94m5c). Recovery restarts a server a city
// already had; it must never be a city's first start.
func TestBdRuntimeEnvDoesNotRecoverManagedDoltForNeverInitializedCity(t *testing.T) {
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)

	opsFile := filepath.Join(t.TempDir(), "provider-ops.log")
	script := gcBeadsBdScriptPath(cityPath)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptBody := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$1" >> %q
case "$1" in
  health)
    echo unhealthy >&2
    exit 1
    ;;
esac
exit 0
`, opsFile)
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GC_BEADS", "bd")

	_, _ = bdRuntimeEnvWithError(cityPath)

	ops, err := os.ReadFile(opsFile)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read provider ops: %v", err)
	}
	if strings.Contains(string(ops), "recover") {
		t.Fatalf("provider ops = %q: recovery started a managed Dolt for a city whose bead store was never initialized (no .beads/metadata.json)", strings.TrimSpace(string(ops)))
	}
}

// cityBdStoreShape is one on-disk shape of a city directory's own bd store, with
// the answer cityOwnsInitializedBdStore must give for it. commandLevel is false
// for a shape the retry and runtime-env paths refuse before they ask the
// question (an unreadable metadata.json fails managedBDRecoveryAllowed first),
// so only the predicate tells it apart from an owned city.
type cityBdStoreShape struct {
	name         string
	owned        bool
	commandLevel bool
	build        func(t *testing.T) string
}

func cityBdStoreShapes() []cityBdStoreShape {
	return []cityBdStoreShape{
		{
			name:         "no .beads directory",
			commandLevel: true,
			build:        func(t *testing.T) string { return t.TempDir() },
		},
		{
			name:         ".beads directory without metadata.json",
			commandLevel: true,
			build: func(t *testing.T) string {
				cityPath := t.TempDir()
				if err := os.MkdirAll(filepath.Join(cityPath, ".beads"), 0o755); err != nil {
					t.Fatal(err)
				}
				return cityPath
			},
		},
		{
			name: "metadata.json is a directory",
			build: func(t *testing.T) string {
				cityPath := t.TempDir()
				if err := os.MkdirAll(scopeMetadataJSONPath(cityPath), 0o755); err != nil {
					t.Fatal(err)
				}
				return cityPath
			},
		},
		{
			name:         "initialized store",
			owned:        true,
			commandLevel: true,
			build:        initializedManagedBdCity,
		},
		{
			name:         "initialized store behind a redirect file",
			commandLevel: true,
			build: func(t *testing.T) string {
				cityPath := initializedManagedBdCity(t)
				redirect := []byte(filepath.Join(t.TempDir(), ".beads") + "\n")
				if err := os.WriteFile(filepath.Join(cityPath, ".beads", "redirect"), redirect, 0o644); err != nil {
					t.Fatal(err)
				}
				return cityPath
			},
		},
		{
			name:         "initialized store behind a dangling redirect symlink",
			commandLevel: true,
			build: func(t *testing.T) string {
				cityPath := initializedManagedBdCity(t)
				missing := filepath.Join(t.TempDir(), "missing", ".beads")
				if err := os.Symlink(missing, filepath.Join(cityPath, ".beads", "redirect")); err != nil {
					t.Fatal(err)
				}
				return cityPath
			},
		},
	}
}

// cityOwnsInitializedBdStore is the one question both process-starting calls
// ask: the provider health op in resolvedRuntimeCityDoltTargetContext and the
// recovery in bdCommandRunnerWithManagedRetryErr. It answers yes only for a
// regular .beads/metadata.json with no .beads/redirect beside it, and reads the
// redirect with Lstat, so a dangling redirect symlink is still a redirect.
func TestCityOwnsInitializedBdStore(t *testing.T) {
	for _, shape := range cityBdStoreShapes() {
		t.Run(shape.name, func(t *testing.T) {
			cityPath := shape.build(t)
			if got := cityOwnsInitializedBdStore(cityPath); got != shape.owned {
				t.Fatalf("cityOwnsInitializedBdStore(%s) = %v, want %v", shape.name, got, shape.owned)
			}
		})
	}
}

// A city that does not own an initialized bd store gets no recovery on the
// managed retry path either: recoverManagedBDCommand starts a managed Dolt, and
// recovery must never be a city's first start (gm-u94m5c). The initialized row
// is the control: the same failing command is recovered and retried there.
func TestBdCommandRunnerWithManagedRetryRecoversOnlyForCityWithInitializedStore(t *testing.T) {
	for _, shape := range cityBdStoreShapes() {
		if !shape.commandLevel {
			continue
		}
		t.Run(shape.name, func(t *testing.T) {
			t.Setenv("GC_BEADS", "bd")

			origRunner := beadsExecCommandRunnerWithEnv
			origRecover := recoverManagedBDCommand
			origSleep := bdCommandRetrySleep
			t.Cleanup(func() {
				beadsExecCommandRunnerWithEnv = origRunner
				recoverManagedBDCommand = origRecover
				bdCommandRetrySleep = origSleep
			})

			attempts, recoverCalls, sleeps := 0, 0, 0
			beadsExecCommandRunnerWithEnv = func(_ map[string]string) beads.CommandRunner {
				return func(_ string, _ string, _ ...string) ([]byte, error) {
					attempts++
					msg := "timed out after 2m0s: auto-importing 1927846 bytes from /foo/.beads/issues.jsonl into empty database"
					return nil, fmt.Errorf("%s", msg)
				}
			}
			recoverManagedBDCommand = func(_ string) error {
				recoverCalls++
				return nil
			}
			bdCommandRetrySleep = func(_ time.Duration) { sleeps++ }

			cityPath := shape.build(t)
			runner := bdCommandRunnerWithManagedRetry(cityPath, func(_ string) map[string]string {
				return map[string]string{"GC_DOLT_PORT": "3307"}
			})
			_, err := runner(cityPath, "bd", "list", "--json")
			if err == nil || !strings.Contains(err.Error(), "auto-importing") {
				t.Fatalf("runner error = %v, want the auto-import failure", err)
			}

			wantAttempts, wantRecovers, wantSleeps := 1, 0, 0
			if shape.owned {
				wantAttempts, wantRecovers, wantSleeps = 2, 1, 1
			}
			if attempts != wantAttempts || recoverCalls != wantRecovers || sleeps != wantSleeps {
				t.Fatalf("attempts, recoveries, retry sleeps = %d, %d, %d; want %d, %d, %d",
					attempts, recoverCalls, sleeps, wantAttempts, wantRecovers, wantSleeps)
			}
		})
	}
}

// installUnhealthyBdProvider installs a bd provider script for cityPath whose
// health op fails, and returns the log every op name is appended to.
func installUnhealthyBdProvider(t *testing.T, cityPath string) string {
	t.Helper()
	opsFile := filepath.Join(t.TempDir(), "provider-ops.log")
	script := gcBeadsBdScriptPath(cityPath)
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	scriptBody := fmt.Sprintf(`#!/bin/sh
printf '%%s\n' "$1" >> %q
case "$1" in
  health)
    echo unhealthy >&2
    exit 1
    ;;
esac
exit 0
`, opsFile)
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	return opsFile
}

// The provider health op ahead of a recovery is a process start too: it creates
// .beads/dolt and .gc/runtime/packs/dolt and allocates a port. It runs only for
// a city that owns an initialized store, and only that city's unhealthy
// provider is asked to recover; the initialized row is the control.
func TestBdRuntimeEnvAsksProviderToRecoverOnlyForCityWithInitializedStore(t *testing.T) {
	for _, shape := range cityBdStoreShapes() {
		if !shape.commandLevel {
			continue
		}
		t.Run(shape.name, func(t *testing.T) {
			cityPath := shape.build(t)
			writeMinimalCityToml(t, cityPath)
			opsFile := installUnhealthyBdProvider(t, cityPath)
			t.Setenv("GC_BEADS", "bd")

			_, _ = bdRuntimeEnvWithError(cityPath)

			ops := readProviderOps(t, opsFile)
			if shape.owned {
				if !strings.Contains(strings.Join(ops, "\n"), "recover") {
					t.Fatalf("provider ops = %q: an unhealthy provider of a city with an initialized store was never asked to recover", ops)
				}
				return
			}
			if len(ops) != 0 {
				t.Fatalf("provider ops = %q: the provider was called for a city without an initialized store", ops)
			}
		})
	}
}
