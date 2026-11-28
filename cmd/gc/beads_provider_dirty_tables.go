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
// gc never commits, stages or resets a scope's working set to get past the
// refusal. From outside the database it cannot tell its own interrupted
// bootstrap from issues, `bd config set` rows or another client's writes that
// sit uncommitted in the same tables, and committing would also erase the
// dirty-working-set signal the provider's own remedy keys on. That remedy is
// ownership-scoped and lives in the gc-beads-bd provider: under its exclusive
// init lock, heal_interrupted_bootstrap resets only a database that is an
// interrupted bootstrap (dirty bd tables, no issues, clean config and
// metadata), and finish_bd_schema_migrations then runs `bd migrate schema` to
// a settled schema. The recovery below re-runs the provider init so that
// remedy gets its chance, and stops after a bounded number of re-runs.

// maxBdInitDirtyTableRounds bounds how many times the recovery re-runs the
// provider init while beads keeps refusing. A database the provider will not
// heal never converges, and the bound keeps it from spinning forever.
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

// recoverBdInitFromDirtyTables re-runs the provider init that just failed with
// beads' dirty-table refusal (initErr), repeating while the refusal persists.
// reinit re-runs the same init the caller attempted; database names the scope's
// Dolt database for the terminal error. It never writes to the database itself.
//
// It returns nil once a re-run succeeds and returns any other re-run failure
// unchanged. After maxBdInitDirtyTableRounds refusals it returns an error that
// wraps the last one and tells the operator how to review the working set.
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
	return fmt.Errorf("bd init still reports dirty tables in Dolt database %q after %d re-runs; "+
		"gc commits nothing in a scope's working set and the provider resets only an interrupted bootstrap "+
		"(dirty bd tables, no issues, clean config and metadata tables): review the uncommitted tables "+
		"(SELECT * FROM dolt_status in database %q), commit or discard them, then retry: %w",
		database, maxBdInitDirtyTableRounds, database, err)
}
