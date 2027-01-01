package sling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/gastownhall/gascity/internal/agentutil"
	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
	"github.com/gastownhall/gascity/internal/suspensionstate"
	"github.com/gastownhall/gascity/internal/telemetry"
	workdirutil "github.com/gastownhall/gascity/internal/workdir"
)

const (
	// Dolt-backed stores can briefly lag across connections after graph root
	// creation. Keep the verification retry bounded while covering the common
	// sub-second read-after-write delay observed by workflow launch paths.
	sourceWorkflowLaunchVisibilityAttempts   = 5
	sourceWorkflowLaunchVisibilityRetryDelay = 100 * time.Millisecond
)

func depsTracef(deps SlingDeps, format string, args ...any) {
	if deps.Tracer != nil {
		deps.Tracer(format, args...)
		return
	}
	SlingTracef(format, args...)
}

// validateDeps checks that required SlingDeps fields are non-nil.
func validateDeps(deps SlingDeps) error {
	if deps.Cfg == nil {
		return fmt.Errorf("sling: Cfg is required")
	}
	if deps.Store == (beads.WorkStore{}) {
		return fmt.Errorf("sling: Store is required")
	}
	if deps.GraphStore == (beads.GraphStore{}) {
		return fmt.Errorf("sling: GraphStore is required")
	}
	if deps.Runner == nil {
		return fmt.Errorf("sling: Runner is required")
	}
	return nil
}

// DoSling is the core logic for routing work to an agent.
// Returns structured data -- callers format display strings.
func DoSling(opts SlingOpts, deps SlingDeps, querier BeadQuerier) (SlingResult, error) {
	if err := validateDeps(deps); err != nil {
		return SlingResult{}, err
	}
	a := opts.Target
	result, preErr := preflight(opts, deps, querier)
	if preErr != nil {
		return result, preErr
	}
	if result.DryRun || result.Idempotent {
		return result, nil
	}

	beadID := opts.BeadOrFormula

	var launched SlingResult
	var err error
	switch {
	case opts.IsFormula:
		launched, err = slingFormula(opts, deps)
	case result.routeOnly:
		launched, err = slingPlainBead(opts, deps, beadID, result)
	case opts.OnFormula != "":
		launched, err = slingOnFormula(opts, deps, querier, beadID, result)
	case !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "":
		launched, err = slingDefaultFormula(opts, deps, querier, beadID, result)
	default:
		launched, err = slingPlainBead(opts, deps, beadID, result)
	}
	// The formula and graph workflow launches build their own result, so the
	// target warnings preflight computed are carried onto whatever returns.
	return withTargetWarnings(launched, result), err
}

// preflight performs warnings, idempotency check, dry-run short-circuit,
// and cross-rig guard. Returns a partially populated result.
func preflight(opts SlingOpts, deps SlingDeps, querier BeadQuerier) (SlingResult, error) {
	a := opts.Target
	result := newTargetResult(opts, deps)

	if shouldValidateExistingBead(opts) {
		if err := validateExistingBead(opts.BeadOrFormula, deps); err != nil {
			return result, err
		}
	}
	if shouldGuardCrossRig(opts) {
		if err := crossRigRefusal(opts, deps, opts.BeadOrFormula, a); err != nil {
			return result, err
		}
	}

	// Dependency cycle check: reject slings that would create a deadlock.
	if shouldCheckDepCycle(opts) {
		if err := DetectCycle(opts.BeadOrFormula, deps.Store); err != nil {
			return result, err
		}
	}

	// Pre-flight idempotency check.
	if shouldCheckBeadState(opts) {
		idempotent, err := resolveIdempotentShortCircuit(opts, a, deps, querier, &result)
		if err != nil {
			return result, err
		}
		if idempotent {
			return result, nil
		}
	}
	if shouldValidateBuiltInRouteStoreReachable(opts, deps) {
		routedID := opts.BeadOrFormula
		if opts.InlineText {
			routedID = NewBeadPreviewID
		}
		if err := validateBuiltInRouteStoreReachable(deps, routedID, a); err != nil {
			return result, fmt.Errorf("%w", err)
		}
	}

	// Refuse a formula launch whose base_branch resolves to no ref before
	// anything is written: the reassign reopen below would otherwise leave a
	// claimed bead open and unassigned by a sling that then fails.
	if formulaName, beadID := slingLaunchFormula(opts, a); formulaName != "" {
		if err := checkSlingBaseBranch(formulaName, beadID, opts, deps, a); err != nil {
			return result, err
		}
	}

	// Reassign: make the bead claimable by the target pool/agent before
	// routing — clear any existing assignee and reopen it if a prior actor
	// left it in_progress. Without this, a bead claimed by `bd update --claim`
	// (status=in_progress, assignee=<actor>) stays invisible to the pool's
	// claim filter even after sling sets gc.routed_to: clearing the assignee
	// alone is not enough because IsReadyCandidate requires status=open. See
	// gastownhall/gascity#1007 (assignee) and #3231 (status).
	if shouldReopenForReassign(opts) {
		if err := reopenForReassign(opts.BeadOrFormula, deps); err != nil {
			return result, fmt.Errorf("reopening %s for reassign: %w", opts.BeadOrFormula, err)
		}
	}

	// Dry-run: return early with preview info.
	if opts.DryRun {
		result.DryRun = true
		result.BeadID = opts.BeadOrFormula
		result.Method = "bead"
		switch {
		case opts.IsFormula:
			result.Method = "formula"
		case result.routeOnly:
			// The live run re-routes without attaching a formula.
		case opts.OnFormula != "":
			result.Method = "on-formula"
		}
		return result, nil
	}

	if opts.ScopeKind != "" && !opts.IsFormula && opts.OnFormula == "" && (opts.NoFormula || a.EffectiveDefaultSlingFormula() == "") {
		return result, fmt.Errorf("--scope-kind/--scope-ref require a formula-backed workflow launch")
	}

	return result, nil
}

// checkBatchSlingBaseBranches runs checkSlingBaseBranch for every open child
// of a container sling that launches formulaName, before any child is touched.
// A plain-bead batch (formulaName == "") has no base_branch to check.
func checkBatchSlingBaseBranches(formulaName string, open []beads.Bead, opts SlingOpts, deps SlingDeps, a config.Agent) error {
	if formulaName == "" {
		return nil
	}
	for _, child := range open {
		if err := checkSlingBaseBranch(formulaName, child.ID, opts, deps, a); err != nil {
			return fmt.Errorf("child %s: %w", child.ID, err)
		}
	}
	return nil
}

// slingLaunchFormula names the formula DoSling will launch for opts and the
// bead it attaches to ("" for a standalone formula), or "" when the sling
// routes a plain bead. It mirrors DoSling's dispatch.
func slingLaunchFormula(opts SlingOpts, a config.Agent) (formulaName, beadID string) {
	switch {
	case opts.IsFormula:
		return opts.BeadOrFormula, ""
	case opts.OnFormula != "":
		return opts.OnFormula, opts.BeadOrFormula
	case !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "":
		return a.EffectiveDefaultSlingFormula(), opts.BeadOrFormula
	}
	return "", ""
}

// resolveIdempotentShortCircuit runs the plain-bead pre-flight idempotency
// check and reports whether the sling is a settled no-op. When it returns true,
// result is populated for an early idempotent return; otherwise any bead-state
// warnings are appended to result and the sling proceeds. An explicit --on
// formula on a routed-but-unmoleculed root is not treated as idempotent, so the
// formula still attaches. If the molecule-attachment probe cannot complete, the
// fail-closed idempotent state is preserved and the probe failure is surfaced
// as a bead warning rather than silently flipping into a mutating attach path.
func resolveIdempotentShortCircuit(opts SlingOpts, a config.Agent, deps SlingDeps, querier BeadQuerier, result *SlingResult) (bool, error) {
	check := CheckBeadStateWithOptions(querier, opts.BeadOrFormula, a, deps, BeadCheckOptions{
		NoConvoy: opts.NoConvoy,
	})
	if check.Idempotent {
		decision, probeErr := onFormulaNeedsAttachment(opts, querier, deps)
		switch {
		case decision.Conflict != nil && decision.ConflictSourceUnassigned:
			// An unassigned source keeps the attach path's burn-and-attach
			// semantics: nobody is working the live attachment, so the new
			// formula replaces it (reported in AutoBurned).
			check.Idempotent = false
		case decision.Conflict != nil:
			// An assigned source: attaching would double up on work in
			// progress, so the request fails instead of being dropped.
			return false, decision.Conflict
		case probeErr != nil:
			// The attachment probe failed, so we cannot prove the routed bead
			// lacks a live molecule. Preserve the fail-closed idempotent result
			// instead of risking a duplicate attachment, and surface the probe
			// failure so it is not silently swallowed.
			result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf(
				"could not verify molecule attachment for %s; treating --on as an idempotent no-op: %v",
				opts.BeadOrFormula, probeErr))
		case decision.NeedsAttach:
			// The bead is routed to the target but carries no molecule — an
			// earlier plain sling routed it raw. Do not treat --on as an
			// idempotent no-op; fall through so the formula attaches.
			check.Idempotent = false
		case decision.SkippedForClaim:
			// Another worker already claimed this bead and no molecule is
			// attached. Idempotency is preserved deliberately (do not re-attach
			// onto in-progress work), but say so explicitly: without this
			// warning the CLI prints only the generic "already routed" message,
			// giving no signal that the requested --on formula was never
			// attached or that --force would override the skip.
			result.BeadWarnings = append(result.BeadWarnings, skippedForClaimWarning(opts, a, decision.Assignee))
		}
	}
	// --reassign clears the claim before routing (reopenForReassign), so the
	// bead is no longer claimed work and takes the ordinary formula path.
	// opts.Reassign, not shouldReopenForReassign, so a dry run previews what
	// the live run does.
	if check.RouteOnly && !opts.Reassign {
		// The target already claims the bead; only its route is stale. Re-stamp
		// the route without attaching a formula, under the same claim guard as
		// the idempotent path above.
		result.routeOnly = true
		if err := resolveRouteOnlyAttachment(opts, a, deps, querier, result); err != nil {
			return false, err
		}
	}
	if !check.Idempotent {
		result.BeadWarnings = append(result.BeadWarnings, check.Warnings...)
		return false, nil
	}
	result.Idempotent = true
	result.DryRun = opts.DryRun
	result.BeadID = opts.BeadOrFormula
	result.Method = "bead"
	// Honor --nudge even when the route is already in place. The bead is routed
	// to the target, but a warm pool slot may have missed its wake (its startup
	// nudge was swallowed, or work was routed after it went idle). Re-slinging
	// with --nudge must still deliver a wake; otherwise the idempotent
	// short-circuit silently drops it and the slot sits idle on work it never
	// began. The claim path is idempotent/CAS-safe, so a redundant nudge is
	// harmless. Suppressed for dry-run, which must not mutate or signal anything.
	if opts.Nudge && !opts.DryRun {
		result.NudgeAgent = &a
	}
	return true, nil
}

// resolveRouteOnlyAttachment applies the idempotent path's attachment guards
// to a route-only re-route. An assigned source carrying a live molecule for a
// different --on formula fails with that conflict rather than being silently
// re-routed; a failed attachment probe and a formula skipped for the claim are
// surfaced as bead warnings. A route-only bead is assigned by definition, so
// the unassigned burn-and-attach case does not apply.
func resolveRouteOnlyAttachment(opts SlingOpts, a config.Agent, deps SlingDeps, querier BeadQuerier, result *SlingResult) error {
	decision, probeErr := onFormulaNeedsAttachment(opts, querier, deps)
	switch {
	case decision.Conflict != nil && !decision.ConflictSourceUnassigned:
		return decision.Conflict
	case probeErr != nil:
		result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf(
			"could not verify molecule attachment for %s; re-routing without attaching a formula: %v",
			opts.BeadOrFormula, probeErr))
	case decision.SkippedForClaim:
		result.BeadWarnings = append(result.BeadWarnings, skippedForClaimWarning(opts, a, decision.Assignee))
	}
	return nil
}

// skippedForClaimWarning reports a formula attach skipped because assignee
// already claims the bead. opts.OnFormula is empty when the attach came from the
// target's default_sling_formula rather than an explicit --on, so fall back to
// naming that instead of rendering an empty flag value.
func skippedForClaimWarning(opts SlingOpts, a config.Agent, assignee string) string {
	skippedFormula := opts.OnFormula
	if skippedFormula == "" {
		skippedFormula = a.EffectiveDefaultSlingFormula()
	}
	return fmt.Sprintf(
		"bead %s is claimed by %s with no molecule attached; --on %s was skipped to avoid re-attaching onto in-progress work — rerun with --force to attach it anyway",
		opts.BeadOrFormula, assignee, skippedFormula)
}

// newTargetResult starts a result for opts.Target with the warnings that hold
// whatever the sling routes or launches: the target agent, the city or the
// target's rig is suspended, or the target's pool has max_active_sessions=0.
// --force suppresses all of them.
func newTargetResult(opts SlingOpts, deps SlingDeps) SlingResult {
	a := opts.Target
	result := SlingResult{Target: a.QualifiedName()}
	if opts.Force {
		return result
	}
	result.AgentSuspended = a.Suspended
	result.CitySuspended, result.SuspendedRig = targetScopeSuspension(fsys.OSFS{}, deps, a)
	result.PoolEmpty = agentutil.ScaleParamsFor(&a).Max == 0
	return result
}

// withTargetWarnings returns launched with the target and the target warnings
// of from, a result newTargetResult started. The agent and pool warnings name
// the target, so it travels with them.
func withTargetWarnings(launched, from SlingResult) SlingResult {
	launched.Target = from.Target
	launched.AgentSuspended = from.AgentSuspended
	launched.CitySuspended = from.CitySuspended
	launched.SuspendedRig = from.SuspendedRig
	launched.PoolEmpty = from.PoolEmpty
	return launched
}

// targetScopeSuspension reports whether the city is effectively suspended
// and, when the target agent belongs to a suspended rig, that rig's name. The
// rig is resolved by name or by path, as gc hook and gc session wake do. For
// each scope the runtime suspension state that gc suspend / gc rig suspend and
// their resume commands write wins over the authored suspended_on_start
// default, which also honors the deprecated suspended field. The pool
// reconciler spawns no workers in a suspended scope, so a bead routed into one
// stalls silently. An empty CityPath skips the disk read (Load would otherwise
// resolve a cwd-relative .gc/runtime file). A state read or parse error is
// traced and degrades to the zero State: sling warns about suspension but
// never fails a route because of it. Like the API's city predicate, it does
// not honor the GC_SUSPENDED=1 override cmd/gc's effectiveCitySuspended
// checks first: that variable suspends only the process whose environment
// sets it, and the sling caller's environment does not say whether the
// controller spawns workers.
func targetScopeSuspension(fs fsys.FS, deps SlingDeps, a config.Agent) (city bool, rig string) {
	if deps.Cfg == nil {
		return false, ""
	}
	var st suspensionstate.State
	if deps.CityPath != "" {
		loaded, err := suspensionstate.Load(fs, deps.CityPath)
		if err != nil {
			depsTracef(deps, "sling suspension check: loading suspension state for %s: %v", deps.CityPath, err)
		} else {
			st = loaded
		}
	}
	city = suspensionstate.EffectiveCitySuspended(st, deps.Cfg.Workspace.EffectiveSuspendedOnStart())
	rigName := workdirutil.ConfiguredRigName(deps.CityPath, a, deps.Cfg.Rigs)
	if rigName == "" {
		return city, ""
	}
	for _, r := range deps.Cfg.Rigs {
		if r.Name == rigName && suspensionstate.EffectiveRigSuspended(st, r.Name, r.EffectiveSuspendedOnStart()) {
			return city, r.Name
		}
	}
	return city, ""
}

func shouldValidateExistingBead(opts SlingOpts) bool {
	if opts.IsFormula || (opts.DryRun && opts.InlineText) {
		return false
	}
	return !opts.Force || usesFormulaBackedRoute(opts)
}

func usesFormulaBackedRoute(opts SlingOpts) bool {
	return opts.OnFormula != "" || (!opts.NoFormula && opts.Target.EffectiveDefaultSlingFormula() != "")
}

func shouldCheckDepCycle(opts SlingOpts) bool {
	// Only meaningful for plain-bead slinging where a bead ID is known.
	// Formula slinging creates new molecules whose deps aren't bead-graph deps.
	// Force and dry-run bypass cycle detection intentionally.
	return !opts.IsFormula && opts.OnFormula == "" && !opts.Force && !opts.DryRun && !opts.InlineText
}

func shouldGuardCrossRig(opts SlingOpts) bool {
	return !opts.IsFormula && !opts.Force && !opts.DryRun
}

// crossRigRefusal is CrossRigRouteError with ForceRefused set when the same
// sling with --force would stop at the cross-store check instead, so the
// refusal only offers --force where it routes the bead.
func crossRigRefusal(opts SlingOpts, deps SlingDeps, beadID string, a config.Agent) *CrossRigError {
	err := CrossRigRouteError(beadID, a, deps.Cfg)
	if err == nil {
		return nil
	}
	err.ForceRefused = shouldValidateBuiltInRouteStoreReachable(opts, deps) &&
		validateBuiltInRouteStoreReachable(deps, beadID, a) != nil
	return err
}

func shouldCheckBeadState(opts SlingOpts) bool {
	return !opts.IsFormula && !opts.Force && (!opts.DryRun || !opts.InlineText)
}

// attachmentDecision is the result of onFormulaNeedsAttachment: whether an
// --on formula attach should proceed on an otherwise-idempotent routed bead,
// and, when it should not, why -- so the caller can distinguish "nothing to
// do" (a molecule is already attached) from "skipped because another worker
// owns this bead" (SkippedForClaim), which needs its own warning rather than
// silently folding into the generic idempotent no-op.
type attachmentDecision struct {
	NeedsAttach bool
	// SkippedForClaim is true when the bead has no molecule but is already
	// claimed (Assignee set), so the attach was intentionally skipped rather
	// than performed. Only meaningful when NeedsAttach is false.
	SkippedForClaim bool
	// Assignee is the claiming identity when SkippedForClaim is true.
	Assignee string
	// Conflict is set when an explicit --on names a formula other than the
	// one the bead's live attachment was poured from. The sling must not read
	// as an idempotent no-op: an unassigned source (ConflictSourceUnassigned)
	// falls through to the attach path, which burns the stale attachment and
	// attaches the new formula; an assigned one fails with it.
	Conflict                 *MoleculeAttachedError
	ConflictSourceUnassigned bool
}

// conflictingOnFormulaAttachment reports a live attachment that an explicit
// --on formula would collide with: one whose recorded formula differs from the
// requested one. An attachment that records no formula, or a sling that only
// implies its formula through default_sling_formula, never conflicts here. The
// requested name is compared as the resolver reads it, without a file
// extension, so the same formula spelled "<name>.toml" is the same request.
//
// Only a legacy molecule/wisp attachment conflicts here. A live graph.v2
// workflow attachment keeps its own guard on the graph path (the
// source-workflow lock and its ConflictError), unchanged.
func conflictingOnFormulaAttachment(opts SlingOpts, live beads.Bead) *MoleculeAttachedError {
	requested := formula.TrimFormulaExt(strings.TrimSpace(opts.OnFormula))
	if requested == "" || IsWorkflowAttachment(live) {
		return nil
	}
	attached := strings.TrimSpace(live.Metadata[beadmeta.FormulaNameMetadataKey])
	if attached == "" {
		attached = strings.TrimSpace(live.Ref)
	}
	if attached == "" || attached == requested {
		return nil
	}
	return &MoleculeAttachedError{BeadID: opts.BeadOrFormula, Label: AttachmentLabel(live), AttachmentID: live.ID}
}

// onFormulaNeedsAttachment reports whether this is an --on sling whose target
// bead the caller has already determined reads Idempotent (gc.routed_to ==
// target, or pool-labeled) but that has no attached molecule yet. The
// routed-idempotency check treats such a bead as a done no-op, but a bead can be
// routed raw by an earlier plain sling; a later `--on <formula>` must still
// attach the formula, or the repair root sits routed-but-unfanned. When a
// molecule is already attached, --on stays idempotent (skip), and re-attach is
// handled by the attachment path (checkNoMoleculeChildren errors on a live
// molecule; a stale one is burned).
//
// The returned error is non-nil only when the molecule-attachment probe could
// not complete. In that case the result is (attachmentDecision{}, err): the
// caller cannot prove the bead is unmoleculed, so it must preserve the
// fail-closed idempotent state rather than clear it and risk minting a
// duplicate attachment.
func onFormulaNeedsAttachment(opts SlingOpts, querier BeadQuerier, deps SlingDeps) (attachmentDecision, error) {
	// Both formula-backed routes reach the same attach path, so the
	// routed-raw override has to apply to a target's default_sling_formula
	// as well as an explicit --on.
	if !usesFormulaBackedRoute(opts) {
		return attachmentDecision{}, nil
	}
	live, err := findBlockingAttachment(querier, opts.BeadOrFormula, deps.attachmentScope())
	if live != nil {
		// Re-slinging the formula that is already attached is the idempotent
		// retry. An explicit --on naming a DIFFERENT formula is a request the
		// idempotent no-op would silently drop; report the live attachment
		// instead, as the attach path does for an assigned source.
		if conflict := conflictingOnFormulaAttachment(opts, live.Bead); conflict != nil {
			unassigned := false
			if src, ok := BeadFromGetters(opts.BeadOrFormula, querier, deps.Store); ok {
				unassigned = strings.TrimSpace(src.Assignee) == ""
			}
			return attachmentDecision{Conflict: conflict, ConflictSourceUnassigned: unassigned}, nil
		}
		return attachmentDecision{}, nil
	}
	if err != nil {
		return attachmentDecision{}, err
	}
	// No molecule attached. Only override idempotency for an UNCLAIMED bead — the
	// routed-raw footgun (gc.routed_to set, no assignee, no molecule). If a worker
	// has already claimed it (assignee set), leave it idempotent rather than
	// re-attaching a formula onto work in progress -- but report the claim so the
	// caller can warn that the attach was skipped, distinctly from "already done".
	bead, ok := BeadFromGetters(opts.BeadOrFormula, querier, deps.Store)
	if !ok {
		return attachmentDecision{}, nil
	}
	assignee := strings.TrimSpace(bead.Assignee)
	if assignee == "" {
		return attachmentDecision{NeedsAttach: true}, nil
	}
	return attachmentDecision{SkippedForClaim: true, Assignee: assignee}, nil
}

func shouldValidateBuiltInRouteStoreReachable(opts SlingOpts, deps SlingDeps) bool {
	return deps.Router != nil && !opts.IsFormula
}

// shouldReopenForReassign reports whether the pre-flight reassign reopen should
// run. Reassign reopens opts.BeadOrFormula, so it is only meaningful when that
// value is a real bead ID: a plain-bead route or an --on-formula attach, both
// !IsFormula. A standalone formula launch sets BeadOrFormula to the formula
// NAME, so reopening it would clear/reopen an unrelated bead that happens to
// share the name, or fail the launch on a formula-name store lookup — hence the
// !IsFormula guard, mirroring the auto-convoy block. Dry-run never mutates.
func shouldReopenForReassign(opts SlingOpts) bool {
	return opts.Reassign && !opts.IsFormula && !opts.DryRun
}

func validateExistingBead(beadID string, deps SlingDeps) error {
	querier := deps.ValidationQuerier
	if querier == nil && deps.Store != (beads.WorkStore{}) {
		querier = deps.Store
	}
	return validateExistingBeadInQuerier(beadID, deps.StoreRef, querier)
}

func validateExistingBeadInQuerier(beadID, storeRef string, querier BeadQuerier) error {
	storeRef = strings.TrimSpace(storeRef)
	if storeRef == "" {
		storeRef = "local"
	}
	if querier == nil {
		return &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: errors.New("store not configured")}
	}
	exists, err := probeBeadInQuerier(querier, beadID)
	if err != nil {
		return &BeadLookupError{BeadID: beadID, StoreRef: storeRef, Err: err}
	}
	if exists {
		return nil
	}
	return &MissingBeadError{BeadID: beadID, StoreRef: storeRef}
}

// slingFormula handles the --formula dispatch path.
func slingFormula(opts SlingOpts, deps SlingDeps) (SlingResult, error) {
	a := opts.Target
	method := "formula"
	searchPaths := SlingFormulaSearchPaths(deps, a)
	inv, isGraph, err := prepareGraphV2FormulaInvocation(context.Background(), opts.BeadOrFormula, "", opts, deps, a)
	if err != nil {
		return SlingResult{Target: a.QualifiedName()}, fmt.Errorf("instantiating formula %q: %w", opts.BeadOrFormula, err)
	}
	formulaVars := BuildSlingFormulaVars(opts.BeadOrFormula, "", opts.Vars, a, deps)
	if isGraph {
		formulaVars = inv.Vars
	}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(context.Background(), opts.BeadOrFormula, searchPaths, formulaVars)
	if err != nil {
		return SlingResult{Target: a.QualifiedName()}, fmt.Errorf("instantiating formula %q: %w", opts.BeadOrFormula, err)
	}
	if a.SupportsMultipleSessions() && !formula.RecipeHasReadySurface(recipe) {
		return SlingResult{Target: a.QualifiedName(), FormulaName: opts.BeadOrFormula, Deprecations: inv.Deprecations}, fmt.Errorf("formula %q root is a molecule container, not Ready-visible work; scale-from-zero pools will not wake for this wisp. Convert the formula to phase=\"vapor\"/root-only or formulas v2 before routing it to a pool", opts.BeadOrFormula)
	}
	// Compile-once (S14): the recipe compiled above for the ready-surface check
	// is the same one instantiated here — no redundant disk compile, and the
	// isGraph/routing decision cannot drift from what is materialized.
	mResult, err := InstantiateCompiledSlingFormula(context.Background(), recipe, opts.BeadOrFormula, molecule.Options{
		Title:        opts.Title,
		Vars:         formulaVars,
		RootMetadata: opts.rootMetadata(),
	}, "", opts.ScopeKind, opts.ScopeRef, a, deps, opts.Force)
	if err != nil {
		return SlingResult{Target: a.QualifiedName()}, fmt.Errorf("instantiating formula %q: %w", opts.BeadOrFormula, err)
	}
	// The root lives in the store that minted it: the graph store for a
	// graph-class recipe, which on a city whose graph class is relocated to a
	// [storage] binding is not the work store (#6054), and the work store for
	// a v1 poured one (moleculeTargetFor). Every read and stamp of the root
	// goes there.
	rootStore := deps.moleculeTargetFor(recipe)
	if mResult.GraphWorkflow || IsGraphWorkflowAttachment(rootStore, mResult.RootID) {
		// A standalone --formula launch has no work bead, so no merge shape.
		wfResult, wfErr := doStartGraphWorkflow(mResult.RootID, "", "", "", a, method, deps)
		wfResult.FormulaName = opts.BeadOrFormula
		wfResult.Deprecations = append(wfResult.Deprecations, inv.Deprecations...)
		return wfResult, wfErr
	}
	result := SlingResult{Target: a.QualifiedName(), FormulaName: opts.BeadOrFormula, Deprecations: inv.Deprecations}
	if hint := rootOnlyVaporPourHint(opts.BeadOrFormula, recipe); hint != "" {
		result.BeadWarnings = append(result.BeadWarnings, hint)
	}
	return finalizeInStore(opts, deps, rootStore, mResult.RootID, method, result)
}

// rootOnlyVaporPourHint returns a sling-time diagnostic when a formula compiled
// to a root-only wisp specifically because it is a vapor formula without
// pour = true (cause (a) of the compile.go rootOnly rule). It deliberately stays
// silent for the genuinely step-less formula (cause (b), len(steps) == 0): there
// is no pour override to suggest there, so conflating the two would mislead. The
// hint surfaces via SlingResult.BeadWarnings; it changes neither routing nor the
// materialized wisp.
func rootOnlyVaporPourHint(formulaName string, recipe *formula.Recipe) string {
	if recipe == nil || !recipe.RootOnly || recipe.Pour || recipe.Phase != "vapor" {
		return ""
	}
	return fmt.Sprintf("note: %q is a vapor formula without `pour = true`; only the root step was materialized. Add `pour = true` for eager child-step expansion (see internal/formula/compile.go rootOnly rule).", formulaName)
}

// slingOnFormula handles the --on formula attachment path.
func slingOnFormula(opts SlingOpts, deps SlingDeps, querier BeadQuerier, beadID string, result SlingResult) (SlingResult, error) {
	result, err := attachFormulaToBead(opts, deps, querier, beadID, opts.OnFormula, "on-formula", "formula", false, result)
	if err == nil {
		if hint := attachedBeadInstructionsDroppedHint(querier, beadID, opts.Vars); hint != "" {
			result.BeadWarnings = append(result.BeadWarnings, hint)
		}
	}
	return result, err
}

// attachedBeadInstructionsDroppedHint returns a sling-time diagnostic when
// --on/default-formula attaches a formula to an existing bead whose own
// description carries real instructions and no route into the formula's
// rendered context is available for it. The formula wisp root's own
// description is always the FORMULA's own boilerplate
// (internal/formula/compile.go rootDesc), never the target bead's text.
// Two routes carry it in instead: the caller-supplied
// context_path/requirements_path (#3681), and the legacy sling path's
// auto-stamped `gc.var.issue`, which every route-table step template
// resolves and re-fetches via `bd show` (Route B, added 2026-08-02). The
// hint only fires when neither route is live — in practice, only when the
// caller explicitly voids `issue=`, since BuildSlingFormulaVars stamps it
// automatically otherwise. It changes neither routing nor the materialized
// wisp.
func attachedBeadInstructionsDroppedHint(querier BeadQuerier, beadID string, userVars []string) string {
	if querier == nil || beadID == "" {
		return ""
	}
	// BuildSlingFormulaVars auto-stamps gc.var.issue = beadID whenever
	// beadID != "", unless the caller explicitly overrides it — so assume
	// Route B is live unless userVars says otherwise.
	issueVarCarriesBead := true
	for _, v := range userVars {
		key, value, ok := strings.Cut(v, "=")
		if !ok {
			continue
		}
		switch key {
		case "context_path", "requirements_path":
			return ""
		case "issue":
			issueVarCarriesBead = value != ""
		}
	}
	if issueVarCarriesBead {
		return ""
	}
	bead, err := querier.Get(beadID)
	if err != nil || strings.TrimSpace(bead.Description) == "" {
		return ""
	}
	return fmt.Sprintf("note: bead %s's description is not carried into the formula's rendered context — pass --var context_path=<dir> or --var requirements_path=<doc> to include your instructions, or the formula's brainstorm will not see them.", beadID)
}

// slingDefaultFormula handles the default formula attachment path.
func slingDefaultFormula(opts SlingOpts, deps SlingDeps, querier BeadQuerier, beadID string, result SlingResult) (SlingResult, error) {
	result, err := attachFormulaToBead(opts, deps, querier, beadID, opts.Target.EffectiveDefaultSlingFormula(), "default-on-formula", "default formula", true, result)
	if err == nil {
		if hint := attachedBeadInstructionsDroppedHint(querier, beadID, opts.Vars); hint != "" {
			result.BeadWarnings = append(result.BeadWarnings, hint)
		}
	}
	return result, err
}

// undeliverableHandoffWarning reports a plain-route fallback that strands the
// bead: routed to the target, but still claimed by a third party with no
// molecule to drive it (gm-2kyaqy). Identity matches the routing write
// (agentutil.RoutedToIdentity), so a pool target compares against its pool
// name and a claim by one of its own sessions (assigneeIsOwnPoolSession) is not
// undeliverable -- the same carve-out CheckBeadState already makes. Returns
// false when the bead is unassigned, unreadable, or already held by the
// target, since none of those strand the hand-off.
func undeliverableHandoffWarning(querier BeadQuerier, deps SlingDeps, beadID string, a config.Agent, molErr *MoleculeAttachedError) (string, bool) {
	holder, ok := BeadFromGetters(beadID, querier, deps.Store)
	if !ok || holder.Assignee == "" {
		return "", false
	}
	target := agentutil.RoutedToIdentity(&a)
	claimedByOwnPoolSession := agentutil.IsMultiSessionAgent(&a) && assigneeIsOwnPoolSession(holder.Assignee, target, deps.Sessions)
	if holder.Assignee == target || claimedByOwnPoolSession {
		return "", false
	}
	return fmt.Sprintf("bead %s is still assigned to %q and undeliverable to %s: will not be picked up while %s %s remains attached",
		beadID, holder.Assignee, target, molErr.Label, molErr.AttachmentID), true
}

// attachFormulaToBead runs the shared formula-attachment pipeline for both the
// --on-formula and default-formula paths: prepare the graph invocation,
// validate runtime vars, then either drive the graph-v2 branch
// (lock -> snapshot -> instantiate -> start -> rollback) or the legacy branch
// (check attachments -> instantiate -> set molecule_id -> finalize). The
// caller supplies the formula name, the sling method, and the error-label
// prefix ("formula" vs "default formula"); graph-vs-legacy behavior is
// byte-identical across both entry points.
//
// fallbackToPlainOnMoleculeConflict governs the legacy branch's reaction to a
// *MoleculeAttachedError from checkNoMoleculeChildren: an explicit --on
// request (slingOnFormula) passes false and always hard-fails on a
// pre-existing attachment, but an implicit default_sling_formula
// (slingDefaultFormula) passes true, since the caller never actually asked
// for a formula attach -- an unrelated live molecule/wisp should not block a
// bare route, so that one specific error class falls back to plain bead
// routing instead. Any other error (a live graph.v2 workflow conflict, or a
// metadata-clear failure) keeps hard-failing regardless of this flag.
func attachFormulaToBead(opts SlingOpts, deps SlingDeps, querier BeadQuerier, beadID, formulaName, method, errLabel string, fallbackToPlainOnMoleculeConflict bool, result SlingResult) (SlingResult, error) {
	a := opts.Target
	formulaVars := BuildSlingFormulaVars(formulaName, beadID, opts.Vars, a, deps)
	searchPaths := SlingFormulaSearchPaths(deps, a)
	graphInv, isGraph, err := prepareGraphV2FormulaInvocation(context.Background(), formulaName, beadID, opts, deps, a)
	if err != nil {
		return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
	}
	if isGraph {
		formulaVars = graphInv.Vars
		result.Deprecations = append(result.Deprecations, graphInv.Deprecations...)
		if err := validateSlingFormulaRuntimeVars(context.Background(), formulaName, searchPaths, molecule.Options{
			Title: opts.Title,
			Vars:  formulaVars,
		}); err != nil {
			graphv2.CloseSyntheticInputConvoy(deps.Store, graphInv.InputConvoy, beadID)
			return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
		}
		var fellBackToPlainRoute bool
		lockedResult, lockedErr := withGraphV2SourceWorkflowLock(context.Background(), deps, beadID, func() (SlingResult, error) {
			if err := checkNoMoleculeChildren(querier, beadID, deps.attachmentScope(), &result, true); err != nil {
				var molErr *MoleculeAttachedError
				if fallbackToPlainOnMoleculeConflict && errors.As(err, &molErr) {
					// Mirrors the legacy branch's fallback below: the caller
					// never asked for this formula attach -- it was only
					// implied by the target's default_sling_formula config --
					// so an unrelated live molecule/wisp is not a reason to
					// block the sling. Warn and route as a plain bead instead.
					// fellBackToPlainRoute keeps the synthetic input convoy
					// cleanup (after this lock releases) firing on this
					// success path too, since prepareGraphV2FormulaInvocation
					// already minted that convoy before this check ran.
					result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf("skipped attaching %s %q on %s: %v; routed as a plain bead instead", errLabel, formulaName, beadID, molErr))
					// Same stranded state as the legacy branch: routed to the
					// target, still claimed by a third party, no molecule to
					// drive it. Warn identically so the two branches stay at
					// parity (gm-2kyaqy).
					if w, ok := undeliverableHandoffWarning(querier, deps, beadID, a, molErr); ok {
						result.BeadWarnings = append(result.BeadWarnings, w)
					}
					fellBackToPlainRoute = true
					return finalize(opts, deps, beadID, "bead", result)
				}
				return result, fmt.Errorf("%w", err)
			}
			if err := checkLegacySourceWorkflowConflict(deps, beadID, formulaName, opts.Force); err != nil {
				return result, fmt.Errorf("%w", err)
			}
			// The replaced root is a graph.v2 workflow root, and every root
			// this sling can find here was BORN through deps.GraphStore
			// (InstantiateSlingFormula). Looking it up through deps.Store on a
			// city that relocates graph asks the work ledger about a bead it
			// never held: --force then finds nothing to replace and launches a
			// second live root beside the first, and the rollback below has no
			// snapshot to restore. Identity to deps.Store wherever graph is not
			// relocated, so a single-store sling is byte-identical.
			replacedSnapshot, err := snapshotGraphV2ReplacementRoot(deps.GraphStore, formulaName, formulaVars, opts.ScopeKind, opts.ScopeRef, opts.Force)
			if err != nil {
				return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
			}
			mResult, err := InstantiateSlingFormula(context.Background(), formulaName, searchPaths, molecule.Options{
				Title:            opts.Title,
				Vars:             formulaVars,
				RootMetadata:     opts.rootMetadata(),
				PriorityOverride: BeadPriorityOverride(deps.Store, graphInv.InputConvoy),
			}, "", opts.ScopeKind, opts.ScopeRef, a, deps, opts.Force)
			if err != nil {
				return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
			}
			wfResult, wfErr := doStartGraphWorkflow(mResult.RootID, "", beadID, SlingMergeStrategy(opts.Merge, beadID, deps, a), a, method, deps)
			wfResult.FormulaName = formulaName
			if wfErr != nil {
				// Same store the snapshot was taken from and the replacement
				// root was created in: a rollback that closed the replacement
				// through a store that does not hold it would leave the failed
				// launch live and restore nothing.
				if rollbackErr := rollbackGraphV2ReplacementLaunch(deps.GraphStore, mResult.RootID, replacedSnapshot); rollbackErr != nil {
					return wfResult, errors.Join(wfErr, rollbackErr)
				}
				return wfResult, wfErr
			}
			// The convoy-first branch deliberately passes an empty
			// sourceBeadID (the source is tracked through the input convoy,
			// not gc.source_bead_id), so doStartGraphWorkflow's own restamp
			// never covers it. Stamp the work bead here instead.
			restampWorkBeadRouting(deps, beadID, a, &wfResult)
			return wfResult, wfErr
		})
		if lockedErr != nil || fellBackToPlainRoute {
			// The pour failed after minting its synthetic input convoy
			// (children-conflict, snapshot, instantiate, or start failure —
			// the started-workflow path returns nil error), or it fell back
			// to plain routing on an unrelated molecule/wisp conflict (also
			// nil error). Either way the convoy was never handed to a live
			// graph workflow, so close it here — otherwise it leaks as an
			// open, claim-attracting convoy.
			graphv2.CloseSyntheticInputConvoy(deps.Store, graphInv.InputConvoy, beadID)
		}
		return lockedResult, lockedErr
	}
	if err := validateSlingFormulaRuntimeVars(context.Background(), formulaName, searchPaths, molecule.Options{
		Title: opts.Title,
		Vars:  formulaVars,
	}); err != nil {
		return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
	}
	// The graph path returned above, so this is the legacy (non-graph) region:
	// isGraph is always false here, so the former `isGraph && opts.Force`
	// live-workflow allowance could never fire. Attachments are always checked
	// with checkNoMoleculeChildren on this path.
	if err := checkNoMoleculeChildren(querier, beadID, deps.attachmentScope(), &result, false); err != nil {
		var molErr *MoleculeAttachedError
		if fallbackToPlainOnMoleculeConflict && errors.As(err, &molErr) {
			// The caller never asked for this formula attach -- it was only
			// implied by the target's default_sling_formula config -- so an
			// unrelated live molecule/wisp is not a reason to block the
			// sling. Warn and route as a plain bead instead, so gc.routed_to
			// still gets set. A workflow conflict or metadata-clear error is
			// not this specific error class and keeps hard-failing above.
			result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf("skipped attaching %s %q on %s: %v; routed as a plain bead instead", errLabel, formulaName, beadID, molErr))
			// The fallback above only warns about the molecule conflict. If the
			// bead is also still assigned to someone other than this sling's
			// target, plain routing sets gc.routed_to but nothing the target
			// queries (bd ready, a wisp) can ever reach it: the hand-off is
			// undeliverable, not merely downgraded. Surface that distinctly
			// (gm-2kyaqy) instead of reporting unqualified success.
			if w, ok := undeliverableHandoffWarning(querier, deps, beadID, a, molErr); ok {
				result.BeadWarnings = append(result.BeadWarnings, w)
			}
			return finalize(opts, deps, beadID, "bead", result)
		}
		return result, fmt.Errorf("%w", err)
	}
	run := func() (SlingResult, error) {
		mResult, err := InstantiateSlingFormula(context.Background(), formulaName, SlingFormulaSearchPaths(deps, a), molecule.Options{
			Title:            opts.Title,
			Vars:             formulaVars,
			RootMetadata:     opts.rootMetadata(),
			PriorityOverride: BeadPriorityOverride(querier, beadID),
		}, beadID, opts.ScopeKind, opts.ScopeRef, a, deps)
		if err != nil {
			return result, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
		}
		wispRootID := mResult.RootID
		if mResult.GraphWorkflow || graphWorkflowAttachmentInGraphStore(deps.GraphStore, wispRootID) {
			wfResult, wfErr := doStartGraphWorkflow(mResult.RootID, beadID, beadID, SlingMergeStrategy(opts.Merge, beadID, deps, a), a, method, deps)
			wfResult.FormulaName = formulaName
			return wfResult, wfErr
		}
		if err := deps.Store.SetMetadata(beadID, beadmeta.MoleculeIDMetadataKey, wispRootID); err != nil {
			result.MetadataErrors = append(result.MetadataErrors,
				fmt.Sprintf("setting molecule_id on %s: %v", beadID, err))
		}
		result.WispRootID = wispRootID
		result.FormulaName = formulaName
		// Route the SOURCE bead, not wispRootID. An attached wisp (--on
		// <formula> or default formula) is driven through its source bead: the
		// source carries gc.routed_to + molecule_id and is the claimable unit
		// of work, while the wisp root is deliberately left unrouted (and, when
		// root-only, privatized out of Ready() by privatizeAttachedRootOnlyWisp).
		// ApplyGraphRouting likewise stamps no routing on an attached recipe
		// (graphroute: sourceBeadID != "" early-return). This is the
		// intentional counterpart to slingFormula, which routes the standalone
		// wisp root. Do not "fix" this to wispRootID — it would orphan the
		// work. See gastownhall/gascity#2848 and TestOnFormulaAttachesAndRoutes.
		return finalize(opts, deps, beadID, method, result)
	}
	runGraph := func() (pendingSourceWorkflowLaunch, error) {
		mResult, err := InstantiateSlingFormula(context.Background(), formulaName, SlingFormulaSearchPaths(deps, a), molecule.Options{
			Title:            opts.Title,
			Vars:             formulaVars,
			RootMetadata:     opts.rootMetadata(),
			PriorityOverride: BeadPriorityOverride(querier, beadID),
		}, beadID, opts.ScopeKind, opts.ScopeRef, a, deps)
		if err != nil {
			return pendingSourceWorkflowLaunch{}, fmt.Errorf("instantiating %s %q on %s: %w", errLabel, formulaName, beadID, err)
		}
		return pendingGraphWorkflowLaunch(mResult.RootID, beadID, beadID, SlingMergeStrategy(opts.Merge, beadID, deps, a), a, method, formulaName, deps), nil
	}
	if !isGraph {
		return run()
	}
	return withSourceWorkflowLaunchLock(context.Background(), deps, beadID, opts.Force, runGraph)
}

// slingPlainBead handles plain bead routing (no formula).
func slingPlainBead(opts SlingOpts, deps SlingDeps, beadID string, result SlingResult) (SlingResult, error) {
	return finalize(opts, deps, beadID, "bead", result)
}

// finalize executes the sling command, records telemetry, sets merge
// metadata, creates auto-convoy, pokes the controller, and signals nudge.
func finalize(opts SlingOpts, deps SlingDeps, beadID, method string, result SlingResult) (SlingResult, error) {
	return finalizeInStore(opts, deps, beads.WorkMolecule(deps.Store), beadID, method, result)
}

// finalizeInStore is finalize for a bead held by beadStore rather than by
// deps.Store: the routing stamp and the merge-strategy stamp go to the store
// that holds the bead. Auto-convoy bookkeeping stays in deps.Store, the work
// store convoys live in.
func finalizeInStore(opts SlingOpts, deps SlingDeps, beadStore beads.MoleculeTarget, beadID, method string, result SlingResult) (SlingResult, error) {
	a := opts.Target

	// Execute routing -- prefer typed Router, fall back to shell Runner.
	var bead beads.Bead
	var readErr error
	// writer is beadStore's writer, nil when no store holds the bead: an
	// absent target boxed into the interface would be non-nil.
	var writer beads.Writer
	if !beadStore.Absent() {
		writer = beadStore
	}
	if writer != nil && strings.TrimSpace(beadID) != "" {
		if got, err := beadStore.Get(beadID); err == nil {
			bead = got
		} else {
			readErr = err
		}
	}
	// Record who launched this before routing, whichever router routes it:
	// once routed the bead is claimable, and a claim must never see it
	// unattributed.
	if opts.Initiator != "" {
		warning, err := recordInitiatorBeforeRoute(opts, writer, beadID, bead, readErr)
		if err != nil {
			telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, err)
			return result, err
		}
		if warning != "" {
			result.MetadataErrors = append(result.MetadataErrors, warning)
		}
	}
	slingEnv := ResolveSlingEnvForBead(a, deps, bead)
	rigDir := SlingDirForBead(deps.Cfg, deps.CityPath, beadID)
	if deps.Router != nil {
		if err := validateBuiltInRouteStoreReachable(deps, beadID, a); err != nil {
			telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, err)
			return result, fmt.Errorf("%w", err)
		}
		req := RouteRequest{
			BeadID:  beadID,
			Target:  agentutil.RoutedToIdentity(&a),
			WorkDir: rigDir,
			Env:     slingEnv,
			Force:   opts.Force,
			Store:   beadStore,
		}
		if err := deps.Router.Route(context.Background(), req); err != nil {
			telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, err)
			return result, fmt.Errorf("%w", err)
		}
	} else {
		if err := CheckSlingQueryBeadID(beadID); err != nil {
			telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, err)
			return result, err
		}
		slingCmd, slingWarn := BuildSlingCommandForAgent("sling_query", a.EffectiveSlingQuery(), beadID, deps.CityPath, deps.CityName, a, deps.Cfg.Rigs)
		if slingWarn != "" {
			depsTracef(deps, "sling-core: %s", slingWarn)
		}
		if _, err := deps.Runner(rigDir, slingCmd, slingEnv); err != nil {
			telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, err)
			return result, fmt.Errorf("%w", err)
		}
	}
	telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, nil)
	clearGraphTakeoverRoute(deps, bead, &result)

	// Merge strategy metadata. With no --merge flag this falls back to the
	// rig's configured default, so a bare sling on a rig that delivers through
	// a pull request records "mr" instead of leaving the bead unstamped for the
	// refinery to read as "direct".
	if writer != nil {
		if strategy := SlingMergeStrategy(opts.Merge, beadID, deps, a); strategy != "" {
			if err := writer.SetMetadata(beadID, beadmeta.MergeStrategyMetadataKey, strategy); err != nil {
				result.MetadataErrors = append(result.MetadataErrors,
					fmt.Sprintf("setting merge strategy: %v", err))
			}
		}
	}

	// Auto-convoy.
	if !opts.NoConvoy && !opts.IsFormula && deps.Store != (beads.WorkStore{}) {
		createAutoConvoy := true
		exists, err := ProbeBeadInStore(deps.Store, beadID)
		if err != nil {
			result.MetadataErrors = append(result.MetadataErrors,
				fmt.Sprintf("checking bead before auto-convoy: %v", err))
			createAutoConvoy = false
		} else if !exists {
			if opts.Force {
				result.MetadataErrors = append(result.MetadataErrors,
					fmt.Sprintf("forced dispatch skipped missing-bead validation for %s; no local auto-convoy created", beadID))
			} else {
				result.MetadataErrors = append(result.MetadataErrors,
					fmt.Sprintf("skipping auto-convoy: bead %s is not present in the local store", beadID))
			}
			createAutoConvoy = false
		}
		if createAutoConvoy {
			// Re-slinging a bead that still has a live root reuses that root
			// instead of minting a second one. A bounced bead comes back with
			// its routing metadata and assignee cleared (submit-and-exit, then
			// the refinery's reject-to-pool), so CheckBeadStateWithOptions no
			// longer reads it as routed and the duplicate-convoy guard in
			// resolveConvoyRecovery never runs. The mint site is the one place
			// every dispatch path passes through, so the reuse belongs here.
			//
			// The extra roots were never orphans — the drain closes them all
			// together when the tracked bead goes terminal — but each one
			// double-counts a single piece of in-flight work on the ready
			// board until then (ga-qar0).
			//
			// Reuse is scoped to roots this dispatch path minted — the
			// AutoConvoyRootTitle set. A user convoy (gc convoy create), a
			// drain unit convoy or a graph.v2 input convoy can track the same
			// bead with the same unowned, unlabeled shape; adopting one as a
			// dispatch root, or reaping it as a duplicate, would take over a
			// convoy that is not ours.
			//
			// Reuse is scoped further to roots of the same ownership shape:
			// the "owned" label suppresses convoy autoclose, so adopting a
			// root that disagrees with this dispatch would silently change the
			// lifecycle the caller asked for.
			//
			// Reuse alone only holds the line at one root; it cannot converge
			// a bead that already carries several, because every re-sling
			// picks the same first root and leaves the rest untouched. So the
			// re-sling also reaps the predecessors it superseded (ga-5jnq).
			// Owned roots are exempt — their lifecycle is the caller's.
			if live, err := liveAutoConvoyRoots(deps.Store, beadID); err != nil {
				// Unlike the recovery check (#2987), a lookup failure here
				// falls through to minting. The costs are asymmetric at this
				// site: a duplicate root is a cosmetic over-count that drains
				// itself, while skipping the mint can leave the bead with no
				// convoy at all, which breaks the dispatch that depends on it.
				result.MetadataErrors = append(result.MetadataErrors,
					fmt.Sprintf("checking for reusable auto-convoy: %v", err))
			} else {
				matching := make([]beads.Bead, 0, len(live))
				for _, root := range live {
					if slices.Contains(root.Labels, "owned") == opts.Owned {
						matching = append(matching, root)
					}
				}
				if len(matching) > 0 {
					result.ConvoyID = matching[0].ID
					createAutoConvoy = false
					if !opts.Owned {
						result.MetadataErrors = append(result.MetadataErrors,
							reapSupersededConvoyRoots(deps.Store, matching[1:], matching[0].ID)...)
					}
				}
			}
		}
		if createAutoConvoy {
			var convoyLabels []string
			if opts.Owned {
				convoyLabels = []string{"owned"}
			}
			convoy, err := deps.Store.Create(beads.Bead{
				Title:  AutoConvoyRootTitle(beadID),
				Type:   "convoy",
				Labels: convoyLabels,
			})
			if err != nil {
				result.MetadataErrors = append(result.MetadataErrors,
					fmt.Sprintf("creating auto-convoy: %v", err))
			} else {
				// Use a "tracks" dep (convoy → bead) instead of parent-child
				// so the bead's existing parent (e.g. its epic) is preserved.
				// bd update --parent evicts any prior parent-child edge; the
				// tracks dep is additive and does not disturb the epic
				// rollup.
				if err := convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: deps.Store}, convoy.ID, beadID); err != nil {
					// The convoy was minted for this sling and tracks nothing;
					// leaving it open would strand a claim-attracting bead
					// every time linking fails here (mirrors the graph.v2
					// fix in CreateSingleItemInputConvoy, #4788). Best-effort
					// close: the tracking error is already recorded above
					// and sling itself still succeeds (soft failure).
					_ = deps.Store.Close(convoy.ID) //nolint:errcheck // best-effort cleanup of this sling's own artifact
					result.MetadataErrors = append(result.MetadataErrors,
						fmt.Sprintf("linking bead to convoy: %v", err))
				} else {
					result.ConvoyID = convoy.ID
				}
			}
		}
	}

	result.BeadID = beadID
	result.Method = method

	// Poke controller.
	if !opts.SkipPoke && deps.Notify != nil {
		deps.Notify.PokeController(deps.CityPath)
	}

	// Signal nudge.
	if opts.Nudge {
		result.NudgeAgent = &a
	}

	return verifyRoutedBeadVisible(opts, deps, beadStore, beadID, result)
}

// verifyRoutedBeadVisible is finalizeInStore's postcondition for a target with a
// custom work_query: a query that filters on labels or metadata sling never
// set can strand a routed bead where no poller will ever see it. Only a query
// that returns no work while the bead is ready, unassigned and not on hold
// proves the strand and fails the sling. Probe errors and listings that name
// other work are reported without failing, because the route is already
// written and a later poll can still serve the bead. Dry runs have nothing to
// verify, and Force already tolerates routes the local store cannot resolve.
// Readiness is read from beadStore, the store that holds the bead.
func verifyRoutedBeadVisible(opts SlingOpts, deps SlingDeps, beadStore beads.MoleculeTarget, beadID string, result SlingResult) (SlingResult, error) {
	a := opts.Target
	if deps.WorkQueryProbe == nil || opts.DryRun || opts.Force || strings.TrimSpace(a.WorkQuery) == "" {
		return result, nil
	}
	target := agentutil.RoutedToIdentity(&a)
	output, err := deps.WorkQueryProbe(a)
	if err != nil {
		result.MetadataErrors = append(result.MetadataErrors,
			fmt.Sprintf("checking bead %s against %s's work_query: %v", beadID, target, err))
		return result, nil
	}
	switch classifyWorkQueryOutput(output, beadID) {
	case workQueryListsBead:
		return result, nil
	case workQueryListsOther:
		result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf(
			"warning: bead %s routed to %q, but %s's work_query output does not list it", beadID, target, target))
		return result, nil
	}
	ready, err := routedBeadReadyFrontier(deps, beadStore)
	if err != nil {
		result.BeadWarnings = append(result.BeadWarnings, fmt.Sprintf(
			"warning: %s's work_query returned no work, and checking whether bead %s is ready failed: %v", target, beadID, err))
		return result, nil
	}
	if beadAwaitsWorkQuery(ready, beadID) {
		return result, &WorkQueryInvisibleError{BeadID: beadID, Target: target}
	}
	return result, nil
}

// routedBeadReadyFrontier reads the ready frontier of the store that holds the
// routed bead: beadStore, or the work store when beadStore is absent.
func routedBeadReadyFrontier(deps SlingDeps, beadStore beads.MoleculeTarget) ([]beads.Bead, error) {
	query := beads.ReadyQuery{TierMode: beads.TierBoth}
	if !beadStore.Absent() {
		return beadStore.Ready(query)
	}
	if deps.Store == (beads.WorkStore{}) {
		return nil, errors.New("no store holds the bead")
	}
	return deps.Store.Ready(query)
}

// beadAwaitsWorkQuery reports whether beadID is in the ready frontier with no
// assignee and no dispatch hold, the only state in which a work_query is what
// must serve it next. A blocked, deferred, claimed or held bead is waiting on
// something else.
func beadAwaitsWorkQuery(ready []beads.Bead, beadID string) bool {
	for _, b := range ready {
		if b.ID != beadID {
			continue
		}
		held := slices.ContainsFunc(beadmeta.DispatchHoldLabels, func(hold string) bool {
			return slices.Contains(b.Labels, hold)
		})
		return b.Assignee == "" && !held
	}
	return false
}

// workQueryVerdict is what a work_query's output says about one routed bead.
type workQueryVerdict int

const (
	// workQueryNoWork is output `gc hook` treats as no ready work.
	workQueryNoWork workQueryVerdict = iota
	// workQueryListsBead is output that names the routed bead.
	workQueryListsBead
	// workQueryListsOther is work output that does not name the routed bead.
	workQueryListsOther
)

// classifyWorkQueryOutput reads work_query output the way `gc hook` does. The
// no-work set is exactly what workQueryHasReadyWork (cmd/gc/cmd_hook.go)
// treats as no ready work: blank output, the bd "No ready work found" line, and
// JSON null or an empty array or object. JSON beads match on their "id" field
// alone. Any other output still counts as work to the hook, so it is searched
// for the bead ID as a whole token.
func classifyWorkQueryOutput(output, beadID string) workQueryVerdict {
	output = strings.TrimSpace(output)
	if output == "" || strings.Contains(output, "No ready work found") {
		return workQueryNoWork
	}
	var decoded any
	if err := json.Unmarshal([]byte(output), &decoded); err != nil {
		return workQueryTokenVerdict(output, beadID)
	}
	switch v := decoded.(type) {
	case nil:
		return workQueryNoWork
	case []any:
		if len(v) == 0 {
			return workQueryNoWork
		}
		if slices.ContainsFunc(v, func(item any) bool { return workQueryEntryIsBead(item, beadID) }) {
			return workQueryListsBead
		}
		return workQueryListsOther
	case map[string]any:
		if len(v) == 0 {
			return workQueryNoWork
		}
		if workQueryEntryIsBead(v, beadID) {
			return workQueryListsBead
		}
		return workQueryListsOther
	default:
		return workQueryTokenVerdict(output, beadID)
	}
}

func workQueryEntryIsBead(item any, beadID string) bool {
	m, ok := item.(map[string]any)
	if !ok {
		return false
	}
	id, ok := m["id"].(string)
	return ok && id == beadID
}

// workQueryTokenVerdict searches output that is not a JSON bead listing for
// beadID as a whole token, so "BL-42" never matches "BL-421" or "BL-42.1". A
// trailing period ends a sentence rather than the ID.
func workQueryTokenVerdict(output, beadID string) workQueryVerdict {
	tokens := strings.FieldsFunc(output, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' && r != '.'
	})
	for _, token := range tokens {
		if strings.TrimRight(token, ".") == beadID {
			return workQueryListsBead
		}
	}
	return workQueryListsOther
}

// recordInitiatorBeforeRoute stamps opts.Initiator on the bead finalizeInStore
// is about to route, through the writer of the store that holds it. bead and
// readErr are the read finalizeInStore made of it. The write is skipped only
// when that read shows the bead already carries this initiator, as a root
// minted with RootMetadata does. Any other failure to read or stamp the bead
// is returned, so the caller never routes it unattributed. The one exception
// is a forced sling of a bead its store does not hold, which routes
// best-effort by design: that is returned as a warning instead.
func recordInitiatorBeforeRoute(opts SlingOpts, writer beads.Writer, beadID string, bead beads.Bead, readErr error) (string, error) {
	if writer == nil {
		return "", fmt.Errorf("recording initiator on %s: no store holds the bead", beadID)
	}
	forcedMissing := func(err error) bool { return opts.Force && errors.Is(err, beads.ErrNotFound) }
	if readErr != nil && !forcedMissing(readErr) {
		return "", fmt.Errorf("recording initiator on %s: reading the bead: %w", beadID, readErr)
	}
	if readErr == nil && bead.Metadata[beadmeta.InitiatorMetadataKey] == opts.Initiator {
		return "", nil
	}
	if err := writer.SetMetadata(beadID, beadmeta.InitiatorMetadataKey, opts.Initiator); err != nil {
		if forcedMissing(err) {
			return fmt.Sprintf("initiator not recorded on %s: %v", beadID, err), nil
		}
		return "", fmt.Errorf("recording initiator on %s: %w", beadID, err)
	}
	return "", nil
}

func validateBuiltInRouteStoreReachable(deps SlingDeps, beadID string, a config.Agent) error {
	if deps.Cfg == nil || IsCustomSlingQuery(a) {
		return nil
	}
	if agentutil.AgentReachesWorkflowStore(deps.StoreRef, &a, deps.CityPath, deps.Cfg) {
		return nil
	}
	return &CrossStoreRouteError{
		BeadID:            beadID,
		NewBead:           beadID == NewBeadPreviewID,
		StoreRef:          deps.StoreRef,
		Target:            a.QualifiedName(),
		ReachableStoreRef: agentutil.AgentReachableStoreLabel(&a, deps.CityPath, deps.CityName, deps.Cfg),
	}
}

// restampWorkBeadRouting stamps gc.execution_routed_to on the work bead a
// graph workflow was attached to. A graph.v2 work bead must not get the
// claim-semantics gc.routed_to key once its workflow has started, because the
// pool's tier-3 claim query and the drain engine's own dispatch are two
// uncoordinated authorities -- neither checks the bead's Assignee/the other's
// lock field, so stamping gc.routed_to there is a structural double-dispatch
// hazard, not merely an observability fix. The same write clears any
// gc.routed_to the bead already carried (for example from a plain sling before
// the wrap) and its gc.run_target, the carried route the controller's route
// recovery re-stamps gc.routed_to from, so the workflow's executable step is
// the only demand unit. The detached-orphan sweep reads gc.execution_routed_to
// as this takeover and leaves the bead alone too, whatever session
// back-reference an earlier claim left on it. The existing ExecutionRoutedToKey
// (gc.execution_routed_to) is already read by the graphroute resolver, convoy
// dispatch, dashboard orders feed, and dispatch engine. Apply
// NormalizePoolRouteTarget to the computed target so slot-suffixed pool
// instances collapse to their base template name (the same pass every other
// gc.routed_to writer applies). Failures are reported as metadata errors
// rather than failing the launch: by this point the workflow is already
// running, and unwinding it over a routing restamp would be worse than a
// surfaced warning.
func restampWorkBeadRouting(deps SlingDeps, beadID string, a config.Agent, result *SlingResult) {
	beadID = strings.TrimSpace(beadID)
	if beadID == "" || deps.Store == (beads.WorkStore{}) || result == nil {
		return
	}
	target := agentutil.NormalizePoolRouteTarget(deps.Cfg, strings.TrimSpace(agentutil.RoutedToIdentity(&a)))
	if target == "" {
		return
	}
	if err := deps.Store.SetMetadataBatch(beadID, map[string]string{
		beadmeta.ExecutionRoutedToMetadataKey: target,
		beadmeta.RoutedToMetadataKey:          "",
		beadmeta.RunTargetMetadataKey:         "",
	}); err != nil {
		result.MetadataErrors = append(result.MetadataErrors,
			fmt.Sprintf("restamping routing on %s (%s=%s, clearing %s and %s): %v",
				beadID, beadmeta.ExecutionRoutedToMetadataKey, target, beadmeta.RoutedToMetadataKey, beadmeta.RunTargetMetadataKey, err))
	}
}

// clearGraphTakeoverRoute drops the gc.execution_routed_to that
// restampWorkBeadRouting left on b once a plain sling has routed b again: the
// sling handed the bead back to the pool, so no graph workflow holds it. The
// detached-orphan sweep reads that key on a bead outside any workflow as such a
// takeover and never re-routes the bead, so a bead that kept it would be
// stranded the next time it lost its route. A workflow member keeps the key:
// its execution route is its workflow's own routing. The write goes to
// deps.Store, the work store the restamp stamped the key in; a bead held
// elsewhere (a --formula wisp root) is freshly minted and carries none.
// Advisory like the merge-strategy stamp: the bead is already routed.
func clearGraphTakeoverRoute(deps SlingDeps, b beads.Bead, result *SlingResult) {
	if deps.Store == (beads.WorkStore{}) || b.ID == "" ||
		strings.TrimSpace(b.Metadata[beadmeta.ExecutionRoutedToMetadataKey]) == "" ||
		strings.TrimSpace(b.Metadata[beadmeta.RootBeadIDMetadataKey]) != "" {
		return
	}
	if err := deps.Store.SetMetadata(b.ID, beadmeta.ExecutionRoutedToMetadataKey, ""); err != nil {
		result.MetadataErrors = append(result.MetadataErrors,
			fmt.Sprintf("clearing %s on %s: %v", beadmeta.ExecutionRoutedToMetadataKey, b.ID, err))
	}
}

// doStartGraphWorkflow performs post-instantiation graph workflow setup.
// workBeadID is the bead a merge consumer will act on — empty for a standalone
// `--formula` launch, which has nothing to merge — and mergeStrategy is the
// already-resolved shape to record on it (see SlingMergeStrategy).
func doStartGraphWorkflow(rootID, sourceBeadID, workBeadID, mergeStrategy string, a config.Agent, method string, deps SlingDeps) (SlingResult, error) {
	var result SlingResult
	result.Target = a.QualifiedName()
	result.Method = method
	result.WorkflowID = rootID
	result.BeadID = rootID

	SlingTracef("workflow-start begin root=%s source=%s agent=%s method=%s", rootID, sourceBeadID, a.QualifiedName(), method)

	// The workflow root and its graph-routing metadata live in the graph store;
	// the source bead it was launched from stays in the work store (deps.Store).
	graphStore := deps.GraphStore
	if err := PromoteWorkflowLaunchBead(graphStore, rootID); err != nil {
		return result, fmt.Errorf("setting workflow root %s in_progress: %w", rootID, err)
	}
	if sourceBeadID != "" {
		if err := graphStore.SetMetadata(rootID, beadmeta.SourceBeadIDMetadataKey, sourceBeadID); err != nil {
			return result, fmt.Errorf("setting gc.source_bead_id on workflow %s: %w", rootID, err)
		}
		if sourceStoreRef := strings.TrimSpace(deps.StoreRef); sourceStoreRef != "" {
			if err := graphStore.SetMetadata(rootID, sourceworkflow.SourceStoreRefMetadataKey, sourceStoreRef); err != nil {
				return result, fmt.Errorf("setting %s on workflow %s: %w", sourceworkflow.SourceStoreRefMetadataKey, rootID, err)
			}
		}
		// Graph workflow launches repoint the source bead at the active root so
		// witness/source lookups resume from the workflow currently in control.
		if err := deps.Store.SetMetadata(sourceBeadID, "workflow_id", rootID); err != nil {
			return result, fmt.Errorf("setting workflow_id on %s: %w", sourceBeadID, err)
		}
		restampWorkBeadRouting(deps, sourceBeadID, a, &result)
	}
	// Record the merge shape on the work bead, not the workflow root: the root
	// is a control artifact and is never the thing that gets merged. Graph
	// launches never pass through finalize(), so without this stamp a v2
	// formula sling silently drops both --merge and the rig's configured
	// default_merge_strategy, leaving the merge consumer to apply its own
	// implicit default to work that does not match it. Advisory like
	// finalize()'s stamp — the routing already happened, so a write failure is
	// reported rather than fatal.
	if mergeStrategy != "" && workBeadID != "" && deps.Store != (beads.WorkStore{}) {
		if err := deps.Store.SetMetadata(workBeadID, beadmeta.MergeStrategyMetadataKey, mergeStrategy); err != nil {
			result.MetadataErrors = append(result.MetadataErrors,
				fmt.Sprintf("setting merge strategy: %v", err))
		}
	}
	telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), method, nil)
	if deps.Notify != nil {
		deps.Notify.PokeController(deps.CityPath)
	}
	if deps.Notify != nil {
		deps.Notify.PokeControlDispatch(deps.CityPath)
	}
	return result, nil
}

type pendingSourceWorkflowLaunch struct {
	workflowID string
	storeRef   string
	finalize   func() (SlingResult, error)
	rollback   func() error
}

type sourceWorkflowRoot struct {
	root     beads.Bead
	store    beads.Store
	storeRef string
}

type workflowRestoreState struct {
	rootID    string
	store     beads.Store
	storeRef  string
	snapshots []sourceworkflow.WorkflowBeadSnapshot
}

func listSourceWorkflowRoots(deps SlingDeps, sourceBeadID string) ([]sourceWorkflowRoot, error) {
	sourceStoreRef := strings.TrimSpace(deps.StoreRef)
	if deps.SourceWorkflowStores == nil {
		return singleStoreSourceWorkflowRoots(deps.Store, sourceBeadID, sourceStoreRef)
	}
	stores, err := deps.SourceWorkflowStores()
	if err != nil {
		return nil, err
	}
	stores, err = ensureSelectedSourceWorkflowStorePresent(stores, deps.Store, sourceStoreRef)
	if err != nil {
		return nil, err
	}
	c := &sourceWorkflowRootCollector{
		deps:           deps,
		sourceBeadID:   sourceBeadID,
		sourceStoreRef: sourceStoreRef,
		seen:           make(map[string]struct{}, len(stores)),
		bindingIDs:     make(map[string]struct{}),
	}
	for i, info := range stores {
		if err := c.scanStore(i, info); err != nil {
			return nil, err
		}
	}
	return c.result()
}

// singleStoreSourceWorkflowRoots lists live source-workflow roots when the deps
// expose only one store (no cross-store SourceWorkflowStores enumerator). Every
// scan failure is fatal here because there is no non-selected store to tolerate.
func singleStoreSourceWorkflowRoots(store beads.Store, sourceBeadID, sourceStoreRef string) ([]sourceWorkflowRoot, error) {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	roots, err := sourceworkflow.ListLiveRoots(beads.GraphMolecule(beads.GraphStore{Store: store}), sourceBeadID, sourceStoreRef, sourceStoreRef)
	if err != nil {
		return nil, err
	}
	out := make([]sourceWorkflowRoot, 0, len(roots))
	for _, root := range roots {
		out = append(out, sourceWorkflowRoot{
			root:     root,
			store:    store,
			storeRef: sourceStoreRef,
		})
	}
	return out, nil
}

// ensureSelectedSourceWorkflowStorePresent guarantees the selected source store
// is scanned. When a specific source store ref was requested but is absent from
// the enumerated stores, it prepends the deps store — the selected store is
// always strict — or fails when no such store is available to scan.
func ensureSelectedSourceWorkflowStorePresent(stores []SourceWorkflowStore, fallback beads.Store, sourceStoreRef string) ([]SourceWorkflowStore, error) {
	if sourceStoreRef == "" {
		return stores, nil
	}
	selectedPresent := slices.ContainsFunc(stores, func(info SourceWorkflowStore) bool {
		return info.Store != nil &&
			sourceworkflow.NormalizeSourceStoreRef(info.StoreRef) == sourceworkflow.NormalizeSourceStoreRef(sourceStoreRef)
	})
	if selectedPresent {
		return stores, nil
	}
	if fallback == nil {
		return nil, fmt.Errorf("source workflow store %s is unavailable to scan", sourceStoreRef)
	}
	return append([]SourceWorkflowStore{{Store: fallback, StoreRef: sourceStoreRef}}, stores...), nil
}

// sourceWorkflowRootCollector accumulates live source-workflow roots across every
// candidate store for a running sling. It tolerates unrelated (non-selected)
// store scan failures — warning through the deps sink — while keeping the
// selected source store strict, dedups roots by store scope and root ID, and
// lets the city's relocated class binding supersede the frozen copies a storage
// migration retained under the same ids.
type sourceWorkflowRootCollector struct {
	deps           SlingDeps
	sourceBeadID   string
	sourceStoreRef string

	roots []sourceWorkflowRoot
	seen  map[string]struct{}
	// bindingStore is the relocated graph binding leg, when the enumeration has
	// one, and bindingIDs are the root ids that leg reported live. Together they
	// answer which work-leg rows the binding supersedes.
	bindingStore beads.Store
	bindingRef   string
	bindingIDs   map[string]struct{}
	scanned      int
	firstScanErr error
}

// isGraphBindingStoreRef reports whether a leg's store ref names a city's
// relocated graph binding rather than a work store. Both sling doors mint that
// ref through sourceworkflow.GraphStoreRef, and internal/api parses the same
// spelling for the workflow snapshot scan; this is the collector's read of it.
func isGraphBindingStoreRef(storeRef string) bool {
	return strings.HasPrefix(strings.TrimSpace(storeRef), sourceworkflow.GraphStoreRefPrefix+":")
}

// scanStore scans one candidate store for live source-workflow roots. A nil
// store is ignored. A tolerated non-selected scan failure warns and returns nil
// so the walk continues; a selected-store (or otherwise non-tolerable) failure
// returns the wrapped error to abort.
func (c *sourceWorkflowRootCollector) scanStore(index int, info SourceWorkflowStore) error {
	if info.Store == nil {
		return nil
	}
	rootStoreRef := strings.TrimSpace(info.StoreRef)
	fromBinding := isGraphBindingStoreRef(rootStoreRef)
	if fromBinding && c.bindingStore == nil {
		c.bindingStore = info.Store
		c.bindingRef = rootStoreRef
	}
	// Relic leg (S4 debt) on a scope store: a city or rig ledger holds these
	// rows only as pre-split copies, so beads.RelicRead counts the read as
	// debt; on the class binding the same read is legitimate.
	// One leg of the source-workflow federation (graph binding, city, rigs):
	// each leg lists only the roots it holds.
	var matches []beads.Bead
	err := beads.RelicRead(func() error {
		var listErr error
		// info.Store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
		matches, listErr = sourceworkflow.ListLiveRoots(beads.GraphMolecule(beads.GraphStore{Store: info.Store}), c.sourceBeadID, c.sourceStoreRef, rootStoreRef)
		return listErr
	})
	if err != nil {
		return c.recordScanFailure(index, info, err)
	}
	c.scanned++
	c.appendRoots(index, info.Store, rootStoreRef, matches, fromBinding)
	return nil
}

// recordScanFailure remembers the first scan error and decides whether the
// failure may be tolerated. A tolerable failure is warned through the deps sink
// and returns nil so the store is skipped; every other failure returns the
// wrapped error so the caller aborts.
func (c *sourceWorkflowRootCollector) recordScanFailure(index int, info SourceWorkflowStore, scanErr error) error {
	rootStoreRef := strings.TrimSpace(info.StoreRef)
	storeLabel := rootStoreRef
	if storeLabel == "" {
		storeLabel = fmt.Sprintf("store#%d", index)
	}
	wrapped := fmt.Errorf("listing live workflows in %s: %w", storeLabel, scanErr)
	if c.firstScanErr == nil {
		c.firstScanErr = wrapped
	}
	if !c.toleratesScanFailure(info) {
		return wrapped
	}
	c.deps.SourceWorkflowStoreScanWarning(rootStoreRef, scanErr)
	return nil
}

// toleratesScanFailure reports whether a scan failure on the given store may be
// skipped instead of aborting the walk. Tolerance requires a configured warning
// sink, resolved source and store refs, and a store that is neither the selected
// source store nor one the caller marked Strict — so a degraded scan is never
// silently swallowed, and a fault on a store that structurally holds the answer
// (the relocated graph binding) refuses the sling rather than admitting it.
func (c *sourceWorkflowRootCollector) toleratesScanFailure(info SourceWorkflowStore) bool {
	if info.Strict {
		return false
	}
	rootStoreRef := strings.TrimSpace(info.StoreRef)
	if c.deps.SourceWorkflowStoreScanWarning == nil || c.sourceStoreRef == "" || rootStoreRef == "" {
		return false
	}
	return sourceworkflow.NormalizeSourceStoreRef(rootStoreRef) !=
		sourceworkflow.NormalizeSourceStoreRef(c.sourceStoreRef)
}

// appendRoots merges the live roots from one store into the result set, skipping
// duplicates keyed by store scope and root ID, and skipping any work-leg row for
// an id the binding leg already answered — that row is the copy the migration
// retained, not a second live workflow.
func (c *sourceWorkflowRootCollector) appendRoots(index int, store beads.Store, rootStoreRef string, matches []beads.Bead, fromBinding bool) {
	keyScope := rootStoreRef
	if keyScope == "" {
		keyScope = fmt.Sprintf("store#%d", index)
	}
	for _, root := range matches {
		if !fromBinding {
			if _, superseded := c.bindingIDs[root.ID]; superseded {
				continue
			}
		}
		key := keyScope + "\x00" + root.ID
		if _, ok := c.seen[key]; ok {
			continue
		}
		c.seen[key] = struct{}{}
		if fromBinding {
			c.bindingIDs[root.ID] = struct{}{}
		}
		c.roots = append(c.roots, sourceWorkflowRoot{
			root:     root,
			store:    store,
			storeRef: rootStoreRef,
		})
	}
}

// supersedeRetainedTwins drops the work-leg rows the city's relocated graph
// binding supersedes: a storage migration copies a class into the binding with
// ids preserved and deletes nothing, so the migration source's copy is a frozen
// duplicate of a row the binding now owns.
//
// The question is put to the BINDING, about the ids the later legs reported, and
// not read off the two live-root scans. Those are different questions:
// ListLiveRoots hides closed rows, so the moment the city CLOSES a relocated
// root — the normal end of every migrated workflow, not an edge case — the
// binding stops answering for that id, its retained twin stops looking
// superseded, and the guard refuses a sling whose only live root is gone
// (ga-x5lpj). cmd/gc's mergeConvoyViewRows resolved the same shape for convoy
// views (#5633); this is that rule at the singleton guard.
//
// It asks whether the binding holds THIS root, not merely the id. Ids are unique
// only within a store, so an unrelated bead minted under the same id must not
// retire a rig's genuinely live root and admit the second workflow this guard
// exists to refuse. A probe that FAILS is an error, never an empty answer: a
// binding fault is an error, never absence.
func (c *sourceWorkflowRootCollector) supersedeRetainedTwins() error {
	if c.bindingStore == nil || len(c.roots) == 0 {
		return nil
	}
	kept := make([]sourceWorkflowRoot, 0, len(c.roots))
	for _, root := range c.roots {
		if _, fromBinding := c.bindingIDs[root.root.ID]; fromBinding {
			kept = append(kept, root)
			continue
		}
		superseded, err := c.bindingHoldsRoot(root.root.ID)
		if err != nil {
			return err
		}
		if !superseded {
			kept = append(kept, root)
		}
	}
	c.roots = kept
	return nil
}

// bindingHoldsRoot reports whether the relocated graph binding holds rootID as a
// workflow root for this sling's source bead, live or closed. A missing row is a
// clean "no"; every other read failure is returned so the caller aborts.
//
// Identity is established three ways, because a shared id does not establish it.
// Ids are unique only WITHIN a store, and store-prefixed ids collide across
// stores by construction -- two rigs can each hold a source bead under the same
// id string -- so the binding's row must be a workflow ROOT, carry the same
// gc.source_bead_id, and name the same source STORE whenever both sides say
// which one. Anything less could retire a live root that belongs to a different
// source and admit the second workflow this guard exists to refuse.
//
// A row with no gc.source_store_ref predates the stamp and is judged on the
// first two plus a closed qualifier: requiring the ref there would exclude
// exactly the pre-migration roots this supersede exists for, but an unstamped
// row is also the one row this leg's own enumeration cannot see. That is why
// the check is spelled out here rather than delegated to WorkflowMatchesSource,
// whose legacy fallback compares the root's PHYSICAL store ref --
// "graph:<city>" for every binding row -- against the source's "city:"/"rig:"
// ref, and so never matches. So while such a row is LIVE nothing else reports
// it, and dropping its twin would leave the sling unguarded; only once it is
// CLOSED -- no longer a live conflict -- does it supersede its twin.
func (c *sourceWorkflowRootCollector) bindingHoldsRoot(rootID string) (bool, error) {
	row, err := c.bindingStore.Get(rootID)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			return false, nil
		}
		return false, fmt.Errorf("asking %s whether it holds workflow %s: %w", c.bindingRef, rootID, err)
	}
	if !sourceworkflow.IsWorkflowRoot(row) {
		return false, nil
	}
	if sourceworkflow.NormalizeSourceBeadID(row.Metadata[beadmeta.SourceBeadIDMetadataKey]) !=
		sourceworkflow.NormalizeSourceBeadID(c.sourceBeadID) {
		return false, nil
	}
	rowSourceStoreRef := sourceworkflow.NormalizeSourceStoreRef(row.Metadata[beadmeta.SourceStoreRefMetadataKey])
	if c.sourceStoreRef == "" {
		return true, nil
	}
	if rowSourceStoreRef == "" {
		// An unstamped binding row is invisible to this same leg's
		// ListLiveRoots whenever a source store ref is in play:
		// WorkflowMatchesSource falls back to the root's PHYSICAL ref
		// ("graph:<city>"), which never equals the source's "city:"/"rig:"
		// ref. A CLOSED row is not a live conflict, so its retained twin
		// can go -- that is the case this supersede was built for. A LIVE
		// one IS the conflict and nothing else reports it: retiring its
		// twin would leave zero blockers and admit the second workflow
		// this guard exists to refuse. Keep today's conservative answer.
		return row.Status == "closed", nil
	}
	return rowSourceStoreRef == sourceworkflow.NormalizeSourceStoreRef(c.sourceStoreRef), nil
}

// result finalizes the sorted root set, applying the fail-closed fallback when
// no store could be scanned.
func (c *sourceWorkflowRootCollector) result() ([]sourceWorkflowRoot, error) {
	if c.scanned == 0 {
		if c.firstScanErr != nil {
			return nil, c.firstScanErr
		}
		return nil, fmt.Errorf("no source workflow stores were available to scan")
	}
	if err := c.supersedeRetainedTwins(); err != nil {
		return nil, err
	}
	slices.SortFunc(c.roots, func(a, b sourceWorkflowRoot) int {
		if cmp := strings.Compare(a.storeRef, b.storeRef); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.root.ID, b.root.ID)
	})
	return c.roots, nil
}

func pendingGraphWorkflowLaunch(rootID, sourceBeadID, workBeadID, mergeStrategy string, a config.Agent, method, formulaName string, deps SlingDeps) pendingSourceWorkflowLaunch {
	return pendingSourceWorkflowLaunch{
		workflowID: rootID,
		storeRef:   strings.TrimSpace(deps.StoreRef),
		finalize: func() (SlingResult, error) {
			result, err := doStartGraphWorkflow(rootID, sourceBeadID, workBeadID, mergeStrategy, a, method, deps)
			result.FormulaName = formulaName
			return result, err
		},
		rollback: func() error {
			// rootID is the workflow root this launch just materialized
			// through deps.GraphStore; the subtree it closes is that root's
			// own members. Closing it through deps.Store on a city that
			// relocates graph reads an empty subtree and silently leaves the
			// abandoned launch open and claim-attracting.
			_, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(deps.GraphStore), rootID)
			return err
		},
	}
}

func sameWorkflowRoot(root sourceWorkflowRoot, workflowID, storeRef string) bool {
	return root.root.ID == strings.TrimSpace(workflowID) &&
		sourceworkflow.NormalizeSourceStoreRef(root.storeRef) == sourceworkflow.NormalizeSourceStoreRef(storeRef)
}

// blockingWorkflowIDs renders the sorted, distinct root ids a conflict names.
//
// Distinct because one physical root can reach the collector through two legs:
// the relocated graph binding holds the live row, and a converged city's work
// ledger still holds the frozen copy the storage migration retained under the
// same id. That is one blocked workflow, and naming it twice would read as two.
func blockingWorkflowIDs(roots []sourceWorkflowRoot) []string {
	ids := make([]string, 0, len(roots))
	for _, root := range roots {
		if root.root.ID == "" {
			continue
		}
		ids = append(ids, root.root.ID)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func snapshotBlockingWorkflowState(roots []sourceWorkflowRoot, replacement pendingSourceWorkflowLaunch) ([]workflowRestoreState, error) {
	states := make([]workflowRestoreState, 0, len(roots))
	for _, root := range roots {
		if root.root.ID == "" || sameWorkflowRoot(root, replacement.workflowID, replacement.storeRef) {
			continue
		}
		// root.store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
		snapshots, err := sourceworkflow.SnapshotOpenWorkflowBeads(beads.GraphMolecule(beads.GraphStore{Store: root.store}), root.root.ID)
		if err != nil {
			return nil, err
		}
		states = append(states, workflowRestoreState{
			rootID:    root.root.ID,
			store:     root.store,
			storeRef:  root.storeRef,
			snapshots: snapshots,
		})
	}
	return states, nil
}

func restoreBlockingWorkflowState(states []workflowRestoreState) error {
	var restoreErr error
	for _, state := range states {
		// state.store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
		if err := sourceworkflow.RestoreWorkflowBeads(beads.GraphMolecule(beads.GraphStore{Store: state.store}), state.snapshots); err != nil {
			restoreErr = errors.Join(restoreErr, fmt.Errorf("restore workflow %s in %s: %w", state.rootID, state.storeRef, err))
		}
	}
	return restoreErr
}

// sourceRoutingSnapshot reads the routing keys restampWorkBeadRouting rewrites
// on the source bead a graph workflow launches from, so a rolled-back launch
// can put them back. An absent key reads as "", which restores it as cleared.
func sourceRoutingSnapshot(b beads.Bead) map[string]string {
	snapshot := make(map[string]string, 3)
	for _, key := range []string{beadmeta.RoutedToMetadataKey, beadmeta.RunTargetMetadataKey, beadmeta.ExecutionRoutedToMetadataKey} {
		snapshot[key] = b.Metadata[key]
	}
	return snapshot
}

func rollbackSourceWorkflowReplacement(launch pendingSourceWorkflowLaunch, store beads.WorkStore, sourceBeadID, previousWorkflowID string, previousRouting map[string]string, states []workflowRestoreState) error {
	var rollbackErr error
	if launch.rollback != nil {
		if err := launch.rollback(); err != nil {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("rollback new workflow %s: %w", launch.workflowID, err))
		}
	}
	if sourceBeadID != "" {
		// A launch repoints workflow_id and restamps the routing
		// (restampWorkBeadRouting), so the rollback puts both back: a source
		// left with the restamped routing would have no pool route and no
		// live workflow to run it.
		restore := map[string]string{"workflow_id": previousWorkflowID}
		maps.Copy(restore, previousRouting)
		if err := store.SetMetadataBatch(sourceBeadID, restore); err != nil && !errors.Is(err, beads.ErrNotFound) {
			rollbackErr = errors.Join(rollbackErr, fmt.Errorf("restore source workflow_id and routing on %s: %w", sourceBeadID, err))
		}
	}
	if err := restoreBlockingWorkflowState(states); err != nil {
		rollbackErr = errors.Join(rollbackErr, err)
	}
	return rollbackErr
}

func withSourceWorkflowLaunchLock(ctx context.Context, deps SlingDeps, sourceBeadID string, force bool, fn func() (pendingSourceWorkflowLaunch, error)) (SlingResult, error) {
	sourceBeadID = sourceworkflow.NormalizeSourceBeadID(sourceBeadID)
	if sourceBeadID == "" {
		launch, err := fn()
		if err != nil {
			return SlingResult{}, err
		}
		return launch.finalize()
	}
	var result SlingResult
	err := sourceworkflow.WithLock(ctx, deps.CityPath, sourceWorkflowLockScope(deps), sourceBeadID, func() error {
		previousWorkflowID := ""
		var previousRouting map[string]string
		sourceBead, err := deps.Store.Get(sourceBeadID)
		if err != nil && !errors.Is(err, beads.ErrNotFound) {
			return fmt.Errorf("get source bead %s: %w", sourceBeadID, err)
		}
		if err == nil {
			previousWorkflowID = strings.TrimSpace(sourceBead.Metadata["workflow_id"])
			previousRouting = sourceRoutingSnapshot(sourceBead)
		}
		roots, err := listSourceWorkflowRoots(deps, sourceBeadID)
		if err != nil {
			return fmt.Errorf("list live workflows for %s: %w", sourceBeadID, err)
		}
		blockingRoots := append([]sourceWorkflowRoot(nil), roots...)
		if len(blockingRoots) == 0 && previousWorkflowID != "" {
			root, ok, reason, err := sourceWorkflowRootByID(deps, sourceBeadID, previousWorkflowID, deps.StoreRef)
			if err != nil {
				return fmt.Errorf("get previous workflow %s for %s: %w", previousWorkflowID, sourceBeadID, err)
			}
			if ok {
				depsTracef(deps, "source-workflow prelaunch-direct-match source=%s workflow=%s store=%s", sourceBeadID, previousWorkflowID, root.storeRef)
				blockingRoots = append(blockingRoots, root)
			} else {
				depsTracef(deps, "source-workflow prelaunch-direct-skip source=%s workflow=%s reason=%s", sourceBeadID, previousWorkflowID, reason)
			}
		}
		if len(blockingRoots) > 0 {
			if !force {
				return &sourceworkflow.ConflictError{
					SourceBeadID: sourceBeadID,
					WorkflowIDs:  blockingWorkflowIDs(blockingRoots),
				}
			}
		}
		launch, err := fn()
		if err != nil {
			return err
		}
		if launch.workflowID == "" {
			return fmt.Errorf("source workflow launch for %s returned empty workflow id", sourceBeadID)
		}
		restoreState, err := snapshotBlockingWorkflowState(blockingRoots, launch)
		if err != nil {
			if rollbackErr := rollbackSourceWorkflowReplacement(launch, deps.Store, sourceBeadID, previousWorkflowID, previousRouting, nil); rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
			return err
		}
		if force {
			for _, root := range blockingRoots {
				if root.root.ID == "" || sameWorkflowRoot(root, launch.workflowID, launch.storeRef) {
					continue
				}
				// root.store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
				if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(beads.GraphStore{Store: root.store}), root.root.ID); err != nil {
					if rollbackErr := rollbackSourceWorkflowReplacement(launch, deps.Store, sourceBeadID, previousWorkflowID, previousRouting, restoreState); rollbackErr != nil {
						return errors.Join(fmt.Errorf("close superseded workflow %s for %s: %w", root.root.ID, sourceBeadID, err), rollbackErr)
					}
					return fmt.Errorf("close superseded workflow %s for %s: %w", root.root.ID, sourceBeadID, err)
				}
			}
		}
		result, err = launch.finalize()
		if err != nil {
			if rollbackErr := rollbackSourceWorkflowReplacement(launch, deps.Store, sourceBeadID, previousWorkflowID, previousRouting, restoreState); rollbackErr != nil {
				return errors.Join(err, rollbackErr)
			}
			return err
		}
		roots, err = waitForSourceWorkflowLaunchVisible(ctx, deps, sourceBeadID, result.WorkflowID, launch.storeRef)
		if err != nil {
			// A transient store error while re-listing is recoverable:
			// the finalize already succeeded, the lock is still held, and
			// the underlying stores may briefly be unavailable. Warn and
			// continue.
			result.MetadataErrors = append(result.MetadataErrors,
				fmt.Sprintf("verify live workflows for %s: %v", sourceBeadID, err))
			return nil
		}
		if roots == nil {
			// Under the held lock, a successful finalize that is not
			// visible via ListLiveRoots is an invariant violation: either
			// the new root was never persisted or it no longer matches
			// the singleton predicate. This must NOT be demoted to a
			// warning — callers that rely on exactly-one-live-root will
			// otherwise proceed with a phantom success. Run the same
			// rollback the finalize-failure path uses so superseded
			// roots are restored and the source bead's workflow_id and
			// routing are reverted to previousWorkflowID and
			// previousRouting; otherwise we leave the system in a worse
			// state than the one the invariant check was supposed to
			// catch.
			invariantErr := fmt.Errorf("workflow %s not visible for source bead %s after launch", result.WorkflowID, sourceBeadID)
			result = SlingResult{}
			if rollbackErr := rollbackSourceWorkflowReplacement(launch, deps.Store, sourceBeadID, previousWorkflowID, previousRouting, restoreState); rollbackErr != nil {
				return errors.Join(invariantErr, rollbackErr)
			}
			return invariantErr
		}
		return nil
	})
	return result, err
}

func withGraphV2SourceWorkflowLock(ctx context.Context, deps SlingDeps, sourceBeadID string, fn func() (SlingResult, error)) (SlingResult, error) {
	sourceBeadID = sourceworkflow.NormalizeSourceBeadID(sourceBeadID)
	if sourceBeadID == "" {
		return fn()
	}
	var result SlingResult
	err := sourceworkflow.WithLock(ctx, deps.CityPath, sourceWorkflowLockScope(deps), sourceBeadID, func() error {
		var err error
		result, err = fn()
		return err
	})
	return result, err
}

func waitForSourceWorkflowLaunchVisible(ctx context.Context, deps SlingDeps, sourceBeadID, workflowID, storeRef string) ([]sourceWorkflowRoot, error) {
	var roots []sourceWorkflowRoot
	for attempt := 1; attempt <= sourceWorkflowLaunchVisibilityAttempts; attempt++ {
		var err error
		roots, err = listSourceWorkflowRoots(deps, sourceBeadID)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(roots, func(root sourceWorkflowRoot) bool {
			return sameWorkflowRoot(root, workflowID, storeRef)
		}) {
			depsTracef(deps, "source-workflow launch-visibility attempt=%d source=%s workflow=%s result=list-match roots=%d", attempt, sourceBeadID, workflowID, len(roots))
			return roots, nil
		}
		root, ok, reason, err := sourceWorkflowRootByID(deps, sourceBeadID, workflowID, storeRef)
		if err != nil {
			depsTracef(deps, "source-workflow launch-visibility attempt=%d source=%s workflow=%s result=direct-error err=%v", attempt, sourceBeadID, workflowID, err)
			return nil, err
		}
		if ok {
			depsTracef(deps, "source-workflow launch-visibility attempt=%d source=%s workflow=%s result=direct-match roots=%d", attempt, sourceBeadID, workflowID, len(roots))
			return []sourceWorkflowRoot{root}, nil
		}
		depsTracef(deps, "source-workflow launch-visibility attempt=%d source=%s workflow=%s result=retry roots=%d direct=%s", attempt, sourceBeadID, workflowID, len(roots), reason)
		if attempt == sourceWorkflowLaunchVisibilityAttempts {
			return nil, nil
		}
		timer := time.NewTimer(sourceWorkflowLaunchVisibilityRetryDelay)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return nil, nil
}

func sourceWorkflowRootByID(deps SlingDeps, sourceBeadID, workflowID, sourceStoreRef string) (sourceWorkflowRoot, bool, string, error) {
	workflowID = strings.TrimSpace(workflowID)
	if workflowID == "" {
		return sourceWorkflowRoot{}, false, "empty_workflow_id", nil
	}
	sourceStoreRef = strings.TrimSpace(sourceStoreRef)
	if deps.SourceWorkflowStores == nil {
		// The single-store fallback, for callers that wire no federation. The
		// subject is a workflow ROOT, which lives in the graph store; deps.Store
		// holds the SOURCE bead. Identity wherever graph is not relocated.
		//
		// The federated arm below no longer needs this fallback to cover a split
		// city: both enumerators lead their list with the relocated graph binding
		// (ga-nqdff), so the arm reaches the store the root actually lives in.
		return sourceWorkflowRootByIDInStore(deps.GraphStore, sourceBeadID, workflowID, sourceStoreRef, sourceStoreRef)
	}
	stores, err := deps.SourceWorkflowStores()
	if err != nil {
		return sourceWorkflowRoot{}, false, "stores_error", err
	}
	reason := "not_found"
	for _, info := range stores {
		if info.Store == nil {
			continue
		}
		rootStoreRef := strings.TrimSpace(info.StoreRef)
		root, ok, storeReason, err := sourceWorkflowRootByIDInStore(info.Store, sourceBeadID, workflowID, sourceStoreRef, rootStoreRef)
		if err != nil {
			return sourceWorkflowRoot{}, false, storeReason, err
		}
		if ok {
			return root, true, storeReason, nil
		}
		if storeReason != "not_found" {
			reason = storeReason
		}
	}
	return sourceWorkflowRoot{}, false, reason, nil
}

func sourceWorkflowRootByIDInStore(store beads.Store, sourceBeadID, workflowID, sourceStoreRef, rootStoreRef string) (sourceWorkflowRoot, bool, string, error) {
	if store == nil {
		return sourceWorkflowRoot{}, false, "not_found", nil
	}
	root, err := store.Get(workflowID)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			return sourceWorkflowRoot{}, false, "not_found", nil
		}
		return sourceWorkflowRoot{}, false, "get_error", err
	}
	// The launch boundary protects a live-workflow singleton invariant. A
	// closed root may prove that creation happened, but it is not a live root
	// and must not leave source.workflow_id pointing at completed graph state.
	if root.Status == "closed" {
		return sourceWorkflowRoot{}, false, "closed", nil
	}
	if !sourceworkflow.IsWorkflowRoot(root) {
		return sourceWorkflowRoot{}, false, "not_workflow_root", nil
	}
	if !sourceworkflow.WorkflowMatchesSource(root, sourceBeadID, sourceStoreRef, rootStoreRef) {
		return sourceWorkflowRoot{}, false, "source_mismatch", nil
	}
	return sourceWorkflowRoot{
		root:     root,
		store:    store,
		storeRef: strings.TrimSpace(rootStoreRef),
	}, true, "matched", nil
}

// attachBatchFormula launches one batch-child formula. The caller passes the
// pre-computed isGraph flag from the one-shot formula compile at the top of
// DoSlingBatch so that compiling N times for N children becomes a single
// compile per batch.
func attachBatchFormula(ctx context.Context, opts SlingOpts, deps SlingDeps, child beads.Bead, a config.Agent, formulaName, formulaLabel, method string, isGraph bool) (SlingResult, error) {
	childVars := BuildSlingFormulaVars(formulaName, child.ID, opts.Vars, a, deps)
	run := func() (SlingResult, error) {
		mResult, err := InstantiateSlingFormula(ctx, formulaName, SlingFormulaSearchPaths(deps, a), molecule.Options{
			Title:            opts.Title,
			Vars:             childVars,
			RootMetadata:     opts.rootMetadata(),
			PriorityOverride: ClonePriorityPtr(child.Priority),
		}, child.ID, opts.ScopeKind, opts.ScopeRef, a, deps)
		if err != nil {
			return SlingResult{}, fmt.Errorf("instantiating %s %q on %s: %w", formulaLabel, formulaName, child.ID, err)
		}
		if mResult.GraphWorkflow || graphWorkflowAttachmentInGraphStore(deps.GraphStore, mResult.RootID) {
			wfResult, wfErr := doStartGraphWorkflow(mResult.RootID, child.ID, child.ID, SlingMergeStrategy(opts.Merge, child.ID, deps, a), a, method, deps)
			wfResult.FormulaName = formulaName
			return wfResult, wfErr
		}
		result := SlingResult{
			BeadID:      child.ID,
			Target:      a.QualifiedName(),
			Method:      method,
			WispRootID:  mResult.RootID,
			FormulaName: formulaName,
		}
		if err := deps.Store.SetMetadata(child.ID, beadmeta.MoleculeIDMetadataKey, mResult.RootID); err != nil {
			result.MetadataErrors = append(result.MetadataErrors,
				fmt.Sprintf("setting molecule_id on %s: %v", child.ID, err))
		}
		return result, nil
	}
	runGraph := func() (pendingSourceWorkflowLaunch, error) {
		mResult, err := InstantiateSlingFormula(ctx, formulaName, SlingFormulaSearchPaths(deps, a), molecule.Options{
			Title:            opts.Title,
			Vars:             childVars,
			RootMetadata:     opts.rootMetadata(),
			PriorityOverride: ClonePriorityPtr(child.Priority),
		}, child.ID, opts.ScopeKind, opts.ScopeRef, a, deps)
		if err != nil {
			return pendingSourceWorkflowLaunch{}, fmt.Errorf("instantiating %s %q on %s: %w", formulaLabel, formulaName, child.ID, err)
		}
		return pendingGraphWorkflowLaunch(mResult.RootID, child.ID, child.ID, SlingMergeStrategy(opts.Merge, child.ID, deps, a), a, method, formulaName, deps), nil
	}
	if !isGraph {
		return run()
	}
	return withSourceWorkflowLaunchLock(ctx, deps, child.ID, opts.Force, runGraph)
}

func isGraphSlingFormula(ctx context.Context, formulaName string, searchPaths []string, vars map[string]string) (bool, error) {
	isGraph, _, err := graphv2.IsGraphV2Formula(formulaName, searchPaths)
	if err != nil {
		return false, err
	}
	if isGraph {
		return true, nil
	}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(ctx, formulaName, searchPaths, vars)
	if err != nil {
		return false, err
	}
	return graphroute.IsCompiledGraphWorkflow(recipe), nil
}

func prepareGraphV2FormulaInvocation(ctx context.Context, formulaName, targetID string, opts SlingOpts, deps SlingDeps, a config.Agent) (graphv2.Invocation, bool, error) {
	searchPaths := SlingFormulaSearchPaths(deps, a)
	vars := buildGraphV2SlingFormulaVars(formulaName, targetID, opts.Vars, a, deps)
	inv, err := graphv2.PrepareInvocation(ctx, deps.Store, formulaName, searchPaths, targetID, vars)
	if err != nil {
		return graphv2.Invocation{}, false, err
	}
	isGraph := formula.UsesGraphCompiler(inv.Formula)
	return inv, isGraph, nil
}

func validateSlingFormulaRuntimeVars(ctx context.Context, formulaName string, searchPaths []string, opts molecule.Options) error {
	recipe, err := formula.CompileWithoutRuntimeVarValidation(ctx, formulaName, searchPaths, opts.Vars)
	if err != nil {
		return err
	}
	return molecule.ValidateRecipeRuntimeVars(recipe, opts)
}

func checkLegacySourceWorkflowConflict(deps SlingDeps, beadID, formulaName string, force bool) error {
	// The gc.source_bead_id half stays unconditional even under force: it
	// already fired under --force before the convoy-tracking lookup below
	// existed, and gating it here would let --force bypass a pre-existing
	// check -- a behavior change beyond the scope of the #5420 fix.
	roots, err := listSourceWorkflowRoots(deps, beadID)
	if err != nil {
		return fmt.Errorf("list live workflows for %s: %w", beadID, err)
	}
	ids := blockingWorkflowIDs(roots)

	// listSourceWorkflowRoots resolves live workflows via gc.source_bead_id,
	// which a convoy-first `--on` launch never stamps on the root -- the
	// source is tracked through the input convoy instead (see
	// attachFormulaToBead's isGraph branch above). That makes the check
	// above structurally vacuous for every formulas-v2 `--on` launch, so
	// resolve the convoy-tracking edge here too, scoped to the SAME formula
	// being attached -- distinct formulas concurrently targeting one bead
	// are legitimate, only relaunching the same one while its root is still
	// live is the duplicate (#5420).
	//
	// --force skips this lookup: the CLI advertises --force as the override
	// for exactly this conflict, and the sibling check in
	// withSourceWorkflowLaunchLock gates on `if !force` the same way.
	var convoyRoots []beads.Bead
	if !force {
		convoyRoots, err = liveConvoyTrackedWorkflowRoots(deps.Store, deps.GraphStore, beadID, formulaName)
		if err != nil {
			return fmt.Errorf("list convoy-tracked live workflows for %s: %w", beadID, err)
		}
	}
	// A root found only here carries no gc.source_bead_id, so `gc workflow
	// delete-source` cannot clear it; the conflict records which roots those
	// are so the hint names a remedy that works for each.
	var convoyTracked []string
	for _, root := range convoyRoots {
		if !slices.Contains(ids, root.ID) {
			ids = append(ids, root.ID)
			convoyTracked = append(convoyTracked, root.ID)
		}
	}

	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	slices.Sort(convoyTracked)
	return &sourceworkflow.ConflictError{
		SourceBeadID:             beadID,
		WorkflowIDs:              ids,
		ConvoyTrackedWorkflowIDs: convoyTracked,
	}
}

func validateBatchSlingFormulaRuntimeVars(ctx context.Context, formulaName string, searchPaths []string, opts SlingOpts, open []beads.Bead, a config.Agent, deps SlingDeps) error {
	for _, child := range open {
		childVars := BuildSlingFormulaVars(formulaName, child.ID, opts.Vars, a, deps)
		if err := validateSlingFormulaRuntimeVars(ctx, formulaName, searchPaths, molecule.Options{
			Title: opts.Title,
			Vars:  childVars,
		}); err != nil {
			return fmt.Errorf("child %s: %w", child.ID, err)
		}
	}
	return nil
}

func sourceWorkflowLockScope(deps SlingDeps) string {
	return sourceworkflow.LockScopeForStoreRef(deps.CityPath, "", deps.StoreRef, func(rigName string) (string, bool) {
		if deps.Cfg != nil {
			for _, rig := range deps.Cfg.Rigs {
				if rig.Name != rigName {
					continue
				}
				return rig.Path, true
			}
		}
		return "", false
	})
}

// listContainerChildren lists a container's members: through
// convoy.MembersIn, which also reads tracks-only members, when querier is the
// work store, else querier's DB children.
func listContainerChildren(querier BeadChildQuerier, containerID string, includeClosed bool) ([]beads.Bead, error) {
	if work, ok := querier.(beads.WorkStore); ok {
		return convoycore.MembersIn(convoycore.MemberClasses{Convoy: work}, containerID, includeClosed)
	}
	return querier.List(beads.ListQuery{
		ParentID:      containerID,
		IncludeClosed: includeClosed,
		Sort:          beads.SortCreatedAsc,
	})
}

// DoSlingBatch handles convoy expansion before delegating to DoSling.
//
// A convoy's members are read through convoy.MembersIn, which follows its
// tracks edges, only when querier is the work handle (beads.WorkStore, as
// both doors pass SlingDeps.Store); any other querier expands to the
// convoy's DB children alone, and a tracks-only member is not routed.
func DoSlingBatch(opts SlingOpts, deps SlingDeps, querier BeadChildQuerier) (SlingResult, error) {
	a := opts.Target

	// Formula mode, nil querier → delegate directly.
	if opts.IsFormula || querier == nil {
		return DoSling(opts, deps, querier)
	}

	containerQuerier := BeadQuerier(querier)
	b, err := querier.Get(opts.BeadOrFormula)
	if err != nil {
		if !errors.Is(err, beads.ErrNotFound) {
			return SlingResult{Target: a.QualifiedName()}, &BeadLookupError{
				BeadID:   opts.BeadOrFormula,
				StoreRef: deps.StoreRef,
				Err:      err,
			}
		}
		if selected, ok := selectedStoreContainer(opts, deps); ok {
			b = selected
			// The caller's querier could not see the container, so deps.Store
			// becomes authoritative for both validation and child expansion.
			querier = deps.Store
			containerQuerier = deps.Store
		} else {
			singleOpts := opts
			singleOpts.IsFormula = false
			return DoSling(singleOpts, deps, querier)
		}
	}
	if b.Type == "epic" || beads.IsContainerType(b.Type) {
		if shouldValidateExistingBead(opts) {
			if err := validateExistingBeadInQuerier(opts.BeadOrFormula, deps.StoreRef, containerQuerier); err != nil {
				return SlingResult{Target: a.QualifiedName()}, err
			}
		}
	}
	if b.Type == "epic" {
		return SlingResult{}, fmt.Errorf("bead %s is an epic; first-class support is for convoys only", b.ID)
	}

	useFormula := opts.OnFormula
	if useFormula == "" && !opts.IsFormula && !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "" {
		useFormula = a.EffectiveDefaultSlingFormula()
	}

	if !beads.IsContainerType(b.Type) {
		singleOpts := opts
		singleOpts.IsFormula = false
		singleDeps := deps
		singleDeps.ValidationQuerier = containerQuerier
		return DoSling(singleOpts, singleDeps, querier)
	}

	if useFormula != "" {
		_, isGraph, err := prepareGraphV2FormulaInvocation(context.Background(), useFormula, b.ID, opts, deps, a)
		if err != nil {
			return SlingResult{}, fmt.Errorf("instantiating formula %q on %s %s: %w", useFormula, b.Type, b.ID, err)
		}
		if isGraph {
			singleDeps := deps
			singleDeps.ValidationQuerier = containerQuerier
			return DoSling(opts, singleDeps, containerQuerier)
		}
	}

	children, err := listContainerChildren(querier, b.ID, true)
	if err != nil {
		return SlingResult{}, fmt.Errorf("listing children of %s: %w", b.ID, err)
	}

	// An owned child, controller-owned (a session row, a startup-health
	// episode, a convergence root) or a coordination row (a mail message, a
	// session wait, a queued nudge, an order's run record, an extmsg row), is
	// never slung: each is refused on its own, before any attachment check or
	// formula touches it (architecture B, the #7766 review).
	var open, skipped, owned []beads.Bead
	for _, c := range children {
		switch {
		case coordclass.ControllerOwned(c), coordclass.CoordinationOwned(c):
			owned = append(owned, c)
		case c.Status == "open":
			open = append(open, c)
		default:
			skipped = append(skipped, c)
		}
	}

	if len(open) == 0 {
		return SlingResult{}, fmt.Errorf("%s %s has no open children", b.Type, b.ID)
	}

	// Cross-rig guard on container.
	if !opts.Force && !opts.DryRun {
		if err := crossRigRefusal(opts, deps, b.ID, a); err != nil {
			return SlingResult{}, err
		}
	}
	if opts.DryRun && shouldValidateBuiltInRouteStoreReachable(opts, deps) {
		if err := validateBuiltInRouteStoreReachable(deps, b.ID, a); err != nil {
			return SlingResult{}, err
		}
	}

	// Refuse an unresolvable base_branch for any child before the dry-run
	// preview, so a convoy dry run reports what the real dispatch would do.
	if err := checkBatchSlingBaseBranches(useFormula, open, opts, deps, a); err != nil {
		return SlingResult{}, err
	}

	// Dry-run: return early with container preview info. Every child goes to
	// the one target, so the batch result carries the target warnings once.
	if opts.DryRun {
		batchResult := newTargetResult(opts, deps)
		batchResult.DryRun = true
		batchResult.BeadID = b.ID
		batchResult.ContainerType = b.Type
		batchResult.Method = "batch"
		batchResult.Total = len(children)
		batchResult.Routed = len(open)
		batchResult.Skipped = len(skipped)
		batchResult.Failed = len(owned)
		return batchResult, nil
	}

	// Pre-check molecule attachments.
	batchResult := newTargetResult(opts, deps)
	batchResult.BeadID = b.ID
	batchResult.ContainerType = b.Type
	// isGraph is computed once per batch and threaded into every per-child
	// attachBatchFormula call. Previously the helper compiled the formula
	// once here and again per child, turning an O(1) compile into O(N) disk
	// reads + template expansions for an N-child batch.
	var isGraph bool
	if useFormula != "" {
		formulaVars := BuildSlingFormulaVars(useFormula, "", opts.Vars, a, deps)
		searchPaths := SlingFormulaSearchPaths(deps, a)
		var err error
		isGraph, err = isGraphSlingFormula(context.Background(), useFormula, searchPaths, formulaVars)
		if err != nil {
			return SlingResult{}, fmt.Errorf("instantiating formula %q on %s %s: %w", useFormula, b.Type, b.ID, err)
		}
		if err := validateBatchSlingFormulaRuntimeVars(context.Background(), useFormula, searchPaths, opts, open, a, deps); err != nil {
			return SlingResult{}, fmt.Errorf("instantiating formula %q on %s %s: %w", useFormula, b.Type, b.ID, err)
		}
		if err := checkBatchNoMoleculeChildren(querier, open, deps.attachmentScope(), &batchResult, isGraph && opts.Force); err != nil {
			return batchResult, fmt.Errorf("%w", err)
		}
	}

	batchMethod := "batch"
	if opts.OnFormula != "" {
		batchMethod = "batch-on"
	} else if !opts.NoFormula && a.EffectiveDefaultSlingFormula() != "" {
		batchMethod = "batch-default-on"
	}
	batchResult.Method = batchMethod
	batchResult.Total = len(children)

	routed := 0
	failed := 0
	var skips batchSkips
	// childErrors preserves typed child errors so errors.As at the top-level
	// (cmdSling) can recover a *sourceworkflow.ConflictError emitted by any
	// child and map it to exit code 3 + the cleanup hint. Stringifying into
	// childResult.FailReason alone loses the type.
	var childErrors []error
	for _, child := range owned {
		err := &OwnedChildError{BeadID: child.ID, Type: child.Type}
		childResult := SlingChildResult{BeadID: child.ID}
		childResult.fail(err)
		batchResult.Children = append(batchResult.Children, childResult)
		childErrors = append(childErrors, err)
		failed++
	}
	for _, child := range open {
		childResult := SlingChildResult{BeadID: child.ID}

		routeOnly := false
		if !opts.Force {
			check := CheckBeadStateWithOptions(querier, child.ID, a, deps, BeadCheckOptions{
				NoConvoy: opts.NoConvoy,
			})
			if skips.skip(check, &childResult) {
				batchResult.Children = append(batchResult.Children, childResult)
				continue
			}
			batchResult.BeadWarnings = append(batchResult.BeadWarnings, check.Warnings...)
			routeOnly = check.RouteOnly
		}

		if shouldValidateBuiltInRouteStoreReachable(opts, deps) {
			if err := validateBuiltInRouteStoreReachable(deps, child.ID, a); err != nil {
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
		}

		// A child the target already claims is only re-routed: never attach a
		// formula onto claimed work (see BeadCheckResult.RouteOnly).
		if useFormula != "" && !routeOnly {
			formulaLabel := "formula"
			if opts.OnFormula == "" {
				formulaLabel = "default formula"
			}
			formulaResult, err := attachBatchFormula(context.Background(), opts, deps, child, a, useFormula, formulaLabel, batchMethod, isGraph)
			if err != nil {
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
			batchResult.MetadataErrors = append(batchResult.MetadataErrors, formulaResult.MetadataErrors...)
			childResult.FormulaName = formulaResult.FormulaName
			childResult.WorkflowID = formulaResult.WorkflowID
			childResult.WispRootID = formulaResult.WispRootID
			if formulaResult.WorkflowID != "" {
				childResult.Routed = true
				batchResult.Children = append(batchResult.Children, childResult)
				routed++
				continue
			}
		}

		// As in finalizeInStore: stamp before either router can make the
		// child claimable. The route writes deps.Store, so the stamp does too.
		if opts.Initiator != "" {
			if err := deps.Store.SetMetadata(child.ID, beadmeta.InitiatorMetadataKey, opts.Initiator); err != nil {
				err = fmt.Errorf("recording initiator on %s: %w", child.ID, err)
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
		}
		childEnv := ResolveSlingEnvForBead(a, deps, child)
		rigDir := SlingDirForBead(deps.Cfg, deps.CityPath, child.ID)
		if deps.Router != nil {
			if err := validateBuiltInRouteStoreReachable(deps, child.ID, a); err != nil {
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
			req := RouteRequest{
				BeadID:  child.ID,
				Target:  a.QualifiedName(),
				WorkDir: rigDir,
				Env:     childEnv,
				Force:   opts.Force,
			}
			if err := deps.Router.Route(context.Background(), req); err != nil {
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
		} else {
			err := CheckSlingQueryBeadID(child.ID)
			if err == nil {
				slingCmd, slingWarn := BuildSlingCommandForAgent("sling_query", a.EffectiveSlingQuery(), child.ID, deps.CityPath, deps.CityName, a, deps.Cfg.Rigs)
				if slingWarn != "" {
					depsTracef(deps, "sling-core: %s", slingWarn)
				}
				_, err = deps.Runner(rigDir, slingCmd, childEnv)
			}
			if err != nil {
				childResult.fail(err)
				batchResult.Children = append(batchResult.Children, childResult)
				childErrors = append(childErrors, err)
				telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, err)
				failed++
				continue
			}
		}

		telemetry.RecordSling(context.Background(), a.QualifiedName(), TargetType(&a), batchMethod, nil)
		clearGraphTakeoverRoute(deps, child, &batchResult)
		childResult.Routed = true
		batchResult.Children = append(batchResult.Children, childResult)
		routed++
	}

	// Record skipped (non-open) children with their status.
	for _, child := range skipped {
		batchResult.Children = append(batchResult.Children, SlingChildResult{
			BeadID:  child.ID,
			Status:  child.Status,
			Skipped: true,
		})
	}

	batchResult.Routed = routed
	batchResult.Failed = failed
	batchResult.Skipped = skips.idempotent + skips.notOpen + len(skipped)
	batchResult.IdempotentCt = skips.idempotent
	batchResult.NotOpenCt = skips.notOpen

	if opts.Nudge && routed > 0 {
		batchResult.NudgeAgent = &a
	}

	if failed > 0 {
		summary := fmt.Errorf("%d/%d children failed", failed, len(open))
		// errors.Join threads typed child errors through Unwrap() []error so
		// errors.As at the CLI/API boundary can recover *ConflictError and map
		// it to exit 3 + the cleanup hint; the summary stays first for the
		// human-readable message.
		joined := append([]error{summary}, childErrors...)
		return batchResult, errors.Join(joined...)
	}
	return batchResult, nil
}

// OwnedChildError refuses a container's owned child, controller-owned or a
// coordination row: no sling routes, assigns or attaches a formula to one;
// its owner writes it (architecture B).
type OwnedChildError struct {
	BeadID, Type string
}

func (e *OwnedChildError) Error() string {
	return fmt.Sprintf("bead %s (type %q) is owned (a session row, a startup-health episode, a convergence root, or a coordination row: a mail message, a session wait, a queued nudge, an order's run record, an extmsg row): sling never routes one", e.BeadID, e.Type)
}

// batchSkips counts the open children DoSlingBatch skips on their fresh
// pre-dispatch check.
type batchSkips struct {
	idempotent int
	notOpen    int
}

// skip reports whether DoSlingBatch must skip a child given check, marking
// childResult skipped and counting why. A child the batch listed as open can
// leave that status while the loop dispatches earlier siblings: another actor
// closes, tombstones, or claims it (#5927). The fresh read then sees the
// change, and the child is skipped like the non-open children of the listing,
// with its status recorded. That test runs before the idempotency one so a
// child that is both is reported by its status. A bead the check could not
// read (empty Status) stays dispatchable, as the check is best-effort.
func (s *batchSkips) skip(check BeadCheckResult, childResult *SlingChildResult) bool {
	switch {
	case check.Status != "" && check.Status != "open":
		childResult.Status = check.Status
		s.notOpen++
	case check.Idempotent:
		s.idempotent++
	default:
		return false
	}
	childResult.Skipped = true
	return true
}

func selectedStoreContainer(opts SlingOpts, deps SlingDeps) (beads.Bead, bool) {
	if deps.Store == (beads.WorkStore{}) {
		return beads.Bead{}, false
	}
	b, err := deps.Store.Get(opts.BeadOrFormula)
	if err != nil {
		return beads.Bead{}, false
	}
	return b, b.Type == "epic" || beads.IsContainerType(b.Type)
}

// reopenForReassign makes a bead claimable by a target pool before routing:
// it clears any assignee and reopens the bead if a prior actor left it
// in_progress. It checks the city primary store (deps.Store) first; if the
// bead is not there it sweeps the source-workflow stores
// (deps.SourceWorkflowStores) so rig-prefixed beads — whose record lives in a
// rig store, not deps.Store — are still reopened. No-op when the bead is
// already open and unassigned, no store is available, or the bead is absent
// from every store. Errors on a real primary-store read failure, a store-Update
// failure, or a SourceWorkflowStores listing/read failure. See
// SlingOpts.Reassign, #1007, #3408 (assignee), and #3231 (status).
func reopenForReassign(beadID string, deps SlingDeps) error {
	if deps.Store != (beads.WorkStore{}) {
		b, err := deps.Store.Get(beadID)
		if err == nil {
			return reopenForReassignInStore(deps.Store, beadID, b)
		}
		if !errors.Is(err, beads.ErrNotFound) {
			return fmt.Errorf("reading %s from primary store to reopen for reassign: %w", beadID, err)
		}
		// ErrNotFound: the record is not in the city primary store. For
		// rig-prefixed beads it lives in a rig store, so fall through to the
		// source-workflow sweep below.
	}
	// Sweep the source-workflow stores and reopen the bead in whichever one
	// holds it. Mirrors the multi-store pattern in sourceWorkflowRootByID,
	// which likewise consults the workflow stores when deps.Store lacks (or
	// omits) the bead.
	if deps.SourceWorkflowStores == nil {
		return nil
	}
	stores, err := deps.SourceWorkflowStores()
	if err != nil {
		return fmt.Errorf("listing source-workflow stores to reopen %s for reassign: %w", beadID, err)
	}
	for _, info := range stores {
		if info.Store == nil {
			continue
		}
		b, err := info.Store.Get(beadID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return fmt.Errorf("reading %s from store %q to reopen for reassign: %w", beadID, strings.TrimSpace(info.StoreRef), err)
		}
		return reopenForReassignInStore(info.Store, beadID, b)
	}
	return nil
}

// reopenForReassignInStore clears b's assignee and resets an in_progress
// status back to open in a single update, returning nil without writing when
// the bead is already open and unassigned so no spurious store write occurs.
// The status reset is what makes a bead that an order or human previously
// claimed (status=in_progress) claimable again — IsReadyCandidate requires
// status=open, so clearing the assignee alone leaves it routed-but-unclaimable
// (gastownhall/gascity#3231).
func reopenForReassignInStore(store beads.Store, beadID string, b beads.Bead) error {
	var update beads.UpdateOpts
	if strings.TrimSpace(b.Assignee) != "" {
		empty := ""
		update.Assignee = &empty
	}
	if b.Status == "in_progress" {
		open := "open"
		update.Status = &open
	}
	if update.Assignee == nil && update.Status == nil {
		return nil
	}
	return store.Update(beadID, update)
}
