package main

// Reading a store past the rows the gc.work_outcome=blocked veto withheld.
//
// The generated work query cuts each tier to its window before the claim
// judges anything: the assigned-ready read serves one row, the graph-anchor,
// routed and migration reads twenty. Rows the veto withholds can fill a
// window, and the claim then drains no_work while the controller, whose ready
// read vetoes before it counts, counts the work behind them as demand: a seat
// spawns, drains, and is spawned again.
//
// So a store whose read claimed nothing, where the veto withheld at least one
// row and nothing else went wrong (no read failed, no claim errored, no claim
// race was lost), is read again with the query's withheld continuation
// (config.QueryTopology.WithheldContinuation): the same tiers in the same
// order, the withheld rows dropped before any tier picks or cuts, and every
// window grown by the withheld rows plus one page. Its rows get the full
// veto, judged together in one read, and are claimed in rank order. A round
// whose rows are all withheld too is followed by another, with the grown
// withheld set, up to hookClaimWithheldContinuationRounds; then the store
// drains no_work with a diagnostic. Nothing is read unbounded, and no round,
// nor a retry of its read, starts once the claim window is spent or the
// caller's deadline has passed: what it found could not be claimed in time.
//
// A round that found nothing to claim is remembered (hookWithheldMemo), so
// the next claim of the same session does not read past the same withheld
// rows again while the store's first answer is unchanged, for one patrol
// interval.
//
// A custom work_query has no continuation: its count/claim agreement is the
// operator's, and its rows are claimed as they come.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
)

// hookClaimWithheldContinuationRounds bounds the reads past withheld rows one
// store gets per claim.
const hookClaimWithheldContinuationRounds = 3

// readsPastWithheld reports whether a store whose read ended in res may be
// read past its withheld rows: it claimed nothing, and nothing but the veto's
// verdicts kept it from claiming. A failed veto read, an errored claim and a
// lost race each say the store's answer is not a window the veto filled.
func (res hookClaimResult) readsPastWithheld() bool {
	return !res.terminal && res.vetoUnread == nil && !res.claimsErrored && !res.lostRace
}

// mergeHookClaimRound folds a continuation round's non-terminal result into
// the store's.
func mergeHookClaimRound(res, round hookClaimResult) hookClaimResult {
	res.claimsErrored = res.claimsErrored || round.claimsErrored
	res.lostRace = res.lostRace || round.lostRace
	if res.vetoUnread == nil {
		res.vetoUnread = round.vetoUnread
	}
	for _, b := range round.left {
		if !slices.ContainsFunc(res.left, func(seen beads.Bead) bool { return seen.ID == b.ID }) {
			res.left = append(res.left, b)
		}
	}
	return res
}

// claimPastWithheldRows reads the store at storeDir past the rows the veto
// withheld there, for a store whose first read, firstOutput, ended in first,
// and claims from what it serves. It returns the store's result: terminal
// when a round claimed, else first with every round folded in.
func claimPastWithheldRows(first hookClaimResult, firstOutput string, store hookStore, storeDir string, storeOpts hookClaimOptions, storeOps hookClaimOps, run hookStoreRunner, stdout, stderr io.Writer) hookClaimResult {
	query := storeOpts.WithheldContinuation
	if query == "" || !storeOpts.WorkOutcomeVeto || !first.readsPastWithheld() {
		return first
	}
	verdictStore := hookWorkOutcomeStoreAt(storeDir, storeOpts)
	withheld := storeOps.workOutcomeVerdicts.withheld(verdictStore)
	if len(withheld) == 0 {
		return first
	}
	where := hookWithheldStoreLabel(store, storeDir)
	memoKey := hookWithheldMemoKey(storeDir, store.rig, storeOpts, query)
	memoWithheld, memoFrontier := hookWithheldFingerprint(strings.Join(withheld, ",")), hookWithheldFrontier(firstOutput)
	if age, fresh := hookWithheldMemoFresh(storeOps.WithheldMemo, memoKey, memoWithheld, memoFrontier, storeOps.nowOrWallClock()); fresh {
		fmt.Fprintf(stderr, "gc hook --claim: not reading %s past its %s withheld by the gc.work_outcome=blocked veto: a read past them %s ago found nothing to claim, and its first answer is unchanged\n", where, hookWithheldRowCount(len(withheld)), age.Round(time.Second)) //nolint:errcheck
		return first
	}
	res := first
	rounds := 0
	for rounds < hookClaimWithheldContinuationRounds {
		if why := hookWithheldReadsStop(&storeOps); why != "" {
			reportWithheldReadsStopped(stderr, where, len(withheld), rounds, why)
			return res
		}
		rounds++
		output, err := runWithheldContinuationRetrying(query, store.dir, hookWithheldContinuationEnv(store.env, withheld), run, &storeOps)
		if err != nil {
			res.vetoUnread = fmt.Errorf("reading %s past its %s withheld by the gc.work_outcome=blocked veto: %w", where, hookWithheldRowCount(len(withheld)), err)
			return res
		}
		roundOpts := storeOpts
		roundOpts.continuationRound = rounds
		roundOps := storeOps
		roundOps.Runner = func(string, string) (string, error) { return output, nil }
		round := tryHookClaim(query, storeDir, &roundOpts, &roundOps, stdout, stderr)
		if round.terminal {
			return round
		}
		res = mergeHookClaimRound(res, round)
		if !round.readsPastWithheld() {
			return res
		}
		grown := storeOps.workOutcomeVerdicts.withheld(verdictStore)
		if len(grown) == len(withheld) {
			break // nothing more was withheld: no row the veto hides is left behind them
		}
		withheld = grown
	}
	hookWithheldMemoRecord(storeOps.WithheldMemo, memoKey, memoWithheld, memoFrontier, storeOps.nowOrWallClock())
	fmt.Fprintf(stderr, "gc hook --claim: claimed nothing in %s: the gc.work_outcome=blocked veto withholds %s there, and %s past them found nothing to claim\n", where, hookWithheldRowCount(len(withheld)), hookWithheldReadCount(rounds)) //nolint:errcheck
	return res
}

// hookWithheldReadsStop is why no further read past withheld rows may start
// now, or "": the claim window is spent, or the caller's deadline has passed.
// A row such a read found could not be claimed in time.
func hookWithheldReadsStop(ops *hookClaimOps) string {
	switch {
	case ops.claimWindowSpent():
		return "the claim window is spent"
	case ops.callerDeadlineSpentAfter(0):
		return "the caller's deadline has passed"
	}
	return ""
}

// reportWithheldReadsStopped says on stderr that the reads past a store's
// withheld rows stopped after rounds of them, and why, so the drain that
// follows is not read as a store with nothing behind its withheld rows.
func reportWithheldReadsStopped(stderr io.Writer, where string, withheld, rounds int, why string) {
	if rounds == 0 {
		fmt.Fprintf(stderr, "gc hook --claim: not reading %s past its %s withheld by the gc.work_outcome=blocked veto: %s\n", where, hookWithheldRowCount(withheld), why) //nolint:errcheck
		return
	}
	fmt.Fprintf(stderr, "gc hook --claim: stopped reading %s past its %s withheld by the gc.work_outcome=blocked veto after %s: %s\n", where, hookWithheldRowCount(withheld), hookWithheldReadCount(rounds), why) //nolint:errcheck
}

// hookClaimWithheldContinuationQuery is the withheld continuation of agent a's
// work query on a city of topology topo, expanded as the work query is
// (hookWorkQuery), when the claim reads past withheld rows: the veto is on
// (veto) and the query is the generated one. "" otherwise, which reads
// nothing past them.
func hookClaimWithheldContinuationQuery(cityPath, cityName string, cfg *config.City, a *config.Agent, topo config.QueryTopology, veto bool, stderr io.Writer) string {
	if !veto || cfg == nil || a == nil || a.WorkQuery != "" {
		return ""
	}
	topo.WithheldContinuation = true
	return expandAgentCommandTemplate(cityPath, cityName, a, cfg.Rigs, "work_query", a.EffectiveWorkQueryFor(topo), stderr)
}

// hookWithheldContinuationEnv is the environment of a continuation read of a
// store whose first read ran with env (nil for the process's, as the runner
// reads it): env, naming the withheld rows and growing every window by them
// plus one page.
func hookWithheldContinuationEnv(env []string, withheld []string) []string {
	if env == nil {
		env = mergeRuntimeEnv(os.Environ(), nil)
	}
	return append(slices.Clone(env),
		config.WorkQueryWithheldEnv+"="+strings.Join(withheld, ","),
		fmt.Sprintf("%s=%d", config.WorkQueryContinuationExtraEnv, len(withheld)+config.RoutedReadyClaimWindow))
}

// runWithheldContinuationRetrying runs one continuation read with the claim
// read's bounded retry (selectStoreWithWorkRetrying): an error is retried
// after the same pacing while the claim window and the caller's deadline
// leave room, and emptiness is an answer.
func runWithheldContinuationRetrying(query, dir string, env []string, run hookStoreRunner, ops *hookClaimOps) (string, error) {
	out, err := run(query, dir, env)
	for attempt := 0; err != nil && attempt < hookClaimQueryRetryAttempts; attempt++ {
		if stopped := hookWithheldRetryStop(err, ops, hookClaimQueryRetryInterval); stopped != nil {
			return out, stopped
		}
		ops.sleepOrWallClock(hookClaimQueryRetryInterval)
		if stopped := hookWithheldRetryStop(err, ops, 0); stopped != nil {
			return out, stopped
		}
		out, err = run(query, dir, env)
	}
	return out, err
}

// hookWithheldRetryStop annotates err, a failed continuation read, when a retry
// after a further wait of d would not start in time: inside the claim window
// (hookClaimRetryWindowClosed) and before the caller's deadline. It is nil
// when the retry would.
func hookWithheldRetryStop(err error, ops *hookClaimOps, d time.Duration) error {
	if ops.claimWindowSpentAfter(d) {
		return hookClaimRetryWindowClosed(err, ops)
	}
	if ops.callerDeadlineSpentAfter(d) {
		return fmt.Errorf("%w (continuation read retries stopped: the caller's deadline passes before the next retry could run)", err)
	}
	return nil
}

// hookWithheldReadCount renders n bounded reads for a diagnostic.
func hookWithheldReadCount(n int) string {
	if n == 1 {
		return "1 bounded read"
	}
	return fmt.Sprintf("%d bounded reads", n)
}

// hookWithheldRowCount renders n rows for a diagnostic.
func hookWithheldRowCount(n int) string {
	if n == 1 {
		return "1 row"
	}
	return fmt.Sprintf("%d rows", n)
}

// hookWithheldStoreLabel names store for a diagnostic, as a failed read of it
// is named (hookStoreReadError).
func hookWithheldStoreLabel(store hookStore, dir string) string {
	if store.rig != "" {
		return fmt.Sprintf("rig %q store %s", store.rig, dir)
	}
	return "store " + dir
}

// hookWithheldMemoKey names what a read past withheld rows depends on besides
// the store's first answer: the store (its directory and rig), the session's
// identities and route targets, which the query's tiers read through, and the
// generated query itself.
//
// Every part is an identifier. None is read out of the claim's environment,
// which also carries the store's credentials (BEADS_DOLT_PASSWORD): the
// session's own identity values are already its IdentityCandidates, so a key
// needs nothing else from it.
func hookWithheldMemoKey(dir, rig string, opts hookClaimOptions, query string) string {
	identities := slices.Clone(opts.IdentityCandidates)
	slices.Sort(identities)
	targets := slices.Clone(opts.RouteTargets)
	slices.Sort(targets)
	return hookWithheldFingerprint(strings.Join([]string{
		dir, rig, opts.Assignee,
		strings.Join(identities, ","), strings.Join(targets, ","),
		query,
	}, "\x00"))
}

// hookWithheldFrontier fingerprints a store's first answer, output, by what
// says it changed: each row's id and its updated_at, in the answer's order.
// The rows' content is never part of it: a title, a description or a metadata
// value holds whatever its writer put there.
func hookWithheldFrontier(output string) string {
	rows, _, _ := decodeHookClaimBeads(output)
	versions := make([]string, 0, len(rows))
	for _, row := range rows {
		versions = append(versions, row.ID+"@"+row.UpdatedAt.UTC().Format(time.RFC3339Nano))
	}
	return hookWithheldFingerprint(strings.Join(versions, ","))
}

// hookWithheldFingerprint is a short stable digest of s, a string of
// identifiers: a cache key and change detector for the memo, never a secret's
// hash.
func hookWithheldFingerprint(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}
