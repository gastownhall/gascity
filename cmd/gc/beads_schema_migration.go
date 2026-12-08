package main

import (
	"encoding/json"
	"fmt"
	"io"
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
	// schemaAhead: the store was migrated by a newer bd than the one on PATH.
	schemaAhead schemaState = "ahead"
	// schemaUnknown: the read failed for some other reason.
	schemaUnknown schemaState = "unknown"
	// schemaNotChecked: the probe was skipped (doctor never starts a store).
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
// schema while a bd 1.3.x is on PATH (owner scenario D4). The release notes
// and the bridge gate quote it.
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
	// BinaryMain is the schema the bd on PATH expects (or knows up to).
	BinaryMain int
	Remedy     migrateRemedy
	// ViaGC is a scope on gc's managed Dolt sql-server (direct transport): a
	// plain bd cannot reach it while the city is stopped, so the operator
	// migrates it through `gc bd`, which starts that server.
	ViaGC bool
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

// schemaProbeScope is one scope the probe visits.
type schemaProbeScope struct {
	Kind, Name, Root string
	ViaGC            bool
}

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
		scopes = append(scopes, schemaProbeScope{Kind: "city", Root: cityPath, ViaGC: schemaScopeOnGCManagedServer(cityPath, cfg, cityPath)})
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
			scopes = append(scopes, schemaProbeScope{Kind: "rig", Name: rig.Name, Root: root, ViaGC: schemaScopeOnGCManagedServer(cityPath, cfg, root)})
		}
	}
	return scopes
}

// schemaProbeBDVersion is the bd on PATH. A variable so tests pin it.
var schemaProbeBDVersion = cachedBDVersion

// schemaProbeRunner is gc's normal bd runner for one scope (the same env a
// BdStore on that scope uses). A variable so tests census and fake bd.
var schemaProbeRunner = func(cityPath string, cfg *config.City, scope schemaProbeScope) beads.CommandRunner {
	if scope.Kind == "rig" {
		return bdCommandRunnerForRig(cityPath, cfg, scope.Root)
	}
	return bdCommandRunnerForCity(cityPath)
}

// schemaProbeRead runs the probe's read verb in one scope and returns bd's
// output and error (which carries stderr). It is a read: `bd count --json`,
// the cheapest verb bd 1.3.x and 1.4 both serve (one COUNT, no rows loaded);
// it never migrates.
func schemaProbeRead(cityPath string, cfg *config.City, scope schemaProbeScope) ([]byte, error) {
	return schemaProbeRunner(cityPath, cfg, scope)(scope.Root, "bd", "count", "--json")
}

// schemaProbeOptions tunes one probe run.
type schemaProbeOptions struct {
	// skip, when set, reports scopes that must not be read (doctor's stopped
	// stores) and why.
	skip func(scope schemaProbeScope) (string, bool)
}

// schemaProbeResult is one probe run over a city.
type schemaProbeResult struct {
	// BDVersion is the bd on PATH ("" when unread).
	BDVersion string
	// Probed is false when no probe applies (bd is not 1.4.x).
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
// scope, when the bd on PATH is a 1.4.x or 1.3.x release (WI-1 refuses any
// other).
//
// Under bd 1.3.x the probe looks only for a store already migrated to the bd
// 1.4 schema (owner scenario D4): bd 1.3.x refuses every open of such a store
// with its "knows up to" skew error, so a start would fail on bd's refusal
// anyway. No cheaper signal exists: gc keeps no record of a scope's schema,
// and WI-2's SQL cursor reader reaches only a running gc-managed Dolt server,
// never a proxied store (bd owns that port) nor a stopped one. The read is one
// COUNT per scope, run in parallel, and only by gc start (whose next step
// opens every one of these stores anyway) and gc doctor (which skips a
// stopped store); the controller and the supervisor never run it.
func probeCitySchemaStates(cityPath string, cfg *config.City, opts schemaProbeOptions) schemaProbeResult {
	v, err := schemaProbeBDVersion()
	if err != nil || !v.Parsed || (v.Series != "1.4" && v.Series != "1.3") {
		return schemaProbeResult{BDVersion: v.Version}
	}
	res := schemaProbeResult{BDVersion: v.Version, Probed: true, AheadOnly: v.Series == "1.3"}
	scopes := schemaMigrationScopes(cityPath, cfg)
	res.Scopes = make([]scopeSchemaState, len(scopes))
	forEachBounded(len(scopes), blockedRepairParallelism, func(i int) {
		scope := scopes[i]
		st := scopeSchemaState{Kind: scope.Kind, Name: scope.Name, Root: scope.Root, ViaGC: scope.ViaGC, CityPath: cityPath}
		if opts.skip != nil {
			if why, skip := opts.skip(scope); skip {
				st.State = schemaNotChecked
				st.Detail = why
				res.Scopes[i] = st
				return
			}
		}
		out, readErr := schemaProbeRead(cityPath, cfg, scope)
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
//     embedded: `bd migrate schema` in the scope's own directory. In proxied
//     mode the provider open performs the migration under that verb's consent;
//     bare `bd migrate` is refused there ("migrate is not supported in
//     proxied-server mode"), and the version marker is written by the open, so
//     no second command is needed.
//   - direct (gc's managed Dolt sql-server): `gc bd migrate schema` from the
//     city directory, `gc bd --rig <name> migrate schema` for a rig. gc
//     writes dolt.auto-start: false into these scopes, so a plain bd cannot
//     reach the stopped server; `gc bd` starts it and routes bd to the scope.
//   - a database that syncs with a Dolt remote: the same, with --force, on
//     ONE clone of that remote only (the remote-migrate gate).
func migrationCommandFor(s scopeSchemaState) string {
	if s.Remedy == remedyGatewayAdmin {
		return "ask the gateway server's administrator to upgrade the database"
	}
	verb := bdMigrateSchemaCommand
	if s.Remedy == remedyForceOneClone {
		verb = bdMigrateSchemaForceCommand
	}
	if !s.ViaGC {
		return "cd " + shellQuoteIfNeeded(s.Root) + " && " + verb
	}
	city := s.CityPath
	if city == "" {
		city = s.Root
	}
	gcVerb := "gc " + verb
	if s.Kind == "rig" {
		gcVerb = "gc bd --rig " + shellQuoteIfNeeded(s.Name) + " " + bdSubcommand(verb)
	}
	return "cd " + shellQuoteIfNeeded(city) + " && " + gcVerb
}

// bdSubcommand drops the leading "bd " of an operator command, for the `gc bd`
// form that supplies it. The result is printed, never run.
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
		line("gc: bd %s is installed, and these beads stores still use the bd 1.3 schema.", bdVersion)
		line("bd 1.4 refuses every read and write on them until each one is migrated:")
		line("")
		for _, s := range pending {
			line("  %s   schema v%d -> v%d   %s", scopeRow(s), s.DBMain, s.BinaryMain, migrationCommandFor(s))
			if s.ViaGC && s.Remedy != remedyGatewayAdmin {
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
		line("  1. gc stop %s", city)
		line("  2. Back up every store listed while the city is stopped (a cold copy, outside .beads/):")
		line(`       BACKUP="$HOME/gc-beads-backup-$(date +%%Y%%m%%d-%%H%%M%%S)" && mkdir -p "$BACKUP"`)
		for _, s := range pending {
			line(`       cp -a %s "$BACKUP/%s-dolt"`, shellQuoteIfNeeded(scopeDoltDataDir(s.Root)), backupLabel(s))
		}
		line("  3. Run each store's command shown above. Do not set BD_IGNORE_SCHEMA_SKEW or")
		line("     BD_ALLOW_MIGRATE, and migrate every store listed before starting the city.")
		line("  4. gc start %s", city)
		line("")
		line("To stay on bd 1.3.x instead: run `bd dolt stop` with bd 1.4 in each store's")
		line("directory first, then install bd 1.3.4 (a bd 1.3 cannot replace a proxy that bd")
		line("1.4 started; it times out after 15s).")
	}
	if len(ahead) > 0 {
		if len(pending) > 0 {
			line("")
		}
		line("gc: these beads stores were migrated to a newer schema than bd %s knows,", bdVersion)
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

// backupLabel names a scope's copy in the backup directory.
func backupLabel(s scopeSchemaState) string {
	if s.Kind == "rig" {
		return "rig-" + strings.NewReplacer("/", "_", " ", "_").Replace(s.Name)
	}
	return "city"
}

// startSchemaProbe is gc start's probe. A variable so tests stub the states.
var startSchemaProbe = func(cityPath string) schemaProbeResult {
	cfg, err := loadCityConfig(cityPath, io.Discard)
	if err != nil {
		cfg = nil
	}
	return probeCitySchemaStates(cityPath, cfg, schemaProbeOptions{})
}

// refuseStartForPendingMigration is gc start's migration gate. It prints the
// guidance and returns true when any scope needs the operator, so the caller
// returns 1 before the city is registered or started. A dry run prints the
// guidance and continues.
func refuseStartForPendingMigration(cityPath string, stderr io.Writer, dryRun bool) bool {
	res := startSchemaProbe(cityPath)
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
// check. Doctor never starts a store, so a scope whose proxied store is
// stopped, or on gc's managed Dolt server while the city is stopped, is
// reported as not checked. With an unloadable config only the city
// scope is probed.
func newBeadsSchemaMigrationDoctorCheck(cityPath string, cfg *config.City, cfgErr error, gate *doctorStoreGate) doctor.Check {
	if cfgErr != nil {
		cfg = nil
	}
	return doctor.NewBeadsSchemaMigrationCheck(func() (doctor.BeadsSchemaMigrationReport, error) {
		res := probeCitySchemaStates(cityPath, cfg, schemaProbeOptions{
			skip: func(scope schemaProbeScope) (string, bool) {
				if gate == nil {
					return "", false
				}
				if gate.Stopped(scope.Root) {
					return doctor.StoreNotRunningMessage, true
				}
				// gc's runner restarts a stopped managed Dolt server on a
				// transport error, and doctor never starts a server.
				if scope.ViaGC && !gate.expectRunning {
					return doctor.StoreNotRunningMessage + " (gc-managed Dolt server; the city is stopped)", true
				}
				return "", false
			},
		})
		return beadsSchemaMigrationReport(cityPath, res), nil
	})
}

// migrationPendingEventPayload projects a pending-migration init failure into
// the beads.schema.migration_pending payload.
func migrationPendingEventPayload(msg string) events.BeadsSchemaMigrationPendingPayload {
	r, _ := classifyBDSchemaRefusal(msg)
	command := bdMigrateSchemaCommand
	if r.Remedy == remedyForceOneClone {
		command = bdMigrateSchemaForceCommand
	}
	return events.BeadsSchemaMigrationPendingPayload{
		DBSchema:     r.DBVersion,
		BinarySchema: r.BinaryVersion,
		Command:      command,
	}
}

// recordMigrationPendingEvent records one beads.schema.migration_pending event
// in the city's event log. The supervisor calls it once per transition into
// the pending class, never per re-check. Best-effort: a log that cannot be
// opened is a warning.
func recordMigrationPendingEvent(cityPath, cityName, msg string, stderr io.Writer) {
	payload, err := json.Marshal(migrationPendingEventPayload(msg))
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
