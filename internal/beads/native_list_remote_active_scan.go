package beads

import (
	"errors"

	beadslib "github.com/steveyegge/beads"
)

// THE CACHE'S SCAN OF A REMOTE STORE ASKS FOR ACTIVE ROWS ONLY (#10321).
//
// The cache's prime and reconcile (cacheFullScanQuery) want every row that is
// not closed, and gc applies that exclusion in Go (ApplyListQuery): the
// request itself carried no status predicate (all=true), so a remote server
// read, and sent, the whole ledger, closed history included, for the cache to
// drop most of it. On a library-extension store the full scan of a query that
// leaves closed rows out (nativeListRemoteActiveScanShape) now carries
// exclude_status=closed beside all=true, so the server answers the active set
// itself.
//
// SAME ROWS. The exclusion is exact: a row is closed to gc exactly when its
// stored status is closed (mapBdStatus folds every other status into open or
// in_progress), and the server's exclude_status drops exactly the rows whose
// stored status it names, on top of all=true's lifted defaults
// (workapi.BuildListFilter appends a caller's exclusions to every arm). The
// Go-side filter still runs over the answer, so a server that ignored the
// parameter would cost the rows it sent and nothing else. The census, which
// must see closed rows, keeps the whole-ledger request (IncludeClosed).
//
// ITS OWN BOUND AND COOL-DOWN. The active set is a subset of the ledger, so
// the one request that answers it is bounded at
// nativeListRemoteActiveScanOneReadLimit under the ledger's own byte math,
// and keeps a cool-down of its own beside the census's, per remote ledger in
// the process: an active set that overflows says the ledger does too, but a
// ledger that overflows says nothing about its active set.
//
// A SERVER WITHOUT THE PARAMETER. exclude_status rides behind the
// issues.list.filters behavior token, and the beads client refuses a request
// carrying it, before anything is sent, against a server that does not
// advertise the token. That refusal sends the scan again at once without the
// exclusion, the request as it was before this change, and latches the
// exclusion off for the store (closedExclusionOff), with one warning; a
// reconnect does not clear it, since the server's vocabulary is not expected
// to change under an open store. GC_REMOTE_LIST_ONE_READ=off sends the scan as
// it was before both changes: no bound and no exclusion.

// nativeListRemoteActiveScanOneReadLimit is the row limit the cache's full
// scan carries on a library-extension store. It is the whole-ledger bound
// (nativeListRemoteFullScanOneReadLimit) under the ledger's own byte math: at
// 3.17 KB a row, the ledger's average across all statuses, 7,501 rows are
// about 23.8 MB, 1.41x under the 32 MiB cap. The active set it answers is a
// part of the ledger. Measured on an otherwise idle hosted cell, the 4,867-row
// ledger's 2,111 active rows answered 5.16 MB (decimal) in one request, about
// 2.44 KB a row, against 15.44 MB for the whole ledger: about a third of the
// bytes, and 6x under the cap.
const nativeListRemoteActiveScanOneReadLimit = nativeListRemoteFullScanOneReadLimit

// nativeListActiveScanExcludedStatus is the one stored status the cache's
// scan leaves to the server to drop.
const nativeListActiveScanExcludedStatus = "closed"

// nativeListFiltersToken is the behavior token exclude_status rides behind.
const nativeListFiltersToken = "issues.list.filters"

// nativeListRemoteActiveScanShape reports whether query is a full scan of the
// rows that are not closed: nativeListRemoteFullScanShape without
// IncludeClosed. A full scan names no status, so IncludeClosed alone says
// whether closed rows are in it.
func nativeListRemoteActiveScanShape(query ListQuery) bool {
	return nativeListRemoteFullScanShape(query) && !query.IncludesClosed()
}

// activeScanOneRead is the cache's full scan's one-request read, on the
// process's active-set cool-down for the store's remote ledger, or the store's
// own when it was opened without a key.
func (s *NativeDoltStore) activeScanOneRead() nativeListOneRead {
	limit := nativeListRemoteActiveScanOneReadLimit
	if s.fullScanOneReadLimitOverride > 0 {
		limit = s.fullScanOneReadLimitOverride
	}
	state := &s.remoteActiveScanOneRead
	if s.remoteLedgerKey != "" {
		state = nativeListRemoteFullScanStateFor(s.remoteLedgerKey + "#active")
	}
	return nativeListOneRead{
		limit:      limit,
		state:      state,
		failed:     "native bead store: the one-request scan of the active rows failed; they are walked for the cool-down",
		overflowed: "native bead store: the active rows fill the one-request scan; walking them instead, and for the cool-down",
		headroom:   true,
		nearMsg:    "native bead store: the active rows near the one-request scan bound; past it, the cache's scans read them in 200-row pages",
		pastMsg:    "native bead store: the active rows are past the one-request scan bound; the cache's scans read them in 200-row pages",
	}
}

// nativeListFiltersRefused reports whether err is the beads client refusing a
// request that carries one of bd list's filters (exclude_status among them)
// because the server does not advertise issues.list.filters. Nothing was
// sent.
func nativeListFiltersRefused(err error) bool {
	var unsupported *beadslib.ErrUnsupported
	return errors.As(err, &unsupported) && unsupported.Capability == nativeListFiltersToken
}

// disableClosedExclusion latches the cache scan's exclusion off for this
// store after the backend refused it, and warns once: the answers stay exact,
// but every cache scan now reads closed history too.
func (s *NativeDoltStore) disableClosedExclusion(err error) {
	if !s.closedExclusionOff.CompareAndSwap(false, true) {
		return
	}
	s.listLogger().Warn("native bead store: the server does not serve exclude_status; the cache's scans read the whole ledger for this store",
		"prefix", s.idPrefix, "capability", nativeListFiltersToken, "err", err)
}
