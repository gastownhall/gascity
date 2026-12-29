package beads_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/beadstest"
	"github.com/gastownhall/gascity/internal/beads/proxyendpoint"
)

// The two migration directories beads embeds, and the suffix its own loader
// counts. Down migrations sit beside the up ones and are not versions the
// library would apply, so counting them would report a cursor no database ever
// reaches.
const (
	mainMigrationsDir    = "internal/storage/schema/migrations"
	ignoredMigrationsDir = "internal/storage/schema/migrations/ignored"
	migrationSuffix      = ".up.sql"
)

// TestSchemaCursorsMatchPinnedBeads is the whole reason the constants are
// allowed to exist.
//
// A constant that is only ever compared against itself proves nothing: gc would
// keep reporting "cursors equal, native open permitted" against a library that
// had moved on, and the first sign would be a migration the library ran on
// somebody's shared database. So the constants are compared against the pinned
// module's own migration directories, resolved out of the go module cache,
// which is the same source beads' schema.LatestVersion() reads from its
// embedded FS.
func TestSchemaCursorsMatchPinnedBeads(t *testing.T) {
	moduleDir := beadstest.PinnedBeadsModuleDir(t)
	version := beadstest.PinnedBeadsVersion(t)

	cases := []struct {
		lane string
		dir  string
		want int
	}{
		{lane: "main", dir: mainMigrationsDir, want: beads.SchemaCursorMain},
		{lane: "ignored", dir: ignoredMigrationsDir, want: beads.SchemaCursorIgnored},
	}

	for _, tc := range cases {
		t.Run(tc.lane, func(t *testing.T) {
			got := latestMigration(t, filepath.Join(moduleDir, filepath.FromSlash(tc.dir)))
			if got != tc.want {
				t.Fatalf("beads %s has %s lane at migration %d, but this build pins %d.\n"+
					"Update the constant in internal/beads/schema_cursor.go to %d and re-read the new "+
					"migrations: gc refuses a native open unless a database is at exactly these cursors, "+
					"so a stale pin either refuses every healthy scope or admits one the library would migrate.",
					version, tc.lane, got, tc.want, got)
			}
		})
	}
}

// TestSchemaCursorSeriesFloorMatchesPinnedSeries ties the linked series and
// its floor cursor to go.mod (PHASE3 P3-03). beads.allow_schema_behind_migrate
// never crosses a series, and the floor is what decides "across": a stale
// floor after a series bump would let the opt-in migrate a previous-series
// store one-way inside gc. So a pin whose major.minor is not
// SchemaCursorSeries fails until both constants are restated, and while go.mod
// pins a .0 release the floor must be that release's main cursor, which is
// SchemaCursorMain. (Under a patch pin the floor cannot be read from the
// module cache, which holds only the pinned release; it was restated by hand
// at the series bump this test forced.) A pseudo-version pin is read as the
// release deps.env BD_CURRENT_VERSION names (linkedBeadsRelease).
func TestSchemaCursorSeriesFloorMatchesPinnedSeries(t *testing.T) {
	version := linkedBeadsRelease(t)
	major, minor, patch, ok := splitBeadsRelease(version)
	if !ok {
		t.Fatalf("go.mod pins beads %q, which is not a vMAJOR.MINOR.PATCH release; the series floor cannot be checked", version)
	}
	if series := major + "." + minor; series != beads.SchemaCursorSeries {
		t.Fatalf("go.mod pins beads %s, series %s, but internal/beads/schema_cursor.go states SchemaCursorSeries %q.\n"+
			"Restate SchemaCursorSeries as %q and SchemaCursorSeriesFloor as the main cursor of beads v%s.0: "+
			"the floor is what keeps beads.allow_schema_behind_migrate from migrating a store across a series.",
			version, series, beads.SchemaCursorSeries, series, series)
	}
	if beads.SchemaCursorSeriesFloor <= 0 || beads.SchemaCursorSeriesFloor > beads.SchemaCursorMain {
		t.Fatalf("SchemaCursorSeriesFloor = %d, want 1..SchemaCursorMain (%d)", beads.SchemaCursorSeriesFloor, beads.SchemaCursorMain)
	}
	if patch == "0" && beads.SchemaCursorSeriesFloor != beads.SchemaCursorMain {
		t.Fatalf("go.mod pins beads %s, a .0 release, so SchemaCursorSeriesFloor (%d) must equal its main cursor SchemaCursorMain (%d)",
			version, beads.SchemaCursorSeriesFloor, beads.SchemaCursorMain)
	}
}

// beadsPseudoVersionRE matches a Go pseudo-version's timestamp-and-commit
// tail, the same shape scripts/bd_version_pin_test.go reads.
var beadsPseudoVersionRE = regexp.MustCompile(`\d{14}-[0-9a-f]{12}$`)

// linkedBeadsRelease is the beads release go.mod links: its pin, or, when the
// pin is a pseudo-version (an untagged commit of a beads release branch),
// deps.env BD_CURRENT_VERSION. A pseudo-version's base is the last tag the
// commit can reach, which on a release branch cut from beads main is an older
// series than the one the branch releases (release/1.5.0 pseudo-versions read
// v1.3.1-0...), so the pin cannot name its own series. BD_CURRENT_VERSION
// does: scripts/bd_version_pin_test.go ties BD_CURRENT_REF to the
// pseudo-version's commit and reads the bd range's ceiling the same way.
func linkedBeadsRelease(t *testing.T) string {
	t.Helper()
	pin := beadstest.PinnedBeadsVersion(t)
	if !beadsPseudoVersionRE.MatchString(pin) {
		return pin
	}
	data, err := os.ReadFile(filepath.Join(beadstest.RepositoryRoot(t), "deps.env"))
	if err != nil {
		t.Fatalf("go.mod pins beads to the pseudo-version %s, whose series only deps.env BD_CURRENT_VERSION names: %v", pin, err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "BD_CURRENT_VERSION="); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	t.Fatalf("go.mod pins beads to the pseudo-version %s, but deps.env sets no BD_CURRENT_VERSION to name its series", pin)
	return ""
}

// splitBeadsRelease splits a "vMAJOR.MINOR.PATCH[-pre]" module version.
func splitBeadsRelease(version string) (major, minor, patch string, ok bool) {
	core, _, _ := strings.Cut(strings.TrimPrefix(version, "v"), "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return "", "", "", false
	}
	for _, p := range parts {
		if _, err := strconv.Atoi(p); err != nil {
			return "", "", "", false
		}
	}
	return parts[0], parts[1], parts[2], true
}

// TestIgnoredSentinelsMatchPinnedBeads is the sentinel half of the cursor drift
// pin, and it is STRUCTURAL over the library's sentinel set (council pr2 D-F4).
//
// The floors and the sentinel names are the LIBRARY's, restated here because
// beads exports none of them. The first version of this pin asked whether each
// name gc knows still appeared somewhere in schema.go. That is one-directional:
// a beads release that ADDS a sentinel table or column — the direction that
// reopens A-F2, because gc's probe would not read it and would admit a database
// the library clamps — left every known name present and the test green. It was
// also blind to a removal: "wisps" appears in doltIgnorePatterns as well as in
// sentinelTables, so deleting it from the sentinel list changed nothing the old
// substring check could see.
//
// So the pin parses the pinned schema package — every non-test file, because a
// sentinel declared in a sibling file is just as live — and compares the WHOLE
// declared set against gc's:
//
//   - the only migrationSource literal that declares any sentinel is
//     ignoredSource (a main-lane sentinel is one gc's probe never reads);
//   - ignoredSource.sentinelTables equals gc's list, in ORDER (the library
//     probes tables first and short-circuits on the first absent one);
//   - ignoredSource.sentinelFlooredTables equals gc's floored list (tables,
//     replay floors and order; beads v1.3.1);
//   - ignoredSource.sentinelColumns is exactly the one column gc reads, with
//     the same replay floor;
//   - the clamp's missing-table arm floors at gc's table floor.
//
// And, since council pr2 E-S5 / E-I3, the shapes that version still skipped:
//
//   - every migrationSource literal is read wherever it sits — by pointer, as
//     an element of a slice, array or map of sources, or inside a function —
//     not only `var x = migrationSource{…}`;
//   - a sentinel field other than the three gc reads is an error, and
//     migrationSource's field set is pinned, so a new sentinel KIND cannot
//     arrive unread;
//   - a reference to a sentinel field outside the clamp's functions
//     (cursorRealityFunctions; an init() append, a reassignment) is a problem,
//     because it changes the set without changing the literal;
//   - the clamp's functions are pinned by a digest of their tokens, so a new
//     clamp arm fails the pin even when every literal is unchanged.
func TestIgnoredSentinelsMatchPinnedBeads(t *testing.T) {
	dir := filepath.Join(beadstest.PinnedBeadsModuleDir(t), filepath.FromSlash("internal/storage/schema"))
	sources := readGoSources(t, dir)

	declared, problems := readSentinelPin(sources)
	if _, ok := declared["mainSource"]; !ok {
		t.Fatalf("found no mainSource literal under %s; the pin is broken, not satisfied (saw %v, problems %q)", dir, declared, problems)
	}
	for _, problem := range problems {
		t.Errorf("%s.\ngc's proxied schema gate computes the library's own effective ignored cursor from "+
			"proxyendpoint's sentinel list; a stale copy either refuses every healthy scope or admits one "+
			"the library would migrate. Re-read the migrationSource literals under %s.", problem, dir)
	}

	floor, err := sentinelTableFloor(sources)
	if err != nil {
		t.Fatalf("read the clamp's missing-table arm under %s: %v", dir, err)
	}
	if floor != proxyendpoint.IgnoredSentinelTableFloor {
		t.Errorf("the pinned library floors a missing sentinel table at %d, gc at %d", floor, proxyendpoint.IgnoredSentinelTableFloor)
	}

	parsed, err := parseSources(sources)
	if err != nil {
		t.Fatalf("parse %s: %v", dir, err)
	}
	digest, err := cursorRealityFloorDigest(parsed)
	if err != nil {
		t.Fatalf("digest %s under %s: %v", strings.Join(cursorRealityFunctions, ", "), dir, err)
	}
	if digest != pinnedCursorRealityFloorDigest {
		t.Errorf("the clamp (%s) changed at the pinned beads (token digest %s, pinned %s).\n"+
			"A new clamp arm or a read of a new field changes which ignored cursor the library acts on, and "+
			"proxyendpoint's reality derivation (readIgnoredReality, ReadPostOpen, CursorReality.EffectiveIgnored) mirrors these functions by hand. "+
			"Re-read them under %s, bring the mirror and the sentinel constants into line, then update "+
			"pinnedCursorRealityFloorDigest.", strings.Join(cursorRealityFunctions, ", "), digest, pinnedCursorRealityFloorDigest, dir)
	}
}

// pinnedCursorRealityFloorDigest is cursorRealityFloorDigest at the pinned
// beads (v1.4.0, internal/storage/schema/schema.go: readCursor clamps the
// read cursor to cursorReality's floor when it is limited and lower, and
// collects the absent floored tables that carry a lossNotice for migrate's
// warning; cursorRealityFloor wraps cursorReality; cursorReality floors at 0
// and short-circuits on a missing sentinel table, then clamps floored tables
// and columns to the lowest replayFloor of anything absent).
const pinnedCursorRealityFloorDigest = "28d90a1fac7a683d6adb2859a1add5faf2ad88434de71a129a5d718acaad3271"

// TestSentinelDriftPinSeesEveryDirection proves the pin above is structural by
// feeding it the library shapes the old substring pin could not see, and one it
// must accept. Each row is a synthetic schema package; the comparison is the
// same function the real pin runs.
func TestSentinelDriftPinSeesEveryDirection(t *testing.T) {
	const header = "package schema\n\ntype schemaSentinelColumn struct{ table, column string; replayFloor int }\n" +
		"type schemaSentinelTable struct{ table string; replayFloor int; lossNotice string }\n" +
		"type migrationSource struct{ cursorTable string; sentinelTables []string; sentinelFlooredTables []schemaSentinelTable; sentinelColumns []schemaSentinelColumn }\n" +
		"const wispIDTombstonesLossNotice = \"WARNING: wisp_id_tombstones was missing and is being re-created EMPTY.\"\n"
	const pinned = `var (
	mainSource    = migrationSource{cursorTable: "schema_migrations"}
	ignoredSource = migrationSource{
		cursorTable:     "ignored_schema_migrations",
		sentinelTables:  []string{"wisps", "wisp_dependencies"},
		sentinelFlooredTables: []schemaSentinelTable{
			{table: "events", replayFloor: 18},
			{table: "bd_events_journal", replayFloor: 21},
			{table: "bd_events_seq", replayFloor: 21},
			{table: "wisp_id_tombstones", replayFloor: 29, lossNotice: wispIDTombstonesLossNotice},
		},
		sentinelColumns: []schemaSentinelColumn{{table: "leases", column: "granted_node", replayFloor: 11}},
	}
)
var doltIgnorePatterns = []string{"wisps", "wisp_dependencies"}
`
	cases := []struct {
		name    string
		sources map[string]string
		want    string // "" means no drift
	}{
		{name: "the pinned shape", sources: map[string]string{"schema.go": header + pinned}},
		{
			name: "an ADDED sentinel table",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`[]string{"wisps", "wisp_dependencies"},`, `[]string{"wisps", "wisp_dependencies", "wisp_events"},`, 1)},
			want: "sentinelTables",
		},
		{
			name: "an ADDED sentinel column",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`replayFloor: 11}},`, `replayFloor: 11}, {table: "wisps", column: "lease_id", replayFloor: 20}},`, 1)},
			want: "sentinelColumns",
		},
		{
			// "wisps" still appears in doltIgnorePatterns, which is the
			// substring the old pin matched.
			name: "a REMOVED sentinel table whose name survives elsewhere",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`[]string{"wisps", "wisp_dependencies"},`, `[]string{"wisp_dependencies"},`, 1)},
			want: "sentinelTables",
		},
		{
			name: "reordered sentinel tables",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`[]string{"wisps", "wisp_dependencies"},`, `[]string{"wisp_dependencies", "wisps"},`, 1)},
			want: "sentinelTables",
		},
		{
			name: "a MAIN-lane sentinel",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`mainSource    = migrationSource{cursorTable: "schema_migrations"}`,
				`mainSource    = migrationSource{cursorTable: "schema_migrations", sentinelTables: []string{"issues"}}`, 1)},
			want: "mainSource",
		},
		{
			name: "a sentinel declared in a sibling file",
			sources: map[string]string{
				"schema.go":  header + pinned,
				"sibling.go": "package schema\n\nvar thirdSource = migrationSource{sentinelTables: []string{\"x\"}}\n",
			},
			want: "thirdSource",
		},
		{
			name: "an ADDED floored sentinel table",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`{table: "bd_events_seq", replayFloor: 21},`, `{table: "bd_events_seq", replayFloor: 21},
			{table: "bd_events_cursor", replayFloor: 24},`, 1)},
			want: "sentinelFlooredTables",
		},
		{
			name: "a moved floored-table replay floor",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`{table: "events", replayFloor: 18},`, `{table: "events", replayFloor: 17},`, 1)},
			want: "sentinelFlooredTables",
		},
		{
			// lossNotice (beads v1.4.0) is read and set aside because it moves
			// no floor; any other new field on a floored table is still unread.
			name: "an unknown field on a floored sentinel table",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`lossNotice: wispIDTombstonesLossNotice}`, `lossNotice: wispIDTombstonesLossNotice, replayCeiling: 31}`, 1)},
			want: "unknown schemaSentinelTable field replayCeiling",
		},
		{
			name: "a moved replay floor",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`replayFloor: 11}`, `replayFloor: 12}`, 1)},
			want: "sentinelColumns",
		},
		// Council pr2 E-S5 / E-I3: the shapes the D-F4 pin still skipped.
		{
			name: "a new sentinel KIND on ignoredSource",
			sources: map[string]string{"schema.go": header + strings.Replace(pinned,
				`cursorTable:     "ignored_schema_migrations",`,
				`cursorTable:     "ignored_schema_migrations",
		sentinelIndexes: []string{"idx_wisps_lease"},`, 1)},
			want: "unknown sentinel field sentinelIndexes",
		},
		{
			name: "a new field on migrationSource itself",
			sources: map[string]string{"schema.go": strings.Replace(header,
				`sentinelColumns []schemaSentinelColumn }`, `sentinelColumns []schemaSentinelColumn; realityIndexes []string }`, 1) + pinned},
			want: "migrationSource gained field realityIndexes",
		},
		{
			name: "a pointer literal third source",
			sources: map[string]string{
				"schema.go":  header + pinned,
				"sibling.go": "package schema\n\nvar thirdSource = &migrationSource{sentinelTables: []string{\"x\"}}\n",
			},
			want: "thirdSource",
		},
		{
			name: "a slice of sources",
			sources: map[string]string{
				"schema.go":  header + pinned,
				"sibling.go": "package schema\n\nvar extra = []migrationSource{{sentinelTables: []string{\"x\"}}}\n",
			},
			want: "extra[0]",
		},
		{
			name: "an init-time append in a sibling file",
			sources: map[string]string{
				"schema.go":  header + pinned,
				"sibling.go": "package schema\n\nfunc init() {\n\tignoredSource.sentinelTables = append(ignoredSource.sentinelTables, \"wisp_events\")\n}\n",
			},
			want: "sibling.go:4 references .sentinelTables outside cursorRealityFloor",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sources := map[string][]byte{}
			for name, body := range tc.sources {
				sources[name] = []byte(body)
			}
			_, found := readSentinelPin(sources)
			problems := strings.Join(found, "\n")
			if tc.want == "" {
				if problems != "" {
					t.Fatalf("the pinned shape reported drift:\n%s", problems)
				}
				return
			}
			if !strings.Contains(problems, tc.want) {
				t.Fatalf("the pin did not see this drift (want a problem naming %q), got:\n%s", tc.want, problems)
			}
		})
	}
}

// TestCursorRealityFloorDigestSeesAClampArm proves the digest half of the pin
// (council pr2 E-S5): a new clamp arm changes it, and a comment or a reflow does
// not, so it fails on the beads bumps that matter and not on the ones that do
// not. The base is the beads v1.4.0 shape: readCursor applies the floor that
// cursorReality computes, and cursorRealityFloor wraps cursorReality.
func TestCursorRealityFloorDigestSeesAClampArm(t *testing.T) {
	const base = `package schema

func (m migrationSource) readCursor(ctx context.Context, db DBConn) (int, []schemaSentinelTable, error) {
	current, err := m.rawCursor(ctx, db)
	if err != nil || current == 0 {
		return 0, nil, err
	}
	floor, limited, missing, err := m.cursorReality(ctx, db)
	if err != nil {
		return 0, nil, err
	}
	var lost []schemaSentinelTable
	for _, st := range missing {
		if st.lossNotice != "" && current > st.replayFloor {
			lost = append(lost, st)
		}
	}
	if limited && floor < current {
		current = floor
	}
	return current, lost, nil
}

func (m migrationSource) cursorRealityFloor(ctx context.Context, db DBConn) (int, bool, error) {
	floor, limited, _, err := m.cursorReality(ctx, db)
	return floor, limited, err
}

func (m migrationSource) cursorReality(ctx context.Context, db DBConn) (int, bool, []schemaSentinelTable, error) {
	for _, table := range m.sentinelTables {
		present, err := sentinelTableExists(ctx, db, table)
		if err != nil {
			return 0, false, nil, err
		}
		if !present {
			return 0, true, nil, nil
		}
	}
	return 0, false, nil, nil
}
`
	digestOf := func(t *testing.T, body string) string {
		t.Helper()
		parsed, err := parseSources(map[string][]byte{"schema.go": []byte(body)})
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		digest, err := cursorRealityFloorDigest(parsed)
		if err != nil {
			t.Fatalf("digest: %v", err)
		}
		return digest
	}
	pinned := digestOf(t, base)

	reflowed := strings.Replace(base, "\t\tif !present {\n\t\t\treturn 0, true, nil, nil\n\t\t}",
		"\t\t// A comment the digest must not see.\n\t\tif !present { return 0, true, nil, nil }", 1)
	if reflowed == base {
		t.Fatal("the reflow row edited nothing")
	}
	if got := digestOf(t, reflowed); got != pinned {
		t.Errorf("a comment and a reflow changed the digest (%s -> %s); it would fail on edits that change nothing", pinned, got)
	}

	clamped := strings.Replace(base, "\treturn 0, false, nil, nil\n}",
		"\tif m.cursorTable == \"ignored_schema_migrations\" {\n\t\treturn 20, true, nil, nil\n\t}\n\treturn 0, false, nil, nil\n}", 1)
	if clamped == base {
		t.Fatal("the clamp row edited nothing")
	}
	if got := digestOf(t, clamped); got == pinned {
		t.Error("a new clamp arm left the digest unchanged; the pin cannot see the library clamping a database gc admits")
	}

	// The floor is applied in readCursor, so a change to how it is applied is
	// a change to the cursor the library acts on.
	applied := strings.Replace(base, "\tif limited && floor < current {", "\tif limited {", 1)
	if applied == base {
		t.Fatal("the application row edited nothing")
	}
	if got := digestOf(t, applied); got == pinned {
		t.Error("a changed clamp application in readCursor left the digest unchanged")
	}
}

// sentinelColumnDecl is one schemaSentinelColumn literal.
type sentinelColumnDecl struct {
	table, column string
	floor         int
}

// sentinelFlooredTableDecl is one schemaSentinelTable literal.
type sentinelFlooredTableDecl struct {
	table string
	floor int
}

// sentinelDecl is what one migrationSource literal declares about sentinels.
type sentinelDecl struct {
	tables        []string
	flooredTables []sentinelFlooredTableDecl
	columns       []sentinelColumnDecl
}

func (d sentinelDecl) empty() bool {
	return len(d.tables) == 0 && len(d.flooredTables) == 0 && len(d.columns) == 0
}

// readGoSources reads every non-test Go file directly under dir.
func readGoSources(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	sources := map[string][]byte{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // a path derived from the module cache
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		sources[name] = body
	}
	if len(sources) == 0 {
		t.Fatalf("no Go sources under %s; the pin would read as satisfied", dir)
	}
	return sources
}

// knownMigrationSourceFields is migrationSource's field set at the pinned
// beads. A field outside it is how a new sentinel KIND would arrive (council
// pr2 E-S5 / E-I3), so the pin refuses any addition until someone has re-read
// what cursorRealityFloor does with it.
var knownMigrationSourceFields = map[string]bool{
	"files": true, "dir": true, "cursorTable": true,
	"sentinelTables": true, "sentinelFlooredTables": true, "sentinelColumns": true,
}

// knownSentinelFields are the three sentinel kinds gc's probe reads.
var knownSentinelFields = map[string]bool{"sentinelTables": true, "sentinelFlooredTables": true, "sentinelColumns": true}

// parsedSources is the pinned package, parsed once, in a stable file order.
type parsedSources struct {
	fileSet *token.FileSet
	names   []string
	files   map[string]*ast.File
	bodies  map[string][]byte
}

func parseSources(sources map[string][]byte) (parsedSources, error) {
	parsed := parsedSources{fileSet: token.NewFileSet(), files: map[string]*ast.File{}, bodies: sources}
	for name := range sources {
		parsed.names = append(parsed.names, name)
	}
	sort.Strings(parsed.names)
	for _, name := range parsed.names {
		file, err := parser.ParseFile(parsed.fileSet, name, sources[name], 0)
		if err != nil {
			return parsed, err
		}
		parsed.files[name] = file
	}
	return parsed, nil
}

// readSentinelPin runs every structural check of the pin over sources and
// returns what the library declares plus one problem per disagreement or
// shape the pin cannot read. A shape it cannot read is a problem, never a skip:
// a pin that skipped what it could not parse is the one-directional pin again.
func readSentinelPin(sources map[string][]byte) (map[string]sentinelDecl, []string) {
	parsed, err := parseSources(sources)
	if err != nil {
		return nil, []string{"parse: " + err.Error()}
	}
	declared, problems := declaredSentinels(parsed)
	problems = append(problems, migrationSourceFieldProblems(parsed)...)
	problems = append(problems, sentinelMutationProblems(parsed)...)
	problems = append(problems, sentinelDrift(declared)...)
	return declared, problems
}

// declaredSentinels returns the sentinels of EVERY migrationSource literal in
// the package, wherever it sits: a package-level var (by value or by pointer),
// an element of a []migrationSource / [N]migrationSource / map[K]migrationSource
// literal with the type elided, or an assignment in a function body. The first
// version read only `var x = migrationSource{…}`, so a pointer literal or a slice
// of sources declared sentinels the pin never saw (council pr2 E-I3).
func declaredSentinels(parsed parsedSources) (map[string]sentinelDecl, []string) {
	declared := map[string]sentinelDecl{}
	var problems []string
	record := func(literal *ast.CompositeLit, name string) {
		d, err := sentinelsOf(literal)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", name, err))
			return
		}
		declared[name] = d
	}
	for _, fileName := range parsed.names {
		file := parsed.files[fileName]
		bound := map[*ast.CompositeLit]string{}
		for _, decl := range file.Decls {
			general, ok := decl.(*ast.GenDecl)
			if !ok || general.Tok != token.VAR {
				continue
			}
			for _, spec := range general.Specs {
				value, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range value.Names {
					if i < len(value.Values) {
						if literal := unwrapLiteral(value.Values[i]); literal != nil {
							bound[literal] = ident.Name
						}
					}
				}
			}
		}
		nameOf := func(literal *ast.CompositeLit) string {
			if name, ok := bound[literal]; ok {
				return name
			}
			position := parsed.fileSet.Position(literal.Pos())
			return fmt.Sprintf("a migrationSource literal at %s:%d", filepath.Base(position.Filename), position.Line)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			literal, ok := node.(*ast.CompositeLit)
			if !ok {
				return true
			}
			switch {
			case isIdent(literal.Type, "migrationSource"):
				record(literal, nameOf(literal))
			case isSourceCollection(literal.Type):
				for i, element := range literal.Elts {
					value := element
					if kv, ok := element.(*ast.KeyValueExpr); ok {
						value = kv.Value
					}
					if inner := unwrapLiteral(value); inner != nil && inner.Type == nil {
						record(inner, fmt.Sprintf("%s[%d]", nameOf(literal), i))
					}
				}
			}
			return true
		})
	}
	return declared, problems
}

// unwrapLiteral returns the composite literal expr is, or points to.
func unwrapLiteral(expr ast.Expr) *ast.CompositeLit {
	switch value := expr.(type) {
	case *ast.CompositeLit:
		return value
	case *ast.UnaryExpr:
		if value.Op == token.AND {
			if literal, ok := value.X.(*ast.CompositeLit); ok {
				return literal
			}
		}
	}
	return nil
}

// isSourceCollection reports a slice, array or map type whose elements are
// migrationSource values or pointers.
func isSourceCollection(expr ast.Expr) bool {
	isSource := func(elem ast.Expr) bool {
		if star, ok := elem.(*ast.StarExpr); ok {
			elem = star.X
		}
		return isIdent(elem, "migrationSource")
	}
	switch collection := expr.(type) {
	case *ast.ArrayType:
		return isSource(collection.Elt)
	case *ast.MapType:
		return isSource(collection.Value)
	}
	return false
}

// migrationSourceFieldProblems pins migrationSource's field set.
func migrationSourceFieldProblems(parsed parsedSources) []string {
	var problems []string
	found := false
	for _, fileName := range parsed.names {
		ast.Inspect(parsed.files[fileName], func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok || spec.Name.Name != "migrationSource" {
				return true
			}
			structType, ok := spec.Type.(*ast.StructType)
			if !ok {
				problems = append(problems, "migrationSource is no longer a struct")
				return false
			}
			found = true
			for _, field := range structType.Fields.List {
				for _, name := range field.Names {
					if !knownMigrationSourceFields[name.Name] {
						problems = append(problems, fmt.Sprintf("migrationSource gained field %s: a new field is how a "+
							"new sentinel kind arrives, and gc's probe reads only sentinelTables, sentinelFlooredTables and sentinelColumns; "+
							"re-read cursorRealityFloor", name.Name))
					}
				}
				if len(field.Names) == 0 {
					problems = append(problems, "migrationSource gained an embedded field; re-read cursorRealityFloor")
				}
			}
			return false
		})
	}
	if !found {
		problems = append(problems, "the library declares no migrationSource struct")
	}
	return problems
}

// cursorRealityFunctions are the functions the pinned library computes and
// applies the ignored lane's reality floor in, in digest order. Through beads
// v1.3.x cursorRealityFloor held the whole clamp. beads v1.4.0 (#7931) moved
// that body into cursorReality, which also returns the floored tables it found
// absent, kept cursorRealityFloor as a wrapper over it, and applies the floor
// (`if limited && floor < current`) in readCursor, which also collects the
// lost tables migrate warns about. They are the only functions that may read a
// sentinel field, and the digest covers all of them.
var cursorRealityFunctions = []string{"cursorRealityFloor", "cursorReality", "readCursor"}

// cursorRealityFunc returns the one declaration named name in the parsed
// package and the file it is in. None, or two, is an error: the pin would
// otherwise read some other shape than the one it names.
func cursorRealityFunc(parsed parsedSources, name string) (string, *ast.FuncDecl, error) {
	var fileName string
	var found *ast.FuncDecl
	for _, candidate := range parsed.names {
		for _, decl := range parsed.files[candidate].Decls {
			function, ok := decl.(*ast.FuncDecl)
			if !ok || function.Name.Name != name || function.Body == nil {
				continue
			}
			if found != nil {
				return "", nil, fmt.Errorf("two %s functions; the pin cannot tell which one the clamp runs", name)
			}
			fileName, found = candidate, function
		}
	}
	if found == nil {
		return "", nil, fmt.Errorf("no %s function", name)
	}
	return fileName, found, nil
}

// sentinelMutationProblems finds every reference to a sentinel field outside
// cursorRealityFunctions, the only places the pinned library reads them.
// Anywhere else it is a write the literal pin cannot see — an init() that
// appends a table, a helper that reassigns the list — so it is a problem to
// re-read, not a detail (council pr2 E-S5).
func sentinelMutationProblems(parsed parsedSources) []string {
	var problems []string
	for _, fileName := range parsed.names {
		file := parsed.files[fileName]
		var allowed []*ast.BlockStmt
		for _, decl := range file.Decls {
			if function, ok := decl.(*ast.FuncDecl); ok && slices.Contains(cursorRealityFunctions, function.Name.Name) && function.Body != nil {
				allowed = append(allowed, function.Body)
			}
		}
		ast.Inspect(file, func(node ast.Node) bool {
			selector, ok := node.(*ast.SelectorExpr)
			if !ok || !knownSentinelFields[selector.Sel.Name] {
				return true
			}
			for _, body := range allowed {
				if selector.Pos() >= body.Pos() && selector.End() <= body.End() {
					return true
				}
			}
			position := parsed.fileSet.Position(selector.Pos())
			problems = append(problems, fmt.Sprintf("%s:%d references .%s outside %s; a write there "+
				"changes the sentinel set without changing the literal this pin reads",
				filepath.Base(position.Filename), position.Line, selector.Sel.Name, strings.Join(cursorRealityFunctions, ", ")))
			return true
		})
	}
	return problems
}

// cursorRealityFloorDigest is a digest of the TOKENS of cursorRealityFunctions,
// in that order, comments and layout excluded. The literal pin cannot see a
// new clamp arm (`return 20, true, nil, nil` on some new condition), a change
// to how the floor is applied, or a read of a field it does not know, and each
// changes which cursor the library acts on; the digest changes with any of
// them, and with nothing a gofmt or a comment edit does.
func cursorRealityFloorDigest(parsed parsedSources) (string, error) {
	var tokens strings.Builder
	for _, name := range cursorRealityFunctions {
		fileName, function, err := cursorRealityFunc(parsed, name)
		if err != nil {
			return "", err
		}
		start := parsed.fileSet.Position(function.Pos()).Offset
		end := parsed.fileSet.Position(function.End()).Offset
		source := parsed.bodies[fileName][start:end]
		var scan scanner.Scanner
		scanFiles := token.NewFileSet()
		scan.Init(scanFiles.AddFile(fileName, -1, len(source)), source, nil, 0)
		for {
			_, tok, literal := scan.Scan()
			if tok == token.EOF {
				break
			}
			if tok == token.SEMICOLON {
				// Automatic semicolons follow line breaks, so they are
				// layout, not logic: `if c { return x }` and its three-line
				// form must digest alike.
				continue
			}
			tokens.WriteString(tok.String())
			tokens.WriteByte(' ')
			tokens.WriteString(literal)
			tokens.WriteByte('\n')
		}
	}
	sum := sha256.Sum256([]byte(tokens.String()))
	return hex.EncodeToString(sum[:]), nil
}

// sentinelsOf reads the sentinel fields of one migrationSource literal. A
// field whose name says "sentinel" and is neither of the two gc reads is an
// error: the old switch had no default arm, so a new sentinel kind was skipped
// in silence (council pr2 E-S5 / E-I3).
func sentinelsOf(literal *ast.CompositeLit) (sentinelDecl, error) {
	var d sentinelDecl
	for _, element := range literal.Elts {
		field, ok := element.(*ast.KeyValueExpr)
		if !ok {
			return d, errors.New("a positional migrationSource literal; this pin reads keyed fields only")
		}
		switch keyName(field.Key) {
		case "sentinelTables":
			list, ok := field.Value.(*ast.CompositeLit)
			if !ok {
				return d, errors.New("sentinelTables is not a literal")
			}
			for _, item := range list.Elts {
				table, err := stringLit(item)
				if err != nil {
					return d, fmt.Errorf("sentinelTables: %w", err)
				}
				d.tables = append(d.tables, table)
			}
		case "sentinelFlooredTables":
			list, ok := field.Value.(*ast.CompositeLit)
			if !ok {
				return d, errors.New("sentinelFlooredTables is not a literal")
			}
			for _, item := range list.Elts {
				entry, ok := item.(*ast.CompositeLit)
				if !ok {
					return d, errors.New("a sentinelFlooredTables entry is not a literal")
				}
				var f sentinelFlooredTableDecl
				for _, part := range entry.Elts {
					kv, ok := part.(*ast.KeyValueExpr)
					if !ok {
						return d, errors.New("a positional schemaSentinelTable; this pin reads keyed fields only")
					}
					var err error
					switch keyName(kv.Key) {
					case "table":
						f.table, err = stringLit(kv.Value)
					case "replayFloor":
						f.floor, err = intLit(kv.Value)
					case "lossNotice":
						// beads v1.4.0 (#7931): the warning migrate prints
						// when the replay re-creates this table empty. It
						// moves no floor (readCursor clamps on cursorReality's
						// floor alone, and the digest pins both), so gc's
						// probe has nothing to mirror.
					default:
						err = fmt.Errorf("unknown schemaSentinelTable field %s", keyName(kv.Key))
					}
					if err != nil {
						return d, fmt.Errorf("sentinelFlooredTables: %w", err)
					}
				}
				d.flooredTables = append(d.flooredTables, f)
			}
		case "sentinelColumns":
			list, ok := field.Value.(*ast.CompositeLit)
			if !ok {
				return d, errors.New("sentinelColumns is not a literal")
			}
			for _, item := range list.Elts {
				column, ok := item.(*ast.CompositeLit)
				if !ok {
					return d, errors.New("a sentinelColumns entry is not a literal")
				}
				var c sentinelColumnDecl
				for _, part := range column.Elts {
					kv, ok := part.(*ast.KeyValueExpr)
					if !ok {
						return d, errors.New("a positional schemaSentinelColumn; this pin reads keyed fields only")
					}
					var err error
					switch keyName(kv.Key) {
					case "table":
						c.table, err = stringLit(kv.Value)
					case "column":
						c.column, err = stringLit(kv.Value)
					case "replayFloor":
						c.floor, err = intLit(kv.Value)
					default:
						err = fmt.Errorf("unknown schemaSentinelColumn field %s", keyName(kv.Key))
					}
					if err != nil {
						return d, fmt.Errorf("sentinelColumns: %w", err)
					}
				}
				d.columns = append(d.columns, c)
			}
		default:
			if name := keyName(field.Key); strings.Contains(strings.ToLower(name), "sentinel") {
				return d, fmt.Errorf("unknown sentinel field %s: gc's probe reads only sentinelTables, sentinelFlooredTables and sentinelColumns", name)
			}
		}
	}
	return d, nil
}

// sentinelDrift compares the library's declared sentinel set with gc's and
// returns one problem per disagreement.
func sentinelDrift(declared map[string]sentinelDecl) []string {
	var problems []string
	ignored, ok := declared["ignoredSource"]
	if !ok {
		problems = append(problems, "the library declares no ignoredSource literal")
	}
	names := make([]string, 0, len(declared))
	for name := range declared {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if name != "ignoredSource" && !declared[name].empty() {
			problems = append(problems, fmt.Sprintf("%s declares sentinels %+v that gc's probe never reads", name, declared[name]))
		}
	}
	if !ok {
		return problems
	}
	if want := proxyendpoint.IgnoredSentinelTables(); !slices.Equal(ignored.tables, want) {
		problems = append(problems, fmt.Sprintf("ignoredSource.sentinelTables is %q, gc probes %q (order matters: the library short-circuits on the first absent table)", ignored.tables, want))
	}
	var wantFloored []sentinelFlooredTableDecl
	for _, floored := range proxyendpoint.IgnoredSentinelFlooredTables() {
		wantFloored = append(wantFloored, sentinelFlooredTableDecl{table: floored.Table, floor: floored.Floor})
	}
	if !slices.Equal(ignored.flooredTables, wantFloored) {
		problems = append(problems, fmt.Sprintf("ignoredSource.sentinelFlooredTables is %+v, gc probes %+v (tables, replay floors and order)", ignored.flooredTables, wantFloored))
	}
	want := []sentinelColumnDecl{{
		table:  proxyendpoint.IgnoredSentinelColumnTable,
		column: proxyendpoint.IgnoredSentinelColumnName,
		floor:  proxyendpoint.IgnoredSentinelColumnFloor,
	}}
	if !slices.Equal(ignored.columns, want) {
		problems = append(problems, fmt.Sprintf("ignoredSource.sentinelColumns is %+v, gc probes exactly %+v", ignored.columns, want))
	}
	return problems
}

// sentinelTableFloor reads the value the clamp returns for a missing sentinel
// TABLE: the first result of the `return <n>, true, ...` (one result per
// declared result) inside the range over m.sentinelTables, in the first of
// cursorRealityFunctions that has one. Through beads v1.3.x that is
// cursorRealityFloor's `return 0, true, nil`; from beads v1.4.0 it is
// cursorReality's `return 0, true, nil, nil`.
func sentinelTableFloor(sources map[string][]byte) (int, error) {
	parsed, err := parseSources(sources)
	if err != nil {
		return 0, err
	}
	for _, name := range cursorRealityFunctions {
		_, function, err := cursorRealityFunc(parsed, name)
		if err != nil {
			return 0, err
		}
		results := 0
		if function.Type.Results != nil {
			for _, field := range function.Type.Results.List {
				results += max(1, len(field.Names))
			}
		}
		floor, found := 0, false
		var walkErr error
		ast.Inspect(function.Body, func(node ast.Node) bool {
			loop, ok := node.(*ast.RangeStmt)
			if !ok || found {
				return !found
			}
			if selector, ok := loop.X.(*ast.SelectorExpr); !ok || selector.Sel.Name != "sentinelTables" {
				return true
			}
			ast.Inspect(loop.Body, func(inner ast.Node) bool {
				ret, ok := inner.(*ast.ReturnStmt)
				if !ok || found || len(ret.Results) < 3 || len(ret.Results) != results || !isIdent(ret.Results[1], "true") {
					return !found
				}
				floor, walkErr = intLit(ret.Results[0])
				found = true
				return false
			})
			return false
		})
		if walkErr != nil {
			return 0, walkErr
		}
		if found {
			return floor, nil
		}
	}
	return 0, fmt.Errorf("none of %s has a `return <floor>, true, ...` inside a range over sentinelTables", strings.Join(cursorRealityFunctions, ", "))
}

func isIdent(expr ast.Expr, name string) bool {
	ident, ok := expr.(*ast.Ident)
	return ok && ident.Name == name
}

func keyName(expr ast.Expr) string {
	if ident, ok := expr.(*ast.Ident); ok {
		return ident.Name
	}
	return ""
}

func stringLit(expr ast.Expr) (string, error) {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.STRING {
		return "", errors.New("not a string literal")
	}
	return strconv.Unquote(literal.Value)
}

func intLit(expr ast.Expr) (int, error) {
	literal, ok := expr.(*ast.BasicLit)
	if !ok || literal.Kind != token.INT {
		return 0, errors.New("not an integer literal")
	}
	return strconv.Atoi(literal.Value)
}

// TestForwardDriftSeesOnlyTheMainLane pins the library facts the corrected A-F3
// residual on proxiedPinMemo rests on (council pr2 D-F7).
//
// The old residual said the library's CheckForwardDrift, run at every open,
// covered a database that moved inside the memo window. It covers one lane in
// one direction: CurrentVersion is the MAIN source's cursor, and
// checkSchemaSkew returns nil unless that cursor is AHEAD (since beads v1.4.0,
// #7912, through forwardDriftError, the verdict it shares with
// CheckReadableDrift). So the ignored lane
// — the one A-F2 exists for — gets no library check before the open migrates it,
// and gc's own gate is the only one. A beads release that teaches the drift
// check the ignored lane breaks this test, which is the prompt to re-read the
// residual (and perhaps to shorten it).
func TestForwardDriftSeesOnlyTheMainLane(t *testing.T) {
	path := filepath.Join(beadstest.PinnedBeadsModuleDir(t), filepath.FromSlash("internal/storage/schema/schema.go"))
	body, err := os.ReadFile(path) //nolint:gosec // a path derived from the module cache
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	fileSet := token.NewFileSet()
	parsed, err := parser.ParseFile(fileSet, path, body, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	bodyOf := func(name string) string {
		t.Helper()
		for _, decl := range parsed.Decls {
			if function, ok := decl.(*ast.FuncDecl); ok && function.Recv == nil && function.Name.Name == name && function.Body != nil {
				return string(body[fileSet.Position(function.Body.Pos()).Offset:fileSet.Position(function.Body.End()).Offset])
			}
		}
		t.Fatalf("the pinned library no longer declares %s; re-read the A-F3 residual on proxiedPinMemo", name)
		return ""
	}

	if got := bodyOf("CheckForwardDrift"); !strings.Contains(got, "return checkSchemaSkew(ctx, db)") {
		t.Errorf("CheckForwardDrift is no longer checkSchemaSkew:\n%s", got)
	}
	skew := bodyOf("checkSchemaSkew")
	if !strings.Contains(skew, "CurrentVersion(ctx, db)") || strings.Contains(skew, "Ignored") {
		t.Errorf("checkSchemaSkew now reads something other than the main cursor; the residual says it does not:\n%s", skew)
	}
	if !strings.Contains(skew, "return forwardDriftError(currentVersion)") {
		t.Errorf("checkSchemaSkew no longer hands the main cursor it read to forwardDriftError; re-read the residual:\n%s", skew)
	}
	verdict := bodyOf("forwardDriftError")
	if strings.Contains(verdict, "Ignored") {
		t.Errorf("forwardDriftError now reads something other than the cursor it is handed; the residual says it does not:\n%s", verdict)
	}
	if !strings.Contains(verdict, "currentVersion <= LatestVersion()") {
		t.Errorf("forwardDriftError no longer passes a database at or behind the binary; the residual says it refuses AHEAD only:\n%s", verdict)
	}
	if got := bodyOf("CurrentVersion"); !strings.Contains(got, "return mainSource.currentVersion(ctx, db)") {
		t.Errorf("CurrentVersion is no longer the MAIN source's cursor:\n%s", got)
	}
}

// TestPinnedSchemaCursorsProjectsBothConstants pins the accessor's order as well
// as its values: it returns two bare ints, and a caller that swapped them would
// compare the ignored lane against the main constant and read as healthy.
func TestPinnedSchemaCursorsProjectsBothConstants(t *testing.T) {
	main, ignored := beads.PinnedSchemaCursors()
	if main != beads.SchemaCursorMain {
		t.Errorf("PinnedSchemaCursors() main = %d, want %d", main, beads.SchemaCursorMain)
	}
	if ignored != beads.SchemaCursorIgnored {
		t.Errorf("PinnedSchemaCursors() ignored = %d, want %d", ignored, beads.SchemaCursorIgnored)
	}
	if main == ignored {
		t.Fatal("the two lanes are at the same version, so this test cannot detect a swapped pair; assert the values directly instead")
	}
}

// TestCursorsMatchPinnedReportsLaneAndDirection pins the typed gate the proxied
// admission path runs before it opens the linked library against somebody
// else's database.
//
// It asserts the direction's ORIENTATION as much as its value: dir describes
// where the database sits relative to this binary, so a database one migration
// up on the main lane is "ahead". Getting that backwards would print a verdict
// telling an operator to upgrade the thing that is already newer.
//
// That this test imports proxyendpoint at all is the point of the item: the
// retired comment on PinnedSchemaCursors claimed the import closed a cycle, and
// a compiling test that passes proxyendpoint.Cursors into internal/beads is the
// executable retraction.
func TestCursorsMatchPinnedReportsLaneAndDirection(t *testing.T) {
	main, ignored := beads.PinnedSchemaCursors()

	cases := []struct {
		name     string
		cursors  proxyendpoint.Cursors
		reality  proxyendpoint.CursorReality
		wantOK   bool
		wantLane string
		wantDir  string
	}{
		{
			name:    "equal",
			cursors: proxyendpoint.Cursors{Main: main, Ignored: ignored},
			wantOK:  true,
		},
		{
			name:     "main ahead",
			cursors:  proxyendpoint.Cursors{Main: main + 1, Ignored: ignored},
			wantLane: beads.ProxiedSkewLaneMain,
			wantDir:  beads.ProxiedSkewDirAhead,
		},
		{
			name:     "main behind",
			cursors:  proxyendpoint.Cursors{Main: main - 1, Ignored: ignored},
			wantLane: beads.ProxiedSkewLaneMain,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			name:     "ignored ahead",
			cursors:  proxyendpoint.Cursors{Main: main, Ignored: ignored + 1},
			wantLane: beads.ProxiedSkewLaneIgnored,
			wantDir:  beads.ProxiedSkewDirAhead,
		},
		{
			name:     "ignored behind",
			cursors:  proxyendpoint.Cursors{Main: main, Ignored: ignored - 1},
			wantLane: beads.ProxiedSkewLaneIgnored,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			// Both lanes drifted: the main lane is reported, because that is
			// the one bd's own migration gate consults.
			name:     "both drift reports main",
			cursors:  proxyendpoint.Cursors{Main: main - 1, Ignored: ignored - 1},
			wantLane: beads.ProxiedSkewLaneMain,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			// A probe against a database with no migration rows reads zeros.
			// That must NOT read as "equal" through some zero-value shortcut.
			name:     "unmigrated database",
			cursors:  proxyendpoint.Cursors{},
			wantLane: beads.ProxiedSkewLaneMain,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			// Council A-F2. The cursor ON DISK is equal on both lanes, and this
			// gate used to pass it. The linked library does not read that
			// number: with `leases.granted_node` absent it computes
			// min(26, 11) = 11, decides the ignored lane is behind, and
			// MigrateUp replays ignored 0012-0025 against a database bd owns —
			// from a handle gc opened purely to read. A clamped lane is behind,
			// and the gate must say so BEFORE the open.
			name:     "a clamped ignored lane is behind however the cursor reads",
			cursors:  proxyendpoint.Cursors{Main: main, Ignored: ignored},
			reality:  proxyendpoint.CursorReality{Limited: true, Floor: 11, Missing: "leases.granted_node"},
			wantLane: beads.ProxiedSkewLaneIgnored,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			// A missing sentinel TABLE floors the lane at zero, which is the
			// harsher half of the same shape.
			name:     "a missing sentinel table floors the ignored lane at zero",
			cursors:  proxyendpoint.Cursors{Main: main, Ignored: ignored},
			reality:  proxyendpoint.CursorReality{Limited: true, Floor: 0, Missing: "wisp_dependencies"},
			wantLane: beads.ProxiedSkewLaneIgnored,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
		{
			// A floor at or above the cursor changes nothing: the library
			// believes the cursor as read, and so does the gate.
			name:    "a floor above the cursor is not a clamp",
			cursors: proxyendpoint.Cursors{Main: main, Ignored: ignored},
			reality: proxyendpoint.CursorReality{Limited: true, Floor: ignored, Missing: "leases.granted_node"},
			wantOK:  true,
		},
		{
			// The main lane drifting still outranks a clamped ignored lane, so
			// the operator is told the thing bd's own gate would also refuse.
			name:     "both drift reports main even when the ignored lane is clamped",
			cursors:  proxyendpoint.Cursors{Main: main - 1, Ignored: ignored},
			reality:  proxyendpoint.CursorReality{Limited: true, Floor: 11, Missing: "leases.granted_node"},
			wantLane: beads.ProxiedSkewLaneMain,
			wantDir:  beads.ProxiedSkewDirBehind,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, lane, dir := beads.CursorsMatchPinned(tc.cursors, tc.reality)
			if ok != tc.wantOK {
				t.Fatalf("CursorsMatchPinned(%v, %+v) ok = %v, want %v", tc.cursors, tc.reality, ok, tc.wantOK)
			}
			if lane != tc.wantLane || dir != tc.wantDir {
				t.Errorf("CursorsMatchPinned(%v, %+v) = lane %q dir %q, want lane %q dir %q",
					tc.cursors, tc.reality, lane, dir, tc.wantLane, tc.wantDir)
			}
		})
	}
}

// latestMigration returns the highest migration version in dir, counting the
// same files beads' own migrationSource.list() counts: `.up.sql` entries at the
// top level of the directory, versioned by the integer before the first
// underscore. The ignored lane is a SUBdirectory of the main one, so the main
// lane's scan must not recurse — a walk would fold the ignored versions into
// the main cursor and both would read as the same number.
func latestMigration(t *testing.T, dir string) int {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read migrations directory %s: %v", dir, err)
	}
	latest, counted := 0, 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), migrationSuffix) {
			continue
		}
		prefix, _, ok := strings.Cut(entry.Name(), "_")
		if !ok {
			t.Fatalf("migration %q in %s has no version prefix", entry.Name(), dir)
		}
		version, err := strconv.Atoi(prefix)
		if err != nil {
			t.Fatalf("migration %q in %s has an unparseable version prefix: %v", entry.Name(), dir, err)
		}
		counted++
		if version > latest {
			latest = version
		}
	}
	if counted == 0 {
		t.Fatalf("no %s migrations under %s; the pin would silently read as 0", migrationSuffix, dir)
	}
	return latest
}

// TestNativeGetFilterShapeMatchesTheH1Claim is council B-F6, made executable.
//
// The wrapper's H1 register and its Get doc both asserted that the native Get
// "does not set IncludeEphemeral, so a wisp-tier bead is invisible to it". Two
// things are wrong with that at beads v1.3.0, and the second one is load-bearing
// twice over — it is cited as the justification for the bd fallback AND used to
// argue H1 is a regression on this lane:
//
//   - IncludeEphemeral is not a field of types.IssueFilter. It belongs to
//     types.WorkFilter, GetReadyWork's filter.
//   - issueops.searchInTx routes on Ephemeral/SkipWisps, and with Ephemeral nil
//     and SkipWisps unset it MERGES the wisps table.
//
// A comment cannot be compiled, so this asserts the two facts the corrected
// comment rests on, against the pinned module's own source. A beads release
// that moves IncludeEphemeral onto IssueFilter, or that stops merging the wisps
// plane for a nil-Ephemeral filter, breaks this test rather than silently
// making the old claim true again by accident.
func TestNativeGetFilterShapeMatchesTheH1Claim(t *testing.T) {
	moduleDir := beadstest.PinnedBeadsModuleDir(t)

	types, err := os.ReadFile(filepath.Join(moduleDir, filepath.FromSlash("internal/types/types.go")))
	if err != nil {
		t.Fatalf("read the pinned library's types: %v", err)
	}
	if !regexp.MustCompile(`(?m)^\s*IncludeEphemeral\s+bool`).Match(types) {
		t.Fatal("the pinned library no longer declares IncludeEphemeral at all; re-read the H1 note " +
			"on ProxiedStore before trusting it")
	}
	// The field lives on WorkFilter, not IssueFilter. Asserted by position: the
	// declaration must fall inside the WorkFilter struct.
	if !declaredInStruct(string(types), "WorkFilter", "IncludeEphemeral") {
		t.Error("IncludeEphemeral is no longer a WorkFilter field; the H1 note on ProxiedStore says it is")
	}
	if declaredInStruct(string(types), "IssueFilter", "IncludeEphemeral") {
		t.Error("IncludeEphemeral is now an IssueFilter field, so the native Get COULD set it; " +
			"the H1 note on ProxiedStore is written on the opposite assumption")
	}

	search, err := os.ReadFile(filepath.Join(moduleDir,
		filepath.FromSlash("internal/storage/issueops/search.go")))
	if err != nil {
		t.Fatalf("read the pinned library's search: %v", err)
	}
	if !strings.Contains(string(search), "if filter.Ephemeral == nil || !*filter.Ephemeral {") {
		t.Fatal("searchInTx no longer merges the wisps table for a nil-Ephemeral filter; the native " +
			"Get's visibility of the wisps plane is the fact H1's corrected note rests on")
	}
}

// declaredInStruct reports whether field is declared inside the named struct
// type. It scans by brace balance from the type declaration, which is enough
// for a flat Go struct and does not need a parser for a file this test only
// reads.
func declaredInStruct(source, structName, field string) bool {
	start := strings.Index(source, "type "+structName+" struct {")
	if start < 0 {
		return false
	}
	depth := 0
	for i := start; i < len(source); i++ {
		switch source[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				body := source[start:i]
				return regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(field) + `\s`).MatchString(body)
			}
		}
	}
	return false
}

// openPathCommit is one commit a library open can make on the pinned beads
// module's open path: the file it is made in, its message verbatim, and the
// table it writes when the message alone does not mark it as the open's.
type openPathCommit struct {
	file    string
	message string
	table   string
}

// The pinned beads module's open-path commits, relative to its schema package:
// the dolt_ignore seed, the migration commits, the #4356 untrack and sweep, the
// version-40/41 nonlocal repairs, and the commits inside migrations 0040, 0041
// and 0062. The messages and tables are restated here, verbatim, because the
// moved-HEAD attribution (beads.ProxiedOpenUnmoved) keeps a window that carries
// none of them, and a beads release that renames one would turn gc's own write
// into "another client's".
const pinnedSchemaPackage = "internal/storage/schema"

var openPathCommits = []openPathCommit{
	{file: "schema.go", message: "schema: seed dolt_ignore patterns"},
	{file: "schema.go", message: "schema: apply migrations"},
	{file: "schema.go", message: "schema: apply migration "},
	{file: "ignored_cursor_untrack.go", message: "schema: untrack legacy ignored_schema_migrations so dolt_ignore can apply (gastownhall/beads#4356)"},
	{file: "ignored_cursor_untrack.go", message: "schema: drop stray ignored_schema_migrations untrack scratch table (gastownhall/beads#4356)"},
	{file: "migration_repairs.go", message: "repair: clear partial 0040 nonlocal rows before replay", table: "dolt_nonlocal_tables"},
	{file: "migration_repairs.go", message: "repair: restore pre-0041 nonlocal rows before replay", table: "dolt_nonlocal_tables"},
	{file: "cli_migrations.go", message: "disable nonlocal tables for fk migrations", table: "dolt_nonlocal_tables"},
	{file: "migrations/0040_ignored_tables_also_nonlocal_tables.up.sql", message: "create nonlocal table wisps", table: "dolt_nonlocal_tables"},
	{file: "migrations/0040_ignored_tables_also_nonlocal_tables.up.sql", message: "create nonlocal table wisp_*", table: "dolt_nonlocal_tables"},
	{file: "migrations/0040_ignored_tables_also_nonlocal_tables.up.sql", message: "create nonlocal table repo_mtimes", table: "dolt_nonlocal_tables"},
	{file: "migrations/0040_ignored_tables_also_nonlocal_tables.up.sql", message: "create nonlocal table local_metadata", table: "dolt_nonlocal_tables"},
	{file: "migrations/0041_split_dependencies_target.up.sql", message: "disable nonlocal tables for fk migrations", table: "dolt_nonlocal_tables"},
	{file: "migrations/0062_events_dolt_ignore.up.sql", message: "schema: drop versioned events table for ignored-plane flip (bd-red8u)"},
}

// openPathCommitSites is how many commit sites each file of the schema package
// holds: CALL DOLT_COMMIT statements plus calls into the package's scoped
// commit helpers. A file not named here must hold none, so a release that adds
// a commit site anywhere in the package fails the pin until the site's message
// and table are restated above.
var openPathCommitSites = map[string]int{
	"schema.go":                 3,
	"ignored_cursor_untrack.go": 2,
	"migration_repairs.go":      4,
	"cli_migrations.go":         1,
	"migrations/0040_ignored_tables_also_nonlocal_tables.up.sql": 4,
	"migrations/0041_split_dependencies_target.up.sql":           1,
	"migrations/0062_events_dolt_ignore.up.sql":                  1,
}

// openPathCommitMarkers are what makes a code line a commit site.
var openPathCommitMarkers = []string{"CALL DOLT_COMMIT(", "commitScopedTableChange(ctx", "commitNonlocalRepair(ctx"}

// TestProxiedOpenWriteShapesMatchPinnedBeads keeps the moved-HEAD attribution's
// open-write set and schema: prefix honest against the pinned beads module:
// every open-path commit is still made with the message and table pinned
// above, every one of them is classified as the open's own write, and no file
// of the schema package has gained a commit site the pin does not know.
func TestProxiedOpenWriteShapesMatchPinnedBeads(t *testing.T) {
	schemaDir := filepath.Join(beadstest.PinnedBeadsModuleDir(t), filepath.FromSlash(pinnedSchemaPackage))
	if problems := openWriteDrift(t, schemaDir); len(problems) > 0 {
		t.Fatalf("beads %s's open-path commits no longer match what the moved-HEAD attribution knows:\n  %s\n"+
			"Re-read the new commit sites, update proxiedOpenCommitPrefix and proxiedOpenWriteTables in "+
			"internal/beads/schema_cursor.go, and restate the sites here: a commit the attribution cannot "+
			"recognize is gc's own write served as another client's.",
			beadstest.PinnedBeadsVersion(t), strings.Join(problems, "\n  "))
	}
}

// TestOpenWriteDriftSeesEveryDirection proves the pin can fail: on a copy of
// the pinned schema package whose open-path commit lost its schema: prefix,
// whose repair writes a table outside the open-write set, or which gained a
// commit site, openWriteDrift names the message, table or file.
func TestOpenWriteDriftSeesEveryDirection(t *testing.T) {
	pinned := filepath.Join(beadstest.PinnedBeadsModuleDir(t), filepath.FromSlash(pinnedSchemaPackage))
	for _, tc := range []struct {
		name, file, old, new, naming string
	}{
		{"a message that lost its schema: prefix", "schema.go", "'schema: apply migrations'", "'apply migrations'", "schema: apply migrations"},
		{"a repair that writes a table outside the set", "migration_repairs.go", "dolt_nonlocal_tables", "dolt_remote_branches", "dolt_nonlocal_tables"},
		{"a new commit site", "schema.go", "\nfunc ", "\nfunc tidy(ctx context.Context, db DBConn) error {\n\treturn DrainCall(ctx, db, \"CALL DOLT_COMMIT('-m', 'tidy')\")\n}\n\nfunc ", "schema.go"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The fixture holds only the files the pin counts, so the walk
			// meets no file the real package would not also show it.
			fixture := t.TempDir()
			for file := range openPathCommitSites {
				body, err := os.ReadFile(filepath.Join(pinned, filepath.FromSlash(file)))
				if err != nil {
					t.Fatalf("reading the pinned %s: %v", file, err)
				}
				if file == tc.file {
					if !strings.Contains(string(body), tc.old) {
						t.Fatalf("the pinned %s holds no %q to mutate", file, tc.old)
					}
					body = []byte(strings.Replace(string(body), tc.old, tc.new, 1))
					if tc.old == "dolt_nonlocal_tables" {
						body = []byte(strings.ReplaceAll(string(body), tc.old, tc.new))
					}
				}
				target := filepath.Join(fixture, filepath.FromSlash(file))
				if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, body, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if problems := openWriteDrift(t, fixture); !slices.ContainsFunc(problems, func(p string) bool {
				return strings.Contains(p, tc.naming)
			}) {
				t.Fatalf("openWriteDrift = %q, want a problem naming %q", problems, tc.naming)
			}
		})
	}
}

// openWriteDrift compares the schema package at schemaDir with the pin and
// returns one line per mismatch.
func openWriteDrift(t *testing.T, schemaDir string) []string {
	t.Helper()
	code := map[string]string{}
	err := filepath.WalkDir(schemaDir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		name := d.Name()
		isGo := strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go")
		if !isGo && !strings.HasSuffix(name, ".sql") {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(schemaDir, path)
		if err != nil {
			return err
		}
		comment := "--"
		if isGo {
			comment = "//"
		}
		var lines []string
		for _, line := range strings.Split(string(body), "\n") {
			if !strings.HasPrefix(strings.TrimSpace(line), comment) {
				lines = append(lines, line)
			}
		}
		code[filepath.ToSlash(rel)] = strings.Join(lines, "\n")
		return nil
	})
	if err != nil {
		t.Fatalf("reading the schema package at %s: %v", schemaDir, err)
	}

	var problems []string
	files := make([]string, 0, len(code))
	for file := range code {
		files = append(files, file)
	}
	sort.Strings(files)
	for _, file := range files {
		sites := 0
		for _, line := range strings.Split(code[file], "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "func ") {
				continue
			}
			for _, marker := range openPathCommitMarkers {
				sites += strings.Count(line, marker)
			}
		}
		if want := openPathCommitSites[file]; sites != want {
			problems = append(problems, fmt.Sprintf("%s holds %d commit site(s), the pin knows %d", file, sites, want))
		}
	}
	for _, site := range openPathCommits {
		body, ok := code[site.file]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s is gone; it committed %q", site.file, site.message))
			continue
		case !strings.Contains(body, site.message):
			problems = append(problems, fmt.Sprintf("%s no longer commits %q", site.file, site.message))
		case site.table != "" && !strings.Contains(body, site.table):
			problems = append(problems, fmt.Sprintf("%s's %q no longer writes %s", site.file, site.message, site.table))
		}
		tables := []proxyendpoint.WindowTable{{Name: "issues"}}
		if site.table != "" {
			tables = []proxyendpoint.WindowTable{{Name: site.table}}
		}
		if beads.ProxiedOpenWriteShapeForTest(&proxyendpoint.PostOpenWindow{Commits: []string{site.message}, Tables: tables}) == "" {
			problems = append(problems, fmt.Sprintf("%s's %q (writing %v) is not classified as a library open's write", site.file, site.message, tables))
		}
	}
	return problems
}
