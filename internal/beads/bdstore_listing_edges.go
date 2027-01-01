package beads

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The edges a bd listing's own rows carry.
//
// bd prints each row of `bd ready`, `bd list` and `bd query` with the edges it
// selected for that row: a `dependencies` array (every edge type, the empty
// array omitted) beside `dependency_count`, its count of the row's blocks
// edges. On bd's own Dolt engine the two come from one query
// (bdstore_inline_deps.go), so a row that carries them states its whole down
// edge set. That is what lets the gc.work_outcome=blocked veto judge a listed
// candidate without a dependency read. A served scope's rows carry the count
// but no edges, so the same row there states nothing about its waits-for and
// conditional-blocks edges, which bd does not count.
//
// So the testimony is taken only where both of these hold:
//   - the row vouches for its edges, positively (listedRow.vouched);
//   - the scope bd read is licensed: positively one served by bd's own Dolt
//     engine (ListingScopeCarriesEdges), or one whose listing has been seen to
//     carry edges inline (inlineDependencyProjectionVerdict, the witness a
//     BdStore keeps for its cache).
//
// Every other row's edges are read.

// ListingRows is what the rows of one bd listing say about their own edges,
// keyed by bead id (ParseListingRows). The zero value vouches for nothing, so
// every row it is asked about has its edges read: the rows of a listing gc did
// not shape, such as a custom work query's.
type ListingRows struct {
	byID map[string]listedRow
	// licensed reports that a vouching row's testimony may be taken.
	licensed bool
}

// listedRow is one listing row's testimony about its own down edges.
type listedRow struct {
	edges []Dep
	// testified reports that the row carries an edge field at all:
	// dependencies or dependency_count.
	testified bool
	// vouched reports that its testimony is positive and consistent, so edges
	// is its whole down edge set.
	vouched bool
}

// ParseListingRows reads listing, the JSON rows a bd listing printed, for what
// each says about its own edges. It is for bd's own row shape, the shape a
// generated work query passes through unchanged. scopeCarriesEdges is
// ListingScopeCarriesEdges for the scope bd read; without it the rows' own
// testimony is taken only when the listing carries edges inline, as the cache's
// witness requires (inlineDependencyProjectionVerdict). Output that does not
// parse vouches for nothing.
func ParseListingRows(listing []byte, scopeCarriesEdges bool) ListingRows {
	issues, _ := parseIssuesTolerant(extractJSON(listing))
	beads := make([]Bead, len(issues))
	for i := range issues {
		beads[i] = issues[i].toBead()
	}
	witnessed, contradicted := inlineDependencyProjectionVerdict(issues, beads)
	return listingRowsFrom(issues, scopeCarriesEdges || (witnessed && !contradicted))
}

// listingRowsFrom records each issue's testimony. A row listed more than once
// vouches only when every copy vouches for the same edges.
func listingRowsFrom(issues []bdIssue, licensed bool) ListingRows {
	rows := ListingRows{byID: make(map[string]listedRow, len(issues)), licensed: licensed}
	for i := range issues {
		id := strings.TrimSpace(issues[i].ID)
		if id == "" {
			continue
		}
		row := issues[i].listedRow()
		if seen, ok := rows.byID[id]; ok {
			row.testified = row.testified || seen.testified
			row.vouched = row.vouched && seen.vouched && slices.Equal(row.edges, seen.edges)
		}
		rows.byID[id] = row
	}
	return rows
}

// trusted returns the edges id's row vouches for, when the listing is licensed
// to take them.
func (r ListingRows) trusted(id string) ([]Dep, bool) {
	row, ok := r.byID[id]
	if !ok || !r.licensed || !row.vouched {
		return nil, false
	}
	return row.edges, true
}

// vouched returns the edges id's row vouches for, licensed or not: the inline
// answer a backend that refuses relation reads leaves (readyWorkOutcomeEdges).
func (r ListingRows) vouched(id string) ([]Dep, bool) {
	row, ok := r.byID[id]
	if !ok || !row.vouched {
		return nil, false
	}
	return row.edges, true
}

// testified reports whether id's row carries an edge field at all.
func (r ListingRows) testified(id string) bool {
	return r.byID[id].testified
}

// listedRow is the row's testimony about its own down edges.
//
// The row vouches only by carrying the fields bd projects its edges in, and
// carrying them consistently:
//   - a dependencies array, each entry an edge of this row whose blocks edges
//     number its dependency_count when it prints one; or
//   - no dependencies array and a dependency_count of 0, which is how bd prints
//     a row it selected no edge for.
//
// A row that carries neither field vouches for nothing: a missing field means
// the edges are unknown, never that there are none. Nor does a row whose count
// disagrees with its blocks edges, or one with an entry that is not an edge of
// its own. bd counts blocks edges only, so a row whose only edges are
// waits-for or conditional-blocks prints dependency_count 0 beside them.
func (b *bdIssue) listedRow() listedRow {
	row := listedRow{testified: b.Dependencies != nil || b.DependencyCount != nil}
	if b.Dependencies == nil {
		row.vouched = b.DependencyCount != nil && *b.DependencyCount == 0
		return row
	}
	row.edges = b.normalizedDependencies()
	if len(row.edges) != len(b.Dependencies) {
		return row
	}
	for _, edge := range row.edges {
		if edge.IssueID != b.ID {
			return row
		}
	}
	row.vouched = b.DependencyCount == nil || blocksEdgeCount(row.edges) == *b.DependencyCount
	return row
}

// blocksEdgeCount counts the edges of type blocks, the only type bd's
// dependency_count counts.
func blocksEdgeCount(edges []Dep) int {
	n := 0
	for _, edge := range edges {
		if edge.Type == "blocks" {
			n++
		}
	}
	return n
}

// inlineDependencyProjectionVerdict is what rows, one page of bd output, prove
// about the inline dependency projection: witnessed when a row bd said had
// blocks edges carried them, contradicted when a row's dependency_count and
// inline blocks edges disagree. beads[i] must be rows[i].toBead(), so the
// comparison is against the normalized edges a cache consumes. A row without
// the count testifies neither way.
func inlineDependencyProjectionVerdict(rows []bdIssue, beads []Bead) (witnessed, contradicted bool) {
	if len(rows) != len(beads) {
		return false, false
	}
	for i := range rows {
		if rows[i].DependencyCount == nil {
			continue
		}
		blocking := blocksEdgeCount(beads[i].Dependencies)
		if blocking != *rows[i].DependencyCount {
			return witnessed, true
		}
		if blocking > 0 {
			witnessed = true
		}
	}
	return witnessed, false
}

// ListingScopeCarriesEdges reports, positively, whether bd reading the store
// at dir with env serves listing rows selected with every edge: whether the
// scope is served by bd's own Dolt engine. That holds only when:
//   - env names no bd serve to read instead (BEADS_SERVER_URL);
//   - the scope's metadata.json, in BEADS_DIR when env names one and in
//     dir/.beads otherwise, through one .beads/redirect as bd follows it,
//     exists and reads as a JSON object;
//   - it names no backend, or exactly "dolt", and no database but "dolt".
//
// Anything else fails it: a served backend (http), a backend gc does not know,
// a name spelled any other way ("Dolt", "dolt "), doltlite, a second redirect,
// a file that is missing or does not read. A failure only costs the veto its
// dependency read. It is the positive form of the served-scope check: a scope
// is trusted for what it is, never for what it is not.
func ListingScopeCarriesEdges(dir string, env []string) bool {
	if listingEnvValue(env, "BEADS_SERVER_URL") != "" {
		return false
	}
	beadsDir := listingEnvValue(env, "BEADS_DIR")
	if beadsDir == "" {
		if strings.TrimSpace(dir) == "" {
			return false
		}
		beadsDir = filepath.Join(dir, ".beads")
	}
	return bdScopeListingCarriesEdges(beadsDir)
}

// listingEnvValue is the last value env gives key, trimmed.
func listingEnvValue(env []string, key string) string {
	value := ""
	for _, entry := range env {
		if k, v, ok := strings.Cut(entry, "="); ok && k == key {
			value = v
		}
	}
	return strings.TrimSpace(value)
}

// listingScopeCarriesEdges is ListingScopeCarriesEdges for this store: the
// scope at its dir, as BdStore's other scope checks read it
// (bdScopeNamesHTTPBackend), with the process environment its bd inherits.
func (s *BdStore) listingScopeCarriesEdges() bool {
	if s == nil || strings.TrimSpace(s.dir) == "" || strings.TrimSpace(os.Getenv("BEADS_SERVER_URL")) != "" {
		return false
	}
	return bdScopeListingCarriesEdges(filepath.Join(s.dir, ".beads"))
}

// bdScopeListingCarriesEdges is the metadata half of ListingScopeCarriesEdges
// for the .beads directory beadsDir.
func bdScopeListingCarriesEdges(beadsDir string) bool {
	if data, err := os.ReadFile(filepath.Join(beadsDir, "redirect")); err == nil {
		target := strings.TrimSpace(string(data))
		if target == "" {
			return false
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(beadsDir), target)
		}
		if _, err := os.Stat(filepath.Join(target, "redirect")); err == nil {
			return false
		}
		beadsDir = target
	}
	data, err := os.ReadFile(filepath.Join(beadsDir, "metadata.json"))
	if err != nil {
		return false
	}
	var meta map[string]json.RawMessage
	if err := json.Unmarshal(data, &meta); err != nil || meta == nil {
		return false
	}
	return metadataNamesOnly(meta, "backend", "dolt") && metadataNamesOnly(meta, "database", "dolt")
}

// metadataNamesOnly reports whether meta's key is absent, null, empty, or
// exactly want.
func metadataNamesOnly(meta map[string]json.RawMessage, key, want string) bool {
	raw, ok := meta[key]
	if !ok {
		return true
	}
	var value *string
	if err := json.Unmarshal(raw, &value); err != nil {
		return false
	}
	return value == nil || *value == "" || *value == want
}
