package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads/contract"
	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
)

// What the pinned bd says about a database's schema, read from its own
// output. gc's cursor read (bd_schema_gap.go) cannot see every database: a
// proxy that serves only bd's handshake is closed to it, and the pinned bd can
// know a newer schema than the beads library linked into gc. bd says so
// itself, on stderr: a read-only open warns and carries on where it can read
// the database (a provider-owned scope's `bd ping`, which exits 0) and refuses
// where it cannot, and a write or a migrate refuses. gc recognizes those
// messages here, in one table, and turns each into the scope's remedy, keeping
// bd's own text beside it so the two cannot drift.

// bdSchemaRefusalKind is what bd's message asks of an operator.
type bdSchemaRefusalKind int

const (
	// bdRefusalNone is output that says nothing about a pending migration.
	bdRefusalNone bdSchemaRefusalKind = iota
	// bdRefusalMigrate is a migration bd applies only with explicit
	// consent: bd's consent gate (MigrateConsentError), a schema-behind read
	// refusal, and the proxied front door's refusal of the bare
	// `bd migrate schema`.
	bdRefusalMigrate
	// bdRefusalShared is the shared-store gate's no-remote arm: a migration
	// bd applies only with explicit consent, on a database bd has found to
	// have no Dolt remote.
	bdRefusalShared
	// bdRefusalRemote is the remote-migrate gate's plain stop for a database
	// with a Dolt remote: one designated clone migrates and publishes.
	bdRefusalRemote
	// bdRefusalStop is a remote-migrate gate stop that must not be answered
	// with a migration: adopt, lossless adopt, forked schema, or a clone
	// behind its remote in data. bd's own text is the remedy.
	bdRefusalStop
	// bdRefusalServerOwned is a database whose schema a team or gateway
	// server owns: bd never migrates it, and no client step applies.
	bdRefusalServerOwned
	// bdRefusalAdopt is the stop for a remote another clone already
	// migrated (adopt, lossless adopt): a stop, like bdRefusalStop, whose
	// remote holds the migration this clone can take. Declared last because
	// kinds are stored by number in the observation record.
	bdRefusalAdopt
)

// isStop reports whether kind is a remote-migrate gate stop, which bd's own
// text answers and no migration does.
func (k bdSchemaRefusalKind) isStop() bool {
	return k == bdRefusalStop || k == bdRefusalAdopt
}

// bdSchemaRefusalMarker is one bd message: every fragment in all appears in
// it. The fragments are bd's own text, rendered by the linked library's
// exported error types in the tests (beads.MigrateConsentError,
// beads.RemoteMigrateGateError) wherever it exports them.
type bdSchemaRefusalMarker struct {
	all  []string
	kind bdSchemaRefusalKind
}

// bdSchemaRefusalMarkers is gc's one list of bd's schema-migration messages,
// first match wins: the stops before the plain remote stop whose first line
// a data-behind stop shares. gc-beads-bd.sh matches the remote-gate lines of
// it on its bootstrap path (TestGcBeadsBdRemoteGatePatternsAreGcMarkers pins
// that list to this one). A schema-skew error ("binary knows up to", a
// database ahead of bd) matches none of them.
var bdSchemaRefusalMarkers = []bdSchemaRefusalMarker{
	// RemoteMigrateGateError's data-behind body and note.
	{all: []string{"This clone is BEHIND the remote"}, kind: bdRefusalStop},
	{all: []string{"this clone is behind the remote in data commits"}, kind: bdRefusalStop},
	// RemoteMigrateGateError's adopt and adopt-ff decisions, then the rest of
	// its "refusing to migrate" family (fork-skew).
	{all: []string{"refusing to migrate a remote-backed database", "the remote is already migrated"}, kind: bdRefusalAdopt},
	{all: []string{"refusing to migrate a remote-backed database"}, kind: bdRefusalStop},
	// SchemaBehindError's gateway arm, and the team-server front door.
	{all: []string{"server owns this database's schema and bd never migrates it"}, kind: bdRefusalServerOwned},
	{all: []string{"the team server owns the schema"}, kind: bdRefusalServerOwned},
	// The team-server lane's own refusal of a behind schema (beads
	// uow/team_server_schema.go), which is not a SchemaBehindError.
	{all: []string{"the schema is managed by beads-team-server", "'bts migrate'"}, kind: bdRefusalServerOwned},
	// RemoteMigrateGateError's blunt remote-backed stop.
	{all: []string{"refusing to auto-apply ", " to a remote-backed database"}, kind: bdRefusalRemote},
	// RemoteMigrateGateError's shared-no-remote decision.
	{all: []string{"refusing to auto-apply ", " to a shared server database"}, kind: bdRefusalShared},
	// MigrateConsentError (Error and UserMessage).
	{all: []string{"bd no longer migrates a database without explicit consent"}, kind: bdRefusalMigrate},
	{all: []string{"bd no longer upgrades a database automatically"}, kind: bdRefusalMigrate},
	// SchemaBehindError.
	{all: []string{"bd does not migrate a database without explicit consent"}, kind: bdRefusalMigrate},
	// The proxied front door's migrateSchemaRefusal (cmd/bd).
	{all: []string{"migrate schema is not supported in proxied-server mode without --force"}, kind: bdRefusalMigrate},
}

// classifyBdSchemaOutput finds bd's schema-migration message in text: its
// kind, and the line it starts on (-1 for none).
func classifyBdSchemaOutput(text string) (bdSchemaRefusalKind, int) {
	for _, marker := range bdSchemaRefusalMarkers {
		matched := true
		for _, fragment := range marker.all {
			if !strings.Contains(text, fragment) {
				matched = false
				break
			}
		}
		if !matched {
			continue
		}
		first := len(text)
		for _, fragment := range marker.all {
			if i := strings.Index(text, fragment); i < first {
				first = i
			}
		}
		return marker.kind, strings.Count(text[:first], "\n")
	}
	return bdRefusalNone, -1
}

// bdSchemaRefusal is what bd said about one scope's schema: the kind of
// message and bd's own text, from the line it starts on.
type bdSchemaRefusal struct {
	kind bdSchemaRefusalKind
	text string
	// observed is when bd said it, zero for a message read from an error.
	observed time.Time
}

// parseBdSchemaRefusal reads bd's schema-migration message out of output,
// nil when there is none. The text is the line the message starts on; for a
// stop it runs to the end of the output, because the remedy is bd's own,
// printed under it, while for a migration gc's steps replace bd's.
func parseBdSchemaRefusal(output string) *bdSchemaRefusal {
	kind, line := classifyBdSchemaOutput(output)
	if kind == bdRefusalNone {
		return nil
	}
	lines := strings.Split(output, "\n")
	text := lines[line]
	if kind.isStop() {
		text = strings.Join(withoutBdConsentRecommendations(lines[line:]), "\n")
	}
	return &bdSchemaRefusal{kind: kind, text: strings.TrimSpace(text)}
}

// bdConsentRecommendations match the lines of bd's text that RECOMMEND a
// consent env var as the way past a refusal: MigrateConsentError's
// "Scripted/CI consent: BD_ALLOW_MIGRATE=1 bd <command>", the gate bodies'
// "(or BD_ALLOW_REMOTE_MIGRATE=1 bd migrate in scripted/CI use)" and
// "BD_ALLOW_REMOTE_MIGRATE=1 bd <cmd> in scripted/CI use)", and the
// unrecognized-value note's "use BD_ALLOW_REMOTE_MIGRATE=1 to unlock."
// (beads internal/storage/schema, migrate_consent.go and
// remote_migrate_gate.go). bd's warnings that name the same variable to
// warn against it, and its "was not recognized" diagnostics, are not
// recommendations and stay.
var bdConsentRecommendations = []*regexp.Regexp{
	regexp.MustCompile(`Scripted/CI consent:`),
	regexp.MustCompile(`BD_ALLOW_[A-Z_]+=1 bd .* in scripted/CI use\)`),
	bdConsentUnlockRecommendation,
}

// bdConsentUnlockRecommendation is the unrecognized-value note's second
// line, "use BD_ALLOW_REMOTE_MIGRATE=1 to unlock.", whose first line ends in
// a dash that leads into it.
var bdConsentUnlockRecommendation = regexp.MustCompile(`^\s*use BD_ALLOW_[A-Z_]+=1 to unlock\.\s*$`)

// withoutBdConsentRecommendations drops the lines of bd's text that
// recommend a consent env var (bdConsentRecommendations), keeping everything
// else verbatim. A notice, supervisor line or doctor detail quotes bd but
// never offers that route: like --force it skips the gate's stops, and gc
// names the explicit command instead. An error chain keeps bd's text whole;
// gc does not rewrite bd's errors.
func withoutBdConsentRecommendations(lines []string) []string {
	kept := lines[:0:0]
	for i, line := range lines {
		// bd's unrecognized-value note ends its first line with a dash that
		// leads into the recommendation on the next; with that line gone,
		// the note ends at the diagnostic instead.
		if i+1 < len(lines) && bdConsentUnlockRecommendation.MatchString(lines[i+1]) {
			line = strings.TrimSuffix(strings.TrimRight(line, " "), " —")
		}
		recommends := false
		for _, re := range bdConsentRecommendations {
			if re.MatchString(line) {
				recommends = true
				break
			}
		}
		if !recommends {
			kept = append(kept, line)
		}
	}
	return kept
}

// What the pinned bd last said about each scope's schema is kept per city in
// bdSchemaObservedFile: provider-owned ops record it from bd's stderr, a
// warning on an op that succeeded (noteBdSchemaOutput) or a refusal on one
// that failed (noteBdSchemaRefusal), in whichever process ran them (the
// supervisor, for a city it runs), and the notices gc start, the boot
// lifecycle, gc reload and gc doctor print read it back
// (observedBdSchemaRefusal). Reading it costs no bd run: the op that wrote it
// ran anyway.

// bdSchemaObservedFile is where a city keeps it, under its runtime directory.
func bdSchemaObservedFile(cityPath string) string {
	return filepath.Join(citylayout.RuntimeDataDir(cityPath), "bd-schema-observed.json")
}

// bdSchemaObservedEntry is one scope's record in bdSchemaObservedFile. It
// holds bd's message (never a DSN or a secret) and the identity of the bd
// that printed it, so a record a different bd left behind is not read as
// this one's.
type bdSchemaObservedEntry struct {
	Kind     bdSchemaRefusalKind `json:"kind"`
	Text     string              `json:"text"`
	Observed time.Time           `json:"observed"`
	Bd       string              `json:"bd"`
}

// bdSchemaObservedMu serializes this process's read-modify-write of a city's
// file. The write is atomic (WriteFileAtomic), so a reader in another process
// always sees a whole file. Two processes writing at once can lose one
// update; that heals on the next provider op that opens the database, which
// records what bd says again, so no lock is held across processes.
var bdSchemaObservedMu sync.Mutex

func readBdSchemaObserved(cityPath string) map[string]bdSchemaObservedEntry {
	entries := map[string]bdSchemaObservedEntry{}
	data, err := os.ReadFile(bdSchemaObservedFile(cityPath))
	if err != nil {
		return entries
	}
	if json.Unmarshal(data, &entries) != nil {
		return map[string]bdSchemaObservedEntry{}
	}
	return entries
}

// bdSchemaOpensDatabase are the provider-owned ops whose bd run opens the
// scope's database (a `bd ping`), so output with no schema message from one
// of them means bd no longer has anything to say about it.
var bdSchemaOpensDatabase = map[string]bool{
	"start": true, "ensure-ready": true, "health": true, "probe": true, "recover": true, "init": true,
}

// bdSchemaNow is the clock an observation is stamped with; swapped by tests.
var bdSchemaNow = time.Now

// bdIdentity names the bd binary at bdPath as it is on disk now: its
// resolved path, size and modification time. A bd replaced in place, the
// usual upgrade, gets a new identity even at the same path. Empty when
// bdPath does not resolve.
func bdIdentity(bdPath string) string {
	if strings.TrimSpace(bdPath) == "" {
		return ""
	}
	resolved, err := filepath.EvalSymlinks(bdPath)
	if err != nil {
		return ""
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%s@%d:%d", resolved, info.Size(), info.ModTime().UnixNano())
}

// noteBdSchemaOutput records what a provider-owned op's bd (bdPath) said on
// stderr about scopeRoot's schema, and, when an op that opens the database
// says nothing, that bd read it with nothing to say (an entry of kind
// bdRefusalNone). It writes the city's file only when that changes what the
// file says. A record is not cleared by a migration itself: it is replaced at
// the next provider op that opens the database (the restart a migration's
// steps end with). A city with no runtime directory yet records nothing.
func noteBdSchemaOutput(cityPath, scopeRoot, bdPath, op, stderr string) {
	recordBdSchemaObservation(cityPath, scopeRoot, bdPath, parseBdSchemaRefusal(stderr), bdSchemaOpensDatabase[op])
}

// noteBdSchemaRefusal records bd's schema message in the stderr of a
// provider-owned op that failed, as noteBdSchemaOutput records a warning on
// one that succeeded: a refusal is what bd said about the database too, and
// gc start, gc reload and gc doctor can name a scope gc cannot read only from
// this record (#10456). Output with no schema message leaves the record as it
// was: bd did not get to read the database, so its silence says nothing.
func noteBdSchemaRefusal(cityPath, scopeRoot, bdPath, stderr string) {
	recordBdSchemaObservation(cityPath, scopeRoot, bdPath, parseBdSchemaRefusal(stderr), false)
}

// recordBdSchemaObservation records refusal, bd's schema message about
// scopeRoot, in the city's file. With no message (nil) it records that bd
// opened the database with nothing to say, but only when opened says the op's
// bd opened it; otherwise it leaves the file alone.
func recordBdSchemaObservation(cityPath, scopeRoot, bdPath string, refusal *bdSchemaRefusal, opened bool) {
	if refusal == nil && !opened {
		return
	}
	bd := bdIdentity(bdPath)
	key := normalizePathForCompare(scopeRoot)
	bdSchemaObservedMu.Lock()
	defer bdSchemaObservedMu.Unlock()
	entries := readBdSchemaObserved(cityPath)
	old, had := entries[key]
	switch {
	case refusal != nil && had && old.Bd == bd && old.Kind == refusal.kind && old.Text == refusal.text:
		return
	case refusal != nil:
		entries[key] = bdSchemaObservedEntry{Kind: refusal.kind, Text: refusal.text, Observed: bdSchemaNow().UTC(), Bd: bd}
	case had && old.Bd == bd && old.Kind == bdRefusalNone:
		return
	default:
		entries[key] = bdSchemaObservedEntry{Kind: bdRefusalNone, Observed: bdSchemaNow().UTC(), Bd: bd}
	}
	data, err := json.MarshalIndent(entries, "", "  ")
	if err != nil {
		return
	}
	dir := filepath.Dir(bdSchemaObservedFile(cityPath))
	if _, err := os.Stat(dir); err != nil {
		return
	}
	_ = fsys.WriteFileAtomic(fsys.OSFS{}, bdSchemaObservedFile(cityPath), data, 0o600) //nolint:errcheck // best-effort observation
}

// observedBdSchemaRefusal returns what the pinned bd at bdPath last said
// about scopeRoot's schema in cityPath: its message, nil when it said none,
// and, when its last open of the database said nothing about the schema, the
// time of that open (zero otherwise). A record another bd left is ignored.
func observedBdSchemaRefusal(cityPath, scopeRoot, bdPath string) (*bdSchemaRefusal, time.Time) {
	bdSchemaObservedMu.Lock()
	defer bdSchemaObservedMu.Unlock()
	entry, ok := readBdSchemaObserved(cityPath)[normalizePathForCompare(scopeRoot)]
	switch {
	case !ok || entry.Bd != bdIdentity(bdPath):
		return nil, time.Time{}
	case entry.Kind == bdRefusalNone:
		return nil, entry.Observed
	default:
		return &bdSchemaRefusal{kind: entry.Kind, text: entry.Text, observed: entry.Observed}, time.Time{}
	}
}

// notice is the operator's line for a scope whose schema bd itself flagged:
// gc's scope-and-directory line with the remedy, then bd's message verbatim.
func (r *bdSchemaRefusal) notice(city bdSchemaCity, scope bdSchemaScope, bdPath string) string {
	when := ""
	if !r.observed.IsZero() {
		when = " at " + r.observed.Format(time.RFC3339)
	}
	line := bdSchemaRefusalLine(city, bdSchemaGap{scope: scope}, bdPath, r.kind, r.text) + " The pinned bd reported" + when + ": "
	if !strings.Contains(r.text, "\n") {
		return line + r.text
	}
	// A stop's remedy is bd's own multi-line body, kept as bd printed it.
	return line + "\n    " + strings.ReplaceAll(r.text, "\n", "\n    ")
}

// bdSchemaRefusalLine is gc's line for a scope whose database bd flagged:
// which scope and directory, and what to do for the kind of message, in the
// steps the scope's topology takes (migrateInstruction). A stop gets no
// migrate command, and a server-owned schema no client step. bdText is bd's
// message the line accompanies ("" when there is none); an adopt stop's line
// depends on the remedy it names (bdRecommendsBootstrap).
func bdSchemaRefusalLine(city bdSchemaCity, gap bdSchemaGap, bdPath string, kind bdSchemaRefusalKind, bdText string) string {
	scope := gap.scope
	head := fmt.Sprintf("bd schema: %s database (scope directory %s)", scope.label, shellQuotePOSIXPath(scope.root))
	switch {
	case kind == bdRefusalServerOwned || scope.teamServer:
		return head + " is behind the pinned bd's schema, and its server owns that schema: bd never migrates it, so there is no client-side step. The server's operator upgrades the database (`bts migrate` for a team server)."
	case kind == bdRefusalStop:
		return head + ": the pinned bd stopped before migrating it (adopt, pull first, or forked schema). Follow the stop bd printed; do not migrate or force a migration here."
	case kind == bdRefusalAdopt && !bdRecommendsBootstrap(bdText):
		// The remote already holds another clone's migration. From beads
		// 1.5.0-rc.3 (beads#9033, the backport of #9025) bd's adopt body names
		// the pull that adopts it, which is not always this bd's: bd decides
		// that from what it found. gc defers to that pull, and to where bd
		// says to run it (a proxied body names the server host itself),
		// without restating bd's condition.
		return head + ": the pinned bd stopped before migrating it, because another clone already migrated and pushed this database's remote. Do not migrate or force a migration here: adopt it with the pull bd's message names, run where bd's message says."
	case kind == bdRefusalAdopt:
		// The adopt body of a bd before 1.5.0-rc.3 (the 1.4.x pins, and a
		// 1.5.0-rc.2, whose command tree matches the pinned 1.5.1's) suggests
		// `bd bootstrap`, a re-clone that fails on the shared server every gc
		// scope is on, so gc names the pull instead: from beads 1.5.0 (#8987)
		// `bd dolt pull` adopts the migration.
		where := ""
		if scope.proxied {
			where = " on the server host, from a workspace with direct access to the database (the proxied workspace refuses the pull)"
		}
		return head + ": the pinned bd stopped before migrating it, because another clone already migrated and pushed this database's remote. Do not migrate or force a migration here: take that migration with `bd dolt pull`" + where + ", which adopts it (it fast-forwards a clone with nothing unpushed or uncommitted, and otherwise stops and says why). bd's suggested `bd bootstrap` re-clone fails on a shared server."
	}
	if !scope.proxied {
		switch {
		case kind == bdRefusalRemote:
			gap.hasRemote = true
		case kind == bdRefusalMigrate && !gap.hasRemote:
			gap.remoteUnknown = true
		}
	}
	line := fmt.Sprintf("%s waits for an operator's migration: the pinned bd migrates a database only with explicit consent, and gc migrates only a database it is bootstrapping. Once every client of this database runs that bd, an operator migrates it, moving both lanes, main and ignored: %s.",
		head, gap.migrateInstruction(city, bdPath))
	if !scope.proxied {
		line += gap.bdCredentialNote(city)
	}
	return line
}

// bdSchemaRefusalCityConfig loads the city's config for a remediation line,
// nil when it cannot; swapped by tests.
var bdSchemaRefusalCityConfig = func(cityPath string) *config.City {
	cfg, _, err := config.LoadWithIncludesOptions(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"), skipRevisionSnapshot)
	if err != nil {
		return nil
	}
	return cfg
}

// bdSchemaScopeForRoot resolves the scope at scopeRoot the way a notice names
// it: its label, its rig, and its topology.
func bdSchemaScopeForRoot(cityPath, scopeRoot string, cfg *config.City) bdSchemaScope {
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
	return scope
}

// bdSchemaRefusalRemediation is the remediation line for a failure carrying
// bd's schema message of kind for the scope at scopeRoot, resolved from the
// city's config and the scope's own files. gc never runs the command it names.
// bdText is the failure's text, which carries bd's message.
func bdSchemaRefusalRemediation(cityPath, scopeRoot string, kind bdSchemaRefusalKind, bdText string) string {
	cfg := bdSchemaRefusalCityConfig(cityPath)
	gap := bdSchemaGap{scope: bdSchemaScopeForRoot(cityPath, scopeRoot, cfg)}
	if target, err := contract.ResolveDoltConnectionTarget(fsys.OSFS{}, cityPath, scopeRoot); err == nil {
		gap.database = strings.TrimSpace(target.Database)
		gap.host = strings.TrimSpace(target.Host)
		gap.port = strings.TrimSpace(target.Port)
		gap.socket = strings.TrimSpace(target.Socket)
	}
	return bdSchemaRefusalLine(newBdSchemaCity(cityPath, cfg), gap, liveBdSchemaDeps.binary(cityPath, scopeRoot), kind, bdText)
}

// bdRecommendsBootstrap reports whether bd's message suggests `bd bootstrap`
// as the command to run, as the adopt stops of bd builds before 1.5.0-rc.3
// do: in the text body, a line that is exactly that command, indented under
// bd's guidance; in the --json block, a `remote_migrate_gate.options`
// commands element that is exactly that command. A line that only mentions
// bootstrap (rc.3's agent directive says "`bd bootstrap` never replaces an
// existing database") is not a suggestion.
func bdRecommendsBootstrap(bdText string) bool {
	for _, line := range strings.Split(bdText, "\n") {
		switch strings.TrimSpace(line) {
		case "bd bootstrap", `"bd bootstrap"`, `"bd bootstrap",`:
			return true
		}
	}
	return false
}

// bdSchemaRefusalError is a failure whose text carries bd's schema message,
// with the scope's remediation appended to bd's own text. It unwraps to the
// failure, so every caller that classifies it still can.
type bdSchemaRefusalError struct {
	err         error
	remediation string
	kind        bdSchemaRefusalKind
	serverOwned bool
}

func (e *bdSchemaRefusalError) Error() string { return e.err.Error() + "; " + e.remediation }

func (e *bdSchemaRefusalError) Unwrap() error { return e.err }

// unservedUntil is what the bead lifecycle says a rig refused this way waits
// for.
func (e *bdSchemaRefusalError) unservedUntil() string {
	switch {
	case e.serverOwned:
		return "until its server is upgraded"
	case e.kind.isStop():
		return "until the stop bd printed is followed"
	default:
		return "until its database is migrated"
	}
}

// withBdSchemaRefusalRemediation returns err with the scope's remediation
// appended when it carries bd's schema message, and err unchanged otherwise.
func withBdSchemaRefusalRemediation(cityPath, scopeRoot string, err error) error {
	if err == nil {
		return nil
	}
	var already *bdSchemaRefusalError
	if errors.As(err, &already) {
		return err
	}
	kind, _ := classifyBdSchemaOutput(err.Error())
	if kind == bdRefusalNone {
		return err
	}
	cfg := bdSchemaRefusalCityConfig(cityPath)
	scope := bdSchemaScopeForRoot(cityPath, scopeRoot, cfg)
	return &bdSchemaRefusalError{
		err:         err,
		remediation: bdSchemaRefusalRemediation(cityPath, scopeRoot, kind, err.Error()),
		kind:        kind,
		serverOwned: kind == bdRefusalServerOwned || scope.teamServer,
	}
}

// bdSchemaUnservedError is a scope whose init succeeded but whose database
// the pinned bd could not open afterwards, while the database's schema is not
// the linked library's or bd said why. gc migrates only a database it is
// bootstrapping, so such a database stays as it is until an operator acts.
// The bead lifecycle leaves a rig in that state unserved, as it leaves any
// rig whose store will not open, rather than failing the whole city for it.
type bdSchemaUnservedError struct {
	err error
	// refusal, when set, is bd's own message turned into the scope's
	// remediation (withBdSchemaRefusalRemediation).
	refusal *bdSchemaRefusalError
}

func (e *bdSchemaUnservedError) Error() string {
	if e.refusal != nil {
		return fmt.Sprintf("waiting for initialized bead scope readiness: %v", e.refusal)
	}
	return fmt.Sprintf("waiting for initialized bead scope readiness: %v (the database is not at the schema of the beads library linked into gc; gc doctor's bd-schema check names the command that migrates it)", e.err)
}

func (e *bdSchemaUnservedError) Unwrap() error { return e.err }

// unservedUntil is what the bead lifecycle says a rig refused this way waits
// for.
func (e *bdSchemaUnservedError) unservedUntil() string {
	if e.refusal != nil {
		return e.refusal.unservedUntil()
	}
	return "until its database is migrated"
}

// scopeReadinessError wraps the failure of a scope's post-init readiness
// wait. It is a bdSchemaUnservedError when the scope's database reads as not
// at the linked library's schema, the likely reason the pinned bd refused it,
// or when the failure carries bd's own schema message, which then names the
// scope's remediation; and a plain error otherwise, including when the
// database cannot be read.
func scopeReadinessError(cityPath, dir string, err error) error {
	if _, found, readErr := liveBdSchemaDeps.read(cityPath, bdSchemaScope{root: dir}); readErr == nil && found {
		return &bdSchemaUnservedError{err: err}
	}
	var refusal *bdSchemaRefusalError
	if errors.As(withBdSchemaRefusalRemediation(cityPath, dir, err), &refusal) {
		return &bdSchemaUnservedError{err: err, refusal: refusal}
	}
	return fmt.Errorf("waiting for initialized bead scope readiness: %w", err)
}

// bdSchemaUnservedUntil reports whether err leaves a rig unserved for its
// schema, and what the rig then waits for.
func bdSchemaUnservedUntil(err error) (string, bool) {
	var unserved *bdSchemaUnservedError
	if errors.As(err, &unserved) {
		return unserved.unservedUntil(), true
	}
	var refusal *bdSchemaRefusalError
	if errors.As(err, &refusal) {
		return refusal.unservedUntil(), true
	}
	return "", false
}
