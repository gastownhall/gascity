package main

import (
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gastownhall/gascity/internal/beads"
	"github.com/gastownhall/gascity/internal/config"
	"github.com/gastownhall/gascity/internal/nudgequeue"
	"github.com/gastownhall/gascity/internal/session"
)

// nudgeRetiredSweepRowReadBudget caps how many session rows one retired-fence
// sweep pass reads (#4534): the pass runs off the controller's watchdog and
// the maintaining list path, so its reads must stay bounded by this constant
// rather than the queue's size. Fences past the budget are judged by a later
// pass, which resumes where this one stopped (retiredSweepResume); the
// queue's TTL remains the backstop.
const nudgeRetiredSweepRowReadBudget = 200

// nudgeRetiredSweepReadErrorsShown caps how many row-read failures one sweep
// error spells out in full; the rest are counted.
const nudgeRetiredSweepReadErrorsShown = 3

// sweepRetiredSessionNudges dead-letters the pending nudges fenced to retired
// sessions — rows closed for good that no session will ever run again
// (#4534). A pending item whose fence is retired can only wait out its TTL,
// so the sweep moves it to Dead with the session-terminated reason and owes
// its gc:nudge shadow the failed close.
//
// The pass is safe to run from any observer — the controller's watchdog, a
// maintaining list — and converges idempotently: it judges the queue's
// snapshot, plans only what is provably orphaned, and re-checks each item's
// fence under the queue lock before moving it, so an item claimed, delivered
// or re-fenced between the snapshot and the locked run is left alone.
// Errors never dead-letter anything: a census failure aborts the pass, and
// a row that cannot be read (including not-found — the session may exist in
// a store this reader cannot see) is left to the TTL and summarized in the
// returned error. An item a seat still serves costs no row read; the rest
// are read once per fence, capped per pass by nudgeRetiredSweepRowReadBudget.
// Both handles must be the city's routed class stores (storeref /
// cliStores), so a relocated sessions class answers the reads; a zero
// session handle makes the pass a no-op.
func sweepRetiredSessionNudges(cityPath string, cfg *config.City, nudges beads.NudgesStore, sessStore beads.SessionStore, now time.Time) (int, error) {
	if cfg == nil || strings.TrimSpace(cityPath) == "" || sessStore == (beads.SessionStore{}) {
		return 0, nil
	}
	// (a) Snapshot, lock-free, through the queue seam. InFlight items are
	// never candidates: Maintain returns lapsed leases to Pending, and the
	// next pass judges them.
	state, err := openNudgeQueue(cityPath, beads.NudgesStore{}).Queue.Snapshot()
	if err != nil {
		return 0, fmt.Errorf("loading nudge queue state: %w", err)
	}
	candidates := pendingFencedNudges(state)
	if len(candidates) == 0 {
		return 0, nil
	}
	front := session.NewStore(sessStore)
	// (b) Census of open sessions, and (c) the candidates it leaves without
	// a seat: only those can be orphans.
	census, err := readNudgeSeatCensus(cityPath, cfg, front)
	if err != nil {
		return 0, err
	}
	unseated := census.unseated(cfg, candidates)
	// (d) Row reads for the unseated items' fences, and the plan: an unseated
	// item whose fence is retired is an orphan.
	retired, readErr := judgeRetiredFences(cityPath, cfg, front, unseated)
	planned := make(map[string]queuedNudge, len(unseated))
	for _, item := range unseated {
		if retired[item.SessionID] {
			planned[item.ID] = item
		}
	}
	if len(planned) == 0 {
		return 0, readErr
	}
	// (e) Locked run, on the fence the snapshot planned from, through the
	// queue seam — the same dead-letter pattern the other terminal paths
	// run, with the shadow debts paid after the lock.
	retiredSweepBeforeLock()
	moved, err := openNudgeQueue(cityPath, nudges).RetiredFence.DeadLetterRetiredFence(planned, now)
	if err != nil {
		moveErr := fmt.Errorf("moving retired-fence nudges to dead: %w", err)
		if readErr != nil {
			moveErr = fmt.Errorf("%w; %w", moveErr, readErr)
		}
		return 0, moveErr
	}
	return moved, readErr
}

// retiredSweepBeforeLock runs between the retired-session sweep's unlocked
// planning and its locked run. Tests replace it to change the queue in that
// window.
var retiredSweepBeforeLock = func() {}

// nudgeSeatCensus is the open-session census a retired-fence verdict is
// judged against: the open rows, each of which owns its fence whatever its
// state, and the nudge targets they resolve to, whose queue keys may answer
// another item's key.
type nudgeSeatCensus struct {
	openIDs     map[string]struct{}
	openTargets []nudgeTarget
}

// readNudgeSeatCensus reads the open sessions through front at
// beads.FederatedReadTier: the census must cover every open row, ephemeral
// ones a relocated sessions binding serves only to a federated read included,
// or a successor on that tier loses its seat and a deliverable nudge is
// dead-lettered. A failed or partial read is an error, never a census.
func readNudgeSeatCensus(cityPath string, cfg *config.City, front *session.Store) (nudgeSeatCensus, error) {
	infos, err := front.ListAll(session.ListAllOptions{TierMode: beads.FederatedReadTier})
	if err != nil {
		return nudgeSeatCensus{}, fmt.Errorf("reading the open-session census: %w", err)
	}
	census := nudgeSeatCensus{
		openIDs:     make(map[string]struct{}, len(infos)),
		openTargets: make([]nudgeTarget, 0, len(infos)),
	}
	for _, info := range infos {
		census.openIDs[info.ID] = struct{}{}
		census.openTargets = append(census.openTargets, resolveNudgeTargetFromSessionInfo(cityPath, cfg, info))
	}
	return census, nil
}

// unseated returns the candidates that may be orphans: fenced to a row the
// census does not list, with no seat serving their key (findNudgeKeySeat).
// The others need no row read: an open fence owns its item, and a served key
// keeps it however retired its fence is.
func (c nudgeSeatCensus) unseated(cfg *config.City, candidates []nudgequeue.Item) []nudgequeue.Item {
	var out []nudgequeue.Item
	for _, item := range candidates {
		if _, open := c.openIDs[item.SessionID]; open || findNudgeKeySeat(cfg, c.openTargets, item.Agent) {
			continue
		}
		out = append(out, item)
	}
	return out
}

// judgeRetiredFences reads the rows items are fenced to, once per fence, and
// reports which are retired (nudgeFenceRetired). It reads at most
// nudgeRetiredSweepRowReadBudget rows, in the order retiredSweepResume gives
// for cityPath, and records the last one it reached there. A row it cannot
// read is never retired: the failures are returned as one
// retiredSweepReadErrors.
func judgeRetiredFences(cityPath string, cfg *config.City, front *session.Store, items []nudgequeue.Item) (map[string]bool, error) {
	fences := retiredSweepResume.order(cityPath, items)
	if len(fences) > nudgeRetiredSweepRowReadBudget {
		fences = fences[:nudgeRetiredSweepRowReadBudget]
	}
	retired := make(map[string]bool, len(fences))
	var failures retiredSweepReadErrors
	for _, id := range fences {
		_, persisted, err := front.GetPersistedResponse(id)
		if err != nil {
			failures = append(failures, fmt.Errorf("reading session %q: %w", id, err))
			continue
		}
		retired[id] = nudgeFenceRetired(cfg, persisted)
	}
	if len(fences) > 0 {
		retiredSweepResume.reached(cityPath, fences[len(fences)-1])
	}
	return retired, failures.orNil()
}

// retiredSweepResume orders each city's retired-fence row reads so a pass
// resumes just after the last fence the previous pass read: fences past one
// pass's budget are judged by the next pass instead of the same prefix being
// re-read every time. It is process-local — the controller's watchdog
// carries it from pass to pass; a short-lived list starts from the lowest
// fence — and it only orders reads, so losing it changes no verdict.
var retiredSweepResume = &fenceReadRotation{after: map[string]string{}}

// fenceReadRotation is retiredSweepResume's per-city resume point.
type fenceReadRotation struct {
	mu    sync.Mutex
	after map[string]string
}

// order returns the distinct fences of items, sorted by session ID and
// rotated to start just after the last fence cityPath's previous pass read.
func (r *fenceReadRotation) order(cityPath string, items []nudgequeue.Item) []string {
	distinct := make(map[string]struct{}, len(items))
	for _, item := range items {
		distinct[item.SessionID] = struct{}{}
	}
	fences := slices.Sorted(maps.Keys(distinct))
	r.mu.Lock()
	after := r.after[cityPath]
	r.mu.Unlock()
	start := sort.SearchStrings(fences, after)
	if start < len(fences) && fences[start] == after {
		start++
	}
	return slices.Concat(fences[start:], fences[:start])
}

// reached records fence as the last one cityPath's pass read.
func (r *fenceReadRotation) reached(cityPath, fence string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.after[cityPath] = fence
}

// retiredSweepReadErrors are one sweep pass's row-read failures. Its text is
// one line — the first nudgeRetiredSweepReadErrorsShown failures in full,
// then how many more failed — so a degraded store does not print a whole
// budget of errors per pass; every failure still unwraps (errors.Is/As).
type retiredSweepReadErrors []error

// Error is the one-line summary of the failures.
func (e retiredSweepReadErrors) Error() string {
	shown := e[:min(len(e), nudgeRetiredSweepReadErrorsShown)]
	parts := make([]string, 0, len(shown))
	for _, err := range shown {
		parts = append(parts, err.Error())
	}
	text := strings.Join(parts, "; ")
	if more := len(e) - len(shown); more > 0 {
		text += fmt.Sprintf("; and %d more of %d session row reads failed", more, len(e))
	}
	return text
}

// Unwrap returns every failure.
func (e retiredSweepReadErrors) Unwrap() []error { return e }

// orNil is e as an error, nil when no read failed.
func (e retiredSweepReadErrors) orNil() error {
	if len(e) == 0 {
		return nil
	}
	return e
}

// reportRetiredSessionSweep reports one retired-session sweep pass on the
// controller's stderr: the dead-letter count when the pass moved anything,
// and its error when it had one, each on its own line, so a partial pass that
// dead-lettered some items and failed some reads reports both.
func (cr *CityRuntime) reportRetiredSessionSweep(moved int, err error) {
	if cr.stderr == nil {
		return
	}
	if moved > 0 {
		fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog: dead-lettered %d nudge(s) whose session terminated\n", cr.logPrefix, moved) //nolint:errcheck // best-effort stderr
	}
	if err != nil {
		fmt.Fprintf(cr.stderr, "%s: nudge-mail-sweep watchdog: retired-session sweep: %v\n", cr.logPrefix, err) //nolint:errcheck // best-effort stderr
	}
}

// sweepRetiredSessionNudgesFromList is the maintaining list's best-effort
// pass of the retired-fence sweep: the same convergence the controller's
// watchdog drives every five minutes, run when a reader lists a target's
// queue, so a status read after a session closed reports the dead letter
// without waiting for the tick. It needs the target's config — a claim
// target with none does nothing — and it stops before opening a store when
// the queue holds no fenced pending item. Errors are warned, never fatal to
// the list: the TTL remains the backstop.
func sweepRetiredSessionNudgesFromList(cityPath string, cfg *config.City, now time.Time) {
	if cfg == nil || strings.TrimSpace(cityPath) == "" {
		return
	}
	state, err := openNudgeQueue(cityPath, beads.NudgesStore{}).Queue.Snapshot()
	if err != nil {
		warnRetiredSessionSweep(cityPath, fmt.Errorf("loading nudge queue state: %w", err))
		return
	}
	if len(pendingFencedNudges(state)) == 0 {
		return
	}
	work, err := openNudgeWorkStore(cityPath, cityPath)
	if err != nil {
		warnRetiredSessionSweep(cityPath, fmt.Errorf("opening the city store at %q: %w", cityPath, err))
		return
	}
	defer closeBeadStoreHandle(work) //nolint:errcheck // best-effort close of the handle this frame opened
	stores := cliStores(cityPath, work)
	if _, err := sweepRetiredSessionNudges(cityPath, cfg, stores.Nudges(), stores.Sessions(), now); err != nil {
		warnRetiredSessionSweep(cityPath, err)
	}
}

// warnRetiredSessionSweep reports a retired-fence sweep failure the list
// path survived, on the nudge warning writer (stderr in production).
func warnRetiredSessionSweep(cityPath string, err error) {
	if nudgeWarningWriter != nil {
		fmt.Fprintf(nudgeWarningWriter, "gc nudge: warning: retired-session sweep for %s: %v\n", cityPath, err) //nolint:errcheck // best-effort warning
	}
}

// pendingFencedNudges returns the snapshot's pending items fenced to a
// session id: the retired-fence sweep's candidates.
func pendingFencedNudges(state nudgequeue.State) []nudgequeue.Item {
	var candidates []nudgequeue.Item
	for _, item := range state.Pending {
		if item.SessionID != "" {
			candidates = append(candidates, item)
		}
	}
	return candidates
}

// findNudgeKeySeat reports whether a seat still serves queue key agent: a
// configured named session, a configured agent template (whose key a
// successor session adopts through Leg B), or an open session whose queue
// keys answer it. An item with a seat is not an orphan, however retired its
// old fence is.
func findNudgeKeySeat(cfg *config.City, openTargets []nudgeTarget, agent string) bool {
	agent = strings.TrimSpace(agent)
	if agent == "" {
		return false
	}
	if config.FindNamedSession(cfg, agent) != nil || config.FindAgent(cfg, agent) != nil {
		return true
	}
	for _, target := range openTargets {
		if target.matchesQueueAgent(agent) {
			return true
		}
	}
	return false
}
