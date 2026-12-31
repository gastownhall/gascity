package main

import (
	"errors"
	"io"
)

// doHookClaim is the tests' single-store claim driver: one store's claim
// tiers over the answer of ops.Runner, then the result, or the shared no-work
// drain. It has no production caller. gc hook --claim runs
// claimHookWorkWithRunner, which also fans out over the stores and reads a
// store again past the rows the work-outcome veto withheld there
// (claimPastWithheldRows). doHookClaim reads no such continuation: on a window
// the veto filled it drains no_work where the production path reads on.
func doHookClaim(workQuery, dir string, opts hookClaimOptions, ops hookClaimOps, stdout, stderr io.Writer) int {
	if opts.RootBeadID != "" {
		if ops.Runner == nil {
			return reportClaimWorkQueryFailure(errors.New("missing scoped ready query runner"), stderr)
		}
		run := func(command, dir string, _ []string) (string, error) { return ops.Runner(command, dir) }
		return claimRootHookWorkWithRunner(dir, opts.Env, nil, opts, ops, run, stdout, stderr)
	}
	res := tryHookClaim(workQuery, dir, &opts, &ops, stdout, stderr)
	if res.terminal {
		return res.code
	}
	reportHookClaimLeftToAnotherSession(res.left, opts.PoolSeat, stderr)
	if res.vetoUnread != nil {
		return reportHookClaimVetoUnread(res.vetoUnread, stderr)
	}
	return writeHookClaimNoWork(opts, ops, res.claimsErrored, dir, stdout, stderr)
}
