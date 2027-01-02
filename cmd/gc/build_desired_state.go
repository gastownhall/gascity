package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/hooks"
	"github.com/gastownhall/gascity/internal/poolplan"
	"github.com/gastownhall/gascity/internal/readywork"
	"github.com/gastownhall/gascity/internal/runtime"
	sessionauto "github.com/gastownhall/gascity/internal/runtime/auto"
	"github.com/gastownhall/gascity/internal/session"
	"github.com/gastownhall/gascity/internal/storeref"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
	"github.com/gastownhall/gascity/internal/worktree"
)

// storeScopedBeadKey identifies an assigned-work bead by its store ref and ID.
// AssignedWorkBeads can carry the same bead ID from independent city and rig
// stores (see AssignedWorkStores/AssignedWorkStoreRefs), so wake-demand
// readiness must be scoped by store ref. A plain ID key would let a ready bead
// in one store mark a blocked open bead with the same ID in another store as
// ready and reintroduce the awake-demand hang this readiness fix prevents.
type storeScopedBeadKey struct {
	StoreRef string
	ID       string
}

// ContinuationClaimCandidate is a ready graph-v2 successor that may need a
// bounded claim nudge after its current pool session completed the preceding
// step but did not start another turn. All fields are exact provenance:
// StoreRef is the canonical ref of the scope that OWNS the row (city:<name> or
// rig:<name>), which for a class binding is not the leg the row was read from;
// RootBeadID was verified through Store, and Assignee is the bead's persisted
// preassignment. Store is retained for immediate pre-delivery revalidation;
// session identity resolution happens later against the post-reconcile session
// snapshot.
type ContinuationClaimCandidate struct {
	WorkBeadID string
	RootBeadID string
	StoreRef   string
	Assignee   string
	Store      beads.Store
}

// DesiredStateResult bundles the desired session state with the scale_check
// counts that produced it. Callers that need poolDesired for wake decisions
// can pass ScaleCheckCounts to ComputePoolDesiredStates without re-running
// scale_check commands.
type DesiredStateResult struct {
	State            map[string]TemplateParams
	BaseState        map[string]TemplateParams
	ScaleCheckCounts map[string]int // nil when store is nil or scale_check not run
	// ScaleCheckPartialTemplates records all templates whose bead-backed demand
	// probe failed. PoolScaleCheckPartialTemplates blocks fresh pool creates;
	// PoolPartialRetentionTemplates preserves existing pool capacity and may also
	// contain retention-only failures where another store proved positive demand.
	// NamedScaleCheckPartialTemplates only protects configured named sessions.
	ScaleCheckPartialTemplates      map[string]bool
	PoolScaleCheckPartialTemplates  map[string]bool
	PoolPartialRetentionTemplates   map[string]bool
	NamedScaleCheckPartialTemplates map[string]bool
	PoolDesiredCounts               map[string]int // runtime-owned demand snapshot; reused on stable patrol ticks when still fresh
	WorkSet                         map[string]bool
	AssignedWorkBeads               []beads.Bead // actionable assigned work, plus stranded pool work that needs release
	// AssignedWorkStores is aligned by index with AssignedWorkBeads, so later
	// mutation paths update rig-owned work in the right store even when
	// independent stores produce overlapping bead IDs.
	AssignedWorkStores []beads.Store
	// AssignedWorkStoreRefs is aligned by index with AssignedWorkBeads.
	// The empty string means city store; non-empty values are rig names.
	// Consumers that decide whether a specific agent should run must use
	// this scope before treating a bead as reachable work for that agent.
	AssignedWorkStoreRefs []string
	// ReadyUnassignedRoutedWorkBeads contains the ready, routed, unassigned
	// work selected as concrete default pool demand for this tick. It remains
	// separate from AssignedWorkBeads so assignment/wake semantics stay
	// assignee-only; the idle-claim backstop uses it to re-nudge an already
	// running pool slot after that slot is rebound to newly routed work.
	ReadyUnassignedRoutedWorkBeads []beads.Bead
	// ReadyUnassignedRoutedWorkStoreRefs is index-aligned with
	// ReadyUnassignedRoutedWorkBeads and uses canonical city:/rig: refs.
	ReadyUnassignedRoutedWorkStoreRefs []string
	// NamedSessionDemand records which named-session identities have active
	// direct assignee demand (Assignee == identity). The reconciler merges this
	// into poolDesired so that on-demand named sessions remain config-eligible.
	NamedSessionDemand map[string]bool
	// NamedSessionRoutedDemand records, per named-session identity, whether
	// there is routed-but-unassigned demand on the identity's backing template
	// (ScaleCheckCounts[backingTemplate] > 0), computed BEFORE canonical-alias
	// pool suppression runs. Unlike NamedSessionDemand this is not
	// assignee-direct and must never be merged into poolDesired — it exists
	// solely to give ComputeAwakeSet a wake-only signal for an asleep named
	// holder whose alias correctly suppresses the redundant pool standby
	// (ga-jl73y2): routed-but-unclaimed demand that should wake the holder,
	// without affecting pool sizing.
	//
	// It IS sleep-suppressing while the routed demand remains live. The
	// resulting "routed-demand" wake reason is exempt from ComputeAwakeSet's
	// idle-sleep pass and overrides non-interactive sleep suppression in
	// wakeDemandOverridesSleepSuppression — otherwise a long-lived holder
	// carrying a non-zero idle reference is re-slept on the same tick and the
	// wake is silently undone. Suppression ends when demand clears: the holder
	// then drains via the non-exempt "on-demand:running" reason. Scoped to
	// canonical singleton backing pools, so only the one session that can
	// serve the demand is kept awake.
	NamedSessionRoutedDemand map[string]bool
	// ReadyAssigned is the set of AssignedWorkBeads that carry real wake-demand
	// readiness, keyed by store ref + bead ID: in-progress work, assigned
	// molecule roots, and store-Ready()/deps-gated open work. Beads admitted
	// only by the open-routed orphan-release pass are absent, so the awake
	// bridge does not treat a blocked open bead as live wake demand. The key is
	// store-scoped because the same bead ID can appear in independent city and
	// rig stores; see storeScopedBeadKey. The reconciler resolves this into a
	// per-bead readiness slice for buildAwakeInputFromReconciler's
	// AwakeWorkBead.Ready flag.
	ReadyAssigned map[storeScopedBeadKey]bool
	// ContinuationClaimCandidates is the fail-closed projection of
	// ReadyAssigned used by the post-reconcile continuation-claim backstop.
	// It is empty on any assigned-work partial read.
	ContinuationClaimCandidates []ContinuationClaimCandidate
	// ContinuationClaimQueryPartial preserves existing pacing markers when an
	// exact candidate/root read was incomplete or internally contradictory.
	ContinuationClaimQueryPartial bool
	// RetiredPoolSeats holds, by session bead ID, the pool seats legacy
	// realization retired to free a slot of a full pool
	// (poolSeatsElsewhere.freeSlot). The session overlay leaves them out of
	// the desired set, the refresh's overlay included, so the reconciler
	// drains and closes them.
	RetiredPoolSeats map[string]bool
	// StoreQueryPartial is true when one or more bead store work queries
	// failed. When set, the reconciler must NOT drain sessions based on the
	// incomplete desired state — a transient failure would cause running
	// sessions to be falsely orphaned and interrupted via Ctrl-C.
	StoreQueryPartial bool
	// SessionQueryPartial is true when the session view for this build is
	// incomplete: either primary session-bead snapshot loading failed, or the
	// cross-store session census (sessions binding + city work store + rig work
	// stores) returned a partial result. Orphan-release and drain decisions must
	// treat this like an incomplete work snapshot because missing live session
	// beads make assigned work look orphaned; it also gates the stalled-pool
	// continuation and execution backstops in city_runtime.go.
	SessionQueryPartial bool
	// SessionSnapshotComplete is the positive proof used by fresh pool planning;
	// it is false for a nil/degraded primary snapshot or any partial cross-store
	// session census. SessionOccupancyInfos preserves that exact complete census
	// for refreshDesiredStateWithSessionBeads, whose primary snapshot alone may
	// omit a live holder from another store.
	SessionSnapshotComplete bool
	SessionOccupancyInfos   []session.Info
	BeaconTime              time.Time
	// ControlDispatcherScopeGaps summarizes, one entry per scope, the open
	// control work this build suppressed from the demand snapshot because the
	// scope that owns it configures no control-dispatcher. It is the
	// machine-readable half of the stderr diagnostic
	// repairControlDispatcherRoutesForStoreScope prints: the reconciler turns
	// each entry into one event, so a gap that otherwise only stalls work
	// silently is countable on the event bus. Empty on a healthy city.
	ControlDispatcherScopeGaps []ControlDispatcherScopeGap
}

// ControlDispatcherScopeGap names one scope — the city, or one rig — that owns
// open control work but configures no control-dispatcher for it, and counts the
// rows one desired-state build suppressed from the demand snapshot because of
// it.
//
// The count is the field the stderr diagnostic cannot carry: that line names a
// single bead per scope, so one stuck row and a hundred read identically.
type ControlDispatcherScopeGap struct {
	// ScopeLabel is the operator-facing name of the gap — the same text the
	// stderr diagnostic prints, naming the leg the rows were collected through
	// and the scope that owns them.
	ScopeLabel string
	// RigContext is the owning rig's name; empty means the city owns the rows.
	RigContext string
	// StoreRef is the leg the rows were collected through. On a relocated city
	// that is the class binding, which serves every scope and owns none — which
	// is why it is reported alongside RigContext, not as the owner.
	StoreRef string
	// SuppressedCount is how many control rows this scope had suppressed in
	// this build.
	SuppressedCount int
	// SampleBeadID is one of the suppressed rows, so a reader can start from a
	// concrete bead. Which row it is is not stable across builds: the repair
	// sweep starts at a rotating offset.
	SampleBeadID string
}

func (r DesiredStateResult) snapshotQueryPartial() bool {
	return r.StoreQueryPartial || r.SessionQueryPartial
}

type poolEvalWork struct {
	agentIdx  int
	sp        scaleParams
	poolDir   string
	env       map[string]string
	newDemand bool
}

type defaultScaleCheckTarget struct {
	template string
	storeKey string
	store    beads.Store
	err      error
	// classBinding marks a relocated class binding read under the city key. It
	// holds every scope's rows, so storeKey says where a row lives, not who
	// owns it: the row's gc.root_store_ref does (rootStoreRefMatchesCandidate).
	classBinding bool
}

type scaleCheckDemand struct {
	Count          int
	WorkBeadIDs    []string
	Titles         map[string]string
	Packs          map[string]string
	Workspaces     map[string]string
	StoreRefs      map[string]string
	WorktreeSpecs  map[string]*worktree.Spec
	WorktreeErrors map[string]string
	// BindingResident marks the work beads read from a relocated class
	// binding. Their StoreRefs entry is the city key the binding is grouped
	// under, which says where the row lives, not who owns it.
	BindingResident map[string]bool
	// ParentSIDs maps work-bead id → gc.brain_parent_sid, carrying the fork
	// parent through to the new pool session bead so the launch path can fork
	// the warm arm off its pre-built brain.
	ParentSIDs map[string]string
	// NameOnly reports that WorkBeadIDs only name the seats a custom
	// scale_check count places (demandTargets.nameOnlyTemplates), so a
	// request carrying one is SessionRequest.NameOnly.
	NameOnly bool
}

var (
	errPoolSessionCreateBudgetExhausted = errors.New("pool session create budget exhausted")
	errPoolSessionCreatePartial         = errors.New("pool session create skipped: demand read partial")
	errPoolSessionCreateProviderRed     = errors.New("pool session create skipped: provider red")
)

const (
	// poolTerminalCreateCooldown is how long a fresh ephemeral create stays
	// suppressed after a terminal provider error was recorded for the same
	// (template, resolved work dir). It is deliberately not configurable: it
	// bounds the failed-create bead flood a persistent terminal error would
	// otherwise produce on every reconciler tick.
	poolTerminalCreateCooldown = 5 * time.Minute

	// poolTerminalCreateClockSkew is how far past the decision time a recorded
	// failure may be stamped and still count (writers on another clock). A
	// stamp beyond it cannot be a real past failure and is ignored, so it
	// cannot hold a create out indefinitely.
	poolTerminalCreateClockSkew = time.Minute
)

// poolTerminalCreateCooldownActive reports whether a fresh ephemeral create
// for template should be suppressed because a terminal provider error was
// recorded for the same (template, work dir) within poolTerminalCreateCooldown
// of decisionTime. The work dir key is plannedWorkDir, the plan's routed work
// dir (pack, workspace or verified worktree) as stamped on the row it would
// create; when that is empty it falls back to qualifiedInstance's configured
// work dir. The window is measured on the tick's decision time, never on
// bp.beaconTime, which is frozen at controller start.
//
// It fails open (returns false, allowing the create) whenever it cannot
// establish a clear, current match, and says so on bp.stderr where the cause is
// an error: the build is plan-only (no store reads, so no history to consult),
// the configured fallback work dir cannot be resolved, the history read fails, or the
// matching rows lack a usable timestamp (see
// session.Store.LatestEphemeralTerminalFailure). The work dir is resolved
// without creating it, so evaluating the gate has no filesystem effect.
func poolTerminalCreateCooldownActive(bp *agentBuildParams, cfgAgent *config.Agent, template, qualifiedInstance, plannedWorkDir string, decisionTime time.Time) bool {
	if bp.planOnly {
		return false
	}
	workDir := strings.TrimSpace(plannedWorkDir)
	if workDir == "" {
		resolved, err := resolveConfiguredWorkDirPath(bp.cityPath, bp.cityName, qualifiedInstance, cfgAgent, bp.rigs)
		if err != nil {
			fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q: terminal-cooldown work dir unresolved: %v (fail-open, fresh create allowed)\n", qualifiedInstance, err) //nolint:errcheck
			return false
		}
		workDir = resolved
	}
	if strings.TrimSpace(workDir) == "" {
		return false
	}
	failedAt, found, err := sessionFrontDoor(bp.beadStore).LatestEphemeralTerminalFailure(template, workDir, decisionTime.Add(poolTerminalCreateClockSkew))
	if err != nil {
		fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q: terminal-cooldown history query failed: %v (fail-open, fresh create allowed)\n", qualifiedInstance, err) //nolint:errcheck
		return false
	}
	return found && decisionTime.Sub(failedAt) < poolTerminalCreateCooldown
}

// poolSessionCreateFairShareCounter rotates scarce create tokens across
// contending pools so stable template sort order does not always win.
var poolSessionCreateFairShareCounter atomic.Uint64

func (bp *agentBuildParams) configurePoolSessionCreateFairShare(states []PoolDesiredState) {
	if bp == nil || bp.poolSessionCreateBudget == nil {
		return
	}
	bp.poolSessionCreateFairShareSeed = poolSessionCreateFairShareCounter.Add(1) - 1
	bp.reconfigurePoolSessionCreateFairShare(states)
}

func (bp *agentBuildParams) reconfigurePoolSessionCreateFairShare(states []PoolDesiredState) {
	if bp == nil || bp.poolSessionCreateBudget == nil {
		return
	}
	demands := make([]poolplan.Demand, 0, len(states))
	for _, state := range states {
		demand := poolplan.Demand{Template: state.Template}
		for _, request := range state.Requests {
			// Requests with a session bead ID represent in-flight capacity and
			// must not reserve fresh-create budget for this template.
			if request.Tier != "new" || request.SessionBeadID != "" {
				continue
			}
			demand.FreshCreates++
			demand.HasFloor = demand.HasFloor || request.FloorGuarantee
		}
		if demand.FreshCreates > 0 {
			demands = append(demands, demand)
		}
	}
	bp.poolSessionCreateBudget.ConfigureFairShare(demands, bp.poolSessionCreateFairShareSeed)
}

func (bp *agentBuildParams) tryClaimPoolSessionCreate(template string) bool {
	if bp == nil || bp.poolSessionCreateBudget == nil {
		return true
	}
	return bp.poolSessionCreateBudget.TryClaim(template)
}

func (bp *agentBuildParams) releasePoolSessionCreate() {
	if bp == nil || bp.poolSessionCreateBudget == nil {
		return
	}
	bp.poolSessionCreateBudget.Release()
}

// recoverLeg turns a panic in one demand-pass goroutine into that leg's error
// and writes the stack to stderr. safeTick recovers only the tick goroutine,
// and recover works only on the goroutine that panicked, so without this a
// panic inside one leg's store read killed the controller (mc-zndi7.40). The
// leg then reads as failed and the pass's existing partial rules apply. Defer
// it right after wg.Done, so it runs before Done and the error is written
// before Wait returns.
func recoverLeg(dst *error, label string, stderr io.Writer) {
	r := recover()
	if r == nil {
		return
	}
	*dst = fmt.Errorf("%s panicked: %v", label, r)
	// Sibling legs share the pass's stderr, which nothing else writes while
	// they run (each fold prints after Wait), so serializing here is enough.
	recoverLegMu.Lock()
	defer recoverLegMu.Unlock()
	fmt.Fprintf(stderr, "%s panicked: %v\n%s", label, r, debug.Stack()) //nolint:errcheck // the label names the leg: desired state, seat work, the ready fan-out
}

var recoverLegMu sync.Mutex

func evaluatePendingPools(
	cfg *config.City,
	pendingPools []poolEvalWork,
	runner ScaleCheckRunner,
	stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) ([]int, []bool) {
	type poolEvalResult struct {
		desired int
		err     error
	}
	evalResults := make([]poolEvalResult, len(pendingPools))
	// Bound per-pool scale_check concurrency so bd subprocess probes
	// don't stampede the shared dolt sql-server. Without this, ~40+
	// pool agents launching goroutines in parallel causes per-call
	// contention that pushes individual probes past their timeout.
	sem := make(chan struct{}, cfg.Daemon.ProbeConcurrencyOrDefault())
	var wg sync.WaitGroup
	for j, pw := range pendingPools {
		wg.Add(1)
		sp := pw.sp
		probeEnv := pw.env
		sp.Check = prefixShellEnv(controllerQueryPrefixEnv(probeEnv), sp.Check)
		template := cfg.Agents[pw.agentIdx].QualifiedName()
		agentName := cfg.Agents[pw.agentIdx].Name
		agentIndex := pw.agentIdx
		newDemand := pw.newDemand
		go func(idx int, template, agentName string, agentIndex int, sp scaleParams, dir string, newDemand bool) {
			defer wg.Done()
			defer recoverLeg(&evalResults[idx].err, "scale_check "+template, stderr)
			sem <- struct{}{}
			defer func() { <-sem }()
			started := time.Now()
			var d int
			var err error
			if newDemand {
				d, err = evaluatePoolNewDemand(agentName, sp, dir, probeEnv, runner)
			} else {
				d, err = evaluatePool(agentName, sp, dir, probeEnv, runner)
			}
			evalResults[idx] = poolEvalResult{desired: d, err: err}
			if trace != nil {
				outcome := TraceOutcomeSuccess
				if err != nil {
					outcome = TraceOutcomeFailed
				}
				trace.RecordOperation(TraceSiteScaleCheckExec, TraceReasonScaleCheck, outcome, "", template, "", time.Since(started), traceRecordPayload{
					"pool_dir":       dir,
					"command":        sp.Check,
					"desired":        d,
					"error":          fmt.Sprint(err),
					"duration_ms":    time.Since(started).Milliseconds(),
					"agent_template": template,
					"agent_index":    agentIndex,
				})
			}
		}(j, template, agentName, agentIndex, sp, pw.poolDir, newDemand)
	}
	wg.Wait()

	counts := make([]int, len(pendingPools))
	partials := make([]bool, len(pendingPools))
	for j, pw := range pendingPools {
		pr := evalResults[j]
		if pr.err != nil {
			partials[j] = true
			if pw.newDemand {
				fmt.Fprintf(stderr, "buildDesiredState: %v (using new demand=0)\n", pr.err) //nolint:errcheck
			} else {
				fmt.Fprintf(stderr, "buildDesiredState: %v (using min=%d)\n", pr.err, pw.sp.Min) //nolint:errcheck
			}
		}
		counts[j] = pr.desired
	}
	return counts, partials
}

// evaluatePendingPoolsMap is like evaluatePendingPools but returns a map from
// agent qualified name to scale_check count. In bead-backed reconciliation the
// count is additive new demand; legacy no-store callers still use desired
// counts.
func evaluatePendingPoolsMap(
	cfg *config.City,
	pendingPools []poolEvalWork,
	stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) (map[string]int, map[string]bool) {
	return evaluatePendingPoolsMapWith(cfg, pendingPools, shellScaleCheck, stderr, trace)
}

// evaluatePendingPoolsMapWith is evaluatePendingPoolsMap with the scale_check
// runner supplied.
func evaluatePendingPoolsMapWith(
	cfg *config.City,
	pendingPools []poolEvalWork,
	runner ScaleCheckRunner,
	stderr io.Writer,
	trace *sessionReconcilerTraceCycle,
) (map[string]int, map[string]bool) {
	counts, partials := evaluatePendingPools(cfg, pendingPools, runner, stderr, trace)
	m := make(map[string]int, len(counts))
	var partialTemplates map[string]bool
	for j, pw := range pendingPools {
		template := cfg.Agents[pw.agentIdx].QualifiedName()
		m[template] = counts[j]
		if partials[j] {
			partialTemplates = markScaleCheckPartialTemplate(partialTemplates, template)
		}
	}
	return m, partialTemplates
}

// buildDesiredState computes the desired session state from config,
// returning sessionName → TemplateParams. This is the canonical path
// for constructing the desired agent set — both reconcilers use it.
//
// When store is non-nil, session names are derived from bead IDs
// ("s-{beadID}") and session beads are auto-created for configured agents
// that don't have them yet. When store is nil, the legacy SessionNameFor
// function is used for backward compatibility.
//
// Performs idempotent side effects on each tick: hook installation,
// ACP route registration, and session bead auto-creation. These are safe
// to repeat because hooks are installed to stable filesystem paths,
// ACP routing is idempotent, and bead creation is deduplicated by template.
// Rig-scoped agents with an implicit default scale_check require rigStores;
// when rigStores is missing, they report zero new demand plus a diagnostic
// rather than counting work from the wrong store.
func buildDesiredState(
	cityName, cityPath string,
	beaconTime time.Time,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	stderr io.Writer,
) DesiredStateResult {
	var sessionBeads *sessionBeadSnapshot
	var sessionQueryPartial bool
	if store != nil {
		var err error
		sessionBeads, err = loadSessionBeadSnapshot(store)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: listing session beads: %v\n", err) //nolint:errcheck
			sessionQueryPartial = true
		}
	}
	poolDecisionTime := time.Now()
	result := buildDesiredStateWithSessionBeadsAt(
		cityName,
		cityPath,
		beaconTime,
		poolDecisionTime,
		cfg,
		sp,
		store,
		nil,
		sessionBeads,
		nil,
		stderr,
	)
	result.SessionQueryPartial = result.SessionQueryPartial || sessionQueryPartial
	return result
}

// recordDemandSubPhase emits one operation record under the demand-snapshot
// trace site for a sub-phase of buildDesiredStateWithSessionBeads. The parent
// `load_demand_snapshot` phase regularly dominates the controller tick
// (measured avg 6.4s / max 40.8s across 190 storm-window cycles on a small
// idle city, gastownhall/gascity#2463) but was previously opaque: a single
// aggregate duration with no split between the cross-store collection reads,
// the per-demand-group Ready probes, the scale_check subprocess execs, and
// pure computation. These records make that split first-class trace data so
// store-contention regressions can be attributed without ad-hoc rebuilds.
// RecordControllerOperation is nil-receiver-safe, so callers without an
// active trace (e.g. buildDesiredState outside the tick) cost one branch.
func recordDemandSubPhase(trace *sessionReconcilerTraceCycle, name string, start time.Time, fields map[string]any) {
	trace.RecordControllerOperation(TraceSiteDemandSnapshot, TraceReasonRetained, TraceOutcomeComplete, name, trace.demandSince(start), fields)
}

func buildDesiredStateWithSessionBeads(
	cityName, cityPath string,
	beaconTime time.Time,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	rigStores map[string]beads.Store,
	sessionBeads *sessionBeadSnapshot,
	trace *sessionReconcilerTraceCycle,
	stderr io.Writer,
) DesiredStateResult {
	return buildDesiredStateWithSessionBeadsAt(
		cityName,
		cityPath,
		beaconTime,
		time.Now(),
		cfg,
		sp,
		store,
		rigStores,
		sessionBeads,
		trace,
		stderr,
	)
}

// buildDesiredStatePreview is buildDesiredState for gc start --dry-run: it
// resolves the agents that would start without a store and without the
// side effects a real build performs on each agent's work dir (overlay
// staging, hook installation, work dir creation, Claude settings projection,
// skill snapshots). The result is for display only.
func buildDesiredStatePreview(
	cityName, cityPath string,
	beaconTime time.Time,
	cfg *config.City,
	sp runtime.Provider,
	stderr io.Writer,
) DesiredStateResult {
	return buildDesiredStateWithSessionBeadsAtOpts(
		cityName, cityPath, beaconTime, time.Now(), cfg, sp, nil, nil, nil, nil, stderr,
		desiredStateOptions{readOnly: true},
	)
}

// desiredStateOptions adjusts one desired-state build.
type desiredStateOptions struct {
	// readOnly resolves every agent with read-only build params
	// (agentBuildParams.readOnly): the build writes nothing.
	readOnly bool
}

func buildDesiredStateWithSessionBeadsAt(
	cityName, cityPath string,
	beaconTime, poolDecisionTime time.Time,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	rigStores map[string]beads.Store,
	sessionBeads *sessionBeadSnapshot,
	trace *sessionReconcilerTraceCycle,
	stderr io.Writer,
) DesiredStateResult {
	return buildDesiredStateWithSessionBeadsAtOpts(
		cityName, cityPath, beaconTime, poolDecisionTime, cfg, sp, store, rigStores, sessionBeads, trace, stderr,
		desiredStateOptions{},
	)
}

func buildDesiredStateWithSessionBeadsAtOpts(
	cityName, cityPath string,
	beaconTime, poolDecisionTime time.Time,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	rigStores map[string]beads.Store,
	sessionBeads *sessionBeadSnapshot,
	trace *sessionReconcilerTraceCycle,
	stderr io.Writer,
	opts desiredStateOptions,
) DesiredStateResult {
	citySt, _ := loadSuspensionState(fsys.OSFS{}, cityPath)
	if effectiveCitySuspended(cfg, citySt) {
		return DesiredStateResult{}
	}

	bp := newAgentBuildParams(cityName, cityPath, cfg, sp, beaconTime, store, stderr)
	bp.readOnly = opts.readOnly
	bp.decisionTime = poolDecisionTime.UTC()
	bp.sessionBeads = sessionBeads
	bp.sessionSnapshotCompletenessKnown = true
	bp.sessionSnapshotComplete = store == nil || (sessionBeads != nil && sessionBeads.LoadError() == nil)

	// Pre-compute suspended rig paths (config + runtime state).
	suspendedRigPaths := buildSuspendedRigPathsForCity(cfg, cityPath)
	bp.sessionCensusRigStores = cloneSessionCensusRigStores(rigStores)
	bp.sessionCensusSuspendedRigPaths = cloneSessionCensusSuspendedRigPaths(suspendedRigPaths)

	// Collect all open session Infos from all stores to correctly count
	// running sessions for each pool. A partial/failed collection is logged,
	// not swallowed: undercounting running sessions can misclassify a pool as
	// cold and trigger a spurious scale-from-zero probe.
	// pass labels every store the pass reads by the census leg that serves it;
	// it is nil, and records nothing, without a trace.
	pass := newDemandPassTrace(trace, cfg)
	subPhaseStart := trace.demandNow()
	allOpenSessionInfos, openSessionFailures, openSessionBeadsErr := collectOpenSessionInfos(cityPath, cfg, store, rigStores, suspendedRigPaths, true, false, pass)
	if openSessionBeadsErr == nil {
		openSessionBeadsErr = openSessionFailures.joined()
		bp.sessionCensusStorelessRigs, bp.sessionCensusOnlyStorelessGaps = storelessRigCensusGaps(cityPath, cfg, openSessionFailures)
	}
	bp.sessionOccupancyInfos = allOpenSessionInfos
	recordDemandSubPhase(trace, "demand_snapshot.collect_open_session_beads", subPhaseStart, map[string]any{
		"beads":   len(allOpenSessionInfos),
		"partial": openSessionBeadsErr != nil,
	})
	if openSessionBeadsErr != nil {
		bp.sessionSnapshotComplete = false
		fmt.Fprintf(stderr, "collectAllOpenSessionInfos: PARTIAL — %v (cold-pool detection may undercount running sessions)\n", openSessionBeadsErr) //nolint:errcheck
		if bp.sessionCensusOnlyStorelessGaps {
			fmt.Fprintf(stderr, "collectAllOpenSessionInfos: rig %s has no bead store; only its own templates hold new pool sessions, and the city and the other rigs proceed\n", strings.Join(sortedRigNames(bp.sessionCensusStorelessRigs), ", ")) //nolint:errcheck
		}
	}

	desired := make(map[string]TemplateParams)
	targets := buildDemandTargets(cityName, cityPath, cfg, store, rigStores, suspendedRigPaths, allOpenSessionInfos, controllerQueryRuntimeEnv, stderr)

	// Collect work beads with assignees — used for both pool demand and
	// named session on_demand wake. Hoisted out of the store block so
	// the named session section can also use it.
	var assignedWorkBeads []beads.Bead
	var assignedWorkStores []beads.Store
	var assignedWorkStoreRefs []string
	var unassignedRoutedBeads []beads.Bead
	var unassignedRoutedStores []beads.Store
	var unassignedRoutedStoreRefs []string
	var controlDispatcherScopeGaps []ControlDispatcherScopeGap
	var readyUnassignedRoutedWorkBeads []beads.Bead
	var readyUnassignedRoutedWorkStoreRefs []string
	var readyAssigned map[storeScopedBeadKey]bool
	var storePartial bool
	var scaleCheckCounts map[string]int
	var scaleCheckDemandByTemplate map[string]scaleCheckDemand
	var poolScaleCheckPartialTemplates map[string]bool
	var poolPartialRetentionTemplates map[string]bool
	var namedScaleCheckPartialTemplates map[string]bool
	var scaleCheckPartialTemplates map[string]bool
	var namedDefaultDemand map[string]bool
	// Per-store ready snapshots for the demand phase: each probe filters one
	// shared in-memory read per store instead of issuing its own /beads/ready
	// fetch per store per assignee. A snapshot must not span a demand-phase
	// write. The assigned-work pass reads before canonicalizeLegacyBound*
	// rewrites gc.routed_to on open ready work, so it uses its own cache; the
	// scale-check and named-session probes read after those writes and share a
	// second cache created below. See readyDemandCache.
	//
	// Every read point reads through passReads: legacy's reads, whose live
	// ones skip a store that just failed them while this city's controller runs
	// here (demand_live_backoff.go).
	passReads := controllerDemandReads(cityPath, cfg)
	assignedReadyCache := newTracedReadyDemandCache(pass, demandReadPointAssigned).withDemandReads(passReads).withCrossStoreGate(cityPath, cfg, store, rigStores, suspendedRigPaths)
	if store != nil {
		subPhaseStart = trace.demandNow()
		assignedWorkBeads, assignedWorkStores, assignedWorkStoreRefs, readyAssigned, storePartial = collectAssignedWorkBeadsWithStores(cityPath, cfg, store, rigStores, suspendedRigPaths, sessionBeads, assignedReadyCache)
		recordDemandSubPhase(trace, "demand_snapshot.collect_assigned_work", subPhaseStart, map[string]any{
			"beads":   len(assignedWorkBeads),
			"partial": storePartial,
		})
		if !storePartial {
			readerForIndex := func(index int) beads.LiveReader {
				if index >= len(assignedWorkStores) || assignedWorkStores[index] == nil {
					return nil
				}
				return beads.LiveFor(assignedWorkStores[index])
			}
			var assignedWorkIndexes []int
			assignedWorkBeads, assignedWorkIndexes, assignedWorkStoreRefs, readyAssigned = refreshDrainAckedOrExitedClaimedWorkForDemand(
				cfg,
				sp,
				assignedWorkBeads,
				readerForIndex,
				assignedWorkStoreRefs,
				readyAssigned,
				sessionBeads,
				stderr,
			)
			if assignedWorkIndexes != nil {
				refreshedStores := make([]beads.Store, len(assignedWorkIndexes))
				for i, index := range assignedWorkIndexes {
					if index < len(assignedWorkStores) {
						refreshedStores[i] = assignedWorkStores[index]
					}
				}
				assignedWorkStores = refreshedStores
			}
		}
		if storePartial {
			fmt.Fprintf(stderr, "assignedWorkBeads: PARTIAL — store query failed, drain decisions suppressed\n") //nolint:errcheck
		}
		logAssignedWorkBeads(stderr, assignedWorkBeads, len(rigStores))
		// One-shot repair for beads a prior reconciler tick already clobbered
		// (ga-3c5isi / #5193): restores gc.work_dir from the still-intact
		// legacy work_dir when the canonical value was overwritten with a
		// pool-slot label before workDirStampWouldClobberEvidence existed to
		// prevent it. Idempotent — see repairPoolSlotWorkDirClobber. Runs
		// BEFORE the stamp below: stampRunSessionIdentity writes through the
		// store without refreshing assignedWorkBeads, so a sweep placed after
		// it would read pre-stamp metadata and could undo a legitimate fresh
		// stamp. Repair reads the snapshot it was collected with; the live
		// stamp gets the last word.
		repairsStart := trace.demandNow()
		repairPoolSlotWorkDirClobber(cfg, assignedWorkBeads, assignedWorkStores, stderr)
		repairDone := trace.demandNow()
		// Durably record which session is executing each in-progress work
		// bead. The Assignee link is transient (cleared on close), so without
		// this a completed run carries no session/worktree reference. See
		// stampRunSessionIdentity. Unlike drain decisions, this is not gated on
		// storePartial: stamping the beads that WERE collected is always
		// correct, and any bead missed by a partial query simply gets stamped
		// on a later tick.
		stampRunSessionIdentity(cfg, assignedWorkBeads, assignedWorkStores, sessionBeads, stderr)
		stampDone := trace.demandNow()
		// Re-home work pre-assigned to a legacy template identity onto the
		// configured canonical identity, so the canonical session the awake/scale
		// accounting wakes for it can actually surface and claim it (the
		// agent-side work_query/claim path matches identities by raw string).
		canonicalizeLegacyBoundAssignedWork(cfg, assignedWorkBeads, assignedWorkStores, sessionBeads, stderr)
		// The demand pass's own writes over the assigned snapshot, between the
		// collect_assigned_work and collect_unassigned_routed records.
		recordDemandSubPhase(trace, "demand_snapshot.assigned_repairs", repairsStart, map[string]any{
			"beads":           len(assignedWorkBeads),
			"repair_ms":       repairDone.Sub(repairsStart).Milliseconds(),
			"stamp_ms":        stampDone.Sub(repairDone).Milliseconds(),
			"canonicalize_ms": trace.demandSince(stampDone).Milliseconds(),
		})
		// Re-home open, unassigned work still routed to a legacy template identity.
		// This is the demand/claim half of the migration: empty-assignee open work
		// never enters the assigned-work collection above, and the canonical
		// pool-demand probe below (defaultScaleCheckCounts) plus the worker
		// work_query/claim path match gc.routed_to canonically by raw string, so
		// the route must be canonicalized before demand is counted or the cold
		// pool never wakes for it.
		subPhaseStart = trace.demandNow()
		var unassignedRoutedPartial bool
		unassignedRoutedBeads, unassignedRoutedStores, unassignedRoutedStoreRefs, unassignedRoutedPartial = collectOpenUnassignedRoutedWork(cityPath, cfg, store, rigStores, suspendedRigPaths, stderr, pass, passReads)
		// Same repair as above, over the open/unassigned collection: a bead
		// released back to open by a drain is clobbered the same way an
		// in_progress one is, and never appears in assignedWorkBeads once
		// reopened. Ordered first here for the same reason as the assigned
		// site: the sweep reads the snapshot it was collected with, before any
		// later pass writes through the store behind it.
		repairsStart = trace.demandNow()
		repairPoolSlotWorkDirClobber(cfg, unassignedRoutedBeads, unassignedRoutedStores, stderr)
		repairDone = trace.demandNow()
		canonicalizeLegacyBoundUnassignedRoutedWork(cfg, unassignedRoutedBeads, unassignedRoutedStores, stderr)
		canonicalizeDone := trace.demandNow()
		// Same pass, same reason, different legacy form: a route stamped at a
		// live slot ("<base>-N") is a load-balancing HINT that every raw reader
		// — the generated query's --metadata-field, the claim's string compare —
		// treats as a different target entirely. Collapsing it here, before
		// demand is counted below, is what makes the row both countable and
		// claimable in the same tick instead of neither.
		collapseSlotSuffixedRoutedWork(cfg, unassignedRoutedBeads, unassignedRoutedStores, stderr)
		collapseDone := trace.demandNow()
		controlDispatcherScopeGaps = repairControlDispatcherRoutesForStoreScope(cityPath, cfg, unassignedRoutedBeads, unassignedRoutedStores, unassignedRoutedStoreRefs, stderr)
		// Nested inside collect_unassigned_routed, which keeps its boundaries:
		// the two records overlap and must not be summed.
		recordDemandSubPhase(trace, "demand_snapshot.unassigned_repairs", repairsStart, map[string]any{
			"beads":                len(unassignedRoutedBeads),
			"repair_ms":            repairDone.Sub(repairsStart).Milliseconds(),
			"canonicalize_ms":      canonicalizeDone.Sub(repairDone).Milliseconds(),
			"collapse_ms":          collapseDone.Sub(canonicalizeDone).Milliseconds(),
			"dispatcher_repair_ms": trace.demandSince(collapseDone).Milliseconds(),
		})
		// canonicalizeLegacyBound* above rewrote gc.routed_to on open ready
		// work, so the assigned-work snapshot is now stale for demand
		// bucketing. Read the post-rewrite state from a fresh per-store
		// snapshot: reusing assignedReadyCache would bucket demand from the
		// pre-rewrite legacy routes and miss the canonical cold pool, because
		// an explicit-handle CachingStore returns its memoized pre-write live
		// snapshot as the authoritative demand read.
		demandReadyCache := newTracedReadyDemandCache(pass, demandReadPointDemand).withDemandReads(passReads).withCrossStoreGate(cityPath, cfg, store, rigStores, suspendedRigPaths)
		recordDemandSubPhase(trace, "demand_snapshot.collect_unassigned_routed", subPhaseStart, map[string]any{
			"beads": len(unassignedRoutedBeads),
		})
		collected := collectedDemand{
			UnassignedRouted:        unassignedRoutedBeads,
			UnassignedRoutedRefs:    unassignedRoutedStoreRefs,
			UnassignedRoutedPartial: unassignedRoutedPartial,
			ColdWakeTemplates:       targets.coldWakeTemplates,
			NamedOnDemandTemplates:  targets.namedOnDemandTemplates,
			NameOnlyTemplates:       targets.nameOnlyTemplates,
		}
		subPhaseStart = trace.demandNow()
		collected.CustomCounts, collected.CustomPartials = evaluatePendingPoolsMap(cfg, targets.pendingPools, stderr, trace)
		recordDemandSubPhase(trace, "demand_snapshot.evaluate_pending_pools", subPhaseStart, map[string]any{
			"pools": len(targets.pendingPools),
		})
		if len(targets.defaultScaleTargets) > 0 {
			subPhaseStart = trace.demandNow()
			var errs []error
			collected.DefaultProbed = true
			collected.DefaultCounts, collected.DefaultDemand, collected.DefaultPartials, errs = defaultScaleCheckCountsAndDemand(cfg, targets.defaultScaleTargets, demandReadyCache)
			// A bead whose claims keep failing the same way is not spawn demand
			// (claim_loop_guard.go).
			collected.DefaultCounts, collected.DefaultDemand = claimLoopGuardFor(cityPath).withhold(collected.DefaultCounts, collected.DefaultDemand)
			// Nor is the work of a template whose seats stopped claiming
			// (claim_stall_guard.go).
			collected.DefaultCounts, collected.DefaultDemand = claimStallGuardFor(cityPath).withhold(collected.DefaultCounts, collected.DefaultDemand)
			recordDemandSubPhase(trace, "demand_snapshot.default_scale_demand", subPhaseStart, map[string]any{
				"targets": len(targets.defaultScaleTargets),
			})
			for _, err := range errs {
				// defaultScaleCheckCounts wraps Ready() failures with
				// enough context to keep this generic outer log honest
				// about partial demand rather than claiming the demand is
				// necessarily zero.
				fmt.Fprintf(stderr, "buildDesiredState: %v (counts above may be a partial of one demand source)\n", err) //nolint:errcheck
			}
		}
		if len(targets.defaultNamedScaleTargets) > 0 {
			var namedErrs []error
			subPhaseStart = trace.demandNow()
			namedDefaultDemand, collected.NamedPartials, namedErrs = defaultNamedSessionDemand(targets.defaultNamedScaleTargets, cfg, cityName, demandReadyCache)
			recordDemandSubPhase(trace, "demand_snapshot.named_session_demand", subPhaseStart, map[string]any{
				"targets": len(targets.defaultNamedScaleTargets),
			})
			for _, err := range namedErrs {
				fmt.Fprintf(stderr, "buildDesiredState: %v (using named demand=false)\n", err) //nolint:errcheck
			}
		}
		merged := mergeCollectedDemand(cfg, collected)
		scaleCheckCounts, scaleCheckDemandByTemplate = merged.ScaleCheckCounts, merged.ScaleCheckDemand
		poolScaleCheckPartialTemplates = merged.PoolScaleCheckPartial
		poolPartialRetentionTemplates = merged.PoolPartialRetention
		namedScaleCheckPartialTemplates = merged.NamedScaleCheckPartial
		scaleCheckPartialTemplates = merged.ScaleCheckPartial
		readyUnassignedRoutedWorkBeads, readyUnassignedRoutedWorkStoreRefs = merged.ReadyUnassignedRouted, merged.ReadyUnassignedRoutedRefs
		if len(scaleCheckPartialTemplates) > 0 {
			fmt.Fprintf(stderr, "scaleCheck: PARTIAL — scale_check failed for %s, retaining affected sessions\n", strings.Join(sortedBoolMapKeys(scaleCheckPartialTemplates), ",")) //nolint:errcheck
		}
		for _, refused := range merged.NameRefusals {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q trigger bead %s: %v (naming no seat for it)\n", refused.Template, refused.WorkBeadID, refused.err()) //nolint:errcheck
		}
		subPhaseStart = trace.demandNow()
		poolWorkBeads, poolWorkRefs := filterAssignedWorkBeadsForPoolDemand(cfg, cityPath, store, sessionBeads.OpenInfos(), assignedWorkBeads, assignedWorkStoreRefs)
		bp.assignedWorkBeads = poolWorkBeads
		bp.poolScaleCheckPartialTemplates = poolScaleCheckPartialTemplates
		bp.providerHealthSnapshot = loadProviderHealthSnapshot(cityPath)
		// A seat parked on pre-assigned blocked work stays desired but takes
		// no cap headroom (ga-ylpbsy.16). A partial work read parks nothing.
		parked := parkSeatsForDemand(cfg, [][]session.Info{sessionBeads.OpenInfos()}, assignedWorkBeads, assignedWorkStoreRefs, readyAssigned, storePartial, poolDecisionTime.UTC())
		poolDesiredStates := computePoolDesiredStatesParkedAt(
			cfg,
			poolWorkBeads,
			readyAssignedFlagsForBeads(readyAssigned, poolWorkBeads, poolWorkRefs),
			sessionBeads.OpenInfos(),
			scaleCheckCounts,
			scaleCheckDemandByTemplate,
			poolDecisionTime,
			parked,
			trace,
		)
		recordDemandSubPhase(trace, "demand_snapshot.compute_pool_desired", subPhaseStart, map[string]any{
			"pools":      len(poolDesiredStates),
			"work_beads": len(poolWorkBeads),
		})
		// Realization is where the demand pass writes: fresh pool session-bead
		// creates, trigger-bead bindings, and template resolution per request.
		subPhaseStart = trace.demandNow()
		probe := newPoolRealizeProbe(trace.demandNow)
		bp.realizeProbe = probe
		targets := make([]poolRealizeTarget, 0, len(poolDesiredStates))
		for _, poolState := range poolDesiredStates {
			cfgAgent := findAgentByTemplate(cfg, poolState.Template)
			if cfgAgent == nil {
				fmt.Fprintf(stderr, "buildDesiredState: pool %q has demand but no matching agent in config (skipping)\n", poolState.Template) //nolint:errcheck
				continue
			}
			if agentInSuspendedRig(cityPath, cfgAgent, cfg.Rigs, suspendedRigPaths) {
				continue
			}
			targets = append(targets, poolRealizeTarget{cfgAgent: cfgAgent, state: poolState})
		}
		eligibleStates := make([]PoolDesiredState, 0, len(targets))
		for _, target := range targets {
			eligibleStates = append(eligibleStates, target.state)
		}
		bp.configurePoolSessionCreateFairShare(eligibleStates)
		realized := realizePoolsDesiredSessionsAt(bp, targets, poolDecisionTime, desired, stderr)
		bp.realizeProbe = nil
		realizeFields := map[string]any{
			"pools":             len(poolDesiredStates),
			"requests":          realized.requests,
			"creates":           realized.creates,
			"create_errors":     realized.createErrors,
			"create_waves":      realized.waves,
			"bind_attempts":     realized.bindAttempts,
			"bind_writes":       probe.bindWrites.Load(),
			"bind_errors":       realized.bindErrors,
			"worktree_verifies": probe.worktreeVerifies.Load(),
			"realized":          realized.realized,
			"plan_ms":           realized.plan.Milliseconds(),
			"create_ms":         realized.create.Milliseconds(),
			"bind_ms":           realized.bind.Milliseconds(),
			"resolve_ms":        realized.resolve.Milliseconds(),
			"side_effects_ms":   realized.sideEffects.Milliseconds(),
		}
		probe.segments.recordFields(realizeFields)
		recordDemandSubPhase(trace, "demand_snapshot.realize_pools", subPhaseStart, realizeFields)
	} else {
		// No store — use scale_check counts directly.
		scaleCheckCounts, _ = evaluatePendingPoolsMap(cfg, targets.pendingPools, stderr, trace)
		bp.providerHealthSnapshot = loadProviderHealthSnapshot(cityPath)
		for _, pw := range targets.pendingPools {
			cfgAgent := &cfg.Agents[pw.agentIdx]
			desiredCount := scaleCheckCounts[cfgAgent.QualifiedName()]
			for slot := 1; slot <= desiredCount; slot++ {
				instanceAgent, qualifiedInstance, poolSlot := poolDesiredRequestIdentity(cfgAgent, slot)
				fpExtra := buildFingerprintExtra(instanceAgent)
				tp, err := resolveTemplatePrepared(bp, instanceAgent, qualifiedInstance, fpExtra)
				if err != nil {
					fmt.Fprintf(stderr, "buildDesiredState: pool instance %q: %v (skipping)\n", qualifiedInstance, err) //nolint:errcheck
					continue
				}
				tp.PoolSlot = poolSlot
				if usesTransientPoolSlotIdentity(cfgAgent) {
					clearPoolTemplateRuntimeIdentity(&tp)
				} else {
					setTemplateEnvIdentity(&tp, qualifiedInstance)
				}
				installAgentSideEffects(bp, instanceAgent, tp, stderr)
				desired[tp.SessionName] = tp
			}
		}
	}

	// Named sessions: materialize session beads for configured [[named_session]]
	// entries. "always" mode sessions are unconditionally materialized;
	// "on_demand" sessions are materialized only when they already have a
	// canonical bead or direct assigned work.
	subPhaseStart = trace.demandNow()
	namedMaterialized := 0
	named := computeNamedSessionDemand(cityName, cityPath, cfg, store, bp.sessionBeads, suspendedRigPaths, namedDefaultDemand, assignedWorkBeads, assignedWorkStoreRefs, readyAssigned, scaleCheckCounts, stderr)
	for identity, spec := range named.specs {
		canonicalInfo, hasCanonical := findCanonicalNamedSessionInfo(bp.sessionBeads, spec)
		if !hasCanonical {
			if _, conflict := findNamedSessionConflictInfo(bp.sessionBeads, spec); conflict {
				continue
			}
		}
		if spec.Mode != "always" && !hasCanonical && !named.workReady[identity] {
			continue
		}
		fpExtra := buildFingerprintExtra(spec.Agent)
		tp, err := resolveTemplatePrepared(bp, spec.Agent, identity, fpExtra)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: named session %q: %v (skipping)\n", identity, err) //nolint:errcheck
			continue
		}
		applyNamedTemplateOverrides(&tp, spec, identity, named.workBeadID[identity])
		tp.NamedCanonicalOnly = spec.Mode != "always" && !named.workReady[identity]
		// When a canonical bead exists, use ITS session_name as the
		// desiredState key so syncSessionBeads finds it in bySessionName
		// and takes the UPDATE path. Without this, resolveSessionName
		// might find a different (leaked) bead and produce a mismatched
		// key, sending the canonical bead through the CREATE path where
		// the alias check fails against itself.
		if hasCanonical {
			if sn := strings.TrimSpace(canonicalInfo.SessionNameMetadata); sn != "" {
				tp.SessionName = sn
			}
		}
		installAgentSideEffects(bp, spec.Agent, tp, stderr)
		desired[tp.SessionName] = tp
		namedMaterialized++
	}
	recordDemandSubPhase(trace, "demand_snapshot.named_session_materialize", subPhaseStart, map[string]any{
		"specs":        len(named.specs),
		"materialized": namedMaterialized,
	})

	baseDesired := cloneDesiredState(desired)

	// Phase 2: discover session beads created outside config iteration
	// (e.g., by "gc session new"). Include them in desired state if they
	// have a valid template and are not held/closed.
	subPhaseStart = trace.demandNow()
	applySessionBeadDesiredOverlay(bp, cfg, desired, suspendedRigPaths, poolPartialRetentionTemplates, namedScaleCheckPartialTemplates, stderr)
	recordDemandSubPhase(trace, "demand_snapshot.session_overlay", subPhaseStart, map[string]any{
		"base":    len(baseDesired),
		"desired": len(desired),
	})

	subPhaseStart = trace.demandNow()
	var continuationClaimCandidates []ContinuationClaimCandidate
	continuationClaimQueryPartial := storePartial
	if !storePartial {
		continuationClaimCandidates, continuationClaimQueryPartial = selectReadyContinuationClaimCandidates(
			cityName,
			assignedWorkBeads,
			assignedWorkStores,
			assignedWorkStoreRefs,
			readyAssigned,
		)
	}
	recordDemandSubPhase(trace, "demand_snapshot.continuation_candidates", subPhaseStart, map[string]any{
		"candidates": len(continuationClaimCandidates),
		"partial":    continuationClaimQueryPartial,
	})

	sessionSnapshotComplete := bp.hasCompleteSessionSnapshot()
	sessionOccupancyInfos := make([]session.Info, len(allOpenSessionInfos))
	copy(sessionOccupancyInfos, allOpenSessionInfos)
	return DesiredStateResult{
		State:                              desired,
		BaseState:                          baseDesired,
		ScaleCheckCounts:                   scaleCheckCounts,
		ScaleCheckPartialTemplates:         scaleCheckPartialTemplates,
		PoolScaleCheckPartialTemplates:     poolScaleCheckPartialTemplates,
		PoolPartialRetentionTemplates:      poolPartialRetentionTemplates,
		NamedScaleCheckPartialTemplates:    namedScaleCheckPartialTemplates,
		RetiredPoolSeats:                   bp.retiredPoolSeats,
		AssignedWorkBeads:                  assignedWorkBeads,
		AssignedWorkStores:                 assignedWorkStores,
		AssignedWorkStoreRefs:              assignedWorkStoreRefs,
		ReadyUnassignedRoutedWorkBeads:     readyUnassignedRoutedWorkBeads,
		ReadyUnassignedRoutedWorkStoreRefs: readyUnassignedRoutedWorkStoreRefs,
		ReadyAssigned:                      readyAssigned,
		ContinuationClaimCandidates:        continuationClaimCandidates,
		ContinuationClaimQueryPartial:      continuationClaimQueryPartial,
		NamedSessionDemand:                 named.workReady,
		NamedSessionRoutedDemand:           named.routedDemand,
		StoreQueryPartial:                  storePartial,
		SessionQueryPartial:                store != nil && !sessionSnapshotComplete,
		SessionSnapshotComplete:            sessionSnapshotComplete,
		SessionOccupancyInfos:              sessionOccupancyInfos,
		BeaconTime:                         beaconTime,
		ControlDispatcherScopeGaps:         controlDispatcherScopeGaps,
	}
}

// namedSessionDemand is the demand of configured named sessions.
type namedSessionDemand struct {
	// specs holds the named sessions whose agent and rig are not suspended,
	// by identity.
	specs map[string]namedSessionSpec
	// workReady marks identities with direct work: ready or in-progress work
	// assigned to the identity, or default named demand.
	workReady map[string]bool
	// workBeadID carries the assigned work bead matched for an identity. It is
	// unset for identities that only have default named demand.
	workBeadID map[string]string
	// routedDemand marks identities whose canonical singleton backing pool has
	// routed scale-check demand (DesiredStateResult.NamedSessionRoutedDemand).
	routedDemand map[string]bool
}

// computeNamedSessionDemand derives named-session demand from the demand
// pass's collected work and scale-check counts. sessionBeads holds the open
// rows a named session's canonical row is looked up in.
func computeNamedSessionDemand(
	cityName, cityPath string,
	cfg *config.City,
	store beads.Store,
	sessionBeads *sessionBeadSnapshot,
	suspendedRigPaths map[string]bool,
	namedDefaultDemand map[string]bool,
	assignedWorkBeads []beads.Bead,
	assignedWorkStoreRefs []string,
	readyAssigned map[storeScopedBeadKey]bool,
	scaleCheckCounts map[string]int,
	stderr io.Writer,
) namedSessionDemand {
	claimRefs := func() []string { return assignedWorkRelocatedClaimRefs(cityPath, cfg, store) }
	canonical := func(spec namedSessionSpec) (session.Info, bool) {
		return findCanonicalNamedSessionInfo(sessionBeads, spec)
	}
	return computeNamedSessionDemandOn(cityName, cityPath, cfg, claimRefs, canonical, suspendedRigPaths, namedDefaultDemand, assignedWorkBeads, assignedWorkStoreRefs, readyAssigned, scaleCheckCounts, stderr)
}

// computeNamedSessionDemandOn is computeNamedSessionDemand with the claim-ref
// and canonical-row lookups supplied: claimRefs runs only when there is work
// to match and a named spec to match it, as before, and canonical only for a
// claim under a requalified session's bare leaf (namedBareClaimOwner). The v2
// allocator passes refs it resolved outside its pure pass and its own rows.
func computeNamedSessionDemandOn(
	cityName, cityPath string,
	cfg *config.City,
	claimRefs func() []string,
	canonical func(namedSessionSpec) (session.Info, bool),
	suspendedRigPaths map[string]bool,
	namedDefaultDemand map[string]bool,
	assignedWorkBeads []beads.Bead,
	assignedWorkStoreRefs []string,
	readyAssigned map[storeScopedBeadKey]bool,
	scaleCheckCounts map[string]int,
	stderr io.Writer,
) namedSessionDemand {
	namedSpecs := make(map[string]namedSessionSpec)
	for i := range cfg.NamedSessions {
		identity := cfg.NamedSessions[i].QualifiedName()
		spec, ok := findNamedSessionSpec(cfg, cityName, identity)
		if !ok {
			continue
		}
		if spec.Agent.Suspended || agentInSuspendedRig(cityPath, spec.Agent, cfg.Rigs, suspendedRigPaths) {
			continue
		}
		namedSpecs[identity] = spec
	}
	namedWorkReady := make(map[string]bool, len(namedSpecs))
	// namedWorkBeadID carries the concrete assigned-work-bead ID matched below,
	// for identities that have one. It is intentionally left unpopulated for
	// identities that only satisfy namedDefaultDemand (no bead-specific signal
	// available there) — see TemplateParams.BoundStepID.
	namedWorkBeadID := make(map[string]string, len(namedSpecs))
	for identity := range namedDefaultDemand {
		if _, ok := namedSpecs[identity]; ok {
			namedWorkReady[identity] = true
		}
	}
	// Check assigned work beads: if any work bead's Assignee matches a named
	// session's identity, that session has direct demand.
	//
	// Raw gc.routed_to metadata is intentionally NOT treated as direct named
	// demand here. The controller only uses assignment/readiness state; routed
	// metadata is consumed by the agent-side gc hook path.
	//
	// namedClaimRefs widens the reachability test below the same way the pool
	// demand tier is widened at :862 and the wake filter already is: a claim
	// recorded under a relocated "class:*" binding ref matches no rig name, so a
	// rig-scoped named session that dies holding one is otherwise never resumed
	// even though the wake side still retains the holder (ga-whzrt, one tier
	// over). It is a city-level property, so resolve it once — and only when
	// there is both work to match and a named spec to match it — mirroring the
	// pool filter's guards so an idle city does no topology work.
	// assignedWorkRelocatedClaimRefs answers nil on a single-store city (nothing
	// relocated) and degrades a nil store to nil refs, so this never widens the
	// rig gate where the base rig-equality test is all that is correct.
	var namedClaimRefs []string
	if len(assignedWorkBeads) > 0 && len(namedSpecs) > 0 {
		namedClaimRefs = claimRefs()
	}
	for identity, spec := range namedSpecs {
		ownsBareClaim := namedBareClaimOwner(cfg, spec, canonical)
		for i, wb := range assignedWorkBeads {
			// in_progress work is always actionable; open work is direct named
			// demand only when it passed the store's readiness/deps gate. Without
			// the readiness check, an open assigned bead that entered the snapshot
			// via the open-routed orphan-release pass (no deps gate) would keep an
			// on-demand named session awake forever even while blocked.
			switch wb.Status {
			case "in_progress":
			case "open":
				ref := ""
				if i < len(assignedWorkStoreRefs) {
					ref = assignedWorkStoreRefs[i]
				}
				if !readyAssigned[storeScopedBeadKey{StoreRef: ref, ID: wb.ID}] {
					continue
				}
			default:
				continue
			}
			assignee := strings.TrimSpace(wb.Assignee)
			if !namedSessionAssigneeMatchesSpec(spec, identity, assignee) && !ownsBareClaim(assignee) {
				continue
			}
			// ga-i1d0tr Candidate B: a bare-template Assignee used to be
			// distrusted for templates supporting expanded per-instance
			// identities (a multi-slot pool or namepool coexisting with this
			// named session), because pool's wake-known-identity tier had no
			// awareness of cfg.NamedSessions and could independently wake a
			// competing pool worker for the same bare identity. That read-side
			// ambiguity is now resolved structurally at the source
			// (isConfiguredNamedSessionIdentity, pool_desired_state.go): pool
			// can no longer generate wake-known-identity demand for a
			// configured named session's own bare identity, so this bare match
			// is trustworthy unconditionally — no per-template-shape guard
			// needed here anymore (ga-p0u752).
			if !assignedWorkIndexReachableFromAgentOnClaimRefs(cityPath, cfg, spec.Agent, assignedWorkStoreRefs, i, namedClaimRefs) {
				continue
			}
			fmt.Fprintf(stderr, "namedWorkReady: %s matched by bead %s (assignee=%s status=%s)\n", identity, wb.ID, assignee, wb.Status) //nolint:errcheck
			namedWorkReady[identity] = true
			namedWorkBeadID[identity] = wb.ID
			break
		}
	}
	if len(assignedWorkBeads) > 0 {
		fmt.Fprintf(stderr, "namedWorkReady: %d assigned beads, %d named specs, ready=%v\n", len(assignedWorkBeads), len(namedSpecs), namedWorkReady) //nolint:errcheck
	}
	// NamedSessionRoutedDemand: routed (unassigned) scale-check demand on the
	// backing template, independent of direct assignee demand above. See the
	// field doc on DesiredStateResult.NamedSessionRoutedDemand.
	// Canonical singleton backing pools only. This signal exists solely to
	// compensate for alias suppression, and alias suppression applies exactly to
	// canonical singleton identities (see canonicalSingletonAliasHeldTemplates).
	// A multi-instance backing pool can serve routed demand with an ordinary
	// standby, so waking the named holder there would wake it AND mint the
	// standby — the overprovisioning this signal is meant to prevent.
	namedRoutedDemand := make(map[string]bool, len(namedSpecs))
	for identity, spec := range namedSpecs {
		if !spec.Agent.UsesCanonicalSingletonPoolIdentity() {
			continue
		}
		if scaleCheckCounts[namedSessionBackingTemplate(spec)] > 0 {
			namedRoutedDemand[identity] = true
		}
	}
	return namedSessionDemand{
		specs:        namedSpecs,
		workReady:    namedWorkReady,
		workBeadID:   namedWorkBeadID,
		routedDemand: namedRoutedDemand,
	}
}

// demandTargets is what the demand pass's agent loop builds from config: the
// pools whose custom scale_check runs, and the default-probe targets for pool
// and named-session demand.
type demandTargets struct {
	pendingPools             []poolEvalWork
	defaultScaleTargets      []defaultScaleCheckTarget
	defaultNamedScaleTargets []defaultScaleCheckTarget
	// coldWakeTemplates marks pool templates that received a cold-pool wake
	// probe (FR-S0.1). Their default-probe demand is clamped to 1 in the merge
	// so the probe wakes a cold pool from zero without overriding the pool's
	// custom scale_check count.
	coldWakeTemplates map[string]bool
	// namedOnDemandTemplates marks templates where namedSessionMode != "always"
	// and a defaultScaleTargets entry was appended (on_demand named-backing).
	// Their pool demand is clamped to 1 at the merge so one pool slot wakes the
	// session without over-spawning {name}-N phantoms when N routed beads arrive.
	namedOnDemandTemplates map[string]bool
	// nameOnlyTemplates marks warm custom-scale_check pools that claim with
	// the generated work query, whose default probe only names work: the
	// merge takes their routed ready rows in claim order as the work bead ids
	// of the custom count's seats, so a seat for a row bound to a managed
	// worktree starts in that worktree. The probe never changes their count
	// or partial retention.
	nameOnlyTemplates map[string]bool
}

// probeEnvFunc builds a custom scale_check pool's probe env
// (controllerQueryRuntimeEnv).
type probeEnvFunc func(cityPath string, cfg *config.City, agent *config.Agent) (map[string]string, error)

// livePoolSessions counts the live pool sessions of allOpenSessionInfos by
// normalized template identity (normalizeAgentTemplateIdentity).
type livePoolSessions map[string]int

// livePoolSessionsByIdentity counts infos' live pool sessions once, by
// normalized template identity, so each agent's count is one lookup rather
// than a walk of every session that normalizes each (which scans every agent:
// agents x sessions x agents, 1.2s of maintainer-city's 1.45s pass at 636
// agents). Match by identity equivalence: infos is aggregated across the city
// and every rig store, and pool session beads store the qualified name
// (agent.QualifiedName(), see session_sleep.go); adopted beads may still carry
// a legacy bound form of the same identity, which must count or the cold-wake
// probe over-wakes a pool that already has a live session. Equivalence keeps
// the cross-rig guarantee: an unqualified base name never normalizes to a
// dir-scoped agent, and a same-base-name pool in another rig (rigB/planner)
// normalizes to itself, so neither inflates this rig's count.
func livePoolSessionsByIdentity(lookup agentLookup, infos []session.Info) livePoolSessions {
	out := make(livePoolSessions)
	for _, si := range infos {
		if !isPoolManagedSessionInfo(si) || !poolSessionIsLiveInfo(si) {
			continue
		}
		if t := strings.TrimSpace(si.Template); t != "" {
			out[lookup.normalize(t)]++
		}
	}
	return out
}

// count is the number of live pool sessions whose template is equivalent to
// template (agentTemplateIdentitiesEquivalent): equal trimmed identities
// normalize equally, so the normalized count is exactly the equivalence count.
func (l livePoolSessions) count(lookup agentLookup, template string) int {
	if t := strings.TrimSpace(template); t != "" {
		return l[lookup.normalize(t)]
	}
	return 0
}

// buildDemandTargets runs the demand pass's agent loop. allOpenSessionInfos is
// the cross-store session census; it decides which pools are cold. queryEnv
// builds each custom scale_check pool's probe env.
func buildDemandTargets(
	cityName, cityPath string,
	cfg *config.City,
	store beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
	allOpenSessionInfos []session.Info,
	queryEnv probeEnvFunc,
	stderr io.Writer,
) demandTargets {
	var pendingPools []poolEvalWork
	var defaultScaleTargets []defaultScaleCheckTarget
	var defaultNamedScaleTargets []defaultScaleCheckTarget
	coldWakeTemplates := map[string]bool{}
	namedOnDemandTemplates := map[string]bool{}
	nameOnlyTemplates := map[string]bool{}
	// activeStores is the set of stores a custom-scale_check pool is probed
	// against (city + every non-suspended rig store), so routed demand a sleeping
	// rig pool can't see locally — e.g. work queued in the city store — still
	// wakes it. Only consulted for the clamped cold-wake probe and the warm
	// pool's name-only probe (nameOnlyTemplates).
	type activeStore struct {
		store        beads.Store
		ref          string
		classBinding bool
	}
	// cityLegs is every store a city-scope route's default probe reads past the
	// leading handle: on a split, the work ledger AND the binding in
	// Plan(RoutedWork) order — the legs `gc ready` serves a seat from (#6019).
	// nil on a city that relocates nothing, which keeps its one leading target
	// and gains no read. All of them count under the "city" key, the scope a
	// class binding already normalizes onto.
	//
	// An unplannable topology (a refused city) still reads the leading handle,
	// but the plan error rides on every city target: the count is not
	// authoritative, so each such template is reported partial (retain, don't
	// drain) and the error reaches the demand pass's error list instead of
	// being dropped here.
	// One agent index for the build: every normalization below is a map
	// lookup, not a scan of every agent (Gate S fix 3).
	lookup := newAgentLookup(cfg)
	livePools := livePoolSessionsByIdentity(lookup, allOpenSessionInfos)
	var cityLegs []classStoreCandidate
	var cityLegsErr error
	if store != nil {
		legs, err := routedWorkCityDemandLegs(cityPath, cfg, store, rigStores, suspendedRigPaths)
		if err != nil {
			cityLegsErr = fmt.Errorf("default scale_check: resolving routed-work city legs: %w", err)
		} else {
			cityLegs = legs
		}
	}
	cityTargets := func(template string) []defaultScaleCheckTarget {
		if len(cityLegs) == 0 {
			return []defaultScaleCheckTarget{{template: template, store: store, storeKey: "city", err: cityLegsErr}}
		}
		out := make([]defaultScaleCheckTarget, 0, len(cityLegs))
		for _, leg := range cityLegs {
			out = append(out, defaultScaleCheckTarget{template: template, store: leg.store, storeKey: "city", classBinding: storeref.IsClassRef(leg.ref)})
		}
		return out
	}
	// ownTargets expands a pool's own target onto the city legs when it is the
	// city-scope default; a rig target and a store-scoped control dispatcher's
	// target (ownScaleCheckTarget) stay the one store they name.
	ownTargets := func(own defaultScaleCheckTarget, storeScopedControlDispatcher bool) []defaultScaleCheckTarget {
		if storeScopedControlDispatcher || own.storeKey != "city" || own.store != store || own.err != nil {
			return []defaultScaleCheckTarget{own}
		}
		return cityTargets(own.template)
	}
	var activeStores []activeStore
	for _, target := range cityTargets("") {
		activeStores = append(activeStores, activeStore{store: target.store, ref: target.storeKey, classBinding: target.classBinding})
	}
	for _, rig := range cfg.Rigs {
		if suspendedRigPaths[filepath.Clean(rig.Path)] {
			continue
		}
		if s, ok := rigStores[rig.Name]; ok {
			activeStores = append(activeStores, activeStore{store: s, ref: rig.Name})
		}
	}
	// The store a control dispatcher's rows actually live in, asked once per
	// build from the residency plan rather than guessed from config. Non-nil
	// only on a city converged onto a class binding; see its doc comment.
	controlBinding := convergedRoutedWorkBinding(cityPath, cfg, store, rigStores, suspendedRigPaths)

	for i := range cfg.Agents {
		if cfg.Agents[i].Suspended {
			continue
		}
		namedSessionMode := ""
		for j := range cfg.NamedSessions {
			if cfg.NamedSessions[j].TemplateQualifiedName() == cfg.Agents[i].QualifiedName() {
				namedSessionMode = cfg.NamedSessions[j].ModeOrDefault()
				break
			}
		}
		backsNamedSession := namedSessionMode != ""

		// Controller-owned: config.QueryTopology{Beads: ...} and NOT
		// cityQueryTopology. Resolving the federation fact means asking the
		// storage routes, and the one-shot funnel that answers for a CLI command
		// (cliStorageRoutes) is explicitly for the half of the program that
		// "never builds a CityRuntime" — a controller reaching it would open the
		// city's binding a second time in a process that already holds it open.
		// The controller's own routes are the right source; threading them into
		// this plumbing is a change to controller wiring, not part of swapping
		// the reader, so it stays with the claim-routing slice (ga-601v2).
		//
		// Nothing executes this string on the controller path either: a
		// default-probe pool counts in-process below (defaultScaleTargets), and a
		// custom-scale_check pool runs the operator's own command, so the
		// generated count-form is reached only by the legacy nil-store caller.
		sp := scaleParamsForTopology(&cfg.Agents[i], config.QueryTopology{Beads: cfg.Beads})
		// Expand {{.Rig}}/{{.AgentBase}} before the scale_check enters the
		// controller probe pool so rig-scoped agents query their own rig.
		sp.Check = expandAgentCommandTemplate(cityPath, cityName, &cfg.Agents[i], cfg.Rigs, "scale_check", sp.Check, stderr)

		if !cfg.Agents[i].SupportsGenericEphemeralSessions() {
			continue
		}

		hasCustomScaleCheck := strings.TrimSpace(cfg.Agents[i].ScaleCheck) != ""
		template := cfg.Agents[i].QualifiedName()
		storeScopedControlDispatcher := cfg.Agents[i].Name == config.ControlDispatcherAgentName
		runningSessions := livePools.count(lookup, template)

		// Cold-pool wake probe (FR-S0.1): a pool with a custom scale_check that
		// returns 0 while it has zero running sessions and min=0 would never wake
		// to discover routed demand it can't see while asleep. For that case we
		// probe every active store and clamp the result to 1 in the merge below,
		// so the pool wakes from zero without the probe overriding the custom
		// check's count. Pools without a custom scale_check use their own-store
		// default probe (authoritative count; a missing rig store reports
		// zero/partial), so they need no cold-specific handling.
		isCold := runningSessions == 0 && cfg.Agents[i].EffectiveMinActiveSessions() == 0

		if backsNamedSession {
			rigName := configuredRigName(cityPath, &cfg.Agents[i], cfg.Rigs)
			if rigName != "" && suspendedRigPaths[filepath.Clean(rigRootForName(rigName, cfg.Rigs))] {
				continue
			}
			// Named-session materialization is handled in the named-session pass,
			// but explicit scale_check/min demand for the backing template still
			// creates ephemeral capacity through the pool pipeline. The default
			// routed-work probes treat gc.routed_to=<template> as generic pool
			// demand. Named sessions wake only from direct Assignee=<identity>
			// work below; defaultNamedScaleTargets only preserves partial-query
			// retention for configured named-session beads.
			poolDir := agentCommandDir(cityPath, &cfg.Agents[i], cfg.Rigs)
			if store != nil && !hasCustomScaleCheck {
				ownTarget := ownScaleCheckTarget(cityPath, cfg, &cfg.Agents[i], store, rigStores, controlBinding, storeScopedControlDispatcher)
				// mode='always': named session is unconditionally desired by the named
				// pass; pool demand is redundant and creates {name}-N phantoms when N
				// routed beads arrive. mode='on_demand': pool demand wakes the sleeping
				// singleton (namedWorkReady covers only direct Assignee beads, not
				// gc.routed_to). Leave defaultNamedScaleTargets unchanged for both modes
				// (partial-query retention).
				own := ownTargets(ownTarget, storeScopedControlDispatcher)
				if namedSessionMode != "always" {
					defaultScaleTargets = append(defaultScaleTargets, own...)
					namedOnDemandTemplates[template] = true
				}
				defaultNamedScaleTargets = append(defaultNamedScaleTargets, own...)
				// Cross-store demand for named-backing pools (vp-cl4): mirror the
				// generic-pool guard (vp-s37 / #3078 below). A rig pool that backs
				// a named session and has no custom scale_check must also probe
				// the city store so that routed demand delivered there (vp-kvp)
				// counts, warm or cold — like the generic-pool probe below, this
				// is NOT gated on isCold: a warm named-backing pool that only
				// probed its rig store would drop to zero demand between city
				// beads and be orphan-drained, then re-glimpse city demand on the
				// next cold tick and respawn (the same spawn/drain treadmill,
				// amplitude clamped to 1 by the namedOnDemandTemplates clamp).
				// Same guard conditions apply: healthy own rig store, not
				// city-aliased, not city-scoped. The named-session target list
				// mirrors these probes only for partial-query retention bookkeeping.
				if !storeScopedControlDispatcher && ownTarget.storeKey != "city" && ownTarget.store != nil && ownTarget.err == nil && ownTarget.store != store {
					city := cityTargets(template)
					if namedSessionMode != "always" {
						defaultScaleTargets = append(defaultScaleTargets, city...)
					}
					defaultNamedScaleTargets = append(defaultNamedScaleTargets, city...)
				}
				continue
			}
			if store != nil && isCold && !storeScopedControlDispatcher {
				for _, source := range activeStores {
					target := defaultScaleCheckTarget{template: template, store: source.store, storeKey: source.ref, classBinding: source.classBinding}
					// Mirror the generic-pool cold-wake probe below (vp-s37 /
					// #3078): a custom scale_check that is cold and asleep
					// cannot see routed demand, so probe every active store
					// and feed defaultScaleTargets too, not just
					// defaultNamedScaleTargets (which only preserves
					// partial-query retention for defaultNamedSessionDemand
					// and never itself produces demand — see its doc
					// comment). Gate on mode != "always": an always-on named
					// session is already unconditionally desired by the
					// named pass, so adding pool demand for the same
					// template would spawn a redundant {name}-N phantom
					// alongside it, mirroring the identical guard on the
					// !hasCustomScaleCheck branch above.
					if namedSessionMode != "always" {
						defaultScaleTargets = append(defaultScaleTargets, target)
					}
					defaultNamedScaleTargets = append(defaultNamedScaleTargets, target)
				}
				if namedSessionMode != "always" {
					// Clamp to 1 in the merge below (coldWakeTemplates), same
					// as the generic-pool branch: this probe only wakes the
					// pool from zero and must never override the custom
					// check's own authoritative warm count.
					coldWakeTemplates[template] = true
				}
			}
			pendingPools = append(pendingPools, poolEvalWork{agentIdx: i, sp: sp, poolDir: poolDir, newDemand: store != nil})
			continue
		}

		rigName := configuredRigName(cityPath, &cfg.Agents[i], cfg.Rigs)
		if rigName != "" && suspendedRigPaths[filepath.Clean(rigRootForName(rigName, cfg.Rigs))] {
			continue
		}
		// Pool agent: collect scale_check inputs. Legacy no-store mode uses
		// them as desired counts; bead-backed mode uses them as authoritative
		// new unassigned demand while assigned work drives resume requests.
		poolDir := agentCommandDir(cityPath, &cfg.Agents[i], cfg.Rigs)
		if store != nil && !hasCustomScaleCheck {
			ownTarget := ownScaleCheckTarget(cityPath, cfg, &cfg.Agents[i], store, rigStores, controlBinding, storeScopedControlDispatcher)
			defaultScaleTargets = append(defaultScaleTargets, ownTargets(ownTarget, storeScopedControlDispatcher)...)
			// Cross-store demand (FR-S0.1 / vp-s37): a rig pool's routed demand
			// may live in the city store (vp-kvp cross-store delivery), which
			// the own-rig probe above cannot see. Add a city-store probe so the
			// pool's demand reflects routed work in either store — matching the
			// claim path, where a rig agent's work_query already federates
			// across stores and claims city-delivered work.
			//
			// NOT gated on isCold. This probe began as a cold-wake assist (a
			// sleeping pool can't discover city-store demand), but gating it on
			// isCold left a WARM rig pool structurally blind to the same
			// demand: its count stayed pinned at the rig-store total while
			// routed beads sat unclaimed in the city store, and a pool at the
			// warm/cold boundary oscillated pool_desired N↔0 (cold ticks
			// glimpsed city demand and spawned; warm ticks went blind and the
			// reconciler orphan-drained the sessions it had just started).
			// Observed in production: a warm worker pool pinned at
			// poolDesired=1 against 1 rig-store + 9 city-store routed beads,
			// serializing every live workflow behind one session and starving
			// all dep-downstream control beads. Demand a pool can claim is
			// demand it must be able to count, warm or cold.
			//
			// No clamp: unlike a custom-scale_check pool — where the probe is
			// clamped so it cannot override the custom count (see
			// coldWakeTemplates below) — the default probe IS the
			// authoritative count, so it scales to total routed demand (bounded
			// by max_active and the daemon's max_wakes_per_tick), matching the
			// retired cold-pool-spawner's scale-to-want. Counts sum across
			// store groups and the beads are distinct per store, so probing
			// both yields the correct union demand. A city-scoped pool's
			// own target is already the city store, so it needs no extra probe.
			//
			// Gated on a healthy own rig store: when the rig store is missing or
			// errored we stay partial and do NOT wake on cross-store demand —
			// a rig executor cannot do its work while its rig store is
			// unreachable, and the partial flag must keep suppressing drain
			// decisions rather than be overridden by a spurious city-store wake.
			//
			// ownTarget.store != store is a same-pointer optimization: it skips
			// appending a "city" probe when the rig store IS the identical Store
			// object as the city store (which would re-probe one store, not form
			// a real cross-store union). It is NOT the alias-safety guard — a rig
			// store that aliases the city store as a DISTINCT Store value (an
			// unbound rig falling back to the city scope) passes this inequality,
			// so the "city" group can still surface the same beads. countedBeads
			// dedups those per template ACROSS store groups by bead ID (see its
			// definition below), and is the load-bearing defense now that the
			// city probe is no longer cold-gated. Current store-map builders skip
			// such rigs, so today this is defense-in-depth against future callers.
			// Control dispatchers are deliberately store-scoped: a rig copy cannot
			// claim a route from the city store. Keep their cold-wake probe on the
			// owning store instead of applying generic cross-store pool delivery.
			if !storeScopedControlDispatcher && ownTarget.storeKey != "city" && ownTarget.store != nil && ownTarget.err == nil && ownTarget.store != store {
				defaultScaleTargets = append(defaultScaleTargets, cityTargets(template)...)
			}
			continue
		}
		// Custom-scale_check pools deliberately KEEP the cold-only count (unlike
		// the default-probe branches above, which count cross-store demand warm
		// or cold): the custom check is the authoritative count while the pool
		// is awake, and the cold probe is clamped to 1 (coldWakeTemplates) so it
		// can only wake a sleeping pool, never override the custom count. A
		// custom scale_check that should scale on cross-store routed demand
		// must count it itself, or the pool will churn at the warm/cold
		// boundary. A warm pool's probe only names the work its custom count's
		// seats start for (nameOnlyTemplates): without a name a seat starts in
		// the pool's own directory and leaves every row bound to a managed
		// worktree, so such work would advance only through cold wakes. It
		// names them only for a pool whose seats claim with the generated
		// work query, whose routed tier the probe reads: a custom work_query
		// selects its own work, and a seat named for a row it does not select
		// would start in that row's worktree, where the unbound work the query
		// does select is not claimable.
		claimsGeneratedQuery := cfg.Agents[i].WorkQuery == ""
		if store != nil && !storeScopedControlDispatcher && (isCold || claimsGeneratedQuery) {
			for _, source := range activeStores {
				defaultScaleTargets = append(defaultScaleTargets, defaultScaleCheckTarget{template: template, store: source.store, storeKey: source.ref, classBinding: source.classBinding})
			}
			if isCold {
				coldWakeTemplates[template] = true
			} else {
				nameOnlyTemplates[template] = true
			}
		}
		env, err := queryEnv(cityPath, cfg, &cfg.Agents[i])
		if err != nil {
			fmt.Fprintf(stderr, "scaleCheck: building env for %s: %v\n", cfg.Agents[i].QualifiedName(), err) //nolint:errcheck
			continue
		}
		pendingPools = append(pendingPools, poolEvalWork{agentIdx: i, sp: sp, poolDir: poolDir, env: env, newDemand: store != nil})
	}
	return demandTargets{
		pendingPools:             pendingPools,
		defaultScaleTargets:      defaultScaleTargets,
		defaultNamedScaleTargets: defaultNamedScaleTargets,
		coldWakeTemplates:        coldWakeTemplates,
		namedOnDemandTemplates:   namedOnDemandTemplates,
		nameOnlyTemplates:        nameOnlyTemplates,
	}
}

func buildSuspendedRigPathsForCity(cfg *config.City, cityPath string) map[string]bool {
	if cfg == nil || len(cfg.Rigs) == 0 {
		return nil
	}
	var suspState suspensionstate.State
	if cityPath != "" {
		suspState, _ = loadSuspensionState(fsys.OSFS{}, cityPath)
	}
	return suspendedRigPathsWithState(cfg, suspState)
}

// suspendedRigPathsWithState is buildSuspendedRigPathsForCity for a runtime
// suspension state the caller already loaded.
func suspendedRigPathsWithState(cfg *config.City, suspState suspensionstate.State) map[string]bool {
	if cfg == nil || len(cfg.Rigs) == 0 {
		return nil
	}
	suspNames := buildEffectiveSuspendedRigNames(cfg, suspState)
	if len(suspNames) == 0 {
		return nil
	}
	suspendedRigPaths := make(map[string]bool)
	for _, r := range cfg.Rigs {
		if suspNames[r.Name] {
			suspendedRigPaths[filepath.Clean(r.Path)] = true
		}
	}
	return suspendedRigPaths
}

// collectAllOpenSessionInfos gathers every open session bead across the session
// census legs and projects each onto session.Info at the collection edge, so no
// raw *beads.Bead escapes into the running-session counting loop. Closed beads
// are dropped (equivalently: projected Info with .Closed true). Partial-result
// errors still contribute their partial slice and join into the returned error;
// any hard error is returned with an empty slice for that store.
//
// The fold is FIRST-LEG-WINS by session id, which the pre-resolver arm did not
// need: it read one store per scope, so no id could appear twice. The session
// plan leads with the sessions binding and keeps the work ledger behind it, and
// a migrated city legitimately holds the same session bead in both — the
// migration preserves ids and never deletes back. Counting that session twice
// would make a pool read as over-scaled and reap a live worker.
func collectAllOpenSessionInfos(
	cityPath string,
	cfg *config.City,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
) ([]session.Info, error) {
	infos, failures, err := collectOpenSessionInfos(cityPath, cfg, cityStore, rigStores, suspendedRigPaths, true, false, nil)
	if err != nil {
		return nil, err
	}
	return infos, failures.joined()
}

// collectAllOpenSessionAvailabilityInfos preserves distinct identifier
// projections of the same stable bead ID across census legs. The ordinary
// reconciler census is first-leg-wins because duplicated migrated rows must be
// counted once; an availability proof is stricter because an old alias/name in
// either copy must remain reserved until every copy agrees.
func collectAllOpenSessionAvailabilityInfos(
	cityPath string,
	cfg *config.City,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
) ([]session.Info, error) {
	// This read runs only inside the complete identifier lock set. Live bypasses
	// production CachingStore snapshots so an external store mutation committed
	// after the planning census participates in the lock-time proof.
	infos, failures, err := collectOpenSessionInfos(cityPath, cfg, cityStore, rigStores, suspendedRigPaths, false, true, nil)
	if err != nil {
		return nil, err
	}
	return infos, failures.joined()
}

// sessionCensusLegFailure is one session-census leg that did not answer
// completely: its ref, the resolver's error policy for it, and its error.
type sessionCensusLegFailure struct {
	ref     string
	onError storeref.ErrPolicy
	err     error
}

// sessionCensusLegFailures are the legs of one census read that failed.
type sessionCensusLegFailures []sessionCensusLegFailure

// joined is the census error every consumer has always seen: each failed leg,
// named, in plan order; nil when every leg answered. A degraded (rig) leg's
// failure is a hard error here, as before, so no consumer can read an
// unreadable leg as an empty one.
func (f sessionCensusLegFailures) joined() error {
	if len(f) == 0 {
		return nil
	}
	errs := make([]error, 0, len(f))
	for _, leg := range f {
		ref := strings.TrimSpace(leg.ref)
		if ref == "" {
			ref = "<unscoped>"
		}
		errs = append(errs, fmt.Errorf("session census leg %q: %w", ref, leg.err))
	}
	return errors.Join(errs...)
}

// collectOpenSessionInfos reads every session-census leg and reports each
// failed leg on its own, with the error policy the resolver gave it, so the
// pool-create decision can tell a store-less rig's gap from any other
// (storelessRigCensusGaps). Every other caller folds the failures into the
// joined error (sessionCensusLegFailures.joined). err is the leg-set refusal,
// which answers nothing.
func collectOpenSessionInfos(
	cityPath string,
	cfg *config.City,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
	firstLegWins bool,
	live bool,
	pass *demandPassTrace,
) ([]session.Info, sessionCensusLegFailures, error) {
	// Sessions arm of the reconciler frame, over the Plan(Session) leg set: the
	// sessions binding, the city work store, then the serving rigs.
	// CachingStore-wrapped stores are used when available.
	stores, legErr := sessionCensusStoreCandidates(cityPath, cfg, cityStore, rigStores, suspendedRigPaths)
	if legErr != nil {
		// A refused city. Undercounting running sessions misclassifies a pool as
		// cold, so this is reported rather than answered with zero.
		return nil, nil, legErr
	}

	type storeResult struct {
		infos   []session.Info
		err     error
		ref     string
		onError storeref.ErrPolicy
	}
	results := make([]storeResult, len(stores))
	tier := demandReadTierCached
	if live {
		tier = demandReadTierLive
	}
	var wg sync.WaitGroup
	for idx, source := range stores {
		idx, source := idx, source
		label := pass.leg(source.store, source.ref)
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[idx].ref = source.ref
			defer recoverLeg(&results[idx].err, "session census leg "+label, log.Writer())
			// Per-leg default direct union (session front door over the candidate's
			// store, CachingStore-wrapped when available) — same tier as the prior
			// raw ListAllSessionBeads, projected to Info. Partial-result rows are
			// still returned alongside the error, so the fold below preserves them.
			start := pass.now()
			infos, err := sessionFrontDoor(source.store).ListAll(session.ListAllOptions{Live: live})
			pass.read(demandStoreRead{point: demandReadPointSessionCensus, leg: label, op: "list_sessions", tier: tier}, start, len(infos), err)
			results[idx] = storeResult{infos: infos, err: err, ref: source.ref, onError: source.onError}
		}()
	}
	wg.Wait()

	var allInfos []session.Info
	var failures sessionCensusLegFailures
	seen := make(map[string]struct{})
	keep := func(infos []session.Info) {
		for _, info := range infos {
			if info.Closed {
				continue
			}
			if id := strings.TrimSpace(info.ID); firstLegWins && id != "" {
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
			}
			allInfos = append(allInfos, info)
		}
	}
	for _, r := range results {
		if r.err != nil {
			failures = append(failures, sessionCensusLegFailure{ref: r.ref, onError: r.onError, err: r.err})
			if beads.IsPartialResult(r.err) {
				keep(r.infos)
			}
			continue
		}
		keep(r.infos)
	}
	return allInfos, failures, nil
}

// cloneSessionCensusRigStores freezes a constructor INPUT for a later
// lock-time re-read. residency:allow — this is immutable snapshot plumbing,
// not residency discovery: it preserves the caller-provided name/store pairs
// byte-for-byte; it neither resolves ownership nor discovers or reads stores,
// consults no config, binding, namespace, or leg order, and its result goes
// only back through sessionCensusStoreCandidates/storeref.Plan under the full
// identifier-lock set.
func cloneSessionCensusRigStores(src map[string]beads.Store) map[string]beads.Store {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]beads.Store, len(src))
	for name, store := range src {
		dst[name] = store
	}
	return dst
}

func cloneSessionCensusSuspendedRigPaths(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]bool, len(src))
	for path, suspended := range src {
		dst[path] = suspended
	}
	return dst
}

func cloneDesiredState(src map[string]TemplateParams) map[string]TemplateParams {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]TemplateParams, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func applySessionBeadDesiredOverlay(
	bp *agentBuildParams,
	cfg *config.City,
	desired map[string]TemplateParams,
	suspendedRigPaths map[string]bool,
	poolScaleCheckPartialTemplates map[string]bool,
	namedScaleCheckPartialTemplates map[string]bool,
	stderr io.Writer,
) {
	realizedRoots := discoverSessionBeadsWithRoots(bp, cfg, desired, suspendedRigPaths, poolScaleCheckPartialTemplates, namedScaleCheckPartialTemplates, stderr)
	realizeDependencyFloors(bp, cfg, desired, realizedRoots, suspendedRigPaths, stderr)
}

func refreshDesiredStateWithSessionBeads(
	result DesiredStateResult,
	cityName, cityPath string,
	cfg *config.City,
	sp runtime.Provider,
	store beads.Store,
	sessionBeads *sessionBeadSnapshot,
	stderr io.Writer,
) DesiredStateResult {
	if cfg == nil || sessionBeads == nil {
		return result
	}

	base := result.BaseState
	if len(base) == 0 {
		base = result.State
	}
	refreshed := result
	refreshed.State = cloneDesiredState(base)
	if refreshed.State == nil {
		refreshed.State = make(map[string]TemplateParams)
	}

	bp := newAgentBuildParams(cityName, cityPath, cfg, sp, result.BeaconTime, store, stderr)
	bp.decisionTime = time.Now().UTC()
	bp.sessionBeads = sessionBeads
	bp.sessionSnapshotCompletenessKnown = true
	bp.sessionSnapshotComplete = false
	bp.sessionOccupancyInfos = sessionOccupancyInfosForRefresh(result, sessionBeads)
	bp.retiredPoolSeats = result.RetiredPoolSeats
	applySessionBeadDesiredOverlay(bp, cfg, refreshed.State, buildSuspendedRigPathsForCity(cfg, cityPath), effectivePoolPartialRetentionTemplates(result), result.NamedScaleCheckPartialTemplates, stderr)
	return refreshed
}

// sessionOccupancyInfosForRefresh carries the original cross-store census through
// a post-tick desired-state refresh as conservative reuse/occupancy evidence.
// A refresh never marks that evidence complete for fresh creation: it reloads
// only the primary sessions store, while Session residency is the union of the
// sessions binding, city work store, and rig work stores. A foreign holder may
// have appeared after the full build census. Fresh pool and dependency rows are
// therefore deferred until the next full build; proven rows may still be reused.
func sessionOccupancyInfosForRefresh(result DesiredStateResult, sessionBeads *sessionBeadSnapshot) []session.Info {
	if result.SessionOccupancyInfos != nil || result.SessionSnapshotComplete {
		infos := make([]session.Info, len(result.SessionOccupancyInfos))
		copy(infos, result.SessionOccupancyInfos)
		return infos
	}
	if result.SessionQueryPartial || sessionBeads == nil || sessionBeads.LoadError() != nil {
		return nil
	}
	return sessionBeads.OpenInfos()
}

// collectAssignedWorkBeads queries ONE store for actionable assigned work. It
// includes in-progress assigned work plus open assigned work that is actually
// ready. Routed-but-unassigned pool queue work is intentionally excluded here,
// except stranded in-progress pool work with no assignee is included so
// reconciliation can reopen it for normal claiming.
//
// The city path is empty by construction, which makes this the SINGLE-STORE
// form: no city path means no registered runtime and no funnel, so the census
// resolves to the one store handed in. Callers that need the city's real leg
// set — every production caller — use collectAssignedWorkBeadsWithStores.
func collectAssignedWorkBeads(
	cfg *config.City,
	cityStore beads.Store,
) ([]beads.Bead, bool) {
	result, _, _, _, partial := collectAssignedWorkBeadsWithStores("", cfg, cityStore, nil, nil, nil)
	return result, partial
}

// collectAssignedWorkBeadsWithStores returns the actionable assigned-work
// snapshot plus index-aligned stores/storeRefs, the store-scoped set of beads
// that carry real wake-demand readiness (readyAssigned), and a partial flag.
// readyAssigned holds only beads admitted by the in-progress pass, the
// assigned-molecule pass, and the store Ready()/deps pass — never the
// open-routed orphan-release pass, whose beads have not passed a readiness
// gate and must not, by status alone, hold a session awake. It is keyed by
// store ref + bead ID so a ready bead in one store cannot mark a blocked open
// bead with the same ID in another store as ready (storeScopedBeadKey).
func collectAssignedWorkBeadsWithStores(
	cityPath string,
	cfg *config.City,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
	sessionBeads *sessionBeadSnapshot,
	caches ...*readyDemandCache,
) ([]beads.Bead, []beads.Store, []string, map[storeScopedBeadKey]bool, bool) {
	cache := optionalReadyDemandCache(caches)
	reads := cache.demandReads()
	pass, point := cache.readTrace()
	// Work arm of the reconciler frame, over the Plan(Census) leg set: the city
	// work store under the empty store-ref, the serving rigs under their names,
	// then every relocated class binding under its own "class:*" ref. The refs
	// keep the index-aligned workBeads/workStores slices per-bead aligned for the
	// canonicalize/stamp writers, and naming the binding distinctly is what lets
	// a dead claim on a city-scope WORK bead be captured at all (D6).
	// CachingStore-wrapped stores are used; creating raw bdStoreForCity per rig
	// spawns bd subprocesses on every tick, saturating dolt.
	stores, legErr := censusStoreCandidates(cityPath, cfg, cityStore, rigStores, suspendedRigPaths, censusRefBare)
	if legErr != nil {
		// A refused city has told this scan nothing, and an empty assigned-work
		// snapshot presented as complete is the drain-a-live-holder shape. Report
		// it partial so every consumer retains rather than reaps.
		cache.markReleaseInputsPartial()
		return nil, nil, nil, nil, true
	}

	type storeAssignedWorkResult struct {
		ref       string // store ref these beads came from (empty = city store)
		beads     []beads.Bead
		stores    []beads.Store
		storeRefs []string
		readyIDs  map[string]bool
		errs      []error
	}
	results := make([]storeAssignedWorkResult, len(stores))
	var wg sync.WaitGroup
	for idx, source := range stores {
		idx, source := idx, source
		label := pass.leg(source.store, source.ref)
		wg.Add(1)
		go func() {
			defer wg.Done()
			var panicked error
			defer func() {
				if panicked != nil {
					results[idx] = storeAssignedWorkResult{ref: source.ref, errs: []error{panicked}}
				}
			}()
			defer recoverLeg(&panicked, "assigned work leg "+label, log.Writer())
			var result []beads.Bead
			var resultStores []beads.Store
			var resultStoreRefs []string
			var errs []error
			readyIDs := make(map[string]bool)
			seen := make(map[string]struct{})
			read := func(op, tier string) demandStoreRead {
				return demandStoreRead{point: point, leg: label, op: op, tier: tier}
			}
			// In-progress beads with an assignee (active work), plus stranded
			// unassigned pool work that needs to be reopened. This pass runs
			// across every store before any ready handoff probes, so already
			// active work never waits behind unrelated ready scans.
			start := pass.now()
			inProgress, err := reads.Cached(source.store, beads.ListQuery{Status: "in_progress"})
			pass.read(read("list_in_progress", demandReadTierCached), start, len(inProgress), err)
			if err == nil {
				appendInProgressWorkUnique(cfg, &result, &resultStores, &resultStoreRefs, readyIDs, inProgress, seen, source.store, source.ref)
			} else {
				errs = append(errs, fmt.Errorf("List(in_progress): %w", err))
				if beads.IsPartialResult(err) && len(inProgress) > 0 {
					appendInProgressWorkUnique(cfg, &result, &resultStores, &resultStoreRefs, readyIDs, inProgress, seen, source.store, source.ref)
				}
			}
			// Open assigned molecule roots that count as wake demand. Whether an
			// open assigned root is demand must be decided from the bead's RAW
			// status, not the collapsed Bead.Status: mapBdStatus folds bd's
			// blocked/deferred/review/testing into "open", so a blocked assigned
			// root reads as "open" through the cache and would wrongly re-enter
			// demand (EB-42o8/gc-nz5i; extends gc-4zb/#4395). A Live read reaches
			// the backing store's raw --status=open filter, which excludes it —
			// see listOpenForControllerDemandLive.
			start = pass.now()
			openDemand, err := reads.RawOpen(source.store)
			pass.read(read("list_open", demandReadTierLive), start, len(openDemand), err)
			if err == nil {
				appendOpenAssignedMoleculeWorkUnique(&result, &resultStores, &resultStoreRefs, readyIDs, openDemand, seen, source.store, source.ref)
			} else {
				errs = append(errs, fmt.Errorf("List(open, live demand): %w", err))
				if beads.IsPartialResult(err) && len(openDemand) > 0 {
					appendOpenAssignedMoleculeWorkUnique(&result, &resultStores, &resultStoreRefs, readyIDs, openDemand, seen, source.store, source.ref)
				}
			}
			// Open pool-routed beads that still carry an assignee. These are
			// invisible to the in-progress pass (status is "open") and to the
			// ready-by-assignee pass (the assignee is a dead session's
			// long-form id, not enumerated by readyAssignedWorkAssignees).
			// Without this pass, graph.v2 step beads orphaned by a session
			// drain stay assigned forever and releaseOrphanedPoolAssignments
			// never sees them — pool demand stays at 0 and the workflow stalls
			// (issue #2793). The release loop further gates each bead on
			// openSessionOwnsWork / liveOpenSessionAssignmentExists, so
			// live-session step beads in the same range are skipped untouched —
			// EXCEPT a bead routed away to a different agent than its owning
			// session's own agent (an L1->L2 escalation handoff), which
			// assigneeRoutedAwayFromOwnAgent releases so the target pool wakes
			// (sr-wz8.3).
			//
			// This read stays on the collapsed-status cache tier ON PURPOSE. The
			// gc-ft31x fix narrows only the DEMAND read above to live and leaves
			// the blocked-routed reaper's input (appendOpenRoutedWorkUnique ->
			// releaseOrphanedPoolAssignments) exactly as it was, so nothing the
			// reaper relied on is removed — "do not remove the blocked-routed
			// reaper until a reviewed binary is deployed" (gc-ft31x). A blocked
			// bead captured here is not counted as demand regardless:
			// appendOpenRoutedWorkUnique never markReadyAssigned (see the
			// skipReadyAssignees note below), and releaseOrphanedPoolAssignments'
			// own live re-read (liveWorkAssignmentStillReleasable) skips it.
			start = pass.now()
			openRouted, err := reads.Cached(source.store, beads.ListQuery{Status: "open"})
			pass.read(read("list_open", demandReadTierCached), start, len(openRouted), err)
			if err == nil {
				appendOpenRoutedWorkUnique(&result, &resultStores, &resultStoreRefs, openRouted, seen, source.store, source.ref)
			} else {
				errs = append(errs, fmt.Errorf("List(open): %w", err))
				if beads.IsPartialResult(err) && len(openRouted) > 0 {
					appendOpenRoutedWorkUnique(&result, &resultStores, &resultStoreRefs, openRouted, seen, source.store, source.ref)
				}
			}
			results[idx] = storeAssignedWorkResult{ref: source.ref, beads: result, stores: resultStores, storeRefs: resultStoreRefs, readyIDs: readyIDs, errs: errs}
		}()
	}
	wg.Wait()

	var result []beads.Bead
	var resultStores []beads.Store
	var resultStoreRefs []string
	// readyAssigned is the store-scoped wake-demand verdict so neither the awake
	// bridge nor the assignee-probe-skip set below can mistake a blocked open
	// rig bead for a ready city bead with the same ID. It is keyed by store ref
	// + bead ID (storeScopedBeadKey).
	readyAssigned := make(map[storeScopedBeadKey]bool)
	var partial bool
	for _, r := range results {
		result = append(result, r.beads...)
		resultStores = append(resultStores, r.stores...)
		resultStoreRefs = append(resultStoreRefs, r.storeRefs...)
		for id := range r.readyIDs {
			readyAssigned[storeScopedBeadKey{StoreRef: r.ref, ID: id}] = true
		}
		logAssignedWorkErrs(r.errs)
		partial = partial || len(r.errs) > 0
	}
	if partial {
		cache.markReleaseInputsPartial()
	}
	// Skip the Ready handoff probe only for assignees that already have a
	// GENUINELY-ready captured bead in that store (in-progress, molecule root,
	// or a prior Ready() match) — never for an assignee whose only captured
	// bead came from the open-routed orphan-release pass. Those beads carry no
	// readiness verdict; skipping their assignee would silently treat blocked
	// work as live demand. The lookup is store-scoped (result and
	// resultStoreRefs are index-aligned), so a ready bead in one store cannot
	// suppress the Ready probe for a same-ID assignee in another store.
	skipReadyAssignees := readyCapturedAssigneeSet(result, resultStoreRefs, readyAssigned)
	expandSkipAssigneesWithSessionIdentities(skipReadyAssignees, sessionBeads)
	closedNamedStore := cityStore
	if cache != nil && cache.sessions.Store != nil {
		closedNamedStore = cache.sessions.Store
	}
	assignees := readyAssignedWorkAssignees(cfg, closedNamedStore, sessionBeads, skipReadyAssignees, pass, point, reads)
	if len(skipReadyAssignees) > 0 && len(assignees) == 0 {
		return result, resultStores, resultStoreRefs, readyAssigned, partial
	}

	readyResults := make([]storeAssignedWorkResult, len(stores))
	for idx, source := range stores {
		idx, source := idx, source
		label := pass.leg(source.store, source.ref)
		wg.Add(1)
		go func() {
			defer wg.Done()
			var panicked error
			defer func() {
				if panicked != nil {
					readyResults[idx] = storeAssignedWorkResult{ref: source.ref, errs: []error{panicked}}
				}
			}()
			defer recoverLeg(&panicked, "assigned work ready leg "+label, log.Writer())
			var ready []beads.Bead
			var err error
			var errs []error
			if len(assignees) == 0 {
				ready, err = cache.liveReady(source.store, label, beads.ReadyQuery{Limit: reads.ReadyLimit(cfg)})
				if err != nil {
					errs = append(errs, fmt.Errorf("Ready(): %w", err))
				}
			} else {
				for _, assignee := range assignees {
					part, partErr := cache.liveReady(source.store, label, beads.ReadyQuery{Assignee: assignee, Limit: reads.ReadyLimit(cfg)})
					if partErr != nil {
						errs = append(errs, fmt.Errorf("Ready(assignee=%q): %w", assignee, partErr))
					}
					ready = append(ready, part...)
				}
			}
			var readyBeads []beads.Bead
			var readyStores []beads.Store
			var readyStoreRefs []string
			readyIDs := make(map[string]bool)
			seen := make(map[string]struct{})
			appendAssignedUnique(&readyBeads, &readyStores, &readyStoreRefs, readyIDs, ready, seen, source.store, source.ref)
			readyResults[idx] = storeAssignedWorkResult{ref: source.ref, beads: readyBeads, stores: readyStores, storeRefs: readyStoreRefs, readyIDs: readyIDs, errs: errs}
		}()
	}
	wg.Wait()
	for _, r := range readyResults {
		result = append(result, r.beads...)
		resultStores = append(resultStores, r.stores...)
		resultStoreRefs = append(resultStoreRefs, r.storeRefs...)
		for id := range r.readyIDs {
			readyAssigned[storeScopedBeadKey{StoreRef: r.ref, ID: id}] = true
		}
		logAssignedWorkErrs(r.errs)
		partial = partial || len(r.errs) > 0
	}
	return result, resultStores, resultStoreRefs, readyAssigned, partial
}

// logAssignedWorkErrs logs one leg's assigned-work read failures, each of
// which makes the collection partial. A live read the backoff skipped is left
// out: the backoff logs it once per window (demandLiveBackoff), and the Ready
// pass would repeat it once per assignee on every pass.
func logAssignedWorkErrs(errs []error) {
	for _, err := range errs {
		if errors.Is(err, errDemandLiveReadBackedOff) {
			continue
		}
		log.Printf("collectAssignedWorkBeads: %v", err)
	}
}

func assignedWorkReadyLimit(cfg *config.City) int {
	if cfg == nil {
		return config.DefaultMaxWakesPerTick
	}
	return cfg.Daemon.MaxWakesPerTickOrDefault()
}

// readyCapturedAssigneeSet returns the assignees of work beads that have
// already been captured WITH a readiness verdict in their own store (their
// store-scoped key is in readyAssigned): in-progress work, assigned molecule
// roots, and any prior Ready() match. Beads captured only by the open-routed
// orphan-release pass are excluded, so their assignee is still probed by the
// Ready handoff pass rather than assumed ready by virtue of having been
// collected. The readiness lookup is store-scoped: a ready bead in one store
// never marks a same-ID blocked bead's assignee in another store as
// already-ready (storeScopedBeadKey). work and storeRefs are index-aligned.
func readyCapturedAssigneeSet(work []beads.Bead, storeRefs []string, readyAssigned map[storeScopedBeadKey]bool) map[string]struct{} {
	if len(work) == 0 {
		return nil
	}
	result := make(map[string]struct{})
	for i, bead := range work {
		assignee := strings.TrimSpace(bead.Assignee)
		if assignee == "" {
			continue
		}
		if bead.Status != "open" && bead.Status != "in_progress" {
			continue
		}
		// Fail safe (probe rather than skip) when the index-aligned store ref
		// is missing, so a short slice never suppresses a real Ready probe.
		if i >= len(storeRefs) {
			continue
		}
		if !readyAssigned[storeScopedBeadKey{StoreRef: storeRefs[i], ID: bead.ID}] {
			continue
		}
		result[assignee] = struct{}{}
	}
	return result
}

func expandSkipAssigneesWithSessionIdentities(skip map[string]struct{}, sessionBeads *sessionBeadSnapshot) {
	if len(skip) == 0 || sessionBeads == nil {
		return
	}
	for _, info := range sessionBeads.OpenInfos() {
		ids := sessionBeadAssigneeIdentitiesInfo(info)
		matched := false
		for _, id := range ids {
			if _, ok := skip[id]; ok {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		for _, id := range ids {
			skip[id] = struct{}{}
		}
	}
}

// sessionsStore is the session-class store the closed named-session index is
// built from (collectAssignedWorkBeadsWithStores: the pass's leading store,
// or the one its cache names).
func readyAssignedWorkAssignees(cfg *config.City, sessionsStore beads.Store, sessionBeads *sessionBeadSnapshot, skip map[string]struct{}, pass *demandPassTrace, point string, reads demandReads) []string {
	seen := make(map[string]struct{})
	var result []string
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		if _, ok := skip[value]; ok {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	if sessionBeads != nil {
		for _, info := range sessionBeads.OpenInfos() {
			if info.Closed {
				continue
			}
			for _, id := range sessionBeadAssigneeIdentitiesForConfigInfo(info, cfg) {
				add(id)
			}
		}
	}
	if cfg != nil {
		cityName := config.EffectiveCityName(cfg, "")
		hasOnDemand := false
		for i := range cfg.NamedSessions {
			if cfg.NamedSessions[i].Mode == "on_demand" {
				hasOnDemand = true
				break
			}
		}
		// One batched read for every configured named session's closed-phantom
		// lookup below, instead of the store.List-per-identity loop this
		// replaced (ga-0t7qjl: 109 serial bd calls, +155s, on this city).
		// Built only when an on_demand session actually exists to consult it —
		// a city with zero (or only always-mode) named sessions must not pay
		// this store read at all (ga-bequ8d).
		var closedIdx session.ClosedNamedSessionBeadIndex
		if hasOnDemand {
			// The error feeds only the trace record. A hard failure leaves the
			// index empty, so every Find below reports no match and each
			// on_demand identity is still probed under its qualified name; a
			// partial read keeps the rows it did get.
			start := pass.now()
			var idxErr error
			closedIdx, idxErr = demandReadsOrLegacy(reads).ClosedNamedIndex(sessionsStore)
			pass.read(demandStoreRead{point: point, leg: pass.storeLabel(sessionsStore, "city"), op: "closed_named_index", tier: demandReadTierCached}, start, -1, idxErr)
		}
		for i := range cfg.NamedSessions {
			if cfg.NamedSessions[i].Mode != "on_demand" {
				continue
			}
			identity := cfg.NamedSessions[i].QualifiedName()
			add(identity)
			// A closed phantom session bead for this identity means the
			// on-demand session's own ready-assigned work is now filed under
			// its runtime session name (#5231's assignee form), not the
			// qualified identity above — enumerate that form too, or it is
			// never queried and the work never re-materializes a session.
			if _, ok := closedIdx.Find(identity); ok {
				add(config.NamedSessionRuntimeName(cityName, cfg.Workspace, identity))
			}
		}
	}
	return result
}

// convergedRoutedWorkBinding reports the one class binding a city serves ALL
// its routed work from, or nil when it serves any of it from a work ledger.
//
// The question is answered from the residency plan, not from config: the legs
// come from routedWorkStoreCandidates, the same set collectOpenUnassignedRoutedWork
// reads, so demand and collection cannot disagree about where routed work is.
// A converged split narrows (storeref.Narrow, runtime plane) to nothing but its
// binding legs, so "every leg is a class ref" IS "this city is converged"; a
// city that relocates nothing keeps its work leg and answers nil.
//
// Two bindings would mean a per-class fan-out no constructor in this build
// produces (TestTopologyConstructorsServeOnlyTheWholeSplit); until one can,
// a plan that named more than one store gets the same conservative nil as a
// legacy city rather than a guess about which one holds control work.
func convergedRoutedWorkBinding(
	cityPath string,
	cfg *config.City,
	store beads.Store,
	rigStores map[string]beads.Store,
	suspendedRigPaths map[string]bool,
) beads.Store {
	legs, err := routedWorkStoreCandidates(cityPath, cfg, store, rigStores, suspendedRigPaths, censusRefScoped)
	// An unresolvable topology takes the same conservative nil as a legacy city:
	// fall back to the legacy target rather than guess a store. The error is not
	// swallowed — collectOpenUnassignedRoutedWork resolves this same leg set later
	// in this build and reports it there.
	if err != nil || len(legs) == 0 {
		return nil
	}
	var binding beads.Store
	for _, leg := range legs {
		if leg.store == nil || !storeref.IsClassRef(leg.ref) {
			return nil
		}
		if binding != nil && leg.store != binding {
			return nil
		}
		binding = leg.store
	}
	return binding
}

// ownScaleCheckTarget picks the store a pool's default demand probe reads.
//
// It is its own scope's ledger — except for a store-scoped control dispatcher
// on a city converged onto a class binding, where every scope's control rows
// live in the binding and the rig work ledger the dispatcher is named after
// holds none of them. There the target is the binding under the CITY store key,
// byte-for-byte the target the city's own dispatcher already gets: the binding
// is a city-scope store serving every scope, demand keys normalize class refs
// onto "city" anyway (normalizeDemandStoreRef), and one store key means one
// store group, listed once per tick for every dispatcher template — rows are
// attributed to templates by route, not by store.
//
// This does not widen anyone's probe. A dispatcher still reads exactly one
// store; it is just the one its rows live in.
func ownScaleCheckTarget(
	cityPath string,
	cfg *config.City,
	agentCfg *config.Agent,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
	controlBinding beads.Store,
	storeScopedControlDispatcher bool,
) defaultScaleCheckTarget {
	if storeScopedControlDispatcher && controlBinding != nil {
		return defaultScaleCheckTarget{
			template: agentCfg.QualifiedName(),
			storeKey: "city",
			store:    controlBinding,
			// The binding serves every scope's control rows.
			classBinding: true,
		}
	}
	return defaultScaleCheckTargetForAgent(cityPath, cfg, agentCfg, cityStore, rigStores)
}

// defaultScaleCheckTargetForAgent points a pool at its own scope's ledger: the
// rig store for a Dir-scoped agent, the city store otherwise. A control
// dispatcher on a split city is the documented exception — see
// ownScaleCheckTarget, which is what the agent loop calls.
func defaultScaleCheckTargetForAgent(
	cityPath string,
	cfg *config.City,
	agentCfg *config.Agent,
	cityStore beads.Store,
	rigStores map[string]beads.Store,
) defaultScaleCheckTarget {
	target := defaultScaleCheckTarget{
		template: agentCfg.QualifiedName(),
		storeKey: "city",
		store:    cityStore,
	}
	rigName := configuredRigName(cityPath, agentCfg, cfg.Rigs)
	if rigName == "" {
		return target
	}
	target.storeKey = "rig:" + rigName
	if rigStores != nil {
		if rigStore := rigStores[rigName]; rigStore != nil {
			target.store = rigStore
			return target
		}
	}
	target.store = nil
	target.err = fmt.Errorf("default scale_check %s: rig store %q unavailable", target.template, rigName)
	return target
}

// defaultScaleCheckCounts reports ready, unassigned, routed work as fresh
// generic pool demand. Assigned beads are handled by assigned-work collection
// and named-session demand so they are intentionally excluded here. It has no
// production caller that needs gc.routed_to instance-suffix normalization, so
// it passes a nil cfg through to defaultScaleCheckCountsAndDemand; callers
// that need normalization should call defaultScaleCheckCountsAndDemand
// directly with a real *config.City.
func defaultScaleCheckCounts(targets []defaultScaleCheckTarget) (map[string]int, map[string]bool, []error) {
	counts, _, partialTemplates, errs := defaultScaleCheckCountsAndDemand(nil, targets)
	return counts, partialTemplates, errs
}

func defaultScaleCheckCountsAndDemand(cfg *config.City, targets []defaultScaleCheckTarget, caches ...*readyDemandCache) (map[string]int, map[string]scaleCheckDemand, map[string]bool, []error) {
	cache := optionalReadyDemandCache(caches)
	counts := make(map[string]int, len(targets))
	demand := make(map[string]scaleCheckDemand, len(targets))
	if len(targets) == 0 {
		return counts, demand, nil, nil
	}

	type scaleStoreGroup struct {
		store        beads.Store
		storeKey     string
		classBinding bool
		templates    map[string]struct{}
		// byTemplate is the group's ready rows bucketed by the template each one
		// is servable to, in the store's own order.
		byTemplate map[string][]beads.Bead
	}
	// A group is one (key, store) pair: on a split city the work ledger and the
	// binding both count under "city", and they are two stores to read, not one.
	type scaleStoreGroupKey struct {
		key   string
		store beads.Store
	}
	groups := make(map[scaleStoreGroupKey]*scaleStoreGroup)
	var groupOrder []*scaleStoreGroup
	// templateGroups is each template's groups in the order its targets name
	// them — the leg order — so the per-template dedup below is first-leg-wins,
	// as on the claim side, rather than map-iteration order.
	templateGroups := make(map[string][]*scaleStoreGroup)
	var templateOrder []string
	var errs []error
	var partialTemplates map[string]bool
	for _, target := range targets {
		template := strings.TrimSpace(target.template)
		if template == "" {
			continue
		}
		counts[template] = 0
		if target.err != nil {
			errs = append(errs, target.err)
			partialTemplates = markScaleCheckPartialTemplate(partialTemplates, template)
		}
		if target.store == nil {
			if target.err == nil {
				errs = append(errs, fmt.Errorf("default scale_check %s: store unavailable", template))
			}
			partialTemplates = markScaleCheckPartialTemplate(partialTemplates, template)
			continue
		}
		key := strings.TrimSpace(target.storeKey)
		if key == "" {
			key = fmt.Sprintf("%p", target.store)
		}
		gk := scaleStoreGroupKey{key: key, store: target.store}
		group := groups[gk]
		if group == nil {
			group = &scaleStoreGroup{store: target.store, storeKey: key, classBinding: target.classBinding, templates: make(map[string]struct{})}
			groups[gk] = group
			groupOrder = append(groupOrder, group)
		}
		if _, seen := group.templates[template]; !seen {
			group.templates[template] = struct{}{}
			if _, known := templateGroups[template]; !known {
				templateOrder = append(templateOrder, template)
			}
			templateGroups[template] = append(templateGroups[template], group)
		}
	}

	// The counting pass dedups bead IDs per template ACROSS store groups,
	// first group in the template's leg order wins. On a split city the work
	// ledger and the binding are both city legs, and a migrated row co-resident
	// in both resolves to the ledger's copy — as it does for `gc ready`.
	// Bead IDs are unique within a deployment, so a legitimate cross-store
	// union never collides — but when a rig store aliases the city store as a
	// distinct Store object (pointer inequality passes: a legacy unscoped
	// file-store layout, or a rig dir whose missing .beads resolves bd's
	// walk-up to the city DB), the same beads appear in both the "rig:<name>"
	// and "city" groups and would double the template's demand. With the city
	// probe no longer cold-gated, that double-count would be a persistent
	// warm condition rather than a one-tick wake overshoot, so dedup by ID.
	for _, group := range groupOrder {
		key := group.storeKey
		// Ready()/CachedReady() iteration surfaces actionable work
		// matched against gc.routed_to/gc.run_target. Formula orders that
		// should wake pools must create an actionable root, such as a
		// vapor/root-only wisp. Molecule containers and formula step
		// beads remain hidden by readyExcludeTypes.
		ready, readyErr := cache.controllerDemandReady(group.store, cache.storeLabel(group.store, key))
		if readyErr != nil {
			errs = append(errs, fmt.Errorf("default scale_check %s templates=%s: Ready(): %w", key, strings.Join(sortedStringSet(group.templates), ","), readyErr))
			partialTemplates = markScaleCheckPartialSet(partialTemplates, group.templates)
			if !beads.IsPartialResult(readyErr) {
				ready = nil
			}
		}
		for _, b := range ready {
			// AGREEMENT: count only rows a T-worker's own query would serve it.
			// A routed epic, a bead on a dispatch hold, or a slot-suffixed route
			// is not capacity demand — it is a seat that spawns, reads empty and
			// drains, every tick, forever. See demand_serve_predicate.go.
			template, servable := demandServableForTemplates(cfg, b, group.templates)
			if !servable {
				continue
			}
			if group.byTemplate == nil {
				group.byTemplate = make(map[string][]beads.Bead)
			}
			group.byTemplate[template] = append(group.byTemplate[template], b)
		}
	}
	for _, template := range templateOrder {
		seen := make(map[string]struct{})
		var rows []beads.Bead
		rowStoreKeys := make(map[string]string)
		rowBindingResident := make(map[string]bool)
		for _, group := range templateGroups[template] {
			for _, b := range group.byTemplate[template] {
				if _, dup := seen[b.ID]; dup {
					continue
				}
				seen[b.ID] = struct{}{}
				rows = append(rows, b)
				rowStoreKeys[b.ID] = group.storeKey
				rowBindingResident[b.ID] = group.classBinding
			}
		}
		// The claim reader merges these legs and serves them in the canonical
		// ready order, bounded (routedReadyTierCommand); a concatenation of the
		// legs is not that order. Name demand in the order the claim window
		// serves it, so the seat placed for a bead finds it in its window.
		beads.SortBeadsReadyOrder(rows)
		for rank, b := range rows {
			storeKey := rowStoreKeys[b.ID]
			spec, specErr := worktreeSpecForBead(b, storeKey)
			// A seat for a row bound to a managed worktree starts in that
			// worktree and takes only that row, so it is useful only while
			// the row is inside the claim window the seat reads. Behind the
			// window it would be served only rows bound elsewhere, drain
			// no_work, and be placed again next pass. Such a row is demand
			// once claims advance the window to it. A row bound to no
			// worktree stays demand at any rank: any seat in the pool's own
			// directory can claim it.
			if specErr == nil && spec != nil && rank >= config.RoutedReadyClaimWindow {
				continue
			}
			counts[template]++
			entry := demand[template]
			entry.Count++
			entry.WorkBeadIDs = append(entry.WorkBeadIDs, b.ID)
			if entry.Titles == nil {
				entry.Titles = make(map[string]string)
			}
			entry.Titles[b.ID] = b.Title
			if pack := strings.TrimSpace(b.Metadata[beadmeta.PackMetadataKey]); pack != "" {
				if entry.Packs == nil {
					entry.Packs = make(map[string]string)
				}
				entry.Packs[b.ID] = pack
			}
			if workspace := strings.TrimSpace(b.Metadata[beadmeta.PackWorkspaceMetadataKey]); workspace != "" {
				if entry.Workspaces == nil {
					entry.Workspaces = make(map[string]string)
				}
				entry.Workspaces[b.ID] = workspace
			}
			if entry.StoreRefs == nil {
				entry.StoreRefs = make(map[string]string)
			}
			entry.StoreRefs[b.ID] = storeKey
			if rowBindingResident[b.ID] {
				if entry.BindingResident == nil {
					entry.BindingResident = make(map[string]bool)
				}
				entry.BindingResident[b.ID] = true
			}
			if specErr != nil {
				if entry.WorktreeErrors == nil {
					entry.WorktreeErrors = make(map[string]string)
				}
				entry.WorktreeErrors[b.ID] = specErr.Error()
			} else if spec != nil {
				if entry.WorktreeSpecs == nil {
					entry.WorktreeSpecs = make(map[string]*worktree.Spec)
				}
				entry.WorktreeSpecs[b.ID] = spec
			}
			if parentSID := strings.TrimSpace(b.Metadata[beadmeta.BrainParentSIDMetadataKey]); parentSID != "" {
				if entry.ParentSIDs == nil {
					entry.ParentSIDs = make(map[string]string)
				}
				entry.ParentSIDs[b.ID] = parentSID
			}
			demand[template] = entry
		}
	}
	return counts, demand, partialTemplates, errs
}

// collectedDemand is what one demand pass's collectors read: custom
// scale_check counts, default-probe counts and demand, the open unassigned
// routed collection, and default named-session partials. mergeCollectedDemand
// turns it into the pass's demand without further reads, so legacy's demand
// pass and the v2 allocator merge demand with one function.
type collectedDemand struct {
	// CustomCounts and CustomPartials are the custom scale_check results
	// (evaluatePendingPoolsMap).
	CustomCounts   map[string]int
	CustomPartials map[string]bool
	// DefaultProbed reports that default-probe targets existed, so the
	// default counts, demand and partials below were read.
	DefaultProbed   bool
	DefaultCounts   map[string]int
	DefaultDemand   map[string]scaleCheckDemand
	DefaultPartials map[string]bool
	// ColdWakeTemplates and NamedOnDemandTemplates clamp default demand to 1
	// (demandTargets).
	ColdWakeTemplates      map[string]bool
	NamedOnDemandTemplates map[string]bool
	// NameOnlyTemplates take default demand only as the work bead ids of
	// their custom count's seats (demandTargets.nameOnlyTemplates).
	NameOnlyTemplates map[string]bool
	// UnassignedRouted, UnassignedRoutedRefs and UnassignedRoutedPartial are
	// collectOpenUnassignedRoutedWork's index-aligned rows, after the route
	// repairs the caller applies.
	UnassignedRouted        []beads.Bead
	UnassignedRoutedRefs    []string
	UnassignedRoutedPartial bool
	// NamedPartials are defaultNamedSessionDemand's partial templates.
	NamedPartials map[string]bool
}

// mergedDemand is one pass's demand: the merged scale-check counts and
// demand provenance, each partial-template set, the ready unassigned routed
// work the counts selected, and the rows it names no seat for.
type mergedDemand struct {
	ScaleCheckCounts          map[string]int
	ScaleCheckDemand          map[string]scaleCheckDemand
	PoolScaleCheckPartial     map[string]bool
	PoolPartialRetention      map[string]bool
	NamedScaleCheckPartial    map[string]bool
	ScaleCheckPartial         map[string]bool
	ReadyUnassignedRouted     []beads.Bead
	ReadyUnassignedRoutedRefs []string
	// NameRefusals are the rows a name-only template's seats are not named
	// for because their worktree evidence is unusable, by template and in
	// claim order (withoutUnplaceableNames). Each pass reports them as
	// realization reports a named request whose evidence it refuses.
	NameRefusals []unplaceableName
}

// unplaceableName is a row of a name-only template whose worktree evidence is
// unusable (scaleCheckDemand.WorktreeErrors): a seat named for it could not
// be placed, so the merge names none for it (mergedDemand.NameRefusals).
type unplaceableName struct {
	Template      string
	WorkBeadID    string
	WorktreeError string
}

// err is the refusal realization reports for a request naming the row
// (verifiedPoolTriggerWorkDir).
func (u unplaceableName) err() error {
	return fmt.Errorf("%w invalid: %s", errPoolTriggerWorktreeEvidence, u.WorktreeError)
}

// withoutUnplaceableNames returns template's demand d without the rows whose
// worktree evidence the probe found unusable (WorktreeErrors), and those rows:
// a seat named for one could not be placed, so a name-only template names the
// next row instead. A row whose worktree fails verification at realization
// keeps its name; its seat then starts unnamed (nameOnlyFallback).
func withoutUnplaceableNames(template string, d scaleCheckDemand) (scaleCheckDemand, []unplaceableName) {
	if len(d.WorktreeErrors) == 0 {
		return d, nil
	}
	var refused []unplaceableName
	kept := make([]string, 0, len(d.WorkBeadIDs))
	for _, id := range d.WorkBeadIDs {
		if worktreeErr := strings.TrimSpace(d.WorktreeErrors[id]); worktreeErr != "" {
			refused = append(refused, unplaceableName{Template: template, WorkBeadID: id, WorktreeError: worktreeErr})
			continue
		}
		kept = append(kept, id)
	}
	d.WorkBeadIDs, d.Count = kept, len(kept)
	return d, refused
}

// mergeCollectedDemand merges one pass's collected demand. It does no I/O and
// never edits in's maps or rows.
func mergeCollectedDemand(cfg *config.City, in collectedDemand) mergedDemand {
	controlDispatcherOpenDemand := openControlDispatcherDemand(cfg, in.UnassignedRouted)
	scaleCheckCounts := maps.Clone(in.CustomCounts)
	poolScaleCheckPartialTemplates := maps.Clone(in.CustomPartials)
	var scaleCheckDemandByTemplate map[string]scaleCheckDemand
	var nameRefusals []unplaceableName
	// Templates that both DECLARED their custom scale_check authoritative and
	// produced a clean answer on THIS pass. A template qualifies only if its
	// check ran to completion: a partial (non-zero exit, timeout, unbuildable
	// env) is explicitly NOT a clean zero, and keeps falling through to the
	// cold-wake probe.
	authoritativeScaleCheck := make(map[string]bool, len(in.CustomCounts))
	for template := range in.CustomCounts {
		if in.CustomPartials[template] {
			continue
		}
		if agent := findAgentByTemplate(cfg, template); agent != nil && agent.ScaleCheckAuthoritative {
			authoritativeScaleCheck[template] = true
		}
	}
	if in.DefaultProbed {
		defaultPartials := in.DefaultPartials
		if len(in.NameOnlyTemplates) > 0 {
			defaultPartials = maps.Clone(defaultPartials)
			maps.DeleteFunc(defaultPartials, func(template string, _ bool) bool { return in.NameOnlyTemplates[template] })
		}
		poolScaleCheckPartialTemplates = mergeScaleCheckPartialTemplates(poolScaleCheckPartialTemplates, defaultPartials)
		if scaleCheckCounts == nil {
			scaleCheckCounts = make(map[string]int)
		}
		scaleCheckDemandByTemplate = make(map[string]scaleCheckDemand)
		for template, count := range in.DefaultCounts {
			if in.NameOnlyTemplates[template] {
				// The custom count is authoritative; the probe's rows, in
				// claim order, only name the work of that many seats, and
				// only rows a seat can be placed for.
				placeable, refused := withoutUnplaceableNames(template, in.DefaultDemand[template])
				named := mergeScaleCheckDemand(scaleCheckDemandByTemplate[template], placeable, scaleCheckCounts[template])
				named.NameOnly = true
				scaleCheckDemandByTemplate[template] = named
				nameRefusals = append(nameRefusals, refused...)
				continue
			}
			// A cold-pool wake probe only wakes the pool from zero; clamp its
			// contribution to 1 so it never overrides a custom scale_check's
			// authoritative count for the same template.
			//
			// Clamping alone does not deliver that promise. The merge below is
			// a max(), so clamping to 1 stops the probe overriding a custom
			// count of 2+ but NOT a custom count of 0: max(0,1) is 1. A custom
			// check could therefore never answer "no demand" while its pool was
			// cold, which is the only time this probe runs. The pool drained to
			// zero, the next pass's probe woke it again, and the woken worker
			// found the work its own check had already judged unactionable and
			// drained: in production, 43 spawn/drain cycles in 40 minutes, about
			// one cold start every 30s, for as long as the work stayed parked.
			// The probe counts Ready() work matched on gc.routed_to, so it
			// cannot see the pool-specific state the custom check exists to
			// read.
			//
			// The probe is NOT wrong to raise a zero in general: a rig-scoped
			// check cannot see work routed to it that lives in the city store,
			// and without the probe such a pool would never wake at all
			// (TestBuildDesiredState_ScaleFromZero_CrossRig). The two cases are
			// told apart by whether the check reads the store the work is in,
			// which only the city declaring the pool can know, so this is
			// opt-in per agent via scale_check_authoritative, and every pool
			// that does not set it keeps the previous behavior.
			//
			// A check that failed is still not a zero: it stays partial, falls
			// through to the probe, and reports the probe's demand exactly as
			// before (the existing partial-demand guard still decides whether a
			// fresh session is created). Suppressing a wake on a count we do not
			// trust would strand routed work with no claimant.
			if in.ColdWakeTemplates[template] && count > 1 {
				count = 1
			}
			// An authoritative check's count is the last word: the probe may name
			// work for at most that many seats and never raises the count, so a clean
			// 0 contributes nothing (mergeScaleCheckDemand ignores count <= 0) while a
			// positive answer still carries the probe's work/worktree provenance.
			if in.ColdWakeTemplates[template] && authoritativeScaleCheck[template] && count > scaleCheckCounts[template] {
				count = scaleCheckCounts[template]
			}
			// An on_demand named-session backing template is a singleton: one pool
			// slot is enough to drain N queued routed tasks sequentially. Clamp to
			// 1 so N unassigned gc.routed_to beads do not spawn {name}-N phantoms.
			if in.NamedOnDemandTemplates[template] && count > 1 {
				count = 1
			}
			if count > scaleCheckCounts[template] {
				scaleCheckCounts[template] = count
			}
			scaleCheckDemandByTemplate[template] = mergeScaleCheckDemand(scaleCheckDemandByTemplate[template], in.DefaultDemand[template], count)
		}
	}
	poolPartialRetentionTemplates := mergeScaleCheckPartialTemplates(nil, poolScaleCheckPartialTemplates)
	if len(controlDispatcherOpenDemand) > 0 {
		if scaleCheckCounts == nil {
			scaleCheckCounts = make(map[string]int)
		}
		for template, hasDemand := range controlDispatcherOpenDemand {
			if hasDemand && scaleCheckCounts[template] < 1 {
				scaleCheckCounts[template] = 1
			}
		}
	}
	if in.UnassignedRoutedPartial {
		// The unassigned-routed live read failed, so controlDispatcherOpenDemand
		// above is a partial (possibly empty) view — not proof of zero demand.
		// Mark every deterministic control-dispatcher template for retention so
		// a running dispatcher survives this tick. This is intentionally not a
		// create-suppression marker: another healthy store may have proved real
		// control demand that justifies starting a cold dispatcher (gc-ft31x.2).
		poolPartialRetentionTemplates = markControlDispatcherTemplatesPartial(cfg, poolPartialRetentionTemplates)
	}
	ready, readyRefs := selectReadyUnassignedRoutedWork(in.UnassignedRouted, in.UnassignedRoutedRefs, scaleCheckDemandByTemplate)
	namedScaleCheckPartialTemplates := mergeScaleCheckPartialTemplates(nil, in.NamedPartials)
	scaleCheckPartialTemplates := mergeScaleCheckPartialTemplates(nil, poolPartialRetentionTemplates)
	scaleCheckPartialTemplates = mergeScaleCheckPartialTemplates(scaleCheckPartialTemplates, namedScaleCheckPartialTemplates)
	sort.SliceStable(nameRefusals, func(i, j int) bool { return nameRefusals[i].Template < nameRefusals[j].Template })
	return mergedDemand{
		ScaleCheckCounts:          scaleCheckCounts,
		ScaleCheckDemand:          scaleCheckDemandByTemplate,
		PoolScaleCheckPartial:     poolScaleCheckPartialTemplates,
		PoolPartialRetention:      poolPartialRetentionTemplates,
		NamedScaleCheckPartial:    namedScaleCheckPartialTemplates,
		ScaleCheckPartial:         scaleCheckPartialTemplates,
		ReadyUnassignedRouted:     ready,
		ReadyUnassignedRoutedRefs: readyRefs,
		NameRefusals:              nameRefusals,
	}
}

func mergeScaleCheckDemand(existing, incoming scaleCheckDemand, count int) scaleCheckDemand {
	if count <= 0 || len(incoming.WorkBeadIDs) == 0 {
		return existing
	}
	limit := count
	if limit > len(incoming.WorkBeadIDs) {
		limit = len(incoming.WorkBeadIDs)
	}
	if existing.StoreRefs == nil && len(incoming.StoreRefs) > 0 {
		existing.StoreRefs = make(map[string]string, len(incoming.StoreRefs))
	}
	if existing.Titles == nil && len(incoming.Titles) > 0 {
		existing.Titles = make(map[string]string, len(incoming.Titles))
	}
	if existing.Packs == nil && len(incoming.Packs) > 0 {
		existing.Packs = make(map[string]string, len(incoming.Packs))
	}
	if existing.Workspaces == nil && len(incoming.Workspaces) > 0 {
		existing.Workspaces = make(map[string]string, len(incoming.Workspaces))
	}
	if existing.ParentSIDs == nil && len(incoming.ParentSIDs) > 0 {
		existing.ParentSIDs = make(map[string]string, len(incoming.ParentSIDs))
	}
	if existing.BindingResident == nil && len(incoming.BindingResident) > 0 {
		existing.BindingResident = make(map[string]bool, len(incoming.BindingResident))
	}
	if existing.WorktreeSpecs == nil && len(incoming.WorktreeSpecs) > 0 {
		existing.WorktreeSpecs = make(map[string]*worktree.Spec, len(incoming.WorktreeSpecs))
	}
	if existing.WorktreeErrors == nil && len(incoming.WorktreeErrors) > 0 {
		existing.WorktreeErrors = make(map[string]string, len(incoming.WorktreeErrors))
	}
	for _, id := range incoming.WorkBeadIDs[:limit] {
		if strings.TrimSpace(id) == "" {
			continue
		}
		existing.WorkBeadIDs = append(existing.WorkBeadIDs, id)
		if incoming.Titles != nil {
			existing.Titles[id] = incoming.Titles[id]
		}
		if incoming.Packs != nil {
			existing.Packs[id] = incoming.Packs[id]
		}
		if incoming.Workspaces != nil {
			existing.Workspaces[id] = incoming.Workspaces[id]
		}
		if incoming.StoreRefs != nil {
			existing.StoreRefs[id] = incoming.StoreRefs[id]
		}
		if incoming.BindingResident[id] {
			existing.BindingResident[id] = true
		}
		if incoming.ParentSIDs != nil {
			if sid := incoming.ParentSIDs[id]; sid != "" {
				existing.ParentSIDs[id] = sid
			}
		}
		if incoming.WorktreeSpecs != nil {
			if spec := incoming.WorktreeSpecs[id]; spec != nil {
				existing.WorktreeSpecs[id] = spec
			}
		}
		if incoming.WorktreeErrors != nil {
			if worktreeErr := incoming.WorktreeErrors[id]; worktreeErr != "" {
				existing.WorktreeErrors[id] = worktreeErr
			}
		}
	}
	existing.Count = len(existing.WorkBeadIDs)
	if existing.Count < count {
		existing.Count = count
	}
	return existing
}

func defaultNamedSessionDemand(targets []defaultScaleCheckTarget, _ *config.City, _ string, caches ...*readyDemandCache) (map[string]bool, map[string]bool, []error) {
	cache := optionalReadyDemandCache(caches)
	demand := make(map[string]bool)
	if len(targets) == 0 {
		return demand, nil, nil
	}

	type scaleStoreGroup struct {
		store     beads.Store
		storeKey  string
		templates map[string]struct{}
	}
	// Grouped by (key, store), as in defaultScaleCheckCountsAndDemand: a split
	// city's work ledger and binding both probe under "city", and a failed read
	// of either must mark the templates partial.
	type scaleStoreGroupKey struct {
		key   string
		store beads.Store
	}
	groups := make(map[scaleStoreGroupKey]*scaleStoreGroup)
	var groupOrder []*scaleStoreGroup
	var errs []error
	var partialTemplates map[string]bool
	for _, target := range targets {
		template := strings.TrimSpace(target.template)
		if template == "" {
			continue
		}
		if target.err != nil {
			errs = append(errs, target.err)
			partialTemplates = markScaleCheckPartialTemplate(partialTemplates, template)
		}
		if target.store == nil {
			if target.err == nil {
				errs = append(errs, fmt.Errorf("default scale_check %s: store unavailable", template))
			}
			partialTemplates = markScaleCheckPartialTemplate(partialTemplates, template)
			continue
		}
		key := strings.TrimSpace(target.storeKey)
		if key == "" {
			key = fmt.Sprintf("%p", target.store)
		}
		gk := scaleStoreGroupKey{key: key, store: target.store}
		group := groups[gk]
		if group == nil {
			group = &scaleStoreGroup{store: target.store, storeKey: key, templates: make(map[string]struct{})}
			groups[gk] = group
			groupOrder = append(groupOrder, group)
		}
		group.templates[template] = struct{}{}
	}

	// Named sessions are not inferred from gc.routed_to/gc.run_target.
	// A work item targets a named session by Assignee=<session id/name/alias>.
	// This probe remains only to mark named-session backing templates partial
	// when a default demand query is inconclusive, so existing named-session
	// beads are retained instead of swept on a store/query failure.
	for _, group := range groupOrder {
		key := group.storeKey
		_, err := cache.controllerDemandReady(group.store, cache.storeLabel(group.store, key))
		if err != nil {
			errs = append(errs, fmt.Errorf("default scale_check %s templates=%s: Ready(): %w", key, strings.Join(sortedStringSet(group.templates), ","), err))
			partialTemplates = markScaleCheckPartialSet(partialTemplates, group.templates)
			continue
		}
	}
	return demand, partialTemplates, errs
}

// controllerDemandRouteCandidates keeps controller-side readers compatible
// with pre-ga-eld2x workflow roots. It matches the shell claim/count shape:
// canonical gc.routed_to first, then gc.run_target only for workflow roots
// stamped before root routing switched to gc.routed_to.
//
// The gc.run_target half applies workflowRunTargetFallbackEligible, so the
// demand side counts exactly the roots hookClaimMatchesRoute will accept
// (#5900). Without it a fully-expanded root whose real children have all
// closed stays permanent capacity demand for a template whose own workers
// refuse the claim: the seat spawns, its hook reads empty, it drains, and the
// row is counted again next tick. The gate lives here rather than in
// legacyWorkflowRunTarget because route recovery and pool session naming read
// that helper for identity, not claimability, and must keep resolving an
// expanded root's target.
func controllerDemandRouteCandidates(b beads.Bead) []string {
	if workflowTopologyIsNonExecutable(b.Metadata[beadmeta.KindMetadataKey], b.Metadata[beadmeta.WorkflowExpandedMetadataKey]) {
		return nil
	}
	candidates := routedToAndLegacyWorkflowCandidates(b)
	if len(candidates) == 0 {
		return nil
	}
	if strings.TrimSpace(b.Metadata[beadmeta.RoutedToMetadataKey]) != "" {
		return candidates
	}
	// The lone remaining candidate is the legacy gc.run_target fallback.
	if !workflowRunTargetFallbackEligible(b) {
		return nil
	}
	return candidates
}

func openControlDispatcherDemand(cfg *config.City, workBeads []beads.Bead) map[string]bool {
	demand := make(map[string]bool)
	if cfg == nil || len(workBeads) == 0 {
		return demand
	}
	// Map every route a deterministic control dispatcher answers to — its
	// qualified name plus the pre-1.3 binding-stripped bare alias — back to its
	// canonical qualified template key. Pre-1.3 builds routed control beads to
	// the bare name; honoring it keeps in-flight work persisted across an
	// upgrade scaling the qualified dispatcher (keyed by the template name the
	// scaler matches).
	aliasToCanonical := make(map[string]string)
	for i := range cfg.Agents {
		if !config.IsDeterministicControlDispatcher(&cfg.Agents[i]) {
			continue
		}
		qualified := cfg.Agents[i].QualifiedName()
		aliasToCanonical[qualified] = qualified
		if bare := controlDispatcherBareRoute(qualified); bare != "" {
			if _, taken := aliasToCanonical[bare]; !taken {
				aliasToCanonical[bare] = qualified
			}
		}
	}
	if len(aliasToCanonical) == 0 {
		return demand
	}
	for _, wb := range workBeads {
		if wb.Status != "open" || strings.TrimSpace(wb.Assignee) != "" {
			continue
		}
		// A row the routed-ready query excludes (waiting on a person, or under
		// a dispatch hold) is served to no dispatcher, so it must not wake a
		// cold seat; a clean row alongside it still does. This uses the
		// dispatcher's own serve predicate, so a row it would be served always
		// still wakes it.
		if controlReadyLabelExcluded(wb.Labels) {
			continue
		}
		for _, candidate := range controllerDemandRouteCandidates(wb) {
			if canonical, ok := aliasToCanonical[candidate]; ok {
				demand[canonical] = true
				break
			}
		}
	}
	return demand
}

func markScaleCheckPartialTemplate(partials map[string]bool, template string) map[string]bool {
	template = strings.TrimSpace(template)
	if template == "" {
		return partials
	}
	if partials == nil {
		partials = make(map[string]bool)
	}
	partials[template] = true
	return partials
}

func markScaleCheckPartialSet(partials map[string]bool, templates map[string]struct{}) map[string]bool {
	for template := range templates {
		partials = markScaleCheckPartialTemplate(partials, template)
	}
	return partials
}

func mergeScaleCheckPartialTemplates(dst, src map[string]bool) map[string]bool {
	for template, partial := range src {
		if partial {
			dst = markScaleCheckPartialTemplate(dst, template)
		}
	}
	return dst
}

func effectivePoolPartialRetentionTemplates(result DesiredStateResult) map[string]bool {
	return mergeScaleCheckPartialTemplates(
		mergeScaleCheckPartialTemplates(nil, result.PoolScaleCheckPartialTemplates),
		result.PoolPartialRetentionTemplates,
	)
}

func sortedBoolMapKeys(values map[string]bool) []string {
	out := make([]string, 0, len(values))
	for value, include := range values {
		if include {
			out = append(out, value)
		}
	}
	sort.Strings(out)
	return out
}

func retainScaleCheckPartialPoolDesired(cfg *config.City, counts map[string]int, sessionBeads *sessionBeadSnapshot, partialTemplates map[string]bool) map[string]int {
	if len(partialTemplates) == 0 || sessionBeads == nil {
		return counts
	}
	retained := make(map[string]int)
	for _, info := range sessionBeads.OpenInfos() {
		// Adopted session beads can persist a legacy bound template identity;
		// normalize to the current canonical name before the membership check,
		// because partialTemplates is keyed canonically. Without this a transient
		// scale_check partial failure would drop legacy-bound pool sessions.
		template := normalizeAgentTemplateIdentity(cfg, strings.TrimSpace(info.Template))
		if !partialTemplates[template] || !isPoolManagedSessionInfo(info) || !scaleCheckPartialSessionRetainableInfo(info) {
			continue
		}
		retained[template]++
	}
	if len(retained) == 0 {
		return counts
	}
	if counts == nil {
		counts = make(map[string]int)
	}
	for template, count := range retained {
		if counts[template] < count {
			counts[template] = count
		}
	}
	return counts
}

// scaleCheckPartialSessionPreservableInfo preserves dormant affected-template
// beads during transient scale_check failures, but does not count them as awake
// demand. Sessions that are already mid-drain or past-drain
// (draining/drained/archived) are not preserved so a partial read cannot
// interrupt an in-progress drain lifecycle. It reads the raw state metadata
// (Info.MetadataState) and delegates the in-flight-create default case to
// isPendingPoolCreateInfo.
func scaleCheckPartialSessionPreservableInfo(i session.Info) bool {
	switch strings.TrimSpace(i.MetadataState) {
	case "", "active", "awake", "start-pending", "creating", "asleep", "stopped", "suspended", "quarantined":
		return true
	default:
		return isPendingPoolCreateInfo(i)
	}
}

// scaleCheckPartialSessionRetainableInfo counts active/awake affected-template
// beads as retained demand during transient scale_check failures. A fresh
// in-flight create that still holds an active pending_create_claim lease also
// counts as retained capacity; stale creates (lease expired/cleared) do not, so
// they stop inflating the desired count. It reads the raw state metadata
// (Info.MetadataState) and delegates the in-flight-create case to
// isPendingPoolCreateInfo.
func scaleCheckPartialSessionRetainableInfo(i session.Info) bool {
	switch strings.TrimSpace(i.MetadataState) {
	case "active", "awake":
		return true
	default:
		return isPendingPoolCreateInfo(i)
	}
}

func sortedStringSet(values map[string]struct{}) []string {
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func listBothTiersForControllerDemand(store beads.Store, query beads.ListQuery) ([]beads.Bead, error) {
	handles := beads.HandlesFor(store)
	rows, err := handles.Cached.List(query)
	if errors.Is(err, beads.ErrCacheUnavailable) {
		return handles.Live.List(query)
	}
	return rows, err
}

// listOpenForControllerDemandLive reads open work for the controller-demand and
// spawn-capacity paths on the LIVE tier so the backing store's raw-status filter
// runs. listBothTiersForControllerDemand serves a Status:"open" query from the
// cache (handles.Cached forces Live=false), which filters against the collapsed
// Bead.Status: mapBdStatus folds bd's blocked/deferred/review/testing into Gas
// City's "open", so a blocked bead is indistinguishable from ready work and
// would count as controller demand, re-entering dispatch (EB-42o8/gc-nz5i). Only
// a Live read reaches the backing store's server-side --status=open filter
// (BdStore passes it to bd; DoltliteReadStore matches WHERE status=?;
// NativeDoltStore pushes the raw status, nativeListPushesRawOpen), which
// excludes the raw blocked status. This extends the fix gc-4zb/#4395 applied to
// restoreCarriedWorkRoutes and the workflow projection to the controller-demand
// List reads. AllowScan opts into the intentional open-status population read;
// handles.Live unions the wisp step-bead tier (TierBoth). Correctness outranks
// latency on the demand path (see readyDemandCache): this pays one live
// backing-store read rather than over-counting blocked work as demand.
func listOpenForControllerDemandLive(store beads.Store) ([]beads.Bead, error) {
	return beads.HandlesFor(store).Live.List(beads.ControllerDemandRawOpenQuery())
}

func readyForControllerDemand(store beads.Store) ([]beads.Bead, error) {
	return readyForControllerDemandQuery(store, beads.ReadyQuery{})
}

func readyForControllerDemandQuery(store beads.Store, query beads.ReadyQuery) ([]beads.Bead, error) {
	query.TierMode = beads.TierBoth
	handles := beads.HandlesFor(store)
	rows, err := handles.Cached.Ready(query)
	if errors.Is(err, beads.ErrCacheUnavailable) {
		return handles.Live.Ready(query)
	}
	if !beads.HasExplicitHandles(store) {
		return rows, err
	}
	if err != nil && !beads.IsPartialResult(err) {
		rows = nil
	}
	// The live Ready read is the cross-process freshness replacement for the
	// retired gc.pool_demand sentinel. Each controller demand group pays at
	// most one live backing-store Ready query per reconciliation pass and shares
	// that result across every template backed by the same store.
	liveRows, liveErr := handles.Live.Ready(query)
	if liveErr == nil {
		// A complete live read is authoritative; cached rows only preserve
		// demand when the live freshness read is partial or unavailable.
		return liveRows, nil
	}
	if liveErr != nil && !beads.IsPartialResult(liveErr) {
		liveRows = nil
	}
	rows = mergeReadyRowsByID(rows, liveRows)
	if joined := errors.Join(err, liveErr); joined != nil && len(rows) > 0 && !beads.IsPartialResult(joined) {
		return rows, &beads.PartialResultError{Op: "controller ready demand", Err: joined}
	} else if joined != nil {
		return rows, joined
	}
	return rows, nil
}

func liveReadyForControllerDemandQuery(store beads.Store, query beads.ReadyQuery) ([]beads.Bead, error) {
	query.TierMode = beads.TierBoth
	handles := beads.HandlesFor(store)
	return handles.Live.Ready(query)
}

// readyDemandCache memoizes the unfiltered ready reads for a single reconcile
// pass so every pool and demand probe filters one shared in-memory snapshot
// instead of issuing its own /beads/ready fetch. Each backing store is read at
// most once on the live tier and at most once on the cached tier; consumers
// then apply their Assignee/Limit selectors in memory. This is exact for the
// stores that filter client-side over a stable, filter-independent result order
// (MemStore.Ready, BdStore.Ready): the assignee-matching prefix of the
// unfiltered set is exactly the assignee-filtered set, and taking the first
// Limit of it matches a per-assignee fetch. NativeDoltStore.Ready filters the
// assignee server-side, and its wisp sub-query is assignee-aware too: the
// pinned beads@v1.3.0-rc.2 readyWorkWispIssueFilter carries filter.Assignee into the
// wisp filter (internal/storage/issueops/ready_work.go), which emits
// `assignee = ?` for the wisp table (internal/storage/sqlbuild/filter.go),
// exactly as the issues leg does. Both legs order by a total order independent
// of the assignee predicate with Limit applied client-side, so filtering the
// unfiltered snapshot by assignee returns exactly the assignee-scoped Ready
// set. The transformation is therefore exact for all three production stores,
// not merely demand-safe.
//
// Before this cache a single demand phase fanned out ~60 sequential Ready reads
// on a live city — the assigned-work pass alone issued one live read per store
// per live-session assignee (build_desired_state.go collectAssignedWorkBeads*),
// and the scale-check and named-session probes each re-read the full ready set
// per store group. On the live maintainer-city those reads measured 3.6s avg /
// 7.4s max, so one pass took ~3.5 min against a configured 15s patrol interval.
//
// Keyed by store identity so two templates backed by the same store share one
// fetch. A nil *readyDemandCache falls back to the direct free functions, so
// tests and non-tick callers keep the pre-cache behavior unchanged.
//
// Read-only contract: every read here (liveReady, controllerDemandReady,
// filterReadySnapshot) may return a slice that aliases the shared per-pass
// memo, so consumers must treat results as read-only and never mutate or
// append to them. The current demand consumers only read.
//
// This collapses the read *count* (the dominant cost). The per-read cost is a
// separate defect: the sqlite/embedded infra store's ready-projection cache is
// broken (bd sql unsupported), so HandlesFor(store).Cached.Ready fails with
// ErrCacheUnavailable and the live full hydration serves every read (~2.5s of
// API-route + hydration overhead vs ~0.97s bd-native). Repairing that projection
// is a beads-library change (internal/beads) and is deliberately out of scope
// here. NB: the store_health.go timeout+cache pattern must NOT be copied onto
// these reads — an empty/partial result on timeout would under-count demand and
// starve spawns; correctness outranks latency on the demand path, so the fix is
// fewer full reads, never a bounded-but-lossy read.
type readyDemandCache struct {
	mu     sync.Mutex
	live   map[beads.Store]*readyDemandEntry
	cached map[beads.Store]*readyDemandEntry
	// reads answers the snapshot fetches; nil is legacyDemandReads.
	reads demandReads
	// pass and point label the store reads of the one read point this cache
	// serves (recordDemandStoreRead). A nil pass records nothing.
	pass  *demandPassTrace
	point string
	// gateLegs are a split city's ready legs, set by withCrossStoreGate. When
	// set, every ready snapshot is passed through the same cross-store rule
	// `gc ready` applies (gate), so the demand the controller counts and the
	// work a seat is served agree row for row. Nil on a city with no class
	// binding, whose snapshots are the stores' own answer.
	gateLegs []readywork.Leg
	// gate is that rule over gateLegs for this cache's one read point. It
	// keeps every blocker verdict, judged row and absent-blocker listing it
	// reads, so a blocker is read once per read point rather than once per
	// gated snapshot (a store's live and cached snapshots are both gated).
	gate *readywork.LegGate
	// sessions is the session-class store the closed named-session index is
	// built from, set by withSessionsStore for a pass led by a WORK store
	// (gc doctor's demand-migration sweep). Unset, the pass's leading store
	// answers: every controller and gc start pass leads with the sessions
	// store already.
	sessions beads.SessionStore
	// releaseInputsFailed is set by an assigned-work collection that read
	// through this cache when a read other than its Ready handoff probes
	// failed (releaseInputsPartial).
	releaseInputsFailed atomic.Bool
}

// releaseInputsPartial reports whether the assigned-work collection that read
// through c (collectAssignedWorkBeadsWithStores) was partial outside its Ready
// handoff pass: its leg set was refused, or on some leg the cached
// in_progress List, the live open List or the cached open List failed in any
// way (partial, skipped by the backoff, or a panic). Those three reads hold
// every row orphan release can act on (open or in_progress, routed): the
// Ready pass only adds rows they already hold, or rows with no route. A nil
// cache reports false.
func (c *readyDemandCache) releaseInputsPartial() bool {
	return c != nil && c.releaseInputsFailed.Load()
}

func (c *readyDemandCache) markReleaseInputsPartial() {
	if c != nil {
		c.releaseInputsFailed.Store(true)
	}
}

// withSessionsStore names the session-class store the closed named-session
// index reads, for a pass whose leading store is not it, and returns the
// cache.
func (c *readyDemandCache) withSessionsStore(sessions beads.SessionStore) *readyDemandCache {
	if c == nil {
		return c
	}
	c.sessions = sessions
	return c
}

// withCrossStoreGate arms the cache with the city's ready legs when the city
// is split (crossStoreGateLegs), and returns it. A city that relocates nothing
// (or one whose topology cannot be planned, which its readers report
// themselves) is left ungated. Only a pass that may read remotely arms it:
// the v2 gather serves snapshots the external-reads lane already gated
// (gatherDemand).
func (c *readyDemandCache) withCrossStoreGate(cityPath string, cfg *config.City, cityStore beads.Store, rigStores map[string]beads.Store, suspendedRigPaths map[string]bool) *readyDemandCache {
	if c == nil {
		return c
	}
	return c.withGateLegs(crossStoreGateLegs(cityPath, cfg, cityStore, rigStores, suspendedRigPaths))
}

// withGateLegs arms the cache with legs, a split city's gate legs, and returns
// it; nil legs leave it ungated.
func (c *readyDemandCache) withGateLegs(legs []readywork.Leg) *readyDemandCache {
	if c == nil || legs == nil {
		return c
	}
	c.gateLegs = legs
	c.gate = readywork.NewLegGate(legs, beads.ReadyQuery{TierMode: beads.TierBoth})
	return c
}

// gateSnapshot applies the cross-store rule to one store's ready snapshot,
// waiting at most crossStoreGateDeadline (gateReadyRows). A store that is not
// one of the legs is left as read. A gate that cannot be evaluated in time
// keeps the ungated rows and reports a partial result: demand must never be
// under-counted from a read hiccup (see readyDemandCache).
func (c *readyDemandCache) gateSnapshot(store beads.Store, rows []beads.Bead, err error) ([]beads.Bead, error) {
	if c == nil || len(c.gateLegs) == 0 {
		return rows, err
	}
	gated, gateErr := gateReadyRows(c.gate, crossStoreGateLeg(c.gateLegs, store), rows, err, crossStoreGateDeadline)
	return gated, joinGateErr(err, gateErr)
}

type readyDemandEntry struct {
	once sync.Once
	rows []beads.Bead
	err  error
}

// It is the untraced form, for callers outside the controller's demand pass;
// buildDesiredStateWithSessionBeadsAt uses newTracedReadyDemandCache.
func newReadyDemandCache() *readyDemandCache {
	return newTracedReadyDemandCache(nil, "")
}

// newTracedReadyDemandCache is newReadyDemandCache for a traced demand pass:
// each fetched snapshot, and each other store read of the pass the cache is
// handed to, records under point.
func newTracedReadyDemandCache(pass *demandPassTrace, point string) *readyDemandCache {
	return &readyDemandCache{
		live:   make(map[beads.Store]*readyDemandEntry),
		cached: make(map[beads.Store]*readyDemandEntry),
		pass:   pass,
		point:  point,
	}
}

// storeLabel labels a role-keyed read (a demand group) by the store it reads.
func (c *readyDemandCache) storeLabel(store beads.Store, role string) string {
	pass, _ := c.readTrace()
	return pass.storeLabel(store, role)
}

// readTrace returns the pass trace and read point the cache's pass records
// its store reads under.
func (c *readyDemandCache) readTrace() (*demandPassTrace, string) {
	if c == nil {
		return nil, ""
	}
	return c.pass, c.point
}

// entry returns the per-store memo slot for m, creating it under the cache lock.
// The lock is held only long enough to get-or-create the slot, so reads for
// different stores still fetch concurrently (the assigned-work pass fans out one
// goroutine per store); the slot's sync.Once serializes only same-store readers.
func (c *readyDemandCache) entry(m map[beads.Store]*readyDemandEntry, store beads.Store) *readyDemandEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := m[store]
	if e == nil {
		e = &readyDemandEntry{}
		m[store] = e
	}
	return e
}

// liveSnapshot returns the memoized full live ready set (TierBoth, unfiltered)
// for store, fetching it once. Mirrors the read liveReadyForControllerDemandQuery
// performs before its own assignee/limit filtering. leg is the store's label in
// the fetch's trace record only; the memo is keyed by store.
func (c *readyDemandCache) liveSnapshot(store beads.Store, leg string) ([]beads.Bead, error) {
	e := c.entry(c.live, store)
	e.once.Do(func() {
		start := c.pass.now()
		e.rows, e.err = c.demandReads().ReadyAll(store)
		c.pass.read(demandStoreRead{point: c.point, leg: leg, op: "ready", tier: demandReadTierLive}, start, len(e.rows), e.err)
		e.rows, e.err = c.gateSnapshot(store, e.rows, e.err)
	})
	return e.rows, e.err
}

// cachedSnapshot returns the memoized full cached ready set (TierBoth,
// unfiltered) for store, fetching it once. Mirrors the read
// readyForControllerDemandQuery performs against the cached tier.
func (c *readyDemandCache) cachedSnapshot(store beads.Store, leg string) ([]beads.Bead, error) {
	e := c.entry(c.cached, store)
	e.once.Do(func() {
		start := c.pass.now()
		e.rows, e.err = c.demandReads().CachedReady(store)
		c.pass.read(demandStoreRead{point: c.point, leg: leg, op: "ready", tier: demandReadTierCached}, start, len(e.rows), e.err)
		e.rows, e.err = c.gateSnapshot(store, e.rows, e.err)
	})
	return e.rows, e.err
}

// liveReady reproduces liveReadyForControllerDemandQuery from the shared live
// snapshot. A nil cache reads directly (pre-cache behavior).
func (c *readyDemandCache) liveReady(store beads.Store, leg string, query beads.ReadyQuery) ([]beads.Bead, error) {
	if c == nil {
		return liveReadyForControllerDemandQuery(store, query)
	}
	rows, err := c.liveSnapshot(store, leg)
	return filterReadySnapshot(rows, query), err
}

// controllerDemandReady reproduces readyForControllerDemand (the full ready set
// with no assignee/limit selector) from the shared cached and live snapshots,
// preserving its tier-merge precedence exactly (a complete live read is
// authoritative; cached rows only backfill a failed or partial live read). A nil
// cache reads directly (pre-cache behavior). The returned slice may alias the
// shared per-pass snapshot (the live path returns the memo directly), so callers
// must treat it as read-only.
func (c *readyDemandCache) controllerDemandReady(store beads.Store, leg string) ([]beads.Bead, error) {
	if c == nil {
		return readyForControllerDemand(store)
	}
	rows, err := c.cachedSnapshot(store, leg)
	if errors.Is(err, beads.ErrCacheUnavailable) {
		return c.liveSnapshot(store, leg)
	}
	if !beads.HasExplicitHandles(store) {
		return rows, err
	}
	if err != nil && !beads.IsPartialResult(err) {
		rows = nil
	}
	liveRows, liveErr := c.liveSnapshot(store, leg)
	if liveErr == nil {
		return liveRows, nil
	}
	if liveErr != nil && !beads.IsPartialResult(liveErr) {
		liveRows = nil
	}
	// Backfill: a failed or partial live read is topped up from the cached
	// snapshot rather than reported as an absence of work.
	//
	// This is a DELIBERATE asymmetry with the worker, and naming it here is the
	// point. The worker's own read is live-only and fails whole (`gc ready`
	// aborts on any bad leg), so a row merged in from cache can be up to one tick
	// stale relative to what that worker will see: the controller can count
	// demand for a row a fresh read no longer serves. Accepted, in this direction
	// only — the alternative is reporting zero demand from a store hiccup and
	// draining a live pool, which is the correctness-over-latency contract this
	// cache exists to honor. It self-heals on the next tick, and a seat spawned
	// against a stale row now drains cleanly (no_work, ack, reaped) rather than
	// being re-counted forever, because the permanent divergence classes are
	// closed at their source (demand_serve_predicate.go).
	rows = mergeReadyRowsByID(rows, liveRows)
	if joined := errors.Join(err, liveErr); joined != nil && len(rows) > 0 && !beads.IsPartialResult(joined) {
		return rows, &beads.PartialResultError{Op: "controller ready demand", Err: joined}
	} else if joined != nil {
		return rows, joined
	}
	return rows, nil
}

// filterReadySnapshot applies a ReadyQuery's Assignee and Limit selectors to an
// unfiltered snapshot in memory, matching the client-side filtering the store
// backends apply for the same selectors (order-preserving, limit truncates).
// The filtered result is a fresh slice; an empty selector returns the shared
// snapshot by reference. Either way the result is a read-only view that callers
// must not mutate or append to (see readyDemandCache).
func filterReadySnapshot(rows []beads.Bead, query beads.ReadyQuery) []beads.Bead {
	if query.Assignee == "" && query.Limit <= 0 {
		// No selector: the whole snapshot is the result. Return the shared
		// per-pass memo by reference, matching controllerDemandReady's live path,
		// so demand reads stay allocation-free. The result is read-only per the
		// readyDemandCache contract; no production caller passes an empty query
		// (every liveReady call carries an Assignee or a Limit).
		return rows
	}
	out := make([]beads.Bead, 0, len(rows))
	for _, b := range rows {
		if query.Assignee != "" && b.Assignee != query.Assignee {
			continue
		}
		out = append(out, b)
		if query.Limit > 0 && len(out) >= query.Limit {
			break
		}
	}
	return out
}

// optionalReadyDemandCache extracts the optional per-pass ready cache threaded
// through the demand probes. Absent (test/non-tick callers) yields nil, whose
// cache methods read directly and preserve pre-cache behavior.
func optionalReadyDemandCache(caches []*readyDemandCache) *readyDemandCache {
	if len(caches) > 0 {
		return caches[0]
	}
	return nil
}

func mergeReadyRowsByID(primary, secondary []beads.Bead) []beads.Bead {
	if len(primary) == 0 {
		return secondary
	}
	if len(secondary) == 0 {
		return primary
	}
	seen := make(map[string]struct{}, len(primary)+len(secondary))
	out := make([]beads.Bead, 0, len(primary)+len(secondary))
	for _, row := range secondary {
		if row.ID == "" {
			continue
		}
		seen[row.ID] = struct{}{}
		out = append(out, row)
	}
	for _, row := range primary {
		if row.ID == "" {
			continue
		}
		if _, ok := seen[row.ID]; ok {
			continue
		}
		seen[row.ID] = struct{}{}
		out = append(out, row)
	}
	return out
}

// mergeNamedSessionDemand ensures that named-session assignee demand is
// reflected in poolDesired so downstream consumers (sessionWithinDesiredConfig,
// WakeConfig decisions) recognize the session as config-eligible. Without this,
// a bead with Assignee=identity but no gc.routed_to would materialize the
// session (via namedWorkReady) but leave poolDesired at 0, causing the
// reconciler to treat it as having no config demand.
func mergeNamedSessionDemand(poolDesired map[string]int, namedDemand map[string]bool, cfg *config.City) {
	for identity, ready := range namedDemand {
		if !ready {
			continue
		}
		// Resolve the identity to its backing agent template. cityName is
		// intentionally empty — we only need spec.Agent.QualifiedName(),
		// not spec.SessionName.
		spec, ok := findNamedSessionSpec(cfg, "", identity)
		if !ok {
			continue
		}
		template := spec.Agent.QualifiedName()
		if poolDesired[template] < 1 {
			poolDesired[template] = 1
		}
	}
}

func appendInProgressWorkUnique(cfg *config.City, dst *[]beads.Bead, stores *[]beads.Store, storeRefs *[]string, readyIDs map[string]bool, beadList []beads.Bead, seen map[string]struct{}, store beads.Store, storeRef string) {
	for _, b := range beadList {
		if strings.TrimSpace(b.Assignee) == "" && !isRecoverableUnassignedInProgressPoolWork(cfg, b) {
			continue
		}
		if appendWorkUnique(dst, stores, storeRefs, b, seen, store, storeRef) {
			markReadyAssigned(readyIDs, b)
		}
	}
}

func appendAssignedUnique(dst *[]beads.Bead, stores *[]beads.Store, storeRefs *[]string, readyIDs map[string]bool, beadList []beads.Bead, seen map[string]struct{}, store beads.Store, storeRef string) {
	for _, b := range beadList {
		if strings.TrimSpace(b.Assignee) == "" {
			continue
		}
		if appendWorkUnique(dst, stores, storeRefs, b, seen, store, storeRef) {
			markReadyAssigned(readyIDs, b)
		}
	}
}

// appendOpenAssignedMoleculeWorkUnique includes root-only molecule wisps that
// are direct assignments. Ready() intentionally hides molecule roots from
// generic work queues, but an assigned root-only wisp is the executable turn
// for on-demand named sessions such as the Gas Town refinery patrol — so these
// beads contribute to readyIDs (their assigned turn is genuinely actionable),
// unlike the open-routed orphan-release pass.
func appendOpenAssignedMoleculeWorkUnique(dst *[]beads.Bead, stores *[]beads.Store, storeRefs *[]string, readyIDs map[string]bool, beadList []beads.Bead, seen map[string]struct{}, store beads.Store, storeRef string) {
	now := time.Now()
	for _, b := range beadList {
		if !isOpenAssignedMoleculeWork(b) {
			continue
		}
		// A root hidden by a deferral (future defer_until, or an indefinite
		// defer) is not an actionable turn. The hook already refuses a
		// future defer_until (isFutureDeferredHookCandidate), and an
		// indefinite defer is not claimable either, so counting it here as
		// ready wake demand wakes the session for work it cannot claim
		// (#7080).
		if beads.IsDeferred(b, now) {
			continue
		}
		if appendWorkUnique(dst, stores, storeRefs, b, seen, store, storeRef) {
			markReadyAssigned(readyIDs, b)
		}
	}
}

// markReadyAssigned records a bead ID as wake-demand-ready. It is called only
// by the assigned-work passes that establish real readiness (in-progress,
// store-Ready()/deps, and assigned molecule roots) — never by the open-routed
// orphan-release pass, whose beads have not passed any readiness gate.
//
// OPEN work parked on a dispatch hold is never marked: bd's Ready() is
// hold-transparent, but the session's own hook refuses to serve a held row
// (isHeldHookCandidate), so counting it as wake demand woke an on-demand named
// session that drain-acked no_work and was re-woken every tick. The bead stays
// in the assigned-work snapshot — orphan release, pool accounting and crash
// recovery still see the assignment (ga-5736js) — it just carries no wake
// readiness. assignedOpenWorkHeld is the shared predicate.
func markReadyAssigned(readyIDs map[string]bool, b beads.Bead) {
	if readyIDs == nil {
		return
	}
	if assignedOpenWorkHeld(b) {
		return
	}
	readyIDs[b.ID] = true
}

func isOpenAssignedMoleculeWork(b beads.Bead) bool {
	if b.Status != "open" || strings.TrimSpace(b.Assignee) == "" {
		return false
	}
	if !beads.IsMoleculeType(b.Type) {
		return false
	}
	return b.Ephemeral || b.NoHistory || strings.TrimSpace(b.Metadata[beadmeta.KindMetadataKey]) == "workflow"
}

// appendOpenRoutedWorkUnique includes open beads that are still releasably
// pool-routed AND still carry an assignee. This is the narrow input
// releaseOrphanedPoolAssignments needs to clear step beads abandoned by a
// dead session (graph.v2 wisps where the root depends on the finalize
// step, so the root never enters ready and the step assignee remains a
// long-form dead-session identity invisible to readyAssignedWorkAssignees).
func appendOpenRoutedWorkUnique(dst *[]beads.Bead, stores *[]beads.Store, storeRefs *[]string, beadList []beads.Bead, seen map[string]struct{}, store beads.Store, storeRef string) {
	for _, b := range beadList {
		if strings.TrimSpace(b.Assignee) == "" {
			continue
		}
		if routedToOrLegacyWorkflowTarget(b) == "" {
			continue
		}
		appendWorkUnique(dst, stores, storeRefs, b, seen, store, storeRef)
	}
}

// appendWorkUnique appends b to the aligned dst/stores/storeRefs slices unless
// it is a session bead or already seen. It reports whether the bead was
// actually appended, so ready-pass callers can record readiness only for beads
// this call admitted (and not for beads a prior pass already claimed via seen).
func appendWorkUnique(dst *[]beads.Bead, stores *[]beads.Store, storeRefs *[]string, b beads.Bead, seen map[string]struct{}, store beads.Store, storeRef string) bool {
	// Invariant: dst, stores, and storeRefs are kept index-aligned by this
	// shared growth path and the shared seen guard.
	// Session beads are not actionable work — filter them at the source
	// so all consumers see only real tasks. Message beads are NOT filtered
	// here because they represent mail that should wake/materialize sessions;
	// idle nudge filters messages locally since mail nudging is handled
	// separately by the mail system.
	if b.Type == sessionBeadType {
		return false
	}
	if _, ok := seen[b.ID]; ok {
		return false
	}
	seen[b.ID] = struct{}{}
	*dst = append(*dst, b)
	if stores != nil {
		*stores = append(*stores, store)
	}
	if storeRefs != nil {
		*storeRefs = append(*storeRefs, storeRef)
	}
	return true
}

func controlDispatcherOnlyConfig(cfg *config.City) *config.City {
	if cfg == nil {
		return nil
	}
	// Include every configured control-dispatcher so standalone mode can
	// recover rig-scoped dispatcher instances as well as the city one.
	var agents []config.Agent
	for _, agentCfg := range cfg.Agents {
		if agentCfg.Name == config.ControlDispatcherAgentName {
			agents = append(agents, agentCfg)
		}
	}
	if len(agents) == 0 {
		return nil
	}
	cfgCopy := *cfg
	cfgCopy.Agents = agents
	return &cfgCopy
}

// discoverSessionBeads queries the store for open session beads that are
// not already in the desired state and adds them. This enables "gc session
// new" to create a bead that the reconciler then starts.
func discoverSessionBeads(
	bp *agentBuildParams,
	cfg *config.City,
	desired map[string]TemplateParams,
	stderr io.Writer,
) {
	discoverSessionBeadsWithRoots(bp, cfg, desired, nil, nil, nil, stderr)
}

func discoverSessionBeadsWithRoots(
	bp *agentBuildParams,
	cfg *config.City,
	desired map[string]TemplateParams,
	suspendedRigPaths map[string]bool,
	poolScaleCheckPartialTemplates map[string]bool,
	namedScaleCheckPartialTemplates map[string]bool,
	stderr io.Writer,
) map[string]bool {
	sessionBeads := bp.sessionBeads
	if sessionBeads == nil && bp.beadStore != nil {
		var err error
		sessionBeads, err = loadSessionBeadSnapshot(bp.beadStore)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: listing session beads: %v\n", err) //nolint:errcheck
			return nil
		}
	}
	if sessionBeads == nil {
		return nil
	}
	roots := make(map[string]bool)
	for _, info := range sessionBeads.OpenInfos() {
		v := classifyOverlaySession(bp.cityPath, cfg, desired, info, suspendedRigPaths, poolScaleCheckPartialTemplates, namedScaleCheckPartialTemplates, time.Now())
		if v.root {
			roots[v.template] = true
		}
		if !v.include || bp.retiredPoolSeats[info.ID] {
			continue
		}
		sn, template, cfgAgent := info.SessionNameMetadata, v.template, v.agent
		// Resolve TemplateParams for this bead's session.
		//
		// Pool-managed beads and manual pooled sessions recover identity from
		// different sources:
		//   - Pool-managed rediscovery must canonicalize stamped pool slots to
		//     the same instance identity realizePoolDesiredSessions uses, or
		//     GC_ALIAS / FingerprintExtra will oscillate across ticks.
		//   - Manual sessions must preserve the concrete identity persisted on
		//     the bead (agent_name / explicit session_name / alias), even when
		//     that identity is not a numbered pool slot.
		//
		// The identity-resolution chain below (sessionBeadQualifiedNameInfo,
		// canonicalSessionIdentityWithConfigInfo, resolveTemplateForSessionBeadInfo)
		// reads the session through session.Info. Recover this info's snapshot entry
		// by ID (index-stable: FindInfoByID(info.ID) returns exactly this info), so a
		// bead absent from the snapshot is skipped exactly as the raw path did.
		bInfo, ok := sessionBeads.FindInfoByID(info.ID)
		if !ok {
			continue
		}
		tp, err := resolveDiscoveredSessionTemplate(bp, cfg, cfgAgent, bInfo)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: bead %s template %q: %v (skipping)\n", info.ID, template, err) //nolint:errcheck
			continue
		}
		installAgentSideEffects(bp, cfgAgent, tp, stderr)
		desired[sn] = tp
	}
	return roots
}

// resolveDiscoveredSessionTemplate is the overlay's resolution of one open
// session row of cfgAgent. Manual rows keep the concrete identity persisted
// on the row (sessionBeadQualifiedNameInfo); pool-managed rows canonicalize
// it (canonicalSessionIdentityWithConfigInfo). The v2 start's resolver
// resolves manual and pool rows through it.
func resolveDiscoveredSessionTemplate(bp *agentBuildParams, cfg *config.City, cfgAgent *config.Agent, info session.Info) (TemplateParams, error) {
	var (
		resolveAgent         *config.Agent
		sessionQualifiedName string
	)
	if isManualSessionInfoForAgent(info, cfgAgent) {
		sessionQualifiedName = sessionBeadQualifiedNameInfo(bp.cityPath, cfgAgent, bp.rigs, info)
		resolveAgent = sessionBeadConfigAgent(cfgAgent, sessionQualifiedName)
	} else {
		// Canonicalize agent identity before calling resolveTemplate so a
		// pool-managed bead with pool_slot stamped resolves as the
		// pool-instance form here — the same shape realizePoolDesiredSessions
		// uses. Before GC_ALIAS was excluded from CoreFingerprint, this
		// identity mismatch caused config-drift drains; the canonical shape
		// still keeps routing/display identity and remaining fingerprint
		// inputs aligned across buildDesiredState paths. Named beads
		// resolve to their own stored alias so this seam reproduces the
		// identity the named-session loop assigned (see
		// canonicalSessionIdentity).
		resolveAgent, sessionQualifiedName = canonicalSessionIdentityWithConfigInfo(cfg, cfgAgent, info)
	}
	fpExtra := buildFingerprintExtra(resolveAgent)
	tp, err := resolveTemplateForSessionBeadInfo(bp, resolveAgent, sessionQualifiedName, fpExtra, info)
	if err != nil {
		return TemplateParams{}, err
	}
	tp.ManualSession = isManualSessionInfoForAgent(info, cfgAgent)
	if tp.ManualSession {
		if manualAlias := strings.TrimSpace(info.Alias); manualAlias != "" {
			// Explicit aliases from `gc session new --alias ...` are
			// user-chosen command targets and must survive controller sync.
			tp.Alias = manualAlias
		}
	}
	if isEphemeralSessionInfoForAgent(info, cfgAgent) {
		if !tp.ManualSession || strings.TrimSpace(info.Alias) == "" {
			tp.Alias = ""
		}
		if tp.ManualSession && sessionQualifiedName != "" {
			tp.InstanceName = sessionQualifiedName
		} else {
			tp.InstanceName = info.SessionNameMetadata
		}
	}
	if isNamedSessionInfo(info) {
		// Rediscovery runs whenever the primary cfg-driven namedSpecs loop
		// (build_desired_state.go ~1130-1139) did not populate this bead into
		// desired this tick — e.g. during city suspend, which gates only that
		// primary build and not this backfill. resolveTemplateForSessionBeadInfo
		// above recovers identity/work-dir via canonicalSessionIdentityWithConfigInfo,
		// but never sets these three fields, so without this the named-session
		// markers session_beads.go and templateParamsSessionOrigin key off go
		// missing and the bead is wrongly treated as non-named.
		tp.ConfiguredNamedIdentity = info.ConfiguredNamedIdentity
		tp.ConfiguredNamedMode = info.ConfiguredNamedMode
		if tp.Env == nil {
			tp.Env = make(map[string]string)
		}
		tp.Env["GC_SESSION_ORIGIN"] = "named"
	}
	applyClientProviderChatStartupPrompt(bp, cfgAgent, resolveAgent, sessionQualifiedName, info.Alias, &tp)
	return tp, nil
}

// applyClientProviderChatStartupPrompt applies the SessionStart hook's
// predicate (see doPrimeWithHookFormatOpts) to the launch channel: when tp, the
// resolved template of one of cfgAgent's sessions, is a client's provider chat
// (isClientProviderChat), the chat starts, and resumes, with the beacon alone.
// The beacon is still a delivered prompt, which stands the hook down, and it
// drops the "Run `gc prime`" instruction, since an explicit `gc prime` hands
// the worker persona back. It drops the assigned-skills appendix as well, which
// only describes skills the session still materializes. Both resolutions of a
// manual session's template call it, resolveDiscoveredSessionTemplate and the
// pool realization of a session resumed for work assigned to it, so the two
// cannot drift. identity is the session's qualified name, alias its GC_ALIAS.
func applyClientProviderChatStartupPrompt(bp *agentBuildParams, cfgAgent, resolveAgent *config.Agent, identity, alias string, tp *TemplateParams) {
	if !isClientProviderChat(cfgAgent, templateParamsSessionOrigin(*tp), alias) {
		return
	}
	beacon := runtime.FormatBeaconAt(bp.cityName, identity, false, bp.beaconTime)
	tp.Prompt = composeStartupPrompt(beacon, "", suppressStartupPromptForAgent(resolveAgent))
	tp.ClientProviderChat = true
}

// overlayVerdict is classifyOverlaySession's answer for one open session row.
type overlayVerdict struct {
	template string
	agent    *config.Agent
	// root marks the row's template as a dependency-floor root.
	root bool
	// include adds the row to desired state.
	include bool
}

// classifyOverlaySession decides whether the session overlay adds an open
// session row that the config and pool passes did not select, without
// resolving its template. desired is read only for membership: its keys and
// each entry's TemplateName, InstanceName, Alias, DependencyOnly and
// ConfiguredNamedIdentity. now decides whether a creating row is stale.
func classifyOverlaySession(
	cityPath string,
	cfg *config.City,
	desired map[string]TemplateParams,
	info session.Info,
	suspendedRigPaths map[string]bool,
	poolScaleCheckPartialTemplates map[string]bool,
	namedScaleCheckPartialTemplates map[string]bool,
	now time.Time,
) overlayVerdict {
	if info.Closed {
		return overlayVerdict{}
	}
	sn := info.SessionNameMetadata
	if sn == "" {
		return overlayVerdict{}
	}
	if isFailedCreateSessionInfo(info) {
		return overlayVerdict{}
	}
	// Remember whether the main config/pool pass already selected this
	// exact session bead. Pool-managed capacity not selected there should
	// not be recovered merely because it is pending or creating.
	_, sessionAlreadyDesired := desired[sn]
	// Skip held beads — the reconciler's wakeReasons handles held_until,
	// but we still need the bead in desired state so the reconciler
	// doesn't classify it as orphaned. Only skip if we can't resolve
	// the template.
	template := resolvedSessionTemplateInfo(info, cfg)
	if template == "" {
		return overlayVerdict{}
	}
	poolScaleCheckPartial := poolScaleCheckPartialTemplates[template]
	namedScaleCheckPartial := namedScaleCheckPartialTemplates[template] && isNamedSessionInfo(info)
	scaleCheckPartial := scaleCheckPartialSessionPreservableInfo(info) && (poolScaleCheckPartial || namedScaleCheckPartial)
	// Find the config agent for this template.
	cfgAgent := findAgentByTemplate(cfg, template)
	if cfgAgent == nil {
		return overlayVerdict{}
	}
	if agentInSuspendedRig(cityPath, cfgAgent, cfg.Rigs, suspendedRigPaths) {
		return overlayVerdict{}
	}
	v := overlayVerdict{template: template, agent: cfgAgent, root: true}
	if !sessionAlreadyDesired && !isManualSessionInfoForAgent(info, cfgAgent) && !isNamedSessionInfo(info) &&
		desiredHasCanonicalNonExpandingPoolSession(desired, template, cfgAgent) && staleNonExpandingPoolSessionBeadInfo(cfgAgent, info) {
		return v
	}
	if !isManualSessionInfo(info) && !isNamedSessionInfo(info) && !isPoolManagedSessionInfo(info) && desiredHasConfiguredNamedTemplate(desired, template) {
		// A configured named session already owns this backing template in
		// desired state. Treat any extra plain open bead as leaked state so
		// the reconciler can close it as orphaned instead of reviving it.
		return v
	}
	// Pool agents: respect the pool's scaling decision. If the main
	// config iteration (which ran evaluatePool / scale_check) did not
	// produce any desired entries for this template, the pool wants 0
	// instances. Don't re-add stale session beads — that bypasses
	// scaling and causes infinite wake→drain→stop loops when there's
	// no work.
	if isEphemeralSessionInfoForAgent(info, cfgAgent) {
		manualSession := isManualSessionInfoForAgent(info, cfgAgent)
		creating := info.MetadataState == "creating" || info.MetadataState == string(session.StateStartPending)
		pendingCreate := isPendingPoolCreateInfo(info)
		templateDesired := desiredHasTemplate(desired, template)
		// Pool-managed beads are controller-created capacity. A pending
		// or creating bead that the pool pass did not select is stale
		// capacity, not a reason to spawn a worker with an empty hook.
		controllerManagedPool := info.PoolManaged ||
			strings.TrimSpace(info.PoolSlot) != "" || pendingCreate
		if controllerManagedPool && isDrainedSessionInfo(info) {
			return v
		}
		if controllerManagedPool && !manualSession && !isNamedSessionInfo(info) &&
			!sessionAlreadyDesired && cfgAgent.UsesCanonicalSingletonPoolIdentity() &&
			desiredHasCanonicalNonExpandingPoolSession(desired, template, cfgAgent) {
			return v
		}
		// Use a narrower partial-alive guard than scaleCheckPartial here: for
		// creating/start-pending beads, only protect in-flight creates with an
		// active pending_create_claim lease; stale creates (lease cleared/expired)
		// roll back even during a partial tick. For all other states (active, awake,
		// asleep, stopped, …) the broad preservable rule applies unchanged.
		poolPartialAlive := (poolScaleCheckPartial || namedScaleCheckPartial) &&
			(isPendingPoolCreateInfo(info) || (!creating && scaleCheckPartialSessionPreservableInfo(info)))
		if controllerManagedPool && !manualSession && !isNamedSessionInfo(info) &&
			!sessionAlreadyDesired && !templateDesired && !poolPartialAlive {
			return v
		}
		if !manualSession && (!creating || isStaleCreatingInfoAt(info, now)) && !templateDesired && !pendingCreate && !scaleCheckPartial {
			return v
		}
	}
	// Skip beads already in desired state (from config iteration).
	v.include = !sessionAlreadyDesired
	return v
}

// isPendingPoolCreateInfo reports whether a pool-managed session is an in-flight
// create still holding an active pending_create_claim lease.
func isPendingPoolCreateInfo(i session.Info) bool {
	return isPoolManagedSessionInfo(i) && i.PendingCreateClaim
}

func realizeDependencyFloors(
	bp *agentBuildParams,
	cfg *config.City,
	desired map[string]TemplateParams,
	roots map[string]bool,
	suspendedRigPaths map[string]bool,
	stderr io.Writer,
) {
	if cfg == nil || len(roots) == 0 {
		return
	}
	visited := make(map[string]bool)
	var visit func(string)
	visit = func(template string) {
		if template == "" || visited[template] {
			return
		}
		visited[template] = true
		agent := findAgentByTemplate(cfg, template)
		if agent == nil {
			return
		}
		for _, dep := range agent.DependsOn {
			depAgent := findAgentByTemplate(cfg, dep)
			if depAgent == nil || depAgent.Suspended {
				continue
			}
			if agentInSuspendedRig(bp.cityPath, depAgent, cfg.Rigs, suspendedRigPaths) {
				continue
			}
			ensureDependencyOnlyTemplate(bp, depAgent, desired, stderr)
			visit(dep)
		}
	}
	for template := range roots {
		visit(template)
	}
}

func ensureDependencyOnlyTemplate(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	desired map[string]TemplateParams,
	stderr io.Writer,
) {
	if cfgAgent == nil || !cfgAgent.SupportsGenericEphemeralSessions() || desiredHasTemplate(desired, cfgAgent.QualifiedName()) {
		return
	}
	qualifiedName := cfgAgent.QualifiedName()
	if err := validateAgentSessionTransportForBuild(bp, cfgAgent, qualifiedName); err != nil {
		fmt.Fprintf(stderr, "buildDesiredState: dependency floor %q: %v (skipping)\n", qualifiedName, err) //nolint:errcheck
		return
	}

	if bp.beadStore == nil {
		slot, err := claimFreshPoolSlotInfo(bp, cfgAgent, make(map[int]bool))
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: dependency floor %q: %v (skipping)\n", qualifiedName, err) //nolint:errcheck
			return
		}
		resolveAgent, qualifiedInstance, poolSlot := poolDesiredRequestIdentity(cfgAgent, slot)
		fpExtra := buildFingerprintExtra(resolveAgent)
		tp, err := resolveTemplatePrepared(bp, resolveAgent, qualifiedInstance, fpExtra)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: dependency floor %q: %v (skipping)\n", qualifiedInstance, err) //nolint:errcheck
			return
		}
		tp.DependencyOnly = true
		tp.PoolSlot = poolSlot
		if usesTransientPoolSlotIdentity(cfgAgent) {
			clearPoolTemplateRuntimeIdentity(&tp)
		} else {
			setTemplateEnvIdentity(&tp, qualifiedInstance)
		}
		installAgentSideEffects(bp, resolveAgent, tp, stderr)
		desired[tp.SessionName] = tp
		return
	}

	// Bead selection keys off the configured base template, not the pool-
	// instance form, because normalizedSessionTemplate reads the bead's
	// "template" metadata which is always the base.
	sbInfo, slot, err := selectOrCreateDependencyPoolSessionBeadWithSlot(bp, cfgAgent, qualifiedName)
	if err != nil {
		fmt.Fprintf(stderr, "buildDesiredState: dependency floor %q: %v (skipping)\n", qualifiedName, err) //nolint:errcheck
		return
	}
	// selectOrCreateDependencyPoolSessionBead returns the typed session.Info of the
	// selected-or-created dependency-floor session directly (W-pool), so the identity
	// chain below reads through Info with no raw pool-loop projection.
	// Env/fingerprint resolution, on the other hand, must use the same
	// canonical-or-instance identity as both the no-store dependency-floor
	// path above and realizePoolDesiredSessions. Otherwise GC_ALIAS can
	// oscillate across ticks and trigger the reconciler's config-drift drain
	// on the live dependency-floor session.
	resolveAgent, resolveQN, _ := poolDesiredRequestIdentity(cfgAgent, slot)
	fpExtra := buildFingerprintExtra(resolveAgent)
	tp, err := resolveTemplateForSessionBeadInfo(bp, resolveAgent, resolveQN, fpExtra, sbInfo)
	if err != nil {
		fmt.Fprintf(stderr, "buildDesiredState: dependency floor %q: %v (skipping)\n", qualifiedName, err) //nolint:errcheck
		return
	}
	tp.Alias = ""
	tp.InstanceName = sbInfo.SessionNameMetadata
	tp.DependencyOnly = true
	installAgentSideEffects(bp, resolveAgent, tp, stderr)
	desired[tp.SessionName] = tp
}

func desiredHasTemplate(desired map[string]TemplateParams, template string) bool {
	for _, existing := range desired {
		if existing.TemplateName == template {
			return true
		}
	}
	return false
}

func desiredHasConfiguredNamedTemplate(desired map[string]TemplateParams, template string) bool {
	for _, existing := range desired {
		if existing.TemplateName == template && strings.TrimSpace(existing.ConfiguredNamedIdentity) != "" {
			return true
		}
	}
	return false
}

func desiredHasCanonicalNonExpandingPoolSession(desired map[string]TemplateParams, template string, cfgAgent *config.Agent) bool {
	if !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return false
	}
	canonical := cfgAgent.QualifiedName()
	for _, existing := range desired {
		if existing.TemplateName != template {
			continue
		}
		if existing.DependencyOnly || existing.InstanceName == canonical || existing.Alias == canonical {
			return true
		}
	}
	return false
}

// poolRealizeParallelism caps the number of concurrent pool session bead
// creates in one realization wave, across every pool in it. Each create
// acquires per-identity session locks, re-reads the session census live and
// commits to dolt; with N>cap pending creates the wave drains in
// O(ceil(N/cap) × create latency) wall time instead of O(N × create latency).
// The cap is intentionally modest: dolt commit contention and per-city
// identity-lock churn put a ceiling on useful parallelism even when many
// distinct identities are pending. See gastownhall/gascity#2319.
const poolRealizeParallelism = 8

// poolRealizeStats counts and times what realizePoolsDesiredSessionsAt did,
// for the demand_snapshot.realize_pools trace record. The durations split the
// realization pipeline by segment: Phase A selection and planning (plan),
// Phase B's parallel create waves as wall time (create), and Phase C's
// trigger binding, template resolution and hook installation (bind, resolve,
// sideEffects).
type poolRealizeStats struct {
	requests     int // pool requests considered
	creates      int // fresh session-bead creates attempted
	createErrors int
	bindAttempts int // trigger-bead binding calls, including no-op ones
	bindErrors   int
	realized     int // sessions placed in desired state
	waves        int // Phase B create waves run

	plan, create, bind, resolve, sideEffects time.Duration
}

func (s *poolRealizeStats) add(o poolRealizeStats) {
	s.requests += o.requests
	s.creates += o.creates
	s.createErrors += o.createErrors
	s.bindAttempts += o.bindAttempts
	s.bindErrors += o.bindErrors
	s.realized += o.realized
	s.waves += o.waves
	s.plan += o.plan
	s.create += o.create
	s.bind += o.bind
	s.resolve += o.resolve
	s.sideEffects += o.sideEffects
}

// poolRealizeProbe is the clock and the counters realization shares with the
// helpers it calls, which run on Phase B's workers as well as serially.
type poolRealizeProbe struct {
	now              func() time.Time
	worktreeVerifies atomic.Int64 // worktree.Verify calls
	bindWrites       atomic.Int64 // trigger bindings with a non-empty patch
	segments         poolCreateSegments
}

func newPoolRealizeProbe(now func() time.Time) *poolRealizeProbe {
	probe := &poolRealizeProbe{now: now}
	probe.segments.now = now
	return probe
}

// realizeNow is the clock realization segments are timed with.
func (bp *agentBuildParams) realizeNow() time.Time {
	if bp == nil || bp.realizeProbe == nil || bp.realizeProbe.now == nil {
		return time.Now()
	}
	return bp.realizeProbe.now()
}

// poolCreateSegment names one segment of a guarded pool create
// (createPoolSessionBeadWithGuardedAliasUsingLock).
type poolCreateSegment int

const (
	// poolCreateSegmentPreLock is transport validation, tmux_alias and
	// identifier derivation, and the canonical-singleton runtime probe.
	poolCreateSegmentPreLock poolCreateSegment = iota
	// poolCreateSegmentLockWait is acquiring the city identifier locks.
	poolCreateSegmentLockWait
	// poolCreateSegmentCensus is the live session census read under the locks.
	poolCreateSegmentCensus
	// poolCreateSegmentAlias is the public alias reservation checks.
	poolCreateSegmentAlias
	// poolCreateSegmentAvailability is the runtime-name and identity-lease checks.
	poolCreateSegmentAvailability
	// poolCreateSegmentWrite is the row write and its post-create session_name update.
	poolCreateSegmentWrite
	poolCreateSegmentCount
)

// poolCreateSegmentFields are the realize_pools trace fields, by segment.
var poolCreateSegmentFields = [poolCreateSegmentCount]string{
	"create_pre_lock_ms",
	"create_lock_wait_ms",
	"create_census_ms",
	"create_alias_ms",
	"create_availability_ms",
	"create_write_ms",
}

// poolCreateSegments sums, over every guarded create of one realization, the
// time the creates spent in each segment. Creates run in parallel, so each sum
// is busy time and the sums together can exceed the create wall time; what
// they attribute is whether a create's cost is lock waits, store reads or the
// write. A nil *poolCreateSegments records nothing and reads no clock.
type poolCreateSegments struct {
	now   func() time.Time
	total [poolCreateSegmentCount]atomic.Int64 // nanoseconds
}

// mark starts a segment.
func (s *poolCreateSegments) mark() time.Time {
	if s == nil || s.now == nil {
		return time.Time{}
	}
	return s.now()
}

// since adds the time from start to now to segment and returns now, the
// start of the next segment.
func (s *poolCreateSegments) since(segment poolCreateSegment, start time.Time) time.Time {
	if s == nil || s.now == nil {
		return time.Time{}
	}
	end := s.now()
	s.total[segment].Add(int64(end.Sub(start)))
	return end
}

// recordFields adds each segment's sum, in milliseconds, to fields.
func (s *poolCreateSegments) recordFields(fields map[string]any) {
	for segment, name := range poolCreateSegmentFields {
		fields[name] = time.Duration(s.total[segment].Load()).Milliseconds()
	}
}

// poolRealizeWorkItem holds the per-request state threaded across the
// three-phase realization pipeline. Phase A (serial) populates either
// sessionInfo+slot (reuse path) or plan+slot (create path); Phase B
// (parallel-bounded) materializes plans into sessionInfo/createErr; Phase C
// (serial) resolves the template and installs side effects. sessionInfo is the
// typed session.Info the create/reuse path now returns directly (W-pool), so the
// realize loop carries Info end to end with no raw pool-loop projection.
type poolRealizeWorkItem struct {
	request     SessionRequest
	skip        bool
	plan        *poolSessionCreatePlan
	sessionInfo session.Info
	slot        int
	createErr   error
}

// poolRealizeTarget is one pool a realization materializes: its configured
// agent and its desired state.
type poolRealizeTarget struct {
	cfgAgent *config.Agent
	state    PoolDesiredState
}

// poolRealization is one pool's state across the waves of
// realizePoolsDesiredSessionsAt. used and usedSlots persist across waves, so
// a refund retry never reclaims a session or slot the pool already holds.
type poolRealization struct {
	order         int // the pool's position among the realization's targets
	cfgAgent      *config.Agent
	qualifiedName string
	// template is the pool's desired-state template, the key of its terminal
	// create cooldown.
	template  string
	used      map[string]bool
	usedSlots map[int]bool
	// seatsElsewhere observes each of the pool's live seats at most once across
	// its waves. Nil for a pool whose planning never ran.
	seatsElsewhere *poolSeatsElsewhere
	items          []poolRealizeWorkItem // the current wave's items
	deferred       []SessionRequest      // fresh creates the create budget deferred
	failed         bool                  // a create of the last wave failed and returned its token
	stats          poolRealizeStats
}

func newPoolRealization(order int, cfgAgent *config.Agent, requests int) *poolRealization {
	return &poolRealization{
		order:         order,
		cfgAgent:      cfgAgent,
		qualifiedName: cfgAgent.QualifiedName(),
		used:          make(map[string]bool),
		usedSlots:     make(map[int]bool),
		stats:         poolRealizeStats{requests: requests},
	}
}

func realizePoolDesiredSessions(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	poolState PoolDesiredState,
	desired map[string]TemplateParams,
	stderr io.Writer,
) {
	realizePoolDesiredSessionsAt(bp, cfgAgent, poolState, time.Now(), desired, stderr)
}

// realizePoolDesiredSessionsAt realizes one pool.
func realizePoolDesiredSessionsAt(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	poolState PoolDesiredState,
	poolDecisionTime time.Time,
	desired map[string]TemplateParams,
	stderr io.Writer,
) poolRealizeStats {
	return realizePoolsDesiredSessionsAt(bp, []poolRealizeTarget{{cfgAgent: cfgAgent, state: poolState}}, poolDecisionTime, desired, stderr)
}

// realizePoolsDesiredSessionsAt materializes every target pool's requests
// into desired, in target order, through the three-phase pipeline: Phase A
// selects a session to reuse or plans a fresh create, Phase B runs the
// planned creates, Phase C binds, resolves and installs each result.
//
// Phases A and C run serially, pool after pool. Phase B runs as a common
// wave: the planned creates of consecutive pools run together, bounded by
// poolRealizeParallelism, so a city with many one-create pools pays about one
// create's latency per wave rather than one per pool. The wave keeps the
// outcome of realizing the pools one after another:
//
//   - A pool whose planning could read a row the wave has planned but not
//     yet written (wavePlanningDependsOn) plans only after the wave lands, so
//     slot allocation, singleton exclusion and reuse see what they would have.
//   - Creates whose identifier lock sets intersect run in one lane, in plan
//     order (poolCreateLanes), so the earlier pool wins a contested name.
//   - A failed create returns its budget token. Fresh creates the budget
//     deferred in later pools are planned again in a follow-up wave, which
//     is where the serial loop let them claim it. A dependency flush settles
//     earlier pools' refunds before the next pool plans, so a refund never
//     skips past an earlier pool's deferred create.
//
// Every create keeps its own lock-time availability proof
// (createPoolSessionBeadWithGuardedAliasUsingLock); the wave changes only
// which creates may overlap.
func realizePoolsDesiredSessionsAt(
	bp *agentBuildParams,
	targets []poolRealizeTarget,
	poolDecisionTime time.Time,
	desired map[string]TemplateParams,
	stderr io.Writer,
) poolRealizeStats {
	var total poolRealizeStats
	pools := make([]*poolRealization, 0, len(targets))
	var wave []*poolRealization
	flush := func() {
		if len(wave) == 0 {
			return
		}
		// Reuse-only follow-ups still finalize, but run no create wave.
		hasCreate := false
		for _, pr := range wave {
			for _, item := range pr.items {
				hasCreate = hasCreate || item.plan != nil
			}
		}
		if hasCreate {
			total.waves++
		}
		total.create += executePoolRealizationWave(bp, wave, stderr)
		for _, pr := range wave {
			finalizePoolRealization(bp, pr, desired, stderr)
		}
		wave = nil
	}
	var settleRefunds func(limit int, redistribute bool)
	plan := func(pr *poolRealization, requests []SessionRequest) {
		if wavePlanningDependsOn(bp, wave, pr.cfgAgent) {
			flush()
			// A token the flushed wave refunded belongs to an earlier pool's
			// deferred create before this pool may claim it.
			settleRefunds(pr.order, false)
			if wavePlanningDependsOn(bp, wave, pr.cfgAgent) {
				flush()
			}
		}
		planPoolRealization(bp, pr, requests, poolDecisionTime, stderr)
		wave = append(wave, pr)
	}
	// settleRefunds runs refund follow-ups for pools ordered before limit.
	// Dependency flushes retry only after a definite no-write failure. After
	// all targets have planned, redistribute also releases unused reservations.
	// Only budget-deferred requests are reconsidered; every productive pass
	// consumes a request, and a pass with no create attempt ends the loop.
	settleRefunds = func(limit int, redistribute bool) {
		for {
			firstFailed := -1
			for _, pr := range pools {
				if pr.failed && firstFailed < 0 {
					firstFailed = pr.order
				}
				pr.failed = false
			}
			reallocating := firstFailed < 0 && redistribute
			if firstFailed < 0 && !reallocating {
				return
			}
			before := 0
			if reallocating {
				states := make([]PoolDesiredState, 0, len(pools))
				for _, pr := range pools {
					states = append(states, PoolDesiredState{Template: pr.template, Requests: pr.deferred})
					before += pr.stats.creates
				}
				bp.reconfigurePoolSessionCreateFairShare(states)
			}
			for _, pr := range pools {
				if (!reallocating && pr.order <= firstFailed) || pr.order >= limit || len(pr.deferred) == 0 {
					continue
				}
				requests := pr.deferred
				pr.deferred = nil
				plan(pr, requests)
			}
			if len(wave) == 0 {
				if redistribute && !reallocating {
					continue
				}
				return
			}
			flush()
			if reallocating {
				after := 0
				for _, pr := range pools {
					after += pr.stats.creates
				}
				if before == after {
					return
				}
			}
		}
	}
	for order, target := range targets {
		pr := newPoolRealization(order, target.cfgAgent, len(target.state.Requests))
		pr.template = target.state.Template
		pools = append(pools, pr)
		if err := validateAgentSessionTransportForBuild(bp, pr.cfgAgent, pr.qualifiedName); err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q: %v (skipping)\n", pr.qualifiedName, err) //nolint:errcheck
			continue
		}
		pr.seatsElsewhere = newPoolSeatsElsewhere(bp, pr.cfgAgent, pr.qualifiedName)
		plan(pr, target.state.Requests)
	}
	flush()
	// Dependency flushes settle only ordered refunds. At the end, reuse and
	// gates have also resolved, so redistribute their unclaimed reservations
	// through the same follow-up loop with the original rotation seed.
	settleRefunds(len(targets), true)
	for _, pr := range pools {
		for range pr.deferred {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (fresh create deferred)\n", pr.qualifiedName, errPoolSessionCreateBudgetExhausted) //nolint:errcheck
		}
		total.add(pr.stats)
	}
	return total
}

// planPoolRealization is Phase A for requests of one pool (serial, fast):
// select an existing session bead to reuse OR reserve an (alias, slot) for a
// fresh create. It mutates pr.used/pr.usedSlots under serial control so dedup
// and slot allocation remain deterministic, and replaces pr.items with the
// wave's items. A fresh create the create budget refuses is held in
// pr.deferred rather than reported, since a later refund may still serve it.
func planPoolRealization(
	bp *agentBuildParams,
	pr *poolRealization,
	requests []SessionRequest,
	poolDecisionTime time.Time,
	stderr io.Writer,
) {
	cfgAgent, qualifiedName := pr.cfgAgent, pr.qualifiedName
	segmentStart := bp.realizeNow()
	items := make([]poolRealizeWorkItem, 0, len(requests))
	for _, request := range requests {
		// planItem runs the per-request selection and returns the work item;
		// any early-out (skip path) sets item.skip and returns. The single
		// append below keeps slice growth in one place.
		planItem := func() poolRealizeWorkItem {
			item := poolRealizeWorkItem{request: request}
			var prefer *session.Info
			if request.SessionBeadID != "" {
				if candidate, ok := bp.sessionBeads.FindInfoByID(request.SessionBeadID); ok {
					// Defense in depth: ComputePoolDesiredStates filters out
					// named-session beads from pool resume requests. If one
					// slipped through, materializing it here would create a
					// phantom "{name}-N" sibling to the canonical named session.
					if isNamedSessionInfo(candidate) {
						fmt.Fprintf(stderr, "buildDesiredState: pool %q: refusing to materialize named-session bead %s as pool instance (would create phantom %q-N sibling)\n", qualifiedName, candidate.ID, cfgAgent.Name) //nolint:errcheck
						item.skip = true
						return item
					}
					prefer = &candidate
				}
			}
			sessionInfo, slot, plan, err := pr.seatsElsewhere.selectOrPlan(prefer, request, poolDecisionTime, pr.used, pr.usedSlots)
			if unnamed, ok := nameOnlyFallback(request, err); ok {
				fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (starting the seat unnamed)\n", qualifiedName, err) //nolint:errcheck
				item.request = unnamed
				sessionInfo, slot, plan, err = pr.seatsElsewhere.selectOrPlan(prefer, unnamed, poolDecisionTime, pr.used, pr.usedSlots)
			}
			if err != nil {
				switch {
				case errors.Is(err, errPoolSeatRunsElsewhere):
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (retrying next tick)\n", qualifiedName, err) //nolint:errcheck
				case errors.Is(err, errPoolSessionCreateBudgetExhausted):
					pr.deferred = append(pr.deferred, item.request)
				case errors.Is(err, errPoolSessionCreatePartial):
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (partial demand read, fresh create blocked)\n", qualifiedName, err) //nolint:errcheck
				case errors.Is(err, errPoolSessionCreateProviderRed):
					// debug-level: fires every tick during a red episode; not operator noise
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (provider red, fresh create blocked)\n", qualifiedName, err) //nolint:errcheck
				case errors.Is(err, errPoolSessionNameUnavailable):
					// The slot's runtime name is a function of its identity, so
					// it cannot be worked around by minting another one — that
					// is exactly the leak this replaced. The holder is named in
					// the error because a stalled slot is only diagnosable if
					// the operator can see who is sitting on the name.
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (slot stalled on its own runtime name; retrying next tick)\n", qualifiedName, err) //nolint:errcheck
				default:
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (skipping)\n", qualifiedName, err) //nolint:errcheck
				}
				item.skip = true
				return item
			}
			if plan != nil {
				if poolTerminalCreateCooldownActive(bp, cfgAgent, pr.template, plan.qualifiedInstance, plan.metadata[beadmeta.LegacyWorkDirMetadataKey], poolDecisionTime) {
					// The plan already claimed a slot and a create-budget
					// token; give both back so this tick's other requests
					// can use them.
					bp.releasePoolSessionCreate()
					delete(pr.usedSlots, plan.slot)
					fmt.Fprintf(stderr, "buildDesiredState: pool %q request: pool session create skipped: terminal cooldown active (fresh create blocked)\n", qualifiedName) //nolint:errcheck
					item.skip = true
					return item
				}
				item.plan = plan
				item.slot = plan.poolSlot
				return item
			}
			if pr.used[sessionInfo.ID] {
				item.skip = true
				return item
			}
			pr.used[sessionInfo.ID] = true
			item.sessionInfo = sessionInfo
			item.slot = slot
			return item
		}
		item := planItem()
		if item.plan != nil {
			pr.stats.creates++
		}
		items = append(items, item)
	}
	pr.items = items
	pr.stats.plan += bp.realizeNow().Sub(segmentStart)
}

// wavePlanningDependsOn reports whether planning cfgAgent's pool could read a
// row the wave has planned but not yet written: a row of an equivalent
// template (reuse), a row the pool's slot allocator would count as one of its
// own slots, or one that identifies as its canonical singleton. Each planned
// row is judged by the identity it will carry, with its alias assumed
// persisted, which can only over-report. Planning such a pool after the wave
// lands keeps the decision the serial loop made.
func wavePlanningDependsOn(bp *agentBuildParams, wave []*poolRealization, cfgAgent *config.Agent) bool {
	template := cfgAgent.QualifiedName()
	canonical := cfgAgent.UsesCanonicalSingletonPoolIdentity()
	for _, pr := range wave {
		for i := range pr.items {
			plan := pr.items[i].plan
			if plan == nil {
				continue
			}
			if storedTemplateMatchesPoolTemplate(pr.qualifiedName, template, bp.city) {
				return true
			}
			row := plannedPoolRowInfo(pr.qualifiedName, *plan)
			if existingPoolSlotWithConfigInfo(bp.city, cfgAgent, row) > 0 {
				return true
			}
			if canonical && infoIdentifiesAsCanonical(row, template) {
				return true
			}
		}
	}
	return false
}

// plannedPoolRowInfo is the identity a planned fresh pool row of template
// will carry once created.
func plannedPoolRowInfo(template string, plan poolSessionCreatePlan) session.Info {
	agentName := strings.TrimSpace(plan.qualifiedInstance)
	if agentName == "" {
		agentName = template
	}
	info := session.Info{
		Title:         agentName,
		Template:      template,
		AgentName:     agentName,
		Alias:         agentName,
		MetadataState: string(session.StateStartPending),
	}
	if plan.slot > 0 {
		info.PoolSlot = strconv.Itoa(plan.slot)
	}
	return info
}

// poolCreateRef is one planned create of a wave.
type poolCreateRef struct {
	pr  *poolRealization
	idx int
}

// poolCreateLanes partitions a wave's planned creates into lanes: creates
// whose identifier lock sets intersect, directly or through other creates,
// share a lane in wave order, and every other create runs in a lane of its
// own. Contending creates would serialize on their locks anyway; a lane fixes
// the order to the serial loop's. A create whose lock set cannot be derived
// gets its own lane, where the create reports the same error.
func poolCreateLanes(bp *agentBuildParams, wave []*poolRealization) [][]poolCreateRef {
	var refs []poolCreateRef
	for _, pr := range wave {
		for idx := range pr.items {
			if pr.items[idx].plan != nil {
				refs = append(refs, poolCreateRef{pr: pr, idx: idx})
			}
		}
	}
	parent := make([]int, len(refs))
	for i := range parent {
		parent[i] = i
	}
	find := func(i int) int {
		for parent[i] != i {
			parent[i] = parent[parent[i]]
			i = parent[i]
		}
		return i
	}
	owner := make(map[string]int)
	for i, ref := range refs {
		lockIDs, err := plannedPoolCreateLockIdentifiers(bp, ref.pr.cfgAgent, ref.pr.qualifiedName, *ref.pr.items[ref.idx].plan)
		if err != nil {
			continue
		}
		for _, id := range lockIDs {
			first, seen := owner[id]
			if !seen {
				owner[id] = i
				continue
			}
			// Union toward the earlier root so each lane's root is its first create.
			a, b := find(first), find(i)
			if a > b {
				a, b = b, a
			}
			parent[b] = a
		}
	}
	laneOf := make(map[int]int)
	var lanes [][]poolCreateRef
	for i, ref := range refs {
		root := find(i)
		lane, ok := laneOf[root]
		if !ok {
			lane = len(lanes)
			laneOf[root] = lane
			lanes = append(lanes, nil)
		}
		lanes[lane] = append(lanes[lane], ref)
	}
	return lanes
}

// plannedPoolCreateLockIdentifiers is the lock set the guarded create of plan
// will take.
func plannedPoolCreateLockIdentifiers(bp *agentBuildParams, cfgAgent *config.Agent, template string, plan poolSessionCreatePlan) ([]string, error) {
	resolvedTmuxAlias, err := bp.resolveTmuxAliasForAgent(cfgAgent)
	if err != nil {
		return nil, err
	}
	resolvedTmuxAlias, err = validateResolvedPoolTmuxAlias(template, resolvedTmuxAlias)
	if err != nil {
		return nil, err
	}
	_, _, lockIDs, err := poolCreateLockPlan(bp.city, cfgAgent, template, plan.qualifiedInstance, plan.slot, plan.metadata, resolvedTmuxAlias)
	return lockIDs, err
}

// executePoolRealizationWave is Phase B (parallel, bounded) for a wave: it
// materializes every planned create of the wave's pools, lane by lane, on up
// to poolRealizeParallelism workers, and returns the wave's wall time. The
// store write and alias-conflict bookkeeping happen here.
func executePoolRealizationWave(bp *agentBuildParams, wave []*poolRealization, stderr io.Writer) time.Duration {
	start := bp.realizeNow()
	lanes := poolCreateLanes(bp, wave)
	if len(lanes) > 0 {
		workerCount := poolRealizeParallelism
		if workerCount > len(lanes) {
			workerCount = len(lanes)
		}
		jobs := make(chan []poolCreateRef)
		var wg sync.WaitGroup
		for w := 0; w < workerCount; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for lane := range jobs {
					for _, ref := range lane {
						// Recover per create: a dead worker would leave the
						// sender blocked on jobs.
						func() {
							item := &ref.pr.items[ref.idx]
							defer recoverLeg(&item.createErr, "pool "+ref.pr.qualifiedName+" create", stderr)
							info, err := executePlannedPoolSessionBeadCreate(bp, ref.pr.cfgAgent, ref.pr.qualifiedName, *item.plan)
							if err != nil {
								item.createErr = err
								return
							}
							item.sessionInfo = info
						}()
					}
				}
			}()
		}
		for _, lane := range lanes {
			jobs <- lane
		}
		close(jobs)
		wg.Wait()
	}
	return bp.realizeNow().Sub(start)
}

// finalizePoolRealization is Phase C (serial, fast) for one pool's wave items:
// finalize results in original request order. Failed creates release their
// reserved slot here, at end-of-wave — so a failed slot is not reclaimed by
// another request planned in the same wave; it is reclaimed by a later wave or
// the next build tick. The pool's active-session count converges identically;
// only the transient slot numbering differs. Template resolution +
// installAgentSideEffects (hooks.InstallWithResolver + autoSP.RouteACP) remain
// serial pending an audit of their thread-safety.
func finalizePoolRealization(bp *agentBuildParams, pr *poolRealization, desired map[string]TemplateParams, stderr io.Writer) {
	cfgAgent, qualifiedName, stats := pr.cfgAgent, pr.qualifiedName, &pr.stats
	for i := range pr.items {
		item := &pr.items[i]
		if item.skip {
			continue
		}
		if item.plan != nil {
			if item.createErr != nil {
				stats.createErrors++
				pr.failed = poolSessionCreateFailedWithoutWrite(item.createErr) || pr.failed
				fmt.Fprintf(stderr, "buildDesiredState: pool %q request: %v (skipping)\n", qualifiedName, item.createErr) //nolint:errcheck
				if poolSessionCreateFailedWithoutWrite(item.createErr) {
					delete(pr.usedSlots, item.plan.slot)
				}
				continue
			}
			if pr.used[item.sessionInfo.ID] {
				continue
			}
			pr.used[item.sessionInfo.ID] = true
		}
		// item.sessionInfo is the typed session.Info the create/reuse path returns
		// directly (W-pool), so the former raw pool-loop projection is gone; the
		// bind fold and every downstream identity read flow through Info.
		sbInfo := item.sessionInfo
		slot := item.slot
		manualSession := isManualSessionInfoForAgent(sbInfo, cfgAgent)
		var (
			resolveAgent      *config.Agent
			qualifiedInstance string
			poolSlot          int
		)
		if manualSession {
			qualifiedInstance = sessionBeadQualifiedNameInfo(bp.cityPath, cfgAgent, bp.rigs, sbInfo)
			resolveAgent = sessionBeadConfigAgent(cfgAgent, qualifiedInstance)
		} else {
			resolveAgent, qualifiedInstance, poolSlot = poolDesiredRequestIdentity(cfgAgent, slot)
		}
		// Bind using this item's own per-slot qualifiedInstance, not the pool's
		// base qualifiedName: the work dir template expands per-request identity
		// (e.g. {{.AgentBase}}), and qualifiedName is the same for every item of
		// the pool. cfgAgent (not resolveAgent) matches the Phase A create-time
		// call (poolTriggerMetadata via selectOrPlanPoolSessionBead), which also
		// resolves the work dir off the base agent plus the per-slot name.
		stats.bindAttempts++
		segmentStart := bp.realizeNow()
		bound, err := bindPoolSessionTriggerBead(bp, cfgAgent, qualifiedInstance, sbInfo, item.request)
		if unnamed, ok := nameOnlyFallback(item.request, err); ok && item.plan == nil {
			// A reused seat binds unnamed: a live one where it runs, and one
			// that is not alive in the pool's own directory
			// (poolTriggerBindWorkDir). A seat this pass created was created
			// in the work's worktree, so its refusal skips it below.
			stats.bindErrors++
			fmt.Fprintf(stderr, "buildDesiredState: pool %q session %s trigger bead %s: %v (binding the seat unnamed)\n", qualifiedName, sbInfo.ID, item.request.WorkBeadID, err) //nolint:errcheck
			item.request = unnamed
			stats.bindAttempts++
			bound, err = bindPoolSessionTriggerBead(bp, cfgAgent, qualifiedInstance, sbInfo, unnamed)
		}
		stats.bind += bp.realizeNow().Sub(segmentStart)
		if err != nil {
			stats.bindErrors++
			if errors.Is(err, errPoolTriggerWorktreeEvidence) {
				// Unusable ownership evidence is not a partial bind: a reused
				// session left in desired would restart against its previous
				// binding's work dir.
				fmt.Fprintf(stderr, "buildDesiredState: pool %q session %s trigger bead %s: %v (skipping)\n", qualifiedName, sbInfo.ID, item.request.WorkBeadID, err) //nolint:errcheck
				continue
			}
			fmt.Fprintf(stderr, "buildDesiredState: pool %q session %s trigger bead %s: %v (continuing without trigger env)\n", qualifiedName, sbInfo.ID, item.request.WorkBeadID, err) //nolint:errcheck
		} else {
			sbInfo = bound
		}
		segmentStart = bp.realizeNow()
		fpExtra := buildFingerprintExtra(resolveAgent)
		tp, err := resolveTemplateForSessionBeadInfo(bp, resolveAgent, qualifiedInstance, fpExtra, sbInfo)
		stats.resolve += bp.realizeNow().Sub(segmentStart)
		if err != nil {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q session %s: %v (skipping)\n", qualifiedName, sbInfo.ID, err) //nolint:errcheck
			continue
		}
		if manualSession {
			tp.ManualSession = true
			if manualAlias := strings.TrimSpace(sbInfo.Alias); manualAlias != "" {
				tp.Alias = manualAlias
			}
			if qualifiedInstance != "" {
				tp.InstanceName = qualifiedInstance
			} else {
				tp.InstanceName = tp.SessionName
			}
			// Manual sessions are user-owned, even when they still carry legacy
			// pool_slot metadata from before singleton normalization.
			tp.PoolSlot = 0
		} else {
			applyPoolInstanceIdentity(&tp, cfgAgent, qualifiedInstance, poolSlot, sbInfo)
		}
		applyClientProviderChatStartupPrompt(bp, cfgAgent, resolveAgent, qualifiedInstance, sbInfo.Alias, &tp)
		segmentStart = bp.realizeNow()
		installAgentSideEffects(bp, resolveAgent, tp, stderr)
		stats.sideEffects += bp.realizeNow().Sub(segmentStart)
		desired[tp.SessionName] = tp
		stats.realized++
	}
	pr.items = nil
}

// applyPoolInstanceIdentity gives tp, a non-manual pool row's template, its
// pool instance identity in slot poolSlot: the instance name, and the alias
// and runtime identity unless the pool's slot identity is transient.
func applyPoolInstanceIdentity(tp *TemplateParams, cfgAgent *config.Agent, qualifiedInstance string, poolSlot int, sbInfo session.Info) {
	tp.InstanceName = qualifiedInstance
	tp.PoolSlot = poolSlot
	if usesTransientPoolSlotIdentity(cfgAgent) {
		clearPoolTemplateRuntimeIdentity(tp)
	} else {
		tp.Alias = qualifiedInstance
		setPoolTemplateRuntimeIdentityInfo(tp, qualifiedInstance, sbInfo)
	}
}

// computePoolTriggerBindingPatch is the pure key-diff at the heart of
// bindPoolSessionTriggerBead: given the session's current typed Info, the
// dispatch request, and the already-resolved trigger work dir, it returns the
// session-metadata patch that reconciles the trigger/pack/workspace/work-dir
// cluster to the request. Byte-identical to the raw inline diff the function
// used to compute against sessionBead.Metadata; a dedicated oracle
// (TestComputePoolTriggerBindingPatchMatchesRaw) pins it across the clear,
// reassign, store-ref, pack, workspace, and workdir request shapes. An empty
// patch means no change.
func computePoolTriggerBindingPatch(info session.Info, request SessionRequest, workDir string) session.MetadataPatch {
	workBeadID := strings.TrimSpace(request.WorkBeadID)
	metadata := session.MetadataPatch{}
	if workBeadID == "" {
		// Clear: a re-pointed session drops its prior trigger/store-ref and, so it
		// does not inherit the prior fork's "warm" provenance, its parent sid.
		if strings.TrimSpace(info.TriggerBeadID) != "" {
			metadata[beadmeta.TriggerBeadIDMetadataKey] = ""
		}
		if strings.TrimSpace(info.TriggerBeadStoreRef) != "" {
			metadata[beadmeta.TriggerBeadStoreRefMetadataKey] = ""
		}
		if strings.TrimSpace(info.BrainParentSID) != "" {
			metadata[beadmeta.BrainParentSIDMetadataKey] = ""
		}
		return metadata
	}
	oldWorkBeadID := strings.TrimSpace(info.TriggerBeadID)
	if oldWorkBeadID != workBeadID {
		metadata[beadmeta.TriggerBeadIDMetadataKey] = workBeadID
		// On a genuine reassign to a different work bead, reconcile the fork parent
		// to the new work's value (set when the new bead carries one, clear
		// otherwise) so a re-pointed session never inherits the old fork.
		newParentSID := strings.TrimSpace(request.BrainParentSID)
		if strings.TrimSpace(info.BrainParentSID) != newParentSID {
			metadata[beadmeta.BrainParentSIDMetadataKey] = newParentSID
		}
	}
	workStoreRef := strings.TrimSpace(request.WorkStoreRef)
	if workStoreRef != "" && strings.TrimSpace(info.TriggerBeadStoreRef) != workStoreRef {
		metadata[beadmeta.TriggerBeadStoreRefMetadataKey] = workStoreRef
	} else if workStoreRef == "" && oldWorkBeadID != workBeadID && strings.TrimSpace(info.TriggerBeadStoreRef) != "" {
		metadata[beadmeta.TriggerBeadStoreRefMetadataKey] = ""
	}
	if pack := strings.TrimSpace(request.WorkPack); strings.TrimSpace(info.Pack) != pack {
		metadata[beadmeta.PackMetadataKey] = pack
	}
	if workspace := packWorkspaceSlug(request); strings.TrimSpace(info.PackWorkspace) != workspace {
		metadata[beadmeta.PackWorkspaceMetadataKey] = workspace
	}
	// Same-trigger reconciles may omit the title suffix the launcher used, so
	// preserve the recorded path. A live resume-mode session can also claim a
	// retry bead without restarting; in that case the process remains in its
	// existing cwd even though the trigger changes. The concrete session id and
	// active lifecycle state distinguish that continuation from an asleep,
	// fresh, or otherwise reusable session that will start in a newly derived
	// worktree. currently_processing_bead_id is deliberately not required here:
	// that secondary marker can lag the live process and must not authorize a cwd
	// metadata rewrite while the process is still running. A parked seat waking
	// for its pre-assigned work (parkedResumeContinuation) is asleep, but it
	// resumes its conversation, whose transcript is filed under the dir it ran
	// in, so it keeps that dir too; where the binding applies, a recorded dir
	// that cannot host the resume is re-derived (parkedWorkDirKept).
	if workDir != "" {
		targetWorkDir := workDir
		existingWorkDir := strings.TrimSpace(info.WorkDirCanonical)
		if existingWorkDir == "" {
			existingWorkDir = strings.TrimSpace(info.WorkDir)
		}
		liveResumeContinuation := oldWorkBeadID != workBeadID &&
			request.Tier == "resume" &&
			request.SessionBeadID == info.ID &&
			info.State == session.StateActive &&
			info.WakeMode != "fresh"
		if existingWorkDir != "" && (oldWorkBeadID == workBeadID || liveResumeContinuation || parkedResumeContinuation(info, request)) {
			targetWorkDir = existingWorkDir
		}
		if strings.TrimSpace(info.WorkDirCanonical) != targetWorkDir {
			metadata[beadmeta.WorkDirMetadataKey] = targetWorkDir
		}
		if strings.TrimSpace(info.WorkDir) != targetWorkDir {
			metadata[beadmeta.LegacyWorkDirMetadataKey] = targetWorkDir
		}
	}
	return metadata
}

// poolSeatBindingPatch is the binding of the pool seat info for request over
// workDir, as legacy's bind writes it and v2's start-candidate binding carries
// it: computePoolTriggerBindingPatch, except that a seat whose name was
// refused (SessionRequest.NameRefused) and that records a directory moves to
// workDir, the pool's own directory. The unnamed request's clear alone keeps
// the directory the seat's last binding recorded, such as that work's managed
// worktree, where the seat would start and leave the pool's unbound work
// (hookClaimUnboundWorkOutsideSeat). A seat that records none starts in the
// pool's own directory already, as a fresh unnamed seat does, and no workDir
// keeps the seat where it is: legacy passes none for a live seat
// (poolTriggerBindWorkDir).
func poolSeatBindingPatch(info session.Info, request SessionRequest, workDir string) session.MetadataPatch {
	patch := computePoolTriggerBindingPatch(info, request, workDir)
	if !request.NameRefused || workDir == "" || preparedStartSessionWorkDir(info) == "" {
		return patch
	}
	return withRederivedWorkDir(patch, info, workDir)
}

// bindPoolSessionTriggerBead reconciles a pool session bead's trigger/pack/
// workspace/work-dir cluster to its dispatch request. The SESSION side is typed
// session.Info (WI-5 W3): it computes the byte-identical key diff via
// computePoolTriggerBindingPatch and persists it through the session front
// door's ONE-Update chokepoint (Store.UpdateMetadataInfo → single
// Store.Update(UpdateOpts{Metadata})). The write is byte-identical to the
// beadStore.Update this path used before the typed migration (same sorted
// --set-metadata args in one backend op), which the SetMetadataBatch route it
// briefly took could not guarantee: on an exec: or partial-write backend a
// per-key decomposition can commit an arbitrary subset of the trigger/store-ref/
// brain-parent/pack/workspace/workdir cluster, leaving a mixed provenance row.
// UpdateMetadataInfo commits the whole cluster all-or-nothing and folds the patch
// onto the returned Info only on success; on failure it returns info UNCHANGED
// with the error. It returns the bound Info; the caller folds the returned
// boundInfo into the Info-taking resolveTemplateForSessionBeadInfo chain (WI-5 W4
// dropped the former raw-bead mirror and retired the raw wrapper). A dry-run
// build with no store folds locally without a write.
func bindPoolSessionTriggerBead(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, info session.Info, request SessionRequest) (session.Info, error) {
	if info.ID == "" {
		return info, nil
	}
	workDir, err := poolTriggerBindWorkDir(bp, cfgAgent, qualifiedName, info, request)
	if err != nil {
		return info, err
	}
	patch := poolSeatBindingPatch(info, request, workDir)
	cityPath := ""
	if bp != nil {
		cityPath = bp.cityPath
	}
	if sameTriggerWorkDirStale(cityPath, info, request, workDir) && !poolSeatAlive(bp, cfgAgent, info) {
		if bp != nil && bp.stderr != nil {
			fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q session %s: trigger bead %s runs in its managed worktree %s, not the recorded work dir %s; binding the worktree\n", qualifiedName, info.ID, request.WorkBeadID, workDir, preparedStartSessionWorkDir(info)) //nolint:errcheck // best-effort stderr
		}
		patch = withRederivedWorkDir(patch, info, workDir)
	} else if kept := parkedWorkDirKept(info, request, workDir); kept != "" && bp != nil && !bp.planOnly {
		if err := parkedWorkDirUsable(bp.city, bp.cityPath, cfgAgent, kept, workDir); err != nil {
			if bp.stderr != nil {
				fmt.Fprintf(bp.stderr, "buildDesiredState: pool %q session %s: not resuming in its recorded work dir: %v; binding %s, where it starts fresh\n", qualifiedName, info.ID, err, workDir) //nolint:errcheck // best-effort stderr
			}
			patch = withRederivedWorkDir(patch, info, workDir)
		}
	}
	if len(patch) == 0 {
		return info, nil
	}
	if bp != nil && bp.planOnly {
		return info, errPlanOnlyEffect
	}
	if bp != nil && bp.realizeProbe != nil {
		bp.realizeProbe.bindWrites.Add(1)
	}
	if bp == nil || bp.beadStore == nil {
		return info.ApplyPatch(patch), nil
	}
	boundInfo, err := sessionFrontDoor(bp.beadStore).UpdateMetadataInfo(info, patch)
	if err != nil {
		return info, bindWriteFailure(request, err)
	}
	return boundInfo, nil
}

// bindWriteFailure marks a failed binding write that was to place the seat
// in a directory (errPoolTriggerBindWriteFailed): a managed-worktree
// request's verified workspace, or the pool's own directory for a refused
// name (SessionRequest.NameRefused). The directory never reached the session
// bead, so the stamped binding still names the previous bead's work dir and
// the caller must skip the item rather than reuse it.
func bindWriteFailure(request SessionRequest, err error) error {
	if request.WorktreeSpec == nil && !request.NameRefused {
		return err
	}
	return fmt.Errorf("%w: %w", errPoolTriggerBindWriteFailed, err)
}

// namedTriggerRefIsSameStore reports whether a named session's stamped
// gc.trigger_bead_store_ref names the city store that bindNamedSessionTriggerBead
// was handed. Empty is the unstamped same-store default; "city" and
// "city:<cityName>" are the two same-store spellings normalizeDemandStoreRef
// already collapses onto the city. Everything else -- "rig:*", class refs,
// another city's name, anything unrecognized -- is treated as a different
// store. The match is exact by design: a ref this function cannot confidently
// place is one whose target it cannot read, and a stale stamp is cheaper than
// a wrong clear.
func namedTriggerRefIsSameStore(storeRef, cityName string) bool {
	storeRef = strings.TrimSpace(storeRef)
	cityName = strings.TrimSpace(cityName)
	switch {
	case storeRef == "", storeRef == "city":
		return true
	case cityName != "" && storeRef == "city:"+cityName:
		return true
	default:
		return false
	}
}

// bindNamedSessionTriggerBead clears a named session's trigger stamp when its
// stamped target is no longer workable (absent, closed, or blocked -- the last
// read off bd's IsBlocked ready-work projection, since production stores fold
// the raw `blocked` status into "open"), mirroring bindPoolSessionTriggerBead's
// clear semantics for the pool path.
// Unlike pool dispatch, the named path has no per-tick SessionRequest that
// already reflects "no ready work" -- resolvePreservedConfiguredNamedSessionTemplate
// only replays whatever is currently stamped -- so without this check a
// parked target re-aims every subsequent seat indefinitely (gascity#4373).
// A stamp naming a rig's store (per namedTriggerRefIsSameStore) is left
// untouched. The same-store city spellings do reach the status check -- the
// reported #4373 shape stamps one ("city"/"city:<name>"), so bailing on every
// non-empty ref would no-op on exactly the case this exists for.
//
// store holds the session row and takes the write. trigger reads the target
// from the store that owns it, which in a split city is not the session store,
// so a miss there would pass for a bead that is gone; nil reads store. It must
// also answer whether the target is blocked (legsNamedStampResolver), which a
// live read cannot.
func bindNamedSessionTriggerBead(store beads.Store, trigger warmClaimTriggerResolver, info session.Info, cityName string) (session.Info, error) {
	triggerID := strings.TrimSpace(info.TriggerBeadID)
	if triggerID == "" || store == nil {
		return info, nil
	}
	if !namedTriggerRefIsSameStore(info.TriggerBeadStoreRef, cityName) {
		return info, nil
	}
	get := trigger
	if get == nil {
		get = store.Get
	}
	target, err := get(triggerID)
	stale := errors.Is(err, beads.ErrNotFound)
	if err != nil && !stale {
		// Lookup failed for a reason other than "gone" (e.g. a transient
		// backend error): don't misjudge a bead we couldn't actually read.
		return info, nil
	}
	if !stale {
		// mapBdStatus folds bd's raw `blocked` into "open" (gc-4zb/#4395), so a
		// literal status check never fires through BdStore/DoltLite/NativeDolt.
		// IsBlocked is bd's denormalized ready-work projection and is the signal
		// the wake side already uses for #4726. A nil projection (native DoltLite
		// snapshots, pre-1.0.5 bd) fails open: the stamp survives one more tick
		// rather than risking a wrong clear. The literal check stays for stores
		// that do surface the raw status.
		stale = target.Status == "closed" ||
			target.Status == "blocked" ||
			(target.IsBlocked != nil && *target.IsBlocked)
	}
	if !stale {
		return info, nil
	}
	// A same-store city ref reaches here stamped, so clear the whole cluster
	// rather than leaving a store-ref key pointing at a trigger id that no
	// longer exists -- the same keys the pool path clears in
	// computePoolTriggerBindingPatch.
	patch := session.MetadataPatch{beadmeta.TriggerBeadIDMetadataKey: ""}
	if strings.TrimSpace(info.TriggerBeadStoreRef) != "" {
		patch[beadmeta.TriggerBeadStoreRefMetadataKey] = ""
	}
	if strings.TrimSpace(info.BrainParentSID) != "" {
		patch[beadmeta.BrainParentSIDMetadataKey] = ""
	}
	return sessionFrontDoor(store).UpdateMetadataInfo(info, patch)
}

// errPoolTriggerWorktreeEvidence marks a bind failure caused by unusable
// worktree ownership evidence. The caller must skip such an item rather than
// continue without trigger env: continuing would restart a reused session
// against whatever work dir its previous binding left behind.
var errPoolTriggerWorktreeEvidence = errors.New("pool trigger worktree evidence")

// errPoolTriggerBindWriteFailed marks a failed binding write that was to
// place the seat in a directory (bindWriteFailure). It is
// errPoolTriggerWorktreeEvidence, so the caller skips the item, but it
// refuses no evidence, so no unnamed bind retries it (nameOnlyFallback).
var errPoolTriggerBindWriteFailed = fmt.Errorf("%w: binding write failed", errPoolTriggerWorktreeEvidence)

// nameOnlyFallback returns request unnamed (unnamedPoolRequest) and true when
// it only names its seat (SessionRequest.NameOnly) and err refused its work's
// worktree evidence (errPoolTriggerWorktreeEvidence): the custom count still
// places the seat, which no longer starts in that work's worktree. A failed
// binding write (errPoolTriggerBindWriteFailed) refuses no evidence: it skips
// the seat, as it skips a named request's.
func nameOnlyFallback(request SessionRequest, err error) (SessionRequest, bool) {
	if !request.NameOnly || !errors.Is(err, errPoolTriggerWorktreeEvidence) || errors.Is(err, errPoolTriggerBindWriteFailed) {
		return request, false
	}
	return unnamedPoolRequest(request), true
}

// errPlanOnlyEffect refuses an effect attempted with planOnly build params.
var errPlanOnlyEffect = errors.New("plan-only build params refuse effects")

func verifiedPoolTriggerWorkDir(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, request SessionRequest) (string, error) {
	if strings.TrimSpace(request.WorktreeError) != "" {
		return "", fmt.Errorf("%w invalid: %s", errPoolTriggerWorktreeEvidence, request.WorktreeError)
	}
	if request.WorktreeSpec == nil {
		return poolTriggerWorkDir(bp, cfgAgent, qualifiedName, request), nil
	}
	spec := *request.WorktreeSpec
	workID := strings.TrimSpace(request.WorkBeadID)
	if workID == "" || strings.TrimSpace(spec.BeadID) != workID {
		return "", fmt.Errorf("%w: bead %q does not match request bead %q", errPoolTriggerWorktreeEvidence, spec.BeadID, workID)
	}
	// A row read from a relocated class binding is grouped under the city key,
	// which says where it lives, not who owns it. Its owner is the row's own
	// gc.root_store_ref, which the spec already carries (worktreeSpecForBead),
	// so there is no second store to compare; worktree.Verify still proves the
	// on-disk provenance names that bead and owner.
	storeRef := strings.TrimSpace(request.WorkStoreRef)
	if storeRef != "" && !request.WorkBindingResident && canonicalEvidenceStoreRef(spec.StoreRef) != canonicalEvidenceStoreRef(storeRef) {
		return "", fmt.Errorf("%w: store %q does not match request store %q", errPoolTriggerWorktreeEvidence, spec.StoreRef, storeRef)
	}
	if bp != nil && bp.planOnly {
		// worktree.Verify probes the filesystem and git, so a plan has no
		// verified work dir. selectOrPlanPoolSessionBead puts the spec on the
		// create plan instead; the create effect must verify it and stamp
		// gc.work_dir before it writes the row.
		return "", nil
	}
	return verifyPoolTriggerWorktree(bp, spec)
}

// verifyPoolTriggerWorktree verifies spec's worktree on disk and in git,
// counting the probe: a realize's, never a plan's (verifiedPoolTriggerWorkDir).
func verifyPoolTriggerWorktree(bp *agentBuildParams, spec worktree.Spec) (string, error) {
	if bp != nil && bp.realizeProbe != nil {
		bp.realizeProbe.worktreeVerifies.Add(1)
	}
	report, err := worktree.Verify(spec)
	if err != nil {
		return "", fmt.Errorf("%w: verification failed: %w", errPoolTriggerWorktreeEvidence, err)
	}
	return report.Path, nil
}

// canonicalEvidenceStoreRef collapses the spellings one store answers to, so
// the evidence guard can compare a request against workspace provenance. The
// two sides speak different vocabularies: demand records a probe shorthand
// ("city", or a bare rig name from the cold-wake probe's activeStores) while
// the worktree spec carries the bead's canonical gc.root_store_ref
// ("city:<name>", "rig:<name>"). Comparing those literally refuses a workspace
// that is in fact ours. Collapsing them keeps the cross-store guard closed:
// two different rigs still never compare equal.
func canonicalEvidenceStoreRef(storeRef string) string {
	storeRef = strings.TrimSpace(storeRef)
	switch {
	case storeRef == "":
		return ""
	case storeRef == "city", strings.HasPrefix(storeRef, "city:"), storeref.IsClassRef(storeRef):
		return "city"
	case strings.HasPrefix(storeRef, "rig:"):
		return "rig:" + strings.TrimSpace(strings.TrimPrefix(storeRef, "rig:"))
	default:
		// The only bare names in the demand vocabulary are rig names.
		//
		// A rig literally named "city" is ambiguous here, because the city
		// store's own probe ref is the bare string "city". That ambiguity is
		// older and wider than this guard: the same collision already exists
		// in every demand key built from the probe vocabulary. Nothing is
		// reserved at config validation. This guard resolves it fail-closed,
		// refusing the workspace rather than binding a session to a store it
		// cannot prove it owns.
		return "rig:" + storeRef
	}
}

// poolTriggerWorkDir is the directory a seat runs request's work in when that
// work is bound to no managed worktree: the pool's own configured directory
// for qualifiedName, routed by pack and workspace (poolWorkDirUnder). A
// request with no work has none, except a refused name's
// (SessionRequest.NameRefused): its seat runs in the pool's own directory.
func poolTriggerWorkDir(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, request SessionRequest) string {
	if bp == nil || cfgAgent == nil || (strings.TrimSpace(request.WorkBeadID) == "" && !request.NameRefused) {
		return ""
	}
	// Pure path computation: this feeds a metadata patch, so it must never
	// create directories (gc-r9fx dry-run purity).
	resolveWorkDir := resolveConfiguredWorkDirPath
	if bp.planOnly {
		// The stale-ancestor worktree check reads the filesystem, so a plan
		// skips it; the effect that writes the work dir runs it.
		resolveWorkDir = resolveConfiguredWorkDirPathUnvalidated
	}
	base, err := resolveWorkDir(bp.cityPath, bp.cityName, qualifiedName, cfgAgent, bp.rigs)
	if err != nil || strings.TrimSpace(base) == "" {
		return ""
	}
	return poolWorkDirUnder(base, request)
}

// poolWorkDirUnder routes request's work under base, the pool session's
// configured directory: a pack's work to the pack's directory beside base, and
// an explicit workspace to its own subdirectory. `gc hook --claim` routes a
// candidate the same way to tell whether the controller starts that work's
// session in the claiming seat's directory (hookPoolSeat.unboundWorkDir).
func poolWorkDirUnder(base string, request SessionRequest) string {
	if pack := strings.TrimSpace(request.WorkPack); pack != "" {
		packDir := filepath.Join(filepath.Dir(base), pack)
		if workspace := packWorkspaceSlug(request); workspace != "" {
			return filepath.Join(packDir, workspace)
		}
		return packDir
	}
	if workspace := packWorkspaceSlug(request); workspace != "" {
		return filepath.Join(base, workspace)
	}
	return base
}

func packWorkspaceSlug(request SessionRequest) string {
	if explicit := safeWorkspaceName(request.WorkWorkspace, 96); explicit != "" {
		return explicit
	}
	return ""
}

func safeWorkspaceName(value string, maxLen int) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "." || value == ".." || strings.ContainsAny(value, `/\`) {
		return ""
	}
	var b strings.Builder
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			return ""
		}
		if maxLen > 0 && b.Len() >= maxLen {
			break
		}
	}
	return strings.Trim(b.String(), ".-_")
}

// usesTransientPoolSlotIdentity reports whether cfgAgent's pool members are
// identified by a rebinding numeric slot ("rig/claude-1") rather than a stable
// name. Such a slot is bookkeeping, not identity: the controller hands it to a
// fresh session whenever the previous holder dies, so a work bead assigned to
// it names a chair, not an occupant.
//
// That distinction decides whether a session may claim under the name.
// `gc hook --claim` writes GC_ALIAS as the assignee (#4981), which is correct
// for the stable identities — a configured named session, a canonical singleton
// pool member, a namepool name like "nux" — because those double as the
// session's mail address and stay put across restarts. A numeric slot does not,
// and claiming under it produced ownership no reconciler guard could resolve to
// a live session: the drain guard saw no assigned work and drained live
// claim-holders. Transient slots therefore stay out of every identity channel
// (bead alias, GC_ALIAS, GC_AGENT/BEADS_ACTOR) and the session claims under its
// own session name, restoring the original unaliased-pool design (bc2ee15ac4).
func usesTransientPoolSlotIdentity(cfgAgent *config.Agent) bool {
	if cfgAgent == nil {
		return false
	}
	if strings.TrimSpace(cfgAgent.Namepool) != "" || len(cfgAgent.NamepoolNames) > 0 {
		return false
	}
	return !cfgAgent.UsesCanonicalSingletonPoolIdentity()
}

func poolDesiredRequestIdentity(cfgAgent *config.Agent, slot int) (*config.Agent, string, int) {
	qualifiedName := cfgAgent.QualifiedName()
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return cfgAgent, qualifiedName, 0
	}
	instanceName := poolInstanceName(cfgAgent.Name, slot, cfgAgent)
	qualifiedInstance := cfgAgent.QualifiedInstanceName(instanceName)
	instanceAgent := deepCopyAgent(cfgAgent, instanceName, cfgAgent.Dir)
	return &instanceAgent, qualifiedInstance, slot
}

// staleNonExpandingPoolSessionBeadInfo is the session.Info mirror of
// staleNonExpandingPoolSessionBead: it resolves the same non-expanding
// singleton-pool identity from typed Info fields (agent_name/label fallback via
// sessionBeadAgentNameInfo, Alias, Title, agent:<name> labels, PoolSlot) instead
// of raw bead metadata.
func staleNonExpandingPoolSessionBeadInfo(cfgAgent *config.Agent, info session.Info) bool {
	if !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return false
	}
	if isManualSessionInfoForAgent(info, cfgAgent) {
		return false
	}
	if nonExpandingPoolIdentitySlot(cfgAgent, sessionBeadAgentNameInfo(info)) > 0 {
		return true
	}
	if nonExpandingPoolIdentitySlot(cfgAgent, info.Alias) > 0 {
		return true
	}
	if nonExpandingPoolIdentitySlot(cfgAgent, info.Title) > 0 {
		return true
	}
	for _, label := range info.Labels {
		label = strings.TrimSpace(label)
		if strings.HasPrefix(label, "agent:") && nonExpandingPoolIdentitySlot(cfgAgent, strings.TrimPrefix(label, "agent:")) > 0 {
			return true
		}
	}
	return strings.TrimSpace(info.PoolSlot) != ""
}

func nonExpandingPoolIdentitySlot(cfgAgent *config.Agent, identity string) int {
	if !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	// Accept any numeric -N suffix, not only configured pool bounds: these
	// beads are stale singleton artifacts and may have been written externally.
	return resolvePersistedPoolIdentitySlot(cfgAgent, true, identity)
}

func setTemplateEnvIdentity(tp *TemplateParams, identity string) {
	if tp == nil || identity == "" {
		return
	}
	if tp.Env == nil {
		tp.Env = make(map[string]string)
	}
	tp.Env["GC_AGENT"] = identity
	tp.Env["GC_ALIAS"] = identity
	tp.EnvIdentityStamped = true
}

// resolveTemplateForSessionBeadInfo resolves the TemplateParams for a session bead
// from its session.Info. It reads only session_name, the trigger stamp, and
// pack — all verbatim raw mirrors on session.Info. A stamped row gets only the
// presence-only demand marker (sessionDemandSpawnEnv), never the trigger id: the
// stamp is controller-side demand bookkeeping, not the bead the session claims.
// Its callers hold the Info directly (from the typed snapshot via FindInfoByID,
// or a single boundary projection at the raw dependency-floor / pool-create
// seams); the former raw resolveTemplateForSessionBead wrapper was retired in
// WI-5 W4.
func resolveTemplateForSessionBeadInfo(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	qualifiedName string,
	fpExtra map[string]string,
	info session.Info,
) (TemplateParams, error) {
	local := *bp
	local.beadNames = map[string]string{qualifiedName: info.SessionNameMetadata}
	tp, err := resolveTemplatePrepared(&local, cfgAgent, qualifiedName, fpExtra)
	if err != nil {
		return tp, err
	}
	if demand := sessionDemandSpawnEnv(info); demand != nil {
		if tp.Env == nil {
			tp.Env = make(map[string]string)
		}
		maps.Copy(tp.Env, demand)
		if pack := strings.TrimSpace(info.Pack); pack != "" {
			tp.Env["GC_PACKER_PACK"] = pack
		}
	}
	return tp, nil
}

// canonicalSessionIdentity returns the agent and qualified name to use when
// resolving a pool-managed session bead through resolveTemplate /
// resolveTemplateForSessionBeadInfo. Scoped to the pool case on purpose:
// realizePoolDesiredSessions uses a deep-copied instance agent +
// qualifiedInstance, and this helper is what makes the other pool-backed
// paths (rediscovery, store-backed dependency-floor) agree. GC_ALIAS and
// the Restart-policy FingerprintExtra keys are part of CoreFingerprint, so
// divergent shapes across ticks trip the reconciler's config-drift drain.
//
// Named beads resolve to their own stored alias (configured_named_identity),
// NOT the shared backing template's qualified name. The main named-session
// loop builds the session with spec.Identity; this rediscovery seam must
// return the same identity or ParseQualifiedName binds AgentBase to the
// template's base name, and every named session backed by that template
// resolves work_dir to one shared directory instead of its own. A named bead
// with no stored identity (legacy, pre-stamp) falls back to the template QN,
// unchanged from before. NOTE: this aligns the (agent, qualifiedName) pair and
// therefore WorkDir/AgentBase; the rest of the named TemplateParams Env shape
// (GC_SESSION_ORIGIN=named, ConfiguredNamedIdentity/Mode) is still authored
// only by the named-session loop, so Env-side drift across rediscovery vs.
// that loop remains a separate follow-up.
//
// Rules:
//   - Named bead with stored identity → (cfgAgent, configured_named_identity).
//   - Named bead without stored identity → (cfgAgent, cfgAgent.QualifiedName()).
//   - Non-expanding agent → (cfgAgent, cfgAgent.QualifiedName()).
//   - Instance-expanding agent with a stamped pool_slot → (deepCopyAgent
//     at that slot, qualifiedInstance). Matches realizePoolDesiredSessions.
//   - Instance-expanding agent without a slot stamp → (cfgAgent,
//     cfgAgent.QualifiedName()); realize will claim and stamp later.
func canonicalSessionIdentity(cfgAgent *config.Agent, bead beads.Bead) (*config.Agent, string) {
	return canonicalSessionIdentityWithConfig(nil, cfgAgent, bead)
}

func canonicalSessionIdentityWithConfig(cfg *config.City, cfgAgent *config.Agent, bead beads.Bead) (*config.Agent, string) {
	if cfgAgent == nil {
		return nil, ""
	}
	if isNamedSessionBead(bead) {
		// A named-session bead's work_dir/AgentBase must resolve from its own
		// stored alias, not from the shared backing template. The named-session
		// loop builds the session with spec.Identity; this rediscovery seam must
		// return the same identity or ParseQualifiedName yields the template's
		// base name, collapsing every named session on that template onto one
		// work_dir. In practice this bites on_demand sessions, which can fall
		// through the named-session loop's mode gate and get their identity
		// recomputed here.
		if identity := namedSessionIdentity(bead); identity != "" {
			return cfgAgent, identity
		}
		return cfgAgent, cfgAgent.QualifiedName()
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return cfgAgent, cfgAgent.QualifiedName()
	}
	slot := existingPoolSlotWithConfig(cfg, cfgAgent, bead)
	if slot <= 0 {
		return cfgAgent, cfgAgent.QualifiedName()
	}
	instanceAgent, qualifiedInstance, _ := poolDesiredRequestIdentity(cfgAgent, slot)
	return instanceAgent, qualifiedInstance
}

// canonicalSessionIdentityWithConfigInfo is the session.Info form of
// canonicalSessionIdentityWithConfig: it resolves the (agent, qualifiedName) pair
// from the typed projection, deferring the pool-slot lookup to
// existingPoolSlotWithConfigInfo. Byte-identical to the raw form, oracle-pinned by
// TestCanonicalSessionIdentityWithConfigInfoMatchesRaw.
func canonicalSessionIdentityWithConfigInfo(cfg *config.City, cfgAgent *config.Agent, info session.Info) (*config.Agent, string) {
	if cfgAgent == nil {
		return nil, ""
	}
	if isNamedSessionInfo(info) {
		// Mirror of the raw form's named-bead branch: resolve from the
		// session's own stored alias so rediscovery reproduces the identity
		// the named-session loop assigned, and work_dir does not collapse
		// onto the backing template's path. Both forms must change together —
		// TestCanonicalSessionIdentityWithConfigInfoMatchesRaw pins them to
		// identical behavior. See canonicalSessionIdentityWithConfig.
		if identity := namedSessionIdentityInfo(info); identity != "" {
			return cfgAgent, identity
		}
		return cfgAgent, cfgAgent.QualifiedName()
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return cfgAgent, cfgAgent.QualifiedName()
	}
	slot := existingPoolSlotWithConfigInfo(cfg, cfgAgent, info)
	if slot <= 0 {
		return cfgAgent, cfgAgent.QualifiedName()
	}
	instanceAgent, qualifiedInstance, _ := poolDesiredRequestIdentity(cfgAgent, slot)
	return instanceAgent, qualifiedInstance
}

func sessionBeadQualifiedName(cityPath string, cfgAgent *config.Agent, rigs []config.Rig, sessionBead beads.Bead) string {
	if cfgAgent == nil {
		return ""
	}
	persistedAgentName := normalizeSessionBeadQualifiedName(cfgAgent, sessionBeadAgentName(sessionBead))
	if persistedAgentName != "" {
		if !cfgAgent.SupportsMultipleSessions() || persistedAgentName != cfgAgent.QualifiedName() {
			return persistedAgentName
		}
	}
	explicitName := ""
	if strings.TrimSpace(sessionBead.Metadata["session_name_explicit"]) == boolMetadata(true) {
		explicitName = strings.TrimSpace(sessionBead.Metadata["session_name"])
	}
	// Legacy aliasless pooled beads predate agent_name/session_name_explicit
	// backfills. Their persisted session_name is the only stable concrete
	// identity we can recover during rediscovery, even when it used the
	// historical s-<id> form.
	if explicitName == "" && strings.TrimSpace(sessionBead.Metadata["alias"]) == "" && persistedAgentName == cfgAgent.QualifiedName() && cfgAgent.SupportsMultipleSessions() {
		explicitName = strings.TrimSpace(sessionBead.Metadata["session_name"])
	}
	if explicitName == "" && strings.TrimSpace(sessionBead.Metadata["alias"]) == "" && persistedAgentName == "" && cfgAgent.SupportsMultipleSessions() {
		explicitName = strings.TrimSpace(sessionBead.Metadata["session_name"])
	}
	qualifiedName := workdirutil.SessionQualifiedName(
		cityPath,
		*cfgAgent,
		rigs,
		strings.TrimSpace(sessionBead.Metadata["alias"]),
		explicitName,
	)
	if qualifiedName != "" {
		return qualifiedName
	}
	return cfgAgent.QualifiedName()
}

// sessionBeadQualifiedNameInfo is the session.Info form of
// sessionBeadQualifiedName: it recovers a manual/pooled session's persisted
// qualified identity from the typed projection (agent_name via
// sessionBeadAgentNameInfo, session_name_explicit, alias, raw session_name)
// instead of cracking the raw bead. Byte-identical to the raw form, oracle-pinned
// by TestSessionBeadQualifiedNameInfoMatchesRaw.
func sessionBeadQualifiedNameInfo(cityPath string, cfgAgent *config.Agent, rigs []config.Rig, info session.Info) string {
	if cfgAgent == nil {
		return ""
	}
	persistedAgentName := normalizeSessionBeadQualifiedName(cfgAgent, sessionBeadAgentNameInfo(info))
	if persistedAgentName != "" {
		if !cfgAgent.SupportsMultipleSessions() || persistedAgentName != cfgAgent.QualifiedName() {
			return persistedAgentName
		}
	}
	explicitName := ""
	if strings.TrimSpace(info.SessionNameExplicit) == boolMetadata(true) {
		explicitName = strings.TrimSpace(info.SessionNameMetadata)
	}
	// Legacy aliasless pooled beads predate agent_name/session_name_explicit
	// backfills. Their persisted session_name is the only stable concrete
	// identity we can recover during rediscovery, even when it used the
	// historical s-<id> form.
	if explicitName == "" && strings.TrimSpace(info.Alias) == "" && persistedAgentName == cfgAgent.QualifiedName() && cfgAgent.SupportsMultipleSessions() {
		explicitName = strings.TrimSpace(info.SessionNameMetadata)
	}
	if explicitName == "" && strings.TrimSpace(info.Alias) == "" && persistedAgentName == "" && cfgAgent.SupportsMultipleSessions() {
		explicitName = strings.TrimSpace(info.SessionNameMetadata)
	}
	qualifiedName := workdirutil.SessionQualifiedName(
		cityPath,
		*cfgAgent,
		rigs,
		strings.TrimSpace(info.Alias),
		explicitName,
	)
	if qualifiedName != "" {
		return qualifiedName
	}
	return cfgAgent.QualifiedName()
}

func normalizeSessionBeadQualifiedName(cfgAgent *config.Agent, identity string) string {
	if cfgAgent == nil {
		return strings.TrimSpace(identity)
	}
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return ""
	}
	if identity == cfgAgent.QualifiedName() || strings.Contains(identity, "/") {
		return identity
	}
	if cfgAgent.BindingName != "" && strings.HasPrefix(identity, cfgAgent.BindingName+".") {
		return identity
	}
	return cfgAgent.QualifiedInstanceName(identity)
}

func sessionBeadConfigAgent(cfgAgent *config.Agent, qualifiedName string) *config.Agent {
	if cfgAgent == nil || !cfgAgent.SupportsMultipleSessions() || strings.TrimSpace(qualifiedName) == "" || qualifiedName == cfgAgent.QualifiedName() {
		return cfgAgent
	}
	localName := strings.TrimSpace(qualifiedName)
	if cfgAgent.Dir != "" {
		localName = strings.TrimPrefix(localName, cfgAgent.Dir+"/")
	}
	if cfgAgent.BindingName != "" {
		localName = strings.TrimPrefix(localName, cfgAgent.BindingName+".")
	}
	instanceAgent := deepCopyAgent(cfgAgent, localName, cfgAgent.Dir)
	return &instanceAgent
}

func existingPoolSlot(cfgAgent *config.Agent, sessionBead beads.Bead) int {
	if cfgAgent == nil {
		return 0
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	if sessionBead.Metadata["pool_slot"] != "" {
		if slot, err := strconv.Atoi(strings.TrimSpace(sessionBead.Metadata["pool_slot"])); err == nil && slot > 0 {
			return slot
		}
	}
	if slot := resolvePersistedPoolIdentitySlot(cfgAgent, true, sessionBeadAgentName(sessionBead), sessionBead.Metadata["alias"]); slot > 0 {
		return slot
	}
	if strings.TrimSpace(sessionBead.Metadata["alias"]) == "" && !beadOwnsPoolSessionName(sessionBead) {
		if slot := resolvePersistedPoolIdentitySlot(cfgAgent, true, sessionBead.Metadata["session_name"]); slot > 0 {
			return slot
		}
	}
	return 0
}

// existingPoolSlotInfo is the session.Info sibling of existingPoolSlot, reading
// typed Info fields (PoolSlot / Alias / SessionNameMetadata) and the Info
// classifiers instead of raw bead metadata. Equivalence-proven.
func existingPoolSlotInfo(cfgAgent *config.Agent, info session.Info) int {
	if cfgAgent == nil {
		return 0
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	if info.PoolSlot != "" {
		if slot, err := strconv.Atoi(strings.TrimSpace(info.PoolSlot)); err == nil && slot > 0 {
			return slot
		}
	}
	if slot := resolvePersistedPoolIdentitySlot(cfgAgent, true, sessionBeadAgentNameInfo(info), info.Alias); slot > 0 {
		return slot
	}
	if strings.TrimSpace(info.Alias) == "" && !infoOwnsPoolSessionName(info) {
		if slot := resolvePersistedPoolIdentitySlot(cfgAgent, true, info.SessionNameMetadata); slot > 0 {
			return slot
		}
	}
	return 0
}

func resolvePersistedPoolIdentitySlot(cfgAgent *config.Agent, allowLocalIdentity bool, candidates ...string) int {
	if cfgAgent == nil {
		return 0
	}
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if slot := resolvePoolSlot(name, cfgAgent.QualifiedName()); slot > 0 {
			return slot
		}
		if cfgAgent.BindingName != "" {
			if slot := resolvePoolSlot(name, cfgAgent.BindingQualifiedName()); slot > 0 {
				return slot
			}
		}
		if cfgAgent.BindingName == "" && allowLocalIdentity {
			if slot := resolvePoolSlot(name, cfgAgent.Name); slot > 0 {
				return slot
			}
		}
		for idx, themed := range cfgAgent.NamepoolNames {
			themed = strings.TrimSpace(themed)
			if themed == "" {
				continue
			}
			if themed == name {
				return idx + 1
			}
			if strings.TrimSpace(cfgAgent.QualifiedInstanceName(themed)) == name {
				return idx + 1
			}
		}
	}
	return 0
}

func poolSlotHasConfiguredBound(cfgAgent *config.Agent) bool {
	if cfgAgent == nil {
		return false
	}
	if len(cfgAgent.NamepoolNames) > 0 {
		return true
	}
	if maxSessions := cfgAgent.EffectiveMaxActiveSessions(); maxSessions != nil {
		return true
	}
	return false
}

func inBoundsPoolSlot(cfgAgent *config.Agent, slot int) bool {
	if cfgAgent == nil || slot <= 0 || !poolSlotHasConfiguredBound(cfgAgent) {
		return false
	}
	if len(cfgAgent.NamepoolNames) > 0 && slot > len(cfgAgent.NamepoolNames) {
		return false
	}
	if maxSessions := cfgAgent.EffectiveMaxActiveSessions(); maxSessions != nil && *maxSessions > 0 && slot > *maxSessions {
		return false
	}
	return true
}

func usablePoolIdentitySlot(cfgAgent *config.Agent, slot int) bool {
	if slot <= 0 {
		return false
	}
	if !poolSlotHasConfiguredBound(cfgAgent) {
		return true
	}
	return inBoundsPoolSlot(cfgAgent, slot)
}

func existingPoolSlotWithConfig(cfg *config.City, cfgAgent *config.Agent, sessionBead beads.Bead) int {
	if cfgAgent == nil {
		return 0
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	storedTemplateMatches := cfg == nil || storedTemplateMatchesPoolTemplate(sessionBeadStoredTemplate(sessionBead), cfgAgent.QualifiedName(), cfg)
	agentSlot := resolvePersistedPoolIdentitySlot(cfgAgent, storedTemplateMatches, sessionBeadAgentName(sessionBead))
	aliasSlot := resolvePersistedPoolIdentitySlot(cfgAgent, storedTemplateMatches, sessionBead.Metadata["alias"])
	sessionNameSlot := 0
	if storedTemplateMatches && strings.TrimSpace(sessionBead.Metadata["alias"]) == "" && !beadOwnsPoolSessionName(sessionBead) {
		sessionNameSlot = resolvePersistedPoolIdentitySlot(cfgAgent, true, sessionBead.Metadata["session_name"])
	}
	if sessionBead.Metadata["pool_slot"] != "" {
		if slot, err := strconv.Atoi(strings.TrimSpace(sessionBead.Metadata["pool_slot"])); err == nil && slot > 0 {
			if agentSlot > 0 && agentSlot != slot && usablePoolIdentitySlot(cfgAgent, agentSlot) {
				return agentSlot
			}
			if !storedTemplateMatches && agentSlot == 0 && aliasSlot == 0 {
				return 0
			}
			if !inBoundsPoolSlot(cfgAgent, slot) {
				if usablePoolIdentitySlot(cfgAgent, agentSlot) {
					return agentSlot
				}
				if usablePoolIdentitySlot(cfgAgent, aliasSlot) {
					return aliasSlot
				}
				if usablePoolIdentitySlot(cfgAgent, sessionNameSlot) {
					return sessionNameSlot
				}
				if poolSlotHasConfiguredBound(cfgAgent) {
					return 0
				}
			}
			return slot
		}
	}
	if poolSlotHasConfiguredBound(cfgAgent) {
		if !usablePoolIdentitySlot(cfgAgent, agentSlot) {
			agentSlot = 0
		}
		if !usablePoolIdentitySlot(cfgAgent, aliasSlot) {
			aliasSlot = 0
		}
		if !usablePoolIdentitySlot(cfgAgent, sessionNameSlot) {
			sessionNameSlot = 0
		}
	}
	if agentSlot > 0 {
		return agentSlot
	}
	if aliasSlot > 0 {
		return aliasSlot
	}
	if sessionNameSlot > 0 {
		return sessionNameSlot
	}
	return 0
}

// existingPoolSlotWithConfigInfo is the session.Info form of
// existingPoolSlotWithConfig: it resolves a pool bead's persisted slot from the
// typed projection (stored template via sessionBeadStoredTemplateInfo, agent_name
// via sessionBeadAgentNameInfo, alias, session_name, pool_slot) rather than the
// raw bead. Byte-identical to the raw form, oracle-pinned by
// TestExistingPoolSlotWithConfigInfoMatchesRaw.
func existingPoolSlotWithConfigInfo(cfg *config.City, cfgAgent *config.Agent, info session.Info) int {
	return existingPoolSlotWithTemplates(cfg, nil, cfgAgent, &info)
}

// existingPoolSlotWithTemplates is existingPoolSlotWithConfigInfo with the
// stored-template match answered through templates, a memo over cfg. Nil
// computes it, as legacy does: only the v2 allocator builds one (A3). It
// reads info through a pointer: the v2 fresh-slot occupancy asks it for
// every row of every pool, and an Info is kilobytes.
func existingPoolSlotWithTemplates(cfg *config.City, templates *slotTemplateMemo, cfgAgent *config.Agent, info *session.Info) int {
	if cfgAgent == nil {
		return 0
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0
	}
	storedTemplateMatches := cfg == nil || templates.storedTemplateMatchesPoolTemplate(storedTemplateRef(info), cfgAgent.QualifiedName(), cfg)
	agentSlot := resolvePersistedPoolIdentitySlot(cfgAgent, storedTemplateMatches, sessionBeadAgentNameInfo(*info))
	aliasSlot := resolvePersistedPoolIdentitySlot(cfgAgent, storedTemplateMatches, info.Alias)
	sessionNameSlot := 0
	if storedTemplateMatches && strings.TrimSpace(info.Alias) == "" && !infoOwnsPoolSessionName(*info) {
		sessionNameSlot = resolvePersistedPoolIdentitySlot(cfgAgent, true, info.SessionNameMetadata)
	}
	if info.PoolSlot != "" {
		if slot, err := strconv.Atoi(strings.TrimSpace(info.PoolSlot)); err == nil && slot > 0 {
			if agentSlot > 0 && agentSlot != slot && usablePoolIdentitySlot(cfgAgent, agentSlot) {
				return agentSlot
			}
			if !storedTemplateMatches && agentSlot == 0 && aliasSlot == 0 {
				return 0
			}
			if !inBoundsPoolSlot(cfgAgent, slot) {
				if usablePoolIdentitySlot(cfgAgent, agentSlot) {
					return agentSlot
				}
				if usablePoolIdentitySlot(cfgAgent, aliasSlot) {
					return aliasSlot
				}
				if usablePoolIdentitySlot(cfgAgent, sessionNameSlot) {
					return sessionNameSlot
				}
				if poolSlotHasConfiguredBound(cfgAgent) {
					return 0
				}
			}
			return slot
		}
	}
	if poolSlotHasConfiguredBound(cfgAgent) {
		if !usablePoolIdentitySlot(cfgAgent, agentSlot) {
			agentSlot = 0
		}
		if !usablePoolIdentitySlot(cfgAgent, aliasSlot) {
			aliasSlot = 0
		}
		if !usablePoolIdentitySlot(cfgAgent, sessionNameSlot) {
			sessionNameSlot = 0
		}
	}
	if agentSlot > 0 {
		return agentSlot
	}
	if aliasSlot > 0 {
		return aliasSlot
	}
	if sessionNameSlot > 0 {
		return sessionNameSlot
	}
	return 0
}

// poolSessionCreatePlan describes a fresh pool session bead that has been
// selected for creation by the planning phase. Materializing the plan via
// executePlannedPoolSessionBeadCreate performs the slow per-alias-locked
// dolt write and is safe to call concurrently across distinct
// qualifiedInstance values.
type poolSessionCreatePlan struct {
	qualifiedInstance string
	slot              int
	poolSlot          int
	metadata          map[string]string
	// worktreeSpec is set only under planOnly, for a request whose work dir
	// needs worktree.Verify: metadata then lacks gc.work_dir, and the create
	// effect verifies the spec and stamps it.
	worktreeSpec *worktree.Spec
}

func selectOrCreatePoolSessionBead(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	preferred *session.Info,
	used map[string]bool,
	usedSlots map[int]bool,
) (session.Info, int, error) {
	info, slot, plan, err := selectOrPlanPoolSessionBead(bp, cfgAgent, template, preferred, SessionRequest{}, time.Now(), used, usedSlots)
	if err != nil {
		return session.Info{}, 0, err
	}
	if plan == nil {
		return info, slot, nil
	}
	info, err = executePlannedPoolSessionBeadCreate(bp, cfgAgent, template, *plan)
	if err != nil {
		delete(usedSlots, plan.slot)
		return info, 0, err
	}
	return info, plan.poolSlot, nil
}

// selectOrPlanPoolSessionBead performs the in-memory selection phase of pool
// session provisioning. It returns one of:
//   - reuse: (bead, slot, nil, nil) where bead is an existing session bead to
//     reuse for this request.
//   - plan:  (zero bead, 0, *plan, nil) where plan describes a fresh bead to
//     be materialized by executePlannedPoolSessionBeadCreate.
//   - error: (zero bead, 0, nil, err) when selection fails (e.g., concrete
//     slot already claimed).
//
// Callers MUST serialize calls that share the same used / usedSlots maps; the
// function mutates both. The plan path defers the slow per-alias-locked dolt
// write to a subsequent (possibly parallel) step so realizePoolDesiredSessions
// can drive distinct aliases concurrently.
func selectOrPlanPoolSessionBead(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	preferred *session.Info,
	request SessionRequest,
	decisionTime time.Time,
	used map[string]bool,
	usedSlots map[int]bool,
) (session.Info, int, *poolSessionCreatePlan, error) {
	return selectOrPlanPoolSessionBeadAvoiding(bp, cfgAgent, template, preferred, request, decisionTime, used, usedSlots, nil)
}

// selectOrPlanPoolSessionBeadAvoiding is selectOrPlanPoolSessionBead that
// passes over the live seats in elsewhere, by session ID: seats running
// outside the directory the controller places the request's work in
// (poolSeatsElsewhere.forRequest). Re-pointing one would not restart it, and
// its claim leaves work bound to another managed worktree, so the work goes to
// a fresh session in its own directory. When none can start, work bound to a
// managed worktree waits (poolSeatRunsElsewhereError), and in a full pool a
// seat retires so that one can (poolSeatsElsewhere.freeSlot); work bound to
// none goes to the first seat passed over, whose claim may still take it.
// Legacy realization alone computes elsewhere: the v2 allocator binds no live
// row.
func selectOrPlanPoolSessionBeadAvoiding(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	preferred *session.Info,
	request SessionRequest,
	decisionTime time.Time,
	used map[string]bool,
	usedSlots map[int]bool,
	elsewhere map[string]poolSeatElsewhere,
) (session.Info, int, *poolSessionCreatePlan, error) {
	if cfgAgent == nil {
		cfgAgent = findAgentByTemplate(&config.City{Agents: bp.agents}, template)
	}
	if cfgAgent == nil {
		return session.Info{}, 0, nil, fmt.Errorf("pool template %q has no configured agent", template)
	}
	var passed *poolSeatPassedOver
	// Resume tier: reuse the session that has in-progress work assigned.
	if preferred != nil && preferred.ID != "" && !used[preferred.ID] && !isFailedCreateSessionInfo(*preferred) {
		at, runsElsewhere := elsewhere[preferred.ID]
		if !runsElsewhere {
			return selectPreferredPoolSessionInfo(bp, cfgAgent, *preferred, request, usedSlots)
		}
		passed = &poolSeatPassedOver{info: *preferred, at: at, preferred: true}
	}
	if canonical, ok := findReusableCanonicalNonExpandingPoolSessionInfoForRequest(bp, cfgAgent, template, request, decisionTime, used); ok {
		at, runsElsewhere := elsewhere[canonical.ID]
		if !runsElsewhere {
			slot := claimDesiredPoolSlotInfo(bp.city, cfgAgent, canonical, usedSlots)
			info, err := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, canonical)
			return info, slot, nil, err
		}
		if passed == nil {
			passed = &poolSeatPassedOver{info: canonical, at: at}
		}
	}
	// Reuse an existing active/creating session bead. Skip drained and
	// closed. Asleep is skipped too, with two carve-outs, each only when the
	// row holds no assigned work: a lifecycle=one_shot session whose sleep
	// reason is freeable, and a restart handoff still waiting for its fresh
	// start, are reused through the wake path — see reusablePoolSessionInfo.
	// Nothing in the reconciler closes orphaned asleep beads; an earlier
	// version of this comment claimed it did.
	for _, candidate := range reusablePoolSessionInfosForRequest(bp, cfgAgent, template, request, decisionTime, used) {
		if desiredName := strings.TrimSpace(candidate.SessionNameMetadata); desiredName != "" {
			if at, runsElsewhere := elsewhere[candidate.ID]; runsElsewhere {
				if passed == nil {
					passed = &poolSeatPassedOver{info: candidate, at: at}
				}
				continue
			}
			slot := claimDesiredPoolSlotInfo(bp.city, cfgAgent, candidate, usedSlots)
			if slot == 0 && !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
				continue
			}
			info, err := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, candidate)
			return info, slot, nil, err
		}
	}
	plan, err := planFreshPoolSessionBead(bp, cfgAgent, template, request, usedSlots)
	if err == nil || passed == nil {
		return session.Info{}, 0, plan, err
	}
	if passed.at.Managed {
		return session.Info{}, 0, nil, &poolSeatRunsElsewhereError{seat: passed.info, at: passed.at, workID: request.WorkBeadID, cause: err}
	}
	if passed.preferred {
		return selectPreferredPoolSessionInfo(bp, cfgAgent, passed.info, request, usedSlots)
	}
	slot := claimDesiredPoolSlotInfo(bp.city, cfgAgent, passed.info, usedSlots)
	if slot == 0 && !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return session.Info{}, 0, nil, err
	}
	info, normErr := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, passed.info)
	return info, slot, nil, normErr
}

// poolSeatPassedOver is a live seat selectOrPlanPoolSessionBeadAvoiding passed
// over because it runs elsewhere; preferred reports that it was the session
// the request names.
type poolSeatPassedOver struct {
	info      session.Info
	at        poolSeatElsewhere
	preferred bool
}

// selectPreferredPoolSessionInfo selects the session a request names
// (SessionBeadID) in its concrete slot, which a resume of work assigned to it
// keeps even above capacity.
func selectPreferredPoolSessionInfo(bp *agentBuildParams, cfgAgent *config.Agent, preferred session.Info, request SessionRequest, usedSlots map[int]bool) (session.Info, int, *poolSessionCreatePlan, error) {
	preserveAboveCapacity := poolRequestResumesAssignedWorkInfo(
		request,
		bp.assignedWorkBeads,
		preferred,
	)
	slot := claimPreferredPoolSlotWithConfigInfo(
		bp.city,
		cfgAgent,
		preferred,
		preserveAboveCapacity,
		usedSlots,
	)
	if slot == 0 && !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return session.Info{}, 0, nil, fmt.Errorf("pool session %s concrete slot already claimed", preferred.ID)
	}
	if isManualSessionInfoForAgent(preferred, cfgAgent) {
		return preferred, slot, nil, nil
	}
	info, err := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, preferred)
	return info, slot, nil, err
}

// planFreshPoolSessionBead reserves a fresh slot for request and returns the
// create plan, or the reason no fresh session can start this tick.
func planFreshPoolSessionBead(bp *agentBuildParams, cfgAgent *config.Agent, template string, request SessionRequest, usedSlots map[int]bool) (*poolSessionCreatePlan, error) {
	if !bp.hasCompleteSessionSnapshotForCreate(cfgAgent) {
		return nil, errPoolSessionCreatePartial
	}
	slot, err := claimFreshPoolSlotInfo(bp, cfgAgent, usedSlots)
	if err != nil {
		return nil, err
	}
	_, qualifiedInstance, poolSlot := poolDesiredRequestIdentity(cfgAgent, slot)
	metadata, err := poolTriggerMetadata(bp, cfgAgent, qualifiedInstance, request)
	if err != nil {
		delete(usedSlots, slot)
		return nil, err
	}

	if bp.poolScaleCheckPartialTemplates[template] {
		delete(usedSlots, slot)
		return nil, errPoolSessionCreatePartial
	}

	// Provider-health gate: refuse new creates when the registry reports this
	// agent's provider as red. Reuse paths above are unaffected (they return
	// before reaching this point). loadProviderHealthSnapshot always returns a
	// non-nil snapshot; check() fails-open when the registry is absent or stale.
	// Symmetric with the respawn gate in session_reconciler.go:2424.
	provName := strings.TrimSpace(cfgAgent.Provider)
	if provName == "" {
		provName = strings.TrimSpace(cfgAgent.InheritedProvider)
	}
	if provName == "" && bp.workspace != nil {
		provName = strings.TrimSpace(bp.workspace.Provider)
	}
	if healthy, present := bp.providerHealthSnapshot.check(provName); present && !healthy {
		delete(usedSlots, slot)
		return nil, errPoolSessionCreateProviderRed
	}

	if !bp.tryClaimPoolSessionCreate(template) {
		delete(usedSlots, slot)
		return nil, errPoolSessionCreateBudgetExhausted
	}

	plan := &poolSessionCreatePlan{
		qualifiedInstance: qualifiedInstance,
		slot:              slot,
		poolSlot:          poolSlot,
		metadata:          metadata,
	}
	if bp.planOnly && request.WorktreeSpec != nil && metadata != nil {
		spec := *request.WorktreeSpec
		plan.worktreeSpec = &spec
	}
	return plan, nil
}

// freshPoolSlotUpperBound returns the highest concrete numbered slot a fresh
// create may claim. A zero upper bound with canonical=true denotes the enabled
// canonical singleton identity (slot 0). The configured agent-local maximum is
// the only numeric capacity bound here; rig/workspace inherited caps govern
// scheduling elsewhere and must not silently reshape concrete pool identities.
func freshPoolSlotUpperBound(cfgAgent *config.Agent) (upper int, unlimited, canonical bool, err error) {
	if cfgAgent == nil {
		return 0, false, false, fmt.Errorf("%w: pool agent unavailable", errPoolSessionNameUnavailable)
	}
	maxSessions := cfgAgent.EffectiveMaxActiveSessions()
	if maxSessions != nil && *maxSessions == 0 {
		return 0, false, false, fmt.Errorf("%w: pool template %q disables fresh sessions", errPoolSessionNameUnavailable, cfgAgent.QualifiedName())
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		return 0, false, true, nil
	}
	unlimited = maxSessions == nil || *maxSessions < 0
	if !unlimited {
		upper = *maxSessions
	}
	if namepoolBound := len(cfgAgent.NamepoolNames); namepoolBound > 0 {
		if unlimited || namepoolBound < upper {
			upper = namepoolBound
		}
		unlimited = false
	}
	if !unlimited && upper <= 0 {
		return 0, false, false, fmt.Errorf("%w: pool template %q has no fresh slot capacity", errPoolSessionNameUnavailable, cfgAgent.QualifiedName())
	}
	return upper, unlimited, false, nil
}

// freshPoolOccupancyInfos unions the frozen cross-store census with the
// mutable primary snapshot. The latter gains rows created earlier in this
// build, while the former retains foreign-store holders the primary snapshot
// cannot see. First occurrence wins by session ID, matching the census fold.
func freshPoolOccupancyInfos(bp *agentBuildParams) []session.Info {
	if bp == nil {
		return nil
	}
	if bp.realizeMemo != nil {
		return bp.realizeMemo.freshOccupancy()
	}
	primary := bp.sessionBeads.OpenInfos()
	infos := make([]session.Info, 0, len(bp.sessionOccupancyInfos)+len(primary))
	seen := make(map[string]bool, len(bp.sessionOccupancyInfos)+len(primary))
	appendInfo := func(info session.Info) {
		id := strings.TrimSpace(info.ID)
		if id != "" && seen[id] {
			return
		}
		if id != "" {
			seen[id] = true
		}
		infos = append(infos, info)
	}
	for _, info := range bp.sessionOccupancyInfos {
		appendInfo(info)
	}
	for _, info := range primary {
		appendInfo(info)
	}
	return infos
}

// freshPoolAvailabilityInfos re-reads every configured session-census leg
// while the caller holds all derived identifier locks, then conservatively
// unions that current view with the original complete census the create was
// planned against and the mutable primary snapshot. A holder that disappeared
// after planning therefore cannot open a name during the same build, while a
// holder created in any foreign leg after planning is visible before mutation.
//
// Exact duplicate projections are folded, but two projections of the same
// stable bead ID with different alias/name/identity fields are deliberately
// retained: either spelling may still be observed by a concurrent runtime and
// must continue to reserve its namespace for this build.
func freshPoolAvailabilityInfos(v poolCreateView, cfgAgent *config.Agent) ([]session.Info, error) {
	// This read runs only inside the complete identifier lock set, and Live
	// bypasses CachingStore snapshots (collectAllOpenSessionAvailabilityInfos).
	fresh, failures, err := collectOpenSessionInfos(v.cityPath, v.city, v.store, v.rigStores, v.suspendedRigPaths, false, true, nil)
	if err == nil {
		err = storelessRigCensusGapRefusal(v.cityPath, v.city, failures, cfgAgent)
	}
	if err != nil {
		return nil, fmt.Errorf("refreshing complete pool session availability: %w", err)
	}
	primary := v.primary.OpenInfos()
	infos := make([]session.Info, 0, len(fresh)+len(v.planning)+len(primary))
	seen := make(map[string]bool, cap(infos))
	appendInfo := func(info session.Info) {
		key := strings.Join([]string{
			strings.TrimSpace(info.ID),
			strings.TrimSpace(info.SessionNameMetadata),
			strings.TrimSpace(info.Alias),
			strings.TrimSpace(info.AgentName),
		}, "\x00")
		if seen[key] {
			return
		}
		seen[key] = true
		infos = append(infos, info)
	}
	for _, info := range fresh {
		appendInfo(info)
	}
	for _, info := range v.planning {
		appendInfo(info)
	}
	for _, info := range primary {
		appendInfo(info)
	}
	return infos, nil
}

// poolAliasCollisionFromInfos mirrors the live-session half of
// session.EnsureAliasAvailableWithConfig over an already complete typed census.
// Config reservations and primary-store query errors remain the exported
// helper's responsibility; this adds the foreign session legs it cannot see.
func poolAliasCollisionFromInfos(infos []session.Info, alias string) error {
	alias = strings.TrimSpace(alias)
	if alias == "" {
		return nil
	}
	for _, info := range infos {
		if info.Closed || isFailedCreateSessionInfo(info) {
			continue
		}
		switch {
		case strings.TrimSpace(info.SessionNameMetadata) == alias:
			return fmt.Errorf("%w: %q conflicts with session name on %s", session.ErrSessionAliasExists, alias, info.ID)
		case strings.TrimSpace(info.Alias) == alias:
			return fmt.Errorf("%w: %q already belongs to %s", session.ErrSessionAliasExists, alias, info.ID)
		case strings.TrimSpace(info.AgentName) == alias:
			return fmt.Errorf("%w: %q conflicts with concrete session identity on %s", session.ErrSessionAliasExists, alias, info.ID)
		}
	}
	return nil
}

// errPoolSessionNoFreeSlot reports that every concrete slot a pool can hold
// is taken, so a fresh session waits for one to free. claimFreshPoolSlotInfo
// returns it wrapped with errPoolSessionNameUnavailable.
var errPoolSessionNoFreeSlot = errors.New("no free concrete slot")

// claimFreshPoolSlotInfo selects the lowest free in-cap concrete slot for a
// fresh pool row. Snapshot holders contribute to a local occupied union only:
// adding them to the shared request-order usedSlots map would let an anonymous
// request processed first block a later concrete resume of that same holder.
// Only the newly selected slot is published to usedSlots.
func claimFreshPoolSlotInfo(bp *agentBuildParams, cfgAgent *config.Agent, usedSlots map[int]bool) (int, error) {
	upper, unlimited, canonical, err := freshPoolSlotUpperBound(cfgAgent)
	if err != nil {
		return 0, err
	}
	occupancyInfos := freshPoolOccupancyInfos(bp)
	if canonical {
		if usedSlots[0] {
			return 0, fmt.Errorf("%w: canonical pool template %q is already selected", errPoolSessionNameUnavailable, cfgAgent.QualifiedName())
		}
		for _, info := range occupancyInfos {
			if isFailedCreateSessionInfo(info) {
				continue
			}
			if infoIdentifiesAsCanonical(info, cfgAgent.QualifiedName()) {
				return 0, fmt.Errorf("%w: canonical pool template %q is held by session %s", errPoolSessionNameUnavailable, cfgAgent.QualifiedName(), info.ID)
			}
		}
		usedSlots[0] = true
		return 0, nil
	}
	if bp != nil {
		// The v2 realization memo counts its occupancy's slots once (A3).
		if held := bp.realizeMemo.freshSlots(cfgAgent); held != nil {
			if slot, ok := bp.realizeMemo.claimFreshSlot(held, usedSlots, upper, unlimited); ok {
				return slot, nil
			}
			return 0, fmt.Errorf("%w: pool template %q has %w", errPoolSessionNameUnavailable, cfgAgent.QualifiedName(), errPoolSessionNoFreeSlot)
		}
	}
	occupied := make(map[int]bool, len(usedSlots))
	for slot, used := range usedSlots {
		if used {
			occupied[slot] = true
		}
	}
	if bp != nil {
		for _, info := range occupancyInfos {
			// An open failed-create row keeps its exact runtime-name lease, but it
			// does not consume allocator capacity. The later name check therefore
			// retries this stable slot and fails it closed until rollback closes the
			// row, instead of leaking a replacement into the next slot.
			if isFailedCreateSessionInfo(info) {
				continue
			}
			slot := existingPoolSlotWithConfigInfo(bp.city, cfgAgent, info)
			if slot <= 0 || (!unlimited && slot > upper) {
				continue
			}
			occupied[slot] = true
		}
	}
	for slot := 1; unlimited || slot <= upper; slot++ {
		if occupied[slot] {
			continue
		}
		usedSlots[slot] = true
		return slot, nil
	}
	return 0, fmt.Errorf("%w: pool template %q has %w", errPoolSessionNameUnavailable, cfgAgent.QualifiedName(), errPoolSessionNoFreeSlot)
}

func poolTriggerMetadata(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, request SessionRequest) (map[string]string, error) {
	workID := strings.TrimSpace(request.WorkBeadID)
	if workID == "" {
		return nil, nil
	}
	metadata := map[string]string{
		beadmeta.TriggerBeadIDMetadataKey: workID,
	}
	if storeRef := strings.TrimSpace(request.WorkStoreRef); storeRef != "" {
		metadata[beadmeta.TriggerBeadStoreRefMetadataKey] = storeRef
	}
	if parentSID := strings.TrimSpace(request.BrainParentSID); parentSID != "" {
		metadata[beadmeta.BrainParentSIDMetadataKey] = parentSID
	}
	if pack := strings.TrimSpace(request.WorkPack); pack != "" {
		metadata[beadmeta.PackMetadataKey] = pack
	}
	if workspace := packWorkspaceSlug(request); workspace != "" {
		metadata[beadmeta.PackWorkspaceMetadataKey] = workspace
	}
	workDir, err := verifiedPoolTriggerWorkDir(bp, cfgAgent, qualifiedName, request)
	if err != nil {
		return nil, err
	}
	if workDir != "" {
		metadata[beadmeta.WorkDirMetadataKey] = workDir
		metadata[beadmeta.LegacyWorkDirMetadataKey] = workDir
	}
	return metadata, nil
}

// executePlannedPoolSessionBeadCreate materializes a pool session bead from a
// plan produced by selectOrPlanPoolSessionBead. The underlying call is
// createPoolSessionBeadWithGuardedAlias, whose per-identity session locks make
// concurrent invocations safe across both distinct qualifiedInstance values
// and shared resolved tmux_alias values.
func executePlannedPoolSessionBeadCreate(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	plan poolSessionCreatePlan,
) (info session.Info, err error) {
	writing := false
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pool %s create panic: %v", template, r)
			if writing {
				err = poolCreateWriteError{err: err}
			}
		}
		if err != nil && poolSessionCreateFailedWithoutWrite(err) {
			bp.releasePoolSessionCreate()
		}
	}()
	if bp == nil || bp.planOnly {
		return session.Info{}, errPlanOnlyEffect
	}
	view := poolCreateViewOf(bp)
	view.beforeWrite = func(string) error { writing = true; return nil }
	return createPoolSessionBeadWithGuardedAliasUsingLock(view, cfgAgent, template, plan.qualifiedInstance, plan.slot, plan.metadata, session.WithCitySessionIdentifierLocks)
}

// poolSessionCreateFailedWithoutWrite follows the existing create-effect
// classification: write errors are ambiguous unless the store proves refusal,
// and an error after a durable row always consumes its create token.
func poolSessionCreateFailedWithoutWrite(err error) bool {
	var written poolCreateWriteError
	return !errors.As(err, &written) || (!written.landed && createWriteRefused(err))
}

func beadIdentifiesAsCanonical(bead beads.Bead, canonical string) bool {
	canonical = strings.TrimSpace(canonical)
	if canonical == "" {
		return false
	}
	return strings.TrimSpace(bead.Metadata["agent_name"]) == canonical ||
		strings.TrimSpace(bead.Metadata["alias"]) == canonical ||
		strings.TrimSpace(bead.Title) == canonical ||
		containsString(bead.Labels, "agent:"+canonical)
}

// infoIdentifiesAsCanonical is the session.Info mirror of beadIdentifiesAsCanonical.
func infoIdentifiesAsCanonical(i session.Info, canonical string) bool {
	return infoRefIdentifiesAsCanonical(&i, canonical)
}

// infoRefIdentifiesAsCanonical is infoIdentifiesAsCanonical through a
// pointer, for the v2 fresh-slot occupancy's every-row scan (A3).
func infoRefIdentifiesAsCanonical(i *session.Info, canonical string) bool {
	canonical = strings.TrimSpace(canonical)
	if canonical == "" {
		return false
	}
	return strings.TrimSpace(i.AgentName) == canonical ||
		strings.TrimSpace(i.Alias) == canonical ||
		strings.TrimSpace(i.Title) == canonical ||
		containsString(i.Labels, "agent:"+canonical)
}

type poolSessionIdentifierLockFunc func(string, []string, func() error) error

func poolSessionCreateLockIdentifiers(
	identifiers poolSessionIdentifiers,
	qualifiedAlias string,
	resolvedTmuxAlias string,
) []string {
	seen := make(map[string]bool, len(identifiers.availabilityNames)+2)
	lockIDs := make([]string, 0, len(identifiers.availabilityNames)+2)
	add := func(identifier string) {
		identifier = strings.TrimSpace(identifier)
		if identifier == "" || seen[identifier] {
			return
		}
		seen[identifier] = true
		lockIDs = append(lockIDs, identifier)
	}
	for _, identifier := range identifiers.availabilityNames {
		add(identifier)
	}
	// The qualified pool alias and configured base tmux alias are reservation
	// participants even when the proven-alias-collision path ultimately defers
	// alias persistence. Keeping both in the same city-scoped lock set joins
	// this create with every other creator that addresses either spelling.
	add(qualifiedAlias)
	add(resolvedTmuxAlias)
	sort.Strings(lockIDs)
	return lockIDs
}

func createPoolSessionBeadWithGuardedAlias(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	qualifiedInstance string,
	slot int,
) (session.Info, error) {
	if bp != nil && bp.planOnly {
		return session.Info{}, errPlanOnlyEffect
	}
	if bp == nil {
		return session.Info{}, fmt.Errorf("creating pool session for %q: build params unavailable", template)
	}
	return createPoolSessionBeadWithGuardedAliasUsingLock(
		poolCreateViewOf(bp),
		cfgAgent,
		template,
		qualifiedInstance,
		slot,
		nil,
		session.WithCitySessionIdentifierLocks,
	)
}

// poolCreateView is what a guarded pool create reads: the effect-local view
// that replaces agentBuildParams, so the v2 allocator's create effect
// (allocator_create.go) runs the same fenced create from its plan and host.
// Legacy builds it from its build params (poolCreateViewOf).
type poolCreateView struct {
	cityPath string
	city     *config.City
	// store receives the new row. With rigStores and suspendedRigPaths it
	// names the census legs the locked re-census reads live.
	store             beads.Store
	rigStores         map[string]beads.Store
	suspendedRigPaths map[string]bool
	// planning is the complete census the create was planned against.
	// primary is the mutable snapshot that receives the new row, so later
	// creates of the same build see it; nil writes nothing back.
	planning []session.Info
	primary  *sessionBeadSnapshot
	// validateTransport and tmuxAlias resolve the agent's session transport
	// and tmux alias.
	validateTransport func(cfgAgent *config.Agent, qualifiedName string) error
	tmuxAlias         func(cfgAgent *config.Agent) (string, error)
	// runtimeOccupied is legacy's canonical-singleton provider probe. The
	// allocator leaves it nil: it decided singleton occupancy at plan time
	// from the observation cache (C7.3, POOL-052).
	runtimeOccupied func(sessionName string) bool
	startedAt       func() time.Time
	// instanceToken is the token the new row carries; empty mints one. The
	// allocator mints it at plan time as its ledger marker.
	instanceToken string
	// beforeWrite, when set, runs just before the row write with the row ID
	// the store pre-mints (empty when it mints none); an error refuses the
	// write. The allocator's effect uses it to tell a panic before the write
	// from one after it, and to check its context last.
	beforeWrite func(rowID string) error
	// segments, when set, times the create's segments for the realize_pools
	// trace record.
	segments *poolCreateSegments
}

// poolCreateViewOf is legacy's view: its build params, unchanged.
func poolCreateViewOf(bp *agentBuildParams) poolCreateView {
	v := poolCreateView{
		cityPath:          bp.cityPath,
		city:              bp.city,
		store:             bp.beadStore,
		rigStores:         bp.sessionCensusRigStores,
		suspendedRigPaths: bp.sessionCensusSuspendedRigPaths,
		planning:          bp.sessionOccupancyInfos,
		primary:           bp.sessionBeads,
		validateTransport: func(cfgAgent *config.Agent, qualifiedName string) error {
			return validateAgentSessionTransportForBuild(bp, cfgAgent, qualifiedName)
		},
		tmuxAlias: bp.resolveTmuxAliasForAgent,
		startedAt: func() time.Time { return poolSessionCreateStartedAt(bp) },
	}
	if bp.sp != nil {
		v.runtimeOccupied = bp.sp.IsRunning
	}
	if bp.realizeProbe != nil {
		v.segments = &bp.realizeProbe.segments
	}
	return v
}

// poolCreateLockPlan derives what a guarded pool create of qualifiedInstance
// in slot locks: its create identity, its runtime identifiers and the sorted
// city lock set. It reads only config and the plan, so a realization can tell
// which creates contend before running any. resolvedTmuxAlias must already be
// validated.
func poolCreateLockPlan(
	city *config.City,
	cfgAgent *config.Agent,
	template string,
	qualifiedInstance string,
	slot int,
	metadata map[string]string,
	resolvedTmuxAlias string,
) (poolSessionCreateIdentity, poolSessionIdentifiers, []string, error) {
	// A transient slot is a rebinding chair, not an occupant identity: its
	// runtime session_name must step aside from the bare slot (TransientSlot,
	// consumed in derivePoolSessionName).
	qualifiedInstance = strings.TrimSpace(qualifiedInstance)
	identityAgentName := qualifiedInstance
	if identityAgentName == "" {
		identityAgentName = template
	}
	identity := poolSessionCreateIdentity{
		AgentName:     identityAgentName,
		Slot:          slot,
		Metadata:      metadata,
		TransientSlot: usesTransientPoolSlotIdentity(cfgAgent),
	}
	identifiers, err := derivePoolSessionIdentifiers(city, template, identity, resolvedTmuxAlias)
	if err != nil {
		return poolSessionCreateIdentity{}, poolSessionIdentifiers{}, nil, err
	}
	return identity, identifiers, poolSessionCreateLockIdentifiers(identifiers, qualifiedInstance, resolvedTmuxAlias), nil
}

func createPoolSessionBeadWithGuardedAliasUsingLock(
	v poolCreateView,
	cfgAgent *config.Agent,
	template string,
	qualifiedInstance string,
	slot int,
	metadata map[string]string,
	withLocks poolSessionIdentifierLockFunc,
) (session.Info, error) {
	if withLocks == nil {
		return session.Info{}, fmt.Errorf("creating pool session for %q: identifier locker unavailable", template)
	}
	seg := v.segments
	segStart := seg.mark()
	lockStart := time.Time{}
	defer func() {
		if lockStart.IsZero() {
			// Refused before the locks: the whole create was pre-lock work.
			seg.since(poolCreateSegmentPreLock, segStart)
		}
	}()
	if err := v.validateTransport(cfgAgent, qualifiedInstance); err != nil {
		return session.Info{}, err
	}
	resolvedTmuxAlias, err := v.tmuxAlias(cfgAgent)
	if err != nil {
		return session.Info{}, err
	}
	resolvedTmuxAlias, err = validateResolvedPoolTmuxAlias(template, resolvedTmuxAlias)
	if err != nil {
		return session.Info{}, err
	}
	// A transient slot is a rebinding chair, not an occupant identity. It drives
	// two decisions: its runtime session_name must step aside from the bare
	// slot (poolCreateLockPlan), and it is never persisted as an alias
	// (persistAlias below).
	identity, identifiers, lockIDs, err := poolCreateLockPlan(v.city, cfgAgent, template, qualifiedInstance, slot, metadata, resolvedTmuxAlias)
	if err != nil {
		return session.Info{}, err
	}
	qualifiedInstance = strings.TrimSpace(qualifiedInstance)
	identity.InstanceToken = v.instanceToken
	identity.BeforeWrite = v.beforeWrite
	// A transient slot is never reserved as an alias: it is not an identity, so
	// there is nothing to guard against collision and nothing to persist. The
	// resolvedTmuxAlias lock lane below is unaffected — that one guards a
	// runtime handle, not ownership.
	//
	// alias and persistAlias are deliberately different things. alias is the
	// mutual-exclusion key: two controller goroutines racing the same slot must
	// not both create a bead for it, and that is true whether or not the slot is
	// an identity. persistAlias is what lands in the bead. For a transient slot
	// the exclusion still applies and the persistence does not.
	alias := qualifiedInstance
	persistAlias := alias
	if identity.TransientSlot {
		persistAlias = ""
	}
	// A retired bead can leave its runtime occupying the canonical singleton
	// name. Do not mint a fresh bead on every demand tick while it remains.
	// Existing-bead reuse happens before this create path; this is not adoption
	// or permission to stop an unknown owner. Start still fences later races.
	//
	// The probe is deliberately outside the withLocks section below, which is
	// why Start and not this probe is the authoritative fence. A provider
	// liveness call blocks on I/O — the ACP provider dials the session control
	// socket and pings it, each with its own sub-second timeout, per candidate
	// path — while withLocks takes a cross-process city lock file per
	// identifier spelling. Probing under those locks would stall every other
	// creator of the same identifiers behind it. Do not close the
	// probe-to-create window by widening the lock over this call.
	if cfgAgent != nil && cfgAgent.UsesCanonicalSingletonPoolIdentity() && v.runtimeOccupied != nil && v.runtimeOccupied(identifiers.sessionName) {
		return session.Info{}, fmt.Errorf("%w: runtime %q still occupies singleton template %q", errPoolSessionNameUnavailable, identifiers.sessionName, template)
	}
	if v.store == nil {
		return createPoolSessionBeadWithIdentifiers(v.store, template, v.city, v.primary, v.primary, v.startedAt(), identity, identifiers)
	}

	var info session.Info
	lockStart = seg.since(poolCreateSegmentPreLock, segStart)
	lockErr := withLocks(v.cityPath, lockIDs, func() error {
		lockedStart := seg.since(poolCreateSegmentLockWait, lockStart)
		createIdentity := identity
		createIdentity.Segments = seg
		// The exact identifier locks fence compliant creators across every store,
		// but the pre-lock planning census is not current enough to prove absence.
		// Re-read the full session topology under the lock. Any partial leg makes
		// both alias and runtime-name answers unprovable, so fail before mutation.
		availabilityInfos, availabilityErr := freshPoolAvailabilityInfos(v, cfgAgent)
		lockedStart = seg.since(poolCreateSegmentCensus, lockedStart)
		if availabilityErr != nil {
			return fmt.Errorf("checking locked pool availability for template %q: %w", template, availabilityErr)
		}
		if alias != "" {
			// A proven collision retains the long-standing alias-deferral contract:
			// the pool bead is created without a public alias and sync records
			// pool_alias_conflict. An unanswerable reservation query is different:
			// it is not proof of a collision and must fail the entire create closed.
			aliasErr := session.EnsureAliasAvailableWithConfig(beads.SessionStore{Store: v.store}, v.city, alias, "")
			if aliasErr == nil {
				aliasErr = poolAliasCollisionFromInfos(availabilityInfos, alias)
			}
			seg.since(poolCreateSegmentAlias, lockedStart)
			switch {
			case aliasErr == nil:
				createIdentity.Alias = persistAlias
			case errors.Is(aliasErr, session.ErrSessionAliasExists):
				// Proven collision: intentionally defer alias persistence.
			default:
				return fmt.Errorf("checking pool alias %q for template %q: %w", alias, template, aliasErr)
			}
		}
		var createErr error
		// Only the primary snapshot receives the successful-create writeback.
		availabilitySnapshot := newSessionBeadSnapshotFromInfos(availabilityInfos)
		info, createErr = createPoolSessionBeadWithIdentifiers(
			v.store,
			template,
			v.city,
			availabilitySnapshot,
			v.primary,
			v.startedAt(),
			createIdentity,
			identifiers,
		)
		return createErr
	})
	return info, lockErr
}

func isFailedCreateSessionBead(bead beads.Bead) bool {
	return strings.TrimSpace(bead.Metadata["state"]) == string(session.StateFailedCreate)
}

// isFailedCreateSessionInfo is the session.Info mirror of
// isFailedCreateSessionBead. It reads the RAW metadata state (Info.MetadataState),
// not the normalized/closed-blanked Info.State.
func isFailedCreateSessionInfo(i session.Info) bool {
	return strings.TrimSpace(i.MetadataState) == string(session.StateFailedCreate)
}

// sessionBeadHasAssignedWorkInfo reports whether any open/in-progress work bead is
// assigned to the session: the SESSION side reads typed Info fields through
// sessionAssignmentIdentifiersForConfigInfo (ID, SessionNameMetadata,
// ConfiguredNamedIdentity, the stable alias, and the configured named-session
// fallback) while the WORK bead slice stays raw (ClassWork — Bead is the domain
// object). It is the production reuse predicate the pool selection path calls, so
// it must recognize the same identities as the drain guards and the awake set: a
// namepool member claims under its alias, and missing that claim lets pool
// selection reuse a seat that is still working. Its behavior is pinned by
// TestSessionBeadHasAssignedWorkInfo (WI-7 W-delete retired the raw
// sessionBeadHasAssignedWork equivalence reference along with the rest of the raw
// pool cluster and re-pointed the pin to a golden).
func sessionBeadHasAssignedWorkInfo(workBeads []beads.Bead, info session.Info, cfg *config.City) bool {
	identifiers := sessionAssignmentIdentifiersForConfigInfo(info, cfg)
	for _, wb := range workBeads {
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" || (wb.Status != "open" && wb.Status != "in_progress") {
			continue
		}
		for _, identifier := range identifiers {
			if assignee == identifier {
				return true
			}
		}
	}
	return false
}

// sessionBeadHasAssignedWorkByAnyIdentityInfo is the broader sibling of
// sessionBeadHasAssignedWorkInfo: it matches an open/in-progress work bead's
// Assignee against every current identity of the session (ID,
// SessionNameMetadata, ConfiguredNamedIdentity, Alias, AliasHistory — see
// session.AssigneeIdentities), not just the current-identity set
// sessionBeadHasAssignedWorkInfo matches. The narrower check honors a stable
// alias but deliberately ignores a rebinding pool-slot alias and every prior
// alias in alias_history, so it can miss work a one_shot exit left assigned
// under one of those forms.
//
// It exists as a separate function (not a change to the pinned
// sessionBeadHasAssignedWorkInfo) so its wider match is opt-in for callers
// that need it — currently only the one_shot asleep-freeable wake-reuse
// guard in reusablePoolSessionInfo, where under-detecting assigned work lets
// the ordinary wake path "reuse" an identity that still holds an unfinished
// step, orphaning it a tick later with the step pinned in_progress forever.
func sessionBeadHasAssignedWorkByAnyIdentityInfo(workBeads []beads.Bead, info session.Info) bool {
	identities := make(map[string]bool, 5)
	for _, id := range sessionBeadAssigneeIdentitiesInfo(info) {
		if id = strings.TrimSpace(id); id != "" {
			identities[id] = true
		}
	}
	for _, wb := range workBeads {
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" || (wb.Status != "open" && wb.Status != "in_progress") {
			continue
		}
		if identities[assignee] {
			return true
		}
	}
	return false
}

// poolRequestResumesAssignedWorkInfo proves that a concrete resume request is
// still backed by its exact actionable work bead and that the bead is assigned
// through any current or historical identity of the preferred session.
func poolRequestResumesAssignedWorkInfo(request SessionRequest, workBeads []beads.Bead, info session.Info) bool {
	workBeadID := strings.TrimSpace(request.WorkBeadID)
	if request.Tier != "resume" || request.SessionBeadID != info.ID || workBeadID == "" {
		return false
	}
	for _, wb := range workBeads {
		if wb.ID != workBeadID || (wb.Status != "open" && wb.Status != "in_progress") {
			continue
		}
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" {
			return false
		}
		for _, identity := range sessionBeadAssigneeIdentitiesInfo(info) {
			if assignee == identity {
				return true
			}
		}
		return false
	}
	return false
}

// sessionAssigneeMatch is an entry in the assignee-identity index: the session
// a work bead's Assignee resolves to, or ambiguous=true when more than one open
// session claims the same identity (a transient duplicate-alias state). An
// ambiguous identity is skipped, never guessed — the stamp is best-effort and
// must not attach the wrong session, mirroring the canonical resolver's
// fail-on-conflict posture (internal/session.ResolveSession) in a non-fatal
// form.
type sessionAssigneeMatch struct {
	info      session.Info
	ambiguous bool
}

// buildSessionAssigneeIndex maps every assignment identity an open session can
// be claimed under to that session, computed once per reconcile. OpenInfos()
// copies the session slice, so resolving per work bead would otherwise cost
// O(workBeads × openSessions). Identities come from sessionBeadAssigneeIdentitiesInfo
// — bead ID, session_name, configured named identity, current alias, AND prior
// aliases (alias_history) — so a bead assigned under a since-rotated pool alias
// still resolves. An identity claimed by two different sessions is marked
// ambiguous. The SESSION side is typed session.Info (WI-5 W3): OpenInfos()[i] is
// byte-identical to the Info projection of Open()[i].
func buildSessionAssigneeIndex(sessionBeads *sessionBeadSnapshot) map[string]sessionAssigneeMatch {
	index := make(map[string]sessionAssigneeMatch)
	if sessionBeads == nil {
		return index
	}
	for _, sb := range sessionBeads.OpenInfos() {
		for _, identity := range sessionBeadAssigneeIdentitiesInfo(sb) {
			if existing, ok := index[identity]; ok {
				if !existing.ambiguous && existing.info.ID != sb.ID {
					index[identity] = sessionAssigneeMatch{ambiguous: true}
				}
				continue
			}
			index[identity] = sessionAssigneeMatch{info: sb}
		}
	}
	return index
}

// sessionBeadIdentifier returns the most resolvable name for a session: its
// session_name when set (pool workers), else its alias or configured named
// identity (named sessions carry an empty session_name and identify by alias —
// e.g. "mayor"). All three appear in the supervisor session-list index that
// consumers match against, so this is the value to stamp as gc.session_name.
func sessionBeadIdentifier(sb beads.Bead) string {
	for _, key := range []string{"session_name", "alias", "configured_named_identity"} {
		if v := strings.TrimSpace(sb.Metadata[key]); v != "" {
			return v
		}
	}
	return ""
}

// sessionBeadIdentifierInfo is the session.Info form of sessionBeadIdentifier:
// it reads the RAW session_name (Info.SessionNameMetadata, no sessionNameFor
// fallback), then alias, then configured named identity — byte-identical to the
// raw form (oracle-pinned).
func sessionBeadIdentifierInfo(info session.Info) string {
	for _, v := range []string{info.SessionNameMetadata, info.Alias, info.ConfiguredNamedIdentity} {
		if v := strings.TrimSpace(v); v != "" {
			return v
		}
	}
	return ""
}

// stampRunSessionIdentity durably records, on each in-progress assigned work
// bead, the session_name and work_dir of the session executing it.
//
// The session↔bead link (Assignee) is transient: it is cleared when the bead
// closes, so a consumer that reads a completed run (e.g. the dashboard's
// session-drill-in and per-run diff panels) has no way to resolve which
// session ran it or in which worktree. Stamping gc.session_name + gc.work_dir
// at execution time makes that link durable — the existing dashboard resolvers
// then attach the session and derive the worktree with no consumer changes.
//
// Idempotent by design: it writes only when the resolved value differs from
// what is already on the bead, so steady-state reconciles perform no writes;
// only a newly claimed (or reassigned) bead triggers a single write. A write
// failure is logged and skipped — stamping is best-effort observability and
// must never block reconciliation. It returns the writes it made, roots
// included, a failed one too, since a failed write may still have landed.
func stampRunSessionIdentity(cfg *config.City, workBeads []beads.Bead, workStores []beads.Store, sessionBeads *sessionBeadSnapshot, stderr io.Writer) (writes int) {
	if sessionBeads == nil || len(workBeads) != len(workStores) {
		return 0
	}
	sessionByAssignee := buildSessionAssigneeIndex(sessionBeads)
	// Roots stamped this pass, so a multi-step run's shared root is resolved
	// once rather than per step.
	stampedRoots := map[string]struct{}{}
	for i, wb := range workBeads {
		if wb.Status != "in_progress" {
			continue
		}
		store := workStores[i]
		if store == nil {
			continue
		}
		assignee := strings.TrimSpace(wb.Assignee)
		if assignee == "" {
			continue
		}
		match, ok := sessionByAssignee[assignee]
		if !ok || match.ambiguous {
			continue
		}
		sbInfo := match.info
		sessionName := sessionBeadIdentifierInfo(sbInfo)
		workDir := strings.TrimSpace(sbInfo.WorkDir)
		if sessionName == "" && workDir == "" {
			continue
		}
		patch := map[string]string{}
		if sessionName != "" && strings.TrimSpace(wb.Metadata[beadmeta.SessionNameMetadataKey]) != sessionName {
			patch[beadmeta.SessionNameMetadataKey] = sessionName
		}
		if workDir != "" && strings.TrimSpace(wb.Metadata[beadmeta.WorkDirMetadataKey]) != workDir &&
			(!isPoolManagedSessionInfo(sbInfo) || workDirStampHasOwnershipEvidence(wb.Metadata, workDir)) &&
			!workDirStampWouldClobberEvidence(cfg, wb.Metadata, workDir) {
			patch[beadmeta.WorkDirMetadataKey] = workDir
		}
		if len(patch) > 0 {
			writes++
			if err := store.SetMetadataBatch(wb.ID, patch); err != nil && stderr != nil {
				fmt.Fprintf(stderr, "stampRunSessionIdentity: %s: %v\n", wb.ID, err) //nolint:errcheck
			}
		}
		// Propagate to the run root. The molecule root (gc.kind=workflow) is a
		// control-lane bead — never in_progress+assigned — so it is not in
		// workBeads and route-time stamping skips it for pool agents. The
		// dashboard's root-only snapshot reads the root's own metadata, so a
		// worked step back-fills its root via gc.root_bead_id. (#2843)
		if stampRunRootFromStep(cfg, store, wb, sessionName, workDir, !isPoolManagedSessionInfo(sbInfo), stampedRoots, stderr) {
			writes++
		}
	}
	return writes
}

// workDirStampHasOwnershipEvidence reports whether existing bead metadata
// already identifies workDir as the work artifact directory. Session
// reconciliation of a pool session observes a slot cwd; it does not create or
// own a managed worktree, so it must not manufacture gc.work_dir on an
// arbitrary routed bead. Doing so turns a pool slot label into incomplete
// worktree ownership evidence and makes demand fail closed. The worktree
// creator writes the legacy artifact path first; reconciliation may only mirror
// that value. Non-pool sessions retain the historical observability stamp.
func workDirStampHasOwnershipEvidence(metadata map[string]string, workDir string) bool {
	legacy := strings.TrimSpace(metadata[beadmeta.LegacyWorkDirMetadataKey])
	return legacy != "" && legacy == workDir
}

// stampRunRootFromStep copies a step's resolved session_name/work_dir onto its
// workflow root (gc.root_bead_id), once per root per pass. Idempotent: it reads
// the root and writes only the keys that differ. Best-effort — a root that is
// in another store, already gone, or already stamped is silently skipped (a
// cross-store root gets stamped on its own store's reconcile pass). It
// reports whether it wrote, a failed write included.
func stampRunRootFromStep(cfg *config.City, store beads.Store, step beads.Bead, sessionName, workDir string, allowUnownedWorkDir bool, stampedRoots map[string]struct{}, stderr io.Writer) (wrote bool) {
	rootID := strings.TrimSpace(step.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" || rootID == step.ID {
		return false
	}
	if _, done := stampedRoots[rootID]; done {
		return false
	}
	root, err := store.Get(rootID)
	if err != nil {
		// Cross-store / missing / transient — do NOT mark stamped, so a later
		// step this pass (or a later reconcile) can retry resolving the root.
		return false
	}
	stampedRoots[rootID] = struct{}{}
	patch := map[string]string{}
	if sessionName != "" && strings.TrimSpace(root.Metadata[beadmeta.SessionNameMetadataKey]) != sessionName {
		patch[beadmeta.SessionNameMetadataKey] = sessionName
	}
	if workDir != "" && strings.TrimSpace(root.Metadata[beadmeta.WorkDirMetadataKey]) != workDir &&
		(allowUnownedWorkDir || workDirStampHasOwnershipEvidence(root.Metadata, workDir)) &&
		!workDirStampWouldClobberEvidence(cfg, root.Metadata, workDir) {
		patch[beadmeta.WorkDirMetadataKey] = workDir
	}
	if len(patch) == 0 {
		return false
	}
	if err := store.SetMetadataBatch(rootID, patch); err != nil && stderr != nil {
		fmt.Fprintf(stderr, "stampRunSessionIdentity root %s: %v\n", rootID, err) //nolint:errcheck
	}
	return true
}

// canonicalizeLegacyBoundAssignedWork re-homes the Assignee and gc.routed_to of
// actionable pool work that is pre-assigned to a legacy template identity to
// that agent's current canonical identity. It handles both legacy bound forms
// for a now-unbound agent (e.g. "dir/binding.name" -> "dir/name") and legacy
// unbound forms for a now-binding-qualified import (e.g.
// "dir/name" -> "dir/binding.name").
//
// Why: after a binding-prefix migration, the awake/scale accounting wakes a
// canonical pool session for work persisted under the legacy identity (it
// normalizes template identities), but the woken session's work_query and
// `gc hook --claim` path match assignees and routes by raw string. A canonical
// session cannot derive the old spelling, so the triggering bead would surface
// to no one and stay unclaimed. Re-homing the persisted identity to canonical
// makes the bead behave exactly like ordinary canonical pool work, which the
// existing surface/claim machinery already resumes — closing the agent-side half
// of the migration recovery loop.
//
// The live-session guard preserves the resume tier: work a still-running
// session already owns under the legacy identity is left untouched so its own
// work_query keeps resolving it; only orphaned work with no live owner (the
// wake-known-identity case) is re-homed.
//
// Because a re-home moves an assignee away from its owner, it runs only on a
// complete session snapshot. Unlike the benign stampRunSessionIdentity pass, a
// nil or load-errored snapshot can omit a live legacy owner, and the
// live-session guard would then misread that absence as "orphaned" and re-home
// in-flight work out from under the running session. On a degraded snapshot the
// whole pass is skipped and a later complete tick converges it (NDI), mirroring
// releaseOrphanedPoolAssignmentsWhenSnapshotsComplete.
//
// Idempotent by design: it writes only when the canonical identity differs from
// what is already on the bead, so steady-state reconciles perform no writes. A
// write failure is logged and skipped — recovery is best-effort and must never
// block reconciliation. It returns the writes it made, a failed one included,
// since a failed write may still have landed.
func canonicalizeLegacyBoundAssignedWork(cfg *config.City, workBeads []beads.Bead, workStores []beads.Store, sessionBeads *sessionBeadSnapshot, stderr io.Writer) (writes int) {
	if cfg == nil || len(workBeads) != len(workStores) {
		return 0
	}
	// A nil or load-errored snapshot is incomplete: the live-session guard below
	// cannot prove a legacy owner is gone, so re-homing could strand a live
	// session's in-flight work. Skip and let a later complete tick converge it.
	if sessionBeads == nil || sessionBeads.LoadError() != nil {
		return 0
	}
	sessionByAssignee := buildSessionAssigneeIndex(sessionBeads)
	for i, wb := range workBeads {
		if wb.Status != "in_progress" && wb.Status != "open" {
			continue
		}
		store := workStores[i]
		if store == nil {
			continue
		}
		assignee := strings.TrimSpace(wb.Assignee)
		// Only template-assigned pool work qualifies: real per-session
		// assignments (session names) and named-session work are not equivalent
		// to a pool template's qualified name and are left untouched.
		if assignee == "" || !isKnownPoolTemplate(assignee, cfg) {
			continue
		}
		canonicalAssignee := normalizeAgentTemplateIdentity(cfg, assignee)
		routedTo := strings.TrimSpace(wb.Metadata[beadmeta.RoutedToMetadataKey])
		canonicalRouted := normalizeAgentTemplateIdentity(cfg, routedTo)
		assigneeChanged := canonicalAssignee != "" && canonicalAssignee != assignee
		routedChanged := routedTo != "" && canonicalRouted != routedTo
		if !assigneeChanged && !routedChanged {
			continue
		}
		// A live session still owns this assignment under the legacy identity —
		// the resume tier handles it; re-homing would strand its work_query.
		if _, served := sessionByAssignee[assignee]; served {
			continue
		}
		opts := beads.UpdateOpts{}
		if assigneeChanged {
			opts.Assignee = &canonicalAssignee
		}
		if routedChanged {
			opts.Metadata = map[string]string{beadmeta.RoutedToMetadataKey: canonicalRouted}
		}
		writes++
		if err := store.Update(wb.ID, opts); err != nil && stderr != nil {
			fmt.Fprintf(stderr, "canonicalizeLegacyBoundAssignedWork: %s: %v\n", wb.ID, err) //nolint:errcheck
		}
	}
	return writes
}

// canonicalizeLegacyBoundUnassignedRoutedWork rewrites the gc.routed_to of open,
// unassigned pool work that is still routed to a legacy template identity onto
// the agent's current canonical identity. It handles both legacy bound forms for
// a now-unbound agent ("dir/binding.name" -> "dir/name") and legacy unbound
// forms for a now-binding-qualified import ("dir/name" -> "dir/binding.name").
//
// This closes the demand/claim half of the migration that the assignee-keyed
// canonicalizeLegacyBoundAssignedWork cannot reach: open work with an empty
// assignee never enters the assigned-work collection, and the canonical
// pool-demand probe (EffectivePoolDemandQuery), the worker work_query
// (EffectiveWorkQuery Tier 3), and the claim predicate (hookClaimMatchesRoute)
// all match gc.routed_to against the canonical target by raw string. A bead still
// routed to the legacy spelling is therefore invisible to the canonical pool —
// it neither contributes scale demand nor can be claimed — so migration-era
// ready work stays stuck until its route is canonicalized. Rewriting the route in
// place lets every existing canonical-only path surface it, keeping the legacy
// awareness confined to this migration pass instead of spread across the demand,
// work_query, and claim predicates.
//
// Unlike the assignee re-home, this needs no session-snapshot guard: open
// unassigned work has no live owner to strand, so rewriting its route can only
// make it discoverable. Idempotent by design: it writes only when the canonical
// identity differs from the persisted route, so steady-state reconciles perform
// no writes, and a route that is already canonical or resolves to no configured
// agent is left untouched. A write failure is logged and skipped — recovery is
// best-effort and must never block reconciliation.
func canonicalizeLegacyBoundUnassignedRoutedWork(cfg *config.City, workBeads []beads.Bead, workStores []beads.Store, stderr io.Writer) {
	if cfg == nil || len(workBeads) != len(workStores) {
		return
	}
	for i, wb := range workBeads {
		if wb.Status != "open" || strings.TrimSpace(wb.Assignee) != "" {
			continue
		}
		store := workStores[i]
		if store == nil {
			continue
		}
		routedTo := strings.TrimSpace(wb.Metadata[beadmeta.RoutedToMetadataKey])
		if routedTo == "" {
			continue
		}
		// No cheap pre-filter here: the import direction's legacy form is a bare
		// "dir/name" with no binding-separator dot to key on, so every open routed
		// bead must reach normalizeAgentTemplateIdentity. The former dot filter kept
		// the per-bead agent scan off the steady-state backlog; if that cost bites,
		// narrow it by config shape (any agent with a BindingName) rather than by
		// route spelling.
		canonicalRouted := normalizeAgentTemplateIdentity(cfg, routedTo)
		if canonicalRouted == "" || canonicalRouted == routedTo {
			continue
		}
		opts := beads.UpdateOpts{Metadata: map[string]string{beadmeta.RoutedToMetadataKey: canonicalRouted}}
		if err := store.Update(wb.ID, opts); err != nil && stderr != nil {
			fmt.Fprintf(stderr, "canonicalizeLegacyBoundUnassignedRoutedWork: %s: %v\n", wb.ID, err) //nolint:errcheck
		}
	}
}

// collectOpenUnassignedRoutedWork gathers open, unassigned, pool-routed work from
// every leg the runtime plane serves routed work from, index-aligned with the store
// and store ref that own each bead. It is the input collection for
// canonicalizeLegacyBoundUnassignedRoutedWork: empty-assignee open work is dropped
// by the assignee-keyed collectAssignedWorkBeadsWithStores passes, so the
// migration re-home needs its own scan. The scan issues one live backing
// read per leg per tick so the raw-status filter runs, which costs a
// backing-store round trip the cached read did not — the accepted tradeoff for
// not counting blocked work as demand.
//
// # Two things changed here for the tick (ga-l7jdg)
//
// The leg set is Plan(RoutedWork) narrowed to the RUNTIME plane, not the census
// sweep's. Routed work lives only in the graph store by operator ruling, so the
// work-ledger leg could not hold this arm's answer and cost a remote round trip
// per tick to prove it. routedWorkStoreCandidates carries the reasoning and the
// single-store degradation.
//
// The legs are read CONCURRENTLY. This arm was the last sequential per-store
// fan-out on the demand path — collectAssignedWorkBeadsWithStores has read its
// legs in parallel for as long as it has had more than one — and the reads are
// independent by construction: one live list per store, folded afterwards. The
// fold stays serial and in PLAN ORDER, so the rows and their refs come out in
// exactly the order the sequential loop produced.
//
// # What the repair passes riding on this read give up, and why it is nothing
//
// Three consumers besides the demand count read this set — the legacy-route
// canonicalization, the control-dispatcher route repair, and the ready
// selection — so narrowing the read narrows them too. It costs those passes
// nothing they could have used: their whole purpose is to make a bead
// POOL-DEMANDABLE, and a ledger-resident bead is not demandable from the runtime
// plane whether or not its route is canonical. Canonicalizing one would produce
// a tidier bead that still never spawns a seat. The lever that changes that is
// `gc storage migrate` moving it to the binding, after which this arm sees it on
// the very next tick; the lost-route half is separately converged off-tick by the
// route-recovery backstop, which reads every leg (route_recovery_lane.go).
func collectOpenUnassignedRoutedWork(cityPath string, cfg *config.City, store beads.Store, rigStores map[string]beads.Store, suspendedRigPaths map[string]bool, stderr io.Writer, pass *demandPassTrace, reads demandReads) ([]beads.Bead, []beads.Store, []string, bool) {
	if cfg == nil {
		return nil, nil, nil, false
	}
	reads = demandReadsOrLegacy(reads)
	// Refs are the canonical scoped spelling the rows' gc.root_store_ref is
	// matched against; a binding keeps its own "class:*" ref, which reads back as
	// city scope.
	stores, legErr := routedWorkStoreCandidates(cityPath, cfg, store, rigStores, suspendedRigPaths, censusRefScoped)
	if legErr != nil {
		// The only demand signal this set feeds is openControlDispatcherDemand,
		// and a refused city reporting zero would drain a live dispatcher. Say so
		// and retain.
		fmt.Fprintf(stderr, "collectOpenUnassignedRoutedWork: no routed-work leg set for this city: %v\n", legErr) //nolint:errcheck
		return nil, nil, nil, true
	}

	type legResult struct {
		rows []beads.Bead
		err  error
	}
	results := make([]legResult, len(stores))
	var wg sync.WaitGroup
	for i, source := range stores {
		if source.store == nil {
			continue
		}
		label := pass.leg(source.store, source.ref)
		wg.Add(1)
		go func(i int, source classStoreCandidate) {
			defer wg.Done()
			defer recoverLeg(&results[i].err, "routed work leg "+label, stderr)
			// Live so the backing store's raw --status=open filter excludes blocked/
			// deferred work: this unassigned-routed set feeds openControlDispatcherDemand
			// and the route-repair passes, and mapBdStatus would otherwise collapse a
			// blocked bead to "open" and let it count as spawn capacity or get its route
			// re-stamped (EB-42o8/gc-nz5i; extends gc-4zb/#4395). See listOpenForControllerDemandLive.
			start := pass.now()
			rows, err := reads.RawOpen(source.store)
			pass.read(demandStoreRead{point: demandReadPointUnassignedRouted, leg: label, op: "list_open", tier: demandReadTierLive}, start, len(rows), err)
			results[i] = legResult{rows: rows, err: err}
		}(i, source)
	}
	wg.Wait()

	var workBeads []beads.Bead
	var workStores []beads.Store
	var workStoreRefs []string
	var partial bool
	seen := make(map[storeScopedBeadKey]struct{})
	for i, source := range stores {
		if source.store == nil {
			continue
		}
		storeRef := source.ref
		open, err := results[i].rows, results[i].err
		if err != nil {
			// A failed live demand read must NOT read as zero demand: the only
			// demand signal this set feeds is openControlDispatcherDemand (its
			// other consumers — canonicalizeLegacyBoundUnassignedRoutedWork,
			// repairControlDispatcherRoutesForStoreScope and
			// selectReadyUnassignedRoutedWork — degrade to no-ops on an
			// outage), so silently dropping a store's rows drains a live
			// control dispatcher
			// (gc-ft31x, the fail-open-to-zero sibling of the raw-status demand
			// fix). Report it partial so the caller retains affected dispatchers
			// this tick. A partial result still carries the rows it managed to
			// read, so fall through and use them; a hard failure carries none,
			// so skip only this store's population.
			partial = true
			if !beads.IsPartialResult(err) {
				fmt.Fprintf(stderr, "collectOpenUnassignedRoutedWork: %s: List(open): %v\n", storeRef, err) //nolint:errcheck
				continue
			}
		}
		for _, b := range open {
			if b.Type == sessionBeadType || strings.TrimSpace(b.Assignee) != "" {
				continue
			}
			if strings.TrimSpace(b.Metadata[beadmeta.RoutedToMetadataKey]) == "" {
				continue
			}
			if !rootStoreRefMatchesCandidate(b.Metadata[beadmeta.RootStoreRefMetadataKey], storeRef) {
				continue
			}
			key := storeScopedBeadKey{StoreRef: storeRef, ID: b.ID}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			workBeads = append(workBeads, b)
			workStores = append(workStores, source.store)
			workStoreRefs = append(workStoreRefs, storeRef)
		}
	}
	return workBeads, workStores, workStoreRefs, partial
}

// markControlDispatcherTemplatesPartial marks every deterministic control-
// dispatcher template partial. The only demand signal
// collectOpenUnassignedRoutedWork feeds is openControlDispatcherDemand — its
// other consumers degrade to no-ops on an outage — so when its live read fails
// the lost signal is exactly the control-dispatcher demand: without this the
// tick reads zero demand
// and drains a live dispatcher on a transient List outage. Marking the templates
// partial routes them through retainScaleCheckPartialPoolDesired, which preserves
// the running dispatcher session for this tick (gc-ft31x).
func markControlDispatcherTemplatesPartial(cfg *config.City, partials map[string]bool) map[string]bool {
	if cfg == nil {
		return partials
	}
	for i := range cfg.Agents {
		if !config.IsDeterministicControlDispatcher(&cfg.Agents[i]) {
			continue
		}
		partials = markScaleCheckPartialTemplate(partials, cfg.Agents[i].QualifiedName())
	}
	return partials
}

// selectReadyUnassignedRoutedWork intersects the broad open-routed snapshot
// with the concrete beads selected by the default ready-demand probes. The
// broad snapshot is intentionally retained for route repair, while this narrow
// result is safe for the idle-claim nudger: blocked or otherwise non-ready open
// work never enters scaleCheckDemandByTemplate.
func selectReadyUnassignedRoutedWork(
	candidates []beads.Bead,
	candidateStoreRefs []string,
	demandByTemplate map[string]scaleCheckDemand,
) ([]beads.Bead, []string) {
	wanted := make(map[storeScopedBeadKey]struct{})
	for _, demand := range demandByTemplate {
		for _, id := range demand.WorkBeadIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			storeRef := normalizeDemandStoreRef(demand.StoreRefs[id])
			wanted[storeScopedBeadKey{StoreRef: storeRef, ID: id}] = struct{}{}
		}
	}
	if len(wanted) == 0 {
		return nil, nil
	}

	work := make([]beads.Bead, 0, len(wanted))
	storeRefs := make([]string, 0, len(wanted))
	for i, candidate := range candidates {
		storeRef := ""
		if i < len(candidateStoreRefs) {
			storeRef = candidateStoreRefs[i]
		}
		key := storeScopedBeadKey{StoreRef: normalizeDemandStoreRef(storeRef), ID: candidate.ID}
		if _, ok := wanted[key]; !ok {
			continue
		}
		work = append(work, candidate)
		storeRefs = append(storeRefs, storeRef)
		delete(wanted, key)
	}
	return work, storeRefs
}

// normalizeDemandStoreRef makes the default-probe shorthand "city" compare
// equal to canonical city:<name> refs while preserving rig ownership.
func normalizeDemandStoreRef(storeRef string) string {
	storeRef = strings.TrimSpace(storeRef)
	switch {
	case storeRef == "city", strings.HasPrefix(storeRef, "city:"):
		return "city"
	// A class binding is a CITY-scope store, so it normalizes onto the city
	// exactly as it did when it WAS the census's city leg. Leaving it as its own
	// scope would split a graph-class row's demand key from the ready-routed key
	// the same row is matched against.
	case storeref.IsClassRef(storeRef):
		return "city"
	case strings.HasPrefix(storeRef, "rig:"):
		return "rig:" + strings.TrimSpace(strings.TrimPrefix(storeRef, "rig:"))
	default:
		return storeRef
	}
}

// rootStoreRefMatchesCandidate filters duplicate views of one physical graph
// in legacy unscoped file-store mode. There, the city and every rig store can
// all list the same row even though gc.root_store_ref still records its logical
// owner. Canonical refs are authoritative: city-owned rows are collected only
// through the city candidate and rig-owned rows only through their named rig.
// Legacy rows without a canonical ref remain visible through every independent
// store so same-ID beads in genuinely separate stores are not collapsed.
//
// A class-binding candidate is a special case of "authoritative", not an
// exception to it. The duplicate-view risk this filter exists for is legacy
// unscoped file-store mode, where two DIFFERENT store handles alias the same
// physical file; a relocated class binding is never that — it is a distinct
// physical store `gc storage migrate` moves rows INTO, and `gc storage status`
// proves it converged. Admitting it here is safe because of this filter's ONE
// call site: collectOpenUnassignedRoutedWork resolves its legs through
// routedWorkStoreCandidates, which plans on the RUNTIME plane, and Narrow
// (internal/storeref/relevance.go) drops every leg but the binding once a plan
// touches one — so the binding is the only leg that will ever offer the row and
// there is no second candidate to defer to.
//
// That is a property of the CALL SITE, not of the stores. `gc storage migrate`
// never mutates the source (infra_class_migrate.go, "Retained source": the work
// store keeps its infrastructure rows verbatim), so a reconcile-plane leg set —
// which is not narrowed — would offer a relocated row through BOTH the binding
// and the retained legacy leg, and this caller's seen key ({StoreRef, ID}) does
// not dedupe across differing refs. Do not extend this carve-out to a
// reconcile-plane caller without solving that first.
//
// Gating it on rootRig the way a legacy-store candidate is gated would
// silently drop every rig-logical row a migration relocated into the binding —
// the row is real, open, routed, and permanently invisible to demand and route
// repair. The binding's OWN ref reads as city scope
// (storeref.ScopeRigContext) because it belongs to no rig; that says where a
// row lives, not who owns it, which is why the route repair downstream
// (repairBead) takes the owner from the row's gc.root_store_ref.
func rootStoreRefMatchesCandidate(rootStoreRef, candidateStoreRef string) bool {
	rootRig, rootScoped := storeref.ScopeRigContext(rootStoreRef)
	if !rootScoped {
		return true
	}
	if storeref.IsClassRef(candidateStoreRef) {
		return true
	}
	candidateRig, candidateScoped := storeref.ScopeRigContext(candidateStoreRef)
	return candidateScoped && candidateRig == rootRig
}

// selectReadyContinuationClaimCandidates projects the already-collected
// assigned-work snapshot into the only rows the continuation nudge backstop may
// consider. It adds no broad query: one bounded root Get is issued per
// ready/open affinity candidate so the row's gc.root_bead_id is proven to name
// a live graph-v2 root in the exact physical store described by
// gc.root_store_ref.
//
// The slices must remain aligned and candidate rows must have an exact
// ReadyAssigned entry. Any alignment failure, root read failure, or duplicate
// disagreement is returned as a partial snapshot so callers preserve pacing
// markers. Definite ineligibility simply omits that row. Identity and
// exactly-one-per-session checks are intentionally deferred until after
// reconciliation, when the current raw session snapshot is available.
func selectReadyContinuationClaimCandidates(
	cityName string,
	work []beads.Bead,
	workStores []beads.Store,
	workStoreRefs []string,
	readyAssigned map[storeScopedBeadKey]bool,
) ([]ContinuationClaimCandidate, bool) {
	if len(work) != len(workStores) || len(work) != len(workStoreRefs) {
		return nil, true
	}
	if len(work) == 0 {
		return nil, false
	}

	// Group before eligibility filtering. Otherwise a valid copy can survive
	// beside a same-scope copy whose metadata or root read disagrees.
	groups := make(map[storeScopedBeadKey][]int)
	order := make([]storeScopedBeadKey, 0, len(work))
	partial := false
	for i, bead := range work {
		id := strings.TrimSpace(bead.ID)
		if id == "" {
			continue
		}
		storeRef, ok := canonicalContinuationClaimStoreRef(cityName, workStoreRefs[i])
		if !ok {
			if continuationRowCouldBeCandidate(bead, workStoreRefs[i], readyAssigned) {
				partial = true
			}
			continue
		}
		key := storeScopedBeadKey{StoreRef: storeRef, ID: id}
		if _, exists := groups[key]; !exists {
			order = append(order, key)
		}
		groups[key] = append(groups[key], i)
	}

	result := make([]ContinuationClaimCandidate, 0, len(order))
	for _, key := range order {
		valid, absent, hold := foldReadyContinuationClaimGroup(
			groups[key],
			work,
			workStores,
			workStoreRefs,
			key.StoreRef,
			readyAssigned,
		)
		if hold {
			partial = true
			continue
		}
		if len(valid) == 0 {
			continue
		}
		if absent {
			partial = true
			continue
		}
		first := valid[0]
		identical := true
		for _, candidate := range valid[1:] {
			if !sameContinuationClaimCandidate(first, candidate) {
				identical = false
				break
			}
		}
		if !identical {
			partial = true
			continue
		}
		result = append(result, first)
	}
	return result, partial
}

// foldReadyContinuationClaimGroup evaluates every leg-local copy of one grouped
// (StoreRef, ID) pair and reduces the per-row resolutions to the three signals
// the caller's agreement guard acts on: the candidates whose own owner ref this
// fold resolved — inside a class binding that owner can be a rig scope rather
// than the city ref the group is keyed on — whether a same-scope copy disagreed
// (absent), and whether a copy could not be read at all (hold). A copy another
// scope owns contributes no signal at all. rows holds that group's indexes into
// the aligned work/workStores/workStoreRefs slices, and canonicalStoreRef is the
// group key, not necessarily the owner.
func foldReadyContinuationClaimGroup(
	rows []int,
	work []beads.Bead,
	workStores []beads.Store,
	workStoreRefs []string,
	canonicalStoreRef string,
	readyAssigned map[storeScopedBeadKey]bool,
) (valid []ContinuationClaimCandidate, absent bool, hold bool) {
	for _, i := range rows {
		candidate, resolution := evaluateReadyContinuationClaimCandidate(
			work[i],
			workStores[i],
			workStoreRefs[i],
			canonicalStoreRef,
			readyAssigned,
		)
		switch resolution {
		case continuationCandidateAbsent:
			absent = true
		case continuationCandidateHold:
			hold = true
		case continuationCandidateValid:
			valid = append(valid, candidate)
		case continuationCandidateForeign:
			// Deliberately no signal. A group keyed on the city ref holds
			// every leg that serves the city, and on a migrated city that
			// includes the class bindings, which carry rows other scopes
			// own. Such a copy says nothing about this group's scope, so
			// counting it absent would drop the owning leg's candidate and
			// — partial being snapshot-wide — turn every unrelated
			// continuation backstop in the city dark.
		}
	}
	return valid, absent, hold
}

type continuationCandidateResolution int

const (
	continuationCandidateAbsent continuationCandidateResolution = iota
	continuationCandidateHold
	continuationCandidateValid
	// A row this leg can read but another scope owns. Kept distinct from
	// "absent" because the fold reads absent as a same-scope disagreement.
	continuationCandidateForeign
)

func continuationRowCouldBeCandidate(
	bead beads.Bead,
	storeRef string,
	readyAssigned map[storeScopedBeadKey]bool,
) bool {
	id := strings.TrimSpace(bead.ID)
	return id != "" &&
		id == bead.ID &&
		strings.EqualFold(strings.TrimSpace(bead.Status), "open") &&
		strings.EqualFold(strings.TrimSpace(bead.Type), "task") &&
		strings.TrimSpace(bead.Assignee) != "" &&
		readyAssigned[storeScopedBeadKey{StoreRef: storeRef, ID: id}] &&
		strings.TrimSpace(bead.Metadata[beadmeta.ContinuationGroupMetadataKey]) != "" &&
		strings.TrimSpace(bead.Metadata[beadmeta.SessionAffinityMetadataKey]) == "require"
}

func evaluateReadyContinuationClaimCandidate(
	bead beads.Bead,
	store beads.Store,
	rawStoreRef string,
	canonicalStoreRef string,
	readyAssigned map[storeScopedBeadKey]bool,
) (ContinuationClaimCandidate, continuationCandidateResolution) {
	// Scope is answered before eligibility: a row another scope owns is foreign
	// to this leg whatever its own state, and a co-resident copy that is merely
	// stale or not ready would otherwise be reported as an absent row of THIS
	// scope. Both questions still answer "absent" for a row this leg owns, so
	// the order is otherwise immaterial.
	rootStoreRef := bead.Metadata[beadmeta.RootStoreRefMetadataKey]
	ownerStoreRef, owned := continuationClaimOwnerStoreRef(rawStoreRef, rootStoreRef, canonicalStoreRef)
	if !owned {
		if continuationClaimRowIsForeign(rootStoreRef, canonicalStoreRef) {
			return ContinuationClaimCandidate{}, continuationCandidateForeign
		}
		return ContinuationClaimCandidate{}, continuationCandidateAbsent
	}
	if !continuationRowCouldBeCandidate(bead, rawStoreRef, readyAssigned) {
		return ContinuationClaimCandidate{}, continuationCandidateAbsent
	}

	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		return ContinuationClaimCandidate{}, continuationCandidateAbsent
	}
	if store == nil {
		return ContinuationClaimCandidate{}, continuationCandidateHold
	}
	root, err := store.Get(rootID)
	if err != nil {
		return ContinuationClaimCandidate{}, continuationCandidateHold
	}
	// The root proves the molecule is a live graph-v2 run in this exact store.
	// It deliberately does NOT gate on the root's gc.session_name: that key is a
	// dashboard back-fill stamped by stampRunRootFromStep from whichever step
	// most recently went in_progress (#2843), so on a multi-agent molecule it
	// names one participating template and contradicts every other one. Gating
	// here on it silently excluded every cross-template successor of formulas
	// like mol-adopt-pr-v2 (apply-fixes on a worker slot, quality-scorecard on a
	// reviewer slot) from ever being nudged. The binding that actually authorizes
	// delivery is the step's own assignee resolving to exactly one live session
	// (newPoolContinuationCandidateSnapshot).
	if root.ID != rootID ||
		!strings.EqualFold(strings.TrimSpace(root.Status), "in_progress") ||
		!strings.EqualFold(strings.TrimSpace(root.Type), "task") ||
		strings.TrimSpace(root.Metadata[beadmeta.RootStoreRefMetadataKey]) != ownerStoreRef ||
		strings.TrimSpace(root.Metadata[beadmeta.FormulaContractMetadataKey]) != "graph.v2" ||
		strings.TrimSpace(root.Metadata[beadmeta.KindMetadataKey]) != "workflow" {
		return ContinuationClaimCandidate{}, continuationCandidateAbsent
	}
	return ContinuationClaimCandidate{
		WorkBeadID: strings.TrimSpace(bead.ID),
		RootBeadID: rootID,
		StoreRef:   ownerStoreRef,
		Assignee:   strings.TrimSpace(bead.Assignee),
		Store:      store,
	}, continuationCandidateValid
}

// continuationClaimOwnerStoreRef answers which canonical store ref OWNS one
// candidate row, which is not always the scope its leg serves. A class binding
// is a city-scope store but a many-scope container — the same distinction PR
// #5918 (ga-oytw9) drew for control-route repair. A rig-scoped workflow's steps
// are minted into the binding carrying gc.root_store_ref=rig:<name>, so on a
// split city the row's own root ref is the owner and the leg-derived city ref
// is only the grouping key. It is accepted only when canonical: exactly the
// city ref, or a well-formed rig ref. A blank, class, or legacy value fails
// closed. The rig name is not checked against the configured rigs — the binding
// that authorizes delivery is the step's assignee resolving to exactly one live
// session (newPoolContinuationCandidateSnapshot). Every other leg is
// single-scope, so there the leg-derived canonical ref stays the comparator.
func continuationClaimOwnerStoreRef(rawStoreRef, rootStoreRef, canonicalStoreRef string) (string, bool) {
	rootStoreRef = strings.TrimSpace(rootStoreRef)
	if rootStoreRef == "" {
		return "", false
	}
	if !storeref.IsClassRef(rawStoreRef) {
		if rootStoreRef != canonicalStoreRef {
			return "", false
		}
		return canonicalStoreRef, true
	}
	if rootStoreRef == canonicalStoreRef {
		return canonicalStoreRef, true
	}
	rigName, scoped := storeref.ScopeRigContext(rootStoreRef)
	if !scoped || rigName == "" || rootStoreRef != "rig:"+rigName {
		return "", false
	}
	return rootStoreRef, true
}

// continuationClaimRowIsForeign answers, for a row continuationClaimOwnerStoreRef
// admitted no owner for, whether it names a DIFFERENT scope rather than merely
// carrying provenance this leg cannot read. Only an exactly-canonical
// "city:<name>" or "rig:<name>" naming another scope qualifies. Blank,
// class-valued, non-canonical and malformed refs stay unreadable, so they keep
// resolving absent and the owner helper's fail-closed posture is unchanged:
// this widens no admission, it only separates "someone else's row" from
// "a broken row of ours".
func continuationClaimRowIsForeign(rootStoreRef, canonicalStoreRef string) bool {
	rootStoreRef = strings.TrimSpace(rootStoreRef)
	if rootStoreRef == "" || rootStoreRef == canonicalStoreRef {
		return false
	}
	switch {
	case strings.HasPrefix(rootStoreRef, "city:"):
		name := strings.TrimSpace(strings.TrimPrefix(rootStoreRef, "city:"))
		return name != "" && rootStoreRef == "city:"+name
	case strings.HasPrefix(rootStoreRef, "rig:"):
		name := strings.TrimSpace(strings.TrimPrefix(rootStoreRef, "rig:"))
		return name != "" && rootStoreRef == "rig:"+name
	default:
		return false
	}
}

func sameContinuationClaimCandidate(a, b ContinuationClaimCandidate) bool {
	return a.WorkBeadID == b.WorkBeadID &&
		a.RootBeadID == b.RootBeadID &&
		a.StoreRef == b.StoreRef &&
		a.Assignee == b.Assignee
}

// canonicalContinuationClaimStoreRef turns the aligned assigned-work shorthand
// (empty city ref or bare rig name) into the exact canonical ref graph-v2 roots
// persist. Already-canonical refs are accepted only when they name this city or
// a non-empty rig; arbitrary/legacy values fail closed.
func canonicalContinuationClaimStoreRef(cityName, storeRef string) (string, bool) {
	cityName = strings.TrimSpace(cityName)
	storeRef = strings.TrimSpace(storeRef)
	switch {
	case storeRef == "":
		if cityName == "" {
			return "", false
		}
		return "city:" + cityName, true
	// A binding leg canonicalizes to the city, the scope it serves. Before the
	// census named it separately, a binding-resident continuation row arrived
	// under the city ref and was a candidate; answering "not canonical" here
	// would silently retire the continuation backstop for every graph-class step
	// on a split city. This is the GROUPING key and the city-rooted comparator
	// only: the binding holds rows from many scopes, and each row's own owner is
	// taken from its gc.root_store_ref by continuationClaimOwnerStoreRef.
	case storeref.IsClassRef(storeRef):
		if cityName == "" {
			return "", false
		}
		return "city:" + cityName, true
	case strings.HasPrefix(storeRef, "city:"):
		if cityName == "" || storeRef != "city:"+cityName {
			return "", false
		}
		return storeRef, true
	case strings.HasPrefix(storeRef, "rig:"):
		rigName := strings.TrimSpace(strings.TrimPrefix(storeRef, "rig:"))
		if rigName == "" || storeRef != "rig:"+rigName {
			return "", false
		}
		return storeRef, true
	case strings.Contains(storeRef, ":"):
		return "", false
	default:
		return "rig:" + storeRef, true
	}
}

// Keep migration writes within the same budget used for other reconciler
// recovery writes: each bd/Dolt mutation can take seconds and is followed by a
// cache refresh, so a larger burst can starve session starts in the same tick.
const controlDispatcherRouteRepairLimitPerTick = 5

var controlDispatcherRouteRepairCursors sync.Map // map[string]*atomic.Uint64

func controlDispatcherRouteRepairDomainKey(repairDomain string) string {
	repairDomain = strings.TrimSpace(repairDomain)
	if repairDomain == "" {
		return "<default>"
	}
	return filepath.Clean(repairDomain)
}

func controlDispatcherRouteRepairCursorForDomain(repairDomain string) *atomic.Uint64 {
	key := controlDispatcherRouteRepairDomainKey(repairDomain)
	created := &atomic.Uint64{}
	actual, _ := controlDispatcherRouteRepairCursors.LoadOrStore(key, created)
	return actual.(*atomic.Uint64)
}

// repairControlDispatcherRoutesForStoreScope durably repairs open control work
// whose persisted route names a dispatcher in a scope other than the one the
// row's canonical gc.root_store_ref belongs to. Older builds could stamp a city
// route on a rig-owned graph; rewriting the route before demand evaluation lets
// the matching rig dispatcher start and claim it without teaching claimers to
// reinterpret dishonest route metadata. The row's root ref, not the store leg
// it was collected through, names the owner: through a legacy file store the
// two agree (rootStoreRefMatchesCandidate admits nothing else), and through a
// relocated class binding — which serves every scope's rows and belongs to
// none — the root ref is the only ownership evidence left. Writes are bounded
// per city pass so a large upgrade backlog cannot monopolize a reconciler tick.
// Each city owns its rotating start offset, preventing either a persistently
// bad row or another CityRuntime in the same supervisor from starving later
// scopes. Deferred or failed cross-scope route repairs are suppressed from this
// tick's demand snapshot and retried on later ticks; marker-only cleanup leaves
// an already-canonical route eligible for demand.
//
// It returns one summary per scope whose control-dispatcher is missing entirely
// — a config gap the repair cannot fix, only report — so the caller can emit a
// counted event alongside the per-scope stderr line.
func repairControlDispatcherRoutesForStoreScope(
	repairDomain string,
	cfg *config.City,
	workBeads []beads.Bead,
	workStores []beads.Store,
	workStoreRefs []string,
	stderr io.Writer,
) []ControlDispatcherScopeGap {
	if cfg == nil || len(workBeads) == 0 {
		return nil
	}
	if len(workBeads) != len(workStores) || len(workBeads) != len(workStoreRefs) {
		if stderr != nil {
			fmt.Fprintf(stderr, "repairControlDispatcherRoutesForStoreScope: index-aligned input mismatch beads=%d stores=%d refs=%d\n", len(workBeads), len(workStores), len(workStoreRefs)) //nolint:errcheck
		}
		suppressControlDispatcherRoutes(workBeads)
		// A misaligned input suppresses every control route without evaluating a
		// single scope, so it proves nothing about which scopes lack a
		// dispatcher. The diagnostic above already covers it; reporting the
		// blanket suppression as a scope gap would fabricate a config finding.
		return nil
	}
	repair := newControlDispatcherRouteRepair(cfg, stderr)
	cursor := controlDispatcherRouteRepairCursorForDomain(repairDomain)
	start := int((cursor.Add(controlDispatcherRouteRepairLimitPerTick) - controlDispatcherRouteRepairLimitPerTick) % uint64(len(workBeads)))
	for offset := range workBeads {
		i := (start + offset) % len(workBeads)
		repair.repairBead(&workBeads[i], workStores[i], workStoreRefs[i])
	}
	return repair.scopeGaps
}

// controlDispatcherRouteLookup memoizes whether a scope (the city, or one rig)
// has a configured control-dispatcher and, if so, its qualified route.
type controlDispatcherRouteLookup struct {
	route string
	ok    bool
}

// controlDispatcherRouteRepair carries the per-pass state for a bounded
// cross-scope control-route repair sweep: per-scope route lookups are cached, a
// scope with no configured dispatcher is reported once and its suppressed rows
// counted, and the remaining durable-write budget is tracked so a large upgrade
// backlog cannot monopolize a reconciler tick.
type controlDispatcherRouteRepair struct {
	cfg          *config.City
	routeByScope map[string]controlDispatcherRouteLookup
	// scopeGaps holds one entry per scope with no configured dispatcher, in
	// first-sighting order; gapIndexByScope finds an existing entry to count
	// into. A slice rather than a map so the pass emits its gaps deterministically.
	scopeGaps       []ControlDispatcherScopeGap
	gapIndexByScope map[string]int
	writesRemaining int
	stderr          io.Writer
}

func newControlDispatcherRouteRepair(cfg *config.City, stderr io.Writer) *controlDispatcherRouteRepair {
	return &controlDispatcherRouteRepair{
		cfg:             cfg,
		routeByScope:    make(map[string]controlDispatcherRouteLookup),
		gapIndexByScope: make(map[string]int),
		writesRemaining: controlDispatcherRouteRepairLimitPerTick,
		stderr:          stderr,
	}
}

// recordScopeGap counts one control row suppressed for a scope with no
// configured dispatcher, and reports the scope on stderr the first time it is
// seen. The label, leg and sample bead are fixed at first sighting: the sweep
// starts at a rotating offset, so "first" is not stable across ticks, but the
// count is.
func (r *controlDispatcherRouteRepair) recordScopeGap(bead *beads.Bead, storeRef, rigContext string) {
	if idx, ok := r.gapIndexByScope[rigContext]; ok {
		r.scopeGaps[idx].SuppressedCount++
		return
	}
	label := controlDispatcherRowScopeLabel(storeRef, rigContext)
	if r.stderr != nil {
		fmt.Fprintf(r.stderr, "repairControlDispatcherRoutesForStoreScope: control bead %s in %s has no configured control-dispatcher for its scope\n", bead.ID, label) //nolint:errcheck
	}
	r.gapIndexByScope[rigContext] = len(r.scopeGaps)
	r.scopeGaps = append(r.scopeGaps, ControlDispatcherScopeGap{
		ScopeLabel:      label,
		RigContext:      rigContext,
		StoreRef:        strings.TrimSpace(storeRef),
		SuppressedCount: 1,
		SampleBeadID:    bead.ID,
	})
}

// repairBead realigns one control bead's persisted route with the dispatcher
// that owns the scope its gc.root_store_ref names, clearing any stale fallback
// marker in the same bounded write. Non-control, unscoped, and
// already-canonical beads are left untouched. Ownership, not the current route,
// selects the dispatcher: an unscoped row cannot be repaired safely because
// #3765 itself stamped a valid city route onto rig-owned controls, so
// gc.routed_to is not ownership evidence. Graph v2 stamped gc.root_store_ref
// before that regression, so malformed/older rows are left untouched instead of
// guessing a store. The physical leg is not ownership evidence either once a
// class binding exists: the binding reads as city scope because it belongs to
// no rig, yet it serves every rig's relocated control rows, and routing those
// to the city dispatcher would strip the rig dispatchers that have always run
// them and park the rows on a dispatcher the city may have suspended.
func (r *controlDispatcherRouteRepair) repairBead(bead *beads.Bead, store beads.Store, storeRef string) {
	if !beadmeta.IsControlKind(strings.TrimSpace(bead.Metadata[beadmeta.KindMetadataKey])) {
		return
	}
	rigContext, scoped := storeref.ScopeRigContext(bead.Metadata[beadmeta.RootStoreRefMetadataKey])
	if !scoped {
		return
	}
	route, ok := r.desiredRoute(bead, storeRef, rigContext)
	if !ok {
		return
	}
	current := strings.TrimSpace(bead.Metadata[beadmeta.RoutedToMetadataKey])
	needsRouteRepair := current != route
	clearFallback := strings.TrimSpace(bead.Metadata[beadmeta.ControlDispatcherFallbackMetadataKey]) != ""
	if !needsRouteRepair && !clearFallback {
		return
	}
	r.persist(bead, store, current, route, needsRouteRepair, clearFallback)
}

// desiredRoute returns the configured control-dispatcher route for the scope
// that owns the bead — "" for the city, else the rig its gc.root_store_ref
// names — caching lookups per rig context. When no dispatcher is configured it
// reports the gap once per scope, counts the row into that scope's summary, and
// suppresses the bead's cross-scope route from this tick's demand snapshot so
// it cannot create phantom demand for a dispatcher that cannot read the store;
// the durable route is left in place for operator diagnosis and a later config
// repair. storeRef is the leg the row was collected through and is used only to
// name it in that diagnostic.
func (r *controlDispatcherRouteRepair) desiredRoute(bead *beads.Bead, storeRef, rigContext string) (string, bool) {
	lookup, cached := r.routeByScope[rigContext]
	if !cached {
		lookup.route, lookup.ok = configuredControlDispatcherRouteForScope(r.cfg, rigContext)
		r.routeByScope[rigContext] = lookup
	}
	if lookup.ok {
		return lookup.route, true
	}
	r.recordScopeGap(bead, storeRef, rigContext)
	delete(bead.Metadata, beadmeta.RoutedToMetadataKey)
	return "", false
}

// persist durably rewrites one control bead's route and/or clears its fallback
// marker within the per-pass write budget. The budget is consumed the moment a
// repair is attempted, so a missing store or a failed write still spends a slot
// and the rotating cursor gives later beads a turn on the next tick. When the
// repair cannot be persisted this tick the pending route change is suppressed
// from the demand snapshot and retried later while the durable route is
// preserved.
func (r *controlDispatcherRouteRepair) persist(bead *beads.Bead, store beads.Store, current, route string, needsRouteRepair, clearFallback bool) {
	if r.writesRemaining <= 0 {
		deferRouteRepair(bead, needsRouteRepair)
		return
	}
	r.writesRemaining--
	if store == nil {
		deferRouteRepair(bead, needsRouteRepair)
		return
	}
	r.write(bead, store, current, route, needsRouteRepair, clearFallback)
}

// write is persist's store write, and the in-memory mirror of what it wrote.
func (r *controlDispatcherRouteRepair) write(bead *beads.Bead, store beads.Store, current, route string, needsRouteRepair, clearFallback bool) {
	metadata := make(map[string]string, 2)
	if needsRouteRepair {
		metadata[beadmeta.RoutedToMetadataKey] = route
	}
	if clearFallback {
		// #3463 stamped this marker together with the cross-store fallback. Clear
		// its semantic value in the same bounded migration write, even when
		// another recovery path already repaired the route itself.
		metadata[beadmeta.ControlDispatcherFallbackMetadataKey] = ""
	}
	if err := store.Update(bead.ID, beads.UpdateOpts{Metadata: metadata}); err != nil {
		if r.stderr != nil {
			fmt.Fprintf(r.stderr, "repairControlDispatcherRoutesForStoreScope: control bead %s route %q -> %q: %v\n", bead.ID, current, route, err) //nolint:errcheck
		}
		deferRouteRepair(bead, needsRouteRepair)
		return
	}
	applyRouteRepairInMemory(bead, route, needsRouteRepair, clearFallback)
}

// applyRouteRepairInMemory mirrors a persisted route repair onto the in-memory
// bead snapshot so this tick's demand calculation sees the canonical route. The
// fallback marker is deleted from the snapshot rather than blanked, matching the
// durable write's cleared value.
func applyRouteRepairInMemory(bead *beads.Bead, route string, needsRouteRepair, clearFallback bool) {
	if bead.Metadata == nil {
		bead.Metadata = make(map[string]string)
	}
	if needsRouteRepair {
		bead.Metadata[beadmeta.RoutedToMetadataKey] = route
	}
	if clearFallback {
		delete(bead.Metadata, beadmeta.ControlDispatcherFallbackMetadataKey)
	}
}

// deferRouteRepair suppresses an un-persisted route change from this tick's
// demand snapshot, leaving the durable route untouched for a later retry. A
// fallback-only cleanup carries no pending route change and stays eligible for
// demand.
func deferRouteRepair(bead *beads.Bead, needsRouteRepair bool) {
	if needsRouteRepair {
		delete(bead.Metadata, beadmeta.RoutedToMetadataKey)
	}
}

func suppressControlDispatcherRoutes(workBeads []beads.Bead) {
	for i := range workBeads {
		if beadmeta.IsControlKind(strings.TrimSpace(workBeads[i].Metadata[beadmeta.KindMetadataKey])) {
			delete(workBeads[i].Metadata, beadmeta.RoutedToMetadataKey)
		}
	}
}

func configuredControlDispatcherRouteForScope(cfg *config.City, rigContext string) (string, bool) {
	if dispatcher, ok := config.ControlDispatcherForScope(cfg, rigContext); ok {
		return dispatcher.QualifiedName(), true
	}
	return "", false
}

// controlDispatcherRowScopeLabel names, for the missing-dispatcher diagnostic,
// the leg a control row was collected through and the scope that owns it. A
// class binding is named as itself with its owner alongside, because the
// binding holds rows of every scope and the owner is what the operator has to
// configure a dispatcher for.
func controlDispatcherRowScopeLabel(storeRef, rigContext string) string {
	owner := "the city"
	if rigContext != "" {
		owner = fmt.Sprintf("rig %q", rigContext)
	}
	if storeref.IsClassRef(storeRef) {
		return fmt.Sprintf("class binding %q serving %s", strings.TrimSpace(storeRef), owner)
	}
	if rigContext == "" {
		return "the city store"
	}
	return fmt.Sprintf("rig store %q", rigContext)
}

func selectOrCreateDependencyPoolSessionBead(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
) (session.Info, error) {
	info, _, err := selectOrCreateDependencyPoolSessionBeadWithSlot(bp, cfgAgent, template)
	return info, err
}

// selectOrCreateDependencyPoolSessionBeadWithSlot returns the concrete slot
// used to resolve the dependency template. Legacy dependency rows without a
// persisted pool_slot are assigned the same holder-aware lowest free identity
// as a fresh row instead of silently defaulting to slot 1.
func selectOrCreateDependencyPoolSessionBeadWithSlot(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
) (session.Info, int, error) {
	if cfgAgent == nil {
		cfgAgent = findAgentByTemplate(&config.City{Agents: bp.agents}, template)
	}
	info, slot, plan, err := selectOrPlanDependencyPoolSessionBead(bp, cfgAgent, template, time.Now())
	if err != nil || plan == nil {
		return info, slot, err
	}
	// Dependency floors are bounded prerequisites for already-realized roots,
	// so they bypass the ordinary fresh pool create budget. The wake budget
	// still caps when those floor sessions can actually start.
	info, err = createPoolSessionBeadWithGuardedAlias(bp, cfgAgent, template, plan.qualifiedInstance, plan.poolSlot)
	return info, plan.slot, err
}

// selectOrPlanDependencyPoolSessionBead is the in-memory selection phase of
// the dependency floor. It returns a reusable dependency row and its slot, or
// a plan for a fresh row, which selectOrCreateDependencyPoolSessionBeadWithSlot
// creates.
func selectOrPlanDependencyPoolSessionBead(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	template string,
	decisionTime time.Time,
) (session.Info, int, *poolSessionCreatePlan, error) {
	if cfgAgent == nil {
		return session.Info{}, 0, nil, fmt.Errorf("dependency pool template %q has no configured agent", template)
	}
	if canonical, ok := findReusableCanonicalNonExpandingDependencyPoolSessionInfoAt(bp, cfgAgent, template, decisionTime); ok {
		info, err := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, canonical)
		return info, 0, nil, err
	}
	reusable := reusableDependencyPoolSessionInfosAt(bp, template, decisionTime)
	if len(reusable) > 0 {
		info := reusable[0]
		slot := existingPoolSlotWithConfigInfo(bp.city, cfgAgent, info)
		if slot == 0 && !cfgAgent.UsesCanonicalSingletonPoolIdentity() {
			var err error
			slot, err = claimFreshPoolSlotInfo(bp, cfgAgent, make(map[int]bool))
			if err != nil {
				return session.Info{}, 0, nil, err
			}
		}
		normalized, err := normalizeNonExpandingPoolSessionInfoForSelection(bp, cfgAgent, info)
		return normalized, slot, nil, err
	}
	if !bp.hasCompleteSessionSnapshotForCreate(cfgAgent) {
		return session.Info{}, 0, nil, errPoolSessionCreatePartial
	}
	slot, err := claimFreshPoolSlotInfo(bp, cfgAgent, make(map[int]bool))
	if err != nil {
		return session.Info{}, 0, nil, err
	}
	_, qualifiedInstance, poolSlot := poolDesiredRequestIdentity(cfgAgent, slot)
	return session.Info{}, slot, &poolSessionCreatePlan{
		qualifiedInstance: qualifiedInstance,
		slot:              slot,
		poolSlot:          poolSlot,
	}, nil
}

func reuseTemplateConfig(bp *agentBuildParams) *config.City {
	if bp == nil {
		return nil
	}
	if bp.city != nil {
		return bp.city
	}
	return &config.City{Agents: bp.agents}
}

func poolSessionCreateStartedAt(_ *agentBuildParams) time.Time {
	return time.Now().UTC()
}

func agentInSuspendedRig(
	cityPath string,
	cfgAgent *config.Agent,
	rigs []config.Rig,
	suspendedRigPaths map[string]bool,
) bool {
	rigName := configuredRigName(cityPath, cfgAgent, rigs)
	if rigName == "" {
		return false
	}
	return suspendedRigPaths[filepath.Clean(rigRootForName(rigName, rigs))]
}

// prepareTemplateResolution installs any hook-backed files that must exist
// before resolveTemplate fingerprints CopyFiles. This keeps generated hook
// files from looking like config drift on the next reconcile tick.
func prepareTemplateResolution(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, stderr io.Writer) {
	if bp == nil || cfgAgent == nil {
		return
	}
	resolved, err := config.ResolveProvider(cfgAgent, bp.workspace, bp.providers, bp.lookPath)
	if err != nil {
		return
	}
	workDir, err := resolveConfiguredWorkDir(bp.cityPath, bp.cityName, qualifiedName, cfgAgent, bp.rigs)
	if err != nil {
		if stderr != nil {
			fmt.Fprintf(stderr, "agent %q: workdir: %v\n", qualifiedName, err) //nolint:errcheck
		}
		return
	}
	rigName := sessionSetupContextForAgent(bp.cityPath, bp.cityName, qualifiedName, cfgAgent, bp.rigs).Rig
	materializeProviderOverlaysBeforeFingerprint(bp, cfgAgent, resolved, qualifiedName, rigName, workDir, stderr)
	if ih := config.ResolveInstallHooks(cfgAgent, bp.workspace); len(ih) > 0 {
		resolver := func(name string) string { return config.BuiltinFamily(name, bp.providers) }
		if hErr := hooks.InstallWithResolver(bp.fs, bp.cityPath, workDir, ih, resolver); hErr != nil {
			fmt.Fprintf(stderr, "agent %q: hooks: %v\n", qualifiedName, hErr) //nolint:errcheck
		}
	}
}

func materializeProviderOverlaysBeforeFingerprint(
	bp *agentBuildParams,
	cfgAgent *config.Agent,
	resolved *config.ResolvedProvider,
	qualifiedName string,
	rigName string,
	workDir string,
	stderr io.Writer,
) {
	if bp == nil || cfgAgent == nil || resolved == nil || workDir == "" {
		return
	}
	if stderr == nil {
		stderr = io.Discard
	}
	installHooks := config.ResolveInstallHooks(cfgAgent, bp.workspace)
	packDirs := effectiveOverlayDirs(bp.packOverlayDirs, bp.rigOverlayDirs, rigName)
	overlayDir := resolveOverlayDir(cfgAgent.OverlayDir, bp.cityPath)
	overlayProviders := runtime.EffectiveOverlayProviderNames(runtime.Config{
		ProviderName:        resolvedProviderLaunchFamily(resolved),
		ProviderOverlayName: strings.TrimSpace(resolved.Name),
		InstallAgentHooks:   installHooks,
		PackOverlayDirs:     packDirs,
		OverlayDir:          overlayDir,
	})
	// Skip the reconciler-owned mergeable hook/settings files hooks.Install
	// writes: it runs immediately after this staging on the SAME workDir (see
	// prepareTemplateResolution), so it must be the sole writer of those files
	// ON THE RECONCILE TICK. Staging them too leaves two writers with
	// disagreeing hook-entry matchers and a permanent codex-hooks-drift hybrid.
	// The runtime task-worktree staging path keeps staging them — it is their
	// sole writer.
	//
	// Only the files hooks.Install actually writes are skipped. A mergeable file
	// no installer owns — a codex agent's .codex/hooks.json when install_agent_hooks
	// does not name codex — is staged here like any other overlay file. Skipping
	// it left session-start staging as its first writer, AFTER this tick's
	// fingerprint: the next tick's CopyFiles probe then found a hook file GC had
	// generated itself, and the reconciler drained the freshly started worker
	// for config drift. Staged here, the file exists before every fingerprint,
	// and session start re-merges the same overlay into it idempotently.
	//
	// "Sole writer" is scoped to the tick on purpose. For a persistent
	// (non-task) agent the home dir is also the session workDir, and
	// session-start staging writes these same files through the NON-skipping
	// path — internal/runtime/tmux.stageStartFiles and
	// runtime.StageSessionWorkDir (subprocess/acp) both call
	// StageProviderOverlayDir with a nil skip. So a hybrid document can
	// reappear at session start; the next tick converges it. That turns the
	// permanent drift this fix targets into a transient one, which is the
	// actual invariant — not that nothing else ever writes these paths.
	//
	// Versioned hook files are also excluded, via hooks.PreserveManagedFile.
	// Staging has no version check and writes no backup, so without this it
	// reverted a hook file that internal/hooks considers current — or newer,
	// or user-authored — on every tick (#5554).
	//
	// One option value is created here and reused across every staging call
	// below: it carries the per-pass write-tracking that keeps a path this pass
	// itself wrote overridable by a later overlay layer (last-writer-wins).
	preserveManaged := runtime.WithPreserve(hooks.PreserveManagedFile)
	installed := installerOwnedHookPaths(installHooks, bp.providers)
	installerOwns := func(relPath string) bool { return installed[relPath] }
	for _, od := range packDirs {
		if err := runtime.StageProviderOverlayDirSkippingInstalledMergeable(od, workDir, overlayProviders, installerOwns, stderr, preserveManaged); err != nil {
			fmt.Fprintf(stderr, "agent %q: pack overlay %q: %v\n", qualifiedName, od, err) //nolint:errcheck
		}
	}
	if overlayDir != "" {
		if err := runtime.StageProviderOverlayDirSkippingInstalledMergeable(overlayDir, workDir, overlayProviders, installerOwns, stderr, preserveManaged); err != nil {
			fmt.Fprintf(stderr, "agent %q: overlay %q: %v\n", qualifiedName, overlayDir, err) //nolint:errcheck
		}
	}
}

func resolveTemplatePrepared(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string, fpExtra map[string]string) (TemplateParams, error) {
	if bp != nil && bp.planOnly {
		// Resolution stages provider overlays and installs hooks into the
		// session's work dir (prepareTemplateResolution) and projects managed
		// settings (resolveTemplate).
		return TemplateParams{}, errPlanOnlyEffect
	}
	if err := validateAgentSessionTransportForBuild(bp, cfgAgent, qualifiedName); err != nil {
		return TemplateParams{}, err
	}
	if !bp.readOnly {
		// A read-only resolution stages nothing; resolveTemplate keeps it a
		// pure read too.
		prepareTemplateResolution(bp, cfgAgent, qualifiedName, bp.stderr)
	}
	return resolveTemplate(bp, cfgAgent, qualifiedName, fpExtra)
}

func validateAgentSessionTransportForBuild(bp *agentBuildParams, cfgAgent *config.Agent, qualifiedName string) error {
	if bp == nil {
		return nil
	}
	return validateAgentSessionTransport(bp.workspace, bp.providers, bp.lookPath, bp.sp, cfgAgent, qualifiedName)
}

// validateAgentSessionTransport checks that sp can carry the session
// transport cfgAgent's provider resolves to. It reads sp's transport
// capabilities only; it never probes a runtime.
func validateAgentSessionTransport(
	workspace *config.Workspace,
	providers map[string]config.ProviderSpec,
	lookPath config.LookPathFunc,
	sp runtime.Provider,
	cfgAgent *config.Agent,
	qualifiedName string,
) error {
	if cfgAgent == nil {
		return nil
	}
	if lookPath == nil {
		// Legacy unit tests construct minimal build params without provider
		// lookup plumbing. Production controller paths always install lookPath;
		// coverage below exercises that production-shaped validation path.
		return nil
	}
	if workspace == nil {
		workspace = &config.Workspace{}
	}
	resolved, err := config.ResolveProvider(cfgAgent, workspace, providers, lookPath)
	if err != nil {
		return fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	transport := config.ResolveSessionCreateTransport(cfgAgent.Session, resolved)
	if err := validateResolvedSessionTransport(resolved, transport, sp); err != nil {
		return fmt.Errorf("agent %q: %w", qualifiedName, err)
	}
	return nil
}

// installAgentSideEffects performs idempotent side effects for a resolved
// agent: hook installation and ACP route registration. Called from
// buildDesiredState on every tick; safe to repeat.
//
// When the resolved provider is Claude, resolveTemplate has already projected
// managed Claude settings via ensureClaudeSettingsArgs (required so the
// --settings path exists before runtime fingerprinting). In that case the
// "claude" entry in install_agent_hooks is filtered out here to avoid
// duplicating filesystem I/O for every pool instance on every tick. Agents
// whose resolved provider is not Claude but which opt in explicitly via
// install_agent_hooks = ["claude"] still flow through hooks.Install here.
func installAgentSideEffects(bp *agentBuildParams, cfgAgent *config.Agent, tp TemplateParams, stderr io.Writer) {
	if bp != nil && (bp.planOnly || bp.readOnly) {
		return
	}
	// Install provider hooks (idempotent filesystem side effect). Route
	// through the family resolver so wrapped custom aliases (e.g.
	// [providers.my-fast-claude] base = "builtin:claude") install their
	// ancestor's hook format rather than erroring with
	// "unsupported hook provider". Keep the "claude" dedup from main: if
	// the resolved provider family IS claude, ensureClaudeSettingsArgs
	// already projected the settings upstream in resolveTemplate, so
	// drop the explicit "claude" entry here to avoid duplicating the
	// filesystem write on every reconciler tick.
	ih := config.ResolveInstallHooks(cfgAgent, bp.workspace)
	if tp.ResolvedProvider != nil {
		family := resolvedProviderLaunchFamily(tp.ResolvedProvider)
		if family == "claude" || tp.ResolvedProvider.Name == "claude" {
			ih = hooksWithoutClaude(ih)
		}
	}
	if len(ih) > 0 {
		resolver := func(name string) string { return config.BuiltinFamily(name, bp.providers) }
		if hErr := hooks.InstallWithResolver(bp.fs, bp.cityPath, tp.WorkDir, ih, resolver); hErr != nil {
			fmt.Fprintf(stderr, "agent %q: hooks: %v\n", tp.DisplayName(), hErr) //nolint:errcheck
		}
	}
	// Register ACP route on the auto provider for dynamic sessions.
	if tp.IsACP {
		if autoSP, ok := bp.sp.(*sessionauto.Provider); ok {
			autoSP.RouteACP(tp.SessionName)
		}
	}
}

// hooksWithoutClaude returns ih with any "claude" entries filtered out.
// Used by installAgentSideEffects when the resolved provider is Claude —
// in that case resolveTemplate → ensureClaudeSettingsArgs already projected
// the settings, and running hooks.Install("claude") again would duplicate
// filesystem I/O on every reconciler tick.
func hooksWithoutClaude(ih []string) []string {
	if len(ih) == 0 {
		return ih
	}
	out := make([]string, 0, len(ih))
	for _, p := range ih {
		if p == "claude" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// poolInstanceName returns the name for pool slot N.
// If the agent has namepool names and the slot is in range, uses the themed
// name. Otherwise falls back to "{base}-{slot}".
func poolInstanceName(base string, slot int, a *config.Agent) string {
	if a != nil && slot >= 1 && slot <= len(a.NamepoolNames) {
		return a.NamepoolNames[slot-1]
	}
	return fmt.Sprintf("%s-%d", base, slot)
}

// poolInstanceIdentity returns the (instanceName, qualifiedInstance) pair for
// a pool slot on the given agent. For agents that do NOT support instance
// expansion (max_active_sessions=1, no namepool), it returns the base
// identity and emits a defensive warning when a non-zero slot would have
// produced a phantom "{base}-N" name. The warning is the diagnostic
// breadcrumb the bug report (ga-fiw) asked for — it lets operators see when
// a non-expansion agent was about to be materialized with a numeric suffix.
func poolInstanceIdentity(cfgAgent *config.Agent, slot int, stderr io.Writer) (string, string) {
	if cfgAgent == nil {
		return "", ""
	}
	if !cfgAgent.SupportsInstanceExpansion() {
		if slot > 0 && stderr != nil {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q: agent does not support instance expansion (max_active_sessions=%s) but slot %d was claimed; using base identity to avoid phantom %q-%d session\n", //nolint:errcheck
				cfgAgent.QualifiedName(), formatMaxSessions(cfgAgent), slot, cfgAgent.Name, slot)
		}
		return cfgAgent.Name, cfgAgent.QualifiedName()
	}
	if cfgAgent.UsesCanonicalSingletonPoolIdentity() {
		if slot > 0 && stderr != nil {
			fmt.Fprintf(stderr, "buildDesiredState: pool %q: agent uses canonical singleton identity (max_active_sessions=%s) but slot %d was claimed; using base identity to avoid phantom %q-%d session\n", //nolint:errcheck
				cfgAgent.QualifiedName(), formatMaxSessions(cfgAgent), slot, cfgAgent.Name, slot)
		}
		return cfgAgent.Name, cfgAgent.QualifiedName()
	}
	instanceName := poolInstanceName(cfgAgent.Name, slot, cfgAgent)
	return instanceName, cfgAgent.QualifiedInstanceName(instanceName)
}

func formatMaxSessions(a *config.Agent) string {
	if a == nil {
		return "<nil>"
	}
	m := a.EffectiveMaxActiveSessions()
	if m == nil {
		return "unlimited"
	}
	return strconv.Itoa(*m)
}
