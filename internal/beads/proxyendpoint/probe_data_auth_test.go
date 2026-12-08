package proxyendpoint

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"regexp"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// bdProxy1Hello is the client-first line beads v1.4.0 requires on a proxy's
// data port before it dials Dolt or writes a single MySQL byte:
// `BDPROXY1 <64-hex token> <32-hex nonce>\n` (beads#7885).
var bdProxy1Hello = regexp.MustCompile(`^BDPROXY1 [0-9a-f]{64} [0-9a-f]{32}\n$`)

// bdProxy1Wait is how long beads v1.4.0's proxy waits for the hello before it
// closes a connection unanswered.
const bdProxy1Wait = 5 * time.Second

// fakeBDProxy1Listener stands in for a beads v1.4.0 proxy data port. Like the
// real one it never greets: it reads the client-first hello and, when none
// arrives, closes the connection without a byte. Unlike the real one it
// records every connection by what the client did, so a test can assert that
// nothing but bd ever spoke to it.
//
// A plain MySQL client (go-sql-driver, the probe's session) waits for the
// server's greeting and so sends nothing; it is recorded as foreign when it
// gives up and closes, or when bdProxy1Wait passes. A client that sends
// anything other than the hello is foreign too.
type fakeBDProxy1Listener struct {
	port     int
	accepted atomic.Int64
	foreign  atomic.Int64
	bd       atomic.Int64
}

func startFakeBDProxy1Listener(t *testing.T) *fakeBDProxy1Listener {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(Host, "0"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fake := &fakeBDProxy1Listener{port: ln.Addr().(*net.TCPAddr).Port}
	var handlers sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			fake.accepted.Add(1)
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				defer conn.Close() //nolint:errcheck // test listener
				_ = conn.SetReadDeadline(time.Now().Add(bdProxy1Wait))
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err == nil && bdProxy1Hello.MatchString(line) {
					fake.bd.Add(1)
					return
				}
				fake.foreign.Add(1)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-acceptDone
		handlers.Wait()
	})
	return fake
}

// barrier proves every connection made before it has been accepted and
// classified. It connects as bd would: the listener accepts in arrival order,
// so any earlier connection — a plain MySQL dial included — was accepted ahead
// of it and is counted once every accepted connection has a verdict.
func (f *fakeBDProxy1Listener) barrier(t *testing.T) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(Host, strconv.Itoa(f.port)), time.Second)
	if err != nil {
		t.Fatalf("barrier dial: %v", err)
	}
	defer conn.Close() //nolint:errcheck // test client
	token := make([]byte, 32)
	nonce := make([]byte, 16)
	_, _ = rand.Read(token)
	_, _ = rand.Read(nonce)
	if _, err := conn.Write([]byte("BDPROXY1 " + hex.EncodeToString(token) + " " + hex.EncodeToString(nonce) + "\n")); err != nil {
		t.Fatalf("barrier hello: %v", err)
	}
	// Every connection accepted before the barrier is classified once its
	// client closes or bdProxy1Wait passes, so wait for the counts to settle
	// rather than for the barrier's own verdict alone.
	deadline := time.Now().Add(2 * bdProxy1Wait)
	for time.Now().Before(deadline) {
		if f.bd.Load() >= 1 && f.bd.Load()+f.foreign.Load() == f.accepted.Load() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the fake BDPROXY1 listener did not settle: accepted=%d bd=%d foreign=%d", f.accepted.Load(), f.bd.Load(), f.foreign.Load())
}

// markedEndpoint is a live endpoint whose record carries beads v1.4.0's
// control_proto marker and names port.
func markedEndpoint(port, controlProto int) Endpoint {
	return Endpoint{
		Record: Record{
			PID:          4242,
			Port:         port,
			Schema:       SchemaV2,
			Kind:         RecordKind,
			Birth:        BirthToken("boot-1", "99887766"),
			ControlPort:  port + 1,
			ControlProto: controlProto,
		},
		Verdict: VerdictLive,
	}
}

// TestProbeEndpointNeverSpeaksMySQLToABDPROXY1Port is B4's fence: the data
// port of a proxy whose record carries control_proto accepts only bd's
// BDPROXY1 hello, so gc must not open a plain MySQL session against it. The
// listener records any client that does not open with the hello; none may
// arrive, and the answer must come back without sitting out the session
// budget a silent port would cost.
func TestProbeEndpointNeverSpeaksMySQLToABDPROXY1Port(t *testing.T) {
	fake := startFakeBDProxy1Listener(t)

	started := time.Now()
	result := ProbeEndpoint(context.Background(), markedEndpoint(fake.port, 1), "beads")
	elapsed := time.Since(started)

	if result.Outcome != ProbeUnknown {
		t.Errorf("outcome = %v, want unknown: a port gc cannot speak to proves nothing about the proxy", result.Outcome)
	}
	if !errors.Is(result.Err, ErrDataAuthRequired) {
		t.Errorf("err = %v, want ErrDataAuthRequired", result.Err)
	}
	if elapsed >= time.Second {
		t.Errorf("ProbeEndpoint took %v on a BDPROXY1 port, want well under 1s: it must not wait for a greeting that never comes", elapsed)
	}
	fake.barrier(t)
	if got := fake.foreign.Load(); got != 0 {
		t.Fatalf("the BDPROXY1 port saw %d foreign (plain MySQL) connection(s) from the probe, want 0", got)
	}
	if got := fake.accepted.Load(); got != 1 {
		t.Fatalf("the BDPROXY1 port accepted %d connection(s), want exactly 1 (the test's own bd barrier)", got)
	}
}

// TestFakeBDProxy1ListenerRecordsAnUnmarkedProbe is the control that makes the
// test above mean something: the same listener, behind a record WITHOUT the
// marker (a bd from before beads v1.4.0, whose port serves plain MySQL), is
// probed as before, and the listener records that plain session as foreign.
func TestFakeBDProxy1ListenerRecordsAnUnmarkedProbe(t *testing.T) {
	fake := startFakeBDProxy1Listener(t)

	result := ProbeEndpoint(context.Background(), markedEndpoint(fake.port, 0), "beads")
	if errors.Is(result.Err, ErrDataAuthRequired) {
		t.Fatalf("an unmarked record was declined as BDPROXY1: %v", result.Err)
	}
	fake.barrier(t)
	if got := fake.foreign.Load(); got != 1 {
		t.Fatalf("the listener recorded %d foreign connection(s) for an unmarked probe, want 1: the fence above would pass vacuously", got)
	}
}

// TestProbeEndpointDeclinesEveryMarkerWithoutBuildingIO pins the decline below
// the socket: for any non-zero marker, including one this package has not
// seen, ProbeEndpoint never even builds the IO that would dial. An unmarked
// record still does.
func TestProbeEndpointDeclinesEveryMarkerWithoutBuildingIO(t *testing.T) {
	for _, tc := range []struct {
		name      string
		proto     int
		wantBuilt int
	}{
		{name: "beads v1.4.0 marker", proto: 1, wantBuilt: 0},
		{name: "a marker this package has not seen", proto: 7, wantBuilt: 0},
		{name: "no marker (bd <= 1.3.x)", proto: 0, wantBuilt: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			built := 0
			newIO := func(_ int, _ string) ProbeIO {
				built++
				return ProbeIO{
					Session: func(context.Context) (Cursors, error) { return Cursors{Main: 66, Ignored: 26}, nil },
					Dial:    func(context.Context) error { t.Error("confirming dial on a served session"); return nil },
				}
			}
			result := probeEndpointWith(context.Background(), markedEndpoint(45123, tc.proto), "beads", newIO)
			if built != tc.wantBuilt {
				t.Fatalf("probe IO built %d time(s), want %d", built, tc.wantBuilt)
			}
			if tc.wantBuilt == 0 {
				if result.Outcome != ProbeUnknown || !errors.Is(result.Err, ErrDataAuthRequired) {
					t.Fatalf("result = %v/%v, want unknown/ErrDataAuthRequired", result.Outcome, result.Err)
				}
				return
			}
			if result.Outcome != ProbeServed {
				t.Fatalf("outcome = %v, want served for an unmarked record", result.Outcome)
			}
		})
	}
}
