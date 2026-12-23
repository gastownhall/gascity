package doctor

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gastownhall/gascity/internal/citylayout"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/events"
	"github.com/gastownhall/gascity/internal/orders"
)

const (
	orderOutcomeHealthyName = "order-outcome-healthy"

	// orderOutcomeInspectHintFmt mirrors the sibling check's
	// orderFiringInspectHintFmt so the pair emits consistently-shaped hints.
	orderOutcomeInspectHintFmt = "Inspect with: gc order check && gc order history %s"

	// orderOutcomeFailureThreshold is the consecutive-failure count that flags an
	// order. Three, not two: two in a row is a plausible transient for anything
	// touching the network or a lock. Three, not five: on a 6h order five failures
	// is 30h before anything surfaces.
	orderOutcomeFailureThreshold = 3

	// orderOutcomeStartGrace covers gastownhall/gascity#3898 — for ~5 minutes
	// after a supervisor start, exec orders fail spuriously because dispatch
	// begins before pack staging completes. 2x margin on the observed window.
	orderOutcomeStartGrace = 10 * time.Minute
)

// nearControllerStart reports whether ts falls within grace after any controller
// start. Every start is checked, not just the newest: two restarts with no
// successful run between them would otherwise leave the older burst counted and
// manufacture a false positive.
func nearControllerStart(ts time.Time, starts []time.Time, grace time.Duration) bool {
	if grace <= 0 {
		return false
	}
	for _, start := range starts {
		if start.IsZero() || ts.Before(start) {
			continue
		}
		if ts.Sub(start) <= grace {
			return true
		}
	}
	return false
}

// consecutiveOrderFailures counts trailing order.failed events for one order.
//
// outcomes must hold order.completed and order.failed events ordered by Seq
// ascending; the walk runs newest-first and stops at the first success.
//
// A success always ends the streak, even if it falls within the post-start grace
// window. The grace window skips only spurious FAILURES (neither counting them nor
// allowing them to break the streak); a success is proof the order works.
//
// Failures inside the post-start grace window are SKIPPED, not reset. Resetting
// would let a frequently-restarting city zero a genuinely broken order's streak
// on every restart, which is the opposite of what this check is for.
//
// sawOutcome distinguishes "ran and succeeded" from "never produced an outcome";
// order-firing-current already owns the never-fired case.
//
// skipped counts trailing failures that were inside the post-start grace
// window and therefore excluded from streak. Callers need this to avoid
// reporting "last run succeeded" when every trailing run actually failed but
// was suppressed as a spurious post-restart burst — see classifyOrderOutcome.
func consecutiveOrderFailures(outcomes []events.Event, subject string, starts []time.Time, grace time.Duration) (streak int, lastMessage string, sawOutcome bool, skipped int) {
	lastMessageSet := false

	for i := len(outcomes) - 1; i >= 0; i-- {
		event := outcomes[i]
		if event.Subject != subject {
			continue
		}
		sawOutcome = true
		if event.Type != events.OrderFailed {
			break
		}
		if nearControllerStart(event.Ts, starts, grace) {
			skipped++
			continue
		}
		streak++
		if !lastMessageSet {
			lastMessage = event.Message
			lastMessageSet = true
		}
	}

	return streak, lastMessage, sawOutcome, skipped
}

// classifyOrderOutcome turns one order's failure streak into a doctor result.
//
// skipped is the grace-window-skipped-failure count from consecutiveOrderFailures.
// When streak == 0 but skipped > 0, every trailing run actually failed (just
// inside the post-start grace window); reporting "last run succeeded" would be
// a false statement in the diagnostic tool at exactly the moment an operator is
// most likely reading it — just after a restart.
func classifyOrderOutcome(order orders.Order, streak int, threshold int, lastMessage string, sawOutcome bool, skipped int) (CheckStatus, string) {
	name := orderDisplayName(order)

	if !sawOutcome {
		return StatusOK, fmt.Sprintf("%s: no completed runs yet", name)
	}
	if streak == 0 {
		if skipped > 0 {
			return StatusOK, fmt.Sprintf("%s: %d recent failure(s) within controller-start grace window", name, skipped)
		}
		return StatusOK, fmt.Sprintf("%s: last run succeeded", name)
	}
	if streak < threshold {
		return StatusOK, fmt.Sprintf("%s: %d consecutive failure(s), under threshold %d", name, streak, threshold)
	}

	detail := fmt.Sprintf("%s: %d consecutive failures", name, streak)
	if strings.TrimSpace(lastMessage) != "" {
		detail = fmt.Sprintf("%s, last %q", detail, lastMessage)
	}
	return StatusWarning, detail
}

// OrderOutcomeHealthyCheck reports scheduled orders failing repeatedly.
//
// Sibling to OrderFiringCurrentCheck, which answers "did it run?" while this
// answers "did it succeed?". An order that fires faithfully on schedule and fails
// every time leaves order-firing-current green, so the failure is invisible: the
// only trace is order.failed in the event log, which nobody reads unprompted.
type OrderOutcomeHealthyCheck struct {
	cfg       *config.City
	cityPath  string
	threshold int
	grace     time.Duration
}

// NewOrderOutcomeHealthyCheck creates the repeated-order-failure check.
func NewOrderOutcomeHealthyCheck(cfg *config.City, cityPath string) *OrderOutcomeHealthyCheck {
	return &OrderOutcomeHealthyCheck{
		cfg:       cfg,
		cityPath:  cityPath,
		threshold: orderOutcomeFailureThreshold,
		grace:     orderOutcomeStartGrace,
	}
}

// Name returns the check identifier shown by gc doctor.
func (c *OrderOutcomeHealthyCheck) Name() string { return orderOutcomeHealthyName }

// CanFix reports whether the check can repair a failing order. It cannot:
// remediation depends entirely on why the order fails.
func (c *OrderOutcomeHealthyCheck) CanFix() bool { return false }

// Fix is a no-op for the reason given on CanFix.
func (c *OrderOutcomeHealthyCheck) Fix(_ *CheckContext) error { return nil }

// Run counts each scheduled order's trailing consecutive failures.
//
// Unlike order-firing-current this needs no goroutine-plus-timeout guard: that
// check wraps its work because the order-history resolver opens the beads/Dolt
// store without accepting a context. This one reads only the event log, and the
// read itself stops when the runner abandons the check.
func (c *OrderOutcomeHealthyCheck) Run(ctx *CheckContext) *CheckResult {
	// This check is advisory on every path: a failing order must not gate gc doctor.
	// Blocking would fail gc doctor outright and gate every clean-doctor dependency
	// on transient order breakage, including during maintenance. SeverityAdvisory
	// is the only source of truth, set here at construction.
	result := &CheckResult{Name: c.Name(), Severity: SeverityAdvisory}
	if c.cfg == nil {
		result.Status = StatusOK
		result.Message = "no city config loaded"
		return result
	}

	cityPath := c.cityPath
	if cityPath == "" && ctx != nil {
		cityPath = ctx.CityPath
	}
	if cityPath == "" {
		result.Status = StatusError
		result.Message = "city path unavailable"
		return result
	}

	// Same helper order-firing-current uses, so the two checks can never
	// disagree about which orders are in scope.
	allOrders, err := scanOrderFiringCurrentOrders(cityPath, c.cfg)
	if err != nil {
		result.Status = StatusError
		result.Message = fmt.Sprintf("scan orders: %v", err)
		return result
	}

	// Exclude unmonitored orders before reading so they cannot prolong the walk.
	suspendedRigs := orderFiringCurrentSuspendedRigs(c.cfg, cityPath)
	floor, _, _ := orderDispatchFloor(c.cfg, len(orderDispatchRing(allOrders, suspendedRigs)))
	var monitoredOrders []orders.Order
	horizons := make(map[string]time.Duration)
	cronIntervals := make(map[string]time.Duration)
	for _, order := range allOrders {
		if (order.Trigger != "cron" && order.Trigger != "cooldown") ||
			orderFiringCurrentOrderSuspended(suspendedRigs, order) {
			continue
		}
		monitoredOrders = append(monitoredOrders, order)
		// An invalid cadence is order-firing-current's finding. It must not
		// prevent outcome inspection; the minimum horizon still applies.
		expected, err := expectedIntervalForOrder(order, cronIntervals)
		horizon := orderOutcomeMinHorizon
		if err == nil {
			horizon = max(horizon, time.Duration(c.threshold+1)*max(expected, floor))
		}
		horizons[order.ScopedName()] = horizon
	}
	if len(monitoredOrders) == 0 {
		result.Status = StatusOK
		result.Message = "no cron or cooldown orders"
		return result
	}

	eventPath := filepath.Join(cityPath, citylayout.RuntimeRoot, "events.jsonl")
	log, err := readOrderOutcomeLog(ctx, eventPath, horizons, c.threshold, c.grace)
	if err != nil {
		result.Status = StatusError
		result.Message = fmt.Sprintf("read order outcome events: %v", err)
		return result
	}

	worst := StatusOK
	failing := 0
	var firstFailingHint string

	for _, order := range monitoredOrders {
		streak, lastMessage, sawOutcome, skipped := consecutiveOrderFailures(log.bySubject[order.ScopedName()], order.ScopedName(), log.starts, c.grace)
		status, detail := classifyOrderOutcome(order, streak, c.threshold, lastMessage, sawOutcome, skipped)
		if log.bounded[order.ScopedName()] {
			since := log.since[order.ScopedName()].UTC().Format(time.RFC3339)
			switch {
			case !sawOutcome:
				detail = fmt.Sprintf("%s: no outcomes since %s", orderDisplayName(order), since)
			case streak >= c.threshold:
				detail = strings.Replace(detail, fmt.Sprintf(": %d consecutive failures", streak),
					fmt.Sprintf(": at least %d consecutive failures", streak), 1)
			default:
				detail += "; read back to " + since
			}
		}
		worst = worseStatus(worst, status)
		result.Details = append(result.Details, detail)
		if status != StatusOK {
			failing++
			if firstFailingHint == "" {
				// gc order history takes a bare name positionally and filters
				// on a.Name; the scoped form matches zero orders on the
				// local-iterator path used when the supervisor API is
				// unavailable — exactly when someone is debugging a broken
				// city. orderHistoryHintTarget yields the --rig form instead.
				firstFailingHint = orderHistoryHintTarget(order)
			}
		}
	}

	result.Status = worst
	if worst == StatusOK {
		result.Message = "all scheduled orders succeeding"
	} else {
		result.Message = fmt.Sprintf("%d order(s) failing repeatedly", failing)
		result.FixHint = fmt.Sprintf(orderOutcomeInspectHintFmt, firstFailingHint)
	}
	return result
}

// The floor tolerates dispatch delays under load. Weekly and monthly orders
// have longer horizons and can legitimately require many archives.
const orderOutcomeMinHorizon = 24 * time.Hour

// orderOutcomeLog holds the inspected trailing outcomes in ascending Seq order.
// bounded distinguishes a partial streak from one whose preceding success (or
// the beginning of retained history) was reached.
type orderOutcomeLog struct {
	bySubject map[string][]events.Event
	starts    []time.Time
	bounded   map[string]bool
	since     map[string]time.Time
}

type orderOutcomeScan struct {
	newestFirst   []events.Event
	horizon       time.Duration
	cutoff        time.Time
	oldestFailure time.Time
	success       bool
	horizonClosed bool
	done          bool
	bounded       bool
}

// readOrderOutcomeLog walks rotated history newest-first, screening raw event
// types before decoding. A success decides an order; a threshold of failures
// decides it only after their controller-start grace windows have been read.
// An order without enough evidence stops at its own cadence-derived horizon.
//
// Horizons are anchored at the newest outcome of ANY order, preserving the
// pre-stop results when only startup events follow a long city stop. Until an
// outcome is found, the newest retained event supplies a bounded fallback:
// the first long gap is excluded once, allowing the walk into pre-stop history.
// Absence of outcomes inside that window does not prove absence in all history.
func readOrderOutcomeLog(ctx *CheckContext, eventPath string, horizons map[string]time.Duration, threshold int, grace time.Duration) (orderOutcomeLog, error) {
	goCtx, cancel := checkGoContext(ctx)
	defer cancel()

	log := orderOutcomeLog{
		bySubject: make(map[string][]events.Event),
		bounded:   make(map[string]bool),
		since:     make(map[string]time.Time),
	}
	scans := make(map[string]*orderOutcomeScan, len(horizons))
	for subject, horizon := range horizons {
		scans[subject] = &orderOutcomeScan{horizon: horizon}
	}
	var fallback, anchor, previousOldest time.Time
	fallbackShifted := false
	err := events.WalkFilteredHistoryNewest(goCtx, eventPath, events.Filter{
		Types: []string{events.OrderCompleted, events.OrderFailed, events.ControllerStarted},
	}, func(batch events.HistoryBatch) bool {
		if fallback.IsZero() {
			fallback = batch.Newest
		}
		if anchor.IsZero() && !fallbackShifted {
			// Do not charge a long stop against the fallback window. A gap
			// between batches gives its first pre-stop timestamp; a gap
			// inside a batch conservatively uses that batch's oldest edge.
			// Shift at most once, so an outcome-free history still terminates.
			switch {
			case !previousOldest.IsZero() && !batch.Newest.IsZero() &&
				previousOldest.Sub(batch.Newest) > orderOutcomeMinHorizon:
				fallback, fallbackShifted = batch.Newest, true
			case !batch.Newest.IsZero() && !batch.Oldest.IsZero() &&
				batch.Newest.Sub(batch.Oldest) > orderOutcomeMinHorizon:
				fallback, fallbackShifted = batch.Oldest, true
			}
		}
		previousOldest = batch.Oldest
		if anchor.IsZero() {
			for _, event := range batch.Events {
				if event.Type == events.OrderCompleted || event.Type == events.OrderFailed {
					anchor = event.Ts
					// Before this first outcome, only fallback horizon decisions
					// were possible. Re-evaluate them against the outcome anchor.
					for _, scan := range scans {
						scan.done, scan.horizonClosed = false, false
					}
					break
				}
			}
		}
		reference := anchor
		if reference.IsZero() {
			reference = fallback
		}
		for _, scan := range scans {
			if !reference.IsZero() {
				scan.cutoff = reference.Add(-scan.horizon)
			}
		}
		for _, event := range batch.Events {
			if event.Type == events.ControllerStarted {
				log.starts = append(log.starts, event.Ts)
				continue
			}
			scan := scans[event.Subject]
			if scan == nil || scan.done || scan.success || scan.horizonClosed {
				continue
			}
			if !scan.cutoff.IsZero() && !event.Ts.IsZero() && event.Ts.Before(scan.cutoff) {
				continue
			}
			scan.newestFirst = append(scan.newestFirst, event)
			if event.Type == events.OrderCompleted {
				scan.success = true
			} else if !event.Ts.IsZero() && (scan.oldestFailure.IsZero() || event.Ts.Before(scan.oldestFailure)) {
				scan.oldestFailure = event.Ts
			}
		}

		allDone := true
		for _, scan := range scans {
			if !scan.done {
				scan.advance(batch.Oldest, log.starts, threshold, grace)
			}
			allDone = allDone && scan.done
		}
		return !allDone
	})
	if err != nil {
		return orderOutcomeLog{}, err
	}
	slices.Reverse(log.starts)
	for subject, scan := range scans {
		slices.Reverse(scan.newestFirst)
		log.bySubject[subject] = scan.newestFirst
		log.bounded[subject] = scan.bounded
		log.since[subject] = scan.cutoff
	}
	return log, nil
}

// advance decides only from failures whose possible excusing starts have
// already been passed. Merely reaching threshold raw failures is insufficient.
func (s *orderOutcomeScan) advance(oldest time.Time, starts []time.Time, threshold int, grace time.Duration) {
	if !oldest.IsZero() && !s.cutoff.IsZero() && !oldest.After(s.cutoff) {
		s.horizonClosed = true
	}
	if s.success || s.horizonClosed {
		// The deciding success or horizon freezes the trailing failures, but
		// their excusing starts can still be older. Finish that finite lookback.
		s.done = grace <= 0 || s.oldestFailure.IsZero() ||
			(!oldest.IsZero() && !oldest.After(s.oldestFailure.Add(-grace)))
		s.bounded = !s.success
		return
	}

	mature := 0
	for i, event := range s.newestFirst {
		if nearControllerStart(event.Ts, starts, grace) {
			continue
		}
		if grace > 0 && !event.Ts.IsZero() &&
			(oldest.IsZero() || oldest.After(event.Ts.Add(-grace))) {
			return // a prefix with unresolved grace is not yet a proven count
		}
		mature++
		if mature >= threshold {
			// Older, still-unresolved failures must not move the grace
			// boundary forever. This prefix already proves the warning.
			s.newestFirst = s.newestFirst[:i+1]
			s.done, s.bounded = true, true
			return
		}
	}
}

// checkGoContext adapts the runner's Done channel to a context.Context so the
// events reader can stop when the check is abandoned. The returned cancel must
// always be called to release the watcher goroutine.
//
// A check already abandoned on entry gets an already-canceled context rather
// than waiting for the watcher goroutine to be scheduled: a loaded or
// single-P scheduler can otherwise run a whole read before the cancellation
// lands.
func checkGoContext(ctx *CheckContext) (context.Context, context.CancelFunc) {
	goCtx, cancel := context.WithCancel(context.Background())
	if ctx == nil || ctx.Done == nil {
		return goCtx, cancel
	}
	select {
	case <-ctx.Done:
		cancel()
		return goCtx, cancel
	default:
	}
	go func() {
		select {
		case <-ctx.Done:
			cancel()
		case <-goCtx.Done():
		}
	}()
	return goCtx, cancel
}
