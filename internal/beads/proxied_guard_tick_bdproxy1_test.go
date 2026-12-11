package beads

import (
	"testing"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// TestProxiedGuardTickNeverReadsCursorsFromABDPROXY1Record pins the guard's
// cursor re-read, the one production caller of the raw proxyendpoint.Probe
// primitive, behind the record's data-auth marker. That primitive takes a port,
// not a Record, so ProbeEndpoint's BDPROXY1 decline does not cover it: the
// tick must not open a plain MySQL session on a data port whose record says
// only bd's BDPROXY1 handshake is accepted there.
//
// Admission already declines a marked record (ProbeEndpoint returns
// ErrDataAuthRequired), and a bd upgrade restarts the proxy, which is a
// generation move and therefore a re-admission. So the guard can meet the
// marker on its pinned generation only if the record changes in place; the
// answer then is undecided (no dial, no demotion), the same as any other read
// that teaches nothing.
func TestProxiedGuardTickNeverReadsCursorsFromABDPROXY1Record(t *testing.T) {
	f := newGuardFixture(t)
	f.start()

	if step := f.tick(); step != proxiedGuardHeld {
		t.Fatalf("an unmarked pinned record reported %s, want held", step)
	}
	if f.cursorReads != 1 {
		t.Fatalf("cursor reads = %d after one held tick, want 1", f.cursorReads)
	}

	f.admitted.corrupt(func(r *proxyendpoint.Record) { r.ControlProto = 1 })
	if step := f.tick(); step != proxiedGuardUndecided {
		t.Fatalf("a marked record on the pinned generation reported %s, want undecided", step)
	}
	if f.cursorReads != 1 {
		t.Fatalf("cursor reads = %d, want 1: the tick dialed a BDPROXY1 data port", f.cursorReads)
	}
	if f.store.Demoted() {
		t.Fatal("a marked record demoted the store; the marker is not evidence the schema moved")
	}
}
