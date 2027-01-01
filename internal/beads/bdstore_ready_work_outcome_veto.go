package beads

import (
	"errors"
	"fmt"
	"slices"
	"sync"
)

// WorkOutcomeVerdicts is one judgement of candidates against the
// gc.work_outcome=blocked veto (ReadyWorkOutcomeVerdicts). Each candidate has
// one verdict: withheld, unjudged, or neither, which lets it through.
type WorkOutcomeVerdicts struct {
	// Withheld maps each candidate the veto withholds to the blocker that
	// withholds it.
	Withheld map[string]string
	// Unjudged maps each candidate whose verdict could not be read to why. The
	// caller must not take one on it. An error wrapping
	// ErrWorkOutcomeUnjudgeable will not change on a second read.
	Unjudged map[string]error
}

// ErrWorkOutcomeUnjudgeable marks an unjudged candidate that reading again
// cannot judge: its store refuses the dependency read and its row vouches for
// no edges, or its blocker's id is one no exact bd query can carry.
var ErrWorkOutcomeUnjudgeable = errors.New("its veto cannot be read from this store")

// FirstUnjudged returns the first of ids, in order, whose verdict could not be
// read, and why; "" when every one of them was judged.
func (v WorkOutcomeVerdicts) FirstUnjudged(ids []string) (string, error) {
	for _, id := range ids {
		if err := v.Unjudged[id]; err != nil {
			return id, err
		}
	}
	return "", nil
}

// ReadyWorkOutcomeVerdicts judges ids, candidates a bd listing served, against
// the gc.work_outcome=blocked veto, all of them together, and returns a
// verdict for each.
//
// It is the judgement Ready applies to its own rows (withholdByWorkOutcome),
// for rows that did not come through this store's Ready, such as rows a work
// query's own `bd ready` printed: rows is what those rows say about their own
// edges (ParseListingRows), and the zero value, for rows gc did not shape,
// vouches for none of them. The edges of a candidate whose row vouches for
// them on a licensed listing are taken from the row; every other candidate's
// are read, by one dependency read of them all (readyWorkOutcomeEdges). Only
// the edges the veto judges cost a blocker read, one for every candidate
// together (workOutcomeJudgement). On bd's own Dolt engine, then, a judgement
// is the blocker read alone, and nothing when no candidate has a judged edge;
// elsewhere it is two requests however many candidates are judged.
//
// The verdict is filterReadyByWorkOutcome's narrow override, computed by the
// same code. A candidate is withheld only by a ready-blocking dependency that
// is closed with the readiness work outcome blocked (ReadinessWorkOutcome, so
// a formula step whose control-plane step passed withholds nothing), and an
// absent blocker withholds nothing. A read that fails leaves unjudged exactly
// the candidates it would have judged: a failed dependency read the
// candidates it read, a failed blocker read the candidates with an edge to a
// blocker it did not confirm. Every other candidate keeps its verdict.
func (s *BdStore) ReadyWorkOutcomeVerdicts(ids []string, rows ListingRows) WorkOutcomeVerdicts {
	verdicts := WorkOutcomeVerdicts{Withheld: map[string]string{}, Unjudged: map[string]error{}}
	ids = uniqueNonEmpty(ids)
	if len(ids) == 0 {
		return verdicts
	}
	deps := make(map[string][]Dep, len(ids))
	var unknown []string
	for _, id := range ids {
		if edges, ok := rows.trusted(id); ok {
			deps[id] = edges
			continue
		}
		unknown = append(unknown, id)
	}
	if len(unknown) > 0 {
		read, unread := s.readyWorkOutcomeEdges(unknown, rows)
		for id, edges := range read {
			deps[id] = edges
		}
		for id, err := range unread {
			verdicts.Unjudged[id] = fmt.Errorf("reading the dependencies of %s: %w", id, err)
		}
	}
	withheld, unjudged := s.workOutcomeJudgement(deps)
	for id, blocker := range withheld {
		verdicts.Withheld[id] = blocker
	}
	for id, err := range unjudged {
		verdicts.Unjudged[id] = err
	}
	return verdicts
}

// readyWorkOutcomeEdges is ReadyWorkOutcomeVerdicts's dependency read: the
// down edges of every id, in one request where the backend can batch, and the
// ids it could not read, each with why.
//
// A backend that cannot batch (ErrDepListBatchUnsupported) is read per anchor
// (DepList), the fallback every other DepListBatch caller takes, at one
// request per id; that answer omits an edge whose target has no row, which
// withholds nothing either way, and an anchor that fails leaves that id alone
// unread. A backend that refuses the relation read outright (the bd/Postgres
// backend answers `operation "IssueRelations" not supported`) has no answer to
// give, but its rows still carry their edges inline: each id whose row vouches
// for its edges takes them from the row, as cmd/gc's sourceDepReader does for
// the same adapter, and the scope is not asked again in this process
// (bdRelationReadsRefused). An id whose row vouches for nothing is then
// unjudgeable.
func (s *BdStore) readyWorkOutcomeEdges(ids []string, rows ListingRows) (map[string][]Dep, map[string]error) {
	unread := make(map[string]error)
	if refusal := s.relationReadRefusal(); refusal != nil {
		return inlineWorkOutcomeEdges(ids, rows, refusal, unread), unread
	}
	batch, err := s.DepListBatch(ids)
	if err == nil {
		out := make(map[string][]Dep, len(ids))
		for _, id := range ids {
			out[id] = batch[id]
		}
		return out, unread
	}
	if !errors.Is(err, ErrDepListBatchUnsupported) {
		for _, id := range ids {
			unread[id] = err
		}
		return nil, unread
	}
	out := make(map[string][]Dep, len(ids))
	for i, id := range ids {
		deps, err := s.DepList(id, "down")
		if err == nil {
			out[id] = deps
			continue
		}
		if isBdOperationUnsupported(err) {
			s.noteRelationReadRefusal(err)
			for id, edges := range inlineWorkOutcomeEdges(ids[i:], rows, err, unread) {
				out[id] = edges
			}
			break
		}
		unread[id] = err
	}
	return out, unread
}

// inlineWorkOutcomeEdges takes each id's edges from the row that vouches for
// them, for a store that refuses relation reads, and records every id whose
// row vouches for none as unjudgeable.
func inlineWorkOutcomeEdges(ids []string, rows ListingRows, refusal error, unread map[string]error) map[string][]Dep {
	out := make(map[string][]Dep, len(ids))
	for _, id := range ids {
		if edges, ok := rows.vouched(id); ok {
			out[id] = edges
			continue
		}
		unread[id] = fmt.Errorf("%w: the store refuses dependency reads (%w) and the row carries no edges it vouches for", ErrWorkOutcomeUnjudgeable, refusal)
	}
	return out
}

// bdRelationReadsRefused latches, per scope, the refusal of a backend that does
// not implement relation reads at all, so a process reading it again goes
// straight to its rows' inline edges instead of spending a refused request on
// every judgement. Keyed like the other per-scope guards (scopeGuardKey).
var bdRelationReadsRefused sync.Map // map[string]error

func (s *BdStore) relationReadRefusal() error {
	if refusal, ok := bdRelationReadsRefused.Load(scopeGuardKey(s.dir)); ok {
		return refusal.(error)
	}
	return nil
}

func (s *BdStore) noteRelationReadRefusal(err error) {
	bdRelationReadsRefused.LoadOrStore(scopeGuardKey(s.dir), err)
}

// withholdByWorkOutcome is Ready's gc.work_outcome=blocked veto over its own
// candidates, judged with what their rows say about their edges (rows): the
// candidates it keeps, in order, and the first error that left a candidate
// unjudged, which withholds that candidate alone.
//
// One kind of row is let through unjudged: a row that carries no edge field at
// all, on a scope this store cannot license (neither bd's own Dolt engine nor
// a listing seen to carry edges inline). Reading its edges would put a
// dependency read under every live Ready of a scope whose bd prints no edge
// data, which the cache's prime, reconcile and ready fallback over such a
// scope are pinned never to spend (bdstore_inline_deps.go). No bd gc supports
// prints a ready row without dependency_count, so on a supported bd every
// candidate is judged; `gc hook --claim` reads such a row's edges.
func (s *BdStore) withholdByWorkOutcome(candidates []Bead, rows ListingRows) ([]Bead, error) {
	if len(candidates) == 0 {
		return candidates, nil
	}
	ids := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if rows.licensed || rows.testified(c.ID) {
			ids = append(ids, c.ID)
		}
	}
	verdicts := s.ReadyWorkOutcomeVerdicts(ids, rows)
	kept := make([]Bead, 0, len(candidates))
	for _, c := range candidates {
		if _, withheld := verdicts.Withheld[c.ID]; withheld {
			continue
		}
		if _, unjudged := verdicts.Unjudged[c.ID]; unjudged {
			continue
		}
		kept = append(kept, c)
	}
	_, err := verdicts.FirstUnjudged(ids)
	return kept, err
}

// uniqueNonEmpty returns ids without blanks or repeats, in first-seen order.
func uniqueNonEmpty(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return slices.Clip(out)
}
