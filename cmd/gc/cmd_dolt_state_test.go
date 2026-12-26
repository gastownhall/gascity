package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/pidutil"
)

func parseDoltStateOutput(t *testing.T, out string) map[string]string {
	t.Helper()
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			t.Fatalf("state output line %q missing tab separator", line)
		}
		values[parts[0]] = parts[1]
	}
	return values
}

func parseDoltRuntimeLayoutOutput(t *testing.T, out string) map[string]string {
	t.Helper()
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			t.Fatalf("runtime-layout line %q missing tab separator", line)
		}
		values[parts[0]] = parts[1]
	}
	return values
}

func requireDeletedPathHeld(t *testing.T, pid int, targetPath string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !processHoldsDeletedPath(pid, targetPath) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d did not hold deleted %s", pid, targetPath)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func symlinkedCityPaths(t *testing.T) (aliasCity, realCity string) {
	t.Helper()
	root := t.TempDir()
	realParent := filepath.Join(root, "real")
	if err := os.MkdirAll(realParent, 0o755); err != nil {
		t.Fatal(err)
	}
	aliasParent := filepath.Join(root, "alias")
	if err := os.Symlink(realParent, aliasParent); err != nil {
		t.Skip("symlinks not supported")
	}
	aliasCity = filepath.Join(aliasParent, "bright-lights")
	realCity = filepath.Join(realParent, "bright-lights")
	if err := os.MkdirAll(realCity, 0o755); err != nil {
		t.Fatal(err)
	}
	return aliasCity, realCity
}

func TestDoltStateRuntimeLayoutCmdUsesCanonicalPaths(t *testing.T) {
	cityPath := t.TempDir()
	wantCityPath := normalizePathForCompare(cityPath)
	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "runtime-layout", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltRuntimeLayoutOutput(t, stdout.String())
	wantPack := citylayout.PackStateDir(wantCityPath, "dolt")
	want := map[string]string{
		"GC_PACK_STATE_DIR":   wantPack,
		"GC_DOLT_DATA_DIR":    filepath.Join(wantCityPath, ".beads", "dolt"),
		"GC_DOLT_LOG_FILE":    filepath.Join(wantPack, "dolt.log"),
		"GC_DOLT_STATE_FILE":  filepath.Join(wantPack, "dolt-provider-state.json"),
		"GC_DOLT_PID_FILE":    filepath.Join(wantPack, "dolt.pid"),
		"GC_DOLT_LOCK_FILE":   filepath.Join(wantPack, "dolt.lock"),
		"GC_DOLT_CONFIG_FILE": filepath.Join(wantPack, "dolt-config.yaml"),
	}
	for key, wantValue := range want {
		if got[key] != wantValue {
			t.Fatalf("%s = %q, want %q; output=%q", key, got[key], wantValue, stdout.String())
		}
	}
}

func TestResolveManagedDoltRuntimeLayoutCanonicalizesSymlinkedCityPath(t *testing.T) {
	aliasCity, realCity := symlinkedCityPaths(t)
	wantCityPath := normalizePathForCompare(realCity)

	layout, err := resolveManagedDoltRuntimeLayout(aliasCity)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	packStateDir := citylayout.PackStateDir(wantCityPath, "dolt")
	want := managedDoltRuntimeLayout{
		PackStateDir: packStateDir,
		DataDir:      filepath.Join(wantCityPath, ".beads", "dolt"),
		LogFile:      filepath.Join(packStateDir, "dolt.log"),
		StateFile:    filepath.Join(packStateDir, "dolt-provider-state.json"),
		PIDFile:      filepath.Join(packStateDir, "dolt.pid"),
		LockFile:     filepath.Join(packStateDir, "dolt.lock"),
		ConfigFile:   filepath.Join(packStateDir, "dolt-config.yaml"),
	}
	if layout != want {
		t.Fatalf("resolveManagedDoltRuntimeLayout() = %+v, want %+v", layout, want)
	}
}

func TestValidDoltRuntimeStateAcceptsSymlinkEquivalentDataDir(t *testing.T) {
	aliasCity, realCity := symlinkedCityPaths(t)
	layout, err := resolveManagedDoltRuntimeLayout(realCity)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	cases := []struct {
		name     string
		cityPath string
		dataDir  string
	}{
		{
			name:     "real state data dir against aliased city path",
			cityPath: aliasCity,
			dataDir:  layout.DataDir,
		},
		{
			name:     "aliased state data dir against real city path",
			cityPath: realCity,
			dataDir:  filepath.Join(aliasCity, ".beads", "dolt"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state := doltRuntimeState{
				Running:   true,
				PID:       listener.Process.Pid,
				Port:      port,
				DataDir:   tc.dataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}
			if !validDoltRuntimeState(state, tc.cityPath) {
				t.Fatalf("validDoltRuntimeState(%q, %q) = false, want true", tc.dataDir, tc.cityPath)
			}
		})
	}
}

func TestRepairedManagedDoltRuntimeStateAcceptsSymlinkEquivalentDataDir(t *testing.T) {
	aliasCity, realCity := symlinkedCityPaths(t)
	layout, err := resolveManagedDoltRuntimeLayout(realCity)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	cases := []struct {
		name    string
		dataDir string
	}{
		{
			name:    "real data dir",
			dataDir: layout.DataDir,
		},
		{
			name:    "aliased data dir",
			dataDir: filepath.Join(aliasCity, ".beads", "dolt"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repaired, ok := repairedManagedDoltRuntimeState(aliasCity, layout, doltRuntimeState{
				Port:    port,
				DataDir: tc.dataDir,
			})
			if !ok {
				t.Fatalf("repairedManagedDoltRuntimeState(%q) = not ok, want ok", tc.dataDir)
			}
			if !repaired.Running {
				t.Fatal("repaired state Running = false, want true")
			}
			if repaired.PID != listener.Process.Pid {
				t.Fatalf("repaired state PID = %d, want %d", repaired.PID, listener.Process.Pid)
			}
			if repaired.Port != port {
				t.Fatalf("repaired state Port = %d, want %d", repaired.Port, port)
			}
			if repaired.DataDir != layout.DataDir {
				t.Fatalf("repaired state DataDir = %q, want %q", repaired.DataDir, layout.DataDir)
			}
			if strings.TrimSpace(repaired.StartedAt) == "" {
				t.Fatal("repaired state StartedAt is empty")
			}
		})
	}
}

func TestDoltStateRuntimeLayoutCmdHonorsProjectedOverrides(t *testing.T) {
	cityPath := t.TempDir()
	t.Setenv("GC_CITY_RUNTIME_DIR", "/runtime-root")
	t.Setenv("GC_DOLT_DATA_DIR", "/data-root")
	t.Setenv("GC_DOLT_LOG_FILE", "/logs/dolt.log")
	t.Setenv("GC_DOLT_STATE_FILE", "/state/dolt-provider-state.json")
	t.Setenv("GC_DOLT_PID_FILE", "/state/dolt.pid")
	t.Setenv("GC_DOLT_LOCK_FILE", "/state/dolt.lock")
	t.Setenv("GC_DOLT_CONFIG_FILE", "/state/dolt-config.yaml")

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "runtime-layout", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltRuntimeLayoutOutput(t, stdout.String())
	want := map[string]string{
		"GC_PACK_STATE_DIR":   filepath.Join("/runtime-root", "packs", "dolt"),
		"GC_DOLT_DATA_DIR":    "/data-root",
		"GC_DOLT_LOG_FILE":    "/logs/dolt.log",
		"GC_DOLT_STATE_FILE":  "/state/dolt-provider-state.json",
		"GC_DOLT_PID_FILE":    "/state/dolt.pid",
		"GC_DOLT_LOCK_FILE":   "/state/dolt.lock",
		"GC_DOLT_CONFIG_FILE": "/state/dolt-config.yaml",
	}
	for key, wantValue := range want {
		if got[key] != wantValue {
			t.Fatalf("%s = %q, want %q; output=%q", key, got[key], wantValue, stdout.String())
		}
	}
}

func clearManagedDoltRuntimeEnvForTest(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"GC_CITY_RUNTIME_DIR",
		"GC_PACK_STATE_DIR",
		"GC_DOLT_DATA_DIR",
		"GC_DOLT_LOG_FILE",
		"GC_DOLT_STATE_FILE",
		"GC_DOLT_PID_FILE",
		"GC_DOLT_LOCK_FILE",
		"GC_DOLT_CONFIG_FILE",
	} {
		t.Setenv(key, "")
	}
}

func TestDoltStateAllocatePortCmdHonorsEnvOverride(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	t.Setenv("GC_DOLT_PORT", "4406")

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != "4406" {
		t.Fatalf("allocate-port = %q, want 4406", got)
	}
}

func TestDoltStateAllocatePortCmdPrefersLiveProviderStateOverStaleEnv(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	listener := listenOnRandomPort(t)
	defer listener.Close() //nolint:errcheck // test cleanup
	port := listener.Addr().(*net.TCPAddr).Port
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want live provider state port %d", got, port)
	}
}

func TestChooseManagedDoltPortPrefersLiveProviderStateOverStaleEnv(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	listener := listenOnRandomPort(t)
	defer listener.Close() //nolint:errcheck // test cleanup
	port := listener.Addr().(*net.TCPAddr).Port
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want live provider state port %d", got, port)
	}
}

func TestChooseManagedDoltPortUsesCanonicalSeedForSymlinkedCityPath(t *testing.T) {
	aliasCity, realCity := symlinkedCityPaths(t)

	if got, want := deterministicManagedDoltPortSeed(aliasCity), deterministicManagedDoltPortSeed(realCity); got != want {
		t.Fatalf("deterministicManagedDoltPortSeed(alias) = %d, want %d", got, want)
	}

	aliasPort, err := chooseManagedDoltPort(aliasCity, "")
	if err != nil {
		t.Fatalf("chooseManagedDoltPort(alias): %v", err)
	}
	realPort, err := chooseManagedDoltPort(realCity, "")
	if err != nil {
		t.Fatalf("chooseManagedDoltPort(real): %v", err)
	}
	if aliasPort != realPort {
		t.Fatalf("chooseManagedDoltPort(alias) = %q, want %q", aliasPort, realPort)
	}
}

// TestChooseManagedDoltPortKeepsOwnServerPortWhenDialsFail pins that a
// restart's port pick does not walk past the port the city's own live server
// holds just because a dial to it fails. The listener never accepts, so once
// its backlog is full every new dial times out while the process still holds
// the port, the same view a client has when the host is out of ephemeral ports.
func TestChooseManagedDoltPortKeepsOwnServerPortWhenDialsFail(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	server := startTCPListenerProcessInDir(t, port, layout.DataDir)

	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	saturated := false
	for i := 0; i < 64; i++ {
		conn, err := net.DialTimeout("tcp", addr, 300*time.Millisecond)
		if err != nil {
			saturated = true
			break
		}
		t.Cleanup(func() { _ = conn.Close() })
	}
	if !saturated {
		t.Skip("listener backlog never filled, so dials to the server still succeed")
	}

	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       server.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want the port its own live server holds (%d)", got, port)
	}
}

// TestChooseManagedDoltPortKeepsOwnServerPortBeforeItListens covers a server
// that is alive and running in the city's data dir but has not bound its port
// yet, as during startup.
func TestChooseManagedDoltPortKeepsOwnServerPortBeforeItListens(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	server := startLockedDelayedTCPListenerProcessInDir(t, filepath.Join(t.TempDir(), "start.lock"), port, layout.DataDir, time.Minute)
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       server.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want its own live server's port %d", got, port)
	}
}

// TestChooseManagedDoltPortKeepsPublishedHintPortBeforeItsServerListens covers
// the branch with no provider state file, where the published state names the
// city's own live server and that server has not bound its port yet.
func TestChooseManagedDoltPortKeepsPublishedHintPortBeforeItsServerListens(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	server := startLockedDelayedTCPListenerProcessInDir(t, filepath.Join(t.TempDir(), "start.lock"), port, layout.DataDir, time.Minute)
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   true,
		PID:       server.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want the published hint's port %d", got, port)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("provider state was written for a server no dial reached: %v", err)
	}
}

// TestChooseManagedDoltPortSkipsStatePortHeldByAnotherProcess pins the other
// side: when a different process holds the state port, the city's own live
// server does not make that port reusable.
func TestChooseManagedDoltPortSkipsStatePortHeldByAnotherProcess(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	startTCPListenerProcess(t, port)
	server := startLockedDelayedTCPListenerProcessInDir(t, filepath.Join(t.TempDir(), "start.lock"), reserveRandomTCPPort(t), layout.DataDir, time.Minute)
	t.Cleanup(func() {
		_ = server.Process.Kill()
		_ = server.Wait()
	})
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       server.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	t.Setenv("GC_DOLT_PORT", "4406")

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != "4406" {
		t.Fatalf("chooseManagedDoltPort = %q, want the GC_DOLT_PORT fallback 4406 for a port another process holds", got)
	}
}

// recordedPortAwayFromSeed returns a free port that the seed walk for cityPath
// cannot land on, so a pick of it can only come from the recorded state.
func recordedPortAwayFromSeed(t *testing.T, cityPath string) int {
	t.Helper()
	seed := deterministicManagedDoltPortSeed(cityPath)
	for i := 0; i < 20; i++ {
		if port := reserveRandomTCPPort(t); port < seed || port > seed+100 {
			return port
		}
	}
	t.Skip("could not reserve a port outside the seed walk")
	return 0
}

// TestChooseManagedDoltPortReusesDeadServersFreeStatePort pins that a restart
// after the managed server died comes back on the port the city recorded, not
// on the seed walk, so sessions that pinned that port keep reaching bd.
func TestChooseManagedDoltPortReusesDeadServersFreeStatePort(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	t.Setenv("GC_DOLT_PORT", "")
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := recordedPortAwayFromSeed(t, cityPath)
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want the dead server's recorded port %d", got, port)
	}
}

// TestChooseManagedDoltPortReusesDeadServersFreeHintPort covers the branch
// with no provider state file, where the published state names a dead server.
func TestChooseManagedDoltPortReusesDeadServersFreeHintPort(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	t.Setenv("GC_DOLT_PORT", "")
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := recordedPortAwayFromSeed(t, cityPath)
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(port) {
		t.Fatalf("chooseManagedDoltPort = %q, want the published hint's recorded port %d", got, port)
	}
}

// TestChooseManagedDoltPortSkipsDeadServersPortHeldByAnotherProcess pins the
// other side: when something else holds the dead server's recorded port, the
// pick falls through to the seed walk exactly as before.
func TestChooseManagedDoltPortSkipsDeadServersPortHeldByAnotherProcess(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	t.Setenv("GC_DOLT_PORT", "")
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	holder := listenOnRandomPort(t)
	t.Cleanup(func() { _ = holder.Close() })
	port := holder.Addr().(*net.TCPAddr).Port
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if want := strconv.Itoa(nextAvailableManagedDoltPort(deterministicManagedDoltPortSeed(cityPath))); got != want {
		t.Fatalf("chooseManagedDoltPort = %q, want the seed walk's %q for a recorded port another process holds", got, want)
	}
}

// TestChooseManagedDoltPortPrefersEnvOverDeadServersFreeStatePort pins that
// an explicit GC_DOLT_PORT still wins over a dead server's free recorded port.
func TestChooseManagedDoltPortPrefersEnvOverDeadServersFreeStatePort(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := recordedPortAwayFromSeed(t, cityPath)
	envPort := reserveRandomTCPPort(t)
	for envPort == port {
		envPort = reserveRandomTCPPort(t)
	}
	t.Setenv("GC_DOLT_PORT", strconv.Itoa(envPort))
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       deadPID(t),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	got, err := chooseManagedDoltPort(cityPath, stateFile)
	if err != nil {
		t.Fatalf("chooseManagedDoltPort: %v", err)
	}
	if got != strconv.Itoa(envPort) {
		t.Fatalf("chooseManagedDoltPort = %q, want GC_DOLT_PORT %d over the recorded port %d", got, envPort, port)
	}
}

// TestChooseManagedDoltPortIgnoresNonPositiveRecordedPort pins that a recorded
// port that is not a positive number falls through to the seed walk.
func TestChooseManagedDoltPortIgnoresNonPositiveRecordedPort(t *testing.T) {
	for _, recorded := range []int{0, -1} {
		t.Run(strconv.Itoa(recorded), func(t *testing.T) {
			cityPath := t.TempDir()
			clearManagedDoltRuntimeEnvForTest(t)
			t.Setenv("GC_DOLT_PORT", "")
			stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
			layout, err := resolveManagedDoltRuntimeLayout(cityPath)
			if err != nil {
				t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
			}
			if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
				Running:   true,
				PID:       deadPID(t),
				Port:      recorded,
				DataDir:   layout.DataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				t.Fatalf("writeDoltRuntimeStateFile: %v", err)
			}

			got, err := chooseManagedDoltPort(cityPath, stateFile)
			if err != nil {
				t.Fatalf("chooseManagedDoltPort: %v", err)
			}
			if want := strconv.Itoa(nextAvailableManagedDoltPort(deterministicManagedDoltPortSeed(cityPath))); got != want {
				t.Fatalf("chooseManagedDoltPort = %q, want the seed walk's %q for recorded port %d", got, want, recorded)
			}
		})
	}
}

func TestDoltStateAllocatePortCmdReusesLiveProviderState(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}
}

func TestStartTCPListenerProcessInDirRegistersCleanup(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns a TCP listener process and verifies cleanup; run make test-cmd-gc-process for full coverage")
	port := reserveRandomTCPPort(t)
	dir := t.TempDir()
	var proc *exec.Cmd

	t.Run("listener", func(t *testing.T) {
		proc = startTCPListenerProcessInDir(t, port, dir)
		if !pidutil.Alive(proc.Process.Pid) {
			t.Fatalf("listener pid %d is not alive after start", proc.Process.Pid)
		}
	})

	if proc == nil {
		t.Fatal("listener process handle was not captured")
	}
	if proc.ProcessState == nil {
		t.Fatal("listener cleanup did not wait for process exit")
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 200*time.Millisecond)
	if err == nil {
		_ = conn.Close()
		t.Fatal("listener port is still reachable after cleanup")
	}
}

func TestManagedDoltExistingStatePortReturnsPublishedPortBeforeListenerReady(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      43129,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	if got := managedDoltExistingStatePort(cityPath, layout, os.Getpid()); got != 43129 {
		t.Fatalf("managedDoltExistingStatePort = %d, want 43129 before listener is reachable", got)
	}
}

// TestAssessExistingManagedDoltIgnoresStateWhenLifecycleNotOwned pins that a
// city whose store gc does not serve reports no managed Dolt to reuse, even
// with a live-looking runtime state file beside it.
func TestAssessExistingManagedDoltIgnoresStateWhenLifecycleNotOwned(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatal(err)
	}
	writeOpaqueBindingScopeFixture(t, cityPath)
	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		t.Fatalf("write pid file: %v", err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      43129,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	report, err := assessExistingManagedDolt(cityPath, "127.0.0.1", "43129", "root", 0)
	if err != nil {
		t.Fatalf("assessExistingManagedDolt: %v", err)
	}
	if report.StatePort != 0 {
		t.Fatalf("StatePort = %d, want 0 for a city gc does not serve", report.StatePort)
	}
	if report.Reusable {
		t.Fatal("Reusable = true, want false for a city gc does not serve")
	}
}

func TestValidDoltRuntimeStateRequiresExpectedDataDir(t *testing.T) {
	cityPath := t.TempDir()
	if got := validDoltRuntimeState(doltRuntimeState{
		Running: true,
		PID:     os.Getpid(),
		Port:    43130,
		DataDir: "",
	}, cityPath); got {
		t.Fatal("validDoltRuntimeState = true, want false when data_dir is empty")
	}
}

func TestValidDoltRuntimeStateRejectsAlivePIDThatDoesNotOwnManagedDolt(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if got := validDoltRuntimeState(doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}, cityPath); got {
		t.Fatal("validDoltRuntimeState = true, want false when pid is alive but does not own managed Dolt")
	}
}

func TestValidDoltRuntimeStateClassifiesDialFailure(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	heldPort := reserveRandomTCPPort(t)
	freePort := reserveRandomTCPPort(t)
	for freePort == heldPort {
		freePort = reserveRandomTCPPort(t)
	}
	listener := startTCPListenerProcessInDir(t, heldPort, layout.DataDir)

	cases := []struct {
		name  string
		errno syscall.Errno
		port  int
		want  bool
	}{
		{name: "local dial failure on the pid's own port", errno: syscall.EADDRNOTAVAIL, port: heldPort, want: true},
		{name: "refused dial on the pid's own port", errno: syscall.ECONNREFUSED, port: heldPort, want: false},
		{name: "local dial failure on a port the pid does not hold", errno: syscall.EADDRNOTAVAIL, port: freePort, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
				return nil, dialErrorFor("connect", tc.errno)
			})
			got := validDoltRuntimeState(doltRuntimeState{
				Running:   true,
				PID:       listener.Process.Pid,
				Port:      tc.port,
				DataDir:   layout.DataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}, cityPath)
			if got != tc.want {
				t.Fatalf("validDoltRuntimeState(port %d, dial error %v) = %t, want %t", tc.port, tc.errno, got, tc.want)
			}
		})
	}
}

func TestRepairedManagedDoltRuntimeStateClassifiesDialFailure(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)

	cases := []struct {
		name   string
		errno  syscall.Errno
		wantOK bool
	}{
		{name: "local dial failure", errno: syscall.EADDRNOTAVAIL, wantOK: true},
		{name: "refused dial", errno: syscall.ECONNREFUSED, wantOK: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
				return nil, dialErrorFor("connect", tc.errno)
			})
			repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, doltRuntimeState{
				Port:    port,
				DataDir: layout.DataDir,
			})
			if ok != tc.wantOK {
				t.Fatalf("repairedManagedDoltRuntimeState(dial error %v) ok = %t, want %t", tc.errno, ok, tc.wantOK)
			}
			if ok && repaired.PID != listener.Process.Pid {
				t.Fatalf("repaired state PID = %d, want the port holder %d", repaired.PID, listener.Process.Pid)
			}
		})
	}
}

func TestDoltStateAllocatePortCmdRepairsStaleProviderStateFromOwnedLivePortHolder(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       999999,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}

	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	if !state.Running {
		t.Fatalf("repaired state running = false, want true")
	}
	if state.Port != port {
		t.Fatalf("repaired state port = %d, want %d", state.Port, port)
	}
	if state.PID != listener.Process.Pid {
		t.Fatalf("repaired state pid = %d, want %d", state.PID, listener.Process.Pid)
	}
}

func TestDoltStateAllocatePortCmdRepairsStoppedProviderStateFromOwnedLivePortHolder(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   false,
		PID:       0,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}

	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	if !state.Running {
		t.Fatalf("repaired state running = false, want true")
	}
	if state.Port != port {
		t.Fatalf("repaired state port = %d, want %d", state.Port, port)
	}
	if state.PID != listener.Process.Pid {
		t.Fatalf("repaired state pid = %d, want %d", state.PID, listener.Process.Pid)
	}
}

func TestDoltStateAllocatePortCmdRepairsMissingProviderStateFromPublishedHint(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   false,
		PID:       0,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}

	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile(provider): %v", err)
	}
	if !state.Running {
		t.Fatalf("repaired state running = false, want true")
	}
	if state.Port != port {
		t.Fatalf("repaired state port = %d, want %d", state.Port, port)
	}
	if state.PID != listener.Process.Pid {
		t.Fatalf("repaired state pid = %d, want %d", state.PID, listener.Process.Pid)
	}

	if _, err := os.Stat(layout.StateFile); !os.IsNotExist(err) {
		t.Fatalf("canonical provider state was touched for non-canonical --state-file: %v", err)
	}
}

func TestDoltStateAllocatePortCmdRepairsMissingCanonicalProviderStateFromPublishedHint(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   false,
		PID:       0,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}

	state, err := readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile(provider): %v", err)
	}
	if !state.Running {
		t.Fatalf("repaired state running = false, want true")
	}
	if state.Port != port {
		t.Fatalf("repaired state port = %d, want %d", state.Port, port)
	}
	if state.PID != listener.Process.Pid {
		t.Fatalf("repaired state pid = %d, want %d", state.PID, listener.Process.Pid)
	}
}

func TestDoltStateAllocatePortCmdRepairsStaleWrongPortProviderStateFromPublishedHint(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	stalePort := reserveRandomTCPPort(t)
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       999999,
		Port:      stalePort,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(provider): %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), doltRuntimeState{
		Running:   false,
		PID:       0,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want %d", got, port)
	}

	state, err := readDoltRuntimeStateFile(stateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile(provider): %v", err)
	}
	if !state.Running {
		t.Fatalf("repaired state running = false, want true")
	}
	if state.Port != port {
		t.Fatalf("repaired state port = %d, want %d", state.Port, port)
	}
	if state.PID != listener.Process.Pid {
		t.Fatalf("repaired state pid = %d, want %d", state.PID, listener.Process.Pid)
	}
	if _, err := os.Stat(layout.StateFile); !os.IsNotExist(err) {
		t.Fatalf("canonical provider state was touched for non-canonical --state-file: %v", err)
	}
}

func TestDoltStateAllocatePortCmdIgnoresMalformedPublishedHint(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	publishedPath := managedDoltStatePath(cityPath)
	if err := os.MkdirAll(filepath.Dir(publishedPath), 0o755); err != nil {
		t.Fatalf("MkdirAll(published dir): %v", err)
	}
	if err := os.WriteFile(publishedPath, []byte("{not-json"), 0o644); err != nil {
		t.Fatalf("write malformed published hint: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if _, err := strconv.Atoi(strings.TrimSpace(stdout.String())); err != nil {
		t.Fatalf("allocate-port output %q is not a port: %v", stdout.String(), err)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("provider state was written from malformed hint: %v", err)
	}
}

func TestDoltStateAllocatePortCmdSkipsOccupiedSeedPort(t *testing.T) {
	cityPath := t.TempDir()

	var firstOut, firstErr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath}, &firstOut, &firstErr)
	if code != 0 {
		t.Fatalf("initial run() = %d, stderr = %s", code, firstErr.String())
	}
	firstPort, err := strconv.Atoi(strings.TrimSpace(firstOut.String()))
	if err != nil {
		t.Fatalf("parse initial port: %v", err)
	}
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(firstPort)))
	if err != nil {
		t.Fatalf("listen on seed port %d: %v", firstPort, err)
	}
	defer listener.Close() //nolint:errcheck

	var secondOut, secondErr bytes.Buffer
	code = run([]string{"dolt-state", "allocate-port", "--city", cityPath}, &secondOut, &secondErr)
	if code != 0 {
		t.Fatalf("second run() = %d, stderr = %s", code, secondErr.String())
	}
	secondPort, err := strconv.Atoi(strings.TrimSpace(secondOut.String()))
	if err != nil {
		t.Fatalf("parse second port: %v", err)
	}
	if secondPort == firstPort {
		t.Fatalf("allocate-port reused occupied seed port %d", firstPort)
	}
}

func TestDoltStateAllocatePortCmdIgnoresInvalidProviderState(t *testing.T) {
	cityPath := t.TempDir()
	// portHeld puts a foreign listener on the recorded port: a recorded port
	// of this city's own data dir is reused when free (the server died), so
	// these cases are invalid only while something else holds it.
	cases := []struct {
		name     string
		portHeld bool
		state    doltRuntimeState
	}{
		{
			name:     "running false",
			portHeld: true,
			state: doltRuntimeState{
				Running:   false,
				PID:       os.Getpid(),
				Port:      43124,
				DataDir:   filepath.Join(cityPath, ".beads", "dolt"),
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
		{
			name: "wrong data dir",
			state: doltRuntimeState{
				Running:   true,
				PID:       os.Getpid(),
				Port:      43125,
				DataDir:   filepath.Join(t.TempDir(), ".beads", "dolt"),
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.portHeld {
				ln := listenOnRandomPort(t)
				defer ln.Close() //nolint:errcheck // best-effort cleanup
				tc.state.Port = ln.Addr().(*net.TCPAddr).Port
			}
			stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
			if err := writeDoltRuntimeStateFile(stateFile, tc.state); err != nil {
				t.Fatalf("writeDoltRuntimeStateFile: %v", err)
			}
			var stdout, stderr bytes.Buffer
			code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
			}
			if got := strings.TrimSpace(stdout.String()); got == strconv.Itoa(tc.state.Port) {
				t.Fatalf("allocate-port reused invalid provider-state port %d", tc.state.Port)
			}
		})
	}
}

// A provider state that claims a running server nothing answers on is not
// trusted as live, but its port is still this city's recorded one: allocate-port
// hands it back while it is free.
func TestDoltStateAllocatePortCmdReusesFreePortOfUnreachableProviderState(t *testing.T) {
	cityPath := t.TempDir()
	clearManagedDoltRuntimeEnvForTest(t)
	t.Setenv("GC_DOLT_PORT", "")
	port := recordedPortAwayFromSeed(t, cityPath)
	stateFile := filepath.Join(t.TempDir(), "dolt-provider-state.json")
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running:   true,
		PID:       os.Getpid(),
		Port:      port,
		DataDir:   filepath.Join(cityPath, ".beads", "dolt"),
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "allocate-port", "--city", cityPath, "--state-file", stateFile}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if got := strings.TrimSpace(stdout.String()); got != strconv.Itoa(port) {
		t.Fatalf("allocate-port = %q, want the unreachable provider state's free port %d", got, port)
	}
}

func TestDoltStateInspectManagedCmdUsesPIDFileAndStateOwnership(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	proc := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(proc.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       proc.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "inspect-managed", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["managed_pid"] != strconv.Itoa(proc.Process.Pid) {
		t.Fatalf("managed_pid = %q, want %d", got["managed_pid"], proc.Process.Pid)
	}
	if got["managed_source"] != "pid-file" {
		t.Fatalf("managed_source = %q, want pid-file", got["managed_source"])
	}
	if got["managed_owned"] != "true" {
		t.Fatalf("managed_owned = %q, want true", got["managed_owned"])
	}
	if got["managed_deleted_inodes"] != "false" {
		t.Fatalf("managed_deleted_inodes = %q, want false", got["managed_deleted_inodes"])
	}
}

func TestDoltStateInspectManagedCmdDetectsDeletedInodes(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	// The child opens a file, unlinks it while the fd is still held, and
	// blocks. inspect-managed sees the deleted inode by walking the child's
	// open fds. The unlink must complete BEFORE inspect-managed runs, so
	// the child signals readiness via a marker file and the parent polls
	// for it. Without this sync the test races and sporadically observes
	// the inode as still-linked. (ga-q42 flake.)
	readyFile := filepath.Join(t.TempDir(), "deleted-inode.ready")
	proc := exec.Command("python3", "-c", `
import os, signal, sys, time
path = sys.argv[1]
ready_file = sys.argv[2]
os.makedirs(path, exist_ok=True)
stale = os.path.join(path, "stale-open.txt")
f = open(stale, "w+")
f.write("stale")
f.flush()
os.unlink(stale)
with open(ready_file, "w", encoding="utf-8") as r:
    r.write("ready\n")
signal.signal(signal.SIGTERM, lambda *_: sys.exit(0))
signal.signal(signal.SIGINT, lambda *_: sys.exit(0))
while True:
    time.sleep(1)
`, layout.DataDir, readyFile)
	if err := proc.Start(); err != nil {
		t.Fatalf("start python: %v", err)
	}
	defer func() {
		_ = proc.Process.Kill()
		_, _ = proc.Process.Wait()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyFile); err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(readyFile); err != nil {
		t.Fatalf("python child did not signal readiness within 5s: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(proc.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       proc.Process.Pid,
		Port:      43128,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "inspect-managed", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["managed_deleted_inodes"] != "true" {
		t.Fatalf("managed_deleted_inodes = %q, want true", got["managed_deleted_inodes"])
	}
}

func TestDoltStateInspectManagedCmdReportsPortHolderOwnership(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "inspect-managed", "--city", cityPath, "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["port_holder_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("port_holder_pid = %q, want %d", got["port_holder_pid"], listener.Process.Pid)
	}
	if got["port_holder_owned"] != "true" {
		t.Fatalf("port_holder_owned = %q, want true", got["port_holder_owned"])
	}
}

func TestDoltStateProbeManagedCmdReportsRunningOwnedHolder(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.StateFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "probe-managed", "--city", cityPath, "--host", "0.0.0.0", "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["running"] != "true" {
		t.Fatalf("running = %q, want true", got["running"])
	}
	if got["port_holder_owned"] != "true" {
		t.Fatalf("port_holder_owned = %q, want true", got["port_holder_owned"])
	}
	if got["port_holder_deleted_inodes"] != "false" {
		t.Fatalf("port_holder_deleted_inodes = %q, want false", got["port_holder_deleted_inodes"])
	}
	if got["tcp_reachable"] != "true" {
		t.Fatalf("tcp_reachable = %q, want true", got["tcp_reachable"])
	}
	if got["port_holder_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("port_holder_pid = %q, want %d", got["port_holder_pid"], listener.Process.Pid)
	}
}

// TestDoltStateProbeManagedCmdKeepsOwnedHolderRunningWhenDialFailsLocally pins
// that a dial which never left this host leaves the city's own listener
// counted as running, while a refused dial still counts it as down.
func TestDoltStateProbeManagedCmdKeepsOwnedHolderRunningWhenDialFailsLocally(t *testing.T) {
	cases := []struct {
		name             string
		dialErr          error
		wantRunning      string
		wantInconclusive string
	}{
		{name: "dial never leaves this host", dialErr: dialErrorFor("connect", syscall.EADDRNOTAVAIL), wantRunning: "true", wantInconclusive: "true"},
		{name: "server refuses", dialErr: dialErrorFor("connect", syscall.ECONNREFUSED), wantRunning: "false", wantInconclusive: "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skipWithoutProcessInspection(t)
			cityPath := t.TempDir()
			layout, err := resolveManagedDoltRuntimeLayout(cityPath)
			if err != nil {
				t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
			}
			port := reserveRandomTCPPort(t)
			listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
			if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
				Running:   true,
				PID:       listener.Process.Pid,
				Port:      port,
				DataDir:   layout.DataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				t.Fatalf("writeDoltRuntimeStateFile: %v", err)
			}
			stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
				return nil, tc.dialErr
			})

			var stdout, stderr bytes.Buffer
			code := run([]string{"dolt-state", "probe-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port)}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
			}
			got := parseDoltStateOutput(t, stdout.String())
			for key, want := range map[string]string{
				"port_holder_owned": "true",
				"tcp_reachable":     "false",
				"tcp_inconclusive":  tc.wantInconclusive,
				"running":           tc.wantRunning,
			} {
				if got[key] != want {
					t.Fatalf("%s = %q, want %q; output=%q", key, got[key], want, stdout.String())
				}
			}
		})
	}
}

func TestDoltStateProbeManagedCmdReportsImposterHolder(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcess(t, port)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "probe-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["running"] != "false" {
		t.Fatalf("running = %q, want false", got["running"])
	}
	if got["port_holder_owned"] != "false" {
		t.Fatalf("port_holder_owned = %q, want false", got["port_holder_owned"])
	}
	if got["port_holder_deleted_inodes"] != "false" {
		t.Fatalf("port_holder_deleted_inodes = %q, want false", got["port_holder_deleted_inodes"])
	}
	if got["tcp_reachable"] != "true" {
		t.Fatalf("tcp_reachable = %q, want true", got["tcp_reachable"])
	}
	if got["port_holder_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("port_holder_pid = %q, want %d", got["port_holder_pid"], listener.Process.Pid)
	}
}

func TestDoltStateProbeManagedCmdReportsDeletedOwnedHolder(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}
	deletedPath := filepath.Join(layout.DataDir, "held.db")
	proc, port := startOpenFileAndTCPListenerProcess(t, deletedPath, layout.DataDir)
	defer func() {
		_ = proc.Process.Kill()
		_, _ = proc.Process.Wait()
	}()
	if err := os.Remove(deletedPath); err != nil {
		t.Fatalf("Remove(%s): %v", deletedPath, err)
	}
	requireDeletedPathHeld(t, proc.Process.Pid, deletedPath)
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       proc.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "probe-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["running"] != "false" {
		t.Fatalf("running = %q, want false", got["running"])
	}
	if got["port_holder_owned"] != "true" {
		t.Fatalf("port_holder_owned = %q, want true", got["port_holder_owned"])
	}
	if got["port_holder_deleted_inodes"] != "true" {
		t.Fatalf("port_holder_deleted_inodes = %q, want true", got["port_holder_deleted_inodes"])
	}
	if got["tcp_reachable"] != "true" {
		t.Fatalf("tcp_reachable = %q, want true", got["tcp_reachable"])
	}
	if got["port_holder_pid"] != strconv.Itoa(proc.Process.Pid) {
		t.Fatalf("port_holder_pid = %q, want %d", got["port_holder_pid"], proc.Process.Pid)
	}
}

func TestDoltStateExistingManagedCmdRejectsForeignListenerBackedOnlyByStateDataDir(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcess(t, port)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "existing-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "100"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["managed_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("managed_pid = %q, want %d", got["managed_pid"], listener.Process.Pid)
	}
	if got["managed_owned"] != "false" {
		t.Fatalf("managed_owned = %q, want false", got["managed_owned"])
	}
	if got["port_holder_owned"] != "false" {
		t.Fatalf("port_holder_owned = %q, want false", got["port_holder_owned"])
	}
	if got["ready"] != "false" {
		t.Fatalf("ready = %q, want false", got["ready"])
	}
	if got["reusable"] != "false" {
		t.Fatalf("reusable = %q, want false", got["reusable"])
	}
}

func TestDoltStateExistingManagedCmdReportsReusableOwnedServer(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "existing-managed", "--city", cityPath, "--host", "0.0.0.0", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "1000"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["managed_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("managed_pid = %q, want %d", got["managed_pid"], listener.Process.Pid)
	}
	if got["managed_owned"] != "true" {
		t.Fatalf("managed_owned = %q, want true", got["managed_owned"])
	}
	if got["state_port"] != strconv.Itoa(port) {
		t.Fatalf("state_port = %q, want %d", got["state_port"], port)
	}
	if got["ready"] != "true" {
		t.Fatalf("ready = %q, want true", got["ready"])
	}
	if got["reusable"] != "true" {
		t.Fatalf("reusable = %q, want true", got["reusable"])
	}
	if got["deleted_inodes"] != "false" {
		t.Fatalf("deleted_inodes = %q, want false", got["deleted_inodes"])
	}
}

// TestDoltStateExistingManagedCmdKeepsOwnedServerWhenDialsFailLocally pins
// that a readiness wait whose dials never left this host keeps the city's own
// live server, while a refused dial still marks it for replacement.
func TestDoltStateExistingManagedCmdKeepsOwnedServerWhenDialsFailLocally(t *testing.T) {
	cases := []struct {
		name             string
		dialErr          error
		wantInconclusive string
		wantReusable     string
	}{
		{name: "dials never leave this host", dialErr: dialErrorFor("connect", syscall.EADDRNOTAVAIL), wantInconclusive: "true", wantReusable: "true"},
		{name: "server refuses", dialErr: dialErrorFor("connect", syscall.ECONNREFUSED), wantInconclusive: "false", wantReusable: "false"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			skipWithoutProcessInspection(t)
			cityPath := t.TempDir()
			layout, err := resolveManagedDoltRuntimeLayout(cityPath)
			if err != nil {
				t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
			}
			port := reserveRandomTCPPort(t)
			listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
			if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
				Running:   true,
				PID:       listener.Process.Pid,
				Port:      port,
				DataDir:   layout.DataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				t.Fatalf("writeDoltRuntimeStateFile: %v", err)
			}
			stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
				return nil, tc.dialErr
			})

			var stdout, stderr bytes.Buffer
			code := run([]string{"dolt-state", "existing-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "100"}, &stdout, &stderr)
			if code != 0 {
				t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
			}
			got := parseDoltStateOutput(t, stdout.String())
			for key, want := range map[string]string{
				"managed_owned":      "true",
				"ready":              "false",
				"ready_inconclusive": tc.wantInconclusive,
				"reusable":           tc.wantReusable,
			} {
				if got[key] != want {
					t.Fatalf("%s = %q, want %q; output=%q", key, got[key], want, stdout.String())
				}
			}
		})
	}
}

func TestDoltStateExistingManagedCmdFallsBackToPublishedRuntimeState(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()
	state := doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}
	if _, err := os.Stat(layout.StateFile); !os.IsNotExist(err) {
		t.Fatalf("provider state should be absent, stat err = %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "existing-managed", "--city", cityPath, "--host", "0.0.0.0", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "1000"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["managed_pid"] != strconv.Itoa(listener.Process.Pid) {
		t.Fatalf("managed_pid = %q, want %d", got["managed_pid"], listener.Process.Pid)
	}
	if got["managed_owned"] != "true" {
		t.Fatalf("managed_owned = %q, want true", got["managed_owned"])
	}
	if got["state_port"] != strconv.Itoa(port) {
		t.Fatalf("state_port = %q, want %d", got["state_port"], port)
	}
	if got["ready"] != "true" {
		t.Fatalf("ready = %q, want true", got["ready"])
	}
	if got["reusable"] != "true" {
		t.Fatalf("reusable = %q, want true", got["reusable"])
	}
}

func TestDoltStateExistingManagedCmdReportsDeletedInodes(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	deletedPath := filepath.Join(layout.DataDir, "held.db")
	proc, port := startOpenFileAndTCPListenerProcess(t, deletedPath, "")
	defer func() {
		_ = proc.Process.Kill()
		_, _ = proc.Process.Wait()
	}()
	if err := os.Remove(deletedPath); err != nil {
		t.Fatalf("Remove(%s): %v", deletedPath, err)
	}
	requireDeletedPathHeld(t, proc.Process.Pid, deletedPath)
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       proc.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "existing-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "1000"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["deleted_inodes"] != "true" {
		t.Fatalf("deleted_inodes = %q, want true", got["deleted_inodes"])
	}
	if got["reusable"] != "false" {
		t.Fatalf("reusable = %q, want false", got["reusable"])
	}
}

func TestDoltStatePreflightCleanCmdRemovesSocketsButPreservesDoltInternals(t *testing.T) {
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	phantomNomsDir := filepath.Join(layout.DataDir, "phantom", ".dolt", "noms")
	if err := os.MkdirAll(phantomNomsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	staleLock := filepath.Join(layout.DataDir, "stale", ".dolt", "noms", "LOCK")
	if err := os.MkdirAll(filepath.Dir(staleLock), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staleLock, []byte("stale\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	healthyManifest := filepath.Join(layout.DataDir, "healthy", ".dolt", "noms", "manifest")
	if err := os.MkdirAll(filepath.Dir(healthyManifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(healthyManifest, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	socketPath := filepath.Join("/tmp", "dolt-gc-preflight-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".sock")
	staleSocket := startUnixSocketProcess(t, socketPath)
	if err := staleSocket.Process.Kill(); err != nil {
		t.Fatalf("kill stale socket holder: %v", err)
	}
	_ = staleSocket.Wait()
	t.Cleanup(func() { _ = os.Remove(socketPath) })
	if _, err := os.Stat(socketPath); err != nil {
		t.Fatalf("stale socket precondition missing: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "preflight-clean", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("socket %s still present after preflight clean, stat err = %v", socketPath, err)
	}
	if _, err := os.Stat(staleLock); err != nil {
		t.Fatalf("stale LOCK removed unexpectedly: %v", err)
	}
	quarantined, err := filepath.Glob(filepath.Join(layout.DataDir, ".quarantine", "*"))
	if err != nil {
		t.Fatalf("Glob(quarantine): %v", err)
	}
	if len(quarantined) != 0 {
		t.Fatalf("quarantine directory contains %d entries (%v), want 0", len(quarantined), quarantined)
	}
	if _, err := os.Stat(phantomNomsDir); err != nil {
		t.Fatalf("phantom database removed unexpectedly: %v", err)
	}
	if _, err := os.Stat(healthyManifest); err != nil {
		t.Fatalf("healthy manifest removed unexpectedly: %v", err)
	}
}

func TestDoltStatePreflightCleanCmdPreservesLiveArtifacts(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns managed dolt holder processes; run make test-cmd-gc-process for full coverage")
	skipWithoutProcessInspection(t)
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	liveManifest := filepath.Join(layout.DataDir, "live", ".dolt", "noms", "manifest")
	if err := os.MkdirAll(filepath.Dir(liveManifest), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(liveManifest, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	liveLock := filepath.Join(layout.DataDir, "live", ".dolt", "noms", "LOCK")
	liveLockHolder := startOpenFileProcess(t, liveLock)
	defer func() {
		_ = liveLockHolder.Process.Kill()
		_ = liveLockHolder.Wait()
	}()

	socketPath := filepath.Join("/tmp", "dolt-gc-preflight-live-"+strconv.FormatInt(time.Now().UnixNano(), 10)+".sock")
	liveSocket := startUnixSocketProcess(t, socketPath)
	defer func() {
		_ = liveSocket.Process.Kill()
		_ = liveSocket.Wait()
	}()
	t.Cleanup(func() { _ = os.Remove(socketPath) })

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "preflight-clean", "--city", cityPath}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if _, err := os.Stat(liveLock); err != nil {
		t.Fatalf("live LOCK removed unexpectedly: %v", err)
	}
	if _, err := os.Stat(socketPath); err != nil {
		t.Fatalf("live socket removed unexpectedly: %v", err)
	}
}

func startTCPListenerProcessInDir(t *testing.T, port int, dir string) *exec.Cmd {
	t.Helper()
	skipSlowCmdGCTest(t, "spawns a TCP listener process to emulate managed dolt; run make test-cmd-gc-process for full coverage")
	cmd, err := launchTCPListenerProcessInDir(t.TempDir(), port, dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	return cmd
}

func startLockedDelayedTCPListenerProcessInDir(t *testing.T, lockFile string, port int, dir string, delay time.Duration) *exec.Cmd {
	t.Helper()
	skipSlowCmdGCTest(t, "spawns a delayed TCP listener process to emulate managed dolt recovery; run make test-cmd-gc-process for full coverage")
	cmd, err := launchLockedDelayedTCPListenerProcessInDir(t.TempDir(), lockFile, port, dir, delay)
	if err != nil {
		t.Fatal(err)
	}
	return cmd
}

func startUnixSocketProcess(t *testing.T, socketPath string) *exec.Cmd {
	t.Helper()
	proc, err := launchUnixSocketProcess(t.TempDir(), socketPath)
	if err != nil {
		t.Fatal(err)
	}
	return proc
}

func startOpenFileProcess(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	proc, err := launchOpenFileProcess(t.TempDir(), path)
	if err != nil {
		t.Fatal(err)
	}
	return proc
}

// The python3 children behind the listener fixtures print one stdout line when
// they are ready, and keep stderr in a file under the launcher's scratch
// directory. A child that dies first closes stdout, which ends the launcher's
// wait at once, and the launcher's error carries the child's exit status and
// stderr (listenerChildFailure). The launchers return errors instead of failing
// a test so a test can pin those reports.

// listenerChildReadyTimeout bounds how long a listener fixture's child may take
// to print its ready line.
const listenerChildReadyTimeout = 5 * time.Second

// tcpListenerScript binds argv[1] on 127.0.0.1 with SO_REUSEADDR, listens and
// then prints its ready line.
const tcpListenerScript = `
import signal
import socket
import sys
import time
port = int(sys.argv[1])
sock = socket.socket()
sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
sock.bind(("127.0.0.1", port))
sock.listen(5)
print("ready", flush=True)
def _stop(*_args):
    raise SystemExit(0)
signal.signal(signal.SIGTERM, _stop)
signal.signal(signal.SIGINT, _stop)
while True:
    time.sleep(1)
`

// lockedDelayedTCPListenerScript takes an exclusive flock on argv[1], prints its
// ready line, waits argv[3] seconds and only then listens on argv[2].
const lockedDelayedTCPListenerScript = `
import fcntl
import os
import signal
import socket
import sys
import time

lock_file = sys.argv[1]
port = int(sys.argv[2])
delay_s = float(sys.argv[3])

os.makedirs(os.path.dirname(lock_file), exist_ok=True)
lock = open(lock_file, "a+")
fcntl.flock(lock.fileno(), fcntl.LOCK_EX)
print("locked", flush=True)
time.sleep(delay_s)
sock = socket.socket()
sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
sock.bind(("127.0.0.1", port))
sock.listen(5)
def _stop(*_args):
    raise SystemExit(0)
signal.signal(signal.SIGTERM, _stop)
signal.signal(signal.SIGINT, _stop)
while True:
    time.sleep(1)
`

// unixSocketScript listens on the unix socket path argv[1], then prints its
// ready line.
const unixSocketScript = `
import os
import socket
import sys
import time
path = sys.argv[1]
if os.path.exists(path):
    os.remove(path)
sock = socket.socket(socket.AF_UNIX)
sock.bind(path)
sock.listen(1)
print("ready", flush=True)
while True:
    time.sleep(1)
`

// openFileScript holds argv[1] open for append, then prints its ready line.
const openFileScript = `
import sys
import time
f = open(sys.argv[1], "a+")
f.write("held")
f.flush()
print("ready", flush=True)
while True:
    time.sleep(1)
`

// listenerChildFailure formats the failure every listener fixture reports when
// its child did not become ready: the subject, why the wait ended, how the child
// exited and what it wrote to stderr. Both errors stay reachable through
// errors.Is.
func listenerChildFailure(what string, readyErr, exitErr error, stderr []byte) error {
	if exitErr == nil {
		exitErr = errors.New("exit status 0")
	}
	return fmt.Errorf("%s did not become ready: %w (child exit: %w); child stderr:\n%s", what, readyErr, exitErr, stderr)
}

// startListenerChild runs `python3 -c script args...` (in dir when set) with its
// stderr in stderrPath and returns once the child has printed its first stdout
// line, which is returned without its newline. A child that exits first closes
// stdout, which ends the wait at once. what names the child in a failure and
// readyWhat names the line it was expected to print. On failure the child is
// killed and reaped before its stderr is read, so no tail is lost.
func startListenerChild(what, readyWhat, stderrPath, dir, script string, args ...string) (*exec.Cmd, string, error) {
	stderrFile, err := os.Create(stderrPath)
	if err != nil {
		return nil, "", fmt.Errorf("create %s stderr: %w", what, err)
	}
	defer stderrFile.Close() //nolint:errcheck // the child writes through its own descriptor
	lineR, lineW, err := os.Pipe()
	if err != nil {
		return nil, "", fmt.Errorf("create %s ready pipe: %w", what, err)
	}
	defer lineR.Close() //nolint:errcheck // read end of the ready pipe
	proc := exec.Command("python3", append([]string{"-c", script}, args...)...)
	proc.Stdout = lineW
	proc.Stderr = stderrFile
	proc.Dir = dir
	err = proc.Start()
	_ = lineW.Close()
	if err != nil {
		return nil, "", fmt.Errorf("start %s: %w", what, err)
	}
	type readyLine struct {
		text string
		err  error
	}
	lines := make(chan readyLine, 1)
	go func() {
		text, err := bufio.NewReader(lineR).ReadString('\n')
		lines <- readyLine{text: text, err: err}
	}()
	var readyErr error
	select {
	case line := <-lines:
		if line.err == nil {
			return proc, strings.TrimSpace(line.text), nil
		}
		readyErr = fmt.Errorf("child closed stdout before printing %s: %w", readyWhat, line.err)
	case <-time.After(listenerChildReadyTimeout):
		readyErr = fmt.Errorf("child printed no %s within %v", readyWhat, listenerChildReadyTimeout)
	}
	_ = proc.Process.Kill()
	waitErr := proc.Wait()
	stderr, err := os.ReadFile(stderrPath)
	if err != nil {
		stderr = []byte(err.Error())
	}
	return nil, "", listenerChildFailure(what, readyErr, waitErr, stderr)
}

// launchListenerChild is startListenerChild for children that print a ready
// line, with the child's stderr in a file under scratchDir.
func launchListenerChild(scratchDir, what, dir, script string, args ...string) (*exec.Cmd, error) {
	proc, _, err := startListenerChild(what, "ready", filepath.Join(scratchDir, "listener-child.stderr"), dir, script, args...)
	return proc, err
}

func launchTCPListenerProcess(scratchDir string, port int) (*exec.Cmd, error) {
	return launchListenerChild(scratchDir, fmt.Sprintf("listener process on %d", port), "", tcpListenerScript, strconv.Itoa(port))
}

func launchTCPListenerProcessInDir(scratchDir string, port int, dir string) (*exec.Cmd, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("MkdirAll(%s): %w", dir, err)
	}
	return launchListenerChild(scratchDir, fmt.Sprintf("listener process on %d in %s", port, dir), dir, tcpListenerScript, strconv.Itoa(port))
}

// launchLockedDelayedTCPListenerProcessInDir returns once the child holds
// lockFile; it listens on port only after delay.
func launchLockedDelayedTCPListenerProcessInDir(scratchDir, lockFile string, port int, dir string, delay time.Duration) (*exec.Cmd, error) {
	for _, d := range []string{filepath.Dir(lockFile), dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, fmt.Errorf("MkdirAll(%s): %w", d, err)
		}
	}
	return launchListenerChild(scratchDir, fmt.Sprintf("locked delayed listener process on %d in %s", port, dir), dir, lockedDelayedTCPListenerScript,
		lockFile, strconv.Itoa(port), strconv.FormatFloat(delay.Seconds(), 'f', 3, 64))
}

func launchUnixSocketProcess(scratchDir, socketPath string) (*exec.Cmd, error) {
	return launchListenerChild(scratchDir, "unix socket process on "+socketPath, "", unixSocketScript, socketPath)
}

func launchOpenFileProcess(scratchDir, path string) (*exec.Cmd, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	return launchListenerChild(scratchDir, "open-file process on "+path, "", openFileScript, path)
}

// startOpenFileAndTCPListenerProcess starts a python3 child that holds path
// open and listens on a loopback TCP port, and returns the child and that
// port. The child binds port 0 and reports the port it got. A port reserved by
// bind-and-close beforehand can be taken by a concurrent test action before
// the child binds it, since remote test actions share one loopback port
// space, and the child then dies with EADDRINUSE (ga-bd8cn1x).
func startOpenFileAndTCPListenerProcess(t *testing.T, path string, dir string) (*exec.Cmd, int) {
	t.Helper()
	proc, port, err := startOpenFileAndTCPListener(path, dir, filepath.Join(t.TempDir(), "listener.stderr"))
	if err != nil {
		t.Fatal(err)
	}
	return proc, port
}

// openFileAndTCPListenerScript holds argv[1] open for append and binds a
// loopback port 0 itself: 127.0.0.1:P and, when the host has it, the v6-only
// [::1]:P twin, so a listener a concurrent test action owns on [::1]:P cannot
// be mistaken for this child's. It retries the pair while a foreign listener
// owns the twin, and prints P only once both are bound and the v4 socket
// listens. The twin stays bound but never listens.
const openFileAndTCPListenerScript = `
import errno
import signal
import socket
import sys
import time
f = open(sys.argv[1], "a+")
f.write("held")
f.flush()
def bound_pair():
    spare = []
    try:
        for _ in range(64):
            sock = socket.socket()
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind(("127.0.0.1", 0))
            port = sock.getsockname()[1]
            try:
                twin = socket.socket(socket.AF_INET6)
                twin.setsockopt(socket.IPPROTO_IPV6, socket.IPV6_V6ONLY, 1)
                twin.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                twin.bind(("::1", port))
            except OSError as e:
                if e.errno == errno.EADDRINUSE:
                    spare.append(sock)
                    continue
                if e.errno in (errno.EADDRNOTAVAIL, errno.EAFNOSUPPORT, errno.EPROTONOSUPPORT):
                    return sock, None
                raise
            return sock, twin
        raise SystemExit("no port free on both loopback families in 64 tries")
    finally:
        for s in spare:
            s.close()
sock, twin = bound_pair()
sock.listen(5)
print(sock.getsockname()[1], flush=True)
def _stop(*_args):
    raise SystemExit(0)
signal.signal(signal.SIGTERM, _stop)
signal.signal(signal.SIGINT, _stop)
while True:
    time.sleep(1)
`

// startOpenFileAndTCPListener starts the child for
// startOpenFileAndTCPListenerProcess with its stderr in stderrPath. The child
// prints its port on stdout once it listens. A child that exits first closes
// stdout, which ends the wait at once, and the error carries its exit status
// and stderr.
func startOpenFileAndTCPListener(path, dir, stderrPath string) (*exec.Cmd, int, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, 0, err
	}
	proc, line, err := startListenerChild("open file listener "+path, "its port", stderrPath, strings.TrimSpace(dir), openFileAndTCPListenerScript, path)
	if err != nil {
		return nil, 0, err
	}
	port, err := strconv.Atoi(line)
	if err != nil {
		_ = proc.Process.Kill()
		_ = proc.Wait()
		return nil, 0, fmt.Errorf("parse port line %q: %w", line, err)
	}
	return proc, port, nil
}

// TestStartOpenFileAndTCPListenerReportsChildStderrWhenChildExits pins the
// fixture's failure report: a child that dies before it listens ends the wait
// at once, and the error carries its exit status and stderr (ga-bd8cn1x).
func TestStartOpenFileAndTCPListenerReportsChildStderrWhenChildExits(t *testing.T) {
	// A directory cannot be opened for append, so the child exits with a
	// traceback before it binds.
	path := t.TempDir()
	proc, _, err := startOpenFileAndTCPListener(path, "", filepath.Join(t.TempDir(), "listener.stderr"))
	if err == nil {
		_ = proc.Process.Kill()
		_ = proc.Wait()
		t.Fatal("startOpenFileAndTCPListener succeeded, want the child's open failure")
	}
	for _, want := range []string{"closed stdout before printing its port", "exit status 1", "IsADirectoryError"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
}

func processHoldsDeletedPath(pid int, targetPath string) bool {
	fdDir := filepath.Join("/proc", strconv.Itoa(pid), "fd")
	entries, err := os.ReadDir(fdDir)
	if err == nil {
		for _, entry := range entries {
			target, readErr := os.Readlink(filepath.Join(fdDir, entry.Name()))
			if readErr != nil || !strings.Contains(target, " (deleted)") {
				continue
			}
			if samePath(strings.TrimSuffix(target, " (deleted)"), targetPath) {
				return true
			}
		}
	}
	for _, target := range deletedDataInodeTargetsFromLsof(pid) {
		if samePath(target, targetPath) {
			return true
		}
	}
	return false
}

func TestProcessHasDeletedDataInodesIgnoresDeletedNomsLock(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	lockPath := filepath.Join(layout.DataDir, "hq", ".dolt", "noms", "LOCK")
	proc := startOpenFileProcess(t, lockPath)
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	if err := os.Remove(lockPath); err != nil {
		t.Fatalf("Remove(lock): %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !processHoldsDeletedPath(proc.Process.Pid, lockPath) {
		if time.Now().After(deadline) {
			t.Fatalf("process %d did not hold deleted %s", proc.Process.Pid, lockPath)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if processHasDeletedDataInodes(proc.Process.Pid, layout.DataDir) {
		t.Fatalf("processHasDeletedDataInodes(%d, %q) = true, want false for deleted noms LOCK", proc.Process.Pid, layout.DataDir)
	}
}

func TestDoltStateQueryProbeCmdUsesDoltHelper(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "query-probe", "--host", "0.0.0.0", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	text := string(invocation)
	for _, want := range []string{"--host 127.0.0.1", "--port 3311", "--user root", "sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"} {
		if !strings.Contains(text, want) {
			t.Fatalf("dolt invocation missing %q: %s", want, text)
		}
	}
}

func TestDoltStateReadOnlyCheckCmdDetectsReadOnly(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\ninformation_schema\nmysql\ndolt\ndolt_cluster\n__gc_probe\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*"__gc_read_only_probe"*)
    echo 'database is read only' >&2
    exit 1
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "read-only-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	text := string(invocation)
	bt := "`"
	assertNoManagedDoltProbeDrop(t, "read-only-check invocation", text)
	assertNoManagedDoltProbeLegacyTarget(t, "read-only-check invocation", text)
	wantWrite := "REPLACE INTO " + bt + "gascity" + bt + "." + bt + managedDoltProbeTable + bt + " VALUES (1)"
	if !strings.Contains(text, wantWrite) {
		t.Fatalf("read-only-check invocation = %s, want %q", text, wantWrite)
	}
}

func TestDoltStateReadOnlyCheckCmdReturnsErrExitWhenWritable(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\n'
    exit 0
    ;;
  *)
    exit 0
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "read-only-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stderr = %s", code, stderr.String())
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	assertNoManagedDoltProbeLegacyTarget(t, "read-only-check writable invocation", string(invocation))
}

func TestDoltStateReadOnlyCheckCmdNoUserDatabaseReturnsDiagnostic(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ninformation_schema\nmysql\ndolt\ndolt_cluster\nperformance_schema\nsys\n__gc_probe\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*"__gc_read_only_probe"*)
    echo "unexpected write probe without a user database" >&2
    exit 2
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "read-only-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stdout = %s stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "no user database") {
		t.Fatalf("stderr = %q, want no-user-database diagnostic", stderr.String())
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	if strings.Contains(string(invocation), "CREATE TABLE IF NOT EXISTS") {
		t.Fatalf("read-only-check ran write probe without user database:\n%s", invocation)
	}
}

func TestDoltStateResetProbeCmdDropsManagedProbeDatabase(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\ninformation_schema\nbeads\n__gc_probe\n'
    exit 0
    ;;
  *"DROP DATABASE IF EXISTS __gc_probe"*)
    exit 0
    ;;
  *"DROP TABLE IF EXISTS"*"__gc_read_only_probe"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "reset-probe", "--host", "127.0.0.1", "--port", "3311", "--user", "root", "--force"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	text := string(invocation)
	if !strings.Contains(text, "DROP DATABASE IF EXISTS "+managedDoltProbeDatabase) {
		t.Fatalf("reset-probe invocation = %s, want managed probe drop", text)
	}
	for _, want := range []string{"DROP TABLE IF EXISTS `gascity`.`" + managedDoltProbeTable + "`", "DROP TABLE IF EXISTS `beads`.`" + managedDoltProbeTable + "`"} {
		if !strings.Contains(text, want) {
			t.Fatalf("reset-probe invocation = %s, want %q", text, want)
		}
	}
}

func TestDoltStateResetProbeCmdRequiresForce(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "reset-probe", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stderr = %s", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "refusing to reset health probe artifacts without --force") ||
		!strings.Contains(stderr.String(), managedDoltProbeDatabase) ||
		!strings.Contains(stderr.String(), "legacy bead store") {
		t.Fatalf("stderr = %q, want force warning with legacy bead store context", stderr.String())
	}
}

func TestDoltStateResetProbeCmdUsesDirectConnectionWithPassword(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
exit 42
`)
	t.Setenv("GC_DOLT_PASSWORD", "secret")
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	oldResetDirect := managedDoltResetProbeDirectFn
	called := false
	managedDoltResetProbeDirectFn = func(host, port, user string) error {
		called = true
		if host != "127.0.0.1" || port != "3311" || user != "root" {
			t.Fatalf("managedDoltResetProbeDirectFn(%q, %q, %q), want requested connection", host, port, user)
		}
		return nil
	}
	t.Cleanup(func() {
		managedDoltResetProbeDirectFn = oldResetDirect
	})

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "reset-probe", "--host", "127.0.0.1", "--port", "3311", "--user", "root", "--force"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	if !called {
		t.Fatalf("managedDoltResetProbeDirectFn was not called")
	}
	if _, err := os.Stat(invocationFile); !os.IsNotExist(err) {
		t.Fatalf("dolt CLI invocation file exists after password reset path: err=%v", err)
	}
}

func TestDoltStateHealthCheckCmdReportsReadOnlyAndConnectionCount(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\ninformation_schema\nmysql\ndolt\ndolt_cluster\n__gc_probe\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*"__gc_read_only_probe"*)
    echo 'database is read only' >&2
    exit 1
    ;;
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.PROCESSLIST"*)
    printf 'cnt\n812\n'
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "health-check", "--host", "0.0.0.0", "--port", "3311", "--user", "root", "--check-read-only"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["query_ready"] != "true" {
		t.Fatalf("query_ready = %q, want true", got["query_ready"])
	}
	if got["read_only"] != "true" {
		t.Fatalf("read_only = %q, want true", got["read_only"])
	}
	if got["connection_count"] != "812" {
		t.Fatalf("connection_count = %q, want 812", got["connection_count"])
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	text := string(invocation)
	assertNoManagedDoltProbeDrop(t, "health-check read-only probe", text)
	assertNoManagedDoltProbeLegacyTarget(t, "health-check read-only probe", text)
	bt := "`"
	wantWrite := "REPLACE INTO " + bt + "gascity" + bt + "." + bt + managedDoltProbeTable + bt + " VALUES (1)"
	if !strings.Contains(text, wantWrite) {
		t.Fatalf("health-check probe = %s, want %q", text, wantWrite)
	}
	for _, want := range []string{"--host 127.0.0.1", "--port 3311", "--user root", "SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA", "information_schema.PROCESSLIST", "SHOW DATABASES"} {
		if strings.Contains(text, want) == false {
			t.Fatalf("dolt invocation missing %q: %s", want, text)
		}
	}
}

func TestDoltStateHealthCheckCmdNoUserDatabaseReportsUnknown(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ninformation_schema\nmysql\ndolt\ndolt_cluster\nperformance_schema\nsys\n__gc_probe\n'
    exit 0
    ;;
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.PROCESSLIST"*)
    printf 'cnt\n0\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*)
    echo "unexpected write probe without a user database" >&2
    exit 2
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "health-check", "--host", "0.0.0.0", "--port", "3311", "--user", "root", "--check-read-only"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stdout = %s stderr = %s", code, stdout.String(), stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["query_ready"] != "true" {
		t.Fatalf("query_ready = %q, want true", got["query_ready"])
	}
	if got["read_only"] != "unknown" {
		t.Fatalf("read_only = %q, want unknown", got["read_only"])
	}
	if got["connection_count"] != "0" {
		t.Fatalf("connection_count = %q, want 0", got["connection_count"])
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	if strings.Contains(string(invocation), "CREATE TABLE IF NOT EXISTS") {
		t.Fatalf("health-check ran write probe without user database:\n%s", invocation)
	}
}

func TestDoltStateHealthCheckCmdSkipsReadOnlyAndBestEffortCount(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.PROCESSLIST"*)
    exit 1
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "health-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["read_only"] != "false" {
		t.Fatalf("read_only = %q, want false", got["read_only"])
	}
	if got["connection_count"] != "" {
		t.Fatalf("connection_count = %q, want blank", got["connection_count"])
	}
	invocation, err := os.ReadFile(invocationFile)
	if err != nil {
		t.Fatalf("ReadFile(invocation): %v", err)
	}
	text := string(invocation)
	if strings.Contains(text, "CREATE TABLE IF NOT EXISTS") && strings.Contains(text, managedDoltProbeTable) {
		t.Fatalf("health-check unexpectedly ran read-only probe: %s", text)
	}
	if strings.Contains(text, "SHOW DATABASES") {
		t.Fatalf("health-check unexpectedly enumerated databases without --check-read-only: %s", text)
	}
	assertNoManagedDoltProbeLegacyTarget(t, "health-check skip-read-only probe", text)
	for _, want := range []string{"SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA", "information_schema.PROCESSLIST"} {
		if strings.Contains(text, want) == false {
			t.Fatalf("dolt invocation missing %q: %s", want, text)
		}
	}
}

func TestDoltStateHealthCheckCmdReturnsErrExitWhenProbeFails(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
echo 'query failed' >&2
exit 1
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "health-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stderr = %s", code, stderr.String())
	}
}

func TestDoltStateHealthCheckCmdReturnsErrExitWhenReadOnlyProbeFails(t *testing.T) {
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*"__gc_read_only_probe"*)
    echo 'probe exploded' >&2
    exit 1
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "health-check", "--host", "127.0.0.1", "--port", "3311", "--user", "root", "--check-read-only"}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stdout = %s stderr = %s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "health-check") {
		t.Fatalf("stderr = %q, want health-check failure", stderr.String())
	}
}

func TestDoltStateWaitReadyCmdReturnsReady(t *testing.T) {
	cityPath := t.TempDir()
	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcess(t, port)
	t.Cleanup(func() {
		_ = listener.Process.Kill()
		_, _ = listener.Process.Wait()
	})

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"dolt-state", "wait-ready",
		"--city", cityPath,
		"--host", "0.0.0.0",
		"--port", strconv.Itoa(port),
		"--user", "root",
		"--pid", strconv.Itoa(listener.Process.Pid),
		"--timeout-ms", "1000",
	}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["ready"] != "true" {
		t.Fatalf("ready = %q, want true", got["ready"])
	}
	if got["pid_alive"] != "true" {
		t.Fatalf("pid_alive = %q, want true", got["pid_alive"])
	}
	if got["deleted_inodes"] != "false" {
		t.Fatalf("deleted_inodes = %q, want false", got["deleted_inodes"])
	}
}

func TestDoltStateWaitReadyCmdDetectsDeletedInodes(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s
' "$*" >> "$INVOCATION_FILE"
case "$*" in
  *"sql -r csv -q SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	deletedPath := filepath.Join(layout.DataDir, "held.db")
	proc, port := startOpenFileAndTCPListenerProcess(t, deletedPath, "")
	t.Cleanup(func() {
		_ = proc.Process.Kill()
		_, _ = proc.Process.Wait()
	})
	if err := os.Remove(deletedPath); err != nil {
		t.Fatalf("Remove(%s): %v", deletedPath, err)
	}
	requireDeletedPathHeld(t, proc.Process.Pid, deletedPath)

	var stdout, stderr bytes.Buffer
	code := run([]string{
		"dolt-state", "wait-ready",
		"--city", cityPath,
		"--host", "127.0.0.1",
		"--port", strconv.Itoa(port),
		"--user", "root",
		"--pid", strconv.Itoa(proc.Process.Pid),
		"--timeout-ms", "1000",
		"--check-deleted",
	}, &stdout, &stderr)
	if code != 1 {
		t.Fatalf("run() = %d, want 1; stdout = %s stderr = %s", code, stdout.String(), stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["ready"] != "false" {
		t.Fatalf("ready = %q, want false", got["ready"])
	}
	if got["pid_alive"] != "true" {
		t.Fatalf("pid_alive = %q, want true", got["pid_alive"])
	}
	if got["deleted_inodes"] != "true" {
		t.Fatalf("deleted_inodes = %q, want true", got["deleted_inodes"])
	}
}

func TestDoltStateStopManagedCmdStopsManagedPID(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	proc := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = proc.Process.Kill()
		_ = proc.Wait()
	}()
	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(proc.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	state := doltRuntimeState{
		Running:   true,
		PID:       proc.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		t.Fatalf("write published dolt runtime state: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "stop-managed", "--city", cityPath, "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["had_pid"] != "true" {
		t.Fatalf("had_pid = %q, want true", got["had_pid"])
	}
	if got["forced"] != "false" {
		t.Fatalf("forced = %q, want false", got["forced"])
	}
	deadline := time.Now().Add(5 * time.Second)
	for managedStopPIDAlive(proc.Process.Pid) {
		if time.Now().After(deadline) {
			t.Fatalf("pid %d still alive after stop-managed", proc.Process.Pid)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, err := os.Stat(layout.PIDFile); !os.IsNotExist(err) {
		t.Fatalf("pid file still present, err = %v", err)
	}
	if _, err := os.Stat(managedDoltStatePath(cityPath)); !os.IsNotExist(err) {
		t.Fatalf("published dolt runtime state still present, err = %v", err)
	}
	state, err = readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	if state.Running {
		t.Fatalf("state.Running = true, want false")
	}
	if state.PID != 0 {
		t.Fatalf("state.PID = %d, want 0", state.PID)
	}
	if state.Port != port {
		t.Fatalf("state.Port = %d, want %d", state.Port, port)
	}
}

func TestDoltStateStopManagedCmdCleansStaleStateWhenNoPID(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	stalePort := reserveRandomTCPPort(t)
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.WriteFile(layout.PIDFile, []byte("999999\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       999999,
		Port:      stalePort,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "stop-managed", "--city", cityPath, "--port", strconv.Itoa(stalePort)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["had_pid"] != "false" {
		t.Fatalf("had_pid = %q, want false", got["had_pid"])
	}
	if _, err := os.Stat(layout.PIDFile); !os.IsNotExist(err) {
		t.Fatalf("pid file still present, err = %v", err)
	}
	state, err := readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	if state.Running {
		t.Fatalf("state.Running = true, want false")
	}
	if state.PID != 0 {
		t.Fatalf("state.PID = %d, want 0", state.PID)
	}
	if state.Port != stalePort {
		t.Fatalf("state.Port = %d, want %d", state.Port, stalePort)
	}
}

func TestDoltStateStopManagedCmdDoesNotKillImposterPortHolder(t *testing.T) {
	skipWithoutProcessInspection(t)

	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}

	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcess(t, port)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "stop-managed", "--city", cityPath, "--port", strconv.Itoa(port)}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stderr = %s", code, stderr.String())
	}

	got := parseDoltStateOutput(t, stdout.String())
	if got["had_pid"] != "false" {
		t.Fatalf("had_pid = %q, want false for imposter port-holder", got["had_pid"])
	}
	if !managedStopPIDAlive(listener.Process.Pid) {
		t.Fatalf("imposter pid %d was killed by stop-managed", listener.Process.Pid)
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		t.Fatalf("imposter listener on %d stopped accepting connections: %v", port, err)
	}
	_ = conn.Close()

	state, err := readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	if state.Running {
		t.Fatalf("state.Running = true, want false")
	}
	if state.PID != 0 {
		t.Fatalf("state.PID = %d, want 0", state.PID)
	}
	if state.Port != port {
		t.Fatalf("state.Port = %d, want %d", state.Port, port)
	}
}

func TestDoltStateRecoverManagedCmdReportsReadOnlyAndRestarts(t *testing.T) {
	skipSlowCmdGCTest(t, "spawns managed dolt recovery processes; run make test-cmd-gc-process for full coverage")
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	original := startTCPListenerProcessInDir(t, port, layout.DataDir)
	defer func() {
		_ = original.Process.Kill()
		_ = original.Wait()
	}()
	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(original.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       original.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation.txt")
	readOnlyOnce := filepath.Join(t.TempDir(), "read-only-once")
	if err := os.WriteFile(readOnlyOnce, []byte("1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(read-only-once): %v", err)
	}
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
printf '%s\n' "$*" >> "$INVOCATION_FILE"
case "$*" in
  "sql-server --config "*)
    config_file=$3
    port=$(awk '/port:/ {print $2; exit}' "$config_file")
    data_dir=$(awk '/data_dir:/ {print $2; exit}' "$config_file" | tr -d '"')
    exec python3 - "$port" "$data_dir" <<'INNERPY'
import os
import signal
import socket
import sys
import time

port = int(sys.argv[1])
data_dir = sys.argv[2]
if data_dir:
    os.chdir(data_dir)
sock = socket.socket()
sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
sock.bind(("127.0.0.1", port))
sock.listen(5)
def _stop(*_args):
    raise SystemExit(0)
signal.signal(signal.SIGTERM, _stop)
signal.signal(signal.SIGINT, _stop)
while True:
    time.sleep(1)
INNERPY
    ;;
  *"SELECT COUNT(*) AS cnt FROM information_schema.PROCESSLIST"*)
    printf 'cnt\n1\n'
    ;;
  *"SELECT COUNT(*) AS cnt FROM information_schema.SCHEMATA"*)
    exit 0
    ;;
  *"sql -r csv -q SHOW DATABASES"*)
    printf 'Database\ngascity\n'
    exit 0
    ;;
  *"CREATE TABLE IF NOT EXISTS"*"__gc_read_only_probe"*)
    if [ -f "$READ_ONLY_ONCE" ]; then
      rm -f "$READ_ONLY_ONCE"
      echo "read only" >&2
      exit 1
    fi
    exit 0
    ;;
  *)
    echo "unexpected command: $*" >&2
    exit 2
    ;;
esac
`)
	t.Setenv("INVOCATION_FILE", invocationFile)
	t.Setenv("READ_ONLY_ONCE", readOnlyOnce)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Cleanup(func() {
		if state, err := readDoltRuntimeStateFile(layout.StateFile); err == nil && state.PID > 0 {
			_ = terminateManagedDoltPID("", state.PID)
		}
	})

	var stdout, stderr bytes.Buffer
	code := run([]string{"dolt-state", "recover-managed", "--city", cityPath, "--host", "127.0.0.1", "--port", strconv.Itoa(port), "--user", "root", "--timeout-ms", "5000"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("run() = %d, stdout = %s stderr = %s", code, stdout.String(), stderr.String())
	}
	got := parseDoltStateOutput(t, stdout.String())
	if got["diagnosed_read_only"] != "true" {
		t.Fatalf("diagnosed_read_only = %q, want true", got["diagnosed_read_only"])
	}
	if got["had_pid"] != "true" {
		t.Fatalf("had_pid = %q, want true", got["had_pid"])
	}
	if got["ready"] != "true" {
		t.Fatalf("ready = %q, want true", got["ready"])
	}
	if got["healthy"] != "true" {
		t.Fatalf("healthy = %q, want true", got["healthy"])
	}
	if got["restarted"] != "true" {
		t.Fatalf("restarted = %q, want true", got["restarted"])
	}
	state, err := readDoltRuntimeStateFile(layout.StateFile)
	if err != nil {
		t.Fatalf("readDoltRuntimeStateFile: %v", err)
	}
	published, err := readDoltRuntimeStateFile(managedDoltStatePath(cityPath))
	if err != nil {
		t.Fatalf("read published dolt runtime state: %v", err)
	}
	if !state.Running {
		t.Fatalf("state.Running = false, want true")
	}
	if !published.Running {
		t.Fatalf("published.Running = false, want true")
	}
	if state.PID == 0 || state.PID == original.Process.Pid {
		t.Fatalf("state.PID = %d, want a new managed pid", state.PID)
	}
	if published.PID != state.PID {
		t.Fatalf("published.PID = %d, want %d", published.PID, state.PID)
	}
	if published.Port != state.Port {
		t.Fatalf("published.Port = %d, want %d", published.Port, state.Port)
	}
	if managedStopPIDAlive(original.Process.Pid) {
		t.Fatalf("original pid %d still alive after recovery", original.Process.Pid)
	}
}

func TestRecoverManagedDoltProcessReturnsWhenConcurrentStarterBecomesReady(t *testing.T) {
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	port := reserveRandomTCPPort(t)
	starter := startLockedDelayedTCPListenerProcessInDir(t, layout.LockFile, port, layout.DataDir, 600*time.Millisecond)
	defer func() {
		_ = starter.Process.Kill()
		_ = starter.Wait()
	}()

	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(starter.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   true,
		PID:       starter.Process.Pid,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile: %v", err)
	}

	t.Setenv("GC_DOLT_PASSWORD", "test-password")
	oldQueryProbeDirect := managedDoltQueryProbeDirectFn
	oldReadOnlyDirect := managedDoltReadOnlyStateDirectFn
	oldConnectionCountDirect := managedDoltConnectionCountDirectFn
	managedDoltQueryProbeDirectFn = func(_, _, _ string) error { return nil }
	managedDoltReadOnlyStateDirectFn = func(_, _, _, _ string) (string, error) { return "false", nil }
	managedDoltConnectionCountDirectFn = func(_, _, _ string) (string, error) { return "1", nil }
	defer func() {
		managedDoltQueryProbeDirectFn = oldQueryProbeDirect
		managedDoltReadOnlyStateDirectFn = oldReadOnlyDirect
		managedDoltConnectionCountDirectFn = oldConnectionCountDirect
	}()

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", strconv.Itoa(port), "root", "warning", 3*time.Second)
	if err != nil {
		t.Fatalf("recoverManagedDoltProcess() error = %v", err)
	}
	if !report.HadPID {
		t.Fatalf("recoverManagedDoltProcess().HadPID = false, want true")
	}
	if !report.Ready {
		t.Fatalf("recoverManagedDoltProcess().Ready = false, want true")
	}
	if !report.Healthy {
		t.Fatalf("recoverManagedDoltProcess().Healthy = false, want true")
	}
	if report.PID != starter.Process.Pid {
		t.Fatalf("recoverManagedDoltProcess().PID = %d, want %d", report.PID, starter.Process.Pid)
	}

	probeLock, _, err := openManagedDoltLifecycleLock(cityPath)
	if err != nil {
		t.Fatalf("openManagedDoltLifecycleLock: %v", err)
	}
	locked, err := tryManagedDoltLifecycleLock(probeLock)
	if err != nil {
		_ = probeLock.Close()
		t.Fatalf("tryManagedDoltLifecycleLock: %v", err)
	}
	if locked {
		releaseManagedDoltLifecycleLock(probeLock)
		t.Fatal("recoverManagedDoltProcess() returned after concurrent starter released the lifecycle lock, want success while the concurrent starter still owns it")
	}
	_ = probeLock.Close()

	published, err := readDoltRuntimeStateFile(managedDoltStatePath(cityPath))
	if err != nil {
		t.Fatalf("read published dolt runtime state: %v", err)
	}
	if !published.Running {
		t.Fatalf("published.Running = false, want true")
	}
	if published.PID != starter.Process.Pid {
		t.Fatalf("published.PID = %d, want %d", published.PID, starter.Process.Pid)
	}
	if published.Port != port {
		t.Fatalf("published.Port = %d, want %d", published.Port, port)
	}
}

func TestRecoverManagedDoltProcessReusesHealthyManagedServerOnReboundPort(t *testing.T) {
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	oldPort := reserveRandomTCPPort(t)
	newPort := reserveRandomTCPPort(t)
	for newPort == oldPort {
		newPort = reserveRandomTCPPort(t)
	}
	listener := startTCPListenerProcessInDir(t, newPort, layout.DataDir)
	defer func() {
		_ = listener.Process.Kill()
		_ = listener.Wait()
	}()

	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(listener.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	state := doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      newPort,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(layout): %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
case "${1:-}" in
  config)
    exit 0
    ;;
  *)
    printf 'dolt %s\n' "$*" >> "$INVOCATION_FILE"
    exit 1
    ;;
esac
`)
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))
	t.Setenv("GC_DOLT_PASSWORD", "test-password")

	oldQueryProbeDirect := managedDoltQueryProbeDirectFn
	oldReadOnlyDirect := managedDoltReadOnlyStateDirectFn
	oldConnectionCountDirect := managedDoltConnectionCountDirectFn
	managedDoltQueryProbeDirectFn = func(_, port, _ string) error {
		if port != strconv.Itoa(newPort) {
			return fmt.Errorf("unexpected query probe port %s", port)
		}
		return nil
	}
	managedDoltReadOnlyStateDirectFn = func(_, port, _, _ string) (string, error) {
		if port != strconv.Itoa(newPort) {
			return "", fmt.Errorf("unexpected read-only probe port %s", port)
		}
		return "false", nil
	}
	managedDoltConnectionCountDirectFn = func(_, port, _ string) (string, error) {
		if port != strconv.Itoa(newPort) {
			return "", fmt.Errorf("unexpected connection-count probe port %s", port)
		}
		return "1", nil
	}
	defer func() {
		managedDoltQueryProbeDirectFn = oldQueryProbeDirect
		managedDoltReadOnlyStateDirectFn = oldReadOnlyDirect
		managedDoltConnectionCountDirectFn = oldConnectionCountDirect
	}()

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", strconv.Itoa(oldPort), "root", "warning", 2*time.Second)
	if err != nil {
		t.Fatalf("recoverManagedDoltProcess() error = %v", err)
	}
	if !report.HadPID {
		t.Fatalf("recoverManagedDoltProcess().HadPID = false, want true")
	}
	if !report.Ready {
		t.Fatalf("recoverManagedDoltProcess().Ready = false, want true")
	}
	if !report.Healthy {
		t.Fatalf("recoverManagedDoltProcess().Healthy = false, want true")
	}
	if report.PID != listener.Process.Pid {
		t.Fatalf("recoverManagedDoltProcess().PID = %d, want %d", report.PID, listener.Process.Pid)
	}
	if report.Port != newPort {
		t.Fatalf("recoverManagedDoltProcess().Port = %d, want %d", report.Port, newPort)
	}
	if !managedStopPIDAlive(listener.Process.Pid) {
		t.Fatalf("listener pid %d no longer alive after recovery", listener.Process.Pid)
	}
	if invocation, err := os.ReadFile(invocationFile); err == nil && strings.TrimSpace(string(invocation)) != "" {
		t.Fatalf("recoverManagedDoltProcess() unexpectedly launched dolt:\n%s", string(invocation))
	}
	published, err := readDoltRuntimeStateFile(managedDoltStatePath(cityPath))
	if err != nil {
		t.Fatalf("read published dolt runtime state: %v", err)
	}
	if published.PID != listener.Process.Pid || published.Port != newPort {
		t.Fatalf("published state = %+v, want pid=%d port=%d", published, listener.Process.Pid, newPort)
	}
}

// TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy
// pins recover-managed when the readiness wait on a rebound port only ever
// failed to dial out of this host: it keeps the server and launches nothing,
// but reports ready and healthy as false, with ready_inconclusive set.
func TestRecoverManagedDoltProcessKeepsUnmeasuredServerWithoutReportingItHealthy(t *testing.T) {
	cityPath := t.TempDir()
	writeMinimalCityToml(t, cityPath)
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
		t.Fatalf("MkdirAll(runtime dir): %v", err)
	}
	if err := os.MkdirAll(layout.DataDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(data dir): %v", err)
	}

	oldPort := reserveRandomTCPPort(t)
	newPort := reserveRandomTCPPort(t)
	for newPort == oldPort {
		newPort = reserveRandomTCPPort(t)
	}
	listener := startTCPListenerProcessInDir(t, newPort, layout.DataDir)

	if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(listener.Process.Pid)+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pid): %v", err)
	}
	state := doltRuntimeState{
		Running:   true,
		PID:       listener.Process.Pid,
		Port:      newPort,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(layout): %v", err)
	}
	if err := writeDoltRuntimeStateFile(managedDoltStatePath(cityPath), state); err != nil {
		t.Fatalf("writeDoltRuntimeStateFile(published): %v", err)
	}

	binDir := t.TempDir()
	invocationFile := filepath.Join(t.TempDir(), "dolt-invocation")
	writeFakeDoltSQLBinary(t, binDir, invocationFile, `#!/bin/sh
set -eu
case "${1:-}" in
  config)
    exit 0
    ;;
  *)
    printf 'dolt %s\n' "$*" >> "$INVOCATION_FILE"
    exit 1
    ;;
esac
`)
	t.Setenv("PATH", strings.Join([]string{binDir, os.Getenv("PATH")}, string(os.PathListSeparator)))
	stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
		return nil, dialErrorFor("connect", syscall.EADDRNOTAVAIL)
	})

	report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", strconv.Itoa(oldPort), "root", "warning", 2*time.Second)
	if err != nil {
		t.Fatalf("recoverManagedDoltProcess() error = %v", err)
	}
	if report.Ready || report.Healthy || !report.ReadyInconclusive || report.Restarted {
		t.Fatalf("recoverManagedDoltProcess() = %+v, want ready and healthy false, ready_inconclusive true, no restart", report)
	}
	if report.Port != newPort {
		t.Fatalf("recoverManagedDoltProcess().Port = %d, want the kept server's port %d", report.Port, newPort)
	}
	if !managedStopPIDAlive(listener.Process.Pid) {
		t.Fatalf("listener pid %d no longer alive after recovery", listener.Process.Pid)
	}
	if invocation, err := os.ReadFile(invocationFile); err == nil && strings.TrimSpace(string(invocation)) != "" {
		t.Fatalf("recoverManagedDoltProcess() unexpectedly launched dolt:\n%s", string(invocation))
	}
}

func TestRecoverManagedDoltProcessWaitsForLockHolderWhenServerIsUnmeasured(t *testing.T) {
	cases := []struct {
		name  string
		errno syscall.Errno
	}{
		{name: "unmeasured server", errno: syscall.EADDRNOTAVAIL},
		{name: "refused server", errno: syscall.ECONNREFUSED},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cityPath := t.TempDir()
			writeMinimalCityToml(t, cityPath)
			layout, err := resolveManagedDoltRuntimeLayout(cityPath)
			if err != nil {
				t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
			}
			if err := os.MkdirAll(filepath.Dir(layout.PIDFile), 0o755); err != nil {
				t.Fatalf("MkdirAll(runtime dir): %v", err)
			}
			port := reserveRandomTCPPort(t)
			holder := startLockedDelayedTCPListenerProcessInDir(t, layout.LockFile, port, layout.DataDir, 0)
			defer func() {
				_ = holder.Process.Kill()
				_ = holder.Wait()
			}()
			if err := os.WriteFile(layout.PIDFile, []byte(strconv.Itoa(holder.Process.Pid)+"\n"), 0o644); err != nil {
				t.Fatalf("WriteFile(pid): %v", err)
			}
			if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
				Running:   true,
				PID:       holder.Process.Pid,
				Port:      port,
				DataDir:   layout.DataDir,
				StartedAt: time.Now().UTC().Format(time.RFC3339),
			}); err != nil {
				t.Fatalf("writeDoltRuntimeStateFile: %v", err)
			}
			stubManagedDoltDial(t, func(string, string, time.Duration) (net.Conn, error) {
				return nil, dialErrorFor("connect", tc.errno)
			})

			report, err := recoverManagedDoltProcess(cityPath, "127.0.0.1", strconv.Itoa(port), "root", "warning", 2*time.Second)
			if err == nil || !strings.Contains(err.Error(), "timed out waiting for concurrent managed dolt lifecycle to finish") {
				t.Fatalf("recoverManagedDoltProcess() error = %v, want it to keep waiting for the lifecycle lock holder", err)
			}
			if report.Ready || report.Healthy || report.ReadyInconclusive {
				t.Fatalf("recoverManagedDoltProcess() = %+v, want ready, healthy and ready_inconclusive false", report)
			}
			if _, err := os.Stat(managedDoltStatePath(cityPath)); !os.IsNotExist(err) {
				t.Fatalf("published dolt runtime state stat error = %v, want not exist while the lock holder owns the lifecycle", err)
			}
		})
	}
}

func writeFakeDoltSQLBinary(t *testing.T, binDir, invocationFile, body string) {
	t.Helper()
	script := strings.ReplaceAll(body, "$INVOCATION_FILE", invocationFile)
	path := filepath.Join(binDir, "dolt")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("WriteFile(fake dolt): %v", err)
	}
}

// TestDoltStateCityScopedLifecycleCommandsRefuseProviderOwnership ensures
// every legacy city-scoped helper used by the managed-Dolt script refuses
// before it can inspect, probe, stop, clean, start, or recover a bd-owned
// scope. Generic SQL-only helpers deliberately have no --city and remain out
// of this boundary.
func TestDoltStateCityScopedLifecycleCommandsRefuseProviderOwnership(t *testing.T) {
	commands := []struct {
		name string
		args func(city string) []string
	}{
		{name: "inspect", args: func(city string) []string {
			return []string{"dolt-state", "inspect-managed", "--city", city, "--port", "3307"}
		}},
		{name: "probe", args: func(city string) []string {
			return []string{"dolt-state", "probe-managed", "--city", city, "--host", "127.0.0.1", "--port", "3307"}
		}},
		{name: "existing", args: func(city string) []string {
			return []string{"dolt-state", "existing-managed", "--city", city, "--host", "127.0.0.1", "--port", "3307"}
		}},
		{name: "wait", args: func(city string) []string {
			return []string{"dolt-state", "wait-ready", "--city", city, "--host", "127.0.0.1", "--port", "3307", "--pid", "1"}
		}},
		{name: "stop", args: func(city string) []string {
			return []string{"dolt-state", "stop-managed", "--city", city, "--port", "3307"}
		}},
		{name: "start", args: func(city string) []string {
			return []string{"dolt-state", "start-managed", "--city", city, "--host", "127.0.0.1", "--port", "3307"}
		}},
		{name: "recover", args: func(city string) []string {
			return []string{"dolt-state", "recover-managed", "--city", city, "--host", "127.0.0.1", "--port", "3307"}
		}},
		{name: "preflight", args: func(city string) []string { return []string{"dolt-state", "preflight-clean", "--city", city} }},
	}
	states := []struct {
		name  string
		setup func(t *testing.T, city string)
	}{
		{
			name: "initializing",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "direct", Target: "local"}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "ready",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := persistProviderScopeOwnership(city, city, providerScopeIntent{Transport: "proxied", Target: "local"}); err != nil {
					t.Fatal(err)
				}
				if err := markProviderScopeOwnershipReady(city, city); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "corrupt",
			setup: func(t *testing.T, city string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(city, ".gc"), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(providerScopeOwnershipPath(city), []byte("not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, state := range states {
		for _, command := range commands {
			t.Run(state.name+"/"+command.name, func(t *testing.T) {
				city := t.TempDir()
				state.setup(t, city)
				var stdout, stderr bytes.Buffer
				if code := run(command.args(city), &stdout, &stderr); code == 0 {
					t.Fatalf("%s unexpectedly succeeded for provider-owned city", command.name)
				}
				if !strings.Contains(stderr.String(), "provider scope ownership") {
					t.Fatalf("%s stderr = %q, want provider ownership refusal", command.name, stderr.String())
				}
			})
		}
	}
}

// skipWithoutProcessInspection skips tests that need to identify port holders
// and open files. Linux answers both from /proc; other hosts need lsof.
func skipWithoutProcessInspection(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("/proc/net/tcp"); err == nil {
		return
	}
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("needs /proc or lsof to identify port holders")
	}
}

// TestDoltStateWriteProviderKeepsInfraScopeForSamePID covers a provider
// start/ensure-ready call against a live scoped server: save_state rewrites the
// provider state from flags only, and the scope record gc wrote when it started
// the server must survive while the recorded PID is unchanged, then be dropped
// once a different PID is recorded.
func TestDoltStateWriteProviderKeepsInfraScopeForSamePID(t *testing.T) {
	cityPath := t.TempDir()
	stateFile := providerManagedDoltStatePath(cityPath)
	const unit = "gascity-infra-0123abcd.scope"
	if err := writeDoltRuntimeStateFile(stateFile, doltRuntimeState{
		Running: true, PID: 4242, Port: 3311, DataDir: "/data", StartedAt: "2026-11-10T00:00:00Z", InfraScope: unit,
	}); err != nil {
		t.Fatal(err)
	}
	writeProvider := func(pid string) doltRuntimeState {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := newDoltStateCmd(&stdout, &stderr)
		cmd.SetArgs([]string{"write-provider", "--file", stateFile, "--pid", pid, "--running", "true", "--port", "3311", "--data-dir", "/data"})
		if err := cmd.Execute(); err != nil {
			t.Fatalf("write-provider --pid %s: %v (stderr %q)", pid, err, stderr.String())
		}
		state, err := readDoltRuntimeStateFile(stateFile)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}

	state := writeProvider("4242")
	if state.InfraScope != unit {
		t.Fatalf("same pid: infra_scope = %q, want %q", state.InfraScope, unit)
	}
	if err := publishManagedDoltRuntimeStateFromState(cityPath, state); err != nil {
		t.Fatalf("publish: %v", err)
	}
	published, err := readDoltRuntimeStateFile(managedDoltStatePath(cityPath))
	if err != nil {
		t.Fatal(err)
	}
	if published.InfraScope != unit {
		t.Fatalf("published infra_scope = %q, want %q", published.InfraScope, unit)
	}

	state = writeProvider("5151")
	if state.InfraScope != "" {
		t.Fatalf("different pid: infra_scope = %q, want empty", state.InfraScope)
	}
}

// TestRepairedManagedDoltRuntimeStateKeepsInfraScopeOnlyForItsPID: a recorded
// infra scope names the scope of the server whose PID is recorded. A repair
// that moves the state to the live port holder keeps it only when the holder
// is that server; otherwise doctor would point at another server's journal.
func TestRepairedManagedDoltRuntimeStateKeepsInfraScopeOnlyForItsPID(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	const unit = "gascity-infra-0123456789abcdef.scope"

	for _, tc := range []struct {
		name        string
		recordedPID int
		wantScope   string
	}{
		{name: "recorded for the port holder", recordedPID: listener.Process.Pid, wantScope: unit},
		{name: "recorded for a stale pid", recordedPID: 999999, wantScope: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, doltRuntimeState{
				Running:    true,
				PID:        tc.recordedPID,
				Port:       port,
				DataDir:    layout.DataDir,
				InfraScope: unit,
			})
			if !ok {
				t.Fatal("repairedManagedDoltRuntimeState = not ok, want ok")
			}
			if repaired.PID != listener.Process.Pid || repaired.InfraScope != tc.wantScope {
				t.Fatalf("repaired pid=%d infra_scope=%q, want pid=%d infra_scope=%q",
					repaired.PID, repaired.InfraScope, listener.Process.Pid, tc.wantScope)
			}
		})
	}
}

// TestRepairedManagedDoltRuntimeStateStampsStartedAtForANewHolder pins
// gastownhall/gascity#7294 cause 5: a repair that moves the state to a
// different live holder must not keep the dead server's started_at.
func TestRepairedManagedDoltRuntimeStateStampsStartedAtForANewHolder(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	const deadServerStartedAt = "2026-10-07T04:14:28Z"

	t.Run("recorded for the port holder", func(t *testing.T) {
		repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, doltRuntimeState{
			Running:   true,
			PID:       listener.Process.Pid,
			Port:      port,
			DataDir:   layout.DataDir,
			StartedAt: deadServerStartedAt,
		})
		if !ok {
			t.Fatal("repairedManagedDoltRuntimeState = not ok, want ok")
		}
		if repaired.StartedAt != deadServerStartedAt {
			t.Fatalf("repaired started_at = %q, want the holder's own %q", repaired.StartedAt, deadServerStartedAt)
		}
	})
	t.Run("recorded for a stale pid", func(t *testing.T) {
		before := time.Now().UTC().Truncate(time.Second)
		repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, doltRuntimeState{
			Running:    true,
			PID:        999999,
			Port:       port,
			DataDir:    layout.DataDir,
			StartedAt:  deadServerStartedAt,
			InfraScope: "gascity-infra-0123456789abcdef.scope",
		})
		after := time.Now().UTC()
		if !ok {
			t.Fatal("repairedManagedDoltRuntimeState = not ok, want ok")
		}
		if repaired.PID != listener.Process.Pid || repaired.InfraScope != "" {
			t.Fatalf("repaired pid=%d infra_scope=%q, want pid=%d infra_scope=\"\"", repaired.PID, repaired.InfraScope, listener.Process.Pid)
		}
		startedAt, err := time.Parse(time.RFC3339, repaired.StartedAt)
		if err != nil {
			t.Fatalf("repaired started_at %q: %v", repaired.StartedAt, err)
		}
		if startedAt.Before(before) || startedAt.After(after) {
			t.Fatalf("repaired started_at = %s, want the repair time in [%s, %s], not the dead server's %s",
				repaired.StartedAt, before.Format(time.RFC3339), after.Format(time.RFC3339), deadServerStartedAt)
		}
	})
}

// TestAdoptManagedDoltRuntimeHolder pins the record a repair writes for the
// live holder of the managed port: a different holder gets the repair time as
// started_at and no infra scope; the recorded server keeps both.
func TestAdoptManagedDoltRuntimeHolder(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), ".beads", "dolt")
	now := time.Date(2026, 10, 7, 8, 10, 33, 0, time.UTC)
	const (
		recordedPID = 4242
		holderPID   = 5151
		startedAt   = "2026-10-07T04:14:28Z"
		unit        = "gascity-infra-0123456789abcdef.scope"
	)
	recorded := doltRuntimeState{Running: false, PID: recordedPID, Port: 3311, StartedAt: startedAt, InfraScope: unit}

	for _, tc := range []struct {
		name  string
		state doltRuntimeState
		pid   int
		want  doltRuntimeState
	}{
		{
			name:  "different holder",
			state: recorded,
			pid:   holderPID,
			want:  doltRuntimeState{Running: true, PID: holderPID, Port: 3311, DataDir: dataDir, StartedAt: now.Format(time.RFC3339)},
		},
		{
			name:  "recorded server",
			state: recorded,
			pid:   recordedPID,
			want:  doltRuntimeState{Running: true, PID: recordedPID, Port: 3311, DataDir: dataDir, StartedAt: startedAt, InfraScope: unit},
		},
		{
			name:  "recorded server without started_at",
			state: doltRuntimeState{PID: recordedPID, Port: 3311},
			pid:   recordedPID,
			want:  doltRuntimeState{Running: true, PID: recordedPID, Port: 3311, DataDir: dataDir, StartedAt: now.Format(time.RFC3339)},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := adoptManagedDoltRuntimeHolder(tc.state, tc.pid, dataDir, now); got != tc.want {
				t.Fatalf("adoptManagedDoltRuntimeHolder = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestRecoverManagedDoltHealthyPortRepairKeepsTheHoldersInfraScope: the
// healthy-port repair rebuilds the provider state for the live port holder
// from the requested port alone. The infra scope the provider state recorded
// for that same PID survives it; one recorded for another PID does not.
func TestRecoverManagedDoltHealthyPortRepairKeepsTheHoldersInfraScope(t *testing.T) {
	cityPath := t.TempDir()
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		t.Fatalf("resolveManagedDoltRuntimeLayout: %v", err)
	}
	port := reserveRandomTCPPort(t)
	listener := startTCPListenerProcessInDir(t, port, layout.DataDir)
	const unit = "gascity-infra-0123456789abcdef.scope"

	for _, tc := range []struct {
		name        string
		recordedPID int
		wantScope   string
	}{
		{name: "recorded for the port holder", recordedPID: listener.Process.Pid, wantScope: unit},
		{name: "recorded for a stale pid", recordedPID: 999999, wantScope: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
				Running:    true,
				PID:        tc.recordedPID,
				Port:       port,
				DataDir:    layout.DataDir,
				StartedAt:  time.Now().UTC().Format(time.RFC3339),
				InfraScope: unit,
			}); err != nil {
				t.Fatalf("write provider state: %v", err)
			}
			if err := recoverManagedDoltRepairRuntimeStateForHealthyPort(cityPath, strconv.Itoa(port)); err != nil {
				t.Fatalf("recoverManagedDoltRepairRuntimeStateForHealthyPort: %v", err)
			}
			state, err := readDoltRuntimeStateFile(layout.StateFile)
			if err != nil {
				t.Fatalf("read provider state: %v", err)
			}
			if state.PID != listener.Process.Pid || state.InfraScope != tc.wantScope {
				t.Fatalf("provider state pid=%d infra_scope=%q, want pid=%d infra_scope=%q",
					state.PID, state.InfraScope, listener.Process.Pid, tc.wantScope)
			}
		})
	}
}
