//go:build integration

package boxchannel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
	"go.opentelemetry.io/otel/metric"
)

// registrationPause orders the overlap without using elapsed time as evidence.
func registrationPause(t *testing.T) (<-chan struct{}, func(), func()) {
	t.Helper()
	entered, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	t.Cleanup(release)
	return entered, func() { close(entered); <-resume }, release
}

func awaitRegistrationSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("registration did not reach its scheduling barrier")
	}
}

func startRegistrationAction(t *testing.T, release func(), action func() error) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		done <- action()
		close(done)
	}()
	t.Cleanup(func() {
		release()
		select {
		case <-done:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("registration action did not finish after its barrier was released")
		}
	})
	return done
}

func awaitRegistrationAction(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("registration action did not finish")
		return nil
	}
}

// registrationConnection drives the post-auth registration entry point itself,
// so completion is observable. Its socket is real: a replacement closes it.
func registrationConnection(t *testing.T, rig *facadeRig) *hubConnection {
	t.Helper()
	accepted := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{Subprotocols: []string{subprotocol}}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrading registration fixture: %v", err)
			return
		}
		accepted <- conn
	}))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{rig.hub.identity}}
	server.StartTLS()
	t.Cleanup(server.Close)
	clientTLS, err := boxTLSConfig("pinned", rig.hub.pin, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{TLSClientConfig: clientTLS, Subprotocols: []string{subprotocol}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
	peer, response, err := dialer.DialContext(t.Context(), "wss"+strings.TrimPrefix(server.URL, "https"), nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = peer.Close() })
	select {
	case conn := <-accepted:
		connection := &hubConnection{hub: rig.hub.inner, conn: conn, ctx: t.Context(), writer: newConnectionWriter(conn)}
		t.Cleanup(func() { connection.unregister(); _ = conn.Close() })
		return connection
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("registration fixture did not accept its websocket")
		return nil
	}
}

func assertReplacementExec(t *testing.T, rig *facadeRig, message hello, peer *websocket.Conn) {
	t.Helper()
	answered := make(chan error, 1)
	go func() {
		frame, err := readPeerControl(peer)
		if err != nil {
			answered <- err
			return
		}
		if frame.Request == nil || frame.Request.Op != "exec" || len(frame.Request.Args.Argv) != 1 || frame.Request.Args.Argv[0] != "replacement-barrier" {
			answered <- fmt.Errorf("replacement received unexpected frame: %+v", frame)
			return
		}
		answered <- writePeerControl(peer, controlFrame{Response: &response{ID: frame.Request.ID, Out: []byte("replacement")}})
	}()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	result, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"replacement-barrier"}, nil)
	if err != nil || string(result.Stdout) != "replacement" {
		t.Fatalf("completed registration stranded the current replacement: result=%+v err=%v", result, err)
	}
	select {
	case err := <-answered:
		if err != nil {
			t.Fatalf("replacement could not answer its exec: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("replacement did not finish answering its exec")
	}
}

func TestHubRegistrationKeepsReplacementWhilePredecessorCloseBlocks(t *testing.T) {
	rig := newFacadeRig(t, nil)
	_, message, _, _, _ := authFixture(t)
	entered, pause, release := registrationPause(t)
	predecessor := &registeredConnection{session: message.Session, launchID: message.LaunchID, close: func(string) { pause() }}
	if err := rig.hub.registry.add(predecessor); err != nil {
		t.Fatal(err)
	}
	first := registrationConnection(t, rig)
	done := startRegistrationAction(t, release, func() error { return first.registerWith(nil)(message) })
	awaitRegistrationSignal(t, entered)
	// Socket close is outside the state transition: a later replacement must
	// finish even while the predecessor's close is blocked.
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	replacement, err := rig.hub.registry.lookup(message.Session, message.LaunchID)
	if err != nil || replacement == first.registered {
		t.Fatalf("replacement was not registered: %v", err)
	}
	release()
	if err := awaitRegistrationAction(t, done); err != nil && !errors.Is(err, errUnavailable) {
		t.Fatalf("superseded registration returned an unexpected error: %v", err)
	}
	first.unregister() // Retired cleanup must leave the replacement intact.
	if current, err := rig.hub.registry.lookup(message.Session, message.LaunchID); err != nil || current != replacement {
		t.Fatalf("retired registration displaced its replacement: %v", err)
	}
	assertReplacementExec(t, rig, message, peer)
}

type pausedRemovalMeter struct {
	metric.Meter
	pause func()
}

func (m pausedRemovalMeter) Int64UpDownCounter(name string, options ...metric.Int64UpDownCounterOption) (metric.Int64UpDownCounter, error) {
	counter, err := m.Meter.Int64UpDownCounter(name, options...)
	if err != nil || name != "gc.runtime_channel.connections" {
		return counter, err
	}
	return &pausedRemovalCounter{Int64UpDownCounter: counter, pause: m.pause}, nil
}

type pausedRemovalCounter struct {
	metric.Int64UpDownCounter
	once  sync.Once
	pause func()
}

func (c *pausedRemovalCounter) Add(ctx context.Context, delta int64, options ...metric.AddOption) {
	if delta == -1 {
		c.once.Do(c.pause)
	}
	c.Int64UpDownCounter.Add(ctx, delta, options...)
}

func TestHubUnregistrationKeepsReplacementWhileMetricRecordBlocks(t *testing.T) {
	entered, pause, release := registrationPause(t)
	rig := newFacadeRig(t, func(cfg *HubConfig) { cfg.Meter = pausedRemovalMeter{Meter: cfg.Meter, pause: pause} })
	_, message, _, _, _ := authFixture(t)
	first := registrationConnection(t, rig)
	if err := first.registerWith(nil)(message); err != nil {
		t.Fatal(err)
	}
	done := startRegistrationAction(t, release, func() error { first.unregister(); return nil })
	awaitRegistrationSignal(t, entered)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	release()
	if err := awaitRegistrationAction(t, done); err != nil {
		t.Fatal(err)
	}
	assertReplacementExec(t, rig, message, peer)
}

func TestHubRegistrationSurvivesRetentionSweepWhilePredecessorCloseBlocks(t *testing.T) {
	clock := &facadeTestClock{now: time.Unix(1000, 0)}
	rig := newFacadeRigWithClock(t, nil, clock)
	_, message, _, _, _ := authFixture(t)
	rig.hub.dispatcherFor(message.Session) // An idle dispatcher eligible for retention.
	other := message
	other.Session = "mark-idle-session"
	peer := rig.handshake(t, other)
	rig.ready(t, other, peer) // Mark the idle entry at the fake clock's current time.
	clock.advance(2 * rig.config.ReconnectMax)
	entered, pause, release := registrationPause(t)
	predecessor := &registeredConnection{session: message.Session, launchID: message.LaunchID, close: func(string) { pause() }}
	if err := rig.hub.registry.add(predecessor); err != nil {
		t.Fatal(err)
	}
	first := registrationConnection(t, rig)
	done := startRegistrationAction(t, release, func() error { return first.registerWith(nil)(message) })
	awaitRegistrationSignal(t, entered)
	other.Session = "sweep-idle-session"
	peer = rig.handshake(t, other)
	rig.ready(t, other, peer)
	release()
	if err := awaitRegistrationAction(t, done); err != nil {
		t.Fatal(err)
	}
	rig.hub.mu.Lock()
	entry := rig.hub.calls[message.Session]
	rig.hub.mu.Unlock()
	if entry == nil {
		t.Fatal("completed registration installed into a dispatcher removed by retention sweep")
	}
	if _, idle := entry.calls.state(); idle {
		t.Fatal("completed registration left its retained dispatcher idle")
	}
}
