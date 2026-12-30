package readywork

import (
	"context"

	"github.com/gastownhall/gascity/internal/beads"
)

// A leg that refuses its metadata filter is read as empty.
//
// A Beads Cloud gateway in front of a cell that drops metadata filters answers
// a metadata-filtered ready read 501 unless the lane's matches fill the first
// page (beads.IsMetadataFilterRefusal, decided on the decoded problem
// document's own fields). Failing the whole read on it fails every claim tier
// of every agent whose lane in that store is sparse or empty, and hides the
// rows the city's other legs hold, a local graph binding's workflow steps
// among them. So on a read that pushed metadata
// predicates, THAT leg answers empty for the read and the other legs answer as
// usual (refusesMetadataFilter).
//
// Nothing else changes:
//
//   - The refused leg is not read again for this read: not retried, not read
//     without its filter (readNarrowed's plain fallback skips it), not listed
//     for stranded rows (addStranded). It is asked by id only whether it holds
//     a migration relic the read returns from a binding behind it, and such a
//     row is withheld (withholdRefusedCopies). A relic the binding strands,
//     which addStranded adds later, is not probed (gastownhall/gascity#10339).
//   - Only that refusal of a read with pushed metadata predicates is answered
//     empty. Every other failure (a 503, a 429, another 5xx, a cell's own 501
//     that names no metadata parameter, a transport error), and the same
//     refusal of any read that pushed none (a plain read, one narrowed by the
//     assignee alone, a --status list), fails the read as before. Claims and
//     writes are not read legs and are untouched: the gateway answers a
//     metadata-filtered claim with the same 501, and it still fails.
//   - The read reports the leg as a LegNotice to the observers its context
//     carries (WithLegNotices), so the answer is never silently short: `gc
//     ready` warns on stderr, the controller counts it and relays it to the CLI.
//
// The known cost: a SPARSE but non-empty lane in such a store reads as empty
// until the cell honors metadata filters, so its work is not picked up from
// that store meanwhile.

// NoticeMetadataFilterUnsupported is the LegNotice reason for a leg whose store
// refused a metadata-filtered read as unsupported.
const NoticeMetadataFilterUnsupported = "metadata_filter_unsupported"

// WarningPrefix starts every warning line `gc ready` writes to stderr for a
// LegNotice. gc hook forwards a successful work query's lines that carry it.
const WarningPrefix = "gc ready: warning:"

// LegNotice reports a leg a read answered as empty instead of failing on it.
// It names the leg and the reason, never a row.
type LegNotice struct {
	Leg    string `json:"leg" doc:"The store, by the label a failure of it is reported with: city, rig <name> or graph."`
	Reason string `json:"reason" enum:"metadata_filter_unsupported" doc:"Why the store's rows are absent: metadata_filter_unsupported is a store that refused a metadata-filtered read as unsupported, read as empty for this answer."`
}

// Warning is the one stderr line `gc ready` writes for n.
func (n LegNotice) Warning() string {
	return WarningPrefix + " " + n.Leg + " store refused a metadata-filtered read (unsupported); treating that routed lane as empty until the server supports it"
}

type legNoticeKey struct{}

// WithLegNotices returns a context whose reads report every LegNotice to fn,
// and to any observer ctx already carries. fn may be called from the read's
// goroutine, never concurrently for one read.
func WithLegNotices(ctx context.Context, fn func(LegNotice)) context.Context {
	parent, _ := ctx.Value(legNoticeKey{}).(func(LegNotice))
	return context.WithValue(ctx, legNoticeKey{}, func(n LegNotice) {
		fn(n)
		if parent != nil {
			parent(n)
		}
	})
}

// ReportLegNotice hands n to the observers ctx carries, if any. The reader
// calls it for its own legs; a client relaying a remote read's notices calls it
// for the notices that read returned.
func ReportLegNotice(ctx context.Context, n LegNotice) {
	if fn, ok := ctx.Value(legNoticeKey{}).(func(LegNotice)); ok {
		fn(n)
	}
}

// refusesMetadataFilter reports whether err is a store's refusal of q that
// the read answers as an empty leg: q pushed metadata predicates, and the
// store refused to serve its metadata filter.
func refusesMetadataFilter(q beads.ReadyQuery, err error) bool {
	return len(q.MetadataEquals) > 0 && beads.IsMetadataFilterRefusal(err)
}
