package beads

import (
	"context"
	"fmt"

	beadslib "github.com/steveyegge/beads"
	"github.com/steveyegge/beads/issueops"
)

// FullScanHeadroom is how near a hosted (library-extension) store's whole
// ledger is to the most rows one full-scan request reads
// (native_list_remote_one_read.go). Up to the bound, the storage containment
// census reads the ledger in one request; past it, in 200-row pages, and a
// hosted server reads the whole ledger for every page. The bead cache reads
// the ledger's active rows alone, against a bound of its own
// (native_list_remote_active_scan.go), on a server that serves exclude_status,
// and the whole ledger, as the census does, on one that does not.
type FullScanHeadroom struct {
	// Rows is how many rows a full scan of the store reads: every status,
	// every type, both planes.
	Rows int
	// Bound is the most rows one full-scan request answers.
	Bound int
	// NearRows is where the ledger is said to near the bound: 80% of it.
	NearRows int
}

// Near reports whether the ledger has reached NearRows.
func (h FullScanHeadroom) Near() bool { return h.Rows >= h.NearRows }

// Past reports whether the ledger is past Bound, so its full scans are read in
// pages.
func (h FullScanHeadroom) Past() bool { return h.Rows > h.Bound }

// fullScanHeadroomReader is a store that can count its whole ledger for
// FullScanHeadroomOf: NativeDoltStore.
type fullScanHeadroomReader interface {
	fullScanHeadroom(ctx context.Context) (FullScanHeadroom, bool, error)
}

var _ fullScanHeadroomReader = (*NativeDoltStore)(nil)

// FullScanHeadroomOf counts store's whole ledger with one count request and
// reports it against the one-request full-scan bound. ok is false, and no
// request is sent, when store is not a library-extension store: its full
// scans are not bounded. The count is the served count role's (GET
// /v0/beads/issues:count with include_ephemeral): every durable row, closed,
// pinned, template, gate and infrastructure rows included, and the wisps
// table, which is the set a full scan reads. It reads nothing else and writes
// nothing. A server that does not serve counts answers with its refusal, as
// the error.
func FullScanHeadroomOf(ctx context.Context, store Store) (h FullScanHeadroom, ok bool, err error) {
	reader, ok := As[fullScanHeadroomReader](store)
	if !ok {
		return FullScanHeadroom{}, false, nil
	}
	return reader.fullScanHeadroom(ctx)
}

// fullScanHeadroom is FullScanHeadroomOf for a native store: one count of
// every row, under the read budget, canceled by ctx.
func (s *NativeDoltStore) fullScanHeadroom(ctx context.Context) (FullScanHeadroom, bool, error) {
	if !s.libraryExtension {
		return FullScanHeadroom{}, false, nil
	}
	bound := s.fullScanOneRead().limit - 1
	h := FullScanHeadroom{Bound: bound, NearRows: bound * 4 / 5}
	err := s.withReadRetry(func(readCtx context.Context, storage beadslib.Storage) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		countCtx, cancel := context.WithCancel(readCtx)
		defer cancel()
		stop := context.AfterFunc(ctx, cancel)
		defer stop()
		counter, err := storage.Counter()
		if err != nil {
			return err
		}
		result, err := counter.Count(countCtx, issueops.CountRequest{IncludeEphemeral: true})
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			return err
		}
		h.Rows = int(result.Total)
		return nil
	})
	if err != nil {
		return FullScanHeadroom{}, true, fmt.Errorf("counting the work store's ledger: %w", err)
	}
	return h, true, nil
}
