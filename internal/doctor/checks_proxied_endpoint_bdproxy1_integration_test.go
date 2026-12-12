//go:build integration

package doctor

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// TestBeadsStoreCheckOnABDPROXY1PortIsQuickAndSilent runs the real
// beads-store check, with the real probe, against a listener that behaves
// like beads v1.4.0's proxy data port: it never greets, waits up to five
// seconds for bd's client-first `BDPROXY1 <token> <nonce>\n` hello, and closes
// anything else unanswered. It reports every connection whose first line is
// not that hello (a plain MySQL client sends nothing and waits for a
// greeting) as foreign.
//
// The check must report OK, finish well under a second, and the port must see
// no foreign connection.
func TestBeadsStoreCheckOnABDPROXY1PortIsQuickAndSilent(t *testing.T) {
	ln, err := net.Listen("tcp", net.JoinHostPort(proxyendpoint.Host, "0"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	verdicts := make(chan bool, 64) // true: bd's hello; false: foreign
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
				_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
				line, err := bufio.NewReader(conn).ReadString('\n')
				verdicts <- err == nil && strings.HasPrefix(line, "BDPROXY1 ")
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-acceptDone
		handlers.Wait()
	})

	dir := setupCity(t, "[workspace]\nname = \"test\"\n\n[beads]\nprovider = \"file\"\n")
	fixture := writeProxiedScope(t, dir, `{"root_path":"dolt","idle_timeout":-1}`, 6103, port)
	fixture = markProxiedScope(t, fixture)
	stubProxyProcess(t, fixture, "-1ns")

	spy := &spyPingStore{pingFunc: func() error { return nil }}
	c := NewBeadsStoreCheck(dir, func(_ string) (beads.StoreOpenResult, error) {
		return beads.StoreOpenResult{
			Store: spy,
			Diagnostic: beads.BeadsDiagnostic{
				Store:           beads.BeadsStoreNameBdStore,
				PreflightGate:   beads.BeadsGateProxiedProvider,
				PreflightReason: "proxied-server mode is owned by the bd provider",
			},
		}, nil
	})

	started := time.Now()
	r := c.Run(&CheckContext{})
	elapsed := time.Since(started)

	if r.Status != StatusOK {
		t.Fatalf("status = %d, want OK; msg = %s", r.Status, r.Message)
	}
	if elapsed >= time.Second {
		t.Errorf("beads-store took %v on a BDPROXY1 scope, want under 1s", elapsed)
	}
	payload, ok := r.Payload.(*BeadsStorePayload)
	if !ok || payload.Endpoint == nil {
		t.Fatalf("payload = %#v, want a proxied endpoint account", r.Payload)
	}
	if payload.Endpoint.Probe != "" {
		t.Errorf("probe = %q, want absent", payload.Endpoint.Probe)
	}

	// Barrier: connect as bd would. The listener accepts in arrival order, so
	// by the time bd's hello is classified every earlier connection has been
	// accepted; a short grace window catches one still finishing its read.
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(proxyendpoint.Host, strconv.Itoa(port)), time.Second)
	if err != nil {
		t.Fatalf("barrier dial: %v", err)
	}
	defer conn.Close() //nolint:errcheck // test client
	if _, err := conn.Write([]byte("BDPROXY1 " + strings.Repeat("a", 64) + " " + strings.Repeat("b", 32) + "\n")); err != nil {
		t.Fatalf("barrier hello: %v", err)
	}
	foreign, sawBD := 0, false
	timeout := time.After(15 * time.Second)
	var grace <-chan time.Time
	for done := false; !done; {
		select {
		case isBD := <-verdicts:
			if !isBD {
				foreign++
			} else if !sawBD {
				sawBD = true
				grace = time.After(250 * time.Millisecond)
			}
		case <-grace:
			done = true
		case <-timeout:
			t.Fatal("the fake BDPROXY1 port never classified the barrier connection")
		}
	}
	if foreign != 0 {
		t.Fatalf("the BDPROXY1 port saw %d foreign (plain MySQL) connection(s), want 0", foreign)
	}
}
