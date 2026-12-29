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
// claiming it, and never the whole list up front: the candidate costs one
// dependency read, plus one blocker read when it has an edge the veto judges
// (beads.BdStore.ReadyWorkOutcomeVetoes). Once a candidate is passed over
// (withheld, or unjudgeable), the store's remaining rows are judged together,
// in one more dependency read and one more blocker read, so a claim costs at
// most four requests however many withheld rows sit ahead of the one it takes.
// A verdict is read at most once per invocation. A candidate whose veto cannot
// be read is not claimed. When the invocation then claims nothing, it reports a
// failed store read and writes no drain, so the counted demand the seat did not
// claim stays visible.

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// hookClaimWorkOutcomeVetoTimeout caps one veto read, for one candidate or for
// the rest of a store's rows: its dependency read and its blocker read
// together. It is a budget of its own,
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

// hookWorkOutcomeStore names the store a claim reads candidates from: its dir
// and BEADS_DIR, as the claim reaches it.
type hookWorkOutcomeStore struct {
	dir, beadsDir string
}

// hookWorkOutcomeVerdictKey names one candidate in one store.
type hookWorkOutcomeVerdictKey struct {
	store hookWorkOutcomeStore
	id    string
}

// hookWorkOutcomeVerdict is one candidate's veto read: the blocker that
// withholds it, or the error that left it unjudged. reported records that a
// claim tier has passed it over, so it is named on stderr once, when a tier
// reaches it, and never for a row read together with others that no tier
// reached.
type hookWorkOutcomeVerdict struct {
	blocker  string
	err      error
	reported bool
}

// hookWorkOutcomeVerdicts holds one invocation's veto reads, so a candidate
// both claim tiers reach, a work query served twice, or the rest of a store's
// rows read together, is read once. Nil records nothing, which is how a tier
// driven without applyDefaults reads.
type hookWorkOutcomeVerdicts struct {
	byKey map[hookWorkOutcomeVerdictKey]*hookWorkOutcomeVerdict
}

func (v *hookWorkOutcomeVerdicts) lookup(key hookWorkOutcomeVerdictKey) (*hookWorkOutcomeVerdict, bool) {
	if v == nil {
		return nil, false
	}
	verdict, ok := v.byKey[key]
	return verdict, ok
}

func (v *hookWorkOutcomeVerdicts) record(key hookWorkOutcomeVerdictKey, verdict *hookWorkOutcomeVerdict) {
	if v == nil {
		return
	}
	if v.byKey == nil {
		v.byKey = make(map[hookWorkOutcomeVerdictKey]*hookWorkOutcomeVerdict)
	}
	v.byKey[key] = verdict
}

// hookClaimWorkOutcomeVetoed reports whether a claim tier must pass over
// candidate, one of the rows window the store at dir served: the
// gc.work_outcome=blocked veto withholds it, or its veto could not be read (err
// non-nil). It reads nothing unless opts.WorkOutcomeVeto is set, and nothing
// once the claim window is spent, since the tier refuses the candidate right
// after.
//
// Each tier calls it after its own eligibility filters and before its claim
// section, in the order the tier tries candidates, so until a candidate is
// passed over only the one about to be claimed is read. The first candidate
// passed over, withheld or unjudgeable, then has the rest of window judged in
// one read (hookClaimWorkOutcomeVerdictsRead): rows held behind it cost the
// claim nothing more, and a read that fails leaves every one of them
// unjudged, so none is claimed and nothing is read again.
func hookClaimWorkOutcomeVetoed(candidate beads.Bead, window []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, stderr io.Writer) (bool, error) {
	if !opts.WorkOutcomeVeto || ops.claimWindowSpent() {
		return false, nil
	}
	store := hookWorkOutcomeStore{dir: dir, beadsDir: hookClaimEnvValue(opts.Env, "BEADS_DIR")}
	verdict, read := ops.workOutcomeVerdicts.lookup(hookWorkOutcomeVerdictKey{store, candidate.ID})
	if !read {
		verdict = hookClaimWorkOutcomeVerdictsRead(store, []string{candidate.ID}, opts, ops)[candidate.ID]
	}
	if verdict.err == nil && verdict.blocker == "" {
		return false, nil
	}
	if rest := hookClaimUnjudgedWindow(store, candidate.ID, window, ops); len(rest) > 0 && !ops.claimWindowSpent() {
		hookClaimWorkOutcomeVerdictsRead(store, rest, opts, ops)
	}
	if !verdict.reported {
		verdict.reported = true
		if verdict.err != nil {
			fmt.Fprintf(stderr, "gc hook --claim: skipping %s: %v\n", candidate.ID, verdict.err) //nolint:errcheck
		} else {
			fmt.Fprintf(stderr, "gc hook --claim: skipping %s: its blocker %s closed with gc.work_outcome=blocked\n", candidate.ID, verdict.blocker) //nolint:errcheck
		}
	}
	return true, verdict.err
}

// hookClaimWorkOutcomeVerdictsRead judges ids, rows the store served, in one
// veto read, and records a verdict for each: the blocker that withholds it,
// none, or the read's error when the read failed, for every id alike.
func hookClaimWorkOutcomeVerdictsRead(store hookWorkOutcomeStore, ids []string, opts hookClaimOptions, ops hookClaimOps) map[string]*hookWorkOutcomeVerdict {
	readVetoes := ops.ReadWorkOutcomeVetoes
	if readVetoes == nil {
		readVetoes = hookReadWorkOutcomeVetoesWithBdStore
	}
	ctx, cancel := ops.workOutcomeVetoContext()
	vetoedBy, err := readVetoes(ctx, store.dir, opts.Env, ids, nil)
	cancel()
	verdicts := make(map[string]*hookWorkOutcomeVerdict, len(ids))
	for _, id := range ids {
		verdict := &hookWorkOutcomeVerdict{blocker: strings.TrimSpace(vetoedBy[id])}
		if err != nil {
			verdict = &hookWorkOutcomeVerdict{err: fmt.Errorf("judging %s against the gc.work_outcome=blocked veto: %w", id, err)}
		}
		verdicts[id] = verdict
		ops.workOutcomeVerdicts.record(hookWorkOutcomeVerdictKey{store, id}, verdict)
	}
	return verdicts
}

// hookClaimUnjudgedWindow returns the ids of window, in order and once each,
// that have no verdict yet, leaving out current, the candidate just judged.
func hookClaimUnjudgedWindow(store hookWorkOutcomeStore, current string, window []beads.Bead, ops hookClaimOps) []string {
	seen := map[string]bool{current: true}
	var ids []string
	for _, row := range window {
		id := row.ID
		if strings.TrimSpace(id) == "" || seen[id] {
			continue
		}
		seen[id] = true
		if _, judged := ops.workOutcomeVerdicts.lookup(hookWorkOutcomeVerdictKey{store, id}); !judged {
			ids = append(ids, id)
		}
	}
	return ids
}

// hookReadWorkOutcomeVetoesWithBdStore is the default ReadWorkOutcomeVetoes
// seam: the bd store at dir, read with the claim's own environment and bound
// to ctx.
func hookReadWorkOutcomeVetoesWithBdStore(ctx context.Context, dir string, env []string, beadIDs []string, known map[string][]beads.Dep) (map[string]string, error) {
	return hookClaimBdStoreContext(ctx, dir, env, "").ReadyWorkOutcomeVetoes(beadIDs, known)
}

// reportHookClaimVetoUnread ends an invocation that claimed nothing while a
// served candidate's veto could not be read. It is a failed store read,
// reported as the claim path reports every one (reportClaimWorkQueryFailure),
// and never a drain: the store served work this seat could not judge, so
// draining it as idle would hide the demand it was spawned for.
func reportHookClaimVetoUnread(err error, stderr io.Writer) int {
	return reportClaimWorkQueryFailure(fmt.Errorf("claimed nothing: %w", err), stderr)
}
