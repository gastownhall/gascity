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

// These are the product deadline and its asserted closure bound, rather than
// setup watchdogs. A missing guard must fail before cleanup closes either peer.
const (
	preAuthPhaseDeadline   = time.Second
	preAuthPhaseCloseBound = 3 * time.Second
)

func assertPreAuthPhaseSlot(t *testing.T, rig *facadeRig, want int) {
	t.Helper()
	rig.hub.peers.mu.Lock()
	got := len(rig.hub.peers.active)
	rig.hub.peers.mu.Unlock()
	if got != want {
		t.Fatalf("MaxPreAuth=1: occupied slots = %d, want %d", got, want)
	}
}

func assertPreAuthPhaseClosedAndReusable(t *testing.T, rig *facadeRig, observer *preAuthTransportObserver, started time.Time) {
	t.Helper()
	remaining := preAuthPhaseCloseBound - time.Since(started)
	if remaining <= 0 {
		t.Fatal("pre-auth phase exceeded its declared server-close bound")
	}
	select {
	case <-observer.closed:
	case <-time.After(remaining):
		t.Fatalf("server did not close the pre-auth phase within %s (deadline %s); client is still open", preAuthPhaseCloseBound, preAuthPhaseDeadline)
	}
	awaitPreAuthTransportSocketsClosed(t, rig)
	assertPreAuthPhaseSlot(t, rig, 0)
	elapsed := time.Since(started)
	if _, err := dialPreAuthTransportTLS(t, rig); err != nil {
		t.Fatalf("server-closed phase did not return the sole slot for a fresh TLS peer: %v", err)
	}
	assertPreAuthPhaseSlot(t, rig, 1)
	t.Logf("server_close=%s declared_bound=%s product_deadline=%s slots_after_close=0 fresh_TLS_slots=1", elapsed, preAuthPhaseCloseBound, preAuthPhaseDeadline)
}

func TestHubPreAuthCompleteHeadersWithStalledBody(t *testing.T) {
	rig, observer := newPreAuthTransportRig(t, preAuthPhaseDeadline)
	peer := preAuthTransportPeer(t, rig, "tls")
	assertPreAuthPhaseSlot(t, rig, 1)
	if err := peer.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	// The full headers reach the real HTTP server. The small declared body is
	// deliberately absent, so completing/refusing this request must not wait
	// indefinitely while net/http drains it. The peer actively reads responses.
	if _, err := io.WriteString(peer, "POST / HTTP/1.1\r\nHost: probe\r\nConnection: keep-alive\r\nContent-Length: 8\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	drained := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, peer); drained <- err }()
	assertPreAuthPhaseClosedAndReusable(t, rig, observer, started)
	select {
	case err := <-drained:
		var timeout net.Error
		if errors.As(err, &timeout) && timeout.Timeout() {
			t.Fatalf("stalled-body peer saw its own read timeout instead of server closure: %v", err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("stalled-body reader did not observe the server-closed connection")
	}
}

// preAuthPhaseListener puts its first peer on a real, unbuffered net.Conn.
// Following accepts use the real TCP listener, including the slot-reuse proof.
// Unlike a TCP send buffer, this transport cannot absorb the entire small HTTP
// refusal when the client deliberately stops reading the server's TLS writes.
type preAuthPhaseListener struct {
	net.Listener
	first net.Conn
	once  sync.Once
}

func (l *preAuthPhaseListener) Accept() (net.Conn, error) {
	var first net.Conn
	l.once.Do(func() { first = l.first })
	if first != nil {
		return first, nil
	}
	return l.Listener.Accept()
}

type preAuthPhaseWriteConn struct {
	net.Conn
	armed  <-chan struct{}
	writes chan<- int
}

func (c *preAuthPhaseWriteConn) Write(p []byte) (int, error) {
	select {
	case <-c.armed:
		select {
		case c.writes <- len(p):
		default:
		}
	default:
	}
	return c.Conn.Write(p)
}

func preAuthPhaseTLSOnlyPeer(t *testing.T) (*facadeRig, *preAuthTransportObserver, *tls.Conn, net.Conn, <-chan int) {
	t.Helper()
	serverPipe, clientPipe := net.Pipe()
	t.Cleanup(func() { _ = serverPipe.Close(); _ = clientPipe.Close() })
	armed := make(chan struct{})
	writes := make(chan int, 4)
	observer := &preAuthTransportObserver{reads: make(chan net.Conn, 4), closed: make(chan net.Conn, 4)}
	rig := newFacadeRigWithClock(t, func(cfg *HubConfig) {
		cfg.HandshakeDeadline, cfg.MaxPreAuth = preAuthPhaseDeadline, 1
	}, nil, func(listener net.Listener) net.Listener {
		observer.Listener = &preAuthPhaseListener{Listener: listener, first: &preAuthPhaseWriteConn{Conn: serverPipe, armed: armed, writes: writes}}
		return observer
	})
	peer := tls.Client(clientPipe, facadeClientTLS(t, rig))
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	if err := peer.HandshakeContext(ctx); err != nil {
		t.Fatalf("real TLS setup before response backpressure: %v", err)
	}
	if err := peer.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	assertPreAuthPhaseSlot(t, rig, 1)
	close(armed)
	return rig, observer, peer, clientPipe, writes
}

func preAuthPhaseBlockedWriter(t *testing.T) (*facadeRig, *preAuthTransportObserver, net.Conn, <-chan int) {
	t.Helper()
	rig, observer, peer, rawPeer, writes := preAuthPhaseTLSOnlyPeer(t)
	if _, err := io.WriteString(peer, "GET / HTTP/1.1\r\nHost: probe\r\nConnection: keep-alive\r\n\r\n"); err != nil {
		t.Fatalf("complete HTTP request after TLS setup: %v", err)
	}
	return rig, observer, rawPeer, writes
}

func TestHubPreAuthSilentNonReadingPeerAfterTLS(t *testing.T) {
	rig, observer, _, _, writes := preAuthPhaseTLSOnlyPeer(t)
	started := time.Now()
	t.Logf("normal_TLS_complete=true HTTP_request_bytes=0 client_read_bytes_after_TLS=0 initial_slots=1 linked_Go=%s", runtime.Version())
	// This diagnostic runs before the rig or either peer is cleaned up. A
	// corrected server may close without a TLS write, so observing a write is
	// evidence of backpressure, rather than a prerequisite for a passing close.
	t.Cleanup(func() {
		rig.hub.peers.mu.Lock()
		slots := len(rig.hub.peers.active)
		rig.hub.peers.mu.Unlock()
		select {
		case size := <-writes:
			t.Logf("before_client_cleanup elapsed=%s server_post_TLS_write_bytes=%d occupied_slots=%d", time.Since(started), size, slots)
		default:
			t.Logf("before_client_cleanup elapsed=%s no_post_TLS_write_observed occupied_slots=%d", time.Since(started), slots)
		}
	})
	// Send no HTTP bytes and perform no read after the normal TLS handshake.
	// The shared assertion requires actual raw Close, then slot zero and a
	// fresh ordinary TCP/TLS peer taking the same sole slot, inside the bound.
	assertPreAuthPhaseClosedAndReusable(t, rig, observer, started)
}

func TestHubPreAuthResponseWriteToNonReadingPeer(t *testing.T) {
	rig, observer, _, writes := preAuthPhaseBlockedWriter(t)
	started := time.Now()
	select {
	case size := <-writes:
		t.Logf("server_response_write_bytes=%d client_read_bytes=0", size)
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("server never attempted the HTTP response write")
	}
	assertPreAuthPhaseClosedAndReusable(t, rig, observer, started)
}

func TestHubPreAuthSlowTLSResponseWrite(t *testing.T) {
	rig, observer, rawPeer, writes := preAuthPhaseBlockedWriter(t)
	started := time.Now()
	select {
	case size := <-writes:
		if size <= 1 {
			t.Fatalf("TLS response write has no remaining bytes to stall: %d", size)
		}
		t.Logf("server_TLS_write_bytes=%d client_read_bytes=1", size)
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("server never attempted the TLS response write")
	}
	// TLS setup is complete. Read one opaque wire byte, then stop: the real
	// TLS application-record Write remains incomplete, rather than only the
	// HTTP handler or a handshake-read deadline being stalled.
	var first [1]byte
	if n, err := rawPeer.Read(first[:]); err != nil || n != 1 {
		t.Fatalf("client did not partially consume the TLS response write: n=%d err=%v", n, err)
	}
	assertPreAuthPhaseClosedAndReusable(t, rig, observer, started)
}

func TestHubPreAuthDoesNotServeSecondHTTPRequest(t *testing.T) {
	rig, observer := newPreAuthTransportRig(t, preAuthPhaseDeadline)
	peer := preAuthTransportPeer(t, rig, "tls")
	assertPreAuthPhaseSlot(t, rig, 1)
	if err := peer.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	request := "GET / HTTP/1.1\r\nHost: probe\r\nConnection: keep-alive\r\n\r\n"
	if _, err := io.WriteString(peer, request+request); err != nil {
		t.Fatalf("pipelined first and second HTTP requests: %v", err)
	}
	reader := bufio.NewReader(peer)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("first ordinary HTTP refusal: %v", err)
	}
	if response.StatusCode != http.StatusBadRequest && response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("first non-upgrade request was not refused: %d", response.StatusCode)
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if prefix, err := reader.Peek(1); err != io.EOF {
		t.Fatalf("second request was served or connection stayed open: next_response_prefix=%q err=%v, want server EOF", prefix, err)
	}
	assertPreAuthPhaseClosedAndReusable(t, rig, observer, started)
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
