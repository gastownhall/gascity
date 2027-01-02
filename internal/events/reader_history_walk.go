package events

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"time"
)

// HistoryBatch is a newest-first part of a retained event log. Events contains
// only filter matches; Newest and Oldest are the timestamps at the batch's
// unfiltered edges. Empty or malformed edges have zero timestamps. These are
// progress markers, not time-order guarantees: sequence order is authoritative.
type HistoryBatch struct {
	Events []Event
	Newest time.Time
	Oldest time.Time
}

// WalkFilteredHistoryNewest visits the opened active log in backward 64 KiB
// batches, then in-flight rotation segments and archives newest-first. Returning
// false stops the walk before opening any older segment. Compressed segments
// must be read forward first, buffering only matches; cancellation is checked
// inside that read, including on long lines. Malformed lines are skipped.
//
// The active descriptor and size are captured once. Segments are listed after
// that open and restricted to older sequence windows, as in
// ReadFilteredHistoryTail; rotating/archive twins are visited once. Filter.Limit
// is not supported: the callback owns the stopping rule. A batch may have no
// matches and still report progress through unrelated events.
func WalkFilteredHistoryNewest(ctx context.Context, path string, filter Filter, visit func(HistoryBatch) bool) error {
	if filter.Limit != 0 {
		return fmt.Errorf("history walk: use callback to limit events")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	active, err := openActiveLog(path)
	if err != nil {
		return err
	}
	defer active.close()
	stopped, err := active.walkHistoryBackward(ctx, filter, visit)
	if err != nil || stopped {
		return err
	}
	sources, err := olderSegments(ctx, path, active, filter.AfterSeq)
	if err != nil {
		return err
	}
	read := make(map[eventSeqWindow]struct{}, len(sources))
	for i := len(sources) - 1; i >= 0; i-- {
		if err := ctx.Err(); err != nil {
			return err
		}
		src := sources[i]
		window := eventSeqWindow{first: src.firstSeq, last: src.lastSeq}
		if _, ok := read[window]; ok || !segmentOverlaps(src, filter) {
			continue
		}
		batch, present, err := readHistoryBatch(ctx, src, filter)
		if err != nil {
			return err
		}
		if !present {
			continue // retention reaped this source after the listing
		}
		read[window] = struct{}{}
		if !visit(batch) {
			return ctx.Err()
		}
	}
	return ctx.Err()
}

// historyBatchBuilder screens every line before decoding an Event and keeps
// raw edge lines separately, so time progress does not require decoding every
// unrelated payload. An archive uses one builder; a backward scan uses one per
// chunk, carrying incomplete lines across chunks.
type historyBatchBuilder struct {
	events []Event
	first  []byte
	last   []byte
}

func (b *historyBatchBuilder) add(line []byte, filter Filter) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return
	}
	if len(b.first) == 0 {
		b.first = append(b.first, line...)
	}
	b.last = append(b.last[:0], line...)
	if !lineMayMatchType(line, filter) {
		return
	}
	var e Event
	if json.Unmarshal(line, &e) == nil && matchesFilter(e, filter) {
		b.events = append(b.events, e)
	}
}

func historyLineTime(line []byte) time.Time {
	var head struct {
		Ts time.Time `json:"ts"`
	}
	if json.Unmarshal(line, &head) != nil {
		return time.Time{}
	}
	return head.Ts
}

func (b *historyBatchBuilder) batch(backward bool) HistoryBatch {
	first, last := historyLineTime(b.first), historyLineTime(b.last)
	if backward {
		return HistoryBatch{Events: b.events, Newest: first, Oldest: last}
	}
	return HistoryBatch{Events: reverseEvents(b.events), Newest: last, Oldest: first}
}

func readHistoryBatch(ctx context.Context, src backfillSource, filter Filter) (HistoryBatch, bool, error) {
	sr, err := openSegmentReader(src)
	if err != nil {
		return HistoryBatch{}, false, fmt.Errorf("reading event segment %q: %w", filepath.Base(src.path), err)
	}
	if sr == nil {
		return HistoryBatch{}, false, nil
	}
	defer sr.close()
	var batch historyBatchBuilder
	for lines := 0; ; lines++ {
		if lines%historyTailCtxCheckLines == 0 {
			if err := ctx.Err(); err != nil {
				return HistoryBatch{}, false, err
			}
		}
		line, err := readLineContext(ctx, sr.br)
		batch.add(line, filter)
		if errors.Is(err, io.EOF) {
			return batch.batch(false), true, ctx.Err()
		}
		if err != nil {
			return HistoryBatch{}, false, fmt.Errorf("reading event segment %q: %w", filepath.Base(src.path), err)
		}
	}
}

func (a activeLog) walkHistoryBackward(ctx context.Context, filter Filter, visit func(HistoryBatch) bool) (bool, error) {
	if a.f == nil {
		return false, nil
	}
	var parts [][]byte
	partsLen := 0
	joinLine := func(head []byte) []byte {
		if len(parts) == 0 {
			return head
		}
		line := make([]byte, 0, len(head)+partsLen)
		line = append(line, head...)
		for j := len(parts) - 1; j >= 0; j-- {
			line = append(line, parts[j]...)
		}
		return line
	}
	for end := a.size; end > 0; {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		n := min(int64(historyTailChunkBytes), end)
		start := end - n
		chunk := make([]byte, n)
		if _, err := a.f.ReadAt(chunk, start); err != nil && err != io.EOF {
			return false, fmt.Errorf("reading events tail: %w", err)
		}
		var batch historyBatchBuilder
		for {
			i := bytes.LastIndexByte(chunk, '\n')
			if i < 0 {
				if len(chunk) > 0 {
					parts = append(parts, chunk)
					partsLen += len(chunk)
				}
				break
			}
			batch.add(joinLine(chunk[i+1:]), filter)
			parts, partsLen = nil, 0
			chunk = chunk[:i]
		}
		end = start
		if end == 0 && partsLen > 0 {
			batch.add(joinLine(nil), filter)
		}
		if len(batch.first) > 0 && !visit(batch.batch(true)) {
			return true, ctx.Err()
		}
	}
	return false, ctx.Err()
}
