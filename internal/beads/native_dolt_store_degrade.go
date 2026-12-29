package beads

import (
	"errors"
	"sync"
	"sync/atomic"

	beadslib "github.com/steveyegge/beads"
)

// Per-operation degradation for a served backend that does not implement every
// optional operation.
//
// A bead server reached over the v0 wire advertises the operations it serves
// in its handshake, and the beads client refuses an unadvertised one locally,
// before anything is dialed, with an error that unwraps to a typed
// *beadslib.ErrUnsupported whose Capability names the missing token
// (wire.CapabilityError). That refusal is a fact about the BACKEND, not about
// the request, and nothing was written.
//
// This store answers such a refusal per operation, not per store: the missing
// operation falls back to the narrowest sound composition of operations the
// server does serve, or fails by name when there is none, and every other
// operation keeps the in-process route. Refusing the native transport for the
// whole store because one optional operation is missing is what forces a city
// onto native_transport = "off", where every controller read is a bd
// subprocess.
//
//	capability          operation                          fallback
//	issues.batchApply   Update carrying assignee/status    plain update door, no force waivers
//	                    Store.Tx (no RunInTransaction)     the recorded writes, one at a time
//	                    CloseAll                           per-bead loop (pre-existing)
//	                    ApplyGraphPlan (at or under cap)   ErrGraphApplyUnsupported; molecule
//	                                                       instantiation creates bead by bead
//	                    ApplyGuarded                       none: ErrGuardedBatchUnsupported
//	                    conditional assignee/status edit   none: ErrConditionalWriteUnsupported
//	issues.casMetadata  CompareAndSetMetadataKey           none: ErrConditionalWriteUnsupported
//	                                                       (no revision-fenced emulation)
//	issues.delete       Delete, DeleteBatch                none: ErrDeleteUnsupported
//	                    DeleteIfMatch                      none: ErrConditionalWriteUnsupported
//
// Each fallback is what the bd CLI does against the same server: `bd update`
// sends no force waivers, BdStore.Tx applies its writes one at a time,
// `bd create --graph` needs the same batch route, and `bd delete` reaches the
// same refused route. Metadata compare-and-set is the one deliberate
// difference: BdStore emulates it with a revision-fenced update, but a backend
// without the role may not honor revision fences either, and a front end may
// report its refusal of a fenced write as an unknown outcome, so this store
// refuses it by name and sends nothing.
//
// Only a refusal naming the operation's own capability token counts. A
// refusal of one request FIELD (an encoder's inexpressible member, a behavior
// token such as issues.batchApplyLarge) is a fact about that request, not
// about the operation, and keeps its existing handling.
//
// The first such refusal of each capability latches it, and logs one warning;
// later calls go straight to the fallback without building the refused
// request. A reconnect, which installs a fresh client and handshake, clears
// every latch (resetCapabilityLatches).

const (
	nativeCapBatchApply   = "issues.batchApply"
	nativeCapCASMetadata  = "issues.casMetadata"
	nativeCapDeleteIssues = "issues.delete"
	// nativeCapBatchApplyLarge is the behavior token for a batch over the
	// server's small-batch cap. Its refusal is about one request's size and
	// never latches anything (runTxAsBatch).
	nativeCapBatchApplyLarge = "issues.batchApplyLarge"
)

// ErrDeleteUnsupported reports a store whose backend does not serve deletes
// (issues.delete not advertised). Nothing was deleted. There is no fallback:
// no composition of other operations removes a row, and the bd CLI reaches the
// same refused route, so a caller that must delete has to surface this.
var ErrDeleteUnsupported = errors.New("beads: the bead server does not serve deletes")

// nativeDegradations is the per-store latch set. Zero value: nothing degraded.
type nativeDegradations struct {
	batchApply  atomic.Bool
	casMetadata atomic.Bool
	deleteOp    atomic.Bool
	// refusals keeps, per capability token, the typed refusal that latched
	// it, so an error built for a later call of the latched operation still
	// classifies as that capability's refusal (latchedRefusal).
	refusals sync.Map // capability token -> *beadslib.ErrUnsupported
	// batchApplyServed records that a batch apply has succeeded on the
	// current storage handle. A store whose backend may not serve batch apply
	// (a library-extension store) reports AtomicTx false until it has: see
	// NativeDoltStore.AtomicTx.
	batchApplyServed atomic.Bool
}

// noteBatchApplyServed records a batch apply the backend accepted, which is
// what lets a library-extension store promise atomic transactions.
func (s *NativeDoltStore) noteBatchApplyServed() {
	s.degraded.batchApplyServed.Store(true)
}

// resetCapabilityLatches forgets every latch and recorded refusal, and that a
// batch apply was served. A reconnect installs a fresh storage handle, and
// with it a fresh client and handshake whose advertised operations may differ
// from the old one's, so what the old handle refused says nothing about it.
func (s *NativeDoltStore) resetCapabilityLatches() {
	s.degraded.batchApply.Store(false)
	s.degraded.casMetadata.Store(false)
	s.degraded.deleteOp.Store(false)
	s.degraded.batchApplyServed.Store(false)
	s.degraded.refusals.Range(func(key, _ any) bool {
		s.degraded.refusals.Delete(key)
		return true
	})
}

// nativeCapabilityRefusal reports err as any typed *beadslib.ErrUnsupported
// refusal, whatever capability (if any) it names.
func nativeCapabilityRefusal(err error) (*beadslib.ErrUnsupported, bool) {
	var unsupported *beadslib.ErrUnsupported
	if err == nil || !errors.As(err, &unsupported) {
		return nil, false
	}
	return unsupported, true
}

// nativeCapabilityAbsent reports err as the backend refusing the operation
// guarded by capability as not served: a typed *beadslib.ErrUnsupported
// anywhere in its chain naming exactly that capability token. It is exact on
// purpose, unlike beads.IsCapabilityRefusal's prefix match: a refusal of
// issues.batchApplyLarge on one large Store.Tx says nothing about the
// single-item batch an assignee edit sends, and must not latch it off.
func nativeCapabilityAbsent(capability string, err error) bool {
	if err == nil {
		return false
	}
	var unsupported *beadslib.ErrUnsupported
	return errors.As(err, &unsupported) && unsupported.Capability == capability
}

// noteCapabilityAbsent reports whether err is the backend refusing the whole
// operation guarded by capability, before anything was written, in which case
// the caller takes its fallback. The first such refusal latches the operation
// off for this store and logs one warning naming the fallback.
func (s *NativeDoltStore) noteCapabilityAbsent(capability, fallback string, err error) bool {
	if !nativeCapabilityAbsent(capability, err) {
		return false
	}
	flag := s.degradedFlag(capability)
	if flag == nil || !flag.CompareAndSwap(false, true) {
		return true
	}
	if refusal, ok := nativeCapabilityRefusal(err); ok {
		s.degraded.refusals.Store(capability, refusal)
	}
	s.listLogger().Warn("native bead store: the bead server does not serve an optional operation; degrading that operation only, the native transport stays on",
		"prefix", s.idPrefix, "capability", capability, "fallback", fallback, "err", err)
	return true
}

// latchedRefusal is the typed refusal an error for a latched operation wraps:
// the one that latched capability, or, before it is recorded, one naming the
// capability. A caller then classifies a latched call exactly as it does the
// first refusal: errors.As a *beadslib.ErrUnsupported, or
// beads.IsCapabilityRefusal(err, token), as molecule instantiation's rollback
// does for issues.delete.
func (s *NativeDoltStore) latchedRefusal(capability string) error {
	if v, ok := s.degraded.refusals.Load(capability); ok {
		if refusal, ok := v.(*beadslib.ErrUnsupported); ok && refusal != nil {
			return refusal
		}
	}
	return &beadslib.ErrUnsupported{Op: capability, Backend: "served", Capability: capability}
}

// capabilityDegraded reports a capability already latched off for this store.
func (s *NativeDoltStore) capabilityDegraded(capability string) bool {
	flag := s.degradedFlag(capability)
	return flag != nil && flag.Load()
}

func (s *NativeDoltStore) degradedFlag(capability string) *atomic.Bool {
	switch capability {
	case nativeCapBatchApply:
		return &s.degraded.batchApply
	case nativeCapCASMetadata:
		return &s.degraded.casMetadata
	case nativeCapDeleteIssues:
		return &s.degraded.deleteOp
	}
	return nil
}
