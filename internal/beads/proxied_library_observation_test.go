package beads

import (
	"context"
	"testing"

	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// libraryPinForTest admits a BDPROXY1 record and returns the library pin.
func libraryPinForTest(t *testing.T) (*admissionFixture, Pin) {
	t.Helper()
	f := newAdmissionFixture(t, "-1")
	f.record.ControlProto = proxyendpoint.LinkedLibraryControlProto
	f.persist()
	in := baseAdmissionInput(f, &admissionOps{})
	in.LongLived = true
	in.Probe = func(context.Context, proxyendpoint.Endpoint, string) proxyendpoint.ProbeResult {
		t.Fatal("admission probed a BDPROXY1 data port")
		return proxyendpoint.ProbeResult{}
	}
	pin, err := Admit(context.Background(), in)
	if err != nil || !pin.ViaLibrary() {
		t.Fatalf("Admit = (viaLibrary=%v, %v), want a library pin", pin.ViaLibrary(), err)
	}
	return f, pin
}

// TestProxiedLibraryOpenGate is PHASE3 P3-21's gate: a library pin was never
// probed, so once the linked library's proxied arm has opened the database,
// the lane reads both cursor lanes through that handle's own pool and holds
// them to this binary's pinned pair, as admission holds a probed pin. The
// library's own open refuses a main lane behind it (migrate consent) or ahead
// of it (schema skew); what only this gate sees is the IGNORED lane, which the
// library may apply in place without consent (design risk 8), and a database
// other than the one admission pinned.
func TestProxiedLibraryOpenGate(t *testing.T) {
	_, pin := libraryPinForTest(t)
	main, ignored := PinnedSchemaCursors()
	pinned := proxyendpoint.Cursors{Main: main, Ignored: ignored}

	for _, tc := range []struct {
		name     string
		report   proxyendpoint.CursorReport
		database string
		verdict  ProxiedVerdict
		lane     string
		dir      string
	}{
		{name: "the pinned pair on the pinned database", report: proxyendpoint.CursorReportForTest(pinned, proxyendpoint.CursorReality{}), database: "beads"},
		{
			name: "an ignored lane behind", report: proxyendpoint.CursorReportForTest(proxyendpoint.Cursors{Main: main, Ignored: ignored - 1}, proxyendpoint.CursorReality{}),
			database: "beads", verdict: ProxiedVerdictSchemaSkew, lane: ProxiedSkewLaneIgnored, dir: ProxiedSkewDirBehind,
		},
		{
			name: "a main lane ahead", report: proxyendpoint.CursorReportForTest(proxyendpoint.Cursors{Main: main + 1, Ignored: ignored}, proxyendpoint.CursorReality{}),
			database: "beads", verdict: ProxiedVerdictSchemaSkew, lane: ProxiedSkewLaneMain, dir: ProxiedSkewDirAhead,
		},
		{
			name: "another database", report: proxyendpoint.CursorReportForTest(pinned, proxyendpoint.CursorReality{}),
			database: "other", verdict: ProxiedVerdictNotOurs,
		},
		{
			name: "a reality nobody evaluated", report: proxyendpoint.CursorReport{Cursors: pinned},
			database: "beads", verdict: ProxiedVerdictSchemaUnverified,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observed, err := ProxiedLibraryOpenGate(pin, tc.report, tc.database)
			if tc.verdict == "" {
				if err != nil {
					t.Fatalf("gate = %v, want admitted", err)
				}
				if observed.Cursors() != pinned {
					t.Fatalf("observed pin cursors = %s, want the read pair %s", observed.Cursors(), pinned)
				}
				if !observed.ViaLibrary() || observed.Generation() != pin.Generation() {
					t.Fatal("the observed pin is not the admitted library pin")
				}
				return
			}
			verdict, ok := ProxiedVerdictOf(err)
			if !ok || verdict.Verdict != tc.verdict || verdict.Lane != tc.lane || verdict.Dir != tc.dir {
				t.Fatalf("gate = %v, want verdict %s lane %q dir %q", err, tc.verdict, tc.lane, tc.dir)
			}
		})
	}

	t.Run("a plain pin is not this gate's", func(t *testing.T) {
		f := newAdmissionFixture(t, "-1")
		probes := 0
		in := baseAdmissionInput(f, &admissionOps{})
		in.Probe = servedProbe(pinnedCursors(), &probes)
		plain, err := Admit(context.Background(), in)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ProxiedLibraryOpenGate(plain, proxyendpoint.CursorReport{}, ""); err == nil {
			t.Fatal("the library gate admitted a plain pin; its cursors came from the probe")
		}
	})
}

// TestProxiedGuardTickReadsALibraryPinsCursorsOverItsPool is P3-21's guard
// half: a library pin's data port serves only BDPROXY1, so the tick never runs
// its plain probe session there. It re-reads the cursors through the native
// leaf's own pool instead, and stands the handle down when they move.
func TestProxiedGuardTickReadsALibraryPinsCursorsOverItsPool(t *testing.T) {
	f := newGuardFixture(t)
	f.libraryPin(t)
	poolReads := 0
	poolCursors := pinnedCursors()
	f.libraryCursors = func(context.Context, *NativeDoltStore) (proxyendpoint.Cursors, error) {
		poolReads++
		return poolCursors, nil
	}
	f.start()

	if step := f.tick(); step != proxiedGuardHeld {
		t.Fatalf("a library pin at its pinned cursors reported %s, want held", step)
	}
	if poolReads != 1 || f.cursorReads != 0 || f.probes != 0 {
		t.Fatalf("pool reads=%d probe-session cursor reads=%d probes=%d, want 1/0/0: the tick dialed a BDPROXY1 data port",
			poolReads, f.cursorReads, f.probes)
	}

	poolCursors.Ignored--
	if step := f.tick(); step != proxiedGuardStoodDown {
		t.Fatalf("a library pin whose ignored lane moved reported %s, want stood down", step)
	}
	if verdict := f.store.Verdict(); verdict == nil || verdict.Verdict != ProxiedVerdictSchemaSkew {
		t.Fatalf("verdict = %v, want schema_skew", verdict)
	}
}
