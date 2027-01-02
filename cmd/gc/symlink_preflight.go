package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/git"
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

// junctionGitCheck reports, once per process, why the installed Git cannot be
// trusted with the directory junctions gc uses when symlinks are unavailable,
// or nil when it can.
var junctionGitCheck = sync.OnceValue(func() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return git.CheckWorktreeRemoveKeepsJunctionTargets(ctx)
})

// checkSymlinksOrSafeGit decides whether command may run. With symlinks it
// may, and gitCheck is not called. Without them gc still runs (formula links
// are skipped and skills use directory junctions, see the windows-symlinks
// doctor check) after a one-line warning, but only if gitCheck passes: older
// Git deletes the pack files behind a junction when it removes a worktree.
// Otherwise it prints a one-line refusal and returns the error.
func checkSymlinksOrSafeGit(command string, probe, gitCheck func() error, stderr io.Writer) error {
	probeErr := probe()
	if probeErr == nil {
		return nil
	}
	if gitErr := gitCheck(); gitErr != nil {
		err := fmt.Errorf("refusing to run without symbolic links: %w (%w)", gitErr, probeErr)
		fmt.Fprintf(stderr, "gc %s: %v\n", command, err) //nolint:errcheck // best-effort stderr
		return err
	}
	fmt.Fprintf(stderr, "gc %s: warning: %v; continuing without symlinks, see gc doctor\n", command, probeErr) //nolint:errcheck // best-effort stderr
	return nil
}

// windowsSymlinksCheck reports whether gc runs without symlinks on Windows,
// what that costs, and whether the installed Git makes gc refuse to.
type windowsSymlinksCheck struct {
	probe    func() error
	gitCheck func() error
}

// newWindowsSymlinksCheck returns the windows-symlinks doctor check, or nil
// on platforms where every process can create symlinks.
func newWindowsSymlinksCheck(goos string, probe, gitCheck func() error) doctor.Check {
	if goos != "windows" {
		return nil
	}
	return &windowsSymlinksCheck{probe: probe, gitCheck: gitCheck}
}

// registerWindowsSymlinksCheck registers the windows-symlinks doctor check on
// the platform it applies to.
func registerWindowsSymlinksCheck(register func(doctor.Check)) {
	if c := newWindowsSymlinksCheck(goruntime.GOOS, symlinkProbe, junctionGitCheck); c != nil {
		register(c)
	}
}

// Name returns the check identifier.
func (c *windowsSymlinksCheck) Name() string { return "windows-symlinks" }

// Run probes symlink creation and, when it fails, explains the degraded mode
// or, with a Git that is unsafe with junctions, why gc refuses to run.
func (c *windowsSymlinksCheck) Run(_ *doctor.CheckContext) *doctor.CheckResult {
	r := &doctor.CheckResult{Name: c.Name(), Status: doctor.StatusOK}
	err := c.probe()
	if err == nil {
		r.Message = "symbolic links are available"
		return r
	}
	if gitErr := c.gitCheck(); gitErr != nil {
		r.Status = doctor.StatusError
		r.Severity = doctor.SeverityBlocking
		r.Message = "symbolic links are unavailable and the installed Git is not safe with directory junctions: gc refuses to run"
		r.Details = []string{err.Error(), gitErr.Error()}
		r.FixHint = "install Git for Windows 2.54.0 or later, enable Windows Developer Mode, or run gc in an elevated shell"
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
