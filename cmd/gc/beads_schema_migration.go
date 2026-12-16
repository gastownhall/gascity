package main

import (
	"context"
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
	// schemaUnverified: under bd 1.3.x, gc could not read a proxied store's
	// schema cursor. bd 1.3.x opens such a store even after a newer bd
	// migrated it, so the cursor is the only evidence, and without it the
	// store blocks a start like one ahead.
	schemaUnverified schemaState = "unverified"
	// schemaUnknown: the read failed for some other reason.
	schemaUnknown schemaState = "unknown"
	// schemaNotChecked: the probe did not read the scope: a store the caller
	// must not start (doctor, a dry run).
	schemaNotChecked schemaState = "not_checked"
)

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
// release notes and the bridge gate quote it. A city that pins its bd is told
// to pin a bd 1.4.x instead (storeAheadOfBD13Remedy), since installing one
// on PATH would not change the bd it runs.
const storeAheadRemedy = "store needs bd >= 1.4; install bd 1.4.x (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores"

// bdPinSources is where cityBDBinary finds a city's bd pin, for the operator
// text that asks to change it.
const bdPinSources = "set by workspace.env BD_BIN or PATH, or by BD_BIN in gc's environment"

// cityPinsBD reports whether binary, the bd the probe judged for a scope
// (scopeSchemaState.BDBinary), is the city's pin, an absolute path, rather
// than bd from PATH ("bd").
func cityPinsBD(binary string) bool {
	return filepath.IsAbs(binary)
}

// bdPinnedFix asks the operator of a city that pins its bd (binary) to pin
// release instead.
func bdPinnedFix(binary, release string) string {
	return fmt.Sprintf("this city runs its pinned bd %s (%s): pin %s instead", binary, bdPinSources, release)
}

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
	// OpenedByNewerBD is a store ahead of bd 1.3.x that bd 1.3.x could not
	// open at all, so neither schema version is known (see
	// noteStoreAheadOfBD13).
	OpenedByNewerBD bool
}

// bd13ProxiedOpenRefusedRE matches the MySQL error text with which bd 1.3.x
// can fail to open a proxied store that a newer bd has already opened: bd
// 1.3.x starts its own server on the store and its login fails before any
// schema check, so the refusal never carries the "knows up to" skew text.
var bd13ProxiedOpenRefusedRE = regexp.MustCompile(`Access denied for user 'root'`)

// storeOpenedByNewerBDNote is the note noteStoreAheadOfBD13 appends. It is
// gc's own text, so classifyBDSchemaRefusal can recognize the classified
// failure later from the message alone (the supervisor re-classifies the
// message it recorded).
const storeOpenedByNewerBDNote = "gc: bd 1.3.x cannot open this proxied store: a newer bd has opened it"

// noteStoreAheadOfBD13 marks text as a store ahead of bd 1.3.x when bd 1.3.x
// failed to open a proxied scope with bd13ProxiedOpenRefusedRE. Only that
// combination is classified: the same text from a scope that is not proxied,
// or under another bd series, is some other failure and text is returned
// unchanged. bdSeries is the series of the bd that ran ("1.3", "1.4"; ""
// unknown).
func noteStoreAheadOfBD13(text string, proxied bool, bdSeries string) string {
	if !proxied || bdSeries != "1.3" || strings.Contains(text, storeOpenedByNewerBDNote) {
		return text
	}
	if _, ok := classifyBDSchemaRefusal(text); ok || !bd13ProxiedOpenRefusedRE.MatchString(text) {
		return text
	}
	return text + " (" + storeOpenedByNewerBDNote + ")"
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
			if strings.Contains(text, storeOpenedByNewerBDNote) {
				return bdSchemaRefusal{State: schemaAhead, OpenedByNewerBD: true}, true
			}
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
// library links), i.e. by bd 1.4 (owner scenario D4), or a proxied store a
// newer bd has opened (noteStoreAheadOfBD13). Installing bd 1.4 fixes it. Any
// other "knows up to" refusal (an older skew, or a store past bd 1.4's
// schema) is not this case.
func isStoreAheadOfBD13Refusal(text string) bool {
	r, ok := classifyBDSchemaRefusal(text)
	if !ok || r.State != schemaAhead {
		return false
	}
	if r.OpenedByNewerBD {
		return true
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
	// OpenedByNewerBD is an ahead scope bd 1.3.x could not open at all (a
	// proxied store a newer bd has opened): DBMain and BinaryMain are unknown.
	OpenedByNewerBD bool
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
	// GCBDBinary is the bd `gc bd` runs in a ViaGC scope
	// (schemaScopeGCBDBinary), "" when the scope is not ViaGC or that bd does
	// not resolve. In a city that pins its bd it is the pin for the city and
	// for a rig whose config inherits the city's endpoint
	// (`gc.endpoint_origin: inherited_city`), but the bd from PATH for a rig
	// whose metadata names a backend and whose config gc never canonicalized
	// (a bd-served rig the provider owns).
	GCBDBinary string
	// CityPath is the city the scope belongs to.
	CityPath string
	// Detail is the unclassified or unverified failure, or why the probe was
	// skipped.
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
	return s.State == schemaPending || s.State == schemaAhead || s.State == schemaUnverified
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
	// GCBDBinary: see scopeSchemaState.
	GCBDBinary string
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

// schemaScopeGCBDBinary is the bd `gc bd` runs in scopeRoot
// (resolveBdBinaryForScope, the resolver doBd uses), "" when it does not
// resolve. Consulted for ViaGC scopes only, whose guidance row is a `gc bd`
// command. A variable so tests choose it.
var schemaScopeGCBDBinary = func(cityPath, scopeRoot string) string {
	bin, err := resolveBdBinaryForScope(cityPath, scopeRoot)
	if err != nil {
		return ""
	}
	return bin
}

// newSchemaProbeScope builds one probe scope with its topology.
func newSchemaProbeScope(cityPath string, cfg *config.City, kind, name, root string) schemaProbeScope {
	sc := schemaProbeScope{Kind: kind, Name: name, Root: root, ViaGC: schemaScopeOnGCManagedServer(cityPath, cfg, root), Proxied: schemaScopeProxied(cityPath, root)}
	sc.Backup = schemaScopeBackup(cityPath, cfg, sc)
	if sc.ViaGC {
		sc.GCBDBinary = schemaScopeGCBDBinary(cityPath, root)
	}
	return sc
}

// state is the scope's probe result before its read: its topology, and the
// bd the probe judges it with (binary: the city's pin, else "bd" from PATH).
func (sc schemaProbeScope) state(cityPath, binary string) scopeSchemaState {
	return scopeSchemaState{Kind: sc.Kind, Name: sc.Name, Root: sc.Root, ViaGC: sc.ViaGC, Backup: sc.Backup, BDBinary: binary, GCBDBinary: sc.GCBDBinary, CityPath: cityPath}
}

// schemaScopeProxied reports whether scopeRoot is on bd's proxied-server
// path. A variable so tests choose the topology.
var schemaScopeProxied = scopeUsesProxiedDoltMode

// schemaMigrationScopeEligible reports whether scopeRoot holds a bd store gc
// uses. A variable so tests can build scopes without a provider fixture.
var schemaMigrationScopeEligible = func(cityPath, scopeRoot string) bool {
	// An http scope (`bd connect`) has no local schema: the remote bd serve
	// owns it, and no `bd migrate` may ever be suggested against it.
	if scopeSelectsHTTPBackend(scopeRoot) {
		return false
	}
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
// managed-Dolt recovery (schemaProbeRunnerWithoutRecovery). Either is bound to
// ctx: env resolution and bd end with it, and gc's runner starts no recovery
// or retry once it has ended. A variable so tests census and fake bd.
var schemaProbeRunner = func(ctx context.Context, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) beads.CommandRunner {
	if noRecovery {
		return schemaProbeRunnerWithoutRecovery(ctx, cityPath, cfg, scope)
	}
	if scope.Kind == "rig" {
		return bdCommandRunnerForRigContext(ctx, cityPath, cfg, scope.Root)
	}
	return bdCommandRunnerForCityContext(ctx, cityPath)
}

// schemaProbeRunnerWithoutRecovery is the scope's bd runner minus gc's
// managed-Dolt recovery: its environment reads the published connection state
// only (bdRuntimeEnv*WithErrorRecoveryContext without recovery, which never
// health-checks or starts the managed server), and a transport error is
// returned as it is, never answered with recoverManagedBDCommand and a retry.
// An externally bound city keeps its own runner, which never recovers a
// managed backend. Every runner is bound to ctx.
func schemaProbeRunnerWithoutRecovery(ctx context.Context, cityPath string, cfg *config.City, scope schemaProbeScope) beads.CommandRunner {
	if scope.Kind == "rig" {
		return bdCommandRunnerOnce(ctx, cityPath, func(string) (map[string]string, error) {
			return bdRuntimeEnvForRigWithErrorRecoveryContext(ctx, cityPath, cfg, scope.Root, false)
		})
	}
	completeBinding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(cityPath))
	if err != nil {
		return func(string, string, ...string) ([]byte, error) { return nil, err }
	}
	if completeBinding {
		return bdContextCommandRunnerForCity(ctx, cityPath)
	}
	return bdCommandRunnerOnce(ctx, cityPath, func(dir string) (map[string]string, error) {
		env, err := bdRuntimeEnvWithErrorRecoveryContext(ctx, cityPath, false)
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
// runner's first attempt does (bdCommandRunnerWithManagedRetryErrContext),
// bound to ctx, and stops there: no recovery, no retry.
func bdCommandRunnerOnce(ctx context.Context, cityPath string, envFn func(dir string) (map[string]string, error)) beads.CommandRunner {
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
		runner, err := beadsCommandRunnerForHostedCityContext(ctx, cityPath, env)
		if err != nil {
			return nil, err
		}
		return runner(dir, name, args...)
	}
}

// schemaCursorQuery reads a store's main schema cursor, the newest applied
// migration (the column bd's own schema check and gc's proxied endpoint probe
// read).
const schemaCursorQuery = "SELECT COALESCE(MAX(version), 0) AS schema_cursor FROM schema_migrations"

// bd14SchemaMain is the main schema cursor of the bd 1.4 series (beads
// v1.4.0). A store past it was migrated by a bd newer than 1.4.
const bd14SchemaMain = 74

// schemaProbeCursorRead reads a scope's schema cursor through gc's normal bd
// runner, bound to ctx: `bd sql --csv` with one SELECT, which bd runs as a
// read. The probe
// uses it under bd 1.3.x on a proxied scope, whose open bd 1.3.x does not
// guard against a store migrated past its schema. --json=false pins the CSV:
// without --json on the command line, bd 1.3.x takes its output format from
// the `json` config key (the scope's .beads/config.yaml, or BD_JSON), and its
// JSON output wins over --csv.
func schemaProbeCursorRead(ctx context.Context, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error) {
	return schemaProbeRunner(ctx, cityPath, cfg, scope, noRecovery)(scope.Root, "bd", "sql", "--json=false", "--csv", schemaCursorQuery)
}

// parseSchemaCursorCSV reads the cursor from `bd sql --csv` output: the line
// after the schema_cursor header. ok is false for anything else.
func parseSchemaCursorCSV(out []byte) (int, bool) {
	lines := strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) != "schema_cursor" || i+1 >= len(lines) {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(lines[i+1]))
		if err != nil || n < 0 {
			return 0, false
		}
		return n, true
	}
	return 0, false
}

// schemaProbeGuardWarn reports GC_BD_VERSION_GUARD=warn. A variable so tests
// pin it without the process environment.
var schemaProbeGuardWarn = bdVersionGuardWarnOnly

// schemaProbeRead runs the probe's read verb in one scope, bound to ctx, and
// returns bd's output and error (which carries stderr). It is a read:
// `bd count --json`, the cheapest verb bd 1.3.x and 1.4 both serve (one
// COUNT, no rows loaded); it never migrates.
func schemaProbeRead(ctx context.Context, cityPath string, cfg *config.City, scope schemaProbeScope, noRecovery bool) ([]byte, error) {
	return schemaProbeRunner(ctx, cityPath, cfg, scope, noRecovery)(scope.Root, "bd", "count", "--json")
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
	// BDVersionErr is why the city's bd version could not be read, so the
	// probe did not run. gc start has already warned about it (the
	// dependency check reads the same version); doctor reports it.
	BDVersionErr error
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
// scope, run in parallel, when the city's bd (cityBDBinary: its workspace
// pin, else bd on PATH) is a 1.4.x or 1.3.x release. WI-1 refuses any other
// bd unless GC_BD_VERSION_GUARD=warn, under which it is probed like bd 1.4; a
// version gc cannot parse is never probed (bd's dev builds print a parseable
// one). The schema a bd 1.3.x knows is taken from its version: a build that
// reports 1.3.x but ships a newer schema (a beads main build from before its
// 1.4 label) has its own newer proxied stores refused as ahead.
//
// The read is one COUNT (`bd count --json`), which bd 1.4 refuses on a store
// at the bd 1.3 schema. Under bd 1.3.x the probe looks only for a store
// already migrated past the bd 1.3 schema (owner scenario D4). bd 1.3.x
// refuses a direct or embedded open of such a store with its "knows up to"
// skew error, but opens a proxied one without that check, so on a proxied
// scope it reads the store's schema cursor instead (schemaProbeCursorRead),
// and a cursor it cannot read leaves the scope unverified, which blocks. gc
// keeps no record of a scope's schema, so nothing cheaper exists. gc start
// (whose next step opens every one of these stores anyway, and which reads a
// stopped store only while it holds the controller lock), gc doctor (which
// skips a stopped store) and, under bd 1.3.x, the supervisor before each
// start of a city (supervisorStoreAheadCheck, every 60s re-check of a parked
// city included) run it; the controller never does. Every read, one stopped
// at its deadline (schemaProbeReadBounded) included, has ended when the probe
// returns.
func probeCitySchemaStates(cityPath string, cfg *config.City, opts schemaProbeOptions) schemaProbeResult {
	binary := schemaProbeBDBinary(cityPath)
	v, err := schemaProbeBDVersion(binary)
	if err != nil {
		return schemaProbeResult{BDVersionErr: err}
	}
	if !v.Parsed {
		return schemaProbeResult{BDVersion: v.Version}
	}
	// GC_BD_VERSION_GUARD=warn runs gc on a bd outside the supported
	// series; probe it like bd 1.4 (both directions) rather than not at all.
	if v.Series != "1.4" && v.Series != "1.3" && !schemaProbeGuardWarn() {
		return schemaProbeResult{BDVersion: v.Version}
	}
	res := schemaProbeResult{BDVersion: v.Version, Probed: true, AheadOnly: v.Series == "1.3"}
	scopes := schemaMigrationScopes(cityPath, cfg)
	res.Scopes = make([]scopeSchemaState, len(scopes))
	forEachBounded(len(scopes), blockedRepairParallelism, func(i int) {
		scope := scopes[i]
		st := scope.state(cityPath, binary)
		if opts.skip != nil {
			if why, skip := opts.skip(scope); skip {
				st.State = schemaNotChecked
				st.Detail = why
				res.Scopes[i] = st
				return
			}
		}
		// bd 1.3.x opens a proxied store already migrated past its schema
		// without refusing it, so there a successful read proves nothing:
		// read the cursor instead.
		cursorRead := res.AheadOnly && scope.Proxied
		read := schemaProbeRead
		if cursorRead {
			read = schemaProbeCursorRead
		}
		out, readErr := schemaProbeReadBounded(read, cityPath, cfg, scope, opts.noRecovery)
		if readErr == nil {
			st.State = schemaCurrent
			if cursorRead {
				bd13Main, _ := beads.PinnedSchemaCursors()
				cursor, ok := parseSchemaCursorCSV(out)
				switch {
				case !ok:
					st.State = schemaUnverified
					st.Detail = schemaProbeDetail("unreadable schema cursor: " + string(out))
				case cursor > bd13Main:
					st.State = schemaAhead
					st.DBMain = cursor
					st.BinaryMain = bd13Main
				}
			}
			res.Scopes[i] = st
			return
		}
		text := noteStoreAheadOfBD13(readErr.Error()+"\n"+string(out), scope.Proxied, v.Series)
		if r, ok := classifyBDSchemaRefusal(text); ok && (r.State == schemaAhead || !res.AheadOnly) {
			st.State = r.State
			st.DBMain = r.DBVersion
			st.BinaryMain = r.BinaryVersion
			st.Remedy = r.Remedy
			st.OpenedByNewerBD = r.OpenedByNewerBD
		} else {
			// A failed cursor read proves nothing about the store's schema:
			// unverified, never unknown.
			st.State = schemaUnknown
			if cursorRead {
				st.State = schemaUnverified
			}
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
//     it and routes bd to the scope. gc's resolver (resolveBdBinaryForScope)
//     runs the city's pinned bd for the city and for a rig that inherits the
//     city's endpoint, so that command names no bd. For a rig it may keep on
//     the bd from PATH (gcBDRowRunsAnotherBD), the command puts the pin's
//     directory first on PATH (gcBDPinPathPrefix).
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
	return "cd " + shellQuoteIfNeeded(city) + " && " + gcBDPinPathPrefix(s) + gcBD + " " + bdSubcommand(verb)
}

// gcBDRowRunsAnotherBD reports whether the `gc bd` row the guidance prints
// for s may run a bd other than the city's pin, the bd the probe checked the
// store with. gc's resolver keeps a rig whose metadata names a backend, and
// whose config does not inherit the city's endpoint, on the bd from PATH (a
// bd-served rig the provider owns, whose config gc never canonicalizes). A bd
// gc could not resolve counts as another bd.
func gcBDRowRunsAnotherBD(s scopeSchemaState) bool {
	if !s.ViaGC || s.Remedy == remedyGatewayAdmin || !cityPinsBD(s.BDBinary) {
		return false
	}
	return s.GCBDBinary == "" || !samePath(s.GCBDBinary, s.BDBinary)
}

// pathCanSelectBD reports whether putting pin's directory first on PATH makes
// a `bd` lookup find pin: it must be named bd, in a directory a PATH entry
// can name.
func pathCanSelectBD(pin string) bool {
	return filepath.Base(pin) == "bd" && !strings.ContainsRune(filepath.Dir(pin), os.PathListSeparator)
}

// gcBDPinPathPrefix is the environment prefix that makes a printed `gc bd`
// command run the city's pin when gc's resolver may not (gcBDRowRunsAnotherBD):
// the resolver looks bd up on PATH there, so the pin's directory goes first.
// It is "" otherwise, and for a pin PATH cannot select (gcBDPinNote says what
// to do instead).
func gcBDPinPathPrefix(s scopeSchemaState) string {
	if !gcBDRowRunsAnotherBD(s) || !pathCanSelectBD(s.BDBinary) {
		return ""
	}
	return "PATH=" + shellQuoteIfNeeded(filepath.Dir(s.BDBinary)) + `:"$PATH" `
}

// gcBDPinNote is the guidance's note under a `gc bd` row gc's resolver may not
// run with the city's pin (gcBDRowRunsAnotherBD): the bd `gc bd` runs for the
// store, and how the row runs the pin instead.
func gcBDPinNote(s scopeSchemaState) string {
	runs := "`gc bd` runs " + s.GCBDBinary + " for this store, not the city's pin"
	if s.GCBDBinary == "" {
		runs = "gc could not resolve the bd `gc bd` runs for this store"
	}
	if pathCanSelectBD(s.BDBinary) {
		return "(" + runs + "; the PATH prefix shown makes it run " + s.BDBinary + ")"
	}
	return "(" + runs + ": run it with a link named bd to " + s.BDBinary + " in a directory first on PATH)"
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
	var pending, ahead, unverified []scopeSchemaState
	for _, s := range scopes {
		switch s.State {
		case schemaPending:
			pending = append(pending, s)
		case schemaAhead:
			ahead = append(ahead, s)
		case schemaUnverified:
			unverified = append(unverified, s)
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
			if gcBDRowRunsAnotherBD(s) {
				line("      %s", gcBDPinNote(s))
			}
			switch s.Remedy {
			case remedyForceOneClone:
				line("      (this database syncs with a Dolt remote: run it on ONE clone of that remote only)")
			case remedyGatewayAdmin:
				line("      (a gateway server owns this database's schema; bd never migrates it)")
			}
		}
		line("")
		line("The migration is ONE-WAY. Never use bd 1.3.x, or a Gas City release before 1.5.2,")
		line("on a migrated store: going back means restoring the backup from step 2. Gas City")
		line("1.5.2 supports migrated stores (it uses the bd CLI for them).")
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
		line("and bd %s must not be used on them:", bdVersion)
		line("")
		for _, s := range ahead {
			if s.OpenedByNewerBD {
				line("  %s   a newer bd has opened this store; bd %s cannot open it", scopeRow(s), bdVersion)
				continue
			}
			line("  %s   schema v%d, bd %s knows up to v%d", scopeRow(s), s.DBMain, bdVersion, s.BinaryMain)
		}
		line("")
		for _, r := range storeAheadRemedies(bdVersion, ahead) {
			line("%s.", r)
		}
		line("Do not use bd %s on these stores again: the only way back to it is to restore", bdVersion)
		line("a backup taken before the migration.")
	}
	if len(unverified) > 0 {
		if len(pending) > 0 || len(ahead) > 0 {
			line("")
		}
		line("gc: bd %s opens a proxied store that a newer bd has migrated without refusing", bdVersion)
		line("it, so gc reads the schema of every proxied store before it starts the city. It")
		line("could not read these:")
		line("")
		for _, s := range unverified {
			line("  %s   %s", scopeRow(s), s.Detail)
		}
		line("")
		line("gc does not start the city until it can read them. Fix what the read reports,")
		line("then run `gc start %s` again.", city)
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

// writeStopStep writes step 1 of a procedure: stop the city (and a supervisor
// that manages it), then each Dolt sql-server bd runs for a listed store,
// which `gc stop` can leave running, before the procedure goes on to next
// ("copying" or "restoring" the stores).
func writeStopStep(line guidanceLine, city string, pending []scopeSchemaState, next string) {
	line("  1. gc stop %s", city)
	line("     If a supervisor manages the city, also run `gc supervisor stop` (it stops every city it manages).")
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
// re-check reopens the stores with bd 1.4 (a changed bd binary makes the
// supervisor re-check a parked city at once), and a bd 1.3 cannot replace a
// proxy bd 1.4 started. bd 1.3.4 goes in before the restore, so no bd 1.4
// opens a restored store. A city that pins bd moves its pin: every scope of
// one probe ran the city's bd (BDBinary).
func writeWayBackToBD13(line guidanceLine, city string, pending []scopeSchemaState) {
	install := "Install bd 1.3.4."
	if filepath.IsAbs(pending[0].BDBinary) {
		install = "Point the city's bd pin at bd 1.3.4."
	}
	line("To stay on bd 1.3.x instead: do not run bd 1.4, or gc start with bd 1.4")
	line("installed, against this city at all. bd 1.3.x may refuse a store that any bd")
	line("1.4.x has opened, this check included. If that has happened, restore each store")
	line("from a backup taken before bd 1.4 first ran, in this order. Stop first, while")
	line("bd 1.4 is still installed: until `gc stop`, a running city or the supervisor's")
	line("re-check (at once when the bd binary changes) reopens the stores, and a bd 1.3")
	line("cannot replace a proxy that bd 1.4 started (it times out after 15s).")
	line("")
	writeStopStep(line, city, pending, "restoring")
	line("  2. %s", install)
	line("  3. Restore every store listed from that backup.")
	line("  4. gc start %s", city)
}

// storeAheadRemedyFor is the remedy for one ahead scope: a bd 1.4 for a
// store bd 1.4 migrated (or opened) under an older bd
// (storeAheadOfBD13Remedy), else a bd newer than the installed one.
func storeAheadRemedyFor(bdVersion string, s scopeSchemaState) string {
	if s.OpenedByNewerBD || s.DBMain <= bd14SchemaMain {
		return storeAheadOfBD13Remedy(s.BDBinary)
	}
	return storeAheadOfInstalledRemedy(bdVersion, s.BDBinary)
}

// storeAheadOfBD13Remedy is the fix for a store bd 1.4 migrated (or opened)
// while the city runs bd 1.3.x (binary, the bd the probe ran):
// storeAheadRemedy, or for a city that pins its bd, a bd 1.4.x pin.
func storeAheadOfBD13Remedy(binary string) string {
	if !cityPinsBD(binary) {
		return storeAheadRemedy
	}
	return fmt.Sprintf("store needs bd >= 1.4; %s (and Dolt >= 2.6.0) — gc 1.5.2 supports migrated stores", bdPinnedFix(binary, "a bd 1.4.x release"))
}

// storeAheadRemedies is each ahead scope's remedy (storeAheadRemedyFor), once
// each, in scope order.
func storeAheadRemedies(bdVersion string, ahead []scopeSchemaState) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range ahead {
		if r := storeAheadRemedyFor(bdVersion, s); !seen[r] {
			seen[r] = true
			out = append(out, r)
		}
	}
	return out
}

// storeAheadOfInstalledRemedy is the remedy for a store migrated past the
// schema of the installed bd (binary, the bd the probe ran) by a bd newer
// than the 1.4 series. A city that pins its bd is asked for a new pin.
func storeAheadOfInstalledRemedy(bdVersion, binary string) string {
	fix := "install the bd release that migrated it"
	if cityPinsBD(binary) {
		fix = bdPinnedFix(binary, "the bd release that migrated it")
	}
	return fmt.Sprintf("store needs a newer bd than bd %s; %s", bdVersion, fix)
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
// stopped. The lock is released when the probe returns, which is after every
// read has ended (a read past its deadline is stopped, not left running:
// schemaProbeReadBounded), and before the city is registered: the
// supervisor's city start takes it again.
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

// supervisorSchemaProbe is the supervisor's probe. A variable so tests stub
// the states.
var supervisorSchemaProbe = func(cityPath string, cfg *config.City) schemaProbeResult {
	return probeCitySchemaStates(cityPath, cfg, schemaProbeOptions{})
}

// supervisorStoreAheadApplies reports whether the city runs bd at all (the
// gate supervisorCheckBDRange applies). Which bd it runs, a workspace pin or
// the bd on PATH, is cityBDBinary's to resolve. A variable so tests skip it.
var supervisorStoreAheadApplies = initNeedsBdTooling

// supervisorStoreAheadCheck is the supervisor's store-ahead gate for a city
// start under bd 1.3.x: bd 1.3.x opens a proxied store already migrated past
// its schema without refusing it, so the start would go ahead on a store bd
// 1.3.x must not use. It runs the ahead-only probe (one read per scope) and
// fails the start on its verdict (storeAheadCheckFailure). Under any other bd
// it runs nothing: bd 1.4 refuses a pending store itself.
//
// The probe's reads can start a stopped store (bd starts a proxied store's
// proxy to serve a read; gc's runner recovers its managed Dolt server), and the
// supervisor takes the city's controller lock only after the bead store
// lifecycle. So, as refuseSupervisorStartForPendingMigration does for gc
// start, the check reads only while it holds that lock, the lock gc stop holds
// while it retires the stores, and lets it go before the lifecycle. A check
// that cannot take the lock reads no store and fails as a transient failure
// the supervisor retries: the holder is gc stop retiring the stores, a
// standalone controller or gc start's own check, and the supervisor could not
// take the lock to run the city now anyway. startOneCity records a held lock
// as the controller-lock failure it records when it takes the lock to run the
// city (supervisorPrepareFailure), so a gc start waiting on the city retries
// the start once the holder lets go. A lock file that cannot be opened fails
// the start as a transient failure too. (gc stop of a city whose controller
// is not running retires the stores without the lock; see
// refuseSupervisorStartForPendingMigration.)
func supervisorStoreAheadCheck(cityPath string, cfg *config.City) error {
	if !supervisorStoreAheadApplies(cityPath) {
		return nil
	}
	v, err := schemaProbeBDVersion(schemaProbeBDBinary(cityPath))
	if err != nil || !v.Parsed || v.Series != "1.3" {
		return nil
	}
	lock, err := acquireControllerLock(cityPath)
	if err != nil {
		return fmt.Errorf("beads store schema check under bd %s: %w (it reads a store only while it holds the city's controller lock)", v.Version, err)
	}
	defer lock.Close() //nolint:errcheck // releasing the flock cannot fail meaningfully
	return storeAheadCheckFailure(v.Version, supervisorSchemaProbe(cityPath, cfg))
}

// storeAheadCheckFailure is supervisorStoreAheadCheck's verdict on its probe
// under bd bdVersion: a store ahead fails it with a message
// classifyInitFailureMessage files as store-ahead, naming each scope's remedy;
// else a proxied store whose schema it could not read fails it as a transient
// failure. It is nil when neither.
func storeAheadCheckFailure(bdVersion string, res schemaProbeResult) error {
	var ahead []scopeSchemaState
	var aheadParts, unverifiedParts []string
	for _, s := range res.blocking() {
		switch s.State {
		case schemaUnverified:
			unverifiedParts = append(unverifiedParts, s.Label()+": "+s.Detail)
		case schemaAhead:
			ahead = append(ahead, s)
			if s.OpenedByNewerBD {
				aheadParts = append(aheadParts, s.Label()+": "+storeOpenedByNewerBDNote)
				continue
			}
			// bd's own skew wording, so the one classifier reads both.
			aheadParts = append(aheadParts, fmt.Sprintf("%s: schema version mismatch: database is at v%d, binary knows up to v%d", s.Label(), s.DBMain, s.BinaryMain))
		}
	}
	if len(ahead) > 0 {
		return fmt.Errorf("beads store ahead of bd %s (%s); %s", bdVersion, strings.Join(aheadParts, "; "), strings.Join(storeAheadRemedies(bdVersion, ahead), "; "))
	}
	if len(unverifiedParts) > 0 {
		return fmt.Errorf("beads store schema unreadable under bd %s (%s); bd %s opens a proxied store that a newer bd has migrated without refusing it, so gc does not start the city until it can read the schema", bdVersion, strings.Join(unverifiedParts, "; "), bdVersion)
	}
	return nil
}

// refuseStartForPendingMigration is gc start's migration gate. It prints the
// guidance and returns true when any scope needs the operator, so the caller
// returns 1 before the city is registered or started. A store whose read
// failed in a way the probe cannot classify, a read past its deadline
// included, does not block; the gate names it and goes on. A schema cursor
// read that fails (bd 1.3.x, a proxied store) leaves the store unverified,
// which blocks. A dry run's probe starts no store; the dry run also names
// each store the probe did not read, prints the guidance and continues.
func refuseStartForPendingMigration(cityPath string, stderr io.Writer, dryRun bool) bool {
	res := withSchemaProbeSlowNotice(stderr, func() schemaProbeResult { return startSchemaProbe(cityPath, dryRun) })
	if dryRun {
		reportSchemaScopesNotChecked(stderr, res)
	}
	reportSchemaScopesUnreadable(stderr, res, dryRun)
	if len(res.blocking()) == 0 {
		return false
	}
	renderMigrationGuidance(stderr, cityPath, res.BDVersion, res.Scopes)
	if dryRun {
		fmt.Fprintln(stderr, "gc start: --dry-run: a real start refuses until every store listed is migrated") //nolint:errcheck // best-effort stderr
		return false
	}
	fmt.Fprintln(stderr)                                                                                       //nolint:errcheck // best-effort stderr
	fmt.Fprintln(stderr, "gc start: refusing to start: the beads stores listed above need the operator first") //nolint:errcheck // best-effort stderr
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

// reportSchemaScopesUnreadable names, one line each, the stores whose schema
// read failed in a way the probe cannot classify (schemaUnknown), a read
// stopped at its deadline included, with the failure. Such a store does not
// block the start, so without this line a store the check never read would
// pass as if it were current. A real start points at gc doctor, which reads
// the store again once the city runs.
func reportSchemaScopesUnreadable(w io.Writer, res schemaProbeResult, dryRun bool) {
	prefix, next := "gc start: warning:", `; run "gc doctor" to check it once the city is up`
	if dryRun {
		prefix, next = "gc start: --dry-run:", ""
	}
	for _, s := range res.Scopes {
		if s.State != schemaUnknown {
			continue
		}
		fmt.Fprintf(w, "%s bd 1.4 migration check: could not read the schema of %s (%s): %s%s\n", //nolint:errcheck // best-effort stderr
			prefix, s.proseLabel(), s.Root, s.Detail, next)
	}
}

// beadsSchemaMigrationReport projects a probe into doctor's report.
func beadsSchemaMigrationReport(cityPath string, res schemaProbeResult) doctor.BeadsSchemaMigrationReport {
	rep := doctor.BeadsSchemaMigrationReport{BDVersion: res.BDVersion, Probed: res.Probed, AheadOnly: res.AheadOnly}
	for _, s := range res.Scopes {
		sc := doctor.BeadsSchemaScope{
			Label:           s.Label(),
			Root:            s.Root,
			State:           string(s.State),
			DBVersion:       s.DBMain,
			BinaryVersion:   s.BinaryMain,
			OpenedByNewerBD: s.OpenedByNewerBD,
			Detail:          s.Detail,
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
// only the city scope is probed. A city's bd whose version cannot be read is
// a warning: no store was checked.
func newBeadsSchemaMigrationDoctorCheck(cityPath string, cfg *config.City, cfgErr error, gate *doctorStoreGate) doctor.Check {
	if cfgErr != nil {
		cfg = nil
	}
	return doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) {
		res := probeCitySchemaStates(cityPath, cfg, neverStartSchemaProbeOptions(gate))
		if res.BDVersionErr != nil {
			return doctor.BeadsSchemaMigrationReport{}, fmt.Errorf("could not read the bd version: %w", res.BDVersionErr)
		}
		return beadsSchemaMigrationReport(cityPath, res), nil
	})
}

// migrationEventScopeRE finds the scope an init failure names: the beads
// lifecycle wraps each scope's failure as `init city beads: ...` or
// `init rig "<name>" beads: ...`, the rig name Go-quoted (initCityBeadsError,
// initRigBeadsError).
var migrationEventScopeRE = regexp.MustCompile(`init (?:city|rig ("(?:[^"\\]|\\.)*")) beads: `)

// migrationEventScopeFromMessage returns the scope an init failure names:
// kind "city" or "rig" with the rig's name, or ok=false when it names none.
func migrationEventScopeFromMessage(msg string) (kind, name string, ok bool) {
	m := migrationEventScopeRE.FindStringSubmatch(msg)
	if m == nil {
		return "", "", false
	}
	if m[1] == "" {
		return "city", "", true
	}
	name, err := strconv.Unquote(m[1])
	if err != nil || strings.TrimSpace(name) == "" {
		return "", "", false
	}
	return "rig", name, true
}

// migrationEventScope names a scope in the migration_pending payload: "city",
// or "rig/<name>" as beads.blocked.recomputed names a rig.
func migrationEventScope(kind, name string) string {
	if kind == "rig" {
		return "rig/" + name
	}
	return "city"
}

// migrationPendingStoreChanged reports whether the init failure msg names
// another store than prevMsg, the city's previous failure. The lifecycle stops
// at the first store bd refuses, so after a migration the refusal moves to the
// next store, and the supervisor names that store in a new event.
func migrationPendingStoreChanged(prevMsg, msg string) bool {
	prevKind, prevName, _ := migrationEventScopeFromMessage(prevMsg)
	kind, name, _ := migrationEventScopeFromMessage(msg)
	return prevKind != kind || prevName != name
}

// migrationEventScopes lists the city's scopes with their topology, for the
// supervisor's readers of the scope an init failure names: the
// migration_pending payload and initFailureScopeProxied. Best-effort: a city
// config that cannot be loaded still yields the city scope. A variable so
// tests choose the topology.
var migrationEventScopes = func(cityPath string) []schemaProbeScope {
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		cfg = nil
	}
	return schemaMigrationScopes(cityPath, cfg)
}

// migrationPendingEventPayload projects a pending-migration init failure into
// the beads.schema.migration_pending payload. Scope is the scope the failure
// names ("city" or "rig/<name>"); Command is the per-scope command gc start
// prints for it, or the bare bd command run with bdBinary, the city's bd
// (cityBDBinary), which it names when it is a pin: when the scope is not
// identified or not found among the city's scopes, and for a `gc bd` row that
// runs another bd while PATH cannot select the pin, which gc start prints with
// a note (gcBDPinNote) the payload cannot carry.
func migrationPendingEventPayload(cityPath, msg, bdBinary string) events.BeadsSchemaMigrationPendingPayload {
	r, _ := classifyBDSchemaRefusal(msg)
	command := bdMigrateSchemaCommand
	if r.Remedy == remedyForceOneClone {
		command = bdMigrateSchemaForceCommand
	}
	command = operatorBDBinary(bdBinary) + " " + bdSubcommand(command)
	kind, name, identified := migrationEventScopeFromMessage(msg)
	scope := ""
	if identified {
		scope = migrationEventScope(kind, name)
	}
	switch {
	case r.Remedy == remedyGatewayAdmin:
		command = migrationCommandFor(scopeSchemaState{Remedy: r.Remedy})
	case identified:
		for _, sc := range migrationEventScopes(cityPath) {
			if sc.Kind != kind || sc.Name != name {
				continue
			}
			// The scope's state as gc start's probe builds it
			// (probeCitySchemaStates, with the city's bd), so the command runs
			// the city's pinned bd the same way the printed guidance does.
			st := sc.state(cityPath, bdBinary)
			st.Remedy = r.Remedy
			// Except a `gc bd` row that runs another bd for a pin PATH cannot
			// select: that row alone would migrate the store, one-way, with
			// the other bd, so the bare verb run with the pin stands.
			if !gcBDRowRunsAnotherBD(st) || pathCanSelectBD(st.BDBinary) {
				command = migrationCommandFor(st)
			}
			break
		}
	}
	return events.BeadsSchemaMigrationPendingPayload{
		DBSchema:     r.DBVersion,
		BinarySchema: r.BinaryVersion,
		Scope:        scope,
		Command:      command,
	}
}

// recordMigrationPendingEvent records one beads.schema.migration_pending event
// in the city's event log. The supervisor calls it once per transition into
// the pending class and once per store bd refuses after that, never per
// re-check of the same store. Best-effort: a log that cannot be opened is a
// warning.
func recordMigrationPendingEvent(cityPath, cityName, msg string, stderr io.Writer) {
	payload, err := json.Marshal(migrationPendingEventPayload(cityPath, msg, cityBDBinary(cityPath)))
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
