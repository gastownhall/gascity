package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// The bootstrap schema gate holds a gc-managed scope's fresh bootstrap to the
// schema of the beads library linked into gc. The bd pack's init migrates a
// database it bootstraps to its own bd's schema, so a bd newer than the
// linked library leaves a canonical database gc's native store can never
// open. When that bd was not pinned by the operator, only found on PATH, gc
// refuses the bootstrap before anything adopts the store. A pinned bd, and any
// database that existed before the init, keep the bd-schema notice
// (bd_schema_gap.go) instead.

// bdBootstrapGateDeps are the reads and writes behind the gate, swapped by
// tests.
type bdBootstrapGateDeps struct {
	read func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
	// countIssues counts the issues in a database on the managed server at
	// port; drop drops that database.
	countIssues func(port, database string) (int, error)
	drop        func(port, database string) error
}

// liveBdBootstrapGateDeps reads and writes the real managed server.
var liveBdBootstrapGateDeps = bdBootstrapGateDeps{
	read:        readBdScopeSchemaGap,
	countIssues: managedDoltCountIssues,
	drop:        managedDoltDropDatabase,
}

// bdBootstrapGateSQLTimeout bounds each statement the gate runs.
const bdBootstrapGateSQLTimeout = 10 * time.Second

// managedDoltCountIssues counts the rows of database's issues table on the
// managed server at port.
func managedDoltCountIssues(port, database string) (int, error) {
	if !validDoltDatabaseIdentifier(database) {
		return 0, fmt.Errorf("invalid database identifier %q", database)
	}
	// Pooled handle owned by internal/doltpool; do not Close.
	db, err := managedDoltOpenDB("", port, "root")
	if err != nil {
		return 0, fmt.Errorf("connect to managed Dolt on port %s: %w", port, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), bdBootstrapGateSQLTimeout)
	defer cancel()
	var n int
	query := "SELECT COUNT(*) FROM " + managedDoltQuoteIdent(database) + "." + managedDoltQuoteIdent("issues")
	if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// managedDoltDropDatabase drops database on the managed server at port.
func managedDoltDropDatabase(port, database string) error {
	if !validDoltDatabaseIdentifier(database) {
		return fmt.Errorf("invalid database identifier %q", database)
	}
	// Pooled handle owned by internal/doltpool; do not Close.
	db, err := managedDoltOpenDB("", port, "root")
	if err != nil {
		return fmt.Errorf("connect to managed Dolt on port %s: %w", port, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), bdBootstrapGateSQLTimeout)
	defer cancel()
	_, err = db.ExecContext(ctx, "DROP DATABASE IF EXISTS "+managedDoltQuoteIdent(database))
	return err
}

// bdBootstrapProvenance is what the gate knows about a scope's init before it
// runs: that the init is about to create the scope's database on the managed
// server, with a bd nobody pinned.
type bdBootstrapProvenance struct {
	scope    string
	port     string
	database string
	bdPath   string
	// witnessExisted reports that the scope's bootstrap witness was on disk
	// before the init, so a rollback leaves it for its owner.
	witnessExisted bool
}

// bdBootstrapWitnessPath is the file the bd pack's init writes once it has
// bootstrapped a scope; its absence makes the next init bootstrap again.
func bdBootstrapWitnessPath(dir string) string {
	return filepath.Join(dir, ".beads", ".local_version")
}

// aheadOfLinked reports whether the database is ahead of the linked library
// on either lane. The gap's direction names only the first lane that differs,
// so a database behind on main and ahead on the ignored lane reads as behind
// there while the library still cannot open it.
func (g bdSchemaGap) aheadOfLinked() bool {
	return g.observed.Main > g.linked.Main || g.observed.Ignored > g.linked.Ignored
}

// sampleBdBootstrapProvenance runs before a managed scope's init. It returns
// nil when the gate does not apply: the scope is not one whose database the bd
// pack adopts on gc's managed Dolt server (bdSchemaScopeEligible), no managed
// port resolves, the database already exists in the managed catalog or the
// catalog cannot be listed, or the scope's bd is pinned.
func sampleBdBootstrapProvenance(cityPath, dir, database string) (*bdBootstrapProvenance, error) {
	database = strings.TrimSpace(database)
	if database == "" || isLegacyManagedDoltProbeDatabase(database) || !bdSchemaScopeEligible(cityPath, dir) || isExternalDolt(cityPath) {
		return nil, nil
	}
	port := currentResolvableManagedDoltPort(cityPath)
	if port == "" {
		return nil, nil
	}
	dbs, err := managedDoltListUserDatabases(port)
	if err != nil {
		// Without the catalog the gate cannot tell a bootstrap from an
		// existing database, and it never refuses or drops a database it
		// cannot prove this init created. The init's own catalog verify
		// reports a server that cannot list.
		log.Printf("gc: bootstrap schema gate skipped for scope %s: listing the managed Dolt catalog: %v", dir, err)
		return nil, nil
	}
	for _, d := range dbs {
		if strings.EqualFold(d, database) {
			return nil, nil
		}
	}
	bdPath, pinned, err := resolveBdBinaryForScopeWithSource(cityPath, dir)
	switch {
	case errors.Is(err, errBdNotOnPath), errors.Is(err, errWorkspacePathHasNoBd):
		// The provider op runs whichever bd its own PATH finds: unpinned.
		bdPath, pinned = "", false
	case err != nil:
		return nil, fmt.Errorf("resolving the bd that bootstraps scope %s: %w", dir, err)
	}
	if pinned {
		return nil, nil
	}
	_, statErr := os.Stat(bdBootstrapWitnessPath(dir))
	switch {
	case statErr == nil:
	case os.IsNotExist(statErr):
	default:
		return nil, fmt.Errorf("checking the bootstrap witness of scope %s: %w", dir, statErr)
	}
	return &bdBootstrapProvenance{
		scope:          dir,
		port:           port,
		database:       database,
		bdPath:         bdPath,
		witnessExisted: statErr == nil,
	}, nil
}

// check runs after the init and before anything adopts the store. It returns
// a *bdBootstrapSchemaAheadError when the bootstrap left the database ahead of
// the linked library, after rolling back what the bootstrap created, and an
// error when the database's schema could not be read: an unverified bootstrap
// never proceeds as if verified.
func (p *bdBootstrapProvenance) check(cityPath string, deps bdBootstrapGateDeps) error {
	if p == nil {
		return nil
	}
	gap, found, err := deps.read(cityPath, bdSchemaScope{root: p.scope})
	if err != nil {
		return fmt.Errorf("verifying the schema of database %q that this bootstrap created: %w", p.database, err)
	}
	if !found || !gap.aheadOfLinked() {
		return nil
	}
	refusal := &bdBootstrapSchemaAheadError{
		scope:     p.scope,
		database:  p.database,
		bdPath:    p.bdPath,
		bdVersion: bdVersionLine(p.bdPath),
		observed:  gap.observed,
		linked:    gap.linked,
	}
	p.rollBack(deps, refusal)
	return refusal
}

// rollBack undoes a refused bootstrap as far as it is safe to and records the
// outcome on refusal. It drops the database only while it holds no issues, so
// it never discards work, and removes the bootstrap witness only when this
// init wrote it. Any doubt keeps the database.
func (p *bdBootstrapProvenance) rollBack(deps bdBootstrapGateDeps, refusal *bdBootstrapSchemaAheadError) {
	n, err := deps.countIssues(p.port, p.database)
	switch {
	case err != nil:
		refusal.kept = fmt.Sprintf("counting its issues failed: %v", err)
		return
	case n > 0:
		refusal.kept = fmt.Sprintf("it holds %d issues", n)
		return
	}
	if err := deps.drop(p.port, p.database); err != nil {
		refusal.kept = fmt.Sprintf("dropping it failed: %v", err)
		return
	}
	refusal.dropped = true
	if p.witnessExisted {
		return
	}
	if err := os.Remove(bdBootstrapWitnessPath(p.scope)); err != nil && !os.IsNotExist(err) {
		refusal.witnessErr = err
	}
}
