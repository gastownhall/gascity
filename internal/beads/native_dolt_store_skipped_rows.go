package beads

import (
	"context"
	"fmt"

	beadslib "github.com/steveyegge/beads"
)

var _ SkippedRowReporter = (*NativeDoltStore)(nil)

// nativeRowSkipToken is the one decision of which row-read errors List drops
// a row for: the row's metadata is not a JSON object, so the row is unreadable
// and is left out rather than failing the listing. List, the exact batch read
// and SkippedRows all ask it, so the report names exactly the rows they skip.
// The token is a closed reason, never the error's text.
func nativeRowSkipToken(err error) (string, bool) {
	if isNativeIssueMetadataParseError(err) {
		return SkippedRowMetadataNotObject, true
	}
	return "", false
}

// SkippedRows reports the non-closed rows List leaves out because their
// metadata is not a JSON object (SkippedRowReporter). It reads the backing
// storage through the reader role in one unbounded request, so the answer is
// the whole set, and writes nothing. The request is not counted in the list
// request statistics: it is a diagnostic read, not a List.
func (s *NativeDoltStore) SkippedRows(ctx context.Context) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("reporting skipped native rows: %w", err)
	}
	skipped := map[string]string{}
	err := s.withReadRetryContext(ctx, func(ctx context.Context, storage beadslib.Storage) error {
		clear(skipped)
		reader, err := storage.IssueReader()
		if err != nil {
			return err
		}
		req := nativeListRequestFromListQuery(ListQuery{AllowScan: true, IncludeClosed: true, TierMode: TierBoth}, nil)
		// Only the metadata decides the skip; the counts and labels List hydrates
		// would be read and thrown away.
		req.SkipLabels, req.SkipCounts = true, true
		page, err := reader.List(ctx, req)
		if err != nil {
			return err
		}
		for _, row := range page.Items {
			if row == nil || row.Issue == nil || row.Status == beadslib.StatusClosed {
				continue
			}
			if _, err := beadFromNativeIssueRow(row); err != nil {
				token, skip := nativeRowSkipToken(err)
				if !skip {
					return err
				}
				skipped[row.ID] = token
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("reporting skipped native rows: %w", err)
	}
	return skipped, nil
}
