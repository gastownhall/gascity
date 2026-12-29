package main

// The gc.work_outcome=blocked veto on `gc hook --claim`.
//
// A blocker that closed recording gc.work_outcome=blocked does not satisfy its
// dependents: gc's readiness withholds them (beads.BdStore's Ready, the
// federated reader, the caching and native stores), and the controller counts
// none of them as demand. bd does not know the key. `bd ready` treats every
// closed blocker as satisfied, so the rows a work query reads through it carry
// the dependents anyway, and the claim tiers used to claim them. That is the
// single-store default: its generated work query reads `bd ready`. A split
// city's reads through `gc ready`, which vetoes in-process.
//
// So where the rows are bd's, the claim judges each candidate just before
// claiming it, and never the whole list up front: a candidate costs one
// dependency read, plus one blocker read when it has an edge the veto judges
// (beads.BdStore.ReadyWorkOutcomeVeto), and a verdict is read at most once per
// invocation. A candidate whose veto cannot be read is not claimed. When the
// invocation then claims nothing, it reports a failed store read and writes no
// drain, so the counted demand the seat did not claim stays visible.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// hookClaimWorkOutcomeVetoTimeout caps one candidate's veto read: its
// dependency read and its blocker read together. It is a budget of its own,
// apart from the claim CAS's reserved budget (hookClaimMutationBudget), and it
// leaves room for a loaded hosted store, where each of the two requests is a
// whole-store read that can take seconds. A read is also cut where the claim
// window ends (workOutcomeVetoContext).
var hookClaimWorkOutcomeVetoTimeout = 60 * time.Second

// workOutcomeVetoContext bounds one veto read by hookClaimWorkOutcomeVetoTimeout
// and by what is left of the claim window: a read that ends past the window
// serves a claim the window fence refuses anyway.
func (ops *hookClaimOps) workOutcomeVetoContext() (context.Context, context.CancelFunc) {
	budget := hookClaimWorkOutcomeVetoTimeout
	if left := ops.claimWindowOrDefault() - ops.invocationAge(); left < budget {
		budget = left
	}
	return context.WithTimeout(context.Background(), budget)
}

// hookClaimWorkQueryNeedsWorkOutcomeVeto reports whether the rows workQuery
// serves on a city of topology topo can include work the gc.work_outcome=blocked
// veto withholds, so that `gc hook --claim` must apply the veto itself
// (hookClaimOptions.WorkOutcomeVeto).
//
// It is false on a split city, whose generated query reads through `gc ready`
// (a custom query there reads one store, which gc hook already warns about:
// warnFederationBlindOverrides), and for a work query that reads through
// `gc ready` alone. Every other query is served by bd: the single-store
// generated query reads `bd ready`, and a custom query that runs bd at all
// (`bd ready`, `gc bd ready`, `bd list`, `bd query`) gets bd's readiness or
// none.
func hookClaimWorkQueryNeedsWorkOutcomeVeto(topo config.QueryTopology, workQuery string) bool {
	if topo.FederatedReady {
		return false
	}
	return !workQueryReadsOnlyThroughGCReady(workQuery)
}

// workQueryReadsOnlyThroughGCReady reports whether workQuery reads through
// `gc ready` and runs no bd reader beside it. The test is textual and errs
// toward bd: any "bd " in the command keeps the veto on.
func workQueryReadsOnlyThroughGCReady(workQuery string) bool {
	return strings.Contains(workQuery, "gc ready") && !strings.Contains(workQuery, "bd ")
}

// hookWorkOutcomeVerdictKey names one candidate in one store: the store's dir
// and BEADS_DIR, as the claim reaches it, and the bead id.
type hookWorkOutcomeVerdictKey struct {
	dir, beadsDir, id string
}

// hookWorkOutcomeVerdict is one candidate's veto read: the blocker that
// withholds it, or the error that left it unjudged.
type hookWorkOutcomeVerdict struct {
	blocker string
	err     error
}

// hookWorkOutcomeVerdicts holds one invocation's veto reads, so a candidate
// both claim tiers reach, or that a work query served twice, is read once.
// Nil records nothing, which is how a tier driven without applyDefaults reads.
type hookWorkOutcomeVerdicts struct {
	byKey map[hookWorkOutcomeVerdictKey]hookWorkOutcomeVerdict
}

func (v *hookWorkOutcomeVerdicts) lookup(key hookWorkOutcomeVerdictKey) (hookWorkOutcomeVerdict, bool) {
	if v == nil {
		return hookWorkOutcomeVerdict{}, false
	}
	verdict, ok := v.byKey[key]
	return verdict, ok
}

func (v *hookWorkOutcomeVerdicts) record(key hookWorkOutcomeVerdictKey, verdict hookWorkOutcomeVerdict) {
	if v == nil {
		return
	}
	if v.byKey == nil {
		v.byKey = make(map[hookWorkOutcomeVerdictKey]hookWorkOutcomeVerdict)
	}
	v.byKey[key] = verdict
}

// hookClaimWorkOutcomeVetoed reports whether a claim tier must pass over
// candidate, which the store at dir served: the gc.work_outcome=blocked veto
// withholds it, or its veto could not be read (err non-nil). It reads nothing
// unless opts.WorkOutcomeVeto is set, and nothing once the claim window is
// spent, since the tier refuses the candidate right after.
//
// Each tier calls it after its own eligibility filters and before its claim
// section, so only a candidate the tier would otherwise claim is ever read,
// in the order the tier tries them.
func hookClaimWorkOutcomeVetoed(candidate beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (bool, error) {
	if !opts.WorkOutcomeVeto || ops.claimWindowSpent() {
		return false, nil
	}
	key := hookWorkOutcomeVerdictKey{dir: dir, beadsDir: hookClaimEnvValue(opts.Env, "BEADS_DIR"), id: candidate.ID}
	verdict, read := ops.workOutcomeVerdicts.lookup(key)
	if !read {
		readVeto := ops.ReadWorkOutcomeVeto
		if readVeto == nil {
			readVeto = hookReadWorkOutcomeVetoWithBdStore
		}
		ctx, cancel := ops.workOutcomeVetoContext()
		blocker, err := readVeto(ctx, dir, opts.Env, candidate.ID)
		cancel()
		if err != nil {
			err = fmt.Errorf("judging %s against the gc.work_outcome=blocked veto: %w", candidate.ID, err)
		}
		verdict = hookWorkOutcomeVerdict{blocker: strings.TrimSpace(blocker), err: err}
		ops.workOutcomeVerdicts.record(key, verdict)
		switch {
		case verdict.err != nil:
			fmt.Fprintf(stderr, "gc hook --claim: skipping %s: %v\n", candidate.ID, verdict.err) //nolint:errcheck
		case verdict.blocker != "":
			fmt.Fprintf(stderr, "gc hook --claim: skipping %s: its blocker %s closed with gc.work_outcome=blocked\n", candidate.ID, verdict.blocker) //nolint:errcheck
		}
	}
	if verdict.err != nil {
		return true, verdict.err
	}
	return verdict.blocker != "", nil
}

// hookReadWorkOutcomeVetoWithBdStore is the default ReadWorkOutcomeVeto seam:
// the bd store at dir, read with the claim's own environment and bound to ctx.
func hookReadWorkOutcomeVetoWithBdStore(ctx context.Context, dir string, env []string, beadID string) (string, error) {
	return hookClaimBdStoreContext(ctx, dir, env, "").ReadyWorkOutcomeVeto(beadID)
}

// reportHookClaimVetoUnread ends an invocation that claimed nothing while a
// served candidate's veto could not be read. It is a failed store read,
// reported as the claim path reports every one (reportClaimWorkQueryFailure),
// and never a drain: the store served work this seat could not judge, so
// draining it as idle would hide the demand it was spawned for.
func reportHookClaimVetoUnread(err error, stderr io.Writer) int {
	return reportClaimWorkQueryFailure(fmt.Errorf("claimed nothing: %w", err), stderr)
}
