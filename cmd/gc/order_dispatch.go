package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beadmeta"
	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/beads/closeorder"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/coordclass"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/execenv"
	"github.com/gastownhall/gascity/internal/executionevent"
	"github.com/gastownhall/gascity/internal/formula"
	"github.com/gastownhall/gascity/internal/fsys"
	"github.com/gastownhall/gascity/internal/graphroute"
	"github.com/gastownhall/gascity/internal/graphv2"
	"github.com/gastownhall/gascity/internal/mail/beadmail"
	"github.com/gastownhall/gascity/internal/molecule"
	"github.com/gastownhall/gascity/internal/orderdiscovery"
	"github.com/gastownhall/gascity/internal/orders"
	"github.com/gastownhall/gascity/internal/processgroup"
	"github.com/gastownhall/gascity/internal/runtime"
	"github.com/gastownhall/gascity/internal/suspensionstate"
)

const (
	// labelOrderTracking is the label applied to order-dispatch tracking beads.
	// coordclass mirrors this string privately (as labelOrderTracking) for store
	// routing; the two must stay in sync.
	labelOrderTracking    = "order-tracking"
	labelTriggerEnvFailed = "trigger-env-failed"

	orderTrackingSweepOrder             = "order-tracking-sweep"
	orderTrackingBeadPolicyName         = "order_tracking"
	defaultOrderTrackingSweepStaleAfter = 10 * time.Minute
	minClosedOrderTrackingRetained      = 10
	// orderTrackingRetentionDeleteChunk is how many expired runs the
	// retention sweep clears before it deletes them, so a sweep that is cut
	// off (it runs as an exec order with a timeout) keeps every chunk it
	// finished.
	orderTrackingRetentionDeleteChunk = 100
	// orderTrackingRetentionChunkSpan also bounds a chunk, by wall time: a
	// chunk-by-count alone stalls once each membership listing (the per-run
	// stranding check) takes long enough that a full chunk's checks run past
	// the sweep's own timeout before the first delete. The span is checked
	// between candidate checks, so it bounds when a chunk's flush starts, not
	// how long the in-flight check, the flush or any store operation takes.
	orderTrackingRetentionChunkSpan        = time.Minute
	legacyOrderTrackingRetentionBucket     = "\x00legacy-unscoped-order-tracking"
	orderTrackingSweepWatchdogInterval     = 30 * time.Second
	orderTrackingSweepWatchdogStaleAfter   = 2 * time.Minute
	orderTrackingSweepMetadataReason       = "stale-order-tracking"
	orderTrackingSweepMetadataInitiator    = "order-tracking-sweep"
	orderTrackingWatchdogMetadataInitiator = "controller-watchdog"
	orderTrackingCloseVerifyAttempts       = 3
	orderTrackingCloseVerifyRetryDelay     = 25 * time.Millisecond

	// orphanedOrderTrackingCloseReason is the canonical close_reason
	// stamped on orphan-sweep closes. It satisfies bd's
	// validation.on-close=error validator (which rejects closes without
	// an explicit --reason of >=20 characters) and provides a meaningful
	// audit trail in the closed bead's metadata. Without this, the close
	// is rejected, the bead stays open, and the next sweep tick re-stamps
	// identical metadata — generating one bead.updated event per tick per
	// bead.
	orphanedOrderTrackingCloseReason = "order-tracking sweep: orphaned by prior controller"

	// staleOrderTrackingCloseReason is the canonical close_reason stamped
	// on stale-sweep closes (both the periodic order-tracking-sweep order
	// and the controller's runtime watchdog). Same rationale as
	// orphanedOrderTrackingCloseReason — without an explicit reason of
	// >=20 chars, validation.on-close=error rejects every close, the
	// watchdog retries every 30s, and the order-firing pipeline silently
	// wedges (no bead.created/closed events, only metadata churn).
	staleOrderTrackingCloseReason = "order-tracking sweep: stale tracking bead exceeded retention window"
	staleOrderWispCloseReason     = "order-tracking sweep: stale order wisp subtree exceeded retention window"

	completedOrderTrackingCloseReason = "order dispatch completed: tracking bead lifecycle finished"

	// failedOrderTrackingCloseReasonPrefix leads the close_reason of an exec
	// order whose run did not succeed, ahead of the failure itself. The prefix
	// alone is over bd's 20-character on-close minimum.
	failedOrderTrackingCloseReasonPrefix = "order dispatch failed: "

	// orderTrackingHistoryIndexLimit bounds the per-tick cooldown-history
	// index read (RecentRunsAll). Since created-order sorts push their limit
	// to the backing search, this is the number of rows fetched AND hydrated
	// every tick per store — 2048 cost ~0.64s/store/tick on a 22k-run
	// retention corpus (sr-dp9o). 256 covers ~1h of runs at the srv city's
	// peak cadence; an order whose last run is older than the window misses
	// the index and pays one LIMIT-1 LastRun fallback (itself limit-pushed
	// now), after which cachedLastRun remembers it across ticks and rebuilds.
	orderTrackingHistoryIndexLimit   = 256
	defaultMaxOrderDispatchesPerTick = config.DefaultMaxOrderDispatchesPerTick
	orderTrackingSweepCloseBudget    = 4

	// orderTrackingSweepWatchdogNotClosedInterval is how often the stale
	// watchdog reads every not-closed tracking bead, rather than only the open
	// and in_progress ones, so that it releases a tracking bead parked by hand
	// (blocked, deferred, ...). A native Dolt store decodes its retained closed
	// tracking history for that read, so the 30 s passes skip it. A not-closed
	// pass that does not complete is retried sooner
	// (CityRuntime.scheduleOrderSweepWatchdogNotClosed).
	orderTrackingSweepWatchdogNotClosedInterval = 10 * time.Minute

	// orderTrackingRetentionWatchdogInterval is the minimum time between
	// controller-driven closed-bead retention sweeps. 15 minutes balances
	// effective cleanup against per-tick overhead.
	orderTrackingRetentionWatchdogInterval = 15 * time.Minute
	// orderTrackingRetentionWatchdogDeleteBudget bounds the number of
	// closed order-tracking beads deleted per watchdog invocation.
	orderTrackingRetentionWatchdogDeleteBudget = 100
)

// defaultOrderTrackingDeleteAfterClose is derived from the canonical config
// constant so both load-time defaults and the runtime fallback stay in sync.
var defaultOrderTrackingDeleteAfterClose = config.BeadPolicyConfig{
	DeleteAfterClose: config.DefaultOrderTrackingDeleteAfterClose,
}.DeleteAfterCloseDuration()

// orderTrackingRetentionNow is the wall clock the retention sweep measures
// its chunk span and check budget against. It is distinct from the now a
// caller passes to sweepClosedOrderTrackingRetention, which is the reference
// time for the retention cutoff itself (a fixed date in tests); overriding
// this var lets a test fake elapsed wall time without disturbing that.
var orderTrackingRetentionNow = time.Now

var (
	// shellExecPostCancelWaitDelay is os/exec's pipe-close wait after
	// Cancel returns; the TERM and KILL waits each use shellExecSignalGrace.
	shellExecPostCancelWaitDelay = 2 * time.Second
	shellExecSignalGrace         = 2 * time.Second
)

// orderDispatcher evaluates order trigger conditions and dispatches due
// orders as wisps or exec scripts. Follows the nil-guard tracker pattern:
// nil means no auto-dispatchable orders exist.
//
// dispatch runs trigger evaluation synchronously, then spawns a goroutine
// per due order's dispatch action. The tracking bead is created before the
// goroutine launches to prevent re-fire on the next tick.
//
// drain waits for all in-flight dispatch goroutines spawned by prior
// dispatch calls to complete, bounded by ctx. It returns true when all
// tracked dispatches completed. Callers use this on controller exit and
// config reload to ensure tracking bead outcome metadata is persisted
// before the dispatcher is replaced or discarded.
type orderDispatcher interface {
	dispatch(ctx context.Context, cityPath string, now time.Time)
	drain(ctx context.Context) bool
}

// ExecRunner runs a shell command with context, working directory, and
// environment variables. Returns combined stdout or an error. When context
// cancellation stops a command, the returned error is ctx.Err(), not an
// *exec.ExitError, and the returned output may be partial.
type ExecRunner func(ctx context.Context, command, dir string, env []string) ([]byte, error)

// maxOrderFailureOutputBytes bounds how much of a failing order's output rides
// the event bus. The tail is where the error is; the full text stays in the log.
const maxOrderFailureOutputBytes = 2048

// tailForOrderFailureEvent trims output to the last maxOrderFailureOutputBytes,
// cutting at a line boundary so the excerpt starts mid-nothing.
func tailForOrderFailureEvent(output string) string {
	trimmed := strings.TrimRight(output, "\n")
	if len(trimmed) <= maxOrderFailureOutputBytes {
		return trimmed
	}
	tail := trimmed[len(trimmed)-maxOrderFailureOutputBytes:]
	if idx := strings.IndexByte(tail, '\n'); idx >= 0 {
		tail = tail[idx+1:]
	}
	return "[output truncated] " + tail
}

// shellExecRunner is the production ExecRunner using os/exec. command runs
// through the platform's interpreter (runtime.ShellCommandContext), and one
// the platform refuses (runtime.ShellCommandUnavailable) starts nothing.
func shellExecRunner(ctx context.Context, command, dir string, env []string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if reason := runtime.ShellCommandUnavailable(command); reason != "" {
		return nil, fmt.Errorf("order command refused: %s", reason)
	}

	cmd, err := runtime.ShellCommandContext(ctx, command)
	if err != nil {
		return nil, err
	}
	cmd.Dir = dir
	cmd.Env = mergeOrderExecEnv(cmd.Environ(), env)
	processgroup.StartCommandInNewGroup(cmd)

	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output

	var cleanupMu sync.Mutex
	var cleanupErr error
	var cleanupOnce sync.Once
	startedPGID := 0
	canceled := false
	var escapedGroups []int
	var escapedErr error
	cleanupProcess := func() error {
		cleanupOnce.Do(func() {
			cleanupMu.Lock()
			pgid := startedPGID
			escaped := escapedGroups
			snapErr := escapedErr
			cleanupMu.Unlock()
			escapedDone := make(chan error, 1)
			go func() { escapedDone <- terminateProcessGroups(escaped, shellExecSignalGrace) }()
			err := errors.Join(cancelShellExecProcessGroup(cmd, pgid), <-escapedDone, snapErr)
			cleanupMu.Lock()
			cleanupErr = err
			cleanupMu.Unlock()
		})
		cleanupMu.Lock()
		defer cleanupMu.Unlock()
		return cleanupErr
	}
	cmd.Cancel = func() error {
		// Collect the groups the shell's descendants started before anything
		// is signaled and they are reparented away from it. os/exec cancels
		// before it reaps the shell, so its PID still names it, unless the
		// shell's own exit races the context: its children have then already
		// been reparented, and the walk finds none.
		escaped, snapErr := snapshotEscapedOrderGroups(cmd)
		cleanupMu.Lock()
		canceled = true
		escapedGroups = escaped
		escapedErr = snapErr
		cleanupMu.Unlock()
		_ = cleanupProcess()
		return nil
	}
	cmd.WaitDelay = shellExecPostCancelWaitDelay

	pgid, err := startOrderCommand(cmd)
	if err != nil {
		return output.Bytes(), err
	}
	defer releaseOrderCommand(cmd)
	cleanupMu.Lock()
	startedPGID = pgid
	cleanupMu.Unlock()

	err = cmd.Wait()
	cleanupMu.Lock()
	wasCanceled := canceled
	cleanupMu.Unlock()
	if errors.Is(err, exec.ErrWaitDelay) || wasCanceled {
		_ = cleanupProcess()
	}

	cleanupMu.Lock()
	wasCanceled = canceled
	errCleanup := cleanupErr
	cleanupMu.Unlock()
	if wasCanceled {
		if err := ctx.Err(); err != nil {
			if errCleanup != nil {
				return output.Bytes(), errors.Join(err, errCleanup)
			}
			return output.Bytes(), err
		}
	}
	if errCleanup != nil {
		if err != nil {
			return output.Bytes(), errors.Join(err, errCleanup)
		}
		return output.Bytes(), errCleanup
	}
	return output.Bytes(), err
}

func cancelShellExecProcessGroup(cmd *exec.Cmd, pgid int) error {
	return processgroup.TerminateCommand(cmd, pgid, shellExecSignalGrace, processgroup.Options{})
}

// mergeOrderExecEnv builds an exec order's environment from the dispatcher's
// environ. It drops runtime store keys and secrets (mergeRuntimeEnv) and the
// session-scoped identity of whichever seat started the dispatcher
// (withoutSessionIdentityEnv), so the order acts for the city rather than for
// that seat. Keys set explicitly in env (the curated controller env,
// [order.env], and dispatch vars) replace any inherited value.
func mergeOrderExecEnv(environ, env []string) []string {
	out := withoutSessionIdentityEnv(mergeRuntimeEnv(environ, nil))
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if ok {
			out = removeEnvKey(out, key)
		}
	}
	return append(out, env...)
}

func logDispatchError(stderr io.Writer, format string, args ...any) {
	msg := execenv.RedactText(fmt.Sprintf(format, args...), os.Environ())
	log.Print(msg)
	if stderr != nil {
		fmt.Fprintln(stderr, msg) //nolint:errcheck // best-effort stderr
	}
}

// lockedWriter serializes Write calls so concurrent dispatchOne goroutines
// logging via logDispatchError(m.stderr, ...) do not interleave bytes.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (lw *lockedWriter) Write(p []byte) (int, error) {
	lw.mu.Lock()
	defer lw.mu.Unlock()
	return lw.w.Write(p)
}

// lockedStderr wraps w for storage on memoryOrderDispatcher.stderr. Returns
// nil unchanged so logDispatchError's nil-guard keeps its original semantics.
func lockedStderr(w io.Writer) io.Writer {
	if w == nil {
		return nil
	}
	return &lockedWriter{w: w}
}

type orderStoreFunc func(execStoreTarget) (beads.Store, error)

type orderSetSnapshot struct {
	Orders    []orders.Order
	Signature string
}

// memoryOrderDispatcher is the production implementation.
//
// inflightN + inflightDone together track dispatchOne goroutines so
// drain can select on either completion or ctx.Done without spawning an
// orphaned waiter goroutine. dispatch is only ever called under the
// orders lane's passMu (orders_lane.go), and every drain of a lane-owned
// instance runs under that lock too, so addInflight's check-and-create
// happens-before any drain call on the same instance.
//
// dispatchCtx is the parent context for every dispatchOne goroutine. The
// per-goroutine ctx is derived to cancel when EITHER the caller's tick
// ctx OR dispatchCtx is done (see launchDispatchOne). cancel() cancels
// dispatchCtx.
type memoryOrderDispatcher struct {
	aa      []orders.Order
	storeFn orderStoreFunc
	// storageRoutes is the opened non-work storage binding this process
	// resolved at boot, and it carries BOTH classes a dispatch writes: the
	// molecule a formula order materializes is graph class (coordclass
	// classifies wisp roots as ClassGraph), and the order-tracking bead that
	// gates repeat firing is orders class (coordclass.ClassOrders is defined as
	// exactly those records). storeFn opens the order's TARGET scope, which is a
	// work ledger; neither class belongs there on a split city. A nil value
	// relocates nothing, so graphStoreFor/ordersStoreFor hand back the caller's
	// own store and the dispatch is byte-identical to the single-store path.
	storageRoutes        *storageRoutes
	ep                   events.Provider
	execRun              ExecRunner
	rec                  events.Recorder
	stderr               io.Writer
	maxTimeout           time.Duration
	maxDispatchesPerTick int
	nextDispatchStart    int
	nextReservedStart    int // the reserved lane's own rotation cursor
	cfg                  *config.City
	cityName             string
	cityPath             string
	cacheMu              sync.Mutex
	lastRunCache         map[string]time.Time
	gateBackoffUntil     map[string]time.Time
	openWorkSuppression  map[string]orderOpenWorkSuppression
	// inapplicableReported holds the orders this controller boot has already
	// reported as inapplicable, so each is announced once rather than on every
	// tick or webhook delivery. Created on first use (inapplicableReports) and
	// guarded by cacheMu. The set locks itself, so dispatchers share it:
	// carryInapplicableReportsFrom hands it across dispatcher rebuilds, and the
	// controller's webhook adapter hands every per-delivery dispatcher the same set.
	inapplicableReported *inapplicableReportSet
	// poursWork memoizes, per scoped order, whether its formula compiles to a
	// WORK-class molecule (a v1 poured recipe), whose run evidence then lives
	// in the order's target work store rather than the graph binding. Guarded
	// by cacheMu; refreshed by every dispatch, which compiles the recipe anyway.
	poursWork map[string]bool
	// poursWorkFailedUntil holds, per scoped order, until when a failed
	// compile is not retried for the gate (orderPoursWorkFailureTTL). Guarded
	// by cacheMu.
	poursWorkFailedUntil map[string]time.Time
	// eventFloors holds, per scoped event order, the event seq its checks have
	// read through with no match (eventCheckStart). Guarded by cacheMu; memory
	// only, carried across rebuilds by carryEventFloorsFrom.
	eventFloors map[string]uint64
	// eventSeeds holds, per scoped event order, the event seq it was first
	// watched from (watchEventOrders): the start of an order that has never
	// run. Guarded by cacheMu; memory only, carried across rebuilds by
	// carryEventFloorsFrom.
	eventSeeds map[string]uint64

	dispatchCtx    context.Context
	dispatchCancel context.CancelFunc

	inflightMu   sync.Mutex
	inflightN    int
	inflightDone chan struct{} // closed when inflightN returns to 0; nil when idle

	// inflightRuns holds the tracking ids of the dispatches this controller is
	// running, so the stale-tracking watchdog leaves their beads open: the
	// open tracking bead is the order's single-flight gate, and an exec order
	// may run for its whole timeout, well past the watchdog's stale window.
	// Created on first use (inflightRunSet) and guarded by cacheMu. The set
	// locks itself, so carryInflightRunsFrom hands it across dispatcher
	// rebuilds, and a run the outgoing dispatcher still holds stays protected.
	inflightRuns *inflightRunSet
}

// inflightRunSet is the set of tracking ids whose dispatch is still running.
type inflightRunSet struct {
	mu  sync.Mutex
	ids map[string]int
}

func (s *inflightRunSet) add(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids == nil {
		s.ids = make(map[string]int)
	}
	s.ids[id]++
}

func (s *inflightRunSet) remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids[id] <= 1 {
		delete(s.ids, id)
		return
	}
	s.ids[id]--
}

// contains reports whether id's dispatch is still running. A nil set holds
// nothing.
func (s *inflightRunSet) contains(id string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ids[id] > 0
}

type orderDispatchTrackingIndex struct {
	// mu guards entries and errs. dispatch shares ONE index across every
	// order's open-work gate, and gateOpenWorkBounded runs each gate in a
	// goroutine it abandons on timeout/ctx-cancel (#2893) — so multiple gate
	// goroutines touch these maps concurrently. The lock is held only around
	// the map reads/writes below, never across the RecentRunsAll/OpenRuns bd
	// calls, so one slow or contended store read cannot stall sibling gates (the
	// property gateOpenWorkBounded exists to preserve).
	mu      sync.Mutex
	entries map[string]map[string]orderTrackingSummary
	errs    map[string]error

	// stderr carries the ONE line a failed index read emits, once per store per
	// tick. Without it a store whose index read fails would fall back to the
	// per-order live gate silently and forever: the gate's answer stays correct,
	// so nothing else complains, while the leg quietly costs one read per order
	// per tick again — the exact regression this index exists to prevent, wearing
	// a green test suite.
	stderr io.Writer
}

type orderTrackingSummary struct {
	// openTracking is an order-tracking bead at raw status "open" — the
	// first gate's question ("is a dispatch already recorded in flight").
	openTracking bool

	// openWorkTracking is the STRICT gate's tracking half, and it is a
	// deliberately wider question: any order-tracking bead that is not CLOSED,
	// whatever its status. orders.Store.HasOpenWork has always read it that way
	// (it filters `b.Status == "closed"`, not `!= "open"`), and an in_progress
	// tracking bead really is a dispatch in flight. The two are separate fields
	// rather than one because collapsing them would silently change whichever
	// gate lost its own predicate.
	openWorkTracking bool

	lastRun time.Time

	// openRoots are the non-closed beads carrying this order's order-run label
	// that are NOT tracking beads: the wisp/molecule roots a dispatch stamps.
	// Their subtree verdict is graph-owned and stays with wispRootHasOpenWork;
	// the index's job is to find the roots without a query per order.
	openRoots []beads.Bead
}

// buildOrderDispatcher scans formula layers for orders and returns a
// dispatcher. Returns nil if no auto-dispatchable orders are found.
// Scans both city-level and per-rig orders. Rig orders get their Rig
// field stamped so they use independent scoped labels. routes is the caller's
// resolved storage binding; nil is the identity routing of a single-store city.
func buildOrderDispatcher(routes *storageRoutes, cityPath string, cfg *config.City, rec events.Recorder, stderr io.Writer) orderDispatcher { //nolint:unparam // routes is nil in current callers but is the storage binding a production caller must pass
	od, _ := buildOrderDispatcherWithSnapshot(routes, cityPath, cfg, rec, stderr, "gc start: order scan")
	return od
}

func buildOrderDispatcherWithSnapshot(routes *storageRoutes, cityPath string, cfg *config.City, rec events.Recorder, stderr io.Writer, cmdName string) (orderDispatcher, orderSetSnapshot) {
	snapshot, err := scanOrderSetSnapshotFS(fsys.OSFS{}, cityPath, cfg, stderr, cmdName)
	if err != nil {
		logDispatchError(stderr, "%s: %v", cmdName, err)
		return nil, orderSetSnapshot{}
	}
	return buildOrderDispatcherFromOrderSet(routes, cityPath, cfg, snapshot.Orders, rec, stderr), snapshot
}

func scanOrderSetSnapshotFS(fs fsys.FS, cityPath string, cfg *config.City, stderr io.Writer, cmdName string) (orderSetSnapshot, error) {
	if cfg == nil {
		cfg = &config.City{}
	}
	allAA, err := orderdiscovery.ScanAll(cityPath, cfg, orderdiscovery.ScanOptions{
		FS: fs,
		OnRigScanError: func(rigName string, err error) error {
			fmt.Fprintf(stderr, "%s: rig %s: %v\n", cmdName, rigName, err) //nolint:errcheck // best-effort stderr
			return nil
		},
		OnOverrideError: func(err error) error {
			logDispatchError(stderr, "%s: order overrides: %v", cmdName, err)
			return nil
		},
		OnValidateError: func(orderName string, err error) error {
			logDispatchError(stderr, "%s: order %s: %v", cmdName, orderName, err)
			return nil
		},
		ValidateOrder: validateOrderExecEnvOverrides,
	})
	if err != nil {
		return orderSetSnapshot{}, err
	}
	return orderSetSnapshot{
		Orders:    append([]orders.Order(nil), allAA...),
		Signature: orderSetSignature(allAA),
	}, nil
}

func orderSetSignature(aa []orders.Order) string {
	normalized := append([]orders.Order(nil), aa...)
	sort.Slice(normalized, func(i, j int) bool {
		left, right := normalized[i].ScopedName(), normalized[j].ScopedName()
		if left != right {
			return left < right
		}
		return normalized[i].Source < normalized[j].Source
	})
	data, err := json.Marshal(normalized)
	if err != nil {
		data = []byte(fmt.Sprintf("%#v", normalized))
	}
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:])
}

func buildOrderDispatcherFromOrderSet(routes *storageRoutes, cityPath string, cfg *config.City, allAA []orders.Order, rec events.Recorder, stderr io.Writer) orderDispatcher {
	if cfg == nil {
		cfg = &config.City{}
	}
	allAA = orders.FilterEnabled(allAA)

	// Filter out manual- and webhook-trigger orders — they are never
	// auto-dispatched (webhook orders fire only via the supervisor receiver).
	// An exec order this platform refuses to run is left out too, named once
	// per build, rather than failing on every tick.
	var auto []orders.Order
	for _, a := range allAA {
		if a.Trigger == "manual" || a.Trigger == "webhook" {
			continue
		}
		if a.IsExec() {
			if reason := runtime.ShellCommandUnavailable(a.Exec); reason != "" {
				logDispatchError(stderr, "order %s is not scheduled: %s", a.ScopedName(), reason)
				continue
			}
		}
		auto = append(auto, a)
	}
	if len(auto) == 0 {
		return nil
	}

	return newMemoryOrderDispatcher(routes, auto, cityPath, cfg, rec, stderr)
}

// newMemoryOrderDispatcher builds a memoryOrderDispatcher over a resolved order
// set. aa is the tick loop's auto-dispatchable set; it may be nil for callers
// that only fire pre-resolved orders through the orderdispatch.Dispatcher seam
// (the webhook receiver), where the tick dispatch() path is never invoked.
// routes is the storage binding the caller already opened, so a dispatched wisp
// materializes in the same graph store the rest of the process reads; nil is
// the identity routing of a single-store city.
func newMemoryOrderDispatcher(routes *storageRoutes, aa []orders.Order, cityPath string, cfg *config.City, rec events.Recorder, stderr io.Writer) *memoryOrderDispatcher {
	if cfg == nil {
		cfg = &config.City{}
	}
	// Extract events.Provider from recorder if available.
	// FileRecorder implements Provider; Discard does not.
	var ep events.Provider
	if p, ok := rec.(events.Provider); ok {
		ep = p
	}

	maxDispatchesPerTick := cfg.Orders.EffectiveMaxDispatchesPerTick()

	dispatchCtx, dispatchCancel := context.WithCancel(context.Background())
	m := &memoryOrderDispatcher{
		aa: aa,
		storeFn: func(target execStoreTarget) (beads.Store, error) {
			// Reuse cfg (rebuilt only on config reload/rescan — see
			// CityRuntime.replaceOrderDispatcher) instead of re-parsing
			// city.toml and all pack includes on every dispatch tick for
			// every scope target (ga-237xpr).
			return openStoreAtForCityWithConfig(target.ScopeRoot, cityPath, cfg)
		},
		storageRoutes:        routes,
		ep:                   ep,
		execRun:              shellExecRunner,
		rec:                  rec,
		stderr:               lockedStderr(stderr),
		maxTimeout:           cfg.Orders.MaxTimeoutDuration(),
		maxDispatchesPerTick: maxDispatchesPerTick,
		cfg:                  cfg,
		cityName:             loadedCityName(cfg, cityPath),
		cityPath:             cityPath,
		dispatchCtx:          dispatchCtx,
		dispatchCancel:       dispatchCancel,
	}
	m.watchEventOrders()
	return m
}

// orderConditionCheckConcurrency bounds how many condition-check subprocesses a
// single dispatch tick runs at once.
//
// A condition check is a `sh -c` fork with its own check_timeout (10s by
// default), and the per-order loop used to run them one after another — so a
// city with several condition orders paid the sum of their checks on the tick's
// critical path, which is the variance in dispatch_orders' 55-92s range
// (ga-l7jdg). They are independent external predicates, so the only thing
// serializing them ever bought was a smaller process burst.
//
// It is a var so a test can pin it to 1 and prove the parallel path and the
// serial path agree. The cap is small on purpose: these forks compete with the
// controller's own work, and an unbounded pool on a city with fifty condition
// orders is a fork bomb wearing a latency fix's name.
var orderConditionCheckConcurrency = 8

// orderDispatchCandidate is one order that cleared the tick's cheap gates and
// carries the per-order state the fire loop needs.
//
// It exists so the condition checks can run between the two halves: resolution
// and the open-tracking gate are index-served and serial, the checks are
// subprocesses and concurrent, and the fire loop is serial again because the
// dispatch budget's rotation is order-dependent.
type orderDispatchCandidate struct {
	idx           int
	order         orders.Order
	scoped        string
	target        execStoreTarget
	store         beads.Store
	storeKey      string
	gateStores    []beads.Store
	gateStoreKeys []string

	// triggerOpts is the exec env a condition check runs in; triggerErr is the
	// failure building it, which the fire loop reports as a run outcome.
	triggerOpts orders.TriggerOptions
	triggerErr  error

	// conditionResult is the prefetched verdict, nil for every trigger the
	// parallel pass does not own.
	conditionResult *orders.TriggerResult
}

// prefetchConditionResults runs every candidate condition check concurrently,
// bounded by orderConditionCheckConcurrency.
//
// Only "condition" triggers go through here. The other four are pure clock or
// cursor arithmetic evaluated in the fire loop, where their lastRun/cursor
// closures already live.
//
// # What this changes about WHICH checks run
//
// The serial loop stopped evaluating orders once the dispatch budget was spent,
// so a condition order late in the rotation had its check skipped on a busy
// tick. This pass evaluates every candidate. That is the price of running them
// concurrently — a wave has to be known before it can be launched — and it is
// also the better answer: the budget now chooses which DUE orders to fire from a
// complete picture instead of from wherever it happened to stop. The wall cost
// is ceil(candidates/cap) checks deep rather than the sum of them.
func (m *memoryOrderDispatcher) prefetchConditionResults(candidates []*orderDispatchCandidate, now time.Time) {
	var pending []*orderDispatchCandidate
	for _, cand := range candidates {
		if cand.order.Trigger == "condition" && cand.triggerErr == nil {
			pending = append(pending, cand)
		}
	}
	if len(pending) == 0 {
		return
	}
	limit := orderConditionCheckConcurrency
	if limit < 1 {
		limit = 1
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for _, cand := range pending {
		wg.Add(1)
		go func(cand *orderDispatchCandidate) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// A condition trigger reads neither the last-run clock nor the event
			// cursor, so the nil closures here are the honest statement of what
			// the check consults: its own subprocess.
			result := orders.CheckTriggerWithOptions(cand.order, now, nil, m.ep, nil, cand.triggerOpts)
			cand.conditionResult = &result
		}(cand)
	}
	// A canceled tick does not need special handling here: every check's own
	// ConditionCtx is the tick's context, so cancellation kills the subprocesses
	// and this wait returns with them.
	wg.Wait()
}

func (m *memoryOrderDispatcher) dispatch(ctx context.Context, cityPath string, now time.Time) {
	// Skip all order dispatch when the city is suspended. Use the
	// dispatcher's in-scope city path so suspension state resolves
	// against the controlled city rather than the process cwd.
	if m.cfg != nil {
		st, _ := loadSuspensionState(fsys.OSFS{}, m.cityPath)
		if citySuspendedWithState(m.cfg, st) {
			return
		}
	}

	stores := make(map[string]beads.Store)
	// inFlight counts the dispatchOne goroutines launched by THIS tick that
	// still hold handles from `stores`. The per-tick handles must not be closed
	// until those goroutines finish using them: on a native store, CloseStore is
	// a one-way latch (internal/beads/native_dolt_store.go) and the goroutine's
	// post-tick tracking-bead writes would hit a closed handle (gascity#3157).
	// drain() only waits at controller exit/reload, not at end of tick, so the
	// close is handed to a detached closer scoped to this tick's launches. The
	// closer never blocks the tick; when nothing was launched it closes
	// immediately (Wait returns at once on a zero count).
	var inFlight sync.WaitGroup
	defer func() {
		go func() {
			inFlight.Wait()
			for _, st := range stores {
				if err := closeBeadStoreHandle(st); err != nil {
					logDispatchError(m.stderr, "gc: order dispatch: closing store: %v", err)
				}
			}
		}()
	}()
	trackingIndex := newOrderDispatchTrackingIndex(m.stderr)
	budgetSpent := 0

	total := len(m.aa)
	if total == 0 {
		return
	}
	start := 0
	if m.maxDispatchesPerTick > 0 {
		start = m.nextDispatchStart % total
	}
	spendDispatchBudget := func(idx int) bool {
		budgetSpent++
		if m.maxDispatchesPerTick > 0 {
			m.nextDispatchStart = (idx + 1) % total
		}
		return m.maxDispatchesPerTick > 0 && budgetSpent >= m.maxDispatchesPerTick
	}

	// Phase 1: resolve and open-tracking-gate every order, in rotation order.
	//
	// It is separated from the fire loop below so the condition checks between
	// them can run CONCURRENTLY. Everything here is cheap — store handles are
	// memoized per target, and both gates are served from one index read per
	// store — so doing it for every order costs the tick nothing and gives the
	// parallel pass its complete work list.
	candidates := make([]*orderDispatchCandidate, 0, total)
	// scopeBackends memoizes each scope's backend for this tick: resolving it
	// reads the scope's metadata and, when that names none, city.toml.
	scopeBackends := make(map[string]string)
	for offset := 0; offset < total; offset++ {
		idx := (start + offset) % total
		a := m.aa[idx]
		// Skip orders targeting suspended rigs.
		if m.orderRigSuspended(a) {
			continue
		}

		target, err := resolveOrderStoreTarget(cityPath, m.cfg, a)
		if err != nil {
			logDispatchError(m.stderr, "gc: order dispatch: resolving target for %s: %v", a.ScopedName(), err)
			continue
		}
		// An order that requires a backend its scope does not use is never
		// dispatched there, and never counted as a failure: it is reported
		// once as inapplicable and skipped before any store is opened.
		if a.RequiresBackend != nil {
			backend, ok := scopeBackends[target.ScopeRoot]
			if !ok {
				backend = orderScopeBackendFn(cityPath, target.ScopeRoot)
				scopeBackends[target.ScopeRoot] = backend
			}
			if !a.AppliesToBackend(backend) {
				m.reportInapplicable(a, target, backend)
				continue
			}
		}

		storeKey := orderStoreTargetKey(target)
		store, ok := stores[storeKey]
		if !ok {
			store, err = m.storeFn(target)
			if err != nil {
				logDispatchError(m.stderr, "gc: order dispatch: opening %s store for %s: %v", target.ScopeKind, a.ScopedName(), err)
				continue
			}
			stores[storeKey] = store
		}

		legacyStore, legacyOK := m.legacyCityStoreForTarget(cityPath, target, stores)
		if !legacyOK {
			continue
		}
		storesForGate, storeKeysForGate := m.gateStoresFor(cityPath, store, storeKey, legacyStore, func() bool { return m.orderPoursWork(ctx, a) })
		scoped := a.ScopedName()
		// NoWorkGate orders (pure probes/sweeps that track no beads) opt out of
		// BOTH open-work gates entirely. The gates exist to suppress re-dispatch
		// while bead work is in flight, which is meaningless for an order that
		// consumes no bead work; running them makes the order's dispatch
		// contingent on a Dolt read completing inside orderGateTimeout, so a slow
		// store times the gate out and skips the order every cycle (#2893
		// dispatch starvation -> stale cooldown cache -> fail-closed health).
		// These orders are still single-flight-bounded by their own cooldown
		// interval plus the synchronous tracking bead created below.
		if !a.NoWorkGate {
			if m.gateBackoffActive(scoped, now) {
				continue
			}
			hasOpenTracking, err := gateOpenWorkBounded(ctx, orderGateTimeout, scoped, func() (bool, error) {
				return trackingIndex.hasOpenTracking(storesForGate, storeKeysForGate, scoped)
			})
			if err != nil {
				if m.gateFailClosed(ctx, a, scoped, err) {
					if isGateContentionTimeout(err) {
						// Anchor to actual wall clock after the gate consumed its time
						// budget (the per-order bound OR the underlying store query
						// timing out, vp-gprv); using the tick-start 'now' would set a
						// deadline that has already passed. Backing off on the store-query
						// timeout too keeps a non-idempotent order from re-hammering a
						// contended Dolt every tick (#3688 #3770).
						m.setGateBackoff(scoped, time.Now().Add(orderGateBackoffDuration))
					}
					continue
				}
			}
			if hasOpenTracking {
				continue
			}
		}

		cand := &orderDispatchCandidate{
			idx: idx, order: a, scoped: scoped,
			target: target, store: store, storeKey: storeKey,
			gateStores: storesForGate, gateStoreKeys: storeKeysForGate,
		}
		cand.triggerOpts, cand.triggerErr = orderTriggerOptionsForTarget(cityPath, m.cfg, target, a)
		// Thread the dispatch tick's context into the condition check so a
		// shutdown, reload, or canceled tick interrupts a slow check promptly
		// instead of waiting out its (now operator-configurable) check_timeout.
		cand.triggerOpts.ConditionCtx = ctx
		candidates = append(candidates, cand)
	}

	m.prefetchConditionResults(candidates, now)

	// Phase 2: the fire loop, in three passes over the same candidates.
	//
	// A due condition order is not a sweep asking for its turn. Its check has
	// just reported that work is pending right now, which is the order system's
	// equivalent of a wake demand, and it already single-flights through the
	// open-tracking and open-work gates below and self-limits by its own check.
	// The budget exists to spread CLOCK-driven orders (cooldown/cron/event)
	// across ticks and to avoid a cold-start burst; rationing a due condition
	// order against sweeps defeats the trigger's whole purpose. On a city with
	// ~40 orders and a tick period well past every sweep's interval, the sweeps
	// are due at every tick and saturate the budget permanently, so a condition
	// order whose condition is true for a window shorter than a full rotation of
	// the cursor fires only by luck — maintainer-city's merge-queue order went
	// 11h without a dispatch that way, with no gate error and no suppression
	// event to show for it (ga-unaz7). Raising max_dispatches_per_tick only
	// moves that cliff.
	//
	// An order that declares reserved_dispatch fires in a lane of its own, so
	// that saturating the budget cannot crowd out a city's health probes. With
	// no budget there is nothing to reserve against, and the lane would only
	// add a cap, so those orders stay with the others.
	//
	// All three passes run the identical per-candidate body; only the budget
	// differs.
	var unbudgeted, reserved, budgeted []*orderDispatchCandidate
	for _, cand := range candidates {
		switch {
		case dueConditionCandidate(cand):
			unbudgeted = append(unbudgeted, cand)
		case cand.order.ReservedDispatch && m.maxDispatchesPerTick > 0:
			reserved = append(reserved, cand)
		default:
			budgeted = append(budgeted, cand)
		}
	}
	for _, cand := range unbudgeted {
		m.fireCandidate(ctx, cand, trackingIndex, &inFlight, cityPath, now)
	}
	m.fireReserved(ctx, reserved, trackingIndex, &inFlight, cityPath, now)
	for i, cand := range budgeted {
		if !m.fireCandidate(ctx, cand, trackingIndex, &inFlight, cityPath, now) {
			continue
		}
		if spendDispatchBudget(cand.idx) {
			m.logUnreachedCandidates(budgeted[i+1:])
			return
		}
	}
}

// maxReservedDispatchesPerTick caps the reserved lane: the dispatches one tick
// grants to reserved_dispatch orders on top of the ordinary budget.
const maxReservedDispatchesPerTick = 3

// fireReserved runs the reserved lane. It starts at the lane's own cursor, so
// that more reserved orders than slots take turns across ticks. It neither
// spends the ordinary budget nor moves its cursor, and slots it leaves unused
// are not handed to ordinary orders.
func (m *memoryOrderDispatcher) fireReserved(ctx context.Context, reserved []*orderDispatchCandidate, trackingIndex *orderDispatchTrackingIndex, inFlight *sync.WaitGroup, cityPath string, now time.Time) {
	total := len(m.aa)
	turn := func(cand *orderDispatchCandidate) int { return (cand.idx - m.nextReservedStart + total) % total }
	sort.Slice(reserved, func(i, j int) bool { return turn(reserved[i]) < turn(reserved[j]) })
	last, spent := 0, 0
	for _, cand := range reserved {
		if spent == maxReservedDispatchesPerTick {
			break
		}
		if m.fireCandidate(ctx, cand, trackingIndex, inFlight, cityPath, now) {
			last, spent = cand.idx, spent+1
		}
	}
	if spent > 0 {
		m.nextReservedStart = (last + 1) % total
	}
}

// dueConditionCandidate reports whether a candidate is a condition-triggered
// order whose check has already passed on this tick — the one class of order
// the per-tick dispatch budget does not ration.
//
// Branching on Trigger alone covers both spellings of the trigger: the scanner
// folds the deprecated `gate = "condition"` form into Order.Trigger
// (orders.orderDecode.normalized), and so does the override layer
// (config.OrderOverride.normalizeLegacyAliases), so no order reaches the
// dispatcher still carrying a Gate.
//
// The verdict comes from prefetchConditionResults, which evaluates exactly the
// condition candidates whose trigger env built cleanly. A nil result is a
// candidate whose verdict the fire body has yet to reach on its own — an
// unevaluated check, or a trigger-env failure whose tracking bead is an error
// record rather than a dispatch — and it stays on the budgeted path, so a city
// full of misconfigured condition orders cannot write a failure bead per order
// per tick.
func dueConditionCandidate(cand *orderDispatchCandidate) bool {
	return cand.order.Trigger == "condition" && cand.conditionResult != nil && cand.conditionResult.Due
}

// maxUnreachedOrderNames bounds the line below. A city with forty orders and a
// spent budget leaves most of them unreached, and the question the line
// answers — "is the budget the reason nothing fired?" — is answered by the
// count plus a sample, not by forty names.
const maxUnreachedOrderNames = 8

// logUnreachedCandidates emits the one line a tick that spent its budget owes an
// operator. Budget starvation used to be invisible: no gate error, no
// suppression event, nothing in the journal — the tick simply stopped part-way
// through the rotation and the next one started over from the cursor.
//
// unreached is the candidates the rotation never got to, which is not the same
// as a due-list: settling due-ness for the tail costs the per-order last-run and
// event-cursor reads the budget exists to avoid (#3201, ga-l7jdg). So the line
// claims only what the tick already knows for free — that these orders were not
// reached — and leaves the operator to judge whether the ones they expected to
// fire are among them before reaching for orders.max_dispatches_per_tick.
func (m *memoryOrderDispatcher) logUnreachedCandidates(unreached []*orderDispatchCandidate) {
	if len(unreached) == 0 {
		return
	}
	names := make([]string, 0, maxUnreachedOrderNames+1)
	for _, cand := range unreached {
		if len(names) == maxUnreachedOrderNames {
			names = append(names, fmt.Sprintf("(+%d more)", len(unreached)-maxUnreachedOrderNames))
			break
		}
		names = append(names, cand.scoped)
	}
	logDispatchError(m.stderr, "gc: order dispatch: per-tick budget %d spent; the rotation did not reach %d more order(s) this tick (due-ness not evaluated): %s",
		m.maxDispatchesPerTick, len(unreached), strings.Join(names, ", "))
}

// openWorkGateShut reports whether the wisp-aware open-work gate (#2921) is
// holding this order back because its previous dispatch's work is still moving.
//
// The gate read is bounded by our per-order timeout so a slow store cannot
// starve the orders behind it, and a timeout that fails closed also arms the
// per-order backoff. NoWorkGate orders skip the gate entirely (see the matching
// open-tracking skip in dispatch's phase 1).
func (m *memoryOrderDispatcher) openWorkGateShut(ctx context.Context, cand *orderDispatchCandidate, trackingIndex *orderDispatchTrackingIndex, now time.Time) bool {
	a := cand.order
	scoped := cand.scoped
	if a.NoWorkGate {
		return false
	}
	// An open root-only wisp holds the gate only while it is claimed or younger
	// than this order's root bound; past it the root is abandoned and the order
	// may pour again (see orderRunRootInFlightBound).
	abandoned := orderRootAbandoned(now, orderRunRootInFlightBound(a))
	hasOpenWork, err := gateOpenWorkBounded(ctx, orderGateTimeout, scoped, func() (bool, error) {
		return trackingIndex.hasOpenWork(cand.gateStores, cand.gateStoreKeys, scoped, m.wispRootHasOpenWork, abandoned, m.hasOpenWorkStrict)
	})
	if err != nil {
		if m.gateFailClosed(ctx, a, scoped, err) {
			if isGateContentionTimeout(err) {
				// Anchor to actual wall clock after the gate consumed orderGateTimeout;
				// using the tick-start 'now' would set a deadline that has already passed.
				m.setGateBackoff(scoped, time.Now().Add(orderGateBackoffDuration))
			}
			return true
		}
	}
	if hasOpenWork {
		// This skip is the one that can last forever: a wisp subtree
		// stalled in a store the recovery sweep does not search holds the
		// gate shut on every tick with nothing emitted (see
		// sweepStaleOrderTrackingAcrossStoresLimitMode). Counting the
		// streak and reporting it past a threshold makes that visible
		// without changing what the gate decides (ga-a6zy9).
		if payload, alert := m.noteOpenWorkSuppressed(scoped, now); alert {
			m.rec.Record(events.Event{
				Type:    events.OrderSuppressed,
				Actor:   "controller",
				Subject: scoped,
				Message: fmt.Sprintf("open-work gate has suppressed this order for %d consecutive dispatch checks since %s",
					payload.Consecutive, payload.FirstSuppressed),
				Payload: events.OrderSuppressedPayloadJSON(payload),
			})
		}
		return true
	}
	m.clearOpenWorkSuppression(scoped)
	return false
}

// fireCandidate evaluates one candidate's trigger, runs the gates that bound it
// and launches its dispatch.
//
// It reports whether the candidate consumed a dispatch: true when it wrote
// order-run evidence, either by launching the dispatch or by recording the
// trigger-env failure that stands in for one. Every other exit — undue, gated,
// suppressed, store error — reports false and costs the caller nothing.
//
// The budget is deliberately not this function's business. Both fire passes call
// it, so the gate logic exists once and the only difference between an
// unbudgeted condition order and a budgeted sweep is what the caller does with
// the answer.
func (m *memoryOrderDispatcher) fireCandidate(ctx context.Context, cand *orderDispatchCandidate, trackingIndex *orderDispatchTrackingIndex, inFlight *sync.WaitGroup, cityPath string, now time.Time) bool {
	a := cand.order
	target := cand.target
	store := cand.store
	storesForGate, storeKeysForGate := cand.gateStores, cand.gateStoreKeys
	scoped := cand.scoped

	// The fallback is a deliberate union over the gate's legs: an order's run
	// evidence is a tracking bead (orders class), a wisp or graph.v2 root
	// (graph class) or, for a v1 poured formula, a work-class molecule root on
	// the work leg gateStoresFor adds. Each leg is read by the run label, so a
	// class leg's read may select nothing there that another leg holds.
	baseLastRunFn := trackingIndex.lastRunFunc(storesForGate, storeKeysForGate,
		orders.LastRunFuncWithEventFallback(orders.LastRunAcross(orderFrontDoorsForStores(storesForGate)), m.ep))
	var lastRunErr error
	var lastRunFromCache bool
	lastRunFn := func(orderName string) (time.Time, error) {
		last, fromCache, err := m.cachedLastRun(orderName, storeKeysForGate, baseLastRunFn)
		if err != nil {
			lastRunErr = err
		}
		if fromCache {
			lastRunFromCache = true
		}
		return last, err
	}
	cursorFn := orders.CursorAcross(orderFrontDoorsForStores(storesForGate))
	var eventHead uint64
	if a.Trigger == "event" {
		cursor, _, err := bdCursorAcrossStores(a.ScopedName(), nil, storesForGate...)
		if err != nil {
			logDispatchError(m.stderr, "gc: order dispatch: reading event cursor for %s: %v", a.ScopedName(), err)
			return false
		}
		start, head, err := m.eventCheckStart(scoped, cursor)
		if err != nil {
			logDispatchError(m.stderr, "gc: order dispatch: reading event head for %s: %v", a.ScopedName(), err)
			return false
		}
		eventHead = head
		cursorFn = func(string) uint64 {
			return start
		}
	}
	triggerOpts := cand.triggerOpts
	if err := cand.triggerErr; err != nil {
		redacted := redactOrderEnvError(err, os.Environ())
		msg := fmt.Sprintf("building trigger env: %s", redacted)
		logDispatchError(m.stderr, "gc: order dispatch: building trigger env for %s: %s", a.ScopedName(), redacted)
		// Leave this open so the existing open-work gate suppresses repeat
		// ticks until the normal stale tracking sweep gives the order another try.
		trackingBead, createErr := m.orderFrontDoorFor(store).CreateRun(scoped, orders.RunOpts{Outcome: orders.RunOutcomeTriggerEnvFailed})
		if createErr != nil {
			logDispatchError(m.stderr, "gc: order dispatch: creating trigger env failure tracking bead for %s: %v", scoped, createErr)
		} else {
			m.rememberLastRun(scoped, storeKeysForGate, trackingBead.CreatedAt)
		}
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: a.ScopedName(),
			Message: msg,
		})
		return true
	}
	// A condition order's verdict was already computed by the parallel pass;
	// re-running it here would fork the check a second time.
	var result orders.TriggerResult
	if cand.conditionResult != nil {
		result = *cand.conditionResult
	} else {
		result = orders.CheckTriggerWithOptions(a, now, lastRunFn, m.ep, cursorFn, triggerOpts)
	}
	if lastRunErr != nil {
		logDispatchError(m.stderr, "gc: order dispatch: reading last run for %s: %v", a.ScopedName(), lastRunErr)
		return false
	}
	if !result.Due {
		// The streak counts consecutive refusals of a DUE order, so an
		// undue tick ends the episode. Without this a condition order that
		// wedges and then goes false freezes its streak forever: the next
		// refusal — possibly an unrelated incident weeks later — alerts on
		// its first tick, carrying a first_suppressed and a
		// suppressed_for_ms that span both episodes.
		//
		// Error and suspension exits deliberately do NOT clear. Those ticks
		// never consulted the gate, so they are not evidence it opened, and
		// resetting on them would let a flapping store hide a permanently
		// shut gate.
		m.clearOpenWorkSuppression(scoped)
		// A condition check killed by its deadline never proves its
		// condition, so the order silently never fires. Surface that
		// distinctly (normal "condition false" is not logged) so a check
		// outgrowing its budget is diagnosable instead of invisible
		// (ga-ocypq2). Raise the order's check_timeout to fix.
		if a.Trigger == "condition" && result.TimedOut {
			logDispatchError(m.stderr, "gc: order dispatch: %s %s — raise check_timeout if the check needs a slow store read", a.ScopedName(), result.Reason)
		}
		// An event check that could not read the log never proves that no
		// event matched: it is reported and moves nothing, and the next pass
		// reads the same events again.
		if a.Trigger == "event" {
			if result.ReadFailed {
				logDispatchError(m.stderr, "gc: order dispatch: %s %s", a.ScopedName(), result.Reason)
			} else {
				m.advanceEventFloor(scoped, eventHead)
			}
		}
		return false
	}
	if lastRunFromCache && orderTriggerUsesLastRun(a) {
		refreshedLastRun, err := baseLastRunFn(a.ScopedName())
		if err != nil {
			logDispatchError(m.stderr, "gc: order dispatch: refreshing last run for %s: %v", a.ScopedName(), err)
			return false
		}
		if refreshedLastRun.After(result.LastRun) {
			m.rememberLastRun(a.ScopedName(), storeKeysForGate, refreshedLastRun)
			refreshedLastRunFn := func(string) (time.Time, error) {
				return refreshedLastRun, nil
			}
			result = orders.CheckTriggerWithOptions(a, now, refreshedLastRunFn, m.ep, cursorFn, triggerOpts)
			if !result.Due {
				m.clearOpenWorkSuppression(scoped)
				return false
			}
		}
	}

	if m.openWorkGateShut(ctx, cand, trackingIndex, now) {
		return false
	}

	// Create the tracking bead (which suppresses re-fire on the next tick)
	// and launch the shared dispatch core. The webhook receiver fires the
	// same launchResolvedDispatch → dispatchOne path through the exported
	// seam, so a tick dispatch and a webhook dispatch run the identical core,
	// not two implementations. inFlight (this tick's WaitGroup) is reserved
	// before the launch and released via onDone; on a create failure nothing
	// launched, so it is released immediately to balance the reservation.
	//
	// Auto-triggered orders carry no args channel: vars/execEnv are nil.
	inFlight.Add(1)
	trackingBead, err := m.launchResolvedDispatch(ctx, store, target, a, cityPath, nil, nil, inFlight.Done)
	if err != nil {
		inFlight.Done()
		logDispatchError(m.stderr, "gc: order dispatch: creating tracking bead for %s: %v", scoped, err)
		return false
	}
	m.rememberLastRun(scoped, storeKeysForGate, trackingBead.CreatedAt)
	return true
}

// launchDispatchOne spawns dispatchOne with a context that cancels when
// EITHER the caller's tick ctx OR m.dispatchCtx is done — required so
// cancel() reaches goroutines whose tick ctx was context.Background().
// Falls back to the bare caller ctx when m.dispatchCtx is nil (test
// sites that don't initialize the cancel fields). onDone is invoked exactly
// once after dispatchOne returns — i.e. after this goroutine's final store
// call — so the caller can hold per-tick store handles open until the
// goroutine releases them (gascity#3157). A nil onDone is treated as a no-op.
func (m *memoryOrderDispatcher) launchDispatchOne(ctx context.Context, store beads.Store, target execStoreTarget, a orders.Order, cityPath, trackingID string, vars, execEnv map[string]string, onDone func()) {
	if onDone == nil {
		onDone = func() {}
	}
	if m.dispatchCtx == nil {
		go func() {
			defer onDone()
			m.runDispatchGuarded(ctx, store, target, a, cityPath, trackingID, vars, execEnv)
		}()
		return
	}
	mergedCtx, cancelMerged := context.WithCancel(ctx)
	stopAfter := context.AfterFunc(m.dispatchCtx, cancelMerged)
	go func() {
		// onDone runs last (registered first → LIFO), after dispatchOne has
		// returned, so the per-tick store-close barrier only fires once this
		// goroutine has made its final store call (gascity#3157).
		defer onDone()
		defer stopAfter()
		defer cancelMerged()
		m.runDispatchGuarded(mergedCtx, store, target, a, cityPath, trackingID, vars, execEnv)
	}()
}

// runDispatchGuarded runs dispatchOne with a panic boundary. A dispatch goroutine
// is detached from the request/tick that launched it — the webhook fast-ACK path
// in particular returns its HTTP response (past any recovery middleware) before
// this goroutine runs — so a panic here (e.g. while processing untrusted
// webhook-derived args) would otherwise crash the whole supervisor. dispatchOne's
// own defers close the tracking bead as the stack unwinds before recovery here;
// this boundary logs the panic and contains it to the single dispatch.
func (m *memoryOrderDispatcher) runDispatchGuarded(ctx context.Context, store beads.Store, target execStoreTarget, a orders.Order, cityPath, trackingID string, vars, execEnv map[string]string) {
	defer func() {
		if p := recover(); p != nil {
			logDispatchError(m.stderr, "gc: order %s: dispatch goroutine panic (tracking %s): %v", a.ScopedName(), trackingID, p)
		}
	}()
	m.dispatchOne(ctx, store, target, a, cityPath, trackingID, vars, execEnv)
}

// launchResolvedDispatch is the single fire path shared by the controller tick
// loop and the webhook dispatch seam (memoryOrderDispatcher.Dispatch). It writes
// the order-tracking bead that suppresses re-fire, registers the in-flight
// goroutine so drain can await outcome persistence, and launches dispatchOne.
// vars drive required-param validation and the formula ExpandVars channel;
// execEnv is the exec-env overlay (nil ⇒ vars) that untrusted callers
// pre-namespace for R4. onDone runs after the dispatch goroutine returns (the
// tick loop passes its per-tick store barrier; the seam passes its store-close).
// A caller tracking its own WaitGroup must register it before calling and
// release it in onDone (and, on a returned error, itself — nothing launched).
func (m *memoryOrderDispatcher) launchResolvedDispatch(ctx context.Context, store beads.Store, target execStoreTarget, a orders.Order, cityPath string, vars, execEnv map[string]string, onDone func()) (orders.OrderRun, error) {
	trackingRun, err := m.orderFrontDoorFor(store).CreateRun(a.ScopedName(), orders.RunOpts{})
	if err != nil {
		return orders.OrderRun{}, err
	}
	m.addInflight()
	onDone = m.trackInflightRun(trackingRun.ID, onDone)
	m.launchDispatchOne(ctx, store, target, a, cityPath, trackingRun.ID, vars, execEnv, onDone)
	return trackingRun, nil
}

// trackInflightRun records trackingID as running and returns onDone wrapped to
// drop it again before onDone runs. The launched goroutine calls it after
// dispatchOne has returned, so the id is dropped only once the dispatch's own
// tracking-bead close has been attempted: a bead that close failed to reach is
// then the stale watchdog's to recover.
func (m *memoryOrderDispatcher) trackInflightRun(trackingID string, onDone func()) func() {
	runs := m.inflightRunSet()
	runs.add(trackingID)
	return func() {
		runs.remove(trackingID)
		if onDone != nil {
			onDone()
		}
	}
}

// inflightRunSet returns the dispatcher's in-flight run set, creating it on
// first use.
func (m *memoryOrderDispatcher) inflightRunSet() *inflightRunSet {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.inflightRuns == nil {
		m.inflightRuns = &inflightRunSet{}
	}
	return m.inflightRuns
}

// carryInflightRunsFrom shares prev's in-flight run set with m, so the runs
// prev launched stay protected from the stale watchdog after m replaces it.
func (m *memoryOrderDispatcher) carryInflightRunsFrom(prev *memoryOrderDispatcher) {
	if m == nil || prev == nil {
		return
	}
	runs := prev.inflightRunSet()
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	m.inflightRuns = runs
}

// trackingRunInFlight reports whether the dispatch that owns trackingID is
// still running in this controller.
func (m *memoryOrderDispatcher) trackingRunInFlight(trackingID string) bool {
	if m == nil {
		return false
	}
	m.cacheMu.Lock()
	runs := m.inflightRuns
	m.cacheMu.Unlock()
	return runs.contains(trackingID)
}

// cancel signals all in-flight dispatchOne goroutines to terminate. Safe
// to call multiple times. Caller should follow with drain to wait for
// goroutine completion; dispatchOne's deferred cleanup writes the
// tracking-bead outcome before doneInflight signals drain.
func (m *memoryOrderDispatcher) cancel() {
	if m.dispatchCancel != nil {
		m.dispatchCancel()
	}
}

// addInflight increments the in-flight count and lazily creates the done
// signal. Called synchronously from dispatch, under the orders lane's passMu.
func (m *memoryOrderDispatcher) addInflight() {
	m.inflightMu.Lock()
	m.inflightN++
	if m.inflightN == 1 {
		m.inflightDone = make(chan struct{})
	}
	m.inflightMu.Unlock()
}

// doneInflight decrements the count and signals completion when the last
// goroutine finishes. Called from dispatchOne's deferred cleanup.
func (m *memoryOrderDispatcher) doneInflight() {
	m.inflightMu.Lock()
	m.inflightN--
	if m.inflightN == 0 && m.inflightDone != nil {
		close(m.inflightDone)
		m.inflightDone = nil
	}
	m.inflightMu.Unlock()
}

// drain blocks until all in-flight dispatchOne goroutines complete or ctx
// expires. It returns true when no work remains and returns immediately if
// nothing is in flight. When ctx expires, any still-running dispatches keep
// running (they will still write tracking-bead outcomes via ctx-unaware store
// calls); the startup sweep closes orphaned tracking beads on the next boot if
// drain did not have enough time to let them finish. The channel-signal design
// spawns no waiter goroutine and cannot leak state past return.
func (m *memoryOrderDispatcher) drain(ctx context.Context) bool {
	m.inflightMu.Lock()
	done := m.inflightDone
	m.inflightMu.Unlock()
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	case <-ctx.Done():
		return false
	}
}

func newOrderDispatchTrackingIndex(stderr io.Writer) *orderDispatchTrackingIndex {
	return &orderDispatchTrackingIndex{
		entries: make(map[string]map[string]orderTrackingSummary),
		errs:    make(map[string]error),
		stderr:  stderr,
	}
}

func (idx *orderDispatchTrackingIndex) hasOpenTracking(
	stores []beads.Store,
	storeKeys []string,
	scopedName string,
) (bool, error) {
	if idx == nil {
		return false, nil
	}
	for i, store := range stores {
		if store == nil {
			continue
		}
		entries, err := idx.entriesForStore(store, indexStoreKey(storeKeys, i))
		if err != nil {
			return false, err
		}
		if entries[scopedName].openTracking {
			return true, nil
		}
	}
	return false, nil
}

// hasOpenWork is the strict single-flight gate, served from the per-tick index.
//
// # What changed and why
//
// It used to end in `fallback(stores, scopedName)` — orders.Store.HasOpenWork,
// one live `Label: order-run:<scoped>` list per gate store — and the dispatch
// call site passed requireStrictFallback=true, so that fallback ran for EVERY
// due order on EVERY gate store, every tick. On maintainer-city, where a gate
// store was the remote work ledger at ~5.4s a query, that per-order multiplier
// was most of the 86s dispatch_orders leg (ga-l7jdg).
//
// The evidence it looked for is the same evidence the index now reads once per
// store: order-run-labeled beads, split into tracking records and wisp roots.
// So the gate's ANSWER is unchanged and its COST is a property of the store
// topology instead of the order count.
//
// The live fallback survives for exactly one case: a store whose index read
// FAILED. There the index knows nothing, and answering "no open work" from a
// hole is the duplicate-dispatch shape single-flight exists to prevent — so that
// store, alone, pays the old per-order read and its error still propagates.
//
// abandoned names open roots that no longer count as in-flight work (see
// orderRootAbandoned); it applies equally to indexed roots and to the fallback.
// nil means no age bound.
func (idx *orderDispatchTrackingIndex) hasOpenWork(
	stores []beads.Store,
	storeKeys []string,
	scopedName string,
	wispHasOpenWork func(beads.Store, beads.Bead) (bool, error),
	abandoned func(beads.Bead) bool,
	fallback func(beads.Store, string, func(beads.Bead) bool) (bool, error),
) (bool, error) {
	for i, store := range stores {
		if store == nil {
			continue
		}
		if idx == nil {
			open, err := fallback(store, scopedName, abandoned)
			if err != nil {
				return false, err
			}
			if open {
				return true, nil
			}
			continue
		}
		entries, err := idx.entriesForStore(store, indexStoreKey(storeKeys, i))
		if err != nil {
			// This store's index is a hole. Ask it directly rather than reading
			// the hole as an absence of work.
			open, ferr := fallback(store, scopedName, abandoned)
			if ferr != nil {
				return false, ferr
			}
			if open {
				return true, nil
			}
			continue
		}
		summary := entries[scopedName]
		if summary.openWorkTracking {
			return true, nil
		}
		if wispHasOpenWork == nil {
			continue
		}
		for _, root := range summary.openRoots {
			if abandoned != nil && abandoned(root) {
				continue
			}
			open, err := wispHasOpenWork(store, root)
			if err != nil {
				return false, err
			}
			if open {
				return true, nil
			}
		}
	}
	return false, nil
}

func (idx *orderDispatchTrackingIndex) lastRunFunc(
	stores []beads.Store,
	storeKeys []string,
	fallback orders.LastRunFunc,
) orders.LastRunFunc {
	return func(scopedName string) (time.Time, error) {
		if idx == nil {
			return fallback(scopedName)
		}
		var latest time.Time
		for i, store := range stores {
			last, err := idx.lastRunForStore(store, indexStoreKey(storeKeys, i), scopedName)
			if err != nil {
				return time.Time{}, err
			}
			if last.After(latest) {
				latest = last
			}
		}
		// The in-memory history index (limit orderTrackingHistoryIndexLimit,
		// newest-first) is authoritative for any recently-run order: a non-zero
		// entry is that order's true last run. Only a genuine index miss pays
		// the per-order fallback query. Without this gate, every cooldown/cron
		// order runs the fallback on each cold-cache (post-reload) dispatch —
		// N serial bd-queries that hang gc reload/gc doctor (#3201; residual of
		// #3191, which #3197's per-query cap bounded but did not eliminate).
		if latest.IsZero() && fallback != nil {
			return fallback(scopedName)
		}
		return latest, nil
	}
}

func (idx *orderDispatchTrackingIndex) lastRunForStore(store beads.Store, storeKey, scopedName string) (time.Time, error) {
	if store == nil {
		return time.Time{}, nil
	}
	entries, err := idx.historyEntriesForStore(store, storeKey)
	if err != nil {
		return time.Time{}, err
	}
	if summary, ok := entries[scopedName]; ok {
		return summary.lastRun, nil
	}
	return time.Time{}, nil
}

func (idx *orderDispatchTrackingIndex) historyEntriesForStore(store beads.Store, storeKey string) (map[string]orderTrackingSummary, error) {
	key := storeKey + "\x00history"
	idx.mu.Lock()
	if err, ok := idx.errs[key]; ok {
		idx.mu.Unlock()
		return nil, err
	}
	if entries, ok := idx.entries[key]; ok {
		idx.mu.Unlock()
		return entries, nil
	}
	idx.mu.Unlock()
	runs, err := orders.NewStore(beads.OrdersStore{Store: store}).RecentRunsAll(orderTrackingHistoryIndexLimit)
	if err != nil {
		wrapped := fmt.Errorf("listing order-tracking history: %w", err)
		idx.mu.Lock()
		idx.errs[key] = wrapped
		idx.mu.Unlock()
		return nil, wrapped
	}
	entries := make(map[string]orderTrackingSummary)
	for _, run := range runs {
		summary := entries[run.Scoped]
		if run.CreatedAt.After(summary.lastRun) {
			summary.lastRun = run.CreatedAt
		}
		entries[run.Scoped] = summary
	}
	// A sibling gate goroutine may have populated this key while we listed;
	// both computed the same result from the same store, so last writer wins.
	idx.mu.Lock()
	idx.entries[key] = entries
	idx.mu.Unlock()
	return entries, nil
}

func (idx *orderDispatchTrackingIndex) entriesForStore(store beads.Store, storeKey string) (map[string]orderTrackingSummary, error) {
	idx.mu.Lock()
	if err, ok := idx.errs[storeKey]; ok {
		idx.mu.Unlock()
		return nil, err
	}
	if entries, ok := idx.entries[storeKey]; ok {
		idx.mu.Unlock()
		return entries, nil
	}
	idx.mu.Unlock()
	// ONE read per store per tick, for every order at once.
	//
	// The label-per-order queries this replaces could not be batched — a
	// ListQuery matches one Label, and there are as many order-run labels as
	// there are orders — so the index reads the store's whole NON-CLOSED corpus
	// and folds it by label. IncludeClosed stays false and no Status is set,
	// which is exactly orders.Store.HasOpenWork's own question ("not closed"),
	// so a wisp root that has gone in_progress is still seen as work in flight.
	//
	// The cost trade is deliberate and is stated in round trips, the unit the
	// tick's latency is actually made of: one scan beats N label queries the
	// moment there is more than one order, and on the runtime plane the store
	// being scanned is the local infra binding (gateStoresFor takes the work
	// ledger off this list), where a scan is milliseconds.
	// Unsorted: the fold is a set membership question per order, so paying the
	// backend to order a whole open corpus would buy nothing. The tier is
	// TierBoth, which is what orders.Store.HasOpenWork has always asked — and
	// wider than OpenRuns' zero-value TierIssues, so a wisp-tier tracking bead
	// that used to be invisible to the first gate now suppresses it. Wider is the
	// safe direction for single-flight: it can only ever suppress a dispatch that
	// already had work in flight.
	items, err := beads.HandlesFor(store).Live.List(beads.ListQuery{
		AllowScan: true,
		TierMode:  beads.TierBoth,
	})
	if err != nil {
		wrapped := fmt.Errorf("listing order-run beads: %w", err)
		idx.mu.Lock()
		_, seen := idx.errs[storeKey]
		idx.errs[storeKey] = wrapped
		idx.mu.Unlock()
		if !seen {
			logDispatchError(idx.stderr, "gc: order dispatch: order-run index for store %s unavailable, falling back to one live gate read per order: %v", storeKey, wrapped)
		}
		return nil, wrapped
	}
	entries := make(map[string]orderTrackingSummary)
	for _, b := range items {
		// A plain bead carrying an order-run label is no run of the order
		// (orders.IsRunRecord, mc-v8g4p): it holds no single-flight.
		if b.Status == "closed" || !orders.IsRunRecord(b) {
			continue
		}
		tracking := orders.IsTrackingBead(b)
		for _, label := range b.Labels {
			scoped, ok := orders.ScopedFromRunLabel(label)
			if !ok {
				continue
			}
			summary := entries[scoped]
			switch {
			case tracking:
				summary.openWorkTracking = true
				if b.Status == "open" {
					summary.openTracking = true
				}
			default:
				summary.openRoots = append(summary.openRoots, b)
			}
			entries[scoped] = summary
		}
	}
	// A sibling gate goroutine may have populated this key while we listed;
	// both computed the same result from the same store, so last writer wins.
	idx.mu.Lock()
	idx.entries[storeKey] = entries
	idx.mu.Unlock()
	return entries, nil
}

func indexStoreKey(storeKeys []string, index int) string {
	if index >= 0 && index < len(storeKeys) && storeKeys[index] != "" {
		return storeKeys[index]
	}
	return fmt.Sprintf("store:%d", index)
}

func (m *memoryOrderDispatcher) legacyCityStoreForTarget(cityPath string, target execStoreTarget, stores map[string]beads.Store) (beads.Store, bool) {
	if !legacyOrderCityFallbackNeeded(cityPath, target) {
		return nil, true
	}
	legacyTarget := legacyOrderCityTarget(cityPath, m.cfg)
	key := orderStoreTargetKey(legacyTarget)
	if store, ok := stores[key]; ok {
		return store, true
	}
	store, err := m.storeFn(legacyTarget)
	if err != nil {
		logDispatchError(m.stderr, "gc: order dispatch: opening legacy city store for rig order fallback: %v", err)
		return nil, false
	}
	stores[key] = store
	return store, true
}

func (m *memoryOrderDispatcher) cachedLastRun(orderName string, storeKeys []string, read orders.LastRunFunc) (time.Time, bool, error) {
	key := orderHistoryCacheKey(orderName, storeKeys)
	m.cacheMu.Lock()
	if m.lastRunCache != nil {
		if last, ok := m.lastRunCache[key]; ok {
			m.cacheMu.Unlock()
			return last, true, nil
		}
	}
	m.cacheMu.Unlock()

	last, err := read(orderName)
	if err != nil {
		return time.Time{}, false, err
	}
	m.rememberLastRun(orderName, storeKeys, last)
	return last, false, nil
}

func (m *memoryOrderDispatcher) rememberLastRun(orderName string, storeKeys []string, last time.Time) {
	key := orderHistoryCacheKey(orderName, storeKeys)
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.lastRunCache == nil {
		m.lastRunCache = make(map[string]time.Time)
	}
	if existing, ok := m.lastRunCache[key]; !ok || existing.IsZero() || last.After(existing) {
		m.lastRunCache[key] = last
	}
}

// carryLastRunCacheFrom copies warm last-run entries from a previous
// dispatcher into this one, so a reload/rescan-triggered rebuild reuses them
// instead of cold-starting and re-querying every order (#3201). last-run times
// are historical truth unaffected by a config reload; entries only ever move
// forward. Callers invoke this after draining the previous dispatcher, when no
// goroutine still writes its cache.
func (m *memoryOrderDispatcher) carryLastRunCacheFrom(prev *memoryOrderDispatcher) {
	if m == nil || prev == nil {
		return
	}
	prev.cacheMu.Lock()
	defer prev.cacheMu.Unlock()
	if len(prev.lastRunCache) == 0 {
		return
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.lastRunCache == nil {
		m.lastRunCache = make(map[string]time.Time, len(prev.lastRunCache))
	}
	for key, last := range prev.lastRunCache {
		if existing, ok := m.lastRunCache[key]; !ok || last.After(existing) {
			m.lastRunCache[key] = last
		}
	}
}

// inapplicableReportSet is the set of orders already reported as
// inapplicable, keyed by scoped name and backend. Its zero value is ready to
// use and it is safe for concurrent use, so dispatchers that each live for
// less than a controller boot can share one.
type inapplicableReportSet struct {
	mu   sync.Mutex
	seen map[string]struct{}
}

// claim marks key reported and reports whether this is its first report.
func (r *inapplicableReportSet) claim(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, seen := r.seen[key]; seen {
		return false
	}
	if r.seen == nil {
		r.seen = make(map[string]struct{})
	}
	r.seen[key] = struct{}{}
	return true
}

// inapplicableReports returns the dispatcher's report set, creating it on
// first use.
func (m *memoryOrderDispatcher) inapplicableReports() *inapplicableReportSet {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.inapplicableReported == nil {
		m.inapplicableReported = &inapplicableReportSet{}
	}
	return m.inapplicableReported
}

// reportInapplicable records one order.inapplicable event for an order its
// scope's backend rules out, the first time this controller boot sees that
// order on that backend.
func (m *memoryOrderDispatcher) reportInapplicable(a orders.Order, target execStoreTarget, backend string) {
	scoped := a.ScopedName()
	if !m.inapplicableReports().claim(scoped + "\x00" + backend) {
		return
	}

	scope := "city"
	if target.ScopeKind == "rig" && target.RigName != "" {
		scope = "rig:" + target.RigName
	}
	m.rec.Record(events.Event{
		Type:    events.OrderInapplicable,
		Actor:   "controller",
		Subject: scoped,
		Message: fmt.Sprintf("%s: requires backend %s; %s scope uses %s, so it is not dispatched there",
			orderInapplicableLabel(backend), strings.Join(a.RequiresBackend, " or "), scope, backend),
		Payload: events.OrderInapplicablePayloadJSON(events.OrderInapplicablePayload{
			OrderName:       scoped,
			Scope:           scope,
			Backend:         backend,
			RequiresBackend: append([]string(nil), a.RequiresBackend...),
		}),
	})
}

// eventCheckStart returns the seq an event order's trigger check reads past,
// and the event head read before the check, which a check that matches
// nothing has read through (advanceEventFloor).
//
// cursor is the order's run cursor, the seq:<n> its last run stamped. The
// check starts at the larger of it and the order's floor, so it reads only
// the events recorded since its previous check. Without the floor, an order on
// an event that stays absent re-reads from its last run on every pass, and one
// that has never run re-reads the whole event history, every archive included.
//
// An order that has never run starts where the controller began watching it
// (watchEventOrders), however many passes its first check waits: an event
// recorded since then fires it, history recorded before then is not replayed.
// Floors and starts are memory only. A controller restart forgets them, so an
// order that has run resumes from its run cursor, catching up on events
// recorded while no controller watched, and one that has not starts where the
// new controller began watching.
func (m *memoryOrderDispatcher) eventCheckStart(scoped string, cursor uint64) (start, head uint64, err error) {
	if m.ep == nil {
		return cursor, 0, nil
	}
	head, err = m.ep.LatestSeq()
	if err != nil {
		return 0, 0, err
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	floor, seen := m.eventFloors[scoped]
	if !seen && cursor == 0 {
		floor = head
		if seed, watched := m.eventSeeds[scoped]; watched {
			floor = seed
		}
		if m.eventFloors == nil {
			m.eventFloors = make(map[string]uint64)
		}
		m.eventFloors[scoped] = floor
	}
	return max(cursor, floor), head, nil
}

// watchEventOrders records the event head as the start of every event order
// of this dispatcher: an order that has never run fires on the matching events
// recorded after it. A dispatcher is built when the controller starts, before
// it records controller.started, and again on every reload or rescan, where
// carryEventFloorsFrom hands an order the previous dispatcher already watched
// its earlier start, so only an order a rebuild adds starts at the rebuild's
// head. An order whose start could not be read starts at its first check.
func (m *memoryOrderDispatcher) watchEventOrders() {
	if m.ep == nil {
		return
	}
	var watched []string
	for i := range m.aa {
		if m.aa[i].Trigger == "event" {
			watched = append(watched, m.aa[i].ScopedName())
		}
	}
	if len(watched) == 0 {
		return
	}
	head, err := m.ep.LatestSeq()
	if err != nil {
		logDispatchError(m.stderr, "gc: order dispatch: reading the event head the event orders start from: %v; an event order that has never run starts at its first check instead", err)
		return
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.eventSeeds == nil {
		m.eventSeeds = make(map[string]uint64, len(watched))
	}
	for _, scoped := range watched {
		m.eventSeeds[scoped] = head
	}
}

// advanceEventFloor records that an event order's check matched nothing in
// the events through head, the head eventCheckStart read before the check:
// the order's next check starts there. Call it only for a check that read the
// log; one that failed (TriggerResult.ReadFailed) proves nothing.
func (m *memoryOrderDispatcher) advanceEventFloor(scoped string, head uint64) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if head <= m.eventFloors[scoped] {
		return
	}
	if m.eventFloors == nil {
		m.eventFloors = make(map[string]uint64)
	}
	m.eventFloors[scoped] = head
}

// carryEventFloorsFrom hands this dispatcher the event floors and starts of a
// previous one for the event orders it still has. Without them a reload or
// rescan would start an order that has never run at the rebuild's head,
// skipping the events recorded since the previous dispatcher's last check or,
// for an order it never checked, since it began watching, and would send an
// order that has run back to its run cursor. Entries carry by presence: a
// floor of 0, a first check that read an empty journal, is a floor.
func (m *memoryOrderDispatcher) carryEventFloorsFrom(prev *memoryOrderDispatcher) {
	if m == nil || prev == nil {
		return
	}
	prev.cacheMu.Lock()
	defer prev.cacheMu.Unlock()
	if len(prev.eventFloors) == 0 && len(prev.eventSeeds) == 0 {
		return
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	for i := range m.aa {
		if m.aa[i].Trigger != "event" {
			continue
		}
		scoped := m.aa[i].ScopedName()
		if seed, ok := prev.eventSeeds[scoped]; ok {
			if m.eventSeeds == nil {
				m.eventSeeds = make(map[string]uint64, len(prev.eventSeeds))
			}
			m.eventSeeds[scoped] = seed
		}
		floor, ok := prev.eventFloors[scoped]
		if !ok {
			continue
		}
		if cur, has := m.eventFloors[scoped]; has && cur >= floor {
			continue
		}
		if m.eventFloors == nil {
			m.eventFloors = make(map[string]uint64, len(prev.eventFloors))
		}
		m.eventFloors[scoped] = floor
	}
}

// carryInapplicableReportsFrom hands this dispatcher the report set of a
// previous one, so a reload or rescan does not announce again an order the
// previous one already reported: the report is once per controller boot. Call
// before this dispatcher reports anything; a set it already holds is replaced.
func (m *memoryOrderDispatcher) carryInapplicableReportsFrom(prev *memoryOrderDispatcher) {
	if m == nil || prev == nil {
		return
	}
	reports := prev.inapplicableReports()
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	m.inapplicableReported = reports
}

// gateBackoffActive reports whether the named order is in a gate-timeout
// backoff window. Call before either open-work gate to suppress re-entry after
// a prior timeout; the backoff expires naturally so the order resumes once the
// store recovers.
func (m *memoryOrderDispatcher) gateBackoffActive(key string, now time.Time) bool {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.gateBackoffUntil == nil {
		return false
	}
	until, ok := m.gateBackoffUntil[key]
	return ok && now.Before(until)
}

// setGateBackoff records a gate-timeout backoff for the named order. The
// backoff suppresses both open-work gates on every subsequent tick until the
// deadline passes (see gateBackoffActive). Only the latest/furthest deadline
// is retained.
func (m *memoryOrderDispatcher) setGateBackoff(key string, until time.Time) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.gateBackoffUntil == nil {
		m.gateBackoffUntil = make(map[string]time.Time)
	}
	if existing, ok := m.gateBackoffUntil[key]; !ok || until.After(existing) {
		m.gateBackoffUntil[key] = until
	}
}

// carryGateBackoffFrom copies non-expired gate-backoff entries from a previous
// dispatcher so a reload/rescan-triggered rebuild preserves active backoffs.
// now is used to filter out already-expired entries; only call after draining
// the previous dispatcher.
func (m *memoryOrderDispatcher) carryGateBackoffFrom(prev *memoryOrderDispatcher, now time.Time) {
	if m == nil || prev == nil {
		return
	}
	prev.cacheMu.Lock()
	defer prev.cacheMu.Unlock()
	if len(prev.gateBackoffUntil) == 0 {
		return
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.gateBackoffUntil == nil {
		m.gateBackoffUntil = make(map[string]time.Time, len(prev.gateBackoffUntil))
	}
	for key, until := range prev.gateBackoffUntil {
		if until.After(now) {
			if existing, ok := m.gateBackoffUntil[key]; !ok || until.After(existing) {
				m.gateBackoffUntil[key] = until
			}
		}
	}
}

// orderOpenWorkSuppression is one scoped order's run of consecutive open-work
// gate refusals. since anchors the run; lastAlert is what the repeat bound in
// noteOpenWorkSuppressed measures against.
type orderOpenWorkSuppression struct {
	consecutive int
	since       time.Time
	lastAlert   time.Time
}

// noteOpenWorkSuppressed advances the named order's consecutive open-work
// suppression streak and reports the streak plus whether it is time to emit an
// order.suppressed event.
//
// The emission is rate-bounded two ways, and both bounds matter. The FIRST
// alert waits for orderOpenWorkSuppressionAlertAfter consecutive refusals,
// because a gate that is shut for a few ticks is the gate doing its job — an
// order whose previous run is still in flight. Every alert AFTER that is bounded
// by wall clock, not by tick count: the next one waits
// orderOpenWorkSuppressionRepeat past the last. That is what keeps a
// permanently wedged order (suppressed on every tick, forever, by construction)
// from becoming an unbounded event stream, and it holds no matter how fast the
// controller ticks — a count-based repeat would tighten into a flood the moment
// the patrol interval or a poke-driven tick shortened the cycle.
//
// This OBSERVES; it never acts. Nothing here unsticks, force-closes, or
// re-dispatches the order — the streak is evidence for whoever reads the event
// bus, and recovery stays a human/agent decision.
func (m *memoryOrderDispatcher) noteOpenWorkSuppressed(scoped string, now time.Time) (events.OrderSuppressedPayload, bool) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.openWorkSuppression == nil {
		m.openWorkSuppression = make(map[string]orderOpenWorkSuppression)
	}
	state, ok := m.openWorkSuppression[scoped]
	if !ok || state.since.IsZero() {
		state = orderOpenWorkSuppression{since: now}
	}
	state.consecutive++

	alert := state.consecutive >= orderOpenWorkSuppressionAlertAfter &&
		(state.lastAlert.IsZero() || !now.Before(state.lastAlert.Add(orderOpenWorkSuppressionRepeat)))
	if alert {
		state.lastAlert = now
	}
	m.openWorkSuppression[scoped] = state

	return events.OrderSuppressedPayload{
		OrderName:       scoped,
		Consecutive:     state.consecutive,
		FirstSuppressed: state.since.UTC().Format(time.RFC3339),
		SuppressedForMS: now.Sub(state.since).Milliseconds(),
	}, alert
}

// clearOpenWorkSuppression drops the named order's suppression streak. Called
// whenever the open-work gate lets the order through, so the count is of
// CONSECUTIVE refusals and a later stall alerts on its own merits rather than
// inheriting an old streak.
func (m *memoryOrderDispatcher) clearOpenWorkSuppression(scoped string) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	delete(m.openWorkSuppression, scoped)
}

// carryOpenWorkSuppressionFrom copies open-work suppression streaks from a
// previous dispatcher so a reload/rescan-triggered rebuild does not restart
// them at zero — which would re-hide a permanently stalled order behind a city
// that rescans more often than the alert threshold. Only call after draining
// the previous dispatcher.
//
// Only streaks for orders THIS dispatcher still carries survive the copy, which
// is what bounds the map. clearOpenWorkSuppression is the sole delete site and
// it only ever names a live order, so an order that is removed, renamed,
// rescoped, disabled, or switched to no_work_gate while suppressed would
// otherwise leave an entry that no code path can reach again — carried forward
// unconditionally for the life of the process.
func (m *memoryOrderDispatcher) carryOpenWorkSuppressionFrom(prev *memoryOrderDispatcher) {
	if m == nil || prev == nil {
		return
	}
	prev.cacheMu.Lock()
	defer prev.cacheMu.Unlock()
	if len(prev.openWorkSuppression) == 0 {
		return
	}
	live := make(map[string]struct{}, len(m.aa))
	for i := range m.aa {
		live[m.aa[i].ScopedName()] = struct{}{}
	}
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.openWorkSuppression == nil {
		m.openWorkSuppression = make(map[string]orderOpenWorkSuppression, len(prev.openWorkSuppression))
	}
	for key, state := range prev.openWorkSuppression {
		if _, ok := live[key]; !ok {
			continue
		}
		if _, ok := m.openWorkSuppression[key]; !ok {
			m.openWorkSuppression[key] = state
		}
	}
}

func orderHistoryCacheKey(orderName string, storeKeys []string) string {
	return orderName + "\x00" + strings.Join(storeKeys, "\x00")
}

func orderTriggerUsesLastRun(a orders.Order) bool {
	return a.Trigger == "cooldown" || a.Trigger == "cron"
}

// dispatchOne runs a single order dispatch in its own goroutine.
// For exec orders, runs the script directly. For formula orders,
// instantiates a wisp. Emits events and updates the tracking bead.
//
// vars are the raw, param-named dispatch args: they drive required-param
// validation and the formula ExpandVars channel. execEnv is the exec-env
// overlay for exec orders (nil ⇒ fall back to vars). The webhook sink passes a
// namespaced execEnv (GC_WEBHOOK_ARG_*) so an untrusted payload can never shadow
// a controller-owned or static [order.env] key (R4); the tick loop and CLI pass
// nil (raw overlay), preserving existing semantics.
func (m *memoryOrderDispatcher) dispatchOne(ctx context.Context, store beads.Store, target execStoreTarget, a orders.Order, cityPath, trackingID string, vars, execEnv map[string]string) {
	// Defer order matters: doneInflight runs last, after Close makes the
	// tracking bead outcome observable to a waiting drain.
	defer m.doneInflight()
	// failure is the exec run's failure text ("" on success); the deferred close
	// stamps it into the tracking bead's close_reason.
	var failure string
	defer func() {
		// The tracking bead was born in the orders store, so its close has to
		// address that store: closing through the target scope on a split city
		// finds nothing, and the marker that suppresses re-dispatch stays open
		// forever.
		if err := closeOrderTrackingBead(ctx, m.ordersStoreFor(store), trackingID, orderTrackingCloseReason(failure)); err != nil {
			logDispatchError(m.stderr, "gc: order %s: closing tracking bead %s: %v", a.ScopedName(), trackingID, err)
		}
	}()

	scoped := a.ScopedName()

	// Refuse to fire when a declared-required param is absent from the dispatch
	// vars. The tracking bead was already created by the caller and is closed by
	// the deferred close above.
	if err := orders.ValidateRequiredParams(a, vars); err != nil {
		failure = err.Error()
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: err.Error(),
		})
		return
	}

	timeout := effectiveTimeout(a, m.maxTimeout)
	childCtx, cancel := withOrderTimeout(ctx, timeout)
	defer cancel()

	m.rec.Record(events.Event{
		Type:    events.OrderFired,
		Actor:   "controller",
		Subject: scoped,
	})

	if a.IsExec() {
		// dispatchExec is order-only: hand it the typed order front door so the
		// goroutine leaf has no raw beads.Store to misuse. Constructed here (the
		// per-order coordination point that still holds the raw store for the
		// target-scoped exec env) from the orders class store, which is the store
		// the tracking bead this leaf stamps was created in.
		front := m.orderFrontDoorFor(store)
		// The exec-env overlay is namespaced by an untrusted caller (webhook);
		// nil means use the raw vars (tick/CLI), preserving prior behavior.
		execOverlay := execEnv
		if execOverlay == nil {
			execOverlay = vars
		}
		failure = m.dispatchExec(childCtx, front, target, a, cityPath, trackingID, execOverlay)
	} else {
		m.dispatchWisp(childCtx, store, target, a, cityPath, trackingID, vars)
	}
}

func closeOrderTrackingBead(ctx context.Context, store beads.Store, trackingID, reason string) error {
	_, err := orders.NewStore(beads.OrdersStore{Store: store}).CloseRuns(ctx, []string{trackingID}, reason)
	return err
}

// orderTrackingCloseReason is the close_reason for a dispatched order's
// tracking bead: the completion sentence when failure is empty, otherwise a
// sentence that says the run failed and carries the failure. The failure can
// hold a script's raw output, and the reason travels as one argv word to bd:
// a NUL byte makes that spawn fail (EINVAL) and leaves the tracking bead open,
// so NUL is dropped and a byte sequence that is not UTF-8 becomes U+FFFD.
func orderTrackingCloseReason(failure string) string {
	if failure == "" {
		return completedOrderTrackingCloseReason
	}
	failure = strings.ToValidUTF8(strings.ReplaceAll(failure, "\x00", ""), "\uFFFD")
	return failedOrderTrackingCloseReasonPrefix + failure
}

// closeAndVerifyOrderTrackingBeads survives the WI-3 orders migration ONLY for
// the stale sweep, which stamps richer sweep-vocabulary metadata (order_tracking_sweep
// + initiator) that orders.Store.CloseRuns's close_reason-only signature does not
// carry. The close_reason-only sites moved onto CloseRuns.
//
// DRIFT GUARD: this retry loop is a deliberate twin of orders.Store.CloseRuns
// (orderTrackingCloseVerifyAttempts/orderTrackingCloseVerifyRetryDelay mirror
// closeVerifyAttempts/closeVerifyRetryDelay). Any change to the retry policy MUST
// land in both.
func closeAndVerifyOrderTrackingBeads(ctx context.Context, store beads.Store, ids []string, metadata map[string]string) (int, error) {
	ids = uniqueNonEmptyOrderTrackingIDs(ids)
	if len(ids) == 0 {
		return 0, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if store == nil {
		return 0, fmt.Errorf("order-tracking close: nil store")
	}

	closed := 0
	var lastErr error
	for attempt := 1; attempt <= orderTrackingCloseVerifyAttempts; attempt++ {
		n, err := store.CloseAll(ids, metadata)
		closed += n
		if closed > len(ids) {
			closed = len(ids)
		}
		if err != nil {
			lastErr = fmt.Errorf("closing order-tracking beads %s: %w", strings.Join(ids, ", "), err)
			if attempt < orderTrackingCloseVerifyAttempts {
				if waitErr := waitOrderTrackingCloseRetry(ctx); waitErr != nil {
					return closed, errors.Join(lastErr, waitErr)
				}
			}
			continue
		}
		openIDs, err := openOrderTrackingIDs(store, ids)
		if err != nil {
			lastErr = fmt.Errorf("verifying order-tracking close for %s: %w", strings.Join(ids, ", "), err)
			if attempt < orderTrackingCloseVerifyAttempts {
				if waitErr := waitOrderTrackingCloseRetry(ctx); waitErr != nil {
					return closed, errors.Join(lastErr, waitErr)
				}
			}
			continue
		}
		if len(openIDs) == 0 {
			return closed, nil
		}
		lastErr = fmt.Errorf("verifying order-tracking close: still open: %s", strings.Join(openIDs, ", "))
		if attempt < orderTrackingCloseVerifyAttempts {
			if waitErr := waitOrderTrackingCloseRetry(ctx); waitErr != nil {
				return closed, errors.Join(lastErr, waitErr)
			}
		}
	}
	return closed, lastErr
}

func waitOrderTrackingCloseRetry(ctx context.Context) error {
	timer := time.NewTimer(orderTrackingCloseVerifyRetryDelay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func uniqueNonEmptyOrderTrackingIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func openOrderTrackingIDs(store beads.Store, ids []string) ([]string, error) {
	var openIDs []string
	for _, id := range ids {
		b, err := store.Get(id)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			return openIDs, err
		}
		if b.Status != "closed" {
			openIDs = append(openIDs, id)
		}
	}
	return openIDs, nil
}

// dispatchExec runs an exec order's shell command. It returns the failure text
// when the command did not run or did not succeed, and "" otherwise.
func (m *memoryOrderDispatcher) dispatchExec(ctx context.Context, front *orders.Store, target execStoreTarget, a orders.Order, cityPath, trackingID string, vars map[string]string) string {
	scoped := a.ScopedName()
	outcome := orders.RunOutcomeExec
	var headSeq uint64
	var hasEventCursor bool
	if a.Trigger == "event" && m.ep != nil {
		var err error
		headSeq, err = m.ep.LatestSeq()
		if err != nil {
			errMsg := fmt.Sprintf("reading event cursor: %v", err)
			outcome = orders.RunOutcomeExecFailed
			logDispatchError(m.stderr, "gc: order dispatch: reading event cursor for %s: %v", scoped, err)
			if updateErr := front.SetOutcome(trackingID, outcome); updateErr != nil {
				logDispatchError(m.stderr, "gc: order %s: failed to label exec tracking bead %s: %v", scoped, trackingID, updateErr)
			}
			m.rec.Record(events.Event{
				Type:    events.OrderFailed,
				Actor:   "controller",
				Subject: scoped,
				Message: errMsg,
			})
			return errMsg
		}
		hasEventCursor = true
		// Event-triggered exec orders persist the cursor before the command
		// runs; otherwise a crash after the side effect can replay the event.
		if err := front.SetCursor(trackingID, scoped, orders.EventCursor(headSeq)); err != nil {
			logDispatchError(m.stderr, "gc: order %s: failed to label exec event cursor on tracking bead %s: %v", scoped, trackingID, err)
			outcome = orders.RunOutcomeExecFailed
			if updateErr := front.SetOutcome(trackingID, outcome); updateErr != nil {
				logDispatchError(m.stderr, "gc: order %s: failed to label exec tracking bead %s: %v", scoped, trackingID, updateErr)
			}
			m.rec.Record(events.Event{
				Type:    events.OrderFailed,
				Actor:   "controller",
				Subject: scoped,
				Message: fmt.Sprintf("exec tracking bead %s event cursor label failed for seq=%d: %v", trackingID, headSeq, err),
			})
			return fmt.Sprintf("event cursor label failed for seq=%d: %v", headSeq, err)
		}
	}

	env, err := orderExecEnvWithError(cityPath, m.cfg, target, a, vars)
	var output []byte
	var execErrMsg string
	// declared is the outcome file of a run that exited 0; its skipped/partial
	// declaration (if any) is reported after order.completed.
	var declared *orderOutcomeFile
	if err != nil {
		redactionEnv := append(os.Environ(), env...)
		redacted := redactOrderEnvError(err, redactionEnv)
		execErrMsg = "exec env failed: " + redacted
		outcome = orders.RunOutcomeExecEnvFailed
		logDispatchError(m.stderr, "gc: order exec %s env failed: %s", scoped, redacted)
	} else {
		outcomeFile, outcomeErr := newOrderOutcomeFile()
		if outcomeErr != nil {
			// The order still runs; it just has nowhere to declare a skip.
			logDispatchError(m.stderr, "gc: order %s: %v", scoped, outcomeErr)
		} else {
			env = append(env, outcomeFile.envEntry())
			defer func() {
				if err := outcomeFile.remove(); err != nil {
					logDispatchError(m.stderr, "gc: order %s: %v", scoped, err)
				}
			}()
		}
		output, err = m.execRun(ctx, a.Exec, target.ScopeRoot, env)
		if err == nil {
			declared = outcomeFile
		}
		if err != nil {
			redactionEnv := append(os.Environ(), env...)
			execErrMsg = execenv.RedactText(orderRunErrorText(ctx, err), redactionEnv)
			outcome = orders.RunOutcomeExecFailed
			logDispatchError(m.stderr, "gc: order exec %s failed: %s", scoped, execErrMsg)
			if len(output) > 0 {
				redactedOutput := execenv.RedactText(string(output), redactionEnv)
				logDispatchError(m.stderr, "gc: order exec %s output: %s", scoped, redactedOutput)
				// "exit status 1" alone tells nobody why. The command's own
				// diagnostic is the answer, so put it on the event too.
				execErrMsg += ": " + tailForOrderFailureEvent(redactedOutput)
			}
		}
	}

	// Label tracking bead with outcome via store (not CLI). For event execs,
	// cursor labels were already persisted before the command ran.
	if err := front.SetOutcome(trackingID, outcome); err != nil {
		logDispatchError(m.stderr, "gc: order %s: failed to label exec tracking bead %s: %v", scoped, trackingID, err)
		msg := fmt.Sprintf("exec tracking bead %s label failed: %v", trackingID, err)
		if hasEventCursor {
			msg = fmt.Sprintf("seq=%d: %s", headSeq, msg)
		}
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: msg,
		})
		// The run's own outcome stands: a command that exited 0 is not failed
		// by a bookkeeping label that did not stick.
		return execErrMsg
	}
	if execErrMsg != "" {
		if hasEventCursor {
			execErrMsg = fmt.Sprintf("seq=%d: %s", headSeq, execErrMsg)
		}
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: execErrMsg,
		})
		return execErrMsg
	}
	m.rec.Record(events.Event{
		Type:    events.OrderCompleted,
		Actor:   "controller",
		Subject: scoped,
	})
	if declared != nil {
		recordOrderOutcome(m.rec, m.stderr, scoped, declared)
	}
	return ""
}

// orderFormulaVars returns the vars an order's formula is invoked with. It
// gives a formula order the invocation context a targeted sling gives its
// formula (sling.BuildSlingFormulaVars): the dispatch args win, then the
// order rig's formula_vars, then the routing vars rig_name, binding_name and
// binding_prefix. The formula's own defaults apply last, in
// prepareOrderWispRecipe. The binding vars are set only when the order's
// source pack has exactly one binding in the order's scope: a pack imported
// under two bindings is discovered once, so its orders have no single one.
func orderFormulaVars(cfg *config.City, a orders.Order, args map[string]string) map[string]string {
	vars := make(map[string]string, len(args))
	for k, v := range args {
		vars[k] = v
	}
	if cfg == nil {
		return vars
	}
	setDefault := func(key, value string) {
		if _, explicit := vars[key]; !explicit {
			vars[key] = value
		}
	}
	if a.Rig != "" {
		for i := range cfg.Rigs {
			if cfg.Rigs[i].Name != a.Rig {
				continue
			}
			for k, v := range cfg.Rigs[i].FormulaVars {
				setDefault(k, v)
			}
			break
		}
	}
	setDefault("rig_name", a.Rig)
	if binding, ok := orderSourceBinding(cfg, a); ok {
		prefix := ""
		if binding != "" {
			prefix = binding + "."
		}
		setDefault("binding_name", binding)
		setDefault("binding_prefix", prefix)
	}
	return vars
}

// orderSourceBinding returns the import binding of the pack that declared the
// order, resolved the way qualifyOrderPool resolves a bare pool: agents of the
// order's scope (its rig, then the city) whose source is the order's pack,
// exact source first, then the two-component tail match. It reports false
// when no agent names the pack or when the pack has more than one binding.
func orderSourceBinding(cfg *config.City, a orders.Order) (string, bool) {
	hint := orderPoolSourceDirHint(a)
	if cfg == nil || hint == "" {
		return "", false
	}
	dirs := []string{a.Rig}
	if a.Rig != "" {
		dirs = append(dirs, "")
	}
	for _, dir := range dirs {
		for _, match := range []func(config.Agent, string) bool{agentSourceDirEqualsOrderHint, agentMatchesOrderSourceHint} {
			bindings := sourceBindingsMatchingOrderHint(cfg, dir, hint, match)
			switch len(bindings) {
			case 0:
				continue
			case 1:
				for binding := range bindings {
					return binding, true
				}
			default:
				return "", false
			}
		}
	}
	return "", false
}

// prepareOrderWispRecipe compiles an order's formula into a recipe and returns
// the resolved invocation vars alongside it. The caller must thread those vars
// into molecule.Instantiate; without them every {{var}} referencing a
// caller-supplied value renders empty on the instantiated beads (#4668).
func prepareOrderWispRecipe(ctx context.Context, store beads.WorkStore, a orders.Order, searchPaths []string, vars map[string]string) (*formula.Recipe, map[string]string, error) {
	inv, err := graphv2.PrepareInvocation(ctx, store, a.Formula, searchPaths, "", vars)
	if err != nil {
		return nil, nil, err
	}
	recipe, err := formula.CompileWithoutRuntimeVarValidation(ctx, a.Formula, searchPaths, inv.Vars)
	if err != nil {
		return nil, nil, err
	}
	return recipe, inv.Vars, nil
}

// stampOrderWispRuntimeVars records the resolved runtime vars on a graph.v2
// order wisp root (and any drain steps) so downstream fan-out recovers the
// caller-supplied values, mirroring the sling path's runtime-vars stamp. It
// deliberately omits the input-convoy and root-key identity metadata that the
// cook/sling stamps also write: order dispatch does not dedup wisps by root
// key, and stamping one would suppress legitimate repeat runs of a scheduled
// or event order. No-op for non-graph recipes or when no vars are supplied.
func stampOrderWispRuntimeVars(recipe *formula.Recipe, vars map[string]string) {
	if recipe == nil || len(recipe.Steps) == 0 || !graphroute.IsCompiledGraphWorkflow(recipe) {
		return
	}
	runtimeVars := graphv2.RuntimeVarsMetadata(vars)
	if runtimeVars == "" {
		return
	}
	root := &recipe.Steps[0]
	if root.Metadata == nil {
		root.Metadata = make(map[string]string)
	}
	root.Metadata[graphv2.RuntimeVarsMetadataKey] = runtimeVars
	for i := range recipe.Steps {
		if recipe.Steps[i].Metadata[beadmeta.KindMetadataKey] != beadmeta.KindDrain {
			continue
		}
		if recipe.Steps[i].Metadata == nil {
			recipe.Steps[i].Metadata = make(map[string]string)
		}
		recipe.Steps[i].Metadata[graphv2.RuntimeVarsMetadataKey] = runtimeVars
	}
}

func poolOrderRouteVisibilityWarning(a orders.Order, recipe *formula.Recipe) string {
	if strings.TrimSpace(a.Pool) == "" || formula.RecipeHasReadySurface(recipe) {
		return ""
	}
	return fmt.Sprintf("warning: pool order %q uses formula %q whose root is a molecule container, not Ready-visible work; scale-from-zero pools will not wake for this wisp. Convert the formula to phase=\"vapor\"/root-only or formulas v2 before routing it to a pool.", a.ScopedName(), a.Formula)
}

// poolOrderRouteVisibilityFailFast reports whether a pool order whose root is
// not Ready-visible must fail instead of warning. It applies only when the
// city opts in with [orders] strict_pool_route_visibility and the target pool
// scales from zero, because such a pool never wakes for the wisp.
func poolOrderRouteVisibilityFailFast(a orders.Order, recipe *formula.Recipe, cfg *config.City) bool {
	if cfg == nil || !cfg.Orders.StrictPoolRouteVisibility || poolOrderRouteVisibilityWarning(a, recipe) == "" {
		return false
	}
	qualified, err := qualifyOrderPool(a, cfg)
	if err != nil {
		return false
	}
	for i := range cfg.Agents {
		if cfg.Agents[i].QualifiedName() == qualified {
			return cfg.Agents[i].EffectiveMinActiveSessions() == 0
		}
	}
	return false
}

// applyOrderRecipeRouting decorates an order recipe before it is instantiated.
// The resolved store target is authoritative: order pool/step targets describe
// execution, while target.ScopeRoot describes the store that will own every
// graph bead and therefore which control dispatcher can claim its controls.
func applyOrderRecipeRouting(recipe *formula.Recipe, pool string, vars map[string]string, target execStoreTarget, store beads.Store, cityName, cityPath string, cfg *config.City) error {
	if recipe == nil {
		return fmt.Errorf("order recipe is nil")
	}
	if !graphroute.IsCompiledGraphWorkflow(recipe) {
		if strings.TrimSpace(pool) == "" {
			return nil
		}
		return applyGraphRouting(recipe, nil, pool, vars, "", "", "", store, cityName, cityPath, cfg)
	}
	if cfg == nil {
		return fmt.Errorf("formulas v2 order routing requires city config")
	}

	storeRef := workflowStoreRefForDir(target.ScopeRoot, cityPath, cityName, cfg)
	if storeRef == "" {
		return fmt.Errorf("formulas v2 order routing cannot identify store scope for %q", target.ScopeRoot)
	}
	scopeKind := strings.TrimSpace(target.ScopeKind)
	scopeRef := strings.TrimSpace(target.RigName)
	if scopeKind == "city" {
		scopeRef = strings.TrimSpace(cityName)
		if scopeRef == "" {
			scopeRef = config.EffectiveCityName(cfg, filepath.Base(cityPath))
		}
	}
	if strings.TrimSpace(pool) != "" {
		return applyGraphRouting(recipe, nil, pool, vars, scopeKind, scopeRef, storeRef, store, cityName, cityPath, cfg)
	}

	// With no order-level pool, every executable worker step must carry its own
	// target. Controls derive their execution lane from the worker graph and are
	// routed separately to the dispatcher that owns storeRef.
	routeVars := graphroute.GraphWorkflowRouteVars(recipe, vars)
	for i := range recipe.Steps {
		step := &recipe.Steps[i]
		if step.IsRoot || graphroute.IsWorkflowTopologyKind(step.Metadata[beadmeta.KindMetadataKey]) || graphroute.IsControlDispatcherKind(step.Metadata[beadmeta.KindMetadataKey]) {
			continue
		}
		if graphroute.GraphStepRouteTarget(step, routeVars) == "" {
			return fmt.Errorf("formulas v2 order step %q has no routing target; set order pool or gc.run_target", step.ID)
		}
	}
	// store is the caller's graph/scope store, not the sessions class: graphroute resolves session targets through it, as it always has (typed-store T9(b)).
	return graphroute.DecorateGraphWorkflowRecipeWithDefaultBinding(
		recipe,
		routeVars,
		"",
		scopeKind,
		scopeRef,
		storeRef,
		graphroute.GraphRouteBinding{},
		beads.SessionStore{Store: store},
		cityName,
		cfg,
		cliGraphrouteDeps(cityPath),
	)
}

func redactOrderEnvError(err error, env []string) string {
	if err == nil {
		return ""
	}
	return execenv.RedactText(err.Error(), env)
}

// graphStoreFor returns the store that owns the graph beads a dispatch is about
// to materialize, given the store the tick opened for the order's target.
//
// A wisp root and its steps are graph class, and on a split city the graph class
// is served by a different database than the order's own target store. Creating
// them through the target store puts graph beads in the work ledger under the
// work prefix, which the city's own convergence check then reads as graph beads
// stranded off their binding. When the routes relocate nothing — every
// single-store city — resolveGraphStore returns the exact store value it was
// handed, so the dispatch stays on the one store it always used, including the
// optional-capability assertions (GraphApplyFor, StorageCreateStore) the
// molecule create makes against it.
func (m *memoryOrderDispatcher) graphStoreFor(store beads.Store) beads.Store {
	return resolveGraphStore(m.storageRoutes, store, m.cfg, m.cityPath, m.rec)
}

// ordersStoreFor returns the store that owns the order-tracking bead a dispatch
// writes, given the store the tick opened for the order's target scope.
//
// The tracking bead is the ORDERS class — coordclass.ClassOrders is defined as
// "order-dispatch tracking beads (the order-tracking / order-run records that
// gate repeat order firing)" — and on a split city that class is served by a
// different database than the order's target scope, which is a work ledger.
// Creating tracking beads through the target store puts orders-class beads in
// the work ledger under the work prefix, which the city's own convergence check
// then reads as infrastructure beads stranded off their binding, and stranded is
// fatal to boot. When the routes relocate nothing — every single-store city —
// resolveOrderStore returns the exact store value it was handed, so the dispatch
// stays on the one store it always used.
func (m *memoryOrderDispatcher) ordersStoreFor(store beads.Store) beads.Store {
	return resolveOrderStore(m.storageRoutes, store, m.cfg, m.cityPath, m.rec)
}

// orderFrontDoorFor is the tracking-bead front door for a dispatch: the orders
// class store this city serves, wrapped as the typed order store. Every
// tracking-bead write and read in a dispatch goes through this one constructor,
// so the bead a dispatch creates and the bead its outcome/close writes address
// are the same bead in the same database by construction rather than by each
// call site remembering to route.
func (m *memoryOrderDispatcher) orderFrontDoorFor(store beads.Store) *orders.Store {
	return orders.NewStore(scopeStores(m.cityPath, m.storageRoutes, store).Orders())
}

// graphStoreKey is the gate/cooldown cache key for the graph store. It names the
// binding rather than the order's target scope, because one graph binding serves
// every scope: keying it per target would read the same database once per rig.
func (m *memoryOrderDispatcher) graphStoreKey() string {
	binding := ""
	if m.storageRoutes != nil {
		binding = m.storageRoutes.binding
	}
	if binding == "" {
		binding = "graph"
	}
	return "graph\x00" + binding
}

// ordersStoreKey is the gate/cooldown cache key for the orders store. Like
// graphStoreKey it names the binding rather than the order's target scope,
// because one orders binding serves every scope: keying it per target would read
// the same database once per rig.
func (m *memoryOrderDispatcher) ordersStoreKey() string {
	binding := ""
	if m.storageRoutes != nil {
		binding = m.storageRoutes.binding
	}
	if binding == "" {
		binding = "orders"
	}
	return "orders\x00" + binding
}

// gateStoresFor returns the stores an order's open-work gate, cooldown clock and
// event cursor read, with the cache key each one is memoized under.
//
// It is the order's target scope, the legacy city store when a rig order needs
// the fallback, and then the two infrastructure bindings that hold the order-run
// evidence a dispatch itself writes:
//
//   - GRAPH, because a dispatched wisp root carries the order's order-run label
//     and is created in the graph binding. A gate that misses it re-fires the
//     order while the previous wisp is still open.
//   - ORDERS, because the tracking bead carries the same label and IS the
//     single-flight marker, the cooldown clock and the cursor. A gate that
//     misses it never sees the marker its own dispatch just wrote.
//
// Both appends are guarded by store identity, so a city that relocates nothing
// gates on exactly the list it always did, and the whole-split shape this build
// serves — where one binding serves both classes — reads that binding once
// rather than twice per order per tick.
//
// # The runtime plane: the work legs come OFF a split city's gate
//
// Every read this list feeds — the open-work gate, the cooldown clock, the event
// cursor — is a read of ORDER-RUN EVIDENCE, and a dispatch writes that evidence
// through ordersStoreFor/graphStoreFor. On a split city both land in the
// binding, so the target scope and the legacy city store are legs that cannot
// hold the answer and are read anyway, once per order, per tick. On
// maintainer-city that leg is remote postgres at ~5.4s and it was most of the
// 86s dispatch_orders leg (ga-l7jdg; bd memory
// gascity-runtime-infra-store-invariant: a work-ledger read on the runtime plane
// is a misrouting bug by definition, not a cost to tune).
//
// So where a binding exists, this returns the binding legs ALONE. Where none
// does — every single-store city — the work store IS the infra store and the
// list is byte-identical to what it always was: the rule degrades to "the only
// store there is", never to "no store at all".
//
// What that gives up, and what still converges: a tracking bead left in the work
// ledger by a PRE-SPLIT dispatch is invisible to the gate. Nothing writes one
// there any more (ordersStoreFor routes the class), and the wide reader is
// untouched — runOrderTrackingSweepWatchdog still sweeps the city store and every
// rig, so the residue is closed on its own cadence rather than gating forever.
// The convergence lane does not narrow; only the latency lane does.
//
// # A work-class order keeps its target work leg
//
// A v1 POURED order formula is the one recipe whose molecule is work class, so
// the dispatch pours it into the order's target work store (dispatchWisp,
// moleculeClassStore) and its root carries the order-run label and the event
// cursor there. For such an order (poursWork) the target work store stays a
// gate leg on a split city too: without it the open-work gate re-fires while
// the run is still open, and the cooldown clock and the event cursor regress
// once the tracking bead is gone (R17). Every other order keeps the binding
// legs alone. poursWork is asked only when a binding exists, so a
// single-store city never compiles a formula to build its gate; nil means no.
func (m *memoryOrderDispatcher) gateStoresFor(cityPath string, store beads.Store, storeKey string, legacyStore beads.Store, poursWork func() bool) ([]beads.Store, []string) {
	workStores := []beads.Store{store}
	workKeys := []string{storeKey}
	if legacyStore != nil {
		workStores = append(workStores, legacyStore)
		workKeys = append(workKeys, orderStoreTargetKey(legacyOrderCityTarget(cityPath, m.cfg)))
	}
	var infraStores []beads.Store
	var infraKeys []string
	if graphStore := m.graphStoreFor(store); graphStore != nil && !storeListContains(workStores, graphStore) {
		infraStores = append(infraStores, graphStore)
		infraKeys = append(infraKeys, m.graphStoreKey())
	}
	if ordersStore := m.ordersStoreFor(store); ordersStore != nil &&
		!storeListContains(workStores, ordersStore) && !storeListContains(infraStores, ordersStore) {
		infraStores = append(infraStores, ordersStore)
		infraKeys = append(infraKeys, m.ordersStoreKey())
	}
	if len(infraStores) > 0 {
		if poursWork != nil && store != nil && !storeListContains(infraStores, store) && poursWork() {
			infraStores = append(infraStores, store)
			infraKeys = append(infraKeys, storeKey)
		}
		return infraStores, infraKeys
	}
	return workStores, workKeys
}

// orderPoursWork reports whether a's formula compiles to a work-class molecule,
// so its run evidence lands in the target work store (see gateStoresFor). The
// answer is memoized per order; every dispatch refreshes it from the recipe it
// actually poured (rememberOrderPoursWork), so an edited formula is picked up
// by the next run. An exec order pours nothing into the work store.
//
// A formula that does not compile here answers TRUE and is not memoized: the
// work leg then stays on the gate. Reading one store too many costs a read;
// reading one too few would miss a previous run's evidence (after a restart
// the memo is empty) and fire the order again.
func (m *memoryOrderDispatcher) orderPoursWork(ctx context.Context, a orders.Order) bool {
	if a.IsExec() || strings.TrimSpace(a.Formula) == "" {
		return false
	}
	scoped := a.ScopedName()
	now := time.Now()
	m.cacheMu.Lock()
	known, ok := m.poursWork[scoped]
	failedUntil := m.poursWorkFailedUntil[scoped]
	m.cacheMu.Unlock()
	if ok {
		return known
	}
	if now.Before(failedUntil) {
		return true
	}
	recipe, err := orderGateCompile(ctx, a.Formula, orderFormulaSearchPaths(m.cfg, a), nil)
	if err != nil {
		// Remembered briefly, as "keep the work leg", so a broken formula is
		// not recompiled every tick; never memoized as an answer.
		m.cacheMu.Lock()
		if m.poursWorkFailedUntil == nil {
			m.poursWorkFailedUntil = make(map[string]time.Time)
		}
		m.poursWorkFailedUntil[scoped] = now.Add(orderPoursWorkFailureTTL)
		m.cacheMu.Unlock()
		return true
	}
	pours := recipeCoordClass(recipe) == coordclass.ClassWork
	m.rememberOrderPoursWork(scoped, pours)
	return pours
}

// orderGateCompile compiles an order's formula for the gate's class question.
// Package var so tests can count compiles.
var orderGateCompile = formula.CompileWithoutRuntimeVarValidation

// orderPoursWorkFailureTTL is how long a formula that failed to compile for
// the gate is not recompiled. The gate keeps the work leg meanwhile.
var orderPoursWorkFailureTTL = 5 * time.Minute

func (m *memoryOrderDispatcher) rememberOrderPoursWork(scoped string, pours bool) {
	m.cacheMu.Lock()
	defer m.cacheMu.Unlock()
	if m.poursWork == nil {
		m.poursWork = make(map[string]bool)
	}
	m.poursWork[scoped] = pours
}

// storeListContains reports whether stores already holds this exact store, so a
// city whose classes collapse onto one store gates on one store rather than the
// same one twice.
func storeListContains(stores []beads.Store, want beads.Store) bool {
	for _, store := range stores {
		if store == want {
			return true
		}
	}
	return false
}

// sweepStoreListContains is storeListContains for a tracking-sweep store list,
// whose entries carry a scope label around the store. The comparison has to look
// through that wrapper: a bare identity check sees the label, decides the
// binding is absent, and sweeps it a second time — which in dry-run tells the
// operator twice as much work is stale as there is.
func sweepStoreListContains(stores []beads.Store, want beads.Store) bool {
	for _, store := range stores {
		if unwrapOrderTrackingSweepStore(store) == want {
			return true
		}
	}
	return false
}

// dispatchWisp instantiates a wisp from the order's formula.
func (m *memoryOrderDispatcher) dispatchWisp(ctx context.Context, store beads.Store, target execStoreTarget, a orders.Order, cityPath, trackingID string, vars map[string]string) {
	scoped := a.ScopedName()

	if err := ctx.Err(); err != nil {
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: orderRunErrorText(ctx, err),
		})
		m.orderFrontDoorFor(store).SetOutcome(trackingID, orders.RunOutcomeWispCanceled) //nolint:errcheck // best-effort
		return
	}

	// Capture event head before wisp creation for event triggers. Event runs
	// fail closed when the cursor cannot be read.
	var headSeq uint64
	if a.Trigger == "event" && m.ep != nil {
		var err error
		headSeq, err = m.ep.LatestSeq()
		if err != nil {
			errMsg := fmt.Sprintf("reading event cursor: %v", err)
			logDispatchError(m.stderr, "gc: order dispatch: reading event cursor for %s: %v", scoped, err)
			m.rec.Record(events.Event{
				Type:    events.OrderFailed,
				Actor:   "controller",
				Subject: scoped,
				Message: errMsg,
			})
			m.markTrackingFailure(store, trackingID, scoped, a, 0)
			return
		}
	}

	vars = orderFormulaVars(m.cfg, a, vars)
	searchPaths := orderFormulaSearchPaths(m.cfg, a)
	recipe, effectiveVars, err := prepareOrderWispRecipe(ctx, beads.WorkStore{Store: store}, a, searchPaths, vars)
	if err != nil {
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: orderRunErrorText(ctx, err),
		})
		m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
		return
	}
	// Same fix as `gc order run` (cmd_order.go): validate against the resolved
	// invocation vars (declared defaults applied), not the caller's raw --var
	// map. An empty Options drops them and reports every required var as
	// missing. On this path that is worse than on the manual one — the
	// controller fires unattended, so a cooldown/cron order using a required
	// var would fail on every tick with nobody reading the order.failed events.
	if err := molecule.ValidateRecipeRuntimeVars(recipe, molecule.Options{Vars: effectiveVars}); err != nil {
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: err.Error(),
		})
		m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
		return
	}
	if warning := poolOrderRouteVisibilityWarning(a, recipe); warning != "" {
		if poolOrderRouteVisibilityFailFast(a, recipe, m.cfg) {
			logDispatchError(m.stderr, "gc: order %s: %s", scoped, warning)
			m.rec.Record(events.Event{
				Type:    events.OrderFailed,
				Actor:   "controller",
				Subject: scoped,
				Message: warning,
			})
			m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
			return
		}
		logDispatchError(m.stderr, "gc: order %s: %s", scoped, warning)
	}

	var pool string
	if a.Pool != "" {
		pool, err = qualifyOrderPool(a, m.cfg)
		if err != nil {
			logDispatchError(m.stderr, "gc: order %s: %v", scoped, err)
			m.rec.Record(events.Event{
				Type:    events.OrderFailed,
				Actor:   "controller",
				Subject: scoped,
				Message: err.Error(),
			})
			m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
			return
		}
	}

	// The routing decoration resolves sessions and named targets, which live
	// with the graph class, so it reads through the graph store. The molecule
	// itself is poured below into the store its CLASS demands
	// (moleculeClassStore, as `gc order run` does): a graph.v2 pour or a
	// root-only wisp into the graph binding, a v1 POURED recipe — a molecule
	// container plus plain assigned steps, all work class — into the order's
	// target work store, where `gc hook` reads its steps (ga-fk1a5). Its root
	// carries the order's run evidence there, which is why the order gate keeps
	// that store as a leg for such an order (gateStoresFor). On a single-store
	// city every one of these is the same store.
	graphStore := m.graphStoreFor(store)

	// Route before instantiation. A routing failure must not leave an
	// unreachable graph in the store while reporting the order as completed.
	if err := applyOrderRecipeRouting(recipe, pool, vars, target, graphStore, m.cityName, cityPath, m.cfg); err != nil {
		logDispatchError(m.stderr, "gc: order %s: routing decoration failed: %v", scoped, err)
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: err.Error(),
		})
		m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
		return
	}

	// Same fix as `gc order run` (cmd_order.go): thread the resolved
	// invocation vars used for validation above into instantiation. An empty
	// Options here falls back to formula defaults only, so every {{var}}
	// referencing a caller-supplied value renders empty (or its default) on
	// the created bead text instead of the caller's value (#4668).
	stampOrderWispRuntimeVars(recipe, effectiveVars)

	moleculeStore := moleculeClassStore(recipe, store, graphStore)
	m.rememberOrderPoursWork(scoped, recipeCoordClass(recipe) == coordclass.ClassWork)
	cookResult, err := molecule.Instantiate(ctx, moleculeClassTarget(recipe, moleculeStore, moleculeStore), recipe, molecule.Options{Vars: effectiveVars})
	if err != nil {
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: orderRunErrorText(ctx, err),
		})
		m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
		return
	}
	rootID := cookResult.RootID
	if cookResult.GraphWorkflow {
		// Two classes, two stores: the graph store owns the root and its steps,
		// the work store owns the tracks edges of any input convoy the root
		// names. Wrapping one store as both legs reads the convoy out of the
		// ledger it does not live in. The tracked launch beads themselves may
		// be resident in a per-rig store, so the work leg routes launch reads
		// to the owning convoy store.
		if err := executionevent.EmitCurrent(m.rec, beads.GraphStore{Store: graphStore}, beads.WorkStore{Store: executionEmitStore(store, cityPath)}, rootID, "order-dispatch"); err != nil {
			logDispatchError(m.stderr, "gc: order %s: projecting execution facts for %s: %v", scoped, rootID, err)
		}
	}

	// Stamp the created wisp through the store contract rather than a raw
	// bd subprocess so controller dispatch stays provider-aware. The label goes
	// to the store that holds the root; orders.Store's mixed orders+graph reads
	// are what union it back with the tracking bead's own order-run evidence.
	update := beads.UpdateOpts{Labels: []string{"order-run:" + scoped}}
	if a.Trigger == "event" && m.ep != nil {
		update.Labels = append(update.Labels,
			fmt.Sprintf("order:%s", scoped),
			fmt.Sprintf("seq:%d", headSeq),
		)
	}
	if a.Pool != "" {
		update.Metadata = map[string]string{beadmeta.RoutedToMetadataKey: pool}
	}
	if err := moleculeStore.Update(rootID, update); err != nil {
		// Label failure is critical for duplicate-dispatch prevention.
		// Log and emit an event so operators can investigate.
		logDispatchError(m.stderr, "gc: order %s: failed to label wisp %s: %v", scoped, rootID, err)
		m.rec.Record(events.Event{
			Type:    events.OrderFailed,
			Actor:   "controller",
			Subject: scoped,
			Message: fmt.Sprintf("wisp %s created but label failed: %v", rootID, err),
		})
		m.markTrackingFailure(store, trackingID, scoped, a, headSeq)
		return
	}

	m.rec.Record(events.Event{
		Type:    events.OrderCompleted,
		Actor:   "controller",
		Subject: scoped,
	})

	// Label tracking bead with outcome.
	m.orderFrontDoorFor(store).SetOutcome(trackingID, orders.RunOutcomeWisp) //nolint:errcheck // best-effort
}

// orderRigSuspended reports whether the order targets a suspended rig.
// It derives the effective target rig from the qualified pool (after
// rig-prefix resolution) using the canonical ParseQualifiedName parser,
// then checks whether that rig is suspended.
func (m *memoryOrderDispatcher) orderRigSuspended(a orders.Order) bool {
	if m.cfg == nil {
		return false
	}
	qualified, err := qualifyOrderPool(a, m.cfg)
	if err != nil {
		return m.rigSuspendedByName(a.Rig)
	}
	rigName, _ := config.ParseQualifiedName(qualified)
	if rigName == "" {
		rigName = a.Rig
	}
	return m.rigSuspendedByName(rigName)
}

func (m *memoryOrderDispatcher) markTrackingFailure(store beads.Store, trackingID, scoped string, a orders.Order, headSeq uint64) {
	var cursor *orders.EventCursor
	if a.Trigger == "event" && headSeq > 0 {
		c := orders.EventCursor(headSeq)
		cursor = &c
	}
	front := m.orderFrontDoorFor(store)
	if err := front.MarkFailed(trackingID, scoped, orders.RunOutcomeWispFailed, cursor); err != nil {
		logDispatchError(m.stderr, "gc: order %s: failed to mark tracking bead %s as failed: %v", scoped, trackingID, err)
	}
}

func (m *memoryOrderDispatcher) rigSuspendedByName(rigName string) bool {
	if rigName == "" {
		return false
	}
	suspState, _ := loadSuspensionState(fsys.OSFS{}, m.cityPath)
	for i := range m.cfg.Rigs {
		if m.cfg.Rigs[i].Name == rigName {
			return suspensionstate.EffectiveRigSuspended(suspState, rigName, m.cfg.Rigs[i].EffectiveSuspendedOnStart())
		}
	}
	return false
}

// hasOpenWorkStrict reports whether any in-flight work exists for this
// order — either a dispatchOne goroutine still running, or a wisp whose
// step beads have not all been completed by the pool agent.
//
// Tracking beads carry both "order-run:<scoped>" and labelOrderTracking;
// dispatchOne closes them via defer when dispatch returns. An open
// tracking bead means a dispatchOne goroutine is in flight.
//
// Wisp root beads also carry "order-run:<scoped>" (so gc order history
// and the orders API feed can attribute the wisp to its order) but never
// carry labelOrderTracking. Molecule roots never auto-close when their
// step beads finish, so a leftover open root with all-closed children is
// orphan state — counting it would permanently block re-dispatch
// (ga-jra/ga-lo8c, where formula+pool orders stalled after a city restart
// because the first auto-fire's wisp root tripped this check). But a
// wisp root whose child step beads are still open IS in-flight work: the
// pool agent has not yet executed the wisp. Counting those prevents the
// cooldown gate from pouring duplicate wisps when the pool stalls
// (tr-kds01, where 24h-interval digest wisps accumulated because the
// pool never picked them up).
//
// Roots for which abandoned returns true are skipped. The dispatch gate passes
// orderRootAbandoned with the order's own bound, so a root-only wisp (no step
// beads; the root is the work) counts only while it is in_progress or younger
// than that bound. Without it an unclaimed root-only wisp left open by a
// stalled or restarted pool would hold the gate shut forever. A nil abandoned
// means no age bound.
func (m *memoryOrderDispatcher) hasOpenWorkStrict(store beads.Store, scopedName string, abandoned func(beads.Bead) bool) (bool, error) {
	// The order-run:<scoped> single-flight list is a MIXED orders+graph read:
	// the label rides both order-tracking beads (orders class) and wisp/molecule
	// roots (graph class). Route it through the two-class edge so a graph-store
	// split still unions both classes; on a single-store city the two legs wrap
	// the same store and the union deduplicates to one read (byte-identical). The
	// wisp-root subtree verdict stays graph-owned via the injected predicate.
	front := orders.NewStoreWithGraph(
		beads.OrdersStore{Store: store},
		beads.GraphStore{Store: store},
	)
	return front.HasOpenWork(scopedName, m.wispRootHasOpenWork, abandoned)
}

// orderRunRootInFlightFloor is the minimum age bound for an open root-only
// order wisp: younger than this it is in flight even for orders whose
// interval is short or absent (cron, condition, event).
const orderRunRootInFlightFloor = 30 * time.Minute

// orderRunRootInFlightBound returns how long an unclaimed open root-only wisp
// of order a counts as in flight: max(2 x the order's interval, 30m). Past
// it, the root is treated as abandoned (the pool never claimed it, or the
// city restarted under it) and the order may pour again.
func orderRunRootInFlightBound(a orders.Order) time.Duration {
	bound := orderRunRootInFlightFloor
	if iv := strings.TrimSpace(a.Interval); iv != "" {
		if d, err := time.ParseDuration(iv); err == nil && 2*d > bound {
			bound = 2 * d
		}
	}
	return bound
}

// orderRootOnlyWispInFlight reports whether an open root-only wisp still
// counts as in-flight order work: it is claimed (in_progress), or it is
// younger than bound. A non-positive bound or an unknown creation time keeps
// the conservative answer (in flight).
func orderRootOnlyWispInFlight(b beads.Bead, now time.Time, bound time.Duration) bool {
	if b.Status == "in_progress" {
		return true
	}
	if bound <= 0 || b.CreatedAt.IsZero() {
		return true
	}
	return now.Sub(b.CreatedAt) < bound
}

// orderRootAbandoned returns the predicate the open-work gate uses to skip
// abandoned roots: open root-only wisps that are no longer in flight at now
// under bound (orderRootOnlyWispInFlight). Every other root shape is never
// abandoned by age; its verdict stays with wispRootHasOpenWork.
func orderRootAbandoned(now time.Time, bound time.Duration) func(beads.Bead) bool {
	return func(b beads.Bead) bool {
		return isOrderRootOnlyWispCandidate(b) && !orderRootOnlyWispInFlight(b, now, bound)
	}
}

// wispRootHasOpenWork is the graph-owned half of the single-flight gate: given an
// open order-run:<scoped> bead that is NOT an order-tracking bead, it decides
// whether the wisp/molecule root still has open work. A root-only wisp counts as
// in-flight; a molecule root counts only if its subtree still has open
// descendants. It stays in the controller because the subtree walk is graph
// residual (molecule membership + graph traversal). The gate's age bound is
// applied before this is asked (orderRootAbandoned).
func (m *memoryOrderDispatcher) wispRootHasOpenWork(store beads.Store, b beads.Bead) (bool, error) {
	if !isOrderWispRootCandidate(b) {
		return false, nil
	}
	if isOrderRootOnlyWispCandidate(b) {
		return true, nil
	}
	hasOpenDescendants, err := storeHasOpenDescendants(store, b.ID, isTransientNotificationBead)
	if err != nil {
		return false, fmt.Errorf("checking open descendants of wisp %s: %w", b.ID, err)
	}
	return hasOpenDescendants, nil
}

func isOrderWispRootCandidate(b beads.Bead) bool {
	if beads.IsMoleculeType(b.Type) {
		return true
	}
	return b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWorkflow || b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWisp
}

func isOrderRootOnlyWispCandidate(b beads.Bead) bool {
	return b.Metadata[beadmeta.KindMetadataKey] == beadmeta.KindWisp && !beads.IsMoleculeType(b.Type)
}

// isTransientNotificationBead reports whether a bead is a short-lived delivery
// chore (a nudge or a mail/message) rather than substantive order work. Such
// beads inherit an order wisp's order-run label via the parent-child graph but
// are reaped on their own TTL, so they must not keep the single-flight open-work
// gate "open" and block the order from re-dispatching (#2893, de-noise).
func isTransientNotificationBead(b beads.Bead) bool {
	if beadmail.IsMessageBead(b) {
		return true
	}
	return b.Type == nudgeBeadType && beadLabelsContain(b.Labels, nudgeBeadLabel)
}

// storeHasOpenDescendants reports whether the wisp rooted at rootID still has
// any open descendant bead. It is storeOpenDescendantIDs reduced to a bool: the
// dispatch gate and the stale-wisp sweeper need only the answer, while the
// workflow delete guard also needs the ids so its refusal can name the steps.
func storeHasOpenDescendants(store beads.Store, rootID string, skip func(beads.Bead) bool) (bool, error) {
	open, err := storeOpenDescendantIDs(store, rootID, skip)
	return len(open) > 0, err
}

// storeOpenDescendantIDs returns the ids of the open descendant beads of the
// wisp rooted at rootID: every open member the molecule membership index
// reports, or, when the index reports none, the first open descendant the tree
// walk reaches. It first consults the molecule membership index:
// every descendant created by any growth path (initial pour, convoy Attach,
// fanout fragments, retry attempts) carries gc.root_bead_id == rootID, an
// invariant enforced in internal/molecule. A single metadata-filtered List
// therefore returns the whole membership set in one store round-trip, instead
// of the O(tree) per-node ParentID/DepList walk that spawned a bd subprocess
// per node and blew past the dispatch gate's time bound under Dolt write
// contention (#2893). The membership query's ownership predicate is exactly
// the walk's orderWispGraphDependentOwnedByRoot, so it is strictly at least as
// conservative as the walk — it can only ever report MORE open work, never
// less, and single-flight is never weakened.
//
// When skip is non-nil, an open member for which skip returns true is not
// treated as blocking open work — the gate passes isTransientNotificationBead so
// lingering nudge/mail chores don't wedge it; callers that want the raw
// descendant view (e.g. the stale-wisp sweeper) pass nil. Both the membership
// fast path and the walk fallback honor skip.
//
// When the fast path finds no open member (the membership set is empty,
// all-closed, or only partially stamped — a molecule can carry gc.root_bead_id
// on some steps while sibling ParentID-only steps are un-stamped), it falls
// back to the authoritative tree walk before reporting the root idle, so
// single-flight is never weakened for un-stamped or partial-stamp data.
func storeOpenDescendantIDs(store beads.Store, rootID string, skip func(beads.Bead) bool) ([]string, error) {
	reader := beads.HandlesFor(store).Live
	members, err := reader.List(beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
	if err != nil {
		return nil, fmt.Errorf("listing wisp members of %s: %w", rootID, err)
	}
	var open []string
	for _, b := range members {
		if b.ID == rootID || b.Status == "closed" {
			continue
		}
		if skip != nil && skip(b) {
			continue
		}
		open = append(open, b.ID)
	}
	if len(open) > 0 {
		return open, nil
	}
	// No OPEN stamped member found. An empty or all-closed membership set does
	// NOT prove the root is idle, because the index may be incomplete for a
	// partial-stamp molecule (some steps carry gc.root_bead_id, sibling
	// ParentID-only steps do not). Confirm with the authoritative walk before
	// reporting no open work, keeping single-flight safe. The fast path still
	// answers the common in-flight case (any open stamped member) in one
	// query; the walk runs only when no open member is found — i.e. for
	// orphan/just-completed roots.
	id, err := storeFirstOpenDescendantByWalk(store, rootID, skip)
	if err != nil || id == "" {
		return nil, err
	}
	return []string{id}, nil
}

// storeFirstOpenDescendantByWalk is the authoritative O(tree) traversal used as
// the fallback for roots whose descendants lack the gc.root_bead_id membership
// metadata. It returns the id of the first open descendant it reaches, or ""
// when there is none — it stops at the first hit because every level costs a
// store read. It is the historical storeHasOpenDescendants implementation. It
// includes closed intermediate nodes so nested molecule work remains visible
// after a direct child step has completed. Graph-v2 workflows can link children
// with dependency edges instead of ParentID, so descendants include
// parent-child/tracks/blocks dependents too. When skip is non-nil, an open
// child for which skip returns true is not treated as blocking open work (its
// subtree is still traversed).
func storeFirstOpenDescendantByWalk(store beads.Store, rootID string, skip func(beads.Bead) bool) (string, error) {
	seen := map[string]struct{}{rootID: {}}
	queue := []string{rootID}
	// ParentID queries and closed intermediate traversal require live reads:
	// CachingStore does not retain a complete closed-history parent view.
	reader := beads.HandlesFor(store).Live
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]

		children, err := orderWispParentChildren(reader, parentID)
		if err != nil {
			return "", err
		}
		for _, c := range children {
			if c.ID == "" || c.ID == rootID {
				continue
			}
			if _, ok := seen[c.ID]; ok {
				continue
			}
			seen[c.ID] = struct{}{}
			if c.Status != "closed" && (skip == nil || !skip(c)) {
				return c.ID, nil
			}
			queue = append(queue, c.ID)
		}

		children, err = orderWispGraphDependentChildren(reader, rootID, parentID)
		if err != nil {
			return "", err
		}
		for _, c := range children {
			if c.ID == "" || c.ID == rootID {
				continue
			}
			if _, ok := seen[c.ID]; ok {
				continue
			}
			seen[c.ID] = struct{}{}
			if c.Status != "closed" && (skip == nil || !skip(c)) {
				return c.ID, nil
			}
			queue = append(queue, c.ID)
		}
	}
	return "", nil
}

func orderWispMetadataDescendants(reader beads.LiveReader, rootID string, includeClosed bool) ([]beads.Bead, error) {
	rootID = strings.TrimSpace(rootID)
	if rootID == "" {
		return nil, nil
	}
	query := beads.ListQuery{
		Metadata:      map[string]string{beadmeta.RootBeadIDMetadataKey: rootID},
		IncludeClosed: includeClosed,
	}
	descendants, err := reader.List(query)
	if err != nil {
		return nil, fmt.Errorf("listing graph metadata descendants for %s: %w", rootID, err)
	}
	return descendants, nil
}

func orderWispParentChildren(reader beads.LiveReader, parentID string) ([]beads.Bead, error) {
	return reader.List(beads.ListQuery{
		ParentID:      parentID,
		IncludeClosed: true,
		TierMode:      beads.TierBoth,
	})
}

// Order-wisp traversal follows structural ParentID children and graph.v2
// ownership dependents because orders gate and close executable workflow work.
// This is intentionally narrower than generic dependency closure: molecule
// cleanup uses molecule metadata/ParentID, while wisp GC follows its own
// ownership policy for runtime garbage collection.
func orderWispDescendantChildren(reader beads.LiveReader, rootID, parentID string) ([]beads.Bead, error) {
	children, err := orderWispParentChildren(reader, parentID)
	if err != nil {
		return nil, err
	}
	graphChildren, err := orderWispGraphDependentChildren(reader, rootID, parentID)
	if err != nil {
		return nil, err
	}
	return append(children, graphChildren...), nil
}

func orderWispGraphDependentChildren(reader beads.LiveReader, rootID, parentID string) ([]beads.Bead, error) {
	parent, err := reader.Get(parentID)
	if errors.Is(err, beads.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("getting graph parent %s: %w", parentID, err)
	}
	if !orderWispMayHaveGraphDependents(parent) {
		return nil, nil
	}

	deps, err := reader.DepList(parentID, "up")
	if err != nil {
		return nil, fmt.Errorf("listing graph dependents for %s: %w", parentID, err)
	}
	children := make([]beads.Bead, 0, len(deps))
	for _, dep := range deps {
		if dep.IssueID == "" {
			continue
		}
		if !isOrderWispDescendantDepType(dep.Type) {
			continue
		}
		child, err := reader.Get(dep.IssueID)
		if errors.Is(err, beads.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("getting graph dependent %s: %w", dep.IssueID, err)
		}
		if !orderWispGraphDependentOwnedByRoot(child, rootID) {
			continue
		}
		children = append(children, child)
	}
	return children, nil
}

func orderWispGraphDependentOwnedByRoot(child beads.Bead, rootID string) bool {
	if child.ID == rootID {
		return true
	}
	return child.Metadata[beadmeta.RootBeadIDMetadataKey] == rootID
}

func orderWispMayHaveGraphDependents(bead beads.Bead) bool {
	if isOrderWispRootCandidate(bead) {
		return true
	}
	if bead.Metadata[beadmeta.RootBeadIDMetadataKey] != "" {
		return true
	}
	if bead.Metadata[beadmeta.StepRefMetadataKey] != "" {
		return true
	}
	if bead.Metadata[beadmeta.LogicalBeadIDMetadataKey] != "" {
		return true
	}
	return false
}

func isOrderWispDescendantDepType(depType string) bool {
	switch depType {
	case "parent-child", "tracks", "blocks":
		return true
	default:
		return false
	}
}

// orderGateTimeout bounds a single order's open-work gate. The strict gate
// walks an order's wisp subtree by spawning synchronous bd subprocesses
// (storeHasOpenDescendants); under Dolt write contention one heavy order's gate
// can block for minutes, and because dispatch iterates orders synchronously
// that stalls every LATER order (feeders, nudger, route-reclaim) on the same
// tick — the #2893 hang. Bounding the gate lets a slow order be skipped so
// the rest of the sweep proceeds. Package-level var so it is tunable and
// overridable in tests.
var orderGateTimeout = 8 * time.Second

// orderGateBackoffDuration is the suppression window set after a gate timeout,
// anchored to the actual wall clock at the moment the timeout fires (not the
// tick-start timestamp). It is intentionally larger than orderGateTimeout so
// the expensive gate query is genuinely skipped for a bounded span; an equal
// window would be consumed by the gate itself, yielding no real suppression.
var orderGateBackoffDuration = 24 * time.Second

const (
	// orderOpenWorkSuppressionAlertAfter is how many CONSECUTIVE open-work gate
	// refusals an order must accumulate before the first order.suppressed event.
	//
	// It is a tick count, not a duration, so the wall-clock grace it buys scales
	// with patrol_interval: ten minutes at the 30s default, and proportionally
	// more or less wherever that is tuned. A count is the right unit for the
	// thing being reported — twenty refusals is twenty pieces of evidence that
	// the gate is not opening, whatever the cadence — where a duration could
	// alert off two or three samples on a slow city.
	orderOpenWorkSuppressionAlertAfter = 20

	// orderOpenWorkSuppressionRepeat is the minimum wall-clock gap between
	// order.suppressed events for the same order WITHIN ONE STREAK. A stalled
	// order is suppressed on every tick forever, so this — not the tick count —
	// is what keeps a permanent stall from emitting per-tick.
	//
	// It is not a flat one-per-order-per-hour cap: clearing the streak drops
	// lastAlert with it, so a gate that cycles shut-for-20-ticks/open/shut can
	// alert once per cycle. That is the intended reading — each such alert
	// describes a genuine fresh streak — and the rate is still bounded below
	// one event per orderOpenWorkSuppressionAlertAfter ticks per order.
	orderOpenWorkSuppressionRepeat = time.Hour
)

// errGateTimeout marks an open-work gate error caused by the per-order
// bound elapsing (the #2893 contention case), as opposed to ctx cancel or a
// genuine store-read error. Only this case fails open for idempotent orders.
var errGateTimeout = errors.New("open-work gate timed out")

// gateOpenWorkBounded runs the open-work gate under a per-order timeout that
// also honors the dispatch context. On timeout (or cancellation) it returns an
// error; the caller resolves that error through gateFailClosed, which applies
// the per-order policy — non-idempotent orders are skipped (fail-closed) while
// idempotent ones dispatch anyway (fail-open). Either way a heavy gate never
// stalls the LATER orders on the tick (#2893). gate is invoked in a goroutine;
// on timeout that goroutine is left to finish on its own (its result is
// discarded via the buffered channel) rather than blocking the dispatch loop.
func gateOpenWorkBounded(ctx context.Context, timeout time.Duration, scoped string, gate func() (bool, error)) (bool, error) {
	type gateResult struct {
		has bool
		err error
	}
	done := make(chan gateResult, 1)
	go func() {
		has, err := gate()
		done <- gateResult{has: has, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.has, r.err
	case <-timer.C:
		return false, fmt.Errorf("open-work gate for %s timed out after %s; skipping this order so later orders still dispatch (see #2893): %w", scoped, timeout, errGateTimeout)
	case <-ctx.Done():
		return false, fmt.Errorf("open-work gate for %s aborted: %w", scoped, ctx.Err())
	}
}

// isGateContentionTimeout reports whether a gate error is a store-contention
// timeout that is safe to relax for idempotent orders. Two layers produce it:
// the per-order gate bound elapsing (errGateTimeout, #2893) and the underlying
// store/bd query itself timing out (beads.IsTimeoutError — e.g. the wisp-tier
// "bd list both tiers: bd query: timed out after 30s", vp-gprv). Both mean the
// gate could not complete because the store ran out of time, not because it
// read a definitive answer or hit a genuine failure. A canceled dispatch
// context and a real store-read error (parse/connection/"read failed") are NOT
// contention timeouts.
func isGateContentionTimeout(err error) bool {
	return errors.Is(err, errGateTimeout) || beads.IsTimeoutError(err)
}

// gateFailClosed decides whether an open-work gate error must block dispatch of
// this order, and logs the error. The blanket "skip on any gate error" was
// wrong: idempotent sweep orders (feeders, nudger, route-reclaim, the
// code-review-gate) are safe to double-dispatch, so a gate that times out under
// store contention must not starve them forever (#2893 #2', vp-gprv). Policy:
//   - dispatch context done (shutdown / tick deadline): always block — there is
//     no point dispatching into a canceled context.
//   - a gate contention TIMEOUT (the per-order bound errGateTimeout OR the
//     underlying store/bd query timing out, isGateContentionTimeout): a
//     non-idempotent order fails CLOSED (block, preserving single-flight); an
//     idempotent order fails OPEN (dispatch anyway), since its re-run is a
//     no-op. The store-query timeout is folded in here because it is the same
//     contention signal as the bound — before vp-gprv it reached this function
//     as a raw store error and blocked even idempotent orders, starving
//     code-review-gate fleet-wide whenever the wisp query timed out.
//   - any other gate error (e.g. a genuine store-read failure): always block.
//     Only a contention timeout is safe to relax; a real store/gate error is a
//     different signal where the conservative response is to fail CLOSED,
//     matching the pre-#2893 behavior.
//
// Failing open deliberately relaxes single-flight for idempotent orders: it may
// dispatch while a prior run is still in flight. That is safe by the
// idempotent contract (a duplicate run is a no-op) and each dispatch gets its
// own tracking bead, so there is no shared-bead close race. It is also bounded
// in practice — the cooldown trigger's rememberLastRun keeps an order from
// re-firing within its interval, which is far longer than a feeder run — so a
// genuinely concurrent second dispatch is rare, not per-tick. Re-adding an
// open-work check here would reintroduce the #2893 starvation this fixes.
func (m *memoryOrderDispatcher) gateFailClosed(ctx context.Context, a orders.Order, scoped string, err error) bool {
	logDispatchError(m.stderr, "gc: order dispatch: checking open work for %s: %v", scoped, err)
	if ctx.Err() != nil {
		return true
	}
	if a.Idempotent && isGateContentionTimeout(err) {
		logDispatchError(m.stderr, "gc: order dispatch: %s open-work gate timed out but order is idempotent; dispatching anyway (#2893, vp-gprv)", scoped)
		return false
	}
	return true
}

// sweepOrphanedOrderTracking closes any open order-tracking beads left
// behind by a previous controller instance. Returns the count of beads
// closed. This is non-fatal: dispatch proceeds even if the sweep fails.
func sweepOrphanedOrderTracking(store beads.Store) (int, error) {
	return sweepOrphanedOrderTrackingLimit(store, 0)
}

func sweepOrphanedOrderTrackingLimit(store beads.Store, limit int) (int, error) {
	// OrphanedOpenRuns lists the OPEN tracking beads across both tiers (new wisp
	// + legacy issues) and excludes the trigger-env-failure markers the open-work
	// gate intentionally keeps open.
	front := orders.NewStore(beads.OrdersStore{Store: store})
	runs, err := front.OrphanedOpenRuns()
	if err != nil {
		return 0, fmt.Errorf("listing order-tracking beads: %w", err)
	}
	if len(runs) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(runs))
	for _, run := range runs {
		ids = append(ids, run.ID)
		if limit > 0 && len(ids) >= limit {
			break
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	n, err := front.CloseRuns(context.Background(), ids, orphanedOrderTrackingCloseReason)
	if err != nil {
		return n, fmt.Errorf("closing orphaned order-tracking beads: %w", err)
	}
	return n, nil
}

func beadLabelsContain(labels []string, want string) bool {
	for _, label := range labels {
		if label == want {
			return true
		}
	}
	return false
}

type orderTrackingSweepResult struct {
	trackingClosed  int
	wispClosed      int
	trackingDeleted int
	storesSwept     int
	sweptStoreKeys  map[string]struct{}
}

type orderTrackingRetentionSweepResult struct {
	deleted int
	// storesSwept counts the stores whose expired runs were all checked
	// without an error.
	storesSwept int
	// cutShort labels each store the check budget ran out on before all of
	// its expired runs were checked, a store the sweep never reached
	// included. Their remaining runs wait for the next sweep.
	cutShort []string
}

type orderTrackingRetentionPolicy struct {
	deleteAfterClose time.Duration
	retainLast       int
	// checkUntil bounds how long sweepClosedOrderTrackingRetention keeps
	// checking candidates; zero means no limit. It is set by the caller
	// (orderTrackingRetentionPolicyForSweep), never derived from a clock
	// inside the sweep itself.
	checkUntil time.Time
}

// budgetSpent reports whether the policy's check budget, if it has one, has
// run out on the retention sweep's wall clock (orderTrackingRetentionNow).
// The sweep asks between candidate checks, so the budget bounds when checking
// stops, not how long an in-flight check, store read or chunk delete takes.
func (p orderTrackingRetentionPolicy) budgetSpent() bool {
	return !p.checkUntil.IsZero() && !orderTrackingRetentionNow().Before(p.checkUntil)
}

func orderTrackingRetentionPolicyForConfig(cfg *config.City) orderTrackingRetentionPolicy {
	policy := orderTrackingRetentionPolicy{
		deleteAfterClose: defaultOrderTrackingDeleteAfterClose,
		retainLast:       minClosedOrderTrackingRetained,
	}
	if cfg == nil {
		return policy
	}
	if configured, ok := cfg.Beads.Policies[orderTrackingBeadPolicyName]; ok {
		if duration := configured.DeleteAfterCloseDuration(); duration > 0 {
			policy.deleteAfterClose = duration
		}
	}
	return policy
}

// orderTrackingRetentionPolicyForSweep is orderTrackingRetentionPolicyForConfig
// plus the command's check budget (--check-budget): a positive budget sets
// checkUntil to start plus budget, so the retention sweep stops checking
// candidates by then; zero leaves the sweep to run to completion. start is the
// command's own start on the sweep's wall clock (orderTrackingRetentionNow),
// not a clock read inside the sweep, so every store the sweep visits shares
// the one budget.
func orderTrackingRetentionPolicyForSweep(cfg *config.City, start time.Time, budget time.Duration) orderTrackingRetentionPolicy {
	policy := orderTrackingRetentionPolicyForConfig(cfg)
	if budget > 0 {
		policy.checkUntil = start.Add(budget)
	}
	return policy
}

// sweepStaleOrderTracking closes open order-tracking beads whose creation
// timestamp is older than staleAfter. When onlyOrders is non-empty, it only
// closes tracking beads for those scoped order names.
func sweepStaleOrderTracking(store beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string) (int, error) {
	result, err := sweepStaleOrderTrackingWithOptionsLimit(store, now, staleAfter, onlyOrders, initiator, false, 0)
	return result.trackingClosed, err
}

func sweepStaleOrderTrackingLimit(store beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, limit int) (int, error) {
	result, err := sweepStaleOrderTrackingWithOptionsLimit(store, now, staleAfter, onlyOrders, initiator, false, limit)
	return result.trackingClosed, err
}

// staleTrackingRead names the read a stale order-tracking sweep lists its
// candidates with.
type staleTrackingRead int

const (
	// staleTrackingReadNotClosed lists every not-closed tracking bead
	// (orders.Store.StaleNotClosedRuns): the set the strict open-work gate
	// counts, a tracking bead parked by hand included. It is the on-demand
	// sweep's read, and the watchdog's on its first pass and then once every
	// orderTrackingSweepWatchdogNotClosedInterval.
	staleTrackingReadNotClosed staleTrackingRead = iota
	// staleTrackingReadOpenInProgress lists only the open and in_progress ones
	// (orders.Store.StaleOpenRuns): every backing selects those exactly, so a
	// native Dolt store decodes no closed row for it. It is the read of the
	// watchdog's other 30 s passes.
	staleTrackingReadOpenInProgress
)

// runs lists the stale tracking runs this read selects at or before cutoff.
func (r staleTrackingRead) runs(front *orders.Store, cutoff time.Time) ([]orders.OrderRun, error) {
	if r == staleTrackingReadOpenInProgress {
		return front.StaleOpenRuns(cutoff)
	}
	return front.StaleNotClosedRuns(cutoff)
}

func sweepStaleOrderTrackingAcrossStores(stores []beads.Store, wispStore beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, includeWispSubtrees bool) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingAcrossStoresLimit(stores, wispStore, now, staleAfter, onlyOrders, orderTrackingSweepMetadataInitiator, includeWispSubtrees, 0, staleTrackingReadNotClosed, nil)
}

// sweepStaleOrderTrackingAcrossStoresLimit applies limit only to
// order-tracking bead closes. Wisp subtree recovery is operator-scoped by
// order name and closes complete stale subtrees when explicitly requested.
// inFlight, when non-nil, names the tracking ids whose dispatch is still
// running in this process; the sweep leaves those open however old they are.
func sweepStaleOrderTrackingAcrossStoresLimit(stores []beads.Store, wispStore beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, includeWispSubtrees bool, limit int, read staleTrackingRead, inFlight func(trackingID string) bool) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingAcrossStoresLimitMode(stores, wispStore, now, staleAfter, onlyOrders, initiator, includeWispSubtrees, limit, false, read, inFlight)
}

func sweepStaleOrderTrackingAcrossStoresDryRun(stores []beads.Store, wispStore beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, includeWispSubtrees bool) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingAcrossStoresLimitMode(stores, wispStore, now, staleAfter, onlyOrders, orderTrackingSweepMetadataInitiator, includeWispSubtrees, 0, true, staleTrackingReadNotClosed, nil)
}

// sweepStaleOrderTrackingAcrossStoresLimitMode sweeps two coordination classes,
// and wispStore is what keeps them apart.
//
// stores are the per-scope ORDER/work stores that own the tracking beads.
// wispStore, when non-nil, is the separate binding this city serves the GRAPH
// class from — where dispatchWisp now creates order wisp roots and where the
// single-flight gate now reads them. The force-close that releases a stalled
// wisp has to look in the same place: a wisp-subtree sweep aimed at the work
// stores finds no "order-run:<name>" root, reports wispClosed: 0, and leaves
// hasOpenWorkStrict suppressing the order on every tick forever, with no
// gc-level recovery left.
//
// nil means the two classes share a store — every city that relocates nothing —
// and the wisp half then runs inside the per-store loop exactly where it always
// did, once per scope.
//
// A non-nil wispStore ADDS a place to look; it does not move the search. The
// per-scope stores keep their wisp half because a converged split city holds
// wisp roots in both classes: every subtree born before cutover stayed in the
// work ledger, and `gc order run` still mints its root through the unrouted
// scope store. Those roots hold their order's gate shut just as hard — the gate
// federates over both stores — so trading the work half for the graph half only
// swaps which stalled wisp has no recovery.
//
// The binding is swept once, outside the loop, because it is city-level rather
// than per-scope: sweeping it once per scope would re-close the same subtrees
// and multiply the reported count. When it is itself one of the swept stores the
// loop has already covered it, and the hoisted pass is skipped for the same
// count-once reason.
func sweepStaleOrderTrackingAcrossStoresLimitMode(stores []beads.Store, wispStore beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, includeWispSubtrees bool, limit int, dryRun bool, read staleTrackingRead, inFlight func(trackingID string) bool) (orderTrackingSweepResult, error) {
	if staleAfter <= 0 {
		return orderTrackingSweepResult{}, fmt.Errorf("stale-after must be positive")
	}
	if includeWispSubtrees && len(onlyOrders) == 0 {
		return orderTrackingSweepResult{}, fmt.Errorf("include-wisps requires at least one order name")
	}
	perStoreWisps := includeWispSubtrees
	result := orderTrackingSweepResult{}
	var errs []error
	for i, store := range stores {
		if store == nil {
			continue
		}
		remainingLimit := 0
		if limit > 0 {
			remainingLimit = limit - result.trackingClosed
			if remainingLimit <= 0 {
				break
			}
		}
		partial, err := sweepStaleOrderTrackingWithOptionsLimitMode(store, now, staleAfter, onlyOrders, initiator, perStoreWisps, remainingLimit, dryRun, read, inFlight)
		result.trackingClosed += partial.trackingClosed
		result.wispClosed += partial.wispClosed
		if err != nil {
			errs = append(errs, fmt.Errorf("sweeping order-tracking %s: %w", orderTrackingSweepStoreLabel(store, i), err))
			continue
		}
		result.storesSwept++
		if key := orderTrackingSweepStoreKey(store); key != "" {
			if result.sweptStoreKeys == nil {
				result.sweptStoreKeys = make(map[string]struct{})
			}
			result.sweptStoreKeys[key] = struct{}{}
		}
	}
	if includeWispSubtrees && wispStore != nil && !sweepStoreListContains(stores, wispStore) {
		n, err := sweepStaleOrderWispSubtreesMode(wispStore, now.Add(-staleAfter), onlyOrders, initiator, dryRun)
		result.wispClosed += n
		if err != nil {
			errs = append(errs, fmt.Errorf("sweeping order wisp subtrees in the graph binding: %w", err))
		}
	}
	return result, errors.Join(errs...)
}

func orderTrackingSweepStoreKey(store beads.Store) string {
	type keyed interface {
		orderTrackingSweepKey() string
	}
	if keyedStore, ok := store.(keyed); ok {
		return strings.TrimSpace(keyedStore.orderTrackingSweepKey())
	}
	return ""
}

func orderTrackingSweepStoreLabel(store beads.Store, index int) string {
	type labeled interface {
		orderTrackingSweepLabel() string
	}
	if labeledStore, ok := store.(labeled); ok {
		if label := strings.TrimSpace(labeledStore.orderTrackingSweepLabel()); label != "" {
			return label
		}
	}
	return fmt.Sprintf("store %d", index+1)
}

// sweepStaleOrderTrackingWithOptionsLimit applies limit only to
// order-tracking bead closes. Wisp subtree recovery is order-scoped and closes
// complete stale subtrees when includeWispSubtrees is set.
func sweepStaleOrderTrackingWithOptionsLimit(store beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, includeWispSubtrees bool, limit int) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingWithOptionsLimitMode(store, now, staleAfter, onlyOrders, initiator, includeWispSubtrees, limit, false, staleTrackingReadNotClosed, nil)
}

func sweepStaleOrderTrackingWithOptionsLimitDryRun(store beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, includeWispSubtrees bool, limit int) (orderTrackingSweepResult, error) {
	return sweepStaleOrderTrackingWithOptionsLimitMode(store, now, staleAfter, onlyOrders, initiator, includeWispSubtrees, limit, true, staleTrackingReadNotClosed, nil)
}

func sweepStaleOrderTrackingWithOptionsLimitMode(store beads.Store, now time.Time, staleAfter time.Duration, onlyOrders map[string]struct{}, initiator string, includeWispSubtrees bool, limit int, dryRun bool, read staleTrackingRead, inFlight func(trackingID string) bool) (orderTrackingSweepResult, error) {
	if staleAfter <= 0 {
		return orderTrackingSweepResult{}, fmt.Errorf("stale-after must be positive")
	}
	if includeWispSubtrees && len(onlyOrders) == 0 {
		return orderTrackingSweepResult{}, fmt.Errorf("include-wisps requires at least one order name")
	}
	cutoff := now.Add(-staleAfter)
	// read is the typed read half: the tracking runs at or before the cutoff
	// that it selects, across both tiers, with best-effort names. The
	// sweep-vocabulary close (below) stays raw because it stamps sweep audit
	// metadata that the domain object deliberately omits, and the wisp-subtree
	// recovery is graph residual.
	// The sweep federates the scope stores, kept for tracking rows written
	// before the orders class moved to its binding, with the binding itself:
	// a scope leg reads relics.
	var runs []orders.OrderRun
	err := beads.RelicRead(func() error {
		var listErr error
		runs, listErr = read.runs(orders.NewStore(beads.OrdersStore{Store: store}), cutoff)
		return listErr
	})
	if err != nil {
		return orderTrackingSweepResult{}, fmt.Errorf("listing order-tracking beads: %w", err)
	}

	result := orderTrackingSweepResult{}
	var ids []string
	for _, run := range runs {
		if len(onlyOrders) > 0 {
			if run.Scoped == "" {
				continue
			}
			if _, ok := onlyOrders[run.Scoped]; !ok {
				continue
			}
		}
		// A dispatch still running holds its order's single-flight gate
		// through this bead; closing it would let the next due tick fire a
		// second run beside the first. Age alone cannot tell: an exec order
		// may run for its whole timeout.
		if inFlight != nil && inFlight(run.ID) {
			continue
		}
		ids = append(ids, run.ID)
		if limit > 0 && len(ids) >= limit {
			break
		}
	}
	if len(ids) == 0 {
		if !includeWispSubtrees {
			return result, nil
		}
	} else {
		if dryRun {
			result.trackingClosed = len(ids)
		} else {
			metadata := map[string]string{
				"order_tracking_sweep": orderTrackingSweepMetadataReason,
				"close_reason":         staleOrderTrackingCloseReason,
			}
			if initiator != "" {
				metadata["order_tracking_sweep_by"] = initiator
			}
			n, err := closeAndVerifyOrderTrackingBeads(context.Background(), store, ids, metadata)
			result.trackingClosed = n
			if err != nil {
				return result, fmt.Errorf("closing stale order-tracking beads: %w", err)
			}
		}
	}

	if includeWispSubtrees {
		n, err := sweepStaleOrderWispSubtreesMode(store, cutoff, onlyOrders, initiator, dryRun)
		result.wispClosed = n
		if err != nil {
			return result, err
		}
	}
	return result, nil
}

// sweepClosedOrderTrackingRetentionAcrossStores prunes expired closed
// order-tracking beads in every store. limit is a deletion budget shared
// across the stores; limit <= 0 means no budget. A store whose sweep stops on
// the budget still counts as swept: the run made progress, and the next run
// resumes from what is left because each run re-reads the eligible set.
func sweepClosedOrderTrackingRetentionAcrossStores(stores []beads.Store, now time.Time, policy orderTrackingRetentionPolicy, onlyOrders map[string]struct{}, limit int) (orderTrackingRetentionSweepResult, error) {
	result := orderTrackingRetentionSweepResult{}
	var errs []error
	for i, store := range stores {
		if store == nil {
			continue
		}
		remaining := 0
		if limit > 0 {
			remaining = limit - result.deleted
			if remaining <= 0 {
				break
			}
		}
		n, cutShort, err := sweepClosedOrderTrackingRetention(store, now, policy, onlyOrders, remaining)
		result.deleted += n
		if cutShort {
			result.cutShort = append(result.cutShort, orderTrackingSweepStoreLabel(store, i))
		}
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("pruning closed order-tracking %s: %w", orderTrackingSweepStoreLabel(store, i), err))
		case !cutShort:
			result.storesSwept++
		}
	}
	return result, errors.Join(errs...)
}

// sweepClosedOrderTrackingRetentionAcrossStoresBounded is the watchdog variant
// of sweepClosedOrderTrackingRetentionAcrossStores. It stops once the total
// deletion count across all stores reaches limit, returning the partial deleted
// count with a nil error on budget exhaustion. Store errors are returned as
// normal; deletion errors within budget are propagated.
func sweepClosedOrderTrackingRetentionAcrossStoresBounded(stores []beads.Store, now time.Time, policy orderTrackingRetentionPolicy, onlyOrders map[string]struct{}, limit int) (int, error) { //nolint:unparam // onlyOrders is nil at all current call sites; preserved for API parity with the unbounded variant
	if limit <= 0 {
		return 0, nil
	}
	deleted := 0
	var errs []error
	for i, store := range stores {
		if store == nil {
			continue
		}
		remaining := limit - deleted
		if remaining <= 0 {
			break
		}
		// Enforce the global budget by passing the remaining allowance to the
		// per-store bounded sweep, which stops deleting once it is spent.
		n, err := sweepClosedOrderTrackingRetentionBounded(store, now, policy, onlyOrders, remaining)
		deleted += n
		if err != nil {
			errs = append(errs, fmt.Errorf("pruning closed order-tracking %s: %w", orderTrackingSweepStoreLabel(store, i), err))
		}
	}
	return deleted, errors.Join(errs...)
}

// sweepClosedOrderTrackingRetention deletes one store's expired closed
// order-tracking runs past the recent-history floor, a chunk at a time as
// their stranding checks clear. It returns how many runs it deleted (also
// alongside an error) and whether policy's check budget cut the sweep short:
// ran out before every expired run was checked, leaving the rest for the
// next sweep. A budget stop is not an error. limit caps how many of this
// store's deletions this call may count toward; limit <= 0 means no cap.
// Reaching the cap stops the sweep like a budget spend, but it is not
// reported as cutShort: the caller (--max-delete) already knows it is
// bounded and does not declare a partial exec outcome for it.
func sweepClosedOrderTrackingRetention(store beads.Store, now time.Time, policy orderTrackingRetentionPolicy, onlyOrders map[string]struct{}, limit int) (int, bool, error) {
	if store == nil {
		return 0, false, fmt.Errorf("bead store unavailable")
	}
	if policy.deleteAfterClose <= 0 {
		return 0, false, nil
	}
	// A budget already spent leaves every candidate for the next sweep, with
	// no point paying for the list below.
	if policy.budgetSpent() {
		return 0, true, nil
	}
	// retainLast is intentionally package-internal and hardcoded; config can
	// shorten the TTL but cannot remove the recent-history floor.
	if policy.retainLast < minClosedOrderTrackingRetained {
		policy.retainLast = minClosedOrderTrackingRetained
	}
	// A scope leg of the retention sweep reads pre-cutover tracking relics;
	// see sweepStaleOrderTrackingWithOptionsLimitMode.
	var runs []orders.OrderRun
	err := beads.RelicRead(func() error {
		var listErr error
		runs, listErr = orders.NewStore(beads.OrdersStore{Store: store}).ClosedRunsForRetention()
		return listErr
	})
	if err != nil {
		return 0, false, fmt.Errorf("listing closed order-tracking beads: %w", err)
	}

	candidates := expiredOrderTrackingRetentionCandidates(bucketClosedRetentionRuns(runs, onlyOrders), now.Add(-policy.deleteAfterClose), policy.retainLast)
	// Every chunk goes through deleteWorkflowBeadsBatch, whose set-level
	// recheck catches a run that picked up an open step since its own check.
	chunk := orderTrackingRetentionChunk{
		deleteBatch: func(ids []string) error { return deleteWorkflowBeadsBatch(store, ids) },
		start:       orderTrackingRetentionNow(),
	}
	var retained []string
	var deleteErr error
	cutShort := false
	for _, id := range candidates {
		if err := chunk.flushIfDue(); err != nil {
			logRetainedForLiveDescendants(retained)
			return chunk.deleted, false, errors.Join(deleteErr, err)
		}
		if policy.budgetSpent() {
			cutShort = true
			break
		}
		if limit > 0 && chunk.deleted+len(chunk.ids) >= limit {
			break
		}
		if err := assertWorkflowDeleteLeavesNothingStranded(store, id, nil); err != nil {
			if errors.Is(err, errWorkflowDeleteLiveDescendants) {
				retained = append(retained, id)
				continue
			}
			if errors.Is(err, beads.ErrNotFound) {
				// Already gone (an orphaned row, or another sweeper got
				// there first): nothing is left to prune.
				continue
			}
			deleteErr = errors.Join(deleteErr, fmt.Errorf("deleting closed order-tracking bead %q: %w", id, err))
			continue
		}
		chunk.ids = append(chunk.ids, id)
	}
	logRetainedForLiveDescendants(retained)
	if err := chunk.flush(); err != nil {
		return chunk.deleted, cutShort, errors.Join(deleteErr, err)
	}
	return chunk.deleted, cutShort, deleteErr
}

// expiredOrderTrackingRetentionCandidates lists, in the order the retention
// sweep checks them, the closed runs it may delete: each order's runs newest
// first, past its latest retainLast, closed before cutoff.
func expiredOrderTrackingRetentionCandidates(byOrder map[string][]orders.OrderRun, cutoff time.Time, retainLast int) []string {
	var ids []string
	for _, runs := range byOrder {
		sort.Slice(runs, func(i, j int) bool {
			left := orderTrackingClosedReferenceTime(runs[i])
			right := orderTrackingClosedReferenceTime(runs[j])
			if left.Equal(right) {
				return runs[i].ID > runs[j].ID
			}
			return left.After(right)
		})
		if len(runs) <= retainLast {
			continue
		}
		for _, run := range runs[retainLast:] {
			if orderTrackingClosedReferenceTime(run).Before(cutoff) {
				ids = append(ids, run.ID)
			}
		}
	}
	return ids
}

// orderTrackingRetentionChunk holds the expired runs a retention sweep has
// cleared but not yet deleted. The sweep deletes them a chunk at a time as
// their checks clear: checking every run first would leave a sweep that is cut
// off (the order's timeout) with nothing deleted however far it got, so a
// backlog too large to check in one run would never shrink.
type orderTrackingRetentionChunk struct {
	// deleteBatch deletes one chunk of cleared runs.
	deleteBatch func(ids []string) error
	ids         []string
	// start is when the chunk opened, on orderTrackingRetentionNow.
	start   time.Time
	deleted int
}

// flushIfDue deletes the chunk once it holds orderTrackingRetentionDeleteChunk
// runs or has been open for orderTrackingRetentionChunkSpan, whichever comes
// first, and opens the next one. The span bound matters on a large ledger: a
// membership listing slow enough would otherwise let one chunk's checks run
// past the sweep's own timeout before its first delete. It is called between
// candidate checks, so the span bounds when a flush starts; the flush itself
// (the set-level re-check and delete) runs with no deadline.
func (c *orderTrackingRetentionChunk) flushIfDue() error {
	if len(c.ids) == 0 {
		return nil
	}
	if len(c.ids) < orderTrackingRetentionDeleteChunk && orderTrackingRetentionNow().Sub(c.start) < orderTrackingRetentionChunkSpan {
		return nil
	}
	if err := c.flush(); err != nil {
		return err
	}
	c.start = orderTrackingRetentionNow()
	return nil
}

// flush deletes the runs in the chunk and empties it.
func (c *orderTrackingRetentionChunk) flush() error {
	if err := c.deleteBatch(c.ids); err != nil {
		return fmt.Errorf("deleting %d closed order-tracking beads: %w", len(c.ids), err)
	}
	c.deleted += len(c.ids)
	c.ids = c.ids[:0]
	return nil
}

// logRetainedForLiveDescendants reports the candidates the retention prune
// declined to delete because they still own live work. Retention is a
// background sweep, so a silent skip reads exactly like "nothing was eligible";
// naming the roots is what makes a persistently-wedged root visible, and
// findable, instead of a slow leak nobody attributes.
func logRetainedForLiveDescendants(ids []string) {
	if len(ids) == 0 {
		return
	}
	log.Printf("order-tracking retention: retained %d expired closed root(s) that still own open steps (deleting them would strand the steps): %s", len(ids), strings.Join(ids, ","))
}

// sweepClosedOrderTrackingRetentionBounded is the per-store bounded variant of
// sweepClosedOrderTrackingRetention. It stops deleting once limit deletions have
// occurred within this store call. On budget exhaustion it returns the partial
// count with a nil error; delete errors are still propagated.
func sweepClosedOrderTrackingRetentionBounded(store beads.Store, now time.Time, policy orderTrackingRetentionPolicy, onlyOrders map[string]struct{}, limit int) (int, error) {
	if store == nil {
		return 0, fmt.Errorf("bead store unavailable")
	}
	if policy.deleteAfterClose <= 0 || limit <= 0 {
		return 0, nil
	}
	if policy.retainLast < minClosedOrderTrackingRetained {
		policy.retainLast = minClosedOrderTrackingRetained
	}
	// A scope leg of the retention sweep reads pre-cutover tracking relics;
	// see sweepStaleOrderTrackingWithOptionsLimitMode.
	var runs []orders.OrderRun
	err := beads.RelicRead(func() error {
		var listErr error
		runs, listErr = orders.NewStore(beads.OrdersStore{Store: store}).ClosedRunsForRetention()
		return listErr
	})
	if err != nil {
		return 0, fmt.Errorf("listing closed order-tracking beads: %w", err)
	}

	byOrder := bucketClosedRetentionRuns(runs, onlyOrders)

	cutoff := now.Add(-policy.deleteAfterClose)
	var cleared []string
	var retained []string
	var deleteErr error
	for _, runs := range byOrder {
		if len(cleared) >= limit {
			break
		}
		sort.Slice(runs, func(i, j int) bool {
			left := orderTrackingClosedReferenceTime(runs[i])
			right := orderTrackingClosedReferenceTime(runs[j])
			if left.Equal(right) {
				return runs[i].ID > runs[j].ID
			}
			return left.After(right)
		})
		if len(runs) <= policy.retainLast {
			continue
		}
		for _, run := range runs[policy.retainLast:] {
			if len(cleared) >= limit {
				break
			}
			if !orderTrackingClosedReferenceTime(run).Before(cutoff) {
				continue
			}
			if err := assertWorkflowDeleteLeavesNothingStranded(store, run.ID, nil); err != nil {
				if errors.Is(err, errWorkflowDeleteLiveDescendants) {
					retained = append(retained, run.ID)
					continue
				}
				if errors.Is(err, beads.ErrNotFound) {
					// Already gone (an orphaned row, or another sweeper got
					// there first): nothing is left to prune.
					continue
				}
				deleteErr = errors.Join(deleteErr, fmt.Errorf("deleting closed order-tracking bead %q: %w", run.ID, err))
				continue
			}
			cleared = append(cleared, run.ID)
		}
	}
	logRetainedForLiveDescendants(retained)
	if err := deleteWorkflowBeadsBatch(store, cleared); err != nil {
		return 0, errors.Join(deleteErr, fmt.Errorf("deleting %d closed order-tracking beads: %w", len(cleared), err))
	}
	return len(cleared), deleteErr
}

// countClosedOrderTrackingRetentionEligible returns the number of closed
// order-tracking beads across stores that would be deleted by
// sweepClosedOrderTrackingRetentionAcrossStores. It performs no deletions.
//
// It reads via orders.Store.ClosedRunsForRetention and buckets via
// bucketClosedRetentionRuns — the exact read and bucketing the sweep itself
// uses — so this preview count cannot drift from what the sweep would delete.
// The remaining logic (recent-history floor, then the deleteAfterClose cutoff on
// the closed reference time) mirrors the sweep's, counting instead of deleting.
func countClosedOrderTrackingRetentionEligible(stores []beads.Store, now time.Time, policy orderTrackingRetentionPolicy, onlyOrders map[string]struct{}) (int, error) {
	if policy.deleteAfterClose <= 0 {
		return 0, nil
	}
	if policy.retainLast < minClosedOrderTrackingRetained {
		policy.retainLast = minClosedOrderTrackingRetained
	}
	total := 0
	cutoff := now.Add(-policy.deleteAfterClose)
	var errs []error
	for i, store := range stores {
		if store == nil {
			continue
		}
		// A scope leg reads pre-cutover tracking relics; see
		// sweepStaleOrderTrackingWithOptionsLimitMode.
		var runs []orders.OrderRun
		err := beads.RelicRead(func() error {
			var listErr error
			runs, listErr = orders.NewStore(beads.OrdersStore{Store: store}).ClosedRunsForRetention()
			return listErr
		})
		if err != nil {
			errs = append(errs, fmt.Errorf("listing closed order-tracking %s: %w", orderTrackingSweepStoreLabel(store, i), err))
			continue
		}
		for _, group := range bucketClosedRetentionRuns(runs, onlyOrders) {
			sort.Slice(group, func(a, b int) bool {
				l := orderTrackingClosedReferenceTime(group[a])
				r := orderTrackingClosedReferenceTime(group[b])
				if l.Equal(r) {
					return group[a].ID > group[b].ID
				}
				return l.After(r)
			})
			if len(group) <= policy.retainLast {
				continue
			}
			for _, run := range group[policy.retainLast:] {
				if orderTrackingClosedReferenceTime(run).Before(cutoff) {
					total++
				}
			}
		}
	}
	return total, errors.Join(errs...)
}

func orderTrackingRetentionBucket(run orders.OrderRun, onlyOrders map[string]struct{}) (string, bool) {
	if run.Scoped == "" {
		return "", false
	}
	if len(onlyOrders) > 0 {
		if _, ok := onlyOrders[run.Scoped]; !ok {
			return "", false
		}
	}
	return run.Scoped, true
}

func orderTrackingClosedReferenceTime(run orders.OrderRun) time.Time {
	if !run.UpdatedAt.IsZero() {
		return run.UpdatedAt
	}
	return run.CreatedAt
}

// bucketClosedRetentionRuns groups closed retention runs by order name, routing
// unresolvable-name runs to the legacy bucket (only when no order filter is set,
// matching the raw sweep).
func bucketClosedRetentionRuns(runs []orders.OrderRun, onlyOrders map[string]struct{}) map[string][]orders.OrderRun {
	byOrder := make(map[string][]orders.OrderRun)
	for _, run := range runs {
		scopedName, ok := orderTrackingRetentionBucket(run, onlyOrders)
		if len(onlyOrders) > 0 {
			if !ok {
				continue
			}
		}
		if !ok {
			scopedName = legacyOrderTrackingRetentionBucket
		}
		byOrder[scopedName] = append(byOrder[scopedName], run)
	}
	return byOrder
}

func sweepStaleOrderWispSubtrees(store beads.Store, cutoff time.Time, onlyOrders map[string]struct{}) (int, error) {
	return sweepStaleOrderWispSubtreesMode(store, cutoff, onlyOrders, orderTrackingSweepMetadataInitiator, false)
}

func sweepStaleOrderWispSubtreesMode(store beads.Store, cutoff time.Time, onlyOrders map[string]struct{}, initiator string, dryRun bool) (int, error) {
	batchIDs, handled, err := staleOrderWispSubtreeBatchCloseIDs(store, cutoff, onlyOrders)
	if err != nil {
		return 0, err
	}
	if handled {
		if dryRun || len(batchIDs) == 0 {
			return len(batchIDs), nil
		}
		return closeStaleOrderWispIDs(store, batchIDs, initiator)
	}
	roots, err := staleOrderWispRoots(store, cutoff, onlyOrders)
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(roots))
	seen := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		if root.ID == "" || root.Status == "closed" {
			continue
		}
		if beadLabelsContain(root.Labels, labelOrderTracking) {
			continue
		}
		if !isOrderWispRootCandidate(root) {
			continue
		}
		if !isOrderRootOnlyWispCandidate(root) {
			openDescendants, err := storeHasOpenDescendants(store, root.ID, nil)
			if err != nil {
				return 0, fmt.Errorf("checking stale wisp descendants of %s: %w", root.ID, err)
			}
			if !openDescendants {
				continue
			}
		}
		subtree, err := collectOrderWispSubtree(store, root)
		if err != nil {
			return 0, fmt.Errorf("collecting stale wisp subtree %s: %w", root.ID, err)
		}
		if !openSubtreeOlderThan(subtree, cutoff) {
			continue
		}
		for _, id := range staleOrderWispSubtreeCloseIDs(subtree) {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if dryRun {
		return len(ids), nil
	}
	ordered, err := closeorder.Order(store, ids)
	if err != nil {
		return 0, fmt.Errorf("ordering stale order wisp closes: %w", err)
	}
	return closeStaleOrderWispIDs(store, ordered, initiator)
}

// closeStaleOrderWispIDs closes ids via Store.CloseAll with the sweep's audit
// metadata. The legacy path pre-orders ids with closeorder.Order; the batch
// path passes them unordered and is safe only because BdStore.CloseAll issues
// `bd close --force`, which closes blocked beads regardless of in-batch order
// (a non-forced wrong-order batch silently skips blocked beads while exiting
// 0). That flag, pinned by TestBdCloseArgsAlwaysForce, is what keeps the
// unordered batch correct on stores that enforce blocks dependencies.
func closeStaleOrderWispIDs(store beads.Store, ids []string, initiator string) (int, error) {
	metadata := map[string]string{
		"order_tracking_sweep": orderTrackingSweepMetadataReason,
		"order_wisp_sweep":     "stale-order-wisp",
		"close_reason":         staleOrderWispCloseReason,
	}
	if initiator != "" {
		metadata["order_tracking_sweep_by"] = initiator
	}
	n, err := store.CloseAll(ids, metadata)
	if err != nil {
		return n, fmt.Errorf("closing stale order wisp subtrees: %w", err)
	}
	return n, nil
}

func staleOrderWispSubtreeBatchCloseIDs(store beads.Store, cutoff time.Time, onlyOrders map[string]struct{}) ([]string, bool, error) {
	if len(onlyOrders) == 0 {
		return nil, false, fmt.Errorf("include-wisps requires at least one order name")
	}
	all, err := beads.HandlesFor(store).Live.List(beads.ListQuery{
		// The batch sweep deliberately scans every bead once and groups
		// candidate roots with their descendants in memory, instead of issuing
		// the per-root queries the walk path needs. Closed beads are included
		// so the ParentID closure can traverse closed intermediates down to
		// the open descendants beneath them, matching the walk path's
		// IncludeClosed per-node queries.
		AllowScan:     true,
		IncludeClosed: true,
	})
	if err != nil {
		return nil, false, fmt.Errorf("listing wisp candidates for order-wisp batch sweep: %w", err)
	}
	if len(all) == 0 {
		return nil, false, nil
	}

	descendantsByRoot := make(map[string][]beads.Bead)
	openStampedByRoot := make(map[string]struct{})
	childrenByParent := make(map[string][]beads.Bead)
	for _, bead := range all {
		if bead.ID == "" {
			continue
		}
		if parentID := strings.TrimSpace(bead.ParentID); parentID != "" && parentID != bead.ID {
			childrenByParent[parentID] = append(childrenByParent[parentID], bead)
		}
		rootID := strings.TrimSpace(bead.Metadata[beadmeta.RootBeadIDMetadataKey])
		if rootID == "" {
			continue
		}
		descendantsByRoot[rootID] = append(descendantsByRoot[rootID], bead)
		if bead.Status != "closed" {
			openStampedByRoot[rootID] = struct{}{}
		}
	}

	handled := false
	ids := make([]string, 0)
	seenIDs := make(map[string]struct{})
	for _, root := range all {
		if root.ID == "" || root.Status == "closed" {
			continue
		}
		if beadLabelsContain(root.Labels, labelOrderTracking) {
			continue
		}
		// Force-close roots are matched on the order-run:<name> label only,
		// matching the legacy path's staleOrderWispRoots selection. The
		// order:<title> fallback in orders.NameFromTrackingBead exists for legacy
		// tracking beads; honoring it here would make a workflow root that was
		// never order-poured force-closable just because its title collides
		// with a swept order name.
		name, ok := orders.NameFromOrderRunLabel(root)
		if !ok {
			continue
		}
		if _, ok := onlyOrders[name]; !ok {
			continue
		}
		if root.CreatedAt.IsZero() || !root.CreatedAt.Before(cutoff) {
			continue
		}
		if !isOrderWispRootCandidate(root) {
			continue
		}
		descendants := descendantsByRoot[root.ID]
		if _, hasOpenStamped := openStampedByRoot[root.ID]; !hasOpenStamped && !isOrderRootOnlyWispCandidate(root) {
			// Legacy graph-v2 wisps may only expose descendants through deps.
			return nil, false, nil
		}
		handled = true
		subtree := make([]beads.Bead, 0, 1+len(descendants))
		subtree = append(subtree, root)
		subtree = append(subtree, descendants...)
		subtree = appendParentChainDescendants(subtree, childrenByParent)
		if !openSubtreeOlderThan(subtree, cutoff) {
			continue
		}
		for _, id := range staleOrderWispSubtreeCloseIDs(subtree) {
			if _, ok := seenIDs[id]; ok {
				continue
			}
			seenIDs[id] = struct{}{}
			ids = append(ids, id)
		}
	}
	return ids, handled, nil
}

// appendParentChainDescendants unions a metadata-stamped subtree with every
// bead reachable from it over ParentID edges. Partially-stamped molecules
// carry open ParentID-only children that the gc.root_bead_id grouping cannot
// see; without this union a fresh un-stamped child would no longer veto the
// root's close and a stale one would be stranded open under a closed root —
// the leak class the sweep drains. Closed children are appended and traversed
// too: an open un-stamped descendant can hide behind a closed intermediate (a
// lingering nudge/mail chore parented under an already-closed step is the
// production shape), and only a closed-inclusive index reaches it — the walk
// path resolves the identical shape through its IncludeClosed per-node
// queries. Appending closed beads is safe because openSubtreeOlderThan and
// staleOrderWispSubtreeCloseIDs both filter on status. The closure walks the
// in-memory index built from the batch List, so it adds no store round-trips.
func appendParentChainDescendants(subtree []beads.Bead, childrenByParent map[string][]beads.Bead) []beads.Bead {
	seen := make(map[string]struct{}, len(subtree))
	queue := make([]string, 0, len(subtree))
	for _, b := range subtree {
		if b.ID == "" {
			continue
		}
		seen[b.ID] = struct{}{}
		queue = append(queue, b.ID)
	}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		for _, child := range childrenByParent[parentID] {
			if _, ok := seen[child.ID]; ok {
				continue
			}
			seen[child.ID] = struct{}{}
			subtree = append(subtree, child)
			queue = append(queue, child.ID)
		}
	}
	return subtree
}

func staleOrderWispRoots(store beads.Store, cutoff time.Time, onlyOrders map[string]struct{}) ([]beads.Bead, error) {
	if len(onlyOrders) == 0 {
		return nil, fmt.Errorf("include-wisps requires at least one order name")
	}
	var roots []beads.Bead
	for orderName := range onlyOrders {
		matches, err := store.List(beads.ListQuery{
			Label:         "order-run:" + orderName,
			CreatedBefore: cutoff,
			TierMode:      beads.TierBoth,
		})
		if err != nil {
			return nil, fmt.Errorf("listing stale order wisps for %s: %w", orderName, err)
		}
		roots = append(roots, matches...)
	}
	return roots, nil
}

// collectOrderWispSubtree returns the root plus every descendant the sweep
// reasons about, as the union of two views: the gc.root_bead_id membership
// set (stamped members regardless of edge linkage) and the authoritative
// ParentID/graph walk seeded with those members. Neither view alone is
// complete — the membership query cannot see the un-stamped ParentID-only
// children of a partially-stamped molecule (the same gap documented on
// storeHasOpenDescendants), and the walk cannot see stamped members linked by
// neither ParentID nor an owned dependency edge. Trusting the metadata set
// alone would let a fresh un-stamped child slip past the freshness veto and a
// stale one be stranded open under a closed root, the leak class this sweep
// drains, so the walk always runs.
func collectOrderWispSubtree(store beads.Store, root beads.Bead) ([]beads.Bead, error) {
	if root.ID == "" {
		return nil, nil
	}
	reader := beads.HandlesFor(store).Live
	seen := map[string]struct{}{root.ID: {}}
	out := []beads.Bead{root}
	queue := []string{root.ID}
	if orderWispMayHaveGraphDependents(root) {
		metadataDescendants, err := orderWispMetadataDescendants(reader, root.ID, true)
		if err != nil {
			return nil, err
		}
		for _, descendant := range metadataDescendants {
			if descendant.ID == "" {
				continue
			}
			if _, ok := seen[descendant.ID]; ok {
				continue
			}
			seen[descendant.ID] = struct{}{}
			out = append(out, descendant)
			queue = append(queue, descendant.ID)
		}
	}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]

		children, err := orderWispDescendantChildren(reader, root.ID, parentID)
		if err != nil {
			return nil, err
		}
		for _, child := range children {
			if child.ID == "" {
				continue
			}
			if _, ok := seen[child.ID]; ok {
				continue
			}
			seen[child.ID] = struct{}{}
			out = append(out, child)
			queue = append(queue, child.ID)
		}
	}
	return out, nil
}

func staleOrderWispSubtreeCloseIDs(subtree []beads.Bead) []string {
	if len(subtree) == 0 {
		return nil
	}
	byID := make(map[string]beads.Bead, len(subtree))
	for _, bead := range subtree {
		if bead.ID != "" {
			byID[bead.ID] = bead
		}
	}
	depthMemo := make(map[string]int, len(subtree))
	const visitingDepth = -1
	var depth func(string) int
	depth = func(id string) int {
		if d, ok := depthMemo[id]; ok {
			if d == visitingDepth {
				return 0
			}
			return d
		}
		bead, ok := byID[id]
		if !ok {
			return 0
		}
		parentID := strings.TrimSpace(bead.ParentID)
		if parentID == "" || parentID == id {
			depthMemo[id] = 0
			return 0
		}
		parent, ok := byID[parentID]
		if !ok || parent.ID == "" {
			depthMemo[id] = 0
			return 0
		}
		depthMemo[id] = visitingDepth
		d := depth(parentID) + 1
		depthMemo[id] = d
		return d
	}

	ordered := append([]beads.Bead(nil), subtree...)
	sort.SliceStable(ordered, func(i, j int) bool {
		if da, db := depth(ordered[i].ID), depth(ordered[j].ID); da != db {
			return da > db
		}
		return ordered[i].ID < ordered[j].ID
	})

	ids := make([]string, 0, len(ordered))
	for _, bead := range ordered {
		if bead.ID == "" || bead.Status == "closed" {
			continue
		}
		ids = append(ids, bead.ID)
	}
	return ids
}

func openSubtreeOlderThan(subtree []beads.Bead, cutoff time.Time) bool {
	for _, b := range subtree {
		if b.Status == "closed" {
			continue
		}
		if b.CreatedAt.IsZero() || !b.CreatedAt.Before(cutoff) {
			return false
		}
	}
	return true
}

// Order-name resolution from a bead's labels/title lives in the orders edge as
// orders.NameFromOrderRunLabel (label-only, for destructive selection) and
// orders.NameFromTrackingBead (label with legacy order:<title> fallback).

// sweepOrphanedOrderTrackingRetry calls sweepOrphanedOrderTracking with
// bounded retries. On startup the bead store's backing server may not be
// query-ready yet (dolt cold-start race, #753). Errors are retried; the
// total count of beads closed across attempts is returned. Retrying on
// partial closes is safe because every attempt lists the open tracking beads
// again, so the next attempt closes only what is still open (whether CloseAll
// would stamp an already-closed bead is store-specific; see
// internal/beads/beads.go). The wrapper sleeps for up to attempts*backoff in
// the worst case.
func sweepOrphanedOrderTrackingRetry(store beads.Store, attempts int, backoff time.Duration) (int, error) { //nolint:unparam // attempts is configurable for testability
	return sweepOrphanedOrderTrackingRetryLimit(store, attempts, backoff, 0)
}

func sweepOrphanedOrderTrackingRetryLimit(store beads.Store, attempts int, backoff time.Duration, limit int) (int, error) { //nolint:unparam // attempts is configurable for testability
	if attempts <= 0 {
		attempts = 1
	}
	total := 0
	var err error
	for i := range attempts {
		remainingLimit := limit
		if limit > 0 {
			remainingLimit = limit - total
			if remainingLimit <= 0 {
				if err != nil {
					return total, fmt.Errorf("sweep reached close budget after partial close: %w", err)
				}
				return total, nil
			}
		}
		var n int
		n, err = sweepOrphanedOrderTrackingLimit(store, remainingLimit)
		total += n
		if err == nil {
			return total, nil
		}
		if i == attempts-1 {
			return total, fmt.Errorf("sweep failed after %d attempts: %w", attempts, err)
		}
		time.Sleep(backoff)
	}
	return total, err
}

// effectiveTimeout returns the timeout to use for an order dispatch.
// Uses the order's configured timeout (or default), capped by maxTimeout.
func effectiveTimeout(a orders.Order, maxTimeout time.Duration) time.Duration {
	t := a.TimeoutOrDefault()
	if maxTimeout > 0 && t > maxTimeout {
		return maxTimeout
	}
	return t
}

// orderTimeoutError is the cause an order run's deadline carries. It names the
// run's effective timeout, so a run the timeout stopped can say it timed out
// and after how long. It unwraps to context.DeadlineExceeded, so an errors.Is
// check for a deadline still matches it.
type orderTimeoutError struct {
	timeout time.Duration
}

func (e orderTimeoutError) Error() string {
	return fmt.Sprintf("order timeout of %s exceeded", e.timeout)
}

func (e orderTimeoutError) Unwrap() error {
	return context.DeadlineExceeded
}

// withOrderTimeout bounds an order run by its effective timeout, with an
// orderTimeoutError naming that timeout as the deadline's cause.
func withOrderTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeoutCause(ctx, timeout, orderTimeoutError{timeout: timeout})
}

// orderRunErrorText returns the failure text for err, an error from work an
// order run did under ctx. When the run's order timeout ended ctx, the timeout
// leads the text: err alone reads "context deadline exceeded", or "signal:
// killed" from a runner that reports the kill, and neither says the order timed
// out. Any other end of ctx, such as a controller shutdown, leaves err's text
// as it is.
func orderRunErrorText(ctx context.Context, err error) string {
	var timeout orderTimeoutError
	if !errors.As(context.Cause(ctx), &timeout) || errors.Is(err, timeout) {
		return err.Error()
	}
	return timeout.Error() + ": " + err.Error()
}

// rigExclusiveLayers returns the suffix of rigLayers that is not in
// cityLayers. Since rig layers are built as [cityLayers..., rigTopoLayers...,
// rigLocalLayer], we strip the city prefix to avoid double-scanning city
// orders.
func rigExclusiveLayers(rigLayers, cityLayers []string) []string {
	return orderdiscovery.RigExclusiveLayers(rigLayers, cityLayers)
}

// qualifyPool resolves a raw pool name from an order TOML to the qualified
// form used by Agent.QualifiedName() — the same string the scaler queries
// via gc.routed_to. Qualification resolves configured agents before falling
// back to legacy synthesized routes:
//
//  1. If pool already contains "/" it is rig-qualified — pass through.
//  2. If pool exactly matches a configured binding-qualified target
//     ("binding.name"), preserve that target and still stack the rig prefix
//     when present.
//  3. If the order came from an imported pack, prefer same-source agents when
//     resolving a bare pool name so pack-local orders stay pack-local even if
//     other scopes also export the same bare agent name.
//  4. Otherwise look up agents in cfg.Agents whose Dir matches the order
//     scope and Name matches pool. If a rig order has no rig-scoped match,
//     fall back to configured city-scoped agents before synthesizing a legacy
//     rig/pool target. This lets rig orders from city packs target city-scoped
//     utility pools instead of routing to non-existent rig-local pools.
//
// Ambiguity is a hard failure: silently stamping the bare pool string would
// recreate the exact route/scaler mismatch this helper exists to prevent.
// nil cfg preserves the rig-only behavior so call sites without a loaded
// city remain stable. Dotted values that do not match a configured bound
// target are preserved for backward compatibility.
func qualifyOrderPool(a orders.Order, cfg *config.City) (string, error) {
	return qualifyPool(a.Pool, a.Rig, cfg, orderPoolSourceDirHint(a))
}

func orderPoolSourceDirHint(a orders.Order) string {
	if a.FormulaLayer == "" {
		return ""
	}
	return filepath.Clean(filepath.Dir(a.FormulaLayer))
}

func qualifyPool(pool, rig string, cfg *config.City, sourceDirHint string) (string, error) {
	if strings.Contains(pool, "/") {
		return pool, nil
	}
	if cfg == nil {
		if rig == "" {
			return pool, nil
		}
		return rig + "/" + pool, nil
	}

	cleanHint := ""
	if sourceDirHint != "" {
		cleanHint = filepath.Clean(sourceDirHint)
	}

	if rig != "" {
		qualified, matched, err := qualifyPoolInDir(pool, rig, fmt.Sprintf("rig %q", rig), cfg, cleanHint)
		if err != nil {
			return "", err
		}
		if matched {
			return rig + "/" + qualified, nil
		}
		qualified, matched, err = qualifyPoolInDir(pool, "", "city order", cfg, cleanHint)
		if err != nil {
			return "", err
		}
		if matched {
			return qualified, nil
		}
		return rig + "/" + pool, nil
	}

	qualified, matched, err := qualifyPoolInDir(pool, "", "city order", cfg, cleanHint)
	if err != nil {
		return "", err
	}
	if matched {
		return qualified, nil
	}
	return pool, nil
}

func qualifyPoolInDir(pool, dir, scope string, cfg *config.City, cleanHint string) (string, bool, error) {
	var exactQualified []string
	var exactSourceMatches []string
	var sourceScopedMatches []string
	var localBareMatches []string
	var bareMatches []string
	exactSourceBindings := map[string]bool(nil)
	sourceScopedBindings := map[string]bool(nil)
	if cleanHint != "" {
		exactSourceBindings = sourceBindingsMatchingOrderHint(cfg, dir, cleanHint, agentSourceDirEqualsOrderHint)
		sourceScopedBindings = sourceBindingsMatchingOrderHint(cfg, dir, cleanHint, agentMatchesOrderSourceHint)
	}
	for i := range cfg.Agents {
		a := &cfg.Agents[i]
		if a.Dir != dir {
			continue
		}
		switch {
		case strings.Contains(pool, ".") && a.BindingQualifiedName() == pool:
			exactQualified = appendUniquePoolTarget(exactQualified, a.BindingQualifiedName())
		case a.Name == pool:
			bareMatches = appendUniquePoolTarget(bareMatches, a.BindingQualifiedName())
			if a.BindingName == "" {
				localBareMatches = appendUniquePoolTarget(localBareMatches, a.BindingQualifiedName())
			}
			if cleanHint != "" {
				if agentSourceDirEqualsOrderHint(*a, cleanHint) || exactSourceBindings[a.BindingName] {
					exactSourceMatches = appendUniquePoolTarget(exactSourceMatches, a.BindingQualifiedName())
				}
				if agentMatchesOrderSourceHint(*a, cleanHint) || sourceScopedBindings[a.BindingName] {
					sourceScopedMatches = appendUniquePoolTarget(sourceScopedMatches, a.BindingQualifiedName())
				}
			}
		}
	}

	// Exact SourceDir matches (and their binding closure) take priority over
	// tail matches: distinct packs can share the same trailing two path
	// components (a city-local fork at packs/<name> vs the builtin pack
	// served from the user-global cache), and a hint that names one of
	// them exactly must not go ambiguous because the other tail-matches.
	switch {
	case len(exactQualified) == 1:
		return exactQualified[0], true, nil
	case len(exactQualified) > 1:
		return "", false, fmt.Errorf("ambiguous pool %q for %s: matches %s", pool, scope, strings.Join(exactQualified, ", "))
	case len(exactSourceMatches) == 1:
		return exactSourceMatches[0], true, nil
	case len(exactSourceMatches) > 1:
		return "", false, fmt.Errorf("ambiguous pool %q for %s: matches %s", pool, scope, strings.Join(exactSourceMatches, ", "))
	case len(sourceScopedMatches) == 1:
		return sourceScopedMatches[0], true, nil
	case len(sourceScopedMatches) > 1:
		return "", false, fmt.Errorf("ambiguous pool %q for %s: matches %s", pool, scope, strings.Join(sourceScopedMatches, ", "))
	case len(localBareMatches) == 1:
		return localBareMatches[0], true, nil
	case len(localBareMatches) > 1:
		return "", false, fmt.Errorf("ambiguous pool %q for %s: matches %s", pool, scope, strings.Join(localBareMatches, ", "))
	case len(bareMatches) == 1:
		return bareMatches[0], true, nil
	case len(bareMatches) > 1:
		return "", false, fmt.Errorf("ambiguous pool %q for %s: matches %s", pool, scope, strings.Join(bareMatches, ", "))
	}
	return pool, false, nil
}

func sourceBindingsMatchingOrderHint(cfg *config.City, dir, cleanHint string, matches func(config.Agent, string) bool) map[string]bool {
	bindings := make(map[string]bool)
	for i := range cfg.Agents {
		a := cfg.Agents[i]
		if a.Dir != dir {
			continue
		}
		if matches(a, cleanHint) {
			bindings[a.BindingName] = true
		}
	}
	return bindings
}

func agentSourceDirEqualsOrderHint(a config.Agent, cleanHint string) bool {
	return a.SourceDir != "" && filepath.Clean(a.SourceDir) == cleanHint
}

func agentMatchesOrderSourceHint(a config.Agent, cleanHint string) bool {
	if agentSourceDirEqualsOrderHint(a, cleanHint) {
		return true
	}
	if a.SourceDir == "" {
		return false
	}
	return packSourceTailMatches(filepath.Clean(a.SourceDir), cleanHint)
}

func packSourceTailMatches(source, hint string) bool {
	sourceTail := lastPathComponents(source, 2)
	hintTail := lastPathComponents(hint, 2)
	if len(sourceTail) != 2 || len(hintTail) != 2 {
		return false
	}
	for i := range sourceTail {
		if sourceTail[i] != hintTail[i] {
			return false
		}
	}
	return true
}

func lastPathComponents(path string, n int) []string {
	clean := filepath.ToSlash(filepath.Clean(path))
	parts := strings.Split(clean, "/")
	compact := parts[:0]
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		compact = append(compact, part)
	}
	if len(compact) < n {
		return nil
	}
	return compact[len(compact)-n:]
}

func appendUniquePoolTarget(values []string, want string) []string {
	for _, value := range values {
		if value == want {
			return values
		}
	}
	return append(values, want)
}
