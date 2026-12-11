package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// The bootstrap schema gate holds a fresh bootstrap of a database on gc's
// managed Dolt server to the schema of the beads library linked into gc. The
// bd pack's init migrates a database it bootstraps to its own bd's schema, so
// a bd newer than the linked library leaves a canonical database gc's native
// store can never open. When that bd was not pinned by the operator, only
// found on PATH, gc refuses the bootstrap before anything adopts the store.
// It keeps the database it refused: a client can write to the database as soon
// as the bootstrap creates it, so dropping it could discard work. It keeps the
// refusal too (bdBootstrapRefusal), so no later start adopts the database
// unjudged: every later init of the scope judges it again before bd runs over
// it, and while the refusal stands the controller withholds the scope. A
// bootstrap is kept as a pending refusal from before the init creates the
// database until the gate judges it, so an init that fails in between leaves
// the database to the next init's judgment as well. A pinned bd, and any
// database that existed before the init with no refusal kept, keep the
// bd-schema notice (bd_schema_gap.go) instead.

// bdBootstrapGateDeps are the reads behind the gate, swapped by tests.
type bdBootstrapGateDeps struct {
	read func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
}

// liveBdBootstrapGateDeps reads the real database.
var liveBdBootstrapGateDeps = bdBootstrapGateDeps{read: readBdScopeSchemaGap}

// bdBootstrapProvenance is what the gate knows about a scope's init before it
// runs: that the init is about to create the scope's database on the managed
// server with a bd nobody pinned, or that the database is one whose bootstrap
// the gate refused before. bdVersion is what bdPath reported when the gate
// refused the database, empty until then.
type bdBootstrapProvenance struct {
	scope     string
	database  string
	bdPath    string
	bdVersion string
}

// aheadOfLinked reports whether the database is ahead of the linked library
// on either lane. The gap's direction names only the first lane that differs,
// so a database behind on main and ahead on the ignored lane reads as behind
// there while the library still cannot open it.
func (g bdSchemaGap) aheadOfLinked() bool {
	return g.observed.Main > g.linked.Main || g.observed.Ignored > g.linked.Ignored
}

// sampleBdBootstrapProvenance runs before a managed scope's init and returns
// the provenance the init's check judges once bd has run. It returns nil when
// the gate does not apply: the scope is not one whose database the bd pack
// adopts on gc's managed Dolt server (bdBootstrapGateCovers), no managed port
// resolves, the bd the scope's ops run is pinned, or the database already
// exists on that server and gc keeps no refusal of it. A database gc keeps a
// refusal of, one the gate refused or one whose bootstrap it never judged, is
// judged here, before the init runs bd over it, and a
// *bdBootstrapSchemaAheadError refuses it while it is ahead of the linked
// library. One that passes is judged again after the init, which may finish a
// bootstrap an earlier init began. When the gate cannot judge it, the sample
// fails rather than let the init adopt it. Before the init bootstraps a
// database, the sample keeps the bootstrap as a pending refusal, so an init
// that fails between creating the database and the check leaves the database
// to the next init's judgment, not to its adoption as preexisting.
func sampleBdBootstrapProvenance(cityPath, dir, database string) (*bdBootstrapProvenance, error) {
	database = strings.TrimSpace(database)
	if !bdBootstrapGateCovers(cityPath, dir, database) {
		return nil, nil
	}
	kept, err := keptBdBootstrapRefusal(cityPath, dir, database)
	if err != nil {
		return nil, err
	}
	port := currentResolvableManagedDoltPort(cityPath)
	if port == "" {
		if kept != nil {
			return nil, fmt.Errorf("judging database %q, whose %s bootstrap gc keeps, before initializing scope %s: the managed Dolt port does not resolve", database, kept.kind(), dir)
		}
		return nil, nil
	}
	bdPath, pinned, err := bdPackOpBdBinary(cityPath, dir)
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
	exists, err := managedDoltDatabaseExists(cityPath, port, database)
	if err != nil {
		return nil, fmt.Errorf("checking whether database %q exists before initializing scope %s: %w", database, dir, err)
	}
	bootstrap := &bdBootstrapProvenance{scope: dir, database: database, bdPath: bdPath}
	switch {
	case exists && kept != nil:
		judged := &bdBootstrapProvenance{scope: dir, database: database, bdPath: kept.BdPath, bdVersion: kept.BdVersion}
		if err := judged.check(cityPath, liveBdBootstrapGateDeps); err != nil {
			return nil, err
		}
	case exists:
		return nil, nil
	default:
		if err := recordBdBootstrapPending(cityPath, bootstrap); err != nil {
			return nil, fmt.Errorf("keeping database %q pending the schema gate's judgment before initializing scope %s: %w", database, dir, err)
		}
	}
	return bootstrap, nil
}

// bdBootstrapGateCovers reports whether the gate applies to database, the
// scope's database: a scope whose database the bd pack adopts on the city's
// managed Dolt server (bdSchemaScopeEligible and
// scopeDatabaseOnCityManagedDolt), in a city whose Dolt is not external.
func bdBootstrapGateCovers(cityPath, dir, database string) bool {
	return database != "" && !isLegacyManagedDoltProbeDatabase(database) && bdSchemaScopeEligible(cityPath, dir) &&
		!isExternalDolt(cityPath) && scopeDatabaseOnCityManagedDolt(cityPath, dir)
}

// scopeDatabaseOnCityManagedDolt reports whether scopeRoot's canonical config
// serves its database from the city's managed Dolt server: the scope's
// endpoint origin is managed_city, or inherited_city in a city at
// managed_city. A rig with an endpoint of its own keeps its database on
// another server, whose disk and catalog the gate cannot sample.
func scopeDatabaseOnCityManagedDolt(cityPath, scopeRoot string) bool {
	switch scopeEndpointOrigin(cityPath, scopeRoot) {
	case contract.EndpointOriginManagedCity:
		return true
	case contract.EndpointOriginInheritedCity:
		return scopeEndpointOrigin(cityPath, cityPath) == contract.EndpointOriginManagedCity
	default:
		return false
	}
}

// scopeEndpointOrigin is the endpoint origin scopeRoot's authoritative
// config.yaml records, empty when it has no authoritative config.
func scopeEndpointOrigin(cityPath, scopeRoot string) contract.EndpointOrigin {
	resolved, err := contract.ResolveScopeConfigState(fsys.OSFS{}, cityPath, scopeRoot, "")
	if err != nil || resolved.Kind != contract.ScopeConfigAuthoritative {
		return ""
	}
	return resolved.State.EndpointOrigin
}

// managedDoltDatabaseExists reports whether database already exists on the
// city's managed Dolt server at port: a directory on the server's disk backs
// it, or the server's catalog lists it. The catalog alone does not answer, as
// the bd pack's managed_backing_store_exists notes: CREATE DATABASE IF NOT
// EXISTS adopts a directory the server has not registered yet, so a database
// on disk but absent from the catalog existed all along.
func managedDoltDatabaseExists(cityPath, port, database string) (bool, error) {
	onDisk, err := managedDoltBackingStoreExists(cityPath, database)
	if err != nil || onDisk {
		return onDisk, err
	}
	dbs, err := managedDoltListUserDatabases(port)
	if err != nil {
		return false, fmt.Errorf("listing the managed Dolt catalog: %w", err)
	}
	for _, d := range dbs {
		if strings.EqualFold(d, database) {
			return true, nil
		}
	}
	return false, nil
}

// managedDoltBackingStoreExists reports whether the managed Dolt server's data
// directory holds an entry backing SQL database name database. Dolt serves a
// directory with '-' in its name as a database with '_', so names compare with
// '-' read as '_', and in any letter case, as the catalog check compares them:
// a near match reads as existing, which only keeps the gate off. A data
// directory that does not exist backs no database.
func managedDoltBackingStoreExists(cityPath, database string) (bool, error) {
	layout, err := resolveManagedDoltRuntimeLayoutStrict(cityPath)
	if err != nil {
		return false, err
	}
	entries, err := os.ReadDir(layout.DataDir)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading the managed Dolt data directory: %w", err)
	}
	want := strings.ReplaceAll(database, "-", "_")
	for _, entry := range entries {
		if strings.EqualFold(strings.ReplaceAll(entry.Name(), "-", "_"), want) {
			return true, nil
		}
	}
	return false, nil
}

// check judges the database p names: after the init's bootstrap, and before
// anything adopts the store, or before the init when gc keeps a refusal of
// the database. It returns a *bdBootstrapSchemaAheadError when the database
// is ahead of the linked library, and keeps that refusal for the scope
// (bdBootstrapRefusal) in place of any it had, and an error when the
// database's schema could not be read: an unverified bootstrap never proceeds
// as if verified. It leaves the database and the scope's files as the init
// left them.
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
	bdVersion := p.bdVersion
	if bdVersion == "" {
		bdVersion = bdVersionLine(p.bdPath)
	}
	refusal := &bdBootstrapSchemaAheadError{
		scope:     p.scope,
		database:  p.database,
		bdPath:    p.bdPath,
		bdVersion: bdVersion,
		observed:  gap.observed,
		linked:    gap.linked,
	}
	if err := recordBdBootstrapRefusal(cityPath, refusal); err != nil {
		return fmt.Errorf("%w; keeping the refusal for later starts failed, so a later start may adopt the database unjudged: %w", refusal, err)
	}
	return refusal
}

// bdBootstrapRefusal is what gc keeps of a bootstrap it refuses to adopt, so
// that the refusal outlives the start that made it: the database, the bd that
// bootstrapped it, and the refusal the operator is given. A pending refusal is
// provisional: gc keeps it from before the init that creates the database
// until the gate judges the database, so an init that fails in between (the
// gate's own schema read, the provider's finalize, the port-mirror sync)
// leaves a database the next init judges rather than one it adopts as
// preexisting. When the gate refuses the database, its refusal replaces the
// pending one. A refusal records a decision about the scope's data, not the
// state of a process, and nothing but settling it ends it. While it stands,
// every init of the scope judges the kept database before bd runs over it
// (sampleBdBootstrapProvenance) and the controller withholds the scope's store
// and routes (bdBootstrapRefusalWithholds). The init that adopts the scope's
// store removes it (clearBdBootstrapRefusal): an operator's pin, a database
// the gate passes, or a scope the gate no longer covers settles it. It is kept
// per scope under the city's runtime directory, not in the scope's .beads,
// which a failed gc rig add removes along with everything else it held.
type bdBootstrapRefusal struct {
	Scope     string `json:"scope"`
	Database  string `json:"database"`
	BdPath    string `json:"bd_path,omitempty"`
	BdVersion string `json:"bd_version,omitempty"`
	// Pending marks a bootstrap the gate has not judged yet.
	Pending   bool      `json:"pending,omitempty"`
	Refusal   string    `json:"refusal"`
	RefusedAt time.Time `json:"refused_at"`
}

// kind names the bootstrap the refusal holds: one the gate refused, or one it
// has not judged yet.
func (r *bdBootstrapRefusal) kind() string {
	if r.Pending {
		return "unjudged"
	}
	return "refused"
}

// bdBootstrapRefusalPath is the file that keeps scopeRoot's refusal, named for
// the scope's path as gc compares paths: any spelling of the scope (a path
// relative to the city, a symlink) finds the same file.
func bdBootstrapRefusalPath(cityPath, scopeRoot string) string {
	if !filepath.IsAbs(scopeRoot) {
		scopeRoot = filepath.Join(cityPath, scopeRoot)
	}
	sum := sha256.Sum256([]byte(normalizePathForCompare(scopeRoot)))
	return citylayout.RuntimePath(cityPath, "runtime", "bd-bootstrap-refusals", hex.EncodeToString(sum[:])+".json")
}

// recordBdBootstrapRefusal keeps the gate's refusal for its scope, in place of
// any refusal the scope had.
func recordBdBootstrapRefusal(cityPath string, refusal *bdBootstrapSchemaAheadError) error {
	return writeBdBootstrapRefusal(cityPath, bdBootstrapRefusal{
		Scope:     refusal.scope,
		Database:  refusal.database,
		BdPath:    refusal.bdPath,
		BdVersion: refusal.bdVersion,
		Refusal:   refusal.Error(),
	})
}

// recordBdBootstrapPending keeps a pending refusal of p's bootstrap for its
// scope, in place of any refusal the scope had: gc adopts no database whose
// bootstrap the gate has not judged.
func recordBdBootstrapPending(cityPath string, p *bdBootstrapProvenance) error {
	return writeBdBootstrapRefusal(cityPath, bdBootstrapRefusal{
		Scope:    p.scope,
		Database: p.database,
		BdPath:   p.bdPath,
		Pending:  true,
		Refusal: fmt.Sprintf("the bootstrap of database %q for scope %s by %s, found on PATH rather than pinned, has not been judged against the schema of the beads library linked into gc; the next start or reload judges the database before anything adopts it",
			p.database, p.scope, bdBootstrapBdName(p.bdPath)),
	})
}

// writeBdBootstrapRefusal writes refusal to its scope's file, stamped with
// the time gc keeps it.
func writeBdBootstrapRefusal(cityPath string, refusal bdBootstrapRefusal) error {
	refusal.RefusedAt = time.Now().UTC()
	data, err := json.MarshalIndent(refusal, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding the bootstrap refusal of scope %s: %w", refusal.Scope, err)
	}
	path := bdBootstrapRefusalPath(cityPath, refusal.Scope)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("keeping the bootstrap refusal of scope %s: %w", refusal.Scope, err)
	}
	if err := fsys.WriteFileAtomic(fsys.OSFS{}, path, append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("keeping the bootstrap refusal of scope %s at %s: %w", refusal.Scope, path, err)
	}
	return nil
}

// readBdBootstrapRefusal returns the refusal kept for scopeRoot, nil when
// there is none.
func readBdBootstrapRefusal(cityPath, scopeRoot string) (*bdBootstrapRefusal, error) {
	path := bdBootstrapRefusalPath(cityPath, scopeRoot)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading the bootstrap refusal kept at %s: %w", path, err)
	}
	var refusal bdBootstrapRefusal
	if err := json.Unmarshal(data, &refusal); err != nil {
		return nil, fmt.Errorf("decoding the bootstrap refusal kept at %s: %w", path, err)
	}
	if strings.TrimSpace(refusal.Database) == "" {
		return nil, fmt.Errorf("decoding the bootstrap refusal kept at %s: it names no database", path)
	}
	return &refusal, nil
}

// keptBdBootstrapRefusal returns the refusal kept for scopeRoot when it names
// database, which Dolt reads with '-' as '_' and in any letter case. A refusal
// of another database the scope named before does not hold this one.
func keptBdBootstrapRefusal(cityPath, scopeRoot, database string) (*bdBootstrapRefusal, error) {
	refusal, err := readBdBootstrapRefusal(cityPath, scopeRoot)
	if err != nil || refusal == nil {
		return nil, err
	}
	if !strings.EqualFold(strings.ReplaceAll(refusal.Database, "-", "_"), strings.ReplaceAll(database, "-", "_")) {
		return nil, nil
	}
	return refusal, nil
}

// clearBdBootstrapRefusal removes the refusal kept for scopeRoot, if any.
func clearBdBootstrapRefusal(cityPath, scopeRoot string) error {
	path := bdBootstrapRefusalPath(cityPath, scopeRoot)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("removing the bootstrap refusal kept for scope %s: %w", scopeRoot, err)
	}
	return nil
}

// bdBootstrapRefusalWithholds returns why scopeRoot is withheld, nil when gc
// keeps no refusal for it. A withheld scope gets no store and no route. A
// refusal that cannot be read withholds the scope too: an unverified
// bootstrap is never served as if verified.
func bdBootstrapRefusalWithholds(cityPath, scopeRoot string) error {
	refusal, err := readBdBootstrapRefusal(cityPath, scopeRoot)
	if err != nil {
		return fmt.Errorf("withholding scope %s: %w", scopeRoot, err)
	}
	if refusal == nil {
		return nil
	}
	return fmt.Errorf("withholding scope %s until its %s bootstrap is settled: %s", scopeRoot, refusal.kind(), refusal.Refusal)
}

// bdBootstrapRefusalHoldsRig returns why rig rigName, as cfg declares it, stays
// suspended: gc keeps a refusal of its scope's bootstrap, so resuming the rig
// would dispatch agents to the database gc withholds
// (bdBootstrapRefusalWithholds). It is nil when nothing holds the rig, and for
// a rig cfg does not declare, which the resume reports itself. Both ways gc
// rig resume reaches a rig check it: the controller's API, which a running
// city and the dashboard use (controllerState.ResumeRig), and the direct
// mutation when no API answers (doRigResume).
func bdBootstrapRefusalHoldsRig(cityPath string, cfg *config.City, rigName string) error {
	for i := range cfg.Rigs {
		r := &cfg.Rigs[i]
		if r.Name != rigName || strings.TrimSpace(r.Path) == "" {
			continue
		}
		if withheld := bdBootstrapRefusalWithholds(cityPath, resolveStoreScopeRoot(cityPath, r.Path)); withheld != nil {
			return fmt.Errorf("rig %q stays suspended until a start or reload adopts its store: %w", rigName, withheld)
		}
	}
	return nil
}
