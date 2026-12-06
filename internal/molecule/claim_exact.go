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

// ClaimExactPreconditions is the set of caller-observed facts a claim expects
// to still hold on the one bead it names. A nil field means "don't care"; a
// non-nil field (including a pointer to "") must equal the bead's current value
// exactly. StepID is compared against beadmeta.StepIDMetadataKey and Assignee
// against Bead.Assignee, where "" means unassigned.
type ClaimExactPreconditions struct {
	Status            *string
	Assignee          *string
	StepID            *string
	RoutedTo          *string
	RootBeadID        *string
	ContinuationGroup *string
}

// ObservedClaimPreconditions fences a claim to exactly what the caller read:
// the observed status, assignee, step, root, route and continuation group, an
// absent metadata key fencing absence. It also returns the observed
// beadmeta.ClaimGenerationMetadataKey as the fromGeneration ClaimExact checks.
// It is the one place that decides which observed facts fence a claim, so a
// step or owner that moved after the read refuses the claim before any write.
func ObservedClaimPreconditions(observed beads.Bead) (ClaimExactPreconditions, string) {
	fenced := func(v string) *string { return &v }
	return ClaimExactPreconditions{
		Status:            fenced(observed.Status),
		Assignee:          fenced(observed.Assignee),
		StepID:            fenced(observed.Metadata[beadmeta.StepIDMetadataKey]),
		RoutedTo:          fenced(observed.Metadata[beadmeta.RoutedToMetadataKey]),
		RootBeadID:        fenced(observed.Metadata[beadmeta.RootBeadIDMetadataKey]),
		ContinuationGroup: fenced(observed.Metadata[beadmeta.ContinuationGroupMetadataKey]),
	}, observed.Metadata[beadmeta.ClaimGenerationMetadataKey]
}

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
	// ClaimExactClaimed means the preconditions matched and a single fenced
	// write (revision-fenced, or assignment-guarded on a store without a
	// revision fence) atomically advanced the generation and applied
	// onSuccess together; no other write could have interleaved between the
	// two.
	ClaimExactClaimed ClaimExactOutcome = "claimed"
	// ClaimExactPreconditionFailed means the bead's current status, assignee,
	// step, routing, or workflow root/group identity did not match want. No write was
	// attempted.
	ClaimExactPreconditionFailed ClaimExactOutcome = "precondition_failed"
	// ClaimExactStale means the bead's claim generation was not exactly
	// fromGeneration (checked before the write), or the bead's revision (or,
	// on the guarded tier, its status or assignee) had moved by the time the
	// single fenced write ran, so this call did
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

// ErrClaimReadbackFailed marks a ClaimExact error whose claim write COMMITTED
// but whose final re-read failed. The claim is this caller's; only the
// canonical snapshot is missing. A caller must stop on it rather than treat it
// like a refused or failed write, which would strand the bead it now owns.
var ErrClaimReadbackFailed = errors.New("claim exact: claim committed but re-reading the claimed bead failed")

// ClaimTarget is the narrow store surface ClaimExactOn needs: a read of the one
// bead and a revision-fenced write to it. A target whose UpdateIfMatch answers
// beads.ErrConditionalWriteUnsupported may also implement
// beads.AssignmentGuardedUpdater, which ClaimExactOn then uses as its guarded
// tier. The class route's closed graph front door satisfies it structurally.
type ClaimTarget interface {
	Get(id string) (beads.Bead, error)
	UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error
}

// ClaimExact claims the single bead id only when want's fields match the
// bead's current status/assignee/step/routing/root/group and the bead's current
// beadmeta.ClaimGenerationMetadataKey equals fromGeneration. On a match it
// atomically advances the generation key by one AND applies onSuccess
// (typically execution identity: Assignee, session metadata, Status) in one
// fenced write. It is ClaimExactOn over store's conditional-write capabilities.
//
// The write is fenced in one of two tiers, tried in order:
//
//   - Revision: one beads.ConditionalWriter.UpdateIfMatch call, fenced on the
//     revision this call's own Get observed. The whole write is rejected
//     atomically (*beads.PreconditionFailedError) if any other write landed
//     since, so no second claimant can interleave between the generation CAS
//     and the effects.
//   - Assignment guard: when the store cannot fence on revision (no
//     ConditionalWriter, or one answering beads.ErrConditionalWriteUnsupported,
//     such as a released bd without --if-revision), want.Status and
//     want.Assignee are both set, and the store implements
//     beads.AssignmentGuardedUpdater, the same effects (generation included)
//     land through UpdateIfAssignment(id, *want.Status, *want.Assignee, …).
//     The status and assignee are checked inside the write; the other
//     preconditions and the generation are checked on the read just before
//     it. A claim moves status (open → in_progress), so the in-write guard
//     admits exactly one claimant per observed generation.
//
// A store with neither capability fails closed with
// beads.ErrConditionalWriteUnsupported rather than downgrading to an
// unconditional write. A write that committed but whose re-read failed
// returns an error wrapping ErrClaimReadbackFailed.
//
// ClaimExact never falls back to an unconditional write and never retries
// against a different bead. A stale or conflicting caller gets
// ClaimExactStale or ClaimExactPreconditionFailed and must re-read and
// re-decide.
//
// onSuccess.Metadata must not set beadmeta.ClaimGenerationMetadataKey; doing
// so returns ErrClaimGenerationReserved without writing anything.
func ClaimExact(store beads.MoleculeTarget, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
	return ClaimExactOn(moleculeClaimTarget{store: store}, id, want, fromGeneration, onSuccess)
}

// ClaimExactOn is ClaimExact over any ClaimTarget, for callers that hold a
// closed store contract rather than a beads.Store.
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
	err = target.UpdateIfMatch(id, b.Revision, effects)
	switch {
	case err == nil:
	case beads.IsPreconditionFailed(err):
		return bestEffortGet(target, id, b), ClaimExactStale, nil
	case errors.Is(err, beads.ErrConditionalWriteUnsupported):
		landed, guardErr := claimExactGuarded(target, id, want, effects)
		if guardErr != nil {
			return bestEffortGet(target, id, b), "", fmt.Errorf("claim exact %q: %w", id, guardErr)
		}
		if !landed {
			return bestEffortGet(target, id, b), ClaimExactStale, nil
		}
	default:
		return bestEffortGet(target, id, b), "", fmt.Errorf("claim exact %q: applying claim effects: %w", id, err)
	}

	final, err := target.Get(id)
	if err != nil {
		return b, "", fmt.Errorf("claim exact %q: %w: %w", id, ErrClaimReadbackFailed, err)
	}
	return final, ClaimExactClaimed, nil
}

// claimExactGuarded is ClaimExactOn's assignment-guard tier, reached only after
// the revision fence answered beads.ErrConditionalWriteUnsupported. It reports
// whether the guarded write landed. Without the guard capability, or without a
// status and assignee to guard on, it returns the unsupported error so the
// caller fails closed.
func claimExactGuarded(target ClaimTarget, id string, want ClaimExactPreconditions, effects beads.UpdateOpts) (bool, error) {
	guard, ok := target.(beads.AssignmentGuardedUpdater)
	if !ok || want.Status == nil || want.Assignee == nil {
		return false, fmt.Errorf("no revision fence and no status/assignee guard for this claim: %w", beads.ErrConditionalWriteUnsupported)
	}
	landed, err := guard.UpdateIfAssignment(id, *want.Status, *want.Assignee, effects)
	if err != nil {
		if errors.Is(err, beads.ErrConditionalWriteUnsupported) {
			return false, fmt.Errorf("no revision fence and no status/assignee guard for this claim: %w", err)
		}
		return false, fmt.Errorf("applying guarded claim effects: %w", err)
	}
	return landed, nil
}

// moleculeClaimTarget adapts a beads.MoleculeTarget to ClaimTarget, resolving
// each conditional-write capability through beads.As so it sees through the
// class layers. A capability the store lacks answers
// beads.ErrConditionalWriteUnsupported, which ClaimExactOn treats as absent.
type moleculeClaimTarget struct {
	store beads.MoleculeTarget
}

func (t moleculeClaimTarget) Get(id string) (beads.Bead, error) { return t.store.Get(id) }

func (t moleculeClaimTarget) UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error {
	writer, ok := beads.As[beads.ConditionalWriter](t.store)
	if !ok {
		return beads.ErrConditionalWriteUnsupported
	}
	return writer.UpdateIfMatch(id, expectedRevision, opts)
}

func (t moleculeClaimTarget) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts beads.UpdateOpts) (bool, error) {
	guard, ok := beads.As[beads.AssignmentGuardedUpdater](t.store)
	if !ok {
		return false, beads.ErrConditionalWriteUnsupported
	}
	return guard.UpdateIfAssignment(id, expectedStatus, expectedAssignee, opts)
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
	if want.Assignee != nil && b.Assignee != *want.Assignee {
		return false
	}
	if want.StepID != nil && b.Metadata[beadmeta.StepIDMetadataKey] != *want.StepID {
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
