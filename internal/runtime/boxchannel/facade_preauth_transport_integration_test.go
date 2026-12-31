//go:build integration

package boxchannel

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// preAuthTransportObserver reports actual server reads and closes, so a TCP
// connect alone cannot masquerade as an accepted, resource-owning peer.
type preAuthTransportObserver struct {
	net.Listener
	reads  chan net.Conn
	closed chan net.Conn
}

func (l *preAuthTransportObserver) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &preAuthTransportConn{Conn: conn, observer: l}, nil
}

type preAuthTransportConn struct {
	net.Conn
	observer            *preAuthTransportObserver
	readOnce, closeOnce sync.Once
}

func (c *preAuthTransportConn) Read(p []byte) (int, error) {
	c.readOnce.Do(func() { c.observer.reads <- c })
	return c.Conn.Read(p)
}

func (c *preAuthTransportConn) Close() error {
	err := c.Conn.Close()
	c.closeOnce.Do(func() { c.observer.closed <- c })
	return err
}

func newPreAuthTransportRig(t *testing.T, deadline time.Duration) (*facadeRig, *preAuthTransportObserver) {
	t.Helper()
	observer := &preAuthTransportObserver{reads: make(chan net.Conn, 4), closed: make(chan net.Conn, 4)}
	rig := newFacadeRigWithClock(t, func(cfg *HubConfig) {
		cfg.HandshakeDeadline, cfg.MaxPreAuth = deadline, 1
	}, nil, func(listener net.Listener) net.Listener {
		observer.Listener = listener
		return observer
	})
	return rig, observer
}

func awaitPreAuthTransportEvent(t *testing.T, event <-chan net.Conn, why string) {
	t.Helper()
	select {
	case <-event:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatalf("server did not report %s", why)
	}
}

// awaitPreAuthTransportSocketsClosed waits for the server to close its side. A
// TLS client reads close_notify before that happens, and a connection keeps its
// slot until its socket closes.
func awaitPreAuthTransportSocketsClosed(t *testing.T, rig *facadeRig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		rig.hub.mu.Lock()
		open := len(rig.hub.conns)
		rig.hub.mu.Unlock()
		if open == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("server still holds %d sockets", open)
		}
	}
}

func dialPreAuthTransportTLS(t *testing.T, rig *facadeRig) (net.Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	dialer := tls.Dialer{Config: facadeClientTLS(t, rig)}
	conn, err := dialer.DialContext(ctx, "tcp", rig.listener.Addr().String())
	if conn != nil {
		t.Cleanup(func() { _ = conn.Close() })
	}
	return conn, err
}

func preAuthTransportPeer(t *testing.T, rig *facadeRig, stage string) net.Conn {
	t.Helper()
	if stage == "upgraded" {
		_, message, _, _, _ := authFixture(t)
		conn, _, _, err := rig.dial(t, message)
		if err != nil {
			t.Fatalf("initial websocket peer at the cap: %v", err)
		}
		return conn.NetConn()
	}
	var conn net.Conn
	var err error
	if stage == "accepted" {
		dialer := net.Dialer{Timeout: testutil.GoroutineRaceTimeout}
		conn, err = dialer.DialContext(t.Context(), "tcp", rig.listener.Addr().String())
	} else {
		conn, err = dialPreAuthTransportTLS(t, rig)
	}
	if err != nil {
		t.Fatalf("initial %s peer at the cap: %v", stage, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if stage == "http-idle" {
		if err := conn.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: probe\r\nConnection: keep-alive\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatalf("ordinary non-upgrade HTTP response: %v", err)
		}
		_, drainErr := io.Copy(io.Discard, response.Body)
		closeErr := response.Body.Close()
		if drainErr != nil || closeErr != nil || response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("ordinary GET did not complete its non-upgrade refusal: status=%d drain=%v close=%v", response.StatusCode, drainErr, closeErr)
		}
		t.Logf("linked Go=%s HTTP=%s status=%d response_close=%t", runtime.Version(), response.Proto, response.StatusCode, response.Close)
	}
	return conn
}

func TestHubPreAuthTransportRefusesOnePeerBeyondTheCap(t *testing.T) {
	for _, stage := range []string{"accepted", "tls", "http-idle", "upgraded"} {
		t.Run(stage, func(t *testing.T) {
			// Keep the first peer inside its declared lifetime while the
			// independent ten-second dial watchdog observes admission.
			rig, observer := newPreAuthTransportRig(t, 3*testutil.GoroutineRaceTimeout)
			preAuthTransportPeer(t, rig, stage)
			awaitPreAuthTransportEvent(t, observer.reads, "the first peer entering server Read")
			second, err := dialPreAuthTransportTLS(t, rig)
			rig.hub.mu.Lock()
			accepted := len(rig.hub.conns)
			rig.hub.mu.Unlock()
			budget := rig.hub.inner.preauth
			budget.mu.Lock()
			websocketSlots := len(budget.active)
			budget.mu.Unlock()
			t.Logf("first_phase=%s max_preauth=1 live_server_tcp=%d websocket_slots=%d", stage, accepted, websocketSlots)
			// A refused HTTP request may close its connection immediately,
			// in which case the capacity is already available to this peer.
			if stage == "http-idle" && err == nil && accepted <= 1 {
				awaitPreAuthTransportEvent(t, observer.closed, "the refused HTTP peer releasing its connection")
				return
			}
			var timeout net.Error
			if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
				if second != nil {
					_ = second.Close()
				}
				t.Fatalf("an unauthenticated %s peer must consume the sole connection slot before a second TLS handshake; accepted=%d error=%v", stage, accepted, err)
			}
		})
	}
}

func TestHubPreAuthTransportClosesIdleHTTPAtTheDeclaredDeadline(t *testing.T) {
	rig, _ := newPreAuthTransportRig(t, 200*time.Millisecond)
	conn := preAuthTransportPeer(t, rig, "http-idle")
	// The deadline is the input under test; this longer observer identifies
	// a missing server deadline without counting a client timeout as a close.
	if err := conn.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	_, err := io.Copy(io.Discard, conn)
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatal("ordinary HTTP keep-alive retained an unauthenticated socket beyond the declared handshake deadline")
	}
	awaitPreAuthTransportSocketsClosed(t, rig)
	preAuthTransportPeer(t, rig, "tls")
}

func TestHubPreAuthTransportDisconnectReturnsCapacity(t *testing.T) {
	rig, observer := newPreAuthTransportRig(t, 3*testutil.GoroutineRaceTimeout)
	conn := preAuthTransportPeer(t, rig, "accepted")
	awaitPreAuthTransportEvent(t, observer.reads, "the accepted peer entering Read")
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	awaitPreAuthTransportEvent(t, observer.closed, "the disconnected peer closing on the server")
	preAuthTransportPeer(t, rig, "tls")
}

func TestHubPreAuthTransportRefusalReturnsCapacity(t *testing.T) {
	rig, observer := newPreAuthTransportRig(t, 3*testutil.GoroutineRaceTimeout)
	_, message, _, _, _ := authFixture(t)
	peer, _, _, err := rig.dial(t, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteMessage(websocket.TextMessage, []byte("{")); err != nil {
		t.Fatal(err)
	}
	if closed := awaitClose(t, peer); closed.Code != authCloseCode {
		t.Fatalf("malformed unauthenticated peer close=%d, want %d", closed.Code, authCloseCode)
	}
	awaitPreAuthTransportEvent(t, observer.closed, "the refused peer closing on the server")
	replacement := rig.handshake(t, message)
	rig.ready(t, message, replacement)
}

func TestHubPreAuthTransportAuthenticationAllowsReconnectAtTheCap(t *testing.T) {
	rig, _ := newPreAuthTransportRig(t, 3*testutil.GoroutineRaceTimeout)
	_, message, _, _, _ := authFixture(t)
	first := rig.handshake(t, message)
	rig.ready(t, message, first)
	replacement := rig.handshake(t, message)
	rig.ready(t, message, replacement)
	if closed := awaitClose(t, first); closed.Code != websocket.CloseNormalClosure {
		t.Fatalf("legitimate reconnect did not supersede the old live peer: close=%d", closed.Code)
	}
}
