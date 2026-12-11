package boxchannel

import (
	"context"
	"io"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gorilla/websocket"
)

const (
	// subprotocol is the websocket subprotocol both peers must negotiate.
	subprotocol = "gc-box.v1"

	// closeProtocolError ends a connection whose peer sent an invalid frame
	// after authentication. Authentication refusals use authCloseCode.
	closeProtocolError = websocket.CloseProtocolError

	// closeWriteTimeout bounds one close or ping control write.
	closeWriteTimeout = time.Second
	// closeDrainWindow and closeDrainLimit bound how long, and how much, closeWith
	// reads from a peer that is still sending after the close frame.
	closeDrainWindow = 250 * time.Millisecond
	closeDrainLimit  = 4 << 20

	// dataWriteTimeout bounds one data frame write to a stalled peer.
	dataWriteTimeout = 30 * time.Second
)

// closeWith sends a close frame with code and no reason text, then drops the
// connection. A peer learns only the code. Before closing, it discards what the
// peer is still sending for a short, bounded time: closing a socket that holds
// unread data resets the connection, which can destroy the close frame in
// flight.
func closeWith(conn *websocket.Conn, code int) {
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, ""), time.Now().Add(closeWriteTimeout))
	drainPeer(conn)
	_ = conn.Close()
}

// drainPeer discards what the peer is still sending, for at most
// closeDrainWindow and closeDrainLimit bytes. The caller then closes conn.
func drainPeer(conn *websocket.Conn) {
	if conn.SetReadDeadline(time.Now().Add(closeDrainWindow)) == nil {
		_, _ = io.Copy(io.Discard, io.LimitReader(conn.NetConn(), closeDrainLimit))
	}
}

// newConnectionWriter returns the single writer for conn. Only its pump
// goroutine may write data frames; control frames (ping, close) go through
// gorilla's concurrency-safe WriteControl.
func newConnectionWriter(conn *websocket.Conn) *frameWriter {
	return &frameWriter{write: func(binary bool, data []byte) error {
		if err := conn.SetWriteDeadline(time.Now().Add(dataWriteTimeout)); err != nil {
			return err
		}
		kind := websocket.TextMessage
		if binary {
			kind = websocket.BinaryMessage
		}
		return conn.WriteMessage(kind, data)
	}}
}

// pump writes queued frames until ctx ends or a write fails.
func (w *frameWriter) pump(ctx context.Context) error {
	wake := w.wake()
	for {
		for {
			wrote, err := w.writeNext()
			if err != nil {
				return err
			}
			if !wrote {
				break
			}
		}
		select {
		case <-wake:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// liveness tracks the peer's last sign of life for one connection. Any
// received message or pong counts.
type liveness struct {
	mu sync.Mutex
	hb heartbeat
}

func newLiveness(interval time.Duration, misses int) *liveness {
	return &liveness{hb: heartbeat{clock: clock.Real{}, interval: interval, maxMisses: misses}}
}

func (l *liveness) alive() {
	l.mu.Lock()
	l.hb.pong()
	l.mu.Unlock()
}

func (l *liveness) dead() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hb.tick()
}

// keepAlive pings conn every interval until ctx ends. It calls onDead and
// returns once the peer has missed the configured number of intervals.
func keepAlive(ctx context.Context, conn *websocket.Conn, state *liveness, interval time.Duration, onDead func()) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if state.dead() {
			onDead()
			return
		}
		_ = conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(interval))
	}
}

// frameKind names a decoded frame for the frames metric.
func frameKind(frame controlFrame) string {
	switch {
	case frame.Request != nil:
		return "request"
	case frame.Response != nil:
		return "response"
	case frame.Hello != nil:
		return "hello"
	case frame.HubProof != nil:
		return "hub_proof"
	case frame.BoxProof != nil:
		return "box_proof"
	case frame.Cancel != nil:
		return "cancel"
	case frame.Failure != nil:
		return "failure"
	}
	return "unknown"
}
