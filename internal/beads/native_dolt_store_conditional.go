package beads

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strconv"
	"strings"

	"github.com/gastownhall/gascity/internal/beadmeta"
	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

var (
	_ ConditionalWriter                = (*NativeDoltStore)(nil)
	_ AtomicConditionalCloser          = (*NativeDoltStore)(nil)
	_ MetadataCASWriter                = (*NativeDoltStore)(nil)
	_ conditionalWriteCapabilityProber = (*NativeDoltStore)(nil)
	_ conditionalLabelsGuard           = (*NativeDoltStore)(nil)
	_ AssignmentGuardedUpdater         = (*NativeDoltStore)(nil)
)

// CloseWithMetadataIfMatch merges metadata into id and closes it in one
// atomic issueops.BatchApplier request, but only while the exact opaque row
// version still matches.
//
// The role's own MetadataPatch.Set performs the key-level merge the old
// hand-rolled read-modify-write used to do by hand, so the update item only
// ever carries the caller's delta. The one thing that merge cannot give us is
// the CLOSE REASON: tx.CloseIssue always took an explicit reason string, and
// this store's convention stashes it in metadata["close_reason"] rather than
// threading it through every caller as its own argument. So the merged view
// is still computed here, LOCALLY and PURELY for that one string — current
// metadata (from the pre-read) overlaid with the caller's delta, read back
// for "close_reason" — and never written anywhere itself; the actual
// persisted write is the role's own per-key merge below.
//
// Because the delta travels as a role patch, the role checks each of its
// keys (never the row's existing ones) against the metadata-key rule it
// applies to standalone Update, which beadmeta.ValidKeyPattern mirrors. A
// non-conforming key fails the whole request, so the close does not land
// either; TestNativeDoltStoreMetadataKeyRuleSplitsByRoute pins this.
//
// ONE REQUEST, TWO ITEMS, ONE FENCE. The update item carries ExpectedVersion;
// the close item does not, because UpdateItem.ExpectedVersion's
// "already-touched" rule (issueops/batchapplier.go) forbids guarding the same
// row twice in one request, and a second guard would be redundant anyway: the
// whole request is one transaction, so once the update's fence passes nothing
// can interleave before the close lands beside it.
//
// The returned Bead is read back AFTER that transaction commits; it is not the
// row the transaction wrote. A reopen or delete landing between the commit and
// the readback makes this report an error for a close that did commit, and
// the returned Bead can carry a later writer's revision.
func (s *NativeDoltStore) CloseWithMetadataIfMatch(id string, expectedRevision int64, metadata map[string]string) (Bead, error) {
	noteSessionKeysByID(s.Get, id, metadata)
	if err := s.readOnlyGuard(); err != nil {
		return Bead{}, err
	}
	if err := s.refuseWithheldFence(id); err != nil {
		return Bead{}, err
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return Bead{}, err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	reader, err := storage.IssueReader()
	if err != nil {
		return Bead{}, nativeStoreError(id, err)
	}
	current, err := reader.Get(ctx, issueops.GetRequest{ID: id})
	if err != nil {
		return Bead{}, nativeReadNotFound(id, err)
	}
	if current == nil {
		return Bead{}, fmt.Errorf("bead %q: %w", id, ErrNotFound)
	}

	currentMetadata, err := metadataMapFromNative(current.Metadata)
	if err != nil {
		return Bead{}, fmt.Errorf("parsing metadata for bead %q: %w", id, err)
	}
	merged := make(map[string]string, len(currentMetadata))
	for key, value := range currentMetadata {
		merged[key] = value
	}
	for key, value := range metadata {
		merged[key] = value
	}
	reason := strings.TrimSpace(merged["close_reason"])

	patch, err := nativeIssuePatchFromUpdateOpts(UpdateOpts{Metadata: metadata})
	if err != nil {
		return Bead{}, fmt.Errorf("conditional close %s: %w", id, err)
	}

	// See UpdateIfMatch/CloseIfMatch: wrap only the checked write so a
	// transient serialization conflict is retried while a version mismatch
	// still short-circuits through conditionalWriteError. reason and patch are
	// deterministic functions of the pre-read issue and the caller's metadata
	// and stay valid across attempts; if another writer actually touched this
	// row in between, the update item's ExpectedVersion refuses the retry
	// instead of silently reusing a stale reason.
	err = retryOnNativeDoltSerializationConflict("close_with_metadata_if_match", id, func() error {
		applier, err := storage.BatchApplier()
		if err != nil {
			return nativeStoreError(id, err)
		}
		_, err = applier.ApplyBatch(ctx, issueops.ApplyBatchRequest{
			Actor: s.actor,
			Items: []issueops.ApplyItem{
				{
					Kind: issueops.ItemUpdate,
					Update: &issueops.UpdateItem{
						Target:          issueops.Ref{ID: id},
						Patch:           patch,
						ExpectedVersion: &expectedRevision,
					},
				},
				{
					Kind: issueops.ItemClose,
					Close: &issueops.CloseItem{
						Target: issueops.Ref{ID: id},
						Reason: reason,
						// Force: the old path was CloseIssueInTx, which was
						// policy-free -- it had no blocker/open-child refusal
						// to bypass. Every other close this store issues
						// (e.g. CloseAll) also forces, so this is a direct
						// behavior match, not a new allowance: without it, a
						// parent with an open child would newly refuse a
						// close that used to succeed unconditionally.
						Force: true,
					},
				},
			},
			Provenance: fmt.Sprintf("gc: fenced metadata close bead %s", id),
		})
		return err
	})
	if err != nil {
		return Bead{}, s.conditionalWriteError(ctx, storage, id, expectedRevision, err)
	}

	final, err := reader.Get(ctx, issueops.GetRequest{ID: id})
	if err != nil {
		return Bead{}, nativeReadNotFound(id, err)
	}
	if final == nil {
		return Bead{}, fmt.Errorf("bead %q: %w", id, ErrNotFound)
	}
	if final.Status != beadslib.StatusClosed {
		return Bead{}, fmt.Errorf("closing bead %q atomically: transaction returned status %q", id, final.Status)
	}
	// The returned row carries the anchor's stored edges, read the way Get
	// reads them, and vouches for them (Bead.DependenciesComplete), so a cache
	// installs this row's edge set as the bead's whole topology.
	edges, err := readAnchorEdges(ctx, storage, id)
	if err != nil {
		return Bead{}, err
	}
	if edges.Missing {
		return Bead{}, fmt.Errorf("bead %q: deleted while it was read: %w", id, ErrNotFound)
	}
	return beadFromNativeIssueDetails(final, edges)
}

// probeConditionalWriteCapability reports whether the native backend actually
// exposes every issueops role the conditional-write cluster depends on:
// IssueLifecycle (UpdateIfMatch/CloseIfMatch), Deleter (DeleteIfMatch),
// BatchApplier (the assignee/status update door and CloseWithMetadataIfMatch),
// IssueReader (the pre-reads CloseIfMatch/CloseWithMetadataIfMatch need for
// their close reason) and EdgeReader (the stored edges the row
// CloseWithMetadataIfMatch returns carries). A storage value that answers
// acquireStorage but refuses one of these roles with *beads.ErrUnsupported is
// NOT conditional-write capable, and this probe must say so rather than claim
// unconditional support.
func (s *NativeDoltStore) probeConditionalWriteCapability() (bool, string) {
	if reason := s.revisionFencesWithheld; reason != "" {
		return false, reason
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return false, err.Error()
	}
	defer release()
	if _, err := storage.IssueLifecycle(); err != nil {
		return false, err.Error()
	}
	if _, err := storage.Deleter(); err != nil {
		return false, err.Error()
	}
	if _, err := storage.BatchApplier(); err != nil {
		return false, err.Error()
	}
	if s.capabilityDegraded(nativeCapBatchApply) {
		return false, "the bead server does not serve " + nativeCapBatchApply
	}
	if _, err := storage.IssueReader(); err != nil {
		return false, err.Error()
	}
	if _, err := storage.EdgeReader(); err != nil {
		return false, err.Error()
	}
	return true, "native beads backend exposes the issueops lifecycle, deleter, batch-apply, reader and edge-reader roles"
}

// conditionalWriteVeto reports whether refusal is the backend refusing a
// conditional write as such: it names a capability token, an operation the
// server does not advertise. A refusal of a request field (the client's
// inexpressible-member refusal names the role method, and no token) is a fact
// about that request and keeps its own error.
func conditionalWriteVeto(refusal *beadslib.ErrUnsupported) bool {
	return refusal != nil && strings.TrimSpace(refusal.Capability) != ""
}

// markLibraryExtensionStore records that the factory opened this store
// through the library-extension arm. The factory calls it before
// handing the store out, so it needs no lock. It has three effects:
//
//   - The store offers no conditional (revision-fenced) writes.
//     ResolveConditionalWriter reports it incapable: under auto its callers
//     take their legacy, unfenced write path with a loud degrade, and under
//     require they are refused. A served backend may keep no row revisions it
//     can fence on, and a front end between the client and such a backend may
//     report the backend's refusal of a fenced mutation as an unknown outcome
//     rather than as a refusal. A fenced write would then come back "maybe
//     committed", which is worse than not offering the fence. The client
//     publishes no capability that says whether a backend honors revision
//     fences, so this is decided by the open path, not per server.
//   - AtomicTx reports false until a batch apply has succeeded on the store,
//     because the backend may not serve batch apply at all.
//   - Its rows do not vouch for their edges (listIncludesCompleteDependencies),
//     because a served listing row may carry none. The scope-rooted opens
//     withdraw that claim for every served scope already (servedRows); the
//     mark withdraws it for a store the arm opened by any other means.
//
// The mark is a property of this open path only. Another path that opens a
// native store over a served backend (a storage binding's own open) does not
// set it, and keeps the store's default answers to the first two; its rows
// are unvouched all the same, because that open sets servedRows.
func (s *NativeDoltStore) markLibraryExtensionStore() {
	s.revisionFencesWithheld = libraryExtensionConditionalWritesReason
	s.libraryExtension = true
}

// noteRemoteLedger records the remote ledger a library-extension store reads,
// keyed as libraryOpenRetryKey keys it, so its full scans share the process's
// one-request cool-down for that ledger (native_list_remote_one_read.go). The
// factory calls it before handing the store out, so it needs no lock.
func (s *NativeDoltStore) noteRemoteLedger(key string) {
	s.remoteLedgerKey = key
}

// libraryExtensionConditionalWritesReason is the capability veto a
// library-extension (http, `bd connect`) store answers with. It is worded as
// the bd-CLI lane's veto for the same scope (BdStore over an http scope), so
// the two lanes read alike.
const libraryExtensionConditionalWritesReason = "conditional writes are not offered on an http (bd connect) scope: a hosted server reports a refused revision check as an unknown outcome"

// refuseWithheldFence refuses a conditional write on a store whose revision
// fences are withheld (markLibraryExtensionStore), before anything is sent.
// ResolveConditionalWriter already reports such a store incapable; this guard
// also covers a caller that holds the store and calls a fenced verb directly,
// and the metadata compare-and-set, which a front end may relay to a backend
// that refuses it as an unknown outcome too.
func (s *NativeDoltStore) refuseWithheldFence(id string) error {
	if reason := s.revisionFencesWithheld; reason != "" {
		return fmt.Errorf("bead %q: %w: %s", id, ErrConditionalWriteUnsupported, reason)
	}
	return nil
}

// conditionalLabelsGuarded reports that UpdateIfMatch applies labels in the
// transaction that checks the row version, and moves the version with them
// (updateLabelsIfMatch).
func (s *NativeDoltStore) conditionalLabelsGuarded() bool { return true }

// UpdateIfMatch applies row-backed opts only while id still has
// expectedRevision.
//
// An assignee edit waives the assignee-transfer guard, and a status edit the
// close policy, closing edits included, as Update does. BdStore.UpdateIfMatch
// waives less, deliberately: bd's one --force flag waives both, so a fenced
// edit that closes carries neither waiver there, and one that reassigns a
// live claim or closes over open children lands here but is refused there.
//
// Both doors below send opts.Metadata to the role as a patch, so the role
// checks each of its keys against the metadata-key rule it applies to
// standalone Update, which beadmeta.ValidKeyPattern mirrors, and a
// non-conforming key fails the write.
// TestNativeDoltStoreMetadataKeyRuleSplitsByRoute pins this beside the
// routes that accept such a key.
func (s *NativeDoltStore) UpdateIfMatch(id string, expectedRevision int64, opts UpdateOpts) error {
	noteSessionKeysByID(s.Get, id, opts.Metadata)
	if err := s.readOnlyGuard(); err != nil {
		return err
	}
	if err := s.refuseWithheldFence(id); err != nil {
		return err
	}
	if err := validateConditionalUpdateOpts(opts, s.conditionalLabelsGuarded()); err != nil {
		return fmt.Errorf("conditional update %s: %w", id, err)
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return err
	}
	defer release()
	if len(opts.Labels) > 0 || len(opts.RemoveLabels) > 0 {
		return s.updateLabelsIfMatch(storage, id, expectedRevision, opts)
	}
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	patch, err := nativeIssuePatchFromUpdateOpts(opts)
	if err != nil {
		return fmt.Errorf("conditional update %s: %w", id, err)
	}

	// Retry a transient native-Dolt serialization conflict rather than letting
	// it escape raw: embedded-Dolt has no internal withRetryTx, and the
	// nudge-queue CAS loop only re-drives PreconditionFailedError, so an
	// un-retried conflict would hard-fail to an API 500. The fence is
	// unaffected — ExpectedVersion is re-checked every attempt and a genuine
	// mismatch returns issueops.ErrVersionMismatch, which is not a
	// serialization conflict, so precondition failures still propagate
	// immediately (never retried). Mirrors DeleteIfMatch/CloseWithMetadataIfMatch.
	//
	// An assignee or status edit waives its guard and takes the single-item
	// batch door, the same split updateOnceThroughFacade makes. The plain
	// door is not what lacks the waiver: issueops.UpdateRequest carries both
	// force members, and so does the server's update request. The http
	// client is the constraint. It refuses them on updateIssue
	// (W-UpdateRequest.*) but sends them on the apply item. An UpdateItem
	// follows UpdateRequest's rules, ExpectedVersion included, so the fence
	// is the same on either door. validateConditionalUpdateOpts has already
	// rejected ParentID/Labels, so the apply patch's missing parent_id
	// (W-ApplyPatch.ParentID) never reaches this door.
	err = retryOnNativeDoltSerializationConflict("update_if_match", id, func() error {
		if opts.Assignee != nil || opts.Status != nil {
			applier, err := storage.BatchApplier()
			if err != nil {
				return nativeStoreError(id, err)
			}
			_, err = applier.ApplyBatch(ctx, issueops.ApplyBatchRequest{
				Actor: s.actor,
				Items: []issueops.ApplyItem{{
					Kind: issueops.ItemUpdate,
					Update: &issueops.UpdateItem{
						Target:                issueops.Ref{ID: id},
						Patch:                 patch,
						ExpectedVersion:       &expectedRevision,
						ForceAssigneeTransfer: opts.Assignee != nil,
						ForceClosePolicy:      opts.Status != nil,
					},
				}},
				Provenance: "gc: conditional update " + id,
			})
			return err
		}
		ops, err := storage.IssueLifecycle()
		if err != nil {
			return nativeStoreError(id, err)
		}
		_, err = ops.Update(ctx, issueops.UpdateRequest{
			Actor:           s.actor,
			IssueID:         id,
			Patch:           patch,
			ExpectedVersion: &expectedRevision,
		})
		return err
	})
	return s.conditionalWriteError(ctx, storage, id, expectedRevision, err)
}

// updateLabelsIfMatch is UpdateIfMatch for opts that carry labels: one
// transaction checks the row version, then applies the row fields and the
// label writes. Upstream label writes touch only the label and event tables
// (wisp_labels and wisp_events for a wisp), which leave the row version where
// it was, so the transaction also advances beadmeta.LabelRevisionMetadataKey
// in the row's metadata. That issues-row (or wisps-row) change mints a fresh
// row version, so a CAS read before this write fails afterwards.
//
// The key is bookkeeping, not desired state: a caller comparing metadata for
// convergence must ignore it, and nothing else reads it.
func (s *NativeDoltStore) updateLabelsIfMatch(storage beadslib.Storage, id string, expectedRevision int64, opts UpdateOpts) error {
	return retryOnNativeDoltSerializationConflict("update_labels_if_match", id, func() error {
		ctx, cancel := nativeDoltOperationContext(context.TODO())
		defer cancel()
		return storage.RunInTransaction(ctx, fmt.Sprintf("gc: fenced label update bead %s", id), func(tx beadslib.Transaction) error {
			issue, err := tx.GetIssue(ctx, id)
			if err != nil {
				return nativeStoreError(id, err)
			}
			if issue == nil {
				return fmt.Errorf("bead %q: %w", id, ErrNotFound)
			}
			if issue.RowVersion != expectedRevision {
				return &PreconditionFailedError{
					ID:       id,
					Expected: expectedRevision,
					Current:  issue.RowVersion,
					Raw:      "native row-version mismatch",
				}
			}
			stamped := opts
			stamped.Metadata = maps.Clone(opts.Metadata)
			if stamped.Metadata == nil {
				stamped.Metadata = make(map[string]string, 1)
			}
			stamped.Metadata[beadmeta.LabelRevisionMetadataKey] = nextConditionalLabelRevision(issue.Metadata)
			return s.applyUpdateInTx(ctx, tx, id, stamped)
		})
	})
}

// nextConditionalLabelRevision returns a beadmeta.LabelRevisionMetadataKey
// value that differs from the one raw holds, so writing it always changes the
// row.
func nextConditionalLabelRevision(raw json.RawMessage) string {
	var fields map[string]json.RawMessage
	var prev string
	if json.Unmarshal(raw, &fields) == nil {
		_ = json.Unmarshal(fields[beadmeta.LabelRevisionMetadataKey], &prev)
	}
	n, _ := strconv.ParseInt(prev, 10, 64)
	return strconv.FormatInt(n+1, 10)
}

// CloseIfMatch closes id only while it still has expectedRevision.
func (s *NativeDoltStore) CloseIfMatch(id string, expectedRevision int64) error {
	if err := s.readOnlyGuard(); err != nil {
		return err
	}
	if err := s.refuseWithheldFence(id); err != nil {
		return err
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	reader, err := storage.IssueReader()
	if err != nil {
		return nativeStoreError(id, err)
	}
	current, err := reader.Get(ctx, issueops.GetRequest{ID: id})
	if err != nil {
		return nativeReadNotFound(id, err)
	}
	if current == nil {
		return fmt.Errorf("bead %q: %w", id, ErrNotFound)
	}
	reason := nativeCloseReasonFromIssue(&current.Issue)

	// See UpdateIfMatch: wrap only the checked write so a transient
	// serialization conflict is retried while a version mismatch still
	// short-circuits through conditionalWriteError. The pre-read close reason is
	// a deterministic function of the issue and stays valid across attempts.
	err = retryOnNativeDoltSerializationConflict("close_if_match", id, func() error {
		lifecycle, err := storage.IssueLifecycle()
		if err != nil {
			return nativeStoreError(id, err)
		}
		_, err = lifecycle.Close(ctx, issueops.CloseRequest{
			Actor:           s.actor,
			IssueID:         id,
			Reason:          reason,
			ExpectedVersion: &expectedRevision,
		})
		return err
	})
	return s.conditionalWriteError(ctx, storage, id, expectedRevision, err)
}

// DeleteIfMatch deletes id only while it still has expectedRevision.
//
// ROUTING THIS THROUGH issueops.Deleter CHANGED ONE OBSERVABLE BEHAVIOR,
// DELIBERATELY: the role rewrites every surviving GRAPH NEIGHBOR's text that
// cites the deleted id to `[deleted:<id>]` (Deleter.Delete's doc), bumping
// each rewritten neighbor's own revision, inside the SAME transaction as the
// delete. The raw tx.DeleteIssue this replaced had no such rewrite — a
// neighbor's description, notes, design or acceptance criteria kept citing a
// since-deleted id verbatim, and its revision never moved.
//
// issueops.DeleteRequest has no flag to ask for the old behavior (checked
// against the pinned beads v1.3.1: DeleteRequest carries Actor, IDs,
// ExpectedVersion, Cascade, Force and DryRun, and none of them is "skip the
// rewrite" — see issueops.Deleter's doc, "WHICH ROWS GET REWRITTEN"). This is
// kept anyway, as a DELIBERATE alignment with bd's own delete semantics
// (bd delete has always rewritten citing neighbors this way; this store is
// the one route that had not caught up), pinned by
// TestNativeDoltStoreDeleteIfMatchRewritesNeighborTextThroughFacade. A beads
// follow-up to add a Deleter option that opts out of the rewrite, for a
// caller that genuinely wants the old no-rewrite delete, is open as a
// request to the coordinator rather than something this slice can add
// upstream itself.
func (s *NativeDoltStore) DeleteIfMatch(id string, expectedRevision int64) error {
	if err := s.readOnlyGuard(); err != nil {
		return err
	}
	if err := s.refuseWithheldFence(id); err != nil {
		return err
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	err = retryOnNativeDoltSerializationConflict("delete_if_match", id, func() error {
		deleter, err := storage.Deleter()
		if err != nil {
			return nativeStoreError(id, err)
		}
		// Force:true, no Cascade: see deleteIDs's identical precedent -- the
		// raw tx.DeleteIssue this replaced applied no dependents guard at
		// all, so Cascade would go further than the old behavior and delete
		// rows the caller never named.
		_, err = deleter.Delete(ctx, issueops.DeleteRequest{
			Actor:           s.actor,
			IDs:             []string{id},
			ExpectedVersion: &expectedRevision,
			Force:           true,
		})
		return err
	})
	if err != nil {
		return s.conditionalWriteError(ctx, storage, id, expectedRevision, err)
	}
	if err := s.localStrings.DeleteBead(id); err != nil {
		return fmt.Errorf("deleting bead %q: cleaning up local strings: %w", id, err)
	}
	return nil
}

// TransferIfCurrent moves an in_progress bead from one exact assignee
// spelling to another, only while the bead still carries fromAssignee. See
// BdStore.TransferIfCurrent (bdstore_conditional_release.go) for the
// CLI-facing contract this matches minus the shell mechanics: same
// trim-and-require-both-nonempty precondition, same fromAssignee==toAssignee
// short-circuit, same (true/false, nil) "someone else holds it, or it is no
// longer in progress" outcome on a lost precondition, same readback-decides
// handling of a retried write whose first attempt already committed.
//
// THE ROUTE DIFFERS FROM UpdateIfMatch'S ASSIGNEE BRANCH ON PURPOSE.
// issueops.UpdateRequest.ExpectedAssignee is documented as authorizing the
// Patch.Assignee transfer BY ITSELF ("A match authorizes the requested
// Patch.Assignee transfer: this compare-and-set replaces the ordinary
// anti-steal fence") and ForceAssigneeTransfer "must be false ... when
// [ExpectedAssignee] is non-nil" -- the two are mutually exclusive, not
// complementary. So this goes through the plain storage.IssueLifecycle().Update
// door with ExpectedAssignee/ExpectedStatus set, never the force-waiver batch
// door UpdateIfMatch's assignee branch needs (that door has no
// ExpectedAssignee/ExpectedStatus of its own to offer).
//
// THERE IS NO BD-VERSION-SKEW CASE HERE. BdStore.TransferIfCurrent reports
// ErrConditionalTransferUnsupported when the bd binary on PATH predates the
// --if-assignee/--if-status flags; a native backend has no such external
// binary to be too old, so this method has nothing analogous to return. Any
// operational error the role surfaces beyond the two precondition sentinels
// and ErrNotFound is wrapped and returned as a genuine error, same as every
// other conditional method in this file.
func (s *NativeDoltStore) TransferIfCurrent(id, fromAssignee, toAssignee string) (bool, error) {
	// The read-only latch is checked FIRST, before any validation or the
	// same-assignee short circuit: see
	// TestNativeDoltStoreReadOnlyLatchRefusesEveryMutationWithoutTouchingStorage,
	// which drives this with zero-value args and requires ErrProxiedNativeReadOnly
	// specifically, not a validation error that happens to also refuse.
	if err := s.readOnlyGuard(); err != nil {
		return false, err
	}
	fromAssignee = strings.TrimSpace(fromAssignee)
	toAssignee = strings.TrimSpace(toAssignee)
	if fromAssignee == "" || toAssignee == "" {
		return false, fmt.Errorf("bead %q: transfer-if-current: from and to assignees are required", id)
	}
	if fromAssignee == toAssignee {
		return true, nil
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return false, err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	expectedAssignee := fromAssignee
	expectedStatus := issueops.StatusInProgress
	err = retryOnNativeDoltSerializationConflict("transfer_if_current", id, func() error {
		ops, err := storage.IssueLifecycle()
		if err != nil {
			return nativeStoreError(id, err)
		}
		_, err = ops.Update(ctx, issueops.UpdateRequest{
			Actor:   s.actor,
			IssueID: id,
			Patch: issueops.IssuePatch{
				Assignee: issueops.Field[string]{Set: true, Value: toAssignee},
			},
			ExpectedAssignee: &expectedAssignee,
			ExpectedStatus:   &expectedStatus,
			Provenance:       fmt.Sprintf("gc: transfer-if-current bead %s", id),
		})
		return err
	})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, issueops.ErrAssigneeMismatch) || errors.Is(err, issueops.ErrStatusMismatch) {
		// Either another claimant holds it (or it is no longer in_progress), or
		// a retried attempt already committed this very transfer -- only the
		// readback can tell them apart. Any readback failure (role unsupported,
		// a vanished row) falls through to the "someone else/no longer
		// eligible" (false, nil) answer rather than escalating to an error:
		// the precondition genuinely missed either way.
		if reader, readerErr := storage.IssueReader(); readerErr == nil {
			if current, getErr := reader.Get(ctx, issueops.GetRequest{ID: id}); getErr == nil && current != nil {
				if strings.TrimSpace(current.Assignee) == toAssignee {
					return true, nil
				}
			}
		}
		return false, nil
	}
	if errors.Is(err, issueops.ErrNotFound) {
		return false, nil
	}
	return false, fmt.Errorf("native transfer-if-current %s: %w", id, err)
}

// UpdateIfAssignment applies opts only while id still has expectedStatus and
// expectedAssignee, checked by the backend inside the same write. It is the
// native answer to AssignmentGuardedUpdater, and it matches
// BdStore.UpdateIfAssignment's contract:
//
//   - opts follows the UpdateIfMatch shape: labels, a parent change and
//     UnsetMetadata are refused before anything is sent, because the guard
//     does not cover them. An empty opts and an empty expectedStatus are
//     refused too.
//   - An empty expectedAssignee requires the bead to be unassigned. The role
//     reads a non-nil empty ExpectedAssignee as that guard, not as "no check".
//   - It reports true when the update landed, and false with nothing written
//     when the status or assignee no longer match or the id resolves to no
//     bead: another actor won, and the caller's next pass decides again.
//   - A backend that cannot express the guard (a refusal typed
//     *beadslib.ErrUnsupported) returns ErrConditionalWriteUnsupported, also
//     with nothing written, so the caller refuses rather than writes blind.
//
// A guard miss is read back once before it is reported. If the row already
// holds every field opts sets (a retried write whose first attempt committed,
// or another actor that made the identical change), the update is reported as
// landed; any difference, or a failed readback, keeps the miss.
//
// THIS IS NOT A REVISION FENCE, so it is offered on a library-extension store
// too (markLibraryExtensionStore withholds only the revision fences). The
// guard compares the row's status and assignee, which every read of the
// served surface publishes, and it is the same guard `bd update --if-status
// --if-assignee` sends the same server on the bd-CLI lane.
//
// The write takes the lifecycle role's plain update door, as
// TransferIfCurrent does, because that door carries ExpectedStatus and
// ExpectedAssignee on every backend, including one that does not serve batch
// apply. It sends no force member, as BdStore sends no --force: a matched
// ExpectedAssignee already authorizes an assignee transfer, and a status that
// crosses into the done category answers to the backend's close policy. It
// sends no Provenance either, because the http client refuses that member on
// the plain door.
func (s *NativeDoltStore) UpdateIfAssignment(id, expectedStatus, expectedAssignee string, opts UpdateOpts) (bool, error) {
	if err := s.readOnlyGuard(); err != nil {
		return false, err
	}
	if err := validateConditionalUpdateOpts(opts, false); err != nil {
		return false, fmt.Errorf("native update-if-assignment %s: %w", id, err)
	}
	expectedStatus = strings.TrimSpace(expectedStatus)
	if expectedStatus == "" {
		return false, fmt.Errorf("native update-if-assignment %s: an expected status is required", id)
	}
	expectedAssignee = strings.TrimSpace(expectedAssignee)
	noteSessionKeysByID(s.Get, id, opts.Metadata)
	patch, err := nativeIssuePatchFromUpdateOpts(opts)
	if err != nil {
		return false, fmt.Errorf("native update-if-assignment %s: %w", id, err)
	}
	storage, release, err := s.acquireStorage()
	if err != nil {
		return false, err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	guardStatus := issueops.Status(expectedStatus)
	err = retryOnNativeDoltSerializationConflict("update_if_assignment", id, func() error {
		ops, err := storage.IssueLifecycle()
		if err != nil {
			return err
		}
		_, err = ops.Update(ctx, issueops.UpdateRequest{
			Actor:            s.actor,
			IssueID:          id,
			Patch:            patch,
			ExpectedStatus:   &guardStatus,
			ExpectedAssignee: &expectedAssignee,
		})
		return err
	})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, issueops.ErrStatusMismatch) || errors.Is(err, issueops.ErrAssigneeMismatch) {
		// Either another actor moved the row, or a retried attempt already
		// committed this very update. Only the readback can tell them apart,
		// and any readback failure keeps the miss: nothing was written by
		// this call either way.
		if reader, readerErr := storage.IssueReader(); readerErr == nil {
			if current, getErr := reader.Get(ctx, issueops.GetRequest{ID: id}); getErr == nil && current != nil {
				if nativeRowHoldsUpdate(&current.Issue, opts) {
					return true, nil
				}
			}
		}
		return false, nil
	}
	if errors.Is(nativeStoreError(id, err), ErrNotFound) {
		return false, nil
	}
	if _, unsupported := nativeCapabilityRefusal(err); unsupported {
		return false, fmt.Errorf("bead %q: %w: %w", id, ErrConditionalWriteUnsupported, err)
	}
	return false, fmt.Errorf("native update-if-assignment %s: %w", id, err)
}

// nativeRowHoldsUpdate reports whether row already carries every field opts
// sets, exactly as UpdateIfAssignment would have written it. A metadata value
// of "" is a clear, which an absent key satisfies too. opts never carries
// labels, a parent or UnsetMetadata here (validateConditionalUpdateOpts).
func nativeRowHoldsUpdate(row *beadslib.Issue, opts UpdateOpts) bool {
	if row == nil {
		return false
	}
	if opts.Title != nil && row.Title != *opts.Title {
		return false
	}
	if opts.Status != nil && string(row.Status) != *opts.Status {
		return false
	}
	if opts.Type != nil && string(row.IssueType) != *opts.Type {
		return false
	}
	if opts.Priority != nil && row.Priority != *opts.Priority {
		return false
	}
	if opts.Description != nil && row.Description != *opts.Description {
		return false
	}
	if opts.Assignee != nil && strings.TrimSpace(row.Assignee) != strings.TrimSpace(*opts.Assignee) {
		return false
	}
	if len(opts.Metadata) == 0 {
		return true
	}
	stored, err := metadataMapFromNative(row.Metadata)
	if err != nil {
		return false
	}
	for key, want := range opts.Metadata {
		if stored[key] != want {
			return false
		}
	}
	return true
}

// conditionalWriteError classifies a role refusal for the four conditional
// methods above.
//
// issueops.ErrVersionMismatch -- NOT beadslib.ErrVersionMismatch, a
// different sentinel from the internal storage package that the raw
// UpdateIssueChecked/CloseIssueChecked/RunInTransaction paths this replaced
// used to return -- is the role's version-fence refusal, matched through
// errors.Is whether err is the bare sentinel or a *issueops.ItemError
// wrapping it (ItemError.Unwrap returns the inner sentinel, so errors.Is
// reaches it either way; the batch door in UpdateIfMatch and
// CloseWithMetadataIfMatch both return it wrapped this way).
func (s *NativeDoltStore) conditionalWriteError(
	ctx context.Context,
	storage beadslib.Storage,
	id string,
	expectedRevision int64,
	err error,
) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, issueops.ErrNotFound) {
		return fmt.Errorf("bead %q: %w: %w", id, ErrNotFound, err)
	}
	// A refusal that wrote nothing because the backend does not serve this
	// fenced write -- one naming a capability token, such as the batch door or
	// the deleter not advertised -- is the capability veto, never a reason to
	// retry unfenced. The latches only record which operation is missing, for
	// the one-time warning. A refusal that names no token (a request field the
	// client cannot express) is not that veto (callers read
	// ErrConditionalWriteUnsupported as "this store has no compare-and-set")
	// and keeps its own error.
	if refusal, unsupported := nativeCapabilityRefusal(err); unsupported && conditionalWriteVeto(refusal) {
		s.noteCapabilityAbsent(nativeCapBatchApply, "conditional assignee/status writes refused (ErrConditionalWriteUnsupported)", err)
		s.noteCapabilityAbsent(nativeCapDeleteIssues, "deletes refused (ErrDeleteUnsupported)", err)
		return fmt.Errorf("bead %q: %w: %w", id, ErrConditionalWriteUnsupported, err)
	}
	if !errors.Is(err, issueops.ErrVersionMismatch) {
		return nativeStoreError(id, err)
	}
	current := int64(0)
	if reader, readerErr := storage.IssueReader(); readerErr == nil {
		if issue, readErr := reader.Get(ctx, issueops.GetRequest{ID: id}); readErr == nil && issue != nil {
			current = issue.RowVersion
		}
	}
	return &PreconditionFailedError{
		ID:       id,
		Expected: expectedRevision,
		Current:  current,
		Raw:      err.Error(),
	}
}

// CompareAndSetMetadataKey atomically sets metadata[key] = next when the key's
// current value equals expected.
//
// expected == "" matches a key that is ABSENT or present with the empty value:
// parsing an absent key out of the stored metadata map yields "", so the two
// states are indistinguishable here exactly as they are to callers (release
// paths write "" to clear). Returns (true, nil) on swap, (false, nil) on a
// genuine value mismatch — a lost race is NOT an error — and (false, err) for
// a missing bead, a malformed metadata blob, or a transport failure.
//
// ATOMICITY IS THE ROLE'S. issueops.MetadataCAS reads the key, compares it and
// re-serializes the whole metadata object inside ONE transaction the substrate
// opens, which is the property this method used to compose by hand out of
// RunInTransaction. Composing it by hand is no longer possible everywhere:
// RunInTransaction is off the v0 served surface, so the hand-built version was
// a hard failure on any store reached over the wire. The role is a required
// member of the Storage contract, so every backend answers it.
//
// THE STRING FRONT DOOR AND THE ROLE DISAGREE ABOUT THREE THINGS, and each
// disagreement is normalized here rather than pushed onto callers:
//
//   - ABSENT vs PRESENT-EMPTY. The role tells them apart (a nil Expected means
//     absent; an Expected of `""` means present holding the empty string); this
//     front door does not, and its conformance contract says an empty
//     expectation claims EITHER. So an empty expectation is TWO ARMS: absent
//     first, then present-empty, and the second is dialed only when the first
//     refusal reports Current as exactly the empty string. Any other Current is
//     a live value and a genuine lost race, which must not be retried against —
//     a single-arm request would claim only one of the two states, and which
//     one it missed would depend on whether the row predates the
//     clear-as-deletion below.
//   - CLEARING. A next of "" is spelled as the role's DELETION (a nil Value)
//     rather than as a stored empty string. The two are observationally
//     identical through this front door — TestMetadataEmptyStringClearContract
//     pins the observable clear semantics and explicitly does not assert
//     physical deletion — and deletion is the spelling that leaves the NEXT
//     acquire winning on its first arm instead of putting every workspace
//     permanently on the fallback.
//   - NON-STRING VALUES. The role compares JSON values; this front door names
//     a stored value by the text the read projection rendered for it, and a
//     stored null, number or object renders as its JSON re-encoding, which
//     the string encoding of expected never equals. So a refusal over such a
//     value is retried once with the stored bytes when, and only when, its
//     rendering equals expected.
//
// A SERVED BACKEND WITHOUT THE ROLE (issues.casMetadata not advertised) is
// refused by name: ErrConditionalWriteUnsupported, nothing written, latched
// after the first refusal. It is NOT emulated with a read plus a
// revision-fenced update, as BdStore does over bd: a backend that does not
// serve metadata compare-and-set may not honor revision fences either, and a
// front end may report its refusal of a fenced write as an unknown outcome,
// so an emulation could send a write that comes back "maybe committed" where
// the refusal here sends nothing.
func (s *NativeDoltStore) CompareAndSetMetadataKey(id, key, expected, next string) (bool, error) {
	noteSessionKeysByID(s.Get, id, map[string]string{key: next})
	if err := s.readOnlyGuard(); err != nil {
		return false, err
	}
	if err := s.refuseWithheldFence(id); err != nil {
		return false, err
	}
	if s.capabilityDegraded(nativeCapCASMetadata) {
		return false, fmt.Errorf("bead %q: %w: %w", id, ErrConditionalWriteUnsupported, s.latchedRefusal(nativeCapCASMetadata))
	}
	swapped, err := s.compareAndSetMetadataKeyViaRole(id, key, expected, next)
	if s.noteCapabilityAbsent(nativeCapCASMetadata, "metadata compare-and-set refused (ErrConditionalWriteUnsupported)", err) {
		return false, fmt.Errorf("bead %q: %w: %w", id, ErrConditionalWriteUnsupported, err)
	}
	return swapped, err
}

// compareAndSetMetadataKeyViaRole is CompareAndSetMetadataKey over the
// backend's issueops.MetadataCAS role.
func (s *NativeDoltStore) compareAndSetMetadataKeyViaRole(id, key, expected, next string) (bool, error) {
	storage, release, err := s.acquireStorage()
	if err != nil {
		return false, err
	}
	defer release()
	ctx, cancel := nativeDoltOperationContext(context.TODO())
	defer cancel()

	cas, err := storage.MetadataCAS()
	if err != nil {
		return false, nativeStoreError(id, err)
	}
	value, err := nativeMetadataCASValue(next)
	if err != nil {
		return false, fmt.Errorf("compare-and-set metadata on %q: %w", id, err)
	}
	request := issueops.CompareAndSetKeyRequest{
		Actor:   s.actor,
		IssueID: id,
		Key:     key,
		Value:   value,
	}

	if expected != "" {
		stringExpected, err := nativeMetadataCASValue(expected)
		if err != nil {
			return false, fmt.Errorf("compare-and-set metadata on %q: %w", id, err)
		}
		request.Expected = stringExpected
		result, err := cas.CompareAndSetKey(ctx, request)
		if err != nil {
			return false, nativeStoreError(id, err)
		}
		if result.Swapped {
			return true, nil
		}
		// Arm two, dialed only when the refusal's Current is a non-string JSON
		// value that the read projection renders as expected -- a stored value
		// this store's writers never produce (they only ever write strings) but
		// that a caller still names by the text metadataMapFromNative handed it
		// (a stored null reads as "null", a stored 1.50 as "1.5"). Retrying with
		// the stored bytes verbatim is the one extra call that lets the
		// comparison reach them. Anything else -- a live different value, or a
		// JSON string (which arm one already compared) -- is a genuine mismatch,
		// and retrying against it would turn a lost race into a steal.
		raw, ok, err := nativeMetadataCASNonStringTextMatch(result.Current, expected)
		if err != nil {
			return false, fmt.Errorf("compare-and-set metadata on %q: %w", id, err)
		}
		if !ok {
			return false, nil
		}
		request.Expected = raw
		result, err = cas.CompareAndSetKey(ctx, request)
		if err != nil {
			return false, nativeStoreError(id, err)
		}
		return result.Swapped, nil
	}

	// Arm one: the key is absent.
	request.Expected = nil
	result, err := cas.CompareAndSetKey(ctx, request)
	if err != nil {
		return false, nativeStoreError(id, err)
	}
	if result.Swapped {
		return true, nil
	}
	// Arm two, and ONLY when the refusal named the empty string. A refusal
	// carrying any other value is a live holder, and retrying against it would
	// turn a lost race into a steal.
	heldEmpty, err := nativeMetadataCASIsEmptyString(result.Current)
	if err != nil {
		return false, fmt.Errorf("compare-and-set metadata on %q: %w", id, err)
	}
	if !heldEmpty {
		return false, nil
	}
	empty := json.RawMessage(`""`)
	request.Expected = &empty
	result, err = cas.CompareAndSetKey(ctx, request)
	if err != nil {
		return false, nativeStoreError(id, err)
	}
	return result.Swapped, nil
}

// nativeMetadataCASValue encodes one string-shaped metadata value for the role.
// The empty string is the CLEAR, and the role spells a clear as a nil value.
func nativeMetadataCASValue(value string) (*json.RawMessage, error) {
	if value == "" {
		return nil, nil
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("encoding metadata value: %w", err)
	}
	raw := json.RawMessage(encoded)
	return &raw, nil
}

// nativeMetadataCASNonStringTextMatch reports whether current is a stored raw
// JSON value that is NOT itself a JSON string but that the read projection
// renders as expected, and if so returns the stored bytes to retry with --
// production carries beads with a non-string metadata value written by some
// other path (an integer gc.control_epoch, among others), and this is the one
// comparison that still reaches them without a pre-read: the role's own refusal
// already carries the stored value in Current, so there is nothing to fetch
// separately.
//
// The comparison is against metadataValueText's rendering, not Current's own
// text, because that rendering is what a read-then-CAS caller was handed: the
// role reports Current canonically (literal numbers, sorted keys), the read
// re-encodes a decoded value, and the two part on a stored 1.50 or a null. The
// base store compared the rendering too.
//
// A JSON string is excluded outright: arm one's plain string encoding already
// compared it, and matching it here would risk a false positive against a
// string that happens to equal its own quoted form.
func nativeMetadataCASNonStringTextMatch(current *json.RawMessage, expected string) (*json.RawMessage, bool, error) {
	if current == nil {
		return nil, false, nil
	}
	var decoded interface{}
	if err := json.Unmarshal(*current, &decoded); err != nil {
		return nil, false, fmt.Errorf("decoding the stored value the refusal reported: %w", err)
	}
	if _, isString := decoded.(string); isString {
		return nil, false, nil
	}
	text, err := metadataValueText(decoded)
	if err != nil {
		return nil, false, fmt.Errorf("rendering the stored value the refusal reported: %w", err)
	}
	if text != expected {
		return nil, false, nil
	}
	raw := append(json.RawMessage(nil), *current...)
	return &raw, true, nil
}

// nativeMetadataCASIsEmptyString reports the one Current value that makes the
// present-empty arm worth dialing. A nil Current is an absent key the first arm
// already lost to (a concurrent writer took it between the two), and anything
// else is a live value -- a stored null included, which reads as "null" and
// which a plain string decode would otherwise accept as "".
func nativeMetadataCASIsEmptyString(current *json.RawMessage) (bool, error) {
	if current == nil {
		return false, nil
	}
	var decoded interface{}
	if err := json.Unmarshal(*current, &decoded); err != nil {
		return false, fmt.Errorf("decoding the stored value the refusal reported: %w", err)
	}
	s, isString := decoded.(string)
	return isString && s == "", nil
}
