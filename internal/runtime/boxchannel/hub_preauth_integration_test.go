//go:build integration

package boxchannel

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

// preAuthRig is a real TLS hub with a real pre-auth budget and clock.
type preAuthRig struct {
	server        *httptest.Server
	budget        *preAuthBudget
	roots         func() *tls.Config
	reader        *sdkmetric.ManualReader
	verified      *atomic.Int32
	registrations *atomic.Int32
	message       hello
	vector        handshakeVector
}

// preAuthHelloCap is the hello cap every rig configures.
const preAuthHelloCap = 4096

func newPreAuthRig(t *testing.T, deadline time.Duration, maxConnections int) *preAuthRig {
	t.Helper()
	state, message, vector, registrations, _ := authFixture(t)
	metrics, reader := channelMetricsFixture(t)
	state.metrics, state.exporter = metrics, nil
	verified := new(atomic.Int32)
	inner := state.verify
	state.verify = func(ctx context.Context, pod, uid, launch string) (bool, error) {
		verified.Add(1)
		return inner(ctx, pod, uid, launch)
	}
	budget := &preAuthBudget{clock: clock.Real{}, deadline: deadline, helloCap: preAuthHelloCap, maxConnections: maxConnections}
	registry := &connectionRegistry{metrics: metrics}
	built, err := newHub(hub{auth: *state, registry: registry, preauth: budget, pingInterval: time.Hour, missedPings: 3})
	if err != nil {
		t.Fatal(err)
	}
	cert, roots, _ := channelTLSIdentity(t, false)
	server := httptest.NewUnstartedServer(built)
	server.TLS = &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}}
	server.StartTLS()
	t.Cleanup(server.Close)
	return &preAuthRig{
		server: server, budget: budget, reader: reader, verified: verified, registrations: registrations,
		message: message, vector: vector,
		roots: func() *tls.Config { return &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots} },
	}
}

// dial opens a websocket and registers its close for cleanup.
func (r *preAuthRig) dial(t *testing.T) (*websocket.Conn, *http.Response, error) {
	t.Helper()
	dialer := websocket.Dialer{TLSClientConfig: r.roots(), Subprotocols: []string{"gc-box.v1"}, HandshakeTimeout: testutil.GoroutineRaceTimeout}
	connection, response, err := dialer.Dial("wss"+strings.TrimPrefix(r.server.URL, "https"), nil)
	if response != nil && response.Body != nil {
		_ = response.Body.Close()
	}
	if err == nil {
		t.Cleanup(func() { _ = connection.Close() })
	}
	return connection, response, err
}

func (r *preAuthRig) mustDial(t *testing.T) *websocket.Conn {
	t.Helper()
	connection, _, err := r.dial(t)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	return connection
}

func (r *preAuthRig) activeSlots() int {
	r.budget.mu.Lock()
	defer r.budget.mu.Unlock()
	return len(r.budget.active)
}

func (r *preAuthRig) awaitNoSlots(t *testing.T, why string) {
	t.Helper()
	r.awaitSlotsAtMost(t, 0, why)
}

func (r *preAuthRig) awaitSlotsAtMost(t *testing.T, want int, why string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	expired := time.After(testutil.GoroutineRaceTimeout)
	for r.activeSlots() > want {
		select {
		case <-ticker.C:
		case <-expired:
			t.Fatalf("%s: %d pre-auth slots held, want at most %d", why, r.activeSlots(), want)
		}
	}
}

// failures counts auth failures labeled with class.
func (r *preAuthRig) failures(t *testing.T, class string) int64 {
	t.Helper()
	var resource metricdata.ResourceMetrics
	if err := r.reader.Collect(context.Background(), &resource); err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, scope := range resource.ScopeMetrics {
		for _, metric := range scope.Metrics {
			sum, ok := metric.Data.(metricdata.Sum[int64])
			if !ok || metric.Name != "gc.runtime_channel.auth_failures" {
				continue
			}
			for _, point := range sum.DataPoints {
				if value, found := point.Attributes.Value(attribute.Key("class")); found && value.AsString() == class {
					total += point.Value
				}
			}
		}
	}
	return total
}

// awaitClose returns the close frame the hub delivers next.
func awaitClose(t *testing.T, connection *websocket.Conn) *websocket.CloseError {
	t.Helper()
	if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	for {
		_, _, err := connection.ReadMessage()
		if err == nil {
			continue // Data the hub sent before closing.
		}
		var closeError *websocket.CloseError
		if !errors.As(err, &closeError) {
			t.Fatalf("hub ended the connection without a close frame: %v", err)
		}
		return closeError
	}
}

func (r *preAuthRig) hello(t *testing.T, pad int) []byte {
	t.Helper()
	wire, err := encodeControl(controlFrame{Hello: &r.message})
	if err != nil {
		t.Fatal(err)
	}
	if pad > len(wire) {
		wire = append(wire, bytes.Repeat([]byte{' '}, pad-len(wire))...)
	}
	return wire
}

// completeHandshake runs the box side of the handshake and returns once the
// hub has asked for the protocol.
func (r *preAuthRig) completeHandshake(t *testing.T, connection *websocket.Conn, message hello) {
	t.Helper()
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
		t.Fatalf("hub sent no proof: %+v %v", challenge, err)
	}
	tlsConnection, ok := connection.NetConn().(*tls.Conn)
	if !ok {
		t.Fatal("not TLS")
	}
	state := tlsConnection.ConnectionState()
	exporter, err := state.ExportKeyingMaterial("gc-box.v1 binding", nil, 32)
	if err != nil {
		t.Fatal(err)
	}
	proof := referenceProof(vectorBytes(t, r.vector.Key), "box", challenge.HubProof.NonceH, message.NonceB, exporter)
	if err := writePeerControl(connection, controlFrame{BoxProof: &boxProof{ProofB: proof}}); err != nil {
		t.Fatal(err)
	}
	negotiation, err := readPeerControl(connection)
	if err != nil || negotiation.Request == nil || negotiation.Request.Op != "protocol" {
		t.Fatalf("hub did not request protocol after the proof: %+v %v", negotiation, err)
	}
}

func TestHubPreAuthOverCapHelloIsClosedWithTheLibraryCode(t *testing.T) {
	const helloCap = preAuthHelloCap
	rig := newPreAuthRig(t, 30*time.Second, 1)

	t.Run("hello of exactly the cap is read", func(t *testing.T) {
		connection := rig.mustDial(t)
		if err := connection.WriteMessage(websocket.TextMessage, rig.hello(t, helloCap)); err != nil {
			t.Fatal(err)
		}
		if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
			t.Fatal(err)
		}
		if challenge, err := readPeerControl(connection); err != nil || challenge.HubProof == nil {
			t.Fatalf("hello at the cap was refused: %+v %v", challenge, err)
		}
	})
	rig.awaitNoSlots(t, "after the at-cap hello was abandoned")

	t.Run("hello one byte over the cap closes with 1009 and no verifier call", func(t *testing.T) {
		before := rig.verified.Load()
		connection := rig.mustDial(t)
		if err := connection.WriteMessage(websocket.TextMessage, rig.hello(t, helloCap+1)); err != nil {
			t.Fatal(err)
		}
		if closeError := awaitClose(t, connection); closeError.Code != websocket.CloseMessageTooBig {
			t.Fatalf("over-cap hello closed with %d, want the library's %d", closeError.Code, websocket.CloseMessageTooBig)
		}
		if rig.verified.Load() != before || rig.registrations.Load() != 0 {
			t.Fatal("over-cap hello reached the verifier or the registry")
		}
		// The library's close reaches the peer before the hub records the
		// failure; the slot is released only after it has.
		rig.awaitNoSlots(t, "after an over-cap hello")
		if got := rig.failures(t, failureClassOversize); got != 1 {
			t.Fatalf("oversize failures = %d, want 1", got)
		}
		if got := rig.failures(t, failureClassMalformed); got != 0 {
			t.Fatalf("an over-cap read was counted as %s %d times", failureClassMalformed, got)
		}
	})
}

func TestHubPreAuthEveryOtherRefusalIsTheGenericClose(t *testing.T) {
	for _, test := range []struct {
		name  string
		send  func(*testing.T, *preAuthRig, *websocket.Conn)
		class string
	}{
		{"binary hello", func(t *testing.T, r *preAuthRig, c *websocket.Conn) {
			if err := c.WriteMessage(websocket.BinaryMessage, r.hello(t, 0)); err != nil {
				t.Fatal(err)
			}
		}, failureClassMalformed},
		{"text that is not a frame", func(t *testing.T, _ *preAuthRig, c *websocket.Conn) {
			if err := c.WriteMessage(websocket.TextMessage, []byte("not json")); err != nil {
				t.Fatal(err)
			}
		}, failureClassMalformed},
		{"proof before hello", func(t *testing.T, _ *preAuthRig, c *websocket.Conn) {
			if err := writePeerControl(c, controlFrame{BoxProof: &boxProof{ProofB: bytes.Repeat([]byte{1}, 32)}}); err != nil {
				t.Fatal(err)
			}
		}, failureClassOrder},
	} {
		t.Run(test.name, func(t *testing.T) {
			rig := newPreAuthRig(t, 30*time.Second, 1)
			connection := rig.mustDial(t)
			test.send(t, rig, connection)
			if closeError := awaitClose(t, connection); closeError.Code != authCloseCode {
				t.Fatalf("closed with %d, want the generic %d", closeError.Code, authCloseCode)
			}
			rig.awaitNoSlots(t, "after "+test.name)
			if got := rig.failures(t, test.class); got != 1 {
				t.Fatalf("%s failures = %d, want 1", test.class, got)
			}
		})
	}
}

func TestHubPreAuthStalledPeerIsClosedAtTheDeadline(t *testing.T) {
	const deadline = 300 * time.Millisecond
	for _, name := range []string{"silent after upgrade", "stalled after the hub proof"} {
		t.Run(name, func(t *testing.T) {
			rig := newPreAuthRig(t, deadline, 1)
			connection := rig.mustDial(t)
			started := time.Now()
			if name == "stalled after the hub proof" {
				if err := connection.WriteMessage(websocket.TextMessage, rig.hello(t, 0)); err != nil {
					t.Fatal(err)
				}
				if err := connection.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
					t.Fatal(err)
				}
				if challenge, err := readPeerControl(connection); err != nil || challenge.HubProof == nil {
					t.Fatalf("no hub proof: %+v %v", challenge, err)
				}
			}
			closeError := awaitClose(t, connection)
			if closeError.Code != authCloseCode {
				t.Fatalf("stalled peer closed with %d, want the generic %d", closeError.Code, authCloseCode)
			}
			if elapsed := time.Since(started); elapsed < deadline-50*time.Millisecond {
				t.Fatalf("closed after %v, before the %v whole-handshake deadline", elapsed, deadline)
			}
			rig.awaitNoSlots(t, "after the deadline")
			if got := rig.failures(t, failureClassTimeout); got != 1 {
				t.Fatalf("timeout failures = %d, want 1", got)
			}
			if got := rig.failures(t, failureClassMalformed); got != 0 {
				t.Fatalf("a deadline expiry was counted as %s %d times", failureClassMalformed, got)
			}
		})
	}
}

func TestHubPreAuthRefusesOneConnectionAboveTheCapBeforeUpgrade(t *testing.T) {
	rig := newPreAuthRig(t, 30*time.Second, 2)
	first, second := rig.mustDial(t), rig.mustDial(t)
	connection, response, err := rig.dial(t)
	if err == nil {
		_ = connection.Close()
		t.Fatal("a third unauthenticated connection was upgraded above the cap of two")
	}
	if response == nil || response.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("cap+1 connection was refused with %+v (%v), want a 503 before the upgrade", response, err)
	}
	if rig.activeSlots() != 2 {
		t.Fatalf("active slots = %d, want 2", rig.activeSlots())
	}
	_ = first.Close()
	rig.awaitSlotsAtMost(t, 1, "after one of two connections left")
	if _, _, err := rig.dial(t); err != nil {
		t.Fatalf("a freed slot was not reusable: %v", err)
	}
	_ = second.Close()
}

func TestHubPreAuthSlotIsReleasedOnEveryExitPath(t *testing.T) {
	rig := newPreAuthRig(t, 30*time.Second, 1)

	// Success: the slot is returned at authentication, while the connection lives.
	first := rig.mustDial(t)
	rig.completeHandshake(t, first, rig.message)
	rig.awaitNoSlots(t, "after a successful handshake")

	// Supersede: a second authenticated connection for the session replaces it.
	second := rig.mustDial(t)
	rig.completeHandshake(t, second, rig.message)
	if closeError := awaitClose(t, first); closeError.Code != websocket.CloseNormalClosure {
		t.Fatalf("superseded connection closed with %d, want %d", closeError.Code, websocket.CloseNormalClosure)
	}
	rig.awaitNoSlots(t, "after a supersede")

	// Refusal: a bad proof.
	refused := rig.mustDial(t)
	if err := writePeerControl(refused, controlFrame{BoxProof: &boxProof{ProofB: bytes.Repeat([]byte{1}, 32)}}); err != nil {
		t.Fatal(err)
	}
	if closeError := awaitClose(t, refused); closeError.Code != authCloseCode {
		t.Fatalf("refusal closed with %d, want %d", closeError.Code, authCloseCode)
	}
	rig.awaitNoSlots(t, "after a refusal")

	// Abrupt exit: the peer vanishes mid-handshake.
	vanished := rig.mustDial(t)
	if err := vanished.WriteMessage(websocket.TextMessage, rig.hello(t, 0)); err != nil {
		t.Fatal(err)
	}
	_ = vanished.NetConn().Close()
	rig.awaitNoSlots(t, "after the peer vanished mid-handshake")
	if got := rig.failures(t, failureClassTransport); got < 1 {
		t.Fatalf("a vanished peer was not counted as %s", failureClassTransport)
	}

	// Timeout is covered by TestHubPreAuthStalledPeerIsClosedAtTheDeadline; the
	// budget must still admit a fresh connection after all of the above.
	if _, _, err := rig.dial(t); err != nil {
		t.Fatalf("slot leaked across exit paths: %v", err)
	}
}
