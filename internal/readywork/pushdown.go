package readywork

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"sync/atomic"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/fanout"
	"github.com/gastownhall/gascity/internal/storeref"
)

// Pushdown: what each leg is asked, so that it reads only the rows the answer
// can contain.
//
// Without it, every leg returns its WHOLE ready set and the predicates are
// applied here: on a city with eleven thousand ready beads, a claim tier asking
// for the one bead assigned to it read all eleven thousand from every store,
// then kept one. The pushed predicates make each leg's read selective.
//
// # Each pushed predicate is no stricter than the Go filter
//
// A store may narrow by a pushed predicate or ignore it (beads.ReadyQuery's
// advisory contract); either way the predicate is re-applied to the merged set
// by compiled.matches, which stays the authority. What pushing must never do is
// drop a row the Go filter keeps, so a predicate is pushed only where every
// backend's comparison is provably the Go comparison:
//
//   - --assignee and --unassigned compare the stored assignee exactly in Go, as
//     `bd ready` and every store's own Assignee filter do.
//   - --metadata-field key=value is pushed only when the value is not itself a
//     JSON text and the key is in bd's key grammar. The SQL backends compare
//     JSON_UNQUOTE(JSON_EXTRACT(metadata, '$."key"')) with the value, which is
//     the Go string comparison for a stored JSON string; for a value that is a
//     JSON literal (true, 42, null, an object) the two can disagree, and a key
//     outside the grammar is refused by the backend rather than matched.
//   - --exclude-type (bd expands type aliases), --exclude-label (bd normalizes
//     labels) and bare-key --metadata-field are never pushed.
//
// # The limit is pushed only where it is the same top N
//
// Under the canonical order and --sort oldest, a store that can cut its ready
// set in that order after every readiness veto (beads.OrderedReadyReader) is
// asked for its first Limit+boundedSlack rows instead of all of them. Every leg
// that returned fewer rows than it was asked for returned all of them, and a
// leg is asked again for more while fewer than the limit of its rows pass the
// Go-only predicates and survive the merge (boundedRead), so each leg's top N
// is in hand and the merged top N is the city's.
//
// --sort newest is never pushed: no store cuts in that order.
//
// # Co-resident ids
//
// Both kinds of narrowing rest on one more fact: no id is held by two legs.
// Work legs mint disjoint id namespaces and nothing copies a work bead from one
// to another, and an id in a class binding's reserved namespace belongs to the
// binding alone. The exception is the class binding's work-shaped ids: `gc
// storage migrate` copies beads into the binding under their original ids and
// then clears the work store's copies, but a copy survives wherever that clear
// has not run: a city migrated by a build that kept its source, or a clear
// that did not finish. An unbounded read keeps the work store's copy (first
// leg wins) and the predicates judge THAT copy. A narrowed read can go wrong
// over such a relic in two directions:
//
//   - It can leave the work store's copy behind (a predicate it fails, or a
//     bound it falls past) and serve the binding's. So when the binding serves
//     a row of the answer under a work-shaped id, the earlier legs are asked
//     whether they hold it, and if one does, or cannot say, the answer is read
//     again without any narrowing (readNarrowed). The first such answer stops
//     the asking (narrowedAnswerIsExact).
//   - It can count the binding's relic toward the binding's bound and then
//     drop the relic for the work store's copy in the merge, ending the
//     binding's read before rows of its own the answer needs. So a relic never
//     counts toward a bound (mergeKeeps).
//
// On a migrated city both concern the relics alone; the binding's own rows,
// every routed graph step included, need no check.
//
// The reserved-namespace half of that fact holds only while no work leg's
// prefix shadows a reserved one, and config only warns about a work prefix
// that does (config.ReservedPrefixWarnings). A city that ignored the warning
// and split anyway holds its relics under reserved-shaped ids. mergeKeeps
// trusts those, so they count toward the binding's bound and are never
// probed, and a narrowed read on such a city can differ from the plain one.
// Leaving every shadowed prefix out of the binding leg's ReservedPrefixes
// would close that gap (ga-xdtyo2).

// boundedSlack is how many rows past the limit a bounded leg read asks for.
// It absorbs the rows a Go-only predicate drops without a second read, and any
// difference between a store's order and the Go order at the cut, which can only
// be a tie broken differently.
const boundedSlack = 20

// metadataKeyGrammar is bd's metadata key grammar (storage.ValidateMetadataKey).
// A key outside it is refused by the backend instead of matched, so it is not
// pushed.
var metadataKeyGrammar = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_./]*$`)

// pushableMetadata reports whether f can be pushed into a store's ready read
// with the Go comparison's semantics (see the package comment above).
func pushableMetadata(f metadataFieldFilter) bool {
	return !f.present && metadataKeyGrammar.MatchString(f.key) && !json.Valid([]byte(f.value))
}

// readyReadQuery is the ready query every leg is asked: the federated tier and
// the pushable predicates.
func readyReadQuery(c compiled) beads.ReadyQuery {
	q := beads.ReadyQuery{
		Assignee:   c.assignee,
		TierMode:   beads.FederatedReadTier,
		Unassigned: c.query.Unassigned,
	}
	for _, f := range c.metadata {
		if !pushableMetadata(f) {
			continue
		}
		if q.MetadataEquals == nil {
			q.MetadataEquals = make(map[string]string, len(c.metadata))
		}
		// Two values for one key match nothing in Go; pushing either one still
		// returns a superset of nothing.
		q.MetadataEquals[f.key] = f.value
	}
	return q
}

// boundedOrder reports the order a bounded leg read cuts in, or false when the
// limit is not pushed at all.
func boundedOrder(c compiled) (beads.ReadyOrder, bool) {
	if c.query.Limit <= 0 {
		return 0, false
	}
	switch c.sort {
	case "":
		return beads.ReadyOrderCanonical, true
	case SortOldest:
		return beads.ReadyOrderOldest, true
	default:
		return 0, false
	}
}

// readyRead reads one leg's whole ready set for q, live. A refusal of q's
// metadata filter is the leg's empty answer (notice.go).
func readyRead(q beads.ReadyQuery) legRead {
	return func(_ context.Context, leg Leg) legResult {
		rows, err := beads.LiveFor(leg.Store).Ready(q)
		if err != nil && refusesMetadataFilter(q, err) {
			return legResult{refused: err}
		}
		return legResult{rows: rows, err: err}
	}
}

// readReadyCandidates reads the ready arm: each leg asked with the pushed
// predicates and, where it is exact, a pushed limit.
func readReadyCandidates(ctx context.Context, legs []Leg, c compiled, cs *crossStore) ([]beads.Bead, map[string]int, error) {
	plain := readyRead(beads.ReadyQuery{TierMode: beads.FederatedReadTier})
	q := readyReadQuery(c)
	order, bounded := boundedOrder(c)
	var narrowed legRead
	switch {
	case bounded:
		narrowed = boundedRead(c, q, order, cs)
	case predicatesPushed(q):
		narrowed = readyRead(q)
	default:
		return federate(ctx, legs, plain)
	}
	items, owners, refused, err := readNarrowed(ctx, legs, c, narrowed, plain)
	if cs != nil {
		cs.refused = refused
	}
	return items, owners, err
}

// predicatesPushed reports whether q asks a leg for less than its whole ready
// set.
func predicatesPushed(q beads.ReadyQuery) bool {
	return q.Assignee != "" || q.Unassigned || len(q.MetadataEquals) > 0
}

// readNarrowed reads every leg with narrowed, a read that asks each leg for
// less than plain does, and answers from it when that answer is provably the
// one plain gives; otherwise it reads every leg with plain.
//
// The only way a narrowed read can answer differently is through first-leg-wins
// dedupe over an id two legs hold: a migrated bead's copy in the work store it
// was minted in, and its copy in the class binding it migrated to. An unbounded
// plain read keeps the work store's copy, and the predicates then judge THAT
// copy. A narrowed read can leave the work store's copy behind (a predicate it
// fails, or a bound it falls past) and serve the binding's instead. So when the
// binding serves a row of the answer under a work-shaped id, every earlier leg
// that was narrowed is asked whether it holds that id; if one does, or cannot
// say, the answer is read again with plain. The other direction, a bounded
// binding read ended by relics the merge then drops, cannot occur while no work
// prefix shadows a reserved one: boundedRead counts only the rows mergeKeeps
// trusts (Co-resident ids above).
//
// A leg whose store refused the narrowed read's metadata filter answers empty
// (notice.go), and refused reports which legs did. Such a leg is reported to
// ctx's observers once the read has not failed, and is never listed again for
// the read, with its filter or without: the plain fallback skips it. It is
// asked by id only for a migration relic a binding serves behind it
// (withholdRefusedCopies).
//
// The probes of the legs that were not refused stop at the first held id. They
// are not capped: a plain read is a whole, unlimited ready read of every leg,
// so only a held or unknown id sends the read there. The probes of a refused
// leg never stop early: each held id they find is withheld, so every one is
// judged.
func readNarrowed(ctx context.Context, legs []Leg, c compiled, narrowed, plain legRead) ([]beads.Bead, map[string]int, []bool, error) {
	results := readLegs(ctx, legs, narrowed)
	if err := firstLegError(legs, results); err != nil {
		return nil, nil, nil, err
	}
	var refused []bool
	for i, res := range results {
		if res.refused == nil {
			continue
		}
		if refused == nil {
			refused = make([]bool, len(legs))
		}
		refused[i] = true
	}
	items, owners := merge(results)
	if !narrowedAnswerIsExact(ctx, legs, c, items, owners, refused) {
		results = readLegsSkipping(ctx, legs, plain, refused)
		if err := firstLegError(legs, results); err != nil {
			return nil, nil, nil, err
		}
		items, owners = merge(results)
	}
	if refused != nil {
		items = withholdRefusedCopies(ctx, legs, c, items, owners, refused)
	}
	for i, r := range refused {
		if r {
			ReportLegNotice(ctx, LegNotice{Leg: legs[i].Label, Reason: NoticeMetadataFilterUnsupported})
		}
	}
	return items, owners, refused, nil
}

// withholdRefusedCopies drops from items every row a class binding serves
// under a work-shaped id (a migration relic, mergeKeeps) that a refused leg
// ahead of it holds, or cannot say it does not: a plain read would have kept
// that leg's copy and judged it, and that copy is not in hand. The refused leg
// is asked by id (Get), never listed, so its rows are still never read without
// the filter it refused. It looks at every candidate the predicates keep, not
// only the first Limit, and so does narrowedAnswerIsExact's probe of the other
// earlier legs whenever a leg was refused: a row that moves up into the first
// Limit after a withheld one has been checked by both.
//
// It judges the relics the read RETURNS. A relic a stranding binding withholds
// from its own ready read is added later, by addStranded, and is not probed
// here; that gap is not specific to a refused leg (gastownhall/gascity#10339).
func withholdRefusedCopies(ctx context.Context, legs []Leg, c compiled, items []beads.Bead, owners map[string]int, refused []bool) []beads.Bead {
	type probe struct {
		leg int
		id  string
	}
	var probes []probe
	for _, row := range c.filter(slices.Clone(items)) {
		src := owners[row.ID]
		if mergeKeeps(legs[src], row.ID) {
			continue
		}
		for i := range src {
			if i < len(refused) && refused[i] {
				probes = append(probes, probe{leg: i, id: row.ID})
			}
		}
	}
	if len(probes) == 0 {
		return items
	}
	held := make([]bool, len(probes))
	fanout.Bounded(len(probes), LegFanOut, func(i int) {
		if ctx.Err() != nil {
			held[i] = true
			return
		}
		_, err := beads.LiveFor(legs[probes[i].leg].Store).Get(probes[i].id)
		held[i] = !errors.Is(err, beads.ErrNotFound)
	})
	withheld := make(map[string]bool)
	for i, p := range probes {
		if held[i] {
			withheld[p.id] = true
		}
	}
	if len(withheld) == 0 {
		return items
	}
	kept := items[:0]
	for _, row := range items {
		if withheld[row.ID] {
			delete(owners, row.ID)
			continue
		}
		kept = append(kept, row)
	}
	return kept
}

// boundedRead asks one leg for its first Limit+boundedSlack ready rows in order,
// and asks again for more, unless ctx has ended, while the rows the answer can
// use fall short of the limit: rows the Go-only predicates keep and the merge
// keeps too (mergeKeeps). A relic the merge drops for an earlier leg's copy is
// not a row in hand, and counting it could end a binding's read before rows of
// its own the answer needs. A store that cannot cut in order returns its whole
// set.
//
// On a split city a row a cross-store blocker holds is not a row in hand either
// (crossstore.go), so it does not count toward the limit: a leg whose top rows
// are held widens its own cut, step by step, until enough of its rows can be
// served, and no leg's whole ready set is re-read for it.
func boundedRead(c compiled, q beads.ReadyQuery, order beads.ReadyOrder, cs *crossStore) legRead {
	limit := c.query.Limit
	return func(ctx context.Context, leg Leg) legResult {
		want := limit + boundedSlack
		var rows []beads.Bead
		for {
			bq := q
			bq.Limit = want
			prev := rows
			var ordered bool
			var err error
			rows, ordered, err = beads.ReadyOrdered(leg.Store, bq, order)
			if err != nil {
				if refusesMetadataFilter(bq, err) {
					// The leg answers what an earlier cut served, which is
					// nothing on the first one (notice.go).
					return legResult{rows: prev, refused: err}
				}
				return legResult{err: err}
			}
			if !ordered || len(rows) < want {
				return legResult{rows: rows}
			}
			var usable []beads.Bead
			for _, b := range rows {
				if mergeKeeps(leg, b.ID) && c.matches(b) {
					usable = append(usable, b)
				}
			}
			kept := len(usable)
			if cs != nil && kept >= limit {
				blocked, err := cs.blockedRows(ctx, cs.legIndex(leg.Store), usable)
				if err != nil {
					return legResult{err: err}
				}
				for _, b := range usable {
					if blocked[b.ID] {
						kept--
					}
				}
			}
			if kept >= limit {
				return legResult{rows: rows}
			}
			if err := ctx.Err(); err != nil {
				return legResult{err: err}
			}
			want *= 4
		}
	}
}

// narrowedAnswerIsExact reports whether a narrowed read's answer is the plain
// read's: true unless a row the answer takes from a class binding, under an id
// outside the binding's reserved namespaces, is also held by an earlier leg. A
// leg that cannot say whether it holds the id counts as holding it, and so does
// a leg whose probe comes after ctx has ended. A leg the read refused
// (refused[i]) is not probed here: a plain read does not read it either, and
// withholdRefusedCopies judges the rows it may hold. When a leg was refused,
// the answer is not cut to Limit before probing: withholdRefusedCopies can
// drop rows of the top Limit, and every candidate that can move up into it is
// probed here too.
//
// One held id settles the answer (it is not exact), so the probes stop at the
// first one: a probe that starts after another has found its id held skips its
// read. The probe set is not capped: going plain instead would trade point
// reads for a whole, unlimited ready read of every leg, which costs more rows
// and bytes, and on the in-process http lane can be refused outright past the
// client's unlimited-read cap. The early stop is this function's alone:
// withholdRefusedCopies withholds each held id it finds, so it judges every
// probe.
func narrowedAnswerIsExact(ctx context.Context, legs []Leg, c compiled, items []beads.Bead, owners map[string]int, refused []bool) bool {
	answer := c.filter(items)
	c.order(answer)
	// With a refused leg, withholdRefusedCopies may drop rows of the top Limit
	// afterwards, and rows past it then move up, so every candidate the
	// predicates keep is probed: a row that moves up has been checked.
	if c.query.Limit > 0 && len(answer) > c.query.Limit && !slices.Contains(refused, true) {
		answer = answer[:c.query.Limit]
	}
	type probe struct {
		leg int
		id  string
	}
	var probes []probe
	for _, row := range answer {
		src := owners[row.ID]
		if mergeKeeps(legs[src], row.ID) {
			continue
		}
		for i := range src {
			if i < len(refused) && refused[i] {
				continue
			}
			probes = append(probes, probe{leg: i, id: row.ID})
		}
	}
	// held is shared across the probes, unlike fanout.Bounded's usual
	// own-index writes: it is an atomic, and every probe only ever sets it.
	var held atomic.Bool
	fanout.Bounded(len(probes), LegFanOut, func(i int) {
		if held.Load() {
			return
		}
		if ctx.Err() != nil {
			held.Store(true)
			return
		}
		_, err := beads.LiveFor(legs[probes[i].leg].Store).Get(probes[i].id)
		if !errors.Is(err, beads.ErrNotFound) {
			held.Store(true)
		}
	})
	return !held.Load()
}

// mergeKeeps reports whether no earlier leg can hold id, so the merge is sure
// to keep leg's copy of it: every id a work leg holds, and every id in one of a
// class binding's reserved namespaces. Only a binding's work-shaped ids, the
// relics an uncleared migration leaves, can lose to an earlier leg's copy;
// reserved-shaped ids can too where a work prefix shadows a reserved one (see
// Co-resident ids above).
func mergeKeeps(leg Leg, id string) bool {
	return !leg.ClassBinding || inAnyNamespace(id, leg.ReservedPrefixes)
}

// inAnyNamespace reports whether id is in one of the prefixes' namespaces: the
// prefix itself, or the prefix followed by "-" (storeref.IDInNamespace).
func inAnyNamespace(id string, prefixes []string) bool {
	for _, p := range prefixes {
		if storeref.IDInNamespace(id, p) {
			return true
		}
	}
	return false
}
