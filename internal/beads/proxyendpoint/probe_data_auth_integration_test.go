//go:build integration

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

// Verdicts the fake listener records per connection.
const (
	verdictBD      = "bd"
	verdictForeign = "foreign"
)

// fakeBDProxy1 stands in for a beads v1.4.0 proxy data port. Like the real one
// it never greets: it reads the client-first hello and, when none arrives,
// closes the connection without a byte. Unlike the real one it reports every
// connection by what the client did, in accept order, so a test can assert
// that nothing but bd ever spoke to it.
//
// A plain MySQL client (go-sql-driver, the probe's session) waits for the
// server's greeting and so sends nothing; it is reported foreign when it gives
// up and closes, or when bdProxy1Wait passes. A client that sends anything but
// the hello is foreign too.
type fakeBDProxy1 struct {
	port int
	// verdicts receives one verdict per accepted connection.
	verdicts chan string
}

// serveFakeBDProxy1 serves ln as a BDPROXY1 data port until test cleanup. The
// listener is opened by the calling test itself so the stream listener stays
// lexically inside its one owner.
func serveFakeBDProxy1(t *testing.T, ln net.Listener) *fakeBDProxy1 {
	t.Helper()
	fake := &fakeBDProxy1{port: ln.Addr().(*net.TCPAddr).Port, verdicts: make(chan string, 64)}
	var handlers sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				defer conn.Close() //nolint:errcheck // test listener
				_ = conn.SetReadDeadline(time.Now().Add(bdProxy1Wait))
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err == nil && bdProxy1Hello.MatchString(line) {
					fake.verdicts <- verdictBD
					return
				}
				fake.verdicts <- verdictForeign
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

// connectAsBD opens one connection that speaks bd's hello, as the barrier the
// assertions read up to.
func (f *fakeBDProxy1) connectAsBD(t *testing.T) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(Host, strconv.Itoa(f.port)), time.Second)
	if err != nil {
		t.Fatalf("bd dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	token := make([]byte, 32)
	nonce := make([]byte, 16)
	_, _ = rand.Read(token)
	_, _ = rand.Read(nonce)
	if _, err := conn.Write([]byte("BDPROXY1 " + hex.EncodeToString(token) + " " + hex.EncodeToString(nonce) + "\n")); err != nil {
		t.Fatalf("bd hello: %v", err)
	}
}

// collect reads verdicts until bd's own connection has been classified and
// wantForeign foreign verdicts have arrived, then for a short grace window. It
// returns how many foreign connections were reported in total.
func (f *fakeBDProxy1) collect(t *testing.T, wantForeign int) int {
	t.Helper()
	timeout := time.After(3 * bdProxy1Wait)
	foreign, sawBD := 0, false
	for !sawBD || foreign < wantForeign {
		select {
		case v := <-f.verdicts:
			if v == verdictBD {
				sawBD = true
			} else {
				foreign++
			}
		case <-timeout:
			t.Fatalf("fake BDPROXY1 port: bd connection classified=%v, foreign=%d (want %d) before the deadline", sawBD, foreign, wantForeign)
		}
	}
	// A connection accepted ahead of bd's can still be finishing its read, so
	// keep listening for a short grace window before calling the count final.
	grace := time.After(250 * time.Millisecond)
	for {
		select {
		case v := <-f.verdicts:
			if v == verdictForeign {
				foreign++
			}
		case <-grace:
			return foreign
		}
	}
}

// TestProbeEndpointNeverSpeaksMySQLToABDPROXY1Port is B4's fence on a real
// socket: the data port of a proxy whose record carries control_proto accepts
// only bd's BDPROXY1 hello, so gc must not open a plain MySQL session on it.
// The listener reports any client that does not open with the hello; none
// may arrive, and the answer must come back without sitting out the session
// budget a silent port would cost.
func TestProbeEndpointNeverSpeaksMySQLToABDPROXY1Port(t *testing.T) {
	ln, err := net.Listen("tcp", net.JoinHostPort(Host, "0"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fake := serveFakeBDProxy1(t, ln)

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
	// The listener accepts in arrival order, so once bd's own connection is
	// classified every earlier connection has been accepted and is queued.
	fake.connectAsBD(t)
	if got := fake.collect(t, 0); got != 0 {
		t.Fatalf("the BDPROXY1 port saw %d foreign (plain MySQL) connection(s) from the probe, want 0", got)
	}
}

// TestFakeBDProxy1ListenerRecordsAnUnmarkedProbe is the control that makes the
// fence above mean something: the same kind of listener, behind a record
// WITHOUT the marker (a bd from before beads v1.4.0, whose port serves plain
// MySQL), is probed as before, and the listener reports that plain session as
// foreign.
func TestFakeBDProxy1ListenerRecordsAnUnmarkedProbe(t *testing.T) {
	ln, err := net.Listen("tcp", net.JoinHostPort(Host, "0"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	fake := serveFakeBDProxy1(t, ln)

	result := ProbeEndpoint(context.Background(), markedEndpoint(fake.port, 0), "beads")
	if errors.Is(result.Err, ErrDataAuthRequired) {
		t.Fatalf("an unmarked record was declined as BDPROXY1: %v", result.Err)
	}
	fake.connectAsBD(t)
	if got := fake.collect(t, 1); got != 1 {
		t.Fatalf("the listener reported %d foreign connection(s) for an unmarked probe, want 1: the fence above would pass vacuously", got)
	}
}
