package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
	"github.com/gastownhall/gascity/internal/config"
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
// schema of the beads library linked into this binary. Where nothing could be
// read, bd's own refusal to migrate without consent names the scope and its
// command instead (withBdMigrateConsentRemediation). The pinned bd can differ from
// that library (an OSS city can pin any bd), so the notice also names what the
// pinned bd reports. A rig whose database the pinned bd cannot open at all is
// left unserved rather than failing the city (bdSchemaUnservedError).

// bdSchemaScope is one bd scope whose database the bd pack's init adopts on a
// Dolt server: the only kind of database whose migration init used to run on
// every start and now leaves to an operator.
type bdSchemaScope struct {
	// label names the scope to an operator: "city" or `rig "name"`.
	label string
	// root is the scope directory.
	root string
	// rig is the rig's name, empty for the city scope.
	rig string
	// proxied reports a scope bd serves through its proxied-server proxy. Its
	// cursors are read through the proxy's own endpoint record, and only
	// while that proxy is live (bdSchemaProxiedProbe): gc never starts a
	// proxy to read a schema. bd refuses a bare `bd migrate schema` there,
	// because the migration changes the schema under every library client of
	// the proxy, gc's own among them, so its notice brackets a forced
	// migration with gc stop and gc start.
	proxied bool
	// teamServer reports a proxied scope whose database beads-team-server
	// owns (metadata dolt_team_server): the team server owns its schema and
	// bd only verifies it, so no client migration is named for it.
	teamServer bool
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

// defaultMigrateCommand is gc's default command for migrating the gap's
// database: the pinned bd itself, run from the scope directory with BEADS_DIR
// pinned to the scope, so bd reads the scope's own store binding. It is bd's
// consent verb, `bd migrate schema` (bare `bd migrate` only reconciles
// metadata). bd also takes a server from BEADS_DOLT_* variables, which the
// notice says to leave unset.
//
// Where bd needs the forced flow (forcedMigrate) it carries --force, and
// migrateInstruction's steps around it arrange what --force asserts.
func (g bdSchemaGap) defaultMigrateCommand(bdPath string) string {
	command := g.scopeBdCommand(bdPath, "migrate schema")
	if g.forcedMigrate() {
		command += " --force"
	}
	return command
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

// forcedMigrate reports whether bd takes this database's migration only as
// `bd migrate schema --force`, with its clients stopped: on a proxied scope,
// where bd's front door refuses the bare verb (proxy.migrate.unsupported)
// because it changes the schema under every library client of the proxy, and
// on a database with a Dolt remote, where bd's remote-migrate gate takes only
// the designated migrator's --force (beads
// internal/storage/schema/remote_migrate_gate.go, SharedConsentCommandForced).
func (g bdSchemaGap) forcedMigrate() bool {
	return g.scope.proxied || g.hasRemote
}

// migrateInstruction is what the notice tells an operator to do once every
// client can take the new schema. Where bd takes the plain verb it is the
// migrate command alone. Where it needs the forced flow (forcedMigrate) it is
// bd's own steps, in the order the beads 1.4-to-1.5 upgrade guide gives them:
// stop every client (gc's controller, its native reads and its agents are
// clients of the database), run a read first when the database has or may
// have a Dolt remote (bd's proxied front door cannot tell, so it says so
// unconditionally, and so does gc), migrate with --force on one clone per
// remote, publish it with `bd dolt push` where there is (or may be) a
// remote, from a workspace with direct access to the database, and restart
// the clients. A configured beads.migrate_command
// replaces only the migrate step.
func (g bdSchemaGap) migrateInstruction(city bdSchemaCity, bdPath string) string {
	command := g.migrateCommand(city, bdPath)
	if !g.forcedMigrate() {
		return command
	}
	cityArg := shellQuotePOSIXPath(city.path)
	read := g.scopeBdCommand(bdPath, "list")
	var b strings.Builder
	fmt.Fprintf(&b, "1. stop every client of the database, with `gc stop %s` (gc's controller, its native reads and its agents are among them); ", cityArg)
	if g.hasRemote {
		fmt.Fprintf(&b, "2. it has a Dolt remote, so run `%s` first, and if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing; ", read)
	} else {
		fmt.Fprintf(&b, "2. if the database has a Dolt remote, run `%s` first, and if it prints a stop (adopt, pull first, or forked schema), follow it instead of forcing; ", read)
	}
	fmt.Fprintf(&b, "3. in the scope, on one clone per remote, run %s; ", command)
	push := g.scopeBdCommand(bdPath, "dolt push")
	switch {
	case g.scope.proxied:
		// bd's proxied front door refuses `bd dolt push`, so the publish runs
		// from a workspace with direct access to the database, as bd's own
		// remote-backed warning says.
		b.WriteString("4. if this database has a Dolt remote, publish the migrated schema with `bd dolt push` from a workspace with direct access to the database (this proxied-server workspace refuses it), so the other clones see it; ")
	default:
		fmt.Fprintf(&b, "4. publish the migrated schema with `%s`, so the other clones see it; ", push)
	}
	fmt.Fprintf(&b, "5. restart the clients, with `gc start %s`", cityArg)
	return b.String()
}

// teamServerInstruction is the notice's remedy for a team-server scope that
// is behind: the team server owns the schema and bd only verifies it, so no
// client migration applies.
func (g bdSchemaGap) teamServerInstruction() string {
	return fmt.Sprintf(" beads-team-server owns this database's schema and bd only verifies it, so no client migrates it: the store's server must be upgraded to %s.",
		bdSchemaCursors(g.linked))
}

// migrateCommand is the exact command the notice names for migrating the
// gap's database, followed by what an operator needs to know to run it: the
// city's beads.migrate_command rendered for the database when it is set, else
// gc's default command. A configured command almost always runs bd itself,
// which takes a server and database from BEADS_DOLT_* variables over the
// scope's own, so it carries the same shell note as the default.
// A configured template that does not render for this database (config load
// renders it for sample databases, so this is rare) falls back to the default
// command and says why.
func (g bdSchemaGap) migrateCommand(city bdSchemaCity, bdPath string) string {
	if city.migrateCommand == "" {
		return g.defaultMigrateCommand(bdPath) + " (from a shell with no BEADS_DOLT_* variables set)"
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
	})
	if err != nil {
		fallback := city
		fallback.migrateCommand = ""
		return fmt.Sprintf("%s (beads.migrate_command did not render: %v)", g.migrateCommand(fallback, bdPath), err)
	}
	return command + " (from a shell with no other BEADS_DOLT_* variables set)"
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
}

// bdSchemaUnreadable is a scope whose database could not be read.
type bdSchemaUnreadable struct {
	label string
	err   error
}

// bdSchemaDeps are the reads behind a bd schema report, swapped by tests.
type bdSchemaDeps struct {
	read    func(cityPath string, scope bdSchemaScope) (bdSchemaGap, bool, error)
	binary  func(cityPath, scopeRoot string) string
	version func(bdPath string) string
}

// liveBdSchemaDeps reads real databases and runs the pinned bd.
var liveBdSchemaDeps = bdSchemaDeps{
	read:    readBdScopeSchemaGap,
	binary:  doctorScopeBdBinary,
	version: bdVersionLine,
}

// collectBdSchemaReport reads every scope and renders each gap's notice,
// asking each distinct pinned bd for its version once.
func collectBdSchemaReport(city bdSchemaCity, scopes []bdSchemaScope, deps bdSchemaDeps) bdSchemaReport {
	var report bdSchemaReport
	versions := map[string]string{}
	for _, scope := range scopes {
		gap, found, err := deps.read(city.path, scope)
		if err != nil {
			report.unreadable = append(report.unreadable, bdSchemaUnreadable{label: scope.label, err: err})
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

// bdSchemaUnservedError is a scope whose init succeeded but whose database
// the pinned bd could not open afterwards, while the database's schema is not
// the linked library's. gc migrates only a database it is bootstrapping, so
// such a database stays as it is until an operator migrates it. The bead
// lifecycle leaves a rig in that state unserved, as it leaves any rig whose
// store will not open, rather than failing the whole city for it.
type bdSchemaUnservedError struct {
	err error
	// remediation, when not empty, is the line bdMigrateConsentRemediation
	// built from the pinned bd's own refusal, naming the command itself.
	remediation string
}

func (e *bdSchemaUnservedError) Error() string {
	if e.remediation != "" {
		return fmt.Sprintf("waiting for initialized bead scope readiness: %v; %s", e.err, e.remediation)
	}
	return fmt.Sprintf("waiting for initialized bead scope readiness: %v (the database is not at the schema of the beads library linked into gc; gc doctor's bd-schema check names the command that migrates it)", e.err)
}

func (e *bdSchemaUnservedError) Unwrap() error { return e.err }

// scopeReadinessError wraps the failure of a scope's post-init readiness
// wait. It is a bdSchemaUnservedError when the scope's database reads as not
// at the linked library's schema, the likely reason the pinned bd refused it,
// and a plain error otherwise, including when the database cannot be read.
//
// When the database cannot be read, the pinned bd's own refusal still says
// it: a bd that refuses to migrate without consent (bdMigrateConsentRefused)
// refused the database for its schema, so the error is a bdSchemaUnservedError
// carrying the command that migrates it.
func scopeReadinessError(cityPath, dir string, err error) error {
	if _, found, readErr := liveBdSchemaDeps.read(cityPath, bdSchemaScope{root: dir}); readErr == nil && found {
		return &bdSchemaUnservedError{err: err}
	}
	if bdMigrateConsentRefused(err) {
		return &bdSchemaUnservedError{err: err, remediation: bdMigrateConsentRemediation(cityPath, dir)}
	}
	return fmt.Errorf("waiting for initialized bead scope readiness: %w", err)
}

// bdMigrateConsentRefusalMarkers are the phrases bd prints when it refuses to
// migrate a database without an operator's explicit consent: its refusal to
// open a database whose schema it would have to migrate (beads 1.5 and later,
// internal/storage/schema/migrate_consent.go: MigrateConsentError and its
// UserMessage), and its front door's refusal of a bare `bd migrate schema` on
// a proxied workspace (cmd/bd/capability_registry.go: proxy.migrate.unsupported,
// migrateSchemaRefusal). A refusal fails the open, so a gc that reads none of
// the database's cursors still knows from it what the operator has to run.
// gc keeps bd's text verbatim beside its own line, so the two cannot drift.
var bdMigrateConsentRefusalMarkers = []string{
	"no longer migrates a database without explicit consent",
	"no longer upgrades a database automatically",
	"proxy.migrate.unsupported",
	"migrate schema is not supported in proxied-server mode without --force",
}

// bdMigrateConsentRefused reports whether err carries bd's refusal to migrate
// a database without an operator's consent.
func bdMigrateConsentRefused(err error) bool {
	if err == nil {
		return false
	}
	text := strings.ToLower(err.Error())
	for _, marker := range bdMigrateConsentRefusalMarkers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// bdMigrateConsentCityConfig loads the city's config for a consent
// remediation line, nil when it cannot; swapped by tests.
var bdMigrateConsentCityConfig = func(cityPath string) *config.City {
	cfg, _, err := config.LoadWithIncludesOptions(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"), skipRevisionSnapshot)
	if err != nil {
		return nil
	}
	return cfg
}

// bdMigrateConsentRemediation is the operator's line for a scope whose
// database the pinned bd refused to migrate without consent: which scope it
// is and the command that migrates it, the same command a schema notice names
// (honoring beads.migrate_command). gc never runs it.
func bdMigrateConsentRemediation(cityPath, scopeRoot string) string {
	cfg := bdMigrateConsentCityConfig(cityPath)
	city := newBdSchemaCity(cityPath, cfg)
	scope := bdSchemaScope{label: "city", root: cityPath}
	if !samePath(cityPath, scopeRoot) {
		scope = bdSchemaScope{label: fmt.Sprintf("scope %q", scopeRoot), root: scopeRoot}
		var rigs []config.Rig
		if cfg != nil {
			rigs = cfg.Rigs
		}
		if name, ok := rigNameForScopeDir(cityPath, scopeRoot, rigs); ok {
			scope.label, scope.rig = fmt.Sprintf("rig %q", name), name
		}
	}
	if proxied, err := scopeBindingIsProviderOwnedProxied(scopeRoot); (err == nil && proxied) || scopeUsesProxiedDoltMode(cityPath, scopeRoot) {
		scope.proxied = true
		scope.teamServer = scopeMetadataRecordsTeamServer(scopeRoot)
	}
	if scope.teamServer {
		return fmt.Sprintf("bd schema: %s database (scope directory %s) was refused by the pinned bd: beads-team-server owns its schema and bd only verifies it, so no client migrates it; the store's server must be upgraded.",
			scope.label, shellQuotePOSIXPath(scopeRoot))
	}
	gap := bdSchemaGap{scope: scope}
	if target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot); err == nil {
		gap.database = strings.TrimSpace(target.Database)
		gap.host = strings.TrimSpace(target.Host)
		gap.port = strings.TrimSpace(target.Port)
		gap.socket = strings.TrimSpace(target.Socket)
	}
	return fmt.Sprintf("bd schema: %s database (scope directory %s) needs an operator's migration: the pinned bd refuses to migrate a database without explicit consent, and gc migrates only a database it is bootstrapping. Once every client of this database runs a bd that knows the new schema, an operator migrates it, moving both lanes, main and ignored: %s",
		scope.label, shellQuotePOSIXPath(scopeRoot), gap.migrateInstruction(city, liveBdSchemaDeps.binary(cityPath, scopeRoot)))
}

// bdMigrateConsentError is a failure whose text carries bd's refusal to
// migrate without consent, with the remediation appended to bd's own text.
// It unwraps to the failure, so every caller that classifies it still can.
type bdMigrateConsentError struct {
	err         error
	remediation string
}

func (e *bdMigrateConsentError) Error() string { return e.err.Error() + "; " + e.remediation }

func (e *bdMigrateConsentError) Unwrap() error { return e.err }

// withBdMigrateConsentRemediation returns err with the scope's remediation
// appended when it carries bd's consent refusal, and err unchanged otherwise.
func withBdMigrateConsentRemediation(cityPath, scopeRoot string, err error) error {
	if !bdMigrateConsentRefused(err) {
		return err
	}
	var already *bdMigrateConsentError
	if errors.As(err, &already) {
		return err
	}
	return &bdMigrateConsentError{err: err, remediation: bdMigrateConsentRemediation(cityPath, scopeRoot)}
}
