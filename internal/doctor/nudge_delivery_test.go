package doctor

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/gastownhall/gascity/internal/citylayout"
)

func TestNudgeActivityRequiresDeliveredDiagnostic(t *testing.T) {
	for _, tc := range []struct {
		name, contents string
		want           CheckStatus
	}{
		{"delivered", "session: s\ndelivery: delivered\n", StatusOK},
		{"not delivered", "session: s\ndelivery: not-delivered\n", StatusWarning},
		{"legacy", "session: s\n", StatusWarning},
		{"prompt cannot forge marker", "session: s\n--- startup nudge text ---\ndelivery: delivered\n", StatusWarning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			city := t.TempDir()
			writeNudgeDiagnostic(t, city, "s", "startup-nudge-unconfirmed.log")
			path := filepath.Join(citylayout.SessionDiagnosticsDir(city), "s", "startup-nudge-unconfirmed.log")
			if err := os.WriteFile(path, []byte(tc.contents), 0o600); err != nil {
				t.Fatal(err)
			}
			lookup := func([]StartupNudgeObservation) map[string]StartupNudgeActivity {
				return map[string]StartupNudgeActivity{"s": {Observed: true}}
			}
			result := NewNudgeUnconfirmedCheck(WithStartupNudgeActivity(lookup)).Run(&CheckContext{CityPath: city})
			if result.Status != tc.want {
				t.Fatalf("status = %v (%s), want %v", result.Status, result.Message, tc.want)
			}
		})
	}
}
