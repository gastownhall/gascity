package beads

import (
	"context"
	"errors"
	"fmt"
	"strings"

	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// The fallback Store.Tx route for a backing store that has no transaction.
//
// Store.Tx's contract is "every write in this callback lands together", and the
// native route delivers it with one Dolt transaction. A store reached over the
// v0 wire has none to open: RunInTransaction is off the served surface and
// refuses with a typed *beadslib.ErrUnsupported before the callback is ever
// invoked. Without a second route every reconciler close site — the
// metadata-then-close pair that stamps a session's terminal state and then
// retires it — would fail outright on a served city.
//
// This stays the FALLBACK, tried only after RunInTransaction refuses as
// unsupported, on purpose: issueops.UpdateItem validates every metadata key
// the role's way, where the native map-based tx.UpdateIssue does not
// (TestNativeDoltStoreMetadataKeyRuleSplitsByRoute pins this as a deliberate
// asymmetry). Trying this route first on a LOCAL backend that has a working
// transaction would silently tighten that contract for every Store.Tx caller,
// not just the served backend that actually needs it.
//
// The second route is issueops.BatchApplier: ONE request whose items are
// applied inside one transaction the SERVER opens, all or nothing. So the
// callback is not executed against a live transaction at all; it is RECORDED
// into items, and the recording is dialed once when the callback returns
// cleanly. That inversion is what buys three properties the native route does
// not have on this backend:
//
//   - atomic, because the server's transaction spans the whole item list;
//   - reason-preserving, because a close item CARRIES its reason, where the
//     native tx.CloseIssue had to read it back out of the row;
//   - nothing-on-failure, because a callback that errors has dialed no request.
//
// WHAT IT CANNOT RECORD, it refuses by name rather than approximating:
//
//   - CREATE. A create inside the callback must hand back a minted id
//     immediately — extmsg's bind reads it to key the transcript membership it
//     creates in the same callback — and an undialed batch has no id to give.
//     The id arrives in ApplyBatchResult.Keys, which is a caller-shaped answer,
//     so the sites that create inside a Tx are the ones that have to be
//     rewritten against BatchApplier directly. (ga-8tiw9)
//   - REPARENT. issueops.UpdateItem carries Patch.ParentID and the in-process
//     appliers honor it, but the http client's apply encoder refuses that
//     member (W-ApplyPatch.ParentID): apply publishes no parent_id even though
//     updateIssue does. Refusing here names the member; letting it through
//     would surface the encoder's refusal as an opaque transport error at the
//     one call site — an Update carrying ParentID — that can explain it.
//   - OVER CAP. A callback recording more than issueops.MaxApplyBatchItems
//     items cannot dial as one request either; refusing by name here is more
//     actionable than letting the server reject an oversized wire request.
//
// READS ARE NOT IN THE TRANSACTION, and that is the one property lost relative
// to the native route. The close reason and the already-closed check are read
// before the batch is dialed, so a row that changes in the gap is a row this
// route describes with a slightly stale reason. Every caller of this shape
// already re-reads and retries on the next reconciler tick, and the alternative
// — dialing a read per item inside a request that has not been built yet — is
// not available on a batch API.

// errBatchTxUnrecordable reports a Store.Tx callback that asked for something
// the batch route cannot express. It is its own sentinel so a caller can tell
// "this backend cannot do transactions at all" from "this backend cannot do
// THIS write in a transaction".
var errBatchTxUnrecordable = errors.New("beads tx: unrecordable in a batch-applied transaction")

// errBatchTxTooLarge reports a Store.Tx callback that recorded more items
// than one issueops.BatchApplier request can carry. This route is only
// reached at all when RunInTransaction has already refused as unsupported,
// so there is no further fallback below it — unlike ApplyGraphPlanWithStorage,
// which can still retry a local backend's RunInTransaction above the cap,
// a Tx callback this large on a served backend has nowhere else to go.
var errBatchTxTooLarge = fmt.Errorf("beads tx: more writes than one batch request can carry (max %d)", issueops.MaxApplyBatchItems)

// runTxAsBatch replays fn's writes as one issueops.BatchApplier request. It is
// called only after the native transaction refused as unsupported.
func (s *NativeDoltStore) runTxAsBatch(ctx context.Context, storage beadslib.Storage, commitMsg string, fn func(Tx) error) error {
	applier, err := storage.BatchApplier()
	if err != nil {
		return fmt.Errorf("beads tx %q: this store has neither transactions nor a batch applier: %w", commitMsg, err)
	}
	recorder := &nativeBatchTx{store: s, ctx: ctx, storage: storage}
	if err := fn(recorder); err != nil {
		return err
	}
	if recorder.err != nil {
		return recorder.err
	}
	if len(recorder.items) == 0 {
		return nil
	}
	// Whether this Tx was promised atomic is decided now, before any refusal
	// can latch: a caller that read AtomicTx() == true before calling Tx must
	// never have its writes replayed one at a time.
	promisedAtomic := s.AtomicTx()
	if s.capabilityDegraded(nativeCapBatchApply) {
		return s.applyTxItemsOneAtATime(ctx, storage, commitMsg, recorder.items)
	}
	if len(recorder.items) > issueops.MaxApplyBatchItems {
		return errBatchTxTooLarge
	}
	if _, err := applier.ApplyBatch(ctx, issueops.ApplyBatchRequest{
		Actor: s.actor,
		Items: recorder.items,
		// Provenance labels the history entry the way the native route's
		// commit message did. The batch opens its own transaction and takes no
		// commit message, so this is where a gc-authored label survives.
		Provenance: commitMsg,
	}); err != nil {
		latched := s.noteCapabilityAbsent(nativeCapBatchApply, "Store.Tx writes applied one at a time (not atomic)", err)
		// A batch of more than the server's small-batch cap is refused naming
		// issues.batchApplyLarge by a server that serves batch apply only up
		// to that cap. That refusal is about this request's size, so it latches
		// nothing; it is answered exactly like a batch-apply refusal.
		large := nativeCapabilityAbsent(nativeCapBatchApplyLarge, err)
		if latched || large {
			// Every such refusal comes from the client before it dials, so
			// nothing was written. A Tx promised atomic fails rather than
			// being replayed; one that was not is replayed one write at a
			// time, which is what its caller was told to expect.
			if promisedAtomic {
				return fmt.Errorf("beads tx %q: %w: %w", commitMsg, ErrTxNotAtomic, err)
			}
			return s.applyTxItemsOneAtATime(ctx, storage, commitMsg, recorder.items)
		}
		return fmt.Errorf("beads tx %q: %w", commitMsg, err)
	}
	s.noteBatchApplyServed()
	return nil
}

// ErrTxNotAtomic reports a Store.Tx that was promised atomic (AtomicTx was
// true when it was called) on a backend that turned out not to serve the
// batch apply it needs. Nothing was written: the refusal comes from the client
// before it dials. After a refusal of issues.batchApply itself, AtomicTx is
// false from then on, so the caller's retry takes its non-atomic route. A
// refusal of issues.batchApplyLarge (a Tx over the server's small-batch cap)
// latches nothing and AtomicTx stays true, so retrying the same Tx fails the
// same way: such a Tx must be split by its caller.
var ErrTxNotAtomic = errors.New("beads tx: the store cannot apply this transaction atomically")

// applyTxItemsOneAtATime is the Store.Tx route for a served backend that has
// neither a transaction nor the batch applier (issues.batchApply not
// advertised). It replays the recorded writes in order through the plain
// lifecycle doors, which is what BdStore.Tx does against the same server, so
// it is the route a native_transport = "off" store would have taken.
//
// It is NOT atomic, and says so: AtomicTx reports false once this route is
// latched, and a failure part-way returns how many writes landed. An update
// item's ForceAssigneeTransfer waiver cannot ride the plain door (the http
// client refuses it there), so the server's own assignee guard applies, as it
// does to `bd update --assignee`. A close keeps Force, which the close door
// does carry.
func (s *NativeDoltStore) applyTxItemsOneAtATime(ctx context.Context, storage beadslib.Storage, commitMsg string, items []issueops.ApplyItem) error {
	lifecycle, err := storage.IssueLifecycle()
	if err != nil {
		return fmt.Errorf("beads tx %q: %w", commitMsg, err)
	}
	for i, item := range items {
		var id string
		switch item.Kind {
		case issueops.ItemUpdate:
			id = item.Update.Target.ID
			_, err = lifecycle.Update(ctx, issueops.UpdateRequest{
				Actor:   s.actor,
				IssueID: id,
				Patch:   item.Update.Patch,
			})
		case issueops.ItemClose:
			id = item.Close.Target.ID
			_, err = lifecycle.Close(ctx, issueops.CloseRequest{
				Actor:   s.actor,
				IssueID: id,
				Reason:  item.Close.Reason,
				Force:   item.Close.Force,
			})
		default:
			// nativeBatchTx records only updates and closes; anything else is a
			// recorder change this replay has not been taught.
			err = fmt.Errorf("%w: item kind %q has no one-at-a-time replay", errBatchTxUnrecordable, item.Kind)
		}
		if err != nil {
			return fmt.Errorf("beads tx %q: applied %d of %d writes one at a time (the server does not serve %s): %w",
				commitMsg, i, len(items), nativeCapBatchApply, nativeStoreError(id, err))
		}
	}
	return nil
}

// nativeBatchTx records a Store.Tx callback's writes as issueops apply items.
type nativeBatchTx struct {
	store   *NativeDoltStore
	ctx     context.Context
	storage beadslib.Storage
	items   []issueops.ApplyItem
	// staged is the metadata this batch has already written per id. A close
	// item reads its reason from here first, because the update that stamped
	// it has not committed and cannot be read back.
	staged map[string]map[string]string
	err    error
}

var _ Tx = (*nativeBatchTx)(nil)

// Create refuses: see the file comment. The callback needs an id this route
// cannot mint.
func (t *nativeBatchTx) Create(Bead) (Bead, error) {
	t.err = fmt.Errorf("%w: create needs a minted id before the batch is dialed; rewrite this site against issueops.BatchApplier and read the id from ApplyBatchResult.Keys", errBatchTxUnrecordable)
	return Bead{}, t.err
}

// Update records one patch. A parent change is refused by name.
//
// The item waives exactly the guard the native route's tx.UpdateIssue never
// applied. That raw update has no anti-steal fence, so an assignee edit forces
// the transfer here too; the role refuses that force without an assignee edit,
// so it stays conditioned on one. The same raw update DOES enforce the close
// policy, so ForceClosePolicy stays unset and a done-crossing status write is
// refused on both routes alike (see the Update doc comment). This is not
// updateThroughBatch, which waives both guards because the storage-layer write
// the standalone Store.Update replaced applied neither.
func (t *nativeBatchTx) Update(id string, opts UpdateOpts) error {
	if len(opts.Metadata) > 0 && sessionHooked() {
		issue, _ := t.storage.GetIssue(t.ctx, id) // the batch holds the storage; read through it
		noteNativeSessionKeys(issue, opts.Metadata)
	}
	if opts.ParentID != nil {
		t.err = fmt.Errorf("%w: the apply patch publishes no parent_id (W-ApplyPatch.ParentID), so a reparent cannot ride a batch; reparent through Store.Update, which routes to updateIssue", errBatchTxUnrecordable)
		return t.err
	}
	patch, err := nativeIssuePatchFromUpdateOpts(opts)
	if err != nil {
		t.err = err
		return err
	}
	if nativeIssuePatchIsEmpty(patch) {
		return nil
	}
	t.stage(id, opts.Metadata)
	t.items = append(t.items, issueops.ApplyItem{
		Kind: issueops.ItemUpdate,
		Update: &issueops.UpdateItem{
			Target:                issueops.Ref{ID: id},
			Patch:                 patch,
			ForceAssigneeTransfer: opts.Assignee != nil,
		},
	})
	return nil
}

// SetMetadataBatch records a metadata merge. The role's metadata patch merges
// rather than replaces, so unlike the native route this needs no read-back.
func (t *nativeBatchTx) SetMetadataBatch(id string, kvs map[string]string) error {
	if len(kvs) == 0 {
		return nil
	}
	return t.Update(id, UpdateOpts{Metadata: kvs})
}

// Close records one close, carrying the reason this batch staged or the row
// already holds. An already-closed row records nothing, matching
// applyCloseInTx; a missing one is ErrNotFound, also matching it.
func (t *nativeBatchTx) Close(id string) error {
	// t.storage is a plain beadslib.Storage handle, not an open transaction --
	// this route records items for one ApplyBatch dialed after the whole
	// Store.Tx callback returns (see the file comment), so this pre-read runs
	// OUTSIDE any transaction and takes the Reader role door rather than the
	// raw GetIssue a tx-bound caller would be stuck with.
	reader, err := t.storage.IssueReader()
	if err != nil {
		t.err = nativeStoreError(id, err)
		return t.err
	}
	current, err := reader.Get(t.ctx, issueops.GetRequest{ID: id})
	if err != nil {
		t.err = nativeReadNotFound(id, err)
		return t.err
	}
	if current.Status == beadslib.StatusClosed {
		return nil
	}
	t.items = append(t.items, issueops.ApplyItem{
		Kind: issueops.ItemClose,
		Close: &issueops.CloseItem{
			Target: issueops.Ref{ID: id},
			Reason: t.closeReason(id, &current.Issue),
			// Force mirrors the native route: applyCloseInTx wrote through
			// tx.CloseIssue, which applies no close policy, and a molecule root
			// routinely closes over open children.
			Force: true,
		},
	})
	return nil
}

// closeReason answers with the reason the batch itself staged, falling back to
// the one the row already carries. The staged value wins because it is the one
// the committed row will hold.
func (t *nativeBatchTx) closeReason(id string, current *beadslib.Issue) string {
	if staged, ok := t.staged[id]; ok {
		if reason, ok := staged["close_reason"]; ok {
			return strings.TrimSpace(reason)
		}
	}
	return nativeCloseReasonFromIssue(current)
}

func (t *nativeBatchTx) stage(id string, metadata map[string]string) {
	if len(metadata) == 0 {
		return
	}
	if t.staged == nil {
		t.staged = make(map[string]map[string]string, 1)
	}
	if t.staged[id] == nil {
		t.staged[id] = make(map[string]string, len(metadata))
	}
	for key, value := range metadata {
		t.staged[id][key] = value
	}
}

// nativeIssuePatchIsEmpty reports a patch that asks for nothing. The served
// wire refuses an empty patch on both doors (beads internal/httpapi update.go
// and batch_apply.go), where the in-process role answers one with a row read
// and no write. Callers reach one legitimately: rollbackPendingCreateClears
// passes Store.Tx an empty post-close clear map when the session name was not
// explicit, and a pure foreign reparent leaves Update's facade patch empty.
func nativeIssuePatchIsEmpty(patch issueops.IssuePatch) bool {
	return !patch.Title.Set &&
		!patch.Status.Set &&
		!patch.IssueType.Set &&
		!patch.Priority.Set &&
		!patch.Description.Set &&
		!patch.Assignee.Set &&
		!patch.ParentID.Set &&
		len(patch.Labels.Add) == 0 &&
		len(patch.Labels.Remove) == 0 &&
		len(patch.Metadata.Set) == 0
}
