package beads

import (
	"errors"
	"fmt"
)

// ReadyWorkOutcomeVeto judges one candidate a `bd ready` read served against
// the gc.work_outcome=blocked veto. It returns the id of the blocker that
// withholds id, or "" when none does.
//
// It is filterReadyByWorkOutcome for a row that did not come through this
// store's Ready, such as a row a work query's own `bd ready` printed. Such a
// row has no witnessed inline projection to take its edges from: the witness
// (listIncludesCompleteDependencies) latches per store, on rows that store
// read. So the edges are read instead, by one dependency read of id
// (DepListBatch, whose records shape returns every edge id holds whatever its
// target), and only an edge the veto judges costs the one blocker read
// (workOutcomeVetoes). A row's dependency_count is never consulted: bd counts
// blocks edges only, and a waits-for or conditional-blocks edge is judged like
// a blocks edge.
//
// The verdict is filterReadyByWorkOutcome's narrow override, computed by the
// same code. id is withheld only by a ready-blocking dependency that is closed
// with the readiness work outcome blocked (ReadinessWorkOutcome, so a formula
// step whose control-plane step passed withholds nothing), and an absent
// blocker withholds nothing. A read that fails returns an error, never a
// verdict, and the caller must not take id on it.
//
// A backend that cannot batch dependency reads (ErrDepListBatchUnsupported) is
// read per anchor (DepList), the fallback every other DepListBatch caller
// takes. That answer omits an edge whose target has no row, which withholds
// nothing either way.
func (s *BdStore) ReadyWorkOutcomeVeto(id string) (string, error) {
	deps, err := s.readyWorkOutcomeEdges(id)
	if err != nil {
		return "", fmt.Errorf("reading the dependencies of %q: %w", id, err)
	}
	vetoedBy, err := s.workOutcomeVetoes(map[string][]Dep{id: deps})
	if err != nil {
		return "", err
	}
	return vetoedBy[id], nil
}

// readyWorkOutcomeEdges is ReadyWorkOutcomeVeto's dependency read: id's down
// edges, in one request.
func (s *BdStore) readyWorkOutcomeEdges(id string) ([]Dep, error) {
	batch, err := s.DepListBatch([]string{id})
	if err == nil {
		return batch[id], nil
	}
	if !errors.Is(err, ErrDepListBatchUnsupported) {
		return nil, err
	}
	return s.DepList(id, "down")
}
