package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"

	"github.com/gastownhall/gascity/internal/doctor"
)

// symlinkPreflight probes whether this process can create a directory
// symbolic link. Only Windows can refuse: without Developer Mode or an
// elevated shell the process lacks the privilege. Linux and macOS return
// nil without touching the filesystem.
func symlinkPreflight(goos string, symlink func(string, string) error) (err error) {
	if goos != "windows" {
		return nil
	}
	dir, err := os.MkdirTemp("", "gc-symlink-preflight-")
	if err != nil {
		return fmt.Errorf("creating symlink preflight directory: %w", err)
	}
	defer func() {
		if cleanupErr := os.RemoveAll(dir); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("removing symlink preflight directory: %w", cleanupErr))
		}
	}()
	if err := symlink(dir, filepath.Join(dir, "link")); err != nil {
		return fmt.Errorf("symbolic links are unavailable; enable Developer Mode or run gc in an elevated shell: %w", err)
	}
	return nil
}

// symlinkProbe runs symlinkPreflight once per process.
var symlinkProbe = sync.OnceValue(func() error {
	return symlinkPreflight(goruntime.GOOS, os.Symlink)
})

// warnIfSymlinksUnavailable prints a one-line warning for command when the
// probe fails. gc still runs without symlinks: formula links are skipped
// and skills use directory junctions (see the windows-symlinks doctor check).
func warnIfSymlinksUnavailable(command string, probe func() error, stderr io.Writer) {
	if err := probe(); err != nil {
		fmt.Fprintf(stderr, "gc %s: warning: %v; continuing without symlinks, see gc doctor\n", command, err) //nolint:errcheck // best-effort stderr
	}
}

// windowsSymlinksCheck reports whether gc runs without symlinks on Windows,
// and what that costs.
type windowsSymlinksCheck struct {
	probe func() error
}

// newWindowsSymlinksCheck returns the windows-symlinks doctor check, or nil
// on platforms where every process can create symlinks.
func newWindowsSymlinksCheck(goos string, probe func() error) doctor.Check {
	if goos != "windows" {
		return nil
	}
	return &windowsSymlinksCheck{probe: probe}
}

// Name returns the check identifier.
func (c *windowsSymlinksCheck) Name() string { return "windows-symlinks" }

// Run probes symlink creation and, when it fails, explains the degraded mode.
func (c *windowsSymlinksCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name(), Status: doctor.StatusOK}
	err := c.probe()
	if err == nil {
		r.Message = "symbolic links are available"
		return r
	}
	r.Status = doctor.StatusWarning
	r.Severity = doctor.SeverityAdvisory
	r.Message = "symbolic links are unavailable: external bd, including gc bd, will not find pack formulas by name; skills use directory junctions"
	r.Details = []string{
		err.Error(),
		"gc's own formula resolution (sling, molecules, orders) is unaffected",
		".beads/formulas gets no new links, so bd and gc bd formula, cook and mol pour/wisp (for example gc bd formula show, gc bd mol wisp) cannot name a pack formula; links that already point at the right formula are kept",
		"skills are linked with directory junctions; replacing one is not atomic",
		"no files are copied",
	}
	r.FixHint = "enable Windows Developer Mode or run gc in an elevated shell, then restart gc and the supervisor so they link formulas"
	return r
}

// CanFix returns false: the privilege is a machine setting.
func (c *windowsSymlinksCheck) CanFix() bool { return false }

// Fix is a no-op.
func (c *windowsSymlinksCheck) Fix(_ *doctor.CheckContext) error { return nil }

// WarmupEligible returns false: gc start prints its own warning.
func (c *windowsSymlinksCheck) WarmupEligible() bool { return false }
