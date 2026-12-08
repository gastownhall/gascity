package doctor

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

func TestBeadsNativeStandDownCheckNoMarkerIsOK(t *testing.T) {
	check := NewBeadsNativeStandDownCheck(t.TempDir())
	r := check.Run(&CheckContext{})
	if r.Name != "beads-native-standdown" || r.Status != StatusOK {
		t.Fatalf("result = %s/%v %q, want beads-native-standdown OK", r.Name, r.Status, r.Message)
	}
}

func TestBeadsNativeStandDownCheckLiveControllerWarnsWithEveryScope(t *testing.T) {
	city := t.TempDir()
	at := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	if err := beads.WriteNativeStandDownMarker(city, os.Getpid(), []beads.NativeStandDown{
		{Scope: city, Gate: "bd_series", Reason: "bd 1.4.x is a newer release series than this gc's linked beads library v1.3.2", At: at},
		{Scope: city + "/rigs/fe", Gate: "schema_compat", Reason: "database main-lane schema is v74, ahead of the linked beads library's v66", At: at},
	}); err != nil {
		t.Fatal(err)
	}
	r := NewBeadsNativeStandDownCheck(city).Run(&CheckContext{})
	if r.Status != StatusWarning {
		t.Fatalf("status = %v, want Warning: %q", r.Status, r.Message)
	}
	if !strings.Contains(r.Message, "2 scope") || !strings.Contains(r.Message, "bd CLI") {
		t.Fatalf("message = %q, want the count and the bd CLI", r.Message)
	}
	joined := strings.Join(r.Details, "\n")
	for _, want := range []string{city, "rigs/fe", "bd_series", "schema_compat", "v74", "edge-payload"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("details %q missing %q", joined, want)
		}
	}
	if !strings.Contains(r.FixHint, "gc stop") {
		t.Fatalf("fix hint = %q, want the restart procedure", r.FixHint)
	}
	// The latch is process-wide: restarting the city under the same
	// supervisor does not clear it by itself. The hint must say what does.
	for _, want := range []string{"bd_series and schema_compat both pass", "supervisor"} {
		if !strings.Contains(r.FixHint, want) {
			t.Fatalf("fix hint = %q, want it to say %q", r.FixHint, want)
		}
	}
}

func TestBeadsNativeStandDownCheckStaleMarkerIsOK(t *testing.T) {
	city := t.TempDir()
	if err := beads.WriteNativeStandDownMarker(city, 1<<30, []beads.NativeStandDown{{Scope: city, Gate: "bd_series", Reason: "x", At: time.Now()}}); err != nil {
		t.Fatal(err)
	}
	r := NewBeadsNativeStandDownCheck(city).Run(&CheckContext{})
	if r.Status != StatusOK || !strings.Contains(r.Message, "stale") {
		t.Fatalf("result = %v %q, want OK naming a stale marker", r.Status, r.Message)
	}
}

func TestBeadsNativeStandDownCheckUnreadableMarkerWarns(t *testing.T) {
	city := t.TempDir()
	path := beads.NativeStandDownMarkerPath(city)
	if err := os.MkdirAll(strings.TrimSuffix(path, "/beads-native-standdown.json"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := NewBeadsNativeStandDownCheck(city).Run(&CheckContext{})
	if r.Status != StatusWarning {
		t.Fatalf("status = %v, want Warning for an unreadable marker", r.Status)
	}
}
