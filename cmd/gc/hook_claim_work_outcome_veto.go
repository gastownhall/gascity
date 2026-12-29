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
// claiming it, and never the whole list up front, by the judgement BdStore's
// Ready applies to its own rows (beads.BdStore.ReadyWorkOutcomeVerdicts). The
// rows of the generated query vouch for their own edges on bd's own Dolt
// engine, so there a candidate costs the blocker read alone, and nothing when
// it has no edge the veto judges; elsewhere, and for a custom work query, its
// edges are read too. Once a candidate is passed over (withheld, or
// unjudgeable), the store's remaining rows are judged together, in one more
// read, so a claim costs at most two reads per store however many withheld
// rows sit ahead of the one it takes. A verdict is read at most once per
// invocation, and a read that fails is retried as the work-query read is
// (hookClaimQueryRetryAttempts), inside the claim window and the caller's
// deadline. A candidate whose veto cannot be read is not claimed, and only it:
// the rest keep their verdicts. When the invocation then claims nothing, it
// reports a failed store read and writes no drain, so the counted demand the
// seat did not claim stays visible.
//
// A veto read never spends the claim CAS's reserved budget: the time it takes
// after the budget started is excused (hookClaimMutationBudget.excuse), up to
// the claim's ceiling (claimCeiling).
//
// Rows the veto withholds can fill the windows the generated query cuts each
// tier to, hiding the work behind them that the controller counts. A store
// whose read claimed nothing because of them is read past them, in bounded
// rounds (hook_claim_withheld_continuation.go).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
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
// window ends and at the caller's deadline (workOutcomeVetoContext).
var hookClaimWorkOutcomeVetoTimeout = 60 * time.Second

// workOutcomeVetoContext bounds one veto read by hookClaimWorkOutcomeVetoTimeout,
// by what is left of the claim window, and by the caller's deadline
// (callerDeadline): a read that ends past either serves a claim that is
// refused, or never delivered, anyway.
func (ops *hookClaimOps) workOutcomeVetoContext() (context.Context, context.CancelFunc) {
	budget := hookClaimWorkOutcomeVetoTimeout
	if left := ops.claimWindowOrDefault() - ops.invocationAge(); left < budget {
		budget = left
	}
	if deadline, ok := ops.callerDeadline(); ok {
		if left := deadline.Sub(ops.nowOrWallClock()); left < budget {
			budget = left
		}
	}
	return context.WithTimeout(context.Background(), budget)
}

// hookClaimCallerDeadline is the default CallerDeadline seam: when the work
// this claim does must be done for the caller to keep its output. That is the
// deadline `gc hook run` handed the process (GC_HOOK_DEADLINE) less the margin
// a hook keeps to exit (hookArchiveMargin), and ok is false without one. A
// value that does not parse, or that had already passed when the process
// started, is ignored, as childHookDeadline ignores it: it is stale, and
// honoring it would refuse every veto read.
func hookClaimCallerDeadline() (time.Time, bool) {
	deadline, ok, err := inheritedHookDeadline()
	if err != nil || !ok || !deadline.After(hookProcessStart) {
		return time.Time{}, false
	}
	return deadline.Add(-hookArchiveMargin(deadline, hookProcessStart)), true
}

// callerDeadline is ops.CallerDeadline with its production default applied
// inline, for the same reason nowOrWallClock exists.
func (ops *hookClaimOps) callerDeadline() (time.Time, bool) {
	if ops.CallerDeadline != nil {
		return ops.CallerDeadline()
	}
	return hookClaimCallerDeadline()
}

// callerDeadlineSpentAfter reports whether the caller's deadline will have
// passed, or arrives exactly then, once a further wait of d has elapsed, as
// claimWindowSpentAfter does for the claim window. It never fires for a caller
// that was handed no deadline.
func (ops *hookClaimOps) callerDeadlineSpentAfter(d time.Duration) bool {
	deadline, ok := ops.callerDeadline()
	return ok && !ops.nowOrWallClock().Add(d).Before(deadline)
}

// claimCeiling is the latest a claim CAS's budget may be extended to by the
// time veto reads took (hookClaimMutationBudget): where the straddle fence
// unwinds a claim that lands later (claimLandingWindowSpent), and no later
// than the caller's deadline. ok is false for a caller that opened no claim
// window and was handed no deadline.
func (ops *hookClaimOps) claimCeiling() (time.Time, bool) {
	var ceiling time.Time
	if !ops.InvokedAt.IsZero() {
		ceiling = ops.InvokedAt.Add(ops.claimWindowOrDefault() + hookClaimMutationTimeout)
	}
	if deadline, ok := ops.callerDeadline(); ok && (ceiling.IsZero() || deadline.Before(ceiling)) {
		ceiling = deadline
	}
	return ceiling, !ceiling.IsZero()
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

// hookWorkOutcomeStoreAt is the store a claim with opts reads at dir.
func hookWorkOutcomeStoreAt(dir string, opts hookClaimOptions) hookWorkOutcomeStore {
	return hookWorkOutcomeStore{dir: dir, beadsDir: hookClaimEnvValue(opts.Env, "BEADS_DIR")}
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

// retryable reports whether reading the verdict again can judge it: it is
// unjudged, and not for a reason another read cannot change
// (beads.ErrWorkOutcomeUnjudgeable).
func (v *hookWorkOutcomeVerdict) retryable() bool {
	return v.err != nil && !errors.Is(v.err, beads.ErrWorkOutcomeUnjudgeable)
}

// hookWorkOutcomeVerdicts holds one invocation's veto reads, so a candidate
// both claim tiers reach, a work query served twice, or the rest of a store's
// rows read together, is read once, and the retries each store's reads have
// spent. Nil records nothing, which is how a tier driven without applyDefaults
// reads.
type hookWorkOutcomeVerdicts struct {
	byKey   map[hookWorkOutcomeVerdictKey]*hookWorkOutcomeVerdict
	retries map[hookWorkOutcomeStore]int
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

// spendRetry takes one of store's retries, reporting whether one was left. An
// invocation's reads of one store are retried hookClaimQueryRetryAttempts times
// in all, as its work-query read is.
func (v *hookWorkOutcomeVerdicts) spendRetry(store hookWorkOutcomeStore) bool {
	if v == nil || v.retries[store] >= hookClaimQueryRetryAttempts {
		return false
	}
	if v.retries == nil {
		v.retries = make(map[hookWorkOutcomeStore]int)
	}
	v.retries[store]++
	return true
}

// withheld returns, sorted, every candidate of store the veto withheld.
func (v *hookWorkOutcomeVerdicts) withheld(store hookWorkOutcomeStore) []string {
	if v == nil {
		return nil
	}
	var ids []string
	for key, verdict := range v.byKey {
		if key.store.dir == store.dir && key.store.beadsDir == store.beadsDir && verdict.blocker != "" {
			ids = append(ids, key.id)
		}
	}
	slices.Sort(ids)
	return ids
}

// hookClaimWorkOutcomeVetoed reports whether a claim tier must pass over
// candidate, one of the rows window the store at dir served: the
// gc.work_outcome=blocked veto withholds it, or its veto could not be read (err
// non-nil). It reads nothing unless opts.WorkOutcomeVeto is set, and nothing
// once the claim window is spent, since the tier refuses the candidate right
// after. The time it spends reading is excused from budget, the tier's claim
// budget, once that has started.
//
// Each tier calls it after its own eligibility filters and before its claim
// section, in the order the tier tries candidates, so until a candidate is
// passed over only the one about to be claimed is read. A read that fails for
// it is retried, after the work query's pacing, while the store has retries
// left and the window and the caller's deadline leave room, together with the
// window's other rows that failed to read. The first candidate passed over,
// withheld or unjudgeable, then has the rest of window judged in one read
// (hookClaimWorkOutcomeVerdictsRead): rows held behind it cost the claim
// nothing more, and a row that read fails for is left unjudged alone.
func hookClaimWorkOutcomeVetoed(candidate beads.Bead, window []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string, budget *hookClaimMutationBudget, stderr io.Writer) (bool, error) {
	if !opts.WorkOutcomeVeto || ops.claimWindowSpent() {
		return false, nil
	}
	started := ops.nowOrWallClock()
	defer func() { budget.excuse(ops.nowOrWallClock().Sub(started)) }()
	store := hookWorkOutcomeStoreAt(dir, opts)
	key := hookWorkOutcomeVerdictKey{store, candidate.ID}
	verdict, read := ops.workOutcomeVerdicts.lookup(key)
	if !read {
		verdict = hookClaimWorkOutcomeVerdictsRead(store, []string{candidate.ID}, opts, ops)[candidate.ID]
	}
	for verdict.retryable() && hookClaimWorkOutcomeRetryAllowed(&ops) && ops.workOutcomeVerdicts.spendRetry(store) {
		ops.sleepOrWallClock(hookClaimQueryRetryInterval)
		if ops.claimWindowSpent() {
			break
		}
		ids := append([]string{candidate.ID}, hookClaimRetryableWindow(store, candidate.ID, window, ops)...)
		verdict = hookClaimWorkOutcomeVerdictsRead(store, ids, opts, ops)[candidate.ID]
	}
	if verdict.err == nil && verdict.blocker == "" {
		return false, nil
	}
	if rest := hookClaimUnreadWindow(store, candidate.ID, window, ops); len(rest) > 0 && !ops.claimWindowSpent() {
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

// hookClaimWorkOutcomeRetryAllowed reports whether a veto read that failed may
// be retried now: the retry, after the work query's pacing, would start inside
// the claim window and before the caller's deadline.
func hookClaimWorkOutcomeRetryAllowed(ops *hookClaimOps) bool {
	if ops.claimWindowSpentAfter(hookClaimQueryRetryInterval) {
		return false
	}
	if deadline, ok := ops.callerDeadline(); ok && !ops.nowOrWallClock().Add(hookClaimQueryRetryInterval).Before(deadline) {
		return false
	}
	return true
}

// hookClaimWorkOutcomeVerdictsRead judges ids, rows the store served, in one
// veto read, and records a verdict for each: the blocker that withholds it,
// none, or why it could not be judged. A read that fails leaves unjudged only
// the ids it could not judge (beads.WorkOutcomeVerdicts).
func hookClaimWorkOutcomeVerdictsRead(store hookWorkOutcomeStore, ids []string, opts hookClaimOptions, ops hookClaimOps) map[string]*hookWorkOutcomeVerdict {
	readVerdicts := ops.ReadWorkOutcomeVerdicts
	if readVerdicts == nil {
		readVerdicts = hookReadWorkOutcomeVerdictsWithBdStore
	}
	ctx, cancel := ops.workOutcomeVetoContext()
	read := readVerdicts(ctx, store.dir, opts.Env, ids, opts.workOutcomeRows)
	cancel()
	verdicts := make(map[string]*hookWorkOutcomeVerdict, len(ids))
	for _, id := range ids {
		verdict := &hookWorkOutcomeVerdict{blocker: strings.TrimSpace(read.Withheld[id])}
		if err := read.Unjudged[id]; err != nil {
			verdict = &hookWorkOutcomeVerdict{err: fmt.Errorf("judging %s against the gc.work_outcome=blocked veto: %w", id, err)}
		}
		if prior, ok := ops.workOutcomeVerdicts.lookup(hookWorkOutcomeVerdictKey{store, id}); ok {
			verdict.reported = prior.reported
		}
		verdicts[id] = verdict
		ops.workOutcomeVerdicts.record(hookWorkOutcomeVerdictKey{store, id}, verdict)
	}
	return verdicts
}

// hookClaimUnreadWindow returns the ids of window, in order and once each,
// that have no verdict yet, leaving out current, the candidate just judged.
func hookClaimUnreadWindow(store hookWorkOutcomeStore, current string, window []beads.Bead, ops hookClaimOps) []string {
	return hookClaimWindowIDs(store, current, window, ops, func(_ *hookWorkOutcomeVerdict, judged bool) bool { return !judged })
}

// hookClaimRetryableWindow returns the ids of window, in order and once each,
// whose read failed in a way another read may judge, leaving out current.
func hookClaimRetryableWindow(store hookWorkOutcomeStore, current string, window []beads.Bead, ops hookClaimOps) []string {
	return hookClaimWindowIDs(store, current, window, ops, func(verdict *hookWorkOutcomeVerdict, judged bool) bool {
		return judged && verdict.retryable()
	})
}

func hookClaimWindowIDs(store hookWorkOutcomeStore, current string, window []beads.Bead, ops hookClaimOps, keep func(*hookWorkOutcomeVerdict, bool) bool) []string {
	seen := map[string]bool{current: true}
	var ids []string
	for _, row := range window {
		id := row.ID
		if strings.TrimSpace(id) == "" || seen[id] {
			continue
		}
		seen[id] = true
		if verdict, judged := ops.workOutcomeVerdicts.lookup(hookWorkOutcomeVerdictKey{store, id}); keep(verdict, judged) {
			ids = append(ids, id)
		}
	}
	return ids
}

// hookClaimPrefetchWorkOutcomes judges every row of window without a verdict
// in one read, ahead of the claim tiers. A store read past withheld rows
// (hook_claim_withheld_continuation.go) takes it: its rows are the ones behind
// a window the veto filled, so judging them lazily, one alone and then the
// rest, would only add a read.
func hookClaimPrefetchWorkOutcomes(window []beads.Bead, opts hookClaimOptions, ops hookClaimOps, dir string) {
	if !opts.WorkOutcomeVeto || ops.claimWindowSpent() {
		return
	}
	store := hookWorkOutcomeStoreAt(dir, opts)
	if ids := hookClaimUnreadWindow(store, "", window, ops); len(ids) > 0 {
		hookClaimWorkOutcomeVerdictsRead(store, ids, opts, ops)
	}
}

// hookClaimWorkOutcomeRows is what the rows output, the work query's answer
// for the store at dir, say about their own edges. Only the generated query's
// rows are bd's own (opts.WorkQueryGenerated): a custom work query's rows
// vouch for nothing, and every candidate's edges are read.
func hookClaimWorkOutcomeRows(output, dir string, opts hookClaimOptions) beads.ListingRows {
	if !opts.WorkOutcomeVeto || !opts.WorkQueryGenerated {
		return beads.ListingRows{}
	}
	return beads.ParseListingRows([]byte(output), beads.ListingScopeCarriesEdges(dir, hookClaimScopeEnv(opts.Env)))
}

// hookClaimScopeEnv is the environment the claim's bd reads run in, for
// deciding which scope they read: env, or the process's when the claim was
// handed none (hookClaimEnvMap).
func hookClaimScopeEnv(env []string) []string {
	if env == nil {
		return os.Environ()
	}
	return env
}

// hookReadWorkOutcomeVerdictsWithBdStore is the default ReadWorkOutcomeVerdicts
// seam: the bd store at dir, read with the claim's own environment and bound
// to ctx.
func hookReadWorkOutcomeVerdictsWithBdStore(ctx context.Context, dir string, env []string, ids []string, rows beads.ListingRows) beads.WorkOutcomeVerdicts {
	return hookClaimBdStoreContext(ctx, dir, env, "").ReadyWorkOutcomeVerdicts(ids, rows)
}

// reportHookClaimVetoUnread ends an invocation that claimed nothing while a
// served candidate's veto could not be read. It is a failed store read,
// reported as the claim path reports every one (reportClaimWorkQueryFailure),
// and never a drain: the store served work this seat could not judge, so
// draining it as idle would hide the demand it was spawned for.
func reportHookClaimVetoUnread(err error, stderr io.Writer) int {
	return reportClaimWorkQueryFailure(fmt.Errorf("claimed nothing: %w", err), stderr)
}
