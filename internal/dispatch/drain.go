package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	convoycore "github.com/gastownhall/gascity/internal/convoy"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/sourceworkflow"
	"github.com/gastownhall/gascity/internal/storeref"
)

const (
	drainManifestMetadataKey = beadmeta.DrainManifestMetadataKey
	defaultDrainMaxUnits     = 100

	// drainPredecessorFailedAction is the ControlResult action of a drain
	// closed failed, without expanding, because a blocking predecessor failed.
	drainPredecessorFailedAction = "drain-predecessor-failed"
	// drainPredecessorFailedReason is that drain's gc.failure_reason.
	drainPredecessorFailedReason = "predecessor_failed"
	// drainPredecessorFailedCloseReason is stamped as close_reason on that
	// drain. It is prose rather than a token for the same reason as
	// scopeAbortSkippedCloseReason: bd rejects close reasons shorter than 20
	// characters.
	drainPredecessorFailedCloseReason = "drain failed: a blocking predecessor closed with a failed outcome"
	// drainUnitConvoySyntheticKind is the gc.synthetic_kind of the unit
	// convoys a drain mints, one per manifest row.
	drainUnitConvoySyntheticKind = "drain-unit-convoy"
)

// DrainUnitRetiredCloseReason is stamped as close_reason on each unit convoy
// retired because its drain control reached a terminal state. It is prose
// rather than a token for the same reason as drainPredecessorFailedCloseReason:
// bd rejects close reasons shorter than 20 characters.
const DrainUnitRetiredCloseReason = "drain unit retired: its drain control reached a terminal state"

type drainManifest struct {
	Version        int                `json:"version"`
	Context        string             `json:"context"`
	ParentConvoyID string             `json:"parent_convoy_id"`
	Formula        string             `json:"formula"`
	Rows           []drainManifestRow `json:"rows"`
}

type drainManifestRow struct {
	Index        int    `json:"index"`
	MemberID     string `json:"member_id"`
	UnitKey      string `json:"unit_key"`
	UnitConvoyID string `json:"unit_convoy_id,omitempty"`
	ItemRootKey  string `json:"item_root_key"`
	ItemRootID   string `json:"item_root_id,omitempty"`
	Status       string `json:"status"`
	OutcomeBead  string `json:"outcome_bead_id,omitempty"`
	OutcomeKind  string `json:"outcome_kind,omitempty"`
	Failure      string `json:"failure_reason,omitempty"`
}

// errDispatchNoWorkStore reports a control kind that reads work beads
// dispatched without the work-class store that owns them.
var errDispatchNoWorkStore = errors.New("control dispatch: ProcessOptions.Work names no work store")

// errDrainWorkLegMismatch reports a drain with no member tail whose Work is
// not the graph store. Without a tail the drain reads its unit convoys back
// through the graph store but mints them through Work, so the two must be one
// store: anything else mints unit convoys in one store and reloads them from
// another, which a resume pass reports as a missing convoy and quarantines.
var errDrainWorkLegMismatch = errors.New("drain dispatch: no member tail, but ProcessOptions.Work is not the graph store")

func processDrain(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	if err := checkDrainWorkLeg(store, opts); err != nil {
		return ControlResult{}, fmt.Errorf("%s: %w", bead.ID, err)
	}
	switch strings.TrimSpace(bead.Metadata[beadmeta.DrainStateMetadataKey]) {
	case "", beadmeta.DrainStatePending, beadmeta.DrainStateExpanding:
		return expandDrain(store, bead, opts)
	case beadmeta.DrainStateExpanded, beadmeta.DrainStateCompleting:
		return completeDrain(store, bead, opts)
	case beadmeta.DrainStateSucceeded, beadmeta.DrainStateFailed:
		return finishRecordedDrainClose(store, bead, opts)
	default:
		return ControlResult{}, fmt.Errorf("%s: unsupported gc.drain_state %q", bead.ID, bead.Metadata[beadmeta.DrainStateMetadataKey])
	}
}

// checkDrainWorkLeg refuses the drain options errDispatchNoWorkStore and
// errDrainWorkLegMismatch describe.
func checkDrainWorkLeg(store beads.GraphStore, opts ProcessOptions) error {
	if opts.Work == (beads.WorkStore{}) {
		return errDispatchNoWorkStore
	}
	if !opts.MemberTail && !beads.SameStore(opts.Work, store) {
		return errDrainWorkLegMismatch
	}
	return nil
}

func expandDrain(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	if len(opts.FormulaSearchPaths) == 0 {
		return ControlResult{}, fmt.Errorf("%s: missing formula search paths", bead.ID)
	}
	rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
	if rootID == "" {
		return ControlResult{}, fmt.Errorf("%s: missing gc.root_bead_id", bead.ID)
	}
	if strings.TrimSpace(bead.Metadata[drainManifestMetadataKey]) == "" {
		failedID, err := failedDrainPredecessor(store, bead, rootID)
		if err != nil {
			return ControlResult{}, err
		}
		if failedID != "" {
			opts.tracef("process-control bead=%s kind=drain close reason=%s predecessor=%s", bead.ID, drainPredecessorFailedReason, failedID)
			return closeDrainControl(store, bead.ID, map[string]string{
				beadmeta.DrainStateMetadataKey:     beadmeta.DrainStateFailed,
				beadmeta.OutcomeMetadataKey:        beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:   beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey:  drainPredecessorFailedReason,
				beadmeta.FailureSubjectMetadataKey: failedID,
				"close_reason":                     drainPredecessorFailedCloseReason,
			}, drainPredecessorFailedAction, opts)
		}
	}
	root, err := store.Get(rootID)
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: loading workflow root %s: %w", bead.ID, rootID, err)
	}
	parentConvoyID := strings.TrimSpace(root.Metadata[beadmeta.InputConvoyIDMetadataKey])
	if parentConvoyID == "" {
		return ControlResult{}, fmt.Errorf("%s: workflow root %s missing gc.input_convoy_id", bead.ID, rootID)
	}
	parentVars, err := graphv2.ParseRuntimeVarsMetadata(root.Metadata[graphv2.RuntimeVarsMetadataKey])
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: parsing formulas v2 runtime vars on root %s: %w", bead.ID, rootID, err)
	}
	itemFormula := strings.TrimSpace(bead.Metadata[beadmeta.DrainFormulaMetadataKey])
	if itemFormula == "" {
		return ControlResult{}, fmt.Errorf("%s: missing gc.drain_formula", bead.ID)
	}
	manifest, members, err := loadOrBuildDrainManifest(store, bead, parentConvoyID, itemFormula, opts)
	if err != nil {
		var closed drainValidationClosedError
		if errors.As(err, &closed) {
			return closed.result, nil
		}
		return ControlResult{}, err
	}
	if err := persistChangedDrainManifest(store, bead, manifest, map[string]string{beadmeta.DrainStateMetadataKey: beadmeta.DrainStateExpanding}); err != nil {
		return ControlResult{}, fmt.Errorf("%s: recording drain manifest: %w", bead.ID, err)
	}
	if manifest.Context == beadmeta.DrainContextShared {
		return advanceSharedDrain(store, bead, manifest, members, itemFormula, parentVars, opts)
	}
	if err := reserveDrainMembers(store, bead, members, opts); err != nil {
		if retryableDrainReservationError(err) {
			return ControlResult{}, fmt.Errorf("%s: reserving drain members (retrying next pass): %w", bead.ID, err)
		}
		return closeDrainReservationFailure(store, bead, manifest, err, opts)
	}

	totalCreated := 0
	for i := range manifest.Rows {
		row := &manifest.Rows[i]
		member := members[i]
		var unit beads.Bead
		if row.UnitConvoyID == "" {
			var created bool
			var err error
			unit, created, err = ensureDrainUnitConvoy(store, bead, parentConvoyID, len(members), *row, member, opts)
			if err != nil {
				return ControlResult{}, err
			}
			if created {
				totalCreated++
			}
			row.UnitConvoyID = unit.ID
			row.Status = "unit-created"
		} else {
			reloaded, err := reloadDrainUnitConvoy(store, row.UnitConvoyID, opts)
			if err != nil {
				return ControlResult{}, fmt.Errorf("%s: loading drain unit convoy %s: %w", bead.ID, row.UnitConvoyID, err)
			}
			unit = reloaded
		}

		if row.ItemRootID == "" {
			projection, err := drainProjectedBlockerIDs(store, bead, member.ID, manifest, opts)
			if err != nil {
				return ControlResult{}, fmt.Errorf("%s: listing source dependencies for member %s: %w", bead.ID, member.ID, err)
			}
			rootID, created, err := ensureDrainItemRoot(store, bead, unit, member, len(members), row, itemFormula, parentVars, projection.BlockerIDs, opts)
			if err != nil {
				if errors.Is(err, errDrainInvalidItemFormula) {
					return closeDrainItemFormulaFailure(store, bead, manifest, err, opts)
				}
				return ControlResult{}, err
			}
			if created {
				totalCreated++
			}
			row.ItemRootID = rootID
			row.Status = "root-created"
		}
		if err := ensureBlockingDependency(store, bead.ID, row.ItemRootID); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: wiring drain item root %s: %w", bead.ID, row.ItemRootID, err)
		}
		if err := ensureDrainRowDependencyProjection(store, bead, manifest, member.ID, row.ItemRootID, opts); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: projecting drain dependencies for member %s: %w", bead.ID, member.ID, err)
		}
		row.Status = "wired"
		if err := persistDrainManifest(store, bead.ID, manifest, map[string]string{beadmeta.DrainStateMetadataKey: beadmeta.DrainStateExpanding}); err != nil {
			return ControlResult{}, fmt.Errorf("%s: recording drain progress: %w", bead.ID, err)
		}
	}
	if err := ensureDrainDependencyProjection(store, bead, manifest, opts); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: projecting drain dependencies: %w", bead.ID, err)
	}
	if err := persistDrainManifest(store, bead.ID, manifest, map[string]string{
		beadmeta.DrainStateMetadataKey:          beadmeta.DrainStateExpanded,
		beadmeta.DrainParentConvoyIDMetadataKey: parentConvoyID,
		beadmeta.DrainCountMetadataKey:          strconv.Itoa(len(manifest.Rows)),
	}); err != nil {
		return ControlResult{}, fmt.Errorf("%s: recording expanded drain: %w", bead.ID, err)
	}
	if len(manifest.Rows) == 0 {
		reloaded, err := reloadDrain(store, bead)
		if err != nil {
			return ControlResult{}, err
		}
		return completeDrain(store, reloaded, opts)
	}
	return ControlResult{Processed: true, Action: "drain-expanded", Created: totalCreated}, nil
}

// failedDrainPredecessor returns the ID of a direct blocking predecessor of
// the drain, in the drain's own workflow, that closed with a failed outcome
// (beadOutcomeFailed), or "" when there is none.
//
// A `needs` edge is ordering-only: a closed predecessor satisfies it whatever
// gc.outcome it carries, so a drain becomes ready behind a failed step. A
// drain then mints side-effectful work with no agent deciding to — exclusive
// member reservations, unit convoys, item workflow roots that claim
// worktrees — so it checks its predecessors' outcomes before acting, as a
// safety net under formulas that do not scope the failure (gc.on_fail =
// abort_scope) themselves. A drain behind a failed predecessor closes failed,
// naming it: every reader of the drain's outcome (the steps after it, a drain
// chained behind it, workflow-finalize) reads skipped as no failure, so a
// skipped drain would let the run finalize pass and close its source as done.
// Only same-root predecessors are judged; a blocker outside the workflow (or
// not resolvable from this store) is not this workflow's verdict to read.
func failedDrainPredecessor(store beads.GraphStore, drain beads.Bead, rootID string) (string, error) {
	deps, err := store.DepList(drain.ID, "down")
	if err != nil {
		return "", fmt.Errorf("%s: listing drain predecessors: %w", drain.ID, err)
	}
	for _, dep := range deps {
		if dep.Type != "blocks" || dep.DependsOnID == "" || dep.DependsOnID == rootID {
			continue
		}
		predecessor, err := store.Get(dep.DependsOnID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return "", fmt.Errorf("%s: loading drain predecessor %s: %w", drain.ID, dep.DependsOnID, err)
		}
		if predecessor.Status != "closed" || strings.TrimSpace(predecessor.Metadata[beadmeta.RootBeadIDMetadataKey]) != rootID {
			continue
		}
		if beadOutcomeFailed(predecessor) {
			return predecessor.ID, nil
		}
	}
	return "", nil
}

func loadOrBuildDrainManifest(store beads.GraphStore, bead beads.Bead, parentConvoyID, itemFormula string, opts ProcessOptions) (drainManifest, []beads.Bead, error) {
	if strings.TrimSpace(bead.Metadata[drainManifestMetadataKey]) != "" {
		manifest, err := parseDrainManifest(bead.Metadata[drainManifestMetadataKey])
		if err != nil {
			return drainManifest{}, nil, fmt.Errorf("%s: parsing persisted drain manifest: %w", bead.ID, err)
		}
		members, err := loadDrainManifestMembers(store, bead.ID, manifest, opts)
		if err != nil {
			return drainManifest{}, nil, err
		}
		return manifest, members, nil
	}
	members, err := drainConvoyMembers(store, parentConvoyID, opts)
	if err != nil {
		return drainManifest{}, nil, fmt.Errorf("%s: loading convoy members for %s: %w", bead.ID, parentConvoyID, err)
	}
	if err := rejectUnresolvedDrainMembers(bead.ID, parentConvoyID, members); err != nil {
		var unresolved drainUnresolvedMemberError
		if errors.As(err, &unresolved) {
			closeMetadata := map[string]string{
				beadmeta.DrainStateMetadataKey:     beadmeta.DrainStateFailed,
				beadmeta.OutcomeMetadataKey:        beadmeta.OutcomeFail,
				beadmeta.FailureClassMetadataKey:   beadmeta.FailureClassHard,
				beadmeta.FailureReasonMetadataKey:  "unresolved_member",
				beadmeta.FailureSubjectMetadataKey: unresolved.MemberID,
			}
			result, closeErr := closeDrainControl(store, bead.ID, closeMetadata, "drain-unresolved-member", opts)
			if closeErr != nil {
				return drainManifest{}, nil, fmt.Errorf("%s: closing unresolved-member drain: %w", bead.ID, closeErr)
			}
			return drainManifest{}, nil, drainValidationClosedError{result: result, err: err}
		}
		return drainManifest{}, nil, err
	}
	maxUnits, err := drainMaxUnits(bead)
	if err != nil {
		closeMetadata := map[string]string{
			beadmeta.DrainStateMetadataKey:    beadmeta.DrainStateFailed,
			beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey: "drain_max_units_invalid",
		}
		if _, closeErr := closeDrainControl(store, bead.ID, closeMetadata, "drain-max-units-invalid", opts); closeErr != nil {
			return drainManifest{}, nil, fmt.Errorf("%s: closing invalid-max-units drain: %w", bead.ID, closeErr)
		}
		return drainManifest{}, nil, err
	}
	if len(members) > maxUnits {
		closeMetadata := map[string]string{
			beadmeta.DrainStateMetadataKey:    beadmeta.DrainStateFailed,
			beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey: "limit_exceeded",
		}
		result, err := closeDrainControl(store, bead.ID, closeMetadata, "drain-limit-exceeded", opts)
		if err != nil {
			return drainManifest{}, nil, fmt.Errorf("%s: closing limit-exceeded drain: %w", bead.ID, err)
		}
		return drainManifest{}, nil, drainValidationClosedError{result: result, err: errDrainLimitExceeded}
	}
	orderedMembers, err := orderDrainMembersByDependencies(store, members, opts)
	if err != nil {
		return drainManifest{}, nil, fmt.Errorf("%s: ordering drain members for %s: %w", bead.ID, parentConvoyID, err)
	}
	return buildDrainManifest(bead, parentConvoyID, itemFormula, orderedMembers), orderedMembers, nil
}

var (
	errDrainLimitExceeded      = errors.New("drain limit exceeded")
	errDrainInvalidItemFormula = errors.New("invalid drain item formula")
	errDrainUnresolvedMember   = errors.New("drain unresolved member")
)

type drainUnresolvedMemberError struct {
	ControlID      string
	ParentConvoyID string
	MemberID       string
}

func (e drainUnresolvedMemberError) Error() string {
	return fmt.Sprintf("%s: parent convoy %s has unresolved or cross-store member %s", e.ControlID, e.ParentConvoyID, e.MemberID)
}

func (e drainUnresolvedMemberError) Unwrap() error {
	return errDrainUnresolvedMember
}

// drainMemberOwningStore returns the store that owns memberID, resolved through
// the drain's residency frame (drainResidency) rather than a hand-walked probe
// list. When no store has the member it falls back to the primary store so
// reservation reads/writes preserve their pre-seam not-found handling
// (reserveDrainMember/releaseDrainReservations treat ErrNotFound as a no-op) —
// and the fallback matters for correctness, not just parity: a reserved-namespace
// miss resolves to a NIL store, which a caller must never write through.
func drainMemberOwningStore(store beads.GraphStore, memberID string, opts ProcessOptions) (beads.Store, error) {
	owner, found, err := resolveDrainMember(store, memberID, opts)
	if err != nil {
		return nil, err
	}
	if !found {
		// The drain's own store answers for a member no leg resolved. The owner
		// is a raw store from the by-id plan until T7, so this is too.
		return store.Store, nil
	}
	return owner.Store, nil
}

// drainMemberDepStore returns the store to read a drain member's dependency
// edges from. A member work bead — and the dependency edges co-resident with it
// — may live in a different per-class store than the ambient graph store the
// drain control runs in. When the member tail is configured it resolves
// the member's owning store (drainMemberOwningStore); without it
// (single-store callers) it returns the ambient store WITHOUT the owning-store
// probe read, so today's behavior — including the pre-seam DepList error path —
// is byte-identical and the per-tick drain projection sweep adds no extra
// round-trip. Unlike reserveDrainMember/releaseDrainReservations (which Get the
// member anyway to read/write its reservation metadata), the projection reads
// only the member's edges, so the probe would be pure overhead in the common
// single-store case.
func drainMemberDepStore(store beads.GraphStore, memberID string, opts ProcessOptions) (beads.Store, error) {
	if !opts.MemberTail {
		// The work store, raw because the owning-store probe below answers with
		// a raw by-id owner until T7's ResidentStore.
		return opts.Work.Store, nil
	}
	return drainMemberOwningStore(store, memberID, opts)
}

// drainConvoyMembers reads a drain's input-convoy membership across every
// candidate store rather than from the one store the drain itself runs in.
//
// The member tail (opts.MemberTail) resolves member beads, and that is only the
// TAIL of the lookup. The head — the convoy's own legacy children (List by ParentID) and its
// tracks edges (DepList) — is read from a single handle, and reading it from the
// ambient graph store is what silently loses a whole convoy: a store that has
// never seen the convoy answers both reads EMPTY rather than erroring, and an
// empty membership is indistinguishable from a genuinely empty input convoy, so
// the drain expands to zero rows and closes gc.outcome=pass with every member
// left open and undispatched.
//
// Which store SHOULD answer is settled: a convoy is a work bead, synthetic ones
// included, so its edges are in the work store while the drain runs in the
// binding. The work leg is therefore the authoritative one and the graph leg is
// expected to contribute nothing.
//
// It is still read as the UNION of what each candidate store records rather than
// as a single lookup, for two reasons. A city migrated under the previous
// classification has an edgeless copy of every synthetic convoy in its binding —
// the migration copied the row and importInfraSnapshot re-added only the edges
// whose both endpoints were infra — so "the store that has the convoy bead" is
// still an ambiguous question on real disks, and answering it wrong is silent.
// And the failure this guards is not a wrong answer but a green one: a drain
// that could not read its membership produces byte-for-byte the same terminal
// state as a drain that correctly found nothing to do.
//
// The union cannot be wrong in the way a single lookup can. It is order-free and
// monotone — a store that never saw the convoy contributes nothing, an edgeless
// copy contributes nothing, and no store's silence can subtract a member another
// store records — so a zero-row expansion over a non-empty convoy is structurally
// impossible rather than merely unlikely, and stays impossible even if some
// future path mints a convoy somewhere this comment does not predict. A member
// seen as an unresolved placeholder in one store and as a real bead in another
// keeps the real bead.
//
// With no member tail configured — every single-store caller — this collapses
// to the single convoycore.Members call it replaces, byte for byte.
func drainConvoyMembers(store beads.GraphStore, convoyID string, opts ProcessOptions) ([]beads.Bead, error) {
	if !opts.MemberTail {
		return convoycore.MembersIn(convoycore.MemberClasses{Convoy: opts.Work}, convoyID, false)
	}
	topo, err := drainResidency(store, opts)
	if err != nil {
		return nil, err
	}
	plan, err := storeref.Plan(storeref.RoutedWork{}, topo)
	if err != nil {
		return nil, err
	}
	// Deliberately un-deduped (nil id fn): Union's own first-leg-wins would drop
	// the second copy of a member id outright, and this merge needs to SEE it —
	// a placeholder recorded by the leg that answered first must still yield to
	// the real bead another leg records.
	union, err := storeref.Union[beads.Bead](plan, nil,
		func(leg storeref.Leg) ([]beads.Bead, error) {
			// leg.Store is a raw plan leg, work class by the RoutedWork plan;
			// T7's typed legs replace this relabel.
			return convoycore.MembersIn(convoycore.MemberClasses{Convoy: beads.WorkStore{Store: leg.Store}, Work: []beads.WorkStore{opts.Work}}, convoyID, false)
		})
	if err != nil {
		return nil, err
	}
	var merged []beads.Bead
	at := make(map[string]int)
	for _, member := range union.Items {
		i, seen := at[member.ID]
		if !seen {
			at[member.ID] = len(merged)
			merged = append(merged, member)
			continue
		}
		if convoycore.IsUnresolvedTrackedItem(merged[i]) && !convoycore.IsUnresolvedTrackedItem(member) {
			merged[i] = member
		}
	}
	// Same order convoycore.MembersIn returns within one store, so the manifest
	// row order does not depend on which store answered first.
	slices.SortStableFunc(merged, func(a, b beads.Bead) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return merged, nil
}

func loadDrainManifestMembers(store beads.GraphStore, controlID string, manifest drainManifest, opts ProcessOptions) ([]beads.Bead, error) {
	members := make([]beads.Bead, 0, len(manifest.Rows))
	for _, row := range manifest.Rows {
		owner, found, err := resolveDrainMember(store, row.MemberID, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: loading persisted drain member %s: %w", controlID, row.MemberID, err)
		}
		if !found {
			// A blank id never reaches here: ByID refuses it above, which is the
			// same outcome the pre-seam probe produced for one.
			members = append(members, beads.Bead{ID: row.MemberID, Title: row.MemberID, Type: "task", Status: "unknown"})
			continue
		}
		members = append(members, owner.Bead)
	}
	return members, nil
}

func rejectUnresolvedDrainMembers(controlID, parentConvoyID string, members []beads.Bead) error {
	for _, member := range members {
		if convoycore.IsUnresolvedTrackedItem(member) {
			return drainUnresolvedMemberError{ControlID: controlID, ParentConvoyID: parentConvoyID, MemberID: member.ID}
		}
	}
	return nil
}

func completeDrain(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	manifest, err := parseDrainManifest(bead.Metadata[drainManifestMetadataKey])
	if err != nil {
		return ControlResult{}, fmt.Errorf("%s: parsing drain manifest: %w", bead.ID, err)
	}
	if manifest.Context == beadmeta.DrainContextShared {
		rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
		if rootID == "" {
			return ControlResult{}, fmt.Errorf("%s: missing gc.root_bead_id", bead.ID)
		}
		root, err := store.Get(rootID)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: loading workflow root %s: %w", bead.ID, rootID, err)
		}
		parentVars, err := graphv2.ParseRuntimeVarsMetadata(root.Metadata[graphv2.RuntimeVarsMetadataKey])
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: parsing formulas v2 runtime vars on root %s: %w", bead.ID, rootID, err)
		}
		members, err := loadDrainManifestMembers(store, bead.ID, manifest, opts)
		if err != nil {
			return ControlResult{}, err
		}
		return advanceSharedDrain(store, bead, manifest, members, manifest.Formula, parentVars, opts)
	}
	// Re-running the projection here lets manifests whose item workflows were
	// wired to source members by earlier builds heal while the drain waits on
	// open item roots; expansion never revisits an expanded drain.
	if err := ensureDrainDependencyProjection(store, bead, manifest, opts); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: repairing drain dependency projection: %w", bead.ID, err)
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.DrainStateMetadataKey]) != beadmeta.DrainStateCompleting {
		if err := store.SetMetadata(bead.ID, beadmeta.DrainStateMetadataKey, beadmeta.DrainStateCompleting); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: marking drain completing: %w", bead.ID, err)
		}
	}
	failed := 0
	for i := range manifest.Rows {
		row := &manifest.Rows[i]
		if row.ItemRootID == "" {
			return ControlResult{}, ErrControlPending
		}
		root, err := store.Get(row.ItemRootID)
		if err != nil {
			return ControlResult{}, fmt.Errorf("%s: loading item root %s: %w", bead.ID, row.ItemRootID, err)
		}
		if root.Status != "closed" {
			return ControlResult{}, ErrControlPending
		}
		outcome := strings.TrimSpace(root.Metadata[beadmeta.OutcomeMetadataKey])
		if outcome == beadmeta.OutcomePass {
			row.Status = "succeeded"
		} else {
			failed++
			row.Status = "failed"
			row.Failure = root.Metadata[beadmeta.FailureReasonMetadataKey]
			if row.Failure == "" {
				row.Failure = "item_outcome_" + outcome
				if outcome == "" {
					row.Failure = "missing_item_outcome"
				}
			}
		}
		row.OutcomeBead = root.Metadata[beadmeta.OutcomeBeadIDMetadataKey]
		if row.OutcomeBead == "" {
			row.OutcomeBead = root.ID
		}
		row.OutcomeKind = outcome
	}
	closeState := "succeeded"
	outcome := beadmeta.OutcomePass
	action := "drain-succeeded"
	if failed > 0 {
		closeState = "failed"
		outcome = beadmeta.OutcomeFail
		action = "drain-failed"
	}
	metadata := map[string]string{
		beadmeta.DrainStateMetadataKey: closeState,
		beadmeta.OutcomeMetadataKey:    outcome,
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return ControlResult{}, err
	}
	metadata[drainManifestMetadataKey] = string(data)
	if err := releaseDrainReservations(store, bead.ID, manifest, opts); err != nil {
		return ControlResult{}, err
	}
	return closeDrainControl(store, bead.ID, metadata, action, opts)
}

func advanceSharedDrain(store beads.GraphStore, bead beads.Bead, manifest drainManifest, members []beads.Bead, itemFormula string, parentVars map[string]string, opts ProcessOptions) (ControlResult, error) {
	if len(manifest.Rows) == 0 {
		return closeDrainWithManifest(store, bead.ID, manifest, "succeeded", beadmeta.OutcomePass, "drain-succeeded", opts)
	}
	// Repair materialized rows before waiting on them: a row wired to a
	// source member by an earlier build never closes (drains do not close
	// source members), and in shared mode its blocker row is not even
	// materialized until this row's root closes.
	if err := ensureDrainDependencyProjection(store, bead, manifest, opts); err != nil {
		if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
			return ControlResult{}, ErrControlPending
		}
		return ControlResult{}, fmt.Errorf("%s: repairing shared drain dependency projection: %w", bead.ID, err)
	}
	onItemFailure := drainOnItemFailure(bead)
	for i := range manifest.Rows {
		row := &manifest.Rows[i]
		if row.ItemRootID != "" {
			root, err := store.Get(row.ItemRootID)
			if err != nil {
				return ControlResult{}, fmt.Errorf("%s: loading shared item root %s: %w", bead.ID, row.ItemRootID, err)
			}
			if root.Status != "closed" {
				if err := persistDrainManifest(store, bead.ID, manifest, map[string]string{beadmeta.DrainStateMetadataKey: beadmeta.DrainStateExpanded}); err != nil {
					return ControlResult{}, fmt.Errorf("%s: recording shared drain wait: %w", bead.ID, err)
				}
				return ControlResult{}, ErrControlPending
			}
			if !recordDrainRowOutcome(row, root) {
				if onItemFailure == beadmeta.DrainOnItemFailureSkipRemaining {
					markRemainingSharedRowsSkipped(&manifest, i+1)
					return closeDrainWithManifest(store, bead.ID, manifest, "failed", beadmeta.OutcomeFail, "drain-failed", opts)
				}
			}
			continue
		}
		if i > len(members)-1 {
			return ControlResult{}, fmt.Errorf("%s: shared drain manifest/member length mismatch", bead.ID)
		}
		member := members[i]
		if err := reserveDrainMember(store, bead, member, opts); err != nil {
			if retryableDrainReservationError(err) {
				return ControlResult{}, fmt.Errorf("%s: reserving drain member %s (retrying next pass): %w", bead.ID, member.ID, err)
			}
			return closeDrainReservationFailure(store, bead, manifest, err, opts)
		}
		created, err := materializeDrainRow(store, bead, manifest, members, row, member, itemFormula, parentVars, opts)
		if err != nil {
			if errors.Is(err, errDrainInvalidItemFormula) {
				return closeDrainItemFormulaFailure(store, bead, manifest, err, opts)
			}
			return ControlResult{}, err
		}
		if err := ensureDrainDependencyProjection(store, bead, manifest, opts); err != nil {
			if controllerSpawnBoundaryPending(store, bead.ID, err, opts) {
				return ControlResult{}, ErrControlPending
			}
			return ControlResult{}, fmt.Errorf("%s: projecting shared drain dependencies: %w", bead.ID, err)
		}
		if err := persistDrainManifest(store, bead.ID, manifest, map[string]string{
			beadmeta.DrainStateMetadataKey:          beadmeta.DrainStateExpanded,
			beadmeta.DrainParentConvoyIDMetadataKey: manifest.ParentConvoyID,
			beadmeta.DrainCountMetadataKey:          strconv.Itoa(len(manifest.Rows)),
		}); err != nil {
			return ControlResult{}, fmt.Errorf("%s: recording shared drain progress: %w", bead.ID, err)
		}
		return ControlResult{Processed: true, Action: "drain-shared-advanced", Created: created}, nil
	}
	if drainManifestHasFailedRows(manifest) {
		return closeDrainWithManifest(store, bead.ID, manifest, "failed", beadmeta.OutcomeFail, "drain-failed", opts)
	}
	return closeDrainWithManifest(store, bead.ID, manifest, "succeeded", beadmeta.OutcomePass, "drain-succeeded", opts)
}

func materializeDrainRow(store beads.GraphStore, control beads.Bead, manifest drainManifest, members []beads.Bead, row *drainManifestRow, member beads.Bead, itemFormula string, parentVars map[string]string, opts ProcessOptions) (int, error) {
	createdCount := 0
	var unit beads.Bead
	if row.UnitConvoyID == "" {
		createdUnit, created, err := ensureDrainUnitConvoy(store, control, manifest.ParentConvoyID, len(members), *row, member, opts)
		if err != nil {
			return 0, err
		}
		unit = createdUnit
		if created {
			createdCount++
		}
		row.UnitConvoyID = unit.ID
		row.Status = "unit-created"
	} else {
		reloaded, err := reloadDrainUnitConvoy(store, row.UnitConvoyID, opts)
		if err != nil {
			return 0, fmt.Errorf("%s: loading drain unit convoy %s: %w", control.ID, row.UnitConvoyID, err)
		}
		unit = reloaded
	}
	if row.ItemRootID == "" {
		projection, err := drainProjectedBlockerIDs(store, control, member.ID, manifest, opts)
		if err != nil {
			return 0, fmt.Errorf("%s: listing source dependencies for member %s: %w", control.ID, member.ID, err)
		}
		rootID, created, err := ensureDrainItemRoot(store, control, unit, member, len(members), row, itemFormula, parentVars, projection.BlockerIDs, opts)
		if err != nil {
			return 0, err
		}
		if created {
			createdCount++
		}
		row.ItemRootID = rootID
		row.Status = "root-created"
	}
	if err := ensureBlockingDependency(store, control.ID, row.ItemRootID); err != nil {
		if controllerSpawnBoundaryPending(store, control.ID, err, opts) {
			return 0, ErrControlPending
		}
		return 0, fmt.Errorf("%s: wiring drain item root %s: %w", control.ID, row.ItemRootID, err)
	}
	if err := ensureDrainRowDependencyProjection(store, control, manifest, member.ID, row.ItemRootID, opts); err != nil {
		if controllerSpawnBoundaryPending(store, control.ID, err, opts) {
			return 0, ErrControlPending
		}
		return 0, fmt.Errorf("%s: projecting drain dependencies for member %s: %w", control.ID, member.ID, err)
	}
	row.Status = "wired"
	return createdCount, nil
}

func ensureDrainDependencyProjection(store beads.GraphStore, control beads.Bead, manifest drainManifest, opts ProcessOptions) error {
	for _, row := range manifest.Rows {
		memberID := strings.TrimSpace(row.MemberID)
		rootID := strings.TrimSpace(row.ItemRootID)
		if memberID == "" || rootID == "" {
			continue
		}
		if err := ensureDrainRowDependencyProjection(store, control, manifest, memberID, rootID, opts); err != nil {
			return err
		}
	}
	return nil
}

func ensureDrainRowDependencyProjection(store beads.GraphStore, control beads.Bead, manifest drainManifest, memberID, rootID string, opts ProcessOptions) error {
	projection, err := drainProjectedBlockerIDs(store, control, memberID, manifest, opts)
	if err != nil {
		return fmt.Errorf("%s: listing source dependencies for member %s: %w", control.ID, memberID, err)
	}
	for _, blockerID := range projection.BlockerIDs {
		if blockerID == rootID {
			continue
		}
		if err := ensureDrainWorkflowBlocksOn(store, rootID, blockerID); err != nil {
			return fmt.Errorf("%s: wiring item workflow %s for member %s to blocker %s: %w", control.ID, rootID, memberID, blockerID, err)
		}
	}
	if err := repairDrainWorkflowSourceMemberDeps(store, manifest, memberID, rootID); err != nil {
		return fmt.Errorf("%s: repairing source-member dependencies on item workflow %s for member %s: %w", control.ID, rootID, memberID, err)
	}
	return nil
}

func drainRootByMember(manifest drainManifest) map[string]string {
	rootByMember := make(map[string]string, len(manifest.Rows))
	for _, row := range manifest.Rows {
		memberID := strings.TrimSpace(row.MemberID)
		rootID := strings.TrimSpace(row.ItemRootID)
		if memberID == "" || rootID == "" {
			continue
		}
		rootByMember[memberID] = rootID
	}
	return rootByMember
}

func drainManifestMemberIDs(manifest drainManifest) map[string]bool {
	memberIDs := make(map[string]bool, len(manifest.Rows))
	for _, row := range manifest.Rows {
		memberID := strings.TrimSpace(row.MemberID)
		if memberID == "" {
			continue
		}
		memberIDs[memberID] = true
	}
	return memberIDs
}

// drainBlockerProjection is the result of projecting one drain member's
// ready-blocking dependencies onto its item workflow.
type drainBlockerProjection struct {
	// BlockerIDs are the ids the item workflow's beads can actually depend on:
	// another manifest row's item root, an out-of-manifest blocker the item
	// workflow's own store can resolve, or the cross-store gate that stands in
	// for one it cannot (cross_store_gate.go).
	BlockerIDs []string

	// Gated are the out-of-manifest blockers, held in another store and still
	// holding their dependents (open, or closed blocked), that the item waits
	// for through a cross-store gate rather than an edge. Sorted.
	Gated []string
}

// drainBlockerResidence classifies one out-of-manifest blocker for projection.
type drainBlockerResidence int

const (
	// drainBlockerUnclassified is the zero value, returned only alongside an
	// error. It is not a decision, and the projection switch refuses it rather
	// than letting a read failure look like a dropped blocker.
	drainBlockerUnclassified drainBlockerResidence = iota

	// drainBlockerProjectable: the item workflow's own store resolves the
	// blocker, so the dependency edge is writable and means what it says.
	drainBlockerProjectable

	// drainBlockerSatisfied: the blocker is not co-resident, but it is already
	// closed — and not closed blocked (beads.DependencySatisfied) — so it
	// constrains nothing. Omitting the edge loses no meaning — on a single-store
	// city the edge exists and the readiness reader ignores it for exactly the
	// same reason.
	drainBlockerSatisfied

	// drainBlockerUnprojectable: the blocker is not co-resident and the drain
	// found it still holding its dependents: OPEN, or closed blocked, which
	// readiness and the release pass veto alike. No edge can name it, so the
	// item waits behind a cross-store gate instead.
	drainBlockerUnprojectable

	// drainBlockerUnresolved: the blocker is not co-resident and the drain's
	// own residency frame does not find it at all. That frame is narrower than
	// the release pass's (it does not read every serving rig), so "not found
	// here" is not "open": the item still waits behind a gate, but a gate the
	// release pass already released is left released.
	drainBlockerUnresolved
)

// classifyDrainBlocker decides whether an out-of-manifest blocker can be
// projected onto an item workflow that lives in store.
//
// A dependency row lives in one store's dep table and can only reference an id
// that store resolves — the same rule convoy.ErrMemberNotCoResident enforces for
// membership edges. Writing one anyway does not degrade to "unenforced": the
// readiness reader LEFT JOINs the blocker row, so an absent target yields a NULL
// status that is never 'closed', and the dependent bead drops out of Ready
// permanently. Closing the real blocker in its own store cannot release it,
// because the store holding the edge can never see that row (and bd/Dolt, the
// other way round, reads a cross-prefix target as external and never blocks on
// it). So no edge may name a blocker the item's store does not hold: an open
// one — or one closed blocked — is mirrored by a cross-store gate in the item's
// own store, which the controller releases when the blocker closes
// (cross_store_gate.go), and a closed one constrains nothing.
//
// Single-store callers skip the check entirely: there is one store, so every id
// it resolves is co-resident and the probe would be pure overhead.
//
// The "is it resolvable at all" half goes through resolveDrainMember, the same
// ByID plan the manifest and the reservation use. It used to be storeref.Resolve
// over the member-store tail, whose PrefixOwner fast path routes on the id's own
// prefix: a blocker whose class was relocated but whose id the migration
// preserved matched the WORK store's prefix and was read from the frozen
// retained copy, so a blocker CLOSED after the cutover still looked open and the
// edge was dropped as unprojectable (ga-cu12x). The ambient store is asked
// first, above, and that read is the co-residency question — a different one
// from residency, and the only reason it stays hand-written here.
//
// A blocker that holds a ':' and that bd files as external to the member,
// its bd prefix not the member's (beads.BlockingTargetIsExternalLiteral: a
// typed literal such as "discovered-from:<id>" stored as a blocks target), is
// read from no store: it is drainBlockerUnresolved, the answer a blocker this
// frame finds in no store gets, so its item waits behind a gate the release
// pass holds as unresolved. A store that refuses an id holding a ':' (a remote
// one, a ':' in a URL path) would otherwise fail the drain on every pass.
func classifyDrainBlocker(store beads.GraphStore, memberID, blockerID string, opts ProcessOptions) (drainBlockerResidence, error) {
	if !opts.MemberTail {
		return drainBlockerProjectable, nil
	}
	if beads.BlockingTargetIsExternalLiteral(memberID, blockerID) {
		return drainBlockerUnresolved, nil
	}
	if _, err := store.Get(blockerID); err == nil {
		return drainBlockerProjectable, nil
	} else if !errors.Is(err, beads.ErrNotFound) {
		return drainBlockerUnclassified, err
	}
	owner, found, err := resolveDrainMember(store, blockerID, opts)
	if err != nil {
		return drainBlockerUnclassified, err
	}
	if !found {
		// Not resolvable from here: a dangling edge, or a blocker in a store
		// this frame does not read (another rig). The release pass, which reads
		// every serving store, decides.
		return drainBlockerUnresolved, nil
	}
	// Judged by the rule the release pass releases a gate by (blockerReleased)
	// and readiness releases an edge by, so a blocker closed blocked holds the
	// item whether it closed before the drain expanded or after. The frame reads
	// two stores, and the item's own store, asked first, does not hold the
	// blocker: the copy resolved here is the only one the frame can judge. A copy
	// in a store outside it (another rig) is the release pass's to judge, which
	// reads every copy of a gated blocker.
	if beads.DependencySatisfied(owner.Bead.Status, beads.ReadinessWorkOutcome(owner.Bead.Metadata)) {
		return drainBlockerSatisfied, nil
	}
	return drainBlockerUnprojectable, nil
}

func drainProjectedBlockerIDs(store beads.GraphStore, control beads.Bead, memberID string, manifest drainManifest, opts ProcessOptions) (drainBlockerProjection, error) {
	rootByMember := drainRootByMember(manifest)
	manifestMembers := drainManifestMemberIDs(manifest)
	// A member work bead's dependency edges are co-resident with it and may live
	// in a different per-class store than this drain control's ambient graph
	// store; read them from the member's owning store (probe-free identity to the
	// ambient store for single-store callers — see drainMemberDepStore).
	memberStore, err := drainMemberDepStore(store, memberID, opts)
	if err != nil {
		return drainBlockerProjection{}, err
	}
	deps, err := memberStore.DepList(memberID, "down")
	if err != nil {
		return drainBlockerProjection{}, err
	}
	seen := make(map[string]bool, len(deps))
	projection := drainBlockerProjection{BlockerIDs: make([]string, 0, len(deps))}
	for _, dep := range deps {
		if !beads.IsReadyBlockingDependencyType(dep.Type) {
			continue
		}
		dependsOnID := strings.TrimSpace(dep.DependsOnID)
		if opts.MemberTail {
			// A split city judges what an edge names (owner decision):
			// "external:<id>" is the bead <id>, and an external capability
			// names no bead and never blocks, as in bd. A single-store city
			// projects the edge as written, which bd answers as it always has.
			target, capability := beads.ExternalBlockerTarget(dependsOnID)
			if capability {
				continue
			}
			dependsOnID = target
		}
		if dependsOnID == "" || dependsOnID == memberID {
			continue
		}
		blockerID := dependsOnID
		onItemRoot := false
		if projectedRootID := strings.TrimSpace(rootByMember[dependsOnID]); projectedRootID != "" {
			blockerID = projectedRootID
			onItemRoot = true
		} else if manifestMembers[dependsOnID] {
			// An in-manifest member without a materialized item root must not
			// be embedded as a blocker: drains do not close source members,
			// so that edge would never release. Manifests persisted before
			// dependency ordering can reach this state on resume; the
			// manifest-wide sweep wires the item-root dependency once the
			// blocker's root exists.
			continue
		}
		if seen[blockerID] {
			continue
		}
		seen[blockerID] = true
		if onItemRoot {
			// Item roots are minted in store, so this one is co-resident by
			// construction and needs no probe.
			projection.BlockerIDs = append(projection.BlockerIDs, blockerID)
			continue
		}
		residence, err := classifyDrainBlocker(store, memberID, blockerID, opts)
		if err != nil {
			return drainBlockerProjection{}, err
		}
		switch residence {
		case drainBlockerProjectable:
			projection.BlockerIDs = append(projection.BlockerIDs, blockerID)
		case drainBlockerSatisfied:
			opts.tracef("drain: member %s blocker %s is already closed and lives outside the item workflow's store; not projecting an edge that would constrain nothing", memberID, blockerID)
		case drainBlockerUnprojectable, drainBlockerUnresolved:
			// The item waits for the blocker through a gate in its own store,
			// never through an edge naming an id that store cannot hold
			// (cross_store_gate.go). "" means no gate holds the item: the
			// release pass released it and this pass did not find the blocker
			// holding (open, or closed blocked), or an operator overrode it.
			gateID, err := ensureCrossStoreGate(store, control, blockerID, residence == drainBlockerUnprojectable)
			if err != nil {
				return drainBlockerProjection{}, fmt.Errorf("gating member %s on blocker %s: %w", memberID, blockerID, err)
			}
			if gateID == "" || seen[gateID] {
				continue
			}
			seen[gateID] = true
			opts.tracef("drain %s: member %s is blocked by %s, held in another store; its item waits behind cross-store gate %s", control.ID, memberID, blockerID, gateID)
			projection.BlockerIDs = append(projection.BlockerIDs, gateID)
			projection.Gated = append(projection.Gated, blockerID)
		default:
			return drainBlockerProjection{}, fmt.Errorf("classifying blocker %s for member %s: unclassified residence %d", blockerID, memberID, residence)
		}
	}
	slices.Sort(projection.Gated)
	return projection, nil
}

func ensureDrainWorkflowBlocksOn(store beads.GraphStore, rootID, blockerID string) error {
	rootID = strings.TrimSpace(rootID)
	blockerID = strings.TrimSpace(blockerID)
	if rootID == "" || blockerID == "" || rootID == blockerID {
		return nil
	}
	workflowBeads, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return err
	}
	for _, bead := range workflowBeads {
		if strings.TrimSpace(bead.ID) == "" || bead.ID == blockerID {
			continue
		}
		if err := ensureBlockingDependency(store, bead.ID, blockerID); err != nil {
			return err
		}
	}
	return nil
}

// repairDrainWorkflowSourceMemberDeps removes ready-blocking dependencies
// that earlier builds embedded from item workflow beads onto other manifest
// source members. Drains do not close source members, so such an edge stalls
// the item workflow permanently; the projected item-root dependency wired by
// ensureDrainRowDependencyProjection before this repair supersedes it.
func repairDrainWorkflowSourceMemberDeps(store beads.GraphStore, manifest drainManifest, memberID, rootID string) error {
	manifestMembers := drainManifestMemberIDs(manifest)
	workflowBeads, err := beads.DirectMembers(store, rootID)
	if err != nil {
		return err
	}
	for _, bead := range workflowBeads {
		if strings.TrimSpace(bead.ID) == "" {
			continue
		}
		deps, err := store.DepList(bead.ID, "down")
		if err != nil {
			return fmt.Errorf("listing dependencies for item workflow bead %s: %w", bead.ID, err)
		}
		for _, dep := range deps {
			if !beads.IsReadyBlockingDependencyType(dep.Type) {
				continue
			}
			dependsOnID := strings.TrimSpace(dep.DependsOnID)
			if dependsOnID == "" || dependsOnID == memberID || !manifestMembers[dependsOnID] {
				continue
			}
			if err := store.DepRemove(bead.ID, dependsOnID); err != nil {
				return fmt.Errorf("removing source-member dependency %s from item workflow bead %s: %w", dependsOnID, bead.ID, err)
			}
		}
	}
	return nil
}

func recordDrainRowOutcome(row *drainManifestRow, root beads.Bead) bool {
	outcome := strings.TrimSpace(root.Metadata[beadmeta.OutcomeMetadataKey])
	row.OutcomeBead = root.Metadata[beadmeta.OutcomeBeadIDMetadataKey]
	if row.OutcomeBead == "" {
		row.OutcomeBead = root.ID
	}
	row.OutcomeKind = outcome
	if outcome == beadmeta.OutcomePass {
		row.Status = "succeeded"
		row.Failure = ""
		return true
	}
	row.Status = "failed"
	row.Failure = root.Metadata[beadmeta.FailureReasonMetadataKey]
	if row.Failure == "" {
		row.Failure = "item_outcome_" + outcome
		if outcome == "" {
			row.Failure = "missing_item_outcome"
		}
	}
	return false
}

func drainManifestHasFailedRows(manifest drainManifest) bool {
	for _, row := range manifest.Rows {
		if row.Status == "failed" || row.Status == "skipped" {
			return true
		}
		outcome := strings.TrimSpace(row.OutcomeKind)
		if outcome != "" && outcome != beadmeta.OutcomePass {
			return true
		}
	}
	return false
}

func markRemainingSharedRowsSkipped(manifest *drainManifest, start int) {
	if manifest == nil {
		return
	}
	for i := start; i < len(manifest.Rows); i++ {
		row := &manifest.Rows[i]
		if row.ItemRootID != "" || row.Status == "succeeded" || row.Status == "failed" {
			continue
		}
		row.Status = "skipped"
		row.OutcomeKind = beadmeta.OutcomeSkipped
		row.Failure = "previous_item_failed"
	}
}

// closeDrainControl closes a drain control that the drain itself brought to a
// terminal state. A drain is scope-check-exempt and reconciles its own
// enclosing scope, so the scope is settled before the drain closes
// (closeScopedControl). A terminal drain carries no controller error: a
// transient one recorded by an earlier pass (markControllerSpawnError) is
// cleared with the close.
//
// The drain's unit convoys retire first, each with its row's verdict
// (closeDrainManifestUnitConvoys). A transient retirement error leaves the
// drain open, and the next pass retries the close. Any other retirement error
// is traced and the drain closes with its own verdict: a unit convoy is
// bookkeeping, not part of that verdict, and `gc convoy check` retires every
// unit a closed drain leaves open (DrainUnitConvoyRetirement).
//
// This is not every close of a drain control. A canceled, settled or missing
// workflow root (closeOrphanedControl), a hard controller error
// (markControllerSpawnError), a scope abort, a dispatcher quarantine, the
// finalizer's terminal sweep, run cancel and an operator can each close a
// drain without running it again; `gc convoy check` retires the units of those
// drains too.
func closeDrainControl(store beads.GraphStore, drainID string, metadata map[string]string, action string, opts ProcessOptions) (ControlResult, error) {
	if err := closeDrainManifestUnitConvoys(store, drainID, metadata, opts); err != nil {
		if IsTransientControllerError(err) {
			return ControlResult{}, err
		}
		opts.tracef("process-control bead=%s kind=drain retire-units-deferred err=%s", drainID, strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	clearControllerSpawnErrorMetadata(metadata)
	return closeScopedControl(store, drainID, metadata, action, opts)
}

// closeDrainManifestUnitConvoys retires the unit convoy of every manifest row
// that has one, before the drain control closes: nothing else closes a unit
// convoy as soon as its drain does, because a drain never closes the members
// its units track.
//
// The manifest is the closing one in metadata when the closer passes it — the
// only copy holding a unit minted earlier in the same pass — and otherwise the
// one persisted on the drain. A drain with neither (validation and
// predecessor-failed closes, which run before any unit is minted) has nothing
// to retire.
//
// A transient error ends the walk and is returned at once: the drain stays
// open and its next pass retries the close. Any other error does not stop the
// walk, so one unit that cannot be retired leaves no other unit open; those
// errors are returned together once every row was tried.
func closeDrainManifestUnitConvoys(store beads.GraphStore, drainID string, metadata map[string]string, opts ProcessOptions) error {
	raw, ok := metadata[drainManifestMetadataKey]
	if !ok {
		drain, err := store.Get(drainID)
		if err != nil {
			return fmt.Errorf("%s: loading drain to retire unit convoys: %w", drainID, err)
		}
		raw, ok = drain.Metadata[drainManifestMetadataKey]
	}
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	manifest, err := parseDrainManifest(raw)
	if err != nil {
		return fmt.Errorf("%s: parsing drain manifest to retire unit convoys: %w", drainID, err)
	}
	var deferred []error
	for _, row := range manifest.Rows {
		if strings.TrimSpace(row.UnitConvoyID) == "" {
			continue
		}
		err := retireDrainRowUnitConvoys(store, drainID, row, opts)
		switch {
		case err == nil:
		case IsTransientControllerError(err):
			return err
		default:
			deferred = append(deferred, err)
		}
	}
	return errors.Join(deferred...)
}

// retireDrainRowUnitConvoys closes every open unit convoy that row's unit key
// resolves to, with the row's verdict, in the store that owns it. The key is
// the mint's own idempotence token (drainUnitConvoyByKey), and it embeds the
// drain, the row index and the member, so every convoy it resolves to is a
// unit of this row: the one the row records, and any duplicate an earlier pass
// minted for the same row. The lookup never answers with a closed unit, so a
// retry writes nothing to the units an earlier attempt retired.
func retireDrainRowUnitConvoys(store beads.GraphStore, drainID string, row drainManifestRow, opts ProcessOptions) error {
	outcome := drainUnitRetiredOutcome(row.Status)
	retired := make(map[string]bool)
	for {
		unit, owner, found, err := drainUnitConvoyByKey(store, row.UnitKey, opts)
		if err != nil {
			return fmt.Errorf("%s: looking up drain unit convoy %s: %w", drainID, row.UnitConvoyID, err)
		}
		if !found || unit.Status == "closed" {
			return nil
		}
		if retired[unit.ID] {
			return fmt.Errorf("%s: drain unit convoy %s is still open after it was retired", drainID, unit.ID)
		}
		// owner is the unit convoy's store from the federated walk, a raw store
		// until T7: the close goes where the unit lives, which on a split city is
		// a work store rather than the graph store the drain runs in. A store
		// that took the metadata but not the status gets an explicit close.
		status := "closed"
		updated, err := beads.UpdateAndReadBack(owner, unit.ID, beads.UpdateOpts{
			Status:   &status,
			Metadata: drainUnitRetiredMetadata(outcome),
		})
		if err == nil && updated.Status != "closed" {
			err = owner.Close(unit.ID)
		}
		if err != nil {
			return fmt.Errorf("%s: retiring drain unit convoy %s: %w", drainID, unit.ID, err)
		}
		retired[unit.ID] = true
		opts.tracef("process-control bead=%s kind=drain retire-unit unit=%s outcome=%s", drainID, unit.ID, outcome)
	}
}

// drainUnitRetiredOutcome is the gc.outcome a retired unit convoy closes with:
// its row's own verdict. A row that never reached one (skipped, or stopped
// short by a terminal failure) closes skipped.
func drainUnitRetiredOutcome(status string) string {
	switch status {
	case "succeeded":
		return beadmeta.OutcomePass
	case "failed":
		return beadmeta.OutcomeFail
	default:
		return beadmeta.OutcomeSkipped
	}
}

// drainUnitRetiredMetadata is the metadata a unit convoy retires with: outcome
// and the retirement close reason, written with the close.
func drainUnitRetiredMetadata(outcome string) map[string]string {
	return map[string]string{
		beadmeta.OutcomeMetadataKey: outcome,
		"close_reason":              DrainUnitRetiredCloseReason,
	}
}

// DrainUnitConvoyControlID returns the id of the drain control that minted
// bead when bead is a drain unit convoy, and "" for any other bead.
func DrainUnitConvoyControlID(bead beads.Bead) string {
	if bead.Type != "convoy" || strings.TrimSpace(bead.Metadata[beadmeta.SyntheticKindMetadataKey]) != drainUnitConvoySyntheticKind {
		return ""
	}
	return strings.TrimSpace(bead.Metadata[beadmeta.DrainControlIDMetadataKey])
}

// DrainUnitConvoyRetirement is the level-triggered half of unit convoy
// retirement. It reports whether unit, an open drain unit convoy, is due to
// retire because control, the drain control unit names
// (DrainUnitConvoyControlID), has closed, and the gc.outcome it retires with:
// the verdict of its row in the control's manifest. The close carries
// DrainUnitRetiredCloseReason.
//
// A drain retires its own units when it closes itself (closeDrainControl), but
// a closed drain is never processed again, and several paths close one without
// running it (see closeDrainControl). `gc convoy check` asks this of every open
// unit it reads, so a unit retires whichever path closed its drain, including
// a unit a closed drain left open before drains retired their units.
//
// A unit whose row the manifest does not record, or whose drain closed with no
// manifest, retires skipped: the drain is terminal and recorded no verdict for
// it. A manifest that does not parse is an error, and the unit is not due.
func DrainUnitConvoyRetirement(unit, control beads.Bead) (string, bool, error) {
	controlID := DrainUnitConvoyControlID(unit)
	if controlID == "" || control.ID != controlID || control.Status != "closed" ||
		control.Metadata[beadmeta.KindMetadataKey] != beadmeta.KindDrain {
		return "", false, nil
	}
	raw := control.Metadata[drainManifestMetadataKey]
	if strings.TrimSpace(raw) == "" {
		return beadmeta.OutcomeSkipped, true, nil
	}
	manifest, err := parseDrainManifest(raw)
	if err != nil {
		return "", false, fmt.Errorf("drain unit convoy %s: parsing the manifest of its drain %s: %w", unit.ID, controlID, err)
	}
	unitKey := strings.TrimSpace(unit.Metadata[beadmeta.DrainUnitKeyMetadataKey])
	for _, row := range manifest.Rows {
		if row.UnitConvoyID == unit.ID || (unitKey != "" && row.UnitKey == unitKey) {
			return drainUnitRetiredOutcome(row.Status), true, nil
		}
	}
	return beadmeta.OutcomeSkipped, true, nil
}

// drainValidationClosedError reports a drain that failed validation while its
// manifest was being built and was closed as failed, together with the result
// of that close.
type drainValidationClosedError struct {
	result ControlResult
	err    error
}

func (e drainValidationClosedError) Error() string { return e.err.Error() }

func (e drainValidationClosedError) Unwrap() error { return e.err }

// finishRecordedDrainClose finishes a drain whose terminal state and outcome
// are recorded but which is still open: it settles the enclosing scope and
// closes the drain with the recorded outcome, without re-evaluating the drain.
// A closed drain is left alone.
func finishRecordedDrainClose(store beads.GraphStore, bead beads.Bead, opts ProcessOptions) (ControlResult, error) {
	if bead.Status == "closed" {
		return ControlResult{}, nil
	}
	outcome := strings.TrimSpace(bead.Metadata[beadmeta.OutcomeMetadataKey])
	if outcome == "" {
		return ControlResult{}, fmt.Errorf("%w: %s: gc.drain_state %q recorded without gc.outcome", ErrControlGraphMalformed, bead.ID, bead.Metadata[beadmeta.DrainStateMetadataKey])
	}
	return closeDrainControl(store, bead.ID, map[string]string{beadmeta.OutcomeMetadataKey: outcome}, "drain-"+strings.TrimSpace(bead.Metadata[beadmeta.DrainStateMetadataKey]), opts)
}

func closeDrainWithManifest(store beads.GraphStore, beadID string, manifest drainManifest, closeState, outcome, action string, opts ProcessOptions) (ControlResult, error) {
	metadata := map[string]string{
		beadmeta.DrainStateMetadataKey: closeState,
		beadmeta.OutcomeMetadataKey:    outcome,
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return ControlResult{}, err
	}
	metadata[drainManifestMetadataKey] = string(data)
	if err := releaseDrainReservations(store, beadID, manifest, opts); err != nil {
		return ControlResult{}, err
	}
	return closeDrainControl(store, beadID, metadata, action, opts)
}

func buildDrainManifest(bead beads.Bead, parentConvoyID, itemFormula string, members []beads.Bead) drainManifest {
	context := strings.TrimSpace(bead.Metadata[beadmeta.DrainContextMetadataKey])
	if context == "" {
		context = beadmeta.DrainContextSeparate
	}
	rows := make([]drainManifestRow, 0, len(members))
	for i, member := range members {
		unitKey := fmt.Sprintf("drain-unit:%s:%d:%s", bead.ID, i, member.ID)
		rows = append(rows, drainManifestRow{
			Index:       i,
			MemberID:    member.ID,
			UnitKey:     unitKey,
			ItemRootKey: fmt.Sprintf("drain-item-root:%s:%d:%s", bead.ID, i, member.ID),
			Status:      "pending",
		})
	}
	return drainManifest{Version: 1, Context: context, ParentConvoyID: parentConvoyID, Formula: itemFormula, Rows: rows}
}

func orderDrainMembersByDependencies(store beads.GraphStore, members []beads.Bead, opts ProcessOptions) ([]beads.Bead, error) {
	if len(members) < 2 {
		return members, nil
	}
	memberByID := make(map[string]beads.Bead, len(members))
	for _, member := range members {
		memberID := strings.TrimSpace(member.ID)
		if memberID == "" {
			continue
		}
		memberByID[memberID] = member
	}
	blockersByMember := make(map[string]map[string]bool, len(members))
	for _, member := range members {
		memberID := strings.TrimSpace(member.ID)
		if memberID == "" {
			continue
		}
		// A member's dependency edges are co-resident with the member work bead,
		// which may live in a different per-class store than the ambient graph
		// store; resolve the member's owning store (probe-free identity to the
		// ambient store for single-store callers — see drainMemberDepStore)
		// before listing its edges.
		memberStore, err := drainMemberDepStore(store, memberID, opts)
		if err != nil {
			return nil, fmt.Errorf("resolving source dependency store for member %s: %w", memberID, err)
		}
		deps, err := memberStore.DepList(memberID, "down")
		if err != nil {
			return nil, fmt.Errorf("listing source dependencies for member %s: %w", memberID, err)
		}
		for _, dep := range deps {
			if !beads.IsReadyBlockingDependencyType(dep.Type) {
				continue
			}
			blockerID := strings.TrimSpace(dep.DependsOnID)
			if blockerID == "" || blockerID == memberID {
				continue
			}
			if _, ok := memberByID[blockerID]; !ok {
				continue
			}
			if blockersByMember[memberID] == nil {
				blockersByMember[memberID] = make(map[string]bool)
			}
			blockersByMember[memberID][blockerID] = true
		}
	}
	ordered := make([]beads.Bead, 0, len(members))
	emitted := make(map[string]bool, len(members))
	for len(ordered) < len(members) {
		progressed := false
		for _, member := range members {
			memberID := strings.TrimSpace(member.ID)
			if emitted[memberID] {
				continue
			}
			blocked := false
			for blockerID := range blockersByMember[memberID] {
				if !emitted[blockerID] {
					blocked = true
					break
				}
			}
			if blocked {
				continue
			}
			ordered = append(ordered, member)
			emitted[memberID] = true
			progressed = true
		}
		if !progressed {
			cycleMembers := make([]string, 0, len(members)-len(ordered))
			for _, member := range members {
				memberID := strings.TrimSpace(member.ID)
				if memberID != "" && !emitted[memberID] {
					cycleMembers = append(cycleMembers, memberID)
				}
			}
			return nil, fmt.Errorf("source dependency cycle among drain members: %s", strings.Join(cycleMembers, ", "))
		}
	}
	return ordered, nil
}

// walkDrainUnitConvoyLegs visits the stores a drain resolves its OWN unit
// convoys through, stopping at the first leg that answers.
//
// The intent is RoutedWork, not ByID, and that is the whole reason this
// resolution and drainMemberOwningStore's do not share an order. A unit convoy
// is a SYNTHETIC convoy and a synthetic convoy is a WORK bead
// (coordclass.Classify), so the work class is authoritative here and the ambient
// graph binding is only a fallback for rows predating that ruling. Asking the
// binding first gets the wrong answer on a real converged city: cities migrated
// under the previous classification carry an EDGELESS copy of every synthetic
// convoy in their binding (`gc storage migrate` copied the row;
// importInfraSnapshot re-added only the edges whose both endpoints were infra),
// so the binding can answer gc.drain_unit_key with a convoy that has no tracks
// edge and cannot grow one. A drain MEMBER is the opposite case — foreign, class
// unknown — which is why that one plans ByID and leads with the binding.
//
// With no member tail configured — every single-store caller — the plan is the
// one ambient store, so every read through it is the single read it is today.
func walkDrainUnitConvoyLegs(store beads.GraphStore, opts ProcessOptions, visit func(beads.Store) (bool, error)) error {
	topo, err := drainResidency(store, opts)
	if err != nil {
		return err
	}
	plan, err := storeref.Plan(storeref.RoutedWork{}, topo)
	if err != nil {
		return err
	}
	_, err = storeref.Walk(plan, func(leg storeref.Leg) (bool, error) { return visit(leg.Store) })
	return err
}

// drainUnitConvoyStore returns the store a drain MINTS a unit convoy in: the
// store that owns the member the unit convoy exists to track.
//
// That is not a choice among stores, it is the only store that works. A drain
// unit convoy is a SYNTHETIC convoy and a synthetic convoy is a WORK bead
// (coordclass.Classify), which is the same thing the mechanics already require:
// the convoy's whole content is one `tracks` edge to one work member, and
// convoy.TrackItemIn refuses an edge whose member is owned by another class,
// because a dep row cannot reference an id its own store cannot resolve. Minted
// anywhere else the convoy can never track the member it was created for, and
// the drain fails on the very next call.
//
// A member no store can resolve pins the convoy to the WORK class rather than
// falling back to the ambient store. An unresolved member is a supported state,
// not an error — loadDrainManifestMembers synthesizes a placeholder for a member
// deleted mid-drain and trackDrainMember stamps gc.drain_member_unresolved
// instead of writing an edge — so the mint still has to happen, and it still has
// to happen in the class that owns synthetic convoys. Falling back to the ambient
// graph binding would write a work-class bead into the infra ledger, which the
// migration's own equality invariant says never happens.
//
// Only the mint is derived from the member. Lookup by gc.drain_unit_key and
// reload by id go through walkDrainUnitConvoyLegs, because a member's
// resolvability can change between drain passes while the convoy it already
// minted does not move.
//
// With no member tail configured — every single-store caller — it returns the
// work store without any probe (on such a city the drain's own store), so the
// create is the same single-store write it is today, with no extra round-trip.
func drainUnitConvoyStore(store beads.GraphStore, member beads.Bead, opts ProcessOptions) (beads.WorkStore, error) {
	if !opts.MemberTail {
		return opts.Work, nil
	}
	memberID := strings.TrimSpace(member.ID)
	if memberID == "" || convoycore.IsUnresolvedTrackedItem(member) {
		return opts.Work, nil
	}
	var owner beads.Store
	err := walkDrainUnitConvoyLegs(store, opts, func(probe beads.Store) (bool, error) {
		if _, err := probe.Get(memberID); err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		owner = probe
		return true, nil
	})
	if err != nil {
		return beads.WorkStore{}, err
	}
	if owner != nil {
		// owner is the member's store from the federated walk, a raw plan leg
		// until T7; a unit convoy is work class wherever it is minted.
		return beads.WorkStore{Store: owner}, nil
	}
	return opts.Work, nil
}

// drainUnitConvoyByKey finds the unit convoy a previous pass already minted for
// row.UnitKey, and the store that holds it, across every candidate store.
//
// The key is the idempotence token for the mint, so the lookup has to see every
// store the mint could have chosen. Running it against one store re-derived from
// the member is what mints a duplicate: a member that resolved on the pass that
// minted the convoy and does not resolve on the pass that resumes sends the
// lookup to a different store, it misses, and the drain mints a second unit
// convoy for a row that already has one.
func drainUnitConvoyByKey(store beads.GraphStore, unitKey string, opts ProcessOptions) (beads.Bead, beads.Store, bool, error) {
	var (
		found beads.Bead
		owner beads.Store
	)
	err := walkDrainUnitConvoyLegs(store, opts, func(probe beads.Store) (bool, error) {
		existing, err := probe.ListByMetadata(map[string]string{beadmeta.DrainUnitKeyMetadataKey: unitKey}, 0, beads.WithBothTiers)
		if err != nil {
			return false, err
		}
		// Only a convoy is a unit convoy: another bead carrying the key (a
		// task's) is no mint to resume (architecture B).
		for _, b := range existing {
			if b.Type == "convoy" {
				found, owner = b, probe
				return true, nil
			}
		}
		return false, nil
	})
	if err != nil {
		return beads.Bead{}, nil, false, err
	}
	if owner == nil {
		return beads.Bead{}, nil, false, nil
	}
	return found, owner, true, nil
}

func ensureDrainUnitConvoy(store beads.GraphStore, control beads.Bead, parentConvoyID string, count int, row drainManifestRow, member beads.Bead, opts ProcessOptions) (beads.Bead, bool, error) {
	unlock := graphv2.LockKey(row.UnitKey)
	defer unlock()
	existing, existingStore, found, err := drainUnitConvoyByKey(store, row.UnitKey, opts)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: looking up unit convoy for member %s: %w", control.ID, member.ID, err)
	}
	if found {
		// existingStore is the unit convoy's owner from the federated walk, a raw
		// store until T7; unit convoys are work class.
		if err := ensureDrainUnitTrack(beads.WorkStore{Store: existingStore}, control.ID, existing.ID, member); err != nil {
			return beads.Bead{}, false, err
		}
		return existing, false, nil
	}
	unitStore, err := drainUnitConvoyStore(store, member, opts)
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: resolving the store for member %s: %w", control.ID, member.ID, err)
	}
	metadata := map[string]string{
		beadmeta.SyntheticMetadataKey:         "true",
		beadmeta.SyntheticKindMetadataKey:     drainUnitConvoySyntheticKind,
		beadmeta.ParentConvoyIDMetadataKey:    parentConvoyID,
		beadmeta.DrainControlIDMetadataKey:    control.ID,
		beadmeta.DrainIndexMetadataKey:        strconv.Itoa(row.Index),
		beadmeta.DrainCountMetadataKey:        strconv.Itoa(count),
		beadmeta.DrainMemberIDMetadataKey:     member.ID,
		beadmeta.DrainMemberAccessMetadataKey: drainMemberAccess(control),
		beadmeta.DrainUnitKeyMetadataKey:      row.UnitKey,
	}
	created, err := unitStore.Create(beads.Bead{
		Title:    fmt.Sprintf("drain unit %d for %s", row.Index, member.ID),
		Type:     "convoy",
		Priority: member.Priority,
		Metadata: metadata,
	})
	if err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: creating unit convoy for member %s: %w", control.ID, member.ID, err)
	}
	if err := trackDrainMember(unitStore, created.ID, member); err != nil {
		return beads.Bead{}, false, fmt.Errorf("%s: tracking member %s from unit convoy %s: %w", control.ID, member.ID, created.ID, err)
	}
	return created, true, nil
}

// reloadDrainUnitConvoy re-reads a unit convoy a previous pass already minted,
// by the convoy's OWN id, exactly as loadDrainManifestMembers re-reads a member
// by its own id.
//
// Re-deriving the store from the member instead is unstable across passes, and
// that instability is a permanent quarantine rather than a retry. The manifest
// persists row.UnitConvoyID but not the store that answered when it was minted,
// so a member that resolves on the minting pass and not on the resuming pass —
// a hard delete between passes, which the drain otherwise tolerates by design —
// sends the reload to a different store, Get reports a convoy that exists as
// missing, and a not-found is not a transient controller error, so the caller
// quarantines the control instead of retrying it.
//
// With no member tail configured this is the same single store.Get it has
// always been, including its error text.
func reloadDrainUnitConvoy(store beads.GraphStore, unitConvoyID string, opts ProcessOptions) (beads.Bead, error) {
	if !opts.MemberTail {
		return store.Get(unitConvoyID)
	}
	var reloaded beads.Bead
	found := false
	err := walkDrainUnitConvoyLegs(store, opts, func(probe beads.Store) (bool, error) {
		bead, err := probe.Get(unitConvoyID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				return false, nil
			}
			return false, err
		}
		reloaded, found = bead, true
		return true, nil
	})
	if err != nil {
		return beads.Bead{}, err
	}
	if !found {
		return beads.Bead{}, fmt.Errorf("reloading drain unit convoy %s: %w", unitConvoyID, beads.ErrNotFound)
	}
	return reloaded, nil
}

func ensureDrainUnitTrack(store beads.WorkStore, controlID, unitConvoyID string, member beads.Bead) error {
	memberID := strings.TrimSpace(member.ID)
	hasTrack, err := convoycore.HasTrack(store, unitConvoyID, memberID)
	if err != nil {
		return fmt.Errorf("%s: checking unit convoy %s track for member %s: %w", controlID, unitConvoyID, memberID, err)
	}
	if hasTrack {
		return nil
	}
	if err := trackDrainMember(store, unitConvoyID, member); err != nil {
		return fmt.Errorf("%s: repairing unit convoy %s track for member %s: %w", controlID, unitConvoyID, memberID, err)
	}
	return nil
}

func trackDrainMember(store beads.WorkStore, unitConvoyID string, member beads.Bead) error {
	if convoycore.IsUnresolvedTrackedItem(member) {
		return store.SetMetadata(unitConvoyID, beadmeta.DrainMemberUnresolvedMetadataKey, "true")
	}
	return convoycore.TrackItemIn(convoycore.MemberClasses{Convoy: store}, unitConvoyID, member.ID)
}

func ensureDrainItemRoot(store beads.GraphStore, control, unit, member beads.Bead, count int, row *drainManifestRow, itemFormula string, parentVars map[string]string, blockerIDs []string, opts ProcessOptions) (string, bool, error) {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	storeMolecule := beads.GraphMolecule(store)
	unlock := graphv2.LockKey(row.ItemRootKey)
	defer unlock()
	if err := closeFailedDrainItemRoots(store, control.ID, row.ItemRootKey); err != nil {
		return "", false, err
	}
	existing, err := sourceworkflow.KeyedRoots(storeMolecule, beadmeta.ItemRootKeyMetadataKey, row.ItemRootKey, beads.IncludeClosed, beads.WithBothTiers)
	if err != nil {
		return "", false, fmt.Errorf("%s: looking up item root %s: %w", control.ID, row.ItemRootKey, err)
	}
	for _, candidate := range existing {
		if candidate.Metadata[beadmeta.MoleculeFailedMetadataKey] == "true" {
			continue
		}
		return candidate.ID, false, nil
	}
	vars := make(map[string]string, len(parentVars))
	for key, value := range parentVars {
		switch strings.TrimSpace(key) {
		case "", graphv2.ConvoyIDVar, "issue", "bead_id":
			continue
		default:
			vars[strings.TrimSpace(key)] = value
		}
	}
	vars[graphv2.ConvoyIDVar] = unit.ID
	if !convoycore.IsUnresolvedTrackedItem(member) && strings.TrimSpace(member.ID) != "" {
		// Deprecated one-release compat alias (#2941): item formulas that
		// still reference {{issue}} resolve it to the unit's tracked member.
		vars[graphv2.LegacyIssueVar] = member.ID
	}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(context.Background(), itemFormula, opts.FormulaSearchPaths, vars)
	if err != nil {
		return "", false, fmt.Errorf("%w: %s: compiling drain item formula %q: %w", errDrainInvalidItemFormula, control.ID, itemFormula, err)
	}
	if !isGraphV2WorkflowRecipe(recipe) {
		return "", false, fmt.Errorf("%w: %s: drain item formula %q must declare the formulas v2 contract ([requires] formula_compiler = \">=2.0.0\")", errDrainInvalidItemFormula, control.ID, itemFormula)
	}
	if err := molecule.ValidateRecipeRuntimeVars(recipe, molecule.Options{Vars: vars}); err != nil {
		return "", false, fmt.Errorf("%w: %s: validating drain item formula %q: %w", errDrainInvalidItemFormula, control.ID, itemFormula, err)
	}
	runtimeVars := drainItemRuntimeVars(recipe, vars)
	stampDrainItemRecipe(recipe, control, unit, member, count, row, itemFormula, runtimeVars)
	if opts.PrepareRecipe != nil {
		if err := opts.PrepareRecipe(recipe, control); err != nil {
			return "", false, fmt.Errorf("%w: %s: preparing drain item formula %q: %w", errDrainInvalidItemFormula, control.ID, itemFormula, err)
		}
	}
	runRootID := strings.TrimSpace(control.Metadata[beadmeta.RootBeadIDMetadataKey])
	runRoot, err := getRootInView(store, runRootID, opts)
	if err != nil {
		return "", false, fmt.Errorf("%s: loading workflow root %q for drain item launch metadata: %w", control.ID, runRootID, err)
	}
	result, err := molecule.Instantiate(context.Background(), storeMolecule, recipe, molecule.Options{
		Vars:             runtimeVars,
		ExternalDeps:     drainWorkflowExternalDeps(recipe, blockerIDs),
		PriorityOverride: member.Priority,
		RootMetadata:     drainItemRootMetadata(runRoot),
	})
	if err != nil {
		if cleanupErr := closeFailedDrainItemRoots(store, control.ID, row.ItemRootKey); cleanupErr != nil {
			err = errors.Join(err, cleanupErr)
		}
		if controllerSpawnBoundaryPending(store, control.ID, err, opts) {
			return "", false, ErrControlPending
		}
		return "", false, fmt.Errorf("%s: instantiating drain item formula %q: %w", control.ID, itemFormula, err)
	}
	return result.RootID, true, nil
}

// drainItemRootMetadata returns the launch facts an item workflow inherits
// from runRoot, the run that owns the drain control. Each item formula is
// instantiated as its own self-rooted workflow, so anything resolved through
// the item root rather than the outer run root would otherwise lose them. Only
// the run root's gc.initiator is inherited; nothing is stamped when the run
// carries none.
func drainItemRootMetadata(runRoot beads.Bead) map[string]string {
	initiator := strings.TrimSpace(runRoot.Metadata[beadmeta.InitiatorMetadataKey])
	if initiator == "" {
		return nil
	}
	return map[string]string{beadmeta.InitiatorMetadataKey: initiator}
}

func drainWorkflowExternalDeps(recipe *formula.Recipe, blockerIDs []string) []molecule.ExternalDep {
	if recipe == nil || len(recipe.Steps) == 0 || len(blockerIDs) == 0 {
		return nil
	}
	seen := make(map[string]bool)
	var deps []molecule.ExternalDep
	for _, step := range recipe.Steps {
		stepID := strings.TrimSpace(step.ID)
		if stepID == "" {
			continue
		}
		for _, blockerID := range blockerIDs {
			blockerID = strings.TrimSpace(blockerID)
			if blockerID == "" {
				continue
			}
			key := stepID + "\x00" + blockerID
			if seen[key] {
				continue
			}
			seen[key] = true
			deps = append(deps, molecule.ExternalDep{
				StepID:      stepID,
				DependsOnID: blockerID,
				Type:        "blocks",
			})
		}
	}
	return deps
}

func drainItemRuntimeVars(recipe *formula.Recipe, vars map[string]string) map[string]string {
	return graphv2.EffectiveRecipeRuntimeVars(recipe, vars)
}

func closeFailedDrainItemRoots(store beads.GraphStore, controlID, itemRootKey string) error {
	// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
	storeMolecule := beads.GraphMolecule(store)
	itemRootKey = strings.TrimSpace(itemRootKey)
	if store == (beads.GraphStore{}) || itemRootKey == "" {
		return nil
	}
	matches, err := sourceworkflow.KeyedRoots(storeMolecule, beadmeta.ItemRootKeyMetadataKey, itemRootKey, beads.WithBothTiers)
	if err != nil {
		return fmt.Errorf("%s: looking up failed drain item roots for key %s: %w", controlID, itemRootKey, err)
	}
	for _, root := range matches {
		if root.Status == "closed" || root.Metadata[beadmeta.MoleculeFailedMetadataKey] != "true" {
			continue
		}
		if _, err := sourceworkflow.CloseWorkflowSubtree(storeMolecule, root.ID); err != nil {
			return fmt.Errorf("%s: closing failed drain item root %s: %w", controlID, root.ID, err)
		}
	}
	return nil
}

func isGraphV2WorkflowRecipe(recipe *formula.Recipe) bool {
	if recipe == nil {
		return false
	}
	root := recipe.RootStep()
	return root != nil && root.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow && root.Metadata[beadmeta.FormulaContractMetadataKey] == beadmeta.FormulaContractGraphV2
}

func stampDrainItemRecipe(recipe *formula.Recipe, control, unit, member beads.Bead, count int, row *drainManifestRow, itemFormula string, vars map[string]string) {
	if recipe == nil || len(recipe.Steps) == 0 {
		return
	}
	root := &recipe.Steps[0]
	if root.Metadata == nil {
		root.Metadata = make(map[string]string)
	}
	root.Metadata[beadmeta.InputConvoyIDMetadataKey] = unit.ID
	root.Metadata[beadmeta.DrainControlIDMetadataKey] = control.ID
	root.Metadata[beadmeta.DrainIndexMetadataKey] = strconv.Itoa(row.Index)
	root.Metadata[beadmeta.DrainCountMetadataKey] = strconv.Itoa(count)
	root.Metadata[beadmeta.DrainMemberIDMetadataKey] = member.ID
	root.Metadata[beadmeta.DrainMemberAccessMetadataKey] = drainMemberAccess(control)
	root.Metadata[beadmeta.ItemRootKeyMetadataKey] = row.ItemRootKey
	root.Metadata[beadmeta.Graphv2RootKeyMetadataKey] = graphv2.RootKey(unit.ID, itemFormula, vars, "drain", control.ID+":"+member.ID)
	if metadata := graphv2.RuntimeVarsMetadata(vars); metadata != "" {
		root.Metadata[graphv2.RuntimeVarsMetadataKey] = metadata
	}
	workDir := strings.TrimSpace(member.Metadata[beadmeta.WorkDirMetadataKey])
	if workDir == "" {
		workDir = strings.TrimSpace(member.Metadata[beadmeta.LegacyWorkDirMetadataKey])
	}
	if workDir != "" {
		for i := range recipe.Steps {
			step := &recipe.Steps[i]
			if step.Metadata == nil {
				step.Metadata = make(map[string]string)
			}
			step.Metadata[beadmeta.WorkDirMetadataKey] = workDir
			step.Metadata[beadmeta.LegacyWorkDirMetadataKey] = workDir
		}
	}
	if strings.TrimSpace(control.Metadata[beadmeta.DrainContextMetadataKey]) == beadmeta.DrainContextShared {
		group := sharedDrainContinuationGroup(control)
		for i := range recipe.Steps {
			step := &recipe.Steps[i]
			if !isSharedDrainExecutableStep(step) {
				continue
			}
			if step.Metadata == nil {
				step.Metadata = make(map[string]string)
			}
			step.Metadata[beadmeta.ContinuationGroupMetadataKey] = group
			step.Metadata[beadmeta.SessionAffinityMetadataKey] = "require"
		}
	}
}

// isSharedDrainExecutableStep reports whether a drain item recipe step is
// worker-executable work that should carry shared-drain continuation
// metadata (gc.continuation_group, gc.session_affinity). Control-dispatcher
// steps (beadmeta.ControlKinds) and workflow-topology anchors
// (beadmeta.WorkflowTopologyKinds) are infrastructure the control dispatcher
// or graph routing owns, never session-affine worker work, so they are
// excluded.
func isSharedDrainExecutableStep(step *formula.RecipeStep) bool {
	if step == nil {
		return false
	}
	kind := ""
	if step.Metadata != nil {
		kind = strings.TrimSpace(step.Metadata[beadmeta.KindMetadataKey])
	}
	return !beadmeta.IsControlKind(kind) && !slices.Contains(beadmeta.WorkflowTopologyKinds, kind)
}

func sharedDrainContinuationGroup(control beads.Bead) string {
	group := "drain:" + control.ID
	if suffix := strings.TrimSpace(control.Metadata[beadmeta.DrainContinuationGroupMetadataKey]); suffix != "" {
		group += ":" + suffix
	}
	return group
}

type drainReservationError struct {
	ControlID string
	MemberID  string
	Owner     string
}

func (e drainReservationError) Error() string {
	return fmt.Sprintf("%s: member %s already reserved by drain %s", e.ControlID, e.MemberID, e.Owner)
}

// reserveDrainMember claims a member for exclusive drain access by stamping the
// reservation metadata on the member bead. The member is a work bead that may
// live in the work-class store rather than the primary graph store, so both the
// reservation read and write route to the member's owning store
// (drainMemberOwningStore). On origin/main the owning store is the single store,
// matching the pre-seam store.Get/store.SetMetadata behavior exactly.
//
// A reservation naming another drain control conflicts only while that
// control is open. Its own terminal paths release the reservation, but a
// control closed from outside (a force-deleted convoy, a canceled run) or
// purged never does, so a closed or missing owner is taken over with a write
// fenced on the stale value. The reservation guards the member until the
// owner's item work for it finishes, and closing the control from outside does
// not always stop that work: while an item workflow the owner launched for the
// member is still open, the drain waits for it (awaitDeadDrainItemWork)
// instead of launching item work beside it.
func reserveDrainMember(store beads.GraphStore, control, member beads.Bead, opts ProcessOptions) error {
	if drainMemberAccess(control) != beadmeta.DrainMemberAccessExclusive {
		return nil
	}
	memberStore, err := drainMemberOwningStore(store, member.ID, opts)
	if err != nil {
		return fmt.Errorf("%s: resolving exclusive drain member store for %s: %w", control.ID, member.ID, err)
	}
	current, err := memberStore.Get(member.ID)
	if err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("%s: loading exclusive drain member %s: %w", control.ID, member.ID, err)
	}
	stored := current.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]
	owner := strings.TrimSpace(stored)
	if owner == control.ID {
		return nil
	}
	if owner == "" {
		return claimDrainReservation(memberStore, control, member, stored)
	}
	released, ownerState, err := drainReservationOwnerReleased(store, owner, opts)
	if err != nil {
		return fmt.Errorf("%s: checking reservation owner %s of drain member %s: %w", control.ID, owner, member.ID, err)
	}
	if !released {
		return drainReservationError{ControlID: control.ID, MemberID: member.ID, Owner: owner}
	}
	if err := awaitDeadDrainItemWork(store, control, member.ID, owner, ownerState, opts); err != nil {
		return err
	}
	if err := claimDrainReservation(memberStore, control, member, stored); err != nil {
		return err
	}
	opts.tracef("process-control bead=%s kind=drain reservation-takeover member=%s stale_owner=%s owner_state=%s", control.ID, member.ID, owner, ownerState)
	return nil
}

// awaitDeadDrainItemWork returns nil once dead drain control owner has no open
// item workflow for memberID, so its reservation on the member may be taken
// over. While one is open it returns a wait (ErrControlPending), parked the
// way dispatch waits on live work (the ralph iteration gate, a drain's own
// item roots): a blocking edge from control onto the open root takes the
// drain out of the ready set until the root closes, the close re-runs it, and
// the edge names what it waits on. Re-entry finds the edge in place and
// writes nothing. Only a root in a store other than the drain's own (an owner
// minted before a class split keeps its roots in the work store) cannot be
// named by an edge; that wait is re-checked on each pass instead.
//
// A failed write of the edge is returned as an error, never as the wait: the
// reservation paths classify it like any other store failure, retrying a
// transient one on a later pass (retryableDrainReservationError).
func awaitDeadDrainItemWork(store beads.GraphStore, control beads.Bead, memberID, owner, ownerState string, opts ProcessOptions) error {
	rootID, local, err := openDrainItemRoot(store, owner, memberID, opts)
	if err != nil {
		return fmt.Errorf("%s: checking the item work of %s reservation owner %s on drain member %s: %w", control.ID, ownerState, owner, memberID, err)
	}
	if rootID == "" {
		return nil
	}
	if local {
		if err := ensureBlockingDependencyWithRetry(store, control.ID, rootID); err != nil {
			return fmt.Errorf("%s: blocking on item workflow %s of %s reservation owner %s on drain member %s: %w", control.ID, rootID, ownerState, owner, memberID, err)
		}
	}
	opts.tracef("process-control bead=%s kind=drain reservation-wait member=%s stale_owner=%s owner_state=%s open_item_root=%s parked=%t", control.ID, memberID, owner, ownerState, rootID, local)
	return fmt.Errorf("%s: drain member %s stays reserved by %s drain %s while its item workflow %s is open: %w", control.ID, memberID, ownerState, owner, rootID, ErrControlPending)
}

// drainReservationOwnerReleased reports whether a reservation naming owner
// (another drain control) is dead: the drain's residency frame holds owner as
// a closed bead, or holds no bead with that id at all. Any other status is a
// live owner. A lookup that could not be completed is an error, never a
// release. state names what was observed ("closed", "missing", or the live
// owner's status) for tracing.
func drainReservationOwnerReleased(store beads.GraphStore, owner string, opts ProcessOptions) (released bool, state string, err error) {
	row, found, err := resolveDrainMember(store, owner, opts)
	if err != nil {
		return false, "", err
	}
	if !found {
		return true, "missing", nil
	}
	if row.Bead.Status == "closed" {
		return true, "closed", nil
	}
	return false, row.Bead.Status, nil
}

// openDrainItemRoot returns the id of an item workflow root that drain control
// owner launched for memberID and that is still open, or "" when there is
// none. The roots carry both ids (stampDrainItemRecipe) and are listed across
// the drain's residency frame, because an owner minted before a class split
// keeps its roots in the work store. The unit convoys a drain mints carry the
// same two ids; only workflow roots are item work. Each candidate is re-read by
// id through the frame, so the row that answers is the one resolveDrainMember
// serves: a frozen copy the split kept in the work store, open for good, does
// not outvote a live row the binding has closed. local reports whether that
// row lives in store, the drain's own store, where an edge can name the root.
func openDrainItemRoot(store beads.GraphStore, owner, memberID string, opts ProcessOptions) (rootID string, local bool, err error) {
	topo, err := drainResidency(store, opts)
	if err != nil {
		return "", false, err
	}
	plan, err := storeref.Plan(storeref.RoutedWork{}, topo)
	if err != nil {
		return "", false, err
	}
	query := beads.ListQuery{
		Metadata: map[string]string{
			beadmeta.DrainControlIDMetadataKey: owner,
			beadmeta.DrainMemberIDMetadataKey:  memberID,
		},
		TierMode: beads.TierBoth,
	}
	candidates, err := storeref.TypedUnion(plan, func(b beads.Bead) string { return b.ID }, func(leg storeref.TypedLeg) ([]beads.Bead, error) {
		return leg.Reader.List(query)
	})
	if err != nil {
		return "", false, err
	}
	for _, candidate := range candidates.Items {
		if !sourceworkflow.IsWorkflowRoot(candidate) {
			continue
		}
		row, found, err := resolveDrainMember(store, candidate.ID, opts)
		if err != nil {
			return "", false, err
		}
		if found && row.Bead.Status != "closed" {
			return candidate.ID, beads.SameStore(row.Store, store), nil
		}
	}
	return "", false, nil
}

// claimDrainReservation replaces the reservation value expected (empty, or a
// released owner's id) with control.ID. When the member's owning store
// resolves a conditional writer (beads.conditional_writes auto or require on
// a capable store), the claim is a value-CAS fenced on expected so two racing
// drains cannot both observe the same slot and both stamp; otherwise it is
// the legacy unconditional write. A require-mode refusal surfaces as-is — the
// drain fails closed rather than issuing an unconditional claim.
func claimDrainReservation(memberStore beads.Store, control, member beads.Bead, expected string) error {
	writer, _, err := beads.ResolveConditionalWriter(memberStore)
	if err != nil {
		return fmt.Errorf("%s: reserving drain member %s: %w", control.ID, member.ID, err)
	}
	if writer == nil {
		return memberStore.SetMetadata(member.ID, beadmeta.ExclusiveDrainReservationMetadataKey, control.ID)
	}
	return claimDrainReservationCAS(memberStore, writer, control, member, expected)
}

// claimDrainReservationCAS fences the claim on the observed value expected
// (empty, or a released owner's id). A failed CAS is an observation, never a
// loss verdict by itself: the reservation value identifies its writer
// (control.ID), so the claim re-reads and re-decides — our own value means
// self-win (idempotent re-entry, or our own committed-but-unacknowledged
// write on an ambiguous transport error); a value still equal to expected
// means a spurious conflict (cross-key revision interference on stores that
// emulate value-CAS over a whole-bead fence), re-issued once before
// surfacing; a slot released to empty meanwhile is re-issued against the
// empty value; anything else is a genuine competing reservation. A value that
// changed under the claim was written by a drain that was open when it
// reserved, so it is never taken over here; a later pass re-checks it.
func claimDrainReservationCAS(memberStore beads.Store, writer beads.ConditionalWriter, control, member beads.Bead, expected string) error {
	const claimAttempts = 2
	var lastErr error
	for attempt := 1; attempt <= claimAttempts; attempt++ {
		ok, casErr := writer.CompareAndSetMetadataKey(member.ID, beadmeta.ExclusiveDrainReservationMetadataKey, expected, control.ID)
		if ok {
			return nil
		}
		lastErr = casErr
		current, getErr := memberStore.Get(member.ID)
		if getErr != nil {
			if casErr != nil {
				return fmt.Errorf("%s: reserving drain member %s: %w", control.ID, member.ID, casErr)
			}
			return fmt.Errorf("%s: re-reading drain member %s after conditional claim: %w", control.ID, member.ID, getErr)
		}
		stored := current.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]
		switch owner := strings.TrimSpace(stored); {
		case owner == control.ID:
			// Self-win: the value is ours — an ambiguous transport error whose
			// write committed, or a concurrent re-entry of this same drain.
			return nil
		case owner == "":
			// Released (or never stamped): the remaining attempt claims the
			// empty slot as observed.
			expected = stored
		case owner != strings.TrimSpace(expected):
			return drainReservationError{ControlID: control.ID, MemberID: member.ID, Owner: owner}
		}
		// The slot still holds the value the claim is fenced on: a spurious
		// conflict. A non-precondition error is surfaced (transport/exhaustion
		// — the level-triggered pass retries); a precondition/value-loss gets
		// one bounded re-issue.
		if casErr != nil && !beads.IsPreconditionFailed(casErr) {
			return fmt.Errorf("%s: reserving drain member %s: %w", control.ID, member.ID, casErr)
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("conditional claim kept losing against reservation value %q", expected)
	}
	return fmt.Errorf("%s: reserving drain member %s: %w", control.ID, member.ID, lastErr)
}

func reserveDrainMembers(store beads.GraphStore, control beads.Bead, members []beads.Bead, opts ProcessOptions) error {
	for _, member := range members {
		if err := reserveDrainMember(store, control, member, opts); err != nil {
			return err
		}
	}
	return nil
}

func releaseDrainReservations(store beads.GraphStore, controlID string, manifest drainManifest, opts ProcessOptions) error {
	controlID = strings.TrimSpace(controlID)
	if store == (beads.GraphStore{}) || controlID == "" {
		return nil
	}
	seen := make(map[string]bool, len(manifest.Rows))
	for _, row := range manifest.Rows {
		memberID := strings.TrimSpace(row.MemberID)
		if memberID == "" || seen[memberID] {
			continue
		}
		seen[memberID] = true
		memberStore, err := drainMemberOwningStore(store, memberID, opts)
		if err != nil {
			return fmt.Errorf("%s: resolving drain member store for %s: %w", controlID, memberID, err)
		}
		if err := releaseDrainReservation(memberStore, controlID, memberID); err != nil {
			return err
		}
	}
	return nil
}

// releaseDrainReservation clears this control's reservation on one member.
// The fenced form is symmetric with the claim: CAS(controlID → ""), and
// LOSING that CAS is the correct outcome — the member was already re-claimed
// by a successor drain, which is precisely the case where clearing it would
// clobber; the loss is never retried. The legacy form preserves the original
// read-verify-clear byte-for-byte.
func releaseDrainReservation(memberStore beads.Store, controlID, memberID string) error {
	writer, _, err := beads.ResolveConditionalWriter(memberStore)
	if err != nil {
		return err
	}
	if writer == nil {
		member, err := memberStore.Get(memberID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				return nil
			}
			return fmt.Errorf("%s: loading drain member %s for reservation release: %w", controlID, memberID, err)
		}
		if strings.TrimSpace(member.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]) != controlID {
			return nil
		}
		if err := memberStore.SetMetadata(memberID, beadmeta.ExclusiveDrainReservationMetadataKey, ""); err != nil {
			return fmt.Errorf("%s: releasing drain reservation on %s: %w", controlID, memberID, err)
		}
		return nil
	}
	ok, casErr := writer.CompareAndSetMetadataKey(memberID, beadmeta.ExclusiveDrainReservationMetadataKey, controlID, "")
	if ok {
		return nil
	}
	if casErr == nil || beads.IsPreconditionFailed(casErr) {
		// Value loss or revision conflict: we no longer own the slot (already
		// cleared, or a successor re-claimed it). Clearing now would clobber —
		// the loss IS the release goal being moot.
		return nil
	}
	if errors.Is(casErr, beads.ErrNotFound) {
		return nil
	}
	// Ambiguous transport errors may have committed our clear: verify before
	// surfacing (§9.3 — never conclude from the error alone).
	if member, getErr := memberStore.Get(memberID); getErr == nil {
		if strings.TrimSpace(member.Metadata[beadmeta.ExclusiveDrainReservationMetadataKey]) != controlID {
			return nil
		}
	} else if errors.Is(getErr, beads.ErrNotFound) {
		return nil
	}
	return fmt.Errorf("%s: releasing drain reservation on %s: %w", controlID, memberID, casErr)
}

// retryableDrainReservationError reports whether a reservation failure is a
// level-triggered re-entry class rather than a terminal drain disposition.
// Conditional-write contention (bounded-CAS exhaustion), a runtime capability
// latch (the next resolve degrades under auto), transport-transient store
// errors, and a member still held by a dead owner's open item work
// (ErrControlPending) all heal on a later pass. A genuine competing owner
// (drainReservationError) and a require-mode policy refusal stay terminal —
// the first is the drain's designed skip/fail outcome, the second is
// fail-closed by contract.
func retryableDrainReservationError(err error) bool {
	var re drainReservationError
	if errors.As(err, &re) {
		return false
	}
	if beads.IsConditionalWritesRequired(err) {
		return false
	}
	return errors.Is(err, ErrControlPending) || beads.IsCASRetriesExhausted(err) || beads.IsConditionalWriteUnsupported(err) || IsTransientControllerError(err)
}

func closeDrainReservationFailure(store beads.GraphStore, bead beads.Bead, manifest drainManifest, err error, opts ProcessOptions) (ControlResult, error) {
	var reservationErr drainReservationError
	failureReason := "exclusive_reservation_failed"
	metadata := map[string]string{
		beadmeta.DrainStateMetadataKey:    beadmeta.DrainStateFailed,
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey: failureReason,
	}
	if errors.As(err, &reservationErr) {
		failureReason = "exclusive_reservation_conflict"
		metadata[beadmeta.FailureReasonMetadataKey] = "exclusive_reservation_conflict"
		metadata[beadmeta.FailureSubjectMetadataKey] = reservationErr.MemberID
		metadata[beadmeta.FailureOwnerMetadataKey] = reservationErr.Owner
	}
	if closeErr := closeOpenDrainItemRoots(store, &manifest, failureReason); closeErr != nil {
		return ControlResult{}, fmt.Errorf("%s: closing partial drain item roots after %w: %w", bead.ID, err, closeErr)
	}
	data, marshalErr := json.Marshal(manifest)
	if marshalErr != nil {
		return ControlResult{}, marshalErr
	}
	metadata[drainManifestMetadataKey] = string(data)
	if releaseErr := releaseDrainReservations(store, bead.ID, manifest, opts); releaseErr != nil {
		return ControlResult{}, fmt.Errorf("%s: releasing reservations after %w: %w", bead.ID, err, releaseErr)
	}
	result, closeErr := closeDrainControl(store, bead.ID, metadata, "drain-reservation-failed", opts)
	if closeErr != nil {
		return ControlResult{}, fmt.Errorf("%s: closing reservation-failed drain after %w: %w", bead.ID, err, closeErr)
	}
	return result, nil
}

func closeDrainItemFormulaFailure(store beads.GraphStore, bead beads.Bead, manifest drainManifest, err error, opts ProcessOptions) (ControlResult, error) {
	failureReason := "invalid_drain_item_formula"
	failureSubject := manifest.Formula
	var groupErr *graphroute.IndependentStepsGroupError
	if errors.As(err, &groupErr) {
		// A shared drain stamps a continuation group on every item step, and a
		// one-shot pool cannot honor it (ga-sj2h8f.1). Name that conflict
		// apart from a broken item formula, with the offending step as subject.
		failureReason = "drain_item_one_shot_continuation_group"
		failureSubject = groupErr.StepID
	}
	if closeErr := closeOpenDrainItemRoots(store, &manifest, failureReason); closeErr != nil {
		return ControlResult{}, fmt.Errorf("%s: closing partial drain item roots after %w: %w", bead.ID, err, closeErr)
	}
	markIncompleteDrainRowsFailed(&manifest, failureReason)
	data, marshalErr := json.Marshal(manifest)
	if marshalErr != nil {
		return ControlResult{}, marshalErr
	}
	metadata := map[string]string{
		beadmeta.DrainStateMetadataKey:    beadmeta.DrainStateFailed,
		beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
		beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
		beadmeta.FailureReasonMetadataKey: failureReason,
		drainManifestMetadataKey:          string(data),
	}
	if failureSubject != "" {
		metadata[beadmeta.FailureSubjectMetadataKey] = failureSubject
	}
	if releaseErr := releaseDrainReservations(store, bead.ID, manifest, opts); releaseErr != nil {
		return ControlResult{}, fmt.Errorf("%s: releasing reservations after %w: %w", bead.ID, err, releaseErr)
	}
	result, closeErr := closeDrainControl(store, bead.ID, metadata, "drain-failed", opts)
	if closeErr != nil {
		return ControlResult{}, fmt.Errorf("%s: closing invalid-item-formula drain after %w: %w", bead.ID, err, closeErr)
	}
	return result, nil
}

func markIncompleteDrainRowsFailed(manifest *drainManifest, failureReason string) {
	if manifest == nil {
		return
	}
	for i := range manifest.Rows {
		row := &manifest.Rows[i]
		if row.Status == "succeeded" || row.OutcomeKind == beadmeta.OutcomePass {
			continue
		}
		row.Status = "failed"
		if row.OutcomeKind == "" {
			row.OutcomeKind = beadmeta.OutcomeFail
		}
		if row.Failure == "" {
			row.Failure = failureReason
		}
	}
}

func closeOpenDrainItemRoots(store beads.GraphStore, manifest *drainManifest, failureReason string) error {
	if manifest == nil {
		return nil
	}
	for i := range manifest.Rows {
		row := &manifest.Rows[i]
		rootID := strings.TrimSpace(row.ItemRootID)
		if rootID == "" {
			continue
		}
		root, err := store.Get(rootID)
		if err != nil {
			if errors.Is(err, beads.ErrNotFound) {
				continue
			}
			return fmt.Errorf("loading drain item root %s: %w", rootID, err)
		}
		if root.Status == "closed" {
			recordDrainRowOutcome(row, root)
			continue
		}
		row.OutcomeBead = rootID
		row.OutcomeKind = beadmeta.OutcomeFail
		row.Failure = failureReason
		// store may hold a graph or a v1 work molecule: a relabel until the T7 Molecule intent (typed-store T5a).
		if _, err := sourceworkflow.CloseWorkflowSubtree(beads.GraphMolecule(store), rootID); err != nil {
			return fmt.Errorf("closing drain item workflow subtree %s: %w", rootID, err)
		}
		if err := store.SetMetadataBatch(rootID, map[string]string{
			beadmeta.OutcomeMetadataKey:       beadmeta.OutcomeFail,
			beadmeta.FailureClassMetadataKey:  beadmeta.FailureClassHard,
			beadmeta.FailureReasonMetadataKey: failureReason,
		}); err != nil {
			return fmt.Errorf("marking drain item root %s failed: %w", rootID, err)
		}
		row.Status = "failed"
	}
	return nil
}

func persistDrainManifest(store beads.GraphStore, beadID string, manifest drainManifest, metadata map[string]string) error {
	metadata, err := withDrainManifest(manifest, metadata)
	if err != nil {
		return err
	}
	return store.SetMetadataBatch(beadID, metadata)
}

// persistChangedDrainManifest is persistDrainManifest at the top of a pass,
// judged against bead as that pass read it: a drain that already carries the
// manifest and every value in metadata is not written. A drain re-entering
// with nothing changed, still waiting to reserve a member, then writes nothing
// and emits no bead.updated event.
func persistChangedDrainManifest(store beads.GraphStore, bead beads.Bead, manifest drainManifest, metadata map[string]string) error {
	metadata, err := withDrainManifest(manifest, metadata)
	if err != nil {
		return err
	}
	for key, value := range metadata {
		if bead.Metadata[key] != value {
			return store.SetMetadataBatch(bead.ID, metadata)
		}
	}
	return nil
}

// withDrainManifest returns metadata, allocated when nil, with manifest
// marshaled under the drain manifest key.
func withDrainManifest(manifest drainManifest, metadata map[string]string) (map[string]string, error) {
	data, err := json.Marshal(manifest)
	if err != nil {
		return nil, err
	}
	if metadata == nil {
		metadata = make(map[string]string, 1)
	}
	metadata[drainManifestMetadataKey] = string(data)
	return metadata, nil
}

func parseDrainManifest(raw string) (drainManifest, error) {
	var manifest drainManifest
	if strings.TrimSpace(raw) == "" {
		return manifest, fmt.Errorf("manifest is empty")
	}
	if err := json.Unmarshal([]byte(raw), &manifest); err != nil {
		return manifest, err
	}
	return manifest, nil
}

// DrainParentConvoyID returns the convoy the drain control took as its input:
// the gc.drain_parent_convoy_id it stamps once it has expanded, or else the
// parent convoy of the manifest it persists as soon as it starts expanding
// (the only record a shared drain that closed with no rows leaves). A drain
// takes the convoy its workflow root's gc.input_convoy_id names, so this is
// that id as the drain read it. It is "" for a control that has not started
// expanding or whose manifest does not parse.
func DrainParentConvoyID(control beads.Bead) string {
	if id := strings.TrimSpace(control.Metadata[beadmeta.DrainParentConvoyIDMetadataKey]); id != "" {
		return id
	}
	manifest, err := parseDrainManifest(control.Metadata[drainManifestMetadataKey])
	if err != nil {
		return ""
	}
	return strings.TrimSpace(manifest.ParentConvoyID)
}

func drainMaxUnits(bead beads.Bead) (int, error) {
	raw := strings.TrimSpace(bead.Metadata[beadmeta.DrainMaxUnitsMetadataKey])
	if raw == "" {
		return defaultDrainMaxUnits, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > defaultDrainMaxUnits {
		return 0, fmt.Errorf("%s: invalid gc.drain_max_units %q", bead.ID, raw)
	}
	return n, nil
}

func drainMemberAccess(bead beads.Bead) string {
	access := strings.TrimSpace(bead.Metadata[beadmeta.DrainMemberAccessMetadataKey])
	if access == "" {
		return "read"
	}
	return access
}

func drainOnItemFailure(bead beads.Bead) string {
	policy := strings.TrimSpace(bead.Metadata[beadmeta.DrainOnItemFailureMetadataKey])
	if policy != "" {
		return policy
	}
	if strings.TrimSpace(bead.Metadata[beadmeta.DrainContextMetadataKey]) == beadmeta.DrainContextShared {
		return beadmeta.DrainOnItemFailureSkipRemaining
	}
	return beadmeta.DrainOnItemFailureContinue
}

// reloadDrain re-reads the drain control bead so completeDrain sees the freshly
// persisted post-expansion state. On a read error it returns the error rather
// than the stale pre-transition bead, so the caller can retry next tick instead
// of completing the drain against a stale snapshot.
func reloadDrain(store beads.GraphStore, bead beads.Bead) (beads.Bead, error) {
	reloaded, err := store.Get(bead.ID)
	if err != nil {
		return beads.Bead{}, fmt.Errorf("%s: reloading drain before completion: %w", bead.ID, err)
	}
	return reloaded, nil
}
