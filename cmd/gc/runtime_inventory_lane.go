package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"reflect"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gastownhall/gascity/internal/clock"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/runtime"
)

// The runtime inventory lane owns fleet runtime listing at patrol cadence and
// publishes the observation cache (runtime_observation_cache.go). It is the
// orders lane's shape (orders_lane.go): its own goroutine, safeTick around
// each pass, a backstop timer reset at the end of every pass, the same duty
// cycle for wakes, stopped by run()'s context and joined before shutdown.
//
// Each pass:
//
//  1. reads the provider under serviceStateMu, and bumps ProviderGen when a
//     reload swapped it;
//  2. lists every leaf backend exactly once, single-flight and bounded, and
//     rebuilds the merged result ListRunning("") would have returned from
//     the same answers;
//  3. classifies each backend's listing (complete, unattested, partial,
//     failed);
//  4. enriches names on backends that offer a batched inventory, in one
//     bounded call per backend;
//  5. reads runtime identity env (v5 O3): new incarnations first, then
//     failed reads, then the least recently read names,
//     inventoryAttributionBudget reads per patrol interval, through
//     GetAllEnvironment where the backend batches it and GetMeta per key on
//     local sidecar backends (acp, subprocess); other backends are not read;
//  6. probes agent-process liveness every pass under each live pane, with
//     the runtime's own GT_PROCESS_NAMES, within the enrichment bound;
//  7. publishes the snapshot, then reports health and traces;
//  8. pokes the reconciler for every name the pass proved gone, and detects
//     on_death edges for the worker (runtime_inventory_ondeath.go).
//
// A pass whose listing timed out, was still in flight or panicked publishes
// a failed outcome for every backend (named through Backends(), without
// listing): facts stay as they were and age out, health keeps moving toward
// unhealthy, and the failed merged error makes FreshSnapshot refuse the
// pass at once.
//
// Its legacy consumers are on_death (runtime_inventory_ondeath.go) and the
// runtime reapers (runtime_inventory_view.go): for the reapers the lane only
// nominates and filters candidates, and every Stop and close still follows
// their own fresh confirmation.
type runtimeInventoryLane struct {
	cache     *ObservationCache
	clock     clock.Clock
	interval  time.Duration
	stderr    io.Writer
	logPrefix string

	// wakeCh carries wake requests; buffered 1 so a burst is one pass.
	wakeCh chan struct{}

	// listing is set while a listing call is outstanding, and attributing
	// while an identity env read is (listMu). A pass that finds listing set
	// publishes a failed listing, and the late result is dropped; one that
	// finds attributing set reads no identity.
	listMu      sync.Mutex
	listing     bool
	attributing bool
	// rechecking is set while an on_death re-check listing is outstanding.
	rechecking bool

	// Pass state, owned by whichever pass holds passMu.
	passMu       sync.Mutex
	seq          uint64
	providerGen  uint64
	lastProvider runtime.Provider
	identity     map[string]inventoryIdentity
	// envWindowAt starts the current patrol interval's env-read budget;
	// envWindowReads counts the reads made in it, and envWindowRefreshes
	// those that re-read a name's current incarnation.
	envWindowAt        time.Time
	envWindowReads     int
	envWindowRefreshes int
	lastSignature      string
	alerted            map[string]time.Time
	// captureSweptCfg is the config the last finished program-capture
	// disarm sweep ran under (healProgramCaptures): one finished sweep per
	// config load. captureSweep paces the sweeps of one that has not
	// finished.
	captureSweptCfg *config.City
	captureSweep    captureSweepRetry
	// poolDeathPrev holds the on_death handler names listed and not yet
	// proven gone (detectPoolDeathEdges).
	poolDeathPrev map[string]poolDeathSighting

	// onDeath queues on_death hooks for the worker and holds their names
	// against restarts.
	onDeath *onDeathGate
	// unattestedNoticed records the backends whose unattested listing of a
	// handler name stderr was told about.
	unattestedNoticed map[string]bool

	statusMu sync.Mutex
	status   inventoryLaneStatus

	// passHook, when set, sees every committed pass: the snapshots before and
	// after it. The v2 runtime installs its router here (setPassHook).
	passHook atomic.Pointer[func(prev, next *ObservationSnapshot)]

	cadencePasses atomic.Int64
	wakePasses    atomic.Int64
}

// setPassHook installs fn as the per-pass hook; nil removes it. Safe on a nil
// lane.
func (l *runtimeInventoryLane) setPassHook(fn func(prev, next *ObservationSnapshot)) {
	if l == nil {
		return
	}
	if fn == nil {
		l.passHook.Store(nil)
		return
	}
	l.passHook.Store(&fn)
}

const (
	inventoryLaneSafeTickTrigger                  = "inventory-lane"
	inventoryLaneTraceTrigger    TraceTickTrigger = "inventory"

	inventoryLaneReasonCadence = "cadence"
	inventoryLaneReasonWake    = "wake"
	inventoryLaneReasonPrime   = "prime"

	// inventoryListingBound caps one listing. It is strictly above the tmux
	// subprocess timeout (30s), so a stalled tmux fails inside its own call
	// and the other backends' answers still publish; the bound only catches
	// a backend with no timeout of its own.
	inventoryListingBound = 35 * time.Second
	// inventoryEnrichBound caps the batched inventory reads and the process
	// probes of one pass together, so the worst-case pass (listing, this
	// bound and the identity reads' bound) stays within maxAge.
	inventoryEnrichBound = 10 * time.Second
	// inventoryAttributionBound caps the identity env reads of one pass. A
	// read still outstanding at the bound is abandoned, and the names left
	// unread wait for a later pass.
	inventoryAttributionBound = 5 * time.Second
	// inventoryMinWakeGap spaces wake-triggered passes at least this far
	// apart, capping a provider event storm.
	inventoryMinWakeGap = time.Second
	// inventoryAttributionBudget caps identity env reads per patrol
	// interval (v5 O3): after a restart with 150 sessions, every identity is
	// read within three intervals.
	inventoryAttributionBudget = 64
	// inventoryRefreshBudget caps the reads of an interval that refresh a
	// name's current incarnation, so a steady state leaves half the budget
	// to new incarnations seen by wake passes.
	inventoryRefreshBudget = inventoryAttributionBudget / 2
	// inventoryTraceHeartbeatPasses records a quiet pass this often.
	inventoryTraceHeartbeatPasses = 20
	// inventoryUnhealthyRealert repeats an unhealthy backend's alert.
	inventoryUnhealthyRealert = 15 * time.Minute
)

// Pass results, for the tick record and the pass trace.
const (
	inventoryResultPublished = "published"
	inventoryResultInFlight  = "in_flight"
	inventoryResultTimeout   = "listing_timeout"
	inventoryResultPanicked  = "listing_panicked"
	inventoryResultCanceled  = "canceled"
)

// inventoryLaneStatus is the last pass, for the tick record (statusMu).
type inventoryLaneStatus struct {
	at       time.Time
	reason   string
	ran      bool
	seq      uint64
	result   string
	duration time.Duration
	v2Fields map[string]any // v2PassFields; never mutated
}

// inventoryIdentity is the last identity read of one name's incarnation.
type inventoryIdentity struct {
	incarnation string
	id          runtimeIdentity
}

// inventoryBackend is one leaf backend's listing. confirmedDead is a
// server-absent listing whose server the backend confirmed dead right after.
// attested is the listing's attestation, read around it
// (runtime.ListInventoryWithAttestation). inventory is the batched
// inventory the listing carried (runtime.InventoryLister), nil when the
// leaf's inventory is read separately or not at all.
type inventoryBackend struct {
	label         string
	provider      runtime.Provider
	names         []string
	err           error
	confirmedDead bool
	attested      bool
	inventory     map[string]runtime.InventoryEntry
}

// inventoryListing is one listing of every leaf backend, with the merged
// result the provider's own ListRunning("") would have returned.
type inventoryListing struct {
	leaves      []inventoryBackend
	mergedNames []string
	mergedErr   error
	panicked    string
}

func newRuntimeInventoryLane(interval time.Duration, stderr io.Writer, logPrefix string) *runtimeInventoryLane {
	clk := clock.Real{}
	return &runtimeInventoryLane{
		cache:     NewObservationCache(clk, 2*interval, newInventoryEpoch()),
		clock:     clk,
		interval:  interval,
		stderr:    stderr,
		logPrefix: logPrefix,
		wakeCh:    make(chan struct{}, 1),
		identity:  make(map[string]inventoryIdentity),
		alerted:   make(map[string]time.Time),
		onDeath:   newOnDeathGate(),

		unattestedNoticed: make(map[string]bool),
	}
}

// newInventoryEpoch returns a random 128-bit epoch for one lane start.
func newInventoryEpoch() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return hex.EncodeToString(b[:])
}

// initRuntimeInventoryLane creates this runtime's lane. With no provider or
// no bead store there is no lane, and cr.inventoryLane stays nil.
func (cr *CityRuntime) initRuntimeInventoryLane() *runtimeInventoryLane {
	cfg, sp := cr.serviceProviderSnapshot()
	if sp == nil || cfg == nil || cr.cityBeadStore() == nil {
		return nil
	}
	cr.inventoryLane = newRuntimeInventoryLane(cfg.Daemon.PatrolIntervalDuration(), cr.stderr, cr.logPrefix)
	return cr.inventoryLane
}

// wake asks the lane for a pass. Non-blocking, and safe on a nil lane.
func (l *runtimeInventoryLane) wake() {
	if l == nil {
		return
	}
	select {
	case l.wakeCh <- struct{}{}:
	default:
	}
}

// v2PassFields are the v2 pass record's view of the lane's last pass: its
// process probes and identity env reads, and the reads still owed (C2d).
func (l *runtimeInventoryLane) v2PassFields() map[string]any {
	return l.statusSnapshot().v2Fields
}

// statusSnapshot returns the last pass's status.
func (l *runtimeInventoryLane) statusSnapshot() inventoryLaneStatus {
	l.statusMu.Lock()
	defer l.statusMu.Unlock()
	return l.status
}

// primeNow runs one pass synchronously, before startup reconciliation.
func (cr *CityRuntime) primeNow(ctx context.Context) {
	cr.safeTick(func() {
		cr.runInventoryPass(ctx, inventoryLaneReasonPrime)
	}, inventoryLaneSafeTickTrigger)
}

// startRuntimeInventoryLane starts the lane goroutine and its on_death worker
// and returns a channel closed when both exit. The lane is paced like the
// orders lane (startPacedLane): a backstop timer one patrol interval after
// each pass ends, and wakes that wait out the duty cycle, so passes never run
// back to back.
func (cr *CityRuntime) startRuntimeInventoryLane(ctx context.Context) <-chan struct{} {
	lane := cr.inventoryLane
	workerDone := cr.startOnDeathWorker(ctx, lane)
	laneDone := startPacedLane(ctx, lane.interval, inventoryMinWakeGap, lane.wakeCh, func(wake bool) {
		reason := inventoryLaneReasonCadence
		if wake {
			reason = inventoryLaneReasonWake
			lane.wakePasses.Add(1)
		} else {
			lane.cadencePasses.Add(1)
		}
		cr.safeTick(func() {
			cr.runInventoryPass(ctx, reason)
		}, inventoryLaneSafeTickTrigger)
	})
	done := make(chan struct{})
	go func() {
		<-laneDone
		<-workerDone
		close(done)
	}()
	return done
}

// runRuntimeInventoryLane starts the lane goroutine under a child of ctx and
// returns its stop: cancel the lane, then wait for its goroutines, so a pass
// or an on_death hook in progress finishes before the caller (run()'s
// shutdown) goes on.
func (cr *CityRuntime) runRuntimeInventoryLane(ctx context.Context) (stop func()) {
	laneCtx, cancel := context.WithCancel(ctx)
	done := cr.startRuntimeInventoryLane(laneCtx)
	return func() {
		cancel()
		<-done
	}
}

// runInventoryPass is one lane pass.
func (cr *CityRuntime) runInventoryPass(ctx context.Context, reason string) {
	lane := cr.inventoryLane
	if lane == nil || ctx.Err() != nil {
		return
	}
	lane.passMu.Lock()
	defer lane.passMu.Unlock()

	cfg, sp := cr.serviceProviderSnapshot()
	if sp == nil {
		return
	}
	lane.seq++
	if !sameInventoryProvider(sp, lane.lastProvider) {
		lane.lastProvider = sp
		lane.providerGen++
	}
	report := inventoryPassReport{seq: lane.seq, providerGen: lane.providerGen, reason: reason, epoch: lane.cache.epoch}

	started := lane.clock.Now()
	listing, result := lane.listBounded(ctx, sp)
	report.result = result
	report.listing = lane.clock.Now().Sub(started)
	switch result {
	case inventoryResultPublished:
		lane.publish(ctx, listing, started, probeConcurrency(cfg), &report)
	case inventoryResultCanceled:
	default:
		if result == inventoryResultPanicked {
			fmt.Fprintf(lane.stderr, "%s: runtime inventory listing panicked: %s\n", lane.logPrefix, listing.panicked) //nolint:errcheck // best-effort stderr
		}
		lane.publishListingFailure(sp, started, result, &report)
	}
	if report.snapshot != nil {
		cr.detectPoolDeaths(lane, &report)
	}
	if result == inventoryResultPublished {
		cr.healProgramCaptures(lane, cfg, sp, &report)
	}
	finished := lane.clock.Now()
	report.duration = finished.Sub(started)

	lane.statusMu.Lock()
	lane.status = inventoryLaneStatus{at: finished, reason: reason, ran: true, seq: report.seq, result: result, duration: report.duration, v2Fields: map[string]any{
		"process_probe_ms": report.processProbe.Milliseconds(), "process_probes": report.processProbes,
		"activity_read_ms": report.activityRead.Milliseconds(), "activity_reads": report.activityReads,
		"content_read_ms": report.contentRead.Milliseconds(), "content_reads": report.contentReads,
		"env_reads": report.envReads, "env_read_backlog": report.envBacklog,
	}}
	lane.statusMu.Unlock()

	if lane.traceDue(&report) {
		cr.traceInventoryPass(cfg, &report)
	}
}

// probeConcurrency is the process probes' concurrency for cfg.
func probeConcurrency(cfg *config.City) int {
	if cfg == nil {
		return (&config.DaemonConfig{}).ProbeConcurrencyOrDefault()
	}
	return cfg.Daemon.ProbeConcurrencyOrDefault()
}

// publish classifies, enriches, reads identity for and probes one listing,
// and publishes it.
func (l *runtimeInventoryLane) publish(ctx context.Context, listing inventoryListing, started time.Time, concurrency int, report *inventoryPassReport) {
	backends := make([]BackendPass, len(listing.leaves))
	for i, leaf := range listing.leaves {
		backends[i] = classifyInventoryBackend(leaf)
	}

	// The batched inventory reads and the process probes share one bound,
	// less the content reads' reserved share.
	want, turns := l.cache.contentWanted(), l.cache.turnsWanted()
	reserve := contentReserve(want, turns)
	enrichCtx, cancel := context.WithTimeout(ctx, inventoryEnrichBound-reserve)
	defer cancel()
	phase := l.clock.Now()
	attrs, hosts, programs, enrichErrs := l.enrich(enrichCtx, listing.leaves, backends)
	report.enrich = l.clock.Now().Sub(phase)
	report.enrichErrors = enrichErrs
	report.programs = programs

	phase = l.clock.Now()
	report.envReads, report.envBacklog = l.readIdentities(ctx, attrs, hosts)
	report.envRead = l.clock.Now().Sub(phase)

	phase = l.clock.Now()
	report.processProbes = probeProcesses(enrichCtx, attrs, hosts, concurrency)
	report.processProbe = l.clock.Now().Sub(phase)

	readSidecarRestartMarkers(enrichCtx, attrs, hosts, concurrency)

	phase = l.clock.Now()
	report.activityReads = readActivities(enrichCtx, attrs, hosts, concurrency)
	report.activityRead = l.clock.Now().Sub(phase)
	phase = l.clock.Now()
	contentCtx, cancelContent := context.WithTimeout(ctx, reserve+remaining(enrichCtx))
	report.contentReads = readContents(contentCtx, attrs, hosts, want, turns, concurrency)
	cancelContent()
	report.contentRead = l.clock.Now().Sub(phase)

	pass := InventoryPass{
		Epoch:       l.cache.epoch,
		Seq:         l.seq,
		ProviderGen: l.providerGen,
		StartedAt:   started,
		FinishedAt:  l.clock.Now(),
		MergedNames: listing.mergedNames,
		MergedErr:   listing.mergedErr,
		Backends:    backends,
	}
	l.commit(pass, attrs, report)
}

// publishListingFailure publishes a pass whose listing produced no answer:
// every backend failed with the same error, so no fact moves, health keeps
// counting toward unhealthy, and FreshSnapshot refuses the pass.
func (l *runtimeInventoryLane) publishListingFailure(sp runtime.Provider, started time.Time, result string, report *inventoryPassReport) {
	err := fmt.Errorf("runtime inventory listing %s", result)
	leaves := inventoryLeaves(sp, "")
	backends := make([]BackendPass, len(leaves))
	for i, leaf := range leaves {
		// No listing answered, so none can be read as proof of absence: the
		// attestation here only tells health an unattested backend from a
		// failing one.
		leaf.err, leaf.attested = err, runtime.ListRunningAttested(leaf.provider)
		backends[i] = classifyInventoryBackend(leaf)
	}
	pass := InventoryPass{
		Epoch:       l.cache.epoch,
		Seq:         l.seq,
		ProviderGen: l.providerGen,
		StartedAt:   started,
		FinishedAt:  l.clock.Now(),
		MergedErr:   err,
		Backends:    backends,
	}
	l.commit(pass, nil, report)
}

// commit publishes one pass, prunes identity reads to the names it listed,
// and reports health. A name its backend failed to list keeps an
// incarnation-keyed read, which a relisting re-checks; a read with no
// incarnation (a sidecar backend) cannot be re-checked and is dropped, so a
// reused name never inherits a previous runtime's identity.
func (l *runtimeInventoryLane) commit(pass InventoryPass, attrs map[string]InventoryAttrs, report *inventoryPassReport) {
	before := l.cache.Snapshot()
	report.flips = l.cache.PublishInventory(pass, attrs)
	snap := l.cache.Snapshot()
	report.attrs = attrs
	report.gone = inventoryGone(before, snap)
	listed, failed := pass.listedOn(), make(map[string]bool)
	for _, b := range pass.Backends {
		failed[b.Label] = b.Outcome == OutcomeFailed
	}
	for name, got := range l.identity {
		if _, ok := listed[name]; ok {
			continue
		}
		if obs, ok := snap.ByName[name]; ok && failed[obs.Backend] && got.incarnation != "" {
			continue
		}
		delete(l.identity, name)
	}
	report.snapshot = snap
	report.alerts = l.updateHealth(snap.Health, pass.FinishedAt)
	if hook := l.passHook.Load(); hook != nil {
		(*hook)(before, snap)
	}
}

// inventoryGone returns, in name order, the names next proves gone that
// prev showed listed.
func inventoryGone(prev, next *ObservationSnapshot) []string {
	var gone []string
	for name, obs := range next.ByName {
		if obs.Listed.Value == ObsNo && prev.ByName[name].Listed.Value == ObsYes {
			gone = append(gone, name)
		}
	}
	sort.Strings(gone)
	return gone
}

// listBounded runs one listing, single-flight and bounded. A listing still
// outstanding from an earlier pass makes this pass in-flight; a listing that
// outlives the bound is abandoned, and its late result is dropped.
func (l *runtimeInventoryLane) listBounded(ctx context.Context, sp runtime.Provider) (inventoryListing, string) {
	l.listMu.Lock()
	if l.listing {
		l.listMu.Unlock()
		return inventoryListing{}, inventoryResultInFlight
	}
	l.listing = true
	l.listMu.Unlock()

	done := make(chan inventoryListing, 1)
	go func() {
		var res inventoryListing
		defer func() {
			if r := recover(); r != nil {
				res = inventoryListing{panicked: fmt.Sprintf("%v\n%s", r, debug.Stack())}
			}
			l.listMu.Lock()
			l.listing = false
			l.listMu.Unlock()
			done <- res
		}()
		res = listInventoryBackends(sp, "")
	}()

	timer := time.NewTimer(inventoryListingBound)
	defer timer.Stop()
	select {
	case res := <-done:
		if res.panicked != "" {
			return res, inventoryResultPanicked
		}
		return res, inventoryResultPublished
	case <-timer.C:
		return inventoryListing{}, inventoryResultTimeout
	case <-ctx.Done():
		return inventoryListing{}, inventoryResultCanceled
	}
}

// listInventoryBackends lists every leaf backend of sp exactly once and
// rebuilds the merged result sp.ListRunning("") returns. A composite is
// walked through runtime.BackendsProvider, which names backends without
// listing them; its merged result is runtime.MergeBackendListings over its
// backends' results, which is how auto and hybrid compute ListRunning.
// Nested leaves are labeled by path ("default/local").
func listInventoryBackends(sp runtime.Provider, label string) inventoryListing {
	composite, ok := sp.(runtime.BackendsProvider)
	if !ok {
		names, inventory, attested, err := runtime.ListInventoryWithAttestation(sp, "")
		// Asked right after the failing listing, and kept for this pass only.
		dead := false
		if confirmer, ok := sp.(runtime.ServerDeathConfirmer); ok && runtime.IsRuntimeServerAbsent(err) {
			dead = confirmer.ServerConfirmedDead()
		}
		return inventoryListing{
			leaves:      []inventoryBackend{{label: label, provider: sp, names: names, err: err, confirmedDead: dead, attested: attested, inventory: inventory}},
			mergedNames: names,
			mergedErr:   err,
		}
	}
	var out inventoryListing
	var listings []runtime.BackendListing
	for _, b := range composite.Backends() {
		child := listInventoryBackends(b.Provider, joinInventoryLabel(label, b.Label))
		out.leaves = append(out.leaves, child.leaves...)
		listings = append(listings, runtime.BackendListing{Label: b.Label, Provider: b.Provider, Names: child.mergedNames, Err: child.mergedErr})
	}
	out.mergedNames, out.mergedErr = runtime.MergeBackendListings(listings)
	return out
}

// inventoryLeaves names every leaf backend of sp, with its label, without
// listing anything.
func inventoryLeaves(sp runtime.Provider, label string) []inventoryBackend {
	composite, ok := sp.(runtime.BackendsProvider)
	if !ok {
		return []inventoryBackend{{label: label, provider: sp}}
	}
	var leaves []inventoryBackend
	for _, b := range composite.Backends() {
		leaves = append(leaves, inventoryLeaves(b.Provider, joinInventoryLabel(label, b.Label))...)
	}
	return leaves
}

func joinInventoryLabel(parent, label string) string {
	if parent == "" {
		return label
	}
	return parent + "/" + label
}

// classifyInventoryBackend applies the partial-list rule to one backend.
func classifyInventoryBackend(leaf inventoryBackend) BackendPass {
	b := BackendPass{
		Label:    leaf.label,
		Attested: leaf.attested,
		Names:    leaf.names,
		Err:      leaf.err,
	}
	switch {
	case leaf.err == nil && b.Attested:
		b.Outcome = OutcomeComplete
	case leaf.err == nil:
		b.Outcome = OutcomeUnattested
	case runtime.IsPartialListError(leaf.err):
		b.Outcome = OutcomePartial
		b.ServerAbsent = runtime.IsRuntimeServerAbsent(leaf.err)
		b.ConfirmedDead = b.ServerAbsent && leaf.confirmedDead
	default:
		b.Outcome = OutcomeFailed
	}
	return b
}

// enrich reads the batched inventory of every backend that offers one
// (runtime.InventoryFor, so a gated-off inventory is none), in one call per
// backend under ctx's bound, or takes the one its listing already carried
// (runtime.InventoryLister), with no second read. A name belongs to the
// first backend that listed it. Names on a backend without an inventory get
// empty attrs, which record their enrichment facts as unsupported; names
// whose backend's inventory failed, or that the inventory omits, get none
// and keep theirs. A batched agent-process fact is kept for probeProcesses,
// which answers from it only the names it would probe; a batched identity is
// kept only on a leaf whose identity is readable (readIdentities). hosts
// maps each enriched name to its backend, for the identity read and the
// process probe; programs holds each enriched name's program-status
// reading, for program-capture heal.
func (l *runtimeInventoryLane) enrich(ctx context.Context, leaves []inventoryBackend, backends []BackendPass) (attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider, programs map[string]runtime.ProgramStatus, errs []string) {
	attrs = make(map[string]InventoryAttrs)
	hosts = make(map[string]runtime.Provider)
	programs = make(map[string]runtime.ProgramStatus)
	claimed := make(map[string]bool)
	for i, leaf := range leaves {
		if backends[i].Outcome == OutcomeFailed {
			continue
		}
		var mine []string
		for _, name := range leaf.names {
			if !claimed[name] {
				claimed[name] = true
				mine = append(mine, name)
			}
		}
		if len(mine) == 0 {
			continue
		}
		entries := leaf.inventory
		if entries == nil {
			inv, ok := runtime.InventoryFor(leaf.provider)
			if !ok {
				for _, name := range mine {
					attrs[name] = InventoryAttrs{}
					hosts[name] = leaf.provider
				}
				continue
			}
			var err error
			if entries, err = inv.RuntimeInventory(ctx); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", inventoryLabelForTrace(leaf.label), err))
				continue
			}
		}
		readable := identityReadable(leaf.provider)
		reportsAttach := leaf.provider.Capabilities().CanReportAttachment
		for _, name := range mine {
			e, ok := entries[name]
			if !ok {
				continue
			}
			a := InventoryAttrs{
				Incarnation:      e.Incarnation,
				DeadKnown:        e.DeadKnown,
				AllPanesDead:     e.AllPanesDead,
				AttachedKnown:    e.AttachedKnown,
				Attached:         e.Attached,
				AttachUnread:     !e.AttachedKnown && reportsAttach,
				ActivityKnown:    e.ActivityKnown,
				LastActivity:     e.LastActivity,
				RestartRequested: e.RestartRequested,

				batchedProcessKnown: e.ProcessKnown,
				batchedProcessAlive: e.ProcessAlive,
			}
			if e.IdentityKnown && e.Incarnation != "" && readable {
				a.Identity = identityOfEnv(e.Identity)
			}
			attrs[name] = a
			hosts[name] = leaf.provider
			programs[name] = e.Program
		}
	}
	return attrs, hosts, programs, errs
}

// readIdentities fills the identity of every enriched name on a backend
// whose identity can be read (identityReadable) from the lane's identity
// reads (v5 O3). It reads new incarnations first, then failed reads of the
// current incarnation, then the least recently read, within the patrol
// interval's inventoryAttributionBudget (refreshes within
// inventoryRefreshBudget) and inventoryAttributionBound. A read error leaves
// the name's identity unknown; a name not read this pass keeps its current
// incarnation's last read (commit prunes the reads of unlisted names). The
// reapers' owner fact is derived from the same read, and only where it was
// always set: an incarnation on a backend with a batched environment read.
// A Known identity the batched inventory carried for the name's
// incarnation (enrich) is taken as that incarnation's read, with no read
// and no share of either budget.
// It returns the reads made and the names left without a good read.
func (l *runtimeInventoryLane) readIdentities(ctx context.Context, attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider) (reads, backlog int) {
	ctx, cancel := context.WithTimeout(ctx, inventoryAttributionBound)
	defer cancel()
	if now := l.clock.Now(); l.envWindowAt.IsZero() || now.Sub(l.envWindowAt) >= l.interval {
		l.envWindowAt, l.envWindowReads, l.envWindowRefreshes = now, 0, 0
	}
	// rank orders the reads: a new incarnation (0), a failed read of the
	// current one (1), then a refresh (2).
	rank := func(name string) int {
		got, ok := l.identity[name]
		switch {
		case !ok || got.incarnation != attrs[name].Incarnation:
			return 0
		case !got.id.Known:
			return 1
		}
		return 2
	}
	names := make([]string, 0, len(hosts))
	var toRead []string
	for name, host := range hosts {
		if !identityReadable(host) {
			continue
		}
		names = append(names, name)
		if a := attrs[name]; a.Identity.Known {
			id := a.Identity
			id.ReadAt = l.clock.Now()
			l.identity[name] = inventoryIdentity{incarnation: a.Incarnation, id: id}
			continue
		}
		toRead = append(toRead, name)
	}
	sort.Slice(toRead, func(i, j int) bool {
		a, b := toRead[i], toRead[j]
		if ra, rb := rank(a), rank(b); ra != rb {
			return ra < rb
		}
		if ra, rb := l.identity[a].id.ReadAt, l.identity[b].id.ReadAt; !ra.Equal(rb) {
			return ra.Before(rb)
		}
		return a < b
	})
	for _, name := range toRead {
		refresh := rank(name) == 2
		if l.envWindowReads >= inventoryAttributionBudget || (refresh && l.envWindowRefreshes >= inventoryRefreshBudget) || ctx.Err() != nil {
			break
		}
		id, ok := l.readIdentityBounded(ctx, hosts[name], name)
		if !ok {
			break
		}
		reads++
		l.envWindowReads++
		if refresh {
			l.envWindowRefreshes++
		}
		l.identity[name] = inventoryIdentity{incarnation: attrs[name].Incarnation, id: id}
	}
	for _, name := range names {
		if rank(name) < 2 {
			backlog++
		}
		got, ok := l.identity[name]
		if !ok || got.incarnation != attrs[name].Incarnation {
			continue
		}
		a := attrs[name]
		a.Identity = got.id
		if _, batch := hosts[name].(runtime.EnvironmentBatchProvider); batch && a.Incarnation != "" && got.id.Known {
			a.OwnerState = OwnerNone
			if got.id.SessionID != "" {
				a.OwnerState, a.OwnerID, a.InstanceToken = OwnerSession, got.id.SessionID, got.id.Token
			}
		}
		attrs[name] = a
	}
	return reads, backlog
}

// identityReadable reports whether leaf's identity env is cheap to read in
// one answer: a batched environment read (tmux), one fresh identity read
// (runtime.IdentityObserver: a v2-ready exec pack, whose protocol seeds
// identity before it reports the name, v5 X3), or a local sidecar (acp,
// subprocess). Other leaves' GetMeta reaches a pod, a host or a script, so
// their identity is never read, and stays unknown. A composite
// ([runtime.Router]) is never a leaf: it forwards the batched read to a leaf
// it routes to, so it is not identity-readable itself. A caller that reads
// identity through GetMeta asks metaIdentityReadable instead.
func identityReadable(leaf runtime.Provider) bool {
	if metaIdentityReadable(leaf) {
		return true
	}
	if _, ok := leaf.(runtime.Router); ok {
		return false
	}
	observer, ok := leaf.(runtime.IdentityObserver)
	return ok && observer.IdentityObservable()
}

// metaIdentityReadable is identityReadable without the fresh identity read:
// a leaf whose GetMeta reads the identity env its start stamped before the
// name is visible, from a batched environment (tmux) or a local sidecar
// (acp, subprocess). A v2-ready exec pack is not one: `observe` reports the
// identity its box was started with, but nothing requires its `get-meta` to
// serve those keys, so a GetMeta read (readPendingCreateIdentity) can find
// the pack's own box unstamped.
func metaIdentityReadable(leaf runtime.Provider) bool {
	if _, ok := leaf.(runtime.Router); ok {
		return false
	}
	if _, ok := leaf.(runtime.EnvironmentBatchProvider); ok {
		return true
	}
	return localSidecar(leaf)
}

// localSidecar reports a leaf whose GetMeta reads a local sidecar (acp,
// subprocess).
func localSidecar(leaf runtime.Provider) bool {
	sidecar, ok := leaf.(runtime.IdentitySidecarProvider)
	return ok && sidecar.LocalIdentitySidecar()
}

// identityOfEnv is the Known identity of an identity env: a batched
// environment read, an observed identity, or a batched inventory's.
func identityOfEnv(env map[string]string) runtimeIdentity {
	var v [len(identityEnvKeys)]string
	for i, key := range identityEnvKeys {
		v[i] = strings.TrimSpace(env[key])
	}
	return knownIdentity(v)
}

// readIdentityBounded reads one name's identity on its own goroutine, so a
// wedged read cannot hold the pass past ctx. It reports false, and reads
// nothing, while an earlier abandoned read is still outstanding.
func (l *runtimeInventoryLane) readIdentityBounded(ctx context.Context, leaf runtime.Provider, name string) (runtimeIdentity, bool) {
	l.listMu.Lock()
	if l.attributing {
		l.listMu.Unlock()
		return runtimeIdentity{}, false
	}
	l.attributing = true
	l.listMu.Unlock()

	at := l.clock.Now()
	done := make(chan runtimeIdentity, 1)
	go func() {
		var got runtimeIdentity
		defer func() {
			// A panicking read is a failed read: the identity stays unknown.
			_ = recover()
			l.listMu.Lock()
			l.attributing = false
			l.listMu.Unlock()
			got.ReadAt = at
			done <- got
		}()
		got = readIdentityEnv(leaf, name)
	}()
	select {
	case got := <-done:
		return got, true
	case <-ctx.Done():
		return runtimeIdentity{}, false
	}
}

// identityEnvKeys are the env keys an identity read returns, in
// readIdentityEnv's order. No drain-ack key is read (v5 O3).
var identityEnvKeys = [...]string{"GC_SESSION_ID", "GC_RUNTIME_EPOCH", "GC_INSTANCE_TOKEN", "GT_PROCESS_NAMES"}

// readRuntimeIdentity is the fresh identity read (v5 O2, I11) the start,
// stop and close effects pair with compareIdentity: one read of name's
// identity env on leaf, bounded at fenceProbeTimeout. A read that errors,
// panics or outlives its bound, or a leaf whose identity is not readable
// (identityReadable; a composite such as auto included: pass the leaf), is
// not Known. ReadAt is left to the caller.
func readRuntimeIdentity(ctx context.Context, leaf runtime.Provider, name string) runtimeIdentity {
	ctx, cancel := context.WithTimeout(ctx, fenceProbeTimeout)
	defer cancel()
	done := make(chan runtimeIdentity, 1)
	go func() {
		var got runtimeIdentity
		defer func() {
			_ = recover()
			done <- got
		}()
		got = readIdentityEnv(leaf, name)
	}()
	select {
	case got := <-done:
		return got
	case <-ctx.Done():
		return runtimeIdentity{}
	}
}

// readIdentityEnv reads name's identity env from leaf: one GetAllEnvironment
// where the leaf batches it (tmux), one ObserveIdentity where the leaf
// observes it (a v2-ready exec pack; a single fresh answer, so it is read
// once), otherwise GetMeta per key on a local sidecar (acp, subprocess). Any
// error, or a leaf whose identity is not readable, leaves the identity
// unknown.
//
// A sidecar is one file per key, re-seeded by clearing every key and then
// writing each. Its keys are read twice, and only two equal reads count: a
// clear or write between them changes a key both reads cover, so equal reads
// never mix two seeds. A seed still writing can still show its keys not yet
// written as empty (C4c1: a straddled read of a re-seeding sidecar may read
// the row's token with no session ID). LL3 lists a subprocess runtime only
// after its seed completes, so this needs a re-seed under a listed name.
func readIdentityEnv(leaf runtime.Provider, name string) runtimeIdentity {
	if !identityReadable(leaf) {
		return runtimeIdentity{}
	}
	if batch, ok := leaf.(runtime.EnvironmentBatchProvider); ok {
		vars, err := batch.GetAllEnvironment(name)
		if err != nil {
			return runtimeIdentity{}
		}
		return identityOfEnv(vars)
	}
	if observer, ok := leaf.(runtime.IdentityObserver); ok && observer.IdentityObservable() {
		vars, err := observer.ObserveIdentity(name)
		if err != nil {
			return runtimeIdentity{}
		}
		return identityOfEnv(vars)
	}
	first, ok := readSidecarIdentity(leaf, name)
	if !ok {
		return runtimeIdentity{}
	}
	v, ok := readSidecarIdentity(leaf, name)
	if !ok || v != first {
		return runtimeIdentity{}
	}
	return knownIdentity(v)
}

// knownIdentity is the Known identity of the identity env values v, in
// identityEnvKeys order.
func knownIdentity(v [len(identityEnvKeys)]string) runtimeIdentity {
	id := runtimeIdentity{Known: true, SessionID: v[0], Epoch: v[1], Token: v[2]}
	for _, pn := range strings.Split(v[3], ",") {
		if pn = strings.TrimSpace(pn); pn != "" {
			id.ProcessNames = append(id.ProcessNames, pn)
		}
	}
	return id
}

// readSidecarIdentity reads the identity keys through GetMeta, once each.
func readSidecarIdentity(leaf runtime.Provider, name string) (v [len(identityEnvKeys)]string, ok bool) {
	for i, key := range identityEnvKeys {
		val, err := leaf.GetMeta(name, key)
		if err != nil {
			return v, false
		}
		v[i] = strings.TrimSpace(val)
	}
	return v, true
}

// probeProcesses probes agent-process liveness for every enriched name whose
// pane is alive and whose identity carries GT_PROCESS_NAMES, on a leaf that
// reports failed observations (v5 O3), every pass, at most concurrency at a
// time, within ctx (the pass's enrichment bound). Only a complete,
// error-free answer with a live pane, for the incarnation the pass enriched
// (probedIncarnation), is known; anything else leaves the fact unknown.
// Other names are not probed, and their fact stays unsupported. A name
// that would be probed and whose batched inventory carried a known agent
// fact (enrich) is answered from that fact instead, with no probe; a
// batched fact on any other name (an unattributed box, whose agent names
// are not known) is ignored. It returns the probes made.
func probeProcesses(ctx context.Context, attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider, concurrency int) int {
	var names []string
	for name, a := range attrs {
		if _, ok := hosts[name].(runtime.LivenessObserverWithError); !ok || !a.DeadKnown || a.AllPanesDead || len(a.Identity.ProcessNames) == 0 {
			continue
		}
		if a.batchedProcessKnown {
			a.ProcessProbed, a.ProcessKnown, a.ProcessAlive = true, true, a.batchedProcessAlive
			attrs[name] = a
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	type answer struct {
		name         string
		known, alive bool
	}
	answers := make(chan answer, len(names))
	sem := make(chan struct{}, max(concurrency, 1))
	for _, name := range names {
		sem <- struct{}{}
		go func(leaf runtime.Provider, a InventoryAttrs) {
			defer func() { <-sem }()
			lv, status, err := runtime.ObserveLivenessBounded(ctx, leaf, name, a.Identity.ProcessNames, fenceProbeTimeout)
			known := status == runtime.ObservationComplete && err == nil && lv.Running && probedIncarnation(a.Incarnation, lv)
			answers <- answer{name: name, known: known, alive: lv.Alive}
		}(hosts[name], attrs[name])
	}
	for range names {
		got := <-answers
		a := attrs[got.name]
		a.ProcessProbed, a.ProcessKnown, a.ProcessAlive = true, got.known, got.alive
		attrs[got.name] = a
	}
	return len(names)
}

// readSidecarRestartMarkers is the restart marker's GetMeta fallback
// (CONTRACT v5.10q C7a-2b): a name on a leaf whose GetMeta reads a local
// sidecar (acp, subprocess) and which has no batched inventory to carry the
// marker (runtime.InventoryFor) has GC_RESTART_REQUESTED read through
// GetMeta every pass. Any other leaf's GetMeta reaches a script, a pod or a
// host, and is never read here per name per pass. At most concurrency run
// at a time within ctx, each on its own goroutine; an error, a panic or a
// read past ctx leaves the marker unread, which A13 reads as not requested.
func readSidecarRestartMarkers(ctx context.Context, attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider, concurrency int) {
	var names []string
	for name := range attrs {
		leaf := hosts[name]
		if _, batched := runtime.InventoryFor(leaf); batched {
			continue
		}
		if localSidecar(leaf) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	type answer struct {
		name string
		set  bool
	}
	answers := make(chan answer, len(names))
	sem := make(chan struct{}, max(concurrency, 1))
	reads := 0
	for _, name := range names {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		reads++
		go func(leaf runtime.Provider) {
			defer func() { <-sem }()
			done := make(chan answer, 1)
			go func() {
				got := answer{name: name}
				defer func() {
					_ = recover()
					done <- got
				}()
				v, err := leaf.GetMeta(name, "GC_RESTART_REQUESTED")
				got.set = err == nil && strings.TrimSpace(v) != ""
			}()
			select {
			case got := <-done:
				answers <- got
			case <-ctx.Done():
				answers <- answer{name: name}
			}
		}(hosts[name])
	}
	for range reads {
		got := <-answers
		a := attrs[got.name]
		a.RestartRequested = got.set
		attrs[got.name] = a
	}
}

// readActivities reads the last activity of every enriched name on a leaf
// without a batched inventory (runtime.InventoryFor; an inventory read
// carries activity, tmux's #{window_activity} at no extra fork) that can
// report it for that name (sessionActivityReportable): GetLastActivity, the read legacy's idle
// reference makes (sessionIdleReferenceInfoWithError). Such a leaf reports no
// pane liveness, so every listed name is read. On tmux that read would
// refresh the fleet snapshot, a full process scan, every pass, so tmux names
// are never read here. At most concurrency run at a time, each on its own
// goroutine within ctx (the pass's enrichment bound), so a wedged read cannot
// hold the pass, and none starts once ctx is done. Only an error-free,
// non-zero answer is known; anything else, a read past ctx included, leaves
// the activity unknown, and AL1 never sleeps a live row on unknown activity
// (configSleepSuppressed). It returns the reads made.
func readActivities(ctx context.Context, attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider, concurrency int) int {
	var names []string
	for name := range attrs {
		if _, batched := runtime.InventoryFor(hosts[name]); batched {
			continue // its inventory carried the activity, or proved none (tmux)
		}
		if sessionActivityReportable(hosts[name], name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	type answer struct {
		name string
		at   time.Time
		ok   bool
	}
	answers := make(chan answer, len(names))
	sem := make(chan struct{}, max(concurrency, 1))
	reads := 0
	for _, name := range names {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		reads++
		go func(leaf runtime.Provider) {
			defer func() { <-sem }()
			done := make(chan answer, 1)
			go func() {
				got := answer{name: name}
				defer func() {
					_ = recover() // a panicking read is an unknown one
					done <- got
				}()
				at, err := leaf.GetLastActivity(name)
				got.at, got.ok = at, err == nil && !at.IsZero()
			}()
			select {
			case got := <-done:
				answers <- got
			case <-ctx.Done():
				answers <- answer{name: name}
			}
		}(hosts[name])
	}
	for range reads {
		got := <-answers
		a := attrs[got.name]
		a.ActivityKnown, a.LastActivity = got.ok, got.at
		attrs[got.name] = a
	}
	return reads
}

// readContents reads, within ctx (the content reads' share of the pass's
// enrichment bound, contentReserve), the pane content of each enriched name
// the planner wants (WantContent: the rows on A15's content clock and those
// whose fresh cycle is due) on a leaf that can snapshot it, and the turn of
// each it wants read by protocol (WantTurns) on a leaf with no pane that
// reports its turn, at most concurrency at a time, and returns the reads it
// made; a read past ctx stays unread.
func readContents(ctx context.Context, attrs map[string]InventoryAttrs, hosts map[string]runtime.Provider, want, turns map[string]bool, concurrency int) int {
	type answer struct {
		name string
		got  contentState
	}
	reads := make(map[string]func(context.Context) contentState)
	for name := range want {
		if snap, ok := hosts[name].(runtime.IdleSnapshotProvider); ok {
			reads[name] = func(context.Context) contentState { return snapshotContent(snap, name) }
		}
	}
	for name := range turns {
		if _, snapshots := hosts[name].(runtime.IdleSnapshotProvider); !snapshots {
			if tf, ok := hosts[name].(runtime.TurnFenceProvider); ok {
				reads[name] = func(ctx context.Context) contentState { return turnContent(ctx, tf, name) }
			}
		}
	}
	var names []string
	for name := range reads {
		if _, enriched := attrs[name]; enriched {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	answers := make(chan answer, len(names))
	sem := make(chan struct{}, max(concurrency, 1))
	n := 0
	for _, name := range names {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
		}
		if ctx.Err() != nil {
			break
		}
		n++
		go func(read func(context.Context) contentState) {
			defer func() { <-sem }()
			done := make(chan contentState, 1)
			go func() { done <- read(ctx) }()
			select {
			case got := <-done:
				answers <- answer{name, got}
			case <-ctx.Done():
				answers <- answer{name, contentUnread}
			}
		}(reads[name])
	}
	for range n {
		got := <-answers
		a := attrs[got.name]
		a.Content = got.got
		attrs[got.name] = a
	}
	return n
}

// turnContent is one protocol turn read within ctx, in a pane read's terms:
// a turn in progress is busy, none is indeterminate (no pane shows a
// prompt), and a read that fails, or panics, is an erring one.
func turnContent(ctx context.Context, tf runtime.TurnFenceProvider, name string) (got contentState) {
	got = contentError
	defer func() { _ = recover() }()
	st, err := tf.ObserveTurn(ctx, name)
	switch {
	case err != nil:
		return contentError
	case st.Active():
		return contentBusy
	}
	return contentIndeterminate
}

// snapshotContent is one pane snapshot, classified as legacy's
// checkIdleByContent reads it; a panicking read is an erring one.
func snapshotContent(snap runtime.IdleSnapshotProvider, name string) (got contentState) {
	got = contentError
	defer func() { _ = recover() }()
	idle, err := snap.SnapshotIdle(name)
	switch {
	case errors.Is(err, runtime.ErrIdleIndeterminate):
		return contentIndeterminate
	case err != nil:
		return contentError
	case idle:
		return contentIdle
	}
	return contentBusy
}

// contentReserve is the share of the enrichment bound held back for the
// content reads when the planner wants any, of panes or of turns (v5.9s):
// the reads before them stop that much early.
func contentReserve(want, turns map[string]bool) time.Duration {
	if len(want) == 0 && len(turns) == 0 {
		return 0
	}
	return inventoryEnrichBound / 4
}

// probedIncarnation reports whether a probe answered for incarnation: the
// object it observed (ObjectID, ObjectCreated) leads the incarnation, as in
// tmux's "#{session_id}:#{session_created}:#{pane_pid}". A probe that names
// no object, or another one, answered for some other runtime.
func probedIncarnation(incarnation string, lv runtime.Liveness) bool {
	if lv.ObjectID == "" || lv.ObjectCreated == "" {
		return false
	}
	key := lv.ObjectID + ":" + lv.ObjectCreated
	return incarnation == key || strings.HasPrefix(incarnation, key+":")
}

// updateHealth alerts on stderr once per unhealthy episode per backend, and
// again every inventoryUnhealthyRealert while it lasts. It returns the labels
// alerted this pass.
func (l *runtimeInventoryLane) updateHealth(health map[string]BackendHealth, now time.Time) []string {
	var alerted []string
	for _, label := range sortedHealthLabels(health) {
		h := health[label]
		if h.State != backendHealthUnhealthy {
			delete(l.alerted, label)
			continue
		}
		if last, ok := l.alerted[label]; ok && now.Sub(last) < inventoryUnhealthyRealert {
			continue
		}
		l.alerted[label] = now
		alerted = append(alerted, inventoryLabelForTrace(label))
		fmt.Fprintf(l.stderr, "%s: runtime inventory: backend %s unhealthy: no complete listing for %s (last complete %s)\n", //nolint:errcheck // best-effort stderr
			l.logPrefix, inventoryLabelForTrace(label), now.Sub(h.FailingSince).Round(time.Second), formatInventoryTime(h.LastCompleteAt))
	}
	return alerted
}

func formatInventoryTime(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.UTC().Format(time.RFC3339)
}

// sameInventoryProvider reports whether sp is the provider the last pass
// read. A provider whose dynamic type is not comparable never matches.
func sameInventoryProvider(sp, last runtime.Provider) bool {
	if sp == nil || last == nil {
		return sp == last
	}
	if reflect.TypeOf(sp) != reflect.TypeOf(last) || !reflect.TypeOf(sp).Comparable() {
		return false
	}
	return sp == last
}

func sortedHealthLabels(health map[string]BackendHealth) []string {
	labels := make([]string, 0, len(health))
	for label := range health {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	return labels
}

// inventoryLabelForTrace names a backend in traces and logs; a single
// provider's backend has the empty label.
func inventoryLabelForTrace(label string) string {
	if label == "" {
		return "provider"
	}
	return label
}

// inventoryPassReport is what one pass traces.
type inventoryPassReport struct {
	epoch         string
	seq           uint64
	providerGen   uint64
	reason        string
	result        string
	duration      time.Duration
	listing       time.Duration
	enrich        time.Duration
	envRead       time.Duration
	processProbe  time.Duration
	activityRead  time.Duration
	contentRead   time.Duration
	enrichErrors  []string
	envReads      int
	envBacklog    int
	processProbes int
	activityReads int
	contentReads  int
	flips         int
	alerts        []string
	snapshot      *ObservationSnapshot
	// attrs is the pass's enrichment, and gone the names it proved gone.
	attrs map[string]InventoryAttrs
	gone  []string
	// programs is each enriched name's program-status reading, and
	// captureHeals what program-capture heal did with them.
	programs     map[string]runtime.ProgramStatus
	captureHeals programCaptureHealTally
}

// traceDue reports whether a pass is worth a trace record: a flip, a change
// in its result or any backend's outcome or health, an alert, or every
// inventoryTraceHeartbeatPasses passes.
func (l *runtimeInventoryLane) traceDue(r *inventoryPassReport) bool {
	signature := r.result
	if r.snapshot != nil {
		signature += "|" + inventoryBackendOutcomes(r.snapshot.Inventory.Backends) + "|" + inventoryHealthSummary(r.snapshot.Health)
	}
	changed := signature != l.lastSignature
	l.lastSignature = signature
	return changed || r.flips > 0 || len(r.alerts) > 0 || r.captureHeals.acted() || r.seq%inventoryTraceHeartbeatPasses == 0
}

// traceInventoryPass records one pass in its own trace cycle, like an
// orders-lane pass. The config revision is omitted: a lane pass is not a
// config-revision boundary.
func (cr *CityRuntime) traceInventoryPass(cfg *config.City, r *inventoryPassReport) {
	if cr.trace == nil {
		return
	}
	trace := cr.trace.beginCycle(sessionReconcilerTraceCycleInfo{
		TickTrigger:   string(inventoryLaneTraceTrigger),
		TriggerDetail: r.reason,
		CityPath:      cr.cityPath,
	}, cfg, nil)
	if trace == nil {
		return
	}
	trace.RecordControllerOperation(TraceSiteRuntimeInventoryPass, TraceReasonRetained, inventoryPassOutcome(r),
		"runtime_inventory_pass", r.duration, inventoryPassFields(r))
	trace.end(TraceCompletionCompleted, traceRecordPayload{"phase": "runtime_inventory"})
}

// inventoryPassOutcome is a pass record's outcome: complete when every
// backend's listing was, partial when any was not, and failed when the pass
// published nothing.
func inventoryPassOutcome(r *inventoryPassReport) TraceOutcomeCode {
	switch r.result {
	case inventoryResultPublished:
	case inventoryResultTimeout:
		return TraceOutcomeDeadlineExceeded
	case inventoryResultCanceled:
		return TraceOutcomeCanceled
	default:
		return TraceOutcomeFailed
	}
	for _, b := range r.snapshot.Inventory.Backends {
		if b.Outcome != OutcomeComplete {
			return TraceOutcomePartial
		}
	}
	return TraceOutcomeComplete
}

// inventoryPassFields are a pass record's trace fields.
func inventoryPassFields(r *inventoryPassReport) map[string]any {
	fields := map[string]any{
		"inventory_epoch":         r.epoch,
		"inventory_reason":        r.reason,
		"inventory_result":        r.result,
		"inventory_pass_seq":      r.seq,
		"inventory_provider_gen":  r.providerGen,
		"inventory_listing_ms":    r.listing.Milliseconds(),
		"inventory_enrich_ms":     r.enrich.Milliseconds(),
		"inventory_env_read_ms":   r.envRead.Milliseconds(),
		"inventory_flips":         r.flips,
		"inventory_env_reads":     r.envReads,
		"inventory_env_backlog":   r.envBacklog,
		"inventory_probes":        r.processProbes,
		"inventory_probe_ms":      r.processProbe.Milliseconds(),
		"inventory_enrich_errors": strings.Join(r.enrichErrors, "; "),
		"inventory_health_alerts": strings.Join(r.alerts, ","),
		"inventory_capture_heals": r.captureHeals.String(),
	}
	if s := r.snapshot; s != nil {
		addInventorySnapshotFields(fields, s)
		fields["inventory_names"] = len(s.Inventory.MergedNames)
	}
	return fields
}

// tickFields are the tick record's view of the lane: its liveness (the age
// and trigger of its last pass), what that pass did, and the age of the
// published snapshot and of its generation.
func (l *runtimeInventoryLane) tickFields(now time.Time) map[string]any {
	st := l.statusSnapshot()
	fields := map[string]any{}
	addBackstopAgeFields(fields, st.at, st.reason, st.ran)
	fields["inventory_last_pass_seq"] = st.seq
	fields["inventory_last_result"] = st.result
	fields["inventory_last_pass_ms"] = st.duration.Milliseconds()
	snap := l.cache.Snapshot()
	fields["inventory_epoch"] = snap.Epoch
	if !snap.At.IsZero() {
		fields["inventory_age_ms"] = now.Sub(snap.At).Milliseconds()
	}
	if !snap.GenAt.IsZero() {
		fields["inventory_gen_age_ms"] = now.Sub(snap.GenAt).Milliseconds()
	}
	addInventorySnapshotFields(fields, snap)
	return fields
}

// addInventorySnapshotFields adds a snapshot's generation, per-backend
// outcomes and health.
func addInventorySnapshotFields(fields map[string]any, s *ObservationSnapshot) {
	var partial, absent []string
	for _, b := range s.Inventory.Backends {
		if b.Outcome == OutcomePartial || b.Outcome == OutcomeFailed {
			partial = append(partial, inventoryLabelForTrace(b.Label))
		}
		if b.ServerAbsent {
			absent = append(absent, inventoryLabelForTrace(b.Label))
		}
	}
	fields["inventory_gen"] = s.Gen
	// The pass a decision reading this snapshot would use (spec §4.5).
	fields["inventory_pass_seq"] = s.PassSeq
	fields["inventory_backend_outcomes"] = inventoryBackendOutcomes(s.Inventory.Backends)
	fields["inventory_partial_backends"] = strings.Join(partial, ",")
	fields["inventory_server_absent_backends"] = strings.Join(absent, ",")
	fields["inventory_backend_health"] = inventoryHealthSummary(s.Health)
	fields["inventory_all_primed"] = s.AllPrimed()
}

// inventoryBackendOutcomes renders "label=outcome" pairs in backend order.
func inventoryBackendOutcomes(backends []BackendPass) string {
	parts := make([]string, 0, len(backends))
	for _, b := range backends {
		parts = append(parts, inventoryLabelForTrace(b.Label)+"="+b.Outcome.String())
	}
	return strings.Join(parts, ",")
}

// inventoryHealthSummary renders "label=state" pairs in label order.
func inventoryHealthSummary(health map[string]BackendHealth) string {
	parts := make([]string, 0, len(health))
	for _, label := range sortedHealthLabels(health) {
		parts = append(parts, inventoryLabelForTrace(label)+"="+health[label].State)
	}
	return strings.Join(parts, ",")
}

// remaining is what is left of ctx's deadline, zero when it has passed.
func remaining(ctx context.Context) time.Duration {
	dl, ok := ctx.Deadline()
	if !ok {
		return 0
	}
	return max(time.Until(dl), 0)
}
