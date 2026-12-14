package doctor

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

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
