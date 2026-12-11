package doctor

import (
	"cmp"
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
// outcomes must hold order.completed, order.failed and order.skipped events
// ordered by Seq ascending; the walk runs newest-first and stops at the first
// non-failure. An order.skipped always follows its run's order.completed, so it
// ends the streak exactly where that completion would.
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

// latestOrderDeclaration reports whether one order's newest outcome event is an
// order.skipped declaration, and returns that declaration's message.
//
// outcomes holds order.completed, order.failed and order.skipped events ordered
// by Seq ascending. The controller records order.skipped right after the
// order.completed of a run that exited 0 and declared skipped or partial work,
// so a declaration is current only while no newer completion or failure exists.
// declared is tracked apart from message: an empty or missing message is still
// a declaration and never reads as success.
func latestOrderDeclaration(outcomes []events.Event, subject string) (message string, declared bool) {
	for i := len(outcomes) - 1; i >= 0; i-- {
		event := outcomes[i]
		if event.Subject != subject {
			continue
		}
		if event.Type != events.OrderSkipped {
			return "", false
		}
		return event.Message, true
	}
	return "", false
}

// describeOrderDeclaration names an order's current skip declaration for the
// doctor detail. The declaration is quoted as recorded, never parsed: the order
// itself knows which skips are expected, and the payload carries no
// failure-versus-inapplicable distinction.
func describeOrderDeclaration(order orders.Order, message string) string {
	name := orderDisplayName(order)
	if strings.TrimSpace(message) == "" {
		return fmt.Sprintf("%s: last run declared an incomplete outcome (no declaration message recorded)", name)
	}
	return fmt.Sprintf("%s: last run declared an incomplete outcome %q", name, message)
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

	eventPath := filepath.Join(cityPath, citylayout.RuntimeRoot, "events.jsonl")
	log, err := readOrderOutcomeLog(ctx, eventPath)
	if err != nil {
		result.Status = StatusError
		result.Message = fmt.Sprintf("read order outcome events: %v", err)
		return result
	}

	worst := StatusOK
	monitored := 0
	failing := 0
	declaring := 0
	var firstFailingHint, firstDeclaringHint string
	suspendedRigs := orderFiringCurrentSuspendedRigs(c.cfg, cityPath)

	for _, order := range allOrders {
		// Manual and event-triggered orders are out of scope by construction,
		// matching the sibling check. This is what keeps a manual order that was
		// abandoned mid-failure from alarming forever, with no recency heuristic
		// needed: it simply is not in the monitored set.
		if order.Trigger != "cron" && order.Trigger != "cooldown" {
			continue
		}
		if orderFiringCurrentOrderSuspended(suspendedRigs, order) {
			continue
		}
		monitored++

		outcomes := log.bySubject[order.ScopedName()]
		// A current declaration means the newest event is order.skipped,
		// which already ends the failure walk: streak and grace skips are 0.
		if declaration, declared := latestOrderDeclaration(outcomes, order.ScopedName()); declared {
			// Reported, never raised above OK: many declarations recur on
			// every run by design (an order with nothing to do on this
			// store), and the payload cannot tell those from a failing
			// scope. An order whose skipped work can go stale reports that
			// staleness in its own check.
			result.Details = append(result.Details, describeOrderDeclaration(order, declaration))
			declaring++
			if firstDeclaringHint == "" {
				firstDeclaringHint = orderHistoryHintTarget(order)
			}
			continue
		}

		streak, lastMessage, sawOutcome, skipped := consecutiveOrderFailures(outcomes, order.ScopedName(), log.starts, c.grace)
		status, detail := classifyOrderOutcome(order, streak, c.threshold, lastMessage, sawOutcome, skipped)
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

	if monitored == 0 {
		result.Status = StatusOK
		result.Message = "no cron or cooldown orders"
		return result
	}

	result.Status = worst
	switch {
	case failing > 0:
		result.Message = fmt.Sprintf("%d order(s) failing repeatedly", failing)
		result.FixHint = fmt.Sprintf(orderOutcomeInspectHintFmt, firstFailingHint)
	case declaring > 0:
		// Declarations are not failures: they never add to the failing count,
		// and the aggregate says only that they exist, without claiming
		// either success or failure.
		result.Message = "no repeated scheduled-order execution failures; declared outcomes present"
		result.FixHint = fmt.Sprintf(orderOutcomeInspectHintFmt, firstDeclaringHint)
	default:
		result.Message = "all scheduled orders succeeding"
	}
	return result
}

// orderOutcomeLog is everything order-outcome-healthy needs from the event log,
// gathered in a single read.
type orderOutcomeLog struct {
	// bySubject holds each order's order.completed, order.failed and
	// order.skipped events in Seq order, keyed by the order's scoped name.
	bySubject map[string][]events.Event
	// starts holds every controller.started timestamp — see nearControllerStart.
	starts []time.Time
}

// readOrderOutcomeLog reads order.completed, order.failed, order.skipped and
// controller.started in ONE pass over the log. The log is not rotated in practice and reached
// 151MB, so each extra pass cost ~30s; the events reader screens raw lines by
// type before decoding, which is what keeps a single pass cheap.
//
// The read stops early, returning an error, once ctx reports the check
// abandoned. A nil ctx is never abandoned.
func readOrderOutcomeLog(ctx *CheckContext, eventPath string) (orderOutcomeLog, error) {
	goCtx, cancel := checkGoContext(ctx)
	defer cancel()

	evts, err := events.ReadFilteredContext(goCtx, eventPath, events.Filter{
		Types: []string{events.OrderCompleted, events.OrderFailed, events.OrderSkipped, events.ControllerStarted},
	})
	if err != nil {
		return orderOutcomeLog{}, err
	}
	// Seq, not Ts: the log is append-only and seq-ordered, and two events in the
	// same second would otherwise sort arbitrarily. The reader already yields Seq
	// order (archives oldest-first, then the active log), so this is a guard, not
	// a per-call cost.
	if !slices.IsSortedFunc(evts, compareEventSeq) {
		slices.SortStableFunc(evts, compareEventSeq)
	}

	log := orderOutcomeLog{bySubject: make(map[string][]events.Event)}
	for _, event := range evts {
		if event.Type == events.ControllerStarted {
			log.starts = append(log.starts, event.Ts)
			continue
		}
		log.bySubject[event.Subject] = append(log.bySubject[event.Subject], event)
	}
	return log, nil
}

func compareEventSeq(a, b events.Event) int { return cmp.Compare(a.Seq, b.Seq) }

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
