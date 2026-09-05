package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/platform/localsocket"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionpkg "github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/testutil"
)

func TestControllerLoopCancel(t *testing.T) {
	setScopedBeadsProviderForTest(t, "", "file")
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()

	var reconcileCount atomic.Int32
	buildFn := func(_ *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		cancel()
		return DesiredStateResult{}
	}

	var stdout, stderr lockedBuffer

	controllerLoop(ctx, time.Hour, 0, cfg, "test", "", nil, buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)

	if got := reconcileCount.Load(); got != 1 {
		t.Errorf("reconcile count = %d, want 1", got)
	}
	if strings.Contains(stderr.String(), "reconciler tick panicked") {
		t.Fatalf("controller loop recovered a reconciliation panic:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), "native_store_unavailable") {
		t.Fatalf("controller loop selected the native store:\n%s", stderr.String())
	}
}

func TestControllerLoopTick(t *testing.T) {
	setScopedBeadsProviderForTest(t, "", "file")
	sp := runtime.NewFake()
	cfg := &config.City{Workspace: config.Workspace{Name: "test"}}
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	defer cancel()

	var reconcileCount atomic.Int32
	buildFn := func(_ *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		if reconcileCount.Add(1) == 2 {
			cancel()
		}
		return DesiredStateResult{}
	}

	var stdout, stderr lockedBuffer

	controllerLoop(ctx, time.Millisecond, 0, cfg, "test", "", nil, buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)

	if got := reconcileCount.Load(); got != 2 {
		t.Errorf("reconcile count = %d, want 2", got)
	}
	if !strings.Contains(stdout.String(), "City started.") {
		t.Fatalf("controller loop did not reach the patrol loop:\nstdout:\n%s\nstderr:\n%s", stdout.String(), stderr.String())
	}
	if strings.Contains(stderr.String(), "reconciler tick panicked") {
		t.Fatalf("controller loop recovered a reconciliation panic:\n%s", stderr.String())
	}
	if strings.Contains(stderr.String(), "native_store_unavailable") {
		t.Fatalf("controller loop selected the native store:\n%s", stderr.String())
	}
}

func TestRunningSessionSetRejectsPartialListResults(t *testing.T) {
	sp := &partialListPoolProvider{
		Fake:    runtime.NewFake(),
		listErr: &runtime.PartialListError{Err: runtime.ErrSessionNotFound},
	}
	_ = sp.Start(context.Background(), "alpha", runtime.Config{})

	got, ok := runningSessionSet(sp, []string{"alpha", "beta"})
	if ok {
		t.Fatal("runningSessionSet should reject partial list results")
	}
	if got != nil {
		t.Fatalf("runningSessionSet = %v, want nil result on partial list", got)
	}
}

func TestGracefulStopAllFallsBackWhenPartialListOmitsExplicitTarget(t *testing.T) {
	sp := &partialListPoolProvider{
		Fake:      runtime.NewFake(),
		listErr:   &runtime.PartialListError{Err: runtime.ErrSessionNotFound},
		listNames: []string{},
	}
	_ = sp.Start(context.Background(), "alpha", runtime.Config{})

	var stdout, stderr lockedBuffer
	gracefulStopAll([]string{"alpha"}, sp, 20*time.Millisecond, events.Discard, nil, beads.SessionStore{}, &stdout, &stderr)
	if sp.IsRunning("alpha") {
		t.Fatal("gracefulStopAll should stop explicit targets even when partial listing omits them")
	}
}

func TestControllerLockExclusion(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-lock-")
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	// First lock should succeed.
	lock1, err := acquireControllerLock(dir)
	if err != nil {
		t.Fatalf("first lock: %v", err)
	}
	defer lock1.Close() //nolint:errcheck // test cleanup

	// Second lock should fail.
	_, err = acquireControllerLock(dir)
	if err == nil {
		t.Fatal("expected error for second lock, got nil")
	}
}

func TestControllerShutdown(t *testing.T) {
	sp := runtime.NewFake()
	// Pre-start an agent to verify shutdown stops it.
	name := "mayor"
	_ = sp.Start(context.Background(), name, runtime.Config{Command: "echo hello"})
	tp := TemplateParams{
		SessionName:  name,
		TemplateName: name,
		Command:      "echo hello",
	}

	buildFn := func(_ *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		return DesiredStateResult{State: map[string]TemplateParams{name: tp}}
	}

	dir := shortSocketTempDir(t, "gc-shutdown-")
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Beads:     config.BeadsConfig{Provider: "file"},
		Agents:    []config.Agent{{Name: "mayor", StartCommand: "echo hello"}},
		Daemon:    config.DaemonConfig{ShutdownTimeout: "0s"},
	}

	// Write a city.toml so the controller uses the temp dir for bead store
	// operations rather than falling back to cwd (which may contain a slow
	// Dolt-backed .beads/ database).
	tomlPath := writeCityTOML(t, dir, "test", "mayor")

	var stdout, stderr lockedBuffer

	// Run controller in a goroutine; it will block until canceled.
	// Use a close-able channel so cleanup can detect whether the
	// controller exited without double-draining.
	done := make(chan struct{})
	var exitCode int
	go func() {
		exitCode = runController(dir, nil, tomlPath, cfg, "", buildFn, nil, sp, nil, nil, nil, nil, 0, events.Discard, nil, &stdout, &stderr)
		close(done)
	}()

	// Ensure cleanup: if the test fails, send stop so the goroutine exits.
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		awaitClose(t, done, "controller to exit after stop")
	})

	// Poll for controller socket to become available instead of fixed sleep.
	waitForController(t, dir)

	if !tryStopController(dir, &bytes.Buffer{}) {
		t.Fatal("tryStopController returned false, expected true")
	}

	awaitClose(t, done, "runController exit after stop")
	if exitCode != 0 {
		t.Errorf("runController exit code = %d, want 0; stderr: %s", exitCode, stderr.String())
	}

	// Agent should have been stopped during shutdown.
	if sp.IsRunning("mayor") {
		t.Error("agent should be stopped after controller shutdown")
	}
}

func TestControllerSocketFallbackUsesShortPathForLongCityPath(t *testing.T) {
	base := shortSocketTempDir(t, "gc-controller-long-")
	cityPath := base
	for len(filepath.Join(normalizePathForCompare(cityPath), ".gc", "controller.sock")) <= localsocket.PathLimit {
		cityPath = filepath.Join(cityPath, "segment-1234567890")
	}
	if err := os.MkdirAll(filepath.Join(cityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}

	legacy := filepath.Join(cityPath, ".gc", "controller.sock")
	fallback := controllerSocketPath(cityPath)
	if fallback == legacy {
		t.Fatalf("controllerSocketPath(%q) = %q, want fallback path", cityPath, fallback)
	}
	if !strings.HasPrefix(fallback, localsocket.FallbackDir("gascity-controller")+string(filepath.Separator)) {
		t.Fatalf("controllerSocketPath(%q) = %q, want /tmp/gascity-controller fallback", cityPath, fallback)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	convergenceReqCh := make(chan convergenceRequest, 1)
	pokeCh := make(chan struct{}, 1)
	controlDispatcherCh := make(chan struct{}, 1)
	configDirty := &atomic.Bool{}
	lis, err := startControllerSocket(cityPath, controllerHostingStandalone, cancel, nil, configDirty, nil, convergenceReqCh, newLegacyWake(pokeCh, controlDispatcherCh))
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	defer lis.Close()         //nolint:errcheck
	defer os.Remove(fallback) //nolint:errcheck

	if _, err := os.Stat(fallback); err != nil {
		t.Fatalf("stat fallback socket %s: %v", fallback, err)
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatalf("legacy socket %s should not exist, stat err = %v", legacy, err)
	}
	if pid := controllerAlive(cityPath); pid == 0 {
		t.Fatal("controllerAlive = 0, want live controller via fallback socket")
	}
	legacyPing, err := sendControllerCommand(cityPath, "ping")
	if err != nil {
		t.Fatalf("sendControllerCommand(ping): %v", err)
	}
	if got, want := string(legacyPing), strconv.Itoa(os.Getpid()); got != want {
		t.Fatalf("legacy ping response = %q, want numeric PID %q", got, want)
	}
	// The published mode crosses the real socket (V2-18): a legacy wake is
	// read as a latched legacy.
	if mode, known, err := queryControllerReconcilerMode(cityPath, time.Second); !known || mode != reconcilerLegacy || err != nil {
		t.Fatalf("queryControllerReconcilerMode = %v, %v, %v; want legacy, known", mode, known, err)
	}
	identity := probeControllerIdentity(cityPath)
	if identity.PID != os.Getpid() || identity.HostingMode != controllerHostingStandalone {
		t.Fatalf("probeControllerIdentity = %+v, want PID %d hosted standalone", identity, os.Getpid())
	}
	resp, err := sendControllerCommand(cityPath, "reload")
	if err != nil {
		t.Fatalf("sendControllerCommand(reload): %v", err)
	}
	if strings.TrimSpace(string(resp)) != "ok" {
		t.Fatalf("reload response = %q, want ok", resp)
	}
	if !configDirty.Load() {
		t.Fatal("configDirty = false, want reload to mark dirty")
	}
	select {
	case <-pokeCh:
	default:
		t.Fatal("reload did not enqueue poke")
	}
	if !tryStopController(cityPath, &bytes.Buffer{}) {
		t.Fatal("tryStopController returned false, want true via fallback socket")
	}
	awaitClose(t, ctx.Done(), "stop invoking cancel via fallback socket")
}

func TestHandleControllerConnIdentifiesSupervisorHosting(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck
	cityPath := t.TempDir()

	done := make(chan struct{})
	go func() {
		handleControllerConn(server, cityPath, controllerHostingSupervisor, func() {}, nil, nil, nil, nil, nil)
		close(done)
	}()

	if _, err := client.Write([]byte("identify\n")); err != nil {
		t.Fatalf("write command: %v", err)
	}
	var got controllerIdentityReply
	if err := json.NewDecoder(client).Decode(&got); err != nil {
		t.Fatalf("decode identity: %v", err)
	}
	if got.PID != os.Getpid() || got.HostingMode != controllerHostingSupervisor {
		t.Fatalf("identity = %+v, want PID %d hosted by supervisor", got, os.Getpid())
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "handleControllerConn to exit")
}

func TestControllerSocketPathUsesShortCanonicalPathForLongAlias(t *testing.T) {
	base := shortSocketTempDir(t, "gc-controller-alias-")
	realCityPath := filepath.Join(base, "city")
	if err := os.MkdirAll(filepath.Join(realCityPath, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}

	aliasName := "alias"
	for len(filepath.Join(base, aliasName, ".gc", "controller.sock")) <= localsocket.PathLimit {
		aliasName += "-segment"
	}
	aliasCityPath := filepath.Join(base, aliasName)
	if err := os.Symlink(realCityPath, aliasCityPath); err != nil {
		t.Fatal(err)
	}

	canonicalSocketPath := filepath.Join(normalizePathForCompare(aliasCityPath), ".gc", "controller.sock")
	if len(canonicalSocketPath) > localsocket.PathLimit {
		t.Fatalf("canonical test socket path length = %d, want <= %d: %s", len(canonicalSocketPath), localsocket.PathLimit, canonicalSocketPath)
	}
	aliasSocketPath := filepath.Join(aliasCityPath, ".gc", "controller.sock")
	if len(aliasSocketPath) <= localsocket.PathLimit {
		t.Fatalf("alias test socket path length = %d, want > %d: %s", len(aliasSocketPath), localsocket.PathLimit, aliasSocketPath)
	}

	if got := controllerSocketPath(aliasCityPath); got != canonicalSocketPath {
		t.Fatalf("controllerSocketPath(%q) = %q, want short canonical path %q", aliasCityPath, got, canonicalSocketPath)
	}
}

func TestSendControllerCommandWithReadTimeout(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-controller-command-")
	sockPath := controllerSocketPath(dir)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		t.Fatal(err)
	}

	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := lis.Accept()
		if err != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		buf := make([]byte, 16)
		n, err := conn.Read(buf)
		if err != nil {
			t.Errorf("read command: %v", err)
			return
		}
		if got := strings.TrimSpace(string(buf[:n])); got != "ping" {
			t.Errorf("command = %q, want ping", got)
			return
		}
		if _, err := conn.Write([]byte("123\n")); err != nil {
			t.Errorf("write response: %v", err)
		}
	}()

	resp, err := sendControllerCommandWithReadTimeout(dir, "ping", time.Second)
	if err != nil {
		t.Fatalf("sendControllerCommandWithReadTimeout: %v", err)
	}
	if got := strings.TrimSpace(string(resp)); got != "123" {
		t.Fatalf("response = %q, want 123", got)
	}
	<-done
}

func TestSendControllerCommandWithTimeoutsTimesOutOnRead(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-controller-command-timeout-")
	sockPath := controllerSocketPath(dir)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o755); err != nil {
		t.Fatal(err)
	}

	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() {
		lis.Close()         //nolint:errcheck
		os.Remove(sockPath) //nolint:errcheck
	})

	done := make(chan struct{})
	go func() {
		defer close(done)
		conn, err := lis.Accept()
		if err != nil {
			return
		}
		defer conn.Close() //nolint:errcheck

		buf := make([]byte, 16)
		if _, err := conn.Read(buf); err != nil {
			t.Errorf("read command: %v", err)
			return
		}
		// Input the test feeds a fake server to define the scenario, not a hang detector (ga-57b2dk exclusion).
		<-time.After(200 * time.Millisecond)
	}()

	start := time.Now()
	_, err = sendControllerCommandWithTimeouts(dir, "ping", time.Second, time.Second, 25*time.Millisecond)
	if err == nil {
		t.Fatal("expected read timeout")
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("timeout took %s, want short read deadline", elapsed)
	}
	<-done
}

// writeCityTOML is a test helper that writes a city.toml with the given agents.
// testConfigDebounce is the short config-watch coalesce window tests inject
// so a config write is noticed promptly.
const testConfigDebounce = 5 * time.Millisecond

func writeCityTOML(t *testing.T, dir string, cityName string, agentNames ...string) string {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, dir)
	tomlPath := filepath.Join(dir, "city.toml")
	var buf bytes.Buffer
	buf.WriteString("[workspace]\nname = " + `"` + cityName + `"` + "\n\n")
	buf.WriteString("[beads]\nprovider = \"file\"\n\n")
	for _, name := range agentNames {
		buf.WriteString("[[agent]]\nname = " + `"` + name + `"` + "\n")
		buf.WriteString("start_command = \"echo hello\"\n\n")
	}
	if err := os.WriteFile(tomlPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return tomlPath
}

func writeControllerNamedSessionCityTOML(t *testing.T, dir, cityName, mode, idleTimeout string) string {
	t.Helper()
	clearInheritedBeadsEnv(t)
	requireNoLeakedDoltAfterForPaths(t, dir)
	tomlPath := filepath.Join(dir, "city.toml")
	var buf bytes.Buffer
	buf.WriteString("[workspace]\nname = " + `"` + cityName + `"` + "\n\n")
	buf.WriteString("[beads]\nprovider = \"file\"\n\n")
	buf.WriteString("[daemon]\nshutdown_timeout = \"100ms\"\n\n")
	buf.WriteString("[[agent]]\nname = \"mayor\"\nstart_command = \"echo hello\"\n")
	if idleTimeout != "" {
		buf.WriteString("idle_timeout = " + `"` + idleTimeout + `"` + "\n")
	}
	buf.WriteString("\n[[named_session]]\ntemplate = \"mayor\"\nmode = " + `"` + mode + `"` + "\n")
	if err := os.WriteFile(tomlPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return tomlPath
}

func TestControllerReloadsConfig(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-")
	tomlPath := writeCityTOML(t, dir, "test", "mayor")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()

	// buildFn creates TemplateParams from the config it receives.
	var lastAgentNames atomic.Value
	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		var names []string
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			if a.Implicit {
				continue
			}
			names = append(names, a.Name)
			ds[a.Name] = TemplateParams{
				SessionName:  a.Name,
				TemplateName: a.Name,
				Command:      "echo hello",
			}
		}
		lastAgentNames.Store(names)
		return DesiredStateResult{State: ds}
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr lockedBuffer

	loopDone := make(chan struct{})
	go func() {
		controllerLoop(ctx, 20*time.Millisecond, testConfigDebounce, cfg, "test", tomlPath, nil,
			buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)
		close(loopDone)
	}()

	// Ensure cleanup: cancel and wait for the goroutine to exit.
	t.Cleanup(func() {
		cancel()
		awaitClose(t, loopDone, "controller reload loop to exit after cancel")
	})

	// Wait for initial reconcile.
	for reconcileCount.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}

	// Overwrite city.toml with a new agent.
	writeCityTOML(t, dir, "test", "mayor", "worker")

	// Wait for the reload to appear in stdout. The fsnotify watcher fires on
	// the directory write, debounce (5ms) sets dirty, and the next tick reloads
	// config and writes "Config reloaded" to stdout. Polling stdout directly
	// avoids depending on reconcile count which varies with tick timing.
	deadline := time.After(hangBudget)
	for !strings.Contains(stdout.String(), "Config reloaded") {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for config reload; reconciles=%d stdout=%q stderr=%q",
				reconcileCount.Load(), stdout.String(), stderr.String())
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	deadline = time.After(hangBudget)
	for {
		names, _ := lastAgentNames.Load().([]string)
		if containsAgentNames(names, "mayor", "worker") {
			break
		}
		select {
		case <-deadline:
			t.Errorf("expected mayor and worker, got %v", names)
			return
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestControllerReloadsConfigImmediatelyOnWatchEvent(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-poke-")
	tomlPath := writeCityTOML(t, dir, "test", "mayor")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()

	var lastAgentNames atomic.Value
	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		var names []string
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			if a.Implicit {
				continue
			}
			names = append(names, a.Name)
			ds[a.Name] = TemplateParams{
				SessionName:  a.Name,
				TemplateName: a.Name,
				Command:      "echo hello",
			}
		}
		lastAgentNames.Store(names)
		return DesiredStateResult{State: ds}
	}

	ctx, cancel := context.WithCancel(context.Background())
	var stdout, stderr lockedBuffer

	loopDone := make(chan struct{})
	go func() {
		controllerLoop(ctx, 30*time.Second, testConfigDebounce, cfg, "test", tomlPath, nil,
			buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)
		close(loopDone)
	}()

	t.Cleanup(func() {
		cancel()
		awaitClose(t, loopDone, "controller reload loop to exit after cancel")
	})

	for reconcileCount.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}

	writeCityTOML(t, dir, "test", "mayor", "worker")

	deadline := time.After(hangBudget)
	for !strings.Contains(stdout.String(), "Config reloaded") {
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for immediate config reload; reconciles=%d stdout=%q stderr=%q",
				reconcileCount.Load(), stdout.String(), stderr.String())
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	deadline = time.After(hangBudget)
	for {
		names, _ := lastAgentNames.Load().([]string)
		if containsAgentNames(names, "mayor", "worker") {
			break
		}
		select {
		case <-deadline:
			t.Errorf("expected mayor and worker, got %v", names)
			return
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func TestBuildIdleTracker_SkipsAlwaysNamedSessionIdleTimeout(t *testing.T) {
	dir := t.TempDir()
	tomlPath := writeControllerNamedSessionCityTOML(t, dir, "test", "always", "5s")

	cfg, _, err := config.LoadWithIncludes(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()
	startFakeSession(t, sp, "mayor")
	now := time.Now()
	sp.SetActivity("mayor", now.Add(-10*time.Minute))

	tracker, ok := buildIdleTracker(cfg, "test", dir, sp).(*memoryIdleTracker)
	if !ok {
		t.Fatalf("buildIdleTracker(cfg) = %T, want *memoryIdleTracker with named fallback exemption", tracker)
	}
	if _, ok := tracker.templateTimeouts["mayor"]; !ok {
		t.Fatalf("templateTimeouts = %v, want mayor fallback registered", tracker.templateTimeouts)
	}
	if !tracker.templateFallbackExemptions["mayor"] {
		t.Fatalf("templateFallbackExemptions = %v, want mayor exempt", tracker.templateFallbackExemptions)
	}
	if tracker.checkIdle("mayor", "mayor", "", "", sp, now) {
		t.Fatalf("always-named session inherited template idle timeout")
	}
}

// TestControllerReloadsConventionDiscoveredAgentOnWatchEvent exercises
// tryReloadConfig directly — a fast, deterministic unit test for the
// reload logic. It does NOT cover the watcher/debounce wiring between
// fsnotify and tryReloadConfig; see
// TestControllerLoop_WatcherDrivesConventionAgentReload for that.
func TestControllerReloadsConventionDiscoveredAgentOnWatchEvent(t *testing.T) {
	configureTestDoltIdentityEnv(t)

	dir := shortSocketTempDir(t, "gc-reload-agents-")
	tomlPath := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("[pack]\nname = \"test\"\nschema = 1\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "agents"), 0o755); err != nil {
		t.Fatalf("MkdirAll(agents): %v", err)
	}

	cfg, prov, err := config.LoadWithIncludes(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("LoadWithIncludes: %v", err)
	}
	initialRev := config.Revision(osFS{}, prov, cfg, dir)

	agentDir := filepath.Join(dir, "agents", "noreen")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(agentDir): %v", err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "prompt.template.md"), []byte("You are noreen.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(prompt.template.md): %v", err)
	}

	result, err := tryReloadConfig(tomlPath, "test", dir)
	if err != nil {
		t.Fatalf("tryReloadConfig() error = %v", err)
	}
	if result.Revision == initialRev {
		t.Fatalf("revision did not change after convention-discovered agent was added: %s", result.Revision)
	}

	found := false
	for _, a := range result.Cfg.Agents {
		if !a.Implicit && a.Name == "noreen" {
			found = true
			break
		}
	}
	if !found {
		var names []string
		for _, a := range result.Cfg.Agents {
			if !a.Implicit {
				names = append(names, a.Name)
			}
		}
		t.Fatalf("reloaded agents = %v, want noreen among them", names)
	}
}

// TestWatchConfigDirs_DetectsFileChangeAndSetsDirty covers the
// fsnotify → debounce → dirty flag wiring. This is the integration
// complement to the reload-logic unit test above: if this test breaks
// but the unit test passes, the watcher glue has regressed
// independently. Focuses on the primitive (watchConfigTargets) rather
// than a full controllerLoop to keep the test fast and free of
// bead-store dependencies.
func TestWatchConfigDirs_DetectsFileChangeAndSetsDirty(t *testing.T) {
	dir := t.TempDir()
	tomlPath := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: dir, DiscoverConventions: true}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	// Rewrite city.toml — fsnotify watches the dir, so the write fires
	// a WRITE or CREATE event that flips dirty after the debounce.
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test-v2\"\n"), 0o644); err != nil {
		t.Fatalf("rewrite city.toml: %v", err)
	}

	awaitClose(t, pokeCh, "watcher poke after city.toml rewrite")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after file change; stderr=%q", stderr.String())
	}

	// New directory under a watched dir should be picked up and added to
	// the watch list — verifies the subtree auto-add path (critical for
	// convention-discovered agent dirs created after startup).
	dirty.Store(false)
	// Drain any pending poke so we can observe the next one.
	select {
	case <-pokeCh:
	default:
	}

	agentsDir := filepath.Join(dir, "agents")
	if err := os.MkdirAll(agentsDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(agents): %v", err)
	}
	// First poke is from the mkdir CREATE event on the watched city dir.
	awaitClose(t, pokeCh, "poke after agents/ mkdir")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after agents/ mkdir; stderr=%q", stderr.String())
	}

	// Now prove the subtree-add path actually registered agents/: create
	// a file INSIDE agents/ and verify the watcher fires again. Without
	// the watcher.Add(event.Name) in watchConfigTargets's event loop, this
	// write would silently miss and a real-world regression (conv-agent
	// file showing up after startup) would be invisible.
	dirty.Store(false)
	select {
	case <-pokeCh:
	default:
	}

	agentFile := filepath.Join(agentsDir, "noreen.template.md")
	if err := os.WriteFile(agentFile, []byte("You are noreen.\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(agentFile): %v", err)
	}
	awaitClose(t, pokeCh, "poke after write inside agents/ (subtree watch)")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after write inside agents/; subtree watch did not register; stderr=%q", stderr.String())
	}
}

func TestWatchConfigDirs_FileSeedStillWatchesFile(t *testing.T) {
	dir := t.TempDir()
	tomlPath := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: tomlPath}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test-v2\"\n"), 0o644); err != nil {
		t.Fatalf("rewrite city.toml: %v", err)
	}

	awaitClose(t, pokeCh, "watcher poke after direct file seed changed")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after direct file seed changed; stderr=%q", stderr.String())
	}
}

func TestWatchConfigDirs_CityRootDoesNotWatchUnrelatedNestedSubdir(t *testing.T) {
	dir := t.TempDir()
	nestedDir := filepath.Join(dir, "rigs", "checkout")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatalf("MkdirAll nested unrelated dir: %v", err)
	}
	nestedFile := filepath.Join(nestedDir, "generated.txt")
	if err := os.WriteFile(nestedFile, []byte("first\n"), 0o644); err != nil {
		t.Fatalf("seed nested file: %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: dir, DiscoverConventions: true}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	select {
	case <-pokeCh:
	default:
	}
	dirty.Store(false)

	if err := os.WriteFile(nestedFile, []byte("second\n"), 0o644); err != nil {
		t.Fatalf("rewrite nested unrelated file: %v", err)
	}

	// Negative-assertion window: asserts no watcher poke arrives (ga-57b2dk exclusion).
	select {
	case <-pokeCh:
		t.Fatalf("unexpected watcher poke after unrelated nested city-root file changed; stderr=%q", stderr.String())
	case <-time.After(250 * time.Millisecond):
	}
	if dirty.Load() {
		t.Fatalf("dirty flag set after unrelated nested city-root file changed; stderr=%q", stderr.String())
	}
}

func TestWatchConfigDirs_CityRootIgnoresRuntimeTraceWrites(t *testing.T) {
	dir := t.TempDir()
	traceDir := citylayout.RuntimeDataDir(dir)
	if err := os.MkdirAll(traceDir, 0o755); err != nil {
		t.Fatalf("MkdirAll runtime dir: %v", err)
	}
	traceFile := filepath.Join(traceDir, "control-dispatcher-trace.log")
	if err := os.WriteFile(traceFile, []byte("first\n"), 0o644); err != nil {
		t.Fatalf("seed runtime trace: %v", err)
	}
	legacyTraceFile := filepath.Join(dir, "control-dispatcher-trace.log")

	if !shouldIgnoreConfigWatchEvent(traceFile) {
		t.Fatalf("shouldIgnoreConfigWatchEvent(%q) = false, want true", traceFile)
	}
	if shouldIgnoreConfigWatchEvent(legacyTraceFile) {
		t.Fatalf("shouldIgnoreConfigWatchEvent(%q) = true, want false", legacyTraceFile)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: dir, DiscoverConventions: true}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	select {
	case <-pokeCh:
	default:
	}
	dirty.Store(false)

	for i, body := range []string{"second\n", "third\n", "fourth\n"} {
		if err := os.WriteFile(traceFile, []byte(body), 0o644); err != nil {
			t.Fatalf("rewrite runtime trace #%d: %v", i+1, err)
		}
		// Negative-assertion window, loop body: asserts no watcher poke arrives (ga-57b2dk exclusion).
		select {
		case <-pokeCh:
			t.Fatalf("unexpected watcher poke after runtime trace write #%d; stderr=%q", i+1, stderr.String())
		case <-time.After(250 * time.Millisecond):
		}
		if dirty.Load() {
			t.Fatalf("dirty flag set after runtime trace write #%d; stderr=%q", i+1, stderr.String())
		}
	}

	dirty.Store(false)
	if err := os.WriteFile(legacyTraceFile, []byte("legacy\n"), 0o644); err != nil {
		t.Fatalf("write legacy city-root trace: %v", err)
	}

	awaitClose(t, pokeCh, "watcher poke after legacy city-root trace write")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after legacy city-root trace write; stderr=%q", stderr.String())
	}
}

func TestWatchConfigDirs_SymlinkSeedDirWatchesNestedPreExistingDir(t *testing.T) {
	dir := t.TempDir()
	targetDir := filepath.Join(dir, "agents-target")
	nestedAgentDir := filepath.Join(targetDir, "sample-agent")
	if err := os.MkdirAll(nestedAgentDir, 0o755); err != nil {
		t.Fatalf("MkdirAll nested symlink target dir: %v", err)
	}
	linkDir := filepath.Join(dir, "agents")
	if err := os.Symlink(targetDir, linkDir); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}

	promptPath := filepath.Join(nestedAgentDir, "prompt.template.md")
	if err := os.WriteFile(promptPath, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("seed nested symlink target file: %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: linkDir, Recursive: true}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	if err := os.WriteFile(promptPath, []byte("edited\n"), 0o644); err != nil {
		t.Fatalf("rewrite symlink target file: %v", err)
	}

	awaitClose(t, pokeCh, "watcher poke after nested symlink seed dir changed")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after nested symlink seed dir changed; stderr=%q", stderr.String())
	}
}

func TestWatchConfigDirs_RecreatedRecursiveSubdirStillWatched(t *testing.T) {
	dir := t.TempDir()
	agentsDir := filepath.Join(dir, "agents")
	agentDir := filepath.Join(agentsDir, "sample-agent")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatalf("MkdirAll agent dir: %v", err)
	}
	promptPath := filepath.Join(agentDir, "prompt.template.md")
	if err := os.WriteFile(promptPath, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("seed prompt: %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: agentsDir, Recursive: true}}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	if err := os.RemoveAll(agentDir); err != nil {
		t.Fatalf("RemoveAll agent dir: %v", err)
	}
	awaitClose(t, pokeCh, "watcher poke after recursive subdir removal")

	dirty.Store(false)
	select {
	case <-pokeCh:
	default:
	}
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatalf("recreate agent dir: %v", err)
	}
	if err := os.WriteFile(promptPath, []byte("recreated\n"), 0o644); err != nil {
		t.Fatalf("seed recreated prompt: %v", err)
	}
	awaitClose(t, pokeCh, "watcher poke after recursive subdir recreation")

	dirty.Store(false)
	select {
	case <-pokeCh:
	default:
	}
	if err := os.WriteFile(promptPath, []byte("edited\n"), 0o644); err != nil {
		t.Fatalf("edit recreated prompt: %v", err)
	}
	awaitClose(t, pokeCh, "watcher poke after edit in recreated recursive subdir")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after edit in recreated recursive subdir; stderr=%q", stderr.String())
	}
}

// Regression for gastownhall/gascity#780:
// fsnotify watches are non-recursive — watcher.Add(dir) covers only the
// immediate directory. Pack v2's convention layout pushes agent prompts,
// commands, and formulas into subdirectories that exist at startup. Edits
// to those nested files used to fire no event, silently breaking hot
// reload. This test proves nested edits to pre-existing subtrees now fire.
func TestWatchConfigDirs_Regression780_DetectsEditInPreExistingNestedSubdir(t *testing.T) {
	dir := t.TempDir()
	// Pre-existing nested layout (mirrors pack v2 convention discovery):
	// agents/<name>/prompt.template.md and agents/<name>/overlay/settings.json.
	agentsDir := filepath.Join(dir, "agents")
	nestedAgentDir := filepath.Join(agentsDir, "sample-agent")
	if err := os.MkdirAll(filepath.Join(nestedAgentDir, "overlay"), 0o755); err != nil {
		t.Fatalf("MkdirAll nested: %v", err)
	}
	promptPath := filepath.Join(nestedAgentDir, "prompt.template.md")
	if err := os.WriteFile(promptPath, []byte("original prompt\n"), 0o644); err != nil {
		t.Fatalf("seed prompt: %v", err)
	}
	overlayPath := filepath.Join(nestedAgentDir, "overlay", "settings.json")
	if err := os.WriteFile(overlayPath, []byte(`{"a":1}`), 0o644); err != nil {
		t.Fatalf("seed overlay: %v", err)
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{
		{Path: dir, DiscoverConventions: true},
		{Path: agentsDir, Recursive: true},
	}, testConfigDebounce, &dirty, newLegacyWake(pokeCh, nil), &stderr)
	defer cleanup()

	// Drain any startup poke.
	select {
	case <-pokeCh:
	default:
	}
	dirty.Store(false)

	// Edit a two-levels-deep file. Without recursive watching, no event fires.
	if err := os.WriteFile(promptPath, []byte("edited prompt\n"), 0o644); err != nil {
		t.Fatalf("edit prompt: %v", err)
	}
	awaitClose(t, pokeCh, "poke after edit to pre-existing nested subdir")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after edit to nested file %s; stderr=%q", promptPath, stderr.String())
	}

	// And a three-levels-deep edit, for overlay/ subtrees.
	dirty.Store(false)
	select {
	case <-pokeCh:
	default:
	}
	if err := os.WriteFile(overlayPath, []byte(`{"a":2}`), 0o644); err != nil {
		t.Fatalf("edit overlay: %v", err)
	}
	awaitClose(t, pokeCh, "poke after edit to overlay subtree")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after edit to %s; stderr=%q", overlayPath, stderr.String())
	}
}

func TestControllerReloadsNamedSessionModeAndAppliesIdleTimeout(t *testing.T) {
	dir := t.TempDir()
	tomlPath := writeControllerNamedSessionCityTOML(t, dir, "test", "always", "")

	cfg, prov, err := config.LoadWithIncludes(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()
	if err := sp.Start(context.Background(), "mayor", runtime.Config{Command: "echo hello"}); err != nil {
		t.Fatalf("fake start mayor: %v", err)
	}
	sp.SetActivity("mayor", time.Now().Add(-10*time.Minute))
	var lastIdleTimeout atomic.Value

	store, err := openCityStoreAt(dir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%q): %v", dir, err)
	}

	makeTemplateParams := func(c *config.City, a config.Agent) TemplateParams {
		tp := TemplateParams{
			SessionName:  startupSessionName(c.Workspace.Name, a.QualifiedName(), c.Workspace.SessionTemplate),
			TemplateName: a.QualifiedName(),
			Command:      "echo hello",
		}
		if named := config.FindNamedSession(c, a.QualifiedName()); named != nil {
			tp.SessionName = config.NamedSessionRuntimeName(c.Workspace.Name, c.Workspace, a.QualifiedName())
			tp.Alias = a.QualifiedName()
			tp.ConfiguredNamedIdentity = a.QualifiedName()
			tp.ConfiguredNamedMode = named.ModeOrDefault()
		}
		return tp
	}

	seedTP := makeTemplateParams(cfg, cfg.Agents[0])
	seedCfg := templateParamsToConfig(seedTP)
	if _, err := store.Create(beads.Bead{
		Title:  "mayor",
		Type:   sessionBeadType,
		Labels: []string{sessionBeadLabel, "agent:mayor"},
		Metadata: map[string]string{
			"session_name":               seedTP.SessionName,
			"template":                   seedTP.TemplateName,
			"state":                      "active",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "mayor",
			namedSessionModeMetadata:     "always",
			"test_config_hash":           runtime.CoreFingerprint(seedCfg),
			"live_hash":                  runtime.LiveFingerprint(seedCfg),
			"generation":                 "1",
			"continuation_epoch":         "1",
			"instance_token":             "seed",
		},
	}); err != nil {
		t.Fatalf("seed canonical mayor bead: %v", err)
	}

	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		for _, agent := range c.Agents {
			if agent.Name == "mayor" {
				lastIdleTimeout.Store(agent.IdleTimeout)
				break
			}
		}
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			tp := makeTemplateParams(c, a)
			ds[tp.SessionName] = tp
		}
		return DesiredStateResult{State: ds}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr lockedBuffer

	done := make(chan struct{})
	go func() {
		controllerLoop(ctx, 20*time.Millisecond, testConfigDebounce, cfg, "test", tomlPath, config.WatchTargets(prov, cfg, dir),
			buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)
		close(done)
	}()
	var shutdownOnce sync.Once
	shutdown := func() {
		shutdownOnce.Do(func() {
			cancel()
			awaitClose(t, done, "controller to exit during cleanup")
			awaitCond(t, func() bool {
				_ = os.RemoveAll(dir)
				_, statErr := os.Stat(dir)
				return os.IsNotExist(statErr)
			}, "controller temp dir removal after shutdown")
		})
	}
	t.Cleanup(shutdown)

	waitForNamedMode := func(want string, timeout time.Duration) beads.Bead {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			loopStore, openErr := openCityStoreAt(dir)
			if openErr != nil {
				time.Sleep(10 * time.Millisecond)
				continue
			}
			all, listErr := loopStore.ListByLabel(sessionBeadLabel, 0, beads.IncludeClosed)
			if listErr == nil {
				for _, b := range all {
					if b.Status == "closed" {
						continue
					}
					if b.Metadata["session_name"] == "mayor" && b.Metadata[namedSessionModeMetadata] == want {
						return b
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		all, _ := store.ListByLabel(sessionBeadLabel, 0, beads.IncludeClosed)
		t.Fatalf("timed out waiting for configured_named_mode=%q; beads=%v stdout=%q stderr=%q", want, all, stdout.String(), stderr.String())
		return beads.Bead{}
	}

	waitForNamedMode("always", hangBudget)
	awaitCond(t, func() bool { return strings.Contains(stdout.String(), "City started.") },
		"controller reaching started state")

	writeControllerNamedSessionCityTOML(t, dir, "test", "on_demand", "5s")
	parsedCfg, _, err := config.LoadWithIncludes(osFS{}, tomlPath)
	if err != nil {
		t.Fatalf("reload parse: %v", err)
	}
	if got := parsedCfg.Agents[0].IdleTimeout; got != "5s" {
		t.Fatalf("parsed idle_timeout = %q, want %q", got, "5s")
	}
	if got := parsedCfg.Agents[0].IdleTimeoutDuration(); got != 5*time.Second {
		t.Fatalf("parsed idle_timeout duration = %v, want %v", got, 5*time.Second)
	}
	tracker, ok := buildIdleTracker(parsedCfg, "test", dir, sp).(*memoryIdleTracker)
	if !ok || tracker == nil {
		t.Fatal("buildIdleTracker(parsedCfg) = nil, want tracker")
	}
	if !tracker.checkIdle("mayor", "", "", "", sp, time.Now()) {
		t.Fatalf("fresh idle tracker did not consider mayor idle; activity=%v timeouts=%v", sp.Activity["mayor"], tracker.timeouts)
	}

	bead := waitForNamedMode("on_demand", hangBudget)
	if got := bead.Metadata["session_name"]; got != "mayor" {
		t.Fatalf("session_name after reload = %q, want mayor", got)
	}
	if got, _ := lastIdleTimeout.Load().(string); got != "5s" {
		t.Fatalf("controller buildFn idle_timeout = %q, want %q", got, "5s")
	}

	awaitCond(t, func() bool { return !sp.IsRunning("mayor") },
		"mayor session stopping after idle_timeout reload")
	if !strings.Contains(stdout.String(), "Config reloaded") {
		t.Fatalf("stdout missing config reload marker: %q", stdout.String())
	}
	shutdown()
}

func TestHandleControllerConnControlDispatcher(t *testing.T) {
	server, client := net.Pipe()
	defer client.Close() //nolint:errcheck

	convergenceReqCh := make(chan convergenceRequest, 1)
	pokeCh := make(chan struct{}, 1)
	controlDispatcherCh := make(chan struct{}, 1)
	cityPath := t.TempDir()

	done := make(chan struct{})
	go func() {
		handleControllerConn(server, cityPath, controllerHostingStandalone, func() {}, nil, nil, nil, convergenceReqCh, newLegacyWake(pokeCh, controlDispatcherCh))
		close(done)
	}()

	if _, err := client.Write([]byte("control-dispatcher\n")); err != nil {
		t.Fatalf("write command: %v", err)
	}
	buf := make([]byte, 16)
	n, err := client.Read(buf)
	if err != nil {
		t.Fatalf("read ack: %v", err)
	}
	if got := string(buf[:n]); got != "ok\n" {
		t.Fatalf("ack = %q, want %q", got, "ok\n")
	}

	select {
	case <-controlDispatcherCh:
	default:
		t.Fatal("control-dispatcher channel was not signaled")
	}

	select {
	case <-pokeCh:
		t.Fatal("generic poke channel should remain untouched")
	default:
	}

	client.Close() //nolint:errcheck
	awaitClose(t, done, "handleControllerConn to exit")
}

func TestHandleSessionCircuitResetSocketCmd(t *testing.T) {
	tests := []struct {
		name        string
		payload     string
		wantOutcome string
		wantError   string
	}{
		{
			name:        "invalid json",
			payload:     `{"identity":`,
			wantOutcome: "failed",
			wantError:   "invalid session circuit reset request",
		},
		{
			name:        "empty identity",
			payload:     `{"identity":"   "}`,
			wantOutcome: "failed",
			wantError:   "identity is required",
		},
		{
			name:        "missing session id",
			payload:     `{"identity":"rig-a/session-a"}`,
			wantOutcome: "failed",
			wantError:   "session_id is required",
		},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			defer client.Close() //nolint:errcheck

			done := make(chan struct{})
			go func() {
				handleSessionCircuitResetSocketCmd(server, t.TempDir(), tc.payload)
				close(done)
			}()

			reply := readSessionCircuitResetSocketReply(t, client)
			if reply.Outcome != tc.wantOutcome {
				t.Fatalf("reply.Outcome = %q, want %q", reply.Outcome, tc.wantOutcome)
			}
			if tc.wantError != "" && !strings.Contains(reply.Error, tc.wantError) {
				t.Fatalf("reply.Error = %q, want containing %q", reply.Error, tc.wantError)
			}
			<-done
		})
	}
}

func TestResetSessionCircuitBreakerStateResetsMemoryBeforeClearingMetadata(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	for i := 0; i < 6; i++ {
		cb.RecordRestart(identity, t0.Add(time.Duration(i)*time.Minute))
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("precondition: breaker should be open")
	}

	store := &metadataCallbackStore{
		Store: beads.NewMemStore(),
		beforeBatch: func() {
			if cb.IsOpen(identity, t0.Add(6*time.Minute)) {
				t.Error("breaker was still open while persisted metadata was being cleared")
			}
		},
	}
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata:   identity,
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-01T12:00:00Z"]`,
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	if err := resetSessionCircuitBreakerState(store, session.ID, identity, cb); err != nil {
		t.Fatalf("resetSessionCircuitBreakerState: %v", err)
	}
	if cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("breaker should be closed after reset")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	assertSessionCircuitStateMetadataCleared(t, updated.Metadata)
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "2" {
		t.Fatalf("%s = %q, want 2", sessionCircuitResetGenerationMetadata, got)
	}
}

func TestResetSessionCircuitBreakerStateClearsRacingOpenPersist(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	for i := 0; i < 6; i++ {
		cb.RecordRestart(identity, t0.Add(time.Duration(i)*time.Minute))
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("precondition: breaker should be open")
	}

	store := &blockingOpenMetadataBatchStore{
		Store:   beads.NewMemStore(),
		entered: make(chan struct{}),
		release: make(chan struct{}),
		cleared: make(chan struct{}),
	}
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata: identity,
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	persistErr := make(chan error, 1)
	go func() {
		persistErr <- persistSessionCircuitBreakerMetadata(sessionFrontDoor(store), session.ID, cb, identity, t0.Add(6*time.Minute))
	}()

	awaitClose(t, store.entered, "persist reaching blocked OPEN metadata write")

	resetErr := make(chan error, 1)
	go func() {
		resetErr <- resetSessionCircuitBreakerState(store, session.ID, identity, cb)
	}()

	// Bounded best-effort probe with no assertion on either branch (ga-57b2dk exclusion).
	select {
	case <-store.cleared:
	case <-time.After(50 * time.Millisecond):
	}

	close(store.release)
	if err := <-persistErr; err != nil {
		t.Fatalf("persistSessionCircuitBreakerMetadata: %v", err)
	}
	if err := <-resetErr; err != nil {
		t.Fatalf("resetSessionCircuitBreakerState: %v", err)
	}
	if cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("breaker should be closed after racing persist and reset")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	assertSessionCircuitStateMetadataCleared(t, updated.Metadata)
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "2" {
		t.Fatalf("%s = %q, want 2 after racing persist", sessionCircuitResetGenerationMetadata, got)
	}
}

func TestResetSessionCircuitBreakerStateRestoresOpenStateOnMetadataClearFailure(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	for i := 0; i < 6; i++ {
		cb.RecordRestart(identity, t0.Add(time.Duration(i)*time.Minute))
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("precondition: breaker should be open")
	}

	store := &failingClearMetadataStore{Store: beads.NewMemStore()}
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata:           identity,
			sessionCircuitStateMetadata:            circuitOpen.String(),
			sessionCircuitRestartsMetadata:         `["2026-04-01T12:00:00Z"]`,
			sessionCircuitLastRestartMetadata:      t0.Format(time.RFC3339Nano),
			sessionCircuitOpenedAtMetadata:         t0.Format(time.RFC3339Nano),
			sessionCircuitOpenRestartCountMetadata: "6",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	err = resetSessionCircuitBreakerState(store, session.ID, identity, cb)
	if err == nil {
		t.Fatal("resetSessionCircuitBreakerState: expected clear failure")
	}
	if !strings.Contains(err.Error(), "injected clear failure") {
		t.Fatalf("resetSessionCircuitBreakerState error = %v, want injected failure", err)
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("breaker should remain open after failed durable clear")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != circuitOpen.String() {
		t.Fatalf("%s = %q, want %q", sessionCircuitStateMetadata, got, circuitOpen.String())
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "" {
		t.Fatalf("%s = %q, want unchanged", sessionCircuitResetGenerationMetadata, got)
	}
}

func TestResetSessionCircuitBreakerStateRestoresOpenStateOnRacingSecondClearFailure(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	for i := 0; i < 6; i++ {
		cb.RecordRestart(identity, t0.Add(time.Duration(i)*time.Minute))
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("precondition: breaker should be open")
	}

	store := &failingNthClearMetadataStore{Store: beads.NewMemStore(), failOn: 2}
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata:           identity,
			sessionCircuitStateMetadata:            circuitOpen.String(),
			sessionCircuitRestartsMetadata:         `["2026-04-01T12:00:00Z"]`,
			sessionCircuitLastRestartMetadata:      t0.Format(time.RFC3339Nano),
			sessionCircuitOpenedAtMetadata:         t0.Format(time.RFC3339Nano),
			sessionCircuitOpenRestartCountMetadata: "6",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	err = resetSessionCircuitBreakerState(store, session.ID, identity, cb)
	if err == nil {
		t.Fatal("resetSessionCircuitBreakerState: expected racing clear failure")
	}
	if !strings.Contains(err.Error(), "injected clear failure") {
		t.Fatalf("resetSessionCircuitBreakerState error = %v, want injected failure", err)
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("breaker should remain open after failed racing clear")
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != "" {
		t.Fatalf("%s = %q, want cleared durable metadata", sessionCircuitStateMetadata, got)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "1" {
		t.Fatalf("%s = %q, want first reset generation preserved", sessionCircuitResetGenerationMetadata, got)
	}
}

func TestResetSessionCircuitBreakerStateRejectsStaleRestoreSnapshot(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	for i := 0; i < 6; i++ {
		cb.RecordRestart(identity, t0.Add(time.Duration(i)*time.Minute))
	}
	if !cb.IsOpen(identity, t0.Add(6*time.Minute)) {
		t.Fatal("precondition: breaker should be open")
	}

	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata:           identity,
			sessionCircuitStateMetadata:            circuitOpen.String(),
			sessionCircuitRestartsMetadata:         `["2026-04-01T12:00:00Z"]`,
			sessionCircuitLastRestartMetadata:      t0.Format(time.RFC3339Nano),
			sessionCircuitOpenedAtMetadata:         t0.Format(time.RFC3339Nano),
			sessionCircuitOpenRestartCountMetadata: "6",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	staleSnapshot := make(map[string]string, len(session.Metadata))
	for k, v := range session.Metadata {
		staleSnapshot[k] = v
	}

	if err := resetSessionCircuitBreakerState(store, session.ID, identity, cb); err != nil {
		t.Fatalf("resetSessionCircuitBreakerState: %v", err)
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "2" {
		t.Fatalf("%s = %q, want 2", sessionCircuitResetGenerationMetadata, got)
	}
	if reset, err := cb.restoreFromMetadata(identity, sessionpkg.CircuitStateFromMetadata(staleSnapshot), t0.Add(7*time.Minute)); err != nil || reset {
		t.Fatalf("restoreFromMetadata stale reset=%v err=%v", reset, err)
	}
	if cb.IsOpen(identity, t0.Add(7*time.Minute)) {
		t.Fatal("stale pre-reset metadata should not reopen breaker after reset")
	}
}

func TestResetSessionCircuitBreakerStateRejectsHigherGenerationStaleRestoreSnapshot(t *testing.T) {
	t0 := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	const identity = "rig-a/session-a"
	cb := breakerAt(30*time.Minute, 5)
	store := beads.NewMemStore()
	session, err := store.Create(beads.Bead{
		Title: "session-a",
		Type:  sessionBeadType,
		Metadata: map[string]string{
			namedSessionIdentityMetadata:           identity,
			sessionCircuitStateMetadata:            circuitOpen.String(),
			sessionCircuitRestartsMetadata:         `["2026-04-01T12:00:00Z"]`,
			sessionCircuitLastRestartMetadata:      t0.Format(time.RFC3339Nano),
			sessionCircuitOpenedAtMetadata:         t0.Format(time.RFC3339Nano),
			sessionCircuitOpenRestartCountMetadata: "6",
			sessionCircuitResetGenerationMetadata:  "3",
		},
	})
	if err != nil {
		t.Fatalf("create session bead: %v", err)
	}
	staleSnapshot := make(map[string]string, len(session.Metadata))
	for k, v := range session.Metadata {
		staleSnapshot[k] = v
	}

	if err := resetSessionCircuitBreakerState(store, session.ID, identity, cb); err != nil {
		t.Fatalf("resetSessionCircuitBreakerState: %v", err)
	}
	updated, err := store.Get(session.ID)
	if err != nil {
		t.Fatalf("get session bead: %v", err)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got != "5" {
		t.Fatalf("%s = %q, want 5", sessionCircuitResetGenerationMetadata, got)
	}
	if reset, err := cb.restoreFromMetadata(identity, sessionpkg.CircuitStateFromMetadata(staleSnapshot), t0.Add(7*time.Minute)); err != nil || reset {
		t.Fatalf("restoreFromMetadata stale reset=%v err=%v", reset, err)
	}
	if cb.IsOpen(identity, t0.Add(7*time.Minute)) {
		t.Fatal("higher-generation stale pre-reset metadata should not reopen breaker after reset")
	}
}

type metadataCallbackStore struct {
	beads.Store
	beforeBatch func()
}

func (s *metadataCallbackStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if s.beforeBatch != nil {
		s.beforeBatch()
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

type blockingOpenMetadataBatchStore struct {
	beads.Store
	entered chan struct{}
	release chan struct{}
	cleared chan struct{}
	once    sync.Once
}

func (s *blockingOpenMetadataBatchStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if kvs[sessionCircuitStateMetadata] == circuitOpen.String() {
		s.once.Do(func() { close(s.entered) })
		<-s.release
	}
	if sessionCircuitStateMetadataAllCleared(kvs) {
		select {
		case <-s.cleared:
		default:
			close(s.cleared)
		}
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

type failingClearMetadataStore struct {
	beads.Store
}

func (s *failingClearMetadataStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if sessionCircuitStateMetadataAllCleared(kvs) {
		return errors.New("injected clear failure")
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

type failingNthClearMetadataStore struct {
	beads.Store
	failOn int
	calls  int
}

func (s *failingNthClearMetadataStore) SetMetadataBatch(id string, kvs map[string]string) error {
	if sessionCircuitStateMetadataAllCleared(kvs) {
		s.calls++
		if s.calls == s.failOn {
			return errors.New("injected clear failure")
		}
	}
	return s.Store.SetMetadataBatch(id, kvs)
}

func assertSessionCircuitStateMetadataCleared(t *testing.T, kvs map[string]string) {
	t.Helper()
	for _, key := range sessionCircuitMetadataKeys {
		if key == sessionCircuitResetGenerationMetadata {
			continue
		}
		if kvs[key] != "" {
			t.Fatalf("%s = %q, want cleared", key, kvs[key])
		}
	}
}

func sessionCircuitStateMetadataAllCleared(kvs map[string]string) bool {
	for _, key := range sessionCircuitMetadataKeys {
		if key == sessionCircuitResetGenerationMetadata {
			continue
		}
		if kvs[key] != "" {
			return false
		}
	}
	return true
}

func readSessionCircuitResetSocketReply(t *testing.T, conn net.Conn) sessionCircuitResetReply {
	t.Helper()
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	if !scanner.Scan() {
		if err := scanner.Err(); err != nil {
			t.Fatalf("read reply: %v", err)
		}
		t.Fatal("read reply: connection closed")
	}
	var reply sessionCircuitResetReply
	if err := json.Unmarshal(scanner.Bytes(), &reply); err != nil {
		t.Fatalf("decode reply: %v", err)
	}
	return reply
}

func TestControllerReloadInvalidConfig(t *testing.T) {
	skipSlowCmdGCTest(t, "starts real Dolt lifecycle")
	dir := shortSocketTempDir(t, "gc-reload-invalid-")
	tomlPath := writeCityTOML(t, dir, "test", "mayor")
	disableManagedDoltRecoveryForTest(t)
	cleanupManagedDoltTestCity(t, dir)

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()
	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			ds[a.Name] = TemplateParams{
				SessionName:  a.Name,
				TemplateName: a.Name,
				Command:      "echo hello",
			}
		}
		return DesiredStateResult{State: ds}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr lockedBuffer

	done := make(chan struct{})
	go func() {
		controllerLoop(ctx, 20*time.Millisecond, testConfigDebounce, cfg, "test", tomlPath, nil,
			buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)
		close(done)
	}()

	// Wait for initial reconcile.
	for reconcileCount.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}

	// Write invalid TOML.
	if err := os.WriteFile(tomlPath, []byte("[[[ bad toml"), 0o644); err != nil {
		t.Fatal(err)
	}

	awaitCond(t, func() bool { return strings.Contains(stderr.String(), "config reload") },
		"invalid config reload to be logged")

	cancel()
	awaitClose(t, done, "controllerLoop to exit")

	if !strings.Contains(stderr.String(), "config reload") {
		t.Errorf("expected config reload error in stderr, got: %s", stderr.String())
	}
	if strings.Contains(stdout.String(), "Config reloaded.") {
		t.Error("should not have reloaded invalid config")
	}
}

func TestControllerReloadCityNameChange(t *testing.T) {
	skipSlowCmdGCTest(t, "starts real Dolt lifecycle")
	dir := shortSocketTempDir(t, "gc-rename-")
	cleanupManagedDoltTestCity(t, dir)
	tomlPath := writeCityTOML(t, dir, "test", "mayor")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}

	sp := runtime.NewFake()
	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			ds[a.Name] = TemplateParams{
				SessionName:  a.Name,
				TemplateName: a.Name,
				Command:      "echo hello",
			}
		}
		return DesiredStateResult{State: ds}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var stdout, stderr lockedBuffer

	go controllerLoop(ctx, 20*time.Millisecond, testConfigDebounce, cfg, "test", tomlPath, nil,
		buildFn, sp, nil, nil, nil, nil, nil, events.Discard, nil, nil, nil, nil, &stdout, &stderr)

	// Wait for initial reconcile.
	for reconcileCount.Load() < 1 {
		time.Sleep(5 * time.Millisecond)
	}

	// Change the city name.
	writeCityTOML(t, dir, "different-city", "mayor")

	awaitCond(t, func() bool { return strings.Contains(stderr.String(), "workspace.name changed") },
		"city name change rejection to be logged")

	cancel()
	time.Sleep(50 * time.Millisecond) // let controllerLoop goroutine exit before TempDir cleanup

	if !strings.Contains(stderr.String(), "workspace.name changed") {
		t.Errorf("expected workspace.name change rejection in stderr, got: %s", stderr.String())
	}
	if strings.Contains(stdout.String(), "Config reloaded.") {
		t.Error("should not have reloaded config with changed city name")
	}
}

func TestConfigReloadSummary(t *testing.T) {
	tests := []struct {
		name                           string
		oldAgents, oldRigs, newA, newR int
		wantAgents, wantRigs           string
	}{
		{"no change", 3, 2, 3, 2, "3 agents", "2 rigs"},
		{"agents added", 2, 1, 5, 1, "5 agents (+3)", "1 rigs"},
		{"agents removed", 5, 1, 3, 1, "3 agents (-2)", "1 rigs"},
		{"rigs added", 1, 0, 1, 2, "1 agents", "2 rigs (+2)"},
		{"rigs removed", 1, 3, 1, 1, "1 agents", "1 rigs (-2)"},
		{"both changed", 2, 3, 4, 1, "4 agents (+2)", "1 rigs (-2)"},
		{"zero to zero", 0, 0, 0, 0, "0 agents", "0 rigs"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := configReloadSummary(tt.oldAgents, tt.oldRigs, tt.newA, tt.newR)
			if !strings.Contains(got, tt.wantAgents) {
				t.Errorf("agents: got %q, want substring %q", got, tt.wantAgents)
			}
			if !strings.Contains(got, tt.wantRigs) {
				t.Errorf("rigs: got %q, want substring %q", got, tt.wantRigs)
			}
		})
	}
}

func TestControllerReloadCommandReloadsConfigImmediately(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-reload-cmd-")
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tomlPath := writeCityTOML(t, dir, "test", "mayor")

	cfg, err := config.Load(osFS{}, tomlPath)
	if err != nil {
		t.Fatal(err)
	}
	sp := runtime.NewFake()

	var lastAgentNames atomic.Value
	var reconcileCount atomic.Int32
	buildFn := func(c *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		var names []string
		ds := make(map[string]TemplateParams)
		for _, a := range c.Agents {
			if a.Implicit {
				continue
			}
			names = append(names, a.Name)
			ds[a.Name] = TemplateParams{SessionName: a.Name, TemplateName: a.Name, Command: "echo hello"}
		}
		lastAgentNames.Store(names)
		return DesiredStateResult{State: ds}
	}

	var stdout, stderr lockedBuffer
	done := make(chan struct{})
	go func() {
		runController(dir, nil, tomlPath, cfg, "", buildFn, nil, sp, nil, nil, nil, nil, 10*time.Second, events.Discard, nil, &stdout, &stderr)
		close(done)
	}()
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		awaitClose(t, done, "controller to exit after stop")
	})

	waitForController(t, dir)
	deadline := time.After(hangBudget)
	for reconcileCount.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for initial reconcile")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	expectedAgentNames := []string{"mayor", "worker"}
	writeCityTOML(t, dir, "test", expectedAgentNames...)

	before := reconcileCount.Load()
	resp, err := sendControllerCommand(dir, "reload")
	if err != nil {
		t.Fatalf("reload failed: %v", err)
	}
	if string(resp) != "ok" {
		t.Fatalf("reload response = %q, want %q", string(resp), "ok")
	}

	agentNamesMatch := func(names []string) bool {
		return containsAgentNames(names, expectedAgentNames...)
	}

	var names []string
	deadline = time.After(hangBudget)
	for {
		names, _ = lastAgentNames.Load().([]string)
		if reconcileCount.Load() > before &&
			strings.Contains(stdout.String(), "Config reloaded") &&
			agentNamesMatch(names) {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("timed out waiting for reload command to apply config; reconciles=%d agents=%v stdout=%q stderr=%q", reconcileCount.Load(), names, stdout.String(), stderr.String())
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}

	if !agentNamesMatch(names) {
		t.Fatalf("expected %v, got %v", expectedAgentNames, names)
	}
}

func containsAgentNames(got []string, want ...string) bool {
	seen := make(map[string]bool, len(got))
	for _, name := range got {
		seen[name] = true
	}
	for _, name := range want {
		if !seen[name] {
			return false
		}
	}
	return true
}

// TestControllerPokeTriggersImmediate also pins that runController wires
// the API controllerState's wake signals (see wireControllerWakeSignals).
func TestControllerPokeTriggersImmediate(t *testing.T) {
	wired := captureWiredControllerStates(t)
	sp := runtime.NewFake()

	var reconcileCount atomic.Int32
	buildFn := func(_ *config.City, _ runtime.Provider, _ beads.Store) DesiredStateResult {
		reconcileCount.Add(1)
		return DesiredStateResult{State: map[string]TemplateParams{}}
	}

	dir := shortSocketTempDir(t, "gc-poke-")
	gcDir := filepath.Join(dir, ".gc")
	if err := os.MkdirAll(gcDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Beads:     config.BeadsConfig{Provider: "file"},
	}

	// Write a city.toml so the controller uses the temp dir for bead store
	// operations rather than falling back to cwd.
	tomlPath := writeCityTOML(t, dir, "test")

	var stdout, stderr lockedBuffer

	done := make(chan struct{})
	go func() {
		runController(dir, nil, tomlPath, cfg, "", buildFn, nil, sp, nil, nil, nil, nil, 0, events.Discard, nil, &stdout, &stderr)
		close(done)
	}()

	// Ensure cleanup: if the test fails, send stop so the goroutine exits.
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		awaitClose(t, done, "controller to exit after stop")
	})

	// Poll for controller socket to become available.
	waitForController(t, dir)

	// Wait for initial tick.
	deadline := time.After(hangBudget)
	for reconcileCount.Load() < 1 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for initial reconcile")
		default:
			time.Sleep(5 * time.Millisecond)
		}
	}

	// The socket comes up before the controller state is built.
	awaitCond(t, func() bool { return len(wired()) > 0 }, "controller state wiring")
	assertWakeSignalsWired(t, wired())

	// Record count, then poke.
	before := reconcileCount.Load()
	resp, err := sendControllerCommand(dir, "poke")
	if err != nil {
		t.Fatalf("poke failed: %v", err)
	}
	if string(resp) != "ok" {
		t.Errorf("poke response = %q, want %q", string(resp), "ok")
	}

	// Wait for an additional reconcile triggered by poke.
	awaitCond(t, func() bool { return reconcileCount.Load() > before },
		"poke-triggered reconcile")

	// Stop controller.
	tryStopController(dir, &bytes.Buffer{})
	awaitClose(t, done, "controller to exit")
}

// waitForController polls until the controller socket at dir is responsive,
// or fails the test after the given timeout. This replaces fixed sleeps that
// are unreliable under load.
func waitForController(t *testing.T, dir string) {
	t.Helper()
	awaitCond(t, func() bool { return controllerAlive(dir) != 0 },
		"controller socket becoming available")
}

// osFS is a minimal fsys.FS for test helpers that delegates to the os package.
type osFS struct{}

func (osFS) ReadFile(name string) ([]byte, error)                 { return os.ReadFile(name) }
func (osFS) WriteFile(name string, d []byte, p os.FileMode) error { return os.WriteFile(name, d, p) }
func (osFS) MkdirAll(path string, perm os.FileMode) error         { return os.MkdirAll(path, perm) }
func (osFS) Stat(name string) (os.FileInfo, error)                { return os.Stat(name) }
func (osFS) Lstat(name string) (os.FileInfo, error)               { return os.Lstat(name) }
func (osFS) ReadDir(name string) ([]os.DirEntry, error)           { return os.ReadDir(name) }
func (osFS) Rename(oldpath, newpath string) error                 { return os.Rename(oldpath, newpath) }
func (osFS) Remove(name string) error                             { return os.Remove(name) }

// TestTryReloadConfig_IncludesBuiltinPackOrders verifies that the controller's
// config reload path composes the explicit builtin pack includes so the order
// dispatcher sees orders from all embedded packs (core, bd, dolt).
// Regression test for gc-4624: dolt pack orders never fired because
// tryReloadConfig dropped the builtin pack formula layers.
func TestTryReloadConfig_IncludesBuiltinPackOrders(t *testing.T) {
	configureTestDoltIdentityEnv(t)
	t.Setenv("GC_BEADS", "")

	dir := shortSocketTempDir(t, "gc-reload-orders-")
	tomlPath := filepath.Join(dir, "city.toml")
	if err := os.WriteFile(tomlPath, []byte("[workspace]\nname = \"test\"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.toml"), []byte("[pack]\nname = \"test\"\nschema = 2\n"), 0o644); err != nil {
		t.Fatalf("WriteFile(pack.toml): %v", err)
	}
	writeBuiltinImportsFixture(t, dir, "core", "bd")

	result, err := tryReloadConfig(tomlPath, "test", dir)
	if err != nil {
		t.Fatalf("tryReloadConfig() error = %v", err)
	}

	var stderr bytes.Buffer
	aa, err := scanAllOrders(dir, result.Cfg, &stderr, "test")
	if err != nil {
		t.Fatalf("scanAllOrders: %v", err)
	}

	names := make(map[string]bool, len(aa))
	for _, a := range aa {
		names[a.Name] = true
	}

	// Core pack housekeeping orders (explicit core include).
	for _, want := range []string{"gate-sweep", "orphan-sweep"} {
		if !names[want] {
			t.Errorf("missing core order %q; got %v", want, names)
		}
	}
	// Dolt pack orders (included transitively via bd pack).
	for _, want := range []string{"dolt-health", "dolt-remotes-patrol", "mol-dog-compactor"} {
		if !names[want] {
			t.Errorf("missing dolt order %q; got %v", want, names)
		}
	}
	if names["dolt-gc-nudge"] {
		t.Errorf("dolt-gc-nudge should not be registered as a recurring order; got %v", names)
	}
	if names["wisp-compact"] {
		t.Errorf("wisp-compact is retired and should not be registered; got %v", names)
	}
}

func (osFS) Chmod(name string, mode os.FileMode) error { return os.Chmod(name, mode) }

// TestRunControllerLatchesSessionReconciler pins the latch at the standalone
// controller entry point. Without the developer override, v2 returns 1
// synchronously, before the controller touches its socket path:
// startControllerSocket removes whatever sits at that path, so a sentinel
// there survives only if no socket opened. With the override (mctl), the
// controller runs v2 and its runtime and API state share the wiring's routed
// wake; over a store that fences, v2 boots its planner, and over the file
// store, C0.7 refuses the boot after the wiring. All cases go through the one
// runController call below.
func TestRunControllerLatchesSessionReconciler(t *testing.T) {
	type started struct {
		dir            string
		done           chan struct{}
		code           *int
		rec            *events.Fake
		stdout, stderr *lockedBuffer
	}
	start := func(t *testing.T, prefix string, mutate func(*config.City), beforeRun func(dir string)) started {
		t.Helper()
		dir := shortSocketTempDir(t, prefix)
		if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
			t.Fatal(err)
		}
		tomlPath := writeCityTOML(t, dir, "test", "mayor")
		if beforeRun != nil {
			beforeRun(dir)
		}
		cfg := &config.City{
			Workspace: config.Workspace{Name: "test"},
			Beads:     config.BeadsConfig{Provider: "file"},
			Daemon:    config.DaemonConfig{ShutdownTimeout: "0s", SessionReconciler: "v2"},
		}
		if mutate != nil {
			mutate(cfg)
		}
		buildFn := func(*config.City, runtime.Provider, beads.Store) DesiredStateResult { return DesiredStateResult{} }
		s := started{dir: dir, done: make(chan struct{}), code: new(int), rec: events.NewFake(), stdout: &lockedBuffer{}, stderr: &lockedBuffer{}}
		go func() {
			*s.code = runController(dir, nil, tomlPath, cfg, "", buildFn, nil, runtime.NewFake(), nil, nil, nil, nil, 0, s.rec, nil, s.stdout, s.stderr)
			close(s.done)
		}()
		return s
	}

	t.Run("refused", func(t *testing.T) {
		var sockPath string
		deferred := func(c *config.City) { c.ChatSessions.IdleTimeout = "30m" }
		s := start(t, "gc-latch-", deferred, func(dir string) { // a feature v2 defers: the latch refuses
			sockPath = controllerSocketPath(dir)
			if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(sockPath, []byte("sentinel"), 0o600); err != nil {
				t.Fatal(err)
			}
		})
		select {
		case <-s.done:
		case <-time.After(hangBudget):
			tryStopController(s.dir, &bytes.Buffer{})
			awaitClose(t, s.done, "runController exit after stop")
			t.Fatalf("runController with session_reconciler = v2 ran a controller; want a synchronous refusal\nstderr: %s", s.stderr.String())
		}
		if *s.code != 1 {
			t.Fatalf("runController exit = %d, want 1\nstderr: %s", *s.code, s.stderr.String())
		}
		if !strings.Contains(s.stderr.String(), "is refused") {
			t.Errorf("stderr = %q, want the v2 latch refusal", s.stderr.String())
		}
		if data, err := os.ReadFile(sockPath); err != nil || string(data) != "sentinel" {
			t.Errorf("controller socket path was touched before the refusal (sentinel read = %q, %v)", data, err)
		}
		if len(s.rec.Events) != 0 {
			t.Errorf("refused controller recorded events %+v, want none", s.rec.Events)
		}
	})

	// awaitWired waits for the controller state's wiring, or for
	// runController's exit. setControllerState runs before cr.run, the only
	// path to the boot, so a wired runtime is wired whether or not it exited
	// since.
	awaitWired := func(t *testing.T, s started, wired func() []*CityRuntime) {
		t.Helper()
		awaitCond(t, func() bool {
			select {
			case <-s.done:
				return true
			default:
				return len(wired()) > 0
			}
		}, "controller state wiring")
		if len(wired()) == 0 {
			t.Fatalf("runController exited %d before wiring its controller state:\n%s", *s.code, s.stderr.String())
		}
		assertV2WakeWired(t, wired())
	}

	t.Run("admitted", func(t *testing.T) {
		admitV2(t)
		// A store that fences (C0.7), opened for every scope.
		store := fencingAtomicCloseStore(t)
		restore := openStoreFactoryForCity
		openStoreFactoryForCity = func(context.Context, beads.StoreOpenOptions) (beads.StoreOpenResult, error) {
			return beads.StoreOpenResult{Store: store}, nil
		}
		t.Cleanup(func() { openStoreFactoryForCity = restore })
		wired := captureWiredControllerStates(t)
		s := start(t, "gc-latch-v2-", nil, nil)
		t.Cleanup(func() {
			tryStopController(s.dir, &bytes.Buffer{})
			awaitClose(t, s.done, "controller to exit after stop")
		})
		awaitWired(t, s, wired)
		select {
		case <-wired()[0].v2.ready:
		case <-s.done:
			t.Fatalf("runController exited %d before its v2 planner booted:\n%s", *s.code, s.stderr.String())
		case <-time.After(hangBudget):
			t.Fatalf("v2 planner did not boot within the hang budget (%s):\n%s", hangBudget, s.stderr.String())
		}
	})

	t.Run("capability refused", func(t *testing.T) {
		admitV2(t)
		wired := captureWiredControllerStates(t)
		// The file store fences only with conditional writes on, and they
		// default to auto (mc-dpo2b), so the refusal needs them off.
		cwOff := func(c *config.City) { c.Beads.ConditionalWrites = "off" }
		s := start(t, "gc-latch-c07-", cwOff, nil)
		awaitWired(t, s, wired)
		select {
		case <-s.done:
		case <-time.After(hangBudget):
			tryStopController(s.dir, &bytes.Buffer{})
			awaitClose(t, s.done, "runController exit after stop")
			t.Fatalf("v2 over the file store ran a controller; want the C0.7 boot refusal\nstderr: %s", s.stderr.String())
		}
		if !strings.Contains(s.stderr.String(), "v2 refuses to boot without conditional writes (C0.7)") {
			t.Errorf("stderr = %q, want the C0.7 boot refusal", s.stderr.String())
		}
	})
}

// TestRunControllerFiresAnEventOrderOnTheControllerStartedItRecords pins the
// standalone start order: runController builds its order dispatcher, which
// reads the head its never-run event orders start from, before it records
// controller.started. An order on that event therefore fires on the boot that
// recorded it instead of starting past it.
func TestRunControllerFiresAnEventOrderOnTheControllerStartedItRecords(t *testing.T) {
	dir := shortSocketTempDir(t, "gc-started-order-")
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatal(err)
	}
	tomlPath := writeCityTOML(t, dir, "test", "mayor")
	if err := os.MkdirAll(filepath.Join(dir, "orders"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "orders", "on-start.toml"), []byte(`
[order]
trigger = "event"
on = "controller.started"
exec = "true"
`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := &config.City{
		Workspace: config.Workspace{Name: "test"},
		Beads:     config.BeadsConfig{Provider: "file"},
		Daemon:    config.DaemonConfig{ShutdownTimeout: "0s", PatrolInterval: "50ms"},
	}
	buildFn := func(*config.City, runtime.Provider, beads.Store) DesiredStateResult { return DesiredStateResult{} }
	rec := events.NewFake()
	var stdout, stderr lockedBuffer
	done := make(chan struct{})
	go func() {
		runController(dir, nil, tomlPath, cfg, "", buildFn, nil, runtime.NewFake(), nil, nil, nil, nil, 0, rec, nil, &stdout, &stderr)
		close(done)
	}()
	t.Cleanup(func() {
		tryStopController(dir, &bytes.Buffer{})
		awaitClose(t, done, "runController exit after stop")
		if t.Failed() {
			t.Logf("controller stderr:\n%s", stderr.String())
		}
	})
	waitForController(t, dir)

	awaitCond(t, func() bool {
		fired, err := rec.List(events.Filter{Type: events.OrderFired, Subject: "on-start"})
		return err == nil && len(fired) > 0
	}, "the order on controller.started to fire")
}

// A recursive watch target that is a git worktree (the shape gc import add
// writes for a local repo path) used to have its whole .git subtree walked and
// watched: shouldIgnoreConfigWatchEvent pruned .gc and .beads but not .git.
// Nothing under .git can change a pack's content hash — isIgnoredPackRuntimePath
// (internal/config/pack.go) skips it on the content side — so every object, ref,
// and reflog write fired a reload that was guaranteed to be a no-op, and each
// reload rebuilds the watcher over the whole tree again.
func TestWatchConfigDirs_RecursiveRootIgnoresGitSubtree(t *testing.T) {
	old := debounceDelay
	debounceDelay = 5 * time.Millisecond
	t.Cleanup(func() { debounceDelay = old })

	dir := t.TempDir()
	packFile := filepath.Join(dir, "pack.toml")
	if err := os.WriteFile(packFile, []byte("name = \"sample\"\n"), 0o644); err != nil {
		t.Fatalf("seed pack file: %v", err)
	}
	// Mirrors a real worktree closely enough for the walk: a loose-object
	// directory nested two levels under .git, plus a packed-refs sibling.
	objectDir := filepath.Join(dir, ".git", "objects", "ab")
	if err := os.MkdirAll(objectDir, 0o755); err != nil {
		t.Fatalf("MkdirAll git object dir: %v", err)
	}
	objectFile := filepath.Join(objectDir, "cdef0123456789")
	if err := os.WriteFile(objectFile, []byte("original\n"), 0o644); err != nil {
		t.Fatalf("seed git object: %v", err)
	}

	if !shouldIgnoreConfigWatchEvent(objectFile) {
		t.Fatalf("shouldIgnoreConfigWatchEvent(%q) = false, want true", objectFile)
	}
	if !shouldIgnoreConfigWatchEvent(filepath.Join(dir, ".git")) {
		t.Fatalf("shouldIgnoreConfigWatchEvent(<root>/.git) = false, want true")
	}
	// A path that merely mentions .git must not be pruned: only the directory
	// itself and its subtree are excluded.
	if shouldIgnoreConfigWatchEvent(filepath.Join(dir, "gitignore.toml")) {
		t.Fatalf("shouldIgnoreConfigWatchEvent(<root>/gitignore.toml) = true, want false")
	}

	var dirty atomic.Bool
	pokeCh := make(chan struct{}, 1)
	var stderr bytes.Buffer
	cleanup := watchConfigTargets([]config.WatchTarget{{Path: dir, Recursive: true}}, &dirty, pokeCh, &stderr)
	defer cleanup()

	select {
	case <-pokeCh:
	default:
	}
	dirty.Store(false)

	if err := os.WriteFile(objectFile, []byte("rewritten\n"), 0o644); err != nil {
		t.Fatalf("rewrite git object: %v", err)
	}
	newObject := filepath.Join(objectDir, "fedcba9876543210")
	if err := os.WriteFile(newObject, []byte("new object\n"), 0o644); err != nil {
		t.Fatalf("write new git object: %v", err)
	}
	// Negative-assertion window: asserts no watcher poke arrives (ga-57b2dk exclusion).
	select {
	case <-pokeCh:
		t.Fatalf("unexpected watcher poke after writes under .git; stderr=%q", stderr.String())
	case <-time.After(250 * time.Millisecond):
	}
	if dirty.Load() {
		t.Fatalf("dirty flag set after writes under .git; stderr=%q", stderr.String())
	}

	// Positive control: the rest of the recursive tree is still watched.
	if err := os.WriteFile(packFile, []byte("name = \"edited\"\n"), 0o644); err != nil {
		t.Fatalf("edit pack file: %v", err)
	}
	awaitClose(t, pokeCh, "watcher poke after pack file edit")
	if !dirty.Load() {
		t.Fatalf("dirty flag not set after pack file edit; stderr=%q", stderr.String())
	}
}
