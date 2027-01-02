//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

type facadeRig struct {
	hub      *Hub
	config   HubConfig
	listener net.Listener
	stop     context.CancelFunc
	done     <-chan error
}

func newFacadeRig(t *testing.T, mutate func(*HubConfig)) *facadeRig {
	t.Helper()
	return newFacadeRigWithClock(t, mutate, nil)
}

func newFacadeRigWithClock(t *testing.T, mutate func(*HubConfig), testClock clock.Clock, wrap ...func(net.Listener) net.Listener) *facadeRig {
	t.Helper()
	return newFacadeRigPrepared(t, mutate, func(hub *Hub) {
		if testClock != nil {
			hub.clock = testClock
		}
	}, wrap...)
}

// newFacadeRigPrepared hands the hub to prepare before it starts serving.
func newFacadeRigPrepared(t *testing.T, mutate func(*HubConfig), prepare func(*Hub), wrap ...func(net.Listener) net.Listener) *facadeRig {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	for _, wrapper := range wrap {
		listener = wrapper(listener)
	}
	t.Cleanup(func() { _ = listener.Close() })
	cfg := facadeConfig(t)
	cfg.Endpoint = "wss://" + listener.Addr().String()
	if mutate != nil {
		mutate(&cfg)
	}
	hub, err := NewHub(cfg)
	if err != nil || hub == nil {
		t.Fatalf("constructing the approved facade: %v", err)
	}
	prepare(hub)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- hub.Serve(ctx, listener)
		close(done)
	}()
	rig := &facadeRig{hub: hub, config: cfg, listener: listener, stop: stop, done: done}
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve on its canceled city context = %v, want nil", err)
			}
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("Serve left accepted connections or handlers alive")
		}
	})
	return rig
}

func (r *facadeRig) dial(t *testing.T, message hello) (*websocket.Conn, []byte, *http.Response, error) {
	t.Helper()
	data, err := r.hub.BoxSecretData(message.Session, message.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(string(data["launch_key"]))
	if err != nil {
		t.Fatal(err)
	}
	pin, err := hex.DecodeString(string(data["tls_pin"]))
	if err != nil {
		t.Fatal(err)
	}
	clientTLS, err := boxTLSConfig("pinned", pin, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	dialer := websocket.Dialer{TLSClientConfig: clientTLS, Subprotocols: []string{subprotocol}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
	connection, response, dialErr := dialer.DialContext(t.Context(), r.config.Endpoint, nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if connection != nil {
		t.Cleanup(func() { _ = connection.Close() })
		for _, set := range []func(time.Time) error{connection.SetReadDeadline, connection.SetWriteDeadline} {
			if err := set(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return connection, key, response, dialErr
}

// handshake leaves the protocol answer under the test's control.
func (r *facadeRig) handshake(t *testing.T, message hello) *websocket.Conn {
	t.Helper()
	connection, key, _, err := r.dial(t, message)
	if err != nil {
		t.Fatal(err)
	}
	r.prove(t, connection, key, message)
	return connection
}

func (r *facadeRig) prove(t *testing.T, connection *websocket.Conn, key []byte, message hello) {
	t.Helper()
	if err := writePeerControl(connection, controlFrame{Hello: &message}); err != nil {
		t.Fatal(err)
	}
	challenge, err := readPeerControl(connection)
	if err != nil || challenge.HubProof == nil {
		t.Fatalf("hub challenge = %+v, %v", challenge, err)
	}
	tlsConnection, ok := connection.NetConn().(*tls.Conn)
	if !ok {
		t.Fatal("websocket lost its TLS connection")
	}
	state := tlsConnection.ConnectionState()
	exporter, err := state.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(challenge.HubProof.ProofH, referenceProof(key, "hub", message.NonceB, challenge.HubProof.NonceH, exporter)) {
		t.Fatal("facade hub proof is not bound to the served TLS identity")
	}
	proof := referenceProof(key, "box", challenge.HubProof.NonceH, message.NonceB, exporter)
	if err := writePeerControl(connection, controlFrame{BoxProof: &boxProof{ProofB: proof}}); err != nil {
		t.Fatal(err)
	}
	negotiation, err := readPeerControl(connection)
	if err != nil || negotiation.Request == nil || negotiation.Request.Op != "protocol" {
		t.Fatalf("post-auth protocol request = %+v, %v", negotiation, err)
	}
}

func (r *facadeRig) ready(t *testing.T, message hello, connection *websocket.Conn) {
	t.Helper()
	answer := responseFrameForNegotiation(protocolRequestID)
	if err := writePeerControl(connection, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	if err := r.hub.WaitReady(ctx, message.Session, message.LaunchID); err != nil {
		t.Fatalf("authenticated proc.exec peer is not ready: %v", err)
	}
}

func TestHubFacadeExecPreservesBytesAndNonzeroExit(t *testing.T) {
	var reads atomic.Int32
	rig := newFacadeRig(t, func(cfg *HubConfig) {
		cfg.VerifyPod = func(context.Context, string, string, string) (bool, error) {
			reads.Add(1)
			return true, nil
		}
	})
	_, message, _, _, _ := authFixture(t)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	if _, err := rig.hub.BoxSecretData(message.Session, message.LaunchID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	argv, input := []string{"sample", "quoted ' value\n--", "\x00雪", "\ufffd"}, []byte("stdin\x00\xff")
	type outcome struct {
		result ExecResult
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, argv, input)
		done <- outcome{result: result, err: err}
	}()
	frame, err := readPeerControl(peer)
	if err != nil || frame.Request == nil || frame.Request.Op != "exec" {
		t.Fatalf("wire exec = %+v, %v", frame, err)
	}
	if !slices.Equal(frame.Request.Args.Argv, argv) || !bytes.Equal(frame.Request.Args.Stdin, input) {
		t.Fatal("facade changed argv or stdin")
	}
	answer := response{ID: frame.Request.ID, Exit: 7, Out: []byte("out\x00\xff"), Err: []byte("err\x00\xfe")}
	if err := writePeerControl(peer, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-done:
		if got.err != nil || got.result.Exit != 7 || !bytes.Equal(got.result.Stdout, answer.Out) || !bytes.Equal(got.result.Stderr, answer.Err) {
			t.Fatalf("nonzero command result = %+v, %v", got.result, got.err)
		}
	case <-ctx.Done():
		t.Fatal("facade exec did not finish")
	}
	if reads.Load() != 1 {
		t.Errorf("WaitReady, Exec or BoxSecretData reverified an admitted hello: %d reads", reads.Load())
	}
}

func TestHubFacadeRelaunchWaitsForItsOwnDeclaration(t *testing.T) {
	rig := newFacadeRig(t, nil)
	_, first, _, _, _ := authFixture(t)
	peerA := rig.handshake(t, first)
	rig.ready(t, first, peerA)
	second := first
	second.LaunchID, second.PodUID = strings.Repeat("ab", 16), "replacement-uid"
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ready := make(chan error, 1)
	go func() { ready <- rig.hub.WaitReady(ctx, second.Session, second.LaunchID) }()
	peerB := rig.handshake(t, second)
	select {
	case err := <-ready:
		t.Fatalf("new launch borrowed the prior declaration or refused to wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	var err error
	select {
	case err = <-ready:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("WaitReady ignored cancellation")
	}
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "connected") || !strings.Contains(err.Error(), "proc.exec") {
		t.Fatalf("new launch borrowed the old declaration or lost its stage: %v", err)
	}
	callCtx, stopCall := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer stopCall()
	if _, err := rig.hub.Exec(callCtx, second.Session, second.LaunchID, []string{"must-not-send"}, nil); err == nil || callCtx.Err() != nil {
		t.Fatalf("Exec accepted or waited for an undeclared launch: %v", err)
	}
	rig.ready(t, second, peerB)
}

func TestHubFacadeExecRefusesInvalidPayloadBeforeWriting(t *testing.T) {
	for _, tc := range []struct {
		name     string
		canceled bool
		argv     []string
		stdin    []byte
		want     string
		invalid  string
	}{
		{name: "nil argv", want: "non-empty argv"},
		{name: "empty argv", argv: []string{}, want: "non-empty argv"},
		{name: "canceled", canceled: true, argv: []string{"private-canceled-command"}},
		{name: "serialized limit", argv: []string{"private-oversized-command"}, stdin: bytes.Repeat([]byte{0x37}, maxControlBytes), want: "1048576"},
		{name: "invalid UTF-8 ff", argv: []string{"private-invalid-ff", "\xff"}, want: "valid UTF-8", invalid: "\xff"},
		{name: "invalid UTF-8 continuation", argv: []string{"private-invalid-continuation", "\x80"}, want: "valid UTF-8", invalid: "\x80"},
		{name: "invalid UTF-8 truncated", argv: []string{"private-invalid-truncated", "\xe2\x82"}, want: "valid UTF-8", invalid: "\xe2\x82"},
		{name: "invalid UTF-8 overlong", argv: []string{"private-invalid-overlong", "\xc0\xaf"}, want: "valid UTF-8", invalid: "\xc0\xaf"},
		{name: "invalid UTF-8 surrogate", argv: []string{"private-invalid-surrogate", "\xed\xa0\x80"}, want: "valid UTF-8", invalid: "\xed\xa0\x80"},
		{name: "invalid UTF-8 argv zero", argv: []string{"\xff", "private-invalid-argv-zero"}, want: "valid UTF-8", invalid: "\xff"},
		{name: "invalid UTF-8 last argv", argv: []string{"private-invalid-last", "valid", "\xff"}, want: "valid UTF-8", invalid: "\xff"},
		{name: "empty command before invalid UTF-8", argv: []string{"", "private-empty-command", "\xff"}, want: "non-empty argv", invalid: "\xff"},
		{name: "invalid UTF-8 before canceled", canceled: true, argv: []string{"private-invalid-canceled", "\xff"}, want: "valid UTF-8", invalid: "\xff"},
		{name: "invalid UTF-8 before serialized limit", argv: []string{"private-invalid-oversized", strings.Repeat("\xff", maxControlBytes+1)}, want: "valid UTF-8", invalid: "\xff"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rig := newFacadeRig(t, nil)
			_, message, _, _, _ := authFixture(t)
			peer := rig.handshake(t, message)
			rig.ready(t, message, peer)
			localCtx, cancelLocal := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
			defer cancelLocal()
			if tc.canceled {
				cancelLocal()
			}
			_, err := rig.hub.Exec(localCtx, message.Session, message.LaunchID, tc.argv, tc.stdin)
			if err == nil || strings.Contains(err.Error(), "private-") {
				t.Fatalf("invalid local exec was accepted or leaked payload: %v", err)
			}
			if tc.want != "" && !strings.Contains(err.Error(), tc.want) {
				t.Errorf("local refusal = %v; want %q", err, tc.want)
			}
			for _, octet := range []byte(tc.invalid) {
				if strings.IndexByte(err.Error(), octet) >= 0 {
					t.Error("local refusal leaked an invalid argv byte")
				}
			}
			if !tc.canceled && localCtx.Err() != nil {
				t.Error("invalid local call waited for a peer instead of being refused locally")
			}
			if tc.name == "canceled" && !errors.Is(err, context.Canceled) {
				t.Errorf("already-canceled call = %v", err)
			}

			ctx, stop := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
			defer stop()
			done := make(chan error, 1)
			go func() {
				_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"barrier"}, nil)
				done <- err
			}()
			frame, err := readPeerControl(peer)
			if err != nil || frame.Request == nil || !slices.Equal(frame.Request.Args.Argv, []string{"barrier"}) {
				t.Fatalf("invalid local payload reached the wire before the barrier: %+v, %v", frame, err)
			}
			answer := response{ID: frame.Request.ID}
			if err := writePeerControl(peer, controlFrame{Response: &answer}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-ctx.Done():
				t.Fatal("local refusals poisoned the usable connection")
			}
		})
	}
}

func TestHubFacadeHandshakeDeadlineBoundsPodLookup(t *testing.T) {
	var reads atomic.Int32
	entered := make(chan struct{}, 1)
	rig := newFacadeRig(t, func(cfg *HubConfig) {
		cfg.HandshakeDeadline, cfg.MaxPreAuth = 100*time.Millisecond, 1
		cfg.VerifyPod = func(ctx context.Context, _, _, _ string) (bool, error) {
			if reads.Add(1) > 1 {
				return true, nil
			}
			entered <- struct{}{}
			<-ctx.Done()
			return false, ctx.Err()
		}
	})
	_, message, _, _, _ := authFixture(t)
	peer, _, _, err := rig.dial(t, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePeerControl(peer, controlFrame{Hello: &message}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("hello did not reach its direct pod lookup")
	}
	if close := awaitClose(t, peer); close.Code != websocket.ClosePolicyViolation {
		t.Fatalf("deadline-bounded GET close = %#v, want 1008", close)
	}
	if reads.Load() != 1 {
		t.Errorf("hung GET was retried: %d reads", reads.Load())
	}
	_ = peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		next, key, response, err := rig.dial(t, message)
		if err == nil {
			rig.prove(t, next, key, message)
			rig.ready(t, message, next)
			break
		}
		// While the old slot is held, the facade closes a peer above the cap
		// at accept: a prompt transport error with no HTTP response.
		var timeout net.Error
		stalled := errors.As(err, &timeout) && timeout.Timeout()
		if stalled || response != nil && response.StatusCode != http.StatusServiceUnavailable {
			t.Fatalf("next connection failed instead of waiting for the old slot: %v", err)
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatal("timed-out verifier retained its only pre-auth slot")
		}
	}
	if reads.Load() != 2 {
		t.Errorf("two candidate hellos performed %d verifications, want two", reads.Load())
	}
}

func TestHubFacadeStopDuringPodLookupClosesThePeer(t *testing.T) {
	entered, release := make(chan struct{}, 1), make(chan struct{})
	rig := newFacadeRig(t, func(cfg *HubConfig) {
		cfg.VerifyPod = func(ctx context.Context, _, _, _ string) (bool, error) {
			entered <- struct{}{}
			select {
			case <-release:
				return true, nil
			case <-ctx.Done():
				return false, ctx.Err()
			}
		}
	})
	_, message, _, _, _ := authFixture(t)
	peer, _, _, err := rig.dial(t, message)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePeerControl(peer, controlFrame{Hello: &message}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("hello did not reach the verifier")
	}
	rig.stop()
	close(release)
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("Serve did not join its in-flight verifier/connection handler")
	}
	if _, _, err := peer.ReadMessage(); err == nil {
		t.Fatal("a stopping hub admitted the peer after the GET returned")
	}
	callCtx, cancelCall := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancelCall()
	if err := rig.hub.WaitReady(callCtx, message.Session, message.LaunchID); err == nil || callCtx.Err() != nil {
		t.Fatalf("stopped hub waited or reported ready: %v", err)
	}
	if _, err := rig.hub.Exec(callCtx, message.Session, message.LaunchID, []string{"must-not-send"}, nil); err == nil || callCtx.Err() != nil {
		t.Fatalf("stopped hub waited or accepted exec: %v", err)
	}
	rebound, err := net.Listen("tcp", rig.listener.Addr().String())
	if err != nil {
		t.Fatalf("Serve returned while retaining the city port: %v", err)
	}
	_ = rebound.Close()
}

func TestHubPreAuthUpgradeHandsDeadlinesToTheWebsocket(t *testing.T) {
	rig := newFacadeRig(t, nil)
	_, message, _, _, _ := authFixture(t)
	if _, _, _, err := rig.dial(t, message); err != nil {
		t.Fatal(err)
	}
	rig.hub.mu.Lock()
	defer rig.hub.mu.Unlock()
	if len(rig.hub.conns) != 1 {
		t.Fatalf("accepted connections = %d, want the upgraded one", len(rig.hub.conns))
	}
	for conn := range rig.hub.conns {
		conn.mu.Lock()
		upgraded := conn.upgraded
		conn.mu.Unlock()
		if !upgraded {
			t.Fatal("the upgraded connection still cuts its websocket's write deadlines to the pre-upgrade phase")
		}
	}
}

func TestHubPreAuthReadingPeerStillGetsCloseNotifyAtTheDeadline(t *testing.T) {
	rig, _ := newPreAuthTransportRig(t, preAuthPhaseDeadline)
	peer := preAuthTransportPeer(t, rig, "tls")
	if err := peer.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	// The hub owes a peer that asked nothing one more record: close_notify.
	// crypto/tls takes a bare close between records for a clean end, so read
	// beneath it.
	data, err := io.ReadAll(peer.(*tls.Conn).NetConn())
	if err != nil {
		t.Fatalf("reading until the hub closes: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("the hub closed a peer that still reads without sending close_notify")
	}
}

// phaseDeadlines is a socket that notes each write deadline the hub hands it,
// before closing it, that ends more than a phase after the phase began.
type phaseDeadlines struct {
	net.Conn
	closed chan struct{}
	once   sync.Once

	mu            sync.Mutex // guards the fields below
	done          bool
	reads, began  time.Time // the phase's read deadline and when it was set
	writes        int
	pastThePhases []time.Duration
}

func (c *phaseDeadlines) SetReadDeadline(t time.Time) error {
	c.mu.Lock()
	if now := time.Now(); t.After(now) && !t.Equal(c.reads) {
		c.reads, c.began = t, now
	}
	c.mu.Unlock()
	return c.Conn.SetReadDeadline(t)
}

func (c *phaseDeadlines) SetWriteDeadline(t time.Time) error {
	c.mu.Lock()
	if !c.done && !t.IsZero() {
		c.writes++
		if over := t.Sub(c.began) - preAuthPhaseDeadline; over > 0 {
			c.pastThePhases = append(c.pastThePhases, over)
		}
	}
	c.mu.Unlock()
	return c.Conn.SetWriteDeadline(t)
}

func (c *phaseDeadlines) Close() error {
	c.mu.Lock()
	c.done = true
	c.mu.Unlock()
	err := c.Conn.Close()
	c.once.Do(func() { close(c.closed) })
	return err
}

func TestHubPreAuthNoWriteDeadlineOutlivesItsPhase(t *testing.T) {
	const request = "GET / HTTP/1.1\r\nHost: probe\r\n\r\n"
	for _, tc := range []struct {
		name, request string
		readsOneByte  bool
	}{
		{name: "silent"},
		{name: "unread response", request: request},
		{name: "slow TLS response", request: request, readsOneByte: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server, client := net.Pipe()
			t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
			raw := &phaseDeadlines{Conn: server, closed: make(chan struct{})}
			armed, writes := make(chan struct{}), make(chan int, 4)
			rig := newFacadeRigWithClock(t, func(cfg *HubConfig) {
				cfg.HandshakeDeadline, cfg.MaxPreAuth = preAuthPhaseDeadline, 1
			}, nil, func(listener net.Listener) net.Listener {
				return &preAuthPhaseListener{Listener: listener, first: &preAuthPhaseWriteConn{Conn: raw, armed: armed, writes: writes}}
			})
			peer := tls.Client(client, facadeClientTLS(t, rig))
			if err := peer.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
				t.Fatal(err)
			}
			if err := peer.Handshake(); err != nil {
				t.Fatal(err)
			}
			started := time.Now()
			close(armed)
			if tc.request != "" {
				if _, err := io.WriteString(peer, tc.request); err != nil {
					t.Fatal(err)
				}
			}
			if tc.readsOneByte {
				select {
				case <-writes:
				case <-time.After(testutil.GoroutineRaceTimeout):
					t.Fatal("server never attempted the TLS response write")
				}
				var first [1]byte
				if _, err := client.Read(first[:]); err != nil {
					t.Fatal(err)
				}
			}
			select {
			case <-raw.closed:
			case <-time.After(preAuthPhaseCloseBound):
				t.Fatalf("server did not close the socket within %s", preAuthPhaseCloseBound)
			}
			t.Logf("raw_close=%s after_TLS_handshake product_deadline=%s", time.Since(started), preAuthPhaseDeadline)
			raw.mu.Lock()
			defer raw.mu.Unlock()
			if raw.writes == 0 {
				t.Fatal("the hub set no write deadline before closing")
			}
			if len(raw.pastThePhases) != 0 {
				t.Fatalf("write deadlines ending after their phase, by: %v", raw.pastThePhases)
			}
		})
	}
}
