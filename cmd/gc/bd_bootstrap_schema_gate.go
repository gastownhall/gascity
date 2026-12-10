package main

import (
	"errors"
	"fmt"
	"strings"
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
}

// liveBdBootstrapGateDeps reads the real database.
var liveBdBootstrapGateDeps = bdBootstrapGateDeps{
	read: readBdScopeSchemaGap,
}

// bdBootstrapProvenance is what the gate knows about a scope's init before it
// runs: that the init is about to create the scope's database on the managed
// server, with a bd nobody pinned.
type bdBootstrapProvenance struct {
	scope    string
	port     string
	database string
	bdPath   string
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
// port resolves, the database already exists in the managed catalog, or the
// scope's bd is pinned.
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
		return nil, fmt.Errorf("listing the managed Dolt catalog before initializing scope %s: %w", dir, err)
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
	return &bdBootstrapProvenance{
		scope:    dir,
		port:     port,
		database: database,
		bdPath:   bdPath,
	}, nil
}

// check runs after the init and before anything adopts the store. It returns
// a *bdBootstrapSchemaAheadError when the bootstrap left the database ahead of
// the linked library, and an error when the database's schema could not be
// read: an unverified bootstrap never proceeds as if verified.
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
	return &bdBootstrapSchemaAheadError{
		scope:     p.scope,
		database:  p.database,
		bdPath:    p.bdPath,
		bdVersion: bdVersionLine(p.bdPath),
		observed:  gap.observed,
		linked:    gap.linked,
	}
}
