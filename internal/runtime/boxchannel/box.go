package boxchannel

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	// boxDialTimeout bounds the TCP, TLS and websocket upgrade handshakes.
	boxDialTimeout = 15 * time.Second
	// boxAuthTimeout bounds the box's wait for the hub's challenge.
	boxAuthTimeout = 15 * time.Second
	// boxAuthReadLimit bounds a pre-authentication hub message; a challenge is
	// far smaller.
	boxAuthReadLimit = 4096
)

// boxLoopOptions configures the box's connection loop.
type boxLoopOptions struct {
	endpoint  string
	tlsConfig *tls.Config
	key       []byte
	hello     hello
	settings  boxSettings
	random    func() float64
	wait      func(context.Context, time.Duration) error
	run       func(context.Context, execArgs) (execResult, error)
	metrics   *channelMetrics
	// report receives each connection's end condition; nil discards them.
	report func(error)
}

// runBox keeps one authenticated outbound connection to the hub until ctx
// ends. The box's process identity (its boot id) is chosen once and survives
// reconnects; every connection authenticates afresh with a new nonce. An
// operation received on a lost connection is never replayed.
func runBox(ctx context.Context, options boxLoopOptions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	message := options.hello
	if message.BootID == "" {
		bootID, err := randomBootID(rand.Reader)
		if err != nil {
			return err
		}
		message.BootID = bootID
	}
	for attempt := 0; ; {
		authenticated, err := serveBoxConnection(ctx, options, message)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if options.report != nil && err != nil {
			options.report(err)
		}
		if authenticated {
			attempt = 0
		}
		delay, err := reconnectDelay(attempt, options.settings.ReconnectMin, options.settings.ReconnectMax, options.random)
		if err != nil {
			return fmt.Errorf("scheduling box reconnect: %w", err)
		}
		attempt++
		if err := options.wait(ctx, delay); err != nil {
			return err
		}
	}
}

// serveBoxConnection dials, authenticates and serves one connection. It
// reports whether authentication completed, and why the connection ended.
func serveBoxConnection(ctx context.Context, options boxLoopOptions, message hello) (authenticated bool, err error) {
	dialer := websocket.Dialer{
		TLSClientConfig:  options.tlsConfig.Clone(),
		Subprotocols:     []string{subprotocol},
		HandshakeTimeout: boxDialTimeout,
	}
	conn, httpResponse, err := dialer.DialContext(ctx, options.endpoint, nil)
	if httpResponse != nil && httpResponse.Body != nil {
		_ = httpResponse.Body.Close()
	}
	if err != nil {
		return false, fmt.Errorf("dialing hub: %w", err)
	}
	defer func() { _ = conn.Close() }()
	// A canceled loop must unblock the reads below.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	exporter, err := boxExporter(conn)
	if err != nil {
		closeWith(conn, authCloseCode)
		return false, err
	}
	if conn.Subprotocol() != subprotocol {
		closeWith(conn, authCloseCode)
		return false, errors.New("hub did not negotiate the box subprotocol")
	}
	nonce, err := randomNonce(rand.Reader)
	if err != nil {
		closeWith(conn, authCloseCode)
		return false, err
	}
	message.NonceB = nonce
	if err := authenticateToHub(conn, options.key, message, exporter); err != nil {
		return false, err
	}
	// The hub acknowledges an accepted proof by speaking first (its protocol
	// request), so only then does the connection count as authenticated and
	// reset the reconnect backoff.
	err = serveBoxFrames(ctx, conn, options, func() { authenticated = true })
	return authenticated, err
}

// boxExporter derives the TLS exporter value that binds the proofs to this
// connection.
func boxExporter(conn *websocket.Conn) ([]byte, error) {
	tlsConn, ok := conn.NetConn().(*tls.Conn)
	if !ok {
		return nil, errors.New("hub connection is not TLS")
	}
	state := tlsConn.ConnectionState()
	exporter, err := state.ExportKeyingMaterial(exporterLabel, nil, exporterLength)
	if err != nil {
		return nil, fmt.Errorf("exporting TLS binding: %w", err)
	}
	return exporter, nil
}

// authenticateToHub sends hello, verifies the hub's proof, and only then sends
// the box's own proof. A hub whose proof does not verify receives nothing
// further and a generic close.
func authenticateToHub(conn *websocket.Conn, key []byte, message hello, exporter []byte) error {
	if err := conn.SetReadDeadline(time.Now().Add(boxAuthTimeout)); err != nil {
		return fmt.Errorf("setting authentication deadline: %w", err)
	}
	conn.SetReadLimit(boxAuthReadLimit)
	if err := writeControlFrame(conn, controlFrame{Hello: &message}); err != nil {
		return fmt.Errorf("sending hello: %w", err)
	}
	challenge, err := readControlFrame(conn)
	if err != nil {
		return fmt.Errorf("reading hub proof: %w", err)
	}
	if challenge.HubProof == nil {
		closeWith(conn, authCloseCode)
		return errors.New("hub did not answer hello with a proof")
	}
	proof, err := makeBoxProof(key, *challenge.HubProof, message.NonceB, exporter)
	if err != nil {
		closeWith(conn, authCloseCode)
		return err
	}
	if err := writeControlFrame(conn, controlFrame{BoxProof: &boxProof{ProofB: proof}}); err != nil {
		return fmt.Errorf("sending box proof: %w", err)
	}
	if err := conn.SetReadDeadline(time.Time{}); err != nil {
		return fmt.Errorf("clearing authentication deadline: %w", err)
	}
	conn.SetReadLimit(maxControlBytes)
	return nil
}

func writeControlFrame(conn *websocket.Conn, frame controlFrame) error {
	wire, err := encodeControl(frame)
	if err != nil {
		return err
	}
	if err := conn.SetWriteDeadline(time.Now().Add(dataWriteTimeout)); err != nil {
		return err
	}
	return conn.WriteMessage(websocket.TextMessage, wire)
}

func readControlFrame(conn *websocket.Conn) (controlFrame, error) {
	kind, wire, err := conn.ReadMessage()
	if err != nil {
		return controlFrame{}, err
	}
	if kind != websocket.TextMessage {
		return controlFrame{}, errors.New("unexpected binary frame")
	}
	return decodeControl(wire)
}

// serveBoxFrames answers the hub's requests on an authenticated connection
// until it ends. Operations run concurrently up to the box's own cap, and are
// canceled and reaped when the connection ends. acknowledged runs once, when
// the first valid hub frame arrives.
func serveBoxFrames(ctx context.Context, conn *websocket.Conn, options boxLoopOptions, acknowledged func()) error {
	connCtx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
	}()
	dispatch := &boxDispatcher{metrics: options.metrics, maxInflight: options.settings.MaxInflight, run: options.run}
	writer := newConnectionWriter(conn)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := writer.pump(connCtx); err != nil && connCtx.Err() == nil {
			_ = conn.Close()
		}
	}()
	state := newLiveness(options.settings.PingInterval, options.settings.MissedPings)
	conn.SetPongHandler(func(string) error {
		state.alive()
		return nil
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		keepAlive(connCtx, conn, state, options.settings.PingInterval, func() { _ = conn.Close() })
	}()

	for {
		kind, wire, err := conn.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				// The library already queued its close frame; let the hub's
				// remaining bytes drain so a reset cannot destroy it.
				drainPeer(conn)
			}
			return fmt.Errorf("reading hub frame: %w", err)
		}
		state.alive()
		if kind != websocket.TextMessage {
			// P2 carries output inline in responses; no stream is ever open.
			closeWith(conn, closeProtocolError)
			return errors.New("hub sent a binary frame for no open stream")
		}
		frame, err := decodeControl(wire)
		if err != nil {
			closeWith(conn, closeProtocolError)
			return fmt.Errorf("decoding hub frame: %w", err)
		}
		if acknowledged != nil {
			acknowledged()
			acknowledged = nil
		}
		options.metrics.addFrame(frameKind(frame))
		switch {
		case frame.Request != nil:
			id := frame.Request.ID
			// Admit on the read loop: a cancel read next must find the exec.
			work := dispatch.start(connCtx, *frame.Request)
			wg.Add(1)
			go func() {
				defer wg.Done()
				answerRequest(connCtx, work, writer, options.metrics, id)
			}()
		case frame.Cancel != nil:
			dispatch.cancel(frame.Cancel.ID)
		default:
			closeWith(conn, closeProtocolError)
			return errors.New("hub sent a frame the box does not accept")
		}
	}
}

// answerRequest runs one admitted request's work and queues exactly one
// response or failure for id.
func answerRequest(ctx context.Context, work func() (response, error), writer *frameWriter, metrics *channelMetrics, id uint64) {
	answer, err := work()
	if ctx.Err() != nil {
		return // The connection is gone; the hub already failed this call.
	}
	frame := controlFrame{Response: &answer}
	if err != nil {
		frame = controlFrame{Failure: &failureFrame{ID: id, Code: failureCodeFor(err)}}
	}
	wire, encodeErr := encodeControl(frame)
	if encodeErr != nil {
		// The encoded answer outgrew the control limit (base64 inflation).
		metrics.addOutputTooLarge()
		wire, encodeErr = encodeControl(controlFrame{Failure: &failureFrame{ID: id, Code: failureOutputTooLarge}})
		if encodeErr != nil {
			return
		}
	}
	metrics.addFrame(frameKind(frame))
	_ = writer.queueControl(wire)
}

// failureCodeFor maps an operation error to its wire code. Messages are
// omitted: an operation error can carry operation data.
func failureCodeFor(err error) failureCode {
	switch {
	case errors.Is(err, errOutputTooLarge):
		return failureOutputTooLarge
	case errors.Is(err, errExecStart):
		return failureStart
	case errors.Is(err, errExecTimeout):
		return failureTimeout
	case errors.Is(err, errOverloaded):
		return failureOverloaded
	}
	return failureInternal
}
