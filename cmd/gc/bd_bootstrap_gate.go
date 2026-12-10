package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The bootstrap schema gate (#5348). A gc-managed bootstrap runs whichever bd
// resolveBdBinaryForScope names for the scope — the [workspace.env] pin when
// an operator declared one, else whatever PATH resolves. An unpinned bd from
// a release line ahead of the beads library linked into gc migrates the
// database it creates past what gc's native reader can open, and the damage
// surfaces only after adoption (checkSchemaCompat, the factory's CLI
// fallback, the bd_schema_gap notice). The gate refuses at the source: when
// this init itself created the database and no pin chose the bd, and the
// database reads ahead of the linked schema on either lane, bootstrap stops
// before the readiness wait, the catalog verify and the hook install.
//
// Three facts keep the gate off work it must not touch:
//   - an operator's pin owns the outcome: a pinned bd bootstraps at any
//     release line, and the existing bd-schema notice carries any gap it
//     leaves;
//   - a database that existed before this init (the managed catalog listed
//     it) is not this bootstrap's to refuse — the notice and the CLI fallback
//     keep carrying it;
//   - a scope that is not a gc-managed bd-contract scope with a resolvable
//     server (embedded, proxied, provider-owned, DoltLite, external, the
//     legacy probe database, or no server up yet) never runs the gate.

// bdBootstrapProvenance is what init sampled about a bootstrap before running
// it: whether the gate applies to this scope at all, whether this init
// creates the canonical database, which bd — chosen by whom — runs, and the
// facts the refusal's rollback needs (the server's port, and whether the
// .local_version witness predates the init).
type bdBootstrapProvenance struct {
	gateEligible      bool
	createdByThisInit bool
	bdPath            string
	pinned            bool
	port              string
	witnessExisted    bool
}

// bdBootstrapGateDeps are the server reads and writes behind the gate,
// swapped by tests.
type bdBootstrapGateDeps struct {
	read        func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
	countIssues func(port, database string) (int, error)
	drop        func(port, database string) error
}

// liveBdBootstrapGateDeps reads real databases, counts real bead rows and
// drops real ones.
var liveBdBootstrapGateDeps = bdBootstrapGateDeps{
	read:        readBdScopeSchemaGap,
	countIssues: countManagedDoltDatabaseIssues,
	drop:        dropManagedDoltDatabase,
}

// sampleBdBootstrapProvenance samples, before init runs, what the gate needs
// to know about the bootstrap it is about to watch: the scope's eligibility,
// whether the managed catalog already lists the canonical database (absent
// means this init creates it), and the bd the scope resolves with its
// provenance. A scope the gate does not serve answers the zero provenance
// with no error, and so does a scope no bd resolves for: the provider op
// reports the missing bd itself, so there is no bootstrap to verify. A
// catalog that cannot be listed is an error — without it the gate cannot
// know whose database it is watching.
func sampleBdBootstrapProvenance(cityPath, dir, database string) (bdBootstrapProvenance, error) {
	var p bdBootstrapProvenance
	if !bdSchemaScopeEligible(cityPath, dir) || isExternalDolt(cityPath) {
		return p, nil
	}
	if isLegacyManagedDoltProbeDatabase(database) {
		return p, nil
	}
	port := currentResolvableManagedDoltPort(cityPath)
	if port == "" {
		return p, nil
	}
	bdPath, pinned, err := resolveBdBinaryForScopeWithSource(cityPath, dir)
	if err != nil {
		if errors.Is(err, errBdNotOnPath) {
			return bdBootstrapProvenance{}, nil
		}
		return bdBootstrapProvenance{}, err
	}
	dbs, err := managedDoltListUserDatabases(port)
	if err != nil {
		return bdBootstrapProvenance{}, fmt.Errorf("determining whether this init creates database %q: %w", database, err)
	}
	p.gateEligible = true
	p.bdPath = bdPath
	p.pinned = pinned
	p.port = port
	_, statErr := os.Stat(filepath.Join(dir, ".beads", ".local_version"))
	p.witnessExisted = statErr == nil
	p.createdByThisInit = !catalogListsDatabase(dbs, database)
	return p, nil
}

// catalogListsDatabase reports whether a SHOW DATABASES snapshot names
// database, comparing the way the post-init verify does.
func catalogListsDatabase(dbs []string, database string) bool {
	database = strings.TrimSpace(database)
	for _, d := range dbs {
		if strings.EqualFold(strings.TrimSpace(d), database) {
			return true
		}
	}
	return false
}

// refuseBdBootstrapAheadOfLinkedSchema is the gate's post-init check: a
// bootstrap that created its database with an unpinned bd must not leave it
// ahead of the linked library's schema on either lane. It returns nil for
// every bootstrap it is not entitled to judge, a *bdBootstrapSchemaAheadError
// for the refusal, and a plain error when the schema itself could not be
// read — a database this init created whose cursors are unknown is not one
// gc can safely serve.
func refuseBdBootstrapAheadOfLinkedSchema(cityPath, dir, database string, p bdBootstrapProvenance) error {
	if !p.gateEligible || p.pinned || !p.createdByThisInit {
		return nil
	}
	gap, found, err := liveBdBootstrapGateDeps.read(cityPath, bdSchemaScope{root: dir})
	if err != nil {
		return fmt.Errorf("verifying the schema of database %q that this bootstrap created: %w", database, err)
	}
	if !found || !gap.aheadOfLinked() {
		return nil
	}
	refusal := &bdBootstrapSchemaAheadError{
		bdPath:    p.bdPath,
		bdVersion: bdVersionLine(p.bdPath),
		database:  database,
		observed:  gap.observed,
		linked:    gap.linked,
	}
	rollBackRefusedBootstrap(dir, database, p, refusal)
	return refusal
}

// rollBackRefusedBootstrap contains the damage of a refused bootstrap. The
// database is seconds old, but "created by this init" is not "empty": an
// operator's hook or a rerun may have written to it, so the bead rows are
// counted before anything is dropped. An empty database is dropped from the
// managed catalog, and the .local_version witness bd's init wrote goes with
// it — one that predates the init is an operator's and stays. A database
// that holds bead rows, whose count cannot be read, or whose drop fails is
// kept, and the refusal says which happened: kept data must never be masked
// by a cleanup that half-ran.
func rollBackRefusedBootstrap(dir, database string, p bdBootstrapProvenance, refusal *bdBootstrapSchemaAheadError) {
	issues, err := liveBdBootstrapGateDeps.countIssues(p.port, database)
	if err != nil {
		refusal.keptNote = fmt.Sprintf("; the database was kept: its issue count could not be read (%v), so gc will not drop it blindly", err)
		return
	}
	if issues > 0 {
		refusal.keptNote = fmt.Sprintf("; the database was kept: it already holds %d issue(s)", issues)
		return
	}
	if err := liveBdBootstrapGateDeps.drop(p.port, database); err != nil {
		refusal.keptNote = fmt.Sprintf("; the database was kept: dropping the empty database failed (%v)", err)
		return
	}
	refusal.droppedEmpty = true
	if p.witnessExisted {
		return
	}
	witness := filepath.Join(dir, ".beads", ".local_version")
	if err := os.Remove(witness); err != nil && !errors.Is(err, os.ErrNotExist) {
		refusal.keptNote = fmt.Sprintf("; the empty database was dropped, but removing the witness %s failed: %v", witness, err)
	}
}

// countManagedDoltDatabaseIssues counts the bead rows in database over a
// server-level connection to the managed Dolt at port, the connection shape
// the catalog listing uses (the database itself is not USEd).
func countManagedDoltDatabaseIssues(port, database string) (int, error) {
	host, user := managedDoltConnectHost(""), "root"
	db, err := managedDoltOpenDB(host, port, user)
	if err != nil {
		return 0, fmt.Errorf("connect to managed Dolt at %s:%s: %w", host, port, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	safe := strings.ReplaceAll(database, "`", "``")
	var n int
	if err := db.QueryRowContext(ctx, fmt.Sprintf("SELECT COUNT(*) FROM `%s`.issues", safe)).Scan(&n); err != nil { //nolint:gosec // G201: identifier-escaped
		return 0, fmt.Errorf("count issues in database %q: %w", database, err)
	}
	return n, nil
}

// dropManagedDoltDatabase drops database from the managed Dolt at port.
// Backticks in the identifier are escaped and IF EXISTS keeps the drop
// idempotent, the same contract as the teardown path's drops.
func dropManagedDoltDatabase(port, database string) error {
	host, user := managedDoltConnectHost(""), "root"
	db, err := managedDoltOpenDB(host, port, user)
	if err != nil {
		return fmt.Errorf("connect to managed Dolt at %s:%s: %w", host, port, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupDropTimeout)
	defer cancel()
	safe := strings.ReplaceAll(database, "`", "``")
	if _, err := db.ExecContext(ctx, fmt.Sprintf("DROP DATABASE IF EXISTS `%s`", safe)); err != nil { //nolint:gosec // G201: identifier-escaped
		return fmt.Errorf("drop database %q: %w", database, err)
	}
	return nil
}
