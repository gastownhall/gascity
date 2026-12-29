package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/readywork"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/session"
)

// The external-reads lane (CONTRACT C0.4 as amended by C4). The v2
// allocator's pass does no live I/O, but a leg its cache cannot feed (bd
// ledgers, native Dolt, Postgres) cannot answer demand from that cache: bd
// folds blocked work into "open" (EB-42o8), and out-of-process bd writes
// reach the cache only at its re-scan. So this one lane runs every live or
// slow read the allocator needs, off the pass, and publishes the results as
// one recording that v2DemandReads and the decide's scale_check input serve
// from.
//
// A pass reads its sources concurrently, each in its own goroutine, at most
// one read in flight per source: every lane-fed leg in any demand leg set
// (the work census, the default-probe target stores) through
// legacyDemandReads; when the config has an on_demand named session,
// the city store's closed named-session index on any leg, since no cache
// holds closed history; and, when the config has any, the custom
// scale_check commands (I5). On a split city it also judges every gate leg's
// Ready through the cross-store gate, the exact legs' included, and records it
// gated (demand_cross_store_gate.go): judging a row reads other stores.
//
// The source deadline bounds only how long a pass waits before it publishes;
// it never decides whether a read counts. Each read stores its result when it
// ends, whenever that is, stamped when it started (C5.4(3)) and ended. A pass
// publishes, for each source it reads, the latest ended result, which stays
// fresh for 3 × patrol from its own end; a read still in flight at publish is
// marked on that result (InFlightSince), and a read that ends after its pass
// published wakes the lane, whose next pass publishes it. Only a source with
// no result yet whose read has outlived its budget publishes
// errSourceTimeout. A leg turns partial only when its result goes stale or
// failed. A demand leg's read that fails outright, or that the live-read
// backoff skips (demand_live_backoff.go), leaves the leg's last good result in
// place while that result is fresh, as a read in flight does, so the pass
// serves the same rows either way, never past their freshness; the leg still
// counts as failing for the steps (keepLastGood). The lane wakes the allocator
// when a publish changes content or turns a stale source fresh.
//
// After publishing, the pass starts its due steps, each on its own goroutine
// under a deadline, one run in flight per step, so a slow step never delays
// the reads. The first step is legacy's demand-pass repairs
// (POOL-019/020), at most once a minute from the end of
// the last run, in legacy order over every leg: the session stamp, the
// control-dispatcher route repair (which emits control.dispatcher_scope_gap
// itself), and the four migration repairs. It is gated on the legs' open
// Lists alone, and its assigned half also on their Ready, so a leg whose Ready
// keeps failing leaves the routed half's repairs running (demandRepairs). It
// serves a lane-fed leg's reads from the recording when that holds a good read
// taken since its last run; its other live reads of the legs go through the
// same live-read backoff as the sources: a repairs read that fails holds the
// sources' reads of that store, whose last good result the pass keeps serving
// (keepLastGood), and the step stays gated until a read answers.
// The four stay in the lane by owner decision (2026-10-05): ops step G′'s
// counts were never taken, and the doctor --fix move is re-measured after
// cutover. Those writes run only under v2; legacy keeps them in its tick, so
// the two never both run. The planner runtime adds C8's waits, nudges and
// orphan-release steps (reconcile_steps_*.go). A closed wait dependency runs
// the waits step alone, without reading the legs (GUAR-010).
//
// A pass reads every leg, suspended city or not (CONTRACT v5 R4), so a
// suspended city's drains keep their work reads. Its custom scale_checks and
// its steps keep legacy's suspension gate: while the city is suspended a pass
// runs no check and starts no step, as legacy's demand pass returns before
// both (POOL-001). The lane serves only v2.
//
// The lane is paced at the patrol interval and woken (plannerRuntime.wakeReads)
// by every key-less, allocator or control-dispatch enqueue (socket and API
// pokes; a CLI writer such as gc sling pokes key-less), every config reload,
// and a planner pass that first sees a work assignment while the config has
// a custom scale_check (gather); and by a read that ended after its pass
// published. A publish whose scale_check run started later than the last
// one's wakes the planner even with the same counts (wakes), so the decide's
// claim subtraction (claimsAfterRun) ends within about one run of the claim:
// the lane's minimum gap, the run, then the planner's pass.
//
// A demand source whose read ran past the source deadline and answered is
// paced (paceLateRead): the lane's duty cycle measures its passes, which never
// outlast the deadline, not the background read, so without this a slow store
// would hold one read in flight back to back. Its next read waits until
// notBefore, max(patrol, D) after that read's end, where D is how long the read
// ran; a key-less poke (poke) may start it once D has passed since that end.
// The pass still publishes the source's last result and the steps still run,
// as they do while a read is in flight. A read that failed is not paced: the
// live-read backoff governs it, unchanged, so the two never stack. Beside a
// read the backoff skipped, the one that answered is paced, but released no
// later than the skipped read may run again (lateReadRelease). A read that
// ends inside the deadline is never paced.
//
// Across a config reload the scale_check source serves the result the last
// publish served, less the templates whose check changed, until the new
// config's run ends; it ages from its own end. A pass that runs no check
// (the city suspended) clears that result and voids every run started
// before it, so nothing read before a suspension is served after resume. A
// pass judges suspension once, when it starts (passEnv), so a suspend and
// resume that both fall between two passes are not seen: a result read
// before them is then served like any other, while it is fresh.

const (
	// externalReadsMinGap is the least idle time between two woken passes,
	// so a burst of CLI pokes costs one pass.
	externalReadsMinGap = 2 * time.Second
	// externalReadsSourceDeadline is how long a pass waits for its reads
	// before it publishes, and a store source's budget.
	externalReadsSourceDeadline = 10 * time.Second
	// externalReadsRepairInterval is the least time between the end of one
	// run of the demand repairs step and the start of the next.
	externalReadsRepairInterval = time.Minute
	// externalReadsStepDeadline bounds each step run. Steps write, so they
	// stop at their own checkpoints.
	externalReadsStepDeadline = time.Minute
	// externalReadsFreshPatrols is how many patrol intervals a source result
	// stays fresh after its read ended.
	externalReadsFreshPatrols = 3
	// externalReadsPaceDouble is how many times longer than a paced source's
	// late read its next read may run and still end while that read's result
	// is fresh (latePaceGap).
	externalReadsPaceDouble = 2
	// externalReadsSafeTickTrigger names the lane in safeTick panic lines.
	externalReadsSafeTickTrigger = "v2-external-reads"
)

// errSourceTimeout is a source's result when it has none yet and its first
// read has outlived its budget.
var errSourceTimeout = errors.New("external reads: source read exceeded its deadline")

// sourceKind names what a source reads.
type sourceKind int

const (
	sourceDemand      sourceKind = iota // sourcePayload.Leg
	sourceClosedNamed                   // sourcePayload.ClosedNamed
	sourceScaleCheck                    // sourcePayload.ScaleCheck
	// sourceNone is a step's legs when it reads no recorded leg.
	sourceNone sourceKind = -1
	// sourceDemandOpen is a step's legs when it needs only the demand legs'
	// open Lists (RawOpen): it is gated on those alone, not on their Ready.
	sourceDemandOpen sourceKind = -2
)

// sourceKey names one source: its kind and the store behind the policy front
// door (demandLabelKey), or for the scale_check source the config it runs, so
// a run of an older config is never published.
type sourceKey struct {
	kind  sourceKind
	store beads.Store
	cfg   *config.City
}

func keyOf(kind sourceKind, store beads.Store) sourceKey {
	if store != nil {
		store = demandLabelKey(store)
	}
	return sourceKey{kind: kind, store: store}
}

// sourcePayload is what a source read: only its kind's field is set.
type sourcePayload struct {
	Leg         legRecording
	ClosedNamed session.ClosedNamedSessionBeadIndex
	ScaleCheck  *scaleCheckResult
}

// sourceResult is one source's latest ended read: when it started (C5.4(3))
// and ended, its error, and what it read, which a failed read keeps when the
// reader returned rows with its error. InFlightSince, set only on a published
// copy, is when the source's next read started, still running at publish.
// FailedRead, on a demand leg's last good result kept in place of a newer
// read that failed (keepLastGood), is that read's failure.
type sourceResult struct {
	StartedAt     time.Time
	EndedAt       time.Time
	InFlightSince time.Time
	Err           error
	FailedRead    error
	sourcePayload
}

// externalReadsRecording is one pass's source results. Immutable once
// published: readers copy before editing a row.
type externalReadsRecording struct {
	Seq      uint64
	FreshFor time.Duration
	Sources  map[sourceKey]sourceResult
}

// legRecording is one leg's legacy live reads, each with its own error so a
// partial read keeps the rows legacy would keep.
type legRecording struct {
	RawOpen     []beads.Bead
	RawOpenErr  error
	ReadyAll    []beads.Bead
	ReadyAllErr error
	// ReadyGated says ReadyAll went through the split city's cross-store gate
	// when it was read (gateReady). The v2 pass serves a gate leg's Ready only
	// from such a recording. ReadyGateErr is the gate's own failure, which
	// keeps ReadyAll ungated and partial; it is not a failed read of the leg.
	ReadyGated   bool
	ReadyGateErr error
}

// gateReady passes ReadyAll through the split city's cross-store gate when
// the leg is one of its legs (own >= 0), and marks the recording gated. It
// runs in the lane, off the pass: judging a row reads the other stores that
// may hold its blockers (demand_cross_store_gate.go).
func (r *legRecording) gateReady(gate *readywork.LegGate, own int) {
	if gate == nil || own < 0 {
		return
	}
	r.ReadyAll, r.ReadyGateErr = gateReadyRows(gate, own, r.ReadyAll, r.ReadyAllErr, crossStoreGateDeadline)
	r.ReadyGated = true
}

// gatedReady is the Ready a gate leg's recording serves: its rows, and its
// read's error with any gate failure joined. A recording the gate did not
// judge serves nothing.
func (r legRecording) gatedReady() ([]beads.Bead, error) {
	if !r.ReadyGated {
		return nil, &beads.PartialResultError{Op: "v2 demand ready", Err: errDemandRecordingUngated}
	}
	return r.ReadyAll, joinGateErr(r.ReadyAllErr, r.ReadyGateErr)
}

func (r *externalReadsRecording) source(key sourceKey) (sourceResult, bool) {
	if r == nil {
		return sourceResult{}, false
	}
	s, ok := r.Sources[key]
	return s, ok
}

// fresh reports whether s may be served at now.
func (r *externalReadsRecording) fresh(s sourceResult, now time.Time) bool {
	return r != nil && !now.After(s.EndedAt.Add(r.FreshFor))
}

// lookup returns the result of store's kind source, or
// errDemandRecordingMissing when the recording holds none and
// errDemandRecordingStale when it is no longer fresh at now.
func (r *externalReadsRecording) lookup(kind sourceKind, store beads.Store, now time.Time) (sourceResult, error) {
	s, ok := r.source(keyOf(kind, store))
	switch {
	case !ok:
		return sourceResult{}, errDemandRecordingMissing
	case !r.fresh(s, now):
		return sourceResult{}, errDemandRecordingStale
	}
	return s, nil
}

// scaleCheck returns the scale_check result, or nil when there is none, the
// run failed, or it is stale at now, so every custom template reads partial
// (scaleCheckResult.partial).
func (r *externalReadsRecording) scaleCheck(now time.Time) *scaleCheckResult {
	res, _ := r.scaleCheckRun(now)
	return res
}

// scaleCheckRun is scaleCheck and when its run started.
func (r *externalReadsRecording) scaleCheckRun(now time.Time) (*scaleCheckResult, time.Time) {
	if r == nil {
		return nil, time.Time{}
	}
	for key, s := range r.Sources {
		if key.kind == sourceScaleCheck && s.Err == nil && r.fresh(s, now) && s.ScaleCheck != nil {
			return s.ScaleCheck, s.StartedAt
		}
	}
	return nil, time.Time{}
}

// failing reports whether a kind source r publishes holds a failed read.
// For sourceDemandOpen it is whether a demand source holds a failed open
// List: the source failed whole, or its open List did, now or in the read a
// kept result stands in for (keepLastGood).
func (r *externalReadsRecording) failing(kind sourceKind) bool {
	if r == nil {
		return false
	}
	for key, s := range r.Sources {
		if kind == sourceDemandOpen && key.kind == sourceDemand && s.rawOpenFailing() {
			return true
		}
		if key.kind == kind && (s.Err != nil || s.FailedRead != nil || s.Leg.RawOpenErr != nil || s.Leg.ReadyAllErr != nil) {
			return true
		}
	}
	return false
}

// rawOpenFailing reports whether a demand leg's result holds a failed open
// List, its own or the one its FailedRead names.
func (s sourceResult) rawOpenFailing() bool {
	return s.Err != nil || s.Leg.RawOpenErr != nil || failedDemandRead(s.FailedRead, demandLiveReadOpen)
}

// demandReadFailure is a demand leg's outright failure (demandFailure) and
// the read that failed: demandLiveReadOpen, demandLiveReadReady, or "" for
// the source as a whole. It reads as the failure itself.
type demandReadFailure struct {
	read demandLiveRead
	err  error
}

func (f *demandReadFailure) Error() string { return f.err.Error() }
func (f *demandReadFailure) Unwrap() error { return f.err }

// failedDemandRead reports whether err, a FailedRead, is a failure of read or
// of the whole source. A failure that does not name its read counts as any.
func failedDemandRead(err error, read demandLiveRead) bool {
	if err == nil {
		return false
	}
	var f *demandReadFailure
	if !errors.As(err, &f) {
		return true
	}
	return f.read == "" || f.read == read
}

// sameContent reports whether r and o hold the same sources with the same
// payloads and errors. Seq and the read times are not content.
func (r *externalReadsRecording) sameContent(o *externalReadsRecording) bool {
	if r == nil || o == nil {
		return r == o
	}
	if len(r.Sources) != len(o.Sources) {
		return false
	}
	for key, a := range r.Sources {
		b, ok := o.Sources[key]
		if !ok || errorText(a.Err) != errorText(b.Err) || !reflect.DeepEqual(a.sourcePayload, b.sourcePayload) {
			return false
		}
	}
	return true
}

// wakes reports whether publishing r after prev at now must wake the
// allocator: new content, a source stale in prev that r serves fresh, or a
// scale_check run that started after prev's. A newer run with the same
// counts still lifts the decide's claim subtraction (claimsAfterRun), which
// is measured from its run's start.
func (r *externalReadsRecording) wakes(prev *externalReadsRecording, now time.Time) bool {
	if !prev.sameContent(r) {
		return true
	}
	for key, s := range r.Sources {
		was := prev.Sources[key]
		if !prev.fresh(was, now) && r.fresh(s, now) {
			return true
		}
		if key.kind == sourceScaleCheck && s.StartedAt.After(was.StartedAt) {
			return true
		}
	}
	return false
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// externalReadsEnv is what one pass reads: the stores and config of the
// environment it runs against. It is a snapshot: a reload replaces Cfg rather
// than editing it, and the scale_check source is keyed by that pointer.
type externalReadsEnv struct {
	CityPath          string
	CityName          string
	Cfg               *config.City
	CityStore         beads.Store
	RigStores         map[string]beads.Store
	SuspendedRigPaths map[string]bool
	// ProbeStores are the default scale_check target stores. They resolve
	// outside the census plan (defaultScaleCheckTargetForAgent takes a rig
	// store by name, ownScaleCheckTarget the control binding), so the lane
	// records them too rather than assume every target is a census leg.
	ProbeStores []beads.Store
	// Sessions is the open session census the stamp and the assigned-work
	// canonicalization read; nil leaves both inert, as in legacy.
	Sessions *sessionBeadSnapshot
	// SP, Nudges and WorkStore are C8's steps': the provider nudges go
	// through, the nudges-class store and the city work store.
	SP        runtime.Provider
	Nudges    beads.NudgesStore
	WorkStore beads.Store
	// WorkLegs are the city work legs over WorkStore, which the stranded-work
	// detector reads; the zero WorkLegs detects nothing.
	WorkLegs WorkLegs
	// CitySuspended is effectiveCitySuspended, judged once per pass by
	// passEnv so the pass's sources and its steps agree. Like legacy, an
	// unreadable suspension file reads as the zero state.
	CitySuspended bool
}

// laneStep is work a pass starts after it publishes, at most once per every
// from the end of its last run, and not while the legs of kind legs it reads
// just failed.
type laneStep struct {
	name  string
	every time.Duration
	legs  sourceKind
	run   func(ctx context.Context, env externalReadsEnv)
	// running and last (when its last run ended) are guarded by the lane's
	// mu.
	running bool
	last    time.Time
}

// externalReadsLane owns the latest recording.
type externalReadsLane struct {
	// interval may change only while the lane is stopped (a patrol change):
	// a restart keeps the recording, the reads in flight and the steps'
	// clocks.
	interval time.Duration
	env      func() (externalReadsEnv, error)
	onChange func()
	safeTick func(fn func(), trigger string) (panicked bool)
	events   events.Recorder
	stderr   io.Writer
	now      func() time.Time

	sourceDeadline   time.Duration
	scaleCheckBudget time.Duration
	runner           ScaleCheckRunner
	queryEnv         probeEnvFunc
	wakeCh           chan struct{}
	rec              atomic.Pointer[externalReadsRecording]
	// wg counts the source and step goroutines (join).
	wg sync.WaitGroup

	mu       sync.Mutex
	results  map[sourceKey]sourceResult // each source's latest ended read
	inFlight map[sourceKey]*sourceRead
	late     bool // a late read ended since the last collect
	// paced holds each demand source whose last read ran past the source
	// deadline and answered (paceLateRead); pokedAt is when the last key-less
	// poke asked for a pass (poke); pacedWake is the wake set for the earliest
	// paced source's next read, due at pacedWakeAt.
	paced       map[sourceKey]sourcePace
	pokedAt     time.Time
	pacedWake   *time.Timer
	pacedWakeAt time.Time
	steps       []*laneStep
	// servedScaleCheck is the scale_check result the last collect
	// published, and the config it was published for; scaleCheckVoidBefore
	// is when the last collect without the scale_check source ran.
	servedScaleCheck     servedScaleCheck
	scaleCheckVoidBefore time.Time

	// seq belongs to the lane goroutine.
	seq uint64

	// wantReads is set by a wake and wantSteps by a closed wait dependency;
	// a woken pass with only wantSteps runs the waits step alone.
	wantReads, wantSteps atomic.Bool
	waitsStep            *laneStep
	// readyWaits (I10) and waitDeps, the dependencies of pending deps waits,
	// are the waits step's last run's; each is replaced, never mutated.
	readyWaits, waitDeps atomic.Pointer[map[string]bool]
	// summary is the planner's last allocation (S-14), and stalled its
	// execution-stalled inbox; set with the pool steps.
	summary func() *allocSummary
	stalled func(executionStalledRequest)
	// stranded is the controller's stranded-claim alerter, which the
	// orphan-release step's detector feeds; nil detects nothing.
	stranded *strandedClaimAlerts
	// deadAssigneeKeeps dedupes the orphan-release step's keep log.
	deadAssigneeKeeps deadAssigneeKeepLog
	// turnReaderFor is the work ladder's turn source for a pass over env;
	// nil reads no turns, and the ladder judges progress on the activity
	// clock alone. ladderTurns caches what it read, per seat.
	turnReaderFor func(env externalReadsEnv) ladderTurnReader
	ladderTurns   ladderTurns
	// repairsEnded is when the demand repairs step's last run ended: a
	// recorded read the step serves must have started after it.
	repairsEnded atomic.Pointer[time.Time]
}

// sourceRead is one read in flight.
type sourceRead struct {
	started time.Time
	// late: a pass has published without it, so its end wakes the lane.
	late bool
	// freshFor is how long a result stays fresh, as of the read's launch
	// (keepLastGood): the interval may change while a read is in flight.
	freshFor time.Duration
	// patrol and deadline are the interval and the source deadline as of the
	// read's launch (paceLateRead).
	patrol, deadline time.Duration
}

// sourcePace is when a paced demand source's next read may start: at
// notBefore, or at pokeAt once a key-less poke has come since its late read
// started. took is how long that read ran.
type sourcePace struct {
	started   time.Time
	took      time.Duration
	pokeAt    time.Time
	notBefore time.Time
}

// newExternalReadsLane returns a lane paced at interval (the patrol) that
// reads env each pass, calls onChange (the allocator's wake) when a pass
// publishes new content or turns a stale source fresh, and records the
// repairs' scope gaps to rec. A nil onChange wakes nothing.
func newExternalReadsLane(interval time.Duration, env func() (externalReadsEnv, error), onChange func(), safeTick func(fn func(), trigger string) bool, rec events.Recorder, stderr io.Writer) *externalReadsLane {
	if onChange == nil {
		onChange = func() {}
	}
	l := &externalReadsLane{
		interval: interval, env: env, onChange: onChange, safeTick: safeTick, events: rec, stderr: stderr, now: time.Now,
		sourceDeadline: externalReadsSourceDeadline, scaleCheckBudget: parseBDProbeTimeout(stderr),
		runner: shellScaleCheck, queryEnv: controllerQueryRuntimeEnv, wakeCh: make(chan struct{}, 1),
		results: make(map[sourceKey]sourceResult), inFlight: make(map[sourceKey]*sourceRead), paced: make(map[sourceKey]sourcePace),
	}
	l.steps = []*laneStep{{name: "demand-repairs", every: externalReadsRepairInterval, legs: sourceDemandOpen, run: l.demandRepairs}}
	return l
}

// wake asks for a pass. Non-blocking; wakes that wait out the duty cycle
// join the one pass that follows.
func (l *externalReadsLane) wake() {
	l.wantReads.Store(true)
	l.signal()
}

// poke is wake for a key-less, allocator or control-dispatch enqueue or a
// reload (plannerRuntime.wakeReads): it also lets a paced source's next read
// start once its late read's run time has passed since that read ended, not
// the whole pacing interval (pacedUntil). Pokes that land before then join
// the one read that starts then.
func (l *externalReadsLane) poke() {
	l.mu.Lock()
	l.pokedAt = l.now()
	l.mu.Unlock()
	l.wake()
}

func (l *externalReadsLane) signal() {
	select {
	case l.wakeCh <- struct{}{}:
	default:
	}
}

// recording returns the latest published recording, or nil before the first.
func (l *externalReadsLane) recording() *externalReadsRecording { return l.rec.Load() }

// start runs the lane until ctx ends and returns a channel closed when it
// has, its paced wake stopped. The first pass runs at once: until a recording exists every lane-fed
// leg reads partial. A pass that declines (held, no env, shutdown) does not
// pace the next wake. start may run again once the
// channel closed.
func (l *externalReadsLane) start(ctx context.Context) <-chan struct{} {
	l.wake()
	done := make(chan struct{})
	loop := startGatedPacedLane(ctx, l.interval, externalReadsMinGap, l.wakeCh, func(woken bool) bool {
		reads, steps := l.wantReads.Swap(false), l.wantSteps.Swap(false)
		ran := false
		panicked := l.safeTick(func() {
			if woken && steps && !reads {
				ran = l.stepsOnly(ctx)
			} else {
				ran = l.pass(ctx)
			}
		}, externalReadsSafeTickTrigger)
		return ran || panicked
	})
	go func() {
		<-loop
		l.stopPacedWake()
		close(done)
	}()
	return done
}

// stopPacedWake stops the wake set for a paced source once the lane has
// stopped. A restart's first pass, which runs at once, sets it again.
func (l *externalReadsLane) stopPacedWake() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pacedWake != nil {
		l.pacedWake.Stop()
	}
	l.pacedWake, l.pacedWakeAt = nil, time.Time{}
}

// join waits until every read and step the lane started has ended, or ctx
// ends. Call it once the lane stopped, before closing the stores it reads.
func (l *externalReadsLane) join(ctx context.Context) error {
	done := make(chan struct{})
	go func() {
		l.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// pass publishes the reads that ended after the last publish, reads the
// sources, publishes, then starts the steps that are due unless the city is
// suspended (POOL-001). It reports whether it ran.
func (l *externalReadsLane) pass(ctx context.Context) bool {
	env, ok := l.passEnv(ctx)
	if !ok {
		return false
	}
	sources := l.sources(env)
	if l.lateEnded() {
		l.publish(l.collect(sources))
	}
	published := l.read(ctx, sources)
	if ctx.Err() != nil {
		return false
	}
	rec := l.publish(published)
	if !env.CitySuspended {
		l.startSteps(ctx, env, rec, nil)
	}
	return true
}

// stepsOnly is a pass that reads no leg and publishes nothing: it starts the
// waits step at once, interval or not, unless it is running or the city is
// suspended (GUAR-010). It reports whether it ran.
func (l *externalReadsLane) stepsOnly(ctx context.Context) bool {
	if l.waitsStep == nil {
		return false
	}
	env, ok := l.passEnv(ctx)
	if !ok {
		return false
	}
	if !env.CitySuspended {
		l.startSteps(ctx, env, l.rec.Load(), l.waitsStep)
	}
	return true
}

// dependencyClosed runs the waits step alone when id is a dependency of a
// pending deps wait (GUAR-010). It never blocks.
func (l *externalReadsLane) dependencyClosed(id string) {
	if deps := l.waitDeps.Load(); deps != nil && (*deps)[id] {
		l.wantSteps.Store(true)
		l.signal()
	}
}

// publish publishes sources as the next recording and wakes the allocator on
// new content or on a stale source turned fresh, judged now.
func (l *externalReadsLane) publish(sources map[sourceKey]sourceResult) *externalReadsRecording {
	prev := l.rec.Load()
	l.seq++
	next := &externalReadsRecording{Seq: l.seq, FreshFor: externalReadsFreshPatrols * l.interval, Sources: sources}
	l.rec.Store(next)
	if next.wakes(prev, l.now()) {
		l.onChange()
	}
	return next
}

// lateEnded reports whether a late read ended since the last collect.
func (l *externalReadsLane) lateEnded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.late
}

// passEnv returns the environment a pass runs against, with the city's
// suspension judged, and false when the pass must not run: shutdown has
// begun, or the env cannot be built.
func (l *externalReadsLane) passEnv(ctx context.Context) (externalReadsEnv, bool) {
	if ctx.Err() != nil {
		return externalReadsEnv{}, false
	}
	env, err := l.env()
	if err != nil {
		fmt.Fprintf(l.stderr, "external reads: %v\n", err) //nolint:errcheck
		return externalReadsEnv{}, false
	}
	env.CitySuspended = effectiveCitySuspended(env.Cfg, loadSuspensionStateBestEffort(env.CityPath))
	return env, true
}

// externalSource is one source a pass reads. budget is how long its first
// read may run before the source publishes errSourceTimeout.
type externalSource struct {
	key    sourceKey
	budget time.Duration
	read   func() (sourcePayload, error)
}

// read starts every source not already in flight, each in its own goroutine,
// waits until they have all ended or the source deadline passed, and returns
// what the pass publishes (collect). A source an earlier pass started whose
// read ended meanwhile starts again before the publish, rather than a duty
// cycle later. It returns nil once shutdown begins.
func (l *externalReadsLane) read(ctx context.Context, sources []externalSource) map[sourceKey]sourceResult {
	ended := make(chan struct{}, len(sources))
	started := make(map[sourceKey]bool, len(sources))
	deadline := time.NewTimer(l.sourceDeadline)
	defer deadline.Stop()
wait:
	for pending := l.launch(sources, started, false, ended); pending > 0; pending-- {
		select {
		case <-ended:
		case <-deadline.C:
			break wait
		case <-ctx.Done():
			return nil
		}
	}
	l.launch(sources, started, true, ended)
	return l.collect(sources)
}

// launch starts a read of each source neither in flight, nor in started, nor
// paced (pacedUntil), adds it to started, and returns how many it started.
// late marks reads the pass does not wait for. A paced source it skips sets a
// wake for when its next read may start.
func (l *externalReadsLane) launch(sources []externalSource, started map[sourceKey]bool, late bool, ended chan<- struct{}) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	var wakeAt time.Time
	n := 0
	for _, s := range sources {
		if l.inFlight[s.key] != nil || started[s.key] {
			continue
		}
		if due, held := l.pacedUntil(s.key, now); held {
			if wakeAt.IsZero() || due.Before(wakeAt) {
				wakeAt = due
			}
			continue
		}
		delete(l.paced, s.key)
		r := &sourceRead{started: now, late: late, freshFor: externalReadsFreshPatrols * l.interval, patrol: l.interval, deadline: l.sourceDeadline}
		l.inFlight[s.key] = r
		started[s.key] = true
		n++
		l.wg.Add(1)
		go l.readSource(s, r, ended)
	}
	if !wakeAt.IsZero() {
		l.wakePacedAt(wakeAt, now)
	}
	return n
}

// pacedUntil reports whether key is paced at now, and until when: its
// notBefore, or its pokeAt once a poke has come since its late read started.
// Callers hold mu.
func (l *externalReadsLane) pacedUntil(key sourceKey, now time.Time) (time.Time, bool) {
	p, ok := l.paced[key]
	if !ok {
		return time.Time{}, false
	}
	due := p.notBefore
	if !l.pokedAt.IsZero() && !l.pokedAt.Before(p.started) && p.pokeAt.Before(due) {
		due = p.pokeAt
	}
	return due, now.Before(due)
}

// wakePacedAt wakes the lane at at, unless a wake no later than at is already
// set. Callers hold mu.
func (l *externalReadsLane) wakePacedAt(at, now time.Time) {
	if l.pacedWake != nil && l.pacedWakeAt.After(now) && !l.pacedWakeAt.After(at) {
		return
	}
	if l.pacedWake != nil {
		l.pacedWake.Stop()
	}
	l.pacedWake, l.pacedWakeAt = time.AfterFunc(at.Sub(now), l.wake), at
}

// paceLateRead paces key's source after its read r ended with res: a demand
// source whose read ran longer than the source deadline, and whose leg reads
// each answered whole or were skipped by the live-read backoff with at least
// one answering, waits latePaceGap after that end before its next read, or,
// once a poke has come, as long as that read ran (pokeAt), whichever is
// sooner; and never past the release lateReadRelease sets for a skipped read.
// It paces only when the lane serves this read's own result: beside a skip,
// keepLastGood may serve an earlier good one, whose freshness the gap was not
// cut for. Any other ended read clears the source's pacing: a failed read
// keeps the live-read backoff's path unchanged. Callers hold mu.
func (l *externalReadsLane) paceLateRead(s externalSource, res sourceResult, r *sourceRead) {
	delete(l.paced, s.key)
	took := res.EndedAt.Sub(res.StartedAt)
	if s.key.kind != sourceDemand || took <= r.deadline || res.Err != nil {
		return
	}
	release, ok := lateReadRelease(res, took)
	if !ok {
		return
	}
	// Beside a skip, keepLastGood may serve an earlier good result: pace only
	// when the lane serves this read's, so the gap's freshness bound holds.
	if served := l.results[s.key]; !served.EndedAt.Equal(res.EndedAt) {
		return
	}
	gap := latePaceGap(r.patrol, r.freshFor, r.deadline, took)
	if gap <= 0 {
		return
	}
	p := sourcePace{started: res.StartedAt, took: took, pokeAt: res.EndedAt.Add(min(took, gap)), notBefore: res.EndedAt.Add(gap)}
	if !release.IsZero() {
		p.notBefore = earlierTime(p.notBefore, release)
		p.pokeAt = earlierTime(p.pokeAt, release)
	}
	l.paced[s.key] = p
	if gcDebugEnabled() {
		fmt.Fprintf(l.stderr, "external reads: pacing late demand source %s: read took %s, next read not before %s (on a poke, %s)\n", beads.PhysicalStoreKey(s.key.store), took, p.notBefore.Format(time.RFC3339), p.pokeAt.Format(time.RFC3339)) //nolint:errcheck
	}
}

// lateReadRelease reports whether a late demand read may pace its source, and
// the latest time its next read may start: each of the leg's two live reads
// answered or was skipped by the live-read backoff (a skip ran nothing), and at
// least one answered; a failure of either leaves the backoff's path unchanged.
// release is zero, or, for a skipped read, its backoff window's end less where
// that read runs in the source (ReadyAll after RawOpen, about took), so the
// skipped read is tried again no later than it would be unpaced (within the
// lane's minimum wake gap): the two waits never stack.
func lateReadRelease(res sourceResult, took time.Duration) (release time.Time, ok bool) {
	answered := false
	for _, read := range []struct {
		err   error
		after time.Duration
	}{{res.Leg.RawOpenErr, 0}, {res.Leg.ReadyAllErr, took}} {
		if read.err == nil {
			answered = true
			continue
		}
		var skipped *demandLiveReadSkipped
		if !errors.As(read.err, &skipped) {
			return time.Time{}, false
		}
		if at := skipped.until.Add(-read.after); release.IsZero() || at.Before(release) {
			release = at
		}
	}
	return release, answered
}

func earlierTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

// latePaceGap is how long after a late read that took took ends its source's
// next timer or late-end read waits: max(patrol, took), cut so that the next
// read stays inside freshness. Zero or less paces nothing.
//
// Freshness invariant. A result that ended at E is served until E + freshFor
// (3 × patrol). The paced source's next read starts by E + gap + deadline: the
// lane sets a wake for E + gap, and a woken pass waits at most as long as the
// previous pass ran, which waits at most deadline for its reads; a pass already
// running at E + gap starts the read when its deadline passes. A poke only
// starts it sooner. That read ends by E + gap + deadline + D', D' its run
// time, so with gap ≤ freshFor − deadline − 2·took the next read may run up to
// twice as long as the late one, start one source deadline late, and still end
// while the result it replaces is fresh. Its late end is published after at
// most one woken pass's wait, p (no more than a source deadline; about the 2 s
// minimum wake gap unless another pass has just run), so the leg never goes
// stale across the gap while D' ≤ 2·took − p. At a
// 60 s patrol that leaves max(patrol, took) uncut for reads up to 55 s,
// shortens the gap for slower reads (50 s at 60 s, 30 s at 70 s), and paces
// none from 85 s: there freshness wins, and the reads run back to back as
// before.
//
// Visibility. A change written just after a paced read took its rows shows
// once the next read's result is published: within took + gap + deadline +
// D' + p of the write, which the cut bounds by freshFor − took + D' + p. That
// is 3 × patrol + p ≤ 3 × patrol + deadline when the next read runs as long as
// the late one, and 3 × patrol + took + deadline at the doubling edge
// (D' = 2·took). The worst-case visibility of a change on a paced source is
// therefore 3 × patrol + took + one source deadline. With no start or publish
// delay it is 2·took + gap. An unpaced source is as before.
func latePaceGap(patrol, freshFor, deadline, took time.Duration) time.Duration {
	return min(max(patrol, took), freshFor-deadline-externalReadsPaceDouble*took)
}

// readSource runs one read and stores its result, waking the lane when the
// pass that started it has already published.
func (l *externalReadsLane) readSource(s externalSource, r *sourceRead, ended chan<- struct{}) {
	defer l.wg.Done()
	p, err := guardedRead(s.read)
	res := sourceResult{StartedAt: r.started, EndedAt: l.now(), Err: err, sourcePayload: p}
	l.mu.Lock()
	l.results[s.key] = l.keepLastGood(s.key, res, r.freshFor)
	delete(l.inFlight, s.key)
	l.paceLateRead(s, res, r)
	late := r.late
	l.late = l.late || late
	l.mu.Unlock()
	ended <- struct{}{}
	if late {
		l.wake()
	}
}

// keepLastGood is the result a source's ended read res stores. A demand leg's
// read that failed outright, or that the live-read backoff skipped, stores the
// leg's last good result instead while that result is fresh, marked with the
// failure (FailedRead): a failure says nothing new about the leg's rows, so
// the pass serves its last good rows, as it does while a read is in flight,
// until they go stale on their own end time. The kept result holds both of the
// leg's reads from one earlier pass, so a fresh read of one kind beside a
// failed read of the other is not merged into it; with the backoff published,
// a failed read holds the other back anyway. A partial read answered, and
// replaces it like a good read. Callers hold mu.
func (l *externalReadsLane) keepLastGood(key sourceKey, res sourceResult, freshFor time.Duration) sourceResult {
	failure := res.demandFailure()
	if key.kind != sourceDemand || failure == nil {
		return res
	}
	prev, ok := l.results[key]
	if !ok || !prev.goodDemand() || res.EndedAt.Sub(prev.EndedAt) > freshFor {
		return res
	}
	prev.FailedRead = failure
	return prev
}

// demandFailure is a demand leg's result's outright failure: the source's own
// error, or a leg read's error that is not a partial result; nil when every
// read answered.
func (s sourceResult) demandFailure() error {
	if s.Err != nil {
		return &demandReadFailure{err: s.Err}
	}
	for i, err := range []error{s.Leg.RawOpenErr, s.Leg.ReadyAllErr} {
		if err != nil && !beads.IsPartialResult(err) {
			return &demandReadFailure{read: demandLiveReads[i], err: err}
		}
	}
	return nil
}

// goodDemand reports whether s is a demand leg's result whose every read
// answered whole: the pass serves it as complete.
func (s sourceResult) goodDemand() bool {
	return s.Err == nil && s.Leg.RawOpenErr == nil && s.Leg.ReadyAllErr == nil && s.Leg.ReadyGateErr == nil
}

// collect returns what a pass publishes for sources: each one's latest ended
// result, with InFlightSince when a newer read is still running, or
// errSourceTimeout for a source with no result whose read has outlived its
// budget. It marks the reads still in flight late and drops the results of
// sources no longer read.
func (l *externalReadsLane) collect(sources []externalSource) map[sourceKey]sourceResult {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.late = false
	out := make(map[sourceKey]sourceResult, len(sources))
	if !slices.ContainsFunc(sources, func(s externalSource) bool { return s.key.kind == sourceScaleCheck }) {
		l.servedScaleCheck, l.scaleCheckVoidBefore = servedScaleCheck{}, now
	}
	for _, s := range sources {
		res, ok := l.results[s.key]
		if s.key.kind == sourceScaleCheck {
			res, ok = l.scaleCheckOf(s.key, res, ok)
		}
		if r := l.inFlight[s.key]; r != nil {
			r.late = true
			switch {
			case ok:
				res.InFlightSince = r.started
			case now.Sub(r.started) >= s.budget:
				res, ok = sourceResult{StartedAt: r.started, EndedAt: now, Err: errSourceTimeout}, true
			}
		}
		if ok {
			out[s.key] = res
			if s.key.kind == sourceScaleCheck {
				l.servedScaleCheck = servedScaleCheck{cfg: s.key.cfg, result: res}
			}
		}
	}
	for key := range l.results {
		if _, keep := out[key]; !keep {
			delete(l.results, key)
		}
	}
	for key := range l.paced {
		if !slices.ContainsFunc(sources, func(s externalSource) bool { return s.key == key }) {
			delete(l.paced, key)
		}
	}
	return out
}

// servedScaleCheck is a scale_check result as published, and the config it
// was published for.
type servedScaleCheck struct {
	cfg    *config.City
	result sourceResult
}

// scaleCheckOf is what collect serves for the scale_check source key, given
// its own latest result res (ok when it has one). A run that started before
// the last pass without the source is void. With no result of its own, the
// source serves the result the last collect published for an older config,
// less the templates whose check changed (sameChecks), aged from its own
// end. Callers hold mu.
func (l *externalReadsLane) scaleCheckOf(key sourceKey, res sourceResult, ok bool) (sourceResult, bool) {
	if ok && res.StartedAt.Before(l.scaleCheckVoidBefore) {
		delete(l.results, key)
		ok = false
	}
	served := l.servedScaleCheck
	if ok || served.result.EndedAt.IsZero() {
		return res, ok
	}
	carried := served.result
	carried.InFlightSince = time.Time{}
	carried.ScaleCheck = carried.ScaleCheck.sameChecks(served.cfg, key.cfg)
	return carried, true
}

// sources lists what a pass reads: each lane-fed demand leg (RawOpen and
// ReadyAll), the city store's closed named-session index when an on_demand named session can consult it, and
// the custom scale_checks when the config has one, unless the city is
// suspended: legacy's demand pass returns before them, and the decide reads
// none while it is (POOL-001).
//
// On a split city every gate leg's ReadyAll is recorded gated: the lane-fed
// legs' as they are read, and each exact leg's from a Ready-only source of its
// own, since the pass reads an exact leg's other demand from its cache but
// cannot judge its rows without reading other stores. One gate serves the
// pass, so a blocker is read once however many legs it holds back.
func (l *externalReadsLane) sources(env externalReadsEnv) []externalSource {
	var out []externalSource
	add := func(key sourceKey, read func() (sourcePayload, error)) {
		out = append(out, externalSource{key: key, budget: l.sourceDeadline, read: read})
	}
	demandLegs := externalReadLegs(env, l.stderr)
	// Legacy's reads, whose live ones skip a leg that just failed them, as
	// legacy's tick does (demand_live_backoff.go): the skip is recorded as the
	// leg's failed read, which the pass serves as it serves the failure.
	reads := legacyDemandReads{backoff: demandLiveBackoffFor(env.CityPath), patrol: l.interval}
	gateLegs := crossStoreGateLegs(env.CityPath, env.Cfg, env.CityStore, env.RigStores, env.SuspendedRigPaths)
	var gate *readywork.LegGate
	if gateLegs != nil {
		gate = readywork.NewLegGate(gateLegs, beads.ReadyQuery{TierMode: beads.TierBoth})
	}
	recorded := make(map[sourceKey]bool, len(demandLegs))
	for _, leg := range demandLegs {
		own := crossStoreGateLeg(gateLegs, leg.store)
		recorded[keyOf(sourceDemand, leg.store)] = true
		add(keyOf(sourceDemand, leg.store), func() (sourcePayload, error) {
			var r legRecording
			r.RawOpen, r.RawOpenErr = guardedRead(func() ([]beads.Bead, error) { return reads.RawOpen(leg.store) })
			r.ReadyAll, r.ReadyAllErr = guardedRead(func() ([]beads.Bead, error) { return reads.ReadyAll(leg.store) })
			r.gateReady(gate, own)
			return sourcePayload{Leg: r}, nil
		})
	}
	for own, leg := range gateLegs {
		key := keyOf(sourceDemand, leg.Store)
		if _, exact := demandLegCache(leg.Store); !exact || recorded[key] {
			continue
		}
		recorded[key] = true
		add(key, func() (sourcePayload, error) {
			var r legRecording
			r.ReadyAll, r.ReadyAllErr = guardedRead(func() ([]beads.Bead, error) { return reads.ReadyAll(leg.Store) })
			r.gateReady(gate, own)
			return sourcePayload{Leg: r}, nil
		})
	}
	if env.CityStore != nil && env.Cfg != nil && slices.ContainsFunc(env.Cfg.NamedSessions, func(n config.NamedSession) bool { return n.Mode == "on_demand" }) {
		add(keyOf(sourceClosedNamed, env.CityStore), func() (sourcePayload, error) {
			idx, err := reads.ClosedNamedIndex(env.CityStore)
			return sourcePayload{ClosedNamed: idx}, err
		})
	}
	if env.Cfg != nil && !env.CitySuspended && slices.ContainsFunc(env.Cfg.Agents, func(a config.Agent) bool { return strings.TrimSpace(a.ScaleCheck) != "" }) {
		out = append(out, externalSource{key: sourceKey{kind: sourceScaleCheck, cfg: env.Cfg}, budget: l.scaleCheckBudget, read: func() (sourcePayload, error) {
			return sourcePayload{ScaleCheck: runCustomScaleChecks(env, l.runner, l.queryEnv, l.stderr)}, nil
		}})
	}
	return out
}

// guardedRead runs one read and turns a panic into the read's error, so one
// bad source is recorded as failed instead of killing the process from its
// goroutine (mc-zndi7.40).
func guardedRead[T any](read func() (T, error)) (v T, err error) {
	defer func() {
		if p := recover(); p != nil {
			var zero T
			v, err = zero, fmt.Errorf("external reads: read panicked: %v", p)
		}
	}()
	return read()
}

// externalReadLegs returns the lane-fed demand legs a pass reads, each once:
// the work census and the default-probe target stores. The routed-work legs
// need no set of their own: Plan(RoutedWork) is the census's work federation
// narrowed to the bindings, so every routed-work leg is a census leg. The
// session census reads the cache on every leg, so it has no lane-fed set. A
// leg set the topology refuses is skipped: the collectors report it partial
// themselves.
func externalReadLegs(env externalReadsEnv, stderr io.Writer) (demand []classStoreCandidate) {
	seen := make(map[beads.Store]bool)
	add := func(set string, legs []classStoreCandidate, err error) {
		if err != nil {
			fmt.Fprintf(stderr, "external reads: %s legs: %v\n", set, err) //nolint:errcheck
			return
		}
		for _, leg := range legs {
			key := demandLabelKey(leg.store)
			if leg.store == nil || seen[key] {
				continue
			}
			seen[key] = true
			if _, cacheFed := demandLegCache(leg.store); !cacheFed {
				demand = append(demand, leg)
			}
		}
	}
	legs, err := censusStoreCandidates(env.CityPath, env.Cfg, env.CityStore, env.RigStores, env.SuspendedRigPaths, censusRefBare)
	add("census", legs, err)
	probes := make([]classStoreCandidate, 0, len(env.ProbeStores))
	for _, store := range env.ProbeStores {
		probes = append(probes, classStoreCandidate{store: store})
	}
	add("default probe", probes, nil)
	return demand
}

// startSteps starts each due step on its own goroutine: one not already
// running, whose interval since its last run ended is up, and whose legs read
// fine in rec; or, when only is set, only that one unless it is running.
func (l *externalReadsLane) startSteps(ctx context.Context, env externalReadsEnv, rec *externalReadsRecording, only *laneStep) {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, step := range l.steps {
		due := only == nil && (step.last.IsZero() || now.Sub(step.last) >= step.every) && !rec.failing(step.legs)
		if step.running || (!due && step != only) {
			continue
		}
		step.running = true
		l.wg.Add(1)
		go l.runStep(ctx, env, step)
	}
}

// runStep runs step once under the step deadline. A panic is reported and
// counts as a run, so a broken step is not retried every pass.
func (l *externalReadsLane) runStep(ctx context.Context, env externalReadsEnv, step *laneStep) {
	defer l.wg.Done()
	stepCtx, cancel := context.WithTimeout(ctx, externalReadsStepDeadline)
	defer cancel()
	if _, err := guardedRead(func() (struct{}, error) { step.run(stepCtx, env); return struct{}{}, nil }); err != nil {
		fmt.Fprintf(l.stderr, "external reads: step %s: %v\n", step.name, err) //nolint:errcheck
	}
	l.mu.Lock()
	step.running, step.last = false, l.now()
	l.mu.Unlock()
}

// demandRepairs is the demand repairs step: legacy's repair sequence, then
// one control.dispatcher_scope_gap event per scope gap the run found.
//
// Each half runs on the reads it needs. The step is gated on the demand legs'
// open Lists alone (sourceDemandOpen), which is all the routed half reads;
// the assigned half, which also reads their Ready, runs only when no demand
// leg's read is failing in the latest recording. So a leg whose Ready keeps
// failing leaves the routed half's repairs running.
//
// A lane-fed leg's open List and Ready come from the recording when it holds
// a good read of them that is fresh and started after this step's last run
// ended, so the step sees that run's writes (laneRecordedReads). Any other
// live read goes through the city's live-read backoff, as the lane's sources
// do (sources), so a store whose read just failed, here or in a source, is
// not read again inside its window, and a failure here holds the sources'
// reads of that store too. A lane-fed leg's Ready the recording cannot serve
// is not read live: the assigned collection reads that leg partial.
func (l *externalReadsLane) demandRepairs(ctx context.Context, env externalReadsEnv) {
	rec, now := l.recording(), l.now()
	var after time.Time
	if ended := l.repairsEnded.Load(); ended != nil {
		after = *ended
	}
	reads := legacyDemandReads{
		backoff: demandLiveBackoffFor(env.CityPath), patrol: l.interval,
		lane: &laneRecordedReads{rec: rec, now: now, after: after},
	}
	gaps := runBackstopDemandRepairs(ctx, env, reads, !rec.failing(sourceDemand), l.stderr)
	ended := l.now()
	l.repairsEnded.Store(&ended)
	emitControlDispatcherScopeGapEvents(l.events, env.CityName, gaps, ended)
}

// runBackstopDemandRepairs is legacy's demand-pass repair sequence
// (buildDesiredStateWithSessionBeadsAt), collections included, in legacy
// order: each collection is read right before the repairs over it (live, or
// with the lane's reads from a recording taken since the step's last run), so
// the unassigned collection sees the assigned repairs' writes, and the work
// dir repair runs before the stamp that must get the last word. It stops
// between the halves once ctx ends (shutdown or the step deadline), and
// returns the control dispatcher scope gaps it found. Both collections read
// through reads; nil is legacy's reads, unchanged.
//
// The two collections read the same stores' open Lists. When the assigned
// repairs write nothing, the steady state, the routed collection takes the
// assigned collection's good open Lists of this run (rawOpenRunReads) instead
// of reading them again; after any write, as each repair counts its own, it
// reads them all live.
//
// The assigned half (its collection and its three repairs) runs only when
// assignedHalf is set. The routed half always runs; with no assigned half it
// made no writes, so it reads as it does after an assigned half that wrote
// nothing.
func runBackstopDemandRepairs(ctx context.Context, env externalReadsEnv, reads demandReads, assignedHalf bool, stderr io.Writer) []ControlDispatcherScopeGap {
	cfg := env.Cfg
	assignedReads, routedReads := rawOpenRunReads(reads)
	writes := 0
	if assignedHalf {
		assigned, assignedStores, _, _, _ := collectAssignedWorkBeadsWithStores(env.CityPath, cfg, env.CityStore, env.RigStores, env.SuspendedRigPaths, env.Sessions, newReadyDemandCacheWithReads(assignedReads))
		writes += repairPoolSlotWorkDirClobber(cfg, assigned, assignedStores, stderr)
		writes += stampRunSessionIdentity(cfg, assigned, assignedStores, env.Sessions, stderr)
		writes += canonicalizeLegacyBoundAssignedWork(cfg, assigned, assignedStores, env.Sessions, stderr)
	}
	if ctx.Err() != nil {
		return nil
	}
	routed, routedStores, routedRefs, _ := collectOpenUnassignedRoutedWork(env.CityPath, cfg, env.CityStore, env.RigStores, env.SuspendedRigPaths, stderr, nil, routedReads(writes))
	repairPoolSlotWorkDirClobber(cfg, routed, routedStores, stderr)
	canonicalizeLegacyBoundUnassignedRoutedWork(cfg, routed, routedStores, stderr)
	collapseSlotSuffixedRoutedWork(cfg, routed, routedStores, stderr)
	return repairControlDispatcherRoutesForStoreScope(env.CityPath, cfg, routed, routedStores, routedRefs, stderr)
}
