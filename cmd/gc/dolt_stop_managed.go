package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/pidutil"
)

type managedDoltStopReport struct {
	HadPID bool
	PID    int
	Forced bool
	// Mutated reports whether stop signaled the managed process or committed
	// runtime cleanup before returning. Handoff callers expose this separately
	// from the operation result so a failed stop cannot claim it was read-only.
	Mutated bool
	// StartTimeTicks and StartIdentity are the stopped process's start
	// identity, snapshotted before it was signaled.
	StartTimeTicks uint64
	StartIdentity  string
}

func stopManagedDoltProcess(cityPath, port string) (managedDoltStopReport, error) {
	return stopManagedDoltProcessWithOptions(cityPath, port, true)
}

// resolveManagedDoltStopTimeout returns the SIGTERM→SIGKILL grace for the
// managed dolt subprocess. It reads `[daemon].dolt_stop_timeout` from city.toml
// when available, falling back to config.DefaultDoltStopTimeout if the config
// cannot be loaded. Independent of `[daemon].shutdown_timeout` so a slow agent
// drain cannot steal dolt's flush window (see gastownhall/gascity#2090).
//
// An empty cityPath returns the default without attempting a config load:
// loadCityConfig("", …) would resolve "city.toml" relative to the current
// working directory, materializing builtin packs under cwd and reading an
// unrelated ./city.toml. Recovery/startup-cleanup callers may pass an empty
// cityPath, so this guard keeps that path from loading a stray config.
func resolveManagedDoltStopTimeout(cityPath string) time.Duration {
	if strings.TrimSpace(cityPath) == "" {
		return config.DefaultDoltStopTimeout
	}
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil || cfg == nil {
		return config.DefaultDoltStopTimeout
	}
	return cfg.Daemon.DoltStopTimeoutDuration()
}

// managedDoltStopPollInterval returns the liveness-poll interval for the
// SIGTERM wait loop. It is normally 500ms, but is shrunk to the grace period
// itself when the configured grace is shorter than one poll — otherwise a
// sub-500ms grace would sleep clean past the deadline before the first check.
// A non-positive grace keeps the 500ms default; the wait loop exits on the
// already-past deadline before it ever sleeps.
func managedDoltStopPollInterval(gracePeriod time.Duration) time.Duration {
	pollInterval := 500 * time.Millisecond
	if gracePeriod > 0 && gracePeriod < pollInterval {
		pollInterval = gracePeriod
	}
	return pollInterval
}

const managedDoltProcessExitPollInterval = 20 * time.Millisecond

// waitForManagedDoltProcessExit observes process liveness for at most timeout.
// It probes immediately, then sleeps in bounded increments so a caller returns
// as soon as the process exits without overshooting the requested maximum.
func waitForManagedDoltProcessExit(pid int, timeout time.Duration, alive func(int) bool) {
	if !alive(pid) || timeout <= 0 {
		return
	}

	deadline := time.Now().Add(timeout)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return
		}
		time.Sleep(min(managedDoltProcessExitPollInterval, remaining))
		if !alive(pid) {
			return
		}
	}
}

func stopManagedDoltProcessWithOptions(cityPath, port string, clearPublishedState bool) (managedDoltStopReport, error) {
	if err := managedDoltNativeIdentitySupported(); err != nil {
		return managedDoltStopReport{}, err
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		return managedDoltStopReport{}, err
	}
	info, err := inspectManagedDoltProcess(cityPath, port)
	if err != nil {
		return managedDoltStopReport{}, err
	}
	report := managedDoltStopReport{}
	targetPID := 0
	// identityErr accumulates every undecided ownership check; lastIdentityErr
	// holds only the most recent call's, so a single check site can tell
	// "not ours" from "cannot tell".
	var identityErr, lastIdentityErr error
	strictTarget := func(pid int) bool {
		controllable, err := managedDoltProcessControllableFn(pid, layout)
		lastIdentityErr = err
		if err != nil {
			identityErr = errors.Join(identityErr, err)
			return false
		}
		return pid > 0 && controllable
	}
	switch {
	case info.ManagedPID > 0 && info.ManagedOwned && strictTarget(info.ManagedPID):
		targetPID = info.ManagedPID
	case info.PortHolderPID > 0 && info.PortHolderOwned && strictTarget(info.PortHolderPID):
		targetPID = info.PortHolderPID
	}
	lockWindow := managedDoltLockReleaseTimeoutFn(cityPath)
	if targetPID <= 0 {
		// No target because ownership could not be decided is not the same as
		// no target because nothing of ours is running. Clearing the runtime
		// and PID state here would erase the only record of a server that may
		// still be serving — and still writing to the data dir a caller is
		// about to treat as released.
		if identityErr != nil {
			return report, fmt.Errorf("cannot confirm whether the live dolt process is ours; refusing to clear managed state: %w", identityErr)
		}
		// No controllable server process, but a crashed server's flushing
		// descendant can still hold the store lock. The stop contract says
		// success means the data dir is released — fail closed instead of
		// green-lighting a mid-flush data-dir consumer (backup, move,
		// delete) keyed on stop's success (gastownhall/gascity#3174).
		if err := waitForManagedDoltDataDirLockFree(layout.DataDir, lockWindow); err != nil {
			return report, fmt.Errorf("no controllable dolt process, but the data dir is not yet released: %w", err)
		}
		mutated, err := clearManagedDoltRuntimeWithMutation(layout, port)
		report.Mutated = report.Mutated || mutated
		if err != nil {
			return report, err
		}
		if clearPublishedState {
			if err := clearManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
				return report, err
			}
		}
		return report, nil
	}
	report.HadPID = true
	report.PID = targetPID
	// Snapshot before the SIGTERM: once the process exits there is nothing
	// left to read, and recovery's pre-start cleanup needs it to refuse a
	// reused PID. Ticks first, ps lstart only as the no-/proc fallback.
	if report.StartTimeTicks = managedDoltTestReadStartTimeTicks(targetPID); report.StartTimeTicks == 0 {
		report.StartIdentity = managedDoltTestReadStartIdentity(targetPID)
	}
	if managedStopPIDAlive(targetPID) {
		killErr := platformKill(targetPID, syscall.SIGTERM)
		if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			return report, fmt.Errorf("signal %d with SIGTERM: %w", targetPID, killErr)
		}
		if killErr == nil {
			report.Mutated = true
		}
	}
	gracePeriod := resolveManagedDoltStopTimeout(cityPath)
	deadline := time.Now().Add(gracePeriod)
	pollInterval := managedDoltStopPollInterval(gracePeriod)
	for managedStopPIDAlive(targetPID) && time.Now().Before(deadline) {
		time.Sleep(pollInterval)
	}
	if managedStopPIDAlive(targetPID) {
		// The process outlived the SIGTERM grace. SIGKILL is only safe when
		// the dolt exclusive store lock is free — a holder is mid-flush, and
		// killing it tears the noms journal (gastownhall/gascity#3174).
		if err := waitManagedDoltSIGKILLLockGate(targetPID, layout.DataDir, managedStopPIDAlive, gracePeriod, lockWindow, pollInterval); err != nil {
			return report, err
		}
		// Re-verify the PID still belongs to our managed dolt server before the
		// forced kill. It outlived the SIGTERM grace, but if it actually exited
		// during the grace and the numeric PID was reused, managedStopPIDAlive now
		// reports that unrelated process as alive and a bare-PID SIGKILL would hit
		// it. managedDoltProcessControllable re-runs the ownership inspection
		// (cmdline/data-dir/cwd), which a reused unrelated PID fails.
		if strictTarget(targetPID) {
			report.Forced = true
			killErr := platformKill(targetPID, syscall.SIGKILL)
			if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
				return report, fmt.Errorf("signal %d with SIGKILL: %w", targetPID, killErr)
			}
			if killErr == nil {
				report.Mutated = true
			}
			waitForManagedDoltProcessExit(targetPID, time.Second, managedStopPIDAlive)
		} else {
			// An ownership read that failed is not evidence the PID was
			// reused: the process is still alive and may still be ours.
			if lastIdentityErr != nil {
				return report, fmt.Errorf("cannot confirm whether pid %d is still ours after SIGTERM; refusing to clear managed state: %w", targetPID, lastIdentityErr)
			}
			managedDoltCleanupLogf("skipping SIGKILL of pid %d: no longer an owned managed dolt process (PID reused)", targetPID)
		}
	}
	// Fail only when OUR server is still alive AND still owned. A live-but-unowned
	// PID here means our server exited during the grace and the number was reused:
	// the stop succeeded (our server is gone), and the data-dir lock wait below
	// still guarantees the dir is released before we report success.
	if strictTarget(targetPID) {
		return report, fmt.Errorf("pid %d still alive after forced stop", targetPID)
	}
	if lastIdentityErr != nil {
		return report, fmt.Errorf("cannot confirm whether pid %d is still ours after SIGTERM; refusing to clear managed state: %w", targetPID, lastIdentityErr)
	}
	// The server process is gone, but descendants (e.g. dolt gc workers) can
	// still hold the store lock while finishing a write. Block until release
	// so a follow-up start cannot bind the data_dir mid-flush.
	if err := waitForManagedDoltDataDirLockFree(layout.DataDir, lockWindow); err != nil {
		return report, fmt.Errorf("dolt process %d exited but the data dir is not yet released: %w", targetPID, err)
	}
	mutated, err := clearManagedDoltRuntimeWithMutation(layout, port)
	report.Mutated = report.Mutated || mutated
	if err != nil {
		return report, err
	}
	if clearPublishedState {
		if err := clearManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
			return report, err
		}
	}
	return report, nil
}

func clearManagedDoltRuntime(layout managedDoltRuntimeLayout, portText string) error {
	_, err := clearManagedDoltRuntimeWithMutation(layout, portText)
	return err
}

// clearManagedDoltRuntimeWithMutation reports a committed state rewrite even
// when a later PID-file cleanup fails, so callers can truthfully expose a
// partially-applied stop.
func clearManagedDoltRuntimeWithMutation(layout managedDoltRuntimeLayout, portText string) (bool, error) {
	port := 0
	if state, err := readDoltRuntimeStateFile(layout.StateFile); err == nil {
		port = state.Port
	}
	if port == 0 {
		parsed, err := strconv.Atoi(strings.TrimSpace(portText))
		if err == nil {
			port = parsed
		}
	}
	if err := writeDoltRuntimeStateFile(layout.StateFile, doltRuntimeState{
		Running:   false,
		PID:       0,
		Port:      port,
		DataDir:   layout.DataDir,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		return false, err
	}
	if err := os.Remove(layout.PIDFile); err != nil && !os.IsNotExist(err) {
		return true, err
	}
	return true, nil
}

func managedDoltStopFields(report managedDoltStopReport) []string {
	return []string{
		"had_pid\t" + strconv.FormatBool(report.HadPID),
		"pid\t" + strconv.Itoa(report.PID),
		"forced\t" + strconv.FormatBool(report.Forced),
	}
}

// managedDoltProcessControllableFn is the ownership check the stop path uses;
// tests replace it to make ownership undecidable at a chosen point.
var managedDoltProcessControllableFn = managedDoltProcessControllable

// managedDoltProcessControllable reports whether pid is a live process this
// city may signal.
//
// A non-nil error means ownership could not be decided while the process is
// still alive. Callers must not read that as "not ours": the two answers lead
// to opposite actions — skip the kill and clear the state, versus refuse and
// leave the record intact.
func managedDoltProcessControllable(pid int, layout managedDoltRuntimeLayout) (bool, error) {
	if pid <= 0 || !managedStopPIDAlive(pid) {
		return false, nil
	}
	owned, _, err := inspectManagedDoltOwnership(pid, layout)
	if err != nil {
		return false, err
	}
	return owned, nil
}

func managedStopPIDAlive(pid int) bool {
	return pidutil.Alive(pid)
}
