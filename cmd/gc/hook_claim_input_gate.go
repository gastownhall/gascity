package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/readywork"
)

// hookClaimInputGate is a claim tier's workflow-input gate
// (readywork.InputAdmission): a candidate whose workflow's input is held is
// skipped, not claimed. Each judgment reads under its own budget,
// hookClaimMutationTimeout, as the done-workflow retirement does
// (hookRetireIfInputSettled), over stores opened for it and bound to that
// budget, never under the tier's claim-mutation budget, which is the CAS's.
// The tier's judgments share one memo, so a root read for one candidate is not
// read again for the next, nor by a read past the routed window that follows
// the tier (claimPastHeldRoutedWindow).
type hookClaimInputGate struct {
	legs hookInputLegsFunc
	dir  string
	env  []string
	// identities are the session's own (hookClaimOptions.IdentityCandidates).
	identities []string
	// memo is the tier's first judge, which every later judgment shares
	// (readywork.InputAdmission.Over); nil until a candidate is judged.
	memo *readywork.InputAdmission
	// heldOwnWorkflow records that the gate withheld a step of a workflow
	// this session runs (hookClaimSessionRunsWorkflow).
	heldOwnWorkflow bool
}

// newInputGate opens a claim tier's input gate over the InputLegs seam for a
// session claiming under identities. A nil seam judges nothing, so every
// candidate is admitted.
func (ops hookClaimOps) newInputGate(dir string, env, identities []string) *hookClaimInputGate {
	return &hookClaimInputGate{legs: ops.InputLegs, dir: dir, env: env, identities: identities}
}

// judge judges candidate's workflow input under a read budget of its own.
func (g *hookClaimInputGate) judge(candidate beads.Bead) (readywork.InputVerdict, error) {
	if g.legs == nil {
		return readywork.InputVerdict{}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), hookClaimMutationTimeout)
	defer cancel()
	return g.over(g.legs(ctx, g.dir, g.env)).Judge(ctx, candidate)
}

// over is a judge over legs, stores opened from the gate's seam, that shares
// every judgment the gate has made (readywork.InputAdmission.Over): the gate's
// first judge when it has judged nothing yet. A nil gate shares nothing.
func (g *hookClaimInputGate) over(legs []readywork.Leg) *readywork.InputAdmission {
	if g == nil {
		return readywork.NewInputAdmission(legs, time.Now)
	}
	if g.memo == nil {
		g.memo = readywork.NewInputAdmission(legs, time.Now)
		return g.memo
	}
	return g.memo.Over(legs)
}

// hookClaimInputVerdict is what a claim tier does with a candidate once the
// input gate has seen it (hookClaimInputGate.admit).
type hookClaimInputVerdict int

const (
	// hookClaimInputAdmitted: claim the candidate.
	hookClaimInputAdmitted hookClaimInputVerdict = iota
	// hookClaimInputHeld: skip it; its workflow's input is held.
	hookClaimInputHeld
	// hookClaimInputUnjudged: skip it as errored; its input could not be
	// judged, and claiming it would hand out a step whose input may be held.
	hookClaimInputUnjudged
	// hookClaimInputWindowSpent: refuse the claim; the claim window passed
	// while the input was judged.
	hookClaimInputWindowSpent
)

// admit runs the gate over candidate for a claim tier whose claim-mutation
// budget is ctx (ended by cancel), and returns what the tier does with the
// candidate and the budget it goes on with. A judgment reads under its own
// budget, so the tier's claim budget restarts after one: its reads never
// spend the time a CAS is promised, this candidate's or a later one's. A
// claim that would start after a judgment is fenced again.
func (g *hookClaimInputGate) admit(ctx context.Context, cancel context.CancelFunc, candidate beads.Bead, ops hookClaimOps, stderr io.Writer) (hookClaimInputVerdict, context.Context, context.CancelFunc) {
	withheld, errored, judged := g.withheld(candidate, stderr)
	if judged {
		cancel()
		ctx, cancel = ops.claimMutationContext()
	}
	switch {
	case errored:
		return hookClaimInputUnjudged, ctx, cancel
	case withheld:
		return hookClaimInputHeld, ctx, cancel
	case judged && ops.claimWindowSpent():
		return hookClaimInputWindowSpent, ctx, cancel
	}
	return hookClaimInputAdmitted, ctx, cancel
}

// withheld reports whether candidate must be skipped because its workflow's
// input is held, naming the root, member and reason on stderr. A candidate
// whose input could not be judged is withheld too, as errored. judged
// reports that candidate is a workflow row the gate judged, which may have
// read the stores.
func (g *hookClaimInputGate) withheld(candidate beads.Bead, stderr io.Writer) (withheld, errored, judged bool) {
	verdict, err := g.judge(candidate)
	if err != nil {
		fmt.Fprintf(stderr, "gc hook --claim: not claiming %s: workflow input check failed: %v\n", candidate.ID, err) //nolint:errcheck
		return true, true, true
	}
	if verdict.Withheld {
		g.heldOwnWorkflow = g.heldOwnWorkflow || hookClaimSessionRunsWorkflow(verdict, g.identities)
		fmt.Fprintf(stderr, "gc hook --claim: not claiming %s: %s\n", candidate.ID, verdict) //nolint:errcheck
		return true, false, true
	}
	return false, false, verdict.RootID != ""
}

// hookClaimSessionRunsWorkflow reports whether verdict's workflow root is in
// progress under one of identities: a workflow the session runs, which holds
// it as its graph.v2 anchor. The generated work query serves an anchored
// session the anchor's own routed steps and never fresh routed work, so a
// window of that workflow's steps is not one fresh routed work hides behind.
func hookClaimSessionRunsWorkflow(verdict readywork.InputVerdict, identities []string) bool {
	return strings.EqualFold(strings.TrimSpace(verdict.RootStatus), readywork.StatusInProgress) &&
		hookClaimHasIdentity(verdict.RootAssignee, identities)
}

// readsPastHeldRoutedWindow reports whether a claim tier that left nothing
// claimable after withholding a candidate may read past the window the
// generated work query printed (claimPastHeldRoutedWindow): only when no
// withheld candidate is a step of a workflow the session runs. The query
// serves such a session from its anchor's steps alone, so that window is the
// anchor's and the read past it would hand the session another workflow's
// work.
func (g *hookClaimInputGate) readsPastHeldRoutedWindow() bool {
	return g != nil && !g.heldOwnWorkflow
}

// claimPastHeldRoutedWindow claims routed work the generated work query's
// window left out. The routed tier reads config.RoutedReadyClaimWindow rows
// through `bd ready`, which cannot see a workflow's input, so on a city that
// relocates nothing a window filled with steps whose input is held hid every
// admissible row behind it, while controller demand, which judges the input,
// kept counting that row and spawning seats for it. The window it reads is not
// the one it prints, which its own filters trim (a row excluding this session,
// a workflow latch), so the read is taken whenever the window left nothing
// claimable after the gate withheld a candidate. prior is the invocation's
// result over the window, which the fresh-claim tier left unclaimed after
// skipping a held-input step. Each route target is read again, in order, as
// readywork reads it: its window filled with admitted rows only, past every
// withheld one (`gc ready`'s bounded read), judged with the tier's judgments
// (prior.inputs), so a workflow the tier judged is not read again. The first
// target with candidates is offered to the fresh-claim tier, as the work query
// offers its first non-empty target, and that tier judges each candidate anew
// before its claim. A read that fails is reported, and leaves prior to the
// shared drain as errored rather than idle.
func claimPastHeldRoutedWindow(prior hookClaimResult, dir string, opts *hookClaimOptions, ops *hookClaimOps, stdout, stderr io.Writer) hookClaimResult {
	if ops.InputLegs == nil {
		return prior
	}
	for _, target := range opts.RouteTargets {
		output, err := hookRoutedReadyPastHeld(ops, dir, opts.Env, target, prior.inputs)
		if err != nil {
			fmt.Fprintf(stderr, "gc hook --claim: reading routed work for %s past its held-input window: %v\n", target, err) //nolint:errcheck
			prior.claimsErrored = true
			return prior
		}
		candidates, decoded := hookClaimCandidatesFrom(output, dir, opts, ops, stderr)
		if decoded.terminal {
			return decoded
		}
		if len(candidates) == 0 {
			continue
		}
		result := claimFirstEligibleHookCandidate(candidates, *opts, *ops, dir, stdout, stderr)
		if !result.terminal {
			result.claimsErrored = result.claimsErrored || prior.claimsErrored
			result.left = append(prior.left, result.left...)
		}
		return result
	}
	return prior
}

// hookRoutedReadyPastHeld reads target's routed ready rows as the work query's
// routed tier asks for them (hookRoutedReadyQuery), through readywork over the
// stores this invocation claims from, judging each row's workflow input with
// judged's judgments, and renders them as `gc ready --json` does, executable
// work ahead of graph.v2 workflow anchors, as the routed tier's own preference
// orders it.
func hookRoutedReadyPastHeld(ops *hookClaimOps, dir string, env []string, target string, judged *hookClaimInputGate) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), hookWorkQueryTimeout)
	defer cancel()
	legs := ops.InputLegs(ctx, dir, env)
	rows, err := readywork.ReadContextAdmittedBy(ctx, legs, hookRoutedReadyQuery(target), judged.over(legs))
	if err != nil {
		return "", err
	}
	slices.SortStableFunc(rows, func(a, b readywork.ReadyBead) int {
		return hookClaimAnchorRank(a.Metadata) - hookClaimAnchorRank(b.Metadata)
	})
	out, err := json.Marshal(rows)
	if err != nil {
		return "", fmt.Errorf("encoding routed ready rows: %w", err)
	}
	return string(out), nil
}

// hookRoutedReadyQuery is the work query's routed tier for target as a
// readywork query: ready rows routed to target under the pool-demand serve
// rules (config.PoolDemandServeRulesForQuery, the flags the tier's `bd ready`
// carries), bounded to the claim window.
func hookRoutedReadyQuery(target string) readywork.Query {
	rules := config.PoolDemandServeRulesForQuery()
	return readywork.Query{
		Unassigned:     rules.RequireUnassigned,
		MetadataFields: []string{beadmeta.RoutedToMetadataKey + "=" + target},
		ExcludeTypes:   rules.ExcludeTypes,
		ExcludeLabels:  rules.ExcludeLabels,
		Limit:          config.RoutedReadyClaimWindow,
	}
}

// hookClaimAnchorRank ranks a row 1 when it is a graph.v2 workflow anchor (a
// workflow root, served behind executable work) and 0 otherwise.
func hookClaimAnchorRank(meta map[string]string) int {
	if meta[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow && meta[beadmeta.FormulaContractMetadataKey] == beadmeta.FormulaContractGraphV2 {
		return 1
	}
	return 0
}
