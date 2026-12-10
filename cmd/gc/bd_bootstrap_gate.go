package main

import (
	"errors"
	"fmt"
	"strings"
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
// creates the canonical database, and which bd — chosen by whom — runs.
type bdBootstrapProvenance struct {
	gateEligible      bool
	createdByThisInit bool
	bdPath            string
	pinned            bool
}

// bdBootstrapGateDeps are the server reads and writes behind the gate,
// swapped by tests. drop is the rollback the refusal performs on an empty
// database it created (AC-3); until that lands it is never invoked.
type bdBootstrapGateDeps struct {
	read func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
	drop func(port, database string) error
}

// liveBdBootstrapGateDeps reads real databases.
var liveBdBootstrapGateDeps = bdBootstrapGateDeps{
	read: readBdScopeSchemaGap,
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
	return &bdBootstrapSchemaAheadError{
		bdPath:    p.bdPath,
		bdVersion: bdVersionLine(p.bdPath),
		database:  database,
		observed:  gap.observed,
		linked:    gap.linked,
	}
}
