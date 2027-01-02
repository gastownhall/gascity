package boxchannel

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// protocolRequestID identifies the hub's one protocol request on a
// connection. Exec requests count from 1, so 0 is never reused.
const protocolRequestID = 0

// hub is the websocket endpoint the boxes dial. It authenticates each
// connection, registers it, negotiates the protocol and routes the box's
// answers to the session's dispatcher. The registry and dispatcher are
// optional so the handshake can be exercised alone; the authentication hooks,
// the pre-authentication budget and liveness are not (see validate).
type hub struct {
	// auth is the per-connection state machine template; each connection gets
	// its own copy with the exporter of its TLS session.
	auth authSession

	registry *connectionRegistry
	// dispatcher returns the dispatcher for a session, creating it on first use.
	dispatcher func(session string) *dispatcher
	preauth    *preAuthBudget

	// pingInterval and missedPings configure hub-side liveness; both must be
	// positive.
	pingInterval time.Duration
	missedPings  int
}

// validate reports why h cannot safely serve: there is no authentication-off,
// unbounded or liveness-off mode, so every requirement below is mandatory.
func (h *hub) validate() error {
	if h.preauth == nil {
		return errors.New("hub needs a pre-authentication budget")
	}
	if err := h.preauth.validate(); err != nil {
		return err
	}
	if h.pingInterval <= 0 || h.missedPings <= 0 {
		return errors.New("hub needs a positive ping interval and missed-ping limit")
	}
	return h.auth.validate()
}

// newHub returns h when it can serve, and an error naming what is missing
// otherwise.
func newHub(h hub) (*hub, error) {
	if err := h.validate(); err != nil {
		return nil, fmt.Errorf("configuring hub: %w", err)
	}
	return &h, nil
}

// ServeHTTP upgrades a TLS request to the box websocket and serves it. A hub
// that fails validate refuses every request before the upgrade.
func (h *hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || !r.TLS.HandshakeComplete || r.TLS.Version != tls.VersionTLS13 {
		http.Error(w, "TLS 1.3 required", http.StatusUpgradeRequired)
		return
	}
	if err := h.validate(); err != nil {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	exporter, err := r.TLS.ExportKeyingMaterial(exporterLabel, nil, exporterLength)
	if err != nil {
		h.auth.metrics.addAuthFailure(failureClassExporter)
		http.Error(w, "unavailable", http.StatusInternalServerError)
		return
	}
	id, err := h.preauth.admit()
	if err != nil {
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	slot := &preAuthSlot{budget: h.preauth, id: id}
	defer slot.release()
	accepted, known := r.Context().Value(acceptedConnKey{}).(net.Conn)
	if known {
		slot.arm(rawConn(accepted))
	}

	upgrader := websocket.Upgrader{Subprotocols: []string{subprotocol}}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade has already answered the request.
	}
	defer func() { _ = conn.Close() }()
	if !known {
		slot.arm(rawConn(conn.NetConn()))
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	session := &hubConnection{hub: h, conn: conn, ctx: ctx, cancel: cancel, slot: id, auth: h.auth}
	session.auth.exporter = exporter
	session.serve(func() { slot.release() })
}

// acceptedConnKey is the request-context key of the accepted connection, which
// withAcceptedConn stores so the hub can reach it before the upgrade.
type acceptedConnKey struct{}

// withAcceptedConn is the http.Server.ConnContext hook of a serving hub.
func withAcceptedConn(ctx context.Context, conn net.Conn) context.Context {
	return context.WithValue(ctx, acceptedConnKey{}, conn)
}

// rawConn returns the connection beneath TLS, or conn when it is not TLS.
func rawConn(conn net.Conn) net.Conn {
	if secure, ok := conn.(*tls.Conn); ok {
		return secure.NetConn()
	}
	return conn
}

// hubConnection is one box connection on the hub.
type hubConnection struct {
	hub    *hub
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc
	slot   uint64
	auth   authSession

	writer     *frameWriter
	registered *registeredConnection
	calls      *dispatcher
	generation uint64 // the dispatcher generation this connection owns
	pumps      sync.WaitGroup
}

func (c *hubConnection) send(frame controlFrame) error {
	wire, err := encodeControl(frame)
	if err != nil {
		return err
	}
	c.auth.metrics.addFrame(frameKind(frame))
	return c.writer.queueControl(wire)
}

func (c *hubConnection) serve(release func()) {
	c.writer = newConnectionWriter(c.conn)
	c.pumps.Add(1)
	go func() {
		defer c.pumps.Done()
		if err := c.writer.pump(c.ctx); err != nil && c.ctx.Err() == nil {
			_ = c.conn.Close()
		}
	}()
	defer func() {
		c.cancel()
		c.pumps.Wait()
		c.unregister()
	}()

	if err := c.authenticate(release); err != nil {
		var refusal *authFailure
		if errors.As(err, &refusal) {
			closeWith(c.conn, refusal.closeCode)
		} else {
			closeWith(c.conn, authCloseCode)
		}
		return
	}
	c.serveFrames()
}

// authenticate runs the handshake. The caller closes the connection with the
// generic close code on any error.
func (c *hubConnection) authenticate(release func()) error {
	budget := c.hub.preauth
	if err := c.conn.SetReadDeadline(budget.clock.Now().Add(budget.deadline)); err != nil {
		return c.auth.fail(failureClassTransport)
	}
	c.conn.SetReadLimit(int64(budget.helloCap))
	c.auth.register = c.registerWith(c.auth.register)
	for c.auth.stage != stageAuthenticated {
		kind, wire, err := c.conn.ReadMessage()
		if err != nil {
			return c.auth.fail(readFailureClass(err))
		}
		if c.auth.stage == stageHello {
			if err := budget.checkHello(c.slot, len(wire)); err != nil {
				return c.auth.fail(readFailureClass(err))
			}
		}
		if kind != websocket.TextMessage {
			return c.auth.fail(failureClassMalformed)
		}
		frame, err := decodeControl(wire)
		if err != nil {
			return c.auth.fail(failureClassMalformed)
		}
		c.auth.metrics.addFrame(frameKind(frame))
		switch {
		case frame.Hello != nil:
			challenge, err := c.auth.acceptHello(c.ctx, *frame.Hello)
			if err != nil {
				return err
			}
			if err := c.send(controlFrame{HubProof: &challenge}); err != nil {
				return c.auth.fail(failureClassEntropy)
			}
		case frame.BoxProof != nil:
			if err := c.auth.acceptProof(*frame.BoxProof); err != nil {
				return err
			}
		default:
			return c.auth.fail(failureClassOrder)
		}
	}
	release()
	if err := c.conn.SetReadDeadline(time.Time{}); err != nil {
		return err
	}
	c.conn.SetReadLimit(maxControlBytes)
	return nil
}

// registerWith extends the handshake's registration hook so the connection
// joins the registry and the session's dispatcher, then asks for the protocol.
func (c *hubConnection) registerWith(inner func(hello) error) func(hello) error {
	return func(message hello) error {
		if inner != nil {
			if err := inner(message); err != nil {
				return err
			}
		}
		if c.hub.registry != nil {
			c.registered = &registeredConnection{
				session: message.Session, launchID: message.LaunchID, podUID: message.PodUID, bootID: message.BootID,
				close: func(string) { closeWith(c.conn, websocket.CloseNormalClosure) },
			}
		}
		if c.hub.dispatcher != nil {
			c.calls = c.hub.dispatcher(message.Session)
		}
		if c.registered != nil {
			if err := c.hub.registry.add(c.registered); err != nil {
				return err
			}
		}
		if c.calls != nil {
			c.generation = c.calls.connected(c.send)
		}
		return c.send(controlFrame{Request: &request{ID: protocolRequestID, Op: "protocol"}})
	}
}

// unregister removes the connection and, if it was the current one, fails the
// calls still pending on it.
func (c *hubConnection) unregister() {
	if c.registered == nil || !c.hub.registry.remove(c.registered) {
		return
	}
	if c.calls != nil {
		c.calls.disconnectedOn(c.generation)
	}
}

// serveFrames reads the authenticated connection until it ends.
func (c *hubConnection) serveFrames() {
	state := newLiveness(c.hub.pingInterval, c.hub.missedPings)
	c.conn.SetPongHandler(func(string) error {
		state.alive()
		return nil
	})
	c.pumps.Add(1)
	go func() {
		defer c.pumps.Done()
		keepAlive(c.ctx, c.conn, state, c.hub.pingInterval, func() { _ = c.conn.Close() })
	}()
	for {
		kind, wire, err := c.conn.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				drainPeer(c.conn)
			}
			return
		}
		if kind != websocket.TextMessage {
			closeWith(c.conn, closeProtocolError)
			return
		}
		frame, err := decodeControl(wire)
		if err != nil {
			closeWith(c.conn, closeProtocolError)
			return
		}
		c.auth.metrics.addFrame(frameKind(frame))
		if !c.route(frame) {
			closeWith(c.conn, closeProtocolError)
			return
		}
		if err := c.auth.receiveData(frame); err != nil {
			closeWith(c.conn, closeProtocolError)
			return
		}
	}
}

// route delivers a box answer to the dispatcher. It reports false for a frame
// the box has no business sending or an invalid protocol declaration.
func (c *hubConnection) route(frame controlFrame) bool {
	switch {
	case frame.Response != nil:
		if frame.Response.ID == protocolRequestID {
			declaration, err := decodeProtocol(frame.Response.Out)
			if err != nil {
				return false
			}
			if c.calls != nil {
				c.calls.setCapabilitiesOn(c.generation, declaration.Capabilities)
			}
			return true
		}
		if c.calls != nil {
			c.calls.completeOn(c.generation, *frame.Response)
		}
		return true
	case frame.Failure != nil:
		if c.calls != nil {
			c.calls.failOn(c.generation, *frame.Failure)
		}
		return true
	}
	return false
}
