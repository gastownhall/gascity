package events

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/gastownhall/gascity/internal/platform/livefile"
)

// ReadFilteredEach calls fn, in order, for each event ReadFiltered's full read
// would return (the sibling archives oldest-first, then the active log),
// without collecting them, so memory does not grow with the number of matches.
// It always runs that forward read, even for a Since filter that ReadFiltered
// answers from its backward walk, so on a log that breaks the invariant
// sinceScanSkew describes it can return events ReadFiltered omits, until
// ga-npyxc0 routes it through the walk. It stops at fn's first error and
// returns it. It returns ctx's error when ctx is done, checked before each
// archive and every historyTailCtxCheckLines events or lines. A positive
// Filter.Limit stops it after that many events, as in ReadFiltered.
func ReadFilteredEach(ctx context.Context, path string, filter Filter, fn func(Event) error) error {
	dir := filepath.Dir(path)
	archives, err := archiveFilesIn(dir)
	if err != nil {
		archives = nil // as in ReadFiltered: fall through to the active log
	}
	matched := 0
	var fnErr error
	visit := func(e Event) bool {
		if !matchesFilter(e, filter) {
			return true
		}
		if fnErr = fn(e); fnErr != nil {
			return false
		}
		matched++
		return !limitReached(matched, filter)
	}

	for _, info := range archives {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !archiveOverlapsFilter(info, filter) {
			continue
		}
		var ctxErr error
		calls := 0
		err := streamArchive(filepath.Join(dir, info.Basename), filter, func(e Event) bool {
			if calls++; calls%historyTailCtxCheckLines == 0 {
				if ctxErr = ctx.Err(); ctxErr != nil {
					return false
				}
			}
			return visit(e)
		})
		switch {
		case err != nil:
			return fmt.Errorf("reading archive %q: %w", info.Basename, err)
		case ctxErr != nil:
			return ctxErr
		case fnErr != nil:
			return fnErr
		case limitReached(matched, filter):
			return nil
		}
	}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("reading events: %w", err)
	}
	defer f.Close() //nolint:errcheck // read-only file
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // as ReadFiltered
	for lines := 1; scanner.Scan(); lines++ {
		if lines%historyTailCtxCheckLines == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		var e Event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			continue // skip malformed lines
		}
		if !visit(e) {
			return fnErr
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scanning events: %w", err)
	}
	return nil
}

// ReadEachWithInFlight calls fn for each event an unfiltered
// ReadFilteredWithInFlight returns, in the same order and with the same
// duplicates dropped, without collecting them, so memory does not grow with the
// length of the log. It calls begin before the first event, and again whenever
// it has to start over; the caller must then discard what fn has built so far.
// The events are complete only if the returned error is nil.
//
// It opens the active log before it lists the segments in flight, and keeps it
// open. A rotation before that listing leaves a segment to merge in, and one
// after it leaves the open handle on the renamed file, so neither hides events.
func ReadEachWithInFlight(path string, begin func(), fn func(Event)) error {
	archives, err := archiveFilesIn(filepath.Dir(path))
	if err != nil {
		archives = nil // as in ReadFiltered: fall through to the active log
	}
	for {
		begin()
		late, err := readEachInFlightOnce(path, archives, fn)
		if !late || err != nil {
			return err
		}
	}
}

// readEachInFlightOnce is one attempt of ReadEachWithInFlight. It reads the
// listed archives and the active log as ReadFiltered does, and merges in every
// other segment as ReadFilteredWithInFlight does. It reports late=true when a
// segment appeared too late to be merged: one older than the active log (the
// startup sweep renaming a file that had no seq window in its name), or any
// segment once repeats were handed out, unless the active log is out of order.
func readEachInFlightOnce(path string, archives []archiveInfo, fn func(Event)) (late bool, err error) {
	dir := filepath.Dir(path)
	active, activeErr := livefile.Open(path)
	archived := make(map[eventSeqWindow]struct{}, len(archives))
	for _, info := range archives {
		archived[eventSeqWindow{first: info.FirstSeq, last: info.LastSeq}] = struct{}{}
	}
	seen := make(map[string]struct{})
	inFlight := &segmentStream{}
	inFlight.sources, inFlight.err = newSources(dir, archived, seen)
	defer func() {
		inFlight.close()
		if active != nil {
			_ = active.Close()
		}
	}()

	// As in mergeEventsBySeq, repeats are dropped only if there is something to
	// merge: two archives of one seq window are otherwise both handed out.
	merging := inFlight.peek() != nil
	var prev, maxSeq uint64
	handedOut, repeated := false, false
	emit := func(e Event) {
		if handedOut && e.Seq == prev {
			if merging {
				return
			}
			repeated = true
		}
		prev, maxSeq, handedOut = e.Seq, max(maxSeq, e.Seq), true
		fn(e)
	}
	// flush hands out the events in flight that come before e, or all for nil.
	flush := func(e *Event) {
		for next := inFlight.peek(); next != nil && (e == nil || next.Seq < e.Seq); next = inFlight.peek() {
			emit(*next)
			inFlight.pop()
		}
	}
	visit := func(e Event) bool {
		flush(&e)
		emit(e)
		return true
	}

	for _, info := range archives {
		if err := streamArchive(filepath.Join(dir, info.Basename), Filter{}, visit); err != nil {
			return false, fmt.Errorf("reading archive %q: %w", info.Basename, err)
		}
	}
	if os.IsNotExist(activeErr) { // perhaps between a rename and the new file
		active, activeErr = livefile.Open(path)
	}
	if activeErr != nil && !os.IsNotExist(activeErr) {
		return false, fmt.Errorf("reading events: %w", activeErr)
	}
	var activeFirst, activeLast uint64
	ordered := true
	if active != nil {
		err := scanActiveLog(active, func(e Event) bool {
			if activeFirst == 0 {
				activeFirst = e.Seq
			}
			ordered, activeLast = ordered && e.Seq >= activeLast, e.Seq
			return visit(e)
		})
		if err != nil {
			return false, err
		}
	}
	flush(nil)
	if inFlight.err != nil {
		return false, inFlight.err
	}

	// The active log may have been appended to and rotated since its end was read.
	appeared, err := newSources(dir, archived, seen)
	if err != nil || len(appeared) == 0 {
		return false, err
	}
	if activeFirst == 0 {
		activeFirst = maxSeq + 1
	}
	// With a segment to merge, the repeats handed out would have been dropped. But
	// a segment yields only rising seqs, so once the active log is one, starting
	// over would lose the events in it that are out of order: keep the repeats.
	if repeated && ordered || appeared[0].firstSeq < activeFirst {
		return true, nil
	}
	inFlight.sources, inFlight.maxSeq = appeared, maxSeq
	flush(nil)
	return false, inFlight.err
}

// newSources lists the rotated segments in dir that are not in seen and whose
// seq window is not in archived, and adds them to seen. seen holds the path of a
// segment's archive, which stays the same when a rotating file is promoted.
func newSources(dir string, archived map[eventSeqWindow]struct{}, seen map[string]struct{}) ([]backfillSource, error) {
	sources, err := listBackfillSources(dir, 0)
	if err != nil {
		return nil, err
	}
	archivePath := func(src backfillSource) string {
		if src.kind == sourceRotating {
			return src.fallbackPath
		}
		return src.path
	}
	sources = slices.DeleteFunc(sources, func(src backfillSource) bool {
		_, listed := archived[eventSeqWindow{first: src.firstSeq, last: src.lastSeq}]
		_, old := seen[archivePath(src)]
		return listed || old
	})
	for _, src := range sources {
		seen[archivePath(src)] = struct{}{}
	}
	return sources, nil
}

// segmentStream hands out the events readRotationSources would collect from
// sources, a batch in memory at a time: those with a seq above maxSeq and above
// every one before. The first error ends it and stays in err.
type segmentStream struct {
	sources []backfillSource
	maxSeq  uint64
	err     error
	reader  *segmentReader // open on sources[0], or nil
	batch   []Event
	next    int // index in batch of the event peek returns
}

// peek returns the next event, or nil at the end or after an error.
func (s *segmentStream) peek() *Event {
	for s.next == len(s.batch) {
		if s.err != nil || len(s.sources) == 0 {
			return nil
		}
		s.batch, s.next = s.batch[:0], 0
		done, err := true, error(nil)
		if s.reader == nil {
			s.reader, err = openSegmentReader(s.sources[0])
		}
		if s.reader != nil {
			done, err = s.reader.readInto(Filter{}, &s.maxSeq, &s.batch, backfillBatch)
		}
		if err != nil {
			s.err = fmt.Errorf("reading rotation source %q: %w", filepath.Base(s.sources[0].path), err)
		}
		if done || err != nil {
			s.close()
			s.sources = s.sources[1:]
		}
	}
	return &s.batch[s.next]
}

// pop moves past the event peek returned.
func (s *segmentStream) pop() { s.next++ }

func (s *segmentStream) close() {
	s.reader.close()
	s.reader = nil
}

// scanActiveLog hands visit the events of the active log until it returns false.
func scanActiveLog(f *os.File, visit func(Event) bool) error {
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024) // as ReadFiltered
	for scanner.Scan() {
		var e Event
		if json.Unmarshal(scanner.Bytes(), &e) != nil {
			continue // skip malformed lines
		}
		if !visit(e) {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scanning events: %w", err)
	}
	return nil
}
