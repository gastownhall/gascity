package main

import (
	"errors"
	"fmt"
	"log"
	"strings"

	sessionpkg "github.com/gastownhall/gascity/internal/session"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
)

// workAssignment is the typed boundary façade the SESSION reconciler uses to
// read WORK beads keyed by a session identity. The reconciler's stranded/awake/
// drain probes are WORK queries (List{Assignee,Status,...} / ReadyLive) that
// happen to be keyed by a session's assignment identifiers; left raw they reach
// the WORK store *through* the session store. Routing them through this façade
// makes the WORK store the explicit source.
//
// The façade carries a beads.WorkStore (the work class), but every optional
// capability (CachedList, ReadyLive's Backing()) is asserted on the embedded
// .Store, never the wrapper — wrapping a Store in WorkStore does NOT promote
// optional capabilities, and asserting on the wrapper would silently drop the
// cache/live fast-paths (the typed-nil trap, OBJECT-MODEL-FRONT-DOOR-DESIGN.md
// invariant 3/4). On a single-store city the work store IS the same object the
// session arm uses, so the bead reads emitted here are byte-identical to the
// raw ops they replace.
type workAssignment struct {
	store beads.WorkStore
	// record is metadata every release through this value also writes on the
	// bead it gives back (withRecord); nil for every other caller.
	record map[string]string
}

// workAssignmentForStore wraps a resolved WORK store as the typed assignment
// façade. The caller passes the work store value (cityWorkStore / a rig work
// store); the underlying store is unchanged, so reads stay byte-identical.
func workAssignmentForStore(store beads.WorkStore) workAssignment {
	return workAssignment{store: store}
}

// unwrapped returns the underlying generic Store for optional-capability
// assertions (CachedList, ReadyLive Backing()). Asserting on the WorkStore
// wrapper instead would fail because the wrapper only embeds the Store
// interface and does not promote optional capabilities.
func (w workAssignment) unwrapped() beads.Store {
	return w.store.Store
}

// OpenAssignedTo returns the open or in-progress WORK beads in this store
// assigned to the given identity for the given tier mode, excluding session
// beads and mail message beads. It is the typed form of the raw
// List{Assignee,Status,Live,TierMode} probe the reconciler ran directly.
// status selects the bead status ("open" / "in_progress"); live mirrors the
// raw ListQuery.Live flag. Session beads (and repairable session beads) are
// filtered out, matching the raw probes; mail message beads are filtered out
// here too (ra-59207) — a mail wisp has no claim/routing semantics, so every
// caller that reassigns or releases what this returns must never see one.
func (w workAssignment) OpenAssignedTo(assignee, status string, tierMode beads.TierMode, live bool) ([]beads.Bead, error) {
	store := w.unwrapped()
	if store == nil {
		return nil, nil
	}
	items, err := store.List(beads.ListQuery{Assignee: assignee, Status: status, Live: live, TierMode: tierMode})
	if err != nil {
		return nil, err
	}
	return excludeMailMessageBeads(items), nil
}

// CachedOpenAssignedWisps returns cached open-assigned wisp-tier WORK beads when
// the underlying store exposes the CachedList fast-path, plus whether the cache
// answered. It is the typed form of the positive-only cache probe in
// sessionHasOpenAssignedWispWork; the assertion is on the embedded .Store so the
// fast-path is preserved.
func (w workAssignment) CachedOpenAssignedWisps(assignee, status string) ([]beads.Bead, bool) {
	store := w.unwrapped()
	if store == nil {
		return nil, false
	}
	query := beads.ListQuery{Assignee: assignee, Status: status, TierMode: beads.TierWisps}
	cache, ok := store.(interface {
		CachedList(beads.ListQuery) ([]beads.Bead, bool)
	})
	if !ok {
		return nil, false
	}
	return cache.CachedList(query)
}

// ReadyAssignedTo returns the ready (unblocked, actionable) WORK beads assigned
// to the given identity for the given tier mode. It is the typed form of the raw
// beads.ReadyLive(ReadyQuery{Assignee,TierMode}) probe, on the embedded .Store
// so its Backing() live-read fast path is preserved. CachingStore.Ready with a
// query already reads its backing, so the read is live through any wrapper
// that forwards Ready; the peel (liveReads) is belt-and-braces for one that
// does not, and matches legacy's unwrapped call.
func (w workAssignment) ReadyAssignedTo(assignee string, tierMode beads.TierMode) ([]beads.Bead, error) {
	store := w.unwrapped()
	if store == nil {
		return nil, nil
	}
	return liveReads(store).Ready(beads.ReadyQuery{Assignee: assignee, TierMode: tierMode})
}

// HasNonSessionWork reports whether any bead in items is non-session WORK
// (skipping session beads, repairable session beads, and mail message beads).
// Shared filter for the boolean readiness/open probes.
//
// Mail is skipped here as well as at the OpenAssignedTo source because two of
// the probes feeding this gate read unfiltered enumerators: ReadyAssignedTo
// (sessionHasReadyAssignedWorkForTier) and the CachedOpenAssignedWisps fast
// path (sessionHasOpenAssignedWispWork). Both run over the wisp tier, which is
// where mail lives, so without this a session's own unread mail — a handoff
// note addressed to the session cycling out — answers "still has work" and
// keeps a dead session bead from closing.
func (w workAssignment) HasNonSessionWork(items []beads.Bead) bool {
	for _, item := range items {
		if sessionpkg.IsSessionBeadOrRepairable(item) || beadmail.IsMessageBead(item) {
			continue
		}
		return true
	}
	return false
}

// excludeMailMessageBeads filters mail message beads (beadmail.IsMessageBead)
// out of a WORK query result. A mail wisp is a delivery route, not a claimable
// unit of work — it can be neither released nor reassigned — so every WORK
// enumeration in this file (and every caller downstream, all of which treat
// their results as releasable/reassignable WORK) must exclude it at the source
// rather than repeat the check at each call site (ra-59207: the session-close
// WORK-RELEASE sweep clearing a mail bead's assignee silently destroyed its
// only route to an inbox).
func excludeMailMessageBeads(items []beads.Bead) []beads.Bead {
	if len(items) == 0 {
		return items
	}
	out := items[:0:0]
	for _, item := range items {
		if beadmail.IsMessageBead(item) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// ReleaseWorkBead detaches one WORK bead from its (closed/retired) session: it
// clears the assignee (empty-string clear), clears stale session-affinity
// metadata, and resets an in_progress bead to open so a fresh worker can
// re-claim it via the routed queue. When runTargetFallback is non-empty AND the
// bead carries neither run_target nor routed_to, the fallback route is stamped so
// the reopened work stays reachable by the controller demand query. Pass
// runTargetFallback="" for the close-release path, which never stamps a fallback.
//
// The release is CONDITIONAL on the caller's snapshot still being true. Callers
// compute their release set from a List taken earlier in the tick, so by the time
// the write lands a fresh worker may already hold the bead; the raw ops this
// replaced wrote unconditionally and destroyed that claim (dr-huhn). Both tiers
// fence the write on the snapshot: the store's atomic ReleaseIfCurrent when it
// has one, otherwise ONE fenced write (releaseAssignmentFenced) that the store
// lands only while the bead still has the snapshot's status and assignee. A
// store that can do neither is refused with an error, never written blind.
//
// The tier-2 write carries the same fields as the raw release ops in
// releaseWorkFromClosedSessionBead and unclaimWorkAssignedToRetiredSessionBead
// (pinned by the recording-fake write tests), delivered as a fenced write.
// Tier 1 differs by design: ReleaseIfCurrent swaps status/assignee itself, so
// when that tier applies the metadata clear rides a second write — which is
// also why it does not always apply (see singleWriteRequired below).
//
// The tiers return nil when the release landed or the bead had already moved
// on since the snapshot, and an error while the bead may still be assigned (a
// failed write, a refused store, or a fence lost to an unrelated write).
//
// Before either tier, when conditional_writes resolves a writer and the
// snapshot carries a revision, all release fields are applied in one update
// guarded by that revision. Such a snapshot never releases a newer
// incarnation, even one that reuses the same assignee, which the tiers' status
// and assignee fence cannot tell apart. That update returns nil only when the
// release landed or the bead is gone: any write since the snapshot is a
// conflict error, because the guard cannot tell a newer claim from an
// unrelated write. A snapshot at revision 0 is re-read: a legacy row still at
// 0 is fenced at 0, and anything else (a store whose lists carry no revision)
// takes the tiers. Under conditional_writes=require, a store without the
// capability is refused before either tier.
func (w workAssignment) ReleaseWorkBead(item beads.Bead, runTargetFallback string) error {
	return w.releaseWorkBead(item, runTargetFallback, false)
}

// ReleaseDetachedWorkBead is ReleaseWorkBead for a bead carrying gc.detached:
// the release write also clears it, so the reopened bead never carries the
// probe into its next claim.
func (w workAssignment) ReleaseDetachedWorkBead(item beads.Bead, runTargetFallback string) error {
	return w.releaseWorkBead(item, runTargetFallback, true)
}

// withRecord is w whose releases also write record on each bead they give
// back: the move record of a release that waited for its seat's stop
// (ReleaseOpts.Record). The record names no routing key, so it rides
// whichever write carries the release's metadata clear. Where the release is
// one write (the revision-guarded update, the fenced write) the record lands
// with it or not at all. Under the store's conditional release (tier 1) it
// rides the second write, which is made only once the release has landed: a
// bead that had moved on gets no record, and a second write that fails
// leaves a released bead without one, which the returned error names and
// nothing retries. A nil record is w as it was.
func (w workAssignment) withRecord(record map[string]string) workAssignment {
	w.record = record
	return w
}

// releaseWorkBead is ReleaseWorkBead, clearing gc.detached in the same write
// when clearDetached is set.
func (w workAssignment) releaseWorkBead(item beads.Bead, runTargetFallback string, clearDetached bool) error {
	store := w.unwrapped()
	if store == nil {
		return nil
	}
	metadata := clearedSessionAffinityMetadata()
	if clearDetached {
		metadata[beadmeta.DetachedMetadataKey] = ""
	}
	for key, value := range w.record {
		metadata[key] = value
	}
	stampFallbackRoute := runTargetFallback != "" &&
		strings.TrimSpace(item.Metadata[beadmeta.RunTargetMetadataKey]) == "" &&
		strings.TrimSpace(item.Metadata[beadmeta.RoutedToMetadataKey]) == ""
	if stampFallbackRoute {
		metadata[beadmeta.RunTargetMetadataKey] = runTargetFallback
	}
	update := beads.UpdateOpts{
		Assignee: stringPtr(""),
		Metadata: metadata,
	}
	if item.Status == "in_progress" {
		update.Status = stringPtr("open")
	}
	if _, handled, err := releaseWorkAssignmentIfRevisionMatches(store, item, update); handled {
		return err
	}
	// Tier 1 clears status/assignee atomically but leaves the metadata to a second
	// write, so it is usable only when that second write is not routing-
	// consequential. Each condition below makes it so, and in the gap between the
	// two writes the bead is open and unassigned:
	//
	//   - a fallback route to stamp: the bead carries neither run_target nor
	//     routed_to, leaving it invisible to the controller demand query and to
	//     the orphan sweep (which scans only assigned work). If the second write
	//     then fails, nothing revisits the bead and it is stranded silently.
	//   - an active continuation group: gc.continuation_group is still set, and a
	//     concurrent `gc hook --claim` reads it to vacuum this bead and its
	//     {root, group} siblings onto the claiming session. This is the same
	//     hazard releaseOrphanedPoolAssignment bypasses tier 1 for, and it is read
	//     from the same snapshot for the same reason: a group stamped after the
	//     caller's List but before this write still takes tier 1. Narrowing that
	//     would need a live metadata re-read on every release, and it is the
	//     assignee — not the group — that tier 1 verifies atomically.
	//   - a gc.detached to clear: left behind by a failed second write, the
	//     probe would ride into the bead's next claim, where a probe that no
	//     longer observes its socket holds the work for good.
	//
	// Either way the release must land as ONE write, which is what tier 2 does:
	// status, assignee and metadata in a single fenced write, so the bead is
	// never claimable in a half-released state.
	singleWriteRequired := stampFallbackRoute || beadHasActiveContinuationGroup(item) || clearDetached
	// Tier 1: the store's atomic conditional release. A release computed from a
	// snapshot must never write over an assignee that changed after that
	// snapshot was taken.
	if !singleWriteRequired {
		released, handled, err := releaseWorkAssignmentIfCurrent(store, item)
		if err != nil {
			// Surface the failure. Callers gate on it: a swallowed error here
			// reads as a successful release, and repairStrandedPoolWorkerBead
			// would then close the session bead while its work is still
			// assigned to it, with nothing left watching the work.
			return err
		}
		if handled {
			if !released {
				return nil
			}
			// If this metadata clear fails the error propagates, but no retry
			// follows: the bead is already unassigned, so the next tick's
			// OpenAssignedTo sweep will not see it again. A bead whose SNAPSHOT
			// carried a continuation group took the single-write path above and
			// cannot be here, so what is normally left behind is only the
			// advisory SessionAffinityMetadataKey. The exception is the same
			// snapshot-bound gap singleWriteRequired documents: a group stamped
			// after the caller's List still reaches this second write, and if
			// this write fails that group outlives the release.
			if err := store.Update(item.ID, beads.UpdateOpts{Metadata: metadata}); err != nil {
				return fmt.Errorf("clearing session affinity on %q after conditional release: %w", item.ID, err)
			}
			return nil
		}
	}
	// Tier 2: no usable conditional verb (or a route to stamp). The release is
	// one write fenced on the snapshot (releaseAssignmentFenced), never an
	// unconditional one. A bead that moved on since the snapshot is left alone
	// and reported as no error, like tier 1's lost race. A write the store
	// could not fence, or a fence lost to a write that may not have touched
	// the assignment, leaves the bead assigned and returns an error, so a
	// caller that gates a close on this release does not close over it.
	outcome, err := releaseAssignmentFenced(store, item, update)
	if err != nil {
		return fmt.Errorf("releasing %q: %w", item.ID, err)
	}
	switch outcome {
	case fencedReleaseChanged:
		log.Printf("ReleaseWorkBead: skipping release for %s: assignment changed between snapshot and release write", item.ID)
	case fencedReleaseLost:
		return fmt.Errorf("releasing %q: the bead changed after the re-read; it stays assigned until the next pass", item.ID)
	case fencedReleaseRefused:
		return fmt.Errorf("releasing %q: the store cannot release it conditionally: %w", item.ID, beads.ErrConditionalWriteUnsupported)
	}
	return nil
}

// fencedReleaseOutcome is what releaseAssignmentFenced did with a release.
// Every outcome other than fencedReleaseApplied wrote nothing.
type fencedReleaseOutcome int

const (
	// fencedReleaseApplied: the release landed.
	fencedReleaseApplied fencedReleaseOutcome = iota
	// fencedReleaseChanged: the bead no longer has the snapshot's status and
	// assignee (or is gone), so the release no longer applies.
	fencedReleaseChanged
	// fencedReleaseLost: another write moved the revision after the re-read.
	// It may not have touched the assignment, so the bead may still need the
	// release on the next pass.
	fencedReleaseLost
	// fencedReleaseRefused: the store cannot fence the write.
	fencedReleaseRefused
)

// releaseAssignmentFenced writes opts, a release (or ReassignWorkBead's
// reassign) decided from the snapshot wb, as ONE write that lands only while
// the bead still has wb's status and assignee. Any read may be stale, so the
// fence is at the write:
//
//  1. Where the store has a guarded update (beads.AssignmentGuardedUpdaterFor:
//     BdStore with `bd update --if-status --if-assignee`), the backend checks
//     wb's status and assignee in the same write. No re-read is needed, and a
//     mismatch is fencedReleaseChanged.
//  2. Otherwise, where the store resolves a conditional writer
//     (beads.ConditionalWriterForTarget), the bead is re-read live, checked
//     against wb, and written with UpdateIfMatch on that read's revision. A
//     stale re-read fails the fence too.
//  3. A store that offers neither, or answers both with
//     beads.ErrConditionalWriteUnsupported, is fencedReleaseRefused. It is
//     never written blind: a claim clobbered by a blind release reads back
//     empty and leaves no trace.
//
// The guarded update is tried first because on BdStore, which has no
// --if-revision, the conditional writer resolves and then refuses at call
// time, after the re-read has already cost a bd call.
func releaseAssignmentFenced(store beads.Store, wb beads.Bead, opts beads.UpdateOpts) (fencedReleaseOutcome, error) {
	if updater, ok := beads.AssignmentGuardedUpdaterFor(store); ok {
		updated, err := updater.UpdateIfAssignment(wb.ID, wb.Status, strings.TrimSpace(wb.Assignee), opts)
		switch {
		case err == nil && updated:
			return fencedReleaseApplied, nil
		case err == nil:
			return fencedReleaseChanged, nil
		case !beads.IsConditionalWriteUnsupported(err):
			return fencedReleaseRefused, err
		}
	}
	writer, ok := beads.ConditionalWriterForTarget(store)
	if !ok {
		return fencedReleaseRefused, nil
	}
	current, err := beads.HandlesFor(store).Live.Get(wb.ID)
	if errors.Is(err, beads.ErrNotFound) {
		return fencedReleaseChanged, nil
	}
	if err != nil {
		return fencedReleaseRefused, fmt.Errorf("re-reading before release: %w", err)
	}
	if current.Status != wb.Status || strings.TrimSpace(current.Assignee) != strings.TrimSpace(wb.Assignee) {
		return fencedReleaseChanged, nil
	}
	err = writer.UpdateIfMatch(wb.ID, current.Revision, opts)
	switch {
	case err == nil:
		return fencedReleaseApplied, nil
	case beads.IsPreconditionFailed(err):
		return fencedReleaseLost, nil
	case beads.IsConditionalWriteUnsupported(err):
		return fencedReleaseRefused, nil
	default:
		return fencedReleaseRefused, err
	}
}

// releaseWorkAssignmentIfRevisionMatches keeps assignment and affinity cleanup
// in one CAS on the snapshot's revision. Unlike the legacy tiers' status and
// assignee fence, it also refuses a newer claim that reuses the snapshot's
// assignee. A conflict belongs to a later tick's fresh liveness decision, not
// an immediate retry with a newer revision and the same stale release decision.
// Return the conflict: the assignee may be unchanged, so callers must not count
// it as a completed release when deciding whether to close the owning session.
//
// A snapshot at revision 0 is one of two rows: a legacy row whose real
// revision is 0, or a row listed by a store whose list reads carry no revision
// (BdStore: `bd list --json` publishes none, mc-3c8h5). One live read tells
// them apart for this write. Live at 0 too, the release is fenced at 0 like any
// revision: every capable store compares it exactly, and the write moves the
// row off 0. Live at anything else, the snapshot's revision is unknown (or the
// row moved since), and the release is left to the legacy tiers
// (handled=false), which fence on the live status and assignee; refusing those
// would strand every claim on a store whose lists carry no revision.
//
// The live read is HandlesFor(store).Live, as releaseAssignmentFenced's is, so
// over a cache it must read the backing row: a stale 0 there would fence the
// release on a revision the row no longer holds, refused on every tick rather
// than left to the tiers. A leaf store, a store with Handles of its own (a
// CachingStore reads its backing) and a typed class handle over either (which
// forwards Handles since T7a) all read it.
func releaseWorkAssignmentIfRevisionMatches(store beads.Store, item beads.Bead, update beads.UpdateOpts) (released, handled bool, err error) {
	writer, _, err := beads.ResolveConditionalWriter(store)
	if err != nil {
		return false, true, fmt.Errorf("conditional release of %q: %w", item.ID, err)
	}
	if writer == nil {
		return false, false, nil
	}
	if item.Revision == 0 {
		current, err := beads.HandlesFor(store).Live.Get(item.ID)
		switch {
		case errors.Is(err, beads.ErrNotFound):
			log.Printf("conditional release of %q: skipping removed bead: %v", item.ID, err)
			return false, true, nil
		case err != nil:
			return false, true, fmt.Errorf("conditional release of %q: re-reading its revision: %w", item.ID, err)
		case current.Revision != 0:
			return false, false, nil
		}
	}
	if err := writer.UpdateIfMatch(item.ID, item.Revision, update); err != nil {
		if errors.Is(err, beads.ErrNotFound) {
			log.Printf("conditional release of %q: skipping removed bead: %v", item.ID, err)
			return false, true, nil
		}
		return false, true, fmt.Errorf("conditional release of %q: %w", item.ID, err)
	}
	return true, true, nil
}

// releaseWorkAssignmentIfCurrent attempts the store's atomic conditional
// release. handled reports whether the conditional path owns the outcome (so
// the caller must not fall through to an unconditional write); released reports
// whether the assignment was actually cleared.
//
// It mirrors releasePoolAssignmentIfCurrent: the verb's contract covers
// in_progress assignments with a known assignee, and the capability is asserted
// on the unwrapped Store because a class wrapper does not promote optional
// capabilities.
func releaseWorkAssignmentIfCurrent(store beads.Store, item beads.Bead) (released, handled bool, err error) {
	expectedAssignee := strings.TrimSpace(item.Assignee)
	if item.Status != "in_progress" || expectedAssignee == "" {
		return false, false, nil
	}
	releaser, ok := store.(beads.ConditionalAssignmentReleaser)
	if !ok {
		return false, false, nil
	}
	released, err = releaser.ReleaseIfCurrent(item.ID, expectedAssignee)
	if err != nil {
		if errors.Is(err, beads.ErrConditionalReleaseUnsupported) {
			return false, false, nil
		}
		// The store supports conditional release but this attempt failed. Do NOT
		// downgrade to an unconditional write that could clobber a concurrent
		// re-claim, and do NOT report success: the assignment is still live and
		// the caller must count this as a failed unassign.
		return false, true, fmt.Errorf("conditional release of %q: %w", item.ID, err)
	}
	if !released {
		// Not a failure: the bead now belongs to someone else, so there is
		// nothing for this release to detach and the caller may proceed.
		log.Printf("ReleaseWorkBead: skipping release for %s: assignment changed since snapshot (re-claimed or transitioned)", item.ID)
	}
	return released, true, nil
}

// liveWorkAssignmentAssigneeMatches reports whether a WORK bead still carries the
// (status, assignee) pair a caller's earlier snapshot recorded. The pool path in
// pool_session_name.go uses it as its pre-write staleness check; the work path
// here fences its writes instead (releaseAssignmentFenced).
//
// It uses a LIVE list query, not Get, and that choice is load-bearing: the
// candidate came from a snapshot, and CachingStore.Get serves a clone straight
// from the in-memory cache for a bead that is tracked and not dirty
// (internal/beads/caching_store_reads.go). A cached read here would re-verify
// the caller's stale snapshot against an equally stale cache and confirm it,
// which reproduces the exact clobber this guard exists to prevent.
//
// It is a list, not a Get, for a second reason: bd omits parked rows (blocked,
// deferred) from --status=open server side, while the reaper's candidate read
// stays on the collapsed-status cache tier (gc-ft31x) that labels them "open".
// A Get would see "open" for such a row and confirm it; the list drops it, so a
// parked claim is never reported current.
//
// The list is scoped to the expected assignee. A whole-status list reads every
// row of the status (~1.5 s for 9k rows) for each candidate on each tick, and
// the answer only ever concerns this assignee's rows. An empty expected
// assignee means no filter.
//
// expectedStatus must be the status the caller observed: if the bead has since
// transitioned (a concurrent claim moved open→in_progress, or another release
// moved in_progress→open) the snapshot's decision is no longer safe. A bead
// absent from the live result no longer holds that status, so it is not current
// and not an error.
//
// A read failure returns the error rather than a verdict. Writing on an
// unverified snapshot can destroy a live worker's claim, and reporting the write
// as done when the read failed would let a caller close a session bead whose work
// is still assigned to it.
func liveWorkAssignmentAssigneeMatches(store beads.Store, id, expectedStatus, expectedAssignee string) (bool, error) {
	id = strings.TrimSpace(id)
	expectedStatus = strings.TrimSpace(expectedStatus)
	if store == nil || id == "" || expectedStatus == "" {
		return false, nil
	}
	work, err := store.List(beads.ListQuery{
		Assignee: strings.TrimSpace(expectedAssignee),
		Status:   expectedStatus,
		Live:     true,
		TierMode: beads.TierBoth,
	})
	if err != nil {
		return false, fmt.Errorf("live work-assignment verification of %q: %w", id, err)
	}
	for _, wb := range work {
		if wb.ID != id {
			continue
		}
		return strings.TrimSpace(wb.Assignee) == strings.TrimSpace(expectedAssignee), nil
	}
	return false, nil
}

// ReassignWorkBead re-homes one WORK bead onto a new session identity, writing
// the same fields as the raw reassign op in
// reassignWorkAssignedToRetiredSessionBead, Assignee=&new. It deliberately
// touches neither Status nor Metadata.
//
// The write is CONDITIONAL on item still having the status and assignee the
// caller's snapshot saw. Both callers walk an OpenAssignedTo list taken earlier
// in the tick (session_beads.go), so this carries the same lost-update hazard as
// the release path (dr-huhn): a fresh worker can claim the bead between the list
// and the write, and an unconditional reassign then stamps the retired session's
// successor over that live claim. So the reassign is ONE write fenced on the
// snapshot (releaseAssignmentFenced), with its outcomes read as ReleaseWorkBead's
// tier 2 reads them: a bead that moved on is skipped with no error, and a write
// the store could not fence, or a fence lost to a write that may not have
// touched the assignment, leaves the bead with the retired identity and returns
// an error. The callers log it, and the next pass retries.
func (w workAssignment) ReassignWorkBead(item beads.Bead, newSessionID string) error {
	store := w.unwrapped()
	if store == nil {
		return nil
	}
	outcome, err := releaseAssignmentFenced(store, item, beads.UpdateOpts{Assignee: &newSessionID})
	if err != nil {
		return fmt.Errorf("reassigning %q: %w", item.ID, err)
	}
	switch outcome {
	case fencedReleaseChanged:
		log.Printf("ReassignWorkBead: skipping reassign for %s: assignment changed between snapshot and reassign write", item.ID)
	case fencedReleaseLost:
		return fmt.Errorf("reassigning %q: the bead changed after the re-read; it stays with the retired session until the next pass", item.ID)
	case fencedReleaseRefused:
		return fmt.Errorf("reassigning %q: the store cannot reassign it conditionally: %w", item.ID, beads.ErrConditionalWriteUnsupported)
	}
	return nil
}

// ClearDetachedProbe clears the detached-probe metadata contract on a WORK bead,
// emitting SetMetadata(id, gc.detached, "") — the empty-string clear semantics
// the raw clearDetachedProbeMetadata op used. Best-effort: a nil store or empty
// id is a no-op, and a write error is returned for the caller to log.
func (w workAssignment) ClearDetachedProbe(beadID string) error {
	store := w.unwrapped()
	if store == nil || beadID == "" {
		return nil
	}
	return store.SetMetadata(beadID, beadmeta.DetachedMetadataKey, "")
}
