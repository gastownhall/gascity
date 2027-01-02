//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

type boxPeer struct {
	connection *websocket.Conn
	hello      hello
}

// The reference hub verifies proofs independently, over a real TLS connection.
// Its only requests are protocol and exec, the two operations already in P2.
func boxPeerServer(t *testing.T, key []byte, tamperProof bool) (*httptest.Server, <-chan boxPeer, <-chan error) {
	t.Helper()
	cert, _, _ := channelTLSIdentity(t, false)
	return boxPeerServerWithIdentity(t, key, tamperProof, cert, nil)
}

func boxPeerServerWithIdentity(t *testing.T, key []byte, tamperProof bool, cert tls.Certificate, listener net.Listener) (*httptest.Server, <-chan boxPeer, <-chan error) {
	t.Helper()
	peers, failures := make(chan boxPeer, 4), make(chan error, 4)
	upgrader := websocket.Upgrader{Subprotocols: []string{"gc-box.v1"}}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connection, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			failures <- err
			return
		}
		// The test owns the hijacked websocket after this handler returns.
		if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
			failures <- err
			_ = connection.Close()
			return
		}
		message, err := readPeerControl(connection)
		if err != nil {
			failures <- fmt.Errorf("reading box hello: %w", err)
			_ = connection.Close()
			return
		}
		if message.Hello == nil {
			failures <- errors.New("box did not start with hello")
			_ = connection.Close()
			return
		}
		tlsConnection, ok := connection.NetConn().(*tls.Conn)
		if !ok {
			failures <- errors.New("box peer is not TLS")
			_ = connection.Close()
			return
		}
		state := tlsConnection.ConnectionState()
		exporter, err := state.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
		if err != nil {
			failures <- err
			_ = connection.Close()
			return
		}
		nonce := bytes.Repeat([]byte{37}, 32)
		proof := referenceProof(key, "hub", message.Hello.NonceB, nonce, exporter)
		if tamperProof {
			proof[0] ^= 1
		}
		if err := writePeerControl(connection, controlFrame{HubProof: &hubProof{NonceH: nonce, ProofH: proof}}); err != nil {
			failures <- err
			_ = connection.Close()
			return
		}
		if !tamperProof {
			answer, err := readPeerControl(connection)
			if err != nil {
				failures <- fmt.Errorf("reading box proof: %w", err)
				_ = connection.Close()
				return
			}
			if answer.BoxProof == nil || !bytes.Equal(answer.BoxProof.ProofB, referenceProof(key, "box", nonce, message.Hello.NonceB, exporter)) {
				failures <- errors.New("box proof not bound to this TLS session")
				_ = connection.Close()
				return
			}
		}
		peers <- boxPeer{connection: connection, hello: *message.Hello}
	}))
	if listener != nil {
		_ = server.Listener.Close()
		server.Listener = listener
	}
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return server, peers, failures
}

func TestBoxReconnectsAfterHubRestartWithPersistedIdentity(t *testing.T) {
	masterPath, identityDir := t.TempDir()+"/master", t.TempDir()+"/tls"
	master, err := loadOrCreateMasterKey(masterPath)
	if err != nil {
		t.Fatal(err)
	}
	certificate, err := loadTLSIdentity(identityDir, "pinned", "", "")
	if err != nil {
		t.Fatal(err)
	}
	pin := identityPin(t, certificate)
	_, message, _, _, _ := authFixture(t)
	key, err := deriveLaunchKey(master, message.Session, message.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	firstServer, peers, failures := boxPeerServerWithIdentity(t, key, false, certificate, nil)
	address := firstServer.Listener.Addr().String()
	ctx, _, done, waits, release := startBoxLoop(t, firstServer, key, func(_ context.Context, _ execArgs) (execResult, error) {
		return execResult{Out: []byte("after-restart")}, nil
	})
	first := awaitBoxPeer(ctx, t, peers, failures, done)
	_ = first.connection.Close()
	firstServer.Close()
	select {
	case <-waits:
	case <-ctx.Done():
		t.Fatal("hub shutdown did not schedule reconnect")
	}
	restartedMaster, err := loadOrCreateMasterKey(masterPath)
	if err != nil || !bytes.Equal(master, restartedMaster) {
		t.Fatalf("master identity did not survive hub restart: %v", err)
	}
	restartedCertificate, err := loadTLSIdentity(identityDir, "pinned", "", "")
	if err != nil || !bytes.Equal(pin, identityPin(t, restartedCertificate)) {
		t.Fatalf("TLS identity did not survive hub restart: %v", err)
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatalf("restart owned hub listener: %v", err)
	}
	_, peers, failures = boxPeerServerWithIdentity(t, key, false, restartedCertificate, listener)
	select {
	case release <- struct{}{}:
	case <-ctx.Done():
		t.Fatal("box stopped during hub restart")
	}
	second := awaitBoxPeer(ctx, t, peers, failures, done)
	if first.hello.BootID == "" || first.hello.BootID != second.hello.BootID {
		t.Fatal("hub restart changed the still-running box's boot identity")
	}
	if err := writePeerControl(second.connection, controlFrame{Request: &request{ID: 99, Op: "exec", Args: execArgs{Argv: []string{"after-hub-restart"}}}}); err != nil {
		t.Fatal(err)
	}
	answer, err := readPeerControl(second.connection)
	if err != nil || answer.Response == nil || answer.Response.ID != 99 || string(answer.Response.Out) != "after-restart" {
		t.Fatalf("exec after persisted-identity hub restart: %+v %v", answer, err)
	}
}

func readPeerControl(connection *websocket.Conn) (controlFrame, error) {
	kind, wire, err := connection.ReadMessage()
	if err != nil {
		return controlFrame{}, err
	}
	if kind != websocket.TextMessage {
		return controlFrame{}, fmt.Errorf("unexpected message kind %d", kind)
	}
	return decodeControl(wire)
}

func writePeerControl(connection *websocket.Conn, frame controlFrame) error {
	wire, err := encodeControl(frame)
	if err != nil {
		return err
	}
	return connection.WriteMessage(websocket.TextMessage, wire)
}

func startBoxLoop(t *testing.T, server *httptest.Server, key []byte, run func(context.Context, execArgs) (execResult, error)) (context.Context, context.CancelFunc, <-chan error, <-chan time.Duration, chan<- struct{}) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), testutil.GoroutineRaceTimeout)
	waits, release := make(chan time.Duration, 4), make(chan struct{})
	_, message, _, _, _ := authFixture(t)
	message.BootID, message.NonceB = "", nil
	options := boxLoopOptions{
		endpoint:  "wss" + strings.TrimPrefix(server.URL, "https"),
		tlsConfig: server.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		key:       key, hello: message,
		settings: boxSettings{PingInterval: time.Hour, MissedPings: 3, ExecDeadline: 30 * time.Second, CancelGrace: 2 * time.Second, ReconnectMin: time.Second, ReconnectMax: 30 * time.Second, MaxInflight: 2, OutputCap: 512 << 10},
		random:   func() float64 { return 0.5 }, run: run,
		wait: func(ctx context.Context, delay time.Duration) error {
			select {
			case waits <- delay:
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	}
	done := make(chan error, 1)
	go func() {
		done <- runBox(ctx, options)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(testutil.GoroutineRaceTimeout):
			t.Error("box loop did not stop during cleanup")
		}
	})
	return ctx, cancel, done, waits, release
}

func awaitBoxPeer(ctx context.Context, t *testing.T, peers <-chan boxPeer, failures, done <-chan error) boxPeer {
	t.Helper()
	select {
	case peer := <-peers:
		t.Cleanup(func() { _ = peer.connection.Close() })
		return peer
	case err := <-failures:
		t.Fatalf("reference hub: %v", err)
	case err := <-done:
		t.Fatalf("box loop exited before authenticated connection: %v", err)
	case <-ctx.Done():
		t.Fatal("box loop never authenticated")
	}
	return boxPeer{}
}

func TestBoxReconnectAuthenticatesAgainPreservesBootAndNeverReplaysExec(t *testing.T) {
	key := vectorBytes(t, readHandshakeVectors(t)[0].Key)
	server, peers, failures := boxPeerServer(t, key, false)
	started, finish := make(chan struct{}, 1), make(chan struct{})
	var executions atomic.Int32
	ctx, cancel, done, waits, release := startBoxLoop(t, server, key, func(ctx context.Context, _ execArgs) (execResult, error) {
		count := executions.Add(1)
		if count == 1 {
			started <- struct{}{}
			select {
			case <-finish:
			case <-ctx.Done():
				return execResult{}, ctx.Err()
			}
		}
		return execResult{Out: []byte("once")}, nil
	})
	first := awaitBoxPeer(ctx, t, peers, failures, done)
	if err := writePeerControl(first.connection, controlFrame{Request: &request{ID: 10, Op: "exec", Args: execArgs{Argv: []string{"counted-input"}}}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("box did not receive the exec before disconnect")
	}
	_ = first.connection.Close()
	select {
	case delay := <-waits:
		if delay < time.Second || delay > 30*time.Second {
			t.Fatalf("reconnect delay %v outside configured bounds", delay)
		}
	case <-ctx.Done():
		t.Fatal("disconnect did not schedule reconnect")
	}
	close(finish)
	select {
	case release <- struct{}{}:
	case <-ctx.Done():
		t.Fatal("box stopped while releasing reconnect backoff")
	}
	second := awaitBoxPeer(ctx, t, peers, failures, done)
	if first.hello.BootID == "" || first.hello.BootID != second.hello.BootID || first.hello.LaunchID != second.hello.LaunchID || len(first.hello.NonceB) == 0 || bytes.Equal(first.hello.NonceB, second.hello.NonceB) {
		t.Fatalf("reconnect did not retain process/launch identity and refresh nonce: first=%+v second=%+v", first.hello, second.hello)
	}
	if err := writePeerControl(second.connection, controlFrame{Request: &request{ID: 11, Op: "protocol"}}); err != nil {
		t.Fatal(err)
	}
	answer, err := readPeerControl(second.connection)
	if err != nil || answer.Response == nil || answer.Response.ID != 11 {
		t.Fatalf("reconnect replayed an old result or failed protocol: %+v %v", answer, err)
	}
	if executions.Load() != 1 {
		t.Fatalf("reconnect executions=%d, want the one received input only", executions.Load())
	}
	if err := writePeerControl(second.connection, controlFrame{Request: &request{ID: 12, Op: "exec", Args: execArgs{Argv: []string{"explicit-new-input"}}}}); err != nil {
		t.Fatal(err)
	}
	answer, err = readPeerControl(second.connection)
	if err != nil || answer.Response == nil || answer.Response.ID != 12 || executions.Load() != 2 {
		t.Fatalf("fresh request after reconnect failed: %+v executions=%d err=%v", answer, executions.Load(), err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("canceled box loop did not stop")
	}
}

func TestBoxNeverSendsProofOrDataAfterInvalidHubProof(t *testing.T) {
	key := vectorBytes(t, readHandshakeVectors(t)[0].Key)
	server, peers, failures := boxPeerServer(t, key, true)
	ctx, _, done, _, _ := startBoxLoop(t, server, key, func(_ context.Context, _ execArgs) (execResult, error) {
		t.Error("invalid hub started an operation")
		return execResult{}, nil
	})
	peer := awaitBoxPeer(ctx, t, peers, failures, done)
	_, _, err := peer.connection.ReadMessage()
	var closeError *websocket.CloseError
	if !errors.As(err, &closeError) || closeError.Code == websocket.CloseAbnormalClosure {
		t.Fatalf("invalid proof did not end with a generic authentication close, or box emitted proof/data: %v", err)
	}
}

func TestBoxClosesOnUnknownHubFrameAndOversizedMessages(t *testing.T) {
	for _, test := range []struct {
		name string
		kind int
		wire []byte
	}{
		{"unknown frame", websocket.TextMessage, []byte(`{"event":"future-untrusted-frame"}`)},
		{"oversized control", websocket.TextMessage, bytes.Repeat([]byte{' '}, (1<<20)+1)},
		{"oversized binary payload", websocket.BinaryMessage, bytes.Repeat([]byte{1}, (64<<10)+5)},
		{"truncated binary header", websocket.BinaryMessage, []byte{0, 0, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			key := vectorBytes(t, readHandshakeVectors(t)[0].Key)
			server, peers, failures := boxPeerServer(t, key, false)
			var executions atomic.Int32
			ctx, _, done, _, _ := startBoxLoop(t, server, key, func(_ context.Context, _ execArgs) (execResult, error) {
				executions.Add(1)
				return execResult{}, nil
			})
			peer := awaitBoxPeer(ctx, t, peers, failures, done)
			if err := writePeerControl(peer.connection, controlFrame{Request: &request{ID: 1, Op: "protocol"}}); err != nil {
				t.Fatal(err)
			}
			answer, err := readPeerControl(peer.connection)
			if err != nil || answer.Response == nil || answer.Response.ID != 1 {
				t.Fatalf("valid protocol negotiation failed before adversarial message: %+v %v", answer, err)
			}
			if err := peer.connection.WriteMessage(test.kind, test.wire); err != nil {
				t.Fatal(err)
			}
			_, _, err = peer.connection.ReadMessage()
			var closeError *websocket.CloseError
			// The spec requires closure here, without prescribing a code for
			// post-authentication protocol errors. A timeout is not closure.
			if !errors.As(err, &closeError) {
				t.Fatalf("untrusted hub frame did not close connection: %v", err)
			}
			if executions.Load() != 0 {
				t.Fatal("untrusted frame reached exec")
			}
		})
	}
}

func TestBoxKeepsBackingOffFromAHubThatRefusesItsProof(t *testing.T) {
	key := vectorBytes(t, readHandshakeVectors(t)[0].Key)
	server, peers, failures := boxPeerServer(t, key, false)
	ctx, _, done, waits, release := startBoxLoop(t, server, key, func(_ context.Context, _ execArgs) (execResult, error) {
		t.Error("a refusing hub started an operation")
		return execResult{}, nil
	})
	var delays []time.Duration
	for range 2 {
		peer := awaitBoxPeer(ctx, t, peers, failures, done)
		// The hub sent its proof and read the box's, then refuses: the proof was sent, not acknowledged.
		if err := peer.connection.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1008, ""), time.Now().Add(time.Second)); err != nil {
			t.Fatal(err)
		}
		select {
		case delay := <-waits:
			delays = append(delays, delay)
		case <-ctx.Done():
			t.Fatal("refused connection did not schedule a reconnect")
		}
		select {
		case release <- struct{}{}:
		case <-ctx.Done():
			t.Fatal("box stopped while releasing reconnect backoff")
		}
	}
	if delays[1] <= delays[0] {
		t.Fatalf("backoff was reset by a connection the hub never accepted: delays %v", delays)
	}
}
