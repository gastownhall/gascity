package proxyendpoint

import (
	"context"
	"errors"
	"testing"
)

// markedEndpoint is a live endpoint whose record names port and carries
// controlProto as beads v1.4.0's control_proto marker (0 is no marker).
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

// TestProbeEndpointDeclinesEveryMarkerWithoutBuildingIO pins the BDPROXY1
// decline below the socket: for any non-zero marker, including one this
// package has not seen, ProbeEndpoint never even builds the IO that would
// dial, so no plain MySQL session can reach a port that accepts only bd. An
// unmarked record (bd <= 1.3.x) is still probed. The real-socket proof, with a
// listener that records any foreign handshake, is
// TestProbeEndpointNeverSpeaksMySQLToABDPROXY1Port (integration tag).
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
					Session: func(context.Context) (CursorReport, error) {
						return CursorReport{Cursors: Cursors{Main: 66, Ignored: 26}}, nil
					},
					Dial: func(context.Context) error { t.Error("confirming dial on a served session"); return nil },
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
