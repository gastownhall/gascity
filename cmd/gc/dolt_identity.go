package main

import (
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// managedDoltServingDataDirFn is the seam used by tests to stub the live
// @@datadir read without a running Dolt server.
var managedDoltServingDataDirFn = managedDoltServingDataDir

// managedDoltServingDataDirDirectFn is the seam used by tests to observe the
// driver-connection path that a configured managed password selects.
var managedDoltServingDataDirDirectFn = managedDoltServingDataDirDirect

// managedDoltServingDataDir asks the managed Dolt SQL server bound to the
// city's managed port for its active data directory (`SELECT @@datadir`). Host
// and user are left empty so the canonical managed defaults
// (managedDoltConnectHost + root) apply. Like the other health probes, a
// configured managed password selects the pooled driver connection, which
// keeps it away from the dolt CLI. The query is bounded by ctx.
func managedDoltServingDataDir(ctx context.Context, port string) (string, error) {
	if managedDoltPassword() != "" {
		return managedDoltServingDataDirDirectFn(ctx, port)
	}
	out, err := runManagedDoltSQLContext(ctx, "", port, "", "-r", "csv", "-q", "SELECT @@datadir")
	if err != nil {
		return "", err
	}
	return firstManagedDoltCSVValue(out), nil
}

// managedDoltServingDataDirDirect reads @@datadir over the pooled driver
// connection, bounded by both ctx and managedDoltSQLCommandTimeout.
func managedDoltServingDataDirDirect(ctx context.Context, port string) (string, error) {
	db, err := managedDoltOpenDB("", port, "")
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, managedDoltSQLCommandTimeout)
	defer cancel()
	var dataDir string
	if err := db.QueryRowContext(ctx, "SELECT @@datadir").Scan(&dataDir); err != nil {
		return "", err
	}
	return strings.TrimSpace(dataDir), nil
}

// firstManagedDoltCSVValue returns the first data cell of a single-column CSV
// result (the row after the header). It uses encoding/csv (like
// managedDoltUserDatabasesFromCSV) so RFC 4180 quoting/escaping is handled
// correctly. Empty string if there is no data row or the output is unparseable
// (callers treat that as "cannot determine" → fail open).
func firstManagedDoltCSVValue(out string) string {
	reader := csv.NewReader(strings.NewReader(out))
	reader.FieldsPerRecord = 1
	header := false
	for {
		record, err := reader.Read()
		if err != nil { // io.EOF or parse error → no usable value
			return ""
		}
		if len(record) == 0 {
			continue
		}
		if !header {
			header = true // first record is the @@datadir column header
			continue
		}
		return strings.TrimSpace(record[0])
	}
}

// managedDoltDataDirMismatchFn is the seam used by the reconciler gate (and its
// tests) so the steady-state hold logic can be exercised without a live Dolt.
var managedDoltDataDirMismatchFn = managedDoltDataDirMismatch

// managedDoltDataDirMismatch reports whether the managed Dolt server currently
// bound to this city's port is serving a DIFFERENT data directory than gc
// expects — i.e. a foreign/"squatter" Dolt has taken the port. When no live
// port resolves because the managed state is stale (#7294), the port the stale
// record names is probed instead: after a crash that port may be held by a
// squatter, which is exactly the gate's condition.
//
// It returns true ONLY on a confirmed mismatch: a successful @@datadir read
// whose value differs from the expected ${cityPath}/.beads/dolt. Any inability
// to determine identity (not a bd-store city, no resolvable managed port and no
// reachable recorded port, query error, unparseable result) returns false —
// failing OPEN so a transient SQL hiccup never wedges the fleet. Genuine
// store-unreachability is already handled by the demand-read error path
// (storeQueryPartial); this check covers the case the partial path cannot see:
// a *successful* read of the *wrong* store.
//
// Probe errors are logged to stderr (best-effort) so a persistent fail-open is
// observable rather than silent.
//
// Motivation: the 2026-06-01 fleet-drain incident (gastownhall/gascity#2930) —
// managed Dolt died (ENOSPC), a standalone bd Dolt squatted the vacated port,
// and the reconciler read zero demand from the wrong store and drained every
// min=0 pool with no respawn.
func managedDoltDataDirMismatch(ctx context.Context, cityPath string, stderr io.Writer) bool {
	if !cityUsesBdStoreContract(cityPath) {
		return false
	}
	layout, err := resolveManagedDoltRuntimeLayout(cityPath)
	if err != nil || strings.TrimSpace(layout.DataDir) == "" {
		return false
	}
	port := strings.TrimSpace(currentResolvableManagedDoltPort(cityPath))
	if port == "" {
		// Stale managed state (#7294): the recorded server is down, so no live
		// port resolves — but the record still names the port it died on, and
		// after the crash something else may be holding exactly that port. Fall
		// back to the recorded port and let the TCP dial gate it: a vacant port
		// means no squatter (gate stays open at the dial), and a listener there
		// still has to survive the @@datadir read before anything holds.
		port = recordedManagedDoltProbePort(cityPath, layout)
		if port == "" || !doltPortReachable(port) {
			return false
		}
	}
	return managedDoltDataDirMismatchForConn(ctx, layout.DataDir, port, stderr)
}

// recordedManagedDoltProbePort returns the port a stale runtime-state record
// names, as a last-known-endpoint hint for the identity gate. The published
// state hint is preferred while the lifecycle is owned; otherwise the provider
// record is read directly. Either record only counts when it can name THIS
// layout's endpoint (see recordedStateProbePort).
func recordedManagedDoltProbePort(cityPath string, layout managedDoltRuntimeLayout) string {
	if hint, found, err := readPublishedDoltRuntimeStateHint(cityPath); err == nil && found {
		if port := recordedStateProbePort(hint, layout); port != "" {
			return port
		}
	}
	state, err := readDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath))
	if err != nil {
		return ""
	}
	return recordedStateProbePort(state, layout)
}

// recordedStateProbePort validates a stale record's port for the probe
// fallback: the port must be a real TCP port, and the record's data dir, when
// present, must be the layout's own — a record pointing at another city's data
// dir must not steer the probe at that city's endpoint.
func recordedStateProbePort(state doltRuntimeState, layout managedDoltRuntimeLayout) string {
	if !validDoltPort(state.Port) {
		return ""
	}
	if dataDir := strings.TrimSpace(state.DataDir); dataDir != "" && !samePath(dataDir, layout.DataDir) {
		return ""
	}
	return strconv.Itoa(state.Port)
}

// managedDoltDataDirMismatchForConn is the seam-backed core: it reads the live
// @@datadir over the managed connection and compares it to expectedDataDir.
// Split out from managedDoltDataDirMismatch so the read+compare logic is unit
// testable without satisfying the bd-store-contract / port-resolution gates.
func managedDoltDataDirMismatchForConn(ctx context.Context, expectedDataDir, port string, stderr io.Writer) bool {
	serving, err := managedDoltServingDataDirFn(ctx, port)
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "managed dolt identity probe failed (treating as healthy): %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return false
	}
	return dataDirIsMismatch(serving, expectedDataDir)
}

// dataDirIsMismatch reports whether two data-dir paths refer to different
// directories. Either side empty → false (cannot conclude a mismatch; fail
// open). Comparison is symlink/abs-normalized via samePath.
func dataDirIsMismatch(serving, expected string) bool {
	serving = strings.TrimSpace(serving)
	expected = strings.TrimSpace(expected)
	if serving == "" || expected == "" {
		return false
	}
	return !samePath(serving, expected)
}

// storeIdentityHold reports whether this reconcile tick must hold (suppress the
// drain) because the managed Dolt store identity cannot be trusted. It is gated
// to the actual drain moment — drainPending is true only when the sweep would
// close a running pool session this tick (see poolSweepWouldDrain). A steady
// warm fleet (desired == current) never drains, so it never pays the @@datadir
// probe; the cost is bounded to scale-down events, which is exactly when a
// squatter could cause harm.
func storeIdentityHold(ctx context.Context, cityPath string, drainPending bool, stderr io.Writer) bool {
	if !drainPending {
		return false
	}
	return managedDoltDataDirMismatchFn(ctx, cityPath, stderr)
}
