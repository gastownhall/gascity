//go:build integration

package boxchannel

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// validatedTestHub returns a hub around state that passes newHub, with a
// generous budget and liveness so a test exercises only what it names.
func validatedTestHub(t *testing.T, state *authSession) *hub {
	t.Helper()
	if state.metrics == nil {
		state.metrics, _ = channelMetricsFixture(t)
	}
	built, err := newHub(hub{
		auth:         *state,
		preauth:      &preAuthBudget{clock: clock.Real{}, deadline: time.Minute, helloCap: 4096, maxConnections: 4},
		pingInterval: time.Hour, missedPings: 3,
	})
	if err != nil {
		t.Fatalf("building the test hub: %v", err)
	}
	return built
}

func TestHubAuthenticationFailureClosesWebsocketWithoutProcessingData(t *testing.T) {
	var commonCode int
	for _, name := range []string{"bad box proof", "stale pod UID"} {
		t.Run(name, func(t *testing.T) {
			state, message, vector, registrations, data := authFixture(t)
			metrics, reader := channelMetricsFixture(t)
			state.metrics = metrics
			state.exporter = nil // The handler must derive it from this TLS session.
			cert, roots, _ := channelTLSIdentity(t, false)
			server := httptest.NewUnstartedServer(validatedTestHub(t, state))
			server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
			server.StartTLS()
			defer server.Close()
			dialer := websocket.Dialer{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, Subprotocols: []string{"gc-box.v1"}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
			connection, response, err := dialer.Dial("wss"+strings.TrimPrefix(server.URL, "https"), nil)
			if response != nil && response.Body != nil {
				_ = response.Body.Close()
			}
			if err != nil {
				t.Fatalf("valid TLS/upgrade failed before authentication: %v", err)
			}
			defer func() { _ = connection.Close() }()
			if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
				t.Fatal(err)
			}
			if err := connection.SetWriteDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
				t.Fatal(err)
			}
			if name == "stale pod UID" {
				message.PodUID = "stale-uid"
			}
			wire, err := encodeControl(controlFrame{Hello: &message})
			if err != nil {
				t.Fatal(err)
			}
			if err := connection.WriteMessage(websocket.TextMessage, wire); err != nil {
				t.Fatal(err)
			}
			if name == "bad box proof" {
				kind, wire, err := connection.ReadMessage()
				if err != nil || kind != websocket.TextMessage {
					t.Fatalf("hub challenge missing: kind=%d err=%v", kind, err)
				}
				frame, err := decodeControl(wire)
				if err != nil || frame.HubProof == nil {
					t.Fatalf("hub challenge did not decode: %+v %v", frame, err)
				}
				tlsConnection, ok := connection.NetConn().(*tls.Conn)
				if !ok {
					t.Fatal("websocket did not retain its TLS connection")
				}
				connectionState := tlsConnection.ConnectionState()
				exporter, err := connectionState.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
				if err != nil {
					t.Fatal(err)
				}
				wantHub := referenceProof(vectorBytes(t, vector.Key), "hub", message.NonceB, frame.HubProof.NonceH, exporter)
				if !bytes.Equal(frame.HubProof.ProofH, wantHub) {
					t.Fatal("actual hub proof is not bound to this TLS exporter")
				}
				bad := referenceProof(vectorBytes(t, vector.Key), "box", frame.HubProof.NonceH, message.NonceB, exporter)
				bad[0] ^= 1
				wire, err = encodeControl(controlFrame{BoxProof: &boxProof{ProofB: bad}})
				if err != nil {
					t.Fatal(err)
				}
				if err := connection.WriteMessage(websocket.TextMessage, wire); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err = connection.ReadMessage()
			var closeError *websocket.CloseError
			if !errors.As(err, &closeError) || closeError.Code == websocket.CloseAbnormalClosure {
				t.Fatalf("auth failure did not deliver a protocol close frame: %v", err)
			}
			if commonCode == 0 {
				commonCode = closeError.Code
			} else if closeError.Code != commonCode {
				t.Errorf("wire close code = %d, want the same generic %d", closeError.Code, commonCode)
			}
			if registrations.Load() != 0 || data.Load() != 0 {
				t.Fatalf("unauthenticated websocket processed work: registrations=%d data=%d", registrations.Load(), data.Load())
			}
			if got := channelMetricValue(t, reader, "gc.runtime_channel.frames"); got < 1 {
				t.Fatalf("authenticated transport did not count its frame types: %d", got)
			}
		})
	}
}

func authenticatedHubConnection(t *testing.T) (*websocket.Conn, <-chan controlFrame) {
	t.Helper()
	state, message, vector, registrations, _ := authFixture(t)
	accepted := make(chan controlFrame, 8)
	state.exporter = nil
	state.onData = func(frame controlFrame) { accepted <- frame }
	cert, roots, _ := channelTLSIdentity(t, false)
	server := httptest.NewUnstartedServer(validatedTestHub(t, state))
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)
	dialer := websocket.Dialer{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, Subprotocols: []string{"gc-box.v1"}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
	connection, response, err := dialer.Dial("wss"+strings.TrimPrefix(server.URL, "https"), nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err != nil {
		t.Fatalf("valid websocket upgrade failed: %v", err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	for _, set := range []func(time.Time) error{connection.SetReadDeadline, connection.SetWriteDeadline} {
		if err := set(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writePeerControl(connection, controlFrame{Hello: &message}); err != nil {
		t.Fatal(err)
	}
	challenge, err := readPeerControl(connection)
	if err != nil || challenge.HubProof == nil {
		t.Fatalf("valid peer received no hub proof: %+v %v", challenge, err)
	}
	tlsConnection, ok := connection.NetConn().(*tls.Conn)
	if !ok {
		t.Fatal("valid peer connection is not TLS")
	}
	tlsState := tlsConnection.ConnectionState()
	exporter, err := tlsState.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
	if err != nil {
		t.Fatal(err)
	}
	key := vectorBytes(t, vector.Key)
	if !bytes.Equal(challenge.HubProof.ProofH, referenceProof(key, "hub", message.NonceB, challenge.HubProof.NonceH, exporter)) {
		t.Fatal("hub proof does not match this TLS connection")
	}
	proof := referenceProof(key, "box", challenge.HubProof.NonceH, message.NonceB, exporter)
	if err := writePeerControl(connection, controlFrame{BoxProof: &boxProof{ProofB: proof}}); err != nil {
		t.Fatal(err)
	}
	negotiation, err := readPeerControl(connection)
	if err != nil || negotiation.Request == nil || negotiation.Request.Op != "protocol" || registrations.Load() != 1 {
		t.Fatalf("authenticated hub did not request protocol: %+v registrations=%d err=%v", negotiation, registrations.Load(), err)
	}
	answer := responseFrameForNegotiation(negotiation.Request.ID)
	if err := writePeerControl(connection, controlFrame{Response: &answer}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-accepted:
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("authenticated hub did not consume protocol response")
	}
	return connection, accepted
}

func responseFrameForNegotiation(id uint64) response {
	return response{ID: id, Out: []byte(`{"version":0,"capabilities":["proc.exec"],"locality":"remote"}`)}
}

func TestHubControlLimitAppliesToRealSerializedMessages(t *testing.T) {
	for _, size := range []int{(1 << 20) - 1, 1 << 20, (1 << 20) + 1} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			connection, accepted := authenticatedHubConnection(t)
			valid := []byte(`{"id":77,"exit":0}`)
			wire := append(bytes.Clone(valid), bytes.Repeat([]byte{' '}, size-len(valid))...)
			if err := connection.WriteMessage(websocket.TextMessage, wire); err != nil {
				t.Fatal(err)
			}
			if size <= 1<<20 {
				select {
				case frame := <-accepted:
					if frame.Response == nil || frame.Response.ID != 77 {
						t.Fatalf("valid control was altered: %+v", frame)
					}
				case <-time.After(testutil.GoroutineRaceTimeout):
					t.Fatal("legal serialized frame was not admitted")
				}
				return
			}
			assertHubFrameClosedBeforeDispatch(t, connection, accepted)
		})
	}
}

func TestHubRejectsUnknownBoxFrameAndInvalidBinaryBoundaries(t *testing.T) {
	for _, test := range []struct {
		name string
		kind int
		wire []byte
	}{
		{"unknown frame", websocket.TextMessage, []byte(`{"event":"untrusted-new-box-frame"}`)},
		{"oversized binary payload", websocket.BinaryMessage, bytes.Repeat([]byte{1}, (64<<10)+5)},
		{"truncated binary header", websocket.BinaryMessage, []byte{0, 0, 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			connection, accepted := authenticatedHubConnection(t)
			if err := connection.WriteMessage(test.kind, test.wire); err != nil {
				t.Fatal(err)
			}
			assertHubFrameClosedBeforeDispatch(t, connection, accepted)
		})
	}
}

func assertHubFrameClosedBeforeDispatch(t *testing.T, connection *websocket.Conn, accepted <-chan controlFrame) {
	t.Helper()
	_, _, err := connection.ReadMessage()
	var closeError *websocket.CloseError
	// Post-registration frame rejection requires a closed connection. The
	// common authentication close code applies only before registration.
	if !errors.As(err, &closeError) {
		t.Fatalf("invalid box frame did not close websocket: %v", err)
	}
	select {
	case frame := <-accepted:
		t.Fatalf("invalid frame reached dispatch: %+v", frame)
	default:
	}
}
