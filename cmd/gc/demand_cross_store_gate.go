package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
)

// The cross-store gate on pool demand (#8360): on a split city every ready
// snapshot demand counts is passed through the rule `gc ready` applies
// (readywork.LegGate), so the controller and a seat agree row for row. Judging
// a row reads the stores that may hold its blockers, so it is remote I/O.
// Legacy judges inside its demand pass under crossStoreGateDeadline
// (readyDemandCache.gateSnapshot). The v2 pass does no remote I/O (CONTRACT v5
// R4): the external-reads lane judges each leg's snapshot off the pass and
// records it gated (allocator_backstop_lane.go), and the pass serves a gate
// leg's Ready from that recording, except for the rows of an exact leg whose
// readiness the rule leaves to the leg's own verdict, which it judges from the
// leg's cache (v2DemandReads.ReadyAll).

// crossStoreGateDeadline bounds how long one judgment of a store's ready
// snapshot may take. The gate's reads take no context, so a read still in
// flight when it passes runs on and its answer is dropped; the snapshot is
// then kept ungated and reported partial, which retains and blocks creates
// rather than under-counting demand (see readyDemandCache).
const crossStoreGateDeadline = 10 * time.Second

// crossStoreGateLegs returns the ready legs `gc ready` federates for the city,
// split or not (ready): the legs demand judges workflow input over
// (readywork.InputAdmission). gate is those legs on a split city, the legs its
// demand is gated over, and nil on a city that relocates nothing. A topology
// that cannot be planned has neither; its readers report the refusal
// themselves.
//
// The legs are planned over the city's registered WORK store
// (censusWorkLeg), not the store handed in: every caller hands the sessions
// store, which on a split city is the binding itself, and a plan whose work leg
// is the binding has no binding leg left, so the gate never armed (#8360 review,
// Finding 2). The census plans the legs demand reads over the same store, so
// the snapshots demand gates are the legs' own stores.
func crossStoreGateLegs(cityPath string, cfg *config.City, cityStore beads.Store, rigStores map[string]beads.Store, suspendedRigPaths map[string]bool) (gate, ready []readywork.Leg) {
	if cityStore == nil {
		return nil, nil
	}
	legs, err := readyLegsForTopology(residencyTopologyForCity(cityPath, cfg, censusWorkLeg(cityPath, cityStore), servingRigStores(cfg, rigStores, suspendedRigPaths))) // residency:allow — the same planned legs `gc ready` federates, so demand gates exactly as serve does
	if err != nil {
		return nil, nil
	}
	return splitGateLegs(legs), legs
}

// splitGateLegs returns legs when they are a split city's (readywork.IsSplit),
// the legs its demand is gated over, and nil otherwise.
func splitGateLegs(legs []readywork.Leg) []readywork.Leg {
	if !readywork.IsSplit(legs) {
		return nil
	}
	return legs
}

// withholdInputRows drops the rows whose workflow input judge withholds
// (readywork.InputAdmission). A row whose judgment fails is kept: demand is
// never under-counted from a read hiccup (see readyDemandCache), and the hook
// refuses to claim it. rows may alias a shared snapshot, so a result that
// drops a row is a new slice.
func withholdInputRows(rows []beads.Bead, judge func(beads.Bead) (readywork.InputVerdict, error)) ([]beads.Bead, error) {
	var out []beads.Bead
	var errs []error
	for i, row := range rows {
		verdict, err := judge(row)
		if err != nil {
			errs = append(errs, fmt.Errorf("bead %s: %w", row.ID, err))
		}
		withheld := err == nil && verdict.Withheld
		switch {
		case withheld && out == nil:
			out = append(make([]beads.Bead, 0, len(rows)-1), rows[:i]...)
		case !withheld && out != nil:
			out = append(out, row)
		}
	}
	var partial error
	if len(errs) > 0 {
		partial = &beads.PartialResultError{Op: "controller ready demand input admission", Err: errors.Join(errs...)}
	}
	if out == nil {
		return rows, partial
	}
	return out, partial
}

// admitInputRows drops the rows whose workflow input admission withholds
// (withholdInputRows), keeping a row whose judgment fails and marking the
// snapshot partial. It is bounded by deadline as the cross-store gate is
// (gateReadyRows): a judgment that outlives it keeps the rows as handed and
// reports a partial result, so one stalled input-chain read never holds the
// pass and demand is never under-counted from it.
func admitInputRows(admission *readywork.InputAdmission, rows []beads.Bead, readErr error, deadline time.Duration) ([]beads.Bead, error) {
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	type judged struct {
		rows []beads.Bead
		err  error
	}
	done := make(chan judged, 1)
	go func() {
		kept, err := withholdInputRows(rows, func(row beads.Bead) (readywork.InputVerdict, error) {
			return admission.Judge(ctx, row)
		})
		done <- judged{kept, err}
	}()
	select {
	case j := <-done:
		return j.rows, joinGateErr(readErr, j.err)
	case <-ctx.Done():
		return rows, joinGateErr(readErr, &beads.PartialResultError{
			Op:  "controller ready demand input admission",
			Err: fmt.Errorf("%w (%s)", errCrossStoreGateDeadline, deadline),
		})
	}
}

// recordInputHoldsWithin records admission's judgment of the workflows of
// rows (readywork.InputAdmission.Record) for the v2 pass, bounded by deadline
// as the cross-store gate is (gateReadyRows). A judgment that outlives it, or
// panics, records no holds and reports a partial result: the pass then keeps
// every row as judged by no one, so a stalled input-chain read never holds a
// leg's recording back and demand is never under-counted from it, as the
// legacy pass keeps its snapshot (admitInputRows).
func recordInputHoldsWithin(admission *readywork.InputAdmission, rows []beads.Bead, deadline time.Duration) (readywork.InputHolds, error) {
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	type recorded struct {
		holds readywork.InputHolds
		err   error
	}
	done := make(chan recorded, 1)
	go func() {
		holds, err := guardedRead(func() (readywork.InputHolds, error) { return admission.Record(ctx, rows), nil })
		done <- recorded{holds, err}
	}()
	var judgeErr error
	select {
	case r := <-done:
		if r.err == nil {
			return r.holds, nil
		}
		judgeErr = r.err
	case <-ctx.Done():
		judgeErr = fmt.Errorf("%w (%s)", errCrossStoreGateDeadline, deadline)
	}
	return readywork.InputHolds{}, &beads.PartialResultError{Op: "controller ready demand input admission", Err: judgeErr}
}

// crossStoreGateLeg returns the index of the gate leg that is store, compared
// behind the bead-policy front door (demandLabelKey), or -1.
func crossStoreGateLeg(legs []readywork.Leg, store beads.Store) int {
	if store == nil {
		return -1
	}
	key := demandLabelKey(store)
	for i, leg := range legs {
		if leg.Store != nil && demandLabelKey(leg.Store) == key {
			return i
		}
	}
	return -1
}

// errCrossStoreGateDeadline is a judgment that did not finish within
// crossStoreGateDeadline.
var errCrossStoreGateDeadline = errors.New("cross-store gate: judging the snapshot exceeded its deadline")

// gateReadyRows applies the cross-store rule to rows, the ready snapshot
// legs[own] served (readErr is that read's error), waiting at most deadline.
// It returns the rows to count and the gate's own failure, which the caller
// joins with readErr. A snapshot whose read failed outright is returned as
// read. A judgment that fails, panics or runs out of time keeps the ungated
// rows and fails as a partial result: demand must never be under-counted from
// a read hiccup (see readyDemandCache).
func gateReadyRows(gate *readywork.LegGate, own int, rows []beads.Bead, readErr error, deadline time.Duration) ([]beads.Bead, error) {
	if gate == nil || own < 0 || (readErr != nil && !beads.IsPartialResult(readErr)) {
		return rows, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	type judged struct {
		rows []beads.Bead
		err  error
	}
	done := make(chan judged, 1)
	go func() {
		gated, err := guardedRead(func() ([]beads.Bead, error) { return gate.Gate(ctx, own, rows) })
		done <- judged{gated, err}
	}()
	var gateErr error
	select {
	case j := <-done:
		if j.err == nil {
			return j.rows, nil
		}
		gateErr = j.err
	case <-ctx.Done():
		gateErr = fmt.Errorf("%w (%s)", errCrossStoreGateDeadline, deadline)
	}
	return rows, &beads.PartialResultError{Op: "controller ready demand cross-store gate", Err: gateErr}
}

// joinGateErr adds a gate failure to a snapshot read's own error, keeping the
// read's error as it is when the gate did not fail.
func joinGateErr(readErr, gateErr error) error {
	if gateErr == nil {
		return readErr
	}
	return errors.Join(readErr, gateErr)
}
