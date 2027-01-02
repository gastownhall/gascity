//go:build integration

package boxchannel

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"net"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/testutil"
	"github.com/gorilla/websocket"
)

// lifetimeConn is the hub's side of a pipe, beneath trackedConn. It reports
// how many slots were held when the hub closed it.
type lifetimeConn struct {
	net.Conn
	hub          *Hub
	once         sync.Once
	closeEntered chan int
	closed       chan struct{}
}

// Read and Write exist to name this socket in a goroutine's stack.
func (c *lifetimeConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	return n, err
}

func (c *lifetimeConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	return n, err
}

func (c *lifetimeConn) Close() error {
	first := false
	c.once.Do(func() { first = true })
	if first {
		c.closeEntered <- preAuthSlots(c.hub)
	}
	err := c.Conn.Close()
	if first {
		close(c.closed)
	}
	return err
}

// lifetimeRig is a hub with MaxPreAuth=1 whose first peer is on a pipe, which
// buffers nothing: a peer that does not read stalls the hub's next write.
type lifetimeRig struct {
	*facadeRig
	raw    *lifetimeConn
	client net.Conn
}

// newLifetimeRig leaves the real timer in place when timers is nil.
func newLifetimeRig(t *testing.T, deadline time.Duration, timers *lifetimeTimers) lifetimeRig {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = server.Close(); _ = client.Close() })
	raw := &lifetimeConn{Conn: server, closeEntered: make(chan int, 1), closed: make(chan struct{})}
	rig := newFacadeRigPrepared(t, func(cfg *HubConfig) {
		cfg.HandshakeDeadline, cfg.MaxPreAuth = deadline, 1
	}, func(hub *Hub) {
		raw.hub = hub
		if timers != nil {
			hub.afterFunc = timers.arm
		}
	}, func(listener net.Listener) net.Listener {
		return &preAuthPhaseListener{Listener: listener, first: raw}
	})
	if err := client.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	return lifetimeRig{facadeRig: rig, raw: raw, client: client}
}

// lifetimePeer is an ordinary TLS 1.3 client on the pipe that can also write
// records Go's client never sends.
type lifetimePeer struct {
	*tls.Conn
	records *lifetimeRecords
	keys    *lifetimeKeyLog
}

// lifetimeRecords counts the application-epoch records the client's TLS stack
// writes once armed, which is the next record's sequence number.
type lifetimeRecords struct {
	net.Conn
	mu    sync.Mutex
	armed bool
	sent  uint64
}

func (c *lifetimeRecords) Write(p []byte) (int, error) {
	c.mu.Lock()
	if c.armed {
		for rest := p; len(rest) >= 5; rest = rest[5+int(binary.BigEndian.Uint16(rest[3:5])):] {
			if rest[0] == 23 {
				c.sent++
			}
		}
	}
	c.mu.Unlock()
	return c.Conn.Write(p)
}

type lifetimeKeyLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (k *lifetimeKeyLog) Write(p []byte) (int, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.buf.Write(p)
}

func newLifetimePeer(t *testing.T, rig lifetimeRig) *lifetimePeer {
	t.Helper()
	peer := &lifetimePeer{records: &lifetimeRecords{Conn: rig.client}, keys: &lifetimeKeyLog{}}
	config := facadeClientTLS(t, rig.facadeRig)
	config.KeyLogWriter = peer.keys
	peer.Conn = tls.Client(peer.records, config)
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	if err := peer.HandshakeContext(ctx); err != nil {
		t.Fatalf("TLS handshake: %v", err)
	}
	peer.records.mu.Lock()
	peer.records.armed = true
	peer.records.mu.Unlock()
	return peer
}

func (p *lifetimePeer) send(t *testing.T, request string) {
	t.Helper()
	if _, err := io.WriteString(p.Conn, request); err != nil {
		t.Fatalf("sending the request: %v", err)
	}
}

const lifetimeUpgradeRequest = "GET / HTTP/1.1\r\nHost: probe\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
	"Sec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\nSec-WebSocket-Protocol: " + subprotocol + "\r\n\r\n"

func lifetimeExpand(t *testing.T, newHash func() hash.Hash, secret []byte, label string, n int) []byte {
	t.Helper()
	full := "tls13 " + label
	info := binary.BigEndian.AppendUint16(nil, uint16(n))
	info = append(info, byte(len(full)))
	info = append(append(info, full...), 0)
	out, err := hkdf.Expand(newHash, secret, string(info), n)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// sendKeyUpdate writes the RFC 8446 record of a KeyUpdate that requests one
// back, which crypto/tls answers from inside the hub's Read.
func (p *lifetimePeer) sendKeyUpdate(t *testing.T) {
	t.Helper()
	newHash, keyLen := sha256.New, 16
	switch suite := p.ConnectionState().CipherSuite; suite {
	case tls.TLS_AES_128_GCM_SHA256:
	case tls.TLS_AES_256_GCM_SHA384:
		newHash, keyLen = sha512.New384, 32
	default:
		t.Fatalf("this peer seals AES-GCM records only, negotiated %x", suite)
	}
	p.keys.mu.Lock()
	logged := p.keys.buf.String()
	p.keys.mu.Unlock()
	var secret []byte
	for _, line := range strings.Split(logged, "\n") {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "CLIENT_TRAFFIC_SECRET_0" {
			var err error
			if secret, err = hex.DecodeString(f[2]); err != nil {
				t.Fatal(err)
			}
		}
	}
	if secret == nil {
		t.Fatal("no client traffic secret in the key log")
	}
	block, err := aes.NewCipher(lifetimeExpand(t, newHash, secret, "key", keyLen))
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := lifetimeExpand(t, newHash, secret, "iv", 12)
	p.records.mu.Lock()
	sequence := p.records.sent
	p.records.mu.Unlock()
	for i := range 8 {
		nonce[len(nonce)-1-i] ^= byte(sequence >> (8 * i))
	}
	// handshake message key_update(update_requested), content type handshake
	inner := []byte{24, 0, 0, 1, 1, 22}
	header := []byte{23, 3, 3, 0, byte(len(inner) + aead.Overhead())}
	record := aead.Seal(append([]byte(nil), header...), nonce, inner, header)
	if _, err := p.records.Conn.Write(record); err != nil {
		t.Fatalf("sending the KeyUpdate: %v", err)
	}
}

// lifetimeStall is a peer that never authenticates. Frames name the call on the
// raw connection the hub must then be inside: one goroutine's stack holds all.
type lifetimeStall struct {
	name   string
	frames []string
	// beyondPhases marks a stall that no phase deadline reaches.
	beyondPhases bool
	stall        func(t *testing.T, rig lifetimeRig)
}

func lifetimeStalls() []lifetimeStall {
	const (
		reading = "boxchannel.(*lifetimeConn).Read("
		writing = "boxchannel.(*lifetimeConn).Write("
	)
	return []lifetimeStall{
		{
			name:   "row 1 silent",
			frames: []string{reading, "crypto/tls.(*Conn).serverHandshake("},
			stall:  func(*testing.T, lifetimeRig) {},
		},
		{
			name:         "row 2 undecryptable record",
			frames:       []string{writing, "crypto/tls.(*Conn).sendAlert", "crypto/tls.(*Conn).Read("},
			beyondPhases: true,
			stall: func(t *testing.T, rig lifetimeRig) {
				newLifetimePeer(t, rig)
				if _, err := rig.client.Write(append([]byte{23, 3, 3, 0, 32}, make([]byte, 32)...)); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:         "row 3 KeyUpdate before a request",
			frames:       []string{writing, "crypto/tls.(*Conn).handleKeyUpdate(", "crypto/tls.(*Conn).Read("},
			beyondPhases: true,
			stall: func(t *testing.T, rig lifetimeRig) {
				newLifetimePeer(t, rig).sendKeyUpdate(t)
			},
		},
		{
			name:   "row 4a refusal never read",
			frames: []string{writing, "net/http.(*response).finishRequest("},
			stall: func(t *testing.T, rig lifetimeRig) {
				newLifetimePeer(t, rig).send(t, "GET / HTTP/1.1\r\nHost: probe\r\n\r\n")
			},
		},
		{
			name:         "row 4b upgrade response never read",
			frames:       []string{writing, "websocket.(*Upgrader).Upgrade("},
			beyondPhases: true,
			stall: func(t *testing.T, rig lifetimeRig) {
				newLifetimePeer(t, rig).send(t, lifetimeUpgradeRequest)
			},
		},
		{
			name:         "row 5a KeyUpdate before hello",
			frames:       []string{writing, "crypto/tls.(*Conn).handleKeyUpdate(", "boxchannel.(*hubConnection).authenticate("},
			beyondPhases: true,
			stall: func(t *testing.T, rig lifetimeRig) {
				peer := newLifetimePeer(t, rig)
				peer.send(t, lifetimeUpgradeRequest)
				response, err := http.ReadResponse(bufio.NewReader(peer.Conn), &http.Request{Method: http.MethodGet})
				if err != nil || response.StatusCode != http.StatusSwitchingProtocols {
					t.Fatalf("upgrade: response=%v err=%v", response, err)
				}
				peer.sendKeyUpdate(t)
			},
		},
		{
			name:   "row 5b hub proof never read",
			frames: []string{writing, "boxchannel.(*frameWriter).pump("},
			stall: func(t *testing.T, rig lifetimeRig) {
				_, message, _, _, _ := authFixture(t)
				dialer := websocket.Dialer{
					TLSClientConfig: facadeClientTLS(t, rig.facadeRig),
					Subprotocols:    []string{subprotocol},
					NetDialContext:  func(context.Context, string, string) (net.Conn, error) { return rig.client, nil },
				}
				// Not closed here: its close_notify would wait on the pipe.
				connection, response, err := dialer.DialContext(t.Context(), rig.config.Endpoint, nil)
				if err != nil {
					t.Fatal(err)
				}
				_ = response.Body.Close()
				if err := writePeerControl(connection, controlFrame{Hello: &message}); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:   "row 6 declared body never sent",
			frames: []string{reading, "net/http.(*response).finishRequest("},
			stall: func(t *testing.T, rig lifetimeRig) {
				peer := newLifetimePeer(t, rig)
				peer.send(t, "POST / HTTP/1.1\r\nHost: probe\r\nContent-Length: 8\r\n\r\n")
				go func() { _, _ = io.Copy(io.Discard, peer.Conn) }()
			},
		},
	}
}

// awaitLifetimeStall returns once one goroutine's stack holds every frame.
func awaitLifetimeStall(t *testing.T, frames []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	buf := make([]byte, 4<<20)
	for {
		for _, goroutine := range strings.Split(string(buf[:runtime.Stack(buf, true)]), "\n\n") {
			held := 0
			for _, frame := range frames {
				if strings.Contains(goroutine, frame) {
					held++
				}
			}
			if held == len(frames) {
				return
			}
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("the hub never blocked in %v", frames)
		}
	}
}

// awaitLifetimeHandshakeSlot returns once no handler holds a handshake slot. An
// upgraded peer's is freed when its handler returns, which can be after the
// accept slot is free.
func awaitLifetimeHandshakeSlot(t *testing.T, hub *Hub) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	ticker := time.NewTicker(time.Millisecond)
	defer ticker.Stop()
	for {
		hub.inner.preauth.mu.Lock()
		held := len(hub.inner.preauth.active)
		hub.inner.preauth.mu.Unlock()
		if held == 0 {
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("handlers still hold %d handshake slots", held)
		}
	}
}

func assertLifetimeRefusesAtAccept(t *testing.T, rig lifetimeRig) {
	t.Helper()
	conn, err := (&net.Dialer{Timeout: testutil.GoroutineRaceTimeout}).DialContext(t.Context(), "tcp", rig.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Read(make([]byte, 1))
	var timeout net.Error
	if err == nil || errors.As(err, &timeout) && timeout.Timeout() {
		t.Fatalf("a second connection was not closed at accept: %v", err)
	}
}

// With no phase deadline able to act, only the connection's lifetime can free
// the sole slot.
func TestHubLifetimeFreesTheSlotOfEveryStalledPeer(t *testing.T) {
	for _, row := range lifetimeStalls() {
		t.Run(row.name, func(t *testing.T) {
			timers := &lifetimeTimers{}
			rig := newLifetimeRig(t, time.Hour, timers)
			row.stall(t, rig)
			awaitLifetimeStall(t, row.frames)
			assertPreAuthPhaseSlot(t, rig.facadeRig, 1)
			assertLifetimeRefusesAtAccept(t, rig)
			// The refused connection armed none.
			timer := timers.only(t)
			if want := 3 * rig.config.HandshakeDeadline; timer.after != want {
				t.Fatalf("lifetime = %s, want %s", timer.after, want)
			}
			expired := lifetimeExpiry(timer)
			select {
			case held := <-rig.raw.closeEntered:
				if held != 1 {
					t.Errorf("slots held as the socket closed = %d, want 1", held)
				}
			case <-time.After(testutil.GoroutineRaceTimeout):
				t.Fatal("expiry did not close the raw connection")
			}
			awaitLifetimeSignal(t, rig.raw.closed, "raw Close returning")
			awaitLifetimeSignal(t, expired, "the expiry returning")
			awaitPreAuthTransportSocketsClosed(t, rig.facadeRig)
			assertPreAuthPhaseSlot(t, rig.facadeRig, 0)
			awaitLifetimeHandshakeSlot(t, rig.hub)
			_, message, _, _, _ := authFixture(t)
			if _, _, _, err := rig.dial(t, message); err != nil {
				t.Fatalf("fresh peer after the expiry: %v", err)
			}
		})
	}
}

func TestHubLifetimeRealClockEndsStallsNoPhaseDeadlineReaches(t *testing.T) {
	const (
		deadline = time.Second
		lifetime = 3 * deadline
		hang     = lifetime + 5*time.Second // a guard, not a promise
	)
	for _, row := range lifetimeStalls() {
		if !row.beyondPhases {
			continue
		}
		t.Run(row.name, func(t *testing.T) {
			// The pipe is accepted as soon as Serve runs, so this is no later
			// than the moment the lifetime starts.
			started := time.Now()
			rig := newLifetimeRig(t, deadline, nil)
			row.stall(t, rig)
			awaitLifetimeStall(t, row.frames)
			select {
			case held := <-rig.raw.closeEntered:
				elapsed := time.Since(started)
				if elapsed < lifetime || held != 1 {
					t.Errorf("socket closed after %s holding %d slots, want no earlier than %s holding 1", elapsed, held, lifetime)
				}
				t.Logf("freed after %s, lifetime %s", elapsed, lifetime)
			case <-time.After(time.Until(started.Add(hang))):
				t.Fatalf("slot still held %s after the dial (HandshakeDeadline %s, lifetime %s): slots=%d",
					time.Since(started), deadline, lifetime, preAuthSlots(rig.hub))
			}
			awaitLifetimeSignal(t, rig.raw.closed, "raw Close returning")
			awaitPreAuthTransportSocketsClosed(t, rig.facadeRig)
			assertPreAuthPhaseSlot(t, rig.facadeRig, 0)
		})
	}
}

func TestHubLifetimeLeavesAnAuthenticatedBoxAlone(t *testing.T) {
	timers := &lifetimeTimers{}
	rig := newFacadeRigPrepared(t, func(cfg *HubConfig) { cfg.MaxPreAuth = 1 },
		func(hub *Hub) { hub.afterFunc = timers.arm })
	_, message, _, _, _ := authFixture(t)
	peer := rig.handshake(t, message)
	rig.ready(t, message, peer)
	timer := timers.only(t)
	if !timer.stopped.Load() {
		t.Error("authentication left the lifetime timer running")
	}
	awaitLifetimeSignal(t, lifetimeExpiry(timer), "the stale expiry returning")

	ctx, cancel := context.WithTimeout(t.Context(), testutil.GoroutineRaceTimeout)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := rig.hub.Exec(ctx, message.Session, message.LaunchID, []string{"after-expiry"}, nil)
		done <- err
	}()
	frame, err := readPeerControl(peer)
	if err != nil || frame.Request == nil || frame.Request.Op != "exec" {
		t.Fatalf("exec after a stale expiry = %+v, %v", frame, err)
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
		t.Fatal("exec did not finish")
	}
}

func TestHubLifetimeNoTimerOutlivesServe(t *testing.T) {
	timers := &lifetimeTimers{}
	rig := newFacadeRigPrepared(t, nil, func(hub *Hub) { hub.afterFunc = timers.arm })
	_, message, _, _, _ := authFixture(t)
	rig.handshake(t, message)
	preAuthTransportPeer(t, rig, "accepted")
	preAuthTransportPeer(t, rig, "tls")
	rig.stop()
	select {
	case err := <-rig.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testutil.GoroutineRaceTimeout):
		t.Fatal("Serve did not return")
	}
	armed := timers.all()
	if len(armed) != 3 {
		t.Fatalf("lifetime timers armed for 3 accepted connections = %d", len(armed))
	}
	for i, timer := range armed {
		if !timer.stopped.Load() {
			t.Errorf("Serve returned with lifetime timer %d still armed", i)
		}
	}
}

// lifetimeWire keeps every byte the client received.
type lifetimeWire struct {
	net.Conn
	received bytes.Buffer
}

func (c *lifetimeWire) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.received.Write(p[:n])
	return n, err
}

// net/http sets a long-past read deadline to abort its background read. Taken
// for a phase's end it would cut the close_notify that follows the response.
func TestHubLifetimeReadingPeerGetsItsResponseThenCloseNotify(t *testing.T) {
	rig := newFacadeRig(t, nil)
	conn, err := (&net.Dialer{Timeout: testutil.GoroutineRaceTimeout}).DialContext(t.Context(), "tcp", rig.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(testutil.GoroutineRaceTimeout)); err != nil {
		t.Fatal(err)
	}
	wire := &lifetimeWire{Conn: conn}
	peer := tls.Client(wire, facadeClientTLS(t, rig))
	if _, err := io.WriteString(peer, "GET / HTTP/1.1\r\nHost: probe\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(peer)
	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatal(err)
	}
	_, drainErr := io.Copy(io.Discard, response.Body)
	if closeErr := response.Body.Close(); drainErr != nil || closeErr != nil || response.StatusCode != http.StatusBadRequest {
		t.Fatalf("refusal: status=%d drain=%v close=%v", response.StatusCode, drainErr, closeErr)
	}
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatalf("reading to the server's close: %v", err)
	}
	var last []byte
	for rest := wire.received.Bytes(); len(rest) >= 5; {
		n := 5 + int(binary.BigEndian.Uint16(rest[3:5]))
		if n > len(rest) {
			t.Fatalf("truncated record of %d bytes, %d received", n, len(rest))
		}
		last, rest = rest[:n], rest[n:]
	}
	// An encrypted TLS 1.3 alert: 2 bytes, the content type and a 16 byte tag.
	if len(last) != 5+19 || last[0] != 23 {
		t.Fatalf("last record on the wire is %d bytes, want the 19 byte close_notify alert", len(last))
	}
}
