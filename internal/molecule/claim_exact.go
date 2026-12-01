package molecule

import (
	"errors"
	"fmt"
	"math"
	"strconv"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
)

// ErrClaimGenerationReserved is returned when onSuccess.Metadata passed to
// ClaimExact tries to set beadmeta.ClaimGenerationMetadataKey directly. That
// key is owned by ClaimExact's own generation fence; a caller-supplied value
// would desync it from the single revision-fenced UpdateIfMatch call that
// commits the generation bump and onSuccess's effects together.
var ErrClaimGenerationReserved = errors.New("claim exact: onSuccess.Metadata must not set the reserved claim generation key")

// ClaimExactPreconditions is the set of caller-observed facts a scheduler-bound
// launch path expects to still hold on the one bead it names. A nil field
// means "don't care"; a non-nil field (including a pointer to "") must equal
// the bead's current value exactly.
type ClaimExactPreconditions struct {
	Status *string
	// RoutedTo fences gc.routed_to; an absent key fences absence.
	RoutedTo *string
	// RootBeadID fences gc.root_bead_id; an absent key fences absence.
	RootBeadID *string
	// ContinuationGroup fences gc.continuation_group; an absent key fences
	// absence.
	ContinuationGroup *string
	// StepID fences gc.step_id (#8960): a graph step that a replan moved to a
	// different step id between the caller's read and the claim must not be
	// claimed. An absent key fences absence.
	StepID *string
	// Assignee fences beads.Bead.Assignee byte for byte, where "" means the
	// bead must be unassigned (#8960): a candidate another claimant took after
	// the caller's read must not be overwritten with the stale actor. The
	// comparison is raw, because the decision the caller fenced on — who holds
	// the bead, and whether anyone does — is spelled exactly one way in the
	// store.
	Assignee *string
}

// ObservedClaimPreconditions derives the fence a claim needs from the bead the
// caller itself observed: status, assignee, step, root, route and continuation
// group are fenced to exactly the observed values (an absent metadata key
// fences absence), and the observed beadmeta.ClaimGenerationMetadataKey is
// returned as the generation the claim must still start from. This is the one
// place that decides which observed facts fence a claim; a caller that wants
// a looser fence (a don't-care field) nils the field out of the result.
func ObservedClaimPreconditions(observed beads.Bead) (ClaimExactPreconditions, string) {
	return ClaimExactPreconditions{
		Status:            strCopy(observed.Status),
		Assignee:          strCopy(observed.Assignee),
		RoutedTo:          strCopy(observed.Metadata[beadmeta.RoutedToMetadataKey]),
		RootBeadID:        strCopy(observed.Metadata[beadmeta.RootBeadIDMetadataKey]),
		ContinuationGroup: strCopy(observed.Metadata[beadmeta.ContinuationGroupMetadataKey]),
		StepID:            strCopy(observed.Metadata[beadmeta.StepIDMetadataKey]),
	}, observed.Metadata[beadmeta.ClaimGenerationMetadataKey]
}

// strCopy returns a pointer to s, so a struct of observed facts can be built
// without borrowing the bead's own strings.
func strCopy(s string) *string { return &s }

// ClaimExactOutcome classifies how ClaimExact resolved. It is always paired
// with a nil error; a non-nil error means the call could not be confirmed as a
// clean win (unknown bead, store without conditional-write support, an
// unsupported onSuccess field) and the outcome is "". On error the returned
// bead is the freshest snapshot this call held: a re-Get after a failed
// write, or the pre-write Get snapshot. It is the zero Bead only when the
// reserved-key guard rejected the call before any read, or when the initial
// Get itself failed — check for that before inspecting it.
type ClaimExactOutcome string

const (
	// ClaimExactClaimed means the preconditions matched and a single
	// conditional write atomically advanced the generation transition and
	// applied onSuccess together — revision-fenced where the target can
	// fence, assignment-guarded otherwise — so no other write could have
	// interleaved between the fence's read and the effects.
	ClaimExactClaimed ClaimExactOutcome = "claimed"
	// ClaimExactPreconditionFailed means the bead's current status, assignee,
	// step, routing or workflow root/group identity did not match want. No
	// write was attempted.
	ClaimExactPreconditionFailed ClaimExactOutcome = "precondition_failed"
	// ClaimExactStale means the bead's claim generation was not exactly
	// fromGeneration (checked before the write), or the bead's revision had
	// moved by the time the single UpdateIfMatch call ran, so this call did
	// not win the transition and onSuccess was never applied — including
	// when the current generation already equals what this call would have
	// advanced to. That case is deliberately NOT treated as an idempotent success:
	// this primitive cannot tell "I already won this" from "a different
	// caller landed on the same next value", so it fails closed either way.
	// Stale is a definitive statement that this call's write did NOT apply,
	// not a conclusion that another claimant won: per the ConditionalWriter
	// revision contract, a derived-column rewrite driven by an unrelated
	// bead's write may bump the revision on some backends. Callers must
	// treat Stale as a re-read trigger and may need a bounded retry.
	// A caller that needs crash-retry idempotency must inspect the returned
	// bead (e.g. compare its own execution identity against what's there)
	// rather than rely on ClaimExact to re-apply effects silently.
	ClaimExactStale ClaimExactOutcome = "stale"
)

// ErrClaimReadbackFailed reports that the claim write committed but the
// post-claim read of the bead failed, so the claim's final state could not be
// confirmed. It is a class of its own because the committed write is not
// recoverable by retrying: a caller that retried would race its own claim.
// Callers such as `gc hook --claim` stop terminally on it. Match it with
// errors.Is.
var ErrClaimReadbackFailed = errors.New("claim exact: the claim committed but the post-claim read failed")

// ClaimTarget is the read/write surface ClaimExactOn fences one claim
// through: read the bead, and apply the claim's effects only while the
// caller's observed revision is still current.
//
// It is deliberately this narrow pair rather than a beads.Store: the class
// route's front door (storebinding.GraphStore) is a closed contract that
// satisfies Get and UpdateIfMatch structurally but is not a beads.Store,
// while a beads.MoleculeTarget reaches the same verbs through its conditional
// write capability (moleculeClaimTarget adapts it), so both the work store
// and the class route run the same fence with no second implementation of it.
type ClaimTarget interface {
	Get(string) (beads.Bead, error)
	UpdateIfMatch(string, int64, beads.UpdateOpts) error
}

// ClaimExactOn fences a claim to the single bead id over one ClaimTarget. It
// claims only when want's fields match the bead's current
// status/assignee/step/routing/root/group and the bead's current
// beadmeta.ClaimGenerationMetadataKey equals fromGeneration. On a match it
// atomically advances the generation key by one AND applies onSuccess
// (typically execution identity: Assignee, DirectSessionID/SessionName
// metadata, Status) in a single revision-fenced write.
//
// The generation bump and onSuccess are folded into one
// beads.ConditionalWriter.UpdateIfMatch call, fenced on the bead's revision as
// observed by this call's own Get. UpdateIfMatch applies opts only if the
// bead's revision still equals that snapshot; otherwise the whole write is
// rejected atomically (*beads.PreconditionFailedError), so there is no window
// in which a second claimant's write can land between the generation CAS and
// the effects write the way a two-step CAS-then-Update could race.
//
// A target whose backend cannot fence on revision (released bd has no
// --if-revision) falls back to the assignment-guarded tier — but only when the
// claim's own fence pins the observed status AND assignee, because the guard
// can carry no other fact, and only when the target implements
// beads.AssignmentGuardedUpdater. The same effects, generation included, then
// travel in one UpdateIfAssignment call guarded on that observed pair; every
// other precondition and the generation were checked on the read immediately
// before the write. A guard the bead no longer satisfies is ClaimExactStale.
// A target with neither capability, or a fence that does not pin the observed
// pair, fails closed with beads.ErrConditionalWriteUnsupported rather than
// downgrading to an unconditional write.
//
// This is the scheduler-owned counterpart to the generic gc hook --claim pool
// path: it never falls back to an unconditional write when the store lacks
// conditional-write support, and it never retries against a different bead.
// A stale or conflicting caller gets ClaimExactStale (or an error, for a store
// that cannot conditionally write at all) and must re-read and re-decide;
// ClaimExactOn will not silently hand it a different ready bead the way a
// generic pool claim would.
//
// onSuccess.Metadata must not set beadmeta.ClaimGenerationMetadataKey; doing
// so returns ErrClaimGenerationReserved without writing anything.
func ClaimExactOn(target ClaimTarget, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
	if _, reserved := onSuccess.Metadata[beadmeta.ClaimGenerationMetadataKey]; reserved {
		return beads.Bead{}, "", fmt.Errorf("claim exact %q: %w", id, ErrClaimGenerationReserved)
	}

	b, err := target.Get(id)
	if err != nil {
		return beads.Bead{}, "", fmt.Errorf("claim exact %q: %w", id, err)
	}

	if !claimExactPreconditionsMatch(b, want) {
		return b, ClaimExactPreconditionFailed, nil
	}

	if b.Metadata[beadmeta.ClaimGenerationMetadataKey] != fromGeneration {
		return b, ClaimExactStale, nil
	}

	toGeneration, err := nextClaimGeneration(fromGeneration)
	if err != nil {
		return b, "", fmt.Errorf("claim exact %q: %w", id, err)
	}

	effects := claimEffectsWithGeneration(onSuccess, toGeneration)
	if err := target.UpdateIfMatch(id, b.Revision, effects); err != nil {
		if beads.IsPreconditionFailed(err) {
			return bestEffortGet(target, id, b), ClaimExactStale, nil
		}
		if errors.Is(err, beads.ErrConditionalWriteUnsupported) {
			if !claimExactCanUseAssignmentGuard(want, target) {
				return bestEffortGet(target, id, b), "", fmt.Errorf("claim exact %q: applying claim effects: %w", id, err)
			}
			return claimExactOnAssignmentGuard(target, id, want, effects, b)
		}
		return bestEffortGet(target, id, b), "", fmt.Errorf("claim exact %q: applying claim effects: %w", id, err)
	}

	final, err := target.Get(id)
	if err != nil {
		return b, "", fmt.Errorf("claim exact %q: re-read after claim: %w: %w", id, ErrClaimReadbackFailed, err)
	}
	return final, ClaimExactClaimed, nil
}

// ClaimExact runs the fenced claim over a class handle's MoleculeTarget. It is
// the beads-facing spelling of ClaimExactOn; the fence, the generation and the
// outcome classification are entirely ClaimExactOn's, so the two entry points
// cannot drift apart.
func ClaimExact(store beads.MoleculeTarget, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
	return ClaimExactOn(moleculeClaimTarget{target: store}, id, want, fromGeneration, onSuccess)
}

// moleculeClaimTarget adapts a beads.MoleculeTarget to the ClaimTarget core.
// It is how a beads.Store reached through a class handle (WorkMolecule,
// GraphMolecule) runs the same fenced claim the class route's front door runs,
// without the closed contract having to be a Store.
type moleculeClaimTarget struct {
	target beads.MoleculeTarget
}

var _ ClaimTarget = moleculeClaimTarget{}

func (t moleculeClaimTarget) Get(id string) (beads.Bead, error) {
	return t.target.Get(id)
}

// UpdateIfMatch resolves the conditional-write capability of the wrapped store
// — it is absent exactly when the store cannot fence a write on the observed
// revision — and forwards the fenced update. A store with no
// beads.ConditionalWriter answers beads.ErrConditionalWriteUnsupported, never
// an unconditional write.
func (t moleculeClaimTarget) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	writer, ok := beads.As[beads.ConditionalWriter](t.target)
	if !ok {
		return beads.ErrConditionalWriteUnsupported
	}
	return writer.UpdateIfMatch(id, expectedRevision, opts)
}

// claimExactCanUseAssignmentGuard reports whether the guarded tier can express
// this claim's fence: the assignment guard carries exactly the observed status
// and assignee, so want must pin both, and the target must implement the guard
// itself (beads.AssignmentGuardedUpdater).
func claimExactCanUseAssignmentGuard(want ClaimExactPreconditions, target ClaimTarget) bool {
	if want.Status == nil || want.Assignee == nil {
		return false
	}
	_, ok := target.(beads.AssignmentGuardedUpdater)
	return ok
}

// claimExactOnAssignmentGuard applies the claim's effects through the target's
// assignment guard — the tier for a backend that cannot fence on revision
// (released bd has no --if-revision) but can guard on the observed status and
// assignee pair inside the write. b is the bead this call read immediately
// before the refused revision-fenced write; the remaining preconditions and
// the generation were checked on that read, and the guard re-checks the
// observed pair in the write itself. A guard the bead no longer satisfies is
// ClaimExactStale: nothing was written, and the caller must re-read and
// re-decide.
func claimExactOnAssignmentGuard(target ClaimTarget, id string, want ClaimExactPreconditions, effects beads.UpdateOpts, b beads.Bead) (beads.Bead, ClaimExactOutcome, error) {
	guarded := target.(beads.AssignmentGuardedUpdater)
	applied, err := guarded.UpdateIfAssignment(id, *want.Status, *want.Assignee, effects)
	if err != nil {
		return bestEffortGet(target, id, b), "", fmt.Errorf("claim exact %q: applying guarded claim effects: %w", id, err)
	}
	if !applied {
		return bestEffortGet(target, id, b), ClaimExactStale, nil
	}
	final, err := target.Get(id)
	if err != nil {
		return b, "", fmt.Errorf("claim exact %q: re-read after claim: %w: %w", id, ErrClaimReadbackFailed, err)
	}
	return final, ClaimExactClaimed, nil
}

// claimEffectsWithGeneration returns a copy of onSuccess with
// beadmeta.ClaimGenerationMetadataKey added to its Metadata, so the
// generation fence and the caller's effects travel in one UpdateIfMatch call.
// The caller's onSuccess.Metadata is never mutated.
func claimEffectsWithGeneration(onSuccess beads.UpdateOpts, toGeneration string) beads.UpdateOpts {
	metadata := make(map[string]string, len(onSuccess.Metadata)+1)
	for k, v := range onSuccess.Metadata {
		metadata[k] = v
	}
	metadata[beadmeta.ClaimGenerationMetadataKey] = toGeneration
	effects := onSuccess
	effects.Metadata = metadata
	return effects
}

// bestEffortGet re-reads id and returns the fresh snapshot, falling back to
// fallback if the re-read itself fails. It is only used on error paths where
// the caller already has a reasonably fresh bead in hand and a failed re-read
// should not turn into an empty, uninformative zero value.
func bestEffortGet(target ClaimTarget, id string, fallback beads.Bead) beads.Bead {
	if fresh, err := target.Get(id); err == nil {
		return fresh
	}
	return fallback
}

func claimExactPreconditionsMatch(b beads.Bead, want ClaimExactPreconditions) bool {
	if want.Status != nil && b.Status != *want.Status {
		return false
	}
	if want.RoutedTo != nil && b.Metadata[beadmeta.RoutedToMetadataKey] != *want.RoutedTo {
		return false
	}
	if want.RootBeadID != nil && b.Metadata[beadmeta.RootBeadIDMetadataKey] != *want.RootBeadID {
		return false
	}
	if want.ContinuationGroup != nil && b.Metadata[beadmeta.ContinuationGroupMetadataKey] != *want.ContinuationGroup {
		return false
	}
	if want.StepID != nil && b.Metadata[beadmeta.StepIDMetadataKey] != *want.StepID {
		return false
	}
	if want.Assignee != nil && b.Assignee != *want.Assignee {
		return false
	}
	return true
}

// nextClaimGeneration advances a beadmeta.ClaimGenerationMetadataKey value by
// one. The empty string (a bead never claimed through this primitive) is
// generation 0, so its next value is "1". A present-but-unparseable value, one
// that is not a positive counter (this primitive never produces zero or
// negative generations), or math.MaxInt64 (n+1 would silently overflow to a
// negative value) fails closed rather than guessing a restart point or
// writing a corrupt generation.
func nextClaimGeneration(current string) (string, error) {
	if current == "" {
		return "1", nil
	}
	n, err := strconv.ParseInt(current, 10, 64)
	if err != nil {
		return "", fmt.Errorf("claim generation %q is not a decimal counter: %w", current, err)
	}
	if n <= 0 {
		return "", fmt.Errorf("claim generation %q is not a positive counter", current)
	}
	if n == math.MaxInt64 {
		return "", fmt.Errorf("claim generation %q is at the int64 ceiling and cannot be advanced", current)
	}
	return strconv.FormatInt(n+1, 10), nil
}
