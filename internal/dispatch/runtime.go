package dispatch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
)

// ControlResult reports whether a control bead was processed and what it did.
type ControlResult struct {
	Processed bool
	Action    string
	Created   int
	Skipped   int
}

// SourceWorkflowStore identifies a store that may contain workflow roots for
// source-workflow singleton checks. Store is raw: the scan federates every
// scope store, which T7's typed plan legs replace.
type SourceWorkflowStore struct {
	Store    beads.Store
	StoreRef string
}

// ProcessOptions provides control-dispatcher execution context.
type ProcessOptions struct {
	// Context optionally cancels bounded retry waits inside ProcessControl.
	Context            context.Context
	CityPath           string
	StorePath          string
	FormulaSearchPaths []string
	PrepareFragment    func(*formula.FragmentRecipe, beads.Bead) error
	PrepareRecipe      func(*formula.Recipe, beads.Bead) error
	RecycleSession     func(beads.Bead) error
	// RequiredArtifactStat checks required-artifact files. When nil, the
	// dispatcher uses os.Stat.
	RequiredArtifactStat func(path string) (os.FileInfo, error)
	// ResolveStoreRef opens the bead store identified by a gc.source_store_ref
	// value (e.g. "city:foo", "rig:alpha"). Used by processWorkflowFinalize to
	// propagate successful workflow completion across store boundaries: when
	// a graph workflow finalizes with outcome=pass, every parent source bead
	// linked via gc.source_bead_id+gc.source_store_ref is also closed in its
	// native store. May be nil - in which case cross-store propagation is
	// silently skipped (single-store callers, tests without resolvers, etc.).
	// The resolved store is raw: the source chain crosses into any scope store
	// by ref, which T7's by-id owner (ResidentStore) types.
	ResolveStoreRef func(ref string) (beads.Store, error)
	// SourceWorkflowLock serializes source-bead mutation with graph workflow
	// launch/recovery for the same store ref and source bead ID. May be nil
	// for single-process tests and callers without cross-store propagation.
	SourceWorkflowLock func(storeRef, sourceBeadID string, fn func() error) error
	// SourceWorkflowStores returns every store that may contain live workflow
	// roots. When set, workflow-finalize uses it to avoid closing a source bead
	// while any live root in another store still references that source.
	SourceWorkflowStores func() ([]SourceWorkflowStore, error)
	// MemberTail makes Work the work-class tail probed (after the primary
	// graph store) when a drain or a retry lane reads beads it did not create.
	// A control bead and its drain item-root molecules live in the graph
	// store, but the convoy members a drain expands over, and the source a
	// required artifact resolves through, are work beads that may live in a
	// different per-class store; the tail lets member Gets resolve across the
	// class boundary. Off (the default for single-store callers), each of
	// those reads stays on the single store the control runs in, which Work
	// then is.
	MemberTail bool
	// Work is the work-class store a control kind reads and writes work beads
	// in: the scope store the control was dispatched from, which owns every
	// convoy (the synthetic drain-unit ones included) and the work members a
	// drain expands over. On a city that relocates nothing it is the same
	// store as the graph store ProcessControl is handed.
	Work beads.WorkStore
	// Sessions is the sessions-class store attempt routing resolves a session
	// target through. A zero Sessions is no session store, and every target
	// only a session bead can resolve loses its resolution. A named-session
	// target routes by its configured name (metadata only), as it does when
	// the store holds no canonical bead for it. A raw session name or alias
	// that names no configured agent is not resolved to its session at all:
	// the step is routed to the name as written (gc.routed_to) instead of
	// being assigned to the session. The control dispatcher always sets it;
	// tests that route no session target may leave it zero.
	Sessions beads.SessionStore
	Tracef   func(format string, args ...any)

	// routeCfg lazily caches the city.toml used for attempt-time routing
	// decisions so a single ProcessControl invocation parses it at most once
	// (previously it was re-parsed per processed bead via loadAttemptRouteConfig,
	// beadUsesMetadataPoolRoute, and retryPreservedAssignee). It is a pointer so
	// the cache is shared across the by-value opts copies handed to sub-steps.
	routeCfg *routeConfigCache

	// gateRoot is the workflow root closeOrphanedControl read for this
	// invocation, when it read one and let the control through. Kind handlers
	// that list the root's members reuse it instead of reading the root again;
	// it is never carried across invocations.
	gateRoot *beads.Bead

	// view is this invocation's one read of the workflow root's members
	// (rootView). ProcessControl gives every invocation a new, empty one.
	view *rootView
}

// routeConfigCache memoizes a single attempt-route config load (and its error)
// for the lifetime of one ProcessControl invocation.
type routeConfigCache struct {
	once sync.Once
	cfg  *config.City
	err  error
}

// routeConfig returns the attempt-route config for this invocation, loading it
// at most once. The load error is no longer swallowed: it is memoized, traced
// once, and returned to callers so routing decisions can observe it. Callers
// that bypass ProcessControl (direct-called sub-steps in tests) get a fresh
// uncached load, preserving their prior behavior.
func (opts ProcessOptions) routeConfig() (*config.City, error) {
	cache := opts.routeCfg
	if cache == nil {
		return loadAttemptRouteConfigE(opts.CityPath)
	}
	cache.once.Do(func() {
		cache.cfg, cache.err = loadAttemptRouteConfigE(opts.CityPath)
		if cache.err != nil {
			opts.tracef("process-control route-config load failed city_path=%q err=%v (routing falls back to metadata-only)", opts.CityPath, cache.err)
		}
	})
	return cache.cfg, cache.err
}

var (
	errFinalizePending  = errors.New("workflow finalize pending")
	errScopeBodyMissing = errors.New("scope body missing")
	errRootQuarantined  = errors.New("workflow root is control-quarantined")
)

const (
	maxSourceChainHops               = 32
	maxWorkflowFinalizeErrorMetadata = 512
	// Keep this retry window short and bounded while covering common
	// sub-second Dolt read-after-write visibility lag for newly created scope
	// bodies. When ProcessOptions.Context is set, retry waits exit promptly
	// on cancellation.
	scopeBodyResolveAttempts   = 5
	scopeBodyResolveRetryDelay = 100 * time.Millisecond
)

const workflowFinalizeErrorMetadataKey = beadmeta.LastFinalizeErrorMetadataKey

// workflowFailedReason is the gc.failure_reason stamped on a domain parent
// when a DAG failed but no single bead can be named as the culprit.
const workflowFailedReason = "workflow_failed"

// ErrControlPending reports that a control bead is not yet processable but
// should be retried later.
var ErrControlPending = errors.New("workflow control pending")

// ErrControlDriftPending is the subset of ErrControlPending that no progress
// inside the graph can ever clear: the control bead is waiting on an
// out-of-band repair — a rig re-added to city.toml, a city name restored, a
// store that comes back, a check script shipped or made executable, a check
// script's environment fixed after it exited 78.
//
// The split is load-bearing at the cmd layer. Ordinary pending — a retry
// waiting for its subject, a drain waiting for its members, a scope waiting for
// its body — is the engine's routine "not yet". It clears on its own, it is the
// highest-frequency return in the control plane, and it must stay a zero-write,
// zero-event path: billing it for a persisted budget would add a store
// round-trip per bead per sweep, and escalating it would raise control.stalled
// on every workflow that merely takes longer than the budget window to finish.
//
// Drift pending clears only when a human acts. That makes it the one pending
// shape that can wait forever while every health metric stays green, so it is
// the one that earns a persisted budget and a one-shot stall escalation.
var ErrControlDriftPending = fmt.Errorf("%w: awaiting config repair", ErrControlPending)

// UnlaunchableCheckError is the ErrControlDriftPending refusal of a check
// control whose gc.check_path names a script that cannot be launched: missing,
// not a regular file, or not executable. It carries the unresolved path as
// data so the dispatcher can announce which script to ship or chmod without
// re-deriving it from bead metadata or parsing the message; the message and
// the errors.Is chain are those of the wrapped refusal, unchanged.
type UnlaunchableCheckError struct {
	// CheckPath is gc.check_path exactly as stamped on the control bead.
	CheckPath string
	err       error
}

// Error returns the wrapped refusal's message.
func (e *UnlaunchableCheckError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped refusal, which matches ErrControlDriftPending and
// the underlying resolution error.
func (e *UnlaunchableCheckError) Unwrap() error { return e.err }

// ErrControlGraphMalformed reports that a control bead refers to graph state
// that cannot become valid by waiting.
var ErrControlGraphMalformed = errors.New("workflow control graph malformed")

// ProcessControl executes a graph.v2 control bead.
//
// The current graph.v2 runtime assumes a single controller processes a given
// workflow root at a time. The gc.* spawning/spawned state machines provide
// crash-recovery and idempotent resume, but they are not a compare-and-swap
// guard for concurrent controllers executing the same control bead.
func ProcessControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	if store == (beads.GraphStore{}) {
		return ControlResult{}, fmt.Errorf("store is nil")
	}
	// Resolve the attempt-route config once per invocation. opts is copied by
	// value into every sub-step, so a shared pointer cache collapses the former
	// up-to-N-per-cycle city.toml parses to one lazy load.
	if opts.routeCfg == nil {
		opts.routeCfg = &routeConfigCache{}
	}
	opts.view = &rootView{}
	if bead.Status != "open" {
		// A control bead that is not open — typically closed while a stale
		// row still offers it, or stuck at in_progress after a rogue
		// `bd update --status in_progress` from a worker — is a no-op:
		// Processed stays false, and the serve loop counts the dispatch as
		// a skip rather than progress. The trace line names the skip in the
		// dispatcher trace log, where a stranded workflow (ga-ttn5z, whose
		// ga-fw2fm had been moved to in_progress by its implement-change
		// worker) would otherwise look like an idle one.
		opts.tracef("process-control bead=%s kind=%s skip reason=bead_not_open status=%s",
			bead.ID, bead.Metadata[beadmeta.KindMetadataKey], bead.Status)
		return ControlResult{}, nil
	}
	result, handled, root, err := closeOrphanedControl(store, bead, opts)
	if handled || err != nil {
		return result, err
	}
	if root.ID != "" {
		opts.gateRoot = &root
	}

	switch bead.Metadata[beadmeta.KindMetadataKey] {
	case beadmeta.KindRetry:
		return processRetryControl(store, bead, opts)
	case beadmeta.KindRalph:
		return processRalphControl(store, bead, opts)
	case beadmeta.KindCheck:
		return processRalphCheck(store, bead, opts)
	case beadmeta.KindRetryEval:
		return processRetryEval(store, bead, opts)
	case beadmeta.KindFanout:
		return processFanout(store, bead, opts)
	case beadmeta.KindDrain:
		return processDrain(store, bead, opts)
	case beadmeta.KindScopeCheck:
		return processScopeCheck(store, bead, opts)
	case beadmeta.KindWorkflowFinalize:
		return processWorkflowFinalize(store, bead, opts)
	default:
		return ControlResult{}, fmt.Errorf("%s: unsupported control bead kind %q", bead.ID, bead.Metadata[beadmeta.KindMetadataKey])
	}
}

// workflowCanceledMemberCloseReason is stamped on the open members a finalizer
// sweeps when it settles a canceled workflow.
const workflowCanceledMemberCloseReason = "workflow member closed: workflow canceled via run cancel"

// controlRootCanceledCloseReason is stamped on a control bead closed because its
// workflow root was canceled, distinguishing the cancellation gate from a skip
// teardown or a missing-root orphan close.
const controlRootCanceledCloseReason = "control closed: workflow root canceled via run cancel"

// controlRootSettledCloseReason is stamped on a control bead closed because its
// workflow root had already settled, distinguishing terminal-root residue from
// a cancellation, a skip teardown, or a missing-root orphan close.
const controlRootSettledCloseReason = "control closed: workflow root already settled"

// scopeAbortSkippedCloseReason is stamped on every member closed by a scope
// abort. It is prose rather than a token because bd's validation.on-close=error
// validator rejects a close whose reason is shorter than 20 characters, and
// BdStore.CloseAll forwards this value as --reason.
const scopeAbortSkippedCloseReason = "scope member skipped: an earlier member of the same scope failed"

// closeOrphanedControl is the root-state gate every control bead passes through
// before its kind-specific processing: it reports handled=true when the bead's
// workflow root is in a state that makes further work invalid. When it lets the
// control through after reading the root, it returns that root. Three states
// qualify — the root is gone (orphan), the root was canceled, or the root has
// already settled. The finalizer is exempt because it is the bead that settles
// the root, and the teardown tail is exempt from both the canceled- and
// settled-root closes because it runs after the root reaches a terminal state
// by contract — cancellation is one such terminal state, not an exception to it.
func closeOrphanedControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, bool, beads.Bead, error) {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	storeMolecule := beads.GraphMolecule(store)
	if bead.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflowFinalize {
		return ControlResult{}, false, beads.Bead{}, nil
	}
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	rootStoreRef := strings.TrimSpace(bead.Metadata[beadmeta.RootStoreRefMetadataKey])
	if rootID == "" || rootStoreRef == "" || rootID == bead.ID {
		return ControlResult{}, false, beads.Bead{}, nil
	}
	root, err := store.Get(rootID)
	if err == nil {
		// Root present. A canceled root is a durable stop signal: close this
		// control bead as canceled instead of letting it spawn or continue work
		// (fanout child beads, retry attempts, drain expansion) under a run the
		// operator canceled. This is the authoritative gate that makes
		// POST /runs/{id}/cancel converge to stopped rather than merely racing
		// the dispatcher, and is the consumer that gives gc.cancel_requested
		// teeth.
		if rootCanceled(root) {
			teardown, err := isTeardownTailControl(storeMolecule, bead, rootID)
			if err != nil {
				return ControlResult{}, false, beads.Bead{}, fmt.Errorf("%s: resolving teardown tail under canceled root %s: %w", bead.ID, rootID, err)
			}
			if !teardown {
				result, err := closeCanceledControl(store, bead, opts, rootID, rootStoreRef)
				return result, true, beads.Bead{}, err
			}
			return ControlResult{}, false, root, nil
		}
		// A settled (closed) root is equally durable a stop signal. The
		// finalizer closes the root BEFORE its bulk
		// CloseSubtreeWithMetadataExcept sweep so a crash leaves the finalizer
		// open to retry, but that sweep is all-or-nothing: when it fails —
		// store contention is the reported trigger — the finalizer returns
		// early and every control under the now-terminal root stays open and
		// keeps minting attempts. gastownhall/gascity#5389 measured a
		// downstream step still retrying almost 5 hours after its root
		// recorded gc.outcome=fail and closed_at, which understates the run's
		// true wall-clock and cost for anything reading the root alone.
		// Gating per control makes settlement converge incrementally instead
		// of depending on one bulk write succeeding.
		if rootSettled(root) {
			teardown, err := isTeardownTailControl(storeMolecule, bead, rootID)
			if err != nil {
				return ControlResult{}, false, beads.Bead{}, fmt.Errorf("%s: resolving teardown tail under settled root %s: %w", bead.ID, rootID, err)
			}
			if !teardown {
				result, err := closeSettledControl(store, bead, opts, rootID, rootStoreRef)
				return result, true, beads.Bead{}, err
			}
		}
		return ControlResult{}, false, root, nil
	} else if !errors.Is(err, beads.ErrNotFound) {
		return ControlResult{}, false, beads.Bead{}, fmt.Errorf("%s: loading workflow root %s: %w", bead.ID, rootID, err)
	}

	opts.tracef("process-control bead=%s kind=%s close reason=missing_workflow_root root=%s store_ref=%s",
		bead.ID, bead.Metadata[beadmeta.KindMetadataKey], rootID, rootStoreRef)
	closeMetadata := map[string]string{
		beadmeta.OutcomeMetadataKey:           beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:      beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey:     "missing_workflow_root",
		beadmeta.FinalDispositionMetadataKey:  beadmeta.DispositionOrphanedWorkflow,
		beadmeta.MissingRootBeadIDMetadataKey: rootID,
	}
	clearControllerSpawnErrorMetadata(closeMetadata)
	if err := updateMetadataAndClose(store, bead.ID, closeMetadata); err != nil {
		return ControlResult{}, true, beads.Bead{}, fmt.Errorf("%s: closing orphaned control: %w", bead.ID, err)
	}
	return ControlResult{Processed: true, Action: "orphaned-workflow"}, true, beads.Bead{}, nil
}

// rootCanceled reports whether a workflow root is a durable cancellation stop
// signal: either closed with gc.outcome=canceled, or carrying the
// gc.cancel_requested intent marker (which run cancel stamps on the open run
// root as its first write, before it closes the run). Control beads under such
// a root must not spawn or continue work.
func rootCanceled(root beads.Bead) bool {
	if strings.TrimSpace(root.Metadata[beadmeta.OutcomeMetadataKey]) == beadmeta.OutcomeCanceled {
		return true
	}
	return strings.TrimSpace(root.Metadata[beadmeta.CancelRequestedMetadataKey]) != ""
}

// rootSettled reports whether a workflow root has reached a terminal state.
// Closure is the signal, not any particular gc.outcome: the finalizer closes a
// root with pass/fail/skipped, and an operator hand-close is just as terminal.
// rootCanceled is checked first by the caller, so cancellation keeps its own
// distinct close path.
func rootSettled(root beads.Bead) bool {
	return root.Status == "closed"
}

// isTeardownTailControl reports whether a control belongs to the teardown tail,
// which runs AFTER the root reaches a terminal state by contract — its pass
// condition may branch on ROOT_OUTCOME, which only finalize produces (#5271).
// molecule.TeardownTailExclusion keeps that tail out of the finalizer's own
// terminal sweep for the same reason, and it is the authoritative definition,
// so both the canceled-root and settled-root gates defer to it rather than
// restating the rule.
//
// The cheap arm answers for retry and ralph controls, which expandRetry /
// expandRalph mint with cloneStep and so inherit the host step's
// gc.scope_role; only the first attempt strips it. Fanout and scope-check
// controls are stamped gc.scope_role=control instead and keep only gc.step_id
// as their link back to a teardown step, so they need the subtree read. That
// read happens only under an already-terminal root, at most once per control
// before the gate closes it, never on the live dispatch path.
func isTeardownTailControl(store beads.MoleculeTarget, bead beads.Bead, rootID string) (bool, error) {
	if bead.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleTeardown {
		return true, nil
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.StepIDMetadataKey]) == "" {
		return false, nil
	}
	exclude, err := molecule.TeardownTailExclusion(store, rootID)
	if err != nil {
		return false, err
	}
	return exclude(bead), nil
}

// closeSettledControl closes a control bead whose workflow root has already
// settled, stamping gc.outcome=skipped so the residue is indistinguishable from
// the residue the finalizer's own sweep closes. It is deliberately not a
// failure: the control never ran to a verdict, and stamping fail would pollute
// outcome aggregation with beads that never executed.
func closeSettledControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions, rootID, rootStoreRef string) (ControlResult, error) {
	opts.tracef("process-control bead=%s kind=%s close reason=root_settled root=%s store_ref=%s",
		bead.ID, bead.Metadata[beadmeta.KindMetadataKey], rootID, rootStoreRef)
	closeMetadata := map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              controlRootSettledCloseReason,
	}
	clearControllerSpawnErrorMetadata(closeMetadata)
	if err := updateMetadataAndClose(store, bead.ID, closeMetadata); err != nil {
		return ControlResult{}, fmt.Errorf("%s: closing settled control: %w", bead.ID, err)
	}
	return ControlResult{Processed: true, Action: "settled-workflow"}, nil
}

// closeCanceledControl closes a control bead whose workflow root was canceled,
// stamping gc.outcome=canceled so scope/outcome aggregation treats it as a
// cancellation rather than a failure.
func closeCanceledControl(store beads.GraphStore, bead beads.Bead, opts ProcessOptions, rootID, rootStoreRef string) (ControlResult, error) {
	opts.tracef("process-control bead=%s kind=%s close reason=root_canceled root=%s store_ref=%s",
		bead.ID, bead.Metadata[beadmeta.KindMetadataKey], rootID, rootStoreRef)
	closeMetadata := map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeCanceled,
		"close_reason":              controlRootCanceledCloseReason,
	}
	clearControllerSpawnErrorMetadata(closeMetadata)
	if err := updateMetadataAndClose(store, bead.ID, closeMetadata); err != nil {
		return ControlResult{}, fmt.Errorf("%s: closing canceled control: %w", bead.ID, err)
	}
	return ControlResult{Processed: true, Action: "canceled-workflow"}, nil
}

func (opts ProcessOptions) tracef(format string, args ...any) {
	if opts.Tracef == nil {
		return
	}
	opts.Tracef(format, args...)
}

func tracePhase[T any](opts ProcessOptions, beadID, phase string, fn func() (T, error)) (T, error) {
	var zero T
	start := time.Now()
	opts.tracef("scope-check bead=%s phase=%s start", beadID, phase)
	result, err := fn()
	if err != nil {
		opts.tracef("scope-check bead=%s phase=%s err=%v dur=%s", beadID, phase, err, time.Since(start))
		return zero, err
	}
	opts.tracef("scope-check bead=%s phase=%s ok dur=%s", beadID, phase, time.Since(start))
	return result, nil
}

func tracePhaseErr(opts ProcessOptions, beadID, phase string, fn func() error) error {
	_, err := tracePhase(opts, beadID, phase, func() (struct{}, error) {
		return struct{}{}, fn()
	})
	return err
}

func processScopeCheck(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	rootID := bead.Metadata[beadmeta.RootBeadIDMetadataKey]
	scopeRef := bead.Metadata[beadmeta.ScopeRefMetadataKey]
	opts.tracef("scope-check bead=%s begin root=%s scope=%s", bead.ID, rootID, scopeRef)

	subjectID, err := tracePhase(opts, bead.ID, "resolve-subject-id", func() (string, error) {
		return resolveScopeCheckSubjectID(store, bead)
	})
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: resolving subject: %w", bead.ID, err)
	}
	subject, err := tracePhase(opts, bead.ID, "load-subject", func() (beads.Bead, error) {
		return store.Get(subjectID)
	})
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: loading subject %s: %w", bead.ID, subjectID, err)
	}
	if rootID == "" {
		return ControlResult{}, fmt.Errorf("%s: missing gc.root_bead_id", bead.ID)
	}
	if scopeRef == "" {
		return ControlResult{}, fmt.Errorf("%s: missing gc.scope_ref", bead.ID)
	}
	body, err := tracePhase(opts, bead.ID, "resolve-body", func() (beads.Bead, error) {
		return resolveScopeBody(store, rootID, scopeRef, bead.ID, opts)
	})
	if err != nil {
		if errors.Is(err, errScopeBodyMissing) {
			return ControlResult{}, fmt.Errorf("%w: %w", ErrControlGraphMalformed, err)
		}
		return ControlResult{}, fmt.Errorf("%s: loading scope body for %s: %w", bead.ID, scopeRef, err)
	}

	if isRetryAttemptSubject(subject) {
		if subject.Status != "closed" {
			opts.tracef("scope-check bead=%s subject=%s pending status=%s", bead.ID, subject.ID, subject.Status)
			return ControlResult{}, ErrControlPending
		}
		remainingOpen, err := tracePhase(opts, bead.ID, "check-open-members", func() (bool, error) {
			return hasOpenScopeMembersInView(store, rootID, scopeRef, opts, bead.ID)
		})
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: checking scope completion: %w", bead.ID, err)
		}
		opts.tracef("scope-check bead=%s phase=check-remaining-open remaining_open=%t ignore=%s", bead.ID, remainingOpen, bead.ID)
		if !remainingOpen {
			snapshot, err := loadScopeSnapshotForControl(store, rootID, scopeRef, body, subject, bead.ID, opts)
			if err != nil {
				return ControlResult{}, err
			}
			if err := closeScopeAsPassed(store, snapshot, subject, opts, bead.ID); err != nil {
				return ControlResult{}, err
			}
			if err := tracePhaseErr(opts, bead.ID, "close-control", func() error {
				return setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass)
			}); err != nil {
				return ControlResult{}, fmt.Errorf("%s: completing retry-attempt control bead: %w", bead.ID, err)
			}
			return ControlResult{Processed: true, Action: "scope-pass"}, nil
		}
		if err := tracePhaseErr(opts, bead.ID, "close-control", func() error {
			return setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass)
		}); err != nil {
			return ControlResult{}, fmt.Errorf("%s: completing retry-attempt control bead: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "continue"}, nil
	}

	// Subject must be closed before scope-check can pass. If the subject
	// is still open (e.g., a retry control waiting for its attempt), the
	// scope-check is pending. This prevents passing when the attempt bead
	// is missing or hasn't completed yet.
	if subject.Status != "closed" {
		opts.tracef("scope-check bead=%s subject=%s pending status=%s", bead.ID, subject.ID, subject.Status)
		return ControlResult{}, ErrControlPending
	}

	if beadOutcomeFailed(subject) {
		snapshot, err := loadScopeSnapshotForControl(store, rootID, scopeRef, body, subject, bead.ID, opts)
		if err != nil {
			return ControlResult{}, err
		}
		skipped, err := abortScope(store, snapshot, opts, bead.ID)
		if err != nil {
			return ControlResult{}, err
		}
		if err := tracePhaseErr(opts, bead.ID, "close-control", func() error {
			return setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass)
		}); err != nil {
			return ControlResult{}, fmt.Errorf("%s: completing control bead: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "scope-fail", Skipped: skipped}, nil
	}

	remainingOpen, err := tracePhase(opts, bead.ID, "check-open-members", func() (bool, error) {
		return hasOpenScopeMembersInView(store, rootID, scopeRef, opts, bead.ID)
	})
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: checking scope completion: %w", bead.ID, err)
	}
	opts.tracef("scope-check bead=%s phase=check-remaining-open remaining_open=%t ignore=%s", bead.ID, remainingOpen, bead.ID)
	if !remainingOpen {
		snapshot, err := loadScopeSnapshotForControl(store, rootID, scopeRef, body, subject, bead.ID, opts)
		if err != nil {
			return ControlResult{}, err
		}
		if err := closeScopeAsPassed(store, snapshot, subject, opts, bead.ID); err != nil {
			return ControlResult{}, err
		}
		if err := tracePhaseErr(opts, bead.ID, "close-control", func() error {
			return setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass)
		}); err != nil {
			return ControlResult{}, fmt.Errorf("%s: completing control bead: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "scope-pass"}, nil
	}
	if err := tracePhaseErr(opts, bead.ID, "close-control", func() error {
		return setOutcomeAndClose(store, bead.ID, beadmeta.OutcomePass)
	}); err != nil {
		return ControlResult{}, fmt.Errorf("%s: completing control bead: %w", bead.ID, err)
	}

	return ControlResult{Processed: true, Action: "continue"}, nil
}

func loadScopeSnapshotForControl(store beads.GraphStore, rootID, scopeRef string, body, subject beads.Bead, controlID string, opts ProcessOptions) (scopeSnapshot, error) {
	snapshot, err := tracePhase(opts, controlID, "load-snapshot", func() (scopeSnapshot, error) {
		return loadScopeSnapshotInView(store, rootID, scopeRef, body, opts)
	})
	if err != nil {
		return scopeSnapshot{}, fmt.Errorf("%s: loading scope snapshot for %s: %w", controlID, scopeRef, err)
	}
	opts.tracef("scope-check bead=%s snapshot root=%s scope=%s all=%d members=%d body=%s subject=%s outcome=%s",
		controlID, rootID, scopeRef, len(snapshot.all), len(snapshot.members), snapshot.body.ID, subject.ID, subject.Metadata[beadmeta.OutcomeMetadataKey])
	return snapshot, nil
}

// closeScopeAsPassed runs the shared convergence sequence for a scope whose
// members have all completed. A scope that already aborted (aborted) settles
// fail through settleScopeBodyFail, or, when its body is already closed, only
// gains the members' non-gc.* metadata. Otherwise it is the pass settle:
// propagate non-gc.* member metadata
// onto the scope body, resolve the scope's output_json from subject, then close
// the body with outcome=pass (unless it is already closed). The metadata and
// the close are one write to the body, so no crash can leave the body closed
// without its propagated metadata or open with half of it. subject supplies the
// output_json source and traceID identifies the bead driving the trace. The
// caller owns closing its own control bead. This is the single implementation
// shared by both processScopeCheck branches and reconcileTerminalScopedMember,
// so every convergence observer closes a scope identically.
//
// The body's status comes from the snapshot the caller read in this
// invocation. Only the control dispatcher closes a scope body, one control at
// a time per root (ProcessControl), so the body cannot have closed since.
func closeScopeAsPassed(store beads.GraphStore, snapshot scopeSnapshot, subject beads.Bead, opts ProcessOptions, traceID string) error {
	return closeScopeAsPassedWith(store, snapshot, subject, opts, traceID, updateMetadataAndClose)
}

func closeScopeAsPassedWith(store beads.GraphStore, snapshot scopeSnapshot, subject beads.Bead, opts ProcessOptions, traceID string, closeBody scopeBodyCloser) error {
	bodyID := snapshot.body.ID
	if snapshot.aborted() {
		// The scope already failed: a member that settles it late contributes
		// its non-gc.* metadata, never a pass or an output.
		if snapshot.body.Status == "closed" {
			if err := tracePhaseErr(opts, traceID, "propagate-metadata", func() error {
				return snapshot.propagateScopeMemberMetadata(store, bodyID)
			}); err != nil {
				return fmt.Errorf("%s: propagating scope metadata: %w", traceID, err)
			}
			return nil
		}
		opts.tracef("scope-abort body=%s settle-deferred by=%s", bodyID, traceID)
		return settleScopeBodyFail(store, snapshot, opts, traceID, closeBody)
	}
	// Propagate non-gc metadata from scope members to the scope body. This
	// enables compositional metadata bubbling: attempt → retry → scope →
	// ralph → parent scope, etc.
	metadata := snapshot.scopeMemberMetadata()
	outputJSON, err := tracePhase(opts, traceID, "resolve-output", func() (string, error) {
		return snapshot.resolveScopeOutputJSON(subject)
	})
	if err != nil {
		return fmt.Errorf("%s: resolving scope output: %w", traceID, err)
	}
	if outputJSON != "" {
		metadata[beadmeta.OutputJSONMetadataKey] = outputJSON
	}
	if snapshot.body.Status == "closed" {
		if len(metadata) == 0 {
			return nil
		}
		if err := tracePhaseErr(opts, traceID, "propagate-metadata", func() error {
			return store.SetMetadataBatch(bodyID, metadata)
		}); err != nil {
			return fmt.Errorf("%s: propagating scope metadata: %w", traceID, err)
		}
		return nil
	}
	metadata[beadmeta.OutcomeMetadataKey] = beadmeta.OutcomePass
	if err := tracePhaseErr(opts, traceID, "close-body", func() error {
		return closeBody(store, bodyID, metadata)
	}); err != nil {
		return fmt.Errorf("%s: completing scope body: %w", bodyID, err)
	}
	return nil
}

// abortScope runs the shared convergence sequence for a scope whose subject
// failed: skip any still-open members, propagate non-gc.* member metadata (e.g.
// review.verdict) onto the scope body so diagnostics survive failure auto-close,
// then close the body with outcome=fail. When a member failed hard, the body
// keeps that member's hard-failure record (gc.failure_class/reason/subject), so
// the hard class reaches whatever reads the body: a ralph control evaluating
// the body as its iteration, and the enclosing scope. It returns the number of
// members skipped. traceID identifies the bead driving the trace and is also
// the id ignored when skipping open members. The caller owns closing its own
// control bead. This is the single implementation shared by processScopeCheck
// and reconcileTerminalScopedMember.
func abortScope(store beads.GraphStore, snapshot scopeSnapshot, opts ProcessOptions, traceID string) (int, error) {
	return abortScopeWith(store, snapshot, opts, traceID, updateMetadataAndClose)
}

func abortScopeWith(store beads.GraphStore, snapshot scopeSnapshot, opts ProcessOptions, traceID string, closeBody scopeBodyCloser) (int, error) {
	bodyID := snapshot.body.ID
	type skipResult struct {
		skipped int
		running []string
	}
	result, err := tracePhase(opts, traceID, "skip-open-members", func() (skipResult, error) {
		skipped, running, err := snapshot.skipOpenScopeMembers(store, traceID)
		return skipResult{skipped: skipped, running: running}, err
	})
	if err != nil {
		return 0, fmt.Errorf("%s: aborting scope: %w", traceID, err)
	}
	if len(result.running) > 0 {
		// Claimed work still runs, and only its worker closes it. Record the
		// verdict on the open body; the scope-check kept waiting on that work
		// closes the body fail once the last of it closes
		// (closeScopeAsPassedWith).
		metadata := snapshot.scopeMemberMetadata()
		maps.Copy(metadata, scopeFailMetadata(snapshot))
		if err := tracePhaseErr(opts, traceID, "record-body-fail", func() error {
			return store.SetMetadataBatch(bodyID, metadata)
		}); err != nil {
			return 0, fmt.Errorf("%s: recording scope failure: %w", bodyID, err)
		}
		opts.tracef("scope-abort body=%s deferred running=%s", bodyID, strings.Join(result.running, ","))
		return result.skipped, nil
	}
	if err := settleScopeBodyFail(store, snapshot, opts, traceID, closeBody); err != nil {
		return 0, err
	}
	return result.skipped, nil
}

// settleScopeBodyFail closes an aborted scope's body: it propagates non-gc.*
// member metadata onto the body, then closes it with gc.outcome=fail and the
// hard-failure record of scopeFailMetadata. The caller owns closing its own
// control bead.
func settleScopeBodyFail(store beads.GraphStore, snapshot scopeSnapshot, opts ProcessOptions, traceID string, closeBody scopeBodyCloser) error {
	bodyID := snapshot.body.ID
	if err := tracePhaseErr(opts, traceID, "propagate-metadata", func() error {
		return snapshot.propagateScopeMemberMetadata(store, bodyID)
	}); err != nil {
		return fmt.Errorf("%s: propagating scope metadata: %w", traceID, err)
	}
	if err := tracePhaseErr(opts, traceID, "close-body-fail", func() error {
		return closeBody(store, bodyID, scopeFailMetadata(snapshot))
	}); err != nil {
		return fmt.Errorf("%s: completing scope body: %w", bodyID, err)
	}
	return nil
}

// scopeFailMetadata is the verdict an aborted scope's body records:
// gc.outcome=fail plus the hard-failure record of the first hard-failed
// member, when one failed hard.
func scopeFailMetadata(snapshot scopeSnapshot) map[string]string {
	metadata := map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomeFail}
	if culprit, ok := firstHardFailedMember(snapshot.members, snapshot.body.ID); ok {
		maps.Copy(metadata, hardFailureStamp(culprit))
	}
	return metadata
}

// closedWithHardFailure reports whether a bead closed with gc.outcome=fail and
// an explicit gc.failure_class=hard. An empty or transient class is not hard:
// such a failure stays repairable by the next attempt or iteration.
func closedWithHardFailure(bead beads.Bead) bool {
	return bead.Status == "closed" &&
		strings.TrimSpace(bead.Metadata[beadmeta.OutcomeMetadataKey]) == beadmeta.OutcomeFail &&
		strings.TrimSpace(bead.Metadata[beadmeta.FailureClassMetadataKey]) == beadmeta.FailureClassHard
}

// firstHardFailedMember returns the scope work member, in bead-ID order, that
// closed with a hard failure. A retry attempt linked to its control is skipped:
// its verdict belongs to that logical retry control, which closes hard itself
// when the attempt does, so a superseded attempt never speaks for the scope.
// An unlinked attempt (no gc.logical_bead_id) aborts the scope through its own
// scope-check while its retry control closes skipped, so it is the culprit.
// excludeID is the scope body, which a member list may carry.
func firstHardFailedMember(members []beads.Bead, excludeID string) (beads.Bead, bool) {
	ordered := slices.Clone(members)
	slices.SortFunc(ordered, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
	for _, member := range ordered {
		if member.ID == excludeID || isPartialInstantiationResidue(member) || isRetryAttemptSubject(member) {
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case beadmeta.ScopeRoleBody, beadmeta.ScopeRoleTeardown:
			continue
		}
		if closedWithHardFailure(member) {
			return member, true
		}
	}
	return beads.Bead{}, false
}

// hardFailureStamp is the record a scope body keeps of the member whose hard
// failure aborted it, in the whole-value shape of failureStamp.
func hardFailureStamp(culprit beads.Bead) map[string]string {
	return failureStamp(retryFailureReason(culprit), beadmeta.FailureClassHard, culprit.ID)
}

type scopeSnapshot struct {
	rootID      string
	scopeRef    string
	all         []beads.Bead
	allComplete bool
	members     []beads.Bead
	body        beads.Bead
}

func loadScopeSnapshotWithBody(store beads.GraphStore, rootID, scopeRef string, body beads.Bead) (scopeSnapshot, error) {
	members, err := listByWorkflowRootAndScope(store, rootID, scopeRef)
	if err != nil {
		return scopeSnapshot{}, err
	}
	snapshot := scopeSnapshot{
		rootID:   rootID,
		scopeRef: scopeRef,
		members:  members,
		body:     body,
	}
	snapshot.all = mergeScopeSnapshotBeads(snapshot.members, snapshot.body)
	return snapshot, nil
}

// listByWorkflowRootAndScope narrows beads.MembershipDirectRootID to one scope:
// every bead carrying both gc.root_bead_id == rootID and gc.scope_ref ==
// scopeRef, closed included. The root itself carries neither key, so unlike
// beads.DirectMembers this returns members only.
func listByWorkflowRootAndScope(store beads.GraphStore, rootID, scopeRef string) ([]beads.Bead, error) {
	return beads.LiveFor(store).List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.ScopeRefMetadataKey:   scopeRef,
		},
		IncludeClosed: true,
	})
}

func listActiveByWorkflowRootAndScope(store beads.GraphStore, rootID, scopeRef string) ([]beads.Bead, error) {
	return beads.LiveFor(store).List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.ScopeRefMetadataKey:   scopeRef,
		},
	})
}

func mergeScopeSnapshotBeads(members []beads.Bead, body beads.Bead) []beads.Bead {
	out := make([]beads.Bead, 0, len(members)+1)
	seen := make(map[string]struct{}, len(members)+1)
	for _, bead := range members {
		if bead.ID == "" {
			continue
		}
		if _, ok := seen[bead.ID]; ok {
			continue
		}
		out = append(out, bead)
		seen[bead.ID] = struct{}{}
	}
	if body.ID != "" {
		if _, ok := seen[body.ID]; !ok {
			out = append(out, body)
		}
	}
	return out
}

func (s scopeSnapshot) hasOpenScopeMembers(ignoreIDs ...string) bool {
	if len(s.members) == 0 {
		return false
	}
	ignored := make(map[string]struct{}, len(ignoreIDs))
	for _, id := range ignoreIDs {
		if id == "" {
			continue
		}
		ignored[id] = struct{}{}
	}
	for _, member := range s.members {
		if member.Status != "open" {
			continue
		}
		if _, skip := ignored[member.ID]; skip {
			continue
		}
		if member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindSpec {
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case "body", "teardown":
			continue
		default:
			return true
		}
	}
	return false
}

func hasOpenScopeMembers(store beads.GraphStore, rootID, scopeRef string, ignoreIDs ...string) (bool, error) {
	members, err := listActiveByWorkflowRootAndScope(store, rootID, scopeRef)
	if err != nil {
		return false, err
	}
	return scopeSnapshot{members: members}.hasOpenScopeMembers(ignoreIDs...), nil
}

// hasOpenScopeMembersInView is hasOpenScopeMembers answered from the root's
// members when the invocation already read them (rootView).
func hasOpenScopeMembersInView(store beads.GraphStore, rootID, scopeRef string, opts ProcessOptions, ignoreIDs ...string) (bool, error) {
	all, ok := rootViewAll(opts, rootID)
	if !ok {
		return hasOpenScopeMembers(store, rootID, scopeRef, ignoreIDs...)
	}
	members := viewScopeMembers(all, rootID, scopeRef, false)
	return scopeSnapshot{members: members}.hasOpenScopeMembers(ignoreIDs...), nil
}

// loadScopeSnapshotInView is loadScopeSnapshotWithBody answered from the
// root's members when the invocation already read them (rootView). That set
// is complete, so a scope abort needs no further read of it.
func loadScopeSnapshotInView(store beads.GraphStore, rootID, scopeRef string, body beads.Bead, opts ProcessOptions) (scopeSnapshot, error) {
	all, ok := rootViewAll(opts, rootID)
	if !ok {
		return loadScopeSnapshotWithBody(store, rootID, scopeRef, body)
	}
	snapshot := scopeSnapshot{
		rootID:      rootID,
		scopeRef:    scopeRef,
		members:     viewScopeMembers(all, rootID, scopeRef, true),
		body:        body,
		all:         mergeScopeSnapshotBeads(all, body),
		allComplete: true,
	}
	return snapshot, nil
}

// aborted reports whether the scope's outcome is already decided as fail: its
// body recorded gc.outcome=fail (an abort that deferred its close over claimed
// work, or one that closed it), or a closed abort_scope work member failed, the
// shape a ledger keeps when the abort that member drove never completed.
func (s scopeSnapshot) aborted() bool {
	if strings.TrimSpace(s.body.Metadata[beadmeta.OutcomeMetadataKey]) == beadmeta.OutcomeFail {
		return true
	}
	for _, member := range s.members {
		if member.ID == s.body.ID || member.Status != "closed" || isPartialInstantiationResidue(member) {
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case beadmeta.ScopeRoleBody, beadmeta.ScopeRoleTeardown, "control":
			continue
		}
		if member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindScopeCheck {
			continue
		}
		if strings.TrimSpace(member.Metadata[beadmeta.OnFailMetadataKey]) == "abort_scope" && beadOutcomeFailed(member) {
			return true
		}
	}
	return false
}

func (s scopeSnapshot) propagateScopeMemberMetadata(store beads.GraphStore, bodyID string) error {
	batch := s.scopeMemberMetadata()
	if len(batch) == 0 {
		return nil
	}
	return store.SetMetadataBatch(bodyID, batch)
}

// scopeMemberMetadata collects the non-gc.* metadata of the scope's closed
// work members, the metadata a scope body inherits when it settles.
func (s scopeSnapshot) scopeMemberMetadata() map[string]string {
	batch := map[string]string{}
	for _, member := range s.members {
		if member.Status != "closed" || isPartialInstantiationResidue(member) {
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case "body", "teardown", "control":
			continue
		}
		for key, value := range member.Metadata {
			if key == "" || strings.HasPrefix(key, beadmeta.Namespace) {
				continue
			}
			batch[key] = value
		}
	}
	return batch
}

func (s scopeSnapshot) resolveScopeOutputJSON(subject beads.Bead) (string, error) {
	if outputJSON := subject.Metadata[beadmeta.OutputJSONMetadataKey]; outputJSON != "" {
		return outputJSON, nil
	}

	var candidate string
	for _, bead := range s.members {
		if bead.Metadata[beadmeta.OutputJSONMetadataKey] == "" || isPartialInstantiationResidue(bead) {
			continue
		}
		switch bead.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case "body", "teardown", "control":
			continue
		}
		if candidate == "" {
			candidate = bead.Metadata[beadmeta.OutputJSONMetadataKey]
			continue
		}
		if candidate != bead.Metadata[beadmeta.OutputJSONMetadataKey] {
			return "", nil
		}
	}
	return candidate, nil
}

// skipOpenScopeMembers closes the scope's open members as skipped and leaves
// the scope's claimed work to the workers that hold it: holdClaimedScopeWork
// keeps open a scope-check of this scope for each claimed bead, so the bead's
// close re-drives the scope. It returns the number of members skipped and the
// IDs of the claimed beads the kept scope-checks wait on, in bead-ID order.
// skipControlID is the control driving the abort, exempt from the skip, and
// its subject's scope-check is kept too (preserveScopeCheckForSubject).
func (s scopeSnapshot) skipOpenScopeMembers(store beads.GraphStore, skipControlID string) (int, []string, error) {
	all := s.all
	if !s.allComplete {
		loaded, err := beads.DirectMembers(store, s.rootID)
		if err != nil {
			return 0, nil, err
		}
		all = loaded
	}
	pending := scopeUnsettledMembers(s.members, all, skipControlID, func(b beads.Bead) bool { return b.Status == "open" })
	claimed := scopeUnsettledMembers(s.members, all, skipControlID, isClaimedScopeWork)
	running, err := s.holdClaimedScopeWork(store, claimed, pending)
	if err != nil {
		return 0, nil, err
	}

	skipped := 0
	// Termination: nothing is ever added to pending below, and every round that
	// does not return strictly shrinks it — a preserve deletes its member, a skip
	// wave deletes every id it closed. So the round count is bounded by the
	// initial member count, and only a round that neither skips nor preserves
	// (a genuine blocks cycle among the pending members) is a real deadlock.
	for len(pending) > 0 {
		ids := sortedPendingIDs(pending)
		depsByID, err := loadDownDepsForScopeSkip(store, ids)
		if err != nil {
			return skipped, running, err
		}
		preserved := 0
		skippable := make([]string, 0, len(ids))
		for _, id := range ids {
			if preserveScopeCheckForSubject(pending[id], depsByID[id], skipControlID) {
				delete(pending, id)
				preserved++
				continue
			}
			if !canSkipScopeMemberWithDeps(depsByID[id], pending) {
				continue
			}
			skippable = append(skippable, id)
		}
		if len(skippable) == 0 {
			if len(pending) == 0 {
				break
			}
			// Preserving a member IS progress: it drops a blocker out of pending,
			// and members sorted before it were judged against the pre-preserve
			// set. Re-plan instead of calling the round a deadlock — finalize
			// scope-checks are minted after the members they block, so a preserve
			// routinely lands too late in the pass to unblock anything in the
			// same round.
			if preserved > 0 {
				continue
			}
			return skipped, running, fmt.Errorf("unable to skip remaining scope members: %s", describeStuckScopeMembers(pending, depsByID))
		}
		closed, err := skipScopeMembers(store, skippable)
		if err != nil {
			return skipped + closed, running, err
		}
		for _, id := range skippable {
			delete(pending, id)
		}
		skipped += closed
	}

	return skipped, running, nil
}

// holdClaimedScopeWork keeps open, for each bead of claimed (the scope's
// claimed work, as scopeUnsettledMembers selects it with isClaimedScopeWork),
// a scope-check of this scope that waits on it, and removes the kept
// scope-checks from pending so the abort does not skip them. A claimed member
// keeps its own scope-check. Claimed work under a retry or ralph member of the
// scope (an attempt, or a bead of an iteration at any depth) has no
// scope-check of this scope: the member's own scope-check is kept and gains a
// blocks edge on the claimed bead, while the member's control stays pending
// and is skipped, so it starts no further attempt or iteration. Only a
// scope-check of this scope can re-drive it, so a claimed bead with none to
// wait on it holds nothing and the body settles now. It returns the claimed
// beads a kept scope-check waits on, in bead-ID order.
func (s scopeSnapshot) holdClaimedScopeWork(store beads.GraphStore, claimed, pending map[string]beads.Bead) ([]string, error) {
	if len(claimed) == 0 {
		return nil, nil
	}
	var checkIDs []string
	for _, id := range sortedPendingIDs(pending) {
		candidate := pending[id]
		if candidate.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindScopeCheck &&
			candidate.Metadata[beadmeta.ScopeRoleMetadataKey] == beadmeta.ScopeRoleControl &&
			candidate.Metadata[beadmeta.ScopeRefMetadataKey] == s.scopeRef {
			checkIDs = append(checkIDs, id)
		}
	}
	if len(checkIDs) == 0 {
		return nil, nil
	}
	depsByID, err := loadDownDepsForScopeSkip(store, checkIDs)
	if err != nil {
		return nil, err
	}
	checkWaitingOn := func(beadID string) (string, bool) {
		for _, checkID := range checkIDs {
			for _, dep := range depsByID[checkID] {
				if dep.Type == "blocks" && dep.DependsOnID == beadID {
					return checkID, true
				}
			}
		}
		return "", false
	}

	var running []string
	for _, id := range sortedPendingIDs(claimed) {
		checkID, ok := checkWaitingOn(id)
		if !ok {
			owner, owned := s.claimedWorkOwner(claimed[id])
			if !owned {
				continue
			}
			if checkID, ok = checkWaitingOn(owner.ID); !ok {
				continue
			}
			if err := ensureBlockingDependency(store, checkID, id); err != nil {
				return nil, fmt.Errorf("holding scope-check %s on claimed %s: %w", checkID, id, err)
			}
		}
		delete(pending, checkID)
		running = append(running, id)
	}
	return running, nil
}

// claimedWorkOwner returns the retry or ralph member of the scope that claimed
// work runs under: the first, in bead-ID order, whose logical descendant it is.
func (s scopeSnapshot) claimedWorkOwner(work beads.Bead) (beads.Bead, bool) {
	members := slices.Clone(s.members)
	slices.SortFunc(members, func(a, b beads.Bead) int { return strings.Compare(a.ID, b.ID) })
	for _, member := range members {
		switch strings.TrimSpace(member.Metadata[beadmeta.KindMetadataKey]) {
		case beadmeta.KindRetry, beadmeta.KindRalph:
		default:
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case beadmeta.ScopeRoleBody, beadmeta.ScopeRoleTeardown:
			continue
		}
		if isLogicalDescendant(member, work) {
			return member, true
		}
	}
	return beads.Bead{}, false
}

// scopeUnsettledMembers collects the scope beads that count as unsettled:
// the scope's members except spec, body and teardown roles, plus the
// logical descendants of nested retry/ralph members (a spawned attempt's own
// membership is its control's, so the descendants are visited through the
// root membership). skipControlID is exempt; the caller that drives the
// selection owns its own close.
//
// unsettled is the status test, and the callers must not drift: a scope
// abort passes "open" for the members it skips and isClaimedScopeWork for
// the claimed work it leaves to its workers (holdClaimedScopeWork), while a
// ralph iteration drain gate passes isLiveScopeWork, the open and the claimed
// work together: the iteration-boundary defect it exists for is a claimed
// sibling the abort leaves to its worker (gastownhall/gascity#2519).
func scopeUnsettledMembers(members, all []beads.Bead, skipControlID string, unsettled func(beads.Bead) bool) map[string]beads.Bead {
	pending := make(map[string]beads.Bead)
	for _, member := range members {
		if member.ID == skipControlID || !unsettled(member) {
			continue
		}
		if member.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindSpec {
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case "body", "teardown":
			continue
		}
		pending[member.ID] = member
	}
	for _, member := range members {
		switch strings.TrimSpace(member.Metadata[beadmeta.KindMetadataKey]) {
		case "retry", "ralph":
		default:
			continue
		}
		switch member.Metadata[beadmeta.ScopeRoleMetadataKey] {
		case "body", "teardown":
			continue
		}
		for _, candidate := range all {
			if !unsettled(candidate) {
				continue
			}
			if !isLogicalDescendant(member, candidate) {
				continue
			}
			pending[candidate.ID] = candidate
		}
	}
	return pending
}

// describeStuckScopeMembers renders the members that are still pending after a
// round made no progress, each with the pending members blocking it. It reads
// the CURRENT pending set rather than the round's starting id list: members
// preserved during the round were deliberately left open and naming them as
// stuck sends operators hunting for store failures that never happened.
func describeStuckScopeMembers(pending map[string]beads.Bead, depsByID map[string][]beads.Dep) string {
	parts := make([]string, 0, len(pending))
	for _, id := range sortedPendingIDs(pending) {
		blockers := make([]string, 0, len(depsByID[id]))
		for _, dep := range depsByID[id] {
			if dep.Type != "blocks" {
				continue
			}
			if _, blocked := pending[dep.DependsOnID]; blocked {
				blockers = append(blockers, dep.DependsOnID)
			}
		}
		if len(blockers) == 0 {
			parts = append(parts, id)
			continue
		}
		sort.Strings(blockers)
		parts = append(parts, fmt.Sprintf("%s (blocked by %s)", id, strings.Join(blockers, ", ")))
	}
	return strings.Join(parts, ", ")
}

func preserveScopeCheckForSubject(candidate beads.Bead, deps []beads.Dep, subjectID string) bool {
	if subjectID == "" {
		return false
	}
	// Keep the failed subject's own scope-check replayable: if abort
	// reconciliation skips siblings but fails before closing the body, that
	// control bead is the idempotent recovery path.
	if candidate.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindScopeCheck {
		return false
	}
	if candidate.Metadata[beadmeta.ScopeRoleMetadataKey] != "control" {
		return false
	}
	for _, dep := range deps {
		if dep.Type == "blocks" && dep.DependsOnID == subjectID {
			return true
		}
	}
	return false
}

// beadOutcomeFailed reports whether a closed bead counts as failed for
// scope-abort and outcome-aggregation purposes. For beads that opted into
// gc.on_fail=abort_scope, a retry-managed attempt subject is exempt no
// matter what gc.outcome it closed with — including gc.outcome=fail — because
// its contract violations are classified by retry-eval as transient retries,
// not scope aborts; the retry controller itself carries gc.on_fail=abort_scope
// and aborts the scope at the level that owns the retry budget if the retry
// is ultimately exhausted. Outside that exemption, gc.outcome=fail is always
// a failure. For beads that opted into gc.on_fail=abort_scope, the
// worker-result contract is fail-closed (mirroring the retry metadata
// firewall in classifyRetryAttempt): a bare close with no gc.outcome, or an
// unknown gc.outcome value, is treated as a failure rather than as success.
// gc.outcome=canceled (a run canceled via POST /runs/{id}/cancel) is an
// explicit terminal non-failure, so a canceled scope member does not drive the
// abort-scope failure path.
func beadOutcomeFailed(subject beads.Bead) bool {
	onFailAbortScope := strings.TrimSpace(subject.Metadata[beadmeta.OnFailMetadataKey]) == "abort_scope"
	if onFailAbortScope && isRetryAttemptSubject(subject) {
		return false
	}
	outcome := strings.TrimSpace(subject.Metadata[beadmeta.OutcomeMetadataKey])
	if outcome == beadmeta.OutcomeFail {
		return true
	}
	if !onFailAbortScope {
		return false
	}
	switch outcome {
	case beadmeta.OutcomePass, beadmeta.OutcomeSkipped, beadmeta.OutcomeCanceled:
		return false
	default:
		return true
	}
}

func isRetryAttemptSubject(subject beads.Bead) bool {
	if subject.Metadata[beadmeta.LogicalBeadIDMetadataKey] == "" {
		return false
	}
	// v1 pattern: attempt beads have gc.kind "retry-run" or "retry-eval".
	switch subject.Metadata[beadmeta.KindMetadataKey] {
	case "retry-run", "retry-eval":
		return true
	}
	// v2 pattern: attempt beads keep their original kind but carry gc.attempt
	// (and, since the counter split, gc.retry_attempt).
	if subject.Metadata[beadmeta.AttemptMetadataKey] != "" || subject.Metadata[beadmeta.RetryAttemptMetadataKey] != "" {
		return true
	}
	return false
}

func processWorkflowFinalize(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	storeMolecule := beads.GraphMolecule(store)
	rootID := bead.Metadata[beadmeta.RootBeadIDMetadataKey]
	if rootID == "" {
		return ControlResult{}, fmt.Errorf("%s: missing gc.root_bead_id", bead.ID)
	}

	outcome, err := resolveFinalizeOutcome(store, bead, opts)
	if err != nil {
		if errors.Is(err, errFinalizePending) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: resolving workflow outcome: %w", bead.ID, err)
	}
	// Run cancel marks the run root canceling before it closes the run's
	// beads, and interrupts the sessions working them while it closes. A step
	// an interrupted agent closes as passed in that window can make this
	// finalizer ready, and the finalizer is exempt from the canceled-root gate
	// because it is the bead that settles the root. The workflow was canceled,
	// so it settles as canceled, not with an outcome computed from steps that
	// finished after the cancel, and its source bead is not closed as done. A
	// drain item workflow under a canceled run settles the same way.
	root, rootFound, err := finalizeRoot(store, rootID, opts)
	if err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: loading workflow root: %w", rootID, err))
	}
	if rootFound {
		canceled, err := workflowCanceled(storeMolecule, root)
		if err != nil {
			return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: reading workflow cancellation: %w", rootID, err))
		}
		if canceled {
			outcome = beadmeta.OutcomeCanceled
		}
	}

	// On success, propagate the closure across the gc.source_bead_id chain so
	// parent source beads in other stores (e.g. the city-scope "Adopt PR"
	// request that spawned a rig-scope mol-adopt-pr-v2 workflow) don't accumulate
	// as orphans. Failures intentionally leave parent sources open so a human
	// can investigate via list - the bead IS the audit handle.
	switch outcome {
	case beadmeta.OutcomePass:
		if err := preflightSourceBeadChain(store, rootID, opts); err != nil {
			return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: preflighting source bead chain: %w", rootID, err))
		}
	case beadmeta.OutcomeFail:
		// Failures leave the domain parent OPEN (a human investigates via the
		// human-visible queue and can redispatch), but on a split city the
		// parent otherwise gets NO signal at all — the DAG closes in the graph
		// store and nothing crosses the store boundary, leaving the parent
		// indistinguishable from never-run. Stamp the failing step's
		// diagnostics onto the still-open parent so it is visibly failed.
		// Stamped here, in the pass-path preflight's slot, so the parent is
		// marked before the root settles. The stamp is metadata-only and
		// idempotent, so re-running it on retry is safe.
		//
		// The parent outlives every DAG launched from it, so the stamp is a
		// whole-value contract rather than a set of independent keys: each
		// stamp writes ALL of gc.failure_reason/class/subject (empty for what
		// the culprit did not supply) so a later, sparser failure cannot leave
		// the previous DAG's class or subject standing beside it, and the
		// PASS arm clears all three as it closes the parent
		// (propagateSourceBeadTerminalMetadata) so a succeeded parent never
		// carries the failure it superseded.
		if err := annotateSourceBeadFailure(store, root, resolveFinalizeFailureDiagnostics(store, bead, opts), opts); err != nil {
			return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: marking failed source bead: %w", rootID, err))
		}
	}
	// Close the root BEFORE the finalize bead. If the root close fails and
	// the control-dispatcher crashes, the finalize bead stays open so the
	// next serve cycle will retry. Source-chain propagation is preflighted first
	// so retryable scan failures keep the root live for singleton scans, but
	// source beads are not mutated until the root is durably closed.
	outcome, err = completeWorkflowRoot(store, bead, rootID, outcome, opts)
	if err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, err)
	}
	if outcome == beadmeta.OutcomeMissingRoot {
		return ControlResult{Processed: true, Action: "workflow-missing_root"}, nil
	}
	if outcome == beadmeta.OutcomePass {
		stampWorkDirReleasedAt(store, rootID, root, opts)
	}
	// Generated spec sidecars are topology records rather than executable
	// members; preserve their established successful cleanup outcome before the
	// remaining subtree is skipped.
	if _, err := sourceworkflow.CloseSpecSidecarsForRoot(storeMolecule, rootID, sourceworkflow.WorkflowSpecSidecarClosedReason); err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: closing workflow spec sidecars: %w", rootID, err))
	}
	// A terminal root makes every still-open generated member non-executable —
	// except the teardown tail, which is executable precisely because the root
	// is now terminal. Close the remainder as one ordered, idempotent batch
	// before completing the finalizer. This also repairs partially materialized
	// workflows whose unused steps were never reached by ordinary dependency
	// progression.
	// One subtree read serves both the teardown-tail policy and the sweep.
	members, err := molecule.ListSubtree(storeMolecule, rootID)
	if err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: resolving teardown members: %w", rootID, err))
	}
	excludeTeardown := molecule.TeardownTailExclusionFromMembers(members)
	// The finalizer is itself a root member, but it must not sweep itself: it
	// is the bead that re-drives this function, so it closes last, after the
	// source chain. Swept here it would close as skipped before the sources
	// and a crash in between would strand them open with nothing to retry.
	excludeFromSweep := func(member beads.Bead) bool {
		return member.ID == bead.ID || excludeTeardown(member)
	}
	sweep := map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              sourceworkflow.WorkflowSkippedCloseReason,
	}
	if outcome == beadmeta.OutcomeCanceled {
		sweep = map[string]string{
			beadmeta.OutcomeMetadataKey: beadmeta.OutcomeCanceled,
			"close_reason":              workflowCanceledMemberCloseReason,
		}
	}
	if _, err := molecule.CloseMembersWithMetadataExcept(storeMolecule, members, sweep, excludeFromSweep); err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: closing terminal workflow members: %w", rootID, err))
	}
	if outcome == beadmeta.OutcomePass {
		if err := closeSourceBeadChain(store, rootID, opts); err != nil {
			return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: closing source bead chain: %w", rootID, err))
		}
	}
	if err := updateMetadataAndClose(store, bead.ID, finalizerCompletionMetadata(bead)); err != nil {
		return ControlResult{}, recordWorkflowFinalizeError(store, bead, fmt.Errorf("%s: completing workflow finalizer: %w", bead.ID, err))
	}

	// Purge the molecule-scoped artifact tree now that the workflow has
	// terminated. Artifact lifetime is anchored to the molecule, not the
	// worker worktree — see internal/molecule/artifact.go. Best-effort:
	// os.RemoveAll is idempotent, so a retry after controller crash is
	// safe. Gated on CityPath being present so tests that omit it don't
	// spuriously touch the real filesystem.
	if strings.TrimSpace(opts.CityPath) != "" {
		if err := molecule.RemoveDir(opts.CityPath, rootID); err != nil {
			opts.tracef("workflow-finalize bead=%s root=%s artifact-purge-err=%v", bead.ID, rootID, err)
		}
	}

	return ControlResult{Processed: true, Action: "workflow-" + outcome}, nil
}

// completeWorkflowRoot closes the workflow root with outcome ahead of its
// finalizer and returns the outcome the workflow finalized with. A missing
// root closes the finalizer as orphaned and returns missing_root. A root the
// control dispatcher quarantined after resolveFinalizeOutcome read it refuses
// a pass (errRootQuarantined): the workflow finalizes failed instead, and the
// root's diagnosis is stamped on its still-open source here. The finalizer
// closes last, so a stamp that fails leaves it open, and the retry reads the
// quarantine up front and takes the fail branch.
func completeWorkflowRoot(store beads.GraphStore, finalizer beads.Bead, rootID, outcome string, opts ProcessOptions) (string, error) {
	err := closeWorkflowRoot(store, rootID, outcome)
	switch {
	case err == nil:
		return outcome, nil
	case errors.Is(err, beads.ErrNotFound):
		if closeErr := setOutcomeAndClose(store, finalizer.ID, beadmeta.OutcomeMissingRoot); closeErr != nil {
			return "", fmt.Errorf("%s: closing orphaned finalizer (root %s missing): %w", finalizer.ID, rootID, closeErr)
		}
		return beadmeta.OutcomeMissingRoot, nil
	case errors.Is(err, errRootQuarantined):
		opts.tracef("workflow-finalize bead=%s root=%s pass_refused reason=control_quarantined", finalizer.ID, rootID)
		// Read the root live: the quarantine landed after the finalizer's
		// root view was read. A missing root is a no-op stamp.
		root, getErr := store.Get(rootID)
		if getErr != nil && !errors.Is(getErr, beads.ErrNotFound) {
			return "", fmt.Errorf("%s: marking failed source bead: loading root for failure annotation: %w", rootID, getErr)
		}
		if err := annotateSourceBeadFailure(store, root, resolveFinalizeFailureDiagnostics(store, finalizer, opts), opts); err != nil {
			return "", fmt.Errorf("%s: marking failed source bead: %w", rootID, err)
		}
		return beadmeta.OutcomeFail, nil
	default:
		return "", fmt.Errorf("%s: completing workflow head: %w", rootID, err)
	}
}

// finalizeRoot returns the workflow root a finalizer settles: from the
// invocation's root view when resolving the outcome already read it, otherwise
// read here. A missing root is reported as not found, for the finalizer's own
// missing-root path to handle.
func finalizeRoot(store beads.GraphStore, rootID string, opts ProcessOptions) (beads.Bead, bool, error) {
	if members, ok := rootViewAll(opts, rootID); ok {
		for _, member := range members {
			if member.ID == rootID {
				return member, true, nil
			}
		}
	}
	root, err := store.Get(rootID)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			return beads.Bead{}, false, nil
		}
		return beads.Bead{}, false, err
	}
	return root, true, nil
}

// workflowCanceled reports whether a workflow root was canceled: it carries
// the cancel itself (rootCanceled), or it is a drain item workflow nested
// under a run that does (molecule.StoppedWorkflowAncestor). A root that is not
// a drain item costs no read.
func workflowCanceled(store beads.MoleculeTarget, root beads.Bead) (bool, error) {
	if rootCanceled(root) {
		return true, nil
	}
	stop, err := molecule.StoppedWorkflowAncestor(store, root)
	if err != nil {
		return false, err
	}
	return stop.Canceled, nil
}

func preflightSourceBeadChain(rootStore beads.GraphStore, rootID string, opts ProcessOptions) error {
	return walkSourceBeadChain(rootStore, rootID, opts, false)
}

// closeSourceBeadChain walks gc.source_bead_id / gc.source_store_ref upward
// from the just-finalized workflow root and closes every parent source bead
// in its native store. A missing resolver for a cross-store ref, a deleted
// parent, or a cycle stops the walk as a traced no-op. The walk also stops
// after the first source whose closed work outcome withholds dependents
// (gc.work_outcome=blocked): that source is closed or left closed, and its
// parents stay open, because blocked work did not complete them.
// Resolver, store read, and close failures are returned so the finalizer stays
// open for retry. This is what makes "Adopt PR" city-scope source beads
// disappear from the human-visible queue once the rig-scope workflow merges.
func closeSourceBeadChain(rootStore beads.GraphStore, rootID string, opts ProcessOptions) error {
	return walkSourceBeadChain(rootStore, rootID, opts, true)
}

// annotateSourceBeadFailure stamps failure diagnostics onto the domain parent
// of a failed workflow (the first gc.source_bead_id hop from the root),
// resolving a cross-store gc.source_store_ref via opts.ResolveStoreRef. It
// leaves the parent OPEN and redispatchable — no close, no gc.outcome. A
// cross-store ref with no resolver fails LOUD rather than silently narrowing:
// the parent would otherwise never learn its DAG failed. An empty ref
// (same-store parent), a missing root (the zero root; the finalizer passes the
// root it already read), or a deleted parent is a traced no-op.
// The stamp must be the complete set of failure keys (see failureStamp); the
// pass path's propagateSourceBeadTerminalMetadata is the other half of that
// contract and clears the same set as it closes the parent.
func annotateSourceBeadFailure(rootStore beads.GraphStore, root beads.Bead, failure map[string]string, opts ProcessOptions) error {
	if root.ID == "" {
		return nil // missing root
	}
	rootID := root.ID
	parentID := strings.TrimSpace(root.Metadata[beadmeta.SourceBeadIDMetadataKey])
	if parentID == "" {
		opts.tracef("annotate-source-failure root=%s stop reason=no_source", rootID)
		return nil
	}
	ref := strings.TrimSpace(root.Metadata[sourceworkflow.SourceStoreRefMetadataKey])
	// The parent may live in any scope store opts.ResolveStoreRef names, so the
	// walk holds raw stores; T7's by-id owner (ResidentStore) types it.
	parentStore := rootStore.Store
	if ref != "" {
		if opts.ResolveStoreRef == nil {
			return fmt.Errorf("annotate-source-failure root=%s: cannot mark cross-store source bead %s (ref %s): no store-ref resolver provided", rootID, parentID, sourceChainStoreLabel(ref))
		}
		resolved, err := opts.ResolveStoreRef(ref)
		if err != nil {
			return fmt.Errorf("resolving source store %q: %w", ref, err)
		}
		if resolved == nil {
			return fmt.Errorf("resolving source store %q: nil store", ref)
		}
		parentStore = resolved
	}
	apply := func() error {
		if _, err := parentStore.Get(parentID); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				opts.tracef("annotate-source-failure root=%s stop reason=deleted_parent source=%s ref=%s", rootID, parentID, sourceChainStoreLabel(ref))
				return nil
			}
			return fmt.Errorf("getting source bead %s in %s: %w", parentID, sourceChainStoreLabel(ref), err)
		}
		return parentStore.SetMetadataBatch(parentID, failure)
	}
	if opts.SourceWorkflowLock != nil {
		return opts.SourceWorkflowLock(ref, parentID, apply)
	}
	return apply()
}

func walkSourceBeadChain(rootStore beads.GraphStore, rootID string, opts ProcessOptions, mutate bool) error {
	// The chain crosses into whatever scope store each source ref resolves to,
	// so the walk holds raw stores from the root's own store on; T7's by-id
	// owner (ResidentStore) types it.
	currentStore := rootStore.Store
	currentID := rootID
	currentRef := ""
	excludeRootSourceRef := ""
	resolvedStores := make(map[string]beads.Store)
	visited := make(map[string]bool)
	for hop := 0; hop < maxSourceChainHops; hop++ {
		current, err := currentStore.Get(currentID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				opts.tracef("close-source-chain root=%s stop reason=deleted_current at_id=%s ref=%s", rootID, currentID, sourceChainStoreLabel(currentRef))
				return nil
			}
			return fmt.Errorf("getting source chain bead %s in %s: %w", currentID, sourceChainStoreLabel(currentRef), err)
		}
		if currentID == rootID && currentRef == "" {
			excludeRootSourceRef = strings.TrimSpace(current.Metadata[sourceworkflow.SourceStoreRefMetadataKey])
		}
		nextID := strings.TrimSpace(current.Metadata[beadmeta.SourceBeadIDMetadataKey])
		if nextID == "" {
			opts.tracef("close-source-chain root=%s stop reason=no_source at_id=%s ref=%s", rootID, currentID, sourceChainStoreLabel(currentRef))
			return nil
		}
		nextRef := strings.TrimSpace(current.Metadata[sourceworkflow.SourceStoreRefMetadataKey])
		effectiveRef := currentRef
		nextStore := currentStore
		if nextRef != "" {
			effectiveRef = nextRef
			if opts.ResolveStoreRef == nil {
				opts.tracef("close-source-chain root=%s stop reason=missing_resolver source=%s ref=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef))
				return nil
			}
			resolved, ok := resolvedStores[nextRef]
			if !ok {
				resolvedStore, err := opts.ResolveStoreRef(nextRef)
				if err != nil {
					return fmt.Errorf("resolving source store %q: %w", nextRef, err)
				}
				if resolvedStore == nil {
					return fmt.Errorf("resolving source store %q: nil store", nextRef)
				}
				resolved = resolvedStore
				resolvedStores[nextRef] = resolvedStore
			}
			nextStore = resolved
		}
		key := sourceChainKey(effectiveRef, nextID)
		if visited[key] {
			opts.tracef("close-source-chain root=%s stop reason=cycle source=%s ref=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef))
			return nil
		}
		visited[key] = true

		var stopWalk bool
		loadAndClose := func() error {
			loaded, err := nextStore.Get(nextID)
			if err != nil {
				if errors.Is(err, beads.ErrNotFound) {
					opts.tracef("close-source-chain root=%s stop reason=deleted_parent source=%s ref=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef))
					stopWalk = true
					return nil
				}
				return fmt.Errorf("getting source bead %s in %s: %w", nextID, sourceChainStoreLabel(effectiveRef), err)
			}
			liveRoots, err := listLiveSourceWorkflowRoots(nextStore, nextID, effectiveRef, rootID, excludeRootSourceRef, opts)
			if err != nil {
				return fmt.Errorf("listing live workflows for source bead %s in %s: %w", nextID, sourceChainStoreLabel(effectiveRef), err)
			}
			if len(liveRoots) > 0 {
				opts.tracef("close-source-chain root=%s stop reason=live_child_workflow source=%s ref=%s live_roots=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef), sourceChainRootIDs(liveRoots))
				stopWalk = true
				return nil
			}
			if mutate {
				if err := propagateSourceBeadTerminalMetadata(nextStore, loaded, current.Metadata); err != nil {
					return fmt.Errorf("propagating source bead metadata %s in %s: %w", nextID, sourceChainStoreLabel(effectiveRef), err)
				}
				if loaded.Status == "closed" {
					opts.tracef("close-source-chain root=%s skip reason=already_closed source=%s ref=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef))
				} else {
					if err := closeSourceBeadPreservingOutcome(nextStore, loaded); err != nil {
						return fmt.Errorf("closing source bead %s in %s: %w", nextID, sourceChainStoreLabel(effectiveRef), err)
					}
					opts.tracef("close-source-chain root=%s closed source=%s ref=%s preserved_outcome=%t", rootID, nextID, sourceChainStoreLabel(effectiveRef), strings.TrimSpace(loaded.Metadata[beadmeta.OutcomeMetadataKey]) != "")
				}
			}
			if sourceHoldsChain(loaded) {
				opts.tracef("close-source-chain root=%s stop reason=blocked_source source=%s ref=%s", rootID, nextID, sourceChainStoreLabel(effectiveRef))
				stopWalk = true
			}
			return nil
		}
		if mutate && opts.SourceWorkflowLock != nil {
			if err := opts.SourceWorkflowLock(effectiveRef, nextID, loadAndClose); err != nil {
				return fmt.Errorf("locking source bead %s in %s: %w", nextID, sourceChainStoreLabel(effectiveRef), err)
			}
		} else if err := loadAndClose(); err != nil {
			return err
		}
		if stopWalk {
			return nil
		}
		currentStore = nextStore
		currentID = nextID
		currentRef = effectiveRef
	}
	err := fmt.Errorf("source chain depth limit reached after %d hops", maxSourceChainHops)
	opts.tracef("close-source-chain root=%s stop reason=depth_limit max_hops=%d", rootID, maxSourceChainHops)
	return err
}

func listLiveSourceWorkflowRoots(fallbackStore beads.Store, sourceBeadID, sourceStoreRef, excludeRootID, excludeRootSourceRef string, opts ProcessOptions) ([]beads.Bead, error) {
	stores, err := sourceWorkflowStoresForLiveRootScan(fallbackStore, sourceStoreRef, opts)
	if err != nil {
		return nil, err
	}
	roots := make([]beads.Bead, 0)
	seenRoots := make(map[string]struct{}, len(stores))
	visitedSources := make(map[string]struct{})
	var collect func(string, string) error
	collect = func(currentSourceID, currentSourceStoreRef string) error {
		currentSourceID = strings.TrimSpace(currentSourceID)
		if currentSourceID == "" {
			return nil
		}
		for i, info := range stores {
			if info.Store == nil {
				continue
			}
			rootStoreRef := strings.TrimSpace(info.StoreRef)
			sourceVisitKey := sourceWorkflowScanKey(rootStoreRef, currentSourceStoreRef, currentSourceID, i)
			if _, ok := visitedSources[sourceVisitKey]; ok {
				continue
			}
			visitedSources[sourceVisitKey] = struct{}{}
			// info.Store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
			matches, err := sourceworkflow.ListLiveRoots(beads.GraphMolecule(beads.GraphStore{Store: info.Store}), currentSourceID, currentSourceStoreRef, rootStoreRef)
			if err != nil {
				return fmt.Errorf("listing live workflows in %s: %w", sourceChainStoreLabel(rootStoreRef), err)
			}
			matches = withoutSourceWorkflowRoot(matches, excludeRootID, excludeRootSourceRef)
			for _, root := range matches {
				rootKey := sourceWorkflowRootKey(rootStoreRef, root.ID, i)
				if _, ok := seenRoots[rootKey]; ok {
					continue
				}
				seenRoots[rootKey] = struct{}{}
				roots = append(roots, root)
			}
			children, err := sourceWorkflowChildSources(info.Store, currentSourceID, currentSourceStoreRef, rootStoreRef)
			if err != nil {
				return fmt.Errorf("listing source workflow children in %s: %w", sourceChainStoreLabel(rootStoreRef), err)
			}
			for _, child := range children {
				if err := collect(child.ID, rootStoreRef); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := collect(sourceBeadID, sourceStoreRef); err != nil {
		return nil, err
	}
	return roots, nil
}

func sourceWorkflowStoresForLiveRootScan(fallbackStore beads.Store, sourceStoreRef string, opts ProcessOptions) ([]SourceWorkflowStore, error) {
	if opts.SourceWorkflowStores == nil {
		return []SourceWorkflowStore{{Store: fallbackStore, StoreRef: strings.TrimSpace(sourceStoreRef)}}, nil
	}
	stores, err := opts.SourceWorkflowStores()
	if err != nil {
		return nil, err
	}
	scanned := make([]SourceWorkflowStore, 0, len(stores))
	for _, info := range stores {
		if info.Store == nil {
			continue
		}
		info.StoreRef = strings.TrimSpace(info.StoreRef)
		scanned = append(scanned, info)
	}
	if len(scanned) == 0 {
		return []SourceWorkflowStore{{Store: fallbackStore, StoreRef: strings.TrimSpace(sourceStoreRef)}}, nil
	}
	return scanned, nil
}

func sourceWorkflowChildSources(store beads.Store, sourceBeadID, sourceStoreRef, rootStoreRef string) ([]beads.Bead, error) {
	sourceBeadID = strings.TrimSpace(sourceBeadID)
	if store == nil || sourceBeadID == "" {
		return nil, nil
	}
	candidates, err := beads.LiveFor(store).List(beads.ListQuery{
		IncludeClosed: true,
		Metadata: map[string]string{
			beadmeta.SourceBeadIDMetadataKey: sourceBeadID,
		},
	})
	if err != nil {
		return nil, err
	}
	children := make([]beads.Bead, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.ID == "" || sourceworkflow.IsWorkflowRoot(candidate) {
			continue
		}
		if !sourceworkflow.WorkflowMatchesSource(candidate, sourceBeadID, sourceStoreRef, rootStoreRef) {
			continue
		}
		children = append(children, candidate)
	}
	return children, nil
}

func sourceWorkflowScanKey(rootStoreRef, sourceStoreRef, sourceBeadID string, storeIndex int) string {
	keyScope := strings.TrimSpace(rootStoreRef)
	if keyScope == "" {
		keyScope = fmt.Sprintf("store#%d", storeIndex)
	}
	return keyScope + "\x00" + strings.TrimSpace(sourceStoreRef) + "\x00" + strings.TrimSpace(sourceBeadID)
}

func sourceWorkflowRootKey(rootStoreRef, rootID string, storeIndex int) string {
	keyScope := strings.TrimSpace(rootStoreRef)
	if keyScope == "" {
		keyScope = fmt.Sprintf("store#%d", storeIndex)
	}
	return keyScope + "\x00" + strings.TrimSpace(rootID)
}

func withoutSourceWorkflowRoot(roots []beads.Bead, rootID, rootSourceStoreRef string) []beads.Bead {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" || len(roots) == 0 {
		return roots
	}
	rootSourceStoreRef = strings.TrimSpace(rootSourceStoreRef)
	out := roots[:0]
	for _, root := range roots {
		if root.ID != rootID {
			out = append(out, root)
			continue
		}
		// Legacy roots may not have gc.source_store_ref. In that case the
		// exclusion is ID-only and relies on bead IDs being unique across scanned
		// stores; modern roots use the source-store ref check below.
		if rootSourceStoreRef != "" && strings.TrimSpace(root.Metadata[sourceworkflow.SourceStoreRefMetadataKey]) != rootSourceStoreRef {
			out = append(out, root)
		}
	}
	return out
}

func sourceChainKey(storeRef, beadID string) string {
	// Upward finalize walks only need the parent store and source bead. The
	// downward delete-source walk also keys by querying root store because it
	// recursively fans out across every source-workflow store.
	return strings.TrimSpace(storeRef) + "\x00" + strings.TrimSpace(beadID)
}

func sourceChainStoreLabel(storeRef string) string {
	storeRef = strings.TrimSpace(storeRef)
	if storeRef == "" {
		return "current store"
	}
	return storeRef
}

func sourceChainRootIDs(roots []beads.Bead) string {
	ids := make([]string, 0, len(roots))
	for _, root := range roots {
		if root.ID != "" {
			ids = append(ids, root.ID)
		}
	}
	sort.Strings(ids)
	return strings.Join(ids, ",")
}

// sourceHoldsChain reports whether a source bead, once closed, keeps the
// source chain above it open: the readiness rule that withholds a closed
// blocked bead's dependents (beads.DependencySatisfied) withholds its
// parents too.
func sourceHoldsChain(source beads.Bead) bool {
	return !beads.DependencySatisfied("closed", beads.ReadinessWorkOutcome(source.Metadata))
}

func closeSourceBeadPreservingOutcome(store beads.Store, bead beads.Bead) error {
	status := "closed"
	opts := beads.UpdateOpts{Status: &status}
	if strings.TrimSpace(bead.Metadata[beadmeta.OutcomeMetadataKey]) == "" {
		opts.Metadata = map[string]string{beadmeta.OutcomeMetadataKey: beadmeta.OutcomePass}
	}
	return store.Update(bead.ID, opts)
}

// propagateSourceBeadTerminalMetadata carries the finished workflow's domain
// (non-gc) metadata down to a source bead on the PASS path, and clears any
// failure stamp an earlier failed DAG left on that same parent. Source beads
// outlive the DAGs launched from them, so a parent about to close
// gc.outcome=pass must not still advertise the failure it just superseded —
// that reads as "passed, because postcondition_failed". A parent with nothing
// to clear and no domain metadata to carry stays a pure no-op.
func propagateSourceBeadTerminalMetadata(store beads.Store, target beads.Bead, metadata map[string]string) error {
	batch := make(map[string]string)
	copyNonGCMetadata(batch, metadata)
	if hasFailureStamp(target) {
		for key, value := range clearedFailureStamp() {
			batch[key] = value
		}
	}
	if len(batch) == 0 {
		return nil
	}
	return store.SetMetadataBatch(target.ID, batch)
}

// recordWorkflowFinalizeError stamps the finalize failure on the finalizer bead
// and returns err for the caller to propagate.
//
// The stamp is skipped when it would rewrite the value already on the bead. A
// pending finalize (a removed rig, a store that will not open) re-reports the
// same reason on every sweep for as long as the drift lasts, and the write is
// not free: it is a store round-trip plus an event-log row per sweep, on the
// bead whose retry cadence the pending disposition deliberately keeps at the
// serve loop's floor until it goes quiet.
func recordWorkflowFinalizeError(store beads.GraphStore, finalizer beads.Bead, err error) error {
	if err == nil {
		return nil
	}
	reason := strings.TrimSpace(err.Error())
	if len(reason) > maxWorkflowFinalizeErrorMetadata {
		reason = truncateWorkflowFinalizeErrorMetadata(reason)
	}
	if strings.TrimSpace(finalizer.Metadata[workflowFinalizeErrorMetadataKey]) == reason {
		return err
	}
	if setErr := store.SetMetadata(finalizer.ID, workflowFinalizeErrorMetadataKey, reason); setErr != nil {
		return errors.Join(err, fmt.Errorf("recording workflow finalize error on %s: %w", finalizer.ID, setErr))
	}
	return err
}

// finalizerCompletionMetadata is the metadata a finalizer carries into its own
// successful close.
//
// Beyond the outcome it drops the failure it recorded on the way here. Nothing
// cleared that before, so a finalizer that recorded a store error and then
// succeeded closed gc.outcome=pass while still advertising the error —
// readable as "this finalize is broken" long after it was not. The pending
// disposition turns record-then-heal from an edge case into a designed-for
// lifecycle, and the codebase's own whole-value-stamp principle
// (propagateSourceBeadTerminalMetadata clears the failure stamps on pass) says
// a terminal success must not leave the failure it superseded standing beside
// it. The pending budget rides along for the same reason.
//
// Each key is added only when the bead actually carries it, so the ordinary
// never-failed finalize closes with exactly the one-key update it always did.
func finalizerCompletionMetadata(finalizer beads.Bead) map[string]string {
	return controlCompletionMetadata(finalizer, beadmeta.OutcomePass, workflowFinalizeErrorMetadataKey)
}

// controlCompletionMetadata is the metadata a control bead carries into its own
// close: the outcome, plus an empty value for every gc.control_pending_* key
// (and each of extraKeys) the bead actually carries. A control bead that
// pended on drift, escalated and then recovered must not close still
// advertising the stall it recovered from. Keys the bead does not carry are
// left out so an ordinary close stays a one-key update.
func controlCompletionMetadata(bead beads.Bead, outcome string, extraKeys ...string) map[string]string {
	metadata := map[string]string{beadmeta.OutcomeMetadataKey: outcome}
	keys := append([]string{
		beadmeta.ControlPendingReasonMetadataKey,
		beadmeta.ControlPendingCountMetadataKey,
		beadmeta.ControlPendingFirstSeenMetadataKey,
		beadmeta.ControlPendingStalledMetadataKey,
	}, extraKeys...)
	for _, key := range keys {
		if strings.TrimSpace(bead.Metadata[key]) != "" {
			metadata[key] = ""
		}
	}
	return metadata
}

func truncateWorkflowFinalizeErrorMetadata(reason string) string {
	limit := maxWorkflowFinalizeErrorMetadata
	if len(reason) <= limit {
		return reason
	}
	for limit > 0 && !utf8.ValidString(reason[:limit]) {
		limit--
	}
	return reason[:limit]
}

func reconcileTerminalScopedMember(store beads.GraphStore, bead beads.Bead) (ControlResult, error) {
	return reconcileTerminalScopedMemberWithOptions(store, bead, ProcessOptions{})
}

func reconcileTerminalScopedMemberWithOptions(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	return reconcileScopeForTerminalMember(store, bead, opts, scopeMemberClosed)
}

// resolveBlockingSubjectID returns the step a ralph or retry control
// evaluates: its first blocker within its own workflow root (see
// controlSubjectBlockers).
func resolveBlockingSubjectID(store beads.GraphStore, control beads.Bead) (string, error) {
	blockers, err := controlSubjectBlockers(store, control)
	if err != nil {
		return "", err
	}
	if len(blockers) == 0 {
		return "", fmt.Errorf("no blocking dependency")
	}
	return blockers[0].ID, nil
}

// resolveScopeCheckSubjectID returns the step a scope-check finalizes. A
// scope-check for an on_complete source blocks on both the source and its
// <source>-fanout control; the fanout edge is a readiness gate only, so the
// subject is the first same-root blocker that is not a fanout control,
// independent of dependency order.
func resolveScopeCheckSubjectID(store beads.GraphStore, control beads.Bead) (string, error) {
	blockers, err := controlSubjectBlockers(store, control)
	if err != nil {
		return "", err
	}
	switch len(blockers) {
	case 0:
		return "", fmt.Errorf("no blocking dependency")
	case 1:
		return blockers[0].ID, nil
	}
	ids := make([]string, 0, len(blockers))
	for _, blocker := range blockers {
		if blocker.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindFanout {
			ids = append(ids, blocker.ID)
			continue
		}
		return blocker.ID, nil
	}
	return "", fmt.Errorf("no non-fanout blocking dependency among %v", ids)
}

// controlSubjectBlockers returns the beads a control blocks on that can be its
// subject, in dependency order. A control's subject is a step of its own
// workflow, but a control can also block on beads of another workflow: a drain
// item instantiated behind a predecessor member blocks every one of its steps
// on that member's item root (drainWorkflowExternalDeps). Such an edge is a
// readiness gate only; taking it as the subject would finalize the control
// against another workflow's outcome. So when the control names its root and
// more than one blocker exists, only blockers stamped with that same root
// qualify. A single blocker is the subject without a read, and a control whose
// blockers carry no same-root stamp keeps every blocker, as before.
func controlSubjectBlockers(store beads.GraphStore, control beads.Bead) ([]beads.Bead, error) {
	deps, err := store.DepList(control.ID, "down")
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, dep := range deps {
		if dep.Type == "blocks" {
			ids = append(ids, dep.DependsOnID)
		}
	}
	if len(ids) == 1 {
		return []beads.Bead{{ID: ids[0]}}, nil
	}
	all := make([]beads.Bead, 0, len(ids))
	for _, id := range ids {
		blocker, err := store.Get(id)
		if err != nil {
			return nil, fmt.Errorf("loading blocker %s: %w", id, err)
		}
		all = append(all, blocker)
	}
	rootID := strings.TrimSpace(control.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		return all, nil
	}
	sameRoot := make([]beads.Bead, 0, len(all))
	for _, blocker := range all {
		if strings.TrimSpace(blocker.Metadata[beadmeta.RootBeadIDMetadataKey]) == rootID {
			sameRoot = append(sameRoot, blocker)
		}
	}
	if len(sameRoot) == 0 {
		return all, nil
	}
	return sameRoot, nil
}

func resolveScopeBody(store beads.GraphStore, rootID, scopeRef, traceID string, opts ProcessOptions) (beads.Bead, error) {
	ctx := opts.Context
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	for attempt := 1; attempt <= scopeBodyResolveAttempts; attempt++ {
		var bead beads.Bead
		var err error
		if all, ok := rootViewAll(opts, rootID); ok && attempt == 1 {
			// The first look is answered from the root's members the
			// invocation already read; the retries wait for a body that is not
			// there yet, so they read live.
			bead, err = resolveScopeBodyFromMembers(all, rootID, scopeRef)
		} else {
			bead, err = resolveScopeBodyOnce(store, rootID, scopeRef)
		}
		if err == nil {
			opts.tracef("scope-check bead=%s resolve-body attempt=%d root=%s scope=%s result=ok body=%s", traceID, attempt, rootID, scopeRef, bead.ID)
			return bead, nil
		}
		if !errors.Is(err, errScopeBodyMissing) {
			opts.tracef("scope-check bead=%s resolve-body attempt=%d root=%s scope=%s result=error err=%v", traceID, attempt, rootID, scopeRef, err)
			return bead, err
		}
		opts.tracef("scope-check bead=%s resolve-body attempt=%d root=%s scope=%s result=retry reason=missing_body err=%v", traceID, attempt, rootID, scopeRef, err)
		lastErr = err
		if attempt < scopeBodyResolveAttempts {
			timer := time.NewTimer(scopeBodyResolveRetryDelay)
			select {
			case <-ctx.Done():
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				return beads.Bead{}, ctx.Err()
			case <-timer.C:
			}
		}
	}
	opts.tracef("scope-check bead=%s resolve-body attempts=%d root=%s scope=%s result=exhausted err=%v", traceID, scopeBodyResolveAttempts, rootID, scopeRef, lastErr)
	return beads.Bead{}, lastErr
}

func resolveScopeBodyFromMembers(all []beads.Bead, rootID, scopeRef string) (beads.Bead, error) {
	if bead, ok := viewScopeBody(all, rootID, scopeRef); ok {
		return bead, nil
	}
	return beads.Bead{}, fmt.Errorf("%w: scope %q not found under root %s", errScopeBodyMissing, scopeRef, rootID)
}

func resolveScopeBodyOnce(store beads.GraphStore, rootID, scopeRef string) (beads.Bead, error) {
	if bead, ok, err := resolveScopeBodyByRole(store, rootID, scopeRef, false); err != nil {
		return beads.Bead{}, err
	} else if ok {
		return bead, nil
	}
	if bead, ok, err := resolveScopeBodyByRole(store, rootID, scopeRef, true); err != nil {
		return beads.Bead{}, err
	} else if ok {
		return bead, nil
	}
	all, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return beads.Bead{}, err
	}
	if bead, ok := findScopeBody(all, rootID, scopeRef); ok {
		return bead, nil
	}
	return beads.Bead{}, fmt.Errorf("%w: scope %q not found under root %s", errScopeBodyMissing, scopeRef, rootID)
}

func resolveScopeBodyByRole(store beads.GraphStore, rootID, scopeRef string, includeClosed bool) (beads.Bead, bool, error) {
	matches, err := beads.LiveFor(store).List(beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.RootBeadIDMetadataKey: rootID,
			beadmeta.KindMetadataKey:       beadmeta.KindScope,
			beadmeta.ScopeRoleMetadataKey:  beadmeta.ScopeRoleBody,
		},
		IncludeClosed: includeClosed,
	})
	if err != nil {
		return beads.Bead{}, false, err
	}
	for _, bead := range matches {
		if matchesScopeRef(bead, scopeRef) {
			return bead, true, nil
		}
	}
	return beads.Bead{}, false, nil
}

func canSkipScopeMemberWithDeps(deps []beads.Dep, pending map[string]beads.Bead) bool {
	for _, dep := range deps {
		if dep.Type != "blocks" {
			continue
		}
		if _, blocked := pending[dep.DependsOnID]; blocked {
			return false
		}
	}
	return true
}

type scopeSkipDepBatchLister interface {
	DepListBatch(ids []string) (map[string][]beads.Dep, error)
}

func loadDownDepsForScopeSkip(store beads.GraphStore, ids []string) (map[string][]beads.Dep, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if batch, ok := beads.As[scopeSkipDepBatchLister](store); ok {
		deps, err := batch.DepListBatch(ids)
		// A wrapper forwards this method so the capability is not silently lost, so a
		// capability miss arrives as this sentinel: fall back to the per-anchor reads.
		if !errors.Is(err, beads.ErrDepListBatchUnsupported) {
			if err != nil {
				return nil, fmt.Errorf("batch listing scope skip deps: %w", err)
			}
			if deps == nil {
				deps = make(map[string][]beads.Dep, len(ids))
			}
			return deps, nil
		}
	}
	depsByID := make(map[string][]beads.Dep, len(ids))
	for _, id := range ids {
		deps, err := store.DepList(id, "down")
		if err != nil {
			return nil, fmt.Errorf("listing deps for scope skip bead %q: %w", id, err)
		}
		depsByID[id] = deps
	}
	return depsByID, nil
}

// skipScopeMembers closes the given scope members as skipped.
//
// It closes rather than updates, and that is load-bearing. Two blockers are
// legitimately still open when this runs, both by design: the control driving
// the abort, which skipOpenScopeMembers excludes from the pending set and whose
// close the caller owns, and a failed subject's own scope-check, which
// preserveScopeCheckForSubject keeps open as the idempotent replay path. Real bd
// refuses an unforced "update --status closed" on a bead with an open blocker
// (beads #5206), so the update path could not close either shape — that was
// ga-4ote2. Reordering does not help, because the preserved control must stay
// open.
//
// CloseAll emits "bd close --force" (bdCloseArgs, bdstore.go), which is bd's
// escape hatch for closes that do not assert completion — and a skip is exactly
// that: this work will never run, as opposed to this work finished. CloseAll
// also writes the metadata before closing (setMetadataBatchAll), so
// gc.outcome=skipped survives, and it is on the Store interface, so every store
// takes the same path with no capability probing.
func skipScopeMembers(store beads.GraphStore, ids []string) (int, error) {
	closed, err := store.CloseAll(ids, map[string]string{
		beadmeta.OutcomeMetadataKey: beadmeta.OutcomeSkipped,
		"close_reason":              scopeAbortSkippedCloseReason,
	})
	if err != nil {
		return closed, fmt.Errorf("closing skipped scope beads %v: %w", ids, err)
	}
	return closed, nil
}

func sortedPendingIDs(pending map[string]beads.Bead) []string {
	ids := make([]string, 0, len(pending))
	for id := range pending {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

func isLogicalDescendant(logical, candidate beads.Bead) bool {
	if logical.ID == "" || candidate.ID == "" || logical.ID == candidate.ID {
		return false
	}
	if candidate.Metadata[beadmeta.LogicalBeadIDMetadataKey] == logical.ID {
		return true
	}
	for _, prefix := range []string{".run.", ".eval.", ".check.", ".iteration.", ".attempt."} {
		if strings.HasPrefix(candidate.ID, logical.ID+prefix) {
			return true
		}
	}
	logicalRef := strings.TrimSpace(logical.Metadata[beadmeta.StepRefMetadataKey])
	if logicalRef == "" {
		logicalRef = strings.TrimSpace(logical.Ref)
	}
	if logicalRef == "" {
		return false
	}
	candidateRef := strings.TrimSpace(candidate.Metadata[beadmeta.StepRefMetadataKey])
	if candidateRef == "" {
		candidateRef = strings.TrimSpace(candidate.Ref)
	}
	for _, prefix := range []string{".run.", ".eval.", ".check.", ".iteration.", ".attempt."} {
		if strings.HasPrefix(candidateRef, logicalRef+prefix) {
			return true
		}
	}
	if logicalStepID := strings.TrimSpace(logical.Metadata[beadmeta.StepIDMetadataKey]); logicalStepID != "" {
		if strings.TrimSpace(candidate.Metadata[beadmeta.RalphStepIDMetadataKey]) == logicalStepID {
			return true
		}
	}
	return false
}

func findScopeBody(all []beads.Bead, rootID, scopeRef string) (beads.Bead, bool) {
	for _, bead := range all {
		if bead.Metadata[beadmeta.RootBeadIDMetadataKey] != rootID {
			continue
		}
		if bead.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindScope {
			continue
		}
		if matchesScopeRef(bead, scopeRef) {
			return bead, true
		}
	}
	return beads.Bead{}, false
}

func setOutcomeAndClose(store beads.GraphStore, beadID, outcome string) error {
	return updateMetadataAndClose(store, beadID, map[string]string{beadmeta.OutcomeMetadataKey: outcome})
}

// closeWorkflowRoot is setOutcomeAndClose for the workflow root a finalizer
// settles: it never merges pass over a control-quarantined root, which is
// already closed and whose fail is the record (ga-3wlbcj). It re-reads the root
// because a quarantine can land after resolveFinalizeOutcome looked, and tests
// it with that read's predicate (isControlQuarantined, no gc.kind check), so
// the two cannot disagree about one root. The refusal is an error
// (errRootQuarantined), not a silent no-op, so a caller holding a stale pass
// learns the workflow failed; a read that cannot rule the quarantine out fails
// the close too. Only the finalizer closes a root, so the guard lives here
// rather than in setOutcomeAndClose, where it would cost every control and spec
// close a read (call_budget_test.go) and reach retry and ralph logical beads,
// which keep their own terminal semantics.
func closeWorkflowRoot(store beads.GraphStore, rootID, outcome string) error {
	if outcome == beadmeta.OutcomePass {
		current, err := store.Get(rootID)
		if err != nil && !errors.Is(err, beads.ErrNotFound) {
			return fmt.Errorf("checking %s for control quarantine: %w", rootID, err)
		}
		if err == nil && isControlQuarantined(current) {
			return fmt.Errorf("%w: refusing pass on %s", errRootQuarantined, rootID)
		}
	}
	return setOutcomeAndClose(store, rootID, outcome)
}

// stampWorkDirReleasedAt best-effort-marks a workflow root's work directory as
// voluntarily released once its workflow finalizes with a Pass outcome. root is
// the bead processWorkflowFinalize already loaded, so the stamp adds no read. This
// is a non-authoritative optimization hint only — the borrow-veto reaper scan
// remains the authoritative check before any worktree is reclaimed — so a
// write failure here is traced and swallowed rather than propagated; it must
// never abort finalize.
func stampWorkDirReleasedAt(store beads.GraphStore, rootID string, root beads.Bead, opts ProcessOptions) {
	if strings.TrimSpace(root.Metadata[beadmeta.WorkDirMetadataKey]) == "" {
		return
	}
	if err := store.SetMetadata(rootID, beadmeta.WorkDirReleasedAtMetadataKey, time.Now().Format(time.RFC3339)); err != nil {
		opts.tracef("workflow-finalize root=%s work-dir-released-at-set-err=%v", rootID, err)
	}
}

// ReconcileClosedScopeMember re-reads a just-closed bead and delegates to
// scope reconciliation. Callers invoke it immediately after
// setOutcomeAndClose, so this relies on the store being read-after-write
// consistent (true for MemStore today). If a future store becomes eventually
// consistent, pass the in-memory closed bead directly instead of re-reading.
func ReconcileClosedScopeMember(store beads.GraphStore, beadID string) (ControlResult, error) {
	return reconcileClosedScopeMember(store, beadID)
}

func reconcileClosedScopeMember(store beads.GraphStore, beadID string) (ControlResult, error) {
	return reconcileClosedScopeMemberWithOptions(store, beadID, ProcessOptions{})
}

func reconcileClosedScopeMemberWithOptions(store beads.GraphStore, beadID string, opts ProcessOptions) (ControlResult, error) {
	closedBead, err := store.Get(beadID)
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: reloading closed scoped member: %w", beadID, err)
	}
	if closedBead.Status != "closed" {
		return ControlResult{}, nil
	}
	return reconcileTerminalScopedMemberWithOptions(store, closedBead, opts)
}

func matchesScopeRef(bead beads.Bead, scopeRef string) bool {
	if scopeRef == "" {
		return false
	}
	if bead.Metadata[beadmeta.ScopeRefMetadataKey] == scopeRef {
		return true
	}
	stepRef := bead.Metadata[beadmeta.StepRefMetadataKey]
	return stepRef == scopeRef || strings.HasSuffix(stepRef, "."+scopeRef)
}

func resolveFinalizeOutcome(store beads.GraphStore, finalizer beads.Bead, opts ProcessOptions) (string, error) {
	outcome, err := resolveBlockedOutcome(store, finalizer.ID)
	if err != nil {
		return "", err
	}
	rootID := strings.TrimSpace(finalizer.Metadata[beadmeta.RootBeadIDMetadataKey])
	if outcome == beadmeta.OutcomePass && rootID != "" {
		_, failed, err := terminalAbortScopeFailureMember(store, rootID, finalizer.ID, opts)
		if err != nil {
			return "", err
		}
		if failed {
			outcome = beadmeta.OutcomeFail
		}
	}
	if outcome == beadmeta.OutcomePass && rootID != "" {
		// A root the control dispatcher already quarantined is a failed
		// workflow whatever its blockers say. Without this the finalizer
		// merged pass onto a closed root that still carried every
		// quarantine key, and watchers keyed on gc.outcome read "fine"
		// (ga-3wlbcj: 61 roots quarantined for `unsupported control bead
		// kind "workflow"` on 2026-09-25). A missing root falls through to
		// the caller's missing-root path.
		root, err := getRootInView(store, rootID, opts)
		if err != nil && !errors.Is(err, beads.ErrNotFound) {
			return "", err
		}
		if err == nil && isControlQuarantined(root) {
			outcome = beadmeta.OutcomeFail
		}
	}
	return outcome, nil
}

// isControlQuarantined reports whether the control dispatcher closed b as a
// hard failure it could not process.
func isControlQuarantined(b beads.Bead) bool {
	return b.Status == "closed" &&
		(b.Metadata[beadmeta.FinalDispositionMetadataKey] == beadmeta.DispositionControlQuarantine ||
			b.Metadata[beadmeta.ControlQuarantinedMetadataKey] == "true")
}

// resolveFinalizeFailureDiagnostics returns the failure metadata to stamp on
// the domain parent when a workflow finalizes FAILED. Three routes reach a
// failed finalize and each names its own culprit:
//
//   - a failed direct blocker (resolveBlockedOutcome) — the root itself only
//     carries gc.outcome=fail, the reason lives on the blocker;
//   - a terminal abort-scope member (terminalAbortScopeFailureMember) — every
//     blocker passed, and the failing member is elsewhere in the DAG;
//   - a control-quarantined root (isControlQuarantined) — every blocker
//     passed, and the root carries the dispatcher's own reason and class.
//
// Best-effort: a read error, or a fail with no identifiable culprit, still
// yields the generic workflow_failed reason so the parent always carries a
// marker.
//
// The returned map always carries all three failure-stamp keys — see
// failureStamp for why.
func resolveFinalizeFailureDiagnostics(store beads.GraphStore, finalizer beads.Bead, opts ProcessOptions) map[string]string {
	if blocker, ok := firstFailedFinalizeBlocker(store, finalizer); ok {
		return failureStampFor(blocker)
	}
	rootID := strings.TrimSpace(finalizer.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID != "" {
		if member, ok, err := terminalAbortScopeFailureMember(store, rootID, finalizer.ID, opts); err == nil && ok {
			return failureStampFor(member)
		}
		// A root the dispatcher quarantined is the culprit when no blocker
		// failed: carry its reason and class to the parent, not a generic one.
		// Read live, not from the root view: when closeWorkflowRoot refused a
		// pass, the quarantine landed after the view was read.
		if root, err := store.Get(rootID); err == nil && isControlQuarantined(root) {
			return failureStampFor(root)
		}
	}
	return failureStamp(workflowFailedReason, "", "")
}

func firstFailedFinalizeBlocker(store beads.GraphStore, finalizer beads.Bead) (beads.Bead, bool) {
	deps, err := store.DepList(finalizer.ID, "down")
	if err != nil {
		return beads.Bead{}, false
	}
	for _, dep := range deps {
		if dep.Type != "blocks" {
			continue
		}
		blocker, err := store.Get(dep.DependsOnID)
		if err != nil || !beadOutcomeFailed(blocker) {
			continue
		}
		return blocker, true
	}
	return beads.Bead{}, false
}

// failureStampFor builds the stamp naming subject as the bead that failed,
// carrying over its own reason and class.
func failureStampFor(subject beads.Bead) map[string]string {
	reason := strings.TrimSpace(subject.Metadata[beadmeta.FailureReasonMetadataKey])
	if reason == "" {
		reason = workflowFailedReason
	}
	return failureStamp(reason, strings.TrimSpace(subject.Metadata[beadmeta.FailureClassMetadataKey]), subject.ID)
}

// failureStamp builds a complete failure stamp. All three keys are always
// written, empty for values the culprit did not supply, because the stamp is
// applied as a per-key metadata merge onto a parent that outlives any one DAG:
// omitting a key preserves the PREVIOUS attempt's value, and the parent then
// reports the new subject beside the old class — a diagnosis that never
// happened. Each stamp is self-consistent on its own.
func failureStamp(reason, class, subject string) map[string]string {
	return map[string]string{
		beadmeta.FailureReasonMetadataKey:  reason,
		beadmeta.FailureClassMetadataKey:   class,
		beadmeta.FailureSubjectMetadataKey: subject,
	}
}

// clearedFailureStamp is the stamp that erases a superseded failure. Empty
// values rather than key deletion, matching clearControllerSpawnErrorMetadata:
// the Store metadata surface has no delete, and every reader trims before
// testing for presence.
func clearedFailureStamp() map[string]string {
	return failureStamp("", "", "")
}

// hasFailureStamp reports whether a bead carries failure diagnostics worth
// clearing.
func hasFailureStamp(bead beads.Bead) bool {
	return strings.TrimSpace(bead.Metadata[beadmeta.FailureReasonMetadataKey]) != "" ||
		strings.TrimSpace(bead.Metadata[beadmeta.FailureClassMetadataKey]) != "" ||
		strings.TrimSpace(bead.Metadata[beadmeta.FailureSubjectMetadataKey]) != ""
}

func resolveBlockedOutcome(store beads.GraphStore, beadID string) (string, error) {
	deps, err := store.DepList(beadID, "down")
	if err != nil {
		return "", err
	}
	var blockerIDs []string
	for _, dep := range deps {
		if dep.Type == "blocks" {
			blockerIDs = append(blockerIDs, dep.DependsOnID)
		}
	}
	prefetched, err := beads.PrefetchExact(store, blockerIDs)
	if err != nil {
		return "", err
	}
	outcome := beadmeta.OutcomePass
	for _, id := range blockerIDs {
		blocker, ok := prefetched[id]
		if !ok {
			if blocker, err = store.Get(id); err != nil {
				return "", err
			}
		}
		if blocker.Status != "closed" {
			return "", fmt.Errorf("%w: blocker %s is still open", errFinalizePending, blocker.ID)
		}
		if beadOutcomeFailed(blocker) {
			outcome = beadmeta.OutcomeFail
		}
	}
	return outcome, nil
}

// terminalAbortScopeFailureMember returns the direct member whose terminal
// gc.on_fail=abort_scope failure fails the whole workflow, so callers can both
// decide the outcome and name the culprit in the domain parent's failure stamp.
func terminalAbortScopeFailureMember(store beads.GraphStore, rootID, finalizerID string, opts ProcessOptions) (beads.Bead, bool, error) {
	all, err := rootViewMembers(store, rootID, opts)
	if err != nil {
		return beads.Bead{}, false, err
	}
	for _, candidate := range all {
		if candidate.ID == finalizerID {
			continue
		}
		if terminalAbortScopeFailure(candidate) && !supersededRalphBodyMember(candidate, all) {
			return candidate, true, nil
		}
	}
	return beads.Bead{}, false, nil
}

// supersededRalphBodyMember reports whether bead is a ralph body member
// (gc.ralph_step_id + gc.attempt) whose owning ralph control closed
// gc.outcome=pass: a later iteration of its loop succeeded, so its own failure
// must not fail the workflow at finalize. The owner is the control of the
// innermost loop in the member's step ref, which is the ref up to its last
// ".iteration.<attempt>" segment, matched against a control's gc.step_ref by
// equality or dotted suffix (iteration-1 refs are short, the control's is
// full). Zero or several matching controls, or an owner that is not closed
// with gc.outcome=pass, leave the member terminal.
func supersededRalphBodyMember(bead beads.Bead, members []beads.Bead) bool {
	attempt := strings.TrimSpace(bead.Metadata[beadmeta.AttemptMetadataKey])
	if strings.TrimSpace(bead.Metadata[beadmeta.RalphStepIDMetadataKey]) == "" || attempt == "" {
		return false
	}
	stepRef := strings.TrimSpace(bead.Metadata[beadmeta.StepRefMetadataKey])
	cut := strings.LastIndex(stepRef+".", ".iteration."+attempt+".")
	if cut <= 0 {
		return false
	}
	loopRef := stepRef[:cut]
	var owner beads.Bead
	matches := 0
	for _, member := range members {
		if member.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindRalph {
			continue
		}
		ref := member.Metadata[beadmeta.StepRefMetadataKey]
		if ref == loopRef || strings.HasSuffix(ref, "."+loopRef) {
			owner = member
			matches++
		}
	}
	return matches == 1 && owner.Status == "closed" &&
		strings.TrimSpace(owner.Metadata[beadmeta.OutcomeMetadataKey]) == beadmeta.OutcomePass
}

func terminalAbortScopeFailure(bead beads.Bead) bool {
	if bead.Status != "closed" {
		return false
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.OnFailMetadataKey]) != "abort_scope" {
		return false
	}
	if !beadOutcomeFailed(bead) {
		return false
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.FailureClassMetadataKey]) == beadmeta.FailureClassTransient {
		return false
	}
	// The hard and absent/unknown classes are terminal only when the bead is
	// NOT a superseded attempt. A superseded attempt carries gc.attempt +
	// gc.logical_bead_id, meaning a later attempt/iteration of the same logical
	// bead ran; its own failure must not outvote a passing later iteration at
	// finalize (#4008). The logical bead's own final disposition is the
	// authoritative signal. A genuinely terminal, non-superseded hard failure
	// still returns true. A ralph body member carries no gc.logical_bead_id; it
	// is superseded when its owning ralph control passed, which needs the
	// workflow's other beads, so terminalAbortScopeFailureMember checks it
	// (supersededRalphBodyMember).
	return !isRetryAttemptSubject(bead)
}
