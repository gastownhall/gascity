package main

import (
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type managedDoltWaitReadyReport struct {
	Ready         bool
	PIDAlive      bool
	DeletedInodes bool
	// Inconclusive is set when the wait ran out and each failed probe was a
	// dial that never left this host, so the wait learned nothing about the
	// server's health.
	Inconclusive bool
}

func waitForManagedDoltReady(cityPath, host, port, user string, pid int, timeout time.Duration, checkDeleted bool) (managedDoltWaitReadyReport, error) {
	report := managedDoltWaitReadyReport{}
	if pid <= 0 {
		return report, fmt.Errorf("invalid pid %d", pid)
	}
	port = strings.TrimSpace(port)
	if port == "" {
		return report, fmt.Errorf("missing port")
	}
	if timeout <= 0 {
		return report, fmt.Errorf("invalid timeout %s", timeout)
	}

	dataDir := ""
	if checkDeleted {
		layout, err := resolveManagedDoltRuntimeLayout(cityPath)
		if err != nil {
			return report, err
		}
		dataDir = layout.DataDir
	}

	deadline := time.Now().Add(timeout)
	var localDialErr error
	serverFailed := false
	for {
		report.PIDAlive = pidAlive(pid)
		if !report.PIDAlive {
			return report, fmt.Errorf("pid %d exited", pid)
		}
		if checkDeleted && processHasDeletedDataInodes(pid, dataDir) {
			report.DeletedInodes = true
			return report, fmt.Errorf("pid %d holds deleted data inodes under %s", pid, dataDir)
		}
		err := managedDoltReadyAttempt(cityPath, host, port, user, pid, checkDeleted)
		if err == nil {
			report.Ready = true
			return report, nil
		}
		// Polling cannot make another process give the port back, and a
		// generic timeout would hide whose server this is.
		var heldByOther *managedDoltPortHeldByOtherError
		if errors.As(err, &heldByOther) {
			return report, err
		}
		if managedDoltDialFailedLocally(err) {
			localDialErr = err
		} else {
			serverFailed = true
		}
		if time.Now().After(deadline) {
			if localDialErr != nil && !serverFailed {
				report.Inconclusive = true
				return report, fmt.Errorf("could not dial Dolt on %s:%s from this host: %w", managedDoltConnectHost(host), port, localDialErr)
			}
			if errors.Is(err, errManagedDoltPortOwnerUnconfirmed) {
				return report, fmt.Errorf("timed out waiting for Dolt on %s:%s: %w", managedDoltConnectHost(host), port, err)
			}
			return report, fmt.Errorf("timed out waiting for Dolt on %s:%s", managedDoltConnectHost(host), port)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// managedDoltReadyAttempt runs one readiness probe. It returns nil when pid
// holds the port and the server answered a dial and a query, then answered
// both again after a grace period; otherwise it returns the failure, so a dial
// that never left this host can be told apart from a server that is down.
func managedDoltReadyAttempt(cityPath, host, port, user string, pid int, checkDeleted bool) error {
	if err := managedDoltTCPProbe(host, port); err != nil {
		return err
	}
	if err := checkManagedDoltPortOwner(cityPath, port, pid); err != nil {
		return err
	}
	if err := managedDoltQueryProbe(host, port, user); err != nil {
		return err
	}
	stable, err := confirmManagedDoltStillReady(cityPath, host, port, user, pid, checkDeleted, time.Second)
	if err != nil {
		return err
	}
	if !stable {
		return fmt.Errorf("dolt on %s:%s did not stay ready", managedDoltConnectHost(host), port)
	}
	return nil
}

// confirmManagedDoltStillReady re-probes after grace. A failed re-dial comes
// back as the error so that it can be classified like the first dial.
func confirmManagedDoltStillReady(cityPath, host, port, user string, pid int, checkDeleted bool, grace time.Duration) (bool, error) {
	if grace > 0 {
		time.Sleep(grace)
	}
	if pid <= 0 || !pidAlive(pid) {
		return false, nil
	}
	if checkDeleted {
		layout, err := resolveManagedDoltRuntimeLayout(cityPath)
		if err != nil {
			return false, err
		}
		if processHasDeletedDataInodes(pid, layout.DataDir) {
			return false, nil
		}
	}
	if err := managedDoltTCPProbe(host, port); err != nil {
		return false, err
	}
	if err := checkManagedDoltPortOwner(cityPath, port, pid); err != nil {
		return false, err
	}
	if err := managedDoltQueryProbe(host, port, user); err != nil {
		return false, nil
	}
	return true, nil
}

// managedDoltPortHeldByOtherError reports that the listener on Port is not the
// PID the caller started. HolderPID names it, or is 0 when the port lookup
// could not and PID is not this city's Dolt server.
type managedDoltPortHeldByOtherError struct {
	Port      string
	PID       int
	HolderPID int
}

func (e *managedDoltPortHeldByOtherError) Error() string {
	if e.HolderPID <= 0 {
		return fmt.Sprintf("port %s has an unidentified listener, and pid %d is not this city's Dolt server", e.Port, e.PID)
	}
	return fmt.Sprintf("port %s is held by pid %d, not the Dolt pid %d we started", e.Port, e.HolderPID, e.PID)
}

// errManagedDoltPortOwnerUnconfirmed marks an owner check that may pass on a
// later poll, so a wait that times out on it can say why.
var errManagedDoltPortOwnerUnconfirmed = errors.New("port owner unconfirmed")

// Tests replace these so the owner rule runs the same on every platform.
var (
	managedDoltPortOwnerLookupFn  = func(port string, pid int) (int, error) { return findPortHolder(port, pid) }
	managedDoltOwnershipInspectFn = inspectManagedDoltOwnership
)

// checkManagedDoltPortOwner returns nil when pid can be taken as the listener
// on port. The port lookup has three answers. A named holder settles it: nil
// for pid, a *managedDoltPortHeldByOtherError for any other. No holder is an
// error the caller keeps polling through. An unknown holder is decided by the
// process itself: this city's Dolt passes, another process is refused, and one
// that cannot be identified is polled again. Where gc cannot read process
// identity (Windows), no holder and unknown both pass; the caller has already
// seen pid alive and the port answering. A non-positive pid is never the owner.
func checkManagedDoltPortOwner(cityPath, port string, pid int) error {
	if pid <= 0 {
		return fmt.Errorf("invalid pid %d", pid)
	}
	holder, unknown := managedDoltPortOwnerLookupFn(port, pid)
	switch {
	case holder == pid:
		return nil
	case holder > 0:
		return &managedDoltPortHeldByOtherError{Port: port, PID: pid, HolderPID: holder}
	case managedDoltNativeIdentitySupportedFn() != nil:
		return nil
	case unknown == nil:
		return fmt.Errorf("%w: could not confirm pid %d is listening on port %s", errManagedDoltPortOwnerUnconfirmed, pid, port)
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil {
		return err
	}
	owned, deleted, err := managedDoltOwnershipInspectFn(pid, layout)
	switch {
	case err != nil:
		return fmt.Errorf("%w: the process listening on port %s could not be identified: %w; %w", errManagedDoltPortOwnerUnconfirmed, port, unknown, err)
	case !owned || deleted:
		return &managedDoltPortHeldByOtherError{Port: port, PID: pid}
	default:
		return nil
	}
}

func managedDoltWaitReadyFields(report managedDoltWaitReadyReport) []string {
	return []string{
		"ready\t" + strconv.FormatBool(report.Ready),
		"pid_alive\t" + strconv.FormatBool(report.PIDAlive),
		"deleted_inodes\t" + strconv.FormatBool(report.DeletedInodes),
		"inconclusive\t" + strconv.FormatBool(report.Inconclusive),
	}
}

func managedDoltConnectHost(host string) string {
	host = strings.TrimSpace(host)
	if host == "" || host == "0.0.0.0" {
		return "127.0.0.1"
	}
	return host
}

// managedDoltDialFn is the dial managedDoltTCPProbe uses. Tests replace it to
// produce dial errors a real socket cannot produce on demand.
var managedDoltDialFn = net.DialTimeout

func managedDoltTCPProbe(host, port string) error {
	conn, err := managedDoltDialFn("tcp", net.JoinHostPort(managedDoltConnectHost(host), strings.TrimSpace(port)), 250*time.Millisecond)
	if err != nil {
		return err
	}
	_ = conn.Close()
	return nil
}

func managedDoltTCPReachable(host, port string) bool {
	return managedDoltTCPProbe(host, port) == nil
}

// managedDoltDialFailedLocally reports whether a dial failed before it could
// leave this host: no ephemeral port to bind (EADDRNOTAVAIL), no buffer space
// (ENOBUFS), or no file descriptor (EMFILE, ENFILE). Such a failure says
// nothing about the server on the other end.
func managedDoltDialFailedLocally(err error) bool {
	if err == nil {
		return false
	}
	for _, local := range []syscall.Errno{syscall.EADDRNOTAVAIL, syscall.ENOBUFS, syscall.EMFILE, syscall.ENFILE} {
		if errors.Is(err, local) {
			return true
		}
	}
	return false
}

// managedDoltPortReachableOrHeldBy reports whether port answers a dial from
// this host. When the dial failed before it left this host, it reports whether
// pid is the port's listener instead, since that failure says nothing about the
// server.
func managedDoltPortReachableOrHeldBy(port string, pid int) bool {
	err := managedDoltTCPProbe("127.0.0.1", port)
	if err == nil {
		return true
	}
	return managedDoltDialFailedLocally(err) && pid > 0 && findPortHolderPID(port, pid) == pid
}
