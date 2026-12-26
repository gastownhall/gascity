package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/gastownhall/gascity/internal/agent"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/convergence"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
)

// attemptDisposition is the normalized outcome of a closed attempt/iteration,
// shared by the retry and ralph control loops.
type attemptDisposition int

const (
	// attemptPass closes the control as passed.
	attemptPass attemptDisposition = iota
	// attemptHardFail closes the control as a terminal hard failure regardless
	// of attempts remaining: a retry attempt classified hard, or a ralph
	// iteration that failed hard (ralphIterationHardFailure).
	attemptHardFail
	// attemptContinue spawns the next attempt when attempts remain, or disposes
	// of the exhausted control via the strategy when max_attempts is reached.
	attemptContinue
)

// attemptEvaluation is the strategy-produced classification of a closed
// attempt/iteration bead: its disposition plus the values recorded in the
// attempt log and (for hard/exhaust closures) the failure reason.
type attemptEvaluation struct {
	disposition attemptDisposition
	logOutcome  string // value recorded in the attempt log
	logDetail   string // detail recorded in the attempt log (reason/stderr)
	reason      string // failure reason stamped on terminal metadata
}

// controlAttemptStrategy is the per-kind seam over the shared attempt loop.
// The two live implementations (retry, ralph) differ only in how they classify
// a closed attempt, what extra metadata a pass carries, and how an exhausted
// attempt is disposed. kind/subjectNoun/missingNoun carry the control-kind
// trace and error wording (control kinds, not role names). evaluate may
// return ErrControlPending to defer the verdict while a precondition outside
// the attempt itself settles (a still-running member of a closed ralph
// iteration): the control re-enters evaluation and the attempt is neither
// logged nor spent until a verdict lands.
type controlAttemptStrategy struct {
	kind        string // "retry" | "ralph" — trace text only
	subjectNoun string // "attempt" | "iteration" — error/trace text
	missingNoun string // "no attempt found" | "no iteration found"
	evaluate    func(store beads.GraphStore, bead, attempt beads.Bead, attemptNum int, opts ProcessOptions) (attemptEvaluation, error)
	onPass      func(closeMetadata map[string]string, attempt beads.Bead)
	exhaust     func(store beads.GraphStore, beadID string, attemptNum int, reason, attemptLog string) (ControlResult, error)
}

// processRetryControl handles a retry control bead when it becomes ready
// (its blocking dep on the latest attempt has resolved).
func processRetryControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	onExhausted := bead.Metadata[beadmeta.OnExhaustedMetadataKey]
	if onExhausted == "" {
		onExhausted = beadmeta.DispositionHardFail
	}
	strategy := controlAttemptStrategy{
		kind:        "retry",
		subjectNoun: "attempt",
		missingNoun: "no attempt found",
		evaluate:    evaluateRetryAttempt,
		onPass: func(closeMetadata map[string]string, attempt beads.Bead) {
			copyNonGCMetadata(closeMetadata, attempt.Metadata)
		},
		exhaust: func(store beads.GraphStore, beadID string, attemptNum int, reason, attemptLog string) (ControlResult, error) {
			return handleRetryExhaustion(store, beadID, attemptNum, reason, onExhausted, attemptLog)
		},
	}
	return processAttemptControl(store, bead, opts, strategy)
}

// processRalphControl handles a ralph control bead when it becomes ready.
func processRalphControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	strategy := controlAttemptStrategy{
		kind:        "ralph",
		subjectNoun: "iteration",
		missingNoun: "no iteration found",
		evaluate:    evaluateRalphIteration,
		exhaust: func(store beads.GraphStore, beadID string, iterationNum int, _, attemptLog string) (ControlResult, error) {
			closeMetadata := map[string]string{
				beadmeta.AttemptLogMetadataKey:    attemptLog,
				beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
				beadmeta.FailedAttemptMetadataKey: strconv.Itoa(iterationNum),
			}
			clearControllerSpawnErrorMetadata(closeMetadata)
			if err := updateMetadataAndClose(store, beadID, closeMetadata); err != nil {
				return ControlResult{}, fmt.Errorf("%s: closing exhausted: %w", beadID, err)
			}
			return ControlResult{Processed: true, Action: "fail"}, nil
		},
	}
	return processAttemptControl(store, bead, opts, strategy)
}

// processAttemptControl is the shared retry/ralph control loop: parse
// max_attempts, find the latest attempt, quarantine a malformed graph, drive a
// pending attempt to convergence, then classify the closed attempt via the
// strategy and pass / hard-fail / spawn-next / exhaust accordingly. The three
// per-kind seams live in controlAttemptStrategy.
func processAttemptControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions, strategy controlAttemptStrategy) (ControlResult, error) {
	maxAttempts, err := strconv.Atoi(bead.Metadata[beadmeta.MaxAttemptsMetadataKey])
	if err != nil || maxAttempts < 1 {
		return ControlResult{}, fmt.Errorf("%s: invalid gc.max_attempts %q", bead.ID, bead.Metadata[beadmeta.MaxAttemptsMetadataKey])
	}

	// Find the most recent attempt.
	attempt, err := findLatestAttemptInView(store, bead, opts)
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: finding latest %s: %w", bead.ID, strategy.subjectNoun, err)
	}
	if attempt.ID == "" {
		// A control with no attempt sub-DAG cannot become valid by waiting —
		// the graph is malformed (missing seed or a seed attach marked
		// molecule_failed). Classify for the dispatcher quarantine instead of
		// fataling the serve loop, which crash-looped all dispatch for the rig.
		// See gastownhall/gascity#2798.
		opts.tracef("process-control bead=%s kind=%s quarantine reason=no_%s_found root=%s",
			bead.ID, strategy.kind, strategy.subjectNoun, bead.Metadata[beadmeta.RootBeadIDMetadataKey])
		return ControlResult{}, fmt.Errorf("%w: %s: %s", ErrControlGraphMalformed, bead.ID, strategy.missingNoun)
	}
	if attempt.Status != "closed" {
		return ensurePendingAttemptConverges(store, bead, attempt, strategy, opts)
	}

	// A retry attempt counts in gc.retry_attempt; a ralph iteration root never
	// carries that key, so it falls back to gc.attempt, which there IS the
	// iteration. RetryAttemptNumber encodes both, plus the legacy fallback for
	// retry attempts minted before the key existed.
	attemptNum := beadmeta.RetryAttemptNumber(attempt.Metadata)
	eval, err := strategy.evaluate(store, bead, attempt, attemptNum, opts)
	if err != nil {
		return ControlResult{}, err
	}
	attemptLog, err := appendAttemptLogValue(bead.Metadata[beadmeta.AttemptLogMetadataKey], attemptNum, eval.logOutcome, eval.logDetail, opts.tracef)
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: recording attempt log: %w", bead.ID, err)
	}

	switch eval.disposition {
	case attemptPass:
		closeMetadata := map[string]string{
			beadmeta.AttemptLogMetadataKey: attemptLog,
			beadmeta.OutcomeMetadataKey:    beadmeta.OutcomePass,
		}
		clearControllerSpawnErrorMetadata(closeMetadata)
		if outputJSON := attempt.Metadata[beadmeta.OutputJSONMetadataKey]; outputJSON != "" {
			closeMetadata[beadmeta.OutputJSONMetadataKey] = outputJSON
		}
		if strategy.onPass != nil {
			strategy.onPass(closeMetadata, attempt)
		}
		closed, err := closeWithMetadata(store, bead.ID, closeMetadata)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: closing passed: %w", bead.ID, err)
		}
		noteWrite(opts, bead.ID, closed)
		scopeResult, err := reconcileTerminalScopedMemberWithOptions(store, withWrittenRow(bead, closed), opts)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: reconciling enclosing scope: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "pass", Skipped: scopeResult.Skipped}, nil

	case attemptHardFail:
		closeMetadata := map[string]string{
			beadmeta.AttemptLogMetadataKey:       attemptLog,
			beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
			beadmeta.FailedAttemptMetadataKey:    strconv.Itoa(attemptNum),
			beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey:    eval.reason,
			beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
		}
		clearControllerSpawnErrorMetadata(closeMetadata)
		closed, err := closeWithMetadata(store, bead.ID, closeMetadata)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: closing hard-failed: %w", bead.ID, err)
		}
		noteWrite(opts, bead.ID, closed)
		scopeResult, err := reconcileTerminalScopedMemberWithOptions(store, withWrittenRow(bead, closed), opts)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: reconciling enclosing scope: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "hard-fail", Skipped: scopeResult.Skipped}, nil

	case attemptContinue:
		if attemptNum >= maxAttempts {
			exhaustedResult, err := strategy.exhaust(store, bead.ID, attemptNum, eval.reason, attemptLog)
			if err != nil {
				return ControlResult{}, err
			}
			scopeResult, err := reconcileClosedScopeMemberWithOptions(store, bead.ID, opts)
			if err != nil {
				return ControlResult{}, fmt.Errorf("%s: reconciling enclosing scope: %w", bead.ID, err)
			}
			exhaustedResult.Skipped += scopeResult.Skipped
			return exhaustedResult, nil
		}

		// Spawn next attempt.
		spawnMetadata := map[string]string{beadmeta.AttemptLogMetadataKey: attemptLog}
		clearControllerSpawnErrorMetadata(spawnMetadata)
		if err := store.SetMetadataBatch(bead.ID, spawnMetadata); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: recording attempt log: %w", bead.ID, err)
		}
		nextAttempt := attemptNum + 1
		if err := spawnNextAttempt(context.Background(), store, bead, nextAttempt, opts); err != nil {
			if markControllerSpawnError(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: spawning %s %d: %w", bead.ID, strategy.subjectNoun, nextAttempt, err)
		}

		return ControlResult{Processed: true, Action: "retry", Created: 1}, nil

	default:
		return ControlResult{}, fmt.Errorf("%s: unsupported attempt disposition", bead.ID)
	}
}

// ensurePendingAttemptConverges drives a not-yet-closed attempt toward
// convergence: it re-adds the blocking dep, syncs the control epoch to a
// recovered attempt, and closes any generated spec beads, returning
// ErrControlPending. Each store boundary error is classified through the
// controller spawn boundary so transient failures stay open for retry.
func ensurePendingAttemptConverges(store beads.GraphStore, bead, attempt beads.Bead, strategy controlAttemptStrategy, opts ProcessOptions) (ControlResult, error) {
	if err := ensureBlockingDependency(store, bead.ID, attempt.ID); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: blocking on pending %s %s: %w", bead.ID, strategy.subjectNoun, attempt.ID, err)
	}
	if err := syncControlEpochToAttempt(store, bead, attempt); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: advancing recovered %s epoch for %s: %w", bead.ID, strategy.subjectNoun, attempt.ID, err)
	}
	if err := closeGeneratedSpecBeadsForAttempt(store, bead, attempt); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: closing generated spec beads for pending %s %s: %w", bead.ID, strategy.subjectNoun, attempt.ID, err)
	}
	return ControlResult{}, ErrControlPending
}

// evaluateRetryAttempt classifies a closed retry attempt via its worker-result
// postconditions. classifyRetryAttempt only emits pass/hard/transient, so the
// default branch is defensive.
func evaluateRetryAttempt(store beads.GraphStore, bead, attempt beads.Bead, _ int, opts ProcessOptions) (attemptEvaluation, error) {
	result, err := classifyRetryAttemptWithPostconditions(store, attempt, opts)
	if err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: evaluating retry postconditions for %s: %w", bead.ID, attempt.ID, err)
	}
	eval := attemptEvaluation{logOutcome: result.Outcome, logDetail: result.Reason, reason: result.Reason}
	switch result.Outcome {
	case "pass":
		eval.disposition = attemptPass
	case "hard":
		eval.disposition = attemptHardFail
	case "transient":
		eval.disposition = attemptContinue
	default:
		return attemptEvaluation{}, fmt.Errorf("%s: unsupported outcome %q", bead.ID, result.Outcome)
	}
	return eval, nil
}

// evaluateRalphIteration propagates the iteration's non-gc metadata onto the
// ralph control, reloads the control so the check sees the updated values, and
// runs the check script. An iteration that failed hard closes the control as a
// hard failure without running the check; a GatePass closes the control; a
// run without a verdict re-runs the check attempt-free while the
// infrastructure budget lasts (spendCheckInfraRetry); anything else spawns the
// next iteration or exhausts.
func evaluateRalphIteration(store beads.GraphStore, bead, iteration beads.Bead, iterationNum int, opts ProcessOptions) (attemptEvaluation, error) {
	// The iteration boundary is a gate: no verdict — and no next iteration —
	// until every member of this iteration has stopped. A closed body is not
	// evidence the iteration finished: the abort path can close it while a
	// claimed sibling is still running (the abort's skip set counts only
	// unclaimed members), and a scope-check-exempt control settles it
	// forcibly on every store. Block on each live member and defer the
	// verdict; the member's close re-runs the control (gastownhall/gascity#2519).
	live, err := ralphIterationLiveMembers(store, bead, iteration, opts)
	if err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: reading live members of iteration %s: %w", bead.ID, iteration.ID, err)
	}
	if len(live) > 0 {
		for _, member := range live {
			if err := ensureBlockingDependencyWithRetry(store, bead.ID, member.ID); err != nil {
				if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
					return attemptEvaluation{}, ErrControlPending
				}
				return attemptEvaluation{}, fmt.Errorf("%s: blocking iteration drain on %s: %w", bead.ID, member.ID, err)
			}
		}
		liveIDs := make([]string, 0, len(live))
		for _, member := range live {
			liveIDs = append(liveIDs, member.ID+":"+member.Status)
		}
		opts.tracef("ralph iteration-drain-pending bead=%s iteration=%s attempt=%d live=%s",
			bead.ID, iteration.ID, iterationNum, strings.Join(liveIDs, ","))
		return attemptEvaluation{}, ErrControlPending
	}
	// Propagate non-gc metadata from the iteration to the ralph control BEFORE
	// running the check. This makes the iteration's output (e.g.,
	// review.verdict) visible on the ralph bead for check scripts that read
	// $GC_BEAD_ID metadata, and keeps it as diagnostics on a hard failure.
	if err := propagateRetrySubjectMetadata(store, bead.ID, iteration); err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: propagating iteration metadata: %w", bead.ID, err)
	}
	culprit, hard, err := ralphIterationHardFailure(store, bead, iteration, opts)
	if err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: classifying failed %s: %w", bead.ID, iteration.ID, err)
	}
	if hard {
		reason := retryFailureReason(culprit)
		opts.tracef("ralph hard-fail bead=%s iteration=%s attempt=%d culprit=%s reason=%s", bead.ID, iteration.ID, iterationNum, culprit.ID, reason)
		return attemptEvaluation{disposition: attemptHardFail, logOutcome: "hard", logDetail: reason, reason: reason}, nil
	}
	// Reload the control bead after propagation so the check sees updated values.
	reloaded, err := store.Get(bead.ID)
	if err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: reloading after propagation: %w", bead.ID, err)
	}
	// The control bead carries the check config (gc.check_path etc), and the
	// iteration is the subject whose output is being checked.
	checkResult, err := runRalphCheck(store, reloaded, iteration, iterationNum, opts)
	if err != nil {
		return attemptEvaluation{}, fmt.Errorf("%s: running check: %w", bead.ID, err)
	}
	// A check that ran past its timeout, or read blind (exit 75 or a typed
	// stderr marker), produced no verdict: re-run it on a later sweep against
	// this same iteration, charged to the control's infrastructure budget
	// instead of an attempt. Returning before the attempt log is written
	// leaves the control untouched. A GateError is a failed start
	// (formula-spec-v2 §3.1) and is graded like any failure, as is a blind
	// read once the budget is spent: the outcome itself is left as the gate
	// reported it.
	infra := checkResult.Outcome == convergence.GateTimeout
	if reason, blind := convergence.ClassifyInfraBlind(checkResult); blind {
		opts.tracef("ralph check-infra-blind bead=%s attempt=%d reason=%s exit=%s",
			bead.ID, iterationNum, reason, formatGateExitCode(checkResult.ExitCode))
		infra = true
	}
	if infra {
		if err := spendCheckInfraRetry(store, reloaded, checkResult.Outcome, iterationNum, opts); err != nil {
			return attemptEvaluation{}, err
		}
	}
	eval := attemptEvaluation{logOutcome: checkResult.Outcome, logDetail: checkResult.Stderr}
	if checkResult.Outcome == convergence.GatePass {
		eval.disposition = attemptPass
	} else {
		eval.disposition = attemptContinue
	}
	return eval, nil
}

// ralphIterationLiveMembers returns the work members of a ralph iteration
// that are still running: the same selection a scope abort skips, keyed by
// "not closed" instead of "open" so a claimed sibling counts, minus
// controller machinery. Only the dispatcher closes a control, one per root at
// a time, so an open control inside a closed iteration is mid-settlement and
// completes on a later sweep; blocking the verdict on it would leave a
// blocks edge no clean run mints (the abort settles within its cycle, but a
// crash-restarted serve can evaluate the control in between) and end in a
// different ledger than an uninterrupted one. Claimed work is the other side
// of that line: only its worker closes it, and that is the #2519 boundary
// this gate holds. A childless ralph's iteration is the work bead itself and
// has no members. The candidate pool is the root view the control loop
// already loaded, so the gate adds no store read; rootID mirrors
// ralphIterationHardFailure for controls minted before gc.root_bead_id was
// stamped.
func ralphIterationLiveMembers(store beads.GraphStore, control, iteration beads.Bead, opts ProcessOptions) ([]beads.Bead, error) {
	if iteration.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindScope {
		return nil, nil
	}
	iterationRef := strings.TrimSpace(iteration.Metadata[beadmeta.StepRefMetadataKey])
	if iterationRef == "" {
		return nil, nil
	}
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = control.ID
	}
	all, err := rootViewMembers(store, rootID, opts)
	if err != nil {
		return nil, fmt.Errorf("reading members of root %s: %w", rootID, err)
	}
	pending := scopeUnsettledMembers(iterationScopeMembers(all, rootID, iterationRef), all, "",
		func(b beads.Bead) bool { return b.Status != "closed" })
	live := make([]beads.Bead, 0, len(pending))
	for _, member := range pending {
		if !beadmeta.IsControlKind(member.Metadata[beadmeta.KindMetadataKey]) {
			live = append(live, member)
		}
	}
	slices.SortFunc(live, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
	return live, nil
}

// ralphIterationHardFailure returns the bead whose hard failure ended a failed
// ralph iteration: the iteration itself when it closed hard (a childless
// ralph's work bead, or a scope body whose abort kept its member's record), or
// else a hard-failed member of the iteration's scope. The member scan covers
// iteration bodies aborted before abortScope kept that record. Only an explicit
// hard class counts, matching the retry classifier and the legacy check path;
// an empty or transient class leaves the loop to iterate.
func ralphIterationHardFailure(store beads.GraphStore, control, iteration beads.Bead, opts ProcessOptions) (beads.Bead, bool, error) {
	if strings.TrimSpace(iteration.Metadata[beadmeta.OutcomeMetadataKey]) != beadmeta.OutcomeFail {
		return beads.Bead{}, false, nil
	}
	if closedWithHardFailure(iteration) {
		return iteration, true, nil
	}
	iterationRef := strings.TrimSpace(iteration.Metadata[beadmeta.StepRefMetadataKey])
	if iteration.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindScope || iterationRef == "" {
		return beads.Bead{}, false, nil
	}
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = control.ID
	}
	all, err := rootViewMembers(store, rootID, opts)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("reading members of root %s: %w", rootID, err)
	}
	culprit, ok := firstHardFailedMember(iterationScopeMembers(all, rootID, iterationRef), iteration.ID)
	return culprit, ok, nil
}

// iterationScopeMembers returns the members of the scope whose body carries
// iterationRef as its gc.step_ref: the beads whose gc.scope_ref names it,
// exactly or as the un-namespaced suffix matchesScopeRef also accepts.
func iterationScopeMembers(all []beads.Bead, rootID, iterationRef string) []beads.Bead {
	var members []beads.Bead
	for _, bead := range all {
		scopeRef := strings.TrimSpace(bead.Metadata[beadmeta.ScopeRefMetadataKey])
		if scopeRef == "" || bead.Metadata[beadmeta.RootBeadIDMetadataKey] != rootID {
			continue
		}
		if scopeRef == iterationRef || strings.HasSuffix(iterationRef, "."+scopeRef) {
			members = append(members, bead)
		}
	}
	return members
}

func ensureBlockingDependency(store beads.GraphStore, issueID, dependsOnID string) error {
	deps, err := store.DepList(issueID, "down")
	if err != nil {
		return err
	}
	for _, dep := range deps {
		if dep.DependsOnID == dependsOnID && dep.Type == "blocks" {
			return nil
		}
	}
	return store.DepAdd(issueID, dependsOnID, "blocks")
}

// ensureBlockingDependencyWithRetry is ensureBlockingDependency with one
// immediate re-issue of the write after a transient store failure. The ralph
// drain gate's edge is how the verdict is parked, and the member it blocks on
// can close during the failure window (a dispatched worker finishing while
// the store blips): the next sweep would then find nothing to wait on and
// end the hold without the edge a clean run always minted, so a
// crash-restarted serve and an uninterrupted one would end in different
// ledgers. One retry closes the window with no loop; a failure that persists
// returns to the caller's spawn-boundary classification unchanged.
func ensureBlockingDependencyWithRetry(store beads.GraphStore, issueID, dependsOnID string) error {
	err := ensureBlockingDependency(store, issueID, dependsOnID)
	if err == nil || !IsTransientControllerError(err) {
		return err
	}
	return ensureBlockingDependency(store, issueID, dependsOnID)
}

func controllerSpawnBoundaryPending(store beads.GraphStore, beadID string, err error, opts ProcessOptions) bool {
	if err == nil {
		return false
	}
	return markControllerSpawnError(store, beadID, err, opts)
}

func syncControlEpochToAttempt(store beads.GraphStore, control, attempt beads.Bead) error {
	current, err := strconv.Atoi(strings.TrimSpace(control.Metadata[beadmeta.ControlEpochMetadataKey]))
	if err != nil || current < 1 {
		return nil
	}
	attemptNum := beadmeta.RetryAttemptNumber(attempt.Metadata)
	if attemptNum <= current {
		return nil
	}
	writer, _, resolveErr := beads.ResolveConditionalWriter(store)
	if resolveErr != nil {
		return fmt.Errorf("syncing control epoch on %s: %w", control.ID, resolveErr)
	}
	if writer == nil {
		return store.SetMetadata(control.ID, beadmeta.ControlEpochMetadataKey, strconv.Itoa(attemptNum))
	}
	// Bounded to one re-issue from a fresh read: losing the CAS is benign
	// (another processor advanced the epoch first), but a conflict that keeps
	// recurring with a still-stale epoch is cross-key revision interference
	// and must surface as transient rather than loop (level-triggered passes
	// re-enter).
	const syncAttempts = 2
	expected := current
	for attempt := 1; attempt <= syncAttempts; attempt++ {
		ok, casErr := writer.CompareAndSetMetadataKey(control.ID, beadmeta.ControlEpochMetadataKey,
			strconv.Itoa(expected), strconv.Itoa(attemptNum))
		if ok {
			return nil
		}
		if casErr != nil && !beads.IsPreconditionFailed(casErr) {
			return fmt.Errorf("syncing control epoch on %s: %w", control.ID, casErr)
		}
		refreshed, getErr := store.Get(control.ID)
		if getErr != nil {
			return getErr
		}
		refreshedEpoch, err := strconv.Atoi(strings.TrimSpace(refreshed.Metadata[beadmeta.ControlEpochMetadataKey]))
		if err != nil || refreshedEpoch >= attemptNum {
			return nil
		}
		expected = refreshedEpoch
	}
	return fmt.Errorf("syncing control epoch on %s: conditional advance kept conflicting below attempt %d", control.ID, attemptNum)
}

func markControllerSpawnError(store beads.GraphStore, beadID string, err error, opts ProcessOptions) bool {
	metadata := map[string]string{
		beadmeta.ControllerErrorMetadataKey: err.Error(),
	}
	if IsTransientControllerError(err) && !isPartialAttemptAttachError(err) {
		metadata[beadmeta.ControllerErrorClassMetadataKey] = beadmeta.FailureClassTransient
		metadata[beadmeta.ControllerRetryableMetadataKey] = "true"
		if writeErr := store.SetMetadataBatch(beadID, metadata); writeErr != nil {
			opts.tracef("controller-spawn-error bead=%s recording transient failure metadata failed err=%v", beadID, writeErr)
		}
		return true
	}

	metadata[beadmeta.ControllerErrorClassMetadataKey] = beadmeta.FailureClassHard
	metadata[beadmeta.ControllerRetryableMetadataKey] = ""
	metadata[beadmeta.FinalDispositionMetadataKey] = beadmeta.DispositionControllerError
	if writeErr := store.SetMetadataBatch(beadID, metadata); writeErr != nil {
		opts.tracef("controller-spawn-error bead=%s recording hard failure metadata failed err=%v", beadID, writeErr)
	}
	// Settle any enclosing scope before the bead closes so a controller_error
	// terminal closure does not leave the scope body stalled: once the bead is
	// closed nothing re-drives that settle.
	if _, settleErr := closeScopedControl(store, beadID, map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail}, "", opts); settleErr != nil {
		opts.tracef("controller-spawn-error bead=%s settling enclosing scope before close failed err=%v", beadID, settleErr)
		// The hard error is terminal regardless: close the bead and reconcile
		// the scope best-effort, as before the settle-first order.
		if closeErr := setOutcomeAndClose(store, beadID, beadmeta.OutcomeFail); closeErr != nil {
			opts.tracef("controller-spawn-error bead=%s closing failed bead failed err=%v", beadID, closeErr)
		}
		if _, scopeErr := reconcileClosedScopeMemberWithOptions(store, beadID, opts); scopeErr != nil {
			opts.tracef("controller-spawn-error bead=%s reconciling enclosing scope failed err=%v", beadID, scopeErr)
		}
	}
	return false
}

func clearControllerSpawnErrorMetadata(metadata map[string]string) {
	metadata[beadmeta.ControllerErrorMetadataKey] = ""
	metadata[beadmeta.ControllerErrorClassMetadataKey] = ""
	metadata[beadmeta.ControllerRetryableMetadataKey] = ""
	// The Tier-B budget anchor rides with the error it bounds: a bead that
	// reached a clean disposition must not carry an expired deadline into a
	// later life (re-mint, reopen) and quarantine itself on its first refusal.
	metadata[beadmeta.ControllerRetryFirstSeenMetadataKey] = ""
	metadata[beadmeta.ControllerRetryCountMetadataKey] = ""
	// The pending budget rides along for the same reason, plus one of its own:
	// gc.control_pending_stalled is a one-shot latch, so a bead that carried it
	// into a later life would never escalate a second, genuinely never-healing
	// pending wait.
	metadata[beadmeta.ControlPendingReasonMetadataKey] = ""
	metadata[beadmeta.ControlPendingCountMetadataKey] = ""
	metadata[beadmeta.ControlPendingFirstSeenMetadataKey] = ""
	metadata[beadmeta.ControlPendingStalledMetadataKey] = ""
}

func isPartialAttemptAttachError(err error) bool {
	var partial *partialAttemptAttachError
	return errors.As(err, &partial)
}

var errTransientControllerBoundary = errors.New("transient controller boundary error")

func markTransientControllerBoundaryError(err error) error {
	if err == nil || errors.Is(err, errTransientControllerBoundary) {
		return err
	}
	return fmt.Errorf("%w: %w", errTransientControllerBoundary, err)
}

// ControllerErrorTier classifies a control-dispatch failure by what the bead
// store DID, which is the only distinction that decides whether retrying may be
// unbounded.
//
// Before this split, "transient" answered one question — retry? — and every yes
// meant retry forever. That is how a control bead and the bead it must close
// blocked each other for three days across six cities while every health metric
// stayed green: the store was answering, and answering "no", 353 times an hour.
//
// The tier boundary is also exactly the line where a persisted retry budget is
// implementable. A store that never answered cannot be asked to record how long
// we have been asking it, so Tier A must stay unbounded and stateless. A store
// that answered and refused is by construction available to hold the deadline.
type ControllerErrorTier int

const (
	// TierUndeclared is the zero value and is never a valid classification of a
	// real error. It exists so that an entry appended to transientNeedles
	// without a tier is an INVALID state rather than a silent default into the
	// unbounded tier: the classifier refuses to match such an entry, and
	// TestEveryTransientNeedleDeclaresATier fails the build. Adding a needle is
	// how this class of outage gets reintroduced, so adding one must not be
	// possible without answering "bounded or not?".
	TierUndeclared ControllerErrorTier = iota
	// TierNone means the error is not transient at all: the caller takes its
	// terminal path (quarantine).
	TierNone
	// TierAvailability is Tier A: the store never answered — timeouts, refused
	// or reset connections, lock contention, a tripped Dolt breaker. These
	// self-clear when the outage does, so retry is unbounded, exactly as it was
	// before the tier split.
	TierAvailability
	// TierSemantic is Tier B: the store answered and REFUSED on the current
	// graph state. Repeating the question cannot change the answer, so a
	// refusal that outlives its budget is a graph bug, not weather, and the
	// caller escalates it loudly instead of retrying forever.
	TierSemantic
)

// String renders the tier for trace lines and bead metadata.
func (t ControllerErrorTier) String() string {
	switch t {
	case TierNone:
		return "none"
	case TierAvailability:
		return "availability"
	case TierSemantic:
		return "semantic"
	default:
		return "undeclared"
	}
}

// transientNeedle pairs a lowercased error-message substring with the tier it
// classifies into. The tier is a required field in practice: its zero value
// (TierUndeclared) is rejected by both the classifier and
// TestEveryTransientNeedleDeclaresATier.
type transientNeedle struct {
	needle string
	tier   ControllerErrorTier
}

// transientNeedles is the string fallback for wrapped Dolt/MySQL/sqlite/bd
// messages that arrive through the bead store CLI boundary with no typed error
// to match on.
var transientNeedles = []transientNeedle{
	{needle: "i/o timeout", tier: TierAvailability},
	{needle: "context deadline exceeded", tier: TierAvailability},
	{needle: "invalid connection", tier: TierAvailability},
	{needle: "connection refused", tier: TierAvailability},
	{needle: "connection reset by peer", tier: TierAvailability},
	{needle: "broken pipe", tier: TierAvailability},
	{needle: "bad connection", tier: TierAvailability},
	{needle: "server has gone away", tier: TierAvailability},
	{needle: "too many connections", tier: TierAvailability},
	{needle: "lock wait timeout", tier: TierAvailability},
	{needle: "deadlock found", tier: TierAvailability},
	// Dolt's own 1213/40001 text ("serialization failure: this transaction
	// conflicts with a committed transaction from another client, try
	// restarting transaction") shares the MySQL error number with "Deadlock
	// found" but none of its words. It is the same lock contention, and it only
	// reaches this classifier once the store layer's bounded write retry has
	// already lost the race — so it is Tier A, never a hard quarantine.
	{needle: "serialization failure", tier: TierAvailability},
	{needle: "conflicts with a committed transaction", tier: TierAvailability},
	{needle: "database is locked", tier: TierAvailability},
	{needle: "database table is locked", tier: TierAvailability},
	{needle: "sqlite_busy", tier: TierAvailability},
	// The store answered and refused: the target's blocker set is non-empty
	// right now. #5020 classified this as transient on the premise that "a
	// workflow root may remain blocked briefly while sibling work closes" —
	// but in all seven pairs of its own motivating evidence
	// (gastownhall/gascity#4975) the bead being quarantined IS the bead named
	// as the blocker, so no sibling was ever going to close it. The premise
	// holds for a genuine sibling race, which is why the classification stays;
	// what it must never imply again is UNBOUNDED, which is why it is Tier B.
	{needle: "cannot close blocked issue", tier: TierSemantic},
	// bd's client-side Dolt breaker fails fast while the server is down.
	// These errors are recoverable, so a long-running control dispatcher
	// must keep sweeping rather than exit permanently during the outage.
	{needle: "dolt circuit breaker is open", tier: TierAvailability},
	{needle: "server appears down, failing fast", tier: TierAvailability},
	{needle: "dolt server unreachable", tier: TierAvailability},
	// A store read that times out never answered, so it is Tier A wherever it
	// is raised. isTransientWorkQueryFailure already said so for the drain
	// work-query path (6d74360fc5); scoping it to that one message prefix left
	// every other caller quarantining on the first refusal — most visibly
	// processWorkflowFinalize's outcome read, whose wrapper is "resolving
	// workflow outcome" (gastownhall/gascity#5729).
	{needle: "timed out after", tier: TierAvailability},
	// bd cancels its root context only on SIGINT/SIGTERM/SIGHUP, so this text
	// means a stop cut a bd command short — typically a drain signaling the
	// dispatcher's children before the dispatcher itself. A command that never
	// finished never answered, which is Tier A wherever it is raised (the same
	// reasoning as "timed out after"); the control kinds are level-triggered,
	// so a canceled write re-enters like any other ambiguous write here.
	{needle: "context canceled", tier: TierAvailability},
}

// ClassifyControllerError is the dispatch/store transient classifier for
// control spawn and spawn-state update boundaries. Prefer typed checks when
// callers expose them; the string fallback covers wrapped Dolt/MySQL/tmux
// messages that arrive through the bead store CLI boundary.
//
// When an error matches needles from both tiers, Tier A wins: a store that is
// also unreachable must never have a semantic budget burned against it.
func ClassifyControllerError(err error) ControllerErrorTier {
	if err == nil {
		return TierNone
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TierAvailability
	}
	// The typed twin of the "context canceled" needle: a source-workflow lock
	// wait cut short by the dispatcher's stop signal returns ctx.Err() itself.
	if errors.Is(err, context.Canceled) {
		return TierAvailability
	}
	if errors.Is(err, errTransientControllerBoundary) {
		return TierAvailability
	}
	// Conditional-write contention and capability loss are level-triggered
	// re-entry classes, never terminal dispositions: exhaustion means the
	// store could not get a clean shot (re-enter and retry), and a runtime
	// unsupported latch means the next resolve degrades (auto) or refuses
	// (require) — neither is a broken control. A require refusal
	// (ConditionalWritesRequiredError) is deliberately NOT here: it is a
	// persistent policy refusal and stays hard/fail-closed.
	if beads.IsCASRetriesExhausted(err) || beads.IsConditionalWriteUnsupported(err) {
		return TierAvailability
	}
	msg := strings.ToLower(err.Error())
	if isTransientWorkQueryFailure(msg) {
		return TierAvailability
	}
	tier := TierNone
	for _, entry := range transientNeedles {
		// An undeclared tier fails closed: the needle stops matching, so the
		// error escalates on its own instead of inheriting unbounded retry.
		if entry.tier == TierUndeclared || !strings.Contains(msg, entry.needle) {
			continue
		}
		if entry.tier == TierAvailability {
			return TierAvailability
		}
		tier = entry.tier
	}
	return tier
}

// IsTransientControllerError reports whether the controller should retry rather
// than quarantine. It is tier-blind on purpose: callers that only need "retry?"
// keep using it, and callers that must bound the retry ask
// ClassifyControllerError for the tier.
func IsTransientControllerError(err error) bool {
	switch ClassifyControllerError(err) {
	case TierAvailability, TierSemantic:
		return true
	default:
		return false
	}
}

func isTransientWorkQueryFailure(msg string) bool {
	if !strings.Contains(msg, "running work query") {
		return false
	}
	workQueryNeedles := []string{
		"signal: killed",
		"signal: terminated",
		"exit status 137",
		"exit status 143",
		"timed out after",
	}
	for _, needle := range workQueryNeedles {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func handleRetryExhaustion(store beads.GraphStore, beadID string, attemptNum int, reason, onExhausted, attemptLog string) (ControlResult, error) {
	if onExhausted == beadmeta.DispositionSoftFail {
		closeMetadata := map[string]string{
			beadmeta.AttemptLogMetadataKey:       attemptLog,
			beadmeta.OutcomeMetadataKey:          beadmeta.OutcomePass,
			beadmeta.FailedAttemptMetadataKey:    strconv.Itoa(attemptNum),
			beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassTransient,
			beadmeta.FailureReasonMetadataKey:    reason,
			beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionSoftFail,
		}
		clearControllerSpawnErrorMetadata(closeMetadata)
		if err := updateMetadataAndClose(store, beadID, closeMetadata); err != nil {
			return ControlResult{}, fmt.Errorf("%s: closing soft-failed: %w", beadID, err)
		}
		return ControlResult{Processed: true, Action: "soft-fail"}, nil
	}

	closeMetadata := map[string]string{
		beadmeta.AttemptLogMetadataKey:       attemptLog,
		beadmeta.OutcomeMetadataKey:          beadmeta.OutcomeFail,
		beadmeta.FailedAttemptMetadataKey:    strconv.Itoa(attemptNum),
		beadmeta.FailureClassMetadataKey:     beadmeta.FailureClassTransient,
		beadmeta.FailureReasonMetadataKey:    reason,
		beadmeta.FinalDispositionMetadataKey: beadmeta.DispositionHardFail,
	}
	clearControllerSpawnErrorMetadata(closeMetadata)
	if err := updateMetadataAndClose(store, beadID, closeMetadata); err != nil {
		return ControlResult{}, fmt.Errorf("%s: closing exhausted: %w", beadID, err)
	}
	return ControlResult{Processed: true, Action: "fail"}, nil
}

// spawnNextAttempt deserializes the frozen step spec, builds an attempt recipe,
// and calls molecule.Attach to graft it onto the control bead.
func spawnNextAttempt(ctx context.Context, store beads.GraphStore, control beads.Bead, attemptNum int, opts ProcessOptions) error {
	specJSON := control.Metadata[beadmeta.SourceStepSpecMetadataKey]
	if specJSON == "" {
		// New path: look up the spec bead.
		spec, err := findSpecBead(store, control)
		if err != nil {
			return fmt.Errorf("control bead %s: finding spec bead: %w", control.ID, err)
		}
		specJSON = spec.Description
	}

	var step formula.Step
	if err := json.Unmarshal([]byte(specJSON), &step); err != nil {
		return fmt.Errorf("deserializing step spec: %w", err)
	}

	recipe := buildAttemptRecipe(&step, control, attemptNum)

	// Attach bypasses graph compile routing, so spawned attempts need their
	// execution lane restored manually. Prefer each step's explicit target when
	// available, and only inherit the parent execution lane as a fallback.
	executionRoute := strings.TrimSpace(control.Metadata[beadmeta.ExecutionRoutedToMetadataKey])
	executionRigContext := strings.TrimSpace(control.Metadata[beadmeta.ExecutionRigContextMetadataKey])
	routeCfg, err := opts.routeConfig()
	if err != nil {
		// A route-config load/parse failure is environmental and transient (a
		// momentary city.toml read or include-resolution blip), not a permanent
		// defect in this molecule. Classify it as a transient controller-boundary
		// error so the spawn boundary retries it as pending instead of
		// quarantining an in-flight molecule. Terminal fail-closed stays reserved
		// for a config that loads successfully but lacks the required
		// store-scoped dispatcher (controlDispatcherTargetForExecutionTarget).
		return markTransientControllerBoundaryError(fmt.Errorf("loading attempt route config: %w", err))
	}
	rootStoreRef := strings.TrimSpace(control.Metadata[beadmeta.RootStoreRefMetadataKey])
	for i := range recipe.Steps {
		if recipe.Steps[i].Metadata[beadmeta.KindMetadataKey] == beadmeta.KindSpec {
			continue
		}
		if executionRigContext != "" && strings.TrimSpace(recipe.Steps[i].Metadata[beadmeta.ExecutionRigContextMetadataKey]) == "" {
			if recipe.Steps[i].Metadata == nil {
				recipe.Steps[i].Metadata = make(map[string]string)
			}
			recipe.Steps[i].Metadata[beadmeta.ExecutionRigContextMetadataKey] = executionRigContext
		}
		if rootStoreRef != "" {
			if recipe.Steps[i].Metadata == nil {
				recipe.Steps[i].Metadata = make(map[string]string)
			}
			// The parent graph owns attached attempts. Ignore stale fragment
			// metadata so routing and molecule.Attach's persisted store ref agree.
			recipe.Steps[i].Metadata[beadmeta.RootStoreRefMetadataKey] = rootStoreRef
		}
		target := strings.TrimSpace(recipe.Steps[i].Metadata[beadmeta.RunTargetMetadataKey])
		if target == "" {
			target = strings.TrimSpace(recipe.Steps[i].Metadata[beadmeta.RoutedToMetadataKey])
		}
		if target == "" {
			target = strings.TrimSpace(recipe.Steps[i].Assignee)
		}
		if target == "" {
			target = executionRoute
		} else {
			stepRigContext := strings.TrimSpace(recipe.Steps[i].Metadata[beadmeta.ExecutionRigContextMetadataKey])
			target = qualifyAttemptTargetWithSourceRoute(target, executionRoute, stepRigContext, routeCfg)
		}
		if isAttemptControlKind(recipe.Steps[i].Metadata[beadmeta.KindMetadataKey]) {
			if err := applyAttemptControlStepRoute(&recipe.Steps[i], target, routeCfg, opts.Sessions); err != nil {
				return fmt.Errorf("routing attempt control step %s: %w", recipe.Steps[i].ID, err)
			}
			continue
		}
		if target == "" {
			continue
		}
		applyAttemptStepRoute(&recipe.Steps[i], target, routeCfg, opts.Sessions)
	}

	inheritRootHolderAssignee(store, control, recipe, opts)

	epoch := 0
	if raw := control.Metadata[beadmeta.ControlEpochMetadataKey]; raw != "" {
		epoch, _ = strconv.Atoi(raw)
	}

	// The attempt molecule lives in the control's own store, labeled with the
	// recipe's class (molecule.RecipeClass). A work-class attempt is a v1
	// molecule poured into that store, so its work label is a relabel of the
	// graph store until the T7 Molecule intent.
	target := beads.GraphMolecule(store)
	if molecule.RecipeClass(recipe) != coordclass.ClassGraph {
		target = beads.WorkMolecule(beads.WorkStore(store))
	}
	result, err := molecule.Attach(ctx, target, recipe, control.ID, molecule.AttachOptions{
		IdempotencyKey: fmt.Sprintf("%s:attempt:%d", control.ID, attemptNum),
		ExpectedEpoch:  epoch,
	})
	if err != nil {
		// An epoch conflict is a ROUTINE convergence signal under the CAS-last
		// fence: another processor won this attempt, and the next
		// level-triggered pass re-enters and converges on the winner through
		// findExistingAttach. It must classify transient — the partial-attach
		// hard path below exists for genuinely broken (crash-partial)
		// attempts, and routing a normal fence loser there terminally closes
		// the shared control, making the promised convergence impossible.
		if errors.Is(err, molecule.ErrEpochConflict) {
			return markTransientControllerBoundaryError(fmt.Errorf("attach epoch conflict on %s attempt %d (fence lost; converging next pass): %w", control.ID, attemptNum, err))
		}
		failedRootID, lookupErr := failedAttemptAttachRootID(store, control, attemptNum)
		if lookupErr != nil {
			return &failedAttemptAttachLookupError{lookupErr: lookupErr, err: err}
		}
		if failedRootID != "" {
			return &partialAttemptAttachError{rootID: failedRootID, err: err}
		}
		return err
	}
	if err := closeAttachedSpecBeads(store, recipe, result); err != nil {
		return err
	}
	return nil
}

// inheritRootHolderAssignee pins session-affine worker steps of a freshly
// routed attempt recipe to the workflow root's live holder.
//
// Pool routing mints attempts unassigned — a session binds on claim — but a
// step that requires session affinity with a continuation group belongs to the
// session already holding the workflow root; left open and unassigned, any
// fresh pool session can claim it while the root's holder is live. When the
// root is in progress and held, its assignee is copied onto every eligible
// step in the holder's lane without touching the step's route, labels, or
// affinity metadata.
//
// The holder's lane is the route it claimed the root under (rootClaimRoute).
// A step the formula routed to a different lane is never pinned: an assignee
// is served its work whatever the work's route, so the pin would hand another
// agent template's step to the holder and hide it from the pool the formula
// routed it to. A root that records no route, or a step routed nowhere,
// leaves no lane to disagree with, and the step is pinned.
//
// The container is resolved the way attachment resolves it (workflow_id,
// then gc.root_bead_id, then the control itself); a control self-rooted at its
// own id has no enclosing workflow to inherit a holder from. The root is read
// here, at spawn time, and only when an eligible step exists: the holder is a
// lease the reconciler clears when its session dies, and a root read earlier
// in this invocation (a ralph exec check can run for minutes before the next
// iteration spawns) can name a holder that has since died or handed off. Any
// read miss keeps today's behavior: a root that cannot supply a holder leaves
// the recipe unchanged and the spawn proceeds unassigned, and a failed lookup
// is traced (control id, root id, error) so the fallback stays observable
// instead of vanishing silently. Each pin, and each step left unpinned because
// it is routed off the holder's lane, is traced too, so the inheritance is
// observable end to end.
func inheritRootHolderAssignee(store beads.GraphStore, control beads.Bead, recipe *formula.Recipe, opts ProcessOptions) {
	var eligible []*formula.RecipeStep
	for i := range recipe.Steps {
		if affineStepEligibleForRootHolder(&recipe.Steps[i]) {
			eligible = append(eligible, &recipe.Steps[i])
		}
	}
	// Read the root only when an affine step needs it: the common retry pays
	// no extra store call.
	if len(eligible) == 0 {
		return
	}
	rootID := beadmeta.ResolveNestingRootID(control.Metadata, control.ID)
	if rootID == control.ID {
		return
	}
	root, err := store.Get(rootID)
	if err != nil {
		// The fallback keeps the recipe unassigned — a root the store cannot
		// supply never fails the spawn — but the miss is traced so the
		// fallback stays observable instead of vanishing silently.
		opts.tracef("spawn-attempt bead=%s root=%s holder lookup failed err=%v (attempt stays unassigned)",
			control.ID, rootID, err)
		return
	}
	if !strings.EqualFold(strings.TrimSpace(root.Status), "in_progress") {
		return
	}
	holder := strings.TrimSpace(root.Assignee)
	if holder == "" {
		return
	}
	lane := rootClaimRoute(root)
	for _, step := range eligible {
		routed := strings.TrimSpace(step.Metadata[beadmeta.RoutedToMetadataKey])
		if !holderLaneServesRoute(lane, routed) {
			opts.tracef("spawn-attempt bead=%s root=%s holder=%s lane=%s left affine step=%s routed_to=%s unpinned (routed off the holder's lane)",
				control.ID, rootID, holder, lane, step.ID, routed)
			continue
		}
		step.Assignee = holder
		opts.tracef("spawn-attempt bead=%s root=%s holder=%s pinned affine step=%s",
			control.ID, rootID, holder, step.ID)
	}
}

// rootClaimRoute returns the route a session claims root under, resolved the
// way the hook's claim path resolves a candidate's route (hookClaimRoute in
// cmd/gc): its gc.routed_to, else the gc.run_target of a workflow root that
// was never expanded, a root-only molecule whose root is itself the work. An
// expanded root is never claimed by route, so its run target names no lane.
func rootClaimRoute(root beads.Bead) string {
	if routed := strings.TrimSpace(root.Metadata[beadmeta.RoutedToMetadataKey]); routed != "" {
		return routed
	}
	if strings.TrimSpace(root.Metadata[beadmeta.KindMetadataKey]) != beadmeta.KindWorkflow ||
		strings.TrimSpace(root.Metadata[beadmeta.WorkflowExpandedMetadataKey]) == "true" {
		return ""
	}
	return strings.TrimSpace(root.Metadata[beadmeta.RunTargetMetadataKey])
}

// holderLaneServesRoute reports whether a step routed to routed belongs to the
// root holder's lane. Routes compare the way the hook compares them
// (agent.RouteIdentitiesEqual); a blank lane or route has nothing to disagree
// with.
func holderLaneServesRoute(lane, routed string) bool {
	return lane == "" || routed == "" || agent.RouteIdentitiesEqual(routed, lane)
}

// affineStepEligibleForRootHolder reports whether a routed attempt recipe step
// is session-affine worker work eligible to inherit the workflow root's
// holder: executable (no control or topology kinds), not parked on a dispatch
// hold (hold:mayor / hold:external — a held bead is not work for any session,
// the root holder included), unassigned, and carrying a required session
// affinity with a nonblank continuation group.
func affineStepEligibleForRootHolder(step *formula.RecipeStep) bool {
	if !isSharedDrainExecutableStep(step) {
		return false
	}
	if beadmeta.HasDispatchHold(step.Labels) {
		return false
	}
	if strings.TrimSpace(step.Assignee) != "" {
		return false
	}
	if step.Metadata == nil {
		return false
	}
	if strings.TrimSpace(step.Metadata[beadmeta.SessionAffinityMetadataKey]) != "require" {
		return false
	}
	return strings.TrimSpace(step.Metadata[beadmeta.ContinuationGroupMetadataKey]) != ""
}

type partialAttemptAttachError struct {
	rootID string
	err    error
}

func (e *partialAttemptAttachError) Error() string {
	return fmt.Sprintf("partial attempt attach %s is marked molecule_failed: %v", e.rootID, e.err)
}

func (e *partialAttemptAttachError) Unwrap() error {
	return e.err
}

type failedAttemptAttachLookupError struct {
	lookupErr error
	err       error
}

func (e *failedAttemptAttachLookupError) Error() string {
	return fmt.Sprintf("checking failed attempt attach state: %v; original attach error: %v", e.lookupErr, e.err)
}

func (e *failedAttemptAttachLookupError) Unwrap() []error {
	return []error{e.lookupErr, e.err}
}

func failedAttemptAttachRootID(store beads.GraphStore, control beads.Bead, attemptNum int) (string, error) {
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = control.ID
	}
	matches, err := beads.LiveFor(store).List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.IdempotencyKeyMetadataKey: fmt.Sprintf("%s:attempt:%d", control.ID, attemptNum),
			beadmeta.RootBeadIDMetadataKey:     rootID,
			beadmeta.MoleculeFailedMetadataKey: "true",
		},
	})
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", nil
	}
	return matches[0].ID, nil
}

func qualifyAttemptTargetWithSourceRoute(target, sourceRoute, rigContext string, cfg *config.City) string {
	target = strings.TrimSpace(target)
	if target == "" || strings.Contains(target, "/") || cfg == nil {
		return target
	}
	sourceRoute = strings.TrimSpace(sourceRoute)
	if slash := strings.IndexByte(sourceRoute, '/'); slash > 0 {
		if candidate := qualifyBareTargetWithRigPrefix(target, sourceRoute[:slash], cfg); candidate != "" {
			return candidate
		}
	}
	// The source route carried no rig qualifier of its own (for example a
	// nested/runtime-minted retry control, which never gets
	// gc.execution_routed_to stamped — only compile-time graphroute
	// decoration does). Fall back to the step's own execution rig context,
	// which is always backfilled onto attempt-spawned steps, so a
	// rig-scoped bare target does not lose its rig qualifier on retry.
	if candidate := qualifyBareTargetWithRigPrefix(target, rigContext, cfg); candidate != "" {
		return candidate
	}
	return target
}

// setIterationMetadata records gc.iteration, or removes it when the step has no
// iteration to speak of. A plain retry outside any loop is the second case, and
// leaving a stale key there would name a directory that belongs to some other
// molecule's loop.
func setIterationMetadata(meta map[string]string, iteration string) {
	if iteration == "" {
		delete(meta, beadmeta.IterationMetadataKey)
		return
	}
	meta[beadmeta.IterationMetadataKey] = iteration
}

// attemptIteration returns which loop iteration an attempt's sub-DAG belongs to,
// tracked separately from gc.attempt. A ralph step's attempts ARE its
// iterations, so it defines the value; every other step inherits it from its
// control, which is the only way a retry nested inside a ralph body learns which
// iteration it is retrying within. Derived from the live control chain and never
// from the frozen spec, so a stale copy in step.Metadata cannot survive.
func attemptIteration(step *formula.Step, control beads.Bead, attemptNum int) string {
	if step.Ralph != nil {
		return strconv.Itoa(attemptNum)
	}
	return strings.TrimSpace(control.Metadata[beadmeta.IterationMetadataKey])
}

// applyRalphBodyChildControls rewrites the counters and lineage a ralph body
// child must take from the live control chain instead of its frozen spec. The
// iteration is inherited so a retry nested in the body knows which iteration it
// is retrying within; setIterationMetadata clears it for a non-loop child. A
// ralph body child additionally resets its retry counter to the child's own
// spec attempt each iteration (RalphBodyChildAttempt), so an iteration-N child
// is not born exhausted, and namespaces a bare gc.control_for under this attempt
// so sibling attempt roots stop colliding on a shared gc.step_id across
// iterations.
func applyRalphBodyChildControls(childMeta map[string]string, step, child *formula.Step, attemptNum int, iteration, attemptPrefix string) {
	setIterationMetadata(childMeta, iteration)
	if step.Ralph == nil {
		return
	}
	childMeta[beadmeta.AttemptMetadataKey] = formula.RalphBodyChildAttempt(child, attemptNum)
	if retryAttempt := formula.RalphBodyChildRetryAttempt(child); retryAttempt != "" {
		childMeta[beadmeta.RetryAttemptMetadataKey] = retryAttempt
	} else {
		delete(childMeta, beadmeta.RetryAttemptMetadataKey)
	}
	// Same S38 rewrite namespaceRalphBodySteps applies at compile time, extended
	// to the shape it missed. A frozen ralph body arrives already retry-expanded,
	// so a nested control's attempt root carries gc.control_for as the BARE child
	// id — identical in every outer iteration. Left bare, each iteration's
	// control matches all its siblings' attempt roots through the shared
	// gc.step_id identity member, and only max(gc.attempt) told them apart. That
	// tiebreak was the iteration index being stamped as an attempt number, so it
	// disappears with the counter split; the ref has to carry the distinction it
	// was always supposed to carry. buildNestedControlSeed already yields this
	// form for nested ralphs, whose synthetic control is keyed by the namespaced
	// child ref.
	if cf := strings.TrimSpace(child.Metadata[beadmeta.ControlForMetadataKey]); cf != "" {
		childMeta[beadmeta.ControlForMetadataKey] = attemptPrefix + "." + cf
	}
}

// qualifyBareTargetWithRigPrefix returns rigPrefix+"/"+target when that
// qualified identity resolves to a configured agent or named session, or ""
// when rigPrefix is empty or the candidate does not resolve.
func qualifyBareTargetWithRigPrefix(target, rigPrefix string, cfg *config.City) string {
	rigPrefix = strings.TrimSpace(rigPrefix)
	if rigPrefix == "" {
		return ""
	}
	candidate := rigPrefix + "/" + target
	if config.FindAgent(cfg, candidate) != nil || config.FindNamedSession(cfg, candidate) != nil {
		return candidate
	}
	return ""
}

// buildAttemptRecipe constructs a minimal formula.Recipe for one attempt
// from the frozen step spec.
func buildAttemptRecipe(step *formula.Step, control beads.Bead, attemptNum int) *formula.Recipe {
	// stepID is the bare logical ID for metadata grouping.
	stepID := control.Metadata[beadmeta.StepIDMetadataKey]
	if stepID == "" {
		stepID = control.ID
	}
	// stepRef is the fully namespaced ref (e.g., mol-demo-v2.self-review)
	// so Attach-created beads match the same namespace as compiler-created ones.
	stepRef := control.Metadata[beadmeta.StepRefMetadataKey]
	if stepRef == "" {
		stepRef = stepID
	}

	var attemptPrefix string
	if step.Ralph != nil {
		attemptPrefix = fmt.Sprintf("%s.iteration.%d", stepRef, attemptNum)
	} else {
		attemptPrefix = fmt.Sprintf("%s.attempt.%d", stepRef, attemptNum)
	}

	iteration := attemptIteration(step, control, attemptNum)

	// Root step for the attempt sub-DAG.
	// For ralph iterations with children, the root is a scope bead.
	// For simple retries, it's the work bead itself (no wrapper).
	rootKind := beadmeta.KindTask
	if step.Ralph != nil && len(step.Children) > 0 {
		rootKind = beadmeta.KindScope
	}
	rootMeta := make(map[string]string, len(step.Metadata))
	// Preserve formula-specified retry metadata such as required artifacts.
	for k, v := range step.Metadata {
		rootMeta[k] = v
	}
	rootMeta[beadmeta.KindMetadataKey] = rootKind
	rootMeta[beadmeta.StepIDMetadataKey] = stepID
	rootMeta[beadmeta.StepRefMetadataKey] = attemptPrefix
	// gc.control_for is the durable lineage pointer back to the control bead.
	// Written AFTER the step.Metadata copy loop so a formula-authored value
	// cannot shadow it. control.ID is a real store bead ID for top-level mints
	// and the control's namespaced step ref for nested seeds
	// (buildNestedControlSeed) — both are covered by findLatestAttempt's
	// identity set.
	rootMeta[beadmeta.ControlForMetadataKey] = control.ID
	// gc.logical_bead_id mirrors gc.control_for so isRetryAttemptSubject (v1
	// pattern check via runtime.go) recognizes this attempt root as
	// retry-managed. Without it, a deliverable attempt that bare-closes with
	// no flat gc.outcome (its result is carried by the logical retry/iteration
	// evaluation, not the attempt itself) is misclassified as an
	// abort_scope-triggering failure by beadOutcomeFailed instead of being
	// exempted as a retry attempt. See gc-yydp6f.
	rootMeta[beadmeta.LogicalBeadIDMetadataKey] = control.ID
	setIterationMetadata(rootMeta, iteration)
	// Counters are written after gc.iteration so StampRetryAttempt can see it.
	// A ralph iteration root counts iterations in gc.attempt and has no retry
	// counter; a retry attempt root counts in gc.retry_attempt and keeps the
	// enclosing iteration (if any) in gc.attempt.
	if step.Ralph != nil {
		rootMeta[beadmeta.AttemptMetadataKey] = strconv.Itoa(attemptNum)
		delete(rootMeta, beadmeta.RetryAttemptMetadataKey)
	} else {
		beadmeta.StampRetryAttempt(rootMeta, attemptNum)
	}
	if step.OnComplete != nil {
		rootMeta[beadmeta.OutputJSONRequiredMetadataKey] = "true"
	}
	// Ralph iterations need scope metadata for grouping.
	if rootKind == beadmeta.KindScope {
		rootMeta[beadmeta.ScopeRoleMetadataKey] = beadmeta.ScopeRoleBody
		rootMeta[beadmeta.ScopeNameMetadataKey] = stepID
		rootMeta[beadmeta.RalphStepIDMetadataKey] = stepID
	}
	rootStep := formula.RecipeStep{
		ID:          attemptPrefix,
		Title:       step.Title,
		Description: step.Description,
		Type:        step.Type,
		IsRoot:      true,
		Labels:      append([]string{}, step.Labels...),
		Assignee:    step.Assignee,
		Metadata:    rootMeta,
	}
	if step.Type == "" {
		rootStep.Type = "task"
	}

	recipe := &formula.Recipe{
		Name:  attemptPrefix,
		Steps: []formula.RecipeStep{rootStep},
	}
	var fanoutSteps []formula.RecipeStep
	var fanoutDeps []formula.RecipeDep
	var fanoutControls []formula.RecipeStep
	fanoutControlByStep := make(map[string]string)
	var nestedSeedSteps []formula.RecipeStep
	var nestedSeedDeps []formula.RecipeDep

	// For steps with children (scoped ralph), add children as sub-steps.
	// Children may have retry/ralph config — propagate their metadata
	// so the beads get the correct gc.kind for logical grouping.
	if len(step.Children) > 0 {
		// Collect top-level child IDs so the scope bead blocks on them.
		var topChildIDs []string
		for _, child := range step.Children {
			topChildIDs = append(topChildIDs, attemptPrefix+"."+child.ID)
		}
		// Wire scope → children: scope closes when all children close.
		for _, cid := range topChildIDs {
			recipe.Deps = append(recipe.Deps, formula.RecipeDep{
				StepID:      attemptPrefix,
				DependsOnID: cid,
				Type:        "blocks",
			})
		}

		for _, child := range step.Children {
			childID := attemptPrefix + "." + child.ID
			childMeta := map[string]string{
				beadmeta.AttemptMetadataKey:     strconv.Itoa(attemptNum),
				beadmeta.StepRefMetadataKey:     childID,
				beadmeta.StepIDMetadataKey:      child.ID,
				beadmeta.ScopeRefMetadataKey:    attemptPrefix,
				beadmeta.RalphStepIDMetadataKey: stepID,
				beadmeta.ScopeRoleMetadataKey:   beadmeta.ScopeRoleMember,
				beadmeta.OnFailMetadataKey:      "abort_scope",
			}
			// Copy formula-defined metadata from the child step.
			for k, v := range child.Metadata {
				if _, exists := childMeta[k]; !exists {
					childMeta[k] = v
				}
			}
			// Rewrite the counters and lineage a ralph body child must take from
			// the live control chain rather than its frozen spec. Applied after
			// the copy loop, for the same reason gc.control_for is on the root: a
			// value carried in a frozen spec must not shadow them.
			applyRalphBodyChildControls(childMeta, step, child, attemptNum, iteration, attemptPrefix)
			if child.OnComplete != nil {
				childMeta[beadmeta.OutputJSONRequiredMetadataKey] = "true"
			}
			// Derive gc.kind and control metadata from retry/ralph config.
			if child.Retry != nil {
				childMeta[beadmeta.KindMetadataKey] = beadmeta.KindRetry
				childMeta[beadmeta.MaxAttemptsMetadataKey] = strconv.Itoa(child.Retry.MaxAttempts)
				childMeta[beadmeta.ControlEpochMetadataKey] = "1"
				if child.Retry.OnExhausted != "" {
					childMeta[beadmeta.OnExhaustedMetadataKey] = child.Retry.OnExhausted
				} else {
					childMeta[beadmeta.OnExhaustedMetadataKey] = beadmeta.DispositionHardFail
				}
				// Emit a spec bead for the nested retry so it can spawn
				// its own attempts without oversized metadata.
				if step := newSpecRecipeStep(childID, child); step != nil {
					recipe.Steps = append(recipe.Steps, *step)
				}
			}
			if child.Ralph != nil {
				childMeta[beadmeta.KindMetadataKey] = beadmeta.KindRalph
				childMeta[beadmeta.MaxAttemptsMetadataKey] = strconv.Itoa(child.Ralph.MaxAttempts)
				childMeta[beadmeta.ControlEpochMetadataKey] = "1"
				if child.Ralph.Check != nil {
					childMeta[beadmeta.CheckModeMetadataKey] = child.Ralph.Check.Mode
					childMeta[beadmeta.CheckPathMetadataKey] = child.Ralph.Check.Path
					childMeta[beadmeta.CheckTimeoutMetadataKey] = child.Ralph.Check.Timeout
					if child.Timeout != "" {
						childMeta[beadmeta.StepTimeoutMetadataKey] = child.Timeout
					}
				}
				if step := newSpecRecipeStep(childID, child); step != nil {
					recipe.Steps = append(recipe.Steps, *step)
				}
				// Seed the nested ralph's first iteration. At compile time
				// expandNestedRalph seeds iteration.1; the re-spawn path must do
				// the same so the inner ralph control finds a valid iteration on
				// every outer iteration, not just the first. Without this seed,
				// processRalphControl's findLatestAttempt returns empty and fatals
				// ("no iteration found"), crash-looping all dispatch for the rig.
				// See gastownhall/gascity#2798.
				seedSteps, seedDeps := buildNestedControlSeed(child, childID)
				nestedSeedSteps = append(nestedSeedSteps, seedSteps...)
				nestedSeedDeps = append(nestedSeedDeps, seedDeps...)
			}
			// Drain children are themselves control beads: re-apply the
			// compiler's drain contract (gc.kind=drain + gc.drain_* keys) so
			// re-spawned iterations keep the shape minted by flattenSteps.
			// Validation forbids combining drain with retry/ralph, so this
			// never overwrites the nested-control kinds above.
			formula.ApplyDrainControlMetadata(childMeta, child.Drain)
			// A plain child (none of Retry/Ralph/Drain) reaches here with no
			// gc.kind at all, unlike the root above which always gets one.
			// Default it to task, mirroring rootMeta's unconditional stamp, so
			// its control-plane identity remains explicit and it stays out of
			// the ADR-0009 work-record close gate. See gastownhall/gascity#5246.
			if childMeta[beadmeta.KindMetadataKey] == "" {
				childMeta[beadmeta.KindMetadataKey] = beadmeta.KindTask
			}
			childStep := formula.RecipeStep{
				ID:          childID,
				Title:       child.Title,
				Description: child.Description,
				Type:        child.Type,
				Labels:      append([]string{}, child.Labels...),
				Assignee:    child.Assignee,
				Metadata:    childMeta,
			}
			if childStep.Type == "" {
				childStep.Type = "task"
			}
			recipe.Steps = append(recipe.Steps, childStep)
			if fanoutStep, fanoutDep, ok := buildAttemptRecipeFanoutControl(childStep, child.OnComplete); ok {
				fanoutSteps = append(fanoutSteps, fanoutStep)
				fanoutDeps = append(fanoutDeps, fanoutDep)
				fanoutControls = append(fanoutControls, fanoutStep)
				fanoutControlByStep[childStep.ID] = fanoutStep.ID
			}
			// No parent-child dep to the iteration scope — it creates a
			// deadlock (scope waits for children, children wait for scope).
			// Children are associated with the iteration via gc.scope_ref
			// metadata, and their execution order comes from blocks deps.

			// Wire inter-child deps.
			for _, need := range child.Needs {
				needID := attemptPrefix + "." + need
				recipe.Deps = append(recipe.Deps, formula.RecipeDep{
					StepID:      childID,
					DependsOnID: needID,
					Type:        "blocks",
				})
			}
		}
	}

	// Fanout convergence gates downstream work in the re-spawned attempt
	// recipe exactly as it does at compile time: point every dep on an
	// on_complete child at its <child>-fanout control before the scope-check
	// pass, so a sibling that needs the child waits for the fanout children
	// instead of racing them. The fanout controls themselves are appended
	// after this rewrite and the scope-check pass, so their own
	// fanout→source edge is never rewritten into a self-block.
	formula.RewriteRecipeDepsToControls(recipe.Deps, recipe.Steps, fanoutControls, fanoutControlByStep)
	applyAttemptRecipeScopeChecks(recipe, fanoutControlByStep)
	recipe.Steps = append(recipe.Steps, fanoutSteps...)
	recipe.Deps = append(recipe.Deps, fanoutDeps...)
	// Nested-control seed steps are appended after the outer scope-check pass so
	// their own scope-checks (already applied by the recursive buildAttemptRecipe
	// call) are not double-processed against the outer iteration scope.
	recipe.Steps = append(recipe.Steps, nestedSeedSteps...)
	recipe.Deps = append(recipe.Deps, nestedSeedDeps...)

	return recipe
}

// buildNestedControlSeed builds the first-iteration sub-DAG for a nested ralph
// control re-created during an outer ralph re-spawn. It mirrors the compile-time
// seeding performed by expandNestedRalph so the inner control starts in a valid
// state on every outer iteration. childID is the fully namespaced ID of the inner
// control bead (for example "mol.outer.iteration.2.inner"). The returned steps and
// deps must be merged after the caller's scope-check pass, since the seed already
// carries its own scope-checks. See gastownhall/gascity#2798.
func buildNestedControlSeed(child *formula.Step, childID string) ([]formula.RecipeStep, []formula.RecipeDep) {
	synthetic := beads.Bead{
		ID: childID,
		Metadata: map[string]string{
			beadmeta.StepIDMetadataKey:  child.ID,
			beadmeta.StepRefMetadataKey: childID,
		},
	}
	seed := buildAttemptRecipe(child, synthetic, 1)
	// buildAttemptRecipe marks the seed's root step with IsRoot=true, but once
	// these steps are merged into the outer attempt recipe they are no longer
	// roots — the outer recipe already owns its root at Steps[0]. molecule.Attach
	// applies the attach-root overrides (Type="molecule", Ref, ParentID) to ANY
	// IsRoot step and maps it as an attach root, so a leftover IsRoot on the
	// nested seed would corrupt the iteration bead's type/ref/parent and break
	// dependency wiring. Clear it on every returned seed step. RootStep() below
	// returns Steps[0] regardless of the flag, so the blocks dep wiring is
	// unaffected. See gastownhall/gascity#2798.
	for i := range seed.Steps {
		seed.Steps[i].IsRoot = false
	}
	deps := append([]formula.RecipeDep{}, seed.Deps...)
	if root := seed.RootStep(); root != nil {
		// The inner control blocks on its first iteration, exactly as the
		// compile-time control.Needs wiring does.
		deps = append(deps, formula.RecipeDep{
			StepID:      childID,
			DependsOnID: root.ID,
			Type:        "blocks",
		})
	}
	return seed.Steps, deps
}

func buildAttemptRecipeFanoutControl(source formula.RecipeStep, onComplete *formula.OnCompleteSpec) (formula.RecipeStep, formula.RecipeDep, bool) {
	if onComplete == nil {
		return formula.RecipeStep{}, formula.RecipeDep{}, false
	}
	sourceRef := source.Metadata[beadmeta.StepRefMetadataKey]
	if sourceRef == "" {
		sourceRef = source.ID
	}
	meta := map[string]string{
		beadmeta.KindMetadataKey:       beadmeta.KindFanout,
		beadmeta.ControlForMetadataKey: sourceRef,
		beadmeta.ForEachMetadataKey:    onComplete.ForEach,
		beadmeta.BondMetadataKey:       onComplete.Bond,
		beadmeta.FanoutModeMetadataKey: beadmeta.FanoutModeParallel,
	}
	if onComplete.Sequential {
		meta[beadmeta.FanoutModeMetadataKey] = beadmeta.FanoutModeSequential
	}
	if len(onComplete.Vars) > 0 {
		if data, err := json.Marshal(onComplete.Vars); err == nil {
			meta[beadmeta.BondVarsMetadataKey] = string(data)
		}
	}
	for _, key := range []string{beadmeta.ScopeRefMetadataKey, beadmeta.OnFailMetadataKey, beadmeta.StepIDMetadataKey, beadmeta.RalphStepIDMetadataKey, beadmeta.AttemptMetadataKey} {
		if value := source.Metadata[key]; value != "" {
			meta[key] = value
		}
	}
	// Control infrastructure is never a scope member: stamp the control role
	// explicitly (mirroring minted scope-checks) instead of inheriting the
	// host step's role (see the identical stamp in formula's applyGraphControls).
	if meta[beadmeta.ScopeRefMetadataKey] != "" {
		meta[beadmeta.ScopeRoleMetadataKey] = beadmeta.ScopeRoleControl
	}
	control := formula.RecipeStep{
		ID:       source.ID + "-fanout",
		Title:    "Expand fanout for " + source.Title,
		Type:     "task",
		Metadata: meta,
	}
	dep := formula.RecipeDep{
		StepID:      control.ID,
		DependsOnID: source.ID,
		Type:        "blocks",
	}
	return control, dep, true
}

// applyAttemptRecipeScopeChecks re-mints paired scope-check controls for the
// scoped steps of a re-spawned attempt recipe, mirroring the compile-time
// shape injected by formula.ApplyGraphControls: each scope-check blocks on
// its subject step, and deps that waited on the subject are rewritten to
// wait on the scope-check instead — except the one edge that would leave a
// node blocked by the control that closes it (formula.RewriteRecipeDepsToControls).
//
// fanoutControlByStep maps an on_complete subject step ID to its minted
// <subject>-fanout control. When present, the scope-check also blocks on that
// fanout control so scope finalization waits for the spawned children, exactly
// as the compile path's scopeCheckNeeds does.
func applyAttemptRecipeScopeChecks(recipe *formula.Recipe, fanoutControlByStep map[string]string) {
	if recipe == nil || len(recipe.Steps) == 0 {
		return
	}

	existingStepIDs := make(map[string]struct{}, len(recipe.Steps))
	replacements := make(map[string]string)
	controls := make([]formula.RecipeStep, 0)
	controlDeps := make([]formula.RecipeDep, 0)
	for _, step := range recipe.Steps {
		existingStepIDs[step.ID] = struct{}{}
	}

	for _, step := range recipe.Steps {
		if !attemptRecipeStepNeedsScopeCheck(step) {
			continue
		}
		controlID := step.ID + "-scope-check"
		if _, exists := existingStepIDs[controlID]; exists {
			continue
		}

		replacements[step.ID] = controlID
		meta := map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindScopeCheck,
			beadmeta.ScopeRefMetadataKey:   step.Metadata[beadmeta.ScopeRefMetadataKey],
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleControl,
			beadmeta.ControlForMetadataKey: step.ID,
		}
		for _, key := range []string{beadmeta.StepIDMetadataKey, beadmeta.RalphStepIDMetadataKey, beadmeta.AttemptMetadataKey, beadmeta.OnFailMetadataKey} {
			if value := step.Metadata[key]; value != "" {
				meta[key] = value
			}
		}
		controls = append(controls, formula.RecipeStep{
			ID:       controlID,
			Title:    "Finalize scope for " + step.Title,
			Type:     "task",
			Metadata: meta,
		})
		controlDeps = append(controlDeps, formula.RecipeDep{
			StepID:      controlID,
			DependsOnID: step.ID,
			Type:        "blocks",
		})
		if fanoutID := fanoutControlByStep[step.ID]; fanoutID != "" {
			controlDeps = append(controlDeps, formula.RecipeDep{
				StepID:      controlID,
				DependsOnID: fanoutID,
				Type:        "blocks",
			})
		}
	}

	if len(controls) == 0 {
		return
	}

	formula.RewriteRecipeDepsToControls(recipe.Deps, recipe.Steps, controls, replacements)
	recipe.Steps = append(recipe.Steps, controls...)
	recipe.Deps = append(recipe.Deps, controlDeps...)
}

func attemptRecipeStepNeedsScopeCheck(step formula.RecipeStep) bool {
	if step.Metadata[beadmeta.ScopeRefMetadataKey] == "" {
		return false
	}
	if step.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return false
	}
	return !beadmeta.IsScopeCheckExemptKind(step.Metadata[beadmeta.KindMetadataKey])
}

// loadAttemptRouteConfigE loads the city.toml used for attempt-time routing.
// An empty cityPath yields (nil, nil) — routing legitimately runs metadata-only
// when no city config is present. A genuine parse failure is returned rather
// than swallowed so callers (via ProcessOptions.routeConfig) can surface it.
func loadAttemptRouteConfigE(cityPath string) (*config.City, error) {
	if strings.TrimSpace(cityPath) == "" {
		return nil, nil
	}
	cfg, _, err := config.LoadWithIncludes(fsys.OSFS{}, filepath.Join(cityPath, "city.toml"))
	if err != nil {
		return nil, fmt.Errorf("loading attempt-route config from %s: %w", cityPath, err)
	}
	return cfg, nil
}

func applyAttemptStepRoute(step *formula.RecipeStep, target string, cfg *config.City, sessions beads.SessionStore) {
	if step.Metadata == nil {
		step.Metadata = make(map[string]string)
	}
	if binding, ok := resolveAttemptRouteBinding(target, cfg, sessions); ok {
		if binding.directSessionID != "" {
			delete(step.Metadata, beadmeta.RoutedToMetadataKey)
			delete(step.Metadata, beadmeta.ExecutionRoutedToMetadataKey)
			step.Labels = removeAttemptPoolLabels(step.Labels)
			step.Assignee = binding.directSessionID
			return
		}
		if binding.qualifiedName != "" {
			step.Metadata[beadmeta.RoutedToMetadataKey] = binding.qualifiedName
			step.Metadata[beadmeta.ExecutionRoutedToMetadataKey] = binding.qualifiedName
		} else {
			delete(step.Metadata, beadmeta.RoutedToMetadataKey)
			delete(step.Metadata, beadmeta.ExecutionRoutedToMetadataKey)
		}
		step.Labels = removeAttemptPoolLabels(step.Labels)
		if binding.metadataOnly {
			if binding.independentSteps {
				// A one-shot runtime exits after one bounded invocation. Clear the
				// pinned affinity pair the frozen step spec carried forward — it
				// names a session that already exited, and a stale group
				// re-vacuums this re-attempt onto an unrelated claiming session.
				for _, key := range beadmeta.SessionAffinityMetadataKeys {
					delete(step.Metadata, key)
				}
			}
			step.Assignee = ""
			return
		}
		// Config-agent work is routed by alias; a concrete session binds on claim.
		step.Assignee = ""
		return
	}

	// Target not found in config — route via metadata only and clear assignee
	// to avoid stale routing. Work discovery relies on gc.routed_to (tier 3).
	step.Metadata[beadmeta.RoutedToMetadataKey] = target
	step.Metadata[beadmeta.ExecutionRoutedToMetadataKey] = target
	step.Labels = removeAttemptPoolLabels(step.Labels)
	step.Assignee = ""
}

func applyAttemptControlStepRoute(step *formula.RecipeStep, executionTarget string, cfg *config.City, sessions beads.SessionStore) error {
	if step.Metadata == nil {
		step.Metadata = make(map[string]string)
	}
	resolvedExecutionTarget := strings.TrimSpace(executionTarget)
	rigContext := strings.TrimSpace(step.Metadata[beadmeta.ExecutionRigContextMetadataKey])
	scopeKnown := rigContext != ""
	if storeRigContext, scoped := storeref.ScopeRigContext(step.Metadata[beadmeta.RootStoreRefMetadataKey]); scoped {
		rigContext = storeRigContext
		scopeKnown = true
	}
	if binding, ok := resolveAttemptRouteBinding(executionTarget, cfg, sessions); ok {
		switch {
		case binding.qualifiedName != "":
			resolvedExecutionTarget = binding.qualifiedName
			step.Metadata[beadmeta.ExecutionRoutedToMetadataKey] = binding.qualifiedName
		case executionTarget != "":
			// Direct session delivery still executes via the named/session target,
			// but control beads themselves must remain on control-dispatcher.
			step.Metadata[beadmeta.ExecutionRoutedToMetadataKey] = executionTarget
		default:
			delete(step.Metadata, beadmeta.ExecutionRoutedToMetadataKey)
		}
	} else if executionTarget != "" {
		step.Metadata[beadmeta.ExecutionRoutedToMetadataKey] = executionTarget
	} else {
		delete(step.Metadata, beadmeta.ExecutionRoutedToMetadataKey)
	}
	step.Labels = removeAttemptPoolLabels(step.Labels)

	controlTarget, err := controlDispatcherTargetForExecutionTarget(resolvedExecutionTarget, rigContext, scopeKnown, cfg)
	if err != nil {
		delete(step.Metadata, beadmeta.RoutedToMetadataKey)
		step.Assignee = ""
		return err
	}
	step.Metadata[beadmeta.RoutedToMetadataKey] = controlTarget
	step.Assignee = ""
	return nil
}

func controlDispatcherTargetForExecutionTarget(executionTarget, rigContext string, scopeKnown bool, cfg *config.City) (string, error) {
	executionTarget = strings.TrimSpace(executionTarget)
	rigContext = strings.TrimSpace(rigContext)
	if !scopeKnown {
		if slash := strings.IndexByte(executionTarget, '/'); slash > 0 {
			rigContext = executionTarget[:slash]
		}
	}
	// Select the deterministic dispatcher in the same scope as the graph store.
	// This keeps attempt-time control re-routing in lockstep with graph.v2
	// decoration and with the dispatcher's store-scoped claim loop.
	if agentCfg, ok := config.ControlDispatcherForScope(cfg, rigContext); ok {
		return agentCfg.QualifiedName(), nil
	}
	if rigContext != "" {
		return "", fmt.Errorf("control-dispatcher agent for rig %q not found", rigContext)
	}
	return "", fmt.Errorf("city control-dispatcher agent %q not found", config.ControlDispatcherAgentName)
}

// isAttemptControlKind reports whether an Attach-path recipe step should be
// routed to the control dispatcher rather than a worker: exactly the kinds
// the dispatcher's ProcessControl switch executes (beadmeta.ControlKinds).
// Pinned to the authoritative set by TestIsAttemptControlKindMatchesControlKinds.
func isAttemptControlKind(kind string) bool {
	return beadmeta.IsControlKind(kind)
}

// latestAttemptCandidateIsControlInfrastructure reports whether a bead kind
// is control infrastructure (never selectable as the latest-attempt work
// bead): every control kind plus the workflow topology root. Scope beads are
// deliberately NOT included — for ralph controls, scope beads ARE the
// iterations, and the caller handles that case.
func latestAttemptCandidateIsControlInfrastructure(kind string) bool {
	return beadmeta.IsControlKind(kind) || kind == beadmeta.KindWorkflow
}

type attemptRouteBinding struct {
	qualifiedName    string
	metadataOnly     bool
	independentSteps bool
	directSessionID  string
}

func resolveAttemptRouteBinding(target string, cfg *config.City, sessions beads.SessionStore) (attemptRouteBinding, bool) {
	if strings.TrimSpace(target) == "" {
		return attemptRouteBinding{}, false
	}
	if cfg != nil {
		if named := config.FindNamedSession(cfg, target); named != nil {
			if spec, ok := session.FindNamedSessionSpec(cfg, cfg.EffectiveCityName(), named.QualifiedName()); ok {
				if sessions != (beads.SessionStore{}) {
					if candidates, err := session.NamedSessionResolutionCandidates(sessions, spec); err == nil {
						if bead, found := session.FindCanonicalNamedSessionBead(candidates, spec); found {
							return attemptRouteBinding{directSessionID: bead.ID}, true
						}
					}
				}
			}
			return attemptRouteBinding{
				qualifiedName: named.QualifiedName(),
				metadataOnly:  true,
			}, true
		}

		if agentCfg := config.FindAgent(cfg, target); agentCfg != nil {
			binding := attemptRouteBinding{qualifiedName: agentCfg.QualifiedName()}
			if isAttemptMultiSessionTarget(agentCfg.QualifiedName(), cfg) {
				binding.metadataOnly = true
				// A one-shot runtime exits after a single bounded invocation, so
				// no session survives between attempts to carry continuation.
				// The compile-time analog is graphroute.ApplyGraphRouteBinding's
				// pool branch, which clears the same pinned pair — but keys it on
				// whether the authored recipe declared a continuation group. The
				// retry path has no authored binding to read, so it keys on the
				// target agent's lifecycle instead.
				binding.independentSteps = agentCfg.Lifecycle == config.AgentLifecycleOneShot
				return binding, true
			}
			return binding, true
		}
	}
	if sessions != (beads.SessionStore{}) {
		if id, err := session.ResolveSessionID(sessions, target); err == nil {
			return attemptRouteBinding{directSessionID: id}, true
		}
	}

	return attemptRouteBinding{}, false
}

func routedAttemptTarget(bead beads.Bead) string {
	if bead.Metadata == nil {
		return ""
	}
	if target := strings.TrimSpace(bead.Metadata[beadmeta.ExecutionRoutedToMetadataKey]); target != "" {
		return target
	}
	return strings.TrimSpace(bead.Metadata[beadmeta.RoutedToMetadataKey])
}

func isAttemptMultiSessionTarget(target string, cfg *config.City) bool {
	if cfg == nil || strings.TrimSpace(target) == "" {
		return false
	}
	agentCfg := config.FindAgent(cfg, target)
	return agentCfg != nil && agentCfg.SupportsInstanceExpansion()
}

func beadUsesMetadataPoolRouteWithConfig(bead beads.Bead, cfg *config.City) bool {
	if isAttemptMultiSessionTarget(routedAttemptTarget(bead), cfg) {
		return true
	}
	// Legacy fallback: check pool labels on the bead. This function is always
	// called on the previous attempt's bead (which retains its original labels),
	// not on the newly cloned bead (which has pool labels stripped).
	for _, label := range bead.Labels {
		if strings.HasPrefix(label, "pool:") {
			return true
		}
	}
	return false
}

func removeAttemptPoolLabels(labels []string) []string {
	if len(labels) == 0 {
		return labels
	}
	out := make([]string, 0, len(labels))
	for _, label := range labels {
		if strings.HasPrefix(label, "pool:") {
			continue
		}
		out = append(out, label)
	}
	return out
}

// findSpecBead locates the spec bead for a control (retry/ralph) bead.
// The spec bead has gc.kind=spec and gc.spec_for matching the control's
// step ID, under the same workflow root.
func findSpecBead(store beads.GraphStore, control beads.Bead) (beads.Bead, error) {
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		return beads.Bead{}, fmt.Errorf("missing gc.root_bead_id")
	}
	stepID := control.Metadata[beadmeta.StepIDMetadataKey]
	if stepID == "" {
		stepID = control.Metadata[beadmeta.StepRefMetadataKey]
	}
	if stepID == "" {
		return beads.Bead{}, fmt.Errorf("missing gc.step_id")
	}
	stepRef := control.Metadata[beadmeta.StepRefMetadataKey]

	all, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return beads.Bead{}, err
	}
	for _, b := range all {
		if b.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindSpec {
			continue
		}
		if stepRef != "" && b.Metadata[beadmeta.SpecForRefMetadataKey] == stepRef {
			return b, nil
		}
	}
	for _, b := range all {
		if b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindSpec && b.Metadata[beadmeta.SpecForMetadataKey] == stepID {
			return b, nil
		}
	}
	return beads.Bead{}, fmt.Errorf("no spec bead found for step %q under root %s", stepID, rootID)
}

// newSpecRecipeStep builds a spec recipe step for a nested retry/ralph child.
// Returns nil if marshaling fails.
func newSpecRecipeStep(childID string, child *formula.Step) *formula.RecipeStep {
	specJSON, err := json.Marshal(child)
	if err != nil {
		return nil
	}
	return &formula.RecipeStep{
		ID:          childID + ".spec",
		Title:       "Step spec for " + child.Title,
		Type:        "spec",
		Description: string(specJSON),
		Metadata: map[string]string{
			beadmeta.KindMetadataKey:       beadmeta.KindSpec,
			beadmeta.SpecForMetadataKey:    child.ID,
			beadmeta.SpecForRefMetadataKey: childID,
		},
	}
}

func closeAttachedSpecBeads(store beads.GraphStore, recipe *formula.Recipe, result *molecule.AttachResult) error {
	if recipe == nil || len(recipe.Steps) == 0 || result == nil {
		return nil
	}
	var fallbackRefs []string
	for _, step := range recipe.Steps {
		if step.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindSpec {
			continue
		}
		beadID := result.IDMapping[step.ID]
		if beadID != "" {
			if err := setOutcomeAndClose(store, beadID, beadmeta.OutcomePass); err != nil {
				return fmt.Errorf("closing spec bead %s: %w", beadID, err)
			}
			continue
		}
		if ref := recipeStepRef(step); ref != "" {
			fallbackRefs = append(fallbackRefs, ref)
		}
	}
	if len(fallbackRefs) > 0 && result.WorkflowRootID != "" {
		if err := closeSpecBeadsByRefs(store, result.WorkflowRootID, fallbackRefs); err != nil {
			return err
		}
	}
	return nil
}

func closeGeneratedSpecBeadsForAttempt(store beads.GraphStore, control, attempt beads.Bead) error {
	attemptRef := strings.TrimSpace(attempt.Metadata[beadmeta.StepRefMetadataKey])
	if attemptRef == "" {
		attemptRef = strings.TrimSpace(attempt.Ref)
	}
	if attemptRef == "" {
		return nil
	}
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = control.ID
	}
	all, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return err
	}
	for _, bead := range all {
		if bead.Status == "closed" || bead.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindSpec {
			continue
		}
		ref := strings.TrimSpace(bead.Metadata[beadmeta.StepRefMetadataKey])
		if ref == "" {
			ref = strings.TrimSpace(bead.Ref)
		}
		if !strings.HasPrefix(ref, attemptRef+".") {
			continue
		}
		if err := setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass); err != nil {
			return fmt.Errorf("closing spec bead %s: %w", bead.ID, err)
		}
	}
	return nil
}

func closeSpecBeadsByRefs(store beads.GraphStore, rootID string, refs []string) error {
	wanted := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		if ref = strings.TrimSpace(ref); ref != "" {
			wanted[ref] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	all, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return err
	}
	for _, bead := range all {
		if bead.Status == "closed" || bead.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindSpec {
			continue
		}
		ref := strings.TrimSpace(bead.Metadata[beadmeta.StepRefMetadataKey])
		if ref == "" {
			ref = strings.TrimSpace(bead.Ref)
		}
		if _, ok := wanted[ref]; !ok {
			continue
		}
		if err := setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass); err != nil {
			return fmt.Errorf("closing spec bead %s: %w", bead.ID, err)
		}
	}
	return nil
}

func recipeStepRef(step formula.RecipeStep) string {
	if ref := strings.TrimSpace(step.Metadata[beadmeta.StepRefMetadataKey]); ref != "" {
		return ref
	}
	return strings.TrimSpace(step.ID)
}

func isFailedPartialMolecule(bead beads.Bead) bool {
	return strings.TrimSpace(bead.Metadata[beadmeta.MoleculeFailedMetadataKey]) == "true"
}

// findLatestAttempt finds the most recent attempt/iteration child of a control
// bead from live reads; see findLatestAttemptInView.
func findLatestAttempt(store beads.GraphStore, control beads.Bead) (beads.Bead, error) {
	return findLatestAttemptInView(store, control, ProcessOptions{})
}

// findLatestAttemptInView finds the most recent attempt/iteration child of a
// control bead, reading the workflow root's members from the invocation's root
// view (rootViewMembers) when opts carries one. Both candidate sources feed
// latestAttemptFromCandidates, which matches the durable gc.control_for lineage
// stamp (with a legacy ref-string fallback for pre-S38 molecules) and returns
// the max gc.attempt.
//
// The root's members answer alone only for a root known to be open (the gate
// root ProcessControl read). Otherwise their answer is unioned with the targets
// of the control's dependency edges: once the root closes, molecule.Attach
// roots each new attempt at the control, so only the control's blocks edge
// reaches it. A dependency walk error is therefore returned, never answered
// with the root's candidate: that candidate can be an attempt the walk would
// have superseded, and acting on it retries the control on every pass without
// ever evaluating the newer attempt.
func findLatestAttemptInView(store beads.GraphStore, control beads.Bead, opts ProcessOptions) (beads.Bead, error) {
	rootID := control.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		rootID = control.ID
	}

	all, err := rootViewMembers(store, rootID, opts)
	rootLatest := beads.Bead{}
	if err == nil {
		rootLatest = latestAttemptFromCandidates(control, all)
		rootKnownOpen := opts.gateRoot != nil && opts.gateRoot.ID == rootID && opts.gateRoot.Status != "closed"
		if rootKnownOpen && rootLatest.ID != "" {
			return rootLatest, nil
		}
	}

	latest, depErr := latestAttemptFromDependencies(store, control, all)
	if depErr != nil {
		if err != nil {
			return beads.Bead{}, fmt.Errorf("%w; dependency fallback: %w", err, depErr)
		}
		return beads.Bead{}, depErr
	}
	if combined := latestAttemptFromCandidates(control, []beads.Bead{rootLatest, latest}); combined.ID != "" {
		return combined, nil
	}
	if err != nil {
		return beads.Bead{}, err
	}
	return beads.Bead{}, nil
}

// latestAttemptFromDependencies selects the latest attempt among the targets of
// the control's dependency edges, reusing the beads in known (the root's
// members) instead of reading them again. A target that is an "external:"
// reference or no longer exists is skipped: it cannot be an attempt, and
// failing the walk on it would turn one dangling edge into an error on every
// pass. Any other read error is returned.
func latestAttemptFromDependencies(store beads.GraphStore, control beads.Bead, known []beads.Bead) (beads.Bead, error) {
	deps, err := store.DepList(control.ID, "down")
	if err != nil {
		return beads.Bead{}, fmt.Errorf("listing dependencies: %w", err)
	}
	knownByID := make(map[string]beads.Bead, len(known))
	for _, b := range known {
		knownByID[b.ID] = b
	}
	candidates := make([]beads.Bead, 0, len(deps))
	for _, dep := range deps {
		if isExternalDependencyRef(dep.DependsOnID) {
			continue
		}
		if candidate, ok := knownByID[dep.DependsOnID]; ok {
			candidates = append(candidates, candidate)
			continue
		}
		candidate, err := store.Get(dep.DependsOnID)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			return beads.Bead{}, fmt.Errorf("reading dependency %s: %w", dep.DependsOnID, err)
		}
		candidates = append(candidates, candidate)
	}
	return latestAttemptFromCandidates(control, candidates), nil
}

// isExternalDependencyRef reports whether a dependency target is an
// "external:" reference, which has no bead on its far end.
func isExternalDependencyRef(id string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(id)), "external:")
}

// latestAttemptFromCandidates selects the control's latest attempt/iteration
// root among candidates.
//
// Primary path (S38): match the durable gc.control_for lineage stamp against
// the control's identity set — one string equality plus an integer max, no ref
// parsing. Every attempt/iteration root minted since S38 carries this stamp
// (buildAttemptRecipe and the compile-time first-attempt seeds). When no
// candidate carries a matching stamp (in-flight molecules minted before S38),
// it falls back to the deprecated ref-string cascade.
func latestAttemptFromCandidates(control beads.Bead, candidates []beads.Bead) beads.Bead {
	precise, bare := controlIdentitySets(control)

	var preciseLatest, bareLatest beads.Bead
	preciseAttempt, bareAttempt := 0, 0
	for _, b := range candidates {
		if isFailedPartialMolecule(b) {
			continue
		}
		// Skip beads that are control infrastructure, not actual work. This runs
		// before the precision ranking below so a scope-check carrying the same
		// namespaced ref cannot pose as the precise match and starve a real
		// attempt root of its fallback.
		if latestAttemptCandidateIsControlInfrastructure(b.Metadata[beadmeta.KindMetadataKey]) {
			continue
		}
		cf := strings.TrimSpace(b.Metadata[beadmeta.ControlForMetadataKey])
		if cf == "" {
			continue
		}
		attemptNum := beadmeta.RetryAttemptNumber(b.Metadata)
		switch {
		case precise[cf]:
			if attemptNum > preciseAttempt {
				preciseAttempt = attemptNum
				preciseLatest = b
			}
		case bare[cf]:
			if attemptNum > bareAttempt {
				bareAttempt = attemptNum
				bareLatest = b
			}
		}
	}
	if preciseLatest.ID != "" {
		return preciseLatest
	}
	if bareLatest.ID != "" {
		return bareLatest
	}
	return latestAttemptFromCandidatesLegacyRefSurgery(control, candidates)
}

// controlIdentitySet returns the non-empty members of the control's identity:
// its store bead ID plus its namespaced step ref and bare step id. A
// gc.control_for stamp equal to any member points at this control (bead-ID
// stamps come from runtime top-level mints; step-ref/step-id stamps come from
// compile-time and nested seeds — see S38).
// controlIdentitySets splits the values an attempt root may carry in
// gc.control_for by how precisely each one names THIS control.
//
// The store bead ID and the namespaced gc.step_ref belong to exactly one
// control. The bare gc.step_id does not: every outer ralph iteration mints an
// inner control with the same step id, so a bare stamp names all of them at
// once. Attempt roots minted before the namespaced stamp existed carry only the
// bare form, which is why it is still matched — but it has to rank below a
// precise match, because a molecule that spans a deploy holds both shapes and
// the older siblings are the ones with the bare stamp.
//
// max(gc.attempt) used to paper over the ambiguity: body children were stamped
// with their outer iteration index, so a later iteration always outscored an
// earlier one. Splitting the iteration and attempt counters removes that
// accident — a current iteration's first attempt is now 1, which loses to a
// stale sibling's 3 — so the precedence has to be stated rather than inferred
// from a number that no longer means what it did (S38, ga-v7pu5).
func controlIdentitySets(control beads.Bead) (precise, bare map[string]bool) {
	precise = make(map[string]bool, 2)
	for _, v := range []string{
		control.ID,
		control.Metadata[beadmeta.StepRefMetadataKey],
	} {
		if v = strings.TrimSpace(v); v != "" {
			precise[v] = true
		}
	}
	bare = make(map[string]bool, 1)
	if v := strings.TrimSpace(control.Metadata[beadmeta.StepIDMetadataKey]); v != "" && !precise[v] {
		bare[v] = true
	}
	return precise, bare
}

// legacyAttemptLineageHits counts attempt-lineage recoveries served by the
// deprecated pre-S38 ref-string cascade rather than the gc.control_for stamp.
// It is an in-process test hook, not a production operator surface: the
// deletion gate for the legacy cascade (S38 Phase 4) is enforced by the
// shadow-parity tests proving the primary stamp path subsumes the cascade,
// with this counter asserted to stay at zero over post-S38 candidate shapes.
// Package-level counter (not an event type) per the S38 trace-observability
// note; wire it to a trace/metric before relying on it in production.
var legacyAttemptLineageHits int64

// legacyAttemptLineageHitCount reports the number of attempt-lineage recoveries
// served by the deprecated ref-string cascade. In-process test hook.
func legacyAttemptLineageHitCount() int64 {
	return atomic.LoadInt64(&legacyAttemptLineageHits)
}

// latestAttemptFromCandidatesLegacyRefSurgery recovers attempt lineage by
// parsing dotted step refs through a four-stage cascade.
//
// Deprecated: remove after the release following S38 — serves only molecules
// minted before the gc.control_for stamp existed. New attempts resolve on the
// primary equality path in latestAttemptFromCandidates.
func latestAttemptFromCandidatesLegacyRefSurgery(control beads.Bead, candidates []beads.Bead) beads.Bead {
	controlRef := control.Metadata[beadmeta.StepRefMetadataKey]
	if controlRef == "" {
		controlRef = control.ID
	}

	var latest beads.Bead
	latestAttempt := 0
	controlKind := control.Metadata[beadmeta.KindMetadataKey]
	for _, b := range candidates {
		if isFailedPartialMolecule(b) {
			continue
		}
		// Skip beads that are control infrastructure, not actual work.
		// For ralph controls, scope beads ARE the iterations — don't skip them.
		kind := b.Metadata[beadmeta.KindMetadataKey]
		if latestAttemptCandidateIsControlInfrastructure(kind) {
			continue
		}
		if kind == beadmeta.KindScope && controlKind != "ralph" {
			continue
		}

		ref := b.Metadata[beadmeta.StepRefMetadataKey]
		if ref == "" {
			continue
		}

		// Match: attempt ref starts with the control's ref + ".attempt." or ".iteration."
		isAttempt := strings.HasPrefix(ref, controlRef+".attempt.") ||
			strings.HasPrefix(ref, controlRef+".iteration.")
		// Also match by step_id (ralph parent ID).
		stepID := control.Metadata[beadmeta.StepIDMetadataKey]
		if !isAttempt && stepID != "" {
			isAttempt = strings.HasPrefix(ref, stepID+".attempt.") ||
				strings.HasPrefix(ref, stepID+".iteration.")
		}
		// Also match short refs from nested retries inside ralphs where the
		// step_ref is the bare child ID + ".attempt.N" (not fully namespaced).
		// Try progressively shorter suffixes of the control's step_ref.
		if !isAttempt {
			// First: extract after ".iteration.N." for compose.expand children
			// whose short refs include multi-segment IDs (e.g., "review-pipeline.review-codex").
			for _, marker := range []string{".iteration.", ".attempt."} {
				if idx := strings.LastIndex(controlRef, marker); idx >= 0 {
					rest := controlRef[idx+len(marker):]
					if dotIdx := strings.IndexByte(rest, '.'); dotIdx >= 0 {
						childRef := rest[dotIdx+1:]
						if childRef != "" {
							isAttempt = strings.HasPrefix(ref, childRef+".attempt.") ||
								strings.HasPrefix(ref, childRef+".iteration.")
						}
					}
				}
				if isAttempt {
					break
				}
			}
		}
		// Fallback: last dot segment (handles single-segment child IDs).
		if !isAttempt {
			if lastDot := strings.LastIndex(controlRef, "."); lastDot >= 0 {
				shortRef := controlRef[lastDot+1:]
				isAttempt = strings.HasPrefix(ref, shortRef+".attempt.") ||
					strings.HasPrefix(ref, shortRef+".iteration.")
			}
		}
		if !isAttempt {
			continue
		}

		attemptNum := beadmeta.RetryAttemptNumber(b.Metadata)
		if attemptNum > latestAttempt {
			latestAttempt = attemptNum
			latest = b
		}
	}
	if latest.ID != "" {
		atomic.AddInt64(&legacyAttemptLineageHits, 1)
	}
	return latest
}

// appendAttemptLog records a retry/ralph decision to the control bead's
// gc.attempt_log metadata.
func appendAttemptLog(store beads.GraphStore, controlID string, attempt int, outcome, reason string) error {
	control, err := store.Get(controlID)
	if err != nil {
		return err
	}
	logJSON, err := appendAttemptLogValue(control.Metadata[beadmeta.AttemptLogMetadataKey], attempt, outcome, reason, nil)
	if err != nil {
		return err
	}
	return store.SetMetadata(controlID, beadmeta.AttemptLogMetadataKey, logJSON)
}

func appendAttemptLogValue(existing string, attempt int, outcome, reason string, tracef func(string, ...any)) (string, error) {
	var log []map[string]string
	if existing != "" {
		if err := json.Unmarshal([]byte(existing), &log); err != nil {
			// A corrupt audit history cannot be recovered, so we start fresh —
			// but surface the reset instead of silently discarding the log.
			if tracef != nil {
				tracef("attempt-log corrupt, resetting history existing=%q err=%v", existing, err)
			}
			log = nil
		}
	}

	entry := map[string]string{
		"attempt": strconv.Itoa(attempt),
		"outcome": outcome,
	}
	if reason != "" {
		entry["reason"] = reason
	}

	var action string
	switch outcome {
	case "pass":
		action = "close"
	case "hard":
		action = "hard-fail"
	case "transient":
		action = "retry"
	default:
		action = outcome
	}
	entry["action"] = action

	if len(log) > 0 {
		last := log[len(log)-1]
		if last["attempt"] == entry["attempt"] && last["outcome"] == entry["outcome"] && last["action"] == entry["action"] {
			log[len(log)-1] = entry
		} else {
			log = append(log, entry)
		}
	} else {
		log = append(log, entry)
	}
	logJSON, err := json.Marshal(log)
	if err != nil {
		return "", err
	}

	return string(logJSON), nil
}

func copyNonGCMetadata(dst, src map[string]string) {
	for key, value := range src {
		if key == "" || strings.HasPrefix(key, beadmeta.Namespace) {
			continue
		}
		dst[key] = value
	}
}

func updateMetadataAndClose(store beads.GraphStore, beadID string, metadata map[string]string) error {
	_, err := closeWithMetadata(store, beadID, metadata)
	return err
}

// closeWithMetadata closes beadID with metadata in one update and returns the
// closed row. The update reports the row it wrote where the store can
// (beads.UpdateAndReadBack), so confirming the close costs no extra read. A
// store that took the metadata but not the status gets an explicit Close.
func closeWithMetadata(store beads.GraphStore, beadID string, metadata map[string]string) (beads.UpdatedRow, error) {
	status := "closed"
	row, err := beads.UpdateAndReadBack(store, beadID, beads.UpdateOpts{
		Status:   &status,
		Metadata: metadata,
	})
	if err != nil {
		return beads.UpdatedRow{}, err
	}
	if row.Status == "closed" {
		return row, nil
	}
	if err := store.Close(beadID); err != nil {
		return beads.UpdatedRow{}, err
	}
	row.Status = "closed"
	return row, nil
}

// withWrittenRow is bead as it stands after a write that reported row.
func withWrittenRow(bead beads.Bead, row beads.UpdatedRow) beads.Bead {
	bead.Status = row.Status
	bead.Metadata = row.Metadata
	return bead
}

// Note: setOutcomeAndClose, propagateRetrySubjectMetadata,
// classifyRetryAttempt, retryPreservedAssigneeWithConfig, and runRalphCheck are
// defined in runtime.go, retry.go, and ralph.go respectively.
