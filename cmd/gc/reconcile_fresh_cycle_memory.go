package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
	"time"
)

// freshCycleMemory is the planner's memory of held fresh cycles (ga-3795tj).
// A row's cycle is held from the effect's first refusal of it on its
// boundary read (causeFreshCycleBusy): the bead guards let the cycle run,
// and the session was not at a turn boundary. The episode keeps the new
// bead the cycle waits to run onto, when the hold began, the last hold and
// when the effect last refused it; while it lasts, a lane read of the
// session's turn running notes that hold, and the arm leaves the cycle to
// the lane's reads. A bead guard's refusal (causeFreshCycleDefer) ends it,
// as does the cycle no longer being due or coming due onto another bead, so
// the bound the arm forces it at (freshCycleBound) counts only time the
// boundary held it. The memory is lost on restart, which can lengthen a hold
// but never force one sooner.
type freshCycleMemory struct {
	held    map[rowKey]freshCycleEpisode
	refused map[rowKey]freshCycleRefusal
	// reports are the traces of the episodes opened and the forced cycles
	// performed since the last pass took them (passTraces).
	reports []rowTrace
}

// freshCycleEpisode is a row's held fresh cycle: the deferral, and when the
// effect last refused it on its boundary read.
type freshCycleEpisode struct {
	freshCycleDeferral
	refusedAt time.Time
}

// freshCycleRefusal is a fresh cycle's refusal on its boundary read: the
// hold, and when it settled.
type freshCycleRefusal struct {
	hold string
	at   time.Time
}

// settled notes s, a fresh cycle's settlement: a refusal on its boundary
// read for the next pass's update, and a bead guard's refusal, which ends
// the row's episode.
func (m *freshCycleMemory) settled(s settlement) {
	if s.Kind != intentStop || s.Reason != decideFreshCycle || s.Outcome != settledRefused {
		return
	}
	var held *freshCycleHeldError
	switch {
	case s.Cause == causeFreshCycleDefer:
		delete(m.held, s.Key)
	case s.Cause == causeFreshCycleBusy && errors.As(s.Err, &held):
		if m.refused == nil {
			m.refused = make(map[rowKey]freshCycleRefusal)
		}
		m.refused[s.Key] = freshCycleRefusal{hold: held.Hold, at: s.At}
	}
}

// update advances the memory on the pass's World and allocation and sets
// the pass's view on w (World.FreshCycle). It adds the session name of each
// row whose cycle is due to want, so the lane reads its pane each pass, and
// returns those names for the lane to read the turn of on a leaf with no
// pane (WantTurns). A refusal on the boundary read opens the row's episode,
// logged to log and reported once, or notes its hold on the episode already
// open; a lane read of the session's turn running notes that hold. A row
// whose cycle is no longer due, or is due onto another bead, starts over.
func (m *freshCycleMemory) update(w *World, a *allocDecision, want map[string]bool, log io.Writer) map[string]bool {
	if m.held == nil {
		m.held = make(map[rowKey]freshCycleEpisode)
	}
	turns := make(map[string]bool)
	anchors := make(map[rowKey]string)
	for _, row := range w.Census.Canonical() {
		r := &rowFacts{w: w, k: row.Key, entry: a.Snapshot.Entries[row.Key], row: row}
		if !r.freshCycleDue() {
			continue
		}
		anchor := strings.TrimSpace(r.entry.AssignedWork.BeadID)
		anchors[row.Key] = anchor
		if name := strings.TrimSpace(row.Info.SessionName); name != "" {
			want[name], turns[name] = true, true
		}
		d, open := m.held[row.Key]
		open = open && d.anchor == anchor
		if refusal, ok := m.refused[row.Key]; ok {
			if !open {
				d, open = freshCycleEpisode{freshCycleDeferral: freshCycleDeferral{anchor: anchor, since: refusal.at}}, true
				m.reports = append(m.reports, freshCycleDeferredTrace(w, row, anchor, refusal.hold, log))
			}
			d.lastHold, d.refusedAt = refusal.hold, refusal.at
		}
		if obs, _ := r.observation(); open && obs.Content == contentBusy {
			d.lastHold = freshHoldTurnRunning
		}
		if open {
			m.held[row.Key] = d
		}
	}
	clear(m.refused)
	for k, d := range m.held {
		if anchor, due := anchors[k]; !due || d.anchor != anchor {
			delete(m.held, k)
		}
	}
	w.FreshCycle = maps.Clone(m.held)
	return turns
}

// freshCycleDeferredTrace logs to log the episode row's cycle onto anchor
// opens on hold, as legacy logs a deferral, and returns its trace: legacy's
// fresh_cycle decision with deferred_pending for a pending interaction and
// deferred_active for any other hold.
func freshCycleDeferredTrace(w *World, row censusRow, anchor, hold string, log io.Writer) rowTrace {
	info := row.Info
	name, prev := strings.TrimSpace(info.SessionName), strings.TrimSpace(info.CurrentlyProcessingBeadID)
	fmt.Fprintf(log, "Deferred fresh-mode cycle for '%s' (%s → %s): %s; forcing after %s\n", name, prev, anchor, hold, freshCycleBound(w.Env.Cfg, info)) //nolint:errcheck // best-effort log
	outcome := TraceOutcomeDeferredActive
	if hold == freshHoldPendingInteraction {
		outcome = TraceOutcomeDeferredPending
	}
	return rowTrace{
		Key: row.Key, Site: TraceSiteReconcilerBeadReassignCycle, Template: info.Template, SessionName: name,
		Reason: string(TraceReasonFreshCycle), Outcome: string(outcome),
		Detail: traceRecordPayload{"previous_bead_id": prev, "new_bead_id": anchor, "hold": hold},
	}
}

// forcedStop logs to log a forced cycle the stop verb performed and keeps
// its fresh_cycle_forced trace for the next pass, with the time held and the
// last hold.
func (m *freshCycleMemory) forcedStop(f freshCycleForcedStop, log io.Writer) {
	note, detail := freshCycleForced(f.Held, f.Bound, f.LastHold)
	fmt.Fprintf(log, "Forced fresh-mode cycle for '%s' (%s → %s)%s\n", f.Name, f.Prev, f.New, note) //nolint:errcheck // best-effort log
	detail["previous_bead_id"], detail["new_bead_id"] = f.Prev, f.New
	m.reports = append(m.reports, rowTrace{
		Key: f.Key, Site: TraceSiteReconcilerBeadReassignCycle, Template: f.Template, SessionName: f.Name,
		Reason: string(TraceReasonFreshCycleForced), Outcome: string(TraceOutcomeRestart), Detail: detail,
	})
}

// passTraces hands the pass the reports kept since the last pass's.
func (m *freshCycleMemory) passTraces() []rowTrace {
	out := m.reports
	m.reports = nil
	return out
}

// freshCycleForcedStop is a forced fresh cycle (intent.ForcedCycle) the
// stop verb performed, for the planner to log and trace: the row, its
// session, the bead it left and the one it cycled onto, how long its cycle
// was held and its bound, and the last hold.
type freshCycleForcedStop struct {
	Key                 rowKey
	Template, Name      string
	Prev, New, LastHold string
	Held, Bound         time.Duration
}

// freshCycleForcedStopOf is v's forced cycle, performed at v.Now, as the
// pass that proposed it held it; nil when that pass held none.
func freshCycleForcedStopOf(v txView) *freshCycleForcedStop {
	d, ok := v.World.FreshCycle[v.It.Key]
	if !ok {
		return nil
	}
	return &freshCycleForcedStop{
		Key: v.It.Key, Template: v.Row.Template, Name: strings.TrimSpace(v.Row.SessionName),
		Prev: strings.TrimSpace(v.Row.CurrentlyProcessingBeadID), New: d.anchor, LastHold: d.lastHold,
		Held: v.Now.Sub(d.since), Bound: freshCycleBound(v.World.Env.Cfg, v.Row),
	}
}

// freshCycleHeld is the row's held fresh cycle, when one is open onto the
// bead its cycle is due onto.
func (r *rowFacts) freshCycleHeld() (freshCycleEpisode, bool) {
	d, ok := r.w.FreshCycle[r.k]
	return d, ok && d.anchor == strings.TrimSpace(r.entry.AssignedWork.BeadID)
}

// freshCycleForcedDue reports whether held cycle d has outlasted the row's
// bound, and otherwise asks for a pass when the bound runs out.
func (r *rowFacts) freshCycleForcedDue(d freshCycleEpisode) bool {
	left := freshCycleBound(r.w.Env.Cfg, r.row.Info) - r.w.Now.Sub(d.since)
	if left >= 0 {
		r.after(left + time.Nanosecond)
		return false
	}
	return true
}

// freshCycleTurnEnded reports whether the lane's read of the row since the
// effect last refused held cycle d on a running turn shows that turn over:
// the pane at a prompt or showing neither, or a protocol leaf with no turn
// in progress. A read from before that refusal, a busy one, and one the lane
// could not take say nothing.
func freshCycleTurnEnded(d freshCycleEpisode, obs RuntimeObservation) bool {
	return d.lastHold == freshHoldTurnRunning && obs.EnrichedAt.After(d.refusedAt) &&
		(obs.Content == contentIdle || obs.Content == contentIndeterminate)
}
