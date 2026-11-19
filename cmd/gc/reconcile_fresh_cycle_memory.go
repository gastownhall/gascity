package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"
)

// freshCycleMemory is the planner's memory of held fresh cycles (ga-3795tj):
// for each row whose cycle is due, the new bead it waits to run onto, the
// pass its hold began and its last hold. A hold is a pass on which the
// lane read the row's pane busy (the arm proposes nothing) or a refusal on
// the cycle's boundary read (causeFreshCycleBusy). The arm forces a cycle
// held longer than its bound (freshCycleBound). It is lost on restart, which
// can lengthen a hold but never force one sooner.
type freshCycleMemory struct {
	held    map[rowKey]freshCycleDeferral
	refused map[rowKey]freshCycleRefusal
	// forced is the new bead each row's forced cycle was reported onto,
	// so a forced stop proposed again is reported once.
	forced map[rowKey]string
}

// freshCycleRefusal is a fresh cycle's refusal on its boundary read: the
// hold, and when it settled.
type freshCycleRefusal struct {
	hold string
	at   time.Time
}

// settled notes s when it refuses a fresh cycle on its boundary read, for
// the next pass's update.
func (m *freshCycleMemory) settled(s settlement) {
	var held *freshCycleHeldError
	if s.Kind != intentStop || s.Reason != decideFreshCycle || s.Cause != causeFreshCycleBusy || !errors.As(s.Err, &held) {
		return
	}
	if m.refused == nil {
		m.refused = make(map[rowKey]freshCycleRefusal)
	}
	m.refused[s.Key] = freshCycleRefusal{hold: held.Hold, at: s.At}
}

// update advances the memory on the pass's World and allocation, sets the
// pass's view on w (World.FreshCycle), and adds to want the session name of
// each row whose cycle is due, so the lane reads its pane each pass and the
// arm sees a running turn without proposing the cycle. A row whose cycle is
// no longer due, or is due onto another bead, starts over.
func (m *freshCycleMemory) update(w *World, a *allocDecision, want map[string]bool) {
	if m.held == nil {
		m.held, m.forced = make(map[rowKey]freshCycleDeferral), make(map[rowKey]string)
	}
	due := make(map[rowKey]bool)
	for _, row := range w.Census.Canonical() {
		r := &rowFacts{w: w, k: row.Key, entry: a.Snapshot.Entries[row.Key], row: row}
		if !r.freshCycleDue() {
			continue
		}
		due[row.Key] = true
		if name := strings.TrimSpace(row.Info.SessionName); name != "" {
			want[name] = true
		}
		anchor := strings.TrimSpace(r.entry.AssignedWork.BeadID)
		if refusal, ok := m.refused[row.Key]; ok {
			m.note(row.Key, anchor, refusal.hold, refusal.at)
		}
		if obs, _ := r.observation(); obs.Content == contentBusy {
			m.note(row.Key, anchor, freshHoldTurnRunning, w.Now)
		}
	}
	clear(m.refused)
	for k, d := range m.held {
		if !due[k] {
			delete(m.held, k)
		}
		if anchor, ok := m.forced[k]; ok && (!due[k] || anchor != d.anchor) {
			delete(m.forced, k)
		}
	}
	w.FreshCycle = maps.Clone(m.held)
}

// note records a hold of row k's cycle onto anchor at at: a new episode
// when the row had none, or one onto another bead.
func (m *freshCycleMemory) note(k rowKey, anchor, hold string, at time.Time) {
	d, ok := m.held[k]
	if !ok || d.anchor != anchor {
		d = freshCycleDeferral{anchor: anchor, since: at}
	}
	d.lastHold = hold
	m.held[k] = d
}

// forcedTraces logs to log and returns the fresh_cycle_forced record of
// each forced cycle among intents, once for each row and new bead, with the
// time held and the last hold.
func (m *freshCycleMemory) forcedTraces(w *World, intents []intent, log io.Writer) []rowTrace {
	var out []rowTrace
	for _, it := range intents {
		d, ok := m.held[it.Key]
		row, found := w.Census.Rows[it.Key]
		if !it.ForcedCycle || !ok || !found || m.forced[it.Key] == d.anchor {
			continue
		}
		m.forced[it.Key] = d.anchor
		info := row.Info
		note, detail := freshCycleForced(w.Now.Sub(d.since), freshCycleBound(w.Env.Cfg, info), d.lastHold)
		name := strings.TrimSpace(info.SessionName)
		prev := strings.TrimSpace(info.CurrentlyProcessingBeadID)
		fmt.Fprintf(log, "Forcing fresh-mode cycle for '%s' (%s → %s)%s\n", name, prev, d.anchor, note) //nolint:errcheck // best-effort log
		detail["previous_bead_id"], detail["new_bead_id"] = prev, d.anchor
		out = append(out, rowTrace{
			Key: it.Key, Site: TraceSiteReconcilerBeadReassignCycle, Template: info.Template, SessionName: name,
			Reason: string(TraceReasonFreshCycleForced), Outcome: string(TraceOutcomeRestart), Detail: detail,
		})
	}
	return out
}

// freshCycleForcedDue reports whether row r's fresh cycle has been held on
// its new bead longer than its bound, and otherwise asks for a pass when the
// bound runs out.
func (r *rowFacts) freshCycleForcedDue() bool {
	d, ok := r.w.FreshCycle[r.k]
	if !ok || d.anchor != strings.TrimSpace(r.entry.AssignedWork.BeadID) {
		return false
	}
	left := freshCycleBound(r.w.Env.Cfg, r.row.Info) - r.w.Now.Sub(d.since)
	if left >= 0 {
		r.after(left + time.Nanosecond)
		return false
	}
	return true
}
