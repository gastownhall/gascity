package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doctor"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/fsys"
)

// Migration detection for bd 1.4 (gc v1.5.2 owner decision D5).
//
// beads 1.4 moved the store schema from v66 to v74, and bd 1.4 refuses every
// read and write on a store still at the bd 1.3 schema until the operator runs
// `bd migrate schema` in it. The migration is one-way: afterwards bd 1.3.x,
// the beads v1.3.2 library this gc links, and older Gas City releases cannot
// use the store. So gc never migrates, and never sets bd's migration consent
// variables. It detects the pending migration, refuses to start a city that
// bd would refuse anyway, and prints the operator's steps, scope by scope.
//
// bd 1.4 has no store-free command that reports a store's schema, so gc reads
// it from the refusal of one cheap read verb run in each scope with gc's
// normal bd environment. This file is the one home of that classification and
// of the operator text: gc start, gc doctor and the supervisor all use it.

// schemaState is one scope's schema verdict.
type schemaState string

const (
	// schemaCurrent: the read succeeded, so bd can use the store.
	schemaCurrent schemaState = "current"
	// schemaPending: bd refuses the store until `bd migrate schema` runs.
	schemaPending schemaState = "pending"
	// schemaAhead: the store was migrated by a newer bd than the city's.
	schemaAhead schemaState = "ahead"
	// schemaUnknown: the read failed for some other reason.
	schemaUnknown schemaState = "unknown"
	// schemaNotChecked: the probe did not read the scope: a store the caller
	// must not start (doctor, a dry run), or a proxied store under bd 1.3.x
	// (bd13ProxiedNotCheckedMessage).
	schemaNotChecked schemaState = "not_checked"
)

// bd13ProxiedNotCheckedMessage is why the probe does not read a proxied scope
// under bd 1.3.x. bd 1.3.x opens a proxied store without checking its schema
// (beads v1.3.0-v1.3.4 run the forward-drift check only on the direct and
// embedded paths, and for a team server), so it reads and writes a proxied
// store that bd 1.4 migrated, and a read that succeeds proves nothing.
const bd13ProxiedNotCheckedMessage = "not checked: bd 1.3.x opens a proxied store without checking its schema"

// migrateRemedy is how a pending scope is migrated.
type migrateRemedy string

const (
	// remedyPlain: `bd migrate schema` in the scope.
	remedyPlain migrateRemedy = "plain"
	// remedyForceOneClone: the database syncs with a Dolt remote, so the bare
	// verb refuses; `bd migrate schema --force`, on ONE clone of the remote.
	remedyForceOneClone migrateRemedy = "force_one_clone"
	// remedyGatewayAdmin: a gateway server owns the schema; only its
	// administrator can migrate it.
	remedyGatewayAdmin migrateRemedy = "gateway_admin"
)

// The operator commands, as single strings: gc prints them and never runs
// them.
const (
	bdMigrateSchemaCommand      = "bd migrate schema"
	bdMigrateSchemaForceCommand = "bd migrate schema --force"
)

// storeAheadRemedy is the operator's fix for a store migrated to the bd 1.4
// schema while the city's bd is a 1.3.x release (owner scenario D4). The
// release notes and the bridge gate quote it.
const storeAheadRemedy = "store needs bd >= 1.4; install bd 1.4.x (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores"

// migrationPendingRetryInterval is how often the supervisor re-checks a city
// refused for a pending migration (owner decision Q2). It is short because the
// fix is an operator action outside the city that gc cannot observe.
const migrationPendingRetryInterval = 60 * time.Second

// bdSchemaRefusal is one classified bd schema refusal.
type bdSchemaRefusal struct {
	State         schemaState
	DBVersion     int
	BinaryVersion int
	Remedy        migrateRemedy
}

// bdSchemaMismatchRE matches bd's schema refusals in both directions:
//
//	bd 1.4, store behind: "schema version mismatch: database is at v66, binary expects v74; ..."
//	bd 1.3, store ahead:  "schema version mismatch: database is at v74, binary knows up to v66 (...)"
//
// (beads v1.4.0-rc.4 internal/storage/schema/schema.go SchemaBehindError,
// v1.3.4 SchemaSkewError.)
var bdSchemaMismatchRE = regexp.MustCompile(`schema version mismatch: database is at v(\d+), binary (expects|knows up to) v(\d+)`)

// bdMigrateConsentRE matches bd 1.4's migration-consent refusal, which an
// embedded store answers a read with (beads v1.4.0-rc.4
// internal/storage/schema/migrate_consent.go): the --json error and the
// human message.
var bdMigrateConsentRE = regexp.MustCompile(`(?:database schema is at v(\d+); this bd requires v(\d+)|This database is at schema v(\d+); this bd release uses schema v(\d+))`)

// classifyBDSchemaRefusal classifies bd output (stderr, an error that carries
// it, or a JSON error body) as a schema refusal. ok is false for anything
// else.
func classifyBDSchemaRefusal(text string) (bdSchemaRefusal, bool) {
	m := bdSchemaMismatchRE.FindStringSubmatch(text)
	if m == nil {
		c := bdMigrateConsentRE.FindStringSubmatch(text)
		if c == nil {
			return bdSchemaRefusal{}, false
		}
		dbS, binS := c[1], c[2]
		if dbS == "" {
			dbS, binS = c[3], c[4]
		}
		dbV, err1 := strconv.Atoi(dbS)
		binV, err2 := strconv.Atoi(binS)
		if err1 != nil || err2 != nil || dbV >= binV {
			return bdSchemaRefusal{}, false
		}
		return bdSchemaRefusal{State: schemaPending, DBVersion: dbV, BinaryVersion: binV, Remedy: remedyPlain}, true
	}
	dbV, err1 := strconv.Atoi(m[1])
	binV, err2 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil {
		return bdSchemaRefusal{}, false
	}
	r := bdSchemaRefusal{DBVersion: dbV, BinaryVersion: binV}
	if m[2] == "knows up to" || dbV > binV {
		r.State = schemaAhead
		return r, true
	}
	r.State = schemaPending
	switch {
	case strings.Contains(text, "gateway server owns this database's schema"):
		r.Remedy = remedyGatewayAdmin
	case strings.Contains(text, "syncs with a Dolt remote"):
		r.Remedy = remedyForceOneClone
	default:
		r.Remedy = remedyPlain
	}
	return r, true
}

// isMigrationPendingRefusal reports whether text is a pending-migration
// refusal the operator can fix with `bd migrate schema` (with or without
// --force). A gateway-owned schema and a store ahead of bd are not: neither
// is fixed by migrating locally.
func isMigrationPendingRefusal(text string) bool {
	r, ok := classifyBDSchemaRefusal(text)
	return ok && r.State == schemaPending && r.Remedy != remedyGatewayAdmin
}

// isStoreAheadOfBD13Refusal reports whether text is a bd 1.3.x refusing a
// store already migrated past the bd 1.3 schema (the schema this gc's beads
// library links), i.e. by bd 1.4 (owner scenario D4). Installing bd 1.4 fixes
// it. Any other "knows up to" refusal (an older skew, or a store past bd
// 1.4's schema) is not this case.
func isStoreAheadOfBD13Refusal(text string) bool {
	r, ok := classifyBDSchemaRefusal(text)
	if !ok || r.State != schemaAhead {
		return false
	}
	bd13Main, _ := beads.PinnedSchemaCursors()
	return r.BinaryVersion <= bd13Main && r.DBVersion > bd13Main
}

// scopeSchemaState is one scope's probe result.
type scopeSchemaState struct {
	// Kind is "city" or "rig"; Name is the rig name (empty for the city).
	Kind   string
	Name   string
	Root   string
	State  schemaState
	DBMain int
	// BinaryMain is the schema the city's bd expects (or knows up to).
	BinaryMain int
	Remedy     migrateRemedy
	// ViaGC is a scope on gc's managed Dolt sql-server (direct transport): a
	// plain bd cannot reach it while the city is stopped, so the operator
	// migrates it through `gc bd`, which starts that server.
	ViaGC bool
	// Backup is where step 2 of the guidance copies the scope's database
	// from.
	Backup scopeBackup
	// BDBinary is the bd the probe judged and ran in the scope (cityBDBinary):
	// the city's absolute pin, or "bd" from PATH.
	BDBinary string
	// CityPath is the city the scope belongs to.
	CityPath string
	// Detail is the unclassified failure, or why the probe was skipped.
	Detail string
}

// Label names the scope in reports: "city" or the rig's name.
func (s scopeSchemaState) Label() string {
	if s.Kind == "rig" {
		return s.Name
	}
	return "city"
}

// needsOperator reports whether the scope blocks a start.
func (s scopeSchemaState) needsOperator() bool {
	return s.State == schemaPending || s.State == schemaAhead
}

// bdCommand is how the operator's shell runs the bd the probe judged: a
// city's pinned bd by its path, since `cd` does not apply [workspace.env],
// else bd from PATH.
func (s scopeSchemaState) bdCommand() string {
	return operatorBDBinary(s.BDBinary)
}

// scopedBDCommand is bdCommand with BEADS_DIR naming the scope's .beads in
// front. bd ranks BEADS_DIR above the working directory, and gc exports one
// into every rig session, so without it a command run from an agent shell
// could act on that shell's store instead of the one listed.
func (s scopeSchemaState) scopedBDCommand() string {
	return "BEADS_DIR=" + shellQuoteIfNeeded(filepath.Join(s.Root, ".beads")) + " " + s.bdCommand()
}

// operatorBDBinary is how the operator's shell runs binary, the city's bd
// (cityBDBinary): a pinned bd by its path, shell quoted, else bd from PATH.
func operatorBDBinary(binary string) string {
	if filepath.IsAbs(binary) {
		return shellQuoteIfNeeded(binary)
	}
	return "bd"
}

// schemaProbeScope is one scope the probe visits.
type schemaProbeScope struct {
	Kind, Name, Root string
	ViaGC            bool
	Backup           scopeBackup
	// Proxied is a scope on bd's proxied-server path (bd starts the store's
	// server itself).
	Proxied bool
}

// scopeBackupSource is where step 2 of the guidance copies a scope's database
// from before the one-way migration.
type scopeBackupSource int

const (
	// backupDataDir copies the scope's Dolt data dir (scopeDoltDataDir): a
	// proxied store, or a store on gc's managed Dolt server.
	backupDataDir scopeBackupSource = iota
	// backupBdServer copies the scope's Dolt data dir once the Dolt
	// sql-server bd runs for the store (`--beads-transport direct`) is
	// stopped: `gc stop` can leave that server running.
	backupBdServer
	// backupCityDataDir copies the city's Dolt data dir: gc's legacy managed
	// Dolt server keeps a rig's database there, not in the rig's .beads/dolt.
	backupCityDataDir
	// backupEmbedded copies the scope's embedded Dolt databases
	// (.beads/embeddeddolt).
	backupEmbedded
	// backupOnServer: the database lives on an external Dolt server, so gc
	// cannot copy it.
	backupOnServer
)

// scopeBackup is how step 2 of the guidance backs up one scope's database.
type scopeBackup struct {
	Source scopeBackupSource
	// Found reports, for an embedded scope, whether the database its
	// metadata names is a Dolt repository under .beads/embeddeddolt.
	Found bool
}

// schemaScopeBackup reads where a scope's database lives from the scope's own
// files: an embedded store's .beads/embeddeddolt, an external server, the
// city's data dir for a rig on gc's legacy managed Dolt server, a server-mode
// scope whose Dolt server bd runs itself (bdServesScopeStore), else the
// scope's Dolt data dir. A variable so tests choose the topology.
var schemaScopeBackup = func(cityPath string, cfg *config.City, scope schemaProbeScope) scopeBackup {
	state, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scope.Root))
	if err == nil && ok && contract.IsDoltBackend(strings.TrimSpace(state.Backend)) && isEmbeddedDoltMode(state.DoltMode) {
		_, found := beads.BeadDatabaseDirForDoltMode(scope.Root, state.DoltMode, state.DoltDatabase)
		return scopeBackup{Source: backupEmbedded, Found: found}
	}
	if initScopeUsesExternalDolt(cityPath, scope.Root, cfg) {
		return scopeBackup{Source: backupOnServer}
	}
	if bdOwned, err := scopeIsBdOwnedDirectExternal(cityPath, scope.Root); err == nil && bdOwned {
		return scopeBackup{Source: backupOnServer}
	}
	if scope.Kind == "rig" && scopeStoreLivesInTheCitysManagedDolt(cityPath, scope.Root) {
		return scopeBackup{Source: backupCityDataDir}
	}
	if scope.ViaGC && bdServesScopeStore(scope.Root) {
		return scopeBackup{Source: backupBdServer}
	}
	return scopeBackup{Source: backupDataDir}
}

// bdServesScopeStore reports whether bd runs a Dolt sql-server of its own for
// the scope's store: bd's server mode keeps that server's config in
// .beads/dolt-server-config.yaml.
func bdServesScopeStore(scopeRoot string) bool {
	_, err := os.Stat(filepath.Join(scopeRoot, ".beads", "dolt-server-config.yaml"))
	return err == nil
}

// isEmbeddedDoltMode reports whether a metadata dolt_mode keeps the store's
// database under .beads/embeddeddolt.
func isEmbeddedDoltMode(mode string) bool {
	mode = strings.TrimSpace(mode)
	return strings.EqualFold(mode, "embedded") || strings.EqualFold(mode, "local")
}

// newSchemaProbeScope builds one probe scope with its topology.
func newSchemaProbeScope(cityPath string, cfg *config.City, kind, name, root string) schemaProbeScope {
	sc := schemaProbeScope{Kind: kind, Name: name, Root: root, ViaGC: schemaScopeOnGCManagedServer(cityPath, cfg, root), Proxied: schemaScopeProxied(cityPath, root)}
	sc.Backup = schemaScopeBackup(cityPath, cfg, sc)
	return sc
}

// schemaScopeProxied reports whether scopeRoot is on bd's proxied-server
// path. A variable so tests choose the topology.
var schemaScopeProxied = scopeUsesProxiedDoltMode

// schemaMigrationScopeEligible reports whether scopeRoot holds a bd store gc
// uses. A variable so tests can build scopes without a provider fixture.
var schemaMigrationScopeEligible = func(cityPath, scopeRoot string) bool {
	return scopeUsesManagedBdStoreContract(cityPath, scopeRoot) && scopeUsesBdStoreContract(scopeRoot)
}

// schemaScopeOnGCManagedServer reports whether scopeRoot's store lives on
// gc's managed Dolt sql-server (dolt_mode "server", neither bd-owned nor an
// external endpoint). gc writes dolt.auto-start: false into such a scope, so a
// plain bd run with the city stopped cannot reach it. A variable so tests
// choose the topology.
var schemaScopeOnGCManagedServer = func(cityPath string, cfg *config.City, scopeRoot string) bool {
	state, ok, err := contract.LoadMetadataState(fsys.OSFS{}, scopeMetadataJSONPath(scopeRoot))
	if err != nil || !ok || strings.TrimSpace(state.DoltMode) != "server" {
		return false
	}
	if bdOwned, err := scopeIsBdOwnedDirectExternal(cityPath, scopeRoot); err != nil || bdOwned {
		return false
	}
	return !initScopeUsesExternalDolt(cityPath, scopeRoot, cfg)
}

// schemaMigrationScopes lists the city scope and every rig scope with a bd
// store, suspended rigs included: a suspended rig's store needs the same
// migration before it is resumed.
func schemaMigrationScopes(cityPath string, cfg *config.City) []schemaProbeScope {
	var scopes []schemaProbeScope
	if schemaMigrationScopeEligible(cityPath, cityPath) {
		scopes = append(scopes, newSchemaProbeScope(cityPath, cfg, "city", "", cityPath))
	}
	if cfg == nil {
		return scopes
	}
	resolveRigPaths(cityPath, cfg.Rigs)
	for _, rig := range cfg.Rigs {
		root := strings.TrimSpace(rig.Path)
		if root == "" || samePath(root, cityPath) {
			continue
		}
		if schemaMigrationScopeEligible(cityPath, root) {
			scopes = append(scopes, newSchemaProbeScope(cityPath, cfg, "rig", rig.Name, root))
		}
	}
	return scopes
}

// schemaProbeBDBinary names the bd the city's stores run (cityBDBinary): the
// probe judges it, and every scope's runner runs it (rig runners inherit the
// city's pin). A variable so tests pin it.
var schemaProbeBDBinary = cityBDBinary

// schemaProbeBDVersion classifies that bd. A variable so tests pin it.
var schemaProbeBDVersion = cachedBDVersion

// schemaProbeRunner is gc's normal bd runner for one scope (the same env a
// BdStore on that scope uses), or with noRecovery the same runner minus gc's
// managed-Dolt recovery (schemaProbeRunnerWithoutRecovery). A variable so
// tests census and fake bd.
var schemaProbeRunner = func(cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) beads.CommandRunner {
	if noRecovery {
		return schemaProbeRunnerWithoutRecovery(cityPath, cfg, scope)
	}
	if scope.Kind == "rig" {
		return bdCommandRunnerForRig(cityPath, cfg, scope.Root)
	}
	return bdCommandRunnerForCity(cityPath)
}

// schemaProbeRunnerWithoutRecovery is the scope's bd runner minus gc's
// managed-Dolt recovery: its environment reads the published connection state
// only (bdRuntimeEnv*NoRecovery, which never health-checks or starts the
// managed server), and a transport error is returned as it is, never answered
// with recoverManagedBDCommand and a retry. An externally bound city keeps its
// own runner, which never recovers a managed backend.
func schemaProbeRunnerWithoutRecovery(cityPath string, cfg *config.City, scope schemaProbeScope) beads.CommandRunner {
	if scope.Kind == "rig" {
		return bdCommandRunnerOnce(cityPath, func(string) (map[string]string, error) {
			return bdRuntimeEnvForRigWithErrorNoRecovery(cityPath, cfg, scope.Root)
		})
	}
	completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
	if err != nil {
		return func(string, string, ...string) ([]byte, error) { return nil, err }
	}
	if completeBinding {
		return bdContextCommandRunnerForCity(cityPath)
	}
	return bdCommandRunnerOnce(cityPath, func(dir string) (map[string]string, error) {
		env, err := bdRuntimeEnvWithErrorNoRecovery(cityPath)
		if err != nil {
			return nil, err
		}
		if env == nil {
			env = map[string]string{}
		}
		env["BEADS_DIR"] = filepath.Join(dir, ".beads")
		return env, nil
	})
}

// bdCommandRunnerOnce runs bd in envFn's environment as the managed-retry
// runner's first attempt does (bdCommandRunnerWithManagedRetryErr), and stops
// there: no recovery, no retry.
func bdCommandRunnerOnce(cityPath string, envFn func(dir string) (map[string]string, error)) beads.CommandRunner {
	return func(dir, name string, args ...string) ([]byte, error) {
		env, err := envFn(dir)
		if err != nil {
			return nil, err
		}
		if env == nil {
			env = map[string]string{}
		}
		pinBdGCEnvironmentBestEffort(env)
		ensureProjectedDoltEnvExplicit(env)
		runner, err := beadsCommandRunnerForHostedCity(cityPath, env)
		if err != nil {
			return nil, err
		}
		return runner(dir, name, args...)
	}
}

// schemaProbeRead runs the probe's read verb in one scope and returns bd's
// output and error (which carries stderr). It is a read: `bd count --json`,
// the cheapest verb bd 1.3.x and 1.4 both serve (one COUNT, no rows loaded);
// it never migrates.
func schemaProbeRead(cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error) {
	return schemaProbeRunner(cityPath, cfg, scope, noRecovery)(scope.Root, "bd", "count", "--json")
}

// schemaProbeOptions tunes one probe run.
type schemaProbeOptions struct {
	// skip, when set, reports scopes that must not be read (stopped stores)
	// and why.
	skip func(scope schemaProbeScope) (string, bool)
	// noRecovery reads every scope without gc's managed-Dolt recovery
	// (schemaProbeRunnerWithoutRecovery).
	noRecovery bool
}

// skipReason reports why the probe does not read scope, if it does not: a
// proxied scope under bd 1.3.x (aheadOnly), whose open never checks the
// schema, or a scope skip keeps closed.
func (o schemaProbeOptions) skipReason(aheadOnly bool, scope schemaProbeScope) (string, bool) {
	if aheadOnly && scope.Proxied {
		return bd13ProxiedNotCheckedMessage, true
	}
	if o.skip == nil {
		return "", false
	}
	return o.skip(scope)
}

// neverStartSchemaProbeOptions is the probe that starts no store: gc doctor's,
// and the migration check of gc start --dry-run, which previews without the
// controller lock. On the proxied path any bd read of a stopped store starts
// its proxy and Dolt child, so a stopped proxied store is not read; nor is a
// scope on gc's managed Dolt server while the city is stopped, since only a
// start could reach it. Every scope that is read goes through the runner
// without managed-Dolt recovery. gate answers which stores are stopped. Only
// the probe holds back: the rest of a dry run can still start the stores
// (startSchemaProbe).
func neverStartSchemaProbeOptions(gate *doctorStoreGate) schemaProbeOptions {
	return schemaProbeOptions{
		skip: func(scope schemaProbeScope) (string, bool) {
			if gate == nil {
				return "", false
			}
			if gate.Stopped(scope.Root) {
				return doctor.StoreNotRunningMessage, true
			}
			if scope.ViaGC && !gate.expectRunning {
				return doctor.StoreNotRunningMessage + " (gc-managed Dolt server; the city is stopped)", true
			}
			return "", false
		},
		noRecovery: true,
	}
}

// schemaProbeResult is one probe run over a city.
type schemaProbeResult struct {
	// BDVersion is the city's bd ("" when unread).
	BDVersion string
	// Probed is false when no probe applies (the city's bd is not a 1.3.x or
	// 1.4.x release).
	Probed bool
	// AheadOnly is a bd 1.3.x probe: only a store ahead of bd blocks.
	AheadOnly bool
	Scopes    []scopeSchemaState
}

// blocking returns the scopes that need the operator before a start.
func (r schemaProbeResult) blocking() []scopeSchemaState {
	var out []scopeSchemaState
	for _, s := range r.Scopes {
		if s.needsOperator() {
			out = append(out, s)
		}
	}
	return out
}

// probeCitySchemaStates probes every bd scope of the city with one read per
// scope, when the city's bd (cityBDBinary: its workspace pin, else bd on
// PATH) is a 1.4.x or 1.3.x release (WI-1 refuses any other).
//
// Under bd 1.3.x the probe looks only for a store already migrated to the bd
// 1.4 schema (owner scenario D4). bd 1.3.x refuses to open such a store on the
// direct-server and embedded paths, with its "knows up to" skew error, so a
// start would fail on bd's refusal anyway. On the proxied path (the gc init
// default) it opens the store without checking its schema, so a read that
// succeeds proves nothing there: a proxied scope is not read, and is reported
// as not checked (bd13ProxiedNotCheckedMessage). No cheaper signal exists: gc
// keeps no record of a scope's schema, and WI-2's SQL cursor reader reaches
// only a running gc-managed Dolt server, never a proxied store (bd owns that
// port) nor a stopped one. The read is one COUNT per scope, run in parallel,
// and only by gc start (whose next step opens every one of these stores
// anyway, and which reads a stopped store only while it holds the controller
// lock) and gc doctor (which skips a stopped store); the controller and the
// supervisor never run it.
func probeCitySchemaStates(cityPath string, cfg *config.City, opts schemaProbeOptions) schemaProbeResult {
	binary := schemaProbeBDBinary(cityPath)
	v, err := schemaProbeBDVersion(binary)
	if err != nil || !v.Parsed || (v.Series != "1.4" && v.Series != "1.3") {
		return schemaProbeResult{BDVersion: v.Version}
	}
	res := schemaProbeResult{BDVersion: v.Version, Probed: true, AheadOnly: v.Series == "1.3"}
	scopes := schemaMigrationScopes(cityPath, cfg)
	res.Scopes = make([]scopeSchemaState, len(scopes))
	forEachBounded(len(scopes), blockedRepairParallelism, func(i int) {
		scope := scopes[i]
		st := scopeSchemaState{Kind: scope.Kind, Name: scope.Name, Root: scope.Root, ViaGC: scope.ViaGC, Backup: scope.Backup, BDBinary: binary, CityPath: cityPath}
		if why, skip := opts.skipReason(res.AheadOnly, scope); skip {
			st.State = schemaNotChecked
			st.Detail = why
			res.Scopes[i] = st
			return
		}
		out, readErr := schemaProbeRead(cityPath, cfg, scope, opts.noRecovery)
		if readErr == nil {
			st.State = schemaCurrent
			res.Scopes[i] = st
			return
		}
		text := readErr.Error() + "\n" + string(out)
		if r, ok := classifyBDSchemaRefusal(text); ok && (r.State == schemaAhead || !res.AheadOnly) {
			st.State = r.State
			st.DBMain = r.DBVersion
			st.BinaryMain = r.BinaryVersion
			st.Remedy = r.Remedy
		} else {
			st.State = schemaUnknown
			st.Detail = schemaProbeDetail(readErr.Error())
		}
		res.Scopes[i] = st
	})
	return res
}

func schemaProbeDetail(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	const maxLen = 300
	if len(s) > maxLen {
		s = s[:maxLen] + "..."
	}
	return s
}

// migrationCommandFor is the exact operator command for a pending scope
// (verified against beads v1.4.0-rc.4 cmd/bd/migrate.go):
//
//   - proxied (the gc init default, and a split city's work stores) and
//     embedded: `bd migrate schema` in the scope's own directory, run with the
//     bd the probe judged (a city's pinned bd by its path: `cd` does not apply
//     [workspace.env]) and BEADS_DIR naming the scope's .beads
//     (scopedBDCommand). In proxied mode the provider open performs the
//     migration under that verb's consent; bare `bd migrate` is refused there
//     ("migrate is not supported in proxied-server mode"), and the version
//     marker is written by the open, so no second command is needed.
//   - direct (gc's managed Dolt sql-server): `gc bd --city <city> migrate
//     schema` from the city directory, `gc bd --city <city> --rig <name>
//     migrate schema` for a rig. gc writes dolt.auto-start: false into these
//     scopes, so a plain bd cannot reach the stopped server; `gc bd` starts
//     it, routes bd to the scope and runs the city's bd, pin included.
//   - a database that syncs with a Dolt remote: the same, with --force, on
//     ONE clone of that remote only (the remote-migrate gate).
//
// Each command names its whole store, because a session's environment
// outranks the working directory and `cd` clears none of it: bd takes its
// store from BEADS_DIR, and gc bd takes its city from GC_CITY or GC_CITY_PATH
// and its rig from GC_RIG. gc exports all of these into its sessions, so a
// command that left its store to the working directory would migrate the
// shell's store one-way and leave the listed one unmigrated.
func migrationCommandFor(s scopeSchemaState) string {
	if s.Remedy == remedyGatewayAdmin {
		return "ask the gateway server's administrator to upgrade the database"
	}
	verb := bdMigrateSchemaCommand
	if s.Remedy == remedyForceOneClone {
		verb = bdMigrateSchemaForceCommand
	}
	if !s.ViaGC {
		return "cd " + shellQuoteIfNeeded(s.Root) + " && " + s.scopedBDCommand() + " " + bdSubcommand(verb)
	}
	city := s.CityPath
	if city == "" {
		city = s.Root
	}
	// --city (and --rig) name the store: gc bd ranks GC_CITY, GC_CITY_PATH,
	// GC_DIR and GC_RIG, which gc exports into every session, above the
	// working directory, and an explicit --city turns that inference off.
	gcBD := "gc bd"
	gcBD += " --city " + shellQuoteIfNeeded(city)
	if s.Kind == "rig" {
		gcBD += " --rig " + shellQuoteIfNeeded(s.Name)
	}
	return "cd " + shellQuoteIfNeeded(city) + " && " + gcBD + " " + bdSubcommand(verb)
}

// bdSubcommand drops the leading "bd " of an operator command, for a form
// that supplies the executable: `gc bd`, or a city's pinned bd. The result is
// printed, never run.
func bdSubcommand(command string) string {
	return strings.TrimPrefix(command, "bd ")
}

// shellQuoteIfNeeded single-quotes a path that a shell would split or expand.
func shellQuoteIfNeeded(p string) string {
	if p != "" && !strings.ContainsAny(p, " \t\n'\"\\$`*?[]{}()<>|&;!#~") {
		return p
	}
	return "'" + strings.ReplaceAll(p, "'", `'\''`) + "'"
}

// scopeRow is the scope's identity column in the guidance table.
func scopeRow(s scopeSchemaState) string {
	if s.Kind == "rig" {
		return "rig " + s.Name + "  " + s.Root
	}
	return "city  " + s.Root
}

// renderMigrationGuidance writes the operator text for the scopes that need
// the operator. It is the single source for gc start and gc doctor; the
// supervisor log points at it. It writes nothing when no scope needs the
// operator.
func renderMigrationGuidance(w io.Writer, cityPath, bdVersion string, scopes []scopeSchemaState) {
	_, _ = io.WriteString(w, migrationGuidanceText(cityPath, bdVersion, scopes))
}

// migrationGuidanceText renders the guidance into a string.
func migrationGuidanceText(cityPath, bdVersion string, scopes []scopeSchemaState) string {
	var pending, ahead []scopeSchemaState
	for _, s := range scopes {
		switch s.State {
		case schemaPending:
			pending = append(pending, s)
		case schemaAhead:
			ahead = append(ahead, s)
		}
	}
	var b strings.Builder
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, format, args...) //nolint:errcheck // a strings.Builder write cannot fail
		b.WriteByte('\n')
	}
	city := shellQuoteIfNeeded(cityPath)
	if len(pending) > 0 {
		// Every scope of one probe ran the same bd: the city's.
		judged := pending[0]
		line("gc: %s is installed, and these beads stores still use the bd 1.3 schema.", bdVersionLabel(bdVersion, judged.BDBinary))
		line("bd 1.4 refuses every read and write on them until each one is migrated:")
		line("")
		for _, s := range pending {
			line("  %s   schema v%d -> v%d   %s", scopeRow(s), s.DBMain, s.BinaryMain, migrationCommandFor(s))
			switch {
			case s.ViaGC && s.Backup.Source == backupBdServer && s.Remedy != remedyGatewayAdmin:
				line("      (bd runs this store's Dolt server; the `gc bd` command shown migrates it)")
			case s.ViaGC && s.Remedy != remedyGatewayAdmin:
				line("      (gc-managed Dolt server: `gc bd` starts it for the migration; a plain bd cannot reach it)")
			}
			switch s.Remedy {
			case remedyForceOneClone:
				line("      (this database syncs with a Dolt remote: run it on ONE clone of that remote only)")
			case remedyGatewayAdmin:
				line("      (a gateway server owns this database's schema; bd never migrates it)")
			}
		}
		line("")
		line("The migration is ONE-WAY: afterwards bd 1.3.x, and Gas City releases before 1.5.2,")
		line("cannot use these stores. Gas City 1.5.2 supports migrated stores (it uses the bd")
		line("CLI for them).")
		line("")
		writeStopStep(line, city, pending, "copying")
		writeBackupStep(line, pending)
		line("  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or")
		line("     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.")
		line("  4. gc start %s", city)
		line("")
		writeWayBackToBD13(line, city, pending)
	}
	if len(ahead) > 0 {
		if len(pending) > 0 {
			line("")
		}
		line("gc: these beads stores were migrated to a newer schema than %s knows,", bdVersionLabel(bdVersion, ahead[0].BDBinary))
		line("and bd %s refuses every read and write on them:", bdVersion)
		line("")
		for _, s := range ahead {
			line("  %s   schema v%d, bd %s knows up to v%d", scopeRow(s), s.DBMain, bdVersion, s.BinaryMain)
		}
		line("")
		line("%s.", storeAheadRemedy)
		line("The migration is one-way, so bd 1.3.x cannot use these stores again.")
	}
	return b.String()
}

// guidanceLine writes one formatted line of the operator text.
type guidanceLine func(format string, args ...any)

// bdVersionLabel names the bd the guidance is about, with the path of a
// city's pinned bd.
func bdVersionLabel(version, binary string) string {
	if filepath.IsAbs(binary) {
		return fmt.Sprintf("bd %s (the city's pinned %s)", version, binary)
	}
	return "bd " + version
}

// writeStopStep writes step 1 of a procedure: stop the city, then each Dolt
// sql-server bd runs for a listed store, which `gc stop` can leave running,
// before the procedure goes on to next ("copying" or "restoring" the stores).
func writeStopStep(line guidanceLine, city string, pending []scopeSchemaState, next string) {
	line("  1. gc stop %s", city)
	var bdServed []scopeSchemaState
	for _, s := range pending {
		if s.Backup.Source == backupBdServer {
			bdServed = append(bdServed, s)
		}
	}
	if len(bdServed) == 0 {
		return
	}
	line("     `gc stop` can leave running the Dolt server bd runs for each of these stores; stop it")
	line("     (\"dolt server is not running\" from bd means it is already stopped):")
	for _, s := range bdServed {
		line("       cd %s && %s dolt stop", shellQuoteIfNeeded(s.Root), s.scopedBDCommand())
	}
	line("     Make sure no dolt sql-server is still running for these stores before %s.", next)
}

// writeBackupStep writes step 2: one cold copy of each directory that holds a
// listed store's database, and a note for a database gc cannot copy or find.
func writeBackupStep(line guidanceLine, pending []scopeSchemaState) {
	line("  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):")
	line(`       BACKUP="$HOME/gc-beads-backup-$(date +%%Y%%m%%d-%%H%%M%%S)" && mkdir -p "$BACKUP"`)
	copied := map[string]bool{}
	for _, s := range pending {
		dir, name, note := backupCopyFor(s)
		if dir != "" && !copied[dir] {
			copied[dir] = true
			line(`       cp -a %s "$BACKUP/%s"`, shellQuoteIfNeeded(dir), name)
		}
		if note != "" {
			line("       (%s)", note)
		}
	}
}

// backupCopyFor is what step 2 copies for one scope: the directory that holds
// its database and the copy's name under $BACKUP (dir is "" when gc cannot
// copy it), and a note for the operator ("" when none).
func backupCopyFor(s scopeSchemaState) (dir, name, note string) {
	if s.Remedy == remedyGatewayAdmin {
		return "", "", s.proseLabel() + "'s database is owned by a gateway server: back it up there; gc cannot copy it"
	}
	switch s.Backup.Source {
	case backupOnServer:
		return "", "", s.proseLabel() + "'s database is on an external Dolt server: back it up there; gc cannot copy it"
	case backupCityDataDir:
		return scopeDoltDataDir(s.CityPath), "city-dolt", s.proseLabel() + "'s database is inside the city copy: gc's managed Dolt server keeps it there"
	case backupEmbedded:
		dir = filepath.Join(s.Root, ".beads", "embeddeddolt")
		if !s.Backup.Found {
			note = "WARNING: gc finds no embedded Dolt database for " + s.proseLabel() + " under " + dir + ": find this store's database and copy it before you migrate"
		}
		return dir, backupLabel(s) + "-embeddeddolt", note
	default:
		return scopeDoltDataDir(s.Root), backupLabel(s) + "-dolt", ""
	}
}

// writeWayBackToBD13 writes the way back to bd 1.3.x as a procedure of its
// own. bd 1.4 opened every store the guidance lists (its refusal is how gc
// found the store pending), and bd 1.3.x may refuse a store bd 1.4 has opened,
// so only a backup from before bd 1.4 first ran takes a store back: the step-2
// copy is too late. The order is load-bearing. Step 1's stop comes first, with
// bd 1.4 still installed: until `gc stop`, a running city or the supervisor's
// re-check reopens the stores with bd 1.4, and a bd 1.3 cannot replace a proxy
// bd 1.4 started. bd 1.3.4 goes in before the restore, so no bd 1.4 opens a
// restored store. A city that pins bd moves its pin: every scope of one probe
// ran the city's bd (BDBinary).
func writeWayBackToBD13(line guidanceLine, city string, pending []scopeSchemaState) {
	install := "Install bd 1.3.4."
	if filepath.IsAbs(pending[0].BDBinary) {
		install = "Point the city's bd pin at bd 1.3.4."
	}
	line("To stay on bd 1.3.x instead: bd 1.4 has already opened every store listed (that")
	line("is how gc found it pending), and bd 1.3.x may refuse a store bd 1.4 has opened.")
	line("Staying on bd 1.3.x therefore means restoring each store from a backup taken")
	line("before bd 1.4 first ran (a copy taken now, as in step 2 above, is too late).")
	line("Keep this order, and stop while bd 1.4 is still installed: until `gc stop`, gc")
	line("reopens the stores with bd 1.4 (a running city, or the supervisor's re-check),")
	line("and a bd 1.3 cannot replace a proxy that bd 1.4 started (it times out after 15s).")
	line("")
	writeStopStep(line, city, pending, "restoring")
	line("  2. %s", install)
	line("  3. Restore every store listed from that backup.")
	line("  4. gc start %s", city)
}

// proseLabel names the scope in the guidance's prose: "city" or
// "rig <name>".
func (s scopeSchemaState) proseLabel() string {
	if s.Kind == "rig" {
		return "rig " + s.Name
	}
	return "city"
}

// backupLabel names a scope's copy in the backup directory.
func backupLabel(s scopeSchemaState) string {
	if s.Kind == "rig" {
		return "rig-" + strings.NewReplacer("/", "_", " ", "_").Replace(s.Name)
	}
	return "city"
}

// startSchemaProbe is gc start's probe. A dry run's probe reads as gc doctor
// does (neverStartSchemaProbeOptions), with the store gate asking whether the
// city's controller is up, so the probe itself starts no store. The dry run as
// a whole still can: after this check doStartStandalone runs the bead-store
// lifecycle, and the preview runs each pool's scale_check, as a real start
// does. A variable so tests stub the states.
var startSchemaProbe = func(cityPath string, dryRun bool) schemaProbeResult {
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		cfg = nil
	}
	opts := schemaProbeOptions{}
	if dryRun {
		opts = neverStartSchemaProbeOptions(newDoctorStoreGate(doctor.IsControllerRunning(cityPath)))
	}
	return probeCitySchemaStates(cityPath, cfg, opts)
}

// refuseSupervisorStartForPendingMigration is the migration gate of a default
// gc start, which hands the city to the supervisor and is not its controller.
// The probe's reads can start a stopped store (bd starts a proxied store's
// proxy to serve a read; gc's runner recovers its managed Dolt server), so the
// probe reads only while this start holds the controller lock, the lock gc
// stop holds while it retires the stores of a city whose controller it
// stopped. The lock is released when the probe returns, before the city is
// registered: the supervisor's city start takes it again.
//
// A start that cannot take the lock reads no store: the holder is a running
// controller, one still starting, another start's probe, or gc stop retiring
// the stores, and a read can restart a store that gc stop has just retired,
// however recently the store was seen running. The probe loses nothing there: registration refuses
// a start against a standalone controller or an unknown holder, and a city the
// supervisor runs already has its stores open. A lock file that cannot be
// opened is reported, and the start goes on unchecked.
//
// gc stop of a city whose controller is not running retires the stores
// without taking the lock (cmdStopBodyWithoutSuccess), so a start that runs
// at the same time can still restart a store that stop is retiring.
func refuseSupervisorStartForPendingMigration(cityPath string, stderr io.Writer) bool {
	lock, err := acquireControllerLock(cityPath)
	if err != nil {
		if !errors.Is(err, errControllerAlreadyRunning) {
			fmt.Fprintf(stderr, "gc start: warning: %v; the beads schema check was skipped\n", err) //nolint:errcheck // best-effort stderr
		}
		return false
	}
	defer lock.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
	return refuseStartForPendingMigration(cityPath, stderr, false)
}

// refuseStartForPendingMigration is gc start's migration gate. It prints the
// guidance and returns true when any scope needs the operator, so the caller
// returns 1 before the city is registered or started. A dry run's probe
// starts no store; the dry run names each store the probe did not read,
// prints the guidance and continues.
func refuseStartForPendingMigration(cityPath string, stderr io.Writer, dryRun bool) bool {
	res := startSchemaProbe(cityPath, dryRun)
	if dryRun {
		reportSchemaScopesNotChecked(stderr, res)
	}
	if len(res.blocking()) == 0 {
		return false
	}
	renderMigrationGuidance(stderr, cityPath, res.BDVersion, res.Scopes)
	if dryRun {
		fmt.Fprintln(stderr, "gc start: --dry-run: a real start refuses until every store listed is migrated") //nolint:errcheck // best-effort stderr
		return false
	}
	fmt.Fprintln(stderr)                                                                               //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, "gc start: refusing to start: bd would refuse the beads stores listed above") //nolint:errcheck // best-effort stderr
	return true
}

// reportSchemaScopesNotChecked names, one line each, the stores a dry run's
// probe did not read (neverStartSchemaProbeOptions), so a quiet preview is not
// taken for "no migration pending": on a stopped city that is every store.
// Each line also says that the rest of the dry run can start the store
// (startSchemaProbe), since the copy before a bd 1.4 migration must be cold.
func reportSchemaScopesNotChecked(w io.Writer, res schemaProbeResult) {
	for _, s := range res.Scopes {
		if s.State != schemaNotChecked {
			continue
		}
		fmt.Fprintf(w, "gc start: --dry-run: bd 1.4 migration check: %s (%s): %s; the rest of this dry run can still start it\n", //nolint:errcheck // best-effort stderr
			s.proseLabel(), s.Root, s.Detail)
	}
}

// beadsSchemaMigrationReport projects a probe into doctor's report.
func beadsSchemaMigrationReport(cityPath string, res schemaProbeResult) doctor.BeadsSchemaMigrationReport {
	rep := doctor.BeadsSchemaMigrationReport{BDVersion: res.BDVersion, Probed: res.Probed, AheadOnly: res.AheadOnly}
	for _, s := range res.Scopes {
		sc := doctor.BeadsSchemaScope{
			Label:         s.Label(),
			Root:          s.Root,
			State:         string(s.State),
			DBVersion:     s.DBMain,
			BinaryVersion: s.BinaryMain,
			Detail:        s.Detail,
		}
		if s.State == schemaPending {
			sc.Command = migrationCommandFor(s)
		}
		rep.Scopes = append(rep.Scopes, sc)
	}
	rep.Guidance = migrationGuidanceText(cityPath, res.BDVersion, res.Scopes)
	return rep
}

// newBeadsSchemaMigrationDoctorCheck returns the beads-schema-migration
// check. Doctor never starts a store (neverStartSchemaProbeOptions), so a
// scope whose proxied store is stopped, or on gc's managed Dolt server while
// the city is stopped, is reported as not checked. With an unloadable config
// only the city scope is probed.
func newBeadsSchemaMigrationDoctorCheck(cityPath string, cfg *config.City, cfgErr error, gate *doctorStoreGate) doctor.Check {
	if cfgErr != nil {
		cfg = nil
	}
	return doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) {
		res := probeCitySchemaStates(cityPath, cfg, neverStartSchemaProbeOptions(gate))
		return beadsSchemaMigrationReport(cityPath, res), nil
	})
}

// migrationPendingEventPayload projects a pending-migration init failure into
// the beads.schema.migration_pending payload. bdBinary is the city's bd
// (cityBDBinary), which the command names when it is a pin.
func migrationPendingEventPayload(msg, bdBinary string) events.BeadsSchemaMigrationPendingPayload {
	r, _ := classifyBDSchemaRefusal(msg)
	command := bdMigrateSchemaCommand
	if r.Remedy == remedyForceOneClone {
		command = bdMigrateSchemaForceCommand
	}
	return events.BeadsSchemaMigrationPendingPayload{
		DBSchema:     r.DBVersion,
		BinarySchema: r.BinaryVersion,
		Command:      operatorBDBinary(bdBinary) + " " + bdSubcommand(command),
	}
}

// recordMigrationPendingEvent records one beads.schema.migration_pending event
// in the city's event log. The supervisor calls it once per transition into
// the pending class, never per re-check. Best-effort: a log that cannot be
// opened is a warning.
func recordMigrationPendingEvent(cityPath, cityName, msg string, stderr io.Writer) {
	payload, err := json.Marshal(migrationPendingEventPayload(msg, cityBDBinary(cityPath)))
	if err != nil {
		return
	}
	rec, err := openCityEventsLog(cityPath, io.Discard)
	if err != nil {
		fmt.Fprintf(stderr, "gc supervisor: city '%s': warning: %s event not recorded: %v\n", cityName, events.BeadsSchemaMigrationPending, err) //nolint:errcheck // best-effort stderr
		return
	}
	defer rec.Close() //nolint:errcheck // best-effort close
	rec.Record(events.Event{
		Type:    events.BeadsSchemaMigrationPending,
		Actor:   "supervisor",
		Subject: cityName,
		Payload: payload,
	})
}
