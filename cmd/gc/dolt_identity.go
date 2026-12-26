package main

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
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
// expects — i.e. a foreign/"squatter" Dolt has taken the port.
//
// When no live managed port resolves because the managed record is stale (its
// server died), the port the record last named is probed instead, provided gc
// owns the city's Dolt lifecycle and something listens there (see
// recordedManagedDoltProbePort).
//
// It returns true ONLY on a confirmed mismatch: a successful @@datadir read
// whose value differs from the expected ${cityPath}/.beads/dolt. Any inability
// to determine identity (not a bd-store city, no live or recorded managed port,
// no gc-owned Dolt lifecycle behind the recorded port, nothing listening on it,
// query error, unparseable result) returns false — failing OPEN so a transient
// SQL hiccup never wedges the fleet. Genuine store-unreachability is already
// handled by the demand-read error path (storeQueryPartial); this check covers
// the case the partial path cannot see: a *successful* read of the *wrong*
// store.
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
		// The managed record is stale (its server died), which is exactly when
		// a squatter can take the port: probe whatever answers on the port the
		// record last named. A vacant port is skipped, since demand reads
		// against it fail as errors the partial-read path already refuses to
		// drain on. The dial never binds, so it cannot steal the port from a
		// concurrent managed start.
		port = recordedManagedDoltProbePort(cityPath, layout, stderr)
		if port == "" || !doltPortReachable(port) {
			return false
		}
	}
	return managedDoltDataDirMismatchForConn(ctx, layout.DataDir, port, stderr)
}

// recordedManagedDoltProbePort returns the port a managed runtime record last
// named for layout's data dir, whether or not its server is still alive: the
// published hint, else the provider record. Only a city whose Dolt lifecycle
// gc owns has such a port. Any other city (DoltLite, a bd-owned scope) can
// still carry a provider record from an earlier stop, but its store never
// reads that port, so it returns "" there, and also when ownership cannot be
// determined. It returns "" when neither record names a port in 1-65535 for
// this data dir. It never scans for a next-available port and never writes
// state.
func recordedManagedDoltProbePort(cityPath string, layout managedDoltRuntimeLayout, stderr io.Writer) string {
	owned, err := managedDoltLifecycleOwned(cityPath)
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "managed dolt identity probe: determine managed dolt ownership: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return ""
	}
	if !owned {
		return ""
	}
	hint, found, err := readPublishedDoltRuntimeStateHint(cityPath)
	if err != nil && stderr != nil {
		fmt.Fprintf(stderr, "managed dolt identity probe: %v\n", err) //nolint:errcheck // best-effort stderr
	}
	if found && recordedManagedDoltStateNamesDataDir(hint, layout.DataDir) {
		return strconv.Itoa(hint.Port)
	}
	state, err := readDoltRuntimeStateFile(providerManagedDoltStatePath(cityPath))
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && stderr != nil {
			fmt.Fprintf(stderr, "managed dolt identity probe: read provider state: %v\n", err) //nolint:errcheck // best-effort stderr
		}
		return ""
	}
	if recordedManagedDoltStateNamesDataDir(state, layout.DataDir) {
		return strconv.Itoa(state.Port)
	}
	return ""
}

// recordedManagedDoltStateNamesDataDir reports whether state records a valid
// port for dataDir. An empty recorded data dir counts as the managed one, as
// in repairedManagedDoltRuntimeState.
func recordedManagedDoltStateNamesDataDir(state doltRuntimeState, dataDir string) bool {
	if state.Port < 1 || state.Port > 65535 {
		return false
	}
	recorded := strings.TrimSpace(state.DataDir)
	return recorded == "" || samePath(recorded, dataDir)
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
