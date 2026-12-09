package doctor

import (
	"errors"
	"strings"
	"testing"
)

func TestBDVersionRangeCheck(t *testing.T) {
	for _, tt := range []struct {
		name        string
		report      BDVersionRangeReport
		err         error
		wantStatus  CheckStatus
		wantMessage string
		wantFixHint string
	}{
		{
			name:        "bd 1.3 in range",
			report:      BDVersionRangeReport{Version: "1.3.4", Parsed: true, Supported: true, Series: "1.3"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.3.4 (supported)",
		},
		{
			name:        "bd 1.4 in range",
			report:      BDVersionRangeReport{Version: "1.4.0", Parsed: true, Supported: true, Series: "1.4"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.4.0 (supported; uses the bd CLI for all stores)",
		},
		{
			name: "bd 1.5 out of range",
			report: BDVersionRangeReport{
				Version: "1.5.0", Parsed: true, Series: "1.5",
				Message: "bd v1.5.0 is not supported", FixHint: "install a bd 1.3.x or 1.4.x release",
			},
			wantStatus:  StatusError,
			wantMessage: "bd v1.5.0 is not supported",
			wantFixHint: "install a bd 1.3.x or 1.4.x release",
		},
		{
			name: "out of range under the guard override",
			report: BDVersionRangeReport{
				Version: "1.5.0", Parsed: true, Series: "1.5",
				Message: "bd v1.5.0 is not supported", GuardOverride: "GC_BD_VERSION_GUARD=warn",
			},
			wantStatus:  StatusWarning,
			wantMessage: "bd v1.5.0 is not supported (allowed by GC_BD_VERSION_GUARD=warn)",
		},
		{
			name:        "unparseable",
			report:      BDVersionRangeReport{Raw: "bd version dev"},
			wantStatus:  StatusWarning,
			wantMessage: `bd version not recognized ("bd version dev")`,
		},
		{
			name:        "read error",
			err:         errors.New("bd not found"),
			wantStatus:  StatusWarning,
			wantMessage: "could not read bd version: bd not found",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			c := NewBDVersionRangeCheck(func() (BDVersionRangeReport, error) {
				calls++
				return tt.report, tt.err
			})
			if c.Name() != "bd-version-range" {
				t.Fatalf("Name = %q", c.Name())
			}
			if c.CanFix() || c.WarmupEligible() {
				t.Fatal("bd-version-range must not be fixable or warmup-eligible")
			}
			r := c.Run(&CheckContext{})
			if calls != 1 {
				t.Fatalf("reader called %d times, want 1", calls)
			}
			if r.Name != "bd-version-range" || r.Status != tt.wantStatus || !strings.HasPrefix(r.Message, tt.wantMessage) {
				t.Fatalf("result = %+v, want status %v and message %q", r, tt.wantStatus, tt.wantMessage)
			}
			if tt.wantFixHint != "" && r.FixHint != tt.wantFixHint {
				t.Fatalf("FixHint = %q, want %q", r.FixHint, tt.wantFixHint)
			}
		})
	}
}
