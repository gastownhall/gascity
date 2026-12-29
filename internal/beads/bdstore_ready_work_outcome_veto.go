package beads

import (
	"errors"
	"fmt"
)

// ReadyWorkOutcomeVetoes judges candidates a `bd ready` read served against
// the gc.work_outcome=blocked veto, all of them together. It maps each id the
// veto withholds to the blocker that withholds it; an id the veto lets through
// has no entry.
//
// It is filterReadyByWorkOutcome for rows that did not come through this
// store's Ready, such as rows a work query's own `bd ready` printed. Such rows
// have no witnessed inline projection to take their edges from: the witness
// (listIncludesCompleteDependencies) latches per store, on rows that store
// read. So the edges are read instead, by one dependency read of every id
// (DepListBatch, whose records shape returns every edge an id holds whatever
// its target), and only the edges the veto judges cost a blocker read: one for
// every id together (workOutcomeVetoes). The cost is two requests however many
// ids are judged, and one when none of them has an edge the veto judges. A
// row's dependency_count is never consulted: bd counts blocks edges only, and a
// waits-for or conditional-blocks edge is judged like a blocks edge.
//
// The verdict is filterReadyByWorkOutcome's narrow override, computed by the
// same code. An id is withheld only by a ready-blocking dependency that is
// closed with the readiness work outcome blocked (ReadinessWorkOutcome, so a
// formula step whose control-plane step passed withholds nothing), and an
// absent blocker withholds nothing. A read that fails returns an error, never a
// verdict, for every id: the caller must take none of them on it.
//
// known carries the edges of ids whose rows the caller can vouch for: an entry,
// even an empty one, is that id's complete down-edge set, and those ids cost no
// dependency read. Only ids without an entry are read, so when every id has
// one the judgement is the blocker read alone.
//
// A backend that cannot batch dependency reads (ErrDepListBatchUnsupported) is
// read per anchor (DepList), the fallback every other DepListBatch caller
// takes, at one dependency read per id. That answer omits an edge whose target
// has no row, which withholds nothing either way.
func (s *BdStore) ReadyWorkOutcomeVetoes(ids []string, known map[string][]Dep) (map[string]string, error) {
	ids = uniqueNonEmpty(ids)
	if len(ids) == 0 {
		return nil, nil
	}
	deps := make(map[string][]Dep, len(ids))
	var unknown []string
	for _, id := range ids {
		if edges, ok := known[id]; ok {
			deps[id] = edges
			continue
		}
		unknown = append(unknown, id)
	}
	if len(unknown) > 0 {
		read, err := s.readyWorkOutcomeEdges(unknown)
		if err != nil {
			return nil, fmt.Errorf("reading the dependencies of %d candidate(s) starting at %q: %w", len(unknown), unknown[0], err)
		}
		for id, edges := range read {
			deps[id] = edges
		}
	}
	return s.workOutcomeVetoes(deps)
}

// readyWorkOutcomeEdges is ReadyWorkOutcomeVetoes's dependency read: the down
// edges of every id, in one request where the backend can batch.
func (s *BdStore) readyWorkOutcomeEdges(ids []string) (map[string][]Dep, error) {
	batch, err := s.DepListBatch(ids)
	if err == nil {
		return batch, nil
	}
	if !errors.Is(err, ErrDepListBatchUnsupported) {
		return nil, err
	}
	out := make(map[string][]Dep, len(ids))
	for _, id := range ids {
		deps, err := s.DepList(id, "down")
		if err != nil {
			return nil, err
		}
		out[id] = deps
	}
	return out, nil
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
	return out
}
