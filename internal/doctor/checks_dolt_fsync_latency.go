package doctor

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsyncprobe"
)

const (
	doltFsyncWarnMSDefault  = int64(1000)
	doltFsyncErrorMSDefault = int64(5000)
	// doltFsyncMaxMS is the longest threshold honored, the same cap as
	// `gc dolt-state fsync-probe --timeout-ms`.
	doltFsyncMaxMS = int64(3_600_000)

	doltFsyncDocsPage = "docs/troubleshooting/dolt-storage-stalls.md"
	// doltFsyncSensitivity qualifies every verdict that is not a stall: one
	// short probe can miss an intermittent one.
	doltFsyncSensitivity = "a pass does not rule out stalls"
)

// DoltFsyncLatencyCheck times one fsync on the filesystem that holds the
// managed Dolt data directory. A stalled commit freezes the whole server, so
// slow storage looks like a hung Dolt.
//
// Registered once per city — the managed Dolt server is shared across all rigs.
type DoltFsyncLatencyCheck struct {
	cityPath        string
	skip            bool
	applicableKnown bool
	applicable      bool
	scopeRoots      []string
	probe           func(dir string, timeout time.Duration) fsyncprobe.Result
}

// NewDoltFsyncLatencyCheck creates a Dolt fsync latency check.
func NewDoltFsyncLatencyCheck(cityPath string, skip bool) *DoltFsyncLatencyCheck {
	return &DoltFsyncLatencyCheck{cityPath: cityPath, skip: skip, probe: fsyncprobe.Probe}
}

// NewDoltFsyncLatencyCheckForConfig creates a Dolt fsync latency check using a
// preloaded city config.
func NewDoltFsyncLatencyCheckForConfig(cityPath string, skip bool, cfg *config.City, cfgErr error) *DoltFsyncLatencyCheck {
	c := NewDoltFsyncLatencyCheck(cityPath, skip)
	c.applicableKnown = true
	c.applicable = ManagedLocalDoltChecksApplicableForConfig(cityPath, cfg, cfgErr)
	c.scopeRoots = managedDoltScopeRootsForConfig(cityPath, cfg, cfgErr)
	return c
}

func (c *DoltFsyncLatencyCheck) managedApplicable() bool {
	if c.applicableKnown {
		return c.applicable
	}
	return managedLocalDoltChecksApplicable(c.cityPath)
}

// Name returns the check identifier.
func (c *DoltFsyncLatencyCheck) Name() string { return "dolt-fsync-latency" }

// Run probes the data directory once, waiting no longer than the error
// threshold.
func (c *DoltFsyncLatencyCheck) Run(_ *CheckContext) *CheckResult {
	r := &CheckResult{Name: c.Name()}
	if c.skip || !c.managedApplicable() {
		r.Status = StatusOK
		r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		return r
	}

	targets, unresolved := managedLocalDoltScanTargets(c.cityPath)
	if c.applicableKnown {
		targets, unresolved = managedLocalDoltScanTargetsForScopeRoots(c.cityPath, c.scopeRoots)
	}
	if len(targets) == 0 {
		r.Status = StatusOK
		if unresolved {
			r.Message = "skipped (dolt target unresolved)"
		} else {
			r.Message = "skipped (file backend, external dolt endpoint, or GC_DOLT=skip)"
		}
		return r
	}

	warnMS := doltEnvMillisThreshold("GC_DOLT_FSYNC_WARN_MS", doltFsyncWarnMSDefault)
	errorMS := doltEnvMillisThreshold("GC_DOLT_FSYNC_ERROR_MS", doltFsyncErrorMSDefault)
	dataDir := resolveManagedDoltDataDir(c.cityPath)
	res := c.probe(dataDir, time.Duration(errorMS)*time.Millisecond)
	r.Details = []string{
		fmt.Sprintf("probe path: %s", dataDir),
		fmt.Sprintf("warn threshold: GC_DOLT_FSYNC_WARN_MS (default %d ms, current %d ms)", doltFsyncWarnMSDefault, warnMS),
		fmt.Sprintf("error threshold: GC_DOLT_FSYNC_ERROR_MS (default %d ms, current %d ms)", doltFsyncErrorMSDefault, errorMS),
	}

	switch {
	case res.Status == fsyncprobe.StatusUnfinished:
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt data dir fsync had not finished after %d ms: the storage under Dolt is stalled and every query waits on it; see %s", res.FsyncMS, doltFsyncDocsPage)
	case res.Status != fsyncprobe.StatusFinished:
		// Stat only now: the probe answered, so the filesystem is responding.
		if _, err := os.Stat(dataDir); errors.Is(err, fs.ErrNotExist) {
			r.Status = StatusOK
			r.Message = fmt.Sprintf("skipped (no dolt data dir at %s)", dataDir)
			return r
		}
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("could not measure dolt data dir fsync: %s (%s)", res.Error, doltFsyncSensitivity)
	case res.FsyncMS >= errorMS:
		r.Status = StatusError
		r.Message = fmt.Sprintf("dolt data dir fsync took %d ms (error at %d ms): a stalled commit freezes every query; see %s", res.FsyncMS, errorMS, doltFsyncDocsPage)
	case res.FsyncMS >= warnMS:
		r.Status = StatusWarning
		r.Message = fmt.Sprintf("dolt data dir fsync took %d ms (warn at %d ms): a stalled commit freezes every query; %s; see %s", res.FsyncMS, warnMS, doltFsyncSensitivity, doltFsyncDocsPage)
	default:
		r.Status = StatusOK
		r.Message = fmt.Sprintf("dolt data dir fsync took %d ms (%s)", res.FsyncMS, doltFsyncSensitivity)
	}
	return r
}

// CanFix returns false — slow storage is not something a restart can repair.
func (c *DoltFsyncLatencyCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *DoltFsyncLatencyCheck) Fix(_ *CheckContext) error { return nil }

// doltEnvMillisThreshold is doltEnvByteThreshold for a millisecond bound: a
// value past doltFsyncMaxMS also falls back, so it cannot overflow a Duration.
func doltEnvMillisThreshold(envVar string, defaultVal int64) int64 {
	if ms := doltEnvByteThreshold(envVar, defaultVal); ms <= doltFsyncMaxMS {
		return ms
	}
	return defaultVal
}
