package main

import (
	"fmt"
	"strings"
)

// Recovery from beads' dirty-table schema-migration refusal.
//
// Every beads store open runs pending schema migrations, and the migration
// runner refuses to alter a table that already carries uncommitted working-set
// changes — it will not entangle a migration's DDL with unrelated dirty rows
// (github.com/steveyegge/beads internal/storage/schema.DirtyTablesError). The
// refusal prescribes `bd dolt commit` as the remedy, but that command also
// opens the store and hits the same refusal before its commit can clear the
// dirty state: the prescribed remedy is circular.
//
// Upstream broke that deadlock in beads#4567, but only for the embedded
// backend — cmd/bd's newDoltStore returns on cfg.ServerMode before it ever
// reaches the cfg.LenientOpen branch that opens past the guard, so a
// server-mode store (what `bd init --server` and therefore every `gc rig add`
// uses) still has no in-tool escape. The dirty working set is not exotic
// either: a healthy managed database normally sits with `config` modified, so
// the next schema bump meets this guard by default.
//
// gc never applies the commit remedy itself. It cannot tell its own
// interrupted bootstrap from rows another client left in the same database —
// issues, uncommitted `bd config set` rows, another initializer's migration
// step — and committing the whole working set also wipes the very
// dirty-working-set signal the gc-beads-bd script's ownership-scoped heal
// keys on: after such a commit the script no longer sees an interrupted
// bootstrap to reset, does not get migration consent for a database it did
// not create, and reports a partly migrated schema as ready. The script owns
// the remedy — under the exclusive init lock it resets exactly an interrupted
// bootstrap (dirty bd tables, no issues, clean `config` and `metadata`) and
// then finishes `bd migrate schema` — so the recovery here is a bounded
// re-run of the provider init that drives the script, and nothing else.

// maxBdInitDirtyTableRounds bounds how many times the recovery re-runs the
// provider init while beads keeps refusing over pre-existing dirty tables.
// One re-run is not always enough — bd init makes partial progress and
// re-dirties tables as it goes, and the dirty set observed in the field
// shrank 9 -> 1 -> 0 across two rounds — but a database that never converges
// must not re-run forever.
const maxBdInitDirtyTableRounds = 5

// bdInitDirtyTablesMarker is the stable part of beads' refusal text. It matches
// both the plain ("pending schema migrations alter pre-existing dirty tables")
// and ignored-migration ("pending ignored schema migrations alter ...") forms,
// and survives the wrapping every exec provider adds around bd's output.
const bdInitDirtyTablesMarker = "alter pre-existing dirty tables"

// isBdInitDirtyTablesError reports whether err is beads' refusal to migrate
// tables that already have uncommitted working-set changes.
func isBdInitDirtyTablesError(err error) bool {
	if err == nil {
		return false
	}
	return strings.Contains(strings.ToLower(err.Error()), bdInitDirtyTablesMarker)
}

// recoverBdInitFromDirtyTables clears the dirty-table deadlock that initErr
// reports by re-running init, repeating while init keeps refusing. reinit
// re-runs the same bd init the caller just attempted; the recovery itself
// commits, stages and resets nothing, leaving the scope's working set for the
// init script's ownership-scoped heal to judge.
//
// It returns nil once a re-run succeeds, and returns any other failure
// unchanged. After maxBdInitDirtyTableRounds refusals it stops and returns an
// error wrapping the last refusal: gc commits nothing in a scope's working
// set, so the operator is the one who can review and clear tables the
// script's heal will not touch.
func recoverBdInitFromDirtyTables(database string, initErr error, reinit func() error) error {
	err := initErr
	for round := 0; round < maxBdInitDirtyTableRounds; round++ {
		retryErr := reinit()
		if retryErr == nil {
			return nil
		}
		if !isBdInitDirtyTablesError(retryErr) {
			return retryErr
		}
		err = retryErr
	}
	return fmt.Errorf("bd init still refuses over pre-existing dirty tables in Dolt database %q after %d re-runs: %w; "+
		"gc commits nothing in a scope's working set and the init script resets only an interrupted bootstrap "+
		"(dirty bd tables, no issues, clean config and metadata); review the uncommitted tables with "+
		"SELECT * FROM %s.dolt_status, commit or discard them, then retry",
		database, maxBdInitDirtyTableRounds, err, managedDoltQuoteIdent(database))
}
