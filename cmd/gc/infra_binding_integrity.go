package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
)

// infraBindingQuickCheck reads every page of a binding database
// (beads.SQLiteQuickCheck). Overridden by tests that count or stub the probe.
var infraBindingQuickCheck = beads.SQLiteQuickCheck

// infraBindingSnapshotsNamed caps how many snapshot ids a binding-corrupt
// refusal lists: the newest are the ones an operator restores from.
const infraBindingSnapshotsNamed = 3

// infraBindingSnapshots is what a binding-corrupt refusal says about the
// snapshots the operator can restore from: the default snapshot directory,
// its complete snapshots newest first, and why they could not be listed.
type infraBindingSnapshots struct {
	Dir string
	IDs []string
	Err error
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
// the snapshots its advice names. fault is the quick_check error.
func infraBindingCorruptReport(cityPath string, target infraBindingTarget, fault error) infraMigrationReport {
	dir := storageSnapshotDefaultDir(cityPath)
	snapshots := &infraBindingSnapshots{Dir: dir}
	complete, _, err := snapshotIDs(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		snapshots.Err = err
	default:
		sort.Slice(complete, func(i, j int) bool { return snapshotIDLess(complete[j], complete[i]) })
		if len(complete) > infraBindingSnapshotsNamed {
			complete = complete[:infraBindingSnapshotsNamed]
		}
		snapshots.IDs = complete
	}
	return infraMigrationReport{Outcome: infraMigrationBindingCorrupt, Target: target, Fault: fault, Snapshots: snapshots}
}

// infraBindingCorruptAdvice is the one sentence a binding-corrupt verdict
// renders: what is damaged, the restore the operator runs, and the snapshots
// they can choose from. The boot gate's refusal, its event and the doctor
// check all carry it.
func infraBindingCorruptAdvice(report infraMigrationReport, logPrefix string) string {
	fault := "SQLite reports it damaged"
	if report.Fault != nil {
		fault = report.Fault.Error()
	}
	available := "no snapshot list was read"
	if s := report.Snapshots; s != nil {
		switch {
		case s.Err != nil:
			available = fmt.Sprintf("the snapshots in %s could not be listed: %v", s.Dir, s.Err)
		case len(s.IDs) == 0:
			available = fmt.Sprintf("%s holds no complete snapshot (none)", s.Dir)
		default:
			available = fmt.Sprintf("the newest complete snapshots in %s are %s", s.Dir, infraStrandedIDList(s.IDs))
		}
	}
	return fmt.Sprintf("%s: binding %q database %s is corrupt (%s), so every read that reaches a damaged page fails and the city is not started. Stop the city and restore the binding from a snapshot: `%s`, then `%s`, choosing <id>; %s. For a snapshot written with --to, add --to <dir> as \"Restoring the binding\" in docs/runbooks/split-storage-classes.md describes.",
		logPrefix, report.Target.Binding, report.Target.Database, fault, storageStopCommand, snapshotRestoreCommand("<id>"), available)
}
