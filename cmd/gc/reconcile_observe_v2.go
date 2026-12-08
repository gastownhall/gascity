package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/api"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/session"
)

// The v2 pass record and alerts (OBS1; CONTRACT v5 R6, P2, P5, P6, D6; Gate
// S). The planner emits C2a's pass metrics as the reconcile.pass record when
// its content changes and at every patrol, never once a pass. Field names
// are wire names (mdash). Alerts go to stderr and to the event log as
// reconciler.alert, and the record counts them.

// stopOutstandingAge is when a signaled stop counts as outstanding (v5 D6);
// stopEscalationRepeat how often its alert repeats while it lasts.
const (
	stopOutstandingAge    = 30 * time.Minute
	stopEscalationRepeat  = 15 * time.Minute
	stopEscalationReason  = "stop_outstanding"
	stopEscalationNoCause = "none" // no refusal recorded: the verb has not run
)

// Alert kinds: reconciler.alert's "alert" and the record's "alerts" keys.
const (
	alertNamedDuplicate = "named-duplicate"        // a named identity with more than one open row (B3)
	alertAmbiguousBound = "ambiguous-create-bound" // P5's hard bound cleared an ambiguous create
	alertBootRefused    = "boot-refused"           // C11, C0.7 (C4b), or C0.8 (PAR-EXEC)
	alertBootGateClosed = "boot-gate-closed"       // P2's gate closed for longer than 2 × patrol
	alertPassPanic      = "pass-panic"             // P6
	alertEffectDeadline = "effect-deadline"        // an effect settled at its deadline
	alertUnknownState   = "unknown-state"          // a state legacy does not know was written (I-legacy broke)
	alertHealRefused    = "heal-refused"           // an A6 heal refused until its backoff reached the cap
	// alertPeekHeld: a start's recycle or A12's classification held on a
	// dead box's screen it cannot read (peek-error) until its backoff
	// reached the cap. The hold has no deadline: this is what reports it.
	alertPeekHeld = "peek-held"
	// alertWorktreeRefused: the allocation refuses a pool work item whose
	// worktree evidence it found unusable (C6.5(a)); no create effect ever
	// sees the request, so this alert is all that reports the starved item.
	alertWorktreeRefused = "worktree-refused"
)

// healRefusalsBeforeAlert is how many backed-off refusals in a row an A6 heal
// takes before it alerts: the sixth reaches P4's 5-minute cap.
const healRefusalsBeforeAlert = 6

// peekHeldRepeat is how many more refusals in a row, at the cap, a peek
// hold takes before its alert repeats: about every 30 minutes.
const peekHeldRepeat = 6

// passObserver is the planner's memory for alerting once and emitting on
// change.
type passObserver struct {
	gateClosedSince time.Time
	gateAlerted     bool
	duplicates      map[string]bool   // the last pass's named-duplicate alerts
	unknown         map[rowKey]string // rows alerted for an unknown state, with it
	worktreeRefused map[string]string // work items alerted for unusable worktree evidence, with the alert
	lastKey         string
	lastEmit        time.Time
	identity        identityObserver // arm A3's alerts (reconcile_observe_identity.go)
	// escalated is each outstanding stop's last alert, by (row, incarnation)
	// (v5 D6): kept while the stop stays outstanding.
	escalated map[stopEscalationKey]time.Time
	// claimedCut is the last pass's claimed-demand cut, as template/bead keys
	// (observeClaimedDemand).
	claimedCut map[string]struct{}
	// peekHeld is each held row's refusal count at its last peek-held alert.
	peekHeld map[rowKey]int
	// uncounted is each standing routed-work gap's last
	// agent.routed_work_uncounted record, by template
	// (observeRoutedWorkUncounted).
	uncounted map[string]recordedUncountedGap
}

// recordedUncountedGap is a template's routed-work gap as last recorded, and
// when.
type recordedUncountedGap struct {
	gap RoutedWorkUncountedGap
	at  time.Time
}

// stopEscalationKey is one row incarnation's stop request.
type stopEscalationKey struct {
	k   rowKey
	inc int64
}

// alert writes an operator alert to stderr, records it as a
// reconciler.alert event on subject, and counts it.
func (p *planner) alert(kind, subject, msg string) {
	p.metrics.count(&p.metrics.alerts, kind)
	fmt.Fprintf(p.stderr, "v2 planner: alert %s: %s\n", kind, msg) //nolint:errcheck // best-effort stderr
	if p.rec == nil {
		return
	}
	payload, _ := json.Marshal(map[string]string{"alert": kind})
	p.record(events.Event{Type: events.ReconcilerAlert, Ts: p.clock.Now().UTC(), Actor: "gc", Subject: subject, Message: msg, Payload: payload})
}

// alertCleared alerts on each ambiguous create the hard bound cleared (P5),
// not one the census showed. C4b calls it with clearVisible's records.
func (p *planner) alertCleared(recs []clearRecord) {
	for _, c := range recs {
		if c.HardBound {
			e := c.Entry
			p.alert(alertAmbiguousBound, e.Identity, fmt.Sprintf("ambiguous create %s on leg %q (token %s) never reached the census; cleared at the %s bound", e.Identity, e.Leg, e.Token, inflightHardBound))
		}
	}
}

// observeSettlement counts one drained settlement, and alerts when it
// settled at its deadline, a create abandoned there (ambiguous) included. A
// late landing's lone event is not counted.
func (p *planner) observeSettlement(s settlement) {
	if s.Kind == "" {
		return
	}
	p.metrics.count(&p.metrics.settled, settledKey(s))
	p.observeRekeySettlement(s)
	if phase := idleRespawnPhase(s); phase != "" {
		p.metrics.count(&p.metrics.series, phase)
	}
	if (s.Kind == intentRowHeal || s.Kind == intentRowHealFresh || s.Kind == intentDriftRepair) && (s.Outcome == settledRefused || s.Outcome == settledFailed) &&
		p.backoff.Record(rowBackoffKey(s.Key)).Consecutive == healRefusalsBeforeAlert {
		p.alert(alertHealRefused, s.Key.ID, fmt.Sprintf("%s effect for %s refused %d times in a row, last with cause %q", s.Kind, s.Key.ID, healRefusalsBeforeAlert, s.Cause))
	}
	p.observePeekHold(s)
	if (s.Outcome == settledFailed || s.Outcome == settledAmbiguous) && strings.TrimPrefix(s.Cause, causeFinalizePrefix) == causeDeadline {
		p.alert(alertEffectDeadline, s.Key.ID+s.Token, fmt.Sprintf("%s effect for %s settled at its deadline", s.Kind, s.Key.ID+s.Token))
	}
}

// observePeekHold alerts on a start's recycle or A12's classification held
// on a dead runtime's screen it cannot read (peek-error): once the row's
// refusals in a row reach the backoff's cap with the latest a peek-error,
// whatever the causes before it, and again every peekHeldRepeat refusals
// while the latest stays one. A row whose refusals restart counts afresh.
func (p *planner) observePeekHold(s settlement) {
	if s.Kind != intentStart && s.Kind != intentZombie {
		return
	}
	if s.Outcome != settledRefused || s.Cause != causePeekError {
		if s.Outcome != settledRefused {
			delete(p.obs.peekHeld, s.Key)
		}
		return
	}
	n := p.backoff.Record(rowBackoffKey(s.Key)).Consecutive
	last, alerted := p.obs.peekHeld[s.Key]
	if n < healRefusalsBeforeAlert || alerted && n >= last && n-last < peekHeldRepeat {
		return
	}
	if p.obs.peekHeld == nil {
		p.obs.peekHeld = map[rowKey]int{}
	}
	p.obs.peekHeld[s.Key] = n
	p.alert(alertPeekHeld, s.Key.ID, fmt.Sprintf("%s effect for session %s held %d times in a row: the screen of its dead runtime cannot be read (%v); "+
		"it is not recycled until the screen reads; suspending the session (gc session suspend %s) stops it, and the stop removes the dead runtime by its object without reading its screen",
		s.Kind, s.Key.ID, n, s.Err, s.Key.ID))
}

// settledKey is a settlement's "settled" key: kind/outcome[/cause].
func settledKey(s settlement) string {
	k := s.Kind + "/" + settleOutcomeNames[s.Outcome]
	if s.Cause != "" {
		k += "/" + s.Cause
	}
	return k
}

var settleOutcomeNames = map[settleOutcome]string{
	settledLanded: "landed", settledFailed: "failed", settledRefused: "refused", settledAmbiguous: "ambiguous", settledNoop: "noop",
}

// idleRespawnPhases are the idle-respawn series (C6d, Gate S) a landed
// settlement counts in by kind, when its intent's reason names the
// idle-respawn drain after its arm's prefix (drain-begin:, drain-void:,
// drain-cancel:, stop:, stop-finalize:). Ends the series do not count, so
// begun less voided and completed is not what is outstanding: the residue
// void of a request an operator ended (reason residue), A15's stop
// pre-empting a requested respawn (its own reason), and a PreWake clearing
// the request of a row its runtime left.
var idleRespawnPhases = map[string]string{
	intentDrainBegin: "idle_respawn_begun", intentDrainBeginFresh: "idle_respawn_begun",
	intentDrainVoid: "idle_respawn_voided", intentDrainCancel: "idle_respawn_voided", intentStop: "idle_respawn_completed",
}

// idleRespawnPhase is the series a landed settlement counts in: by kind, or
// voided for a signal whose revalidation voided the drain instead.
func idleRespawnPhase(s settlement) string {
	if _, reason, _ := strings.Cut(s.Reason, ":"); s.Outcome != settledLanded || reason != idleRespawnDrainReason {
		return ""
	}
	if s.Kind == intentSignalFresh && strings.HasPrefix(s.Cause, causeIdleRespawnVoid) {
		return "idle_respawn_voided"
	}
	return idleRespawnPhases[s.Kind]
}

// soakSeries are passMetrics.series' counters, always in the record.
var soakSeries = []string{"idle_respawn_begun", "idle_respawn_voided", "idle_respawn_completed", "stop_escalations", claimedDemandSeries}

// claimedDemandSeries counts the default-probe rows gather dropped as work
// the pass already reads as claimed (demandView.ClaimedDemand): new demand the
// pass would otherwise have counted for work a seat holds.
const claimedDemandSeries = "claimed_demand_cut"

// observeClaimedDemand counts each row v cuts on the first pass that cuts it.
// A row the probe keeps listing until its read catches up with the claim
// counts once, so the series tracks lagging claims rather than passes, and
// moves the record's content key only when a new one appears.
func (p *planner) observeClaimedDemand(v demandView) {
	var cut map[string]struct{}
	for template, c := range v.ClaimedDemand {
		for _, id := range c.WorkBeadIDs {
			key := template + "/" + id
			if cut == nil {
				cut = make(map[string]struct{})
			}
			cut[key] = struct{}{}
			if _, seen := p.obs.claimedCut[key]; !seen {
				p.metrics.count(&p.metrics.series, claimedDemandSeries)
			}
		}
	}
	p.obs.claimedCut = cut
}

// observeWorld fills c's gauges from w, and alerts once on each named
// duplicate the allocation reports and each row with a state legacy does
// not know, for as long as it lasts.
func (p *planner) observeWorld(w *World, duplicates []string, c *passCounts) {
	rows := w.Census.Canonical()
	c.Rows, c.InputAges = len(rows), w.InputAges
	unknown := make(map[rowKey]string)
	escalated := make(map[stopEscalationKey]time.Time)
	own := w.Census.sessionsLeg() // a rig leg's rows are other cities' too, which v2 never stops (A1)
	for _, row := range rows {
		if row.Key.Leg == own && stopOutstanding(row.Info, w.Now) {
			c.StopOutstanding++
			p.escalateStop(w, row, escalated)
		}
		if !row.UnknownState {
			continue
		}
		state := row.Info.MetadataState
		unknown[row.Key] = state
		if prev, seen := p.obs.unknown[row.Key]; !seen || prev != state {
			p.alert(alertUnknownState, row.Key.ID, fmt.Sprintf("session %s on leg %q has state %q, which legacy does not know", row.Key.ID, row.Key.Leg, state))
		}
	}
	p.obs.unknown = unknown
	p.obs.escalated = escalated
	dups := make(map[string]bool, len(duplicates))
	for _, d := range duplicates {
		dups[d] = true
		if !p.obs.duplicates[d] {
			p.alert(alertNamedDuplicate, "", d)
		}
	}
	p.obs.duplicates = dups
}

// observeWorktreeRefusals alerts once on each work item the allocation
// refused for unusable worktree evidence (allocTraceRecord.WorkBeadID), for
// as long as the refusal lasts: a changed pool or cause alerts again, and an
// item the pass no longer refuses is forgotten, so a relapse alerts again.
func (p *planner) observeWorktreeRefusals(trace []allocTraceRecord) {
	refused := make(map[string]string)
	for _, r := range trace {
		if r.WorkBeadID == "" {
			continue
		}
		if _, seen := refused[r.WorkBeadID]; seen {
			continue
		}
		msg := fmt.Sprintf("work bead %s gets no %q session while its worktree evidence is unusable: %s", r.WorkBeadID, r.Template, r.Detail)
		refused[r.WorkBeadID] = msg
		if p.obs.worktreeRefused[r.WorkBeadID] != msg {
			p.alert(alertWorktreeRefused, r.WorkBeadID, msg)
		}
	}
	p.obs.worktreeRefused = refused
}

// observeRoutedWorkUncounted records an agent.routed_work_uncounted event for
// a gap the pass's decide found when the template's gap first appears or its
// counts or sample change, and while it stands unchanged, again once a patrol
// has passed since its last record, as the pass record is emitted. A
// template whose gap closed is forgotten, so a recurrence records at once.
// The memory is the planner's, so a restart records each standing gap at
// once.
func (p *planner) observeRoutedWorkUncounted(gaps []RoutedWorkUncountedGap, now time.Time) {
	if p.rec == nil {
		return
	}
	recorded := make(map[string]recordedUncountedGap, len(gaps))
	var due []RoutedWorkUncountedGap
	for _, gap := range gaps {
		if last, seen := p.obs.uncounted[gap.Template]; seen && last.gap == gap && now.Sub(last.at) < p.patrol() {
			recorded[gap.Template] = last
			continue
		}
		recorded[gap.Template] = recordedUncountedGap{gap: gap, at: now}
		due = append(due, gap)
	}
	p.obs.uncounted = recorded
	for _, ev := range routedWorkUncountedEvents(due, now) {
		p.record(ev)
	}
}

// escalateStop is D6's stop-outstanding alert for row, whose signaled stop
// is outstanding: session.drain_stop_escalated, in legacy's payload shape
// (recordDrainAckEscalation) with reason stop_outstanding/<the stop verb's
// last refusing cause>, at once and then at most every
// stopEscalationRepeat per (row, incarnation), and never under legacy's
// quiet hold (stopQuietHold), which keeps the memory: once the hold clears,
// a stop past either threshold alerts at once. It is never force_terminated:
// v2 has no force path (§12.2 #1). The memory is the planner's, so a restart
// alerts again at once.
func (p *planner) escalateStop(w *World, row censusRow, escalated map[stopEscalationKey]time.Time) {
	k := stopEscalationKey{k: row.Key, inc: row.Incarnation}
	last, alerted := p.obs.escalated[k]
	if alerted {
		escalated[k] = last
	}
	if alerted && w.Now.Sub(last) < stopEscalationRepeat || stopQuietHold(w, row) {
		return
	}
	escalated[k] = w.Now
	reason := stopEscalationReason + "/" + cmp.Or(p.backoff.Record(rowBackoffKey(row.Key)).Cause, stopEscalationNoCause)
	var cfg *config.City
	if w.Env != nil {
		cfg = w.Env.Cfg
	}
	info := row.Info
	template := cmp.Or(normalizedSessionTemplateInfo(info, cfg), info.Template)
	recordDrainTransition(context.Background(), info.SessionNameMetadata, reason, "escalate")
	ev := events.Event{
		Type: events.SessionDrainStopEscalated, Ts: w.Now.UTC(), Actor: "gc", Subject: template, SessionID: info.ID,
		Message: fmt.Sprintf("drain-ack stop-pending escalation (%s): the stop is still outstanding", reason),
		Payload: api.SessionLifecyclePayloadJSON(info.ID, template, reason),
	}
	if p.rec == nil {
		p.metrics.count(&p.metrics.series, "stop_escalations")
		return
	}
	p.record(ev)
}

// stopQuietHold is legacy's quiet hold on its escalation
// (drainAckEscalationQuietHold) as the pass observes the row: a human
// attached, or the pane active within drainAckEscalationQuietGrace, or
// activity the pass cannot read, which may be a busy pane. Legacy stays
// silent then, and so does D6's alert (owner rulings at the C6b2c review).
// Legacy escalates only a runtime still alive, so a row whose runtime reads
// gone, which has no pane to be busy, never holds.
func stopQuietHold(w *World, row censusRow) bool {
	o := w.Observed[row.Key]
	if o.Liveness == livenessGone {
		return false
	}
	if o.Attached {
		return true
	}
	obs := readRuntimeName(w.Obs, row.Info.SessionName, w.Now, w.ObsMaxAge).obs
	return !obs.LastActivityKnown || w.Now.Sub(obs.LastActivity) < drainAckEscalationQuietGrace
}

// stopOutstanding reports a signaled stop (legacy's stop-pending projection)
// signaled at least stopOutstandingAge before now.
func stopOutstanding(info session.Info, now time.Time) bool {
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(info.DrainAt))
	return isDrainAckStopPendingInfo(info) && err == nil && now.Sub(at) >= stopOutstandingAge
}

// inputAges is the age at now of the census (its stalest leg cache), the
// inventory, and each K1 source kind (its stalest source).
func inputAges(now time.Time, legs map[string]beads.Store, obs *ObservationSnapshot, rec *externalReadsRecording) map[string]time.Duration {
	ages := make(map[string]time.Duration)
	stalest := func(key string, at time.Time) {
		if d, ok := ages[key]; !at.IsZero() && (!ok || now.Sub(at) > d) {
			ages[key] = now.Sub(at)
		}
	}
	for _, s := range legs {
		if c, ok := demandLabelKey(s).(interface{ Stats() beads.CacheStats }); ok {
			stalest("census", c.Stats().LastFreshAt)
		}
	}
	if obs != nil {
		stalest("inventory", obs.At)
	}
	if rec != nil {
		for k, src := range rec.Sources {
			stalest("k1/"+sourceKindNames[k.kind], src.EndedAt)
		}
	}
	return ages
}

var sourceKindNames = map[sourceKind]string{sourceDemand: "demand", sourceClosedNamed: "closed_named", sourceScaleCheck: "scale_check"}

// observePass runs after every pass: it alerts once when the boot gate stays
// closed past 2 × patrol, and emits the record when its content changed or a
// patrol has passed. A panic here is logged.
func (p *planner) observePass(now time.Time) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(p.stderr, "v2 planner: observing the pass panicked: %v\n", r) //nolint:errcheck // best-effort stderr
		}
	}()
	switch b := p.boot; {
	case b.open():
		p.obs.gateClosedSince, p.obs.gateAlerted = time.Time{}, false
	case p.obs.gateClosedSince.IsZero():
		p.obs.gateClosedSince = now
	case !p.obs.gateAlerted && now.Sub(p.obs.gateClosedSince) > 2*p.patrol():
		p.obs.gateAlerted = true
		p.alert(alertBootGateClosed, "", fmt.Sprintf("boot gate closed since %s (cache primed %t, inventory complete %t, recording seen %t)", p.obs.gateClosedSince.UTC().Format(time.RFC3339), b.CachePrimed, b.InventoryComplete, b.RecordingSeen))
	}
	if p.emitRecord == nil {
		return
	}
	fields, key := p.passFields(now)
	if key == p.obs.lastKey && now.Sub(p.obs.lastEmit) < p.patrol() {
		return
	}
	p.obs.lastKey, p.obs.lastEmit = key, now
	p.emitRecord(fields)
}

// passFields is the record at now and its content key: what the last pass
// saw and did, and the counters that move only when something happens.
// Timings, ages and wakes ride along and never make a record due.
func (p *planner) passFields(now time.Time) (map[string]any, string) {
	m, c := p.metrics.snapshot(now), p.last.Result.Counts
	effects := "trace-only"
	if p.effects != nil {
		effects = "real"
	}
	gate := "closed"
	if p.boot.open() {
		gate = "open"
	}
	ages := make(map[string]int64, len(c.InputAges))
	for k, d := range c.InputAges {
		ages[k] = d.Milliseconds()
	}
	content := map[string]any{
		"effects": effects, "boot_gate": gate, "rows": c.Rows, "panicked": p.last.Panicked,
		"admitted": c.Admitted, "deferred": deferralKeys(c.Deferred), "in_flight": c.InFlight,
		"settled": m.Settled, "alerts": m.Alerts, "stops_outstanding_30m": c.StopOutstanding,
		"stale_self_rekeys": m.Settled[intentRekey+"/landed"],
	}
	for _, k := range soakSeries {
		content[k] = m.Series[k]
	}
	key := fmt.Sprint(content) // fmt sorts map keys
	fields := map[string]any{
		"passes": m.Passes, "panics": m.Panics, "duration_ms": m.LastDuration.Milliseconds(),
		"duration_p99_ms": m.DurationP99.Milliseconds(), "gap_p99_ms": m.GapP99.Milliseconds(), "duty_1m": m.Duty,
		"wakes": m.Wakes, "admitted_total": m.Admitted, "deferred_total": deferralKeys(m.Deferred), "input_age_ms": ages,
	}
	for k, v := range content {
		fields[k] = v
	}
	return fields, key
}

// deferralKeys keys deferred counts by "kind/cause".
func deferralKeys[N int | uint64](in map[deferral]N) map[string]N {
	out := make(map[string]N, len(in))
	for d, n := range in {
		out[d.Kind+"/"+d.Cause] = n
	}
	return out
}

// count adds one to (*m)[key] under the metrics lock.
func (pm *passMetrics) count(m *map[string]uint64, key string) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	(*m)[key]++
}

// emitPassRecord adds the boot state and the inventory lane's last pass to
// a planner record, and traces it at reconcile.pass.
func (rt *plannerRuntime) emitPassRecord(fields map[string]any) {
	if rt.host.beginTrace == nil {
		return
	}
	fields["boot"] = rt.bootState()
	if rt.host.inventoryFields != nil {
		maps.Copy(fields, rt.host.inventoryFields())
	}
	t := rt.host.beginTrace("v2-pass")
	t.RecordControllerOperation(TraceSiteReconcilePass, TraceReasonRetained, TraceOutcomeComplete, "v2_pass", 0, fields)
	t.end(TraceCompletionCompleted, traceRecordPayload{"phase": "pass_record"})
}

// v2PassCommand asks the controller socket for v2PassStatus.
const v2PassCommand = "v2-pass"

// v2PassStatus is the controller's answer to v2PassCommand, which doctor
// prints. Zero passes: no planner, or no pass yet.
type v2PassStatus struct {
	Passes        uint64 `json:"passes"`
	LastPassAgeMS int64  `json:"last_pass_age_ms"`
}

// v2PassStatus reads the planner's metrics at now.
func (w *controllerWake) v2PassStatus(now time.Time) v2PassStatus {
	if w == nil || w.planner == nil {
		return v2PassStatus{}
	}
	m := w.planner.metrics.snapshot(now)
	return v2PassStatus{Passes: m.Passes, LastPassAgeMS: now.Sub(m.LastEnd).Milliseconds()}
}

// queryV2PassStatus asks the city's controller; one that does not answer,
// or predates the command, is an error.
func queryV2PassStatus(cityPath string) (v2PassStatus, error) {
	var st v2PassStatus
	resp, err := sendControllerCommandWithTimeouts(cityPath, v2PassCommand, 500*time.Millisecond, 500*time.Millisecond, 2*time.Second)
	if err == nil {
		err = json.Unmarshal(resp, &st)
	}
	return st, err
}
