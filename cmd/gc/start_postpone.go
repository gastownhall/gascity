package main

import (
	"sync"
	"time"

	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// startPostponeMemo remembers, per session bead, when its own launch command
// last postponed its start (exit 81, runtime.ErrStartPostponed), so the wake
// gate can let the declared wait elapse instead of relaunching it every
// tick. The wait is the allocator's veto backoff (vetoBackoff): 10s doubling,
// capped at 5m. A start that commits clears the record, so a later
// postponement waits 10s again; consecutive postponements, each launched only
// after the previous wait elapsed, double. The memo is process-local and
// in-memory by design, like the start-deferral memo: it holds no bead state,
// and a restart forgets it, costing one relaunch.
//
// A nil memo notes and vetoes nothing.
type startPostponeMemo struct {
	mu      sync.Mutex
	records map[string]startPostponeRecord
}

// startPostponeRecord is one session's latest postponement.
type startPostponeRecord struct {
	// attempts counts this session's consecutive postponements; the wait
	// between them doubles from vetoBackoff's base.
	attempts int
	// until is when the session's next start may be offered.
	until time.Time
}

// newStartPostponeMemo returns an empty memo.
func newStartPostponeMemo() *startPostponeMemo {
	return &startPostponeMemo{records: make(map[string]startPostponeRecord)}
}

// note records that session id's launch command postponed its start at now
// and returns the wait it declared. A nil memo or empty id notes nothing and
// waits nothing.
func (m *startPostponeMemo) note(id string, now time.Time) time.Duration {
	if m == nil || id == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.records[id]
	r.attempts++
	r.until = now.Add(vetoBackoff(r.attempts))
	m.records[id] = r
	return r.until.Sub(now)
}

// clear ends session id's declared wait: a start of it committed (or ran
// without postponing), so its next postponement waits from the start again.
func (m *startPostponeMemo) clear(id string) {
	if m == nil || id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, id)
}

// until reports when session id's next start may be offered. ok is false
// when no live wait holds it at now; an expired record holds nothing.
func (m *startPostponeMemo) until(id string, now time.Time) (time.Time, bool) {
	if m == nil || id == "" {
		return time.Time{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.records[id]
	if r.until.After(now) {
		return r.until, true
	}
	return time.Time{}, false
}

// retain drops the records of sessions absent from infos: their rows are
// gone from this read, so their declared waits died with them. A partial
// read drops nothing — it is not the complete open-session snapshot, and a
// row absent there is a query boundary, not a closed session. A nil memo
// retains nothing.
func (m *startPostponeMemo) retain(partial bool, infos []sessionpkg.Info) {
	if m == nil || partial {
		return
	}
	open := make(map[string]struct{}, len(infos))
	for _, i := range infos {
		if i.ID != "" {
			open[i.ID] = struct{}{}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.records {
		if _, ok := open[id]; !ok {
			delete(m.records, id)
		}
	}
}

// withStartPostponeMemo installs the start-postponement memo for this run.
// Nil (or the option omitted) notes nothing.
func withStartPostponeMemo(m *startPostponeMemo) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.postponeMemo = m
	}
}
