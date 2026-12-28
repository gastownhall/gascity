package doctor

import (
	"errors"
	"strings"
	"testing"
)

// The check only renders the caller's verdict: the range, its messages and
// its fix hints come from the gc command's bd version policy, so the rows
// below carry stand-in text.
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
			name:        "in range",
			report:      BDVersionRangeReport{Raw: "bd version 1.4.0", Version: "1.4.0", Parsed: true, Supported: true, Series: "1.4"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.4.0 (supported)",
		},
		{
			name:        "in range prerelease",
			report:      BDVersionRangeReport{Raw: "bd version 1.4.0-rc.4 (Build: x)", Version: "1.4.0-rc.4", Parsed: true, Supported: true, Series: "1.4"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.4.0-rc.4 (supported)",
		},
		{
			name:        "linked series prerelease in range",
			report:      BDVersionRangeReport{Raw: "bd version 1.5.0-rc.1", Version: "1.5.0-rc.1", Parsed: true, Supported: true, Series: "1.5"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.5.0-rc.1 (supported)",
		},
		{
			name:        "older series in range",
			report:      BDVersionRangeReport{Raw: "bd version 1.3.4", Version: "1.3.4", Parsed: true, Supported: true, Series: "1.3"},
			wantStatus:  StatusOK,
			wantMessage: "bd 1.3.4 (supported)",
		},
		{
			name: "out of range",
			report: BDVersionRangeReport{
				Raw: "bd version 1.6.0", Version: "1.6.0", Parsed: true, Series: "1.6",
				Message: "range message", FixHint: "range fix",
			},
			wantStatus:  StatusError,
			wantMessage: "range message",
			wantFixHint: "range fix",
		},
		{
			name: "out of range under the guard override",
			report: BDVersionRangeReport{
				Raw: "bd version 1.6.0", Version: "1.6.0", Parsed: true, Series: "1.6",
				Message: "range message", FixHint: "range fix", GuardOverride: "GUARD=warn",
			},
			wantStatus:  StatusWarning,
			wantMessage: "range message (allowed by GUARD=warn)",
			wantFixHint: "range fix",
		},
		{
			name:        "unparseable",
			report:      BDVersionRangeReport{Raw: "bd version dev"},
			wantStatus:  StatusWarning,
			wantMessage: `bd version not recognized ("bd version dev"); supported range not checked`,
		},
		{
			name:        "empty",
			report:      BDVersionRangeReport{},
			wantStatus:  StatusWarning,
			wantMessage: `bd version not recognized (""); supported range not checked`,
		},
		{
			name:        "read error",
			err:         errors.New("exit status 2"),
			wantStatus:  StatusWarning,
			wantMessage: "could not read bd version: exit status 2",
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
			if r.Name != "bd-version-range" || r.Status != tt.wantStatus || r.Message != tt.wantMessage {
				t.Fatalf("result = %+v, want status %v and message %q", r, tt.wantStatus, tt.wantMessage)
			}
			if r.FixHint != tt.wantFixHint {
				t.Fatalf("FixHint = %q, want %q", r.FixHint, tt.wantFixHint)
			}
			if strings.Contains(r.Message, "bd CLI") {
				t.Fatalf("message %q names the bd CLI transport; the check reports the range only", r.Message)
			}
		})
	}
}
