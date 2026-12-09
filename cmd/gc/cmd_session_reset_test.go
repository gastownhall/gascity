package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/reconcilekey"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// TestCmdSessionReset_ClearsCircuitBreaker verifies that running
// `gc session reset <identity>` clears a tripped session circuit breaker
// for the matching named session, so the supervisor will respawn the
// session on the next tick. This is the operator-facing remediation path
// the breaker's ERROR log message points at.
func TestCmdSessionReset_ClearsCircuitBreaker(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-reset-cb-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	const identity = "session-a"
	bead, err := store.Create(beads.Bead{
		Title:  "named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                        identity,
			"template":                     "worker",
			"session_name":                 "s-gc-reset-cb-test",
			"state":                        "awake",
			namedSessionMetadataKey:        "true",
			namedSessionIdentityMetadata:   identity,
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-10T12:00:00Z"]`,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	// Trip the breaker by recording enough restarts inside
	// the rolling window with no progress events.
	cb := newSessionCircuitBreaker(sessionCircuitBreakerConfig{
		Window:      30 * time.Minute,
		MaxRestarts: 3,
	})
	setSessionCircuitBreakerForTest(t, cb)
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		cb.RecordRestart(identity, now.Add(time.Duration(i)*time.Second))
	}
	if !cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("precondition: expected breaker OPEN for %q after 4 restarts", identity)
	}

	startSessionResetTestController(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{identity}, "", &stdout, &stderr, false); code != 0 {
		t.Fatalf("cmdSessionReset = %d, want 0; stderr=%s", code, stderr.String())
	}

	// The healthy clear stays silent: only a failed one warns. (This legacy
	// city fixture never imports the builtin packs, so config loading prints
	// its own unrelated warning; the clear itself must not add one.)
	if strings.Contains(stderr.String(), "warning: clearing session circuit breaker") {
		t.Fatalf("stderr = %q, want no breaker-clear warning when the clear succeeds", stderr.String())
	}

	if cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("breaker still OPEN for %q after `gc session reset %s`", identity, identity)
	}
	updated, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(session bead): %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != "" {
		t.Fatalf("persisted circuit state = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitRestartsMetadata]; got != "" {
		t.Fatalf("persisted restart history = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got == "" {
		t.Fatal("persisted reset generation is empty, want explicit reset generation")
	}
}

func TestCmdSessionReset_ProviderConstructionFailureReturnsError(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "broken")

	cityDir := shortSocketTempDir(t, "gc-session-reset-provider-error-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	writeBuiltinImportsFixture(t, cityDir, "core")

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	if _, err := store.Create(beads.Bead{
		Title:  "manual session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:session-a"},
		Metadata: map[string]string{
			"alias":        "sky",
			"template":     "session-a",
			"session_name": "s-gc-reset-provider-error",
			"state":        "awake",
		},
	}); err != nil {
		t.Fatalf("create session bead: %v", err)
	}

	lis, err := startControllerSocket(
		cityDir,
		controllerHostingStandalone,
		func() {},
		nil,
		nil,
		make(chan reloadRequest),
		make(chan convergenceRequest, 1),
		newLegacyWake(make(chan struct{}, 1), make(chan struct{}, 1)),
	)
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	defer lis.Close()                              //nolint:errcheck
	defer os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck

	oldBuild := buildSessionProviderByName
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return nil, errors.New("injected provider failure")
	}
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{"sky"}, "", &stdout, &stderr, false); code != 1 {
		t.Fatalf("cmdSessionReset = %d, want 1; stdout=%q stderr=%q", code, stdout.String(), stderr.String())
	}
	if got := stdout.String(); got != "" {
		t.Fatalf("stdout = %q, want empty", got)
	}
	if got, want := stderr.String(), "gc session reset: constructing session provider: injected provider failure\n"; got != want {
		t.Fatalf("stderr = %q, want %q", got, want)
	}
}

func TestCmdSessionKill_ClearsCircuitBreaker(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-kill-cb-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	fakeProvider := runtime.NewFake()
	oldBuild := buildSessionProviderByName
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return fakeProvider, nil
	}
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	const identity = "session-a"
	const sessionName = "s-gc-kill-cb-test"
	bead, err := store.Create(beads.Bead{
		Title:  "named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                        identity,
			"template":                     "worker",
			"session_name":                 sessionName,
			"state":                        "awake",
			namedSessionMetadataKey:        "true",
			namedSessionIdentityMetadata:   identity,
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-10T12:00:00Z"]`,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}
	if err := fakeProvider.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("fakeProvider.Start: %v", err)
	}
	if err := fakeProvider.SetMeta(sessionName, "GC_SESSION_ID", bead.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	cb := newSessionCircuitBreaker(sessionCircuitBreakerConfig{
		Window:      30 * time.Minute,
		MaxRestarts: 3,
	})
	setSessionCircuitBreakerForTest(t, cb)
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		cb.RecordRestart(identity, now.Add(time.Duration(i)*time.Second))
	}
	if !cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("precondition: expected breaker OPEN for %q after 4 restarts", identity)
	}

	registerSessionResetTestRuntime(t, cityDir)
	lis, err := startControllerSocket(
		cityDir,
		controllerHostingStandalone,
		func() {},
		nil,
		nil,
		make(chan reloadRequest),
		make(chan convergenceRequest, 1),
		newLegacyWake(make(chan struct{}, 1), make(chan struct{}, 1)),
	)
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	defer lis.Close()                              //nolint:errcheck
	defer os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck

	var stdout, stderr bytes.Buffer
	if code := cmdSessionKill([]string{identity}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionKill = %d, want 0; stderr=%s", code, stderr.String())
	}

	if fakeProvider.IsRunning(sessionName) {
		t.Fatalf("session %q still running after kill", sessionName)
	}
	if cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("breaker still OPEN for %q after `gc session kill %s`", identity, identity)
	}
	updated, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(session bead): %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != "" {
		t.Fatalf("persisted circuit state = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitRestartsMetadata]; got != "" {
		t.Fatalf("persisted restart history = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got == "" {
		t.Fatal("persisted reset generation is empty, want explicit reset generation")
	}
}

// TestCmdSessionKill_SyncsBeadToAsleep is the regression guard for #3629:
// `gc session kill` must sync the bead to asleep + refresh synced_at at the
// CLI layer (cmdSessionKill), otherwise the bead retains its prior live state
// ("awake") and a later `gc session wake` short-circuits on the stale
// metadata and never starts a fresh runtime. The write lives in cmdSessionKill
// (not Manager.Kill) so the drain-ack async-stop path is unaffected.
func TestCmdSessionKill_SyncsBeadToAsleep(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-kill-asleep-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	fakeProvider := runtime.NewFake()
	oldBuild := buildSessionProviderByName
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return fakeProvider, nil
	}
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	const identity = "session-a"
	const sessionName = "s-gc-kill-asleep-test"
	bead, err := store.Create(beads.Bead{
		Title:  "named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                      identity,
			"template":                   "worker",
			"session_name":               sessionName,
			"state":                      "awake",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: identity,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}
	if err := fakeProvider.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("fakeProvider.Start: %v", err)
	}
	if err := fakeProvider.SetMeta(sessionName, "GC_SESSION_ID", bead.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	lis, err := startControllerSocket(
		cityDir,
		controllerHostingStandalone,
		func() {},
		nil,
		nil,
		make(chan reloadRequest),
		make(chan convergenceRequest, 1),
		newLegacyWake(make(chan struct{}, 1), make(chan struct{}, 1)),
	)
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	defer lis.Close()                              //nolint:errcheck
	defer os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck

	var stdout, stderr bytes.Buffer
	if code := cmdSessionKill([]string{identity}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionKill = %d, want 0; stderr=%s", code, stderr.String())
	}

	updated, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(session bead): %v", err)
	}
	if got := updated.Metadata["state"]; got != string(session.StateAsleep) {
		t.Errorf("post-kill state = %q, want %q", got, session.StateAsleep)
	}
	if got := updated.Metadata["synced_at"]; got == "" {
		t.Error("post-kill synced_at is empty, want a refreshed timestamp")
	}
}

func TestCmdSessionKill_ClearsCircuitBreakerForAsleepNamedSession(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-kill-cb-asleep-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	const identity = "session-a"
	bead, err := store.Create(beads.Bead{
		Title:  "named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                        identity,
			"template":                     "worker",
			"session_name":                 "s-gc-kill-cb-asleep-test",
			"state":                        string(session.StateAsleep),
			namedSessionMetadataKey:        "true",
			namedSessionIdentityMetadata:   identity,
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-10T12:00:00Z"]`,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	cb := newSessionCircuitBreaker(sessionCircuitBreakerConfig{
		Window:      30 * time.Minute,
		MaxRestarts: 3,
	})
	setSessionCircuitBreakerForTest(t, cb)
	now := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 4; i++ {
		cb.RecordRestart(identity, now.Add(time.Duration(i)*time.Second))
	}
	if !cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("precondition: expected breaker OPEN for %q after 4 restarts", identity)
	}

	registerSessionResetTestRuntime(t, cityDir)
	lis, err := startControllerSocket(
		cityDir,
		controllerHostingStandalone,
		func() {},
		nil,
		nil,
		make(chan reloadRequest),
		make(chan convergenceRequest, 1),
		newLegacyWake(make(chan struct{}, 1), make(chan struct{}, 1)),
	)
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	defer lis.Close()                              //nolint:errcheck
	defer os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck

	var stdout, stderr bytes.Buffer
	if code := cmdSessionKill([]string{identity}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionKill = %d, want 0; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}

	if cb.IsOpen(identity, now.Add(time.Minute)) {
		t.Fatalf("breaker still OPEN for %q after `gc session kill %s`", identity, identity)
	}
	updated, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(session bead): %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != "" {
		t.Fatalf("persisted circuit state = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitRestartsMetadata]; got != "" {
		t.Fatalf("persisted restart history = %q, want cleared", got)
	}
	if got := updated.Metadata[sessionCircuitResetGenerationMetadata]; got == "" {
		t.Fatal("persisted reset generation is empty, want explicit reset generation")
	}
}

func TestCmdSessionKill_RecordsStoppedWhenCircuitBreakerResetFails(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-kill-cb-reset-fails-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	fakeProvider := runtime.NewFake()
	oldBuild := buildSessionProviderByName
	buildSessionProviderByName = func(*config.City, string, config.SessionConfig, string, string) (runtime.Provider, error) {
		return fakeProvider, nil
	}
	t.Cleanup(func() { buildSessionProviderByName = oldBuild })

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	const identity = "session-a"
	const sessionName = "s-gc-kill-cb-reset-fails-test"
	bead, err := store.Create(beads.Bead{
		Title:  "named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                        identity,
			"template":                     "worker",
			"session_name":                 sessionName,
			"state":                        "awake",
			namedSessionMetadataKey:        "true",
			namedSessionIdentityMetadata:   identity,
			sessionCircuitStateMetadata:    circuitOpen.String(),
			sessionCircuitRestartsMetadata: `["2026-04-10T12:00:00Z"]`,
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}
	if err := fakeProvider.Start(context.Background(), sessionName, runtime.Config{Command: "true"}); err != nil {
		t.Fatalf("fakeProvider.Start: %v", err)
	}
	if err := fakeProvider.SetMeta(sessionName, "GC_SESSION_ID", bead.ID); err != nil {
		t.Fatalf("SetMeta(GC_SESSION_ID): %v", err)
	}

	lis := startFailingCircuitResetController(t, cityDir)
	defer lis.Close()                              //nolint:errcheck
	defer os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck

	var stdout, stderr bytes.Buffer
	if code := cmdSessionKill([]string{identity}, &stdout, &stderr); code != 0 {
		t.Fatalf("cmdSessionKill = %d, want 0; stderr=%s", code, stderr.String())
	}

	if fakeProvider.IsRunning(sessionName) {
		t.Fatalf("session %q still running after kill", sessionName)
	}
	if got := stderr.String(); !strings.Contains(got, "warning: clearing session circuit breaker") {
		t.Fatalf("stderr = %q, want circuit-breaker warning", got)
	}
	if got := stdout.String(); !strings.Contains(got, "Session "+bead.ID+" killed.") {
		t.Fatalf("stdout = %q, want killed message", got)
	}

	updated, err := store.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(session bead): %v", err)
	}
	if got := updated.Metadata[sessionCircuitStateMetadata]; got != circuitOpen.String() {
		t.Fatalf("persisted circuit state = %q, want unchanged after clear failure", got)
	}

	rec, err := events.NewFileRecorder(filepath.Join(cityDir, ".gc", "events.jsonl"), &bytes.Buffer{})
	if err != nil {
		t.Fatalf("NewFileRecorder(events): %v", err)
	}
	defer rec.Close() //nolint:errcheck
	recorded, err := rec.List(events.Filter{Type: events.SessionStopped, Subject: bead.ID})
	if err != nil {
		t.Fatalf("List(SessionStopped): %v", err)
	}
	if len(recorded) != 1 {
		t.Fatalf("SessionStopped events for %s = %d, want 1", bead.ID, len(recorded))
	}
}

func startFailingCircuitResetController(t *testing.T, cityDir string) net.Listener {
	t.Helper()
	sockPath := controllerSocketPath(cityDir)
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		t.Fatalf("MkdirAll(controller socket dir): %v", err)
	}
	os.Remove(sockPath) //nolint:errcheck
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	go func() {
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close() //nolint:errcheck
				scanner := bufio.NewScanner(conn)
				if !scanner.Scan() {
					return
				}
				line := scanner.Text()
				switch {
				case line == "ping":
					fmt.Fprintf(conn, "%d\n", os.Getpid()) //nolint:errcheck
				case strings.HasPrefix(line, sessionCircuitResetCommandPrefix):
					conn.Write([]byte(`{"outcome":"failed","error":"forced reset failure"}` + "\n")) //nolint:errcheck
				default:
					conn.Write([]byte("ok\n")) //nolint:errcheck
				}
			}(conn)
		}
	}()
	return lis
}

func TestCmdSessionReset_RequestsFreshRestartWithController(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-reset-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:  "manual session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                      "sky",
			"template":                   "worker",
			"session_name":               "s-gc-reset-test",
			"state":                      "awake",
			"session_key":                "original-key",
			"started_config_hash":        "hash-before-reset",
			"continuation_reset_pending": "",
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	sockPath := controllerSocketPath(cityDir)
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close()         //nolint:errcheck
	defer os.Remove(sockPath) //nolint:errcheck

	commands := make(chan string, 3)
	errCh := make(chan error, 1)
	go func() {
		defer close(commands)
		for i := 0; i < 3; i++ {
			conn, err := lis.Accept()
			if err != nil {
				errCh <- err
				return
			}
			buf := make([]byte, 64)
			n, err := conn.Read(buf)
			if err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			if cmd == "ping\n" {
				reply = "123\n"
			}
			if _, err := conn.Write([]byte(reply)); err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{"sky"}, "", &stdout, &stderr, false); code != 0 {
		t.Fatalf("cmdSessionReset(controller) = %d, want 0; stderr=%s", code, stderr.String())
	}

	gotCommands := make([]string, 0, 3)
	deadline := time.After(2 * time.Second)
	for len(gotCommands) < 3 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("controller socket: %v", err)
			}
		case cmd, ok := <-commands:
			if !ok {
				if len(gotCommands) != 3 {
					t.Fatalf("controller commands = %v, want ping, poke, poke", gotCommands)
				}
				break
			}
			gotCommands = append(gotCommands, cmd)
		case <-deadline:
			t.Fatalf("timed out waiting for controller pokes, got %v", gotCommands)
		}
	}
	// The probe poke is key-less; the post-reset enqueue carries the
	// session key.
	wantExact := []string{"ping\n", "poke\n", keyedPokeCommand(reconcilekey.Session(bead.ID)) + "\n"}
	for i, want := range wantExact {
		if gotCommands[i] != want {
			t.Fatalf("controller command %d = %q, want %q", i, gotCommands[i], want)
		}
	}

	reloaded, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(reload): %v", err)
	}
	got, err := reloaded.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", bead.ID, err)
	}
	if got.Metadata["restart_requested"] != "true" {
		t.Fatalf("restart_requested = %q, want true", got.Metadata["restart_requested"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	if got.Metadata["session_key"] != "original-key" {
		t.Fatalf("session_key = %q, want original key preserved until reconcile", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "hash-before-reset" {
		t.Fatalf("started_config_hash = %q, want original hash preserved until reconcile", got.Metadata["started_config_hash"])
	}
}

// TestCmdSessionReset_ControllerClearFailureWarnsAndRequestsRestart pins
// gastownhall/gascity#5973: a controller-side circuit-breaker clear that fails
// is bookkeeping, not the reset. Nothing is committed when it fails, so reset
// warns (as gc session kill does), still requests the fresh restart, and
// still pokes the controller with the session's reconcile key, whose
// restart-requested pass retries the clear on the controller's own store.
func TestCmdSessionReset_ControllerClearFailureWarnsAndRequestsRestart(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-reset-clear-fail-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	bead, err := store.Create(beads.Bead{
		Title:  "generic named session",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                      "session-a",
			"template":                   "worker",
			"session_name":               "s-gc-reset-clear-fail",
			"state":                      "awake",
			"session_key":                "original-key",
			"started_config_hash":        "hash-before-reset",
			namedSessionMetadataKey:      "true",
			namedSessionIdentityMetadata: "session-a",
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	sockPath := controllerSocketPath(cityDir)
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close()         //nolint:errcheck
	defer os.Remove(sockPath) //nolint:errcheck

	// Four connections: the liveness ping, the poke, the breaker clear, and
	// the post-reset keyed poke. With only three accepts the keyed poke would
	// block on its read timeout instead of reaching the controller.
	commands := make(chan string, 4)
	errCh := make(chan error, 1)
	go func() {
		defer close(commands)
		for i := 0; i < 4; i++ {
			conn, err := lis.Accept()
			if err != nil {
				errCh <- err
				return
			}
			buf := make([]byte, 256)
			n, err := conn.Read(buf)
			if err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			if cmd == "ping\n" {
				reply = "123\n"
			} else if strings.HasPrefix(cmd, "session-circuit-reset:") {
				reply = `{"outcome":"failed","error":"clear failed"}` + "\n"
			}
			if _, err := conn.Write([]byte(reply)); err != nil {
				conn.Close() //nolint:errcheck
				errCh <- err
				return
			}
			conn.Close() //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{"session-a"}, "", &stdout, &stderr, false); code != 0 {
		t.Fatalf("cmdSessionReset = %d, want 0 (the breaker clear is best-effort); stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if want := `gc session reset: warning: clearing session circuit breaker for "session-a": clear failed`; !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr = %q, want the warning %q", stderr.String(), want)
	}
	if want := "Session " + bead.ID + " reset requested."; !strings.Contains(stdout.String(), want) {
		t.Fatalf("stdout = %q, want %q", stdout.String(), want)
	}

	gotCommands := make([]string, 0, 4)
	deadline := time.After(2 * time.Second)
	for len(gotCommands) < 4 {
		select {
		case err := <-errCh:
			if err != nil {
				t.Fatalf("controller socket: %v", err)
			}
		case cmd, ok := <-commands:
			if !ok {
				t.Fatalf("controller commands = %v, want ping, poke, reset, keyed poke", gotCommands)
			}
			gotCommands = append(gotCommands, cmd)
		case <-deadline:
			t.Fatalf("timed out waiting for controller commands, got %v", gotCommands)
		}
	}
	if gotCommands[0] != "ping\n" || gotCommands[1] != "poke\n" || !strings.HasPrefix(gotCommands[2], "session-circuit-reset:") {
		t.Fatalf("controller commands = %v, want ping, poke, circuit reset", gotCommands)
	}
	// The keyed poke is what makes the controller retry the clear right away
	// instead of waiting for the next patrol tick.
	if got, want := gotCommands[3], keyedPokeCommand(reconcilekey.Session(bead.ID))+"\n"; got != want {
		t.Fatalf("controller command 3 = %q, want the keyed poke %q", got, want)
	}

	reloaded, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(reload): %v", err)
	}
	got, err := reloaded.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", bead.ID, err)
	}
	if got.Metadata["restart_requested"] != "true" {
		t.Fatalf("restart_requested = %q, want true: a failed clear must not keep the fresh restart from being requested", got.Metadata["restart_requested"])
	}
	if got.Metadata["continuation_reset_pending"] != "true" {
		t.Fatalf("continuation_reset_pending = %q, want true", got.Metadata["continuation_reset_pending"])
	}
	if got.Metadata["session_key"] != "original-key" {
		t.Fatalf("session_key = %q, want the original key preserved until reconcile", got.Metadata["session_key"])
	}
	if got.Metadata["started_config_hash"] != "hash-before-reset" {
		t.Fatalf("started_config_hash = %q, want the original hash preserved until reconcile", got.Metadata["started_config_hash"])
	}
}

func TestResetSessionCircuitBreakerOnControllerMalformedReply(t *testing.T) {
	cityDir := shortSocketTempDir(t, "gc-session-reset-malformed-")
	if err := os.MkdirAll(filepath.Join(cityDir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	sockPath := controllerSocketPath(cityDir)
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	defer lis.Close()         //nolint:errcheck
	defer os.Remove(sockPath) //nolint:errcheck

	errCh := make(chan error, 1)
	go func() {
		conn, err := lis.Accept()
		if err != nil {
			errCh <- err
			return
		}
		defer conn.Close() //nolint:errcheck
		scanner := bufio.NewScanner(conn)
		if !scanner.Scan() {
			errCh <- scanner.Err()
			return
		}
		if _, err := conn.Write([]byte("not-json\n")); err != nil {
			errCh <- err
		}
	}()

	err = resetSessionCircuitBreakerOnController(cityDir, "session-id", "rig-a/session-a")
	if err == nil {
		t.Fatal("resetSessionCircuitBreakerOnController = nil, want decode error")
	}
	if !strings.Contains(err.Error(), "decoding session circuit reset reply") {
		t.Fatalf("error = %v, want decode context", err)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("controller socket: %v", err)
		}
	default:
	}
}

func writeGenericNamedSessionCityTOML(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".gc"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.gc): %v", err)
	}
	data := []byte(`[workspace]
name = "test-city"

[beads]
provider = "file"

[[agent]]
name = "session-a"
provider = "codex"
start_command = "echo"

[[named_session]]
template = "session-a"
`)
	if err := os.WriteFile(filepath.Join(dir, "city.toml"), data, 0o644); err != nil {
		t.Fatalf("WriteFile(city.toml): %v", err)
	}
}

// TestCmdSessionReset_RollsBackStuckPendingCreate: reset is what an operator
// reaches for when a session is stuck in creating. An in-place restart leaves
// the pending-create claim and the alias in place, so the controller re-enters
// the same failing start; reset must roll the unfinished create back instead,
// release the alias, and say so on the wire.
func TestCmdSessionReset_RollsBackStuckPendingCreate(t *testing.T) {
	t.Setenv("GC_BEADS", "file")
	t.Setenv("GC_SESSION", "fake")

	cityDir := shortSocketTempDir(t, "gc-session-reset-pc-")
	t.Setenv("GC_CITY", cityDir)
	writeGenericNamedSessionCityTOML(t, cityDir)

	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt: %v", err)
	}
	now := time.Now().UTC()
	bead, err := store.Create(beads.Bead{
		Title:  "stuck create",
		Type:   session.BeadType,
		Labels: []string{session.LabelSession, "template:worker"},
		Metadata: map[string]string{
			"alias":                     "sky",
			"template":                  "worker",
			"session_name":              "s-gc-reset-pc-test",
			"state":                     "creating",
			"generation":                "3",
			"instance_token":            "tok-stuck",
			"pending_create_claim":      "true",
			"pending_create_started_at": now.Add(-2 * time.Hour).Format(time.RFC3339),
			"last_woke_at":              now.Add(-time.Hour).Format(time.RFC3339),
		},
	})
	if err != nil {
		t.Fatalf("store.Create(session bead): %v", err)
	}

	startSessionResetTestController(t, cityDir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{"sky"}, "", &stdout, &stderr, true); code != 0 {
		t.Fatalf("cmdSessionReset = %d, want 0; stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `"mode":"rollback"`) {
		t.Fatalf("reset JSON does not report the rollback: %s", stdout.String())
	}

	reloaded, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(reload): %v", err)
	}
	got, err := reloaded.Get(bead.ID)
	if err != nil {
		t.Fatalf("store.Get(%s): %v", bead.ID, err)
	}
	if got.Status != "closed" {
		t.Fatalf("status = %q, want closed: reset left the unfinished create holding its claim (pending_create_claim=%q)", got.Status, got.Metadata["pending_create_claim"])
	}
	if err := session.EnsureAliasAvailable(beadstest.Sessions(reloaded), "sky", ""); err != nil {
		t.Fatalf("alias still held after reset: %v", err)
	}
}

// registerSessionResetTestRuntime registers a single-store runtime for cityDir
// over a store opened at the city, as a real controller registers its runtime:
// the controller socket's session commands answer from that registration.
func registerSessionResetTestRuntime(t *testing.T, cityDir string) {
	t.Helper()
	store, err := openCityStoreAt(cityDir)
	if err != nil {
		t.Fatalf("openCityStoreAt(%s): %v", cityDir, err)
	}
	registerResidencyRoutes(cityDir, nil, func() beads.Store { return store })
	t.Cleanup(func() {
		unregisterResidencyRoutes(cityDir, nil)
		_ = closeBeadStoreHandle(store)
	})
}

// startSessionResetTestController serves the real controller socket for
// cityDir until the test ends, behind a registered runtime.
func startSessionResetTestController(t *testing.T, cityDir string) {
	t.Helper()
	registerSessionResetTestRuntime(t, cityDir)
	lis, err := startControllerSocket(
		cityDir,
		controllerHostingStandalone,
		func() {},
		nil,
		nil,
		make(chan reloadRequest),
		make(chan convergenceRequest, 1),
		newLegacyWake(make(chan struct{}, 1), make(chan struct{}, 1)),
	)
	if err != nil {
		t.Fatalf("startControllerSocket: %v", err)
	}
	t.Cleanup(func() {
		lis.Close()                              //nolint:errcheck
		os.Remove(controllerSocketPath(cityDir)) //nolint:errcheck
	})
}

// TestCmdSessionReset_RefusesUnknownStateRowWithoutWriting: a reset of a row
// in a state the controller skips is refused before any write. It names the
// raw state and the close that releases the row, queues no fresh restart,
// rotates nothing, records no op, and sends the controller nothing past the
// liveness probe: no circuit-breaker reset for the named row and no keyed
// reconcile poke. Kills a reset that queues a restart the controller never
// applies.
func TestCmdSessionReset_RefusesUnknownStateRowWithoutWriting(t *testing.T) {
	h := newCLIOpHarness(t, map[string]string{"GC_OPS_LIFECYCLE": "auto"})
	c := newCLIOpCity(t, h, map[string]string{"state": "future-state", "session_key": "original-key"})

	sockPath := controllerSocketPath(c.dir)
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("Listen(%q): %v", sockPath, err)
	}
	t.Cleanup(func() { os.Remove(sockPath) }) //nolint:errcheck
	commands := make(chan string, 16)
	go func() {
		defer close(commands)
		for {
			conn, err := lis.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 512)
			n, _ := conn.Read(buf)
			cmd := string(buf[:n])
			commands <- cmd
			reply := "ok\n"
			switch {
			case cmd == "ping\n":
				reply = "123\n"
			case strings.HasPrefix(cmd, "session-circuit-reset:"):
				reply = `{"outcome":"ok"}` + "\n"
			}
			conn.Write([]byte(reply)) //nolint:errcheck
			conn.Close()              //nolint:errcheck
		}
	}()

	var stdout, stderr bytes.Buffer
	code := cmdSessionReset([]string{c.bead.ID}, "", &stdout, &stderr, false)
	lis.Close() //nolint:errcheck
	if code != 1 {
		t.Fatalf("cmdSessionReset = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	for _, want := range []string{
		"gc session reset: session " + c.bead.ID + " cannot be reset: ",
		`"future-state"`,
		"gc session close " + c.bead.ID,
	} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr missing %q:\n%s", want, stderr.String())
		}
	}
	var got []string
	for cmd := range commands {
		got = append(got, cmd)
	}
	if len(got) != 2 || got[0] != "ping\n" || got[1] != "poke\n" {
		t.Fatalf("controller commands = %q, want only the ping and poke liveness probe", got)
	}
	if ops := cliOpRows(t, h.opStore); len(ops) != 0 {
		t.Fatalf("op rows = %+v, want none", ops)
	}
	row, err := c.reloadSessions(t).Get(c.bead.ID)
	if err != nil {
		t.Fatalf("Get(%s): %v", c.bead.ID, err)
	}
	for key, want := range map[string]string{
		"state": "future-state", "restart_requested": "", "continuation_reset_pending": "", "session_key": "original-key",
	} {
		if row.Metadata[key] != want {
			t.Errorf("%s = %q, want %q", key, row.Metadata[key], want)
		}
	}
}

// TestCmdSessionReset_ClosedRowIsAnsweredClosedWhateverItsCloseCode: a closed
// row whose state carries a close code the controller does not manage (the
// pool sweep's gc_swept) is answered "session is closed", as any closed row
// is, not refused as a row the controller skips: a close of it does nothing.
// Kills a refusal that sends an operator to close an already-closed row.
func TestCmdSessionReset_ClosedRowIsAnsweredClosedWhateverItsCloseCode(t *testing.T) {
	h := newCLIOpHarness(t, map[string]string{"GC_OPS_LIFECYCLE": "auto"})
	c := newCLIOpCity(t, h, map[string]string{"state": "gc_swept"})
	if err := c.sessions.Close(c.bead.ID); err != nil {
		t.Fatalf("Close(%s): %v", c.bead.ID, err)
	}
	startSessionResetTestController(t, c.dir)

	var stdout, stderr bytes.Buffer
	if code := cmdSessionReset([]string{c.bead.ID}, "", &stdout, &stderr, false); code != 1 {
		t.Fatalf("cmdSessionReset = %d, want 1; stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stderr.String(), "session is closed") || strings.Contains(stderr.String(), "skips it") {
		t.Fatalf("stderr = %q, want the closed answer, not the skipped-state refusal", stderr.String())
	}
}
