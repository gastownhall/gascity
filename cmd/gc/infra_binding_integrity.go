package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/citylayout"
)

// infraBindingQuickCheck reads every page of a binding database
// (beads.SQLiteQuickCheck). Overridden by tests that count or stub the probe.
var infraBindingQuickCheck = beads.SQLiteQuickCheck

// infraBindingSnapshotsNamed caps how many snapshots of each directory a
// binding-corrupt refusal names: the newest are the ones an operator restores
// from.
const infraBindingSnapshotsNamed = 3

// infraBindingArchivePack and infraBindingArchiveName place the snapshots the
// core pack's binding-snapshot order writes: binding-archive in that pack's
// state directory (internal/bootstrap/packs/core/orders/binding-snapshot.toml).
const (
	infraBindingArchivePack = "core"
	infraBindingArchiveName = "binding-archive"
)

// infraBindingArchiveDir is the directory the binding-snapshot order writes
// its snapshots to: the GC_PACK_STATE_DIR every order of the core pack runs
// with (orderExecEnvWithError), joined with binding-archive.
func infraBindingArchiveDir(cityPath string) string {
	return filepath.Join(citylayout.PackStateDir(cityPath, infraBindingArchivePack), infraBindingArchiveName)
}

// infraBindingSnapshotDir is what a binding-corrupt refusal says about one
// directory the operator can restore from: the directory, its newest complete
// snapshots, newest first, and why they could not be listed.
type infraBindingSnapshotDir struct {
	Dir string
	IDs []string
	Err error
}

// listInfraBindingSnapshots reads dir's newest complete snapshots, at most
// infraBindingSnapshotsNamed of them. A directory that does not exist holds
// none.
func listInfraBindingSnapshots(dir string) infraBindingSnapshotDir {
	listing := infraBindingSnapshotDir{Dir: dir}
	complete, _, err := snapshotIDs(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		listing.Err = err
	default:
		sort.Slice(complete, func(i, j int) bool { return snapshotIDLess(complete[j], complete[i]) })
		listing.IDs = complete[:min(len(complete), infraBindingSnapshotsNamed)]
	}
	return listing
}

// advice is the directory's part of a binding-corrupt refusal: each snapshot
// it names as the command that restores it, --to included, so the operator
// can run it as printed.
func (s infraBindingSnapshotDir) advice() string {
	switch {
	case s.Err != nil:
		return fmt.Sprintf("the snapshots in %s could not be listed: %v", s.Dir, s.Err)
	case len(s.IDs) == 0:
		return fmt.Sprintf("%s holds no complete snapshot", s.Dir)
	}
	commands := make([]string, len(s.IDs))
	for i, id := range s.IDs {
		commands[i] = "`" + snapshotRestoreInstruction(id, s.Dir) + "`"
	}
	return fmt.Sprintf("the newest complete snapshots in %s restore with %s", s.Dir, strings.Join(commands, ", "))
}

// proveInfraBindingPages runs PRAGMA quick_check over target's database and
// logs one line with its size, verdict and duration. A nil error means every
// page read back; an error wrapping beads.ErrSQLiteCorrupt means SQLite
// reported damage; any other error means the check could not run.
func proveInfraBindingPages(target infraBindingTarget, logPrefix string, stderr io.Writer) error {
	size := "size unknown"
	if info, err := os.Stat(target.Database); err == nil {
		size = fmt.Sprintf("%d bytes", info.Size())
	}
	started := time.Now()
	err := infraBindingQuickCheck(context.Background(), target.Database)
	verdict := "ok"
	if err != nil {
		verdict = "failed"
	}
	fmt.Fprintf(stderr, "%s: binding %q: PRAGMA quick_check of %s (%s) %s in %s\n", //nolint:errcheck // best-effort stderr
		logPrefix, target.Binding, target.Database, size, verdict, time.Since(started).Round(time.Millisecond))
	if err != nil {
		return fmt.Errorf("proving the pages of binding %q: %w", target.Binding, err)
	}
	return nil
}

// infraBindingCorruptReport is the binding-corrupt verdict on target, with
// the snapshots its advice names: those in the snapshot commands' default
// directory, then those the binding-snapshot order wrote. fault is the
// quick_check error.
func infraBindingCorruptReport(cityPath string, target infraBindingTarget, fault error) infraMigrationReport {
	snapshots := []infraBindingSnapshotDir{
		listInfraBindingSnapshots(storageSnapshotDefaultDir(cityPath)),
		listInfraBindingSnapshots(infraBindingArchiveDir(cityPath)),
	}
	return infraMigrationReport{Outcome: infraMigrationBindingCorrupt, Target: target, Fault: fault, Snapshots: snapshots}
}

// infraBindingRestoreHint is the restore sequence a binding-corrupt verdict
// names, with the snapshot and its directory left for the operator to choose.
func infraBindingRestoreHint() string {
	return "`" + storageStopCommand + "`, then `" + snapshotRestoreInstruction("<id>", "<dir>") + "`"
}

// infraBindingCorruptAdvice is the one sentence a binding-corrupt verdict
// renders: what is damaged, what that does to the city (consequence: the
// boot's refusal says the city is not started, the doctor check what a boot
// of it does), the restore the operator runs, and the snapshots they can
// choose from. The boot gate's refusal, its event and the doctor check all
// carry it.
func infraBindingCorruptAdvice(report infraMigrationReport, logPrefix, consequence string) string {
	fault := "SQLite reports it damaged"
	if report.Fault != nil {
		fault = report.Fault.Error()
	}
	available := "no snapshot list was read"
	if len(report.Snapshots) > 0 {
		parts := make([]string, len(report.Snapshots))
		for i, s := range report.Snapshots {
			parts[i] = s.advice()
		}
		available = strings.Join(parts, "; ")
	}
	return fmt.Sprintf("%s: binding %q database %s is corrupt (%s), so every read that reaches a damaged page fails and %s. Stop the city and restore the binding from a snapshot: %s, choosing <id> and the <dir> that holds it; %s. \"Restoring the binding\" in docs/runbooks/split-storage-classes.md describes the sequence.",
		logPrefix, report.Target.Binding, report.Target.Database, fault, consequence, infraBindingRestoreHint(), available)
}
