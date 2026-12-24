package doctor

import (
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

// DoltFsyncLatencyCheck times one fsync in the managed Dolt data directory.
type DoltFsyncLatencyCheck struct {
	probe func(dir string, timeout time.Duration) fsyncprobe.Result
}

// NewDoltFsyncLatencyCheck creates a Dolt fsync latency check.
func NewDoltFsyncLatencyCheck(_ string, _ bool) *DoltFsyncLatencyCheck {
	return &DoltFsyncLatencyCheck{probe: fsyncprobe.Probe}
}

// NewDoltFsyncLatencyCheckForConfig creates a Dolt fsync latency check using a
// preloaded city config.
func NewDoltFsyncLatencyCheckForConfig(cityPath string, skip bool, _ *config.City, _ error) *DoltFsyncLatencyCheck {
	return NewDoltFsyncLatencyCheck(cityPath, skip)
}

// Name returns the check identifier.
func (c *DoltFsyncLatencyCheck) Name() string { return "" }

// Run is not implemented yet.
func (c *DoltFsyncLatencyCheck) Run(_ *CheckContext) *CheckResult { return &CheckResult{} }

// CanFix returns false.
func (c *DoltFsyncLatencyCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *DoltFsyncLatencyCheck) Fix(_ *CheckContext) error { return nil }
