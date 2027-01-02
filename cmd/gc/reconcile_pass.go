package main

import (
	"cmp"
	"fmt"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/session"
)

// The planner's pass (architecture §1.3; CONTRACT v5 P1-P5): gather the
// World, allocate, decide each row, add the allocation's creates, admit, and
// publish. In this slice it is trace-only: it records what admission let
// through and submits nothing. Unwired: C2c2 runs it behind
// session_reconciler=v2, and C9 adds the submit.

// passOutputs are the values a pass publishes for other goroutines. Each is
// replaced after every pass and never mutated once published.
type passOutputs struct {
	record   atomic.Pointer[passTrace]
	relevant atomic.Pointer[relevantSet] // beadEventRelevant's recent set
	summary  atomic.Pointer[allocSummary]
}

// passTrace is one pass's record (R6): admission's intents, the deferred with
// their causes, the rows whose (reason, outcome) changed, and the allocation's
// operator alerts. Err ended the pass early.
type passTrace struct {
	At                 time.Time
	Err                string
	Admitted, Deferred []intent
	Rows               []rowTrace
	IdleTraces         []rowTrace // A15's ladder deferrals and decided stops, legacy's idle-timeout trace
	Alerts             []string
}

// rowTrace is one row's decision when it changed: decideRow's reason and
// admission's outcome for its intent, with the row's template and session
// name, which the trace sink files it under.
type rowTrace struct {
	Key                   rowKey
	Site                  TraceSiteCode // the trace site; zero is the v2 session decision
	Template, SessionName string
	Reason, Outcome       string
}

// Row trace outcomes; a deferred intent's outcome is its cause after
// outcomeDeferred.
const (
	outcomeNone     = "none" // a hold, None or no action
	outcomeAdmitted = "admitted"
	outcomeDeferred = "deferred/"
	decidePanic     = "panic"
)

// allocSummary is what C8's lane steps read of the last allocation (S-14):
// the assigned work with its stores, refs and readiness (the continuation
// candidates' inputs), the ready routed work, and the census's open rows. It
// shares the pass's demand rows, which each pass gathers afresh and no one
// edits. Partial is legacy's snapshotQueryPartial: the assigned-work read or
// a census leg failed. PartialReadyProbeOnly narrows it for orphan release
// alone: Partial is set only because the assigned-work collection's Ready
// handoff probes failed, over a complete census whose every leg read its
// release inputs cleanly (newAllocSummary).
type allocSummary struct {
	At                    time.Time
	Partial               bool
	PartialReadyProbeOnly bool
	OpenSessions          []session.Info
	AssignedWork          []beads.Bead
	AssignedStores        []beads.Store
	AssignedStoreRefs     []string
	ReadyAssigned         map[storeScopedBeadKey]bool
	ReadyRouted           []beads.Bead
	ReadyRoutedRefs       []string
}

// tracePass runs one trace-only pass over e at now. C2c2 hands the planner
// func(now time.Time) passResult { return p.tracePass(e, now) }.
func (p *planner) tracePass(e gatherEnv, now time.Time) passResult {
	rec := &passTrace{At: now}
	defer p.out.record.Store(rec)
	w, err := gather(e, p, now)
	if err != nil {
		rec.Err = err.Error()
		return passResult{}
	}
	p.clearAmbiguous(&w, now)
	cfg := w.Env.Cfg
	a, err := decideAllocation(allocInputs{
		Now: now, Cfg: cfg, ConfigRev: w.Env.ConfigRev, EnvGen: w.Env.Gen, CityPath: e.CityPath, CityName: e.CityName,
		CitySuspended: w.CitySuspended, SuspendedRigPaths: w.SuspendedRigPaths, Census: w.Census, Demand: w.Demand,
		ScaleCheck: w.ScaleCheck, ScaleCheckStartedAt: w.ScaleCheckStartedAt, ClaimsSeen: w.ClaimsSeen, Obs: w.Obs, ObsMaxAge: w.ObsMaxAge, Endpoints: w.Gates, ProviderHealth: w.ProviderHealth,
		Episodes: w.Episodes, SleepPolicies: w.SleepPolicies, TransportRefused: w.TransportRefused, ReadyWaits: w.ReadyWaits,
		InFlight: w.InFlight, Backoff: w.Backoff,
	})
	if err != nil {
		rec.Err = err.Error()
		return passResult{}
	}
	if e.ReportUnresolved != nil {
		e.ReportUnresolved(v2UnresolvedProviders(e, w, a.TransportRefused))
	}
	rec.Alerts = a.Alerts
	rec.IdleTraces = p.idleWants(&w, &a)

	running := make(map[rowKey]bool)
	for _, f := range w.InFlight.Entries {
		if f.Kind != inflightCreate {
			running[f.Key] = true
		}
	}
	var intents []intent
	var next time.Time
	reasons := make(map[rowKey]string)
	for _, row := range w.Census.Canonical() {
		if running[row.Key] {
			continue // the only enforcement of one intent per row (R5)
		}
		it, due := p.decideRowSafe(&w, &a, row.Key)
		next = earliest(next, due)
		reasons[row.Key] = it.Reason
		if it.Kind != "" {
			intents = append(intents, it)
		}
	}
	rec.IdleTraces = append(rec.IdleTraces, p.idle.stopTraces(&w, &a, intents, p.patrol())...)
	for _, ap := range a.Plans {
		intents = append(intents, createIntent(cfg, w.Env.ConfigRev, ap))
	}
	closeSoftReload(&w, &a)
	var unregistered []intent
	if p.effects != nil {
		intents, unregistered = splitRegistered(&w, intents, p.creates != nil)
	}
	intents, paced := p.paceIdleProbes(&w, intents, now)
	unregistered = append(unregistered, paced...)
	res := admit(admitInput{
		Now: now, Cfg: cfg, Bucket: p.bucket, FairSeed: p.fairSeed, InFlight: w.InFlight, BringUp: w.Census.BringUp(cfg),
		Endpoints: w.Gates, Backoff: w.Backoff, Paused: w.Paused,
		BootOpen: w.Boot.open(), // P2
	}, intents)
	res.Deferred = append(res.Deferred, unregistered...)
	next = earliest(next, res.NextBackoff) // a row backoff's expiry is a row deadline (v5.10d (b))
	// The planner state admission leaves is stored before any submit. A
	// trace-only pass submits nothing, so it keeps no token debit, and no
	// refill is a reason for a pass.
	p.fairSeed = res.FairSeed
	if p.effects != nil {
		p.bucket, next = res.Bucket, earliest(next, res.NextToken)
		p.submit(&w, &a, res.Admitted)
	}
	rec.Admitted, rec.Deferred = res.Admitted, res.Deferred
	rec.Rows = p.traceRows(w.Census, reasons, res)

	p.out.relevant.Store(newRelevantSet(w.Demand))
	p.observeClaimedDemand(w.Demand)
	p.out.summary.Store(newAllocSummary(now, &w, &a))
	counts := passCountsOf(res, w.InFlight)
	p.observeWorld(&w, a.Alerts, &counts)
	p.observeWorktreeRefusals(a.Trace)
	p.observeIdentityHolds(&w, reasons)
	return passResult{Next: next, Counts: counts}
}

// newAllocSummary is the summary a pass at now publishes for C8's steps. A
// census that is not complete (a leg error, a hard one on a rig leg
// included; Census.Partial counts only partial reads) makes it partial, so
// the release fails closed.
func newAllocSummary(now time.Time, w *World, a *allocDecision) *allocSummary {
	v := w.Demand
	s := &allocSummary{
		At: now, Partial: v.StorePartial,
		AssignedWork: v.AssignedWork, AssignedStores: v.AssignedStores, AssignedStoreRefs: v.AssignedStoreRefs,
		ReadyAssigned: v.ReadyAssigned, ReadyRouted: a.ReadyRouted, ReadyRoutedRefs: a.ReadyRoutedRefs,
	}
	_, censusComplete := w.Census.complete()
	if !censusComplete {
		s.Partial = true
	}
	// The Ready probes return work rows, never holders, and the rows orphan
	// release can act on (open or in_progress, routed) all come from the
	// three reads ReleaseInputsPartial covers: a Ready-only failure can only
	// leave out rows, never a holder, so what the release frees is a subset
	// of what a whole read frees. The census must still be complete: a holder
	// it misses is one the release's live checks cannot see.
	s.PartialReadyProbeOnly = v.StorePartial && !v.ReleaseInputsPartial && censusComplete
	for _, row := range w.Census.Canonical() {
		s.OpenSessions = append(s.OpenSessions, row.Info)
	}
	return s
}

// Rests causes, a deferral before admission like causeNoEffect.
const (
	causeRestsUnread  = "rests-unread"  // rests on a fresh fact its kind does not read
	causeRestsMissing = "rests-missing" // a fresh kind's intent that records no rest
)

// splitRegistered splits off the intents whose kind has no registered
// effect yet, and the creates when no create runner is wired, deferred with
// cause no-effect before admission, so they take no cap, no token and no
// backoff: the row is traced and the arm stays visible until its effect
// lands. So, with cause rests-unread or rests-missing, are the intents whose
// rests do not match what their kind reads fresh on w (ruling (c)): an arm
// that rests on a fresh fact proposes a fresh kind, and a fresh kind's arm
// records the facts it rests on.
func splitRegistered(w *World, intents []intent, creates bool) (registered, unregistered []intent) {
	for _, it := range intents {
		spec := effectSpecs[it.Kind]
		switch reads := spec.reads(w, it); {
		case !spec.runs() || (it.Kind == intentCreate && !creates):
			it.Cause = causeNoEffect
		case it.Rests&^reads != 0:
			it.Cause = causeRestsUnread
		case reads != 0 && it.Rests == 0:
			it.Cause = causeRestsMissing
		}
		if it.Cause != "" {
			unregistered = append(unregistered, it)
			continue
		}
		registered = append(registered, it)
	}
	return registered, unregistered
}

// submit hands each admitted intent's effect to the executor under a new
// in-flight entry, recorded first so the next pass counts it; the creates'
// inputs are built on the first admitted create. A create gets
// its instance token minted here, into its plan and its entry, which is
// keyed by it (S-8, P5). A submit the executor refuses (busy, or stopped)
// runs and posts nothing, so its entry is settled here at once.
func (p *planner) submit(w *World, a *allocDecision, admitted []intent) {
	if len(admitted) == 0 {
		return
	}
	pass := newEffectPass(w, a)
	pass.Clock, pass.held.creates, pass.seam = p.clock, p.creates, p.seam
	pass.held.start = startCaps{rec: p.rec, stderr: p.stderr}
	if p.capacity != nil {
		pass.held.start.capacity = p.capacity()
	}
	for _, it := range admitted {
		e := inflightEntry{Kind: it.Kind, Key: it.Key, Endpoint: it.Endpoint}
		if (it.Kind == intentClose || it.Kind == intentStop && stopReason(it) == executionStalledDrainReason) && pass.held.release == nil {
			pass.held.release = newCloseReleases(w, p.stranded, p.stderr)
		}
		if it.Kind == intentCreate {
			if pass.held.create == nil {
				pass.held.create = newCreatePass(w)
			}
			it.CreatePlan.Token = session.NewInstanceToken()
			e = createInflightEntry(it, w.Census.sessionsLeg())
		}
		seq := p.inflight.add(e)
		if seq == 0 {
			continue
		}
		it.CreatePlan.Seq = seq
		if err := p.effects.submitIntent(pass, it, seq); err != nil {
			p.inflight.settle(settlement{Key: it.Key, Kind: it.Kind, Seq: seq, Token: e.Token})
			continue
		}
		if it.Kind == intentDrainBeginFresh && drainBeginNeeds(w, it).Idle {
			if p.idleProbes == nil {
				p.idleProbes = make(map[rowKey]idleProbe)
			}
			p.idleProbes[it.Key] = idleProbe{Basis: it.Basis, At: w.Now}
		}
	}
}

// causeIdlePaced defers, before admission like causeNoEffect, an idle begin
// whose agent was probed for the same incarnation within the last patrol.
const causeIdlePaced = "idle-paced"

// idleProbe is a submitted idle begin's probe: the incarnation it probed,
// and the pass that submitted it.
type idleProbe struct {
	Basis rowBasis
	At    time.Time
}

// paceIdleProbes splits off the idle begins that would probe a row's agent
// (SESS-621) again within a patrol of the last probe of the same
// incarnation. A busy agent's probe is a no-op, never a backoff, so without
// the pace every settlement's pass would probe it again, 4x the pass
// duration apart, and the probes would take the probe cap from other rows'
// heals and stops (C6a2 review 1a). Legacy probes once a tick. The pace
// sets no deadline: the probe after it waits for the next pass. Probes a
// patrol old are forgotten.
func (p *planner) paceIdleProbes(w *World, intents []intent, now time.Time) (kept, paced []intent) {
	patrol := p.patrol()
	for k, probe := range p.idleProbes {
		if now.Sub(probe.At) >= patrol {
			delete(p.idleProbes, k)
		}
	}
	for _, it := range intents {
		probe, ok := p.idleProbes[it.Key]
		if ok && it.Kind == intentDrainBeginFresh && probe.Basis == it.Basis && drainBeginNeeds(w, it).Idle {
			it.Cause = causeIdlePaced
			paced = append(paced, it)
			continue
		}
		kept = append(kept, it)
	}
	return kept, paced
}

// idleWants advances A15's memory on the pass (setting its view on w),
// asks the lane for the content clock's panes, and returns the ladder's
// deferral traces.
func (p *planner) idleWants(w *World, a *allocDecision) []rowTrace {
	want, traces := p.idle.update(w, a, p.patrol(), p.stderr)
	if p.observations != nil {
		p.observations().WantContent(want)
	}
	return traces
}

// createInflightEntry is an admitted create's in-flight entry: its token, identity
// and endpoint, and the planning stand-in it reserves until the census shows
// its row (inFlightCreates).
func createInflightEntry(it intent, leg string) inflightEntry {
	c := it.CreatePlan
	e := inflightEntry{
		Kind: it.Kind, Endpoint: it.Endpoint, Token: c.Token, Identity: c.identity().key(), Leg: leg,
		Template: c.Template, QualifiedInstance: c.QualifiedInstance, Slot: c.Slot, WorkBeadID: c.WorkBeadID,
	}
	if c.Named != nil {
		e.Template, e.SessionName = c.Named.Template, c.Named.SessionName
	}
	return e
}

// clearAmbiguous clears the ambiguous creates w's census shows, by token or,
// for a named create, by an open canonical row of its identity, or whose
// hard bound passed, alerting on each hard-bound clear (P5), and refreshes
// w's in-flight view.
func (p *planner) clearAmbiguous(w *World, now time.Time) {
	p.alertCleared(p.inflight.clearVisible(inflightCensusOf(w.Census), now))
	w.InFlight = p.inflight.view()
}

// inflightCensusOf is what census c shows of the creates in flight: every
// row's token, and every named identity with an open canonical row (a
// named identity has one open row, so its row stands for the create
// whatever token it carries).
func inflightCensusOf(c *sessionCensus) inflightCensus {
	out := inflightCensus{Tokens: make(map[string]bool), Named: make(map[string]bool)}
	for _, row := range c.Rows {
		if row.InstanceToken != "" {
			out.Tokens[row.InstanceToken] = true
		}
	}
	for _, row := range c.Canonical() {
		if id := strings.TrimSpace(row.Info.ConfiguredNamedIdentity); id != "" && !row.Info.Closed {
			out.Named[createIdentity{QualifiedInstance: id, Named: true}.key()] = true
		}
	}
	return out
}

// decideRowSafe is decideRow with P6's panic isolation: a row that panics
// holds, and is traced with reason panic.
func (p *planner) decideRowSafe(w *World, a *allocDecision, k rowKey) (it intent, next time.Time) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(p.stderr, "v2 planner: row %s/%s panicked: %v\n%s\n", k.Leg, k.ID, r, debug.Stack()) //nolint:errcheck // best-effort stderr
			it, next = intent{Key: k, Reason: decidePanic}, time.Time{}
		}
	}()
	return decideRow(w, a, k)
}

// createIntent is the create intent for one of the allocation's plans, as
// allocPlan documents it, on its row-to-be's endpoint.
func createIntent(cfg *config.City, rev string, ap allocPlan) intent {
	plan := createPlan{ID: ap.identity(), Named: ap.Named}
	if ap.Named == nil {
		plan = createPlanOf(ap.identity(), ap.Template, ap.Plan)
		plan.WorkBeadID = ap.Request.WorkBeadID
	}
	plan.ConfigRev = rev
	return intent{
		Kind: intentCreate, Reason: "create-" + ap.Kind.String(), CreatePlan: plan, Floor: ap.Request.FloorGuarantee,
		Endpoint: rowEndpoint(cfg, session.Info{Template: ap.Template}),
	}
}

// traceRows returns the decided rows whose (reason, outcome) changed since
// they were last traced, in census order (R6), and forgets rows the census
// no longer holds. A row skipped for its effect in flight keeps its last.
func (p *planner) traceRows(c *sessionCensus, reasons map[rowKey]string, res admitResult) []rowTrace {
	outcomes := make(map[rowKey]string)
	for _, it := range res.Admitted {
		outcomes[it.Key] = outcomeAdmitted
	}
	for _, it := range res.Deferred {
		outcomes[it.Key] = outcomeDeferred + it.Cause
	}
	var out []rowTrace
	for _, row := range c.Canonical() {
		reason, decided := reasons[row.Key]
		t := rowTrace{Key: row.Key, Template: row.Info.Template, SessionName: row.Info.SessionNameMetadata, Reason: reason, Outcome: cmp.Or(outcomes[row.Key], outcomeNone)}
		if line := t.Reason + "/" + t.Outcome; decided && p.rowTrace[row.Key] != line {
			p.rowTrace[row.Key] = line
			out = append(out, t)
		}
	}
	for k := range p.rowTrace {
		if _, ok := c.Rows[k]; !ok {
			delete(p.rowTrace, k)
		}
	}
	return out
}

// passCountsOf is the metrics' view of one pass: admitted and deferred
// intents by kind, and the in-flight depth by kind.
func passCountsOf(res admitResult, v inflightView) passCounts {
	c := passCounts{Admitted: make(map[string]int), Deferred: make(map[deferral]int), InFlight: make(map[string]int)}
	for _, it := range res.Admitted {
		c.Admitted[it.Kind]++
	}
	for _, it := range res.Deferred {
		c.Deferred[deferral{Kind: it.Kind, Cause: it.Cause}]++
	}
	for _, f := range v.Entries {
		c.InFlight[f.Kind]++
	}
	return c
}

// earliest is the earlier of two deadlines, where zero is none.
func earliest(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}
