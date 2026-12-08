package doctor

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// markProxiedScope rewrites the fixture's proxy.pid with beads v1.4.0's
// control_proto marker (1), in bd's own field spelling.
func markProxiedScope(t *testing.T, fixture proxiedScopeFixture) proxiedScopeFixture {
	t.Helper()
	const controlProto = 1
	fixture.record.ControlProto = controlProto
	body, err := json.Marshal(fixture.record)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"control_proto":`+strconv.Itoa(controlProto)) {
		t.Fatalf("record %s does not carry bd's control_proto spelling", body)
	}
	if err := os.WriteFile(proxyendpoint.PIDPath(fixture.root), body, 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture
}

// bdProxy1Port stands in for a beads v1.4.0 proxy data port: it never greets,
// it waits up to five seconds for bd's client-first
// `BDPROXY1 <token> <nonce>\n` hello, and it closes anything else unanswered.
// Every connection whose first line is not that hello — a plain MySQL client
// sends nothing and waits for a greeting — is recorded as foreign.
type bdProxy1Port struct {
	port     int
	accepted atomic.Int64
	foreign  atomic.Int64
	bd       atomic.Int64
}

func startBDProxy1Port(t *testing.T) *bdProxy1Port {
	t.Helper()
	ln, err := net.Listen("tcp", net.JoinHostPort(proxyendpoint.Host, "0"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	p := &bdProxy1Port{port: ln.Addr().(*net.TCPAddr).Port}
	var handlers sync.WaitGroup
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			p.accepted.Add(1)
			handlers.Add(1)
			go func() {
				defer handlers.Done()
				defer conn.Close() //nolint:errcheck // test listener
				_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
				line, err := bufio.NewReader(conn).ReadString('\n')
				if err != nil || !strings.HasPrefix(line, "BDPROXY1 ") {
					p.foreign.Add(1)
					return
				}
				p.bd.Add(1)
			}()
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		<-acceptDone
		handlers.Wait()
	})
	return p
}

// TestBeadsStorePayloadNeverProbesABDPROXY1Proxy is WI-3's doctor fence: a
// live proxy whose record carries control_proto is reported without a probe.
// Its data port accepts only bd's BDPROXY1 handshake, so a probe would be a
// plain MySQL session that stalls for the whole session budget and teaches
// nothing.
func TestBeadsStorePayloadNeverProbesABDPROXY1Proxy(t *testing.T) {
	scope := t.TempDir()
	fixture := writeProxiedScope(t, scope, `{"root_path":"dolt","idle_timeout":-1}`, 6101, 45700)
	fixture = markProxiedScope(t, fixture)
	stubProxyProcess(t, fixture, "-1ns")
	probes := 0
	stubProbe(t, proxyendpoint.ProbeResult{Outcome: proxyendpoint.ProbeServed}, &probes)

	payload := newBeadsStorePayload(scope, proxiedTarget(), beadsStoreDiagnostic{
		Store:         beads.BeadsStoreNameBdStore,
		PreflightGate: beads.BeadsGateProxiedProvider,
	})
	ep := payload.Endpoint
	if ep == nil {
		t.Fatal("a bd-owned proxied scope reported no endpoint")
	}
	if probes != 0 {
		t.Fatalf("probes = %d, want 0: a BDPROXY1 data port must never get a plain MySQL session", probes)
	}
	if ep.Verdict != "live" {
		t.Errorf("verdict = %q, want live (%s)", ep.Verdict, ep.Detail)
	}
	if ep.Probe != "" {
		t.Errorf("probe = %q, want absent: no probe was attempted", ep.Probe)
	}
	if ep.Cursors != nil {
		t.Errorf("cursors = %v, want none without a probe", *ep.Cursors)
	}
	if ep.ControlProto != 1 {
		t.Errorf("control_proto = %d, want 1", ep.ControlProto)
	}
	if !strings.Contains(ep.Detail, "BDPROXY1") {
		t.Errorf("detail = %q, want it to name the BDPROXY1 handshake", ep.Detail)
	}

	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(encoded), `"control_proto":1`) {
		t.Errorf("payload JSON has no control_proto: %s", encoded)
	}
	if strings.Contains(string(encoded), `"probe":`) {
		t.Errorf("payload JSON carries a probe token for an unprobed endpoint: %s", encoded)
	}
}

// TestBeadsStorePayloadStillProbesAnUnmarkedProxy is the regression row: a bd
// 1.3.x proxy (no control_proto) serves plain MySQL and keeps today's probe.
func TestBeadsStorePayloadStillProbesAnUnmarkedProxy(t *testing.T) {
	scope := t.TempDir()
	fixture := writeProxiedScope(t, scope, `{"root_path":"dolt","idle_timeout":-1}`, 6102, 45710)
	stubProxyProcess(t, fixture, "-1ns")
	probes := 0
	stubProbe(t, proxyendpoint.ProbeResult{
		Outcome: proxyendpoint.ProbeServed,
		Cursors: proxyendpoint.Cursors{Main: 66, Ignored: 26},
	}, &probes)

	ep := newBeadsStorePayload(scope, proxiedTarget(), beadsStoreDiagnostic{Store: beads.BeadsStoreNameBdStore}).Endpoint
	if probes != 1 {
		t.Fatalf("probes = %d, want 1 for an unmarked proxy", probes)
	}
	if ep.Probe != "served" || ep.Cursors == nil {
		t.Fatalf("probe = %q cursors = %v, want served with cursors", ep.Probe, ep.Cursors)
	}
	if ep.ControlProto != 0 {
		t.Errorf("control_proto = %d, want 0 for an unmarked record", ep.ControlProto)
	}
}

// TestBeadsStoreCheckOnABDPROXY1PortIsQuickAndSilent runs the real
// beads-store check with the real probe against a listener that behaves like
// beads v1.4.0's data port. The check must report OK, finish its endpoint
// inspection well under a second, and never open a plain MySQL session on the
// port: the listener records any client that does not open with bd's hello.
func TestBeadsStoreCheckOnABDPROXY1PortIsQuickAndSilent(t *testing.T) {
	port := startBDProxy1Port(t)
	dir := setupCity(t, "[workspace]\nname = \"test\"\n\n[beads]\nprovider = \"file\"\n")
	fixture := writeProxiedScope(t, dir, `{"root_path":"dolt","idle_timeout":-1}`, 6103, port.port)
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
	// once this hello has been read every earlier connection was accepted.
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(proxyendpoint.Host, strconv.Itoa(port.port)), time.Second)
	if err != nil {
		t.Fatalf("barrier dial: %v", err)
	}
	if _, err := conn.Write([]byte("BDPROXY1 " + strings.Repeat("a", 64) + " " + strings.Repeat("b", 32) + "\n")); err != nil {
		t.Fatalf("barrier hello: %v", err)
	}
	defer conn.Close() //nolint:errcheck // test client
	deadline := time.Now().Add(5 * time.Second)
	for port.bd.Load() < 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if got := port.accepted.Load(); got != 1 {
		t.Fatalf("the BDPROXY1 port accepted %d connection(s), want exactly 1 (the test's bd barrier)", got)
	}
	if got := port.foreign.Load(); got != 0 {
		t.Fatalf("the BDPROXY1 port saw %d foreign (plain MySQL) connection(s), want 0", got)
	}
}
