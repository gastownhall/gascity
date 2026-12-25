package main

import (
	"bytes"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type doltStateCityBoundary struct {
	cityA, cityB string
	a, b         managedDoltRuntimeLayout
}

type doltStateCityFile struct {
	data []byte
	info os.FileInfo
}

func newDoltStateCityBoundary(t *testing.T) doltStateCityBoundary {
	t.Helper()
	f := doltStateCityBoundary{cityA: t.TempDir(), cityB: t.TempDir()}
	for _, city := range []string{f.cityA, f.cityB} {
		if err := os.WriteFile(filepath.Join(city, "city.toml"), []byte("[workspace]\nname = 'city-boundary'\n[beads]\nprovider = 'file'\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		layout, err := resolveManagedDoltRuntimeLayoutStrict(city)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(layout.DataDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
			DataDir: layout.DataDir, StartedAt: "2026-12-01T00:00:00Z",
		}); err != nil {
			t.Fatal(err)
		}
		// Zero can never name an OS process. Inspection must not delete
		// even this stale record when operating on the other city.
		if err := os.WriteFile(layout.PIDFile, []byte("0\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		// An identical-byte rewrite is still a forbidden no-PID mutation.
		// Old timestamps make that observable without a timing race.
		for _, path := range []string{layout.StateFile, layout.PIDFile} {
			if err := os.Chtimes(path, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
				t.Fatal(err)
			}
		}
		if city == f.cityA {
			f.a = layout
		} else {
			f.b = layout
		}
	}
	return f
}

func doltStateCityFiles(t *testing.T, city string) map[string]doltStateCityFile {
	t.Helper()
	files := make(map[string]doltStateCityFile)
	err := filepath.Walk(city, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = doltStateCityFile{data: data, info: info}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertDoltStateCityFiles(t *testing.T, city string, before map[string]doltStateCityFile) {
	t.Helper()
	after := doltStateCityFiles(t, city)
	for path, want := range before {
		got, ok := after[path]
		if !ok || !bytes.Equal(got.data, want.data) || !os.SameFile(got.info, want.info) || !got.info.ModTime().Equal(want.info.ModTime()) || got.info.Mode() != want.info.Mode() {
			t.Errorf("city file changed outside the command's mutation contract: %s\nbefore: %q\nafter: %q (exists=%t)", path, want.data, got.data, ok)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("command created an unexpected city file: %s", path)
		}
	}
}

func TestDoltStateExplicitCityIgnoresOtherCityEnvironment(t *testing.T) {
	for _, projection := range []string{"runtime_dir", "pack_and_runtime_dirs", "all_runtime_paths"} {
		t.Run(projection, func(t *testing.T) {
			for _, verb := range []string{"runtime-layout", "allocate-port", "inspect-managed", "probe-managed", "existing-managed", "stop-managed", "start-managed", "recover-managed"} {
				t.Run(verb, func(t *testing.T) {
					f := newDoltStateCityBoundary(t)
					env := map[string]string{
						"GC_CITY_RUNTIME_DIR": filepath.Dir(filepath.Dir(f.a.PackStateDir)),
						"GC_DOLT_PORT":        "41414",
						"PATH":                t.TempDir(), // No ps, lsof, dolt or external helper.
					}
					if projection != "runtime_dir" {
						env["GC_PACK_STATE_DIR"] = f.a.PackStateDir
					}
					if projection == "all_runtime_paths" {
						for _, line := range doltRuntimeLayoutFields(f.a) {
							key, value, _ := strings.Cut(line, "\t")
							env[key] = value
						}
					}
					clearManagedDoltRuntimeEnvForTest(t, env)
					// A read of A must be observable even if a command would
					// otherwise return the same empty inspection for both cities.
					if err := os.WriteFile(f.a.StateFile, []byte("not city B's provider state\n"), 0o600); err != nil {
						t.Fatal(err)
					}
					beforeA := doltStateCityFiles(t, f.cityA)
					t.Cleanup(func() { assertDoltStateCityFiles(t, f.cityA, beforeA) })
					oldCleanup, oldDial := managedDoltPreflightCleanupFn, managedDoltDialFn
					managedDoltPreflightCleanupFn = func(string) error { return nil }
					managedDoltDialFn = func(string, string, time.Duration) (net.Conn, error) {
						return nil, errors.New("fixture has no listener")
					}
					t.Cleanup(func() { managedDoltPreflightCleanupFn, managedDoltDialFn = oldCleanup, oldDial })
					args := []string{verb, "--city", f.cityB}
					if verb != "runtime-layout" && verb != "allocate-port" && verb != "inspect-managed" && verb != "stop-managed" {
						args = append(args, "--port", "0")
					}
					var stdout, stderr bytes.Buffer
					cmd := newDoltStateCmd(&stdout, &stderr)
					cmd.SetArgs(args)
					err := cmd.Execute()
					switch verb {
					case "runtime-layout":
						if err != nil {
							t.Fatalf("runtime-layout: %v; %s", err, stderr.String())
						}
						got := parseDoltRuntimeLayoutOutput(t, stdout.String())
						for _, line := range doltRuntimeLayoutFields(f.b) {
							key, value, _ := strings.Cut(line, "\t")
							if got[key] != value {
								t.Errorf("explicit city B %s=%q; want %q", key, got[key], value)
							}
						}
					case "allocate-port":
						if err != nil || strings.TrimSpace(stdout.String()) != "41414" {
							t.Errorf("allocate-port read the caller's malformed state instead of B: error=%v stdout=%q stderr=%q", err, stdout.String(), stderr.String())
						}
					case "start-managed", "recover-managed":
						// Invalid port stops before any server can spawn. Even
						// this error path must leave the caller's city untouched.
						if err == nil {
							t.Error("invalid port unexpectedly started a managed server")
						}
						if managedDoltNativeIdentitySupported() == nil && !strings.Contains(stderr.String(), "invalid port") {
							t.Errorf("invalid-port diagnostic changed: %s", stderr.String())
						}
					default:
						if err != nil && managedDoltNativeIdentitySupported() == nil {
							t.Errorf("empty city B %s failed: %v; %s", verb, err, stderr.String())
						}
					}
				})
			}
		})
	}
}

func TestDoltStateStopManagedRejectsAnotherCitysRecordedDataDir(t *testing.T) {
	f := newDoltStateCityBoundary(t)
	clearManagedDoltRuntimeEnvForTest(t, map[string]string{"PATH": t.TempDir()})
	if err := writeDoltRuntimeStateFile(f.b.StateFile, doltRuntimeState{
		DataDir: f.a.DataDir, StartedAt: "2026-12-01T00:00:00Z",
	}); err != nil {
		t.Fatal(err)
	}
	beforeA, beforeB := doltStateCityFiles(t, f.cityA), doltStateCityFiles(t, f.cityB)
	var stdout, stderr bytes.Buffer
	cmd := newDoltStateCmd(&stdout, &stderr)
	cmd.SetArgs([]string{"stop-managed", "--city", f.cityB})
	err := cmd.Execute()
	assertDoltStateCityFiles(t, f.cityA, beforeA)
	assertDoltStateCityFiles(t, f.cityB, beforeB)
	if err == nil {
		t.Error("mixed-city stop reported success")
	}
	if managedDoltNativeIdentitySupported() != nil {
		return // Retain the existing unsupported-platform refusal.
	}
	for _, path := range []string{f.a.DataDir, f.b.PackStateDir} {
		if !strings.Contains(stderr.String(), path) {
			t.Errorf("mixed-city refusal did not name %q: %s", path, stderr.String())
		}
	}
}
