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
// non-failure (a completion, or the skip declaration that follows one).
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

// orderDeclaration carries the newest order.skipped declaration for one order
// when that skip is the order's latest outcome event. Presence is tracked
// separately from the message so an empty or unreadable declaration still
// counts as declared and can never be reported as success.
type orderDeclaration struct {
	present bool
	message string
}

// classifyOrderOutcome turns one order's failure streak into a doctor result.
//
// skipped is the grace-window-skipped-failure count from consecutiveOrderFailures.
// When streak == 0 but skipped > 0, every trailing run actually failed (just
// inside the post-start grace window); reporting "last run succeeded" would be
// a false statement in the diagnostic tool at exactly the moment an operator is
// most likely reading it — just after a restart.
//
// declared is set when the order's latest outcome event is an order.skipped —
// the run exited 0 (a completion precedes the declaration) but part of its
// work did not run. The declaration is exposed instead of claiming success;
// skips never count as failures, so the failure-streak branches are unchanged.
func classifyOrderOutcome(order orders.Order, streak int, threshold int, lastMessage string, sawOutcome bool, skipped int, declared orderDeclaration) (CheckStatus, string) {
	name := orderDisplayName(order)

	if !sawOutcome {
		return StatusOK, fmt.Sprintf("%s: no completed runs yet", name)
	}
	if streak == 0 {
		if skipped > 0 {
			return StatusOK, fmt.Sprintf("%s: %d recent failure(s) within controller-start grace window", name, skipped)
		}
		if declared.present {
			if strings.TrimSpace(declared.message) != "" {
				return StatusWarning, fmt.Sprintf("%s: last run exited successfully but declared skipped outcome: %q", name, declared.message)
			}
			return StatusWarning, fmt.Sprintf("%s: last run exited successfully but declared a skipped outcome (no declaration message recorded)", name)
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
	declared := 0
	var firstFailingHint string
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
		streak, lastMessage, sawOutcome, skipped := consecutiveOrderFailures(outcomes, order.ScopedName(), log.starts, c.grace)
		// A declaration is the order's LATEST outcome: a newer completion or
		// failure supersedes an older one, and a newer grace-suppressed
		// failure keeps the grace diagnostic (classifyOrderOutcome checks
		// skipped first). The message is quoted as recorded, never parsed.
		var decl orderDeclaration
		if n := len(outcomes); n > 0 && outcomes[n-1].Type == events.OrderSkipped {
			decl = orderDeclaration{present: true, message: outcomes[n-1].Message}
		}
		status, detail := classifyOrderOutcome(order, streak, c.threshold, lastMessage, sawOutcome, skipped, decl)
		worst = worseStatus(worst, status)
		result.Details = append(result.Details, detail)
		if status != StatusOK {
			if streak >= c.threshold {
				failing++
				if firstFailingHint == "" {
					// gc order history takes a bare name positionally and filters
					// on a.Name; the scoped form matches zero orders on the
					// local-iterator path used when the supervisor API is
					// unavailable — exactly when someone is debugging a broken
					// city. orderHistoryHintTarget yields the --rig form instead.
					firstFailingHint = orderHistoryHintTarget(order)
				}
			} else {
				declared++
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
	case worst == StatusOK:
		result.Message = "all scheduled orders succeeding"
	case failing > 0:
		result.Message = fmt.Sprintf("%d order(s) failing repeatedly", failing)
		result.FixHint = fmt.Sprintf(orderOutcomeInspectHintFmt, firstFailingHint)
	default:
		// Declarations alone: no order is failing repeatedly, so the
		// all-success text would be a lie, but a failure count would be too.
		result.Message = "no repeated scheduled-order execution failures; declared outcomes present"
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
// controller.started in ONE pass over the log. The log is not rotated in
// practice and reached 151MB, so each extra pass cost ~30s; the events reader
// screens raw lines by type before decoding, which is what keeps a single
// pass cheap.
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
