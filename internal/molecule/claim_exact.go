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
// would desync it from the single fenced write that commits the generation
// bump and onSuccess's effects together.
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
// unsupported onSuccess field, a failed write the re-read could not prove
// landed) and the outcome is "". On error the returned bead is the freshest
// snapshot this call held: a re-Get after a failed write, or the pre-write Get
// snapshot. It is the zero Bead only when the reserved-key guard rejected the
// call before any read, or when the initial Get itself failed — check for that
// before inspecting it.
type ClaimExactOutcome string

const (
	// ClaimExactClaimed means the preconditions matched and one fenced write
	// advanced the generation and applied onSuccess together. Under the
	// revision fence no other write could have interleaved between the two;
	// ClaimExactOrGuardedOn's assignment-guard tier promises less (see its
	// doc).
	ClaimExactClaimed ClaimExactOutcome = "claimed"
	// ClaimExactPreconditionFailed means the bead's current status, assignee,
	// step, routing, or workflow root/group identity did not match want. No write was
	// attempted.
	ClaimExactPreconditionFailed ClaimExactOutcome = "precondition_failed"
	// ClaimExactStale means the bead's claim generation was not exactly
	// fromGeneration (checked before the write), or the bead's revision (or,
	// on ClaimExactOrGuardedOn's guarded tier, its status or assignee) had
	// moved by the time the single fenced write ran, so this call did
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

// ErrClaimOutcomeUnknown marks a ClaimExact error whose claim write failed
// without a refusal, so it may have committed, and whose settling re-read
// failed too, so nothing tells whether it did. Unlike ErrClaimReadbackFailed it
// does not say the claim is this caller's, only that it may be. A caller must
// stop on it rather than treat it like a refused or failed write: claiming
// other work would leave the bead it may now own stranded. The error wraps the
// write's own error as well.
var ErrClaimOutcomeUnknown = errors.New("claim exact: claim outcome unknown: the write failed without a refusal and re-reading the bead failed too")

// ClaimTarget is the narrow store surface ClaimExactOn needs: a read of the one
// bead and a revision-fenced write to it. The class route's closed graph front
// door satisfies it structurally.
type ClaimTarget interface {
	Get(id string) (beads.Bead, error)
	UpdateIfMatch(id string, expectedRevision int64, opts beads.UpdateOpts) error
}

// GuardedClaimTarget is a ClaimTarget that can also apply an update fenced on
// the bead's status and assignee (beads.AssignmentGuardedUpdater), as BdStore
// does with `bd update --if-status --if-assignee`. Only ClaimExactOrGuardedOn
// uses that guard.
type GuardedClaimTarget interface {
	ClaimTarget
	beads.AssignmentGuardedUpdater
}

// ClaimExact claims the single bead id only when want's fields match the
// bead's current status/assignee/step/routing/root/group and the bead's current
// beadmeta.ClaimGenerationMetadataKey equals fromGeneration. On a match it
// atomically advances the generation key by one AND applies onSuccess
// (typically execution identity: Assignee, session metadata, Status) in one
// revision-fenced write. It is ClaimExactOn over store's conditional writer,
// resolved through beads.As so it sees through the class layers.
//
// The generation bump and onSuccess are folded into one
// beads.ConditionalWriter.UpdateIfMatch call, fenced on the revision this
// call's own Get observed. UpdateIfMatch applies them only if no other write
// landed since; otherwise the whole write is rejected atomically
// (*beads.PreconditionFailedError), so no second claimant's write can land
// between the generation CAS and the effects. A store without a revision fence
// (no beads.ConditionalWriter, or one answering
// beads.ErrConditionalWriteUnsupported) fails closed with that error rather
// than downgrading to a weaker or unconditional write. ClaimExactOrGuardedOn is
// the variant for a caller that accepts an assignment guard there instead.
//
// A failed write that is neither a refusal nor unsupported, such as an
// ambiguous transport error (connection reset, i/o timeout), may still have
// committed, and the conditional-write stores never replay one. The call then
// re-reads the bead: when it carries every effect the write applies (the
// status, the assignee and each metadata value, the next generation included),
// the write landed and the call reports ClaimExactClaimed with that read;
// otherwise it returns the write error. When that re-read fails as well,
// nothing tells whether the write landed, and the error wraps
// ErrClaimOutcomeUnknown along with the write error. A write that succeeded
// but whose final re-read failed returns an error wrapping
// ErrClaimReadbackFailed.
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
// closed store contract rather than a beads.Store. It fences on the revision
// only, exactly as ClaimExact does.
func ClaimExactOn(target ClaimTarget, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
	return claimExact(target, nil, id, want, fromGeneration, onSuccess)
}

// ClaimExactOrGuardedOn is ClaimExactOn for a caller that accepts a weaker
// fence on a store without a revision fence. It tries the revision fence
// first, with ClaimExactOn's guarantee. Only when UpdateIfMatch answers
// beads.ErrConditionalWriteUnsupported (a bd without --if-revision, which no
// published bd release has yet) and want sets both Status and Assignee do the
// same effects, the next generation included, land through
// UpdateIfAssignment(id, *want.Status, *want.Assignee, …). That tier promises
// less:
//
//   - The status and assignee are checked inside the write. A bead whose
//     owner or status changed since this call's read is refused unwritten
//     (ClaimExactStale), and of the claimants that read the same open bead
//     exactly one lands, because the claim itself moves the status.
//   - The step, route, root, continuation group and generation are checked
//     only on this call's read before the write. A write that changes only
//     those between that read and the guarded write does not refuse the
//     claim, and a claim released again in that window (its status and
//     assignee restored) lets this claim land the same generation that claim
//     wrote.
//
// A caller takes that window knowingly: the alternative on such a store is no
// fenced claim at all. A failed guarded write is settled by the same re-read
// as a failed revision-fenced one. Without want.Status and want.Assignee, or
// when the guard answers beads.ErrConditionalWriteUnsupported too, the claim
// fails closed with that error and writes nothing.
func ClaimExactOrGuardedOn(target GuardedClaimTarget, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
	return claimExact(target, target, id, want, fromGeneration, onSuccess)
}

// claimExact is the body every entry point shares. guard is nil for the
// revision-only contract of ClaimExact and ClaimExactOn.
func claimExact(target ClaimTarget, guard beads.AssignmentGuardedUpdater, id string, want ClaimExactPreconditions, fromGeneration string, onSuccess beads.UpdateOpts) (beads.Bead, ClaimExactOutcome, error) {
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
	landed, err := claimExactWrite(target, guard, id, b.Revision, want, effects)
	switch {
	case beads.IsPreconditionFailed(err):
		return bestEffortGet(target, id, b), ClaimExactStale, nil
	case beads.IsConditionalWriteUnsupported(err):
		return b, "", fmt.Errorf("claim exact %q: %w", id, err)
	case err != nil:
		return settleUnacknowledgedClaim(target, id, b, effects, err)
	case !landed:
		return bestEffortGet(target, id, b), ClaimExactStale, nil
	}

	final, err := target.Get(id)
	if err != nil {
		return b, "", fmt.Errorf("claim exact %q: %w: %w", id, ErrClaimReadbackFailed, err)
	}
	return final, ClaimExactClaimed, nil
}

// claimExactWrite applies effects in one fenced write and reports whether it
// landed. It fences on revision and, only when that answers
// beads.ErrConditionalWriteUnsupported and guard is set, on the observed status
// and assignee. A refusal is (false, nil) from the guard or a
// *beads.PreconditionFailedError from the revision fence; a claim neither
// fence can carry answers beads.ErrConditionalWriteUnsupported.
func claimExactWrite(target ClaimTarget, guard beads.AssignmentGuardedUpdater, id string, revision int64, want ClaimExactPreconditions, effects beads.UpdateOpts) (bool, error) {
	err := target.UpdateIfMatch(id, revision, effects)
	if !beads.IsConditionalWriteUnsupported(err) {
		return err == nil, err
	}
	switch {
	case guard == nil:
		return false, fmt.Errorf("no revision fence for this claim: %w", err)
	case want.Status == nil || want.Assignee == nil:
		return false, fmt.Errorf("no revision fence, and no observed status and assignee to guard this claim on: %w", err)
	}
	landed, err := guard.UpdateIfAssignment(id, *want.Status, *want.Assignee, effects)
	switch {
	case beads.IsConditionalWriteUnsupported(err):
		return false, fmt.Errorf("no revision fence and no status/assignee guard for this claim: %w", err)
	case err != nil:
		return false, fmt.Errorf("through the status/assignee guard: %w", err)
	}
	return landed, nil
}

// settleUnacknowledgedClaim decides a fenced claim write that failed without
// a refusal. Such a failure (an ambiguous transport error above all) may have
// committed, and the conditional-write stores leave the answer to the caller's
// re-read rather than replay the write. The bead is this call's claim when it
// carries every effect the write applies (claimEffectsLanded): the call then
// reports ClaimExactClaimed with that read as the canonical bead. Otherwise it
// returns writeErr with the re-read as the bead. When the re-read fails too,
// nothing tells whether the write landed: it returns writeErr wrapped with
// ErrClaimOutcomeUnknown, and the bead is the observation the claim was fenced
// to.
func settleUnacknowledgedClaim(target ClaimTarget, id string, observed beads.Bead, effects beads.UpdateOpts, writeErr error) (beads.Bead, ClaimExactOutcome, error) {
	current, err := target.Get(id)
	if err != nil {
		return observed, "", fmt.Errorf("claim exact %q: %w: applying claim effects: %w (re-reading the bead to tell whether the write landed: %s)", id, ErrClaimOutcomeUnknown, writeErr, err.Error())
	}
	if claimEffectsLanded(current, effects) {
		return current, ClaimExactClaimed, nil
	}
	return current, "", fmt.Errorf("claim exact %q: applying claim effects: %w", id, writeErr)
}

// claimEffectsLanded reports whether b carries every effect a claim write
// applies: its status and assignee when they are set, and each of its
// metadata values. The metadata includes the next claim generation, which
// names the one transition out of the generation the claim observed, so a
// bead carrying it with this claim's owner and identity is this claim.
func claimEffectsLanded(b beads.Bead, effects beads.UpdateOpts) bool {
	if effects.Status != nil && b.Status != *effects.Status {
		return false
	}
	if effects.Assignee != nil && b.Assignee != *effects.Assignee {
		return false
	}
	for key, value := range effects.Metadata {
		if b.Metadata[key] != value {
			return false
		}
	}
	return true
}

// moleculeClaimTarget adapts a beads.MoleculeTarget to ClaimTarget, resolving
// the conditional writer through beads.As so it sees through the class layers.
// A store without one answers beads.ErrConditionalWriteUnsupported, which
// ClaimExactOn fails closed on.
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

// claimEffectsWithGeneration returns a copy of onSuccess with
// beadmeta.ClaimGenerationMetadataKey added to its Metadata, so the
// generation fence and the caller's effects travel in one fenced write. The
// caller's onSuccess.Metadata is never mutated.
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
