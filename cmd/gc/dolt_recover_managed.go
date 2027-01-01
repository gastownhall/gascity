package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type managedDoltRecoverReport struct {
	DiagnosedReadOnly bool
	HadPID            bool
	Forced            bool
	Ready             bool
	ReadyInconclusive bool
	PID               int
	Port              int
	Healthy           bool
	Restarted         bool
}

type managedDoltRecoveryOps struct {
	queryProbe       func(host, port, user string) error
	healthCheck      func(host, port, user string) (managedDoltSQLHealthReport, error)
	stop             func(cityPath, port string) (managedDoltStopReport, error)
	preflightCleanup func(cityPath string) error
	start            func(cityPath, host, port, user, logLevel string, timeout time.Duration) (managedDoltStartReport, error)
	publish          func(cityPath string) error
	failedCleanup    func(cityPath string, target managedDoltCleanupTarget, port int, cause error) error

	// now is the clock for the unresponsive window.
	now func() time.Time
	// unresponsiveWindow resolves how long an owned, live, listening server
	// may fail SQL checks before recovery restarts it (zero disables
	// deferral), plus diagnostics for any fallback to the default.
	unresponsiveWindow func(cityPath string) (time.Duration, []string)
	// liveListener reports the identity of an owned, live managed dolt that
	// holds a kernel listener for the requested (or rebound) port, or PID 0
	// when a listener there could not be inspected.
	liveListener func(cityPath string, layout managedDoltRuntimeLayout, port string) (managedDoltServerIdentity, bool)
	// writeHistory persists the cross-invocation recovery history.
	writeHistory func(path string, state managedDoltRecoveryState) error
	// diag receives non-fatal recovery diagnostics.
	diag io.Writer
	// caller tags this recovery's journal lines with the path that asked for
	// it.
	caller string
}

// withDefaults fills unset unresponsive-window hooks with their production
// implementations so callers only inject what a test controls.
func (ops managedDoltRecoveryOps) withDefaults() managedDoltRecoveryOps {
	if ops.diag == nil {
		ops.diag = os.Stderr
	}
	if ops.now == nil {
		ops.now = time.Now
	}
	if ops.unresponsiveWindow == nil {
		ops.unresponsiveWindow = resolveManagedDoltUnresponsiveRestartAfter
	}
	if ops.liveListener == nil {
		ops.liveListener = managedDoltLiveListenerIdentity
	}
	if ops.writeHistory == nil {
		ops.writeHistory = writeManagedDoltRecoveryState
	}
	if ops.caller == "" {
		ops.caller = managedDoltRecoverCaller()
	}
	return ops
}

func defaultManagedDoltRecoveryOps() managedDoltRecoveryOps {
	return managedDoltRecoveryOps{
		queryProbe:  managedDoltQueryProbe,
		healthCheck: managedDoltHealthCheck,
		stop: func(cityPath, port string) (managedDoltStopReport, error) {
			return stopManagedDoltProcessWithOptions(cityPath, port, false)
		},
		preflightCleanup: managedDoltPreflightCleanupFn,
		start: func(cityPath, host, port, user, logLevel string, timeout time.Duration) (managedDoltStartReport, error) {
			return startManagedDoltProcessWithOptions(cityPath, host, port, user, logLevel, -1, timeout, false)
		},
		publish:       publishManagedDoltRuntimeStateIfOwned,
		failedCleanup: cleanupFailedManagedDoltRecovery,
	}
}

func recoverManagedDoltProcess(cityPath, host, port, user, logLevel string, timeout time.Duration) (managedDoltRecoverReport, error) {
	return recoverManagedDoltProcessWithOps(cityPath, host, port, user, logLevel, timeout, defaultManagedDoltRecoveryOps())
}

func recoverManagedDoltProcessWithOps(cityPath, host, port, user, logLevel string, timeout time.Duration, ops managedDoltRecoveryOps) (managedDoltRecoverReport, error) {
	if strings.TrimSpace(cityPath) == "" {
		return managedDoltRecoverReport{}, fmt.Errorf("missing city path")
	}
	if strings.TrimSpace(port) == "" {
		return managedDoltRecoverReport{}, fmt.Errorf("missing port")
	}
	host = normalizeManagedDoltBindHost(host)
	if strings.TrimSpace(user) == "" {
		user = "root"
	}
	if strings.TrimSpace(logLevel) == "" {
		logLevel = "warning"
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ops = ops.withDefaults()
	// Refuse before opening or waiting on the legacy lock: that wait probes a
	// listener and can publish state while a provider-owned scope is pending.
	if err := admitManagedDoltStart(cityPath); err != nil {
		return managedDoltRecoverReport{}, err
	}

	report := managedDoltRecoverReport{}
	lockFile, layout, err := openManagedDoltLifecycleLock(cityPath)
	if err != nil {
		return report, err
	}
	defer func() {
		if lockFile != nil {
			_ = lockFile.Close()
		}
	}()
	locked, err := tryManagedDoltLifecycleLock(lockFile)
	if err != nil {
		return report, err
	}
	if !locked {
		observed, acquired, waitErr := waitForManagedDoltLifecycleOrReady(cityPath, host, port, user, timeout, lockFile, layout, &report)
		if waitErr != nil {
			return report, waitErr
		}
		if observed {
			if err := admitManagedDoltStart(cityPath); err != nil {
				return report, err
			}
			// The lock holder still owns the lifecycle, so the clear waits
			// (bounded) for the lock before reporting success.
			if err := clearManagedDoltUnresponsiveStreak(context.Background(), layout, ops.writeHistory, ops.diag, ops.caller); err != nil {
				return report, err
			}
			if err := ops.publish(cityPath); err != nil {
				return report, fmt.Errorf("publish managed dolt runtime state: %w", err)
			}
			lockFile = nil
			return report, nil
		}
		locked = acquired
	}
	if !locked {
		return report, fmt.Errorf("managed dolt lifecycle lock not acquired")
	}
	defer releaseManagedDoltLifecycleLock(lockFile)
	lockFile = nil
	if err := admitManagedDoltStart(cityPath); err != nil {
		return report, err
	}

	if parsedPort, parseErr := strconv.Atoi(strings.TrimSpace(port)); parseErr == nil {
		report.Port = parsedPort
	}

	if recoverManagedDoltObservedRebindPossible(cityPath, port) {
		observePort := port
		if alternatePort := recoverManagedDoltObservedPort(cityPath, port); alternatePort != "" {
			observePort = alternatePort
		}
		if ready := observeExistingManagedDoltForRecovery(cityPath, host, observePort, user, recoverManagedDoltExistingObserveTimeout(timeout), &report); ready && recoverManagedDoltShouldReuseExisting(report.Port, port) {
			// An inconclusive keep was never measured, so it leaves the streak.
			if !report.ReadyInconclusive {
				if err := clearManagedDoltUnresponsiveStreakLocked(layout, ops.writeHistory, ops.diag, ops.caller); err != nil {
					return report, err
				}
			}
			if err := ops.publish(cityPath); err != nil {
				return report, fmt.Errorf("publish managed dolt runtime state: %w", err)
			}
			return report, nil
		}
	}

	// Only a failed SQL check (probe or health-check error) is subject to the
	// unresponsive window; a server that reports read-only or not-ready keeps
	// the existing recovery path.
	stop := managedDoltRecoveryJournalEntry{
		Action:  managedDoltJournalStop,
		Elapsed: managedDoltJournalNotApplicable,
		Window:  managedDoltJournalNotApplicable,
		Port:    port,
	}
	unresponsiveCause := ops.queryProbe(host, port, user)
	if unresponsiveCause == nil {
		health, healthErr := ops.healthCheck(host, port, user)
		unresponsiveCause = healthErr
		stop.Reason = fmt.Sprintf("server is not ready (query_ready=%t read_only=%s)", health.QueryReady, health.ReadOnly)
		if healthErr == nil && health.ReadOnly == "true" {
			report.DiagnosedReadOnly = true
			stop.Reason = "server is read-only"
		} else if healthErr == nil && health.QueryReady && health.ReadOnly == "false" {
			report.Ready = true
			report.Healthy = true
			if err := recoverManagedDoltRepairRuntimeStateForHealthyPort(cityPath, port); err != nil {
				return report, err
			}
			if err := clearManagedDoltUnresponsiveStreakLocked(layout, ops.writeHistory, ops.diag, ops.caller); err != nil {
				return report, err
			}
			if err := ops.publish(cityPath); err != nil {
				return report, fmt.Errorf("publish managed dolt runtime state: %w", err)
			}
			recoverManagedDoltPopulateReportFromRuntimeState(cityPath, port, &report)
			return report, nil
		}
	}
	if unresponsiveCause != nil {
		gated, err := gateManagedDoltUnresponsiveRestart(cityPath, port, layout, ops, unresponsiveCause, &report)
		if err != nil {
			return report, err
		}
		stop = gated
	}
	if err := appendManagedDoltRecoveryJournal(layout.LogFile, ops.now(), stop, ops.caller); err != nil {
		fmt.Fprintf(ops.diag, "gc dolt recovery: %v\n", err) //nolint:errcheck // best-effort diagnostic
	}

	stopReport, stopErr := ops.stop(cityPath, port)
	report.HadPID = stopReport.HadPID
	report.Forced = stopReport.Forced
	// The cleanup target tracks report.PID together with the start identity
	// captured for that same process; a PID learned only from an earlier
	// observation has no identity and keeps the unguarded termination.
	target := managedDoltCleanupTarget{PID: report.PID}
	if stopReport.PID > 0 {
		report.PID = stopReport.PID
		target = managedDoltCleanupTarget{PID: stopReport.PID, StartTimeTicks: stopReport.StartTimeTicks, StartIdentity: stopReport.StartIdentity}
	}
	// Match shell recover semantics: stop is best-effort before restart.
	_ = stopErr

	if err := ops.preflightCleanup(cityPath); err != nil {
		return report, ops.failedCleanup(cityPath, target, report.Port, err)
	}

	startReport, err := ops.start(cityPath, host, port, user, logLevel, timeout)
	report.Restarted = true
	report.Ready = startReport.Ready
	if startReport.PID > 0 {
		report.PID = startReport.PID
		target = managedDoltCleanupTarget{PID: startReport.PID, StartTimeTicks: startReport.StartTimeTicks, StartIdentity: startReport.StartIdentity}
	}
	if startReport.Port > 0 {
		report.Port = startReport.Port
	} else if portNum, parseErr := strconv.Atoi(strings.TrimSpace(port)); parseErr == nil {
		report.Port = portNum
	}
	if err != nil {
		return report, err
	}

	health, err := ops.healthCheck(host, strconv.Itoa(report.Port), user)
	if err != nil {
		err = retainOrCleanUpStartedManagedDolt(cityPath, layout, ops, target, err, &report)
		return report, err
	}
	if health.ReadOnly == "true" {
		report.Healthy = false
		return report, ops.failedCleanup(cityPath, target, report.Port, fmt.Errorf("dolt server on %s:%d is still read-only after recovery", managedDoltConnectHost(host), report.Port))
	}
	report.Healthy = health.QueryReady
	if !report.Healthy {
		return report, ops.failedCleanup(cityPath, target, report.Port, fmt.Errorf("dolt server on %s:%d is not query-ready after recovery", managedDoltConnectHost(host), report.Port))
	}
	// The restarted server is measured healthy; a history error here does
	// not justify killing it.
	if err := clearManagedDoltUnresponsiveStreakLocked(layout, ops.writeHistory, ops.diag, ops.caller); err != nil {
		return report, err
	}
	if err := ops.publish(cityPath); err != nil {
		return report, ops.failedCleanup(cityPath, target, report.Port, fmt.Errorf("publish managed dolt runtime state: %w", err))
	}
	return report, nil
}

// managedDoltCleanupTarget names the process a failed recovery cleans up: its
// PID and the start identity captured when it was observed, so the termination
// can tell the process it meant to stop from a stranger that reused the PID.
type managedDoltCleanupTarget struct {
	PID            int
	StartTimeTicks uint64
	StartIdentity  string
}

func cleanupFailedManagedDoltRecovery(cityPath string, target managedDoltCleanupTarget, port int, cause error) error {
	if cause == nil {
		return nil
	}
	cleanupErrs := make([]error, 0, 3)
	if target.PID > 0 {
		// Health-check retries between spawn and cleanup leave room for the
		// PID to be reused, so the termination re-verifies the start identity
		// before both SIGTERM and SIGKILL.
		identityMatches := func() bool {
			return managedDoltPIDStartIdentityMatches(target.PID, target.StartTimeTicks, target.StartIdentity)
		}
		if err := terminateManagedDoltPIDGuarded(cityPath, target.PID, identityMatches); err != nil {
			cleanupErrs = append(cleanupErrs, fmt.Errorf("cleanup failed: %w", err))
		}
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		cleanupErrs = append(cleanupErrs, err)
	} else {
		portText := ""
		if port > 0 {
			portText = strconv.Itoa(port)
		}
		if err := clearManagedDoltRuntime(layout, portText); err != nil {
			cleanupErrs = append(cleanupErrs, err)
		}
	}
	if err := clearManagedDoltRuntimeStateIfOwned(cityPath); err != nil {
		cleanupErrs = append(cleanupErrs, err)
	}
	if len(cleanupErrs) == 0 {
		return cause
	}
	joined := append([]error{cause}, cleanupErrs...)
	return errors.Join(joined...)
}

func managedDoltRecoverFields(report managedDoltRecoverReport) []string {
	return []string{
		"diagnosed_read_only\t" + strconv.FormatBool(report.DiagnosedReadOnly),
		"had_pid\t" + strconv.FormatBool(report.HadPID),
		"forced\t" + strconv.FormatBool(report.Forced),
		"ready\t" + strconv.FormatBool(report.Ready),
		"ready_inconclusive\t" + strconv.FormatBool(report.ReadyInconclusive),
		"pid\t" + strconv.Itoa(report.PID),
		"port\t" + strconv.Itoa(report.Port),
		"healthy\t" + strconv.FormatBool(report.Healthy),
		"restarted\t" + strconv.FormatBool(report.Restarted),
	}
}

func recoverManagedDoltExistingObserveTimeout(timeout time.Duration) time.Duration {
	if timeout <= 0 {
		return 5 * time.Second
	}
	if timeout < 5*time.Second {
		return timeout
	}
	return 5 * time.Second
}

func recoverManagedDoltShouldReuseExisting(existingPort int, requestedPort string) bool {
	if existingPort <= 0 {
		return false
	}
	requestedPort = strings.TrimSpace(requestedPort)
	if requestedPort == "" {
		return true
	}
	return strconv.Itoa(existingPort) != requestedPort
}

func recoverManagedDoltObservedRebindPossible(cityPath, requestedPort string) bool {
	requestedPort = strings.TrimSpace(requestedPort)
	if requestedPort == "" {
		return true
	}
	return recoverManagedDoltObservedPort(cityPath, requestedPort) != ""
}

// recoverManagedDoltObservedPort returns a live-state port different from the
// requested port. Provider state can lag a scope watchdog rebind, so probing
// only the requested port would miss the healthy managed server and start a
// second recovery against stale endpoint state.
func recoverManagedDoltObservedPort(cityPath, requestedPort string) string {
	requestedPort = strings.TrimSpace(requestedPort)
	if requestedPort == "" {
		return ""
	}
	for _, path := range []string{providerManagedDoltStatePath(cityPath), managedDoltStatePath(cityPath)} {
		state, err := readDoltRuntimeStateFile(path)
		if err != nil || !state.Running || state.PID <= 0 || state.Port <= 0 {
			continue
		}
		if strconv.Itoa(state.Port) != requestedPort {
			return strconv.Itoa(state.Port)
		}
	}
	return ""
}

func recoverManagedDoltRepairRuntimeStateForHealthyPort(cityPath, requestedPort string) error {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil || !owned {
		return err
	}
	portNum, err := strconv.Atoi(strings.TrimSpace(requestedPort))
	if err != nil || portNum <= 0 {
		return nil
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		return err
	}
	state := doltRuntimeState{
		Running: true,
		Port:    portNum,
		DataDir: layout.DataDir,
	}
	repaired, ok := repairedManagedDoltRuntimeState(cityPath, layout, state)
	if !ok {
		return nil
	}
	repaired = keepRecordedInfraScope(layout.StateFile, repaired)
	if err := writeDoltRuntimeStateFile(layout.StateFile, repaired); err != nil {
		return fmt.Errorf("repair provider dolt runtime state: %w", err)
	}
	return nil
}

func recoverManagedDoltPopulateReportFromRuntimeState(cityPath, requestedPort string, report *managedDoltRecoverReport) {
	if report == nil {
		return
	}
	for _, path := range []string{providerManagedDoltStatePath(cityPath), managedDoltStatePath(cityPath)} {
		state, err := readDoltRuntimeStateFile(path)
		if err != nil || !recoverManagedDoltRuntimeStateMatchesRequest(cityPath, requestedPort, state) {
			continue
		}
		report.HadPID = true
		report.PID = state.PID
		report.Port = state.Port
		return
	}
}

func recoverManagedDoltRuntimeStateMatchesRequest(cityPath, requestedPort string, state doltRuntimeState) bool {
	if !state.Running || state.PID <= 0 || state.Port <= 0 {
		return false
	}
	requestedPort = strings.TrimSpace(requestedPort)
	if requestedPort != "" && strconv.Itoa(state.Port) != requestedPort {
		return false
	}
	if dataDir := strings.TrimSpace(state.DataDir); dataDir != "" && !samePath(dataDir, filepath.Join(cityPath, ".beads", "dolt")) {
		return false
	}
	return true
}

func waitForManagedDoltLifecycleOrReady(cityPath, host, port, user string, timeout time.Duration, lockFile *os.File, _ managedDoltRuntimeLayout, report *managedDoltRecoverReport) (bool, bool, error) {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for {
		if report != nil {
			// Only a measured server lets a contended recovery skip the lock;
			// an unmeasured one may be the server the lock holder is replacing.
			if ready := observeExistingManagedDoltForRecovery(cityPath, host, port, user, time.Second, report); ready && !report.ReadyInconclusive {
				return true, false, nil
			}
			report.ReadyInconclusive = false
		}
		locked, err := tryManagedDoltLifecycleLock(lockFile)
		if err != nil {
			return false, false, err
		}
		if locked {
			return false, true, nil
		}
		if time.Now().After(deadline) {
			return false, false, fmt.Errorf("timed out waiting for concurrent managed dolt lifecycle to finish")
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func observeExistingManagedDoltForRecovery(cityPath, host, port, user string, timeout time.Duration, report *managedDoltRecoverReport) bool {
	existing, err := assessExistingManagedDolt(cityPath, host, port, user, timeout)
	if err != nil {
		return false
	}
	if report != nil {
		if existing.ManagedPID > 0 {
			report.HadPID = true
			report.PID = existing.ManagedPID
		}
		if existing.StatePort > 0 {
			report.Port = existing.StatePort
		}
	}
	if !existing.Reusable || existing.StatePort <= 0 {
		return false
	}
	if report != nil {
		// A server kept on an inconclusive wait was never measured, so keep it
		// without reporting it ready or healthy.
		report.ReadyInconclusive = existing.ReadyInconclusive
		if !existing.ReadyInconclusive {
			report.Ready = true
			report.Healthy = true
		}
	}
	return true
}
