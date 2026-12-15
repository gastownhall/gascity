package main

import (
	"sync"
	"time"

	sessionpkg "github.com/gastownhall/gascity/internal/session"
)

// startPostponeMemo paces the starts of legacy sessions whose own launch
// command postponed them (runtime.ErrStartPostponed, exit 81). A postponement
// is no failure and no evidence about the endpoint, so nothing durable records
// it; the memo holds each session's run of consecutive postponements, keyed
// by session bead ID, and the wake gate skips the session until vetoBackoff
// of that run has elapsed since its last postponement: the schedule v2's
// planner applies to the same refusal. The session's next committed start
// that is not postponed clears its record.
//
// The memo is process-local and in-memory, like the endpoint capacity guard:
// a restart forgets it, and the first start after one is offered at once.
// Records are per session and never replaced wholesale, so the main and
// control-dispatcher ticks share one memo; only a complete read of the
// city's open sessions drops records (retain). A nil memo records nothing
// and holds nothing.
type startPostponeMemo struct {
	mu      sync.Mutex
	records map[string]startPostponeRecord
}

// startPostponeRecord is one session's run of consecutive postponements.
type startPostponeRecord struct {
	count int
	at    time.Time
}

// newStartPostponeMemo returns an empty memo.
func newStartPostponeMemo() *startPostponeMemo {
	return &startPostponeMemo{records: make(map[string]startPostponeRecord)}
}

// note records a postponement of session id at now and returns the delay
// before the session is offered another start.
func (m *startPostponeMemo) note(id string, now time.Time) time.Duration {
	if m == nil || id == "" {
		return 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.records[id]
	r.count++
	r.at = now
	m.records[id] = r
	return vetoBackoff(r.count)
}

// clear forgets session id's postponements.
func (m *startPostponeMemo) clear(id string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.records, id)
}

// until returns when session id may next be offered a start, the zero time
// when it has no postponement on record.
func (m *startPostponeMemo) until(id string) time.Time {
	if m == nil {
		return time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[id]
	if !ok {
		return time.Time{}
	}
	return r.at.Add(vetoBackoff(r.count))
}

// retain drops the records of sessions not in open, the city's open sessions.
// A partial read did not see every open session, so it drops nothing.
func (m *startPostponeMemo) retain(partial bool, open []sessionpkg.Info) {
	if m == nil || partial {
		return
	}
	keep := make(map[string]struct{}, len(open))
	for _, info := range open {
		keep[info.ID] = struct{}{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.records {
		if _, ok := keep[id]; !ok {
			delete(m.records, id)
		}
	}
}

// withStartPostponeMemo installs the start-postponement memo for this run.
// Nil (or the option omitted) paces nothing.
func withStartPostponeMemo(m *startPostponeMemo) startExecutionOption {
	return func(opts *startExecutionOptions) {
		opts.postponeMemo = m
	}
}
