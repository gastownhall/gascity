package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/doltauth"
	"github.com/gastownhall/gascity/internal/doltpool"
	"github.com/gastownhall/gascity/internal/fsys"
)

// gc runs `bd migrate schema` only on a database it is bootstrapping (the bd
// pack's finish_bd_schema_migrations). The verb is bd's consent to a one-way
// schema change for every client of the database at once, and on any other
// database that consent is an operator's to give. gc leaves such a database
// at the schema it has and says so instead. gc start, the bead lifecycle a
// start or reload runs, and gc reload's reply each carry a notice for it, and
// gc doctor's bd-schema check lists it (bdSchemaDoctorCheck). All of them
// compare the database's migration cursors, read over SQL (for a proxied
// scope, through its live proxy, which gc never starts to read it), with the
// schema of the beads library linked into this binary. The pinned bd can
// differ from that library (an OSS city can pin any bd), so the notice also
// names what the pinned bd reports, and what bd itself says about a scope's
// schema, a warning on a run that succeeded or a refusal, becomes the scope's
// notice or is appended to its error (bd_schema_refusal.go). A rig whose database the pinned bd cannot open at all is
// left unserved rather than failing the city (bdSchemaUnservedError).

// bdSchemaScope is one bd scope on a Dolt server whose migration gc leaves to
// an operator: a direct scope whose database the bd pack's init adopts, or a
// proxied one bd serves through its own proxy.
type bdSchemaScope struct {
	// label names the scope to an operator: "city" or `rig "name"`.
	label string
	// root is the scope directory.
	root string
	// rig is the rig's name, empty for the city scope.
	rig string
	// proxied reports a scope bd serves through its proxied-server proxy. Its
	// cursors are read through the proxy's endpoint record, only while that
	// proxy is live (bdSchemaProxiedProbe); gc never starts a proxy to read a
	// schema. Its notice gives bd's forced, client-stopping steps
	// (migrateInstruction).
	proxied bool
	// teamServer reports a proxied scope whose database beads-team-server
	// owns (metadata dolt_team_server): the team server owns its schema and
	// bd only verifies it, so no client migration is named for it.
	teamServer bool
	// bdOwned reports a scope bd owns in direct (server) mode, the shape
	// `gc init --beads-transport direct` writes. gc reads its cursors
	// read-only at the endpoint bd's own binding names (readBdOwnedSchemaGap),
	// never at an endpoint of gc's.
	bdOwned bool
}

// bdSchemaGap is a bd scope whose database is not at the schema of the beads
// library linked into this binary.
type bdSchemaGap struct {
	scope bdSchemaScope
	// database and endpoint say which database it is and where it is served;
	// host, port and socket are the endpoint's parts, for a configured
	// migrate command.
	database string
	endpoint string
	host     string
	port     string
	socket   string
	// observed are the database's cursors as the linked library reads them,
	// and linked the library's own; realityNote, when not empty, says why the
	// ignored lane reads lower than the number on disk.
	observed    proxyendpoint.Cursors
	linked      proxyendpoint.Cursors
	realityNote string
	// direction is beads.ProxiedSkewDirBehind or beads.ProxiedSkewDirAhead,
	// for the first lane that differs, main before ignored.
	direction string
	// hasRemote reports that the database has a Dolt remote, which changes
	// what bd asks of the operator who migrates it (bd's #4259 gate).
	hasRemote bool
	// remoteUnknown reports that gc could not read whether the database has
	// a Dolt remote (the error path reads no dolt_remotes), so the steps
	// cover the case that it does.
	remoteUnknown bool
}

// behind reports whether the database is behind the linked library.
func (g bdSchemaGap) behind() bool {
	return g.direction == beads.ProxiedSkewDirBehind
}

// bdSchemaCursors renders a cursor pair the way operators write a schema:
// v<main>/<ignored>.
func bdSchemaCursors(c proxyendpoint.Cursors) string {
	return fmt.Sprintf("v%d/%d", c.Main, c.Ignored)
}

// bdSchemaCity is what a notice needs to know about the city a gap is in.
type bdSchemaCity struct {
	path string
	// allowBehind reports the city's beads.allow_schema_behind_migrate
	// opt-in, under which gc's own store open migrates a behind database
	// whose main cursor is at or above seriesFloor.
	allowBehind bool
	// seriesFloor is the linked beads series' floor cursor
	// (beads.SchemaCursorSeriesFloor): the opt-in never migrates a database
	// across a series (PHASE3 P3-03), so below it the notice gives the
	// operator's command instead.
	seriesFloor int
	// migrateCommand is the city's beads.migrate_command template, empty for
	// gc's default command.
	migrateCommand string
}

// newBdSchemaCity resolves what a notice needs to know about the city at
// cityPath from its config.
func newBdSchemaCity(cityPath string, cfg *config.City) bdSchemaCity {
	city := bdSchemaCity{
		path:        cityPath,
		allowBehind: cityAllowSchemaBehindMigrate(cityPath, cfg),
		seriesFloor: beads.SchemaCursorSeriesFloor,
	}
	if cfg != nil {
		city.migrateCommand = cfg.Beads.MigrateCommand
	}
	return city
}

// bdShellNote is what follows every migrate command. bd reads a server,
// port, database, user, mode, TLS setting, data directory and more from
// BEADS_DOLT_* variables ahead of the scope's own binding (and gc projects
// some of them, BEADS_DOLT_PORT among them, into agent sessions), so a
// migrate command run with any of them set may reach another database. The
// password selects nothing and is the one to keep.
func bdShellNote() string {
	return "(from a shell with no BEADS_DOLT_* variable set other than BEADS_DOLT_PASSWORD, and no BD_DOLT_SHARED_SERVER)"
}

// bdCredentialNote is what a notice for a direct scope adds after its steps:
// where the Dolt password comes from, since plain bd run in a rig directory
// does not read the city root's .beads/.env, where gc keeps it for a managed
// rig.
func (g bdSchemaGap) bdCredentialNote(city bdSchemaCity) string {
	return fmt.Sprintf(" If the Dolt server needs a password, export it as BEADS_DOLT_PASSWORD first: gc takes it from GC_DOLT_PASSWORD, or from %s for a managed rig, which plain bd in the rig directory does not read.",
		shellQuotePOSIXPath(filepath.Join(city.path, ".beads", ".env")))
}

// scopeBdCommand is `bd <verb>` run the way gc's default migrate command runs
// it: the pinned bd (or bd), from the scope directory, BEADS_DIR pinned to the
// scope, every path quoted for the shell.
func (g bdSchemaGap) scopeBdCommand(bdPath, verb string) string {
	bd := "bd"
	if strings.TrimSpace(bdPath) != "" {
		bd = shellQuotePOSIXPath(bdPath)
	}
	root := shellQuotePOSIXPath(g.scope.root)
	return fmt.Sprintf("cd %s && BEADS_DIR=%s/.beads %s %s", root, root, bd, verb)
}

// migrateInstruction is what the notice tells an operator to do once every
// client can take the new schema, step for step as the beads 1.4-to-1.5
// upgrade guide (gastownhall/beads#8967) gives it for the scope's topology.
//
// A proxied scope takes only the forced verb, because bd's front door
// refuses a bare `bd migrate schema` there (it promotes the schema under
// every library client of the proxy, gc's own among them): stop every client
// (`gc stop`), read first in case of a Dolt remote, migrate with --force,
// restart the clients (`gc start`), then publish where the database lives.
//
// A direct (server-mode) scope is never bracketed with gc stop and gc start:
// gc stop also stops gc's managed Dolt server, and gc pins bd's auto-start
// off, so nothing would be left to migrate. With no remote it is the plain
// verb, once. With a Dolt remote (or one gc cannot rule out) it is migrated
// from exactly one machine, and the bare verb is the look-first step itself,
// because a server-mode read such as `bd list` never runs the remote-migrate
// gate: it migrates, or prints the stop to follow, or refuses and names
// --force for the designated migrator; then publish with `bd dolt push`.
//
// A configured beads.migrate_command replaces only the migrate step.
func (g bdSchemaGap) migrateInstruction(city bdSchemaCity, bdPath string) string {
	if g.scope.proxied {
		cityArg := shellQuotePOSIXPath(city.path)
		return fmt.Sprintf("1. stop every client of the workspace, with `gc stop %s` (gc's controller, its native reads and its agents are clients of it); "+
			"2. if the database has a Dolt remote, run `%s` first, and if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing (an adopt stop means another clone already migrated and pushed that remote); "+
			"3. in the workspace (with a Dolt remote, on one clone of that remote only), run `%s` %s; "+
			"4. restart the clients, with `gc start %s`; "+
			"5. if the database has a Dolt remote, publish with `bd dolt push` from a workspace with direct access to the database: the proxied workspace refuses it. "+
			"Every other clone of that remote does not migrate: once the migrator has pushed, it takes the migrated database with `bd dolt pull` on the server host, from a workspace with direct access to the database, which adopts it",
			cityArg, g.scopeBdCommand(bdPath, "list"), g.migrateCommand(city, bdPath, true), bdShellNote(), cityArg)
	}
	plain := fmt.Sprintf("`%s` %s", g.migrateCommand(city, bdPath, false), bdShellNote())
	forced := fmt.Sprintf("`%s`", g.migrateCommand(city, bdPath, true))
	push := fmt.Sprintf("`%s`", g.scopeBdCommand(bdPath, "dolt push"))
	switch {
	case g.hasRemote:
		return fmt.Sprintf("it has a Dolt remote, so migrate it from exactly one machine, the designated migrator. "+bdOtherClonesNote+" On the designated migrator: 1. run %s there first (in server mode a read command such as `bd list` does not show the remote-migrate gate's stops); "+
			"if it prints an adopt, pull-first or forked-schema stop, follow that stop instead of forcing (an adopt stop means another clone already migrated and pushed that remote); "+
			"2. if it refuses and names --force for the designated migrator, run %s; 3. publish with %s",
			plain, forced, push)
	case g.remoteUnknown:
		return fmt.Sprintf("run %s, once, from one workspace. If the database has a Dolt remote, migrate it from exactly one machine: "+
			"if that prints an adopt, pull-first or forked-schema stop, follow that stop instead of forcing; "+
			"if it refuses and names --force for the designated migrator, run %s there, then publish with %s. "+bdOtherClonesNote,
			plain, forced, push)
	default:
		return fmt.Sprintf("run %s, once, from one workspace", plain)
	}
}

// bdOtherClonesNote is what a notice tells every clone of a remote-backed
// database other than its designated migrator, as bd's own remote stop does:
// it never migrates, and takes the migrated database by pulling it. From
// beads 1.5.0 (#8987) the new bd's `bd dolt pull` adopts it where the clone
// can fast-forward, and otherwise stops and says why; a clone still on its
// older bd pulls with that bd and upgrades afterwards, which always works.
const bdOtherClonesNote = "Every other clone of that remote does not migrate or force: once the migrator has pushed, it takes the migrated database with `bd dolt pull`. A clone still on its older bd pulls with that bd, then upgrades; on the new bd the pull adopts the migrated database where the clone can fast-forward, and otherwise stops and says why."

// teamServerInstruction is the notice's remedy for a team-server scope that
// is behind: the team server owns the schema and bd only verifies it, so no
// client migration applies.
func (g bdSchemaGap) teamServerInstruction() string {
	return fmt.Sprintf(" beads-team-server owns this database's schema and bd never migrates it, so there is no client-side step: the server's operator upgrades the database to %s (`bts migrate`).",
		bdSchemaCursors(g.linked))
}

// migrateCommand is the exact migrate step a notice names for the gap's
// database: the city's beads.migrate_command rendered for the database when
// it is set, else gc's default, the pinned bd's own `bd migrate schema` (bd's
// consent verb; bare `bd migrate` only reconciles metadata), run from the
// scope directory with BEADS_DIR pinned to the scope, so bd reads the scope's
// own store binding. force asks for the designated migrator's `--force`: the
// default command carries it, and a configured template gets it as {{.Force}}
// (a template that ignores {{.Force}} names the bare verb where bd wants the
// forced one). A configured template that does not render for this database
// (config load renders it for sample databases, so this is rare) falls back to
// the default command and says why.
func (g bdSchemaGap) migrateCommand(city bdSchemaCity, bdPath string, force bool) string {
	forceFlag := ""
	if force {
		forceFlag = "--force"
	}
	defaultCommand := g.scopeBdCommand(bdPath, strings.TrimSpace("migrate schema "+forceFlag))
	if city.migrateCommand == "" {
		return defaultCommand
	}
	bd := strings.TrimSpace(bdPath)
	if bd == "" {
		bd = "bd"
	}
	command, err := config.RenderBeadsMigrateCommand(city.migrateCommand, config.BeadsMigrateCommandData{
		City:     city.path,
		Rig:      g.scope.rig,
		ScopeDir: g.scope.root,
		BeadsDir: filepath.Join(g.scope.root, ".beads"),
		Database: g.database,
		Host:     g.host,
		Port:     g.port,
		Socket:   g.socket,
		Bd:       bd,
		Force:    forceFlag,
	})
	if err != nil {
		return fmt.Sprintf("%s (beads.migrate_command did not render: %v)", defaultCommand, err)
	}
	return command
}

// twoLaneCaution is the sentence every behind notice puts ahead of its
// command: bd records a schema in two migration lanes, and a migrator that
// moves only the main one leaves the database behind, where a bd may refuse
// to open it.
func (g bdSchemaGap) twoLaneCaution() string {
	return fmt.Sprintf(" The migrator must move both lanes, main and ignored, to %s: one that moves only the main lane leaves it behind, where a bd may refuse to open it. Afterwards gc doctor --check bd-schema reads both lanes.",
		bdSchemaCursors(g.linked))
}

// notice is the operator's line for the gap: what the database is at, what gc
// expects, why gc leaves it there, and what to do. bdVersion is what the
// pinned bd reports about itself, empty when it could not be read.
func (g bdSchemaGap) notice(city bdSchemaCity, bdPath, bdVersion string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "bd schema: %s database %q on %s is at schema %s (main/ignored migration lanes)",
		g.scope.label, g.database, g.endpoint, bdSchemaCursors(g.observed))
	if g.realityNote != "" {
		fmt.Fprintf(&b, " (%s)", g.realityNote)
	}
	relation := "behind"
	if !g.behind() {
		relation = "ahead of"
	}
	fmt.Fprintf(&b, ", %s %s, the schema of the beads library linked into gc", relation, bdSchemaCursors(g.linked))
	if v := strings.TrimSpace(bdVersion); v != "" {
		fmt.Fprintf(&b, " (the pinned bd reports %q)", v)
	}
	b.WriteString(".")
	if !g.behind() {
		fmt.Fprintf(&b, " gc's native store cannot open it, so gc reaches it through the pinned bd, which refuses it unless it knows %s: run a gc built on that schema, and a bd that knows it.",
			bdSchemaCursors(g.observed))
		return b.String()
	}
	if g.scope.teamServer {
		b.WriteString(g.teamServerInstruction())
		return b.String()
	}
	switch {
	case city.allowBehind && g.observed.Main < city.seriesFloor:
		fmt.Fprintf(&b, " beads.allow_schema_behind_migrate is on for this city, but it never migrates a database across a beads series, and this database is below the linked series' floor v%d, so gc leaves it at the schema it has: migrating changes the schema for every client of the database at once, and a bd built for the older schema then refuses it.", city.seriesFloor)
		b.WriteString(g.twoLaneCaution())
		fmt.Fprintf(&b, " Once every client of this database runs a bd that knows %s, an operator migrates it with a bd at that schema: %s", bdSchemaCursors(g.linked), g.migrateInstruction(city, bdPath))
	case city.allowBehind:
		b.WriteString(" beads.allow_schema_behind_migrate is on for this city, so gc's own store migrates it the next time it opens it; that setting is the operator's consent.")
		b.WriteString(g.twoLaneCaution())
		fmt.Fprintf(&b, " To migrate it first, once every client of this database runs a bd that knows %s: %s", bdSchemaCursors(g.linked), g.migrateInstruction(city, bdPath))
	default:
		b.WriteString(" gc migrates a database only while bootstrapping it: migrating changes the schema for every client of the database at once, and a bd built for the older schema then refuses it. Until it is migrated, the pinned bd may refuse it too.")
		b.WriteString(g.twoLaneCaution())
		fmt.Fprintf(&b, " Once every client of this database runs a bd that knows %s, an operator migrates it with a bd at that schema: %s", bdSchemaCursors(g.linked), g.migrateInstruction(city, bdPath))
	}
	b.WriteString(".")
	if !g.scope.proxied {
		b.WriteString(g.bdCredentialNote(city))
	}
	return b.String()
}

// bdSchemaScopesFor lists the city and each rig in rigs whose database the bd
// pack's init adopts on a Dolt server (bdSchemaScopeEligible).
// It also lists each one bd serves through its proxied-server proxy
// (bdSchemaProxiedScopeEligible), the default for a fresh scope: bd 1.5
// refuses to open a database it would have to migrate without an operator's
// consent, so a proxied scope needs the notice as much as a direct one.
func bdSchemaScopesFor(cityPath string, rigs []config.Rig) []bdSchemaScope {
	var scopes []bdSchemaScope
	add := func(scope bdSchemaScope) {
		switch {
		case bdSchemaScopeEligible(cityPath, scope.root):
			scopes = append(scopes, scope)
		case bdSchemaProxiedScopeEligible(cityPath, scope.root):
			scope.proxied = true
			scope.teamServer = scopeMetadataRecordsTeamServer(scope.root)
			scopes = append(scopes, scope)
		case bdSchemaProviderOwnedDirectScopeEligible(cityPath, scope.root):
			scope.bdOwned = true
			scopes = append(scopes, scope)
		}
	}
	add(bdSchemaScope{label: "city", root: cityPath})
	for _, rig := range rigs {
		add(bdSchemaScope{label: fmt.Sprintf("rig %q", rig.Name), root: rig.Path, rig: rig.Name})
	}
	return scopes
}

// bdSchemaScopeEligible reports whether root is a scope whose init runs the
// bd pack's adopt path against a Dolt server: a bd store-contract scope that
// is neither provider-owned, proxied, embedded, DoltLite nor bound to a store
// gc does not serve, in a city that does not reach its store through a hosted
// credential provider. No other kind of scope ever had the migration step;
// an embedded store, in particular, is bd's own to migrate or refuse. A
// predicate that cannot answer leaves the scope out: the notice is advisory,
// and the scope's own init and health checks report what broke.
func bdSchemaScopeEligible(cityPath, root string) bool {
	if strings.TrimSpace(root) == "" || !scopeUsesManagedBdStoreContract(cityPath, root) || cityUsesDoltliteBeadsBackend(cityPath) {
		return false
	}
	if owned, err := scopeProviderOwned(cityPath, root); err != nil || owned {
		return false
	}
	if skips, err := scopeSkipsManagedDoltForInit(cityPath, root); err != nil || skips {
		return false
	}
	if embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, root); err != nil || embedded {
		return false
	}
	if scopeUsesProxiedDoltMode(cityPath, root) {
		return false
	}
	if hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath); err != nil || hosted {
		return false
	}
	return true
}

// bdSchemaProxiedScopeEligible reports whether root is a bd store-contract
// scope bd serves through its proxied-server proxy on Dolt: not DoltLite, not
// embedded, not bound to a store gc does not serve (an opaque or
// library-extension binding, or bd's own direct-external one), and in a city
// that does not reach its store through a hosted credential provider. Such a
// scope is provider-owned, so bdSchemaScopeEligible leaves it out, but its
// database is a Dolt database bd migrates only with an operator's consent. As
// there, a predicate that cannot answer leaves the scope out.
func bdSchemaProxiedScopeEligible(cityPath, root string) bool {
	if strings.TrimSpace(root) == "" || !scopeUsesManagedBdStoreContract(cityPath, root) || cityUsesDoltliteBeadsBackend(cityPath) {
		return false
	}
	if skips, err := scopeSkipsManagedDoltForInit(cityPath, root); err != nil || skips {
		return false
	}
	if embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, root); err != nil || embedded {
		return false
	}
	if !scopeUsesProxiedDoltMode(cityPath, root) {
		return false
	}
	if hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath); err != nil || hosted {
		return false
	}
	return true
}

// bdSchemaProviderOwnedDirectScopeEligible reports whether root is a bd
// store-contract scope whose lifecycle bd owns in direct (server) mode, the
// shape `gc init --beads-transport direct` writes: provider-owned, so
// bdSchemaScopeEligible leaves it out, and not proxied, so the proxied lane
// does too. Its database is still a Dolt database bd migrates only with an
// operator's consent. gc reads it at the endpoint bd's binding names
// (bdSchemaScope.bdOwned).
func bdSchemaProviderOwnedDirectScopeEligible(cityPath, root string) bool {
	if strings.TrimSpace(root) == "" || !scopeUsesManagedBdStoreContract(cityPath, root) || cityUsesDoltliteBeadsBackend(cityPath) {
		return false
	}
	if owned, err := scopeProviderOwned(cityPath, root); err != nil || !owned {
		return false
	}
	if scopeUsesProxiedDoltMode(cityPath, root) {
		return false
	}
	if proxied, err := scopeBindingIsProviderOwnedProxied(root); err != nil || proxied {
		return false
	}
	if binding, err := scopeHasCompleteStorageBinding(scopeMetadataJSONPath(root)); err != nil || binding {
		return false
	}
	if embedded, err := scopeMetadataRecordsEmbeddedDolt(fsys.OSFS{}, root); err != nil || embedded {
		return false
	}
	if hosted, err := citySelectsHostedBeadsCredentialProvider(cityPath); err != nil || hosted {
		return false
	}
	return true
}

// scopeMetadataRecordsTeamServer reports whether the scope's bd metadata
// marks its database as owned by beads-team-server (dolt_team_server, which
// bd honors only in proxied-server mode). Metadata it cannot read is not.
func scopeMetadataRecordsTeamServer(scopeRoot string) bool {
	data, err := os.ReadFile(scopeMetadataJSONPath(scopeRoot))
	if err != nil {
		return false
	}
	var metadata struct {
		TeamServer bool `json:"dolt_team_server"`
	}
	return json.Unmarshal(data, &metadata) == nil && metadata.TeamServer
}

// bdSchemaProxiedProbe reads a proxied scope's migration cursors through the
// proxied lane's own probe, swapped by tests: it resolves the proxy root the
// way bd does, reads and liveness-checks the proxy's endpoint record, and
// spends one read-only session on the data port only when the record proves
// bd's live proxy for that root. It never starts, adopts or wakes a proxy,
// and never runs bd.
type bdSchemaProxiedProbe struct {
	root     func(scopeRoot string) (string, error)
	inspect  func(root string) proxyendpoint.Endpoint
	probe    func(ctx context.Context, ep proxyendpoint.Endpoint, database string) proxyendpoint.ProbeResult
	database func(cityPath, scopeRoot string) string
}

// liveBdSchemaProxiedProbe reads the real process table and proxy.
var liveBdSchemaProxiedProbe = bdSchemaProxiedProbe{
	root: proxyendpoint.ProviderRoot,
	inspect: func(root string) proxyendpoint.Endpoint {
		return proxyendpoint.Inspect(root, proxyendpoint.DefaultProcessTable())
	},
	probe:    proxyendpoint.ProbeEndpoint,
	database: proxiedScopeDatabase,
}

// read compares a proxied scope's cursors with the linked library's, the way
// readBdScopeSchemaGap does for a direct one. The database is the one the
// scope's metadata names (proxiedScopeDatabase, as the proxied opener
// resolves it), and the endpoint is the proxy's loopback listener. A proxy
// that is not live, that serves only bd's BDPROXY1 handshake, or that does not
// serve the probe is an error: the scope could not be read.
func (p bdSchemaProxiedProbe) read(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error) {
	database := p.database(cityPath, scope.root)
	if database == "" {
		return bdSchemaGap{}, false, errors.New("proxied scope: no database name resolves from its metadata")
	}
	root, err := p.root(scope.root)
	if err != nil {
		return bdSchemaGap{}, false, fmt.Errorf("proxied scope: resolving its proxy root: %w", err)
	}
	ep := p.inspect(root)
	if !ep.Verdict.Live() {
		reason := fmt.Sprintf("proxied scope: no live bd proxy (%s)", ep.Verdict)
		if ep.Err != nil {
			reason += ": " + ep.Err.Error()
		}
		return bdSchemaGap{}, false, errors.New(reason + "; gc does not start one to read its schema")
	}
	addr := fmt.Sprintf("%s:%d", proxyendpoint.Host, ep.Record.Port)
	result := p.probe(context.Background(), ep, database)
	if result.Outcome != proxyendpoint.ProbeServed {
		if errors.Is(result.Err, proxyendpoint.ErrDataAuthRequired) {
			return bdSchemaGap{}, false, fmt.Errorf("proxied scope: the bd proxy on %s serves only bd's own handshake, so gc cannot read its schema: %w", addr, result.Err)
		}
		reason := fmt.Sprintf("proxied scope: the bd proxy on %s did not serve the schema probe (%s)", addr, result.Outcome)
		if result.Err != nil {
			return bdSchemaGap{}, false, fmt.Errorf("%s: %w", reason, result.Err)
		}
		return bdSchemaGap{}, false, errors.New(reason)
	}
	target := contract.DoltConnectionTarget{Host: proxyendpoint.Host, Port: strconv.Itoa(ep.Record.Port), Database: database}
	gap, found := bdSchemaGapFromReport(scope, target, proxyendpoint.CursorReport{Cursors: result.Cursors, Reality: result.Reality, Head: result.Head})
	return gap, found, nil
}

// errBdSchemaBdOwnedDown is the read error for a scope bd owns in direct
// mode whose server is not up: bd's binding resolves to no live endpoint, or
// the endpoint refuses the connection. gc never starts that server to read a
// schema.
var errBdSchemaBdOwnedDown = errors.New("bd owns this scope's database in direct mode, and its server is not running, so gc could not read its schema")

// errBdSchemaBdOwnedUnread is the read error for a scope bd owns in direct
// mode whose server answered but did not let gc read the schema (it refused
// the credentials bd's binding gives, or a read failed).
var errBdSchemaBdOwnedUnread = errors.New("bd owns this scope's database in direct mode, and its server did not let gc read the schema")

// bdOwnedDial is what gc dials to read a bd-owned direct scope: the endpoint
// bd's binding names and the credentials bd itself would use for it.
type bdOwnedDial struct {
	host, port, socket string
	user, password     string
	database           string
}

// bdOwnedSchemaOpen opens the read connection pool for a bd-owned scope;
// swapped by tests, which answer the cursor reads without a server.
var bdOwnedSchemaOpen = openBdOwnedSchemaDB

// openBdOwnedSchemaDB is the production opener: it hands the dial's endpoint
// and bd's credentials to the shared pool, and nothing else.
func openBdOwnedSchemaDB(d bdOwnedDial) (*sql.DB, error) {
	if d.socket != "" {
		return bdOwnedPoolOpenSocket(d.socket, d.user, d.password, d.database)
	}
	return bdOwnedPoolOpen(d.host, d.port, d.user, d.password, d.database)
}

// bdOwnedPoolOpen and bdOwnedPoolOpenSocket are the pool the production
// opener hands a dial to; swapped by the test that pins what it hands over.
var (
	bdOwnedPoolOpen       = doltpool.Open
	bdOwnedPoolOpenSocket = doltpool.OpenSocket
)

// bdOwnedCredentials resolves the user and password bd itself would present
// to host:port for the scope at scopeRoot (beads release/1.5.0
// internal/configfile: GetDoltServerUser, ServerPasswordFor and
// LookupCredentialsPassword; cmd/bd loadBeadsEnvFile): the scope's own
// .beads/.env, then metadata.json's dolt_server_user, then "root" for the
// user; the scope's own .beads/.env, then the credentials-file section for
// exactly [host:port] (BEADS_CREDENTIALS_FILE, else the default path), then
// none for the password.
//
// It deliberately leaves out what gc holds for its own servers, GC_DOLT_USER,
// GC_DOLT_PASSWORD and the city root's .beads/.env: bd's binding may name a
// server that is not gc's, and gc's credentials must never be offered to it.
// It also leaves out the process's BEADS_DOLT_* variables, which bd reads
// from an operator's shell: gc's own process can carry another scope's
// projected values there.
func bdOwnedCredentials(scopeRoot, metadataUser, host string, port int) (string, string) {
	user := doltauth.ReadStoreLocalValue(scopeRoot, "BEADS_DOLT_SERVER_USER")
	if user == "" {
		user = strings.TrimSpace(metadataUser)
	}
	if user == "" {
		user = "root"
	}
	password := doltauth.ReadStoreLocalPassword(scopeRoot)
	if password == "" && strings.TrimSpace(host) != "" && port > 0 {
		path := strings.TrimSpace(os.Getenv("BEADS_CREDENTIALS_FILE"))
		if path == "" {
			path = doltauth.DefaultCredentialsPath()
		}
		if path != "" {
			password = doltauth.ReadCredentialsPassword(path, host, port)
		}
	}
	return user, password
}

// scopeMetadataServerUser reads metadata.json's dolt_server_user, the user
// bd's binding names for its server.
func scopeMetadataServerUser(scopeRoot string) string {
	data, err := os.ReadFile(scopeMetadataJSONPath(scopeRoot))
	if err != nil {
		return ""
	}
	var metadata struct {
		User string `json:"dolt_server_user"`
	}
	if json.Unmarshal(data, &metadata) != nil {
		return ""
	}
	return metadata.User
}

// bdOwnedConnectionRefused reports whether err is a failure to reach the
// server at all (a dial that failed), as opposed to a server that answered
// and refused (credentials) or failed a read.
func bdOwnedConnectionRefused(err error) bool {
	var opErr *net.OpError
	return errors.As(err, &opErr) && opErr.Op == "dial"
}

// readBdOwnedSchemaGap reads a bd-owned direct scope's cursors the way
// readBdScopeSchemaGap reads a gc-managed one, read-only, at the endpoint the
// connection contract resolves from bd's own binding: the live server bd
// recorded in the scope's .beads (dolt-server.pid and dolt-server.port), or
// the external server its metadata names. The credentials are the ones bd
// would use (bdOwnedCredentials). Nothing is written and nothing is started.
func readBdOwnedSchemaGap(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error) {
	target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scope.root)
	if err != nil {
		return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedDown, err)
	}
	if target.DoltMode == "proxied-server" {
		return bdSchemaGap{}, false, errBdSchemaNoEndpoint
	}
	d := bdOwnedDial{
		host:     strings.TrimSpace(target.Host),
		port:     strings.TrimSpace(target.Port),
		socket:   strings.TrimSpace(target.Socket),
		database: strings.TrimSpace(target.Database),
	}
	if d.socket == "" && (d.host == "" || d.port == "") {
		return bdSchemaGap{}, false, errBdSchemaBdOwnedDown
	}
	portNum, _ := strconv.Atoi(d.port)
	d.user, d.password = bdOwnedCredentials(scope.root, scopeMetadataServerUser(scope.root), d.host, portNum)
	db, err := bdOwnedSchemaOpen(d)
	if err != nil {
		return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedUnread, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), scopeDoltConnTimeout)
	defer cancel()
	conn, err := db.Conn(ctx)
	if err != nil {
		if bdOwnedConnectionRefused(err) {
			return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedDown, err)
		}
		return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedUnread, err)
	}
	defer conn.Close() //nolint:errcheck // best-effort release of a pooled handle
	report, err := proxyendpoint.ReadCursorReportOverConn(ctx, conn)
	if err != nil {
		if bdOwnedConnectionRefused(err) {
			return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedDown, err)
		}
		return bdSchemaGap{}, false, fmt.Errorf("%w: %w", errBdSchemaBdOwnedUnread, err)
	}
	gap, found := bdSchemaGapFromReport(scope, target, report)
	if found {
		gap.hasRemote = doltDatabaseHasRemote(ctx, conn)
	}
	return gap, found, nil
}

// errBdSchemaNoEndpoint is the read error for a scope whose database has no
// direct SQL endpoint to read: its scope config is not authoritative, or it
// turned out to be proxied.
var errBdSchemaNoEndpoint = errors.New("no direct Dolt endpoint resolves for this scope's database")

// readBdScopeSchemaGap reads scope's database cursors over SQL and compares
// them with the linked library's, the way the proxied lane's admission gate
// does (beads.CursorsMatchPinned, which reads the ignored lane as the library
// will). It returns found=false for a database at the library's schema, and
// an error when the database could not be read.
func readBdScopeSchemaGap(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error) {
	if scope.bdOwned {
		return readBdOwnedSchemaGap(cityPath, scope)
	}
	if scope.proxied {
		return liveBdSchemaProxiedProbe.read(cityPath, scope)
	}
	var (
		gap   bdSchemaGap
		found bool
	)
	read, err := withScopeDoltConn(cityPath, scope.root, func(ctx context.Context, conn *sql.Conn, target contract.DoltConnectionTarget) error {
		report, err := proxyendpoint.ReadCursorReportOverConn(ctx, conn)
		if err != nil {
			return err
		}
		gap, found = bdSchemaGapFromReport(scope, target, report)
		if found {
			gap.hasRemote = doltDatabaseHasRemote(ctx, conn)
		}
		return nil
	})
	if err != nil {
		return bdSchemaGap{}, false, err
	}
	if !read {
		return bdSchemaGap{}, false, errBdSchemaNoEndpoint
	}
	return gap, found, nil
}

// bdSchemaGapFromReport compares a database's cursor report with the linked
// library's cursors and returns the gap, found=false when there is none.
func bdSchemaGapFromReport(scope bdSchemaScope, target contract.DoltConnectionTarget, report proxyendpoint.CursorReport) (bdSchemaGap, bool) {
	match, _, direction := beads.CursorsMatchPinned(report.Cursors, report.Reality)
	if match {
		return bdSchemaGap{}, false
	}
	main, ignored := beads.PinnedSchemaCursors()
	gap := bdSchemaGap{
		scope:    scope,
		database: target.Database,
		endpoint: bdSchemaEndpoint(target),
		host:     strings.TrimSpace(target.Host),
		port:     strings.TrimSpace(target.Port),
		socket:   strings.TrimSpace(target.Socket),
		observed: proxyendpoint.Cursors{
			Main:    report.Cursors.Main,
			Ignored: report.Reality.EffectiveIgnored(report.Cursors.Ignored),
		},
		linked:    proxyendpoint.Cursors{Main: main, Ignored: ignored},
		direction: direction,
	}
	// Explain the ignored lane only where the library reads it lower than
	// the number on disk.
	if gap.observed.Ignored < report.Cursors.Ignored {
		gap.realityNote = report.Reality.String()
	}
	return gap, true
}

// bdSchemaEndpoint names where a target's database is served.
func bdSchemaEndpoint(target contract.DoltConnectionTarget) string {
	if socket := strings.TrimSpace(target.Socket); socket != "" {
		return socket
	}
	return strings.TrimSpace(target.Host) + ":" + strings.TrimSpace(target.Port)
}

// doltDatabaseHasRemote reports whether the connection's database has a Dolt
// remote. A query that fails reads as no remote: the notice then omits the
// remote note, and bd asks for --force itself when the database needs it.
func doltDatabaseHasRemote(ctx context.Context, conn *sql.Conn) bool {
	var n int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM dolt_remotes").Scan(&n); err != nil {
		return false
	}
	return n > 0
}

// bdVersionLine returns the first line `<bdPath> version` prints, empty when
// bdPath is empty or the command fails: the notice names what the pinned bd
// reports about itself only when it says. It is one bounded attempt with the
// init probes' first budget, not initRunVersion's retries: a notice must not
// hold up a start or a reload.
func bdVersionLine(bdPath string) string {
	if strings.TrimSpace(bdPath) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), initProbeAttemptTimeouts[0])
	defer cancel()
	cmd := initRunVersionCommandContext(ctx, bdPath, "version")
	cmd.WaitDelay = initProbeWaitDelay
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}

// bdSchemaReport is what a pass over a city's bd scopes found: the gaps, each
// one's notice in the same order, and the scopes whose database could not be
// read, for the callers that report those (gc doctor) rather than skip them
// (gc start and gc reload).
type bdSchemaReport struct {
	gaps       []bdSchemaGap
	notices    []string
	unreadable []bdSchemaUnreadable
	// bdClean are the scopes gc could not read whose last open by the
	// pinned bd said nothing about the schema. That says the pinned bd has
	// nothing pending there, not what schema the database is at, so they are
	// never counted as read at the linked library's schema.
	bdClean []bdSchemaCleanScope
}

// bdSchemaCleanScope is a proxied scope gc could not read whose last open by
// the pinned bd reported nothing pending, and when that was.
type bdSchemaCleanScope struct {
	scope    bdSchemaScope
	observed time.Time
}

// bdSchemaUnreadable is a scope whose database could not be read.
type bdSchemaUnreadable struct {
	label string
	scope bdSchemaScope
	err   error
}

// bdSchemaDeps are the reads behind a bd schema report, swapped by tests.
type bdSchemaDeps struct {
	read    func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
	binary  func(cityPath, scopeRoot string) string
	version func(bdPath string) string
	// observed returns what the pinned bd itself last said about the scope's
	// schema (observedBdSchemaRefusal): its message, or clean when its last
	// open of the database said nothing. Nil observed reads as nothing
	// observed.
	observed func(cityPath, scopeRoot, bdPath string) (*bdSchemaRefusal, time.Time)
}

// liveBdSchemaDeps reads real databases and runs the pinned bd.
var liveBdSchemaDeps = bdSchemaDeps{
	read:     readBdScopeSchemaGap,
	binary:   doctorScopeBdBinary,
	version:  bdVersionLine,
	observed: observedBdSchemaRefusal,
}

// collectBdSchemaReport reads every scope and renders each gap's notice,
// asking each distinct pinned bd for its version once.
func collectBdSchemaReport(city bdSchemaCity, scopes []bdSchemaScope, deps bdSchemaDeps) bdSchemaReport {
	var report bdSchemaReport
	versions := map[string]string{}
	for _, scope := range scopes {
		gap, found, err := deps.read(city.path, scope)
		if !found && deps.observed != nil {
			// The pinned bd can know a schema the linked library does not,
			// and can read a database gc cannot (a proxy that serves only
			// bd's own handshake). What it said about the scope's schema is
			// then the notice, and a database gc could not read that bd read
			// with nothing to say is reported as such (bdClean).
			bdPath := deps.binary(city.path, scope.root)
			refusal, cleanAt := deps.observed(city.path, scope.root, bdPath)
			if refusal != nil {
				report.notices = append(report.notices, refusal.notice(city, scope, bdPath))
				continue
			}
			// Only a proxied open runs bd's schema gate on a read: a
			// server-mode `bd ping` opens read-only without consulting it,
			// so its silence says nothing about a direct scope.
			if err != nil && !cleanAt.IsZero() && scope.proxied {
				report.bdClean = append(report.bdClean, bdSchemaCleanScope{scope: scope, observed: cleanAt})
				continue
			}
		}
		if err != nil {
			report.unreadable = append(report.unreadable, bdSchemaUnreadable{label: scope.label, scope: scope, err: err})
			continue
		}
		if !found {
			continue
		}
		bdPath := deps.binary(city.path, scope.root)
		version, asked := versions[bdPath]
		if !asked {
			version = deps.version(bdPath)
			versions[bdPath] = version
		}
		report.gaps = append(report.gaps, gap)
		report.notices = append(report.notices, gap.notice(city, bdPath, version))
	}
	return report
}

// bdSchemaNotices returns the notice for every bd scope of the city at
// cityPath (the city and cfg's rigs) whose database is not at the linked
// library's schema. Scopes whose database cannot be read are left out: gc
// doctor's bd-schema check names them. It returns nothing where gc runs no
// Dolt (GC_DOLT=skip).
func bdSchemaNotices(cityPath string, cfg *config.City) []string {
	if cfg == nil || gcDoltSkip() {
		return nil
	}
	scopes := bdSchemaScopesFor(cityPath, cfg.Rigs)
	if len(scopes) == 0 {
		return nil
	}
	return collectBdSchemaReport(newBdSchemaCity(cityPath, cfg), scopes, liveBdSchemaDeps).notices
}

// bdSchemaNoticesFor is where gc start, the boot lifecycle and gc reload get
// their notices, replaced by the tests that pin those call sites.
var bdSchemaNoticesFor = bdSchemaNotices

// writeBdSchemaNotices writes each notice on a line of its own after prefix.
func writeBdSchemaNotices(w io.Writer, prefix string, notices []string) {
	if w == nil {
		return
	}
	for _, notice := range notices {
		fmt.Fprintf(w, "%s%s\n", prefix, notice) //nolint:errcheck // best-effort operator notice
	}
}
