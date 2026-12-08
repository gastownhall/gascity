package doctor

import (
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/pidutil"
)

// BeadsNativeStandDownCheck reports scopes whose native beads store the
// running controller stood down to the bd CLI mid-run (gc v1.5.2 bridge,
// WI-5): bd moved to a newer release series, or the store's schema moved ahead
// of the linked beads library, while the city ran. The latch lives in the
// controller's memory; the controller mirrors it into a runtime marker, which
// this check reads. Doctor's own beads-store check opens a fresh store and so
// cannot see a stand-down by itself.
type BeadsNativeStandDownCheck struct {
	cityPath string
	alive    func(pid int) bool
}

// NewBeadsNativeStandDownCheck creates the check for a city.
func NewBeadsNativeStandDownCheck(cityPath string) *BeadsNativeStandDownCheck {
	return &BeadsNativeStandDownCheck{cityPath: cityPath, alive: pidutil.Alive}
}

// Name returns the check identifier.
func (c *BeadsNativeStandDownCheck) Name() string { return "beads-native-standdown" }

// Run reads the controller's stand-down marker.
func (c *BeadsNativeStandDownCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	marker, ok, err := beads.ReadNativeStandDownMarker(c.cityPath)
	if err != nil {
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("native stand-down marker unreadable: %v", err)
		r.FixHint = "remove " + beads.NativeStandDownMarkerPath(c.cityPath) + " after restarting the city"
		return r
	}
	if !ok || len(marker.StandDowns) == 0 {
		r.Status = StatusOK
		r.Message = "no native beads store stood down in the running controller"
		return r
	}
	if marker.PID <= 0 || c.alive == nil || !c.alive(marker.PID) {
		r.Status = StatusOK
		r.Message = fmt.Sprintf("stale native stand-down marker from controller pid %d, which is no longer running; a restarted controller re-evaluates native eligibility", marker.PID)
		return r
	}
	r.Status = StatusWarning
	r.Message = fmt.Sprintf("running controller (pid %d) stood %d scope(s) down from the native store to the bd CLI mid-run", marker.PID, len(marker.StandDowns))
	for _, sd := range marker.StandDowns {
		r.Details = append(r.Details, fmt.Sprintf("%s: %s at %s: %s", sd.Scope, sd.Gate, sd.At.UTC().Format(time.RFC3339), sd.Reason))
	}
	r.Details = append(r.Details,
		"until the city restarts these scopes run on the bd CLI: dependency edge-payload reads refuse (no bd CLI equivalent), "+
			"atomic close and multi-write transactions run as separate bd writes, counts fall back to list scans")
	r.FixHint = "bd changed under a running city. Finish the bd upgrade per the gc 1.5.2 guidance (gc stop before bd migrate schema). " +
		"The stand-down is held for the life of the supervisor process: a scope returns to the native store only when bd_series and schema_compat both pass again, " +
		"checked whenever its store is reopened (gc stop && gc start of the city). Restarting the supervisor clears it and re-evaluates native eligibility from scratch"
	return r
}

// CanFix returns false.
func (c *BeadsNativeStandDownCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *BeadsNativeStandDownCheck) Fix(_ *CheckContext) error { return nil }

// WarmupEligible returns false: a gc start has no running controller yet, so
// there is nothing for it to report.
func (c *BeadsNativeStandDownCheck) WarmupEligible() bool { return false }

var _ Check = (*BeadsNativeStandDownCheck)(nil)
